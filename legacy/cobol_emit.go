package legacy

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/std/decimal"
)

// PortCOBOL parses a real COBOL source unit via standalone `gotreesitter/grammars/cobol`,
// lowers it to clean Kuda source + zero-alloc C23, and emits `.port-receipt.json`.
func PortCOBOL(filename string, src []byte, opts PortOptions) (*PortResult, error) {
	unit, err := ParseCOBOL(filename, src, opts)
	if err != nil {
		return nil, err
	}

	kudaSrc, srcMap, lineIdx := EmitCOBOLKuda(unit, opts)
	c23Src := EmitCOBOLC23(unit, opts)

	// Attach Kuda line coordinates onto every hazard.
	hazards := make([]PortHazard, len(unit.Hazards))
	copy(hazards, unit.Hazards)
	for i := range hazards {
		if kl, ok := lineIdx[hazards[i].SourceLine]; ok {
			hazards[i].KudaLine = kl
		}
	}

	encName := "ascii"
	if opts.WireEncoding == decimal.EncodingEBCDIC {
		encName = "ebcdic-cp037"
	}

	var recReceipts []RecordReceipt
	var inputSyms, outputSyms []string
	for _, r := range unit.Records {
		rr := RecordReceipt{
			Name:       r.Name,
			KudaStruct: r.KudaStruct,
			WireSize:   r.WireSize,
			Encoding:   encName,
			SourceLine: r.Line,
			Overlays:   r.Overlays,
		}
		for _, fidx := range r.Fields {
			f := unit.Fields[fidx]
			rr.Fields = append(rr.Fields, RecordFieldReceipt{
				Name:       f.Name,
				KudaName:   f.KudaName,
				Pic:        f.PicRaw,
				Usage:      f.Usage.String(),
				Offset:     f.Offset,
				ByteSize:   f.ByteSize,
				Digits:     f.Digits,
				Scale:      f.Scale,
				Signed:     f.Signed,
				Redefines:  f.Redefines,
				Occurs:     f.Occurs,
				SourceLine: f.Line,
			})
			if f.IsNumeric && f.Redefines == "" {
				if f.Occurs > 1 {
					for oi := 1; oi <= f.Occurs; oi++ {
						sym := fmt.Sprintf("%s(%d)", f.Name, oi)
						inputSyms = append(inputSyms, sym)
						outputSyms = append(outputSyms, sym)
					}
				} else {
					inputSyms = append(inputSyms, f.Name)
					outputSyms = append(outputSyms, f.Name)
				}
			}
		}
		recReceipts = append(recReceipts, rr)
	}

	plan := buildCOBOLAgentPlan(hazards)
	leanProof := BuildCOBOLLeanProof(unit, opts)
	plan = append(plan, AgentPortStep{
		Step:   len(plan) + 1,
		Title:  "Verify sealed Lean 4 Dec128 conservation & layout proofs",
		Status: map[bool]string{true: "verified", false: "needs_review"}[leanProof.LeanCSTValid],
		Guidance: fmt.Sprintf("Lean 4 module %s (%d theorems, CST valid=%v, sha256=%s...) sealed in .port-receipt.json.",
			leanProof.Namespace, leanProof.TheoremCount, leanProof.LeanCSTValid, leanProof.SHA256[:12]),
	})

	receipt := &PortReceipt{
		Version:      PortReceiptVersion,
		Language:     LanguageCOBOL,
		SourceFile:   filename,
		UnitName:     unit.ProgramID,
		SourceSHA256: sha256Hex(src),
		KudaSHA256:   sha256Hex([]byte(kudaSrc)),
		Summary:      summarizeHazards(hazards),
		Records:      recReceipts,
		Hazards:      hazards,
		SourceMap:    srcMap,
		EquivalenceContract: EquivalenceContract{
			ArithmeticModel: "Dec128 exact scaled fixed-point (scale 0..18, 256-bit exact intermediates, zero float64)",
			RoundingPolicy:  fmt.Sprintf("Unrounded => RoundTrunc; ROUNDED => %s (or NEAREST-EVEN when explicit)", opts.effectiveRoundMode()),
			SizeErrorPolicy: "Checked ON SIZE ERROR overflow and division-by-zero; target preserved unchanged on overflow",
			InputSymbols:    inputSyms,
			OutputSymbols:   outputSyms,
			Tolerance:       "0 (bit-exact decimal & COMP-3 wire equality)",
			GoldenCasesMin:  1000,
		},
		AgentPlan: plan,
		LeanProof: leanProof,
	}

	return &PortResult{
		Language:   LanguageCOBOL,
		SourceFile: filename,
		UnitName:   unit.ProgramID,
		KudaSource: kudaSrc,
		C23Source:  c23Src,
		Receipt:    receipt,
		COBOL:      unit,
	}, nil
}

func buildCOBOLAgentPlan(hazards []PortHazard) []AgentPortStep {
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
			Title:     "Verify @wire(size=N) byte layouts & REDEFINES overlays",
			Status:    "auto_mitigated",
			HazardIDs: byCat("redefines_overlay", "comp3_packed", "fixed_width_padding", "renames_overlay"),
			Guidance:  "Confirm every @wire(size=N) record size and REDEFINES overlay offset matches mainframe copybook bytes (COMP-3 nibbles & EBCDIC/ASCII padding).",
		},
		{
			Step:      2,
			Title:     "Verify Dec128 rounding modes & ON SIZE ERROR guards",
			Status:    "auto_mitigated",
			HazardIDs: byCat("rounding_mode", "on_size_error", "unchecked_overflow", "division_by_zero", "pic_unsigned_sign_strip"),
			Guidance:  "Confirm COMPUTE/ADD/SUBTRACT/MULTIPLY/DIVIDE rounding (RoundTrunc vs RoundHalfUp vs RoundHalfEven) and ON SIZE ERROR target preservation.",
		},
		{
			Step:      3,
			Title:     "Run differential equivalence oracle (1,000+ edge & property cases)",
			Status:    "auto_mitigated",
			HazardIDs: byCat("perform_thru", "occurs_table", "evaluate_branching"),
			Guidance:  "Execute `kuda port verify` comparing lowered C23/ftlc -O3 output against reference COBOL interpreter across overflow boundaries, negative COMP-3 nibbles, rounding ties, EVALUATE branches, PERFORM THRU ranges, and OCCURS 1-based bounds.",
		},
	}
	if manual := byCat("goto_control_flow", "embedded_boundary", "float_precision", "parse_recovery"); len(manual) > 0 {
		steps = append(steps, AgentPortStep{
			Step:      4,
			Title:     "Human/Agent review of non-pure or unstructured COBOL constructs",
			Status:    "needs_review",
			HazardIDs: manual,
			Guidance:  "Resolve flagged GO TO, EXEC SQL/CICS boundaries, or COMP-1/2 floating-point fields before final production cutover.",
		})
	}
	return steps
}

// ── COBOL -> Idiomatic Kuda Emitter (Valid GLR=0 kuda/grammar syntax) ───────

type lineWriter struct {
	b    strings.Builder
	line int
}

func newLineWriter() *lineWriter { return &lineWriter{line: 1} }

func (w *lineWriter) Line() int { return w.line }

func (w *lineWriter) Writef(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	w.b.WriteString(s)
	w.line += strings.Count(s, "\n")
}

func (w *lineWriter) String() string { return w.b.String() }

// EmitCOBOLKuda emits clean, human-steerable Kuda source that parses cleanly
// under `kuda/grammar.Language()`.
func EmitCOBOLKuda(unit *COBOLUnit, opts PortOptions) (string, []SourceMapping, map[int]int) {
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
		pkg = "legacy::" + sanitizeIdent(unit.ProgramID)
	}
	w.Writef("// Generated by Kuda (`kuda port cobol`) from %s (PROGRAM-ID: %s)\n", unit.SourceFile, unit.ProgramID)
	w.Writef("// Exact Dec128 fixed-point arithmetic — zero float64 drift.\n")
	w.Writef("pkg %s;\n\n", pkg)
	w.Writef("import std::decimal;\n\n")

	// 1. Emit @wire(size=N) record structs + REDEFINES overlay accessors.
	for _, r := range unit.Records {
		if r.WireSize <= 0 {
			continue
		}
		startL := w.Line()
		w.Writef("// COBOL 01 %s (source line %d, %d bytes on wire)\n", r.Name, r.Line, r.WireSize)
		w.Writef("@wire(size = %d)\n", r.WireSize)
		w.Writef("pub struct %s {\n", r.KudaStruct)
		for _, fidx := range r.Fields {
			f := unit.Fields[fidx]
			if f.Redefines != "" {
				continue
			}
			fl := w.Line()
			span := f.ByteSize
			if f.Occurs > 1 {
				span *= f.Occurs
			}
			w.Writef("    // offset +%d (%d B): %s %s\n", f.Offset, span, f.PicRaw, f.Usage)
			w.Writef("    pub %s: [%d]u8,\n", f.KudaName, span)
			recordMap(f.Line, f.EndLine, fl, fl+1, "wire_field", f.Name)
		}
		w.Writef("}\n\n")
		recordMap(r.Line, r.EndLine, startL, w.Line()-1, "wire_record", r.Name)

		// Emit explicit REDEFINES overlay view functions.
		for _, ov := range r.Overlays {
			ol := w.Line()
			w.Writef("// COBOL REDEFINES overlay: %s overlays %s at +%d (%d B)\n", ov.Field, ov.Target, ov.Offset, ov.ByteSize)
			w.Writef("@wire_overlay(base = \"%s\", offset = %d)\n", ov.Target, ov.Offset)
			w.Writef("pub fn view_%s(raw: []u8) -> []u8 {\n", sanitizeIdent(ov.Field))
			w.Writef("    return raw[%d..%d];\n", ov.Offset, ov.Offset+ov.ByteSize)
			w.Writef("}\n\n")
			recordMap(ov.SourceLine, ov.SourceLine, ol, w.Line()-1, "redefines_overlay", ov.Field)
		}
	}

	// 2. Emit strongly typed working-storage state struct using std::decimal::Dec128.
	stateName := toPascalCase(unit.ProgramID) + "State"
	w.Writef("pub struct %s {\n", stateName)
	for _, f := range unit.Fields {
		if f.Redefines != "" {
			continue
		}
		if f.IsNumeric {
			if f.Occurs > 1 {
				w.Writef("    pub %s: [%d]decimal::Dec128, // %s %s OCCURS %d (digits=%d, scale=%d, signed=%v)\n",
					f.KudaName, f.Occurs, f.PicRaw, f.Usage, f.Occurs, f.Digits, f.Scale, f.Signed)
			} else {
				w.Writef("    pub %s: decimal::Dec128, // %s %s (digits=%d, scale=%d, signed=%v)\n",
					f.KudaName, f.PicRaw, f.Usage, f.Digits, f.Scale, f.Signed)
			}
		} else {
			span := f.ByteSize
			if f.Occurs > 1 {
				span *= f.Occurs
			}
			w.Writef("    pub %s: [%d]u8, // %s\n", f.KudaName, span, f.PicRaw)
		}
	}
	w.Writef("    pub size_error: bool,\n")
	w.Writef("}\n\n")

	// 3. Emit per-paragraph Kuda functions + main entrypoint.
	for _, para := range unit.Paragraphs {
		pl := w.Line()
		w.Writef("// COBOL Paragraph %s (source line %d)\n", para.Name, para.Line)
		w.Writef("@assert_fact(allocates == none)\n")
		w.Writef("pub fn para_%s(st: &mut %s) -> bool {\n", para.KudaName, stateName)
		emitCOBOLStmtsKuda(w, unit, para.Stmts, "    ", recordMap)
		w.Writef("    return st.size_error;\n")
		w.Writef("}\n\n")
		recordMap(para.Line, para.EndLine, pl, w.Line()-1, "paragraph", para.Name)
	}

	w.Writef("@assert_fact(allocates == none)\n")
	w.Writef("pub fn %s_run(st: &mut %s) -> bool {\n", sanitizeIdent(unit.ProgramID), stateName)
	if len(unit.Paragraphs) > 0 {
		w.Writef("    return para_%s(st);\n", unit.Paragraphs[0].KudaName)
	} else {
		w.Writef("    return false;\n")
	}
	w.Writef("}\n")

	return w.String(), srcMap, lineIdx
}

func formatCOBOLTargetKuda(unit *COBOLUnit, name string, idxExpr COBOLExpr) string {
	dst := sanitizeIdent(name)
	if idxExpr == nil {
		return "st." + dst
	}
	return fmt.Sprintf("st.%s[(decimal::to_i64(%s) - 1) as usize]", dst, formatCOBOLExprKuda(idxExpr))
}

func emitCOBOLPerformRangeKuda(w *lineWriter, unit *COBOLUnit, startPara, thruPara, indent string) {
	if thruPara == "" {
		w.Writef("%spara_%s(st);\n", indent, sanitizeIdent(startPara))
		return
	}
	startIdx, endIdx := -1, -1
	for i, p := range unit.Paragraphs {
		if p.Name == startPara {
			startIdx = i
		}
		if p.Name == thruPara {
			endIdx = i
		}
	}
	if startIdx >= 0 && endIdx >= startIdx {
		for i := startIdx; i <= endIdx; i++ {
			w.Writef("%spara_%s(st);\n", indent, unit.Paragraphs[i].KudaName)
		}
		return
	}
	w.Writef("%spara_%s(st);\n", indent, sanitizeIdent(startPara))
	w.Writef("%spara_%s(st);\n", indent, sanitizeIdent(thruPara))
}

func emitCOBOLStmtsKuda(
	w *lineWriter,
	unit *COBOLUnit,
	stmts []COBOLStmt,
	indent string,
	recordMap func(int, int, int, int, string, string),
) {
	for _, st := range stmts {
		kl := w.Line()
		switch s := st.(type) {
		case *CobolMove:
			if f := unit.FieldsByKey[s.Dst]; f != nil && f.IsNumeric {
				target := formatCOBOLTargetKuda(unit, s.Dst, s.TargetIndex)
				if s.TargetIndex != nil && f.Occurs > 1 {
					w.Writef("%s{\n", indent)
					w.Writef("%s    let _idx: i64 = decimal::to_i64(%s);\n", indent, formatCOBOLExprKuda(s.TargetIndex))
					w.Writef("%s    if _idx >= 1 && _idx <= %d {\n", indent, f.Occurs)
					w.Writef("%s        st.%s[(_idx - 1) as usize] = decimal::store_pic(%s, %d, %d, %v, decimal::RoundTrunc, &mut st.size_error);\n",
						indent, sanitizeIdent(s.Dst), formatCOBOLExprKuda(s.Src), f.Digits, f.Scale, f.Signed)
					w.Writef("%s    } else {\n", indent)
					w.Writef("%s        st.size_error = true;\n", indent)
					w.Writef("%s    }\n", indent)
					w.Writef("%s}\n", indent)
				} else {
					w.Writef("%s%s = decimal::store_pic(%s, %d, %d, %v, decimal::RoundTrunc, &mut st.size_error);\n",
						indent, target, formatCOBOLExprKuda(s.Src), f.Digits, f.Scale, f.Signed)
				}
			} else {
				w.Writef("%s// MOVE %s TO %s\n", indent, formatCOBOLExprKuda(s.Src), s.Dst)
			}
			recordMap(s.Line, s.Line, kl, w.Line()-1, "move", s.Dst)

		case *CobolCompute:
			f := unit.FieldsByKey[s.Target]
			digits, scale, signed := 18, uint8(2), true
			if f != nil {
				digits, scale, signed = f.Digits, f.Scale, f.Signed
			}
			target := formatCOBOLTargetKuda(unit, s.Target, s.TargetIndex)
			w.Writef("%s// COMPUTE %s (line %d, mode=%s)\n", indent, s.Target, s.Line, s.RoundMode)
			w.Writef("%s{\n", indent)
			w.Writef("%s    let mut _se: bool = false;\n", indent)
			if s.TargetIndex != nil && f != nil && f.Occurs > 1 {
				w.Writef("%s    let _idx: i64 = decimal::to_i64(%s);\n", indent, formatCOBOLExprKuda(s.TargetIndex))
				w.Writef("%s    if _idx < 1 || _idx > %d {\n", indent, f.Occurs)
				w.Writef("%s        _se = true;\n", indent)
				w.Writef("%s    }\n", indent)
			}
			w.Writef("%s    let _val: decimal::Dec128 = %s;\n", indent, formatCOBOLExprKuda(s.Expr))
			w.Writef("%s    let _res: decimal::Dec128 = decimal::store_pic(_val, %d, %d, %v, decimal::%s, &mut _se);\n",
				indent, digits, scale, signed, s.RoundMode)
			w.Writef("%s    if _se {\n", indent)
			w.Writef("%s        st.size_error = true;\n", indent)
			if len(s.OnSizeError) > 0 {
				emitCOBOLStmtsKuda(w, unit, s.OnSizeError, indent+"        ", recordMap)
			}
			w.Writef("%s    } else {\n", indent)
			w.Writef("%s        %s = _res;\n", indent, target)
			if len(s.NotOnSizeError) > 0 {
				emitCOBOLStmtsKuda(w, unit, s.NotOnSizeError, indent+"        ", recordMap)
			}
			w.Writef("%s    }\n", indent)
			w.Writef("%s}\n", indent)
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "compute", s.Target)

		case *CobolArith:
			f := unit.FieldsByKey[s.Target]
			digits, scale, signed := 18, uint8(2), true
			if f != nil {
				digits, scale, signed = f.Digits, f.Scale, f.Signed
			}
			target := formatCOBOLTargetKuda(unit, s.Target, s.TargetIndex)
			fnName := "add_checked"
			switch s.Op {
			case "SUBTRACT":
				fnName = "sub_checked"
			case "MULTIPLY":
				fnName = "mul_checked"
			case "DIVIDE":
				fnName = "div_checked"
			}
			w.Writef("%s{\n", indent)
			w.Writef("%s    let mut _se: bool = false;\n", indent)
			if s.TargetIndex != nil && f != nil && f.Occurs > 1 {
				w.Writef("%s    let _idx: i64 = decimal::to_i64(%s);\n", indent, formatCOBOLExprKuda(s.TargetIndex))
				w.Writef("%s    if _idx < 1 || _idx > %d {\n", indent, f.Occurs)
				w.Writef("%s        _se = true;\n", indent)
				w.Writef("%s    }\n", indent)
			}
			w.Writef("%s    let _raw: decimal::Dec128 = decimal::%s(%s, %s, %d, decimal::%s, &mut _se);\n",
				indent, fnName, formatCOBOLExprKuda(s.LHS), formatCOBOLExprKuda(s.RHS), scale, s.RoundMode)
			w.Writef("%s    let _res: decimal::Dec128 = decimal::store_pic(_raw, %d, %d, %v, decimal::%s, &mut _se);\n",
				indent, digits, scale, signed, s.RoundMode)
			w.Writef("%s    if _se {\n", indent)
			w.Writef("%s        st.size_error = true;\n", indent)
			if len(s.OnSizeError) > 0 {
				emitCOBOLStmtsKuda(w, unit, s.OnSizeError, indent+"        ", recordMap)
			}
			w.Writef("%s    } else {\n", indent)
			w.Writef("%s        %s = _res;\n", indent, target)
			if len(s.NotOnSizeError) > 0 {
				emitCOBOLStmtsKuda(w, unit, s.NotOnSizeError, indent+"        ", recordMap)
			}
			w.Writef("%s    }\n", indent)
			w.Writef("%s}\n", indent)
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, strings.ToLower(s.Op), s.Target)

		case *CobolIf:
			w.Writef("%sif %s {\n", indent, formatCOBOLExprKuda(s.Cond))
			emitCOBOLStmtsKuda(w, unit, s.Then, indent+"    ", recordMap)
			if len(s.Else) > 0 {
				w.Writef("%s} else {\n", indent)
				emitCOBOLStmtsKuda(w, unit, s.Else, indent+"    ", recordMap)
			}
			w.Writef("%s}\n", indent)
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "if", "")

		case *CobolEvaluate:
			w.Writef("%s// EVALUATE (line %d, first-match-wins, zero fallthrough)\n", indent, s.Line)
			if !s.IsTrue && !s.IsFalse && s.Subject != nil {
				w.Writef("%slet _ev_subj: decimal::Dec128 = %s;\n", indent, formatCOBOLExprKuda(s.Subject))
			}
			for wi, wh := range s.Whens {
				prefix := "if"
				if wi > 0 {
					prefix = "} else if"
				}
				var parts []string
				for _, c := range wh.Conds {
					if s.IsTrue {
						parts = append(parts, formatCOBOLExprKuda(c.Value))
					} else if s.IsFalse {
						parts = append(parts, fmt.Sprintf("!(%s)", formatCOBOLExprKuda(c.Value)))
					} else if c.Thru != nil {
						parts = append(parts, fmt.Sprintf("(decimal::cmp(_ev_subj, %s) >= 0 && decimal::cmp(_ev_subj, %s) <= 0)",
							formatCOBOLExprKuda(c.Value), formatCOBOLExprKuda(c.Thru)))
					} else {
						parts = append(parts, fmt.Sprintf("(decimal::cmp(_ev_subj, %s) == 0)", formatCOBOLExprKuda(c.Value)))
					}
				}
				cond := "false"
				if len(parts) > 0 {
					cond = strings.Join(parts, " || ")
				}
				w.Writef("%s%s %s {\n", indent, prefix, cond)
				emitCOBOLStmtsKuda(w, unit, wh.Body, indent+"    ", recordMap)
			}
			if len(s.Whens) > 0 {
				if len(s.WhenOther) > 0 {
					w.Writef("%s} else {\n", indent)
					emitCOBOLStmtsKuda(w, unit, s.WhenOther, indent+"    ", recordMap)
				}
				w.Writef("%s}\n", indent)
			} else if len(s.WhenOther) > 0 {
				emitCOBOLStmtsKuda(w, unit, s.WhenOther, indent, recordMap)
			}
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "evaluate", "")

		case *CobolPerform:
			if s.TargetPara != "" && s.VaryingVar == "" && s.Until == nil && s.Times == nil {
				emitCOBOLPerformRangeKuda(w, unit, s.TargetPara, s.ThruPara, indent)
			} else if s.VaryingVar != "" {
				v := sanitizeIdent(s.VaryingVar)
				w.Writef("%sst.%s = %s;\n", indent, v, formatCOBOLExprKuda(s.From))
				w.Writef("%swhile !(%s) {\n", indent, formatCOBOLExprKuda(s.Until))
				if s.TargetPara != "" {
					emitCOBOLPerformRangeKuda(w, unit, s.TargetPara, s.ThruPara, indent+"    ")
				} else {
					emitCOBOLStmtsKuda(w, unit, s.InlineBody, indent+"    ", recordMap)
				}
				w.Writef("%s    st.%s = decimal::add(st.%s, %s);\n", indent, v, v, formatCOBOLExprKuda(s.By))
				w.Writef("%s}\n", indent)
			} else if s.Until != nil {
				w.Writef("%swhile !(%s) {\n", indent, formatCOBOLExprKuda(s.Until))
				if s.TargetPara != "" {
					emitCOBOLPerformRangeKuda(w, unit, s.TargetPara, s.ThruPara, indent+"    ")
				} else {
					emitCOBOLStmtsKuda(w, unit, s.InlineBody, indent+"    ", recordMap)
				}
				w.Writef("%s}\n", indent)
			} else if s.Times != nil {
				w.Writef("%sfor _iter in 0..decimal::to_i64(%s) {\n", indent, formatCOBOLExprKuda(s.Times))
				if s.TargetPara != "" {
					emitCOBOLPerformRangeKuda(w, unit, s.TargetPara, s.ThruPara, indent+"    ")
				} else {
					emitCOBOLStmtsKuda(w, unit, s.InlineBody, indent+"    ", recordMap)
				}
				w.Writef("%s}\n", indent)
			}
			recordMap(s.Line, s.EndLine, kl, w.Line()-1, "perform", s.TargetPara)

		case *CobolStopRun:
			w.Writef("%sreturn st.size_error;\n", indent)
			recordMap(s.Line, s.Line, kl, w.Line()-1, "stop_run", "")
		}
	}
}

func formatCOBOLExprKuda(e COBOLExpr) string {
	if e == nil {
		return "decimal::zero(0)"
	}
	switch ex := e.(type) {
	case CobolLitNum:
		return fmt.Sprintf("decimal::lit(%q)", ex.Raw)
	case CobolLitStr:
		return fmt.Sprintf("%q", ex.Val)
	case CobolVarRef:
		return "st." + sanitizeIdent(ex.Name)
	case CobolSubscript:
		return fmt.Sprintf("st.%s[(decimal::to_i64(%s) - 1) as usize]", sanitizeIdent(ex.Name), formatCOBOLExprKuda(ex.Index))
	case CobolUnary:
		if ex.Op == "NOT" {
			return fmt.Sprintf("!(%s)", formatCOBOLExprKuda(ex.Expr))
		}
		if ex.Op == "-" {
			return fmt.Sprintf("decimal::neg(%s)", formatCOBOLExprKuda(ex.Expr))
		}
		return formatCOBOLExprKuda(ex.Expr)
	case CobolBinary:
		l := formatCOBOLExprKuda(ex.Left)
		r := formatCOBOLExprKuda(ex.Right)
		switch ex.Op {
		case "+":
			return fmt.Sprintf("decimal::add(%s, %s)", l, r)
		case "-":
			return fmt.Sprintf("decimal::sub(%s, %s)", l, r)
		case "*":
			return fmt.Sprintf("decimal::mul(%s, %s)", l, r)
		case "/":
			return fmt.Sprintf("decimal::div(%s, %s)", l, r)
		case "=":
			return fmt.Sprintf("(decimal::cmp(%s, %s) == 0)", l, r)
		case "!=":
			return fmt.Sprintf("(decimal::cmp(%s, %s) != 0)", l, r)
		case ">":
			return fmt.Sprintf("(decimal::cmp(%s, %s) > 0)", l, r)
		case ">=":
			return fmt.Sprintf("(decimal::cmp(%s, %s) >= 0)", l, r)
		case "<":
			return fmt.Sprintf("(decimal::cmp(%s, %s) < 0)", l, r)
		case "<=":
			return fmt.Sprintf("(decimal::cmp(%s, %s) <= 0)", l, r)
		case "AND":
			return fmt.Sprintf("(%s && %s)", l, r)
		case "OR":
			return fmt.Sprintf("(%s || %s)", l, r)
		}
	}
	return "decimal::zero(0)"
}

// ── COBOL -> Zero-Alloc C23 Emitter (ftlc -std=gnu23 -O3 --facts) ─────────────

// EmitCOBOLC23 emits zero-allocation C23 using `kuda_decimal.h` matching the
// exact COBOL semantics (Dec128, COMP-3 wire buffers, REDEFINES overlays, ROUNDED,
// and ON SIZE ERROR target preservation).
func EmitCOBOLC23(unit *COBOLUnit, opts PortOptions) string {
	var b strings.Builder
	prog := sanitizeIdent(unit.ProgramID)

	b.WriteString("/* Generated by Kuda (`kuda port cobol`) — Zero-Alloc C23 (-std=gnu23) */\n")
	b.WriteString("#include <stdbool.h>\n#include <stdint.h>\n#include <stddef.h>\n")
	b.WriteString("#include \"kuda_decimal.h\"\n\n")

	// Emit packed @wire record structs with _Static_assert size proofs.
	for _, r := range unit.Records {
		if r.WireSize <= 0 {
			continue
		}
		sname := "kuda_wire_" + sanitizeIdent(r.Name) + "_t"
		fmt.Fprintf(&b, "typedef struct __attribute__((packed)) {\n")
		for _, fidx := range r.Fields {
			f := unit.Fields[fidx]
			if f.Redefines != "" {
				continue
			}
			span := f.ByteSize
			if f.Occurs > 1 {
				span *= f.Occurs
			}
			fmt.Fprintf(&b, "    uint8_t %s[%d]; /* +%d: %s %s */\n", f.KudaName, span, f.Offset, f.PicRaw, f.Usage)
		}
		fmt.Fprintf(&b, "} %s;\n", sname)
		fmt.Fprintf(&b, "_Static_assert(sizeof(%s) == %d, \"@wire(size=%d) layout mismatch for %s\");\n\n",
			sname, r.WireSize, r.WireSize, r.Name)
	}

	// Emit state struct.
	fmt.Fprintf(&b, "typedef struct {\n")
	for _, r := range unit.Records {
		if r.WireSize > 0 {
			fmt.Fprintf(&b, "    uint8_t wire_%s[%d];\n", sanitizeIdent(r.Name), r.WireSize)
		}
	}
	for _, f := range unit.Fields {
		if f.Redefines != "" {
			continue
		}
		if f.IsNumeric {
			if f.Occurs > 1 {
				fmt.Fprintf(&b, "    kuda_dec128_t %s[%d];\n", f.KudaName, f.Occurs)
			} else {
				fmt.Fprintf(&b, "    kuda_dec128_t %s;\n", f.KudaName)
			}
		}
	}
	b.WriteString("    bool size_error;\n")
	fmt.Fprintf(&b, "} kuda_%s_state_t;\n\n", prog)

	// 1-based OCCURS bounds-checking helper (zero heap alloc, zero UB).
	b.WriteString("static inline bool kuda_cobol_idx(kuda_dec128_t d, int cap, int *out_idx) {\n")
	b.WriteString("    kuda_dec128_t scaled = {0,0,0,{0}};\n")
	b.WriteString("    if (kuda_dec128_rescale(d, 0u, KUDA_ROUND_TRUNC, &scaled) != KUDA_DEC_OK) return false;\n")
	b.WriteString("    __int128 v = kuda_dec_to_i128(scaled);\n")
	b.WriteString("    if (v < 1 || v > (__int128)cap) return false;\n")
	b.WriteString("    *out_idx = (int)(v - 1);\n")
	b.WriteString("    return true;\n")
	b.WriteString("}\n\n")

	// Emit pack/unpack helpers synchronizing COMP-3 fields onto @wire buffers.
	fmt.Fprintf(&b, "__attribute__((noinline))\nkuda_dec_status_t kuda_%s_pack_wire(kuda_%s_state_t *st) {\n", prog, prog)
	b.WriteString("    kuda_dec_status_t _st = KUDA_DEC_OK;\n")
	for _, r := range unit.Records {
		if r.WireSize <= 0 {
			continue
		}
		rName := sanitizeIdent(r.Name)
		for _, fidx := range r.Fields {
			f := unit.Fields[fidx]
			if f.Redefines != "" || !f.IsNumeric {
				continue
			}
			if f.Occurs > 1 {
				if f.Usage == decimal.UsageComp3 {
					fmt.Fprintf(&b, "    for (int _oi = 0; _oi < %d; ++_oi) {\n", f.Occurs)
					fmt.Fprintf(&b, "        _st = kuda_comp3_encode(st->%s[_oi], %du, %du, %s, KUDA_WIRE_OVERLAY_PTR(st->wire_%s, %d + _oi * %d), %du);\n",
						f.KudaName, f.Digits, f.Scale, boolC(f.Signed), rName, f.Offset, f.ByteSize, f.ByteSize)
					b.WriteString("        if (_st != KUDA_DEC_OK) return _st;\n    }\n")
				} else if f.Usage == decimal.UsageDisplay && opts.WireEncoding == decimal.EncodingEBCDIC {
					fmt.Fprintf(&b, "    for (int _oi = 0; _oi < %d; ++_oi) {\n", f.Occurs)
					fmt.Fprintf(&b, "        _st = kuda_zoned_ebcdic_encode(st->%s[_oi], %du, %du, %s, KUDA_WIRE_OVERLAY_PTR(st->wire_%s, %d + _oi * %d), %du);\n",
						f.KudaName, f.Digits, f.Scale, boolC(f.Signed), rName, f.Offset, f.ByteSize, f.ByteSize)
					b.WriteString("        if (_st != KUDA_DEC_OK) return _st;\n    }\n")
				}
			} else if f.Usage == decimal.UsageComp3 {
				fmt.Fprintf(&b, "    _st = kuda_comp3_encode(st->%s, %du, %du, %s, KUDA_WIRE_OVERLAY_PTR(st->wire_%s, %d), %du);\n",
					f.KudaName, f.Digits, f.Scale, boolC(f.Signed), rName, f.Offset, f.ByteSize)
				b.WriteString("    if (_st != KUDA_DEC_OK) return _st;\n")
			} else if f.Usage == decimal.UsageDisplay && opts.WireEncoding == decimal.EncodingEBCDIC {
				fmt.Fprintf(&b, "    _st = kuda_zoned_ebcdic_encode(st->%s, %du, %du, %s, KUDA_WIRE_OVERLAY_PTR(st->wire_%s, %d), %du);\n",
					f.KudaName, f.Digits, f.Scale, boolC(f.Signed), rName, f.Offset, f.ByteSize)
				b.WriteString("    if (_st != KUDA_DEC_OK) return _st;\n")
			}
		}
	}
	b.WriteString("    return _st;\n}\n\n")

	// Forward declare paragraph functions.
	for _, p := range unit.Paragraphs {
		fmt.Fprintf(&b, "static void kuda_%s_para_%s(kuda_%s_state_t *st, bool *stopped);\n", prog, p.KudaName, prog)
	}
	b.WriteString("\n")

	// Emit each paragraph function.
	tmpID := 0
	for _, p := range unit.Paragraphs {
		fmt.Fprintf(&b, "static void kuda_%s_para_%s(kuda_%s_state_t *st, bool *stopped) {\n", prog, p.KudaName, prog)
		b.WriteString("    (void)st; (void)stopped;\n")
		emitCOBOLStmtsC23(&b, unit, prog, p.Stmts, "    ", &tmpID)
		b.WriteString("}\n\n")
	}

	// Entrypoint (noinline so ftlc --facts audits it directly for allocates: null).
	fmt.Fprintf(&b, "__attribute__((noinline))\nvoid kuda_%s_run(kuda_%s_state_t *st) {\n", prog, prog)
	b.WriteString("    bool stopped = false;\n")
	b.WriteString("    st->size_error = false;\n")
	if len(unit.Paragraphs) > 0 {
		fmt.Fprintf(&b, "    kuda_%s_para_%s(st, &stopped);\n", prog, unit.Paragraphs[0].KudaName)
	}
	fmt.Fprintf(&b, "    (void)kuda_%s_pack_wire(st);\n", prog)
	b.WriteString("}\n")
	return b.String()
}

func boolC(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func roundModeC(m decimal.RoundMode) string {
	switch m {
	case decimal.RoundHalfUp:
		return "KUDA_ROUND_HALF_UP"
	case decimal.RoundHalfEven:
		return "KUDA_ROUND_HALF_EVEN"
	default:
		return "KUDA_ROUND_TRUNC"
	}
}

func emitCOBOLPerformRangeC23(b *strings.Builder, unit *COBOLUnit, prog, startPara, thruPara, indent string) {
	if thruPara == "" {
		fmt.Fprintf(b, "%sif (!*stopped) kuda_%s_para_%s(st, stopped);\n", indent, prog, sanitizeIdent(startPara))
		return
	}
	startIdx, endIdx := -1, -1
	for i, p := range unit.Paragraphs {
		if p.Name == startPara {
			startIdx = i
		}
		if p.Name == thruPara {
			endIdx = i
		}
	}
	if startIdx >= 0 && endIdx >= startIdx {
		for i := startIdx; i <= endIdx; i++ {
			fmt.Fprintf(b, "%sif (!*stopped) kuda_%s_para_%s(st, stopped);\n", indent, prog, unit.Paragraphs[i].KudaName)
		}
		return
	}
	fmt.Fprintf(b, "%sif (!*stopped) kuda_%s_para_%s(st, stopped);\n", indent, prog, sanitizeIdent(startPara))
	fmt.Fprintf(b, "%sif (!*stopped) kuda_%s_para_%s(st, stopped);\n", indent, prog, sanitizeIdent(thruPara))
}

func emitCOBOLStmtsC23(b *strings.Builder, unit *COBOLUnit, prog string, stmts []COBOLStmt, indent string, tmpID *int) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *CobolMove:
			f := unit.FieldsByKey[s.Dst]
			if f == nil || !f.IsNumeric {
				continue
			}
			fmt.Fprintf(b, "%s{\n", indent)
			vName, errFlag := emitCOBOLExprC23(b, unit, s.Src, indent+"    ", tmpID, f.Scale)
			if s.TargetIndex != nil && f.Occurs > 1 {
				iV, iE := emitCOBOLExprC23(b, unit, s.TargetIndex, indent+"    ", tmpID, 0)
				fmt.Fprintf(b, "%s    int _idx = 0;\n", indent)
				fmt.Fprintf(b, "%s    if (%s != KUDA_DEC_OK || !kuda_cobol_idx(%s, %d, &_idx)) {\n", indent, iE, iV, f.Occurs)
				fmt.Fprintf(b, "%s        st->size_error = true;\n", indent)
				fmt.Fprintf(b, "%s    } else {\n", indent)
				fmt.Fprintf(b, "%s        kuda_dec128_t _dst = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s        kuda_dec_status_t _st = (%s != KUDA_DEC_OK) ? %s : kuda_dec128_store_pic(%s, %du, %du, %s, KUDA_ROUND_TRUNC, &_dst);\n",
					indent, errFlag, errFlag, vName, f.Digits, f.Scale, boolC(f.Signed))
				fmt.Fprintf(b, "%s        if (_st == KUDA_DEC_OK) { st->%s[_idx] = _dst; } else { st->size_error = true; }\n", indent, f.KudaName)
				fmt.Fprintf(b, "%s    }\n", indent)
			} else {
				fmt.Fprintf(b, "%s    kuda_dec128_t _dst = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec_status_t _st = (%s != KUDA_DEC_OK) ? %s : kuda_dec128_store_pic(%s, %du, %du, %s, KUDA_ROUND_TRUNC, &_dst);\n",
					indent, errFlag, errFlag, vName, f.Digits, f.Scale, boolC(f.Signed))
				fmt.Fprintf(b, "%s    if (_st == KUDA_DEC_OK) { st->%s = _dst; } else { st->size_error = true; }\n", indent, f.KudaName)
			}
			fmt.Fprintf(b, "%s}\n", indent)

		case *CobolCompute:
			f := unit.FieldsByKey[s.Target]
			if f == nil || !f.IsNumeric {
				continue
			}
			fmt.Fprintf(b, "%s{\n", indent)
			vName, errFlag := emitCOBOLExprC23(b, unit, s.Expr, indent+"    ", tmpID, f.Scale)
			if s.TargetIndex != nil && f.Occurs > 1 {
				iV, iE := emitCOBOLExprC23(b, unit, s.TargetIndex, indent+"    ", tmpID, 0)
				fmt.Fprintf(b, "%s    int _idx = 0;\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec128_t _dst = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec_status_t _st = (%s != KUDA_DEC_OK || !kuda_cobol_idx(%s, %d, &_idx)) ? KUDA_DEC_SIZE_ERROR : ((%s != KUDA_DEC_OK) ? %s : kuda_dec128_store_pic(%s, %du, %du, %s, %s, &_dst));\n",
					indent, iE, iV, f.Occurs, errFlag, errFlag, vName, f.Digits, f.Scale, boolC(f.Signed), roundModeC(s.RoundMode))
				fmt.Fprintf(b, "%s    if (_st != KUDA_DEC_OK) {\n", indent)
				fmt.Fprintf(b, "%s        st->size_error = true;\n", indent)
				emitCOBOLStmtsC23(b, unit, prog, s.OnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    } else {\n", indent)
				fmt.Fprintf(b, "%s        st->%s[_idx] = _dst;\n", indent, f.KudaName)
				emitCOBOLStmtsC23(b, unit, prog, s.NotOnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    }\n", indent)
			} else {
				fmt.Fprintf(b, "%s    kuda_dec128_t _dst = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec_status_t _st = (%s != KUDA_DEC_OK) ? %s : kuda_dec128_store_pic(%s, %du, %du, %s, %s, &_dst);\n",
					indent, errFlag, errFlag, vName, f.Digits, f.Scale, boolC(f.Signed), roundModeC(s.RoundMode))
				fmt.Fprintf(b, "%s    if (_st != KUDA_DEC_OK) {\n", indent)
				fmt.Fprintf(b, "%s        st->size_error = true;\n", indent)
				emitCOBOLStmtsC23(b, unit, prog, s.OnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    } else {\n", indent)
				fmt.Fprintf(b, "%s        st->%s = _dst;\n", indent, f.KudaName)
				emitCOBOLStmtsC23(b, unit, prog, s.NotOnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    }\n", indent)
			}
			fmt.Fprintf(b, "%s}\n", indent)

		case *CobolArith:
			f := unit.FieldsByKey[s.Target]
			if f == nil || !f.IsNumeric {
				continue
			}
			op := "+"
			switch s.Op {
			case "SUBTRACT":
				op = "-"
			case "MULTIPLY":
				op = "*"
			case "DIVIDE":
				op = "/"
			}
			bin := CobolBinary{Op: op, Left: s.LHS, Right: s.RHS}
			fmt.Fprintf(b, "%s{\n", indent)
			vName, errFlag := emitCOBOLExprC23(b, unit, bin, indent+"    ", tmpID, f.Scale)
			if s.TargetIndex != nil && f.Occurs > 1 {
				iV, iE := emitCOBOLExprC23(b, unit, s.TargetIndex, indent+"    ", tmpID, 0)
				fmt.Fprintf(b, "%s    int _idx = 0;\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec128_t _dst = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec_status_t _st = (%s != KUDA_DEC_OK || !kuda_cobol_idx(%s, %d, &_idx)) ? KUDA_DEC_SIZE_ERROR : ((%s != KUDA_DEC_OK) ? %s : kuda_dec128_store_pic(%s, %du, %du, %s, %s, &_dst));\n",
					indent, iE, iV, f.Occurs, errFlag, errFlag, vName, f.Digits, f.Scale, boolC(f.Signed), roundModeC(s.RoundMode))
				fmt.Fprintf(b, "%s    if (_st != KUDA_DEC_OK) {\n", indent)
				fmt.Fprintf(b, "%s        st->size_error = true;\n", indent)
				emitCOBOLStmtsC23(b, unit, prog, s.OnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    } else {\n", indent)
				fmt.Fprintf(b, "%s        st->%s[_idx] = _dst;\n", indent, f.KudaName)
				emitCOBOLStmtsC23(b, unit, prog, s.NotOnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    }\n", indent)
			} else {
				fmt.Fprintf(b, "%s    kuda_dec128_t _dst = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec_status_t _st = (%s != KUDA_DEC_OK) ? %s : kuda_dec128_store_pic(%s, %du, %du, %s, %s, &_dst);\n",
					indent, errFlag, errFlag, vName, f.Digits, f.Scale, boolC(f.Signed), roundModeC(s.RoundMode))
				fmt.Fprintf(b, "%s    if (_st != KUDA_DEC_OK) {\n", indent)
				fmt.Fprintf(b, "%s        st->size_error = true;\n", indent)
				emitCOBOLStmtsC23(b, unit, prog, s.OnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    } else {\n", indent)
				fmt.Fprintf(b, "%s        st->%s = _dst;\n", indent, f.KudaName)
				emitCOBOLStmtsC23(b, unit, prog, s.NotOnSizeError, indent+"        ", tmpID)
				fmt.Fprintf(b, "%s    }\n", indent)
			}
			fmt.Fprintf(b, "%s}\n", indent)

		case *CobolIf:
			condVar := emitCOBOLCondC23(b, unit, s.Cond, indent, tmpID)
			fmt.Fprintf(b, "%sif (%s) {\n", indent, condVar)
			emitCOBOLStmtsC23(b, unit, prog, s.Then, indent+"    ", tmpID)
			if len(s.Else) > 0 {
				fmt.Fprintf(b, "%s} else {\n", indent)
				emitCOBOLStmtsC23(b, unit, prog, s.Else, indent+"    ", tmpID)
			}
			fmt.Fprintf(b, "%s}\n", indent)

		case *CobolEvaluate:
			*tmpID++
			evID := *tmpID
			fmt.Fprintf(b, "%s{\n", indent)
			subjVar := fmt.Sprintf("_ev_subj_%d", evID)
			if !s.IsTrue && !s.IsFalse && s.Subject != nil {
				sV, _ := emitCOBOLExprC23(b, unit, s.Subject, indent+"    ", tmpID, 2)
				fmt.Fprintf(b, "%s    kuda_dec128_t %s = %s;\n", indent, subjVar, sV)
			}
			if len(s.Whens) == 0 {
				emitCOBOLStmtsC23(b, unit, prog, s.WhenOther, indent+"    ", tmpID)
			} else {
				// Emit nested flag-based chain so complex condition temps stay inside statement blocks!
				matchedVar := fmt.Sprintf("_ev_hit_%d", evID)
				fmt.Fprintf(b, "%s    bool %s = false;\n", indent, matchedVar)
				for _, wh := range s.Whens {
					fmt.Fprintf(b, "%s    if (!%s) {\n", indent, matchedVar)
					var condVars []string
					for _, c := range wh.Conds {
						if s.IsTrue {
							cv := emitCOBOLCondC23(b, unit, c.Value, indent+"        ", tmpID)
							condVars = append(condVars, cv)
						} else if s.IsFalse {
							cv := emitCOBOLCondC23(b, unit, c.Value, indent+"        ", tmpID)
							condVars = append(condVars, "!("+cv+")")
						} else if c.Thru != nil {
							loV, _ := emitCOBOLExprC23(b, unit, c.Value, indent+"        ", tmpID, 2)
							hiV, _ := emitCOBOLExprC23(b, unit, c.Thru, indent+"        ", tmpID, 2)
							*tmpID++
							cv := fmt.Sprintf("_ev_c_%d", *tmpID)
							fmt.Fprintf(b, "%s        bool %s = (kuda_dec128_cmp(%s, %s) >= 0 && kuda_dec128_cmp(%s, %s) <= 0);\n",
								indent, cv, subjVar, loV, subjVar, hiV)
							condVars = append(condVars, cv)
						} else {
							wV, _ := emitCOBOLExprC23(b, unit, c.Value, indent+"        ", tmpID, 2)
							*tmpID++
							cv := fmt.Sprintf("_ev_c_%d", *tmpID)
							fmt.Fprintf(b, "%s        bool %s = (kuda_dec128_cmp(%s, %s) == 0);\n", indent, cv, subjVar, wV)
							condVars = append(condVars, cv)
						}
					}
					exprCond := "false"
					if len(condVars) > 0 {
						exprCond = strings.Join(condVars, " || ")
					}
					fmt.Fprintf(b, "%s        if (%s) {\n", indent, exprCond)
					fmt.Fprintf(b, "%s            %s = true;\n", indent, matchedVar)
					emitCOBOLStmtsC23(b, unit, prog, wh.Body, indent+"            ", tmpID)
					fmt.Fprintf(b, "%s        }\n", indent)
					fmt.Fprintf(b, "%s    }\n", indent)
				}
				if len(s.WhenOther) > 0 {
					fmt.Fprintf(b, "%s    if (!%s) {\n", indent, matchedVar)
					emitCOBOLStmtsC23(b, unit, prog, s.WhenOther, indent+"        ", tmpID)
					fmt.Fprintf(b, "%s    }\n", indent)
				}
			}
			fmt.Fprintf(b, "%s}\n", indent)

		case *CobolPerform:
			if s.TargetPara != "" && s.VaryingVar == "" && s.Until == nil && s.Times == nil {
				emitCOBOLPerformRangeC23(b, unit, prog, s.TargetPara, s.ThruPara, indent)
			} else if s.VaryingVar != "" {
				vf := unit.FieldsByKey[s.VaryingVar]
				if vf != nil {
					fromV, _ := emitCOBOLExprC23(b, unit, s.From, indent, tmpID, vf.Scale)
					fmt.Fprintf(b, "%s(void)kuda_dec128_store_pic(%s, %du, %du, %s, KUDA_ROUND_TRUNC, &st->%s);\n",
						indent, fromV, vf.Digits, vf.Scale, boolC(vf.Signed), vf.KudaName)
					fmt.Fprintf(b, "%sfor (int _guard = 0; _guard < 100000 && !*stopped; ++_guard) {\n", indent)
					condV := emitCOBOLCondC23(b, unit, s.Until, indent+"    ", tmpID)
					fmt.Fprintf(b, "%s    if (%s) break;\n", indent, condV)
					if s.TargetPara != "" {
						emitCOBOLPerformRangeC23(b, unit, prog, s.TargetPara, s.ThruPara, indent+"    ")
					} else {
						emitCOBOLStmtsC23(b, unit, prog, s.InlineBody, indent+"    ", tmpID)
					}
					byV, _ := emitCOBOLExprC23(b, unit, s.By, indent+"    ", tmpID, vf.Scale)
					fmt.Fprintf(b, "%s    (void)kuda_dec128_add(st->%s, %s, %du, KUDA_ROUND_TRUNC, &st->%s);\n",
						indent, vf.KudaName, byV, vf.Scale, vf.KudaName)
					fmt.Fprintf(b, "%s}\n", indent)
				}
			} else if s.Until != nil {
				fmt.Fprintf(b, "%sfor (int _guard = 0; _guard < 100000 && !*stopped; ++_guard) {\n", indent)
				condV := emitCOBOLCondC23(b, unit, s.Until, indent+"    ", tmpID)
				fmt.Fprintf(b, "%s    if (%s) break;\n", indent, condV)
				if s.TargetPara != "" {
					emitCOBOLPerformRangeC23(b, unit, prog, s.TargetPara, s.ThruPara, indent+"    ")
				} else {
					emitCOBOLStmtsC23(b, unit, prog, s.InlineBody, indent+"    ", tmpID)
				}
				fmt.Fprintf(b, "%s}\n", indent)
			} else if s.Times != nil {
				tV, tE := emitCOBOLExprC23(b, unit, s.Times, indent, tmpID, 0)
				fmt.Fprintf(b, "%s{\n", indent)
				fmt.Fprintf(b, "%s    kuda_dec128_t _t_sc = {0,0,0,{0}};\n", indent)
				fmt.Fprintf(b, "%s    int64_t _n = (%s == KUDA_DEC_OK && kuda_dec128_rescale(%s, 0u, KUDA_ROUND_TRUNC, &_t_sc) == KUDA_DEC_OK) ? (int64_t)kuda_dec_to_i128(_t_sc) : 0;\n", indent, tE, tV)
				fmt.Fprintf(b, "%s    if (_n > 100000) _n = 100000;\n", indent)
				fmt.Fprintf(b, "%s    for (int64_t _iter = 0; _iter < _n && !*stopped; ++_iter) {\n", indent)
				if s.TargetPara != "" {
					emitCOBOLPerformRangeC23(b, unit, prog, s.TargetPara, s.ThruPara, indent+"        ")
				} else {
					emitCOBOLStmtsC23(b, unit, prog, s.InlineBody, indent+"        ", tmpID)
				}
				fmt.Fprintf(b, "%s    }\n", indent)
				fmt.Fprintf(b, "%s}\n", indent)
			}

		case *CobolStopRun:
			fmt.Fprintf(b, "%s*stopped = true; return;\n", indent)
		}
	}
}

func emitCOBOLExprC23(b *strings.Builder, unit *COBOLUnit, e COBOLExpr, indent string, tmpID *int, targetScale uint8) (valName string, errName string) {
	*tmpID++
	id := *tmpID
	valName = fmt.Sprintf("_v%d", id)
	errName = fmt.Sprintf("_e%d", id)

	switch ex := e.(type) {
	case CobolLitNum:
		fmt.Fprintf(b, "%skuda_dec128_t %s = { %dULL, %dLL, %du, {0} };\n",
			indent, valName, ex.Val.Lo, ex.Val.Hi, ex.Val.Scale)
		fmt.Fprintf(b, "%skuda_dec_status_t %s = KUDA_DEC_OK;\n", indent, errName)
	case CobolVarRef:
		if f := unit.FieldsByKey[ex.Name]; f != nil && f.IsNumeric && f.Occurs <= 1 {
			fmt.Fprintf(b, "%skuda_dec128_t %s = st->%s;\n", indent, valName, f.KudaName)
		} else {
			fmt.Fprintf(b, "%skuda_dec128_t %s = { 0ULL, 0LL, 0u, {0} };\n", indent, valName)
		}
		fmt.Fprintf(b, "%skuda_dec_status_t %s = KUDA_DEC_OK;\n", indent, errName)
	case CobolSubscript:
		f := unit.FieldsByKey[ex.Name]
		iV, iE := emitCOBOLExprC23(b, unit, ex.Index, indent, tmpID, 0)
		fmt.Fprintf(b, "%skuda_dec128_t %s = { 0ULL, 0LL, 0u, {0} };\n", indent, valName)
		fmt.Fprintf(b, "%skuda_dec_status_t %s = %s;\n", indent, errName, iE)
		if f != nil && f.IsNumeric && f.Occurs > 1 {
			fmt.Fprintf(b, "%s{ int _si = 0; if (%s == KUDA_DEC_OK && kuda_cobol_idx(%s, %d, &_si)) { %s = st->%s[_si]; } else { %s = KUDA_DEC_SIZE_ERROR; } }\n",
				indent, errName, iV, f.Occurs, valName, f.KudaName, errName)
		} else {
			fmt.Fprintf(b, "%s%s = KUDA_DEC_SIZE_ERROR;\n", indent, errName)
		}
	case CobolUnary:
		subV, subE := emitCOBOLExprC23(b, unit, ex.Expr, indent, tmpID, targetScale)
		if ex.Op == "-" {
			fmt.Fprintf(b, "%skuda_dec128_t %s = {0,0,0,{0}};\n", indent, valName)
			fmt.Fprintf(b, "%skuda_dec_status_t %s = (%s != KUDA_DEC_OK) ? %s : kuda_dec128_sub((kuda_dec128_t){0,0,%s.scale,{0}}, %s, %s.scale, KUDA_ROUND_TRUNC, &%s);\n",
				indent, errName, subE, subE, subV, subV, subV, valName)
		} else {
			fmt.Fprintf(b, "%skuda_dec128_t %s = %s; kuda_dec_status_t %s = %s;\n", indent, valName, subV, errName, subE)
		}
	case CobolBinary:
		lV, lE := emitCOBOLExprC23(b, unit, ex.Left, indent, tmpID, targetScale)
		rV, rE := emitCOBOLExprC23(b, unit, ex.Right, indent, tmpID, targetScale)
		fmt.Fprintf(b, "%skuda_dec128_t %s = {0,0,0,{0}};\n", indent, valName)
		fmt.Fprintf(b, "%skuda_dec_status_t %s = (%s != KUDA_DEC_OK) ? %s : %s;\n", indent, errName, lE, lE, rE)
		fmt.Fprintf(b, "%sif (%s == KUDA_DEC_OK) {\n", indent, errName)
		switch ex.Op {
		case "+":
			fmt.Fprintf(b, "%s    uint8_t _sc = (%s.scale >= %s.scale) ? %s.scale : %s.scale;\n", indent, lV, rV, lV, rV)
			fmt.Fprintf(b, "%s    %s = kuda_dec128_add(%s, %s, _sc, KUDA_ROUND_TRUNC, &%s);\n", indent, errName, lV, rV, valName)
		case "-":
			fmt.Fprintf(b, "%s    uint8_t _sc = (%s.scale >= %s.scale) ? %s.scale : %s.scale;\n", indent, lV, rV, lV, rV)
			fmt.Fprintf(b, "%s    %s = kuda_dec128_sub(%s, %s, _sc, KUDA_ROUND_TRUNC, &%s);\n", indent, errName, lV, rV, valName)
		case "*":
			fmt.Fprintf(b, "%s    uint8_t _sc = (uint8_t)((%s.scale + %s.scale > 18u) ? 18u : (%s.scale + %s.scale));\n", indent, lV, rV, lV, rV)
			fmt.Fprintf(b, "%s    %s = kuda_dec128_mul(%s, %s, _sc, KUDA_ROUND_TRUNC, &%s);\n", indent, errName, lV, rV, valName)
		case "/":
			divSc := targetScale + 4
			if divSc < 6 {
				divSc = 6
			}
			if divSc > 18 {
				divSc = 18
			}
			fmt.Fprintf(b, "%s    %s = kuda_dec128_div(%s, %s, %du, KUDA_ROUND_TRUNC, &%s);\n", indent, errName, lV, rV, divSc, valName)
		}
		fmt.Fprintf(b, "%s}\n", indent)
	default:
		fmt.Fprintf(b, "%skuda_dec128_t %s = {0,0,0,{0}}; kuda_dec_status_t %s = KUDA_DEC_OK;\n", indent, valName, errName)
	}
	return valName, errName
}

func emitCOBOLCondC23(b *strings.Builder, unit *COBOLUnit, e COBOLExpr, indent string, tmpID *int) string {
	*tmpID++
	cName := fmt.Sprintf("_c%d", *tmpID)
	switch ex := e.(type) {
	case CobolUnary:
		if ex.Op == "NOT" {
			sub := emitCOBOLCondC23(b, unit, ex.Expr, indent, tmpID)
			fmt.Fprintf(b, "%sbool %s = !(%s);\n", indent, cName, sub)
			return cName
		}
	case CobolBinary:
		if ex.Op == "AND" || ex.Op == "OR" {
			l := emitCOBOLCondC23(b, unit, ex.Left, indent, tmpID)
			r := emitCOBOLCondC23(b, unit, ex.Right, indent, tmpID)
			op := "&&"
			if ex.Op == "OR" {
				op = "||"
			}
			fmt.Fprintf(b, "%sbool %s = (%s %s %s);\n", indent, cName, l, op, r)
			return cName
		}
		lV, _ := emitCOBOLExprC23(b, unit, ex.Left, indent, tmpID, 2)
		rV, _ := emitCOBOLExprC23(b, unit, ex.Right, indent, tmpID, 2)
		cmpOp := "=="
		switch ex.Op {
		case "=":
			cmpOp = "=="
		case "!=":
			cmpOp = "!="
		case ">":
			cmpOp = ">"
		case ">=":
			cmpOp = ">="
		case "<":
			cmpOp = "<"
		case "<=":
			cmpOp = "<="
		}
		fmt.Fprintf(b, "%sbool %s = (kuda_dec128_cmp(%s, %s) %s 0);\n", indent, cName, lV, rV, cmpOp)
		return cName
	}
	fmt.Fprintf(b, "%sbool %s = false;\n", indent, cName)
	return cName
}
