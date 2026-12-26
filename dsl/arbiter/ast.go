// Package arbiter implements the Arbiter (.arb) governed-outcomes DSL directly
// on top of Kuda's Typed MIR (ir.Module), compiling a single policy source to:
//   - Native C23 via emit/c23 -> ftlc -O3 (zero heap allocation),
//   - Zero-CGo Go packages via emit/gopkg (Plan 9 .s + -race pure-Go twin),
//   - Edge freestanding wasm32 (< 4 KiB raw) via emit/wasm32,
//   - TLA+ quiescence/liveness proofs and Lean 4 contradiction-freedom theorems
//     via Kuda's verify package.
//
// Zero bespoke bytecode VM is emitted or required.
package arbiter

import (
	"fmt"
	"strings"
)

// Span anchors an AST node or diagnostic to 1-based source line/column coordinates.
type Span struct {
	File string `json:"file,omitempty"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
}

func (s Span) String() string {
	if s.File == "" {
		return fmt.Sprintf("%d:%d", s.Line, s.Col)
	}
	return fmt.Sprintf("%s:%d:%d", s.File, s.Line, s.Col)
}

// Diagnostic reports a parse, semantic, or lowering issue with exact source span.
type Diagnostic struct {
	Severity string `json:"severity"` // "error" | "warning"
	Message  string `json:"message"`
	Span     Span   `json:"span"`
}

func (d Diagnostic) Error() string {
	return fmt.Sprintf("%s: %s: %s", d.Span, d.Severity, d.Message)
}

// ActionKind classifies canonical Arbiter rule/strategy/flag/expert outcomes.
type ActionKind uint8

const (
	ActionNone ActionKind = iota
	ActionAllow
	ActionDeny
	ActionFlag
	ActionRoute
	ActionSet
	ActionChallenge
	ActionReview
	ActionAssert
	ActionEmit
	ActionRetract
	ActionModify
)

func (a ActionKind) String() string {
	switch a {
	case ActionAllow:
		return "allow"
	case ActionDeny:
		return "deny"
	case ActionFlag:
		return "flag"
	case ActionRoute:
		return "route"
	case ActionSet:
		return "set"
	case ActionChallenge:
		return "challenge"
	case ActionReview:
		return "review"
	case ActionAssert:
		return "assert"
	case ActionEmit:
		return "emit"
	case ActionRetract:
		return "retract"
	case ActionModify:
		return "modify"
	default:
		return "none"
	}
}

// ClassifyAction maps an Arbiter action label (e.g. "allow", "Block", "Approve",
// "Challenge", "Review", "ApplyDiscount", "route", "flag", "set") onto ActionKind.
func ClassifyAction(label string) ActionKind {
	low := strings.ToLower(strings.TrimSpace(label))
	switch low {
	case "allow", "approve", "pass", "accept", "permit", "applydiscount", "applyshipping":
		return ActionAllow
	case "deny", "block", "reject", "drop", "ban", "forbid":
		return ActionDeny
	case "flag", "alert", "warn", "mark":
		return ActionFlag
	case "route", "forward", "dispatch", "escalate", "queue":
		return ActionRoute
	case "set", "assign", "update", "patch":
		return ActionSet
	case "challenge", "otp", "mfa", "verify", "stepup":
		return ActionChallenge
	case "review", "holdforreview", "hold", "manualreview", "quarantine":
		return ActionReview
	case "assert":
		return ActionAssert
	case "emit":
		return ActionEmit
	case "retract":
		return ActionRetract
	case "modify":
		return ActionModify
	default:
		return ActionSet
	}
}

// Dec128MicroScale is Kuda's standard fixed-point micro-unit scale ($1.00 == 1_000_000).
const Dec128MicroScale int64 = 1_000_000

// Policy is the root AST node parsed from one `.arb` policy document.
type Policy struct {
	Name       string           `json:"name"`
	SourceFile string           `json:"source_file,omitempty"`
	Tags       []string         `json:"tags,omitempty"`
	Features   []FeatureDecl    `json:"features,omitempty"`
	Inputs     []InputField     `json:"inputs,omitempty"`
	Facts      []SchemaDecl     `json:"facts,omitempty"`
	Outcomes   []SchemaDecl     `json:"outcomes,omitempty"`
	Consts     []ConstDecl      `json:"consts,omitempty"`
	Segments   []SegmentDecl    `json:"segments,omitempty"`
	Rules      []RuleDecl       `json:"rules,omitempty"`
	Strategies []StrategyDecl   `json:"strategies,omitempty"`
	Flags      []FlagDecl       `json:"flags,omitempty"`
	Experts    []ExpertRuleDecl `json:"experts,omitempty"`
	Arbiters   []ArbiterDecl    `json:"arbiters,omitempty"`
}

// InputField declares one typed context field.
type InputField struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Optional bool   `json:"optional,omitempty"`
	Span     Span   `json:"span"`
}

// FeatureDecl models `feature <Name> from "<src>" { ... }`.
type FeatureDecl struct {
	Name   string       `json:"name"`
	Source string       `json:"source"`
	Fields []InputField `json:"fields,omitempty"`
	Span   Span         `json:"span"`
}

// SchemaDecl models `fact <Name> { ... }` and `outcome <Name> { ... }`.
type SchemaDecl struct {
	Name   string       `json:"name"`
	IsFact bool         `json:"is_fact"`
	Fields []InputField `json:"fields,omitempty"`
	Span   Span         `json:"span"`
}

// ConstDecl models `const <Name> = <expr>`.
type ConstDecl struct {
	Name  string `json:"name"`
	Value Expr   `json:"value"`
	Span  Span   `json:"span"`
}

// SegmentDecl models `segment <Name> { <expr> }`.
type SegmentDecl struct {
	Name string `json:"name"`
	Cond Expr   `json:"cond"`
	Span Span   `json:"span"`
}

// RolloutSpec models `rollout [percent] <N> [by <subject>] [namespace <string>]`.
type RolloutSpec struct {
	Enabled   bool   `json:"enabled"`
	Percent   int    `json:"percent"`
	By        string `json:"by,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

// ActionBinding models one `key: expr` assignment inside a `then`/`otherwise`/`set` block.
type ActionBinding struct {
	Key   string `json:"key"`
	Value Expr   `json:"value"`
}

// ActionClause models `then <ActionName> [{ k: v, ... }]`.
type ActionClause struct {
	Verb     string          `json:"verb,omitempty"` // "assert"|"emit"|"retract"|"modify" for expert rules
	Name     string          `json:"name"`
	Kind     ActionKind      `json:"kind"`
	Bindings []ActionBinding `json:"bindings,omitempty"`
	SetBlock []ActionBinding `json:"set_block,omitempty"` // `modify` only
	Span     Span            `json:"span"`
}

// RuleDecl models `rule <Name> [priority N] [tag "..."]* { ... }`.
type RuleDecl struct {
	Name       string        `json:"name"`
	Priority   int           `json:"priority"`
	Tags       []string      `json:"tags,omitempty"`
	KillSwitch bool          `json:"kill_switch,omitempty"`
	Requires   []string      `json:"requires,omitempty"`
	Excludes   []string      `json:"excludes,omitempty"`
	Rollout    RolloutSpec   `json:"rollout,omitempty"`
	Segment    string        `json:"segment,omitempty"`
	Cond       Expr          `json:"cond,omitempty"`
	Then       ActionClause  `json:"then"`
	Otherwise  *ActionClause `json:"otherwise,omitempty"`
	Span       Span          `json:"span"`
}

// StrategyCandidate models one ordered branch of a `strategy` declaration.
type StrategyCandidate struct {
	KillSwitch bool         `json:"kill_switch,omitempty"`
	Rollout    RolloutSpec  `json:"rollout,omitempty"`
	Segment    string       `json:"segment,omitempty"`
	Cond       Expr         `json:"cond,omitempty"` // nil for unconditional `else`
	IsElse     bool         `json:"is_else,omitempty"`
	Then       ActionClause `json:"then"`
	Span       Span         `json:"span"`
}

// StrategyDecl models `strategy <Name> [returns <Outcome>] { ... }`.
type StrategyDecl struct {
	Name       string              `json:"name"`
	Returns    string              `json:"returns,omitempty"`
	Candidates []StrategyCandidate `json:"candidates"`
	Span       Span                `json:"span"`
}

// FlagVariant models `variant "<name>" { ... }`.
type FlagVariant struct {
	Name     string          `json:"name"`
	Bindings []ActionBinding `json:"bindings,omitempty"`
	Span     Span            `json:"span"`
}

// SplitWeight models `<variant>: <weight>` inside a flag `split` block.
type SplitWeight struct {
	Variant string `json:"variant"`
	Weight  int    `json:"weight"`
}

// FlagRule models one targeting rule inside a `flag` declaration.
type FlagRule struct {
	IsElse  bool          `json:"is_else,omitempty"`
	Rollout RolloutSpec   `json:"rollout,omitempty"`
	Segment string        `json:"segment,omitempty"`
	Cond    Expr          `json:"cond,omitempty"`
	Variant string        `json:"variant,omitempty"`
	Split   []SplitWeight `json:"split,omitempty"`
	Span    Span          `json:"span"`
}

// FlagDecl models `flag <Name> [type boolean|multivariate] [default <val>] [kill_switch] { ... }`.
type FlagDecl struct {
	Name       string            `json:"name"`
	FlagType   string            `json:"flag_type"` // "boolean" | "multivariate"
	Default    string            `json:"default"`
	KillSwitch bool              `json:"kill_switch,omitempty"`
	Meta       map[string]string `json:"meta,omitempty"`
	Requires   []string          `json:"requires,omitempty"`
	Variants   []FlagVariant     `json:"variants,omitempty"`
	Defaults   []ActionBinding   `json:"defaults,omitempty"`
	Rules      []FlagRule        `json:"rules,omitempty"`
	Span       Span              `json:"span"`
}

// ExpertRuleDecl models `expert rule <Name> [priority N] [no_loop] [stable] [per_fact] ... { ... }`.
type ExpertRuleDecl struct {
	Name            string       `json:"name"`
	Priority        int          `json:"priority"`
	Tags            []string     `json:"tags,omitempty"`
	KillSwitch      bool         `json:"kill_switch,omitempty"`
	NoLoop          bool         `json:"no_loop,omitempty"`
	Stable          bool         `json:"stable,omitempty"`
	PerFact         bool         `json:"per_fact,omitempty"`
	CooldownNs      int64        `json:"cooldown_ns,omitempty"`
	DebounceNs      int64        `json:"debounce_ns,omitempty"`
	ForNs           int64        `json:"for_ns,omitempty"`
	WithinNs        int64        `json:"within_ns,omitempty"`
	StableForCycles int          `json:"stable_for_cycles,omitempty"`
	ActivationGroup string       `json:"activation_group,omitempty"`
	Requires        []string     `json:"requires,omitempty"`
	Excludes        []string     `json:"excludes,omitempty"`
	Segment         string       `json:"segment,omitempty"`
	Cond            Expr         `json:"cond,omitempty"`
	AnyFactVar      string       `json:"any_fact_var,omitempty"`
	AnyFactSchema   string       `json:"any_fact_schema,omitempty"`
	AnyFactPred     Expr         `json:"any_fact_pred,omitempty"`
	Then            ActionClause `json:"then"`
	Span            Span         `json:"span"`
}

// ArbiterHandler models `on <Outcome|*> [where <expr>] <kind> [<target>]`.
type ArbiterHandler struct {
	Outcome string `json:"outcome"`
	Kind    string `json:"kind"`
	Target  string `json:"target,omitempty"`
	Span    Span   `json:"span"`
}

// ArbiterDecl models `arbiter <Name> { ... }`.
type ArbiterDecl struct {
	Name     string           `json:"name"`
	Trigger  string           `json:"trigger,omitempty"`
	Sources  []string         `json:"sources,omitempty"`
	Handlers []ArbiterHandler `json:"handlers,omitempty"`
	Span     Span             `json:"span"`
}

// ── Expressions ───────────────────────────────────────────────────────────────

// Expr is implemented by all Arbiter DSL expression AST nodes.
type Expr interface {
	exprSpan() Span
}

type BoolLit struct {
	Val  bool
	Span Span
}

func (e *BoolLit) exprSpan() Span { return e.Span }

type IntLit struct {
	Val  int64
	Span Span
}

func (e *IntLit) exprSpan() Span { return e.Span }

// MoneyLit stores exact fixed-point Dec128 micro-units ($1.00 == 1_000_000).
type MoneyLit struct {
	Micros   int64
	Currency string // e.g. "USD", "EUR", "" for bare `$`
	Raw      string
	Span     Span
}

func (e *MoneyLit) exprSpan() Span { return e.Span }

// BpsLit stores basis points (e.g. `250 bps` == 250; 10_000 bps == 100%).
type BpsLit struct {
	Bps  int64
	Span Span
}

func (e *BpsLit) exprSpan() Span { return e.Span }

// DurationLit stores physical nanoseconds (`500ms`, `30s`, `5m`, `1h`/`1hr`, `7d`).
type DurationLit struct {
	Nanos int64
	Raw   string
	Span  Span
}

func (e *DurationLit) exprSpan() Span { return e.Span }

// FloatLit stores a decimal literal (e.g. 0.95) scaled to exact micro-units (950_000).
type FloatLit struct {
	Val    float64
	Micros int64
	Raw    string
	Span   Span
}

func (e *FloatLit) exprSpan() Span { return e.Span }

type StringLit struct {
	Val  string
	Span Span
}

func (e *StringLit) exprSpan() Span { return e.Span }

type ListLit struct {
	Elems []Expr
	Span  Span
}

func (e *ListLit) exprSpan() Span { return e.Span }

// FieldRef represents a dotted field path (`tx.amount`) or bare identifier (`VIP_THRESHOLD`).
type FieldRef struct {
	Path string
	Span Span
}

func (e *FieldRef) exprSpan() Span { return e.Span }

type UnaryExpr struct {
	Op      string // "!", "not", "-"
	Operand Expr
	Span    Span
}

func (e *UnaryExpr) exprSpan() Span { return e.Span }

type BinaryExpr struct {
	Op    string // "or", "and", "==", "!=", "<", "<=", ">", ">=", "+", "-", "*", "/", "%", "in", "not in", "starts_with", "ends_with"
	Left  Expr
	Right Expr
	Span  Span
}

func (e *BinaryExpr) exprSpan() Span { return e.Span }

// AnyFactExpr models `any tx in facts.Transaction { tx.amount > 1000 USD }`.
type AnyFactExpr struct {
	Var    string
	Schema string
	Pred   Expr
	Span   Span
}

func (e *AnyFactExpr) exprSpan() Span { return e.Span }
