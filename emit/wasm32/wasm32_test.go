package wasm32_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func findNode(t *testing.T) string {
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
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	t.Skip("node binary not available")
	return ""
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func buildGoSXAndSimdModule() *ir.Module {
	mod := ir.NewModule("gosx::wasm32_suite")

	// Exact 24-byte GoSX GSXM mailbox header (@wire(size=24))
	mod.Structs = []*ir.StructDef{
		{
			Name:      "GsxmHeader",
			Pub:       true,
			Repr:      ir.ReprWire,
			WireSize:  24,
			WireAlign: 4,
			Fields: []ir.FieldLayout{
				{Name: "magic", Type: ir.TyU32LE, HasDefault: true, DefaultU64: 0x4d585347},
				{Name: "version", Type: ir.TyU16LE, HasDefault: true, DefaultU64: 1},
				{Name: "opcode", Type: ir.TyU16LE},
				{Name: "request_id", Type: ir.TyU32LE},
				{Name: "payload_size", Type: ir.TyU32LE},
				{Name: "status", Type: ir.TyI32LE, HasDefault: true, DefaultU64: 0},
				{Name: "flags", Type: ir.TyU32LE, HasDefault: true, DefaultU64: 1},
			},
		},
		{
			Name:      "MixedEndianWire",
			Pub:       true,
			Repr:      ir.ReprWire,
			WireSize:  18,
			WireAlign: 2,
			Fields: []ir.FieldLayout{
				{Name: "le32", Type: ir.TyU32LE},
				{Name: "be32", Type: ir.TyU32BE},
				{Name: "be16", Type: ir.TyU16BE},
				{Name: "be64", Type: ir.TyU64BE},
			},
		},
	}

	mod.Enums = []*ir.EnumDef{
		{
			Name: "Opcode",
			Repr: ir.TypeU16,
			Variants: []ir.EnumVariant{
				{Name: "Handshake", Discriminant: 1},
				{Name: "Ping", Discriminant: 2},
				{Name: "Patches", Discriminant: 3},
			},
		},
	}

	// Globals: ID 0 is dead (@target(js)) to verify dense WASM global index remapping!
	mod.Globals = []*ir.Global{
		{ID: 0, Name: "js_only_state", Type: ir.TyU32, Targets: ir.TargetJS, InitU64: 99},
		{ID: 1, Name: "counter_val", Type: ir.TyI32, Targets: ir.TargetWasm32, InitU64: 0},
		{ID: 2, Name: "counter_step", Type: ir.TyI32, Targets: ir.TargetWasm32, InitU64: 1},
	}

	// Plan 9 Fid capability imports (plus an unused p9.ctl that DCE must eliminate!)
	mod.Externs = []*ir.ExternDecl{
		{
			Name: "p9_open", ImportMod: "p9", ImportName: "open", Targets: ir.TargetWasm32,
			Params: []ir.Local{{ID: 0, Name: "path", Type: ir.TyStr}, {ID: 1, Name: "mode", Type: ir.TyU32}},
			Ret:    ir.TyFid,
		},
		{
			Name: "p9_write", ImportMod: "p9", ImportName: "write", Targets: ir.TargetWasm32,
			Params: []ir.Local{{ID: 0, Name: "fid", Type: ir.TyFid}, {ID: 1, Name: "data", Type: ir.TySliceU8}},
			Ret:    ir.TyI32,
		},
		{
			Name: "p9_clunk", ImportMod: "p9", ImportName: "clunk", Targets: ir.TargetWasm32,
			Params: []ir.Local{{ID: 0, Name: "fid", Type: ir.TyFid}},
			Ret:    ir.TyVoid,
		},
		{
			Name: "p9_unused_ctl", ImportMod: "p9", ImportName: "ctl", Targets: ir.TargetWasm32,
			Params: []ir.Local{{ID: 0, Name: "fid", Type: ir.TyFid}},
			Ret:    ir.TyI32,
		},
	}

	const manifestHash = "d6e5b12479e91e133bbac449ee699dad7ea67bdeda56eec2075821a65098c9e9"

	// Helper: write_lp_str(dst: u32, s: str) -> u32
	fnWriteLpStr := &ir.Func{
		Name:    "write_lp_str",
		Targets: ir.TargetWasm32,
		Params: []ir.Local{
			{ID: 0, Name: "dst", Type: ir.TyU32, IsParam: true},
			{ID: 1, Name: "s", Type: ir.TyStr, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "n", Type: ir.TyU32},
		},
		Ret: ir.TyU32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TyStr}}},
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Offset: 0, Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
			&ir.MemCopy{
				Dst: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 4}, Ty: ir.TyU32},
				Src: &ir.SlicePtr{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TyStr}, Ty: ir.TyU32},
				Len: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
			},
			&ir.Return{Val: &ir.Binary{
				Op:    "+",
				Left:  &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 4}, Ty: ir.TyU32},
				Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
				Ty:    ir.TyU32,
			}},
		},
	}

	// 1. Export: gsxm_handshake(req: []u8) -> []u8 (GoSX ABIVersion=5, MailboxVersion=1, 0x4d585347)
	gsxmTy := ir.StructType("GsxmHeader")
	fnHandshake := &ir.Func{
		Name:       "gsxm_handshake",
		ExportName: "gsxm_handshake",
		Pub:        true,
		Targets:    ir.TargetWasm32,
		Params:     []ir.Local{{ID: 0, Name: "req", Type: ir.TySliceU8, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "req_ptr", Type: ir.PtrOf(gsxmTy, false)},
			{ID: 2, Name: "out_base", Type: ir.TyU32},
			{ID: 3, Name: "p", Type: ir.TyU32},
			{ID: 4, Name: "hdr", Type: gsxmTy},
		},
		Ret: ir.TySliceU8,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
		},
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 24}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: &ir.SliceMake{Ptr: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Len: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Ty: ir.TySliceU8}}},
			},
			&ir.LocalSet{LocalID: 1, Val: &ir.SlicePtr{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Ty: ir.PtrOf(gsxmTy, false)}},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "||",
					Left:  &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.PtrOf(gsxmTy, false)}, Field: "magic", Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 0x4d585347}, Ty: ir.TyBool},
					Right: &ir.Binary{Op: "!=", Left: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.PtrOf(gsxmTy, false)}, Field: "version", Ty: ir.TyU16}, Right: &ir.ConstInt{Ty: ir.TyU16, Val: 1}, Ty: ir.TyBool},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Return{Val: &ir.SliceMake{Ptr: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Len: &ir.ConstInt{Ty: ir.TyU32, Val: 0}, Ty: ir.TySliceU8}}},
			},
			// Write response frame at fixed scratch buffer 20480
			&ir.LocalSet{LocalID: 2, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 20480}},
			&ir.LocalSet{LocalID: 3, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 20480 + 24}},
			// ABIVersion = 5, FeatureMask = 0x11 (Core|Islands), MailboxVersion = 1
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Offset: 0, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 5}},
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Offset: 4, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0x11}},
			&ir.MemStore{Kind: ir.TypeU16LE, Addr: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Offset: 8, Val: &ir.ConstInt{Ty: ir.TyU16, Val: 1}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 10}, Ty: ir.TyU32}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "write_lp_str", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, &ir.ConstStr{Val: "core"}}, Ty: ir.TyU32}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Call{FuncName: "write_lp_str", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, &ir.ConstStr{Val: manifestHash}}, Ty: ir.TyU32}},
			// Materialize GsxmHeader via StructLit (verifying default fields magic=0x4d585347, version=1, flags=1!)
			&ir.LocalSet{
				LocalID: 4,
				Val: &ir.StructLit{
					StructName: "GsxmHeader",
					Ty:         gsxmTy,
					Fields: []ir.StructLitField{
						{Name: "opcode", Val: &ir.ConstInt{Ty: ir.TyU16, Val: 1}},
						{Name: "request_id", Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.PtrOf(gsxmTy, false)}, Field: "request_id", Ty: ir.TyU32}},
						{Name: "payload_size", Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 20480 + 24}, Ty: ir.TyU32}},
					},
				},
			},
			&ir.MemCopy{
				Dst: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
				Src: &ir.LocalGet{LocalID: 4, Ty: gsxmTy},
				Len: &ir.ConstInt{Ty: ir.TyU32, Val: 24},
			},
			&ir.Return{
				Val: &ir.SliceMake{
					Ptr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
					Len: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Ty: ir.TyU32},
					Ty:  ir.TySliceU8,
				},
			},
		},
	}

	// 2. Export: island_dispatch(action: u32, arg: i32, req_id: u32) -> i32
	// Exercises ArenaBlock + Defer + Plan 9 Fid open/write/clunk + Switch + GSXM Patches frame!
	fnIslandDispatch := &ir.Func{
		Name:       "island_dispatch",
		ExportName: "island_dispatch",
		Pub:        true,
		Targets:    ir.TargetWasm32,
		Uses:       []ir.UsesRow{{Path: "/dom/island", Mode: ir.CapWO}},
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
		},
		Params: []ir.Local{
			{ID: 0, Name: "action", Type: ir.TyU32, IsParam: true},
			{ID: 1, Name: "arg", Type: ir.TyI32, IsParam: true},
			{ID: 2, Name: "req_id", Type: ir.TyU32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 3, Name: "frame_arena", Type: ir.TyArena},
			{ID: 4, Name: "pkt", Type: ir.TyU32},
			{ID: 5, Name: "fid", Type: ir.TyFid},
			{ID: 6, Name: "p", Type: ir.TyU32},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.Switch{
				Scrutinee: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32},
				Cases: []ir.SwitchCase{
					{
						TagValues: []int64{0},
						Body: []ir.Stmt{
							&ir.GlobalSet{GlobalID: 1, Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}},
							&ir.GlobalSet{GlobalID: 2, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
						},
					},
					{
						TagValues: []int64{1},
						Body: []ir.Stmt{
							&ir.GlobalSet{GlobalID: 1, Val: &ir.Binary{Op: "+", Left: &ir.GlobalGet{GlobalID: 1, Ty: ir.TyI32}, Right: &ir.GlobalGet{GlobalID: 2, Ty: ir.TyI32}, Ty: ir.TyI32}},
						},
					},
					{
						TagValues: []int64{2},
						Body: []ir.Stmt{
							&ir.GlobalSet{GlobalID: 1, Val: &ir.Binary{Op: "-", Left: &ir.GlobalGet{GlobalID: 1, Ty: ir.TyI32}, Right: &ir.GlobalGet{GlobalID: 2, Ty: ir.TyI32}, Ty: ir.TyI32}},
						},
					},
					{
						TagValues: []int64{3},
						Body: []ir.Stmt{
							&ir.GlobalSet{GlobalID: 2, Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyI32}},
							&ir.GlobalSet{GlobalID: 1, Val: &ir.Binary{Op: "+", Left: &ir.GlobalGet{GlobalID: 1, Ty: ir.TyI32}, Right: &ir.GlobalGet{GlobalID: 2, Ty: ir.TyI32}, Ty: ir.TyI32}},
						},
					},
				},
			},
			&ir.ArenaBlock{
				LocalID:  3,
				Name:     "frame",
				Capacity: &ir.ConstInt{Ty: ir.TyU32, Val: 4096},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "__kd_arena_alloc", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU32, Val: 256}}, Ty: ir.TyU32}},
					&ir.LocalSet{
						LocalID: 5,
						Val: &ir.Call{
							FuncName: "p9_open",
							IsExtern: true,
							Args:     []ir.Expr{&ir.ConstStr{Val: "/dom/island/counter-1/patches"}, &ir.ConstInt{Ty: ir.TyU32, Val: 1}},
							Ty:       ir.TyFid,
						},
					},
					&ir.Defer{
						Body: []ir.Stmt{
							&ir.Eval{Expr: &ir.Call{FuncName: "p9_clunk", IsExtern: true, Args: []ir.Expr{&ir.LocalGet{LocalID: 5, Ty: ir.TyFid}}, Ty: ir.TyVoid}},
						},
					},
					// Encode 24B GSXM header + islandID "counter-1" + i32 count payload
					&ir.LocalSet{LocalID: 6, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 24}, Ty: ir.TyU32}},
					&ir.LocalSet{LocalID: 6, Val: &ir.Call{FuncName: "write_lp_str", Args: []ir.Expr{&ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, &ir.ConstStr{Val: "counter-1"}}, Ty: ir.TyU32}},
					&ir.MemStore{Kind: ir.TypeI32LE, Addr: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, Offset: 0, Val: &ir.GlobalGet{GlobalID: 1, Ty: ir.TyI32}},
					&ir.LocalSet{LocalID: 6, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 4}, Ty: ir.TyU32}},
					// Header fields via FieldSet
					&ir.FieldSet{Base: &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)}, Field: "magic", Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0x4d585347}},
					&ir.FieldSet{Base: &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)}, Field: "version", Val: &ir.ConstInt{Ty: ir.TyU16, Val: 1}},
					&ir.FieldSet{Base: &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)}, Field: "opcode", Val: &ir.ConstInt{Ty: ir.TyU16, Val: 3}},
					&ir.FieldSet{Base: &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)}, Field: "request_id", Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
					&ir.FieldSet{
						Base:  &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)},
						Field: "payload_size",
						Val:   &ir.Binary{Op: "-", Left: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 24}, Ty: ir.TyU32},
					},
					&ir.FieldSet{Base: &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)}, Field: "status", Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
					&ir.FieldSet{Base: &ir.Cast{Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, DstTy: ir.PtrOf(gsxmTy, true)}, Field: "flags", Val: &ir.ConstInt{Ty: ir.TyU32, Val: 1}},
					&ir.Eval{
						Expr: &ir.Call{
							FuncName: "p9_write",
							IsExtern: true,
							Args: []ir.Expr{
								&ir.LocalGet{LocalID: 5, Ty: ir.TyFid},
								&ir.SliceMake{
									Ptr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32},
									Len: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Ty: ir.TyU32},
									Ty:  ir.TySliceU8,
								},
							},
							Ty: ir.TyI32,
						},
					},
					&ir.Return{Val: &ir.GlobalGet{GlobalID: 1, Ty: ir.TyI32}},
				},
			},
		},
	}

	// 3. Export: simd_frustum_dot4(cx_ptr: u32, cy_ptr: u32, cz_ptr: u32, out_ptr: u32, count_vec4: u32) -> f32
	// Exercises real WebAssembly simd128 v128.load, v128.const, f32x4.splat, f32x4.mul, f32x4.add, v128.store, and dot!
	fnSimdKernel := &ir.Func{
		Name:       "simd_frustum_dot4",
		ExportName: "simd_frustum_dot4",
		Pub:        true,
		Targets:    ir.TargetWasm32,
		Params: []ir.Local{
			{ID: 0, Name: "cx_ptr", Type: ir.TyU32, IsParam: true},
			{ID: 1, Name: "cy_ptr", Type: ir.TyU32, IsParam: true},
			{ID: 2, Name: "cz_ptr", Type: ir.TyU32, IsParam: true},
			{ID: 3, Name: "out_ptr", Type: ir.TyU32, IsParam: true},
			{ID: 4, Name: "count_vec4", Type: ir.TyU32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 5, Name: "i", Type: ir.TyU32},
			{ID: 6, Name: "off", Type: ir.TyU32},
			{ID: 7, Name: "nx", Type: ir.TyVec4f},
			{ID: 8, Name: "ny", Type: ir.TyVec4f},
			{ID: 9, Name: "nz", Type: ir.TyVec4f},
			{ID: 10, Name: "nw", Type: ir.TyVec4f},
			{ID: 11, Name: "acc", Type: ir.TyVec4f},
			{ID: 12, Name: "d", Type: ir.TyVec4f},
		},
		Ret: ir.TyF32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 7, Val: &ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 0.5}}, Ty: ir.TyVec4f}},
			&ir.LocalSet{LocalID: 8, Val: &ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: -0.25}}, Ty: ir.TyVec4f}},
			&ir.LocalSet{LocalID: 9, Val: &ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1.0}}, Ty: ir.TyVec4f}},
			&ir.LocalSet{LocalID: 10, Val: &ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 2.0}}, Ty: ir.TyVec4f}},
			&ir.LocalSet{LocalID: 11, Val: &ir.SimdOp{Op: "make", Args: []ir.Expr{
				&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0},
				&ir.ConstFloat{Ty: ir.TyF32, Val: 0}, &ir.ConstFloat{Ty: ir.TyF32, Val: 0},
			}, Ty: ir.TyVec4f}},
			&ir.ForRange{
				ItemID: 5,
				Start:  &ir.ConstInt{Ty: ir.TyU32, Val: 0},
				End:    &ir.LocalGet{LocalID: 4, Ty: ir.TyU32},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 6, Val: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 5, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 16}, Ty: ir.TyU32}},
					// d = cx*nx + cy*ny + cz*nz + nw
					&ir.LocalSet{
						LocalID: 12,
						Val: &ir.Binary{
							Op: "+",
							Left: &ir.Binary{
								Op: "+",
								Left: &ir.SimdOp{
									Op: "fma",
									Args: []ir.Expr{
										&ir.SimdOp{Op: "load", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}}, Ty: ir.TyVec4f},
										&ir.LocalGet{LocalID: 7, Ty: ir.TyVec4f},
										&ir.LocalGet{LocalID: 10, Ty: ir.TyVec4f},
									},
									Ty: ir.TyVec4f,
								},
								Right: &ir.Binary{
									Op:    "*",
									Left:  &ir.SimdOp{Op: "load", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}}, Ty: ir.TyVec4f},
									Right: &ir.LocalGet{LocalID: 8, Ty: ir.TyVec4f},
									Ty:    ir.TyVec4f,
								},
								Ty: ir.TyVec4f,
							},
							Right: &ir.Binary{
								Op:    "*",
								Left:  &ir.SimdOp{Op: "load", Args: []ir.Expr{&ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}}, Ty: ir.TyVec4f},
								Right: &ir.LocalGet{LocalID: 9, Ty: ir.TyVec4f},
								Ty:    ir.TyVec4f,
							},
							Ty: ir.TyVec4f,
						},
					},
					&ir.Eval{Expr: &ir.SimdOp{
						Op: "store",
						Args: []ir.Expr{
							&ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, Ty: ir.TyU32},
							&ir.LocalGet{LocalID: 12, Ty: ir.TyVec4f},
						},
						Ty: ir.TyVoid,
					}},
					&ir.LocalSet{
						LocalID: 11,
						Val:     &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 11, Ty: ir.TyVec4f}, Right: &ir.LocalGet{LocalID: 12, Ty: ir.TyVec4f}, Ty: ir.TyVec4f},
					},
				},
			},
			// Horizontal sum via dot(acc, splat(1.0))
			&ir.Return{
				Val: &ir.SimdOp{
					Op: "dot",
					Args: []ir.Expr{
						&ir.LocalGet{LocalID: 11, Ty: ir.TyVec4f},
						&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1.0}}, Ty: ir.TyVec4f},
					},
					Ty: ir.TyF32,
				},
			},
		},
	}

	// 4. Export: scene_aabb_digest_64(count: u32) -> u32 (bit-exact 0x335a52c0 golden parity)
	fnAabbDigest := &ir.Func{
		Name:       "scene_aabb_digest",
		ExportName: "scene_aabb_digest",
		Pub:        true,
		Targets:    ir.TargetWasm32,
		Params:     []ir.Local{{ID: 0, Name: "count", Type: ir.TyU32, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "acc", Type: ir.TyU32},
			{ID: 2, Name: "i", Type: ir.TyU32},
			{ID: 3, Name: "fi", Type: ir.TyF32},
			{ID: 4, Name: "dx", Type: ir.TyF32},
			{ID: 5, Name: "dy", Type: ir.TyF32},
			{ID: 6, Name: "dz", Type: ir.TyF32},
			{ID: 7, Name: "diag", Type: ir.TyF32},
		},
		Ret: ir.TyU32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 1, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0x811c9dc5}},
			&ir.ForRange{
				ItemID: 2,
				Start:  &ir.ConstInt{Ty: ir.TyU32, Val: 0},
				End:    &ir.LocalGet{LocalID: 0, Ty: ir.TyU32},
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: 3, Val: &ir.Cast{Src: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 1}, Ty: ir.TyU32}, DstTy: ir.TyF32}},
					// dx = (1.5*sx + tx) - (-1.0*sx + tx), sx = 1.25 + fi*0.01, tx = fi*0.5
					&ir.LocalSet{LocalID: 4, Val: &ir.Binary{
						Op: "-",
						Left: &ir.Binary{
							Op:    "+",
							Left:  &ir.Binary{Op: "*", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.5}, Right: &ir.Binary{Op: "+", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.25}, Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.01}, Ty: ir.TyF32}, Ty: ir.TyF32}, Ty: ir.TyF32},
							Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.5}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
						Right: &ir.Binary{
							Op:    "+",
							Left:  &ir.Binary{Op: "*", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: -1.0}, Right: &ir.Binary{Op: "+", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.25}, Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.01}, Ty: ir.TyF32}, Ty: ir.TyF32}, Ty: ir.TyF32},
							Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.5}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
						Ty: ir.TyF32,
					}},
					&ir.LocalSet{LocalID: 5, Val: &ir.Binary{
						Op: "-",
						Left: &ir.Binary{
							Op:    "+",
							Left:  &ir.Binary{Op: "*", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 2.0}, Right: &ir.Binary{Op: "+", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.75}, Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.02}, Ty: ir.TyF32}, Ty: ir.TyF32}, Ty: ir.TyF32},
							Right: &ir.Binary{Op: "*", Left: &ir.Unary{Op: "-", Operand: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.25}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
						Right: &ir.Binary{
							Op:    "+",
							Left:  &ir.Binary{Op: "*", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: -2.0}, Right: &ir.Binary{Op: "+", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.75}, Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.02}, Ty: ir.TyF32}, Ty: ir.TyF32}, Ty: ir.TyF32},
							Right: &ir.Binary{Op: "*", Left: &ir.Unary{Op: "-", Operand: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.25}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
						Ty: ir.TyF32,
					}},
					&ir.LocalSet{LocalID: 6, Val: &ir.Binary{
						Op: "-",
						Left: &ir.Binary{
							Op:    "+",
							Left:  &ir.Binary{Op: "*", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 3.0}, Right: &ir.Binary{Op: "+", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.5}, Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.005}, Ty: ir.TyF32}, Ty: ir.TyF32}, Ty: ir.TyF32},
							Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.0}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
						Right: &ir.Binary{
							Op:    "+",
							Left:  &ir.Binary{Op: "*", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: -0.5}, Right: &ir.Binary{Op: "+", Left: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.5}, Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.005}, Ty: ir.TyF32}, Ty: ir.TyF32}, Ty: ir.TyF32},
							Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyF32}, Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.0}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
						Ty: ir.TyF32,
					}},
					&ir.LocalSet{
						LocalID: 7,
						Val: &ir.MathUnary{
							Op: "f32_sqrt",
							Arg: &ir.Binary{
								Op: "+",
								Left: &ir.Binary{
									Op:    "+",
									Left:  &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyF32}, Right: &ir.LocalGet{LocalID: 4, Ty: ir.TyF32}, Ty: ir.TyF32},
									Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 5, Ty: ir.TyF32}, Right: &ir.LocalGet{LocalID: 5, Ty: ir.TyF32}, Ty: ir.TyF32},
									Ty:    ir.TyF32,
								},
								Right: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 6, Ty: ir.TyF32}, Right: &ir.LocalGet{LocalID: 6, Ty: ir.TyF32}, Ty: ir.TyF32},
								Ty:    ir.TyF32,
							},
							Ty: ir.TyF32,
						},
					},
					&ir.LocalSet{
						LocalID: 1,
						Val: &ir.Binary{
							Op:    "*",
							Left:  &ir.Binary{Op: "^", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}, Right: &ir.MathUnary{Op: "f32_bits", Arg: &ir.LocalGet{LocalID: 7, Ty: ir.TyF32}, Ty: ir.TyU32}, Ty: ir.TyU32},
							Right: &ir.ConstInt{Ty: ir.TyU32, Val: 0x01000193},
							Ty:    ir.TyU32,
						},
					},
				},
			},
			&ir.Return{Val: &ir.LocalGet{LocalID: 1, Ty: ir.TyU32}},
		},
	}

	// 5. Export: test_mixed_endian_and_result(addr: u32, fail_it: bool) -> !u64
	mixedTy := ir.StructType("MixedEndianWire")
	resU32 := ir.ResultOf(ir.TyU32, nil)
	fnCheckPositive := &ir.Func{
		Name:    "check_positive",
		Targets: ir.TargetWasm32,
		Params:  []ir.Local{{ID: 0, Name: "fail_it", Type: ir.TyBool, IsParam: true}},
		Ret:     resU32,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.LocalGet{LocalID: 0, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Fail{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 22}}}, // EINVAL = 22
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0x12345678}},
		},
	}
	fnMixedEndian := &ir.Func{
		Name:       "test_mixed_endian",
		ExportName: "test_mixed_endian",
		Pub:        true,
		Targets:    ir.TargetWasm32,
		Params: []ir.Local{
			{ID: 0, Name: "addr", Type: ir.TyU32, IsParam: true},
			{ID: 1, Name: "fail_it", Type: ir.TyBool, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "v", Type: ir.TyU32},
			{ID: 3, Name: "p", Type: ir.PtrOf(mixedTy, true)},
		},
		Ret: resU32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: &ir.TryExpr{Operand: &ir.Call{FuncName: "check_positive", Args: []ir.Expr{&ir.LocalGet{LocalID: 1, Ty: ir.TyBool}}, Ty: resU32}, Ty: ir.TyU32}},
			&ir.LocalSet{LocalID: 3, Val: &ir.Cast{Src: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, DstTy: ir.PtrOf(mixedTy, true)}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 3, Ty: ir.PtrOf(mixedTy, true)}, Field: "le32", Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 3, Ty: ir.PtrOf(mixedTy, true)}, Field: "be32", Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 3, Ty: ir.PtrOf(mixedTy, true)}, Field: "be16", Val: &ir.ConstInt{Ty: ir.TyU16, Val: 0xCAFE}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 3, Ty: ir.PtrOf(mixedTy, true)}, Field: "be64", Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0x0102030405060708}},
			// Read back be32 and verify == v
			&ir.Return{Val: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 3, Ty: ir.PtrOf(mixedTy, true)}, Field: "be32", Ty: ir.TyU32}},
		},
	}

	// Dead C23-only function to verify target DCE strips it completely
	fnDeadC23 := &ir.Func{
		Name:       "c23_only_main",
		ExportName: "main",
		Pub:        true,
		Targets:    ir.TargetC23,
		Ret:        ir.TyI32,
		Body:       []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}}},
	}

	mod.Funcs = []*ir.Func{
		fnWriteLpStr,
		fnHandshake,
		fnIslandDispatch,
		fnSimdKernel,
		fnAabbDigest,
		fnCheckPositive,
		fnMixedEndian,
		fnDeadC23,
	}
	return mod
}

func TestFreestandingWasm32Simd128AndGoSXInNode(t *testing.T) {
	node := findNode(t)
	mod := buildGoSXAndSimdModule()

	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("EmitArtifact failed: %v", err)
	}
	if !bytes.HasPrefix(art.Bytes, []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}) {
		t.Fatalf("invalid WASM binary magic")
	}
	// Verify compact freestanding size (< 4 KiB raw!)
	if len(art.Bytes) > 4096 {
		t.Fatalf("expected compact freestanding .wasm <= 4096 B, got %d B", len(art.Bytes))
	}
	// Verify unused `ctl` extern and `c23_only_main` were eliminated by DCE
	if bytes.Contains(art.Bytes, []byte("c23_only_main")) || bytes.Contains(art.Bytes, []byte("unused_ctl")) {
		t.Fatalf("DCE failed to strip non-wasm32/unused symbols")
	}
	// Verify 0xFD simd128 prefix opcodes are present
	if !bytes.Contains(art.Bytes, []byte{0xFD}) {
		t.Fatalf("expected 0xFD simd128 instructions in emitted .wasm")
	}

	// Verify receipt zero-alloc proofs & arenas_used
	recJSON, err := art.Receipt.MarshalJSONIndent()
	if err != nil {
		t.Fatalf("Receipt.MarshalJSONIndent: %v", err)
	}
	if !bytes.Contains(recJSON, []byte(`"allocates": null`)) || !bytes.Contains(recJSON, []byte(`"frame"`)) {
		t.Fatalf("unexpected receipt:\n%s", string(recJSON))
	}

	tmpDir := t.TempDir()
	wasmPath := filepath.Join(tmpDir, "suite.wasm")
	if err := os.WriteFile(wasmPath, art.Bytes, 0o644); err != nil {
		t.Fatalf("write wasm: %v", err)
	}

	jsRunner := filepath.Join(tmpDir, "verify.mjs")
	const script = `
import fs from "node:fs";

const wasmBytes = fs.readFileSync(process.argv[2]);
if (!WebAssembly.validate(wasmBytes)) {
  throw new Error("WebAssembly.validate rejected emitted binary");
}

let openCount = 0;
let clunkCount = 0;
let lastWritePath = "";
let lastPatchFrame = null;
const fids = new Map();
let nextFid = 1;
let mem = null;

const decodeSlice = (packed) => {
  const ptr = Number(packed & 0xffffffffn);
  const len = Number(packed >> 32n);
  return new Uint8Array(mem.buffer, ptr, len);
};

const { instance } = await WebAssembly.instantiate(wasmBytes, {
  p9: {
    open(pathPacked, mode) {
      openCount++;
      const path = new TextDecoder().decode(decodeSlice(pathPacked));
      const fid = nextFid++;
      fids.set(fid, { path, mode });
      return fid;
    },
    write(fid, dataPacked) {
      const entry = fids.get(fid);
      if (!entry) throw new Error("invalid fid " + fid);
      lastWritePath = entry.path;
      lastPatchFrame = decodeSlice(dataPacked).slice();
      return lastPatchFrame.byteLength;
    },
    clunk(fid) {
      if (!fids.delete(fid)) throw new Error("double/unknown clunk " + fid);
      clunkCount++;
    },
  },
});

const ex = instance.exports;
mem = ex.memory;
const initialArenaSP = ex.__kd_arena_sp.value;

// 1. Verify GoSX 24B GSXM Handshake (ABIVersion=5, MailboxVersion=1, FeatureMask=0x11)
const reqPtr = 4096;
const dvReq = new DataView(mem.buffer, reqPtr, 28);
dvReq.setUint32(0, 0x4d585347, true);
dvReq.setUint16(4, 1, true);
dvReq.setUint16(6, 1, true);
dvReq.setUint32(8, 42, true);
dvReq.setUint32(12, 4, true);
dvReq.setInt32(16, 0, true);
dvReq.setUint32(20, 0, true);
dvReq.setUint32(24, 0x11, true);

const hsPacked = ex.gsxm_handshake((28n << 32n) | BigInt(reqPtr));
const hsBytes = decodeSlice(hsPacked);
if (hsBytes.byteLength !== 110) throw new Error("handshake len=" + hsBytes.byteLength);
const hsView = new DataView(hsBytes.buffer, hsBytes.byteOffset, hsBytes.byteLength);
if (hsView.getUint32(0, true) !== 0x4d585347) throw new Error("bad GSXM magic");
if (hsView.getUint32(24, true) !== 5) throw new Error("bad ABIVersion");
if (hsView.getUint32(28, true) !== 0x11) throw new Error("bad FeatureMask");

// 2. Verify Reactive Island + Plan 9 Fid + Defer clunk + O(1) Arena reset across 5,000 events
if (ex.island_dispatch(0, 10, 100) !== 10) throw new Error("reset failed");
if (ex.island_dispatch(1, 0, 101) !== 11) throw new Error("inc failed");
if (ex.island_dispatch(3, 5, 102) !== 16) throw new Error("step+5 failed");
if (ex.island_dispatch(2, 0, 103) !== 11) throw new Error("dec failed");
for (let i = 0; i < 5000; i++) ex.island_dispatch(1, 0, 200 + i);

if (openCount !== clunkCount || fids.size !== 0) {
  throw new Error("Fid leak: open=" + openCount + " clunk=" + clunkCount);
}
if (ex.__kd_arena_sp.value !== initialArenaSP) {
  throw new Error("Arena SP drifted: " + ex.__kd_arena_sp.value + " vs " + initialArenaSP);
}
const pfView = new DataView(lastPatchFrame.buffer, lastPatchFrame.byteOffset, lastPatchFrame.byteLength);
if (pfView.getUint32(0, true) !== 0x4d585347 || pfView.getUint16(6, true) !== 3) {
  throw new Error("invalid patch GSXM header");
}
if (lastWritePath !== "/dom/island/counter-1/patches") {
  throw new Error("unexpected Plan 9 patch path: " + lastWritePath);
}

// 3. Verify WebAssembly simd128 (4-wide f32x4 SoA frustum plane evaluation + dot product)
const cxPtr = 8192, cyPtr = 8256, czPtr = 8320, outPtr = 8384;
const f32Mem = new Float32Array(mem.buffer);
const cx = [1, 2, 3, 4, 5, 6, 7, 8];
const cy = [2, 4, 6, 8, 1, 3, 5, 7];
const cz = [0.5, 1.5, 2.5, 3.5, 4.5, 5.5, 6.5, 7.5];
f32Mem.set(cx, cxPtr / 4);
f32Mem.set(cy, cyPtr / 4);
f32Mem.set(cz, czPtr / 4);

const simdSum = ex.simd_frustum_dot4(cxPtr, cyPtr, czPtr, outPtr, 2);
let refSum = 0;
for (let i = 0; i < 8; i++) {
  const want = cx[i] * 0.5 + 2.0 + cy[i] * -0.25 + cz[i] * 1.0;
  const got = f32Mem[outPtr / 4 + i];
  if (Math.abs(got - want) > 1e-6) throw new Error("simd lane " + i + ": got " + got + " want " + want);
  refSum += want;
}
if (Math.abs(simdSum - refSum) > 1e-5) throw new Error("simd dot sum mismatch: " + simdSum + " vs " + refSum);

// 4. Verify 3D Scene AABB IEEE-754 bit-exact golden digest (0x335a52c0)
const aabbDigest = ex.scene_aabb_digest(64) >>> 0;
if (aabbDigest !== 0x335a52c0) {
  throw new Error("AABB digest mismatch: 0x" + aabbDigest.toString(16));
}

// 5. Verify Mixed Little/Big-Endian @wire struct & Result/TryExpr (?) error propagation
const wireAddr = 12288;
const resOk = ex.test_mixed_endian(wireAddr, 0);
if ((resOk & 0xffffffffn) !== 0n || Number(resOk >> 32n) !== 0x12345678) {
  throw new Error("expected Ok(0x12345678), got " + resOk.toString(16));
}
const wv = new DataView(mem.buffer, wireAddr, 18);
if (wv.getUint32(0, true) !== 0x12345678) throw new Error("le32 mismatch");
if (wv.getUint32(4, false) !== 0x12345678) throw new Error("be32 mismatch");
if (wv.getUint16(8, false) !== 0xcafe) throw new Error("be16 mismatch");
if (wv.getBigUint64(10, false) !== 0x0102030405060708n) throw new Error("be64 mismatch");

const resErr = ex.test_mixed_endian(wireAddr, 1);
if (Number(resErr & 0xffffffffn) !== 22) {
  throw new Error("expected Fail(22), got " + resErr.toString(16));
}

console.log(JSON.stringify({
  wasm_bytes: wasmBytes.byteLength,
  handshake_bytes: hsBytes.byteLength,
  fids_opened_and_clunked: openCount,
  arena_sp_restored: ex.__kd_arena_sp.value === initialArenaSP,
  simd_sum: simdSum,
  aabb_digest: "0x" + aabbDigest.toString(16),
}));
`
	if err := os.WriteFile(jsRunner, []byte(script), 0o644); err != nil {
		t.Fatalf("write runner: %v", err)
	}

	cmd := exec.Command(node, jsRunner, wasmPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed (%v):\n%s", err, string(out))
	}
	var report map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(out), &report); err != nil {
		t.Fatalf("parse node output %q: %v", string(out), err)
	}
	t.Logf("verified freestanding wasm32+simd128 in Node: %s", bytes.TrimSpace(out))
}

func TestConcurrentEmitRaceSafety(t *testing.T) {
	mod := buildGoSXAndSimdModule()
	var wg sync.WaitGroup
	results := make([][]byte, 16)
	errs := make([]error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = wasm32.Emit(mod)
		}(i)
	}
	wg.Wait()
	for i := 0; i < 16; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if !bytes.Equal(results[0], results[i]) {
			t.Fatalf("non-deterministic wasm32 output on worker %d", i)
		}
	}
}

func TestEndToEndKudaSourceToWasm32InNode(t *testing.T) {
	node := findNode(t)

	src := `
pkg gosx.island_e2e

@wire(size = 24, align = 4)
@derive(Eq, Wire)
struct GsxmHeader {
    magic: u32le = 0x4d585347,
    version: u16le = 1,
    opcode: u16le,
    request_id: u32le,
    payload_size: u32le,
    status: i32le,
    flags: u32le,
}

@assert_fact(allocates == false)
@target(wasm32)
@export("emit_island_frame")
func emit_island_frame(req_id: u32, scale: f32) -> !u32 uses /dom/island:rw {
    let fd: Fid = plan9.open("/dom/island/c0/patches", OpenMode.Write)?;

    arena frame(4KiB) {
        let scratch = frame.alloc(64);
        scratch[0] = 0x47;
        let hdr = GsxmHeader.{
            opcode: 2,
            request_id: req_id,
            payload_size: 0,
            status: 0,
            flags: 1,
        };
        plan9.write(fd, hdr.as_bytes());
    }
    defer plan9.clunk(fd);

    let v: vec4f = simd.fma(simd.splat(scale), simd.splat(2.0f32), simd.splat(1.0f32));
    let lane0: f32 = v.x;
    return (lane0 as u32) + @sizeof(GsxmHeader);
}

@target(js)
@export("host_only_helper")
func host_only_helper(x: any) -> any {
    return x;
}
`
	fullMod, diags, err := frontend.Compile("island_e2e.kd", []byte(src), frontend.WithPtrSize(4))
	if err != nil {
		t.Fatalf("Compile failed: %v\ndiags=%+v", err, diags)
	}
	mod := fullMod.DCE(ir.TargetWasm32)
	if mod.FuncByName("host_only_helper") != nil {
		t.Fatalf("expected @target(js) host_only_helper to be eliminated by TargetWasm32 DCE")
	}

	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("EmitArtifact failed: %v", err)
	}
	if len(art.Bytes) == 0 || art.Receipt == nil {
		t.Fatalf("empty artifact or receipt")
	}

	// Also emit the paired @target(js) Plan 9 CapBridge from emit/js and prove zero-glue wasm32+js interoperability!
	jsBundle, err := js.EmitWithReceipt(fullMod, js.Options{Minify: true, WasmBridge: true})
	if err != nil {
		t.Fatalf("js.EmitWithReceipt failed: %v", err)
	}

	tmpDir := t.TempDir()
	wasmPath := filepath.Join(tmpDir, "island_e2e.wasm")
	if err := os.WriteFile(wasmPath, art.Bytes, 0o644); err != nil {
		t.Fatalf("write wasm: %v", err)
	}
	bridgePath := filepath.Join(tmpDir, "bridge.mjs")
	if err := os.WriteFile(bridgePath, jsBundle.JS, 0o644); err != nil {
		t.Fatalf("write bridge.mjs: %v", err)
	}

	const runnerMJS = `
import fs from "node:fs";
import assert from "node:assert/strict";
import { instantiateWasm } from "./bridge.mjs";

const wasmBytes = fs.readFileSync(process.argv[2]);
assert.equal(WebAssembly.validate(wasmBytes), true, "WebAssembly.validate failed on e2e .kd module");

// Instantiate emitted freestanding wasm32 directly through emit/js's synthesized Plan 9 CapBridge!
const app = await instantiateWasm(wasmBytes, {});
const ex = app.raw;
const sp0 = ex.__kd_arena_sp.value;

const res = ex.emit_island_frame(77, 3.0);
const errCode = Number(BigInt.asUintN(32, res));
const okVal = Number(BigInt.asUintN(32, res >> 32n));
assert.equal(errCode, 0);
// lane0 = 3.0 * 2.0 + 1.0 = 7; + sizeof(GsxmHeader)=24 => 31
assert.equal(okVal, 31);
assert.equal(ex.__kd_arena_sp.value, sp0, "lexical arena SP must be restored");
assert.equal(app.bridge.stats().activeHandles, 0, "defer plan9::clunk(fd) must release Fid in CapBridge slab");
assert.equal(app.bridge.stats().freeCount, 1, "clunked Fid must return to CapBridge free list");

console.log(JSON.stringify({ e2e_wasm_bytes: wasmBytes.length, js_bridge_bytes: fs.statSync(new URL("./bridge.mjs", import.meta.url)).size, ok_val: okVal, wire_magic: "GSXM" }));
`
	jsPath := filepath.Join(tmpDir, "run_e2e.mjs")
	if err := os.WriteFile(jsPath, []byte(runnerMJS), 0o644); err != nil {
		t.Fatalf("write runner: %v", err)
	}
	cmd := exec.Command(node, jsPath, wasmPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node e2e execution failed (%v):\n%s", err, string(out))
	}
	t.Logf("verified e2e .kd -> MIR -> wasm32+simd128 in Node: %s", bytes.TrimSpace(out))

	// Also verify bench/scene3d/scene3d.kd compiles cleanly to valid wasm32 when present.
	scenePath := filepath.Join("..", "..", "bench", "scene3d", "scene3d.kd")
	if sceneSrc, err := os.ReadFile(scenePath); err == nil {
		sceneMod, sDiags, err := frontend.CompileForTarget("scene3d.kd", sceneSrc, ir.TargetWasm32)
		if err != nil {
			t.Fatalf("CompileForTarget(scene3d.kd) failed: %v\ndiags=%+v", err, sDiags)
		}
		sceneArt, err := wasm32.EmitArtifact(sceneMod)
		if err != nil {
			t.Fatalf("EmitArtifact(scene3d.kd) failed: %v", err)
		}
		sceneWasm := filepath.Join(tmpDir, "scene3d.wasm")
		if err := os.WriteFile(sceneWasm, sceneArt.Bytes, 0o644); err != nil {
			t.Fatalf("write scene3d.wasm: %v", err)
		}
		valCmd := exec.Command(node, "-e", `
const fs = require("node:fs");
const assert = require("node:assert/strict");
const b = fs.readFileSync(process.argv[1]);
assert.equal(WebAssembly.validate(b), true);
const inst = new WebAssembly.Instance(new WebAssembly.Module(b), {});
const d = inst.exports.ComposeNormalDet(1, 0, 0, 0, 1, 0, 0, 0, 1);
assert.equal(d, 1);
`, sceneWasm)
		if vOut, err := valCmd.CombinedOutput(); err != nil {
			t.Fatalf("scene3d.wasm Node validation failed (%v):\n%s", err, string(vOut))
		}
		t.Logf("verified bench/scene3d/scene3d.kd -> freestanding wasm32 (%d bytes)", len(sceneArt.Bytes))
	}
}
