package c23

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

func buildRichDemoModule() *ir.Module {
	mod := ir.NewModule("cells::demo")
	mod.SourceFile = "demo.kd"

	// @wire(size=24, align=4) GsxmHeader
	gsxm := &ir.StructDef{
		Name:      "GsxmHeader",
		Pub:       true,
		Pos:       ir.Pos{File: "demo.kd", Line: 5, Col: 1},
		Repr:      ir.ReprWire,
		WireSize:  24,
		WireAlign: 4,
		Fields: []ir.FieldLayout{
			{Name: "magic", Type: ir.TyU32LE, HasDefault: true, DefaultU64: 0x4d585347},
			{Name: "version", Type: ir.TyU16LE, HasDefault: true, DefaultU64: 1},
			{Name: "opcode", Type: ir.TyU16LE},
			{Name: "request_id", Type: ir.TyU32LE},
			{Name: "payload_size", Type: ir.TyU32LE},
			{Name: "status", Type: ir.TyI32LE},
			{Name: "flags", Type: ir.TyU32LE},
		},
	}

	// @wire(size=152, align=8) CellbinHeader
	cellbin := &ir.StructDef{
		Name:      "CellbinHeader",
		Pub:       true,
		Pos:       ir.Pos{File: "demo.kd", Line: 16, Col: 1},
		Repr:      ir.ReprWire,
		WireSize:  152,
		WireAlign: 8,
		Fields: []ir.FieldLayout{
			{Name: "magic", Type: ir.ArrayOf(ir.TyU8, 8), HasDefault: true, DefaultBytes: []byte("CELLBIN\x01")},
			{Name: "version", Type: ir.TyU32LE, HasDefault: true, DefaultU64: 1},
			{Name: "flags", Type: ir.TyU32LE},
			{Name: "alignment", Type: ir.TyU64LE, HasDefault: true, DefaultU64: 4096},
			{Name: "manifest_offset", Type: ir.TyU64LE},
			{Name: "manifest_length", Type: ir.TyU64LE},
			{Name: "entry_toc_off", Type: ir.TyU64LE},
			{Name: "entry_toc_size", Type: ir.TyU64LE},
			{Name: "entry_count", Type: ir.TyU64LE},
			{Name: "payload_offset", Type: ir.TyU64LE},
			{Name: "payload_length", Type: ir.TyU64LE},
			{Name: "unpacked_bytes", Type: ir.TyU64LE},
			{Name: "merkle_root", Type: ir.ArrayOf(ir.TyU8, 32)},
			{Name: "base_abi_hash", Type: ir.ArrayOf(ir.TyU8, 32)},
		},
	}

	// Big-endian wire struct to prove bswap handling.
	netHdr := &ir.StructDef{
		Name:      "NetPacket",
		Pub:       true,
		Pos:       ir.Pos{File: "demo.kd", Line: 35, Col: 1},
		Repr:      ir.ReprWire,
		WireSize:  8,
		WireAlign: 4,
		Fields: []ir.FieldLayout{
			{Name: "port", Type: ir.TyU16BE},
			{Name: "len", Type: ir.TyU16BE},
			{Name: "seq", Type: ir.TyU32BE},
		},
	}

	// Unboxed tagged union enum.
	patchOp := &ir.EnumDef{
		Name: "PatchOp",
		Pub:  true,
		Pos:  ir.Pos{File: "demo.kd", Line: 42, Col: 1},
		Repr: ir.TypeU8,
		Variants: []ir.EnumVariant{
			{
				Name:         "SetText",
				Discriminant: 0,
				PayloadFields: []ir.FieldLayout{
					{Name: "node", Type: ir.TyU32},
					{Name: "len", Type: ir.TyU32},
				},
			},
			{
				Name:         "Remove",
				Discriminant: 1,
				PayloadTypes: []ir.Type{ir.TyU32},
			},
		},
	}

	// Plan 9 capability tree schema.
	capTree := &ir.CapDecl{
		Name:      "NetAllowlistTree",
		Pub:       true,
		MountPath: "/cap/net",
		Pos:       ir.Pos{File: "demo.kd", Line: 54, Col: 1},
		Entries: []ir.CapEntry{
			{Kind: "file", Name: "allowlist", Mode: ir.CapRO, Type: ir.TyStr},
			{Kind: "file", Name: "stats", Mode: ir.CapRO, Type: ir.ArrayOf(ir.TyU8, 16)},
		},
	}

	mod.Structs = []*ir.StructDef{gsxm, cellbin, netHdr}
	mod.Enums = []*ir.EnumDef{patchOp}
	mod.Caps = []*ir.CapDecl{capTree}

	// Function 1: Vectorizable f32 scaling loop (tests AVX2 float lanes in ftlc --facts).
	scaleFn := &ir.Func{
		Name:    "scale_f32",
		Pub:     true,
		Targets: ir.TargetC23,
		Pos:     ir.Pos{File: "demo.kd", Line: 62, Col: 1},
		Params: []ir.Local{
			{ID: 0, Name: "dst", Type: ir.TySliceMutF32, IsParam: true},
			{ID: 1, Name: "k", Type: ir.TyF32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "i", Type: ir.TyUsize, Mutable: true},
		},
		Ret: ir.TyVoid,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
			{Field: "vectorized", Op: "==", Value: "true"},
		},
		Body: []ir.Stmt{
			&ir.ForRange{
				Pos:    ir.Pos{File: "demo.kd", Line: 63, Col: 5},
				ItemID: 2,
				Start:  &ir.ConstInt{Ty: ir.TyUsize, Val: 0},
				End:    &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32}},
				Body: []ir.Stmt{
					&ir.IndexSet{
						Pos:   ir.Pos{File: "demo.kd", Line: 64, Col: 9},
						Base:  &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32},
						Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize},
						Val: &ir.Binary{
							Op:    "*",
							Left:  &ir.IndexGet{Base: &ir.LocalGet{LocalID: 0, Ty: ir.TySliceMutF32}, Index: &ir.LocalGet{LocalID: 2, Ty: ir.TyUsize}, Ty: ir.TyF32},
							Right: &ir.LocalGet{LocalID: 1, Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
					},
				},
			},
		},
	}

	// Function 2: Match on unboxed tagged union enum PatchOp.
	evalPatch := &ir.Func{
		Name:    "patch_weight",
		Pub:     true,
		Targets: ir.TargetC23,
		Pos:     ir.Pos{File: "demo.kd", Line: 70, Col: 1},
		Params: []ir.Local{
			{ID: 0, Name: "op", Type: ir.EnumType("PatchOp", ir.TypeU8), IsParam: true},
		},
		Ret: ir.TyU32,
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
		},
		Body: []ir.Stmt{
			&ir.Switch{
				Pos:       ir.Pos{File: "demo.kd", Line: 71, Col: 5},
				Scrutinee: &ir.TagOf{Val: &ir.LocalGet{LocalID: 0, Ty: ir.EnumType("PatchOp", ir.TypeU8)}, Ty: ir.TyU8},
				Cases: []ir.SwitchCase{
					{
						TagValues: []int64{0},
						Body:      []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 10}}},
					},
					{
						TagValues: []int64{1},
						Body:      []ir.Stmt{&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 20}}},
					},
				},
				Default: []ir.Stmt{
					&ir.Return{Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
				},
			},
		},
	}

	// Function 3: main combining @wire structs, big-endian swap, simd128, arena, rfork/uses, and println.
	mainFn := &ir.Func{
		Name:       "main",
		ExportName: "main",
		Pub:        true,
		Targets:    ir.TargetC23,
		Pos:        ir.Pos{File: "demo.kd", Line: 80, Col: 1},
		Ret:        ir.TyI32,
		Uses: []ir.UsesRow{
			{Path: "/fs/workspace", Mode: ir.CapRO},
			{Path: "/cap/net", Mode: ir.CapRO},
		},
		AssertFacts: []ir.AssertFact{
			{Field: "allocates", Op: "==", Value: "none"},
		},
		Locals: []ir.Local{
			{ID: 0, Name: "hdr", Type: ir.StructType("GsxmHeader")},
			{ID: 1, Name: "cell", Type: ir.StructType("CellbinHeader")},
			{ID: 2, Name: "pkt", Type: ir.StructType("NetPacket")},
			{ID: 3, Name: "op", Type: ir.EnumType("PatchOp", ir.TypeU8)},
			{ID: 4, Name: "v", Type: ir.TyVec4f},
			{ID: 5, Name: "dot", Type: ir.TyF32},
			{ID: 6, Name: "scratch", Type: ir.TyArena},
			{ID: 7, Name: "ptr", Type: ir.PtrOf(ir.TyU8, true)},
			{ID: 8, Name: "arr", Type: ir.ArrayOf(ir.TyF32, 16)},
			{ID: 9, Name: "sl", Type: ir.TySliceMutF32},
			{ID: 10, Name: "w", Type: ir.TyU32},
		},
		Body: []ir.Stmt{
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 81, Col: 5},
				LocalID: 0,
				Val: &ir.StructLit{
					StructName: "GsxmHeader",
					Ty:         ir.StructType("GsxmHeader"),
					Fields: []ir.StructLitField{
						{Name: "opcode", Val: &ir.ConstInt{Ty: ir.TyU16LE, Val: 3}},
						{Name: "request_id", Val: &ir.ConstInt{Ty: ir.TyU32LE, Val: 7}},
					},
				},
			},
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 82, Col: 5},
				LocalID: 1,
				Val: &ir.StructLit{
					StructName: "CellbinHeader",
					Ty:         ir.StructType("CellbinHeader"),
					Fields: []ir.StructLitField{
						{Name: "entry_count", Val: &ir.ConstInt{Ty: ir.TyU64LE, Val: 42}},
					},
				},
			},
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 83, Col: 5},
				LocalID: 2,
				Val: &ir.StructLit{
					StructName: "NetPacket",
					Ty:         ir.StructType("NetPacket"),
					Fields: []ir.StructLitField{
						{Name: "port", Val: &ir.ConstInt{Ty: ir.TyU16BE, Val: 443}},
						{Name: "len", Val: &ir.ConstInt{Ty: ir.TyU16BE, Val: 128}},
						{Name: "seq", Val: &ir.ConstInt{Ty: ir.TyU32BE, Val: 0x12345678}},
					},
				},
			},
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 84, Col: 5},
				LocalID: 3,
				Val: &ir.MakeEnum{
					EnumName: "PatchOp",
					Variant:  "SetText",
					Tag:      0,
					Payload: []ir.Expr{
						&ir.ConstInt{Ty: ir.TyU32, Val: 9},
						&ir.ConstInt{Ty: ir.TyU32, Val: 5},
					},
					Ty: ir.EnumType("PatchOp", ir.TypeU8),
				},
			},
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 85, Col: 5},
				LocalID: 10,
				Val:     &ir.Call{FuncName: "patch_weight", Args: []ir.Expr{&ir.LocalGet{LocalID: 3, Ty: ir.EnumType("PatchOp", ir.TypeU8)}}, Ty: ir.TyU32},
			},
			// SIMD128 fma + dot
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 86, Col: 5},
				LocalID: 4,
				Val: &ir.SimdOp{
					Op: "fma",
					Args: []ir.Expr{
						&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 2.0}}, Ty: ir.TyVec4f},
						&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 3.0}}, Ty: ir.TyVec4f},
						&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1.0}}, Ty: ir.TyVec4f},
					},
					Ty: ir.TyVec4f,
				},
			},
			&ir.LocalSet{
				Pos:     ir.Pos{File: "demo.kd", Line: 87, Col: 5},
				LocalID: 5,
				Val: &ir.SimdOp{
					Op: "dot",
					Args: []ir.Expr{
						&ir.LocalGet{LocalID: 4, Ty: ir.TyVec4f},
						&ir.SimdOp{Op: "splat", Args: []ir.Expr{&ir.ConstFloat{Ty: ir.TyF32, Val: 1.0}}, Ty: ir.TyVec4f},
					},
					Ty: ir.TyF32,
				},
			},
			// Vectorized slice scale
			&ir.IndexSet{
				Base:  &ir.LocalGet{LocalID: 8, Ty: ir.ArrayOf(ir.TyF32, 16)},
				Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 3},
				Val:   &ir.ConstFloat{Ty: ir.TyF32, Val: 5.0},
			},
			&ir.LocalSet{
				LocalID: 9,
				Val: &ir.SliceMake{
					Ptr: &ir.LocalGet{LocalID: 8, Ty: ir.ArrayOf(ir.TyF32, 16)},
					Len: &ir.ConstInt{Ty: ir.TyUsize, Val: 16},
					Ty:  ir.TySliceMutF32,
				},
			},
			&ir.Eval{
				Expr: &ir.Call{
					FuncName: "scale_f32",
					Args: []ir.Expr{
						&ir.LocalGet{LocalID: 9, Ty: ir.TySliceMutF32},
						&ir.ConstFloat{Ty: ir.TyF32, Val: 4.0},
					},
					Ty: ir.TyVoid,
				},
			},
			// Scoped zero-alloc arena block
			&ir.ArenaBlock{
				Pos:      ir.Pos{File: "demo.kd", Line: 90, Col: 5},
				LocalID:  6,
				Name:     "scratch",
				Capacity: &ir.ConstInt{Ty: ir.TyBytes, Val: 4096},
				Body: []ir.Stmt{
					&ir.LocalSet{
						LocalID: 7,
						Val: &ir.Call{
							FuncName: "arena::alloc_zeroed",
							Args: []ir.Expr{
								&ir.LocalGet{LocalID: 6, Ty: ir.TyArena},
								&ir.ConstInt{Ty: ir.TyUsize, Val: 64},
							},
							Ty: ir.PtrOf(ir.TyU8, true),
						},
					},
				},
			},
			// Plan 9 rfork/bind block
			&ir.RforkBlock{
				Pos:   ir.Pos{File: "demo.kd", Line: 95, Col: 5},
				Flags: &ir.ConstInt{Ty: ir.TyU64, Val: 1},
				Body: []ir.Stmt{
					&ir.BindStmt{
						Source: &ir.ConstStr{Val: "/cell/lower"},
						Target: &ir.ConstStr{Val: "/fs/workspace"},
						Flags:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
					},
				},
			},
			// Print verified results
			&ir.Eval{
				Pos: ir.Pos{File: "demo.kd", Line: 99, Col: 5},
				Expr: &ir.Call{
					FuncName: "println",
					Args:     []ir.Expr{&ir.ConstStr{Val: "KUDA_C23_OK"}},
					Ty:       ir.TyVoid,
				},
			},
			// Validate all invariants -> return 0 if every check passes.
			&ir.If{
				Cond: &ir.Binary{
					Op: "&&",
					Left: &ir.Binary{
						Op: "&&",
						Left: &ir.Binary{
							Op:    "==",
							Left:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: 0, Ty: ir.StructType("GsxmHeader")}, Field: "magic", Ty: ir.TyU32LE},
							Right: &ir.ConstInt{Ty: ir.TyU32LE, Val: 0x4d585347},
							Ty:    ir.TyBool,
						},
						Right: &ir.Binary{
							Op:    "==",
							Left:  &ir.FieldGet{Base: &ir.LocalGet{LocalID: 2, Ty: ir.StructType("NetPacket")}, Field: "port", Ty: ir.TyU16BE},
							Right: &ir.ConstInt{Ty: ir.TyU16BE, Val: 443},
							Ty:    ir.TyBool,
						},
						Ty: ir.TyBool,
					},
					Right: &ir.Binary{
						Op: "&&",
						Left: &ir.Binary{
							Op:    "==",
							Left:  &ir.LocalGet{LocalID: 10, Ty: ir.TyU32},
							Right: &ir.ConstInt{Ty: ir.TyU32, Val: 10},
							Ty:    ir.TyBool,
						},
						Right: &ir.Binary{
							Op: "&&",
							Left: &ir.Binary{
								Op:    "==",
								Left:  &ir.LocalGet{LocalID: 5, Ty: ir.TyF32},
								Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 28.0},
								Ty:    ir.TyBool,
							},
							Right: &ir.Binary{
								Op:    "==",
								Left:  &ir.IndexGet{Base: &ir.LocalGet{LocalID: 8, Ty: ir.ArrayOf(ir.TyF32, 16)}, Index: &ir.ConstInt{Ty: ir.TyUsize, Val: 3}, Ty: ir.TyF32},
								Right: &ir.ConstFloat{Ty: ir.TyF32, Val: 20.0},
								Ty:    ir.TyBool,
							},
							Ty: ir.TyBool,
						},
						Ty: ir.TyBool,
					},
					Ty: ir.TyBool,
				},
				Then: []ir.Stmt{
					&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
				},
			},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
		},
	}

	mod.Funcs = []*ir.Func{scaleFn, evalPatch, mainFn}
	return mod
}

func TestEmitDeterministicAndFeatures(t *testing.T) {
	mod := buildRichDemoModule()
	opts := DefaultOptions()

	res1, err := Emit(mod, opts)
	if err != nil {
		t.Fatalf("Emit(1): %v", err)
	}
	res2, err := Emit(mod, opts)
	if err != nil {
		t.Fatalf("Emit(2): %v", err)
	}
	if res1.Source != res2.Source || res1.SourceSHA256 != res2.SourceSHA256 {
		t.Fatalf("non-deterministic C23 emission: %s vs %s", res1.SourceSHA256, res2.SourceSHA256)
	}

	requiredSnippets := []string{
		`#line 5 "demo.kd"`,
		`_Static_assert(sizeof(kd_GsxmHeader) == 24`,
		`_Static_assert(sizeof(kd_CellbinHeader) == 152`,
		`_Static_assert(offsetof(kd_CellbinHeader, base_abi_hash) == 120`,
		`kd_bswap16`,
		`kd_PatchOp`,
		`kd_arena_init`,
		`kd_vec4f_fma`,
		`kd_cap_table[]`,
		`"/cap/net"`,
		`kd_install_synthesized_sandbox`,
	}
	for _, want := range requiredSnippets {
		if !strings.Contains(res1.Source, want) {
			t.Errorf("emitted C23 missing expected construct %q", want)
		}
	}
	if res1.WireAsserts < 20 {
		t.Errorf("expected >= 20 _Static_assert layout proofs, got %d", res1.WireAsserts)
	}
}

func TestBuildRunDiffOptAndFactsReceipt(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := buildRichDemoModule()
	tmpDir := t.TempDir()
	binPath := filepath.Join(tmpDir, "demo_bin")
	recPath := filepath.Join(tmpDir, "demo.kdreceipt.json")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	buildRes, err := Build(ctx, mod, BuildOptions{
		OutputPath:        binPath,
		ReceiptPath:       recPath,
		VerifyAssertFacts: true,
	})
	if err != nil {
		t.Fatalf("Build failed: %v\nC source:\n%s", err, buildRes.CSource)
	}
	if buildRes.BinarySize <= 0 || buildRes.BinarySize > 32768 {
		t.Fatalf("unexpected static ELF size: %d bytes (expected tiny <32KiB ELF)", buildRes.BinarySize)
	}
	if !buildRes.AllZeroAlloc {
		t.Fatalf("expected all user functions to have allocates: null")
	}
	if buildRes.Receipt == nil {
		t.Fatalf("expected merged ir.Receipt, got nil")
	}
	recJSON, err := buildRes.Receipt.MarshalJSONIndent()
	if err != nil {
		t.Fatalf("MarshalJSONIndent: %v", err)
	}
	if !strings.Contains(string(recJSON), `"allocates": null`) {
		t.Fatalf("receipt missing zero-alloc proof:\n%s", string(recJSON))
	}
	if !strings.Contains(string(recJSON), `"/cap/net:ro"`) {
		t.Fatalf("receipt missing /cap/net:ro capability:\n%s", string(recJSON))
	}

	// Verify scale_f32 appears in receipt with vectorized=true and allocates=null.
	foundVec := false
	for _, fr := range buildRes.Receipt.Functions {
		if fr.Name == "scale_f32" {
			if fr.Effects.Allocates != nil {
				t.Fatalf("scale_f32 unexpectedly allocates: %+v", fr.Effects.Allocates)
			}
			if fr.Codegen == nil {
				t.Fatalf("scale_f32 missing ftlc codegen facts; facts=%s", string(buildRes.FactsRaw))
			}
			for _, lp := range fr.Codegen.Loops {
				if lp.Vectorized {
					foundVec = true
				}
			}
		}
	}
	if !foundVec {
		t.Fatalf("expected scale_f32 loop to report vectorized=true in ftlc --facts; receipt:\n%s", string(recJSON))
	}

	// Verify Run executes the compiled ELF cleanly.
	runRes, err := Run(ctx, mod, BuildOptions{VerifyAssertFacts: true})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if runRes.ExitCode != 0 {
		t.Fatalf("Run exit=%d stderr=%q stdout=%q", runRes.ExitCode, runRes.Stderr, runRes.Stdout)
	}
	if strings.TrimSpace(runRes.Stdout) != "KUDA_C23_OK" {
		t.Fatalf("Run stdout=%q, want KUDA_C23_OK", runRes.Stdout)
	}

	// Verify --diff-opt (-O0 vs -O3 differential verification).
	diffRes, err := DiffOpt(ctx, mod, BuildOptions{})
	if err != nil {
		t.Fatalf("DiffOpt failed: %v", err)
	}
	if !diffRes.Agreed {
		t.Fatalf("DiffOpt did not report agreement: %q", diffRes.Output)
	}

	t.Logf("ftlc static ELF=%d B, compile=%s, run=%s, diff-opt=%q",
		buildRes.BinarySize, buildRes.CompileTime.Round(time.Millisecond),
		runRes.Duration.Round(time.Microsecond), diffRes.Output)
}

func TestFTLCDiagnosticsMappedBackToKudaSpans(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	lcSrc := []byte("module bad\n\npub func broken() -> i32 {\n    return undeclared_var\n}\n")
	badC := "#line 4 \"bad.kd\"\nint main(void) { return undeclared_var; }\n"

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	res, err := BuildCSource(ctx, badC, BuildOptions{
		OutputPath:  filepath.Join(t.TempDir(), "bad_out"),
		SourceBytes: lcSrc,
	})
	if err == nil {
		t.Fatalf("expected compile error for undeclared_var, got nil")
	}
	if res == nil || len(res.Diagnostics) == 0 {
		t.Fatalf("expected parsed taproot/diag Diagnostics, got %+v", res)
	}
	d := res.Diagnostics[0]
	if d.Severity != diag.SeverityError || d.Line != 4 {
		t.Fatalf("expected error anchored at line 4 via #line, got %+v", d)
	}
	if len(res.RenderedDiagnostics) == 0 || !strings.Contains(res.RenderedDiagnostics[0], "return undeclared_var") {
		t.Fatalf("expected rendered taproot/diag quote of Kuda line 4, got %v", res.RenderedDiagnostics)
	}
}

func TestDeferAndResultTryPropagation(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}

	mod := ir.NewModule("result_demo")
	mod.SourceFile = "res.kd"
	resI32 := ir.ResultOf(ir.TyI32, nil)

	checkFn := &ir.Func{
		Name:    "checked_double",
		Pub:     true,
		Targets: ir.TargetC23,
		Params:  []ir.Local{{ID: 0, Name: "x", Type: ir.TyI32, IsParam: true}},
		Ret:     resI32,
		Body: []ir.Stmt{
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Fail{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 22}}},
			},
			&ir.Return{Val: &ir.Binary{Op: "*", Left: &ir.LocalGet{LocalID: 0, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 2}, Ty: ir.TyI32}},
		},
	}

	runFn := &ir.Func{
		Name:       "main",
		ExportName: "main",
		Pub:        true,
		Targets:    ir.TargetC23,
		Ret:        resI32,
		Locals:     []ir.Local{{ID: 0, Name: "v", Type: ir.TyI32}},
		Body: []ir.Stmt{
			&ir.Defer{Body: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.ConstStr{Val: "DEFER_RAN"}}, Ty: ir.TyVoid}},
			}},
			&ir.LocalSet{
				LocalID: 0,
				Val: &ir.TryExpr{
					Operand: &ir.Call{FuncName: "checked_double", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyI32, Val: 21}}, Ty: resI32},
					Ty:      ir.TyI32,
				},
			},
			&ir.Eval{Expr: &ir.Call{FuncName: "println", Args: []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyI32}}, Ty: ir.TyVoid}},
			&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		},
	}

	mod.Funcs = []*ir.Func{checkFn, runFn}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	rr, err := Run(ctx, mod, BuildOptions{})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if rr.ExitCode != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !strings.Contains(rr.Stdout, "42\n") || !strings.Contains(rr.Stdout, "DEFER_RAN\n") {
		t.Fatalf("unexpected stdout: %q", rr.Stdout)
	}
}

func TestAssertFactRejectsHeapAlloc(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	mod := ir.NewModule("heap_fail")
	mod.SourceFile = "heap_fail.kd"
	mod.Externs = []*ir.ExternDecl{
		{
			Name:       "malloc",
			ImportName: "malloc",
			Targets:    ir.TargetC23,
			Params:     []ir.Local{{ID: 0, Name: "n", Type: ir.TyUsize, IsParam: true}},
			Ret:        ir.TyAny,
		},
		{
			Name:       "free",
			ImportName: "free",
			Targets:    ir.TargetC23,
			Params:     []ir.Local{{ID: 0, Name: "p", Type: ir.TyAny, IsParam: true}},
			Ret:        ir.TyVoid,
		},
	}
	mod.Funcs = []*ir.Func{
		{
			Name:       "main",
			ExportName: "main",
			Pub:        true,
			Targets:    ir.TargetC23,
			Ret:        ir.TyI32,
			AssertFacts: []ir.AssertFact{
				{Field: "allocates", Op: "==", Value: "none"},
			},
			Locals: []ir.Local{{ID: 0, Name: "p", Type: ir.TyAny}},
			Body: []ir.Stmt{
				&ir.LocalSet{
					LocalID: 0,
					Val: &ir.Call{
						FuncName: "malloc",
						IsExtern: true,
						Args:     []ir.Expr{&ir.ConstInt{Ty: ir.TyUsize, Val: 64}},
						Ty:       ir.TyAny,
					},
				},
				&ir.Eval{
					Expr: &ir.Call{
						FuncName: "free",
						IsExtern: true,
						Args:     []ir.Expr{&ir.LocalGet{LocalID: 0, Ty: ir.TyAny}},
						Ty:       ir.TyVoid,
					},
				},
				&ir.Return{Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
			},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res, err := Build(ctx, mod, BuildOptions{
		OutputPath:        filepath.Join(t.TempDir(), "heap_fail"),
		VerifyAssertFacts: true,
	})
	if err == nil || !strings.Contains(err.Error(), "@assert_fact") {
		t.Fatalf("expected @assert_fact failure for malloc, got err=%v allZero=%v", err, res != nil && res.AllZeroAlloc)
	}
	if res == nil || res.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=false when malloc is called")
	}
}
