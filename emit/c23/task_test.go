package c23_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	task "github.com/odvcencio/kuda/internal/taskwire"
)

func taskBinary(t *testing.T, source string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "task.c")
	bin := filepath.Join(dir, "task")
	if err := os.WriteFile(src, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if b, e := exec.Command("ftlc", "-std=gnu23", "-O3", "-Werror", "-pthread", src, "-o", bin).CombinedOutput(); e != nil {
		t.Fatalf("%v: %.3000s", e, b)
	}
	return bin
}

func TestTaskKDT1C23(t *testing.T) {
	m, d, err := frontend.Compile("task.kd", []byte(`pkg app
@wire
struct Input { id: u32 }
@task
func Read(x: Input) -> u32 uses /fs:ro { return x.id; }
@wire
struct Large { bytes: [65383]u8 }
@wire
struct Full { bytes: [65384]u8 }
@task
func ReadLarge(x: Large) -> u32 uses /fs:ro { return x.bytes[0] as u32; }
@task
func ReadMax(x: Full) -> u32 uses /fs:ro { return x.bytes[0] as u32; }
`))
	if err != nil {
		t.Fatal(err, d)
	}
	r, err := c23.Emit(m, c23.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := task.BuildManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	bin := taskBinary(t, r.Source+`
#include <stdio.h>
int main(void){
 uint8_t storage[65538]={0},*p=storage+1;size_t n=fread(p,1,65537,stdin);
 uint32_t out=0,id=n==65535?2:n==65536?3:1;
 if(!kd_task_dispatch(p,n,1,&out,sizeof(out))||out!=42||kd_kdt1_validate(p,n,0))return 1;
 memset(p,0,152);
 if(!kd_kdt1_encode(p,n,id))return 2;
 return fwrite(p,1,n,stdout)!=n;
}`)
	env := task.Envelope{CodeDigest: manifest.CodeDigest, FnTableID: 1, UsesMask: 1, Budget: m.Tasks[0].Budget, Env: []byte{42, 0, 0, 0}}
	for _, n := range []int{151, 152, 156, 65535, 65536, 65537} {
		if n == 65535 {
			env.FnTableID = 2
		} else if n >= 65536 {
			env.FnTableID = 3
		}
		env.Env = make([]byte, max(0, min(n, 65536)-152))
		if len(env.Env) > 0 {
			env.Env[0] = 42
		}
		p, e := env.MarshalBinary()
		if e != nil {
			t.Fatal(e)
		}
		p = append(p, 0)[:n]
		check := func(p []byte) {
			cmd := exec.Command(bin)
			cmd.Stdin = bytes.NewReader(p)
			out, e := cmd.Output()
			decoded, de := task.DecodeEnvelope(p)
			valid := de == nil && manifest.Admit(decoded, 1) == nil
			if valid != (e == nil) || valid && !bytes.Equal(p, out) {
				t.Fatalf("n=%d valid=%v err=%v out=%x", n, valid, e, out)
			}
		}
		check(p)
		if n == 156 {
			for _, offset := range []int{4, 8, 40, 44, 48, 64, 104, 144} {
				malformed := bytes.Clone(p)
				malformed[offset] ^= 1
				binary.LittleEndian.PutUint32(malformed[148:], task.CRC32C(malformed[:148]))
				check(malformed)
			}
			for i := range 152 {
				p[i] ^= 1
				check(p)
				p[i] ^= 1
			}
		}
	}
}

func TestTaskDurableReplay(t *testing.T) {
	dir := t.TempDir()
	build := func(payload string) string {
		m, d, e := frontend.Compile("replay.kd", []byte(fmt.Sprintf(`pkg app
@step("load")
func main() -> !i32 uses /fs:rw, /io/stdout:wo {
    arena buf(4KiB) {
        let data = fs.read_file(buf, "input")?
        println("{data.len}")
    }
    let payload: str = "%s"
    let wrote: usize = fs.write_file("output", payload.bytes())?
    println("{wrote}")
    return 0
}
`, payload)))
		if e != nil {
			t.Fatal(e, d)
		}
		opts := c23.DefaultOptions()
		opts.Durable = true
		r, e := c23.Emit(m, opts)
		if e != nil {
			t.Fatal(e)
		}
		return taskBinary(t, r.Source)
	}
	run := func(bin string, inspect bool) (string, int) {
		cmd := exec.Command(bin)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "KUDA_DURABLE_JOURNAL=journal", "KUDA_DURABLE_RUN_ID=test")
		if inspect {
			cmd.Env = append(cmd.Env, "KUDA_DURABLE_INSPECT=1")
		}
		b, _ := cmd.CombinedOutput()
		return string(b), cmd.ProcessState.ExitCode()
	}
	write := func(name, s string) {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("input", "original")
	bin := build("first")
	got, code := run(bin, false)
	if code != 0 || got != "8\n5\n" {
		t.Fatalf("record %d %q", code, got)
	}
	check := func(want string) {
		b, e := os.ReadFile(filepath.Join(dir, "output"))
		if e != nil || string(b) != want {
			t.Fatalf("%q %v", b, e)
		}
	}
	check("first")
	write("output", "untouched")
	if e := os.Remove(filepath.Join(dir, "input")); e != nil {
		t.Fatal(e)
	}
	if out, c := run(bin, false); c != 0 || out != got {
		t.Fatalf("replay %d %q", c, out)
	}
	check("untouched")
	write("input", "changed")
	if out, c := run(bin, false); c != 0 || out != got {
		t.Fatalf("replay %d %q", c, out)
	}
	if out, c := run(build("other"), false); c != 81 || !strings.Contains(out, "KD8101") {
		t.Fatalf("divergence %d %q", c, out)
	}
	if out, c := run(bin, true); c != 0 || !strings.HasPrefix(out, `{"records":5,`) {
		t.Fatalf("inspect %d %q", c, out)
	}
	check("untouched")
	w, e := task.OpenRun(filepath.Join(dir, "journal"), [16]byte{'t', 'e', 's', 't'})
	if e != nil {
		t.Fatal(e)
	}
	defer w.CloseRun()
	rs, e := w.Scan()
	if e != nil || len(rs) != 5 {
		t.Fatal(e, rs)
	}
	want := []task.Kind{task.NodeStarted, task.EffectResult, task.NodeStarted, task.EffectResult, task.RunCompleted}
	for i, r := range rs {
		if r.Kind != want[i] {
			t.Fatalf("record %d: got %s want %s", i, r.Kind, want[i])
		}
		if _, e = task.DecodeTLV(r.Payload); e != nil {
			t.Fatal(e)
		}
	}
}

func TestHelloCellTaskRuntimeAbsent(t *testing.T) {
	m := loadHelloCell(t)
	r, e := c23.Emit(m, c23.DefaultOptions())
	if e != nil || strings.Contains(r.Source, "KDT1") || strings.Contains(r.Source, "KDJ1") {
		t.Fatal(e)
	}
	br, e := c23.Build(context.Background(), m, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "hello"), NoCache: true})
	if e != nil {
		t.Fatal(e)
	}
	if br.BinarySize != 1280 || !br.AllZeroAlloc {
		t.Fatalf("%d bytes zero_alloc=%t", br.BinarySize, br.AllZeroAlloc)
	}
}

func TestTaskDurableBoundaries(t *testing.T) {
	m := ir.NewModule("boundaries")
	fn := &ir.Func{Name: "main", Ret: ir.TyI32}
	m.Funcs = []*ir.Func{fn}
	op := func(name string, ty ir.Type, args ...ir.Expr) {
		fn.Body = append(fn.Body, &ir.Eval{Expr: &ir.Call{FuncName: name, Ty: ty, Args: args}})
	}
	op("clock::mono_ns", ir.TyDuration)
	op("net::local_port", ir.ResultOf(ir.TyU16, nil), &ir.ConstInt{Ty: ir.TyI32, Val: 9999})
	op("p9::stat", ir.TyI64, &ir.ConstInt{Ty: ir.TyFid, Val: 0})
	fn.Body = append(fn.Body, &ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32}})
	opts := c23.DefaultOptions()
	opts.Durable = true
	res, e := c23.Emit(m, opts)
	if e != nil {
		t.Fatal(e)
	}
	bin := taskBinary(t, res.Source)
	path := filepath.Join(t.TempDir(), "journal")
	for range 2 {
		cmd := exec.Command(bin)
		cmd.Env = append(os.Environ(), "KUDA_DURABLE_JOURNAL="+path)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v %s", e, out)
		}
	}
	w, e := task.OpenRun(path, [16]byte{})
	if e != nil {
		t.Fatal(e)
	}
	defer w.CloseRun()
	rs, e := w.Scan()
	if e != nil || len(rs) != 7 {
		t.Fatal(rs, e)
	}
}
