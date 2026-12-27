package frontend_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestErrorUnionWideningAndExhaustiveMatch(t *testing.T) {
	// Positive: canonical deduplication, A -> A | B ? widening, exhaustive match, explicit let _ discard.
	goodSrc := `pkg errs

enum ErrA { Fail }
enum ErrB { Bad }

pub func step_a() -> i64 ! ErrA {
    return 42;
}

pub func widen_ab() -> i64 ! (ErrB | ErrA | ErrA) {
    let v = step_a()?;
    return v;
}

pub func handle_all() -> i64 {
    let _ignored = step_a();
    let r = widen_ab();
    return match r {
        Result.Ok(v) => v,
        ErrA.Fail => -1,
        ErrB.Bad => -2,
    };
}
`
	file, parseDiags, err := frontend.Parse("good_err.kd", []byte(goodSrc))
	if err != nil || len(parseDiags) > 0 {
		t.Fatalf("Parse good_err.kd failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(goodSrc), parseDiags))
	}
	info, diags := frontend.CheckErrorUnions(file)
	if len(diags) > 0 {
		t.Fatalf("expected 0 diagnostics on valid error union program, got:\n%s", frontend.RenderDiagnostics([]byte(goodSrc), diags))
	}
	widen := info.FuncUnions["widen_ab"]
	if widen == nil || len(widen.Variants) != 2 || widen.Variants[0].Name != "ErrA" || widen.Variants[1].Name != "ErrB" {
		t.Fatalf("expected canonical sorted deduped [ErrA, ErrB], got %+v", widen)
	}
	if widen.Variants[0].Tag != 1 || widen.Variants[1].Tag != 2 || widen.TagType != "uint8_t" {
		t.Fatalf("unexpected tags/tagType: %+v", widen)
	}
	if len(info.WideningChecks) != 1 || !info.WideningChecks[0].Valid {
		t.Fatalf("expected 1 valid widening check, got %+v", info.WideningChecks)
	}

	// Negative cases: KD3201, KD3202, KD3203.
	negCases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "KD3201_non_exhaustive_match",
			code: "KD3201",
			src: `pkg errs
enum ErrA { Fail }
enum ErrB { Bad }
pub func f() -> i64 ! (ErrA | ErrB) { return 0; }
pub func g() -> i64 {
    let r = f();
    return match r {
        Result.Ok(v) => v,
        ErrA.Fail => -1,
    };
}
`,
		},
		{
			name: "KD3202_incompatible_try_widening",
			code: "KD3202",
			src: `pkg errs
enum ErrA { Fail }
enum ErrB { Bad }
enum ErrC { Timeout }
pub func leaf() -> i64 ! ErrC { return 0; }
pub func caller() -> i64 ! (ErrA | ErrB) {
    let x = leaf()?;
    return x;
}
`,
		},
		{
			name: "KD3203_discarded_error_union",
			code: "KD3203",
			src: `pkg errs
enum ErrA { Fail }
pub func leaf() -> i64 ! ErrA { return 0; }
pub func caller() -> i64 {
    leaf();
    return 1;
}
`,
		},
	}

	for _, tc := range negCases {
		t.Run(tc.name, func(t *testing.T) {
			f, pdiags, perr := frontend.Parse(tc.name+".kd", []byte(tc.src))
			if perr != nil || len(pdiags) > 0 {
				t.Fatalf("Parse failed: %v\n%s", perr, frontend.RenderDiagnostics([]byte(tc.src), pdiags))
			}
			_, ds := frontend.CheckErrorUnions(f)
			if !errUnsafeHasCode(ds, tc.code) {
				t.Fatalf("expected %s, got:\n%s", tc.code, frontend.RenderDiagnostics([]byte(tc.src), ds))
			}
		})
	}
}

func TestUnsafeLatticeAndTransitivePropagation(t *testing.T) {
	// Positive: exact least-privilege rows, parent /unsafe subsuming all 4 children,
	// and @audited_unsafe safe wrapper allowing pure caller.
	goodSrc := `pkg uok

extern "C" func c_ext_ping(x: i32) -> i32;

pub func read_ptr(p: *i64) -> i64 uses /unsafe/raw:ro {
    return *p;
}

pub func call_ffi() -> i32 uses /unsafe/ffi:ctl {
    return c_ext_ping(7);
}

pub func mmio_rw(addr: u64, val: u32) -> u32 uses /unsafe/mmio:rw {
    volatile_store(addr, val);
    return volatile_load(addr);
}

pub func barrier() uses /unsafe/asm:ctl {
    asm.barrier();
}

pub func god_mode(p: *i64, addr: u64) -> i64 uses /unsafe:ctl {
    let _x = c_ext_ping(1);
    volatile_store(addr, 2);
    asm.barrier();
    return *p;
}

@audited_unsafe
pub func safe_peek(p: *i64) -> i64 uses /unsafe/raw:ro {
    return *p;
}

pub func pure_caller(p: *i64) -> i64 {
    return safe_peek(p);
}
`
	f, pdiags, err := frontend.Parse("uok.kd", []byte(goodSrc))
	if err != nil || len(pdiags) > 0 {
		t.Fatalf("Parse uok.kd failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(goodSrc), pdiags))
	}
	if ds := frontend.CheckUnsafeLattice(f); len(ds) > 0 {
		t.Fatalf("expected 0 diagnostics on valid /unsafe lattice, got:\n%s", frontend.RenderDiagnostics([]byte(goodSrc), ds))
	}

	// Negative cases: KD4301, KD4302, KD4303, KD4304 + mode escalation + transitive pure caller.
	negCases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "KD4301_raw_deref",
			code: "KD4301",
			src: `pkg u
pub func load(p: *i64) -> i64 {
    return *p;
}
`,
		},
		{
			name: "KD4301_raw_ro_write_denied",
			code: "KD4301",
			src: `pkg u
pub func store(p: *mut i64, v: i64) uses /unsafe/raw:ro {
    *p = v;
}
`,
		},
		{
			name: "KD4301_transitive_pure_caller",
			code: "KD4301",
			src: `pkg u
pub func inner(p: *i64) -> i64 uses /unsafe/raw:ro {
    return *p;
}
pub func outer(p: *i64) -> i64 {
    return inner(p);
}
`,
		},
		{
			name: "KD4302_extern_c_without_ffi",
			code: "KD4302",
			src: `pkg u
extern "C" func puts(s: str) -> i32;
pub func hi() {
    puts("hi");
}
`,
		},
		{
			name: "KD4302_unsafe_ro_cannot_call_ffi",
			code: "KD4302",
			src: `pkg u
extern "C" func puts(s: str) -> i32;
pub func hi() uses /unsafe:ro {
    puts("hi");
}
`,
		},
		{
			name: "KD4303_volatile_without_mmio",
			code: "KD4303",
			src: `pkg u
pub func peek(addr: u64) -> u32 {
    return volatile_load(addr);
}
`,
		},
		{
			name: "KD4304_asm_without_asm_cap",
			code: "KD4304",
			src: `pkg u
pub func fence() {
    asm.barrier();
}
`,
		},
	}

	for _, tc := range negCases {
		t.Run(tc.name, func(t *testing.T) {
			nf, npd, nerr := frontend.Parse(tc.name+".kd", []byte(tc.src))
			if nerr != nil || len(npd) > 0 {
				t.Fatalf("Parse failed: %v\n%s", nerr, frontend.RenderDiagnostics([]byte(tc.src), npd))
			}
			ds := frontend.CheckUnsafeLattice(nf)
			if !errUnsafeHasCode(ds, tc.code) {
				t.Fatalf("expected %s, got:\n%s", tc.code, frontend.RenderDiagnostics([]byte(tc.src), ds))
			}
		})
	}
}

func errUnsafeHasCode(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestEmitC23ErrorUnionAndVolatileMMIOLiveFTLC(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	euCode, err := c23.EmitErrorUnionC23(c23.ErrorUnionCSpec{
		Name:    "ResI64AB",
		OkCType: "int64_t",
		Variants: []c23.ErrorVariantCSpec{
			{Name: "ErrA", Tag: 1, CType: "int32_t"},
			{Name: "ErrB", Tag: 2, CType: ""},
		},
		SizeBytes: 16,
	})
	if err != nil {
		t.Fatalf("EmitErrorUnionC23: %v", err)
	}
	protos := c23.EmitExternCPrototypesC23([]*ir.ExternDecl{
		{
			Name:   "kd_ext_id",
			ABI:    "C",
			Params: []ir.Local{{Name: "v", Type: ir.TyI32}},
			Ret:    ir.TyI32,
		},
	})
	cSrc := strings.Join([]string{
		"#include <stdbool.h>",
		"#include <stddef.h>",
		"#include <stdint.h>",
		"#include <stdio.h>",
		"#include <stdatomic.h>",
		c23.EmitUnsafeHelpersC23(),
		euCode,
		protos,
		"int32_t kd_ext_id(int32_t v) { return v + 1; }",
		`int main(void) {
  ResI64AB ok = ResI64AB_ok(42);
  ResI64AB ea = ResI64AB_err_ErrA(7);
  ResI64AB eb = ResI64AB_err_ErrB();
  uint32_t reg = 0;
  kd_volatile_store_u32(&reg, 0x12345678u);
  kd_compiler_barrier();
  uint32_t got = kd_volatile_load_u32(&reg);
  printf("ok=%d:%lld ea=%u:%d eb=%u unwrap=%lld mmio=0x%x ffi=%d\n",
         ResI64AB_is_ok(&ok), (long long)ok.payload.ok,
         (unsigned)ea.tag, (int)ea.payload.err_ErrA,
         (unsigned)eb.tag, (long long)ResI64AB_unwrap_or(&ea, -99),
         (unsigned)got, (int)kd_ext_id(41));
  return 0;
}
`,
	}, "\n")

	tmp := t.TempDir()
	cPath := filepath.Join(tmp, "unsafe_test.c")
	binPath := filepath.Join(tmp, "unsafe_test")
	factsPath := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cPath, []byte(cSrc), 0o644); err != nil {
		t.Fatalf("write C source: %v", err)
	}
	cmd := exec.Command(ftlc, "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--cache=off", "--facts="+factsPath, "-o", binPath, cPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s\nC:\n%s", err, string(out), cSrc)
	}
	factsBytes, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatalf("read facts.json: %v", err)
	}
	var facts map[string]any
	if err := json.Unmarshal(factsBytes, &facts); err != nil {
		t.Fatalf("parse facts.json: %v\n%s", err, string(factsBytes))
	}
	if allocs, exists := facts["allocates"]; exists && allocs != nil {
		t.Fatalf("expected zero heap allocations in C23 unsafe helpers, got allocates=%v", allocs)
	}
	runOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("execute unsafe_test failed: %v\n%s", err, string(runOut))
	}
	want := "ok=1:42 ea=1:7 eb=2 unwrap=-99 mmio=0x12345678 ffi=42"
	got := strings.TrimSpace(string(bytes.TrimSpace(runOut)))
	if got != want {
		t.Fatalf("runtime mismatch:\n got: %q\nwant: %q", got, want)
	}
	t.Logf("ftlc C23 errors+unsafe verified (zero_alloc=true): %s", got)
}
