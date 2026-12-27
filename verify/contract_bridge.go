package verify

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// DiagProveElidedFailed is emitted when a function annotated with `@prove_elided`
// retains a bounds, div-by-zero, or requested overflow check that cannot be proven static.
const DiagProveElidedFailed = "KD2505"

// UnprovenElisionSite identifies one check site inside a `@prove_elided` function
// that failed static proof discharge.
type UnprovenElisionSite struct {
	Func   string `json:"func"`
	Op     string `json:"op"`
	Site   string `json:"site"`
	Reason string `json:"reason"`
	Pos    ir.Pos `json:"pos,omitempty"`
}

// ProofOptError is returned by OptimizeWithContractProofs when a `@prove_elided`
// function retains any unproven required check (diagnostic code KD2505).
type ProofOptError struct {
	Code  string                `json:"code"`
	Sites []UnprovenElisionSite `json:"sites"`
}

func (e *ProofOptError) Error() string {
	if e == nil {
		return ""
	}
	parts := make([]string, 0, len(e.Sites))
	for _, s := range e.Sites {
		parts = append(parts, fmt.Sprintf("%s %s (%s): %s", s.Func, s.Site, s.Op, s.Reason))
	}
	return fmt.Sprintf("%s: @prove_elided failed for %d site(s): %s", e.Code, len(e.Sites), strings.Join(parts, "; "))
}

// ProofOptResult bundles the contract report, optimizer stats, generated elision
// hints, pruned redundant guard records, and updated receipt for a module.
type ProofOptResult struct {
	Report       *ContractReport            `json:"report"`
	Stats        ir.OptStats                `json:"stats"`
	Hints        map[string]ir.ElisionProof `json:"hints,omitempty"`
	PrunedGuards []ir.ProofElisionRecord    `json:"pruned_guards,omitempty"`
	Receipt      *ir.Receipt                `json:"receipt"`
}

// OptimizeWithContractProofs runs CheckModuleContracts, translates proven static
// slice/array bounds, non-zero divisors, non-overflowing fixed-width arithmetic,
// and always-true/false runtime guard branches into ir.ElisionProof hints, runs
// ir.OptimizeModule, and returns the updated receipt.
//
// Functions carrying `@prove_elided` in Attrs fail closed with *ProofOptError
// (KD2505) before mutating mod if any bounds or div-by-zero check (or overflow
// check when `@prove_elided(overflow)`/`@prove_elided(all)` is set) remains unproven.
// This bridge is pure in-memory and performs no filesystem or memfs access.
func OptimizeWithContractProofs(mod *ir.Module, opts ...ir.OptOptions) (*ProofOptResult, error) {
	if mod == nil {
		return nil, errors.New("verify: nil module passed to OptimizeWithContractProofs")
	}
	rep, err := CheckModuleContracts(mod, nil)
	if err != nil {
		return nil, err
	}

	obIndex := indexObligationsByFunc(rep)
	hints := make(map[string]ir.ElisionProof)
	var prunedGuards []ir.ProofElisionRecord
	var unproven []UnprovenElisionSite

	for _, fn := range mod.Funcs {
		if fn == nil || len(fn.Body) == 0 {
			continue
		}
		requireElided, requireOverflow := parseProveElidedAttr(fn.Attrs)
		attrC := extractContractsFromAttrs(fn)
		col := newBridgeCollector(mod, fn, attrC, obIndex[fn.Name], requireElided, requireOverflow)
		col.walkBlock(col.entryState(), fn.Body)
		for k, v := range col.hints {
			hints[k] = v
		}
		prunedGuards = append(prunedGuards, col.prunedGuards...)
		unproven = append(unproven, col.unproven...)
	}

	if len(unproven) > 0 {
		return nil, &ProofOptError{
			Code:  DiagProveElidedFailed,
			Sites: unproven,
		}
	}

	var opt ir.OptOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if len(hints) > 0 {
		merged := make(map[string]ir.ElisionProof, len(opt.ElisionHints)+len(hints))
		for k, v := range opt.ElisionHints {
			merged[k] = v
		}
		// Verifier-derived proofs take strict precedence over caller hints.
		for k, v := range hints {
			merged[k] = v
		}
		opt.ElisionHints = merged
	}

	stats := ir.OptimizeModule(mod, opt)
	receipt := ir.BuildReceipt(mod, "mir")

	return &ProofOptResult{
		Report:       rep,
		Stats:        stats,
		Hints:        hints,
		PrunedGuards: prunedGuards,
		Receipt:      receipt,
	}, nil
}

func parseProveElidedAttr(attrs []string) (requireElided, requireOverflow bool) {
	for _, raw := range attrs {
		a := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		switch {
		case a == "prove_elided":
			requireElided = true
		case strings.HasPrefix(a, "prove_elided(") && strings.HasSuffix(a, ")"):
			requireElided = true
			arg := strings.ToLower(strings.TrimSpace(a[len("prove_elided(") : len(a)-1]))
			if arg == "overflow" || arg == "all" || strings.Contains(arg, "overflow") {
				requireOverflow = true
			}
		}
	}
	return requireElided, requireOverflow
}

type obligationLookupKey struct {
	kind    ContractKind
	line    int
	formula string
}

func indexObligationsByFunc(rep *ContractReport) map[string]map[obligationLookupKey][]ContractObligationResult {
	out := make(map[string]map[obligationLookupKey][]ContractObligationResult, len(rep.Functions))
	for _, frep := range rep.Functions {
		m := make(map[obligationLookupKey][]ContractObligationResult)
		for _, ob := range frep.Obligations {
			k := obligationLookupKey{kind: ob.Kind, line: ob.Pos.Line, formula: ob.Formula}
			m[k] = append(m[k], ob)
		}
		out[frep.FuncName] = m
	}
	return out
}

func hashLeanTheorem(fnName, thmName, prop, tactic string) string {
	h := sha256.New()
	h.Write([]byte(fnName))
	h.Write([]byte{0})
	h.Write([]byte(thmName))
	h.Write([]byte{0})
	h.Write([]byte(prop))
	h.Write([]byte{0})
	h.Write([]byte(tactic))
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

type bridgeCounters struct {
	bounds    int
	boundsSet int
	divNZ     int
	overflow  int
	cond      int
}

func (c *bridgeCounters) next(prefix string) string {
	switch prefix {
	case "bounds":
		s := fmt.Sprintf("bounds#%d", c.bounds)
		c.bounds++
		return s
	case "bounds_set":
		s := fmt.Sprintf("bounds_set#%d", c.boundsSet)
		c.boundsSet++
		return s
	case "div_nz":
		s := fmt.Sprintf("div_nz#%d", c.divNZ)
		c.divNZ++
		return s
	case "overflow":
		s := fmt.Sprintf("overflow#%d", c.overflow)
		c.overflow++
		return s
	case "cond":
		s := fmt.Sprintf("cond#%d", c.cond)
		c.cond++
		return s
	default:
		return prefix
	}
}

type bridgeCollector struct {
	mod             *ir.Module
	fn              *ir.Func
	ca              *contractAnalyzer
	obs             map[obligationLookupKey][]ContractObligationResult
	obCursor        map[obligationLookupKey]int
	requireElided   bool
	requireOverflow bool
	cnt             bridgeCounters
	hints           map[string]ir.ElisionProof
	prunedGuards    []ir.ProofElisionRecord
	unproven        []UnprovenElisionSite
}

func newBridgeCollector(
	mod *ir.Module,
	fn *ir.Func,
	attrC extractedContracts,
	obs map[obligationLookupKey][]ContractObligationResult,
	requireElided bool,
	requireOverflow bool,
) *bridgeCollector {
	md := &moduleDischarger{
		mod:     mod,
		structs: make(map[string]*ir.StructDef),
	}
	if mod != nil {
		for _, sd := range mod.Structs {
			md.structs[sd.Name] = sd
		}
	}
	fc := &funcDischarger{
		parent: md,
		fn:     fn,
	}
	if digits := parsePicDigitsFromAttrs(fn.Attrs); digits > 0 {
		fc.contract.Dec128Digits = digits
	}
	ca := &contractAnalyzer{
		mod:        mod,
		fn:         fn,
		fc:         fc,
		reqs:       attrC.requires,
		ensures:    attrC.ensures,
		invariants: attrC.invariants,
		rep:        &FuncContractReport{FuncName: fn.Name},
	}
	for _, r := range attrC.requires {
		if r.node != nil {
			if ex, ok := lowerContractNode(fn, r.node); ok {
				ca.reqExprs = append(ca.reqExprs, ex)
				fc.precondExpr = append(fc.precondExpr, ex)
			}
		}
	}
	return &bridgeCollector{
		mod:             mod,
		fn:              fn,
		ca:              ca,
		obs:             obs,
		obCursor:        make(map[obligationLookupKey]int),
		requireElided:   requireElided,
		requireOverflow: requireOverflow,
		hints:           make(map[string]ir.ElisionProof),
	}
}

func (bc *bridgeCollector) entryState() *contractState {
	cs := newContractState(len(bc.fn.Params) + len(bc.fn.Locals))
	for i := range bc.fn.Params {
		p := bc.fn.Params[i]
		if tiv := typeInterval(p.Type); tiv.Known {
			cs.st.setInterval(p.ID, tiv)
		}
		cs.st.affines[p.ID] = affineVar(p.ID)
		if p.Type.Kind == ir.TypeArray {
			cs.st.setInterval(cs.st.lenVar(p.ID), constInterval(int64(p.Type.ArrayLen)))
		} else if p.Type.Kind == ir.TypeSlice || p.Type.Kind == ir.TypeStr {
			cs.st.setInterval(cs.st.lenVar(p.ID), rangeInterval(0, math.MaxInt64))
		}
	}
	for _, r := range bc.ca.reqExprs {
		bc.ca.refineCond(cs, r, true)
	}
	closeDiffs(cs.st)
	return cs
}

func (bc *bridgeCollector) nextObligation(kind ContractKind, line int, formula string) (ContractObligationResult, bool) {
	if bc.obs == nil {
		return ContractObligationResult{}, false
	}
	k := obligationLookupKey{kind: kind, line: line, formula: formula}
	list := bc.obs[k]
	idx := bc.obCursor[k]
	if idx >= len(list) {
		return ContractObligationResult{}, false
	}
	bc.obCursor[k] = idx + 1
	return list[idx], true
}

func (bc *bridgeCollector) recordProof(site, op, method, leanHash string) {
	bc.hints[ir.ElisionSiteKey(bc.fn.Name, site)] = ir.ElisionProof{
		Op:              op,
		Site:            site,
		ProofMethod:     method,
		LeanTheoremHash: leanHash,
	}
}

func (bc *bridgeCollector) recordBounds(cs *contractState, pos ir.Pos, site string, base, idx ir.Expr) {
	lenExpr := bc.ca.fc.sliceOrArrayLenExpr(base)
	formula := fmt.Sprintf("0 <= %s < %s", bc.ca.fc.formatExpr(idx), bc.ca.fc.formatExpr(lenExpr))
	ob, hasOb := bc.nextObligation(ContractBounds, pos.Line, formula)
	if cs.st.unreachable {
		return
	}
	idxIv, idxAf, _ := bc.ca.fc.evalAbstract(cs.st, idx)
	lenIv, lenAf, _ := bc.ca.fc.evalAbstract(cs.st, lenExpr)

	nonNeg := idxIv.Known && idxIv.Lo >= 0
	if !nonNeg && idxAf.valid && idxAf.varA >= 0 && idxAf.varB == -1 && idxAf.coeffA == 1 {
		if vIv := cs.st.getInterval(idxAf.varA); vIv.Known {
			if lo, ok := checkedAddI64(vIv.Lo, idxAf.c); ok && lo >= 0 {
				nonNeg = true
			}
		}
	}
	upperOK := false
	method := "interval"
	if idxIv.Known && lenIv.Known && idxIv.Hi < lenIv.Lo {
		upperOK = true
	}
	if !upperOK {
		closeDiffs(cs.st)
		ltExpr := &ir.Binary{Op: "<", Left: idx, Right: lenExpr, Ty: ir.TyBool}
		if bc.ca.fc.proveCond(cs.st, ltExpr) {
			upperOK = true
			method = "diff_logic"
		} else if idxAf.valid && lenAf.valid {
			diff := addAffine(idxAf, lenAf, true)
			if bc.ca.fc.affineAtMost(cs.st, diff, -1) {
				upperOK = true
				method = "diff_logic"
			}
		}
	}
	if nonNeg && upperOK {
		thm := sanitizeIdent(bc.fn.Name) + "_" + strings.ReplaceAll(site, "#", "_")
		prop := fmt.Sprintf("0 <= %s /\\ %s < %s", bc.ca.fc.formatExpr(idx), bc.ca.fc.formatExpr(idx), bc.ca.fc.formatExpr(lenExpr))
		tactic := "omega"
		if hasOb && ob.Status == ContractProvenStatic {
			if ob.Method != "" {
				method = ob.Method
			}
			if ob.LeanTheorem != "" {
				thm = ob.LeanTheorem
			}
			if ob.LeanProp != "" {
				prop = ob.LeanProp
			}
			if ob.LeanTactic != "" {
				tactic = ob.LeanTactic
			}
		}
		bc.recordProof(site, "slice_bounds", method, hashLeanTheorem(bc.fn.Name, thm, prop, tactic))
		return
	}
	if bc.requireElided {
		bc.unproven = append(bc.unproven, UnprovenElisionSite{
			Func:   bc.fn.Name,
			Op:     "slice_bounds",
			Site:   site,
			Reason: fmt.Sprintf("index %s (%s) not proven within [0, %s (%s))", bc.ca.fc.formatExpr(idx), idxIv, bc.ca.fc.formatExpr(lenExpr), lenIv),
			Pos:    pos,
		})
	}
}

func (bc *bridgeCollector) recordDivNZ(cs *contractState, pos ir.Pos, site string, divisor ir.Expr) {
	formula := fmt.Sprintf("%s != 0", bc.ca.fc.formatExpr(divisor))
	ob, hasOb := bc.nextObligation(ContractDivZero, pos.Line, formula)
	if cs.st.unreachable {
		return
	}
	nz, hypName := bc.ca.isExprNonZero(cs, divisor)
	if nz {
		method := "interval"
		tactic := "omega"
		if hypName != "" {
			method = "nonzero_fact"
			tactic = "exact " + hypName
		}
		thm := sanitizeIdent(bc.fn.Name) + "_" + strings.ReplaceAll(site, "#", "_")
		prop := fmt.Sprintf("%s != 0", bc.ca.fc.formatExpr(divisor))
		if hasOb && ob.Status == ContractProvenStatic {
			if ob.Method != "" {
				method = ob.Method
			}
			if ob.LeanTheorem != "" {
				thm = ob.LeanTheorem
			}
			if ob.LeanProp != "" {
				prop = ob.LeanProp
			}
			if ob.LeanTactic != "" {
				tactic = ob.LeanTactic
			}
		}
		bc.recordProof(site, "div_non_zero", method, hashLeanTheorem(bc.fn.Name, thm, prop, tactic))
		return
	}
	if bc.requireElided {
		iv, _, _ := bc.ca.fc.evalAbstract(cs.st, divisor)
		bc.unproven = append(bc.unproven, UnprovenElisionSite{
			Func:   bc.fn.Name,
			Op:     "div_non_zero",
			Site:   site,
			Reason: fmt.Sprintf("divisor %s (%s) may be zero", bc.ca.fc.formatExpr(divisor), iv),
			Pos:    pos,
		})
	}
}

func (bc *bridgeCollector) recordOverflow(cs *contractState, pos ir.Pos, site string, ex *ir.Binary) {
	if cs.st.unreachable {
		return
	}
	lIv, _, _ := bc.ca.fc.evalAbstract(cs.st, ex.Left)
	rIv, _, _ := bc.ca.fc.evalAbstract(cs.st, ex.Right)
	tIv := typeInterval(ex.Ty)
	var outIv Interval
	var ok bool
	switch ex.Op {
	case "+":
		outIv, ok = addIntervals(lIv, rIv)
	case "-":
		outIv, ok = subIntervals(lIv, rIv)
	case "*":
		outIv, ok = mulIntervals(lIv, rIv)
	}
	if ok && tIv.Known && outIv.Known && outIv.Lo >= tIv.Lo && outIv.Hi <= tIv.Hi {
		thm := sanitizeIdent(bc.fn.Name) + "_" + strings.ReplaceAll(site, "#", "_")
		prop := fmt.Sprintf("%d <= (%s %s %s) /\\ (%s %s %s) <= %d",
			tIv.Lo, bc.ca.fc.formatExpr(ex.Left), ex.Op, bc.ca.fc.formatExpr(ex.Right),
			bc.ca.fc.formatExpr(ex.Left), ex.Op, bc.ca.fc.formatExpr(ex.Right), tIv.Hi)
		bc.recordProof(site, "overflow", "interval", hashLeanTheorem(bc.fn.Name, thm, prop, "omega"))
		return
	}
	if bc.requireOverflow {
		bc.unproven = append(bc.unproven, UnprovenElisionSite{
			Func:   bc.fn.Name,
			Op:     "overflow",
			Site:   site,
			Reason: fmt.Sprintf("arithmetic %s %s %s not proven within [%d, %d]", lIv, ex.Op, rIv, tIv.Lo, tIv.Hi),
			Pos:    pos,
		})
	}
}

func (bc *bridgeCollector) walkExpr(cs *contractState, pos ir.Pos, e ir.Expr) {
	if e == nil {
		return
	}
	switch ex := e.(type) {
	case *ir.IndexGet:
		site := bc.cnt.next("bounds")
		bc.recordBounds(cs, pos, site, ex.Base, ex.Index)
		bc.walkExpr(cs, pos, ex.Base)
		bc.walkExpr(cs, pos, ex.Index)
	case *ir.Binary:
		if ex.Op == "/" || ex.Op == "%" {
			site := bc.cnt.next("div_nz")
			bc.recordDivNZ(cs, pos, site, ex.Right)
		} else if ex.Op == "+" || ex.Op == "-" || ex.Op == "*" {
			if bridgeFixedInt(ex.Ty) {
				site := bc.cnt.next("overflow")
				bc.recordOverflow(cs, pos, site, ex)
			}
		}
		bc.walkExpr(cs, pos, ex.Left)
		bc.walkExpr(cs, pos, ex.Right)
	case *ir.Unary:
		bc.walkExpr(cs, pos, ex.Operand)
	case *ir.Cast:
		bc.walkExpr(cs, pos, ex.Src)
	case *ir.FieldGet:
		bc.walkExpr(cs, pos, ex.Base)
	case *ir.StructLit:
		for _, f := range ex.Fields {
			bc.walkExpr(cs, pos, f.Val)
		}
	case *ir.ArrayLit:
		for _, el := range ex.Elems {
			bc.walkExpr(cs, pos, el)
		}
	case *ir.MakeEnum:
		for _, p := range ex.Payload {
			bc.walkExpr(cs, pos, p)
		}
	case *ir.TagOf:
		bc.walkExpr(cs, pos, ex.Val)
	case *ir.MemLoad:
		bc.walkExpr(cs, pos, ex.Addr)
	case *ir.MemEq:
		bc.walkExpr(cs, pos, ex.A)
		bc.walkExpr(cs, pos, ex.B)
		bc.walkExpr(cs, pos, ex.Len)
	case *ir.SliceMake:
		bc.walkExpr(cs, pos, ex.Ptr)
		bc.walkExpr(cs, pos, ex.Len)
	case *ir.SlicePtr:
		bc.walkExpr(cs, pos, ex.Slice)
	case *ir.SliceLen:
		bc.walkExpr(cs, pos, ex.Slice)
	case *ir.SliceSub:
		bc.walkExpr(cs, pos, ex.Slice)
		bc.walkExpr(cs, pos, ex.Start)
		bc.walkExpr(cs, pos, ex.End)
	case *ir.SimdOp:
		for _, a := range ex.Args {
			bc.walkExpr(cs, pos, a)
		}
	case *ir.MathUnary:
		bc.walkExpr(cs, pos, ex.Arg)
	case *ir.MathBinary:
		bc.walkExpr(cs, pos, ex.A)
		bc.walkExpr(cs, pos, ex.B)
	case *ir.Call:
		for _, a := range ex.Args {
			bc.walkExpr(cs, pos, a)
		}
		norm := normalizeContractName(ex.FuncName)
		if norm != "sizeof" && norm != "@sizeof" && norm != "len" && norm != "assert" &&
			norm != "requires" && norm != "ensures" && !strings.HasPrefix(norm, "verify::") {
			havocAddrTaken(cs, bc.fn, collectAddrTakenLocals(bc.fn))
		}
	case *ir.ChanMake:
		bc.walkExpr(cs, pos, ex.Cap)
	case *ir.RecvExpr:
		bc.walkExpr(cs, pos, ex.Channel)
	case *ir.TryExpr:
		bc.walkExpr(cs, pos, ex.Operand)
	case *ir.HostGetProp:
		bc.walkExpr(cs, pos, ex.Obj)
	case *ir.HostGetIndex:
		bc.walkExpr(cs, pos, ex.Obj)
		bc.walkExpr(cs, pos, ex.Index)
	case *ir.HostCallMethod:
		bc.walkExpr(cs, pos, ex.Obj)
		for _, a := range ex.Args {
			bc.walkExpr(cs, pos, a)
		}
	case *ir.HostCallValue:
		bc.walkExpr(cs, pos, ex.Callee)
		for _, a := range ex.Args {
			bc.walkExpr(cs, pos, a)
		}
	case *ir.JSIntrinsic:
		for _, a := range ex.Args {
			bc.walkExpr(cs, pos, a)
		}
	}
}

func (bc *bridgeCollector) walkBlock(cs *contractState, stmts []ir.Stmt) *contractState {
	cur := cs
	for _, st := range stmts {
		cur = bc.walkStmt(cur, st)
	}
	return cur
}

func (bc *bridgeCollector) walkStmt(cs *contractState, st ir.Stmt) *contractState {
	switch s := st.(type) {
	case *ir.LocalSet:
		bc.walkExpr(cs, s.Pos, s.Val)
		iv, af, lenIv := bc.ca.fc.evalAbstract(cs.st, s.Val)
		nz, _ := bc.ca.isExprNonZero(cs, s.Val)
		cs.havocVar(s.LocalID)
		if iv.Known {
			cs.st.setInterval(s.LocalID, iv)
		} else {
			loc := bc.fn.LocalByID(s.LocalID)
			if tiv := typeInterval(loc.Type); tiv.Known {
				cs.st.setInterval(s.LocalID, tiv)
			}
		}
		if af.valid {
			cs.st.affines[s.LocalID] = af
			bc.ca.fc.recordAffineDiffs(cs.st, s.LocalID, af)
		} else {
			cs.st.affines[s.LocalID] = affineVar(s.LocalID)
		}
		if nz {
			cs.nonZero[s.LocalID] = true
		}
		if lenIv.Known {
			cs.havocVar(cs.st.lenVar(s.LocalID))
			cs.st.setInterval(cs.st.lenVar(s.LocalID), lenIv)
		}
		closeDiffs(cs.st)
		return cs

	case *ir.GlobalSet:
		bc.walkExpr(cs, s.Pos, s.Val)
		return cs

	case *ir.FieldSet:
		bc.walkExpr(cs, s.Pos, s.Base)
		bc.walkExpr(cs, s.Pos, s.Val)
		return cs

	case *ir.IndexSet:
		bc.walkExpr(cs, s.Pos, s.Base)
		bc.walkExpr(cs, s.Pos, s.Index)
		bc.walkExpr(cs, s.Pos, s.Val)
		site := bc.cnt.next("bounds_set")
		bc.recordBounds(cs, s.Pos, site, s.Base, s.Index)
		return cs

	case *ir.MemStore:
		bc.walkExpr(cs, s.Pos, s.Addr)
		bc.walkExpr(cs, s.Pos, s.Val)
		havocAddrTaken(cs, bc.fn, collectAddrTakenLocals(bc.fn))
		return cs

	case *ir.MemCopy:
		bc.walkExpr(cs, s.Pos, s.Dst)
		bc.walkExpr(cs, s.Pos, s.Src)
		bc.walkExpr(cs, s.Pos, s.Len)
		havocAddrTaken(cs, bc.fn, collectAddrTakenLocals(bc.fn))
		return cs

	case *ir.MemZero:
		bc.walkExpr(cs, s.Pos, s.Dst)
		bc.walkExpr(cs, s.Pos, s.Len)
		havocAddrTaken(cs, bc.fn, collectAddrTakenLocals(bc.fn))
		return cs

	case *ir.HostSetProp:
		bc.walkExpr(cs, s.Pos, s.Val)
		return cs

	case *ir.HostSetIndex:
		bc.walkExpr(cs, s.Pos, s.Index)
		bc.walkExpr(cs, s.Pos, s.Val)
		return cs

	case *ir.If:
		site := bc.cnt.next("cond")
		if !cs.st.unreachable {
			if _, isLit := s.Cond.(*ir.ConstBool); !isLit {
				normCond := normalizeLenCall(s.Cond)
				closeDiffs(cs.st)
				if bc.ca.fc.proveCond(cs.st, normCond) {
					op := "cond_guard"
					if exprMentionsLen(normCond) {
						op = "bounds_guard"
					}
					thm := sanitizeIdent(bc.fn.Name) + "_" + strings.ReplaceAll(site, "#", "_")
					leanHash := hashLeanTheorem(bc.fn.Name, thm, bc.ca.fc.formatExpr(normCond), "omega")
					bc.hints[ir.ElisionSiteKey(bc.fn.Name, site)] = ir.ElisionProof{
						Op:              op,
						Site:            site,
						ProofMethod:     "diff_logic",
						LeanTheoremHash: leanHash,
						BranchConst:     1,
					}
					bc.prunedGuards = append(bc.prunedGuards, ir.ProofElisionRecord{
						Func:            bc.fn.Name,
						Op:              op,
						Site:            site,
						ProofMethod:     "diff_logic",
						LeanTheoremHash: leanHash,
					})
				} else if neg := negateBridgeCond(normCond); neg != nil && bc.ca.fc.proveCond(cs.st, neg) {
					op := "cond_guard"
					if exprMentionsLen(normCond) {
						op = "bounds_guard"
					}
					thm := sanitizeIdent(bc.fn.Name) + "_" + strings.ReplaceAll(site, "#", "_")
					leanHash := hashLeanTheorem(bc.fn.Name, thm, "!("+bc.ca.fc.formatExpr(normCond)+")", "omega")
					bc.hints[ir.ElisionSiteKey(bc.fn.Name, site)] = ir.ElisionProof{
						Op:              op,
						Site:            site,
						ProofMethod:     "diff_logic",
						LeanTheoremHash: leanHash,
						BranchConst:     -1,
					}
					bc.prunedGuards = append(bc.prunedGuards, ir.ProofElisionRecord{
						Func:            bc.fn.Name,
						Op:              op,
						Site:            site,
						ProofMethod:     "diff_logic",
						LeanTheoremHash: leanHash,
					})
				}
			}
		}
		bc.walkExpr(cs, s.Pos, s.Cond)
		normCond := normalizeLenCall(s.Cond)
		thenCS := cs.clone()
		bc.ca.refineCond(thenCS, normCond, true)
		closeDiffs(thenCS.st)
		thenOut := bc.walkBlock(thenCS, s.Then)

		elseCS := cs.clone()
		bc.ca.refineCond(elseCS, normCond, false)
		closeDiffs(elseCS.st)
		elseOut := bc.walkBlock(elseCS, s.Else)
		return thenOut.join(elseOut)

	case *ir.While:
		mutated := collectMutatedLocals(s.Body)
		entry := cs.clone()
		for lid := range mutated {
			entry.havocVar(lid)
			loc := bc.fn.LocalByID(lid)
			if tiv := typeInterval(loc.Type); tiv.Known {
				entry.st.setInterval(lid, tiv)
			}
			entry.st.affines[lid] = affineVar(lid)
		}
		bc.walkExpr(entry, s.Pos, s.Cond)
		guard := entry.clone()
		bc.ca.refineCond(guard, s.Cond, true)
		_ = bc.walkBlock(guard, s.Body)

		exit := entry.clone()
		if !hasLoopBreak(s.Body) {
			bc.ca.refineCond(exit, s.Cond, false)
		}
		return exit

	case *ir.ForRange:
		bc.walkExpr(cs, s.Pos, s.Start)
		bc.walkExpr(cs, s.Pos, s.End)
		startIv, startAf, _ := bc.ca.fc.evalAbstract(cs.st, normalizeLenCall(s.Start))
		endIv, endAf, _ := bc.ca.fc.evalAbstract(cs.st, normalizeLenCall(s.End))

		mutated := collectMutatedLocals(s.Body)
		bodyCS := cs.clone()
		for lid := range mutated {
			if lid != s.ItemID {
				bodyCS.havocVar(lid)
				loc := bc.fn.LocalByID(lid)
				if tiv := typeInterval(loc.Type); tiv.Known {
					bodyCS.st.setInterval(lid, tiv)
				}
				bodyCS.st.affines[lid] = affineVar(lid)
			}
		}
		bodyCS.havocVar(s.ItemID)
		bodyCS.st.affines[s.ItemID] = affineVar(s.ItemID)
		lo := int64(math.MinInt64)
		hi := int64(math.MaxInt64)
		hasLo, hasHi := false, false
		if startIv.Known {
			lo = startIv.Lo
			hasLo = true
		}
		if endIv.Known {
			if s.Inclusive {
				hi = endIv.Hi
			} else if endIv.Hi > math.MinInt64 {
				hi = endIv.Hi - 1
			}
			hasHi = true
		}
		if hasLo && hasHi && lo <= hi {
			bodyCS.st.setInterval(s.ItemID, rangeInterval(lo, hi))
		} else if hasLo {
			bodyCS.st.setInterval(s.ItemID, rangeInterval(lo, math.MaxInt64))
		} else if hasHi {
			bodyCS.st.setInterval(s.ItemID, rangeInterval(math.MinInt64, hi))
		}
		if startAf.valid && startAf.varA >= 0 && startAf.coeffA == 1 && startAf.varB == -1 {
			bodyCS.st.addDiff(startAf.varA, s.ItemID, -startAf.c)
		}
		if endAf.valid && endAf.varA >= 0 && endAf.coeffA == 1 && endAf.varB == -1 {
			delta := endAf.c - 1
			if s.Inclusive {
				delta = endAf.c
			}
			bodyCS.st.addDiff(s.ItemID, endAf.varA, delta)
		}
		_ = bc.walkBlock(bodyCS, s.Body)

		after := cs.clone()
		for lid := range mutated {
			after.havocVar(lid)
			loc := bc.fn.LocalByID(lid)
			if tiv := typeInterval(loc.Type); tiv.Known {
				after.st.setInterval(lid, tiv)
			}
			after.st.affines[lid] = affineVar(lid)
		}
		return after

	case *ir.Switch:
		bc.walkExpr(cs, s.Pos, s.Scrutinee)
		var joined *contractState
		for _, c := range s.Cases {
			arm := bc.walkBlock(cs.clone(), c.Body)
			if joined == nil {
				joined = arm
			} else {
				joined = joined.join(arm)
			}
		}
		def := bc.walkBlock(cs.clone(), s.Default)
		if joined == nil {
			return def
		}
		return joined.join(def)

	case *ir.Return:
		bc.walkExpr(cs, s.Pos, s.Val)
		cs.st.unreachable = true
		return cs

	case *ir.Fail:
		bc.walkExpr(cs, s.Pos, s.Val)
		cs.st.unreachable = true
		return cs

	case *ir.Defer:
		_ = bc.walkBlock(bc.havocState(), s.Body)
		return cs

	case *ir.ArenaBlock:
		bc.walkExpr(cs, s.Pos, s.Capacity)
		return bc.walkBlock(cs, s.Body)

	case *ir.RforkBlock:
		bc.walkExpr(cs, s.Pos, s.Flags)
		return bc.walkBlock(cs, s.Body)

	case *ir.MountStmt:
		bc.walkExpr(cs, s.Pos, s.Source)
		bc.walkExpr(cs, s.Pos, s.Target)
		bc.walkExpr(cs, s.Pos, s.Flags)
		return cs

	case *ir.BindStmt:
		bc.walkExpr(cs, s.Pos, s.Source)
		bc.walkExpr(cs, s.Pos, s.Target)
		bc.walkExpr(cs, s.Pos, s.Flags)
		return cs

	case *ir.ParBlock:
		for _, br := range s.Branches {
			_ = bc.walkBlock(bc.havocState(), br)
		}
		return bc.havocState()

	case *ir.AltBlock:
		for _, arm := range s.Arms {
			bc.walkExpr(cs, arm.Pos, arm.Channel)
			bc.walkExpr(cs, arm.Pos, arm.SendVal)
			_ = bc.walkBlock(bc.havocState(), arm.Body)
		}
		return bc.havocState()

	case *ir.SendStmt:
		bc.walkExpr(cs, s.Pos, s.Channel)
		bc.walkExpr(cs, s.Pos, s.Val)
		return cs

	case *ir.Eval:
		if call, ok := s.Expr.(*ir.Call); ok {
			norm := normalizeContractName(call.FuncName)
			switch norm {
			case "requires", "verify::requires", "verify::assume":
				bc.walkExpr(cs, s.Pos, s.Expr)
				if len(call.Args) >= 1 {
					bc.ca.refineCond(cs, call.Args[0], true)
				}
				return cs
			}
		}
		bc.walkExpr(cs, s.Pos, s.Expr)
		return cs

	default:
		return cs
	}
}

func (bc *bridgeCollector) havocState() *contractState {
	cs := newContractState(len(bc.fn.Params) + len(bc.fn.Locals))
	for i := 0; i < len(bc.fn.Params)+len(bc.fn.Locals); i++ {
		loc := bc.fn.LocalByID(i)
		if tiv := typeInterval(loc.Type); tiv.Known {
			cs.st.setInterval(i, tiv)
		}
		cs.st.affines[i] = affineVar(i)
	}
	return cs
}

func bridgeFixedInt(t ir.Type) bool {
	switch t.EffectiveKind() {
	case ir.TypeU8, ir.TypeI8, ir.TypeU16, ir.TypeI16, ir.TypeU32, ir.TypeI32, ir.TypeU64, ir.TypeI64:
		return true
	default:
		return false
	}
}

func normalizeLenCall(e ir.Expr) ir.Expr {
	switch ex := e.(type) {
	case *ir.Call:
		if ex.FuncName == "len" && len(ex.Args) == 1 {
			return &ir.SliceLen{Slice: ex.Args[0]}
		}
	case *ir.Binary:
		l := normalizeLenCall(ex.Left)
		r := normalizeLenCall(ex.Right)
		if l != ex.Left || r != ex.Right {
			cp := *ex
			cp.Left = l
			cp.Right = r
			return &cp
		}
	case *ir.Cast:
		s := normalizeLenCall(ex.Src)
		if s != ex.Src {
			return &ir.Cast{Src: s, DstTy: ex.DstTy}
		}
	}
	return e
}

func exprMentionsLen(e ir.Expr) bool {
	if e == nil {
		return false
	}
	switch ex := e.(type) {
	case *ir.SliceLen:
		return true
	case *ir.HostGetProp:
		return ex.Prop == "len" || ex.Prop == "length" || exprMentionsLen(ex.Obj)
	case *ir.Binary:
		return exprMentionsLen(ex.Left) || exprMentionsLen(ex.Right)
	case *ir.Unary:
		return exprMentionsLen(ex.Operand)
	case *ir.Cast:
		return exprMentionsLen(ex.Src)
	default:
		return false
	}
}

func negateBridgeCond(e ir.Expr) ir.Expr {
	b, ok := e.(*ir.Binary)
	if !ok {
		return nil
	}
	var neg string
	switch b.Op {
	case "<":
		neg = ">="
	case "<=":
		neg = ">"
	case ">":
		neg = "<="
	case ">=":
		neg = "<"
	case "==":
		neg = "!="
	case "!=":
		neg = "=="
	default:
		return nil
	}
	return &ir.Binary{Op: neg, Left: b.Left, Right: b.Right, Ty: ir.TyBool}
}
