package verify

import (
	"fmt"
	"math"
	"math/bits"
	"strings"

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
	Float     float64
	Bool      bool
	Str       string
	Discrim   int64
	EnumName  string
	AllocID   uint64
	Offset    int64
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
	OK         bool            `json:"ok"`
	Value      MiriValue       `json:"value"`
	Steps      int             `json:"steps"`
	Violations []MiriViolation `json:"violations,omitempty"`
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
	data      []int64 // element-addressed slots for typed slice/array/struct checks
	borrows   []borrowItem
}

type miriVM struct {
	mod       *ir.Module
	cfg       MiriConfig
	enums     map[string]map[int64]bool
	funcs     map[string]*ir.Func
	allocs    map[uint64]*miriAlloc
	nextAlloc uint64
	nextTag   uint64
	nextGen   uint64
	liveGens  map[uint64]bool
	steps     int
	viols     []MiriViolation
	halted    bool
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
		enums:     make(map[string]map[int64]bool, len(mod.Enums)),
		funcs:     make(map[string]*ir.Func, len(mod.Funcs)),
		allocs:    make(map[uint64]*miriAlloc),
		nextAlloc: 1,
		nextTag:   1,
		nextGen:   1,
		liveGens:  map[uint64]bool{0: true},
	}
	for _, ed := range mod.Enums {
		valid := make(map[int64]bool, len(ed.Variants))
		for _, v := range ed.Variants {
			valid[int64(v.Discriminant)] = true
		}
		vm.enums[ed.Name] = valid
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

	val, _ := vm.callFunc(entry, args)
	return &MiriResult{
		OK:         len(vm.viols) == 0,
		Value:      val,
		Steps:      vm.steps,
		Violations: vm.viols,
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
	locals := make(map[int]MiriValue, len(fn.Params)+len(fn.Locals))
	for i, p := range fn.Params {
		v := args[i]
		if v.Ty.Kind == ir.TypeInvalid {
			v.Ty = p.Type
		}
		locals[p.ID] = v
	}
	for _, loc := range fn.Locals {
		locals[loc.ID] = MiriValue{Kind: MiriUninit, Ty: loc.Type}
	}
	retVal, returned := vm.execBlock(fn, fn.Body, locals)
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

type miriFlow uint8

const (
	miriNext miriFlow = iota
	miriReturn
	miriBreak
	miriContinue
)

func (vm *miriVM) execBlock(fn *ir.Func, stmts []ir.Stmt, locals map[int]MiriValue) (MiriValue, miriFlow) {
	for _, s := range stmts {
		if !vm.tick(fn.Name, s.StmtPos()) {
			return MiriValue{}, miriNext
		}
		switch st := s.(type) {
		case *ir.LocalSet:
			v, ok := vm.evalExpr(fn, st.Val, locals, st.Pos)
			if !ok {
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
			locals[st.LocalID] = v

		case *ir.IndexSet:
			base, ok1 := vm.evalExpr(fn, st.Base, locals, st.Pos)
			idxV, ok2 := vm.evalExpr(fn, st.Index, locals, st.Pos)
			val, ok3 := vm.evalExpr(fn, st.Val, locals, st.Pos)
			if !ok1 || !ok2 || !ok3 {
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, idxV, "index") || !vm.checkInitialized(fn.Name, st.Pos, val, "store value") {
				return MiriValue{}, miriNext
			}
			a, ok := vm.checkAllocAlive(fn.Name, st.Pos, base)
			if !ok {
				return MiriValue{}, miriNext
			}
			if !vm.checkBorrowAccess(fn.Name, st.Pos, a, base.BorrowTag, true) {
				return MiriValue{}, miriNext
			}
			idx := asInt64(idxV)
			limit := a.size
			if base.SliceLen > 0 && base.SliceLen < limit {
				limit = base.SliceLen
			}
			absIdx := base.Offset + idx
			if idx < 0 || idx >= limit || absIdx < 0 || absIdx >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, st.Pos, "index %d out of bounds [0, %d)", idx, limit)
				return MiriValue{}, miriNext
			}
			a.data[absIdx] = asInt64(val)
			a.initBytes[absIdx] = true

		case *ir.Eval:
			if _, ok := vm.evalExpr(fn, st.Expr, locals, st.Pos); !ok {
				return MiriValue{}, miriNext
			}

		case *ir.Break:
			return MiriValue{}, miriBreak
		case *ir.Continue:
			return MiriValue{}, miriContinue
		case *ir.Return:
			if st.Val == nil {
				return MiriValue{Kind: MiriVoid}, miriReturn
			}
			v, ok := vm.evalExpr(fn, st.Val, locals, st.Pos)
			if !ok {
				return MiriValue{}, miriNext
			}
			if !vm.checkInitialized(fn.Name, st.Pos, v, "return value") {
				return MiriValue{}, miriNext
			}
			return v, miriReturn

		case *ir.If:
			c, ok := vm.evalExpr(fn, st.Cond, locals, st.Pos)
			if !ok || !vm.checkInitialized(fn.Name, st.Pos, c, "if condition") {
				return MiriValue{}, miriNext
			}
			if c.Bool || c.Int != 0 || c.Uint != 0 {
				if rv, ret := vm.execBlock(fn, st.Then, locals); ret != miriNext || vm.halted {
					return rv, ret
				}
			} else {
				if rv, ret := vm.execBlock(fn, st.Else, locals); ret != miriNext || vm.halted {
					return rv, ret
				}
			}

		case *ir.ForRange:
			loV, ok1 := vm.evalExpr(fn, st.Start, locals, st.Pos)
			hiV, ok2 := vm.evalExpr(fn, st.End, locals, st.Pos)
			if !ok1 || !ok2 {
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
					locals[st.ItemID] = MiriValue{Kind: MiriUint, Uint: i, Ty: ty}
				} else {
					locals[st.ItemID] = MiriValue{Kind: MiriInt, Int: int64(i), Ty: ty}
				}
				rv, flow := vm.execBlock(fn, st.Body, locals)
				if flow == miriReturn || vm.halted {
					return rv, flow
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
				c, ok := vm.evalExpr(fn, st.Cond, locals, st.Pos)
				if !ok || !vm.checkInitialized(fn.Name, st.Pos, c, "while condition") {
					return MiriValue{}, miriNext
				}
				if !c.Bool && c.Int == 0 && c.Uint == 0 {
					break
				}
				rv, flow := vm.execBlock(fn, st.Body, locals)
				if flow == miriReturn || vm.halted {
					return rv, flow
				}
				if flow == miriBreak {
					break
				}
			}

		case *ir.ArenaBlock:
			gen := vm.nextGen
			vm.nextGen++
			vm.liveGens[gen] = true
			locals[st.LocalID] = MiriValue{Kind: MiriUint, Uint: gen, ArenaGen: gen, Ty: ir.TyArena}
			rv, ret := vm.execBlock(fn, st.Body, locals)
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
				return rv, ret
			}

		case *ir.Switch:
			sc, ok := vm.evalExpr(fn, st.Scrutinee, locals, st.Pos)
			if !ok || !vm.checkInitialized(fn.Name, st.Pos, sc, "switch scrutinee") {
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
						if rv, ret := vm.execBlock(fn, c.Body, locals); ret != miriNext || vm.halted {
							return rv, ret
						}
						break
					}
				}
				if matched {
					break
				}
			}
			if !matched {
				if rv, ret := vm.execBlock(fn, st.Default, locals); ret != miriNext || vm.halted {
					return rv, ret
				}
			}

		case *ir.MemStore:
			addr, ok1 := vm.evalExpr(fn, st.Addr, locals, st.Pos)
			val, ok2 := vm.evalExpr(fn, st.Val, locals, st.Pos)
			if !ok1 || !ok2 {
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
			if !vm.checkBorrowAccess(fn.Name, st.Pos, a, addr.BorrowTag, true) {
				return MiriValue{}, miriNext
			}
			off := addr.Offset + int64(st.Offset)
			if off < 0 || off >= a.size {
				vm.fail(DiagMIRIUB, "oob", fn.Name, st.Pos, "memory store offset %d out of bounds [0, %d)", off, a.size)
				return MiriValue{}, miriNext
			}
			a.data[off] = asInt64(val)
			a.initBytes[off] = true

		case *ir.Defer:
			// Simple inline execution on normal fallthrough isn't modeled as unwind here; skip safely.

		default:
			vm.fail(DiagMIRIUB, "unsupported_stmt", fn.Name, s.StmtPos(), "unsupported MIR statement %T", s)
			return MiriValue{}, miriNext
		}
	}
	return MiriValue{Kind: MiriVoid}, miriNext
}

func (vm *miriVM) checkInitialized(fnName string, pos ir.Pos, v MiriValue, what string) bool {
	if v.Kind == MiriUninit {
		vm.fail(DiagMIRIUB, "uninit", fnName, pos, "read of uninitialized %s", what)
		return false
	}
	return true
}

func (vm *miriVM) evalExpr(fn *ir.Func, e ir.Expr, locals map[int]MiriValue, pos ir.Pos) (MiriValue, bool) {
	if e == nil {
		return MiriValue{Kind: MiriVoid}, true
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		if x.Ty.IsSigned() {
			return MiriValue{Kind: MiriInt, Int: int64(x.Val), Ty: x.Ty}, true
		}
		return MiriValue{Kind: MiriUint, Uint: x.Val, Ty: x.Ty}, true
	case *ir.ConstFloat:
		return MiriValue{Kind: MiriFloat, Float: x.Val, Ty: x.Ty}, true
	case *ir.ConstBool:
		return MiriValue{Kind: MiriBool, Bool: x.Val, Ty: ir.TyBool}, true
	case *ir.ConstStr:
		return MiriValue{Kind: MiriStr, Str: x.Val, Ty: ir.TyStr}, true
	case *ir.LocalGet:
		v, ok := locals[x.LocalID]
		if !ok || v.Kind == MiriUninit {
			vm.fail(DiagMIRIUB, "uninit", fn.Name, pos, "read of uninitialized local slot %d", x.LocalID)
			return MiriValue{}, false
		}
		return v, true
	case *ir.SliceMake:
		lenV, ok := vm.evalExpr(fn, x.Len, locals, pos)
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
			pV, okP := vm.evalExpr(fn, x.Ptr, locals, pos)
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
		s, ok := vm.evalExpr(fn, x.Slice, locals, pos)
		if !ok {
			return MiriValue{}, false
		}
		return MiriValue{Kind: MiriInt, Int: s.SliceLen, Ty: ir.TyUsize}, true
	case *ir.IndexGet:
		base, ok1 := vm.evalExpr(fn, x.Base, locals, pos)
		idxV, ok2 := vm.evalExpr(fn, x.Index, locals, pos)
		if !ok1 || !ok2 || !vm.checkInitialized(fn.Name, pos, idxV, "index") {
			return MiriValue{}, false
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
		if base.SliceLen > 0 && base.SliceLen < limit {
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
		return MiriValue{Kind: MiriInt, Int: a.data[absIdx], Ty: x.Ty}, true
	case *ir.Cast:
		src, ok := vm.evalExpr(fn, x.Src, locals, pos)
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
		src.Ty = x.DstTy
		return src, true
	case *ir.Unary:
		opV, ok := vm.evalExpr(fn, x.Operand, locals, pos)
		if !ok || !vm.checkInitialized(fn.Name, pos, opV, "unary operand") {
			return MiriValue{}, false
		}
		switch x.Op {
		case "-":
			v := asInt64(opV)
			if vm.cfg.StrictOverflow && isSignedType(x.Ty) && v == minSigned(x.Ty) {
				vm.fail(DiagMIRIUB, "signed_overflow", fn.Name, pos, "signed negation overflow on %d", v)
				return MiriValue{}, false
			}
			return MiriValue{Kind: MiriInt, Int: -v, Ty: x.Ty}, true
		case "!":
			return MiriValue{Kind: MiriBool, Bool: !opV.Bool && opV.Int == 0 && opV.Uint == 0, Ty: ir.TyBool}, true
		}
		return MiriValue{}, false
	case *ir.Binary:
		l, ok1 := vm.evalExpr(fn, x.Left, locals, pos)
		r, ok2 := vm.evalExpr(fn, x.Right, locals, pos)
		if !ok1 || !ok2 || !vm.checkInitialized(fn.Name, pos, l, "lhs") || !vm.checkInitialized(fn.Name, pos, r, "rhs") {
			return MiriValue{}, false
		}
		return vm.evalBinary(fn.Name, pos, x.Op, x.Ty, l, r)
	case *ir.Call:
		return vm.evalCall(fn, x, locals, pos)
	}
	vm.fail(DiagMIRIUB, "unsupported_expr", fn.Name, pos, "unsupported MIR expression %T", e)
	return MiriValue{}, false
}

func (vm *miriVM) evalBinary(fnName string, pos ir.Pos, op string, ty ir.Type, l, r MiriValue) (MiriValue, bool) {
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
		return MiriValue{Kind: MiriInt, Int: lv + rv, Ty: ty}, true
	case "-":
		if vm.cfg.StrictOverflow && isSignedType(ty) {
			if out, ok := checkedSignedSub(lv, rv, ty); !ok {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed subtraction overflow: %d - %d", lv, rv)
				return MiriValue{}, false
			} else {
				return MiriValue{Kind: MiriInt, Int: out, Ty: ty}, true
			}
		}
		return MiriValue{Kind: MiriInt, Int: lv - rv, Ty: ty}, true
	case "*":
		if vm.cfg.StrictOverflow && isSignedType(ty) {
			if out, ok := checkedSignedMul(lv, rv, ty); !ok {
				vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed multiplication overflow: %d * %d", lv, rv)
				return MiriValue{}, false
			} else {
				return MiriValue{Kind: MiriInt, Int: out, Ty: ty}, true
			}
		}
		return MiriValue{Kind: MiriInt, Int: lv * rv, Ty: ty}, true
	case "/":
		if rv == 0 {
			vm.fail(DiagMIRIUB, "div_zero", fnName, pos, "division by zero")
			return MiriValue{}, false
		}
		if vm.cfg.StrictOverflow && isSignedType(ty) && lv == minSigned(ty) && rv == -1 {
			vm.fail(DiagMIRIUB, "signed_overflow", fnName, pos, "signed division overflow: %d / -1", lv)
			return MiriValue{}, false
		}
		return MiriValue{Kind: MiriInt, Int: lv / rv, Ty: ty}, true
	case "%":
		if rv == 0 {
			vm.fail(DiagMIRIUB, "div_zero", fnName, pos, "modulo by zero")
			return MiriValue{}, false
		}
		return MiriValue{Kind: MiriInt, Int: lv % rv, Ty: ty}, true
	case "<<", ">>":
		w := int64(typeBitWidth(ty))
		if rv < 0 || rv >= w {
			vm.fail(DiagMIRIUB, "shift_overflow", fnName, pos, "shift count %d out of range [0, %d)", rv, w)
			return MiriValue{}, false
		}
		if op == "<<" {
			return MiriValue{Kind: MiriInt, Int: lv << uint(rv), Ty: ty}, true
		}
		return MiriValue{Kind: MiriInt, Int: lv >> uint(rv), Ty: ty}, true
	case "==":
		return MiriValue{Kind: MiriBool, Bool: lv == rv, Ty: ir.TyBool}, true
	case "!=":
		return MiriValue{Kind: MiriBool, Bool: lv != rv, Ty: ir.TyBool}, true
	case "<":
		return MiriValue{Kind: MiriBool, Bool: lv < rv, Ty: ir.TyBool}, true
	case "<=":
		return MiriValue{Kind: MiriBool, Bool: lv <= rv, Ty: ir.TyBool}, true
	case ">":
		return MiriValue{Kind: MiriBool, Bool: lv > rv, Ty: ir.TyBool}, true
	case ">=":
		return MiriValue{Kind: MiriBool, Bool: lv >= rv, Ty: ir.TyBool}, true
	case "&&":
		return MiriValue{Kind: MiriBool, Bool: (l.Bool || l.Int != 0) && (r.Bool || r.Int != 0), Ty: ir.TyBool}, true
	case "||":
		return MiriValue{Kind: MiriBool, Bool: (l.Bool || l.Int != 0) || (r.Bool || r.Int != 0), Ty: ir.TyBool}, true
	case "&":
		return MiriValue{Kind: MiriInt, Int: lv & rv, Ty: ty}, true
	case "|":
		return MiriValue{Kind: MiriInt, Int: lv | rv, Ty: ty}, true
	case "^":
		return MiriValue{Kind: MiriInt, Int: lv ^ rv, Ty: ty}, true
	}
	return MiriValue{Kind: MiriVoid}, true
}

func (vm *miriVM) evalCall(fn *ir.Func, c *ir.Call, locals map[int]MiriValue, pos ir.Pos) (MiriValue, bool) {
	args := make([]MiriValue, len(c.Args))
	for i, a := range c.Args {
		v, ok := vm.evalExpr(fn, a, locals, pos)
		if !ok {
			return MiriValue{}, false
		}
		args[i] = v
	}

	switch c.FuncName {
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

	if callee := vm.funcs[c.FuncName]; callee != nil && len(args) == len(callee.Params) {
		return vm.callFunc(callee, args)
	}
	vm.fail(DiagMIRIUB, "unsupported_call", fn.Name, pos, "unknown or unmodeled call %q", c.FuncName)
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
