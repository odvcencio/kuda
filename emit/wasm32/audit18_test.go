package wasm32_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

func findNodeBin(t *testing.T) string {
	t.Helper()
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		if len(matches) > 0 {
			return matches[len(matches)-1]
		}
	}
	t.Skip("node unavailable")
	return ""
}

func TestAudit18WasmWideResultStrEqAndCheckElided(t *testing.T) {
	node := findNodeBin(t)
	buildMod := func(elided bool) *ir.Module {
		mod := ir.NewModule("audit18_wasm")
		resI64 := ir.ResultOf(ir.TyI64, nil)
		resF64 := ir.ResultOf(ir.TyF64, nil)
		resU32 := ir.ResultOf(ir.TyU32, nil)

		mod.Funcs = append(mod.Funcs,
			&ir.Func{
				Name:       "make_wide_i64",
				ExportName: "make_wide_i64",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "v", Type: ir.TyI64, IsParam: true},
					{ID: 1, Name: "fail_it", Type: ir.TyBool, IsParam: true},
				},
				Ret: resI64,
				Body: []ir.Stmt{
					&ir.If{
						Cond: &ir.LocalGet{LocalID: 1, Ty: ir.TyBool},
						Then: []ir.Stmt{&ir.Fail{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 22}}},
					},
					&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyI64}},
				},
			},
			&ir.Func{
				Name:       "try_wide_add",
				ExportName: "try_wide_add",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "v", Type: ir.TyI64, IsParam: true},
					{ID: 1, Name: "fail_it", Type: ir.TyBool, IsParam: true},
				},
				Locals: []ir.Local{{ID: 2, Name: "x", Type: ir.TyI64}},
				Ret:    resI64,
				Body: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 2,
						Val: &ir.TryExpr{
							Operand: &ir.Call{
								FuncName: "make_wide_i64",
								Args: []ir.Expr{
									&ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
									&ir.LocalGet{LocalID: 1, Ty: ir.TyBool},
								},
								Ty: resI64,
							},
							Ty: ir.TyI64,
						},
					},
					&ir.Return{
						Val: &ir.Binary{
							Op:    "+",
							Left:  &ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
							Right: &ir.ConstInt{Ty: ir.TyI64, Val: 1},
							Ty:    ir.TyI64,
						},
					},
				},
			},
			&ir.Func{
				Name:       "narrow_from_wide",
				ExportName: "narrow_from_wide",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "v", Type: ir.TyI64, IsParam: true},
					{ID: 1, Name: "fail_it", Type: ir.TyBool, IsParam: true},
				},
				Locals: []ir.Local{{ID: 2, Name: "x", Type: ir.TyI64}},
				Ret:    resU32,
				Body: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 2,
						Val: &ir.TryExpr{
							Operand: &ir.Call{
								FuncName: "make_wide_i64",
								Args: []ir.Expr{
									&ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
									&ir.LocalGet{LocalID: 1, Ty: ir.TyBool},
								},
								Ty: resI64,
							},
							Ty: ir.TyI64,
						},
					},
					&ir.Return{Val: &ir.Cast{Src: &ir.LocalGet{LocalID: 2, Ty: ir.TyI64}, DstTy: ir.TyU32}},
				},
			},
			&ir.Func{
				Name:       "make_wide_f64",
				ExportName: "make_wide_f64",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params:     []ir.Local{{ID: 0, Name: "x", Type: ir.TyF64, IsParam: true}},
				Ret:        resF64,
				Body:       []ir.Stmt{&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyF64}}},
			},
			&ir.Func{
				Name:       "str_eq",
				ExportName: "str_eq",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "pa", Type: ir.TyU32, IsParam: true},
					{ID: 1, Name: "la", Type: ir.TyU32, IsParam: true},
					{ID: 2, Name: "pb", Type: ir.TyU32, IsParam: true},
					{ID: 3, Name: "lb", Type: ir.TyU32, IsParam: true},
				},
				Ret: ir.TyBool,
				Body: []ir.Stmt{
					&ir.Return{
						Val: &ir.Binary{
							Op:    "==",
							Left:  &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
							Right: &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Ty: ir.TyStr},
							Ty:    ir.TyBool,
						},
					},
				},
			},
			&ir.Func{
				Name:       "str_ne",
				ExportName: "str_ne",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "pa", Type: ir.TyU32, IsParam: true},
					{ID: 1, Name: "la", Type: ir.TyU32, IsParam: true},
					{ID: 2, Name: "pb", Type: ir.TyU32, IsParam: true},
					{ID: 3, Name: "lb", Type: ir.TyU32, IsParam: true},
				},
				Ret: ir.TyBool,
				Body: []ir.Stmt{
					&ir.Return{
						Val: &ir.Binary{
							Op:    "!=",
							Left:  &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
							Right: &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Ty: ir.TyStr},
							Ty:    ir.TyBool,
						},
					},
				},
			},
			&ir.Func{
				Name:       "slice_get",
				ExportName: "slice_get",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "ptr", Type: ir.TyU32, IsParam: true},
					{ID: 1, Name: "ln", Type: ir.TyU32, IsParam: true},
					{ID: 2, Name: "idx", Type: ir.TyU32, IsParam: true},
				},
				Ret: ir.TyU8,
				Body: []ir.Stmt{
					&ir.Return{
						Val: &ir.IndexGet{
							Base:        &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TySliceU8},
							Index:       &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
							Ty:          ir.TyU8,
							CheckElided: elided,
						},
					},
				},
			},
			&ir.Func{
				Name:       "slice_set",
				ExportName: "slice_set",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "ptr", Type: ir.TyU32, IsParam: true},
					{ID: 1, Name: "ln", Type: ir.TyU32, IsParam: true},
					{ID: 2, Name: "idx", Type: ir.TyU32, IsParam: true},
					{ID: 3, Name: "val", Type: ir.TyU8, IsParam: true},
				},
				Ret: ir.TyVoid,
				Body: []ir.Stmt{
					&ir.IndexSet{
						Base:        &ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TySliceU8},
						Index:       &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
						Val:         &ir.LocalGet{LocalID: 3, Ty: ir.TyU8},
						CheckElided: elided,
					},
				},
			},
			&ir.Func{
				Name:       "div_i64",
				ExportName: "div_i64",
				Pub:        true,
				Targets:    ir.TargetWasm32,
				Params: []ir.Local{
					{ID: 0, Name: "a", Type: ir.TyI64, IsParam: true},
					{ID: 1, Name: "b", Type: ir.TyI64, IsParam: true},
				},
				Ret: ir.TyI64,
				Body: []ir.Stmt{
					&ir.Return{
						Val: &ir.Binary{
							Op:          "/",
							Left:        &ir.LocalGet{LocalID: 0, Ty: ir.TyI64},
							Right:       &ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
							Ty:          ir.TyI64,
							CheckElided: elided,
						},
					},
				},
			},
		)
		return mod
	}

	checkedWasm, err := wasm32.Emit(buildMod(false))
	if err != nil {
		t.Fatalf("wasm32.Emit(checked): %v", err)
	}
	elidedWasm, err := wasm32.Emit(buildMod(true))
	if err != nil {
		t.Fatalf("wasm32.Emit(elided): %v", err)
	}
	if len(elidedWasm) >= len(checkedWasm) {
		t.Fatalf("expected CheckElided=true wasm (%d B) < CheckElided=false (%d B)", len(elidedWasm), len(checkedWasm))
	}
	t.Logf("WASM_CHECK_ELIDED checked=%dB elided=%dB delta=-%dB", len(checkedWasm), len(elidedWasm), len(checkedWasm)-len(elidedWasm))

	tmp := t.TempDir()
	cp := filepath.Join(tmp, "checked.wasm")
	ep := filepath.Join(tmp, "elided.wasm")
	_ = os.WriteFile(cp, checkedWasm, 0o600)
	_ = os.WriteFile(ep, elidedWasm, 0o600)

	js := `
const fs = require("node:fs");
const assert = require("node:assert/strict");
const cEx = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[1])), {}).exports;
const eEx = new WebAssembly.Instance(new WebAssembly.Module(fs.readFileSync(process.argv[2])), {}).exports;

function readWideI64(mem, ptrBig) {
  const ptr = Number(ptrBig);
  const dv = new DataView(mem.buffer, ptr, 16);
  return { val: dv.getBigInt64(0, true), err: dv.getInt32(8, true) };
}
function readWideF64(mem, ptrBig) {
  const ptr = Number(ptrBig);
  const dv = new DataView(mem.buffer, ptr, 16);
  return { val: dv.getFloat64(0, true), err: dv.getInt32(8, true) };
}

// 1. Wide Result (!i64, !f64) preserves full 64-bit payloads and errors!
const r1 = readWideI64(cEx.memory, cEx.make_wide_i64(4294967303n, 0));
assert.equal(r1.err, 0);
assert.equal(r1.val, 4294967303n); // previously truncated to 7!

const r2 = readWideI64(cEx.memory, cEx.make_wide_i64(-42n, 0));
assert.equal(r2.err, 0);
assert.equal(r2.val, -42n);

const rErr = readWideI64(cEx.memory, cEx.make_wide_i64(99n, 1));
assert.equal(rErr.err, 22);

const rTryOk = readWideI64(cEx.memory, cEx.try_wide_add(4294967303n, 0));
assert.equal(rTryOk.err, 0);
assert.equal(rTryOk.val, 4294967304n);

const rTryErr = readWideI64(cEx.memory, cEx.try_wide_add(4294967303n, 1));
assert.equal(rTryErr.err, 22);

const nOk = cEx.narrow_from_wide(4294967303n, 0);
assert.equal(Number(nOk & 0xffffffffn), 0);
assert.equal(Number(nOk >> 32n), 7);
const nErr = cEx.narrow_from_wide(4294967303n, 1);
assert.equal(Number(nErr & 0xffffffffn), 22);

const rf = readWideF64(cEx.memory, cEx.make_wide_f64(3.141592653589793));
assert.equal(rf.err, 0);
assert.equal(rf.val, 3.141592653589793);

// 2. String == / != compares length + bytes (not raw pointers)!
const u8 = new Uint8Array(cEx.memory.buffer);
const enc = new TextEncoder();
const pA = 4096, pB = 4200, pC = 4300;
u8.set(enc.encode("delta"), pA);
u8.set(enc.encode("delta"), pB);
u8.set(enc.encode("deltZ"), pC);
assert.equal(cEx.str_eq(pA, 5, pB, 5), 1);
assert.equal(cEx.str_ne(pA, 5, pB, 5), 0);
assert.equal(cEx.str_eq(pA, 5, pC, 5), 0);
assert.equal(cEx.str_ne(pA, 5, pC, 5), 1);
assert.equal(cEx.str_eq(pA, 5, pB, 4), 0);
assert.equal(cEx.str_eq(pA, 0, pC, 0), 1);

// 3. CheckElided traps when false on OOB slice_get/slice_set & div 0, succeeds in both when valid.
cEx.slice_set(pA, 5, 2, 0x58);
assert.equal(cEx.slice_get(pA, 5, 2), 0x58);
assert.throws(() => cEx.slice_get(pA, 5, 5), WebAssembly.RuntimeError);
assert.throws(() => cEx.slice_set(pA, 5, 5, 1), WebAssembly.RuntimeError);
assert.throws(() => cEx.div_i64(10n, 0n), WebAssembly.RuntimeError);
assert.equal(cEx.div_i64(20n, 4n), 5n);

const eu8 = new Uint8Array(eEx.memory.buffer);
eu8.set(enc.encode("hello"), pA);
eEx.slice_set(pA, 5, 1, 0x41);
assert.equal(eEx.slice_get(pA, 5, 1), 0x41);
assert.equal(eEx.div_i64(20n, 4n), 5n);
console.log("AUDIT18_WASM_OK");
`
	out, err := exec.Command(node, "-e", js, cp, ep).CombinedOutput()
	if err != nil {
		t.Fatalf("node failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "AUDIT18_WASM_OK") {
		t.Fatalf("unexpected node output: %s", string(out))
	}
}
