// Package eos implements Eos-over-Kuda (`.eos` -> Kuda Typed MIR `ir.Module`),
// lowering inference-first tensor, quantization, MoE, LoRA, and KV-cache
// pipelines onto Kuda's unified backend & formal-verification stack:
//   - CUDA PTX (`sm_80`–`sm_120`) compute kernels
//   - Apple Silicon Metal 4 MSL (UMA `storageModeShared`)
//   - Vulkan 1.3 SPIR-V (via GLSL 450 compute)
//   - WebGPU WGSL + Elio WebGL2 Gather (`RGBA32F` fragment fallback)
//   - Native zero-alloc CPU (`emit/c23` -> `ftlc -O3 -mavx2 -mfma --facts`) +
//     `CGO_ENABLED=0` Go package (`emit/gopkg` Plan 9 `.s` + `-race` pure Go)
//   - Freestanding browser WASM32 (`emit/wasm32` `simd128`)
//
// Plus formal shape/quantization/VRAM-budget proofs, Lean 4 theorem export,
// compile-time `@grad` LoRA backward synthesis (`std/sci`), and SLSA v1.0 sealed
// `.mll.receipt.json` provenance (`attest`).
package eos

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

// Diagnostic reports a parse, shape, quantization, or VRAM-budget diagnostic.
type Diagnostic struct {
	Severity string `json:"severity"` // "error" | "warning"
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
	Span     Span   `json:"span"`
}

func (d Diagnostic) Error() string {
	if d.Code != "" {
		return fmt.Sprintf("%s: %s [%s]: %s", d.Span, d.Severity, d.Code, d.Message)
	}
	return fmt.Sprintf("%s: %s: %s", d.Span, d.Severity, d.Message)
}

// Attr represents an `@name` or `@name(k=v, "arg")` annotation.
type Attr struct {
	Name string            `json:"name"`
	Pos  Span              `json:"span"`
	Args []string          `json:"args,omitempty"`
	KV   map[string]string `json:"kv,omitempty"`
}

// HasAttr reports whether attrs contains @name.
func HasAttr(attrs []Attr, name string) (Attr, bool) {
	for _, a := range attrs {
		if a.Name == name {
			return a, true
		}
	}
	return Attr{}, false
}

// TensorType describes an Eos tensor/quantized/state/opaque type such as
// `q4[N, D]`, `tq3g128[E, H, D]`, `bf16[B, S, D]`, `f16[D]`, `f32[N]`, or `kv_cache`.
type TensorType struct {
	DType      string `json:"dtype"`                 // q1, q4, q8, tq3, tq3g128, bf16, f16, f32, i32, i64, tensor, kv_cache, candidate_pack
	Shape      []Expr `json:"shape,omitempty"`       // symbolic dimension expressions
	ShapeText  []string `json:"shape_text,omitempty"` // canonical printed dimensions
	StateKind  string `json:"state_kind,omitempty"`  // "" | "append" | "cell"
	Span       Span   `json:"span"`
}

func (t TensorType) String() string {
	if len(t.ShapeText) == 0 {
		return t.DType
	}
	return t.DType + "[" + strings.Join(t.ShapeText, ", ") + "]"
}

// Program is the root AST node for one `.eos` source file.
type Program struct {
	Name       string         `json:"name"`
	SourceFile string         `json:"source_file,omitempty"`
	Configs    []ConfigDecl   `json:"configs,omitempty"`
	Consts     []ConstDecl    `json:"consts,omitempty"`
	Types      []TypeDecl     `json:"types,omitempty"`
	Params     []ParamDecl    `json:"params,omitempty"`
	States     []StateDecl    `json:"states,omitempty"`
	Pipelines  []PipelineDecl `json:"pipelines,omitempty"`
	Attrs      []Attr         `json:"attrs,omitempty"`
}

// ConfigField describes one entry in `config cfg { H: int = "hidden_size" default 128 }`.
type ConfigField struct {
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Key          string   `json:"key,omitempty"`
	Default      Expr     `json:"default,omitempty"`
	PatternNames []string `json:"pattern_names,omitempty"`
	Span         Span     `json:"span"`
}

// ConfigDecl models a `config <name> { ... }` block.
type ConfigDecl struct {
	Name   string        `json:"name"`
	Fields []ConfigField `json:"fields,omitempty"`
	Span   Span          `json:"span"`
}

// ConstDecl models `const <name>[: <type>] = <expr>`.
type ConstDecl struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Value Expr   `json:"value"`
	Span  Span   `json:"span"`
}

// TypeDecl models `type <name> = <TensorType>`.
type TypeDecl struct {
	Name   string     `json:"name"`
	Target TensorType `json:"target"`
	Span   Span       `json:"span"`
}

// IndexRange models `[i in 0..cfg.layers if cond]` on parameterized `param`/`state` arrays.
type IndexRange struct {
	Var  string `json:"var"`
	Low  Expr   `json:"low"`
	High Expr   `json:"high"`
	Cond Expr   `json:"cond,omitempty"`
}

// ParamDecl models `param name[[range]]: dtype[shape] @weight("...") @quant(...) @trainable @lora(...)`.
type ParamDecl struct {
	Name      string      `json:"name"`
	Range     *IndexRange `json:"range,omitempty"`
	Type      TensorType  `json:"type"`
	Attrs     []Attr      `json:"attrs,omitempty"`
	WeightKey string      `json:"weight_key,omitempty"`
	Trainable bool        `json:"trainable,omitempty"`
	Frozen    bool        `json:"frozen,omitempty"`
	LoRARank  int         `json:"lora_rank,omitempty"`
	LoRAAlpha int         `json:"lora_alpha,omitempty"`
	Span      Span        `json:"span"`
}

// StateDecl models `state name[[range]]: (append|cell) dtype[shape]`.
type StateDecl struct {
	Name  string      `json:"name"`
	Range *IndexRange `json:"range,omitempty"`
	Kind  string      `json:"kind"` // "append" | "cell"
	Type  TensorType  `json:"type"`
	Span  Span        `json:"span"`
}

// PipeParam models one input parameter in a `pipeline`/`kernel`/`layer`/`graph` header.
type PipeParam struct {
	Name string     `json:"name"`
	Type TensorType `json:"type"`
	Span Span       `json:"span"`
}

// ReturnItem models one named or unnamed output tensor in a pipeline return signature.
type ReturnItem struct {
	Name string     `json:"name,omitempty"`
	Type TensorType `json:"type"`
}

// PipelineDecl models `pipeline | kernel | layer | graph <name>(...) -> ... @attr { ... }`.
type PipelineDecl struct {
	Kind      string       `json:"kind"` // "pipeline" | "kernel" | "layer" | "graph"
	Name      string       `json:"name"`
	Params    []PipeParam  `json:"params,omitempty"`
	Returns   []ReturnItem `json:"returns,omitempty"`
	Attrs     []Attr       `json:"attrs,omitempty"`
	Body      []Stmt       `json:"body,omitempty"`
	Trainable bool         `json:"trainable,omitempty"`
	Span      Span         `json:"span"`
}

// ── Statements ────────────────────────────────────────────────────────────────

type Stmt interface {
	stmtSpan() Span
}

type LetStmt struct {
	Name      string
	Mutable   bool // `var` vs `let`
	Type      *TensorType
	Value     Expr
	Span      Span
}

func (s *LetStmt) stmtSpan() Span { return s.Span }

type AssignStmt struct {
	Target Expr
	Value  Expr
	Span   Span
}

func (s *AssignStmt) stmtSpan() Span { return s.Span }

type ForStmt struct {
	Var  string
	Low  Expr
	High Expr
	Body []Stmt
	Span Span
}

func (s *ForStmt) stmtSpan() Span { return s.Span }

type ReturnStmt struct {
	Values []Expr
	Span   Span
}

func (s *ReturnStmt) stmtSpan() Span { return s.Span }

type ExprStmt struct {
	Expr Expr
	Span Span
}

func (s *ExprStmt) stmtSpan() Span { return s.Span }

// ── Expressions ───────────────────────────────────────────────────────────────

type Expr interface {
	exprSpan() Span
}

type IdentExpr struct {
	Name string
	Span Span
}

func (e *IdentExpr) exprSpan() Span { return e.Span }

type IntLitExpr struct {
	Val  int64
	Raw  string
	Span Span
}

func (e *IntLitExpr) exprSpan() Span { return e.Span }

type FloatLitExpr struct {
	Val  float64
	Raw  string
	Span Span
}

func (e *FloatLitExpr) exprSpan() Span { return e.Span }

type BoolLitExpr struct {
	Val  bool
	Span Span
}

func (e *BoolLitExpr) exprSpan() Span { return e.Span }

type StringLitExpr struct {
	Val  string
	Span Span
}

func (e *StringLitExpr) exprSpan() Span { return e.Span }

type ArrayLitExpr struct {
	Elems []Expr
	Span  Span
}

func (e *ArrayLitExpr) exprSpan() Span { return e.Span }

type FieldExpr struct {
	Base  Expr
	Field string
	Span  Span
}

func (e *FieldExpr) exprSpan() Span { return e.Span }

type IndexExpr struct {
	Base  Expr
	Index Expr
	Span  Span
}

func (e *IndexExpr) exprSpan() Span { return e.Span }

type UnaryExpr struct {
	Op      string // "-", "!"
	Operand Expr
	Span    Span
}

func (e *UnaryExpr) exprSpan() Span { return e.Span }

type BinaryExpr struct {
	Op    string // "+", "-", "*", "/", "%", "==", "!=", "<", "<=", ">", ">=", "&&", "||"
	Left  Expr
	Right Expr
	Span  Span
}

func (e *BinaryExpr) exprSpan() Span { return e.Span }

type NamedArg struct {
	Name string
	Val  Expr
}

type CallExpr struct {
	Name      string
	AtBuiltin bool // true for `@matmul(...)`
	Args      []Expr
	NamedArgs []NamedArg
	Span      Span
}

func (e *CallExpr) exprSpan() Span { return e.Span }

type IfExpr struct {
	Cond Expr
	Then []Stmt
	Else []Stmt
	Span Span
}

func (e *IfExpr) exprSpan() Span { return e.Span }

// FormatExpr renders a concise canonical text representation of an expression
// (used for symbolic dimension display and diagnostics).
func FormatExpr(e Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *IdentExpr:
		return x.Name
	case *IntLitExpr:
		if x.Raw != "" {
			return x.Raw
		}
		return fmt.Sprintf("%d", x.Val)
	case *FloatLitExpr:
		if x.Raw != "" {
			return x.Raw
		}
		return fmt.Sprintf("%g", x.Val)
	case *BoolLitExpr:
		return fmt.Sprintf("%t", x.Val)
	case *StringLitExpr:
		return fmt.Sprintf("%q", x.Val)
	case *FieldExpr:
		return FormatExpr(x.Base) + "." + x.Field
	case *IndexExpr:
		return FormatExpr(x.Base) + "[" + FormatExpr(x.Index) + "]"
	case *UnaryExpr:
		return x.Op + FormatExpr(x.Operand)
	case *BinaryExpr:
		return FormatExpr(x.Left) + " " + x.Op + " " + FormatExpr(x.Right)
	case *ArrayLitExpr:
		parts := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			parts[i] = FormatExpr(el)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *CallExpr:
		prefix := ""
		if x.AtBuiltin {
			prefix = "@"
		}
		var parts []string
		for _, a := range x.Args {
			parts = append(parts, FormatExpr(a))
		}
		for _, na := range x.NamedArgs {
			parts = append(parts, na.Name+"="+FormatExpr(na.Val))
		}
		return prefix + x.Name + "(" + strings.Join(parts, ", ") + ")"
	case *IfExpr:
		return "if(" + FormatExpr(x.Cond) + ")"
	default:
		return ""
	}
}
