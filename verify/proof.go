package verify

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// ObligationKind classifies a static proof obligation extracted from Typed MIR.
type ObligationKind string

const (
	ObligationRequires       ObligationKind = "requires"
	ObligationEnsures        ObligationKind = "ensures"
	ObligationDecreases      ObligationKind = "decreases"
	ObligationSliceBounds    ObligationKind = "slice_bounds"
	ObligationDivNonZero     ObligationKind = "div_nonzero"
	ObligationWireSize       ObligationKind = "wire_size"
	ObligationDec128Overflow ObligationKind = "dec128_overflow"
)

// LeanBinder represents one typed parameter or hypothesis binder for Lean 4 export.
type LeanBinder struct {
	Name string `json:"name"`
	Type string `json:"type"` // e.g. "Int", "Nat", "Bool", or hypothesis proposition
}

// Obligation records a single static verification condition and its discharge status.
type Obligation struct {
	ID          string         `json:"id"`
	Kind        ObligationKind `json:"kind"`
	Subject     string         `json:"subject"` // struct or function name
	Pos         ir.Pos         `json:"pos,omitempty"`
	Formula     string         `json:"formula"`
	Proven      bool           `json:"proven"`
	Method      string         `json:"method,omitempty"` // "interval", "diff_logic", "layout_exact", "structural_range", "ranking_decrease"
	Reason      string         `json:"reason,omitempty"`
	LeanTheorem string         `json:"lean_theorem,omitempty"`
	LeanBinders []LeanBinder   `json:"lean_binders,omitempty"`
	LeanProp    string         `json:"lean_prop,omitempty"`
	LeanTactic  string         `json:"lean_tactic,omitempty"`
}

// LassoViolation captures a temporal liveness or safety counterexample trace recorded
// in a VerificationLedger.
type LassoViolation struct {
	SpecName  string     `json:"spec_name"`
	FailureID string     `json:"failure_id"`
	Message   string     `json:"message"`
	Steps     []StepNote `json:"steps,omitempty"`
}

// FuncContract supplies optional explicit contract metadata for an `ir.Func`
// in addition to in-body `verify::requires`, `verify::ensures`, `verify::decreases`,
// `verify::invariant`, `assert`, and `@pic(digits=N)` attributes.
type FuncContract struct {
	Requires     []ir.Expr
	Ensures      []ir.Expr
	Decreases    ir.Expr
	Dec128Digits int // e.g. 18 for @pic(digits=18); 0 defaults to i64 Money range
}

// VerificationLedger summarizes all statically proven obligations, unproven obligations,
// and finite-state model-checking results for a Kuda compilation unit.
type VerificationLedger struct {
	Module              string           `json:"module"`
	ProvenStatic        []Obligation     `json:"proven_static"`
	UnprovenObligations []Obligation     `json:"unproven_obligations,omitempty"`
	ModelCheckedStates  int              `json:"model_checked_states"`
	ModelCheckedEdges   int              `json:"model_checked_edges"`
	LassoViolations     []LassoViolation `json:"lasso_violations,omitempty"`
}

// AllProven reports whether every static obligation was discharged and zero lasso
// or safety violations occurred during model checking.
func (vl *VerificationLedger) AllProven() bool {
	if vl == nil {
		return false
	}
	return len(vl.UnprovenObligations) == 0 && len(vl.LassoViolations) == 0
}

// RecordExplore merges finite-state BFS and temporal liveness reports into the ledger.
func (vl *VerificationLedger) RecordExplore(statesVisited, edgesExplored int, reports ...ProofReport) {
	if vl == nil {
		return
	}
	if statesVisited > 0 {
		vl.ModelCheckedStates += statesVisited
	}
	if edgesExplored > 0 {
		vl.ModelCheckedEdges += edgesExplored
	}
	for _, rep := range reports {
		if statesVisited == 0 && rep.StatesVisited > 0 {
			vl.ModelCheckedStates += rep.StatesVisited
		}
		if edgesExplored == 0 && rep.EdgesExplored > 0 {
			vl.ModelCheckedEdges += rep.EdgesExplored
		}
		if !rep.Verdict.OK() && rep.Witness != nil {
			vl.LassoViolations = append(vl.LassoViolations, LassoViolation{
				SpecName:  rep.Name,
				FailureID: rep.Witness.FailureID,
				Message:   rep.Witness.Message,
				Steps:     append([]StepNote(nil), rep.Witness.Steps...),
			})
		}
	}
}

// MarshalJSONIndent serializes the ledger as deterministic indented JSON.
func (vl *VerificationLedger) MarshalJSONIndent() ([]byte, error) {
	return json.MarshalIndent(vl, "", "  ")
}

// Format renders a concise human-readable verification ledger summary.
func (vl *VerificationLedger) Format() string {
	if vl == nil {
		return "ledger: <nil>\n"
	}
	var sb strings.Builder
	status := "PROVED"
	if !vl.AllProven() {
		status = "INCOMPLETE"
	}
	if len(vl.LassoViolations) > 0 {
		status = "VIOLATED"
	}
	fmt.Fprintf(&sb, "ledger [%s] %s: %d proven static, %d unproven, %d states (%d edges), %d lasso violations\n",
		status, vl.Module, len(vl.ProvenStatic), len(vl.UnprovenObligations),
		vl.ModelCheckedStates, vl.ModelCheckedEdges, len(vl.LassoViolations))
	for _, ob := range vl.ProvenStatic {
		fmt.Fprintf(&sb, "  [PROVED:%s] %s (%s): %s [%s]\n",
			ob.Kind, ob.Subject, ob.ID, ob.Formula, ob.Method)
	}
	for _, ob := range vl.UnprovenObligations {
		fmt.Fprintf(&sb, "  [UNPROVEN:%s] %s (%s): %s (%s)\n",
			ob.Kind, ob.Subject, ob.ID, ob.Formula, ob.Reason)
	}
	for _, lv := range vl.LassoViolations {
		fmt.Fprintf(&sb, "  [LASSO:%s] %s: %s (%d steps)\n",
			lv.FailureID, lv.SpecName, lv.Message, len(lv.Steps))
	}
	return sb.String()
}

// ── Interval & Difference-Logic Abstract Domains ──────────────────────────────

// Interval represents a closed integer interval [Lo, Hi] over int64, or Top when !Known.
type Interval struct {
	Lo    int64
	Hi    int64
	Known bool
}

func unknownInterval() Interval { return Interval{} }

func constInterval(v int64) Interval { return Interval{Lo: v, Hi: v, Known: true} }

func rangeInterval(lo, hi int64) Interval {
	if lo > hi {
		return Interval{}
	}
	return Interval{Lo: lo, Hi: hi, Known: true}
}

func (iv Interval) String() string {
	if !iv.Known {
		return "[-inf, +inf]"
	}
	return fmt.Sprintf("[%d, %d]", iv.Lo, iv.Hi)
}

func (iv Interval) intersect(o Interval) (Interval, bool) {
	if !iv.Known {
		return o, true
	}
	if !o.Known {
		return iv, true
	}
	lo := max(iv.Lo, o.Lo)
	hi := min(iv.Hi, o.Hi)
	if lo > hi {
		return Interval{}, false
	}
	return Interval{Lo: lo, Hi: hi, Known: true}, true
}

func (iv Interval) join(o Interval) Interval {
	if !iv.Known || !o.Known {
		return Interval{}
	}
	return Interval{Lo: min(iv.Lo, o.Lo), Hi: max(iv.Hi, o.Hi), Known: true}
}

func typeInterval(t ir.Type) Interval {
	switch t.EffectiveKind() {
	case ir.TypeBool:
		return rangeInterval(0, 1)
	case ir.TypeU8:
		return rangeInterval(0, 255)
	case ir.TypeU16:
		return rangeInterval(0, 65535)
	case ir.TypeU32:
		return rangeInterval(0, math.MaxUint32)
	case ir.TypeI8:
		return rangeInterval(math.MinInt8, math.MaxInt8)
	case ir.TypeI16:
		return rangeInterval(math.MinInt16, math.MaxInt16)
	case ir.TypeI32:
		return rangeInterval(math.MinInt32, math.MaxInt32)
	case ir.TypeU64, ir.TypeUsize:
		// Values fitting in signed non-negative analysis domain are >= 0.
		return rangeInterval(0, math.MaxInt64)
	case ir.TypeI64, ir.TypeIsize:
		return rangeInterval(math.MinInt64, math.MaxInt64)
	default:
		return unknownInterval()
	}
}

func checkedAddI64(a, b int64) (int64, bool) {
	if b > 0 && a > math.MaxInt64-b {
		return 0, false
	}
	if b < 0 && a < math.MinInt64-b {
		return 0, false
	}
	return a + b, true
}

func checkedSubI64(a, b int64) (int64, bool) {
	if b < 0 && a > math.MaxInt64+b {
		return 0, false
	}
	if b > 0 && a < math.MinInt64+b {
		return 0, false
	}
	return a - b, true
}

func checkedMulI64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if a == -1 && b == math.MinInt64 {
		return 0, false
	}
	if b == -1 && a == math.MinInt64 {
		return 0, false
	}
	res := a * b
	if res/a != b {
		return 0, false
	}
	return res, true
}

func addIntervals(a, b Interval) (Interval, bool) {
	if !a.Known || !b.Known {
		return unknownInterval(), false
	}
	lo, ok1 := checkedAddI64(a.Lo, b.Lo)
	hi, ok2 := checkedAddI64(a.Hi, b.Hi)
	if !ok1 || !ok2 {
		return unknownInterval(), false
	}
	return rangeInterval(lo, hi), true
}

func subIntervals(a, b Interval) (Interval, bool) {
	if !a.Known || !b.Known {
		return unknownInterval(), false
	}
	lo, ok1 := checkedSubI64(a.Lo, b.Hi)
	hi, ok2 := checkedSubI64(a.Hi, b.Lo)
	if !ok1 || !ok2 {
		return unknownInterval(), false
	}
	return rangeInterval(lo, hi), true
}

func mulIntervals(a, b Interval) (Interval, bool) {
	if !a.Known || !b.Known {
		return unknownInterval(), false
	}
	p1, ok1 := checkedMulI64(a.Lo, b.Lo)
	p2, ok2 := checkedMulI64(a.Lo, b.Hi)
	p3, ok3 := checkedMulI64(a.Hi, b.Lo)
	p4, ok4 := checkedMulI64(a.Hi, b.Hi)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return unknownInterval(), false
	}
	lo := min(min(p1, p2), min(p3, p4))
	hi := max(max(p1, p2), max(p3, p4))
	return rangeInterval(lo, hi), true
}

// affineExpr represents `coeffA*varA + coeffB*varB + constTerm` where coefficients are in {-1, 0, +1}.
// This lets difference logic discharge 2-variable sums like `(t0 + step_ns) < (t0 + ttl_ns)`
// by cancelling `t0` and querying `step_ns - ttl_ns <= -1`!
type affineExpr struct {
	valid  bool
	varA   int
	coeffA int // -1, 0, +1
	varB   int
	coeffB int // -1, 0, +1
	c      int64
}

func affineConst(c int64) affineExpr {
	return affineExpr{valid: true, varA: -1, varB: -1, c: c}
}

func affineVar(v int) affineExpr {
	return affineExpr{valid: true, varA: v, coeffA: 1, varB: -1}
}

func addAffine(a, b affineExpr, negateB bool) affineExpr {
	if !a.valid || !b.valid {
		return affineExpr{}
	}
	terms := make(map[int]int, 4)
	if a.varA >= 0 && a.coeffA != 0 {
		terms[a.varA] += a.coeffA
	}
	if a.varB >= 0 && a.coeffB != 0 {
		terms[a.varB] += a.coeffB
	}
	mult := 1
	if negateB {
		mult = -1
	}
	if b.varA >= 0 && b.coeffA != 0 {
		terms[b.varA] += mult * b.coeffA
	}
	if b.varB >= 0 && b.coeffB != 0 {
		terms[b.varB] += mult * b.coeffB
	}
	var c int64
	var ok bool
	if negateB {
		c, ok = checkedSubI64(a.c, b.c)
	} else {
		c, ok = checkedAddI64(a.c, b.c)
	}
	if !ok {
		return affineExpr{}
	}
	out := affineExpr{valid: true, varA: -1, varB: -1, c: c}
	var keys []int
	for k, v := range terms {
		if v != 0 {
			keys = append(keys, k)
		}
	}
	sort.Ints(keys)
	if len(keys) > 2 {
		return affineExpr{}
	}
	for idx, k := range keys {
		v := terms[k]
		if v != 1 && v != -1 {
			return affineExpr{}
		}
		if idx == 0 {
			out.varA, out.coeffA = k, v
		} else {
			out.varB, out.coeffB = k, v
		}
	}
	return out
}

type diffEdgeKey struct {
	x int // represents `var[x] - var[y] <= c`
	y int
}

// abstractState holds interval bounds, affine definitions, and difference-logic constraints
// (`var[x] - var[y] <= c`) over virtual variable slots:
//   - 0 .. numLocals-1: MIR parameters and local variables
//   - numLocals .. 2*numLocals-1: length pseudo-variable `len(local_i)`
//   - 2*numLocals: return value pseudo-variable `result`
type abstractState struct {
	numLocals   int
	unreachable bool
	intervals   map[int]Interval
	diffs       map[diffEdgeKey]int64
	affines     map[int]affineExpr
}

func newAbstractState(numLocals int) *abstractState {
	return &abstractState{
		numLocals: numLocals,
		intervals: make(map[int]Interval, numLocals*2+2),
		diffs:     make(map[diffEdgeKey]int64, 32),
		affines:   make(map[int]affineExpr, numLocals+2),
	}
}

func (st *abstractState) lenVar(localID int) int { return st.numLocals + localID }
func (st *abstractState) retVar() int            { return st.numLocals * 2 }

func (st *abstractState) clone() *abstractState {
	cp := &abstractState{
		numLocals:   st.numLocals,
		unreachable: st.unreachable,
		intervals:   make(map[int]Interval, len(st.intervals)),
		diffs:       make(map[diffEdgeKey]int64, len(st.diffs)),
		affines:     make(map[int]affineExpr, len(st.affines)),
	}
	for k, v := range st.intervals {
		cp.intervals[k] = v
	}
	for k, v := range st.diffs {
		cp.diffs[k] = v
	}
	for k, v := range st.affines {
		cp.affines[k] = v
	}
	return cp
}

func (st *abstractState) join(other *abstractState) *abstractState {
	if st.unreachable {
		return other.clone()
	}
	if other.unreachable {
		return st.clone()
	}
	out := newAbstractState(st.numLocals)
	for k, iv1 := range st.intervals {
		if iv2, ok := other.intervals[k]; ok {
			j := iv1.join(iv2)
			if j.Known {
				out.intervals[k] = j
			}
		}
	}
	for k, c1 := range st.diffs {
		if c2, ok := other.diffs[k]; ok {
			out.diffs[k] = max(c1, c2)
		}
	}
	for k, af1 := range st.affines {
		if af2, ok := other.affines[k]; ok && af1 == af2 {
			out.affines[k] = af1
		}
	}
	return out
}

func (st *abstractState) getInterval(v int) Interval {
	if iv, ok := st.intervals[v]; ok {
		return iv
	}
	return unknownInterval()
}

func (st *abstractState) setInterval(v int, iv Interval) {
	if !iv.Known {
		delete(st.intervals, v)
		return
	}
	st.intervals[v] = iv
}

func (st *abstractState) tightenInterval(v int, bound Interval) {
	cur := st.getInterval(v)
	merged, ok := cur.intersect(bound)
	if !ok {
		st.unreachable = true
		return
	}
	if merged.Known {
		st.intervals[v] = merged
	}
}

// havocVar clears all facts referencing variable v before reassigning v.
func (st *abstractState) havocVar(v int) {
	delete(st.intervals, v)
	delete(st.affines, v)
	for k := range st.diffs {
		if k.x == v || k.y == v {
			delete(st.diffs, k)
		}
	}
	for k, af := range st.affines {
		if af.varA == v || af.varB == v {
			delete(st.affines, k)
		}
	}
}

// addDiff records `var[x] - var[y] <= c` and performs bounded transitive relaxation.
func (st *abstractState) addDiff(x, y int, c int64) {
	if st.unreachable || x < 0 || y < 0 {
		return
	}
	if x == y {
		if c < 0 {
			st.unreachable = true
		}
		return
	}
	key := diffEdgeKey{x: x, y: y}
	if old, ok := st.diffs[key]; ok && old <= c {
		return
	}
	st.diffs[key] = c

	// Check negative cycle with reverse edge `y - x <= rev`.
	if rev, ok := st.diffs[diffEdgeKey{x: y, y: x}]; ok {
		if sum, okSum := checkedAddI64(c, rev); okSum && sum < 0 {
			st.unreachable = true
			return
		}
	}

	// Propagate intervals across the new edge: x <= y + c and y >= x - c.
	if yIv := st.getInterval(y); yIv.Known {
		if hi, ok := checkedAddI64(yIv.Hi, c); ok {
			st.tightenInterval(x, rangeInterval(math.MinInt64, hi))
		}
	}
	if xIv := st.getInterval(x); xIv.Known {
		if lo, ok := checkedSubI64(xIv.Lo, c); ok {
			st.tightenInterval(y, rangeInterval(lo, math.MaxInt64))
		}
	}

	// Single-hop transitive closure through x and y (`u - x <= c1` => `u - y <= c1 + c`,
	// and `y - w <= c2` => `x - w <= c + c2`).
	type pending struct {
		u, w int
		cost int64
	}
	var updates []pending
	for k, c1 := range st.diffs {
		if k.y == x && k.x != y {
			if tot, ok := checkedAddI64(c1, c); ok {
				updates = append(updates, pending{u: k.x, w: y, cost: tot})
			}
		}
		if k.x == y && k.y != x {
			if tot, ok := checkedAddI64(c, c1); ok {
				updates = append(updates, pending{u: x, w: k.y, cost: tot})
			}
		}
	}
	for _, up := range updates {
		uk := diffEdgeKey{x: up.u, y: up.w}
		if old, ok := st.diffs[uk]; !ok || up.cost < old {
			st.diffs[uk] = up.cost
		}
	}
}

// upperBoundDiff returns `(maxVal, true)` if `var[x] - var[y] <= maxVal` is provable
// from either difference constraints or known intervals.
func (st *abstractState) upperBoundDiff(x, y int) (int64, bool) {
	if x == y {
		return 0, true
	}
	best := int64(math.MaxInt64)
	found := false
	if c, ok := st.diffs[diffEdgeKey{x: x, y: y}]; ok {
		best = c
		found = true
	}
	xIv := st.getInterval(x)
	yIv := st.getInterval(y)
	if xIv.Known && yIv.Known {
		if diff, ok := checkedSubI64(xIv.Hi, yIv.Lo); ok {
			if !found || diff < best {
				best = diff
				found = true
			}
		}
	}
	return best, found
}

// ── Static Proof Discharger ───────────────────────────────────────────────────

// DischargeModule analyzes `mod` (including `@wire` layouts and pure `ir.Func` bodies)
// and returns a structured `VerificationLedger` classifying every extracted obligation
// into `ProvenStatic` or `UnprovenObligations`.
func DischargeModule(mod *ir.Module, extraContracts ...map[string]FuncContract) *VerificationLedger {
	pkg := "module"
	if mod != nil && mod.Package != "" {
		pkg = mod.Package
	}
	ledger := &VerificationLedger{
		Module:       pkg,
		ProvenStatic: make([]Obligation, 0),
	}
	if mod == nil {
		return ledger
	}

	var contractMap map[string]FuncContract
	if len(extraContracts) > 0 {
		contractMap = extraContracts[0]
	}

	dis := &moduleDischarger{
		mod:       mod,
		contracts: contractMap,
		ledger:    ledger,
		consts:    make(map[string]int64, len(mod.Consts)),
		structs:   make(map[string]*ir.StructDef, len(mod.Structs)),
		enums:     make(map[string]*ir.EnumDef, len(mod.Enums)),
	}
	for _, c := range mod.Consts {
		if c.Type.IsSigned() {
			dis.consts[c.Name] = c.ValI64
		} else {
			dis.consts[c.Name] = int64(c.ValU64)
		}
	}
	for _, s := range mod.Structs {
		dis.structs[s.Name] = s
	}
	for _, e := range mod.Enums {
		dis.enums[e.Name] = e
	}

	// 1. Discharge `@wire` struct layout & exact byte-size obligations.
	for _, sd := range mod.Structs {
		if sd.Repr == ir.ReprWire {
			dis.dischargeWireStruct(sd)
		}
	}

	// 2. Discharge pure functions (`uses {}` / `fn.IsPure()`).
	for _, fn := range mod.Funcs {
		if !fn.IsPure() {
			continue
		}
		dis.dischargeFunc(fn)
	}

	return ledger
}

type moduleDischarger struct {
	mod       *ir.Module
	contracts map[string]FuncContract
	ledger    *VerificationLedger
	consts    map[string]int64
	structs   map[string]*ir.StructDef
	enums     map[string]*ir.EnumDef
	seq       int
}

func (d *moduleDischarger) nextID(prefix string) string {
	d.seq++
	return fmt.Sprintf("%s_%03d", prefix, d.seq)
}

func (d *moduleDischarger) record(ob Obligation) {
	if ob.Proven {
		d.ledger.ProvenStatic = append(d.ledger.ProvenStatic, ob)
	} else {
		d.ledger.UnprovenObligations = append(d.ledger.UnprovenObligations, ob)
	}
}

func (d *moduleDischarger) dischargeWireStruct(sd *ir.StructDef) {
	var curOff uint32
	var terms []string
	allContiguous := true
	reason := ""

	for _, f := range sd.Fields {
		sz := f.Size
		if sz == 0 {
			if computedSz, _, ok := ir.TypeSizeAlign(f.Type, 8, d.structs, d.enums); ok {
				sz = computedSz
			}
		}
		if f.Offset != curOff {
			allContiguous = false
			reason = fmt.Sprintf("field %s offset=%d != packed offset=%d", f.Name, f.Offset, curOff)
			break
		}
		terms = append(terms, strconv.FormatUint(uint64(sz), 10))
		curOff += sz
	}

	targetSize := sd.WireSize
	if targetSize == 0 {
		targetSize = sd.Size
	}
	if allContiguous && sd.Size != 0 && curOff != sd.Size {
		allContiguous = false
		reason = fmt.Sprintf("packed sum %d != struct Size %d", curOff, sd.Size)
	}
	if allContiguous && targetSize != 0 && curOff != targetSize {
		allContiguous = false
		reason = fmt.Sprintf("packed sum %d != declared @wire(size=%d)", curOff, targetSize)
	}

	sumExpr := "0"
	if len(terms) > 0 {
		sumExpr = strings.Join(terms, " + ")
	}
	formula := fmt.Sprintf("sizeof(%s) == %s == %d", sd.Name, sumExpr, targetSize)
	leanProp := fmt.Sprintf("%s = %d", sumExpr, targetSize)
	thmName := sanitizeIdent(strings.ToLower(sd.Name)) + "_wire_size_exact"

	d.record(Obligation{
		ID:          d.nextID("wire"),
		Kind:        ObligationWireSize,
		Subject:     sd.Name,
		Pos:         sd.Pos,
		Formula:     formula,
		Proven:      allContiguous,
		Method:      "layout_exact",
		Reason:      reason,
		LeanTheorem: thmName,
		LeanProp:    leanProp,
		LeanTactic:  "decide",
	})
}

func parsePicDigitsFromAttrs(attrs []string) int {
	for _, a := range attrs {
		s := strings.ReplaceAll(strings.ToLower(a), " ", "")
		if idx := strings.Index(s, "digits="); idx >= 0 {
			rest := s[idx+len("digits="):]
			end := 0
			for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
				end++
			}
			if end > 0 {
				if n, err := strconv.Atoi(rest[:end]); err == nil && n > 0 {
					return n
				}
			}
		}
	}
	return 0
}

func picBoundForDigits(digits int) (int64, bool) {
	if digits <= 0 || digits > 18 {
		return math.MaxInt64, false
	}
	bound := int64(1)
	for i := 0; i < digits; i++ {
		bound *= 10
	}
	return bound - 1, true
}

func (d *moduleDischarger) dischargeFunc(fn *ir.Func) {
	numLocals := len(fn.Params) + len(fn.Locals)
	st := newAbstractState(numLocals)

	for _, p := range fn.Params {
		iv := typeInterval(p.Type)
		if iv.Known {
			st.setInterval(p.ID, iv)
		}
		st.affines[p.ID] = affineVar(p.ID)
		if p.Type.Kind == ir.TypeArray {
			st.setInterval(st.lenVar(p.ID), constInterval(int64(p.Type.ArrayLen)))
		} else if p.Type.Kind == ir.TypeSlice || p.Type.Kind == ir.TypeStr {
			st.setInterval(st.lenVar(p.ID), rangeInterval(0, math.MaxInt32))
		}
	}
	for _, loc := range fn.Locals {
		iv := typeInterval(loc.Type)
		if iv.Known {
			st.setInterval(loc.ID, iv)
		}
		if loc.Type.Kind == ir.TypeArray {
			st.setInterval(st.lenVar(loc.ID), constInterval(int64(loc.Type.ArrayLen)))
		} else if loc.Type.Kind == ir.TypeSlice || loc.Type.Kind == ir.TypeStr {
			st.setInterval(st.lenVar(loc.ID), rangeInterval(0, math.MaxInt32))
		}
	}

	var contract FuncContract
	if d.contracts != nil {
		contract = d.contracts[fn.Name]
	}
	if contract.Dec128Digits == 0 {
		contract.Dec128Digits = parsePicDigitsFromAttrs(fn.Attrs)
	}

	fc := &funcDischarger{
		parent:      d,
		fn:          fn,
		contract:    contract,
		precondExpr: append([]ir.Expr(nil), contract.Requires...),
	}

	// Apply external `Requires` preconditions as assumptions on entry AND record them.
	for _, req := range contract.Requires {
		fc.refineCond(st, req, true)
		fc.parent.record(Obligation{
			ID:          fc.parent.nextID("req"),
			Kind:        ObligationRequires,
			Subject:     fn.Name,
			Pos:         fn.Pos,
			Formula:     fc.formatExpr(req),
			Proven:      true,
			Method:      "precondition_assumed",
			LeanTheorem: sanitizeIdent(fn.Name) + "_requires_well_formed",
			LeanBinders: fc.leanBinders(st, false),
			LeanProp:    "True",
			LeanTactic:  "decide",
		})
	}

	endSt := fc.analyzeBlock(st, fn.Body)

	// Check any external `Ensures` postconditions at function fallthrough if reachable.
	if !endSt.unreachable {
		for _, ens := range contract.Ensures {
			fc.checkPredicateObligation(endSt, ObligationEnsures, fn.Pos, ens, "postcondition")
		}
	}
}

type funcDischarger struct {
	parent      *moduleDischarger
	fn          *ir.Func
	contract    FuncContract
	precondExpr []ir.Expr
}

func (fc *funcDischarger) localName(id int) string {
	if id == fc.numLocals()*2 {
		return "result"
	}
	if id >= fc.numLocals() && id < fc.numLocals()*2 {
		base := fc.fn.LocalByID(id - fc.numLocals())
		name := base.RawName
		if name == "" {
			name = base.Name
		}
		if name == "" {
			name = fmt.Sprintf("v%d", base.ID)
		}
		return sanitizeLeanVar(name) + "_len"
	}
	loc := fc.fn.LocalByID(id)
	if loc.RawName != "" {
		return sanitizeLeanVar(loc.RawName)
	}
	if loc.Name != "" {
		return sanitizeLeanVar(loc.Name)
	}
	return fmt.Sprintf("v%d", id)
}

func (fc *funcDischarger) numLocals() int {
	return len(fc.fn.Params) + len(fc.fn.Locals)
}

func sanitizeIdent(s string) string {
	var sb strings.Builder
	for i, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_':
			sb.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				sb.WriteByte('_')
			}
			sb.WriteRune(r)
		default:
			sb.WriteByte('_')
		}
	}
	out := strings.Trim(sb.String(), "_")
	if out == "" {
		return "item"
	}
	return out
}

func sanitizeLeanVar(s string) string {
	id := sanitizeIdent(s)
	switch id {
	case "def", "theorem", "lemma", "structure", "inductive", "where", "by", "end",
		"namespace", "section", "open", "import", "module", "if", "then", "else",
		"match", "with", "let", "in", "have", "fun", "forall", "Type", "Prop", "sorry":
		return id + "_v"
	}
	return id
}

func (fc *funcDischarger) leanBinders(st *abstractState, includeResult bool) []LeanBinder {
	var binders []LeanBinder
	seen := make(map[string]bool)
	total := fc.numLocals()

	addVar := func(id int) {
		name := fc.localName(id)
		if seen[name] {
			return
		}
		seen[name] = true
		binders = append(binders, LeanBinder{Name: name, Type: "Int"})
		if iv := st.getInterval(id); iv.Known {
			if iv.Lo == iv.Hi {
				binders = append(binders, LeanBinder{
					Name: "h_" + name + "_eq",
					Type: fmt.Sprintf("%s = %d", name, iv.Lo),
				})
			} else {
				if iv.Lo > math.MinInt64/2 {
					binders = append(binders, LeanBinder{
						Name: "h_" + name + "_lo",
						Type: fmt.Sprintf("%d <= %s", iv.Lo, name),
					})
				}
				if iv.Hi < math.MaxInt64/2 {
					binders = append(binders, LeanBinder{
						Name: "h_" + name + "_hi",
						Type: fmt.Sprintf("%s <= %d", name, iv.Hi),
					})
				}
			}
		}
	}

	for _, p := range fc.fn.Params {
		addVar(p.ID)
		if p.Type.Kind == ir.TypeSlice || p.Type.Kind == ir.TypeArray || p.Type.Kind == ir.TypeStr {
			addVar(st.lenVar(p.ID))
		}
	}
	for _, loc := range fc.fn.Locals {
		if _, hasIv := st.intervals[loc.ID]; hasIv {
			addVar(loc.ID)
		} else if _, hasAf := st.affines[loc.ID]; hasAf {
			addVar(loc.ID)
		}
		if loc.Type.Kind == ir.TypeSlice || loc.Type.Kind == ir.TypeArray || loc.Type.Kind == ir.TypeStr {
			if _, hasLen := st.intervals[st.lenVar(loc.ID)]; hasLen {
				addVar(st.lenVar(loc.ID))
			}
		}
	}
	if includeResult {
		addVar(total * 2)
	}

	// Emit affine equalities and difference-logic hypotheses so Lean's `omega` tactic
	// receives the exact linear arithmetic facts discovered by our abstract domain!
	hypIdx := 0
	for vid := 0; vid <= total*2; vid++ {
		af, ok := st.affines[vid]
		if !ok || !af.valid {
			continue
		}
		if af.varA == vid && af.coeffA == 1 && af.varB == -1 && af.c == 0 {
			continue
		}
		vName := fc.localName(vid)
		if !seen[vName] {
			continue
		}
		rhs, okRhs := fc.formatAffineForLean(af, seen)
		if !okRhs {
			continue
		}
		hypIdx++
		binders = append(binders, LeanBinder{
			Name: fmt.Sprintf("h_af_%d", hypIdx),
			Type: fmt.Sprintf("%s = %s", vName, rhs),
		})
	}

	type diffPair struct {
		x, y int
		c    int64
	}
	var pairs []diffPair
	for k, c := range st.diffs {
		xName := fc.localName(k.x)
		yName := fc.localName(k.y)
		if seen[xName] && seen[yName] && c > math.MinInt64/4 && c < math.MaxInt64/4 {
			pairs = append(pairs, diffPair{x: k.x, y: k.y, c: c})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].x != pairs[j].x {
			return pairs[i].x < pairs[j].x
		}
		return pairs[i].y < pairs[j].y
	})
	for _, dp := range pairs {
		hypIdx++
		binders = append(binders, LeanBinder{
			Name: fmt.Sprintf("h_dl_%d", hypIdx),
			Type: fmt.Sprintf("%s - %s <= %d", fc.localName(dp.x), fc.localName(dp.y), dp.c),
		})
	}

	return binders
}

func (fc *funcDischarger) formatAffineForLean(af affineExpr, active map[string]bool) (string, bool) {
	if !af.valid {
		return "", false
	}
	var parts []string
	if af.varA >= 0 && af.coeffA != 0 {
		nA := fc.localName(af.varA)
		if !active[nA] {
			return "", false
		}
		if af.coeffA == 1 {
			parts = append(parts, nA)
		} else {
			parts = append(parts, fmt.Sprintf("(-%s)", nA))
		}
	}
	if af.varB >= 0 && af.coeffB != 0 {
		nB := fc.localName(af.varB)
		if !active[nB] {
			return "", false
		}
		if af.coeffB == 1 {
			parts = append(parts, nB)
		} else {
			parts = append(parts, fmt.Sprintf("(-%s)", nB))
		}
	}
	if af.c != 0 || len(parts) == 0 {
		if af.c < 0 {
			parts = append(parts, fmt.Sprintf("(%d)", af.c))
		} else {
			parts = append(parts, strconv.FormatInt(af.c, 10))
		}
	}
	return strings.Join(parts, " + "), true
}

func (fc *funcDischarger) analyzeBlock(st *abstractState, stmts []ir.Stmt) *abstractState {
	cur := st.clone()
	for _, stmt := range stmts {
		if cur.unreachable {
			break
		}
		cur = fc.analyzeStmt(cur, stmt)
	}
	return cur
}

func (fc *funcDischarger) analyzeStmt(st *abstractState, stmt ir.Stmt) *abstractState {
	switch s := stmt.(type) {
	case *ir.LocalSet:
		fc.checkExprObligations(st, s.Pos, s.Val)
		iv, af, lenIv := fc.evalAbstract(st, s.Val)
		st.havocVar(s.LocalID)
		loc := fc.fn.LocalByID(s.LocalID)
		tIv := typeInterval(loc.Type)
		if merged, ok := iv.intersect(tIv); ok && merged.Known {
			st.setInterval(s.LocalID, merged)
		} else if iv.Known {
			st.setInterval(s.LocalID, iv)
		} else if tIv.Known {
			st.setInterval(s.LocalID, tIv)
		}
		if af.valid {
			st.affines[s.LocalID] = af
			fc.recordAffineDiffs(st, s.LocalID, af)
		} else {
			st.affines[s.LocalID] = affineVar(s.LocalID)
		}
		if lenIv.Known {
			st.havocVar(st.lenVar(s.LocalID))
			st.setInterval(st.lenVar(s.LocalID), lenIv)
		}
		return st

	case *ir.IndexSet:
		fc.checkExprObligations(st, s.Pos, s.Base)
		fc.checkExprObligations(st, s.Pos, s.Index)
		fc.checkExprObligations(st, s.Pos, s.Val)
		fc.checkIndexBounds(st, s.Pos, s.Base, s.Index)
		return st

	case *ir.Eval:
		if call, ok := s.Expr.(*ir.Call); ok {
			if handled := fc.handleContractCall(st, s.Pos, call); handled {
				return st
			}
		}
		fc.checkExprObligations(st, s.Pos, s.Expr)
		return st

	case *ir.If:
		fc.checkExprObligations(st, s.Pos, s.Cond)
		thenSt := st.clone()
		fc.refineCond(thenSt, s.Cond, true)
		thenOut := fc.analyzeBlock(thenSt, s.Then)

		elseSt := st.clone()
		fc.refineCond(elseSt, s.Cond, false)
		elseOut := fc.analyzeBlock(elseSt, s.Else)

		return thenOut.join(elseOut)

	case *ir.ForRange:
		fc.checkExprObligations(st, s.Pos, s.Start)
		fc.checkExprObligations(st, s.Pos, s.End)
		startIv, startAf, _ := fc.evalAbstract(st, s.Start)
		endIv, endAf, _ := fc.evalAbstract(st, s.End)

		// Structural termination obligation for `ForRange`.
		startStr := fc.formatExpr(s.Start)
		endStr := fc.formatExpr(s.End)
		fc.parent.record(Obligation{
			ID:          fc.parent.nextID("dec"),
			Kind:        ObligationDecreases,
			Subject:     fc.fn.Name,
			Pos:         s.Pos,
			Formula:     fmt.Sprintf("for %s in %s..%s terminates in max(0, %s - %s) steps", fc.localName(s.ItemID), startStr, endStr, endStr, startStr),
			Proven:      true,
			Method:      "structural_range",
			LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("range_term"),
			LeanBinders: []LeanBinder{{Name: "i", Type: "Int"}, {Name: "n", Type: "Int"}, {Name: "h", Type: "i < n"}},
			LeanProp:    "0 <= n - i /\\ (n - (i + 1)) < (n - i)",
			LeanTactic:  "omega",
		})

		bodySt := st.clone()
		// Havoc locals mutated inside loop body (conservative soundness) while keeping unmodified outer bounds.
		mutated := collectMutatedLocals(s.Body)
		for lid := range mutated {
			if lid != s.ItemID {
				bodySt.havocVar(lid)
				loc := fc.fn.LocalByID(lid)
				if tiv := typeInterval(loc.Type); tiv.Known {
					bodySt.setInterval(lid, tiv)
				}
				bodySt.affines[lid] = affineVar(lid)
			}
		}

		bodySt.havocVar(s.ItemID)
		bodySt.affines[s.ItemID] = affineVar(s.ItemID)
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
			bodySt.setInterval(s.ItemID, rangeInterval(lo, hi))
		} else if hasLo {
			bodySt.setInterval(s.ItemID, rangeInterval(lo, math.MaxInt64))
		} else if hasHi {
			bodySt.setInterval(s.ItemID, rangeInterval(math.MinInt64, hi))
		}

		// Record difference-logic bounds `start <= item` and `item <= end - 1` (or `<= end`).
		if startAf.valid && startAf.varA >= 0 && startAf.coeffA == 1 && startAf.varB == -1 {
			// startVar + c <= item  ==>  startVar - item <= -c
			bodySt.addDiff(startAf.varA, s.ItemID, -startAf.c)
		}
		if endAf.valid && endAf.varA >= 0 && endAf.coeffA == 1 && endAf.varB == -1 {
			// item <= endVar + c - 1  ==>  item - endVar <= c - 1
			delta := endAf.c - 1
			if s.Inclusive {
				delta = endAf.c
			}
			bodySt.addDiff(s.ItemID, endAf.varA, delta)
		}

		_ = fc.analyzeBlock(bodySt, s.Body)

		afterSt := st.clone()
		for lid := range mutated {
			afterSt.havocVar(lid)
			loc := fc.fn.LocalByID(lid)
			if tiv := typeInterval(loc.Type); tiv.Known {
				afterSt.setInterval(lid, tiv)
			}
			afterSt.affines[lid] = affineVar(lid)
		}
		return afterSt

	case *ir.While:
		return fc.analyzeWhile(st, s)

	case *ir.Return:
		if s.Val != nil {
			fc.checkExprObligations(st, s.Pos, s.Val)
			iv, af, _ := fc.evalAbstract(st, s.Val)
			retV := st.retVar()
			st.havocVar(retV)
			if iv.Known {
				st.setInterval(retV, iv)
			}
			if af.valid {
				st.affines[retV] = af
				fc.recordAffineDiffs(st, retV, af)
			}
		}
		for _, ens := range fc.contract.Ensures {
			fc.checkPredicateObligation(st, ObligationEnsures, s.Pos, ens, "return postcondition")
		}
		st.unreachable = true
		return st

	case *ir.Fail:
		if s.Val != nil {
			fc.checkExprObligations(st, s.Pos, s.Val)
		}
		st.unreachable = true
		return st

	case *ir.ArenaBlock:
		return fc.analyzeBlock(st, s.Body)

	case *ir.Switch:
		fc.checkExprObligations(st, s.Pos, s.Scrutinee)
		var joined *abstractState
		for _, c := range s.Cases {
			arm := fc.analyzeBlock(st.clone(), c.Body)
			if joined == nil {
				joined = arm
			} else {
				joined = joined.join(arm)
			}
		}
		defArm := fc.analyzeBlock(st.clone(), s.Default)
		if joined == nil {
			return defArm
		}
		return joined.join(defArm)
	}
	return st
}

func collectMutatedLocals(stmts []ir.Stmt) map[int]bool {
	out := make(map[int]bool)
	var walk func([]ir.Stmt)
	walk = func(list []ir.Stmt) {
		for _, st := range list {
			switch s := st.(type) {
			case *ir.LocalSet:
				out[s.LocalID] = true
			case *ir.FieldSet:
				if base, ok := s.Base.(*ir.LocalGet); ok {
					out[base.LocalID] = true
				}
			case *ir.RforkBlock:
				walk(s.Body)
			case *ir.Defer:
				walk(s.Body)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					walk(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					walk(arm.Body)
				}
			case *ir.If:
				walk(s.Then)
				walk(s.Else)
			case *ir.While:
				walk(s.Body)
			case *ir.ForRange:
				out[s.ItemID] = true
				walk(s.Body)
			case *ir.Switch:
				for _, c := range s.Cases {
					walk(c.Body)
				}
				walk(s.Default)
			case *ir.ArenaBlock:
				walk(s.Body)
			}
		}
	}
	walk(stmts)
	return out
}

func findDecreasesExpr(stmts []ir.Stmt, fallback ir.Expr) ir.Expr {
	for _, st := range stmts {
		ev, ok := st.(*ir.Eval)
		if !ok {
			continue
		}
		call, ok := ev.Expr.(*ir.Call)
		if !ok || len(call.Args) == 0 {
			continue
		}
		norm := normalizeContractName(call.FuncName)
		if norm == "decreases" || norm == "verify::decreases" {
			return call.Args[0]
		}
	}
	return fallback
}

func inferMeasureFromCond(cond ir.Expr) ir.Expr {
	bin, ok := cond.(*ir.Binary)
	if !ok {
		return nil
	}
	switch bin.Op {
	case ">", ">=", "!=":
		// `n > 0`, `n >= 1`, `n != 0`, or `hi > lo` (`hi - lo`)
		if ci, okR := bin.Right.(*ir.ConstInt); okR && ci.Val == 0 {
			return bin.Left
		}
		return &ir.Binary{Op: "-", Left: bin.Left, Right: bin.Right, Ty: ir.TyI64}
	case "<":
		// `i < n` -> ranking measure `n - i`
		return &ir.Binary{Op: "-", Left: bin.Right, Right: bin.Left, Ty: ir.TyI64}
	}
	return nil
}

func (fc *funcDischarger) analyzeWhile(st *abstractState, s *ir.While) *abstractState {
	mutated := collectMutatedLocals(s.Body)
	loopEntry := st.clone()
	for lid := range mutated {
		loopEntry.havocVar(lid)
		loc := fc.fn.LocalByID(lid)
		if tiv := typeInterval(loc.Type); tiv.Known {
			loopEntry.setInterval(lid, tiv)
		}
		loopEntry.affines[lid] = affineVar(lid)
	}

	fc.checkExprObligations(loopEntry, s.Pos, s.Cond)
	guardSt := loopEntry.clone()
	fc.refineCond(guardSt, s.Cond, true)

	// Extract or infer ranking function (`decreases(...)`) for While termination proof.
	measure := findDecreasesExpr(s.Body, fc.contract.Decreases)
	if measure == nil {
		measure = inferMeasureFromCond(s.Cond)
	}

	provenTerm := false
	reason := "could not infer non-negative strictly decreasing ranking measure"
	measureStr := "<unknown>"
	leanBinders := []LeanBinder{{Name: "m", Type: "Int"}, {Name: "h_pos", Type: "0 < m"}}
	leanProp := "0 <= m - 1 /\\ m - 1 < m"

	if measure != nil && !guardSt.unreachable {
		measureStr = fc.formatExpr(measure)
		// Snapshot initial measure m0 as a fresh synthetic slot `preMeasureID`!
		preMeasureID := fc.numLocals()*2 + 1
		m0Iv, m0Af, _ := fc.evalAbstract(guardSt, measure)
		nonNeg := false
		if m0Iv.Known && m0Iv.Lo >= 0 {
			nonNeg = true
		} else if m0Af.valid && m0Af.varA >= 0 && m0Af.varB >= 0 && m0Af.coeffA == 1 && m0Af.coeffB == -1 {
			// Measure `a - b + c >= 0` iff `b - a <= c`
			if ub, ok := guardSt.upperBoundDiff(m0Af.varB, m0Af.varA); ok && ub <= m0Af.c {
				nonNeg = true
			}
		}

		// Symbolically introduce ghost bindings for mutated variables at start of iteration
		// so post-body state can relate `v_post` to `v_pre`!
		stepSt := guardSt.clone()
		ghostBase := fc.numLocals()*2 + 4
		gIdx := 0
		ghostOf := make(map[int]int, len(mutated))
		for lid := range mutated {
			gid := ghostBase + gIdx
			gIdx++
			ghostOf[lid] = gid
			if iv := stepSt.getInterval(lid); iv.Known {
				stepSt.setInterval(gid, iv)
			}
			stepSt.affines[gid] = affineVar(gid)
			// Copy existing diff bounds involving lid onto gid, and tie lid == gid at iteration start.
			for k, c := range guardSt.diffs {
				if k.x == lid {
					stepSt.diffs[diffEdgeKey{x: gid, y: k.y}] = c
				}
				if k.y == lid {
					stepSt.diffs[diffEdgeKey{x: k.x, y: gid}] = c
				}
			}
			stepSt.affines[lid] = affineVar(gid)
			stepSt.addDiff(lid, gid, 0)
			stepSt.addDiff(gid, lid, 0)
		}
		_ = preMeasureID

		// Re-evaluate initial measure in terms of ghost pre-state variables.
		preAf := substAffineWithGhosts(m0Af, ghostOf)
		postSt := fc.analyzeBlock(stepSt, s.Body)
		if postSt.unreachable {
			provenTerm = true
		} else if nonNeg && preAf.valid {
			_, postAf, _ := fc.evalAbstract(postSt, measure)
			// `postAf - preAf <= -1`?
			diffAf := addAffine(postAf, preAf, true)
			if diffAf.valid {
				if diffAf.varA == -1 && diffAf.varB == -1 && diffAf.c <= -1 {
					provenTerm = true
				} else if diffAf.varA >= 0 && diffAf.varB == -1 {
					iv := postSt.getInterval(diffAf.varA)
					if iv.Known {
						var maxVal int64
						var ok bool
						if diffAf.coeffA == 1 {
							maxVal, ok = checkedAddI64(iv.Hi, diffAf.c)
						} else {
							maxVal, ok = checkedSubI64(diffAf.c, iv.Lo)
						}
						if ok && maxVal <= -1 {
							provenTerm = true
						}
					}
				} else if diffAf.varA >= 0 && diffAf.varB >= 0 && diffAf.coeffA != diffAf.coeffB {
					posV, negV := diffAf.varA, diffAf.varB
					if diffAf.coeffA == -1 {
						posV, negV = diffAf.varB, diffAf.varA
					}
					if ub, ok := postSt.upperBoundDiff(posV, negV); ok {
						if tot, ok2 := checkedAddI64(ub, diffAf.c); ok2 && tot <= -1 {
							provenTerm = true
						}
					}
				}
			}
			if !provenTerm {
				reason = fmt.Sprintf("measure %s non-negative, but strict decrease (m' < m) not proven across loop body", measureStr)
			}
		} else if !nonNeg {
			reason = fmt.Sprintf("measure %s could not be proven >= 0 under loop guard", measureStr)
		}
	} else {
		_ = fc.analyzeBlock(guardSt, s.Body)
	}

	fc.parent.record(Obligation{
		ID:          fc.parent.nextID("dec"),
		Kind:        ObligationDecreases,
		Subject:     fc.fn.Name,
		Pos:         s.Pos,
		Formula:     fmt.Sprintf("while (%s) decreases (%s)", fc.formatExpr(s.Cond), measureStr),
		Proven:      provenTerm,
		Method:      "ranking_decrease",
		Reason:      condReason(provenTerm, reason),
		LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("while_term"),
		LeanBinders: leanBinders,
		LeanProp:    leanProp,
		LeanTactic:  "omega",
	})

	exitSt := loopEntry.clone()
	fc.refineCond(exitSt, s.Cond, false)
	return exitSt
}

func condReason(proven bool, reason string) string {
	if proven {
		return ""
	}
	return reason
}

func substAffineWithGhosts(af affineExpr, ghostOf map[int]int) affineExpr {
	if !af.valid {
		return af
	}
	out := af
	if g, ok := ghostOf[out.varA]; ok {
		out.varA = g
	}
	if g, ok := ghostOf[out.varB]; ok {
		out.varB = g
	}
	return out
}

func normalizeContractName(name string) string {
	norm := strings.TrimPrefix(name, "std::")
	norm = strings.TrimPrefix(norm, "testing::")
	norm = strings.TrimPrefix(norm, "sys::")
	return norm
}

func (fc *funcDischarger) handleContractCall(st *abstractState, pos ir.Pos, call *ir.Call) bool {
	norm := normalizeContractName(call.FuncName)
	switch norm {
	case "requires", "verify::requires", "verify::assume":
		if len(call.Args) >= 1 {
			fc.checkExprObligations(st, pos, call.Args[0])
			fc.refineCond(st, call.Args[0], true)
			fc.precondExpr = append(fc.precondExpr, call.Args[0])
			fc.parent.record(Obligation{
				ID:          fc.parent.nextID("req"),
				Kind:        ObligationRequires,
				Subject:     fc.fn.Name,
				Pos:         pos,
				Formula:     fc.formatExpr(call.Args[0]),
				Proven:      true,
				Method:      "precondition_assumed",
				LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("req_thm"),
				LeanBinders: fc.leanBinders(st, false),
				LeanProp:    "True",
				LeanTactic:  "decide",
			})
		}
		return true

	case "ensures", "verify::ensures":
		if len(call.Args) >= 1 {
			fc.checkExprObligations(st, pos, call.Args[0])
			fc.checkPredicateObligation(st, ObligationEnsures, pos, call.Args[0], "ensures contract")
		}
		return true

	case "assert", "verify::invariant":
		if len(call.Args) >= 1 {
			fc.checkExprObligations(st, pos, call.Args[0])
			label := "invariant"
			if len(call.Args) >= 2 {
				if cs, ok := call.Args[1].(*ir.ConstStr); ok && cs.Val != "" {
					label = cs.Val
				}
			}
			fc.checkPredicateObligation(st, ObligationEnsures, pos, call.Args[0], label)
		}
		return true

	case "assert_eq":
		if len(call.Args) >= 2 {
			fc.checkExprObligations(st, pos, call.Args[0])
			fc.checkExprObligations(st, pos, call.Args[1])
			eqExpr := &ir.Binary{Op: "==", Left: call.Args[0], Right: call.Args[1], Ty: ir.TyBool}
			fc.checkPredicateObligation(st, ObligationEnsures, pos, eqExpr, "assert_eq")
		}
		return true

	case "decreases", "verify::decreases":
		// Handled by enclosing `While` loop analyzer.
		if len(call.Args) >= 1 {
			fc.checkExprObligations(st, pos, call.Args[0])
		}
		return true
	}
	return false
}

func (fc *funcDischarger) checkExprObligations(st *abstractState, pos ir.Pos, e ir.Expr) {
	if e == nil || st.unreachable {
		return
	}
	switch ex := e.(type) {
	case *ir.Unary:
		fc.checkExprObligations(st, pos, ex.Operand)
	case *ir.Binary:
		fc.checkExprObligations(st, pos, ex.Left)
		fc.checkExprObligations(st, pos, ex.Right)
		if ex.Op == "/" || ex.Op == "%" {
			fc.checkDivNonZero(st, pos, ex.Right)
		}
		if fc.isDec128OrMoneyOp(ex) {
			fc.checkDec128Binary(st, pos, ex.Op, ex.Left, ex.Right)
		}
	case *ir.Cast:
		fc.checkExprObligations(st, pos, ex.Src)
	case *ir.FieldGet:
		fc.checkExprObligations(st, pos, ex.Base)
	case *ir.IndexGet:
		fc.checkExprObligations(st, pos, ex.Base)
		fc.checkExprObligations(st, pos, ex.Index)
		fc.checkIndexBounds(st, pos, ex.Base, ex.Index)
	case *ir.SliceSub:
		fc.checkExprObligations(st, pos, ex.Slice)
		fc.checkExprObligations(st, pos, ex.Start)
		fc.checkExprObligations(st, pos, ex.End)
		fc.checkSubsliceBounds(st, pos, ex.Slice, ex.Start, ex.End)
	case *ir.Call:
		for _, a := range ex.Args {
			fc.checkExprObligations(st, pos, a)
		}
		norm := normalizeContractName(ex.FuncName)
		switch norm {
		case "dec128::add", "dec128::checked_add":
			if len(ex.Args) >= 2 {
				fc.checkDec128Binary(st, pos, "+", ex.Args[0], ex.Args[1])
			}
		case "dec128::sub", "dec128::checked_sub":
			if len(ex.Args) >= 2 {
				fc.checkDec128Binary(st, pos, "-", ex.Args[0], ex.Args[1])
			}
		case "dec128::mul", "dec128::checked_mul":
			if len(ex.Args) >= 2 {
				fc.checkDec128Binary(st, pos, "*", ex.Args[0], ex.Args[1])
			}
		}
	case *ir.HostGetIndex:
		fc.checkExprObligations(st, pos, ex.Obj)
		fc.checkExprObligations(st, pos, ex.Index)
		fc.checkIndexBounds(st, pos, ex.Obj, ex.Index)
	}
}

func (fc *funcDischarger) isDec128OrMoneyOp(ex *ir.Binary) bool {
	switch ex.Op {
	case "+", "-", "*":
		if ex.Ty.Kind == ir.TypeMoney || ex.Left.Type().Kind == ir.TypeMoney || ex.Right.Type().Kind == ir.TypeMoney {
			return true
		}
		return fc.contract.Dec128Digits > 0
	}
	return false
}

func (fc *funcDischarger) checkDec128Binary(st *abstractState, pos ir.Pos, op string, left, right ir.Expr) {
	lIv, _, _ := fc.evalAbstract(st, left)
	rIv, _, _ := fc.evalAbstract(st, right)

	bound := int64(math.MaxInt64)
	boundDesc := "i64::MAX"
	if fc.contract.Dec128Digits > 0 {
		if b, ok := picBoundForDigits(fc.contract.Dec128Digits); ok {
			bound = b
			boundDesc = fmt.Sprintf("10^%d - 1 (%d)", fc.contract.Dec128Digits, b)
		}
	}

	var resIv Interval
	var noOverflow bool
	switch op {
	case "+":
		resIv, noOverflow = addIntervals(lIv, rIv)
	case "-":
		resIv, noOverflow = subIntervals(lIv, rIv)
	case "*":
		resIv, noOverflow = mulIntervals(lIv, rIv)
	}

	proven := noOverflow && resIv.Known && resIv.Lo >= -bound && resIv.Hi <= bound
	reason := ""
	if !proven {
		reason = fmt.Sprintf("operand intervals %s %s %s may exceed Dec128/PIC bound ±%s", lIv, op, rIv, boundDesc)
	}

	lLean, okL := fc.exprToLean(left)
	rLean, okR := fc.exprToLean(right)
	leanProp := "True"
	if okL && okR && bound < math.MaxInt64 {
		leanProp = fmt.Sprintf("%d <= (%s %s %s) /\\ (%s %s %s) <= %d", -bound, lLean, op, rLean, lLean, op, rLean, bound)
	} else if okL && okR && resIv.Known {
		leanProp = fmt.Sprintf("%d <= (%s %s %s) /\\ (%s %s %s) <= %d", resIv.Lo, lLean, op, rLean, lLean, op, rLean, resIv.Hi)
	}

	fc.parent.record(Obligation{
		ID:          fc.parent.nextID("dec128"),
		Kind:        ObligationDec128Overflow,
		Subject:     fc.fn.Name,
		Pos:         pos,
		Formula:     fmt.Sprintf("-(%s) <= (%s %s %s) <= %s", boundDesc, fc.formatExpr(left), op, fc.formatExpr(right), boundDesc),
		Proven:      proven,
		Method:      "interval",
		Reason:      reason,
		LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("dec128_safe"),
		LeanBinders: fc.leanBinders(st, false),
		LeanProp:    leanProp,
		LeanTactic:  "omega",
	})
}

func (fc *funcDischarger) checkDivNonZero(st *abstractState, pos ir.Pos, divisor ir.Expr) {
	iv, _, _ := fc.evalAbstract(st, divisor)
	proven := iv.Known && (iv.Lo > 0 || iv.Hi < 0)
	reason := ""
	if !proven {
		reason = fmt.Sprintf("divisor interval %s may contain 0", iv)
	}
	dLean, okL := fc.exprToLean(divisor)
	leanProp := "True"
	if okL {
		leanProp = fmt.Sprintf("%s != 0", dLean)
	}
	fc.parent.record(Obligation{
		ID:          fc.parent.nextID("div"),
		Kind:        ObligationDivNonZero,
		Subject:     fc.fn.Name,
		Pos:         pos,
		Formula:     fmt.Sprintf("%s != 0", fc.formatExpr(divisor)),
		Proven:      proven,
		Method:      "interval",
		Reason:      reason,
		LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("div_nz"),
		LeanBinders: fc.leanBinders(st, false),
		LeanProp:    leanProp,
		LeanTactic:  "omega",
	})
}

func (fc *funcDischarger) checkIndexBounds(st *abstractState, pos ir.Pos, base, idx ir.Expr) {
	idxIv, idxAf, _ := fc.evalAbstract(st, idx)
	lenExpr := fc.sliceOrArrayLenExpr(base)
	lenIv, lenAf, _ := fc.evalAbstract(st, lenExpr)

	nonNeg := idxIv.Known && idxIv.Lo >= 0
	if !nonNeg && idxAf.valid && idxAf.varA >= 0 && idxAf.varB == -1 && idxAf.coeffA == 1 {
		if vIv := st.getInterval(idxAf.varA); vIv.Known {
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
		// Query difference logic for `idx < len` (`idx - len <= -1`).
		ltExpr := &ir.Binary{Op: "<", Left: idx, Right: lenExpr, Ty: ir.TyBool}
		if fc.proveCond(st, ltExpr) {
			upperOK = true
			method = "diff_logic"
		} else if idxAf.valid && lenAf.valid {
			diff := addAffine(idxAf, lenAf, true)
			if fc.affineAtMost(st, diff, -1) {
				upperOK = true
				method = "diff_logic"
			}
		}
	}

	proven := nonNeg && upperOK
	reason := ""
	if !proven {
		switch {
		case !nonNeg && !upperOK:
			reason = fmt.Sprintf("index %s (%s) not proven >= 0 or < len (%s)", fc.formatExpr(idx), idxIv, lenIv)
		case !nonNeg:
			reason = fmt.Sprintf("index %s (%s) may be negative", fc.formatExpr(idx), idxIv)
		default:
			reason = fmt.Sprintf("index %s (%s) may be >= len %s (%s)", fc.formatExpr(idx), idxIv, fc.formatExpr(lenExpr), lenIv)
		}
	}

	iLean, okI := fc.exprToLean(idx)
	nLean, okN := fc.exprToLean(lenExpr)
	leanProp := "True"
	if okI && okN {
		leanProp = fmt.Sprintf("0 <= %s /\\ %s < %s", iLean, iLean, nLean)
	}

	fc.parent.record(Obligation{
		ID:          fc.parent.nextID("bounds"),
		Kind:        ObligationSliceBounds,
		Subject:     fc.fn.Name,
		Pos:         pos,
		Formula:     fmt.Sprintf("0 <= %s < %s", fc.formatExpr(idx), fc.formatExpr(lenExpr)),
		Proven:      proven,
		Method:      method,
		Reason:      reason,
		LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("bounds_ok"),
		LeanBinders: fc.leanBinders(st, false),
		LeanProp:    leanProp,
		LeanTactic:  "omega",
	})
}

func (fc *funcDischarger) checkSubsliceBounds(st *abstractState, pos ir.Pos, base, loExpr, hiExpr ir.Expr) {
	lenExpr := fc.sliceOrArrayLenExpr(base)
	c1 := fc.proveCond(st, &ir.Binary{Op: ">=", Left: loExpr, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool})
	c2 := fc.proveCond(st, &ir.Binary{Op: "<=", Left: loExpr, Right: hiExpr, Ty: ir.TyBool})
	c3 := fc.proveCond(st, &ir.Binary{Op: "<=", Left: hiExpr, Right: lenExpr, Ty: ir.TyBool})
	proven := c1 && c2 && c3
	reason := ""
	if !proven {
		reason = fmt.Sprintf("subslice [%s..%s] not proven within [0..%s]", fc.formatExpr(loExpr), fc.formatExpr(hiExpr), fc.formatExpr(lenExpr))
	}
	loL, ok1 := fc.exprToLean(loExpr)
	hiL, ok2 := fc.exprToLean(hiExpr)
	lnL, ok3 := fc.exprToLean(lenExpr)
	leanProp := "True"
	if ok1 && ok2 && ok3 {
		leanProp = fmt.Sprintf("0 <= %s /\\ %s <= %s /\\ %s <= %s", loL, loL, hiL, hiL, lnL)
	}
	fc.parent.record(Obligation{
		ID:          fc.parent.nextID("subslice"),
		Kind:        ObligationSliceBounds,
		Subject:     fc.fn.Name,
		Pos:         pos,
		Formula:     fmt.Sprintf("0 <= %s <= %s <= %s", fc.formatExpr(loExpr), fc.formatExpr(hiExpr), fc.formatExpr(lenExpr)),
		Proven:      proven,
		Method:      "diff_logic",
		Reason:      reason,
		LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("subslice_ok"),
		LeanBinders: fc.leanBinders(st, false),
		LeanProp:    leanProp,
		LeanTactic:  "omega",
	})
}

func (fc *funcDischarger) sliceOrArrayLenExpr(base ir.Expr) ir.Expr {
	if base != nil && base.Type().Kind == ir.TypeArray {
		return &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(base.Type().ArrayLen)}
	}
	if cb, ok := base.(*ir.ConstBytes); ok {
		return &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(len(cb.Val))}
	}
	if cs, ok := base.(*ir.ConstStr); ok {
		return &ir.ConstInt{Ty: ir.TyUsize, Val: uint64(len(cs.Val))}
	}
	return &ir.SliceLen{Slice: base}
}

func (fc *funcDischarger) checkPredicateObligation(st *abstractState, kind ObligationKind, pos ir.Pos, pred ir.Expr, label string) {
	proven := st.unreachable || fc.proveCond(st, pred)
	reason := ""
	if !proven {
		reason = fmt.Sprintf("%s could not be proven statically by interval + difference logic", label)
	}
	leanProp, ok := fc.propToLean(pred)
	if !ok {
		leanProp = "True"
	}
	tactic := "omega"
	if leanProp == "True" {
		tactic = "decide"
	}
	includeResult := exprMentionsResult(pred)
	fc.parent.record(Obligation{
		ID:          fc.parent.nextID(string(kind)),
		Kind:        kind,
		Subject:     fc.fn.Name,
		Pos:         pos,
		Formula:     fc.formatExpr(pred),
		Proven:      proven,
		Method:      "diff_logic",
		Reason:      reason,
		LeanTheorem: sanitizeIdent(fc.fn.Name) + "_" + fc.parent.nextID("contract"),
		LeanBinders: fc.leanBinders(st, includeResult),
		LeanProp:    leanProp,
		LeanTactic:  tactic,
	})
}

func exprMentionsResult(e ir.Expr) bool {
	if e == nil {
		return false
	}
	switch ex := e.(type) {
	case *ir.Call:
		norm := normalizeContractName(ex.FuncName)
		if norm == "result" || norm == "verify::result" {
			return true
		}
		for _, a := range ex.Args {
			if exprMentionsResult(a) {
				return true
			}
		}
	case *ir.Binary:
		return exprMentionsResult(ex.Left) || exprMentionsResult(ex.Right)
	case *ir.Unary:
		return exprMentionsResult(ex.Operand)
	case *ir.Cast:
		return exprMentionsResult(ex.Src)
	}
	return false
}

// proveCond returns true if boolean expression `cond` holds on all concrete states in `st`.
func (fc *funcDischarger) proveCond(st *abstractState, cond ir.Expr) bool {
	if st.unreachable {
		return true
	}
	// Dual proof by refutation: `cond` is valid in `st` iff `st /\ !cond` is unreachable!
	neg := st.clone()
	fc.refineCond(neg, cond, false)
	if neg.unreachable {
		return true
	}

	switch ex := cond.(type) {
	case *ir.ConstBool:
		return ex.Val
	case *ir.Unary:
		if ex.Op == "!" {
			pos := st.clone()
			fc.refineCond(pos, ex.Operand, true)
			return pos.unreachable
		}
	case *ir.Binary:
		switch ex.Op {
		case "&&":
			return fc.proveCond(st, ex.Left) && fc.proveCond(st, ex.Right)
		case "||":
			return fc.proveCond(st, ex.Left) || fc.proveCond(st, ex.Right)
		case "<", "<=", ">", ">=", "==", "!=":
			return fc.proveComparison(st, ex.Op, ex.Left, ex.Right)
		}
	}
	return false
}

func (fc *funcDischarger) proveComparison(st *abstractState, op string, left, right ir.Expr) bool {
	lIv, lAf, _ := fc.evalAbstract(st, left)
	rIv, rAf, _ := fc.evalAbstract(st, right)

	switch op {
	case "<":
		if lIv.Known && rIv.Known && lIv.Hi < rIv.Lo {
			return true
		}
		return fc.affineAtMost(st, addAffine(lAf, rAf, true), -1)
	case "<=":
		if lIv.Known && rIv.Known && lIv.Hi <= rIv.Lo {
			return true
		}
		return fc.affineAtMost(st, addAffine(lAf, rAf, true), 0)
	case ">":
		return fc.proveComparison(st, "<", right, left)
	case ">=":
		return fc.proveComparison(st, "<=", right, left)
	case "==":
		if lIv.Known && rIv.Known && lIv.Lo == lIv.Hi && rIv.Lo == rIv.Hi && lIv.Lo == rIv.Lo {
			return true
		}
		diff := addAffine(lAf, rAf, true)
		negDiff := addAffine(rAf, lAf, true)
		return fc.affineAtMost(st, diff, 0) && fc.affineAtMost(st, negDiff, 0)
	case "!=":
		if lIv.Known && rIv.Known && (lIv.Hi < rIv.Lo || lIv.Lo > rIv.Hi) {
			return true
		}
		return fc.proveComparison(st, "<", left, right) || fc.proveComparison(st, ">", left, right)
	}
	return false
}

// affineAtMost checks whether `af <= limit` holds in `st`.
func (fc *funcDischarger) affineAtMost(st *abstractState, af affineExpr, limit int64) bool {
	if !af.valid {
		return false
	}
	if af.varA == -1 && af.varB == -1 {
		return af.c <= limit
	}
	if af.varA >= 0 && af.varB == -1 {
		iv := st.getInterval(af.varA)
		if !iv.Known {
			return false
		}
		var maxV int64
		var ok bool
		if af.coeffA == 1 {
			maxV, ok = checkedAddI64(iv.Hi, af.c)
		} else {
			maxV, ok = checkedSubI64(af.c, iv.Lo)
		}
		return ok && maxV <= limit
	}
	if af.varA >= 0 && af.varB >= 0 && af.coeffA != af.coeffB {
		posV, negV := af.varA, af.varB
		if af.coeffA == -1 {
			posV, negV = af.varB, af.varA
		}
		if ub, ok := st.upperBoundDiff(posV, negV); ok {
			if tot, ok2 := checkedAddI64(ub, af.c); ok2 && tot <= limit {
				return true
			}
		}
	}
	return false
}

func (fc *funcDischarger) recordAffineDiffs(st *abstractState, targetVar int, af affineExpr) {
	if !af.valid {
		return
	}
	if af.varA >= 0 && af.varB == -1 && af.coeffA == 1 {
		// target = varA + c  ==>  target - varA <= c  &&  varA - target <= -c
		st.addDiff(targetVar, af.varA, af.c)
		if af.c > math.MinInt64 {
			st.addDiff(af.varA, targetVar, -af.c)
		}
	} else if af.varA >= 0 && af.varB >= 0 {
		// target = coeffA*varA + coeffB*varB + c: project out varB using varB's interval!
		if af.coeffA == 1 {
			bIv := st.getInterval(af.varB)
			if bIv.Known {
				if af.coeffB == 1 {
					if hi, ok := checkedAddI64(bIv.Hi, af.c); ok {
						st.addDiff(targetVar, af.varA, hi)
					}
					if lo, ok := checkedAddI64(bIv.Lo, af.c); ok && lo > math.MinInt64 {
						st.addDiff(af.varA, targetVar, -lo)
					}
				} else if af.coeffB == -1 {
					if hi, ok := checkedSubI64(af.c, bIv.Lo); ok {
						st.addDiff(targetVar, af.varA, hi)
					}
					if lo, ok := checkedSubI64(af.c, bIv.Hi); ok && lo > math.MinInt64 {
						st.addDiff(af.varA, targetVar, -lo)
					}
				}
			}
		}
		if af.coeffB == 1 {
			aIv := st.getInterval(af.varA)
			if aIv.Known {
				if af.coeffA == 1 {
					if hi, ok := checkedAddI64(aIv.Hi, af.c); ok {
						st.addDiff(targetVar, af.varB, hi)
					}
					if lo, ok := checkedAddI64(aIv.Lo, af.c); ok && lo > math.MinInt64 {
						st.addDiff(af.varB, targetVar, -lo)
					}
				} else if af.coeffA == -1 {
					if hi, ok := checkedSubI64(af.c, aIv.Lo); ok {
						st.addDiff(targetVar, af.varB, hi)
					}
					if lo, ok := checkedSubI64(af.c, aIv.Hi); ok && lo > math.MinInt64 {
						st.addDiff(af.varB, targetVar, -lo)
					}
				}
			}
		}
	}
}

// refineCond narrows `st` under the assumption that `cond` evaluates to `wantTrue`.
func (fc *funcDischarger) refineCond(st *abstractState, cond ir.Expr, wantTrue bool) {
	if cond == nil || st.unreachable {
		return
	}
	switch ex := cond.(type) {
	case *ir.ConstBool:
		if ex.Val != wantTrue {
			st.unreachable = true
		}
	case *ir.Unary:
		if ex.Op == "!" {
			fc.refineCond(st, ex.Operand, !wantTrue)
		}
	case *ir.Binary:
		switch ex.Op {
		case "&&":
			if wantTrue {
				fc.refineCond(st, ex.Left, true)
				fc.refineCond(st, ex.Right, true)
			} else {
				leftFalse := st.clone()
				fc.refineCond(leftFalse, ex.Left, false)
				rightFalse := st.clone()
				fc.refineCond(rightFalse, ex.Right, false)
				joined := leftFalse.join(rightFalse)
				*st = *joined
			}
		case "||":
			if !wantTrue {
				fc.refineCond(st, ex.Left, false)
				fc.refineCond(st, ex.Right, false)
			} else {
				leftTrue := st.clone()
				fc.refineCond(leftTrue, ex.Left, true)
				rightTrue := st.clone()
				fc.refineCond(rightTrue, ex.Right, true)
				joined := leftTrue.join(rightTrue)
				*st = *joined
			}
		case "<", "<=", ">", ">=", "==", "!=":
			op := ex.Op
			if !wantTrue {
				op = negateCmpOp(op)
			}
			fc.refineComparison(st, op, ex.Left, ex.Right)
		}
	}
}

func negateCmpOp(op string) string {
	switch op {
	case "<":
		return ">="
	case "<=":
		return ">"
	case ">":
		return "<="
	case ">=":
		return "<"
	case "==":
		return "!="
	case "!=":
		return "=="
	default:
		return op
	}
}

func (fc *funcDischarger) refineComparison(st *abstractState, op string, left, right ir.Expr) {
	lIv, lAf, _ := fc.evalAbstract(st, left)
	rIv, rAf, _ := fc.evalAbstract(st, right)

	// Normalize `>` and `>=` into `<` and `<=`.
	switch op {
	case ">":
		fc.refineComparison(st, "<", right, left)
		return
	case ">=":
		fc.refineComparison(st, "<=", right, left)
		return
	case "==":
		fc.refineComparison(st, "<=", left, right)
		fc.refineComparison(st, "<=", right, left)
		return
	case "!=":
		if lIv.Known && rIv.Known && lIv.Lo == lIv.Hi && rIv.Lo == rIv.Hi && lIv.Lo == rIv.Lo {
			st.unreachable = true
			return
		}
		// Tighten boundary endpoints (`x != lo` => `x >= lo + 1`, `x != hi` => `x <= hi - 1`).
		if rIv.Known && rIv.Lo == rIv.Hi && lAf.valid && lAf.varA >= 0 && lAf.varB == -1 && lAf.coeffA == 1 && lAf.c == 0 {
			v := lAf.varA
			cur := st.getInterval(v)
			c := rIv.Lo
			if cur.Known {
				if cur.Lo == c && c < math.MaxInt64 {
					st.tightenInterval(v, rangeInterval(c+1, cur.Hi))
				} else if cur.Hi == c && c > math.MinInt64 {
					st.tightenInterval(v, rangeInterval(cur.Lo, c-1))
				}
			}
		}
		return
	}

	// Now `op` is either `<` (`left - right <= -1`) or `<=` (`left - right <= 0`).
	limit := int64(0)
	if op == "<" {
		limit = -1
	}

	diff := addAffine(lAf, rAf, true)
	if diff.valid {
		if diff.varA == -1 && diff.varB == -1 {
			if diff.c > limit {
				st.unreachable = true
			}
			return
		}
		if diff.varA >= 0 && diff.varB == -1 {
			// coeffA * varA + c <= limit
			if diff.coeffA == 1 {
				if hi, ok := checkedSubI64(limit, diff.c); ok {
					st.tightenInterval(diff.varA, rangeInterval(math.MinInt64, hi))
				}
			} else if diff.coeffA == -1 {
				// -varA + c <= limit  ==>  varA >= c - limit
				if lo, ok := checkedSubI64(diff.c, limit); ok {
					st.tightenInterval(diff.varA, rangeInterval(lo, math.MaxInt64))
				}
			}
			return
		}
		if diff.varA >= 0 && diff.varB >= 0 && diff.coeffA != diff.coeffB {
			// posV - negV + c <= limit  ==>  posV - negV <= limit - c
			posV, negV := diff.varA, diff.varB
			if diff.coeffA == -1 {
				posV, negV = diff.varB, diff.varA
			}
			if bound, ok := checkedSubI64(limit, diff.c); ok {
				st.addDiff(posV, negV, bound)
			}
			return
		}
	}

	// Fallback pure interval tightening when expressions are non-affine (e.g. multiplication).
	if rIv.Known && lAf.valid && lAf.varA >= 0 && lAf.varB == -1 && lAf.coeffA == 1 && lAf.c == 0 {
		if hi, ok := checkedAddI64(rIv.Hi, limit); ok {
			st.tightenInterval(lAf.varA, rangeInterval(math.MinInt64, hi))
		}
	}
	if lIv.Known && rAf.valid && rAf.varA >= 0 && rAf.varB == -1 && rAf.coeffA == 1 && rAf.c == 0 {
		if lo, ok := checkedSubI64(lIv.Lo, limit); ok {
			st.tightenInterval(rAf.varA, rangeInterval(lo, math.MaxInt64))
		}
	}
}

// evalAbstract evaluates `e` into `(scalarInterval, affineForm, sliceLenInterval)`.
func (fc *funcDischarger) evalAbstract(st *abstractState, e ir.Expr) (Interval, affineExpr, Interval) {
	if e == nil {
		return unknownInterval(), affineExpr{}, unknownInterval()
	}
	switch ex := e.(type) {
	case *ir.ConstInt:
		var v int64
		if ex.Ty.IsSigned() {
			v = int64(ex.Val)
		} else if ex.Val <= math.MaxInt64 {
			v = int64(ex.Val)
		} else {
			return unknownInterval(), affineExpr{}, unknownInterval()
		}
		return constInterval(v), affineConst(v), unknownInterval()

	case *ir.ConstBool:
		if ex.Val {
			return constInterval(1), affineConst(1), unknownInterval()
		}
		return constInterval(0), affineConst(0), unknownInterval()

	case *ir.ConstBytes:
		return unknownInterval(), affineExpr{}, constInterval(int64(len(ex.Val)))

	case *ir.ConstStr:
		return unknownInterval(), affineExpr{}, constInterval(int64(len(ex.Val)))

	case *ir.LocalGet:
		iv := st.getInterval(ex.LocalID)
		af, ok := st.affines[ex.LocalID]
		if !ok {
			af = affineVar(ex.LocalID)
		}
		lenIv := st.getInterval(st.lenVar(ex.LocalID))
		return iv, af, lenIv

	case *ir.SliceLen:
		if lg, ok := ex.Slice.(*ir.LocalGet); ok {
			lv := st.lenVar(lg.LocalID)
			return st.getInterval(lv), affineVar(lv), unknownInterval()
		}
		_, _, lenIv := fc.evalAbstract(st, ex.Slice)
		if lenIv.Known && lenIv.Lo == lenIv.Hi {
			return lenIv, affineConst(lenIv.Lo), unknownInterval()
		}
		return lenIv, affineExpr{}, unknownInterval()

	case *ir.HostGetProp:
		if ex.Prop == "len" || ex.Prop == "length" {
			return fc.evalAbstract(st, &ir.SliceLen{Slice: ex.Obj})
		}
		return unknownInterval(), affineExpr{}, unknownInterval()

	case *ir.SliceMake:
		lenIv, _, _ := fc.evalAbstract(st, ex.Len)
		return unknownInterval(), affineExpr{}, lenIv

	case *ir.SliceSub:
		loIv, loAf, _ := fc.evalAbstract(st, ex.Start)
		hiIv, hiAf, _ := fc.evalAbstract(st, ex.End)
		if subIv, ok := subIntervals(hiIv, loIv); ok && subIv.Lo >= 0 {
			return unknownInterval(), affineExpr{}, subIv
		}
		diffAf := addAffine(hiAf, loAf, true)
		if diffAf.valid && diffAf.varA == -1 && diffAf.varB == -1 && diffAf.c >= 0 {
			return unknownInterval(), affineExpr{}, constInterval(diffAf.c)
		}
		return unknownInterval(), affineExpr{}, unknownInterval()

	case *ir.ArrayLit:
		return unknownInterval(), affineExpr{}, constInterval(int64(len(ex.Elems)))

	case *ir.Cast:
		srcIv, srcAf, _ := fc.evalAbstract(st, ex.Src)
		dstIv := typeInterval(ex.DstTy)
		if srcIv.Known && dstIv.Known && srcIv.Lo >= dstIv.Lo && srcIv.Hi <= dstIv.Hi {
			// Value-preserving widening or identity cast!
			return srcIv, srcAf, unknownInterval()
		}
		if dstIv.Known {
			return dstIv, affineExpr{}, unknownInterval()
		}
		return srcIv, affineExpr{}, unknownInterval()

	case *ir.Unary:
		opIv, opAf, _ := fc.evalAbstract(st, ex.Operand)
		switch ex.Op {
		case "-":
			if opIv.Known && opIv.Lo > math.MinInt64 && opIv.Hi > math.MinInt64 {
				negIv := rangeInterval(-opIv.Hi, -opIv.Lo)
				negAf := addAffine(affineConst(0), opAf, true)
				return negIv, negAf, unknownInterval()
			}
		case "!":
			if opIv.Known && opIv.Lo == opIv.Hi {
				if opIv.Lo == 0 {
					return constInterval(1), affineConst(1), unknownInterval()
				}
				return constInterval(0), affineConst(0), unknownInterval()
			}
			return rangeInterval(0, 1), affineExpr{}, unknownInterval()
		}
		return unknownInterval(), affineExpr{}, unknownInterval()

	case *ir.Binary:
		lIv, lAf, _ := fc.evalAbstract(st, ex.Left)
		rIv, rAf, _ := fc.evalAbstract(st, ex.Right)
		switch ex.Op {
		case "+":
			iv, _ := addIntervals(lIv, rIv)
			return iv, addAffine(lAf, rAf, false), unknownInterval()
		case "-":
			iv, _ := subIntervals(lIv, rIv)
			return iv, addAffine(lAf, rAf, true), unknownInterval()
		case "*":
			iv, _ := mulIntervals(lIv, rIv)
			if lIv.Known && lIv.Lo == lIv.Hi && lIv.Lo == 1 {
				return iv, rAf, unknownInterval()
			}
			if rIv.Known && rIv.Lo == rIv.Hi && rIv.Lo == 1 {
				return iv, lAf, unknownInterval()
			}
			if (lIv.Known && lIv.Lo == 0 && lIv.Hi == 0) || (rIv.Known && rIv.Lo == 0 && rIv.Hi == 0) {
				return constInterval(0), affineConst(0), unknownInterval()
			}
			return iv, affineExpr{}, unknownInterval()
		case "/":
			if lIv.Known && rIv.Known && (rIv.Lo > 0 || rIv.Hi < 0) {
				if lIv.Lo != math.MinInt64 || rIv.Lo != -1 {
					q1 := lIv.Lo / rIv.Lo
					q2 := lIv.Lo / rIv.Hi
					q3 := lIv.Hi / rIv.Lo
					q4 := lIv.Hi / rIv.Hi
					lo := min(min(q1, q2), min(q3, q4))
					hi := max(max(q1, q2), max(q3, q4))
					return rangeInterval(lo, hi), affineExpr{}, unknownInterval()
				}
			}
		case "%":
			if rIv.Known && rIv.Lo > 0 && lIv.Known && lIv.Lo >= 0 {
				return rangeInterval(0, rIv.Hi-1), affineExpr{}, unknownInterval()
			}
		case "&":
			if rIv.Known && rIv.Lo == rIv.Hi && rIv.Lo >= 0 {
				if lIv.Known && lIv.Lo >= 0 {
					return rangeInterval(0, min(lIv.Hi, rIv.Lo)), affineExpr{}, unknownInterval()
				}
				return rangeInterval(0, rIv.Lo), affineExpr{}, unknownInterval()
			}
		case ">>":
			if lIv.Known && lIv.Lo >= 0 && rIv.Known && rIv.Lo >= 0 && rIv.Hi < 63 {
				return rangeInterval(lIv.Lo>>uint(rIv.Hi), lIv.Hi>>uint(rIv.Lo)), affineExpr{}, unknownInterval()
			}
		case "<<":
			if lIv.Known && lIv.Lo >= 0 && rIv.Known && rIv.Lo == rIv.Hi && rIv.Lo >= 0 && rIv.Lo < 31 {
				mult := int64(1) << uint(rIv.Lo)
				iv, _ := mulIntervals(lIv, constInterval(mult))
				return iv, affineExpr{}, unknownInterval()
			}
		}

	case *ir.Call:
		norm := normalizeContractName(ex.FuncName)
		switch norm {
		case "result", "verify::result":
			rv := st.retVar()
			af, ok := st.affines[rv]
			if !ok {
				af = affineVar(rv)
			}
			return st.getInterval(rv), af, unknownInterval()
		case "sizeof", "@sizeof":
			if len(ex.Args) >= 1 {
				if cs, ok := ex.Args[0].(*ir.ConstStr); ok {
					if sd, okS := fc.parent.structs[cs.Val]; okS {
						return constInterval(int64(sd.Size)), affineConst(int64(sd.Size)), unknownInterval()
					}
				}
			}
		case "dec128::add", "dec128::checked_add":
			if len(ex.Args) >= 2 {
				return fc.evalAbstract(st, &ir.Binary{Op: "+", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney})
			}
		case "dec128::sub", "dec128::checked_sub":
			if len(ex.Args) >= 2 {
				return fc.evalAbstract(st, &ir.Binary{Op: "-", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney})
			}
		case "dec128::mul", "dec128::checked_mul":
			if len(ex.Args) >= 2 {
				return fc.evalAbstract(st, &ir.Binary{Op: "*", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney})
			}
		}
	}
	return unknownInterval(), affineExpr{}, unknownInterval()
}

// ── Human & Lean 4 Expression Printers ────────────────────────────────────────

func (fc *funcDischarger) formatExpr(e ir.Expr) string {
	if e == nil {
		return "void"
	}
	switch ex := e.(type) {
	case *ir.ConstInt:
		if ex.Ty.IsSigned() {
			return strconv.FormatInt(int64(ex.Val), 10)
		}
		return strconv.FormatUint(ex.Val, 10)
	case *ir.ConstBool:
		return strconv.FormatBool(ex.Val)
	case *ir.ConstStr:
		return strconv.Quote(ex.Val)
	case *ir.LocalGet:
		return fc.localName(ex.LocalID)
	case *ir.SliceLen:
		return fmt.Sprintf("len(%s)", fc.formatExpr(ex.Slice))
	case *ir.HostGetProp:
		return fmt.Sprintf("%s.%s", fc.formatExpr(ex.Obj), ex.Prop)
	case *ir.Unary:
		return fmt.Sprintf("(%s%s)", ex.Op, fc.formatExpr(ex.Operand))
	case *ir.Binary:
		return fmt.Sprintf("(%s %s %s)", fc.formatExpr(ex.Left), ex.Op, fc.formatExpr(ex.Right))
	case *ir.Cast:
		return fc.formatExpr(ex.Src)
	case *ir.IndexGet:
		return fmt.Sprintf("%s[%s]", fc.formatExpr(ex.Base), fc.formatExpr(ex.Index))
	case *ir.Call:
		var args []string
		for _, a := range ex.Args {
			args = append(args, fc.formatExpr(a))
		}
		return fmt.Sprintf("%s(%s)", ex.FuncName, strings.Join(args, ", "))
	default:
		return fmt.Sprintf("%T", e)
	}
}

func (fc *funcDischarger) exprToLean(e ir.Expr) (string, bool) {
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
		return fc.localName(ex.LocalID), true
	case *ir.SliceLen:
		if lg, ok := ex.Slice.(*ir.LocalGet); ok {
			return fc.localName(fc.numLocals() + lg.LocalID), true
		}
		if ex.Slice != nil && ex.Slice.Type().Kind == ir.TypeArray {
			return strconv.FormatUint(uint64(ex.Slice.Type().ArrayLen), 10), true
		}
		return "", false
	case *ir.HostGetProp:
		if ex.Prop == "len" || ex.Prop == "length" {
			return fc.exprToLean(&ir.SliceLen{Slice: ex.Obj})
		}
		return "", false
	case *ir.Cast:
		return fc.exprToLean(ex.Src)
	case *ir.Unary:
		if ex.Op == "-" {
			sub, ok := fc.exprToLean(ex.Operand)
			if !ok {
				return "", false
			}
			return fmt.Sprintf("(-%s)", sub), true
		}
	case *ir.Binary:
		switch ex.Op {
		case "+", "-", "*", "/", "%":
			l, okL := fc.exprToLean(ex.Left)
			r, okR := fc.exprToLean(ex.Right)
			if !okL || !okR {
				return "", false
			}
			return fmt.Sprintf("(%s %s %s)", l, ex.Op, r), true
		}
	case *ir.Call:
		norm := normalizeContractName(ex.FuncName)
		switch norm {
		case "result", "verify::result":
			return "result", true
		case "dec128::add", "dec128::checked_add":
			if len(ex.Args) >= 2 {
				return fc.exprToLean(&ir.Binary{Op: "+", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney})
			}
		case "dec128::sub", "dec128::checked_sub":
			if len(ex.Args) >= 2 {
				return fc.exprToLean(&ir.Binary{Op: "-", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney})
			}
		case "dec128::mul", "dec128::checked_mul":
			if len(ex.Args) >= 2 {
				return fc.exprToLean(&ir.Binary{Op: "*", Left: ex.Args[0], Right: ex.Args[1], Ty: ir.TyMoney})
			}
		}
	}
	return "", false
}

func (fc *funcDischarger) propToLean(e ir.Expr) (string, bool) {
	if e == nil {
		return "", false
	}
	switch ex := e.(type) {
	case *ir.ConstBool:
		if ex.Val {
			return "True", true
		}
		return "False", true
	case *ir.Unary:
		if ex.Op == "!" {
			sub, ok := fc.propToLean(ex.Operand)
			if !ok {
				return "", false
			}
			return fmt.Sprintf("(Not (%s))", sub), true
		}
	case *ir.Binary:
		switch ex.Op {
		case "&&":
			l, okL := fc.propToLean(ex.Left)
			r, okR := fc.propToLean(ex.Right)
			if !okL || !okR {
				return "", false
			}
			return fmt.Sprintf("((%s) /\\ (%s))", l, r), true
		case "||":
			l, okL := fc.propToLean(ex.Left)
			r, okR := fc.propToLean(ex.Right)
			if !okL || !okR {
				return "", false
			}
			return fmt.Sprintf("((%s) \\/ (%s))", l, r), true
		case "==", "!=", "<", "<=", ">", ">=":
			l, okL := fc.exprToLean(ex.Left)
			r, okR := fc.exprToLean(ex.Right)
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
