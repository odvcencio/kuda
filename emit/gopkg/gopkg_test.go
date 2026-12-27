package gopkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// buildTestInteropModule constructs a rich Typed MIR module exercising:
//   - @wire(size=24, align=4) GsxmHeader
//   - @wire(size=152, align=8) CellbinHeader
//   - @wire(size=7, align=1) packed unaligned P9Header (codec generation)
//   - C-like enum PatchKind
//   - Private helper function inlined by `ftlc -O3` (`clamp_bias_f32`)
//   - 6 exported functions:
//     1. NoopWirePing (u64 -> u64)
//     2. DecodeGSXMHeader ([]u8, &mut GsxmHeader -> i32)
//     3. VerifyCellMagic ([]u8 -> i32)
//     4. DotProductF32 ([]f32, []f32 -> f32 via SimdOp 4x256-bit YMM AVX2)
//     5. BatchAABBFrustumCullF32 ([]mut f32, 4x []f32, vec4f via ForRange + ABI0 frame LEAQ)
//     6. ScaleClampF32 ([]mut f32, []f32 -> void exercising .rodata RIP-relative float constants + helper inlining!)
func i32Lit(v int32) *ir.ConstInt {
	return &ir.ConstInt{Ty: ir.TyI32, Val: uint64(uint32(v))}
}

func buildTestInteropModule(t *testing.T) *ir.Module {
	t.Helper()
	m := ir.NewModule("gosx::interop")

	m.Enums = append(m.Enums, &ir.EnumDef{
		Name: "PatchKind",
		Pub:  true,
		Repr: ir.TypeU8,
		Variants: []ir.EnumVariant{
			{Name: "SetText", Discriminant: 0},
			{Name: "SetAttr", Discriminant: 1},
			{Name: "RemoveAttr", Discriminant: 2},
		},
	})

	gsxm := &ir.StructDef{
		Name:      "GsxmHeader",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  24,
		WireAlign: 4,
		Fields: []ir.FieldLayout{
			{Name: "magic", Pub: true, Type: ir.TyU32LE},
			{Name: "version", Pub: true, Type: ir.TyU16LE},
			{Name: "opcode", Pub: true, Type: ir.TyU16LE},
			{Name: "request_id", Pub: true, Type: ir.TyU32LE},
			{Name: "payload_size", Pub: true, Type: ir.TyU32LE},
			{Name: "status", Pub: true, Type: ir.TyI32LE},
			{Name: "flags", Pub: true, Type: ir.TyU32LE},
		},
	}
	cellbin := &ir.StructDef{
		Name:      "CellbinHeader",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  152,
		WireAlign: 8,
		Fields: []ir.FieldLayout{
			{Name: "magic", Pub: true, Type: ir.ArrayOf(ir.TyU8, 8)},
			{Name: "version", Pub: true, Type: ir.TyU32LE},
			{Name: "flags", Pub: true, Type: ir.TyU32LE},
			{Name: "alignment", Pub: true, Type: ir.TyU64LE},
			{Name: "manifest_offset", Pub: true, Type: ir.TyU64LE},
			{Name: "manifest_length", Pub: true, Type: ir.TyU64LE},
			{Name: "entry_toc_off", Pub: true, Type: ir.TyU64LE},
			{Name: "entry_toc_size", Pub: true, Type: ir.TyU64LE},
			{Name: "entry_count", Pub: true, Type: ir.TyU64LE},
			{Name: "payload_offset", Pub: true, Type: ir.TyU64LE},
			{Name: "payload_length", Pub: true, Type: ir.TyU64LE},
			{Name: "unpacked_bytes", Pub: true, Type: ir.TyU64LE},
			{Name: "merkle_root", Pub: true, Type: ir.ArrayOf(ir.TyU8, 32)},
			{Name: "base_abi_hash", Pub: true, Type: ir.ArrayOf(ir.TyU8, 32)},
		},
	}
	p9hdr := &ir.StructDef{
		Name:      "P9Header",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  7,
		WireAlign: 1,
		Fields: []ir.FieldLayout{
			{Name: "size", Pub: true, Type: ir.TyU32LE},
			{Name: "msg_type", Pub: true, Type: ir.TyU8},
			{Name: "tag", Pub: true, Type: ir.TyU16LE},
		},
	}
	m.Structs = append(m.Structs, gsxm, cellbin, p9hdr)

	// Private helper: `fn affine_step(x: f32) -> f32 { return x * 0.5 + 1.25 }`
	// Uses non-zero IEEE-754 float constants so ftlc emits `.rodata` RIP-relative loads!
	helperFn := &ir.Func{
		Name:   "affine_step",
		Pub:    false,
		Params: []ir.Local{{ID: 0, Name: "x", Type: ir.TyF32, IsParam: true}},
		Ret:    ir.TyF32,
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.Binary{
					Op: "+",
					Left: &ir.Binary{
						Op:    "*",
						Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyF32},
						Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 0.5},
						Ty:    ir.TyF32,
					},
					Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 1.25},
					Ty:    ir.TyF32,
				},
			},
		},
	}

	// 1. NoopWirePing
	noopFn := &ir.Func{
		Name:        "noop_wire_ping",
		ExportName:  "NoopWirePing",
		Pub:         true,
		Params:      []ir.Local{{ID: 0, Name: "token", Type: ir.TyU64, IsParam: true}},
		Ret:         ir.TyU64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.Binary{
					Op: "+",
					Left: &ir.Binary{
						Op:    "^",
						Left:  &ir.LocalGet{LocalID: 0, Ty: ir.TyU64},
						Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0x4d58534743454c4c},
						Ty:    ir.TyU64,
					},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0x9e3779b97f4a7c15},
					Ty:    ir.TyU64,
				},
			},
		},
	}

	// 2. DecodeGSXMHeader
	gsxmPtrTy := ir.RefOf(ir.StructType("GsxmHeader"), true)
	decodeFn := &ir.Func{
		Name:       "decode_gsxm_header",
		ExportName: "DecodeGSXMHeader",
		Pub:        true,
		Params: []ir.Local{
			{ID: 0, Name: "buf", Type: ir.TySliceU8, IsParam: true},
			{ID: 1, Name: "out", Type: gsxmPtrTy, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "magic", Type: ir.TyU32},
			{ID: 3, Name: "version", Type: ir.TyU16},
			{ID: 4, Name: "opcode", Type: ir.TyU16},
			{ID: 5, Name: "pay_len", Type: ir.TyU32},
		},
		Ret:         ir.TyI32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 24}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-1)}},
			},
			&ir.LocalSet{LocalID: 2, Val: &ir.MemLoad{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 0, Ty: ir.TyU32}},
			&ir.LocalSet{LocalID: 3, Val: &ir.MemLoad{Kind: ir.TypeU16LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 4, Ty: ir.TyU16}},
			&ir.LocalSet{LocalID: 4, Val: &ir.MemLoad{Kind: ir.TypeU16LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 6, Ty: ir.TyU16}},
			&ir.LocalSet{LocalID: 5, Val: &ir.MemLoad{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 12, Ty: ir.TyU32}},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "||",
					Left:  &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 0x4d585347}, Ty: ir.TyBool},
					Right: &ir.Binary{Op: "!=", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU16}, Right: &ir.ConstInt{Ty: ir.TyU16, Val: 1}, Ty: ir.TyBool},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-2)}},
			},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "||",
					Left:  &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU16}, Right: &ir.ConstInt{Ty: ir.TyU16, Val: 0}, Ty: ir.TyBool},
					Right: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU16}, Right: &ir.ConstInt{Ty: ir.TyU16, Val: 3}, Ty: ir.TyBool},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-3)}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 5, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 64 << 20}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-4)}},
			},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "magic", Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "version", Val: &ir.LocalGet{LocalID: 3, Ty: ir.TyU16}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "opcode", Val: &ir.LocalGet{LocalID: 4, Ty: ir.TyU16}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "request_id", Val: &ir.MemLoad{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 8, Ty: ir.TyU32}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "payload_size", Val: &ir.LocalGet{LocalID: 5, Ty: ir.TyU32}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "status", Val: &ir.MemLoad{Kind: ir.TypeI32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 16, Ty: ir.TyI32}},
			&ir.FieldSet{Base: &ir.LocalGet{LocalID: 1, Ty: gsxmPtrTy}, Field: "flags", Val: &ir.MemLoad{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 20, Ty: ir.TyU32}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	// 3. VerifyCellMagic
	verifyCellFn := &ir.Func{
		Name:       "verify_cell_magic",
		ExportName: "VerifyCellMagic",
		Pub:        true,
		Params:     []ir.Local{{ID: 0, Name: "buf", Type: ir.TySliceU8, IsParam: true}},
		Locals:     []ir.Local{{ID: 1, Name: "align", Type: ir.TyU64}},
		Ret:        ir.TyI32,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}}, Right: &ir.ConstInt{Ty: ir.TyUsize, Val: 152}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-1)}},
			},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "!=",
					Left:  &ir.MemLoad{Kind: ir.TypeU64LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 0, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0x014e49424c4c4543},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-2)}},
			},
			&ir.If{
				Cond: &ir.Binary{
					Op:    "!=",
					Left:  &ir.MemLoad{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 8, Ty: ir.TyU32},
					Right: &ir.ConstInt{Ty: ir.TyU32, Val: 1},
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-3)}},
			},
			&ir.LocalSet{LocalID: 1, Val: &ir.MemLoad{Kind: ir.TypeU64LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 16, Ty: ir.TyU64}},
			&ir.If{
				Cond: &ir.Binary{
					Op:   "||",
					Left: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 4096}, Ty: ir.TyBool},
					Right: &ir.Binary{
						Op: "!=",
						Left: &ir.Binary{
							Op:    "&",
							Left:  &ir.LocalGet{LocalID: 1, Ty: ir.TyU64},
							Right: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 1}, Ty: ir.TyU64},
							Ty:    ir.TyU64,
						},
						Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
						Ty:    ir.TyBool,
					},
					Ty: ir.TyBool,
				},
				Then: []ir.Stmt{&ir.Return{Val: i32Lit(-4)}},
			},
			&ir.Return{
				Val: &ir.Cast{
					Src: &ir.Binary{
						Op:    "&",
						Left:  &ir.MemLoad{Kind: ir.TypeU64LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceU8}, Offset: 56, Ty: ir.TyU64},
						Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0x7fffffff},
						Ty:    ir.TyU64,
					},
					DstTy: ir.TyI32,
				},
			},
		},
	}

	// 4. DotProductF32
	dotFn := &ir.Func{
		Name:       "dot_product_f32",
		ExportName: "DotProductF32",
		Pub:        true,
		Params: []ir.Local{
			{ID: 0, Name: "a", Type: ir.TySliceF32, IsParam: true},
			{ID: 1, Name: "b", Type: ir.TySliceF32, IsParam: true},
		},
		Ret:         ir.TyF32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.Return{
				Val: &ir.SimdOp{
					Op: "dot32_tree_f32",
					Args: []ir.Expr{
						&ir.LocalGet{LocalID: 0, Ty: ir.TySliceF32},
						&ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32},
					},
					Ty: ir.TyF32,
				},
			},
		},
	}

	// 5. BatchAABBFrustumCullF32 (ForRange loop auto-vectorized by ftlc -O3 into 256-bit YMM AVX2!)
	frustumFn := &ir.Func{
		Name:       "batch_aabb_frustum_cull_f32",
		ExportName: "BatchAABBFrustumCullF32",
		Pub:        true,
		Params: []ir.Local{
			{ID: 0, Name: "out_dist", Type: ir.TySliceMutF32, IsParam: true},
			{ID: 1, Name: "cx", Type: ir.TySliceF32, IsParam: true},
			{ID: 2, Name: "cy", Type: ir.TySliceF32, IsParam: true},
			{ID: 3, Name: "cz", Type: ir.TySliceF32, IsParam: true},
			{ID: 4, Name: "rad", Type: ir.TySliceF32, IsParam: true},
			{ID: 5, Name: "plane", Type: ir.TyVec4f, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 6, Name: "n", Type: ir.TyUsize},
			{ID: 7, Name: "i", Type: ir.TyUsize},
		},
		Ret: ir.TyVoid,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
			{Field: "vectorized", Op: "==", Value: "true"},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 6, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32}}},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32}}, Right: &ir.LocalGet{LocalID: 6, Ty: ir.TyUsize}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.LocalSet{LocalID: 6, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32}}}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 2, Ty: ir.TySliceF32}}, Right: &ir.LocalGet{LocalID: 6, Ty: ir.TyUsize}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.LocalSet{LocalID: 6, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 2, Ty: ir.TySliceF32}}}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 3, Ty: ir.TySliceF32}}, Right: &ir.LocalGet{LocalID: 6, Ty: ir.TyUsize}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.LocalSet{LocalID: 6, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 3, Ty: ir.TySliceF32}}}},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 4, Ty: ir.TySliceF32}}, Right: &ir.LocalGet{LocalID: 6, Ty: ir.TyUsize}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.LocalSet{LocalID: 6, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 4, Ty: ir.TySliceF32}}}},
			},
			&ir.ForRange{
				ItemID: 7,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:    &ir.LocalGet{LocalID: 6, Ty: ir.TyUsize},
				Body: []ir.Stmt{
					&ir.IndexSet{
						Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32},
						Index: &ir.LocalGet{LocalID: 7, Ty: ir.TyUsize},
						Val: &ir.Binary{
							Op: "+",
							Left: &ir.Binary{
								Op: "+",
								Left: &ir.Binary{
									Op:    "+",
									Left:  &ir.Binary{Op: "*", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32}, Index: &ir.LocalGet{LocalID: 7, Ty: ir.TyUsize}, Ty: ir.TyF32}, Right: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 5, Ty: ir.TyVec4f}, Field: "x", Ty: ir.TyF32}, Ty: ir.TyF32},
									Right: &ir.Binary{Op: "*", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 2, Ty: ir.TySliceF32}, Index: &ir.LocalGet{LocalID: 7, Ty: ir.TyUsize}, Ty: ir.TyF32}, Right: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 5, Ty: ir.TyVec4f}, Field: "y", Ty: ir.TyF32}, Ty: ir.TyF32},
									Ty:    ir.TyF32,
								},
								Right: &ir.Binary{
									Op:    "+",
									Left:  &ir.Binary{Op: "*", Left: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 3, Ty: ir.TySliceF32}, Index: &ir.LocalGet{LocalID: 7, Ty: ir.TyUsize}, Ty: ir.TyF32}, Right: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 5, Ty: ir.TyVec4f}, Field: "z", Ty: ir.TyF32}, Ty: ir.TyF32},
									Right: &ir.FieldGet{Base: &ir.LocalGet{LocalID: 5, Ty: ir.TyVec4f}, Field: "w", Ty: ir.TyF32},
									Ty:    ir.TyF32,
								},
								Ty: ir.TyF32,
							},
							Right: &ir.IndexGet{Base: &ir.LocalGet{LocalID: 4, Ty: ir.TySliceF32}, Index: &ir.LocalGet{LocalID: 7, Ty: ir.TyUsize}, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
					},
				},
			},
		},
	}

	// 6. AffineScaleF32: calls private helper `affine_step(inp[i])`, testing both intra-module
	// inlining AND `.rodata` `[rip+disp32]` relocation patching of `0.5f` and `1.25f`!
	affineFn := &ir.Func{
		Name:       "affine_scale_f32",
		ExportName: "AffineScaleF32",
		Pub:        true,
		Params: []ir.Local{
			{ID: 0, Name: "out", Type: ir.TySliceMutF32, IsParam: true},
			{ID: 1, Name: "inp", Type: ir.TySliceF32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "n", Type: ir.TyUsize},
			{ID: 3, Name: "i", Type: ir.TyUsize},
		},
		Ret: ir.TyVoid,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
			{Field: "vectorized", Op: "==", Value: "true"},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32}}},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32}}, Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.LocalSet{LocalID: 2, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32}}}},
			},
			&ir.ForRange{
				ItemID: 3,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:    &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize},
				Body: []ir.Stmt{
					&ir.IndexSet{
						Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32},
						Index: &ir.LocalGet{LocalID: 3, Ty: ir.TyUsize},
						Val: &ir.Call{
							FuncName: "affine_step",
							Args:     []ir.Expr{&ir.IndexGet{Base: &ir.LocalGet{LocalID: 1, Ty: ir.TySliceF32}, Index: &ir.LocalGet{LocalID: 3, Ty: ir.TyUsize}, Ty: ir.TyF32}},
							Ty:       ir.TyF32,
						},
					},
				},
			},
		},
	}

	m.Funcs = append(m.Funcs, helperFn, noopFn, decodeFn, verifyCellFn, dotFn, frustumFn, affineFn)
	return m
}

func TestEmitDualModePackage_ToolchainMatrixAndParity(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc not present on host: %v", err)
	}

	mod := buildTestInteropModule(t)
	outDir := filepath.Join(t.TempDir(), "interoppkg")

	res, err := Emit(mod, outDir, Options{
		PackageName:    "interoppkg",
		ModulePath:     "example.com/interoppkg",
		EmitParityTest: true,
	})
	if err != nil {
		t.Fatalf("Emit failed: %v", err)
	}

	if len(res.AsmKernels) != 6 {
		t.Fatalf("expected 6 ftlc -O3 asm kernels, got %d (purego_only=%v)", len(res.AsmKernels), res.PureGoOnlyFuncs)
	}

	sawRodataReloc := false
	sawAVX2 := 0
	for _, k := range res.AsmKernels {
		if k.RodataBytes > 0 {
			sawRodataReloc = true
		}
		if k.UsesYMM {
			sawAVX2++
			if !k.HasVZeroUp {
				t.Fatalf("kernel %s uses YMM without VZEROUPPER", k.GoName)
			}
		}
	}
	if !sawRodataReloc {
		t.Fatalf("expected AffineScaleF32 to exercise in-symbol .rodata RIP relocation patching")
	}
	if sawAVX2 < 3 {
		t.Fatalf("expected >= 3 AVX2 YMM kernels (DotProductF32, BatchAABBFrustumCullF32, AffineScaleF32), got %d", sawAVX2)
	}

	// Verify receipt merged ftlc --facts cleanly:
	if res.Receipt == nil || len(res.Receipt.WireLayouts) != 3 {
		t.Fatalf("unexpected receipt wire layouts: %+v", res.Receipt)
	}

	runGo := func(envExtra []string, args ...string) string {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = outDir
		cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off")
		cmd.Env = append(cmd.Env, envExtra...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v (env=%v) failed: %v\n%s", args, envExtra, err, string(out))
		}
		return string(out)
	}

	// 1. CGO_ENABLED=0 go vet
	runGo([]string{"CGO_ENABLED=0"}, "vet", "./...")

	// 2. CGO_ENABLED=0 go test (Path 1: ftlc -O3 Plan 9 .s + 1,000-trial bit-exact differential test!)
	runGo([]string{"CGO_ENABLED=0"}, "test", "-count=1", "./...")

	// 3. CGO_ENABLED=0 go test -tags purego (Path 2 forced on amd64)
	runGo([]string{"CGO_ENABLED=0"}, "test", "-tags", "purego", "-count=1", "./...")

	// 4. go test -race (Path 2 auto-selected + ThreadSanitizer kernel-read attribution test!)
	runGo([]string{"CGO_ENABLED=1"}, "test", "-race", "-count=1", "./...")

	// 5. Universal zero-C-compiler cross-compilation matrix:
	targets := [][2]string{
		{"wasip1", "wasm"},
		{"js", "wasm"},
		{"darwin", "arm64"},
		{"windows", "amd64"},
		{"linux", "386"},
		{"linux", "riscv64"},
		{"plan9", "amd64"},
	}
	for _, tgt := range targets {
		runGo([]string{"CGO_ENABLED=0", "GOOS=" + tgt[0], "GOARCH=" + tgt[1]}, "build", "./...")
	}
}

func TestABISafetyGatesFailClosedOnViolations(t *testing.T) {
	// 1. R14 (`g` pointer) clobber must fail Gate 4:
	_, err := verifyDisasmAndPatchRodata(
		"BadR14", "kd_bad_r14", 0x400000,
		[]byte{0x4d, 0x31, 0xf6, 0xc3},
		"  400000:\t4d 31 f6\txor r14,r14\n  400003:\tc3\tret\n",
		0, nil,
	)
	if err == nil || !strings.Contains(err.Error(), "r14") {
		t.Fatalf("expected R14 gate rejection, got %v", err)
	}

	// 2. RBP (`BP` frame unwinder) clobber must fail Gate 4:
	_, err = verifyDisasmAndPatchRodata(
		"BadRBP", "kd_bad_rbp", 0x400000,
		[]byte{0x55, 0x5d, 0xc3},
		"  400000:\t55\tpush rbp\n  400001:\t5d\tpop rbp\n  400002:\tc3\tret\n",
		0, nil,
	)
	if err == nil || !strings.Contains(err.Error(), "rbp") {
		t.Fatalf("expected RBP gate rejection, got %v", err)
	}

	// 3. External CALL must fail Gate 2:
	_, err = verifyDisasmAndPatchRodata(
		"BadCall", "kd_bad_call", 0x400000,
		[]byte{0xe8, 0x10, 0x00, 0x00, 0x00, 0xc3},
		"  400000:\te8 10 00 00 00\tcall 400015\n  400005:\tc3\tret\n",
		0, nil,
	)
	if err == nil || !strings.Contains(err.Error(), "call") {
		t.Fatalf("expected CALL gate rejection, got %v", err)
	}

	// 4. YMM AVX2 usage without VZEROUPPER must fail Gate 5:
	_, err = verifyDisasmAndPatchRodata(
		"BadNoVZeroUpper", "kd_bad_ymm", 0x400000,
		[]byte{0xc5, 0xfd, 0xef, 0xc0, 0xc3},
		"  400000:\tc5 fd ef c0\tvpxor ymm0,ymm0,ymm0\n  400004:\tc3\tret\n",
		0, nil,
	)
	if err == nil || !strings.Contains(err.Error(), "VZEROUPPER") {
		t.Fatalf("expected VZEROUPPER gate rejection, got %v", err)
	}
}

// TestFrontendCompileKudaSourceToGoPkg verifies full `.kd` -> frontend.CompileForTarget -> gopkg.Emit
// -> CGO_ENABLED=0 `go test` & `go test -race` integration.
func TestFrontendCompileKudaSourceToGoPkg(t *testing.T) {
	if _, err := FindFTLC(""); err != nil {
		t.Skipf("ftlc not present on host: %v", err)
	}

	src := `
pkg gopkg_kernel

@wire(size = 24, align = 4)
struct GsxmHeader {
    magic: u32le = 0x4d585347,
    version: u16le = 1,
    opcode: u16le,
    request_id: u32le,
    payload_size: u32le,
    status: i32le,
    flags: u32le,
}

@assert_fact(allocates == none)
@export("check_gsxm_magic")
func check_gsxm_magic(buf: []u8) -> i32 {
    if buf.len < 24 {
        return -1;
    }
    let magic = @at(GsxmHeader, buf).magic;
    let ver = @at(GsxmHeader, buf).version;
    if magic != 0x4d585347 || ver != 1 {
        return -2;
    }
    return 0;
}

@assert_fact(allocates == none)
@assert_fact(vectorized == true)
@export("saxpy_f32")
func saxpy_f32(out: []mut f32, x: []f32, y: []f32, alpha: f32) {
    var n = out.len;
    if x.len < n { n = x.len; }
    if y.len < n { n = y.len; }
    for i in 0..n {
        out[i] = x[i] * alpha + y[i];
    }
}
`
	mod, diags, err := frontend.CompileForTarget("gopkg_kernel.kd", []byte(src), ir.TargetGoPkg)
	if err != nil {
		t.Fatalf("frontend.CompileForTarget failed: %v\ndiags=%+v", err, diags)
	}

	outDir := filepath.Join(t.TempDir(), "fromlc")
	res, err := Emit(mod, outDir, Options{
		ModulePath:     "example.com/fromlc",
		EmitParityTest: true,
	})
	if err != nil {
		t.Fatalf("gopkg.Emit from frontend MIR failed: %v", err)
	}
	if len(res.AsmKernels) != 2 {
		t.Fatalf("expected 2 ftlc -O3 asm kernels from .kd source, got %d (purego=%v)", len(res.AsmKernels), res.PureGoOnlyFuncs)
	}

	for _, args := range [][]string{
		{"vet", "./..."},
		{"test", "-count=1", "./..."},
	} {
		cmd := exec.Command("go", args...)
		cmd.Dir = outDir
		cmd.Env = append(append([]string{}, os.Environ()...), "GOWORK=off", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %v failed: %v\n%s", args, err, string(out))
		}
	}
}
