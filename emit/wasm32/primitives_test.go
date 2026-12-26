package wasm32

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func findPortableNode(t *testing.T) string {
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
	t.Skip("node not found via KUDA_NODE, NODE, PATH, or ~/.nvm")
	return ""
}

func runNodeWasmJSON(t *testing.T, wasmBytes []byte, scriptBody string) map[string]any {
	t.Helper()
	node := findPortableNode(t)
	tmp := t.TempDir()
	wp := filepath.Join(tmp, "mod.wasm")
	sp := filepath.Join(tmp, "run.mjs")
	if err := os.WriteFile(wp, wasmBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sp, []byte(scriptBody), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, sp, wp).CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v\n%s", err, string(out))
	}
	var res map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out), &res); err != nil {
		t.Fatalf("bad JSON from node: %v\nraw=%s", err, string(out))
	}
	return res
}

func TestPhase7AWasm32DeepPrimitivesInNode(t *testing.T) {
	mod := ir.NewModule("phase7a_primitives")
	mod.Structs = append(mod.Structs, &ir.StructDef{
		Name: "VecBox",
		Fields: []ir.FieldLayout{
			{Name: "v", Type: ir.TyVec4f},
		},
	})
	mod.Enums = append(mod.Enums, &ir.EnumDef{
		Name:       "Shape",
		Repr:       ir.TypeU32,
		HasPayload: true,
		Variants: []ir.EnumVariant{
			{Name: "Dot", Discriminant: 0},
			{
				Name:         "Rect",
				Discriminant: 1,
				PayloadTypes: []ir.Type{ir.TyI32, ir.TyI32},
				PayloadFields: []ir.FieldLayout{
					{Name: "w", Type: ir.TyI32, Offset: 4},
					{Name: "h", Type: ir.TyI32, Offset: 8},
				},
			},
		},
	})

	tyOptI32 := ir.OptionalOf(ir.TyI32)
	tyOptI64 := ir.OptionalOf(ir.TyI64)
	tyOptFid := ir.OptionalOf(ir.TyFid)
	tyShape := ir.Type{Kind: ir.TypeEnum, Name: "Shape"}

	// 1. SIMD128 full suite: make, splat, add, mul, fma, dot, clamp, hsum, neg, lane0..3, load, store.
	fnSimd := &ir.Func{
		Name:       "simd_suite",
		ExportName: "simd_suite",
		Pub:        true,
		Params:     []ir.Local{{ID: 0, Name: "dst", Type: ir.TyU32}},
		Locals: []ir.Local{
			{ID: 1, Name: "a", Type: ir.TyVec4f},
			{ID: 2, Name: "b", Type: ir.TyVec4f},
			{ID: 3, Name: "c", Type: ir.TyVec4f},
			{ID: 4, Name: "r", Type: ir.TyVec4f},
			{ID: 5, Name: "vi", Type: ir.TyVec4i},
		},
		Ret: ir.TyF32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: &ir.SimdOp{Op: "make", Ty: ir.TyVec4f, Args: []ir.Expr{
				&ir.ConstFloat{Ty: ir.TyF32, Val: 1}, &ir.ConstFloat{Ty: ir.TyF32, Val: 2},
				&ir.ConstFloat{Ty: ir.TyF32, Val: 3}, &ir.ConstFloat{Ty: ir.TyF32, Val: 4},
			}}},
			&ir.LocalSet{LocalID: 2, Val: &ir.SimdOp{Op: "splat", Ty: ir.TyVec4f, Args: []ir.Expr{
				&ir.ConstFloat{Ty: ir.TyF32, Val: 2},
			}}},
			&ir.LocalSet{LocalID: 3, Val: &ir.SimdOp{Op: "make", Ty: ir.TyVec4f, Args: []ir.Expr{
				&ir.ConstFloat{Ty: ir.TyF32, Val: -5}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0.5},
				&ir.ConstFloat{Ty: ir.TyF32, Val: 10}, &ir.ConstFloat{Ty: ir.TyF32, Val: 20},
			}}},
			// r = fma(a, b, c) = [2-5, 4+0.5, 6+10, 8+20] = [-3, 4.5, 16, 28]
			&ir.LocalSet{LocalID: 4, Val: &ir.SimdOp{Op: "fma", Ty: ir.TyVec4f, Args: []ir.Expr{
				&ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f},
				&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f},
				&ir.LocalGet{LocalID: 3, Ty: ir.TyVec4f},
			}}},
			// clamp(r, [0,0,0,0], [10,10,10,10]) = [0, 4.5, 10, 10]
			&ir.LocalSet{LocalID: 4, Val: &ir.SimdOp{Op: "clamp", Ty: ir.TyVec4f, Args: []ir.Expr{
				&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4f},
				&ir.SimdOp{Op: "splat", Ty: ir.TyVec4f, Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0}}},
				&ir.SimdOp{Op: "splat", Ty: ir.TyVec4f, Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 10}}},
			}}},
			// Store to dst, reload, store dot(a, b) at dst+16, lane2 at dst+20, neg hsum(vi) at dst+24.
			&ir.Eval{Expr: &ir.SimdOp{Op: "store", Ty: ir.TyVoid, Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: ir.TyU32},
				&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4f},
			}}},
			&ir.LocalSet{LocalID: 4, Val: &ir.SimdOp{Op: "load", Ty: ir.TyVec4f, Args: []ir.Expr{
				&ir.LocalGet{LocalID: 0, Ty: ir.TyU32},
			}}},
			&ir.MemStore{Kind: ir.TypeF32, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Offset: 16, Val: &ir.SimdOp{
				Op: "dot", Ty: ir.TyF32, Args: []ir.Expr{
					&ir.LocalGet{LocalID: 1, Ty: ir.TyVec4f},
					&ir.LocalGet{LocalID: 2, Ty: ir.TyVec4f},
				},
			}},
			&ir.MemStore{Kind: ir.TypeF32, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Offset: 20, Val: &ir.SimdOp{
				Op: "lane2", Ty: ir.TyF32, Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4f}},
			}},
			// vec4i neg + hsum: -[1,2,3,4] -> hsum = -10
			&ir.LocalSet{LocalID: 5, Val: &ir.SimdOp{Op: "neg", Ty: ir.TyVec4i, Args: []ir.Expr{
				&ir.SimdOp{Op: "make", Ty: ir.TyVec4i, Args: []ir.Expr{
					&ir.ConstInt{Ty: ir.TyI32, Val: 1}, &ir.ConstInt{Ty: ir.TyI32, Val: 2},
					&ir.ConstInt{Ty: ir.TyI32, Val: 3}, &ir.ConstInt{Ty: ir.TyI32, Val: 4},
				}},
			}}},
			&ir.MemStore{Kind: ir.TypeI32, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Offset: 24, Val: &ir.SimdOp{
				Op: "hsum", Ty: ir.TyI32, Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.TyVec4i}},
			}},
			// Return hsum(clamped) = 0 + 4.5 + 10 + 10 = 24.5
			&ir.Return{Val: &ir.SimdOp{Op: "hsum", Ty: ir.TyF32, Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4f}}}},
		},
	}

	// 2. Optionals (?i32, ?Fid, ?i64) + MakeEnum/TagOf payload access.
	fnOpt := &ir.Func{
		Name:       "opt_enum_suite",
		ExportName: "opt_enum_suite",
		Pub:        true,
		Locals: []ir.Local{
			{ID: 0, Name: "o32", Type: tyOptI32},
			{ID: 1, Name: "ofid", Type: tyOptFid},
			{ID: 2, Name: "sh", Type: tyShape},
			{ID: 3, Name: "acc", Type: ir.TyI32},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "some", Ty: tyOptI32, Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyI32, Val: 41}}}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "unwrap_or", Ty: ir.TyI32, Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: tyOptI32}, &ir.ConstInt{Ty: ir.TyI32, Val: 99}}}},
			&ir.LocalSet{LocalID: 0, Val: &ir.Call{FuncName: "none", Ty: tyOptI32}},
			&ir.If{
				Cond: &ir.Call{FuncName: "is_none", Ty: ir.TyBool, Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: tyOptI32}}},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: &ir.Binary{Op: "+", Ty: ir.TyI32,
						Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI32},
						Right: &ir.Call{FuncName: "unwrap_or", Ty: ir.TyI32, Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: tyOptI32}, &ir.ConstInt{Ty: ir.TyI32, Val: 1}}},
					}},
				},
			},
			&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "none", Ty: tyOptFid}},
			&ir.If{
				Cond: &ir.Call{FuncName: "is_some", Ty: ir.TyBool, Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: tyOptFid}}},
				Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: ^uint64(0)}}},
			},
			// Shape.Rect(w=7, h=6) -> tag=1, w*h=42
			&ir.LocalSet{LocalID: 2, Val: &ir.MakeEnum{
				EnumName: "Shape", Variant: "Rect", Tag: 1, Ty: tyShape,
				Payload: []ir.Expr{&ir.ConstInt{Ty: ir.TyI32, Val: 7}, &ir.ConstInt{Ty: ir.TyI32, Val: 6}},
			}},
			&ir.Return{Val: &ir.Binary{Op: "+", Ty: ir.TyI32,
				Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI32}, // 42
				Right: &ir.Binary{Op: "+", Ty: ir.TyI32,
					Left: &ir.TagOf{Val: &ir.LocalGet{LocalID: 2, Ty: tyShape}, Ty: ir.TyI32}, // 1
					Right: &ir.Binary{Op: "*", Ty: ir.TyI32,
						Left:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: tyShape}, Field: "w", Ty: ir.TyI32},
						Right: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: tyShape}, Field: "h", Ty: ir.TyI32},
					},
				},
			}}, // 42 + 1 + 42 = 85
		},
	}

	// 3. str::* helpers (eq, starts_with, contains, index_of, parse_i64).
	fnStrEq := &ir.Func{
		Name: "str_eq", ExportName: "str_eq", Pub: true,
		Params: []ir.Local{{ID: 0, Name: "p1", Type: ir.TyU32}, {ID: 1, Name: "l1", Type: ir.TyU32}, {ID: 2, Name: "p2", Type: ir.TyU32}, {ID: 3, Name: "l2", Type: ir.TyU32}},
		Ret:    ir.TyBool,
		Body: []ir.Stmt{&ir.Return{Val: &ir.Call{FuncName: "str::eq", Ty: ir.TyBool, Args: []ir.Expr{
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Ty: ir.TyStr},
		}}}},
	}
	fnStrStarts := &ir.Func{
		Name: "str_starts", ExportName: "str_starts", Pub: true,
		Params: []ir.Local{{ID: 0, Name: "p1", Type: ir.TyU32}, {ID: 1, Name: "l1", Type: ir.TyU32}, {ID: 2, Name: "p2", Type: ir.TyU32}, {ID: 3, Name: "l2", Type: ir.TyU32}},
		Ret:    ir.TyBool,
		Body: []ir.Stmt{&ir.Return{Val: &ir.Call{FuncName: "str::starts_with", Ty: ir.TyBool, Args: []ir.Expr{
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Ty: ir.TyStr},
		}}}},
	}
	fnStrIdx := &ir.Func{
		Name: "str_index_of", ExportName: "str_index_of", Pub: true,
		Params: []ir.Local{{ID: 0, Name: "p1", Type: ir.TyU32}, {ID: 1, Name: "l1", Type: ir.TyU32}, {ID: 2, Name: "p2", Type: ir.TyU32}, {ID: 3, Name: "l2", Type: ir.TyU32}},
		Ret:    ir.TyI32,
		Body: []ir.Stmt{&ir.Return{Val: &ir.Call{FuncName: "str::index_of", Ty: ir.TyI32, Args: []ir.Expr{
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Ty: ir.TyStr},
		}}}},
	}
	fnStrHas := &ir.Func{
		Name: "str_contains", ExportName: "str_contains", Pub: true,
		Params: []ir.Local{{ID: 0, Name: "p1", Type: ir.TyU32}, {ID: 1, Name: "l1", Type: ir.TyU32}, {ID: 2, Name: "p2", Type: ir.TyU32}, {ID: 3, Name: "l2", Type: ir.TyU32}},
		Ret:    ir.TyBool,
		Body: []ir.Stmt{&ir.Return{Val: &ir.Call{FuncName: "str::contains", Ty: ir.TyBool, Args: []ir.Expr{
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
			&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Ty: ir.TyStr},
		}}}},
	}
	fnParse := &ir.Func{
		Name: "parse_i64_or", ExportName: "parse_i64_or", Pub: true,
		Params: []ir.Local{{ID: 0, Name: "p", Type: ir.TyU32}, {ID: 1, Name: "l", Type: ir.TyU32}, {ID: 2, Name: "def", Type: ir.TyI64}},
		Locals: []ir.Local{{ID: 3, Name: "o", Type: tyOptI64}},
		Ret:    ir.TyI64,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "str::parse_i64", Ty: tyOptI64, Args: []ir.Expr{
				&ir.SliceMake{Ptr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Len: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Ty: ir.TyStr},
			}}},
			&ir.Return{Val: &ir.Call{FuncName: "unwrap_or", Ty: ir.TyI64, Args: []ir.Expr{
				&ir.LocalGet{LocalID: 3, Ty: tyOptI64},
				&ir.LocalGet{LocalID: 2, Ty: ir.TyI64},
			}}},
		},
	}

	// 4. arena::alloc_bytes + arena::remaining inside lexical ArenaBlock.
	fnArena := &ir.Func{
		Name: "arena_suite", ExportName: "arena_suite", Pub: true,
		Locals: []ir.Local{
			{ID: 0, Name: "a", Type: ir.TyArena},
			{ID: 1, Name: "before", Type: ir.TyU32},
			{ID: 2, Name: "inside", Type: ir.TyU32},
			{ID: 3, Name: "buf", Type: ir.TySliceU8},
		},
		Ret: ir.TyU32,
		Body: []ir.Stmt{
			&ir.ArenaBlock{
				Name: "scratch", LocalID: 0, Capacity: &ir.ConstInt{Ty: ir.TyU32, Val: 4096},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 1, Val: &ir.Call{FuncName: "arena::remaining", Ty: ir.TyU32, Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyArena}}}},
					&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "arena::alloc_bytes", Ty: ir.TySliceU8, Args: []ir.Expr{
						&ir.LocalGet{LocalID: 0, Ty: ir.TyArena},
						&ir.ConstInt{Ty: ir.TyU32, Val: 100},
					}}},
					&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "arena::remaining", Ty: ir.TyU32, Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyArena}}}},
					&ir.If{
						Cond: &ir.Binary{Op: "!=", Ty: ir.TyBool, Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 3, Ty: ir.TySliceU8}}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 100}},
						Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}}},
					},
				},
			},
			// Return bytes consumed (aligned to 16 B: 100 -> 112).
			&ir.Return{Val: &ir.Binary{Op: "-", Ty: ir.TyU32, Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}}},
		},
	}

	// 5. money_mul_bps exact 128-bit split signed half-away-from-zero.
	fnMoney := &ir.Func{
		Name: "mul_bps", ExportName: "mul_bps", Pub: true,
		Params: []ir.Local{{ID: 0, Name: "m", Type: ir.TyMoney}, {ID: 1, Name: "bps", Type: ir.TyI64}},
		Ret:    ir.TyMoney,
		Body: []ir.Stmt{&ir.Return{Val: &ir.Call{FuncName: "money_mul_bps", Ty: ir.TyMoney, Args: []ir.Expr{
			&ir.LocalGet{LocalID: 0, Ty: ir.TyMoney},
			&ir.LocalGet{LocalID: 1, Ty: ir.TyI64},
		}}}},
	}

	mod.Funcs = []*ir.Func{fnSimd, fnOpt, fnStrEq, fnStrStarts, fnStrIdx, fnStrHas, fnParse, fnArena, fnMoney}
	art, err := EmitArtifact(mod)
	if err != nil {
		t.Fatalf("EmitArtifact: %v", err)
	}
	wasm := art.Bytes

	// Confirm zero host imports for pure primitive module & presence of 0xFD simd128 opcodes.
	if !bytes.Contains(wasm, []byte{0xFD}) {
		t.Fatal("expected native 0xFD simd128 opcodes in emitted .wasm")
	}

	script := `
import fs from "node:fs";
const bytes = fs.readFileSync(process.argv[2]);
const mod = new WebAssembly.Module(bytes);
const imps = WebAssembly.Module.imports(mod);
if (imps.length !== 0) throw new Error("expected 0 imports, got " + JSON.stringify(imps));
const inst = new WebAssembly.Instance(mod, {});
const e = inst.exports;
const mem = e.memory;
const dv = new DataView(mem.buffer);
const u8 = new Uint8Array(mem.buffer);
const sp0 = e.__kd_arena_sp.value >>> 0;

// 1. SIMD128
const hsum = e.simd_suite(1024);
const simdOut = [dv.getFloat32(1024, true), dv.getFloat32(1028, true), dv.getFloat32(1032, true), dv.getFloat32(1036, true)];
const dot = dv.getFloat32(1040, true);
const lane2 = dv.getFloat32(1044, true);
const viHsum = dv.getInt32(1048, true);
if (hsum !== 24.5 || dot !== 20 || lane2 !== 10 || viHsum !== -10) {
  throw new Error(JSON.stringify({ hsum, simdOut, dot, lane2, viHsum }));
}

// 2. Optionals + MakeEnum/TagOf
const optRes = e.opt_enum_suite();
if (optRes !== 85) throw new Error("opt_enum_suite=" + optRes);

// 3. str::*
const enc = new TextEncoder();
function putStr(off, s) { const b = enc.encode(s); u8.set(b, off); return [off, b.length]; }
const [pa, la] = putStr(2048, "kuda-plan9-simd128");
const [pb, lb] = putStr(2100, "kuda-plan9");
const [pc, lc] = putStr(2150, "simd128");
const [pd, ld] = putStr(2200, "nope");
if (!e.str_eq(pa, la, pa, la) || e.str_eq(pa, la, pb, lb)) throw new Error("str_eq failed");
if (!e.str_starts(pa, la, pb, lb) || e.str_starts(pb, lb, pa, la)) throw new Error("str_starts failed");
if (e.str_index_of(pa, la, pc, lc) !== 11 || e.str_index_of(pa, la, pd, ld) !== -1) throw new Error("str_index_of failed");
if (!e.str_contains(pa, la, pc, lc) || e.str_contains(pa, la, pd, ld)) throw new Error("str_contains failed");

function parse(s) { const [p, l] = putStr(2300, s); return e.parse_i64_or(p, l, -777n); }
const parsed = {
  pos: parse("1234567890123").toString(),
  neg: parse("-98765").toString(),
  max: parse("9223372036854775807").toString(),
  min: parse("-9223372036854775808").toString(),
  ovfPos: parse("9223372036854775808").toString(),
  ovfNeg: parse("-9223372036854775809").toString(),
  bad: parse("12a").toString(),
  empty: parse("").toString(),
  loneMinus: parse("-").toString(),
};
if (parsed.pos !== "1234567890123" || parsed.neg !== "-98765" ||
    parsed.max !== "9223372036854775807" || parsed.min !== "-9223372036854775808" ||
    parsed.ovfPos !== "-777" || parsed.ovfNeg !== "-777" ||
    parsed.bad !== "-777" || parsed.empty !== "-777" || parsed.loneMinus !== "-777") {
  throw new Error("parse_i64 failed: " + JSON.stringify(parsed));
}

// 4. arena::alloc_bytes + remaining + O(1) sp restore
const consumed = e.arena_suite();
const spAfter = e.__kd_arena_sp.value >>> 0;
if (consumed !== 112 || spAfter !== sp0) {
  throw new Error("arena failed: consumed=" + consumed + " sp0=" + sp0 + " spAfter=" + spAfter);
}

// 5. money_mul_bps exact 128-bit split + half-away-from-zero
const m1 = e.mul_bps(1000000n, 250n);           // $1.00 * 2.5% = 25000
const m2 = e.mul_bps(1n, 5000n);                // +0.5 -> +1
const m3 = e.mul_bps(-1n, 5000n);               // -0.5 -> -1
const m4 = e.mul_bps(10000000000000000n, 1500n); // overflow-free (> i64::MAX intermediate!) -> 1.5e15
if (m1 !== 25000n || m2 !== 1n || m3 !== -1n || m4 !== 1500000000000000n) {
  throw new Error("money_mul_bps failed: " + [m1, m2, m3, m4].map(String).join(","));
}

console.log(JSON.stringify({
  wasm_bytes: bytes.length,
  imports: imps.length,
  simd_hsum: hsum,
  dot,
  lane2,
  vi_hsum: viHsum,
  opt_enum: optRes,
  arena_consumed: consumed,
  arena_sp_restored: spAfter === sp0,
  money_big: m4.toString(),
}));
`
	res := runNodeWasmJSON(t, wasm, script)
	t.Logf("phase7a pure primitives verified in Node: %v", res)
}

func TestPhase7AWasm32RforkMountBindHostCalls(t *testing.T) {
	mod := ir.NewModule("phase7a_p9_ns")
	fn := &ir.Func{
		Name:       "ns_demo",
		ExportName: "ns_demo",
		Pub:        true,
		Params:     []ir.Local{{ID: 0, Name: "early", Type: ir.TyBool}},
		Ret:        ir.TyI32,
		Body: []ir.Stmt{
			&ir.RforkBlock{
				Flags: &ir.ConstInt{Ty: ir.TyU32, Val: 1},
				Body: []ir.Stmt{
					&ir.MountStmt{
						Source: &ir.ConstStr{Val: "memfs:/v2"},
						Target: &ir.ConstStr{Val: "/etc/cfg"},
						Flags:  &ir.ConstInt{Ty: ir.TyU32, Val: 0},
					},
					&ir.BindStmt{
						Source: &ir.ConstStr{Val: "/opt/bin"},
						Target: &ir.ConstStr{Val: "/bin"},
						Flags:  &ir.ConstInt{Ty: ir.TyU32, Val: 1},
					},
					&ir.If{
						Cond: &ir.LocalGet{LocalID: 0, Ty: ir.TyBool},
						Then: []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 7}}},
					},
				},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 42}},
		},
	}
	mod.Funcs = []*ir.Func{fn}
	art, err := EmitArtifact(mod)
	if err != nil {
		t.Fatalf("EmitArtifact: %v", err)
	}

	script := `
import fs from "node:fs";
const bytes = fs.readFileSync(process.argv[2]);
const mod = new WebAssembly.Module(bytes);
const imps = WebAssembly.Module.imports(mod).map(i => i.module + "." + i.name);
const events = [];
const dec = new TextDecoder();
let mem;
const readStr = (p, l) => dec.decode(new Uint8Array(mem.buffer, p >>> 0, l >>> 0));
const inst = new WebAssembly.Instance(mod, {
  p9: {
    rfork_enter(flags) { events.push("enter:" + flags); return 0; },
    rfork_exit() { events.push("exit"); },
    mount(sp, sl, dp, dl, fl) { events.push("mount:" + readStr(sp, sl) + "->" + readStr(dp, dl) + ":" + fl); return 0; },
    bind(sp, sl, dp, dl, fl) { events.push("bind:" + readStr(sp, sl) + "->" + readStr(dp, dl) + ":" + fl); return 0; },
  },
});
mem = inst.exports.memory;
const rNormal = inst.exports.ns_demo(0);
const rEarly = inst.exports.ns_demo(1);
if (rNormal !== 42 || rEarly !== 7) throw new Error("unexpected returns: " + rNormal + "," + rEarly);
const want = [
  "enter:1", "mount:memfs:/v2->/etc/cfg:0", "bind:/opt/bin->/bin:1", "exit",
  "enter:1", "mount:memfs:/v2->/etc/cfg:0", "bind:/opt/bin->/bin:1", "exit",
];
if (JSON.stringify(events) !== JSON.stringify(want)) {
  throw new Error("unbalanced/wrong events: " + JSON.stringify(events));
}
console.log(JSON.stringify({ wasm_bytes: bytes.length, imports: imps, events }));
`
	res := runNodeWasmJSON(t, art.Bytes, script)
	t.Logf("phase7a rfork/mount/bind verified in Node: %v", res)
}
