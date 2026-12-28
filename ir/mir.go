package ir

import (
	"fmt"
	"sort"
	"strings"
)

const (
	DefaultDataBase        uint32 = 64
	DefaultHostScratchBase uint32 = 4096
	DefaultMemoryPages     uint32 = 2 // 128 KiB (2 * 64 KiB)
)

// CapMode represents a Plan 9 capability access mode in the mode lattice:
// none < stat < ro, wo < rw < ctl (and exec is orthogonal, subsumed only by exec or ctl).
type CapMode uint8

const (
	CapNone CapMode = iota
	CapStat
	CapRO
	CapWO
	CapRW
	CapCtl
	CapExec
)

func ParseCapMode(s string) (CapMode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "ro":
		return CapRO, true
	case "none":
		return CapNone, true
	case "stat":
		return CapStat, true
	case "wo":
		return CapWO, true
	case "rw":
		return CapRW, true
	case "ctl":
		return CapCtl, true
	case "exec":
		return CapExec, true
	default:
		return CapNone, false
	}
}

func (m CapMode) String() string {
	switch m {
	case CapNone:
		return "none"
	case CapStat:
		return "stat"
	case CapRO:
		return "ro"
	case CapWO:
		return "wo"
	case CapRW:
		return "rw"
	case CapCtl:
		return "ctl"
	case CapExec:
		return "exec"
	default:
		return "none"
	}
}

// Subsumes reports whether having mode m authorizes requiring need.
func (m CapMode) Subsumes(need CapMode) bool {
	if need == CapNone || m == need {
		return true
	}
	switch m {
	case CapCtl:
		return true
	case CapRW:
		return need == CapStat || need == CapRO || need == CapWO || need == CapRW
	case CapRO, CapWO:
		return need == CapStat
	default:
		return false
	}
}

// UsesRow is one entry in a function's Plan 9 capability row (e.g. `/fs/journal:rw`).
type UsesRow struct {
	Path     string  `json:"path"`
	Mode     CapMode `json:"mode"`
	Inferred bool    `json:"inferred,omitempty"`
	Pos      Pos     `json:"pos,omitempty"`
}

func (u UsesRow) String() string {
	return u.Path + ":" + u.Mode.String()
}

// CapPrefixSubsumes reports whether capability path prefix parent covers child.
// For example, "/fs" subsumes "/fs/journal" and "/fs/journal/active.wal",
// whereas "/fs" does NOT subsume "/fs2".
func CapPrefixSubsumes(parent, child string) bool {
	p := strings.TrimSuffix(parent, "/")
	c := strings.TrimSuffix(child, "/")
	if p == "" {
		return strings.HasPrefix(child, "/")
	}
	if p == c {
		return true
	}
	return strings.HasPrefix(c, p+"/")
}

// UsesSubsumes reports whether the capability row set `have` authorizes `need`.
func UsesSubsumes(have []UsesRow, need UsesRow) bool {
	for _, h := range have {
		if CapPrefixSubsumes(h.Path, need.Path) && h.Mode.Subsumes(need.Mode) {
			return true
		}
	}
	return false
}

// CapEntry is a typed file or dir inside a Plan 9 `cap` schema declaration.
type CapEntry struct {
	Kind string  `json:"kind"` // "file" or "dir"
	Name string  `json:"name"`
	Mode CapMode `json:"mode"`
	Type Type    `json:"type"`
}

// CapDecl represents a typed Plan 9 9P2000.L capability tree schema.
type CapDecl struct {
	Name      string     `json:"name"`
	Pub       bool       `json:"pub,omitempty"`
	MountPath string     `json:"mount_path"`
	Entries   []CapEntry `json:"entries,omitempty"`
	Pos       Pos        `json:"pos,omitempty"`
}

// ConstDef represents a compile-time evaluated constant.
type ConstDef struct {
	Name     string  `json:"name"`
	Pub      bool    `json:"pub,omitempty"`
	Type     Type    `json:"type"`
	ValU64   uint64  `json:"val_u64,omitempty"`
	ValU64Hi uint64  `json:"val_u64_hi,omitempty"`
	ValI64   int64   `json:"val_i64,omitempty"`
	ValI64Hi uint64  `json:"val_i64_hi,omitempty"`
	ValF64   float64 `json:"val_f64,omitempty"`
	ValStr   string  `json:"val_str,omitempty"`
	ValBytes []byte  `json:"val_bytes,omitempty"`
	Pos      Pos     `json:"pos,omitempty"`
}

// Global represents a module-level mutable variable.
type Global struct {
	ID        int     `json:"id"`
	Name      string  `json:"name"`
	Pub       bool    `json:"pub,omitempty"`
	Type      Type    `json:"type"`
	Targets   Target  `json:"targets"`
	InitU64   uint64  `json:"init_u64,omitempty"`
	InitU64Hi uint64  `json:"init_u64_hi,omitempty"`
	InitF64   float64 `json:"init_f64,omitempty"`
	InitStr   string  `json:"init_str,omitempty"`
	InitBytes []byte  `json:"init_bytes,omitempty"`
	InitNull  bool    `json:"init_null,omitempty"`
	Pos       Pos     `json:"pos,omitempty"`
}

// Local represents a function parameter or local variable slot.
type Local struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`     // sanitized unique name within Func
	RawName    string `json:"raw_name"` // original source identifier
	Type       Type   `json:"type"`
	IsParam    bool   `json:"is_param,omitempty"`
	Mutable    bool   `json:"mutable,omitempty"`
	ArenaDepth int    `json:"arena_depth,omitempty"` // 0 = function root, >0 = nested arena block
}

// ExternDecl represents an imported C/WASM/JS/host function declaration.
type ExternDecl struct {
	Name       string    `json:"name"`
	ABI        string    `json:"abi,omitempty"` // e.g. "c", "env", "js"
	ImportMod  string    `json:"import_mod,omitempty"`
	ImportName string    `json:"import_name,omitempty"`
	Targets    Target    `json:"targets"`
	Params     []Local   `json:"params,omitempty"`
	Ret        Type      `json:"ret"`
	Uses       []UsesRow `json:"uses,omitempty"`
	Pos        Pos       `json:"pos,omitempty"`
}

// AssertFact captures a compile-time `@assert_fact(...)` proof constraint checked
// against `.kdreceipt.json` / `ftlc --facts`.
type AssertFact struct {
	Field string `json:"field"` // e.g. "allocates", "vectorized", "code_bytes"
	Op    string `json:"op"`    // "==", "<=", "<", "!="
	Value string `json:"value"` // e.g. "none", "true", "2048"
}

// Func is a lowered Typed MIR function, test, or verify entrypoint.
type Func struct {
	StepKey     string       `json:"step_key,omitempty"`
	Task        *TaskSpec    `json:"task,omitempty"`
	Name        string       `json:"name"`
	ExportName  string       `json:"export_name,omitempty"`
	Pub         bool         `json:"pub,omitempty"`
	Targets     Target       `json:"targets"`
	Pos         Pos          `json:"pos,omitempty"`
	EndPos      Pos          `json:"end_pos,omitempty"`
	Params      []Local      `json:"params,omitempty"`
	Locals      []Local      `json:"locals,omitempty"`
	Ret         Type         `json:"ret"`
	Uses        []UsesRow    `json:"uses,omitempty"`
	AssertFacts []AssertFact `json:"assert_facts,omitempty"`
	Attrs       []string        `json:"attrs,omitempty"`
	Spec        *Specialization `json:"spec,omitempty"`
	IsTest      bool            `json:"is_test,omitempty"`
	IsVerify    bool         `json:"is_verify,omitempty"`
	Body        []Stmt       `json:"-"`
	SigDigest   string       `json:"sig_digest,omitempty"`
	BodyDigest  string       `json:"body_digest,omitempty"`
}

// LocalByID looks up a parameter (0..len(Params)-1) or local slot by ID.
func (f *Func) LocalByID(id int) Local {
	if id >= 0 && id < len(f.Params) {
		return f.Params[id]
	}
	idx := id - len(f.Params)
	if idx >= 0 && idx < len(f.Locals) {
		return f.Locals[idx]
	}
	return Local{ID: id, Type: TyInvalid}
}

// IsPure reports whether the function requires zero external Plan 9 capabilities.
func (f *Func) IsPure() bool { return len(f.Uses) == 0 }

// VerifySpec captures metadata for a `verify` or `test` declaration in a Module.
type VerifySpec struct {
	Name     string    `json:"name"`
	FuncName string    `json:"func_name"`
	IsTest   bool      `json:"is_test,omitempty"`
	Params   []Local   `json:"params,omitempty"`
	Uses     []UsesRow `json:"uses,omitempty"`
	Seeds    int       `json:"seeds,omitempty"`
	Pos      Pos       `json:"pos,omitempty"`
}

// Module is the complete frozen Typed MIR representation of a Kuda compilation unit.
type Module struct {
	Tasks           []*TaskSpec   `json:"tasks,omitempty"`
	UsesDict        []string      `json:"uses_dict,omitempty"`
	CodeDigest      string        `json:"code_digest,omitempty"`
	Package         string        `json:"package"`
	SourceFile      string        `json:"source_file,omitempty"`
	Structs         []*StructDef    `json:"structs,omitempty"`
	Enums           []*EnumDef      `json:"enums,omitempty"`
	ErrorSets       []*ErrorSetDef  `json:"error_sets,omitempty"`
	Caps            []*CapDecl      `json:"caps,omitempty"`
	CapInterfaces   []*CapInterface `json:"cap_interfaces,omitempty"`
	CapBindings     []*CapBinding   `json:"cap_bindings,omitempty"`
	Consts          []*ConstDef   `json:"consts,omitempty"`
	Globals         []*Global     `json:"globals,omitempty"`
	Externs         []*ExternDecl `json:"externs,omitempty"`
	Funcs           []*Func       `json:"funcs,omitempty"`
	Verifies        []*VerifySpec `json:"verifies,omitempty"`
	DataBase        uint32        `json:"data_base"`
	Data            []byte        `json:"-"`
	HostScratchBase uint32        `json:"host_scratch_base"`
	MemoryPages     uint32        `json:"memory_pages"`
	SigDigest       string        `json:"sig_digest,omitempty"`
	BodyDigest      string        `json:"body_digest,omitempty"`
	FusionProofs    []FusionProof `json:"fusion_proofs,omitempty"`
	CounterTable    *CounterTable `json:"counter_table,omitempty"`
}

// NewModule initializes a Module with standard linear-memory defaults.
func NewModule(pkg string) *Module {
	return &Module{
		Package:         pkg,
		DataBase:        DefaultDataBase,
		HostScratchBase: DefaultHostScratchBase,
		MemoryPages:     DefaultMemoryPages,
	}
}

// AddData appends constant bytes to the static data segment and returns its linear offset.
func (m *Module) AddData(b []byte) uint32 {
	off := m.DataBase + uint32(len(m.Data))
	m.Data = append(m.Data, b...)
	return off
}

func (m *Module) StructByName(name string) *StructDef {
	for _, s := range m.Structs {
		if s.Name == name {
			return s
		}
	}
	return nil
}

func (m *Module) EnumByName(name string) *EnumDef {
	for _, e := range m.Enums {
		if e.Name == name {
			return e
		}
	}
	return nil
}

func (m *Module) FuncByName(name string) *Func {
	for _, f := range m.Funcs {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func (m *Module) ExternByName(name string) *ExternDecl {
	for _, ex := range m.Externs {
		if ex.Name == name {
			return ex
		}
	}
	return nil
}

func (m *Module) CapByName(name string) *CapDecl {
	for _, c := range m.Caps {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// ── MIR Statements ────────────────────────────────────────────────────────────

type Stmt interface {
	StmtPos() Pos
}

type LocalSet struct {
	Pos     Pos
	LocalID int
	Val     Expr
}

func (s *LocalSet) StmtPos() Pos { return s.Pos }

type GlobalSet struct {
	Pos      Pos
	GlobalID int
	Val      Expr
}

func (s *GlobalSet) StmtPos() Pos { return s.Pos }

type FieldSet struct {
	Pos   Pos
	Base  Expr
	Field string
	Val   Expr
}

func (s *FieldSet) StmtPos() Pos { return s.Pos }

type IndexSet struct {
	Pos             Pos
	Base            Expr
	Index           Expr
	Val             Expr
	CheckElided     bool   `json:"check_elided,omitempty"`
	ProofMethod     string `json:"proof_method,omitempty"`
	LeanTheoremHash string `json:"lean_theorem_hash,omitempty"`
}

func (s *IndexSet) StmtPos() Pos { return s.Pos }

type MemStore struct {
	Pos    Pos
	Kind   TypeKind
	Addr   Expr
	Offset uint32
	Val    Expr
}

func (s *MemStore) StmtPos() Pos { return s.Pos }

type MemCopy struct {
	Pos Pos
	Dst Expr
	Src Expr
	Len Expr
}

func (s *MemCopy) StmtPos() Pos { return s.Pos }

type MemZero struct {
	Pos Pos
	Dst Expr
	Len Expr
}

func (s *MemZero) StmtPos() Pos { return s.Pos }

type HostSetProp struct {
	Pos        Pos
	ObjLocalID int
	Prop       string
	Val        Expr
}

func (s *HostSetProp) StmtPos() Pos { return s.Pos }

type HostSetIndex struct {
	Pos        Pos
	ObjLocalID int
	Index      Expr
	Val        Expr
}

func (s *HostSetIndex) StmtPos() Pos { return s.Pos }

type If struct {
	Pos  Pos
	Cond Expr
	Then []Stmt
	Else []Stmt
}

func (s *If) StmtPos() Pos { return s.Pos }

type While struct {
	Pos     Pos
	LoopID  string      `json:"loop_id,omitempty"`
	VecPlan *VectorPlan `json:"vec_plan,omitempty"`
	Cond    Expr
	Body    []Stmt
}

func (s *While) StmtPos() Pos { return s.Pos }

type ForRange struct {
	Pos       Pos
	LoopID    string `json:"loop_id,omitempty"`
	ItemID    int
	Start     Expr
	End       Expr
	Inclusive bool
	Parallel  bool
	VecPlan   *VectorPlan `json:"vec_plan,omitempty"`
	Body      []Stmt
}

func (s *ForRange) StmtPos() Pos { return s.Pos }

// CounterAdd is an instrumentation-only statement emitted when
// `--instrument=counts` is enabled. Increments CounterID using saturating u64 arithmetic.
type CounterAdd struct {
	Pos       Pos
	CounterID uint32
	Delta     uint64
}

func (s *CounterAdd) StmtPos() Pos { return s.Pos }

type SwitchCase struct {
	TagValues []int64
	Body      []Stmt
}

type Switch struct {
	Pos       Pos
	Scrutinee Expr
	Cases     []SwitchCase
	Default   []Stmt
}

func (s *Switch) StmtPos() Pos { return s.Pos }

type Break struct{ Pos Pos }

func (s *Break) StmtPos() Pos { return s.Pos }

type Continue struct{ Pos Pos }

func (s *Continue) StmtPos() Pos { return s.Pos }

type Return struct {
	Pos Pos
	Val Expr // nil for void
}

func (s *Return) StmtPos() Pos { return s.Pos }

type Fail struct {
	Pos Pos
	Val Expr
}

func (s *Fail) StmtPos() Pos { return s.Pos }

type Defer struct {
	ErrOnly bool
	Pos     Pos
	Body    []Stmt
}

func (s *Defer) StmtPos() Pos { return s.Pos }

type ArenaBlock struct {
	Pos      Pos
	LocalID  int
	Name     string
	Capacity Expr
	Depth    int
	Body     []Stmt
}

func (s *ArenaBlock) StmtPos() Pos { return s.Pos }

type RforkBlock struct {
	Pos   Pos
	Flags Expr
	Body  []Stmt
}

func (s *RforkBlock) StmtPos() Pos { return s.Pos }

type MountStmt struct {
	Pos    Pos
	Source Expr
	Target Expr
	Flags  Expr
}

func (s *MountStmt) StmtPos() Pos { return s.Pos }

type BindStmt struct {
	Pos    Pos
	Source Expr
	Target Expr
	Flags  Expr
}

func (s *BindStmt) StmtPos() Pos { return s.Pos }

type ParBlock struct {
	Pos      Pos
	Branches [][]Stmt
}

func (s *ParBlock) StmtPos() Pos { return s.Pos }

type AltArm struct {
	Pos       Pos
	IsRecv    bool
	IsSend    bool
	IsDefault bool
	BindID    int
	Channel   Expr
	SendVal   Expr
	Body      []Stmt
}

type AltBlock struct {
	Pos  Pos
	Arms []AltArm
}

func (s *AltBlock) StmtPos() Pos { return s.Pos }

type SendStmt struct {
	Pos     Pos
	Channel Expr
	Val     Expr
}

func (s *SendStmt) StmtPos() Pos { return s.Pos }

type Eval struct {
	Pos  Pos
	Expr Expr
}

func (s *Eval) StmtPos() Pos { return s.Pos }

// ── MIR Expressions ───────────────────────────────────────────────────────────

type Expr interface {
	Type() Type
}

type ConstInt struct {
	Ty  Type
	Val uint64
}

func (e *ConstInt) Type() Type { return e.Ty }

type ConstInt128 struct {
	Ty   Type
	Bits Uint128
}

func (e *ConstInt128) Type() Type { return e.Ty }

type MulHigh struct {
	Left  Expr
	Right Expr
	Ty    Type
}

func (e *MulHigh) Type() Type { return e.Ty }

type ConstFloat struct {
	Ty  Type
	Val float64
}

func (e *ConstFloat) Type() Type { return e.Ty }

type ConstBool struct {
	Val bool
}

func (e *ConstBool) Type() Type { return TyBool }

type ConstStr struct {
	Val     string
	DataOff uint32
}

func (e *ConstStr) Type() Type { return TyStr }

type ConstBytes struct {
	Val     []byte
	DataOff uint32
}

func (e *ConstBytes) Type() Type { return TySliceU8 }

type ConstNull struct {
	Ty Type
}

func (e *ConstNull) Type() Type {
	if e.Ty.Kind == TypeInvalid {
		return TyAny
	}
	return e.Ty
}

type LocalGet struct {
	LocalID int
	Ty      Type
}

func (e *LocalGet) Type() Type { return e.Ty }

type GlobalGet struct {
	GlobalID int
	Ty       Type
}

func (e *GlobalGet) Type() Type { return e.Ty }

type Unary struct {
	Op      string // "-", "!", "~", "*", "&", "&mut"
	Operand Expr
	Ty      Type
}

func (e *Unary) Type() Type { return e.Ty }

type Binary struct {
	Op              string // "+", "-", "*", "/", "%", "<<", ">>", "&", "|", "^", "==", "!=", "<", "<=", ">", ">=", "&&", "||"
	Left            Expr
	Right           Expr
	Ty              Type
	CheckElided     bool   `json:"check_elided,omitempty"`
	ProofMethod     string `json:"proof_method,omitempty"`
	LeanTheoremHash string `json:"lean_theorem_hash,omitempty"`
}

func (e *Binary) Type() Type { return e.Ty }

type Cast struct {
	Src   Expr
	DstTy Type
}

func (e *Cast) Type() Type { return e.DstTy }

type FieldGet struct {
	Base   Expr
	Field  string
	Offset uint32
	Ty     Type
}

func (e *FieldGet) Type() Type { return e.Ty }

type IndexGet struct {
	Base            Expr
	Index           Expr
	Ty              Type
	CheckElided     bool   `json:"check_elided,omitempty"`
	ProofMethod     string `json:"proof_method,omitempty"`
	LeanTheoremHash string `json:"lean_theorem_hash,omitempty"`
}

func (e *IndexGet) Type() Type { return e.Ty }

type StructLitField struct {
	Name string
	Val  Expr
}

type StructLit struct {
	StructName string
	Fields     []StructLitField
	Ty         Type
}

func (e *StructLit) Type() Type { return e.Ty }

type ArrayLit struct {
	Elems []Expr
	Ty    Type
}

func (e *ArrayLit) Type() Type { return e.Ty }

type TupleLit struct {
	Elems []Expr
	Ty    Type
}

func (e *TupleLit) Type() Type { return e.Ty }

type TupleGet struct {
	Base   Expr
	Index  uint32
	Offset uint32
	Ty     Type
}

func (e *TupleGet) Type() Type { return e.Ty }

type MakeEnum struct {
	EnumName string
	Variant  string
	Tag      int64
	Payload  []Expr
	Ty       Type
}

func (e *MakeEnum) Type() Type { return e.Ty }

type TagOf struct {
	Val Expr
	Ty  Type
}

func (e *TagOf) Type() Type { return e.Ty }

type MemLoad struct {
	Kind   TypeKind
	Addr   Expr
	Offset uint32
	Ty     Type
}

func (e *MemLoad) Type() Type { return e.Ty }

type MemEq struct {
	A   Expr
	B   Expr
	Len Expr
}

func (e *MemEq) Type() Type { return TyBool }

type SliceMake struct {
	Ptr Expr
	Len Expr
	Ty  Type
}

func (e *SliceMake) Type() Type {
	if e.Ty.Kind == TypeInvalid {
		return TySliceU8
	}
	return e.Ty
}

type SlicePtr struct {
	Slice Expr
	Ty    Type
}

func (e *SlicePtr) Type() Type {
	if e.Ty.Kind == TypeInvalid {
		return TyUsize
	}
	return e.Ty
}

type SliceLen struct {
	Slice Expr
}

func (e *SliceLen) Type() Type { return TyUsize }

type SliceSub struct {
	Slice Expr
	Start Expr
	End   Expr // nil takes the length of the already evaluated base
	Ty    Type
}

func (e *SliceSub) Type() Type {
	if e.Ty.Kind == TypeInvalid {
		return TySliceU8
	}
	return e.Ty
}

// UsesBaseLength recognizes an omitted upper bound even after serialization
// or expression rewriting. An explicit get()[lo..get().len] makes two calls.
func (e *SliceSub) UsesBaseLength() bool {
	return e.End == nil
}

// SliceBounds limits a half-open range to the current view. A reversed
// range is empty. Endpoints use unsigned offsets, just like indexing.
// Element access still requires a strict index < length check.
func SliceBounds(lo, hi, length uint64) (uint64, uint64) {
	lo = min(lo, length)
	return lo, max(lo, min(hi, length))
}

// IsFullArrayView reports whether neither bound needs a runtime check.
func (e *SliceSub) IsFullArrayView() bool {
	array := e.Slice.Type()
	lo, _ := e.Start.(*ConstInt)
	hi, _ := e.End.(*ConstInt)
	return array.Kind == TypeArray && lo != nil && lo.Val == 0 &&
		(e.UsesBaseLength() || hi != nil && hi.Val == uint64(array.ArrayLen))
}

// IsFullByteArrayView reports whether no offset or bounds adjustment is needed.
func (e *SliceSub) IsFullByteArrayView() bool {
	return e.Slice.Type().IsByteArray() && e.Type().Equal(TySliceU8) && e.IsFullArrayView()
}

type SimdOp struct {
	Op      string  // "splat", "load", "store", "add", "sub", "mul", "div", "fma", "dot", "min", "max", "eq", "ne", "lt", "le", "gt", "ge", "select", "any", "all", "count", "reduce_add", "reduce_mul", "reduce_min", "reduce_max", "gather", "scatter", "shuffle", "sat_add", "sat_sub", "sat_mul", "from_legacy", "to_legacy"
	Args    []Expr
	Ty      Type
	Indices []uint8 `json:"indices,omitempty"`
	Ordered bool    `json:"ordered,omitempty"`
	Active  Expr    `json:"active,omitempty"`
}

func (e *SimdOp) Type() Type { return e.Ty }

type MathUnary struct {
	Op  string // "f32_sqrt", "f32_abs", "f32_bits", "f32_from_bits", "f64_sqrt", "f64_abs"
	Arg Expr
	Ty  Type
}

func (e *MathUnary) Type() Type { return e.Ty }

type MathBinary struct {
	Op string // "f32_min", "f32_max", "f64_min", "f64_max"
	A  Expr
	B  Expr
	Ty Type
}

func (e *MathBinary) Type() Type { return e.Ty }

type Call struct {
	FuncName string
	IsExtern bool
	Args     []Expr
	Ty       Type
	// NumericOp identifies calls synthesized by numeric lowering for
	// in-memory transforms. A user-defined function can share their spelling.
	NumericOp string `json:"-"`
}

func (e *Call) Type() Type { return e.Ty }

type ChanMake struct {
	Cap Expr
	Ty  Type
}

func (e *ChanMake) Type() Type { return e.Ty }

type RecvExpr struct {
	Channel Expr
	Ty      Type
}

func (e *RecvExpr) Type() Type { return e.Ty }

type TryExpr struct {
	Operand      Expr
	Ty           Type
	TagMap       []uint32 `json:"tag_map,omitempty"` // src tag -> dst tag (0 unused); empty means identity
	TraceBuf     Expr     `json:"trace_buf,omitempty"`
	TraceTextOff uint32   `json:"trace_text_off,omitempty"`
	TraceTextLen uint32   `json:"trace_text_len,omitempty"`
	TraceText    string   `json:"trace_text,omitempty"`
}

func (e *TryExpr) Type() Type { return e.Ty }

// ResultMake constructs a typed error-set result value (Ok when Ok==true / Member==0,
// or error member 1..N when Ok==false).
type ResultMake struct {
	Ok     bool
	Member uint32
	Value  Expr
	Ty     Type
}

func (e *ResultMake) Type() Type { return e.Ty }

// ResultTag reads the outer tag (0 = Ok, 1..N = sorted error member) of a typed error-set result.
type ResultTag struct {
	Base Expr
	Ty   Type
}

func (e *ResultTag) Type() Type { return e.Ty }

// ResultPayload extracts the Ok value (Member==0) or error member payload (Member>=1)
// from a typed error-set result.
type ResultPayload struct {
	Base   Expr
	Member uint32
	Ty     Type
}

func (e *ResultPayload) Type() Type { return e.Ty }

// TraceAppend appends a static UTF-8 context literal ([u16 LE len][bytes]) into a
// caller-owned ErrorTrace buffer, setting truncated=true if insufficient space.
type TraceAppend struct {
	Pos        Pos
	Buffer     Expr
	TextOffset uint32
	TextLen    uint32
	Text       string
}

func (s *TraceAppend) StmtPos() Pos { return s.Pos }

type HostGetProp struct {
	Obj  Expr
	Prop string
	Ty   Type
}

func (e *HostGetProp) Type() Type { return e.Ty }

type HostGetIndex struct {
	Obj   Expr
	Index Expr
	Ty    Type
}

func (e *HostGetIndex) Type() Type { return e.Ty }

type HostCallMethod struct {
	Obj    Expr
	Method string
	Args   []Expr
	Ty     Type
}

func (e *HostCallMethod) Type() Type {
	if e.Ty.Kind == TypeInvalid {
		return TyAny
	}
	return e.Ty
}

type HostCallValue struct {
	Callee Expr
	Args   []Expr
	Ty     Type
}

func (e *HostCallValue) Type() Type {
	if e.Ty.Kind == TypeInvalid {
		return TyAny
	}
	return e.Ty
}

type JSIntrinsic struct {
	Name string
	Args []Expr
	Ty   Type
}

func (e *JSIntrinsic) Type() Type { return e.Ty }

// ── Target-Aware Dead-Code Elimination (DCE) ──────────────────────────────────

// DCE specializes a Module for a single backend target, retaining only functions,
// externs, and globals reachable from that target's exported roots (or explicit
// onlyExports when provided).
func (m *Module) DCE(target Target, onlyExports ...string) *Module {
	onlySet := make(map[string]bool, len(onlyExports))
	for _, name := range onlyExports {
		onlySet[name] = true
	}

	fnByName := make(map[string]*Func, len(m.Funcs))
	for _, fn := range m.Funcs {
		if fn.Targets == 0 || fn.Targets.Has(target) {
			fnByName[fn.Name] = fn
		}
	}

	liveFn := make(map[string]bool)
	liveExt := make(map[string]bool)
	liveGlob := make(map[int]bool)

	var queue []string
	for _, fn := range m.Funcs {
		if fn.Targets != 0 && !fn.Targets.Has(target) {
			continue
		}
		isRoot := false
		if len(onlySet) > 0 {
			isRoot = onlySet[fn.Name] || (fn.ExportName != "" && onlySet[fn.ExportName])
		} else {
			isRoot = fn.ExportName != "" || fn.Pub || fn.Name == "main"
		}
		if isRoot && !liveFn[fn.Name] {
			liveFn[fn.Name] = true
			queue = append(queue, fn.Name)
		}
	}

	var scanExpr func(e Expr)
	var scanStmts func(stmts []Stmt)

	scanExpr = func(e Expr) {
		if e == nil {
			return
		}
		switch ex := e.(type) {
		case *GlobalGet:
			liveGlob[ex.GlobalID] = true
		case *Unary:
			scanExpr(ex.Operand)
		case *Binary:
			scanExpr(ex.Left)
			scanExpr(ex.Right)
		case *Cast:
			scanExpr(ex.Src)
		case *FieldGet:
			scanExpr(ex.Base)
		case *IndexGet:
			scanExpr(ex.Base)
			scanExpr(ex.Index)
		case *StructLit:
			for _, f := range ex.Fields {
				scanExpr(f.Val)
			}
		case *ArrayLit:
			for _, el := range ex.Elems {
				scanExpr(el)
			}
		case *MakeEnum:
			for _, p := range ex.Payload {
				scanExpr(p)
			}
		case *TagOf:
			scanExpr(ex.Val)
		case *MemLoad:
			scanExpr(ex.Addr)
		case *MemEq:
			scanExpr(ex.A)
			scanExpr(ex.B)
			scanExpr(ex.Len)
		case *SliceMake:
			scanExpr(ex.Ptr)
			scanExpr(ex.Len)
		case *SlicePtr:
			scanExpr(ex.Slice)
		case *SliceLen:
			scanExpr(ex.Slice)
		case *SliceSub:
			scanExpr(ex.Slice)
			scanExpr(ex.Start)
			scanExpr(ex.End)
		case *SimdOp:
			for _, a := range ex.Args {
				scanExpr(a)
			}
			scanExpr(ex.Active)
		case *MathUnary:
			scanExpr(ex.Arg)
		case *MathBinary:
			scanExpr(ex.A)
			scanExpr(ex.B)
		case *MulHigh:
			scanExpr(ex.Left)
			scanExpr(ex.Right)
		case *Call:
			if ex.IsExtern {
				liveExt[ex.FuncName] = true
			} else if !liveFn[ex.FuncName] {
				if _, ok := fnByName[ex.FuncName]; ok {
					liveFn[ex.FuncName] = true
					queue = append(queue, ex.FuncName)
				}
			}
			for _, a := range ex.Args {
				scanExpr(a)
			}
		case *ChanMake:
			scanExpr(ex.Cap)
		case *RecvExpr:
			scanExpr(ex.Channel)
		case *TryExpr:
			scanExpr(ex.Operand)
			scanExpr(ex.TraceBuf)
		case *ResultMake:
			scanExpr(ex.Value)
		case *ResultTag:
			scanExpr(ex.Base)
		case *ResultPayload:
			scanExpr(ex.Base)
		case *HostGetProp:
			scanExpr(ex.Obj)
		case *HostGetIndex:
			scanExpr(ex.Obj)
			scanExpr(ex.Index)
		case *HostCallMethod:
			scanExpr(ex.Obj)
			for _, a := range ex.Args {
				scanExpr(a)
			}
		case *HostCallValue:
			scanExpr(ex.Callee)
			for _, a := range ex.Args {
				scanExpr(a)
			}
		case *JSIntrinsic:
			for _, a := range ex.Args {
				scanExpr(a)
			}
		}
	}

	scanStmts = func(stmts []Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *LocalSet:
				scanExpr(s.Val)
			case *GlobalSet:
				liveGlob[s.GlobalID] = true
				scanExpr(s.Val)
			case *FieldSet:
				scanExpr(s.Base)
				scanExpr(s.Val)
			case *IndexSet:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Val)
			case *MemStore:
				scanExpr(s.Addr)
				scanExpr(s.Val)
			case *SimdStore:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Value)
				scanExpr(s.Mask)
			case *MemCopy:
				scanExpr(s.Dst)
				scanExpr(s.Src)
				scanExpr(s.Len)
			case *MemZero:
				scanExpr(s.Dst)
				scanExpr(s.Len)
			case *HostSetProp:
				scanExpr(s.Val)
			case *HostSetIndex:
				scanExpr(s.Index)
				scanExpr(s.Val)
			case *If:
				scanExpr(s.Cond)
				scanStmts(s.Then)
				scanStmts(s.Else)
			case *While:
				scanExpr(s.Cond)
				scanStmts(s.Body)
			case *ForRange:
				scanExpr(s.Start)
				scanExpr(s.End)
				scanStmts(s.Body)
			case *Switch:
				scanExpr(s.Scrutinee)
				for _, c := range s.Cases {
					scanStmts(c.Body)
				}
				scanStmts(s.Default)
			case *Return:
				scanExpr(s.Val)
			case *Fail:
				scanExpr(s.Val)
			case *TraceAppend:
				scanExpr(s.Buffer)
			case *Defer:
				scanStmts(s.Body)
			case *ArenaBlock:
				scanExpr(s.Capacity)
				scanStmts(s.Body)
			case *RforkBlock:
				scanExpr(s.Flags)
				scanStmts(s.Body)
			case *MountStmt:
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *BindStmt:
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ParBlock:
				for _, br := range s.Branches {
					scanStmts(br)
				}
			case *AltBlock:
				for _, arm := range s.Arms {
					scanExpr(arm.Channel)
					scanExpr(arm.SendVal)
					scanStmts(arm.Body)
				}
			case *SendStmt:
				scanExpr(s.Channel)
				scanExpr(s.Val)
			case *Eval:
				scanExpr(s.Expr)
			}
		}
	}

	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if fn := fnByName[name]; fn != nil {
			scanStmts(fn.Body)
		}
	}

	out := &Module{
		Package:         m.Package,
		SourceFile:      m.SourceFile,
		Structs:         m.Structs,
		Enums:           m.Enums,
		ErrorSets:       m.ErrorSets,
		Caps:            m.Caps,
		CapInterfaces:   m.CapInterfaces,
		CapBindings:     m.CapBindings,
		Consts:          m.Consts,
		Verifies:        m.Verifies,
		DataBase:        m.DataBase,
		Data:            append([]byte(nil), m.Data...),
		HostScratchBase: m.HostScratchBase,
		MemoryPages:     m.MemoryPages,
		CounterTable:    m.CounterTable,
		SigDigest:       m.SigDigest,
		BodyDigest:      m.BodyDigest,
	}
	for _, fp := range m.FusionProofs {
		if liveFn[fp.Func] {
			out.FusionProofs = append(out.FusionProofs, fp)
		}
	}

	for _, g := range m.Globals {
		if (g.Targets == 0 || g.Targets.Has(target)) && liveGlob[g.ID] {
			out.Globals = append(out.Globals, g)
		}
	}
	for _, ex := range m.Externs {
		if (ex.Targets == 0 || ex.Targets.Has(target)) && liveExt[ex.Name] {
			out.Externs = append(out.Externs, ex)
		}
	}
	for _, fn := range m.Funcs {
		if liveFn[fn.Name] {
			out.Funcs = append(out.Funcs, fn)
		}
	}
	return out
}

// DirectCallees returns the sorted list of direct function names invoked by f.
func (f *Func) DirectCallees() []string {
	seen := make(map[string]bool)
	f.WalkExpressions(func(e Expr) {
		if call, ok := e.(*Call); ok {
			seen[call.FuncName] = true
		}
	})
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// WalkExpressions visits each expression in statement order, parent
// before children. Repeated references count as separate uses.
func (f *Func) WalkExpressions(visit func(Expr)) {
	var walkE func(Expr)
	var walkS func([]Stmt)
	walkE = func(e Expr) {
		if e == nil {
			return
		}
		visit(e)
		switch ex := e.(type) {
		case *Call:

			for _, a := range ex.Args {
				walkE(a)
			}
		case *Unary:
			walkE(ex.Operand)
		case *Binary:
			walkE(ex.Left)
			walkE(ex.Right)
		case *Cast:
			walkE(ex.Src)
		case *FieldGet:
			walkE(ex.Base)
		case *IndexGet:
			walkE(ex.Base)
			walkE(ex.Index)
		case *StructLit:
			for _, fld := range ex.Fields {
				walkE(fld.Val)
			}
		case *TupleGet:
			walkE(ex.Base)
		case *TupleLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *ArrayLit:
			for _, el := range ex.Elems {
				walkE(el)
			}
		case *MakeEnum:
			for _, p := range ex.Payload {
				walkE(p)
			}
		case *TagOf:
			walkE(ex.Val)
		case *MemLoad:
			walkE(ex.Addr)
		case *MemEq:
			walkE(ex.A)
			walkE(ex.B)
			walkE(ex.Len)
		case *SliceMake:
			walkE(ex.Ptr)
			walkE(ex.Len)
		case *SlicePtr:
			walkE(ex.Slice)
		case *SliceLen:
			walkE(ex.Slice)
		case *SliceSub:
			walkE(ex.Slice)
			walkE(ex.Start)
			walkE(ex.End)
		case *SimdOp:
			for _, a := range ex.Args {
				walkE(a)
			}
			walkE(ex.Active)
		case *MathUnary:
			walkE(ex.Arg)
		case *MathBinary:
			walkE(ex.A)
			walkE(ex.B)
		case *MulHigh:
			walkE(ex.Left)
			walkE(ex.Right)
		case *ChanMake:
			walkE(ex.Cap)
		case *RecvExpr:
			walkE(ex.Channel)
		case *TryExpr:
			walkE(ex.Operand)
			walkE(ex.TraceBuf)
		case *ResultMake:
			walkE(ex.Value)
		case *ResultTag:
			walkE(ex.Base)
		case *ResultPayload:
			walkE(ex.Base)
		case *HostGetProp:
			walkE(ex.Obj)
		case *HostGetIndex:
			walkE(ex.Obj)
			walkE(ex.Index)
		case *HostCallMethod:
			walkE(ex.Obj)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *HostCallValue:
			walkE(ex.Callee)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *JSIntrinsic:
			for _, a := range ex.Args {
				walkE(a)
			}
		}
	}
	walkS = func(stmts []Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *LocalSet:
				walkE(s.Val)
			case *GlobalSet:
				walkE(s.Val)
			case *FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *SimdStore:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Value)
				walkE(s.Mask)
			case *MemCopy:
				walkE(s.Dst)
				walkE(s.Src)
				walkE(s.Len)
			case *MemZero:
				walkE(s.Dst)
				walkE(s.Len)
			case *HostSetProp:
				walkE(s.Val)
			case *HostSetIndex:
				walkE(s.Index)
				walkE(s.Val)
			case *If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ForRange:
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *Return:
				walkE(s.Val)
			case *Fail:
				walkE(s.Val)
			case *TraceAppend:
				walkE(s.Buffer)
			case *Defer:
				walkS(s.Body)
			case *ArenaBlock:
				walkE(s.Capacity)
				walkS(s.Body)
			case *RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ParBlock:
				for _, br := range s.Branches {
					walkS(br)
				}
			case *AltBlock:
				for _, arm := range s.Arms {
					walkE(arm.Channel)
					walkE(arm.SendVal)
					walkS(arm.Body)
				}
			case *SendStmt:
				walkE(s.Channel)
				walkE(s.Val)
			case *Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(f.Body)
}

// Format dumps a concise human-readable summary of the MIR module.
func (m *Module) Format() string {
	var b strings.Builder
	fmt.Fprintf(&b, "; Kuda MIR Module %s (structs=%d enums=%d caps=%d globals=%d externs=%d funcs=%d data=%dB)\n",
		m.Package, len(m.Structs), len(m.Enums), len(m.Caps), len(m.Globals), len(m.Externs), len(m.Funcs), len(m.Data))
	for _, s := range m.Structs {
		fmt.Fprintf(&b, "struct %s (repr=%s size=%d align=%d)\n", s.Name, s.Repr, s.Size, s.Align)
		for _, f := range s.Fields {
			fmt.Fprintf(&b, "  +%02d %s: %s (size=%d)\n", f.Offset, f.Name, f.Type, f.Size)
		}
	}
	for _, e := range m.Enums {
		fmt.Fprintf(&b, "enum %s (repr=%s size=%d align=%d variants=%d)\n", e.Name, e.Repr, e.Size, e.Align, len(e.Variants))
	}
	for _, c := range m.Caps {
		fmt.Fprintf(&b, "cap %s at %q (entries=%d)\n", c.Name, c.MountPath, len(c.Entries))
	}
	for _, fn := range m.Funcs {
		uses := make([]string, len(fn.Uses))
		for i, u := range fn.Uses {
			uses[i] = u.String()
		}
		usesStr := ""
		if len(uses) > 0 {
			usesStr = " uses " + strings.Join(uses, ", ")
		}
		fmt.Fprintf(&b, "fn %s(...) -> %s [%s]%s\n", fn.Name, fn.Ret, fn.Targets, usesStr)
	}
	return b.String()
}

// HasDirectDefer reports whether the block itself registers cleanup.
func HasDirectDefer(stmts []Stmt) bool {
	for _, st := range stmts {
		if _, ok := st.(*Defer); ok {
			return true
		}
	}
	return false
}

// ScopedBlock keeps a lexical boundary when inlining a block would move
// its cleanup registrations into the enclosing scope.
func ScopedBlock(pos Pos, body []Stmt) []Stmt {
	if HasDirectDefer(body) {
		return []Stmt{&If{Pos: pos, Cond: &ConstBool{Val: true}, Then: body}}
	}
	return body
}

// HasDefer reports whether this function scope registers any cleanup.
func HasDefer(stmts []Stmt) bool {
	return anyInScope(stmts, true, func(st Stmt) bool { _, ok := st.(*Defer); return ok })
}

// HasResources reports whether a worker or function enters a lexical arena
// or namespace. Some backends need to register their release as a cleanup.
func HasResources(stmts []Stmt) bool {
	return anyInScope(stmts, true, func(st Stmt) bool {
		switch st.(type) {
		case *ArenaBlock, *RforkBlock:
			return true
		}
		return false
	})
}

// BreaksLoop detects an exit targeting the surrounding loop. A nested
// loop takes ownership of its own break statements. A match does not.
func BreaksLoop(stmts []Stmt) bool {
	return anyInScope(stmts, false, func(st Stmt) bool { _, ok := st.(*Break); return ok })
}

// Workers start a separate cleanup stack. A loop owns any break in its body.
func anyInScope(stmts []Stmt, loops bool, test func(Stmt) bool) bool {
	visit := func(body []Stmt) bool { return anyInScope(body, loops, test) }
	for _, st := range stmts {
		if test(st) {
			return true
		}
		switch s := st.(type) {
		case *If:
			if visit(s.Then) || visit(s.Else) {
				return true
			}
		case *Defer:
			if loops && visit(s.Body) {
				return true
			}
		case *While:
			if loops && visit(s.Body) {
				return true
			}
		case *ForRange:
			if loops && visit(s.Body) {
				return true
			}
		case *Switch:
			for _, arm := range s.Cases {
				if visit(arm.Body) {
					return true
				}
			}
			if visit(s.Default) {
				return true
			}
		case *AltBlock:
			for _, arm := range s.Arms {
				if visit(arm.Body) {
					return true
				}
			}
		case *RforkBlock:
			if visit(s.Body) {
				return true
			}
		case *ArenaBlock:
			if visit(s.Body) {
				return true
			}
		}
	}
	return false
}
