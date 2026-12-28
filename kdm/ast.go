// Package kdm implements Kuda Markup (.kdm): a compiled, zero-VDOM,
// compile-time-safe, capability-gated UI markup language featuring scoped CSS,
// declarative control flow (@if, @for key={...}, @match), zero-byte client
// JS/WASM on static pages, and sub-2 KiB freestanding WASM32 + binary GSXM
// DOM patch bundles for interactive @island components.
package kdm

import "github.com/odvcencio/kuda/ir"

// File is the parsed AST of a single .kdm source file.
type File struct {
	Filename string
	Package  string
	Imports  []ImportDecl
	// Kuda declarations retain source for the ordinary language frontend and formatter.
	KudaDecls  []string
	Uses       []ir.UsesRow
	Actions    []*ActionDecl
	Components []*ComponentDecl
	Styles     []*StyleBlock
	KDModules  map[string]*KDModule
	inputs     []sourceInput
	entrySHA   string
	Span       ir.Pos
}

// ActionDecl represents a progressive server action (`@action func Name(...) uses ... { ... }`).
type ActionDecl struct {
	Pub      bool
	Name     string
	Params   []Param
	RetType  string
	Fallible bool
	Uses     []ir.UsesRow
	Body     []Stmt
	Span     ir.Pos
}

// ImportDecl represents an import statement in a .kdm file.
type ImportDecl struct {
	Alias    string
	Path     string
	IsModule bool
	Span     ir.Pos
}

// ComponentDecl represents a static component or interactive @island declaration.
type ComponentDecl struct {
	Pub       bool
	Island    bool
	Stream    bool
	Name      string
	Params    []Param
	Uses      []ir.UsesRow
	Decls     []IslandDecl
	Body      []Node
	Styles    []*StyleBlock
	ScopeHash string // deterministic 8-hex [data-kd-s="<hash>"] scope token
	sourcePkg string // originating package for imported child components
	imported  bool   // true when merged from an imported .kdm file
	Span      ir.Pos
}

// Param represents a typed component or function parameter.
type Param struct {
	Name     string
	TypeName string
	Default  Expr
	Span     ir.Pos
}

// IslandDecl is a declaration inside a component body (signal, derived, or func).
type IslandDecl interface {
	islandDeclNode()
	DeclSpan() ir.Pos
}

// SignalDecl declares reactive island state: `signal count: i64 = initial`
type SignalDecl struct {
	Name     string
	TypeName string
	Init     Expr
	Span     ir.Pos
}

func (*SignalDecl) islandDeclNode()    {}
func (d *SignalDecl) DeclSpan() ir.Pos { return d.Span }

// DerivedDecl declares a reactive derived binding: `derived doubled: i64 = count * 2`
type DerivedDecl struct {
	Name     string
	TypeName string
	Expr     Expr
	Span     ir.Pos
}

func (*DerivedDecl) islandDeclNode()    {}
func (d *DerivedDecl) DeclSpan() ir.Pos { return d.Span }

// ContractSpec declares a handler precondition (`@requires`) or postcondition (`@ensures`).
type ContractSpec struct {
	Kind string // "requires" | "ensures"
	Expr Expr
	Span ir.Pos
}

// InvariantDecl declares a component safety invariant: `@invariant(<bool_expr>)`.
type InvariantDecl struct {
	Expr Expr
	Span ir.Pos
}

func (*InvariantDecl) islandDeclNode()    {}
func (d *InvariantDecl) DeclSpan() ir.Pos { return d.Span }

// EventuallyDecl declares a temporal liveness property: `@eventually(<bool_expr>)`.
type EventuallyDecl struct {
	Expr Expr
	Span ir.Pos
}

func (*EventuallyDecl) islandDeclNode()    {}
func (d *EventuallyDecl) DeclSpan() ir.Pos { return d.Span }

// FairDecl declares weak fairness on a handler: `@fair(<handler_name>)`.
type FairDecl struct {
	Handler string
	Span    ir.Pos
}

func (*FairDecl) islandDeclNode()    {}
func (d *FairDecl) DeclSpan() ir.Pos { return d.Span }

// FnDecl declares an inline Kuda event handler or helper function inside an @island.
type FnDecl struct {
	Pub      bool
	Name     string
	Params   []Param
	RetType  string
	Fallible bool
	Uses     []ir.UsesRow
	Specs    []ContractSpec
	Body     []Stmt
	Span     ir.Pos
}

func (*FnDecl) islandDeclNode()    {}
func (d *FnDecl) DeclSpan() ir.Pos { return d.Span }

// Stmt is a statement inside an inline Kuda func handler.
type Stmt interface {
	stmtNode()
	StmtSpan() ir.Pos
}

// LetStmt represents `let x: i64 = expr` or `var x: i64 = expr` (Mutable=true for var).
type LetStmt struct {
	Mutable  bool
	Name     string
	TypeName string
	Init     Expr
	Span     ir.Pos
}

func (*LetStmt) stmtNode()          {}
func (s *LetStmt) StmtSpan() ir.Pos { return s.Span }

// GuardStmt represents `guard cond else { ... }`.
type GuardStmt struct {
	Cond Expr
	Else []Stmt
	Span ir.Pos
}

func (*GuardStmt) stmtNode()          {}
func (s *GuardStmt) StmtSpan() ir.Pos { return s.Span }

// AssignStmt represents `target = expr`
type AssignStmt struct {
	Target string
	Op     string // "=", "+=", "-=", "*=", "/="
	Val    Expr
	Span   ir.Pos
}

func (*AssignStmt) stmtNode()          {}
func (s *AssignStmt) StmtSpan() ir.Pos { return s.Span }

// IfStmt represents `if (cond) { ... } else { ... }` inside an inline func.
type IfStmt struct {
	Cond Expr
	Then []Stmt
	Else []Stmt
	Span ir.Pos
}

func (*IfStmt) stmtNode()          {}
func (s *IfStmt) StmtSpan() ir.Pos { return s.Span }

// ReturnStmt represents `return [expr]`
type ReturnStmt struct {
	Val  Expr
	Span ir.Pos
}

func (*ReturnStmt) stmtNode()          {}
func (s *ReturnStmt) StmtSpan() ir.Pos { return s.Span }

// ExprStmt represents a standalone expression statement inside an inline func.
type ExprStmt struct {
	Expr Expr
	Span ir.Pos
}

func (*ExprStmt) stmtNode()          {}
func (s *ExprStmt) StmtSpan() ir.Pos { return s.Span }

// Expr is a pure expression used in interpolations, attributes, conditions,
// signals, derived bindings, and inline Kuda func handlers.
type Expr interface {
	exprNode()
	ExprSpan() ir.Pos
}

// IdentExpr represents an identifier (dotted module symbols like `plan9.open` parse as MemberExpr).
type IdentExpr struct {
	Name string
	Span ir.Pos
}

func (*IdentExpr) exprNode()          {}
func (e *IdentExpr) ExprSpan() ir.Pos { return e.Span }

// IntLitExpr represents a decimal or hexadecimal integer literal.
type IntLitExpr struct {
	Raw  string
	Val  int64
	Span ir.Pos
}

func (*IntLitExpr) exprNode()          {}
func (e *IntLitExpr) ExprSpan() ir.Pos { return e.Span }

// FloatLitExpr represents a floating-point literal.
type FloatLitExpr struct {
	Raw  string
	Val  float64
	Span ir.Pos
}

func (*FloatLitExpr) exprNode()          {}
func (e *FloatLitExpr) ExprSpan() ir.Pos { return e.Span }

// StrLitExpr represents a quoted string literal (decoded value in Val).
type StrLitExpr struct {
	Val  string
	Span ir.Pos
}

func (*StrLitExpr) exprNode()          {}
func (e *StrLitExpr) ExprSpan() ir.Pos { return e.Span }

// BoolLitExpr represents `true` or `false`.
type BoolLitExpr struct {
	Val  bool
	Span ir.Pos
}

func (*BoolLitExpr) exprNode()          {}
func (e *BoolLitExpr) ExprSpan() ir.Pos { return e.Span }

// UnaryExpr represents `-x` or `!x`.
type UnaryExpr struct {
	Op      string
	Operand Expr
	Span    ir.Pos
}

func (*UnaryExpr) exprNode()          {}
func (e *UnaryExpr) ExprSpan() ir.Pos { return e.Span }

// BinaryExpr represents a binary operator expression.
type BinaryExpr struct {
	Op    string
	Left  Expr
	Right Expr
	Span  ir.Pos
}

func (*BinaryExpr) exprNode()          {}
func (e *BinaryExpr) ExprSpan() ir.Pos { return e.Span }

// MemberExpr represents `base.field`.
type MemberExpr struct {
	Base  Expr
	Field string
	Span  ir.Pos
}

func (*MemberExpr) exprNode()          {}
func (e *MemberExpr) ExprSpan() ir.Pos { return e.Span }

// IndexExpr represents `base[index]`.
type IndexExpr struct {
	Base  Expr
	Index Expr
	Span  ir.Pos
}

func (*IndexExpr) exprNode()          {}
func (e *IndexExpr) ExprSpan() ir.Pos { return e.Span }

// CallExpr represents `callee(args...)`.
type CallExpr struct {
	Callee Expr
	Args   []Expr
	Span   ir.Pos
}

func (*CallExpr) exprNode()          {}
func (e *CallExpr) ExprSpan() ir.Pos { return e.Span }

// ParenExpr represents `(expr)`.
type ParenExpr struct {
	Inner Expr
	Span  ir.Pos
}

func (*ParenExpr) exprNode()          {}
func (e *ParenExpr) ExprSpan() ir.Pos { return e.Span }

// Node is a markup AST node inside a component body.
type Node interface {
	markupNode()
	NodeSpan() ir.Pos
}

// TextNode represents literal text between tags/expressions.
type TextNode struct {
	Text string
	Span ir.Pos
}

func (*TextNode) markupNode()        {}
func (n *TextNode) NodeSpan() ir.Pos { return n.Span }

// ExprNode represents dynamic `{expr}` interpolation in markup position.
type ExprNode struct {
	Expr Expr
	Span ir.Pos
}

func (*ExprNode) markupNode()        {}
func (n *ExprNode) NodeSpan() ir.Pos { return n.Span }

// Attr represents an HTML/component attribute or typed `@event={handler}` binding.
type Attr struct {
	Name       string // for @click.prevent, Name is "click"
	Modifiers  []string
	IsBool     bool
	IsEvent    bool   // true for `@click={handler}`
	IsRawEvent bool   // true for `onclick="..."` (rejected by KD6001)
	IsExpr     bool   // true for `attr={expr}`
	StrVal     string // for string literal attr
	ExprVal    Expr   // for `{expr}` or `@event={handler}`
	Span       ir.Pos
}

// ElemNode represents an HTML element or component invocation tag.
type ElemNode struct {
	Tag         string
	Attrs       []Attr
	Children    []Node
	SelfClosing bool
	Span        ir.Pos
}

func (*ElemNode) markupNode()        {}
func (n *ElemNode) NodeSpan() ir.Pos { return n.Span }

// IsComponentTag reports whether name starts with an ASCII uppercase letter.
func IsComponentTag(name string) bool {
	return len(name) > 0 && name[0] >= 'A' && name[0] <= 'Z'
}

// IfBranch is one `@if (cond) { ... }` or `@else if (cond) { ... }` branch.
type IfBranch struct {
	Cond Expr
	Body []Node
	Span ir.Pos
}

// IfNode represents `@if (cond) { ... } @else if (...) { ... } @else { ... }`.
type IfNode struct {
	Branches []IfBranch
	Else     []Node
	Span     ir.Pos
}

func (*IfNode) markupNode()        {}
func (n *IfNode) NodeSpan() ir.Pos { return n.Span }

// ForNode represents `@for (item in items) key={item.id} { ... }`.
type ForNode struct {
	ItemVar  string
	IndexVar string
	Iter     Expr
	Key      Expr
	Body     []Node
	Span     ir.Pos
}

func (*ForNode) markupNode()        {}
func (n *ForNode) NodeSpan() ir.Pos { return n.Span }

// MatchArm is one arm of `@match (expr) { Variant(x) => { ... }, _ => { ... } }`.
type MatchArm struct {
	Wildcard bool
	Variant  string
	BindVars []string
	Literal  Expr // optional literal pattern (string/int/bool)
	Body     []Node
	Span     ir.Pos
}

// MatchNode represents `@match (expr) { ... }`.
type MatchNode struct {
	enum *ir.EnumDef
	Expr Expr
	Arms []MatchArm
	Span ir.Pos
}

func (*MatchNode) markupNode()        {}
func (n *MatchNode) NodeSpan() ir.Pos { return n.Span }

// StyleBlock represents a first-class `<style>...</style>` block inside .kdm.
type StyleBlock struct {
	RawCSS    string
	ScopedCSS string
	Span      ir.Pos
}

func (*StyleBlock) markupNode()        {}
func (n *StyleBlock) NodeSpan() ir.Pos { return n.Span }

// FormatExpr renders e as canonical Kuda expression syntax.
func FormatExpr(e Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *IdentExpr:
		return x.Name
	case *IntLitExpr:
		return x.Raw
	case *FloatLitExpr:
		return x.Raw
	case *StrLitExpr:
		return quoteStr(x.Val)
	case *BoolLitExpr:
		if x.Val {
			return "true"
		}
		return "false"
	case *UnaryExpr:
		if x.Op == "?" {
			return FormatExpr(x.Operand) + "?"
		}
		return x.Op + FormatExpr(x.Operand)
	case *BinaryExpr:
		return FormatExpr(x.Left) + " " + x.Op + " " + FormatExpr(x.Right)
	case *MemberExpr:
		return FormatExpr(x.Base) + "." + x.Field
	case *IndexExpr:
		return FormatExpr(x.Base) + "[" + FormatExpr(x.Index) + "]"
	case *CallExpr:
		out := FormatExpr(x.Callee) + "("
		for i, a := range x.Args {
			if i > 0 {
				out += ", "
			}
			out += FormatExpr(a)
		}
		return out + ")"
	case *ParenExpr:
		return "(" + FormatExpr(x.Inner) + ")"
	default:
		return ""
	}
}
