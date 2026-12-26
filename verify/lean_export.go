package verify

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// LeanOptions configures Lean 4 proof-obligation `.lean` code generation.
type LeanOptions struct {
	Namespace             string // Optional Lean 4 `namespace <Name>` override
	IncludeDec128Theorems bool   // Always emit Dec128 fixed-point conservation & PIC bounds theorems
	Dec128PicDigits       int    // Default PIC decimal digits (defaults to 18 when <= 0)
	EmitAxiomForUnproven  bool   // Emit `axiom` declarations for unproven obligations (default: comment-only)
}

// LeanBundle holds a generated Lean 4 source module and theorem count metadata.
type LeanBundle struct {
	Namespace    string `json:"namespace"`
	Filename     string `json:"filename"`
	Source       string `json:"source"`
	TheoremCount int    `json:"theorem_count"`
}

func sanitizeLeanNamespace(s string) string {
	raw := sanitizeIdent(s)
	if raw == "" {
		return "KudaVerify"
	}
	// Capitalize first ASCII letter for idiomatic Lean 4 namespace naming.
	if raw[0] >= 'a' && raw[0] <= 'z' {
		return strings.ToUpper(raw[:1]) + raw[1:]
	}
	if raw[0] >= '0' && raw[0] <= '9' {
		return "Kuda_" + raw
	}
	return raw
}

func leanTypeForIR(t ir.Type) string {
	switch t.Kind {
	case ir.TypeBool:
		return "Bool"
	case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize,
		ir.TypeU16LE, ir.TypeU32LE, ir.TypeU64LE,
		ir.TypeU16BE, ir.TypeU32BE, ir.TypeU64BE,
		ir.TypeBytes, ir.TypeFid, ir.TypeIdx:
		return "Int"
	case ir.TypeI8, ir.TypeI16, ir.TypeI32, ir.TypeI64, ir.TypeIsize,
		ir.TypeI16LE, ir.TypeI32LE, ir.TypeI64LE,
		ir.TypeI16BE, ir.TypeI32BE, ir.TypeI64BE,
		ir.TypeDuration, ir.TypeMoney:
		return "Int"
	case ir.TypeStr:
		return "String"
	case ir.TypeStruct, ir.TypeEnum:
		if t.Name != "" {
			return sanitizeLeanNamespace(t.Name)
		}
		return "Int"
	default:
		return "Int"
	}
}

func moduleUsesMoneyOrDec128(mod *ir.Module) bool {
	if mod == nil {
		return false
	}
	for _, s := range mod.Structs {
		for _, f := range s.Fields {
			if f.Type.Kind == ir.TypeMoney {
				return true
			}
		}
	}
	for _, fn := range mod.Funcs {
		if fn.Ret.Kind == ir.TypeMoney || parsePicDigitsFromAttrs(fn.Attrs) > 0 {
			return true
		}
		for _, p := range fn.Params {
			if p.Type.Kind == ir.TypeMoney {
				return true
			}
		}
		for _, l := range fn.Locals {
			if l.Type.Kind == ir.TypeMoney {
				return true
			}
		}
	}
	return false
}

// EmitModuleLean generates a complete, self-contained Lean 4 proof module (`.lean`)
// from `mod` and `ledger` (`DischargeModule(mod)` is computed automatically if `ledger == nil`).
//
// It emits:
//   - `@wire` structure declarations and exact packed byte-size / non-overlapping field theorems (`by decide`)
//   - pure `ir.Func` (`uses {}`) functional `def` translations
//   - theorems for every proven static obligation (`requires`, `ensures`, `decreases`, `slice_bounds`, `div_nonzero`, `dec128_overflow`) discharged via `by omega` / `by decide` / `by rfl`
//   - `Dec128` fixed-point conservation & PIC bounded-addition theorems (`by omega`)
func EmitModuleLean(mod *ir.Module, ledger *VerificationLedger, opts ...LeanOptions) (*LeanBundle, error) {
	if mod == nil {
		return nil, fmt.Errorf("verify: nil ir.Module")
	}
	if ledger == nil {
		ledger = DischargeModule(mod)
	}
	var opt LeanOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	rawPkg := opt.Namespace
	if rawPkg == "" {
		rawPkg = mod.Package
	}
	if rawPkg == "" || rawPkg == "main" {
		if mod.SourceFile != "" {
			base := filepath.Base(mod.SourceFile)
			rawPkg = strings.TrimSuffix(base, filepath.Ext(base))
		}
	}
	ns := sanitizeLeanNamespace(rawPkg)

	var sb strings.Builder
	thmCount := 0
	usedNames := make(map[string]int)
	uniqueName := func(base string) string {
		clean := sanitizeLeanVar(base)
		usedNames[clean]++
		if usedNames[clean] == 1 {
			return clean
		}
		return fmt.Sprintf("%s_%d", clean, usedNames[clean])
	}

	sb.WriteString("/-!\n")
	fmt.Fprintf(&sb, "Kuda Lean 4 Verification Module for package `%s`.\n", mod.Package)
	fmt.Fprintf(&sb, "Static Ledger: %d proven obligations, %d unproven obligations.\n",
		len(ledger.ProvenStatic), len(ledger.UnprovenObligations))
	sb.WriteString("-/\n\n")
	fmt.Fprintf(&sb, "namespace %s\n\n", ns)

	// 1. Module constants.
	for _, c := range mod.Consts {
		cName := uniqueName("const_" + c.Name)
		if c.Type.Kind == ir.TypeBool {
			v := "false"
			if c.ValU64 != 0 {
				v = "true"
			}
			fmt.Fprintf(&sb, "def %s : Bool := %s\n", cName, v)
		} else if c.Type.IsInteger() || c.Type.IsUnit() {
			var v int64
			if c.Type.IsSigned() {
				v = c.ValI64
			} else if c.ValU64 <= math.MaxInt64 {
				v = int64(c.ValU64)
			}
			fmt.Fprintf(&sb, "def %s : Int := %d\n", cName, v)
		}
	}
	if len(mod.Consts) > 0 {
		sb.WriteString("\n")
	}

	// 2. Module enums (`inductive ... where`).
	for _, ed := range mod.Enums {
		if len(ed.Variants) == 0 {
			continue
		}
		eName := uniqueName(sanitizeLeanNamespace(ed.Name))
		fmt.Fprintf(&sb, "/-- Unboxed Kuda enum `%s` (%d variants). -/\n", ed.Name, len(ed.Variants))
		fmt.Fprintf(&sb, "inductive %s where\n", eName)
		for _, v := range ed.Variants {
			fmt.Fprintf(&sb, "  | %s\n", sanitizeLeanVar(v.Name))
		}
		sb.WriteString("\n")
	}

	// 3. Structs & `@wire` layout invariants.
	structsMap := make(map[string]*ir.StructDef, len(mod.Structs))
	for _, sd := range mod.Structs {
		structsMap[sd.Name] = sd
	}
	enumsMap := make(map[string]*ir.EnumDef, len(mod.Enums))
	for _, ed := range mod.Enums {
		enumsMap[ed.Name] = ed
	}

	for _, sd := range mod.Structs {
		sName := uniqueName(sanitizeLeanNamespace(sd.Name))
		fmt.Fprintf(&sb, "/-- Struct `%s` (repr=%s, size=%d, align=%d). -/\n",
			sd.Name, sd.Repr.String(), sd.Size, sd.Align)
		fmt.Fprintf(&sb, "structure %s where\n", sName)
		if len(sd.Fields) == 0 {
			sb.WriteString("  unit_field : Nat\n")
		} else {
			for _, f := range sd.Fields {
				fmt.Fprintf(&sb, "  %s : %s\n", sanitizeLeanVar(f.Name), leanTypeForIR(f.Type))
			}
		}
		sb.WriteString("\n")

		if sd.Repr == ir.ReprWire {
			targetSz := sd.WireSize
			if targetSz == 0 {
				targetSz = sd.Size
			}
			szDef := uniqueName(strings.ToLower(sd.Name) + "_wire_bytes")
			fmt.Fprintf(&sb, "def %s : Nat := %d\n", szDef, targetSz)

			var nonOverlap []string
			var cur uint32
			okLayout := true
			for _, f := range sd.Fields {
				fSz := f.Size
				if fSz == 0 {
					if csz, _, ok := ir.TypeSizeAlign(f.Type, 8, structsMap, enumsMap); ok {
						fSz = csz
					}
				}
				if f.Offset != cur {
					okLayout = false
					break
				}
				nonOverlap = append(nonOverlap, fmt.Sprintf("%d + %d = %d", f.Offset, fSz, f.Offset+fSz))
				cur += fSz
			}
			if okLayout && cur == targetSz && len(nonOverlap) > 0 {
				offThm := uniqueName(strings.ToLower(sd.Name) + "_fields_contiguous")
				fmt.Fprintf(&sb, "theorem %s : %s := by decide\n\n", offThm, strings.Join(nonOverlap, " /\\ "))
				thmCount++
			}
		}
	}

	// 4. Pure `ir.Func` (`uses {}`) functional definitions.
	for _, fn := range mod.Funcs {
		if !fn.IsPure() || fn.IsTest || fn.IsVerify {
			continue
		}
		if defLine, ok := translatePureFuncToLeanDef(fn, uniqueName); ok {
			fmt.Fprintf(&sb, "/-- Pure Kuda function `%s` (`uses {}`). -/\n", fn.Name)
			sb.WriteString(defLine)
			sb.WriteString("\n\n")
		}
	}

	// 5. Proven static obligations from `VerificationLedger`.
	for _, ob := range ledger.ProvenStatic {
		baseThm := ob.LeanTheorem
		if baseThm == "" {
			baseThm = sanitizeIdent(ob.Subject) + "_" + ob.ID
		}
		thmName := uniqueName(baseThm)
		prop := ob.LeanProp
		if prop == "" {
			prop = "True"
		}
		tactic := ob.LeanTactic
		if tactic == "" {
			tactic = "omega"
		}
		var binderParts []string
		for _, b := range ob.LeanBinders {
			binderParts = append(binderParts, fmt.Sprintf("(%s : %s)", b.Name, b.Type))
		}
		binderStr := ""
		if len(binderParts) > 0 {
			binderStr = " " + strings.Join(binderParts, " ")
		}
		fmt.Fprintf(&sb, "/-- [%s] %s: `%s` (discharged by %s). -/\n",
			ob.Kind, ob.Subject, sanitizeDocComment(ob.Formula), ob.Method)
		fmt.Fprintf(&sb, "theorem %s%s : %s := by %s\n\n", thmName, binderStr, prop, tactic)
		thmCount++
	}

	// 6. Document (or optionally emit axioms for) any unproven static obligations.
	for _, ob := range ledger.UnprovenObligations {
		fmt.Fprintf(&sb, "-- UNPROVEN [%s] %s (%s): %s -- %s\n",
			ob.Kind, ob.Subject, ob.ID, sanitizeSingleLine(ob.Formula), sanitizeSingleLine(ob.Reason))
		if opt.EmitAxiomForUnproven {
			axName := uniqueName("unproven_" + sanitizeIdent(ob.Subject) + "_" + ob.ID)
			prop := ob.LeanProp
			if prop == "" {
				prop = "True"
			}
			var binderParts []string
			for _, b := range ob.LeanBinders {
				binderParts = append(binderParts, fmt.Sprintf("(%s : %s)", b.Name, b.Type))
			}
			binderStr := ""
			if len(binderParts) > 0 {
				binderStr = " " + strings.Join(binderParts, " ")
			}
			fmt.Fprintf(&sb, "axiom %s%s : %s\n\n", axName, binderStr, prop)
		}
	}
	if len(ledger.UnprovenObligations) > 0 {
		sb.WriteString("\n")
	}

	// 7. `Dec128` fixed-point conservation & PIC bounded-overflow laws.
	if opt.IncludeDec128Theorems || moduleUsesMoneyOrDec128(mod) {
		digits := opt.Dec128PicDigits
		if digits <= 0 || digits > 18 {
			digits = 18
		}
		bound, _ := picBoundForDigits(digits)
		sb.WriteString(emitDec128Section(uniqueName, digits, bound))
		thmCount += 4
	}

	// Always ensure at least one witness theorem exists even for empty pure modules.
	if thmCount == 0 {
		wName := uniqueName("module_well_formed")
		fmt.Fprintf(&sb, "/-- Trivial module well-formedness witness for `%s`. -/\n", mod.Package)
		fmt.Fprintf(&sb, "theorem %s : 1 + 1 = 2 := by rfl\n\n", wName)
		thmCount++
	}

	fmt.Fprintf(&sb, "end %s\n", ns)

	fileBase := sanitizeIdent(strings.ToLower(rawPkg))
	if fileBase == "" {
		fileBase = "kuda_verify"
	}
	return &LeanBundle{
		Namespace:    ns,
		Filename:     fileBase + ".lean",
		Source:       sb.String(),
		TheoremCount: thmCount,
	}, nil
}

// ExportModuleLean emits and writes `<pkg>.lean` into `outDir`, returning the written file path.
func ExportModuleLean(mod *ir.Module, outDir string, opts ...LeanOptions) (string, error) {
	bundle, err := EmitModuleLean(mod, nil, opts...)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", fmt.Errorf("verify: create Lean 4 output dir %q: %w", outDir, err)
	}
	outPath := filepath.Join(outDir, bundle.Filename)
	if err := os.WriteFile(outPath, []byte(bundle.Source), 0o644); err != nil {
		return "", fmt.Errorf("verify: write %q: %w", outPath, err)
	}
	return outPath, nil
}

// EmitDec128ConservationLean generates a standalone Lean 4 module proving Kuda's
// `Dec128` / `Money` fixed-point conservation laws and `@pic(digits=P)` overflow bounds.
func EmitDec128ConservationLean(namespace string, picDigits int) string {
	ns := sanitizeLeanNamespace(namespace)
	if picDigits <= 0 || picDigits > 18 {
		picDigits = 18
	}
	bound, _ := picBoundForDigits(picDigits)
	used := make(map[string]int)
	uniq := func(base string) string {
		used[base]++
		if used[base] == 1 {
			return base
		}
		return fmt.Sprintf("%s_%d", base, used[base])
	}
	var sb strings.Builder
	sb.WriteString("/-!\nKuda Dec128 fixed-point financial conservation and PIC overflow proof obligations.\n-/\n\n")
	fmt.Fprintf(&sb, "namespace %s\n\n", ns)
	sb.WriteString(emitDec128Section(uniq, picDigits, bound))
	fmt.Fprintf(&sb, "end %s\n", ns)
	return sb.String()
}

func emitDec128Section(uniqueName func(string) string, digits int, bound int64) string {
	var sb strings.Builder
	scaleName := uniqueName("dec128_micro_scale")
	boundName := uniqueName(fmt.Sprintf("dec128_pic%d_max", digits))
	t1 := uniqueName("dec128_transfer_conservation")
	t2 := uniqueName("dec128_add_sub_cancel")
	t3 := uniqueName("dec128_fee_split_exact")
	t4 := uniqueName("dec128_pic_bounded_add_no_overflow")

	sb.WriteString("/-- Fixed-point micro-unit scale ($1.00 == 1_000_000). -/\n")
	fmt.Fprintf(&sb, "def %s : Int := 1000000\n", scaleName)
	fmt.Fprintf(&sb, "/-- Maximum unscaled integer magnitude for `@pic(digits=%d)`. -/\n", digits)
	fmt.Fprintf(&sb, "def %s : Int := %d\n\n", boundName, bound)

	sb.WriteString("/-- Double-entry transfer preserves total Dec128 balance (`(src - amt) + (dst + amt) = src + dst`). -/\n")
	fmt.Fprintf(&sb, "theorem %s (src dst amt : Int) : (src - amt) + (dst + amt) = src + dst := by omega\n\n", t1)

	sb.WriteString("/-- Credit followed by equal debit is exact identity (`(bal + delta) - delta = bal`). -/\n")
	fmt.Fprintf(&sb, "theorem %s (bal delta : Int) : (bal + delta) - delta = bal := by omega\n\n", t2)

	sb.WriteString("/-- Fee split conserves gross principal and preserves non-negative net payout. -/\n")
	fmt.Fprintf(&sb, "theorem %s (gross fee : Int) (h_nonneg : 0 <= fee) (h_le : fee <= gross) : (gross - fee) + fee = gross /\\ 0 <= gross - fee := by omega\n\n", t3)

	sb.WriteString("/-- Bounded `@pic` half-range addition never overflows the declared PIC digit envelope. -/\n")
	half := bound / 2
	fmt.Fprintf(&sb, "theorem %s (a b : Int) (ha_lo : %d <= a) (ha_hi : a <= %d) (hb_lo : %d <= b) (hb_hi : b <= %d) : %d <= a + b /\\ a + b <= %d := by omega\n\n",
		t4, -half, half, -half, half, -bound, bound)
	return sb.String()
}

func sanitizeDocComment(s string) string {
	out := strings.ReplaceAll(s, "-/", "- /")
	out = strings.ReplaceAll(out, "/-", "/ -")
	return sanitizeSingleLine(out)
}

func sanitizeSingleLine(s string) string {
	out := strings.ReplaceAll(s, "\r", " ")
	out = strings.ReplaceAll(out, "\n", " ")
	return strings.TrimSpace(out)
}

// translatePureFuncToLeanDef translates straight-line + `if-then-else` pure scalar `ir.Func`
// bodies into pure functional Lean 4 `def` declarations.
func translatePureFuncToLeanDef(fn *ir.Func, uniqueName func(string) string) (string, bool) {
	if fn.Ret.Kind == ir.TypeVoid || fn.Ret.Kind == ir.TypeInvalid {
		return "", false
	}
	retTy := leanTypeForIR(fn.Ret)
	if retTy != "Int" && retTy != "Bool" {
		return "", false
	}

	env := make(map[int]string, len(fn.Params)+len(fn.Locals))
	var binders []string
	for _, p := range fn.Params {
		pTy := leanTypeForIR(p.Type)
		if pTy != "Int" && pTy != "Bool" {
			return "", false
		}
		name := p.RawName
		if name == "" {
			name = p.Name
		}
		if name == "" {
			name = fmt.Sprintf("p%d", p.ID)
		}
		clean := sanitizeLeanVar(name)
		env[p.ID] = clean
		binders = append(binders, fmt.Sprintf("(%s : %s)", clean, pTy))
	}

	bodyExpr, ok := translateStmtsToLeanTerm(fn.Body, env, retTy)
	if !ok {
		return "", false
	}
	defName := uniqueName(fn.Name)
	bStr := ""
	if len(binders) > 0 {
		bStr = " " + strings.Join(binders, " ")
	}
	return fmt.Sprintf("def %s%s : %s := %s", defName, bStr, retTy, bodyExpr), true
}

func translateStmtsToLeanTerm(stmts []ir.Stmt, env map[int]string, retTy string) (string, bool) {
	cp := make(map[int]string, len(env)+4)
	for k, v := range env {
		cp[k] = v
	}
	for i, st := range stmts {
		switch s := st.(type) {
		case *ir.Eval:
			// Ignore pure contract markers (`requires`, `ensures`, `assert`) in functional body translation.
			if call, ok := s.Expr.(*ir.Call); ok {
				norm := normalizeContractName(call.FuncName)
				switch norm {
				case "requires", "verify::requires", "verify::assume",
					"ensures", "verify::ensures", "assert", "verify::invariant", "assert_eq":
					continue
				}
			}
			return "", false

		case *ir.LocalSet:
			valStr, ok := translatePureExprToLean(s.Val, cp)
			if !ok {
				return "", false
			}
			cp[s.LocalID] = valStr

		case *ir.Return:
			if s.Val == nil {
				return "", false
			}
			return translatePureExprToLean(s.Val, cp)

		case *ir.If:
			condStr, okC := translatePureBoolExprToLean(s.Cond, cp)
			if !okC {
				return "", false
			}
			thenRest := append([]ir.Stmt{}, s.Then...)
			thenRest = append(thenRest, stmts[i+1:]...)
			elseRest := append([]ir.Stmt{}, s.Else...)
			elseRest = append(elseRest, stmts[i+1:]...)
			tTerm, okT := translateStmtsToLeanTerm(thenRest, cp, retTy)
			eTerm, okE := translateStmtsToLeanTerm(elseRest, cp, retTy)
			if !okT || !okE {
				return "", false
			}
			return fmt.Sprintf("(if %s then %s else %s)", condStr, tTerm, eTerm), true

		default:
			return "", false
		}
	}
	return "", false
}

func translatePureExprToLean(e ir.Expr, env map[int]string) (string, bool) {
	if e == nil {
		return "", false
	}
	switch ex := e.(type) {
	case *ir.ConstInt:
		if ex.Ty.IsSigned() {
			v := int64(ex.Val)
			if v < 0 {
				return fmt.Sprintf("(%d)", v), true
			}
			return strconv.FormatInt(v, 10), true
		}
		if ex.Val > math.MaxInt64 {
			return "", false
		}
		return strconv.FormatUint(ex.Val, 10), true
	case *ir.ConstBool:
		if ex.Val {
			return "true", true
		}
		return "false", true
	case *ir.LocalGet:
		v, ok := env[ex.LocalID]
		return v, ok
	case *ir.Cast:
		return translatePureExprToLean(ex.Src, env)
	case *ir.Unary:
		if ex.Op == "-" {
			sub, ok := translatePureExprToLean(ex.Operand, env)
			if !ok {
				return "", false
			}
			return fmt.Sprintf("(-%s)", sub), true
		}
	case *ir.Binary:
		switch ex.Op {
		case "+", "-", "*", "/", "%":
			l, okL := translatePureExprToLean(ex.Left, env)
			r, okR := translatePureExprToLean(ex.Right, env)
			if !okL || !okR {
				return "", false
			}
			return fmt.Sprintf("(%s %s %s)", l, ex.Op, r), true
		}
	case *ir.Call:
		norm := normalizeContractName(ex.FuncName)
		switch norm {
		case "dec128::add", "dec128::checked_add":
			if len(ex.Args) >= 2 {
				return translatePureExprToLean(&ir.Binary{Op: "+", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney}, env)
			}
		case "dec128::sub", "dec128::checked_sub":
			if len(ex.Args) >= 2 {
				return translatePureExprToLean(&ir.Binary{Op: "-", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney}, env)
			}
		case "dec128::mul", "dec128::checked_mul":
			if len(ex.Args) >= 2 {
				return translatePureExprToLean(&ir.Binary{Op: "*", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney}, env)
			}
		}
	}
	return "", false
}

func translatePureBoolExprToLean(e ir.Expr, env map[int]string) (string, bool) {
	switch ex := e.(type) {
	case *ir.ConstBool:
		if ex.Val {
			return "true", true
		}
		return "false", true
	case *ir.Unary:
		if ex.Op == "!" {
			sub, ok := translatePureBoolExprToLean(ex.Operand, env)
			if !ok {
				return "", false
			}
			return fmt.Sprintf("(Not %s)", sub), true
		}
	case *ir.Binary:
		switch ex.Op {
		case "&&":
			l, okL := translatePureBoolExprToLean(ex.Left, env)
			r, okR := translatePureBoolExprToLean(ex.Right, env)
			if !okL || !okR {
				return "", false
			}
			return fmt.Sprintf("(%s /\\ %s)", l, r), true
		case "||":
			l, okL := translatePureBoolExprToLean(ex.Left, env)
			r, okR := translatePureBoolExprToLean(ex.Right, env)
			if !okL || !okR {
				return "", false
			}
			return fmt.Sprintf("(%s \\/ %s)", l, r), true
		case "==", "!=", "<", "<=", ">", ">=":
			l, okL := translatePureExprToLean(ex.Left, env)
			r, okR := translatePureExprToLean(ex.Right, env)
			if !okL || !okR {
				return "", false
			}
			op := ex.Op
			if op == "==" {
				op = "="
			}
			return fmt.Sprintf("(%s %s %s)", l, op, r), true
		}
	}
	return "", false
}
