package native

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/odvcencio/kuda/ir"
)

// Result contains a complete executable and the properties measured while
// emitting its live functions. No host compiler or target SDK is used.
type Result struct {
	Image   []byte
	Receipt *ir.Receipt
}

type emissionError struct{ error }

type layout struct {
	regResult bool
	size      int
	params    []int
}
type routine struct {
	fn      *ir.Func
	entry   label
	block   layout
	extents map[int]objectExtent
}
type compiler struct {
	*assembler
	mod               *ir.Module
	structs           map[string]*ir.StructDef
	enums             map[string]*ir.EnumDef
	functions         map[string]*routine
	globals           map[int]*label
	args              *label
	disk              *label
	descriptors       *label
	trap              label
	writes            [2]label
	decimal           [2]label
	fn                *routine
	pos               ir.Pos
	stack, peak, base int
	locals            map[int]int
	registers         map[int]reg
	homes             map[int]int
	incoming, result  int
	end               *label
	loops             []loop
	deferred          []*ir.Defer
	loopFacts         []ir.LoopFact
	cleaning          bool
	didIO             bool
	fileCall          string
	service           string
	rt                *compiler
	private, inBranch bool
	stacks, guard     *label
	switcher          label
	tls               map[int]int
	channels          map[*ir.ChanMake]int
}

// Emit compiles a checked module containing a main function. Unsupported
// constructs return a source diagnostic, never a substitute backend.
func Emit(mod *ir.Module, target Target) (result *Result, err error) {
	if mod == nil || !slices.Contains(supported, target) {
		return nil, fmt.Errorf("native: invalid module or platform %s", target)
	}
	defer func() {
		if x := recover(); x != nil {
			if issue, ok := x.(emissionError); ok {
				result, err = nil, issue.error
				return
			}
			panic(x)
		}
	}()
	layout, err := ir.LayoutForTarget(mod, 8)
	if err != nil {
		return nil, fmt.Errorf("native: %w", err)
	}
	g := &compiler{assembler: newAssembler(target), mod: mod.DCE(ir.TargetNative, "main"),
		structs: layout.StructByName, enums: layout.EnumByName,
		functions: map[string]*routine{}, globals: map[int]*label{}}
	for _, fn := range g.mod.Funcs {
		g.pos = fn.Pos
		if fn.Ret.Kind == ir.TypeChan {
			g.fail("cannot return a stack-backed channel from %s", fn.Name)
		}
		if fn.Task != nil {
			g.fail("durable task %s needs a task runtime", fn.Name)
		}
		if g.functions[fn.Name] != nil {
			g.fail("duplicate function %s", fn.Name)
		}
		g.functions[fn.Name] = &routine{fn: fn, block: g.blockLayout(fn)}
	}
	main := g.functions["main"]
	if main == nil {
		return nil, errors.New("native: missing main function")
	}
	g.pos = main.fn.Pos
	if len(main.fn.Params) > 0 {
		g.fail("expected a parameterless main function")
	}
	switch main.fn.Ret.Kind {
	case ir.TypeVoid, ir.TypeI32, ir.TypeResult:
	default:
		g.fail("unsupported main return type %s", main.fn.Ret)
	}
	if target.OS == "linux" {
		for _, fn := range g.mod.Funcs {
			visitStatements(fn.Body, func(s ir.Stmt) {
				_, block := s.(*ir.ParBlock)
				loop, isRange := s.(*ir.ForRange)
				if g.guard == nil && (block || isRange && loop.Parallel && workerCount(main.fn) > 1) {
					g.guard = g.data(8, 8)
				}
			})
		}
	}
	g.start()
	g.arguments()
	for _, v := range g.mod.Globals {
		g.global(v)
	}
	if g.guard != nil {
		g.startWorkers(workerCount(main.fn))
	}
	g.lea(sp, sp, -round(main.block.size, 16))
	g.mov(a, sp)
	g.call(&main.entry)
	switch main.fn.Ret.Kind {
	case ir.TypeI32:
		g.load(a, sp, 0, 4, true)
	case ir.TypeResult:
		g.load(a, sp, 0, g.size(g.errorType(main.fn.Ret)), false)
		if elem := main.fn.Ret.Elem; elem != nil && elem.IsInteger() {
			exit := new(label)
			g.test(a)
			g.branch(notEqual, exit)
			g.load(a, sp, g.valueOffset(main.fn.Ret), g.width(*elem), elem.IsSigned())
			g.mark(exit)
		}
	default:
		g.imm(a, 0)
	}
	g.exit()
	receipt := ir.BuildReceipt(g.mod, "native")
	for i, fn := range g.mod.Funcs {
		start := len(g.code)
		g.function(g.functions[fn.Name])
		codeSize := len(g.code) - start
		info := &receipt.Functions[i]
		info.Codegen = &ir.CodegenReceipt{FrameBytes: round(g.peak, 16) + 16, CodeBytes: codeSize, SpillSlots: (g.peak - g.base + 7) / 8, Loops: g.loopFacts}
		if g.service != "" {
			info.Effects.MayBlock = true
			info.Effects.Syscall = &ir.FactSite{Callee: g.service, Reason: "native Linux runtime"}
		} else if g.fileCall != "" {
			info.Effects.MayBlock = true
			info.Effects.Syscall = &ir.FactSite{Callee: g.fileCall, Reason: "native filesystem access"}
		} else if g.didIO {
			info.Effects.MayBlock = true
			info.Effects.Syscall = &ir.FactSite{Callee: "stdio", Reason: "native standard stream"}
		}
		// This backend has no heap allocation instruction or allocator
		// import. Stack arena reservations are part of the measured frame.
		for _, fact := range fn.AssertFacts {
			switch fact.Field {
			case "allocates":
				if fact.Op != "==" || fact.Value != "none" && fact.Value != "null" {
					g.fail("unsupported allocation assertion on %s", fn.Name)
				}
			case "code_bytes", "spill_slots":
				if _, e := strconv.Atoi(fact.Value); e != nil || fact.Op != "<=" {
					g.fail("invalid %s bound", fact.Field)
				}
			default:
				g.fail("cannot verify @assert_fact(%s %s %s) on %s", fact.Field, fact.Op, fact.Value, fn.Name)
			}
		}
	}
	if es := receipt.VerifyAssertFacts(g.mod); len(es) != 0 {
		return nil, errors.Join(es...)
	}
	g.linkLinux()
	if w := g.poolWorkers; w != nil {
		g.emitMutex(&w.scheduler)
		g.emitMutex(&w.writes)
	}
	g.runtime()
	image, err := g.image()
	if err != nil {
		return nil, err
	}
	receipt.Platform = target.String()
	receipt.ImageSHA256 = fmt.Sprintf("%x", sha256.Sum256(image))
	return &Result{image, receipt}, nil
}

func (g *compiler) fail(format string, args ...any) {
	where := g.pos.String()
	if g.fn != nil {
		where += " (" + g.fn.fn.Name + ")"
	}
	panic(emissionError{fmt.Errorf("%s: native %s: %s", where, g.target, fmt.Sprintf(format, args...))})
}

const maxFrame = 8 << 20

func (g *compiler) alignSize(t ir.Type) (int, int) {
	n, align, ok := ir.TypeSizeAlign(t, 8, g.structs, g.enums)
	if !ok || align == 0 || align > 16 || align&(align-1) != 0 {
		g.fail("unsupported layout for %s", t)
	}
	if t.Kind == ir.TypeArray && t.Elem != nil {
		size, _ := g.alignSize(*t.Elem)
		if uint64(size)*uint64(t.ArrayLen) != uint64(n) {
			g.fail("array layout overflow for %s", t)
		}
	}
	return int(n), int(align)
}
func (g *compiler) size(t ir.Type) int { n, _ := g.alignSize(t); return n }
func aggregate(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeStruct, ir.TypeEnum, ir.TypeArray, ir.TypeSlice, ir.TypeStr, ir.TypeResult, ir.TypeOptional, ir.TypeArena, ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8, ir.TypeMat4f:
		return true
	}
	return false
}
func floatBits(v float64, t ir.Type) uint64 {
	if t.Kind == ir.TypeF32 {
		return uint64(math.Float32bits(float32(v)))
	}
	return math.Float64bits(v)
}
func (g *compiler) global(v *ir.Global) {
	g.pos = v.Pos
	n, align := g.alignSize(v.Type)
	if g.bss+n > 1<<30 {
		g.fail("global storage exceeds 1 GiB")
	}
	pos := g.data(max(n, 1), align)
	g.globals[v.ID] = pos
	if v.InitNull {
		return
	}
	switch v.Type.Kind {
	case ir.TypeStr, ir.TypeSlice:
		s := v.InitStr
		if v.Type.Kind == ir.TypeSlice {
			if v.Type.Mutable && len(v.InitBytes) > 0 {
				g.fail("mutable global slice initializer")
			}
			s = string(v.InitBytes)
		}
		g.address(dst, pos)
		g.address(a, g.literal(s))
		g.store(a, dst, 0, 8)
		g.imm(a, uint64(len(s)))
		g.store(a, dst, 8, 8)
	default:
		if aggregate(v.Type) {
			if len(v.InitBytes) != 0 {
				if len(v.InitBytes) > n {
					g.fail("initializer too large for %s", v.Name)
				}
				g.address(dst, pos)
				g.address(src, g.literal(string(v.InitBytes)))
				g.copyN(len(v.InitBytes))
			} else if v.InitU64 != 0 || v.InitF64 != 0 || v.InitStr != "" {
				g.fail("unsupported initializer for %s", v.Name)
			}
			return
		}
		value := v.InitU64
		if v.Type.IsFloat() {
			value = floatBits(v.InitF64, v.Type)
		}
		if value != 0 {
			g.address(dst, pos)
			g.imm(a, value)
			g.store(a, dst, 0, n)
		}
	}
}

func (g *compiler) blockLayout(fn *ir.Func) layout {
	l := layout{size: g.size(fn.Ret)}
	// Keep the private runtime and process entry ABI stable. User scalar
	// calls need no result copy through the caller-owned argument block.
	if g.target.OS == "linux" && !g.private && fn.Name != "main" && l.size <= 8 && (fn.Ret.IsInteger() || fn.Ret.Kind == ir.TypeBool || pointer(fn.Ret)) {
		l.regResult = true
		l.size = 0
	}
	for _, p := range fn.Params {
		n, align := g.alignSize(p.Type)
		l.size = round(l.size, align)
		l.params = append(l.params, l.size)
		l.size += max(n, 1)
	}
	if l.size > maxFrame {
		g.fail("call to %s needs %d bytes", fn.Name, l.size)
	}
	l.size = round(max(l.size, 1), 16)
	return l
}

func (g *compiler) reserve(n, align int) int {
	g.stack = round(g.stack+max(n, 1), align)
	if g.stack > maxFrame {
		g.fail("frame exceeds %d bytes", maxFrame)
	}
	g.peak = max(g.peak, g.stack)
	return -g.stack
}
func (g *compiler) slot(t ir.Type) int { return g.reserve(g.alignSize(t)) }
func (g *compiler) save(r reg) int {
	off := g.reserve(8, 8)
	g.store(r, fp, off, 8)
	return off
}
func (g *compiler) reload(r reg, off int) { g.load(r, fp, off, 8, false) }
func (g *compiler) local(id int) int {
	off, ok := g.locals[id]
	if !ok {
		g.fail("missing local %d", id)
	}
	return off
}
func (g *compiler) globalAddr(id int) {
	if off, ok := g.tls[id]; ok {
		g.lea(a, worker, off)
		return
	}
	l := g.globals[id]
	if l == nil {
		g.fail("missing global %d", id)
	}
	g.address(a, l)
}
func (g *compiler) clear(off, n int) {
	if n != 0 {
		g.lea(dst, fp, off)
		g.zeroN(n)
	}
}
func (g *compiler) transfer(out, in, n int) {
	if n == 0 || out == in {
		return
	}
	if n <= 32 {
		i := 0
		for _, width := range []int{8, 4, 2, 1} {
			for i+width <= n {
				g.load(a, fp, in+i, width, false)
				g.store(a, fp, out+i, width)
				i += width
			}
		}
		return
	}
	g.lea(dst, fp, out)
	g.lea(src, fp, in)
	g.copyN(n)
}
func (g *compiler) function(fn *routine) {
	g.fn, g.pos = fn, fn.fn.Pos
	g.stack, g.peak, g.didIO = 0, 0, false
	g.fileCall, g.service = "", ""
	g.loopFacts = nil
	g.end = new(label)
	g.locals = make(map[int]int)
	g.mark(&fn.entry)
	at := g.begin()
	if g.guard != nil {
		if g.poolWorkers != nil {
			g.load(b, worker, stackFloor, 8, false)
		} else {
			g.address(b, g.guard)
			g.load(b, b, 0, 8, false)
		}
		g.mov(c, sp)
		g.cmp(c, b)
		g.branch(below, &g.trap)
	}
	bindings := g.allocateLocals(fn.fn)
	g.incoming = g.save(a)
	g.result = 0
	if !fn.block.regResult {
		g.result = g.slot(fn.fn.Ret)
		g.clear(g.result, g.size(fn.fn.Ret))
	}
	g.homes = g.parameterHomes(fn)
	for i, p := range fn.fn.Params {
		if _, borrowed := g.homes[p.ID]; borrowed {
			continue
		}
		g.reload(src, g.incoming)
		if r, ok := g.registers[p.ID]; ok {
			g.load(r, src, fn.block.params[i], g.width(p.Type), p.Type.IsSigned())
			continue
		}
		off := g.slot(p.Type)
		g.locals[p.ID] = off
		if !aggregate(p.Type) && !p.Type.Is128Bit() {
			n := g.width(p.Type)
			g.load(b, src, fn.block.params[i], n, false)
			g.store(b, fp, off, n)
			continue
		}
		g.lea(src, src, fn.block.params[i])
		g.lea(dst, fp, off)
		g.copyN(g.size(p.Type))
	}
	start := g.stack
	for _, p := range fn.fn.Locals {
		if r, ok := g.registers[p.ID]; ok {
			g.imm(r, 0)
			continue
		}
		g.locals[p.ID] = g.slot(p.Type)
	}
	g.clear(-g.stack, g.stack-start)
	limit, scoped := ir.DiskWriteBudget(fn.fn.Attrs)
	var previous int
	if scoped {
		previous = g.pushDiskLimit(limit)
	}
	g.reserveChannels()
	g.base = g.stack
	g.block(fn.fn.Body)
	if fn.block.regResult {
		g.imm(a, 0)
	}
	g.mark(g.end)
	if scoped {
		// All exits, including fail and ?, reach this point after user defers.
		g.scopedAddress(d)
		g.reload(b, previous)
		g.store(b, d, 16, 8)
	}
	if n := g.size(fn.fn.Ret); n > 0 && !fn.block.regResult {
		g.reload(dst, g.incoming)
		g.lea(src, fp, g.result)
		g.copyN(n)
	}
	for _, v := range bindings {
		g.reload(v.r, v.saved)
	}
	g.frame(at, g.peak)
	g.ret()
}
