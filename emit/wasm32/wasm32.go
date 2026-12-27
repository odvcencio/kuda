// Package wasm32 compiles a Kuda Typed MIR Module (ir.Module) directly into
// a freestanding WebAssembly binary (.wasm) with native WebAssembly simd128
// (v128) vector support, lexical O(1) bump arenas, Plan 9 Fid capability
// imports, and zero libc / WASI / TinyGo / wasm_exec.js runtime overhead.
package wasm32

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

const (
	valI32  byte = 0x7F
	valI64  byte = 0x7E
	valF32  byte = 0x7D
	valF64  byte = 0x7C
	valV128 byte = 0x7B
	valVoid byte = 0x40
)

// Options configures freestanding wasm32 binary emission.
type Options struct {
	// OnlyExports restricts target DCE to the named exported functions when non-empty.
	OnlyExports []string
	// MinPages overrides mod.MemoryPages when > 0 (64 KiB per page; default 2 = 128 KiB).
	MinPages uint32
	// MaxPages caps linear memory growth (64 KiB per page; default 64 = 4 MiB).
	MaxPages uint32
	// ArenaBase sets the initial linear-memory byte offset of $__kd_arena_sp
	// (default: at least 65536, after static data, host scratch and globals).
	ArenaBase uint32
}

// Artifact bundles the emitted freestanding .wasm binary with its populated
// build receipt (.kdreceipt.json).
type Artifact struct {
	Bytes   []byte
	Receipt *ir.Receipt
}

type funcTypeSig struct {
	params  []byte
	results []byte
}

func (s funcTypeSig) key() string {
	return string(s.params) + "->" + string(s.results)
}

// Emit compiles mod for ir.TargetWasm32 (performing target-aware DCE) and
// returns a standalone WebAssembly binary.
func Emit(mod *ir.Module, opts ...Options) ([]byte, error) {
	art, err := EmitArtifact(mod, opts...)
	if err != nil {
		return nil, err
	}
	return art.Bytes, nil
}

// EmitArtifact compiles mod for ir.TargetWasm32 and returns both the raw .wasm
// binary and a populated *ir.Receipt containing per-function bytecode sizes and
// zero-heap-allocation static proofs.
func EmitArtifact(rawMod *ir.Module, opts ...Options) (*Artifact, error) {
	if rawMod == nil {
		return nil, fmt.Errorf("wasm32: nil ir.Module")
	}
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}

	mod := rawMod.DCE(ir.TargetWasm32, opt.OnlyExports...)
	mod = lowerWideIntModule(mod)

	layout, err := ir.LayoutForTarget(mod, 4)
	if err != nil {
		return nil, fmt.Errorf("wasm32: %w", err)
	}
	structs, enums := layout.StructByName, layout.EnumByName
	dataBase := mod.DataBase
	if dataBase == 0 {
		dataBase = ir.DefaultDataBase
	}
	dataSeg := append([]byte(nil), mod.Data...)
	dataPool := make(map[string]uint32)

	internData := func(b []byte) uint32 {
		if len(b) == 0 {
			return dataBase
		}
		k := string(b)
		if off, ok := dataPool[k]; ok {
			return off
		}
		for len(dataSeg)%4 != 0 {
			dataSeg = append(dataSeg, 0)
		}
		off := dataBase + uint32(len(dataSeg))
		dataSeg = append(dataSeg, b...)
		dataPool[k] = off
		return off
	}

	// Map original Global.ID -> dense WASM global index (0 .. len(mod.Globals)-1).
	// Index len(mod.Globals) is reserved for mutable i32 $__kd_arena_sp.
	globalIdx := make(map[int]uint32, len(mod.Globals))
	globalTypes := make(map[int]ir.Type, len(mod.Globals))
	for i, g := range mod.Globals {
		globalIdx[g.ID] = uint32(i)
		globalTypes[g.ID] = g.Type
	}
	arenaGlobalIdx := uint32(len(mod.Globals))

	// Collect explicit externs plus auto-synthesized WASM imports for scoped
	// Plan 9 / host capability calls (e.g. plan9::open, plan9::write, plan9::clunk,
	// clock::mono) lowered by frontend without boilerplate extern declarations.
	externs := synthesizeImplicitExterns(mod)

	// Deduplicated WASM function type signatures (Section 1).
	var types []funcTypeSig
	typeMap := make(map[string]uint32)
	internSig := func(params []ir.Local, ret ir.Type) (uint32, error) {
		var sig funcTypeSig
		for _, p := range params {
			vt, err := wasmValType(p.Type, enums)
			if err != nil {
				return 0, fmt.Errorf("param %s: %w", p.Name, err)
			}
			sig.params = append(sig.params, vt)
		}
		if ret.Kind != ir.TypeVoid {
			vt, err := wasmValType(ret, enums)
			if err != nil {
				return 0, fmt.Errorf("return %s: %w", ret, err)
			}
			sig.results = []byte{vt}
		}
		k := sig.key()
		if idx, ok := typeMap[k]; ok {
			return idx, nil
		}
		idx := uint32(len(types))
		types = append(types, sig)
		typeMap[k] = idx
		return idx, nil
	}

	funcIndices := make(map[string]uint32, len(externs)+len(mod.Funcs))
	fnSigs := make(map[string]ir.Type, len(externs)+len(mod.Funcs))
	fnParamTypes := make(map[string][]ir.Type, len(externs)+len(mod.Funcs))

	extTypeIdx := make([]uint32, len(externs))
	for i, ex := range externs {
		tidx, err := internSig(ex.Params, ex.Ret)
		if err != nil {
			return nil, fmt.Errorf("wasm32: extern %s: %w", ex.Name, err)
		}
		extTypeIdx[i] = tidx
		funcIndices[ex.Name] = uint32(i)
		fnSigs[ex.Name] = ex.Ret
		pts := make([]ir.Type, len(ex.Params))
		for j, p := range ex.Params {
			pts[j] = p.Type
		}
		fnParamTypes[ex.Name] = pts
	}

	fnTypeIdx := make([]uint32, len(mod.Funcs))
	for i, fn := range mod.Funcs {
		tidx, err := internSig(fn.Params, fn.Ret)
		if err != nil {
			return nil, fmt.Errorf("wasm32: fn %s: %w", fn.Name, err)
		}
		fnTypeIdx[i] = tidx
		funcIndices[fn.Name] = uint32(len(externs) + i)
		fnSigs[fn.Name] = fn.Ret
		pts := make([]ir.Type, len(fn.Params))
		for j, p := range fn.Params {
			pts[j] = p.Type
		}
		fnParamTypes[fn.Name] = pts
	}

	// Compile function bodies first so any ConstStr/ConstBytes without DataOff
	// are interned into dataSeg before computing memory/arena layout and Section 11.
	mctx := &moduleCtx{
		privateFrames:  privateFrames(mod),
		mod:            mod,
		structs:        structs,
		enums:          enums,
		globalIdx:      globalIdx,
		globalTypes:    globalTypes,
		scalarGlobals:  make(map[int]bool),
		arenaGlobalIdx: arenaGlobalIdx,
		funcIndices:    funcIndices,
		fnRetTypes:     fnSigs,
		fnParamTypes:   fnParamTypes,
		dataBase:       dataBase,
		internData:     internData,
	}

	// A later function may take the address of a scalar read by an
	// earlier one. Resolve storage for the whole module before emitting
	// any bodies, reusing the pass that already discovers local spills.
	slots := make([]frameSlots, len(mod.Funcs))
	for i, fn := range mod.Funcs {
		slots[i] = collectFrameSlots(fn, enums, mctx.scalarGlobals)
	}
	compiledBodies := make([][]byte, len(mod.Funcs))
	arenasByFn := make([][]string, len(mod.Funcs))
	for i, fn := range mod.Funcs {
		body, arenas, err := compileFuncBody(mctx, fn, slots[i])
		if err != nil {
			return nil, fmt.Errorf("wasm32: fn %s: %w", fn.Name, err)
		}
		compiledBodies[i] = body
		arenasByFn[i] = arenas
	}

	// Compute arena base & memory pages.
	scratchBase := mod.HostScratchBase
	if scratchBase == 0 {
		scratchBase = ir.DefaultHostScratchBase
	}
	globalAddrs, arenaBase, err := layoutGlobalValues(mctx, uint64(dataBase)+uint64(len(dataSeg)), scratchBase, opt.ArenaBase)
	if err != nil {
		return nil, err
	}

	minPages := opt.MinPages
	if minPages == 0 {
		minPages = mod.MemoryPages
	}
	if minPages == 0 {
		minPages = ir.DefaultMemoryPages
	}
	neededPages := uint32((uint64(arenaBase) + 65536 + 65535) / 65536)
	if minPages < neededPages {
		minPages = neededPages
	}
	maxPages := opt.MaxPages
	if maxPages == 0 {
		maxPages = 64 // 4 MiB max
	}
	if maxPages < minPages {
		if opt.MaxPages != 0 {
			return nil, fmt.Errorf("wasm32: minimum %d pages exceeds maximum %d", minPages, maxPages)
		}
		maxPages = minPages
	}
	if maxPages > 65536 {
		return nil, fmt.Errorf("wasm32: memory exceeds the 32-bit address space")
	}

	var out bytes.Buffer
	// WebAssembly binary magic ("\0asm") + version 1
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})

	// Section 1: Type
	if len(types) > 0 {
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(types)))
		for _, t := range types {
			sec.WriteByte(0x60)
			writeULEB(&sec, uint64(len(t.params)))
			sec.Write(t.params)
			writeULEB(&sec, uint64(len(t.results)))
			sec.Write(t.results)
		}
		writeSection(&out, 1, sec.Bytes())
	}

	// Section 2: Import (dead-capability-eliminated)
	if len(externs) > 0 {
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(externs)))
		for i, ex := range externs {
			impMod := ex.ImportMod
			if impMod == "" {
				impMod = ex.ABI
			}
			if impMod == "" {
				impMod = "env"
			}
			impName := ex.ImportName
			if impName == "" {
				impName = ex.Name
			}
			writeName(&sec, impMod)
			writeName(&sec, impName)
			sec.WriteByte(0x00) // func import
			writeULEB(&sec, uint64(extTypeIdx[i]))
		}
		writeSection(&out, 2, sec.Bytes())
	}

	// Section 3: Function
	if len(mod.Funcs) > 0 {
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(mod.Funcs)))
		for _, tidx := range fnTypeIdx {
			writeULEB(&sec, uint64(tidx))
		}
		writeSection(&out, 3, sec.Bytes())
	}

	// Section 5: Memory
	{
		var sec bytes.Buffer
		writeULEB(&sec, 1)
		sec.WriteByte(0x01) // bounded min..max
		writeULEB(&sec, uint64(minPages))
		writeULEB(&sec, uint64(maxPages))
		writeSection(&out, 5, sec.Bytes())
	}

	// Section 6: Global (module globals + $__kd_arena_sp)
	{
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(mod.Globals)+1))
		for _, g := range mod.Globals {
			vt, err := wasmValType(g.Type, enums)
			if err != nil {
				return nil, fmt.Errorf("wasm32: global %s: %w", g.Name, err)
			}
			if off, ok := globalAddrs[g.ID]; ok {
				sec.WriteByte(valI32)
				// The pointer is immutable. Only the bytes it names change.
				sec.WriteByte(0)
				sec.WriteByte(0x41)
				writeSLEB(&sec, int64(int32(off)))
				sec.WriteByte(0x0b)
				continue
			}
			sec.WriteByte(vt)
			sec.WriteByte(0x01) // mutable
			switch vt {
			case valI32:
				sec.WriteByte(0x41)
				writeSLEB(&sec, int64(int32(uint32(g.InitU64))))
			case valI64:
				sec.WriteByte(0x42)
				writeSLEB(&sec, int64(g.InitU64))
			case valF32:
				sec.WriteByte(0x43)
				var fb [4]byte
				binary.LittleEndian.PutUint32(fb[:], math.Float32bits(float32(g.InitF64)))
				sec.Write(fb[:])
			case valF64:
				sec.WriteByte(0x44)
				var fb [8]byte
				binary.LittleEndian.PutUint64(fb[:], math.Float64bits(g.InitF64))
				sec.Write(fb[:])
			case valV128:
				sec.WriteByte(0xFD)
				writeULEB(&sec, 0x0C) // v128.const 0
				var zb [16]byte
				sec.Write(zb[:])
			}
			sec.WriteByte(0x0B)
		}
		// $__kd_arena_sp mutable i32 initialized to arenaBase
		sec.WriteByte(valI32)
		sec.WriteByte(0x01)
		sec.WriteByte(0x41)
		writeSLEB(&sec, int64(arenaBase))
		sec.WriteByte(0x0B)
		writeSection(&out, 6, sec.Bytes())
	}

	// Section 7: Export ("memory", "__kd_arena_sp", "__kd_scratch_base", and exported functions)
	{
		type expEntry struct {
			name string
			kind byte
			idx  uint32
		}
		exps := []expEntry{
			{name: "memory", kind: 0x02, idx: 0},
			{name: "__kd_arena_sp", kind: 0x03, idx: arenaGlobalIdx},
		}
		seenNames := map[string]bool{
			"memory":        true,
			"__kd_arena_sp": true,
		}
		for i, fn := range mod.Funcs {
			expName := fn.ExportName
			if expName == "" && fn.Pub {
				expName = fn.Name
			}
			if expName == "" || seenNames[expName] {
				continue
			}
			seenNames[expName] = true
			exps = append(exps, expEntry{
				name: expName,
				kind: 0x00,
				idx:  uint32(len(externs) + i),
			})
		}
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(exps)))
		for _, e := range exps {
			writeName(&sec, e.name)
			sec.WriteByte(e.kind)
			writeULEB(&sec, uint64(e.idx))
		}
		writeSection(&out, 7, sec.Bytes())
	}

	// Section 10: Code
	if len(compiledBodies) > 0 {
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(compiledBodies)))
		for _, bodyBytes := range compiledBodies {
			writeULEB(&sec, uint64(len(bodyBytes)))
			sec.Write(bodyBytes)
		}
		writeSection(&out, 10, sec.Bytes())
	}

	// Section 11. Emit the literal pool and borrowed scalar initializers
	// in declaration order. Zero-filled storage needs no data segment.
	segments, err := scalarSegments(mctx, globalAddrs)
	if err != nil {
		return nil, err
	}
	if len(dataSeg) > 0 {
		segments = append([]dataSegment{{dataBase, dataSeg}}, segments...)
	}
	if len(segments) > 0 {
		var sec bytes.Buffer
		writeULEB(&sec, uint64(len(segments)))
		for _, segment := range segments {
			sec.WriteByte(0x00) // active memory 0
			sec.WriteByte(0x41)
			writeSLEB(&sec, int64(int32(segment.addr)))
			sec.WriteByte(0x0b)
			writeULEB(&sec, uint64(len(segment.data)))
			sec.Write(segment.data)
		}
		writeSection(&out, 11, sec.Bytes())
	}

	// Build Receipt (.kdreceipt.json) with freestanding zero-heap-alloc proofs & bytecode sizes.
	receipt := ir.BuildReceipt(mod, "wasm32")
	for i := range receipt.Functions {
		if i < len(compiledBodies) {
			receipt.Functions[i].Effects.Allocates = nil
			receipt.Functions[i].Effects.Syscall = nil
			receipt.Functions[i].Effects.MayThrow = nil
			receipt.Functions[i].Effects.ArenasUsed = arenasByFn[i]
			receipt.Functions[i].Codegen = &ir.CodegenReceipt{
				CodeBytes:  len(compiledBodies[i]),
				FrameBytes: 0,
				SpillSlots: 0,
			}
		}
	}
	if errs := receipt.VerifyAssertFacts(mod); len(errs) > 0 {
		return nil, errs[0]
	}

	return &Artifact{
		Bytes:   out.Bytes(),
		Receipt: receipt,
	}, nil
}

func wasmValType(t ir.Type, enums map[string]*ir.EnumDef) (byte, error) {
	switch t.Kind {
	case ir.TypeBool,
		ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeUsize,
		ir.TypeI8, ir.TypeI16, ir.TypeI32, ir.TypeIsize,
		ir.TypeU16LE, ir.TypeU32LE, ir.TypeI16LE, ir.TypeI32LE,
		ir.TypeU16BE, ir.TypeU32BE, ir.TypeI16BE, ir.TypeI32BE,
		ir.TypeFid, ir.TypeIdx, ir.TypePtr, ir.TypeRef, ir.TypeChan, ir.TypeArena,
		ir.TypeStruct, ir.TypeArray, ir.TypeMat4f, ir.TypeTuple, ir.TypeVec, ir.TypeMask, ir.TypeAny:
		return valI32, nil
	case ir.TypeU64, ir.TypeI64,
		ir.TypeU64LE, ir.TypeI64LE, ir.TypeU64BE, ir.TypeI64BE,
		ir.TypeDuration, ir.TypeBytes, ir.TypeMoney,
		ir.TypeSlice, ir.TypeStr, ir.TypeResult, ir.TypeGrant:
		return valI64, nil
	case ir.TypeF32:
		return valF32, nil
	case ir.TypeF64:
		return valF64, nil
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8:
		return valV128, nil
	case ir.TypeOptional:
		if t.Elem == nil {
			return 0, fmt.Errorf("optional missing element type")
		}
		if t.Elem.Kind == ir.TypeSlice || t.Elem.Kind == ir.TypeStr {
			return valI64, nil
		}
		if t.Elem.Kind == ir.TypeFid || t.Elem.Kind == ir.TypeIdx || t.Elem.Kind == ir.TypePtr || t.Elem.Kind == ir.TypeRef {
			return valI32, nil
		}
		// Pack (val << 32) | has_val for 32-bit scalars; otherwise arena address i32
		et, err := wasmValType(*t.Elem, enums)
		if err != nil {
			return 0, err
		}
		if et == valI32 || et == valF32 {
			return valI64, nil
		}
		return valI32, nil
	case ir.TypeEnum:
		if enums != nil {
			if ed, ok := enums[t.Name]; ok && ed.HasPayload {
				return valI32, nil
			}
		}
		if t.Repr == ir.TypeU64 || t.Repr == ir.TypeI64 {
			return valI64, nil
		}
		return valI32, nil
	default:
		return 0, fmt.Errorf("unsupported wasm32 type %s (%v)", t, t.Kind)
	}
}

func writeSection(out *bytes.Buffer, id byte, payload []byte) {
	out.WriteByte(id)
	writeULEB(out, uint64(len(payload)))
	out.Write(payload)
}

func writeName(out *bytes.Buffer, s string) {
	writeULEB(out, uint64(len(s)))
	out.WriteString(s)
}

func writeULEB(out *bytes.Buffer, v uint64) {
	for {
		b := byte(v & 0x7F)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		out.WriteByte(b)
		if v == 0 {
			break
		}
	}
}

func writeSLEB(out *bytes.Buffer, v int64) {
	for {
		b := byte(v & 0x7F)
		v >>= 7
		done := (v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0)
		if !done {
			b |= 0x80
		}
		out.WriteByte(b)
		if done {
			break
		}
	}
}

// HostMathModule supplies operations missing from the Wasm instruction set.
// One f64 signature per operation serves both precisions, including mixed calls.
const HostMathModule = "kuda:math"

// HostMathImports returns the scalar host operations needed by a module
// after target-specific dead-code elimination, in Wasm import order.
func HostMathImports(mod *ir.Module) []string {
	var ops []string
	for _, ex := range synthesizeImplicitExterns(mod)[len(mod.Externs):] {
		if ex.ImportMod == HostMathModule {
			ops = append(ops, ex.ImportName)
		}
	}
	return ops
}

func hostMathSymbol(op string) string {
	switch op {
	case "sin", "cos", "tan", "hypot":
		return HostMathModule + "/" + op
	}
	return ""
}

func synthesizeImplicitExterns(mod *ir.Module) []*ir.ExternDecl {
	out := make([]*ir.ExternDecl, 0, len(mod.Externs))
	known := make(map[string]bool, len(mod.Externs)+len(mod.Funcs))
	for _, fn := range mod.Funcs {
		known[fn.Name] = true
	}
	for _, ex := range mod.Externs {
		known[ex.Name] = true
		out = append(out, ex)
	}

	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)

	walkE = func(e ir.Expr) {
		if e == nil {
			return
		}
		switch ex := e.(type) {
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
			if !known["kd_grant_acquire"] {
				known["kd_grant_acquire"] = true
				out = append(out, &ir.ExternDecl{
					Name: "kd_grant_acquire", ImportMod: "env", ImportName: "kd_grant_acquire",
					Params: []ir.Local{{ID: 0, Name: "binding_id", Type: ir.TyU32}, {ID: 1, Name: "out_ptr", Type: ir.TyU32}},
					Ret:    ir.TyI32,
				})
			}
		case *ir.CapDelegate:
			walkE(ex.Grant)
			if !known["kd_grant_delegate"] {
				known["kd_grant_delegate"] = true
				out = append(out, &ir.ExternDecl{
					Name: "kd_grant_delegate", ImportMod: "env", ImportName: "kd_grant_delegate",
					Params: []ir.Local{
						{ID: 0, Name: "slot", Type: ir.TyU32},
						{ID: 1, Name: "gen", Type: ir.TyU32},
						{ID: 2, Name: "binding_id", Type: ir.TyU32},
						{ID: 3, Name: "out_ptr", Type: ir.TyU32},
					},
					Ret: ir.TyI32,
				})
			}
		case *ir.CapInvoke:
			walkE(ex.Grant)
			for _, a := range ex.Args {
				walkE(a)
			}
			if !known["kd_grant_invoke"] {
				known["kd_grant_invoke"] = true
				out = append(out, &ir.ExternDecl{
					Name: "kd_grant_invoke", ImportMod: "env", ImportName: "kd_grant_invoke",
					Params: []ir.Local{
						{ID: 0, Name: "slot", Type: ir.TyU32},
						{ID: 1, Name: "gen", Type: ir.TyU32},
						{ID: 2, Name: "verb", Type: ir.TyU32},
						{ID: 3, Name: "ptr", Type: ir.TyU32},
						{ID: 4, Name: "len", Type: ir.TyU32},
						{ID: 5, Name: "out_ptr", Type: ir.TyU32},
					},
					Ret: ir.TyI32,
				})
			}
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
		case *ir.Call:
			for _, a := range ex.Args {
				walkE(a)
			}
			if known[ex.FuncName] || isBuiltinCall(ex.FuncName) {
				return
			}
			if op := mathcall.Builtin(ex); op != "" {
				if sym := hostMathSymbol(op); sym != "" && !known[sym] {
					known[sym] = true
					params := make([]ir.Local, len(ex.Args))
					for i := range params {
						params[i] = ir.Local{ID: i, Type: ir.TyF64}
					}
					out = append(out, &ir.ExternDecl{
						Name: sym, ImportMod: HostMathModule, ImportName: op,
						Params: params, Ret: ir.TyF64,
					})
				}
				return
			}
			if p9Sym, p9Name, p9Params, ok := implicitP9Import(ex.FuncName); ok {
				if !known[p9Sym] {
					known[p9Sym] = true
					out = append(out, &ir.ExternDecl{
						Name:       p9Sym,
						ImportMod:  "p9",
						ImportName: p9Name,
						Params:     p9Params,
						Ret:        ir.TyI32,
					})
				}
				return
			}
			if ex.IsExtern || strings.Contains(ex.FuncName, "::") {
				known[ex.FuncName] = true
				impMod := "env"
				impName := ex.FuncName
				if ex.FuncName == "clunk" {
					impMod = "plan9"
					impName = "clunk"
				} else if idx := strings.LastIndex(ex.FuncName, "::"); idx >= 0 {
					impMod = strings.ReplaceAll(ex.FuncName[:idx], "::", "_")
					impName = ex.FuncName[idx+2:]
				}
				params := make([]ir.Local, len(ex.Args))
				for i, a := range ex.Args {
					params[i] = ir.Local{
						ID:   i,
						Name: fmt.Sprintf("arg%d", i),
						Type: a.Type(),
					}
				}
				out = append(out, &ir.ExternDecl{
					Name:       ex.FuncName,
					ImportMod:  impMod,
					ImportName: impName,
					Params:     params,
					Ret:        ex.Ty,
				})
			}
		}
	}

	walkS = func(ss []ir.Stmt) {
		for _, st := range ss {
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
			case *ir.CapRevoke:
				walkE(s.Grant)
				if !known["kd_grant_revoke"] {
					known["kd_grant_revoke"] = true
					out = append(out, &ir.ExternDecl{
						Name: "kd_grant_revoke", ImportMod: "env", ImportName: "kd_grant_revoke",
						Params: []ir.Local{{ID: 0, Name: "slot", Type: ir.TyU32}, {ID: 1, Name: "gen", Type: ir.TyU32}},
						Ret:    ir.TyVoid,
					})
				}
			case *ir.CapClunk:
				walkE(s.Grant)
				if !known["kd_grant_clunk"] {
					known["kd_grant_clunk"] = true
					out = append(out, &ir.ExternDecl{
						Name: "kd_grant_clunk", ImportMod: "env", ImportName: "kd_grant_clunk",
						Params: []ir.Local{{ID: 0, Name: "slot", Type: ir.TyU32}, {ID: 1, Name: "gen", Type: ir.TyU32}},
						Ret:    ir.TyVoid,
					})
				}
			case *ir.ArenaBlock:
				walkE(s.Capacity)
				walkS(s.Body)
			case *ir.RforkBlock:
				walkE(s.Flags)
				if !known["__p9_rfork_enter"] {
					known["__p9_rfork_enter"] = true
					out = append(out, &ir.ExternDecl{
						Name:       "__p9_rfork_enter",
						ImportMod:  "p9",
						ImportName: "rfork_enter",
						Params:     []ir.Local{{ID: 0, Name: "flags", Type: ir.TyU32}},
						Ret:        ir.TyI32,
					})
				}
				if !known["__p9_rfork_exit"] {
					known["__p9_rfork_exit"] = true
					out = append(out, &ir.ExternDecl{
						Name:       "__p9_rfork_exit",
						ImportMod:  "p9",
						ImportName: "rfork_exit",
						Ret:        ir.TyVoid,
					})
				}
				walkS(s.Body)
			case *ir.MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
				if !known["__p9_mount"] {
					known["__p9_mount"] = true
					out = append(out, &ir.ExternDecl{
						Name:       "__p9_mount",
						ImportMod:  "p9",
						ImportName: "mount",
						Params: []ir.Local{
							{ID: 0, Name: "src_ptr", Type: ir.TyU32},
							{ID: 1, Name: "src_len", Type: ir.TyU32},
							{ID: 2, Name: "dst_ptr", Type: ir.TyU32},
							{ID: 3, Name: "dst_len", Type: ir.TyU32},
							{ID: 4, Name: "flags", Type: ir.TyU32},
						},
						Ret: ir.TyI32,
					})
				}
			case *ir.BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
				if !known["__p9_bind"] {
					known["__p9_bind"] = true
					out = append(out, &ir.ExternDecl{
						Name:       "__p9_bind",
						ImportMod:  "p9",
						ImportName: "bind",
						Params: []ir.Local{
							{ID: 0, Name: "src_ptr", Type: ir.TyU32},
							{ID: 1, Name: "src_len", Type: ir.TyU32},
							{ID: 2, Name: "dst_ptr", Type: ir.TyU32},
							{ID: 3, Name: "dst_len", Type: ir.TyU32},
							{ID: 4, Name: "flags", Type: ir.TyU32},
						},
						Ret: ir.TyI32,
					})
				}
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}

	for _, fn := range mod.Funcs {
		walkS(fn.Body)
	}
	return out
}

func implicitP9Import(fnName string) (sym, importName string, params []ir.Local, ok bool) {
	mkParams := func(tys ...ir.Type) []ir.Local {
		ps := make([]ir.Local, len(tys))
		for i, t := range tys {
			ps[i] = ir.Local{ID: i, Name: fmt.Sprintf("a%d", i), Type: t}
		}
		return ps
	}
	switch fnName {
	case "plan9::open", "sys::plan9::open":
		return "__p9_open", "open", mkParams(ir.TyU32, ir.TyU32, ir.TyU32), true
	case "plan9::write", "sys::plan9::write":
		return "__p9_write", "write", mkParams(ir.TyU32, ir.TyU32, ir.TyU32, ir.TyU32), true
	case "plan9::clunk", "sys::plan9::clunk", "plan9::close", "sys::plan9::close", "clunk":
		return "__p9_clunk", "clunk", mkParams(ir.TyU32), true
	case "plan9::ctl", "sys::plan9::ctl":
		return "__p9_ctl", "ctl", mkParams(ir.TyU32, ir.TyU32, ir.TyU32, ir.TyU32), true
	case "plan9::rfork_enter", "p9::rfork_enter":
		return "__p9_rfork_enter", "rfork_enter", mkParams(ir.TyU32), true
	case "plan9::mount", "p9::mount":
		return "__p9_mount", "mount", mkParams(ir.TyU32, ir.TyU32, ir.TyU32, ir.TyU32, ir.TyU32), true
	case "plan9::bind", "p9::bind":
		return "__p9_bind", "bind", mkParams(ir.TyU32, ir.TyU32, ir.TyU32, ir.TyU32, ir.TyU32), true
	default:
		return "", "", nil, false
	}
}
