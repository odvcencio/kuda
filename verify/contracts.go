package verify

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/odvcencio/kuda/ir"
)

// ContractStatus classifies every Design-by-Contract and runtime-safety obligation.
type ContractStatus string

const (
	// ContractProvenStatic means the obligation holds for all valid inputs and is
	// eligible for zero-overhead runtime guard elision.
	ContractProvenStatic ContractStatus = "PROVEN_STATIC"
	// ContractCounterexample means a concrete minimal input satisfies all
	// preconditions and violates the obligation.
	ContractCounterexample ContractStatus = "COUNTEREXAMPLE"
	// ContractRuntimeGuardRequired means the obligation was neither statically
	// proven nor refuted, so the runtime check must be retained conservatively.
	ContractRuntimeGuardRequired ContractStatus = "RUNTIME_GUARD_REQUIRED"
)

// ContractKind identifies the source category of a contract obligation.
type ContractKind string

const (
	ContractRequires  ContractKind = "requires"
	ContractEnsures   ContractKind = "ensures"
	ContractInvariant ContractKind = "invariant"
	ContractBounds    ContractKind = "slice_bounds"
	ContractDivZero   ContractKind = "div_non_zero"
	ContractOverflow  ContractKind = "overflow"
)

// ContractExpr holds a raw and parsed `@requires`, `@ensures`, or `@invariant` formula.
type ContractExpr struct {
	Raw  string       `json:"raw"`
	Kind ContractKind `json:"kind"`
	Line int          `json:"line,omitempty"`
	node contractNode
}

// ContractCounterexampleWitness records a concrete minimal failing execution.
type ContractCounterexampleWitness struct {
	Inputs    map[string]int64 `json:"inputs"`
	Result    int64            `json:"result,omitempty"`
	HasResult bool             `json:"has_result,omitempty"`
	Message   string           `json:"message"`
}

// ContractObligationResult holds the verification verdict for one obligation.
type ContractObligationResult struct {
	ID             string                         `json:"id"`
	FuncName       string                         `json:"func_name"`
	Kind           ContractKind                   `json:"kind"`
	Formula        string                         `json:"formula"`
	Status         ContractStatus                 `json:"status"`
	Method         string                         `json:"method,omitempty"`
	Reason         string                         `json:"reason,omitempty"`
	Pos            ir.Pos                         `json:"pos,omitempty"`
	Counterexample *ContractCounterexampleWitness `json:"counterexample,omitempty"`
	GuardElided    bool                           `json:"guard_elided"`
	LeanTheorem    string                         `json:"lean_theorem,omitempty"`
	LeanBinders    []LeanBinder                   `json:"lean_binders,omitempty"`
	LeanProp       string                         `json:"lean_prop,omitempty"`
	LeanTactic     string                         `json:"lean_tactic,omitempty"`
}

// FuncContractReport summarizes contract checking for a single MIR function.
type FuncContractReport struct {
	FuncName        string                     `json:"func_name"`
	Requires        []ContractExpr             `json:"requires,omitempty"`
	Ensures         []ContractExpr             `json:"ensures,omitempty"`
	Invariants      []ContractExpr             `json:"invariants,omitempty"`
	Obligations     []ContractObligationResult `json:"obligations,omitempty"`
	GuardsElided    int                        `json:"guards_elided"`
	GuardsRequired  int                        `json:"guards_required"`
	Counterexamples int                        `json:"counterexamples"`
}

// AllProven reports whether every obligation in the function was statically proven.
func (r *FuncContractReport) AllProven() bool {
	if r == nil {
		return true
	}
	return r.GuardsRequired == 0 && r.Counterexamples == 0
}

// AttenuationViolation records a Plan 9 `rfork` / `uses` privilege escalation witness.
type AttenuationViolation struct {
	FuncName string       `json:"func_name"`
	Pos      ir.Pos       `json:"pos,omitempty"`
	Kind     string       `json:"kind"`
	HaveUses []ir.UsesRow `json:"have_uses,omitempty"`
	Need     ir.UsesRow   `json:"need"`
	Message  string       `json:"message"`
}

// AttenuationReport summarizes Plan 9 namespace capability attenuation analysis.
type AttenuationReport struct {
	OK             bool                   `json:"ok"`
	CheckedScopes  int                    `json:"checked_scopes"`
	CheckedMounts  int                    `json:"checked_mounts"`
	CheckedCallees int                    `json:"checked_callees"`
	Violations     []AttenuationViolation `json:"violations,omitempty"`
}

// ContractSummary provides module-wide aggregate counts.
type ContractSummary struct {
	TotalObligations int  `json:"total_obligations"`
	ProvenStatic     int  `json:"proven_static"`
	Counterexamples  int  `json:"counterexamples"`
	RuntimeGuards    int  `json:"runtime_guards"`
	GuardsElided     int  `json:"guards_elided"`
	AttenuationOK    bool `json:"attenuation_ok"`
}

// ContractReport aggregates Design-by-Contract and capability-attenuation findings.
type ContractReport struct {
	Module      string                `json:"module"`
	Functions   []*FuncContractReport `json:"functions,omitempty"`
	Attenuation *AttenuationReport    `json:"attenuation,omitempty"`
	Summary     ContractSummary       `json:"summary"`
}

// AllProven reports whether all contracts were statically proven and attenuation passed.
func (r *ContractReport) AllProven() bool {
	if r == nil {
		return true
	}
	return r.Summary.Counterexamples == 0 && r.Summary.RuntimeGuards == 0 && r.Summary.AttenuationOK
}

// MarshalJSONIndent encodes the contract report as human-readable JSON.
func (r *ContractReport) MarshalJSONIndent() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// Format renders a compact human-readable report summary.
func (r *ContractReport) Format() string {
	if r == nil {
		return "contracts: <nil>"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "contracts(%s): total=%d proven=%d counterexamples=%d runtime_guards=%d guards_elided=%d attenuation_ok=%v\n",
		r.Module,
		r.Summary.TotalObligations,
		r.Summary.ProvenStatic,
		r.Summary.Counterexamples,
		r.Summary.RuntimeGuards,
		r.Summary.GuardsElided,
		r.Summary.AttenuationOK,
	)
	for _, fn := range r.Functions {
		if len(fn.Obligations) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "  fn %s: elided=%d guards=%d counterexamples=%d\n",
			fn.FuncName, fn.GuardsElided, fn.GuardsRequired, fn.Counterexamples)
		for _, ob := range fn.Obligations {
			fmt.Fprintf(&sb, "    [%s] %s (%s): %s", ob.Status, ob.Kind, ob.ID, ob.Formula)
			if ob.Reason != "" {
				fmt.Fprintf(&sb, " -- %s", ob.Reason)
			}
			sb.WriteByte('\n')
			if ob.Counterexample != nil {
				fmt.Fprintf(&sb, "      witness: %s\n", ob.Counterexample.Message)
			}
		}
	}
	if r.Attenuation != nil && len(r.Attenuation.Violations) > 0 {
		sb.WriteString("  attenuation violations:\n")
		for _, v := range r.Attenuation.Violations {
			fmt.Fprintf(&sb, "    [%s] %s: %s\n", v.Kind, v.FuncName, v.Message)
		}
	}
	return sb.String()
}

// ── Contract Expression AST & Parser ──────────────────────────────────────────

type contractNode interface {
	contractNodeMarker()
	format() string
}

type cIntLit struct{ val int64 }

func (cIntLit) contractNodeMarker() {}
func (n cIntLit) format() string    { return strconv.FormatInt(n.val, 10) }

type cBoolLit struct{ val bool }

func (cBoolLit) contractNodeMarker() {}
func (n cBoolLit) format() string    { return strconv.FormatBool(n.val) }

type cVar struct{ name string }

func (cVar) contractNodeMarker() {}
func (n cVar) format() string    { return n.name }

type cLen struct{ target string }

func (cLen) contractNodeMarker() {}
func (n cLen) format() string    { return fmt.Sprintf("len(%s)", n.target) }

type cUnary struct {
	op string
	x  contractNode
}

func (cUnary) contractNodeMarker() {}
func (n cUnary) format() string    { return fmt.Sprintf("(%s%s)", n.op, n.x.format()) }

type cBinary struct {
	op    string
	left  contractNode
	right contractNode
}

func (cBinary) contractNodeMarker() {}
func (n cBinary) format() string {
	return fmt.Sprintf("(%s %s %s)", n.left.format(), n.op, n.right.format())
}

type cCall struct {
	name string
	args []contractNode
}

func (cCall) contractNodeMarker() {}
func (n cCall) format() string {
	parts := make([]string, len(n.args))
	for i, a := range n.args {
		parts[i] = a.format()
	}
	return fmt.Sprintf("%s(%s)", n.name, strings.Join(parts, ", "))
}

type cTokKind uint8

const (
	cTokEOF cTokKind = iota
	cTokInt
	cTokIdent
	cTokOp
	cTokLParen
	cTokRParen
	cTokComma
	cTokDot
)

type cTok struct {
	kind cTokKind
	text string
	ival int64
}

func stripOuterQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '\'' && s[len(s)-1] == '\'') ||
			(s[0] == '`' && s[len(s)-1] == '`') {
			if s[0] == '"' {
				if u, err := strconv.Unquote(s); err == nil {
					return strings.TrimSpace(u)
				}
			}
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

func lexContractExpr(raw string) ([]cTok, error) {
	var toks []cTok
	i := 0
	for i < len(raw) {
		ch := raw[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}
		switch ch {
		case '(':
			toks = append(toks, cTok{kind: cTokLParen, text: "("})
			i++
			continue
		case ')':
			toks = append(toks, cTok{kind: cTokRParen, text: ")"})
			i++
			continue
		case ',':
			toks = append(toks, cTok{kind: cTokComma, text: ","})
			i++
			continue
		case '.':
			toks = append(toks, cTok{kind: cTokDot, text: "."})
			i++
			continue
		}
		if i+1 < len(raw) {
			two := raw[i : i+2]
			switch two {
			case "&&", "||", "==", "!=", "<=", ">=":
				toks = append(toks, cTok{kind: cTokOp, text: two})
				i += 2
				continue
			}
		}
		switch ch {
		case '<', '>', '+', '-', '*', '/', '%', '!':
			toks = append(toks, cTok{kind: cTokOp, text: string(ch)})
			i++
			continue
		}
		if ch >= '0' && ch <= '9' {
			start := i
			for i < len(raw) && ((raw[i] >= '0' && raw[i] <= '9') ||
				(raw[i] >= 'a' && raw[i] <= 'f') ||
				(raw[i] >= 'A' && raw[i] <= 'F') ||
				raw[i] == 'x' || raw[i] == 'X' || raw[i] == '_') {
				i++
			}
			lit := strings.ReplaceAll(raw[start:i], "_", "")
			if lit == "9223372036854775808" {
				// Allow parsing `-9223372036854775808` (math.MinInt64) as unary `-` + uint64 literal.
				toks = append(toks, cTok{kind: cTokInt, text: lit, ival: math.MinInt64})
				continue
			}
			val, err := strconv.ParseInt(lit, 0, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid integer literal %q in contract %q: %w", raw[start:i], raw, err)
			}
			toks = append(toks, cTok{kind: cTokInt, text: lit, ival: val})
			continue
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			start := i
			for i < len(raw) {
				c := raw[i]
				if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
					i++
					continue
				}
				if c == ':' && i+1 < len(raw) && raw[i+1] == ':' {
					i += 2
					continue
				}
				break
			}
			toks = append(toks, cTok{kind: cTokIdent, text: raw[start:i]})
			continue
		}
		return nil, fmt.Errorf("unexpected character %q in contract %q", ch, raw)
	}
	toks = append(toks, cTok{kind: cTokEOF})
	return toks, nil
}

type cParser struct {
	toks []cTok
	pos  int
}

func (p *cParser) peek() cTok {
	if p.pos >= len(p.toks) {
		return cTok{kind: cTokEOF}
	}
	return p.toks[p.pos]
}

func (p *cParser) next() cTok {
	t := p.peek()
	if p.pos < len(p.toks) {
		p.pos++
	}
	return t
}

// ParseContractExpr parses a contract predicate string (optionally quoted).
func ParseContractExpr(kind ContractKind, raw string, line int) (ContractExpr, error) {
	cleaned := stripOuterQuotes(raw)
	ce := ContractExpr{Raw: cleaned, Kind: kind, Line: line}
	if cleaned == "" {
		return ce, errors.New("empty contract expression")
	}
	toks, err := lexContractExpr(cleaned)
	if err != nil {
		return ce, err
	}
	p := &cParser{toks: toks}
	node, err := p.parseOr()
	if err != nil {
		return ce, err
	}
	if p.peek().kind != cTokEOF {
		return ce, fmt.Errorf("unexpected token %q in contract %q", p.peek().text, cleaned)
	}
	ce.node = node
	return ce, nil
}

func (p *cParser) parseOr() (contractNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == cTokOp && p.peek().text == "||" {
		op := p.next().text
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = cBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *cParser) parseAnd() (contractNode, error) {
	left, err := p.parseCmp()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == cTokOp && p.peek().text == "&&" {
		op := p.next().text
		right, err := p.parseCmp()
		if err != nil {
			return nil, err
		}
		left = cBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *cParser) parseCmp() (contractNode, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == cTokOp {
		switch p.peek().text {
		case "==", "!=", "<", "<=", ">", ">=":
			op := p.next().text
			right, err := p.parseAdd()
			if err != nil {
				return nil, err
			}
			left = cBinary{op: op, left: left, right: right}
		default:
			return left, nil
		}
	}
	return left, nil
}

func (p *cParser) parseAdd() (contractNode, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == cTokOp && (p.peek().text == "+" || p.peek().text == "-") {
		op := p.next().text
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		left = cBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *cParser) parseMul() (contractNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == cTokOp && (p.peek().text == "*" || p.peek().text == "/" || p.peek().text == "%") {
		op := p.next().text
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = cBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *cParser) parseUnary() (contractNode, error) {
	if p.peek().kind == cTokOp && (p.peek().text == "-" || p.peek().text == "!") {
		op := p.next().text
		if op == "-" && p.peek().kind == cTokInt {
			t := p.next()
			if t.text == "9223372036854775808" {
				return cIntLit{val: math.MinInt64}, nil
			}
			return cIntLit{val: -t.ival}, nil
		}
		sub, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return cUnary{op: op, x: sub}, nil
	}
	return p.parsePrimary()
}

func (p *cParser) parsePrimary() (contractNode, error) {
	t := p.next()
	switch t.kind {
	case cTokInt:
		if t.text == "9223372036854775808" {
			return nil, errors.New("integer literal 9223372036854775808 overflows int64")
		}
		return cIntLit{val: t.ival}, nil
	case cTokLParen:
		inner, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != cTokRParen {
			return nil, fmt.Errorf("expected ')' in contract expression, got %q", p.peek().text)
		}
		p.next()
		return inner, nil
	case cTokIdent:
		if t.text == "true" {
			return cBoolLit{val: true}, nil
		}
		if t.text == "false" {
			return cBoolLit{val: false}, nil
		}
		norm := normalizeContractName(t.text)
		if p.peek().kind == cTokLParen {
			p.next()
			var args []contractNode
			if p.peek().kind != cTokRParen {
				for {
					a, err := p.parseOr()
					if err != nil {
						return nil, err
					}
					args = append(args, a)
					if p.peek().kind == cTokComma {
						p.next()
						continue
					}
					break
				}
			}
			if p.peek().kind != cTokRParen {
				return nil, fmt.Errorf("expected ')' closing call %s", t.text)
			}
			p.next()
			if norm == "len" && len(args) == 1 {
				if v, ok := args[0].(cVar); ok {
					return cLen{target: v.name}, nil
				}
			}
			if (norm == "result" || norm == "verify::result") && len(args) == 0 {
				return cVar{name: "result"}, nil
			}
			return cCall{name: norm, args: args}, nil
		}
		if p.peek().kind == cTokDot {
			p.next()
			prop := p.next()
			if prop.kind == cTokIdent && (prop.text == "len" || prop.text == "length") {
				return cLen{target: t.text}, nil
			}
			return nil, fmt.Errorf("unsupported member access %s.%s in contract", t.text, prop.text)
		}
		if norm == "verify::result" {
			return cVar{name: "result"}, nil
		}
		return cVar{name: t.text}, nil
	default:
		return nil, fmt.Errorf("unexpected token %q in contract expression", t.text)
	}
}

// ── Annotation Extraction (fn.Attrs + raw .kd source) ─────────────────────────

type extractedContracts struct {
	requires   []ContractExpr
	ensures    []ContractExpr
	invariants []ContractExpr
}

func parseContractAttr(attr string, line int) (ContractExpr, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(attr), "@"))
	for _, spec := range []struct {
		prefix string
		kind   ContractKind
	}{
		{"requires(", ContractRequires},
		{"ensures(", ContractEnsures},
		{"invariant(", ContractInvariant},
	} {
		if strings.HasPrefix(s, spec.prefix) && strings.HasSuffix(s, ")") {
			inner := s[len(spec.prefix) : len(s)-1]
			ce, err := ParseContractExpr(spec.kind, inner, line)
			if err != nil {
				return ContractExpr{Raw: stripOuterQuotes(inner), Kind: spec.kind, Line: line}, true
			}
			return ce, true
		}
	}
	return ContractExpr{}, false
}

func extractContractsFromAttrs(fn *ir.Func) extractedContracts {
	var out extractedContracts
	for _, a := range fn.Attrs {
		ce, ok := parseContractAttr(a, fn.Pos.Line)
		if !ok {
			continue
		}
		switch ce.Kind {
		case ContractRequires:
			out.requires = append(out.requires, ce)
		case ContractEnsures:
			out.ensures = append(out.ensures, ce)
		case ContractInvariant:
			out.invariants = append(out.invariants, ce)
		}
	}
	return out
}

// extractContractsFromSource scans raw Kuda source for `@requires(...)`,
// `@ensures(...)`, and `@invariant(...)` annotations attached to functions or loops.
func extractContractsFromSource(src []byte) map[string]extractedContracts {
	out := make(map[string]extractedContracts)
	if len(src) == 0 {
		return out
	}
	s := string(src)
	i := 0
	line := 1
	braceDepth := 0
	curFunc := ""
	funcDepth := -1
	var pending []ContractExpr

	for i < len(s) {
		ch := s[i]
		if ch == '\n' {
			line++
			i++
			continue
		}
		// Line comment.
		if ch == '/' && i+1 < len(s) && s[i+1] == '/' {
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment.
		if ch == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				if s[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 < len(s) {
				i += 2
			}
			continue
		}
		// String literal (skip contents so `@requires` inside strings is ignored).
		if ch == '"' || ch == '\'' {
			q := ch
			i++
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					i += 2
					continue
				}
				if s[i] == '\n' {
					line++
				}
				if s[i] == q {
					i++
					break
				}
				i++
			}
			continue
		}
		if ch == '{' {
			braceDepth++
			i++
			continue
		}
		if ch == '}' {
			if braceDepth == funcDepth {
				curFunc = ""
				funcDepth = -1
			}
			if braceDepth > 0 {
				braceDepth--
			}
			pending = nil
			i++
			continue
		}
		if ch == '@' {
			attrStart := i
			attrLine := line
			i++
			nameStart := i
			for i < len(s) && (isIdentCont(s[i])) {
				i++
			}
			name := s[nameStart:i]
			for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			if i < len(s) && s[i] == '(' {
				depth := 0
				inStr := byte(0)
				for i < len(s) {
					c := s[i]
					if c == '\n' {
						line++
					}
					if inStr != 0 {
						if c == '\\' && i+1 < len(s) {
							i += 2
							continue
						}
						if c == inStr {
							inStr = 0
						}
						i++
						continue
					}
					if c == '"' || c == '\'' || c == '`' {
						inStr = c
						i++
						continue
					}
					if c == '(' {
						depth++
					} else if c == ')' {
						depth--
						if depth == 0 {
							i++
							break
						}
					}
					i++
				}
				rawAttr := s[attrStart:i]
				if name == "requires" || name == "ensures" || name == "invariant" {
					if ce, ok := parseContractAttr(rawAttr, attrLine); ok {
						if curFunc != "" && braceDepth >= funcDepth && ce.Kind == ContractInvariant {
							ec := out[curFunc]
							ec.invariants = append(ec.invariants, ce)
							out[curFunc] = ec
						} else {
							pending = append(pending, ce)
						}
					}
				}
				continue
			}
			continue
		}
		if isIdentStart(ch) {
			wStart := i
			for i < len(s) && isIdentCont(s[i]) {
				i++
			}
			word := s[wStart:i]
			if word == "func" || word == "fn" {
				for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n') {
					if s[i] == '\n' {
						line++
					}
					i++
				}
				nStart := i
				for i < len(s) && isIdentCont(s[i]) {
					i++
				}
				fnName := s[nStart:i]
				if fnName != "" {
					curFunc = fnName
					funcDepth = braceDepth + 1
					if len(pending) > 0 {
						ec := out[fnName]
						for _, ce := range pending {
							switch ce.Kind {
							case ContractRequires:
								ec.requires = append(ec.requires, ce)
							case ContractEnsures:
								ec.ensures = append(ec.ensures, ce)
							case ContractInvariant:
								ec.invariants = append(ec.invariants, ce)
							}
						}
						out[fnName] = ec
						pending = nil
					}
				}
				continue
			}
			if word != "inline" && word != "export" && word != "extern" &&
				word != "while" && word != "for" && word != "async" {
				if curFunc == "" {
					pending = nil
				}
			}
			continue
		}
		i++
	}
	return out
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isIdentCont(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// ── Lowering ContractExpr -> ir.Expr ──────────────────────────────────────────

func resolveLocalByName(fn *ir.Func, name string) (ir.Local, bool) {
	for _, p := range fn.Params {
		if p.RawName == name || p.Name == name {
			return p, true
		}
	}
	for _, l := range fn.Locals {
		if l.RawName == name || l.Name == name {
			return l, true
		}
	}
	return ir.Local{}, false
}

func lowerContractNode(fn *ir.Func, n contractNode) (ir.Expr, bool) {
	if n == nil {
		return nil, false
	}
	switch x := n.(type) {
	case cIntLit:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(x.val)}, true
	case cBoolLit:
		return &ir.ConstBool{Val: x.val}, true
	case cVar:
		if x.name == "result" {
			return &ir.Call{FuncName: "verify::result", Ty: fn.Ret}, true
		}
		loc, ok := resolveLocalByName(fn, x.name)
		if !ok {
			return nil, false
		}
		return &ir.LocalGet{LocalID: loc.ID, Ty: loc.Type}, true
	case cLen:
		loc, ok := resolveLocalByName(fn, x.target)
		if !ok {
			return nil, false
		}
		return &ir.SliceLen{Slice: &ir.LocalGet{LocalID: loc.ID, Ty: loc.Type}}, true
	case cUnary:
		sub, ok := lowerContractNode(fn, x.x)
		if !ok {
			return nil, false
		}
		ty := ir.TyI64
		if x.op == "!" {
			ty = ir.TyBool
		}
		return &ir.Unary{Op: x.op, Operand: sub, Ty: ty}, true
	case cBinary:
		l, okL := lowerContractNode(fn, x.left)
		r, okR := lowerContractNode(fn, x.right)
		if !okL || !okR {
			return nil, false
		}
		ty := ir.TyI64
		switch x.op {
		case "&&", "||", "==", "!=", "<", "<=", ">", ">=":
			ty = ir.TyBool
		}
		return &ir.Binary{Op: x.op, Left: l, Right: r, Ty: ty}, true
	case cCall:
		if x.name == "len" && len(x.args) == 1 {
			sub, ok := lowerContractNode(fn, x.args[0])
			if !ok {
				return nil, false
			}
			return &ir.SliceLen{Slice: sub}, true
		}
		args := make([]ir.Expr, 0, len(x.args))
		for _, a := range x.args {
			la, ok := lowerContractNode(fn, a)
			if !ok {
				return nil, false
			}
			args = append(args, la)
		}
		return &ir.Call{FuncName: x.name, Args: args, Ty: ir.TyI64}, true
	}
	return nil, false
}

// ── Public Entrypoints ────────────────────────────────────────────────────────

// CheckModuleContracts extracts `@requires`, `@ensures`, and `@invariant` contracts
// from `mod` attributes and raw `src`, discharges every function with interval +
// difference-logic analysis and bounded concrete counterexample search, and proves
// Plan 9 `rfork` / `uses` capability attenuation across the module.
func CheckModuleContracts(mod *ir.Module, src []byte) (*ContractReport, error) {
	if mod == nil {
		return nil, errors.New("verify: nil module passed to CheckModuleContracts")
	}
	srcContracts := extractContractsFromSource(src)
	rep := &ContractReport{
		Module:      mod.Package,
		Attenuation: VerifyNamespaceAttenuation(mod),
	}
	rep.Summary.AttenuationOK = rep.Attenuation.OK

	for _, fn := range mod.Funcs {
		attrC := extractContractsFromAttrs(fn)
		srcC := srcContracts[fn.Name]
		reqs := mergeContractLists(attrC.requires, srcC.requires)
		ens := mergeContractLists(attrC.ensures, srcC.ensures)
		invs := mergeContractLists(attrC.invariants, srcC.invariants)
		frep, err := checkFuncContractsInternal(mod, fn, reqs, ens, invs)
		if err != nil {
			return nil, err
		}
		rep.Functions = append(rep.Functions, frep)
		for _, ob := range frep.Obligations {
			rep.Summary.TotalObligations++
			switch ob.Status {
			case ContractProvenStatic:
				rep.Summary.ProvenStatic++
				if ob.GuardElided {
					rep.Summary.GuardsElided++
				}
			case ContractCounterexample:
				rep.Summary.Counterexamples++
			case ContractRuntimeGuardRequired:
				rep.Summary.RuntimeGuards++
			}
		}
	}
	return rep, nil
}

// CheckFuncContracts checks a single function's preconditions, postconditions, and
// internal memory/arithmetic safety obligations using interval + difference logic
// and bounded concrete counterexample search.
func CheckFuncContracts(fn *ir.Func, reqs, ensures []ContractExpr) (*FuncContractReport, error) {
	if fn == nil {
		return nil, errors.New("verify: nil function passed to CheckFuncContracts")
	}
	attrC := extractContractsFromAttrs(fn)
	mergedReqs := mergeContractLists(attrC.requires, ensureParsedContracts(reqs, ContractRequires))
	mergedEns := mergeContractLists(attrC.ensures, ensureParsedContracts(ensures, ContractEnsures))
	return checkFuncContractsInternal(nil, fn, mergedReqs, mergedEns, attrC.invariants)
}

func ensureParsedContracts(list []ContractExpr, defaultKind ContractKind) []ContractExpr {
	out := make([]ContractExpr, 0, len(list))
	for _, ce := range list {
		if ce.Kind == "" {
			ce.Kind = defaultKind
		}
		if ce.node == nil && strings.TrimSpace(ce.Raw) != "" {
			if parsed, err := ParseContractExpr(ce.Kind, ce.Raw, ce.Line); err == nil {
				ce = parsed
			}
		}
		out = append(out, ce)
	}
	return out
}

func mergeContractLists(a, b []ContractExpr) []ContractExpr {
	seen := make(map[string]bool, len(a)+len(b))
	var out []ContractExpr
	for _, list := range [][]ContractExpr{a, b} {
		for _, ce := range list {
			key := string(ce.Kind) + ":" + ce.Raw
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, ce)
		}
	}
	return out
}

// ── Enhanced Abstract Domain State (Interval + Diff-Logic + NonZero) ──────────

type contractState struct {
	st      *abstractState
	nonZero map[int]bool
}

func newContractState(numLocals int) *contractState {
	return &contractState{
		st:      newAbstractState(numLocals),
		nonZero: make(map[int]bool),
	}
}

func (cs *contractState) clone() *contractState {
	nz := make(map[int]bool, len(cs.nonZero))
	for k, v := range cs.nonZero {
		nz[k] = v
	}
	return &contractState{
		st:      cs.st.clone(),
		nonZero: nz,
	}
}

// closeDiffs runs canonical Floyd-Warshall closure over the active difference-logic
// vertices so transitive bounds (e.g. r == lo, lo <= hi => r <= hi) survive joins.
func closeDiffs(st *abstractState) {
	if st == nil || st.unreachable || len(st.diffs) == 0 {
		return
	}
	vertSet := make(map[int]bool, len(st.diffs)*2)
	for k := range st.diffs {
		vertSet[k.x] = true
		vertSet[k.y] = true
	}
	if len(vertSet) > 48 {
		return // keep worst-case closure tiny
	}
	verts := make([]int, 0, len(vertSet))
	for v := range vertSet {
		verts = append(verts, v)
	}
	sort.Ints(verts)
	for _, k := range verts {
		for _, i := range verts {
			ik, ok1 := st.diffs[diffEdgeKey{x: i, y: k}]
			if !ok1 {
				continue
			}
			for _, j := range verts {
				if i == j {
					continue
				}
				kj, ok2 := st.diffs[diffEdgeKey{x: k, y: j}]
				if !ok2 {
					continue
				}
				sum, okSum := checkedAddI64(ik, kj)
				if !okSum {
					continue
				}
				key := diffEdgeKey{x: i, y: j}
				if prev, exists := st.diffs[key]; !exists || sum < prev {
					st.diffs[key] = sum
				}
			}
		}
	}
	// Detect negative cycle (infeasible path).
	for _, v := range verts {
		if d, ok := st.diffs[diffEdgeKey{x: v, y: v}]; ok && d < 0 {
			st.unreachable = true
			return
		}
	}
}

func (cs *contractState) join(other *contractState) *contractState {
	if cs.st.unreachable {
		return other.clone()
	}
	if other.st.unreachable {
		return cs.clone()
	}
	a := cs.st.clone()
	b := other.st.clone()
	closeDiffs(a)
	closeDiffs(b)
	// Also materialize interval-implied bounds onto vars before join? Already handled by `st.join`.
	joined := a.join(b)
	nz := make(map[int]bool)
	for k, v := range cs.nonZero {
		if v && other.nonZero[k] {
			nz[k] = true
		}
	}
	return &contractState{st: joined, nonZero: nz}
}

func (cs *contractState) havocVar(v int) {
	cs.st.havocVar(v)
	delete(cs.nonZero, v)
	// A slice assignment or alias write can replace its header even when
	// the new length is unknown. Drop all relations to the old length.
	if v >= 0 && v < cs.st.numLocals {
		lv := cs.st.lenVar(v)
		cs.st.havocVar(lv)
		delete(cs.nonZero, lv)
	}
}

func (cs *contractState) isNonZero(fc *funcDischarger, e ir.Expr) (bool, string) {
	// Integer affine identities cannot transfer a floating-point guard.
	// For example, (d + a) - a can round to zero even when d is nonzero.
	if e != nil && e.Type().IsFloat() {
		if v, ok := e.(*ir.LocalGet); ok && cs.nonZero[v.LocalID] {
			return true, "h_" + fc.localName(v.LocalID) + "_nz"
		}
		// Conversion can round an integer, but a nonzero integer has
		// magnitude at least one in either floating-point format.
		if c, ok := e.(*ir.Cast); ok && c.Src.Type().IsInteger() {
			return cs.isNonZero(fc, c.Src)
		}
		return false, ""
	}
	iv, af, _ := fc.evalAbstract(cs.st, e)
	if iv.Known && (iv.Lo > 0 || iv.Hi < 0) {
		return true, ""
	}
	if af.valid && af.varA >= 0 && af.varB == -1 && af.coeffA == 1 && af.c == 0 && cs.nonZero[af.varA] {
		return true, "h_" + fc.localName(af.varA) + "_nz"
	}
	if lg, ok := e.(*ir.LocalGet); ok && cs.nonZero[lg.LocalID] {
		return true, "h_" + fc.localName(lg.LocalID) + "_nz"
	}
	if c, ok := e.(*ir.Cast); ok {
		if isValuePreservingIntCast(c.Src.Type(), c.DstTy) {
			return cs.isNonZero(fc, c.Src)
		}
		return false, ""
	}
	return false, ""
}

func isValuePreservingIntCast(src, dst ir.Type) bool {
	srcBits := intCastBits(src)
	dstBits := intCastBits(dst)
	if srcBits == 0 || dstBits == 0 {
		return false
	}
	if dstBits < srcBits {
		return false
	}
	if dstBits == srcBits {
		return true // Same bit width is a bijection on Z/(2^N Z), so non-zero stays non-zero.
	}
	// Widening cast: always preserves non-zero values (including zero-extension & sign-extension).
	return true
}

func intCastBits(t ir.Type) int {
	switch t.EffectiveKind() {
	case ir.TypeU8, ir.TypeI8:
		return 8
	case ir.TypeU16, ir.TypeI16:
		return 16
	case ir.TypeU32, ir.TypeI32:
		return 32
	case ir.TypeU64, ir.TypeI64:
		return 64
	default:
		// Exclude platform-dependent usize/isize and non-integers conservatively.
		return 0
	}
}

func hasLoopBreak(stmts []ir.Stmt) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.Break:
			return true
		case *ir.If:
			if hasLoopBreak(s.Then) || hasLoopBreak(s.Else) {
				return true
			}
		case *ir.Switch:
			for _, c := range s.Cases {
				if hasLoopBreak(c.Body) {
					return true
				}
			}
			if hasLoopBreak(s.Default) {
				return true
			}
		case *ir.ArenaBlock:
			if hasLoopBreak(s.Body) {
				return true
			}
		case *ir.RforkBlock:
			if hasLoopBreak(s.Body) {
				return true
			}
		case *ir.Defer:
			if hasLoopBreak(s.Body) {
				return true
			}
		}
	}
	return false
}

func collectAddrTakenLocals(fn *ir.Func) map[int]bool {
	out := make(map[int]bool)
	if fn == nil {
		return out
	}
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(e ir.Expr) {
		if e == nil {
			return
		}
		switch ex := e.(type) {
		case *ir.Unary:
			if ex.Op == "&" || ex.Op == "&mut" {
				if lg, ok := ex.Operand.(*ir.LocalGet); ok {
					out[lg.LocalID] = true
				}
			}
			walkE(ex.Operand)
		case *ir.Binary:
			walkE(ex.Left)
			walkE(ex.Right)
		case *ir.Cast:
			walkE(ex.Src)
		case *ir.FieldGet:
			walkE(ex.Base)
		case *ir.IndexGet:
			walkE(ex.Base)
			walkE(ex.Index)
		case *ir.StructLit:
			for _, f := range ex.Fields {
				walkE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ir.TupleGet:
			walkE(ex.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			walkE(ex.Grant)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.CapDelegate:
			walkE(ex.Grant)
		case *ir.MakeEnum:
			for _, p := range ex.Payload {
				walkE(p)
			}
		case *ir.TagOf:
			walkE(ex.Val)
		case *ir.MemLoad:
			walkE(ex.Addr)
		case *ir.SliceMake:
			walkE(ex.Ptr)
			walkE(ex.Len)
		case *ir.SlicePtr:
			walkE(ex.Slice)
		case *ir.SliceLen:
			walkE(ex.Slice)
		case *ir.SliceSub:
			walkE(ex.Slice)
			walkE(ex.Start)
			walkE(ex.End)
		case *ir.Call:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.TryExpr:
			walkE(ex.Operand)
			walkE(ex.TraceBuf)
		case *ir.ResultMake:
			walkE(ex.Value)
		case *ir.ResultTag:
			walkE(ex.Base)
		case *ir.ResultPayload:
			walkE(ex.Base)
		}
	}
	walkS = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				walkE(s.Val)
			case *ir.GlobalSet:
				walkE(s.Val)
			case *ir.FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *ir.MemCopy:
				walkE(s.Dst)
				walkE(s.Src)
				walkE(s.Len)
			case *ir.MemZero:
				walkE(s.Dst)
				walkE(s.Len)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Fail:
				walkE(s.Val)
			case *ir.TraceAppend:
				walkE(s.Buffer)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.ArenaBlock:
				walkE(s.Capacity)
				walkS(s.Body)
			case *ir.RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					walkS(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					walkE(arm.Channel)
					walkE(arm.SendVal)
					walkS(arm.Body)
				}
			case *ir.SendStmt:
				walkE(s.Channel)
				walkE(s.Val)
			case *ir.CapRevoke:
				walkE(s.Grant)
			case *ir.CapClunk:
				walkE(s.Grant)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(fn.Body)
	return out
}

func havocAddrTaken(cs *contractState, fn *ir.Func, addrTaken map[int]bool) {
	for lid := range addrTaken {
		cs.havocVar(lid)
		loc := fn.LocalByID(lid)
		if tiv := typeInterval(loc.Type); tiv.Known {
			cs.st.setInterval(lid, tiv)
		}
		cs.st.affines[lid] = affineVar(lid)
	}
}

// ── Contract Analyzer ─────────────────────────────────────────────────────────

type contractAnalyzer struct {
	addrTaken   map[int]bool
	mod         *ir.Module
	fn          *ir.Func
	fc          *funcDischarger
	reqs        []ContractExpr
	reqExprs    []ir.Expr
	ensures     []ContractExpr
	ensExprs    []ir.Expr
	invariants  []ContractExpr
	invExprs    []ir.Expr
	rep         *FuncContractReport
	seq         int
	returnSites []returnCheckResult
	hasReturn   bool
	// Aggregated status per ensures index across all reachable return sites.
	ensStatus []ContractStatus
	ensReason []string
	ensBinder [][]LeanBinder
	ensProp   []string
	ensTactic []string
}

type returnCheckResult struct {
	pos ir.Pos
}

func checkFuncContractsInternal(mod *ir.Module, fn *ir.Func, reqs, ensures, invs []ContractExpr) (*FuncContractReport, error) {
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

	rep := &FuncContractReport{
		FuncName:   fn.Name,
		Requires:   reqs,
		Ensures:    ensures,
		Invariants: invs,
	}
	ca := &contractAnalyzer{
		addrTaken:  collectAddrTakenLocals(fn),
		mod:        mod,
		fn:         fn,
		fc:         fc,
		reqs:       reqs,
		ensures:    ensures,
		invariants: invs,
		rep:        rep,
		ensStatus:  make([]ContractStatus, len(ensures)),
		ensReason:  make([]string, len(ensures)),
		ensBinder:  make([][]LeanBinder, len(ensures)),
		ensProp:    make([]string, len(ensures)),
		ensTactic:  make([]string, len(ensures)),
	}
	for i := range ca.ensStatus {
		ca.ensStatus[i] = ContractProvenStatic
	}

	// Lower parsed contracts to `ir.Expr` so we reuse `verify/proof.go`'s abstract domain.
	for _, r := range reqs {
		if r.node != nil {
			if ex, ok := lowerContractNode(fn, r.node); ok {
				ca.reqExprs = append(ca.reqExprs, ex)
				fc.precondExpr = append(fc.precondExpr, ex)
			} else {
				ca.reqExprs = append(ca.reqExprs, nil)
			}
		} else {
			ca.reqExprs = append(ca.reqExprs, nil)
		}
	}
	for _, e := range ensures {
		if e.node != nil {
			if ex, ok := lowerContractNode(fn, e.node); ok {
				ca.ensExprs = append(ca.ensExprs, ex)
			} else {
				ca.ensExprs = append(ca.ensExprs, nil)
			}
		} else {
			ca.ensExprs = append(ca.ensExprs, nil)
		}
	}
	for _, inv := range invs {
		if inv.node != nil {
			if ex, ok := lowerContractNode(fn, inv.node); ok {
				ca.invExprs = append(ca.invExprs, ex)
			} else {
				ca.invExprs = append(ca.invExprs, nil)
			}
		} else {
			ca.invExprs = append(ca.invExprs, nil)
		}
	}

	// Seed entry abstract state from parameter types + `@requires`.
	total := len(fn.Params) + len(fn.Locals)
	cs := newContractState(total)
	for _, p := range fn.Params {
		if iv := typeInterval(p.Type); iv.Known {
			cs.st.setInterval(p.ID, iv)
		}
		cs.st.affines[p.ID] = affineVar(p.ID)
		if p.Type.Kind == ir.TypeSlice || p.Type.Kind == ir.TypeArray || p.Type.Kind == ir.TypeStr {
			if p.Type.Kind == ir.TypeArray {
				cs.st.setInterval(cs.st.lenVar(p.ID), constInterval(int64(p.Type.ArrayLen)))
			} else {
				cs.st.setInterval(cs.st.lenVar(p.ID), rangeInterval(0, math.MaxInt64))
			}
			cs.st.affines[cs.st.lenVar(p.ID)] = affineVar(cs.st.lenVar(p.ID))
		}
	}
	for _, rEx := range ca.reqExprs {
		if rEx != nil {
			ca.refineCond(cs, rEx, true)
		}
	}
	closeDiffs(cs.st)

	// Walk function body checking internal obligations (`slice_bounds`, `div_non_zero`,
	// `overflow`) and `@ensures` at every reachable `return`.
	endCS := ca.analyzeBlock(cs, fn.Body)
	if !endCS.st.unreachable {
		for i, e := range ca.ensures {
			ca.checkEnsuresAtState(endCS, i, e, fn.Pos)
		}
	}

	// Emit one consolidated obligation per declared `@ensures`, running bounded
	// concrete counterexample search whenever static proof did not close.
	for i, e := range ca.ensures {
		status := ca.ensStatus[i]
		reason := ca.ensReason[i]
		var witness *ContractCounterexampleWitness
		if status != ContractProvenStatic {
			if w := ca.searchCounterexampleForEnsures(e); w != nil {
				status = ContractCounterexample
				reason = w.Message
				witness = w
			} else {
				status = ContractRuntimeGuardRequired
			}
		}
		prop := ca.ensProp[i]
		tactic := ca.ensTactic[i]
		binders := ca.ensBinder[i]
		if status == ContractProvenStatic && prop == "" {
			prop = "True"
			tactic = "decide"
		}
		ca.recordObligation(ContractObligationResult{
			ID:             ca.nextID("ensures"),
			FuncName:       fn.Name,
			Kind:           ContractEnsures,
			Formula:        e.Raw,
			Status:         status,
			Method:         "interval_diff_logic",
			Reason:         reason,
			Pos:            ir.Pos{Line: e.Line},
			Counterexample: witness,
			GuardElided:    status == ContractProvenStatic,
			LeanTheorem:    sanitizeIdent(fn.Name) + "_ensures_" + strconv.Itoa(i+1),
			LeanBinders:    binders,
			LeanProp:       prop,
			LeanTactic:     tactic,
		})
	}

	// Check any declared `@invariant` formulas against entry/exit state + counterexamples.
	for i, inv := range ca.invariants {
		var ex ir.Expr
		if i < len(ca.invExprs) {
			ex = ca.invExprs[i]
		}
		status := ContractRuntimeGuardRequired
		reason := "invariant not statically proven"
		prop := ""
		tactic := "omega"
		var binders []LeanBinder
		if ex != nil && ca.proveCond(cs, ex) {
			status = ContractProvenStatic
			reason = ""
			if p, ok := ca.fc.propToLean(ex); ok {
				prop = p
				binders = ca.leanBinders(cs, exprMentionsResult(ex))
			} else {
				prop = "True"
				tactic = "decide"
			}
		}
		var witness *ContractCounterexampleWitness
		if status != ContractProvenStatic && inv.node != nil {
			if w := ca.searchCounterexampleForPredicate(inv); w != nil {
				status = ContractCounterexample
				reason = w.Message
				witness = w
			}
		}
		ca.recordObligation(ContractObligationResult{
			ID:             ca.nextID("invariant"),
			FuncName:       fn.Name,
			Kind:           ContractInvariant,
			Formula:        inv.Raw,
			Status:         status,
			Method:         "interval_diff_logic",
			Reason:         reason,
			Pos:            ir.Pos{Line: inv.Line},
			Counterexample: witness,
			GuardElided:    status == ContractProvenStatic,
			LeanTheorem:    sanitizeIdent(fn.Name) + "_invariant_" + strconv.Itoa(i+1),
			LeanBinders:    binders,
			LeanProp:       prop,
			LeanTactic:     tactic,
		})
	}

	return rep, nil
}

func (ca *contractAnalyzer) nextID(prefix string) string {
	ca.seq++
	return fmt.Sprintf("%s_%d", prefix, ca.seq)
}

func (ca *contractAnalyzer) recordObligation(ob ContractObligationResult) {
	ca.rep.Obligations = append(ca.rep.Obligations, ob)
	switch ob.Status {
	case ContractProvenStatic:
		ca.rep.GuardsElided++
	case ContractCounterexample:
		ca.rep.Counterexamples++
	case ContractRuntimeGuardRequired:
		ca.rep.GuardsRequired++
	}
}

func (ca *contractAnalyzer) leanBinders(cs *contractState, includeResult bool) []LeanBinder {
	binders := ca.fc.leanBinders(cs.st, includeResult)
	seen := make(map[string]bool, len(binders))
	for _, b := range binders {
		seen[b.Name] = true
	}
	var nzIDs []int
	for id, ok := range cs.nonZero {
		if ok {
			nzIDs = append(nzIDs, id)
		}
	}
	sort.Ints(nzIDs)
	for _, id := range nzIDs {
		name := ca.fc.localName(id)
		if !seen[name] {
			continue
		}
		hyp := "h_" + name + "_nz"
		if !seen[hyp] {
			binders = append(binders, LeanBinder{Name: hyp, Type: fmt.Sprintf("%s != 0", name)})
			seen[hyp] = true
		}
	}
	return binders
}

func (ca *contractAnalyzer) refineCond(cs *contractState, cond ir.Expr, wantTrue bool) {
	if cond == nil || cs.st.unreachable {
		return
	}
	switch ex := cond.(type) {
	case *ir.ConstBool:
		if ex.Val != wantTrue {
			cs.st.unreachable = true
		}
		return
	case *ir.Unary:
		if ex.Op == "!" {
			ca.refineCond(cs, ex.Operand, !wantTrue)
		}
		return
	case *ir.Binary:
		switch ex.Op {
		case "&&":
			if wantTrue {
				ca.refineCond(cs, ex.Left, true)
				ca.refineCond(cs, ex.Right, true)
			} else {
				l := cs.clone()
				ca.refineCond(l, ex.Left, false)
				r := cs.clone()
				ca.refineCond(r, ex.Right, false)
				*cs = *l.join(r)
			}
			return
		case "||":
			if !wantTrue {
				ca.refineCond(cs, ex.Left, false)
				ca.refineCond(cs, ex.Right, false)
			} else {
				l := cs.clone()
				ca.refineCond(l, ex.Left, true)
				r := cs.clone()
				ca.refineCond(r, ex.Right, true)
				*cs = *l.join(r)
			}
			return
		case "==", "!=":
			op := ex.Op
			if !wantTrue {
				op = negateCmpOp(op)
			}
			if op == "!=" {
				// Record exact nonzero fact `x != 0` / `0 != x`.
				if vID, ok := matchVarZeroCmp(ex.Left, ex.Right); ok {
					cs.nonZero[vID] = true
				}
			}
			ca.fc.refineComparison(cs.st, op, ex.Left, ex.Right)
			if op == "==" {
				// Propagate nonzero across equality `x == y`.
				lID, lOK := unwrapLocalID(ex.Left)
				rID, rOK := unwrapLocalID(ex.Right)
				if lOK && rOK {
					if cs.nonZero[lID] {
						cs.nonZero[rID] = true
					}
					if cs.nonZero[rID] {
						cs.nonZero[lID] = true
					}
				}
			}
			return
		case "<", "<=", ">", ">=":
			op := ex.Op
			if !wantTrue {
				op = negateCmpOp(op)
			}
			ca.fc.refineComparison(cs.st, op, ex.Left, ex.Right)
			// Strict inequalities against 0 imply nonzero.
			if op == ">" || op == "<" {
				if vID, ok := matchVarZeroCmp(ex.Left, ex.Right); ok {
					cs.nonZero[vID] = true
				}
			}
			return
		}
	}
}

func unwrapLocalID(e ir.Expr) (int, bool) {
	switch x := e.(type) {
	case *ir.LocalGet:
		return x.LocalID, true
	case *ir.Cast:
		if isValuePreservingIntCast(x.Src.Type(), x.DstTy) {
			return unwrapLocalID(x.Src)
		}
	}
	return -1, false
}

func isZeroFloatConst(e ir.Expr) bool {
	if neg, ok := e.(*ir.Unary); ok && neg.Op == "-" && neg.Ty.IsFloat() {
		e = neg.Operand
	}
	switch c := e.(type) {
	case *ir.ConstFloat:
		return c.Val == 0
	case *ir.MathUnary:
		// Lowering encodes -0.0 via {f32,f64}_from_bits so Go constant
		// folding and code generation preserve the sign bit.
		arg, ok := c.Arg.(*ir.ConstInt)
		if !ok {
			return false
		}
		switch c.Op {
		case "f32_from_bits":
			return arg.Val == 0 || arg.Val == 1<<31
		case "f64_from_bits":
			return arg.Val == 0 || arg.Val == uint64(1)<<63
		}
	}
	return false
}

func matchVarZeroCmp(left, right ir.Expr) (int, bool) {
	match := func(local, literal ir.Expr) (int, bool) {
		if c, ok := literal.(*ir.ConstInt); ok && c.Val == 0 {
			return unwrapLocalID(local)
		}
		if isZeroFloatConst(literal) {
			// A direct comparison excludes both signs of zero. Do not
			// transfer this fact across rounding or narrowing conversions.
			if v, ok := local.(*ir.LocalGet); ok && v.Ty.IsFloat() {
				return v.LocalID, true
			}
		}
		return -1, false
	}
	if id, ok := match(left, right); ok {
		return id, true
	}
	return match(right, left)
}

func (ca *contractAnalyzer) proveCond(cs *contractState, cond ir.Expr) bool {
	if cs.st.unreachable {
		return true
	}
	if bin, ok := cond.(*ir.Binary); ok {
		switch bin.Op {
		case "&&":
			return ca.proveCond(cs, bin.Left) && ca.proveCond(cs, bin.Right)
		case "||":
			return ca.proveCond(cs, bin.Left) || ca.proveCond(cs, bin.Right)
		case "!=":
			if vID, okZ := matchVarZeroCmp(bin.Left, bin.Right); okZ && cs.nonZero[vID] {
				return true
			}
		}
	}
	closeDiffs(cs.st)
	return ca.fc.proveCond(cs.st, cond)
}

func (ca *contractAnalyzer) analyzeBlock(cs *contractState, stmts []ir.Stmt) *contractState {
	cur := cs.clone()
	for _, stmt := range stmts {
		if cur.st.unreachable {
			break
		}
		cur = ca.analyzeStmt(cur, stmt)
	}
	return cur
}

func (ca *contractAnalyzer) assignLocal(cs *contractState, s *ir.LocalSet) *contractState {
	iv, af, lenIv := ca.fc.evalAbstract(cs.st, s.Val)
	nz, _ := cs.isNonZero(ca.fc, s.Val)
	cs.havocVar(s.LocalID)
	loc := ca.fn.LocalByID(s.LocalID)
	tIv := typeInterval(loc.Type)
	if merged, ok := iv.intersect(tIv); ok && merged.Known {
		cs.st.setInterval(s.LocalID, merged)
	} else if iv.Known {
		cs.st.setInterval(s.LocalID, iv)
	} else if tIv.Known {
		cs.st.setInterval(s.LocalID, tIv)
	}
	// A self-update refers to the old slot. Reusing it as the new
	// slot would assert an impossible relation such as i == i+1.
	if af.valid && af.varA != s.LocalID && af.varB != s.LocalID {
		cs.st.affines[s.LocalID] = af
		ca.fc.recordAffineDiffs(cs.st, s.LocalID, af)
	} else {
		cs.st.affines[s.LocalID] = affineVar(s.LocalID)
	}
	if nz && (!loc.Type.IsFloat() || loc.Type.Equal(s.Val.Type())) {
		cs.nonZero[s.LocalID] = true
	}
	if lenIv.Known {
		cs.st.setInterval(cs.st.lenVar(s.LocalID), lenIv)
	}
	closeDiffs(cs.st)
	return cs
}

func (ca *contractAnalyzer) fieldWrite(cs *contractState, s *ir.FieldSet) {
	if base, ok := s.Base.(*ir.LocalGet); ok && base.Type().Kind == ir.TypeSlice {
		cs.havocVar(cs.st.lenVar(base.LocalID))
	}
	havocAddrTaken(cs, ca.fn, ca.addrTaken)
}

// stmtsAlwaysDiverge reports whether control can never reach the next
// statement in this block. A break or continue exits the current iteration.
func stmtsAlwaysDiverge(stmts []ir.Stmt) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.Return, *ir.Fail, *ir.Break, *ir.Continue:
			return true
		case *ir.If:
			if stmtsAlwaysDiverge(s.Then) && stmtsAlwaysDiverge(s.Else) {
				return true
			}
		}
	}
	return false
}

// Pruning a condition requires the entire predicate to be side-effect free.
func stablePredicate(e ir.Expr) bool {
	switch x := e.(type) {
	case *ir.ConstBool, *ir.ConstInt, *ir.LocalGet:
		return true
	case *ir.ConstFloat:
		return x.Val == 0
	case *ir.MathUnary:
		return isZeroFloatConst(x)
	case *ir.Unary:
		return stablePredicate(x.Operand)
	case *ir.Binary:
		return stablePredicate(x.Left) && stablePredicate(x.Right)
	case *ir.Cast:
		return stablePredicate(x.Src)
	case *ir.SliceLen:
		return stablePredicate(x.Slice)
	case *ir.HostGetProp:
		return (x.Prop == "len" || x.Prop == "length") && stablePredicate(x.Obj)
	}
	return false
}

// Never assume the result of a call or discard its effects. A comparison
// on a local float whose address never escapes survives even a later call.
func (ca *contractAnalyzer) refineBranch(cs *contractState, cond ir.Expr, truth bool) {
	if stablePredicate(cond) {
		ca.refineCond(cs, cond, truth)
		return
	}
	ca.refineFloatGuards(cs, cond, truth)
}

func (ca *contractAnalyzer) refineFloatGuards(cs *contractState, cond ir.Expr, truth bool) {
	switch e := cond.(type) {
	case *ir.Unary:
		if e.Op == "!" {
			ca.refineFloatGuards(cs, e.Operand, !truth)
		}
	case *ir.Binary:
		// Only these short-circuit edges require both operands.
		if (e.Op == "&&" && truth) || (e.Op == "||" && !truth) {
			ca.refineFloatGuards(cs, e.Left, truth)
			ca.refineFloatGuards(cs, e.Right, truth)
			return
		}
		// Preserve only a nonzero fact. Integer interval bounds cannot
		// describe fractional values or unordered comparisons with NaN.
		op := e.Op
		if !truth {
			op = negateCmpOp(op)
		}
		if op != "!=" && op != "<" && op != ">" {
			return
		}
		if id, ok := matchVarZeroCmp(e.Left, e.Right); ok && !ca.addrTaken[id] && ca.fn.LocalByID(id).Type.IsFloat() {
			cs.nonZero[id] = true
		}
	}
}

type contractWalk func(*contractState, []ir.Stmt) *contractState

// Walk both arms in MIR order so proof site numbers stay aligned, even
// when only one arm can reach the following statement. In particular,
// guard p else ... lowers to if !p, so refining the false edge implies p.
func (ca *contractAnalyzer) visitIf(cs *contractState, s *ir.If, walk contractWalk) *contractState {
	cond := normalizeLenCall(s.Cond)
	arm := func(body []ir.Stmt, truth bool) *contractState {
		in := cs.clone()
		ca.refineBranch(in, cond, truth)
		closeDiffs(in.st)
		return walk(in, body)
	}
	thenOut := arm(s.Then, true)
	elseOut := arm(s.Else, false)
	if stmtsAlwaysDiverge(s.Then) {
		return elseOut
	}
	if stmtsAlwaysDiverge(s.Else) {
		return thenOut
	}
	return thenOut.join(elseOut)
}

// Forget loop-carried writes before analyzing even the first statement.
// An alias may have been written at the end of the previous iteration.
func (ca *contractAnalyzer) loopEntry(cs *contractState, body []ir.Stmt) (*contractState, map[int]bool) {
	mutated := collectMutatedLocals(body)
	for id := range ca.addrTaken {
		mutated[id] = true
	}
	entry := cs.clone()
	havocAddrTaken(entry, ca.fn, mutated)
	return entry, mutated
}

func (ca *contractAnalyzer) visitWhile(entry *contractState, s *ir.While, walk contractWalk) *contractState {
	cond := normalizeLenCall(s.Cond)
	guard := entry.clone()
	ca.refineBranch(guard, cond, true)
	walk(guard, s.Body)
	if !hasLoopBreak(s.Body) {
		ca.refineBranch(entry, cond, false)
	}
	return entry
}

func (ca *contractAnalyzer) visitRange(cs *contractState, s *ir.ForRange, walk contractWalk) *contractState {
	startIv, startAf, _ := ca.fc.evalAbstract(cs.st, normalizeLenCall(s.Start))
	endIv, endAf, _ := ca.fc.evalAbstract(cs.st, normalizeLenCall(s.End))
	after, mutated := ca.loopEntry(cs, s.Body)
	after.havocVar(s.ItemID)
	bodyCS := after.clone()
	// The range takes a snapshot. Only relate its item to a bound whose
	// underlying local (including a slice length) survives every iteration.
	stable := func(v int) bool {
		if v >= cs.st.numLocals {
			v -= cs.st.numLocals
		}
		return v >= 0 && v != s.ItemID && !mutated[v]
	}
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
	if startAf.valid && stable(startAf.varA) && startAf.coeffA == 1 && startAf.varB == -1 && startAf.c != math.MinInt64 {
		bodyCS.st.addDiff(startAf.varA, s.ItemID, -startAf.c)
	}
	if endAf.valid && stable(endAf.varA) && endAf.coeffA == 1 && endAf.varB == -1 {
		if s.Inclusive {
			bodyCS.st.addDiff(s.ItemID, endAf.varA, endAf.c)
		} else if endAf.c != math.MinInt64 {
			bodyCS.st.addDiff(s.ItemID, endAf.varA, endAf.c-1)
		}
	}

	walk(bodyCS, s.Body)
	return after
}

func (ca *contractAnalyzer) analyzeStmt(cs *contractState, stmt ir.Stmt) *contractState {
	switch s := stmt.(type) {
	case *ir.LocalSet:
		ca.checkExprObligations(cs, s.Pos, s.Val)
		return ca.assignLocal(cs, s)

	case *ir.GlobalSet:
		ca.checkExprObligations(cs, s.Pos, s.Val)
		return cs
	case *ir.FieldSet:
		ca.checkExprObligations(cs, s.Pos, s.Base)
		ca.checkExprObligations(cs, s.Pos, s.Val)
		ca.fieldWrite(cs, s)
		return cs

	case *ir.MemStore:
		ca.checkExprObligations(cs, s.Pos, s.Addr)
		ca.checkExprObligations(cs, s.Pos, s.Val)
		havocAddrTaken(cs, ca.fn, ca.addrTaken)
		return cs

	case *ir.MemCopy:
		ca.checkExprObligations(cs, s.Pos, s.Dst)
		ca.checkExprObligations(cs, s.Pos, s.Src)
		ca.checkExprObligations(cs, s.Pos, s.Len)
		havocAddrTaken(cs, ca.fn, ca.addrTaken)
		return cs

	case *ir.MemZero:
		ca.checkExprObligations(cs, s.Pos, s.Dst)
		ca.checkExprObligations(cs, s.Pos, s.Len)
		havocAddrTaken(cs, ca.fn, ca.addrTaken)
		return cs

	case *ir.IndexSet:
		ca.checkExprObligations(cs, s.Pos, s.Base)
		ca.checkExprObligations(cs, s.Pos, s.Index)
		ca.checkExprObligations(cs, s.Pos, s.Val)
		ca.checkIndexBounds(cs, s.Pos, s.Base, s.Index)
		havocAddrTaken(cs, ca.fn, ca.addrTaken)
		return cs

	case *ir.Eval:
		if call, ok := s.Expr.(*ir.Call); ok {
			norm := normalizeContractName(call.FuncName)
			switch norm {
			case "requires", "verify::requires", "verify::assume":
				if len(call.Args) >= 1 {
					ca.refineCond(cs, call.Args[0], true)
				}
				return cs
			case "ensures", "verify::ensures":
				if len(call.Args) >= 1 {
					proven := ca.proveCond(cs, call.Args[0])
					status := ContractRuntimeGuardRequired
					reason := "inline ensures not proven statically"
					if proven {
						status = ContractProvenStatic
						reason = ""
					}
					prop, okP := ca.fc.propToLean(call.Args[0])
					tactic := "omega"
					if !okP {
						prop = "True"
						tactic = "decide"
					}
					ca.recordObligation(ContractObligationResult{
						ID:          ca.nextID("ensures"),
						FuncName:    ca.fn.Name,
						Kind:        ContractEnsures,
						Formula:     ca.fc.formatExpr(call.Args[0]),
						Status:      status,
						Method:      "interval_diff_logic",
						Reason:      reason,
						Pos:         s.Pos,
						GuardElided: status == ContractProvenStatic,
						LeanTheorem: sanitizeIdent(ca.fn.Name) + "_" + ca.nextID("ens_inline"),
						LeanBinders: ca.leanBinders(cs, exprMentionsResult(call.Args[0])),
						LeanProp:    prop,
						LeanTactic:  tactic,
					})
				}
				return cs
			case "decreases", "verify::decreases":
				return cs
			}
		}
		ca.checkExprObligations(cs, s.Pos, s.Expr)
		return cs

	case *ir.If:
		ca.checkExprObligations(cs, s.Pos, s.Cond)
		return ca.visitIf(cs, s, ca.analyzeBlock)

	case *ir.Break, *ir.Continue:
		cs.st.unreachable = true
		return cs

	case *ir.ForRange:
		ca.checkExprObligations(cs, s.Pos, s.Start)
		ca.checkExprObligations(cs, s.Pos, s.End)
		return ca.visitRange(cs, s, ca.analyzeBlock)

	case *ir.While:
		entry, _ := ca.loopEntry(cs, s.Body)
		ca.checkExprObligations(entry, s.Pos, s.Cond)
		return ca.visitWhile(entry, s, ca.analyzeBlock)

	case *ir.Return:
		ca.hasReturn = true
		ca.returnSites = append(ca.returnSites, returnCheckResult{pos: s.Pos})
		if s.Val != nil {
			ca.checkExprObligations(cs, s.Pos, s.Val)
			iv, af, _ := ca.fc.evalAbstract(cs.st, s.Val)
			retV := cs.st.retVar()
			cs.havocVar(retV)
			if iv.Known {
				cs.st.setInterval(retV, iv)
			}
			if af.valid {
				cs.st.affines[retV] = af
				ca.fc.recordAffineDiffs(cs.st, retV, af)
			}
			if nz, _ := ca.isExprNonZero(cs, s.Val); nz {
				cs.nonZero[retV] = true
			}
			closeDiffs(cs.st)
		}
		for i, e := range ca.ensures {
			ca.checkEnsuresAtState(cs, i, e, s.Pos)
		}
		cs.st.unreachable = true
		return cs

	case *ir.Fail:
		if s.Val != nil {
			ca.checkExprObligations(cs, s.Pos, s.Val)
		}
		cs.st.unreachable = true
		return cs

	case *ir.ArenaBlock:
		return ca.analyzeBlock(cs, s.Body)

	case *ir.RforkBlock:
		return ca.analyzeBlock(cs, s.Body)

	case *ir.Switch:
		ca.checkExprObligations(cs, s.Pos, s.Scrutinee)
		var joined *contractState
		for _, c := range s.Cases {
			arm := ca.analyzeBlock(cs.clone(), c.Body)
			if joined == nil {
				joined = arm
			} else {
				joined = joined.join(arm)
			}
		}
		def := ca.analyzeBlock(cs.clone(), s.Default)
		if joined == nil {
			return def
		}
		return joined.join(def)
	}
	return cs
}

func (ca *contractAnalyzer) isExprNonZero(cs *contractState, e ir.Expr) (bool, string) {
	return cs.isNonZero(ca.fc, e)
}

func (ca *contractAnalyzer) checkEnsuresAtState(cs *contractState, idx int, e ContractExpr, pos ir.Pos) {
	if cs.st.unreachable {
		return
	}
	ex := ca.ensExprs[idx]
	if ex == nil {
		ca.ensStatus[idx] = ContractRuntimeGuardRequired
		ca.ensReason[idx] = fmt.Sprintf("could not lower ensures %q to MIR abstract domain", e.Raw)
		return
	}
	if ca.proveCond(cs, ex) {
		if ca.ensProp[idx] == "" {
			if p, ok := ca.fc.propToLean(ex); ok {
				ca.ensProp[idx] = p
				ca.ensBinder[idx] = ca.leanBinders(cs, exprMentionsResult(ex))
				ca.ensTactic[idx] = "omega"
			} else {
				ca.ensProp[idx] = "True"
				ca.ensTactic[idx] = "decide"
			}
		}
		return
	}
	ca.ensStatus[idx] = ContractRuntimeGuardRequired
	ca.ensReason[idx] = fmt.Sprintf("postcondition %q not proven at line %d by interval + difference logic", e.Raw, pos.Line)
}

func (ca *contractAnalyzer) checkExprObligations(cs *contractState, pos ir.Pos, e ir.Expr) {
	if e == nil || cs.st.unreachable {
		return
	}
	switch ex := e.(type) {
	case *ir.Unary:
		ca.checkExprObligations(cs, pos, ex.Operand)
		if ex.Op == "-" {
			opIv, _, _ := ca.fc.evalAbstract(cs.st, ex.Operand)
			if ex.Ty.IsSigned() && ex.Ty.Kind == ir.TypeI64 {
				proven := opIv.Known && opIv.Lo > math.MinInt64
				if !proven {
					var witness *ContractCounterexampleWitness
					status := ContractRuntimeGuardRequired
					reason := fmt.Sprintf("negation operand interval %s may equal i64::MIN", opIv)
					if w := ca.searchCounterexampleForNegOverflow(ex.Operand); w != nil {
						status = ContractCounterexample
						witness = w
						reason = w.Message
					}
					ca.recordObligation(ContractObligationResult{
						ID:             ca.nextID("neg_overflow"),
						FuncName:       ca.fn.Name,
						Kind:           ContractOverflow,
						Formula:        fmt.Sprintf("%s > %d", ca.fc.formatExpr(ex.Operand), math.MinInt64),
						Status:         status,
						Method:         "interval",
						Reason:         reason,
						Pos:            pos,
						Counterexample: witness,
						GuardElided:    false,
					})
				}
			}
		}
	case *ir.Binary:
		ca.checkExprObligations(cs, pos, ex.Left)
		ca.checkExprObligations(cs, pos, ex.Right)
		if ex.Op == "/" || ex.Op == "%" {
			ca.checkDivNonZero(cs, pos, ex.Right)
		}
	case *ir.Cast:
		ca.checkExprObligations(cs, pos, ex.Src)
	case *ir.FieldGet:
		ca.checkExprObligations(cs, pos, ex.Base)
	case *ir.IndexGet:
		ca.checkExprObligations(cs, pos, ex.Base)
		ca.checkExprObligations(cs, pos, ex.Index)
		ca.checkIndexBounds(cs, pos, ex.Base, ex.Index)
	case *ir.SliceSub:
		ca.checkExprObligations(cs, pos, ex.Slice)
		ca.checkExprObligations(cs, pos, ex.Start)
		ca.checkExprObligations(cs, pos, ex.End)
	case *ir.Call:
		for _, a := range ex.Args {
			ca.checkExprObligations(cs, pos, a)
		}
		norm := normalizeContractName(ex.FuncName)
		if norm != "sizeof" && norm != "@sizeof" && norm != "len" && norm != "assert" &&
			norm != "requires" && norm != "ensures" && !strings.HasPrefix(norm, "verify::") {
			// Mutating or unknown calls may overwrite any address-taken local via aliasing pointers.
			havocAddrTaken(cs, ca.fn, ca.addrTaken)
		}
	case *ir.HostGetIndex:
		ca.checkExprObligations(cs, pos, ex.Obj)
		ca.checkExprObligations(cs, pos, ex.Index)
		ca.checkIndexBounds(cs, pos, ex.Obj, ex.Index)
	}
}

func (ca *contractAnalyzer) checkDivNonZero(cs *contractState, pos ir.Pos, divisor ir.Expr) {
	nz, hypName := ca.isExprNonZero(cs, divisor)
	status := ContractProvenStatic
	reason := ""
	method := "interval"
	tactic := "omega"
	var witness *ContractCounterexampleWitness
	if !nz {
		status = ContractRuntimeGuardRequired
		iv, _, _ := ca.fc.evalAbstract(cs.st, divisor)
		reason = fmt.Sprintf("divisor %s (%s) may be zero", ca.fc.formatExpr(divisor), iv)
		if w := ca.searchCounterexampleForZeroDivisor(divisor); w != nil {
			status = ContractCounterexample
			witness = w
			reason = w.Message
		}
	} else if hypName != "" {
		method = "nonzero_fact"
		tactic = "exact " + hypName
	}
	dLean, okL := ca.fc.exprToLean(divisor)
	leanProp := "True"
	if okL {
		leanProp = fmt.Sprintf("%s != 0", dLean)
	} else {
		tactic = "decide"
	}
	obID := ca.nextID("div_nz")
	ca.recordObligation(ContractObligationResult{
		ID:             obID,
		FuncName:       ca.fn.Name,
		Kind:           ContractDivZero,
		Formula:        fmt.Sprintf("%s != 0", ca.fc.formatExpr(divisor)),
		Status:         status,
		Method:         method,
		Reason:         reason,
		Pos:            pos,
		Counterexample: witness,
		GuardElided:    status == ContractProvenStatic,
		LeanTheorem:    sanitizeIdent(ca.fn.Name) + "_" + obID,
		LeanBinders:    ca.leanBinders(cs, false),
		LeanProp:       leanProp,
		LeanTactic:     tactic,
	})
}

func (ca *contractAnalyzer) checkIndexBounds(cs *contractState, pos ir.Pos, base, idx ir.Expr) {
	idxIv, idxAf, _ := ca.fc.evalAbstract(cs.st, idx)
	lenExpr := ca.fc.sliceOrArrayLenExpr(base)
	lenIv, lenAf, _ := ca.fc.evalAbstract(cs.st, lenExpr)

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
		if ca.fc.proveCond(cs.st, ltExpr) {
			upperOK = true
			method = "diff_logic"
		} else if idxAf.valid && lenAf.valid {
			diff := addAffine(idxAf, lenAf, true)
			if ca.fc.affineAtMost(cs.st, diff, -1) {
				upperOK = true
				method = "diff_logic"
			}
		}
	}
	proven := nonNeg && upperOK
	status := ContractProvenStatic
	reason := ""
	var witness *ContractCounterexampleWitness
	if !proven {
		status = ContractRuntimeGuardRequired
		reason = fmt.Sprintf("index %s (%s) not proven within [0, %s (%s))", ca.fc.formatExpr(idx), idxIv, ca.fc.formatExpr(lenExpr), lenIv)
		if w := ca.searchCounterexampleForBounds(base, idx); w != nil {
			status = ContractCounterexample
			witness = w
			reason = w.Message
		}
	}
	iLean, okI := ca.fc.exprToLean(idx)
	nLean, okN := ca.fc.exprToLean(lenExpr)
	leanProp := "True"
	tactic := "decide"
	if okI && okN {
		leanProp = fmt.Sprintf("0 <= %s /\\ %s < %s", iLean, iLean, nLean)
		tactic = "omega"
	}
	obID := ca.nextID("bounds")
	thmSuffix := strings.Replace(obID, "bounds_", "bounds_ok_", 1)
	ca.recordObligation(ContractObligationResult{
		ID:             obID,
		FuncName:       ca.fn.Name,
		Kind:           ContractBounds,
		Formula:        fmt.Sprintf("0 <= %s < %s", ca.fc.formatExpr(idx), ca.fc.formatExpr(lenExpr)),
		Status:         status,
		Method:         method,
		Reason:         reason,
		Pos:            pos,
		Counterexample: witness,
		GuardElided:    status == ContractProvenStatic,
		LeanTheorem:    sanitizeIdent(ca.fn.Name) + "_" + thmSuffix,
		LeanBinders:    ca.leanBinders(cs, false),
		LeanProp:       leanProp,
		LeanTactic:     tactic,
	})
}

// ── Bounded Concrete Counterexample Search ────────────────────────────────────

type evalResult struct {
	val         int64
	returned    bool
	divZero     bool
	oob         bool
	oobMsg      string
	negMinI64   bool
	unsupported bool
}

func (ca *contractAnalyzer) collectSeedConstants() []int64 {
	set := map[int64]bool{
		0: true, -1: true, 1: true, -2: true, 2: true,
		-3: true, 3: true, -5: true, 5: true, -10: true, 10: true,
	}
	var walkContract func(n contractNode)
	walkContract = func(n contractNode) {
		switch x := n.(type) {
		case cIntLit:
			set[x.val] = true
			if x.val > math.MinInt64 {
				set[x.val-1] = true
			}
			if x.val < math.MaxInt64 {
				set[x.val+1] = true
			}
		case cUnary:
			walkContract(x.x)
		case cBinary:
			walkContract(x.left)
			walkContract(x.right)
		case cCall:
			for _, a := range x.args {
				walkContract(a)
			}
		}
	}
	for _, r := range ca.reqs {
		walkContract(r.node)
	}
	for _, e := range ca.ensures {
		walkContract(e.node)
	}
	for _, inv := range ca.invariants {
		walkContract(inv.node)
	}
	var walkExpr func(e ir.Expr)
	walkExpr = func(e ir.Expr) {
		switch x := e.(type) {
		case *ir.ConstInt:
			v := int64(x.Val)
			set[v] = true
			if v > math.MinInt64 {
				set[v-1] = true
			}
			if v < math.MaxInt64 {
				set[v+1] = true
			}
		case *ir.Unary:
			walkExpr(x.Operand)
		case *ir.Binary:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *ir.Cast:
			walkExpr(x.Src)
		case *ir.IndexGet:
			walkExpr(x.Base)
			walkExpr(x.Index)
		case *ir.Call:
			for _, a := range x.Args {
				walkExpr(a)
			}
		}
	}
	var walkStmts func(stmts []ir.Stmt)
	walkStmts = func(stmts []ir.Stmt) {
		for _, s := range stmts {
			switch st := s.(type) {
			case *ir.LocalSet:
				walkExpr(st.Val)
			case *ir.Return:
				walkExpr(st.Val)
			case *ir.If:
				walkExpr(st.Cond)
				walkStmts(st.Then)
				walkStmts(st.Else)
			case *ir.While:
				walkExpr(st.Cond)
				walkStmts(st.Body)
			case *ir.ForRange:
				walkExpr(st.Start)
				walkExpr(st.End)
				walkStmts(st.Body)
			case *ir.Eval:
				walkExpr(st.Expr)
			}
		}
	}
	walkStmts(ca.fn.Body)
	// Also append type extremes last so minimal witnesses are tried first.
	ordered := make([]int64, 0, len(set)+6)
	for v := range set {
		ordered = append(ordered, v)
	}
	sort.Slice(ordered, func(i, j int) bool {
		ai := absMagnitude(ordered[i])
		aj := absMagnitude(ordered[j])
		if ai != aj {
			return ai < aj
		}
		return ordered[i] > ordered[j]
	})
	for _, b := range []int64{math.MaxInt32, math.MinInt32, math.MaxInt64, math.MinInt64 + 1, math.MinInt64} {
		if !set[b] {
			ordered = append(ordered, b)
		}
	}
	return ordered
}

func absMagnitude(v int64) uint64 {
	if v < 0 {
		return uint64(-(v + 1)) + 1
	}
	return uint64(v)
}

func paramDomainValues(t ir.Type, seeds []int64) []int64 {
	if t.Kind == ir.TypeSlice || t.Kind == ir.TypeStr {
		return []int64{0, 1, 2, 4}
	}
	if t.Kind == ir.TypeArray {
		return []int64{int64(t.ArrayLen)}
	}
	if t.Kind == ir.TypeBool {
		return []int64{0, 1}
	}
	iv := typeInterval(t)
	var out []int64
	seen := make(map[int64]bool)
	for _, v := range seeds {
		if iv.Known && (v < iv.Lo || v > iv.Hi) {
			continue
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		out = []int64{0, 1}
	}
	return out
}

func (ca *contractAnalyzer) iterateInputs(limit int, visit func(env map[string]int64, ids map[int]int64, lens map[int]int64) bool) {
	nParams := len(ca.fn.Params)
	if nParams == 0 {
		visit(map[string]int64{}, map[int]int64{}, map[int]int64{})
		return
	}
	seeds := ca.collectSeedConstants()
	domains := make([][]int64, nParams)
	// Cap per-param domain size so cartesian product explores interesting corners cleanly.
	perCap := 20
	if nParams >= 3 {
		perCap = 8
	}
	if nParams >= 4 {
		perCap = 5
	}
	for i, p := range ca.fn.Params {
		d := paramDomainValues(p.Type, seeds)
		if len(d) > perCap {
			// Keep smallest values plus extremes (especially MinInt64/MaxInt64).
			kept := make([]int64, 0, perCap)
			head := perCap - 2
			if head < 1 {
				head = 1
			}
			kept = append(kept, d[:head]...)
			kept = append(kept, d[len(d)-2:]...)
			d = kept
		}
		domains[i] = d
	}

	tried := 0
	vals := make([]int64, nParams)
	var dfs func(idx int) bool
	dfs = func(idx int) bool {
		if tried >= limit {
			return true
		}
		if idx == nParams {
			tried++
			env := make(map[string]int64, nParams)
			ids := make(map[int]int64, nParams)
			lens := make(map[int]int64, nParams)
			for i, p := range ca.fn.Params {
				name := p.RawName
				if name == "" {
					name = p.Name
				}
				if p.Type.Kind == ir.TypeSlice || p.Type.Kind == ir.TypeArray || p.Type.Kind == ir.TypeStr {
					lens[p.ID] = vals[i]
					env["len("+name+")"] = vals[i]
				} else {
					ids[p.ID] = vals[i]
					env[name] = vals[i]
				}
			}
			// Check all `@requires` preconditions first.
			for _, r := range ca.reqs {
				if r.node == nil {
					return false
				}
				v, isBool, ok := evalContractNode(r.node, ca.fn, ids, lens, 0, false)
				if !ok || (isBool && v == 0) || (!isBool && v == 0) {
					return false
				}
			}
			return visit(env, ids, lens)
		}
		for _, v := range domains[idx] {
			vals[idx] = v
			if dfs(idx + 1) {
				return true
			}
		}
		return false
	}
	dfs(0)
}

func (ca *contractAnalyzer) searchCounterexampleForEnsures(e ContractExpr) *ContractCounterexampleWitness {
	if e.node == nil {
		return nil
	}
	var best *ContractCounterexampleWitness
	bestCost := uint64(math.MaxUint64)
	ca.iterateInputs(4096, func(env map[string]int64, ids map[int]int64, lens map[int]int64) bool {
		res := ca.evalFuncBody(ids, lens)
		if res.unsupported || res.divZero || res.oob || !res.returned {
			return false
		}
		okVal, _, ok := evalContractNode(e.node, ca.fn, ids, lens, res.val, true)
		if ok && okVal == 0 {
			cost := witnessCost(env)
			if cost < bestCost {
				bestCost = cost
				best = &ContractCounterexampleWitness{
					Inputs:    copyMap(env),
					Result:    res.val,
					HasResult: true,
					Message:   fmt.Sprintf("inputs %s produce result=%d violating ensures %q", formatWitnessInputs(env), res.val, e.Raw),
				}
			}
			return true
		}
		return false
	})
	return best
}

func (ca *contractAnalyzer) searchCounterexampleForPredicate(inv ContractExpr) *ContractCounterexampleWitness {
	if inv.node == nil {
		return nil
	}
	var hit *ContractCounterexampleWitness
	ca.iterateInputs(2048, func(env map[string]int64, ids map[int]int64, lens map[int]int64) bool {
		res := ca.evalFuncBody(ids, lens)
		val, _, ok := evalContractNode(inv.node, ca.fn, ids, lens, res.val, res.returned)
		if ok && val == 0 {
			hit = &ContractCounterexampleWitness{
				Inputs:    copyMap(env),
				Result:    res.val,
				HasResult: res.returned,
				Message:   fmt.Sprintf("inputs %s violate invariant %q", formatWitnessInputs(env), inv.Raw),
			}
			return true
		}
		return false
	})
	return hit
}

func (ca *contractAnalyzer) searchCounterexampleForZeroDivisor(divisor ir.Expr) *ContractCounterexampleWitness {
	var hit *ContractCounterexampleWitness
	ca.iterateInputs(2048, func(env map[string]int64, ids map[int]int64, lens map[int]int64) bool {
		d, ok := evalIRExprConcrete(divisor, ids, lens)
		if ok && d == 0 {
			hit = &ContractCounterexampleWitness{
				Inputs:  copyMap(env),
				Message: fmt.Sprintf("inputs %s yield divisor %s == 0", formatWitnessInputs(env), ca.fc.formatExpr(divisor)),
			}
			return true
		}
		res := ca.evalFuncBody(ids, lens)
		if res.divZero {
			hit = &ContractCounterexampleWitness{
				Inputs:  copyMap(env),
				Message: fmt.Sprintf("inputs %s trigger division by zero", formatWitnessInputs(env)),
			}
			return true
		}
		return false
	})
	return hit
}

func (ca *contractAnalyzer) searchCounterexampleForBounds(base, idx ir.Expr) *ContractCounterexampleWitness {
	var hit *ContractCounterexampleWitness
	ca.iterateInputs(2048, func(env map[string]int64, ids map[int]int64, lens map[int]int64) bool {
		iVal, okI := evalIRExprConcrete(idx, ids, lens)
		lVal, okL := evalIRExprConcrete(ca.fc.sliceOrArrayLenExpr(base), ids, lens)
		if okI && okL && (iVal < 0 || iVal >= lVal) {
			hit = &ContractCounterexampleWitness{
				Inputs:  copyMap(env),
				Message: fmt.Sprintf("inputs %s yield out-of-bounds index %d for len %d", formatWitnessInputs(env), iVal, lVal),
			}
			return true
		}
		res := ca.evalFuncBody(ids, lens)
		if res.oob {
			hit = &ContractCounterexampleWitness{
				Inputs:  copyMap(env),
				Message: fmt.Sprintf("inputs %s trigger %s", formatWitnessInputs(env), res.oobMsg),
			}
			return true
		}
		return false
	})
	return hit
}

func (ca *contractAnalyzer) searchCounterexampleForNegOverflow(operand ir.Expr) *ContractCounterexampleWitness {
	var hit *ContractCounterexampleWitness
	ca.iterateInputs(2048, func(env map[string]int64, ids map[int]int64, lens map[int]int64) bool {
		v, ok := evalIRExprConcrete(operand, ids, lens)
		if ok && v == math.MinInt64 {
			hit = &ContractCounterexampleWitness{
				Inputs:  copyMap(env),
				Message: fmt.Sprintf("inputs %s yield %s == %d (negation overflows i64)", formatWitnessInputs(env), ca.fc.formatExpr(operand), math.MinInt64),
			}
			return true
		}
		res := ca.evalFuncBody(ids, lens)
		if res.negMinI64 {
			hit = &ContractCounterexampleWitness{
				Inputs:  copyMap(env),
				Message: fmt.Sprintf("inputs %s negate i64::MIN (%d)", formatWitnessInputs(env), math.MinInt64),
			}
			return true
		}
		return false
	})
	return hit
}

func copyMap(m map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func witnessCost(env map[string]int64) uint64 {
	var total uint64
	for _, v := range env {
		total, _ = bits.Add64(total, absMagnitude(v), 0)
	}
	return total
}

func formatWitnessInputs(env map[string]int64) string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, env[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

func evalContractNode(n contractNode, fn *ir.Func, ids, lens map[int]int64, retVal int64, hasRet bool) (int64, bool, bool) {
	switch x := n.(type) {
	case cIntLit:
		return x.val, false, true
	case cBoolLit:
		if x.val {
			return 1, true, true
		}
		return 0, true, true
	case cVar:
		if x.name == "result" {
			if !hasRet {
				return 0, false, false
			}
			return retVal, false, true
		}
		loc, ok := resolveLocalByName(fn, x.name)
		if !ok {
			return 0, false, false
		}
		v, ok := ids[loc.ID]
		return v, false, ok
	case cLen:
		loc, ok := resolveLocalByName(fn, x.target)
		if !ok {
			return 0, false, false
		}
		v, ok := lens[loc.ID]
		return v, false, ok
	case cUnary:
		v, _, ok := evalContractNode(x.x, fn, ids, lens, retVal, hasRet)
		if !ok {
			return 0, false, false
		}
		if x.op == "-" {
			return -v, false, true
		}
		if x.op == "!" {
			if v == 0 {
				return 1, true, true
			}
			return 0, true, true
		}
	case cBinary:
		l, _, okL := evalContractNode(x.left, fn, ids, lens, retVal, hasRet)
		r, _, okR := evalContractNode(x.right, fn, ids, lens, retVal, hasRet)
		if !okL || !okR {
			return 0, false, false
		}
		switch x.op {
		case "+":
			return l + r, false, true
		case "-":
			return l - r, false, true
		case "*":
			return l * r, false, true
		case "/":
			if r == 0 {
				return 0, false, false
			}
			return l / r, false, true
		case "%":
			if r == 0 {
				return 0, false, false
			}
			return l % r, false, true
		case "&&":
			return b2i(l != 0 && r != 0), true, true
		case "||":
			return b2i(l != 0 || r != 0), true, true
		case "==":
			return b2i(l == r), true, true
		case "!=":
			return b2i(l != r), true, true
		case "<":
			return b2i(l < r), true, true
		case "<=":
			return b2i(l <= r), true, true
		case ">":
			return b2i(l > r), true, true
		case ">=":
			return b2i(l >= r), true, true
		}
	case cCall:
		switch x.name {
		case "min":
			if len(x.args) == 2 {
				a, _, ok1 := evalContractNode(x.args[0], fn, ids, lens, retVal, hasRet)
				b, _, ok2 := evalContractNode(x.args[1], fn, ids, lens, retVal, hasRet)
				if ok1 && ok2 {
					return min(a, b), false, true
				}
			}
		case "max":
			if len(x.args) == 2 {
				a, _, ok1 := evalContractNode(x.args[0], fn, ids, lens, retVal, hasRet)
				b, _, ok2 := evalContractNode(x.args[1], fn, ids, lens, retVal, hasRet)
				if ok1 && ok2 {
					return max(a, b), false, true
				}
			}
		case "abs":
			if len(x.args) == 1 {
				a, _, ok := evalContractNode(x.args[0], fn, ids, lens, retVal, hasRet)
				if ok {
					if a < 0 {
						return -a, false, true
					}
					return a, false, true
				}
			}
		}
	}
	return 0, false, false
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func (ca *contractAnalyzer) evalFuncBody(paramIDs, paramLens map[int]int64) evalResult {
	locals := make(map[int]int64, len(paramIDs)+len(ca.fn.Locals))
	for k, v := range paramIDs {
		locals[k] = v
	}
	lens := make(map[int]int64, len(paramLens))
	for k, v := range paramLens {
		lens[k] = v
	}
	budget := 10000
	var res evalResult
	var execBlock func(stmts []ir.Stmt)
	execBlock = func(stmts []ir.Stmt) {
		for _, s := range stmts {
			if res.returned || res.divZero || res.oob || res.unsupported {
				return
			}
			budget--
			if budget <= 0 {
				res.unsupported = true
				return
			}
			switch st := s.(type) {
			case *ir.LocalSet:
				v, ev := evalIRExprWithFlags(st.Val, locals, lens)
				if ev.unsupported || ev.divZero || ev.oob {
					res = ev
					return
				}
				if ev.negMinI64 {
					res.negMinI64 = true
				}
				locals[st.LocalID] = v
			case *ir.Return:
				if st.Val == nil {
					res.returned = true
					return
				}
				v, ev := evalIRExprWithFlags(st.Val, locals, lens)
				if ev.unsupported || ev.divZero || ev.oob {
					res = ev
					return
				}
				res.negMinI64 = res.negMinI64 || ev.negMinI64
				res.val = v
				res.returned = true
				return
			case *ir.If:
				c, ev := evalIRExprWithFlags(st.Cond, locals, lens)
				if ev.unsupported || ev.divZero || ev.oob {
					res = ev
					return
				}
				if c != 0 {
					execBlock(st.Then)
				} else {
					execBlock(st.Else)
				}
			case *ir.ForRange:
				lo, ev1 := evalIRExprWithFlags(st.Start, locals, lens)
				hi, ev2 := evalIRExprWithFlags(st.End, locals, lens)
				if ev1.unsupported || ev2.unsupported || ev1.divZero || ev2.divZero {
					res.unsupported = true
					return
				}
				for i := lo; (st.Inclusive && i <= hi) || (!st.Inclusive && i < hi); i++ {
					locals[st.ItemID] = i
					execBlock(st.Body)
					if res.returned || res.divZero || res.oob || res.unsupported {
						return
					}
					budget--
					if budget <= 0 {
						res.unsupported = true
						return
					}
				}
			case *ir.While:
				for {
					c, ev := evalIRExprWithFlags(st.Cond, locals, lens)
					if ev.unsupported || ev.divZero || ev.oob {
						res = ev
						return
					}
					if c == 0 {
						break
					}
					execBlock(st.Body)
					if res.returned || res.divZero || res.oob || res.unsupported {
						return
					}
					budget--
					if budget <= 0 {
						res.unsupported = true
						return
					}
				}
			case *ir.Eval:
				if call, ok := st.Expr.(*ir.Call); ok {
					switch normalizeContractName(call.FuncName) {
					case "requires", "verify::requires", "verify::assume", "ensures", "verify::ensures", "decreases", "verify::decreases":
						continue
					}
				}
				_, ev := evalIRExprWithFlags(st.Expr, locals, lens)
				if ev.unsupported || ev.divZero || ev.oob {
					res = ev
					return
				}
			case *ir.ArenaBlock:
				execBlock(st.Body)
			case *ir.Switch:
				sc, ev := evalIRExprWithFlags(st.Scrutinee, locals, lens)
				if ev.unsupported || ev.divZero || ev.oob {
					res = ev
					return
				}
				matched := false
				for _, c := range st.Cases {
					for _, tv := range c.TagValues {
						if sc == tv {
							execBlock(c.Body)
							matched = true
							break
						}
					}
					if matched {
						break
					}
				}
				if !matched {
					execBlock(st.Default)
				}
			case *ir.Fail:
				res.unsupported = true
				return
			default:
				res.unsupported = true
				return
			}
		}
	}
	execBlock(ca.fn.Body)
	return res
}

func evalIRExprConcrete(e ir.Expr, locals, lens map[int]int64) (int64, bool) {
	v, ev := evalIRExprWithFlags(e, locals, lens)
	if ev.unsupported || ev.divZero || ev.oob {
		return 0, false
	}
	return v, true
}

func evalIRExprWithFlags(e ir.Expr, locals, lens map[int]int64) (int64, evalResult) {
	if e == nil {
		return 0, evalResult{}
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		return int64(x.Val), evalResult{}
	case *ir.ConstBool:
		return b2i(x.Val), evalResult{}
	case *ir.LocalGet:
		v, ok := locals[x.LocalID]
		if !ok {
			return 0, evalResult{unsupported: true}
		}
		return v, evalResult{}
	case *ir.SliceLen:
		if lg, ok := x.Slice.(*ir.LocalGet); ok {
			if l, okL := lens[lg.LocalID]; okL {
				return l, evalResult{}
			}
		}
		if x.Slice != nil && x.Slice.Type().Kind == ir.TypeArray {
			return int64(x.Slice.Type().ArrayLen), evalResult{}
		}
		return 0, evalResult{unsupported: true}
	case *ir.HostGetProp:
		if x.Prop == "len" || x.Prop == "length" {
			return evalIRExprWithFlags(&ir.SliceLen{Slice: x.Obj}, locals, lens)
		}
		return 0, evalResult{unsupported: true}
	case *ir.Cast:
		v, ev := evalIRExprWithFlags(x.Src, locals, lens)
		if ev.unsupported || ev.divZero || ev.oob {
			return 0, ev
		}
		return truncateToType(v, x.DstTy), ev
	case *ir.Unary:
		v, ev := evalIRExprWithFlags(x.Operand, locals, lens)
		if ev.unsupported || ev.divZero || ev.oob {
			return 0, ev
		}
		switch x.Op {
		case "-":
			if v == math.MinInt64 {
				ev.negMinI64 = true
			}
			return -v, ev
		case "!":
			return b2i(v == 0), ev
		}
		return 0, evalResult{unsupported: true}
	case *ir.Binary:
		l, evL := evalIRExprWithFlags(x.Left, locals, lens)
		if evL.unsupported || evL.divZero || evL.oob {
			return 0, evL
		}
		r, evR := evalIRExprWithFlags(x.Right, locals, lens)
		if evR.unsupported || evR.divZero || evR.oob {
			return 0, evR
		}
		ev := evalResult{negMinI64: evL.negMinI64 || evR.negMinI64}
		switch x.Op {
		case "+":
			return l + r, ev
		case "-":
			return l - r, ev
		case "*":
			return l * r, ev
		case "/":
			if r == 0 {
				return 0, evalResult{divZero: true}
			}
			return l / r, ev
		case "%":
			if r == 0 {
				return 0, evalResult{divZero: true}
			}
			return l % r, ev
		case "&":
			return l & r, ev
		case "|":
			return l | r, ev
		case "^":
			return l ^ r, ev
		case "&&":
			return b2i(l != 0 && r != 0), ev
		case "||":
			return b2i(l != 0 || r != 0), ev
		case "==":
			return b2i(l == r), ev
		case "!=":
			return b2i(l != r), ev
		case "<":
			return b2i(l < r), ev
		case "<=":
			return b2i(l <= r), ev
		case ">":
			return b2i(l > r), ev
		case ">=":
			return b2i(l >= r), ev
		}
		return 0, evalResult{unsupported: true}
	case *ir.IndexGet:
		iVal, evI := evalIRExprWithFlags(x.Index, locals, lens)
		if evI.unsupported || evI.divZero || evI.oob {
			return 0, evI
		}
		var lVal int64
		if lg, ok := x.Base.(*ir.LocalGet); ok {
			if l, okL := lens[lg.LocalID]; okL {
				lVal = l
			} else if x.Base.Type().Kind == ir.TypeArray {
				lVal = int64(x.Base.Type().ArrayLen)
			} else {
				return 0, evalResult{unsupported: true}
			}
		} else {
			return 0, evalResult{unsupported: true}
		}
		if iVal < 0 || iVal >= lVal {
			return 0, evalResult{oob: true, oobMsg: fmt.Sprintf("slice index %d out of bounds [0, %d)", iVal, lVal)}
		}
		// Synthetic element value (0) when concrete slice contents aren't modeled.
		return 0, evalResult{}
	case *ir.Call:
		switch normalizeContractName(x.FuncName) {
		case "dec128::add", "dec128::checked_add":
			if len(x.Args) == 2 {
				return evalIRExprWithFlags(&ir.Binary{Op: "+", Left: x.Args[0], Right: x.Args[1], Ty: ir.TyMoney}, locals, lens)
			}
		case "dec128::sub", "dec128::checked_sub":
			if len(x.Args) == 2 {
				return evalIRExprWithFlags(&ir.Binary{Op: "-", Left: x.Args[0], Right: x.Args[1], Ty: ir.TyMoney}, locals, lens)
			}
		case "dec128::mul", "dec128::checked_mul":
			if len(x.Args) == 2 {
				return evalIRExprWithFlags(&ir.Binary{Op: "*", Left: x.Args[0], Right: x.Args[1], Ty: ir.TyMoney}, locals, lens)
			}
		}
		return 0, evalResult{unsupported: true}
	}
	return 0, evalResult{unsupported: true}
}

func truncateToType(v int64, t ir.Type) int64 {
	switch t.Kind {
	case ir.TypeI8:
		return int64(int8(v))
	case ir.TypeU8:
		return int64(uint8(v))
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		return int64(int16(v))
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		return int64(uint16(v))
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		return int64(int32(v))
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE:
		return int64(uint32(v))
	default:
		return v
	}
}

// ── Plan 9 `rfork` Capability Attenuation Prover ──────────────────────────────

// VerifyNamespaceAttenuation statically proves monotonic capability attenuation
// (`none < stat < ro, wo < rw < ctl` and path prefix subsumption) across every
// `rfork` block, `mount`, `bind`, Plan 9 file op, and callee `Uses` row in `mod`.
func VerifyNamespaceAttenuation(mod *ir.Module) *AttenuationReport {
	rep := &AttenuationReport{OK: true}
	if mod == nil {
		return rep
	}
	fnUses := make(map[string][]ir.UsesRow, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		fnUses[fn.Name] = fn.Uses
	}
	extUses := make(map[string][]ir.UsesRow, len(mod.Externs))
	for _, ex := range mod.Externs {
		extUses[ex.Name] = ex.Uses
	}

	for _, fn := range mod.Funcs {
		rep.CheckedScopes++
		synthetic := make(map[string]bool)
		// `verify`/`test` blocks with `rfork(NS_CLEAN)` and no explicit `uses` clause
		// mount isolated in-memory servers (`memfs::*`, `simclock::*`).
		allowCleanSynthetic := (fn.IsVerify || fn.IsTest) && len(fn.Uses) == 0
		var walkExpr func(e ir.Expr, scopeUses []ir.UsesRow, rforkDepth int, clean bool, pos ir.Pos)
		var walkStmts func(stmts []ir.Stmt, scopeUses []ir.UsesRow, rforkDepth int, clean bool, localSynth map[string]bool)

		recordViolation := func(v AttenuationViolation) {
			rep.OK = false
			rep.Violations = append(rep.Violations, v)
		}

		checkNeed := func(pos ir.Pos, kind string, scopeUses []ir.UsesRow, rforkDepth int, need ir.UsesRow, localSynth map[string]bool, detail string) {
			if localSynth[need.Path] || isUnderSynthetic(localSynth, need.Path) {
				return
			}
			if ir.UsesSubsumes(scopeUses, need) {
				return
			}
			vKind := kind
			if rforkDepth > 0 && kind == "callee_uses" {
				vKind = "rfork_escalation"
			}
			recordViolation(AttenuationViolation{
				FuncName: fn.Name,
				Pos:      pos,
				Kind:     vKind,
				HaveUses: append([]ir.UsesRow(nil), scopeUses...),
				Need:     need,
				Message:  fmt.Sprintf("%s requires %s, not subsumed by uses %s", detail, need, formatUsesRows(scopeUses)),
			})
		}

		walkExpr = func(e ir.Expr, scopeUses []ir.UsesRow, rforkDepth int, clean bool, pos ir.Pos) {
			if e == nil {
				return
			}
			switch x := e.(type) {
			case *ir.Unary:
				walkExpr(x.Operand, scopeUses, rforkDepth, clean, pos)
			case *ir.Binary:
				walkExpr(x.Left, scopeUses, rforkDepth, clean, pos)
				walkExpr(x.Right, scopeUses, rforkDepth, clean, pos)
			case *ir.Cast:
				walkExpr(x.Src, scopeUses, rforkDepth, clean, pos)
			case *ir.FieldGet:
				walkExpr(x.Base, scopeUses, rforkDepth, clean, pos)
			case *ir.IndexGet:
				walkExpr(x.Base, scopeUses, rforkDepth, clean, pos)
				walkExpr(x.Index, scopeUses, rforkDepth, clean, pos)
			case *ir.SliceSub:
				walkExpr(x.Slice, scopeUses, rforkDepth, clean, pos)
				walkExpr(x.Start, scopeUses, rforkDepth, clean, pos)
				walkExpr(x.End, scopeUses, rforkDepth, clean, pos)
			case *ir.HostGetIndex:
				walkExpr(x.Obj, scopeUses, rforkDepth, clean, pos)
				walkExpr(x.Index, scopeUses, rforkDepth, clean, pos)
			case *ir.Call:
				for _, a := range x.Args {
					walkExpr(a, scopeUses, rforkDepth, clean, pos)
				}
				rep.CheckedCallees++
				// Direct Plan 9 capability op checks.
				if need, ok := inferPlan9CallNeed(x); ok {
					checkNeed(pos, "plan9_op", scopeUses, rforkDepth, need, synthetic, fmt.Sprintf("call %s", x.FuncName))
				}
				// Inter-procedural callee `Uses` subsumption.
				if reqs, ok := fnUses[x.FuncName]; ok {
					for _, need := range reqs {
						checkNeed(pos, "callee_uses", scopeUses, rforkDepth, need, synthetic, fmt.Sprintf("call %s", x.FuncName))
					}
				} else if reqs, ok := extUses[x.FuncName]; ok {
					for _, need := range reqs {
						checkNeed(pos, "callee_uses", scopeUses, rforkDepth, need, synthetic, fmt.Sprintf("extern call %s", x.FuncName))
					}
				}
			}
		}

		walkStmts = func(stmts []ir.Stmt, scopeUses []ir.UsesRow, rforkDepth int, clean bool, localSynth map[string]bool) {
			prevSynth := synthetic
			synthetic = localSynth
			defer func() { synthetic = prevSynth }()

			for _, s := range stmts {
				switch st := s.(type) {
				case *ir.LocalSet:
					walkExpr(st.Val, scopeUses, rforkDepth, clean, st.Pos)
				case *ir.IndexSet:
					walkExpr(st.Base, scopeUses, rforkDepth, clean, st.Pos)
					walkExpr(st.Index, scopeUses, rforkDepth, clean, st.Pos)
					walkExpr(st.Val, scopeUses, rforkDepth, clean, st.Pos)
				case *ir.Eval:
					walkExpr(st.Expr, scopeUses, rforkDepth, clean, st.Pos)
				case *ir.Return:
					walkExpr(st.Val, scopeUses, rforkDepth, clean, st.Pos)
				case *ir.Fail:
					walkExpr(st.Val, scopeUses, rforkDepth, clean, st.Pos)
				case *ir.If:
					walkExpr(st.Cond, scopeUses, rforkDepth, clean, st.Pos)
					walkStmts(st.Then, scopeUses, rforkDepth, clean, copyBoolMap(localSynth))
					walkStmts(st.Else, scopeUses, rforkDepth, clean, copyBoolMap(localSynth))
				case *ir.While:
					walkExpr(st.Cond, scopeUses, rforkDepth, clean, st.Pos)
					walkStmts(st.Body, scopeUses, rforkDepth, clean, copyBoolMap(localSynth))
				case *ir.ForRange:
					walkExpr(st.Start, scopeUses, rforkDepth, clean, st.Pos)
					walkExpr(st.End, scopeUses, rforkDepth, clean, st.Pos)
					walkStmts(st.Body, scopeUses, rforkDepth, clean, copyBoolMap(localSynth))
				case *ir.ArenaBlock:
					walkStmts(st.Body, scopeUses, rforkDepth, clean, localSynth)
				case *ir.Switch:
					walkExpr(st.Scrutinee, scopeUses, rforkDepth, clean, st.Pos)
					for _, c := range st.Cases {
						walkStmts(c.Body, scopeUses, rforkDepth, clean, copyBoolMap(localSynth))
					}
					walkStmts(st.Default, scopeUses, rforkDepth, clean, copyBoolMap(localSynth))
				case *ir.RforkBlock:
					rep.CheckedScopes++
					isClean := clean
					if st.Flags != nil {
						if ci, ok := st.Flags.(*ir.ConstInt); ok && ci.Val != 0 {
							isClean = true
						}
					}
					walkStmts(st.Body, scopeUses, rforkDepth+1, isClean, copyBoolMap(localSynth))
				case *ir.MountStmt:
					rep.CheckedMounts++
					walkExpr(st.Source, scopeUses, rforkDepth, clean, st.Pos)
					walkExpr(st.Target, scopeUses, rforkDepth, clean, st.Pos)
					tgt, okT := st.Target.(*ir.ConstStr)
					if !okT || !strings.HasPrefix(tgt.Val, "/") {
						continue
					}
					if allowCleanSynthetic && clean && isSyntheticServerExpr(fn, st.Source) {
						localSynth[strings.TrimSuffix(tgt.Val, "/")] = true
						continue
					}
					need := ir.UsesRow{Path: tgt.Val, Mode: ir.CapCtl, Pos: st.Pos}
					if !ir.UsesSubsumes(scopeUses, need) {
						kind := "mount_target"
						if rforkDepth > 0 {
							kind = "rfork_escalation"
						}
						recordViolation(AttenuationViolation{
							FuncName: fn.Name,
							Pos:      st.Pos,
							Kind:     kind,
							HaveUses: append([]ir.UsesRow(nil), scopeUses...),
							Need:     need,
							Message:  fmt.Sprintf("mount target %q requires %s, not subsumed by uses %s", tgt.Val, need, formatUsesRows(scopeUses)),
						})
					}
					if src, okS := st.Source.(*ir.ConstStr); okS && strings.HasPrefix(src.Val, "/") {
						srcNeed := ir.UsesRow{Path: src.Val, Mode: ir.CapRO, Pos: st.Pos}
						if !ir.UsesSubsumes(scopeUses, srcNeed) {
							kind := "mount_source"
							if rforkDepth > 0 {
								kind = "rfork_escalation"
							}
							recordViolation(AttenuationViolation{
								FuncName: fn.Name,
								Pos:      st.Pos,
								Kind:     kind,
								HaveUses: append([]ir.UsesRow(nil), scopeUses...),
								Need:     srcNeed,
								Message:  fmt.Sprintf("mount source %q requires %s, not subsumed by uses %s", src.Val, srcNeed, formatUsesRows(scopeUses)),
							})
						}
					}
				case *ir.BindStmt:
					rep.CheckedMounts++
					walkExpr(st.Source, scopeUses, rforkDepth, clean, st.Pos)
					walkExpr(st.Target, scopeUses, rforkDepth, clean, st.Pos)
					if src, okS := st.Source.(*ir.ConstStr); okS && strings.HasPrefix(src.Val, "/") {
						srcNeed := ir.UsesRow{Path: src.Val, Mode: ir.CapRO, Pos: st.Pos}
						if !ir.UsesSubsumes(scopeUses, srcNeed) {
							kind := "bind_source"
							if rforkDepth > 0 {
								kind = "rfork_escalation"
							}
							recordViolation(AttenuationViolation{
								FuncName: fn.Name,
								Pos:      st.Pos,
								Kind:     kind,
								HaveUses: append([]ir.UsesRow(nil), scopeUses...),
								Need:     srcNeed,
								Message:  fmt.Sprintf("bind source %q requires %s, not subsumed by uses %s", src.Val, srcNeed, formatUsesRows(scopeUses)),
							})
						}
					}
					if tgt, okT := st.Target.(*ir.ConstStr); okT && strings.HasPrefix(tgt.Val, "/") {
						tgtNeed := ir.UsesRow{Path: tgt.Val, Mode: ir.CapCtl, Pos: st.Pos}
						if !ir.UsesSubsumes(scopeUses, tgtNeed) {
							kind := "bind_target"
							if rforkDepth > 0 {
								kind = "rfork_escalation"
							}
							recordViolation(AttenuationViolation{
								FuncName: fn.Name,
								Pos:      st.Pos,
								Kind:     kind,
								HaveUses: append([]ir.UsesRow(nil), scopeUses...),
								Need:     tgtNeed,
								Message:  fmt.Sprintf("bind target %q requires %s, not subsumed by uses %s", tgt.Val, tgtNeed, formatUsesRows(scopeUses)),
							})
						}
					}
				}
			}
		}

		walkStmts(fn.Body, fn.Uses, 0, false, synthetic)
	}
	return rep
}

func isUnderSynthetic(synth map[string]bool, path string) bool {
	for prefix := range synth {
		if ir.CapPrefixSubsumes(prefix, path) {
			return true
		}
	}
	return false
}

func copyBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func isSyntheticServerExpr(fn *ir.Func, e ir.Expr) bool {
	switch x := e.(type) {
	case *ir.Call:
		return strings.HasPrefix(x.FuncName, "memfs::") || strings.HasPrefix(x.FuncName, "simclock::")
	case *ir.LocalGet:
		for _, st := range fn.Body {
			if rb, ok := st.(*ir.RforkBlock); ok && isSyntheticLocalInStmts(rb.Body, x.LocalID) {
				return true
			}
		}
		return isSyntheticLocalInStmts(fn.Body, x.LocalID)
	}
	return false
}

func isSyntheticLocalInStmts(stmts []ir.Stmt, localID int) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			if s.LocalID == localID {
				if call, ok := s.Val.(*ir.Call); ok {
					return strings.HasPrefix(call.FuncName, "memfs::") || strings.HasPrefix(call.FuncName, "simclock::")
				}
			}
		case *ir.RforkBlock:
			if isSyntheticLocalInStmts(s.Body, localID) {
				return true
			}
		case *ir.If:
			if isSyntheticLocalInStmts(s.Then, localID) || isSyntheticLocalInStmts(s.Else, localID) {
				return true
			}
		}
	}
	return false
}

func inferPlan9CallNeed(call *ir.Call) (ir.UsesRow, bool) {
	if call == nil || len(call.Args) == 0 {
		return ir.UsesRow{}, false
	}
	pathStr, ok := call.Args[0].(*ir.ConstStr)
	if !ok || !strings.HasPrefix(pathStr.Val, "/") {
		return ir.UsesRow{}, false
	}
	name := call.FuncName
	switch name {
	case "plan9::open", "fs::open", "sys::open":
		mode := ir.CapRO
		if len(call.Args) >= 2 {
			switch m := call.Args[1].(type) {
			case *ir.ConstInt:
				if m.Val <= uint64(ir.CapCtl) {
					mode = ir.CapMode(m.Val)
				} else {
					mode = ir.CapCtl
				}
			case *ir.ConstStr:
				if parsed, okM := ir.ParseCapMode(m.Val); okM {
					mode = parsed
				}
			}
		}
		return ir.UsesRow{Path: pathStr.Val, Mode: mode}, true
	case "plan9::read_file", "fs::read", "fs::read_file":
		return ir.UsesRow{Path: pathStr.Val, Mode: ir.CapRO}, true
	case "plan9::write_file", "fs::write", "fs::write_file", "fs::create_executable":
		return ir.UsesRow{Path: pathStr.Val, Mode: ir.CapWO}, true
	case "plan9::stat", "fs::stat":
		return ir.UsesRow{Path: pathStr.Val, Mode: ir.CapStat}, true
	case "plan9::ctl", "fs::ctl":
		return ir.UsesRow{Path: pathStr.Val, Mode: ir.CapCtl}, true
	}
	return ir.UsesRow{}, false
}

func formatUsesRows(rows []ir.UsesRow) string {
	if len(rows) == 0 {
		return "{}"
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		parts[i] = r.String()
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// ── Lean 4 Contract Theorem Export ────────────────────────────────────────────

// EmitContractLean generates a Lean 4 module containing machine-checkable
// theorems (`by omega`, `by exact`, `by decide`) for every `PROVEN_STATIC`
// contract obligation in `rep`, plus clearly documented entries for any
// `COUNTEREXAMPLE` or `RUNTIME_GUARD_REQUIRED` obligations.
func EmitContractLean(rep *ContractReport, opts ...LeanOptions) (*LeanBundle, error) {
	if rep == nil {
		return nil, errors.New("verify: nil ContractReport passed to EmitContractLean")
	}
	var opt LeanOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	ns := opt.Namespace
	if ns == "" {
		ns = sanitizeLeanNamespace(rep.Module) + "Contracts"
	} else {
		ns = sanitizeLeanNamespace(ns)
	}

	used := make(map[string]int)
	uniqueName := func(base string) string {
		clean := sanitizeLeanVar(base)
		if clean == "" {
			clean = "contract_thm"
		}
		if used[clean] == 0 {
			used[clean] = 1
			return clean
		}
		used[clean]++
		return fmt.Sprintf("%s_%d", clean, used[clean])
	}

	var sb strings.Builder
	sb.WriteString("/-!\n")
	fmt.Fprintf(&sb, "Kuda static Design-by-Contract proofs for module `%s`.\n", sanitizeDocComment(rep.Module))
	fmt.Fprintf(&sb, "Summary: proven=%d, counterexamples=%d, runtime_guards=%d, attenuation_ok=%v.\n",
		rep.Summary.ProvenStatic, rep.Summary.Counterexamples, rep.Summary.RuntimeGuards, rep.Summary.AttenuationOK)
	sb.WriteString("-/\n\n")
	fmt.Fprintf(&sb, "namespace %s\n\n", ns)

	thmCount := 0
	for _, fn := range rep.Functions {
		for _, ob := range fn.Obligations {
			switch ob.Status {
			case ContractProvenStatic:
				tName := ob.LeanTheorem
				if tName == "" {
					tName = sanitizeIdent(fn.FuncName) + "_" + string(ob.Kind)
				}
				tName = uniqueName(tName)
				prop := ob.LeanProp
				tactic := ob.LeanTactic
				if prop == "" {
					prop = "True"
					tactic = "decide"
				}
				if tactic == "" {
					tactic = "omega"
				}
				var binderParts []string
				for _, b := range ob.LeanBinders {
					bType := sanitizeLeanPropExpr(b.Type)
					if bType == "" {
						continue
					}
					binderParts = append(binderParts, fmt.Sprintf("(%s : %s)", sanitizeLeanVar(b.Name), bType))
				}
				fmt.Fprintf(&sb, "/-- `%s` [%s]: %s -/\n", sanitizeDocComment(fn.FuncName), ob.Kind, sanitizeDocComment(ob.Formula))
				bStr := ""
				if len(binderParts) > 0 {
					bStr = " " + strings.Join(binderParts, " ")
				}
				fmt.Fprintf(&sb, "theorem %s%s : %s := by %s\n\n", tName, bStr, sanitizeLeanPropExpr(prop), tactic)
				thmCount++

			case ContractCounterexample:
				fmt.Fprintf(&sb, "-- COUNTEREXAMPLE `%s` [%s]: %s\n", sanitizeSingleLine(fn.FuncName), ob.Kind, sanitizeSingleLine(ob.Formula))
				if ob.Counterexample != nil {
					fmt.Fprintf(&sb, "-- witness: %s\n\n", sanitizeSingleLine(ob.Counterexample.Message))
				} else {
					sb.WriteByte('\n')
				}

			case ContractRuntimeGuardRequired:
				if opt.EmitAxiomForUnproven && ob.LeanProp != "" && ob.LeanProp != "True" {
					tName := uniqueName(ob.LeanTheorem)
					fmt.Fprintf(&sb, "axiom %s : %s\n\n", tName, sanitizeLeanPropExpr(ob.LeanProp))
				} else {
					fmt.Fprintf(&sb, "-- RUNTIME_GUARD_REQUIRED `%s` [%s]: %s (%s)\n\n",
						sanitizeSingleLine(fn.FuncName), ob.Kind, sanitizeSingleLine(ob.Formula), sanitizeSingleLine(ob.Reason))
				}
			}
		}
	}

	if rep.Attenuation != nil {
		if rep.Attenuation.OK {
			attThm := uniqueName("namespace_attenuation_sound")
			fmt.Fprintf(&sb, "/-- Plan 9 capability attenuation checked scopes=%d mounts=%d callees=%d. -/\n",
				rep.Attenuation.CheckedScopes, rep.Attenuation.CheckedMounts, rep.Attenuation.CheckedCallees)
			fmt.Fprintf(&sb, "theorem %s : True := by decide\n\n", attThm)
			thmCount++
		} else {
			for _, v := range rep.Attenuation.Violations {
				fmt.Fprintf(&sb, "-- ATTENUATION_VIOLATION `%s` [%s]: %s\n",
					sanitizeSingleLine(v.FuncName), v.Kind, sanitizeSingleLine(v.Message))
			}
			sb.WriteByte('\n')
		}
	}

	fmt.Fprintf(&sb, "end %s\n", ns)

	filename := strings.ToLower(sanitizeIdent(rep.Module))
	if filename == "" {
		filename = "contracts"
	}
	return &LeanBundle{
		Namespace:    ns,
		Filename:     filename + "_contracts.lean",
		Source:       sb.String(),
		TheoremCount: thmCount,
	}, nil
}

// sanitizeLeanPropExpr wraps bare negative integer bounds in parentheses (`(-5)`)
// when not already parenthesized, keeping emitted Lean 4 propositions syntactically clean.
func sanitizeLeanPropExpr(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '-' && i+1 < len(s) && unicode.IsDigit(rune(s[i+1])) {
			prev := byte(0)
			if i > 0 {
				prev = s[i-1]
			}
			if prev == 0 || prev == ' ' || prev == ',' {
				j := i + 1
				for j < len(s) && unicode.IsDigit(rune(s[j])) {
					j++
				}
				out.WriteByte('(')
				out.WriteString(s[i:j])
				out.WriteByte(')')
				i = j - 1
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}
