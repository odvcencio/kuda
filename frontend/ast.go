// Package frontend implements Kuda's CST->AST parser (over gotreesitter/taproot/walk
// and taproot/diag), static semantic & capability/memory checker, Typed MIR lowering,
// canonical zero-config formatter (`kuda fmt`), and transparent explainer (`kuda explain`).
package frontend

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/ir"
)

// IsExportedName reports whether name is exported across packages using
// Go-style capitalization (uppercase first Unicode letter).
func IsExportedName(name string) bool {
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

// RenderDiagnostics renders one or more taproot/diag diagnostics against src.
func RenderDiagnostics(src []byte, diags []diag.Diagnostic) string {
	var b strings.Builder
	for i, d := range diags {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(diag.Render(src, d))
	}
	return b.String()
}

// DiagnosticError wraps a slice of structured diagnostics as a Go error.
type DiagnosticError struct {
	Src   []byte
	Diags []diag.Diagnostic
}

func (e *DiagnosticError) Error() string {
	if len(e.Diags) == 0 {
		return "compilation failed"
	}
	return strings.TrimRight(RenderDiagnostics(e.Src, e.Diags), "\n")
}

// File is the parsed AST of one Kuda (`.kd`) source file.
type File struct {
	Filename   string
	Src        []byte
	Package    string
	PkgPos     ir.Pos
	Comments   []Comment
	Imports    []*ImportDecl
	Caps         []*CapDecl
	Capabilities []*CapabilityDecl
	Consts     []*ConstDecl
	Globals    []*GlobalDecl
	Aliases    []*TypeAliasDecl
	Structs    []*StructDecl
	Enums      []*EnumDecl
	Traits     []*TraitDecl
	Impls      []*ImplDecl
	Externs    []*ExternDecl
	Funcs      []*FnDecl
	Verifies   []*VerifyDecl
	Suites     []*SuiteDecl
	Tables     []*TableDecl
	Properties []*PropertyDecl
	// Decls preserves source declaration order for canonical formatting & explain.
	Decls []Decl
}

// Comment records a preserved source comment for formatting.
type Comment struct {
	Pos  ir.Pos
	Text string
}

// Decl is implemented by all top-level AST declarations.
type Decl interface {
	DeclPos() ir.Pos
	DeclEndPos() ir.Pos
}

type ImportDecl struct {
	Pos    ir.Pos
	EndPos ir.Pos
	Path   string
	IsStr  bool
	Items  []string // non-empty for grouped imports `foo.{a, b}`
	Alias  string
}

func (d *ImportDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *ImportDecl) DeclEndPos() ir.Pos { return d.EndPos }

type Attr struct {
	Pos  ir.Pos
	Name string
	Args []AttrArg
}

type AttrArg struct {
	Pos     ir.Pos
	Key     string // empty for positional args
	Op      string // "=", "==", "<=", etc. when Key != ""
	Value   string // raw text of value (identifier, literal, or cap_path)
	IsStr   bool
	IsInt   bool
	IsIdent bool
	IsPath  bool
}

type UsesDecl struct {
	Pos  ir.Pos
	Path string
	Mode string // "", "ro", "wo", "rw", "ctl", "stat", "none"
}

type TypeParam struct {
	Pos       ir.Pos
	Name      string
	Bounds    []string // e.g. ["Ord", "Eq"] for `T: Ord + Eq`
	IsConst   bool     // true for `const N: usize`
	ConstType *TypeRef // type after `:` when IsConst is true
}

func (tp TypeParam) String() string {
	if tp.IsConst {
		return fmt.Sprintf("const %s: %s", tp.Name, tp.ConstType.String())
	}
	if len(tp.Bounds) > 0 {
		return fmt.Sprintf("%s: %s", tp.Name, strings.Join(tp.Bounds, " + "))
	}
	return tp.Name
}

// ErrorUnionType represents an unboxed typed error union `T ! E` or `T ! (A | B)`.
type ErrorUnionType struct {
	Pos      ir.Pos
	OkType   *TypeRef
	ErrTypes []*TypeRef
}

func (e *ErrorUnionType) String() string {
	if e == nil {
		return "void"
	}
	ok := e.OkType.String()
	if len(e.ErrTypes) == 1 {
		return ok + " ! " + e.ErrTypes[0].String()
	}
	parts := make([]string, len(e.ErrTypes))
	for i, et := range e.ErrTypes {
		parts[i] = et.String()
	}
	return fmt.Sprintf("%s ! (%s)", ok, strings.Join(parts, " | "))
}

// GenericArgKind distinguishes type and compile-time integer generic arguments.
type GenericArgKind uint8

const (
	GenericArgType GenericArgKind = iota
	GenericArgConst
)

// GenericArg represents one syntactic or evaluated generic argument.
type GenericArg struct {
	Kind  GenericArgKind
	Type  *TypeRef
	Value int64
	Expr  Expr
	Pos   ir.Pos
}

type TypeRef struct {
	Pos           ir.Pos
	Kind          string // "prim", "named", "slice", "array", "ptr", "ref", "opt", "err", "err_union", "chan", "generic", "const_int"
	Name          string
	Mutable       bool
	ArrayLen      uint32
	ArrayLenConst string // non-empty for `[CONST]T` array lengths
	ArrayLenExpr  Expr   // non-nil for arithmetic array lengths like `[1+(N-1)/64]u64`
	ConstVal      uint64 // literal value for `const_int` generic arguments
	ConstExpr     Expr   // non-nil for `{dim_sum}` const generic arguments
	Elem          *TypeRef
	ErrUnion      *ErrorUnionType // populated when Kind == "err_union"
	Args          []*TypeRef      // for generic types like Idx<Node> or Mat<f32, 2, 3>
}

func (t *TypeRef) String() string {
	if t == nil {
		return "void"
	}
	switch t.Kind {
	case "slice":
		if t.Mutable {
			return "[]mut " + t.Elem.String()
		}
		return "[]" + t.Elem.String()
	case "array":
		if t.ArrayLenExpr != nil {
			return fmt.Sprintf("[%s]%s", formatExpr(t.ArrayLenExpr), t.Elem.String())
		}
		if t.ArrayLenConst != "" {
			return fmt.Sprintf("[%s]%s", t.ArrayLenConst, t.Elem.String())
		}
		return fmt.Sprintf("[%d]%s", t.ArrayLen, t.Elem.String())
	case "ptr":
		if t.Mutable {
			return "*mut " + t.Elem.String()
		}
		return "*" + t.Elem.String()
	case "ref":
		if t.Mutable {
			return "&mut " + t.Elem.String()
		}
		return "&" + t.Elem.String()
	case "opt":
		return "?" + t.Elem.String()
	case "err":
		return "!" + t.Elem.String()
	case "err_union":
		if t.ErrUnion != nil {
			return t.ErrUnion.String()
		}
		return "!" + t.Elem.String()
	case "const_int":
		if t.ConstExpr != nil {
			return "{" + formatExpr(t.ConstExpr) + "}"
		}
		return t.Name
	case "chan":
		return "chan<" + t.Elem.String() + ">"
	case "tuple":
		parts := make([]string, len(t.Args))
		for i, a := range t.Args {
			parts[i] = a.String()
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case "generic":
		parts := make([]string, len(t.Args))
		for i, a := range t.Args {
			parts[i] = a.String()
		}
		return fmt.Sprintf("%s<%s>", t.Name, strings.Join(parts, ", "))
	default:
		return t.Name
	}
}

type ConstDecl struct {
	Pos     ir.Pos
	EndPos  ir.Pos
	Attrs   []Attr
	Pub     bool
	Name    string
	TypeRef *TypeRef
	Value   Expr
}

func (d *ConstDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *ConstDecl) DeclEndPos() ir.Pos { return d.EndPos }

type GlobalDecl struct {
	Pos     ir.Pos
	EndPos  ir.Pos
	Attrs   []Attr
	Pub     bool
	Name    string
	TypeRef *TypeRef
	Value   Expr
}

func (d *GlobalDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *GlobalDecl) DeclEndPos() ir.Pos { return d.EndPos }

type TypeAliasDecl struct {
	Pos            ir.Pos
	EndPos         ir.Pos
	Attrs          []Attr
	Pub            bool
	Name           string
	TypeParams     []string
	TypeParamSpecs []TypeParam
	TypeRef        *TypeRef
}

func (d *TypeAliasDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *TypeAliasDecl) DeclEndPos() ir.Pos { return d.EndPos }

type CapDecl struct {
	Pos       ir.Pos
	EndPos    ir.Pos
	Attrs     []Attr
	Pub       bool
	Name      string
	MountPath string
	Entries   []CapEntryDecl
}

func (d *CapDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *CapDecl) DeclEndPos() ir.Pos { return d.EndPos }

type CapEntryDecl struct {
	Pos     ir.Pos
	Kind    string // "file" or "dir"
	Name    string
	Mode    string
	TypeRef *TypeRef
}

type CapabilityDecl struct {
	Pos     ir.Pos
	EndPos  ir.Pos
	Attrs   []Attr
	Pub     bool
	Name    string
	Methods []CapabilityMethod
}

func (d *CapabilityDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *CapabilityDecl) DeclEndPos() ir.Pos { return d.EndPos }

type CapabilityMethod struct {
	Pos    ir.Pos
	Name   string
	Params []ParamDecl
	Ret    *TypeRef
}

type StructDecl struct {
	Pos            ir.Pos
	EndPos         ir.Pos
	Attrs          []Attr
	Pub            bool
	IsLinear       bool
	Name           string
	TypeParams     []string
	TypeParamSpecs []TypeParam
	Fields         []FieldDecl
}

func (d *StructDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *StructDecl) DeclEndPos() ir.Pos { return d.EndPos }

type FieldDecl struct {
	Pos     ir.Pos
	Attrs   []Attr
	Pub     bool
	Name    string
	TypeRef *TypeRef
	Default Expr
}

type EnumDecl struct {
	Pos            ir.Pos
	EndPos         ir.Pos
	Attrs          []Attr
	Pub            bool
	IsLinear       bool
	Name           string
	TypeParams     []string
	TypeParamSpecs []TypeParam
	Repr           string // optional `: u8`
	Variants       []EnumVariantDecl
}

func (d *EnumDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *EnumDecl) DeclEndPos() ir.Pos { return d.EndPos }

type TraitDecl struct {
	Pos            ir.Pos
	EndPos         ir.Pos
	Attrs          []Attr
	Pub            bool
	Name           string
	TypeParams     []string
	TypeParamSpecs []TypeParam
	Bounds         []string // optional supertrait bounds
	Methods        []*FnDecl
}

func (d *TraitDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *TraitDecl) DeclEndPos() ir.Pos { return d.EndPos }

type ImplDecl struct {
	Pos            ir.Pos
	EndPos         ir.Pos
	Attrs          []Attr
	Pub            bool
	TypeParams     []string
	TypeParamSpecs []TypeParam
	Trait          *TypeRef // nil for inherent `impl Target { ... }`
	Target         *TypeRef
	Methods        []*FnDecl
}

func (d *ImplDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *ImplDecl) DeclEndPos() ir.Pos { return d.EndPos }

type EnumVariantDecl struct {
	Pos          ir.Pos
	Attrs        []Attr
	Name         string
	Discriminant Expr // optional explicit discriminant
	TupleTypes   []*TypeRef
	RecordFields []FieldDecl
}

type ParamDecl struct {
	Pos     ir.Pos
	Mutable bool
	Name    string
	TypeRef *TypeRef
}

type ExternDecl struct {
	Pos     ir.Pos
	EndPos  ir.Pos
	Attrs   []Attr
	Pub     bool
	ABI     string
	Name    string
	Params  []ParamDecl
	RetType *TypeRef
	Uses    []UsesDecl
}

func (d *ExternDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *ExternDecl) DeclEndPos() ir.Pos { return d.EndPos }

type FnDecl struct {
	BenchName      string // nonempty for a named benchmark (private harness entry)
	Pos            ir.Pos
	EndPos         ir.Pos
	Attrs          []Attr
	Pub            bool
	Receiver       *ParamDecl // non-nil for inherent receiver methods `fn (self: &T) name(...)`
	Name           string
	TypeParams     []string
	TypeParamSpecs []TypeParam
	Params         []ParamDecl
	RetType        *TypeRef
	Fallible       bool // true for `func name() !` shorthand (`!void`)
	Uses           []UsesDecl
	Body           *Block // nil for forward declaration ending in `;`
}

func (d *FnDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *FnDecl) DeclEndPos() ir.Pos { return d.EndPos }

type VerifyDecl struct {
	Pos    ir.Pos
	EndPos ir.Pos
	Attrs  []Attr
	Pub    bool
	IsTest bool // true for `test`, false for `verify`
	Name   string
	Params []ParamDecl
	Uses   []UsesDecl
	Body   *Block
}

func (d *VerifyDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *VerifyDecl) DeclEndPos() ir.Pos { return d.EndPos }

type SuiteDecl struct {
	Pos, EndPos ir.Pos
	OriginID    uint64
	Tier, Name  string
	Attrs       []Attr
	Uses        []UsesDecl
	Hooks       []*HookDecl
	Scenarios   []*ScenarioDecl
	Stmts       []Stmt
	Tail        Expr
}

func (d *SuiteDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *SuiteDecl) DeclEndPos() ir.Pos { return d.EndPos }

type ScenarioDecl struct {
	Pos, EndPos ir.Pos
	OriginID    uint64
	Kind, Name  string
	Attrs       []Attr
	Hooks       []*HookDecl
	Scenarios   []*ScenarioDecl
	Stmts       []Stmt
	Tail        Expr
}

type HookDecl struct {
	Pos, EndPos   ir.Pos
	OriginID      uint64
	Timing, Scope string
	Body          *Block
}

type TableDecl struct {
	Pos, EndPos ir.Pos
	OriginID    uint64
	Name        string
	Attrs       []Attr
	Rows        []TableRow
	RowParam    string
	Body        *Block
}

func (d *TableDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *TableDecl) DeclEndPos() ir.Pos { return d.EndPos }

type TableRow struct {
	Pos, EndPos ir.Pos
	OriginID    uint64
	Fields      []FieldInit
}

type PropertyDecl struct {
	Pos, EndPos ir.Pos
	OriginID    uint64
	Name        string
	Attrs       []Attr
	Params      []ParamDecl
	Uses        []UsesDecl
	Body        *Block
}

func (d *PropertyDecl) DeclPos() ir.Pos    { return d.Pos }
func (d *PropertyDecl) DeclEndPos() ir.Pos { return d.EndPos }

type AssertStmt struct {
	Pos, EndPos ir.Pos
	OriginID    uint64
	Negated     bool
	Expr        Expr
	Pattern     []FieldInit
	Matcher     *CallExpr
}

func (s *AssertStmt) StmtPos() ir.Pos { return s.Pos }

// ── Statements ────────────────────────────────────────────────────────────────

type Block struct {
	Pos   ir.Pos
	Stmts []Stmt
	Tail  Expr // optional trailing expression without semicolon
}

func (b *Block) StmtPos() ir.Pos { return b.Pos }

type Stmt interface {
	StmtPos() ir.Pos
}

type TuplePattern struct {
	Pos   ir.Pos
	Names []string
}

type LetStmt struct {
	Pos     ir.Pos
	Mutable bool
	IsVar   bool
	Name    string
	Pattern *TuplePattern
	TypeRef *TypeRef
	Value   Expr
}

func (s *LetStmt) StmtPos() ir.Pos { return s.Pos }

type ReturnStmt struct {
	Pos   ir.Pos
	Value Expr
}

func (s *ReturnStmt) StmtPos() ir.Pos { return s.Pos }

type FailStmt struct {
	Pos   ir.Pos
	Value Expr
}

func (s *FailStmt) StmtPos() ir.Pos { return s.Pos }

type DeferStmt struct {
	ErrOnly bool
	Pos     ir.Pos
	Body    *Block
	Expr    Expr
}

func (s *DeferStmt) StmtPos() ir.Pos { return s.Pos }

type ArenaStmt struct {
	Pos      ir.Pos
	Name     string
	Capacity Expr
	Body     *Block
}

func (s *ArenaStmt) StmtPos() ir.Pos { return s.Pos }

type RforkStmt struct {
	Pos   ir.Pos
	Flags Expr
	Body  *Block
}

func (s *RforkStmt) StmtPos() ir.Pos { return s.Pos }

type MountStmt struct {
	Pos    ir.Pos
	IsBind bool // true for `bind(...)`, false for `mount(...)`
	Source Expr
	Target Expr
	Flags  Expr
}

func (s *MountStmt) StmtPos() ir.Pos { return s.Pos }

type WhileStmt struct {
	Pos  ir.Pos
	Cond Expr
	Body *Block
}

func (s *WhileStmt) StmtPos() ir.Pos { return s.Pos }

type ForStmt struct {
	Pos       ir.Pos
	Index     string // optional index var for `for i, x in iter`
	Item      string
	Pattern   *TuplePattern
	IsRange   bool
	IsPar     bool // true for `par for ...`
	Inclusive bool
	Start     Expr
	End       Expr
	Iter      Expr
	Body      *Block
}

func (s *ForStmt) StmtPos() ir.Pos { return s.Pos }

type GuardStmt struct {
	Pos  ir.Pos
	Cond Expr
	Else *Block
}

func (s *GuardStmt) StmtPos() ir.Pos { return s.Pos }

type BreakStmt struct{ Pos ir.Pos }

func (s *BreakStmt) StmtPos() ir.Pos { return s.Pos }

type ContinueStmt struct{ Pos ir.Pos }

func (s *ContinueStmt) StmtPos() ir.Pos { return s.Pos }

type AssignStmt struct {
	Pos    ir.Pos
	Target Expr
	Op     string // "=", "+=", etc.
	Value  Expr
}

func (s *AssignStmt) StmtPos() ir.Pos { return s.Pos }

type SendStmt struct {
	Pos     ir.Pos
	Channel Expr
	Value   Expr
}

func (s *SendStmt) StmtPos() ir.Pos { return s.Pos }

type AltArm struct {
	Pos        ir.Pos
	IsRecv     bool
	IsSend     bool
	IsTimeout  bool
	IsDefault  bool
	Binding    string
	Channel    Expr
	Value      Expr
	TimeoutDur Expr
	Body       *Block
}

type AltStmt struct {
	Pos  ir.Pos
	Arms []AltArm
}

func (s *AltStmt) StmtPos() ir.Pos { return s.Pos }

type ExprStmt struct {
	Pos  ir.Pos
	Expr Expr
}

func (s *ExprStmt) StmtPos() ir.Pos { return s.Pos }

// ── Expressions ───────────────────────────────────────────────────────────────

type Expr interface {
	ExprPos() ir.Pos
}

type IdentExpr struct {
	Pos  ir.Pos
	Name string
}

func (e *IdentExpr) ExprPos() ir.Pos { return e.Pos }

type ScopedIdentExpr struct {
	Pos   ir.Pos
	Scope string // e.g. "PatchKind" or "sys::plan9" (internal `::` separator)
	Name  string // e.g. "SetText" or "open"
}

func (e *ScopedIdentExpr) ExprPos() ir.Pos { return e.Pos }

func (e *ScopedIdentExpr) FullName() string { return e.Scope + "::" + e.Name }

type DotEnumExpr struct {
	Pos     ir.Pos
	Variant string
}

func (e *DotEnumExpr) ExprPos() ir.Pos { return e.Pos }

type IntLitExpr struct {
	Pos    ir.Pos
	Raw    string
	Val    uint64 // low 64-bit limb
	Hi     uint64 // high 64-bit limb for 128-bit literals
	Suffix string // optional "u32", "i64", "i128", "u128", etc.
}

func (e *IntLitExpr) ExprPos() ir.Pos { return e.Pos }

type FloatLitExpr struct {
	Pos    ir.Pos
	Raw    string
	Val    float64
	Suffix string // optional "f32", "f64"
}

func (e *FloatLitExpr) ExprPos() ir.Pos { return e.Pos }

type UnitLitExpr struct {
	Pos ir.Pos
	Raw string
	Val int64
	Ty  ir.Type
}

func (e *UnitLitExpr) ExprPos() ir.Pos { return e.Pos }

type StringLitExpr struct {
	Pos     ir.Pos
	Raw     string
	Val     string
	IsBytes bool // true for b"..."
}

func (e *StringLitExpr) ExprPos() ir.Pos { return e.Pos }

type BoolLitExpr struct {
	Pos ir.Pos
	Val bool
}

func (e *BoolLitExpr) ExprPos() ir.Pos { return e.Pos }

type NullLitExpr struct {
	Pos ir.Pos
	Raw string // "null" or "none"
}

func (e *NullLitExpr) ExprPos() ir.Pos { return e.Pos }

type UnaryExpr struct {
	Pos     ir.Pos
	Op      string // "-", "!", "~", "*", "&", "&mut"
	Operand Expr
}

func (e *UnaryExpr) ExprPos() ir.Pos { return e.Pos }

type BinaryExpr struct {
	Pos   ir.Pos
	Op    string
	Left  Expr
	Right Expr
}

func (e *BinaryExpr) ExprPos() ir.Pos { return e.Pos }

type CastExpr struct {
	Pos     ir.Pos
	Value   Expr
	TypeRef *TypeRef
}

func (e *CastExpr) ExprPos() ir.Pos { return e.Pos }

type CallExpr struct {
	Pos    ir.Pos
	Callee Expr
	Args   []Expr
}

func (e *CallExpr) ExprPos() ir.Pos { return e.Pos }

type FieldExpr struct {
	Pos    ir.Pos
	Target Expr
	Field  string
}

func (e *FieldExpr) ExprPos() ir.Pos { return e.Pos }

type IndexExpr struct {
	Pos    ir.Pos
	Target Expr
	Index  Expr
}

func (e *IndexExpr) ExprPos() ir.Pos { return e.Pos }

type SliceExpr struct {
	Pos    ir.Pos
	Target Expr
	Start  Expr
	End    Expr
}

func (e *SliceExpr) ExprPos() ir.Pos { return e.Pos }

type TryExpr struct {
	Pos     ir.Pos
	Operand Expr
}

func (e *TryExpr) ExprPos() ir.Pos { return e.Pos }

type RecvExpr struct {
	Pos     ir.Pos
	Channel Expr
}

func (e *RecvExpr) ExprPos() ir.Pos { return e.Pos }

type ChanExpr struct {
	Pos      ir.Pos
	ElemType *TypeRef
	Capacity Expr
}

func (e *ChanExpr) ExprPos() ir.Pos { return e.Pos }

type FieldInit struct {
	Pos   ir.Pos
	Name  string
	Value Expr
}

type StructLitExpr struct {
	Pos      ir.Pos
	TypeName string
	Fields   []FieldInit
}

func (e *StructLitExpr) ExprPos() ir.Pos { return e.Pos }

type ArrayLitExpr struct {
	Pos   ir.Pos
	Elems []Expr
}

func (e *ArrayLitExpr) ExprPos() ir.Pos { return e.Pos }

type TupleExpr struct {
	Pos   ir.Pos
	Elems []Expr
}

func (e *TupleExpr) ExprPos() ir.Pos { return e.Pos }

type LambdaExpr struct {
	Pos    ir.Pos
	Params []ParamDecl
	Expr   Expr
	Body   *Block
}

func (e *LambdaExpr) ExprPos() ir.Pos { return e.Pos }

type ParenExpr struct {
	Pos   ir.Pos
	Inner Expr
}

func (e *ParenExpr) ExprPos() ir.Pos { return e.Pos }

type IfExpr struct {
	Pos  ir.Pos
	Cond Expr
	Then *Block
	Else Stmt // *Block or *IfExpr or nil
}

func (e *IfExpr) ExprPos() ir.Pos { return e.Pos }
func (e *IfExpr) StmtPos() ir.Pos { return e.Pos }

type ParExpr struct {
	Pos  ir.Pos
	Body *Block
}

func (e *ParExpr) ExprPos() ir.Pos { return e.Pos }
func (e *ParExpr) StmtPos() ir.Pos { return e.Pos }

type MatchPattern struct {
	Pos      ir.Pos
	Kind     string // "wildcard", "variant", "lit", "ident", "or"
	EnumName string
	Variant  string
	Bindings []string
	Record   bool // true for `{ field, ... }` record patterns, false for `( a, ... )` positional
	Lit      Expr
	Ident    string
	Alts     []MatchPattern
}

type MatchArm struct {
	Pos     ir.Pos
	Pattern MatchPattern
	Guard   Expr
	Block   *Block
	Expr    Expr
}

type MatchExpr struct {
	Pos       ir.Pos
	Scrutinee Expr
	Arms      []MatchArm
}

func (e *MatchExpr) ExprPos() ir.Pos { return e.Pos }
func (e *MatchExpr) StmtPos() ir.Pos { return e.Pos }

type IntrinsicExpr struct {
	Pos      ir.Pos
	Kind     string // "at", "sizeof", "offsetof", "bytes", "mdpp", "mdpp_file", "embed_bytes", "embed_str"
	TypeName string
	TypeRef  *TypeRef
	Field    string
	Arg      Expr
	StrVal     string
	SourceFile string
}

func (e *IntrinsicExpr) ExprPos() ir.Pos { return e.Pos }
