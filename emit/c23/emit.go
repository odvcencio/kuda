package c23

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/emit/internal/parfor"
	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// Options configures deterministic C23 code emission.
type Options struct {
	// Observe enables private hooks supplied by the measurement harness only.
	// Site IDs are 1-based indices into Result.Sites.
	Observe bool
	// FactEntry links a test or benchmark as the entrypoint of an
	// uninstrumented FTLC receipt build. The resulting file is never run.
	FactEntry string
	// Durable records and replays external calls through a private KDJ1 journal.
	Durable bool
	// Debug preserves repeated statement locations and hides absolute source paths.
	Debug bool
	// SourceRoot is the optional base directory for #line file names.
	SourceRoot string
	// EmitLineDirectives emits `#line <line> "<file>"` directives mapping back to `.kd` source.
	EmitLineDirectives bool
	// EmitMainWrapper generates an `int main(void)` entrypoint when the module defines a `main` function.
	EmitMainWrapper bool
	// EnableDCE runs target-aware dead-code elimination for TargetC23 before emitting.
	EnableDCE bool
	// FreestandingSandbox forces emission of the synthesized Landlock+Seccomp sandbox helper even
	// when no function declares a `uses` row.
	FreestandingSandbox bool
	// AutoSeccompMain installs the synthesized zero-alloc cBPF seccomp filter at the start of `main()`
	// before executing user code (used by cellrun for defense-in-depth inside Tier-1 cells).
	AutoSeccompMain bool
	// UseFibers lowers `par for`, `par`, `chan<T>`, and `alt` onto the zero-alloc M:N cooperative
	// fiber scheduler. Set it to false for one native thread per branch.
	UseFibers bool
	// FiberWorkers selects the worker count (0 uses thread budgets, 1 needs no pthreads).
	FiberWorkers int
	// MaxFibers overrides the static fiber slab capacity when UseFibers is true (default 1024).
	MaxFibers int
	// FiberStackBytes overrides the per-fiber stack size. A zero value
	// selects 4 KiB for compute, 8 KiB for paths or 32 KiB for durable or network I/O.
	FiberStackBytes int
	// SourceFile overrides mod.SourceFile for `#line` directives when set.
	SourceFile string
}

// DefaultOptions returns the standard C23 emission options.
func DefaultOptions() Options {
	return Options{
		EmitLineDirectives: true,
		EmitMainWrapper:    true,
		EnableDCE:          true,
		UseFibers:          true,
	}
}

// Result holds deterministic generated C23 source and emission metadata.
type Site struct {
	Function string
	Pos      ir.Pos
}

type Result struct {
	Sites        []Site
	Source       string
	SourceSHA256 string
	CapTable     []ir.UsesRow
	WireAsserts  int
	FuncNames    map[string]string // Kuda fn.Name -> emitted C function symbol
}

// Emit lowers a checked ir.Module into deterministic, warning-free GNU23/C23 source.
func Emit(mod *ir.Module, opts Options) (*Result, error) {
	if mod == nil {
		return nil, fmt.Errorf("emit/c23: nil module")
	}
	if opts.SourceRoot != "" && !filepath.IsAbs(opts.SourceRoot) {
		root, err := filepath.Abs(opts.SourceRoot)
		if err != nil {
			return nil, fmt.Errorf("emit/c23: resolve source root: %w", err)
		}
		opts.SourceRoot = root
	}
	workMod := mod
	if opts.EnableDCE {
		workMod = taskDCE(mod)
	}

	e := &emitter{
		mod:          workMod,
		opts:         opts,
		structsByNam: make(map[string]*ir.StructDef, len(workMod.Structs)),
		enumsByNam:   make(map[string]*ir.EnumDef, len(workMod.Enums)),
		errSetsByNam: make(map[string]*ir.ErrorSetDef, len(workMod.ErrorSets)),
		funcsByNam:   make(map[string]*ir.Func, len(workMod.Funcs)),
		externsByNam: make(map[string]*ir.ExternDecl, len(workMod.Externs)),
		globalsByID:  make(map[int]*ir.Global, len(workMod.Globals)),
		funcCNames:   make(map[string]string, len(workMod.Funcs)),
		sliceTypes:   make(map[string]ir.Type),
		vecTypes:     make(map[string]ir.Type),
		optTypes:     make(map[string]ir.Type),
		resTypes:     make(map[string]ir.Type),
		chanTypes:    make(map[string]ir.Type),
		tupleTypes:   make(map[string]ir.Type),
	}
	for _, s := range workMod.Structs {
		e.structsByNam[s.Name] = s
	}
	for _, ed := range workMod.Enums {
		e.enumsByNam[ed.Name] = ed
	}
	for _, es := range workMod.ErrorSets {
		e.errSetsByNam[es.Name] = es
	}
	for _, fn := range workMod.Funcs {
		e.funcsByNam[fn.Name] = fn
		e.funcCNames[fn.Name] = e.mangleFuncName(fn)
	}
	for _, ex := range workMod.Externs {
		e.externsByNam[ex.Name] = ex
	}
	for _, g := range workMod.Globals {
		e.globalsByID[g.ID] = g
	}

	// Ensure layouts are computed for 64-bit C23 target.
	for _, ed := range workMod.Enums {
		if ed.Size == 0 || ed.Align == 0 {
			if err := ed.ComputeLayout(8, e.structsByNam, e.enumsByNam); err != nil {
				return nil, fmt.Errorf("emit/c23: enum %s layout: %w", ed.Name, err)
			}
		}
	}
	for _, s := range workMod.Structs {
		if s.Align == 0 || (len(s.Fields) > 0 && s.Size == 0) {
			if err := s.ComputeLayout(8, e.structsByNam, e.enumsByNam); err != nil {
				return nil, fmt.Errorf("emit/c23: struct %s layout: %w", s.Name, err)
			}
		}
	}

	// Collect capability rows & derived compound C typedefs deterministically.
	e.capTable = collectCapTable(workMod)
	e.collectCompoundTypes()
	feat := e.scanRuntimeFeatures()
	for _, s := range workMod.Structs {
		for _, f := range s.Fields {
			if f.Type.Is128Bit() {
				feat.needWideInt = true
			}
		}
	}
	for _, c := range workMod.Consts {
		if c.Type.Is128Bit() {
			feat.needWideInt = true
		}
	}
	for _, g := range workMod.Globals {
		if g.Type.Is128Bit() {
			feat.needWideInt = true
		}
	}
	for _, fn := range workMod.Funcs {
		if fn.Ret.Is128Bit() {
			feat.needWideInt = true
		}
		for _, p := range fn.Params {
			if p.Type.Is128Bit() {
				feat.needWideInt = true
			}
		}
		for _, l := range fn.Locals {
			if l.Type.Is128Bit() {
				feat.needWideInt = true
			}
		}
	}
	e.feat = feat
	if feat.needStrOps {
		e.registerType(ir.OptionalOf(ir.TyI64))
	}
	if feat.needOSIO || feat.needMmap {
		e.registerType(ir.ResultOf(ir.TySliceU8, nil))
	}
	if feat.needOSIO {
		e.registerType(ir.OptionalOf(ir.TyStr))
		e.registerType(ir.ResultOf(ir.TyUsize, nil))
	}

	needSandbox := opts.FreestandingSandbox || opts.AutoSeccompMain || len(e.capTable) > 0 || feat.needPlan9NS
	needConcurrency := e.hasConcurrency()
	if needConcurrency && opts.UseFibers {
		// A path buffer alone would consume a compute fiber's entire stack.
		minimum := 4096 + feat.pathScratch
		switch {
		case opts.FiberStackBytes <= 0:
			opts.FiberStackBytes = minimum
			if feat.needDurableFS || feat.needNetIO || feat.needProcExec {
				opts.FiberStackBytes = 32768
			}
		case feat.pathScratch > 0 && opts.FiberStackBytes < minimum:
			return nil, fmt.Errorf("emit/c23: file paths require a fiber stack of at least %d bytes", minimum)
		}
	}

	var b strings.Builder
	emitRuntimePreamble(&b, workMod, needSandbox, needConcurrency, feat, opts)

	// Emit static read-only data segment if populated.
	if len(workMod.Data) > 0 {
		e.emitRodata(&b)
	}
	if moduleUsesGrants(workMod) {
		emitGrantRuntime(&b, workMod)
	}

	// Emit forward struct declarations + primitive-independent slice/opt/res typedefs
	// so structs containing slice/opt/res fields (and slices of structs) compile in order.
	e.emitPreTypeCompoundTypedefs(&b)

	// Emit enums & structs in topological dependency order.
	e.emitTypes(&b)

	// Emit remaining enum/struct-dependent slice, optional, result, and channel typedefs.
	e.emitCompoundTypedefs(&b)

	// Emit zero-alloc error trace helper only if the module uses TraceAppend / traced TryExpr.
	if e.usesTrace {
		e.emitTraceAppendHelper(&b)
	}

	// Emit Plan 9 capability schemas and module capability mount table.
	e.emitCapTables(&b)

	// Emit module constants and globals.
	e.emitConstsAndGlobals(&b)
	if workMod.CounterTable != nil && len(workMod.CounterTable.Sites) > 0 {
		fmt.Fprintf(&b, "static uint64_t kd_counters[%d];\nstatic uint8_t kd_counter_overflow = 0;\n", len(workMod.CounterTable.Sites))
		b.WriteString("static inline void kd_counter_add(uint32_t id, uint64_t delta) {\n")
		b.WriteString("    uint64_t cur = kd_counters[id];\n")
		b.WriteString("    if (delta > UINT64_MAX - cur) { kd_counters[id] = UINT64_MAX; kd_counter_overflow = 1; }\n")
		b.WriteString("    else { kd_counters[id] = cur + delta; }\n}\n\n")
	}

	// Emit extern C function prototypes.
	e.emitExternDecls(&b)

	// Emit forward declarations for all module functions.
	e.emitFuncForwardDecls(&b)
	if len(mod.Tasks) > 0 || opts.Durable {
		if err := e.emitTaskRuntime(&b); err != nil {
			return nil, err
		}
	}

	// Emit function bodies.
	for _, fn := range workMod.Funcs {
		if err := e.emitFunc(&b, fn); err != nil {
			return nil, err
		}
	}

	// Emit C `int main(void)` entrypoint wrapper if needed.
	if opts.FactEntry != "" {
		fn := e.funcsByNam[opts.FactEntry]
		if fn == nil || len(fn.Params) > 1 || (len(fn.Params) == 1 && !fn.Params[0].Type.Equal(ir.TyUsize)) {
			return nil, fmt.Errorf("invalid measurement entrypoint %q", opts.FactEntry)
		}
		name := e.funcCNames[opts.FactEntry]
		fmt.Fprintf(&b, "int main(void) { __typeof__(&%s) volatile entry = &%s; ", name, name)
		if len(fn.Params) == 1 {
			b.WriteString("volatile size_t n = 1; (void)entry(n);")
		} else {
			b.WriteString("(void)entry();")
		}
		b.WriteString(" return 0; }\n")
	} else if opts.EmitMainWrapper {
		e.emitMainWrapper(&b)
	}
	b.WriteString("#pragma GCC diagnostic pop\n")

	src := b.String()
	sum := sha256.Sum256([]byte(src))
	return &Result{
		Sites:        e.sites,
		Source:       src,
		SourceSHA256: hex.EncodeToString(sum[:]),
		CapTable:     e.capTable,
		WireAsserts:  e.wireAsserts,
		FuncNames:    e.funcCNames,
	}, nil
}

type emitter struct {
	sites        []Site
	mod          *ir.Module
	opts         Options
	freestanding bool
	structsByNam map[string]*ir.StructDef
	enumsByNam   map[string]*ir.EnumDef
	errSetsByNam map[string]*ir.ErrorSetDef
	usesTrace    bool
	funcsByNam   map[string]*ir.Func
	externsByNam map[string]*ir.ExternDecl
	globalsByID  map[int]*ir.Global
	funcCNames   map[string]string

	capTable    []ir.UsesRow
	wireAsserts int

	sliceTypes map[string]ir.Type
	sliceOrder []string
	vecTypes           map[string]ir.Type
	vecOrder           []string
	vecTypedefsEmitted bool
	optTypes   map[string]ir.Type
	optOrder   []string
	resTypes   map[string]ir.Type
	resOrder   []string
	chanTypes  map[string]ir.Type
	chanOrder  []string
	tupleTypes map[string]ir.Type
	tupleOrder []string

	curFunc        *ir.Func
	deferStk       []deferEntry
	loopBase       int // cleanup stack at the innermost loop entry
	feat           runtimeFeatures
	tmpSeq         int
	lastFile       string
	lastLine       int
	captureMap     map[int]string
	captureRawPtr  map[int]string
	chanSlots      map[int]chanSlotInfo
	chanOrderFn    []chanSlotInfo
	inParWorker    bool
	scopeRootStmts []ir.Stmt
	altRRDecls     []string
	hoistedDefs    strings.Builder
}

type deferEntry struct {
	errOnly         bool
	stmts           []ir.Stmt
	restoreNS       string
	leaveDiskBudget string
}

func sanitizeCIdent(s string) string {
	if s == "" {
		return "kd_anon"
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out[0] >= '0' && out[0] <= '9' {
		out = "_" + out
	}
	if out == "inline" || out == "restrict" {
		out += "_"
	}
	return out
}

func (e *emitter) pkgPrefix() string {
	if e.mod.Package == "" {
		return "kd"
	}
	s := strings.ReplaceAll(strings.ReplaceAll(e.mod.Package, "::", "_"), ".", "_")
	return sanitizeCIdent(s)
}

func (e *emitter) mangleFuncName(fn *ir.Func) string {
	if fn.Name == "main" && e.opts.EmitMainWrapper && len(fn.Params) == 0 && fn.Ret.Kind == ir.TypeI32 {
		return "main"
	}
	if fn.ExportName != "" && fn.ExportName != "main" {
		return sanitizeCIdent(fn.ExportName)
	}
	base := sanitizeCIdent(strings.ReplaceAll(strings.ReplaceAll(fn.Name, "::", "_"), ".", "_"))
	return e.pkgPrefix() + "_" + base
}

func (e *emitter) structCName(name string) string {
	return "kd_" + sanitizeCIdent(name)
}

func (e *emitter) enumCName(name string) string {
	return "kd_" + sanitizeCIdent(name)
}

func (e *emitter) enumVariantConst(enumName, variant string) string {
	return "kd_" + sanitizeCIdent(enumName) + "_" + sanitizeCIdent(variant)
}

func (e *emitter) typeKey(t ir.Type) string {
	switch t.Kind {
	case ir.TypeVoid:
		return "void"
	case ir.TypeBool:
		return "bool"
	case ir.TypeU8:
		return "u8"
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		return "u16"
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE:
		return "u32"
	case ir.TypeU64, ir.TypeU64LE, ir.TypeU64BE:
		return "u64"
	case ir.TypeU128:
		return "u128"
	case ir.TypeI128:
		return "i128"
	case ir.TypeUsize:
		return "usize"
	case ir.TypeI8:
		return "i8"
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		return "i16"
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		return "i32"
	case ir.TypeI64, ir.TypeI64LE, ir.TypeI64BE:
		return "i64"
	case ir.TypeIsize:
		return "isize"
	case ir.TypeF32:
		return "f32"
	case ir.TypeF64:
		return "f64"
	case ir.TypeStr:
		return "str"
	case ir.TypeAny:
		return "any"
	case ir.TypeDuration:
		return "dur"
	case ir.TypeBytes:
		return "bytes"
	case ir.TypeMoney:
		return "money"
	case ir.TypeVec4f:
		return "vec4f"
	case ir.TypeVec4i:
		return "vec4i"
	case ir.TypeVec16u8:
		return "vec16u8"
	case ir.TypeMat4f:
		return "mat4f"
	case ir.TypeVec, ir.TypeMask:
		return ir.VecCTypeName(t)
	case ir.TypeFid:
		return "fid"
	case ir.TypeGrant:
		return "grant"
	case ir.TypeArena:
		return "arena"
	case ir.TypeIdx:
		return "idx"
	case ir.TypeChan:
		if t.Elem == nil {
			return "chan_void"
		}
		return "chan_" + e.typeKey(*t.Elem)
	case ir.TypeSlice:
		if t.Elem == nil {
			return "slice_u8"
		}
		if t.Mutable {
			return "slice_mut_" + e.typeKey(*t.Elem)
		}
		return "slice_" + e.typeKey(*t.Elem)
	case ir.TypeArray:
		if t.Elem == nil {
			return fmt.Sprintf("arr%d_u8", t.ArrayLen)
		}
		return fmt.Sprintf("arr%d_%s", t.ArrayLen, e.typeKey(*t.Elem))
	case ir.TypePtr:
		if t.Elem == nil {
			return "ptr_void"
		}
		if t.Mutable {
			return "mptr_" + e.typeKey(*t.Elem)
		}
		return "ptr_" + e.typeKey(*t.Elem)
	case ir.TypeRef:
		if t.Elem == nil {
			return "ref_void"
		}
		if t.Mutable {
			return "mref_" + e.typeKey(*t.Elem)
		}
		return "ref_" + e.typeKey(*t.Elem)
	case ir.TypeOptional:
		if t.Elem == nil {
			return "opt_void"
		}
		return "opt_" + e.typeKey(*t.Elem)
	case ir.TypeResult:
		okKey := "void"
		if t.Elem != nil {
			okKey = e.typeKey(*t.Elem)
		}
		errKey := "i32"
		if t.ErrType != nil {
			errKey = e.typeKey(*t.ErrType)
		}
		return "res_" + okKey + "_" + errKey
	case ir.TypeStruct:
		return "s_" + sanitizeCIdent(t.Name)
	case ir.TypeEnum:
		return "e_" + sanitizeCIdent(t.Name)
	case ir.TypeTuple:
		parts := make([]string, len(t.Fields))
		for i, f := range t.Fields {
			parts[i] = e.typeKey(f)
		}
		return "tup_" + strings.Join(parts, "_")
	case ir.TypeErrorSet:
		return "es_" + sanitizeCIdent(strings.ReplaceAll(t.Name, "|", "__"))
	default:
		return "i32"
	}
}

func isNicheOptional(t ir.Type) bool {
	if t.Kind != ir.TypeOptional || t.Elem == nil {
		return false
	}
	switch t.Elem.Kind {
	case ir.TypeFid, ir.TypeIdx, ir.TypePtr, ir.TypeRef, ir.TypeSlice:
		return true
	default:
		return false
	}
}

func (e *emitter) cType(t ir.Type) string {
	switch t.Kind {
	case ir.TypeVoid:
		return "void"
	case ir.TypeBool:
		return "bool"
	case ir.TypeU8:
		return "uint8_t"
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		return "uint16_t"
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE:
		return "uint32_t"
	case ir.TypeU64, ir.TypeU64LE, ir.TypeU64BE:
		return "uint64_t"
	case ir.TypeU128:
		return "kd_u128"
	case ir.TypeI128:
		return "kd_i128"
	case ir.TypeUsize:
		return "size_t"
	case ir.TypeI8:
		return "int8_t"
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		return "int16_t"
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		return "int32_t"
	case ir.TypeI64, ir.TypeI64LE, ir.TypeI64BE:
		return "int64_t"
	case ir.TypeIsize:
		return "ptrdiff_t"
	case ir.TypeF32:
		return "float"
	case ir.TypeF64:
		return "double"
	case ir.TypeStr:
		return "kd_str_t"
	case ir.TypeAny:
		return "void *"
	case ir.TypeDuration:
		return "kd_duration_t"
	case ir.TypeBytes:
		return "kd_bytes_t"
	case ir.TypeMoney:
		return "kd_money_t"
	case ir.TypeVec4f:
		return "kd_vec4f"
	case ir.TypeVec4i:
		return "kd_vec4i"
	case ir.TypeVec16u8:
		return "kd_vec16u8"
	case ir.TypeMat4f:
		return "kd_mat4f"
	case ir.TypeVec, ir.TypeMask:
		return ir.VecCTypeName(t)
	case ir.TypeFid:
		return "kd_fid_t"
	case ir.TypeGrant:
		return "kd_grant_t"
	case ir.TypeArena:
		return "kd_arena_t"
	case ir.TypeIdx:
		return "kd_idx_t"
	case ir.TypeChan:
		return "kd_" + e.typeKey(t)
	case ir.TypeSlice:
		if t.Elem != nil && t.Elem.Kind == ir.TypeU8 {
			if t.Mutable {
				return "kd_slice_mut_u8"
			}
			return "kd_slice_u8"
		}
		return "kd_" + e.typeKey(t)
	case ir.TypePtr, ir.TypeRef:
		if t.Elem == nil || t.Elem.Kind == ir.TypeVoid {
			if t.Mutable {
				return "void *"
			}
			return "const void *"
		}
		if t.Mutable {
			return e.cType(*t.Elem) + " *"
		}
		return "const " + e.cType(*t.Elem) + " *"
	case ir.TypeOptional:
		if isNicheOptional(t) {
			return e.cType(*t.Elem)
		}
		return "kd_" + e.typeKey(t)
	case ir.TypeResult:
		return "kd_" + e.typeKey(t)
	case ir.TypeStruct:
		return e.structCName(t.Name)
	case ir.TypeEnum:
		return e.enumCName(t.Name)
	case ir.TypeTuple:
		return "kd_" + e.typeKey(t)
	case ir.TypeArray:
		// Callers declaring variables/fields should use cDecl; fallback pointer if used directly.
		if t.Elem == nil {
			return "uint8_t *"
		}
		return e.cType(*t.Elem) + " *"
	default:
		return "int32_t"
	}
}

// cDecl formats a C variable/field/parameter declaration for `name` of type `t`.
func (e *emitter) cDecl(t ir.Type, name string) string {
	if t.Kind == ir.TypeArray && t.Elem != nil {
		var dims strings.Builder
		cur := t
		for cur.Kind == ir.TypeArray && cur.Elem != nil {
			fmt.Fprintf(&dims, "[%d]", cur.ArrayLen)
			cur = *cur.Elem
		}
		return fmt.Sprintf("%s %s%s", e.cType(cur), name, dims.String())
	}
	ct := e.cType(t)
	if strings.HasSuffix(ct, "*") {
		return ct + name
	}
	return ct + " " + name
}

func (e *emitter) registerType(t ir.Type) {
	switch t.Kind {
	case ir.TypeSlice:
		if t.Elem != nil {
			e.registerType(*t.Elem)
			if t.Elem.Kind == ir.TypeU8 {
				return // predefined in runtime header
			}
		}
		k := e.typeKey(t)
		if _, ok := e.sliceTypes[k]; !ok {
			e.sliceTypes[k] = t
			e.sliceOrder = append(e.sliceOrder, k)
		}
	case ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeIdx:
		if t.Elem != nil {
			e.registerType(*t.Elem)
		}
	case ir.TypeVec, ir.TypeMask:
		e.registerVecType(t)
	case ir.TypeChan:
		if t.Elem != nil {
			e.registerType(*t.Elem)
		}
		k := e.typeKey(t)
		if _, ok := e.chanTypes[k]; !ok {
			e.chanTypes[k] = t
			e.chanOrder = append(e.chanOrder, k)
		}
	case ir.TypeOptional:
		if t.Elem != nil {
			e.registerType(*t.Elem)
		}
		if !isNicheOptional(t) {
			k := e.typeKey(t)
			if _, ok := e.optTypes[k]; !ok {
				e.optTypes[k] = t
				e.optOrder = append(e.optOrder, k)
			}
		}
	case ir.TypeResult:
		if t.Elem != nil {
			e.registerType(*t.Elem)
		}
		if t.ErrType != nil {
			e.registerType(*t.ErrType)
		}
		k := e.typeKey(t)
		if _, ok := e.resTypes[k]; !ok {
			e.resTypes[k] = t
			e.resOrder = append(e.resOrder, k)
		}
	case ir.TypeTuple:
		for _, f := range t.Fields {
			e.registerType(f)
		}
		k := e.typeKey(t)
		if _, ok := e.tupleTypes[k]; !ok {
			e.tupleTypes[k] = t
			e.tupleOrder = append(e.tupleOrder, k)
		}
	}
}

func (e *emitter) collectCompoundTypes() {
	for _, s := range e.mod.Structs {
		for _, f := range s.Fields {
			e.registerType(f.Type)
		}
	}
	for _, ed := range e.mod.Enums {
		for _, v := range ed.Variants {
			for _, pt := range v.PayloadTypes {
				e.registerType(pt)
			}
			for _, pf := range v.PayloadFields {
				e.registerType(pf.Type)
			}
		}
	}
	for _, g := range e.mod.Globals {
		e.registerType(g.Type)
	}
	for _, ex := range e.mod.Externs {
		for _, p := range ex.Params {
			e.registerType(p.Type)
		}
		e.registerType(ex.Ret)
	}
	for _, fn := range e.mod.Funcs {
		for _, p := range fn.Params {
			e.registerType(p.Type)
		}
		for _, l := range fn.Locals {
			e.registerType(l.Type)
		}
		e.registerType(fn.Ret)
		e.scanStmtsForTypes(fn.Body)
	}
}

func (e *emitter) scanExprForTypes(ex ir.Expr) {
	if ex == nil {
		return
	}
	e.registerType(ex.Type())
	switch x := ex.(type) {
	case *ir.Unary:
		e.scanExprForTypes(x.Operand)
	case *ir.Binary:
		e.scanExprForTypes(x.Left)
		e.scanExprForTypes(x.Right)
	case *ir.Cast:
		e.scanExprForTypes(x.Src)
	case *ir.FieldGet:
		e.scanExprForTypes(x.Base)
	case *ir.IndexGet:
		e.scanExprForTypes(x.Base)
		e.scanExprForTypes(x.Index)
	case *ir.StructLit:
		for _, f := range x.Fields {
			e.scanExprForTypes(f.Val)
		}
	case *ir.ArrayLit:
		for _, el := range x.Elems {
			e.scanExprForTypes(el)
		}
	case *ir.TupleLit:
		e.registerType(x.Ty)
		for _, el := range x.Elems {
			e.scanExprForTypes(el)
		}
	case *ir.TupleGet:
		e.registerType(x.Ty)
		e.scanExprForTypes(x.Base)
	case *ir.CapAcquire:
		e.registerType(x.Ty)
	case *ir.CapInvoke:
		e.registerType(x.Ty)
		e.scanExprForTypes(x.Grant)
		for _, a := range x.Args {
			e.scanExprForTypes(a)
		}
	case *ir.CapDelegate:
		e.registerType(x.Ty)
		e.scanExprForTypes(x.Grant)
	case *ir.MakeEnum:
		for _, p := range x.Payload {
			e.scanExprForTypes(p)
		}
	case *ir.TagOf:
		e.scanExprForTypes(x.Val)
	case *ir.MemLoad:
		e.scanExprForTypes(x.Addr)
	case *ir.MemEq:
		e.scanExprForTypes(x.A)
		e.scanExprForTypes(x.B)
		e.scanExprForTypes(x.Len)
	case *ir.SliceMake:
		e.scanExprForTypes(x.Ptr)
		e.scanExprForTypes(x.Len)
	case *ir.SlicePtr:
		e.scanExprForTypes(x.Slice)
	case *ir.SliceLen:
		e.scanExprForTypes(x.Slice)
	case *ir.SliceSub:
		e.scanExprForTypes(x.Slice)
		e.scanExprForTypes(x.Start)
		e.scanExprForTypes(x.End)
	case *ir.SimdOp:
		for _, a := range x.Args {
			e.scanExprForTypes(a)
		}
		e.scanExprForTypes(x.Active)
	case *ir.MathUnary:
		e.scanExprForTypes(x.Arg)
	case *ir.MathBinary:
		e.scanExprForTypes(x.A)
		e.scanExprForTypes(x.B)
	case *ir.MulHigh:
		e.scanExprForTypes(x.Left)
		e.scanExprForTypes(x.Right)
	case *ir.Call:
		for _, a := range x.Args {
			e.scanExprForTypes(a)
		}
	case *ir.ChanMake:
		e.scanExprForTypes(x.Cap)
	case *ir.RecvExpr:
		e.scanExprForTypes(x.Channel)
	case *ir.TryExpr:
		e.scanExprForTypes(x.Operand)
		if x.TraceBuf != nil {
			e.usesTrace = true
			e.scanExprForTypes(x.TraceBuf)
		}
	case *ir.ResultMake:
		e.registerType(x.Ty)
		e.scanExprForTypes(x.Value)
	case *ir.ResultTag:
		e.scanExprForTypes(x.Base)
	case *ir.ResultPayload:
		e.scanExprForTypes(x.Base)
	}
}

func (e *emitter) scanStmtsForTypes(stmts []ir.Stmt) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			e.scanExprForTypes(s.Val)
		case *ir.GlobalSet:
			e.scanExprForTypes(s.Val)
		case *ir.FieldSet:
			e.scanExprForTypes(s.Base)
			e.scanExprForTypes(s.Val)
		case *ir.IndexSet:
			e.scanExprForTypes(s.Base)
			e.scanExprForTypes(s.Index)
			e.scanExprForTypes(s.Val)
		case *ir.MemStore:
			e.scanExprForTypes(s.Addr)
			e.scanExprForTypes(s.Val)
		case *ir.SimdStore:
			e.registerVecType(s.Value.Type())
			e.registerVecType(s.Mask.Type())
			e.scanExprForTypes(s.Base)
			e.scanExprForTypes(s.Index)
			e.scanExprForTypes(s.Value)
			e.scanExprForTypes(s.Mask)
		case *ir.MemCopy:
			e.scanExprForTypes(s.Dst)
			e.scanExprForTypes(s.Src)
			e.scanExprForTypes(s.Len)
		case *ir.MemZero:
			e.scanExprForTypes(s.Dst)
			e.scanExprForTypes(s.Len)
		case *ir.If:
			e.scanExprForTypes(s.Cond)
			e.scanStmtsForTypes(s.Then)
			e.scanStmtsForTypes(s.Else)
		case *ir.While:
			e.scanExprForTypes(s.Cond)
			e.scanStmtsForTypes(s.Body)
		case *ir.ForRange:
			e.scanExprForTypes(s.Start)
			e.scanExprForTypes(s.End)
			e.scanStmtsForTypes(s.Body)
		case *ir.Switch:
			e.scanExprForTypes(s.Scrutinee)
			for _, c := range s.Cases {
				e.scanStmtsForTypes(c.Body)
			}
			e.scanStmtsForTypes(s.Default)
		case *ir.Return:
			e.scanExprForTypes(s.Val)
		case *ir.Fail:
			e.scanExprForTypes(s.Val)
		case *ir.TraceAppend:
			e.usesTrace = true
			e.scanExprForTypes(s.Buffer)
		case *ir.Defer:
			e.scanStmtsForTypes(s.Body)
		case *ir.ArenaBlock:
			e.scanExprForTypes(s.Capacity)
			e.scanStmtsForTypes(s.Body)
		case *ir.RforkBlock:
			e.scanExprForTypes(s.Flags)
			e.scanStmtsForTypes(s.Body)
		case *ir.MountStmt:
			e.scanExprForTypes(s.Source)
			e.scanExprForTypes(s.Target)
			e.scanExprForTypes(s.Flags)
		case *ir.BindStmt:
			e.scanExprForTypes(s.Source)
			e.scanExprForTypes(s.Target)
			e.scanExprForTypes(s.Flags)
		case *ir.ParBlock:
			for _, br := range s.Branches {
				e.scanStmtsForTypes(br)
			}
		case *ir.AltBlock:
			for _, arm := range s.Arms {
				e.scanExprForTypes(arm.Channel)
				e.scanExprForTypes(arm.SendVal)
				e.scanStmtsForTypes(arm.Body)
			}
		case *ir.SendStmt:
			e.scanExprForTypes(s.Channel)
			e.scanExprForTypes(s.Val)
		case *ir.CapRevoke:
			e.scanExprForTypes(s.Grant)
		case *ir.CapClunk:
			e.scanExprForTypes(s.Grant)
		case *ir.Eval:
			e.scanExprForTypes(s.Expr)
		}
	}
}

func (e *emitter) scanRuntimeFeatures() runtimeFeatures {
	var feat runtimeFeatures
	var scanExpr func(ir.Expr)
	var scanStmts func([]ir.Stmt)

	scanExpr = func(ex ir.Expr) {
		if ex == nil {
			return
		}
		if ex.Type().Is128Bit() {
			feat.needWideInt = true
		}
		switch x := ex.(type) {
		case *ir.ConstInt128:
			feat.needWideInt = true
		case *ir.MulHigh:
			feat.needWideInt = true
			scanExpr(x.Left)
			scanExpr(x.Right)
		case *ir.Unary:
			scanExpr(x.Operand)
		case *ir.Binary:
			scanExpr(x.Left)
			scanExpr(x.Right)
		case *ir.Cast:
			scanExpr(x.Src)
		case *ir.FieldGet:
			scanExpr(x.Base)
		case *ir.IndexGet:
			scanExpr(x.Base)
			scanExpr(x.Index)
			case *ir.StructLit:
			for _, f := range x.Fields {
				scanExpr(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				scanExpr(el)
			}
		case *ir.TupleLit:
			for _, el := range x.Elems {
				scanExpr(el)
			}
		case *ir.TupleGet:
			scanExpr(x.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			scanExpr(x.Grant)
			for _, a := range x.Args {
				scanExpr(a)
			}
		case *ir.CapDelegate:
			scanExpr(x.Grant)
		case *ir.MakeEnum:
			for _, p := range x.Payload {
				scanExpr(p)
			}
		case *ir.TagOf:
			scanExpr(x.Val)
		case *ir.MemLoad:
			scanExpr(x.Addr)
		case *ir.MemEq:
			scanExpr(x.A)
			scanExpr(x.B)
			scanExpr(x.Len)
		case *ir.SliceMake:
			scanExpr(x.Ptr)
			scanExpr(x.Len)
		case *ir.SlicePtr:
			scanExpr(x.Slice)
		case *ir.SliceLen:
			scanExpr(x.Slice)
		case *ir.SliceSub:
			scanExpr(x.Slice)
			scanExpr(x.Start)
			scanExpr(x.End)
		case *ir.SimdOp:
			for _, a := range x.Args {
				scanExpr(a)
			}
			scanExpr(x.Active)
		case *ir.MathUnary:
			scanExpr(x.Arg)
		case *ir.MathBinary:
			scanExpr(x.A)
			scanExpr(x.B)
		case *ir.ChanMake:
			scanExpr(x.Cap)
		case *ir.RecvExpr:
			scanExpr(x.Channel)
		case *ir.TryExpr:
			scanExpr(x.Operand)
		case *ir.Call:
			switch {
			case strings.HasPrefix(x.FuncName, "p9::"),
				strings.HasPrefix(x.FuncName, "memfs::"),
				x.FuncName == "plan9::open",
				x.FuncName == "plan9::read",
				x.FuncName == "plan9::write",
				x.FuncName == "plan9::stat",
				x.FuncName == "plan9::walk",
				x.FuncName == "plan9::ctl":
				feat.needPlan9NS = true
			case x.FuncName == "str::eq", x.FuncName == "str::starts_with", x.FuncName == "str::contains",
				x.FuncName == "str::index_of", x.FuncName == "str::parse_i64",
				x.FuncName == "str::slice", x.FuncName == "str::split_line", x.FuncName == "str::from_bytes",
				x.FuncName == "str.eq", x.FuncName == "str.starts_with", x.FuncName == "str.contains",
				x.FuncName == "str.index_of", x.FuncName == "str.parse_i64",
				x.FuncName == "str.slice", x.FuncName == "str.split_line", x.FuncName == "str.from_bytes":
				feat.needStrOps = true
			case x.FuncName == "fs::exists", x.FuncName == "fs::read_file", x.FuncName == "fs::write_file", x.FuncName == "fs::create_executable":
				feat.needOSIO = true
				feat.pathScratch = max(feat.pathScratch, 4096)
			case x.FuncName == "os::argc", x.FuncName == "os::argv", x.FuncName == "os::env", x.FuncName == "os::exit",
				x.FuncName == "io::read_stdin", x.FuncName == "clock::wall_ns", x.FuncName == "rand::u64":
				feat.needOSIO = true
			case x.FuncName == "fs::open_append", x.FuncName == "fs::open_rw", x.FuncName == "fs::open_ro",
				x.FuncName == "fs::pread", x.FuncName == "fs::pwrite", x.FuncName == "fs::append",
				x.FuncName == "fs::fsync", x.FuncName == "fs::fsize", x.FuncName == "fs::truncate",
				x.FuncName == "fs::rename", x.FuncName == "fs::sync_dir", x.FuncName == "fs::mkdir_all",
				x.FuncName == "fs::close",
				x.FuncName == "fs.open_append", x.FuncName == "fs.open_rw", x.FuncName == "fs.open_ro",
				x.FuncName == "fs.pread", x.FuncName == "fs.pwrite", x.FuncName == "fs.append",
				x.FuncName == "fs.fsync", x.FuncName == "fs.fsize", x.FuncName == "fs.truncate",
				x.FuncName == "fs.rename", x.FuncName == "fs.sync_dir", x.FuncName == "fs.mkdir_all",
				x.FuncName == "fs.close":
				feat.needDurableFS = true
				switch x.FuncName {
				case "fs::rename", "fs.rename":
					feat.pathScratch = 8192
				case "fs::open_append", "fs::open_rw", "fs::open_ro", "fs::sync_dir", "fs::mkdir_all",
					"fs.open_append", "fs.open_rw", "fs.open_ro", "fs.sync_dir", "fs.mkdir_all":
					feat.pathScratch = max(feat.pathScratch, 4096)
				}
			case netPrimitive(x.FuncName), x.FuncName == "net::listen", x.FuncName == "net::local_port", x.FuncName == "net::accept",
				x.FuncName == "net::accept_timeout", x.FuncName == "net::dial", x.FuncName == "net::read",
				x.FuncName == "net::read_timeout", x.FuncName == "net::write", x.FuncName == "net::close",
				x.FuncName == "net.listen", x.FuncName == "net.local_port", x.FuncName == "net.accept",
				x.FuncName == "net.accept_timeout", x.FuncName == "net.dial", x.FuncName == "net.read",
				x.FuncName == "net.read_timeout", x.FuncName == "net.write", x.FuncName == "net.close":
				feat.needNetIO = true
			case procPrimitive(x.FuncName):
				feat.needProcExec = true
			case strings.HasPrefix(x.FuncName, "atomic::"),
				strings.HasPrefix(x.FuncName, "cancel::"),
				x.FuncName == "os::cpu_count", x.FuncName == "par::cpu_count", x.FuncName == "sys::cpu_count", x.FuncName == "cpu::count":
				feat.needAtomics = true
			case x.FuncName == "fs::mmap_ro", x.FuncName == "fs::munmap":
				feat.needMmap = true
				if x.FuncName == "fs::mmap_ro" {
					feat.pathScratch = max(feat.pathScratch, 4096)
				}
			case x.FuncName == "mem::rss_bytes", x.FuncName == "disk::set_write_budget", x.FuncName == "disk::bytes_written":
				feat.needBudget = true
			case x.FuncName == "arena::alloc_bytes", x.FuncName == "arena::remaining",
				x.FuncName == "Arena.alloc_bytes", x.FuncName == "Arena.remaining",
				x.FuncName == "&mut Arena.alloc_bytes", x.FuncName == "&mut Arena.remaining":
				feat.needArenaOps = true
			case x.FuncName == "money_mul_bps", x.FuncName == "money::mul_bps", x.FuncName == "Money.mul_bps":
				feat.needMoneyBps = true
			}
			for _, a := range x.Args {
				scanExpr(a)
			}
		}
	}

	scanStmts = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				scanExpr(s.Val)
			case *ir.GlobalSet:
				scanExpr(s.Val)
			case *ir.FieldSet:
				scanExpr(s.Base)
				scanExpr(s.Val)
			case *ir.IndexSet:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Val)
			case *ir.MemStore:
				scanExpr(s.Addr)
				scanExpr(s.Val)
			case *ir.SimdStore:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Value)
				scanExpr(s.Mask)
			case *ir.MemCopy:
				scanExpr(s.Dst)
				scanExpr(s.Src)
				scanExpr(s.Len)
			case *ir.MemZero:
				scanExpr(s.Dst)
				scanExpr(s.Len)
			case *ir.If:
				scanExpr(s.Cond)
				scanStmts(s.Then)
				scanStmts(s.Else)
			case *ir.While:
				scanExpr(s.Cond)
				scanStmts(s.Body)
			case *ir.ForRange:
				scanExpr(s.Start)
				scanExpr(s.End)
				scanStmts(s.Body)
			case *ir.Switch:
				scanExpr(s.Scrutinee)
				for _, c := range s.Cases {
					scanStmts(c.Body)
				}
				scanStmts(s.Default)
			case *ir.Return:
				scanExpr(s.Val)
			case *ir.Fail:
				scanExpr(s.Val)
			case *ir.Defer:
				scanStmts(s.Body)
			case *ir.ArenaBlock:
				scanExpr(s.Capacity)
				scanStmts(s.Body)
			case *ir.RforkBlock:
				feat.needPlan9NS = true
				scanExpr(s.Flags)
				scanStmts(s.Body)
			case *ir.MountStmt:
				feat.needPlan9NS = true
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ir.BindStmt:
				feat.needPlan9NS = true
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					scanStmts(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					scanExpr(arm.Channel)
					scanExpr(arm.SendVal)
					scanStmts(arm.Body)
				}
			case *ir.SendStmt:
				scanExpr(s.Channel)
				scanExpr(s.Val)
	case *ir.Eval:
				scanExpr(s.Expr)
			}
		}
	}

	for _, fn := range e.mod.Funcs {
		if _, ok := ir.DiskWriteBudget(fn.Attrs); ok {
			feat.needBudget = true
		}
		scanStmts(fn.Body)
	}
	return feat
}

func collectCapTable(mod *ir.Module) []ir.UsesRow {
	seen := make(map[string]ir.UsesRow)
	for _, fn := range mod.Funcs {
		for _, u := range fn.Uses {
			key := u.Path + "|" + u.Mode.String()
			if _, ok := seen[key]; !ok {
				seen[key] = u
			}
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ir.UsesRow, 0, len(keys))
	for _, k := range keys {
		out = append(out, seen[k])
	}
	return out
}

func (e *emitter) emitLineDirective(b *strings.Builder, pos ir.Pos) {
	if !e.opts.EmitLineDirectives || pos.Line <= 0 {
		return
	}
	file := pos.File
	if file == "" {
		file = e.opts.SourceFile
	}
	if file == "" {
		file = e.mod.SourceFile
	}
	if file == "" {
		file = e.pkgPrefix() + ".kd"
	}
	if e.opts.Debug || e.opts.SourceRoot != "" {
		file = filepath.Clean(file)
		if root := e.opts.SourceRoot; root != "" && filepath.IsAbs(file) {
			if rel, err := filepath.Rel(root, file); err == nil && filepath.IsLocal(rel) {
				file = rel
			}
		}
		if filepath.IsAbs(file) {
			file = filepath.Base(file)
		}
		file = filepath.ToSlash(file)
	}
	// Function bodies are buffered before their signatures. Even consecutive
	// identical positions can refer to separate generated C lines.
	if !e.opts.Debug && file == e.lastFile && pos.Line == e.lastLine {
		return
	}
	e.lastFile = file
	e.lastLine = pos.Line
	fmt.Fprintf(b, "#line %d %s\n", pos.Line, escapeCString(file))
}

func (e *emitter) emitRodata(b *strings.Builder) {
	fmt.Fprintf(b, "[[maybe_unused]] static const uint8_t kd_rodata[%d] = {\n   ", len(e.mod.Data))
	for i, v := range e.mod.Data {
		if i > 0 && i%16 == 0 {
			b.WriteString("\n   ")
		}
		fmt.Fprintf(b, " 0x%02x,", v)
	}
	b.WriteString("\n};\n\n")
}

// emitTypes emits all enums and structs in deterministic topological order with
// `_Static_assert` proofs for `@wire`, `@repr(c)`, `@repr(packed)`, and tagged unions.
func (e *emitter) emitTypes(b *strings.Builder) {
	// FTLC emits SSE/AVX on x86-64. Those instructions already produce
	// negative quiet NaNs for invalid operations. Keep that loop shape
	// visible to its vectorizer. Other targets normalize invalid results.
	b.WriteString("#if defined(__x86_64__) && defined(__FTLC__)\n")
	b.WriteString("#define KD_IEEE_BINARY(T,X,OP,Y,N) (((T)(X)) OP ((T)(Y)))\n")
	b.WriteString("#else\n")
	b.WriteString("#define KD_IEEE_BINARY(T,X,OP,Y,N) ({ T kd_x=(X); T kd_y=(Y); T kd_v=kd_x OP kd_y; kd_v!=kd_v && kd_x==kd_x && kd_y==kd_y ? (N) : kd_v; })\n")
	b.WriteString("#endif\n\n")

	emittedEnum := make(map[string]bool, len(e.mod.Enums))
	emittedStruct := make(map[string]bool, len(e.mod.Structs))

	var visitType func(ir.Type)
	var emitEnum func(*ir.EnumDef)
	var emitStruct func(*ir.StructDef)

	visitType = func(t ir.Type) {
		switch t.Kind {
		case ir.TypeStruct:
			if sd, ok := e.structsByNam[t.Name]; ok && !emittedStruct[sd.Name] {
				emitStruct(sd)
			}
		case ir.TypeEnum:
			if ed, ok := e.enumsByNam[t.Name]; ok && !emittedEnum[ed.Name] {
				emitEnum(ed)
			}
		case ir.TypeArray, ir.TypeOptional, ir.TypeResult:
			if t.Elem != nil {
				visitType(*t.Elem)
			}
			if t.ErrType != nil {
				visitType(*t.ErrType)
			}
		case ir.TypeTuple:
			for _, f := range t.Fields {
				visitType(f)
			}
		}
	}

	emitEnum = func(ed *ir.EnumDef) {
		if emittedEnum[ed.Name] {
			return
		}
		emittedEnum[ed.Name] = true
		for _, v := range ed.Variants {
			for _, pt := range v.PayloadTypes {
				visitType(pt)
			}
			for _, pf := range v.PayloadFields {
				visitType(pf.Type)
			}
		}
		e.emitLineDirective(b, ed.Pos)
		tagCType := e.cType(ir.Type{Kind: ed.Repr})
		cname := e.enumCName(ed.Name)

		if len(ed.Variants) > 0 {
			b.WriteString("enum {\n")
			for _, v := range ed.Variants {
				fmt.Fprintf(b, "    %s = %d,\n", e.enumVariantConst(ed.Name, v.Name), v.Discriminant)
			}
			b.WriteString("};\n")
		}

		if !ed.HasPayload {
			fmt.Fprintf(b, "typedef %s %s;\n", tagCType, cname)
		} else {
			fmt.Fprintf(b, "typedef struct {\n")
			fmt.Fprintf(b, "    %s tag;\n", tagCType)
			b.WriteString("    union {\n")
			for _, v := range ed.Variants {
				vName := sanitizeCIdent(v.Name)
				if len(v.PayloadFields) > 0 {
					b.WriteString("        struct {\n")
					for _, pf := range v.PayloadFields {
						fmt.Fprintf(b, "            %s;\n", e.cDecl(pf.Type, sanitizeCIdent(pf.Name)))
					}
					fmt.Fprintf(b, "        } %s;\n", vName)
				} else if len(v.PayloadTypes) > 0 {
					b.WriteString("        struct {\n")
					for idx, pt := range v.PayloadTypes {
						fmt.Fprintf(b, "            %s;\n", e.cDecl(pt, fmt.Sprintf("f%d", idx)))
					}
					fmt.Fprintf(b, "        } %s;\n", vName)
				}
			}
			b.WriteString("    } payload;\n")
			fmt.Fprintf(b, "} %s;\n", cname)
		}
		if ed.Size > 0 {
			fmt.Fprintf(b, "_Static_assert(sizeof(%s) == %d, \"enum %s layout size\");\n", cname, ed.Size, ed.Name)
			e.wireAsserts++
		}
		b.WriteByte('\n')
	}

	emitStruct = func(s *ir.StructDef) {
		if emittedStruct[s.Name] {
			return
		}
		emittedStruct[s.Name] = true
		for _, f := range s.Fields {
			visitType(f.Type)
		}
		e.emitLineDirective(b, s.Pos)
		cname := e.structCName(s.Name)
		attr := ""
		switch s.Repr {
		case ir.ReprWire:
			if s.Align > 1 && s.Size%s.Align == 0 {
				attr = fmt.Sprintf(" __attribute__((packed, aligned(%d)))", s.Align)
			} else {
				attr = " __attribute__((packed))"
			}
		case ir.ReprPacked:
			attr = " __attribute__((packed))"
		}
		fmt.Fprintf(b, "typedef struct%s %s {\n", attr, cname)
		if len(s.Fields) == 0 {
			b.WriteString("    uint8_t _empty;\n")
		} else {
			for _, f := range s.Fields {
				fmt.Fprintf(b, "    %s;\n", e.cDecl(f.Type, sanitizeCIdent(f.Name)))
			}
		}
		fmt.Fprintf(b, "} %s;\n", cname)
		if len(s.Fields) > 0 && s.Size > 0 {
			fmt.Fprintf(b, "_Static_assert(sizeof(%s) == %d, \"%s @%s(size=%d)\");\n",
				cname, s.Size, s.Name, s.Repr.String(), s.Size)
			e.wireAsserts++
			if s.Repr == ir.ReprWire || s.Repr == ir.ReprC || s.Repr == ir.ReprPacked || s.Spec != nil {
				for _, f := range s.Fields {
					fmt.Fprintf(b, "_Static_assert(offsetof(%s, %s) == %d, \"%s.%s offset\");\n",
						cname, sanitizeCIdent(f.Name), f.Offset, s.Name, f.Name)
					e.wireAsserts++
				}
			}
		}
		b.WriteByte('\n')
	}

	for _, ed := range e.mod.Enums {
		emitEnum(ed)
	}
	for _, s := range e.mod.Structs {
		emitStruct(s)
	}
}

func typeUsesUserDef(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeStruct, ir.TypeEnum:
		return true
	case ir.TypeSlice, ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeOptional, ir.TypeIdx, ir.TypeChan:
		return t.Elem != nil && typeUsesUserDef(*t.Elem)
	case ir.TypeResult:
		return (t.Elem != nil && typeUsesUserDef(*t.Elem)) || (t.ErrType != nil && (t.ErrType.Kind == ir.TypeErrorSet || typeUsesUserDef(*t.ErrType)))
	case ir.TypeTuple:
		for _, f := range t.Fields {
			if typeUsesUserDef(f) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func typeUsesEnum(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeEnum:
		return true
	case ir.TypeSlice, ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeOptional, ir.TypeIdx, ir.TypeChan:
		return t.Elem != nil && typeUsesEnum(*t.Elem)
	case ir.TypeResult:
		return (t.Elem != nil && typeUsesEnum(*t.Elem)) || (t.ErrType != nil && typeUsesEnum(*t.ErrType))
	case ir.TypeTuple:
		for _, f := range t.Fields {
			if typeUsesEnum(f) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func (e *emitter) emitSliceTypedef(b *strings.Builder, k string, t ir.Type) {
	if t.Elem == nil {
		return
	}
	elemCT := e.cType(*t.Elem)
	if t.Mutable {
		fmt.Fprintf(b, "typedef struct { %s * restrict ptr; size_t len; } kd_%s;\n", elemCT, k)
	} else {
		fmt.Fprintf(b, "typedef struct { const %s *ptr; size_t len; } kd_%s;\n", elemCT, k)
	}
}

func (e *emitter) emitTupleTypedef(b *strings.Builder, k string, t ir.Type) {
	fmt.Fprintf(b, "typedef struct { ")
	for i, ft := range t.Fields {
		fmt.Fprintf(b, "%s; ", e.cDecl(ft, fmt.Sprintf("f%d", i)))
	}
	fmt.Fprintf(b, "} kd_%s;\n", k)
}

func (e *emitter) emitOptTypedef(b *strings.Builder, k string, t ir.Type) {
	if t.Elem == nil {
		return
	}
	guard := ""
	switch k {
	case "opt_i64":
		guard = "KD_OPT_I64_DEFINED"
	case "opt_str":
		guard = "KD_OPT_STR_DEFINED"
	}
	if guard != "" {
		fmt.Fprintf(b, "#ifndef %s\n#define %s 1\n", guard, guard)
	}
	fmt.Fprintf(b, "typedef struct { bool has_val; %s; } kd_%s;\n", e.cDecl(*t.Elem, "val"), k)
	if guard != "" {
		b.WriteString("#endif\n")
	}
}

func (e *emitter) emitResTypedef(b *strings.Builder, k string, t ir.Type) {
	if ir.IsTypedErrorResult(t) {
		es := e.errSetsByNam[t.ErrType.Name]
		tagCT := "uint8_t"
		if es != nil && len(es.Members) > 255 {
			tagCT = "uint32_t"
		}
		fmt.Fprintf(b, "typedef struct {\n    %s tag;\n", tagCT)
		hasFields := false
		if t.Elem != nil && t.Elem.Kind != ir.TypeVoid {
			hasFields = true
		}
		if es != nil && len(es.Members) > 0 {
			hasFields = true
		}
		if hasFields {
			b.WriteString("    union {\n")
			if t.Elem != nil && t.Elem.Kind != ir.TypeVoid {
				fmt.Fprintf(b, "        %s;\n", e.cDecl(*t.Elem, "ok"))
			}
			if es != nil {
				for i, m := range es.Members {
					tag := es.Tags[i]
					if m.Kind != ir.TypeVoid {
						fmt.Fprintf(b, "        %s;\n", e.cDecl(m, fmt.Sprintf("e%d", tag)))
					}
				}
			}
			b.WriteString("    } payload;\n")
		}
		fmt.Fprintf(b, "} kd_%s;\n", k)
		return
	}
	errCT := "int32_t"
	if t.ErrType != nil {
		errCT = e.cType(*t.ErrType)
	}
	guard := ""
	switch k {
	case "res_slice_u8_i32":
		guard = "KD_RES_SLICE_U8_I32_DEFINED"
	case "res_usize_i32":
		guard = "KD_RES_USIZE_I32_DEFINED"
	}
	if guard != "" {
		fmt.Fprintf(b, "#ifndef %s\n#define %s 1\n", guard, guard)
	}
	if t.Elem == nil || t.Elem.Kind == ir.TypeVoid {
		fmt.Fprintf(b, "typedef struct { %s err; } kd_%s;\n", errCT, k)
	} else {
		fmt.Fprintf(b, "typedef struct { %s err; %s; } kd_%s;\n", errCT, e.cDecl(*t.Elem, "val"), k)
	}
	if guard != "" {
		b.WriteString("#endif\n")
	}
}

func (e *emitter) emitPreTypeCompoundTypedefs(b *strings.Builder) {
	wrote := false
	for _, s := range e.mod.Structs {
		cname := e.structCName(s.Name)
		fmt.Fprintf(b, "typedef struct %s %s;\n", cname, cname)
		wrote = true
	}
	for _, k := range e.tupleOrder {
		t := e.tupleTypes[k]
		if typeUsesUserDef(t) {
			continue
		}
		e.emitTupleTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.sliceOrder {
		t := e.sliceTypes[k]
		if t.Elem == nil || typeUsesEnum(*t.Elem) {
			continue
		}
		e.emitSliceTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.optOrder {
		t := e.optTypes[k]
		if t.Elem == nil || typeUsesUserDef(*t.Elem) {
			continue
		}
		e.emitOptTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.resOrder {
		t := e.resTypes[k]
		if typeUsesUserDef(t) {
			continue
		}
		e.emitResTypedef(b, k, t)
		wrote = true
	}
	if wrote {
		b.WriteByte('\n')
	}
	e.emitVecTypedefs(b)
}

func (e *emitter) emitCompoundTypedefs(b *strings.Builder) {
	wrote := false
	for _, k := range e.tupleOrder {
		t := e.tupleTypes[k]
		if !typeUsesUserDef(t) {
			continue
		}
		e.emitTupleTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.sliceOrder {
		t := e.sliceTypes[k]
		if t.Elem == nil || !typeUsesEnum(*t.Elem) {
			continue
		}
		e.emitSliceTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.optOrder {
		t := e.optTypes[k]
		if t.Elem == nil || !typeUsesUserDef(*t.Elem) {
			continue
		}
		e.emitOptTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.resOrder {
		t := e.resTypes[k]
		if !typeUsesUserDef(t) {
			continue
		}
		e.emitResTypedef(b, k, t)
		wrote = true
	}
	for _, k := range e.chanOrder {
		t := e.chanTypes[k]
		e.emitChanTypedef(b, k, t)
		wrote = true
	}
	for _, fn := range e.mod.Funcs {
		if fn.Ret.Kind == ir.TypeArray {
			fmt.Fprintf(b, "%s { %s; };\n", e.functionResult(fn), e.cDecl(fn.Ret, "items"))
			wrote = true
		}
	}
	if wrote {
		b.WriteByte('\n')
	}
	e.emitVecTypedefs(b)
}

func (e *emitter) emitCapTables(b *strings.Builder) {
	for _, capDecl := range e.mod.Caps {
		e.emitLineDirective(b, capDecl.Pos)
		sym := "kd_cap_schema_" + sanitizeCIdent(capDecl.Name)
		fmt.Fprintf(b, "[[maybe_unused]] static const char * const %s_mount = %s;\n", sym, escapeCString(capDecl.MountPath))
		if len(capDecl.Entries) > 0 {
			fmt.Fprintf(b, "[[maybe_unused]] static const kd_cap_schema_entry_t %s[] = {\n", sym)
			for _, ent := range capDecl.Entries {
				fmt.Fprintf(b, "    { %s, %s, %s, %s },\n",
					escapeCString(ent.Kind),
					escapeCString(ent.Name),
					capModeCConst(ent.Mode),
					escapeCString(ent.Type.String()),
				)
			}
			b.WriteString("};\n\n")
		}
	}

	if len(e.capTable) > 0 {
		b.WriteString("[[maybe_unused]] static const kd_cap_mount_t kd_cap_table[] = {\n")
		for _, u := range e.capTable {
			fmt.Fprintf(b, "    { %s, %s, 0u },\n", escapeCString(u.Path), capModeCConst(u.Mode))
		}
		b.WriteString("};\n")
		fmt.Fprintf(b, "[[maybe_unused]] static const size_t kd_cap_table_len = %d;\n\n", len(e.capTable))
	} else {
		b.WriteString("[[maybe_unused]] static const size_t kd_cap_table_len = 0;\n\n")
	}
}

func (e *emitter) emitConstsAndGlobals(b *strings.Builder) {
	for _, c := range e.mod.Consts {
		e.emitLineDirective(b, c.Pos)
		name := "kd_const_" + sanitizeCIdent(c.Name)
		switch {
		case c.Type.Kind == ir.TypeStr:
			fmt.Fprintf(b, "[[maybe_unused]] static const kd_str_t %s = { (const uint8_t *)%s, %du };\n",
				name, escapeCString(c.ValStr), len(c.ValStr))
		case c.Type.IsFloat():
			fmt.Fprintf(b, "[[maybe_unused]] static const %s %s = %s;\n", e.cType(c.Type), name, formatCFloat(c.ValF64, c.Type.Kind == ir.TypeF32))
		case c.Type.Is128Bit():
			fmt.Fprintf(b, "[[maybe_unused]] static const %s %s = { %dULL, %dULL };\n", e.cType(c.Type), name, c.ValU64, c.ValU64Hi)
		case c.Type.IsSigned():
			fmt.Fprintf(b, "[[maybe_unused]] static const %s %s = %dLL;\n", e.cType(c.Type), name, c.ValI64)
		default:
			fmt.Fprintf(b, "[[maybe_unused]] static const %s %s = %dULL;\n", e.cType(c.Type), name, c.ValU64)
		}
	}
	for _, g := range e.mod.Globals {
		e.emitLineDirective(b, g.Pos)
		name := e.globalCName(g)
		switch {
		case g.InitNull:
			fmt.Fprintf(b, "static %s = {0};\n", e.cDecl(g.Type, name))
		case g.Type.Kind == ir.TypeStr:
			fmt.Fprintf(b, "static kd_str_t %s = { (const uint8_t *)%s, %du };\n",
				name, escapeCString(g.InitStr), len(g.InitStr))
		case g.Type.IsFloat():
			fmt.Fprintf(b, "static %s = %s;\n", e.cDecl(g.Type, name), formatCFloat(g.InitF64, g.Type.Kind == ir.TypeF32))
		case g.Type.Kind == ir.TypeBool:
			val := "false"
			if g.InitU64 != 0 {
				val = "true"
			}
			fmt.Fprintf(b, "static bool %s = %s;\n", name, val)
		case g.Type.Is128Bit():
			fmt.Fprintf(b, "static %s = { %dULL, %dULL };\n", e.cDecl(g.Type, name), g.InitU64, g.InitU64Hi)
		case g.Type.IsInteger() || g.Type.IsUnit():
			fmt.Fprintf(b, "static %s = (%s)%dULL;\n", e.cDecl(g.Type, name), e.cType(g.Type), g.InitU64)
		default:
			fmt.Fprintf(b, "static %s = {0};\n", e.cDecl(g.Type, name))
		}
	}
	if len(e.mod.Consts)+len(e.mod.Globals) > 0 {
		b.WriteByte('\n')
	}
}

func (e *emitter) globalCName(g *ir.Global) string {
	return fmt.Sprintf("kd_g_%d_%s", g.ID, sanitizeCIdent(g.Name))
}

func (e *emitter) emitExternDecls(b *strings.Builder) {
	for _, ex := range e.mod.Externs {
		e.emitLineDirective(b, ex.Pos)
		cname := sanitizeCIdent(ex.Name)
		if ex.ImportName != "" {
			cname = sanitizeCIdent(ex.ImportName)
		}
		fmt.Fprintf(b, "extern %s %s(%s);\n", e.cType(ex.Ret), cname, e.formatParams(ex.Params, false))
	}
	if len(e.mod.Externs) > 0 {
		b.WriteByte('\n')
	}
}

func (e *emitter) funcStorageClass(fn *ir.Func) string {
	cname := e.funcCNames[fn.Name]
	if cname == "main" {
		return ""
	}
	noinline := ""
	if len(fn.AssertFacts) > 0 {
		noinline = "[[gnu::noinline]] "
	}
	if fn.Pub || fn.ExportName != "" || len(fn.AssertFacts) > 0 {
		return noinline
	}
	return "[[maybe_unused]] static "
}

func (e *emitter) formatParams(params []ir.Local, markMaybeUnused bool) string {
	if len(params) == 0 {
		return "void"
	}
	parts := make([]string, len(params))
	for i, p := range params {
		prefix := ""
		if markMaybeUnused {
			prefix = "[[maybe_unused]] "
		}
		name := e.localCName(p)
		if markMaybeUnused && p.Type.Kind == ir.TypeArray {
			name = fmt.Sprintf("_kd_input_%d", p.ID)
		}
		parts[i] = prefix + e.cDecl(p.Type, name)
	}
	return strings.Join(parts, ", ")
}

func (e *emitter) localCName(l ir.Local) string {
	base := l.Name
	if base == "" {
		base = l.RawName
	}
	if base == "" {
		return fmt.Sprintf("kd_v%d", l.ID)
	}
	return fmt.Sprintf("kd_v%d_%s", l.ID, sanitizeCIdent(base))
}

// C cannot return an array directly. The wrapper carries the entire value
// across the call, and copies it before any pending cleanup can modify it.
func (e *emitter) functionResult(fn *ir.Func) string {
	if fn.Ret.Kind == ir.TypeArray {
		return "struct kd_return_" + e.funcCNames[fn.Name]
	}
	return e.cType(fn.Ret)
}

func (e *emitter) emitArrayReturn(b *strings.Builder, depth int, v ir.Expr, value string) error {
	fn := e.curFunc
	ind := strings.Repeat("    ", depth)
	e.tmpSeq++
	name := fmt.Sprintf("_kd_ret_%d", e.tmpSeq)
	if isArrayInitLiteral(v) {
		fmt.Fprintf(b, "%s%s %s = { .items = %s };\n", ind, e.functionResult(fn), name, value)
	} else {
		fmt.Fprintf(b, "%s%s %s;\n", ind, e.functionResult(fn), name)
		fmt.Fprintf(b, "%smemcpy(%s.items, %s, sizeof(%s.items));\n", ind, name, value, name)
	}
	if err := e.emitAllDefers(b, depth, ""); err != nil {
		return err
	}
	e.emitChanCleanups(b, e.chanOrderFn, depth)
	fmt.Fprintf(b, "%sreturn %s;\n", ind, name)
	return nil
}

func (e *emitter) emitFuncForwardDecls(b *strings.Builder) {
	for _, fn := range e.mod.Funcs {
		cname := e.funcCNames[fn.Name]
		if cname == "main" {
			continue
		}
		fmt.Fprintf(b, "%s%s %s(%s);\n",
			e.funcStorageClass(fn),
			e.functionResult(fn),
			cname,
			e.formatParams(fn.Params, false),
		)
	}
	if len(e.mod.Funcs) > 0 {
		b.WriteByte('\n')
	}
}

func (e *emitter) observe(pos ir.Pos) int {
	if pos.File == "" {
		pos.File = e.mod.SourceFile
	}
	e.sites = append(e.sites, Site{e.curFunc.Name, pos})
	return len(e.sites)
}

func (e *emitter) emitFunc(b *strings.Builder, fn *ir.Func) error {
	e.curFunc = fn
	e.deferStk = nil
	e.captureMap = nil
	e.captureRawPtr = nil
	e.inParWorker = false
	e.scopeRootStmts = fn.Body
	e.altRRDecls = nil
	e.hoistedDefs.Reset()

	chOrder, chByID, err := e.collectLocalChanSlots(fn, fn.Body, "")
	if err != nil {
		e.curFunc = nil
		return err
	}
	e.chanOrderFn = chOrder
	e.chanSlots = chByID

	budgetLimit, hasDiskBudget := ir.DiskWriteBudget(fn.Attrs)
	if hasDiskBudget {
		e.deferStk = append(e.deferStk, deferEntry{leaveDiskBudget: fmt.Sprintf("_kd_disk_scope_%d", budgetLimit)})
	}

	var bodyBuf strings.Builder
	if err := e.emitStmts(&bodyBuf, fn.Body, 1); err != nil {
		e.curFunc = nil
		return err
	}

	// Emit hoisted par worker structs/functions ahead of the enclosing function
	// so every pthread_create callback is defined in topological order.
	if e.hoistedDefs.Len() > 0 {
		b.WriteString(e.hoistedDefs.String())
	}

	e.emitLineDirective(b, fn.Pos)

	fast := slices.Contains(fn.Attrs, "fastmath")
	if fast {
		b.WriteString("#if defined(__GNUC__) && !defined(__clang__) && !defined(__FTLC__)\n__attribute__((optimize(\"fast-math\",\"fp-contract=fast\",\"tree-vectorize\")))\n#endif\n")
	}
	cname := e.funcCNames[fn.Name]
	if cname == "main" {
		if e.feat.needOSIO {
			b.WriteString("int main(int argc, char **argv) {\n")
		} else {
			b.WriteString("int main(void) {\n")
		}
	} else {
		fmt.Fprintf(b, "%s%s %s(%s) {\n", e.funcStorageClass(fn), e.functionResult(fn), cname, e.formatParams(fn.Params, true))
	}
	if fast {
		b.WriteString("#ifdef __clang__\n#pragma clang fp reassociate(on) contract(fast)\n#endif\n")
	} else if slices.Contains(fn.Attrs, "deterministic") {
		b.WriteString("#ifdef __clang__\n#pragma clang fp reassociate(off) contract(off)\n#endif\n")
	}
	if cname == "main" {
		if e.feat.needOSIO {
			b.WriteString("    _kd_argc = argc;\n    _kd_argv = argv;\n")
		}
		if e.opts.Durable {
			b.WriteString("    kd_j_init();\n")
		}
		if e.opts.AutoSeccompMain {
			b.WriteString("    if (kd_install_synthesized_seccomp() != 0) return 125;\n")
		}
	}

	// C adjusts array parameters to pointers. Kuda passes fixed arrays
	// by value, so the function body gets a private, full-sized copy.
	for _, arg := range fn.Params {
		if arg.Type.Kind == ir.TypeArray {
			name := e.localCName(arg)
			fmt.Fprintf(b, "    %s;\n    memcpy(%s, _kd_input_%d, sizeof(%s));\n", e.cDecl(arg.Type, name), name, arg.ID, name)
		}
	}

	// Declare stack-backed channel slots and all non-param locals zero-initialized up front.
	if e.opts.Observe {
		site := e.observe(fn.Pos)
		fmt.Fprintf(b, "    KD_OBSERVE(%d);\n", site)
		for _, attr := range fn.Attrs {
			if attr == "realtime" || strings.HasPrefix(attr, "performance(") {
				fmt.Fprintf(b, "    KD_TIMED(%d);\n", site)
				break
			}
		}
	}
	e.emitChanSlotDecls(b, chOrder, 1)
	for _, l := range fn.Locals {
		if l.Type.Kind == ir.TypeVoid {
			continue
		}
		fmt.Fprintf(b, "    [[maybe_unused]] %s = %s;\n", e.cDecl(l.Type, e.localCName(l)), e.zeroValue(l.Type))
	}
	for _, decl := range e.altRRDecls {
		fmt.Fprintf(b, "    %s\n", decl)
	}
	if hasDiskBudget {
		fmt.Fprintf(b, "    atomic_fetch_add_explicit(&_kd_disk_scope_%d, 1ULL, memory_order_seq_cst);\n", budgetLimit)
	}

	b.WriteString(bodyBuf.String())

	// Ensure non-void functions always terminate cleanly even if caller omitted trailing return.
	if !ir.BlockExits(fn.Body) {
		if len(e.deferStk) > 0 {
			if err := e.emitAllDefers(b, 1, ""); err != nil {
				e.curFunc = nil
				return err
			}
		}
		e.emitChanCleanups(b, chOrder, 1)
		if cname == "main" {
			b.WriteString("    return 0;\n")
		} else if fn.Ret.Kind == ir.TypeArray {
			fmt.Fprintf(b, "    return (%s){0};\n", e.functionResult(fn))
		} else if fn.Ret.Kind != ir.TypeVoid {
			fmt.Fprintf(b, "    return %s;\n", e.zeroValue(fn.Ret))
		}
	}

	b.WriteString("}\n\n")
	e.curFunc = nil
	e.chanOrderFn = nil
	e.chanSlots = nil
	e.scopeRootStmts = nil
	e.altRRDecls = nil
	return nil
}

func (e *emitter) emitMainWrapper(b *strings.Builder) {
	mainFn := e.funcsByNam["main"]
	if mainFn == nil {
		return
	}
	if e.funcCNames["main"] == "main" {
		return // already emitted directly as `int main(void)`
	}
	cname := e.funcCNames["main"]
	if e.feat.needOSIO {
		b.WriteString("int main(int argc, char **argv) {\n")
		b.WriteString("    _kd_argc = argc;\n")
		b.WriteString("    _kd_argv = argv;\n")
	} else {
		b.WriteString("int main(void) {\n")
	}
	if e.opts.Durable {
		b.WriteString("    kd_j_init();\n")
	}
	if e.opts.AutoSeccompMain {
		b.WriteString("    if (kd_install_synthesized_seccomp() != 0) return 125;\n")
	}
	switch mainFn.Ret.Kind {
	case ir.TypeVoid:
		fmt.Fprintf(b, "    %s();\n    return 0;\n", cname)
	case ir.TypeResult:
		fmt.Fprintf(b, "    %s _rc = %s();\n", e.cType(mainFn.Ret), cname)
		if ir.IsTypedErrorResult(mainFn.Ret) {
			if mainFn.Ret.Elem != nil && mainFn.Ret.Elem.IsInteger() {
				b.WriteString("    return _rc.tag != 0 ? (int)_rc.tag : (int)_rc.payload.ok;\n")
			} else {
				b.WriteString("    return _rc.tag != 0 ? (int)_rc.tag : 0;\n")
			}
		} else if mainFn.Ret.Elem != nil && mainFn.Ret.Elem.IsInteger() {
			b.WriteString("    return _rc.err != 0 ? (int)_rc.err : (int)_rc.val;\n")
		} else {
			b.WriteString("    return _rc.err != 0 ? (int)_rc.err : 0;\n")
		}
	default:
		fmt.Fprintf(b, "    return (int)%s();\n", cname)
	}
	b.WriteString("}\n")
}

func (e *emitter) zeroValue(t ir.Type) string {
	switch t.Kind {
	case ir.TypeBool:
		return "false"
	case ir.TypeU128, ir.TypeI128:
		return "{0}"
	case ir.TypeF32:
		return "0.0f"
	case ir.TypeF64:
		return "0.0"
	case ir.TypeFid:
		return "KD_FID_NONE"
	case ir.TypeGrant:
		return "((kd_grant_t){0u, 0u})"
	case ir.TypeIdx:
		return "KD_IDX_NONE"
	case ir.TypePtr, ir.TypeRef, ir.TypeAny, ir.TypeChan:
		return "NULL"
	case ir.TypeOptional:
		if isNicheOptional(t) {
			return e.zeroValue(*t.Elem)
		}
		return fmt.Sprintf("(%s){0}", e.cType(t))
	case ir.TypeStruct, ir.TypeSlice, ir.TypeStr, ir.TypeArena, ir.TypeMat4f, ir.TypeResult, ir.TypeTuple:
		return fmt.Sprintf("(%s){0}", e.cType(t))
	case ir.TypeArray:
		return "{0}"
	case ir.TypeEnum:
		if ed, ok := e.enumsByNam[t.Name]; ok && ed.HasPayload {
			return fmt.Sprintf("(%s){0}", e.cType(t))
		}
		return "0"
	case ir.TypeVec4f:
		return "(kd_vec4f){0.0f, 0.0f, 0.0f, 0.0f}"
	case ir.TypeVec4i:
		return "(kd_vec4i){0, 0, 0, 0}"
	case ir.TypeVec16u8:
		return "(kd_vec16u8){0}"
	case ir.TypeVec, ir.TypeMask:
		return fmt.Sprintf("(%s){0}", e.cType(t))
	default:
		return "0"
	}
}

func indentStr(depth int) string {
	return strings.Repeat("    ", depth)
}

func (e *emitter) emitStmts(b *strings.Builder, stmts []ir.Stmt, depth int) error {
	baseDeferLen := len(e.deferStk)
	for _, st := range stmts {
		if err := e.emitStmt(b, st, depth); err != nil {
			return err
		}
	}
	if !ir.BlockExits(stmts) {
		if err := e.emitDefersFrom(b, baseDeferLen, depth, ""); err != nil {
			return err
		}
	}
	e.deferStk = e.deferStk[:baseDeferLen]
	return nil
}

func (e *emitter) hasExitCleanup() bool {
	return len(e.deferStk) != 0 || len(e.chanOrderFn) != 0
}

// errorCond is empty for success, "1" for failure, or a saved result tag test.
func (e *emitter) emitAllDefers(b *strings.Builder, depth int, errorCond string) error {
	return e.emitDefersFrom(b, 0, depth, errorCond)
}

func (e *emitter) emitLoopBody(b *strings.Builder, body []ir.Stmt, depth int) error {
	outer := e.loopBase
	e.loopBase = len(e.deferStk)
	defer func() { e.loopBase = outer }()
	return e.emitStmts(b, body, depth)
}

// Loop exits drain only scopes created in the current iteration.
func (e *emitter) emitDefersFrom(b *strings.Builder, base, depth int, errorCond string) error {
	for i := len(e.deferStk) - 1; i >= base; i-- {
		saved := e.deferStk
		ent := saved[i]
		if ent.errOnly && errorCond == "" {
			continue
		}
		guarded := ent.errOnly && errorCond != "1"
		if guarded {
			fmt.Fprintf(b, "%sif (%s) {\n", indentStr(depth), errorCond)
			depth++
		}
		if ent.restoreNS != "" {
			fmt.Fprintf(b, "%s_kd_ns_cur = %s;\n", indentStr(depth), ent.restoreNS)
			continue
		}
		if ent.leaveDiskBudget != "" {
			fmt.Fprintf(b, "%satomic_fetch_sub_explicit(&%s, 1ULL, memory_order_seq_cst);\n", indentStr(depth), ent.leaveDiskBudget)
			continue
		}
		e.deferStk = nil
		err := e.emitStmts(b, ent.stmts, depth)
		e.deferStk = saved
		if guarded {
			depth--
			fmt.Fprintf(b, "%s}\n", indentStr(depth))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (e *emitter) emitStmt(b *strings.Builder, st ir.Stmt, depth int) error {
	if st == nil {
		return nil
	}
	e.emitLineDirective(b, st.StmtPos())
	ind := indentStr(depth)
	if e.opts.Observe && st.StmtPos().Line > 0 {
		fmt.Fprintf(b, "%sKD_LINE(%d);\n", ind, e.observe(st.StmtPos()))
	}

	switch s := st.(type) {
	case *ir.LocalSet:
		loc := e.curFunc.LocalByID(s.LocalID)
		locName := e.localRef(loc)
		if cm, ok := s.Val.(*ir.ChanMake); ok && loc.Type.Kind == ir.TypeChan {
			slot, hasSlot := e.chanSlots[loc.ID]
			if !hasSlot {
				return fmt.Errorf("emit/c23: missing stack slot for chan local %q", loc.RawName)
			}
			capStr := "0u"
			if cm.Cap != nil {
				cs, err := e.emitExpr(cm.Cap)
				if err != nil {
					return err
				}
				capStr = "(uint32_t)(" + cs + ")"
			}
			extRing := "NULL"
			extCap := "0u"
			if slot.extCap > 0 && slot.ringVar != "" {
				extRing = slot.ringVar
				extCap = fmt.Sprintf("%du", slot.extCap)
			}
			pfx := "kd_" + e.typeKey(loc.Type)
			fmt.Fprintf(b, "%s%s = %s_init(&%s, %s, %s, %s);\n", ind, locName, pfx, slot.slotVar, extRing, extCap, capStr)
			return nil
		}
		if loc.Type.Kind == ir.TypeArray {
			if _, isNull := s.Val.(*ir.ConstNull); isNull {
				fmt.Fprintf(b, "%smemset(%s, 0, sizeof(%s));\n", ind, locName, locName)
				return nil
			}
		}
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		if loc.Type.Kind == ir.TypeSlice {
			if s.Val.Type().Kind == ir.TypeArray || s.Val.Type().Kind == ir.TypeStr ||
				(s.Val.Type().Kind == ir.TypeSlice && loc.Type.Mutable != s.Val.Type().Mutable) {
				fmt.Fprintf(b, "%s%s = %s;\n", ind, locName, e.coerceToType(loc.Type, s.Val.Type(), valStr))
				return nil
			}
		}
		if loc.Type.Kind == ir.TypeArray {
			// Evaluate full array literal into a temp first so self-referential
			// swaps like `a = [a[1], a[0]]` never clobber unread elements.
			if _, ok := s.Val.(*ir.ArrayLit); ok {
				e.tmpSeq++
				av := fmt.Sprintf("_kd_av_%d", e.tmpSeq)
				fmt.Fprintf(b, "%s{ const %s = %s; memcpy(%s, %s, sizeof(%s)); }\n",
					ind, e.cDecl(loc.Type, av), valStr, locName, av, locName)
				return nil
			}
			if cb, ok := s.Val.(*ir.ConstBytes); ok {
				fmt.Fprintf(b, "%s{ const uint8_t _kd_cb[] = %s; memcpy(%s, _kd_cb, sizeof(%s) < sizeof(_kd_cb) ? sizeof(%s) : sizeof(_kd_cb)); }\n",
					ind, formatByteInitList(cb.Val), locName, locName, locName)
				return nil
			}
			fmt.Fprintf(b, "%smemcpy(%s, %s, sizeof(%s));\n", ind, locName, valStr, locName)
			return nil
		}
		fmt.Fprintf(b, "%s%s = %s;\n", ind, locName, valStr)
		return nil

	case *ir.GlobalSet:
		g := e.globalsByID[s.GlobalID]
		if g == nil {
			return fmt.Errorf("emit/c23: unknown global id %d", s.GlobalID)
		}
		if g.Type.Kind == ir.TypeArray {
			if _, isNull := s.Val.(*ir.ConstNull); isNull {
				gname := e.globalCName(g)
				fmt.Fprintf(b, "%smemset(%s, 0, sizeof(%s));\n", ind, gname, gname)
				return nil
			}
		}
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		valStr = e.coerceToType(g.Type, s.Val.Type(), valStr)
		fmt.Fprintf(b, "%s%s = %s;\n", ind, e.globalCName(g), valStr)
		return nil

	case *ir.FieldSet:
		baseStr, err := e.emitExpr(s.Base)
		if err != nil {
			return err
		}
		op := "."
		baseTy := s.Base.Type()
		if baseTy.Kind == ir.TypePtr || baseTy.Kind == ir.TypeRef {
			op = "->"
			if baseTy.Elem != nil {
				baseTy = *baseTy.Elem
			}
		}
		var fieldTy ir.Type
		hasFieldTy := false
		if baseTy.Kind == ir.TypeStruct {
			if sd, ok := e.structsByNam[baseTy.Name]; ok {
				if fl, fok := sd.ByName[s.Field]; fok {
					fieldTy = fl.Type
					hasFieldTy = true
				}
			}
		}
		if hasFieldTy && fieldTy.Kind == ir.TypeArray {
			fldName := sanitizeCIdent(s.Field)
			target := fmt.Sprintf("(%s)%s%s", baseStr, op, fldName)
			switch v := s.Val.(type) {
			case *ir.ArrayLit:
				alStr, aerr := e.emitExpr(v)
				if aerr != nil {
					return aerr
				}
				e.tmpSeq++
				av := fmt.Sprintf("_kd_av_%d", e.tmpSeq)
				fmt.Fprintf(b, "%s{ const %s = %s; memcpy(%s, %s, sizeof(%s)); }\n",
					ind, e.cDecl(fieldTy, av), alStr, target, av, target)
				return nil
			case *ir.ConstBytes:
				fmt.Fprintf(b, "%s{ const uint8_t _kd_cb[] = %s; memcpy(%s, _kd_cb, sizeof(%s) < sizeof(_kd_cb) ? sizeof(%s) : sizeof(_kd_cb)); }\n",
					ind, formatByteInitList(v.Val), target, target, target)
				return nil
			case *ir.ConstStr:
				fmt.Fprintf(b, "%s{ const uint8_t _kd_cb[] = %s; memcpy(%s, _kd_cb, sizeof(%s) < sizeof(_kd_cb) ? sizeof(%s) : sizeof(_kd_cb)); }\n",
					ind, formatByteInitList([]byte(v.Val)), target, target, target)
				return nil
			case *ir.ConstNull:
				fmt.Fprintf(b, "%smemset(%s, 0, sizeof(%s));\n", ind, target, target)
				return nil
			default:
				valStr, verr := e.emitExpr(s.Val)
				if verr != nil {
					return verr
				}
				fmt.Fprintf(b, "%smemcpy(%s, %s, sizeof(%s));\n", ind, target, valStr, target)
				return nil
			}
		}
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		// Handle big-endian wire field write conversion and array->slice coercion.
		if hasFieldTy {
			valStr = e.coerceToType(fieldTy, s.Val.Type(), valStr)
			if fieldTy.IsBigEndian() {
				valStr = e.wrapBigEndian(valStr, fieldTy)
			}
		}
		fmt.Fprintf(b, "%s(%s)%s%s = %s;\n", ind, baseStr, op, sanitizeCIdent(s.Field), valStr)
		return nil

	case *ir.IndexSet:
		baseStr, err := e.emitExpr(s.Base)
		if err != nil {
			return err
		}
		idxStr, err := e.emitExpr(s.Index)
		if err != nil {
			return err
		}
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		baseTy := s.Base.Type()
		if baseTy.Kind == ir.TypeSlice {
			if s.CheckElided {
				fmt.Fprintf(b, "%s(%s).ptr[(size_t)(%s)] = %s;\n", ind, baseStr, idxStr, valStr)
			} else {
				e.tmpSeq++
				sbVar := fmt.Sprintf("_kd_sb_%d", e.tmpSeq)
				siVar := fmt.Sprintf("_kd_si_%d", e.tmpSeq)
				fmt.Fprintf(b, "%s{ %s %s = (%s); size_t %s = (size_t)(%s); if (%s >= %s.len) kd_trap(2); %s.ptr[%s] = %s; }\n",
					ind, e.cType(baseTy), sbVar, baseStr, siVar, idxStr, siVar, sbVar, sbVar, siVar, valStr)
			}
			return nil
		}
		if baseTy.Kind == ir.TypeArray && !s.CheckElided && !isStaticConstInBounds(baseTy, s.Index) {
			e.tmpSeq++
			aiVar := fmt.Sprintf("_kd_ai_%d", e.tmpSeq)
			fmt.Fprintf(b, "%s{ size_t %s = (size_t)(%s); if (%s >= %du) kd_trap(2); (%s)[%s] = %s; }\n",
				ind, aiVar, idxStr, aiVar, baseTy.ArrayLen, baseStr, aiVar, valStr)
			return nil
		}
		fmt.Fprintf(b, "%s(%s)[(size_t)(%s)] = %s;\n", ind, baseStr, idxStr, valStr)
		return nil

	case *ir.SimdStore:
		return e.emitSimdStore(b, s, depth)

	case *ir.MemStore:
		addrStr, err := e.emitExpr(s.Addr)
		if err != nil {
			return err
		}
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		ptrExpr := fmt.Sprintf("((uint8_t *)(uintptr_t)(%s) + %du)", addrStr, s.Offset)
		storeFn := memStoreFunc(s.Kind)
		if storeFn != "" {
			fmt.Fprintf(b, "%s%s(%s, %s);\n", ind, storeFn, ptrExpr, valStr)
		} else {
			valTy := s.Val.Type()
			if valTy.Kind == ir.TypeInvalid {
				valTy = ir.Type{Kind: s.Kind}
			}
			ct := e.cType(valTy)
			fmt.Fprintf(b, "%s{ %s _kd_v = (%s); memcpy(%s, &_kd_v, sizeof(_kd_v)); }\n", ind, ct, valStr, ptrExpr)
		}
		return nil

	case *ir.MemCopy:
		dst, err := e.emitExpr(s.Dst)
		if err != nil {
			return err
		}
		src, err := e.emitExpr(s.Src)
		if err != nil {
			return err
		}
		n, err := e.emitExpr(s.Len)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%sif ((size_t)(%s) > 0) memcpy((void *)(uintptr_t)(%s), (const void *)(uintptr_t)(%s), (size_t)(%s));\n",
			ind, n, dst, src, n)
		return nil

	case *ir.MemZero:
		dst, err := e.emitExpr(s.Dst)
		if err != nil {
			return err
		}
		n, err := e.emitExpr(s.Len)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%sif ((size_t)(%s) > 0) memset((void *)(uintptr_t)(%s), 0, (size_t)(%s));\n",
			ind, n, dst, n)
		return nil

	case *ir.If:
		cond, err := e.emitExpr(s.Cond)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%sif (%s) {\n", ind, cond)
		if err := e.emitStmts(b, s.Then, depth+1); err != nil {
			return err
		}
		if len(s.Else) > 0 {
			fmt.Fprintf(b, "%s} else {\n", ind)
			if err := e.emitStmts(b, s.Else, depth+1); err != nil {
				return err
			}
		}
		fmt.Fprintf(b, "%s}\n", ind)
		return nil

	case *ir.While:
		cond, err := e.emitExpr(s.Cond)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%swhile (%s) {\n", ind, cond)
		if err := e.emitLoopBody(b, s.Body, depth+1); err != nil {
			return err
		}
		fmt.Fprintf(b, "%s}\n", ind)
		return nil

	case *ir.ForRange:
		item := e.curFunc.LocalByID(s.ItemID)
		startStr, err := e.emitExpr(s.Start)
		if err != nil {
			return err
		}
		endStr, err := e.emitExpr(s.End)
		if err != nil {
			return err
		}
		if s.Parallel && !e.inParWorker {
			if plan := parfor.Analyze(e.curFunc, s); !plan.Serial {
				return e.emitParFor(b, s, plan, startStr, endStr, depth)
			}
		}
		e.tmpSeq++
		endVar := fmt.Sprintf("_kd_end_%d", e.tmpSeq)
		itemCT := e.cType(item.Type)
		cmp := "<"
		if s.Inclusive {
			cmp = "<="
		}
		// Hoist bound into a local before the loop so ftlc -O3 sees a counted loop for AVX2 vectorization!
		fmt.Fprintf(b, "%sconst %s %s = (%s)(%s);\n", ind, itemCT, endVar, itemCT, endStr)
		itemRef := e.localRef(item)
		// Check the induction variable once on exit. A counter inside the
		// timed loop would distort tight kernels and inhibit vectorization.
		start, zero := s.Start.(*ir.ConstInt)
		end, bound := s.End.(*ir.LocalGet)
		measured := e.opts.Observe && !s.Inclusive && zero && start.Val == 0 && bound && end.LocalID == 0 && slices.Contains(e.curFunc.Attrs, "bench.context")
		if measured {
			fmt.Fprintf(b, "%skd_bench_loop_begin();\n", ind)
		}
		fmt.Fprintf(b, "%sfor (%s = (%s)(%s); %s %s %s; %s++) {\n",
			ind, itemRef, itemCT, startStr, itemRef, cmp, endVar, itemRef)
		if err := e.emitLoopBody(b, s.Body, depth+1); err != nil {
			return err
		}
		fmt.Fprintf(b, "%s}\n", ind)
		if measured {
			fmt.Fprintf(b, "%skd_bench_loop_end(%s);\n", ind, itemRef)
		}
		return nil

	case *ir.Switch:
		scrut, err := e.emitExpr(s.Scrutinee)
		if err != nil {
			return err
		}
		scrutTy := s.Scrutinee.Type()
		if scrutTy.Kind == ir.TypeEnum {
			if ed, ok := e.enumsByNam[scrutTy.Name]; ok && ed.HasPayload {
				scrut = "(" + scrut + ").tag"
			}
		}
		fmt.Fprintf(b, "%sswitch (%s) {\n", ind, scrut)
		for _, c := range s.Cases {
			for _, tv := range c.TagValues {
				fmt.Fprintf(b, "%scase %d:\n", ind, tv)
			}
			fmt.Fprintf(b, "%s{\n", ind)
			if err := e.emitStmts(b, c.Body, depth+1); err != nil {
				return err
			}
			if !ir.BlockExits(c.Body) {
				fmt.Fprintf(b, "%s    break;\n", ind)
			}
			fmt.Fprintf(b, "%s}\n", ind)
		}
		if len(s.Default) > 0 {
			fmt.Fprintf(b, "%sdefault: {\n", ind)
			if err := e.emitStmts(b, s.Default, depth+1); err != nil {
				return err
			}
			if !ir.BlockExits(s.Default) {
				fmt.Fprintf(b, "%s    break;\n", ind)
			}
			fmt.Fprintf(b, "%s}\n", ind)
		}
		fmt.Fprintf(b, "%s}\n", ind)
		return nil

	case *ir.Break:
		if err := e.emitDefersFrom(b, e.loopBase, depth, ""); err != nil {
			return err
		}
		fmt.Fprintf(b, "%sbreak;\n", ind)
		return nil

	case *ir.Continue:
		if err := e.emitDefersFrom(b, e.loopBase, depth, ""); err != nil {
			return err
		}
		fmt.Fprintf(b, "%scontinue;\n", ind)
		return nil

	case *ir.Defer:
		e.deferStk = append(e.deferStk, deferEntry{stmts: s.Body, errOnly: s.ErrOnly})
		return nil

	case *ir.Return:
		if e.inParWorker {
			if err := e.emitAllDefers(b, depth, ""); err != nil {
				return err
			}
			e.emitChanCleanups(b, e.chanOrderFn, depth)
			if e.opts.UseFibers {
				fmt.Fprintf(b, "%skd_fiber_atomic_inc_u32(_kd_ctx->_kd_par_done);\n", ind)
				fmt.Fprintf(b, "%sreturn;\n", ind)
			} else {
				fmt.Fprintf(b, "%sreturn NULL;\n", ind)
			}
			return nil
		}
		if s.Val == nil {
			if err := e.emitAllDefers(b, depth, ""); err != nil {
				return err
			}
			e.emitChanCleanups(b, e.chanOrderFn, depth)
			if e.curFunc != nil && e.curFunc.Ret.Kind == ir.TypeResult {
				if ir.IsTypedErrorResult(e.curFunc.Ret) {
					fmt.Fprintf(b, "%sreturn (%s){ .tag = 0 };\n", ind, e.cType(e.curFunc.Ret))
				} else {
					fmt.Fprintf(b, "%sreturn (%s){ .err = 0 };\n", ind, e.cType(e.curFunc.Ret))
				}
			} else if e.curFunc != nil && e.funcCNames[e.curFunc.Name] == "main" {
				fmt.Fprintf(b, "%sreturn 0;\n", ind)
			} else {
				fmt.Fprintf(b, "%sreturn;\n", ind)
			}
			return nil
		}
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		if e.curFunc != nil && e.curFunc.Ret.Kind == ir.TypeArray {
			return e.emitArrayReturn(b, depth, s.Val, valStr)
		}
		retStr := valStr
		if e.curFunc != nil {
			if e.curFunc.Ret.Kind == ir.TypeResult && s.Val.Type().Kind != ir.TypeResult {
				if e.curFunc.Ret.Elem == nil || e.curFunc.Ret.Elem.Kind == ir.TypeVoid {
					if s.Val.Type().Kind == ir.TypeVoid || isVoidBuiltinCall(s.Val) {
						fmt.Fprintf(b, "%s%s;\n", ind, valStr)
					} else {
						fmt.Fprintf(b, "%s(void)(%s);\n", ind, valStr)
					}
					if err := e.emitAllDefers(b, depth, ""); err != nil {
						return err
					}
					e.emitChanCleanups(b, e.chanOrderFn, depth)
					fmt.Fprintf(b, "%sreturn (%s){ .err = 0 };\n", ind, e.cType(e.curFunc.Ret))
					return nil
				} else {
					retStr = fmt.Sprintf("(%s){ .err = 0, .val = %s }", e.cType(e.curFunc.Ret), e.coerceToType(*e.curFunc.Ret.Elem, s.Val.Type(), valStr))
				}
			} else {
				retStr = e.coerceToType(e.curFunc.Ret, s.Val.Type(), valStr)
			}
		}
		if e.hasExitCleanup() {
			e.tmpSeq++
			tmp := fmt.Sprintf("_kd_ret_%d", e.tmpSeq)
			fmt.Fprintf(b, "%s%s = %s;\n", ind, e.cDecl(e.curFunc.Ret, tmp), retStr)
			errorCond := ""
			if s.Val.Type().Kind == ir.TypeResult {
				if ir.IsTypedErrorResult(s.Val.Type()) {
					errorCond = tmp + ".tag != 0"
				} else {
					errorCond = tmp + ".err != 0"
				}
			}
			if err := e.emitAllDefers(b, depth, errorCond); err != nil {
				return err
			}
			e.emitChanCleanups(b, e.chanOrderFn, depth)
			fmt.Fprintf(b, "%sreturn %s;\n", ind, tmp)
			return nil
		}
		fmt.Fprintf(b, "%sreturn %s;\n", ind, retStr)
		return nil

	case *ir.Fail:
		valStr, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		// Freeze the error before a cleanup can change its source.
		if e.hasExitCleanup() {
			e.tmpSeq++
			tmp := fmt.Sprintf("_kd_fail_%d", e.tmpSeq)
			fmt.Fprintf(b, "%sconst %s %s = (%s);\n", ind, e.cType(s.Val.Type()), tmp, valStr)
			valStr = tmp
		}
		if err := e.emitAllDefers(b, depth, "1"); err != nil {
			return err
		}
		e.emitChanCleanups(b, e.chanOrderFn, depth)
		if e.inParWorker {
			fmt.Fprintf(b, "%skd_trap((int)(%s));\n", ind, valStr)
			return nil
		}
		if e.curFunc != nil && e.curFunc.Ret.Kind == ir.TypeResult {
			if ir.IsTypedErrorResult(e.curFunc.Ret) && ir.IsTypedErrorResult(s.Val.Type()) {
				fmt.Fprintf(b, "%sreturn %s;\n", ind, valStr)
			} else {
				errCT := "int32_t"
				if e.curFunc.Ret.ErrType != nil {
					errCT = e.cType(*e.curFunc.Ret.ErrType)
				}
				fmt.Fprintf(b, "%sreturn (%s){ .err = (%s)(%s) };\n", ind, e.cType(e.curFunc.Ret), errCT, valStr)
			}
		} else {
			fmt.Fprintf(b, "%skd_trap((int)(%s));\n", ind, valStr)
		}
		return nil

	case *ir.TraceAppend:
		bufStr, err := e.emitExpr(s.Buffer)
		if err != nil {
			return err
		}
		if s.Buffer.Type().Kind != ir.TypeRef && s.Buffer.Type().Kind != ir.TypePtr {
			bufStr = "&(" + bufStr + ")"
		}
		fmt.Fprintf(b, "%skd_trace_append((%s), (const uint8_t *)%s, (uint16_t)%d);\n", ind, bufStr, traceCStrLit(s.Text), s.TextLen)
		return nil

	case *ir.ArenaBlock:
		e.tmpSeq++
		bufName := fmt.Sprintf("_kd_abuf_%d", e.tmpSeq)
		const maxStaticArenaBytes = uint64(4 * 1024 * 1024)
		capBytes := uint64(4096)
		if s.Capacity != nil {
			ci, ok := s.Capacity.(*ir.ConstInt)
			if !ok {
				return fmt.Errorf("emit/c23: arena %q capacity must be a positive constant <= %d bytes (got %T)", s.Name, maxStaticArenaBytes, s.Capacity)
			}
			if ci.Val == 0 || ci.Val > maxStaticArenaBytes {
				return fmt.Errorf("emit/c23: arena %q capacity %d out of supported range [1..%d]", s.Name, ci.Val, maxStaticArenaBytes)
			}
			capBytes = ci.Val
		}
		fmt.Fprintf(b, "%s{\n", ind)
		fmt.Fprintf(b, "%s    _Alignas(16) uint8_t %s[%d];\n", ind, bufName, capBytes)
		loc := e.curFunc.LocalByID(s.LocalID)
		arenaVar := e.localRef(loc)
		if s.LocalID < 0 || loc.Type.Kind == ir.TypeInvalid {
			arenaVar = "kd_arena_" + sanitizeCIdent(s.Name)
			fmt.Fprintf(b, "%s    [[maybe_unused]] kd_arena_t %s = kd_arena_init(%s, sizeof(%s));\n", ind, arenaVar, bufName, bufName)
		} else {
			fmt.Fprintf(b, "%s    %s = kd_arena_init(%s, sizeof(%s));\n", ind, arenaVar, bufName, bufName)
		}
		if err := e.emitStmts(b, s.Body, depth+1); err != nil {
			return err
		}
		if !ir.BlockExits(s.Body) {
			fmt.Fprintf(b, "%s    kd_arena_reset(&%s);\n", ind, arenaVar)
		}
		fmt.Fprintf(b, "%s}\n", ind)
		return nil

	case *ir.RforkBlock:
		e.tmpSeq++
		saveVar := fmt.Sprintf("_kd_ns_saved_%d", e.tmpSeq)
		fmt.Fprintf(b, "%s{ /* rfork lexical namespace block (zero-alloc stack snapshot) */\n", ind)
		if s.Flags != nil {
			flagStr, err := e.emitExpr(s.Flags)
			if err != nil {
				return err
			}
			fmt.Fprintf(b, "%s    [[maybe_unused]] uint64_t _kd_rfork_flags = (uint64_t)(%s);\n", ind, flagStr)
		}
		fmt.Fprintf(b, "%s    kd_ns_t %s = _kd_ns_cur;\n", ind, saveVar)
		baseDefer := len(e.deferStk)
		e.deferStk = append(e.deferStk, deferEntry{restoreNS: saveVar})
		if err := e.emitStmts(b, s.Body, depth+1); err != nil {
			e.deferStk = e.deferStk[:baseDefer]
			return err
		}
		e.deferStk = e.deferStk[:baseDefer]
		if !ir.BlockExits(s.Body) {
			fmt.Fprintf(b, "%s    _kd_ns_cur = %s;\n", ind, saveVar)
		}
		fmt.Fprintf(b, "%s}\n", ind)
		return nil

	case *ir.MountStmt:
		src, err := e.emitPlan9PathExpr(s.Source)
		if err != nil {
			return err
		}
		dst, err := e.emitPlan9PathExpr(s.Target)
		if err != nil {
			return err
		}
		flags := "0ULL"
		if s.Flags != nil {
			flags, err = e.emitExpr(s.Flags)
			if err != nil {
				return err
			}
		}
		if e.opts.Durable {
			return e.emitDurableNamespace(b, ind, "mount", src, dst, flags)
		}
		fmt.Fprintf(b, "%s(void)kd_plan9_mount(%s, %s, (uint64_t)(%s));\n", ind, src, dst, flags)
		return nil

	case *ir.BindStmt:
		src, err := e.emitPlan9PathExpr(s.Source)
		if err != nil {
			return err
		}
		dst, err := e.emitPlan9PathExpr(s.Target)
		if err != nil {
			return err
		}
		flags := "0ULL"
		if s.Flags != nil {
			flags, err = e.emitExpr(s.Flags)
			if err != nil {
				return err
			}
		}
		if e.opts.Durable {
			return e.emitDurableNamespace(b, ind, "bind", src, dst, flags)
		}
		fmt.Fprintf(b, "%s(void)kd_plan9_bind(%s, %s, (uint64_t)(%s));\n", ind, src, dst, flags)
		return nil

	case *ir.ParBlock:
		return e.emitParBlock(b, s, depth)

	case *ir.AltBlock:
		return e.emitAltBlock(b, s, depth)

	case *ir.SendStmt:
		if s.Channel == nil || s.Channel.Type().Kind != ir.TypeChan {
			return fmt.Errorf("emit/c23: send target must be chan<T>")
		}
		ch, err := e.emitExpr(s.Channel)
		if err != nil {
			return err
		}
		val, err := e.emitExpr(s.Val)
		if err != nil {
			return err
		}
		pfx := "kd_" + e.typeKey(s.Channel.Type())
		fmt.Fprintf(b, "%s(void)%s_send(%s, %s);\n", ind, pfx, ch, val)
		return nil

	case *ir.CapRevoke:
		gv, err := e.emitExpr(s.Grant)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%skd_grant_revoke(%s);\n", ind, gv)
		return nil

	case *ir.CapClunk:
		gv, err := e.emitExpr(s.Grant)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%skd_grant_clunk(%s);\n", ind, gv)
		return nil

	case *ir.CounterAdd:
		if e.mod.CounterTable != nil && len(e.mod.CounterTable.Sites) > 0 {
			fmt.Fprintf(b, "%skd_counter_add(%du, %dULL);\n", ind, s.CounterID, s.Delta)
		}
		return nil

	case *ir.Eval:
		if s.Expr == nil {
			return nil
		}
		exprStr, err := e.emitExpr(s.Expr)
		if err != nil {
			return err
		}
		if s.Expr.Type().Kind == ir.TypeVoid || isVoidBuiltinCall(s.Expr) {
			fmt.Fprintf(b, "%s%s;\n", ind, exprStr)
		} else {
			fmt.Fprintf(b, "%s(void)(%s);\n", ind, exprStr)
		}
		return nil

	default:
		return fmt.Errorf("emit/c23: unsupported statement %T", st)
	}
}

func (e *emitter) emitExpr(ex ir.Expr) (string, error) {
	if ex == nil {
		return "0", nil
	}
	switch x := ex.(type) {
	case *ir.ConstInt:
		if x.Ty.IsSigned() {
			sv := int64(x.Val)
			if sv == math.MinInt64 {
				return fmt.Sprintf("(%s)(-9223372036854775807LL - 1LL)", e.cType(x.Ty)), nil
			}
			return fmt.Sprintf("(%s)(%dLL)", e.cType(x.Ty), sv), nil
		}
		return fmt.Sprintf("(%s)(%dULL)", e.cType(x.Ty), x.Val), nil
	case *ir.ConstInt128:
		return fmt.Sprintf("((%s){ %dULL, %dULL })", e.cType(x.Ty), x.Bits.Lo, x.Bits.Hi), nil

	case *ir.ConstFloat:
		return formatCFloat(x.Val, x.Ty.Kind == ir.TypeF32), nil

	case *ir.ConstBool:
		if x.Val {
			return "true", nil
		}
		return "false", nil

	case *ir.ConstStr:
		return fmt.Sprintf("((kd_str_t){ .ptr = (const uint8_t *)%s, .len = %du })",
			escapeCString(x.Val), len(x.Val)), nil

	case *ir.ConstBytes:
		if len(x.Val) == 0 {
			return "((kd_slice_u8){ .ptr = NULL, .len = 0u })", nil
		}
		return fmt.Sprintf("((kd_slice_u8){ .ptr = (const uint8_t *)%s, .len = %du })",
			escapeCString(string(x.Val)), len(x.Val)), nil

	case *ir.ConstNull:
		return e.zeroValue(x.Type()), nil

	case *ir.LocalGet:
		return e.localRef(e.curFunc.LocalByID(x.LocalID)), nil

	case *ir.GlobalGet:
		g := e.globalsByID[x.GlobalID]
		if g == nil {
			return "", fmt.Errorf("emit/c23: unknown global id %d", x.GlobalID)
		}
		return e.globalCName(g), nil

	case *ir.Unary:
		opd, err := e.emitExpr(x.Operand)
		if err != nil {
			return "", err
		}
		switch x.Op {
		case "-":
			if x.Ty.Is128Bit() {
				if x.Ty.IsSigned() {
					return fmt.Sprintf("kd_u128_as_i128(kd_u128_neg(kd_i128_bits(%s)))", opd), nil
				}
				return fmt.Sprintf("kd_u128_neg(%s)", opd), nil
			}
			if x.Ty.IsInteger() && x.Ty.IsSigned() {
				uType := unsignedTwin(x.Ty)
				return fmt.Sprintf("(%s)(0u - (%s)(%s))", e.cType(x.Ty), uType, opd), nil
			}
			return fmt.Sprintf("(-(%s))", opd), nil
		case "!":
			return fmt.Sprintf("(!(%s))", opd), nil
		case "~":
			if x.Ty.Is128Bit() {
				if x.Ty.IsSigned() {
					return fmt.Sprintf("kd_u128_as_i128(kd_u128_not(kd_i128_bits(%s)))", opd), nil
				}
				return fmt.Sprintf("kd_u128_not(%s)", opd), nil
			}
			return fmt.Sprintf("(%s)(~(%s))", e.cType(x.Ty), opd), nil
		case "*":
			return fmt.Sprintf("(*(%s))", opd), nil
		case "&", "&mut":
			return fmt.Sprintf("(&(%s))", opd), nil
		default:
			return fmt.Sprintf("(%s(%s))", x.Op, opd), nil
		}

	case *ir.Binary:
		l, err := e.emitExpr(x.Left)
		if err != nil {
			return "", err
		}
		r, err := e.emitExpr(x.Right)
		if err != nil {
			return "", err
		}
		lt := x.Left.Type()
		rt := x.Right.Type()
		if mathcall.InvalidResult(e.curFunc, x) {
			return strictArithmetic(x.Ty, x.Op, l, r), nil
		}
		// Structural equality for str, slices, and fixed byte arrays.
		if x.Op == "==" || x.Op == "!=" {
			neg := ""
			if x.Op == "!=" {
				neg = "!"
			}
			if lt.Kind == ir.TypeStr && rt.Kind == ir.TypeStr {
				return fmt.Sprintf("(%skd_str_eq(%s, %s))", neg, l, r), nil
			}
			if lt.Kind == ir.TypeArray && rt.Kind == ir.TypeSlice {
				return fmt.Sprintf("(%s((%s).len == sizeof(%s) && kd_mem_eq(%s, (%s).ptr, sizeof(%s))))",
					neg, r, l, l, r, l), nil
			}
			if lt.Kind == ir.TypeArray && rt.Kind == ir.TypeArray {
				return fmt.Sprintf("(%skd_mem_eq(%s, %s, sizeof(%s)))", neg, l, r, l), nil
			}
			if lt.Kind == ir.TypeSlice && rt.Kind == ir.TypeSlice {
				return fmt.Sprintf("(%s((%s).len == (%s).len && kd_mem_eq((%s).ptr, (%s).ptr, (%s).len)))",
					neg, l, r, l, r, l), nil
			}
			if lt.Kind == ir.TypeOptional && !isNicheOptional(lt) {
				if _, ok := x.Right.(*ir.ConstNull); ok {
					return fmt.Sprintf("(%s(!(%s).has_val))", neg, l), nil
				}
			}
			if rt.Kind == ir.TypeOptional && !isNicheOptional(rt) {
				if _, ok := x.Left.(*ir.ConstNull); ok {
					return fmt.Sprintf("(%s(!(%s).has_val))", neg, r), nil
				}
			}
		}
		// UB-free signed/narrow integer wrapping arithmetic, masked shifts, and checked div/mod.
		if x.Ty.Is128Bit() || lt.Is128Bit() || rt.Is128Bit() {
			return emitC23Binary128(x.Op, x.Ty, lt, rt, l, r), nil
		}
		if x.Ty.IsInteger() {
			switch x.Op {
			case "+", "-", "*":
				if isNarrowIntType(x.Ty) {
					return fmt.Sprintf("(%s)((uint32_t)(%s) %s (uint32_t)(%s))", e.cType(x.Ty), l, x.Op, r), nil
				}
				if x.Ty.IsSigned() {
					uT := unsignedTwin(x.Ty)
					return fmt.Sprintf("(%s)((%s)(%s) %s (%s)(%s))", e.cType(x.Ty), uT, l, x.Op, uT, r), nil
				}
			case "/", "%":
				if !x.CheckElided && !isNonZeroConstIntExpr(x.Right) {
					e.tmpSeq++
					dlVar := fmt.Sprintf("_kd_dl_%d", e.tmpSeq)
					drVar := fmt.Sprintf("_kd_dr_%d", e.tmpSeq)
					ct := e.cType(x.Ty)
					return fmt.Sprintf("({ %s %s = (%s); %s %s = (%s); if (%s == 0) kd_trap(3); (%s)(%s %s %s); })",
						ct, dlVar, l, ct, drVar, r, drVar, ct, dlVar, x.Op, drVar), nil
				}
			case "<<", ">>":
				mask := uint32(31)
				if x.Ty.Is64Bit() || x.Ty.Kind == ir.TypeUsize || x.Ty.Kind == ir.TypeIsize {
					mask = 63
				}
				if x.Op == "<<" && x.Ty.IsSigned() {
					uT := unsignedTwin(x.Ty)
					return fmt.Sprintf("(%s)((%s)(%s) << ((uint32_t)(%s) & %du))", e.cType(x.Ty), uT, l, r, mask), nil
				}
				return fmt.Sprintf("(%s)((%s) %s ((uint32_t)(%s) & %du))", e.cType(x.Ty), l, x.Op, r, mask), nil
			}
		}
		return fmt.Sprintf("((%s) %s (%s))", l, x.Op, r), nil

	case *ir.Cast:
		src, err := e.emitExpr(x.Src)
		if err != nil {
			return "", err
		}
		if x.DstTy.Kind == ir.TypeSlice && x.Src.Type().Kind == ir.TypeStr && (x.DstTy.Elem == nil || x.DstTy.Elem.Kind == ir.TypeU8) && !x.DstTy.Mutable {
			return fmt.Sprintf("kd_str_as_bytes(%s)", src), nil
		}
		if x.DstTy.Kind == ir.TypeSlice {
			coerced := e.coerceToType(x.DstTy, x.Src.Type(), src)
			if coerced != src {
				return coerced, nil
			}
		}
		if x.DstTy.Is128Bit() || x.Src.Type().Is128Bit() {
			return emitC23Cast128(x.Src.Type(), x.DstTy, src), nil
		}
		return fmt.Sprintf("((%s)(%s))", e.cType(x.DstTy), src), nil

	case *ir.FieldGet:
		base, err := e.emitExpr(x.Base)
		if err != nil {
			return "", err
		}
		baseTy := x.Base.Type()
		if isNicheOptional(baseTy) {
			if x.Field == "has_val" {
				return e.emitOptIsSome(baseTy, base), nil
			}
			if x.Field == "val" {
				return base, nil
			}
		}
		if (baseTy.Kind == ir.TypeSlice || baseTy.Kind == ir.TypeStr) && x.Field == "len" {
			return fmt.Sprintf("((%s).len)", base), nil
		}
		if (baseTy.Kind == ir.TypeSlice || baseTy.Kind == ir.TypeStr) && x.Field == "ptr" {
			return fmt.Sprintf("((%s).ptr)", base), nil
		}
		if baseTy.Kind == ir.TypeVec4f || baseTy.Kind == ir.TypeVec4i {
			if idx, ok := vec4FieldIndex(x.Field); ok {
				return fmt.Sprintf("((%s)[%d])", base, idx), nil
			}
			if baseTy.Kind == ir.TypeVec4f {
				if swiz, ok := vec4Swizzle(base, x.Field); ok {
					return swiz, nil
				}
			}
		}
		op := "."
		if baseTy.Kind == ir.TypePtr || baseTy.Kind == ir.TypeRef {
			op = "->"
			if baseTy.Elem != nil {
				baseTy = *baseTy.Elem
			}
		}
		expr := fmt.Sprintf("((%s)%s%s)", base, op, sanitizeCIdent(x.Field))
		if x.Ty.IsBigEndian() {
			expr = e.wrapBigEndian(expr, x.Ty)
		}
		return expr, nil

	case *ir.IndexGet:
		base, err := e.emitExpr(x.Base)
		if err != nil {
			return "", err
		}
		idx, err := e.emitExpr(x.Index)
		if err != nil {
			return "", err
		}
		baseTy := x.Base.Type()
		if baseTy.Kind == ir.TypeSlice || baseTy.Kind == ir.TypeStr {
			if x.CheckElided {
				return fmt.Sprintf("((%s).ptr[(size_t)(%s)])", base, idx), nil
			}
			e.tmpSeq++
			sbVar := fmt.Sprintf("_kd_sb_%d", e.tmpSeq)
			siVar := fmt.Sprintf("_kd_si_%d", e.tmpSeq)
			return fmt.Sprintf("(*({ %s %s = (%s); size_t %s = (size_t)(%s); if (%s >= %s.len) kd_trap(2); &%s.ptr[%s]; }))",
				e.cType(baseTy), sbVar, base, siVar, idx, siVar, sbVar, sbVar, siVar), nil
		}
		if baseTy.IsVector() {
			if !x.CheckElided && !isStaticConstInBounds(baseTy, x.Index) {
				e.tmpSeq++
				aiVar := fmt.Sprintf("_kd_ai_%d", e.tmpSeq)
				return fmt.Sprintf("(*({ size_t %s = (size_t)(%s); if (%s >= %du) kd_trap(2); &(%s).v[%s]; }))",
					aiVar, idx, aiVar, baseTy.ArrayLen, base, aiVar), nil
			}
			return fmt.Sprintf("((%s).v[(size_t)(%s)])", base, idx), nil
		}
		if baseTy.IsMask() {
			if !x.CheckElided && !isStaticConstInBounds(baseTy, x.Index) {
				e.tmpSeq++
				aiVar := fmt.Sprintf("_kd_ai_%d", e.tmpSeq)
				return fmt.Sprintf("(({ size_t %s = (size_t)(%s); if (%s >= %du) kd_trap(2); (%s).v[%s] != 0; }))",
					aiVar, idx, aiVar, baseTy.ArrayLen, base, aiVar), nil
			}
			return fmt.Sprintf("((%s).v[(size_t)(%s)] != 0)", base, idx), nil
		}
		if baseTy.Kind == ir.TypeArray && !x.CheckElided && !isStaticConstInBounds(baseTy, x.Index) {
			e.tmpSeq++
			aiVar := fmt.Sprintf("_kd_ai_%d", e.tmpSeq)
			return fmt.Sprintf("(*({ size_t %s = (size_t)(%s); if (%s >= %du) kd_trap(2); &(%s)[%s]; }))",
				aiVar, idx, aiVar, baseTy.ArrayLen, base, aiVar), nil
		}
		return fmt.Sprintf("((%s)[(size_t)(%s)])", base, idx), nil

	case *ir.TupleLit:
		parts := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			valStr, err := e.emitExpr(el)
			if err != nil {
				return "", err
			}
			parts[i] = fmt.Sprintf(".f%d = %s", i, valStr)
		}
		return fmt.Sprintf("((%s){ %s })", e.cType(x.Ty), strings.Join(parts, ", ")), nil

	case *ir.TupleGet:
		baseStr, err := e.emitExpr(x.Base)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("((%s).f%d)", baseStr, x.Index), nil

	case *ir.CapAcquire:
		e.tmpSeq++
		tmp := fmt.Sprintf("_kd_ga_%d", e.tmpSeq)
		return fmt.Sprintf("({ kd_res_grant_t %s = kd_grant_acquire(%du); (%s){ .err = %s.err, .val = %s.val }; })", tmp, x.BindingID, e.cType(x.Ty), tmp, tmp), nil

	case *ir.CapDelegate:
		gv, err := e.emitExpr(x.Grant)
		if err != nil {
			return "", err
		}
		e.tmpSeq++
		tmp := fmt.Sprintf("_kd_gd_%d", e.tmpSeq)
		return fmt.Sprintf("({ kd_res_grant_t %s = kd_grant_delegate(%s, %du); (%s){ .err = %s.err, .val = %s.val }; })", tmp, gv, x.BindingID, e.cType(x.Ty), tmp, tmp), nil

	case *ir.CapInvoke:
		gv, err := e.emitExpr(x.Grant)
		if err != nil {
			return "", err
		}
		_, needMode, _ := ir.ParseCapVerb(x.Verb)
		ptrExpr, lenExpr := "NULL", "(size_t)0"
		if len(x.Args) > 0 {
			av, err := e.emitExpr(x.Args[0])
			if err != nil {
				return "", err
			}
			ptrExpr = fmt.Sprintf("(uint8_t *)(%s).ptr", av)
			lenExpr = fmt.Sprintf("(%s).len", av)
		}
		e.tmpSeq++
		tmp := fmt.Sprintf("_kd_gi_%d", e.tmpSeq)
		return fmt.Sprintf("({ kd_res_grant_sz_t %s = kd_grant_invoke(%s, %du, %du, %s, %s); (%s){ .err = %s.err, .val = %s.val }; })",
			tmp, gv, uint8(x.VerbMask), uint8(needMode), ptrExpr, lenExpr, e.cType(x.Ty), tmp, tmp), nil

	case *ir.StructLit:
		sd := e.structsByNam[x.StructName]
		provided := make(map[string]ir.Expr, len(x.Fields))
		for _, f := range x.Fields {
			provided[f.Name] = f.Val
		}
		type arrayCopy struct {
			field string
			src   string
		}
		var parts []string
		var copies []arrayCopy
		if sd != nil {
			for _, fl := range sd.Fields {
				if vExpr, ok := provided[fl.Name]; ok {
					fldName := sanitizeCIdent(fl.Name)
					if fl.Type.Kind == ir.TypeArray && !isArrayInitLiteral(vExpr) {
						if fl.Type.ArrayLen == 0 {
							parts = append(parts, fmt.Sprintf(".%s = {0}", fldName))
							continue
						}
						srcStr, err := e.emitExpr(vExpr)
						if err != nil {
							return "", err
						}
						if isPureArrayLValue(vExpr) && fl.Type.ArrayLen > 0 && fl.Type.ArrayLen <= 16 && (fl.Type.Elem == nil || fl.Type.Elem.Kind != ir.TypeArray) {
							elems := make([]string, fl.Type.ArrayLen)
							for i := uint32(0); i < fl.Type.ArrayLen; i++ {
								elems[i] = fmt.Sprintf("(%s)[%d]", srcStr, i)
							}
							parts = append(parts, fmt.Sprintf(".%s = { %s }", fldName, strings.Join(elems, ", ")))
						} else {
							copies = append(copies, arrayCopy{field: fldName, src: srcStr})
						}
						continue
					}
					valStr, err := e.emitFieldInitValue(fl, vExpr)
					if err != nil {
						return "", err
					}
					parts = append(parts, fmt.Sprintf(".%s = %s", fldName, valStr))
				} else if fl.HasDefault {
					if len(fl.DefaultBytes) > 0 && fl.Type.Kind == ir.TypeArray {
						parts = append(parts, fmt.Sprintf(".%s = %s", sanitizeCIdent(fl.Name), formatByteInitList(fl.DefaultBytes)))
					} else {
						dv := fmt.Sprintf("(%s)%dULL", e.cType(fl.Type), fl.DefaultU64)
						if fl.Type.IsBigEndian() {
							dv = e.wrapBigEndian(dv, fl.Type)
						}
						parts = append(parts, fmt.Sprintf(".%s = %s", sanitizeCIdent(fl.Name), dv))
					}
				}
			}
		} else {
			for _, f := range x.Fields {
				valStr, err := e.emitExpr(f.Val)
				if err != nil {
					return "", err
				}
				parts = append(parts, fmt.Sprintf(".%s = %s", sanitizeCIdent(f.Name), valStr))
			}
		}
		if len(copies) > 0 {
			e.tmpSeq++
			tmp := fmt.Sprintf("_kd_st_%d", e.tmpSeq)
			initExpr := "{0}"
			if len(parts) > 0 {
				initExpr = "{ " + strings.Join(parts, ", ") + " }"
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "({ %s %s = %s;", e.structCName(x.StructName), tmp, initExpr)
			for _, cp := range copies {
				fmt.Fprintf(&sb, " memcpy(%s.%s, (%s), sizeof(%s.%s));", tmp, cp.field, cp.src, tmp, cp.field)
			}
			fmt.Fprintf(&sb, " %s; })", tmp)
			return sb.String(), nil
		}
		if len(parts) == 0 {
			return fmt.Sprintf("((%s){0})", e.structCName(x.StructName)), nil
		}
		return fmt.Sprintf("((%s){ %s })", e.structCName(x.StructName), strings.Join(parts, ", ")), nil

	case *ir.ArrayLit:
		elems := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			s, err := e.emitExpr(el)
			if err != nil {
				return "", err
			}
			elems[i] = s
		}
		if len(elems) == 0 {
			return "{0}", nil
		}
		return "{ " + strings.Join(elems, ", ") + " }", nil

	case *ir.MakeEnum:
		ed := e.enumsByNam[x.EnumName]
		tagExpr := strconv.FormatInt(x.Tag, 10)
		if ed != nil && x.Variant != "" {
			tagExpr = e.enumVariantConst(x.EnumName, x.Variant)
		}
		if ed == nil || !ed.HasPayload {
			return fmt.Sprintf("((%s)(%s))", e.enumCName(x.EnumName), tagExpr), nil
		}
		if len(x.Payload) == 0 {
			return fmt.Sprintf("((%s){ .tag = %s })", e.enumCName(x.EnumName), tagExpr), nil
		}
		v, hasV := ed.ByName[x.Variant]
		var fields []string
		for i, p := range x.Payload {
			ps, err := e.emitExpr(p)
			if err != nil {
				return "", err
			}
			if hasV && i < len(v.PayloadFields) {
				fields = append(fields, fmt.Sprintf(".%s = %s", sanitizeCIdent(v.PayloadFields[i].Name), ps))
			} else {
				fields = append(fields, fmt.Sprintf(".f%d = %s", i, ps))
			}
		}
		return fmt.Sprintf("((%s){ .tag = %s, .payload.%s = { %s } })",
			e.enumCName(x.EnumName), tagExpr, sanitizeCIdent(x.Variant), strings.Join(fields, ", ")), nil

	case *ir.TagOf:
		v, err := e.emitExpr(x.Val)
		if err != nil {
			return "", err
		}
		vt := x.Val.Type()
		if vt.Kind == ir.TypeEnum {
			if ed, ok := e.enumsByNam[vt.Name]; ok && ed.HasPayload {
				return fmt.Sprintf("((%s).tag)", v), nil
			}
		}
		return fmt.Sprintf("(%s)", v), nil

	case *ir.MemLoad:
		addr, err := e.emitExpr(x.Addr)
		if err != nil {
			return "", err
		}
		ptrExpr := fmt.Sprintf("((const uint8_t *)(uintptr_t)(%s) + %du)", addr, x.Offset)
		loadFn := memLoadFunc(x.Kind)
		if loadFn != "" {
			return fmt.Sprintf("%s(%s)", loadFn, ptrExpr), nil
		}
		ct := e.cType(x.Ty)
		return fmt.Sprintf("({ %s _kd_lv; memcpy(&_kd_lv, %s, sizeof(_kd_lv)); _kd_lv; })", ct, ptrExpr), nil

	case *ir.MemEq:
		a, err := e.emitExpr(x.A)
		if err != nil {
			return "", err
		}
		bExpr, err := e.emitExpr(x.B)
		if err != nil {
			return "", err
		}
		n, err := e.emitExpr(x.Len)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("kd_mem_eq((const void *)(uintptr_t)(%s), (const void *)(uintptr_t)(%s), (size_t)(%s))", a, bExpr, n), nil

	case *ir.SliceMake:
		ptr, err := e.emitExpr(x.Ptr)
		if err != nil {
			return "", err
		}
		n, err := e.emitExpr(x.Len)
		if err != nil {
			return "", err
		}
		elemCT := "uint8_t"
		if x.Ty.Elem != nil {
			elemCT = e.cType(*x.Ty.Elem)
		}
		cast := "const " + elemCT + " *"
		if x.Ty.Mutable {
			cast = elemCT + " *"
		}
		return fmt.Sprintf("((%s){ .ptr = (%s)(%s), .len = (size_t)(%s) })", e.cType(x.Type()), cast, ptr, n), nil

	case *ir.SlicePtr:
		s, err := e.emitExpr(x.Slice)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("((%s)((%s).ptr))", e.cType(x.Type()), s), nil

	case *ir.SliceLen:
		if x.Slice.Type().Kind == ir.TypeArray {
			return fmt.Sprintf("((size_t)%du)", x.Slice.Type().ArrayLen), nil
		}
		s, err := e.emitExpr(x.Slice)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("((%s).len)", s), nil

	case *ir.SliceSub:
		s, err := e.emitExpr(x.Slice)
		if err != nil {
			return "", err
		}
		lo, err := e.emitExpr(x.Start)
		if err != nil {
			return "", err
		}
		var hi string
		if !x.UsesBaseLength() {
			hi, err = e.emitExpr(x.End)
			if err != nil {
				return "", err
			}
		}
		srcTy := x.Slice.Type()
		dstTy := x.Type()
		elemCT := "uint8_t"
		if dstTy.Elem != nil {
			elemCT = e.cType(*dstTy.Elem)
		} else if srcTy.Elem != nil {
			elemCT = e.cType(*srcTy.Elem)
		}
		ptrCast := "const " + elemCT + " *"
		if dstTy.Mutable {
			ptrCast = elemCT + " *"
		}
		arrTy := srcTy
		isArr := arrTy.Kind == ir.TypeArray
		if !isArr && (arrTy.Kind == ir.TypePtr || arrTy.Kind == ir.TypeRef) && arrTy.Elem != nil && arrTy.Elem.Kind == ir.TypeArray {
			arrTy = *arrTy.Elem
			isArr = true
		}
		// Evaluate the base before both bounds. Keep the original length
		// for an omitted upper bound, even when the base is a call.
		e.tmpSeq++
		base := fmt.Sprintf("_kd_view_%d", e.tmpSeq)
		init := fmt.Sprintf("%s %s = (%s)", e.cType(srcTy), base, s)
		length := base + ".len"
		ptr := fmt.Sprintf("(%s)(uintptr_t)%s.ptr", ptrCast, base)
		if isArr {
			init = fmt.Sprintf("%s%s = (%s)(%s)", ptrCast, base, ptrCast, s)
			length = fmt.Sprintf("%du", arrTy.ArrayLen)
			ptr = base
		}
		if hi == "" {
			hi = length
		}
		check := ""
		if !x.IsFullArrayView() {
			check = fmt.Sprintf("if (_kd_lo > %[1]s) _kd_lo = %[1]s; if (_kd_hi > %[1]s) _kd_hi = %[1]s; if (_kd_hi < _kd_lo) _kd_hi = _kd_lo; ", length)
		}
		return fmt.Sprintf("({ %s; uint64_t _kd_lo = (uint64_t)(%s); uint64_t _kd_hi = (uint64_t)(%s); %s(%s){ .ptr = _kd_lo ? %s + _kd_lo : %s, .len = _kd_hi - _kd_lo }; })",
			init, lo, hi, check, e.cType(dstTy), ptr, ptr), nil

	case *ir.SimdOp:
		return e.emitSimdOp(x)

	case *ir.MathUnary:
		a, err := e.emitExpr(x.Arg)
		if err != nil {
			return "", err
		}
		switch x.Op {
		case "f32_sqrt":
			return strictArithmetic(x.Ty, "sqrt", a, ""), nil
		case "f32_abs":
			return fmt.Sprintf("fabsf((float)(%s))", a), nil
		case "f64_bits", "f64_from_bits":
			return fmt.Sprintf("kd_%s(%s)", x.Op, a), nil
		case "f32_bits":
			return fmt.Sprintf("kd_f32_bits((float)(%s))", a), nil
		case "f32_from_bits":
			return fmt.Sprintf("kd_f32_from_bits((uint32_t)(%s))", a), nil
		case "f64_sqrt":
			return strictArithmetic(x.Ty, "sqrt", a, ""), nil
		case "f64_abs":
			return fmt.Sprintf("fabs((double)(%s))", a), nil
		default:
			return "", fmt.Errorf("emit/c23: unsupported MathUnary %q", x.Op)
		}

	case *ir.MathBinary:
		a, err := e.emitExpr(x.A)
		if err != nil {
			return "", err
		}
		bExpr, err := e.emitExpr(x.B)
		if err != nil {
			return "", err
		}
		switch x.Op {
		case "f32_min":
			return fmt.Sprintf("fminf((float)(%s), (float)(%s))", a, bExpr), nil
		case "f32_max":
			return fmt.Sprintf("fmaxf((float)(%s), (float)(%s))", a, bExpr), nil
		case "f64_min":
			return fmt.Sprintf("fmin((double)(%s), (double)(%s))", a, bExpr), nil
		case "f64_max":
			return fmt.Sprintf("fmax((double)(%s), (double)(%s))", a, bExpr), nil
		default:
			return "", fmt.Errorf("emit/c23: unsupported MathBinary %q", x.Op)
		}
	case *ir.MulHigh:
		a, err := e.emitExpr(x.Left)
		if err != nil {
			return "", err
		}
		bExpr, err := e.emitExpr(x.Right)
		if err != nil {
			return "", err
		}
		if x.Ty.Is128Bit() {
			if x.Ty.IsSigned() {
				return fmt.Sprintf("kd_i128_mul_hi(%s, %s)", a, bExpr), nil
			}
			return fmt.Sprintf("kd_u128_mul_hi(%s, %s)", a, bExpr), nil
		}
		if x.Ty.IsSigned() {
			return fmt.Sprintf("(%s)kd_i64_mul_hi((int64_t)(%s), (int64_t)(%s))", e.cType(x.Ty), a, bExpr), nil
		}
		return fmt.Sprintf("(%s)kd_u64_mul_hi((uint64_t)(%s), (uint64_t)(%s))", e.cType(x.Ty), a, bExpr), nil

	case *ir.Call:
		return e.emitCall(x)

	case *ir.ChanMake:
		return "", fmt.Errorf("emit/c23: chan<T>(cap) must be bound directly to a local variable")

	case *ir.RecvExpr:
		if x.Channel == nil || x.Channel.Type().Kind != ir.TypeChan {
			return "", fmt.Errorf("emit/c23: recv operand must be chan<T>")
		}
		ch, err := e.emitExpr(x.Channel)
		if err != nil {
			return "", err
		}
		pfx := "kd_" + e.typeKey(x.Channel.Type())
		return fmt.Sprintf("%s_recv(%s)", pfx, ch), nil

	case *ir.ResultMake:
		ct := e.cType(x.Ty)
		if x.Ok {
			if x.Value == nil || x.Value.Type().Kind == ir.TypeVoid {
				return fmt.Sprintf("((%s){ .tag = 0 })", ct), nil
			}
			vStr, err := e.emitExpr(x.Value)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("((%s){ .tag = 0, .payload = { .ok = (%s) } })", ct, vStr), nil
		}
		if x.Value == nil || x.Value.Type().Kind == ir.TypeVoid {
			return fmt.Sprintf("((%s){ .tag = %d })", ct, x.Member), nil
		}
		vStr, err := e.emitExpr(x.Value)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("((%s){ .tag = %d, .payload = { .e%d = (%s) } })", ct, x.Member, x.Member, vStr), nil

	case *ir.ResultTag:
		bStr, err := e.emitExpr(x.Base)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("((%s).tag)", bStr), nil

	case *ir.ResultPayload:
		bStr, err := e.emitExpr(x.Base)
		if err != nil {
			return "", err
		}
		if x.Member == 0 {
			return fmt.Sprintf("((%s).payload.ok)", bStr), nil
		}
		return fmt.Sprintf("((%s).payload.e%d)", bStr, x.Member), nil

	case *ir.TryExpr:
		opd, err := e.emitExpr(x.Operand)
		if err != nil {
			return "", err
		}
		opTy := x.Operand.Type()
		if opTy.Kind != ir.TypeResult {
			return opd, nil
		}
		if ir.IsTypedErrorResult(opTy) || (e.curFunc != nil && ir.IsTypedErrorResult(e.curFunc.Ret)) {
			var traceStmt string
			if x.TraceBuf != nil {
				tbStr, terr := e.emitExpr(x.TraceBuf)
				if terr != nil {
					return "", terr
				}
				if x.TraceBuf.Type().Kind != ir.TypeRef && x.TraceBuf.Type().Kind != ir.TypePtr {
					tbStr = "&(" + tbStr + ")"
				}
				traceStmt = fmt.Sprintf("kd_trace_append((%s), (const uint8_t *)%s, (uint16_t)%d); ", tbStr, traceCStrLit(x.TraceText), x.TraceTextLen)
			}
			var cleanupStr string
			if e.hasExitCleanup() {
				var cleanup strings.Builder
				if err := e.emitAllDefers(&cleanup, 1, "1"); err != nil {
					return "", err
				}
				e.emitChanCleanups(&cleanup, e.chanOrderFn, 1)
				cleanupStr = "\n" + cleanup.String()
			}
			var retErr string
			if e.curFunc != nil && ir.IsTypedErrorResult(e.curFunc.Ret) {
				retCT := e.cType(e.curFunc.Ret)
				if !ir.IsTypedErrorResult(opTy) && len(x.TagMap) > 1 {
					dstTag := x.TagMap[1]
					retErr = fmt.Sprintf("return (%s){ .tag = %d, .payload = { .e%d = _kd_tr.err } };", retCT, dstTag, dstTag)
				} else if len(x.TagMap) > 0 {
					var sw strings.Builder
					sw.WriteString("switch (_kd_tr.tag) { ")
					for srcTag := 1; srcTag < len(x.TagMap); srcTag++ {
						dstTag := x.TagMap[srcTag]
						if dstTag == 0 {
							continue
						}
						fmt.Fprintf(&sw, "case %d: return (%s){ .tag = %d, .payload = { .e%d = _kd_tr.payload.e%d } }; ", srcTag, retCT, dstTag, dstTag, srcTag)
					}
					fmt.Fprintf(&sw, "default: return (%s){ .tag = _kd_tr.tag }; }", retCT)
					retErr = sw.String()
				} else {
					retErr = "return _kd_tr;"
				}
			} else {
				retErr = "kd_trap((int)_kd_tr.tag);"
			}
			errCheck := "_kd_tr.tag != 0"
			okExpr := "_kd_tr.payload.ok"
			if !ir.IsTypedErrorResult(opTy) {
				errCheck = "_kd_tr.err != 0"
				okExpr = "_kd_tr.val"
			}
			if opTy.Elem == nil || opTy.Elem.Kind == ir.TypeVoid {
				return fmt.Sprintf("({ %s _kd_tr = (%s); if (%s) { %s%s%s } })", e.cType(opTy), opd, errCheck, traceStmt, cleanupStr, retErr), nil
			}
			return fmt.Sprintf("({ %s _kd_tr = (%s); if (%s) { %s%s%s } %s; })", e.cType(opTy), opd, errCheck, traceStmt, cleanupStr, retErr, okExpr), nil
		}
		var retErr string
		if e.curFunc != nil && e.curFunc.Ret.Kind == ir.TypeResult {
			retErr = fmt.Sprintf("return (%s){ .err = _kd_tr.err };", e.cType(e.curFunc.Ret))
		} else {
			retErr = "kd_trap((int)_kd_tr.err);"
		}
		if e.hasExitCleanup() {
			var cleanup strings.Builder
			if err := e.emitAllDefers(&cleanup, 1, "1"); err != nil {
				return "", err
			}
			e.emitChanCleanups(&cleanup, e.chanOrderFn, 1)
			retErr = "\n" + cleanup.String() + retErr
		}
		if opTy.Elem == nil || opTy.Elem.Kind == ir.TypeVoid {
			return fmt.Sprintf("({ %s _kd_tr = (%s); if (_kd_tr.err != 0) { %s } })", e.cType(opTy), opd, retErr), nil
		}
		return fmt.Sprintf("({ %s _kd_tr = (%s); if (_kd_tr.err != 0) { %s } _kd_tr.val; })", e.cType(opTy), opd, retErr), nil

	default:
		return "", fmt.Errorf("emit/c23: unsupported expression %T", ex)
	}
}

func isNarrowIntType(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeI8, ir.TypeI16, ir.TypeU8, ir.TypeU16:
		return true
	default:
		return false
	}
}

func isStaticConstInBounds(arrTy ir.Type, idx ir.Expr) bool {
	if arrTy.Kind != ir.TypeArray {
		return false
	}
	ci, ok := idx.(*ir.ConstInt)
	return ok && ci.Val < uint64(arrTy.ArrayLen)
}

func isNonZeroConstIntExpr(ex ir.Expr) bool {
	ci, ok := ex.(*ir.ConstInt)
	return ok && ci.Val != 0
}

func isArrayInitLiteral(ex ir.Expr) bool {
	switch ex.(type) {
	case *ir.ConstBytes, *ir.ConstStr, *ir.ArrayLit, *ir.ConstNull:
		return true
	default:
		return false
	}
}

func isPureArrayLValue(ex ir.Expr) bool {
	switch x := ex.(type) {
	case *ir.LocalGet, *ir.GlobalGet:
		return true
	case *ir.FieldGet:
		return isPureArrayLValue(x.Base)
	case *ir.IndexGet:
		return isPureArrayLValue(x.Base) && isPureSimpleExpr(x.Index)
	default:
		return false
	}
}

func isPureSimpleExpr(ex ir.Expr) bool {
	switch ex.(type) {
	case *ir.ConstInt, *ir.ConstBool, *ir.LocalGet, *ir.GlobalGet:
		return true
	default:
		return false
	}
}

func (e *emitter) emitFieldInitValue(fl ir.FieldLayout, vExpr ir.Expr) (string, error) {
	if fl.Type.Kind == ir.TypeArray {
		if _, ok := vExpr.(*ir.ConstNull); ok {
			return "{0}", nil
		}
		if cb, ok := vExpr.(*ir.ConstBytes); ok {
			return formatByteInitList(cb.Val), nil
		}
		if cs, ok := vExpr.(*ir.ConstStr); ok {
			return formatByteInitList([]byte(cs.Val)), nil
		}
	}
	s, err := e.emitExpr(vExpr)
	if err != nil {
		return "", err
	}
	s = e.coerceToType(fl.Type, vExpr.Type(), s)
	if fl.Type.IsBigEndian() {
		s = e.wrapBigEndian(s, fl.Type)
	}
	return s, nil
}

func (e *emitter) coerceToType(dstTy, srcTy ir.Type, srcExpr string) string {
	if dstTy.Kind != ir.TypeSlice {
		return srcExpr
	}
	elemCT := "uint8_t"
	if dstTy.Elem != nil {
		elemCT = e.cType(*dstTy.Elem)
	}
	ptrCast := "const " + elemCT + " *"
	if dstTy.Mutable {
		ptrCast = elemCT + " *"
	}
	sliceCT := e.cType(dstTy)
	switch srcTy.Kind {
	case ir.TypeArray:
		return fmt.Sprintf("((%s){ .ptr = (%s)(%s), .len = %du })", sliceCT, ptrCast, srcExpr, srcTy.ArrayLen)
	case ir.TypeSlice:
		if dstTy.Mutable != srcTy.Mutable {
			return fmt.Sprintf("({ %s _kd_sl = (%s); (%s){ .ptr = (%s)(uintptr_t)_kd_sl.ptr, .len = _kd_sl.len }; })",
				e.cType(srcTy), srcExpr, sliceCT, ptrCast)
		}
	case ir.TypeStr:
		if dstTy.Elem != nil && dstTy.Elem.Kind == ir.TypeU8 {
			return fmt.Sprintf("({ kd_str_t _kd_ss = (%s); (%s){ .ptr = (%s)(uintptr_t)_kd_ss.ptr, .len = _kd_ss.len }; })",
				srcExpr, sliceCT, ptrCast)
		}
	}
	return srcExpr
}

func (e *emitter) emitPlan9PathExpr(ex ir.Expr) (string, error) {
	s, err := e.emitExpr(ex)
	if err != nil {
		return "", err
	}
	if ex.Type().Kind == ir.TypeAny {
		return fmt.Sprintf("({ const char *_kd_pp = (const char *)(%s); _kd_pp ? (kd_str_t){ .ptr = (const uint8_t *)_kd_pp, .len = strlen(_kd_pp) } : (kd_str_t){ .ptr = (const uint8_t *)\"memfs:/\", .len = 7u }; })", s), nil
	}
	return s, nil
}

func (e *emitter) emitSimdPtrExpr(ex ir.Expr, arg string) string {
	switch ex.Type().Kind {
	case ir.TypeSlice, ir.TypeStr:
		return fmt.Sprintf("(%s).ptr", arg)
	case ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeAny:
		return arg
	default:
		return fmt.Sprintf("(const void *)(uintptr_t)(%s)", arg)
	}
}

func (e *emitter) emitSimdMutPtrExpr(ex ir.Expr, arg string) string {
	switch ex.Type().Kind {
	case ir.TypeSlice:
		return fmt.Sprintf("(%s).ptr", arg)
	case ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeAny:
		return arg
	default:
		return fmt.Sprintf("(void *)(uintptr_t)(%s)", arg)
	}
}

func (e *emitter) emitSimdOp(x *ir.SimdOp) (string, error) {
	if e.isPortableSimdExpr(x) {
		return e.emitPortableSimdOp(x)
	}
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		s, err := e.emitExpr(a)
		if err != nil {
			return "", err
		}
		args[i] = s
	}
	switch x.Op {
	case "make":
		switch x.Ty.Kind {
		case ir.TypeVec4i:
			if len(args) != 4 {
				return "", fmt.Errorf("emit/c23: simd make vec4i requires 4 args")
			}
			return fmt.Sprintf("((kd_vec4i){ (int32_t)(%s), (int32_t)(%s), (int32_t)(%s), (int32_t)(%s) })",
				args[0], args[1], args[2], args[3]), nil
		case ir.TypeVec16u8:
			if len(args) != 16 {
				return "", fmt.Errorf("emit/c23: simd make vec16u8 requires 16 args")
			}
			castArgs := make([]string, 16)
			for i := 0; i < 16; i++ {
				castArgs[i] = fmt.Sprintf("(uint8_t)(%s)", args[i])
			}
			return fmt.Sprintf("((kd_vec16u8){ %s })", strings.Join(castArgs, ", ")), nil
		case ir.TypeMat4f:
			if len(args) == 4 {
				return fmt.Sprintf("((kd_mat4f){ .col = { %s, %s, %s, %s } })", args[0], args[1], args[2], args[3]), nil
			}
			if len(args) == 16 {
				return fmt.Sprintf("((kd_mat4f){ .col = { { (float)(%s), (float)(%s), (float)(%s), (float)(%s) }, { (float)(%s), (float)(%s), (float)(%s), (float)(%s) }, { (float)(%s), (float)(%s), (float)(%s), (float)(%s) }, { (float)(%s), (float)(%s), (float)(%s), (float)(%s) } } })",
					args[0], args[1], args[2], args[3],
					args[4], args[5], args[6], args[7],
					args[8], args[9], args[10], args[11],
					args[12], args[13], args[14], args[15]), nil
			}
			return "", fmt.Errorf("emit/c23: simd make mat4f requires 4 vec4f cols or 16 f32 scalars")
		default:
			if len(args) != 4 {
				return "", fmt.Errorf("emit/c23: simd make vec4f requires 4 args")
			}
			return fmt.Sprintf("((kd_vec4f){ (float)(%s), (float)(%s), (float)(%s), (float)(%s) })",
				args[0], args[1], args[2], args[3]), nil
		}
	case "splat":
		if len(args) != 1 {
			return "", fmt.Errorf("emit/c23: simd splat requires 1 arg")
		}
		switch x.Ty.Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_splat((int32_t)(%s))", args[0]), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_splat((uint8_t)(%s))", args[0]), nil
		case ir.TypeMat4f:
			return fmt.Sprintf("({ kd_vec4f _kd_c = kd_vec4f_splat((float)(%s)); (kd_mat4f){ .col = { _kd_c, _kd_c, _kd_c, _kd_c } }; })", args[0]), nil
		default:
			return fmt.Sprintf("kd_vec4f_splat((float)(%s))", args[0]), nil
		}
	case "add":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd add requires 2 args")
		}
		if x.Ty.Kind == ir.TypeMat4f {
			return fmt.Sprintf("kd_mat4f_add(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("((%s) + (%s))", args[0], args[1]), nil
	case "sub":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd sub requires 2 args")
		}
		if x.Ty.Kind == ir.TypeMat4f {
			return fmt.Sprintf("kd_mat4f_sub(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("((%s) - (%s))", args[0], args[1]), nil
	case "mul":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd mul requires 2 args")
		}
		if x.Args[0].Type().Kind == ir.TypeMat4f && x.Args[1].Type().Kind == ir.TypeVec4f {
			return fmt.Sprintf("kd_mat4f_mul_vec4(%s, %s)", args[0], args[1]), nil
		}
		if x.Args[0].Type().Kind == ir.TypeMat4f && x.Args[1].Type().Kind == ir.TypeMat4f {
			return fmt.Sprintf("kd_mat4f_mul(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("((%s) * (%s))", args[0], args[1]), nil
	case "mat4_mul":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd mat4_mul requires 2 args")
		}
		if x.Args[1].Type().Kind == ir.TypeVec4f {
			return fmt.Sprintf("kd_mat4f_mul_vec4(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kd_mat4f_mul(%s, %s)", args[0], args[1]), nil
	case "div":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd div requires 2 args")
		}
		return fmt.Sprintf("((%s) / (%s))", args[0], args[1]), nil
	case "fma":
		if len(args) != 3 {
			return "", fmt.Errorf("emit/c23: simd fma requires 3 args")
		}
		if x.Ty.Kind == ir.TypeVec4i {
			return fmt.Sprintf("kd_vec4i_fma(%s, %s, %s)", args[0], args[1], args[2]), nil
		}
		return fmt.Sprintf("kd_vec4f_fma(%s, %s, %s)", args[0], args[1], args[2]), nil
	case "dot":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd dot requires 2 args")
		}
		if x.Args[0].Type().Kind == ir.TypeVec4i {
			return fmt.Sprintf("kd_vec4i_dot(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kd_vec4f_dot(%s, %s)", args[0], args[1]), nil
	case "cross":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd cross requires 2 args")
		}
		return fmt.Sprintf("kd_vec4f_cross(%s, %s)", args[0], args[1]), nil
	case "min":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd min requires 2 args")
		}
		switch x.Ty.Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_min(%s, %s)", args[0], args[1]), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_min(%s, %s)", args[0], args[1]), nil
		default:
			return fmt.Sprintf("kd_vec4f_min(%s, %s)", args[0], args[1]), nil
		}
	case "max":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd max requires 2 args")
		}
		switch x.Ty.Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_max(%s, %s)", args[0], args[1]), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_max(%s, %s)", args[0], args[1]), nil
		default:
			return fmt.Sprintf("kd_vec4f_max(%s, %s)", args[0], args[1]), nil
		}
	case "clamp":
		if len(args) != 3 {
			return "", fmt.Errorf("emit/c23: simd clamp requires 3 args")
		}
		switch x.Ty.Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_clamp(%s, %s, %s)", args[0], args[1], args[2]), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_clamp(%s, %s, %s)", args[0], args[1], args[2]), nil
		default:
			return fmt.Sprintf("kd_vec4f_clamp(%s, %s, %s)", args[0], args[1], args[2]), nil
		}
	case "hsum":
		if len(args) != 1 {
			return "", fmt.Errorf("emit/c23: simd hsum requires 1 arg")
		}
		switch x.Args[0].Type().Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_hsum(%s)", args[0]), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_hsum(%s)", args[0]), nil
		default:
			return fmt.Sprintf("kd_vec4f_hsum(%s)", args[0]), nil
		}
	case "lane0":
		return fmt.Sprintf("((%s)[0])", args[0]), nil
	case "lane1":
		return fmt.Sprintf("((%s)[1])", args[0]), nil
	case "lane2":
		return fmt.Sprintf("((%s)[2])", args[0]), nil
	case "lane3":
		return fmt.Sprintf("((%s)[3])", args[0]), nil
	case "lane":
		if len(args) != 2 {
			return "", fmt.Errorf("emit/c23: simd lane requires 2 args")
		}
		return fmt.Sprintf("((%s)[(size_t)(%s)])", args[0], args[1]), nil
	case "load":
		if len(args) < 1 || len(args) > 2 {
			return "", fmt.Errorf("emit/c23: simd load requires 1 or 2 args")
		}
		ptr := e.emitSimdPtrExpr(x.Args[0], args[0])
		if len(args) == 2 {
			ptr = fmt.Sprintf("((const uint8_t *)(uintptr_t)(%s) + (size_t)(%s))", ptr, args[1])
		}
		switch x.Ty.Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_load(%s)", ptr), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_load(%s)", ptr), nil
		case ir.TypeMat4f:
			return fmt.Sprintf("kd_mat4f_load(%s)", ptr), nil
		default:
			return fmt.Sprintf("kd_vec4f_load(%s)", ptr), nil
		}
	case "store":
		if len(args) < 2 || len(args) > 3 {
			return "", fmt.Errorf("emit/c23: simd store requires 2 or 3 args")
		}
		ptr := e.emitSimdMutPtrExpr(x.Args[0], args[0])
		valIdx := 1
		if len(args) == 3 {
			ptr = fmt.Sprintf("((uint8_t *)(uintptr_t)(%s) + (size_t)(%s))", ptr, args[1])
			valIdx = 2
		}
		switch x.Args[valIdx].Type().Kind {
		case ir.TypeVec4i:
			return fmt.Sprintf("kd_vec4i_store(%s, %s)", ptr, args[valIdx]), nil
		case ir.TypeVec16u8:
			return fmt.Sprintf("kd_vec16u8_store(%s, %s)", ptr, args[valIdx]), nil
		case ir.TypeMat4f:
			return fmt.Sprintf("kd_mat4f_store(%s, %s)", ptr, args[valIdx]), nil
		default:
			return fmt.Sprintf("kd_vec4f_store(%s, %s)", ptr, args[valIdx]), nil
		}
	default:
		return "", fmt.Errorf("emit/c23: unsupported SimdOp %q", x.Op)
	}
}

func (e *emitter) emitCall(x *ir.Call) (string, error) {
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		s, err := e.emitExpr(a)
		if err != nil {
			return "", err
		}
		args[i] = s
	}

	if e.opts.Durable && durableBoundary(x.FuncName) {
		return e.emitDurableCall(x, args)
	}
	return e.emitCallArgs(x, args)
}

func (e *emitter) emitCallArgs(x *ir.Call, args []string) (string, error) {
	// Built-in zero-alloc runtime intrinsics (matching frontend/showcase names).
	switch x.FuncName {
	case "[]mut u8.as_bytes", "[]u8.as_bytes":
		// Borrow a read-only byte view, evaluating the slice expression once.
		if len(args) == 1 {
			return fmt.Sprintf("({ %s _kd_view = (%s); (kd_slice_u8){ .ptr = _kd_view.ptr, .len = _kd_view.len }; })",
				e.cType(x.Args[0].Type()), args[0]), nil
		}
	case "bench::ResetTimer", "bench::StopTimer", "bench::Consume":
		if e.opts.FactEntry != "" {
			if x.FuncName == "bench::Consume" && len(args) == 1 {
				return fmt.Sprintf("({ volatile __typeof__(%s) _kd_sink = (%s); (void)_kd_sink; })", args[0], args[0]), nil
			}
			return "((void)0)", nil
		}
		if !e.opts.Observe {
			return "", fmt.Errorf("benchmark context requires kuda test --bench")
		}
		return "kd_bench_" + strings.TrimPrefix(x.FuncName, "bench::") + "(" + strings.Join(args, ",") + ")", nil
	case "print", "fmt::print":
		return e.emitPrintCall(1, false, x.Args, args), nil
	case "println", "fmt::println", "io::println":
		return e.emitPrintCall(1, true, x.Args, args), nil
	case "eprint", "fmt::eprint":
		return e.emitPrintCall(2, false, x.Args, args), nil
	case "eprintln", "fmt::eprintln", "io::eprintln":
		return e.emitPrintCall(2, true, x.Args, args), nil
	case "log::debug":
		return e.emitLogCall("[DEBUG] ", x.Args, args), nil
	case "log::info":
		return e.emitLogCall("[INFO] ", x.Args, args), nil
	case "log::warn":
		return e.emitLogCall("[WARN] ", x.Args, args), nil
	case "log::error":
		return e.emitLogCall("[ERROR] ", x.Args, args), nil
	case "io::write_stdout":
		if len(args) == 1 {
			if x.Args[0].Type().Kind == ir.TypeStr || x.Args[0].Type().Kind == ir.TypeSlice {
				return fmt.Sprintf("kd_write_fd(1, (%s).ptr, (%s).len)", args[0], args[0]), nil
			}
		}
		if len(args) == 2 {
			return fmt.Sprintf("kd_write_fd(1, (const uint8_t *)(%s), (size_t)(%s))", args[0], args[1]), nil
		}
	case "clock::mono", "clock::mono_ns":
		if x.Ty.Kind == ir.TypeResult {
			return fmt.Sprintf("((%s){ .err = 0, .val = kd_clock_mono_ns() })", e.cType(x.Ty)), nil
		}
		return "kd_clock_mono_ns()", nil
	case "p9::open", "plan9::open":
		if e.feat.needPlan9NS && len(args) >= 1 {
			modeExpr := "0ULL"
			if len(args) >= 2 {
				modeExpr = fmt.Sprintf("(uint64_t)(%s)", args[1])
			}
			call := fmt.Sprintf("kd_p9_open(%s, %s)", args[0], modeExpr)
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("({ kd_fid_t _kd_f = %s; (%s){ .err = _kd_f == KD_FID_NONE ? 2 : 0, .val = _kd_f }; })",
					call, e.cType(x.Ty)), nil
			}
			return call, nil
		}
		if x.Ty.Kind == ir.TypeResult {
			return fmt.Sprintf("((%s){ .err = 0, .val = (kd_fid_t)1u })", e.cType(x.Ty)), nil
		}
		return "((kd_fid_t)1u)", nil
	case "p9::read", "plan9::read":
		if e.feat.needPlan9NS && len(args) >= 2 {
			var call string
			if len(args) >= 3 {
				call = fmt.Sprintf("kd_p9_read((kd_fid_t)(%s), (uint8_t *)(%s), (size_t)(%s))", args[0], args[1], args[2])
			} else if x.Args[1].Type().Kind == ir.TypeArray {
				call = fmt.Sprintf("kd_p9_read((kd_fid_t)(%s), (uint8_t *)(%s), sizeof(%s))", args[0], args[1], args[1])
			} else {
				call = fmt.Sprintf("({ %s _kd_rb = (%s); kd_p9_read((kd_fid_t)(%s), (uint8_t *)(uintptr_t)_kd_rb.ptr, _kd_rb.len); })",
					e.cType(x.Args[1].Type()), args[1], args[0])
			}
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("({ int64_t _kd_rn = %s; (%s){ .err = _kd_rn < 0 ? 13 : 0, .val = (%s)_kd_rn }; })",
					call, e.cType(x.Ty), e.cType(*x.Ty.Elem)), nil
			}
			return call, nil
		}
	case "p9::write", "plan9::write":
		if e.feat.needPlan9NS && len(args) >= 2 {
			var call string
			if len(args) >= 3 {
				call = fmt.Sprintf("kd_p9_write((kd_fid_t)(%s), (const uint8_t *)(%s), (size_t)(%s))", args[0], args[1], args[2])
			} else if x.Args[1].Type().Kind == ir.TypeArray {
				call = fmt.Sprintf("kd_p9_write((kd_fid_t)(%s), (const uint8_t *)(%s), sizeof(%s))", args[0], args[1], args[1])
			} else {
				call = fmt.Sprintf("({ %s _kd_wb = (%s); kd_p9_write((kd_fid_t)(%s), (const uint8_t *)_kd_wb.ptr, _kd_wb.len); })",
					e.cType(x.Args[1].Type()), args[1], args[0])
			}
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("({ int64_t _kd_wn = %s; (%s){ .err = _kd_wn < 0 ? 13 : 0, .val = (%s)_kd_wn }; })",
					call, e.cType(x.Ty), e.cType(*x.Ty.Elem)), nil
			}
			return call, nil
		}
	case "p9::stat", "plan9::stat":
		if e.feat.needPlan9NS && len(args) >= 1 {
			call := fmt.Sprintf("kd_p9_stat((kd_fid_t)(%s))", args[0])
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("({ int64_t _kd_sn = %s; (%s){ .err = _kd_sn < 0 ? 9 : 0, .val = (%s)_kd_sn }; })",
					call, e.cType(x.Ty), e.cType(*x.Ty.Elem)), nil
			}
			return call, nil
		}
	case "p9::walk", "plan9::walk":
		if e.feat.needPlan9NS && len(args) >= 2 {
			call := fmt.Sprintf("kd_p9_walk((kd_fid_t)(%s), %s)", args[0], args[1])
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("({ kd_fid_t _kd_wf = %s; (%s){ .err = _kd_wf == KD_FID_NONE ? 2 : 0, .val = _kd_wf }; })",
					call, e.cType(x.Ty)), nil
			}
			return call, nil
		}
	case "p9::ctl", "plan9::ctl":
		if e.feat.needPlan9NS && len(args) >= 2 {
			var call string
			if x.Args[1].Type().Kind == ir.TypeStr {
				call = fmt.Sprintf("kd_p9_ctl_str((kd_fid_t)(%s), %s)", args[0], args[1])
			} else {
				call = fmt.Sprintf("kd_p9_ctl((kd_fid_t)(%s), (int64_t)(%s))", args[0], args[1])
			}
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("({ int64_t _kd_cn = %s; (%s){ .err = _kd_cn < 0 ? 22 : 0, .val = (%s)_kd_cn }; })",
					call, e.cType(x.Ty), e.cType(*x.Ty.Elem)), nil
			}
			return call, nil
		}
	case "p9::clunk", "plan9::clunk", "clunk":
		if len(args) == 1 {
			if e.feat.needPlan9NS {
				return fmt.Sprintf("kd_p9_clunk((kd_fid_t)(%s))", args[0]), nil
			}
			return fmt.Sprintf("kd_plan9_clunk(%s)", args[0]), nil
		}
	case "memfs::new", "memfs::faulty":
		if x.Ty.Kind == ir.TypeAny {
			return "((void *)\"memfs:/\")", nil
		}
		return "((kd_str_t){ .ptr = (const uint8_t *)\"memfs:/\", .len = 7u })", nil
	case "memfs::reset":
		if e.feat.needPlan9NS {
			return "kd_memfs_reset()", nil
		}
		return "(void)0", nil
	case "plan9::sandbox_self", "cells::install_sandbox":
		if len(e.capTable) > 0 {
			return "kd_install_synthesized_sandbox(kd_cap_table, kd_cap_table_len)", nil
		}
		return "kd_install_synthesized_sandbox(NULL, 0)", nil
	case "str.len", "str::len":
		if len(args) == 1 {
			return fmt.Sprintf("((%s).len)", args[0]), nil
		}
	case "str.as_bytes", "str::as_bytes":
		if len(args) == 1 {
			return fmt.Sprintf("kd_str_as_bytes(%s)", args[0]), nil
		}
	case "str::eq", "str.eq":
		if len(args) == 2 {
			return fmt.Sprintf("kd_str_eq(%s, %s)", args[0], args[1]), nil
		}
	case "str::starts_with", "str.starts_with":
		if len(args) == 2 {
			return fmt.Sprintf("kd_str_starts_with(%s, %s)", args[0], args[1]), nil
		}
	case "str::contains", "str.contains":
		if len(args) == 2 {
			return fmt.Sprintf("kd_str_contains(%s, %s)", args[0], args[1]), nil
		}
	case "str::index_of", "str.index_of":
		if len(args) == 2 {
			return fmt.Sprintf("kd_str_index_of(%s, %s)", args[0], args[1]), nil
		}
	case "str::parse_i64", "str.parse_i64":
		if len(args) == 1 {
			return fmt.Sprintf("kd_str_parse_i64(%s)", args[0]), nil
		}
	case "str::slice", "str.slice":
		if len(args) == 3 {
			return fmt.Sprintf("kd_str_slice(%s, (size_t)(%s), (size_t)(%s))", args[0], args[1], args[2]), nil
		}
	case "str::split_line", "str.split_line":
		if len(args) == 2 {
			return fmt.Sprintf("kd_str_split_line(%s, (size_t)(%s))", args[0], args[1]), nil
		}
	case "str::from_bytes", "str.from_bytes":
		if len(args) == 1 {
			if x.Args[0].Type().Kind == ir.TypeArray {
				return fmt.Sprintf("((kd_str_t){ .ptr = (const uint8_t *)(%s), .len = sizeof(%s) })", args[0], args[0]), nil
			}
			return fmt.Sprintf("({ %s _kd_sb = (%s); kd_str_from_bytes((kd_slice_u8){ .ptr = (const uint8_t *)_kd_sb.ptr, .len = _kd_sb.len }); })",
				e.cType(x.Args[0].Type()), args[0]), nil
		}
	case "os::argc":
		if e.feat.needOSIO && len(args) == 0 {
			return "kd_os_argc()", nil
		}
	case "os::argv":
		if e.feat.needOSIO && len(args) == 1 {
			return fmt.Sprintf("kd_os_argv((size_t)(%s))", args[0]), nil
		}
	case "os::env":
		if e.feat.needOSIO && len(args) == 1 {
			return fmt.Sprintf("kd_os_env(%s)", args[0]), nil
		}
	case "os::exit":
		if e.feat.needOSIO && len(args) == 1 {
			return fmt.Sprintf("kd_os_exit((int32_t)(%s))", args[0]), nil
		}
	case "fs::exists":
		if e.feat.needOSIO && len(args) == 1 {
			return fmt.Sprintf("kd_fs_exists(%s)", args[0]), nil
		}
	case "fs::read_file":
		if e.feat.needOSIO && len(args) == 2 {
			arenaPtr := "&(" + args[0] + ")"
			if x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef {
				arenaPtr = "(" + args[0] + ")"
			}
			call := fmt.Sprintf("kd_fs_read_file(%s, %s)", arenaPtr, args[1])
			if x.Ty.Kind == ir.TypeResult && e.typeKey(x.Ty) != "res_slice_u8_i32" && x.Ty.Elem != nil {
				errCT := "int32_t"
				if x.Ty.ErrType != nil {
					errCT = e.cType(*x.Ty.ErrType)
				}
				elemPtr := "const uint8_t *"
				if x.Ty.Elem.Mutable {
					elemPtr = "uint8_t *"
				}
				return fmt.Sprintf("({ kd_res_slice_u8_i32 _kd_fr = %s; (%s){ .err = (%s)_kd_fr.err, .val = { .ptr = (%s)(uintptr_t)_kd_fr.val.ptr, .len = _kd_fr.val.len } }; })",
					call, e.cType(x.Ty), errCT, elemPtr), nil
			}
			return call, nil
		}
	case "fs::write_file", "fs::create_executable":
		if e.feat.needOSIO && len(args) == 2 {
			var call string
			executable := x.FuncName == "fs::create_executable"
			if x.Args[1].Type().Kind == ir.TypeArray {
				call = fmt.Sprintf("kd_fs_write_file(%s, (kd_slice_u8){ .ptr = (const uint8_t *)(%s), .len = sizeof(%s) }, %t)", args[0], args[1], args[1], executable)
			} else {
				call = fmt.Sprintf("({ %s _kd_fw = (%s); kd_fs_write_file(%s, (kd_slice_u8){ .ptr = (const uint8_t *)_kd_fw.ptr, .len = _kd_fw.len }, %t); })",
					e.cType(x.Args[1].Type()), args[1], args[0], executable)
			}
			if x.Ty.Kind == ir.TypeResult && e.typeKey(x.Ty) != "res_usize_i32" && x.Ty.Elem != nil {
				errCT := "int32_t"
				if x.Ty.ErrType != nil {
					errCT = e.cType(*x.Ty.ErrType)
				}
				return fmt.Sprintf("({ kd_res_usize_i32 _kd_fr = %s; (%s){ .err = (%s)_kd_fr.err, .val = (%s)_kd_fr.val }; })",
					call, e.cType(x.Ty), errCT, e.cType(*x.Ty.Elem)), nil
			}
			return call, nil
		}
	case "fs::open_append", "fs.open_append":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_fs_open_append(%s)", args[0])), nil
		}
	case "fs::open_rw", "fs.open_rw":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_fs_open_rw(%s)", args[0])), nil
		}
	case "fs::open_ro", "fs.open_ro":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_fs_open_ro(%s)", args[0])), nil
		}
	case "fs::pread", "fs.pread":
		if e.feat.needDurableFS && len(args) == 3 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_usize",
				e.emitIOBufCall("kd_fs_pread", []string{fmt.Sprintf("(int32_t)(%s)", args[0]), fmt.Sprintf("(uint64_t)(%s)", args[1])}, x.Args[2].Type(), args[2], true)), nil
		}
	case "fs::pwrite", "fs.pwrite":
		if e.feat.needDurableFS && len(args) == 3 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_usize",
				e.emitIOBufCall("kd_fs_pwrite", []string{fmt.Sprintf("(int32_t)(%s)", args[0]), fmt.Sprintf("(uint64_t)(%s)", args[1])}, x.Args[2].Type(), args[2], false)), nil
		}
	case "fs::append", "fs.append":
		if e.feat.needDurableFS && len(args) == 2 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_usize",
				e.emitIOBufCall("kd_fs_append", []string{fmt.Sprintf("(int32_t)(%s)", args[0])}, x.Args[1].Type(), args[1], false)), nil
		}
	case "fs::fsync", "fs.fsync":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVoid(x.Ty, fmt.Sprintf("kd_fs_fsync((int32_t)(%s))", args[0])), nil
		}
	case "fs::fsize", "fs.fsize":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_u64", fmt.Sprintf("kd_fs_fsize((int32_t)(%s))", args[0])), nil
		}
	case "fs::truncate", "fs.truncate":
		if e.feat.needDurableFS && len(args) == 2 {
			return e.wrapIOResVoid(x.Ty, fmt.Sprintf("kd_fs_truncate((int32_t)(%s), (uint64_t)(%s))", args[0], args[1])), nil
		}
	case "fs::rename", "fs.rename":
		if e.feat.needDurableFS && len(args) == 2 {
			return e.wrapIOResVoid(x.Ty, fmt.Sprintf("kd_fs_rename(%s, %s)", args[0], args[1])), nil
		}
	case "fs::sync_dir", "fs.sync_dir":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVoid(x.Ty, fmt.Sprintf("kd_fs_sync_dir(%s)", args[0])), nil
		}
	case "fs::mkdir_all", "fs.mkdir_all":
		if e.feat.needDurableFS && len(args) == 1 {
			return e.wrapIOResVoid(x.Ty, fmt.Sprintf("kd_fs_mkdir_all(%s)", args[0])), nil
		}
	case "fs::close", "fs.close":
		if e.feat.needDurableFS && len(args) == 1 {
			return fmt.Sprintf("kd_fs_close((int32_t)(%s))", args[0]), nil
		}
	case "net::listen", "net.listen":
		if e.feat.needNetIO && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_net_listen(%s)", args[0])), nil
		}
	case "net::local_port", "net.local_port":
		if e.feat.needNetIO && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_u16", fmt.Sprintf("kd_net_local_port((int32_t)(%s))", args[0])), nil
		}
	case "net::accept", "net.accept":
		if e.feat.needNetIO && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_net_accept((int32_t)(%s))", args[0])), nil
		}
	case "net::accept_timeout", "net.accept_timeout":
		if e.feat.needNetIO && len(args) == 2 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_net_accept_timeout((int32_t)(%s), (uint32_t)(%s))", args[0], args[1])), nil
		}
	case "net::dial", "net.dial":
		if e.feat.needNetIO && len(args) == 1 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_i32", fmt.Sprintf("kd_net_dial(%s)", args[0])), nil
		}
	case "net::read", "net.read":
		if e.feat.needNetIO && len(args) == 2 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_usize",
				e.emitIOBufCall("kd_net_read", []string{fmt.Sprintf("(int32_t)(%s)", args[0])}, x.Args[1].Type(), args[1], true)), nil
		}
	case "net::read_timeout", "net.read_timeout":
		if e.feat.needNetIO && len(args) == 3 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_usize",
				e.emitIOBufCall("kd_net_read_timeout", []string{fmt.Sprintf("(int32_t)(%s)", args[0])}, x.Args[1].Type(), args[1], true, fmt.Sprintf("(uint32_t)(%s)", args[2]))), nil
		}
	case "net::write", "net.write":
		if e.feat.needNetIO && len(args) == 2 {
			return e.wrapIOResVal(x.Ty, "kd_io_res_usize",
				e.emitIOBufCall("kd_net_write", []string{fmt.Sprintf("(int32_t)(%s)", args[0])}, x.Args[1].Type(), args[1], false)), nil
		}
	case "net::dial_timeout", "net::write_timeout", "net::shutdown", "net::peer_addr", "net::udp_bind",
		"net::udp_send_to", "net::udp_recv_from", "net::poll", "rand::fill",
		"net.dial_timeout", "net.write_timeout", "net.shutdown", "net.peer_addr", "net.udp_bind",
		"net.udp_send_to", "net.udp_recv_from", "net.poll", "rand.fill":
		return e.emitNetPrimitive(x, args), nil
	case "proc::run", "proc.run":
		if e.feat.needProcExec && len(args) == 6 {
			return e.emitProcRunCall(x, args), nil
		}
	case "net::close", "net.close":
		if e.feat.needNetIO && len(args) == 1 {
			return fmt.Sprintf("kd_net_close((int32_t)(%s))", args[0]), nil
		}
	case "io::read_stdin":
		if e.feat.needOSIO && len(args) == 1 {
			arenaPtr := "&(" + args[0] + ")"
			if x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef {
				arenaPtr = "(" + args[0] + ")"
			}
			call := fmt.Sprintf("kd_io_read_stdin(%s)", arenaPtr)
			if x.Ty.Kind == ir.TypeSlice && x.Ty.Mutable {
				return fmt.Sprintf("({ kd_slice_u8 _kd_si = %s; (%s){ .ptr = (uint8_t *)(uintptr_t)_kd_si.ptr, .len = _kd_si.len }; })",
					call, e.cType(x.Ty)), nil
			}
			return call, nil
		}
	case "clock::wall_ns":
		if e.feat.needOSIO && len(args) == 0 {
			if x.Ty.Kind == ir.TypeResult {
				return fmt.Sprintf("((%s){ .err = 0, .val = kd_clock_wall_ns() })", e.cType(x.Ty)), nil
			}
			return "kd_clock_wall_ns()", nil
		}
	case "rand::u64":
		if e.feat.needOSIO && len(args) == 0 {
			return "kd_rand_u64()", nil
		}
	case "atomic::load_i64":
		if e.feat.needAtomics && len(args) == 1 {
			return fmt.Sprintf("kd_atomic_load_i64((const int64_t *)(%s))", args[0]), nil
		}
	case "atomic::store_i64":
		if e.feat.needAtomics && len(args) == 2 {
			return fmt.Sprintf("kd_atomic_store_i64((int64_t *)(%s), (int64_t)(%s))", args[0], args[1]), nil
		}
	case "atomic::add_i64":
		if e.feat.needAtomics && len(args) == 2 {
			return fmt.Sprintf("kd_atomic_add_i64((int64_t *)(%s), (int64_t)(%s))", args[0], args[1]), nil
		}
	case "atomic::sub_i64":
		if e.feat.needAtomics && len(args) == 2 {
			return fmt.Sprintf("kd_atomic_sub_i64((int64_t *)(%s), (int64_t)(%s))", args[0], args[1]), nil
		}
	case "atomic::cas_i64":
		if e.feat.needAtomics && len(args) == 3 {
			return fmt.Sprintf("kd_atomic_cas_i64((int64_t *)(%s), (int64_t)(%s), (int64_t)(%s))", args[0], args[1], args[2]), nil
		}
	case "atomic::xchg_i64":
		if e.feat.needAtomics && len(args) == 2 {
			return fmt.Sprintf("kd_atomic_xchg_i64((int64_t *)(%s), (int64_t)(%s))", args[0], args[1]), nil
		}
	case "atomic::fence":
		if e.feat.needAtomics && len(args) == 0 {
			return "kd_atomic_fence()", nil
		}
	case "cancel::token":
		if e.feat.needAtomics && len(args) == 0 {
			return "kd_cancel_token()", nil
		}
	case "cancel::trigger":
		if e.feat.needAtomics && len(args) == 1 {
			return fmt.Sprintf("kd_cancel_trigger((uint64_t)(%s))", args[0]), nil
		}
	case "cancel::is_cancelled":
		if e.feat.needAtomics && len(args) == 1 {
			return fmt.Sprintf("kd_cancel_is_cancelled((uint64_t)(%s))", args[0]), nil
		}
	case "os::cpu_count", "par::cpu_count", "sys::cpu_count", "cpu::count":
		if e.feat.needAtomics && len(args) == 0 {
			return "kd_cpu_count()", nil
		}
	case "timeout", "time::timeout", "alt::timeout":
		if len(args) == 1 {
			return fmt.Sprintf("((kd_duration_t)(%s))", args[0]), nil
		}
	case "fs::mmap_ro":
		if e.feat.needMmap && len(args) == 1 {
			call := fmt.Sprintf("kd_fs_mmap_ro(%s)", args[0])
			if x.Ty.Kind == ir.TypeResult && e.typeKey(x.Ty) != "res_slice_u8_i32" && x.Ty.Elem != nil {
				errCT := "int32_t"
				if x.Ty.ErrType != nil {
					errCT = e.cType(*x.Ty.ErrType)
				}
				elemPtr := "const uint8_t *"
				if x.Ty.Elem.Mutable {
					elemPtr = "uint8_t *"
				}
				return fmt.Sprintf("({ kd_res_slice_u8_i32 _kd_mm = %s; (%s){ .err = (%s)_kd_mm.err, .val = { .ptr = (%s)(uintptr_t)_kd_mm.val.ptr, .len = _kd_mm.val.len } }; })",
					call, e.cType(x.Ty), errCT, elemPtr), nil
			}
			return call, nil
		}
	case "fs::munmap":
		if e.feat.needMmap && len(args) == 1 {
			return fmt.Sprintf("({ %s _kd_mv = (%s); kd_fs_munmap((kd_slice_u8){ .ptr = (const uint8_t *)_kd_mv.ptr, .len = _kd_mv.len }); })",
				e.cType(x.Args[0].Type()), args[0]), nil
		}
	case "mem::rss_bytes":
		if e.feat.needBudget && len(args) == 0 {
			return "kd_mem_rss_bytes()", nil
		}
	case "disk::set_write_budget":
		if e.feat.needBudget && len(args) == 1 {
			return fmt.Sprintf("kd_disk_set_write_budget((uint64_t)(%s))", args[0]), nil
		}
	case "disk::bytes_written":
		if e.feat.needBudget && len(args) == 0 {
			return "kd_disk_bytes_written()", nil
		}
	case "money_mul_bps", "money::mul_bps", "Money.mul_bps":
		if len(args) == 2 {
			return fmt.Sprintf("kd_money_mul_bps((kd_money_t)(%s), (int64_t)(%s))", args[0], args[1]), nil
		}
	case "is_some", "opt::is_some":
		if len(args) == 1 {
			return e.emitOptIsSome(x.Args[0].Type(), args[0]), nil
		}
	case "is_none", "opt::is_none":
		if len(args) == 1 {
			return fmt.Sprintf("(!(%s))", e.emitOptIsSome(x.Args[0].Type(), args[0])), nil
		}
	case "unwrap_or", "opt::unwrap_or":
		if len(args) == 2 {
			return e.emitOptUnwrapOr(x.Args[0].Type(), args[0], args[1]), nil
		}
	case "some":
		if len(args) == 1 {
			if isNicheOptional(x.Ty) || x.Ty.Kind != ir.TypeOptional {
				return args[0], nil
			}
			return fmt.Sprintf("((%s){ .has_val = true, .val = %s })", e.cType(x.Ty), args[0]), nil
		}
	case "none", "opt::none":
		return e.zeroValue(x.Ty), nil
	case "wire::read_u16le":
		return fmt.Sprintf("kd_load_u16le((%s).ptr)", args[0]), nil
	case "wire::read_u32le":
		return fmt.Sprintf("kd_load_u32le((%s).ptr)", args[0]), nil
	case "wire::read_u64le":
		return fmt.Sprintf("kd_load_u64le((%s).ptr)", args[0]), nil
	case "wire::read_i32le":
		return fmt.Sprintf("kd_load_i32le((%s).ptr)", args[0]), nil
	case "wire::read_u16be":
		return fmt.Sprintf("kd_load_u16be((%s).ptr)", args[0]), nil
	case "wire::read_u32be":
		return fmt.Sprintf("kd_load_u32be((%s).ptr)", args[0]), nil
	case "wire::read_u64be":
		return fmt.Sprintf("kd_load_u64be((%s).ptr)", args[0]), nil
	case "assert":
		if len(args) >= 1 {
			return fmt.Sprintf("((%s) ? (void)0 : kd_trap(1))", args[0]), nil
		}
	case "panic", "trap":
		return "kd_trap(1)", nil
	case "arena::alloc", "Arena.alloc", "&mut Arena.alloc", "Arena.buf", "&mut Arena.buf":
		arenaPtr := "&(" + args[0] + ")"
		if len(x.Args) > 0 && (x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef) {
			arenaPtr = "(" + args[0] + ")"
		}
		align := "16u"
		if len(args) >= 3 {
			align = "(size_t)(" + args[2] + ")"
		}
		if x.Ty.Kind == ir.TypeSlice {
			return fmt.Sprintf("({ size_t _kd_an = (size_t)(%s); (%s){ .ptr = kd_arena_alloc(%s, _kd_an, %s), .len = _kd_an }; })",
				args[1], e.cType(x.Ty), arenaPtr, align), nil
		}
		return fmt.Sprintf("kd_arena_alloc(%s, (size_t)(%s), %s)", arenaPtr, args[1], align), nil
	case "arena::alloc_zeroed", "Arena.alloc_zeroed", "&mut Arena.alloc_zeroed":
		arenaPtr := "&(" + args[0] + ")"
		if len(x.Args) > 0 && (x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef) {
			arenaPtr = "(" + args[0] + ")"
		}
		align := "16u"
		if len(args) >= 3 {
			align = "(size_t)(" + args[2] + ")"
		}
		if x.Ty.Kind == ir.TypeSlice {
			return fmt.Sprintf("({ size_t _kd_an = (size_t)(%s); (%s){ .ptr = kd_arena_alloc_zeroed(%s, _kd_an, %s), .len = _kd_an }; })",
				args[1], e.cType(x.Ty), arenaPtr, align), nil
		}
		return fmt.Sprintf("kd_arena_alloc_zeroed(%s, (size_t)(%s), %s)", arenaPtr, args[1], align), nil
	case "arena::alloc_bytes", "Arena.alloc_bytes", "&mut Arena.alloc_bytes":
		if len(args) == 2 {
			arenaPtr := "&(" + args[0] + ")"
			if x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef {
				arenaPtr = "(" + args[0] + ")"
			}
			return fmt.Sprintf("kd_arena_alloc_bytes(%s, (size_t)(%s))", arenaPtr, args[1]), nil
		}
	case "arena::remaining", "Arena.remaining", "&mut Arena.remaining":
		if len(args) == 1 {
			arenaPtr := "&(" + args[0] + ")"
			if x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef {
				arenaPtr = "(" + args[0] + ")"
			}
			return fmt.Sprintf("kd_arena_remaining(%s)", arenaPtr), nil
		}
	case "arena::reset", "Arena.reset", "&mut Arena.reset":
		if len(args) == 1 {
			arenaPtr := "&(" + args[0] + ")"
			if x.Args[0].Type().Kind == ir.TypePtr || x.Args[0].Type().Kind == ir.TypeRef {
				arenaPtr = "(" + args[0] + ")"
			}
			return fmt.Sprintf("kd_arena_reset(%s)", arenaPtr), nil
		}
	case "chan::close":
		if len(args) == 1 && x.Args[0].Type().Kind == ir.TypeChan {
			return fmt.Sprintf("kd_%s_close(%s)", e.typeKey(x.Args[0].Type()), args[0]), nil
		}
	case "chan::try_send":
		if len(args) == 2 && x.Args[0].Type().Kind == ir.TypeChan {
			return fmt.Sprintf("kd_%s_try_send(%s, %s)", e.typeKey(x.Args[0].Type()), args[0], args[1]), nil
		}
	}
	if len(args) >= 1 && x.Args[0].Type().Kind == ir.TypeOptional {
		switch {
		case strings.HasSuffix(x.FuncName, ".is_some"):
			return e.emitOptIsSome(x.Args[0].Type(), args[0]), nil
		case strings.HasSuffix(x.FuncName, ".is_none"):
			return fmt.Sprintf("(!(%s))", e.emitOptIsSome(x.Args[0].Type(), args[0])), nil
		case strings.HasSuffix(x.FuncName, ".unwrap_or") && len(args) == 2:
			return e.emitOptUnwrapOr(x.Args[0].Type(), args[0], args[1]), nil
		}
	}
	if len(args) >= 1 && x.Args[0].Type().Kind == ir.TypeChan {
		pfx := "kd_" + e.typeKey(x.Args[0].Type())
		if strings.HasSuffix(x.FuncName, ".close") {
			return fmt.Sprintf("%s_close(%s)", pfx, args[0]), nil
		}
		if strings.HasSuffix(x.FuncName, ".try_send") && len(args) == 2 {
			return fmt.Sprintf("%s_try_send(%s, %s)", pfx, args[0], args[1]), nil
		}
	}

	if op := mathcall.Builtin(x); op != "" && e.funcsByNam[x.FuncName] == nil && e.externsByNam[x.FuncName] == nil {
		return e.scalarMath(op, x.Ty, args)
	}
	if x.IsExtern {
		cname := sanitizeCIdent(x.FuncName)
		if ex, ok := e.externsByNam[x.FuncName]; ok {
			if ex.ImportName != "" {
				cname = sanitizeCIdent(ex.ImportName)
			}
			for i := 0; i < len(args) && i < len(ex.Params); i++ {
				args[i] = e.coerceToType(ex.Params[i].Type, x.Args[i].Type(), args[i])
			}
		}
		return fmt.Sprintf("%s(%s)", cname, strings.Join(args, ", ")), nil
	}

	if fn, ok := e.funcsByNam[x.FuncName]; ok {
		for i := 0; i < len(args) && i < len(fn.Params); i++ {
			args[i] = e.coerceToType(fn.Params[i].Type, x.Args[i].Type(), args[i])
		}
	}
	if cname, ok := e.funcCNames[x.FuncName]; ok {
		call := fmt.Sprintf("%s(%s)", cname, strings.Join(args, ", "))
		if x.Ty.Kind == ir.TypeArray {
			call += ".items"
		}
		return call, nil
	}
	// Built-in zero-alloc elementary math fallbacks when not explicitly defined as an ir.Func.
	if mathExpr, ok := emitMathHelperCall(x.FuncName, x.Ty, args); ok {
		return mathExpr, nil
	}
	cname := sanitizeCIdent(strings.ReplaceAll(x.FuncName, "::", "_"))
	return fmt.Sprintf("%s(%s)", cname, strings.Join(args, ", ")), nil
}

func (e *emitter) emitOptIsSome(optTy ir.Type, arg string) string {
	if isNicheOptional(optTy) && optTy.Elem != nil {
		switch optTy.Elem.Kind {
		case ir.TypeFid:
			return fmt.Sprintf("((%s) != KD_FID_NONE)", arg)
		case ir.TypeIdx:
			return fmt.Sprintf("((%s) != KD_IDX_NONE)", arg)
		case ir.TypeSlice:
			return fmt.Sprintf("((%s).ptr != NULL)", arg)
		default:
			return fmt.Sprintf("((%s) != NULL)", arg)
		}
	}
	return fmt.Sprintf("((%s).has_val)", arg)
}

func (e *emitter) emitOptUnwrapOr(optTy ir.Type, arg, fallback string) string {
	ct := e.cType(optTy)
	if isNicheOptional(optTy) && optTy.Elem != nil {
		switch optTy.Elem.Kind {
		case ir.TypeFid:
			return fmt.Sprintf("({ %s _kd_o = (%s); _kd_o != KD_FID_NONE ? _kd_o : (%s); })", ct, arg, fallback)
		case ir.TypeIdx:
			return fmt.Sprintf("({ %s _kd_o = (%s); _kd_o != KD_IDX_NONE ? _kd_o : (%s); })", ct, arg, fallback)
		case ir.TypeSlice:
			return fmt.Sprintf("({ %s _kd_o = (%s); _kd_o.ptr != NULL ? _kd_o : (%s); })", ct, arg, fallback)
		default:
			return fmt.Sprintf("({ %s _kd_o = (%s); _kd_o != NULL ? _kd_o : (%s); })", ct, arg, fallback)
		}
	}
	return fmt.Sprintf("({ %s _kd_o = (%s); _kd_o.has_val ? _kd_o.val : (%s); })", ct, arg, fallback)
}

func (e *emitter) scalarMath(op string, ty ir.Type, args []string) (string, error) {
	if e.freestanding && ty.IsFloat() {
		return "", fmt.Errorf("emit/c23: freestanding profile does not support math.%s, use hosted C23", op)
	}
	if op == "min" || op == "max" {
		// Evaluate each argument once. Unlike fmin/fmax, Kuda propagates
		// NaNs and distinguishes the sign of equal zero operands.
		cmp := "<"
		if op == "max" {
			cmp = ">"
		}
		test := "_a " + cmp + " _b"
		if ty.IsFloat() {
			sign := "signbit(_a)"
			if op == "max" {
				sign = "signbit(_b)"
			}
			test += " || _a != _a || (_a == _b && " + sign + ")"
		}
		return fmt.Sprintf("({ %s _a = (%s); %s _b = (%s); (%s) ? _a : _b; })",
			e.cType(ty), args[0], e.cType(ty), args[1], test), nil
	}
	if op == "sqrt" {
		return strictArithmetic(ty, op, args[0], ""), nil
	}
	if op == "abs" {
		op = "fabs"
	}
	if ty.Kind == ir.TypeF32 {
		op += "f"
	}
	for i, arg := range args {
		args[i] = fmt.Sprintf("(%s)(%s)", e.cType(ty), arg)
	}
	return op + "(" + strings.Join(args, ", ") + ")", nil
}

func emitMathHelperCall(name string, ty ir.Type, args []string) (string, bool) {
	if len(args) != 1 {
		return "", false
	}
	isF32 := ty.Kind == ir.TypeF32 || strings.HasSuffix(name, "_f32")
	switch name {
	case "exp", "math::exp", "__kd_ad_exp", "__kd_ad_exp_f64", "__kd_ad_exp_f32":
		if isF32 {
			return fmt.Sprintf("expf((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("exp((double)(%s))", args[0]), true
	case "log", "math::log", "__kd_ad_log", "__kd_ad_log_f64", "__kd_ad_log_f32":
		if isF32 {
			return fmt.Sprintf("logf((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("log((double)(%s))", args[0]), true
	case "__kd_ad_sin", "__kd_ad_sin_f64", "__kd_ad_sin_f32":
		if isF32 {
			return fmt.Sprintf("sinf((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("sin((double)(%s))", args[0]), true
	case "__kd_ad_cos", "__kd_ad_cos_f64", "__kd_ad_cos_f32":
		if isF32 {
			return fmt.Sprintf("cosf((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("cos((double)(%s))", args[0]), true
	case "__kd_ad_sqrt", "__kd_ad_sqrt_f64", "__kd_ad_sqrt_f32":
		if isF32 {
			return fmt.Sprintf("sqrtf((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("sqrt((double)(%s))", args[0]), true
	case "tanh", "math::tanh", "__kd_ad_tanh", "__kd_ad_tanh_f64", "__kd_ad_tanh_f32":
		if isF32 {
			return fmt.Sprintf("tanhf((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("tanh((double)(%s))", args[0]), true
	case "relu", "math::relu", "__kd_ad_relu", "__kd_ad_relu_f64", "__kd_ad_relu_f32":
		if isF32 {
			return fmt.Sprintf("kd_relu_f32((float)(%s))", args[0]), true
		}
		return fmt.Sprintf("kd_relu_f64((double)(%s))", args[0]), true
	default:
		return "", false
	}
}

func (e *emitter) emitLogCall(prefix string, argExprs []ir.Expr, args []string) string {
	return fmt.Sprintf("({ kd_write_fd(2, (const uint8_t *)%s, %du); %s; })",
		escapeCString(prefix), len(prefix), e.emitPrintCall(2, true, argExprs, args))
}

func (e *emitter) emitPrintCall(fd int, nl bool, argExprs []ir.Expr, args []string) string {
	if len(args) == 0 {
		if nl {
			return fmt.Sprintf("kd_write_fd(%d, (const uint8_t *)\"\\n\", 1u)", fd)
		}
		return "(void)0"
	}
	if len(args) == 1 {
		return emitSinglePrint(fd, nl, argExprs[0].Type(), args[0])
	}
	if cs, ok := argExprs[0].(*ir.ConstStr); ok && strings.Contains(cs.Val, "{}") {
		return emitFmtPrintCall(fd, nl, cs.Val, argExprs[1:], args[1:])
	}
	var stmts []string
	for i := range args {
		if i > 0 {
			stmts = append(stmts, fmt.Sprintf("kd_write_fd(%d, (const uint8_t *)\" \", 1u)", fd))
		}
		stmts = append(stmts, emitSinglePrint(fd, i == len(args)-1 && nl, argExprs[i].Type(), args[i]))
	}
	return "({ " + strings.Join(stmts, "; ") + "; })"
}

func emitFmtPrintCall(fd int, nl bool, fmtStr string, argExprs []ir.Expr, args []string) string {
	var stmts []string
	var lit strings.Builder
	flushLit := func() {
		if lit.Len() == 0 {
			return
		}
		s := lit.String()
		lit.Reset()
		stmts = append(stmts, fmt.Sprintf("kd_write_fd(%d, (const uint8_t *)%s, %du)", fd, escapeCString(s), len(s)))
	}

	argIdx := 0
	for i := 0; i < len(fmtStr); {
		if i+1 < len(fmtStr) && fmtStr[i] == '{' && fmtStr[i+1] == '}' && argIdx < len(args) {
			flushLit()
			stmts = append(stmts, emitSinglePrint(fd, false, argExprs[argIdx].Type(), args[argIdx]))
			argIdx++
			i += 2
			continue
		}
		if i+1 < len(fmtStr) && fmtStr[i] == '{' && fmtStr[i+1] == '{' {
			lit.WriteByte('{')
			i += 2
			continue
		}
		if i+1 < len(fmtStr) && fmtStr[i] == '}' && fmtStr[i+1] == '}' {
			lit.WriteByte('}')
			i += 2
			continue
		}
		lit.WriteByte(fmtStr[i])
		i++
	}
	for ; argIdx < len(args); argIdx++ {
		lit.WriteByte(' ')
		flushLit()
		stmts = append(stmts, emitSinglePrint(fd, false, argExprs[argIdx].Type(), args[argIdx]))
	}
	if nl {
		lit.WriteByte('\n')
	}
	flushLit()
	if len(stmts) == 0 {
		return "(void)0"
	}
	return "({ " + strings.Join(stmts, "; ") + "; })"
}

func emitSinglePrint(fd int, nl bool, ty ir.Type, arg string) string {
	nlStr := "false"
	if nl {
		nlStr = "true"
	}
	switch {
	case ty.Kind == ir.TypeStr:
		if fd == 1 && nl {
			return fmt.Sprintf("kd_println_str(%s)", arg)
		}
		if fd == 2 && nl {
			return fmt.Sprintf("kd_eprintln_str(%s)", arg)
		}
		if fd == 1 {
			return fmt.Sprintf("kd_print_str(%s)", arg)
		}
		return fmt.Sprintf("kd_write_fd(%d, (%s).ptr, (%s).len)", fd, arg, arg)
	case ty.Kind == ir.TypeSlice && ty.Elem != nil && ty.Elem.Kind == ir.TypeU8:
		if nl {
			return fmt.Sprintf("({ kd_slice_u8 _s = (%s); kd_write_fd(%d, _s.ptr, _s.len); const uint8_t _nl = '\\n'; kd_write_fd(%d, &_nl, 1u); })", arg, fd, fd)
		}
		return fmt.Sprintf("kd_write_fd(%d, (%s).ptr, (%s).len)", fd, arg, arg)
	case ty.Kind == ir.TypeBool:
		return fmt.Sprintf("kd_print_bool_fd(%d, (bool)(%s), %s)", fd, arg, nlStr)
	case ty.IsFloat():
		return fmt.Sprintf("kd_print_f64_fd(%d, (double)(%s), %s)", fd, arg, nlStr)
	case ty.IsSigned():
		return fmt.Sprintf("kd_print_i64_fd(%d, (int64_t)(%s), %s)", fd, arg, nlStr)
	default:
		return fmt.Sprintf("kd_print_u64_fd(%d, (uint64_t)(%s), %s)", fd, arg, nlStr)
	}
}

func (e *emitter) wrapBigEndian(expr string, t ir.Type) string {
	switch t.Kind {
	case ir.TypeU16BE:
		return fmt.Sprintf("kd_bswap16((uint16_t)(%s))", expr)
	case ir.TypeI16BE:
		return fmt.Sprintf("((int16_t)kd_bswap16((uint16_t)(%s)))", expr)
	case ir.TypeU32BE:
		return fmt.Sprintf("kd_bswap32((uint32_t)(%s))", expr)
	case ir.TypeI32BE:
		return fmt.Sprintf("((int32_t)kd_bswap32((uint32_t)(%s)))", expr)
	case ir.TypeU64BE:
		return fmt.Sprintf("kd_bswap64((uint64_t)(%s))", expr)
	case ir.TypeI64BE:
		return fmt.Sprintf("((int64_t)kd_bswap64((uint64_t)(%s)))", expr)
	default:
		return expr
	}
}

func unsignedTwin(t ir.Type) string {
	switch t.EffectiveKind() {
	case ir.TypeI8:
		return "uint8_t"
	case ir.TypeI16:
		return "uint16_t"
	case ir.TypeI32:
		return "uint32_t"
	case ir.TypeIsize:
		return "size_t"
	default:
		return "uint64_t"
	}
}

func memLoadFunc(k ir.TypeKind) string {
	switch k {
	case ir.TypeU16, ir.TypeU16LE:
		return "kd_load_u16le"
	case ir.TypeU32, ir.TypeU32LE:
		return "kd_load_u32le"
	case ir.TypeU64, ir.TypeU64LE, ir.TypeBytes:
		return "kd_load_u64le"
	case ir.TypeU128:
		return "kd_load_u128le"
	case ir.TypeI128:
		return "kd_load_i128le"
	case ir.TypeI16, ir.TypeI16LE:
		return "kd_load_i16le"
	case ir.TypeI32, ir.TypeI32LE:
		return "kd_load_i32le"
	case ir.TypeI64, ir.TypeI64LE, ir.TypeDuration, ir.TypeMoney:
		return "kd_load_i64le"
	case ir.TypeU16BE:
		return "kd_load_u16be"
	case ir.TypeU32BE:
		return "kd_load_u32be"
	case ir.TypeU64BE:
		return "kd_load_u64be"
	case ir.TypeI16BE:
		return "kd_load_i16be"
	case ir.TypeI32BE:
		return "kd_load_i32be"
	case ir.TypeI64BE:
		return "kd_load_i64be"
	case ir.TypeF32:
		return "kd_load_f32"
	case ir.TypeF64:
		return "kd_load_f64"
	default:
		return ""
	}
}

func memStoreFunc(k ir.TypeKind) string {
	switch k {
	case ir.TypeU16, ir.TypeU16LE:
		return "kd_store_u16le"
	case ir.TypeU32, ir.TypeU32LE:
		return "kd_store_u32le"
	case ir.TypeU64, ir.TypeU64LE, ir.TypeBytes:
		return "kd_store_u64le"
	case ir.TypeU128:
		return "kd_store_u128le"
	case ir.TypeI128:
		return "kd_store_i128le"
	case ir.TypeI16, ir.TypeI16LE:
		return "kd_store_i16le"
	case ir.TypeI32, ir.TypeI32LE:
		return "kd_store_i32le"
	case ir.TypeI64, ir.TypeI64LE, ir.TypeDuration, ir.TypeMoney:
		return "kd_store_i64le"
	case ir.TypeU16BE:
		return "kd_store_u16be"
	case ir.TypeU32BE:
		return "kd_store_u32be"
	case ir.TypeU64BE:
		return "kd_store_u64be"
	case ir.TypeI16BE:
		return "kd_store_i16be"
	case ir.TypeI32BE:
		return "kd_store_i32be"
	case ir.TypeI64BE:
		return "kd_store_i64be"
	case ir.TypeF32:
		return "kd_store_f32"
	case ir.TypeF64:
		return "kd_store_f64"
	default:
		return ""
	}
}

func formatCFloat(v float64, is32 bool) string {
	if math.IsNaN(v) {
		if is32 {
			return "((float)NAN)"
		}
		return "((double)NAN)"
	}
	if math.IsInf(v, 1) {
		if is32 {
			return "((float)INFINITY)"
		}
		return "((double)INFINITY)"
	}
	if math.IsInf(v, -1) {
		if is32 {
			return "(-(float)INFINITY)"
		}
		return "(-(double)INFINITY)"
	}
	s := strconv.FormatFloat(v, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	if is32 {
		return s + "f"
	}
	return s
}

func isVoidBuiltinCall(ex ir.Expr) bool {
	if s, ok := ex.(*ir.SimdOp); ok {
		return s.Op == "store"
	}
	c, ok := ex.(*ir.Call)
	if !ok {
		return false
	}
	switch c.FuncName {
	case "print", "println", "eprint", "eprintln",
		"fmt::print", "fmt::println", "fmt::eprint", "fmt::eprintln",
		"log::debug", "log::info", "log::warn", "log::error",
		"io::println", "io::eprintln", "io::write_stdout",
		"p9::clunk", "plan9::clunk", "clunk", "memfs::reset",
		"os::exit", "atomic::store_i64", "atomic::fence", "cancel::trigger",
		"fs::munmap", "disk::set_write_budget", "assert", "panic", "trap",
		"arena::reset", "Arena.reset", "&mut Arena.reset",
		"chan::close", "bench::ResetTimer", "bench::StopTimer", "bench::Consume":
		return true
	default:
		return strings.HasSuffix(c.FuncName, ".close")
	}
}

func formatByteInitList(data []byte) string {
	if len(data) == 0 {
		return "{0}"
	}
	var b strings.Builder
	b.WriteString("{ ")
	for i, v := range data {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "0x%02x", v)
	}
	b.WriteString(" }")
	return b.String()
}

func vec4FieldIndex(name string) (int, bool) {
	switch name {
	case "x", "r":
		return 0, true
	case "y", "g":
		return 1, true
	case "z", "b":
		return 2, true
	case "w", "a":
		return 3, true
	default:
		return 0, false
	}
}

func vec4Swizzle(base, swiz string) (string, bool) {
	if len(swiz) != 4 {
		return "", false
	}
	var lanes [4]int
	for i := 0; i < 4; i++ {
		idx, ok := vec4FieldIndex(swiz[i : i+1])
		if !ok {
			return "", false
		}
		lanes[i] = idx
	}
	return fmt.Sprintf("({ kd_vec4f _v = (%s); (kd_vec4f){ _v[%d], _v[%d], _v[%d], _v[%d] }; })",
		base, lanes[0], lanes[1], lanes[2], lanes[3]), true
}

func strictArithmetic(t ir.Type, op, left, right string) string {
	ty, bits, nan, root := "double", "uint64_t", "0xfff8000000000000ULL", "sqrt"
	if t.Kind == ir.TypeF32 {
		ty, bits, nan, root = "float", "uint32_t", "0xffc00000U", "sqrtf"
	}
	invalid := fmt.Sprintf("((union { %s u; %s f; }){.u=%s}).f", bits, ty, nan)
	if op == "sqrt" {
		return fmt.Sprintf("({ %s kd_nan_x=(%s); kd_nan_x<0 ? %s : %s(kd_nan_x); })", ty, left, invalid, root)
	}
	return fmt.Sprintf("KD_IEEE_BINARY(%s, (%s), %s, (%s), %s)", ty, left, op, right, invalid)
}

func (e *emitter) emitTraceAppendHelper(b *strings.Builder) {
	b.WriteString("static inline void kd_trace_append(kd_ErrorTrace *tr, const uint8_t *msg, uint16_t len) {\n")
	b.WriteString("    uint32_t need = (uint32_t)len + 2u;\n")
	b.WriteString("    if ((uint64_t)tr->used + need > (uint64_t)tr->bytes.len) {\n")
	b.WriteString("        tr->truncated = true;\n")
	b.WriteString("        return;\n")
	b.WriteString("    }\n")
	b.WriteString("    tr->bytes.ptr[tr->used] = (uint8_t)(len & 0xffu);\n")
	b.WriteString("    tr->bytes.ptr[tr->used + 1u] = (uint8_t)((len >> 8) & 0xffu);\n")
	b.WriteString("    for (uint16_t i = 0; i < len; i++) {\n")
	b.WriteString("        tr->bytes.ptr[tr->used + 2u + i] = msg[i];\n")
	b.WriteString("    }\n")
	b.WriteString("    tr->used += need;\n")
	b.WriteString("}\n")
}

func traceCStrLit(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			b.WriteString("\\\\")
		case '"':
			b.WriteString("\\\"")
		case '\n':
			b.WriteString("\\n")
		case '\r':
			b.WriteString("\\r")
		case '\t':
			b.WriteString("\\t")
		default:
			if c < 32 || c > 126 {
				fmt.Fprintf(&b, "\\%03o", c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
