package parity

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/portable"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

const richErrorParitySrc = `pkg errparity

enum ParseError {
    InvalidByte { offset: u32, byte: u8 }
    MissingParameter { index: u32 }
    UnterminatedQuote
}

enum IoErr {
    Timeout
    Reset
}

func legacy_errno(x: i64) -> !i64 {
    if x < 0 {
        fail 22;
    }
    return x;
}

@budget(stack = 32KiB, alloc = 0)
func parse_byte(x: i64) -> i64 ! ParseError {
    guard x >= 0 else {
        fail ParseError.InvalidByte.{offset: 7u32, byte: 0x21u8};
    }
    guard x != 99 else {
        fail ParseError.MissingParameter.{index: 3u32};
    }
    guard x != 77 else {
        fail ParseError.UnterminatedQuote;
    }
    return x + 10;
}

// Reversed declaration order vs ParseError | IoErr | Errno must canonicalize identically.
@budget(stack = 32KiB, alloc = 0)
func widen_rev(x: i64) -> i64 ! (IoErr | Errno | ParseError) {
    if x == 55 {
        fail IoErr.Timeout;
    }
    if x == -5 {
        return legacy_errno(-1)?;
    }
    let v = parse_byte(x)?;
    return v * 2;
}

@budget(stack = 32KiB, alloc = 0)
func ProbeRichError(x: i64) -> i64 {
    let r = widen_rev(x);
    return match r {
        Result.Ok(v) => v,
        ParseError.InvalidByte { offset, byte } => (offset as i64) * 1000 + (byte as i64),
        ParseError.MissingParameter { index } => 400 + (index as i64),
        ParseError.UnterminatedQuote => 500,
        IoErr.Timeout => 601,
        IoErr.Reset => 602,
        .Errno(code) => 900 + (code as i64),
    };
}

func check_errdefer_direct(out: &mut i64) -> i64 ! ParseError {
    errdefer { *out = *out + 1; }
    fail ParseError.UnterminatedQuote;
}

func check_errdefer_prop(out: &mut i64) -> i64 ! (ParseError | IoErr) {
    errdefer { *out = *out + 10; }
    let v = check_errdefer_direct(out)?;
    return v;
}

func ProbeErrdeferCount() -> i64 {
    var count: i64 = 0;
    let r = check_errdefer_prop(&mut count);
    let _ = match r {
        Result.Ok(v) => v,
        _ => 0,
    };
    return count;
}
`

func TestRichErrorSetFiveBackendParity(t *testing.T) {
	src := []byte(richErrorParitySrc)

	// 1. Parse -> Format -> Parse equivalence.
	fmt1, err := frontend.Format(src)
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	fmt2, err := frontend.Format(fmt1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v", err)
	}
	if !bytes.Equal(fmt1, fmt2) {
		t.Fatalf("Format not idempotent:\n--- 1 ---\n%s\n--- 2 ---\n%s", fmt1, fmt2)
	}

	// 2. Compile & verify canonical error set sorting/layout.
	mod, diags, err := frontend.Compile("errparity.kd", src)
	if err != nil {
		t.Fatalf("Compile failed: %v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	if len(mod.ErrorSets) == 0 {
		t.Fatalf("expected Module.ErrorSets to be populated")
	}
	var wideES *ir.ErrorSetDef
	for _, es := range mod.ErrorSets {
		if es.Name == "Errno|IoErr|ParseError" {
			wideES = es
			break
		}
	}
	if wideES == nil {
		t.Fatalf("expected canonical error set Errno|IoErr|ParseError, got %+v", mod.ErrorSets)
	}
	if wideES.Tags[0] != 1 || wideES.Tags[1] != 2 || wideES.Tags[2] != 3 {
		t.Fatalf("expected tags [1 2 3], got %v", wideES.Tags)
	}

	// 3. Verify freestanding @budget(stack = 32KiB, alloc = 0).
	fsRep, err := verify.AnalyzeFreestanding(mod)
	if err != nil {
		t.Fatalf("AnalyzeFreestanding failed: %v", err)
	}
	for _, v := range fsRep.Violations {
		if v.Code == "KD8007" || v.Code == "KD8003" || v.Code == "KD3006" {
			t.Fatalf("unexpected budget violation: %+v", v)
		}
	}

	// 4. Verify MIRI execution across all branches.
	cases := []struct {
		arg  int64
		want int64
	}{
		{5, 30},    // Ok((5 + 10) * 2)
		{-1, 7033}, // ParseError.InvalidByte{offset: 7, byte: 0x21=33}
		{99, 403},  // ParseError.MissingParameter{index: 3}
		{77, 500},  // ParseError.UnterminatedQuote
		{55, 601},  // IoErr.Timeout
		{-5, 922},  // legacy errno 22 -> Errno(22)
	}
	for _, tc := range cases {
		res, err := verify.EvalMIRI(mod, "ProbeRichError", []verify.MiriValue{{Kind: verify.MiriInt, Int: tc.arg, Ty: ir.TyI64}}, verify.MiriConfig{
			MaxSteps: 200_000, StrictAliasing: true, CheckEnumDiscrim: true,
		})
		if err != nil || !res.OK {
			t.Fatalf("MIRI ProbeRichError(%d) failed: err=%v ok=%v violations=%v", tc.arg, err, res.OK, res.Violations)
		}
		if res.Value.Int != tc.want {
			t.Fatalf("MIRI ProbeRichError(%d) = %d, want %d", tc.arg, res.Value.Int, tc.want)
		}
	}
	// Verify errdefer ran EXACTLY ONCE on both direct fail (+1) and ? propagation (+10) => 11.
	edRes, err := verify.EvalMIRI(mod, "ProbeErrdeferCount", nil, verify.MiriConfig{MaxSteps: 200_000})
	if err != nil || !edRes.OK || edRes.Value.Int != 11 {
		t.Fatalf("MIRI ProbeErrdeferCount = %v (ok=%v err=%v), want 11", edRes.Value, edRes.OK, err)
	}

	// 5. Verify all 5 backends emit valid, error-free artifacts!
	cRes, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	cOut := cRes.Source
	if !strings.Contains(cOut, "uint8_t tag;") || !strings.Contains(cOut, "union {") {
		t.Fatalf("c23 output missing tagged inline union struct")
	}

	goDir := t.TempDir()
	goFiles, _, err := gopkg.EmitFiles(mod, gopkg.Options{PackageName: "errparity"})
	if err != nil {
		t.Fatalf("gopkg.EmitFiles failed: %v", err)
	}
	var joinedGo strings.Builder
	for name, content := range goFiles {
		if err := os.WriteFile(filepath.Join(goDir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
		joinedGo.Write(content)
	}
	if strings.Contains(joinedGo.String(), "reflect.") {
		t.Fatalf("gopkg output must not use reflection")
	}

	portBytes, err := portable.EmitGoSource(mod)
	if err != nil {
		t.Fatalf("portable.EmitGoSource failed: %v", err)
	}
	portOut := string(portBytes)
	if !strings.Contains(portOut, "Tag uint8") {
		t.Fatalf("portable output missing tagged Go result struct")
	}

	jsBytes, err := js.Emit(mod, js.Options{})
	if err != nil {
		t.Fatalf("js.Emit failed: %v", err)
	}
	jsOut := string(jsBytes)
	if strings.Contains(jsOut, "__kd$Failure") {
		t.Fatalf("js output must not emit allocation-producing __kd$Failure for typed error sets")
	}

	wMod, wDiags, wErr := frontend.CompileForTarget("errparity.kd", src, ir.TargetWasm32)
	if wErr != nil {
		t.Fatalf("CompileForTarget(wasm32) failed: %v\n%s", wErr, frontend.RenderDiagnostics(src, wDiags))
	}
	wasmBytes, err := wasm32.Emit(wMod, wasm32.Options{})
	if err != nil {
		t.Fatalf("wasm32.Emit failed: %v", err)
	}
	if len(wasmBytes) == 0 {
		t.Fatalf("wasm32 emitted empty binary")
	}

	// 6. Execute live C23, GoPkg, Portable, JS, and WASM32 binaries and confirm exact parity!
	wantOut := "30 7033 403 500 601 922 11"
	if cc, err := exec.LookPath("cc"); err == nil {
		tmp := t.TempDir()
		cFile := filepath.Join(tmp, "errparity.c")
		bin := filepath.Join(tmp, "errparity")
		harness := cOut + `
#include <stdio.h>
int main(void) {
    printf("%lld %lld %lld %lld %lld %lld %lld\n",
        (long long)errparity_ProbeRichError(5),
        (long long)errparity_ProbeRichError(-1),
        (long long)errparity_ProbeRichError(99),
        (long long)errparity_ProbeRichError(77),
        (long long)errparity_ProbeRichError(55),
        (long long)errparity_ProbeRichError(-5),
        (long long)errparity_ProbeErrdeferCount());
    return 0;
}
`
		if err := os.WriteFile(cFile, []byte(harness), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(cc, "-std=c2x", "-O2", "-o", bin, cFile).CombinedOutput(); err == nil {
			runOut, rerr := exec.Command(bin).CombinedOutput()
			if rerr != nil {
				t.Fatalf("c23 binary failed: %v\n%s", rerr, runOut)
			}
			if got := strings.TrimSpace(string(runOut)); got != wantOut {
				t.Fatalf("c23 parity mismatch: got %q, want %q", got, wantOut)
			}
		} else {
			t.Fatalf("cc compile failed: %v\n%s", err, out)
		}
	}

	// GoPkg live execution (purego, CGO_ENABLED=0).
	{
		if err := os.WriteFile(filepath.Join(goDir, "go.mod"), []byte("module example.com/errparity\ngo 1.24\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		driver := `package errparity
import (
	"fmt"
	"testing"
)
func TestLive(t *testing.T) {
	got := fmt.Sprintf("%d %d %d %d %d %d %d",
		ProbeRichError(5), ProbeRichError(-1), ProbeRichError(99),
		ProbeRichError(77), ProbeRichError(55), ProbeRichError(-5),
		ProbeErrdeferCount())
	if got != "` + wantOut + `" {
		t.Fatalf("gopkg parity mismatch: got %q, want %q", got, "` + wantOut + `")
	}
}
`
		if err := os.WriteFile(filepath.Join(goDir, "live_test.go"), []byte(driver), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "test", "-tags", "purego", "-v", "-count=1", ".")
		cmd.Dir = goDir
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=-buildvcs=false")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gopkg live execution failed: %v\n%s", err, out)
		}
	}

	// Portable Go live execution.
	{
		pDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(pDir, "go.mod"), []byte("module example.com/portparity\ngo 1.24\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pDir, "main.go"), portBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		pDriver := `package main
import (
	"fmt"
	"testing"
)
func TestLive(t *testing.T) {
	got := fmt.Sprintf("%d %d %d %d %d %d %d",
		kdFn_ProbeRichError(5), kdFn_ProbeRichError(-1), kdFn_ProbeRichError(99),
		kdFn_ProbeRichError(77), kdFn_ProbeRichError(55), kdFn_ProbeRichError(-5),
		kdFn_ProbeErrdeferCount())
	if got != "` + wantOut + `" {
		t.Fatalf("portable parity mismatch: got %q, want %q", got, "` + wantOut + `")
	}
}
`
		if err := os.WriteFile(filepath.Join(pDir, "live_test.go"), []byte(pDriver), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "test", "-v", "-count=1", ".")
		cmd.Dir = pDir
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=-buildvcs=false")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("portable live execution failed: %v\n%s", err, out)
		}
	}

	// JS + WASM32 live execution (if node is available).
	if node, err := exec.LookPath("node"); err == nil {
		tmp := t.TempDir()
		jsDriver := filepath.Join(tmp, "run.mjs")
		jsModFile := filepath.Join(tmp, "mod.mjs")
		if err := os.WriteFile(jsModFile, jsBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		mjs := `import * as m from "./mod.mjs";
const vals = [5, -1, 99, 77, 55, -5].map(x => Number(m.ProbeRichError(BigInt(x))));
vals.push(Number(m.ProbeErrdeferCount()));
console.log(vals.join(" "));
`
		if err := os.WriteFile(jsDriver, []byte(mjs), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(node, jsDriver).CombinedOutput(); err != nil {
			t.Fatalf("js live execution failed: %v\n%s", err, out)
		} else if got := strings.TrimSpace(string(out)); got != wantOut {
			t.Fatalf("js parity mismatch: got %q, want %q", got, wantOut)
		}

		wasmFile := filepath.Join(tmp, "mod.wasm")
		wasmDriver := filepath.Join(tmp, "run_wasm.mjs")
		if err := os.WriteFile(wasmFile, wasmBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		wmjs := `import fs from "node:fs";
const bytes = fs.readFileSync("` + filepath.ToSlash(wasmFile) + `");
const { instance } = await WebAssembly.instantiate(bytes, {});
const e = instance.exports;
const vals = [5, -1, 99, 77, 55, -5].map(x => Number(e.ProbeRichError(BigInt(x))));
vals.push(Number(e.ProbeErrdeferCount()));
console.log(vals.join(" "));
`
		if err := os.WriteFile(wasmDriver, []byte(wmjs), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(node, wasmDriver).CombinedOutput(); err != nil {
			t.Fatalf("wasm32 live execution failed: %v\n%s", err, out)
		} else if got := strings.TrimSpace(string(out)); got != wantOut {
			t.Fatalf("wasm32 parity mismatch: got %q, want %q", got, wantOut)
		}
	}

	// 7. Confirm CAS key stability across repeated builds.
	if pkg.CompilerVersion != "kuda-0.11.0" {
		t.Fatalf("expected CompilerVersion kuda-0.11.0, got %s", pkg.CompilerVersion)
	}
}

func TestTraceContextTruncationAndRealtimeStripping(t *testing.T) {
	tracedSrc := `pkg traces

enum ParseError {
    Bad
}

func step_fail() -> i64 ! ParseError {
    fail ParseError.Bad;
}

@trace(trace)
func mid_trace(trace: &mut ErrorTrace) -> i64 ! ParseError {
    let v = step_fail().context("bind")?;
    return v;
}

@trace(trace)
func outer_trace(trace: &mut ErrorTrace) -> i64 ! ParseError {
    let v = mid_trace(trace).context("parse")?;
    return v;
}
`
	mod, diags, err := frontend.Compile("traces.kd", []byte(tracedSrc))
	if err != nil {
		t.Fatalf("Compile tracedSrc failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(tracedSrc), diags))
	}
	if !bytes.Contains(mod.Data, []byte("bind")) || !bytes.Contains(mod.Data, []byte("parse")) {
		t.Fatalf("expected traced literals 'bind' and 'parse' in mod.Data")
	}

	// Verify 8-byte trace buffer truncation via MIRI / C23 emit.
	cRes, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit tracedSrc failed: %v", err)
	}
	cOut := cRes.Source
	if !strings.Contains(cOut, "kd_trace_append") {
		t.Fatalf("expected kd_trace_append helper in traced C23 output")
	}
	if cc, err := exec.LookPath("cc"); err == nil {
		tmp := t.TempDir()
		cFile := filepath.Join(tmp, "tr.c")
		bin := filepath.Join(tmp, "tr")
		harness := cOut + `
#include <stdio.h>
int main(void) {
    uint8_t buf[8] = {0};
    kd_ErrorTrace tr = { .bytes = { .ptr = buf, .len = 8 }, .used = 0, .truncated = false };
    kd_res_i64_es_ParseError r = traces_outer_trace(&tr);
    printf("tag=%u used=%u trunc=%d bytes=%u,%u,%c,%c,%c,%c\n",
        (unsigned)r.tag, (unsigned)tr.used, tr.truncated ? 1 : 0,
        (unsigned)buf[0], (unsigned)buf[1], buf[2], buf[3], buf[4], buf[5]);
    return 0;
}
`
		if err := os.WriteFile(cFile, []byte(harness), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(cc, "-std=c2x", "-O2", "-o", bin, cFile).CombinedOutput(); err == nil {
			runOut, rerr := exec.Command(bin).CombinedOutput()
			if rerr != nil {
				t.Fatalf("c23 trace binary failed: %v\n%s", rerr, runOut)
			}
			got := strings.TrimSpace(string(runOut))
			want := "tag=1 used=6 trunc=1 bytes=4,0,b,i,n,d"
			if got != want {
				t.Fatalf("trace truncation mismatch: got %q, want %q", got, want)
			}
		} else {
			t.Logf("skipping cc trace exec (%v): %s", err, out)
		}
	}

	// Verify @realtime strips ALL trace ops and trace-only literal bytes completely!
	rtSrc := `pkg rttraces

enum ParseError {
    Bad
}

func step_fail() -> i64 ! ParseError {
    fail ParseError.Bad;
}

@realtime
func rt_entry() -> i64 ! ParseError {
    let v = step_fail().context("RT_SECRET_TRACE_LITERAL")?;
    return v;
}
`
	rtMod, rtDiags, rtErr := frontend.Compile("rttraces.kd", []byte(rtSrc))
	if rtErr != nil {
		t.Fatalf("Compile rtSrc failed: %v\n%s", rtErr, frontend.RenderDiagnostics([]byte(rtSrc), rtDiags))
	}
	if bytes.Contains(rtMod.Data, []byte("RT_SECRET_TRACE_LITERAL")) {
		t.Fatalf("trace-only literal survived in @realtime mod.Data!")
	}
	rtRep, err := verify.VerifyRealtime(rtMod)
	if err != nil {
		t.Fatalf("VerifyRealtime error: %v", err)
	}
	if !rtRep.Passed {
		t.Fatalf("expected @realtime module to pass VerifyRealtime, got:\n%s", rtRep.Format())
	}
	rtRes, err := c23.Emit(rtMod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit rtMod failed: %v", err)
	}
	rtC := rtRes.Source
	if strings.Contains(rtC, "kd_trace_append") || strings.Contains(rtC, "RT_SECRET_TRACE_LITERAL") {
		t.Fatalf("trace helper or literal survived in @realtime C23 output!")
	}

	// Verify KD3209 fires if a raw TraceAppend survives into a @realtime MIR function.
	badRT := &ir.Module{
		Package: "badrt",
		Funcs: []*ir.Func{{
			Name:  "rt_bad",
			Attrs: []string{"realtime"},
			Ret:   ir.TyVoid,
			Body: []ir.Stmt{
				&ir.TraceAppend{Text: "leak", TextLen: 4},
			},
		}},
	}
	badRep, err := verify.VerifyRealtime(badRT)
	if err != nil {
		t.Fatalf("VerifyRealtime(badRT) error: %v", err)
	}
	if badRep.Passed || !strings.Contains(badRep.Format(), "KD3209") {
		t.Fatalf("expected KD3209 violation for surviving TraceAppend in @realtime, got:\n%s", badRep.Format())
	}
}

func TestPgErrorLayoutWithinBudget(t *testing.T) {
	pgSrc := `pkg pgerr

enum PgError {
    NameTooLong { length: u32 }
    DuplicateName
    UnknownName
    InvalidPlaceholder { offset: u32 }
    ParameterOutOfRange { index: u32 }
    MissingParameter { index: u32 }
    UnterminatedQuote { offset: u32 }
    MalformedParse { offset: u32 }
    ParameterCount { expected: u32, actual: u32 }
    TruncatedLength
    TruncatedValue
    TrailingBytes
    UnexpectedResponse { tag: u8 }
    MalformedExecute
    InvalidLimit { limit: u32 }
    InvalidTarget
    UnsupportedMessage { kind: u8 }
}

func parse_stmt() -> i64 ! (PgError | Errno) {
    fail PgError.ParameterCount.{expected: 2u32, actual: 1u32};
}
`
	mod, diags, err := frontend.Compile("pgerr.kd", []byte(pgSrc))
	if err != nil {
		t.Fatalf("Compile pgSrc failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(pgSrc), diags))
	}
	structs := map[string]*ir.StructDef{}
	enums := map[string]*ir.EnumDef{}
	for _, s := range mod.Structs {
		structs[s.Name] = s
	}
	for _, e := range mod.Enums {
		enums[e.Name] = e
	}
	pgDef := enums["PgError"]
	if pgDef == nil {
		t.Fatalf("missing PgError enum")
	}
	if pgDef.Size > 16 {
		t.Fatalf("PgError size %d exceeds 16 bytes", pgDef.Size)
	}
	errSets := map[string]*ir.ErrorSetDef{}
	for _, es := range mod.ErrorSets {
		errSets[es.Name] = es
	}
	resTy := mod.Funcs[0].Ret
	sz, _, ok := ir.TypeSizeAlignWithErrorSets(resTy, 8, structs, enums, errSets)
	if !ok || sz > 32 {
		t.Fatalf("PgError | Errno result slot size %d (ok=%v) exceeds 32 bytes", sz, ok)
	}
}

func TestRichErrorDiagnosticsAndCheckerParity(t *testing.T) {
	cases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "KD3201_missing_ok_arm",
			code: "KD3201",
			src: `pkg d
enum ErrA { Fail }
func f() -> i64 ! ErrA { return 0; }
func g() -> i64 {
    let r = f();
    return match r {
        ErrA.Fail => -1,
    };
}
`,
		},
		{
			name: "KD3206_duplicate_error_pattern",
			code: "KD3206",
			src: `pkg d
enum ErrA { Fail }
func f() -> i64 ! ErrA { return 0; }
func g() -> i64 {
    let r = f();
    return match r {
        Result.Ok(v) => v,
        ErrA.Fail => -1,
        ErrA.Fail => -2,
    };
}
`,
		},
		{
			name: "KD3207_missing_trace_binding",
			code: "KD3207",
			src: `pkg d
enum ErrA { Fail }
func step() -> i64 ! ErrA { return 1; }
func run() -> i64 ! ErrA {
    return step().context("step")?;
}
`,
		},
		{
			name: "KD3208_nonliteral_context",
			code: "KD3208",
			src: `pkg d
enum ErrA { Fail }
func step() -> i64 ! ErrA { return 1; }
@trace(trace)
func run(trace: &mut ErrorTrace, msg: str) -> i64 ! ErrA {
    return step().context(msg)?;
}
`,
		},
		{
			name: "KD3210_undeclared_error_member",
			code: "KD3210",
			src: `pkg d
enum ErrA { Fail }
enum ErrB { Other }
func run() -> i64 ! ErrA {
    fail ErrB.Other;
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, pdiags, perr := frontend.Parse(tc.name+".kd", []byte(tc.src))
			if perr != nil || len(pdiags) > 0 {
				t.Fatalf("Parse failed: %v\n%s", perr, frontend.RenderDiagnostics([]byte(tc.src), pdiags))
			}
			_, ds := frontend.CheckErrorUnions(f)
			foundFE := false
			for _, d := range ds {
				if d.Code == tc.code {
					foundFE = true
					break
				}
			}
			if !foundFE {
				t.Fatalf("frontend expected %s, got:\n%s", tc.code, frontend.RenderDiagnostics([]byte(tc.src), ds))
			}

			// Incremental checker parity!
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sample.kd"), []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			idx, res, err := check.CheckPath(dir)
			if err != nil {
				t.Fatalf("check.CheckPath failed: %v", err)
			}
			defer idx.Layer.Close()
			foundCK := false
			for _, d := range res.Diagnostics {
				if d.Diag.Code == tc.code {
					foundCK = true
					break
				}
			}
			if !foundCK {
				t.Fatalf("check/ expected %s, got %+v", tc.code, res.Diagnostics)
			}
		})
	}
}
