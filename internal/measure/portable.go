package measure

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

// Cross-backend timings include the host-to-kernel call on every iteration.
// Each worker warms up in the same process that executes its sample rounds.
func runPortable(ctx context.Context, m *ir.Module, c Case, opt Options, r *Result) (string, []int64, error) {
	dir, err := os.MkdirTemp("", "kuda-portable-bench-*")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(dir)
	for i, f := range m.Funcs {
		if f.Name == c.Function {
			fn := *f
			// Go package emission normally omits test and verifier bodies.
			// Promote only the selected copy in this private runner.
			fn.IsTest, fn.IsVerify = false, false
			fn.ExportName = "KudaMeasurementEntry"
			m.Funcs[i] = &fn
		}
	}
	timed := opt.Deadline != 0 || c.Budget.P99 != 0
	var cmd *exec.Cmd
	var compiler string
	if opt.Target == "wasm32" {
		if c.Budget.Allocs != nil {
			return "", nil, fmt.Errorf("wasm32 cannot measure allocations")
		}
		code, e := wasm32.Emit(m)
		if e != nil {
			return "", nil, e
		}
		if e = os.WriteFile(filepath.Join(dir, "bench.wasm"), code, 0600); e != nil {
			return "", nil, e
		}
		version, e := exec.CommandContext(ctx, "node", "--version").Output()
		if e != nil {
			return "", nil, e
		}
		compiler = "node " + strings.TrimSpace(string(version))
		cmd = exec.CommandContext(ctx, "node", "-e", fmt.Sprintf(nodeWorker, opt.Iterations, opt.Count, opt.Duration, opt.Tests, timed))
	} else {
		_, err = gopkg.Emit(m, filepath.Join(dir, "kernel"), gopkg.Options{PureGoOnly: true, PackageName: "kernel"})
		if err != nil {
			return "", nil, err
		}
		for name, text := range map[string]string{"go.mod": "module measure.local/runner\n\ngo 1.25\n", "main.go": fmt.Sprintf(goWorker, opt.Iterations, opt.Count, opt.Duration, opt.Tests, timed)} {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
				return "", nil, err
			}
		}
		compiler = runtime.Version() + " purego"
		// Own the workload process. Canceling "go run" can leave its child
		// running and holding the stderr pipe past the test deadline.
		binary := filepath.Join(dir, "workload")
		// This generated module has no VCS history. The parent of TMPDIR
		// may belong to an unrelated checkout or a sandbox.
		build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", binary, ".")
		build.Dir = dir
		build.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOPROXY=off")
		var diagnostics limitedBuffer
		build.Stderr = &diagnostics
		if err := build.Run(); err != nil {
			return "", nil, fmt.Errorf("build Go workload: %w %s", err, diagnostics.String())
		}
		cmd = exec.CommandContext(ctx, binary)
		cmd.Env = build.Env
	}
	cmd.Dir = dir
	f, err := os.CreateTemp(dir, "results")
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	cmd.ExtraFiles = []*os.File{f}
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return "", nil, fmt.Errorf("%s: %w %s", compiler, err, stderr.String())
	}
	if _, err = f.Seek(0, 0); err != nil {
		return "", nil, err
	}
	lat, err := parseMeasurements(f, nil, "", r)
	if opt.Target == "wasm32" {
		r.Allocs = nil
		r.Bytes = nil
	}
	return compiler, lat, err
}

const nodeWorker = `
const fs=require("fs"), now=process.hrtime.bigint;
const run=new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync("bench.wasm"))).exports.KudaMeasurementEntry;
let n=%d, count=%d, duration=%dn, test=%t, latency=%t;
const fixed=n;
function batch(n) { const t=now(); for(let i=0;i<n;i++) run(); return now()-t; }
run();
if (!test) {
  if(!n) for(n=1;n<4294967296 && batch(n)<duration/2n;n*=2) {}
  for(let k=0;k<count;k++)fs.writeSync(3,"sample "+n+" "+batch(n)+" 0 0 0\n");
  if(latency){
    const values=new BigInt64Array(fixed || Math.max(100,Math.min(n,4096)));
    for(let i=0;i<values.length;i++)values[i]=batch(1);
    fs.writeSync(3,"lat "+values.join("\nlat ")+"\n");
  }
}
fs.writeSync(3,"done\n");
`

const goWorker = `package main
import ("fmt";"os";"time";"runtime";"measure.local/runner/kernel")
var run=kernel.KudaMeasurementEntry
func batch(n int64) int64 { t:=time.Now();for i:=int64(0);i<n;i++ {run()};return time.Since(t).Nanoseconds() }
func main(){
 n, count, duration, test, latency:=int64(%d),%d,int64(%d),%t,%t
 result:=os.NewFile(3,"result")
 fixed:=n
 run()
 if !test {
  if n==0{for n=1;n<1<<32&&batch(n)<duration/2;n*=2{}}
  for k:=0;k<count;k++{
   var before,after runtime.MemStats
   runtime.ReadMemStats(&before)
   ns:=batch(n)
   runtime.ReadMemStats(&after)
   fmt.Fprintln(result,"sample",n,ns,after.Mallocs-before.Mallocs,after.TotalAlloc-before.TotalAlloc,0)
  }
  if latency{
   if fixed==0{fixed=max(100,min(n,4096))}
   values:=make([]int64,fixed)
   for i:=range values{values[i]=batch(1)}
   for _,v:=range values{fmt.Fprintln(result,"lat",v)}
  }
 }
 fmt.Fprintln(result,"done")
}
`
