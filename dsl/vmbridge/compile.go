package vmbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

// Artifacts holds the lowered Kuda source, optimized Typed MIR, optimizer stats,
// and strict Watch-Out lint report for a compiled VM program.
type Artifacts struct {
	KudaSource string
	Module     *ir.Module
	OptStats   ir.OptStats
	LintReport *lint.Report
}

// TestVector specifies one function call input and optional state buffer for parity checks.
type TestVector struct {
	Func string
	Args []int64
	Buf  []int64
}

// ParityReport summarizes verified 4-way equivalence across Go Eval, GoPkg
// (Plan 9 .s + purego), native C23 (ftlc -O3), and WASM32.
type ParityReport struct {
	Vectors         int
	GoPkgAsmKernels int
	GoPkgTextBytes  int
	GoPkgFallback   string
	C23BinaryBytes  int64
	C23ZeroAlloc    bool
	WASMBytes       int
	WASMExecuted    bool
	MatchedAll      bool
}

// CompileMIR lowers prog to Kuda, enforces zero frontend diagnostics and zero
// strict Watch-Out lint findings, and runs ir.OptimizeModule.
func CompileMIR(prog *Program, ptrSize uint32) (*Artifacts, error) {
	src, err := LowerToKuda(prog)
	if err != nil {
		return nil, err
	}
	rep, err := lint.LintKDSource(sanitizeIdent(prog.Name, "vmprog")+".kd", []byte(src), lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		return nil, fmt.Errorf("vmbridge: lint error: %w", err)
	}
	if !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		return nil, fmt.Errorf("vmbridge: strict lint failed (errors=%d warnings=%d): %+v\n%s",
			rep.Errors, rep.Warnings, rep.Findings, src)
	}
	var opts []frontend.CheckOption
	if ptrSize == 4 {
		opts = append(opts, frontend.WithPtrSize(4))
	}
	mod, diags, err := frontend.Compile(sanitizeIdent(prog.Name, "vmprog")+".kd", []byte(src), opts...)
	if err != nil || len(diags) != 0 {
		return nil, fmt.Errorf("vmbridge: frontend compile failed: %v\n%s\n%s",
			err, frontend.RenderDiagnostics([]byte(src), diags), src)
	}
	optStats := ir.OptimizeModule(mod)
	return &Artifacts{
		KudaSource: src,
		Module:     mod,
		OptStats:   optStats,
		LintReport: rep,
	}, nil
}

// CompileGoPkg compiles prog into a CGO_ENABLED=0 dual-mode Go package
// (Plan 9 .s native kernels + -tags purego / -race pure-Go twin). If a high
// register-pressure CFG loop triggers a strict emit/gopkg ABI gate (such as
// ftlc spilling R14), it fails safe to PureGoOnly and records the reason in
// the returned error metadata helper.
func CompileGoPkg(prog *Program, outDir, pkgName, modulePath string) (*gopkg.Result, *Artifacts, error) {
	art, err := CompileMIR(prog, 8)
	if err != nil {
		return nil, nil, err
	}
	if pkgName == "" {
		pkgName = sanitizeIdent(prog.Name, "vmprog")
	}
	res, err := gopkg.Emit(art.Module, outDir, gopkg.Options{
		PackageName:         pkgName,
		ModulePath:          modulePath,
		AllowPureGoFallback: true,
	})
	if err != nil && strings.Contains(err.Error(), "gopkg ABI gate") {
		fbRes, fbErr := gopkg.Emit(art.Module, outDir, gopkg.Options{
			PackageName: pkgName,
			ModulePath:  modulePath,
			PureGoOnly:  true,
		})
		if fbErr == nil {
			fbRes.FTLCVersion = "purego-fallback: " + err.Error()
			return fbRes, art, nil
		}
	}
	if err != nil {
		return nil, art, err
	}
	return res, art, nil
}

// CompileC23 compiles prog to a static native C23 ELF via ftlc -O3.
func CompileC23(prog *Program, outPath string) (*c23.BuildResult, *Artifacts, error) {
	art, err := CompileMIR(prog, 8)
	if err != nil {
		return nil, nil, err
	}
	res, err := c23.Build(context.Background(), art.Module, c23.BuildOptions{
		OutputPath: outPath,
		NoCache:    true,
	})
	if err != nil {
		return nil, art, err
	}
	return res, art, nil
}

// CompileWASM32 compiles prog to a freestanding WASM32 binary.
func CompileWASM32(prog *Program) ([]byte, *Artifacts, error) {
	art, err := CompileMIR(prog, 4)
	if err != nil {
		return nil, nil, err
	}
	wasmBytes, err := wasm32.Emit(art.Module)
	if err != nil {
		return nil, art, err
	}
	return wasmBytes, art, nil
}

// VerifyParity verifies bit-exact equivalence across:
//  1. Reference Go VM interpreter (Eval),
//  2. Kuda-compiled CGO_ENABLED=0 GoPkg (default amd64 Plan 9 .s),
//  3. Kuda-compiled GoPkg (-tags purego),
//  4. Native C23 ELF (ftlc -O3 --facts, zero allocations), and
//  5. Valid freestanding WASM32 module.
func VerifyParity(prog *Program, vectors []TestVector) (*ParityReport, error) {
	if len(vectors) == 0 {
		return nil, fmt.Errorf("vmbridge: VerifyParity requires at least one test vector")
	}
	type expectedOut struct {
		val int64
		buf []int64
	}
	fnMap := make(map[string]*Func, len(prog.Funcs))
	for _, fn := range prog.Funcs {
		fnMap[fn.Name] = fn
	}
	expected := make([]expectedOut, len(vectors))
	for i, vec := range vectors {
		bufCopy := append([]int64(nil), vec.Buf...)
		val, _, err := Eval(prog, vec.Func, vec.Args, bufCopy)
		if err != nil {
			return nil, fmt.Errorf("vmbridge: reference Eval failed on vector %d (%s): %w", i, vec.Func, err)
		}
		expected[i] = expectedOut{val: val, buf: bufCopy}
	}

	tmpDir, err := os.MkdirTemp("", "kuda-vmbridge-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	// 1. GoPkg (Plan 9 .s + purego).
	pkgName := sanitizeIdent(prog.Name, "vmprog")
	pkgDir := filepath.Join(tmpDir, "gopkg")
	gpRes, _, err := CompileGoPkg(prog, pkgDir, pkgName, "example.com/vmbridge_parity")
	if err != nil {
		return nil, err
	}
	var tb strings.Builder
	fmt.Fprintf(&tb, "package %s\n\nimport \"testing\"\n\nfunc TestParity(t *testing.T) {\n", gpRes.PackageName)
	for i, vec := range vectors {
		fn := fnMap[vec.Func]
		goFn := gopkg.ExportGoName(sanitizeIdent(vec.Func, "fn"))
		var argParts []string
		for _, a := range vec.Args {
			argParts = append(argParts, fmt.Sprintf("int64(%d)", a))
		}
		if fn.UsesBuf {
			var elems []string
			for _, v := range vec.Buf {
				elems = append(elems, fmt.Sprintf("%d", v))
			}
			fmt.Fprintf(&tb, "\tbuf%d := []int64{%s}\n", i, strings.Join(elems, ", "))
			argParts = append(argParts, fmt.Sprintf("buf%d", i))
		}
		fmt.Fprintf(&tb, "\tif got := %s(%s); got != %d { t.Fatalf(\"vec %d %s: got %%d want %d\", got) }\n",
			goFn, strings.Join(argParts, ", "), expected[i].val, i, vec.Func, expected[i].val)
		if fn.UsesBuf {
			for bi, bv := range expected[i].buf {
				fmt.Fprintf(&tb, "\tif buf%d[%d] != %d { t.Fatalf(\"vec %d buf[%d]: got %%d want %d\", buf%d[%d]) }\n",
					i, bi, bv, i, bi, bv, i, bi)
			}
		}
	}
	tb.WriteString("}\n")
	if err := os.WriteFile(filepath.Join(pkgDir, "parity_test.go"), []byte(tb.String()), 0o600); err != nil {
		return nil, err
	}
	for _, tc := range []struct {
		label string
		env   []string
		args  []string
	}{
		{"gopkg-asm", []string{"GOWORK=off", "CGO_ENABLED=0"}, []string{"test", "-count=1", "."}},
		{"gopkg-purego", []string{"GOWORK=off", "CGO_ENABLED=0"}, []string{"test", "-tags", "purego", "-count=1", "."}},
	} {
		cmd := exec.Command("go", tc.args...)
		cmd.Dir = pkgDir
		cmd.Env = append(os.Environ(), tc.env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("vmbridge: %s failed: %v\n%s", tc.label, err, string(out))
		}
	}

	// 2. Native C23 (ftlc -O3 --facts, zero_alloc).
	baseSrc, err := LowerToKuda(prog)
	if err != nil {
		return nil, err
	}
	var drv strings.Builder
	drv.WriteString(baseSrc)
	needEmptyBuf := false
	for _, vec := range vectors {
		if fnMap[vec.Func].UsesBuf && len(vec.Buf) == 0 {
			needEmptyBuf = true
			break
		}
	}
	if needEmptyBuf {
		drv.WriteString("\nfn vm_driver_empty_buf(mut s: []mut i64) -> []mut i64 { return s[0..0]; }\n")
	}
	drv.WriteString("\n@target(c23)\npub fn main() -> i32 {\n")
	for i, vec := range vectors {
		fn := fnMap[vec.Func]
		fnName := sanitizeIdent(vec.Func, "fn")
		var args []string
		for _, a := range vec.Args {
			args = append(args, formatI64Lit(a))
		}
		if fn.UsesBuf {
			if len(vec.Buf) == 0 {
				fmt.Fprintf(&drv, "    let mut b%d_back: [1]i64 = [0];\n    let mut b%d: []mut i64 = vm_driver_empty_buf(b%d_back);\n", i, i, i)
			} else {
				var elems []string
				for _, v := range vec.Buf {
					elems = append(elems, formatI64Lit(v))
				}
				fmt.Fprintf(&drv, "    let mut b%d: [%d]i64 = [%s];\n", i, len(vec.Buf), strings.Join(elems, ", "))
			}
			args = append(args, fmt.Sprintf("b%d", i))
		}
		fmt.Fprintf(&drv, "    if %s(%s) != %s { return %d; }\n", fnName, strings.Join(args, ", "), formatI64Lit(expected[i].val), i+1)
		if fn.UsesBuf {
			for bi, bv := range expected[i].buf {
				fmt.Fprintf(&drv, "    if b%d[%d] != %s { return %d; }\n", i, bi, formatI64Lit(bv), 100+i)
			}
		}
	}
	drv.WriteString("    return 0;\n}\n")
	cSrc := drv.String()
	cMod, diags, err := frontend.Compile("vm_parity_c23.kd", []byte(cSrc))
	if err != nil || len(diags) != 0 {
		return nil, fmt.Errorf("vmbridge: c23 driver compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(cSrc), diags))
	}
	ir.OptimizeModule(cMod)
	c23Path := filepath.Join(tmpDir, "vm_parity")
	cRun, err := c23.Run(context.Background(), cMod, c23.BuildOptions{OutputPath: c23Path, NoCache: true})
	if err != nil {
		return nil, fmt.Errorf("vmbridge: c23 Run failed: %w", err)
	}
	if cRun.ExitCode != 0 {
		return nil, fmt.Errorf("vmbridge: c23 parity mismatch exit=%d", cRun.ExitCode)
	}

	// 3. Freestanding WASM32 (magic check + live execution via Node when available).
	wasmBytes, _, err := CompileWASM32(prog)
	if err != nil {
		return nil, err
	}
	if len(wasmBytes) < 8 || !bytes.Equal(wasmBytes[:8], []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}) {
		return nil, fmt.Errorf("vmbridge: emitted WASM32 has invalid magic header")
	}
	wasmExecuted := false
	nodeBin, nerr := exec.LookPath("node")
	if nerr != nil {
		if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
			if _, serr := os.Stat(envNode); serr == nil {
				nodeBin, nerr = envNode, nil
			}
		}
	}
	if nerr == nil {
		type jsVec struct {
			Fn      string   `json:"fn"`
			Args    []string `json:"args"`
			UsesBuf bool     `json:"uses_buf"`
			Buf     []string `json:"buf"`
			Want    string   `json:"want"`
			WantBuf []string `json:"want_buf"`
		}
		jvecs := make([]jsVec, len(vectors))
		for i, vec := range vectors {
			fn := fnMap[vec.Func]
			jargs := make([]string, len(vec.Args))
			for j, a := range vec.Args {
				jargs[j] = strconv.FormatInt(a, 10)
			}
			jbuf := make([]string, len(vec.Buf))
			for j, v := range vec.Buf {
				jbuf[j] = strconv.FormatInt(v, 10)
			}
			jwbuf := make([]string, len(expected[i].buf))
			for j, v := range expected[i].buf {
				jwbuf[j] = strconv.FormatInt(v, 10)
			}
			jvecs[i] = jsVec{
				Fn:      sanitizeIdent(vec.Func, "fn"),
				Args:    jargs,
				UsesBuf: fn.UsesBuf,
				Buf:     jbuf,
				Want:    strconv.FormatInt(expected[i].val, 10),
				WantBuf: jwbuf,
			}
		}
		vecJSON, err := json.Marshal(jvecs)
		if err != nil {
			return nil, err
		}
		pw := filepath.Join(tmpDir, "vm.wasm")
		pv := filepath.Join(tmpDir, "vecs.json")
		pj := filepath.Join(tmpDir, "verify_wasm.js")
		if err := os.WriteFile(pw, wasmBytes, 0o600); err != nil {
			return nil, err
		}
		if err := os.WriteFile(pv, vecJSON, 0o600); err != nil {
			return nil, err
		}
		js := `
const fs = require("fs");
const wasmBytes = fs.readFileSync(process.argv[2]);
const vecs = JSON.parse(fs.readFileSync(process.argv[3], "utf8"));
const exp = new WebAssembly.Instance(new WebAssembly.Module(wasmBytes)).exports;
const base = 1024;
for (let i = 0; i < vecs.length; i++) {
  const v = vecs[i];
  const args = v.args.map((s) => BigInt(s));
  if (v.uses_buf) {
    if (exp.memory) {
      const need = base + v.buf.length * 8 + 16;
      while (exp.memory.buffer.byteLength < need) exp.memory.grow(1);
      const dv = new DataView(exp.memory.buffer);
      for (let j = 0; j < v.buf.length; j++) {
        dv.setBigInt64(base + j * 8, BigInt(v.buf[j]), true);
      }
    }
    args.push(BigInt(base) | (BigInt(v.buf.length) << 32n));
  }
  const got = BigInt.asIntN(64, exp[v.fn](...args));
  const want = BigInt(v.want);
  if (got !== want) {
    throw new Error("vec " + i + " " + v.fn + ": got " + got + " want " + want);
  }
  if (v.uses_buf && v.want_buf.length > 0) {
    const dv = new DataView(exp.memory.buffer);
    for (let j = 0; j < v.want_buf.length; j++) {
      const gotB = dv.getBigInt64(base + j * 8, true);
      const wantB = BigInt(v.want_buf[j]);
      if (gotB !== wantB) {
        throw new Error("vec " + i + " " + v.fn + " buf[" + j + "]: got " + gotB + " want " + wantB);
      }
    }
  }
}
console.log("VM_WASM_ALL_OK");
`
		if err := os.WriteFile(pj, []byte(js), 0o600); err != nil {
			return nil, err
		}
		out, err := exec.Command(nodeBin, pj, pw, pv).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "VM_WASM_ALL_OK") {
			return nil, fmt.Errorf("vmbridge: wasm32 parity check failed: %v\n%s", err, string(out))
		}
		wasmExecuted = true
	}

	fallback := ""
	if strings.HasPrefix(gpRes.FTLCVersion, "purego-fallback: ") {
		fallback = strings.TrimPrefix(gpRes.FTLCVersion, "purego-fallback: ")
	}
	return &ParityReport{
		Vectors:         len(vectors),
		GoPkgAsmKernels: len(gpRes.AsmKernels),
		GoPkgTextBytes:  gpRes.TotalTextBytes,
		GoPkgFallback:   fallback,
		C23BinaryBytes:  cRun.Build.BinarySize,
		C23ZeroAlloc:    cRun.Build.AllZeroAlloc,
		WASMBytes:       len(wasmBytes),
		WASMExecuted:    wasmExecuted,
		MatchedAll:      true,
	}, nil
}
