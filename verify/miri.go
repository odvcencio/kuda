package verify

import (
	"fmt"
	"math"
	"math/bits"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// MIRI diagnostic codes matching the Phase 15 diagnostic namespace.
const (
	DiagMIRIUB    = "KD8001"
	DiagMIRIAlias = "KD8002"
)

// MiriValueKind tags values inside the strict Typed MIR UB interpreter.
type MiriValueKind uint8

const (
	MiriVoid MiriValueKind = iota
	MiriUninit
	MiriInt
	MiriUint
	MiriFloat
	MiriBool
	MiriStr
	MiriPtr
	MiriSlice
	MiriEnum
)

// MiriValue holds a runtime value together with poison/uninit state and memory
// provenance (allocation ID, arena generation, and stacked-borrows tag).
type MiriValue struct {
	Kind      MiriValueKind
	Int       int64
	Uint      uint64
	Hi        uint64 // high 64-bit limb for i128/u128 values
	Float     float64
	Bool      bool
	Str       string
	Discrim   int64
	EnumName  string
	AllocID   uint64
	Offset    int64
	Field     string // named scalar field within the referenced allocation
	SliceLen  int64
	ArenaGen  uint64
	BorrowTag uint64
	IsMut     bool
	RawUnsafe bool
	Ty        ir.Type
}

// MiriConfig configures strict UB checking in `EvalMIRI`.
type MiriConfig struct {
	MaxSteps         int
	StrictOverflow   bool
	StrictAliasing   bool
	CheckEnumDiscrim bool
	CopyResult       bool // copy nested values into a detached snapshot before releasing the VM
	Namespace        *Namespace
	Grants           *GrantTable
}

// MiriViolation describes one concrete UB or aliasing fault caught by MIRI.
type MiriViolation struct {
	Code     string `json:"code"`
	Kind     string `json:"kind"`
	FuncName string `json:"func_name"`
	Pos      ir.Pos `json:"pos,omitempty"`
	Message  string `json:"message"`
}

// MiriResult holds the final value, step count, and any UB violations found.
type MiriResult struct {
	OK              bool            `json:"ok"`
	Value           MiriValue       `json:"value"`
	Snapshot        *MiriSnapshot   `json:"snapshot,omitempty"`
	Steps           int             `json:"steps"`
	Counters        []uint64        `json:"counters,omitempty"`
	CounterOverflow bool            `json:"counter_overflow,omitempty"`
	Violations      []MiriViolation `json:"violations,omitempty"`
}

// Format renders a compact diagnostic summary for MIRI results.
func (r *MiriResult) Format() string {
	if r == nil {
		return "miri: <nil>"
	}
	if r.OK {
		return fmt.Sprintf("miri: OK steps=%d", r.Steps)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "miri: FAILED steps=%d violations=%d\n", r.Steps, len(r.Violations))
	for _, v := range r.Violations {
		fmt.Fprintf(&sb, "  [%s:%s] %s: %s\n", v.Code, v.Kind, v.FuncName, v.Message)
	}
	return sb.String()
}

type borrowItem struct {
	tag       uint64
	isMut     bool
	rawUnsafe bool
}

type miriAlloc struct {
	id        uint64
	size      int64
	arenaGen  uint64
	freed     bool
	initBytes []bool
	data      []int64              // element-addressed slots for typed slice/array/struct checks
	slots     []MiriValue          // typed element slots when populated
	fields    map[string]MiriValue // named fields for structs, optionals, results, and payload enums
	borrows   []borrowItem
}

type miriFrame struct {
	fn       *ir.Func
	locals   map[int]MiriValue
	boxes    map[int]uint64 // localID -> backing 1-slot allocID when address-taken
	earlyRet *MiriValue     // set by TryExpr error propagation to unwind current function
}

type miriVM struct {
	mod       *ir.Module
	cfg       MiriConfig
	structs   map[string]*ir.StructDef
	enums     map[string]map[int64]bool
	enumDefs  map[string]*ir.EnumDef
	funcs     map[string]*ir.Func
	globals   miriFrame
	allocs    map[uint64]*miriAlloc
	nextAlloc uint64
	nextTag   uint64
	nextGen   uint64
	liveGens  map[uint64]bool
	steps           int
	counters        []uint64
	counterOverflow bool
	viols           []MiriViolation
	halted          bool
	grants          *GrantTable
}

// EvalMIRI strictly interprets `fnName` inside `mod`, checking provenance,
// stacked-borrows-lite aliasing on `/unsafe/raw` (`KD8002`), uninitialized reads,
// arena-generation dangling escapes, signed integer overflow, shift >= width,
// div/mod by zero, slice/array OOB, and invalid enum discriminants (`KD8001`).
func EvalMIRI(mod *ir.Module, fnName string, args []MiriValue, cfg MiriConfig) (*MiriResult, error) {
	if mod == nil {
		return nil, fmt.Errorf("verify: nil module passed to EvalMIRI")
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 100_000
	}
	// Default all strict checks on when zero-valued config is supplied.
	if !cfg.StrictOverflow && !cfg.StrictAliasing && !cfg.CheckEnumDiscrim {
		cfg.StrictOverflow = true
		cfg.StrictAliasing = true
		cfg.CheckEnumDiscrim = true
	}

	vm := &miriVM{
		mod:       mod,
		cfg:       cfg,
		structs:   make(map[string]*ir.StructDef, len(mod.Structs)),
		enums:     make(map[string]map[int64]bool, len(mod.Enums)),
		enumDefs:  make(map[string]*ir.EnumDef, len(mod.Enums)),
		funcs:     make(map[string]*ir.Func, len(mod.Funcs)),
		globals:   miriFrame{locals: make(map[int]MiriValue)},
		allocs:    make(map[uint64]*miriAlloc),
		nextAlloc: 1,
		nextTag:   1,
		nextGen:   1,
		liveGens:  map[uint64]bool{0: true},
		grants:    cfg.Grants,
	}
	if vm.grants == nil {
		vm.grants = NewGrantTable(cfg.Namespace)
	}
	if mod.CounterTable != nil && len(mod.CounterTable.Sites) > 0 {
		vm.counters = make([]uint64, len(mod.CounterTable.Sites))
	}
	for _, sd := range mod.Structs {
		vm.structs[sd.Name] = sd
	}
	for _, ed := range mod.Enums {
		valid := make(map[int64]bool, len(ed.Variants))
		for _, v := range ed.Variants {
			valid[int64(v.Discriminant)] = true
		}
		vm.enums[ed.Name] = valid
		vm.enumDefs[ed.Name] = ed
	}
	for _, fn := range mod.Funcs {
		vm.funcs[fn.Name] = fn
	}
	entry := vm.funcs[fnName]
	if entry == nil {
		return nil, fmt.Errorf("verify: function %q not found in module %q", fnName, mod.Package)
	}
	if len(args) != len(entry.Params) {
		return nil, fmt.Errorf("verify: %s expects %d args, got %d", fnName, len(entry.Params), len(args))
	}

	val, ok := vm.callFunc(entry, args)
	var snapshot *MiriSnapshot
	if cfg.CopyResult && ok && !vm.halted {
		if data, copied := vm.snapshot(entry, val, 0, 0); copied {
			snapshot = &data
		}
	}
	return &MiriResult{
		Snapshot:        snapshot,
		OK:              len(vm.viols) == 0,
		Value:           val,
		Steps:           vm.steps,
		Counters:        vm.counters,
		CounterOverflow: vm.counterOverflow,
		Violations:      vm.viols,
	}, nil
}

func (vm *miriVM) fail(code, kind, fnName string, pos ir.Pos, format string, args ...any) {
	vm.viols = append(vm.viols, MiriViolation{
		Code:     code,
		Kind:     kind,
		FuncName: fnName,
		Pos:      pos,
		Message:  fmt.Sprintf(format, args...),
	})
	vm.halted = true
}

func (vm *miriVM) tick(fnName string, pos ir.Pos) bool {
	vm.steps++
	if vm.steps > vm.cfg.MaxSteps {
		vm.fail(DiagMIRIUB, "step_limit", fnName, pos, "exceeded MIRI step limit (%d)", vm.cfg.MaxSteps)
		return false
	}
	return !vm.halted
}

func (vm *miriVM) newAlloc(size int64, arenaGen uint64, initialized bool) *miriAlloc {
	if size < 0 {
		size = 0
	}
	id := vm.nextAlloc
	vm.nextAlloc++
	tag := vm.nextTag
	vm.nextTag++
	a := &miriAlloc{
		id:        id,
		size:      size,
		arenaGen:  arenaGen,
		initBytes: make([]bool, size),
		data:      make([]int64, size),
		borrows:   []borrowItem{{tag: tag, isMut: true}},
	}
	if initialized {
		for i := range a.initBytes {
			a.initBytes[i] = true
		}
	}
	vm.allocs[id] = a
	return a
}

func (vm *miriVM) checkBorrowAccess(fnName string, pos ir.Pos, a *miriAlloc, tag uint64, write bool) bool {
	if !vm.cfg.StrictAliasing || tag == 0 {
		return true
	}
	idx := -1
	for i := range a.borrows {
		if a.borrows[i].tag == tag {
			idx = i
			break
		}
	}
	if idx < 0 {
		vm.fail(DiagMIRIAlias, "aliasing_violation", fnName, pos,
			"use of invalidated borrow tag %d on allocation %d (stacked-borrows violation)", tag, a.id)
		return false
	}
	if write {
		if !a.borrows[idx].isMut {
			vm.fail(DiagMIRIAlias, "aliasing_violation", fnName, pos,
				"write through shared/read-only borrow tag %d on allocation %d", tag, a.id)
			return false
		}
		// Writing through tag pops all derived tags strictly above idx.
		a.borrows = a.borrows[:idx+1]
	} else {
		// Reading through tag pops any younger exclusive mutable borrows above idx.
		for j := len(a.borrows) - 1; j > idx; j-- {
			if a.borrows[j].isMut {
				a.borrows = a.borrows[:idx+1]
				break
			}
		}
	}
	return true
}

func (vm *miriVM) checkAllocAlive(fnName string, pos ir.Pos, v MiriValue) (*miriAlloc, bool) {
	if v.AllocID == 0 {
		vm.fail(DiagMIRIAlias, "provenance_invalid", fnName, pos, "pointer/slice dereference lacks valid provenance")
		return nil, false
	}
	a, ok := vm.allocs[v.AllocID]
	if !ok {
		vm.fail(DiagMIRIUB, "dangling_arena", fnName, pos, "unknown allocation ID %d", v.AllocID)
		return nil, false
	}
	if a.freed || !vm.liveGens[a.arenaGen] {
		vm.fail(DiagMIRIUB, "dangling_arena", fnName, pos,
			"use-after-free on allocation %d from exited arena generation %d", a.id, a.arenaGen)
		return nil, false
	}
	return a, true
}

func (vm *miriVM) checkEnumValid(fnName string, pos ir.Pos, enumName string, discrim int64) bool {
	if !vm.cfg.CheckEnumDiscrim || enumName == "" {
		return true
	}
	validSet, ok := vm.enums[enumName]
	if !ok {
		return true
	}
	if !validSet[discrim] {
		vm.fail(DiagMIRIUB, "invalid_discriminant", fnName, pos,
			"invalid discriminant %d for enum %s", discrim, enumName)
		return false
	}
	return true
}

func (vm *miriVM) callFunc(fn *ir.Func, args []MiriValue) (MiriValue, bool) {
	fr := &miriFrame{
		fn:     fn,
		locals: make(map[int]MiriValue, len(fn.Params)+len(fn.Locals)),
	}
	for i, p := range fn.Params {
		v := args[i]
		if v.Ty.Kind == ir.TypeInvalid {
			v.Ty = p.Type
		}
		fr.locals[p.ID] = vm.store(MiriValue{}, v, p.Type)
	}
	for _, loc := range fn.Locals {
		fr.locals[loc.ID] = MiriValue{Kind: MiriUninit, Ty: loc.Type}
	}
	retVal, returned := vm.execBlock(fr, fn.Body)
	if vm.halted {
		return MiriValue{}, false
	}
	// Catch escaping dangling arena pointer/slice right at function return.
	if returned == miriReturn && (retVal.Kind == MiriPtr || retVal.Kind == MiriSlice) && retVal.AllocID != 0 {
		if _, ok := vm.checkAllocAlive(fn.Name, fn.Pos, retVal); !ok {
			return MiriValue{}, false
		}
	}
	return retVal, true
}

func (vm *miriVM) newFieldAlloc(ty ir.Type, fields map[string]MiriValue) MiriValue {
	a := vm.newAlloc(0, 0, true)
	a.fields = fields
	return MiriValue{Kind: MiriPtr, AllocID: a.id, BorrowTag: a.borrows[0].tag, IsMut: true, Ty: ty}
}

func (vm *miriVM) newOptSome(val MiriValue, optTy ir.Type) MiriValue {
	return vm.newFieldAlloc(optTy, map[string]MiriValue{
		"has_val": {Kind: MiriBool, Bool: true, Ty: ir.TyBool},
		"val":     val,
	})
}

func (vm *miriVM) newOptNone(optTy ir.Type) MiriValue {
	return vm.newFieldAlloc(optTy, map[string]MiriValue{
		"has_val": {Kind: MiriBool, Bool: false, Ty: ir.TyBool},
	})
}

func (vm *miriVM) newResultOk(val MiriValue, resTy ir.Type) MiriValue {
	if ir.IsTypedErrorResult(resTy) {
		return vm.newFieldAlloc(resTy, map[string]MiriValue{
			"tag": {Kind: MiriUint, Uint: 0, Ty: ir.TyU32},
			"err": {Kind: MiriInt, Int: 0, Ty: ir.TyI32},
			"val": val,
		})
	}
	return vm.newFieldAlloc(resTy, map[string]MiriValue{
		"err": {Kind: MiriInt, Int: 0, Ty: ir.TyI32},
		"val": val,
	})
}

func (vm *miriVM) newResultErr(errVal MiriValue, resTy ir.Type) MiriValue {
	if ir.IsTypedErrorResult(resTy) {
		return vm.newFieldAlloc(resTy, map[string]MiriValue{
			"tag": {Kind: MiriUint, Uint: 1, Ty: ir.TyU32},
			"err": {Kind: MiriInt, Int: 1, Ty: ir.TyI32},
			"val": errVal,
		})
	}
	e := int64(int32(asInt64(errVal)))
	return vm.newFieldAlloc(resTy, map[string]MiriValue{
		"err": {Kind: MiriInt, Int: e, Ty: ir.TyI32},
	})
}

func (vm *miriVM) newTypedResult(tag uint32, val MiriValue, resTy ir.Type) MiriValue {
	return vm.newFieldAlloc(resTy, map[string]MiriValue{
		"tag": {Kind: MiriUint, Uint: uint64(tag), Ty: ir.TyU32},
		"err": {Kind: MiriInt, Int: int64(tag), Ty: ir.TyI32},
		"val": val,
	})
}

func (vm *miriVM) applyTraceAppend(fnName string, pos ir.Pos, bufVal MiriValue, text string) {
	if bufVal.AllocID == 0 {
		return
	}
	a, ok := vm.checkAllocAlive(fnName, pos, bufVal)
	if !ok {
		return
	}
	used := uint32(asInt64(a.fields["used"]))
	sl := a.fields["bytes"]
	sa, sok := vm.checkAllocAlive(fnName, pos, sl)
	if !sok {
		return
	}
	need := uint64(len(text)) + 2
	if uint64(used)+need > uint64(sl.SliceLen) || len(text) > 65535 {
		a.fields["truncated"] = MiriValue{Kind: MiriBool, Bool: true, Ty: ir.TyBool}
		return
	}
	off := int(used)
	if sa.data != nil {
		for off+int(need) > len(sa.data) {
			sa.data = append(sa.data, 0)
		}
		sa.data[off] = int64(uint8(len(text) & 0xff))
		sa.data[off+1] = int64(uint8((len(text) >> 8) & 0xff))
		for i := 0; i < len(text); i++ {
			sa.data[off+2+i] = int64(text[i])
		}
	}
	a.fields["used"] = MiriValue{Kind: MiriUint, Uint: uint64(used + uint32(need)), Ty: ir.TyU32}
}

func (vm *miriVM) zeroValue(ty ir.Type) MiriValue {
	switch ty.EffectiveKind() {
	case ir.TypeVoid:
		return MiriValue{Kind: MiriVoid, Ty: ty}
	case ir.TypeBool:
		return MiriValue{Kind: MiriBool, Bool: false, Ty: ty}
	case ir.TypeF32, ir.TypeF64:
		return MiriValue{Kind: MiriFloat, Float: 0, Ty: ty}
	case ir.TypeStr:
		return MiriValue{Kind: MiriStr, Str: "", Ty: ty}
	case ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize, ir.TypeGrant:
		return MiriValue{Kind: MiriUint, Uint: 0, Ty: ty}
	case ir.TypeI8, ir.TypeI16, ir.TypeI32, ir.TypeI64, ir.TypeIsize, ir.TypeDuration, ir.TypeBytes, ir.TypeMoney:
		return MiriValue{Kind: MiriInt, Int: 0, Ty: ty}
	case ir.TypeStruct:
		fields := make(map[string]MiriValue)
		if sd := vm.structs[ty.Name]; sd != nil {
			for _, fl := range sd.Fields {
				fields[fl.Name] = vm.zeroValue(fl.Type)
			}
		}
		return vm.newFieldAlloc(ty, fields)
	case ir.TypeTuple:
		fields := make(map[string]MiriValue, len(ty.Fields))
		for i, ft := range ty.Fields {
			fields[fmt.Sprintf("f%d", i)] = vm.zeroValue(ft)
		}
		return vm.newFieldAlloc(ty, fields)
	case ir.TypeArray:
		n := int64(ty.ArrayLen)
		a := vm.newAlloc(n, 0, true)
		a.slots = make([]MiriValue, n)
		if ty.Elem != nil {
			for i := int64(0); i < n; i++ {
				zv := vm.zeroValue(*ty.Elem)
				a.slots[i] = zv
				a.data[i] = asInt64(zv)
			}
		}
		return MiriValue{Kind: MiriSlice, AllocID: a.id, SliceLen: n, BorrowTag: a.borrows[0].tag, IsMut: true, Ty: ty}
	case ir.TypeSlice:
		a := vm.newAlloc(0, 0, true)
		return MiriValue{Kind: MiriSlice, AllocID: a.id, SliceLen: 0, BorrowTag: a.borrows[0].tag, IsMut: true, Ty: ty}
	case ir.TypeOptional:
		return vm.newOptNone(ty)
	case ir.TypeResult:
		return vm.newResultOk(MiriValue{Kind: MiriVoid}, ty)
	case ir.TypeEnum:
		if ed := vm.enumDefs[ty.Name]; ed != nil && ed.HasPayload {
			a := vm.newAlloc(0, 0, true)
			a.fields = make(map[string]MiriValue)
			return MiriValue{Kind: MiriEnum, Discrim: 0, EnumName: ty.Name, AllocID: a.id, BorrowTag: a.borrows[0].tag, IsMut: true, Ty: ty}
		}
		return MiriValue{Kind: MiriEnum, Discrim: 0, EnumName: ty.Name, Ty: ty}
	default:
		return MiriValue{Kind: MiriPtr, AllocID: 0, Ty: ty}
	}
}

func (vm *miriVM) getOrBoxLocal(fr *miriFrame, localID int, isMut bool, ptrTy ir.Type) MiriValue {
	if fr.boxes == nil {
		fr.boxes = make(map[int]uint64)
	}
	id, ok := fr.boxes[localID]
	var a *miriAlloc
	if ok {
		a = vm.allocs[id]
	}
	if a == nil {
		cur := fr.locals[localID]
		a = vm.newAlloc(1, 0, cur.Kind != MiriUninit)
		a.slots = []MiriValue{cur}
		a.data[0] = asInt64(cur)
		fr.boxes[localID] = a.id
	}
	return MiriValue{
		Kind:      MiriPtr,
		AllocID:   a.id,
		Offset:    0,
		BorrowTag: a.borrows[0].tag,
		IsMut:     isMut,
		Ty:        ptrTy,
	}
}

type miriFlow uint8

const (
	miriNext miriFlow = iota
	miriReturn
	miriBreak
	miriContinue
)

func (vm *miriVM) execBlock(fr *miriFrame, stmts []ir.Stmt) (MiriValue, miriFlow) {
	fn := fr.fn
	locals := fr.locals
	var defers []*ir.Defer
	finish := func(rv MiriValue, flow miriFlow) (MiriValue, miriFlow) {
		failed := false
		if flow == miriReturn && rv.Ty.Kind == ir.TypeResult {
			if a := vm.allocs[rv.AllocID]; a != nil {
				failed = asInt64(a.fields["err"]) != 0
			}
		}
		for i := len(defers) - 1; i >= 0 && !vm.halted; i-- {
			if cleanup := defers[i]; !cleanup.ErrOnly || failed {
				vm.execBlock(fr, cleanup.Body)
			}
		}
		return rv, flow
	}
	unwrapEarly := func() (MiriValue, miriFlow) {
		rv := *fr.earlyRet
		fr.earlyRet = nil
		return finish(rv, miriReturn)
	}
	for _, s := range stmts {
		if !vm.tick(fn.Name, s.StmtPos()) {
			return MiriValue{}, miriNext
		}
		switch st := s.(type) {
		case *ir.LocalSet:
			v, ok := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			loc := fn.LocalByID(st.LocalID)
			if loc.Type.Kind == ir.TypeEnum && loc.Type.Name != "" {
				if v.Kind == MiriInt || v.Kind == MiriUint {
					d := v.Int
					if v.Kind == MiriUint {
						d = int64(v.Uint)
					}
					if !vm.checkEnumValid(fn.Name, st.Pos, loc.Type.Name, d) {
						return MiriValue{}, miriNext
					}
					v = MiriValue{Kind: MiriEnum, Discrim: d, Int: d, EnumName: loc.Type.Name, Ty: loc.Type}
				} else if v.Kind == MiriEnum {
					if !vm.checkEnumValid(fn.Name, st.Pos, loc.Type.Name, v.Discrim) {
						return MiriValue{}, miriNext
					}
				}
			}
			vm.assign(fr, st.LocalID, vm.store(locals[st.LocalID], v, loc.Type))
		case *ir.GlobalSet:
			v, ok := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			cur, ok := vm.global(st.GlobalID, fn.Name, st.Pos)
			if !ok {
				return MiriValue{}, miriNext
			}
			vm.assign(&vm.globals, st.GlobalID, vm.store(cur, v, cur.Ty))

		case *ir.FieldSet:
			base, ok1 := vm.evalExpr(fr, st.Base, st.Pos)
			if !ok1 {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			val, ok2 := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok2 {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, val, "field store value") {
				return MiriValue{}, miriNext
			}
			a, ok := vm.checkAllocAlive(fn.Name, st.Pos, base)
			if !ok {
				return MiriValue{}, miriNext
			}
			if !vm.checkWrite(fn.Name, st.Pos, a, base) {
				return MiriValue{}, miriNext
			}
			if a.fields == nil {
				a.fields = make(map[string]MiriValue)
			}
			a.fields[st.Field] = vm.storeSlot(a.fields[st.Field], val)

		case *ir.IndexSet:
			base, ok1 := vm.evalExpr(fr, st.Base, st.Pos)
			idxV, ok2 := vm.evalExpr(fr, st.Index, st.Pos)
			val, ok3 := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok1 || !ok2 || !ok3 {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, idxV, "index") || !vm.checkInitialized(fn.Name, st.Pos, val, "store value") {
				return MiriValue{}, miriNext
			}
			a, ok := vm.checkAllocAlive(fn.Name, st.Pos, base)
			if !ok {
				return MiriValue{}, miriNext
			}
			if !vm.checkWrite(fn.Name, st.Pos, a, base) {
				return MiriValue{}, miriNext
			}
			idx := asInt64(idxV)
			limit := a.size
			if base.Kind == MiriSlice && base.SliceLen < limit {
				limit = base.SliceLen
			}
			absIdx := base.Offset + idx
			if idx < 0 || idx >= limit || absIdx < 0 || absIdx >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, st.Pos, "index %d out of bounds [0, %d)", idx, limit)
				return MiriValue{}, miriNext
			}
			a.data[absIdx] = asInt64(val)
			if a.slots != nil {
				a.slots[absIdx] = vm.storeSlot(a.slots[absIdx], val)
			}
			a.initBytes[absIdx] = true

		case *ir.CapRevoke:
			gv, ok := vm.evalExpr(fr, st.Grant, st.Pos)
			if ok {
				vm.grants.Revoke(UnpackGrantHandle(gv.Uint))
			}
		case *ir.CapClunk:
			gv, ok := vm.evalExpr(fr, st.Grant, st.Pos)
			if ok {
				vm.grants.Clunk(UnpackGrantHandle(gv.Uint))
			}
		case *ir.CounterAdd:
			if int(st.CounterID) < len(vm.counters) {
				cur := vm.counters[st.CounterID]
				if st.Delta > ^uint64(0)-cur {
					vm.counters[st.CounterID] = ^uint64(0)
					vm.counterOverflow = true
				} else {
					vm.counters[st.CounterID] = cur + st.Delta
				}
			}
		case *ir.Eval:
			if _, ok := vm.evalExpr(fr, st.Expr, st.Pos); !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}

		case *ir.Break:
			return finish(MiriValue{}, miriBreak)
		case *ir.Continue:
			return finish(MiriValue{}, miriContinue)
		case *ir.Return:
			if st.Val == nil {
				rv := MiriValue{Kind: MiriVoid}
				if fn.Ret.Kind == ir.TypeResult {
					rv = vm.newResultOk(rv, fn.Ret)
				}
				return finish(rv, miriReturn)
			}
			v, ok := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, v, "return value") {
				return MiriValue{}, miriNext
			}
			if fn.Ret.Kind == ir.TypeResult && v.Ty.Kind != ir.TypeResult {
				v = vm.newResultOk(v, fn.Ret)
			}
			return finish(vm.store(MiriValue{}, v, fn.Ret), miriReturn)

		case *ir.Fail:
			v, ok := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, v, "fail value") {
				return MiriValue{}, miriNext
			}
			if ir.IsTypedErrorResult(fn.Ret) && ir.IsTypedErrorResult(v.Ty) {
				return finish(v, miriReturn)
			}
			return finish(vm.newResultErr(v, fn.Ret), miriReturn)

		case *ir.TraceAppend:
			bv, ok := vm.evalExpr(fr, st.Buffer, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			vm.applyTraceAppend(fn.Name, st.Pos, bv, st.Text)

		case *ir.If:
			c, ok := vm.evalExpr(fr, st.Cond, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, c, "if condition") {
				return MiriValue{}, miriNext
			}
			if c.Bool || c.Int != 0 || c.Uint != 0 {
				if rv, ret := vm.execBlock(fr, st.Then); ret != miriNext || vm.halted {
					return finish(rv, ret)
				}
			} else {
				if rv, ret := vm.execBlock(fr, st.Else); ret != miriNext || vm.halted {
					return finish(rv, ret)
				}
			}

		case *ir.ForRange:
			loV, ok1 := vm.evalExpr(fr, st.Start, st.Pos)
			hiV, ok2 := vm.evalExpr(fr, st.End, st.Pos)
			if !ok1 || !ok2 {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			// Parallel MIR uses the same deterministic ascending schedule as
			// serial MIR. Stop on the endpoint before incrementing a maximum.
			ty := fn.LocalByID(st.ItemID).Type
			lo, hi := asInt64(loV), asInt64(hiV)
			descending := lo > hi
			if ty.IsUnsigned() {
				descending = uint64(lo) > uint64(hi)
			}
			if descending || lo == hi && !st.Inclusive {
				continue
			}
			last := uint64(hi)
			if !st.Inclusive {
				last--
			}
			for i := uint64(lo); ; i++ {
				if !vm.tick(fn.Name, st.Pos) {
					return MiriValue{}, miriNext
				}
				if ty.IsUnsigned() {
					vm.assign(fr, st.ItemID, MiriValue{Kind: MiriUint, Uint: i, Ty: ty})
				} else {
					vm.assign(fr, st.ItemID, MiriValue{Kind: MiriInt, Int: int64(i), Ty: ty})
				}
				rv, flow := vm.execBlock(fr, st.Body)
				if flow == miriReturn || vm.halted {
					return finish(rv, flow)
				}
				if flow == miriBreak || i == last {
					break
				}
			}

		case *ir.While:
			for {
				if !vm.tick(fn.Name, st.Pos) {
					return MiriValue{}, miriNext
				}
				c, ok := vm.evalExpr(fr, st.Cond, st.Pos)
				if !ok {
					if fr.earlyRet != nil {
						return unwrapEarly()
					}
					return MiriValue{}, miriNext
				}
				if !vm.checkInitialized(fn.Name, st.Pos, c, "while condition") {
					return MiriValue{}, miriNext
				}
				if !c.Bool && c.Int == 0 && c.Uint == 0 {
					break
				}
				rv, flow := vm.execBlock(fr, st.Body)
				if flow == miriReturn || vm.halted {
					return finish(rv, flow)
				}
				if flow == miriBreak {
					break
				}
			}

		case *ir.ArenaBlock:
			gen := vm.nextGen
			vm.nextGen++
			vm.liveGens[gen] = true
			vm.assign(fr, st.LocalID, MiriValue{Kind: MiriUint, Uint: gen, ArenaGen: gen, Ty: ir.TyArena})
			rv, ret := vm.execBlock(fr, st.Body)
			// Invalidate all allocations belonging to this arena generation on scope exit.
			delete(vm.liveGens, gen)
			for _, a := range vm.allocs {
				if a.arenaGen == gen {
					a.freed = true
				}
			}
			if vm.halted {
				return MiriValue{}, miriNext
			}
			if ret != miriNext {
				if (rv.Kind == MiriPtr || rv.Kind == MiriSlice) && rv.AllocID != 0 {
					if _, ok := vm.checkAllocAlive(fn.Name, st.Pos, rv); !ok {
						return MiriValue{}, miriNext
					}
				}
				return finish(rv, ret)
			}

		case *ir.Switch:
			sc, ok := vm.evalExpr(fr, st.Scrutinee, st.Pos)
			if !ok {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, sc, "switch scrutinee") {
				return MiriValue{}, miriNext
			}
			if sc.Kind == MiriEnum && !vm.checkEnumValid(fn.Name, st.Pos, sc.EnumName, sc.Discrim) {
				return MiriValue{}, miriNext
			}
			sv := asInt64(sc)
			matched := false
			for _, c := range st.Cases {
				for _, tv := range c.TagValues {
					if sv == tv {
						matched = true
						if rv, ret := vm.execBlock(fr, c.Body); ret != miriNext || vm.halted {
							return finish(rv, ret)
						}
						break
					}
				}
				if matched {
					break
				}
			}
			if !matched {
				if rv, ret := vm.execBlock(fr, st.Default); ret != miriNext || vm.halted {
					return finish(rv, ret)
				}
			}

		case *ir.SimdStore:
			vm.execSimdStore(fr, st)
			if vm.halted {
				return finish(MiriValue{}, miriNext)
			}

		case *ir.MemStore:
			addr, ok1 := vm.evalExpr(fr, st.Addr, st.Pos)
			val, ok2 := vm.evalExpr(fr, st.Val, st.Pos)
			if !ok1 || !ok2 {
				if fr.earlyRet != nil {
					return unwrapEarly()
				}
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, addr, "store address") ||
				!vm.checkInitialized(fn.Name, st.Pos, val, "store value") {
				return MiriValue{}, miriNext
			}
			a, ok := vm.checkAllocAlive(fn.Name, st.Pos, addr)
			if !ok {
				return MiriValue{}, miriNext
			}
			if !vm.checkWrite(fn.Name, st.Pos, a, addr) {
				return MiriValue{}, miriNext
			}
			if addr.Ty.Kind == ir.TypeRef && addr.Ty.Elem != nil && miriAggregate(*addr.Ty.Elem) && st.Offset == 0 {
				addr.Ty = *addr.Ty.Elem
				vm.store(addr, val, addr.Ty)
				continue
			}
			if addr.Field != "" && st.Offset == 0 {
				a.fields[addr.Field] = vm.storeSlot(a.fields[addr.Field], val)
				continue
			}
			off := addr.Offset + int64(st.Offset)
			if off < 0 || off >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, st.Pos, "memory store offset %d out of bounds [0, %d)", off, a.size)
				return MiriValue{}, miriNext
			}
			a.data[off] = asInt64(val)
			if a.slots != nil {
				a.slots[off] = vm.storeSlot(a.slots[off], val)
			}
			a.initBytes[off] = true

		case *ir.Defer:
			defers = append(defers, st)

		default:
			vm.fail(DiagMIRIUB, "unsupported_stmt", fn.Name, s.StmtPos(), "unsupported MIR statement %T", s)
			return MiriValue{}, miriNext
		}
	}
	return finish(MiriValue{Kind: MiriVoid}, miriNext)
}

func (vm *miriVM) checkInitialized(fnName string, pos ir.Pos, v MiriValue, what string) bool {
	if v.Kind == MiriUninit {
		vm.fail(DiagMIRIUB, "uninit", fnName, pos, "read of uninitialized %s", what)
		return false
	}
	return true
}

func (vm *miriVM) evalExpr(fr *miriFrame, e ir.Expr, pos ir.Pos) (MiriValue, bool) {
	fn := fr.fn
	if e == nil {
		return MiriValue{Kind: MiriVoid}, true
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		if x.Ty.IsSigned() {
			return MiriValue{Kind: MiriInt, Int: int64(x.Val), Ty: x.Ty}, true
		}
		return MiriValue{Kind: MiriUint, Uint: x.Val, Ty: x.Ty}, true
	case *ir.ConstInt128:
		if x.Ty.IsSigned() {
			return MiriValue{Kind: MiriInt, Int: int64(x.Bits.Lo), Uint: x.Bits.Lo, Hi: x.Bits.Hi, Ty: x.Ty}, true
		}
		return MiriValue{Kind: MiriUint, Uint: x.Bits.Lo, Int: int64(x.Bits.Lo), Hi: x.Bits.Hi, Ty: x.Ty}, true
	case *ir.ConstFloat:
		return miriFloat(x.Val, x.Ty), true
	case *ir.ConstBool:
		return MiriValue{Kind: MiriBool, Bool: x.Val, Ty: ir.TyBool}, true
	case *ir.ConstStr:
		return MiriValue{Kind: MiriStr, Str: x.Val, Ty: ir.TyStr}, true
	case *ir.ConstBytes:
		return vm.byteView(x.Val, x.Type()), true
	case *ir.ConstNull:
		return vm.zeroValue(x.Type()), true
	case *ir.GlobalGet:
		return vm.global(x.GlobalID, fn.Name, pos)
	case *ir.LocalGet:
		v, ok := vm.slot(fr, x.LocalID)
		if !ok || v.Kind == MiriUninit {
			vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "read of uninitialized local slot %d", x.LocalID)
			return MiriValue{}, false
		}
		return v, true
	case *ir.StructLit:
		fields := make(map[string]MiriValue, len(x.Fields))
		if sd := vm.structs[x.StructName]; sd != nil {
			for _, fl := range sd.Fields {
				fields[fl.Name] = vm.zeroValue(fl.Type)
			}
		}
		for _, f := range x.Fields {
			fv, ok := vm.evalExpr(fr, f.Val, pos)
			if !ok {
				return MiriValue{}, false
			}
			fields[f.Name] = vm.storeSlot(fields[f.Name], fv)
		}
		return vm.newFieldAlloc(x.Ty, fields), true
	case *ir.TupleLit:
		fields := make(map[string]MiriValue, len(x.Elems))
		for i, el := range x.Elems {
			ev, ok := vm.evalExpr(fr, el, pos)
			if !ok {
				return MiriValue{}, false
			}
			key := fmt.Sprintf("f%d", i)
			fields[key] = vm.storeSlot(MiriValue{}, ev)
		}
		return vm.newFieldAlloc(x.Ty, fields), true
	case *ir.CapAcquire:
		b := vm.mod.CapBindingByID(x.BindingID)
		h, errno := vm.grants.Acquire(b)
		if errno != ir.GrantErrnoOK {
			return vm.newResultErr(MiriValue{Kind: MiriInt, Int: int64(errno), Ty: ir.TyI32}, x.Ty), true
		}
		var gTy ir.Type
		if x.Ty.Elem != nil {
			gTy = *x.Ty.Elem
		}
		return vm.newResultOk(MiriValue{Kind: MiriUint, Uint: h.Pack(), Ty: gTy}, x.Ty), true
	case *ir.CapDelegate:
		gv, ok := vm.evalExpr(fr, x.Grant, pos)
		if !ok {
			return MiriValue{}, false
		}
		b := vm.mod.CapBindingByID(x.BindingID)
		h, errno := vm.grants.Delegate(UnpackGrantHandle(gv.Uint), b)
		if errno != ir.GrantErrnoOK {
			return vm.newResultErr(MiriValue{Kind: MiriInt, Int: int64(errno), Ty: ir.TyI32}, x.Ty), true
		}
		var gTy ir.Type
		if x.Ty.Elem != nil {
			gTy = *x.Ty.Elem
		}
		return vm.newResultOk(MiriValue{Kind: MiriUint, Uint: h.Pack(), Ty: gTy}, x.Ty), true
	case *ir.CapInvoke:
		gv, ok := vm.evalExpr(fr, x.Grant, pos)
		if !ok {
			return MiriValue{}, false
		}
		var buf []byte
		var sliceAlloc *miriAlloc
		var sliceOff int64
		var sliceLen int64
		if len(x.Args) > 0 {
			av, aok := vm.evalExpr(fr, x.Args[0], pos)
			if !aok {
				return MiriValue{}, false
			}
			if a, ok := vm.allocs[av.AllocID]; ok && a != nil {
				sliceAlloc = a
				sliceOff = av.Offset
				sliceLen = av.SliceLen
				buf = make([]byte, sliceLen)
				for i := int64(0); i < sliceLen && int(sliceOff+i) < len(a.data); i++ {
					buf[i] = byte(a.data[sliceOff+i])
				}
			}
		}
		n, errno := vm.grants.Invoke(UnpackGrantHandle(gv.Uint), x.Verb, x.VerbMask, buf)
		if errno != ir.GrantErrnoOK {
			return vm.newResultErr(MiriValue{Kind: MiriInt, Int: int64(errno), Ty: ir.TyI32}, x.Ty), true
		}
		if sliceAlloc != nil && (x.Verb == "read" || x.Verb == "stat" || x.Verb == "watch") {
			for i := 0; i < n && int(sliceOff+int64(i)) < len(sliceAlloc.data); i++ {
				sliceAlloc.data[sliceOff+int64(i)] = int64(buf[i])
				if int(sliceOff+int64(i)) < len(sliceAlloc.slots) {
					sliceAlloc.slots[sliceOff+int64(i)] = MiriValue{Kind: MiriUint, Uint: uint64(buf[i]), Ty: ir.TyU8}
				}
			}
		}
		return vm.newResultOk(MiriValue{Kind: MiriUint, Uint: uint64(n), Ty: ir.TyUsize}, x.Ty), true
	case *ir.TupleGet:
		base, ok := vm.evalExpr(fr, x.Base, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, base, "tuple base") {
			return MiriValue{}, false
		}
		a, ok := vm.checkAllocAlive(fn.Name, pos, base)
		if !ok {
			return MiriValue{}, false
		}
		key := fmt.Sprintf("f%d", x.Index)
		fv, found := a.fields[key]
		if !found {
			vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "missing tuple element %d", x.Index)
			return MiriValue{}, false
		}
		return fv, true
	case *ir.ArrayLit:
		n := int64(len(x.Elems))
		a := vm.newAlloc(n, 0, true)
		a.slots = make([]MiriValue, n)
		for i, el := range x.Elems {
			ev, ok := vm.evalExpr(fr, el, pos)
			if !ok {
				return MiriValue{}, false
			}
			elem := ev.Ty
			if x.Ty.Elem != nil {
				elem = *x.Ty.Elem
			}
			a.slots[i] = vm.store(MiriValue{}, ev, elem)
			a.data[i] = asInt64(ev)
		}
		return MiriValue{Kind: MiriSlice, AllocID: a.id, SliceLen: n, BorrowTag: a.borrows[0].tag, IsMut: true, Ty: x.Ty}, true
	case *ir.MakeEnum:
		if !vm.checkEnumValid(fn.Name, pos, x.EnumName, x.Tag) {
			return MiriValue{}, false
		}
		ed := vm.enumDefs[x.EnumName]
		if (ed != nil && ed.HasPayload) || len(x.Payload) > 0 {
			a := vm.newAlloc(0, 0, true)
			a.fields = make(map[string]MiriValue, len(x.Payload))
			for i, p := range x.Payload {
				pv, ok := vm.evalExpr(fr, p, pos)
				if !ok {
					return MiriValue{}, false
				}
				name := fmt.Sprintf("f%d", i)
				if ed != nil {
					if fields := ed.ByName[x.Variant].PayloadFields; i < len(fields) {
						name = fields[i].Name
					}
				}
				a.fields[name] = vm.store(MiriValue{}, pv, pv.Ty)
			}
			return MiriValue{Kind: MiriEnum, Discrim: x.Tag, Int: x.Tag, EnumName: x.EnumName, AllocID: a.id, BorrowTag: a.borrows[0].tag, IsMut: true, Ty: x.Ty}, true
		}
		return MiriValue{Kind: MiriEnum, Discrim: x.Tag, Int: x.Tag, EnumName: x.EnumName, Ty: x.Ty}, true
	case *ir.TagOf:
		ev, ok := vm.evalExpr(fr, x.Val, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, ev, "enum tag operand") {
			return MiriValue{}, false
		}
		if ev.Kind == MiriEnum && !vm.checkEnumValid(fn.Name, pos, ev.EnumName, ev.Discrim) {
			return MiriValue{}, false
		}
		d := asInt64(ev)
		if x.Ty.IsUnsigned() {
			return MiriValue{Kind: MiriUint, Uint: uint64(d), Int: d, Ty: x.Ty}, true
		}
		return MiriValue{Kind: MiriInt, Int: d, Ty: x.Ty}, true
	case *ir.FieldGet:
		if fgV, ok := x.Base.(*ir.FieldGet); ok {
			if fgP, ok2 := fgV.Base.(*ir.FieldGet); ok2 && fgP.Field == "payload" && fgP.Base.Type().Kind == ir.TypeEnum {
				ev, ok := vm.evalExpr(fr, fgP.Base, pos)
				if !ok || !vm.checkInitialized(fn.Name, pos, ev, "enum payload base") {
					return MiriValue{}, false
				}
				if !vm.checkEnumValid(fn.Name, pos, ev.EnumName, ev.Discrim) {
					return MiriValue{}, false
				}
				a, ok := vm.checkAllocAlive(fn.Name, pos, ev)
				if !ok {
					return MiriValue{}, false
				}
				fv, found := a.fields[x.Field]
				if !found {
					vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "missing enum payload field %q on %s.%s", x.Field, ev.EnumName, fgV.Field)
					return MiriValue{}, false
				}
				return fv, true
			}
		}
		base, ok := vm.evalExpr(fr, x.Base, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, base, "field base") {
			return MiriValue{}, false
		}
		if (base.Kind == MiriSlice || base.Kind == MiriStr) && x.Field == "len" {
			ln := base.SliceLen
			if base.Kind == MiriStr {
				ln = int64(len(base.Str))
			}
			return MiriValue{Kind: MiriUint, Uint: uint64(ln), Int: ln, Ty: x.Ty}, true
		}
		a, ok := vm.checkAllocAlive(fn.Name, pos, base)
		if !ok {
			return MiriValue{}, false
		}
		if !vm.checkBorrowAccess(fn.Name, pos, a, base.BorrowTag, false) {
			return MiriValue{}, false
		}
		fv, found := a.fields[x.Field]
		if !found {
			vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "missing or uninitialized field %q", x.Field)
			return MiriValue{}, false
		}
		return fv, true
	case *ir.SliceMake:
		lenV, ok := vm.evalExpr(fr, x.Len, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, lenV, "slice length") {
			return MiriValue{}, false
		}
		n := asInt64(lenV)
		if n < 0 {
			vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "negative slice allocation length %d", n)
			return MiriValue{}, false
		}
		var gen uint64
		if x.Ptr != nil {
			pV, okP := vm.evalExpr(fr, x.Ptr, pos)
			if !okP {
				return MiriValue{}, false
			}
			gen = pV.ArenaGen
		}
		a := vm.newAlloc(n, gen, true)
		return MiriValue{
			Kind:      MiriSlice,
			AllocID:   a.id,
			SliceLen:  n,
			ArenaGen:  gen,
			BorrowTag: a.borrows[0].tag,
			IsMut:     true,
			Ty:        x.Ty,
		}, true
	case *ir.SliceLen:
		s, ok := vm.evalExpr(fr, x.Slice, pos)
		if !ok {
			return MiriValue{}, false
		}
		ln := s.SliceLen
		if s.Kind == MiriStr {
			ln = int64(len(s.Str))
		}
		return MiriValue{Kind: MiriUint, Uint: uint64(ln), Int: ln, Ty: ir.TyUsize}, true
	case *ir.SliceSub:
		s, ok := vm.evalExpr(fr, x.Slice, pos)
		if !ok {
			return MiriValue{}, false
		}
		stV, ok := vm.evalExpr(fr, x.Start, pos)
		if !ok {
			return MiriValue{}, false
		}
		length := s.SliceLen
		if s.Kind == MiriStr {
			length = int64(len(s.Str))
		}
		end := length
		if !x.UsesBaseLength() {
			enV, ok := vm.evalExpr(fr, x.End, pos)
			if !ok {
				return MiriValue{}, false
			}
			end = asInt64(enV)
		}
		lo, hi := ir.SliceBounds(uint64(asInt64(stV)), uint64(end), uint64(length))
		start, end := int64(lo), int64(hi)
		if s.Kind == MiriStr {
			return MiriValue{Kind: MiriStr, Str: s.Str[start:end], Ty: x.Ty}, true
		}
		if _, ok := vm.checkAllocAlive(fn.Name, pos, s); !ok {
			return MiriValue{}, false
		}
		if start < 0 || end < start || end > s.SliceLen {
			vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "slice [%d..%d] out of bounds [0, %d]", start, end, s.SliceLen)
			return MiriValue{}, false
		}
		out := s
		out.Kind = MiriSlice
		out.Offset = s.Offset + start
		out.SliceLen = end - start
		out.Ty = x.Ty
		return out, true
	case *ir.IndexGet:
		base, ok1 := vm.evalExpr(fr, x.Base, pos)
		idxV, ok2 := vm.evalExpr(fr, x.Index, pos)
		if !ok1 || !ok2 || !vm.checkInitialized(fn.Name, pos, idxV, "index") {
			return MiriValue{}, false
		}
		if base.Kind == MiriStr {
			idx := asInt64(idxV)
			if idx < 0 || idx >= int64(len(base.Str)) {
				vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "string index %d out of bounds [0, %d)", idx, len(base.Str))
				return MiriValue{}, false
			}
			b := base.Str[idx]
			return MiriValue{Kind: MiriUint, Uint: uint64(b), Int: int64(b), Ty: x.Ty}, true
		}
		a, ok := vm.checkAllocAlive(fn.Name, pos, base)
		if !ok {
			return MiriValue{}, false
		}
		if !vm.checkBorrowAccess(fn.Name, pos, a, base.BorrowTag, false) {
			return MiriValue{}, false
		}
		idx := asInt64(idxV)
		limit := a.size
		if base.Kind == MiriSlice && base.SliceLen < limit {
			limit = base.SliceLen
		}
		absIdx := base.Offset + idx
		if idx < 0 || idx >= limit || absIdx < 0 || absIdx >= a.size {
			vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "index %d out of bounds [0, %d)", idx, limit)
			return MiriValue{}, false
		}
		if !a.initBytes[absIdx] {
			vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "read of uninitialized element [%d] in allocation %d", absIdx, a.id)
			return MiriValue{}, false
		}
		if a.slots != nil {
			v := a.slots[absIdx]
			if x.Base.Type().IsMask() {
				return MiriValue{Kind: MiriBool, Bool: asUint64(v) != 0, Ty: ir.TyBool}, true
			}
			return v, true
		}
		return MiriValue{Kind: MiriInt, Int: a.data[absIdx], Ty: x.Ty}, true
	case *ir.SimdOp:
		return vm.evalSimdOp(fr, x, pos)
	case *ir.MathUnary:
		a, ok := vm.evalExpr(fr, x.Arg, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, a, "math operand") {
			return MiriValue{}, false
		}
		return vm.mathValue(fn.Name, pos, x.Op, x.Ty, a, MiriValue{})
	case *ir.MathBinary:
		a, ok := vm.evalExpr(fr, x.A, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, a, "math operand") {
			return MiriValue{}, false
		}
		b, ok := vm.evalExpr(fr, x.B, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, b, "math operand") {
			return MiriValue{}, false
		}
		return vm.mathValue(fn.Name, pos, x.Op, x.Ty, a, b)
	case *ir.MulHigh:
		a, ok := vm.evalExpr(fr, x.Left, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, a, "mul_hi lhs") {
			return MiriValue{}, false
		}
		b, ok := vm.evalExpr(fr, x.Right, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, b, "mul_hi rhs") {
			return MiriValue{}, false
		}
		if x.Ty.Is128Bit() {
			au, bu := asUint128(a), asUint128(b)
			var res ir.Uint128
			if x.Ty.IsSigned() {
				res = au.MulHighS(bu)
				return MiriValue{Kind: MiriInt, Int: int64(res.Lo), Uint: res.Lo, Hi: res.Hi, Ty: x.Ty}, true
			}
			res = au.MulHighU(bu)
			return MiriValue{Kind: MiriUint, Uint: res.Lo, Int: int64(res.Lo), Hi: res.Hi, Ty: x.Ty}, true
		}
		if x.Ty.IsSigned() {
			au, bu := ir.Uint128FromInt64(asInt64(a)), ir.Uint128FromInt64(asInt64(b))
			prod := au.Mul(bu)
			return MiriValue{Kind: MiriInt, Int: int64(prod.Hi), Uint: prod.Hi, Ty: x.Ty}, true
		}
		au, bu := ir.Uint128{Lo: uint64(asInt64(a))}, ir.Uint128{Lo: uint64(asInt64(b))}
		prod := au.Mul(bu)
		return MiriValue{Kind: MiriUint, Uint: prod.Hi, Int: int64(prod.Hi), Ty: x.Ty}, true
	case *ir.Cast:
		src, ok := vm.evalExpr(fr, x.Src, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, src, "cast operand") {
			return MiriValue{}, false
		}
		if x.DstTy.Kind == ir.TypeEnum && x.DstTy.Name != "" {
			d := asInt64(src)
			if !vm.checkEnumValid(fn.Name, pos, x.DstTy.Name, d) {
				return MiriValue{}, false
			}
			return MiriValue{Kind: MiriEnum, Discrim: d, Int: d, EnumName: x.DstTy.Name, Ty: x.DstTy}, true
		}
		if src.Kind == MiriFloat && x.DstTy.Is128Bit() {
			var u ir.Uint128
			var ok bool
			if x.DstTy.IsSigned() {
				u, ok = ir.FloatToInt128(src.Float)
			} else {
				u, ok = ir.FloatToUint128(src.Float)
			}
			if !ok {
				vm.fail(DiagMIRIUB, "float_to_int_overflow", fn.Name, pos, "float-to-128-bit conversion out of range or non-finite")
				return MiriValue{}, false
			}
			if x.DstTy.IsSigned() {
				return MiriValue{Kind: MiriInt, Int: int64(u.Lo), Uint: u.Lo, Hi: u.Hi, Ty: x.DstTy}, true
			}
			return MiriValue{Kind: MiriUint, Uint: u.Lo, Int: int64(u.Lo), Hi: u.Hi, Ty: x.DstTy}, true
		}
		return castMiriValue(src, x.DstTy), true
	case *ir.Unary:
		if x.Op == "&" || x.Op == "&mut" {
			if !miriAggregate(x.Operand.Type()) {
				switch e := x.Operand.(type) {
				case *ir.FieldGet:
					base, ok := vm.evalExpr(fr, e.Base, pos)
					if !ok {
						return MiriValue{}, false
					}
					a, ok := vm.checkAllocAlive(fn.Name, pos, base)
					if !ok {
						return MiriValue{}, false
					}
					if _, found := a.fields[e.Field]; !found {
						vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "missing field %q", e.Field)
						return MiriValue{}, false
					}
					base.Kind = MiriPtr
					base.Ty = x.Ty
					base.Field = e.Field
					base.IsMut = x.Op == "&mut"
					return base, true
				case *ir.IndexGet:
					base, ok := vm.evalExpr(fr, e.Base, pos)
					if !ok {
						return MiriValue{}, false
					}
					index, ok := vm.evalExpr(fr, e.Index, pos)
					if !ok || !vm.checkInitialized(fn.Name, pos, index, "index") {
						return MiriValue{}, false
					}
					a, ok := vm.checkAllocAlive(fn.Name, pos, base)
					if !ok {
						return MiriValue{}, false
					}
					off := asInt64(index)
					if off < 0 || off >= base.SliceLen || base.Offset < 0 || off >= a.size-base.Offset {
						vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "index %d out of bounds [0, %d)", off, base.SliceLen)
						return MiriValue{}, false
					}
					base.Kind = MiriPtr
					base.Ty = x.Ty
					base.Offset += off
					base.IsMut = x.Op == "&mut"
					return base, true
				}
			}
			if gg, ok := x.Operand.(*ir.GlobalGet); ok && !miriAggregate(gg.Ty) {
				if _, ok := vm.global(gg.GlobalID, fn.Name, pos); !ok {
					return MiriValue{}, false
				}
				return vm.getOrBoxLocal(&vm.globals, gg.GlobalID, x.Op == "&mut", x.Ty), true
			}
			if lg, ok := x.Operand.(*ir.LocalGet); ok {
				loc := fn.LocalByID(lg.LocalID)
				if !miriAggregate(loc.Type) {
					return vm.getOrBoxLocal(fr, lg.LocalID, x.Op == "&mut", x.Ty), true
				}
			}
			v, ok := vm.evalExpr(fr, x.Operand, pos)
			if !ok {
				return MiriValue{}, false
			}
			v.Ty = x.Ty
			v.IsMut = x.Op == "&mut"
			return v, true
		}
		opV, ok := vm.evalExpr(fr, x.Operand, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, opV, "unary operand") {
			return MiriValue{}, false
		}
		switch x.Op {
		case "*":
			a, ok := vm.checkAllocAlive(fn.Name, pos, opV)
			if !ok {
				return MiriValue{}, false
			}
			if !vm.checkBorrowAccess(fn.Name, pos, a, opV.BorrowTag, false) {
				return MiriValue{}, false
			}
			if miriAggregate(x.Ty) && opV.Ty.Kind == ir.TypeRef && opV.Ty.Elem != nil && opV.Ty.Elem.Equal(x.Ty) {
				opV.Ty = x.Ty
				return opV, true
			}
			if opV.Field != "" {
				v, ok := a.fields[opV.Field]
				if !ok {
					vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "missing field %q", opV.Field)
					return MiriValue{}, false
				}
				return v, vm.checkInitialized(fn.Name, pos, v, "field dereference")
			}
			off := opV.Offset
			if off < 0 || off >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "deref offset %d out of bounds [0, %d)", off, a.size)
				return MiriValue{}, false
			}
			if !a.initBytes[off] {
				vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "deref of uninitialized allocation %d offset %d", a.id, off)
				return MiriValue{}, false
			}
			if a.slots != nil {
				return a.slots[off], true
			}
			return MiriValue{Kind: MiriInt, Int: a.data[off], Ty: x.Ty}, true
		case "-":
			if opV.Kind == MiriFloat {
				return miriFloat(-opV.Float, x.Ty), true
			}
			if x.Ty.Is128Bit() {
				u := asUint128(opV)
				if vm.cfg.StrictOverflow && isSignedType(x.Ty) && u.Eq(ir.MinInt128) {
					vm.fail(DiagMIRIUB, "signed_overflow", fn.Name, pos, "signed negation overflow on i128 MIN")
					return MiriValue{}, false
				}
				n := u.Neg()
				if isSignedType(x.Ty) {
					return MiriValue{Kind: MiriInt, Int: int64(n.Lo), Uint: n.Lo, Hi: n.Hi, Ty: x.Ty}, true
				}
				return MiriValue{Kind: MiriUint, Uint: n.Lo, Int: int64(n.Lo), Hi: n.Hi, Ty: x.Ty}, true
			}
			v := asInt64(opV)
			if vm.cfg.StrictOverflow && isSignedType(x.Ty) && v == minSigned(x.Ty) {
				vm.fail(DiagMIRIUB, "signed_overflow", fn.Name, pos, "signed negation overflow on %d", v)
				return MiriValue{}, false
			}
			return castMiriValue(MiriValue{Kind: MiriInt, Int: -v}, x.Ty), true
		case "~":
			if x.Ty.Is128Bit() {
				n := asUint128(opV).Not()
				if isSignedType(x.Ty) {
					return MiriValue{Kind: MiriInt, Int: int64(n.Lo), Uint: n.Lo, Hi: n.Hi, Ty: x.Ty}, true
				}
				return MiriValue{Kind: MiriUint, Uint: n.Lo, Int: int64(n.Lo), Hi: n.Hi, Ty: x.Ty}, true
			}
			v := ^asInt64(opV)
			return castMiriValue(MiriValue{Kind: MiriInt, Int: v, Ty: x.Ty}, x.Ty), true
		case "!":
			return MiriValue{Kind: MiriBool, Bool: !opV.Bool && opV.Int == 0 && opV.Uint == 0 && opV.Hi == 0, Ty: ir.TyBool}, true
		}
		vm.fail(DiagMIRIUB, "unsupported_unary", fn.Name, pos, "unsupported unary op %q", x.Op)
		return MiriValue{}, false
	case *ir.Binary:
		if x.Op == "&&" || x.Op == "||" {
			l, ok1 := vm.evalExpr(fr, x.Left, pos)
			if !ok1 || !vm.checkInitialized(fn.Name, pos, l, "lhs") {
				return MiriValue{}, false
			}
			lt := l.Bool || l.Int != 0 || l.Uint != 0
			if x.Op == "&&" && !lt {
				return MiriValue{Kind: MiriBool, Bool: false, Ty: ir.TyBool}, true
			}
			if x.Op == "||" && lt {
				return MiriValue{Kind: MiriBool, Bool: true, Ty: ir.TyBool}, true
			}
			r, ok2 := vm.evalExpr(fr, x.Right, pos)
			if !ok2 || !vm.checkInitialized(fn.Name, pos, r, "rhs") {
				return MiriValue{}, false
			}
			rt := r.Bool || r.Int != 0 || r.Uint != 0
			return MiriValue{Kind: MiriBool, Bool: rt, Ty: ir.TyBool}, true
		}
		l, ok1 := vm.evalExpr(fr, x.Left, pos)
		if !ok1 {
			return MiriValue{}, false
		}
		r, ok2 := vm.evalExpr(fr, x.Right, pos)
		if !ok2 || !vm.checkInitialized(fn.Name, pos, l, "lhs") || !vm.checkInitialized(fn.Name, pos, r, "rhs") {
			return MiriValue{}, false
		}
		return vm.evalBinary(fn.Name, pos, x.Op, x.Ty, l, r)
	case *ir.ResultMake:
		var val MiriValue = MiriValue{Kind: MiriVoid}
		if x.Value != nil {
			var ok bool
			val, ok = vm.evalExpr(fr, x.Value, pos)
			if !ok {
				return MiriValue{}, false
			}
		}
		tag := x.Member
		if x.Ok {
			tag = 0
		}
		return vm.newTypedResult(tag, val, x.Ty), true
	case *ir.ResultTag:
		baseV, ok := vm.evalExpr(fr, x.Base, pos)
		if !ok {
			return MiriValue{}, false
		}
		a, ok := vm.checkAllocAlive(fn.Name, pos, baseV)
		if !ok {
			return MiriValue{}, false
		}
		tv := uint64(asInt64(a.fields["tag"]))
		return MiriValue{Kind: MiriUint, Uint: tv, Ty: x.Ty}, true
	case *ir.ResultPayload:
		baseV, ok := vm.evalExpr(fr, x.Base, pos)
		if !ok {
			return MiriValue{}, false
		}
		a, ok := vm.checkAllocAlive(fn.Name, pos, baseV)
		if !ok {
			return MiriValue{}, false
		}
		return a.fields["val"], true
	case *ir.TryExpr:
		opV, ok := vm.evalExpr(fr, x.Operand, pos)
		if !ok {
			return MiriValue{}, false
		}
		a, ok := vm.checkAllocAlive(fn.Name, pos, opV)
		if !ok {
			return MiriValue{}, false
		}
		if ir.IsTypedErrorResult(x.Operand.Type()) {
			srcTag := uint32(asInt64(a.fields["tag"]))
			if srcTag != 0 {
				if x.TraceBuf != nil {
					if bv, bok := vm.evalExpr(fr, x.TraceBuf, pos); bok {
						vm.applyTraceAppend(fn.Name, pos, bv, x.TraceText)
					}
				}
				dstTag := srcTag
				if int(srcTag) < len(x.TagMap) && x.TagMap[srcTag] != 0 {
					dstTag = x.TagMap[srcTag]
				}
				cp := vm.newTypedResult(dstTag, a.fields["val"], fn.Ret)
				fr.earlyRet = &cp
				return MiriValue{}, false
			}
			return a.fields["val"], true
		}
		errV := a.fields["err"]
		if asInt64(errV) != 0 {
			if x.TraceBuf != nil {
				if bv, bok := vm.evalExpr(fr, x.TraceBuf, pos); bok {
					vm.applyTraceAppend(fn.Name, pos, bv, x.TraceText)
				}
			}
			if ir.IsTypedErrorResult(fn.Ret) && len(x.TagMap) > 1 && x.TagMap[1] != 0 {
				cp := vm.newTypedResult(x.TagMap[1], errV, fn.Ret)
				fr.earlyRet = &cp
				return MiriValue{}, false
			}
			cp := vm.newResultErr(errV, fn.Ret)
			fr.earlyRet = &cp
			return MiriValue{}, false
		}
		return a.fields["val"], true
	case *ir.Call:
		return vm.evalCall(fr, x, pos)
	}
	vm.fail(DiagMIRIUB, "unsupported_expr", fn.Name, pos, "unsupported MIR expression %T", e)
	return MiriValue{}, false
}

func (vm *miriVM) evalBinary(fnName string, pos ir.Pos, op string, ty ir.Type, l, r MiriValue) (MiriValue, bool) {
	if l.Kind == MiriFloat || r.Kind == MiriFloat {
		return vm.floatBinary(fnName, pos, op, ty, l, r)
	}
	if ty.Is128Bit() || l.Ty.Is128Bit() || r.Ty.Is128Bit() {
		return vm.evalBinary128(fnName, pos, op, ty, l, r)
	}

	lv, rv := asInt64(l), asInt64(r)
	switch op {
	case "+":
		if vm.cfg.StrictOverflow && isSignedType(ty) {
			if out, ok := checkedSignedAdd(lv, rv, ty); !ok {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed addition overflow: %d + %d", lv, rv)
				return MiriValue{}, false
			} else {
				return MiriValue{Kind: MiriInt, Int: out, Ty: ty}, true
			}
		}
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv + rv}, ty), true
	case "-":
		if vm.cfg.StrictOverflow && isSignedType(ty) {
			if out, ok := checkedSignedSub(lv, rv, ty); !ok {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed subtraction overflow: %d - %d", lv, rv)
				return MiriValue{}, false
			} else {
				return MiriValue{Kind: MiriInt, Int: out, Ty: ty}, true
			}
		}
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv - rv}, ty), true
	case "*":
		if vm.cfg.StrictOverflow && isSignedType(ty) {
			if out, ok := checkedSignedMul(lv, rv, ty); !ok {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed multiplication overflow: %d * %d", lv, rv)
				return MiriValue{}, false
			} else {
				return MiriValue{Kind: MiriInt, Int: out, Ty: ty}, true
			}
		}
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv * rv}, ty), true
	case "/":
		if rv == 0 {
			vm.fail(DiagMIRIUB, "div_zero", fnName, pos, "division by zero")
			return MiriValue{}, false
		}
		if vm.cfg.StrictOverflow && isSignedType(ty) && lv == minSigned(ty) && rv == -1 {
			vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed division overflow: %d / -1", lv)
			return MiriValue{}, false
		}
		if ty.IsUnsigned() {
			return castMiriValue(MiriValue{Kind: MiriUint, Uint: uint64(lv) / uint64(rv)}, ty), true
		}
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv / rv}, ty), true
	case "%":
		if rv == 0 {
			vm.fail(DiagMIRIUB, "div_zero", fnName, pos, "modulo by zero")
			return MiriValue{}, false
		}
		if ty.IsUnsigned() {
			return castMiriValue(MiriValue{Kind: MiriUint, Uint: uint64(lv) % uint64(rv)}, ty), true
		}
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv % rv}, ty), true
	case "<<", ">>":
		w := int64(typeBitWidth(ty))
		if rv < 0 || rv >= w {
			vm.fail(DiagMIRIUB, "shift_overflow", fnName, pos, "shift count %d out of range [0, %d)", rv, w)
			return MiriValue{}, false
		}
		if op == "<<" {
			return castMiriValue(MiriValue{Kind: MiriInt, Int: lv << uint(rv), Ty: ty}, ty), true
		}
		if !isSignedType(ty) {
			return castMiriValue(MiriValue{Kind: MiriUint, Uint: uint64(lv) >> uint(rv), Ty: ty}, ty), true
		}
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv >> uint(rv), Ty: ty}, ty), true
	case "==":
		if l.Kind == MiriStr && r.Kind == MiriStr {
			return MiriValue{Kind: MiriBool, Bool: l.Str == r.Str, Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lv == rv, Ty: ir.TyBool}, true
	case "!=":
		if l.Kind == MiriStr && r.Kind == MiriStr {
			return MiriValue{Kind: MiriBool, Bool: l.Str != r.Str, Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lv != rv, Ty: ir.TyBool}, true
	case "<":
		if l.Ty.IsUnsigned() || r.Ty.IsUnsigned() {
			return MiriValue{Kind: MiriBool, Bool: uint64(lv) < uint64(rv), Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lv < rv, Ty: ir.TyBool}, true
	case "<=":
		if l.Ty.IsUnsigned() || r.Ty.IsUnsigned() {
			return MiriValue{Kind: MiriBool, Bool: uint64(lv) <= uint64(rv), Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lv <= rv, Ty: ir.TyBool}, true
	case ">":
		if l.Ty.IsUnsigned() || r.Ty.IsUnsigned() {
			return MiriValue{Kind: MiriBool, Bool: uint64(lv) > uint64(rv), Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lv > rv, Ty: ir.TyBool}, true
	case ">=":
		if l.Ty.IsUnsigned() || r.Ty.IsUnsigned() {
			return MiriValue{Kind: MiriBool, Bool: uint64(lv) >= uint64(rv), Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lv >= rv, Ty: ir.TyBool}, true
	case "&&":
		return MiriValue{Kind: MiriBool, Bool: (l.Bool || l.Int != 0) && (r.Bool || r.Int != 0), Ty: ir.TyBool}, true
	case "||":
		return MiriValue{Kind: MiriBool, Bool: (l.Bool || l.Int != 0) || (r.Bool || r.Int != 0), Ty: ir.TyBool}, true
	case "&":
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv & rv}, ty), true
	case "|":
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv | rv}, ty), true
	case "^":
		return castMiriValue(MiriValue{Kind: MiriInt, Int: lv ^ rv}, ty), true
	}
	vm.fail(DiagMIRIUB, "unsupported_binary", fnName, pos, "unsupported binary operation %q", op)
	return MiriValue{}, false
}

func (vm *miriVM) evalCall(fr *miriFrame, c *ir.Call, pos ir.Pos) (MiriValue, bool) {
	fn := fr.fn
	// Module functions have priority over the prelude.
	callee := vm.funcs[c.FuncName]
	if callee == nil {
		// An optional fallback is evaluated only when the value is absent.
		switch c.FuncName {
		case "is_some", "opt::is_some", "is_none", "opt::is_none", "unwrap_or", "opt::unwrap_or":
			want := 1
			if c.FuncName == "unwrap_or" || c.FuncName == "opt::unwrap_or" {
				want = 2
			}
			if len(c.Args) != want {
				vm.fail(DiagMIRIUB, "unsupported_call", fn.Name, pos, "%s expects %d arguments", c.FuncName, want)
				return MiriValue{}, false
			}
			v, ok := vm.evalExpr(fr, c.Args[0], pos)
			if !ok {
				return MiriValue{}, false
			}
			a, ok := vm.checkAllocAlive(fn.Name, pos, v)
			if !ok || !vm.checkBorrowAccess(fn.Name, pos, a, v.BorrowTag, false) {
				return MiriValue{}, false
			}
			flag, ok := a.fields["has_val"]
			if !ok || flag.Kind != MiriBool {
				vm.fail(DiagMIRIUB, "unsupported_call", fn.Name, pos, "%s requires an optional", c.FuncName)
				return MiriValue{}, false
			}
			present := flag.Bool
			switch strings.TrimPrefix(c.FuncName, "opt::") {
			case "is_some":
				return MiriValue{Kind: MiriBool, Bool: present, Ty: ir.TyBool}, true
			case "is_none":
				return MiriValue{Kind: MiriBool, Bool: !present, Ty: ir.TyBool}, true
			case "unwrap_or":
				if !present {
					return vm.evalExpr(fr, c.Args[1], pos)
				}
				val := a.fields["val"]
				return val, vm.checkInitialized(fn.Name, pos, val, "optional payload")
			}
		}
	}
	args := make([]MiriValue, len(c.Args))
	for i, a := range c.Args {
		v, ok := vm.evalExpr(fr, a, pos)
		if !ok {
			return MiriValue{}, false
		}
		args[i] = v
	}

	if callee != nil {
		if len(args) != len(callee.Params) {
			vm.fail(DiagMIRIUB, "unsupported_call", fn.Name, pos, "%s expects %d arguments", c.FuncName, len(callee.Params))
			return MiriValue{}, false
		}
		return vm.callFunc(callee, args)
	}
	switch c.FuncName {
	case "some", "opt::some":
		if len(args) == 1 {
			return vm.newOptSome(args[0], c.Ty), true
		}
	case "none", "opt::none":
		if len(args) == 0 {
			return vm.newOptNone(c.Ty), true
		}
	case "str::index_of":
		if len(args) == 2 {
			return MiriValue{Kind: MiriInt, Int: int64(strings.Index(args[0].Str, args[1].Str)), Ty: c.Ty}, true
		}
	case "str::parse_i64":
		if len(args) == 1 {
			n, err := strconv.ParseInt(args[0].Str, 10, 64)
			if err != nil {
				return vm.newOptNone(c.Ty), true
			}
			return vm.newOptSome(MiriValue{Kind: MiriInt, Int: n, Ty: ir.TyI64}, c.Ty), true
		}
	case "str::as_bytes":
		if len(args) == 1 {
			return vm.byteView([]byte(args[0].Str), c.Ty), true
		}
	case "str::from_bytes":
		if len(args) == 1 {
			a, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
			if !ok {
				return MiriValue{}, false
			}
			if !vm.checkBorrowAccess(fn.Name, pos, a, args[0].BorrowTag, false) {
				return MiriValue{}, false
			}
			n := args[0].SliceLen
			if args[0].Offset < 0 || args[0].Offset+n > a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "str::from_bytes slice [%d..%d] out of bounds [0, %d)", args[0].Offset, args[0].Offset+n, a.size)
				return MiriValue{}, false
			}
			bs := make([]byte, n)
			for i := int64(0); i < n; i++ {
				if !a.initBytes[args[0].Offset+i] {
					vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "str::from_bytes read of uninitialized byte %d", args[0].Offset+i)
					return MiriValue{}, false
				}
				bs[i] = byte(a.data[args[0].Offset+i])
			}
			return MiriValue{Kind: MiriStr, Str: string(bs), Ty: ir.TyStr}, true
		}
	case "str::contains":
		if len(args) == 2 {
			return MiriValue{Kind: MiriBool, Bool: strings.Contains(args[0].Str, args[1].Str), Ty: ir.TyBool}, true
		}
	case "str::starts_with":
		if len(args) == 2 {
			return MiriValue{Kind: MiriBool, Bool: strings.HasPrefix(args[0].Str, args[1].Str), Ty: ir.TyBool}, true
		}
	case "str::ends_with":
		if len(args) == 2 {
			return MiriValue{Kind: MiriBool, Bool: strings.HasSuffix(args[0].Str, args[1].Str), Ty: ir.TyBool}, true
		}
	case "arena::alloc_bytes":
		if len(args) >= 2 {
			gen := args[0].ArenaGen
			n := asInt64(args[1])
			a := vm.newAlloc(n, gen, false) // intentionally uninitialized until written!
			return MiriValue{
				Kind:      MiriSlice,
				AllocID:   a.id,
				SliceLen:  n,
				ArenaGen:  gen,
				BorrowTag: a.borrows[0].tag,
				IsMut:     true,
				Ty:        ir.TySliceMutU8,
			}, true
		}
	case "raw::borrow_mut":
		if len(args) >= 1 {
			a, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
			if !ok {
				return MiriValue{}, false
			}
			if !vm.checkBorrowAccess(fn.Name, pos, a, args[0].BorrowTag, true) {
				return MiriValue{}, false
			}
			tag := vm.nextTag
			vm.nextTag++
			a.borrows = append(a.borrows, borrowItem{tag: tag, isMut: true, rawUnsafe: true})
			out := args[0]
			out.Kind = MiriPtr
			out.BorrowTag = tag
			out.IsMut = true
			out.RawUnsafe = true
			return out, true
		}
	case "raw::borrow_shared":
		if len(args) >= 1 {
			a, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
			if !ok {
				return MiriValue{}, false
			}
			if !vm.checkBorrowAccess(fn.Name, pos, a, args[0].BorrowTag, false) {
				return MiriValue{}, false
			}
			tag := vm.nextTag
			vm.nextTag++
			a.borrows = append(a.borrows, borrowItem{tag: tag, isMut: false, rawUnsafe: true})
			out := args[0]
			out.Kind = MiriPtr
			out.BorrowTag = tag
			out.IsMut = false
			out.RawUnsafe = true
			return out, true
		}
	case "raw::write":
		if len(args) >= 2 {
			a, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
			if !ok {
				return MiriValue{}, false
			}
			if !vm.checkBorrowAccess(fn.Name, pos, a, args[0].BorrowTag, true) {
				return MiriValue{}, false
			}
			off := args[0].Offset
			if off < 0 || off >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "raw write offset %d out of bounds [0, %d)", off, a.size)
				return MiriValue{}, false
			}
			a.data[off] = asInt64(args[1])
			a.initBytes[off] = true
			return MiriValue{Kind: MiriVoid}, true
		}
	case "raw::read":
		if len(args) >= 1 {
			a, ok := vm.checkAllocAlive(fn.Name, pos, args[0])
			if !ok {
				return MiriValue{}, false
			}
			if !vm.checkBorrowAccess(fn.Name, pos, a, args[0].BorrowTag, false) {
				return MiriValue{}, false
			}
			off := args[0].Offset
			if off < 0 || off >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, pos, "raw read offset %d out of bounds [0, %d)", off, a.size)
				return MiriValue{}, false
			}
			if !a.initBytes[off] {
				vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "raw read of uninitialized byte at offset %d", off)
				return MiriValue{}, false
			}
			return MiriValue{Kind: MiriInt, Int: a.data[off], Ty: ir.TyI64}, true
		}
	}

	if op := mathcall.Builtin(c); op != "" && len(args) > 0 {
		var b MiriValue
		if len(args) > 1 {
			b = args[1]
		}
		return vm.mathValue(fn.Name, pos, op, c.Ty, args[0], b)
	}
	vm.fail(DiagMIRIUB, "unsupported_call", fn.Name, pos, "unknown or unmodeled call %q", c.FuncName)
	return MiriValue{}, false
}

func castMiriValue(v MiriValue, dst ir.Type) MiriValue {
	if dst.IsFloat() {
		if v.Ty.Is128Bit() {
			u := asUint128(v)
			if v.Ty.IsSigned() {
				return miriFloat(u.Int128ToFloat(dst), dst)
			}
			return miriFloat(u.Uint128ToFloat(dst), dst)
		}
		return miriFloat(numericFloat(v, dst), dst)
	}
	if dst.Kind == ir.TypeBool {
		return MiriValue{Kind: MiriBool, Ty: dst, Bool: asInt64(v) != 0 || v.Hi != 0 || v.Float != 0}
	}
	if dst.Is128Bit() {
		var u ir.Uint128
		if v.Kind == MiriFloat {
			var ok bool
			if dst.IsSigned() {
				u, ok = ir.FloatToInt128(v.Float)
			} else {
				u, ok = ir.FloatToUint128(v.Float)
			}
			if !ok {
				u = ir.Uint128{}
			}
		} else {
			u = asUint128(v)
		}
		if dst.IsSigned() {
			return MiriValue{Kind: MiriInt, Int: int64(u.Lo), Uint: u.Lo, Hi: u.Hi, Ty: dst}
		}
		return MiriValue{Kind: MiriUint, Uint: u.Lo, Int: int64(u.Lo), Hi: u.Hi, Ty: dst}
	}
	if v.Kind == MiriFloat && dst.IsInteger() {
		if dst.IsUnsigned() {
			v = MiriValue{Kind: MiriUint, Uint: uint64(v.Float)}
		} else {
			v = MiriValue{Kind: MiriInt, Int: int64(v.Float)}
		}
	}
	if !dst.IsInteger() {
		v.Ty = dst
		return v
	}
	raw := uint64(asInt64(v))
	switch dst.EffectiveKind() {
	case ir.TypeI8:
		return MiriValue{Kind: MiriInt, Int: int64(int8(raw)), Ty: dst}
	case ir.TypeU8:
		return MiriValue{Kind: MiriUint, Uint: uint64(uint8(raw)), Int: int64(uint8(raw)), Ty: dst}
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		return MiriValue{Kind: MiriInt, Int: int64(int16(raw)), Ty: dst}
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		return MiriValue{Kind: MiriUint, Uint: uint64(uint16(raw)), Int: int64(uint16(raw)), Ty: dst}
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		return MiriValue{Kind: MiriInt, Int: int64(int32(raw)), Ty: dst}
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE:
		return MiriValue{Kind: MiriUint, Uint: uint64(uint32(raw)), Int: int64(uint32(raw)), Ty: dst}
	case ir.TypeU64, ir.TypeU64LE, ir.TypeU64BE, ir.TypeUsize:
		return MiriValue{Kind: MiriUint, Uint: raw, Int: int64(raw), Ty: dst}
	default:
		return MiriValue{Kind: MiriInt, Int: int64(raw), Ty: dst}
	}
}

func asUint128(v MiriValue) ir.Uint128 {
	if v.Ty.Is128Bit() {
		if v.Kind == MiriUint {
			return ir.Uint128{Lo: v.Uint, Hi: v.Hi}
		}
		return ir.Uint128{Lo: uint64(v.Int), Hi: v.Hi}
	}
	if v.Ty.IsSigned() {
		return ir.Uint128FromInt64(asInt64(v))
	}
	return ir.Uint128{Lo: uint64(asInt64(v))}
}

func (vm *miriVM) evalBinary128(fnName string, pos ir.Pos, op string, ty ir.Type, l, r MiriValue) (MiriValue, bool) {
	signed := ty.IsSigned()
	if op == "==" || op == "!=" || op == "<" || op == "<=" || op == ">" || op == ">=" {
		signed = l.Ty.IsSigned() || r.Ty.IsSigned()
		if l.Ty.IsUnsigned() || r.Ty.IsUnsigned() {
			signed = false
		}
	}
	lu, ru := asUint128(l), asUint128(r)
	mk := func(u ir.Uint128) MiriValue {
		if ty.IsSigned() {
			return MiriValue{Kind: MiriInt, Int: int64(u.Lo), Uint: u.Lo, Hi: u.Hi, Ty: ty}
		}
		return MiriValue{Kind: MiriUint, Uint: u.Lo, Int: int64(u.Lo), Hi: u.Hi, Ty: ty}
	}
	switch op {
	case "+":
		res := lu.Add(ru)
		if vm.cfg.StrictOverflow && signed && lu.IsNeg() == ru.IsNeg() && res.IsNeg() != lu.IsNeg() {
			vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed i128 addition overflow")
			return MiriValue{}, false
		}
		return mk(res), true
	case "-":
		res := lu.Sub(ru)
		if vm.cfg.StrictOverflow && signed && lu.IsNeg() != ru.IsNeg() && res.IsNeg() != lu.IsNeg() {
			vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed i128 subtraction overflow")
			return MiriValue{}, false
		}
		return mk(res), true
	case "*":
		res := lu.Mul(ru)
		if vm.cfg.StrictOverflow && signed {
			hi := lu.MulHighS(ru)
			signFill := uint64(0)
			if res.IsNeg() {
				signFill = ^uint64(0)
			}
			if hi.Lo != signFill || hi.Hi != signFill {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed i128 multiplication overflow")
				return MiriValue{}, false
			}
		}
		return mk(res), true
	case "/":
		if ru.IsZero() {
			vm.fail(DiagMIRIUB, "div_zero", fnName, pos, "division by zero")
			return MiriValue{}, false
		}
		if signed {
			q, _, _, ov := lu.DivModS(ru)
			if ov {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed i128 division overflow: MIN / -1")
				return MiriValue{}, false
			}
			return mk(q), true
		}
		q, _, _ := lu.DivModU(ru)
		return mk(q), true
	case "%":
		if ru.IsZero() {
			vm.fail(DiagMIRIUB, "div_zero", fnName, pos, "modulo by zero")
			return MiriValue{}, false
		}
		if signed {
			_, rem, _, ov := lu.DivModS(ru)
			if ov {
				return mk(ir.Uint128{}), true
			}
			return mk(rem), true
		}
		_, rem, _ := lu.DivModU(ru)
		return mk(rem), true
	case "<<", ">>":
		if ru.Hi != 0 || ru.Lo >= 128 {
			vm.fail(DiagMIRIUB, "shift_overflow", fnName, pos, "shift count out of range [0, 128)")
			return MiriValue{}, false
		}
		if op == "<<" {
			return mk(lu.Shl(uint(ru.Lo))), true
		}
		if signed {
			return mk(lu.ShrS(uint(ru.Lo))), true
		}
		return mk(lu.ShrU(uint(ru.Lo))), true
	case "&":
		return mk(lu.And(ru)), true
	case "|":
		return mk(lu.Or(ru)), true
	case "^":
		return mk(lu.Xor(ru)), true
	case "==":
		return MiriValue{Kind: MiriBool, Bool: lu.Eq(ru), Ty: ir.TyBool}, true
	case "!=":
		return MiriValue{Kind: MiriBool, Bool: !lu.Eq(ru), Ty: ir.TyBool}, true
	case "<":
		if signed {
			return MiriValue{Kind: MiriBool, Bool: lu.CmpS(ru) < 0, Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lu.CmpU(ru) < 0, Ty: ir.TyBool}, true
	case "<=":
		if signed {
			return MiriValue{Kind: MiriBool, Bool: lu.CmpS(ru) <= 0, Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lu.CmpU(ru) <= 0, Ty: ir.TyBool}, true
	case ">":
		if signed {
			return MiriValue{Kind: MiriBool, Bool: lu.CmpS(ru) > 0, Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lu.CmpU(ru) > 0, Ty: ir.TyBool}, true
	case ">=":
		if signed {
			return MiriValue{Kind: MiriBool, Bool: lu.CmpS(ru) >= 0, Ty: ir.TyBool}, true
		}
		return MiriValue{Kind: MiriBool, Bool: lu.CmpU(ru) >= 0, Ty: ir.TyBool}, true
	}
	vm.fail(DiagMIRIUB, "unsupported_binary", fnName, pos, "unsupported binary operation %q on 128-bit integer", op)
	return MiriValue{}, false
}

func asInt64(v MiriValue) int64 {
	switch v.Kind {
	case MiriInt:
		return v.Int
	case MiriUint:
		return int64(v.Uint)
	case MiriBool:
		if v.Bool {
			return 1
		}
		return 0
	case MiriEnum:
		return v.Discrim
	default:
		return v.Int
	}
}

func isSignedType(t ir.Type) bool {
	return t.IsSigned()
}

func typeBitWidth(t ir.Type) int {
	switch t.Kind {
	case ir.TypeI8, ir.TypeU8:
		return 8
	case ir.TypeI16, ir.TypeU16, ir.TypeI16LE, ir.TypeU16LE, ir.TypeI16BE, ir.TypeU16BE:
		return 16
	case ir.TypeI32, ir.TypeU32, ir.TypeI32LE, ir.TypeU32LE, ir.TypeI32BE, ir.TypeU32BE:
		return 32
	case ir.TypeI128, ir.TypeU128:
		return 128
	default:
		return 64
	}
}

func minSigned(t ir.Type) int64 {
	switch typeBitWidth(t) {
	case 8:
		return math.MinInt8
	case 16:
		return math.MinInt16
	case 32:
		return math.MinInt32
	default:
		return math.MinInt64
	}
}

func maxSigned(t ir.Type) int64 {
	switch typeBitWidth(t) {
	case 8:
		return math.MaxInt8
	case 16:
		return math.MaxInt16
	case 32:
		return math.MaxInt32
	default:
		return math.MaxInt64
	}
}

func checkedSignedAdd(a, b int64, t ir.Type) (int64, bool) {
	sum, carry := bits.Add64(uint64(a), uint64(b), 0)
	_ = carry
	s := int64(sum)
	if (b > 0 && a > maxSigned(t)-b) || (b < 0 && a < minSigned(t)-b) {
		return 0, false
	}
	return s, true
}

func checkedSignedSub(a, b int64, t ir.Type) (int64, bool) {
	if (b < 0 && a > maxSigned(t)+b) || (b > 0 && a < minSigned(t)+b) {
		return 0, false
	}
	return a - b, true
}

func checkedSignedMul(a, b int64, t ir.Type) (int64, bool) {
	if (a == -1 && b == math.MinInt64) || (b == -1 && a == math.MinInt64) {
		return 0, false
	}
	prod := a * b
	if a != 0 && prod/a != b {
		return 0, false
	}
	if prod < minSigned(t) || prod > maxSigned(t) {
		return 0, false
	}
	return prod, true
}
