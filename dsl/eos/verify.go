package eos

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// BudgetOptions overrides or supplies VRAM and KV-cache caps during static proof.
type BudgetOptions struct {
	MaxVRAMBytes int64
	MaxKVBytes   int64
	KVFormat     string // "q4" (default), "f16", "bf16", "f32"
	MaxContext   int64  // token horizon for KV-cache sizing (default 4096)
	NumExperts   int64  // optional MoE expert count override
	TopK         int64  // optional MoE top_k override
}

// VerifyOptions configures `VerifyGraph` (shape, quantization, VRAM, and Lean 4 export).
type VerifyOptions struct {
	Budget      BudgetOptions
	EmitLeanDir string
	Namespace   string
}

// MemoryEntry breaks down resident weight or state bytes for one tensor declaration.
type MemoryEntry struct {
	Name      string `json:"name"`
	DType     string `json:"dtype"`
	Shape     string `json:"shape"`
	Elements  int64  `json:"elements"`
	Bytes     int64  `json:"bytes"`
	Count     int64  `json:"count"`
	Trainable bool   `json:"trainable,omitempty"`
}

// MemoryReport summarizes exact static resident weights, KV-cache bytes/token,
// and transient FrameGraph peak VRAM before loading any weights.
type MemoryReport struct {
	ProgramName         string        `json:"program_name"`
	Weights             []MemoryEntry `json:"weights"`
	WeightBytes         int64         `json:"weight_bytes"`
	KVBytesPerToken     int64         `json:"kv_bytes_per_token"`
	MaxContext          int64         `json:"max_context"`
	KVCacheBytes        int64         `json:"kv_cache_bytes"`
	TransientPeakBytes  int64         `json:"transient_peak_bytes"`
	SavedTransientBytes int64         `json:"saved_transient_bytes"`
	TotalBytes          int64         `json:"total_bytes"`
	BudgetVRAMBytes     int64         `json:"budget_vram_bytes,omitempty"`
	BudgetKVBytes       int64         `json:"budget_kv_bytes,omitempty"`
	WithinBudget        bool          `json:"within_budget"`
	Violations          []string      `json:"violations,omitempty"`
}

// ShapeCheck records one symbolic shape, quantization alignment, or MoE/KV invariant.
type ShapeCheck struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // "quant_group" | "matmul_dim" | "moe_topk" | "kv_bounds" | "vram_budget" | "wire_block"
	Subject string `json:"subject"`
	Formula string `json:"formula"`
	OK      bool   `json:"ok"`
	Reason  string `json:"reason,omitempty"`
}

// ProofReport bundles static shape checks, VRAM budget proof, and Lean 4 theorem module.
type ProofReport struct {
	ProgramName      string       `json:"program_name"`
	OK               bool         `json:"ok"`
	Memory           MemoryReport `json:"memory"`
	Shapes           []ShapeCheck `json:"shapes"`
	LeanSource       string       `json:"-"`
	LeanPath         string       `json:"lean_path,omitempty"`
	LeanSHA256       string       `json:"lean_sha256"`
	LeanTheoremCount int          `json:"lean_theorem_count"`
}

// BytesForElements returns exact packed storage bytes for `elems` of Eos dtype `dt`.
func BytesForElements(dt string, elems int64) int64 {
	if elems <= 0 {
		return 0
	}
	low := strings.ToLower(strings.TrimSpace(dt))
	switch {
	case low == "q1":
		// 1-bit + 1 fp16 scale per 64 weights
		return ((elems + 63) / 64) * 10
	case low == "q4" || low == "q4row":
		// Q4 group-32: 18 B per 32 weights (u16 f16 scale + 16 B nibbles)
		return ((elems + 31) / 32) * int64(Q4BlockBytes)
	case low == "q8" || low == "q8_0":
		// Q8_0 group-32: 36 B per 32 weights (f32 scale + 32 B i8)
		return ((elems + 31) / 32) * int64(Q8BlockBytes)
	case strings.HasPrefix(low, "tq3"):
		// TQ3 group-128: 50 B per 128 weights (u16 f16 scale + 48 B 3-bit packed)
		return ((elems + 127) / 128) * int64(TQ3G128BlkBytes)
	case low == "bf16" || low == "f16" || low == "tensor":
		return elems * 2
	case low == "f32" || low == "i32" || low == "u32":
		return elems * 4
	case low == "f64" || low == "i64" || low == "u64":
		return elems * 8
	default:
		return elems * 2
	}
}

func quantGroupSize(dt string) int64 {
	low := strings.ToLower(strings.TrimSpace(dt))
	switch {
	case low == "q4" || low == "q4row" || low == "q8" || low == "q8_0":
		return 32
	case strings.HasPrefix(low, "tq3"):
		return 128
	default:
		return 0
	}
}

func resolveDims(prog *Program, overrides map[string]int64) map[string]int64 {
	dims := map[string]int64{
		"N": 1024, "D": 256, "E": 8, "H": 512, "F": 1024,
		"V": 4096, "T": 16, "B": 1, "Q": 1, "Tq": 16, "Td": 16,
		"top_k": 2, "layers": 2, "heads": 4, "kv": 2,
	}
	if prog != nil {
		for _, cfg := range prog.Configs {
			for _, f := range cfg.Fields {
				if v, ok := evalIntConst(f.Default, dims); ok {
					dims[cfg.Name+"."+f.Name] = v
					dims[f.Name] = v
				}
			}
		}
		for _, c := range prog.Consts {
			if v, ok := evalIntConst(c.Value, dims); ok {
				dims[c.Name] = v
			}
		}
	}
	for k, v := range overrides {
		dims[k] = v
	}
	return dims
}

func evalIntConst(e Expr, env map[string]int64) (int64, bool) {
	if e == nil {
		return 0, false
	}
	switch x := e.(type) {
	case *IntLitExpr:
		return x.Val, true
	case *FloatLitExpr:
		if math.IsInf(x.Val, 0) || math.IsNaN(x.Val) {
			return 0, false
		}
		return int64(x.Val), true
	case *IdentExpr:
		v, ok := env[x.Name]
		return v, ok
	case *FieldExpr:
		k := FormatExpr(x.Base) + "." + x.Field
		if v, ok := env[k]; ok {
			return v, true
		}
		v, ok := env[x.Field]
		return v, ok
	case *UnaryExpr:
		v, ok := evalIntConst(x.Operand, env)
		if !ok {
			return 0, false
		}
		if x.Op == "-" {
			return -v, true
		}
		return v, true
	case *BinaryExpr:
		l, okL := evalIntConst(x.Left, env)
		r, okR := evalIntConst(x.Right, env)
		if !okL || !okR {
			return 0, false
		}
		switch x.Op {
		case "+":
			return l + r, true
		case "-":
			return l - r, true
		case "*":
			return l * r, true
		case "/":
			if r == 0 {
				return 0, false
			}
			return l / r, true
		case "%":
			if r == 0 {
				return 0, false
			}
			return l % r, true
		}
	}
	return 0, false
}

func extractBudgetAttr(prog *Program) (vramCap, kvCap int64) {
	if prog == nil {
		return 0, 0
	}
	check := func(attrs []Attr) {
		if b, ok := HasAttr(attrs, "budget"); ok {
			if raw, okV := b.KV["vram"]; okV {
				if n, okN := ParseByteSize(raw); okN {
					vramCap = n
				}
			}
			if raw, okK := b.KV["kv_cache"]; okK {
				if n, okN := ParseByteSize(raw); okN {
					kvCap = n
				}
			}
		}
	}
	check(prog.Attrs)
	for _, pipe := range prog.Pipelines {
		check(pipe.Attrs)
	}
	return vramCap, kvCap
}

// EstimateMemory computes exact static resident weights, KV-cache bytes/token,
// and transient FrameGraph peak VRAM, enforcing `@budget(vram=..., kv_cache=...)`.
func EstimateMemory(prog *Program, dimOverrides map[string]int64, opts ...BudgetOptions) (*MemoryReport, error) {
	if prog == nil {
		return nil, fmt.Errorf("eos: nil program")
	}
	var opt BudgetOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	dims := resolveDims(prog, dimOverrides)

	maxCtx := opt.MaxContext
	if maxCtx <= 0 {
		maxCtx = 4096
	}
	kvFmt := strings.ToLower(strings.TrimSpace(opt.KVFormat))
	if kvFmt == "" {
		kvFmt = "q4"
	}

	attrVRAM, attrKV := extractBudgetAttr(prog)
	budgetVRAM := opt.MaxVRAMBytes
	if budgetVRAM == 0 {
		budgetVRAM = attrVRAM
	}
	budgetKV := opt.MaxKVBytes
	if budgetKV == 0 {
		budgetKV = attrKV
	}

	rep := &MemoryReport{
		ProgramName:     prog.Name,
		MaxContext:      maxCtx,
		BudgetVRAMBytes: budgetVRAM,
		BudgetKVBytes:   budgetKV,
		WithinBudget:    true,
	}

	for _, p := range prog.Params {
		count := int64(1)
		if p.Range != nil {
			lo, okL := evalIntConst(p.Range.Low, dims)
			hi, okH := evalIntConst(p.Range.High, dims)
			if okL && okH && hi > lo {
				count = hi - lo
			}
		}
		elems := int64(1)
		for _, dExpr := range p.Type.Shape {
			if v, ok := evalIntConst(dExpr, dims); ok && v > 0 {
				elems *= v
			}
		}
		b := BytesForElements(p.Type.DType, elems) * count
		rep.Weights = append(rep.Weights, MemoryEntry{
			Name:      p.Name,
			DType:     p.Type.DType,
			Shape:     p.Type.String(),
			Elements:  elems,
			Bytes:     b,
			Count:     count,
			Trainable: p.Trainable,
		})
		rep.WeightBytes += b
	}

	// KV-cache bytes per token from `state` `append` declarations.
	for _, st := range prog.States {
		if st.Kind != "append" {
			continue
		}
		count := int64(1)
		if st.Range != nil {
			lo, okL := evalIntConst(st.Range.Low, dims)
			hi, okH := evalIntConst(st.Range.High, dims)
			if okL && okH && hi > lo {
				count = hi - lo
			}
		}
		elems := int64(1)
		for _, dExpr := range st.Type.Shape {
			if v, ok := evalIntConst(dExpr, dims); ok && v > 0 {
				elems *= v
			}
		}
		rep.KVBytesPerToken += BytesForElements(kvFmt, elems) * count
	}
	rep.KVCacheBytes = rep.KVBytesPerToken * maxCtx

	// Transient activation VRAM estimate from FrameGraph aliasing.
	_, spec, err := Lower(prog, LowerOptions{Dims: dimOverrides})
	if err == nil && spec.FrameGraph != nil {
		rep.TransientPeakBytes = int64(spec.FrameGraph.AliasedBytes)
		rep.SavedTransientBytes = int64(spec.FrameGraph.SavedBytes)
	}

	rep.TotalBytes = rep.WeightBytes + rep.KVCacheBytes + rep.TransientPeakBytes
	if budgetKV > 0 && rep.KVCacheBytes > budgetKV {
		rep.WithinBudget = false
		rep.Violations = append(rep.Violations, fmt.Sprintf("kv_cache %d B exceeds budget %d B", rep.KVCacheBytes, budgetKV))
	}
	if budgetVRAM > 0 && rep.TotalBytes > budgetVRAM {
		rep.WithinBudget = false
		rep.Violations = append(rep.Violations, fmt.Sprintf("total VRAM %d B (weights=%d kv=%d transient=%d) exceeds budget %d B",
			rep.TotalBytes, rep.WeightBytes, rep.KVCacheBytes, rep.TransientPeakBytes, budgetVRAM))
	}

	return rep, nil
}

// VerifyGraph runs symbolic shape checking, quantization group alignment (`% 32` / `% 128`),
// MoE `top_k <= num_experts`, KV-cache & VRAM budget proofs, and emits a Lean 4 `.lean`
// theorem module sealing every verified invariant.
func VerifyGraph(prog *Program, dimOverrides map[string]int64, opts ...VerifyOptions) (*ProofReport, error) {
	if prog == nil {
		return nil, fmt.Errorf("eos: nil program")
	}
	var opt VerifyOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	dims := resolveDims(prog, dimOverrides)
	mem, err := EstimateMemory(prog, dimOverrides, opt.Budget)
	if err != nil {
		return nil, err
	}
	_, spec, err := Lower(prog, LowerOptions{Dims: dimOverrides})
	if err != nil {
		return nil, err
	}

	var shapes []ShapeCheck
	seq := 0
	nextID := func(prefix string) string {
		seq++
		return fmt.Sprintf("%s_%03d", prefix, seq)
	}

	// 1. Quantized @wire block exact byte-sum checks.
	shapes = append(shapes,
		ShapeCheck{ID: nextID("wire"), Kind: "wire_block", Subject: "Q4Block", Formula: "2 + 16 = 18", OK: Q4BlockBytes == 18},
		ShapeCheck{ID: nextID("wire"), Kind: "wire_block", Subject: "Q8_0Block", Formula: "4 + 32 = 36", OK: Q8BlockBytes == 36},
		ShapeCheck{ID: nextID("wire"), Kind: "wire_block", Subject: "TQ3G128Block", Formula: "2 + 48 = 50", OK: TQ3G128BlkBytes == 50},
	)

	// 2. Quantization group alignment checks on every quantized param & pipeline input.
	checkQuant := func(subject string, tt TensorType) {
		grp := quantGroupSize(tt.DType)
		if grp == 0 || len(tt.Shape) == 0 {
			return
		}
		lastDim := tt.Shape[len(tt.Shape)-1]
		val, ok := evalIntConst(lastDim, dims)
		if !ok {
			return
		}
		aligned := val > 0 && val%grp == 0
		reason := ""
		if !aligned {
			reason = fmt.Sprintf("last dim %s=%d is not a positive multiple of %s group size %d", FormatExpr(lastDim), val, tt.DType, grp)
		}
		shapes = append(shapes, ShapeCheck{
			ID:      nextID("qgrp"),
			Kind:    "quant_group",
			Subject: subject,
			Formula: fmt.Sprintf("%d %% %d = 0", val, grp),
			OK:      aligned,
			Reason:  reason,
		})
	}
	for _, p := range prog.Params {
		checkQuant("param:"+p.Name, p.Type)
	}
	for _, pipe := range prog.Pipelines {
		for _, pp := range pipe.Params {
			checkQuant(pipe.Name+"."+pp.Name, pp.Type)
		}
	}

	// 3. Symbolic inner matmul dimension check (when 2D param shapes are statically known).
	paramShapes := make(map[string][]int64)
	for _, p := range prog.Params {
		var s []int64
		allOK := true
		for _, dExpr := range p.Type.Shape {
			v, ok := evalIntConst(dExpr, dims)
			if !ok {
				allOK = false
				break
			}
			s = append(s, v)
		}
		if allOK && len(s) > 0 {
			paramShapes[p.Name] = s
		}
	}
	for _, pipe := range prog.Pipelines {
		for _, pp := range pipe.Params {
			var s []int64
			allOK := true
			for _, dExpr := range pp.Type.Shape {
				v, ok := evalIntConst(dExpr, dims)
				if !ok {
					allOK = false
					break
				}
				s = append(s, v)
			}
			if allOK && len(s) > 0 {
				paramShapes[pp.Name] = s
			}
		}
		for _, op := range spec.Ops {
			if (op.Kind == "matmul" || op.Kind == "cosine") && len(op.Inputs) >= 2 {
				sa, okA := paramShapes[op.Inputs[0]]
				sb, okB := paramShapes[op.Inputs[1]]
				if okA && okB && len(sa) >= 1 && len(sb) >= 1 {
					innerA := sa[len(sa)-1]
					innerB := sb[len(sb)-1]
					if op.Kind == "matmul" && len(sb) == 2 {
						// Standard matmul(A[..., K], B[K, N]) or transposed RHS B[N, K].
						if sa[len(sa)-1] != sb[0] && sa[len(sa)-1] != sb[1] {
							shapes = append(shapes, ShapeCheck{
								ID:      nextID("mm"),
								Kind:    "matmul_dim",
								Subject: op.Name,
								Formula: fmt.Sprintf("%d = %d", innerA, sb[0]),
								OK:      false,
								Reason:  fmt.Sprintf("matmul inner dimension mismatch: %s=%v vs %s=%v", op.Inputs[0], sa, op.Inputs[1], sb),
							})
						} else {
							matchDim := sb[0]
							if innerA == sb[1] {
								matchDim = sb[1]
							}
							shapes = append(shapes, ShapeCheck{
								ID:      nextID("mm"),
								Kind:    "matmul_dim",
								Subject: op.Name,
								Formula: fmt.Sprintf("%d = %d", innerA, matchDim),
								OK:      true,
							})
						}
					} else {
						eq := innerA == innerB
						reason := ""
						if !eq {
							reason = fmt.Sprintf("cosine inner dimension mismatch: %s=%d vs %s=%d", op.Inputs[0], innerA, op.Inputs[1], innerB)
						}
						shapes = append(shapes, ShapeCheck{
							ID:      nextID("cos"),
							Kind:    "matmul_dim",
							Subject: op.Name,
							Formula: fmt.Sprintf("%d = %d", innerA, innerB),
							OK:      eq,
							Reason:  reason,
						})
					}
				}
			}
		}
	}

	// 4. MoE `top_k <= num_experts` check.
	numExp := opt.Budget.NumExperts
	if numExp == 0 {
		if v, ok := dims["n_experts"]; ok {
			numExp = v
		} else if _, hasOv := dimOverrides["E"]; hasOv && dimOverrides["E"] > 0 {
			numExp = dimOverrides["E"]
		} else if v, ok := dims["E"]; ok && spec.HasMoE {
			numExp = v
		}
	}
	topK := opt.Budget.TopK
	if topK == 0 {
		if _, hasOv := dimOverrides["top_k"]; hasOv && dimOverrides["top_k"] > 0 {
			topK = dimOverrides["top_k"]
		} else if v, ok := dims["top_k"]; ok && (spec.HasMoE || numExp > 0) {
			topK = v
		}
	}
	if numExp > 0 && topK > 0 {
		ok := topK >= 1 && topK <= numExp
		reason := ""
		if !ok {
			reason = fmt.Sprintf("MoE top_k=%d exceeds num_experts=%d", topK, numExp)
		}
		shapes = append(shapes, ShapeCheck{
			ID:      nextID("moe"),
			Kind:    "moe_topk",
			Subject: "moe_router",
			Formula: fmt.Sprintf("1 <= %d /\\ %d <= %d", topK, topK, numExp),
			OK:      ok,
			Reason:  reason,
		})
	}

	// 5. KV-cache bounds & VRAM budget checks.
	if mem.BudgetKVBytes > 0 {
		ok := mem.KVCacheBytes <= mem.BudgetKVBytes
		shapes = append(shapes, ShapeCheck{
			ID:      nextID("kv"),
			Kind:    "kv_bounds",
			Subject: "kv_cache",
			Formula: fmt.Sprintf("%d <= %d", mem.KVCacheBytes, mem.BudgetKVBytes),
			OK:      ok,
			Reason:  strings.Join(mem.Violations, "; "),
		})
	}
	if mem.BudgetVRAMBytes > 0 {
		ok := mem.TotalBytes <= mem.BudgetVRAMBytes
		shapes = append(shapes, ShapeCheck{
			ID:      nextID("vram"),
			Kind:    "vram_budget",
			Subject: "vram_total",
			Formula: fmt.Sprintf("%d <= %d", mem.TotalBytes, mem.BudgetVRAMBytes),
			OK:      ok,
			Reason:  strings.Join(mem.Violations, "; "),
		})
	}

	allOK := mem.WithinBudget
	for _, sc := range shapes {
		if !sc.OK {
			allOK = false
		}
	}

	ns := opt.Namespace
	if ns == "" {
		ns = sanitizeLeanNS(prog.Name)
	}
	leanSrc, thmCount := EmitEOSLean(prog, spec, mem, shapes, ns)
	lSum := sha256.Sum256([]byte(leanSrc))

	out := &ProofReport{
		ProgramName:      prog.Name,
		OK:               allOK,
		Memory:           *mem,
		Shapes:           shapes,
		LeanSource:       leanSrc,
		LeanSHA256:       hex.EncodeToString(lSum[:]),
		LeanTheoremCount: thmCount,
	}
	if opt.EmitLeanDir != "" {
		if err := os.MkdirAll(opt.EmitLeanDir, 0o755); err != nil {
			return nil, err
		}
		p := filepath.Join(opt.EmitLeanDir, sanitizeIdent(prog.Name)+"_eos.lean")
		if err := os.WriteFile(p, []byte(leanSrc), 0o644); err != nil {
			return nil, err
		}
		out.LeanPath = p
	}
	return out, nil
}

func sanitizeLeanNS(s string) string {
	raw := sanitizeIdent(s)
	if raw == "" {
		return "EosVerify"
	}
	if raw[0] >= 'a' && raw[0] <= 'z' {
		return strings.ToUpper(raw[:1]) + raw[1:]
	}
	if raw[0] >= '0' && raw[0] <= '9' {
		return "Eos_" + raw
	}
	return raw
}

// EmitEOSLean generates a clean Lean 4 `.lean` proof module sealing Eos quantized
// `@wire` block sizes, dimension group alignment, MoE `top_k` bounds, and VRAM budgets.
func EmitEOSLean(prog *Program, spec *GraphSpec, mem *MemoryReport, shapes []ShapeCheck, namespace string) (string, int) {
	ns := sanitizeLeanNS(namespace)
	var sb strings.Builder
	thmCount := 0

	sb.WriteString("/-!\n")
	fmt.Fprintf(&sb, "Eos-over-Kuda Lean 4 Tensor Shape, Quantization & VRAM Conservation Proofs for `%s`.\n", prog.Name)
	fmt.Fprintf(&sb, "Weights: %d B | KV-Cache: %d B | Transient Peak: %d B | Total: %d B | Within Budget: %t.\n",
		mem.WeightBytes, mem.KVCacheBytes, mem.TransientPeakBytes, mem.TotalBytes, mem.WithinBudget)
	sb.WriteString("-/\n\n")
	fmt.Fprintf(&sb, "namespace %s\n\n", ns)

	sb.WriteString("structure Q4Block where\n  scale_f16 : Nat\n  qs_bytes : Nat\n\n")
	sb.WriteString("structure Q8_0Block where\n  scale_f32 : Nat\n  qs_bytes : Nat\n\n")
	sb.WriteString("structure TQ3G128Block where\n  scale_f16 : Nat\n  qs_bytes : Nat\n\n")

	sb.WriteString("theorem q4_block_bytes : 2 + 16 = 18 := by decide\n")
	sb.WriteString("theorem q8_block_bytes : 4 + 32 = 36 := by decide\n")
	sb.WriteString("theorem tq3g128_block_bytes : 2 + 48 = 50 := by decide\n\n")
	thmCount += 3

	// Emit generic symbolic group alignment & MoE conservation lemmas.
	sb.WriteString("theorem q4_group32_aligned (g : Nat) : (g * 32) % 32 = 0 := by omega\n")
	sb.WriteString("theorem tq3_group128_aligned (g : Nat) : (g * 128) % 128 = 0 := by omega\n")
	sb.WriteString("theorem moe_topk_safe (k e : Nat) (h1 : 1 <= k) (h2 : k <= e) : k != 0 /\\ k <= e := by omega\n")
	sb.WriteString("theorem memory_conservation (w kv t b : Nat) (h : w + kv + t <= b) : w <= b /\\ w + kv <= b := by omega\n\n")
	thmCount += 4

	// Emit concrete theorems for every verified shape & budget obligation!
	keys := sortedKeys(map[string]int64{})
	_ = keys
	for _, sc := range shapes {
		if sc.Kind == "wire_block" {
			continue
		}
		tName := sanitizeIdent(sc.Kind+"_"+sc.Subject+"_"+sc.ID)
		if sc.OK {
			tactic := "omega"
			if strings.Contains(sc.Formula, "%") {
				tactic = "decide"
			}
			fmt.Fprintf(&sb, "/-- [%s] %s --/\n", sc.Kind, sc.Subject)
			fmt.Fprintf(&sb, "theorem %s : %s := by %s\n\n", tName, sc.Formula, tactic)
			thmCount++
		} else {
			fmt.Fprintf(&sb, "-- VIOLATION [%s] %s: %s -- %s\n", sc.Kind, sc.Subject, sc.Formula, sc.Reason)
			fmt.Fprintf(&sb, "axiom violation_%s : False\n\n", tName)
		}
	}

	if mem.WithinBudget {
		capVal := mem.BudgetVRAMBytes
		if capVal == 0 {
			capVal = mem.TotalBytes
		}
		fmt.Fprintf(&sb, "/-- Total static memory fits within declared budget. -/\n")
		fmt.Fprintf(&sb, "theorem vram_within_budget : %d + %d + %d <= %d := by omega\n\n",
			mem.WeightBytes, mem.KVCacheBytes, mem.TransientPeakBytes, capVal)
		thmCount++
	}
	if spec != nil && spec.FrameGraph != nil && spec.FrameGraph.SavedBytes > 0 {
		fmt.Fprintf(&sb, "/-- FrameGraph buffer aliasing strictly reduces transient peak VRAM. -/\n")
		fmt.Fprintf(&sb, "theorem framegraph_aliasing_saves : %d <= %d := by omega\n\n",
			spec.FrameGraph.AliasedBytes, spec.FrameGraph.UnaliasedBytes)
		thmCount++
	}

	fmt.Fprintf(&sb, "end %s\n", ns)
	return sb.String(), thmCount
}
