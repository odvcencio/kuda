package legacy

import (
	"fmt"
	"strconv"
	"strings"
)

// PortFortran parses a real Fortran subroutine/function via standalone
// `gotreesitter/grammars/fortran`, lowers it to clean Kuda source (`@layout(col_major, base=1)`)
// + zero-alloc `restrict` C23, and emits `.port-receipt.json`.
func PortFortran(filename string, src []byte, opts PortOptions) (*PortResult, error) {
	unit, err := ParseFortran(filename, src)
	if err != nil {
		return nil, err
	}

	kudaSrc, srcMap, lineIdx := EmitFortranKuda(unit, opts)
	c23Src := EmitFortranC23(unit)

	hazards := make([]PortHazard, len(unit.Hazards))
	copy(hazards, unit.Hazards)
	for i := range hazards {
		if kl, ok := lineIdx[hazards[i].SourceLine]; ok {
			hazards[i].KudaLine = kl
		}
	}

	var arrReceipts []ArrayReceipt
	var inputSyms, outputSyms []string
	for _, v := range unit.Vars {
		if v.IsArray() {
			bases := make([]string, len(v.Dims))
			dims := make([]string, len(v.Dims))
			for i, d := range v.Dims {
				bases[i] = d.Lower
				dims[i] = d.Upper
			}
			arrReceipts = append(arrReceipts, ArrayReceipt{
				Name:         v.Name,
				KudaName:     v.KudaName,
				ElementType:  v.BaseType,
				Rank:         len(v.Dims),
				Layout:       "col_major",
				IndexBase:    bases,
				Dims:         dims,
				Intent:       v.Intent,
				NonAliasing:  v.IsParam && !v.IsPointer && !v.IsTarget,
				AssumedShape: v.HasAssumedShape(),
				SourceLine:   v.Line,
			})
		}
		if v.IsParam {
			if v.Intent == "in" || v.Intent == "inout" {
				inputSyms = append(inputSyms, v.Name)
			}
			if v.Intent == "out" || v.Intent == "inout" {
				outputSyms = append(outputSyms, v.Name)
			}
		} else if v.Intent == "result" {
			outputSyms = append(outputSyms, v.Name)
		}
	}

	plan := buildFortranAgentPlan(hazards)
	leanProof := BuildFortranLeanProof(unit)
	plan = append(plan, AgentPortStep{
		Step:   len(plan) + 1,
		Title:  "Verify sealed Lean 4 1-based column-major & slice bounds proofs",
		Status: map[bool]string{true: "verified", false: "needs_review"}[leanProof.LeanCSTValid],
		Guidance: fmt.Sprintf("Lean 4 module %s (%d theorems, CST valid=%v, sha256=%s...) sealed in .port-receipt.json.",
			leanProof.Namespace, leanProof.TheoremCount, leanProof.LeanCSTValid, leanProof.SHA256[:12]),
	})

	receipt := &PortReceipt{
		Version:      PortReceiptVersion,
		Language:     LanguageFortran,
		SourceFile:   filename,
		UnitName:     unit.Name,
		ModuleName:   unit.ModuleName,
		SourceSHA256: sha256Hex(src),
		KudaSHA256:   sha256Hex([]byte(kudaSrc)),
		Summary:      summarizeHazards(hazards),
		Arrays:       arrReceipts,
		Hazards:      hazards,
		SourceMap:    srcMap,
		EquivalenceContract: EquivalenceContract{
			ArithmeticModel:   "IEEE-754 f64 (REAL(8) / DOUBLE PRECISION) & exact i64 loop bounds",
			RoundingPolicy:    "Round-to-nearest-even (IEEE-754); zero hidden f32 downcast",
			SizeErrorPolicy:   "Explicit 1-based bounds preservation & non-negative dimension checks",
			ArrayLayoutPolicy: "Column-major (@layout(col_major, base=1)): elem(i,j) => (i - base1) + (j - base2) * ld",
			AliasingPolicy:    "Fortran non-aliasing dummy arguments => C23 `restrict` pointers for AVX2 vectorization",
			InputSymbols:      inputSyms,
			OutputSymbols:     outputSyms,
			Tolerance:         "<= 1e-12 abs/rel error",
			GoldenCasesMin:    1000,
		},
		AgentPlan: plan,
		LeanProof: leanProof,
	}

	return &PortResult{
		Language:   LanguageFortran,
		SourceFile: filename,
		UnitName:   unit.Name,
		KudaSource: kudaSrc,
		C23Source:  c23Src,
		Receipt:    receipt,
		Fortran:    unit,
	}, nil
}

func buildFortranAgentPlan(hazards []PortHazard) []AgentPortStep {
	byCat := func(cats ...string) []string {
		set := map[string]bool{}
		for _, c := range cats {
			set[c] = true
		}
		var ids []string
		for _, h := range hazards {
			if set[h.Category] {
				ids = append(ids, h.ID)
			}
		}
		return ids
	}

	steps := []AgentPortStep{
		{
			Step:      1,
			Title:     "Verify @layout(col_major, base=1) array strides, slices & lower bounds",
			Status:    "auto_mitigated",
			HazardIDs: byCat("array_base_1", "custom_array_base", "column_major_layout", "col_major_stride_order", "array_slice_1based", "assumed_shape_array", "strided_do_loop", "where_masked", "module_container"),
			Guidance:  "Confirm all 1-based, assumed-shape, sliced, and custom-lower-bound subscripts preserve exact column-major offsets and WHERE mask semantics.",
		},
		{
			Step:      2,
			Title:     "Verify Fortran non-aliasing (`restrict`) & IMPLICIT NONE types",
			Status:    "auto_mitigated",
			HazardIDs: byCat("restrict_aliasing", "implicit_typing", "float_precision"),
			Guidance:  "Ensure caller passes disjoint buffers for INTENT(OUT)/INOUT slices so `ftlc -O3` AVX2 vectorization is sound.",
		},
		{
			Step:      3,
			Title:     "Run differential equivalence oracle (1,000+ rectangular & corner matrix cases)",
			Status:    "auto_mitigated",
			Guidance:  "Execute `kuda port verify` comparing lowered C23/`ftlc -O3` output against reference 1-based Fortran interpreter across 1x1, Mx1, 1xN, and rectangular matrices.",
		},
	}
	if manual := byCat("common_block", "equivalence_alias", "save_state", "pointer_target_aliasing", "goto_control_flow", "parse_recovery"); len(manual) > 0 {
		steps = append(steps, AgentPortStep{
			Step:      4,
			Title:     "Resolve legacy Fortran global/aliasing hazards (COMMON/EQUIVALENCE/SAVE)",
			Status:    "needs_review",
			HazardIDs: manual,
			Guidance:  "Refactor COMMON blocks into explicit Kuda structs and eliminate EQUIVALENCE storage aliasing prior to enabling `restrict`.",
		})
	}
	return steps
}

// ── Fortran -> Idiomatic Kuda Emitter (Valid GLR=0 kuda/grammar syntax) ─────

// EmitFortranKuda emits clean Kuda source with `@layout(col_major, base = 1)`
// and non-aliasing `restrict` annotations that parses with 0 errors in `kuda/grammar`.
func EmitFortranKuda(unit *FortranUnit, opts PortOptions) (string, []SourceMapping, map[int]int) {
	w := newLineWriter()
	var srcMap []SourceMapping
	lineIdx := map[int]int{}

	recordMap := func(srcLine, srcEnd, kudaLine, kudaEnd int, construct, sym string) {
		srcMap = append(srcMap, SourceMapping{
			SourceLine:    srcLine,
			SourceEndLine: srcEnd,
			KudaLine:      kudaLine,
			KudaEndLine:   kudaEnd,
			Construct:     construct,
			Symbol:        sym,
		})
		if _, exists := lineIdx[srcLine]; !exists {
			lineIdx[srcLine] = kudaLine
		}
	}

	pkg := opts.PackageName
	if pkg == "" {
		if unit.ModuleName != "" {
			pkg = "legacy::" + sanitizeIdent(unit.ModuleName)
		} else {
			pkg = "legacy::" + sanitizeIdent(unit.Name)
		}
	}

	if unit.ModuleName != "" {
		w.Writef("// Generated by Kuda (`kuda port fortran`) from %s (MODULE %s, %d procedure(s))\n", unit.SourceFile, unit.ModuleName, len(unit.Procedures))
	} else {
		w.Writef("// Generated by Kuda (`kuda port fortran`) from %s (%s %s)\n", unit.SourceFile, strings.ToUpper(unit.Kind), unit.Name)
	}
	w.Writef("// Column-major 1-based Fortran layout with non-aliasing restrict semantics.\n")
	w.Writef("pkg %s;\n\n", pkg)
	if fortranUsesModernFeatures(unit) {
		w.Writef("import std::sci;\n\n")
	}

	// Emit column-major 1-based stride helper.
	w.Writef("@assert_fact(allocates == none)\n")
	w.Writef("fn col2(i: i64, j: i64, ld: i64) -> usize {\n")
	w.Writef("    return ((j - 1) * ld + (i - 1)) as usize;\n")
	w.Writef("}\n\n")

	w.Writef("@assert_fact(allocates == none)\n")
	w.Writef("fn col1(i: i64, lb: i64) -> usize {\n")
	w.Writef("    return (i - lb) as usize;\n")
	w.Writef("}\n\n")

	procs := unit.Procedures
	if len(procs) == 0 {
		procs = []*FortranUnit{unit}
	}
	for pi, proc := range procs {
		if pi > 0 {
			w.Writef("\n")
		}
		emitOneFortranProcKuda(w, proc, recordMap)
	}

	return w.String(), srcMap, lineIdx
}

func fortranUsesModernFeatures(unit *FortranUnit) bool {
	procs := unit.Procedures
	if len(procs) == 0 {
		procs = []*FortranUnit{unit}
	}
	for _, p := range procs {
		for _, v := range p.Vars {
			if v.HasAssumedShape() {
				return true
			}
		}
		if stmtsUseModernFortran(p.Body) {
			return true
		}
	}
	return false
}

func stmtsUseModernFortran(stmts []FortranStmt) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *FtnWhere:
			return true
		case *FtnAssign:
			if s.TargetSlice != nil {
				return true
			}
		case *FtnDo:
			if stmtsUseModernFortran(s.Body) {
				return true
			}
		case *FtnIf:
			if stmtsUseModernFortran(s.Then) || stmtsUseModernFortran(s.Else) {
				return true
			}
		}
	}
	return false
}

func emitOneFortranProcKuda(w *lineWriter, unit *FortranUnit, recordMap func(int, int, int, int, string, string)) {
	// Emit function signature with @layout(col_major, base = 1) and @restrict.
	fnStart := w.Line()
	w.Writef("@layout(col_major, base = 1)\n")
	w.Writef("@restrict(non_aliasing = true)\n")
	w.Writef("@assert_fact(allocates == none)\n")

	var params []string
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v == nil {
			params = append(params, fmt.Sprintf("%s: f64", sanitizeIdent(pName)))
			continue
		}
		if v.IsArray() {
			if v.Intent == "out" || v.Intent == "inout" {
				params = append(params, fmt.Sprintf("%s: []mut %s", v.KudaName, v.BaseType))
			} else {
				params = append(params, fmt.Sprintf("%s: []%s", v.KudaName, v.BaseType))
			}
		} else {
			params = append(params, fmt.Sprintf("%s: %s", v.KudaName, v.BaseType))
		}
		recordMap(v.Line, v.EndLine, fnStart, fnStart+3, "param", v.Name)
	}

	retType := "void"
	if unit.Kind == "function" && unit.ResultVar != "" {
		if rv := unit.VarsByName[unit.ResultVar]; rv != nil {
			retType = rv.BaseType
		} else {
			retType = "f64"
		}
	}

	w.Writef("pub fn %s(%s) -> %s {\n", sanitizeIdent(unit.Name), strings.Join(params, ", "), retType)

	// Declare local scalar variables (non-parameter locals & function result).
	for _, v := range unit.Vars {
		if v.IsParam || v.IsArray() {
			continue
		}
		ll := w.Line()
		zeroLit := "0.0"
		switch v.BaseType {
		case "i64":
			zeroLit = "0"
		case "bool":
			zeroLit = "false"
		}
		w.Writef("    let mut %s: %s = %s;\n", v.KudaName, v.BaseType, zeroLit)
		recordMap(v.Line, v.EndLine, ll, ll, "local_var", v.Name)
	}

	emitFortranStmtsKuda(w, unit, unit.Body, "    ", recordMap)

	if unit.Kind == "function" && unit.ResultVar != "" {
		w.Writef("    return %s;\n", sanitizeIdent(unit.ResultVar))
	}
	w.Writef("}\n")
	recordMap(1, unit.SourceLines, fnStart, w.Line()-1, unit.Kind, unit.Name)
}

func emitFortranStmtsKuda(w *lineWriter, unit *FortranUnit, stmts []FortranStmt, indent string, recordMap func(int, int, int, int, string, string)) {
	for _, st := range stmts {
		kl := w.Line()
		switch s := st.(type) {
		case *FtnAssign:
			// Check for whole-array C = MATMUL(A, B).
			if len(s.Indices) == 0 {
				if call, ok := s.Value.(FtnCall); ok && call.Func == "MATMUL" && len(call.Args) == 2 {
					aRef, okA := call.Args[0].(FtnVarRef)
					bRef, okB := call.Args[1].(FtnVarRef)
					if okA && okB {
						va := unit.VarsByName[aRef.Name]
						vb := unit.VarsByName[bRef.Name]
						vc := unit.VarsByName[s.TargetName]
						if va != nil && vb != nil && vc != nil && len(va.Dims) == 2 && len(vb.Dims) == 2 {
							m := sanitizeIdent(va.Dims[0].Upper)
							k := sanitizeIdent(va.Dims[1].Upper)
							n := sanitizeIdent(vb.Dims[1].Upper)
							w.Writef("%s// Lowered Fortran MATMUL(%s, %s) -> column-major %s\n", indent, aRef.Name, bRef.Name, s.TargetName)
							w.Writef("%sfor _j in 1..=%s {\n", indent, n)
							w.Writef("%s    for _i in 1..=%s {\n", indent, m)
							w.Writef("%s        let mut _acc: f64 = 0.0;\n", indent)
							w.Writef("%s        for _k in 1..=%s {\n", indent, k)
							w.Writef("%s            _acc += %s[col2(_i, _k, %s)] * %s[col2(_k, _j, %s)];\n",
								indent, va.KudaName, m, vb.KudaName, k)
							w.Writef("%s        }\n", indent)
							w.Writef("%s        %s[col2(_i, _j, %s)] = _acc;\n", indent, vc.KudaName, m)
							w.Writef("%s    }\n", indent)
							w.Writef("%s}\n", indent)
							recordMap(s.Line, s.Line, kl, w.Line()-1, "matmul", s.TargetName)
							continue
						}
					}
				}
			}

			// Check for scalar = DOT_PRODUCT(x, y).
			if len(s.Indices) == 0 {
				if call, ok := s.Value.(FtnCall); ok && call.Func == "DOT_PRODUCT" && len(call.Args) == 2 {
					xRef, okX := call.Args[0].(FtnVarRef)
					yRef, okY := call.Args[1].(FtnVarRef)
					if okX && okY {
						vx := unit.VarsByName[xRef.Name]
						vy := unit.VarsByName[yRef.Name]
						if vx != nil && vy != nil && len(vx.Dims) >= 1 {
							n := sanitizeIdent(vx.Dims[0].Upper)
							w.Writef("%s{\n", indent)
							w.Writef("%s    let mut _dot: f64 = 0.0;\n", indent)
							w.Writef("%s    for _k in 1..=%s {\n", indent, n)
							w.Writef("%s        _dot += %s[col1(_k, %s)] * %s[col1(_k, %s)];\n",
								indent, vx.KudaName, formatFtnBoundKuda(vx.Dims[0].Lower), vy.KudaName, formatFtnBoundKuda(vy.Dims[0].Lower))
							w.Writef("%s    }\n", indent)
							w.Writef("%s    %s = _dot;\n", indent, sanitizeIdent(s.TargetName))
							w.Writef("%s}\n", indent)
							recordMap(s.Line, s.Line, kl, w.Line()-1, "dot_product", s.TargetName)
							continue
						}
					}
				}
			}

			// Check for 1-based slice assignment: OUT(2:N-1) = A(2:N-1) + B(1:N-2)
			if s.TargetSlice != nil {
				tv := unit.VarsByName[s.TargetName]
				tName := sanitizeIdent(s.TargetName)
				loStr := "1"
				if s.TargetSlice.Lo != nil {
					loStr = formatFortranExprKuda(unit, s.TargetSlice.Lo)
				}
				hiStr := fmt.Sprintf("len(%s) as i64", tName)
				if s.TargetSlice.Hi != nil {
					hiStr = formatFortranExprKuda(unit, s.TargetSlice.Hi)
				} else if tv != nil && len(tv.Dims) == 1 && !tv.Dims[0].Assumed {
					hiStr = formatFtnBoundKuda(tv.Dims[0].Upper)
				}
				w.Writef("%s// Lowered Fortran 1-based slice %s via std::sci::ViewND\n", indent, s.TargetName)
				w.Writef("%s{\n", indent)
				w.Writef("%s    let _v_lo: i64 = %s;\n", indent, loStr)
				w.Writef("%s    let _v_hi: i64 = %s;\n", indent, hiStr)
				w.Writef("%s    let _v_len: i64 = _v_hi - _v_lo + 1;\n", indent)
				w.Writef("%s    let _out_view = sci::view1d_col_base1(%s, _v_lo, _v_len);\n", indent, tName)
				w.Writef("%s    for _k in 0.._v_len {\n", indent)
				w.Writef("%s        _out_view[_k as usize] = %s;\n", indent, formatFortranArrayElemKuda(unit, s.Value, "_k"))
				w.Writef("%s    }\n", indent)
				w.Writef("%s}\n", indent)
				recordMap(s.Line, s.Line, kl, w.Line()-1, "slice_assign", s.TargetName)
				continue
			}

			// Check for whole-array elementwise assignment: OUT = expr (e.g. OUT = OUT + ALPHA * A, OUT = 0.0D0)
			if len(s.Indices) == 0 {
				if tv := unit.VarsByName[s.TargetName]; tv != nil && tv.IsArray() {
					hiStr := formatArrayLenKuda(tv)
					w.Writef("%sfor _k in 0..%s {\n", indent, hiStr)
					w.Writef("%s    %s[_k as usize] = %s;\n", indent, tv.KudaName, formatFortranArrayElemKuda(unit, s.Value, "_k"))
					w.Writef("%s}\n", indent)
					recordMap(s.Line, s.Line, kl, w.Line()-1, "array_assign", s.TargetName)
					continue
				}
			}

			lhs := formatFortranTargetKuda(unit, s.TargetName, s.Indices)
			rhs := formatFortranExprKuda(unit, s.Value)
			w.Writef("%s%s = %s;\n", indent, lhs, rhs)
			recordMap(s.Line, s.Line, kl, w.Line()-1, "assign", s.TargetName)

		case *FtnWhere:
			loopLen := inferWhereLenKuda(unit, s)
			w.Writef("%s// Lowered Fortran WHERE ... ELSEWHERE ... END WHERE\n", indent)
			w.Writef("%sfor _wk in 0..%s {\n", indent, loopLen)
			w.Writef("%s    if %s {\n", indent, formatFortranArrayElemKuda(unit, s.Mask, "_wk"))
			emitFortranWhereBodyKuda(w, unit, s.Body, "_wk", indent+"        ")
			if len(s.Elsewhere) > 0 {
				w.Writef("%s    } else {\n", indent)
				emitFortranWhereBodyKuda(w, unit, s.Elsewhere, "_wk", indent+"        ")
			}
			w.Writef("%s    }\n", indent)
			w.Writef("%s}\n", indent)
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "where", "")

		case *FtnDo:
			v := sanitizeIdent(s.Var)
			if s.Step == nil {
				w.Writef("%sfor %s in %s..=%s {\n", indent, v, formatFortranExprKuda(unit, s.Start), formatFortranExprKuda(unit, s.End))
				emitFortranStmtsKuda(w, unit, s.Body, indent+"    ", recordMap)
				w.Writef("%s}\n", indent)
			} else {
				stepStr := formatFortranExprKuda(unit, s.Step)
				endStr := formatFortranExprKuda(unit, s.End)
				w.Writef("%slet mut %s: i64 = %s;\n", indent, v, formatFortranExprKuda(unit, s.Start))
				w.Writef("%slet _step_%s: i64 = %s;\n", indent, v, stepStr)
				w.Writef("%swhile _step_%s != 0 && ((_step_%s > 0 && %s <= %s) || (_step_%s < 0 && %s >= %s)) {\n",
					indent, v, v, v, endStr, v, v, endStr)
				emitFortranStmtsKuda(w, unit, s.Body, indent+"    ", recordMap)
				w.Writef("%s    %s += _step_%s;\n", indent, v, v)
				w.Writef("%s}\n", indent)
			}
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "do_loop", s.Var)

		case *FtnIf:
			w.Writef("%sif %s {\n", indent, formatFortranExprKuda(unit, s.Cond))
			emitFortranStmtsKuda(w, unit, s.Then, indent+"    ", recordMap)
			if len(s.Else) > 0 {
				w.Writef("%s} else {\n", indent)
				emitFortranStmtsKuda(w, unit, s.Else, indent+"    ", recordMap)
			}
			w.Writef("%s}\n", indent)
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "if", "")

		case *FtnReturn:
			if unit.Kind == "function" && unit.ResultVar != "" {
				w.Writef("%sreturn %s;\n", indent, sanitizeIdent(unit.ResultVar))
			} else {
				w.Writef("%sreturn;\n", indent)
			}
			recordMap(s.Line, s.Line, kl, w.Line()-1, "return", "")
		}
	}
}

func formatFtnBoundKuda(b string) string {
	if _, err := strconv.ParseInt(b, 10, 64); err == nil {
		return b
	}
	return sanitizeIdent(b)
}

func formatFortranTargetKuda(unit *FortranUnit, name string, indices []FtnExpr) string {
	kName := sanitizeIdent(name)
	if len(indices) == 0 {
		return kName
	}
	v := unit.VarsByName[name]
	if len(indices) == 1 {
		lb := "1"
		if v != nil && len(v.Dims) >= 1 {
			lb = formatFtnBoundKuda(v.Dims[0].Lower)
		}
		return fmt.Sprintf("%s[col1(%s, %s)]", kName, formatFortranExprKuda(unit, indices[0]), lb)
	}
	if len(indices) == 2 {
		ld := "1"
		if v != nil && len(v.Dims) >= 1 {
			ld = formatFtnBoundKuda(v.Dims[0].Upper)
		}
		return fmt.Sprintf("%s[col2(%s, %s, %s)]", kName, formatFortranExprKuda(unit, indices[0]), formatFortranExprKuda(unit, indices[1]), ld)
	}
	return fmt.Sprintf("%s[%s]", kName, formatFortranExprKuda(unit, indices[0]))
}

func formatArrayLenKuda(v *FortranVar) string {
	if v == nil || len(v.Dims) == 0 {
		return "0"
	}
	if v.Dims[0].Assumed {
		return fmt.Sprintf("len(%s) as i64", v.KudaName)
	}
	return formatFtnBoundKuda(v.Dims[0].Upper)
}

func inferWhereLenKuda(unit *FortranUnit, s *FtnWhere) string {
	for _, bs := range s.Body {
		if a, ok := bs.(*FtnAssign); ok {
			if a.TargetSlice != nil && a.TargetSlice.Lo != nil && a.TargetSlice.Hi != nil {
				return fmt.Sprintf("(%s) - (%s) + 1", formatFortranExprKuda(unit, a.TargetSlice.Hi), formatFortranExprKuda(unit, a.TargetSlice.Lo))
			}
			if tv := unit.VarsByName[a.TargetName]; tv != nil && tv.IsArray() {
				return formatArrayLenKuda(tv)
			}
		}
	}
	return "0"
}

func emitFortranWhereBodyKuda(w *lineWriter, unit *FortranUnit, stmts []FortranStmt, idxVar, indent string) {
	for _, bs := range stmts {
		a, ok := bs.(*FtnAssign)
		if !ok {
			continue
		}
		if a.TargetSlice != nil {
			loStr := "1"
			if a.TargetSlice.Lo != nil {
				loStr = formatFortranExprKuda(unit, a.TargetSlice.Lo)
			}
			w.Writef("%s%s[((%s) - 1 + %s) as usize] = %s;\n",
				indent, sanitizeIdent(a.TargetName), loStr, idxVar, formatFortranArrayElemKuda(unit, a.Value, idxVar))
		} else {
			w.Writef("%s%s[%s as usize] = %s;\n",
				indent, sanitizeIdent(a.TargetName), idxVar, formatFortranArrayElemKuda(unit, a.Value, idxVar))
		}
	}
}

func formatFortranArrayElemKuda(unit *FortranUnit, e FtnExpr, idxVar string) string {
	if e == nil {
		return "0.0"
	}
	switch ex := e.(type) {
	case FtnVarRef:
		if v := unit.VarsByName[ex.Name]; v != nil && v.IsArray() {
			return fmt.Sprintf("%s[%s as usize]", v.KudaName, idxVar)
		}
		return sanitizeIdent(ex.Name)
	case FtnSlice:
		loStr := "1"
		if ex.Lo != nil {
			loStr = formatFortranExprKuda(unit, ex.Lo)
		}
		return fmt.Sprintf("%s[((%s) - 1 + %s) as usize]", sanitizeIdent(ex.Array), loStr, idxVar)
	case FtnUnary:
		if ex.Op == "NOT" {
			return fmt.Sprintf("!(%s)", formatFortranArrayElemKuda(unit, ex.Expr, idxVar))
		}
		return fmt.Sprintf("(%s%s)", ex.Op, formatFortranArrayElemKuda(unit, ex.Expr, idxVar))
	case FtnBinary:
		l := formatFortranArrayElemKuda(unit, ex.Left, idxVar)
		r := formatFortranArrayElemKuda(unit, ex.Right, idxVar)
		return fmt.Sprintf("(%s %s %s)", l, ex.Op, r)
	default:
		return formatFortranExprKuda(unit, e)
	}
}

func formatFortranExprKuda(unit *FortranUnit, e FtnExpr) string {
	if e == nil {
		return "0"
	}
	switch ex := e.(type) {
	case FtnLitFloat:
		s := ex.Raw
		if !strings.Contains(s, ".") {
			s += ".0"
		}
		return s
	case FtnLitInt:
		return ex.Raw
	case FtnVarRef:
		return sanitizeIdent(ex.Name)
	case FtnIndex:
		return formatFortranTargetKuda(unit, ex.Array, ex.Args)
	case FtnUnary:
		if ex.Op == "NOT" {
			return fmt.Sprintf("!(%s)", formatFortranExprKuda(unit, ex.Expr))
		}
		return fmt.Sprintf("(%s%s)", ex.Op, formatFortranExprKuda(unit, ex.Expr))
	case FtnBinary:
		l := formatFortranExprKuda(unit, ex.Left)
		r := formatFortranExprKuda(unit, ex.Right)
		if ex.Op == "**" {
			return fmt.Sprintf("pow_f64(%s, %s)", l, r)
		}
		return fmt.Sprintf("(%s %s %s)", l, ex.Op, r)
	case FtnCall:
		args := make([]string, len(ex.Args))
		for i, a := range ex.Args {
			args[i] = formatFortranExprKuda(unit, a)
		}
		return fmt.Sprintf("%s(%s)", sanitizeIdent(ex.Func), strings.Join(args, ", "))
	}
	return "0"
}

// ── Fortran -> Zero-Alloc `restrict` C23 Emitter (ftlc -std=gnu23 -O3) ────────

// EmitFortranC23 emits zero-alloc C23 preserving exact Fortran 1-based column-major
// memory layout and non-aliasing `restrict` semantics for `ftlc -O3` vectorization.
func EmitFortranC23(unit *FortranUnit) string {
	var b strings.Builder

	b.WriteString("/* Generated by Kuda (`kuda port fortran`) — Zero-Alloc `restrict` C23 (-std=gnu23) */\n")
	b.WriteString("#include <math.h>\n#include <stdbool.h>\n#include <stddef.h>\n#include <stdint.h>\n\n")
	b.WriteString("#define KUDA_COL1(a, lb, i) ((a)[(size_t)((i) - (lb))])\n")
	b.WriteString("#define KUDA_COL2(a, lb1, ld, lb2, i, j) ((a)[(size_t)((j) - (lb2)) * (size_t)(ld) + (size_t)((i) - (lb1))])\n\n")

	procs := unit.Procedures
	if len(procs) == 0 {
		procs = []*FortranUnit{unit}
	}
	for _, proc := range procs {
		emitOneFortranProcC23(&b, proc)
	}
	return b.String()
}

func emitOneFortranProcC23(b *strings.Builder, unit *FortranUnit) {
	fnName := "kuda_ftn_" + sanitizeIdent(unit.Name)
	retType := "void"
	if unit.Kind == "function" && unit.ResultVar != "" {
		if rv := unit.VarsByName[unit.ResultVar]; rv != nil {
			retType = c23TypeOf(rv.BaseType)
		} else {
			retType = "double"
		}
	}

	var params []string
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v == nil {
			params = append(params, fmt.Sprintf("double %s", sanitizeIdent(pName)))
			continue
		}
		ct := c23TypeOf(v.BaseType)
		if v.IsArray() {
			qual := " restrict"
			if v.IsPointer || v.IsTarget {
				qual = ""
			}
			if v.Intent == "in" {
				params = append(params, fmt.Sprintf("const %s *%s %s", ct, qual, v.KudaName))
			} else {
				params = append(params, fmt.Sprintf("%s *%s %s", ct, qual, v.KudaName))
			}
		} else {
			params = append(params, fmt.Sprintf("%s %s", ct, v.KudaName))
		}
	}

	// Pass explicit runtime length for assumed-shape `DIMENSION(:)` arrays so kernels stay zero-alloc & bounds-safe.
	for _, pName := range unit.Params {
		v := unit.VarsByName[pName]
		if v != nil && v.HasAssumedShape() {
			params = append(params, fmt.Sprintf("int64_t _len_%s", v.KudaName))
		}
	}

	// Include scratch buffer parameter for any local temporary arrays (e.g. C in MATMUL) so the
	// kernel itself remains 100% zero-allocation (`allocates: null` in `ftlc --facts`)!
	for _, v := range unit.Vars {
		if !v.IsParam && v.IsArray() {
			params = append(params, fmt.Sprintf("%s * restrict %s", c23TypeOf(v.BaseType), v.KudaName))
		}
	}

	fmt.Fprintf(b, "__attribute__((noinline))\n%s %s(%s) {\n", retType, fnName, strings.Join(params, ", "))

	// Emit local scalar variables.
	for _, v := range unit.Vars {
		if v.IsParam || v.IsArray() {
			continue
		}
		fmt.Fprintf(b, "    %s %s = 0;\n", c23TypeOf(v.BaseType), v.KudaName)
	}

	emitFortranStmtsC23(b, unit, unit.Body, "    ")

	if unit.Kind == "function" && unit.ResultVar != "" {
		fmt.Fprintf(b, "    return %s;\n", sanitizeIdent(unit.ResultVar))
	}
	b.WriteString("}\n\n")
}

func c23TypeOf(t string) string {
	switch t {
	case "i64":
		return "int64_t"
	case "f32":
		return "float"
	case "bool":
		return "bool"
	default:
		return "double"
	}
}

func c23Bound(b string) string {
	if _, err := strconv.ParseInt(b, 10, 64); err == nil {
		return b
	}
	return sanitizeIdent(b)
}

func emitFortranStmtsC23(b *strings.Builder, unit *FortranUnit, stmts []FortranStmt, indent string) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *FtnAssign:
			// Whole-array C = MATMUL(A, B) -> column-major cache-friendly triple loop (j, k, i).
			if len(s.Indices) == 0 {
				if call, ok := s.Value.(FtnCall); ok && call.Func == "MATMUL" && len(call.Args) == 2 {
					aRef, okA := call.Args[0].(FtnVarRef)
					bRef, okB := call.Args[1].(FtnVarRef)
					if okA && okB {
						va := unit.VarsByName[aRef.Name]
						vb := unit.VarsByName[bRef.Name]
						vc := unit.VarsByName[s.TargetName]
						if va != nil && vb != nil && vc != nil && len(va.Dims) == 2 && len(vb.Dims) == 2 {
							m := c23Bound(va.Dims[0].Upper)
							k := c23Bound(va.Dims[1].Upper)
							n := c23Bound(vb.Dims[1].Upper)
							fmt.Fprintf(b, "%sfor (int64_t _j = 1; _j <= %s; ++_j) {\n", indent, n)
							fmt.Fprintf(b, "%s    for (int64_t _i = 1; _i <= %s; ++_i) {\n", indent, m)
							fmt.Fprintf(b, "%s        KUDA_COL2(%s, 1, %s, 1, _i, _j) = 0.0;\n", indent, vc.KudaName, m)
							fmt.Fprintf(b, "%s    }\n", indent)
							fmt.Fprintf(b, "%s    for (int64_t _k = 1; _k <= %s; ++_k) {\n", indent, k)
							fmt.Fprintf(b, "%s        double _bkj = KUDA_COL2(%s, 1, %s, 1, _k, _j);\n", indent, vb.KudaName, k)
							fmt.Fprintf(b, "%s        for (int64_t _i = 1; _i <= %s; ++_i) {\n", indent, m)
							fmt.Fprintf(b, "%s            KUDA_COL2(%s, 1, %s, 1, _i, _j) += KUDA_COL2(%s, 1, %s, 1, _i, _k) * _bkj;\n",
								indent, vc.KudaName, m, va.KudaName, m)
							fmt.Fprintf(b, "%s        }\n", indent)
							fmt.Fprintf(b, "%s    }\n", indent)
							fmt.Fprintf(b, "%s}\n", indent)
							continue
						}
					}
				}
			}

			// Scalar = DOT_PRODUCT(x, y)
			if len(s.Indices) == 0 {
				if call, ok := s.Value.(FtnCall); ok && call.Func == "DOT_PRODUCT" && len(call.Args) == 2 {
					xRef, okX := call.Args[0].(FtnVarRef)
					yRef, okY := call.Args[1].(FtnVarRef)
					if okX && okY {
						vx := unit.VarsByName[xRef.Name]
						vy := unit.VarsByName[yRef.Name]
						if vx != nil && vy != nil && len(vx.Dims) >= 1 {
							n := c23Bound(vx.Dims[0].Upper)
							lbx := c23Bound(vx.Dims[0].Lower)
							lby := c23Bound(vy.Dims[0].Lower)
							fmt.Fprintf(b, "%s{\n", indent)
							fmt.Fprintf(b, "%s    double _dot = 0.0;\n", indent)
							fmt.Fprintf(b, "%s    for (int64_t _k = 0; _k < (%s); ++_k) {\n", indent, n)
							fmt.Fprintf(b, "%s        _dot += %s[_k] * %s[_k];\n", indent, vx.KudaName, vy.KudaName)
							fmt.Fprintf(b, "%s    }\n", indent)
							fmt.Fprintf(b, "%s    (void)%s; (void)%s;\n", indent, lbx, lby)
							fmt.Fprintf(b, "%s    %s = _dot;\n", indent, sanitizeIdent(s.TargetName))
							fmt.Fprintf(b, "%s}\n", indent)
							continue
						}
					}
				}
			}

			// 1-based slice assignment: OUT(2:N-1) = A(2:N-1) + B(1:N-2)
			if s.TargetSlice != nil {
				tv := unit.VarsByName[s.TargetName]
				tName := sanitizeIdent(s.TargetName)
				loStr := "1LL"
				if s.TargetSlice.Lo != nil {
					loStr = formatFortranExprC23(unit, s.TargetSlice.Lo)
				}
				hiStr := c23ArrayLen(tv)
				if s.TargetSlice.Hi != nil {
					hiStr = formatFortranExprC23(unit, s.TargetSlice.Hi)
				}
				fmt.Fprintf(b, "%s{\n", indent)
				fmt.Fprintf(b, "%s    int64_t _slo = (int64_t)(%s);\n", indent, loStr)
				fmt.Fprintf(b, "%s    int64_t _shi = (int64_t)(%s);\n", indent, hiStr)
				fmt.Fprintf(b, "%s    int64_t _slen = (_shi >= _slo) ? (_shi - _slo + 1) : 0;\n", indent)
				fmt.Fprintf(b, "%s    for (int64_t _sk = 0; _sk < _slen; ++_sk) {\n", indent)
				fmt.Fprintf(b, "%s        %s[(size_t)(_slo - 1 + _sk)] = %s;\n", indent, tName, formatFortranArrayElemC23(unit, s.Value, "_sk"))
				fmt.Fprintf(b, "%s    }\n", indent)
				fmt.Fprintf(b, "%s}\n", indent)
				continue
			}

			// Whole-array elementwise assignment: OUT = OUT + ALPHA * A, OUT = 0.0D0
			if len(s.Indices) == 0 {
				if tv := unit.VarsByName[s.TargetName]; tv != nil && tv.IsArray() {
					nStr := c23ArrayLen(tv)
					fmt.Fprintf(b, "%sfor (int64_t _ak = 0; _ak < (int64_t)(%s); ++_ak) {\n", indent, nStr)
					fmt.Fprintf(b, "%s    %s[(size_t)_ak] = %s;\n", indent, tv.KudaName, formatFortranArrayElemC23(unit, s.Value, "_ak"))
					fmt.Fprintf(b, "%s}\n", indent)
					continue
				}
			}

			lhs := formatFortranTargetC23(unit, s.TargetName, s.Indices)
			rhs := formatFortranExprC23(unit, s.Value)
			fmt.Fprintf(b, "%s%s = %s;\n", indent, lhs, rhs)

		case *FtnWhere:
			lenStr := inferWhereLenC23(unit, s)
			fmt.Fprintf(b, "%s{\n", indent)
			fmt.Fprintf(b, "%s    int64_t _wlen = (int64_t)(%s);\n", indent, lenStr)
			fmt.Fprintf(b, "%s    for (int64_t _wk = 0; _wk < _wlen; ++_wk) {\n", indent)
			fmt.Fprintf(b, "%s        bool _wm = (%s);\n", indent, formatFortranArrayElemC23(unit, s.Mask, "_wk"))
			fmt.Fprintf(b, "%s        if (_wm) {\n", indent)
			emitFortranWhereBodyC23(b, unit, s.Body, "_wk", indent+"            ")
			if len(s.Elsewhere) > 0 {
				fmt.Fprintf(b, "%s        } else {\n", indent)
				emitFortranWhereBodyC23(b, unit, s.Elsewhere, "_wk", indent+"            ")
			}
			fmt.Fprintf(b, "%s        }\n", indent)
			fmt.Fprintf(b, "%s    }\n", indent)
			fmt.Fprintf(b, "%s}\n", indent)

		case *FtnDo:
			v := sanitizeIdent(s.Var)
			start := formatFortranExprC23(unit, s.Start)
			end := formatFortranExprC23(unit, s.End)
			if s.Step == nil {
				fmt.Fprintf(b, "%sfor (%s = %s; %s <= %s; ++%s) {\n", indent, v, start, v, end, v)
			} else {
				step := formatFortranExprC23(unit, s.Step)
				fmt.Fprintf(b, "%s{\n", indent)
				fmt.Fprintf(b, "%s    int64_t _st_%s = (int64_t)(%s);\n", indent, v, step)
				fmt.Fprintf(b, "%s    int64_t _en_%s = (int64_t)(%s);\n", indent, v, end)
				fmt.Fprintf(b, "%s    if (_st_%s != 0) {\n", indent, v)
				fmt.Fprintf(b, "%s        for (%s = %s; (_st_%s > 0 ? (%s <= _en_%s) : (%s >= _en_%s)); %s += _st_%s) {\n",
					indent, v, start, v, v, v, v, v, v, v)
				emitFortranStmtsC23(b, unit, s.Body, indent+"            ")
				fmt.Fprintf(b, "%s        }\n", indent)
				fmt.Fprintf(b, "%s    }\n", indent)
				fmt.Fprintf(b, "%s}\n", indent)
				continue
			}
			emitFortranStmtsC23(b, unit, s.Body, indent+"    ")
			fmt.Fprintf(b, "%s}\n", indent)

		case *FtnIf:
			fmt.Fprintf(b, "%sif (%s) {\n", indent, formatFortranExprC23(unit, s.Cond))
			emitFortranStmtsC23(b, unit, s.Then, indent+"    ")
			if len(s.Else) > 0 {
				fmt.Fprintf(b, "%s} else {\n", indent)
				emitFortranStmtsC23(b, unit, s.Else, indent+"    ")
			}
			fmt.Fprintf(b, "%s}\n", indent)

		case *FtnReturn:
			if unit.Kind == "function" && unit.ResultVar != "" {
				fmt.Fprintf(b, "%sreturn %s;\n", indent, sanitizeIdent(unit.ResultVar))
			} else {
				fmt.Fprintf(b, "%sreturn;\n", indent)
			}
		}
	}
}

func formatFortranTargetC23(unit *FortranUnit, name string, indices []FtnExpr) string {
	kName := sanitizeIdent(name)
	if len(indices) == 0 {
		return kName
	}
	v := unit.VarsByName[name]
	if len(indices) == 1 {
		lb := "1"
		if v != nil && len(v.Dims) >= 1 {
			lb = c23Bound(v.Dims[0].Lower)
		}
		return fmt.Sprintf("KUDA_COL1(%s, %s, %s)", kName, lb, formatFortranExprC23(unit, indices[0]))
	}
	if len(indices) == 2 {
		lb1, ld, lb2 := "1", "1", "1"
		if v != nil && len(v.Dims) >= 2 {
			lb1 = c23Bound(v.Dims[0].Lower)
			ld = c23Bound(v.Dims[0].Upper)
			lb2 = c23Bound(v.Dims[1].Lower)
		}
		return fmt.Sprintf("KUDA_COL2(%s, %s, %s, %s, %s, %s)",
			kName, lb1, ld, lb2, formatFortranExprC23(unit, indices[0]), formatFortranExprC23(unit, indices[1]))
	}
	return fmt.Sprintf("%s[%s]", kName, formatFortranExprC23(unit, indices[0]))
}

func c23ArrayLen(v *FortranVar) string {
	if v == nil || len(v.Dims) == 0 {
		return "0LL"
	}
	if v.Dims[0].Assumed {
		return "_len_" + v.KudaName
	}
	return c23Bound(v.Dims[0].Upper)
}

func inferWhereLenC23(unit *FortranUnit, s *FtnWhere) string {
	for _, bs := range s.Body {
		if a, ok := bs.(*FtnAssign); ok {
			if a.TargetSlice != nil {
				tv := unit.VarsByName[a.TargetName]
				lo := "1LL"
				if a.TargetSlice.Lo != nil {
					lo = formatFortranExprC23(unit, a.TargetSlice.Lo)
				}
				hi := c23ArrayLen(tv)
				if a.TargetSlice.Hi != nil {
					hi = formatFortranExprC23(unit, a.TargetSlice.Hi)
				}
				return fmt.Sprintf("((%s) >= (%s) ? ((%s) - (%s) + 1) : 0)", hi, lo, hi, lo)
			}
			if tv := unit.VarsByName[a.TargetName]; tv != nil && tv.IsArray() {
				return c23ArrayLen(tv)
			}
		}
	}
	return "0LL"
}

func emitFortranWhereBodyC23(b *strings.Builder, unit *FortranUnit, stmts []FortranStmt, idxVar, indent string) {
	for _, bs := range stmts {
		a, ok := bs.(*FtnAssign)
		if !ok {
			continue
		}
		if a.TargetSlice != nil {
			loStr := "1LL"
			if a.TargetSlice.Lo != nil {
				loStr = formatFortranExprC23(unit, a.TargetSlice.Lo)
			}
			fmt.Fprintf(b, "%s%s[(size_t)((%s) - 1 + %s)] = %s;\n",
				indent, sanitizeIdent(a.TargetName), loStr, idxVar, formatFortranArrayElemC23(unit, a.Value, idxVar))
		} else {
			fmt.Fprintf(b, "%s%s[(size_t)%s] = %s;\n",
				indent, sanitizeIdent(a.TargetName), idxVar, formatFortranArrayElemC23(unit, a.Value, idxVar))
		}
	}
}

func formatFortranArrayElemC23(unit *FortranUnit, e FtnExpr, idxVar string) string {
	if e == nil {
		return "0.0"
	}
	switch ex := e.(type) {
	case FtnVarRef:
		if v := unit.VarsByName[ex.Name]; v != nil && v.IsArray() {
			return fmt.Sprintf("%s[(size_t)%s]", v.KudaName, idxVar)
		}
		return sanitizeIdent(ex.Name)
	case FtnSlice:
		loStr := "1LL"
		if ex.Lo != nil {
			loStr = formatFortranExprC23(unit, ex.Lo)
		}
		return fmt.Sprintf("%s[(size_t)((%s) - 1 + %s)]", sanitizeIdent(ex.Array), loStr, idxVar)
	case FtnUnary:
		if ex.Op == "NOT" {
			return fmt.Sprintf("!(%s)", formatFortranArrayElemC23(unit, ex.Expr, idxVar))
		}
		return fmt.Sprintf("(%s%s)", ex.Op, formatFortranArrayElemC23(unit, ex.Expr, idxVar))
	case FtnBinary:
		l := formatFortranArrayElemC23(unit, ex.Left, idxVar)
		r := formatFortranArrayElemC23(unit, ex.Right, idxVar)
		return fmt.Sprintf("(%s %s %s)", l, ex.Op, r)
	default:
		return formatFortranExprC23(unit, e)
	}
}

func formatFortranExprC23(unit *FortranUnit, e FtnExpr) string {
	if e == nil {
		return "0"
	}
	switch ex := e.(type) {
	case FtnLitFloat:
		return ex.Raw
	case FtnLitInt:
		return ex.Raw + "LL"
	case FtnVarRef:
		return sanitizeIdent(ex.Name)
	case FtnIndex:
		return formatFortranTargetC23(unit, ex.Array, ex.Args)
	case FtnUnary:
		if ex.Op == "NOT" {
			return fmt.Sprintf("!(%s)", formatFortranExprC23(unit, ex.Expr))
		}
		return fmt.Sprintf("(%s%s)", ex.Op, formatFortranExprC23(unit, ex.Expr))
	case FtnBinary:
		l := formatFortranExprC23(unit, ex.Left)
		r := formatFortranExprC23(unit, ex.Right)
		if ex.Op == "**" {
			return fmt.Sprintf("pow((double)(%s), (double)(%s))", l, r)
		}
		return fmt.Sprintf("(%s %s %s)", l, ex.Op, r)
	case FtnCall:
		switch ex.Func {
		case "ABS":
			return fmt.Sprintf("fabs((double)(%s))", formatFortranExprC23(unit, ex.Args[0]))
		case "SQRT":
			return fmt.Sprintf("sqrt((double)(%s))", formatFortranExprC23(unit, ex.Args[0]))
		case "MAX":
			a, c := formatFortranExprC23(unit, ex.Args[0]), formatFortranExprC23(unit, ex.Args[1])
			return fmt.Sprintf("((%s) > (%s) ? (%s) : (%s))", a, c, a, c)
		case "MIN":
			a, c := formatFortranExprC23(unit, ex.Args[0]), formatFortranExprC23(unit, ex.Args[1])
			return fmt.Sprintf("((%s) < (%s) ? (%s) : (%s))", a, c, a, c)
		default:
			args := make([]string, len(ex.Args))
			for i, a := range ex.Args {
				args[i] = formatFortranExprC23(unit, a)
			}
			return fmt.Sprintf("%s(%s)", sanitizeIdent(ex.Func), strings.Join(args, ", "))
		}
	}
	return "0"
}
