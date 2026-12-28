package frontend

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// CheckOption configures semantic checking.
type CheckOption func(*checkConfig)

type checkConfig struct {
	ptrSize uint32
}

// WithPtrSize sets the pointer width (4 for wasm32, 8 for 64-bit native).
func WithPtrSize(bytes uint32) CheckOption {
	return func(c *checkConfig) {
		if bytes == 4 || bytes == 8 {
			c.ptrSize = bytes
		}
	}
}

// CheckedFile holds the type-checked, layout-verified, and capability-inferred
// semantic tables produced by Check(file).
type CheckedFile struct {
	File             *File
	PtrSize          uint32
	Aliases          map[string]ir.Type
	Structs          map[string]*ir.StructDef
	Enums            map[string]*ir.EnumDef
	ErrorSets        map[string]*ir.ErrorSetDef
	Caps             map[string]*ir.CapDecl
	Consts           map[string]*ir.ConstDef
	Globals          map[string]*ir.Global
	Externs          map[string]*ir.ExternDecl
	FnSigs           map[string]*FnSig
	ExprTypes        map[Expr]ir.Type
	StructOrder      []*ir.StructDef
	EnumOrder        []*ir.EnumDef
	ErrorSetOrder    []*ir.ErrorSetDef
	CapOrder         []*ir.CapDecl
	ConstOrder       []*ir.ConstDef
	GlobalOrder      []*ir.Global
	ExternOrder      []*ir.ExternDecl
	MonoFuncs        []*FnDecl
	CallTargets      map[*CallExpr]string
	StructLitTypes   map[*StructLitExpr]string
	EnumStructLits   map[*StructLitExpr]*EnumStructLitInfo
	EnumLitTypes     map[*ScopedIdentExpr]string
	DotEnumTypes     map[*DotEnumExpr]string
	MatchEnumTypes   map[*MatchExpr]string
	InterpCalls      map[*CallExpr]InterpCallInfo
	ResolvedTypeRefs map[*TypeRef]ir.Type
	Contracts        map[string]*FnContracts
	Budgets          map[string]*FnBudget
	FSMs             map[string]*FSMSpec
	Methods          map[string]*MethodInfo
	recvTemplates    map[*FnDecl]bool
	FnMethodNames    map[*FnDecl]string
	MethodCalls      map[*CallExpr]MethodCallInfo
	iterationViews   map[*ForStmt]*CallExpr
	Closures         map[*LambdaExpr]*ClosureInfo
	ClosureCalls     map[*CallExpr]*ClosureInfo
	IterPipelines    map[*CallExpr]*iterPipelineInfo
	IterPending      map[Expr]*iterPipelineInfo
	CapIfaces        *capIfaceEnv
	CapOpenerCalls   map[*CallExpr]uint32
	CapDelegateCalls map[*CallExpr]uint32
	CapInvokeCalls   map[*CallExpr]capInvokeInfo
	CapRevokeCalls   map[*CallExpr]bool
	CapClunkCalls    map[*CallExpr]bool
	Phase15OrigFile  *File
	WireBitLayouts   map[string]*WireBitLayout
	UnitEnv          *UnitEnv
	ConstGenericEnv  *ConstGenericEnv
	ErrorUnionInfo   *ErrorUnionInfo
	TraitEnv         *TraitEnv
}

// EnumStructLitInfo records a resolved named-payload enum variant constructor
// written with struct-literal syntax `Enum.Variant.{field: value, ...}`.
type EnumStructLitInfo struct {
	EnumName string
	Variant  string
	Tag      int64
	Fields   []string // declared PayloadFields order
	Ty       ir.Type
}

// MethodInfo describes a resolved inherent receiver method (`fn (self: &T) m(...)`).
type MethodInfo struct {
	FnName    string
	SelfTy    ir.Type
	Sig       *FnSig
	viewField string
}

// MethodCallInfo records the mangled callee and auto-borrow/deref mode for a method call.
type MethodCallInfo struct {
	Target   string
	SelfMode string // "as_is", "addr", "addr_mut", "deref"
	SelfTy   ir.Type
}

// FnSig stores resolved signature metadata, target mask, assert facts, and
// declared/inferred Plan 9 capability rows for a function or verify block.
type FnSig struct {
	stepKey     string
	taskBudget  *ir.TaskBudget
	spec        *ir.Specialization
	Name        string
	ExportName  string
	Pub         bool
	Targets     ir.Target
	Params      []ir.Local
	Ret         ir.Type
	Uses        []ir.UsesRow
	AssertFacts []ir.AssertFact
	Attrs       []string
	IsExtern    bool
	IsTest      bool
	IsVerify    bool
	Pos         ir.Pos
	EndPos      ir.Pos
	DirectCaps  []ir.UsesRow
	Callees     []string
}

// Check runs full static semantic analysis on file:
//   - Type resolution & checking (including physical units Duration/Bytes/Money)
//   - @wire(size=N) / @repr(c) exact field offset & alignment verification
//   - Exhaustive enum match checking
//   - Plan 9 `uses /path:mode` capability checking + private `fn` inference
//   - 3-rule zero-GC memory safety: second-class views, lexical `arena` escape,
//     linear `Fid` consumption/use-after-move, and call-site `&mut` exclusivity
func Check(file *File, opts ...CheckOption) (*CheckedFile, []diag.Diagnostic) {
	cfg := checkConfig{ptrSize: 8}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	file = desugarDotScopes(file)
	dotOrigFile := file
	feats := detectPhase15Features(dotOrigFile)
	var preDiags []diag.Diagnostic
	var traitEnv *TraitEnv
	var traits *traitMono
	var wireLayouts map[string]*WireBitLayout
	var unitEnv *UnitEnv
	var constGenEnv *ConstGenericEnv
	var errUnionInfo *ErrorUnionInfo

	// Run Phase 15 static analyses against the dot-desugared AST before trait monomorphization
	// rewrites declarations or drops Traits/Impls.
	if feats.hasTraits {
		var tdiags []diag.Diagnostic
		traitEnv, tdiags = CheckAndResolveTraits(dotOrigFile)
		preDiags = append(preDiags, tdiags...)
		if len(tdiags) == 0 {
			monoFile, work, mdiags := prepareTraits(dotOrigFile, traitEnv)
			preDiags = append(preDiags, mdiags...)
			if len(mdiags) == 0 && monoFile != nil {
				file = monoFile
				traits = work
			}
		}
	}
	if feats.hasLinear {
		preDiags = append(preDiags, CheckLinearAndCancelSafety(dotOrigFile)...)
	}
	if feats.hasErrUnion {
		var ediags []diag.Diagnostic
		errUnionInfo, ediags = CheckErrorUnions(dotOrigFile)
		preDiags = append(preDiags, ediags...)
	}
	if feats.hasUnsafe {
		preDiags = append(preDiags, CheckUnsafeLattice(dotOrigFile)...)
	}
	if feats.hasConstGenerics {
		var cdiags []diag.Diagnostic
		constGenEnv, cdiags = CheckConstGenerics(dotOrigFile)
		preDiags = append(preDiags, cdiags...)
	}
	if feats.hasUnits {
		var udiags []diag.Diagnostic
		unitEnv, udiags = CheckUnitDimensions(dotOrigFile)
		preDiags = append(preDiags, udiags...)
	}
	if feats.hasWireBits {
		var wdiags []diag.Diagnostic
		wireLayouts, wdiags = CheckWireBitfields(dotOrigFile)
		preDiags = append(preDiags, wdiags...)
	}
	if hasSOADecls(file) {
		var sdiags []diag.Diagnostic
		file, sdiags = desugarSOA(file)
		preDiags = append(preDiags, sdiags...)
	}

	c := &checker{
		cf: &CheckedFile{
			File:             file,
			PtrSize:          cfg.ptrSize,
			Aliases:          make(map[string]ir.Type),
			Structs:          make(map[string]*ir.StructDef),
			Enums:            make(map[string]*ir.EnumDef),
			ErrorSets:        make(map[string]*ir.ErrorSetDef),
			Caps:             make(map[string]*ir.CapDecl),
			Consts:           make(map[string]*ir.ConstDef),
			Globals:          make(map[string]*ir.Global),
			Externs:          make(map[string]*ir.ExternDecl),
			FnSigs:           make(map[string]*FnSig),
			ExprTypes:        make(map[Expr]ir.Type),
			CallTargets:      make(map[*CallExpr]string),
			StructLitTypes:   make(map[*StructLitExpr]string),
			EnumStructLits:   make(map[*StructLitExpr]*EnumStructLitInfo),
			EnumLitTypes:     make(map[*ScopedIdentExpr]string),
			DotEnumTypes:     make(map[*DotEnumExpr]string),
			MatchEnumTypes:   make(map[*MatchExpr]string),
			InterpCalls:      make(map[*CallExpr]InterpCallInfo),
			ResolvedTypeRefs: make(map[*TypeRef]ir.Type),
			Contracts:        make(map[string]*FnContracts),
			Budgets:          make(map[string]*FnBudget),
			FSMs:             make(map[string]*FSMSpec),
			Methods:          make(map[string]*MethodInfo),
			recvTemplates:    make(map[*FnDecl]bool),
			FnMethodNames:    make(map[*FnDecl]string),
			MethodCalls:      make(map[*CallExpr]MethodCallInfo),
			iterationViews:   make(map[*ForStmt]*CallExpr),
			Closures:         make(map[*LambdaExpr]*ClosureInfo),
			ClosureCalls:     make(map[*CallExpr]*ClosureInfo),
			IterPipelines:    make(map[*CallExpr]*iterPipelineInfo),
			IterPending:      make(map[Expr]*iterPipelineInfo),
			CapOpenerCalls:   make(map[*CallExpr]uint32),
			CapDelegateCalls: make(map[*CallExpr]uint32),
			CapInvokeCalls:   make(map[*CallExpr]capInvokeInfo),
			CapRevokeCalls:   make(map[*CallExpr]bool),
			CapClunkCalls:    make(map[*CallExpr]bool),
			Phase15OrigFile:  dotOrigFile,
			WireBitLayouts:   wireLayouts,
			UnitEnv:          unitEnv,
			ConstGenericEnv:  constGenEnv,
			ErrorUnionInfo:   errUnionInfo,
			TraitEnv:         traitEnv,
		},
		diags:          preDiags,
		genericStructs:         make(map[string]*StructDecl),
		genericStructOverloads: make(map[string]*StructDecl),
		genericEnums:   make(map[string]*EnumDecl),
		genericAliases: make(map[string]*TypeAliasDecl),
		traits:         traits,
		genericMethods: make(map[string]*FnDecl),
		genericFuncs:   make(map[string]*FnDecl),
		structMeta:     make(map[string]genericInstInfo),
		enumMeta:       make(map[string]genericInstInfo),
		instantiating:  make(map[string]bool),
	}

	c.registerDeclarations()
	c.computeLayouts()
	c.registerDeriveSigs()
	c.registerFSMSigs()
	c.registerWireViewSigs()
	c.registerCapSynthDecls()
	c.checkAndRegisterCapInterfaces()
	c.registerGradSigs()
	c.checkConstsAndGlobals()
	c.checkFunctions()
	c.checkTasks()
	c.checkCapabilities()
	c.checkUnusedImports()

	return c.cf, c.diags
}

type phase15Features struct {
	hasTraits        bool
	hasLinear        bool
	hasErrUnion      bool
	hasUnsafe        bool
	hasConstGenerics bool
	hasUnits         bool
	hasWireBits      bool
}

func detectPhase15Features(file *File) phase15Features {
	var ft phase15Features
	if file == nil {
		return ft
	}
	if len(file.Traits) > 0 || len(file.Impls) > 0 {
		ft.hasTraits = true
	}

	var scanType func(*TypeRef)
	scanType = func(tr *TypeRef) {
		if tr == nil {
			return
		}
		switch tr.Kind {
		case "err_union":
			ft.hasErrUnion = true
			if tr.ErrUnion != nil {
				scanType(tr.ErrUnion.OkType)
				for _, et := range tr.ErrUnion.ErrTypes {
					scanType(et)
				}
			}
		case "const_int":
			ft.hasConstGenerics = true
		case "array":
			if tr.ArrayLenExpr != nil {
				ft.hasConstGenerics = true
			}
		case "ptr":
			ft.hasUnsafe = true
		}
		scanType(tr.Elem)
		for _, a := range tr.Args {
			scanType(a)
		}
	}

	scanAttrs := func(attrs []Attr) {
		for _, a := range attrs {
			switch a.Name {
			case "unit":
				ft.hasUnits = true
			case "bits", "bitorder":
				ft.hasWireBits = true
			case "atomic_step", "typestate", "no_drop_alloc":
				ft.hasLinear = true
			case "audited_unsafe":
				ft.hasUnsafe = true
			case "trace":
				ft.hasErrUnion = true
			}
		}
	}

	scanUses := func(uses []UsesDecl) {
		for _, u := range uses {
			if strings.HasPrefix(u.Path, "/unsafe") {
				ft.hasUnsafe = true
			}
		}
	}

	scanTPs := func(specs []TypeParam) {
		for _, sp := range specs {
			if sp.IsConst {
				ft.hasConstGenerics = true
			}
		}
	}

	var scanBlock func(*Block)
	var scanStmt func(Stmt)
	var scanExpr func(Expr)

	scanBlock = func(b *Block) {
		if b == nil {
			return
		}
		for _, s := range b.Stmts {
			scanStmt(s)
		}
		scanExpr(b.Tail)
	}
	scanStmt = func(st Stmt) {
		if st == nil {
			return
		}
		switch s := st.(type) {
		case *LetStmt:
			scanType(s.TypeRef)
			scanExpr(s.Value)
		case *ReturnStmt:
			scanExpr(s.Value)
		case *FailStmt:
			scanExpr(s.Value)
		case *DeferStmt:
			scanBlock(s.Body)
			scanExpr(s.Expr)
		case *ArenaStmt:
			scanExpr(s.Capacity)
			scanBlock(s.Body)
		case *RforkStmt:
			scanExpr(s.Flags)
			scanBlock(s.Body)
		case *MountStmt:
			scanExpr(s.Source)
			scanExpr(s.Target)
			scanExpr(s.Flags)
		case *WhileStmt:
			scanExpr(s.Cond)
			scanBlock(s.Body)
		case *ForStmt:
			scanExpr(s.Start)
			scanExpr(s.End)
			scanExpr(s.Iter)
			scanBlock(s.Body)
		case *AssignStmt:
			scanExpr(s.Target)
			scanExpr(s.Value)
		case *SendStmt:
			scanExpr(s.Channel)
			scanExpr(s.Value)
		case *AltStmt:
			for _, arm := range s.Arms {
				scanExpr(arm.Channel)
				scanExpr(arm.Value)
				scanExpr(arm.TimeoutDur)
				if arm.Body != nil {
					for _, inner := range arm.Body.Stmts {
						if _, isDefer := inner.(*DeferStmt); isDefer {
							ft.hasLinear = true
						}
						if _, isSend := inner.(*SendStmt); isSend {
							ft.hasLinear = true
						}
					}
					scanBlock(arm.Body)
				}
			}
		case *IfExpr:
			scanExpr(s.Cond)
			scanBlock(s.Then)
			scanStmt(s.Else)
		case *MatchExpr:
			scanExpr(s.Scrutinee)
			for _, arm := range s.Arms {
				scanExpr(arm.Guard)
				scanBlock(arm.Block)
				scanExpr(arm.Expr)
			}
		case *ParExpr:
			scanBlock(s.Body)
		case *Block:
			scanBlock(s)
		case *ExprStmt:
			scanExpr(s.Expr)
		}
	}
	scanExpr = func(e Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *CallExpr:
			if sc, ok := x.Callee.(*ScopedIdentExpr); ok {
				switch sc.Scope {
				case "raw", "mmio", "asm", "ffi":
					ft.hasUnsafe = true
				}
			} else if id, ok := x.Callee.(*IdentExpr); ok {
				if id.Name == "volatile_load" || strings.HasPrefix(id.Name, "volatile_load_") ||
					id.Name == "volatile_store" || strings.HasPrefix(id.Name, "volatile_store_") ||
					id.Name == "asm" {
					ft.hasUnsafe = true
				}
			}
			scanExpr(x.Callee)
			for _, a := range x.Args {
				scanExpr(a)
			}
		case *BinaryExpr:
			scanExpr(x.Left)
			scanExpr(x.Right)
		case *UnaryExpr:
			scanExpr(x.Operand)
		case *CastExpr:
			scanType(x.TypeRef)
			scanExpr(x.Value)
		case *FieldExpr:
			scanExpr(x.Target)
		case *IndexExpr:
			scanExpr(x.Target)
			scanExpr(x.Index)
		case *SliceExpr:
			scanExpr(x.Target)
			scanExpr(x.Start)
			scanExpr(x.End)
		case *TryExpr:
			scanExpr(x.Operand)
		case *RecvExpr:
			scanExpr(x.Channel)
		case *ChanExpr:
			scanType(x.ElemType)
			scanExpr(x.Capacity)
		case *StructLitExpr:
			for _, fi := range x.Fields {
				scanExpr(fi.Value)
			}
		case *ArrayLitExpr:
			for _, el := range x.Elems {
				scanExpr(el)
			}
		case *ParenExpr:
			scanExpr(x.Inner)
		case *IfExpr:
			scanExpr(x.Cond)
			scanBlock(x.Then)
			scanStmt(x.Else)
		case *MatchExpr:
			scanExpr(x.Scrutinee)
			for _, arm := range x.Arms {
				scanExpr(arm.Guard)
				scanBlock(arm.Block)
				scanExpr(arm.Expr)
			}
		case *ParExpr:
			scanBlock(x.Body)
		case *IntrinsicExpr:
			scanType(x.TypeRef)
			scanExpr(x.Arg)
		}
	}

	for _, c := range file.Consts {
		scanAttrs(c.Attrs)
		scanType(c.TypeRef)
		scanExpr(c.Value)
	}
	for _, g := range file.Globals {
		scanAttrs(g.Attrs)
		scanType(g.TypeRef)
		scanExpr(g.Value)
	}
	for _, a := range file.Aliases {
		scanAttrs(a.Attrs)
		scanTPs(a.TypeParamSpecs)
		scanType(a.TypeRef)
	}
	for _, sd := range file.Structs {
		if sd.IsLinear {
			ft.hasLinear = true
		}
		scanAttrs(sd.Attrs)
		scanTPs(sd.TypeParamSpecs)
		for _, fld := range sd.Fields {
			scanAttrs(fld.Attrs)
			scanType(fld.TypeRef)
			scanExpr(fld.Default)
		}
	}
	for _, ed := range file.Enums {
		if ed.IsLinear {
			ft.hasLinear = true
		}
		scanAttrs(ed.Attrs)
		scanTPs(ed.TypeParamSpecs)
		for _, v := range ed.Variants {
			scanAttrs(v.Attrs)
			for _, tt := range v.TupleTypes {
				scanType(tt)
			}
			for _, rf := range v.RecordFields {
				scanAttrs(rf.Attrs)
				scanType(rf.TypeRef)
			}
		}
	}
	for _, ex := range file.Externs {
		scanAttrs(ex.Attrs)
		scanUses(ex.Uses)
		for _, p := range ex.Params {
			scanType(p.TypeRef)
		}
		scanType(ex.RetType)
	}
	for _, fn := range file.Funcs {
		scanAttrs(fn.Attrs)
		scanUses(fn.Uses)
		scanTPs(fn.TypeParamSpecs)
		if fn.Receiver != nil {
			scanType(fn.Receiver.TypeRef)
		}
		for _, p := range fn.Params {
			scanType(p.TypeRef)
		}
		scanType(fn.RetType)
		scanBlock(fn.Body)
	}
	for _, vd := range file.Verifies {
		scanAttrs(vd.Attrs)
		scanUses(vd.Uses)
		scanBlock(vd.Body)
	}
	return ft
}

type monoWorkItem struct {
	decl *FnDecl
	sig  *FnSig
}

type checker struct {
	shapes         map[string]BorrowShape
	cf             *CheckedFile
	diags          []diag.Diagnostic
	genericStructs         map[string]*StructDecl
	genericStructOverloads map[string]*StructDecl
	genericEnums   map[string]*EnumDecl
	genericAliases map[string]*TypeAliasDecl
	traits         *traitMono
	genericMethods map[string]*FnDecl
	genericFuncs   map[string]*FnDecl
	structMeta     map[string]genericInstInfo
	enumMeta       map[string]genericInstInfo
	instantiating  map[string]bool
	work           specializationWork
	typeParamEnv   map[string]ir.Type
	constParamEnv  map[string]int64
	constSpecCount int
	monoQueue      []monoWorkItem
}

func (c *checker) registerDeriveSigs() {
	for _, sd := range c.cf.StructOrder {
		c.registerStructDeriveSigs(sd)
	}
	for _, ed := range c.cf.EnumOrder {
		c.registerEnumDeriveSigs(ed)
	}
}

func (c *checker) registerWireViewSigs() {
	for name := range c.cf.WireBitLayouts {
		fnName := name + "__validate_view"
		if _, exists := c.cf.FnSigs[fnName]; exists {
			continue
		}
		c.cf.FnSigs[fnName] = &FnSig{
			Name:    fnName,
			Pub:     IsExportedName(fnName),
			Targets: ir.TargetAll,
			Params: []ir.Local{
				{ID: 0, Name: "buf", RawName: "buf", Type: ir.TySliceU8, IsParam: true},
			},
			Ret: ir.TyI32,
		}
	}
}

func (c *checker) errf(pos ir.Pos, code, hint, format string, args ...any) {
	c.diags = append(c.diags, diag.Diagnostic{
		Code:     code,
		Severity: diag.SeverityError,
		Line:     pos.Line,
		Col:      pos.Col,
		Message:  fmt.Sprintf(format, args...),
		Hint:     hint,
	})
}

func (c *checker) registerDeclarations() {
	f := c.cf.File

	// 1. Pre-declare enums and structs so recursive/mutual references resolve cleanly.
	for _, ed := range f.Enums {
		if len(ed.TypeParams) > 0 {
			if _, dup := c.genericEnums[ed.Name]; dup {
				c.errf(ed.Pos, "KD2001", "", "duplicate generic enum %q", ed.Name)
				continue
			}
			c.genericEnums[ed.Name] = ed
			continue
		}
		if _, dup := c.cf.Enums[ed.Name]; dup {
			c.errf(ed.Pos, "KD2001", "", "duplicate enum %q", ed.Name)
			continue
		}
		repr := ir.TypeU8
		if ed.Repr != "" {
			if t, ok := ir.LookupPrimitive(ed.Repr); ok && t.IsInteger() {
				repr = t.Kind
			} else {
				c.errf(ed.Pos, "KD2002", "use an integer repr like u8, u16, u32, or i32", "invalid enum repr %q", ed.Repr)
			}
		}
		for _, a := range ed.Attrs {
			if a.Name == "repr" && len(a.Args) > 0 {
				if t, ok := ir.LookupPrimitive(a.Args[0].Value); ok && t.IsInteger() {
					repr = t.Kind
				}
			}
		}
		def := &ir.EnumDef{
			Name:    ed.Name,
			Pub:     ed.Pub,
			Pos:     ed.Pos,
			Repr:    repr,
			Derives: extractDerives(ed.Attrs),
		}
		c.cf.Enums[ed.Name] = def
		c.cf.EnumOrder = append(c.cf.EnumOrder, def)
	}

	for _, sd := range f.Structs {
		if len(sd.TypeParams) > 0 {
			akey := genericArityKey(sd.Name, len(sd.TypeParams))
			if _, dup := c.genericStructOverloads[akey]; dup {
				c.errf(sd.Pos, "KD2001", "", "duplicate generic struct %q", sd.Name)
				continue
			}
			c.genericStructOverloads[akey] = sd
			if _, exists := c.genericStructs[sd.Name]; !exists {
				c.genericStructs[sd.Name] = sd
			}
			continue
		}
		if _, dup := c.cf.Structs[sd.Name]; dup {
			c.errf(sd.Pos, "KD2001", "", "duplicate struct %q", sd.Name)
			continue
		}
		repr, wireSize, wireAlign := c.parseStructRepr(sd)
		def := &ir.StructDef{
			Name:      sd.Name,
			Pub:       sd.Pub,
			Pos:       sd.Pos,
			Repr:      repr,
			WireSize:  wireSize,
			WireAlign: wireAlign,
			Derives:   extractDerives(sd.Attrs),
		}
		c.cf.Structs[sd.Name] = def
		c.cf.StructOrder = append(c.cf.StructOrder, def)
	}

	// 2. Pre-evaluate constant declarations so `[CONST]T` resolves in aliases, structs, enums, and fn signatures.
	c.preEvalConsts()

	// 2b. Type aliases.
	for _, ad := range f.Aliases {
		if len(ad.TypeParams) > 0 {
			c.genericAliases[ad.Name] = ad
			continue
		}
		ty := c.resolveType(ad.TypeRef)
		c.cf.Aliases[ad.Name] = ty
	}

	// 3. Plan 9 capability schemas.
	for _, cd := range f.Caps {
		decl := &ir.CapDecl{
			Name:      cd.Name,
			Pub:       cd.Pub,
			MountPath: cd.MountPath,
			Pos:       cd.Pos,
		}
		for _, ent := range cd.Entries {
			mode, ok := ir.ParseCapMode(ent.Mode)
			if !ok {
				c.errf(ent.Pos, "KD4200", "valid modes: ro, wo, rw, ctl, stat, none", "invalid capability mode %q", ent.Mode)
				mode = ir.CapRO
			}
			decl.Entries = append(decl.Entries, ir.CapEntry{
				Kind: ent.Kind,
				Name: ent.Name,
				Mode: mode,
				Type: c.resolveType(ent.TypeRef),
			})
		}
		c.cf.Caps[cd.Name] = decl
		c.cf.CapOrder = append(c.cf.CapOrder, decl)
	}

	// 4. Populate enum variants & struct fields.
	for _, ed := range f.Enums {
		if len(ed.TypeParams) > 0 {
			continue
		}
		def := c.cf.Enums[ed.Name]
		if def == nil {
			continue
		}
		var nextDisc int64
		for _, vd := range ed.Variants {
			disc := nextDisc
			if vd.Discriminant != nil {
				if v, ok := c.evalConstInt(vd.Discriminant); ok {
					disc = v
				} else {
					c.errf(vd.Pos, "KD2003", "", "enum %s::%s discriminant must be a constant integer", ed.Name, vd.Name)
				}
			}
			nextDisc = disc + 1
			v := ir.EnumVariant{
				Name:         vd.Name,
				Discriminant: disc,
			}
			for _, tt := range vd.TupleTypes {
				pt := c.resolveType(tt)
				if pt.Kind == ir.TypeRef {
					c.errf(tt.Pos, "KD3001", "store owned values, Arena indices Idx<T>, or copy scalars instead",
						"second-class reference %s cannot be stored inside enum %s::%s", pt, ed.Name, vd.Name)
				}
				v.PayloadTypes = append(v.PayloadTypes, pt)
			}
			for _, rf := range vd.RecordFields {
				ft := c.resolveType(rf.TypeRef)
				if ft.Kind == ir.TypeRef {
					c.errf(rf.Pos, "KD3001", "store owned values or Idx<T> instead of borrowed references in enums",
						"second-class reference %s cannot be stored in field %s of %s::%s", ft, rf.Name, ed.Name, vd.Name)
				}
				v.PayloadFields = append(v.PayloadFields, ir.FieldLayout{
					Name: rf.Name,
					Pub:  rf.Pub,
					Type: ft,
				})
			}
			def.Variants = append(def.Variants, v)
		}
	}

	for _, sd := range f.Structs {
		if len(sd.TypeParams) > 0 {
			continue
		}
		def := c.cf.Structs[sd.Name]
		if def == nil {
			continue
		}
		seen := make(map[string]bool, len(sd.Fields))
		for _, fd := range sd.Fields {
			if seen[fd.Name] {
				c.errf(fd.Pos, "KD2004", "", "duplicate field %q in struct %s", fd.Name, sd.Name)
				continue
			}
			seen[fd.Name] = true
			ft := c.resolveType(fd.TypeRef)
			fl := ir.FieldLayout{
				Name: fd.Name,
				Pub:  fd.Pub,
				Type: ft,
			}
			if fd.Default != nil {
				fl.HasDefault = true
				if v, ok := c.evalConstInt(fd.Default); ok {
					fl.DefaultU64 = uint64(v)
				} else if sl, ok := fd.Default.(*StringLitExpr); ok {
					fl.DefaultBytes = []byte(sl.Val)
				}
			}
			def.Fields = append(def.Fields, fl)
		}
	}

	// 5. Register extern functions, functions, and verify/test blocks.
	for _, ex := range f.Externs {
		targets, exportName, facts, attrNames := c.parseFnAttrs(ex.Attrs, ex.Name)
		_ = exportName
		_ = facts
		params := make([]ir.Local, len(ex.Params))
		for i, p := range ex.Params {
			params[i] = ir.Local{
				ID:      i,
				Name:    p.Name,
				RawName: p.Name,
				Type:    c.resolveType(p.TypeRef),
				IsParam: true,
				Mutable: p.Mutable,
			}
		}
		ret := ir.TyVoid
		if ex.RetType != nil {
			ret = c.resolveType(ex.RetType)
		}
		uses := c.resolveUses(ex.Uses)
		importMod, importName := ex.ABI, ex.Name
		for _, a := range ex.Attrs {
			if a.Name == "extern" {
				if len(a.Args) >= 1 {
					importMod = a.Args[0].Value
				}
				if len(a.Args) >= 2 {
					importName = a.Args[1].Value
				}
			}
		}
		decl := &ir.ExternDecl{
			Name:       ex.Name,
			ABI:        ex.ABI,
			ImportMod:  importMod,
			ImportName: importName,
			Targets:    targets,
			Params:     params,
			Ret:        ret,
			Uses:       uses,
			Pos:        ex.Pos,
		}
		c.cf.Externs[ex.Name] = decl
		c.cf.ExternOrder = append(c.cf.ExternOrder, decl)
		c.cf.FnSigs[ex.Name] = &FnSig{
			Name:     ex.Name,
			Pub:      ex.Pub,
			Targets:  targets,
			Params:   params,
			Ret:      ret,
			Uses:     uses,
			Attrs:    attrNames,
			IsExtern: true,
			Pos:      ex.Pos,
			EndPos:   ex.EndPos,
		}
	}

	for _, fn := range f.Funcs {
		if c.registerReceiverTemplate(fn) {
			continue
		}
		if len(fn.TypeParams) > 0 {
			c.checkTemplateSignature(fn, fn.TypeParams)
			c.genericFuncs[fn.Name] = fn
			continue
		}
		sigName := fn.Name
		var recvTy ir.Type
		var baseName string
		if fn.Receiver != nil {
			recvTy = c.resolveType(fn.Receiver.TypeRef)
			base := recvTy
			if (base.Kind == ir.TypeRef || base.Kind == ir.TypePtr) && base.Elem != nil {
				base = *base.Elem
			}
			baseName = base.Name
			if baseName != "" {
				sigName = sanitizeIdent(baseName) + "__" + fn.Name
			}
			c.cf.FnMethodNames[fn] = sigName
		}
		targets, exportName, facts, attrNames := c.parseFnAttrs(fn.Attrs, sigName)
		manual := fn.BenchName != "" && len(fn.Params) > 0
		if fn.BenchName != "" {
			attrNames = append(attrNames, "bench", "bench.name="+fn.BenchName)
			if manual {
				if len(fn.Params) != 1 || fn.Params[0].TypeRef.String() != "&mut Bench" {
					c.errf(fn.Pos, "KD2040", "use (b: &mut Bench) or omit parameters", "invalid benchmark parameter")
				}
				attrNames = append(attrNames, "bench.context")
			}
		}

		var params []ir.Local
		if fn.Receiver != nil {
			params = append(params, ir.Local{
				ID:      0,
				Name:    fn.Receiver.Name,
				RawName: fn.Receiver.Name,
				Type:    recvTy,
				IsParam: true,
				Mutable: fn.Receiver.Mutable,
			})
		}
		for _, p := range fn.Params {
			paramType := ir.TyUsize
			if !manual {
				paramType = c.resolveType(p.TypeRef)
			}
			params = append(params, ir.Local{
				ID:      len(params),
				Name:    p.Name,
				RawName: p.Name,
				Type:    paramType,
				IsParam: true,
				Mutable: p.Mutable,
			})
		}
		ret := ir.TyVoid
		if fn.RetType != nil {
			ret = c.resolveType(fn.RetType)
		}
		uses := c.resolveUses(fn.Uses)
		sig := &FnSig{
			Name:        sigName,
			ExportName:  exportName,
			Pub:         fn.Pub,
			Targets:     targets,
			Params:      params,
			Ret:         ret,
			Uses:        uses,
			AssertFacts: facts,
			Attrs:       attrNames,
			Pos:         fn.Pos,
			EndPos:      fn.EndPos,
		}
		c.cf.FnSigs[sigName] = sig
		if fn.Receiver != nil && baseName != "" {
			c.cf.Methods[baseName+"."+fn.Name] = &MethodInfo{
				FnName:    sigName,
				SelfTy:    recvTy,
				Sig:       sig,
				viewField: directViewField(fn.Body, fn.Receiver.Name),
			}
		}
	}

	for i, vd := range f.Verifies {
		prefix := "__verify_"
		if vd.IsTest {
			prefix = "__test_"
		}
		fnName := fmt.Sprintf("%s%d_%s", prefix, i, sanitizeIdent(vd.Name))
		params := make([]ir.Local, len(vd.Params))
		for j, p := range vd.Params {
			params[j] = ir.Local{
				ID:      j,
				Name:    p.Name,
				RawName: p.Name,
				Type:    c.resolveType(p.TypeRef),
				IsParam: true,
				Mutable: p.Mutable,
			}
		}
		uses := c.resolveUses(vd.Uses)
		c.cf.FnSigs[fnName] = &FnSig{
			Name:     fnName,
			Pub:      false,
			Targets:  ir.TargetAll,
			Params:   params,
			Ret:      ir.TyVoid,
			Uses:     uses,
			IsTest:   vd.IsTest,
			IsVerify: !vd.IsTest,
			Pos:      vd.Pos,
			EndPos:   vd.EndPos,
		}
	}
}

func (c *checker) parseStructRepr(sd *StructDecl) (repr ir.ReprKind, wireSize, wireAlign uint32) {
	for _, a := range sd.Attrs {
		switch a.Name {
		case "wire":
			repr = ir.ReprWire
			for _, arg := range a.Args {
				switch arg.Key {
				case "size":
					if v, err := strconv.ParseUint(strings.ReplaceAll(arg.Value, "_", ""), 0, 32); err == nil {
						wireSize = uint32(v)
					} else {
						c.errf(arg.Pos, "KD2202", "", "invalid @wire size %q", arg.Value)
					}
				case "align":
					if v, err := strconv.ParseUint(strings.ReplaceAll(arg.Value, "_", ""), 0, 32); err == nil {
						wireAlign = uint32(v)
					} else {
						c.errf(arg.Pos, "KD2202", "", "invalid @wire align %q", arg.Value)
					}
				default:
					if arg.IsInt && wireSize == 0 {
						if v, err := strconv.ParseUint(strings.ReplaceAll(arg.Value, "_", ""), 0, 32); err == nil {
							wireSize = uint32(v)
						}
					}
				}
			}
		case "repr":
			if len(a.Args) > 0 {
				switch strings.ToLower(a.Args[0].Value) {
				case "c":
					if repr != ir.ReprWire {
						repr = ir.ReprC
					}
				case "packed":
					if repr != ir.ReprWire {
						repr = ir.ReprPacked
					}
				}
			}
		}
	}
	return repr, wireSize, wireAlign
}

func (c *checker) parseFnAttrs(attrs []Attr, fnName string) (ir.Target, string, []ir.AssertFact, []string) {
	var targets ir.Target
	var exportName string
	var facts []ir.AssertFact
	var names []string

	for _, a := range attrs {
		switch a.Name {
		case "requires", "ensures", "invariant":
			for _, arg := range a.Args {
				if raw, ok := formatContractAttrArg(arg); ok {
					names = append(names, fmt.Sprintf("%s(%s)", a.Name, raw))
				} else {
					names = append(names, a.Name)
				}
			}
			if len(a.Args) == 0 {
				names = append(names, a.Name)
			}
		case "step", "performance":
			if a.Name == "performance" {
				seen := map[string]bool{}
				if len(a.Args) == 0 {
					c.errf(a.Pos, "KD2040", "use @performance(p99 = 2ms, allocs = 0)", "empty performance budget")
				}
				for _, arg := range a.Args {
					bad := seen[arg.Key] || arg.Op != "="
					switch arg.Key {
					case "p99":
						d, err := time.ParseDuration(arg.Value)
						bad = bad || err != nil || d <= 0
					case "allocs":
						_, err := strconv.ParseUint(arg.Value, 10, 64)
						bad = bad || err != nil
					default:
						bad = true
					}
					if bad {
						c.errf(arg.Pos, "KD2040", "use p99 = 2ms or allocs = 0", "invalid or duplicate @performance argument %s", arg.Key)
					}
					seen[arg.Key] = true
				}
			}
			var parts []string
			for _, arg := range a.Args {
				if arg.Key != "" {
					parts = append(parts, fmt.Sprintf("%s=%s", arg.Key, arg.Value))
				} else if arg.Value != "" {
					parts = append(parts, arg.Value)
				}
			}
			if len(parts) > 0 {
				names = append(names, fmt.Sprintf("%s(%s)", a.Name, strings.Join(parts, ",")))
			} else {
				names = append(names, a.Name)
			}
		case "law", "equiv_to", "trace":
			var parts []string
			for _, arg := range a.Args {
				if arg.Key != "" {
					parts = append(parts, fmt.Sprintf("%s=%s", arg.Key, arg.Value))
				} else if arg.IsStr {
					parts = append(parts, fmt.Sprintf("%q", arg.Value))
				} else if arg.Value != "" {
					parts = append(parts, arg.Value)
				}
			}
			if len(parts) > 0 {
				names = append(names, fmt.Sprintf("%s(%s)", a.Name, strings.Join(parts, ",")))
			} else {
				names = append(names, a.Name)
			}
		default:
			names = append(names, a.Name)
		}
		switch a.Name {
		case "target":
			for _, arg := range a.Args {
				if t, ok := ir.ParseTarget(arg.Value); ok {
					targets |= t
				} else {
					c.errf(arg.Pos, "KD2010", "valid targets: bin, gopkg, wasm32, js, ptx, native, all", "unknown @target %q", arg.Value)
				}
			}
		case "export":
			if len(a.Args) > 0 && a.Args[0].Value != "" {
				exportName = a.Args[0].Value
			} else {
				exportName = fnName
			}
		case "assert_fact":
			for _, arg := range a.Args {
				if arg.Key != "" {
					op := arg.Op
					if op == "=" {
						op = "=="
					}
					facts = append(facts, ir.AssertFact{
						Field: arg.Key,
						Op:    op,
						Value: arg.Value,
					})
				}
			}
		}
	}
	if targets == 0 {
		targets = ir.TargetAll
	}
	if slices.Contains(names, "fastmath") && slices.Contains(names, "deterministic") {
		c.errf(attrs[0].Pos, "KD2041", "", "%s cannot be both @deterministic and @fastmath", fnName)
	}
	return targets, exportName, facts, names
}

func (c *checker) resolveUses(decls []UsesDecl) []ir.UsesRow {
	var out []ir.UsesRow
	for _, u := range decls {
		mode, ok := ir.ParseCapMode(u.Mode)
		if !ok {
			c.errf(u.Pos, "KD4200", "valid capability modes: ro, wo, rw, ctl, stat, none", "invalid capability mode %q on %s", u.Mode, u.Path)
			mode = ir.CapRO
		}
		out = append(out, ir.UsesRow{
			Path: u.Path,
			Mode: mode,
			Pos:  u.Pos,
		})
	}
	return out
}

// Check the template name and arity without constructing a layout
// for unbound parameters. Qualified imports are resolved by the package pass.
func (c *checker) checkGenericName(t *TypeRef) {
	var want int
	switch {
	case t.Name == "Idx" || t.Name == "chan":
		want = 1
	case c.lookupGenericStruct(t.Name, len(t.Args)) != nil:
		want = len(c.lookupGenericStruct(t.Name, len(t.Args)).TypeParams)
	case c.genericEnums[t.Name] != nil:
		want = len(c.genericEnums[t.Name].TypeParams)
	case c.genericAliases[t.Name] != nil:
		want = len(c.genericAliases[t.Name].TypeParams)
	case strings.Contains(t.Name, ".") || strings.Contains(t.Name, "::"):
		return
	case c.cf.Structs[t.Name] != nil || c.cf.Enums[t.Name] != nil:
		want = 0
	default:
		c.errf(t.Pos, "KD2005", "", "unknown generic type %q", t.Name)
		return
	}
	if want != len(t.Args) {
		c.errf(t.Pos, "KD2501", "", "generic type %s expects %d type argument(s), got %d", t.Name, want, len(t.Args))
	}
}

func (c *checker) resolveType(tr *TypeRef) ir.Type {
	if tr == nil {
		return ir.TyVoid
	}
	res := c.resolveTypeInner(tr)
	if len(c.typeParamEnv) == 0 && c.cf.ResolvedTypeRefs != nil {
		c.cf.ResolvedTypeRefs[tr] = res
	}
	return res
}

func (c *checker) resolveTypeInner(tr *TypeRef) ir.Type {
	switch tr.Kind {
	case "prim":
		if t, ok := ir.LookupPrimitive(tr.Name); ok {
			return t
		}
		c.errf(tr.Pos, "KD2005", "", "unknown primitive type %q", tr.Name)
		return ir.TyInvalid
	case "named":
		if c.typeParamEnv != nil {
			if bound, ok := c.typeParamEnv[tr.Name]; ok {
				return bound
			}
		}
		if t, ok := ir.LookupPrimitive(tr.Name); ok {
			return t
		}
		if alias, ok := c.cf.Aliases[tr.Name]; ok {
			return alias
		}
		if _, ok := c.cf.Structs[tr.Name]; ok {
			return ir.StructType(tr.Name)
		}
		if ed, ok := c.cf.Enums[tr.Name]; ok {
			return ir.EnumType(tr.Name, ed.Repr)
		}
		// Allow qualified names like std.Errno to fall back gracefully to named struct/i32.
		if strings.Contains(tr.Name, ".") || strings.Contains(tr.Name, "::") {
			norm := strings.ReplaceAll(tr.Name, "::", ".")
			parts := strings.Split(norm, ".")
			last := parts[len(parts)-1]
			if _, ok := c.cf.Structs[last]; ok {
				return ir.StructType(last)
			}
			if ed, ok := c.cf.Enums[last]; ok {
				return ir.EnumType(last, ed.Repr)
			}
			return ir.StructType(strings.ReplaceAll(norm, ".", "::"))
		}
		if tr.Name == "Errno" {
			return ir.TyI32
		}
		if tr.Name == "ErrorTrace" {
			c.ensureErrorTraceStruct()
			return ir.StructType("ErrorTrace")
		}
		c.errf(tr.Pos, "KD2005", "", "unknown type %q", tr.Name)
		return ir.TyInvalid
	case "slice":
		return ir.SliceOf(c.resolveType(tr.Elem), tr.Mutable)
	case "array":
		length := tr.ArrayLen
		if tr.ArrayLenExpr != nil {
			n, ok := c.evalConstDimExpr(tr.ArrayLenExpr, tr.Pos)
			if !ok {
				return ir.TyInvalid
			}
			length = n
		} else if tr.ArrayLenConst != "" {
			if cv, ok := c.constParamEnv[tr.ArrayLenConst]; ok {
				if cv <= 0 || cv > 0xFFFFFFFF {
					c.errf(tr.Pos, "KD2902", "specify a dimension in 1..4294967295",
						"array length %q=%d out of valid range (1..4294967295)", tr.ArrayLenConst, cv)
					return ir.TyInvalid
				}
				length = uint32(cv)
			} else {
				cv, ok := c.evalConstExpr(&IdentExpr{Pos: tr.Pos, Name: tr.ArrayLenConst}, 0)
				if !ok || cv.kind != constInt || cv.ty.IsUnit() || cv.i64 <= 0 || cv.i64 > 0xFFFFFFFF {
					c.errf(tr.Pos, "KD2015", "define a positive integer const (e.g. `const N: usize = 64;`)",
						"array length %q must be a positive compile-time integer constant", tr.ArrayLenConst)
					return ir.TyInvalid
				}
				length = uint32(cv.i64)
			}
		}
		return ir.ArrayOf(c.resolveType(tr.Elem), length)
	case "ptr":
		return ir.PtrOf(c.resolveType(tr.Elem), tr.Mutable)
	case "ref":
		return ir.RefOf(c.resolveType(tr.Elem), tr.Mutable)
	case "opt":
		return ir.OptionalOf(c.resolveType(tr.Elem))
	case "err":
		return ir.ResultOf(c.resolveType(tr.Elem), nil)
	case "err_union":
		if tr.ErrUnion != nil {
			okTy := c.resolveType(tr.ErrUnion.OkType)
			esTy := c.resolveErrorSet(tr.ErrUnion)
			return ir.ResultOf(okTy, &esTy)
		}
		return ir.ResultOf(c.resolveType(tr.Elem), nil)
	case "const_int":
		return ir.TyUsize
	case "chan":
		return ir.ChanOf(c.resolveType(tr.Elem))
	case "tuple":
		fields := make([]ir.Type, len(tr.Args))
		for i, a := range tr.Args {
			fields[i] = c.resolveType(a)
		}
		return ir.TupleOf(fields...)
	case "generic":
		if tr.Name == "Vec" && len(tr.Args) == 2 {
			return c.resolveVecTypeRef(tr)
		}
		if tr.Name == "Mask" {
			if _, isGS := c.genericStructs[tr.Name]; !isGS || len(tr.Args) == 1 {
				return c.resolveMaskTypeRef(tr)
			}
		}
		if gt, ok := c.resolveGrantTypeRef(tr); ok {
			return gt
		}
		if tr.Name == "Idx" && len(tr.Args) == 1 {
			return ir.IdxOf(c.resolveType(tr.Args[0]))
		}
		if tr.Name == "chan" && len(tr.Args) == 1 {
			return ir.ChanOf(c.resolveType(tr.Args[0]))
		}
		if sd := c.lookupGenericStruct(tr.Name, len(tr.Args)); sd != nil {
			if hasConstParams(sd.TypeParamSpecs) {
				argVals, ok := c.resolveGenericArgs(tr.Args, sd.TypeParamSpecs, sd.TypeParams, tr.Pos)
				if !ok {
					return ir.TyInvalid
				}
				return c.instantiateGenericStructArgs(tr.Name, argVals, tr.Pos)
			}
			args := make([]ir.Type, len(tr.Args))
			for i, a := range tr.Args {
				args[i] = c.resolveType(a)
			}
			return c.instantiateGenericStruct(tr.Name, args, tr.Pos)
		}
		if ed, isGE := c.genericEnums[tr.Name]; isGE {
			if hasConstParams(ed.TypeParamSpecs) {
				argVals, ok := c.resolveGenericArgs(tr.Args, ed.TypeParamSpecs, ed.TypeParams, tr.Pos)
				if !ok {
					return ir.TyInvalid
				}
				return c.instantiateGenericEnumArgs(tr.Name, argVals, tr.Pos)
			}
			args := make([]ir.Type, len(tr.Args))
			for i, a := range tr.Args {
				args[i] = c.resolveType(a)
			}
			return c.instantiateGenericEnum(tr.Name, args, tr.Pos)
		}
		if ad, isGA := c.genericAliases[tr.Name]; isGA {
			if hasConstParams(ad.TypeParamSpecs) {
				argVals, ok := c.resolveGenericArgs(tr.Args, ad.TypeParamSpecs, ad.TypeParams, tr.Pos)
				if !ok {
					return ir.TyInvalid
				}
				return c.instantiateGenericAliasArgs(tr.Name, argVals, tr.Pos)
			}
			args := make([]ir.Type, len(tr.Args))
			for i, a := range tr.Args {
				args[i] = c.resolveType(a)
			}
			return c.instantiateGenericAlias(tr.Name, args, tr.Pos)
		}
		for _, arg := range tr.Args {
			c.resolveType(arg)
		}
		c.checkGenericName(tr)
		return ir.StructType(tr.String())
	default:
		return ir.TyInvalid
	}
}

func (c *checker) computeLayouts() {
	// Bitfield views keep a packed host layout. Their separate bit offsets
	// describe the wire representation used by validate_view.
	for _, sd := range c.cf.StructOrder {
		if layout := c.cf.WireBitLayouts[sd.Name]; layout != nil {
			sd.WireSize = uint32(layout.TotalBytes)
			if sd.Repr == ir.ReprWire {
				sd.Repr = ir.ReprPacked
			}
			ApplyWireBitLayout(sd, layout)
		}
	}
	_, issues := ir.ComputeLayouts(c.cf.PtrSize, c.cf.StructOrder, c.cf.EnumOrder)
	for _, issue := range issues {
		if ed := issue.Enum; ed != nil {
			c.errf(ed.Pos, "KD2203", "", "%v", issue.Err)
			continue
		}
		sd := issue.Struct
		code := "KD2201"
		hint := ""
		if sd.Repr == ir.ReprWire {
			hint = fmt.Sprintf("adjust @wire(size = %d) or add explicit reserved padding bytes", sd.Size)
		} else if sd.Spec != nil && len(sd.Spec.Consts) > 0 && isLayoutOverflowErr(issue.Err) {
			code = "KD2907"
			hint = "reduce the const generic capacity or element size so total byte size fits within target layout limits"
		}
		c.errf(sd.Pos, code, hint, "%v", issue.Err)
	}
}

func foldedConstant(cd *ConstDecl, ty ir.Type, cv constVal) *ir.ConstDef {
	cv = cv.coerceFloat(ty)
	def := &ir.ConstDef{
		Name: cd.Name,
		Pub:  cd.Pub,
		Type: ty,
		Pos:  cd.Pos,
	}
	switch cv.kind {
	case constInt:
		def.ValI64 = cv.i64
		def.ValU64 = uint64(cv.i64)
		def.ValI64Hi = cv.hi
		def.ValU64Hi = cv.hi
	case constFloat:
		def.ValF64 = cv.f64
	case constBool:
		if cv.b {
			def.ValI64 = 1
			def.ValU64 = 1
		}
	case constStr:
		def.ValStr = cv.s
		def.ValBytes = []byte(cv.s)
	}

	return def
}

func (c *checker) checkConstsAndGlobals() {
	consts := c.cf.File.Consts
	evaluated := c.preEvalConsts()

	for i, cd := range consts {
		var ty ir.Type
		if cd.TypeRef != nil {
			ty = c.resolveType(cd.TypeRef)
		} else if def, ok := c.cf.Consts[cd.Name]; ok && def.Type.Kind != ir.TypeInvalid {
			ty = def.Type
		}
		valTy := c.checkExpr(cd.Value, nil, ty)
		if cd.TypeRef == nil {
			if ty.Kind == ir.TypeInvalid {
				ty = valTy
			}
		} else {
			c.checkAssignable(cd.Pos, ty, valTy, "const "+cd.Name)
		}
		def, ok := c.cf.Consts[cd.Name]
		if !ok || !evaluated[i] {
			cv, ok2 := c.evalConstAs(cd.Value, ty, 0)
			def = foldedConstant(cd, ty, cv)
			if !ok2 {
				if sl, lit := cd.Value.(*StringLitExpr); lit {
					def.ValStr = sl.Val
					def.ValBytes = []byte(sl.Val)
				} else if be, okBE := cd.Value.(*BinaryExpr); okBE && (be.Op == "<<" || be.Op == ">>" || be.Op == "/" || be.Op == "%") {
					c.errf(cd.Pos, "KD2902", "keep divisors non-zero and shifts in [0, bitwidth)",
						"invalid constant %s expression %q", cd.Name, be.Op)
				}
			}
			c.cf.Consts[cd.Name] = def
		}
		c.cf.ConstOrder = append(c.cf.ConstOrder, def)
	}

	for id, gd := range c.cf.File.Globals {
		ty := c.resolveType(gd.TypeRef)
		if c.borrowShape(ty).HasLocalFields() {
			c.errf(gd.Pos, "KD3002", "keep structs with borrowed fields local", "global %q cannot hold a struct with borrowed fields", gd.Name)
		}
		targets, _, _, _ := c.parseFnAttrs(gd.Attrs, gd.Name)
		g := &ir.Global{
			ID:      id,
			Name:    gd.Name,
			Pub:     gd.Pub,
			Type:    ty,
			Targets: targets,
			Pos:     gd.Pos,
		}
		if gd.Value == nil {
			g.InitNull = true
		} else {
			valTy := c.checkExpr(gd.Value, nil, ty)
			c.checkAssignable(gd.Pos, ty, valTy, "var "+gd.Name)
			if cv, ok := c.evalConstAs(gd.Value, ty, 0); ok {
				cv = cv.coerceFloat(ty)
				switch cv.kind {
				case constInt:
					g.InitU64 = uint64(cv.i64)
					g.InitU64Hi = cv.hi
				case constFloat:
					g.InitF64 = cv.f64
				case constBool:
					if cv.b {
						g.InitU64 = 1
					}
				case constStr:
					g.InitStr = cv.s
					g.InitBytes = []byte(cv.s)
				}
			} else if sl, ok := gd.Value.(*StringLitExpr); ok {
				g.InitStr = sl.Val
				g.InitBytes = []byte(sl.Val)
			} else if _, ok := gd.Value.(*NullLitExpr); ok {
				if ty.Kind == ir.TypeArray {
					c.errf(gd.Pos, "KD2004", "omit `= null`; arrays zero-initialize automatically with `var "+gd.Name+": "+gd.TypeRef.String()+"`",
						"cannot assign null to non-nullable array %q (%s)", gd.Name, ty)
				}
				g.InitNull = true
			}
		}
		c.cf.Globals[gd.Name] = g
		c.cf.GlobalOrder = append(c.cf.GlobalOrder, g)
	}
}

// ── Function Body, Ownership, Arena Escape, and Linear Fid Checker ────────────

type varBinding struct {
	name       string
	ty         ir.Type
	mutable    bool
	pos        ir.Pos
	arenaDepth int  // region depth where this variable's value originates (0 = fn root)
	declDepth  int  // lexical arena depth where this variable was declared
	isArena    bool // true for `arena name(...)` handle
	borrow     *BorrowBinding
	moved        bool
	deferred     bool
	consumed     bool
	closure      *ClosureInfo
	isIter       bool
	iterConsumed bool
	iterChain    *iterPipelineInfo
	revoked      bool
}

type scope struct {
	level       int
	parent      *scope
	vars        map[string]*varBinding
	order       []*varBinding
	arenaDepth  int
	arenaName   string
	mountedCaps []ir.UsesRow // lexically mounted paths inside rfork block
}

func newScope(parent *scope, arenaDepth int, arenaName string) *scope {
	level := 1
	if parent != nil {
		level = parent.level + 1
	}
	return &scope{
		level:      level,
		parent:     parent,
		vars:       make(map[string]*varBinding),
		arenaDepth: arenaDepth,
		arenaName:  arenaName,
	}
}

func (s *scope) lookup(name string) *varBinding {
	for cur := s; cur != nil; cur = cur.parent {
		if b, ok := cur.vars[name]; ok {
			return b
		}
	}
	return nil
}

func (s *scope) hasMountedCap(need ir.UsesRow) bool {
	for cur := s; cur != nil; cur = cur.parent {
		if ir.UsesSubsumes(cur.mountedCaps, need) {
			return true
		}
	}
	return false
}

type fnCheckCtx struct {
	parallel     *ParallelLoop
	benchLoops   int
	borrows      map[Expr]BorrowValue
	globals      map[string]*BorrowBinding
	sig          *FnSig
	scope        *scope
	curArena     int
	nextArena    int
	arenaNameMap map[int]string
	callees      map[string]bool
	directCaps   []ir.UsesRow
	iterLocked   map[string]int
}

func (ctx *fnCheckCtx) lockIter(name string) {
	if ctx == nil || name == "" {
		return
	}
	if ctx.iterLocked == nil {
		ctx.iterLocked = make(map[string]int)
	}
	ctx.iterLocked[name]++
}

func (ctx *fnCheckCtx) unlockIter(name string) {
	if ctx == nil || name == "" || ctx.iterLocked == nil {
		return
	}
	ctx.iterLocked[name]--
	if ctx.iterLocked[name] <= 0 {
		delete(ctx.iterLocked, name)
	}
}

func (ctx *fnCheckCtx) isIterLocked(name string) bool {
	return ctx != nil && name != "" && ctx.iterLocked != nil && ctx.iterLocked[name] > 0
}

func (c *checker) checkFunctions() {
	work := c.specializations()
	defer func() { work.depth = 0 }()
	for _, fn := range c.cf.File.Funcs {
		if c.cf.isTemplate(fn) {
			continue
		}
		sig := c.cf.FnSigs[c.fnSigName(fn)]
		work.depth = work.levels[fn.Name]
		c.checkFnContracts(fn, sig)
		if hasAttrName(fn.Attrs, "task") {
			c.checkTaskBudget(fn, sig)
		} else {
			c.checkFnBudget(fn, sig)
		}
		if fn.Body == nil {
			continue
		}
		c.checkFnBody(sig, fn.Body)
	}
	work.depth = 0
	for i, vd := range c.cf.File.Verifies {
		prefix := "__verify_"
		if vd.IsTest {
			prefix = "__test_"
		}
		fnName := fmt.Sprintf("%s%d_%s", prefix, i, sanitizeIdent(vd.Name))
		sig := c.cf.FnSigs[fnName]
		c.checkFnBody(sig, vd.Body)
	}
	// Drain monomorphized generic function worklist (handles transitive generic calls).
	for len(c.monoQueue) > 0 {
		item := c.monoQueue[0]
		c.monoQueue = c.monoQueue[1:]
		work.depth = work.levels[item.decl.Name]
		// Fold and validate limits for each specialization before lowering.
		// A bare "budget" marker carries no runtime ceiling.
		c.checkFnBudget(item.decl, item.sig)
		c.checkFnContracts(item.decl, item.sig)
		if item.decl.Body != nil {
			c.checkFnBody(item.sig, item.decl.Body)
		}
	}
}

func (c *checker) checkFnBody(sig *FnSig, body *Block) {
	root := newScope(nil, 0, "")
	ctx := &fnCheckCtx{
		sig:          sig,
		scope:        root,
		borrows:      make(map[Expr]BorrowValue),
		globals:      make(map[string]*BorrowBinding),
		curArena:     0,
		nextArena:    0,
		arenaNameMap: map[int]string{0: "function"},
		callees:      make(map[string]bool),
	}
	for _, p := range sig.Params {
		b := &varBinding{
			name:       p.Name,
			ty:         p.Type,
			mutable:    p.Mutable || p.Type.Mutable,
			pos:        sig.Pos,
			arenaDepth: 0,
			declDepth:  0,
			isArena:    p.Type.Kind == ir.TypeArena || (p.Type.Kind == ir.TypeRef && p.Type.Elem != nil && p.Type.Elem.Kind == ir.TypeArena),
		}
		b.borrow = NewBorrowBinding(p.Name, root.level, BorrowValue{}, c.borrowShape(p.Type), true)
		root.vars[p.Name] = b
		root.order = append(root.order, b)
	}

	c.checkBlock(ctx, body, sig.Ret)
	if slices.Contains(sig.Attrs, "bench.context") && ctx.benchLoops != 1 {
		c.errf(sig.Pos, "KD2040", "loop over the calibrated iteration count or omit the benchmark parameter", "explicit benchmark needs exactly one 0..%s.N loop", sig.Params[0].Name)
	}
	c.checkLinearScopeExit(root)

	for callee := range ctx.callees {
		sig.Callees = append(sig.Callees, callee)
	}
	sort.Strings(sig.Callees)
	if slices.Contains(sig.Attrs, "deterministic") {
		for _, name := range sig.Callees {
			if other := c.cf.FnSigs[name]; other != nil && slices.Contains(other.Attrs, "fastmath") {
				c.errf(sig.Pos, "KD2041", "", "@deterministic function %s cannot call @fastmath function %s", sig.Name, name)
			}
		}
	}
	sig.DirectCaps = ctx.directCaps
}

func (c *checker) checkLinearScopeExit(sc *scope) {
	for _, b := range sc.order {
		if (b.ty.Kind == ir.TypeFid || b.ty.Kind == ir.TypeGrant) && !b.consumed && !b.deferred && !b.moved {
			if b.ty.Kind == ir.TypeGrant {
				c.errf(b.pos, "KD3003", "call clunk("+b.name+") or add `defer clunk("+b.name+");` before scope exit",
					"unconsumed linear Grant handle %q leaks at end of scope", b.name)
			} else {
				c.errf(b.pos, "KD3003", "call plan9::clunk("+b.name+") or add `defer plan9::clunk("+b.name+");` before scope exit",
					"unconsumed linear Fid handle %q leaks at end of scope", b.name)
			}
		}
	}
}

func (c *checker) checkBlock(ctx *fnCheckCtx, b *Block, expected ir.Type) ir.Type {
	if b == nil {
		return ir.TyVoid
	}
	child := newScope(ctx.scope, ctx.curArena, ctx.arenaNameMap[ctx.curArena])
	prev := ctx.scope
	ctx.scope = child
	defer func() {
		c.checkLinearScopeExit(child)
		ctx.scope = prev
	}()

	for _, st := range b.Stmts {
		c.checkStmt(ctx, st)
	}
	if b.Tail != nil {
		ty, depth := c.checkExprWithDepth(b.Tail, ctx, expected)
		level := prev.level
		if prev.parent == nil {
			level = 0
		}
		shape := c.borrowShape(expected)
		if expected.Kind == ir.TypeInvalid {
			shape = c.borrowShape(ty)
		}
		if ctx.borrows[b.Tail].As(shape).Escapes(level) {
			c.errf(b.Tail.ExprPos(), "KD3002", "return an owned value or borrow caller storage", "tail expression borrows storage local to this block")
		}
		if depth > ctx.curArena {
			c.errf(b.Tail.ExprPos(), "KD3002", "copy out plain values or allocate into an outer arena passed as &mut Arena",
				"arena escape: tail expression references arena %q (depth %d) escaping outer depth %d",
				ctx.arenaNameMap[depth], depth, ctx.curArena)
		}
		return ty
	}
	return ir.TyVoid
}

func (c *checker) checkStmt(ctx *fnCheckCtx, st Stmt) {
	switch s := st.(type) {
	case *LetStmt:
		if s.Pattern != nil {
			c.checkLetTuple(ctx, s)
			return
		}
		if lam, ok := unwrapParens(s.Value).(*LambdaExpr); ok && s.TypeRef == nil {
			info, retTy := c.checkLambda(lam, ctx, nil)
			b := &varBinding{
				name:       s.Name,
				ty:         retTy,
				mutable:    false,
				pos:        s.Pos,
				arenaDepth: ctx.curArena,
				declDepth:  ctx.curArena,
				closure:    info,
				borrow:     NewBorrowBinding(s.Name, ctx.scope.level, BorrowValue{}, nil, false),
			}
			ctx.scope.vars[s.Name] = b
			ctx.scope.order = append(ctx.scope.order, b)
			return
		}
		var declared ir.Type
		if s.TypeRef != nil {
			declared = c.resolveType(s.TypeRef)
		}
		var valTy ir.Type
		var valDepth int
		if s.Value == nil {
			if s.TypeRef == nil {
				c.errf(s.Pos, "KD2003", "add a type annotation or initializer expression",
					"variable %q requires either a type annotation or an initializer", s.Name)
				valTy = ir.TyInvalid
			} else {
				valTy = declared
				valDepth = ctx.curArena
			}
		} else {
			if _, isNull := s.Value.(*NullLitExpr); isNull && declared.Kind == ir.TypeArray {
				c.errf(s.Pos, "KD2004", "omit `= null`; arrays zero-initialize automatically with `let "+s.Name+": "+s.TypeRef.String()+"` or `var "+s.Name+": "+s.TypeRef.String()+"`",
					"cannot assign null to non-nullable array %q (%s)", s.Name, declared)
			}
			valTy, valDepth = c.checkExprWithDepth(s.Value, ctx, declared)
			if s.TypeRef != nil {
				c.checkAssignable(s.Pos, declared, valTy, "let "+s.Name)
			}
			// Consume linear Fid if transferred by value into new binding.
			c.consumeIfLinearMove(ctx, s.Value)
		}
		ty := valTy
		if s.TypeRef != nil {
			ty = declared
		}
		b := &varBinding{
			name:       s.Name,
			ty:         ty,
			mutable:    s.Mutable || s.IsVar,
			pos:        s.Pos,
			arenaDepth: valDepth,
			declDepth:  ctx.curArena,
			borrow:     NewBorrowBinding(s.Name, ctx.scope.level, ctx.borrows[s.Value], c.borrowShape(ty), false),
		}
		if pipe, ok := c.cf.IterPending[s.Value]; ok {
			b.isIter = true
			b.iterChain = pipe
		}
		ctx.scope.vars[s.Name] = b
		ctx.scope.order = append(ctx.scope.order, b)

	case *AssignStmt:
		// Check target binding & arena escape (Rule 2).
		target := unwrapParens(s.Target)
		if ctx.isIterLocked(rootIdent(target)) {
			c.errf(s.Pos, "KD3306", "finish iterating before mutating "+rootIdent(target),
				"cannot mutate %q while it is borrowed by an active iterator loop", rootIdent(target))
		}
		c.rejectEscapingClosure(ctx, s.Value, "assignment")
		tgtTy := c.checkExpr(s.Target, ctx, ir.TyInvalid)
		if ctx.parallel != nil {
			c.checkParallelStore(ctx, s)
		}
		valTy, valDepth := c.checkExprWithDepth(s.Value, ctx, tgtTy)
		if b := ctx.scope.lookup(rootIdent(s.Target)); b == nil || valDepth <= b.declDepth {
			c.checkBorrowStore(ctx, s, tgtTy)
		}
		c.checkMutableByteIndex(target)
		if ue, ok := target.(*UnaryExpr); ok && ue.Op == "*" {
			opTy, ok := c.cf.ExprTypes[ue.Operand]
			if !ok {
				opTy, _ = c.checkExprWithDepth(ue.Operand, ctx, ir.TyInvalid)
			}
			if (opTy.Kind == ir.TypeRef || opTy.Kind == ir.TypePtr) && !opTy.Mutable {
				c.errf(s.Pos, "KD3005", "declare the parameter or binding as `&mut T` or `*mut T` to mutate through it",
					"cannot assign through immutable %s", opTy)
			}
		}
		if s.Op == "=" {
			c.checkAssignable(s.Pos, tgtTy, valTy, "assignment")
		} else {
			c.checkBinaryOp(s.Pos, strings.TrimSuffix(s.Op, "="), tgtTy, valTy)
		}
		if id, ok := target.(*IdentExpr); ok {
			if b := ctx.scope.lookup(id.Name); b != nil {
				if !b.mutable {
					c.errf(s.Pos, "KD3005", "declare `"+b.name+"` with `var` instead of `let` to allow reassignment",
						"cannot assign to immutable binding %q", b.name)
				}
				if valDepth > b.declDepth {
					c.errf(s.Pos, "KD3002", "cannot store a view from inner arena "+ctx.arenaNameMap[valDepth]+" into outer binding "+b.name,
						"arena escape: value from arena %q (depth %d) assigned to outer variable %q (depth %d)",
						ctx.arenaNameMap[valDepth], valDepth, b.name, b.declDepth)
				}
				if b.ty.Kind == ir.TypeFid && !b.consumed && !b.deferred && !b.moved {
					c.errf(s.Pos, "KD3003", "clunk "+b.name+" before reassigning",
						"overwriting unconsumed linear Fid %q", b.name)
				}
				b.arenaDepth = valDepth
				b.moved = false
				b.consumed = false
			}
		} else if valDepth > 0 {
			// Storing into outer slice/struct target
			if root := rootIdent(s.Target); root != "" {
				if b := ctx.scope.lookup(root); b != nil && valDepth > b.declDepth {
					c.errf(s.Pos, "KD3002", "arena values cannot be written into outer buffers",
						"arena escape: value from arena %q (depth %d) written into outer %q (depth %d)",
						ctx.arenaNameMap[valDepth], valDepth, root, b.declDepth)
				}
			}
		}
		c.consumeIfLinearMove(ctx, s.Value)

	case *ReturnStmt:
		if s.Value != nil {
			if c.rejectEscapingClosure(ctx, s.Value, "return") {
				return
			}
			expected := ctx.sig.Ret
			if expected.Kind == ir.TypeResult && expected.Elem != nil {
				expected = *expected.Elem
			}
			valTy, valDepth := c.checkExprWithDepth(s.Value, ctx, expected)
			if ctx.sig.Ret.Kind == ir.TypeResult && valTy.Kind == ir.TypeResult {
				c.checkAssignable(s.Pos, ctx.sig.Ret, valTy, "return value")
			} else {
				c.checkAssignable(s.Pos, expected, valTy, "return value")
			}
			// Rule 2: returning the address of a stack local variable is forbidden.
			if valDepth == 0 && ctx.borrows[s.Value].As(c.borrowShape(expected)).Escapes(0) {
				c.errf(s.Pos, "KD3002", "return an owned value by copy/move or write into a caller-provided &mut parameter",
					"cannot return a view of local storage")
			}
			// Rule 2: returning a value tied to an internal `arena` block is forbidden.
			if valDepth > 0 {
				c.errf(s.Pos, "KD3002", "allocate return views into an arena passed by caller (`&mut Arena`) or return an owned/Copy value",
					"arena escape: cannot return value derived from local arena %q (depth %d)",
					ctx.arenaNameMap[valDepth], valDepth)
			}
			c.consumeIfLinearMove(ctx, s.Value)
		}

	case *FailStmt:
		if ir.IsTypedErrorResult(ctx.sig.Ret) {
			es := c.cf.ErrorSets[ctx.sig.Ret.ErrType.Name]
			if s.Value != nil {
				vTy := c.checkExpr(s.Value, ctx, ir.TyInvalid)
				if es != nil {
					memberName := vTy.String()
					if vTy.Kind == ir.TypeEnum || vTy.Kind == ir.TypeStruct {
						memberName = vTy.Name
					} else if vTy.IsInteger() {
						memberName = "Errno"
					}
					if !es.HasMember(memberName) && !es.HasMember(vTy.Name) {
						c.errf(s.Pos, "KD3210", "widen the function's return error set to include "+memberName,
							"error type %s is not declared in return error set %s", memberName, es.Name)
					}
				}
			}
		} else if s.Value != nil {
			c.checkExpr(s.Value, ctx, ir.TyI32)
		}

	case *DeferStmt:
		if s.ErrOnly {
			if ctx.sig.Ret.Kind != ir.TypeResult {
				c.errf(s.Pos, "KD3205", "use defer for unconditional cleanup or declare a fallible return type", "errdefer requires a fallible function")
			}
			// Cleanup on failure cannot discharge ownership on the success path.
			for sc := ctx.scope; sc != nil; sc = sc.parent {
				for _, b := range sc.order {
					if b.ty.Kind == ir.TypeFid {
						saved := *b
						defer func() { *b = saved }()
					}
				}
			}
		}
		if s.Body != nil {
			c.checkBlock(ctx, s.Body, ir.TyVoid)
		}
		if s.Expr != nil {
			c.checkExpr(s.Expr, ctx, ir.TyVoid)
			// Mark linear handles passed to `defer clunk(fd)` as safely deferred.
			if ce, ok := s.Expr.(*CallExpr); ok && !s.ErrOnly {
				for _, arg := range ce.Args {
					if id, ok := arg.(*IdentExpr); ok {
						if b := ctx.scope.lookup(id.Name); b != nil && (b.ty.Kind == ir.TypeFid || b.ty.Kind == ir.TypeGrant) {
							b.deferred = true
						}
					}
				}
			}
		}

	case *ArenaStmt:
		capTy := c.checkExpr(s.Capacity, ctx, ir.TyBytes)
		if capTy.Kind != ir.TypeInvalid && capTy.Kind != ir.TypeBytes && !capTy.IsInteger() {
			c.errf(s.Pos, "KD2101", "use a Bytes literal like `64KiB` or an integer byte count",
				"arena capacity must be Bytes or integer, got %s", capTy)
		}
		ctx.nextArena++
		newDepth := ctx.nextArena
		prevDepth := ctx.curArena
		ctx.curArena = newDepth
		ctx.arenaNameMap[newDepth] = s.Name

		sc := newScope(ctx.scope, newDepth, s.Name)
		arenaBind := &varBinding{
			name:       s.Name,
			ty:         ir.TyArena,
			mutable:    true,
			pos:        s.Pos,
			arenaDepth: newDepth,
			declDepth:  newDepth,
			isArena:    true,
		}
		arenaBind.borrow = NewBorrowBinding(s.Name, sc.level, BorrowValue{}, BorrowShape{{}}, false)
		sc.vars[s.Name] = arenaBind
		sc.order = append(sc.order, arenaBind)

		prevScope := ctx.scope
		ctx.scope = sc
		for _, sub := range s.Body.Stmts {
			c.checkStmt(ctx, sub)
		}
		if s.Body.Tail != nil {
			c.checkExprWithDepth(s.Body.Tail, ctx, ir.TyInvalid)
		}
		c.checkLinearScopeExit(sc)
		ctx.scope = prevScope
		ctx.curArena = prevDepth

	case *RforkStmt:
		c.checkExpr(s.Flags, ctx, ir.TyU32)
		sc := newScope(ctx.scope, ctx.curArena, ctx.arenaNameMap[ctx.curArena])
		prev := ctx.scope
		ctx.scope = sc
		for _, sub := range s.Body.Stmts {
			c.checkStmt(ctx, sub)
		}
		if s.Body.Tail != nil {
			c.checkExpr(s.Body.Tail, ctx, ir.TyInvalid)
		}
		c.checkLinearScopeExit(sc)
		ctx.scope = prev

	case *MountStmt:
		c.checkExpr(s.Source, ctx, ir.TyInvalid)
		c.checkExpr(s.Target, ctx, ir.TyStr)
		if s.Flags != nil {
			c.checkExpr(s.Flags, ctx, ir.TyU32)
		}
		if sl, ok := s.Target.(*StringLitExpr); ok && strings.HasPrefix(sl.Val, "/") {
			ctx.scope.mountedCaps = append(ctx.scope.mountedCaps, ir.UsesRow{
				Path: sl.Val,
				Mode: ir.CapRW,
				Pos:  s.Pos,
			})
		}

	case *WhileStmt:
		condTy := c.checkExpr(s.Cond, ctx, ir.TyBool)
		if condTy.Kind != ir.TypeInvalid && condTy.Kind != ir.TypeBool && !condTy.IsInteger() {
			c.errf(s.Cond.ExprPos(), "KD2020", "", "while condition must be bool, got %s", condTy)
		}
		c.checkBlock(ctx, s.Body, ir.TyVoid)

	case *ForStmt:
		if end, ok := s.End.(*FieldExpr); ok && ctx.sig != nil && benchField(ctx.sig.Params, ctx.sig.Attrs, end) == "N" {
			if zero, ok := s.Start.(*IntLitExpr); ok && zero.Val == 0 && !s.Inclusive && !s.IsPar {
				ctx.benchLoops++
			}
		}
		sc := newScope(ctx.scope, ctx.curArena, ctx.arenaNameMap[ctx.curArena])
		if s.Pattern != nil {
			c.checkForTuple(ctx, s, sc)
			return
		}
		if s.Index != "" && s.Index == s.Item {
			c.errf(s.Pos, "KD2001", "give the index and element different names", "duplicate loop binding %s", s.Item)
			return
		}
		iter := s.Iter
		var itemTy ir.Type = ir.TyUsize
		if s.IsRange {
			if isUntypedIntLit(s.Start) && !isUntypedIntLit(s.End) {
				enTy := c.checkExpr(s.End, ctx, ir.TyInvalid)
				exp := ir.TyUsize
				if enTy.IsInteger() && !enTy.IsUnit() && enTy.Kind != ir.TypeEnum {
					exp = enTy
				}
				stTy := c.checkExpr(s.Start, ctx, exp)
				if !exp.Equal(ir.TyUsize) {
					itemTy = exp
				} else if stTy.IsInteger() {
					itemTy = stTy
				}
			} else {
				stTy := c.checkExpr(s.Start, ctx, ir.TyUsize)
				enTy := c.checkExpr(s.End, ctx, stTy)
				if stTy.IsInteger() {
					itemTy = stTy
				} else if enTy.IsInteger() {
					itemTy = enTy
				}
			}
		} else {
			iterTy, depth := c.checkExprWithDepth(iter, ctx, ir.TyInvalid)
			if view := c.iterationView(ctx, s, iterTy, depth); view != nil {
				iter = view
				iterTy = c.cf.ExprTypes[view]
			}
			if iterTy.Kind == ir.TypeStr {
				itemTy = ir.TyU8
			} else if (iterTy.Kind == ir.TypeSlice || iterTy.Kind == ir.TypeArray) && iterTy.Elem != nil {
				itemTy = *iterTy.Elem
			}
		}
		if s.Index != "" {
			ib := &varBinding{
				name:       s.Index,
				ty:         ir.TyUsize,
				pos:        s.Pos,
				arenaDepth: ctx.curArena,
				declDepth:  ctx.curArena,
			}
			ib.borrow = NewBorrowBinding(s.Index, sc.level, BorrowValue{}, nil, false)
			sc.vars[s.Index] = ib
			sc.order = append(sc.order, ib)
		}
		b := &varBinding{
			name:       s.Item,
			ty:         itemTy,
			pos:        s.Pos,
			arenaDepth: ctx.curArena,
			declDepth:  ctx.curArena,
		}
		var item BorrowValue
		if !s.IsRange {
			item = ctx.borrows[iter].Element(c.cf.ExprTypes[iter].Kind == ir.TypeSlice)
		}
		b.borrow = NewBorrowBinding(s.Item, sc.level, item, c.borrowShape(itemTy), false)
		sc.vars[s.Item] = b
		sc.order = append(sc.order, b)
		parent := ctx.parallel
		if s.IsPar {
			var key *BorrowBinding
			if s.IsRange {
				key = b.borrow
			} else if s.Index != "" {
				key = sc.vars[s.Index].borrow
			}
			ctx.parallel = NewParallelLoop(parent, sc.level, key)
		}
		if !s.IsRange {
			it := c.cf.ExprTypes[iter]
			if it.Kind != ir.TypeInvalid && it.Kind != ir.TypeAny &&
				it.Kind != ir.TypeSlice && it.Kind != ir.TypeArray && it.Kind != ir.TypeStr {
				c.errf(s.Pos, "KD2004", "iterate over a slice, array, str, range, or a shared Items() method returning []T",
					"cannot iterate over non-iterable type %s", it)
			}
		}
		lockName := ""
		if !s.IsRange {
			lockName = rootIdent(iter)
			if lockName != "" {
				ctx.lockIter(lockName)
			}
		}
		prev := ctx.scope
		ctx.scope = sc
		for _, sub := range s.Body.Stmts {
			c.checkStmt(ctx, sub)
		}
		c.checkLinearScopeExit(sc)
		ctx.scope = prev
		ctx.parallel = parent
		if lockName != "" {
			ctx.unlockIter(lockName)
		}

	case *GuardStmt:
		ct := c.checkExpr(s.Cond, ctx, ir.TyBool)
		c.checkAssignable(s.Pos, ir.TyBool, ct, "guard condition")
		c.checkBlock(ctx, s.Else, ir.TyVoid)
		if !blockAlwaysDiverges(s.Else) {
			c.errf(s.Pos, "KD2004", "end the `guard ... else` block with `return`, `break`, `continue`, or `fail`",
				"`guard` else block must diverge on every path")
		}

	case *AltStmt:
		for _, arm := range s.Arms {
			if arm.IsTimeout {
				dt := c.checkExpr(arm.TimeoutDur, ctx, ir.TyDuration)
				c.checkAssignable(arm.TimeoutDur.ExprPos(), ir.TyDuration, dt, "alt timeout")
				c.checkBlock(ctx, arm.Body, ir.TyVoid)
			} else if arm.Channel != nil {
				chTy := c.checkExpr(arm.Channel, ctx, ir.TyInvalid)
				sc := newScope(ctx.scope, ctx.curArena, ctx.arenaNameMap[ctx.curArena])
				if arm.IsRecv && arm.Binding != "" && arm.Binding != "_" {
					et := ir.TyAny
					if chTy.Kind == ir.TypeChan && chTy.Elem != nil {
						et = *chTy.Elem
					}
					b := &varBinding{name: arm.Binding, ty: et, pos: arm.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
					sc.vars[arm.Binding] = b
					sc.order = append(sc.order, b)
				}
				if arm.IsSend && arm.Value != nil {
					c.checkExpr(arm.Value, ctx, ir.TyInvalid)
					c.consumeIfLinearMove(ctx, arm.Value)
				}
				prev := ctx.scope
				ctx.scope = sc
				for _, sub := range arm.Body.Stmts {
					c.checkStmt(ctx, sub)
				}
				c.checkLinearScopeExit(sc)
				ctx.scope = prev
			} else {
				c.checkBlock(ctx, arm.Body, ir.TyVoid)
			}
		}

	case *IfExpr:
		c.checkIfExpr(ctx, s, ir.TyVoid)

	case *MatchExpr:
		c.checkMatchExpr(ctx, s, ir.TyVoid)

	case *ParExpr:
		c.checkBlock(ctx, s.Body, ir.TyVoid)
		c.checkParDataRaces(s, ctx)

	case *Block:
		c.checkBlock(ctx, s, ir.TyVoid)

	case *SendStmt:
		c.checkExpr(s.Channel, ctx, ir.TyInvalid)
		c.rejectEscapingClosure(ctx, s.Value, "channel send")
		c.checkExpr(s.Value, ctx, ir.TyInvalid)
		c.consumeIfLinearMove(ctx, s.Value)

	case *ExprStmt:
		c.checkExpr(s.Expr, ctx, ir.TyInvalid)

	case *BreakStmt, *ContinueStmt:
		// Valid inside loops.
	}
}

func (c *checker) checkIfExpr(ctx *fnCheckCtx, ie *IfExpr, expected ir.Type) ir.Type {
	condTy := c.checkExpr(ie.Cond, ctx, ir.TyBool)
	if condTy.Kind != ir.TypeInvalid && condTy.Kind != ir.TypeBool && !condTy.IsInteger() {
		c.errf(ie.Cond.ExprPos(), "KD2020", "", "if condition must be bool, got %s", condTy)
	}
	thenTy := c.checkBlock(ctx, ie.Then, expected)
	if ie.Else != nil {
		switch el := ie.Else.(type) {
		case *Block:
			c.checkBlock(ctx, el, expected)
		case *IfExpr:
			c.checkExpr(el, ctx, expected)
		}
	}
	c.cf.ExprTypes[ie] = thenTy
	return thenTy
}

func (c *checker) checkMatchExpr(ctx *fnCheckCtx, me *MatchExpr, expected ir.Type) ir.Type {
	scrutTy := c.checkExpr(me.Scrutinee, ctx, ir.TyInvalid)

	// Exhaustive enum & typed error-set match checking!
	var enumDef *ir.EnumDef
	var enumBase string
	var errSetDef *ir.ErrorSetDef
	if scrutTy.Kind == ir.TypeEnum {
		enumDef = c.cf.Enums[scrutTy.Name]
		if enumDef != nil {
			c.cf.MatchEnumTypes[me] = enumDef.Name
			if info, ok := c.enumMeta[enumDef.Name]; ok {
				enumBase = info.base
			}
		}
	} else if ir.IsTypedErrorResult(scrutTy) {
		errSetDef = c.cf.ErrorSets[scrutTy.ErrType.Name]
	}

	covered := make(map[string]bool)
	hasCatchAll := false
	var armTy ir.Type = ir.TyVoid

	var collectPat func(pat MatchPattern, guarded bool, sc *scope)
	collectPat = func(pat MatchPattern, guarded bool, sc *scope) {
		switch pat.Kind {
		case "wildcard":
			if !guarded {
				hasCatchAll = true
			}
		case "ident":
			if !guarded {
				hasCatchAll = true
			}
			if pat.Ident != "" && pat.Ident != "_" && sc != nil {
				b := &varBinding{name: pat.Ident, ty: scrutTy, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
				sc.vars[pat.Ident] = b
				sc.order = append(sc.order, b)
			}
		case "or":
			for _, alt := range pat.Alts {
				collectPat(alt, guarded, sc)
			}
		case "variant":
			if errSetDef != nil {
				normEnum := strings.ReplaceAll(pat.EnumName, "::", ".")
				if (normEnum == "Result" && pat.Variant == "Ok") || (normEnum == "" && pat.Variant == "Ok") {
					if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && sc != nil && scrutTy.Elem != nil {
						b := &varBinding{name: pat.Bindings[0], ty: *scrutTy.Elem, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
						sc.vars[pat.Bindings[0]] = b
						sc.order = append(sc.order, b)
					}
					return
				}
				if normEnum == "" && pat.Variant == "Errno" && errSetDef.HasMember("Errno") {
					if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && sc != nil {
						b := &varBinding{name: pat.Bindings[0], ty: ir.TyI32, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
						sc.vars[pat.Bindings[0]] = b
						sc.order = append(sc.order, b)
					}
					return
				}
				if (normEnum == "Result" && pat.Variant == "Err") || (normEnum == "Err") || (normEnum == "" && pat.Variant == "Err") {
					if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && sc != nil {
						var bt ir.Type = ir.TyI32
						if len(errSetDef.Members) == 1 {
							bt = errSetDef.Members[0]
						}
						b := &varBinding{name: pat.Bindings[0], ty: bt, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
						sc.vars[pat.Bindings[0]] = b
						sc.order = append(sc.order, b)
					}
					return
				}
				if ed := c.cf.Enums[normEnum]; ed != nil && errSetDef.HasMember(normEnum) {
					v, ok := ed.ByName[pat.Variant]
					if !ok {
						c.errf(pat.Pos, "KD2302", "", "unknown variant %q on enum %s", pat.Variant, ed.Name)
						return
					}
					if len(pat.Bindings) > len(v.Members()) {
						c.errf(pat.Pos, "KD2040", "", "too many bindings for %s.%s", ed.Name, pat.Variant)
					} else if sc != nil {
						for idx, bname := range pat.Bindings {
							if bname == "_" {
								continue
							}
							var field ir.FieldLayout
							var found bool
							if pat.Record {
								for _, pf := range v.PayloadFields {
									if pf.Name == bname {
										field = pf
										found = true
										break
									}
								}
							} else {
								field, found = v.Binding(idx, bname)
							}
							if !found {
								c.errf(pat.Pos, "KD2302", "", "unknown field %s in %s.%s", bname, ed.Name, pat.Variant)
								continue
							}
							b := &varBinding{name: bname, ty: field.Type, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
							sc.vars[bname] = b
							sc.order = append(sc.order, b)
						}
					}
					return
				}
				if errSetDef.HasMember(pat.Variant) && normEnum == "" {
					if len(pat.Bindings) == 1 && pat.Bindings[0] != "_" && sc != nil {
						if tag, ok := errSetDef.MemberTag(pat.Variant); ok {
							if mt, mok := errSetDef.MemberByTag(tag); mok {
								b := &varBinding{name: pat.Bindings[0], ty: mt, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
								sc.vars[pat.Bindings[0]] = b
								sc.order = append(sc.order, b)
							}
						}
					}
					return
				}
				return
			}
			if enumDef != nil {
				if pat.EnumName != "" && pat.EnumName != enumDef.Name && pat.EnumName != enumBase {
					c.errf(pat.Pos, "KD2302", "", "match arm pattern %s.%s does not match scrutinee enum %s", pat.EnumName, pat.Variant, enumDef.Name)
				} else if v, ok := enumDef.ByName[pat.Variant]; !ok {
					c.errf(pat.Pos, "KD2302", "", "unknown variant %q on enum %s", pat.Variant, enumDef.Name)
				} else {
					if !guarded {
						covered[pat.Variant] = true
					}
					if len(pat.Bindings) > len(v.Members()) {
						c.errf(pat.Pos, "KD2040", "", "too many bindings for %s.%s", enumDef.Name, pat.Variant)
					} else if sc != nil {
						for idx, bname := range pat.Bindings {
							if bname == "_" {
								continue
							}
							var field ir.FieldLayout
							var found bool
							if pat.Record {
								for _, pf := range v.PayloadFields {
									if pf.Name == bname {
										field = pf
										found = true
										break
									}
								}
							} else {
								field, found = v.Binding(idx, bname)
							}
							if !found {
								c.errf(pat.Pos, "KD2302", "", "unknown field %s in %s.%s", bname, enumDef.Name, pat.Variant)
								continue
							}
							b := &varBinding{name: bname, ty: field.Type, pos: pat.Pos, arenaDepth: ctx.curArena, declDepth: ctx.curArena}
							sc.vars[bname] = b
							sc.order = append(sc.order, b)
						}
					}
				}
			}
		case "lit":
			if pat.Lit != nil {
				c.checkExpr(pat.Lit, ctx, scrutTy)
			}
		}
	}

	for _, arm := range me.Arms {
		sc := newScope(ctx.scope, ctx.curArena, ctx.arenaNameMap[ctx.curArena])
		collectPat(arm.Pattern, arm.Guard != nil, sc)
		prev := ctx.scope
		ctx.scope = sc
		if arm.Guard != nil {
			c.checkExpr(arm.Guard, ctx, ir.TyBool)
		}
		var t ir.Type
		if arm.Block != nil {
			t = c.checkBlock(ctx, arm.Block, expected)
		} else if arm.Expr != nil {
			t = c.checkExpr(arm.Expr, ctx, expected)
		}
		if armTy.Kind == ir.TypeVoid && t.Kind != ir.TypeVoid && t.Kind != ir.TypeInvalid {
			armTy = t
		}
		c.checkLinearScopeExit(sc)
		ctx.scope = prev
	}

	if enumDef != nil && !hasCatchAll {
		var missing []string
		for _, v := range enumDef.Variants {
			if !covered[v.Name] {
				missing = append(missing, enumDef.Name+"::"+v.Name)
			}
		}
		if len(missing) > 0 {
			c.errf(me.Pos, "KD2301", "add arms for the missing variants or a `_ => ...` fallback arm",
				"non-exhaustive match on enum %s: missing %s", enumDef.Name, strings.Join(missing, ", "))
		}
	}

	c.cf.ExprTypes[me] = armTy
	return armTy
}

func (c *checker) checkExpr(e Expr, ctx *fnCheckCtx, expected ir.Type) ir.Type {
	ty, _ := c.checkExprWithDepth(e, ctx, expected)
	return ty
}

// checkExprWithDepth returns the static type and the maximum arena depth (0 = function root)
// from which any borrowed view/allocation in e originates.
func (c *checker) checkExprWithDepth(e Expr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int) {
	if e == nil {
		return ir.TyVoid, 0
	}
	var ty ir.Type
	var depth int

	switch ex := e.(type) {
	case *IntLitExpr:
		if ex.Suffix != "" {
			if t, ok := ir.LookupPrimitive(ex.Suffix); ok {
				ty = t
				c.checkIntLitFits128(ex.Pos, ex.Val, ex.Hi, false, ty)
				break
			}
		}
		if expected.IsInteger() && !expected.IsUnit() && expected.Kind != ir.TypeEnum {
			ty = expected
			c.checkIntLitFits128(ex.Pos, ex.Val, ex.Hi, false, expected)
		} else if expected.IsFloat() {
			ty = expected
		} else if ex.Hi != 0 {
			c.errf(ex.Pos, "KD2401", "add an explicit `u128` or `i128` suffix or contextual type annotation",
				"integer literal %s exceeds 64-bit default range", ex.Raw)
			ty = ir.TyU128
		} else {
			ty = ir.TyI64
		}

	case *DotEnumExpr:
		ty, depth = c.contextVariant(ex, nil, ctx, expected)

	case *FloatLitExpr:
		if ex.Suffix == "f32" {
			ty = ir.TyF32
		} else if ex.Suffix == "f64" {
			ty = ir.TyF64
		} else if expected.IsFloat() {
			ty = expected
		} else {
			ty = ir.TyF64
		}

	case *UnitLitExpr:
		ty = ex.Ty

	case *StringLitExpr:
		if ex.IsBytes {
			ty = ir.TySliceU8
		} else {
			ty = ir.TyStr
		}

	case *BoolLitExpr:
		ty = ir.TyBool

	case *NullLitExpr:
		if expected.Kind == ir.TypeOptional || expected.Kind == ir.TypePtr || expected.Kind == ir.TypeAny {
			ty = expected
		} else {
			ty = ir.TyAny
		}

	case *IdentExpr:
		if ctx != nil {
			if b := ctx.scope.lookup(ex.Name); b != nil {
				if b.moved {
					c.errf(ex.Pos, "KD3004", "linear handles like Fid can only be moved once",
						"use of moved linear binding %q", ex.Name)
				}
				ty = b.ty
				depth = b.arenaDepth
				break
			}
		}
		if cd, ok := c.cf.Consts[ex.Name]; ok {
			ty = cd.Type
		} else if gd, ok := c.cf.Globals[ex.Name]; ok {
			ty = gd.Type
		} else if sig, ok := c.cf.FnSigs[ex.Name]; ok {
			ty = sig.Ret
		} else {
			ty = ir.TyAny
		}

	case *ScopedIdentExpr:
		if ed, ok := c.cf.Enums[ex.Scope]; ok {
			ty, depth = c.enumVariant(ed, ex.Name, ex.Pos, nil, ctx)
		} else if expected.Kind == ir.TypeEnum {
			if info, ok := c.enumMeta[expected.Name]; ok && info.base == ex.Scope {
				if ed, ok := c.cf.Enums[expected.Name]; ok {
					c.cf.EnumLitTypes[ex] = expected.Name
					ty, depth = c.enumVariant(ed, ex.Name, ex.Pos, nil, ctx)
					break
				}
			}
			ty = ir.TyAny
		} else {
			ty = ir.TyAny
		}

	case *ParenExpr:
		ty, depth = c.checkExprWithDepth(ex.Inner, ctx, expected)

	case *TupleExpr:
		fields := make([]ir.Type, len(ex.Elems))
		for i, el := range ex.Elems {
			var elemExp ir.Type
			if expected.Kind == ir.TypeTuple && i < len(expected.Fields) {
				elemExp = expected.Fields[i]
			}
			c.rejectEscapingClosure(ctx, el, "tuple element")
			et, ed := c.checkExprWithDepth(el, ctx, elemExp)
			if elemExp.Kind != ir.TypeInvalid {
				c.checkAssignable(el.ExprPos(), elemExp, et, "tuple element")
			}
			if ed > depth {
				depth = ed
			}
			fields[i] = et
		}
		ty = ir.TupleOf(fields...)

	case *LambdaExpr:
		_, ty = c.checkLambda(ex, ctx, nil)

	case *UnaryExpr:
		if ex.Op == "-" {
			if il, ok := ex.Operand.(*IntLitExpr); ok {
				if il.Suffix != "" {
					if t, ok2 := ir.LookupPrimitive(il.Suffix); ok2 && t.IsInteger() && !t.IsUnit() && t.Kind != ir.TypeEnum {
						ty = t
						c.checkIntLitFits128(ex.Pos, il.Val, il.Hi, true, t)
						c.cf.ExprTypes[ex.Operand] = ty
						break
					}
				} else if expected.IsInteger() && !expected.IsUnit() && expected.Kind != ir.TypeEnum {
					ty = expected
					c.checkIntLitFits128(ex.Pos, il.Val, il.Hi, true, expected)
					c.cf.ExprTypes[ex.Operand] = ty
					break
				}
			}
		}
		opTy, opDepth := c.checkExprWithDepth(ex.Operand, ctx, expected)
		depth = opDepth
		switch ex.Op {
		case "!":
			ty = ir.TyBool
		case "-", "~":
			ty = opTy
		case "&":
			ty = ir.RefOf(opTy, false)
			if id, ok := ex.Operand.(*IdentExpr); ok && ctx != nil {
				if b := ctx.scope.lookup(id.Name); b != nil && b.declDepth > depth {
					depth = b.declDepth
				}
			}
		case "&mut":
			if ctx.isIterLocked(rootIdent(ex.Operand)) {
				c.errf(ex.Pos, "KD3306", "finish iterating before taking `&mut "+rootIdent(ex.Operand)+"`",
					"cannot mutably borrow %q while it is borrowed by an active iterator loop", rootIdent(ex.Operand))
			}
			c.checkMutableByteIndex(ex.Operand)
			ty = ir.RefOf(opTy, true)
			if id, ok := ex.Operand.(*IdentExpr); ok && ctx != nil {
				if b := ctx.scope.lookup(id.Name); b != nil && b.declDepth > depth {
					depth = b.declDepth
				}
			}
		case "*":
			if (opTy.Kind == ir.TypePtr || opTy.Kind == ir.TypeRef) && opTy.Elem != nil {
				ty = *opTy.Elem
			} else if opTy.Kind != ir.TypeInvalid {
				c.errf(ex.Pos, "KD2004", "only pointer (*T/*mut T) or reference (&T/&mut T) values can be dereferenced",
					"cannot dereference non-pointer value of type %s", opTy)
				ty = ir.TyInvalid
			} else {
				ty = ir.TyInvalid
			}
		default:
			ty = opTy
		}

	case *BinaryExpr:
		if ex.Op == "??" {
			lTy, lD := c.checkExprWithDepth(ex.Left, ctx, ir.TyInvalid)
			var inner ir.Type
			switch {
			case lTy.Kind == ir.TypeOptional && lTy.Elem != nil:
				inner = *lTy.Elem
			case lTy.Kind == ir.TypeResult && lTy.Elem != nil:
				inner = *lTy.Elem
			case lTy.Kind == ir.TypeInvalid || lTy.Kind == ir.TypeAny:
				inner = expected
			default:
				c.errf(ex.Pos, "KD2004", "left operand of `??` must be optional `?T` or result `!T`",
					"cannot apply `??` to %s", lTy)
				inner = ir.TyInvalid
			}
			rTy, rD := c.checkExprWithDepth(ex.Right, ctx, inner)
			depth = maxInt(lD, rD)
			if inner.Kind != ir.TypeInvalid && inner.Kind != ir.TypeAny {
				c.checkAssignable(ex.Pos, inner, rTy, "`??` fallback")
				ty = inner
			} else {
				ty = rTy
			}
			break
		}
		_, lIsDot := ex.Left.(*DotEnumExpr)
		_, rIsDot := ex.Right.(*DotEnumExpr)
		if (isUntypedIntLit(ex.Left) && !isUntypedIntLit(ex.Right)) || (lIsDot && !rIsDot && (ex.Op == "==" || ex.Op == "!=")) {
			rExp := expected
			if ex.Op == "==" || ex.Op == "!=" || isCompareOp(ex.Op) {
				rExp = ir.TyInvalid
			}
			rTy, rD := c.checkExprWithDepth(ex.Right, ctx, rExp)
			lExp := rTy
			if lExp.Kind == ir.TypeInvalid || lExp.Kind == ir.TypeAny {
				lExp = expected
			}
			lTy, lD := c.checkExprWithDepth(ex.Left, ctx, lExp)
			depth = maxInt(lD, rD)
			ty = c.checkBinaryOp(ex.Pos, ex.Op, lTy, rTy)
			break
		}
		lExp := expected
		if (ex.Op == "==" || ex.Op == "!=" || isCompareOp(ex.Op)) && expected.Kind == ir.TypeBool {
			lExp = ir.TyInvalid
		}
		lTy, lD := c.checkExprWithDepth(ex.Left, ctx, lExp)
		rExp := lTy
		if rExp.Kind == ir.TypeInvalid || rExp.Kind == ir.TypeAny {
			rExp = lExp
		}
		rTy, rD := c.checkExprWithDepth(ex.Right, ctx, rExp)
		depth = maxInt(lD, rD)
		ty = c.checkBinaryOp(ex.Pos, ex.Op, lTy, rTy)

	case *CastExpr:
		var from ir.Type
		from, depth = c.checkExprWithDepth(ex.Value, ctx, ir.TyInvalid)
		ty = c.resolveType(ex.TypeRef)
		if from.Equal(ir.TySliceU8) && ty.Equal(ir.TySliceMutU8) {
			c.errf(ex.Pos, "KD3005", "borrow mutable storage directly", "cannot cast []u8 to []mut u8")
		}

	case *FieldExpr:
		if ctx != nil && ctx.sig != nil && benchField(ctx.sig.Params, ctx.sig.Attrs, ex) == "N" {
			ty = ir.TyUsize
			break
		}
		baseTy, baseDepth := c.checkExprWithDepth(ex.Target, ctx, ir.TyInvalid)
		depth = baseDepth
		if (baseTy.Kind == ir.TypeRef || baseTy.Kind == ir.TypePtr) && baseTy.Elem != nil {
			baseTy = *baseTy.Elem
		}
		switch {
		case baseTy.Kind == ir.TypeStruct:
			if sd, ok := c.cf.Structs[baseTy.Name]; ok {
				if f, fok := sd.ByName[ex.Field]; fok {
					ty = f.Type
				} else {
					c.errf(ex.Pos, "KD2030", "", "struct %s has no field %q", sd.Name, ex.Field)
					ty = ir.TyInvalid
				}
			} else if c.isHostInteropFile() {
				ty = ir.TyAny
			} else {
				c.errf(ex.Pos, "KD2005", "declare or import struct "+baseTy.Name, "unknown struct type %q", baseTy.Name)
				ty = ir.TyInvalid
			}
		case baseTy.Kind == ir.TypeSlice || baseTy.Kind == ir.TypeArray || baseTy.Kind == ir.TypeStr:
			switch ex.Field {
			case "len":
				ty = ir.TyUsize
			case "ptr":
				ty = ir.PtrOf(ir.TyU8, baseTy.Mutable)
			default:
				c.errf(ex.Pos, "KD2030", "only `.len` and `.ptr` are valid fields on "+baseTy.String(),
					"type %s has no field %q", baseTy, ex.Field)
				ty = ir.TyInvalid
			}
		case baseTy.Kind == ir.TypeVec4f:
			// Support swizzles like .x, .y, .z, .w, .xxxx
			if len(ex.Field) == 1 && strings.ContainsAny(ex.Field, "xyzwrgba") {
				ty = ir.TyF32
			} else if len(ex.Field) == 4 && allCharsIn(ex.Field, "xyzwrgba") {
				ty = ir.TyVec4f
			} else {
				c.errf(ex.Pos, "KD2030", "", "type vec4f has no field %q", ex.Field)
				ty = ir.TyInvalid
			}
		case baseTy.Kind == ir.TypeVec4i:
			if len(ex.Field) == 1 && strings.ContainsAny(ex.Field, "xyzwrgba") {
				ty = ir.TyI32
			} else if len(ex.Field) == 4 && allCharsIn(ex.Field, "xyzwrgba") {
				ty = ir.TyVec4i
			} else {
				c.errf(ex.Pos, "KD2030", "", "type vec4i has no field %q", ex.Field)
				ty = ir.TyInvalid
			}
		case baseTy.Kind == ir.TypeMat4f && ex.Field == "col":
			ty = ir.ArrayOf(ir.TyVec4f, 4)
		case baseTy.Kind == ir.TypeResult:
			switch ex.Field {
			case "err":
				ty = ir.TyI32
			case "val":
				if baseTy.Elem != nil {
					ty = *baseTy.Elem
				} else {
					ty = ir.TyVoid
				}
			default:
				c.errf(ex.Pos, "KD2030", "only `.err` and `.val` are valid fields on "+baseTy.String(),
					"type %s has no field %q", baseTy, ex.Field)
				ty = ir.TyInvalid
			}
		case baseTy.Kind == ir.TypeOptional:
			switch ex.Field {
			case "has_val":
				ty = ir.TyBool
			case "val":
				if baseTy.Elem != nil {
					ty = *baseTy.Elem
				} else {
					ty = ir.TyVoid
				}
			default:
				c.errf(ex.Pos, "KD2030", "only `.has_val` and `.val` are valid fields on "+baseTy.String(),
					"type %s has no field %q", baseTy, ex.Field)
				ty = ir.TyInvalid
			}
		case baseTy.Kind == ir.TypeInvalid || baseTy.Kind == ir.TypeAny:
			ty = ir.TyAny
		default:
			c.errf(ex.Pos, "KD2030", "", "type %s has no field %q", baseTy, ex.Field)
			ty = ir.TyInvalid
		}

	case *IndexExpr:
		baseTy, baseDepth := c.checkExprWithDepth(ex.Target, ctx, ir.TyInvalid)
		c.checkExpr(ex.Index, ctx, ir.TyUsize)
		depth = baseDepth
		if (baseTy.Kind == ir.TypeSlice || baseTy.Kind == ir.TypeArray || baseTy.Kind == ir.TypePtr) && baseTy.Elem != nil {
			ty = *baseTy.Elem
		} else if baseTy.Kind == ir.TypeStr {
			ty = ir.TyU8
		} else if baseTy.Kind == ir.TypeVec4f {
			ty = ir.TyF32
		} else if baseTy.Kind == ir.TypeVec4i {
			ty = ir.TyI32
		} else if baseTy.Kind == ir.TypeVec16u8 {
			ty = ir.TyU8
		} else if baseTy.IsVector() {
			ty = *baseTy.Elem
		} else if baseTy.IsMask() {
			ty = ir.TyBool
		} else if baseTy.Kind == ir.TypeInvalid || baseTy.Kind == ir.TypeAny {
			ty = ir.TyAny
		} else {
			c.errf(ex.Pos, "KD2004", "index only slices `[]T`, arrays `[N]T`, pointers `*T`, `str`, or SIMD vectors",
				"cannot index value of type %s", baseTy)
			ty = ir.TyInvalid
		}

	case *SliceExpr:
		baseTy, baseDepth := c.checkExprWithDepth(ex.Target, ctx, ir.TyInvalid)
		if ex.Start != nil {
			c.checkExpr(ex.Start, ctx, ir.TyUsize)
		}
		if ex.End != nil {
			c.checkExpr(ex.End, ctx, ir.TyUsize)
		}
		depth = baseDepth
		switch baseTy.Kind {
		case ir.TypeSlice:
			ty = baseTy
		case ir.TypeArray:
			if baseTy.Elem != nil {
				ty = ir.SliceOf(*baseTy.Elem, c.isMutArrayTarget(ex.Target, ctx))
			} else {
				ty = ir.SliceOf(ir.TyU8, c.isMutArrayTarget(ex.Target, ctx))
			}
		case ir.TypeStr:
			ty = ir.TyStr
		default:
			ty = ir.TySliceU8
		}

	case *TryExpr:
		opTy, opDepth := c.checkExprWithDepth(ex.Operand, ctx, expected)
		depth = opDepth
		if opTy.Kind == ir.TypeResult && opTy.Elem != nil {
			ty = *opTy.Elem
		} else if opTy.Kind == ir.TypeOptional && opTy.Elem != nil {
			ty = *opTy.Elem
		} else {
			ty = opTy
		}

	case *RecvExpr:
		chTy := c.checkExpr(ex.Channel, ctx, ir.TyInvalid)
		if chTy.Kind == ir.TypeChan && chTy.Elem != nil {
			ty = *chTy.Elem
		} else if chTy.Kind == ir.TypeInvalid || chTy.Kind == ir.TypeAny {
			ty = ir.TyAny
		} else {
			c.errf(ex.Pos, "KD2004", "receive `<-ch` requires a channel value `chan<T>`",
				"cannot receive from non-channel type %s", chTy)
			ty = ir.TyInvalid
		}

	case *ChanExpr:
		if ex.Capacity != nil {
			c.checkExpr(ex.Capacity, ctx, ir.TyUsize)
		}
		ty = ir.ChanOf(c.resolveType(ex.ElemType))

	case *StructLitExpr:
		if ex.TypeName == "ErrorTrace" {
			c.ensureErrorTraceStruct()
		}
		if eName, vName, isEnumVar := splitEnumVariantName(ex.TypeName); isEnumVar {
			if ed, eok := c.lookupEnumByMaybeQualified(eName); eok {
				if v, vok := ed.ByName[vName]; vok {
					ordered := make([]string, len(v.PayloadFields))
					fieldMap := make(map[string]ir.FieldLayout, len(v.PayloadFields))
					for i, pf := range v.PayloadFields {
						ordered[i] = pf.Name
						fieldMap[pf.Name] = pf
					}
					seen := make(map[string]bool, len(ex.Fields))
					for _, fi := range ex.Fields {
						if pf, fok := fieldMap[fi.Name]; fok {
							seen[fi.Name] = true
							vt, fd := c.checkExprWithDepth(fi.Value, ctx, pf.Type)
							if len(c.borrowShape(pf.Type)) > 0 {
								depth = maxInt(depth, fd)
							}
							c.checkAssignable(fi.Pos, pf.Type, vt, ed.Name+"."+v.Name+"."+fi.Name)
						} else {
							c.checkExpr(fi.Value, ctx, ir.TyInvalid)
							c.errf(fi.Pos, "KD3210", "", "enum variant %s.%s has no field %q", ed.Name, v.Name, fi.Name)
						}
					}
					for _, pf := range v.PayloadFields {
						if !seen[pf.Name] {
							c.errf(ex.Pos, "KD3210", "supply field "+pf.Name, "missing payload field %q in %s.%s", pf.Name, ed.Name, v.Name)
						}
					}
					ety := ir.EnumType(ed.Name, ed.Repr)
					c.cf.EnumStructLits[ex] = &EnumStructLitInfo{
						EnumName: ed.Name,
						Variant:  v.Name,
						Tag:      v.Discriminant,
						Fields:   ordered,
						Ty:       ety,
					}
					ty = ety
					break
				}
			}
		}
		if resolvedName, handled := c.tryResolveGenericStructLit(ex, ctx, expected); handled {
			if resolvedName != "" {
				c.cf.StructLitTypes[ex] = resolvedName
				if sd, ok := c.cf.Structs[resolvedName]; ok {
					for _, fi := range ex.Fields {
						if fl, fok := sd.ByName[fi.Name]; fok {
							vt, fd := c.checkExprWithDepth(fi.Value, ctx, fl.Type)
							if len(c.borrowShape(fl.Type)) > 0 {
								depth = maxInt(depth, fd)
							}
							c.checkAssignable(fi.Pos, fl.Type, vt, sd.Name+"."+fi.Name)
						} else {
							c.errf(fi.Pos, "KD2030", "", "struct %s has no field %q", sd.Name, fi.Name)
						}
					}
					ty = ir.StructType(sd.Name)
				}
			} else {
				ty = ir.TyInvalid
			}
		} else if sd, ok := c.lookupStructByMaybeQualified(ex.TypeName); ok {
			if sd.Name != ex.TypeName {
				c.cf.StructLitTypes[ex] = sd.Name
			}
			for _, fi := range ex.Fields {
				c.rejectEscapingClosure(ctx, fi.Value, "struct field")
				if fl, fok := sd.ByName[fi.Name]; fok {
					vt, fd := c.checkExprWithDepth(fi.Value, ctx, fl.Type)
					if len(c.borrowShape(fl.Type)) > 0 {
						depth = maxInt(depth, fd)
					}
					c.checkAssignable(fi.Pos, fl.Type, vt, sd.Name+"."+fi.Name)
				} else {
					c.errf(fi.Pos, "KD2030", "", "struct %s has no field %q", sd.Name, fi.Name)
				}
			}
			ty = ir.StructType(sd.Name)
		} else if c.isHostInteropFile() {
			for _, fi := range ex.Fields {
				c.checkExpr(fi.Value, ctx, ir.TyInvalid)
			}
			ty = ir.StructType(ex.TypeName)
		} else {
			for _, fi := range ex.Fields {
				c.checkExpr(fi.Value, ctx, ir.TyInvalid)
			}
			c.errf(ex.Pos, "KD2005", "declare or import struct "+ex.TypeName, "unknown struct %q", ex.TypeName)
			ty = ir.TyInvalid
		}

	case *ArrayLitExpr:
		var elemExp ir.Type
		if expected.Kind == ir.TypeArray && expected.Elem != nil {
			elemExp = *expected.Elem
		} else if expected.Kind == ir.TypeSlice && expected.Elem != nil {
			elemExp = *expected.Elem
		}
		var elemTy ir.Type = elemExp
		for _, el := range ex.Elems {
			c.rejectEscapingClosure(ctx, el, "array element")
			et := c.checkExpr(el, ctx, elemExp)
			c.checkAssignable(el.ExprPos(), elemTy, et, "array element")
			if elemTy.Kind == ir.TypeInvalid {
				elemTy = et
			}
		}
		if elemTy.Kind == ir.TypeInvalid {
			elemTy = ir.TyU8
		}
		ty = ir.ArrayOf(elemTy, uint32(len(ex.Elems)))

	case *CallExpr:
		ty, depth = c.checkCallExpr(ex, ctx, expected)

	case *IfExpr:
		ty = c.checkIfExpr(ctx, ex, expected)

	case *MatchExpr:
		ty = c.checkMatchExpr(ctx, ex, expected)

	case *ParExpr:
		ty = c.checkBlock(ctx, ex.Body, expected)
		c.checkParDataRaces(ex, ctx)

	case *IntrinsicExpr:
		switch ex.Kind {
		case "sizeof":
			_ = c.resolveType(ex.TypeRef)
			ty = ir.TyUsize
		case "offsetof":
			if sd, ok := c.cf.Structs[ex.TypeName]; ok {
				if _, fok := sd.ByName[ex.Field]; !fok {
					c.errf(ex.Pos, "KD2030", "", "@offsetof: struct %s has no field %q", sd.Name, ex.Field)
				}
			}
			ty = ir.TyUsize
		case "at":
			c.checkExpr(ex.Arg, ctx, ir.TyU32)
			ty = ir.PtrOf(ir.StructType(ex.TypeName), true)
		case "bytes", "mdpp":
			ty = ir.TySliceU8
		case "mdpp_file", "embed_bytes", "embed_str":
			baseFile := ex.SourceFile
			if baseFile == "" && c.cf != nil && c.cf.File != nil {
				baseFile = c.cf.File.Filename
			}
			full, perr := ResolveMDPPFilePath(baseFile, ex.StrVal)
			if perr != nil {
				c.errf(ex.Pos, "KD5003", "use a safe relative path inside the source directory", "%v", perr)
			} else if _, serr := os.Stat(full); serr != nil {
				c.errf(ex.Pos, "KD5003", "ensure the embedded file exists relative to the compiling source file",
					"%s %q: %v", ex.Kind, ex.StrVal, serr)
			}
			if ex.Kind == "embed_str" {
				ty = ir.TyStr
			} else {
				ty = ir.TySliceU8
			}
		}
	}

	c.cf.ExprTypes[e] = ty
	// Reading a scalar from an arena-backed view copies the value.
	if ty.IsNumeric() || ty.Kind == ir.TypeBool {
		depth = 0
	}
	if ctx != nil && ctx.borrows != nil {
		c.recordBorrow(ctx, e, ty, expected)
	}
	return ty, depth
}

// The benchmark handle exists only in a harness. Its sole ABI argument is
// the calibrated iteration count. Timer and consume operations lower to
// private intrinsics, so ordinary user types named Bench remain untouched.
func benchField(params []ir.Local, attrs []string, fe *FieldExpr) string {
	id, ok := fe.Target.(*IdentExpr)
	if ok && len(params) == 1 && params[0].Name == id.Name && slices.Contains(attrs, "bench.context") {
		return fe.Field
	}
	return ""
}

func (c *checker) contextVariant(ex *DotEnumExpr, args []Expr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int) {
	if expected.Kind != ir.TypeEnum {
		c.errf(ex.Pos, "KD2004", "add an explicit enum type annotation or write EnumName."+ex.Variant, "cannot infer enum type for contextual variant .%s", ex.Variant)
		return ir.TyInvalid, 0
	}
	ed := c.cf.Enums[expected.Name]
	if ed == nil {
		c.errf(ex.Pos, "KD2030", "", "unknown enum %s for contextual variant .%s", expected.Name, ex.Variant)
		return ir.TyInvalid, 0
	}
	c.cf.DotEnumTypes[ex] = ed.Name
	return c.enumVariant(ed, ex.Variant, ex.Pos, args, ctx)
}

// Check named and contextual constructors against the same specialized payload.
func (c *checker) enumVariant(ed *ir.EnumDef, name string, pos ir.Pos, args []Expr, ctx *fnCheckCtx) (ir.Type, int) {
	v, ok := ed.ByName[name]
	if !ok {
		c.errf(pos, "KD2302", "", "unknown variant %s.%s", ed.Name, name)
		return ir.TyInvalid, 0
	}
	fields := v.Members()
	if len(args) != len(fields) {
		c.errf(pos, "KD2040", "", "%s.%s expects %d arguments, got %d", ed.Name, name, len(fields), len(args))
	}
	depth := 0
	for i, a := range args {
		var want ir.Type
		if i < len(fields) {
			want = fields[i].Type
		}
		got, d := c.checkExprWithDepth(a, ctx, want)
		depth = maxInt(depth, d)
		c.checkAssignable(a.ExprPos(), want, got, ed.Name+"."+name)
		c.consumeIfLinearMove(ctx, a)
	}
	return ir.EnumType(ed.Name, ed.Repr), depth
}

func (c *checker) checkCallExpr(ex *CallExpr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int) {
	if ty, depth, handled := c.checkLocalClosureCall(ex, ctx); handled {
		return ty, depth
	}
	if ty, depth, handled := c.checkIterCall(ex, ctx); handled {
		return ty, depth
	}
	if ty, depth, handled := c.checkGrantCall(ex, ctx, expected); handled {
		return ty, depth
	}
	for _, a := range ex.Args {
		c.rejectEscapingClosure(ctx, a, "function call")
	}
	if dot, ok := ex.Callee.(*DotEnumExpr); ok {
		return c.contextVariant(dot, ex.Args, ctx, expected)
	}
	if fe, ok := ex.Callee.(*FieldExpr); ok && ctx != nil && ctx.sig != nil {
		if op := benchField(ctx.sig.Params, ctx.sig.Attrs, fe); op != "" {
			n := 0
			switch op {
			case "ResetTimer", "StopTimer":
			case "Consume":
				n = 1
			default:
				c.errf(ex.Pos, "KD2040", "use ResetTimer, StopTimer or Consume", "unknown Bench method %s", op)
			}
			if len(ex.Args) != n {
				c.errf(ex.Pos, "KD2040", "", "Bench.%s expects %d arguments", op, n)
			}
			for _, a := range ex.Args {
				if c.checkExpr(a, ctx, ir.TyInvalid).Kind == ir.TypeVoid {
					c.errf(ex.Pos, "KD2040", "", "Bench.Consume expects a value")
				}
			}
			return ir.TyVoid, 0
		}
	}
	// Method call syntax: target.method(args...)
	if fe, ok := ex.Callee.(*FieldExpr); ok {
		recvTy, recvDepth := c.checkExprWithDepth(fe.Target, ctx, ir.TyInvalid)
		if (recvTy.Kind == ir.TypeSlice || recvTy.Kind == ir.TypeArray) && (fe.Field == "split_at_mut_left" || fe.Field == "split_at_mut_right") {
			if len(ex.Args) != 1 {
				c.errf(ex.Pos, "KD2040", "", "%s expects one split index", fe.Field)
			}
			for _, a := range ex.Args {
				at := c.checkExpr(a, ctx, ir.TyUsize)
				c.checkAssignable(a.ExprPos(), ir.TyUsize, at, "split index")
			}
			if recvTy.Kind == ir.TypeArray && recvTy.Elem != nil {
				recvTy = ir.SliceOf(*recvTy.Elem, c.isMutArrayTarget(fe.Target, ctx))
			}
			if !recvTy.Mutable {
				c.errf(ex.Pos, "KD3005", "use a mutable array or slice", "%s requires mutable storage", fe.Field)
			}
			return recvTy, recvDepth
		}
		if sig, ok := ir.IntegerSignature(fe.Field, recvTy); ok {
			if pair := ir.NumericPair(sig.Result.Name); pair != nil && c.cf.Structs[pair.Name] == nil {
				if err := pair.ComputeLayout(c.cf.PtrSize, nil, nil); err != nil {
					c.errf(ex.Pos, "KD2004", "", "%s", err)
				}
				c.cf.Structs[pair.Name] = pair
				c.cf.StructOrder = append(c.cf.StructOrder, pair)
			}
			return c.numericArgs(ex, ctx, fe.Field, sig, 0), 0
		}
		// Caller-buffered error context propagation: res.context("static literal")
		if recvTy.Kind == ir.TypeResult && fe.Field == "context" {
			for _, a := range ex.Args {
				c.checkExpr(a, ctx, ir.TyInvalid)
			}
			return recvTy, recvDepth
		}
		// First-class ?T Optional ergonomics: is_some(), is_none(), unwrap_or(fallback).
		if recvTy.Kind == ir.TypeOptional && recvTy.Elem != nil {
			switch fe.Field {
			case "is_some", "is_none":
				if len(ex.Args) != 0 {
					c.errf(ex.Pos, "KD2040", "", "%s() expects 0 arguments, got %d", fe.Field, len(ex.Args))
				}
				for _, a := range ex.Args {
					c.checkExpr(a, ctx, ir.TyInvalid)
				}
				return ir.TyBool, 0
			case "unwrap_or":
				if len(ex.Args) != 1 {
					c.errf(ex.Pos, "KD2040", "", "unwrap_or() expects 1 argument, got %d", len(ex.Args))
					for _, a := range ex.Args {
						c.checkExpr(a, ctx, ir.TyInvalid)
					}
					return *recvTy.Elem, recvDepth
				}
				fbTy, fbDepth := c.checkExprWithDepth(ex.Args[0], ctx, *recvTy.Elem)
				c.checkAssignable(ex.Args[0].ExprPos(), *recvTy.Elem, fbTy, "unwrap_or fallback")
				return *recvTy.Elem, maxInt(recvDepth, fbDepth)
			}
		}
		// Inherent receiver methods (`fn (self: &T) m(...)`, `&mut T`, or `T`) with auto-borrow/deref.
		baseTy := recvTy
		if (baseTy.Kind == ir.TypeRef || baseTy.Kind == ir.TypePtr) && baseTy.Elem != nil {
			baseTy = *baseTy.Elem
		}
		if (baseTy.Kind == ir.TypeStruct || baseTy.Kind == ir.TypeEnum) && baseTy.Name != "" {
			if mi := c.receiverMethod(baseTy, fe.Field, ex.Pos); mi != nil {
				return c.checkReceiverCall(ctx, ex, fe, mi, baseTy, recvTy, recvDepth)
			}
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		// Arena allocation method (e.g. `frame.alloc(...)`, `frame.buf(...)`):
		// result inherits the arena's exact region depth!
		if recvTy.Kind == ir.TypeArena || (recvTy.Kind == ir.TypeRef && recvTy.Elem != nil && recvTy.Elem.Kind == ir.TypeArena) {
			arenaD := recvDepth
			if id, ok := fe.Target.(*IdentExpr); ok && ctx != nil {
				if b := ctx.scope.lookup(id.Name); b != nil {
					arenaD = b.arenaDepth
				}
			}
			if fe.Field == "remaining" {
				return ir.TyUsize, 0
			}
			if expected.Kind != ir.TypeInvalid && expected.Kind != ir.TypeVoid {
				return expected, arenaD
			}
			return ir.TySliceMutU8, arenaD
		}
		// Physical unit / numeric explicit conversion helpers and zero-alloc str / []u8 dot methods.
		if recvTy.Kind == ir.TypeStr {
			switch fe.Field {
			case "bytes":
				if len(ex.Args) != 0 {
					c.errf(ex.Pos, "KD2040", "", "str.bytes() expects 0 arguments, got %d", len(ex.Args))
				}
				return ir.TySliceU8, recvDepth
			case "trim":
				if len(ex.Args) != 0 {
					c.errf(ex.Pos, "KD2040", "", "str.trim() expects 0 arguments, got %d", len(ex.Args))
				}
				return ir.TyStr, recvDepth
			case "contains", "starts_with", "ends_with":
				if len(ex.Args) != 1 {
					c.errf(ex.Pos, "KD2040", "", "str.%s() expects 1 argument, got %d", fe.Field, len(ex.Args))
				} else {
					at := c.cf.ExprTypes[ex.Args[0]]
					c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, at, "argument 1 of str."+fe.Field)
				}
				return ir.TyBool, 0
			}
		}
		if recvTy.Kind == ir.TypeSlice && recvTy.Elem != nil && recvTy.Elem.Kind == ir.TypeU8 {
			if fe.Field == "as_str" {
				if len(ex.Args) != 0 {
					c.errf(ex.Pos, "KD2040", "", "[]u8.as_str() expects 0 arguments, got %d", len(ex.Args))
				}
				return ir.TyStr, recvDepth
			}
		}
		switch fe.Field {
		case "as_u64":
			return ir.TyU64, 0
		case "as_i64":
			return ir.TyI64, 0
		case "as_u32":
			return ir.TyU32, 0
		case "as_usize":
			return ir.TyUsize, 0
		case "as_bytes":
			if recvTy.IsByteArray() {
				if len(ex.Args) != 0 {
					c.errf(ex.Pos, "KD2040", "", "%s.as_bytes() expects 0 arguments, got %d", recvTy, len(ex.Args))
				}
				if rootIdent(fe.Target) == "" {
					c.errf(ex.Pos, "KD3002", "bind the array before calling as_bytes()", "cannot borrow a temporary array")
				}
			}
			return ir.TySliceU8, recvDepth
		}
		if recvTy.Kind != ir.TypeInvalid && recvTy.Kind != ir.TypeAny && !c.isHostInteropFile() {
			c.errf(ex.Pos, "KD2030", "", "type %s has no method %q", recvTy, fe.Field)
			return ir.TyInvalid, 0
		}
		return ir.TyAny, recvDepth
	}

	// Scoped calls (e.g., plan9::open, plan9::clunk, clock::mono, simd::fma, Enum::Variant(...))
	if sc, ok := ex.Callee.(*ScopedIdentExpr); ok {
		// Tuple enum constructor (concrete or instantiated generic enum matching expected)?
		var ed *ir.EnumDef
		if found, ok := c.cf.Enums[sc.Scope]; ok {
			ed = found
		} else if expected.Kind == ir.TypeEnum {
			if info, ok := c.enumMeta[expected.Name]; ok && info.base == sc.Scope {
				ed = c.cf.Enums[expected.Name]
				if ed != nil {
					c.cf.EnumLitTypes[sc] = expected.Name
				}
			}
		}
		if ed != nil {
			return c.enumVariant(ed, sc.Name, ex.Pos, ex.Args, ctx)
		}

		// Record implicit Plan 9 capability requirements for std/sys capability calls.
		c.recordBuiltinCapabilityCall(sc, ex.Args, ex.Pos, ctx)

		if retTy, retDepth, handled := c.checkScopedBuiltinCall(sc, ex, ctx, expected); handled {
			return retTy, retDepth
		}

		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
			if sc.Name == "clunk" {
				c.consumeIfLinearMove(ctx, a)
			}
		}

		switch sc.FullName() {
		case "plan9::open":
			return ir.ResultOf(ir.TyFid, nil), 0
		case "p9::open":
			return ir.TyFid, 0
		case "p9::read", "p9::write":
			return ir.TyI64, 0
		case "clock::mono", "clock::mono_ns":
			return ir.ResultOf(ir.TyDuration, nil), 0
		default:
			if expected.Kind != ir.TypeInvalid && expected.Kind != ir.TypeVoid {
				return expected, 0
			}
			return ir.TyAny, 0
		}
	}

	// Direct function call
	if id, ok := ex.Callee.(*IdentExpr); ok {
		if retTy, retDepth, handled := c.tryResolveGenericCall(ex, id, ctx, expected); handled {
			return retTy, retDepth
		}
		if ctx != nil {
			ctx.callees[id.Name] = true
		}
		if sig, ok := c.cf.FnSigs[id.Name]; ok {
			if len(ex.Args) != len(sig.Params) {
				c.errf(ex.Pos, "KD2040", "", "function %s expects %d argument(s), got %d", id.Name, len(sig.Params), len(ex.Args))
			}
			maxDepth := 0
			for i, arg := range ex.Args {
				var pty ir.Type
				if i < len(sig.Params) {
					pty = sig.Params[i].Type
				}
				at, ad := c.checkExprWithDepth(arg, ctx, pty)
				if ad > maxDepth {
					maxDepth = ad
				}
				if i < len(sig.Params) {
					c.checkAssignable(arg.ExprPos(), pty, at, fmt.Sprintf("argument %d of %s", i+1, id.Name))
				}
				if pty.Kind == ir.TypeFid {
					c.consumeIfLinearMove(ctx, arg)
				}
			}
			retDepth := 0
			if len(c.borrowShape(sig.Ret)) != 0 {
				retDepth = maxDepth
			}
			return sig.Ret, retDepth
		}
		// Builtin helpers like `clunk(fd)`, `assert(cond)`, `some(x)`, `print(...)`,
		// `money_mul_bps(m, bps)`, `vec4f(...)`, `vec4i(...)`, `sizeof(T)`, math helpers.
		if retTy, retDepth, handled := c.checkDirectBuiltinCall(id, ex, ctx, expected); handled {
			return retTy, retDepth
		}
		if id.Name == "some" && len(ex.Args) == 1 {
			innerExp := ir.TyInvalid
			if expected.Kind == ir.TypeOptional && expected.Elem != nil {
				innerExp = *expected.Elem
			}
			at, ad := c.checkExprWithDepth(ex.Args[0], ctx, innerExp)
			if innerExp.Kind != ir.TypeInvalid && innerExp.Kind != ir.TypeAny {
				c.checkAssignable(ex.Args[0].ExprPos(), innerExp, at, "argument 1 of some")
				return expected, ad
			}
			return ir.OptionalOf(at), ad
		}
		maxDepth := 0
		for _, a := range ex.Args {
			_, ad := c.checkExprWithDepth(a, ctx, ir.TyInvalid)
			if ad > maxDepth {
				maxDepth = ad
			}
			if id.Name == "clunk" {
				c.consumeIfLinearMove(ctx, a)
			}
		}
		if !c.isKnownFreeBuiltin(id.Name) && !c.isImportedItem(id.Name) && !c.isHostInteropFile() {
			c.errf(ex.Pos, "KD2002", "declare `func "+id.Name+"(...)` or import the package defining it",
				"undefined function %q", id.Name)
			return ir.TyInvalid, 0
		}
		return ir.TyAny, 0
	}

	// Indirect / expression callee
	calleeTy, _ := c.checkExprWithDepth(ex.Callee, ctx, ir.TyInvalid)
	for _, a := range ex.Args {
		c.checkExpr(a, ctx, ir.TyInvalid)
	}
	if calleeTy.Kind != ir.TypeInvalid && calleeTy.Kind != ir.TypeAny && !c.isHostInteropFile() {
		c.errf(ex.Pos, "KD2004", "", "cannot call non-function value of type %s", calleeTy)
		return ir.TyInvalid, 0
	}
	return ir.TyAny, 0
}

func unwrapParens(e Expr) Expr {
	for {
		pe, ok := e.(*ParenExpr)
		if !ok {
			return e
		}
		e = pe.Inner
	}
}

func (c *checker) checkMutableByteIndex(e Expr) {
	if idx, ok := unwrapParens(e).(*IndexExpr); ok && c.cf.ExprTypes[idx.Target].Equal(ir.TySliceU8) {
		c.errf(idx.Pos, "KD3005", "use a []mut u8 destination", "cannot mutate through immutable []u8")
	}
}

func rootIdent(e Expr) string {
	switch x := e.(type) {
	case *ParenExpr:
		return rootIdent(x.Inner)
	case *IdentExpr:
		return x.Name
	case *FieldExpr:
		return rootIdent(x.Target)
	case *IndexExpr:
		return rootIdent(x.Target)
	case *UnaryExpr:
		if x.Op == "*" {
			return rootIdent(x.Operand)
		}
	case *SliceExpr:
		return rootIdent(x.Target)
	}
	return ""
}

func pathsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+".") || strings.HasPrefix(b, a+".")
}

func (c *checker) consumeIfLinearMove(ctx *fnCheckCtx, e Expr) {
	if ctx == nil || e == nil {
		return
	}
	if id, ok := e.(*IdentExpr); ok {
		if b := ctx.scope.lookup(id.Name); b != nil && (b.ty.Kind == ir.TypeFid || b.ty.Kind == ir.TypeGrant) {
			b.consumed = true
			b.moved = true
		}
	}
}

func (c *checker) recordBuiltinCapabilityCall(sc *ScopedIdentExpr, args []Expr, pos ir.Pos, ctx *fnCheckCtx) {
	if ctx == nil {
		return
	}
	var req *ir.UsesRow
	switch sc.Scope {
	case "clock", "sys::clock":
		req = &ir.UsesRow{Path: "/clock", Mode: ir.CapRO, Pos: pos}
	case "rand", "sys::rand":
		req = &ir.UsesRow{Path: "/rand", Mode: ir.CapRO, Pos: pos}
	case "os", "sys::os":
		if sc.Name == "env" {
			req = &ir.UsesRow{Path: "/env", Mode: ir.CapRO, Pos: pos}
		}
	case "fs", "sys::fs":
		switch sc.Name {
		case "read_file", "mmap_ro", "open_ro", "pread", "fsize", "close":
			req = &ir.UsesRow{Path: "/fs", Mode: ir.CapRO, Pos: pos}
		case "write_file", "create_executable":
			req = &ir.UsesRow{Path: "/fs", Mode: ir.CapWO, Pos: pos}
		case "exists":
			req = &ir.UsesRow{Path: "/fs", Mode: ir.CapStat, Pos: pos}
		case "open_append", "open_rw", "pwrite", "append", "fsync", "truncate", "rename", "sync_dir", "mkdir_all":
			req = &ir.UsesRow{Path: "/fs", Mode: ir.CapRW, Pos: pos}
		}
	case "plan9", "sys::plan9", "p9", "sys::p9":
		if sc.Name == "open" && len(args) >= 1 {
			openPath := ""
			if sl, ok := args[0].(*StringLitExpr); ok {
				openPath = sl.Val
			} else if id, ok := args[0].(*IdentExpr); ok {
				if cd, ok := c.cf.Consts[id.Name]; ok && cd.Type.Kind == ir.TypeStr {
					openPath = cd.ValStr
				}
			}
			if strings.HasPrefix(openPath, "/") {
				mode := ir.CapRO
				if len(args) >= 2 {
					if s2, ok := args[1].(*ScopedIdentExpr); ok {
						switch strings.ToLower(s2.Name) {
						case "write", "append", "create", "rdwr", "rw":
							mode = ir.CapRW
						case "wo", "writeonly":
							mode = ir.CapWO
						}
					}
				}
				req = &ir.UsesRow{Path: openPath, Mode: mode, Pos: pos}
			}
		}
	case "gpu", "sys::gpu":
		req = &ir.UsesRow{Path: "/gpu", Mode: ir.CapRW, Pos: pos}
	case "dom", "sys::dom":
		req = &ir.UsesRow{Path: "/dom", Mode: ir.CapRW, Pos: pos}
	case "net", "sys::net":
		row := NetCapability(sc.Name)
		row.Pos = pos
		req = &row
	case "proc", "sys::proc":
		row := ProcCapability(sc.Name)
		row.Pos = pos
		req = &row
	}
	if req != nil && !ctx.scope.hasMountedCap(*req) {
		ctx.directCaps = append(ctx.directCaps, *req)
	}
}

func isUntypedIntLit(e Expr) bool {
	il, ok := e.(*IntLitExpr)
	return ok && il.Suffix == ""
}

func (c *checker) checkIntLitFits(pos ir.Pos, val uint64, neg bool, ty ir.Type) {
	c.checkIntLitFits128(pos, val, 0, neg, ty)
}

func (c *checker) checkIntLitFits128(pos ir.Pos, lo, hi uint64, neg bool, ty ir.Type) {
	code := "KD2004"
	if ty.Is128Bit() || hi != 0 {
		code = "KD2401"
	}
	if neg {
		switch ty.Kind {
		case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeU128, ir.TypeUsize:
			if lo != 0 || hi != 0 {
				c.errf(pos, code, "use a non-negative value or a signed integer type",
					"integer literal -%s underflows unsigned type %s", ir.Uint128{Lo: lo, Hi: hi}.FormatUint128(), ty)
			}
			return
		}
		var maxAbs ir.Uint128
		switch ty.Kind {
		case ir.TypeI8:
			maxAbs = ir.Uint128{Lo: 128}
		case ir.TypeI16:
			maxAbs = ir.Uint128{Lo: 32768}
		case ir.TypeI32:
			maxAbs = ir.Uint128{Lo: 0x80000000}
		case ir.TypeI64, ir.TypeIsize:
			maxAbs = ir.Uint128{Lo: 0x8000000000000000}
		case ir.TypeI128:
			maxAbs = ir.MinInt128
		default:
			return
		}
		if (ir.Uint128{Lo: lo, Hi: hi}).CmpU(maxAbs) > 0 {
			c.errf(pos, code, fmt.Sprintf("use a value in range -%s..=%s or a wider integer type", maxAbs.FormatUint128(), maxAbs.Sub(ir.Uint128{Lo: 1}).FormatUint128()),
				"integer literal -%s overflows type %s", ir.Uint128{Lo: lo, Hi: hi}.FormatUint128(), ty)
		}
		return
	}
	var max ir.Uint128
	switch ty.Kind {
	case ir.TypeU8:
		max = ir.Uint128{Lo: 255}
	case ir.TypeU16:
		max = ir.Uint128{Lo: 65535}
	case ir.TypeU32:
		max = ir.Uint128{Lo: 0xFFFFFFFF}
	case ir.TypeU64, ir.TypeUsize:
		max = ir.Uint128{Lo: ^uint64(0)}
	case ir.TypeU128:
		return
	case ir.TypeI8:
		max = ir.Uint128{Lo: 127}
	case ir.TypeI16:
		max = ir.Uint128{Lo: 32767}
	case ir.TypeI32:
		max = ir.Uint128{Lo: 0x7FFFFFFF}
	case ir.TypeI64, ir.TypeIsize:
		max = ir.Uint128{Lo: 0x7FFFFFFFFFFFFFFF}
	case ir.TypeI128:
		max = ir.MaxInt128
	default:
		return
	}
	if (ir.Uint128{Lo: lo, Hi: hi}).CmpU(max) > 0 {
		c.errf(pos, code, fmt.Sprintf("use a value in range 0..=%s or a wider integer type", max.FormatUint128()),
			"integer literal %s overflows type %s", ir.Uint128{Lo: lo, Hi: hi}.FormatUint128(), ty)
	}
}

func stmtAlwaysDiverges(st Stmt) bool {
	switch s := st.(type) {
	case *ReturnStmt, *BreakStmt, *ContinueStmt, *FailStmt:
		return true
	case *Block:
		return blockAlwaysDiverges(s)
	case *ExprStmt:
		if ife, ok := s.Expr.(*IfExpr); ok && ife.Else != nil {
			return blockAlwaysDiverges(ife.Then) && stmtAlwaysDiverges(ife.Else)
		}
	case *IfExpr:
		if s.Else != nil {
			return blockAlwaysDiverges(s.Then) && stmtAlwaysDiverges(s.Else)
		}
	}
	return false
}

func blockAlwaysDiverges(b *Block) bool {
	if b == nil {
		return false
	}
	for _, st := range b.Stmts {
		if stmtAlwaysDiverges(st) {
			return true
		}
	}
	return false
}

func (c *checker) checkBinaryOp(pos ir.Pos, op string, l, r ir.Type) ir.Type {
	if l.Kind == ir.TypeInvalid || r.Kind == ir.TypeInvalid || l.Kind == ir.TypeAny || r.Kind == ir.TypeAny {
		if isCompareOp(op) || op == "&&" || op == "||" {
			return ir.TyBool
		}
		if l.Kind != ir.TypeAny && l.Kind != ir.TypeInvalid {
			return l
		}
		return r
	}

	// Physical unit dimensional arithmetic enforcement (Duration / Bytes / Money).
	if l.IsUnit() || r.IsUnit() {
		if result := ir.UnitBinaryResult(op, l, r); result.Kind != ir.TypeInvalid {
			return result
		}
		if l.IsUnit() && l.Kind == r.Kind {
			c.errf(pos, "KD2101", "only +, -, /, and comparisons are directly valid between matching physical units",
				"operator %q not valid on physical unit %s", op, l)
			return ir.TyInvalid
		}
		c.errf(pos, "KD2101", "convert explicitly with .as_u64()/.as_i64(), or scale units with * / by an integer",
			"cannot combine physical unit %s with %s using %q", l, r, op)
		return ir.TyInvalid
	}

	if l.IsVector() || r.IsVector() {
		if !l.Equal(r) {
			c.errf(pos, "KD2411", "", "incompatible SIMD vector operands: %s vs %s", l.String(), r.String())
			return ir.TyInvalid
		}
		if isCompareOp(op) {
			return ir.MaskOf(l.ArrayLen)
		}
		switch op {
		case "+", "-", "*", "/":
			return l
		default:
			c.errf(pos, "KD2411", "", "unsupported operator %q on %s", op, l.String())
			return ir.TyInvalid
		}
	}
	if op == "&&" || op == "||" {
		return ir.TyBool
	}
	if isCompareOp(op) {
		return ir.TyBool
	}
	if l.Kind == ir.TypeMat4f && r.Kind == ir.TypeVec4f && op == "*" {
		return ir.TyVec4f
	}
	if l.IsSIMD() {
		return l
	}
	if r.IsSIMD() {
		return r
	}
	if l.IsFloat() || r.IsFloat() {
		if l.Kind == ir.TypeF32 && r.Kind == ir.TypeF32 {
			return ir.TyF32
		}
		return ir.TyF64
	}
	return l
}

func (c *checker) checkAssignable(pos ir.Pos, want, got ir.Type, context string) {
	if want.Kind == ir.TypeInvalid || got.Kind == ir.TypeInvalid || want.Kind == ir.TypeAny || got.Kind == ir.TypeAny {
		return
	}
	if want.Equal(got) {
		return
	}
	// Physical unit strictness: never implicitly convert raw ints/floats to/from Duration, Bytes, Money!
	if want.IsUnit() || got.IsUnit() {
		c.errf(pos, "KD2101", "use a physical unit literal (e.g. 10ms, 64KiB, $2.50) or explicit .as_u64()/.as_i64()",
			"unit mismatch in %s: expected %s, got %s", context, want, got)
		return
	}
	// Allow integer literal / compatible integer & wire-endian interop (e.g., u32 -> u32le).
	if ir.SameNumberFamily(want, got) {
		return
	}
	// Allow returning T inside !T or assigning T into ?T.
	if want.Kind == ir.TypeOptional && want.Elem != nil && want.Elem.Equal(got) {
		return
	}
	if want.Kind == ir.TypeResult && want.Elem != nil && want.Elem.Equal(got) {
		return
	}
	if ir.IsTypedErrorResult(want) && ir.IsTypedErrorResult(got) && want.Elem != nil && got.Elem != nil && want.Elem.Equal(*got.Elem) {
		if want.ErrType.Name == got.ErrType.Name {
			return
		}
		wantES := c.cf.ErrorSets[want.ErrType.Name]
		gotES := c.cf.ErrorSets[got.ErrType.Name]
		if wantES != nil && gotES != nil {
			allOk := true
			for _, m := range gotES.Members {
				if !wantES.HasMember(m.String()) && !wantES.HasMember(m.Name) {
					allOk = false
					break
				}
			}
			if allOk {
				return
			}
		}
	}
	// Allow immutable slice view of mutable slice ([]mut T -> []T) or array ([N]T -> []T).
	if want.Kind == ir.TypeSlice && !want.Mutable && got.Kind == ir.TypeSlice && want.Elem != nil && got.Elem != nil && want.Elem.Equal(*got.Elem) {
		return
	}
	if want.Kind == ir.TypeSlice && got.Kind == ir.TypeArray && want.Elem != nil && got.Elem != nil && want.Elem.Equal(*got.Elem) {
		return
	}
	if want.Kind == ir.TypeRef && !want.Mutable && got.Kind == ir.TypeRef && want.Elem != nil && got.Elem != nil && want.Elem.Equal(*got.Elem) {
		return
	}
	c.errf(pos, "KD2015", "", "type mismatch in %s: expected %s, got %s", context, want, got)
}

// checkCapabilities computes fixed-point inferred Plan 9 `uses` rows for private
// functions and enforces strict capability subsumption on exported (uppercase) funcs,
// `main`, and any function declaring an explicit `uses` clause.
func (c *checker) checkCapabilities() {
	concrete := slices.Concat(c.cf.File.Funcs, c.cf.MonoFuncs)
	isBoundary := make(map[string]bool, len(c.cf.FnSigs))
	for _, fn := range concrete {
		if c.cf.isTemplate(fn) {
			continue
		}
		if sig := c.cf.FnSigs[c.fnSigName(fn)]; sig != nil {
			if fn.Pub || sig.Pub || sig.Name == "main" || len(fn.Uses) > 0 || sig.taskBudget != nil {
				isBoundary[sig.Name] = true
			}
		}
	}

	// 1. Seed private functions (without explicit boundaries) with direct builtin capability calls.
	for _, sig := range c.cf.FnSigs {
		if sig.IsExtern || sig.Pub || isBoundary[sig.Name] {
			continue
		}
		for _, dc := range sig.DirectCaps {
			if !ir.UsesSubsumes(sig.Uses, dc) {
				dc.Inferred = true
				sig.Uses = append(sig.Uses, dc)
			}
		}
	}

	// 2. Fixed-point inference across private functions.
	changed := true
	for changed {
		changed = false
		for _, sig := range c.cf.FnSigs {
			if sig.IsExtern || sig.Pub || isBoundary[sig.Name] {
				continue
			}
			for _, cname := range sig.Callees {
				callee, ok := c.cf.FnSigs[cname]
				if !ok {
					continue
				}
				for _, need := range callee.Uses {
					if !ir.UsesSubsumes(sig.Uses, need) {
						inf := need
						inf.Inferred = true
						sig.Uses = append(sig.Uses, inf)
						changed = true
					}
				}
			}
		}
	}

	// 3. Enforce explicit capability boundary on every exported func, `main`, or explicit `uses` func.
	for _, fn := range concrete {
		if c.cf.isTemplate(fn) {
			continue
		}
		sig := c.cf.FnSigs[c.fnSigName(fn)]
		if sig == nil || !isBoundary[sig.Name] {
			continue
		}
		code := "KD4201"
		if sig.taskBudget != nil {
			code = "KD8104"
		}
		for _, dc := range sig.DirectCaps {
			if !ir.UsesSubsumes(sig.Uses, dc) {
				c.errf(dc.Pos, code, fmt.Sprintf("add `uses %s` to `func %s`", dc.String(), sig.Name),
					"capability violation in `func %s`: requires %s which is not declared in `uses`", sig.Name, dc.String())
			}
		}
		for _, cname := range sig.Callees {
			callee, ok := c.cf.FnSigs[cname]
			if !ok {
				continue
			}
			for _, need := range callee.Uses {
				if !ir.UsesSubsumes(sig.Uses, need) {
					c.errf(sig.Pos, code, fmt.Sprintf("add `uses %s` to `func %s` or remove call to `%s`", need.String(), sig.Name, cname),
						"capability violation in `func %s`: calls `%s` which requires %s", sig.Name, cname, need.String())
				}
			}
		}
	}

	// 4. Reject private @grad functions that inferred Plan 9 capabilities.
	for _, fn := range c.cf.File.Funcs {
		if c.cf.isTemplate(fn) || !hasGradAttr(fn.Attrs) {
			continue
		}
		sig := c.cf.FnSigs[c.fnSigName(fn)]
		if sig != nil && len(sig.Uses) > 0 && !sig.Pub {
			c.errf(fn.Pos, "KD2602", "remove Plan 9 capability calls from @grad functions",
				"@grad function %s must be pure (inferred uses %v)", fn.Name, sig.Uses)
		}
	}
}

func (c *checker) fnSigName(fn *FnDecl) string {
	if c.cf.FnMethodNames != nil {
		if m, ok := c.cf.FnMethodNames[fn]; ok && m != "" {
			return m
		}
	}
	return fn.Name
}

func (c *checker) preEvalConsts() []bool {
	consts := c.cf.File.Consts
	evaluated := make([]bool, len(consts))
	// Multi-pass constant folding so chained const declarations resolve cleanly.
	for pass := 0; pass < len(consts); pass++ {
		progressed := false
		for i, cd := range consts {
			if evaluated[i] {
				continue
			}
			ty := c.resolveConstTypeRef(cd.TypeRef)
			if cv, ok := c.evalConstAs(cd.Value, ty, 0); ok {
				if cd.TypeRef == nil && cv.ty.Kind != ir.TypeInvalid {
					ty = cv.ty
				}
				c.cf.Consts[cd.Name] = foldedConstant(cd, ty, cv)

				evaluated[i] = true
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}

	return evaluated
}

func (c *checker) evalConstInt(e Expr) (int64, bool) {
	cv, ok := c.evalConstExpr(e, 0)
	if !ok || cv.kind != constInt {
		return 0, false
	}
	return cv.i64, true
}

func (c *checker) checkMathCall(scope, name string, arity int, ex *CallExpr, ctx *fnCheckCtx, expected ir.Type) ir.Type {
	if len(ex.Args) != arity {
		c.errf(ex.Pos, "KD2040", "", "%s expects %d argument(s), got %d", name, arity, len(ex.Args))
	}
	result := ir.TyInvalid
	allInts := true
	for i, arg := range ex.Args {
		if literal, integer := mathLiteral(arg); literal {
			allInts = allInts && integer
			continue
		}
		t := c.checkExpr(arg, ctx, expected)
		var ok bool
		result, ok = mathcall.Promote(scope, name, result, t)
		if !ok && t.Kind != ir.TypeInvalid {
			c.errf(arg.ExprPos(), "KD2015", "", "invalid type %s for argument %d of %s", t, i+1, name)
		}
	}
	if result.Kind == ir.TypeInvalid {
		result = mathcall.LiteralType(scope, name, expected, allInts)
	}
	for i, arg := range ex.Args {
		if literal, _ := mathLiteral(arg); literal {
			t := c.checkExpr(arg, ctx, result)
			c.checkAssignable(arg.ExprPos(), result, t, fmt.Sprintf("argument %d of %s", i+1, name))
		}
	}
	return result
}

func mathLiteral(e Expr) (literal, integer bool) {
	switch a := e.(type) {
	case *IntLitExpr:
		return a.Suffix == "", true
	case *FloatLitExpr:
		return a.Suffix == "", false
	case *UnaryExpr:
		if a.Op == "-" {
			return mathLiteral(a.Operand)
		}
	case *ParenExpr:
		return mathLiteral(a.Inner)
	}
	return false, false
}

func (c *checker) checkScopedBuiltinCall(sc *ScopedIdentExpr, ex *CallExpr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int, bool) {
	arity := mathcall.Arity(sc.Scope, sc.Name)
	if arity != 0 || sc.Scope == "math" {
		for _, imp := range c.cf.File.Imports {
			// Standalone imports can coexist with linked library code.
			// An alias shadows a builtin only in the file declaring it.
			if imp.Alias == sc.Scope && imp.Pos.File == sc.Pos.File {
				c.cf.CallTargets[ex] = strings.ReplaceAll(strings.ReplaceAll(imp.Path, "/", "::"), ".", "::") + "::" + sc.Name
				return ir.TyInvalid, 0, false
			}
		}
	}
	if arity != 0 {
		return c.checkMathCall(sc.Scope, sc.Name, arity, ex, ctx, expected), 0, true
	}
	if sc.Scope == "math" {
		if sig, ok := ir.MathSignature(sc.Name, ir.TyF64); ok {
			start := 0
			if !strings.HasPrefix(sc.Name, "f32_") && !strings.HasPrefix(sc.Name, "f64_") && len(ex.Args) > 0 {
				if !expected.IsFloat() {
					expected = ir.TyInvalid
				}
				t := c.checkExpr(ex.Args[0], ctx, expected)
				if t.IsFloat() {
					sig, _ = ir.MathSignature(sc.Name, t)
				} else {
					c.errf(ex.Pos, "KD2004", "", "math.%s expects f32 or f64, got %s", sc.Name, t)
				}
				start = 1
			}
			return c.numericArgs(ex, ctx, "math."+sc.Name, sig, start), 0, true
		}
	}
	full := sc.FullName()
	if sig, ok := socketBuiltins[full]; ok {
		if len(ex.Args) != len(sig.params) {
			c.errf(ex.Pos, "KD2040", "", "%s expects %d arguments, got %d", full, len(sig.params), len(ex.Args))
		}
		for i, a := range ex.Args {
			if i >= len(sig.params) {
				c.checkExpr(a, ctx, ir.TyInvalid)
				continue
			}
			want := sig.params[i]
			got := c.checkExpr(a, ctx, want)
			c.checkAssignable(a.ExprPos(), want, got, fmt.Sprintf("argument %d of %s", i+1, full))
		}
		return ir.ResultOf(sig.result, nil), 0, true
	}
	switch full {
	case "str::eq", "str::starts_with", "str::contains":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments, got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			c.checkAssignable(a.ExprPos(), ir.TyStr, at, fmt.Sprintf("argument %d of %s", i+1, full))
		}
		return ir.TyBool, 0, true
	case "str::index_of":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments, got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			c.checkAssignable(a.ExprPos(), ir.TyStr, at, fmt.Sprintf("argument %d of %s", i+1, full))
		}
		return ir.TyI64, 0, true
	case "str::len":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument, got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			c.checkAssignable(a.ExprPos(), ir.TyStr, at, fmt.Sprintf("argument %d of %s", i+1, full))
		}
		return ir.TyUsize, 0, true
	case "str::parse_i64":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument, got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			c.checkAssignable(a.ExprPos(), ir.TyStr, at, fmt.Sprintf("argument %d of %s", i+1, full))
		}
		return ir.OptionalOf(ir.TyI64), 0, true
	case "arena::alloc_bytes":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (arena, n), got %d", full, len(ex.Args))
		}
		arenaD := 0
		if len(ex.Args) >= 1 {
			_, arenaD = c.checkExprWithDepth(ex.Args[0], ctx, ir.TyInvalid)
			if id, ok := ex.Args[0].(*IdentExpr); ok && ctx != nil {
				if b := ctx.scope.lookup(id.Name); b != nil {
					arenaD = b.arenaDepth
				}
			}
		}
		if len(ex.Args) >= 2 {
			nt := c.checkExpr(ex.Args[1], ctx, ir.TyUsize)
			if nt.Kind != ir.TypeInvalid && nt.Kind != ir.TypeAny && !nt.IsInteger() && nt.Kind != ir.TypeBytes {
				c.checkAssignable(ex.Args[1].ExprPos(), ir.TyUsize, nt, "argument 2 of arena::alloc_bytes")
			}
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TySliceMutU8, arenaD, true
	case "arena::remaining":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (arena), got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyUsize, 0, true
	case "money::mul_bps":
		return c.checkMoneyMulBps(ex, ctx, full), 0, true
	case "os::argc":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyUsize, 0, true
	case "os::argv":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (i: usize), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			it := c.checkExpr(ex.Args[0], ctx, ir.TyUsize)
			if it.Kind != ir.TypeInvalid && it.Kind != ir.TypeAny && (it.IsUnit() || !it.IsInteger()) {
				c.checkAssignable(ex.Args[0].ExprPos(), ir.TyUsize, it, "argument 1 of "+full)
			}
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyStr, 0, true
	case "os::env":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (name: str), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyStr, at, "argument 1 of "+full)
			}
		}
		return ir.OptionalOf(ir.TyStr), 0, true
	case "os::exit":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (code: i32), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			ct := c.checkExpr(ex.Args[0], ctx, ir.TyI32)
			if ct.Kind != ir.TypeInvalid && ct.Kind != ir.TypeAny && (ct.IsUnit() || !ct.IsInteger()) {
				c.checkAssignable(ex.Args[0].ExprPos(), ir.TyI32, ct, "argument 1 of "+full)
			}
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyVoid, 0, true
	case "fs::read_file":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (arena, path), got %d", full, len(ex.Args))
		}
		arenaD := 0
		if len(ex.Args) >= 1 {
			_, arenaD = c.checkExprWithDepth(ex.Args[0], ctx, ir.TyInvalid)
			if id, ok := ex.Args[0].(*IdentExpr); ok && ctx != nil {
				if b := ctx.scope.lookup(id.Name); b != nil {
					arenaD = b.arenaDepth
				}
			}
		}
		if len(ex.Args) >= 2 {
			pt := c.checkExpr(ex.Args[1], ctx, ir.TyStr)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyStr, pt, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TySliceU8, nil), arenaD, true
	case "fs::write_file", "fs::create_executable":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (path, data), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			pt := c.checkExpr(ex.Args[0], ctx, ir.TyStr)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, pt, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			dt := c.checkExpr(ex.Args[1], ctx, ir.TySliceU8)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TySliceU8, dt, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TyUsize, nil), 0, true
	case "fs::exists":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (path: str), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyStr, at, "argument 1 of "+full)
			}
		}
		return ir.TyBool, 0, true
	case "io::read_stdin":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (arena), got %d", full, len(ex.Args))
		}
		arenaD := 0
		if len(ex.Args) >= 1 {
			_, arenaD = c.checkExprWithDepth(ex.Args[0], ctx, ir.TyInvalid)
			if id, ok := ex.Args[0].(*IdentExpr); ok && ctx != nil {
				if b := ctx.scope.lookup(id.Name); b != nil {
					arenaD = b.arenaDepth
				}
			}
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TySliceU8, arenaD, true
	case "clock::mono_ns":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyDuration, 0, true
	case "clock::wall_ns":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyI64, 0, true
	case "rand::u64":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyU64, 0, true
	case "str::slice":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 3 arguments (s, start, end), got %d", full, len(ex.Args))
		}
		sDepth := 0
		if len(ex.Args) >= 1 {
			st, sd := c.checkExprWithDepth(ex.Args[0], ctx, ir.TyStr)
			sDepth = sd
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, st, "argument 1 of "+full)
		}
		for i := 1; i < len(ex.Args) && i < 3; i++ {
			it := c.checkExpr(ex.Args[i], ctx, ir.TyUsize)
			if it.Kind != ir.TypeInvalid && it.Kind != ir.TypeAny && (it.IsUnit() || !it.IsInteger()) {
				c.checkAssignable(ex.Args[i].ExprPos(), ir.TyUsize, it, fmt.Sprintf("argument %d of %s", i+1, full))
			}
		}
		for i := 3; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyStr, sDepth, true
	case "str::split_line":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (s, offset), got %d", full, len(ex.Args))
		}
		sDepth := 0
		if len(ex.Args) >= 1 {
			st, sd := c.checkExprWithDepth(ex.Args[0], ctx, ir.TyStr)
			sDepth = sd
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, st, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			it := c.checkExpr(ex.Args[1], ctx, ir.TyUsize)
			if it.Kind != ir.TypeInvalid && it.Kind != ir.TypeAny && (it.IsUnit() || !it.IsInteger()) {
				c.checkAssignable(ex.Args[1].ExprPos(), ir.TyUsize, it, "argument 2 of "+full)
			}
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyStr, sDepth, true
	case "str::from_bytes":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (b: []u8), got %d", full, len(ex.Args))
		}
		bDepth := 0
		if len(ex.Args) >= 1 {
			bt, bd := c.checkExprWithDepth(ex.Args[0], ctx, ir.TySliceU8)
			bDepth = bd
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TySliceU8, bt, "argument 1 of "+full)
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyStr, bDepth, true
	case "str::as_bytes":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (s: str), got %d", full, len(ex.Args))
		}
		sDepth := 0
		if len(ex.Args) >= 1 {
			st, sd := c.checkExprWithDepth(ex.Args[0], ctx, ir.TyStr)
			sDepth = sd
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, st, "argument 1 of "+full)
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TySliceU8, sDepth, true
	case "fmt::println", "fmt::print", "fmt::eprintln", "fmt::eprint":
		return c.checkPrintCall(ex, ctx, full), 0, true
	case "log::debug", "log::info", "log::warn", "log::error":
		return c.checkPrintCall(ex, ctx, full), 0, true
	case "atomic::load_i64":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (ptr: &i64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			pt := c.checkExpr(ex.Args[0], ctx, ir.RefOf(ir.TyI64, false))
			c.checkAtomicPtrArg(ex.Args[0].ExprPos(), pt, false, full)
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyI64, 0, true
	case "atomic::store_i64":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (ptr: &mut i64, val: i64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			pt := c.checkExpr(ex.Args[0], ctx, ir.RefOf(ir.TyI64, true))
			c.checkAtomicPtrArg(ex.Args[0].ExprPos(), pt, true, full)
		}
		if len(ex.Args) >= 2 {
			vt := c.checkExpr(ex.Args[1], ctx, ir.TyI64)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyI64, vt, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyVoid, 0, true
	case "atomic::add_i64", "atomic::sub_i64", "atomic::xchg_i64":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (ptr: &mut i64, val: i64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			pt := c.checkExpr(ex.Args[0], ctx, ir.RefOf(ir.TyI64, true))
			c.checkAtomicPtrArg(ex.Args[0].ExprPos(), pt, true, full)
		}
		if len(ex.Args) >= 2 {
			vt := c.checkExpr(ex.Args[1], ctx, ir.TyI64)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyI64, vt, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyI64, 0, true
	case "atomic::cas_i64":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 3 arguments (ptr: &mut i64, expected: i64, desired: i64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			pt := c.checkExpr(ex.Args[0], ctx, ir.RefOf(ir.TyI64, true))
			c.checkAtomicPtrArg(ex.Args[0].ExprPos(), pt, true, full)
		}
		for i := 1; i < len(ex.Args) && i < 3; i++ {
			vt := c.checkExpr(ex.Args[i], ctx, ir.TyI64)
			c.checkAssignable(ex.Args[i].ExprPos(), ir.TyI64, vt, fmt.Sprintf("argument %d of %s", i+1, full))
		}
		for i := 3; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyBool, 0, true
	case "atomic::fence":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyVoid, 0, true
	case "cancel::token":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyU64, 0, true
	case "cancel::trigger":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (tok: u64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			tt := c.checkExpr(ex.Args[0], ctx, ir.TyU64)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyU64, tt, "argument 1 of "+full)
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyVoid, 0, true
	case "cancel::is_cancelled":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (tok: u64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			tt := c.checkExpr(ex.Args[0], ctx, ir.TyU64)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyU64, tt, "argument 1 of "+full)
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyBool, 0, true
	case "os::cpu_count", "sys::cpu_count", "par::cpu_count":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyUsize, 0, true
	case "fs::mmap_ro":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (path: str), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyStr)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyStr, at, "argument 1 of "+full)
			}
		}
		return ir.ResultOf(ir.TySliceU8, nil), 0, true
	case "fs::munmap":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (view: []u8), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TySliceU8)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TySliceU8, at, "argument 1 of "+full)
			}
		}
		return ir.TyVoid, 0, true
	case "mem::rss_bytes":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyBytes, 0, true
	case "disk::set_write_budget":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (limit: Bytes), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			lt := c.checkExpr(ex.Args[0], ctx, ir.TyBytes)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyBytes, lt, "argument 1 of "+full)
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyVoid, 0, true
	case "disk::bytes_written":
		if len(ex.Args) != 0 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 0 arguments, got %d", full, len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyInvalid)
		}
		return ir.TyBytes, 0, true

	case "net::close", "fs::close":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (fd: i32), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			ft := c.checkExpr(a, ctx, ir.TyI32)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
			}
		}
		return ir.TyVoid, 0, true

	// Durable file-descriptor storage primitives (`fs.*`).
	case "fs::open_append", "fs::open_rw", "fs::open_ro":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (path: str), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			pt := c.checkExpr(a, ctx, ir.TyStr)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyStr, pt, "argument 1 of "+full)
			}
		}
		return ir.ResultOf(ir.TyI32, nil), 0, true
	case "fs::pread":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 3 arguments (fd: i32, offset: u64, buf: []mut u8), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			ft := c.checkExpr(ex.Args[0], ctx, ir.TyI32)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			ot := c.checkExpr(ex.Args[1], ctx, ir.TyU64)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyU64, ot, "argument 2 of "+full)
		}
		if len(ex.Args) >= 3 {
			bt := c.checkExpr(ex.Args[2], ctx, ir.TySliceMutU8)
			c.checkAssignable(ex.Args[2].ExprPos(), ir.TySliceMutU8, bt, "argument 3 of "+full)
		}
		for i := 3; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TyUsize, nil), 0, true
	case "fs::pwrite":
		if len(ex.Args) != 3 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 3 arguments (fd: i32, offset: u64, data: []u8), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			ft := c.checkExpr(ex.Args[0], ctx, ir.TyI32)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			ot := c.checkExpr(ex.Args[1], ctx, ir.TyU64)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyU64, ot, "argument 2 of "+full)
		}
		if len(ex.Args) >= 3 {
			dt := c.checkExpr(ex.Args[2], ctx, ir.TySliceU8)
			c.checkAssignable(ex.Args[2].ExprPos(), ir.TySliceU8, dt, "argument 3 of "+full)
		}
		for i := 3; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TyUsize, nil), 0, true
	case "fs::append":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (fd: i32, data: []u8), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			ft := c.checkExpr(ex.Args[0], ctx, ir.TyI32)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			dt := c.checkExpr(ex.Args[1], ctx, ir.TySliceU8)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TySliceU8, dt, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TyUsize, nil), 0, true
	case "fs::fsync":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (fd: i32), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			ft := c.checkExpr(a, ctx, ir.TyI32)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
			}
		}
		return ir.ResultOf(ir.TyVoid, nil), 0, true
	case "fs::fsize":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (fd: i32), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			ft := c.checkExpr(a, ctx, ir.TyI32)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
			}
		}
		return ir.ResultOf(ir.TyU64, nil), 0, true
	case "fs::truncate":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (fd: i32, size: u64), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			ft := c.checkExpr(ex.Args[0], ctx, ir.TyI32)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyI32, ft, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			st := c.checkExpr(ex.Args[1], ctx, ir.TyU64)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyU64, st, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TyVoid, nil), 0, true
	case "fs::rename":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (old_path: str, new_path: str), got %d", full, len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			pt := c.checkExpr(ex.Args[0], ctx, ir.TyStr)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, pt, "argument 1 of "+full)
		}
		if len(ex.Args) >= 2 {
			pt := c.checkExpr(ex.Args[1], ctx, ir.TyStr)
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyStr, pt, "argument 2 of "+full)
		}
		for i := 2; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.ResultOf(ir.TyVoid, nil), 0, true
	case "fs::sync_dir", "fs::mkdir_all":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "%s expects 1 argument (path: str), got %d", full, len(ex.Args))
		}
		for i, a := range ex.Args {
			pt := c.checkExpr(a, ctx, ir.TyStr)
			if i == 0 {
				c.checkAssignable(a.ExprPos(), ir.TyStr, pt, "argument 1 of "+full)
			}
		}
		return ir.ResultOf(ir.TyVoid, nil), 0, true
	}

	if sc.Scope == "simd" || sc.Scope == "std::simd" {
		switch sc.Name {
		case "store_masked", "eq", "ne", "lt", "le", "gt", "ge",
			"select", "any", "all", "count",
			"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
			"gather", "scatter", "shuffle",
			"sat_add", "sat_sub", "sat_mul",
			"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
			return c.checkSimdCall(ex, sc, ctx, expected), 0, true
		}
		if (expected.IsVector() || expected.IsMask()) && isPortableSimdOp(sc.Name) {
			return c.checkSimdCall(ex, sc, ctx, expected), 0, true
		}
		var argTys []ir.Type
		hasPortableVec := false
		for _, a := range ex.Args {
			expArg := ir.TyInvalid
			if sc.Name == "splat" || sc.Name == "make" {
				if expected.Kind == ir.TypeVec4i {
					expArg = ir.TyI32
				} else if expected.Kind == ir.TypeVec16u8 {
					expArg = ir.TyU8
				} else {
					expArg = ir.TyF32
				}
			}
			at := c.checkExpr(a, ctx, expArg)
			if at.IsVector() || at.IsMask() {
				hasPortableVec = true
			}
			argTys = append(argTys, at)
		}
		if hasPortableVec && isPortableSimdOp(sc.Name) {
			switch sc.Name {
			case "add", "sub", "mul", "div":
				if len(argTys) != 2 {
					c.errf(ex.Pos, "KD2411", "", "simd.%s expects 2 arguments, got %d", sc.Name, len(argTys))
					return argTys[0], 0, true
				}
				if argTys[0].IsVector() && !argTys[1].Equal(argTys[0]) {
					c.errf(ex.Args[1].ExprPos(), "KD2411", "", "simd.%s operand types do not match: %s vs %s", sc.Name, argTys[0].String(), argTys[1].String())
				}
				return argTys[0], 0, true
			case "store":
				if len(argTys) != 3 {
					c.errf(ex.Pos, "KD2411", "", "simd.store expects 3 arguments (dst, offset, value), got %d", len(argTys))
				} else if argTys[2].IsVector() {
					if argTys[0].Kind == ir.TypeSlice && !argTys[0].Mutable {
						c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.store requires mutable slice destination")
					}
					if (argTys[0].Kind == ir.TypeSlice || argTys[0].Kind == ir.TypeArray) && argTys[0].Elem != nil && !argTys[0].Elem.Equal(*argTys[2].Elem) {
						c.errf(ex.Args[0].ExprPos(), "KD2411", "", "simd.store destination element %s does not match vector element %s", argTys[0].Elem.String(), argTys[2].Elem.String())
					}
				}
				return ir.TyVoid, 0, true
			}
		}
		switch sc.Name {
		case "dot", "hsum":
			if len(argTys) > 0 && argTys[0].Kind == ir.TypeVec4i {
				return ir.TyI32, 0, true
			}
			return ir.TyF32, 0, true
		case "dot_f32", "dot32_tree_f32", "abs_f32", "sqrt_f32", "min_f32", "max_f32":
			return ir.TyF32, 0, true
		case "lane0", "lane1", "lane2", "lane3":
			if len(argTys) > 0 && argTys[0].Kind == ir.TypeVec4i {
				return ir.TyI32, 0, true
			}
			if len(argTys) > 0 && argTys[0].Kind == ir.TypeVec16u8 {
				return ir.TyU8, 0, true
			}
			return ir.TyF32, 0, true
		case "store":
			return ir.TyVoid, 0, true
		case "splat", "make":
			if expected.IsSIMD() {
				return expected, 0, true
			}
			return ir.TyVec4f, 0, true
		case "add", "sub", "mul", "div", "min", "max", "clamp", "fma", "cross":
			if len(argTys) > 0 && argTys[0].IsSIMD() {
				if argTys[0].Kind == ir.TypeMat4f && len(argTys) > 1 && argTys[1].Kind == ir.TypeVec4f {
					return ir.TyVec4f, 0, true
				}
				return argTys[0], 0, true
			}
			return ir.TyVec4f, 0, true
		case "mat4_mul":
			if len(argTys) > 1 && argTys[1].Kind == ir.TypeVec4f {
				return ir.TyVec4f, 0, true
			}
			return ir.TyMat4f, 0, true
		default:
			if expected.Kind != ir.TypeInvalid && expected.Kind != ir.TypeVoid {
				return expected, 0, true
			}
			return ir.TyAny, 0, true
		}
	}

	if (sc.Scope == "math" || sc.Scope == "sci") && normalizeGradMathName(full) != "" {
		retTy := ir.TyF64
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, expected)
			if i == 0 && at.IsFloat() {
				retTy = at
			}
		}
		return retTy, 0, true
	}

	return ir.TyInvalid, 0, false
}

func (c *checker) checkDirectBuiltinCall(id *IdentExpr, ex *CallExpr, ctx *fnCheckCtx, expected ir.Type) (ir.Type, int, bool) {
	switch id.Name {
	case "println", "print", "eprintln", "eprint":
		return c.checkPrintCall(ex, ctx, id.Name), 0, true
	case "money_mul_bps":
		return c.checkMoneyMulBps(ex, ctx, id.Name), 0, true
	case "timeout":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "timeout expects 1 argument (dur: Duration), got %d", len(ex.Args))
		}
		if len(ex.Args) >= 1 {
			dt := c.checkExpr(ex.Args[0], ctx, ir.TyDuration)
			c.checkAssignable(ex.Args[0].ExprPos(), ir.TyDuration, dt, "argument 1 of timeout")
		}
		for i := 1; i < len(ex.Args); i++ {
			c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		}
		return ir.TyDuration, 0, true
	case "vec4f":
		if len(ex.Args) != 1 && len(ex.Args) != 4 {
			c.errf(ex.Pos, "KD2040", "", "vec4f expects 1 or 4 arguments, got %d", len(ex.Args))
		}
		for _, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyF32)
			if at.Kind != ir.TypeInvalid && at.Kind != ir.TypeAny && !at.IsFloat() && !at.IsInteger() {
				c.checkAssignable(a.ExprPos(), ir.TyF32, at, "vec4f lane")
			}
		}
		return ir.TyVec4f, 0, true
	case "vec4i":
		if len(ex.Args) != 1 && len(ex.Args) != 4 {
			c.errf(ex.Pos, "KD2040", "", "vec4i expects 1 or 4 arguments, got %d", len(ex.Args))
		}
		for _, a := range ex.Args {
			at := c.checkExpr(a, ctx, ir.TyI32)
			if at.Kind != ir.TypeInvalid && at.Kind != ir.TypeAny && !at.IsInteger() {
				c.checkAssignable(a.ExprPos(), ir.TyI32, at, "vec4i lane")
			}
		}
		return ir.TyVec4i, 0, true
	case "vec16u8":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "vec16u8 expects 1 argument, got %d", len(ex.Args))
		}
		for _, a := range ex.Args {
			c.checkExpr(a, ctx, ir.TyU8)
		}
		return ir.TyVec16u8, 0, true
	case "sizeof":
		if len(ex.Args) != 1 {
			c.errf(ex.Pos, "KD2040", "", "sizeof expects 1 type argument, got %d", len(ex.Args))
		}
		if len(ex.Args) == 1 {
			if tr := exprAsTypeRef(ex.Args[0]); tr != nil {
				_ = c.resolveType(tr)
			}
		}
		return ir.TyUsize, 0, true
	case "mul_hi":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2402", "call mul_hi(a, b) with two matching integer arguments",
				"mul_hi expects 2 arguments, got %d", len(ex.Args))
			for _, a := range ex.Args {
				c.checkExpr(a, ctx, ir.TyInvalid)
			}
			return ir.TyInvalid, 0, true
		}
		aExp := expected
		if !aExp.IsInteger() || aExp.IsUnit() || aExp.Kind == ir.TypeEnum {
			aExp = ir.TyInvalid
		}
		var lTy, rTy ir.Type
		if isUntypedIntLit(ex.Args[0]) && !isUntypedIntLit(ex.Args[1]) {
			rTy = c.checkExpr(ex.Args[1], ctx, aExp)
			lTy = c.checkExpr(ex.Args[0], ctx, rTy)
		} else {
			lTy = c.checkExpr(ex.Args[0], ctx, aExp)
			rExp := lTy
			if rExp.Kind == ir.TypeInvalid || rExp.Kind == ir.TypeAny {
				rExp = aExp
			}
			rTy = c.checkExpr(ex.Args[1], ctx, rExp)
		}
		if !lTy.IsInteger() || lTy.IsUnit() || lTy.Kind == ir.TypeEnum {
			c.errf(ex.Args[0].ExprPos(), "KD2402", "pass two matching integer values to mul_hi",
				"mul_hi requires integer operands, got %s", lTy)
			return ir.TyInvalid, 0, true
		}
		if !lTy.Equal(rTy) {
			c.errf(ex.Pos, "KD2402", "convert both operands to the same integer type",
				"mul_hi operands must have identical types, got %s and %s", lTy, rTy)
			return lTy, 0, true
		}
		return lTy, 0, true
	case "mul_wide":
		if len(ex.Args) != 2 {
			c.errf(ex.Pos, "KD2402", "call mul_wide(a, b) with two u64 or two i64 arguments",
				"mul_wide expects 2 arguments, got %d", len(ex.Args))
			for _, a := range ex.Args {
				c.checkExpr(a, ctx, ir.TyInvalid)
			}
			return ir.TyInvalid, 0, true
		}
		aExp := ir.TyInvalid
		if expected.Kind == ir.TypeU128 {
			aExp = ir.TyU64
		} else if expected.Kind == ir.TypeI128 {
			aExp = ir.TyI64
		}
		var lTy, rTy ir.Type
		if isUntypedIntLit(ex.Args[0]) && !isUntypedIntLit(ex.Args[1]) {
			rTy = c.checkExpr(ex.Args[1], ctx, aExp)
			lTy = c.checkExpr(ex.Args[0], ctx, rTy)
		} else {
			lTy = c.checkExpr(ex.Args[0], ctx, aExp)
			rExp := lTy
			if rExp.Kind == ir.TypeInvalid || rExp.Kind == ir.TypeAny {
				rExp = aExp
			}
			rTy = c.checkExpr(ex.Args[1], ctx, rExp)
		}
		if !lTy.Equal(rTy) {
			c.errf(ex.Pos, "KD2402", "pass two u64 values or two i64 values to mul_wide",
				"mul_wide operands must have identical types, got %s and %s", lTy, rTy)
			return ir.TyInvalid, 0, true
		}
		switch lTy.Kind {
		case ir.TypeU64:
			return ir.TyU128, 0, true
		case ir.TypeI64:
			return ir.TyI128, 0, true
		default:
			c.errf(ex.Pos, "KD2402", "pass two u64 values (returns u128) or two i64 values (returns i128)",
				"mul_wide only supports u64 and i64 operands, got %s", lTy)
			return ir.TyInvalid, 0, true
		}
	}
	if arity := mathcall.Arity("", id.Name); arity != 0 {
		if c.isImportedItem(id.Name) {
			return ir.TyInvalid, 0, false
		}
		return c.checkMathCall("", id.Name, arity, ex, ctx, expected), 0, true
	}
	if normalizeGradMathName(id.Name) != "" {
		retTy := ir.TyF64
		for i, a := range ex.Args {
			at := c.checkExpr(a, ctx, expected)
			if i == 0 && at.IsFloat() {
				retTy = at
			}
		}
		return retTy, 0, true
	}
	return ir.TyInvalid, 0, false
}

func (c *checker) checkMoneyMulBps(ex *CallExpr, ctx *fnCheckCtx, name string) ir.Type {
	if len(ex.Args) != 2 {
		c.errf(ex.Pos, "KD2040", "", "%s expects 2 arguments (m: Money, bps: i64), got %d", name, len(ex.Args))
	}
	if len(ex.Args) >= 1 {
		mt := c.checkExpr(ex.Args[0], ctx, ir.TyMoney)
		c.checkAssignable(ex.Args[0].ExprPos(), ir.TyMoney, mt, "argument 1 of "+name)
	}
	if len(ex.Args) >= 2 {
		bt := c.checkExpr(ex.Args[1], ctx, ir.TyI64)
		if bt.Kind != ir.TypeInvalid && bt.Kind != ir.TypeAny && (bt.IsUnit() || !bt.IsInteger()) {
			c.checkAssignable(ex.Args[1].ExprPos(), ir.TyI64, bt, "argument 2 of "+name)
		}
	}
	for i := 2; i < len(ex.Args); i++ {
		c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
	}
	return ir.TyMoney
}

func allCharsIn(s, chars string) bool {
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(chars, s[i]) < 0 {
			return false
		}
	}
	return len(s) > 0
}

func (c *checker) isMutArrayTarget(e Expr, ctx *fnCheckCtx) bool {
	switch x := e.(type) {
	case *IdentExpr:
		if ctx != nil {
			if b := ctx.scope.lookup(x.Name); b != nil {
				return b.mutable
			}
		}
		if c.cf != nil && c.cf.Globals[x.Name] != nil {
			return true
		}
		return false
	case *FieldExpr:
		if bt, ok := c.cf.ExprTypes[x.Target]; ok && (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) {
			return bt.Mutable
		}
		return c.isMutArrayTarget(x.Target, ctx)
	case *IndexExpr:
		return c.isMutArrayTarget(x.Target, ctx)
	case *ParenExpr:
		return c.isMutArrayTarget(x.Inner, ctx)
	}
	return false
}

func (c *checker) isImportedItem(name string) bool {
	if c.cf == nil || c.cf.File == nil {
		return false
	}
	for _, imp := range c.cf.File.Imports {
		for _, item := range imp.Items {
			if item == name {
				return true
			}
		}
	}
	return false
}

func (c *checker) isHostInteropFile() bool {
	if c.cf == nil || c.cf.File == nil {
		return false
	}
	for _, ex := range c.cf.File.Externs {
		if strings.EqualFold(ex.ABI, "js") || strings.EqualFold(ex.ABI, "host") {
			return true
		}
	}
	for _, imp := range c.cf.File.Imports {
		p := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(imp.Path), "::", "."), "/", ".")
		if p == "dom" || p == "js" || strings.HasSuffix(p, ".dom") || strings.HasSuffix(p, ".js") {
			return true
		}
	}
	return false
}

func (c *checker) isKnownFreeBuiltin(name string) bool {
	switch name {
	case "clunk", "assert", "panic", "trap", "some", "none", "is_some", "is_none", "unwrap_or",
		"len", "sizeof", "money_mul_bps", "timeout", "vec4f", "vec4i", "vec16u8", "mat4f",
		"print", "println", "eprint", "eprintln", "mount", "bind",
		"volatile_load", "volatile_store", "asm",
		"exp", "log", "sin", "cos", "sqrt", "tanh", "relu", "abs", "min", "max", "floor", "ceil", "round", "fabs",
		"ct_select", "ct_eq", "ct_select_u64", "ct_select_i64", "ct_select_u32", "ct_select_u8",
		"is_err", "is_ok", "unwrap":
		return true
	}
	if strings.HasPrefix(name, "__kd_ad_") || strings.Contains(name, "_open_") {
		return true
	}
	for _, suf := range []string{"_eq", "_wire_size", "_wire_align", "_view", "_debug", "_debug_fields", "_to_json", "_json_schema", "_arbitrary", "_validate_view", "_grad", "_step"} {
		if strings.HasSuffix(name, suf) {
			return true
		}
	}
	return false
}

func (c *checker) lookupStructByMaybeQualified(name string) (*ir.StructDef, bool) {
	if sd, ok := c.cf.Structs[name]; ok {
		return sd, true
	}
	if idx := strings.LastIndexByte(name, '.'); idx >= 0 {
		if sd, ok := c.cf.Structs[name[idx+1:]]; ok {
			return sd, true
		}
	}
	return nil, false
}

func (c *checker) lookupEnumByMaybeQualified(name string) (*ir.EnumDef, bool) {
	norm := strings.ReplaceAll(name, "::", ".")
	if ed, ok := c.cf.Enums[norm]; ok {
		return ed, true
	}
	if idx := strings.LastIndexByte(norm, '.'); idx >= 0 {
		if ed, ok := c.cf.Enums[norm[idx+1:]]; ok {
			return ed, true
		}
	}
	return nil, false
}

func (c *checker) ensureErrorTraceStruct() {
	if _, ok := c.cf.Structs["ErrorTrace"]; ok {
		return
	}
	sd := &ir.StructDef{
		Name: "ErrorTrace",
		Fields: []ir.FieldLayout{
			{Name: "bytes", Type: ir.SliceOf(ir.TyU8, true)},
			{Name: "used", Type: ir.TyU32},
			{Name: "truncated", Type: ir.TyBool},
		},
	}
	_ = sd.ComputeLayout(c.cf.PtrSize, c.cf.Structs, c.cf.Enums)
	c.cf.Structs["ErrorTrace"] = sd
	c.cf.StructOrder = append(c.cf.StructOrder, sd)
}

func (c *checker) resolveErrorSet(eu *ErrorUnionType) ir.Type {
	seen := make(map[string]ir.Type)
	var flatten func(tr *TypeRef)
	flatten = func(tr *TypeRef) {
		if tr == nil {
			return
		}
		if tr.Kind == "err_union" && tr.ErrUnion != nil {
			for _, sub := range tr.ErrUnion.ErrTypes {
				flatten(sub)
			}
			return
		}
		if tr.Kind == "named" {
			if al := c.lookupAliasAST(tr.Name); al != nil && al.Kind == "err_union" && al.ErrUnion != nil {
				for _, sub := range al.ErrUnion.ErrTypes {
					flatten(sub)
				}
				return
			}
		}
		name := strings.ReplaceAll(tr.String(), "::", ".")
		if name == "Errno" {
			seen["Errno"] = ir.Type{Kind: ir.TypeI32, Name: "Errno"}
			return
		}
		if _, exists := seen[name]; !exists {
			seen[name] = c.resolveType(tr)
		}
	}
	for _, et := range eu.ErrTypes {
		flatten(et)
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	key := strings.Join(names, "|")
	if _, exists := c.cf.ErrorSets[key]; !exists {
		es := &ir.ErrorSetDef{
			Name:    key,
			Members: make([]ir.Type, len(names)),
			Tags:    make([]uint32, len(names)),
		}
		for i, name := range names {
			es.Members[i] = seen[name]
			es.Tags[i] = uint32(i + 1)
		}
		c.cf.ErrorSets[key] = es
		c.cf.ErrorSetOrder = append(c.cf.ErrorSetOrder, es)
	}
	return ir.ErrorSetOf(key)
}

func (c *checker) lookupAliasAST(name string) *TypeRef {
	if c.cf.File == nil {
		return nil
	}
	for _, al := range c.cf.File.Aliases {
		if al.Name == name {
			return al.TypeRef
		}
	}
	return nil
}

func (c *checker) checkPrintCall(ex *CallExpr, ctx *fnCheckCtx, name string) ir.Type {
	if len(ex.Args) == 0 {
		return ir.TyVoid
	}
	if len(ex.Args) == 1 {
		if sl, ok := ex.Args[0].(*StringLitExpr); ok && !sl.IsBytes {
			if fmtStr, iargs, okInterp, idiags := parseInterpolatedString(sl.Pos, sl.Val); okInterp || len(idiags) > 0 {
				c.diags = append(c.diags, idiags...)
				if okInterp {
					// Desugar dotted scopes inside interpolated expressions using current file context.
					synth := &File{
						Imports: c.cf.File.Imports,
						Enums:   c.cf.File.Enums,
						Consts:  c.cf.File.Consts,
						Globals: c.cf.File.Globals,
					}
					for i, a := range iargs {
						wrap := *synth
						wrap.Funcs = []*FnDecl{{Name: "_interp", Body: &Block{Stmts: []Stmt{&LetStmt{Name: "_v", Value: a}}}}}
						dw := desugarDotScopes(&wrap)
						if len(dw.Funcs) > 0 && dw.Funcs[0].Body != nil && len(dw.Funcs[0].Body.Stmts) > 0 {
							if ls, ok := dw.Funcs[0].Body.Stmts[0].(*LetStmt); ok && ls.Value != nil {
								iargs[i] = ls.Value
							}
						}
						at := c.checkExpr(iargs[i], ctx, ir.TyInvalid)
						if !isPrintableType(at) {
							c.errf(sl.Pos, "KD2015", "pass a scalar, bool, str, []u8, or physical unit value",
								"interpolated expression %d of %s is not printable: %s", i+1, name, at)
						}
					}
					c.cf.InterpCalls[ex] = InterpCallInfo{Format: fmtStr, Args: iargs}
					return ir.TyVoid
				}
			}
		}
		c.checkExpr(ex.Args[0], ctx, ir.TyInvalid)
		return ir.TyVoid
	}
	// Multi-arg `{}` format printing: arg 0 must be str, remaining args must be printable.
	fmtTy := c.checkExpr(ex.Args[0], ctx, ir.TyStr)
	c.checkAssignable(ex.Args[0].ExprPos(), ir.TyStr, fmtTy, "format string of "+name)
	for i := 1; i < len(ex.Args); i++ {
		at := c.checkExpr(ex.Args[i], ctx, ir.TyInvalid)
		if !isPrintableType(at) {
			c.errf(ex.Args[i].ExprPos(), "KD2015", "pass a scalar, bool, str, []u8, or physical unit value",
				"argument %d of %s is not printable: %s", i+1, name, at)
		}
	}
	return ir.TyVoid
}

func (c *checker) checkAtomicPtrArg(pos ir.Pos, got ir.Type, needMut bool, name string) {
	if got.Kind == ir.TypeInvalid || got.Kind == ir.TypeAny {
		return
	}
	want := ir.RefOf(ir.TyI64, needMut)
	if (got.Kind == ir.TypePtr || got.Kind == ir.TypeRef) && got.Elem != nil && got.Elem.Kind == ir.TypeI64 {
		if needMut && !got.Mutable {
			c.errf(pos, "KD2015", "pass a mutable reference &mut x",
				"argument 1 of %s requires mutable reference %s, got %s", name, want, got)
		}
		return
	}
	c.checkAssignable(pos, want, got, "argument 1 of "+name)
}

func isPrintableType(t ir.Type) bool {
	if t.Kind == ir.TypeInvalid || t.Kind == ir.TypeAny || t.IsInteger() || t.IsFloat() || t.IsUnit() {
		return true
	}
	switch t.Kind {
	case ir.TypeBool, ir.TypeStr:
		return true
	case ir.TypeSlice, ir.TypeArray:
		return t.Elem != nil && t.Elem.Kind == ir.TypeU8
	default:
		return false
	}
}

func extractDerives(attrs []Attr) []string {
	var out []string
	for _, a := range attrs {
		if a.Name == "derive" {
			for _, arg := range a.Args {
				if arg.Value != "" {
					out = append(out, arg.Value)
				}
			}
		}
	}
	return out
}

func isCompareOp(op string) bool {
	switch op {
	case "==", "!=", "<", "<=", ">", ">=":
		return true
	default:
		return false
	}
}

func sanitizeIdent(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unnamed"
	}
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
