package frontend_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func mustParsePhase15(t *testing.T, src string) *frontend.File {
	t.Helper()
	file, diags, err := frontend.Parse("phase15_test.kd", []byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	return file
}

func hasDiagCode(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestConstGenericsMatmulAndNegatives(t *testing.T) {
	const okSrc = `
pkg mat_ok

const ROWS: usize = 2;
const INNER: usize = 2 + 1;
const COLS: usize = 4;

struct Mat<T, const R: usize, const C: usize> {
    data: [R]T,
}

func matmul<T, const R: usize, const K: usize, const C: usize>(
    a: Mat<T, R, K>,
    b: Mat<T, K, C>,
) -> Mat<T, R, C> {
    return a;
}

func run(a: Mat<f32, 2, 3>, b: Mat<f32, 3, 4>) -> Mat<f32, 2, 4> {
    let out: Mat<f32, 2, 4> = matmul(a, b);
    return out;
}
`
	fOK := mustParsePhase15(t, okSrc)
	env, diags := frontend.CheckConstGenerics(fOK)
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics on valid matmul<f32, 2, 3, 4>, got:\n%s", frontend.RenderDiagnostics([]byte(okSrc), diags))
	}
	if env.Consts["ROWS"] != 2 || env.Consts["INNER"] != 3 || env.Consts["COLS"] != 4 {
		t.Fatalf("unexpected evaluated consts: %+v", env.Consts)
	}
	if len(env.Instances) < 3 {
		t.Fatalf("expected >=3 validated Mat instances, got %+v", env.Instances)
	}

	// Negative KD2901: Mat<f32, 2, 3> * Mat<f32, 4, 5> mismatch and wrong arity.
	const bad2901 = `
pkg mat_bad

struct Mat<T, const R: usize, const C: usize> {
    data: [R]T,
}

func matmul<T, const R: usize, const K: usize, const C: usize>(
    a: Mat<T, R, K>,
    b: Mat<T, K, C>,
) -> Mat<T, R, C> {
    return a;
}

func bad_mul(a: Mat<f32, 2, 3>, b: Mat<f32, 4, 5>) -> Mat<f32, 2, 5> {
    return matmul(a, b);
}

func bad_arity(a: Mat<f32, 2>) -> i64 {
    return 0;
}
`
	_, d2901 := frontend.CheckConstGenerics(mustParsePhase15(t, bad2901))
	if !hasDiagCode(d2901, "KD2901") {
		t.Fatalf("expected KD2901 on matmul dimension/arity mismatch, got %+v", d2901)
	}

	// Negative KD2902: division by zero, signed overflow, and negative dimension.
	const bad2902 = `
pkg const_ovf

const DIV_ZERO: usize = 64 / 0;
const OVF: i64 = 9223372036854775807 + 1;
const NEG_DIM: usize = 0 - 1;
`
	_, d2902 := frontend.CheckConstGenerics(mustParsePhase15(t, bad2902))
	count2902 := 0
	for _, d := range d2902 {
		if d.Code == "KD2902" {
			count2902++
		}
	}
	if count2902 < 3 {
		t.Fatalf("expected >=3 KD2902 diagnostics (div0, overflow, negative usize), got %d: %+v", count2902, d2902)
	}
}

func TestUnitDimensionsAlgebraAndNegatives(t *testing.T) {
	// Direct algebra assertions + StampIRType zero-runtime-cost metadata.
	m, err := frontend.ParseUnitDim("m")
	if err != nil {
		t.Fatalf("ParseUnitDim(m): %v", err)
	}
	s, _ := frontend.ParseUnitDim("s")
	kg, _ := frontend.ParseUnitDim("kg")
	vel := m.Div(s)
	if vel.String() != "m^1*s^-1" {
		t.Fatalf("expected m^1*s^-1, got %q", vel.String())
	}
	newton := kg.Mul(m).Div(s.Mul(s))
	if newton.String() != "kg^1*m^1*s^-2" {
		t.Fatalf("expected kg^1*m^1*s^-2, got %q", newton.String())
	}
	usd, _ := frontend.ParseUnitDim("USD")
	stamped := frontend.StampIRType(ir.TyF64, vel)
	if stamped.UnitDim != "m^1*s^-1" || stamped.Kind != ir.TypeF64 {
		t.Fatalf("unexpected stamped ir.Type: %+v", stamped)
	}
	if usd.String() != "USD^1" {
		t.Fatalf("expected USD^1, got %q", usd.String())
	}

	const okSrc = `
pkg units_ok

@unit(m)
type Meters = f64;
@unit(s)
type Seconds = f64;
@unit(kg)
type Kilograms = f64;
@unit(m/s)
type Velocity = f64;
@unit("kg*m/s^2")
type Newton = f64;
@unit("m^2")
type Area = f64;
@unit(USD)
type Dollars = f64;

func speed(d: Meters, t: Seconds) -> Velocity {
    let v: Velocity = d / t;
    return v;
}

func force(mass: Kilograms, d: Meters, t: Seconds) -> Newton {
    let f: Newton = mass * d / (t * t);
    return f;
}

func side(a: Area) -> Meters {
    let side_len: Meters = sqrt(a);
    return side_len;
}

func total_usd(a: Dollars, b: Dollars) -> Dollars {
    return a + b;
}
`
	fOK := mustParsePhase15(t, okSrc)
	env, diags := frontend.CheckUnitDimensions(fOK)
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics on valid SI/USD unit algebra, got:\n%s", frontend.RenderDiagnostics([]byte(okSrc), diags))
	}
	if env.TypeDims["Velocity"].String() != "m^1*s^-1" || env.TypeDims["Newton"].String() != "kg^1*m^1*s^-2" {
		t.Fatalf("unexpected UnitEnv TypeDims: %+v", env.TypeDims)
	}

	// Negative KD2903: Money + Duration, USD + EUR, m + s.
	const bad2903 = `
pkg units_bad_add

@unit(m)
type Meters = f64;
@unit(s)
type Seconds = f64;
@unit(USD)
type Dollars = f64;
@unit(EUR)
type Euros = f64;

func mix_units(m: Meters, s: Seconds, u: Dollars, e: Euros, mo: Money, dur: Duration) -> f64 {
    let bad1 = m + s;
    let bad2 = u + e;
    let bad3 = mo + dur;
    return bad1 + bad2;
}
`
	_, d2903 := frontend.CheckUnitDimensions(mustParsePhase15(t, bad2903))
	count2903 := 0
	for _, d := range d2903 {
		if d.Code == "KD2903" {
			count2903++
		}
	}
	if count2903 < 3 {
		t.Fatalf("expected >=3 KD2903 diagnostics (m+s, USD+EUR, Money+Duration), got %d: %+v", count2903, d2903)
	}

	// Negative KD2904: sin(Meters) and sqrt(Meters) (odd exponent).
	const bad2904 = `
pkg units_bad_trans

@unit(m)
type Meters = f64;

func bad_fn(d: Meters) -> f64 {
    let a = sin(d);
    let b = sqrt(d);
    return a + b;
}
`
	_, d2904 := frontend.CheckUnitDimensions(mustParsePhase15(t, bad2904))
	count2904 := 0
	for _, d := range d2904 {
		if d.Code == "KD2904" {
			count2904++
		}
	}
	if count2904 < 2 {
		t.Fatalf("expected >=2 KD2904 diagnostics (sin(m), sqrt(m)), got %d: %+v", count2904, d2904)
	}

	// Const initializer dimensional checks (KD2903).
	const badConstUnit = `
pkg const_units_bad
@unit("m") const D: f64 = 10.0;
@unit("s") const T: f64 = 2.0;
const BAD: f64 = D + T;
`
	if _, diags, err := frontend.Compile("const_units_bad.kd", []byte(badConstUnit)); err == nil || !hasDiagCode(diags, "KD2903") {
		t.Fatalf("expected KD2903 on const BAD = D + T, got err=%v diags=%+v", err, diags)
	}
	const badConstAnnot = `
pkg const_units_bad_annot
@unit("m") const D: f64 = 10.0;
@unit("s") const T: f64 = 2.0;
@unit("m") const BAD: f64 = D / T;
`
	if _, diags, err := frontend.Compile("const_units_bad_annot.kd", []byte(badConstAnnot)); err == nil || !hasDiagCode(diags, "KD2903") {
		t.Fatalf("expected KD2903 on @unit(\"m\") const BAD = D / T, got err=%v diags=%+v", err, diags)
	}
	const okConstUnit = `
pkg const_units_ok
@unit("m") const D: f64 = 10.0;
@unit("s") const T: f64 = 2.0;
@unit("m/s") const V: f64 = D / T;
@unit("m") const D2: f64 = 2.0 * D;
`
	if _, diags, err := frontend.Compile("const_units_ok.kd", []byte(okConstUnit)); err != nil {
		t.Fatalf("expected valid const unit algebra, got err=%v\n%s", err, frontend.RenderDiagnostics([]byte(okConstUnit), diags))
	}
}

func TestWireBitfieldsValidateViewAndNegatives(t *testing.T) {
	const okSrc = `
pkg wire_pkt

enum PacketKind: u8 {
    Data = 1,
    Ack = 2,
}

@wire(size = 4)
@bitorder(lsb)
struct PacketHdr {
    @bits(4) @magic(5) version: u8,
    @bits(4) kind: PacketKind,
    @bits(8) flags: u8,
    @bits(16) length: u16,
}

@wire(size = 2)
@bitorder(msb)
struct MsbHdr {
    @bits(4) @magic(9) tag: u8,
    @bits(12) seq: u16,
}
`
	file := mustParsePhase15(t, okSrc)
	layouts, diags := frontend.CheckWireBitfields(file)
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics on valid @wire @bits structs, got:\n%s", frontend.RenderDiagnostics([]byte(okSrc), diags))
	}
	hdr := layouts["PacketHdr"]
	if hdr == nil || hdr.TotalBits != 32 || hdr.TotalBytes != 4 || hdr.BitOrder != "lsb" {
		t.Fatalf("unexpected PacketHdr layout: %+v", hdr)
	}

	// Verify ApplyWireBitLayout stamps ir.FieldLayout metadata.
	sd := &ir.StructDef{
		Name:   "PacketHdr",
		Repr:   ir.ReprWire,
		Fields: []ir.FieldLayout{{Name: "version"}, {Name: "kind"}, {Name: "flags"}, {Name: "length"}},
	}
	frontend.ApplyWireBitLayout(sd, hdr)
	if sd.Fields[0].BitOffset != 0 || sd.Fields[0].BitWidth != 4 || sd.Fields[0].BitOrder != "lsb" {
		t.Fatalf("unexpected stamped FieldLayout[0]: %+v", sd.Fields[0])
	}
	if sd.Fields[3].BitOffset != 16 || sd.Fields[3].BitWidth != 16 {
		t.Fatalf("unexpected stamped FieldLayout[3]: %+v", sd.Fields[3])
	}

	// Synthesize zero-copy validate_view MIR for both LSB PacketHdr and MSB MsbHdr.
	var hdrDecl, msbDecl *frontend.StructDecl
	for _, st := range file.Structs {
		if st.Name == "PacketHdr" {
			hdrDecl = st
		} else if st.Name == "MsbHdr" {
			msbDecl = st
		}
	}
	lsbFn := frontend.SynthesizeValidateViewMIR(hdrDecl, hdr)
	msbFn := frontend.SynthesizeValidateViewMIR(msbDecl, layouts["MsbHdr"])

	mod := ir.NewModule("wire_validate")
	mod.Funcs = append(mod.Funcs, lsbFn, msbFn)
	// main() tests valid/truncated/bad-magic/bad-enum on PacketHdr and valid/bad-magic on MsbHdr.
	validLSB := &ir.ArrayLit{Ty: ir.ArrayOf(ir.TyU8, 4), Elems: []ir.Expr{
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x25}, // low nibble version=5, high nibble kind=2 (Ack)
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x01},
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x34},
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x12},
	}}
	badMagicLSB := &ir.ArrayLit{Ty: ir.ArrayOf(ir.TyU8, 4), Elems: []ir.Expr{
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x24}, // version=4 != 5
		&ir.ConstInt{Ty: ir.TyU8, Val: 0}, &ir.ConstInt{Ty: ir.TyU8, Val: 0}, &ir.ConstInt{Ty: ir.TyU8, Val: 0},
	}}
	badEnumLSB := &ir.ArrayLit{Ty: ir.ArrayOf(ir.TyU8, 4), Elems: []ir.Expr{
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x75}, // version=5, kind=7 (invalid!)
		&ir.ConstInt{Ty: ir.TyU8, Val: 0}, &ir.ConstInt{Ty: ir.TyU8, Val: 0}, &ir.ConstInt{Ty: ir.TyU8, Val: 0},
	}}
	shortLSB := &ir.ArrayLit{Ty: ir.ArrayOf(ir.TyU8, 2), Elems: []ir.Expr{
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x25}, &ir.ConstInt{Ty: ir.TyU8, Val: 0},
	}}
	validMSB := &ir.ArrayLit{Ty: ir.ArrayOf(ir.TyU8, 2), Elems: []ir.Expr{
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x91}, // top nibble tag=9
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x23},
	}}
	badMSB := &ir.ArrayLit{Ty: ir.ArrayOf(ir.TyU8, 2), Elems: []ir.Expr{
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x81}, // top nibble tag=8 != 9
		&ir.ConstInt{Ty: ir.TyU8, Val: 0x23},
	}}

	mainFn := &ir.Func{
		Name:    "main",
		Pub:     true,
		Targets: ir.TargetC23,
		Ret:     ir.TyI32,
		Locals: []ir.Local{
			{ID: 0, Name: "a", RawName: "a", Type: ir.ArrayOf(ir.TyU8, 4)},
			{ID: 1, Name: "b", RawName: "b", Type: ir.ArrayOf(ir.TyU8, 4)},
			{ID: 2, Name: "c", RawName: "c", Type: ir.ArrayOf(ir.TyU8, 4)},
			{ID: 3, Name: "d", RawName: "d", Type: ir.ArrayOf(ir.TyU8, 2)},
			{ID: 4, Name: "e", RawName: "e", Type: ir.ArrayOf(ir.TyU8, 2)},
			{ID: 5, Name: "f", RawName: "f", Type: ir.ArrayOf(ir.TyU8, 2)},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: validLSB},
			&ir.LocalSet{LocalID: 1, Val: badMagicLSB},
			&ir.LocalSet{LocalID: 2, Val: badEnumLSB},
			&ir.LocalSet{LocalID: 3, Val: shortLSB},
			&ir.LocalSet{LocalID: 4, Val: validMSB},
			&ir.LocalSet{LocalID: 5, Val: badMSB},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.Call{FuncName: lsbFn.Name, Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.ArrayOf(ir.TyU8, 4)}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 11}}}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.Call{FuncName: lsbFn.Name, Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.ArrayOf(ir.TyU8, 4)}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 2}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 12}}}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.Call{FuncName: lsbFn.Name, Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.ArrayOf(ir.TyU8, 4)}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 101}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 13}}}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.Call{FuncName: lsbFn.Name, Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.ArrayOf(ir.TyU8, 2)}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 1}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 14}}}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.Call{FuncName: msbFn.Name, Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.ArrayOf(ir.TyU8, 2)}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 15}}}},
			&ir.If{Cond: &ir.Binary{Op: "!=", Left: &ir.Call{FuncName: msbFn.Name, Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.ArrayOf(ir.TyU8, 2)}}, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 2}, Ty: ir.TyBool}, Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 16}}}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}
	mod.Funcs = append(mod.Funcs, mainFn)

	// 1. Live WASM32 verification under Node.
	wasmBytes, err := wasm32.Emit(mod)
	if err != nil {
		t.Fatalf("wasm32.Emit validate_view failed: %v", err)
	}
	nodeBin, nerr := exec.LookPath("node")
	if nerr != nil {
		if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
			if _, serr := os.Stat(envNode); serr == nil {
				nodeBin, nerr = envNode, nil
			}
		}
	}
	if nerr == nil {
		js := `
const fs = require("fs");
const exp = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2]))).exports;
const mem = new Uint8Array(exp.memory.buffer);
const call = (func, bytes) => {
  mem.set(bytes, 1024);
  return func(BigInt(1024) | (BigInt(bytes.length) << 32n));
};
const checks = [
  ["lsb valid", call(exp.PacketHdr__validate_view, [0x25, 0x01, 0x34, 0x12]), 0],
  ["lsb bad magic", call(exp.PacketHdr__validate_view, [0x24, 0, 0, 0]), 2],
  ["lsb bad enum", call(exp.PacketHdr__validate_view, [0x75, 0, 0, 0]), 101],
  ["lsb short", call(exp.PacketHdr__validate_view, [0x25, 0]), 1],
  ["msb valid", call(exp.MsbHdr__validate_view, [0x91, 0x23]), 0],
  ["msb bad magic", call(exp.MsbHdr__validate_view, [0x81, 0x23]), 2],
];
for (const [name, got, want] of checks) {
  if (got !== want) throw new Error(name + ": got " + got + " want " + want);
}
console.log("WIRE_WASM_OK");
`
		tmp := t.TempDir()
		pw := filepath.Join(tmp, "wire.wasm")
		pj := filepath.Join(tmp, "chk.js")
		_ = os.WriteFile(pw, wasmBytes, 0o644)
		_ = os.WriteFile(pj, []byte(js), 0o644)
		out, err := exec.Command(nodeBin, pj, pw).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "WIRE_WASM_OK") {
			t.Fatalf("Node wire validate_view failed: %v\n%s", err, string(out))
		}
		t.Logf("Wire validate_view WASM32 OK (%d B)", len(wasmBytes))
	}

	// 2. Live C23 verification via ftlc -O3 (zero-alloc proof!).
	if _, ferr := c23.FindFTLC(); ferr == nil {
		rr, err := c23.Run(context.Background(), mod, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "wire_bin"), NoCache: true})
		if err != nil {
			t.Fatalf("c23.Run validate_view failed: %v", err)
		}
		if rr.ExitCode != 0 || !rr.Build.AllZeroAlloc {
			t.Fatalf("c23 validate_view failed: exit=%d zero_alloc=%v", rr.ExitCode, rr.Build.AllZeroAlloc)
		}
		t.Logf("Wire validate_view C23 OK (%d B, zero_alloc=%v)", rr.Build.BinarySize, rr.Build.AllZeroAlloc)
	}

	// Negative KD2905: non-aligned sum, size mismatch, invalid @bitorder, width > storage.
	const bad2905 = `
pkg wire_bad

@wire
struct OddBits {
    @bits(4) a: u8,
    @bits(3) b: u8,
}

@wire(size = 8)
struct SizeMismatch {
    @bits(8) a: u8,
    @bits(8) b: u8,
}

@wire(size = 1)
@bitorder(mid)
struct BadOrder {
    @bits(8) a: u8,
}

@wire(size = 2)
struct TooWide {
    @bits(12) a: u8,
    @bits(4) b: u8,
}
`
	_, d2905 := frontend.CheckWireBitfields(mustParsePhase15(t, bad2905))
	count2905 := 0
	for _, d := range d2905 {
		if d.Code == "KD2905" {
			count2905++
		}
	}
	if count2905 < 4 {
		t.Fatalf("expected >=4 KD2905 diagnostics, got %d: %+v", count2905, d2905)
	}
}
