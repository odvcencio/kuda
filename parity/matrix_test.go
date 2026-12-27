package parity

import (
	"bytes"
	"context"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// Each driver calls Probe(3), writes the full return value in little-endian
// order and exits with its low byte. Compare against independent expectations
// so even a bug shared by all five targets fails the test.
func TestBackendMatrix(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range corpus(t) {
		t.Run(tc.name, func(t *testing.T) {
			src := []byte(tc.source())
			for _, target := range []string{"c23", "wasm32", "gopkg", "portable", "js"} {
				t.Run(target, func(t *testing.T) {
					runProbe(t, tc, src, target, ftlc, node)
				})
			}
		})
	}
}

func runProbe(t *testing.T, tc program, src []byte, target, ftlc, node string) {
	// Emitters get independent modules compiled from the same bytes.
	mod, ds, err := frontend.Compile(tc.name+".kd", src)
	if err != nil {
		t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics(src, ds))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := driver(t, ctx, mod, target, ftlc, node, tc)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
	if err != nil && (cmd.ProcessState == nil || !cmd.ProcessState.Exited()) {
		t.Fatalf("%v: %s", err, stderr.Bytes())
	}
	code := cmd.ProcessState.ExitCode()
	want := binary.LittleEndian.AppendUint64(nil, tc.bits)
	want = want[:tc.width()]
	if code != int(want[0]) || !bytes.Equal(out, want) || stderr.Len() != 0 {
		checkKnownResult(t, tc.name, target, code, out, stderr.Bytes())
		t.Fatalf("got exit %d stdout %x stderr %s; want exit %d stdout %x", code, out, stderr.Bytes(), want[0], want)
	}
}

func driver(t *testing.T, ctx context.Context, mod *ir.Module, target, ftlc, node string, tc program) *exec.Cmd {
	t.Helper()
	key := tc.name + "/" + target
	dir := t.TempDir()
	bin := filepath.Join(dir, "probe")
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(file string, data []byte) {
		t.Helper()
		check(os.WriteFile(filepath.Join(dir, file), data, 0600))
	}
	switch target {
	case "c23":
		art, err := c23.Emit(mod, c23.Options{UseFibers: true})
		check(err)
		source := art.Source + fmt.Sprintf(`
#include <stdio.h>
int main(void) {
    %s result = %s(3);
    if (fwrite(&result, sizeof result, 1, stdout) != 1) return 1;
    return *(unsigned char *)&result;
}
`, map[string]string{"i64": "int64_t", "f64": "double", "f32": "float"}[tc.kind], art.FuncNames["Probe"])
		_, err = c23.BuildCSource(ctx, source, c23.BuildOptions{FTLCPath: ftlc, OutputPath: bin, OptLevel: "-O3", NoCache: true})
		check(err)
		file, err := elf.Open(bin)
		check(err)
		defer file.Close()
		for _, p := range file.Progs {
			if p.Type == elf.PT_INTERP {
				t.Fatal("expected static ELF")
			}
		}
	case "gopkg", "portable":
		// Portable emits package main with an empty main for library sources.
		// Run the probe from init so its generated code stays untouched.
		call, entry, imports := "kdFn_Probe(3)", "init", ""
		if target == "gopkg" {
			_, err := gopkg.Emit(mod, dir, gopkg.Options{PackageName: "lib", ModulePath: "example.com/lib", PureGoOnly: true})
			check(err)

			check(os.Mkdir(filepath.Join(dir, "cmd"), 0700))
			call, entry, imports = "lib.Probe(3)", "main", `"example.com/lib"`
			dir = filepath.Join(dir, "cmd")
		} else {
			src, err := portable.EmitGoSource(mod)
			check(err)
			write("program.go", src)
		}
		write("driver.go", []byte(fmt.Sprintf(`package main
import (
    "encoding/binary"
    "os"
    %s
)
func %s() {
    b, err := binary.Append(nil, binary.LittleEndian, %s)
    if err != nil { panic(err) }
    if _, err = os.Stdout.Write(b); err != nil { panic(err) }
    os.Exit(int(b[0]))
}
`, imports, entry, call)))
		cmd := exec.CommandContext(ctx, "go", "build", "-tags=purego", "-o", bin, "driver.go")
		if target == "portable" {
			cmd.Args = append(cmd.Args, "program.go")
		}
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if log, err := cmd.CombinedOutput(); err != nil {
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
				t.Fatalf("%v: %s", err, log)
			}
			checkBuild(t, key, string(log))
		}
	case "wasm32", "js":
		var script string
		if target == "wasm32" {
			art, err := wasm32.EmitArtifact(mod)
			if err != nil {
				checkBuild(t, key, err.Error())
			}
			write("program.wasm", art.Bytes)
			script = `import fs from 'node:fs';
const {instance} = await WebAssembly.instantiate(fs.readFileSync('program.wasm'), {});
const {Probe} = instance.exports;
`
		} else {
			src, err := js.Emit(mod, js.Options{})
			check(err)
			write("program.mjs", src)
			script = "import {Probe} from './program.mjs';\n"
		}
		encode := map[string]string{
			"i64": `if (BigInt.asIntN(64, value) !== value) throw new RangeError('i64 out of range: ' + value);
b.writeBigInt64LE(value);`,
			"f64": "b.writeDoubleLE(value);",
			"f32": "b.writeFloatLE(value);",
		}
		script += fmt.Sprintf(`const value = await Probe(3n);
const b = Buffer.alloc(%d);
%s
process.stdout.write(b);
process.exitCode = b[0];
`, tc.width(), encode[tc.kind])
		write("driver.mjs", []byte(script))
		cmd := exec.CommandContext(ctx, node, "driver.mjs")
		cmd.Dir = dir
		return cmd
	default:
		t.Fatalf("unknown target %s", target)
	}
	cmd := exec.CommandContext(ctx, bin)
	cmd.Dir = dir
	return cmd
}
