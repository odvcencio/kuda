package frontend

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// ExplainReport is the machine-readable JSON representation emitted by
// `kuda explain --json`. It never executes user code.
type ExplainReport struct {
	File         string           `json:"file"`
	Package      string           `json:"package"`
	PtrSize      uint32           `json:"ptr_size"`
	Line         int              `json:"line,omitempty"`
	Text         string           `json:"text"`
	FusionProofs []ir.FusionProof `json:"fusion_proofs,omitempty"`
	RejectedOpts []string         `json:"rejected_opts,omitempty"`
}

// ExplainJSON compiles src without executing any user code and returns the
// deterministic JSON explanation (including actual fusion proofs and capture layouts).
func ExplainJSON(filename string, src []byte, line int) ([]byte, error) {
	file, _, err := Parse(filename, src)
	if err != nil {
		return nil, err
	}
	cf, diags := Check(file)
	if len(diags) > 0 {
		return nil, &DiagnosticError{Src: src, Diags: diags}
	}
	rep := ExplainReport{
		File:    filename,
		Package: file.Package,
		PtrSize: cf.PtrSize,
		Line:    line,
		Text:    ExplainChecked(cf, line),
	}
	if mod, _, cerr := Compile(filename, src); cerr == nil && mod != nil {
		for _, fp := range mod.FusionProofs {
			if line <= 0 {
				rep.FusionProofs = append(rep.FusionProofs, fp)
				continue
			}
			if fn := mod.FuncByName(fp.Func); fn != nil {
				if line >= fn.Pos.Line && (fn.EndPos.Line < fn.Pos.Line || line <= fn.EndPos.Line) {
					rep.FusionProofs = append(rep.FusionProofs, fp)
				}
			}
		}
		// Record rejected fusion requests explicitly so explain reflects real pipeline decisions.
		for _, fn := range mod.Funcs {
			wants := false
			for _, a := range fn.Attrs {
				if a == "prove_fused" {
					wants = true
				}
			}
			for _, af := range fn.AssertFacts {
				if af.Field == "fused" && af.Value == "true" {
					wants = true
				}
			}
			if !wants {
				continue
			}
			found := false
			for _, fp := range mod.FusionProofs {
				if fp.Func == fn.Name && fp.Checks.AllPassed() {
					found = true
					break
				}
			}
			if !found {
				rep.RejectedOpts = append(rep.RejectedOpts, fmt.Sprintf("%s: fusion required but no fused pipeline produced", fn.Name))
			}
		}
	}
	return json.MarshalIndent(rep, "", "  ")
}

// Explain parses and checks src, then produces a transparent human- and agent-readable
// explanation of `@derive(...)` expansions, exact `@wire`/`@repr(c)` byte layouts,
// inferred Plan 9 `uses` capability rows, and synthesized sandbox / host-bridge tables.
// When line > 0, output is focused on the declaration enclosing that 1-based line.
func Explain(filename string, src []byte, line int) (string, error) {
	file, _, err := Parse(filename, src)
	if err != nil {
		return "", err
	}
	cf, diags := Check(file)
	if len(diags) > 0 {
		return "", &DiagnosticError{Src: src, Diags: diags}
	}
	return ExplainChecked(cf, line), nil
}

// ExplainChecked renders the explanation for a checked file (all declarations when line <= 0).
func ExplainChecked(cf *CheckedFile, line int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# kuda explain %s (pkg %s, ptr=%dB)\n", cf.File.Filename, cf.File.Package, cf.PtrSize)

	matchesLine := func(start, end ir.Pos) bool {
		if line <= 0 {
			return true
		}
		if end.Line < start.Line {
			return line == start.Line
		}
		return line >= start.Line && line <= end.Line
	}

	found := false
	for _, sd := range cf.StructOrder {
		end := sd.Pos
		for _, astS := range cf.File.Structs {
			if astS.Name == sd.Name {
				end = astS.EndPos
				break
			}
		}
		if !matchesLine(sd.Pos, end) {
			continue
		}
		found = true
		writeStructExplain(&b, sd)
	}

	for _, ed := range cf.EnumOrder {
		end := ed.Pos
		for _, astE := range cf.File.Enums {
			if astE.Name == ed.Name {
				end = astE.EndPos
				break
			}
		}
		if !matchesLine(ed.Pos, end) {
			continue
		}
		found = true
		writeEnumExplain(&b, ed)
	}

	for _, fn := range cf.File.Funcs {
		sig := cf.FnSigs[fn.Name]
		if sig == nil || !matchesLine(fn.Pos, fn.EndPos) {
			continue
		}
		found = true
		writeFuncExplain(&b, sig)
	}

	if !found && line > 0 {
		fmt.Fprintf(&b, "\n(no declaration encloses line %d)\n", line)
	}
	return b.String()
}

func writeStructExplain(b *strings.Builder, s *ir.StructDef) {
	padBytes := s.Size
	for _, f := range s.Fields {
		padBytes -= f.Size
	}
	fmt.Fprintf(b, "\n## struct %s (@repr=%s size=%dB align=%dB padding=%dB)\n",
		s.Name, s.Repr, s.Size, s.Align, padBytes)
	for _, f := range s.Fields {
		fmt.Fprintf(b, "  [%3d..%3d] %-18s : %-12s (size=%d align=%d)\n",
			f.Offset, f.Offset+f.Size, f.Name, f.Type, f.Size, f.Align)
	}
	if len(s.Derives) == 0 {
		return
	}
	fmt.Fprintf(b, "\n### @derive(%s) expansion for %s:\n", strings.Join(s.Derives, ", "), s.Name)
	for _, drv := range s.Derives {
		switch drv {
		case "Eq":
			fmt.Fprintf(b, "func %s_eq(a: %s, b: %s) -> bool {\n    return ", s.Name, s.Name, s.Name)
			for i, f := range s.Fields {
				if i > 0 {
					b.WriteString(" && ")
				}
				fmt.Fprintf(b, "a.%s == b.%s", f.Name, f.Name)
			}
			if len(s.Fields) == 0 {
				b.WriteString("true")
			}
			b.WriteString(";\n}\n")
		case "Wire":
			fmt.Fprintf(b, "const %s_WIRE_SIZE: usize = %d;\n", strings.ToUpper(s.Name), s.Size)
			fmt.Fprintf(b, "func %s_wire_size() -> u32 { return %d; }\n", s.Name, s.Size)
			fmt.Fprintf(b, "func %s_wire_align() -> u32 { return %d; }\n", s.Name, s.Align)
			fmt.Fprintf(b, "func %s_view(raw: []u8) -> !&%s {\n", s.Name, s.Name)
			fmt.Fprintf(b, "    if raw.len < %d { fail 22; }\n", s.Size)
			fmt.Fprintf(b, "    return @at(%s, raw.ptr as u32);\n}\n", s.Name)
		case "Debug":
			fmt.Fprintf(b, "func %s_debug() -> str { return %q; }\n", s.Name, structDebugSummary(s))
			fmt.Fprintf(b, "func %s_debug_fields() -> usize { return %d; }\n", s.Name, len(s.Fields))
		case "Json":
			fmt.Fprintf(b, "func %s_to_json(v: %s, out: []mut u8) -> usize { /* zero-alloc JSON encoder */ }\n", s.Name, s.Name)
			fmt.Fprintf(b, "func %s_json_schema() -> str { return %q; }\n", s.Name, structJSONSchema(s))
		case "Arbitrary":
			fmt.Fprintf(b, "func %s_arbitrary(seed: u64) -> %s { /* deterministic PRNG generator (%d fields) */ }\n",
				s.Name, s.Name, len(s.Fields))
		case "ArbiterFact":
			fmt.Fprintf(b, "// ArbiterFact schema: %s (%d zero-reflection fields)\n", s.Name, len(s.Fields))
		}
	}
}

func writeEnumExplain(b *strings.Builder, e *ir.EnumDef) {
	fmt.Fprintf(b, "\n## enum %s (@repr=%s tag=%dB total=%dB align=%dB payload=%v)\n",
		e.Name, e.Repr, e.TagSize, e.Size, e.Align, e.HasPayload)
	for _, v := range e.Variants {
		fmt.Fprintf(b, "  tag=%-3d %s", v.Discriminant, v.Name)
		if v.PayloadSize > 0 {
			fmt.Fprintf(b, " (payload=%dB align=%dB)", v.PayloadSize, v.PayloadAlign)
		}
		b.WriteByte('\n')
	}
	if len(e.Derives) > 0 {
		fmt.Fprintf(b, "\n### @derive(%s) expansion for %s:\n", strings.Join(e.Derives, ", "), e.Name)
		for _, drv := range e.Derives {
			switch drv {
			case "Eq":
				fmt.Fprintf(b, "func %s_eq(a: %s, b: %s) -> bool { return (a as %s) == (b as %s); }\n",
					e.Name, e.Name, e.Name, e.Repr, e.Repr)
			case "Debug":
				fmt.Fprintf(b, "func %s_debug(v: %s) -> str { /* returns variant label */ }\n", e.Name, e.Name)
				fmt.Fprintf(b, "func %s_debug_fields() -> usize { return %d; }\n", e.Name, len(e.Variants))
			case "Json":
				fmt.Fprintf(b, "func %s_to_json(v: %s, out: []mut u8) -> usize { /* zero-alloc enum JSON encoder */ }\n", e.Name, e.Name)
			}
		}
	}
}

func writeFuncExplain(b *strings.Builder, sig *FnSig) {
	vis := "func"
	params := make([]string, len(sig.Params))
	for i, p := range sig.Params {
		params[i] = fmt.Sprintf("%s: %s", p.RawName, p.Type)
	}
	fmt.Fprintf(b, "\n## %s %s(%s) -> %s [@target(%s)]\n",
		vis, sig.Name, strings.Join(params, ", "), sig.Ret, sig.Targets)

	if len(sig.Uses) == 0 {
		b.WriteString("  uses: (pure — zero external Plan 9 capabilities)\n")
	} else {
		var rows []string
		hasNet := false
		for _, u := range sig.Uses {
			tag := ""
			if u.Inferred {
				tag = " (inferred)"
			}
			rows = append(rows, u.String()+tag)
			if ir.CapPrefixSubsumes("/net", u.Path) {
				hasNet = true
			}
		}
		fmt.Fprintf(b, "  uses: %s\n", strings.Join(rows, ", "))
		if !hasNet {
			b.WriteString("  synthesized sandbox: CLONE_NEWNET + Landlock ABI 3 + Seccomp deny AF_INET/AF_INET6/mount/ptrace/bpf\n")
		} else {
			b.WriteString("  synthesized sandbox: Landlock ABI 3 + Seccomp deny mount/ptrace/bpf (/net permitted)\n")
		}
	}
	if len(sig.AssertFacts) > 0 {
		parts := make([]string, len(sig.AssertFacts))
		for i, af := range sig.AssertFacts {
			parts[i] = fmt.Sprintf("%s %s %s", af.Field, af.Op, af.Value)
		}
		fmt.Fprintf(b, "  @assert_fact: %s\n", strings.Join(parts, ", "))
	}
}
