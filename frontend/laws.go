package frontend

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// TraitLawObligation represents one algebraic law proof obligation extracted from
// `@law(...)` attributes on a `trait` or `impl` declaration.
type TraitLawObligation struct {
	TraitName   string `json:"trait_name"`
	ImplTarget  string `json:"impl_target,omitempty"`
	LawName     string `json:"law_name"`
	LawExpr     string `json:"law_expr"`
	TheoremName string `json:"theorem_name"`
	LeanTheorem string `json:"lean_theorem"`
	Pos         ir.Pos `json:"pos,omitempty"`
}

// EquivCounterexample records the first input vector where a fast `@equiv_to`
// kernel diverged from its reference specification function.
type EquivCounterexample struct {
	VectorIndex int      `json:"vector_index"`
	Args        []string `json:"args"`
	FastResult  string   `json:"fast_result"`
	RefResult   string   `json:"ref_result"`
}

// EquivKernelResult holds the differential equivalence check and Lean 4 proof
// obligation for one `@equiv_to(ref_fn)` kernel.
type EquivKernelResult struct {
	FastFunc      string               `json:"fast_func"`
	RefFunc       string               `json:"ref_func"`
	VectorsTested int                  `json:"vectors_tested"`
	Equivalent    bool                 `json:"equivalent"`
	EquivDigest   string               `json:"equiv_digest"`
	Counterex     *EquivCounterexample `json:"counterexample,omitempty"`
	LeanTheorem   string               `json:"lean_theorem"`
}

// EquivProofReport summarizes all `@equiv_to` checks executed across a module.
type EquivProofReport struct {
	ModuleName string              `json:"module_name"`
	Seed       uint64              `json:"seed"`
	Checked    int                 `json:"checked"`
	Passed     bool                `json:"passed"`
	Results    []EquivKernelResult `json:"results"`
}

const (
	equivDefaultVectors = 64
	equivEvalStepLimit  = 100000
)

type rawLawSpec struct {
	name string
	expr string
	pos  ir.Pos
}

// ExtractTraitLaws extracts `@law(...)` algebraic law obligations declared on
// traits and impl blocks and emits syntax-valid Lean 4 theorem stubs.
func ExtractTraitLaws(file *File) ([]TraitLawObligation, error) {
	if file == nil {
		return nil, nil
	}
	traitLaws := make(map[string][]rawLawSpec, len(file.Traits))
	var out []TraitLawObligation

	for _, td := range file.Traits {
		laws := extractLawSpecs(td.Attrs)
		if len(laws) == 0 {
			continue
		}
		traitLaws[td.Name] = laws
		for _, ls := range laws {
			thmName := fmt.Sprintf("%s_%s", sanitizeIdent(td.Name), sanitizeIdent(ls.name))
			out = append(out, TraitLawObligation{
				TraitName:   td.Name,
				LawName:     ls.name,
				LawExpr:     ls.expr,
				TheoremName: thmName,
				LeanTheorem: renderLeanLawTheorem(thmName, td.Name, "", ls.name, ls.expr),
				Pos:         ls.pos,
			})
		}
	}

	for _, id := range file.Impls {
		if id.Trait == nil || id.Target == nil {
			continue
		}
		traitName := id.Trait.Name
		targetName := typeRefMangle(id.Target)
		// Instantiate every law declared on the trait for this concrete impl.
		for _, ls := range traitLaws[traitName] {
			thmName := fmt.Sprintf("%s_%s_%s", sanitizeIdent(targetName), sanitizeIdent(traitName), sanitizeIdent(ls.name))
			out = append(out, TraitLawObligation{
				TraitName:   traitName,
				ImplTarget:  id.Target.String(),
				LawName:     ls.name,
				LawExpr:     ls.expr,
				TheoremName: thmName,
				LeanTheorem: renderLeanLawTheorem(thmName, traitName, id.Target.String(), ls.name, ls.expr),
				Pos:         id.Pos,
			})
		}
		// Include any impl-specific @law overrides/additions.
		for _, ls := range extractLawSpecs(id.Attrs) {
			thmName := fmt.Sprintf("%s_%s_%s", sanitizeIdent(targetName), sanitizeIdent(traitName), sanitizeIdent(ls.name))
			out = append(out, TraitLawObligation{
				TraitName:   traitName,
				ImplTarget:  id.Target.String(),
				LawName:     ls.name,
				LawExpr:     ls.expr,
				TheoremName: thmName,
				LeanTheorem: renderLeanLawTheorem(thmName, traitName, id.Target.String(), ls.name, ls.expr),
				Pos:         ls.pos,
			})
		}
	}

	return out, nil
}

func extractLawSpecs(attrs []Attr) []rawLawSpec {
	var out []rawLawSpec
	for _, a := range attrs {
		if a.Name != "law" {
			continue
		}
		name := ""
		expr := ""
		for _, arg := range a.Args {
			switch arg.Key {
			case "name":
				name = arg.Value
			case "expr":
				expr = arg.Value
			case "":
				if name == "" {
					name = arg.Value
				} else if expr == "" {
					expr = arg.Value
				}
			}
		}
		if name == "" {
			continue
		}
		out = append(out, rawLawSpec{name: name, expr: expr, pos: a.Pos})
	}
	return out
}

func renderLeanLawTheorem(thmName, traitName, targetName, lawName, lawExpr string) string {
	var sb strings.Builder
	scope := traitName
	if targetName != "" {
		scope = targetName + " : " + traitName
	}
	if lawExpr != "" {
		fmt.Fprintf(&sb, "-- Kuda @law(%s) on %s: %s\n", lawName, scope, lawExpr)
	} else {
		fmt.Fprintf(&sb, "-- Kuda @law(%s) on %s\n", lawName, scope)
	}
	switch strings.ToLower(lawName) {
	case "assoc", "associative":
		fmt.Fprintf(&sb, "theorem %s (op : Int -> Int -> Int) (a b c : Int) : op (op a b) c = op a (op b c) := by\n  sorry\n", thmName)
	case "comm", "commutative":
		fmt.Fprintf(&sb, "theorem %s (op : Int -> Int -> Int) (a b : Int) : op a b = op b a := by\n  sorry\n", thmName)
	case "ident", "identity":
		fmt.Fprintf(&sb, "theorem %s (op : Int -> Int -> Int) (e a : Int) : op e a = a := by\n  sorry\n", thmName)
	default:
		fmt.Fprintf(&sb, "theorem %s (p : Prop) (hp : p) : p := by\n  sorry\n", thmName)
	}
	return sb.String()
}

// VerifyEquivKernels checks every function annotated `@equiv_to(ref_fn)` against
// its reference implementation using deterministic seeded differential MIR
// evaluation (pure in-memory, zero memfs), recording a SHA-256 EquivDigest and
// emitting a matching Lean 4 theorem obligation.
func VerifyEquivKernels(file *File, mod *ir.Module, seed uint64) (*EquivProofReport, error) {
	if mod == nil {
		return nil, fmt.Errorf("frontend: nil module passed to VerifyEquivKernels")
	}
	report := &EquivProofReport{
		ModuleName: mod.Package,
		Seed:       seed,
		Passed:     true,
	}

	targets := collectEquivTargets(file, mod)
	for _, pair := range targets {
		fastFn := mod.FuncByName(pair.fastName)
		refFn := mod.FuncByName(pair.refName)
		if fastFn == nil {
			return nil, fmt.Errorf("frontend: @equiv_to fast kernel %q not found in module", pair.fastName)
		}
		if refFn == nil {
			return nil, fmt.Errorf("frontend: @equiv_to reference function %q for %q not found in module", pair.refName, pair.fastName)
		}
		if len(fastFn.Params) != len(refFn.Params) {
			return nil, fmt.Errorf("frontend: @equiv_to signature mismatch: %s has %d param(s), %s has %d",
				fastFn.Name, len(fastFn.Params), refFn.Name, len(refFn.Params))
		}
		for i := range fastFn.Params {
			if !fastFn.Params[i].Type.Equal(refFn.Params[i].Type) {
				return nil, fmt.Errorf("frontend: @equiv_to param %d type mismatch: %s has %s, %s has %s",
					i, fastFn.Name, fastFn.Params[i].Type, refFn.Name, refFn.Params[i].Type)
			}
		}
		if !fastFn.Ret.Equal(refFn.Ret) {
			return nil, fmt.Errorf("frontend: @equiv_to return type mismatch: %s returns %s, %s returns %s",
				fastFn.Name, fastFn.Ret, refFn.Name, refFn.Ret)
		}

		rng := &lawSplitMix64{state: seed ^ fnvHashString(fastFn.Name+":"+refFn.Name)}
		h := sha256.New()
		fmt.Fprintf(h, "kuda.equiv.v1|fast=%s|ref=%s|seed=%d\n", fastFn.Name, refFn.Name, seed)

		res := EquivKernelResult{
			FastFunc:   fastFn.Name,
			RefFunc:    refFn.Name,
			Equivalent: true,
		}
		for v := 0; v < equivDefaultVectors; v++ {
			args := genEquivArgs(fastFn.Params, v, rng)
			fv, ferr := evalEquivFunc(mod, fastFn, args, 0)
			rv, rerr := evalEquivFunc(mod, refFn, args, 0)
			if ferr != nil || rerr != nil {
				return nil, fmt.Errorf("frontend: @equiv_to eval %s vs %s vector %d failed (fast=%v, ref=%v)",
					fastFn.Name, refFn.Name, v, ferr, rerr)
			}
			fStr := formatEquivVal(fv)
			rStr := formatEquivVal(rv)
			argStrs := make([]string, len(args))
			for i, a := range args {
				argStrs[i] = formatEquivVal(a)
			}
			fmt.Fprintf(h, "v=%d|args=%s|fast=%s|ref=%s\n", v, strings.Join(argStrs, ","), fStr, rStr)
			res.VectorsTested++
			if fStr != rStr && res.Equivalent {
				res.Equivalent = false
				res.Counterex = &EquivCounterexample{
					VectorIndex: v,
					Args:        argStrs,
					FastResult:  fStr,
					RefResult:   rStr,
				}
				report.Passed = false
			}
		}
		res.EquivDigest = "sha256:" + hex.EncodeToString(h.Sum(nil))
		res.LeanTheorem = renderLeanEquivTheorem(fastFn, refFn, res.VectorsTested, res.EquivDigest)
		report.Results = append(report.Results, res)
		report.Checked++
	}
	return report, nil
}

type equivPair struct {
	fastName string
	refName  string
}

func collectEquivTargets(file *File, mod *ir.Module) []equivPair {
	seen := make(map[string]bool)
	var out []equivPair

	if file != nil {
		for _, fn := range file.Funcs {
			for _, a := range fn.Attrs {
				if a.Name == "equiv_to" && len(a.Args) > 0 && a.Args[0].Value != "" {
					if !seen[fn.Name] {
						seen[fn.Name] = true
						out = append(out, equivPair{fastName: fn.Name, refName: a.Args[0].Value})
					}
				}
			}
		}
	}
	for _, fn := range mod.Funcs {
		if seen[fn.Name] {
			continue
		}
		for _, raw := range fn.Attrs {
			if strings.HasPrefix(raw, "equiv_to(") && strings.HasSuffix(raw, ")") {
				ref := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "equiv_to("), ")"))
				ref = strings.Trim(ref, `"`)
				if ref != "" {
					seen[fn.Name] = true
					out = append(out, equivPair{fastName: fn.Name, refName: ref})
				}
			}
		}
	}
	return out
}

func renderLeanEquivTheorem(fastFn, refFn *ir.Func, vectors int, digest string) string {
	var params []string
	var callArgs []string
	for i, p := range fastFn.Params {
		name := sanitizeIdent(p.RawName)
		if name == "" {
			name = fmt.Sprintf("p%d", i)
		}
		params = append(params, fmt.Sprintf("(%s : %s)", name, leanScalarType(p.Type)))
		callArgs = append(callArgs, name)
	}
	retTy := leanScalarType(fastFn.Ret)
	thmName := fmt.Sprintf("%s_equiv_%s", sanitizeIdent(fastFn.Name), sanitizeIdent(refFn.Name))
	fnType := retTy
	for i := len(fastFn.Params) - 1; i >= 0; i-- {
		fnType = leanScalarType(fastFn.Params[i].Type) + " -> " + fnType
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "-- Kuda @equiv_to proof obligation (%d differential vectors, %s)\n", vectors, digest)
	if len(params) == 0 {
		fmt.Fprintf(&sb, "theorem %s (%s %s : %s) : %s = %s := by\n  sorry\n",
			thmName, sanitizeIdent(fastFn.Name), sanitizeIdent(refFn.Name), retTy,
			sanitizeIdent(fastFn.Name), sanitizeIdent(refFn.Name))
	} else {
		fmt.Fprintf(&sb, "theorem %s (%s %s : %s) %s : %s %s = %s %s := by\n  sorry\n",
			thmName, sanitizeIdent(fastFn.Name), sanitizeIdent(refFn.Name), fnType,
			strings.Join(params, " "),
			sanitizeIdent(fastFn.Name), strings.Join(callArgs, " "),
			sanitizeIdent(refFn.Name), strings.Join(callArgs, " "))
	}
	return sb.String()
}

func leanScalarType(t ir.Type) string {
	switch t.Kind {
	case ir.TypeBool:
		return "Bool"
	case ir.TypeF32, ir.TypeF64:
		return "Float"
	case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize:
		return "Nat"
	default:
		return "Int"
	}
}

type lawSplitMix64 struct{ state uint64 }

func (r *lawSplitMix64) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func fnvHashString(s string) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

type equivVal struct {
	ty  ir.Type
	u64 uint64
	f64 float64
}

var equivEdgeInts = []int64{0, 1, -1, 2, 3, 7, 15, 16, 17, 31, 42, 63, 64, 127, -128, 255}

func genEquivArgs(params []ir.Local, vecIdx int, rng *lawSplitMix64) []equivVal {
	args := make([]equivVal, len(params))
	for i, p := range params {
		switch p.Type.Kind {
		case ir.TypeBool:
			args[i] = equivVal{ty: p.Type, u64: uint64((vecIdx + i) & 1)}
		case ir.TypeF32:
			var fv float32
			if vecIdx < len(equivEdgeInts) {
				fv = float32(equivEdgeInts[(vecIdx+i)%len(equivEdgeInts)]) * 0.5
			} else {
				fv = float32(int32(rng.next()%2000)-1000) / 16.0
			}
			args[i] = equivVal{ty: p.Type, f64: float64(fv)}
		case ir.TypeF64:
			var fv float64
			if vecIdx < len(equivEdgeInts) {
				fv = float64(equivEdgeInts[(vecIdx+i)%len(equivEdgeInts)]) * 0.5
			} else {
				fv = float64(int64(rng.next()%20000)-10000) / 32.0
			}
			args[i] = equivVal{ty: p.Type, f64: fv}
		default:
			var raw uint64
			if vecIdx < len(equivEdgeInts) {
				raw = uint64(equivEdgeInts[(vecIdx+i)%len(equivEdgeInts)])
			} else {
				raw = rng.next()
			}
			args[i] = maskEquivVal(equivVal{ty: p.Type, u64: raw})
		}
	}
	return args
}

func maskEquivVal(v equivVal) equivVal {
	switch v.ty.Kind {
	case ir.TypeBool:
		if v.u64 != 0 {
			v.u64 = 1
		}
	case ir.TypeU8:
		v.u64 &= 0xFF
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		v.u64 &= 0xFFFF
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE:
		v.u64 &= 0xFFFFFFFF
	case ir.TypeI8:
		v.u64 = uint64(int64(int8(v.u64)))
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		v.u64 = uint64(int64(int16(v.u64)))
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		v.u64 = uint64(int64(int32(v.u64)))
	case ir.TypeF32:
		v.f64 = float64(float32(v.f64))
	}
	return v
}

func formatEquivVal(v equivVal) string {
	switch v.ty.Kind {
	case ir.TypeBool:
		if v.u64 != 0 {
			return "true"
		}
		return "false"
	case ir.TypeF32:
		return fmt.Sprintf("f32:0x%08x", math.Float32bits(float32(v.f64)))
	case ir.TypeF64:
		return fmt.Sprintf("f64:0x%016x", math.Float64bits(v.f64))
	case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize, ir.TypeBytes,
		ir.TypeU16LE, ir.TypeU32LE, ir.TypeU64LE, ir.TypeU16BE, ir.TypeU32BE, ir.TypeU64BE:
		return strconv.FormatUint(v.u64, 10)
	default:
		return strconv.FormatInt(int64(v.u64), 10)
	}
}

type equivFrame struct {
	mod    *ir.Module
	locals map[int]equivVal
	steps  int
	retVal equivVal
	hasRet bool
}

func evalEquivFunc(mod *ir.Module, fn *ir.Func, args []equivVal, depth int) (equivVal, error) {
	if depth > 32 {
		return equivVal{}, fmt.Errorf("call recursion limit exceeded in %s", fn.Name)
	}
	fr := &equivFrame{
		mod:    mod,
		locals: make(map[int]equivVal, len(fn.Params)+len(fn.Locals)),
	}
	for i, p := range fn.Params {
		if i < len(args) {
			fr.locals[p.ID] = maskEquivVal(equivVal{ty: p.Type, u64: args[i].u64, f64: args[i].f64})
		}
	}
	for _, l := range fn.Locals {
		fr.locals[l.ID] = equivVal{ty: l.Type}
	}
	if err := fr.execStmts(fn.Body, depth); err != nil {
		return equivVal{}, err
	}
	if fr.hasRet {
		return maskEquivVal(fr.retVal), nil
	}
	return equivVal{ty: fn.Ret}, nil
}

func (fr *equivFrame) tick() error {
	fr.steps++
	if fr.steps > equivEvalStepLimit {
		return fmt.Errorf("evaluation step limit exceeded")
	}
	return nil
}

func (fr *equivFrame) execStmts(stmts []ir.Stmt, depth int) error {
	for _, st := range stmts {
		if fr.hasRet {
			return nil
		}
		if err := fr.tick(); err != nil {
			return err
		}
		switch s := st.(type) {
		case *ir.LocalSet:
			v, err := fr.evalExpr(s.Val, depth)
			if err != nil {
				return err
			}
			ty := s.Val.Type()
			if prev, ok := fr.locals[s.LocalID]; ok && prev.ty.Kind != ir.TypeInvalid {
				ty = prev.ty
			}
			fr.locals[s.LocalID] = maskEquivVal(equivVal{ty: ty, u64: v.u64, f64: v.f64})
		case *ir.Return:
			if s.Val != nil {
				v, err := fr.evalExpr(s.Val, depth)
				if err != nil {
					return err
				}
				fr.retVal = v
			}
			fr.hasRet = true
			return nil
		case *ir.If:
			c, err := fr.evalExpr(s.Cond, depth)
			if err != nil {
				return err
			}
			if c.u64 != 0 {
				if err := fr.execStmts(s.Then, depth); err != nil {
					return err
				}
			} else if len(s.Else) > 0 {
				if err := fr.execStmts(s.Else, depth); err != nil {
					return err
				}
			}
		case *ir.While:
			for {
				if err := fr.tick(); err != nil {
					return err
				}
				c, err := fr.evalExpr(s.Cond, depth)
				if err != nil {
					return err
				}
				if c.u64 == 0 {
					break
				}
				if err := fr.execStmts(s.Body, depth); err != nil {
					return err
				}
				if fr.hasRet {
					return nil
				}
			}
		case *ir.ForRange:
			start, err := fr.evalExpr(s.Start, depth)
			if err != nil {
				return err
			}
			end, err := fr.evalExpr(s.End, depth)
			if err != nil {
				return err
			}
			for i := int64(start.u64); (s.Inclusive && i <= int64(end.u64)) || (!s.Inclusive && i < int64(end.u64)); i++ {
				if err := fr.tick(); err != nil {
					return err
				}
				fr.locals[s.ItemID] = maskEquivVal(equivVal{ty: start.ty, u64: uint64(i)})
				if err := fr.execStmts(s.Body, depth); err != nil {
					return err
				}
				if fr.hasRet {
					return nil
				}
			}
		case *ir.Eval:
			if _, err := fr.evalExpr(s.Expr, depth); err != nil {
				return err
			}
		}
	}
	return nil
}

func (fr *equivFrame) evalExpr(ex ir.Expr, depth int) (equivVal, error) {
	if ex == nil {
		return equivVal{}, nil
	}
	switch x := ex.(type) {
	case *ir.ConstInt:
		return maskEquivVal(equivVal{ty: x.Ty, u64: x.Val}), nil
	case *ir.ConstFloat:
		return maskEquivVal(equivVal{ty: x.Ty, f64: x.Val}), nil
	case *ir.ConstBool:
		var u uint64
		if x.Val {
			u = 1
		}
		return equivVal{ty: ir.TyBool, u64: u}, nil
	case *ir.LocalGet:
		if v, ok := fr.locals[x.LocalID]; ok {
			return v, nil
		}
		return equivVal{ty: x.Ty}, nil
	case *ir.Unary:
		op, err := fr.evalExpr(x.Operand, depth)
		if err != nil {
			return equivVal{}, err
		}
		switch x.Op {
		case "-":
			if x.Ty.IsFloat() {
				return maskEquivVal(equivVal{ty: x.Ty, f64: -op.f64}), nil
			}
			return maskEquivVal(equivVal{ty: x.Ty, u64: uint64(-int64(op.u64))}), nil
		case "!":
			var u uint64
			if op.u64 == 0 {
				u = 1
			}
			return equivVal{ty: ir.TyBool, u64: u}, nil
		case "~":
			return maskEquivVal(equivVal{ty: x.Ty, u64: ^op.u64}), nil
		default:
			return equivVal{}, fmt.Errorf("unsupported unary op %q in @equiv_to evaluator", x.Op)
		}
	case *ir.Cast:
		src, err := fr.evalExpr(x.Src, depth)
		if err != nil {
			return equivVal{}, err
		}
		if x.DstTy.IsFloat() {
			if src.ty.IsFloat() {
				return maskEquivVal(equivVal{ty: x.DstTy, f64: src.f64}), nil
			}
			if src.ty.IsUnsigned() {
				return maskEquivVal(equivVal{ty: x.DstTy, f64: float64(src.u64)}), nil
			}
			return maskEquivVal(equivVal{ty: x.DstTy, f64: float64(int64(src.u64))}), nil
		}
		if src.ty.IsFloat() {
			return maskEquivVal(equivVal{ty: x.DstTy, u64: uint64(int64(src.f64))}), nil
		}
		return maskEquivVal(equivVal{ty: x.DstTy, u64: src.u64}), nil
	case *ir.Binary:
		if x.Op == "&&" {
			l, err := fr.evalExpr(x.Left, depth)
			if err != nil {
				return equivVal{}, err
			}
			if l.u64 == 0 {
				return equivVal{ty: ir.TyBool, u64: 0}, nil
			}
			r, err := fr.evalExpr(x.Right, depth)
			if err != nil {
				return equivVal{}, err
			}
			var u uint64
			if r.u64 != 0 {
				u = 1
			}
			return equivVal{ty: ir.TyBool, u64: u}, nil
		}
		if x.Op == "||" {
			l, err := fr.evalExpr(x.Left, depth)
			if err != nil {
				return equivVal{}, err
			}
			if l.u64 != 0 {
				return equivVal{ty: ir.TyBool, u64: 1}, nil
			}
			r, err := fr.evalExpr(x.Right, depth)
			if err != nil {
				return equivVal{}, err
			}
			var u uint64
			if r.u64 != 0 {
				u = 1
			}
			return equivVal{ty: ir.TyBool, u64: u}, nil
		}
		l, err := fr.evalExpr(x.Left, depth)
		if err != nil {
			return equivVal{}, err
		}
		r, err := fr.evalExpr(x.Right, depth)
		if err != nil {
			return equivVal{}, err
		}
		return evalEquivBinary(x.Op, x.Ty, l, r), nil
	case *ir.Call:
		callee := fr.mod.FuncByName(x.FuncName)
		if callee == nil {
			return equivVal{}, fmt.Errorf("unknown callee %q in @equiv_to evaluator", x.FuncName)
		}
		args := make([]equivVal, len(x.Args))
		for i, a := range x.Args {
			v, err := fr.evalExpr(a, depth)
			if err != nil {
				return equivVal{}, err
			}
			args[i] = v
		}
		return evalEquivFunc(fr.mod, callee, args, depth+1)
	default:
		return equivVal{}, fmt.Errorf("unsupported MIR expr %T in @equiv_to evaluator", ex)
	}
}

func evalEquivBinary(op string, resTy ir.Type, l, r equivVal) equivVal {
	if l.ty.IsFloat() || r.ty.IsFloat() {
		lf, rf := l.f64, r.f64
		switch op {
		case "+":
			return maskEquivVal(equivVal{ty: resTy, f64: lf + rf})
		case "-":
			return maskEquivVal(equivVal{ty: resTy, f64: lf - rf})
		case "*":
			return maskEquivVal(equivVal{ty: resTy, f64: lf * rf})
		case "/":
			return maskEquivVal(equivVal{ty: resTy, f64: lf / rf})
		case "==":
			return boolEquiv(lf == rf)
		case "!=":
			return boolEquiv(lf != rf)
		case "<":
			return boolEquiv(lf < rf)
		case "<=":
			return boolEquiv(lf <= rf)
		case ">":
			return boolEquiv(lf > rf)
		case ">=":
			return boolEquiv(lf >= rf)
		}
	}
	unsigned := l.ty.IsUnsigned()
	switch op {
	case "+":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 + r.u64})
	case "-":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 - r.u64})
	case "*":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 * r.u64})
	case "/":
		if r.u64 == 0 {
			return equivVal{ty: resTy, u64: 0}
		}
		if unsigned {
			return maskEquivVal(equivVal{ty: resTy, u64: l.u64 / r.u64})
		}
		return maskEquivVal(equivVal{ty: resTy, u64: uint64(int64(l.u64) / int64(r.u64))})
	case "%":
		if r.u64 == 0 {
			return equivVal{ty: resTy, u64: 0}
		}
		if unsigned {
			return maskEquivVal(equivVal{ty: resTy, u64: l.u64 % r.u64})
		}
		return maskEquivVal(equivVal{ty: resTy, u64: uint64(int64(l.u64) % int64(r.u64))})
	case "&":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 & r.u64})
	case "|":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 | r.u64})
	case "^":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 ^ r.u64})
	case "<<":
		return maskEquivVal(equivVal{ty: resTy, u64: l.u64 << (r.u64 & 63)})
	case ">>":
		if unsigned {
			return maskEquivVal(equivVal{ty: resTy, u64: l.u64 >> (r.u64 & 63)})
		}
		return maskEquivVal(equivVal{ty: resTy, u64: uint64(int64(l.u64) >> (r.u64 & 63))})
	case "==":
		return boolEquiv(l.u64 == r.u64)
	case "!=":
		return boolEquiv(l.u64 != r.u64)
	case "<":
		if unsigned {
			return boolEquiv(l.u64 < r.u64)
		}
		return boolEquiv(int64(l.u64) < int64(r.u64))
	case "<=":
		if unsigned {
			return boolEquiv(l.u64 <= r.u64)
		}
		return boolEquiv(int64(l.u64) <= int64(r.u64))
	case ">":
		if unsigned {
			return boolEquiv(l.u64 > r.u64)
		}
		return boolEquiv(int64(l.u64) > int64(r.u64))
	case ">=":
		if unsigned {
			return boolEquiv(l.u64 >= r.u64)
		}
		return boolEquiv(int64(l.u64) >= int64(r.u64))
	}
	return equivVal{ty: resTy}
}

func boolEquiv(b bool) equivVal {
	if b {
		return equivVal{ty: ir.TyBool, u64: 1}
	}
	return equivVal{ty: ir.TyBool, u64: 0}
}
