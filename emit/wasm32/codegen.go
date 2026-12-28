package wasm32

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// WebAssembly simd128 sub-opcodes (following 0xFD prefix, ULEB128-encoded).
const (
	simdV128Load      uint64 = 0x00
	simdV128Store     uint64 = 0x0B
	simdV128Const     uint64 = 0x0C
	simdI8x16Shuffle  uint64 = 0x0D
	simdI8x16Splat    uint64 = 0x0F
	simdI32x4Splat    uint64 = 0x11
	simdF32x4Splat    uint64 = 0x13
	simdI8x16ExtractU uint64 = 0x16
	simdI8x16Replace  uint64 = 0x17
	simdI32x4Extract  uint64 = 0x1B
	simdI32x4Replace  uint64 = 0x1C
	simdF32x4Extract  uint64 = 0x1F
	simdF32x4Replace  uint64 = 0x20
	simdF32x4Eq       uint64 = 0x41
	simdF32x4Ne       uint64 = 0x42
	simdF32x4Lt       uint64 = 0x43
	simdF32x4Gt       uint64 = 0x44
	simdF32x4Le       uint64 = 0x45
	simdF32x4Ge       uint64 = 0x46
	simdV128Not       uint64 = 0x4D
	simdV128And       uint64 = 0x4E
	simdV128Or        uint64 = 0x50
	simdV128Xor       uint64 = 0x51
	simdV128AnyTrue   uint64 = 0x53
	simdI8x16Add      uint64 = 0x6E
	simdI8x16Sub      uint64 = 0x71
	simdI32x4Abs      uint64 = 0xA0
	simdI32x4Neg      uint64 = 0xA1
	simdI32x4Add      uint64 = 0xAE
	simdI32x4Sub      uint64 = 0xB1
	simdI32x4Mul      uint64 = 0xB5
	simdI32x4MinS     uint64 = 0xB6
	simdI32x4MaxS     uint64 = 0xB8
	simdF32x4Abs      uint64 = 0xE0
	simdF32x4Neg      uint64 = 0xE1
	simdF32x4Sqrt     uint64 = 0xE3
	simdF32x4Add      uint64 = 0xE4
	simdF32x4Sub      uint64 = 0xE5
	simdF32x4Mul      uint64 = 0xE6
	simdF32x4Div      uint64 = 0xE7
	simdF32x4Min      uint64 = 0xE8
	simdF32x4Max      uint64 = 0xE9
)

type moduleCtx struct {
	privateFrames  map[string]bool
	mod            *ir.Module
	structs        map[string]*ir.StructDef
	enums          map[string]*ir.EnumDef
	globalIdx      map[int]uint32
	globalTypes    map[int]ir.Type
	scalarGlobals  map[int]bool
	arenaGlobalIdx uint32
	funcIndices    map[string]uint32
	fnRetTypes     map[string]ir.Type
	fnParamTypes   map[string][]ir.Type
	dataBase       uint32
	internData     func([]byte) uint32
	wideResBase    uint32
	typedResBase   uint32
	typedResSlotSz uint32
	errSets        map[string]*ir.ErrorSetDef
	counterBase    uint32
}

func (m *moduleCtx) errorSetFor(t ir.Type) *ir.ErrorSetDef {
	if !ir.IsTypedErrorResult(t) {
		return nil
	}
	if m.errSets == nil {
		m.errSets = make(map[string]*ir.ErrorSetDef, len(m.mod.ErrorSets))
		for _, es := range m.mod.ErrorSets {
			m.errSets[es.Name] = es
		}
	}
	return m.errSets[t.ErrType.Name]
}

func (m *moduleCtx) ensureTypedResultSlab(minSlot uint32) (base, slotSz uint32) {
	if m.typedResBase != 0 && m.typedResSlotSz >= minSlot {
		return m.typedResBase, m.typedResSlotSz
	}
	slotSz = ir.AlignUp(minSlot, 16)
	if slotSz < 64 {
		slotSz = 64
	}
	// Layout: [0..4]="KDTR", [4..8]=ring cursor, [16..16+32*slotSz]=32 aligned slots.
	buf := make([]byte, 16+32*slotSz)
	copy(buf[:4], "KDTR")
	m.typedResBase = m.internData(buf)
	m.typedResSlotSz = slotSz
	return m.typedResBase, m.typedResSlotSz
}

func (m *moduleCtx) ensureCounterSlab() uint32 {
	if m.counterBase != 0 {
		return m.counterBase
	}
	n := 0
	if m.mod.CounterTable != nil {
		n = len(m.mod.CounterTable.Sites)
	}
	// Unique 8-byte sentinel prevents internData from merging with any other literal.
	// Layout (8-byte aligned inside buffer): [0..8]="KDCNTR\x00\x00", [8..16]=overflow u64, [16..16+8*n]=counters.
	buf := make([]byte, 7+16+n*8)
	copy(buf[:6], "KDCNTR")
	m.counterBase = m.internData(buf)
	return m.counterBase
}

func (m *moduleCtx) ensureWideResultSlab() uint32 {
	if m.wideResBase != 0 {
		return m.wideResBase
	}
	// Unique 4-byte sentinel prevents internData from merging with any other literal.
	// Layout: [0..4]="KDRW", [4..8]=ring cursor, [16..1048]=64 x 16-byte aligned slots {i64 val, i32 err, i32 pad}.
	buf := make([]byte, 1048)
	copy(buf[:4], "KDRW")
	m.wideResBase = m.internData(buf)
	return m.wideResBase
}

func isWideResultOk(okTy ir.Type, enums map[string]*ir.EnumDef) bool {
	if okTy.Kind == ir.TypeVoid || okTy.Kind == ir.TypeInvalid {
		return false
	}
	vt, err := wasmValType(okTy, enums)
	return err == nil && (vt == valI64 || vt == valF64)
}

func isWideResultType(t ir.Type, enums map[string]*ir.EnumDef) bool {
	return t.Kind == ir.TypeResult && t.Elem != nil && isWideResultOk(*t.Elem, enums)
}

type labelKind uint8

const (
	lblOther labelKind = iota
	lblLoopBreak
	lblLoopCont
	lblSwitchExit
)

type scopeFrame struct {
	loop          bool
	defers        []*ir.Defer
	hasSavedArena bool
	savedArenaLoc uint32
	hasRfork      bool
}

type fnCompiler struct {
	returnSlot    *uint32
	mctx          *moduleCtx
	fn            *ir.Func
	extraLocals   []byte
	floatTemp     [2][3]uint32
	code          bytes.Buffer
	labels        []labelKind
	scopes        []scopeFrame
	arenasUsed    []string
	fnSavedSP     uint32
	hasFnArena    bool
	addrTakenSlot map[int]uint32
	valueSlots    map[int]uint32
	operandSlots  map[*ir.Unary]uint32
}

// A private call tree cannot allocate in a caller's explicit arena or
// hand memory to a foreign function. Propagate those exclusions to all
// callers before reclaiming a copied return value. Cycles without such
// calls are safe to reclaim too.
func privateFrames(mod *ir.Module) map[string]bool {
	private := make(map[string]bool, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		private[fn.Name] = true
	}
	callers := make(map[string][]string)
	var work []string
	for _, fn := range mod.Funcs {
		for _, name := range fn.DirectCallees() {
			if !private[name] {
				work = append(work, fn.Name)
				break
			}
			callers[name] = append(callers[name], fn.Name)
		}
	}
	for len(work) > 0 {
		name := work[len(work)-1]
		work = work[:len(work)-1]
		if private[name] {
			delete(private, name)
			work = append(work, callers[name]...)
		}
	}
	return private
}

func compileFuncBody(mctx *moduleCtx, fn *ir.Func, slots frameSlots) ([]byte, []string, error) {
	c := &fnCompiler{
		mctx: mctx,
		fn:   fn,
	}

	addrTaken, copies, operands := slots.addrTaken, slots.copies, slots.operands
	needArena := len(addrTaken)+len(copies)+len(operands) > 0 || usesImplicitStackAlloc(fn.Body, mctx.enums)

	// Check if function allocates stack StructLit / ArrayLit / payload MakeEnum or spills
	// address-taken scalar locals outside an explicit ArenaBlock; if so (and the function
	// does not return an arena-allocated aggregate pointer), save/restore $__kd_arena_sp!
	if !returnsArenaAggregate(fn.Ret, mctx.enums) && needArena {
		c.hasFnArena = true
		c.fnSavedSP = c.allocTemp(valI32)
		c.emitGlobalGet(mctx.arenaGlobalIdx)
		c.emitLocalSet(c.fnSavedSP)
	}

	// A return value must survive any writes performed by cleanup and
	// any inner arena restored at the return. Allocate once per call.
	if valueInMemory(fn.Ret, mctx.enums) && (ir.HasDefer(fn.Body) || ir.HasResources(fn.Body)) {
		sz, _, ok := ir.TypeSizeAlign(fn.Ret, 4, mctx.structs, mctx.enums)
		if !ok {
			return nil, nil, fmt.Errorf("cannot size return value of type %s", fn.Ret)
		}
		slot := c.emitArenaBumpConst(sz)
		c.returnSlot = &slot
	}
	if len(addrTaken) > 0 {
		ids := make([]int, 0, len(addrTaken))
		for id := range addrTaken {
			ids = append(ids, id)
		}
		sort.Ints(ids)
		c.addrTakenSlot = make(map[int]uint32, len(ids))
		for _, id := range ids {
			slotLoc := c.emitArenaBumpConst(16)
			c.addrTakenSlot[id] = slotLoc
			loc := fn.LocalByID(id)
			if loc.IsParam {
				if err := c.emitStoreScalarToSlot(slotLoc, loc.Type, func() error {
					c.emitLocalGet(uint32(id))
					return nil
				}); err != nil {
					return nil, nil, err
				}
			}
		}
	}

	// Reserve once per invocation. A repeated assignment in a loop must not
	// grow the stack or replace an existing borrow of the destination.
	if len(copies) > 0 {
		c.valueSlots = make(map[int]uint32, len(copies))
		for _, id := range copies {
			l := fn.LocalByID(id)
			sz, _, ok := ir.TypeSizeAlign(l.Type, 4, mctx.structs, mctx.enums)
			if !ok {
				return nil, nil, fmt.Errorf("cannot size local %s of type %s", l.Name, l.Type)
			}
			slot := c.emitArenaBumpConst(sz)
			c.valueSlots[id] = slot
			if l.IsParam {
				if err := c.emitTypedStore(l.Type.Kind, &rawLocalAddrExpr{localID: slot}, 0, &ir.LocalGet{LocalID: id, Ty: l.Type}); err != nil {
					return nil, nil, err
				}
			}
			c.emitLocalGet(slot)
			c.emitLocalSet(uint32(id))
		}
	}
	if len(operands) > 0 {
		c.operandSlots = make(map[*ir.Unary]uint32, len(operands))
		for _, op := range operands {
			c.operandSlots[op] = c.emitArenaBumpConst(16)
		}
	}
	c.pushScope(false, 0)
	for _, st := range fn.Body {
		if err := c.emitStmt(st); err != nil {
			return nil, nil, err
		}
	}
	if err := c.popScopeEmitCleanup(); err != nil {
		return nil, nil, err
	}
	if c.hasFnArena {
		c.emitLocalGet(c.fnSavedSP)
		c.emitGlobalSet(mctx.arenaGlobalIdx)
	}

	if fn.Ret.Kind == ir.TypeResult && (fn.Ret.Elem == nil || fn.Ret.Elem.Kind == ir.TypeVoid) {
		c.emitI64Const(0) // Ok(void) on implicit fallthrough
	} else if fn.Ret.Kind != ir.TypeVoid {
		c.code.WriteByte(0x00) // unreachable after explicit returns
	}
	c.code.WriteByte(0x0B) // end function

	// Run-length encode non-parameter locals.
	var allLocals []byte
	for _, loc := range fn.Locals {
		vt, err := wasmValType(loc.Type, mctx.enums)
		if err != nil {
			return nil, nil, err
		}
		allLocals = append(allLocals, vt)
	}
	allLocals = append(allLocals, c.extraLocals...)

	type localRun struct {
		count uint32
		vt    byte
	}
	var runs []localRun
	for _, vt := range allLocals {
		if len(runs) > 0 && runs[len(runs)-1].vt == vt {
			runs[len(runs)-1].count++
		} else {
			runs = append(runs, localRun{count: 1, vt: vt})
		}
	}

	var body bytes.Buffer
	writeULEB(&body, uint64(len(runs)))
	for _, r := range runs {
		writeULEB(&body, uint64(r.count))
		body.WriteByte(r.vt)
	}
	body.Write(c.code.Bytes())
	return body.Bytes(), c.arenasUsed, nil
}

func (c *fnCompiler) allocTemp(vt byte) uint32 {
	idx := uint32(len(c.fn.Params) + len(c.fn.Locals) + len(c.extraLocals))
	c.extraLocals = append(c.extraLocals, vt)
	return idx
}

func (c *fnCompiler) pushLabel(k labelKind) int {
	idx := len(c.labels)
	c.labels = append(c.labels, k)
	return idx
}

func (c *fnCompiler) popLabel() {
	c.labels = c.labels[:len(c.labels)-1]
}

func (c *fnCompiler) depthTo(stackIdx int) uint32 {
	return uint32(len(c.labels) - 1 - stackIdx)
}

func (c *fnCompiler) nearestLabel(k labelKind) uint32 {
	for i := len(c.labels) - 1; i >= 0; i-- {
		if c.labels[i] == k {
			return c.depthTo(i)
		}
	}
	return 0
}

func (c *fnCompiler) pushScope(hasArena bool, savedLoc uint32) {
	c.scopes = append(c.scopes, scopeFrame{
		hasSavedArena: hasArena,
		savedArenaLoc: savedLoc,
	})
}

func (c *fnCompiler) popScopeEmitCleanup() error {
	top := c.scopes[len(c.scopes)-1]
	c.scopes = c.scopes[:len(c.scopes)-1]
	return c.emitScopeCleanup(top)
}

func (c *fnCompiler) emitLoopCleanup() error {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		scope := c.scopes[i]
		if err := c.emitScopeCleanup(scope); err != nil {
			return err
		}
		if scope.loop {
			return nil
		}
	}
	return fmt.Errorf("loop exit outside loop")
}

func (c *fnCompiler) emitScopeCleanup(top scopeFrame) error {
	for i := len(top.defers) - 1; i >= 0; i-- {
		if top.defers[i].ErrOnly {
			continue
		}
		if err := c.emitDeferredBody(top.defers[i].Body); err != nil {
			return err
		}
	}
	if top.hasSavedArena {
		c.emitLocalGet(top.savedArenaLoc)
		c.emitGlobalSet(c.mctx.arenaGlobalIdx)
	}
	if top.hasRfork {
		if fidx, ok := c.mctx.funcIndices["__p9_rfork_exit"]; ok {
			c.code.WriteByte(0x10)
			writeULEB(&c.code, uint64(fidx))
		}
	}
	return nil
}

// A deferred block has its own registrations. Do not re-enter the cleanup
// currently being emitted when compiling a nested exit.
func (c *fnCompiler) emitDeferredBody(body []ir.Stmt) error {
	outer := c.scopes
	c.scopes = nil
	defer func() { c.scopes = outer }()
	c.pushScope(false, 0)
	for _, st := range body {
		if err := c.emitStmt(st); err != nil {
			return err
		}
	}
	return c.popScopeEmitCleanup()
}

// emitAllReturnCleanup runs all active defers (LIFO), exits active rfork scopes, and restores the outermost arena pointer before return.
func (c *fnCompiler) emitAllReturnCleanup(failed bool, result *uint32) error {
	var earliestArena *uint32
	for i := len(c.scopes) - 1; i >= 0; i-- {
		sc := c.scopes[i]
		for j := len(sc.defers) - 1; j >= 0; j-- {
			d := sc.defers[j]
			if d.ErrOnly && !failed {
				if result == nil {
					continue
				}
				c.emitLocalGet(*result)
				c.code.WriteByte(0xA7) // packed error or wide result pointer
				if isWideResultType(c.fn.Ret, c.mctx.enums) {
					c.code.Write([]byte{0x28, 0x02, 0x08})
				}
				c.code.Write([]byte{0x04, valVoid})
				c.pushLabel(lblOther)
			}
			if err := c.emitDeferredBody(d.Body); err != nil {
				return err
			}
			if d.ErrOnly && !failed {
				c.popLabel()
				c.code.WriteByte(0x0B)
			}
		}
		if sc.hasRfork {
			if fidx, ok := c.mctx.funcIndices["__p9_rfork_exit"]; ok {
				c.code.WriteByte(0x10)
				writeULEB(&c.code, uint64(fidx))
			}
		}
		if sc.hasSavedArena {
			loc := sc.savedArenaLoc
			earliestArena = &loc
		}
	}
	if c.hasFnArena {
		c.emitLocalGet(c.fnSavedSP)
		c.emitGlobalSet(c.mctx.arenaGlobalIdx)
	} else if earliestArena != nil {
		c.emitLocalGet(*earliestArena)
		c.emitGlobalSet(c.mctx.arenaGlobalIdx)
	}
	return nil
}

func (c *fnCompiler) emitSIMD(op uint64) {
	c.code.WriteByte(0xFD)
	writeULEB(&c.code, op)
}

func (c *fnCompiler) emitLocalGet(id uint32) {
	c.code.WriteByte(0x20)
	writeULEB(&c.code, uint64(id))
}

func (c *fnCompiler) emitLocalSet(id uint32) {
	c.code.WriteByte(0x21)
	writeULEB(&c.code, uint64(id))
}

func (c *fnCompiler) emitLocalTee(id uint32) {
	c.code.WriteByte(0x22)
	writeULEB(&c.code, uint64(id))
}

func (c *fnCompiler) emitGlobalGet(id uint32) {
	c.code.WriteByte(0x23)
	writeULEB(&c.code, uint64(id))
}

func (c *fnCompiler) emitGlobalSet(id uint32) {
	c.code.WriteByte(0x24)
	writeULEB(&c.code, uint64(id))
}

func (c *fnCompiler) emitI32Const(v int32) {
	c.code.WriteByte(0x41)
	writeSLEB(&c.code, int64(v))
}

func (c *fnCompiler) emitI64Const(v int64) {
	c.code.WriteByte(0x42)
	writeSLEB(&c.code, v)
}

// emitArenaBump allocates sizeExpr bytes (16-byte aligned) from $__kd_arena_sp and leaves base ptr (i32) on stack.
func (c *fnCompiler) emitArenaBumpConst(byteSize uint32) uint32 {
	aligned := ir.AlignUp(byteSize, 16)
	ptrLoc := c.allocTemp(valI32)
	// ptr = (arena_sp + 15) & ~15
	c.emitGlobalGet(c.mctx.arenaGlobalIdx)
	c.emitI32Const(15)
	c.code.WriteByte(0x6A) // i32.add
	c.emitI32Const(-16)
	c.code.WriteByte(0x71) // i32.and
	c.emitLocalTee(ptrLoc)
	c.emitI32Const(int32(aligned))
	c.code.WriteByte(0x6A) // i32.add
	c.emitGlobalSet(c.mctx.arenaGlobalIdx)
	return ptrLoc
}

func (c *fnCompiler) emitArenaBumpDynamic(sizeExpr ir.Expr) (uint32, error) {
	ptrLoc := c.allocTemp(valI32)
	szLoc := c.allocTemp(valI32)
	if err := c.emitExpr(sizeExpr); err != nil {
		return 0, err
	}
	if sizeExpr.Type().Is64Bit() {
		c.code.WriteByte(0xA7) // i32.wrap_i64
	}
	c.emitI32Const(15)
	c.code.WriteByte(0x6A)
	c.emitI32Const(-16)
	c.code.WriteByte(0x71)
	c.emitLocalSet(szLoc)

	c.emitGlobalGet(c.mctx.arenaGlobalIdx)
	c.emitI32Const(15)
	c.code.WriteByte(0x6A)
	c.emitI32Const(-16)
	c.code.WriteByte(0x71)
	c.emitLocalTee(ptrLoc)
	c.emitLocalGet(szLoc)
	c.code.WriteByte(0x6A)
	c.emitGlobalSet(c.mctx.arenaGlobalIdx)
	return ptrLoc, nil
}

func (c *fnCompiler) emitStmt(st ir.Stmt) error {
	switch s := st.(type) {
	case *ir.LocalSet:
		dstTy := c.fn.LocalByID(s.LocalID).Type
		if slot, ok := c.valueSlots[s.LocalID]; ok {
			if _, zero := s.Val.(*ir.ConstNull); zero {
				sz, _, _ := ir.TypeSizeAlign(dstTy, 4, c.mctx.structs, c.mctx.enums)
				c.emitLocalGet(slot)
				c.emitI32Const(0)
				c.emitI32Const(int32(sz))
				c.code.Write([]byte{0xfc, 0x0b, 0x00}) // memory.fill
				return nil
			}
			return c.emitTypedStore(dstTy.Kind, &rawLocalAddrExpr{localID: slot}, 0, s.Val)
		}
		if slotLoc, spilled := c.addrTakenSlot[s.LocalID]; spilled {
			if err := c.emitStoreScalarToSlot(slotLoc, dstTy, func() error {
				return c.emitExprCoerced(s.Val, dstTy)
			}); err != nil {
				return err
			}
			return nil
		}
		if err := c.emitExprCoerced(s.Val, dstTy); err != nil {
			return err
		}
		c.emitLocalSet(uint32(s.LocalID))
	case *ir.GlobalSet:
		gidx, ok := c.mctx.globalIdx[s.GlobalID]
		if !ok {
			return fmt.Errorf("unresolved global ID %d", s.GlobalID)
		}
		t := c.mctx.globalTypes[s.GlobalID]
		if c.mctx.scalarGlobals[s.GlobalID] {
			return c.emitTypedStore(t.Kind, rawGlobalAddrExpr(gidx), 0, s.Val)
		}
		if valueInMemory(t, c.mctx.enums) {
			// Keep the destination address stable across assignments.
			addr := &ir.GlobalGet{GlobalID: s.GlobalID, Ty: t}
			return c.emitTypedStore(t.Kind, addr, 0, s.Val)
		}
		if err := c.emitExprCoerced(s.Val, t); err != nil {
			return err
		}
		c.emitGlobalSet(gidx)
	case *ir.SimdStore:
		return c.emitSimdStore(s)
	case *ir.MemStore:
		return c.emitTypedStore(s.Kind, s.Addr, s.Offset, s.Val)
	case *ir.FieldSet:
		return c.emitFieldSet(s)
	case *ir.IndexSet:
		return c.emitIndexSet(s)
	case *ir.MemCopy:
		if err := c.emitExprAsI32(s.Dst); err != nil {
			return err
		}
		if err := c.emitExprAsI32(s.Src); err != nil {
			return err
		}
		if err := c.emitExprAsI32(s.Len); err != nil {
			return err
		}
		c.code.Write([]byte{0xFC, 0x0A, 0x00, 0x00}) // memory.copy 0 0
	case *ir.MemZero:
		if err := c.emitExprAsI32(s.Dst); err != nil {
			return err
		}
		c.emitI32Const(0)
		if err := c.emitExprAsI32(s.Len); err != nil {
			return err
		}
		c.code.Write([]byte{0xFC, 0x0B, 0x00}) // memory.fill 0
	case *ir.If:
		if err := c.emitExprAsBoolI32(s.Cond); err != nil {
			return err
		}
		c.code.Write([]byte{0x04, valVoid})
		c.pushLabel(lblOther)
		c.pushScope(false, 0)
		for _, ts := range s.Then {
			if err := c.emitStmt(ts); err != nil {
				return err
			}
		}
		if err := c.popScopeEmitCleanup(); err != nil {
			return err
		}
		if len(s.Else) > 0 {
			c.code.WriteByte(0x05) // else
			c.pushScope(false, 0)
			for _, es := range s.Else {
				if err := c.emitStmt(es); err != nil {
					return err
				}
			}
			if err := c.popScopeEmitCleanup(); err != nil {
				return err
			}
		}
		c.popLabel()
		c.code.WriteByte(0x0B)
	case *ir.While:
		c.code.Write([]byte{0x02, valVoid}) // outer break block
		bIdx := c.pushLabel(lblLoopBreak)
		c.code.Write([]byte{0x03, valVoid}) // inner loop
		cIdx := c.pushLabel(lblLoopCont)

		if err := c.emitExprAsBoolI32(s.Cond); err != nil {
			return err
		}
		c.code.WriteByte(0x45) // i32.eqz
		c.code.WriteByte(0x0D) // br_if break
		writeULEB(&c.code, uint64(c.depthTo(bIdx)))

		c.scopes = append(c.scopes, scopeFrame{loop: true})
		for _, bs := range s.Body {
			if err := c.emitStmt(bs); err != nil {
				return err
			}
		}
		if err := c.popScopeEmitCleanup(); err != nil {
			return err
		}
		c.code.WriteByte(0x0C) // br loop
		writeULEB(&c.code, uint64(c.depthTo(cIdx)))

		c.popLabel()
		c.code.WriteByte(0x0B)
		c.popLabel()
		c.code.WriteByte(0x0B)
	case *ir.ForRange:
		return c.emitForRange(s)
	case *ir.Switch:
		return c.emitSwitch(s)
	case *ir.Break:
		if err := c.emitLoopCleanup(); err != nil {
			return err
		}
		c.code.WriteByte(0x0C)
		writeULEB(&c.code, uint64(c.nearestLabel(lblLoopBreak)))
	case *ir.Continue:
		if err := c.emitLoopCleanup(); err != nil {
			return err
		}
		c.code.WriteByte(0x0C)
		writeULEB(&c.code, uint64(c.nearestLabel(lblLoopCont)))
	case *ir.TraceAppend:
		return c.emitTraceAppend(s.Buffer, s.Text)
	case *ir.Defer:
		sc := &c.scopes[len(c.scopes)-1]
		sc.defers = append(sc.defers, s)
	case *ir.ArenaBlock:
		savedLoc := c.allocTemp(valI32)
		c.emitGlobalGet(c.mctx.arenaGlobalIdx)
		c.emitLocalSet(savedLoc)
		if s.LocalID >= 0 {
			c.emitLocalGet(savedLoc)
			c.emitLocalSet(uint32(s.LocalID))
		}
		if s.Name != "" {
			c.arenasUsed = append(c.arenasUsed, s.Name)
		}
		c.pushScope(true, savedLoc)
		for _, bs := range s.Body {
			if err := c.emitStmt(bs); err != nil {
				return err
			}
		}
		return c.popScopeEmitCleanup()
	case *ir.RforkBlock:
		if s.Flags != nil {
			if err := c.emitExprAsI32(s.Flags); err != nil {
				return err
			}
		} else {
			c.emitI32Const(0)
		}
		if fidx, ok := c.mctx.funcIndices["__p9_rfork_enter"]; ok {
			c.code.WriteByte(0x10)
			writeULEB(&c.code, uint64(fidx))
			c.code.WriteByte(0x1A) // drop i32 result
		} else {
			c.code.WriteByte(0x1A)
		}
		c.scopes = append(c.scopes, scopeFrame{hasRfork: true})
		for _, bs := range s.Body {
			if err := c.emitStmt(bs); err != nil {
				return err
			}
		}
		return c.popScopeEmitCleanup()
	case *ir.MountStmt:
		return c.emitP9MountBind("__p9_mount", s.Source, s.Target, s.Flags)
	case *ir.BindStmt:
		return c.emitP9MountBind("__p9_bind", s.Source, s.Target, s.Flags)
	case *ir.Return:
		if s.Val == nil {
			if err := c.emitAllReturnCleanup(false, nil); err != nil {
				return err
			}
			if c.fn.Ret.Kind == ir.TypeResult {
				if isWideResultType(c.fn.Ret, c.mctx.enums) {
					slotLoc := c.allocTemp(valI32)
					c.emitAllocWideResultSlot(slotLoc)
					c.emitLocalGet(slotLoc)
					c.emitI64Const(0)
					c.code.Write([]byte{0x37, 0x03, 0x00}) // i64.store offset=0
					c.emitLocalGet(slotLoc)
					c.emitI32Const(0)
					c.code.Write([]byte{0x36, 0x02, 0x08}) // i32.store offset=8
					c.emitLocalGet(slotLoc)
					c.code.WriteByte(0xAD) // i64.extend_i32_u
				} else {
					c.emitI64Const(0) // Ok(void) => err=0, val=0
				}
			}
			c.code.WriteByte(0x0F)
			return nil
		}
		// Evaluate return value BEFORE running defers/arena restore so return expressions can read local arena data!
		vt, err := wasmValType(c.fn.Ret, c.mctx.enums)
		if err != nil {
			return err
		}
		retTmp := c.allocTemp(vt)
		if c.returnSlot != nil {
			if err := c.emitTypedStore(c.fn.Ret.Kind, &rawLocalAddrExpr{localID: *c.returnSlot}, 0, s.Val); err != nil {
				return err
			}
			c.emitLocalGet(*c.returnSlot)
		} else if err := c.emitExprCoerced(s.Val, c.fn.Ret); err != nil {
			return err
		}
		c.emitLocalSet(retTmp)
		var result *uint32
		if s.Val.Type().Kind == ir.TypeResult {
			result = &retTmp
		}
		if err := c.emitAllReturnCleanup(false, result); err != nil {
			return err
		}
		c.emitLocalGet(retTmp)
		c.code.WriteByte(0x0F)
	case *ir.Fail:
		if ir.IsTypedErrorResult(c.fn.Ret) && s.Val != nil && ir.IsTypedErrorResult(s.Val.Type()) {
			errTmp := c.allocTemp(valI64)
			if err := c.emitExpr(s.Val); err != nil {
				return err
			}
			c.emitLocalSet(errTmp)
			if err := c.emitAllReturnCleanup(true, nil); err != nil {
				return err
			}
			c.emitLocalGet(errTmp)
			c.code.WriteByte(0x0F)
			return nil
		}
		if isWideResultType(c.fn.Ret, c.mctx.enums) {
			errI32 := c.allocTemp(valI32)
			slotLoc := c.allocTemp(valI32)
			if err := c.emitExprAsI32(s.Val); err != nil {
				return err
			}
			c.emitLocalSet(errI32)
			c.emitBoxWideResultErr(errI32, slotLoc)
			errTmp := c.allocTemp(valI64)
			c.emitLocalSet(errTmp)
			if err := c.emitAllReturnCleanup(true, nil); err != nil {
				return err
			}
			c.emitLocalGet(errTmp)
			c.code.WriteByte(0x0F)
			return nil
		}
		errTmp := c.allocTemp(valI64)
		if err := c.emitExprAsI32(s.Val); err != nil {
			return err
		}
		c.code.WriteByte(0xAD) // i64.extend_i32_u (low 32 bits = non-zero err)
		c.emitLocalSet(errTmp)
		if err := c.emitAllReturnCleanup(true, nil); err != nil {
			return err
		}
		c.emitLocalGet(errTmp)
		c.code.WriteByte(0x0F)
	case *ir.CapRevoke:
		idx, ok := c.mctx.funcIndices["kd_grant_revoke"]
		if !ok {
			return fmt.Errorf("wasm32: missing kd_grant_revoke import")
		}
		gLoc := c.allocTemp(valI64)
		if err := c.emitGrantExpr(s.Grant); err != nil {
			return err
		}
		c.emitLocalSet(gLoc)
		c.emitLocalGet(gLoc)
		c.code.WriteByte(0xA7)
		c.emitLocalGet(gLoc)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(idx))
	case *ir.CapClunk:
		idx, ok := c.mctx.funcIndices["kd_grant_clunk"]
		if !ok {
			return fmt.Errorf("wasm32: missing kd_grant_clunk import")
		}
		gLoc := c.allocTemp(valI64)
		if err := c.emitGrantExpr(s.Grant); err != nil {
			return err
		}
		c.emitLocalSet(gLoc)
		c.emitLocalGet(gLoc)
		c.code.WriteByte(0xA7)
		c.emitLocalGet(gLoc)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(idx))
	case *ir.CounterAdd:
		if c.mctx.mod.CounterTable != nil && len(c.mctx.mod.CounterTable.Sites) > 0 {
			// Reserved interned linear-memory counter slab: [8..16]=overflow u64, [16+id*8]=counter u64.
			slabBase := (c.mctx.ensureCounterSlab() + 7) &^ 7
			ovfOff := slabBase + 8
			off := slabBase + 16 + s.CounterID*8
			addr := c.allocTemp(valI32)
			cur := c.allocTemp(valI64)
			c.emitI32Const(int32(off))
			c.emitLocalSet(addr)
			c.emitLocalGet(addr)
			c.code.Write([]byte{0x29, 0x03, 0x00}) // i64.load align=8 offset=0
			c.emitLocalSet(cur)
			// Saturating add: if delta > (UINT64_MAX - cur) store UINT64_MAX and set overflow flag, else cur+delta.
			c.emitI64Const(int64(s.Delta))
			c.emitI64Const(-1)
			c.emitLocalGet(cur)
			c.code.WriteByte(0x7D) // i64.sub
			c.code.WriteByte(0x55) // i64.gt_u
			c.code.Write([]byte{0x04, valI64})
			c.emitI32Const(int32(ovfOff))
			c.emitI64Const(1)
			c.code.Write([]byte{0x37, 0x03, 0x00}) // i64.store align=8 offset=0
			c.emitI64Const(-1)
			c.code.WriteByte(0x05)
			c.emitLocalGet(cur)
			c.emitI64Const(int64(s.Delta))
			c.code.WriteByte(0x7C) // i64.add
			c.code.WriteByte(0x0B)
			sum := c.allocTemp(valI64)
			c.emitLocalSet(sum)
			c.emitLocalGet(addr)
			c.emitLocalGet(sum)
			c.code.Write([]byte{0x37, 0x03, 0x00}) // i64.store align=8 offset=0
		}
	case *ir.Eval:
		if err := c.emitExpr(s.Expr); err != nil {
			return err
		}
		if s.Expr.Type().Kind != ir.TypeVoid {
			c.code.WriteByte(0x1A) // drop
		}
	default:
		return fmt.Errorf("unsupported MIR statement %T on wasm32", st)
	}
	return nil
}

func (c *fnCompiler) emitAllocWideResultSlot(slotLoc uint32) {
	base := c.mctx.ensureWideResultSlab()
	ringBase := (base + 23) &^ 7
	curTmp := c.allocTemp(valI32)
	c.emitI32Const(int32(base))
	c.code.Write([]byte{0x28, 0x02, 0x04}) // i32.load offset=4
	c.emitLocalTee(curTmp)
	c.emitI32Const(1008) // 64*16 - 16
	c.code.WriteByte(0x71)
	c.emitI32Const(int32(ringBase))
	c.code.WriteByte(0x6A)
	c.emitLocalSet(slotLoc)
	c.emitI32Const(int32(base))
	c.emitLocalGet(curTmp)
	c.emitI32Const(16)
	c.code.WriteByte(0x6A)
	c.emitI32Const(1008)
	c.code.WriteByte(0x71)
	c.code.Write([]byte{0x36, 0x02, 0x04}) // i32.store offset=4
}

func (c *fnCompiler) emitBoxWideResultErr(errI32, slotLoc uint32) {
	c.emitAllocWideResultSlot(slotLoc)
	c.emitLocalGet(slotLoc)
	c.emitI64Const(0)
	c.code.Write([]byte{0x37, 0x03, 0x00}) // i64.store offset=0
	c.emitLocalGet(slotLoc)
	c.emitLocalGet(errI32)
	c.code.Write([]byte{0x36, 0x02, 0x08}) // i32.store offset=8
	c.emitLocalGet(slotLoc)
	c.code.WriteByte(0xAD) // i64.extend_i32_u
}

func (c *fnCompiler) emitPackWideResultOk(val ir.Expr, okTy ir.Type, coerced bool) error {
	vt, err := wasmValType(okTy, c.mctx.enums)
	if err != nil {
		return err
	}
	valTmp := c.allocTemp(vt)
	if coerced {
		if err := c.emitExprCoerced(val, okTy); err != nil {
			return err
		}
	} else {
		if err := c.emitExpr(val); err != nil {
			return err
		}
	}
	c.emitLocalSet(valTmp)
	slotLoc := c.allocTemp(valI32)
	c.emitAllocWideResultSlot(slotLoc)
	c.emitLocalGet(slotLoc)
	c.emitLocalGet(valTmp)
	if vt == valF64 {
		c.code.Write([]byte{0x39, 0x03, 0x00}) // f64.store offset=0
	} else {
		c.code.Write([]byte{0x37, 0x03, 0x00}) // i64.store offset=0
	}
	c.emitLocalGet(slotLoc)
	c.emitI32Const(0)
	c.code.Write([]byte{0x36, 0x02, 0x08}) // i32.store offset=8
	c.emitLocalGet(slotLoc)
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	return nil
}

func (c *fnCompiler) emitPackResultOk(val ir.Expr) error {
	if val.Type().Kind == ir.TypeVoid {
		if err := c.emitExpr(val); err != nil {
			return err
		}
		c.emitI64Const(0)
		return nil
	}
	if isWideResultOk(val.Type(), c.mctx.enums) {
		return c.emitPackWideResultOk(val, val.Type(), false)
	}
	if err := c.emitExpr(val); err != nil {
		return err
	}
	vt, err := wasmValType(val.Type(), c.mctx.enums)
	if err != nil {
		return err
	}
	if vt == valF32 {
		c.code.WriteByte(0xBC) // i32.reinterpret_f32
	}
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	c.emitI64Const(32)
	c.code.WriteByte(0x86) // i64.shl
	return nil
}

func (c *fnCompiler) emitForRange(s *ir.ForRange) error {
	itemTy := c.fn.LocalByID(s.ItemID).Type
	is64 := itemTy.Is64Bit()
	signed := itemTy.IsSigned()
	vt := valI32
	if is64 {
		vt = valI64
	}
	endTmp := c.allocTemp(vt)

	if err := c.emitExprCoerced(s.Start, itemTy); err != nil {
		return err
	}
	if slotLoc, spilled := c.addrTakenSlot[s.ItemID]; spilled {
		valTmp := c.allocTemp(vt)
		c.emitLocalSet(valTmp)
		if err := c.emitStoreScalarToSlot(slotLoc, itemTy, func() error {
			c.emitLocalGet(valTmp)
			return nil
		}); err != nil {
			return err
		}
	} else {
		c.emitLocalSet(uint32(s.ItemID))
	}

	if err := c.emitExprCoerced(s.End, itemTy); err != nil {
		return err
	}
	c.emitLocalSet(endTmp)

	c.code.Write([]byte{0x02, valVoid}) // break block
	bIdx := c.pushLabel(lblLoopBreak)
	c.code.Write([]byte{0x03, valVoid}) // loop top
	lIdx := c.pushLabel(lblOther)

	if slotLoc, spilled := c.addrTakenSlot[s.ItemID]; spilled {
		if err := c.emitLoadScalarFromSlot(slotLoc, itemTy); err != nil {
			return err
		}
	} else {
		c.emitLocalGet(uint32(s.ItemID))
	}
	c.emitLocalGet(endTmp)
	if is64 {
		if s.Inclusive {
			if signed {
				c.code.WriteByte(0x55) // i64.gt_s
			} else {
				c.code.WriteByte(0x56) // i64.gt_u
			}
		} else {
			if signed {
				c.code.WriteByte(0x59) // i64.ge_s
			} else {
				c.code.WriteByte(0x5A) // i64.ge_u
			}
		}
	} else {
		if s.Inclusive {
			if signed {
				c.code.WriteByte(0x4A) // i32.gt_s
			} else {
				c.code.WriteByte(0x4B) // i32.gt_u
			}
		} else {
			if signed {
				c.code.WriteByte(0x4E) // i32.ge_s
			} else {
				c.code.WriteByte(0x4F) // i32.ge_u
			}
		}
	}
	c.code.WriteByte(0x0D) // br_if break
	writeULEB(&c.code, uint64(c.depthTo(bIdx)))

	// Inner block serves as continue target so `continue` still increments ItemID!
	c.code.Write([]byte{0x02, valVoid})
	c.pushLabel(lblLoopCont)
	c.scopes = append(c.scopes, scopeFrame{loop: true})
	for _, bs := range s.Body {
		if err := c.emitStmt(bs); err != nil {
			return err
		}
	}
	if err := c.popScopeEmitCleanup(); err != nil {
		return err
	}
	c.popLabel()
	c.code.WriteByte(0x0B) // end continue block

	// ItemID = ItemID + 1
	if slotLoc, spilled := c.addrTakenSlot[s.ItemID]; spilled {
		if err := c.emitStoreScalarToSlot(slotLoc, itemTy, func() error {
			if err := c.emitLoadScalarFromSlot(slotLoc, itemTy); err != nil {
				return err
			}
			if is64 {
				c.emitI64Const(1)
				c.code.WriteByte(0x7C)
			} else {
				c.emitI32Const(1)
				c.code.WriteByte(0x6A)
			}
			return nil
		}); err != nil {
			return err
		}
	} else {
		c.emitLocalGet(uint32(s.ItemID))
		if is64 {
			c.emitI64Const(1)
			c.code.WriteByte(0x7C)
		} else {
			c.emitI32Const(1)
			c.code.WriteByte(0x6A)
		}
		c.emitLocalSet(uint32(s.ItemID))
	}

	c.code.WriteByte(0x0C) // br loop top
	writeULEB(&c.code, uint64(c.depthTo(lIdx)))

	c.popLabel()
	c.code.WriteByte(0x0B) // end loop
	c.popLabel()
	c.code.WriteByte(0x0B) // end break block
	return nil
}

func (c *fnCompiler) emitSwitch(s *ir.Switch) error {
	vt, err := wasmValType(s.Scrutinee.Type(), c.mctx.enums)
	if err != nil {
		return err
	}
	tmp := c.allocTemp(vt)
	if err := c.emitExpr(s.Scrutinee); err != nil {
		return err
	}
	c.emitLocalSet(tmp)

	c.code.Write([]byte{0x02, valVoid})
	swIdx := c.pushLabel(lblSwitchExit)

	for _, cs := range s.Cases {
		if len(cs.TagValues) == 0 {
			continue
		}
		for i, tv := range cs.TagValues {
			c.emitLocalGet(tmp)
			if vt == valI64 {
				c.emitI64Const(tv)
				c.code.WriteByte(0x51) // i64.eq
			} else {
				c.emitI32Const(int32(tv))
				c.code.WriteByte(0x46) // i32.eq
			}
			if i > 0 {
				c.code.WriteByte(0x72) // i32.or
			}
		}
		c.code.Write([]byte{0x04, valVoid})
		c.pushLabel(lblOther)
		c.pushScope(false, 0)
		for _, bs := range cs.Body {
			if err := c.emitStmt(bs); err != nil {
				return err
			}
		}
		if err := c.popScopeEmitCleanup(); err != nil {
			return err
		}
		c.code.WriteByte(0x0C)
		writeULEB(&c.code, uint64(c.depthTo(swIdx)))
		c.popLabel()
		c.code.WriteByte(0x0B)
	}
	if len(s.Default) > 0 {
		c.pushScope(false, 0)
		for _, ds := range s.Default {
			if err := c.emitStmt(ds); err != nil {
				return err
			}
		}
		if err := c.popScopeEmitCleanup(); err != nil {
			return err
		}
	}
	c.popLabel()
	c.code.WriteByte(0x0B)
	return nil
}

func (c *fnCompiler) emitExprAsI32(ex ir.Expr) error {
	if err := c.emitExpr(ex); err != nil {
		return err
	}
	vt, err := wasmValType(ex.Type(), c.mctx.enums)
	if err != nil {
		return nil
	}
	switch vt {
	case valI64:
		c.code.WriteByte(0xA7) // i32.wrap_i64
	case valF32:
		c.code.WriteByte(0xA8) // i32.trunc_f32_s
	case valF64:
		c.code.WriteByte(0xAA) // i32.trunc_f64_s
	}
	return nil
}

func (c *fnCompiler) emitExprAsBoolI32(ex ir.Expr) error {
	if err := c.emitExpr(ex); err != nil {
		return err
	}
	vt, err := wasmValType(ex.Type(), c.mctx.enums)
	if err == nil && vt == valI64 {
		c.code.WriteByte(0x50) // i64.eqz
		c.code.WriteByte(0x45) // i32.eqz (i64 != 0)
	}
	return nil
}

func (c *fnCompiler) emitExprCoerced(ex ir.Expr, dstTy ir.Type) error {
	if dstTy.Kind == ir.TypeInvalid || dstTy.Kind == ir.TypeVoid {
		return c.emitExpr(ex)
	}
	srcTy := ex.Type()
	if dstTy.Kind == ir.TypeResult && srcTy.Kind != ir.TypeResult {
		if dstTy.Elem != nil && dstTy.Elem.Kind != ir.TypeVoid && dstTy.Elem.Kind != ir.TypeInvalid {
			return c.emitPackResultOkCoerced(ex, *dstTy.Elem)
		}
		if err := c.emitExpr(ex); err != nil {
			return err
		}
		if srcTy.Kind != ir.TypeVoid {
			c.code.WriteByte(0x1A) // drop unused non-void value for Ok(void)
		}
		c.emitI64Const(0)
		return nil
	}
	_, isNull := ex.(*ir.ConstNull)
	if dstTy.Kind == ir.TypeOptional && srcTy.Kind != ir.TypeOptional && !isNull {
		dstVT, err := wasmValType(dstTy, c.mctx.enums)
		if err == nil && dstTy.Elem != nil && dstTy.Elem.Kind != ir.TypeSlice && dstTy.Elem.Kind != ir.TypeStr && dstTy.Elem.Kind != ir.TypeFid && dstTy.Elem.Kind != ir.TypeIdx && dstTy.Elem.Kind != ir.TypePtr && dstTy.Elem.Kind != ir.TypeRef {
			ev, _ := wasmValType(*dstTy.Elem, c.mctx.enums)
			if dstVT == valI64 {
				if err := c.emitExprCoerced(ex, *dstTy.Elem); err != nil {
					return err
				}
				if ev == valF32 {
					c.code.WriteByte(0xBC) // i32.reinterpret_f32
				}
				c.code.WriteByte(0xAD) // i64.extend_i32_u
				c.emitI64Const(32)
				c.code.WriteByte(0x86) // i64.shl
				c.emitI64Const(1)
				c.code.WriteByte(0x84) // i64.or (Some flag = 1)
				return nil
			}
			if dstVT == valI32 && (ev == valI64 || ev == valF64) {
				// Allocate 16-byte arena cell { has_val: i32 @ 0, val: i64/f64 @ 8 }.
				ptrLoc := c.emitArenaBumpConst(16)
				c.emitLocalGet(ptrLoc)
				c.emitI32Const(1)
				c.code.Write([]byte{0x36, 0x00, 0x00}) // i32.store offset=0
				baseRef := &rawLocalAddrExpr{localID: ptrLoc}
				if err := c.emitTypedStore(dstTy.Elem.Kind, baseRef, 8, ex); err != nil {
					return err
				}
				c.emitLocalGet(ptrLoc)
				return nil
			}
		}
	}
	if dstTy.Kind == ir.TypeSlice && srcTy.Kind == ir.TypeArray {
		ptrLoc := c.allocTemp(valI32)
		if err := c.emitExprAsI32(ex); err != nil {
			return err
		}
		c.emitLocalSet(ptrLoc)
		c.emitI64Const(int64(uint64(srcTy.ArrayLen) << 32))
		c.emitLocalGet(ptrLoc)
		c.code.WriteByte(0xAD) // i64.extend_i32_u
		c.code.WriteByte(0x84) // i64.or
		return nil
	}

	if err := c.emitExpr(ex); err != nil {
		return err
	}
	srcVT, err1 := wasmValType(srcTy, c.mctx.enums)
	dstVT, err2 := wasmValType(dstTy, c.mctx.enums)
	if err1 != nil || err2 != nil || srcVT == dstVT {
		return nil
	}
	switch {
	case srcVT == valI64 && dstVT == valI32:
		c.code.WriteByte(0xA7) // i32.wrap_i64
		c.maskNarrowInt(dstTy)
	case srcVT == valI32 && dstVT == valI64:
		if srcTy.IsSigned() {
			c.code.WriteByte(0xAC) // i64.extend_i32_s
		} else {
			c.code.WriteByte(0xAD) // i64.extend_i32_u
		}
	case srcVT == valF64 && dstVT == valF32:
		c.code.WriteByte(0xB6) // f32.demote_f64
	case srcVT == valF32 && dstVT == valF64:
		c.code.WriteByte(0xBB) // f64.promote_f32
	case srcVT == valI64 && dstVT == valF32:
		if srcTy.IsSigned() {
			c.code.WriteByte(0xB4)
		} else {
			c.code.WriteByte(0xB5)
		}
	case srcVT == valI32 && dstVT == valF32:
		if srcTy.IsSigned() {
			c.code.WriteByte(0xB2)
		} else {
			c.code.WriteByte(0xB3)
		}
	case srcVT == valI64 && dstVT == valF64:
		if srcTy.IsSigned() {
			c.code.WriteByte(0xB9)
		} else {
			c.code.WriteByte(0xBA)
		}
	case srcVT == valI32 && dstVT == valF64:
		if srcTy.IsSigned() {
			c.code.WriteByte(0xB7)
		} else {
			c.code.WriteByte(0xB8)
		}
	}
	return nil
}

func (c *fnCompiler) emitPackResultOkCoerced(val ir.Expr, okTy ir.Type) error {
	if okTy.Kind == ir.TypeVoid {
		c.emitI64Const(0)
		return nil
	}
	if isWideResultOk(okTy, c.mctx.enums) {
		return c.emitPackWideResultOk(val, okTy, true)
	}
	if err := c.emitExprCoerced(val, okTy); err != nil {
		return err
	}
	vt, err := wasmValType(okTy, c.mctx.enums)
	if err != nil {
		return err
	}
	if vt == valF32 {
		c.code.WriteByte(0xBC) // i32.reinterpret_f32
	}
	c.code.WriteByte(0xAD)
	c.emitI64Const(32)
	c.code.WriteByte(0x86)
	return nil
}

func (c *fnCompiler) maskNarrowInt(t ir.Type) {
	switch t.EffectiveKind() {
	case ir.TypeU8:
		c.emitI32Const(0xFF)
		c.code.WriteByte(0x71)
	case ir.TypeU16:
		c.emitI32Const(0xFFFF)
		c.code.WriteByte(0x71)
	case ir.TypeI8:
		c.code.WriteByte(0xC0) // i32.extend8_s
	case ir.TypeI16:
		c.code.WriteByte(0xC1) // i32.extend16_s
	}
}

func (c *fnCompiler) emitGrantExpr(e ir.Expr) error {
	if u, ok := e.(*ir.Unary); ok && u.Op == "*" {
		if inner, ok := u.Operand.(*ir.Unary); ok && (inner.Op == "&" || inner.Op == "&mut") {
			return c.emitExpr(inner.Operand)
		}
	}
	return c.emitExpr(e)
}

func (c *fnCompiler) emitTypedLoad(kind ir.TypeKind, addr ir.Expr, offset uint32, resTy ir.Type) error {
	isBE := kind == ir.TypeU16BE || kind == ir.TypeI16BE ||
		kind == ir.TypeU32BE || kind == ir.TypeI32BE ||
		kind == ir.TypeU64BE || kind == ir.TypeI64BE

	if err := c.emitExprAsI32(addr); err != nil {
		return err
	}

	eff := resTy.EffectiveKind()
	if kind != ir.TypeInvalid && kind != ir.TypeEnum {
		eff = (ir.Type{Kind: kind}).EffectiveKind()
	}
	if kind == ir.TypeEnum {
		if ed := c.mctx.enums[resTy.Name]; ed != nil && ed.HasPayload {
			if offset != 0 {
				c.emitI32Const(int32(offset))
				c.code.WriteByte(0x6a)
			}
			return nil
		}
	}

	switch eff {
	case ir.TypeU8, ir.TypeBool:
		c.code.WriteByte(0x2D) // i32.load8_u
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeI8:
		c.code.WriteByte(0x2C) // i32.load8_s
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeU16:
		c.code.WriteByte(0x2F) // i32.load16_u
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
		if isBE {
			c.emitBswap16(false)
		}
	case ir.TypeI16:
		c.code.WriteByte(0x2F) // load16_u first, swap if BE, then sign-extend
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
		if isBE {
			c.emitBswap16(true)
		} else {
			c.code.WriteByte(0xC1) // i32.extend16_s
		}
	case ir.TypeU32, ir.TypeI32, ir.TypeUsize, ir.TypeIsize, ir.TypePtr, ir.TypeRef, ir.TypeFid, ir.TypeIdx:
		c.code.WriteByte(0x28) // i32.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
		if isBE {
			c.emitBswap32()
		}
	case ir.TypeU64, ir.TypeI64, ir.TypeDuration, ir.TypeBytes, ir.TypeMoney, ir.TypeSlice, ir.TypeStr, ir.TypeGrant:
		c.code.WriteByte(0x29) // i64.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
		if isBE {
			c.emitBswap64()
		}
	case ir.TypeF32:
		c.code.WriteByte(0x2A) // f32.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeF64:
		c.code.WriteByte(0x2B) // f64.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8:
		c.emitSIMD(simdV128Load)
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeStruct, ir.TypeArray, ir.TypeMat4f, ir.TypeTuple, ir.TypeVec, ir.TypeMask:
		// Nested struct/array/tuple/vector field evaluates to its linear-memory address (base + offset).
		if offset > 0 {
			c.emitI32Const(int32(offset))
			c.code.WriteByte(0x6A)
		}
	default:
		return fmt.Errorf("unsupported load kind %v (%s)", kind, resTy)
	}
	return nil
}

func (c *fnCompiler) emitTypedStore(kind ir.TypeKind, addr ir.Expr, offset uint32, val ir.Expr) error {
	isBE := kind == ir.TypeU16BE || kind == ir.TypeI16BE ||
		kind == ir.TypeU32BE || kind == ir.TypeI32BE ||
		kind == ir.TypeU64BE || kind == ir.TypeI64BE

	eff := val.Type().EffectiveKind()
	if kind != ir.TypeInvalid && kind != ir.TypeEnum {
		eff = (ir.Type{Kind: kind}).EffectiveKind()
	}
	if kind == ir.TypeEnum {
		if ed := c.mctx.enums[val.Type().Name]; ed != nil && ed.HasPayload {
			eff = ir.TypeStruct
		}
	}

	// Struct / Array / Mat4f / Tuple / Vec / Mask copy by value in linear memory
	if eff == ir.TypeStruct || eff == ir.TypeArray || eff == ir.TypeMat4f || eff == ir.TypeTuple || eff == ir.TypeVec || eff == ir.TypeMask {
		sz, _, ok := ir.TypeSizeAlign(val.Type(), 4, c.mctx.structs, c.mctx.enums)
		if !ok {
			return fmt.Errorf("cannot determine byte size for aggregate store of %s", val.Type())
		}
		if err := c.emitExprAsI32(addr); err != nil {
			return err
		}
		if offset > 0 {
			c.emitI32Const(int32(offset))
			c.code.WriteByte(0x6A)
		}
		// Only the destination remains live after this copy. Reclaim
		// temporary arrays and records produced by the callee, even
		// when this assignment is inside a long-running loop.
		_, call := val.(*ir.Call)
		reclaim := call && c.mctx.privateFrames[c.fn.Name]
		var saved uint32
		if reclaim {
			saved = c.allocTemp(valI32)
			c.emitGlobalGet(c.mctx.arenaGlobalIdx)
			c.emitLocalSet(saved)
		}
		if err := c.emitExprAsI32(val); err != nil {
			return err
		}
		c.emitI32Const(int32(sz))
		c.code.Write([]byte{0xFC, 0x0A, 0x00, 0x00}) // memory.copy
		if reclaim {
			c.emitLocalGet(saved)
			c.emitGlobalSet(c.mctx.arenaGlobalIdx)
		}
		return nil
	}

	if err := c.emitExprAsI32(addr); err != nil {
		return err
	}
	storeDstTy := val.Type()
	if kind != ir.TypeInvalid {
		storeDstTy = ir.Type{Kind: kind}
	}
	if err := c.emitExprCoerced(val, storeDstTy); err != nil {
		return err
	}

	switch eff {
	case ir.TypeU8, ir.TypeI8, ir.TypeBool:
		c.code.WriteByte(0x3A) // i32.store8
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeU16, ir.TypeI16:
		if isBE {
			c.emitBswap16(false)
		}
		c.code.WriteByte(0x3B) // i32.store16
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeU32, ir.TypeI32, ir.TypeUsize, ir.TypeIsize, ir.TypePtr, ir.TypeRef, ir.TypeFid, ir.TypeIdx:
		if isBE {
			c.emitBswap32()
		}
		c.code.WriteByte(0x36) // i32.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeU64, ir.TypeI64, ir.TypeDuration, ir.TypeBytes, ir.TypeMoney, ir.TypeSlice, ir.TypeStr, ir.TypeGrant:
		if isBE {
			c.emitBswap64()
		}
		c.code.WriteByte(0x37) // i64.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeF32:
		c.code.WriteByte(0x38) // f32.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeF64:
		c.code.WriteByte(0x39) // f64.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8:
		c.emitSIMD(simdV128Store)
		writeULEB(&c.code, 0)
		writeULEB(&c.code, uint64(offset))
	default:
		return fmt.Errorf("unsupported store kind %v (%s)", kind, val.Type())
	}
	return nil
}

func (c *fnCompiler) emitBswap16(signExtend bool) {
	t := c.allocTemp(valI32)
	c.emitLocalSet(t)
	// ((t & 0xff) << 8) | ((t >> 8) & 0xff)
	c.emitLocalGet(t)
	c.emitI32Const(0xFF)
	c.code.WriteByte(0x71)
	c.emitI32Const(8)
	c.code.WriteByte(0x74)
	c.emitLocalGet(t)
	c.emitI32Const(8)
	c.code.WriteByte(0x76)
	c.emitI32Const(0xFF)
	c.code.WriteByte(0x71)
	c.code.WriteByte(0x72)
	if signExtend {
		c.code.WriteByte(0xC1) // i32.extend16_s
	}
}

func (c *fnCompiler) emitBswap32() {
	t := c.allocTemp(valI32)
	c.emitLocalSet(t)
	// (t << 24) | ((t & 0xff00) << 8) | ((t >> 8) & 0xff00) | (t >>> 24)
	c.emitLocalGet(t)
	c.emitI32Const(24)
	c.code.WriteByte(0x74)

	c.emitLocalGet(t)
	c.emitI32Const(0xFF00)
	c.code.WriteByte(0x71)
	c.emitI32Const(8)
	c.code.WriteByte(0x74)
	c.code.WriteByte(0x72)

	c.emitLocalGet(t)
	c.emitI32Const(8)
	c.code.WriteByte(0x76)
	c.emitI32Const(0xFF00)
	c.code.WriteByte(0x71)
	c.code.WriteByte(0x72)

	c.emitLocalGet(t)
	c.emitI32Const(24)
	c.code.WriteByte(0x76)
	c.code.WriteByte(0x72)
}

func (c *fnCompiler) emitBswap64() {
	t := c.allocTemp(valI64)
	c.emitLocalSet(t)
	for i := 0; i < 8; i++ {
		c.emitLocalGet(t)
		if i > 0 {
			c.emitI64Const(int64(i * 8))
			c.code.WriteByte(0x88) // i64.shr_u
		}
		c.emitI64Const(0xFF)
		c.code.WriteByte(0x83) // i64.and
		if shift := (7 - i) * 8; shift > 0 {
			c.emitI64Const(int64(shift))
			c.code.WriteByte(0x86) // i64.shl
		}
		if i > 0 {
			c.code.WriteByte(0x84) // i64.or
		}
	}
}

func (c *fnCompiler) resolveStructDef(t ir.Type) *ir.StructDef {
	switch t.Kind {
	case ir.TypeStruct:
		return c.mctx.structs[t.Name]
	case ir.TypePtr, ir.TypeRef:
		if t.Elem != nil && t.Elem.Kind == ir.TypeStruct {
			return c.mctx.structs[t.Elem.Name]
		}
	}
	return nil
}

func (c *fnCompiler) emitFieldSet(s *ir.FieldSet) error {
	sd := c.resolveStructDef(s.Base.Type())
	if sd == nil {
		return fmt.Errorf("FieldSet .%s on non-struct type %s", s.Field, s.Base.Type())
	}
	fl, ok := sd.ByName[s.Field]
	if !ok {
		return fmt.Errorf("struct %s has no field %q", sd.Name, s.Field)
	}
	return c.emitTypedStore(fl.Type.Kind, s.Base, fl.Offset, s.Val)
}

func (c *fnCompiler) emitIndexSet(s *ir.IndexSet) error {
	bt := s.Base.Type()
	var elemTy ir.Type
	switch bt.Kind {
	case ir.TypeSlice, ir.TypeArray, ir.TypePtr:
		if bt.Elem == nil {
			return fmt.Errorf("IndexSet base %s has nil Elem", bt)
		}
		elemTy = *bt.Elem
	default:
		return fmt.Errorf("IndexSet unsupported on %s", bt)
	}
	addr, err := c.indexAddress(s.Base, s.Index, elemTy, s.CheckElided)
	if err != nil {
		return err
	}
	return c.emitTypedStore(elemTy.Kind, addr, 0, s.Val)
}

type rawGlobalAddrExpr uint32

func (rawGlobalAddrExpr) Type() ir.Type { return ir.TyU32 }

type rawLocalAddrExpr struct {
	localID uint32
}

func (r *rawLocalAddrExpr) Type() ir.Type { return ir.TyU32 }

func (c *fnCompiler) emitExpr(ex ir.Expr) error {
	switch v := ex.(type) {
	case rawGlobalAddrExpr:
		c.emitGlobalGet(uint32(v))
		return nil
	case *rawLocalAddrExpr:
		c.emitLocalGet(v.localID)
		return nil
	case *ir.ConstInt:
		if v.Ty.Is64Bit() {
			c.emitI64Const(int64(v.Val))
		} else {
			c.emitI32Const(int32(uint32(v.Val)))
			c.maskNarrowInt(v.Ty)
		}
	case *ir.ConstFloat:
		if v.Ty.Kind == ir.TypeF64 {
			c.code.WriteByte(0x44)
			var fb [8]byte
			binary.LittleEndian.PutUint64(fb[:], math.Float64bits(v.Val))
			c.code.Write(fb[:])
		} else {
			c.code.WriteByte(0x43)
			var fb [4]byte
			binary.LittleEndian.PutUint32(fb[:], math.Float32bits(float32(v.Val)))
			c.code.Write(fb[:])
		}
	case *ir.ConstBool:
		if v.Val {
			c.emitI32Const(1)
		} else {
			c.emitI32Const(0)
		}
	case *ir.ConstStr:
		off := v.DataOff
		if off == 0 && len(v.Val) > 0 {
			off = c.mctx.internData([]byte(v.Val))
		}
		packed := (uint64(len(v.Val)) << 32) | uint64(off)
		c.emitI64Const(int64(packed))
	case *ir.ConstBytes:
		off := v.DataOff
		if off == 0 && len(v.Val) > 0 {
			off = c.mctx.internData(v.Val)
		}
		packed := (uint64(len(v.Val)) << 32) | uint64(off)
		c.emitI64Const(int64(packed))
	case *ir.ConstNull:
		t := v.Type()
		if t.Kind == ir.TypeStruct || t.Kind == ir.TypeArray || (t.Kind == ir.TypeEnum && c.mctx.enums[t.Name] != nil && c.mctx.enums[t.Name].HasPayload) {
			if sz, _, ok := ir.TypeSizeAlign(t, 4, c.mctx.structs, c.mctx.enums); ok && sz > 0 {
				ptrLoc := c.emitArenaBumpConst(sz)
				for off := uint32(0); off+8 <= sz; off += 8 {
					c.emitLocalGet(ptrLoc)
					c.emitI64Const(0)
					c.code.WriteByte(0x37) // i64.store
					c.code.WriteByte(0x03)
					writeULEB(&c.code, uint64(off))
				}
				remOff := (sz / 8) * 8
				if remOff+4 <= sz {
					c.emitLocalGet(ptrLoc)
					c.emitI32Const(0)
					c.code.WriteByte(0x36) // i32.store
					c.code.WriteByte(0x02)
					writeULEB(&c.code, uint64(remOff))
					remOff += 4
				}
				for off := remOff; off < sz; off++ {
					c.emitLocalGet(ptrLoc)
					c.emitI32Const(0)
					c.code.WriteByte(0x3A) // i32.store8
					c.code.WriteByte(0x00)
					writeULEB(&c.code, uint64(off))
				}
				c.emitLocalGet(ptrLoc)
				return nil
			}
		}
		vt, err := wasmValType(t, c.mctx.enums)
		if err != nil {
			c.emitI32Const(0)
			return nil
		}
		if vt == valI64 {
			c.emitI64Const(0)
		} else if t.Kind == ir.TypeOptional && t.Elem != nil && t.Elem.Kind == ir.TypeFid {
			c.emitI32Const(-1) // 0xffffffff niche for ?Fid
		} else {
			c.emitI32Const(0)
		}
	case *ir.LocalGet:
		if slotLoc, spilled := c.addrTakenSlot[v.LocalID]; spilled {
			return c.emitLoadScalarFromSlot(slotLoc, c.fn.LocalByID(v.LocalID).Type)
		}
		c.emitLocalGet(uint32(v.LocalID))
	case *ir.GlobalGet:
		gidx, ok := c.mctx.globalIdx[v.GlobalID]
		if !ok {
			return fmt.Errorf("unresolved global ID %d", v.GlobalID)
		}
		if c.mctx.scalarGlobals[v.GlobalID] {
			t := c.mctx.globalTypes[v.GlobalID]
			return c.emitTypedLoad(t.Kind, rawGlobalAddrExpr(gidx), 0, t)
		}
		c.emitGlobalGet(gidx)
	case *ir.Unary:
		return c.emitUnary(v)
	case *ir.Binary:
		return c.emitBinary(v)
	case *ir.Cast:
		return c.emitCast(v)
	case *ir.FieldGet:
		return c.emitFieldGet(v)
	case *ir.IndexGet:
		return c.emitIndexGet(v)
	case *ir.StructLit:
		return c.emitStructLit(v)
	case *ir.TupleLit:
		return c.emitTupleLit(v)
	case *ir.TupleGet:
		return c.emitTupleGet(v)
	case *ir.CapAcquire:
		idx, ok := c.mctx.funcIndices["kd_grant_acquire"]
		if !ok {
			return fmt.Errorf("wasm32: missing kd_grant_acquire import")
		}
		slotLoc := c.allocTemp(valI32)
		c.emitAllocWideResultSlot(slotLoc)
		errLoc := c.allocTemp(valI32)
		c.emitI32Const(int32(v.BindingID))
		c.emitLocalGet(slotLoc)
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(idx))
		c.emitLocalSet(errLoc)
		c.emitLocalGet(slotLoc)
		c.emitLocalGet(errLoc)
		c.code.Write([]byte{0x36, 0x02, 0x08}) // i32.store offset=8
		c.emitLocalGet(slotLoc)
		c.code.WriteByte(0xAD) // i64.extend_i32_u
		return nil
	case *ir.CapDelegate:
		idx, ok := c.mctx.funcIndices["kd_grant_delegate"]
		if !ok {
			return fmt.Errorf("wasm32: missing kd_grant_delegate import")
		}
		gLoc := c.allocTemp(valI64)
		if err := c.emitGrantExpr(v.Grant); err != nil {
			return err
		}
		c.emitLocalSet(gLoc)
		slotLoc := c.allocTemp(valI32)
		c.emitAllocWideResultSlot(slotLoc)
		errLoc := c.allocTemp(valI32)
		c.emitLocalGet(gLoc)
		c.code.WriteByte(0xA7) // i32.wrap_i64 (slot)
		c.emitLocalGet(gLoc)
		c.emitI64Const(32)
		c.code.WriteByte(0x88) // i64.shr_u
		c.code.WriteByte(0xA7) // i32.wrap_i64 (gen)
		c.emitI32Const(int32(v.BindingID))
		c.emitLocalGet(slotLoc)
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(idx))
		c.emitLocalSet(errLoc)
		c.emitLocalGet(slotLoc)
		c.emitLocalGet(errLoc)
		c.code.Write([]byte{0x36, 0x02, 0x08}) // i32.store offset=8
		c.emitLocalGet(slotLoc)
		c.code.WriteByte(0xAD) // i64.extend_i32_u
		return nil
	case *ir.CapInvoke:
		idx, ok := c.mctx.funcIndices["kd_grant_invoke"]
		if !ok {
			return fmt.Errorf("wasm32: missing kd_grant_invoke import")
		}
		gLoc := c.allocTemp(valI64)
		if err := c.emitGrantExpr(v.Grant); err != nil {
			return err
		}
		c.emitLocalSet(gLoc)
		ptrLoc := c.allocTemp(valI32)
		lenLoc := c.allocTemp(valI32)
		if len(v.Args) > 0 {
			sLoc := c.allocTemp(valI64)
			if err := c.emitExpr(v.Args[0]); err != nil {
				return err
			}
			c.emitLocalSet(sLoc)
			c.emitLocalGet(sLoc)
			c.code.WriteByte(0xA7)
			c.emitLocalSet(ptrLoc)
			c.emitLocalGet(sLoc)
			c.emitI64Const(32)
			c.code.WriteByte(0x88)
			c.code.WriteByte(0xA7)
			c.emitLocalSet(lenLoc)
		} else {
			c.emitI32Const(0)
			c.emitLocalSet(ptrLoc)
			c.emitI32Const(0)
			c.emitLocalSet(lenLoc)
		}
		outPtr := c.emitArenaBumpConst(4)
		errLoc := c.allocTemp(valI32)
		c.emitLocalGet(gLoc)
		c.code.WriteByte(0xA7)
		c.emitLocalGet(gLoc)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		c.emitI32Const(int32(v.VerbMask))
		c.emitLocalGet(ptrLoc)
		c.emitLocalGet(lenLoc)
		c.emitLocalGet(outPtr)
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(idx))
		c.emitLocalSet(errLoc)
		// Pack Result<!usize>: low32 = err, high32 = val (u32)
		c.emitLocalGet(outPtr)
		c.code.Write([]byte{0x28, 0x02, 0x00}) // i32.load offset=0
		c.code.WriteByte(0xAD)                 // i64.extend_i32_u
		c.emitI64Const(32)
		c.code.WriteByte(0x86) // i64.shl
		c.emitLocalGet(errLoc)
		c.code.WriteByte(0xAD) // i64.extend_i32_u
		c.code.WriteByte(0x84) // i64.or
		return nil
	case *ir.ArrayLit:
		return c.emitArrayLit(v)
	case *ir.MakeEnum:
		return c.emitMakeEnum(v)
	case *ir.TagOf:
		return c.emitTagOf(v)
	case *ir.MemLoad:
		return c.emitTypedLoad(v.Kind, v.Addr, v.Offset, v.Ty)
	case *ir.MemEq:
		return c.emitMemEq(v)
	case *ir.SliceMake:
		if err := c.emitExprAsI32(v.Len); err != nil {
			return err
		}
		c.code.WriteByte(0xAD) // i64.extend_i32_u
		c.emitI64Const(32)
		c.code.WriteByte(0x86) // i64.shl
		if err := c.emitExprAsI32(v.Ptr); err != nil {
			return err
		}
		c.code.WriteByte(0xAD)
		c.code.WriteByte(0x84) // i64.or
	case *ir.SlicePtr:
		if err := c.emitExpr(v.Slice); err != nil {
			return err
		}
		c.code.WriteByte(0xA7) // i32.wrap_i64
	case *ir.SliceLen:
		if err := c.emitExpr(v.Slice); err != nil {
			return err
		}
		c.emitI64Const(32)
		c.code.WriteByte(0x88) // i64.shr_u
		c.code.WriteByte(0xA7) // i32.wrap_i64
	case *ir.SliceSub:
		return c.emitSliceSub(v)
	case *ir.SimdOp:
		return c.emitSimdOp(v)
	case *ir.MathUnary:
		return c.emitMathUnary(v)
	case *ir.MathBinary:
		return c.emitMathBinary(v)
	case *ir.TryExpr:
		return c.emitTryExpr(v)
	case *ir.ResultMake:
		return c.emitResultMake(v)
	case *ir.ResultTag:
		return c.emitResultTag(v)
	case *ir.ResultPayload:
		return c.emitResultPayload(v)
	case *ir.Call:
		return c.emitCall(v)
	default:
		return fmt.Errorf("unsupported MIR expr %T on wasm32", ex)
	}
	return nil
}

func (c *fnCompiler) emitUnary(v *ir.Unary) error {
	switch v.Op {
	case "&", "&mut":
		switch x := v.Operand.(type) {
		case *ir.GlobalGet:
			if c.mctx.scalarGlobals[x.GlobalID] {
				idx, ok := c.mctx.globalIdx[x.GlobalID]
				if !ok {
					return fmt.Errorf("unresolved global ID %d", x.GlobalID)
				}
				c.emitGlobalGet(idx)
				return nil
			}
		case *ir.LocalGet:
			if slot, ok := c.addrTakenSlot[x.LocalID]; ok {
				c.emitLocalGet(slot)
				return nil
			}
		case *ir.FieldGet:
			if sd := c.resolveStructDef(x.Base.Type()); sd != nil {
				f, ok := sd.ByName[x.Field]
				if !ok {
					return fmt.Errorf("struct %s has no field %q", sd.Name, x.Field)
				}
				if err := c.emitExprAsI32(x.Base); err != nil {
					return err
				}
				if f.Offset != 0 {
					c.emitI32Const(int32(f.Offset))
					c.code.WriteByte(0x6A)
				}
				return nil
			}
		case *ir.IndexGet:
			addr, err := c.indexAddress(x.Base, x.Index, x.Ty, x.CheckElided)
			if err != nil {
				return err
			}
			return c.emitExpr(addr)
		case *ir.Unary:
			if x.Op == "*" {
				return c.emitExpr(x.Operand)
			}
		}
		// Aggregates already live at their linear-memory address on wasm32.
		if slot, ok := c.operandSlots[v]; ok {
			if v.Op == "&mut" {
				return fmt.Errorf("cannot take mutable address of %T", v.Operand)
			}
			if err := c.emitStoreScalarToSlot(slot, v.Operand.Type(), func() error { return c.emitExpr(v.Operand) }); err != nil {
				return err
			}
			c.emitLocalGet(slot)
			return nil
		}
		return c.emitExpr(v.Operand)
	case "*":
		return c.emitTypedLoad(v.Ty.Kind, v.Operand, 0, v.Ty)
	case "!":
		if err := c.emitExprAsBoolI32(v.Operand); err != nil {
			return err
		}
		c.code.WriteByte(0x45) // i32.eqz
	case "-":
		switch v.Ty.Kind {
		case ir.TypeF32:
			if err := c.emitExpr(v.Operand); err != nil {
				return err
			}
			c.code.WriteByte(0x8C) // f32.neg
		case ir.TypeF64:
			if err := c.emitExpr(v.Operand); err != nil {
				return err
			}
			c.code.WriteByte(0x9A) // f64.neg
		case ir.TypeVec4f:
			if err := c.emitExpr(v.Operand); err != nil {
				return err
			}
			c.emitSIMD(simdF32x4Neg)
		case ir.TypeVec4i:
			if err := c.emitExpr(v.Operand); err != nil {
				return err
			}
			c.emitSIMD(simdI32x4Neg)
		default:
			if v.Ty.Is64Bit() {
				c.emitI64Const(0)
				if err := c.emitExpr(v.Operand); err != nil {
					return err
				}
				c.code.WriteByte(0x7D)
			} else {
				c.emitI32Const(0)
				if err := c.emitExpr(v.Operand); err != nil {
					return err
				}
				c.code.WriteByte(0x6B)
				c.maskNarrowInt(v.Ty)
			}
		}
	case "~":
		if err := c.emitExpr(v.Operand); err != nil {
			return err
		}
		if v.Ty.Kind == ir.TypeVec4i || v.Ty.Kind == ir.TypeVec16u8 {
			c.emitSIMD(simdV128Not)
		} else if v.Ty.Is64Bit() {
			c.emitI64Const(-1)
			c.code.WriteByte(0x85)
		} else {
			c.emitI32Const(-1)
			c.code.WriteByte(0x73)
			c.maskNarrowInt(v.Ty)
		}
	default:
		return fmt.Errorf("unsupported unary op %q", v.Op)
	}
	return nil
}

func (c *fnCompiler) emitBinary(b *ir.Binary) error {
	if b.Op == "&&" {
		if err := c.emitExprAsBoolI32(b.Left); err != nil {
			return err
		}
		c.code.Write([]byte{0x04, valI32})
		c.pushLabel(lblOther)
		if err := c.emitExprAsBoolI32(b.Right); err != nil {
			return err
		}
		c.code.Write([]byte{0x05, 0x41, 0x00})
		c.popLabel()
		c.code.WriteByte(0x0B)
		return nil
	}
	if b.Op == "||" {
		if err := c.emitExprAsBoolI32(b.Left); err != nil {
			return err
		}
		c.code.Write([]byte{0x04, valI32, 0x41, 0x01, 0x05})
		c.pushLabel(lblOther)
		if err := c.emitExprAsBoolI32(b.Right); err != nil {
			return err
		}
		c.popLabel()
		c.code.WriteByte(0x0B)
		return nil
	}

	lt := b.Left.Type()
	// Optional equality against `none` (ConstNull) uses emitOptHasVal so packed i64
	// optionals (e.g. ?u32) never fall through to an i32.eq/i32.ne mismatch.
	if b.Op == "==" || b.Op == "!=" {
		if lt.Kind == ir.TypeOptional {
			if _, isNull := b.Right.(*ir.ConstNull); isNull {
				return c.emitOptHasVal(b.Left, b.Op == "==")
			}
		}
		if b.Right.Type().Kind == ir.TypeOptional {
			if _, isNull := b.Left.(*ir.ConstNull); isNull {
				return c.emitOptHasVal(b.Right, b.Op == "==")
			}
		}
	}
	// Byte-array equality (e.g. hdr.magic == b"CELLBIN\x01")
	if lt.Kind == ir.TypeArray && (b.Op == "==" || b.Op == "!=") {
		sz, _, ok := ir.TypeSizeAlign(lt, 4, c.mctx.structs, c.mctx.enums)
		if !ok {
			return fmt.Errorf("array comparison unknown size for %s", lt)
		}
		var rhsAddr ir.Expr = b.Right
		if b.Right.Type().Kind == ir.TypeSlice {
			rhsAddr = &ir.SlicePtr{Slice: b.Right, Ty: ir.TyU32}
		}
		if err := c.emitMemEq(&ir.MemEq{
			A:   b.Left,
			B:   rhsAddr,
			Len: &ir.ConstInt{Ty: ir.TyU32, Val: uint64(sz)},
		}); err != nil {
			return err
		}
		if b.Op == "!=" {
			c.code.WriteByte(0x45) // i32.eqz
		}
		return nil
	}

	// String value equality: compare length first, then bytes (never raw pointer equality).
	if lt.Kind == ir.TypeStr && (b.Op == "==" || b.Op == "!=") {
		lTmp := c.allocTemp(valI64)
		rTmp := c.allocTemp(valI64)
		lLen := c.allocTemp(valI32)
		rLen := c.allocTemp(valI32)
		lPtr := c.allocTemp(valI32)
		rPtr := c.allocTemp(valI32)
		if err := c.emitExprCoerced(b.Left, ir.TyStr); err != nil {
			return err
		}
		c.emitLocalTee(lTmp)
		c.code.WriteByte(0xA7)
		c.emitLocalSet(lPtr)
		c.emitLocalGet(lTmp)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		c.emitLocalSet(lLen)
		if err := c.emitExprCoerced(b.Right, ir.TyStr); err != nil {
			return err
		}
		c.emitLocalTee(rTmp)
		c.code.WriteByte(0xA7)
		c.emitLocalSet(rPtr)
		c.emitLocalGet(rTmp)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		c.emitLocalSet(rLen)

		c.emitLocalGet(lLen)
		c.emitLocalGet(rLen)
		c.code.WriteByte(0x46) // i32.eq
		c.code.Write([]byte{0x04, valI32})
		c.pushLabel(lblOther)
		if err := c.emitMemEq(&ir.MemEq{
			A:   &rawLocalAddrExpr{localID: lPtr},
			B:   &rawLocalAddrExpr{localID: rPtr},
			Len: &rawLocalAddrExpr{localID: lLen},
		}); err != nil {
			return err
		}
		c.code.Write([]byte{0x05, 0x41, 0x00}) // else i32.const 0
		c.popLabel()
		c.code.WriteByte(0x0B)
		if b.Op == "!=" {
			c.code.WriteByte(0x45) // i32.eqz
		}
		return nil
	}

	// Reconcile operand widths when an unsuffixed literal (i64/f64) meets a 32-bit operand (u32/usize/f32).
	opTy := lt
	rt := b.Right.Type()
	lVT, lErr := wasmValType(lt, c.mctx.enums)
	rVT, rErr := wasmValType(rt, c.mctx.enums)
	if lErr == nil && rErr == nil && lVT != rVT {
		if b.Ty.Kind != ir.TypeBool && b.Ty.Kind != ir.TypeInvalid {
			opTy = b.Ty
		} else if _, isLC := b.Left.(*ir.ConstInt); isLC && rVT == valI32 {
			opTy = rt
		} else if _, isRC := b.Right.(*ir.ConstInt); isRC && lVT == valI32 {
			opTy = lt
		} else if _, isLF := b.Left.(*ir.ConstFloat); isLF && rVT == valF32 {
			opTy = rt
		} else if _, isRF := b.Right.(*ir.ConstFloat); isRF && lVT == valF32 {
			opTy = lt
		} else if lVT == valI64 || rVT == valI64 {
			if lt.IsSigned() || rt.IsSigned() {
				opTy = ir.TyI64
			} else {
				opTy = ir.TyU64
			}
		} else if lVT == valF64 || rVT == valF64 {
			opTy = ir.TyF64
		}
		lt = opTy
	}

	if err := c.emitExprCoerced(b.Left, opTy); err != nil {
		return err
	}
	if err := c.emitExprCoerced(b.Right, opTy); err != nil {
		return err
	}

	// SIMD vector binary arithmetic
	switch lt.Kind {
	case ir.TypeVec4f:
		switch b.Op {
		case "+":
			c.emitSIMD(simdF32x4Add)
		case "-":
			c.emitSIMD(simdF32x4Sub)
		case "*":
			c.emitSIMD(simdF32x4Mul)
		case "/":
			c.emitSIMD(simdF32x4Div)
		default:
			return fmt.Errorf("unsupported vec4f op %s", b.Op)
		}
		return nil
	case ir.TypeVec4i:
		switch b.Op {
		case "+":
			c.emitSIMD(simdI32x4Add)
		case "-":
			c.emitSIMD(simdI32x4Sub)
		case "*":
			c.emitSIMD(simdI32x4Mul)
		case "&":
			c.emitSIMD(simdV128And)
		case "|":
			c.emitSIMD(simdV128Or)
		case "^":
			c.emitSIMD(simdV128Xor)
		default:
			return fmt.Errorf("unsupported vec4i op %s", b.Op)
		}
		return nil
	case ir.TypeVec16u8:
		switch b.Op {
		case "+":
			c.emitSIMD(simdI8x16Add)
		case "-":
			c.emitSIMD(simdI8x16Sub)
		case "&":
			c.emitSIMD(simdV128And)
		case "|":
			c.emitSIMD(simdV128Or)
		case "^":
			c.emitSIMD(simdV128Xor)
		default:
			return fmt.Errorf("unsupported vec16u8 op %s", b.Op)
		}
		return nil
	case ir.TypeF32, ir.TypeF64:
		// The f64 arithmetic and comparison instructions follow their
		// f32 counterparts in the same order, with different offsets.
		vt, add, eq := byte(valF32), byte(0x92), byte(0x5b)
		if lt.Kind == ir.TypeF64 {
			vt, add, eq = valF64, 0xa0, 0x61
		}
		var opcode byte
		switch b.Op {
		case "+":
			opcode = add
		case "-":
			opcode = add + 1
		case "*":
			opcode = add + 2
		case "/":
			opcode = add + 3
		case "==":
			opcode = eq
		case "!=":
			opcode = eq + 1
		case "<":
			opcode = eq + 2
		case ">":
			opcode = eq + 3
		case "<=":
			opcode = eq + 4
		case ">=":
			opcode = eq + 5
		default:
			return fmt.Errorf("unsupported %s op %s", lt, b.Op)
		}
		if mathcall.InvalidResult(c.fn, b) {
			c.strictFloat(vt, opcode, false)
		} else {
			c.code.WriteByte(opcode)
		}
		return nil
	}

	signed := lt.IsSigned()
	if lt.Is64Bit() || lt.Kind == ir.TypeSlice || lt.Kind == ir.TypeStr {
		if (b.Op == "/" || b.Op == "%") && !b.CheckElided {
			rhsTmp := c.allocTemp(valI64)
			c.emitLocalTee(rhsTmp)
			c.code.WriteByte(0x50) // i64.eqz
			c.code.Write([]byte{0x04, valVoid, 0x00, 0x0B})
			c.emitLocalGet(rhsTmp)
		}
		switch b.Op {
		case "+":
			c.code.WriteByte(0x7C)
		case "-":
			c.code.WriteByte(0x7D)
		case "*":
			c.code.WriteByte(0x7E)
		case "/":
			if signed {
				c.code.WriteByte(0x7F)
			} else {
				c.code.WriteByte(0x80)
			}
		case "%":
			if signed {
				c.code.WriteByte(0x81)
			} else {
				c.code.WriteByte(0x82)
			}
		case "&":
			c.code.WriteByte(0x83)
		case "|":
			c.code.WriteByte(0x84)
		case "^":
			c.code.WriteByte(0x85)
		case "<<":
			c.code.WriteByte(0x86)
		case ">>":
			if signed {
				c.code.WriteByte(0x87)
			} else {
				c.code.WriteByte(0x88)
			}
		case "==":
			c.code.WriteByte(0x51)
		case "!=":
			c.code.WriteByte(0x52)
		case "<":
			if signed {
				c.code.WriteByte(0x53)
			} else {
				c.code.WriteByte(0x54)
			}
		case ">":
			if signed {
				c.code.WriteByte(0x55)
			} else {
				c.code.WriteByte(0x56)
			}
		case "<=":
			if signed {
				c.code.WriteByte(0x57)
			} else {
				c.code.WriteByte(0x58)
			}
		case ">=":
			if signed {
				c.code.WriteByte(0x59)
			} else {
				c.code.WriteByte(0x5A)
			}
		default:
			return fmt.Errorf("unsupported i64 op %s", b.Op)
		}
		return nil
	}

	if (b.Op == "/" || b.Op == "%") && !b.CheckElided {
		rhsTmp := c.allocTemp(valI32)
		c.emitLocalTee(rhsTmp)
		c.code.WriteByte(0x45) // i32.eqz
		c.code.Write([]byte{0x04, valVoid, 0x00, 0x0B})
		c.emitLocalGet(rhsTmp)
	}
	switch b.Op {
	case "+":
		c.code.WriteByte(0x6A)
		c.maskNarrowInt(b.Ty)
	case "-":
		c.code.WriteByte(0x6B)
		c.maskNarrowInt(b.Ty)
	case "*":
		c.code.WriteByte(0x6C)
		c.maskNarrowInt(b.Ty)
	case "/":
		if signed {
			c.code.WriteByte(0x6D)
		} else {
			c.code.WriteByte(0x6E)
		}
	case "%":
		if signed {
			c.code.WriteByte(0x6F)
		} else {
			c.code.WriteByte(0x70)
		}
	case "&":
		c.code.WriteByte(0x71)
	case "|":
		c.code.WriteByte(0x72)
	case "^":
		c.code.WriteByte(0x73)
	case "<<":
		c.code.WriteByte(0x74)
		c.maskNarrowInt(b.Ty)
	case ">>":
		if signed {
			c.code.WriteByte(0x75)
		} else {
			c.code.WriteByte(0x76)
		}
	case "==":
		c.code.WriteByte(0x46)
	case "!=":
		c.code.WriteByte(0x47)
	case "<":
		if signed {
			c.code.WriteByte(0x48)
		} else {
			c.code.WriteByte(0x49)
		}
	case ">":
		if signed {
			c.code.WriteByte(0x4A)
		} else {
			c.code.WriteByte(0x4B)
		}
	case "<=":
		if signed {
			c.code.WriteByte(0x4C)
		} else {
			c.code.WriteByte(0x4D)
		}
	case ">=":
		if signed {
			c.code.WriteByte(0x4E)
		} else {
			c.code.WriteByte(0x4F)
		}
	default:
		return fmt.Errorf("unsupported i32 op %s", b.Op)
	}
	return nil
}

func (c *fnCompiler) emitCast(v *ir.Cast) error {
	if err := c.emitExpr(v.Src); err != nil {
		return err
	}
	src := v.Src.Type()
	dst := v.DstTy
	srcVT, err := wasmValType(src, c.mctx.enums)
	if err != nil {
		return err
	}
	dstVT, err := wasmValType(dst, c.mctx.enums)
	if err != nil {
		return err
	}

	if srcVT == dstVT {
		if dstVT == valI32 && dst.IsInteger() {
			c.maskNarrowInt(dst)
		}
		return nil
	}

	switch {
	case srcVT == valF32 && dstVT == valI32:
		if dst.IsSigned() {
			c.code.WriteByte(0xA8) // i32.trunc_f32_s
		} else {
			c.code.WriteByte(0xA9) // i32.trunc_f32_u
		}
		c.maskNarrowInt(dst)
	case srcVT == valF32 && dstVT == valI64:
		if dst.IsSigned() {
			c.code.WriteByte(0xAE)
		} else {
			c.code.WriteByte(0xAF)
		}
	case srcVT == valF64 && dstVT == valI32:
		if dst.IsSigned() {
			c.code.WriteByte(0xAA) // i32.trunc_f64_s
		} else {
			c.code.WriteByte(0xAB) // i32.trunc_f64_u
		}
		c.maskNarrowInt(dst)
	case srcVT == valF64 && dstVT == valI64:
		if dst.IsSigned() {
			c.code.WriteByte(0xB0)
		} else {
			c.code.WriteByte(0xB1)
		}
	case srcVT == valF32 && dstVT == valF64:
		c.code.WriteByte(0xBB) // f64.promote_f32
	case srcVT == valF64 && dstVT == valF32:
		c.code.WriteByte(0xB6) // f32.demote_f64
	case srcVT == valI32 && dstVT == valF32:
		if src.IsSigned() {
			c.code.WriteByte(0xB2)
		} else {
			c.code.WriteByte(0xB3)
		}
	case srcVT == valI64 && dstVT == valF32:
		if src.IsSigned() {
			c.code.WriteByte(0xB4)
		} else {
			c.code.WriteByte(0xB5)
		}
	case srcVT == valI32 && dstVT == valF64:
		if src.IsSigned() {
			c.code.WriteByte(0xB7) // f64.convert_i32_s
		} else {
			c.code.WriteByte(0xB8) // f64.convert_i32_u
		}
	case srcVT == valI64 && dstVT == valF64:
		if src.IsSigned() {
			c.code.WriteByte(0xB9)
		} else {
			c.code.WriteByte(0xBA)
		}
	case srcVT == valI64 && dstVT == valI32:
		c.code.WriteByte(0xA7) // i32.wrap_i64
		c.maskNarrowInt(dst)
	case srcVT == valI32 && dstVT == valI64:
		if src.IsSigned() {
			c.code.WriteByte(0xAC) // i64.extend_i32_s
		} else {
			c.code.WriteByte(0xAD) // i64.extend_i32_u
		}
	}
	return nil
}

func (c *fnCompiler) emitFieldGet(v *ir.FieldGet) error {
	bt := v.Base.Type()
	switch bt.Kind {
	case ir.TypeVec4f:
		lane, ok := vec4Lane(v.Field)
		if !ok {
			return fmt.Errorf("unknown vec4f lane .%s", v.Field)
		}
		if err := c.emitExpr(v.Base); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Extract)
		c.code.WriteByte(lane)
		return nil
	case ir.TypeVec4i:
		lane, ok := vec4Lane(v.Field)
		if !ok {
			return fmt.Errorf("unknown vec4i lane .%s", v.Field)
		}
		if err := c.emitExpr(v.Base); err != nil {
			return err
		}
		c.emitSIMD(simdI32x4Extract)
		c.code.WriteByte(lane)
		return nil
	case ir.TypeSlice, ir.TypeStr:
		if err := c.emitExpr(v.Base); err != nil {
			return err
		}
		if v.Field == "ptr" {
			c.code.WriteByte(0xA7)
			return nil
		}
		if v.Field == "len" {
			c.emitI64Const(32)
			c.code.WriteByte(0x88)
			c.code.WriteByte(0xA7)
			return nil
		}
		return fmt.Errorf("slice/str has no field .%s", v.Field)
	case ir.TypeOptional:
		if v.Field == "has_val" {
			return c.emitOptHasVal(v.Base, false)
		}
		if v.Field == "val" {
			if bt.Elem == nil {
				return fmt.Errorf("optional missing element type for .val")
			}
			switch bt.Elem.Kind {
			case ir.TypeFid, ir.TypeIdx, ir.TypePtr, ir.TypeRef, ir.TypeSlice, ir.TypeStr:
				return c.emitExpr(v.Base)
			}
			ovt, err := wasmValType(bt, c.mctx.enums)
			if err != nil {
				return err
			}
			if ovt == valI64 {
				// Packed 32-bit scalar optional: (val << 32) | has_val.
				if err := c.emitExpr(v.Base); err != nil {
					return err
				}
				c.emitI64Const(32)
				c.code.WriteByte(0x88) // i64.shr_u
				c.code.WriteByte(0xA7) // i32.wrap_i64
				if bt.Elem.Kind == ir.TypeF32 {
					c.code.WriteByte(0xBE) // f32.reinterpret_i32
				} else {
					c.maskNarrowInt(*bt.Elem)
				}
				return nil
			}
			// 16-byte arena cell { has_val: i32 @ 0, val: T @ 8 }.
			return c.emitTypedLoad(bt.Elem.Kind, v.Base, 8, *bt.Elem)
		}
		return fmt.Errorf("optional has no field .%s", v.Field)
	case ir.TypeResult:
		wide := isWideResultType(bt, c.mctx.enums)
		if v.Field == "err" {
			if wide {
				return c.emitTypedLoad(ir.TypeI32, v.Base, 8, ir.TyI32)
			}
			if err := c.emitExpr(v.Base); err != nil {
				return err
			}
			c.code.WriteByte(0xA7) // i32.wrap_i64
			return nil
		}
		if v.Field == "val" {
			if bt.Elem == nil || bt.Elem.Kind == ir.TypeVoid {
				return nil
			}
			if wide {
				return c.emitTypedLoad(bt.Elem.Kind, v.Base, 0, *bt.Elem)
			}
			if err := c.emitExpr(v.Base); err != nil {
				return err
			}
			c.emitI64Const(32)
			c.code.WriteByte(0x88) // i64.shr_u
			c.code.WriteByte(0xA7) // i32.wrap_i64
			if bt.Elem.Kind == ir.TypeF32 {
				c.code.WriteByte(0xBE) // f32.reinterpret_i32
			} else {
				c.maskNarrowInt(*bt.Elem)
			}
			return nil
		}
		return fmt.Errorf("result has no field .%s", v.Field)
	}

	// Payload enum match extraction lowered as FieldGet(FieldGet(FieldGet(enumVal, "payload"), variant), field).
	if fgV, ok := v.Base.(*ir.FieldGet); ok {
		if fgP, ok2 := fgV.Base.(*ir.FieldGet); ok2 && fgP.Field == "payload" && fgP.Base.Type().Kind == ir.TypeEnum {
			ed := c.mctx.enums[fgP.Base.Type().Name]
			if ed == nil {
				return fmt.Errorf("unknown enum %s", fgP.Base.Type())
			}
			f, ok := ed.Member(fgV.Field, v.Field)
			if !ok {
				return fmt.Errorf("unknown payload field %s.%s.%s", ed.Name, fgV.Field, v.Field)
			}
			return c.emitTypedLoad(f.Type.Kind, fgP.Base, ed.PayloadOffset()+f.Offset, f.Type)
		}
	}

	off := v.Offset
	kind := v.Ty.Kind
	if sd := c.resolveStructDef(bt); sd != nil {
		if fl, ok := sd.ByName[v.Field]; ok {
			off = fl.Offset
			kind = fl.Type.Kind
		}
	} else if bt.Kind == ir.TypeEnum && off == 0 {
		if ed := c.mctx.enums[bt.Name]; ed != nil && ed.HasPayload {
			for _, vr := range ed.Variants {
				for _, fl := range vr.PayloadFields {
					if fl.Name == v.Field {
						off = fl.Offset
						kind = fl.Type.Kind
						break
					}
				}
			}
		}
	}
	// A direct scalar projection such as scan(buf).ok leaves no address
	// into the returned record on the stack. Reclaim the private call's
	// temporaries immediately, just as we do after a by-value copy.
	// References, slices and nested records can still borrow that storage.
	_, call := v.Base.(*ir.Call)
	scalar := v.Ty.Kind == ir.TypeBool || (v.Ty.IsNumeric() && !v.Ty.Is128Bit())
	if call && bt.Kind == ir.TypeStruct && scalar && c.mctx.privateFrames[c.fn.Name] {
		saved := c.allocTemp(valI32)
		c.emitGlobalGet(c.mctx.arenaGlobalIdx)
		c.emitLocalSet(saved)
		if err := c.emitTypedLoad(kind, v.Base, off, v.Ty); err != nil {
			return err
		}
		c.emitLocalGet(saved)
		c.emitGlobalSet(c.mctx.arenaGlobalIdx)
		return nil
	}
	return c.emitTypedLoad(kind, v.Base, off, v.Ty)
}

func vec4Lane(name string) (byte, bool) {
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

func (c *fnCompiler) emitIndexGet(v *ir.IndexGet) error {
	bt := v.Base.Type()
	if bt.IsVector() || bt.IsMask() {
		return c.emitPortableIndexGet(v)
	}
	var elemTy ir.Type
	switch bt.Kind {
	case ir.TypeSlice, ir.TypeArray, ir.TypePtr:
		if bt.Elem != nil {
			elemTy = *bt.Elem
		} else {
			elemTy = v.Ty
		}
	case ir.TypeStr:
		elemTy = ir.TyU8
	default:
		return fmt.Errorf("IndexGet unsupported on %s", bt)
	}
	addr, err := c.indexAddress(v.Base, v.Index, elemTy, v.CheckElided)
	if err != nil {
		return err
	}
	return c.emitTypedLoad(elemTy.Kind, addr, 0, v.Ty)
}

// A 64-bit subscript must fit before it is narrowed to a wasm32 offset.
// Otherwise an out-of-range index such as 2^32 aliases the first element.
func (c *fnCompiler) emitSubscript(index ir.Expr) error {
	vt, err := wasmValType(index.Type(), c.mctx.enums)
	if err != nil {
		return err
	}
	if vt != valI64 {
		return c.emitExprAsI32(index)
	}
	if err := c.emitExpr(index); err != nil {
		return err
	}
	tmp := c.allocTemp(valI64)
	c.emitLocalTee(tmp)
	c.emitI64Const(0xffffffff)
	c.code.WriteByte(0x56)                          // i64.gt_u
	c.code.Write([]byte{0x04, valVoid, 0x00, 0x0B}) // if unreachable end
	c.emitLocalGet(tmp)
	c.code.WriteByte(0xA7) // i32.wrap_i64
	return nil
}

// Loads, stores and borrows must evaluate the base and the subscript once
// and apply the same bound and the same target-specific stride.
func (c *fnCompiler) indexAddress(base, index ir.Expr, elemTy ir.Type, elided bool) (*rawLocalAddrExpr, error) {
	bt := base.Type()
	elemSz, _, ok := ir.TypeSizeAlign(elemTy, 4, c.mctx.structs, c.mctx.enums)
	if !ok {
		return nil, fmt.Errorf("IndexGet unknown element size for %s", elemTy)
	}

	addrTmp := c.allocTemp(valI32)
	if bt.Kind == ir.TypeSlice || bt.Kind == ir.TypeStr {
		baseTmp := c.allocTemp(valI64)
		ptrTmp := c.allocTemp(valI32)
		idxTmp := c.allocTemp(valI32)
		if err := c.emitExpr(base); err != nil {
			return nil, err
		}
		c.emitLocalTee(baseTmp)
		c.code.WriteByte(0xA7) // ptr
		c.emitLocalSet(ptrTmp)
		if err := c.emitSubscript(index); err != nil {
			return nil, err
		}
		c.emitLocalTee(idxTmp)
		if !elided {
			c.emitLocalGet(baseTmp)
			c.emitI64Const(32)
			c.code.WriteByte(0x88) // i64.shr_u (len)
			c.code.WriteByte(0xA7) // i32.wrap_i64
			c.code.WriteByte(0x4F) // i32.ge_u
			c.code.Write([]byte{0x04, valVoid, 0x00, 0x0B})
			c.emitLocalGet(idxTmp)
		}
		if elemSz > 1 {
			c.emitI32Const(int32(elemSz))
			c.code.WriteByte(0x6C)
		}
		c.emitLocalGet(ptrTmp)
		c.code.WriteByte(0x6A)
		c.emitLocalSet(addrTmp)
	} else {
		if err := c.emitExprAsI32(base); err != nil {
			return nil, err
		}
		idxTmp := c.allocTemp(valI32)
		if err := c.emitSubscript(index); err != nil {
			return nil, err
		}
		c.emitLocalTee(idxTmp)
		if !elided && bt.Kind == ir.TypeArray {
			c.emitI32Const(int32(bt.ArrayLen))
			c.code.WriteByte(0x4F) // i32.ge_u
			c.code.Write([]byte{0x04, valVoid, 0x00, 0x0B})
			c.emitLocalGet(idxTmp)
		}
		if elemSz > 1 {
			c.emitI32Const(int32(elemSz))
			c.code.WriteByte(0x6C)
		}
		c.code.WriteByte(0x6A)
		c.emitLocalSet(addrTmp)
	}

	return &rawLocalAddrExpr{localID: addrTmp}, nil
}

func (c *fnCompiler) emitStructLit(v *ir.StructLit) error {
	sd := c.mctx.structs[v.StructName]
	if sd == nil {
		return fmt.Errorf("unknown struct %q in StructLit", v.StructName)
	}
	ptrLoc := c.emitArenaBumpConst(sd.Size)

	// Zero-fill struct bytes
	c.emitLocalGet(ptrLoc)
	c.emitI32Const(0)
	c.emitI32Const(int32(sd.Size))
	c.code.Write([]byte{0xFC, 0x0B, 0x00}) // memory.fill

	explicit := make(map[string]ir.Expr, len(v.Fields))
	for _, f := range v.Fields {
		explicit[f.Name] = f.Val
	}

	baseRef := &rawLocalAddrExpr{localID: ptrLoc}
	for _, fl := range sd.Fields {
		if val, ok := explicit[fl.Name]; ok {
			if err := c.emitTypedStore(fl.Type.Kind, baseRef, fl.Offset, val); err != nil {
				return err
			}
			continue
		}
		if fl.HasDefault {
			if len(fl.DefaultBytes) > 0 {
				off := c.mctx.internData(fl.DefaultBytes)
				c.emitLocalGet(ptrLoc)
				if fl.Offset > 0 {
					c.emitI32Const(int32(fl.Offset))
					c.code.WriteByte(0x6A)
				}
				c.emitI32Const(int32(off))
				c.emitI32Const(int32(len(fl.DefaultBytes)))
				c.code.Write([]byte{0xFC, 0x0A, 0x00, 0x00}) // memory.copy
			} else if fl.DefaultU64 != 0 {
				defExpr := &ir.ConstInt{Ty: fl.Type, Val: fl.DefaultU64}
				if err := c.emitTypedStore(fl.Type.Kind, baseRef, fl.Offset, defExpr); err != nil {
					return err
				}
			}
		}
	}
	c.emitLocalGet(ptrLoc)
	return nil
}

func (c *fnCompiler) emitTupleLit(v *ir.TupleLit) error {
	fields, sz, _, ok := ir.TupleLayout(v.Ty, 4, c.mctx.structs, c.mctx.enums)
	if !ok {
		return fmt.Errorf("TupleLit invalid type %s", v.Ty)
	}
	ptrLoc := c.emitArenaBumpConst(sz)
	c.emitLocalGet(ptrLoc)
	c.emitI32Const(0)
	c.emitI32Const(int32(sz))
	c.code.Write([]byte{0xFC, 0x0B, 0x00}) // memory.fill
	baseRef := &rawLocalAddrExpr{localID: ptrLoc}
	for i, el := range v.Elems {
		if i >= len(fields) {
			break
		}
		if err := c.emitTypedStore(fields[i].Type.Kind, baseRef, fields[i].Offset, el); err != nil {
			return err
		}
	}
	c.emitLocalGet(ptrLoc)
	return nil
}

func (c *fnCompiler) emitTupleGet(v *ir.TupleGet) error {
	off := v.Offset
	if fields, _, _, ok := ir.TupleLayout(v.Base.Type(), 4, c.mctx.structs, c.mctx.enums); ok && int(v.Index) < len(fields) {
		off = fields[v.Index].Offset
	}
	return c.emitTypedLoad(v.Ty.Kind, v.Base, off, v.Ty)
}

func (c *fnCompiler) emitArrayLit(v *ir.ArrayLit) error {
	sz, _, ok := ir.TypeSizeAlign(v.Ty, 4, c.mctx.structs, c.mctx.enums)
	if !ok || v.Ty.Elem == nil {
		return fmt.Errorf("ArrayLit invalid type %s", v.Ty)
	}
	elemTy := *v.Ty.Elem
	elemSz, _, _ := ir.TypeSizeAlign(elemTy, 4, c.mctx.structs, c.mctx.enums)
	ptrLoc := c.emitArenaBumpConst(sz)
	baseRef := &rawLocalAddrExpr{localID: ptrLoc}
	for i, el := range v.Elems {
		if err := c.emitTypedStore(elemTy.Kind, baseRef, uint32(i)*elemSz, el); err != nil {
			return err
		}
	}
	c.emitLocalGet(ptrLoc)
	return nil
}

func (c *fnCompiler) emitMakeEnum(v *ir.MakeEnum) error {
	ed := c.mctx.enums[v.EnumName]
	if ed == nil || !ed.HasPayload {
		if v.Ty.Repr == ir.TypeU64 || v.Ty.Repr == ir.TypeI64 {
			c.emitI64Const(v.Tag)
		} else {
			c.emitI32Const(int32(v.Tag))
		}
		return nil
	}
	ptrLoc := c.emitArenaBumpConst(ed.Size)
	baseRef := &rawLocalAddrExpr{localID: ptrLoc}
	// Zero-fill + store tag
	c.emitLocalGet(ptrLoc)
	c.emitI32Const(0)
	c.emitI32Const(int32(ed.Size))
	c.code.Write([]byte{0xFC, 0x0B, 0x00})

	tagTy := ir.Type{Kind: ed.Repr}
	if err := c.emitTypedStore(ed.Repr, baseRef, 0, &ir.ConstInt{Ty: tagTy, Val: uint64(v.Tag)}); err != nil {
		return err
	}
	ev, ok := ed.ByName[v.Variant]
	if !ok {
		return fmt.Errorf("unknown variant %s.%s", ed.Name, v.Variant)
	}
	fields := ev.Members()
	if len(fields) != len(v.Payload) {
		return fmt.Errorf("wrong number of fields for %s.%s", ed.Name, v.Variant)
	}
	for i, pExpr := range v.Payload {
		f := fields[i]
		if err := c.emitTypedStore(f.Type.Kind, baseRef, ed.PayloadOffset()+f.Offset, pExpr); err != nil {
			return err
		}
	}
	c.emitLocalGet(ptrLoc)
	return nil
}

func (c *fnCompiler) emitTagOf(v *ir.TagOf) error {
	vt := v.Val.Type()
	if vt.Kind == ir.TypeEnum {
		if ed := c.mctx.enums[vt.Name]; ed != nil && ed.HasPayload {
			return c.emitTypedLoad(ed.Repr, v.Val, 0, v.Ty)
		}
	}
	return c.emitExpr(v.Val)
}

// A range endpoint saturates at length, while a single index must trap.
// Select on the original integer width so 2^32+k does not become k.
func (c *fnCompiler) emitRangeEnd(ex ir.Expr, length uint32) error {
	vt, err := wasmValType(ex.Type(), c.mctx.enums)
	if err != nil {
		return err
	}
	if err := c.emitExpr(ex); err != nil {
		return err
	}
	tmp := c.allocTemp(vt)
	c.emitLocalTee(tmp)
	if vt == valI64 {
		c.code.WriteByte(0xA7)
	} // candidate low word
	c.emitLocalGet(length)
	c.emitLocalGet(tmp)
	c.emitLocalGet(length)
	if vt == valI64 {
		c.code.WriteByte(0xAD) // i64.extend_i32_u
		c.code.WriteByte(0x58) // i64.le_u
	} else {
		c.code.WriteByte(0x4D) // i32.le_u
	}
	c.code.WriteByte(0x1B) // select
	return nil
}

func (c *fnCompiler) emitSliceSub(v *ir.SliceSub) error {
	st := v.Type()
	var elemSz uint32 = 1
	if st.Kind == ir.TypeSlice && st.Elem != nil {
		if sz, _, ok := ir.TypeSizeAlign(*st.Elem, 4, c.mctx.structs, c.mctx.enums); ok && sz > 0 {
			elemSz = sz
		}
	}
	slTmp := c.allocTemp(valI64)
	startTmp := c.allocTemp(valI32)
	endTmp := c.allocTemp(valI32)

	if err := c.emitExpr(v.Slice); err != nil {
		return err
	}
	if v.Slice.Type().Kind == ir.TypeArray {
		c.code.WriteByte(0xAD) // i64.extend_i32_u: fixed array evaluates to i32 linear address
	}
	c.emitLocalSet(slTmp)

	length := c.allocTemp(valI32)
	if t := v.Slice.Type(); t.Kind == ir.TypeArray {
		c.emitI32Const(int32(t.ArrayLen))
	} else {
		c.emitLocalGet(slTmp)
		c.emitI64Const(32)
		c.code.WriteByte(0x88) // i64.shr_u
		c.code.WriteByte(0xA7) // i32.wrap_i64
	}
	c.emitLocalSet(length)
	if v.IsFullArrayView() {
		c.emitI32Const(0)
	} else if err := c.emitRangeEnd(v.Start, length); err != nil {
		return err
	}
	c.emitLocalSet(startTmp)

	if v.UsesBaseLength() || v.IsFullArrayView() {
		c.emitLocalGet(length)
	} else {
		if err := c.emitRangeEnd(v.End, length); err != nil {
			return err
		}
		c.emitLocalTee(endTmp)
		c.emitLocalGet(startTmp)
		c.emitLocalGet(endTmp)
		c.emitLocalGet(startTmp)
		c.code.WriteByte(0x4F) // i32.ge_u
		c.code.WriteByte(0x1B) // max(end, start)
	}
	c.emitLocalSet(endTmp)

	// newLen = end - start
	c.emitLocalGet(endTmp)
	c.emitLocalGet(startTmp)
	c.code.WriteByte(0x6B) // i32.sub
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	c.emitI64Const(32)
	c.code.WriteByte(0x86) // i64.shl

	// newPtr = ptr + start * elemSz
	c.emitLocalGet(slTmp)
	c.code.WriteByte(0xA7) // i32.wrap_i64
	c.emitLocalGet(startTmp)
	if elemSz > 1 {
		c.emitI32Const(int32(elemSz))
		c.code.WriteByte(0x6C)
	}
	c.code.WriteByte(0x6A) // i32.add
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	c.code.WriteByte(0x84) // i64.or
	return nil
}

func (c *fnCompiler) emitSimdOp(v *ir.SimdOp) error {
	if isPortableWasmSimdOp(v) {
		return c.emitPortableSimdOp(v)
	}
	isInt := v.Ty.Kind == ir.TypeVec4i || (len(v.Args) > 0 && v.Args[0].Type().Kind == ir.TypeVec4i)
	switch v.Op {
	case "splat":
		if len(v.Args) == 4 {
			return c.emitSimdMake4(v.Args, isInt)
		}
		if len(v.Args) != 1 {
			return fmt.Errorf("simd splat expects 1 or 4 args, got %d", len(v.Args))
		}
		switch v.Ty.Kind {
		case ir.TypeVec16u8:
			if err := c.emitExprCoerced(v.Args[0], ir.TyU8); err != nil {
				return err
			}
			c.emitSIMD(simdI8x16Splat)
		case ir.TypeVec4i:
			if err := c.emitExprCoerced(v.Args[0], ir.TyI32); err != nil {
				return err
			}
			c.emitSIMD(simdI32x4Splat)
		default:
			if err := c.emitExprCoerced(v.Args[0], ir.TyF32); err != nil {
				return err
			}
			c.emitSIMD(simdF32x4Splat)
		}
	case "make", "vec4f", "vec4i":
		if len(v.Args) != 4 {
			return fmt.Errorf("simd %s expects 4 lane args, got %d", v.Op, len(v.Args))
		}
		return c.emitSimdMake4(v.Args, v.Ty.Kind == ir.TypeVec4i)
	case "load":
		loadKind := v.Ty.Kind
		if loadKind != ir.TypeVec4i && loadKind != ir.TypeVec16u8 {
			loadKind = ir.TypeVec4f
		}
		if len(v.Args) == 1 {
			return c.emitTypedLoad(loadKind, v.Args[0], 0, v.Ty)
		}
		if len(v.Args) == 2 {
			// load(baseAddrOrSlice, byteOffset)
			if v.Args[0].Type().Kind == ir.TypeSlice {
				if err := c.emitExpr(v.Args[0]); err != nil {
					return err
				}
				c.code.WriteByte(0xA7)
			} else {
				if err := c.emitExprAsI32(v.Args[0]); err != nil {
					return err
				}
			}
			if err := c.emitExprAsI32(v.Args[1]); err != nil {
				return err
			}
			c.code.WriteByte(0x6A) // i32.add
			c.emitSIMD(simdV128Load)
			writeULEB(&c.code, 0)
			writeULEB(&c.code, 0)
			return nil
		}
		return fmt.Errorf("simd load expects 1 or 2 args")
	case "store":
		if len(v.Args) != 2 {
			return fmt.Errorf("simd store expects (addr, vec)")
		}
		storeKind := v.Args[1].Type().Kind
		if storeKind != ir.TypeVec4i && storeKind != ir.TypeVec16u8 {
			storeKind = ir.TypeVec4f
		}
		return c.emitTypedStore(storeKind, v.Args[0], 0, v.Args[1])
	case "add":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4Add)
		} else {
			c.emitSIMD(simdF32x4Add)
		}
	case "sub":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4Sub)
		} else {
			c.emitSIMD(simdF32x4Sub)
		}
	case "mul":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4Mul)
		} else {
			c.emitSIMD(simdF32x4Mul)
		}
	case "div":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Div)
	case "fma":
		// a * b + c
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Mul)
		if err := c.emitExpr(v.Args[2]); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Add)
	case "min":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4MinS)
		} else {
			c.emitSIMD(simdF32x4Min)
		}
	case "max":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4MaxS)
		} else {
			c.emitSIMD(simdF32x4Max)
		}
	case "abs":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4Abs)
		} else {
			c.emitSIMD(simdF32x4Abs)
		}
	case "sqrt":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Sqrt)
	case "neg":
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4Neg)
		} else {
			c.emitSIMD(simdF32x4Neg)
		}
	case "clamp":
		if len(v.Args) != 3 {
			return fmt.Errorf("simd clamp expects (x, lo, hi)")
		}
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4MaxS)
		} else {
			c.emitSIMD(simdF32x4Max)
		}
		if err := c.emitExpr(v.Args[2]); err != nil {
			return err
		}
		if isInt {
			c.emitSIMD(simdI32x4MinS)
		} else {
			c.emitSIMD(simdF32x4Min)
		}
	case "hsum":
		if len(v.Args) != 1 {
			return fmt.Errorf("simd hsum expects 1 arg")
		}
		vtTmp := c.allocTemp(valV128)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		c.emitLocalSet(vtTmp)
		isIntArg := v.Args[0].Type().Kind == ir.TypeVec4i || v.Ty.IsInteger()
		extOp := simdF32x4Extract
		addOp := byte(0x92) // f32.add
		if isIntArg {
			extOp = simdI32x4Extract
			addOp = 0x6A // i32.add
		}
		c.emitLocalGet(vtTmp)
		c.emitSIMD(extOp)
		c.code.WriteByte(0)
		c.emitLocalGet(vtTmp)
		c.emitSIMD(extOp)
		c.code.WriteByte(1)
		c.code.WriteByte(addOp)
		c.emitLocalGet(vtTmp)
		c.emitSIMD(extOp)
		c.code.WriteByte(2)
		c.emitLocalGet(vtTmp)
		c.emitSIMD(extOp)
		c.code.WriteByte(3)
		c.code.WriteByte(addOp)
		c.code.WriteByte(addOp)
	case "lane0", "lane1", "lane2", "lane3":
		if len(v.Args) != 1 {
			return fmt.Errorf("simd %s expects 1 arg", v.Op)
		}
		lane := byte(v.Op[4] - '0')
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		switch v.Args[0].Type().Kind {
		case ir.TypeVec4i:
			c.emitSIMD(simdI32x4Extract)
		case ir.TypeVec16u8:
			c.emitSIMD(simdI8x16ExtractU)
		default:
			c.emitSIMD(simdF32x4Extract)
		}
		c.code.WriteByte(lane)
	case "dot":
		// 4-lane f32 dot product: p = f32x4.mul(a, b); return (p[0]+p[1]) + (p[2]+p[3])
		prodTmp := c.allocTemp(valV128)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExpr(v.Args[1]); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Mul)
		c.emitLocalSet(prodTmp)

		c.emitLocalGet(prodTmp)
		c.emitSIMD(simdF32x4Extract)
		c.code.WriteByte(0)
		c.emitLocalGet(prodTmp)
		c.emitSIMD(simdF32x4Extract)
		c.code.WriteByte(1)
		c.code.WriteByte(0x92) // f32.add

		c.emitLocalGet(prodTmp)
		c.emitSIMD(simdF32x4Extract)
		c.code.WriteByte(2)
		c.emitLocalGet(prodTmp)
		c.emitSIMD(simdF32x4Extract)
		c.code.WriteByte(3)
		c.code.WriteByte(0x92) // f32.add

		c.code.WriteByte(0x92) // f32.add
	case "swizzle":
		// Args[0] = vec4, Args[1..4] = ConstInt lane indices 0..3
		if len(v.Args) != 5 {
			return fmt.Errorf("simd swizzle expects (vec, l0, l1, l2, l3)")
		}
		if err := c.emitExpr(v.Args[0]); err != nil {
			return err
		}
		// Duplicate vec on stack as second shuffle source
		vTmp := c.allocTemp(valV128)
		c.emitLocalTee(vTmp)
		c.emitLocalGet(vTmp)
		c.emitSIMD(simdI8x16Shuffle)
		for i := 1; i <= 4; i++ {
			ci, ok := v.Args[i].(*ir.ConstInt)
			if !ok {
				return fmt.Errorf("simd swizzle lane %d must be ConstInt", i)
			}
			lane := byte(ci.Val & 3)
			c.code.Write([]byte{lane * 4, lane*4 + 1, lane*4 + 2, lane*4 + 3})
		}
	default:
		return fmt.Errorf("unsupported SimdOp %q", v.Op)
	}
	return nil
}

func (c *fnCompiler) emitSimdMake4(args []ir.Expr, isInt bool) error {
	// Fast path: all 4 lanes are compile-time constants -> single v128.const!
	if !isInt {
		var imm [16]byte
		allConst := true
		for i := 0; i < 4; i++ {
			if cf, ok := args[i].(*ir.ConstFloat); ok {
				binary.LittleEndian.PutUint32(imm[i*4:], math.Float32bits(float32(cf.Val)))
			} else {
				allConst = false
				break
			}
		}
		if allConst {
			c.emitSIMD(simdV128Const)
			c.code.Write(imm[:])
			return nil
		}
		if err := c.emitExprCoerced(args[0], ir.TyF32); err != nil {
			return err
		}
		c.emitSIMD(simdF32x4Splat)
		for lane := byte(1); lane < 4; lane++ {
			if err := c.emitExprCoerced(args[lane], ir.TyF32); err != nil {
				return err
			}
			c.emitSIMD(simdF32x4Replace)
			c.code.WriteByte(lane)
		}
		return nil
	}

	var imm [16]byte
	allConst := true
	for i := 0; i < 4; i++ {
		if ci, ok := args[i].(*ir.ConstInt); ok {
			binary.LittleEndian.PutUint32(imm[i*4:], uint32(ci.Val))
		} else {
			allConst = false
			break
		}
	}
	if allConst {
		c.emitSIMD(simdV128Const)
		c.code.Write(imm[:])
		return nil
	}
	if err := c.emitExprCoerced(args[0], ir.TyI32); err != nil {
		return err
	}
	c.emitSIMD(simdI32x4Splat)
	for lane := byte(1); lane < 4; lane++ {
		if err := c.emitExprCoerced(args[lane], ir.TyI32); err != nil {
			return err
		}
		c.emitSIMD(simdI32x4Replace)
		c.code.WriteByte(lane)
	}
	return nil
}

func (c *fnCompiler) emitMathUnary(v *ir.MathUnary) error {
	if err := c.emitExpr(v.Arg); err != nil {
		return err
	}
	switch v.Op {
	case "f32_sqrt":
		c.strictFloat(valF32, 0x91, true)
	case "f32_abs":
		c.code.WriteByte(0x8B)
	case "f32_bits":
		c.code.WriteByte(0xBC) // i32.reinterpret_f32
	case "f32_from_bits":
		c.code.WriteByte(0xBE) // f32.reinterpret_i32
	case "f64_sqrt":
		c.strictFloat(valF64, 0x9F, true)
	case "f64_abs":
		c.code.WriteByte(0x99)
	case "f64_bits":
		c.code.WriteByte(0xBD) // i64.reinterpret_f64
	case "f64_from_bits":
		c.code.WriteByte(0xBF) // f64.reinterpret_i64
	default:
		return fmt.Errorf("unknown MathUnary %q", v.Op)
	}
	return nil
}

func (c *fnCompiler) emitMathBinary(v *ir.MathBinary) error {
	if err := c.emitExpr(v.A); err != nil {
		return err
	}
	if err := c.emitExpr(v.B); err != nil {
		return err
	}
	switch v.Op {
	case "f32_min":
		c.code.WriteByte(0x96)
	case "f32_max":
		c.code.WriteByte(0x97)
	case "f64_min":
		c.code.WriteByte(0xA4)
	case "f64_max":
		c.code.WriteByte(0xA5)
	default:
		return fmt.Errorf("unknown MathBinary %q", v.Op)
	}
	return nil
}

func (c *fnCompiler) emitTryExpr(v *ir.TryExpr) error {
	opTy := v.Operand.Type()
	if ir.IsTypedErrorResult(opTy) || ir.IsTypedErrorResult(c.fn.Ret) {
		return c.emitTypedTryExpr(v)
	}
	resTmp := c.allocTemp(valI64)
	opWide := isWideResultType(opTy, c.mctx.enums) || (opTy.Elem == nil && isWideResultOk(v.Ty, c.mctx.enums))
	callerWide := isWideResultType(c.fn.Ret, c.mctx.enums)
	if opWide {
		ptrLoc := c.allocTemp(valI32)
		errLoc := c.allocTemp(valI32)
		if err := c.emitExpr(v.Operand); err != nil {
			return err
		}
		c.code.WriteByte(0xA7) // i32.wrap_i64 (boxed slot pointer)
		c.emitLocalTee(ptrLoc)
		c.code.Write([]byte{0x28, 0x02, 0x08}) // i32.load offset=8 (err)
		c.emitLocalTee(errLoc)
		c.code.Write([]byte{0x04, valVoid}) // if err != 0 -> propagate failure
		c.pushLabel(lblOther)
		if err := c.emitAllReturnCleanup(true, nil); err != nil {
			return err
		}
		if callerWide {
			c.emitLocalGet(ptrLoc)
			c.code.WriteByte(0xAD) // i64.extend_i32_u
		} else {
			c.emitLocalGet(errLoc)
			c.code.WriteByte(0xAD) // i64.extend_i32_u
		}
		c.code.WriteByte(0x0F) // return
		c.popLabel()
		c.code.WriteByte(0x0B)
		if v.Ty.Kind == ir.TypeVoid {
			return nil
		}
		c.emitLocalGet(ptrLoc)
		if v.Ty.Kind == ir.TypeF64 {
			c.code.Write([]byte{0x2B, 0x03, 0x00}) // f64.load offset=0
		} else {
			c.code.Write([]byte{0x29, 0x03, 0x00}) // i64.load offset=0
		}
		return nil
	}
	if err := c.emitExpr(v.Operand); err != nil {
		return err
	}
	c.emitLocalTee(resTmp)
	c.code.WriteByte(0xA7)              // i32.wrap_i64 (low 32 bits = err)
	c.code.Write([]byte{0x04, valVoid}) // if err != 0 -> propagate failure
	c.pushLabel(lblOther)
	if err := c.emitAllReturnCleanup(true, nil); err != nil {
		return err
	}
	if callerWide {
		errLoc := c.allocTemp(valI32)
		slotLoc := c.allocTemp(valI32)
		c.emitLocalGet(resTmp)
		c.code.WriteByte(0xA7)
		c.emitLocalSet(errLoc)
		c.emitBoxWideResultErr(errLoc, slotLoc)
	} else {
		c.emitLocalGet(resTmp)
		c.emitI64Const(0xFFFFFFFF)
		c.code.WriteByte(0x83) // i64.and (keep only error code)
	}
	c.code.WriteByte(0x0F) // return
	c.popLabel()
	c.code.WriteByte(0x0B)

	// Unwrap Ok value from upper 32 bits
	if v.Ty.Kind == ir.TypeVoid {
		return nil
	}
	c.emitLocalGet(resTmp)
	c.emitI64Const(32)
	c.code.WriteByte(0x88) // i64.shr_u
	vt, err := wasmValType(v.Ty, c.mctx.enums)
	if err != nil {
		return err
	}
	switch vt {
	case valI32:
		c.code.WriteByte(0xA7)
		c.maskNarrowInt(v.Ty)
	case valF32:
		c.code.WriteByte(0xA7)
		c.code.WriteByte(0xBE) // f32.reinterpret_i32
	}
	return nil
}

func isBuiltinCall(name string) bool {
	if isPrimitiveCall(name) {
		return true
	}
	if strings.HasSuffix(name, ".as_bytes") {
		return true
	}
	switch name {
	case "__kd_arena_alloc", "arena_alloc",
		"Arena.alloc", "&mut Arena.alloc", "Arena.buf", "&mut Arena.buf",
		"arena.alloc", "&mut arena.alloc", "arena.buf", "&mut arena.buf",
		"__kd_arena_alloc_slice",
		"Arena.alloc_slice", "&mut Arena.alloc_slice", "arena.alloc_slice", "&mut arena.alloc_slice",
		"assert", "some",
		"wire::get_u16_le", "wire::get_u32_le", "wire::get_u64_le", "wire::get_f32_le",
		"wire::get_u16_be", "wire::get_u32_be", "wire::get_u64_be",
		"wire::put_u16_le", "wire::put_u32_le", "wire::put_u64_le", "wire::put_f32_le",
		"wire::put_u16_be", "wire::put_u32_be", "wire::put_u64_be":
		return true
	default:
		return false
	}
}

func (c *fnCompiler) emitScalarMath(op string, v *ir.Call) error {
	host := hostMathSymbol(op)
	dst := v.Ty
	if host == "" && dst.IsFloat() {
		// Share the native instructions with the typed math MIR nodes.
		arg := func(i int) ir.Expr {
			x := v.Args[i]
			if x.Type().Kind != dst.Kind {
				return &ir.Cast{Src: x, DstTy: dst}
			}
			return x
		}
		name := dst.Kind.String() + "_" + op
		if len(v.Args) == 1 {
			return c.emitMathUnary(&ir.MathUnary{Op: name, Arg: arg(0), Ty: dst})
		}
		return c.emitMathBinary(&ir.MathBinary{Op: name, A: arg(0), B: arg(1), Ty: dst})
	}
	if host != "" {
		dst = ir.TyF64
	}
	for _, arg := range v.Args {
		if err := c.emitExprCoerced(arg, dst); err != nil {
			return err
		}
	}
	if host != "" {
		idx, ok := c.mctx.funcIndices[host]
		if !ok {
			return fmt.Errorf("missing Wasm math import %s", op)
		}
		c.code.WriteByte(0x10) // call
		writeULEB(&c.code, uint64(idx))
		if v.Ty.Kind == ir.TypeF32 {
			c.code.WriteByte(0xB6) // f32.demote_f64
		}
		return nil
	}
	// Integer bounds use select. Keep both operands in locals so side
	// effects run once, in source order, without converting to float.
	vt, cmp := valI32, byte(0x48) // i32.lt_s
	if dst.Is64Bit() {
		vt, cmp = valI64, 0x53 // i64.lt_s
	}
	if !dst.IsSigned() {
		cmp++ // lt_u
	}
	if op == "max" {
		cmp += 2 // gt_s or gt_u
	}
	a, b := c.allocTemp(vt), c.allocTemp(vt)
	c.emitLocalSet(b)
	c.emitLocalTee(a)
	c.emitLocalGet(b)
	c.emitLocalGet(a)
	c.emitLocalGet(b)
	c.code.WriteByte(cmp)
	c.code.WriteByte(0x1B) // select
	return nil
}

func (c *fnCompiler) emitCall(v *ir.Call) error {
	if _, resolved := c.mctx.funcIndices[v.FuncName]; !resolved {
		if op := mathcall.Builtin(v); op != "" {
			return c.emitScalarMath(op, v)
		}
	}
	if handled, err := c.emitPrimitiveCall(v); handled || err != nil {
		return err
	}
	// Zero-copy .as_bytes() view over any struct, array, reference, pointer, slice, or str:
	if strings.HasSuffix(v.FuncName, ".as_bytes") && len(v.Args) == 1 {
		arg := v.Args[0]
		at := arg.Type()
		switch at.Kind {
		case ir.TypeStr:
			return c.emitExpr(arg)
		case ir.TypeSlice:
			var elemSz uint32 = 1
			if at.Elem != nil {
				if sz, _, ok := ir.TypeSizeAlign(*at.Elem, 4, c.mctx.structs, c.mctx.enums); ok && sz > 0 {
					elemSz = sz
				}
			}
			if elemSz == 1 {
				return c.emitExpr(arg)
			}
			slLoc := c.allocTemp(valI64)
			if err := c.emitExpr(arg); err != nil {
				return err
			}
			c.emitLocalSet(slLoc)
			c.emitLocalGet(slLoc)
			c.emitI64Const(32)
			c.code.WriteByte(0x88) // len
			c.emitI64Const(int64(elemSz))
			c.code.WriteByte(0x7E) // len * elemSz
			c.emitI64Const(32)
			c.code.WriteByte(0x86)
			c.emitLocalGet(slLoc)
			c.emitI64Const(0xFFFFFFFF)
			c.code.WriteByte(0x83) // ptr
			c.code.WriteByte(0x84)
			return nil
		default:
			targetTy := at
			if (at.Kind == ir.TypeRef || at.Kind == ir.TypePtr) && at.Elem != nil {
				targetTy = *at.Elem
			}
			sz, _, ok := ir.TypeSizeAlign(targetTy, 4, c.mctx.structs, c.mctx.enums)
			if !ok {
				return fmt.Errorf("as_bytes unknown size for %s", targetTy)
			}
			ptrLoc := c.allocTemp(valI32)
			if err := c.emitExprAsI32(arg); err != nil {
				return err
			}
			c.emitLocalSet(ptrLoc)
			c.emitI64Const(int64(uint64(sz) << 32))
			c.emitLocalGet(ptrLoc)
			c.code.WriteByte(0xAD)
			c.code.WriteByte(0x84)
			return nil
		}
	}

	// Built-in freestanding bump arena, assertion, optional, wire, and math intrinsics:
	switch v.FuncName {
	case "__kd_arena_alloc", "arena_alloc",
		"Arena.alloc", "&mut Arena.alloc", "Arena.buf", "&mut Arena.buf",
		"arena.alloc", "&mut arena.alloc", "arena.buf", "&mut arena.buf":
		if len(v.Args) < 1 {
			return fmt.Errorf("%s expects byte size argument", v.FuncName)
		}
		sizeArg := v.Args[len(v.Args)-1]
		ptrLoc, err := c.emitArenaBumpDynamic(sizeArg)
		if err != nil {
			return err
		}
		if v.Ty.Kind == ir.TypeSlice {
			var elemSz uint32 = 1
			if v.Ty.Elem != nil {
				if sz, _, ok := ir.TypeSizeAlign(*v.Ty.Elem, 4, c.mctx.structs, c.mctx.enums); ok && sz > 0 {
					elemSz = sz
				}
			}
			if err := c.emitExprAsI32(sizeArg); err != nil {
				return err
			}
			if elemSz > 1 {
				c.emitI32Const(int32(elemSz))
				c.code.WriteByte(0x6E) // i32.div_u
			}
			c.code.WriteByte(0xAD)
			c.emitI64Const(32)
			c.code.WriteByte(0x86)
			c.emitLocalGet(ptrLoc)
			c.code.WriteByte(0xAD)
			c.code.WriteByte(0x84)
			return nil
		}
		c.emitLocalGet(ptrLoc)
		return nil
	case "__kd_arena_alloc_slice",
		"Arena.alloc_slice", "&mut Arena.alloc_slice", "arena.alloc_slice", "&mut arena.alloc_slice":
		if len(v.Args) < 2 {
			return fmt.Errorf("%s expects (arena, elem_count)", v.FuncName)
		}
		countArg := v.Args[len(v.Args)-1]
		var elemSz uint32 = 1
		if v.Ty.Kind == ir.TypeSlice && v.Ty.Elem != nil {
			if sz, _, ok := ir.TypeSizeAlign(*v.Ty.Elem, 4, c.mctx.structs, c.mctx.enums); ok && sz > 0 {
				elemSz = sz
			}
		}
		cntLoc := c.allocTemp(valI32)
		if err := c.emitExprAsI32(countArg); err != nil {
			return err
		}
		c.emitLocalSet(cntLoc)

		byteSizeExpr := &ir.Binary{
			Op:    "*",
			Left:  &rawLocalAddrExpr{localID: cntLoc},
			Right: &ir.ConstInt{Ty: ir.TyU32, Val: uint64(elemSz)},
			Ty:    ir.TyU32,
		}
		ptrLoc, err := c.emitArenaBumpDynamic(byteSizeExpr)
		if err != nil {
			return err
		}
		c.emitLocalGet(cntLoc)
		c.code.WriteByte(0xAD)
		c.emitI64Const(32)
		c.code.WriteByte(0x86)
		c.emitLocalGet(ptrLoc)
		c.code.WriteByte(0xAD)
		c.code.WriteByte(0x84)
		return nil
	case "assert":
		if len(v.Args) < 1 {
			return fmt.Errorf("assert expects condition")
		}
		if err := c.emitExprAsBoolI32(v.Args[0]); err != nil {
			return err
		}
		c.code.WriteByte(0x45)                          // i32.eqz
		c.code.Write([]byte{0x04, valVoid, 0x00, 0x0B}) // if (!cond) unreachable
		if v.Ty.Kind != ir.TypeVoid {
			c.emitI32Const(0)
		}
		return nil
	case "some":
		if len(v.Args) != 1 {
			return fmt.Errorf("some expects 1 argument")
		}
		return c.emitExprCoerced(v.Args[0], v.Ty)
	case "wire::get_u16_le", "wire::get_u32_le", "wire::get_u64_le", "wire::get_f32_le",
		"wire::get_u16_be", "wire::get_u32_be", "wire::get_u64_be":
		if len(v.Args) != 2 {
			return fmt.Errorf("%s expects (buf, offset)", v.FuncName)
		}
		addrLoc := c.allocTemp(valI32)
		if err := c.emitExprAsI32(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExprAsI32(v.Args[1]); err != nil {
			return err
		}
		c.code.WriteByte(0x6A) // base + offset
		c.emitLocalSet(addrLoc)
		var kind ir.TypeKind
		var resTy ir.Type
		switch v.FuncName {
		case "wire::get_u16_le":
			kind, resTy = ir.TypeU16LE, ir.TyU16
		case "wire::get_u32_le":
			kind, resTy = ir.TypeU32LE, ir.TyU32
		case "wire::get_u64_le":
			kind, resTy = ir.TypeU64LE, ir.TyU64
		case "wire::get_f32_le":
			kind, resTy = ir.TypeF32, ir.TyF32
		case "wire::get_u16_be":
			kind, resTy = ir.TypeU16BE, ir.TyU16
		case "wire::get_u32_be":
			kind, resTy = ir.TypeU32BE, ir.TyU32
		case "wire::get_u64_be":
			kind, resTy = ir.TypeU64BE, ir.TyU64
		}
		if err := c.emitTypedLoad(kind, &rawLocalAddrExpr{localID: addrLoc}, 0, resTy); err != nil {
			return err
		}
		if v.Ty.Kind != ir.TypeInvalid && v.Ty.Kind != ir.TypeAny {
			srcVT, _ := wasmValType(resTy, c.mctx.enums)
			dstVT, _ := wasmValType(v.Ty, c.mctx.enums)
			if srcVT == valI32 && dstVT == valI64 {
				c.code.WriteByte(0xAD)
			} else if srcVT == valI64 && dstVT == valI32 {
				c.code.WriteByte(0xA7)
			}
		}
		return nil
	case "wire::put_u16_le", "wire::put_u32_le", "wire::put_u64_le", "wire::put_f32_le",
		"wire::put_u16_be", "wire::put_u32_be", "wire::put_u64_be":
		if len(v.Args) != 3 {
			return fmt.Errorf("%s expects (buf, offset, val)", v.FuncName)
		}
		addrLoc := c.allocTemp(valI32)
		if err := c.emitExprAsI32(v.Args[0]); err != nil {
			return err
		}
		if err := c.emitExprAsI32(v.Args[1]); err != nil {
			return err
		}
		c.code.WriteByte(0x6A)
		c.emitLocalSet(addrLoc)
		var kind ir.TypeKind
		switch v.FuncName {
		case "wire::put_u16_le":
			kind = ir.TypeU16LE
		case "wire::put_u32_le":
			kind = ir.TypeU32LE
		case "wire::put_u64_le":
			kind = ir.TypeU64LE
		case "wire::put_f32_le":
			kind = ir.TypeF32
		case "wire::put_u16_be":
			kind = ir.TypeU16BE
		case "wire::put_u32_be":
			kind = ir.TypeU32BE
		case "wire::put_u64_be":
			kind = ir.TypeU64BE
		}
		if err := c.emitTypedStore(kind, &rawLocalAddrExpr{localID: addrLoc}, 0, v.Args[2]); err != nil {
			return err
		}
		if v.Ty.Kind != ir.TypeVoid {
			c.emitI32Const(0)
		}
		return nil
	}

	pts := c.mctx.fnParamTypes[v.FuncName]
	if _, hasExplicit := c.mctx.funcIndices[v.FuncName]; !hasExplicit {
		if handled, err := c.emitImplicitP9Call(v); handled || err != nil {
			return err
		}
	}
	for i, arg := range v.Args {
		var dstTy ir.Type
		if i < len(pts) {
			dstTy = pts[i]
		}
		if err := c.emitExprCoerced(arg, dstTy); err != nil {
			return err
		}
	}
	fidx, ok := c.mctx.funcIndices[v.FuncName]
	if !ok {
		return fmt.Errorf("unresolved call to %q", v.FuncName)
	}
	c.code.WriteByte(0x10)
	writeULEB(&c.code, uint64(fidx))
	return nil
}

// emitImplicitP9Call lowers undeclared plan9::{open,write,clunk,close,ctl} calls
// directly to the unified ("p9", ...) host ABI synthesized by emit/js CapBridge.
func (c *fnCompiler) emitImplicitP9Call(v *ir.Call) (bool, error) {
	switch v.FuncName {
	case "plan9::open", "sys::plan9::open":
		fidx, ok := c.mctx.funcIndices["__p9_open"]
		if !ok || len(v.Args) < 1 {
			return false, nil
		}
		slLoc := c.allocTemp(valI64)
		if err := c.emitExpr(v.Args[0]); err != nil {
			return true, err
		}
		c.emitLocalSet(slLoc)
		// pathPtr, pathLen, mode
		c.emitLocalGet(slLoc)
		c.code.WriteByte(0xA7)
		c.emitLocalGet(slLoc)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		if len(v.Args) >= 2 {
			if err := c.emitExprAsI32(v.Args[1]); err != nil {
				return true, err
			}
		} else {
			c.emitI32Const(0)
		}
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(fidx))
		return true, c.finishP9Return(v.Ty, false)

	case "plan9::write", "sys::plan9::write":
		fidx, ok := c.mctx.funcIndices["__p9_write"]
		if !ok || len(v.Args) < 2 {
			return false, nil
		}
		if err := c.emitExprAsI32(v.Args[0]); err != nil {
			return true, err
		}
		slLoc := c.allocTemp(valI64)
		if err := c.emitExpr(v.Args[1]); err != nil {
			return true, err
		}
		c.emitLocalSet(slLoc)
		c.emitLocalGet(slLoc)
		c.code.WriteByte(0xA7)
		c.emitLocalGet(slLoc)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		if len(v.Args) >= 3 {
			if err := c.emitExprAsI32(v.Args[2]); err != nil {
				return true, err
			}
		} else {
			c.emitI32Const(0)
		}
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(fidx))
		return true, c.finishP9Return(v.Ty, true)

	case "plan9::clunk", "sys::plan9::clunk", "plan9::close", "sys::plan9::close", "clunk":
		fidx, ok := c.mctx.funcIndices["__p9_clunk"]
		if !ok || len(v.Args) < 1 {
			return false, nil
		}
		if err := c.emitExprAsI32(v.Args[0]); err != nil {
			return true, err
		}
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(fidx))
		return true, c.finishP9Return(v.Ty, true)

	case "plan9::ctl", "sys::plan9::ctl":
		fidx, ok := c.mctx.funcIndices["__p9_ctl"]
		if !ok || len(v.Args) < 2 {
			return false, nil
		}
		if err := c.emitExprAsI32(v.Args[0]); err != nil {
			return true, err
		}
		if err := c.emitExprAsI32(v.Args[1]); err != nil {
			return true, err
		}
		if len(v.Args) >= 3 {
			slLoc := c.allocTemp(valI64)
			if err := c.emitExpr(v.Args[2]); err != nil {
				return true, err
			}
			c.emitLocalSet(slLoc)
			c.emitLocalGet(slLoc)
			c.code.WriteByte(0xA7)
			c.emitLocalGet(slLoc)
			c.emitI64Const(32)
			c.code.WriteByte(0x88)
			c.code.WriteByte(0xA7)
		} else {
			c.emitI32Const(0)
			c.emitI32Const(0)
		}
		c.code.WriteByte(0x10)
		writeULEB(&c.code, uint64(fidx))
		return true, c.finishP9Return(v.Ty, true)
	}
	return false, nil
}

func (c *fnCompiler) finishP9Return(retTy ir.Type, allowZero bool) error {
	if retTy.Kind == ir.TypeVoid {
		c.code.WriteByte(0x1A) // drop
		return nil
	}
	if retTy.Kind == ir.TypeResult {
		rcLoc := c.allocTemp(valI32)
		c.emitLocalTee(rcLoc)
		c.emitI32Const(0)
		if allowZero {
			c.code.WriteByte(0x4E) // i32.ge_s (rc >= 0 => Ok)
		} else {
			c.code.WriteByte(0x4A) // i32.gt_s (rc > 0 => Ok Fid)
		}
		c.code.Write([]byte{0x04, valI64})
		c.pushLabel(lblOther)
		if isWideResultType(retTy, c.mctx.enums) {
			slotLoc := c.allocTemp(valI32)
			c.emitAllocWideResultSlot(slotLoc)
			c.emitLocalGet(slotLoc)
			c.emitLocalGet(rcLoc)
			c.code.WriteByte(0xAC) // i64.extend_i32_s
			c.code.Write([]byte{0x37, 0x03, 0x00})
			c.emitLocalGet(slotLoc)
			c.emitI32Const(0)
			c.code.Write([]byte{0x36, 0x02, 0x08})
			c.emitLocalGet(slotLoc)
			c.code.WriteByte(0xAD)
			c.code.WriteByte(0x05) // else
			errLoc := c.allocTemp(valI32)
			slotErr := c.allocTemp(valI32)
			c.emitLocalGet(rcLoc)
			c.code.WriteByte(0x45) // rc == 0
			c.code.Write([]byte{0x04, valI32})
			c.pushLabel(lblOther)
			c.emitI32Const(2) // ENOENT
			c.code.WriteByte(0x05)
			c.emitI32Const(0)
			c.emitLocalGet(rcLoc)
			c.code.WriteByte(0x6B) // -rc
			c.popLabel()
			c.code.WriteByte(0x0B)
			c.emitLocalSet(errLoc)
			c.emitBoxWideResultErr(errLoc, slotErr)
		} else {
			c.emitLocalGet(rcLoc)
			c.code.WriteByte(0xAD) // i64.extend_i32_u
			c.emitI64Const(32)
			c.code.WriteByte(0x86) // (rc << 32) | 0
			c.code.WriteByte(0x05) // else (rc <= 0 => Err(rc == 0 ? 2 : -rc))
			c.emitLocalGet(rcLoc)
			c.code.WriteByte(0x45) // rc == 0
			c.code.Write([]byte{0x04, valI64})
			c.pushLabel(lblOther)
			c.emitI64Const(2) // ENOENT
			c.code.WriteByte(0x05)
			c.emitI32Const(0)
			c.emitLocalGet(rcLoc)
			c.code.WriteByte(0x6B) // -rc
			c.code.WriteByte(0xAD) // i64.extend_i32_u
			c.popLabel()
			c.code.WriteByte(0x0B)
		}
		c.popLabel()
		c.code.WriteByte(0x0B)
		return nil
	}
	vt, err := wasmValType(retTy, c.mctx.enums)
	if err == nil && vt == valI64 {
		c.code.WriteByte(0xAC) // i64.extend_i32_s
	}
	return nil
}

func (c *fnCompiler) emitMemEq(m *ir.MemEq) error {
	pa := c.allocTemp(valI32)
	pb := c.allocTemp(valI32)
	ln := c.allocTemp(valI32)
	idx := c.allocTemp(valI32)
	res := c.allocTemp(valI32)

	if err := c.emitExprAsI32(m.A); err != nil {
		return err
	}
	c.emitLocalSet(pa)

	if err := c.emitExprAsI32(m.B); err != nil {
		return err
	}
	c.emitLocalSet(pb)

	if err := c.emitExprAsI32(m.Len); err != nil {
		return err
	}
	c.emitLocalSet(ln)

	c.emitI32Const(0)
	c.emitLocalSet(idx)
	c.emitI32Const(1)
	c.emitLocalSet(res)

	c.code.Write([]byte{0x02, valVoid})
	bIdx := c.pushLabel(lblOther)
	c.code.Write([]byte{0x03, valVoid})
	cIdx := c.pushLabel(lblOther)

	c.emitLocalGet(idx)
	c.emitLocalGet(ln)
	c.code.WriteByte(0x4F) // i32.ge_u
	c.code.WriteByte(0x0D)
	writeULEB(&c.code, uint64(c.depthTo(bIdx)))

	c.emitLocalGet(pa)
	c.emitLocalGet(idx)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00})

	c.emitLocalGet(pb)
	c.emitLocalGet(idx)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x2D, 0x00, 0x00})

	c.code.WriteByte(0x47) // i32.ne
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitI32Const(0)
	c.emitLocalSet(res)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(bIdx)))
	c.popLabel()
	c.code.WriteByte(0x0B)

	c.emitLocalGet(idx)
	c.emitI32Const(1)
	c.code.WriteByte(0x6A)
	c.emitLocalSet(idx)
	c.code.WriteByte(0x0C)
	writeULEB(&c.code, uint64(c.depthTo(cIdx)))

	c.popLabel()
	c.code.WriteByte(0x0B)
	c.popLabel()
	c.code.WriteByte(0x0B)

	c.emitLocalGet(res)
	return nil
}

func returnsArenaAggregate(t ir.Type, enums map[string]*ir.EnumDef) bool {
	switch t.Kind {
	case ir.TypeStruct, ir.TypeArray, ir.TypeMat4f, ir.TypeTuple, ir.TypeVec, ir.TypeMask, ir.TypePtr, ir.TypeRef:
		return true
	case ir.TypeEnum:
		if enums != nil {
			if ed := enums[t.Name]; ed != nil && ed.HasPayload {
				return true
			}
		}
	case ir.TypeOptional:
		if t.Elem != nil && (t.Elem.Kind == ir.TypeI64 || t.Elem.Kind == ir.TypeU64 || t.Elem.Kind == ir.TypeF64 || t.Elem.Kind == ir.TypeDuration || t.Elem.Kind == ir.TypeBytes || t.Elem.Kind == ir.TypeMoney) {
			return true
		}
	}
	return false
}

func usesImplicitStackAlloc(stmts []ir.Stmt, enums map[string]*ir.EnumDef) bool {
	var found bool
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)

	walkE = func(e ir.Expr) {
		if e == nil || found {
			return
		}
		switch ex := e.(type) {
		case *ir.StructLit, *ir.ArrayLit, *ir.TupleLit, *ir.CapAcquire, *ir.CapDelegate, *ir.CapInvoke:
			found = true
		case *ir.ConstNull:
			t := ex.Type()
			if t.Kind == ir.TypeStruct || t.Kind == ir.TypeArray || t.Kind == ir.TypeTuple {
				found = true
			} else if t.Kind == ir.TypeEnum && enums != nil {
				if ed := enums[t.Name]; ed != nil && ed.HasPayload {
					found = true
				}
			}
		case *ir.MakeEnum:
			if enums != nil {
				if ed := enums[ex.EnumName]; ed != nil && ed.HasPayload {
					found = true
				}
			}
			for _, p := range ex.Payload {
				walkE(p)
			}
		case *ir.Unary:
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
		case *ir.TagOf:
			walkE(ex.Val)
		case *ir.MemLoad:
			walkE(ex.Addr)
		case *ir.MemEq:
			walkE(ex.A)
			walkE(ex.B)
			walkE(ex.Len)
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
		case *ir.SimdOp:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.MathUnary:
			walkE(ex.Arg)
		case *ir.MathBinary:
			walkE(ex.A)
			walkE(ex.B)
		case *ir.Call:
			if ex.FuncName == "str::parse_i64" {
				found = true
			}
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.TryExpr:
			walkE(ex.Operand)
			if ex.TraceBuf != nil {
				walkE(ex.TraceBuf)
			}
		case *ir.ResultMake:
			walkE(ex.Value)
		case *ir.ResultTag:
			walkE(ex.Base)
		case *ir.ResultPayload:
			walkE(ex.Base)
		}
	}

	walkS = func(ss []ir.Stmt) {
		for _, st := range ss {
			if found {
				return
			}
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
			case *ir.SimdStore:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Value)
				walkE(s.Mask)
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
				for _, cs := range s.Cases {
					walkS(cs.Body)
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
				// Allocations inside an explicit ArenaBlock already restore $__kd_arena_sp!
				walkE(s.Capacity)
			case *ir.CapRevoke:
				walkE(s.Grant)
			case *ir.CapClunk:
				walkE(s.Grant)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(stmts)
	return found
}

func isSpillableScalarLocal(t ir.Type, enums map[string]*ir.EnumDef) bool {
	switch t.EffectiveKind() {
	case ir.TypeBool,
		ir.TypeU8, ir.TypeI8, ir.TypeU16, ir.TypeI16,
		ir.TypeU32, ir.TypeI32, ir.TypeU64, ir.TypeI64,
		ir.TypeUsize, ir.TypeIsize,
		ir.TypeF32, ir.TypeF64,
		ir.TypeDuration, ir.TypeBytes, ir.TypeMoney,
		ir.TypeFid, ir.TypeIdx, ir.TypePtr, ir.TypeRef,
		ir.TypeSlice, ir.TypeStr,
		ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8:
		return true
	case ir.TypeEnum:
		if enums != nil {
			if ed := enums[t.Name]; ed != nil {
				return !ed.HasPayload
			}
		}
		return true
	default:
		return false
	}
}

func valueInMemory(t ir.Type, enums map[string]*ir.EnumDef) bool {
	return t.Kind == ir.TypeStruct || t.Kind == ir.TypeArray || t.Kind == ir.TypeMat4f || t.Kind == ir.TypeTuple || t.Kind == ir.TypeVec || t.Kind == ir.TypeMask ||
		t.Kind == ir.TypeEnum && enums[t.Name] != nil && enums[t.Name].HasPayload
}

type frameSlots struct {
	addrTaken map[int]bool
	copies    []int
	operands  []*ir.Unary
}

func collectFrameSlots(fn *ir.Func, enums map[string]*ir.EnumDef, globals map[int]bool) frameSlots {
	out := make(map[int]bool)
	var copies []int
	var operands []*ir.Unary
	seen := make(map[int]bool)
	for _, p := range fn.Params {
		if p.Mutable && valueInMemory(p.Type, enums) {
			seen[p.ID] = true
			copies = append(copies, p.ID)
		}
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
					if isSpillableScalarLocal(fn.LocalByID(lg.LocalID).Type, enums) {
						out[lg.LocalID] = true
					}
				} else if isSpillableScalarLocal(ex.Operand.Type(), enums) {
					switch x := ex.Operand.(type) {
					case *ir.GlobalGet:
						if x.Ty.IsNumeric() || x.Ty.Kind == ir.TypeBool {
							globals[x.GlobalID] = true
						} else {
							operands = append(operands, ex)
						}
					case *ir.IndexGet, *ir.FieldGet:
						// Addressable projections already have storage.
					case *ir.Unary:
						if x.Op != "*" {
							operands = append(operands, ex)
						}
					default:
						operands = append(operands, ex)
					}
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
		case *ir.MemEq:
			walkE(ex.A)
			walkE(ex.B)
			walkE(ex.Len)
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
		case *ir.SimdOp:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.MathUnary:
			walkE(ex.Arg)
		case *ir.MathBinary:
			walkE(ex.A)
			walkE(ex.B)
		case *ir.Call:
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.ChanMake:
			walkE(ex.Cap)
		case *ir.RecvExpr:
			walkE(ex.Channel)
		case *ir.TryExpr:
			walkE(ex.Operand)
			if ex.TraceBuf != nil {
				walkE(ex.TraceBuf)
			}
		case *ir.ResultMake:
			walkE(ex.Value)
		case *ir.ResultTag:
			walkE(ex.Base)
		case *ir.ResultPayload:
			walkE(ex.Base)
		case *ir.HostGetProp:
			walkE(ex.Obj)
		case *ir.HostGetIndex:
			walkE(ex.Obj)
			walkE(ex.Index)
		case *ir.HostCallMethod:
			walkE(ex.Obj)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.HostCallValue:
			walkE(ex.Callee)
			for _, a := range ex.Args {
				walkE(a)
			}
		case *ir.JSIntrinsic:
			for _, a := range ex.Args {
				walkE(a)
			}
		}
	}

	walkS = func(ss []ir.Stmt) {
		for _, st := range ss {
			switch s := st.(type) {
			case *ir.LocalSet:
				if !seen[s.LocalID] && valueInMemory(fn.LocalByID(s.LocalID).Type, enums) {
					switch s.Val.(type) {
					case *ir.StructLit, *ir.ArrayLit, *ir.TupleLit, *ir.MakeEnum, *ir.ConstNull:
						// Literal expressions already own fresh storage.
					default:
						seen[s.LocalID] = true
						copies = append(copies, s.LocalID)
					}
				}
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
			case *ir.SimdStore:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Value)
				walkE(s.Mask)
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
			case *ir.HostSetProp:
				walkE(s.Val)
			case *ir.HostSetIndex:
				walkE(s.Index)
				walkE(s.Val)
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
				for _, cs := range s.Cases {
					walkS(cs.Body)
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
			case *ir.MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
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
	return frameSlots{out, copies, operands}
}

func (c *fnCompiler) emitLoadScalarFromSlot(slotLoc uint32, ty ir.Type) error {
	c.emitLocalGet(slotLoc)
	switch ty.EffectiveKind() {
	case ir.TypeU8, ir.TypeBool:
		c.code.WriteByte(0x2D) // i32.load8_u
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeI8:
		c.code.WriteByte(0x2C) // i32.load8_s
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeU16:
		c.code.WriteByte(0x2F) // i32.load16_u
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeI16:
		c.code.WriteByte(0x2E) // i32.load16_s
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeU32, ir.TypeI32, ir.TypeUsize, ir.TypeIsize, ir.TypePtr, ir.TypeRef, ir.TypeFid, ir.TypeIdx, ir.TypeEnum:
		c.code.WriteByte(0x28) // i32.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeU64, ir.TypeI64, ir.TypeDuration, ir.TypeBytes, ir.TypeMoney, ir.TypeSlice, ir.TypeStr, ir.TypeGrant:
		c.code.WriteByte(0x29) // i64.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeF32:
		c.code.WriteByte(0x2A) // f32.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeF64:
		c.code.WriteByte(0x2B) // f64.load
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8:
		c.emitSIMD(simdV128Load)
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	default:
		return fmt.Errorf("unsupported spilled local load type %s", ty)
	}
	return nil
}

func (c *fnCompiler) emitStoreScalarToSlot(slotLoc uint32, ty ir.Type, emitVal func() error) error {
	c.emitLocalGet(slotLoc)
	if err := emitVal(); err != nil {
		return err
	}
	switch ty.EffectiveKind() {
	case ir.TypeU8, ir.TypeI8, ir.TypeBool:
		c.code.WriteByte(0x3A) // i32.store8
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeU16, ir.TypeI16:
		c.code.WriteByte(0x3B) // i32.store16
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeU32, ir.TypeI32, ir.TypeUsize, ir.TypeIsize, ir.TypePtr, ir.TypeRef, ir.TypeFid, ir.TypeIdx, ir.TypeEnum:
		c.code.WriteByte(0x36) // i32.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeU64, ir.TypeI64, ir.TypeDuration, ir.TypeBytes, ir.TypeMoney, ir.TypeSlice, ir.TypeStr:
		c.code.WriteByte(0x37) // i64.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeF32:
		c.code.WriteByte(0x38) // f32.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeF64:
		c.code.WriteByte(0x39) // f64.store
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8:
		c.emitSIMD(simdV128Store)
		writeULEB(&c.code, 0)
		writeULEB(&c.code, 0)
	default:
		return fmt.Errorf("unsupported spilled local store type %s", ty)
	}
	return nil
}

// The operands are already on the stack. Reuse one set of locals per
// precision across expressions, including nested arithmetic.
func (c *fnCompiler) strictFloat(vt, opcode byte, unary bool) {
	ix, eq := 0, byte(0x5b)
	nan := []byte{0x43, 0, 0, 0xc0, 0xff}
	if vt == valF64 {
		ix, eq = 1, 0x61
		nan = []byte{0x44, 0, 0, 0, 0, 0, 0, 0xf8, 0xff}
	}
	slots := &c.floatTemp[ix]
	if slots[2] == 0 {
		for i := range slots {
			slots[i] = c.allocTemp(vt)
		}
	}
	x, y, v := slots[0], slots[1], slots[2]
	if !unary {
		c.emitLocalSet(y)
	}
	c.emitLocalTee(x)
	if !unary {
		c.emitLocalGet(y)
	}
	c.code.WriteByte(opcode)
	c.emitLocalTee(v)
	c.emitLocalGet(v)
	c.code.Write([]byte{eq, 0x04, vt})
	c.emitLocalGet(v)
	c.code.WriteByte(0x05)
	c.code.Write(nan)
	c.emitLocalGet(v)
	c.emitLocalGet(x)
	c.emitLocalGet(x)
	c.code.WriteByte(eq)
	if !unary {
		c.emitLocalGet(y)
		c.emitLocalGet(y)
		c.code.Write([]byte{eq, 0x71})
	}
	c.code.Write([]byte{0x1b, 0x0b})
}

func (c *fnCompiler) emitAllocTypedResultSlot(slotLoc, totalSize uint32) {
	base, slotSz := c.mctx.ensureTypedResultSlab(totalSize)
	ringBase := ir.AlignUp(base+16, 16)
	curTmp := c.allocTemp(valI32)
	c.emitI32Const(int32(base))
	c.code.Write([]byte{0x28, 0x02, 0x04}) // i32.load offset=4 (cursor)
	c.emitLocalTee(curTmp)
	c.emitI32Const(int32(slotSz))
	c.code.WriteByte(0x6C) // i32.mul
	c.emitI32Const(int32(ringBase))
	c.code.WriteByte(0x6A) // i32.add
	c.emitLocalSet(slotLoc)
	// Advance cursor mod 32.
	c.emitI32Const(int32(base))
	c.emitLocalGet(curTmp)
	c.emitI32Const(1)
	c.code.WriteByte(0x6A)
	c.emitI32Const(31)
	c.code.WriteByte(0x71)
	c.code.Write([]byte{0x36, 0x02, 0x04}) // i32.store offset=4
	// Zero-fill slot bytes deterministically (8-byte stores, then remainder).
	var off uint32
	for off+8 <= totalSize {
		c.emitLocalGet(slotLoc)
		c.emitI64Const(0)
		c.code.Write([]byte{0x37, 0x03})
		writeULEB(&c.code, uint64(off))
		off += 8
	}
	for off+4 <= totalSize {
		c.emitLocalGet(slotLoc)
		c.emitI32Const(0)
		c.code.Write([]byte{0x36, 0x02})
		writeULEB(&c.code, uint64(off))
		off += 4
	}
	for off < totalSize {
		c.emitLocalGet(slotLoc)
		c.emitI32Const(0)
		c.code.Write([]byte{0x3A, 0x00})
		writeULEB(&c.code, uint64(off))
		off++
	}
}

func (c *fnCompiler) typedResultLayout(resTy ir.Type) (es *ir.ErrorSetDef, tagSize, payloadOff, totalSize uint32) {
	es = c.mctx.errorSetFor(resTy)
	okTy := ir.TyVoid
	if resTy.Elem != nil {
		okTy = *resTy.Elem
	}
	tagSize, payloadOff, _, _, totalSize, _, ok := es.ComputeLayout(okTy, 4, c.mctx.structs, c.mctx.enums)
	if !ok || totalSize < 8 {
		tagSize, payloadOff, totalSize = 1, 8, 16
	}
	return es, tagSize, payloadOff, totalSize
}

func (c *fnCompiler) emitResultMake(v *ir.ResultMake) error {
	_, tagSize, payloadOff, totalSize := c.typedResultLayout(v.Ty)
	slotLoc := c.allocTemp(valI32)
	c.emitAllocTypedResultSlot(slotLoc, totalSize)
	tag := v.Member
	if v.Ok {
		tag = 0
	}
	c.emitLocalGet(slotLoc)
	c.emitI32Const(int32(tag))
	if tagSize == 4 {
		c.code.Write([]byte{0x36, 0x02, 0x00}) // i32.store offset=0
	} else {
		c.code.Write([]byte{0x3A, 0x00, 0x00}) // i32.store8 offset=0
	}
	if v.Value != nil && v.Value.Type().Kind != ir.TypeVoid {
		if err := c.emitTypedStore(v.Value.Type().Kind, &rawLocalAddrExpr{localID: slotLoc}, payloadOff, v.Value); err != nil {
			return err
		}
	}
	c.emitLocalGet(slotLoc)
	c.code.WriteByte(0xAD) // i64.extend_i32_u
	return nil
}

func (c *fnCompiler) emitResultTag(v *ir.ResultTag) error {
	_, tagSize, _, _ := c.typedResultLayout(v.Base.Type())
	if err := c.emitExpr(v.Base); err != nil {
		return err
	}
	c.code.WriteByte(0xA7) // i32.wrap_i64
	if tagSize == 4 {
		c.code.Write([]byte{0x28, 0x02, 0x00}) // i32.load offset=0
	} else {
		c.code.Write([]byte{0x2D, 0x00, 0x00}) // i32.load8_u offset=0
	}
	return nil
}

func (c *fnCompiler) emitResultPayload(v *ir.ResultPayload) error {
	_, _, payloadOff, _ := c.typedResultLayout(v.Base.Type())
	if v.Ty.Kind == ir.TypeVoid {
		return nil
	}
	ptrLoc := c.allocTemp(valI32)
	if err := c.emitExpr(v.Base); err != nil {
		return err
	}
	c.code.WriteByte(0xA7) // i32.wrap_i64
	c.emitLocalSet(ptrLoc)
	return c.emitTypedLoad(v.Ty.Kind, &rawLocalAddrExpr{localID: ptrLoc}, payloadOff, v.Ty)
}

func (c *fnCompiler) emitTraceAppend(buf ir.Expr, text string) error {
	trPtr := c.allocTemp(valI32)
	bytesPtr := c.allocTemp(valI32)
	bytesLen := c.allocTemp(valI32)
	usedLoc := c.allocTemp(valI32)
	if err := c.emitExprAsI32(buf); err != nil {
		return err
	}
	c.emitLocalTee(trPtr)
	c.code.Write([]byte{0x28, 0x02, 0x00}) // bytes.ptr @ 0
	c.emitLocalSet(bytesPtr)
	c.emitLocalGet(trPtr)
	c.code.Write([]byte{0x28, 0x02, 0x04}) // bytes.len @ 4
	c.emitLocalSet(bytesLen)
	c.emitLocalGet(trPtr)
	c.code.Write([]byte{0x28, 0x02, 0x08}) // used @ 8
	c.emitLocalSet(usedLoc)

	need := int32(len(text) + 2)
	// if used + need > bytesLen => truncated = 1
	c.emitLocalGet(usedLoc)
	c.emitI32Const(need)
	c.code.WriteByte(0x6A) // i32.add
	c.emitLocalGet(bytesLen)
	c.code.WriteByte(0x4B) // i32.gt_u
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	c.emitLocalGet(trPtr)
	c.emitI32Const(1)
	c.code.Write([]byte{0x3A, 0x00, 0x0C}) // truncated @ 12 = 1
	c.code.WriteByte(0x05)                 // else
	dst := c.allocTemp(valI32)
	c.emitLocalGet(bytesPtr)
	c.emitLocalGet(usedLoc)
	c.code.WriteByte(0x6A)
	c.emitLocalSet(dst)
	c.emitLocalGet(dst)
	c.emitI32Const(int32(len(text) & 0xff))
	c.code.Write([]byte{0x3A, 0x00, 0x00})
	c.emitLocalGet(dst)
	c.emitI32Const(int32((len(text) >> 8) & 0xff))
	c.code.Write([]byte{0x3A, 0x00, 0x01})
	dataAddr := c.mctx.internData([]byte(text))
	for i := 0; i < len(text); i++ {
		c.emitLocalGet(dst)
		c.emitI32Const(int32(text[i]))
		c.code.Write([]byte{0x3A, 0x00})
		writeULEB(&c.code, uint64(i+2))
	}
	_ = dataAddr
	c.emitLocalGet(trPtr)
	c.emitLocalGet(usedLoc)
	c.emitI32Const(need)
	c.code.WriteByte(0x6A)
	c.code.Write([]byte{0x36, 0x02, 0x08}) // used @ 8 += need
	c.popLabel()
	c.code.WriteByte(0x0B)
	return nil
}

func (c *fnCompiler) emitTypedTryExpr(v *ir.TryExpr) error {
	opTy := v.Operand.Type()
	isOpTyped := ir.IsTypedErrorResult(opTy)
	if !isOpTyped {
		// Legacy !T widened into typed error set with Errno member.
		opWide := isWideResultType(opTy, c.mctx.enums) || (opTy.Elem == nil && isWideResultOk(v.Ty, c.mctx.enums))
		resTmp := c.allocTemp(valI64)
		ptrLoc := c.allocTemp(valI32)
		errLoc := c.allocTemp(valI32)
		if err := c.emitExpr(v.Operand); err != nil {
			return err
		}
		if opWide {
			c.code.WriteByte(0xA7) // i32.wrap_i64 (boxed slot pointer)
			c.emitLocalTee(ptrLoc)
			c.code.Write([]byte{0x28, 0x02, 0x08}) // i32.load offset=8 (err)
		} else {
			c.emitLocalTee(resTmp)
			c.code.WriteByte(0xA7) // i32.wrap_i64 (err)
		}
		c.emitLocalTee(errLoc)
		c.code.Write([]byte{0x04, valVoid})
		c.pushLabel(lblOther)
		if v.TraceBuf != nil {
			if err := c.emitTraceAppend(v.TraceBuf, v.TraceText); err != nil {
				return err
			}
		}
		if err := c.emitAllReturnCleanup(true, nil); err != nil {
			return err
		}
		if ir.IsTypedErrorResult(c.fn.Ret) && len(v.TagMap) > 1 {
			_, dstTagSz, dstPayOff, dstTotalSz := c.typedResultLayout(c.fn.Ret)
			dstSlot := c.allocTemp(valI32)
			c.emitAllocTypedResultSlot(dstSlot, dstTotalSz)
			c.emitLocalGet(dstSlot)
			c.emitI32Const(int32(v.TagMap[1]))
			if dstTagSz == 4 {
				c.code.Write([]byte{0x36, 0x02, 0x00})
			} else {
				c.code.Write([]byte{0x3A, 0x00, 0x00})
			}
			c.emitLocalGet(dstSlot)
			c.emitLocalGet(errLoc)
			c.code.Write([]byte{0x36, 0x02})
			writeULEB(&c.code, uint64(dstPayOff))
			c.emitLocalGet(dstSlot)
			c.code.WriteByte(0xAD)
			c.code.WriteByte(0x0F)
		} else {
			c.emitLocalGet(errLoc)
			c.code.WriteByte(0xAD)
			c.code.WriteByte(0x0F)
		}
		c.popLabel()
		c.code.WriteByte(0x0B)
		if v.Ty.Kind == ir.TypeVoid {
			return nil
		}
		if opWide {
			c.emitLocalGet(ptrLoc)
			if v.Ty.Kind == ir.TypeF64 {
				c.code.Write([]byte{0x2B, 0x03, 0x00}) // f64.load offset=0
			} else {
				c.code.Write([]byte{0x29, 0x03, 0x00}) // i64.load offset=0
			}
			return nil
		}
		c.emitLocalGet(resTmp)
		c.emitI64Const(32)
		c.code.WriteByte(0x88)
		c.code.WriteByte(0xA7)
		if v.Ty.Kind == ir.TypeF32 {
			c.code.WriteByte(0xBE)
		}
		return nil
	}

	_, srcTagSz, srcPayOff, _ := c.typedResultLayout(opTy)
	srcPtr := c.allocTemp(valI32)
	srcTag := c.allocTemp(valI32)
	if err := c.emitExpr(v.Operand); err != nil {
		return err
	}
	c.code.WriteByte(0xA7)
	c.emitLocalTee(srcPtr)
	if srcTagSz == 4 {
		c.code.Write([]byte{0x28, 0x02, 0x00})
	} else {
		c.code.Write([]byte{0x2D, 0x00, 0x00})
	}
	c.emitLocalTee(srcTag)
	c.code.Write([]byte{0x04, valVoid})
	c.pushLabel(lblOther)
	if v.TraceBuf != nil {
		if err := c.emitTraceAppend(v.TraceBuf, v.TraceText); err != nil {
			return err
		}
	}
	if err := c.emitAllReturnCleanup(true, nil); err != nil {
		return err
	}
	if ir.IsTypedErrorResult(c.fn.Ret) && len(v.TagMap) > 0 {
		_, dstTagSz, dstPayOff, dstTotalSz := c.typedResultLayout(c.fn.Ret)
		dstSlot := c.allocTemp(valI32)
		c.emitAllocTypedResultSlot(dstSlot, dstTotalSz)
		// Copy payload bytes verbatim from srcPtr+srcPayOff to dstSlot+dstPayOff.
		copyLen := dstTotalSz - dstPayOff
		for i := uint32(0); i < copyLen; i++ {
			c.emitLocalGet(dstSlot)
			c.emitLocalGet(srcPtr)
			c.code.Write([]byte{0x2D, 0x00})
			writeULEB(&c.code, uint64(srcPayOff+i))
			c.code.Write([]byte{0x3A, 0x00})
			writeULEB(&c.code, uint64(dstPayOff+i))
		}
		for sTag := 1; sTag < len(v.TagMap); sTag++ {
			dTag := v.TagMap[sTag]
			if dTag == 0 {
				continue
			}
			c.emitLocalGet(srcTag)
			c.emitI32Const(int32(sTag))
			c.code.WriteByte(0x46) // i32.eq
			c.code.Write([]byte{0x04, valVoid})
			c.pushLabel(lblOther)
			c.emitLocalGet(dstSlot)
			c.emitI32Const(int32(dTag))
			if dstTagSz == 4 {
				c.code.Write([]byte{0x36, 0x02, 0x00})
			} else {
				c.code.Write([]byte{0x3A, 0x00, 0x00})
			}
			c.popLabel()
			c.code.WriteByte(0x0B)
		}
		c.emitLocalGet(dstSlot)
		c.code.WriteByte(0xAD)
		c.code.WriteByte(0x0F)
	} else {
		c.emitLocalGet(srcPtr)
		c.code.WriteByte(0xAD)
		c.code.WriteByte(0x0F)
	}
	c.popLabel()
	c.code.WriteByte(0x0B)
	if v.Ty.Kind == ir.TypeVoid {
		return nil
	}
	return c.emitTypedLoad(v.Ty.Kind, &rawLocalAddrExpr{localID: srcPtr}, srcPayOff, v.Ty)
}
