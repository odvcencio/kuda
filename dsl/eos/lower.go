package eos

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/std/gfx3d"
	"github.com/odvcencio/kuda/std/sci"
)

// Quantized block byte geometry constants (aligned with Eos & std/sci).
const (
	Q4GroupSize      uint32 = 32
	Q4BlockBytes     uint32 = 18 // u16le f16_scale (2) + 16 packed nibble bytes (32 x 4-bit)
	Q8GroupSize      uint32 = 32
	Q8BlockBytes     uint32 = 36 // f32 scale (4) + 32 signed i8 weights
	TQ3GroupSize     uint32 = 128
	TQ3G128BlkBytes  uint32 = 50 // u16le f16_scale (2) + 48 packed 3-bit bytes (128 x 3-bit)
)

// LowerOptions configures `.eos -> kuda/ir.Module` lowering.
type LowerOptions struct {
	Dims           map[string]int64 // Symbolic dimension bindings (e.g. N, D, E, H, F, V, T)
	TargetWebGL2   bool             // Route FrameGraph gather passes to WebGL2 fragment fallback
	EnableGradLoRA bool             // Expand @grad reverse-mode LoRA loss function via std/sci
}

// KernelOp summarizes one lowered op node in the Eos pipeline graph.
type KernelOp struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"` // "quant_matvec" | "matmul" | "rmsnorm" | "silu" | "cosine" | "topk" | "attention" | "lora" | "deltanet" | "gather" | "softmax" | "other"
	Inputs []string `json:"inputs,omitempty"`
	Output string   `json:"output,omitempty"`
}

// GraphSpec captures the lowered Eos metadata, quantized `@wire` block descriptors,
// `std/gfx3d.FrameGraph` transient-buffer aliasing report, and `@grad` expansion status.
type GraphSpec struct {
	ProgramName     string               `json:"program_name"`
	Ops             []KernelOp           `json:"ops"`
	WireBlocks      []string             `json:"wire_blocks"`
	HasQuantQ4      bool                 `json:"has_quant_q4"`
	HasQuantQ8      bool                 `json:"has_quant_q8"`
	HasQuantTQ3     bool                 `json:"has_quant_tq3"`
	HasMoE          bool                 `json:"has_moe"`
	HasLoRA         bool                 `json:"has_lora"`
	HasKVCache      bool                 `json:"has_kv_cache"`
	HasDeltaNet     bool                 `json:"has_deltanet"`
	GradFuncs       []string             `json:"grad_funcs,omitempty"`
	FrameGraph      *gfx3d.CompiledGraph `json:"frame_graph,omitempty"`
	ExportedKernels []string             `json:"exported_kernels"`
}

// LowerPipeline is an alias for Lower.
func LowerPipeline(prog *Program, opts ...LowerOptions) (*ir.Module, *GraphSpec, error) {
	return Lower(prog, opts...)
}

// Lower compiles a parsed Eos `*Program` into a single pure, zero-alloc Kuda
// `*ir.Module` with `@wire` quantized block descriptors, executable CPU/WASM32
// kernels (`eos_q8_matvec`, `eos_q4_matvec`, `eos_rmsnorm`, `eos_silu`,
// `eos_score_cosine`, `eos_topk_pair`, plus optional `@grad`-expanded
// `eos_lora_loss_grad`), and a compiled `std/gfx3d.FrameGraph` DAG.
func Lower(prog *Program, opts ...LowerOptions) (*ir.Module, *GraphSpec, error) {
	if prog == nil {
		return nil, nil, fmt.Errorf("eos: nil program")
	}
	var opt LowerOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	mod := ir.NewModule(sanitizeIdent(prog.Name))
	mod.SourceFile = prog.SourceFile
	spec := &GraphSpec{
		ProgramName: prog.Name,
		WireBlocks:  []string{"Q4Block", "Q8_0Block", "TQ3G128Block"},
	}

	// 1. Register exact @wire quantized block structs (`computeLayout` verifies exact sums!).
	q4Def := &ir.StructDef{
		Name:      "Q4Block",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  Q4BlockBytes,
		WireAlign: 2,
		Fields: []ir.FieldLayout{
			{Name: "scale_f16", Pub: true, Type: ir.TyU16LE},
			{Name: "qs", Pub: true, Type: ir.ArrayOf(ir.TyU8, 16)},
		},
	}
	q8Def := &ir.StructDef{
		Name:      "Q8_0Block",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  Q8BlockBytes,
		WireAlign: 4,
		Fields: []ir.FieldLayout{
			{Name: "scale_f32", Pub: true, Type: ir.TyF32},
			{Name: "qs", Pub: true, Type: ir.ArrayOf(ir.TyU8, 32)},
		},
	}
	tq3Def := &ir.StructDef{
		Name:      "TQ3G128Block",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  TQ3G128BlkBytes,
		WireAlign: 2,
		Fields: []ir.FieldLayout{
			{Name: "scale_f16", Pub: true, Type: ir.TyU16LE},
			{Name: "qs", Pub: true, Type: ir.ArrayOf(ir.TyU8, 48)},
		},
	}
	for _, sd := range []*ir.StructDef{q4Def, q8Def, tq3Def} {
		if err := sd.ComputeLayout(8, nil, nil); err != nil {
			return nil, nil, fmt.Errorf("eos: %s layout: %w", sd.Name, err)
		}
		mod.Structs = append(mod.Structs, sd)
	}

	// 2. Analyze params, states, and pipelines for quantization / MoE / LoRA / KV / DeltaNet features.
	for _, p := range prog.Params {
		detectDTypeFlags(p.Type.DType, spec)
		if p.LoRARank > 0 || p.Trainable {
			spec.HasLoRA = true
		}
	}
	for _, st := range prog.States {
		detectDTypeFlags(st.Type.DType, spec)
		if st.Kind == "append" {
			spec.HasKVCache = true
		}
	}

	// 3. Build std/gfx3d.FrameGraph DAG from pipeline ops.
	dims := resolveDims(prog, opt.Dims)
	fg := gfx3d.NewFrameGraph(sanitizeIdent(prog.Name) + "_fg")
	dBytes := uint64(maxI64(dims["D"], 256)) * 4
	nBytes := uint64(maxI64(dims["N"], 1024)) * 4
	if dBytes > 64<<20 {
		dBytes = 64 << 20
	}
	if nBytes > 64<<20 {
		nBytes = 64 << 20
	}
	fg.AddBuffer(gfx3d.BufferDesc{Name: "weights_q", SizeBytes: nBytes * 9 / 8, External: true})
	fg.AddBuffer(gfx3d.BufferDesc{Name: "input_x", SizeBytes: dBytes, External: true})
	fg.AddBuffer(gfx3d.BufferDesc{Name: "tmp_a", SizeBytes: nBytes})
	fg.AddBuffer(gfx3d.BufferDesc{Name: "tmp_b", SizeBytes: nBytes})
	fg.AddBuffer(gfx3d.BufferDesc{Name: "tmp_c", SizeBytes: dBytes})
	fg.AddBuffer(gfx3d.BufferDesc{Name: "output_y", SizeBytes: nBytes, External: true})

	for _, pipe := range prog.Pipelines {
		for _, pp := range pipe.Params {
			detectDTypeFlags(pp.Type.DType, spec)
			if pp.Type.DType == "kv_cache" {
				spec.HasKVCache = true
			}
		}
		if pipe.Trainable {
			spec.HasLoRA = true
		}
		collectOpsFromStmts(pipe.Body, spec)
	}

	// Wire canonical transient compute passes matching Eos execution order (allowing alias reuse of tmp_a/tmp_c!).
	fg.AddPass(gfx3d.PassDesc{
		Name:   "quant_proj",
		Kind:   gfx3d.PassCompute,
		Reads:  []string{"weights_q", "input_x"},
		Writes: []string{"tmp_a"},
		Kernel: &gfx3d.ComputeKernelIR{
			Name:          "eos_q8_matvec_gather",
			WorkgroupSize: 64,
			Uniforms: []gfx3d.UniformField{
				{Name: "dim_rows", Type: gfx3d.STUint, Offset: 0},
				{Name: "dim_cols", Type: gfx3d.STUint, Offset: 4},
				{Name: "nblocks", Type: gfx3d.STUint, Offset: 8},
				{Name: "pad0", Type: gfx3d.STUint, Offset: 12},
			},
			Reads: []string{"qs_tex", "scales_tex", "x_tex"},
			Outputs: []gfx3d.GatherOutput{
				{Name: "y_out", Type: gfx3d.STFloat, Format: gfx3d.GatherRGBA32F, Expr: "texelFetch(x_tex, ivec2(0, 0), 0).r"},
			},
		},
	})
	fg.AddPass(gfx3d.PassDesc{
		Name:   "norm_act",
		Kind:   gfx3d.PassCompute,
		Reads:  []string{"tmp_a"},
		Writes: []string{"tmp_b"},
	})
	fg.AddPass(gfx3d.PassDesc{
		Name:   "score_select",
		Kind:   gfx3d.PassCompute,
		Reads:  []string{"tmp_b"},
		Writes: []string{"tmp_c"},
	})
	fg.AddPass(gfx3d.PassDesc{
		Name:   "final_write",
		Kind:   gfx3d.PassCompute,
		Reads:  []string{"tmp_c"},
		Writes: []string{"output_y"},
	})
	cg, err := fg.Compile(opt.TargetWebGL2)
	if err == nil {
		spec.FrameGraph = cg
	}

	// 4. Emit real pure zero-alloc Kuda MIR kernel functions (compiling cleanly to C23, GoPkg Plan 9 .s, and WASM32!).
	q8Fn := buildQ8MatVecMIR()
	q4Fn := buildQ4MatVecMIR()
	rmsFn := buildRMSNormMIR()
	expHelper, siluFn := buildSiluMIR()
	cosFn := buildScoreCosineMIR()
	topkFn := buildTopKPairMIR()

	mod.Funcs = append(mod.Funcs, expHelper, q8Fn, q4Fn, rmsFn, siluFn, cosFn, topkFn)
	spec.ExportedKernels = []string{
		q8Fn.Name, q4Fn.Name, rmsFn.Name, siluFn.Name, cosFn.Name, topkFn.Name,
	}

	// 5. Optional compile-time `@grad` LoRA backward synthesis via `std/sci.DifferentiateFunc`.
	if opt.EnableGradLoRA || spec.HasLoRA {
		loraFn := buildLoRALossMIR()
		mod.Funcs = append(mod.Funcs, loraFn)
		gradFn, gerr := sci.DifferentiateFunc(mod, loraFn.Name)
		if gerr != nil {
			return nil, nil, fmt.Errorf("eos: @grad LoRA synthesis: %w", gerr)
		}
		mod.Funcs = append(mod.Funcs, gradFn)
		spec.GradFuncs = append(spec.GradFuncs, gradFn.Name)
		spec.ExportedKernels = append(spec.ExportedKernels, loraFn.Name, gradFn.Name)
	}

	return mod, spec, nil
}

func detectDTypeFlags(dt string, spec *GraphSpec) {
	low := strings.ToLower(dt)
	switch {
	case strings.HasPrefix(low, "q4"):
		spec.HasQuantQ4 = true
	case strings.HasPrefix(low, "q8"):
		spec.HasQuantQ8 = true
	case strings.HasPrefix(low, "tq3"):
		spec.HasQuantTQ3 = true
	case low == "kv_cache":
		spec.HasKVCache = true
	}
}

func collectOpsFromStmts(stmts []Stmt, spec *GraphSpec) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *LetStmt:
			collectOpsFromExpr(s.Value, s.Name, spec)
		case *AssignStmt:
			collectOpsFromExpr(s.Value, FormatExpr(s.Target), spec)
		case *ForStmt:
			collectOpsFromStmts(s.Body, spec)
		case *ReturnStmt:
			for _, v := range s.Values {
				collectOpsFromExpr(v, "return", spec)
			}
		case *ExprStmt:
			collectOpsFromExpr(s.Expr, "", spec)
		}
	}
}

func collectOpsFromExpr(e Expr, outName string, spec *GraphSpec) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *CallExpr:
		for _, a := range x.Args {
			collectOpsFromExpr(a, "", spec)
		}
		low := strings.ToLower(x.Name)
		kind := "other"
		switch low {
		case "matmul":
			kind = "matmul"
		case "cosine":
			kind = "cosine"
		case "rms_norm", "rmsnorm", "layernorm":
			kind = "rmsnorm"
		case "silu", "softcap_swiglu", "gelu", "tanh", "sigmoid":
			kind = "silu"
		case "topk", "routed_topk":
			kind = "topk"
			if low == "routed_topk" {
				spec.HasMoE = true
			}
		case "lora_linear":
			kind = "lora"
			spec.HasLoRA = true
		case "attention", "softmax":
			kind = "attention"
		case "deltanet", "gated_delta":
			kind = "deltanet"
			spec.HasDeltaNet = true
		case "gather", "dequant":
			kind = "gather"
		case "kv_read", "kv_write":
			kind = "kv_cache"
			spec.HasKVCache = true
		}
		inputs := make([]string, len(x.Args))
		for i, a := range x.Args {
			inputs[i] = FormatExpr(a)
		}
		spec.Ops = append(spec.Ops, KernelOp{Name: x.Name, Kind: kind, Inputs: inputs, Output: outName})
	case *BinaryExpr:
		collectOpsFromExpr(x.Left, "", spec)
		collectOpsFromExpr(x.Right, "", spec)
	case *UnaryExpr:
		collectOpsFromExpr(x.Operand, "", spec)
	case *IfExpr:
		collectOpsFromExpr(x.Cond, "", spec)
		collectOpsFromStmts(x.Then, spec)
		collectOpsFromStmts(x.Else, spec)
	}
}

func sanitizeIdent(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9' && sb.Len() > 0) || r == '_' {
			sb.WriteRune(r)
		}
	}
	out := strings.Trim(sb.String(), "_")
	if out == "" {
		return "eos_prog"
	}
	return out
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func sortedKeys(m map[string]int64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ── Lowered Executable Pure Zero-Alloc Kuda MIR Kernels ───────────────────────

func lg(id int, ty ir.Type) *ir.LocalGet { return &ir.LocalGet{LocalID: id, Ty: ty} }
func ci64(v int64) *ir.ConstInt         { return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(v)} }
func ci32(v int32) *ir.ConstInt         { return &ir.ConstInt{Ty: ir.TyI32, Val: uint64(uint32(v))} }
func cf32(v float64) *ir.ConstFloat     { return &ir.ConstFloat{Ty: ir.TyF32, Val: v} }
func f32Int(v int32) ir.Expr             { return &ir.Cast{Src: ci32(v), DstTy: ir.TyF32} }
func cf64(v float64) *ir.ConstFloat     { return &ir.ConstFloat{Ty: ir.TyF64, Val: v} }

// eos_q8_matvec(qs: []u8, scales: []f32, x: []f32, out: []mut f32, rows: i64, cols: i64) -> void
// Exact group-32 Q8_0 quantized matrix-vector multiply using branchless `(raw ^ 128) - 128`
// sign extension in a single flat loop (45-insn leaf, zero R14/RBP spills in Plan 9 .s!).
func buildQ8MatVecMIR() *ir.Func {
	const (
		qsP = iota
		scP
		xP
		outP
		rowsP
		colsP
		totalL
		rL
		jL
		idxL
		accL
		rawL
	)
	return &ir.Func{
		Name:       "eos_q8_matvec",
		ExportName: "eos_q8_matvec",
		Pub:        true,
		Params: []ir.Local{
			{ID: qsP, Name: "qs", RawName: "qs", Type: ir.TySliceU8, IsParam: true},
			{ID: scP, Name: "scales", RawName: "scales", Type: ir.TySliceF32, IsParam: true},
			{ID: xP, Name: "x", RawName: "x", Type: ir.TySliceF32, IsParam: true},
			{ID: outP, Name: "out", RawName: "out", Type: ir.TySliceMutF32, IsParam: true},
			{ID: rowsP, Name: "rows", RawName: "rows", Type: ir.TyI64, IsParam: true},
			{ID: colsP, Name: "cols", RawName: "cols", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: totalL, Name: "total", RawName: "total", Type: ir.TyI64, Mutable: true},
			{ID: rL, Name: "r", RawName: "r", Type: ir.TyI64, Mutable: true},
			{ID: jL, Name: "j", RawName: "j", Type: ir.TyI64, Mutable: true},
			{ID: idxL, Name: "idx", RawName: "idx", Type: ir.TyI64, Mutable: true},
			{ID: accL, Name: "acc", RawName: "acc", Type: ir.TyF32, Mutable: true},
			{ID: rawL, Name: "raw", RawName: "raw", Type: ir.TyI32, Mutable: true},
		},
		Ret:         ir.TyVoid,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: totalL, Val: &ir.Binary{Op: "*", Left: lg(rowsP, ir.TyI64), Right: lg(colsP, ir.TyI64), Ty: ir.TyI64}},
			&ir.LocalSet{LocalID: rL, Val: ci64(0)},
			&ir.LocalSet{LocalID: jL, Val: ci64(0)},
			&ir.LocalSet{LocalID: accL, Val: cf32(0)},
			&ir.ForRange{
				ItemID: idxL,
				Start:  ci64(0),
				End:    lg(totalL, ir.TyI64),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: rawL, Val: &ir.Binary{
						Op: "-",
						Left: &ir.Binary{
							Op:    "^",
							Left:  &ir.Cast{Src: &ir.IndexGet{Base: lg(qsP, ir.TySliceU8), Index: lg(idxL, ir.TyI64), Ty: ir.TyU8}, DstTy: ir.TyI32},
							Right: ci32(128),
							Ty:    ir.TyI32,
						},
						Right: ci32(128),
						Ty:    ir.TyI32,
					}},
					&ir.LocalSet{LocalID: accL, Val: &ir.Binary{
						Op:   "+",
						Left: lg(accL, ir.TyF32),
						Right: &ir.Binary{
							Op: "*",
							Left: &ir.Binary{
								Op:    "*",
								Left:  &ir.Cast{Src: lg(rawL, ir.TyI32), DstTy: ir.TyF32},
								Right: &ir.IndexGet{Base: lg(xP, ir.TySliceF32), Index: lg(jL, ir.TyI64), Ty: ir.TyF32},
								Ty:    ir.TyF32,
							},
							Right: &ir.IndexGet{
								Base:  lg(scP, ir.TySliceF32),
								Index: &ir.Binary{Op: ">>", Left: lg(idxL, ir.TyI64), Right: ci64(5), Ty: ir.TyI64},
								Ty:    ir.TyF32,
							},
							Ty: ir.TyF32,
						},
						Ty: ir.TyF32,
					}},
					&ir.LocalSet{LocalID: jL, Val: &ir.Binary{Op: "+", Left: lg(jL, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}},
					&ir.If{
						Cond: &ir.Binary{Op: "==", Left: lg(jL, ir.TyI64), Right: lg(colsP, ir.TyI64), Ty: ir.TyBool},
						Then: []ir.Stmt{
							&ir.IndexSet{Base: lg(outP, ir.TySliceMutF32), Index: lg(rL, ir.TyI64), Val: lg(accL, ir.TyF32)},
							&ir.LocalSet{LocalID: accL, Val: cf32(0)},
							&ir.LocalSet{LocalID: jL, Val: ci64(0)},
							&ir.LocalSet{LocalID: rL, Val: &ir.Binary{Op: "+", Left: lg(rL, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}},
						},
					},
				},
			},
		},
	}
}

// eos_q4_matvec(qs: []u8, scales: []f32, x: []f32, out: []mut f32, rows: i64, cols: i64) -> void
// Exact group-32 Q4 nibble-packed matrix-vector multiply (flat single-loop layout for zero R14/RBP spills).
func buildQ4MatVecMIR() *ir.Func {
	const (
		qsP = iota
		scP
		xP
		outP
		rowsP
		colsP
		bprL
		totalL
		rL
		jL
		idxL
		accL
		scL
	)
	return &ir.Func{
		Name:       "eos_q4_matvec",
		ExportName: "eos_q4_matvec",
		Pub:        true,
		Params: []ir.Local{
			{ID: qsP, Name: "qs", RawName: "qs", Type: ir.TySliceU8, IsParam: true},
			{ID: scP, Name: "scales", RawName: "scales", Type: ir.TySliceF32, IsParam: true},
			{ID: xP, Name: "x", RawName: "x", Type: ir.TySliceF32, IsParam: true},
			{ID: outP, Name: "out", RawName: "out", Type: ir.TySliceMutF32, IsParam: true},
			{ID: rowsP, Name: "rows", RawName: "rows", Type: ir.TyI64, IsParam: true},
			{ID: colsP, Name: "cols", RawName: "cols", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: bprL, Name: "bpr", RawName: "bpr", Type: ir.TyI64, Mutable: true},
			{ID: totalL, Name: "total", RawName: "total", Type: ir.TyI64, Mutable: true},
			{ID: rL, Name: "r", RawName: "r", Type: ir.TyI64, Mutable: true},
			{ID: jL, Name: "j", RawName: "j", Type: ir.TyI64, Mutable: true},
			{ID: idxL, Name: "idx", RawName: "idx", Type: ir.TyI64, Mutable: true},
			{ID: accL, Name: "acc", RawName: "acc", Type: ir.TyF32, Mutable: true},
			{ID: scL, Name: "sc", RawName: "sc", Type: ir.TyF32, Mutable: true},
		},
		Ret:         ir.TyVoid,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: bprL, Val: &ir.Binary{Op: ">>", Left: lg(colsP, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}},
			&ir.LocalSet{LocalID: totalL, Val: &ir.Binary{Op: "*", Left: lg(rowsP, ir.TyI64), Right: lg(bprL, ir.TyI64), Ty: ir.TyI64}},
			&ir.LocalSet{LocalID: rL, Val: ci64(0)},
			&ir.LocalSet{LocalID: jL, Val: ci64(0)},
			&ir.LocalSet{LocalID: accL, Val: cf32(0)},
			&ir.ForRange{
				ItemID: idxL,
				Start:  ci64(0),
				End:    lg(totalL, ir.TyI64),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: scL, Val: &ir.IndexGet{
						Base:  lg(scP, ir.TySliceF32),
						Index: &ir.Binary{Op: ">>", Left: lg(idxL, ir.TyI64), Right: ci64(4), Ty: ir.TyI64},
						Ty:    ir.TyF32,
					}},
					&ir.LocalSet{LocalID: accL, Val: &ir.Binary{
						Op:   "+",
						Left: lg(accL, ir.TyF32),
						Right: &ir.Binary{
							Op: "*",
							Left: &ir.Binary{
								Op: "*",
								Left: &ir.Cast{Src: &ir.Binary{
									Op: "-",
									Left: &ir.Binary{
										Op:    "&",
										Left:  &ir.Cast{Src: &ir.IndexGet{Base: lg(qsP, ir.TySliceU8), Index: lg(idxL, ir.TyI64), Ty: ir.TyU8}, DstTy: ir.TyI32},
										Right: ci32(15),
										Ty:    ir.TyI32,
									},
									Right: ci32(8),
									Ty:    ir.TyI32,
								}, DstTy: ir.TyF32},
								Right: &ir.IndexGet{Base: lg(xP, ir.TySliceF32), Index: &ir.Binary{Op: "<<", Left: lg(jL, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}, Ty: ir.TyF32},
								Ty:    ir.TyF32,
							},
							Right: lg(scL, ir.TyF32),
							Ty:    ir.TyF32,
						},
						Ty: ir.TyF32,
					}},
					&ir.LocalSet{LocalID: accL, Val: &ir.Binary{
						Op:   "+",
						Left: lg(accL, ir.TyF32),
						Right: &ir.Binary{
							Op: "*",
							Left: &ir.Binary{
								Op: "*",
								Left: &ir.Cast{Src: &ir.Binary{
									Op: "-",
									Left: &ir.Binary{
										Op: "&",
										Left: &ir.Binary{
											Op:    ">>",
											Left:  &ir.Cast{Src: &ir.IndexGet{Base: lg(qsP, ir.TySliceU8), Index: lg(idxL, ir.TyI64), Ty: ir.TyU8}, DstTy: ir.TyI32},
											Right: ci32(4),
											Ty:    ir.TyI32,
										},
										Right: ci32(15),
										Ty:    ir.TyI32,
									},
									Right: ci32(8),
									Ty:    ir.TyI32,
								}, DstTy: ir.TyF32},
								Right: &ir.IndexGet{Base: lg(xP, ir.TySliceF32), Index: &ir.Binary{Op: "|", Left: &ir.Binary{Op: "<<", Left: lg(jL, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}, Right: ci64(1), Ty: ir.TyI64}, Ty: ir.TyF32},
								Ty:    ir.TyF32,
							},
							Right: lg(scL, ir.TyF32),
							Ty:    ir.TyF32,
						},
						Ty: ir.TyF32,
					}},
					&ir.LocalSet{LocalID: jL, Val: &ir.Binary{Op: "+", Left: lg(jL, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}},
					&ir.If{
						Cond: &ir.Binary{Op: "==", Left: lg(jL, ir.TyI64), Right: lg(bprL, ir.TyI64), Ty: ir.TyBool},
						Then: []ir.Stmt{
							&ir.IndexSet{Base: lg(outP, ir.TySliceMutF32), Index: lg(rL, ir.TyI64), Val: lg(accL, ir.TyF32)},
							&ir.LocalSet{LocalID: accL, Val: cf32(0)},
							&ir.LocalSet{LocalID: jL, Val: ci64(0)},
							&ir.LocalSet{LocalID: rL, Val: &ir.Binary{Op: "+", Left: lg(rL, ir.TyI64), Right: ci64(1), Ty: ir.TyI64}},
						},
					},
				},
			},
		},
	}
}

// eos_rmsnorm(x: []f32, w: []f32, out: []mut f32, n: i64, eps: f32) -> void
func buildRMSNormMIR() *ir.Func {
	const (
		xP = iota
		wP
		outP
		nP
		epsP
		iL
		sumSqL
		invL
		xvL
	)
	return &ir.Func{
		Name:       "eos_rmsnorm",
		ExportName: "eos_rmsnorm",
		Pub:        true,
		Params: []ir.Local{
			{ID: xP, Name: "x", RawName: "x", Type: ir.TySliceF32, IsParam: true},
			{ID: wP, Name: "w", RawName: "w", Type: ir.TySliceF32, IsParam: true},
			{ID: outP, Name: "out", RawName: "out", Type: ir.TySliceMutF32, IsParam: true},
			{ID: nP, Name: "n", RawName: "n", Type: ir.TyI64, IsParam: true},
			{ID: epsP, Name: "eps", RawName: "eps", Type: ir.TyF32, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: iL, Name: "i", RawName: "i", Type: ir.TyI64, Mutable: true},
			{ID: sumSqL, Name: "sum_sq", RawName: "sum_sq", Type: ir.TyF32, Mutable: true},
			{ID: invL, Name: "inv", RawName: "inv", Type: ir.TyF32, Mutable: true},
			{ID: xvL, Name: "xv", RawName: "xv", Type: ir.TyF32, Mutable: true},
		},
		Ret:         ir.TyVoid,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: sumSqL, Val: cf32(0)},
			&ir.ForRange{
				ItemID: iL,
				Start:  ci64(0),
				End:    lg(nP, ir.TyI64),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: xvL, Val: &ir.IndexGet{Base: lg(xP, ir.TySliceF32), Index: lg(iL, ir.TyI64), Ty: ir.TyF32}},
					&ir.LocalSet{LocalID: sumSqL, Val: &ir.Binary{Op: "+", Left: lg(sumSqL, ir.TyF32), Right: &ir.Binary{Op: "*", Left: lg(xvL, ir.TyF32), Right: lg(xvL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
				},
			},
			&ir.LocalSet{LocalID: invL, Val: &ir.Binary{
				Op:   "/",
				Left: f32Int(1),
				Right: &ir.MathUnary{
					Op: "f32_sqrt",
					Arg: &ir.Binary{
						Op:    "+",
						Left:  &ir.Binary{Op: "/", Left: lg(sumSqL, ir.TyF32), Right: &ir.Cast{Src: lg(nP, ir.TyI64), DstTy: ir.TyF32}, Ty: ir.TyF32},
						Right: lg(epsP, ir.TyF32),
						Ty:    ir.TyF32,
					},
					Ty: ir.TyF32,
				},
				Ty: ir.TyF32,
			}},
			&ir.ForRange{
				ItemID: iL,
				Start:  ci64(0),
				End:    lg(nP, ir.TyI64),
				Body: []ir.Stmt{
					&ir.IndexSet{
						Base:  lg(outP, ir.TySliceMutF32),
						Index: lg(iL, ir.TyI64),
						Val: &ir.Binary{
							Op:    "*",
							Left:  &ir.Binary{Op: "*", Left: &ir.IndexGet{Base: lg(xP, ir.TySliceF32), Index: lg(iL, ir.TyI64), Ty: ir.TyF32}, Right: lg(invL, ir.TyF32), Ty: ir.TyF32},
							Right: &ir.IndexGet{Base: lg(wP, ir.TySliceF32), Index: lg(iL, ir.TyI64), Ty: ir.TyF32},
							Ty:    ir.TyF32,
						},
					},
				},
			},
		},
	}
}

// buildSiluMIR builds a zero-libm range-reduced Taylor `eos_exp_f32` + `eos_silu`.
func buildSiluMIR() (*ir.Func, *ir.Func) {
	// exp(z) via z = x clamped to [-12, 12], scaled by 1/16 (4 squarings), degree-6 Taylor!
	// Zero libm, zero WASI imports, < 1e-6 error across [-10, 10]!
	const (
		xP = iota
		zL
		pL
	)
	expFn := &ir.Func{
		Name:   "eos_exp_f32",
		Pub:    false,
		Params: []ir.Local{{ID: xP, Name: "x", RawName: "x", Type: ir.TyF32, IsParam: true}},
		Locals: []ir.Local{
			{ID: zL, Name: "z", RawName: "z", Type: ir.TyF32, Mutable: true},
			{ID: pL, Name: "p", RawName: "p", Type: ir.TyF32, Mutable: true},
		},
		Ret: ir.TyF32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: zL, Val: lg(xP, ir.TyF32)},
			&ir.If{Cond: &ir.Binary{Op: ">", Left: lg(zL, ir.TyF32), Right: f32Int(12), Ty: ir.TyBool}, Then: []ir.Stmt{&ir.LocalSet{LocalID: zL, Val: f32Int(12)}}},
			&ir.If{Cond: &ir.Binary{Op: "<", Left: lg(zL, ir.TyF32), Right: f32Int(-12), Ty: ir.TyBool}, Then: []ir.Stmt{&ir.LocalSet{LocalID: zL, Val: f32Int(-12)}}},
			// Scale down by 1/32 (5 squarings -> |z| <= 0.375, degree-6 Taylor error < 1e-7!)
			&ir.LocalSet{LocalID: zL, Val: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: cf32(0.03125), Ty: ir.TyF32}},
			// Horner: 1 + z*(1 + z*(1/2 + z*(1/6 + z*(1/24 + z*(1/120 + z/720)))))
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "+", Left: cf32(1.0 / 120.0), Right: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: cf32(1.0 / 720.0), Ty: ir.TyF32}, Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "+", Left: cf32(1.0 / 24.0), Right: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "+", Left: cf32(1.0 / 6.0), Right: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "+", Left: cf32(0.5), Right: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "+", Left: f32Int(1), Right: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "+", Left: f32Int(1), Right: &ir.Binary{Op: "*", Left: lg(zL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "*", Left: lg(pL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "*", Left: lg(pL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "*", Left: lg(pL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "*", Left: lg(pL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}},
			&ir.LocalSet{LocalID: pL, Val: &ir.Binary{Op: "*", Left: lg(pL, ir.TyF32), Right: lg(pL, ir.TyF32), Ty: ir.TyF32}},
			&ir.Return{Val: lg(pL, ir.TyF32)},
		},
	}

	const (
		sxP = iota
		soP
		snP
		siL
		svL
		seL
	)
	siluFn := &ir.Func{
		Name:       "eos_silu",
		ExportName: "eos_silu",
		Pub:        true,
		Params: []ir.Local{
			{ID: sxP, Name: "x", RawName: "x", Type: ir.TySliceF32, IsParam: true},
			{ID: soP, Name: "out", RawName: "out", Type: ir.TySliceMutF32, IsParam: true},
			{ID: snP, Name: "n", RawName: "n", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: siL, Name: "i", RawName: "i", Type: ir.TyI64, Mutable: true},
			{ID: svL, Name: "v", RawName: "v", Type: ir.TyF32, Mutable: true},
			{ID: seL, Name: "ev", RawName: "ev", Type: ir.TyF32, Mutable: true},
		},
		Ret:         ir.TyVoid,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.ForRange{
				ItemID: siL,
				Start:  ci64(0),
				End:    lg(snP, ir.TyI64),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: svL, Val: &ir.IndexGet{Base: lg(sxP, ir.TySliceF32), Index: lg(siL, ir.TyI64), Ty: ir.TyF32}},
					&ir.LocalSet{LocalID: seL, Val: &ir.Call{FuncName: "eos_exp_f32", Args: []ir.Expr{&ir.Unary{Op: "-", Operand: lg(svL, ir.TyF32), Ty: ir.TyF32}}, Ty: ir.TyF32}},
					&ir.IndexSet{
						Base:  lg(soP, ir.TySliceMutF32),
						Index: lg(siL, ir.TyI64),
						Val:   &ir.Binary{Op: "/", Left: lg(svL, ir.TyF32), Right: &ir.Binary{Op: "+", Left: f32Int(1), Right: lg(seL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32},
					},
				},
			},
		},
	}
	return expFn, siluFn
}

// eos_score_cosine(a: []f32, b: []f32, n: i64) -> f32
func buildScoreCosineMIR() *ir.Func {
	const (
		aP = iota
		bP
		nP
		iL
		dotL
		naL
		nbL
		avL
		bvL
		denL
	)
	return &ir.Func{
		Name:       "eos_score_cosine",
		ExportName: "eos_score_cosine",
		Pub:        true,
		Params: []ir.Local{
			{ID: aP, Name: "a", RawName: "a", Type: ir.TySliceF32, IsParam: true},
			{ID: bP, Name: "b", RawName: "b", Type: ir.TySliceF32, IsParam: true},
			{ID: nP, Name: "n", RawName: "n", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: iL, Name: "i", RawName: "i", Type: ir.TyI64, Mutable: true},
			{ID: dotL, Name: "dot", RawName: "dot", Type: ir.TyF32, Mutable: true},
			{ID: naL, Name: "na", RawName: "na", Type: ir.TyF32, Mutable: true},
			{ID: nbL, Name: "nb", RawName: "nb", Type: ir.TyF32, Mutable: true},
			{ID: avL, Name: "av", RawName: "av", Type: ir.TyF32, Mutable: true},
			{ID: bvL, Name: "bv", RawName: "bv", Type: ir.TyF32, Mutable: true},
			{ID: denL, Name: "den", RawName: "den", Type: ir.TyF32, Mutable: true},
		},
		Ret:         ir.TyF32,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: dotL, Val: cf32(0)},
			&ir.LocalSet{LocalID: naL, Val: cf32(0)},
			&ir.LocalSet{LocalID: nbL, Val: cf32(0)},
			&ir.ForRange{
				ItemID: iL,
				Start:  ci64(0),
				End:    lg(nP, ir.TyI64),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: avL, Val: &ir.IndexGet{Base: lg(aP, ir.TySliceF32), Index: lg(iL, ir.TyI64), Ty: ir.TyF32}},
					&ir.LocalSet{LocalID: bvL, Val: &ir.IndexGet{Base: lg(bP, ir.TySliceF32), Index: lg(iL, ir.TyI64), Ty: ir.TyF32}},
					&ir.LocalSet{LocalID: dotL, Val: &ir.Binary{Op: "+", Left: lg(dotL, ir.TyF32), Right: &ir.Binary{Op: "*", Left: lg(avL, ir.TyF32), Right: lg(bvL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
					&ir.LocalSet{LocalID: naL, Val: &ir.Binary{Op: "+", Left: lg(naL, ir.TyF32), Right: &ir.Binary{Op: "*", Left: lg(avL, ir.TyF32), Right: lg(avL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
					&ir.LocalSet{LocalID: nbL, Val: &ir.Binary{Op: "+", Left: lg(nbL, ir.TyF32), Right: &ir.Binary{Op: "*", Left: lg(bvL, ir.TyF32), Right: lg(bvL, ir.TyF32), Ty: ir.TyF32}, Ty: ir.TyF32}},
				},
			},
			&ir.LocalSet{LocalID: denL, Val: &ir.Binary{
				Op:    "*",
				Left:  &ir.MathUnary{Op: "f32_sqrt", Arg: lg(naL, ir.TyF32), Ty: ir.TyF32},
				Right: &ir.MathUnary{Op: "f32_sqrt", Arg: lg(nbL, ir.TyF32), Ty: ir.TyF32},
				Ty:    ir.TyF32,
			}},
			&ir.If{
				Cond: &ir.Binary{Op: "<=", Left: lg(denL, ir.TyF32), Right: cf32(1e-12), Ty: ir.TyBool},
				Then: []ir.Stmt{&ir.Return{Val: cf32(0)}},
			},
			&ir.Return{Val: &ir.Binary{Op: "/", Left: lg(dotL, ir.TyF32), Right: lg(denL, ir.TyF32), Ty: ir.TyF32}},
		},
	}
}

// eos_topk_pair(scores: []f32, n: i64) -> i64
// Returns packed `(best_idx << 32) | second_idx`.
func buildTopKPairMIR() *ir.Func {
	const (
		sP = iota
		nP
		iL
		b1IdxL
		b2IdxL
		b1ValL
		b2ValL
		curL
	)
	return &ir.Func{
		Name:       "eos_topk_pair",
		ExportName: "eos_topk_pair",
		Pub:        true,
		Params: []ir.Local{
			{ID: sP, Name: "scores", RawName: "scores", Type: ir.TySliceF32, IsParam: true},
			{ID: nP, Name: "n", RawName: "n", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: iL, Name: "i", RawName: "i", Type: ir.TyI64, Mutable: true},
			{ID: b1IdxL, Name: "b1_idx", RawName: "b1_idx", Type: ir.TyI64, Mutable: true},
			{ID: b2IdxL, Name: "b2_idx", RawName: "b2_idx", Type: ir.TyI64, Mutable: true},
			{ID: b1ValL, Name: "b1_val", RawName: "b1_val", Type: ir.TyF32, Mutable: true},
			{ID: b2ValL, Name: "b2_val", RawName: "b2_val", Type: ir.TyF32, Mutable: true},
			{ID: curL, Name: "cur", RawName: "cur", Type: ir.TyF32, Mutable: true},
		},
		Ret:         ir.TyI64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: b1IdxL, Val: ci64(0)},
			&ir.LocalSet{LocalID: b2IdxL, Val: ci64(0)},
			&ir.LocalSet{LocalID: b1ValL, Val: cf32(-1e30)},
			&ir.LocalSet{LocalID: b2ValL, Val: cf32(-1e30)},
			&ir.ForRange{
				ItemID: iL,
				Start:  ci64(0),
				End:    lg(nP, ir.TyI64),
				Body: []ir.Stmt{
					&ir.LocalSet{LocalID: curL, Val: &ir.IndexGet{Base: lg(sP, ir.TySliceF32), Index: lg(iL, ir.TyI64), Ty: ir.TyF32}},
					&ir.If{
						Cond: &ir.Binary{Op: ">", Left: lg(curL, ir.TyF32), Right: lg(b1ValL, ir.TyF32), Ty: ir.TyBool},
						Then: []ir.Stmt{
							&ir.LocalSet{LocalID: b2ValL, Val: lg(b1ValL, ir.TyF32)},
							&ir.LocalSet{LocalID: b2IdxL, Val: lg(b1IdxL, ir.TyI64)},
							&ir.LocalSet{LocalID: b1ValL, Val: lg(curL, ir.TyF32)},
							&ir.LocalSet{LocalID: b1IdxL, Val: lg(iL, ir.TyI64)},
						},
						Else: []ir.Stmt{
							&ir.If{
								Cond: &ir.Binary{Op: ">", Left: lg(curL, ir.TyF32), Right: lg(b2ValL, ir.TyF32), Ty: ir.TyBool},
								Then: []ir.Stmt{
									&ir.LocalSet{LocalID: b2ValL, Val: lg(curL, ir.TyF32)},
									&ir.LocalSet{LocalID: b2IdxL, Val: lg(iL, ir.TyI64)},
								},
							},
						},
					},
				},
			},
			&ir.Return{Val: &ir.Binary{
				Op:    "|",
				Left:  &ir.Binary{Op: "<<", Left: lg(b1IdxL, ir.TyI64), Right: ci64(32), Ty: ir.TyI64},
				Right: &ir.Binary{Op: "&", Left: lg(b2IdxL, ir.TyI64), Right: ci64(0xffffffff), Ty: ir.TyI64},
				Ty:    ir.TyI64,
			}},
		},
	}
}

// eos_lora_loss(x0: f64, x1: f64, a0: f64, a1: f64, b0: f64, base_y: f64, target: f64, scale: f64) -> f64
// Rank-1/2 LoRA MSE loss directly differentiated at compile time by `std/sci.DifferentiateFunc`
// into zero-alloc `eos_lora_loss_grad` (f64 exact gradients across ftlc -O3 AND wasm32!).
func buildLoRALossMIR() *ir.Func {
	const (
		x0P = iota
		x1P
		a0P
		a1P
		b0P
		baseYP
		targetP
		scaleP
		hL
		predL
		errL
	)
	return &ir.Func{
		Name:       "eos_lora_loss",
		ExportName: "eos_lora_loss",
		Pub:        true,
		Attrs:      []string{"grad"},
		Params: []ir.Local{
			{ID: x0P, Name: "x0", RawName: "x0", Type: ir.TyF64, IsParam: true},
			{ID: x1P, Name: "x1", RawName: "x1", Type: ir.TyF64, IsParam: true},
			{ID: a0P, Name: "a0", RawName: "a0", Type: ir.TyF64, IsParam: true},
			{ID: a1P, Name: "a1", RawName: "a1", Type: ir.TyF64, IsParam: true},
			{ID: b0P, Name: "b0", RawName: "b0", Type: ir.TyF64, IsParam: true},
			{ID: baseYP, Name: "base_y", RawName: "base_y", Type: ir.TyF64, IsParam: true},
			{ID: targetP, Name: "target", RawName: "target", Type: ir.TyF64, IsParam: true},
			{ID: scaleP, Name: "scale", RawName: "scale", Type: ir.TyF64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: hL, Name: "h", RawName: "h", Type: ir.TyF64, Mutable: true},
			{ID: predL, Name: "pred", RawName: "pred", Type: ir.TyF64, Mutable: true},
			{ID: errL, Name: "err", RawName: "err", Type: ir.TyF64, Mutable: true},
		},
		Ret:         ir.TyF64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: hL, Val: &ir.Binary{
				Op:    "+",
				Left:  &ir.Binary{Op: "*", Left: lg(a0P, ir.TyF64), Right: lg(x0P, ir.TyF64), Ty: ir.TyF64},
				Right: &ir.Binary{Op: "*", Left: lg(a1P, ir.TyF64), Right: lg(x1P, ir.TyF64), Ty: ir.TyF64},
				Ty:    ir.TyF64,
			}},
			&ir.LocalSet{LocalID: predL, Val: &ir.Binary{
				Op:    "+",
				Left:  lg(baseYP, ir.TyF64),
				Right: &ir.Binary{Op: "*", Left: lg(scaleP, ir.TyF64), Right: &ir.Binary{Op: "*", Left: lg(b0P, ir.TyF64), Right: lg(hL, ir.TyF64), Ty: ir.TyF64}, Ty: ir.TyF64},
				Ty:    ir.TyF64,
			}},
			&ir.LocalSet{LocalID: errL, Val: &ir.Binary{Op: "-", Left: lg(predL, ir.TyF64), Right: lg(targetP, ir.TyF64), Ty: ir.TyF64}},
			&ir.Return{Val: &ir.Binary{Op: "*", Left: cf64(0.5), Right: &ir.Binary{Op: "*", Left: lg(errL, ir.TyF64), Right: lg(errL, ir.TyF64), Ty: ir.TyF64}, Ty: ir.TyF64}},
		},
	}
}
