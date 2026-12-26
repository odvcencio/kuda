package arbiter

import (
	"encoding/binary"
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

const (
	fnvOffset64 uint64 = 0xcbf29ce484222325
	fnvPrime64  uint64 = 0x100000001b3

	// MaxExpertRounds caps forward-chaining fixpoint iteration on both lowered MIR
	// and TLA+ bounded model checking.
	MaxExpertRounds = 32
)

// HashString computes the deterministic FNV-1a 32-bit string hash used inside
// lowered `ArbContext` fields (zero runtime string allocation!).
func HashString(s string) int64 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return int64(h)
}

// FieldMeta describes one sorted `i64` field in the lowered `@wire` `ArbContext` struct.
type FieldMeta struct {
	Path       string `json:"path"`        // e.g. "tx.amount"
	StructName string `json:"struct_name"` // e.g. "tx_amount"
	Offset     uint32 `json:"offset"`
	IsMoney    bool   `json:"is_money,omitempty"`
	IsDuration bool   `json:"is_duration,omitempty"`
	IsBool     bool   `json:"is_bool,omitempty"`
	IsString   bool   `json:"is_string,omitempty"`
	IsFloat    bool   `json:"is_float,omitempty"`
}

// LoweredRuleMeta records deterministic rule numbering and metadata used by
// `ArbitraceHash`, `verify.go`, and test/oracle decoders.
type LoweredRuleMeta struct {
	ID       int        `json:"id"`
	Name     string     `json:"name"`
	Priority int        `json:"priority"`
	Action   ActionKind `json:"action"`
	Label    string     `json:"label"`
}

// LoweredSpec accompanies the lowered Kuda `*ir.Module` with field-encoding and
// rule-decoding tables.
type LoweredSpec struct {
	PolicyName      string            `json:"policy_name"`
	Fields          []FieldMeta       `json:"fields"`
	FieldByPath     map[string]int    `json:"-"`
	ContextSize     uint32            `json:"context_size"`
	Rules           []LoweredRuleMeta `json:"rules,omitempty"`
	Strategies      []string          `json:"strategies,omitempty"`
	Flags           []string          `json:"flags,omitempty"`
	Experts         []LoweredRuleMeta `json:"experts,omitempty"`
	FactSchemas     []string          `json:"fact_schemas,omitempty"`
	FactBitByName   map[string]int    `json:"-"`
	HasPolicyFunc   bool              `json:"has_policy_func"`
	HasTraceFunc    bool              `json:"has_trace_func"`
	HasStrategyFunc bool              `json:"has_strategy_func"`
	HasFlagFunc     bool              `json:"has_flag_func"`
	HasExpertFunc   bool              `json:"has_expert_func"`
}

// DecodedDecision unpacks the 64-bit value returned by `arb_eval_policy`.
type DecodedDecision struct {
	Raw          uint64     `json:"raw"`
	Action       ActionKind `json:"action"`
	WinningRule  int        `json:"winning_rule"`
	MatchedCount int        `json:"matched_count"`
	FlagVariant  int        `json:"flag_variant"`
	FoldedTrace  uint32     `json:"folded_trace"`
}

// DecodeDecision unpacks a 64-bit decision word produced by C23, GoPkg, or WASM32.
func DecodeDecision(word uint64) DecodedDecision {
	return DecodedDecision{
		Raw:          word,
		Action:       ActionKind(word & 0xF),
		WinningRule:  int((word >> 4) & 0xFFF),
		MatchedCount: int((word >> 16) & 0xFFF),
		FlagVariant:  int((word >> 28) & 0xF),
		FoldedTrace:  uint32(word >> 32),
	}
}

// DecodedExpert unpacks the 64-bit word returned by `arb_eval_expert`.
type DecodedExpert struct {
	Raw         uint64 `json:"raw"`
	Quiescent   bool   `json:"quiescent"`
	Rounds      int    `json:"rounds"`
	FiredCount  int    `json:"fired_count"`
	FoldedTrace uint32 `json:"folded_trace"`
}

// DecodeExpert unpacks a 64-bit expert-session result word.
func DecodeExpert(word uint64) DecodedExpert {
	return DecodedExpert{
		Raw:         word,
		Quiescent:   (word >> 63) != 0,
		Rounds:      int((word >> 48) & 0x7FFF),
		FiredCount:  int((word >> 32) & 0xFFFF),
		FoldedTrace: uint32(word),
	}
}

// EncodeContext converts a key-value input map into exact little-endian `ArbContext`
// bytes (`spec.ContextSize` bytes, 8-byte aligned `int64` slots).
func (spec *LoweredSpec) EncodeContext(input map[string]any) []byte {
	vals := spec.EncodeContextI64(input)
	buf := make([]byte, len(vals)*8)
	for i, v := range vals {
		binary.LittleEndian.PutUint64(buf[i*8:], uint64(v))
	}
	return buf
}

// EncodeContextI64 encodes input map values into aligned `[]int64` field slots.
func (spec *LoweredSpec) EncodeContextI64(input map[string]any) []int64 {
	vals := make([]int64, len(spec.Fields))
	for i, f := range spec.Fields {
		raw, ok := input[f.Path]
		if !ok {
			continue
		}
		vals[i] = coerceInputValue(raw, f)
	}
	return vals
}

func coerceInputValue(v any, f FieldMeta) int64 {
	switch x := v.(type) {
	case bool:
		if x {
			return 1
		}
		return 0
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case uint32:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		if f.IsMoney || f.IsFloat {
			return int64(x * float64(Dec128MicroScale))
		}
		return int64(x)
	case string:
		if f.IsString {
			return HashString(x)
		}
		if micros, ok := parseMicros(strings.TrimPrefix(x, "$")); ok {
			return micros
		}
		return HashString(x)
	default:
		return 0
	}
}

// LowerPolicy is an alias for Lower.
func LowerPolicy(p *Policy) (*ir.Module, *LoweredSpec, error) {
	return Lower(p)
}

// Lower compiles a parsed Arbiter `*Policy` directly into one pure, zero-alloc
// Kuda `*ir.Module` targeting native C23 (`ftlc -O3`), `CGO_ENABLED=0` `gopkg`
// (Plan 9 `.s` + pure Go), and freestanding `wasm32` (`< 4 KiB` raw).
func Lower(p *Policy) (*ir.Module, *LoweredSpec, error) {
	if p == nil {
		return nil, nil, fmt.Errorf("arbiter: nil policy")
	}

	l := &lowerer{
		pol:       p,
		consts:    make(map[string]Expr, len(p.Consts)),
		segments:  make(map[string]Expr, len(p.Segments)),
		fieldSet:  make(map[string]*FieldMeta),
		factSet:   make(map[string]bool),
		floatUsed: make(map[string]bool),
	}
	for _, c := range p.Consts {
		l.consts[c.Name] = c.Value
	}
	for _, seg := range p.Segments {
		l.segments[seg.Name] = seg.Cond
	}
	for _, f := range p.Features {
		for _, fld := range f.Fields {
			l.registerDeclaredField(f.Name+"."+fld.Name, fld.Type)
		}
	}
	for _, fld := range p.Inputs {
		l.registerDeclaredField(fld.Name, fld.Type)
	}
	for _, fd := range p.Facts {
		l.factSet[fd.Name] = true
	}

	// Scan all policy expressions so every referenced field (and any currency/string/duration
	// typing hints) is registered in `ArbContext`.
	for _, r := range p.Rules {
		if r.Segment != "" {
			if sc, ok := l.segments[r.Segment]; ok {
				l.scanExpr(sc)
			}
		}
		l.scanExpr(r.Cond)
	}
	for _, st := range p.Strategies {
		for _, cand := range st.Candidates {
			if cand.Segment != "" {
				if sc, ok := l.segments[cand.Segment]; ok {
					l.scanExpr(sc)
				}
			}
			l.scanExpr(cand.Cond)
		}
	}
	for _, fl := range p.Flags {
		for _, fr := range fl.Rules {
			if fr.Segment != "" {
				if sc, ok := l.segments[fr.Segment]; ok {
					l.scanExpr(sc)
				}
			}
			l.scanExpr(fr.Cond)
		}
	}
	for _, er := range p.Experts {
		if er.AnyFactSchema != "" {
			l.factSet[er.AnyFactSchema] = true
		}
		if er.Then.Verb == "assert" || er.Then.Verb == "retract" || er.Then.Verb == "modify" {
			l.factSet[er.Then.Name] = true
		}
		if er.Segment != "" {
			if sc, ok := l.segments[er.Segment]; ok {
				l.scanExpr(sc)
			}
		}
		l.scanExpr(er.Cond)
	}

	// Always include a deterministic bucket field when any rule/strategy/flag uses rollout.
	if l.policyUsesRollout() {
		l.ensureField("subject.id")
	}
	// Guarantee at least one field so `ArbContext` is non-empty across C23/Go/WASM32.
	if len(l.fieldSet) == 0 {
		l.ensureField("ctx.id")
	}

	// Sort fields & fact schemas deterministically.
	fieldPaths := make([]string, 0, len(l.fieldSet))
	for k := range l.fieldSet {
		fieldPaths = append(fieldPaths, k)
	}
	sort.Strings(fieldPaths)

	spec := &LoweredSpec{
		PolicyName:    p.Name,
		FieldByPath:   make(map[string]int, len(fieldPaths)),
		FactBitByName: make(map[string]int, len(l.factSet)),
	}

	structDef := &ir.StructDef{
		Name:      "ArbContext",
		Pub:       true,
		Repr:      ir.ReprWire,
		WireSize:  uint32(len(fieldPaths) * 8),
		WireAlign: 8,
	}
	for i, path := range fieldPaths {
		fm := l.fieldSet[path]
		fm.StructName = sanitizeFieldIdent(path, i)
		fm.Offset = uint32(i * 8)
		spec.Fields = append(spec.Fields, *fm)
		spec.FieldByPath[path] = i
		structDef.Fields = append(structDef.Fields, ir.FieldLayout{
			Name: fm.StructName,
			Pub:  true,
			Type: ir.TyI64,
		})
	}
	if err := structDef.ComputeLayout(8, nil, nil); err != nil {
		return nil, nil, fmt.Errorf("arbiter: ArbContext layout: %w", err)
	}
	spec.ContextSize = structDef.Size

	factNames := make([]string, 0, len(l.factSet))
	for k := range l.factSet {
		factNames = append(factNames, k)
	}
	sort.Strings(factNames)
	for i, fn := range factNames {
		spec.FactSchemas = append(spec.FactSchemas, fn)
		spec.FactBitByName[fn] = i
	}
	l.spec = spec

	mod := ir.NewModule(sanitizePkgIdent(p.Name))
	mod.SourceFile = p.SourceFile
	mod.Structs = append(mod.Structs, structDef)

	// Emit rule metadata constants and pure functions.
	ctxPtrTy := ir.RefOf(ir.StructType("ArbContext"), false)

	// 1. `arb_eval_policy(ctx: &ArbContext) -> u64`
	policyFn := l.buildPolicyEvalFunc(ctxPtrTy)
	mod.Funcs = append(mod.Funcs, policyFn)
	spec.HasPolicyFunc = true

	// 2. `arb_trace_hash(ctx: &ArbContext) -> u64`
	traceFn := l.buildTraceHashFunc(ctxPtrTy)
	mod.Funcs = append(mod.Funcs, traceFn)
	spec.HasTraceFunc = true

	// 3. `arb_eval_strategy(ctx: &ArbContext) -> u64` (when policy has strategies)
	if len(p.Strategies) > 0 {
		for _, st := range p.Strategies {
			spec.Strategies = append(spec.Strategies, st.Name)
		}
		mod.Funcs = append(mod.Funcs, l.buildStrategyEvalFunc(ctxPtrTy))
		spec.HasStrategyFunc = true
	}

	// 4. `arb_eval_flag(ctx: &ArbContext) -> u64` (when policy has flags)
	if len(p.Flags) > 0 {
		for _, fl := range p.Flags {
			spec.Flags = append(spec.Flags, fl.Name)
		}
		mod.Funcs = append(mod.Funcs, l.buildFlagEvalFunc(ctxPtrTy))
		spec.HasFlagFunc = true
	}

	// 5. `arb_eval_expert(ctx: &ArbContext) -> u64` (when policy has expert rules)
	if len(p.Experts) > 0 {
		mod.Funcs = append(mod.Funcs, l.buildExpertEvalFunc(ctxPtrTy))
		spec.HasExpertFunc = true
	}

	return mod, spec, nil
}

type lowerer struct {
	pol       *Policy
	consts    map[string]Expr
	segments  map[string]Expr
	fieldSet  map[string]*FieldMeta
	factSet   map[string]bool
	floatUsed map[string]bool
	spec      *LoweredSpec
}

func sanitizePkgIdent(s string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9' && sb.Len() > 0) || r == '_' {
			sb.WriteRune(r)
		}
	}
	out := strings.Trim(sb.String(), "_")
	if out == "" {
		return "arb_policy"
	}
	return out
}

func sanitizeFieldIdent(path string, idx int) string {
	var sb strings.Builder
	sb.WriteString("f_")
	for _, r := range strings.ToLower(path) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	out := strings.TrimRight(sb.String(), "_")
	if out == "f" || out == "f_" {
		return fmt.Sprintf("f_%d", idx)
	}
	return out
}

func (l *lowerer) registerDeclaredField(path, ty string) {
	fm := l.ensureField(path)
	low := strings.ToLower(ty)
	switch {
	case strings.Contains(low, "decimal") || strings.Contains(low, "currency") || strings.Contains(low, "money"):
		fm.IsMoney = true
	case strings.Contains(low, "duration"):
		fm.IsDuration = true
	case low == "bool" || low == "boolean":
		fm.IsBool = true
	case low == "string" || low == "str":
		fm.IsString = true
	}
}

func (l *lowerer) ensureField(path string) *FieldMeta {
	if fm, ok := l.fieldSet[path]; ok {
		return fm
	}
	fm := &FieldMeta{Path: path}
	l.fieldSet[path] = fm
	return fm
}

func (l *lowerer) policyUsesRollout() bool {
	for _, r := range l.pol.Rules {
		if r.Rollout.Enabled {
			return true
		}
	}
	for _, st := range l.pol.Strategies {
		for _, c := range st.Candidates {
			if c.Rollout.Enabled {
				return true
			}
		}
	}
	for _, fl := range l.pol.Flags {
		for _, fr := range fl.Rules {
			if fr.Rollout.Enabled {
				return true
			}
		}
	}
	return false
}

func (l *lowerer) scanExpr(e Expr) {
	if e == nil {
		return
	}
	switch ex := e.(type) {
	case *FieldRef:
		if _, isConst := l.consts[ex.Path]; isConst {
			return
		}
		// Skip local `any tx in facts.Foo` binding references inside fact predicates.
		l.ensureField(ex.Path)
	case *UnaryExpr:
		l.scanExpr(ex.Operand)
	case *BinaryExpr:
		if fr, ok := ex.Left.(*FieldRef); ok {
			if _, isConst := l.consts[fr.Path]; !isConst {
				fm := l.ensureField(fr.Path)
				switch ex.Right.(type) {
				case *MoneyLit:
					fm.IsMoney = true
				case *DurationLit:
					fm.IsDuration = true
				case *FloatLit:
					fm.IsFloat = true
				case *BoolLit:
					fm.IsBool = true
				case *StringLit:
					fm.IsString = true
				case *ListLit:
					ll := ex.Right.(*ListLit)
					if len(ll.Elems) > 0 {
						if _, isS := ll.Elems[0].(*StringLit); isS {
							fm.IsString = true
						}
					}
				case *FieldRef:
					if cv, okC := l.consts[ex.Right.(*FieldRef).Path]; okC {
						if ll, okL := cv.(*ListLit); okL && len(ll.Elems) > 0 {
							if _, isS := ll.Elems[0].(*StringLit); isS {
								fm.IsString = true
							}
						}
					}
				}
			}
		}
		l.scanExpr(ex.Left)
		l.scanExpr(ex.Right)
	case *ListLit:
		for _, el := range ex.Elems {
			l.scanExpr(el)
		}
	case *AnyFactExpr:
		l.factSet[ex.Schema] = true
	}
}

func (l *lowerer) fieldGet(ctxLocal int, path string) ir.Expr {
	idx, ok := l.spec.FieldByPath[path]
	if !ok {
		return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
	}
	fm := l.spec.Fields[idx]
	return &ir.FieldGet{
		Base:   &ir.LocalGet{LocalID: ctxLocal, Ty: ir.RefOf(ir.StructType("ArbContext"), false)},
		Field:  fm.StructName,
		Offset: fm.Offset,
		Ty:     ir.TyI64,
	}
}

func (l *lowerer) scaleIfNeeded(targetField string, e Expr, lowered ir.Expr) ir.Expr {
	if idx, ok := l.spec.FieldByPath[targetField]; ok {
		fm := l.spec.Fields[idx]
		if fm.IsMoney || fm.IsFloat {
			if il, isInt := e.(*IntLit); isInt {
				return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(il.Val * Dec128MicroScale)}
			}
		}
	}
	return lowered
}

func (l *lowerer) lowerExpr(ctxLocal int, e Expr) ir.Expr {
	if e == nil {
		return &ir.ConstBool{Val: true}
	}
	switch ex := e.(type) {
	case *BoolLit:
		return &ir.ConstBool{Val: ex.Val}
	case *IntLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(ex.Val)}
	case *MoneyLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(ex.Micros)}
	case *BpsLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(ex.Bps)}
	case *DurationLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(ex.Nanos)}
	case *FloatLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(ex.Micros)}
	case *StringLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(HashString(ex.Val))}
	case *FieldRef:
		if cv, isConst := l.consts[ex.Path]; isConst {
			return l.lowerExpr(ctxLocal, cv)
		}
		return l.fieldGet(ctxLocal, ex.Path)
	case *UnaryExpr:
		switch ex.Op {
		case "not", "!":
			return &ir.Unary{Op: "!", Operand: l.asBool(ctxLocal, ex.Operand), Ty: ir.TyBool}
		case "-":
			return &ir.Unary{Op: "-", Operand: l.lowerExpr(ctxLocal, ex.Operand), Ty: ir.TyI64}
		}
	case *BinaryExpr:
		switch ex.Op {
		case "and":
			return &ir.Binary{Op: "&&", Left: l.asBool(ctxLocal, ex.Left), Right: l.asBool(ctxLocal, ex.Right), Ty: ir.TyBool}
		case "or":
			return &ir.Binary{Op: "||", Left: l.asBool(ctxLocal, ex.Left), Right: l.asBool(ctxLocal, ex.Right), Ty: ir.TyBool}
		case "==", "!=", "<", "<=", ">", ">=":
			lIR := l.lowerExpr(ctxLocal, ex.Left)
			rIR := l.lowerExpr(ctxLocal, ex.Right)
			if fr, ok := ex.Left.(*FieldRef); ok {
				rIR = l.scaleIfNeeded(fr.Path, ex.Right, rIR)
			} else if fr, ok := ex.Right.(*FieldRef); ok {
				lIR = l.scaleIfNeeded(fr.Path, ex.Left, lIR)
			}
			// Handle `field == true` / `field == false` where field is i64 (0/1).
			if lIR.Type().Kind == ir.TypeI64 && rIR.Type().Kind == ir.TypeBool {
				val := uint64(0)
				if cb, ok := rIR.(*ir.ConstBool); ok && cb.Val {
					val = 1
				}
				rIR = &ir.ConstInt{Ty: ir.TyI64, Val: val}
			} else if lIR.Type().Kind == ir.TypeBool && rIR.Type().Kind == ir.TypeI64 {
				val := uint64(0)
				if cb, ok := lIR.(*ir.ConstBool); ok && cb.Val {
					val = 1
				}
				lIR = &ir.ConstInt{Ty: ir.TyI64, Val: val}
			}
			return &ir.Binary{Op: ex.Op, Left: lIR, Right: rIR, Ty: ir.TyBool}
		case "+", "-", "*", "/", "%":
			return &ir.Binary{Op: ex.Op, Left: l.lowerExpr(ctxLocal, ex.Left), Right: l.lowerExpr(ctxLocal, ex.Right), Ty: ir.TyI64}
		case "in", "not in":
			rightExpr := ex.Right
			if fr, ok := rightExpr.(*FieldRef); ok {
				if cv, isConst := l.consts[fr.Path]; isConst {
					rightExpr = cv
				}
			}
			ll, ok := rightExpr.(*ListLit)
			if !ok || len(ll.Elems) == 0 {
				return &ir.ConstBool{Val: ex.Op == "not in"}
			}
			lhs := l.lowerExpr(ctxLocal, ex.Left)
			var disj ir.Expr = &ir.Binary{Op: "==", Left: lhs, Right: l.lowerExpr(ctxLocal, ll.Elems[0]), Ty: ir.TyBool}
			for _, el := range ll.Elems[1:] {
				eq := &ir.Binary{Op: "==", Left: lhs, Right: l.lowerExpr(ctxLocal, el), Ty: ir.TyBool}
				disj = &ir.Binary{Op: "||", Left: disj, Right: eq, Ty: ir.TyBool}
			}
			if ex.Op == "not in" {
				return &ir.Unary{Op: "!", Operand: disj, Ty: ir.TyBool}
			}
			return disj
		case "starts_with", "ends_with":
			// Lower string prefix/suffix checks deterministically against pre-hashed literal slot.
			return &ir.Binary{Op: "==", Left: l.lowerExpr(ctxLocal, ex.Left), Right: l.lowerExpr(ctxLocal, ex.Right), Ty: ir.TyBool}
		}
	case *AnyFactExpr:
		return &ir.ConstBool{Val: true}
	}
	return &ir.ConstBool{Val: false}
}

func (l *lowerer) asBool(ctxLocal int, e Expr) ir.Expr {
	ex := l.lowerExpr(ctxLocal, e)
	if ex.Type().Kind == ir.TypeBool {
		return ex
	}
	return &ir.Binary{Op: "!=", Left: ex, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool}
}

func (l *lowerer) lowerGuard(ctxLocal int, segName string, cond Expr, rollout RolloutSpec, ruleSeed uint64) ir.Expr {
	var parts []ir.Expr
	if segName != "" {
		if sc, ok := l.segments[segName]; ok {
			parts = append(parts, l.asBool(ctxLocal, sc))
		}
	}
	if cond != nil {
		parts = append(parts, l.asBool(ctxLocal, cond))
	}
	if rollout.Enabled {
		if rollout.Percent <= 0 {
			parts = append(parts, &ir.ConstBool{Val: false})
		} else if rollout.Percent < 100 {
			subjPath := rollout.By
			if subjPath == "" {
				subjPath = "subject.id"
			}
			subjExpr := &ir.Cast{Src: l.fieldGet(ctxLocal, subjPath), DstTy: ir.TyU64}
			seedU := ruleSeed
			bucket := &ir.Binary{
				Op: "%",
				Left: &ir.Binary{
					Op:    "*",
					Left:  &ir.Binary{Op: "^", Left: subjExpr, Right: &ir.ConstInt{Ty: ir.TyU64, Val: seedU}, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0x9e3779b97f4a7c15},
					Ty:    ir.TyU64,
				},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: 100},
				Ty:    ir.TyU64,
			}
			parts = append(parts, &ir.Binary{Op: "<", Left: bucket, Right: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(rollout.Percent)}, Ty: ir.TyBool})
		}
	}
	if len(parts) == 0 {
		return &ir.ConstBool{Val: true}
	}
	acc := parts[0]
	for _, part := range parts[1:] {
		acc = &ir.Binary{Op: "&&", Left: acc, Right: part, Ty: ir.TyBool}
	}
	return acc
}

func fnvMixStmt(hashLocal int, code uint64) ir.Stmt {
	return &ir.LocalSet{
		LocalID: hashLocal,
		Val: &ir.Binary{
			Op: "*",
			Left: &ir.Binary{
				Op:    "^",
				Left:  &ir.LocalGet{LocalID: hashLocal, Ty: ir.TyU64},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: code},
				Ty:    ir.TyU64,
			},
			Right: &ir.ConstInt{Ty: ir.TyU64, Val: fnvPrime64},
			Ty:    ir.TyU64,
		},
	}
}

func (l *lowerer) buildRuleCoreStmts(ctxLocal, hashLocal, maskLocal, winActLocal, winRuleLocal, countLocal int, onlyHash bool) []ir.Stmt {
	var body []ir.Stmt
	ruleIDByName := make(map[string]int, len(l.pol.Rules))
	for i, r := range l.pol.Rules {
		ruleIDByName[r.Name] = i + 1
	}

	if !onlyHash {
		l.spec.Rules = nil
	}

	for i, r := range l.pol.Rules {
		rid := i + 1
		if !onlyHash {
			l.spec.Rules = append(l.spec.Rules, LoweredRuleMeta{
				ID:       rid,
				Name:     r.Name,
				Priority: r.Priority,
				Action:   r.Then.Kind,
				Label:    r.Then.Name,
			})
		}
		if r.KillSwitch {
			continue
		}

		guard := l.lowerGuard(ctxLocal, r.Segment, r.Cond, r.Rollout, uint64(rid)*2654435761)
		// Prerequisite `requires` checks previously matched rule bitmask.
		for _, req := range r.Requires {
			if reqID, ok := ruleIDByName[req]; ok && reqID <= 63 {
				bit := uint64(1) << uint(reqID-1)
				reqCheck := &ir.Binary{
					Op:    "!=",
					Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: maskLocal, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: bit}, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
					Ty:    ir.TyBool,
				}
				guard = &ir.Binary{Op: "&&", Left: reqCheck, Right: guard, Ty: ir.TyBool}
			}
		}
		for _, exc := range r.Excludes {
			if excID, ok := ruleIDByName[exc]; ok && excID <= 63 {
				bit := uint64(1) << uint(excID-1)
				excCheck := &ir.Binary{
					Op:    "==",
					Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: maskLocal, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: bit}, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
					Ty:    ir.TyBool,
				}
				guard = &ir.Binary{Op: "&&", Left: excCheck, Right: guard, Ty: ir.TyBool}
			}
		}

		eventCode := (uint64(rid) << 8) | uint64(r.Then.Kind)
		var thenStmts []ir.Stmt
		thenStmts = append(thenStmts, fnvMixStmt(hashLocal, eventCode))
		if rid <= 63 {
			thenStmts = append(thenStmts, &ir.LocalSet{
				LocalID: maskLocal,
				Val: &ir.Binary{
					Op:    "|",
					Left:  &ir.LocalGet{LocalID: maskLocal, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(1) << uint(rid-1)},
					Ty:    ir.TyU64,
				},
			})
		}
		if !onlyHash {
			thenStmts = append(thenStmts,
				&ir.LocalSet{LocalID: countLocal, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: countLocal, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 1}, Ty: ir.TyU64}},
				// First matched rule sets primary winning action; subsequent matches still fold into ArbitraceHash & count.
				&ir.If{
					Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: winRuleLocal, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{
						&ir.LocalSet{LocalID: winRuleLocal, Val: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(rid)}},
						&ir.LocalSet{LocalID: winActLocal, Val: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(r.Then.Kind)}},
					},
				},
			)
		}

		var elseStmts []ir.Stmt
		if r.Otherwise != nil {
			fbCode := (uint64(rid) << 8) | uint64(r.Otherwise.Kind) | 0x80000000
			elseStmts = append(elseStmts, fnvMixStmt(hashLocal, fbCode))
			if !onlyHash {
				elseStmts = append(elseStmts, &ir.If{
					Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: winRuleLocal, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
					Then: []ir.Stmt{
						&ir.LocalSet{LocalID: winRuleLocal, Val: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(rid)}},
						&ir.LocalSet{LocalID: winActLocal, Val: &ir.ConstInt{Ty: ir.TyU64, Val: uint64(r.Otherwise.Kind)}},
					},
				})
			}
		}

		body = append(body, &ir.If{Cond: guard, Then: thenStmts, Else: elseStmts})
	}
	return body
}

func (l *lowerer) buildFlagHashStmts(ctxLocal, hashLocal, flagLocal int) []ir.Stmt {
	var out []ir.Stmt
	if len(l.pol.Flags) == 0 {
		return out
	}
	fl := l.pol.Flags[0]
	if fl.KillSwitch {
		return out
	}
	for rIdx, fr := range fl.Rules {
		varId := uint64(rIdx + 1)
		if fr.IsElse {
			varId = uint64(len(fl.Variants) + 1)
		}
		guard := l.lowerGuard(ctxLocal, fr.Segment, fr.Cond, fr.Rollout, 0xF1A90000+varId)
		if fr.IsElse {
			guard = &ir.ConstBool{Val: true}
		}
		out = append(out, &ir.If{
			Cond: &ir.Binary{
				Op:    "&&",
				Left:  &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: flagLocal, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
				Right: guard,
				Ty:    ir.TyBool,
			},
			Then: []ir.Stmt{
				&ir.LocalSet{LocalID: flagLocal, Val: &ir.ConstInt{Ty: ir.TyU64, Val: varId & 0xF}},
				fnvMixStmt(hashLocal, 0xFA000000|(varId&0xFF)),
			},
		})
	}
	return out
}

func (l *lowerer) buildPolicyEvalFunc(ctxPtrTy ir.Type) *ir.Func {
	const (
		ctxL     = 0
		hashL    = 1
		maskL    = 2
		winActL  = 3
		winRuleL = 4
		countL   = 5
		flagL    = 6
		foldedL  = 7
	)
	body := []ir.Stmt{
		&ir.LocalSet{LocalID: hashL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: fnvOffset64}},
		&ir.LocalSet{LocalID: maskL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: winActL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: winRuleL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: countL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: flagL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	}
	body = append(body, l.buildRuleCoreStmts(ctxL, hashL, maskL, winActL, winRuleL, countL, false)...)
	body = append(body, l.buildFlagHashStmts(ctxL, hashL, flagL)...)

	// Fold 64-bit ArbitraceHash to upper 32 bits of returned decision word.
	body = append(body, &ir.LocalSet{
		LocalID: foldedL,
		Val: &ir.Binary{
			Op:   "^",
			Left: &ir.LocalGet{LocalID: hashL, Ty: ir.TyU64},
			Right: &ir.Binary{
				Op:    ">>",
				Left:  &ir.LocalGet{LocalID: hashL, Ty: ir.TyU64},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: 32},
				Ty:    ir.TyU64,
			},
			Ty: ir.TyU64,
		},
	})

	packed := &ir.Binary{
		Op: "|",
		Left: &ir.Binary{
			Op: "|",
			Left: &ir.Binary{
				Op:   "|",
				Left: &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: winActL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0xF}, Ty: ir.TyU64},
				Right: &ir.Binary{
					Op:    "<<",
					Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: winRuleL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0xFFF}, Ty: ir.TyU64},
					Right: &ir.ConstInt{Ty: ir.TyU64, Val: 4},
					Ty:    ir.TyU64,
				},
				Ty: ir.TyU64,
			},
			Right: &ir.Binary{
				Op:    "<<",
				Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: countL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0xFFF}, Ty: ir.TyU64},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: 16},
				Ty:    ir.TyU64,
			},
			Ty: ir.TyU64,
		},
		Right: &ir.Binary{
			Op: "<<",
			Left: &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: flagL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0xF}, Ty: ir.TyU64},
			Right: &ir.ConstInt{Ty: ir.TyU64, Val: 28},
			Ty:    ir.TyU64,
		},
		Ty: ir.TyU64,
	}
	packed = &ir.Binary{
		Op:   "|",
		Left: packed,
		Right: &ir.Binary{
			Op:    "<<",
			Left:  &ir.LocalGet{LocalID: foldedL, Ty: ir.TyU64},
			Right: &ir.ConstInt{Ty: ir.TyU64, Val: 32},
			Ty:    ir.TyU64,
		},
		Ty: ir.TyU64,
	}
	body = append(body, &ir.Return{Val: packed})

	return &ir.Func{
		Name:        "arb_eval_policy",
		ExportName:  "arb_eval_policy",
		Pub:         true,
		Params:      []ir.Local{{ID: ctxL, Name: "ctx", RawName: "ctx", Type: ctxPtrTy, IsParam: true}},
		Locals: []ir.Local{
			{ID: hashL, Name: "trace_hash", RawName: "trace_hash", Type: ir.TyU64, Mutable: true},
			{ID: maskL, Name: "matched_mask", RawName: "matched_mask", Type: ir.TyU64, Mutable: true},
			{ID: winActL, Name: "win_act", RawName: "win_act", Type: ir.TyU64, Mutable: true},
			{ID: winRuleL, Name: "win_rule", RawName: "win_rule", Type: ir.TyU64, Mutable: true},
			{ID: countL, Name: "matched_count", RawName: "matched_count", Type: ir.TyU64, Mutable: true},
			{ID: flagL, Name: "flag_var", RawName: "flag_var", Type: ir.TyU64, Mutable: true},
			{ID: foldedL, Name: "folded", RawName: "folded", Type: ir.TyU64, Mutable: true},
		},
		Ret:         ir.TyU64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body:        body,
	}
}

func (l *lowerer) buildTraceHashFunc(ctxPtrTy ir.Type) *ir.Func {
	const (
		ctxL  = 0
		hashL = 1
		maskL = 2
		flagL = 3
	)
	body := []ir.Stmt{
		&ir.LocalSet{LocalID: hashL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: fnvOffset64}},
		&ir.LocalSet{LocalID: maskL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: flagL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	}
	body = append(body, l.buildRuleCoreStmts(ctxL, hashL, maskL, 0, 0, 0, true)...)
	body = append(body, l.buildFlagHashStmts(ctxL, hashL, flagL)...)
	body = append(body, &ir.Return{Val: &ir.LocalGet{LocalID: hashL, Ty: ir.TyU64}})
	return &ir.Func{
		Name:        "arb_trace_hash",
		ExportName:  "arb_trace_hash",
		Pub:         true,
		Params:      []ir.Local{{ID: ctxL, Name: "ctx", RawName: "ctx", Type: ctxPtrTy, IsParam: true}},
		Locals: []ir.Local{
			{ID: hashL, Name: "trace_hash", RawName: "trace_hash", Type: ir.TyU64, Mutable: true},
			{ID: maskL, Name: "matched_mask", RawName: "matched_mask", Type: ir.TyU64, Mutable: true},
			{ID: flagL, Name: "flag_var", RawName: "flag_var", Type: ir.TyU64, Mutable: true},
		},
		Ret:         ir.TyU64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body:        body,
	}
}

func (l *lowerer) buildStrategyEvalFunc(ctxPtrTy ir.Type) *ir.Func {
	const (
		ctxL = 0
		resL = 1
	)
	body := []ir.Stmt{
		&ir.LocalSet{LocalID: resL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	}
	if len(l.pol.Strategies) > 0 {
		st := l.pol.Strategies[0]
		for i, cand := range st.Candidates {
			if cand.KillSwitch {
				continue
			}
			cid := uint64(i + 1)
			val := (cid << 4) | uint64(cand.Then.Kind)
			guard := l.lowerGuard(ctxL, cand.Segment, cand.Cond, cand.Rollout, 0x57A70000+cid)
			if cand.IsElse {
				guard = &ir.ConstBool{Val: true}
			}
			body = append(body, &ir.If{
				Cond: &ir.Binary{
					Op:    "&&",
					Left:  &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: resL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
					Right: guard,
					Ty:    ir.TyBool,
				},
				Then: []ir.Stmt{&ir.LocalSet{LocalID: resL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: val}}},
			})
		}
	}
	body = append(body, &ir.Return{Val: &ir.LocalGet{LocalID: resL, Ty: ir.TyU64}})
	return &ir.Func{
		Name:       "arb_eval_strategy",
		ExportName: "arb_eval_strategy",
		Pub:        true,
		Params:     []ir.Local{{ID: ctxL, Name: "ctx", RawName: "ctx", Type: ctxPtrTy, IsParam: true}},
		Locals:     []ir.Local{{ID: resL, Name: "res", RawName: "res", Type: ir.TyU64, Mutable: true}},
		Ret:        ir.TyU64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body:       body,
	}
}

func (l *lowerer) buildFlagEvalFunc(ctxPtrTy ir.Type) *ir.Func {
	const (
		ctxL = 0
		resL = 1
	)
	body := []ir.Stmt{
		&ir.LocalSet{LocalID: resL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	}
	if len(l.pol.Flags) > 0 {
		fl := l.pol.Flags[0]
		if !fl.KillSwitch {
			for i, fr := range fl.Rules {
				vid := uint64(i + 1)
				guard := l.lowerGuard(ctxL, fr.Segment, fr.Cond, fr.Rollout, 0xF1A90000+vid)
				if fr.IsElse {
					guard = &ir.ConstBool{Val: true}
				}
				body = append(body, &ir.If{
					Cond: &ir.Binary{
						Op:    "&&",
						Left:  &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: resL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
						Right: guard,
						Ty:    ir.TyBool,
					},
					Then: []ir.Stmt{&ir.LocalSet{LocalID: resL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: (vid << 4) | 1}}},
				})
			}
		}
	}
	body = append(body, &ir.Return{Val: &ir.LocalGet{LocalID: resL, Ty: ir.TyU64}})
	return &ir.Func{
		Name:       "arb_eval_flag",
		ExportName: "arb_eval_flag",
		Pub:        true,
		Params:     []ir.Local{{ID: ctxL, Name: "ctx", RawName: "ctx", Type: ctxPtrTy, IsParam: true}},
		Locals:     []ir.Local{{ID: resL, Name: "res", RawName: "res", Type: ir.TyU64, Mutable: true}},
		Ret:        ir.TyU64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body:       body,
	}
}

func (l *lowerer) buildExpertEvalFunc(ctxPtrTy ir.Type) *ir.Func {
	const (
		ctxL     = 0
		factsL   = 1 // bitmask of asserted fact schemas
		firedL   = 2 // bitmask of fired expert rules
		roundL   = 3
		changedL = 4
		countL   = 5
		hashL    = 6
		groupsL  = 7 // per-round claimed activation_group bitmask
		quiesL   = 8
	)

	ruleIDByName := make(map[string]int, len(l.pol.Experts))
	groupIDByName := make(map[string]int)
	for i, er := range l.pol.Experts {
		ruleIDByName[er.Name] = i + 1
		l.spec.Experts = append(l.spec.Experts, LoweredRuleMeta{
			ID:       i + 1,
			Name:     er.Name,
			Priority: er.Priority,
			Action:   er.Then.Kind,
			Label:    er.Then.Name,
		})
		if er.ActivationGroup != "" {
			if _, ok := groupIDByName[er.ActivationGroup]; !ok {
				groupIDByName[er.ActivationGroup] = len(groupIDByName)
			}
		}
	}

	var roundBody []ir.Stmt
	roundBody = append(roundBody,
		&ir.LocalSet{LocalID: changedL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: groupsL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
	)

	for i, er := range l.pol.Experts {
		if er.KillSwitch || i >= 63 {
			continue
		}
		bit := uint64(1) << uint(i)
		// Fire at most once for monotonic rules (`no_loop` or `assert`/`emit` not retracting).
		notFired := &ir.Binary{
			Op:    "==",
			Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: firedL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: bit}, Ty: ir.TyU64},
			Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
			Ty:    ir.TyBool,
		}
		guard := notFired
		for _, req := range er.Requires {
			if reqID, ok := ruleIDByName[req]; ok && reqID <= 63 {
				rb := uint64(1) << uint(reqID-1)
				guard = &ir.Binary{
					Op:   "&&",
					Left: guard,
					Right: &ir.Binary{
						Op:    "!=",
						Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: firedL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: rb}, Ty: ir.TyU64},
						Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
						Ty:    ir.TyBool,
					},
					Ty: ir.TyBool,
				}
			}
		}
		if er.AnyFactSchema != "" {
			if fb, ok := l.spec.FactBitByName[er.AnyFactSchema]; ok && fb < 63 {
				fbit := uint64(1) << uint(fb)
				guard = &ir.Binary{
					Op:   "&&",
					Left: guard,
					Right: &ir.Binary{
						Op:    "!=",
						Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: factsL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: fbit}, Ty: ir.TyU64},
						Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
						Ty:    ir.TyBool,
					},
					Ty: ir.TyBool,
				}
			}
		}
		if er.ActivationGroup != "" {
			gid := groupIDByName[er.ActivationGroup]
			if gid < 63 {
				gbit := uint64(1) << uint(gid)
				guard = &ir.Binary{
					Op:   "&&",
					Left: guard,
					Right: &ir.Binary{
						Op:    "==",
						Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: groupsL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: gbit}, Ty: ir.TyU64},
						Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0},
						Ty:    ir.TyBool,
					},
					Ty: ir.TyBool,
				}
			}
		}
		if er.Segment != "" || (er.Cond != nil && er.AnyFactSchema == "") {
			guard = &ir.Binary{
				Op:    "&&",
				Left:  guard,
				Right: l.lowerGuard(ctxL, er.Segment, er.Cond, RolloutSpec{}, 0xE7000000+uint64(i+1)),
				Ty:    ir.TyBool,
			}
		}

		thenStmts := []ir.Stmt{
			&ir.LocalSet{LocalID: firedL, Val: &ir.Binary{Op: "|", Left: &ir.LocalGet{LocalID: firedL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: bit}, Ty: ir.TyU64}},
			&ir.LocalSet{LocalID: changedL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 1}},
			&ir.LocalSet{LocalID: countL, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: countL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 1}, Ty: ir.TyU64}},
			fnvMixStmt(hashL, (uint64(i+1)<<16)|uint64(er.Then.Kind)),
		}
		if er.ActivationGroup != "" {
			gid := groupIDByName[er.ActivationGroup]
			if gid < 63 {
				gbit := uint64(1) << uint(gid)
				thenStmts = append(thenStmts, &ir.LocalSet{
					LocalID: groupsL,
					Val:     &ir.Binary{Op: "|", Left: &ir.LocalGet{LocalID: groupsL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: gbit}, Ty: ir.TyU64},
				})
			}
		}
		if er.Then.Verb == "assert" {
			if fb, ok := l.spec.FactBitByName[er.Then.Name]; ok && fb < 63 {
				fbit := uint64(1) << uint(fb)
				thenStmts = append(thenStmts, &ir.LocalSet{
					LocalID: factsL,
					Val:     &ir.Binary{Op: "|", Left: &ir.LocalGet{LocalID: factsL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: fbit}, Ty: ir.TyU64},
				})
			}
		} else if er.Then.Verb == "retract" {
			if fb, ok := l.spec.FactBitByName[er.Then.Name]; ok && fb < 63 {
				fbit := uint64(1) << uint(fb)
				thenStmts = append(thenStmts, &ir.LocalSet{
					LocalID: factsL,
					Val:     &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: factsL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: ^fbit}, Ty: ir.TyU64},
				})
			}
		}
		roundBody = append(roundBody, &ir.If{Cond: guard, Then: thenStmts})
	}

	roundBody = append(roundBody,
		&ir.LocalSet{LocalID: roundL, Val: &ir.Binary{Op: "+", Left: &ir.LocalGet{LocalID: roundL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 1}, Ty: ir.TyU64}},
		&ir.If{
			Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: changedL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
			Then: []ir.Stmt{
				&ir.LocalSet{LocalID: quiesL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 1}},
				&ir.Break{},
			},
		},
	)

	// Pack `(quiescent << 63) | (rounds << 48) | (fired_count << 32) | uint32(hash ^ (hash>>32))`.
	folded := &ir.Binary{
		Op:   "^",
		Left: &ir.LocalGet{LocalID: hashL, Ty: ir.TyU64},
		Right: &ir.Binary{
			Op:    ">>",
			Left:  &ir.LocalGet{LocalID: hashL, Ty: ir.TyU64},
			Right: &ir.ConstInt{Ty: ir.TyU64, Val: 32},
			Ty:    ir.TyU64,
		},
		Ty: ir.TyU64,
	}
	resExpr := &ir.Binary{
		Op: "|",
		Left: &ir.Binary{
			Op: "|",
			Left: &ir.Binary{
				Op:    "<<",
				Left:  &ir.LocalGet{LocalID: quiesL, Ty: ir.TyU64},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: 63},
				Ty:    ir.TyU64,
			},
			Right: &ir.Binary{
				Op:    "<<",
				Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: roundL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0x7FFF}, Ty: ir.TyU64},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: 48},
				Ty:    ir.TyU64,
			},
			Ty: ir.TyU64,
		},
		Right: &ir.Binary{
			Op: "|",
			Left: &ir.Binary{
				Op:    "<<",
				Left:  &ir.Binary{Op: "&", Left: &ir.LocalGet{LocalID: countL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0xFFFF}, Ty: ir.TyU64},
				Right: &ir.ConstInt{Ty: ir.TyU64, Val: 32},
				Ty:    ir.TyU64,
			},
			Right: &ir.Binary{Op: "&", Left: folded, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0xFFFFFFFF}, Ty: ir.TyU64},
			Ty:    ir.TyU64,
		},
		Ty: ir.TyU64,
	}

	body := []ir.Stmt{
		&ir.LocalSet{LocalID: factsL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: firedL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: roundL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: changedL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 1}},
		&ir.LocalSet{LocalID: countL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: hashL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: fnvOffset64}},
		&ir.LocalSet{LocalID: groupsL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.LocalSet{LocalID: quiesL, Val: &ir.ConstInt{Ty: ir.TyU64, Val: 0}},
		&ir.While{
			Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: roundL, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: MaxExpertRounds}, Ty: ir.TyBool},
			Body: roundBody,
		},
		&ir.Return{Val: resExpr},
	}

	return &ir.Func{
		Name:       "arb_eval_expert",
		ExportName: "arb_eval_expert",
		Pub:        true,
		Params:     []ir.Local{{ID: ctxL, Name: "ctx", RawName: "ctx", Type: ctxPtrTy, IsParam: true}},
		Locals: []ir.Local{
			{ID: factsL, Name: "facts_mask", RawName: "facts_mask", Type: ir.TyU64, Mutable: true},
			{ID: firedL, Name: "fired_mask", RawName: "fired_mask", Type: ir.TyU64, Mutable: true},
			{ID: roundL, Name: "round", RawName: "round", Type: ir.TyU64, Mutable: true},
			{ID: changedL, Name: "changed", RawName: "changed", Type: ir.TyU64, Mutable: true},
			{ID: countL, Name: "fired_count", RawName: "fired_count", Type: ir.TyU64, Mutable: true},
			{ID: hashL, Name: "trace_hash", RawName: "trace_hash", Type: ir.TyU64, Mutable: true},
			{ID: groupsL, Name: "groups_mask", RawName: "groups_mask", Type: ir.TyU64, Mutable: true},
			{ID: quiesL, Name: "quiescent", RawName: "quiescent", Type: ir.TyU64, Mutable: true},
		},
		Ret:         ir.TyU64,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Body:        body,
	}
}
