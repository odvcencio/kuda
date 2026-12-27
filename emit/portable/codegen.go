package portable

import (
	"fmt"
	"go/format"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/emit/internal/gocleanup"
	"github.com/odvcencio/kuda/emit/internal/goliteral"
	"github.com/odvcencio/kuda/emit/internal/goview"
	"github.com/odvcencio/kuda/emit/internal/gowide"
	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

// EmitGoSource lowers a Kuda Typed MIR module into a self-contained pure-Go
// `package main` source file with zero external dependencies and zero CGo.
func EmitGoSource(mod *ir.Module) ([]byte, error) {
	if mod == nil {
		return nil, fmt.Errorf("portable: nil module")
	}
	cg := newCodegen(mod)
	src, err := cg.emit()
	if err != nil {
		return nil, err
	}
	formatted, err := format.Source([]byte(src))
	if err != nil {
		return nil, fmt.Errorf("portable: gofmt generated source: %w\n%s", err, src)
	}
	return formatted, nil
}

type features struct {
	fmt        bool
	os         bool
	io         bool
	strings    bool
	bytes      bool
	strconv    bool
	math       bool
	mathBits   bool
	wideInt    bool
	binary     bool
	sync       bool
	time       bool
	rand       bool
	unsafe     bool
	atomic     bool
	runtimePkg bool
	arena      bool
	trace      bool
	plan9NS    bool
	strOps     bool
	printOps   bool
	osIO       bool
	fsOps      bool
	diskBudget bool
	simd       bool
	moneyBps   bool
	memOps     bool
	wireCodec  bool
	p9Stub     bool
}

type codegen struct {
	mod       *ir.Module
	structs   map[string]*ir.StructDef
	enums     map[string]*ir.EnumDef
	funcs     map[string]*ir.Func
	externs   map[string]*ir.ExternDecl
	globals   map[int]*ir.Global
	optTypes  map[string]ir.Type
	resTypes  map[string]ir.Type
	liveFuncs []*ir.Func
	liveGlobs []*ir.Global
	feat      features
	tmpSeq    int
}

func newCodegen(mod *ir.Module) *codegen {
	cg := &codegen{
		mod:      mod,
		structs:  make(map[string]*ir.StructDef, len(mod.Structs)),
		enums:    make(map[string]*ir.EnumDef, len(mod.Enums)),
		funcs:    make(map[string]*ir.Func, len(mod.Funcs)),
		externs:  make(map[string]*ir.ExternDecl, len(mod.Externs)),
		globals:  make(map[int]*ir.Global, len(mod.Globals)),
		optTypes: make(map[string]ir.Type),
		resTypes: make(map[string]ir.Type),
	}
	for _, s := range mod.Structs {
		cg.structs[s.Name] = s
	}
	for _, e := range mod.Enums {
		cg.enums[e.Name] = e
	}
	for _, ex := range mod.Externs {
		cg.externs[ex.Name] = ex
	}
	for _, g := range mod.Globals {
		cg.globals[g.ID] = g
	}
	for _, fn := range mod.Funcs {
		if fn.Targets == 0 || fn.Targets.Has(ir.TargetC23) || fn.Targets.Has(ir.TargetGoPkg) {
			cg.funcs[fn.Name] = fn
		}
	}
	return cg
}

func (cg *codegen) nextTmp() string {
	cg.tmpSeq++
	return fmt.Sprintf("kdT%d", cg.tmpSeq)
}

func (cg *codegen) collectReachable() {
	liveFn := make(map[string]bool)
	liveGlob := make(map[int]bool)
	var queue []string

	enqueue := func(name string) {
		if !liveFn[name] {
			if _, ok := cg.funcs[name]; ok {
				liveFn[name] = true
				queue = append(queue, name)
			}
		}
	}

	if _, ok := cg.funcs["main"]; ok {
		enqueue("main")
	} else {
		for _, fn := range cg.mod.Funcs {
			if fn.ExportName != "" || fn.Pub {
				enqueue(fn.Name)
			}
		}
	}

	var owner *ir.Func
	var scanExpr func(ir.Expr)
	var scanStmts func([]ir.Stmt)

	scanType := func(t ir.Type) {
		cg.registerType(t)
	}

	scanExpr = func(e ir.Expr) {
		if e == nil {
			return
		}
		scanType(e.Type())
		if e.Type().Is128Bit() {
			cg.feat.wideInt = true
			cg.feat.math = true
			cg.feat.mathBits = true
		}
		switch ex := e.(type) {
		case *ir.ConstInt128:
			cg.feat.wideInt = true
			cg.feat.math = true
			cg.feat.mathBits = true
		case *ir.MulHigh:
			cg.feat.wideInt = true
			cg.feat.math = true
			cg.feat.mathBits = true
			scanExpr(ex.Left)
			scanExpr(ex.Right)
		case *ir.ConstFloat:
			if goliteral.NeedsBits(ex.Val, ex.Ty.Kind) {
				cg.feat.math = true
			}
		case *ir.GlobalGet:
			liveGlob[ex.GlobalID] = true
		case *ir.Unary:
			scanExpr(ex.Operand)
		case *ir.Binary:
			if mathcall.InvalidResult(owner, ex) {
				cg.feat.math = true
			}
			scanExpr(ex.Left)
			scanExpr(ex.Right)
		case *ir.Cast:
			scanType(ex.DstTy)
			scanExpr(ex.Src)
		case *ir.FieldGet:
			scanExpr(ex.Base)
		case *ir.IndexGet:
			scanExpr(ex.Base)
			scanExpr(ex.Index)
		case *ir.StructLit:
			for _, f := range ex.Fields {
				scanExpr(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range ex.Elems {
				scanExpr(el)
			}
		case *ir.TupleLit:
			cg.registerType(ex.Ty)
			for _, el := range ex.Elems {
				scanExpr(el)
			}
		case *ir.TupleGet:
			cg.registerType(ex.Ty)
			scanExpr(ex.Base)
		case *ir.CapAcquire:
			cg.registerType(ex.Ty)
		case *ir.CapInvoke:
			cg.registerType(ex.Ty)
			scanExpr(ex.Grant)
			for _, a := range ex.Args {
				scanExpr(a)
			}
		case *ir.CapDelegate:
			cg.registerType(ex.Ty)
			scanExpr(ex.Grant)
		case *ir.MakeEnum:
			for _, p := range ex.Payload {
				scanExpr(p)
			}
		case *ir.TagOf:
			scanExpr(ex.Val)
		case *ir.MemLoad:
			cg.feat.memOps = true
			cg.feat.binary = true
			scanExpr(ex.Addr)
		case *ir.MemEq:
			cg.feat.bytes = true
			scanExpr(ex.A)
			scanExpr(ex.B)
			scanExpr(ex.Len)
		case *ir.SliceMake:
			scanExpr(ex.Ptr)
			scanExpr(ex.Len)
		case *ir.SlicePtr:
			scanExpr(ex.Slice)
		case *ir.SliceLen:
			scanExpr(ex.Slice)
		case *ir.SliceSub:
			scanExpr(ex.Slice)
			scanExpr(ex.Start)
			scanExpr(ex.End)
		case *ir.SimdOp:
			cg.feat.simd = true
			cg.feat.math = true
			for _, a := range ex.Args {
				scanExpr(a)
			}
		case *ir.MathUnary:
			cg.feat.math = true
			scanExpr(ex.Arg)
		case *ir.MathBinary:
			cg.feat.math = true
			scanExpr(ex.A)
			scanExpr(ex.B)
		case *ir.ChanMake:
			scanExpr(ex.Cap)
		case *ir.RecvExpr:
			scanExpr(ex.Channel)
		case *ir.TryExpr:
			scanExpr(ex.Operand)
			if ex.TraceBuf != nil {
				cg.feat.trace = true
				scanExpr(ex.TraceBuf)
			}
		case *ir.ResultMake:
			cg.registerType(ex.Ty)
			scanExpr(ex.Value)
		case *ir.ResultTag:
			scanExpr(ex.Base)
		case *ir.ResultPayload:
			scanExpr(ex.Base)
		case *ir.HostGetProp:
			scanExpr(ex.Obj)
		case *ir.Call:
			cg.noteCallFeature(ex.FuncName)
			if _, needsMath := cg.scalarMath(ex); needsMath {
				cg.feat.math = true
			}
			if !ex.IsExtern {
				enqueue(ex.FuncName)
			}
			for _, a := range ex.Args {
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
				liveGlob[s.GlobalID] = true
				scanExpr(s.Val)
			case *ir.FieldSet:
				scanExpr(s.Base)
				scanExpr(s.Val)
			case *ir.IndexSet:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Val)
			case *ir.SimdStore:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Value)
				scanExpr(s.Mask)
			case *ir.MemStore:
				if !scalarStore(s) {
					cg.feat.memOps = true
					cg.feat.binary = true
				}
				scanExpr(s.Addr)
				scanExpr(s.Val)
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
			case *ir.TraceAppend:
				cg.feat.trace = true
				scanExpr(s.Buffer)
			case *ir.Defer:
				scanStmts(s.Body)
			case *ir.ArenaBlock:
				cg.feat.arena = true
				scanExpr(s.Capacity)
				scanStmts(s.Body)
			case *ir.RforkBlock:
				cg.feat.plan9NS = true
				cg.feat.sync = true
				cg.feat.strings = true
				scanExpr(s.Flags)
				scanStmts(s.Body)
			case *ir.MountStmt:
				cg.feat.plan9NS = true
				cg.feat.sync = true
				cg.feat.strings = true
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ir.BindStmt:
				cg.feat.plan9NS = true
				cg.feat.sync = true
				cg.feat.strings = true
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ir.ParBlock:
				cg.feat.sync = true
				for _, br := range s.Branches {
					scanStmts(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					if _, ok := timeoutArmDurExpr(arm); ok {
						cg.feat.time = true
					}
					scanExpr(arm.Channel)
					scanExpr(arm.SendVal)
					scanStmts(arm.Body)
				}
			case *ir.SendStmt:
				scanExpr(s.Channel)
				scanExpr(s.Val)
			case *ir.CapRevoke:
				scanExpr(s.Grant)
			case *ir.CapClunk:
				scanExpr(s.Grant)
			case *ir.Eval:
				scanExpr(s.Expr)
			}
		}
	}

	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		fn := cg.funcs[name]
		cg.liveFuncs = append(cg.liveFuncs, fn)
		if _, ok := ir.DiskWriteBudget(fn.Attrs); ok {
			cg.feat.atomic = true
			cg.feat.diskBudget = true
		}
		scanType(fn.Ret)
		for _, p := range fn.Params {
			scanType(p.Type)
		}
		for _, l := range fn.Locals {
			scanType(l.Type)
		}
		owner = fn
		scanStmts(fn.Body)
	}

	sort.Slice(cg.liveFuncs, func(i, j int) bool {
		return cg.liveFuncs[i].Name < cg.liveFuncs[j].Name
	})

	for _, g := range cg.mod.Globals {
		if liveGlob[g.ID] {
			if !g.InitNull && g.Type.IsFloat() && goliteral.NeedsBits(g.InitF64, g.Type.Kind) {
				cg.feat.math = true
			}
			scanType(g.Type)
			cg.liveGlobs = append(cg.liveGlobs, g)
		}
	}
	for _, s := range cg.mod.Structs {
		for _, f := range s.Fields {
			scanType(f.Type)
		}
		if s.Repr == ir.ReprWire || s.Repr == ir.ReprPacked {
			cg.feat.binary = true
			cg.feat.wireCodec = true
		}
	}
	for _, e := range cg.mod.Enums {
		for _, v := range e.Variants {
			for _, pt := range v.PayloadTypes {
				scanType(pt)
			}
			for _, pf := range v.PayloadFields {
				scanType(pf.Type)
			}
		}
	}
}

func (cg *codegen) noteCallFeature(name string) {
	switch name {
	case "println", "print", "eprintln", "eprint",
		"fmt::println", "fmt::print", "fmt::eprintln", "fmt::eprint",
		"log::debug", "log::info", "log::warn", "log::error",
		"io::println":
		cg.feat.printOps = true
		cg.feat.fmt = true
		cg.feat.os = true
		cg.feat.strings = true
	case "os::env":
		cg.feat.osIO = true
		cg.feat.os = true
		cg.registerType(ir.OptionalOf(ir.TyStr))
	case "os::argc", "os::argv", "os::exit":
		cg.feat.osIO = true
		cg.feat.os = true
	case "fs::exists", "fs::read_file", "fs::write_file", "fs::create_executable", "fs::mmap_ro", "fs::munmap":
		cg.feat.osIO = true
		cg.feat.fsOps = true
		cg.feat.os = true
		cg.feat.arena = true
	case "os::cpu_count", "sys::cpu_count", "par::cpu_count", "cpu::count":
		cg.feat.runtimePkg = true
	case "atomic::load_i64", "atomic::store_i64", "atomic::add_i64", "atomic::sub_i64",
		"atomic::cas_i64", "atomic::xchg_i64", "atomic::fence",
		"cancel::token", "cancel::trigger", "cancel::is_cancelled":
		cg.feat.atomic = true
	case "mem::rss_bytes":
		cg.feat.runtimePkg = true
	case "disk::set_write_budget", "disk::bytes_written":
		cg.feat.atomic = true
		cg.feat.diskBudget = true
	case "timeout", "time::timeout", "alt::timeout":
		cg.feat.time = true
	case "io::read_stdin":
		cg.feat.osIO = true
		cg.feat.fsOps = true
		cg.feat.os = true
		cg.feat.io = true
		cg.feat.arena = true
	case "clock::mono", "clock::mono_ns", "clock::wall_ns":
		cg.feat.osIO = true
		cg.feat.time = true
	case "rand::u64":
		cg.feat.osIO = true
		cg.feat.rand = true
		cg.feat.binary = true
	case "str::parse_i64", "str.parse_i64":
		cg.feat.strOps = true
		cg.feat.strings = true
		cg.feat.strconv = true
		cg.registerType(ir.OptionalOf(ir.TyI64))
	case "str::eq", "str.eq", "str::starts_with", "str.starts_with",
		"str::contains", "str.contains", "str::index_of", "str.index_of",
		"str::len", "str.len",
		"str::slice", "str.slice", "str::split_line", "str.split_line",
		"str::from_bytes", "str::as_bytes", "str.as_bytes":
		cg.feat.strOps = true
		cg.feat.strings = true
		cg.feat.strconv = true
	case "arena::alloc_bytes", "arena::alloc_zeroed", "arena::remaining", "arena::reset", "arena::alloc",
		"Arena.alloc_bytes", "Arena.alloc_zeroed", "Arena.remaining", "Arena.reset", "Arena.alloc", "Arena.buf",
		"&mut Arena.alloc_bytes", "&mut Arena.alloc_zeroed", "&mut Arena.remaining", "&mut Arena.reset", "&mut Arena.alloc", "&mut Arena.buf":
		cg.feat.arena = true
	case "money_mul_bps", "money::mul_bps", "Money.mul_bps":
		cg.feat.moneyBps = true
	case "abs_f32", "sqrt_f32", "min_f32", "max_f32", "dot_f32":
		cg.feat.math = true
		cg.feat.simd = true
	case "wire::read_u16le", "wire::read_u32le", "wire::read_u64le", "wire::read_i32le",
		"wire::read_u16be", "wire::read_u32be", "wire::read_u64be":
		cg.feat.binary = true
	default:
		if strings.HasPrefix(name, "p9::") || strings.HasPrefix(name, "plan9::") || strings.HasPrefix(name, "memfs::") || name == "clunk" {
			cg.feat.plan9NS = true
			cg.feat.p9Stub = true
			cg.feat.sync = true
			cg.feat.strings = true
		}
	}
}

func (cg *codegen) registerType(t ir.Type) {
	switch t.Kind {
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8, ir.TypeMat4f:
		cg.feat.simd = true
		cg.feat.math = true
	case ir.TypeArena:
		cg.feat.arena = true
	case ir.TypeOptional:
		if t.Elem != nil {
			cg.registerType(*t.Elem)
			k := cg.typeKey(t)
			cg.optTypes[k] = t
		}
	case ir.TypeResult:
		if t.Elem != nil {
			cg.registerType(*t.Elem)
		}
		if t.ErrType != nil {
			cg.registerType(*t.ErrType)
		}
		if t.Elem != nil {
			k := cg.typeKey(t)
			cg.resTypes[k] = t
		}
	case ir.TypeSlice, ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeChan, ir.TypeIdx:
		if t.Elem != nil {
			cg.registerType(*t.Elem)
		}
	}
}

func (cg *codegen) typeKey(t ir.Type) string {
	switch t.Kind {
	case ir.TypeOptional:
		if t.Elem == nil {
			return "opt_any"
		}
		return "opt_" + cg.typeKey(*t.Elem)
	case ir.TypeResult:
		ek := "void"
		if t.Elem != nil {
			ek = cg.typeKey(*t.Elem)
		}
		erk := "i32"
		if t.ErrType != nil {
			erk = cg.typeKey(*t.ErrType)
		}
		return "res_" + ek + "_" + erk
	case ir.TypeErrorSet:
		return "es_" + sanitizeIdent(strings.ReplaceAll(t.Name, "|", "__"))
	case ir.TypeSlice:
		if t.Elem == nil {
			return "sl_any"
		}
		return "sl_" + cg.typeKey(*t.Elem)
	case ir.TypeArray:
		if t.Elem == nil {
			return fmt.Sprintf("arr%d_any", t.ArrayLen)
		}
		return fmt.Sprintf("arr%d_%s", t.ArrayLen, cg.typeKey(*t.Elem))
	case ir.TypePtr, ir.TypeRef:
		if t.Elem == nil {
			return "ptr_any"
		}
		return "ptr_" + cg.typeKey(*t.Elem)
	case ir.TypeChan:
		if t.Elem == nil {
			return "ch_any"
		}
		return "ch_" + cg.typeKey(*t.Elem)
	case ir.TypeIdx:
		return "idx"
	case ir.TypeStruct, ir.TypeEnum:
		return sanitizeIdent(t.Name)
	case ir.TypeGrant:
		return "grant"
	case ir.TypeTuple:
		parts := make([]string, len(t.Fields))
		for i, ft := range t.Fields {
			parts[i] = cg.typeKey(ft)
		}
		return "tup_" + strings.Join(parts, "_")
	default:
		return sanitizeIdent(t.Kind.String())
	}
}

func (cg *codegen) goType(t ir.Type) string {
	switch t.Kind {
	case ir.TypeVoid:
		return ""
	case ir.TypeBool:
		return "bool"
	case ir.TypeU8:
		return "uint8"
	case ir.TypeU16, ir.TypeU16LE, ir.TypeU16BE:
		return "uint16"
	case ir.TypeU32, ir.TypeU32LE, ir.TypeU32BE, ir.TypeFid, ir.TypeIdx:
		return "uint32"
	case ir.TypeU64, ir.TypeU64LE, ir.TypeU64BE, ir.TypeBytes:
		return "uint64"
	case ir.TypeU128:
		return "kdU128"
	case ir.TypeI128:
		return "kdI128"
	case ir.TypeUsize:
		return "uint64"
	case ir.TypeI8:
		return "int8"
	case ir.TypeI16, ir.TypeI16LE, ir.TypeI16BE:
		return "int16"
	case ir.TypeI32, ir.TypeI32LE, ir.TypeI32BE:
		return "int32"
	case ir.TypeI64, ir.TypeI64LE, ir.TypeI64BE, ir.TypeDuration, ir.TypeMoney:
		return "int64"
	case ir.TypeIsize:
		return "int64"
	case ir.TypeF32:
		return "float32"
	case ir.TypeF64:
		return "float64"
	case ir.TypeStr:
		return "string"
	case ir.TypeAny:
		return "any"
	case ir.TypeVec4f:
		return "kdVec4f"
	case ir.TypeVec4i:
		return "kdVec4i"
	case ir.TypeVec16u8:
		return "kdVec16u8"
	case ir.TypeMat4f:
		return "kdMat4f"
	case ir.TypeVec, ir.TypeMask:
		return portableVecGoType(t)
	case ir.TypeArena:
		return "*kdArena"
	case ir.TypeChan:
		if t.Elem == nil || t.Elem.Kind == ir.TypeVoid {
			return "chan struct{}"
		}
		return "chan " + cg.goType(*t.Elem)
	case ir.TypeSlice:
		if t.Elem == nil {
			return "[]uint8"
		}
		return "[]" + cg.goType(*t.Elem)
	case ir.TypeArray:
		if t.Elem == nil {
			return fmt.Sprintf("[%d]uint8", t.ArrayLen)
		}
		return fmt.Sprintf("[%d]%s", t.ArrayLen, cg.goType(*t.Elem))
	case ir.TypePtr, ir.TypeRef:
		if t.Elem == nil || t.Elem.Kind == ir.TypeVoid {
			return "any"
		}
		if t.Elem.Kind == ir.TypeArena {
			return "*kdArena"
		}
		return "*" + cg.goType(*t.Elem)
	case ir.TypeOptional:
		return "kd_" + cg.typeKey(t)
	case ir.TypeResult:
		return "kd_" + cg.typeKey(t)
	case ir.TypeStruct:
		return "kdS_" + sanitizeIdent(t.Name)
	case ir.TypeEnum:
		return "kdE_" + sanitizeIdent(t.Name)
	case ir.TypeGrant:
		return "kdGrant"
	case ir.TypeTuple:
		var b strings.Builder
		b.WriteString("struct { ")
		for i, ft := range t.Fields {
			fmt.Fprintf(&b, "F%d %s; ", i, cg.goType(ft))
		}
		b.WriteByte('}')
		return b.String()
	default:
		return "any"
	}
}

func (cg *codegen) optTypeName(elem ir.Type) string {
	t := ir.OptionalOf(elem)
	cg.registerType(t)
	return "kd_" + cg.typeKey(t)
}

func (cg *codegen) resErrGoType(t ir.Type) string {
	if t.ErrType == nil {
		return "int32"
	}
	return cg.goType(*t.ErrType)
}

func (cg *codegen) emit() (string, error) {
	cg.collectReachable()
	if gowide.ModuleNeedsWideInt(cg.mod) {
		cg.feat.wideInt = true
		cg.feat.math = true
		cg.feat.mathBits = true
	}

	// Ensure main() exit wrapper has os imported when needed.
	if mf, ok := cg.funcs["main"]; ok {
		if mf.Ret.Kind == ir.TypeResult || mf.Ret.IsInteger() {
			cg.feat.os = true
		}
	}

	var b strings.Builder
	b.WriteString("// Code generated by kuda/emit/portable; DO NOT EDIT.\n")
	b.WriteString("package main\n\n")

	cg.emitImports(&b)
	cg.emitRuntime(&b)
	cg.emitTypes(&b)
	cg.emitGlobals(&b)

	for _, fn := range cg.liveFuncs {
		if err := cg.emitFunc(&b, fn); err != nil {
			return "", err
		}
		b.WriteByte('\n')
	}

	cg.emitEntryMain(&b)
	return b.String(), nil
}

func (cg *codegen) emitImports(b *strings.Builder) {
	var imps []string
	add := func(flag bool, pkg string) {
		if flag {
			imps = append(imps, pkg)
		}
	}
	add(cg.feat.bytes, "bytes")
	add(cg.feat.rand, "crypto/rand")
	add(cg.feat.binary, "encoding/binary")
	add(cg.feat.fmt, "fmt")
	add(cg.feat.io, "io")
	add(cg.feat.math, "math")
	add(cg.feat.mathBits, "math/bits")
	add(cg.feat.os, "os")
	add(cg.feat.runtimePkg, "runtime")
	add(cg.feat.strconv, "strconv")
	add(cg.feat.strings, "strings")
	add(cg.feat.sync, "sync")
	add(cg.feat.atomic, "sync/atomic")
	add(cg.feat.time, "time")
	add(cg.feat.unsafe, "unsafe")
	if len(imps) == 0 {
		return
	}
	sort.Strings(imps)
	b.WriteString("import (\n")
	for _, pkg := range imps {
		fmt.Fprintf(b, "\t%q\n", pkg)
	}
	b.WriteString(")\n\n")
}

func (cg *codegen) emitRuntime(b *strings.Builder) {
	if cg.feat.wideInt {
		b.WriteString(gowide.RuntimeSource)
		b.WriteByte('\n')
	}
	if moduleUsesGrants(cg.mod) {
		emitPortableGrantRuntime(b, cg.mod)
	}
	if cg.mod.CounterTable != nil && len(cg.mod.CounterTable.Sites) > 0 {
		fmt.Fprintf(b, "var kdCounters [%d]uint64\nvar kdCounterOverflow bool\n", len(cg.mod.CounterTable.Sites))
		b.WriteString("func kdCounterAdd(id uint32, delta uint64) {\n")
		b.WriteString("\tcur := kdCounters[id]\n")
		b.WriteString("\tif delta > ^uint64(0)-cur { kdCounters[id] = ^uint64(0); kdCounterOverflow = true } else { kdCounters[id] = cur + delta }\n}\n\n")
	}
	if cg.feat.simd {
		b.WriteString(`type kdVec4f [4]float32
type kdVec4i [4]int32
type kdVec16u8 [16]uint8
type kdMat4f [4]kdVec4f

func kdVec4fAdd(a, b kdVec4f) kdVec4f { return kdVec4f{a[0] + b[0], a[1] + b[1], a[2] + b[2], a[3] + b[3]} }
func kdVec4fSub(a, b kdVec4f) kdVec4f { return kdVec4f{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]} }
func kdVec4fMul(a, b kdVec4f) kdVec4f { return kdVec4f{a[0] * b[0], a[1] * b[1], a[2] * b[2], a[3] * b[3]} }
func kdVec4fDiv(a, b kdVec4f) kdVec4f { return kdVec4f{a[0] / b[0], a[1] / b[1], a[2] / b[2], a[3] / b[3]} }
func kdVec4fFma(a, b, c kdVec4f) kdVec4f {
	return kdVec4f{a[0]*b[0] + c[0], a[1]*b[1] + c[1], a[2]*b[2] + c[2], a[3]*b[3] + c[3]}
}
func kdVec4fDot(a, b kdVec4f) float32 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3] }
func kdVec4fHsum(v kdVec4f) float32   { return (v[0] + v[1]) + (v[2] + v[3]) }
func kdVec4fMin(a, b kdVec4f) kdVec4f {
	return kdVec4f{
		float32(math.Min(float64(a[0]), float64(b[0]))),
		float32(math.Min(float64(a[1]), float64(b[1]))),
		float32(math.Min(float64(a[2]), float64(b[2]))),
		float32(math.Min(float64(a[3]), float64(b[3]))),
	}
}
func kdVec4fMax(a, b kdVec4f) kdVec4f {
	return kdVec4f{
		float32(math.Max(float64(a[0]), float64(b[0]))),
		float32(math.Max(float64(a[1]), float64(b[1]))),
		float32(math.Max(float64(a[2]), float64(b[2]))),
		float32(math.Max(float64(a[3]), float64(b[3]))),
	}
}
func kdVec4fClamp(v, lo, hi kdVec4f) kdVec4f { return kdVec4fMin(kdVec4fMax(v, lo), hi) }
func kdVec4iAdd(a, b kdVec4i) kdVec4i { return kdVec4i{a[0] + b[0], a[1] + b[1], a[2] + b[2], a[3] + b[3]} }
func kdVec4iSub(a, b kdVec4i) kdVec4i { return kdVec4i{a[0] - b[0], a[1] - b[1], a[2] - b[2], a[3] - b[3]} }
func kdVec4iMul(a, b kdVec4i) kdVec4i { return kdVec4i{a[0] * b[0], a[1] * b[1], a[2] * b[2], a[3] * b[3]} }
func kdVec4iDiv(a, b kdVec4i) kdVec4i { return kdVec4i{a[0] / b[0], a[1] / b[1], a[2] / b[2], a[3] / b[3]} }
func kdVec4iDot(a, b kdVec4i) int32   { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] + a[3]*b[3] }
func kdVec4iHsum(v kdVec4i) int32     { return (v[0] + v[1]) + (v[2] + v[3]) }
func kdMat4fMulVec4(m kdMat4f, p kdVec4f) kdVec4f {
	return kdVec4f{
		m[0][0]*p[0] + m[1][0]*p[1] + m[2][0]*p[2] + m[3][0]*p[3],
		m[0][1]*p[0] + m[1][1]*p[1] + m[2][1]*p[2] + m[3][1]*p[3],
		m[0][2]*p[0] + m[1][2]*p[1] + m[2][2]*p[2] + m[3][2]*p[3],
		m[0][3]*p[0] + m[1][3]*p[1] + m[2][3]*p[2] + m[3][3]*p[3],
	}
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.arena {
		b.WriteString(`type kdArena struct {
	buf []uint8
	off uint64
}

func kdNewArena(capBytes uint64) *kdArena {
	return &kdArena{buf: make([]uint8, capBytes)}
}

func kdArenaAlloc(a *kdArena, size, align uint64) []uint8 {
	if a == nil {
		return nil
	}
	if align == 0 {
		align = 16
	}
	rem := a.off % align
	aligned := a.off
	if rem != 0 {
		aligned = a.off + (align - rem)
	}
	capLen := uint64(len(a.buf))
	if aligned < a.off || size > capLen-aligned {
		return nil
	}
	a.off = aligned + size
	return a.buf[aligned:a.off]
}

func kdArenaAllocZeroed(a *kdArena, size, align uint64) []uint8 {
	s := kdArenaAlloc(a, size, align)
	clear(s)
	return s
}

func kdArenaRemaining(a *kdArena) uint64 {
	if a == nil || a.off >= uint64(len(a.buf)) {
		return 0
	}
	return uint64(len(a.buf)) - a.off
}

func kdArenaReset(a *kdArena) {
	if a != nil {
		a.off = 0
	}
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.moneyBps {
		b.WriteString(`func kdMoneyMulBps(amount, bps int64) int64 {
	return (amount * bps) / 10000
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.printOps {
		b.WriteString(`func kdFmtVal(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []uint8:
		return string(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float32:
		return fmt.Sprintf("%f", x)
	case float64:
		return fmt.Sprintf("%f", x)
	default:
		return fmt.Sprint(x)
	}
}

func kdFormat(template string, args ...any) string {
	if len(args) == 0 {
		return template
	}
	var out strings.Builder
	argIdx := 0
	for i := 0; i < len(template); i++ {
		if i+1 < len(template) {
			if template[i] == '{' && template[i+1] == '{' {
				out.WriteByte('{')
				i++
				continue
			}
			if template[i] == '}' && template[i+1] == '}' {
				out.WriteByte('}')
				i++
				continue
			}
			if template[i] == '{' && template[i+1] == '}' && argIdx < len(args) {
				out.WriteString(kdFmtVal(args[argIdx]))
				argIdx++
				i++
				continue
			}
		}
		out.WriteByte(template[i])
	}
	return out.String()
}

func kdWrite(w *os.File, newline bool, args ...any) {
	var s string
	switch len(args) {
	case 0:
	case 1:
		s = kdFmtVal(args[0])
	default:
		if tmpl, ok := args[0].(string); ok {
			s = kdFormat(tmpl, args[1:]...)
		} else {
			parts := make([]string, len(args))
			for i, a := range args {
				parts[i] = kdFmtVal(a)
			}
			s = strings.Join(parts, " ")
		}
	}
	if newline {
		s += "\n"
	}
	_, _ = w.WriteString(s)
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.time {
		b.WriteString("var kdStartTime = time.Now()\n\n")
		b.WriteString("func kdClockMonoNs() int64 { return time.Since(kdStartTime).Nanoseconds() }\n")
		b.WriteString("func kdClockWallNs() int64 { return time.Now().UnixNano() }\n\n")
	}

	if cg.feat.rand {
		b.WriteString(`func kdRandU64() uint64 {
	var buf [8]uint8
	_, _ = rand.Read(buf[:])
	return binary.LittleEndian.Uint64(buf[:])
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.atomic {
		b.WriteString(`var (
	kdFenceWord   atomic.Uint64
	kdCancelNext  atomic.Uint64
	kdCancelSlots [64]atomic.Bool
)

func kdAtomicAddI64(p *int64, d int64) int64 { return atomic.AddInt64(p, d) - d }
func kdAtomicSubI64(p *int64, d int64) int64 { return atomic.AddInt64(p, -d) + d }
func kdAtomicFence()                         { kdFenceWord.Add(1) }

func kdCancelToken() uint64 {
	id := kdCancelNext.Add(1)
	if id >= 1 && id <= uint64(len(kdCancelSlots)) {
		kdCancelSlots[id-1].Store(false)
	}
	return id
}

func kdCancelTrigger(tok uint64) {
	if tok >= 1 && tok <= uint64(len(kdCancelSlots)) {
		kdCancelSlots[tok-1].Store(true)
	}
}

func kdCancelIsCancelled(tok uint64) bool {
	if tok >= 1 && tok <= uint64(len(kdCancelSlots)) {
		return kdCancelSlots[tok-1].Load()
	}
	return false
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.runtimePkg {
		b.WriteString(`func kdMemRSSBytes() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.Sys
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.diskBudget {
		limits := ir.DiskWriteBudgets(cg.liveFuncs)
		for _, limit := range limits {
			fmt.Fprintf(b, "var kdDiskScope%d atomic.Uint64\n", limit)
		}
		b.WriteString(`var (
	kdDiskWriteLimit   atomic.Uint64
	kdDiskBytesWritten atomic.Uint64
)

func kdDiskSetWriteBudget(limit uint64) { kdDiskWriteLimit.Store(limit) }
func kdDiskBytesWrittenVal() uint64     { return kdDiskBytesWritten.Load() }

func kdDiskReserveWrite(n uint64) bool {
	for {
		lim := kdDiskWriteLimit.Load()
		if lim == 0 {
			lim = ^uint64(0)
		}
`)
		for _, limit := range limits {
			fmt.Fprintf(b, "if kdDiskScope%[1]d.Load() != 0 { lim = min(lim, uint64(%[1]d)) }\n", limit)
		}
		b.WriteString(`		cur := kdDiskBytesWritten.Load()
		if n > lim || cur > lim-n {
			return false
		}
		if kdDiskBytesWritten.CompareAndSwap(cur, cur+n) {
			return true
		}
	}
}

func kdDiskReleaseWrite(n uint64) {
	if n > 0 {
		kdDiskBytesWritten.Add(^(n - 1))
	}
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.osIO {
		b.WriteString(`func kdOSArgc() uint64 { return uint64(len(os.Args)) }

func kdOSArgv(i uint64) string {
	if i >= uint64(len(os.Args)) {
		return ""
	}
	return os.Args[i]
}
`)
		if cg.feat.fsOps {
			b.WriteString(`func kdWriteHost(path string, data []uint8, executable bool) (uint64, int32) {
	flags, mode := os.O_WRONLY|os.O_CREATE|os.O_TRUNC, os.FileMode(0o644)
	if executable {
		flags, mode = os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700
	}
	f, err := os.OpenFile(path, flags, mode)
	n := 0
	if err == nil {
		n, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
` + cg.emitDiskReleaseSnippet() + `		return uint64(n), 5
	}
	return uint64(n), 0
}
`)
		}
		if cg.feat.fsOps && cg.feat.plan9NS {
			b.WriteString(`func kdFSExists(path string) bool {
	resolved := kdP9Resolve(path)
	if kdMemFSExists(resolved) {
		return true
	}
	_, err := os.Stat(resolved)
	return err == nil
}

func kdFSReadBytes(a *kdArena, path string) ([]uint8, int32) {
	resolved := kdP9Resolve(path)
	var data []uint8
	if raw, ok := kdMemFSRead(resolved); ok {
		data = raw
	} else {
		var err error
		data, err = os.ReadFile(resolved)
		if err != nil {
			return nil, 2
		}
	}
	if a != nil {
		dst := kdArenaAlloc(a, uint64(len(data)), 1)
		if dst != nil {
			copy(dst, data)
			return dst, 0
		}
		return nil, 12
	}
	return data, 0
}

func kdFSWriteBytes(path string, data []uint8, executable bool) (uint64, int32) {
	resolved := kdP9Resolve(path)
` + cg.emitDiskReserveSnippet() + `	if strings.HasPrefix(resolved, "memfs:/") {
		if !kdMemFSWrite(resolved, data, executable) {
` + cg.emitDiskReleaseAllSnippet() + `			return 0, 17
		}
		return uint64(len(data)), 0
	}
	return kdWriteHost(resolved, data, executable)
}

func kdFSMmapRO(path string) ([]uint8, int32) {
	resolved := kdP9Resolve(path)
	if raw, ok := kdMemFSRead(resolved); ok {
		return raw, 0
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, 2
	}
	return data, 0
}
`)
		} else if cg.feat.fsOps {
			b.WriteString(`func kdFSExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func kdFSReadBytes(a *kdArena, path string) ([]uint8, int32) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 2
	}
	if a != nil {
		dst := kdArenaAlloc(a, uint64(len(data)), 1)
		if dst != nil {
			copy(dst, data)
			return dst, 0
		}
		return nil, 12
	}
	return data, 0
}

func kdFSWriteBytes(path string, data []uint8, executable bool) (uint64, int32) {
` + cg.emitDiskReserveSnippet() + `	return kdWriteHost(path, data, executable)
}

func kdFSMmapRO(path string) ([]uint8, int32) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 2
	}
	return data, 0
}
`)
		}
		if cg.feat.io {
			b.WriteString(`func kdIOReadStdin(a *kdArena) []uint8 {
	data, err := io.ReadAll(os.Stdin)
	if err != nil || len(data) == 0 {
		return nil
	}
	if a != nil {
		dst := kdArenaAlloc(a, uint64(len(data)), 1)
		if dst != nil {
			copy(dst, data)
			return dst
		}
		return nil
	}
	return data
}
`)
		}
		b.WriteByte('\n')
	}

	if cg.feat.strOps {
		b.WriteString(`func kdStrSlice(s string, start, end uint64) string {
	n := uint64(len(s))
	if start > n {
		start = n
	}
	if end > n {
		end = n
	}
	if start >= end {
		return ""
	}
	return s[start:end]
}

func kdStrSplitLine(s string, offset uint64) string {
	if offset >= uint64(len(s)) {
		return ""
	}
	rest := s[offset:]
	idx := strings.IndexByte(rest, '\n')
	if idx < 0 {
		return strings.TrimSuffix(rest, "\r")
	}
	return strings.TrimSuffix(rest[:idx], "\r")
}

func kdStrParseI64(s string) (int64, bool) {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
`)
		b.WriteByte('\n')
	}

	if cg.feat.plan9NS {
		b.WriteString(`type kdP9Mount struct {
	src    string
	target string
	isBind bool
	flags  int64
}

type kdP9Fid struct {
	path string
	off  int
	mode uint64
	open bool
}

var (
	kdP9Mu     sync.RWMutex
	kdP9Mounts []kdP9Mount
	kdP9Files  = map[string][]uint8{}
	kdP9Fids   = map[uint32]*kdP9Fid{}
	kdP9NextID uint32 = 1
)

func kdP9Snapshot() []kdP9Mount {
	kdP9Mu.RLock()
	defer kdP9Mu.RUnlock()
	cp := make([]kdP9Mount, len(kdP9Mounts))
	copy(cp, kdP9Mounts)
	return cp
}

func kdP9Restore(snap []kdP9Mount) {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	kdP9Mounts = snap
}

func kdP9AddMount(src, target string, isBind bool, flags int64) {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	kdP9Mounts = append(kdP9Mounts, kdP9Mount{src: src, target: target, isBind: isBind, flags: flags})
}

func kdP9Resolve(path string) string {
	kdP9Mu.RLock()
	defer kdP9Mu.RUnlock()
	bestIdx := -1
	bestLen := -1
	for i := len(kdP9Mounts) - 1; i >= 0; i-- {
		tgt := strings.TrimSuffix(kdP9Mounts[i].target, "/")
		if path == tgt || strings.HasPrefix(path, tgt+"/") {
			if len(tgt) > bestLen {
				bestLen = len(tgt)
				bestIdx = i
			}
		}
	}
	if bestIdx < 0 {
		return path
	}
	m := kdP9Mounts[bestIdx]
	tgt := strings.TrimSuffix(m.target, "/")
	src := strings.TrimSuffix(m.src, "/")
	return src + strings.TrimPrefix(path, tgt)
}

func kdMemFSExists(path string) bool {
	kdP9Mu.RLock()
	defer kdP9Mu.RUnlock()
	_, ok := kdP9Files[path]
	return ok
}

func kdMemFSRead(path string) ([]uint8, bool) {
	kdP9Mu.RLock()
	defer kdP9Mu.RUnlock()
	b, ok := kdP9Files[path]
	if !ok {
		return nil, false
	}
	cp := make([]uint8, len(b))
	copy(cp, b)
	return cp, true
}

func kdMemFSWrite(path string, data []uint8, exclusive bool) bool {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	if _, exists := kdP9Files[path]; exists && exclusive {
		return false
	}
	cp := make([]uint8, len(data))
	copy(cp, data)
	kdP9Files[path] = cp
	return true
}

func kdMemFSReset() {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	kdP9Files = map[string][]uint8{}
	kdP9Fids = map[uint32]*kdP9Fid{}
	kdP9Mounts = nil
	kdP9NextID = 1
}

func kdP9Open(path string, mode uint64) uint32 {
	resolved := kdP9Resolve(path)
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	id := kdP9NextID
	kdP9NextID++
	kdP9Fids[id] = &kdP9Fid{path: resolved, mode: mode, open: true}
	return id
}

func kdP9Walk(fid uint32, elem string) uint32 {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	f, ok := kdP9Fids[fid]
	if !ok || !f.open {
		return 0xffffffff
	}
	id := kdP9NextID
	kdP9NextID++
	p := strings.TrimSuffix(f.path, "/") + "/" + strings.TrimPrefix(elem, "/")
	kdP9Fids[id] = &kdP9Fid{path: p, mode: f.mode, open: true}
	return id
}

func kdP9Read(fid uint32, dst []uint8) int64 {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	f, ok := kdP9Fids[fid]
	if !ok || !f.open {
		return -1
	}
	data, ok := kdP9Files[f.path]
	if !ok {
		return 0
	}
	if f.off >= len(data) {
		return 0
	}
	n := copy(dst, data[f.off:])
	f.off += n
	return int64(n)
}

func kdP9Write(fid uint32, src []uint8) int64 {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	f, ok := kdP9Fids[fid]
	if !ok || !f.open {
		return -1
	}
	buf := kdP9Files[f.path]
	end := f.off + len(src)
	if end > len(buf) {
		grown := make([]uint8, end)
		copy(grown, buf)
		buf = grown
	}
	n := copy(buf[f.off:], src)
	f.off += n
	kdP9Files[f.path] = buf
	return int64(n)
}

func kdP9Stat(fid uint32) int64 {
	kdP9Mu.RLock()
	defer kdP9Mu.RUnlock()
	f, ok := kdP9Fids[fid]
	if !ok || !f.open {
		return -1
	}
	return int64(len(kdP9Files[f.path]))
}

func kdP9Ctl(fid uint32, v any) int64 {
	kdP9Mu.RLock()
	defer kdP9Mu.RUnlock()
	f, ok := kdP9Fids[fid]
	if !ok || !f.open {
		return -1
	}
	_ = v
	return 0
}

func kdP9Clunk(fid uint32) {
	kdP9Mu.Lock()
	defer kdP9Mu.Unlock()
	delete(kdP9Fids, fid)
}
`)
		b.WriteByte('\n')
	}
}

func (cg *codegen) emitTypes(b *strings.Builder) {
	// Structs.
	for _, s := range cg.mod.Structs {
		sname := "kdS_" + sanitizeIdent(s.Name)
		fmt.Fprintf(b, "type %s struct {\n", sname)
		for _, f := range s.Fields {
			fmt.Fprintf(b, "\t%s %s\n", fieldIdent(f.Name), cg.goType(f.Type))
		}
		b.WriteString("}\n\n")
		if s.Repr == ir.ReprWire || s.Repr == ir.ReprPacked {
			cg.emitWireCodec(b, s, sname)
		}
	}

	// Enums.
	for _, e := range cg.mod.Enums {
		ename := "kdE_" + sanitizeIdent(e.Name)
		repr := cg.goType(ir.Type{Kind: e.Repr})
		if repr == "" {
			repr = "uint8"
		}
		if !e.HasPayload {
			fmt.Fprintf(b, "type %s %s\n", ename, repr)
			if len(e.Variants) > 0 {
				b.WriteString("const (\n")
				for _, v := range e.Variants {
					fmt.Fprintf(b, "\tkdEV_%s_%s %s = %d\n", sanitizeIdent(e.Name), sanitizeIdent(v.Name), ename, v.Discriminant)
				}
				b.WriteString(")\n")
			}
			b.WriteByte('\n')
		} else {
			fmt.Fprintf(b, "type %s struct {\n\tTag %s\n", ename, repr)
			for _, v := range e.Variants {
				for i, pt := range v.PayloadTypes {
					fmt.Fprintf(b, "\tP_%s_%d %s\n", sanitizeIdent(v.Name), i, cg.goType(pt))
				}
				for _, pf := range v.PayloadFields {
					fmt.Fprintf(b, "\tF_%s_%s %s\n", sanitizeIdent(v.Name), sanitizeIdent(pf.Name), cg.goType(pf.Type))
				}
			}
			b.WriteString("}\n\n")
		}
	}

	// Optionals.
	optKeys := make([]string, 0, len(cg.optTypes))
	for k := range cg.optTypes {
		optKeys = append(optKeys, k)
	}
	sort.Strings(optKeys)
	for _, k := range optKeys {
		t := cg.optTypes[k]
		et := cg.goType(*t.Elem)
		if et == "" {
			et = "struct{}"
		}
		fmt.Fprintf(b, "type kd_%s struct {\n\tHasVal bool\n\tVal %s\n}\n\n", k, et)
	}

	// Results.
	resKeys := make([]string, 0, len(cg.resTypes))
	for k := range cg.resTypes {
		resKeys = append(resKeys, k)
	}
	sort.Strings(resKeys)
	for _, k := range resKeys {
		t := cg.resTypes[k]
		if ir.IsTypedErrorResult(t) {
			var es *ir.ErrorSetDef
			for _, e := range cg.mod.ErrorSets {
				if e.Name == t.ErrType.Name {
					es = e
					break
				}
			}
			tagGo := "uint8"
			if es != nil && len(es.Members) > 255 {
				tagGo = "uint32"
			}
			fmt.Fprintf(b, "type kd_%s struct {\n\tTag %s\n", k, tagGo)
			if t.Elem != nil && t.Elem.Kind != ir.TypeVoid {
				fmt.Fprintf(b, "\tOk %s\n", cg.goType(*t.Elem))
			}
			if es != nil {
				for i, m := range es.Members {
					if m.Kind != ir.TypeVoid {
						fmt.Fprintf(b, "\tE%d %s\n", es.Tags[i], cg.goType(m))
					}
				}
			}
			b.WriteString("}\n\n")
			continue
		}
		errGo := cg.resErrGoType(t)
		if t.Elem == nil || t.Elem.Kind == ir.TypeVoid {
			fmt.Fprintf(b, "type kd_%s struct {\n\tErr %s\n}\n\n", k, errGo)
		} else {
			fmt.Fprintf(b, "type kd_%s struct {\n\tVal %s\n\tErr %s\n}\n\n", k, cg.goType(*t.Elem), errGo)
		}
	}
	if cg.feat.trace {
		b.WriteString("func kdTraceAppend(tr *kdS_ErrorTrace, msg string) {\n")
		b.WriteString("\tneed := uint64(len(msg)) + 2\n")
		b.WriteString("\tif uint64(tr.Used)+need > uint64(len(tr.Bytes)) || len(msg) > 65535 {\n")
		b.WriteString("\t\ttr.Truncated = true\n\t\treturn\n\t}\n")
		b.WriteString("\toff := int(tr.Used)\n")
		b.WriteString("\ttr.Bytes[off] = byte(len(msg) & 0xff)\n")
		b.WriteString("\ttr.Bytes[off+1] = byte((len(msg) >> 8) & 0xff)\n")
		b.WriteString("\tcopy(tr.Bytes[off+2:], msg)\n")
		b.WriteString("\ttr.Used += uint32(need)\n}\n\n")
	}
}

func (cg *codegen) emitWireCodec(b *strings.Builder, s *ir.StructDef, sname string) {
	// Only emit deterministic fixed-byte encode/decode helpers when all fields are scalar/endian/arrays of u8.
	for _, f := range s.Fields {
		switch f.Type.Kind {
		case ir.TypeBool, ir.TypeU8, ir.TypeI8,
			ir.TypeU16, ir.TypeI16, ir.TypeU16LE, ir.TypeI16LE, ir.TypeU16BE, ir.TypeI16BE,
			ir.TypeU32, ir.TypeI32, ir.TypeF32, ir.TypeU32LE, ir.TypeI32LE, ir.TypeU32BE, ir.TypeI32BE,
			ir.TypeU64, ir.TypeI64, ir.TypeF64, ir.TypeU64LE, ir.TypeI64LE, ir.TypeU64BE, ir.TypeI64BE,
			ir.TypeFid, ir.TypeIdx, ir.TypeBytes, ir.TypeDuration, ir.TypeMoney:
		default:
			return
		}
	}
	fmt.Fprintf(b, "func %s_Encode(v %s) []uint8 {\n", sname, sname)
	fmt.Fprintf(b, "\tbuf := make([]uint8, %d)\n", s.Size)
	for _, f := range s.Fields {
		off := f.Offset
		fn := "v." + fieldIdent(f.Name)
		switch f.Type.Kind {
		case ir.TypeBool:
			fmt.Fprintf(b, "\tif %s { buf[%d] = 1 }\n", fn, off)
		case ir.TypeU8:
			fmt.Fprintf(b, "\tbuf[%d] = %s\n", off, fn)
		case ir.TypeI8:
			fmt.Fprintf(b, "\tbuf[%d] = uint8(%s)\n", off, fn)
		case ir.TypeU16, ir.TypeU16LE:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint16(buf[%d:%d], %s)\n", off, off+2, fn)
		case ir.TypeI16, ir.TypeI16LE:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint16(buf[%d:%d], uint16(%s))\n", off, off+2, fn)
		case ir.TypeU16BE:
			fmt.Fprintf(b, "\tbinary.BigEndian.PutUint16(buf[%d:%d], %s)\n", off, off+2, fn)
		case ir.TypeI16BE:
			fmt.Fprintf(b, "\tbinary.BigEndian.PutUint16(buf[%d:%d], uint16(%s))\n", off, off+2, fn)
		case ir.TypeU32, ir.TypeU32LE, ir.TypeFid, ir.TypeIdx:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint32(buf[%d:%d], %s)\n", off, off+4, fn)
		case ir.TypeI32, ir.TypeI32LE:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint32(buf[%d:%d], uint32(%s))\n", off, off+4, fn)
		case ir.TypeU32BE:
			fmt.Fprintf(b, "\tbinary.BigEndian.PutUint32(buf[%d:%d], %s)\n", off, off+4, fn)
		case ir.TypeI32BE:
			fmt.Fprintf(b, "\tbinary.BigEndian.PutUint32(buf[%d:%d], uint32(%s))\n", off, off+4, fn)
		case ir.TypeU64, ir.TypeU64LE, ir.TypeBytes:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint64(buf[%d:%d], %s)\n", off, off+8, fn)
		case ir.TypeI64, ir.TypeI64LE, ir.TypeDuration, ir.TypeMoney:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint64(buf[%d:%d], uint64(%s))\n", off, off+8, fn)
		case ir.TypeU64BE:
			fmt.Fprintf(b, "\tbinary.BigEndian.PutUint64(buf[%d:%d], %s)\n", off, off+8, fn)
		case ir.TypeI64BE:
			fmt.Fprintf(b, "\tbinary.BigEndian.PutUint64(buf[%d:%d], uint64(%s))\n", off, off+8, fn)
		case ir.TypeF32:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint32(buf[%d:%d], math.Float32bits(%s))\n", off, off+4, fn)
		case ir.TypeF64:
			fmt.Fprintf(b, "\tbinary.LittleEndian.PutUint64(buf[%d:%d], math.Float64bits(%s))\n", off, off+8, fn)
		}
	}
	b.WriteString("\treturn buf\n}\n\n")
}

func (cg *codegen) emitGlobals(b *strings.Builder) {
	if len(cg.liveGlobs) == 0 {
		return
	}
	b.WriteString("var (\n")
	for _, g := range cg.liveGlobs {
		gt := cg.goType(g.Type)
		initExpr := cg.globalInit(g)
		if initExpr != "" {
			fmt.Fprintf(b, "\tkdG_%d %s = %s\n", g.ID, gt, initExpr)
		} else {
			fmt.Fprintf(b, "\tkdG_%d %s\n", g.ID, gt)
		}
	}
	b.WriteString(")\n\n")
}

// Locals and globals use the same width and signedness. MIR stores
// the two's complement bits in a uint64 even for negative constants.
func (cg *codegen) integerLiteral(t ir.Type, v uint64) string {
	if t.IsSigned() {
		var sv int64
		switch t.EffectiveKind() {
		case ir.TypeI8:
			sv = int64(int8(v))
		case ir.TypeI16:
			sv = int64(int16(v))
		case ir.TypeI32:
			sv = int64(int32(v))
		default:
			sv = int64(v)
		}
		return fmt.Sprintf("%s(%d)", cg.goType(t), sv)
	}
	if t.IsInteger() {
		uv := v
		switch t.EffectiveKind() {
		case ir.TypeU8:
			uv = uint64(uint8(v))
		case ir.TypeU16:
			uv = uint64(uint16(v))
		case ir.TypeU32:
			uv = uint64(uint32(v))
		}
		return fmt.Sprintf("%s(%d)", cg.goType(t), uv)
	}
	return fmt.Sprintf("%d", v)
}

func (cg *codegen) globalInit(g *ir.Global) string {
	switch {
	case g.InitNull:
		return ""
	case g.Type.Kind == ir.TypeStr && g.InitStr != "":
		return strconv.Quote(g.InitStr)
	case g.Type.Kind == ir.TypeSlice && len(g.InitBytes) > 0:
		return byteSliceLit(g.InitBytes)
	case g.Type.Kind == ir.TypeBool:
		if g.InitU64 != 0 {
			return "true"
		}
		return "false"
	case g.Type.IsFloat():
		return goliteral.Float(g.InitF64, g.Type.Kind)
	case g.Type.IsInteger() && g.InitU64 != 0:
		return cg.integerLiteral(g.Type, g.InitU64)
	default:
		return ""
	}
}

func (cg *codegen) emitEntryMain(b *strings.Builder) {
	mf, ok := cg.funcs["main"]
	if !ok {
		b.WriteString("func main() {}\n")
		return
	}
	fnName := "kdFn_" + sanitizeIdent(mf.Name)
	b.WriteString("func main() {\n")
	switch {
	case mf.Ret.Kind == ir.TypeVoid:
		fmt.Fprintf(b, "\t%s()\n", fnName)
	case mf.Ret.Kind == ir.TypeResult:
		fmt.Fprintf(b, "\tr := %s()\n", fnName)
		if ir.IsTypedErrorResult(mf.Ret) {
			b.WriteString("\tif r.Tag != 0 {\n\t\tos.Exit(int(r.Tag))\n\t}\n")
			if mf.Ret.Elem != nil && mf.Ret.Elem.IsInteger() {
				b.WriteString("\tif r.Ok != 0 {\n\t\tos.Exit(int(r.Ok))\n\t}\n")
			}
		} else {
			b.WriteString("\tif r.Err != 0 {\n\t\tos.Exit(int(r.Err))\n\t}\n")
			if mf.Ret.Elem != nil && mf.Ret.Elem.IsInteger() {
				b.WriteString("\tif r.Val != 0 {\n\t\tos.Exit(int(r.Val))\n\t}\n")
			}
		}
	case mf.Ret.IsInteger():
		fmt.Fprintf(b, "\tif rc := %s(); rc != 0 {\n\t\tos.Exit(int(rc))\n\t}\n", fnName)
	default:
		fmt.Fprintf(b, "\t_ = %s()\n", fnName)
	}
	b.WriteString("}\n")
}

type fnEmit struct {
	cleanup *gocleanup.Stack
	cg      *codegen
	fn      *ir.Func
	b       *strings.Builder
}

func (cg *codegen) emitFunc(b *strings.Builder, fn *ir.Func) error {
	fe := &fnEmit{cg: cg, fn: fn, b: b}
	fnName := "kdFn_" + sanitizeIdent(fn.Name)
	params := make([]string, len(fn.Params))
	for i, p := range fn.Params {
		params[i] = fmt.Sprintf("%s %s", fe.localVar(p.ID), cg.goType(p.Type))
	}
	ret := cg.goType(fn.Ret)
	cleanup := gocleanup.Required(fn) || ir.HasResources(fn.Body)
	if cleanup {
		if fn.Ret.Kind == ir.TypeResult {
			ret = "(__kdResult " + ret + ")"
		}
	}
	if ret != "" {
		fmt.Fprintf(b, "func %s(%s) %s {\n", fnName, strings.Join(params, ", "), ret)
	} else {
		fmt.Fprintf(b, "func %s(%s) {\n", fnName, strings.Join(params, ", "))
	}
	// Go unwinds in reverse registration order. User defers must run
	// while the enclosing budget is still active, including on ?.
	if lim, ok := ir.DiskWriteBudget(fn.Attrs); ok {
		fmt.Fprintf(b, "\tkdDiskScope%d.Add(1)\n", lim)
		fmt.Fprintf(b, "\tdefer kdDiskScope%d.Add(^uint64(0))\n", lim)
	}
	if cleanup {
		fe.cleanup = gocleanup.BeginTyped(b, fn.Ret.Kind == ir.TypeResult, ir.IsTypedErrorResult(fn.Ret))
	}
	for _, p := range fn.Params {
		fmt.Fprintf(b, "\t_ = %s\n", fe.localVar(p.ID))
	}
	for _, l := range fn.Locals {
		if l.Type.Kind == ir.TypeVoid || l.Type.Kind == ir.TypeInvalid {
			continue
		}
		fmt.Fprintf(b, "\tvar %s %s\n", fe.localVar(l.ID), cg.goType(l.Type))
		fmt.Fprintf(b, "\t_ = %s\n", fe.localVar(l.ID))
	}
	if err := fe.emitStmts(fn.Body, 1); err != nil {
		return err
	}
	if ret != "" && !ir.BlockExits(fn.Body) {
		fmt.Fprintf(b, "\treturn %s\n", cg.zeroVal(fn.Ret))
	}
	b.WriteString("}\n")
	return nil
}

func (fe *fnEmit) localVar(id int) string {
	return fmt.Sprintf("kdL%d", id)
}

func (fe *fnEmit) indent(depth int) {
	for i := 0; i < depth; i++ {
		fe.b.WriteByte('\t')
	}
}

func (fe *fnEmit) emitStmts(stmts []ir.Stmt, depth int) error {
	return fe.emitBlock(stmts, depth, false)
}

func (fe *fnEmit) emitBlock(stmts []ir.Stmt, depth int, loop bool) error {
	if fe.cleanup != nil {
		defer fe.cleanup.Block(fe.b, stmts, loop)()
	}
	for _, st := range stmts {
		if err := fe.emitStmt(st, depth); err != nil {
			return err
		}
	}
	return nil
}

func (fe *fnEmit) emitStmt(st ir.Stmt, depth int) error {
	switch s := st.(type) {
	case *ir.LocalSet:
		loc := fe.fn.LocalByID(s.LocalID)
		if loc.Type.Kind == ir.TypeVoid || loc.Type.Kind == ir.TypeInvalid {
			v, err := fe.emitExpr(s.Val, depth)
			if err != nil {
				return err
			}
			if v != "" {
				fe.indent(depth)
				fmt.Fprintf(fe.b, "_ = %s\n", v)
			}
			return nil
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		v = fe.coerce(loc.Type, s.Val, v)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s = %s\n", fe.localVar(s.LocalID), v)
	case *ir.GlobalSet:
		g := fe.cg.globals[s.GlobalID]
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		if g != nil {
			v = fe.coerce(g.Type, s.Val, v)
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "kdG_%d = %s\n", s.GlobalID, v)
	case *ir.FieldSet:
		base, err := fe.emitExpr(s.Base, depth)
		if err != nil {
			return err
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		dstTy := fe.fieldType(s.Base.Type(), s.Field)
		if dstTy.Kind != ir.TypeInvalid {
			v = fe.coerce(dstTy, s.Val, v)
		}
		fe.indent(depth)
		bt := s.Base.Type()
		if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil {
			bt = *bt.Elem
		}
		if bt.Kind == ir.TypeVec4f || bt.Kind == ir.TypeVec4i {
			fmt.Fprintf(fe.b, "%s[%d] = %s\n", base, vecLaneIndex(s.Field), v)
		} else {
			fmt.Fprintf(fe.b, "%s.%s = %s\n", base, fieldIdent(s.Field), v)
		}
	case *ir.IndexSet:
		base, err := fe.emitExpr(s.Base, depth)
		if err != nil {
			return err
		}
		idx, err := fe.emitExpr(s.Index, depth)
		if err != nil {
			return err
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		bt := s.Base.Type()
		if (bt.Kind == ir.TypeSlice || bt.Kind == ir.TypeArray) && bt.Elem != nil {
			v = fe.coerce(*bt.Elem, s.Val, v)
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s[%s] = %s\n", base, idx, v)
	case *ir.SimdStore:
		return fe.emitSimdStore(s, depth)
	case *ir.MemStore:
		addr, err := fe.emitExpr(s.Addr, depth)
		if err != nil {
			return err
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		if scalarStore(s) {
			fe.indent(depth)
			fmt.Fprintf(fe.b, "*(%s) = %s\n", addr, fe.coerce(*s.Addr.Type().Elem, s.Val, v))
		} else {
			fe.emitMemStore(s.Kind, addr, s.Offset, v, depth)
		}
	case *ir.MemCopy:
		dst, err := fe.emitExpr(s.Dst, depth)
		if err != nil {
			return err
		}
		src, err := fe.emitExpr(s.Src, depth)
		if err != nil {
			return err
		}
		ln, err := fe.emitExpr(s.Len, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "copy(%s[:%s], %s[:%s])\n", dst, ln, src, ln)
	case *ir.MemZero:
		dst, err := fe.emitExpr(s.Dst, depth)
		if err != nil {
			return err
		}
		ln, err := fe.emitExpr(s.Len, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "clear(%s[:%s])\n", dst, ln)
	case *ir.If:
		cond, err := fe.emitExpr(s.Cond, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "if %s {\n", cond)
		if err := fe.emitStmts(s.Then, depth+1); err != nil {
			return err
		}
		if len(s.Else) > 0 {
			fe.indent(depth)
			fe.b.WriteString("} else {\n")
			if err := fe.emitStmts(s.Else, depth+1); err != nil {
				return err
			}
		}
		fe.indent(depth)
		fe.b.WriteString("}\n")
	case *ir.While:
		if !containsTryExpr(s.Cond) {
			cond, err := fe.emitExpr(s.Cond, depth)
			if err != nil {
				return err
			}
			fe.indent(depth)
			fmt.Fprintf(fe.b, "for %s {\n", cond)
		} else {
			fe.indent(depth)
			fe.b.WriteString("for {\n")
			cond, err := fe.emitExpr(s.Cond, depth+1)
			if err != nil {
				return err
			}
			fe.indent(depth + 1)
			fmt.Fprintf(fe.b, "if !(%s) { break }\n", cond)
		}
		if err := fe.emitBlock(s.Body, depth+1, true); err != nil {
			return err
		}
		fe.indent(depth)
		fe.b.WriteString("}\n")
	case *ir.ForRange:
		start, err := fe.emitExpr(s.Start, depth)
		if err != nil {
			return err
		}
		end, err := fe.emitExpr(s.End, depth)
		if err != nil {
			return err
		}
		cmp := "<"
		if s.Inclusive {
			cmp = "<="
		}
		tmp := fe.cg.nextTmp()
		tmpEnd := fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s := uint64(%s)\n", tmpEnd, end)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "for %s := uint64(%s); %s %s %s; %s++ {\n", tmp, start, tmp, cmp, tmpEnd, tmp)
		loc := fe.fn.LocalByID(s.ItemID)
		if loc.Type.Kind != ir.TypeInvalid && loc.Type.Kind != ir.TypeVoid {
			fe.indent(depth + 1)
			fmt.Fprintf(fe.b, "%s = %s(%s)\n", fe.localVar(s.ItemID), fe.cg.goType(loc.Type), tmp)
		}
		if err := fe.emitBlock(s.Body, depth+1, true); err != nil {
			return err
		}
		fe.indent(depth)
		fe.b.WriteString("}\n")
	case *ir.Switch:
		scrut, err := fe.emitExpr(s.Scrutinee, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "switch %s {\n", scrut)
		for _, c := range s.Cases {
			vals := make([]string, len(c.TagValues))
			for i, tv := range c.TagValues {
				if s.Scrutinee.Type().Kind == ir.TypeBool {
					if tv != 0 {
						vals[i] = "true"
					} else {
						vals[i] = "false"
					}
				} else {
					vals[i] = strconv.FormatInt(tv, 10)
				}
			}
			fe.indent(depth)
			fmt.Fprintf(fe.b, "case %s:\n", strings.Join(vals, ", "))
			if err := fe.emitStmts(c.Body, depth+1); err != nil {
				return err
			}
		}
		if len(s.Default) > 0 {
			fe.indent(depth)
			fe.b.WriteString("default:\n")
			if err := fe.emitStmts(s.Default, depth+1); err != nil {
				return err
			}
		}
		fe.indent(depth)
		fe.b.WriteString("}\n")
	case *ir.Break:
		if fe.cleanup != nil {
			fe.cleanup.LeaveLoop(fe.b)
		}
		fe.indent(depth)
		fe.b.WriteString("break\n")
	case *ir.Continue:
		if fe.cleanup != nil {
			fe.cleanup.LeaveLoop(fe.b)
		}
		fe.indent(depth)
		fe.b.WriteString("continue\n")
	case *ir.Return:
		if s.Val == nil && fe.fn.Ret.Kind == ir.TypeResult {
			fmt.Fprintf(fe.b, "return %s{}\n", fe.cg.goType(fe.fn.Ret))
			return nil
		}
		if s.Val == nil || fe.fn.Ret.Kind == ir.TypeVoid {
			fe.indent(depth)
			fe.b.WriteString("return\n")
			return nil
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		v = fe.coerce(fe.fn.Ret, s.Val, v)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "return %s\n", v)
	case *ir.Fail:
		if fe.cleanup != nil {
			fe.b.WriteString("__kdFailed=true\n")
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		if ir.IsTypedErrorResult(fe.fn.Ret) && s.Val != nil && ir.IsTypedErrorResult(s.Val.Type()) {
			fe.indent(depth)
			fmt.Fprintf(fe.b, "return %s\n", v)
		} else if fe.fn.Ret.Kind == ir.TypeResult {
			errGo := fe.cg.resErrGoType(fe.fn.Ret)
			rt := fe.cg.goType(fe.fn.Ret)
			fe.indent(depth)
			fmt.Fprintf(fe.b, "return %s{Err: %s(%s)}\n", rt, errGo, v)
		} else {
			fe.indent(depth)
			fmt.Fprintf(fe.b, "return %s\n", fe.coerce(fe.fn.Ret, s.Val, v))
		}
	case *ir.TraceAppend:
		buf, err := fe.emitExpr(s.Buffer, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "kdTraceAppend(%s, %q)\n", buf, s.Text)
	case *ir.Defer:
		if fe.cleanup != nil {
			gocleanup.Register(fe.b, s)
		} else {
			fe.b.WriteString("defer func() {\n")
		}
		if err := fe.emitStmts(s.Body, depth+1); err != nil {
			return err
		}
		if fe.cleanup != nil {
			fe.b.WriteString("})\n")
		} else {
			fe.b.WriteString("}()\n")
		}
	case *ir.ArenaBlock:
		capExpr, err := fe.emitExpr(s.Capacity, depth)
		if err != nil {
			return err
		}
		avar := fe.localVar(s.LocalID)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s = kdNewArena(uint64(%s))\n", avar, capExpr)
		fe.indent(depth)
		defer fe.cleanup.Resource(fe.b, s.Body, fmt.Sprintf("kdArenaReset(%s)", avar))()
		if err := fe.emitStmts(s.Body, depth); err != nil {
			return err
		}
	case *ir.RforkBlock:
		snap := fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s := kdP9Snapshot()\n", snap)
		fe.indent(depth)
		defer fe.cleanup.Resource(fe.b, s.Body, fmt.Sprintf("kdP9Restore(%s)", snap))()
		if s.Flags != nil {
			fl, err := fe.emitExpr(s.Flags, depth)
			if err != nil {
				return err
			}
			fe.indent(depth)
			fmt.Fprintf(fe.b, "_ = %s\n", fl)
		}
		if err := fe.emitStmts(s.Body, depth); err != nil {
			return err
		}
	case *ir.MountStmt:
		src, err := fe.emitExpr(s.Source, depth)
		if err != nil {
			return err
		}
		tgt, err := fe.emitExpr(s.Target, depth)
		if err != nil {
			return err
		}
		fl := "0"
		if s.Flags != nil {
			fl, err = fe.emitExpr(s.Flags, depth)
			if err != nil {
				return err
			}
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "kdP9AddMount(%s, %s, false, int64(%s))\n", src, tgt, fl)
	case *ir.BindStmt:
		src, err := fe.emitExpr(s.Source, depth)
		if err != nil {
			return err
		}
		tgt, err := fe.emitExpr(s.Target, depth)
		if err != nil {
			return err
		}
		fl := "0"
		if s.Flags != nil {
			fl, err = fe.emitExpr(s.Flags, depth)
			if err != nil {
				return err
			}
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "kdP9AddMount(%s, %s, true, int64(%s))\n", src, tgt, fl)
	case *ir.ParBlock:
		wg := fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "var %s sync.WaitGroup\n", wg)
		for _, br := range s.Branches {
			fe.indent(depth)
			fmt.Fprintf(fe.b, "%s.Add(1)\n", wg)
			fe.indent(depth)
			fe.b.WriteString("go func() {\n")
			fe.indent(depth + 1)
			fmt.Fprintf(fe.b, "defer %s.Done()\n", wg)
			worker := *fe
			worker.cleanup = nil
			if ir.HasDefer(br) || ir.HasResources(br) {
				worker.cleanup = gocleanup.Begin(fe.b, false)
			}
			if err := worker.emitStmts(br, depth+1); err != nil {
				return err
			}
			fe.indent(depth)
			fe.b.WriteString("}()\n")
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s.Wait()\n", wg)
	case *ir.AltBlock:
		fe.indent(depth)
		fe.b.WriteString("select {\n")
		for _, arm := range s.Arms {
			switch {
			case arm.IsDefault:
				fe.indent(depth)
				fe.b.WriteString("default:\n")
			default:
				if durExpr, ok := timeoutArmDurExpr(arm); ok {
					dur, err := fe.emitExpr(durExpr, depth)
					if err != nil {
						return err
					}
					fe.indent(depth)
					fmt.Fprintf(fe.b, "case <-time.After(time.Duration(%s)):\n", dur)
					break
				}
				if arm.IsRecv {
					ch, err := fe.emitExpr(arm.Channel, depth)
					if err != nil {
						return err
					}
					fe.indent(depth)
					if arm.BindID >= 0 {
						fmt.Fprintf(fe.b, "case %s = <-%s:\n", fe.localVar(arm.BindID), ch)
					} else {
						fmt.Fprintf(fe.b, "case <-%s:\n", ch)
					}
				} else if arm.IsSend {
					ch, err := fe.emitExpr(arm.Channel, depth)
					if err != nil {
						return err
					}
					sv, err := fe.emitExpr(arm.SendVal, depth)
					if err != nil {
						return err
					}
					fe.indent(depth)
					fmt.Fprintf(fe.b, "case %s <- %s:\n", ch, sv)
				}
			}
			if err := fe.emitStmts(arm.Body, depth+1); err != nil {
				return err
			}
		}
		fe.indent(depth)
		fe.b.WriteString("}\n")
	case *ir.SendStmt:
		ch, err := fe.emitExpr(s.Channel, depth)
		if err != nil {
			return err
		}
		v, err := fe.emitExpr(s.Val, depth)
		if err != nil {
			return err
		}
		if s.Channel.Type().Kind == ir.TypeChan && s.Channel.Type().Elem != nil {
			v = fe.coerce(*s.Channel.Type().Elem, s.Val, v)
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s <- %s\n", ch, v)
	case *ir.CapRevoke:
		gv, err := fe.emitExpr(s.Grant, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "kdGrantRevoke(%s)\n", gv)
	case *ir.CapClunk:
		gv, err := fe.emitExpr(s.Grant, depth)
		if err != nil {
			return err
		}
		fe.indent(depth)
		fmt.Fprintf(fe.b, "kdGrantClunk(%s)\n", gv)
	case *ir.CounterAdd:
		if fe.cg.mod.CounterTable != nil && len(fe.cg.mod.CounterTable.Sites) > 0 {
			fe.indent(depth)
			fmt.Fprintf(fe.b, "kdCounterAdd(%d, %d)\n", s.CounterID, s.Delta)
		}
	case *ir.Eval:
		v, err := fe.emitExpr(s.Expr, depth)
		if err != nil {
			return err
		}
		if v == "" {
			return nil
		}
		fe.indent(depth)
		if s.Expr.Type().Kind == ir.TypeVoid || isVoidCall(s.Expr) {
			fmt.Fprintf(fe.b, "%s\n", v)
		} else {
			fmt.Fprintf(fe.b, "_ = %s\n", v)
		}
	}
	return nil
}

func scalarStore(s *ir.MemStore) bool {
	t := s.Addr.Type()
	return s.Offset == 0 && (t.Kind == ir.TypeRef || t.Kind == ir.TypePtr) && t.Elem != nil && (t.Elem.IsNumeric() || t.Elem.Kind == ir.TypeBool)
}

func (fe *fnEmit) emitMemStore(kind ir.TypeKind, addr string, off uint32, val string, depth int) {
	fe.indent(depth)
	switch kind {
	case ir.TypeU8, ir.TypeI8, ir.TypeBool:
		fmt.Fprintf(fe.b, "%s[%d] = uint8(%s)\n", addr, off, val)
	case ir.TypeU16, ir.TypeI16, ir.TypeU16LE, ir.TypeI16LE:
		fmt.Fprintf(fe.b, "binary.LittleEndian.PutUint16(%s[%d:%d], uint16(%s))\n", addr, off, off+2, val)
	case ir.TypeU16BE, ir.TypeI16BE:
		fmt.Fprintf(fe.b, "binary.BigEndian.PutUint16(%s[%d:%d], uint16(%s))\n", addr, off, off+2, val)
	case ir.TypeU32, ir.TypeI32, ir.TypeU32LE, ir.TypeI32LE, ir.TypeFid, ir.TypeIdx:
		fmt.Fprintf(fe.b, "binary.LittleEndian.PutUint32(%s[%d:%d], uint32(%s))\n", addr, off, off+4, val)
	case ir.TypeU32BE, ir.TypeI32BE:
		fmt.Fprintf(fe.b, "binary.BigEndian.PutUint32(%s[%d:%d], uint32(%s))\n", addr, off, off+4, val)
	case ir.TypeU64, ir.TypeI64, ir.TypeU64LE, ir.TypeI64LE, ir.TypeBytes, ir.TypeDuration, ir.TypeMoney:
		fmt.Fprintf(fe.b, "binary.LittleEndian.PutUint64(%s[%d:%d], uint64(%s))\n", addr, off, off+8, val)
	case ir.TypeU64BE, ir.TypeI64BE:
		fmt.Fprintf(fe.b, "binary.BigEndian.PutUint64(%s[%d:%d], uint64(%s))\n", addr, off, off+8, val)
	default:
		fmt.Fprintf(fe.b, "_ = %s\n", val)
	}
}

// Match bindings read value.payload.Variant.field. Go stores each variant's
// fields directly on the enum, with numbered slots for tuple variants.
func (cg *codegen) enumPayloadField(x *ir.FieldGet) (ir.Expr, string) {
	variant, ok := x.Base.(*ir.FieldGet)
	if !ok {
		return nil, ""
	}
	payload, ok := variant.Base.(*ir.FieldGet)
	if !ok || payload.Field != "payload" || payload.Base.Type().Kind != ir.TypeEnum {
		return nil, ""
	}
	ed := cg.enums[payload.Base.Type().Name]
	if ed == nil || !ed.HasPayload {
		return nil, ""
	}
	name := sanitizeIdent(variant.Field)
	if len(ed.ByName[variant.Field].PayloadFields) != 0 {
		return payload.Base, fmt.Sprintf("F_%s_%s", name, sanitizeIdent(x.Field))
	}
	return payload.Base, fmt.Sprintf("P_%s_%s", name, strings.TrimPrefix(x.Field, "f"))
}

func (fe *fnEmit) emitExpr(e ir.Expr, depth int) (string, error) {
	if e == nil {
		return "", nil
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		if x.Ty.Kind == ir.TypeVoid {
			return "", nil
		}
		if x.Ty.Kind == ir.TypeBool {
			if x.Val != 0 {
				return "true", nil
			}
			return "false", nil
		}
		if x.Ty.Kind == ir.TypeEnum {
			return fmt.Sprintf("%s(%d)", fe.cg.goType(x.Ty), x.Val), nil
		}
		return fe.cg.integerLiteral(x.Ty, x.Val), nil
	case *ir.ConstInt128:
		return fmt.Sprintf("%s{Lo: 0x%x, Hi: 0x%x}", fe.cg.goType(x.Ty), x.Bits.Lo, x.Bits.Hi), nil
	case *ir.ConstFloat:
		return goliteral.FloatExpr(x.Val, x.Ty.EffectiveKind()), nil
	case *ir.ConstBool:
		if x.Val {
			return "true", nil
		}
		return "false", nil
	case *ir.ConstStr:
		return strconv.Quote(x.Val), nil
	case *ir.ConstBytes:
		return byteSliceLit(x.Val), nil
	case *ir.ConstNull:
		switch x.Ty.Kind {
		case ir.TypeArray, ir.TypeOptional, ir.TypeResult, ir.TypeStruct, ir.TypeEnum:
			return fe.cg.zeroVal(x.Ty), nil
		}
		return "nil", nil
	case *ir.LocalGet:
		return fe.localVar(x.LocalID), nil
	case *ir.GlobalGet:
		return fmt.Sprintf("kdG_%d", x.GlobalID), nil
	case *ir.Unary:
		opd, err := fe.emitExpr(x.Operand, depth)
		if err != nil {
			return "", err
		}
		if x.Ty.Is128Bit() && (x.Op == "-" || x.Op == "~") {
			return gowide.EmitUnary(x.Op, x.Ty, opd), nil
		}
		switch x.Op {
		case "~":
			return "(^(" + opd + "))", nil
		case "&", "&mut":
			if x.Operand.Type().Kind == ir.TypeArena {
				return opd, nil
			}
			if ir.Addressable(x.Operand) {
				return "&(" + opd + ")", nil
			}
			tmp := fe.cg.nextTmp()
			fe.indent(depth)
			fmt.Fprintf(fe.b, "%s := %s\n", tmp, opd)
			return "&" + tmp, nil
		default:
			return "(" + x.Op + "(" + opd + "))", nil
		}
	case *ir.Binary:
		if (x.Op == "&&" || x.Op == "||") && containsTryExpr(x.Right) {
			return fe.emitShortCircuitWithTry(x, depth)
		}
		l, err := fe.emitExpr(x.Left, depth)
		if err != nil {
			return "", err
		}
		r, err := fe.emitExpr(x.Right, depth)
		if err != nil {
			return "", err
		}
		if mathcall.InvalidResult(fe.fn, x) {
			return goliteral.Arithmetic(x.Ty, x.Op, l, r), nil
		}
		return fe.emitBinary(x.Op, fe.effType(x.Left), fe.effType(x.Right), l, r, x.Ty), nil
	case *ir.Cast:
		src, err := fe.emitExpr(x.Src, depth)
		if err != nil {
			return "", err
		}
		return fe.emitCast(x.DstTy, x.Src, src), nil
	case *ir.FieldGet:
		if obj, field := fe.cg.enumPayloadField(x); obj != nil {
			base, err := fe.emitExpr(obj, depth)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("(%s).%s", base, field), nil
		}
		base, err := fe.emitExpr(x.Base, depth)
		if err != nil {
			return "", err
		}
		bt := x.Base.Type()
		if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil {
			bt = *bt.Elem
		}
		if bt.Kind == ir.TypeVec4f || bt.Kind == ir.TypeVec4i {
			return fmt.Sprintf("%s[%d]", base, vecLaneIndex(x.Field)), nil
		}
		if bt.Kind == ir.TypeOptional && x.Field == "has_val" {
			return fmt.Sprintf("(%s).HasVal", base), nil
		}
		if (bt.Kind == ir.TypeOptional || bt.Kind == ir.TypeResult) && x.Field == "val" {
			return fmt.Sprintf("(%s).Val", base), nil
		}
		if bt.Kind == ir.TypeResult && x.Field == "err" {
			errExpr := fmt.Sprintf("(%s).Err", base)
			errGo := fe.cg.resErrGoType(bt)
			if gt := fe.cg.goType(x.Ty); gt != "" && gt != "any" && gt != errGo {
				return fmt.Sprintf("%s(%s)", gt, errExpr), nil
			}
			return errExpr, nil
		}
		if bt.Kind == ir.TypeArena && x.Field == "remaining" {
			return fmt.Sprintf("kdArenaRemaining(%s)", base), nil
		}
		return fmt.Sprintf("(%s).%s", base, fieldIdent(x.Field)), nil
	case *ir.IndexGet:
		base, err := fe.emitExpr(x.Base, depth)
		if err != nil {
			return "", err
		}
		idx, err := fe.emitExpr(x.Index, depth)
		if err != nil {
			return "", err
		}
		if x.Base.Type().IsMask() {
			return fmt.Sprintf("((%s)[%s] != 0)", base, idx), nil
		}
		return fmt.Sprintf("(%s)[%s]", base, idx), nil
	case *ir.TupleLit:
		parts := make([]string, 0, len(x.Elems))
		for i, el := range x.Elems {
			ev, err := fe.emitExpr(el, depth)
			if err != nil {
				return "", err
			}
			if i < len(x.Ty.Fields) {
				ev = fe.coerce(x.Ty.Fields[i], el, ev)
			}
			parts = append(parts, fmt.Sprintf("F%d: %s", i, ev))
		}
		return fmt.Sprintf("%s{%s}", fe.cg.goType(x.Ty), strings.Join(parts, ", ")), nil
	case *ir.TupleGet:
		base, err := fe.emitExpr(x.Base, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s).F%d", base, x.Index), nil
	case *ir.CapAcquire:
		rt := fe.cg.goType(x.Ty)
		return fmt.Sprintf("func() %s { _v, _e := kdGrantAcquire(%d); return %s{Val: _v, Err: _e} }()", rt, x.BindingID, rt), nil
	case *ir.CapDelegate:
		gv, err := fe.emitExpr(x.Grant, depth)
		if err != nil {
			return "", err
		}
		rt := fe.cg.goType(x.Ty)
		return fmt.Sprintf("func() %s { _v, _e := kdGrantDelegate(%s, %d); return %s{Val: _v, Err: _e} }()", rt, gv, x.BindingID, rt), nil
	case *ir.CapInvoke:
		gv, err := fe.emitExpr(x.Grant, depth)
		if err != nil {
			return "", err
		}
		_, needMode, _ := ir.ParseCapVerb(x.Verb)
		bufExpr := "nil"
		if len(x.Args) > 0 {
			bv, err := fe.emitExpr(x.Args[0], depth)
			if err != nil {
				return "", err
			}
			bufExpr = bv
		}
		rt := fe.cg.goType(x.Ty)
		return fmt.Sprintf("func() %s { _v, _e := kdGrantInvoke(%s, %d, %d, %s); return %s{Val: _v, Err: _e} }()",
			rt, gv, uint8(x.VerbMask), uint8(needMode), bufExpr, rt), nil
	case *ir.StructLit:
		sname := fe.cg.goType(x.Ty)
		if sname == "" || sname == "any" {
			sname = "kdS_" + sanitizeIdent(x.StructName)
		}
		sd := fe.cg.structs[x.StructName]
		parts := make([]string, 0, len(x.Fields))
		for _, f := range x.Fields {
			fv, err := fe.emitExpr(f.Val, depth)
			if err != nil {
				return "", err
			}
			if sd != nil {
				if fl, ok := sd.ByName[f.Name]; ok {
					fv = fe.coerce(fl.Type, f.Val, fv)
				}
			}
			parts = append(parts, fmt.Sprintf("%s: %s", fieldIdent(f.Name), fv))
		}
		return fmt.Sprintf("%s{%s}", sname, strings.Join(parts, ", ")), nil
	case *ir.ArrayLit:
		elems := make([]string, len(x.Elems))
		for i, el := range x.Elems {
			ev, err := fe.emitExpr(el, depth)
			if err != nil {
				return "", err
			}
			if x.Ty.Elem != nil {
				ev = fe.coerce(*x.Ty.Elem, el, ev)
			}
			elems[i] = ev
		}
		return fmt.Sprintf("%s{%s}", fe.cg.goType(x.Ty), strings.Join(elems, ", ")), nil
	case *ir.MakeEnum:
		ed := fe.cg.enums[x.EnumName]
		ename := "kdE_" + sanitizeIdent(x.EnumName)
		if ed == nil || !ed.HasPayload {
			return fmt.Sprintf("%s(%d)", ename, x.Tag), nil
		}
		parts := []string{fmt.Sprintf("Tag: %d", x.Tag)}
		variant := ed.ByName[x.Variant]
		for i, p := range x.Payload {
			pv, err := fe.emitExpr(p, depth)
			if err != nil {
				return "", err
			}
			field := fmt.Sprintf("P_%s_%d", sanitizeIdent(x.Variant), i)
			if i < len(variant.PayloadFields) {
				field = fmt.Sprintf("F_%s_%s", sanitizeIdent(x.Variant), sanitizeIdent(variant.PayloadFields[i].Name))
			}
			parts = append(parts, field+": "+pv)
		}
		return fmt.Sprintf("%s{%s}", ename, strings.Join(parts, ", ")), nil
	case *ir.TagOf:
		v, err := fe.emitExpr(x.Val, depth)
		if err != nil {
			return "", err
		}
		if ed := fe.cg.enums[x.Val.Type().Name]; ed != nil && ed.HasPayload {
			return fmt.Sprintf("(%s).Tag", v), nil
		}
		return fmt.Sprintf("%s(%s)", fe.cg.goType(x.Ty), v), nil
	case *ir.MemLoad:
		addr, err := fe.emitExpr(x.Addr, depth)
		if err != nil {
			return "", err
		}
		return fe.emitMemLoad(x.Kind, addr, x.Offset, x.Ty), nil
	case *ir.MemEq:
		a, err := fe.emitExpr(x.A, depth)
		if err != nil {
			return "", err
		}
		b, err := fe.emitExpr(x.B, depth)
		if err != nil {
			return "", err
		}
		ln, err := fe.emitExpr(x.Len, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("bytes.Equal(%s[:%s], %s[:%s])", a, ln, b, ln), nil
	case *ir.SliceMake:
		ptr, err := fe.emitExpr(x.Ptr, depth)
		if err != nil {
			return "", err
		}
		ln, err := fe.emitExpr(x.Len, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s)[:%s]", ptr, ln), nil
	case *ir.SlicePtr:
		sl, err := fe.emitExpr(x.Slice, depth)
		if err != nil {
			return "", err
		}
		return sl, nil
	case *ir.SliceLen:
		sl, err := fe.emitExpr(x.Slice, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("uint64(len(%s))", sl), nil
	case *ir.SliceSub:
		return fe.emitSliceSub(x, depth)
	case *ir.SimdOp:
		return fe.emitSimd(x, depth)
	case *ir.MathUnary:
		return fe.emitMathUnary(x, depth)
	case *ir.MathBinary:
		return fe.emitMathBinary(x, depth)
	case *ir.MulHigh:
		l, err := fe.emitExpr(x.Left, depth)
		if err != nil {
			return "", err
		}
		r, err := fe.emitExpr(x.Right, depth)
		if err != nil {
			return "", err
		}
		return gowide.EmitMulHigh(x.Ty, l, r), nil
	case *ir.ChanMake:
		capVal, err := fe.emitExpr(x.Cap, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("make(%s, %s)", fe.cg.goType(x.Ty), capVal), nil
	case *ir.RecvExpr:
		ch, err := fe.emitExpr(x.Channel, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(<-%s)", ch), nil
	case *ir.ResultMake:
		rt := fe.cg.goType(x.Ty)
		if x.Ok {
			if x.Value == nil || x.Value.Type().Kind == ir.TypeVoid {
				return rt + "{Tag: 0}", nil
			}
			v, err := fe.emitExpr(x.Value, depth)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("%s{Tag: 0, Ok: %s}", rt, v), nil
		}
		if x.Value == nil || x.Value.Type().Kind == ir.TypeVoid {
			return fmt.Sprintf("%s{Tag: %d}", rt, x.Member), nil
		}
		v, err := fe.emitExpr(x.Value, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s{Tag: %d, E%d: %s}", rt, x.Member, x.Member, v), nil
	case *ir.ResultTag:
		b, err := fe.emitExpr(x.Base, depth)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s).Tag", b), nil
	case *ir.ResultPayload:
		b, err := fe.emitExpr(x.Base, depth)
		if err != nil {
			return "", err
		}
		if x.Member == 0 {
			return fmt.Sprintf("(%s).Ok", b), nil
		}
		return fmt.Sprintf("(%s).E%d", b, x.Member), nil
	case *ir.TryExpr:
		op, err := fe.emitExpr(x.Operand, depth)
		if err != nil {
			return "", err
		}
		tmp := fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s := %s\n", tmp, op)
		opTy := x.Operand.Type()
		if ir.IsTypedErrorResult(opTy) || ir.IsTypedErrorResult(fe.fn.Ret) {
			errCond := tmp + ".Tag != 0"
			if !ir.IsTypedErrorResult(opTy) {
				errCond = tmp + ".Err != 0"
			}
			fe.indent(depth)
			fmt.Fprintf(fe.b, "if %s {\n", errCond)
			if x.TraceBuf != nil {
				tb, terr := fe.emitExpr(x.TraceBuf, depth+1)
				if terr != nil {
					return "", terr
				}
				fe.indent(depth + 1)
				fmt.Fprintf(fe.b, "kdTraceAppend(%s, %q)\n", tb, x.TraceText)
			}
			if ir.IsTypedErrorResult(fe.fn.Ret) {
				rt := fe.cg.goType(fe.fn.Ret)
				if !ir.IsTypedErrorResult(opTy) && len(x.TagMap) > 1 {
					dstTag := x.TagMap[1]
					fe.indent(depth + 1)
					fmt.Fprintf(fe.b, "return %s{Tag: %d, E%d: %s.Err}\n", rt, dstTag, dstTag, tmp)
				} else if len(x.TagMap) > 0 {
					fe.indent(depth + 1)
					fmt.Fprintf(fe.b, "switch %s.Tag {\n", tmp)
					for srcTag := 1; srcTag < len(x.TagMap); srcTag++ {
						dstTag := x.TagMap[srcTag]
						if dstTag == 0 {
							continue
						}
						fe.indent(depth + 1)
						fmt.Fprintf(fe.b, "case %d: return %s{Tag: %d, E%d: %s.E%d}\n", srcTag, rt, dstTag, dstTag, tmp, srcTag)
					}
					fe.indent(depth + 1)
					fmt.Fprintf(fe.b, "default: return %s{Tag: %s.Tag}\n", rt, tmp)
					fe.indent(depth + 1)
					fe.b.WriteString("}\n")
				} else {
					fe.indent(depth + 1)
					fmt.Fprintf(fe.b, "return %s\n", tmp)
				}
			} else {
				fe.indent(depth + 1)
				fmt.Fprintf(fe.b, "return %s\n", fe.cg.zeroVal(fe.fn.Ret))
			}
			fe.indent(depth)
			fe.b.WriteString("}\n")
			if x.Ty.Kind == ir.TypeVoid {
				return "", nil
			}
			if !ir.IsTypedErrorResult(opTy) {
				return tmp + ".Val", nil
			}
			return tmp + ".Ok", nil
		}
		fe.indent(depth)
		if fe.fn.Ret.Kind == ir.TypeResult {
			errGo := fe.cg.resErrGoType(fe.fn.Ret)
			rt := fe.cg.goType(fe.fn.Ret)
			fmt.Fprintf(fe.b, "if %s.Err != 0 { return %s{Err: %s(%s.Err)} }\n", tmp, rt, errGo, tmp)
		} else {
			fmt.Fprintf(fe.b, "if %s.Err != 0 { return %s }\n", tmp, fe.cg.zeroVal(fe.fn.Ret))
		}
		if x.Ty.Kind == ir.TypeVoid {
			return "", nil
		}
		return tmp + ".Val", nil
	case *ir.HostGetProp:
		obj, err := fe.emitExpr(x.Obj, depth)
		if err != nil {
			return "", err
		}
		if x.Prop == "len" {
			return fmt.Sprintf("uint64(len(%s))", obj), nil
		}
		return fe.cg.zeroVal(x.Ty), nil
	case *ir.Call:
		return fe.emitCall(x, depth)
	default:
		return fe.cg.zeroVal(e.Type()), nil
	}
}

func (fe *fnEmit) emitShortCircuitWithTry(x *ir.Binary, depth int) (string, error) {
	l, err := fe.emitExpr(x.Left, depth)
	if err != nil {
		return "", err
	}
	res := fe.cg.nextTmp()
	fe.indent(depth)
	if x.Op == "&&" {
		fmt.Fprintf(fe.b, "%s := false\n", res)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "if %s {\n", l)
	} else {
		fmt.Fprintf(fe.b, "%s := true\n", res)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "if !(%s) {\n", l)
	}
	r, err := fe.emitExpr(x.Right, depth+1)
	if err != nil {
		return "", err
	}
	fe.indent(depth + 1)
	fmt.Fprintf(fe.b, "%s = %s\n", res, r)
	fe.indent(depth)
	fe.b.WriteString("}\n")
	return res, nil
}

func (fe *fnEmit) emitBinary(op string, lty, rty ir.Type, l, r string, outTy ir.Type) string {
	if outTy.Is128Bit() || lty.Is128Bit() || rty.Is128Bit() {
		return gowide.EmitBinary(op, outTy, lty, rty, l, r)
	}
	// Optional comparison with null/nil.
	if lty.Kind == ir.TypeOptional && (op == "==" || op == "!=") && r == "nil" {
		if op == "==" {
			return fmt.Sprintf("(!(%s).HasVal)", l)
		}
		return fmt.Sprintf("(%s).HasVal", l)
	}
	if rty.Kind == ir.TypeOptional && (op == "==" || op == "!=") && l == "nil" {
		if op == "==" {
			return fmt.Sprintf("(!(%s).HasVal)", r)
		}
		return fmt.Sprintf("(%s).HasVal", r)
	}
	// Align integer operand widths when mixed (e.g. usize vs i32 literals).
	if lty.IsInteger() && rty.IsInteger() && !isShiftOp(op) && fe.cg.goType(lty) != fe.cg.goType(rty) {
		target := outTy
		if !target.IsInteger() {
			if lty.Kind == ir.TypeUsize || rty.Kind == ir.TypeUsize {
				target = ir.TyUsize
			} else if lty.Is64Bit() || rty.Is64Bit() {
				if lty.IsUnsigned() && rty.IsUnsigned() {
					target = ir.TyU64
				} else {
					target = ir.TyI64
				}
			} else {
				target = lty
			}
		}
		gt := fe.cg.goType(target)
		l = fmt.Sprintf("%s(%s)", gt, l)
		r = fmt.Sprintf("%s(%s)", gt, r)
	}
	// An explicit conversion forces rounding before a subsequent addition.
	if outTy.IsFloat() && op == "*" && !slices.Contains(fe.fn.Attrs, "fastmath") {
		return fmt.Sprintf("%s((%s) * (%s))", fe.cg.goType(outTy), l, r)
	}
	return fmt.Sprintf("((%s) %s (%s))", l, op, r)
}

func (fe *fnEmit) emitCast(dst ir.Type, from ir.Expr, expr string) string {
	src := fe.effType(from)
	if dst.Is128Bit() || src.Is128Bit() {
		return gowide.EmitCast(src, dst, expr)
	}
	if dst.Equal(src) {
		return expr
	}
	if dst.Kind == ir.TypeSlice && src.Kind == ir.TypeArray {
		return goview.Array(from, expr, fe.cg.goType)
	}
	if dst.Kind == ir.TypeSlice && dst.Elem != nil && dst.Elem.Kind == ir.TypeU8 && src.Kind == ir.TypeStr {
		return fmt.Sprintf("[]uint8(%s)", expr)
	}
	if dst.Kind == ir.TypeStr && src.Kind == ir.TypeSlice && src.Elem != nil && src.Elem.Kind == ir.TypeU8 {
		return fmt.Sprintf("string(%s)", expr)
	}
	if dst.Kind == ir.TypeBool && src.IsInteger() {
		return fmt.Sprintf("((%s) != 0)", expr)
	}
	if dst.IsInteger() && src.Kind == ir.TypeBool {
		return fmt.Sprintf("func() %s { if %s { return 1 }; return 0 }()", fe.cg.goType(dst), expr)
	}
	gt := fe.cg.goType(dst)
	if gt == "" {
		return expr
	}
	return fmt.Sprintf("%s(%s)", gt, expr)
}

func (fe *fnEmit) coerce(dst ir.Type, from ir.Expr, expr string) string {
	src := fe.effType(from)
	if expr == "" || dst.Kind == ir.TypeInvalid || dst.Kind == ir.TypeVoid {
		return expr
	}
	if dst.Kind == ir.TypeOptional && src.Kind != ir.TypeOptional {
		ot := fe.cg.goType(dst)
		if expr == "nil" {
			return ot + "{}"
		}
		if dst.Elem != nil {
			expr = fe.coerce(*dst.Elem, from, expr)
		}
		return fmt.Sprintf("%s{HasVal: true, Val: %s}", ot, expr)
	}
	if dst.Kind == ir.TypeResult && src.Kind != ir.TypeResult {
		rt := fe.cg.goType(dst)
		if dst.Elem != nil && dst.Elem.Kind != ir.TypeVoid {
			expr = fe.coerce(*dst.Elem, from, expr)
			return fmt.Sprintf("%s{Val: %s, Err: 0}", rt, expr)
		}
		return fmt.Sprintf("%s{Err: 0}", rt)
	}
	if dst.Kind == ir.TypeSlice && src.Kind == ir.TypeArray {
		return goview.Array(from, expr, fe.cg.goType)
	}
	if dst.Kind == ir.TypeSlice && dst.Elem != nil && dst.Elem.Kind == ir.TypeU8 && src.Kind == ir.TypeStr {
		return fmt.Sprintf("[]uint8(%s)", expr)
	}
	if dst.Kind == ir.TypeStr && src.Kind == ir.TypeSlice && src.Elem != nil && src.Elem.Kind == ir.TypeU8 {
		return fmt.Sprintf("string(%s)", expr)
	}
	if dst.Kind == ir.TypeOptional && src.Kind == ir.TypeOptional && expr == "nil" {
		return fe.cg.goType(dst) + "{}"
	}
	if dst.IsNumeric() && src.IsNumeric() && fe.cg.goType(dst) != fe.cg.goType(src) {
		return fmt.Sprintf("%s(%s)", fe.cg.goType(dst), expr)
	}
	return expr
}

func (fe *fnEmit) emitSliceSub(x *ir.SliceSub, depth int) (string, error) {
	base, err := fe.emitExpr(x.Slice, depth)
	if err != nil {
		return "", err
	}
	st, err := fe.emitExpr(x.Start, depth)
	if err != nil {
		return "", err
	}
	var en string
	if !x.UsesBaseLength() {
		en, err = fe.emitExpr(x.End, depth)
		if err != nil {
			return "", err
		}
	}
	return goview.Sub(x, base, st, en, fe.cg.goType), nil
}

func (fe *fnEmit) emitMemLoad(kind ir.TypeKind, addr string, off uint32, outTy ir.Type) string {
	gt := fe.cg.goType(outTy)
	switch kind {
	case ir.TypeU8:
		return fmt.Sprintf("%s(%s[%d])", gt, addr, off)
	case ir.TypeI8:
		return fmt.Sprintf("%s(int8(%s[%d]))", gt, addr, off)
	case ir.TypeU16, ir.TypeU16LE:
		return fmt.Sprintf("%s(binary.LittleEndian.Uint16(%s[%d:%d]))", gt, addr, off, off+2)
	case ir.TypeI16, ir.TypeI16LE:
		return fmt.Sprintf("%s(int16(binary.LittleEndian.Uint16(%s[%d:%d])))", gt, addr, off, off+2)
	case ir.TypeU16BE:
		return fmt.Sprintf("%s(binary.BigEndian.Uint16(%s[%d:%d]))", gt, addr, off, off+2)
	case ir.TypeI16BE:
		return fmt.Sprintf("%s(int16(binary.BigEndian.Uint16(%s[%d:%d])))", gt, addr, off, off+2)
	case ir.TypeU32, ir.TypeU32LE, ir.TypeFid, ir.TypeIdx:
		return fmt.Sprintf("%s(binary.LittleEndian.Uint32(%s[%d:%d]))", gt, addr, off, off+4)
	case ir.TypeI32, ir.TypeI32LE:
		return fmt.Sprintf("%s(int32(binary.LittleEndian.Uint32(%s[%d:%d])))", gt, addr, off, off+4)
	case ir.TypeU32BE:
		return fmt.Sprintf("%s(binary.BigEndian.Uint32(%s[%d:%d]))", gt, addr, off, off+4)
	case ir.TypeI32BE:
		return fmt.Sprintf("%s(int32(binary.BigEndian.Uint32(%s[%d:%d])))", gt, addr, off, off+4)
	case ir.TypeU64, ir.TypeU64LE, ir.TypeBytes:
		return fmt.Sprintf("%s(binary.LittleEndian.Uint64(%s[%d:%d]))", gt, addr, off, off+8)
	case ir.TypeI64, ir.TypeI64LE, ir.TypeDuration, ir.TypeMoney:
		return fmt.Sprintf("%s(int64(binary.LittleEndian.Uint64(%s[%d:%d])))", gt, addr, off, off+8)
	case ir.TypeU64BE:
		return fmt.Sprintf("%s(binary.BigEndian.Uint64(%s[%d:%d]))", gt, addr, off, off+8)
	case ir.TypeI64BE:
		return fmt.Sprintf("%s(int64(binary.BigEndian.Uint64(%s[%d:%d])))", gt, addr, off, off+8)
	default:
		return fe.cg.zeroVal(outTy)
	}
}

func (fe *fnEmit) emitSimd(x *ir.SimdOp, depth int) (string, error) {
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		av, err := fe.emitExpr(a, depth)
		if err != nil {
			return "", err
		}
		args[i] = av
	}
	if isPortableVecSimd(x) {
		return fe.emitPortableVecSimd(x, args)
	}
	switch x.Op {
	case "make":
		return fmt.Sprintf("%s{%s}", fe.cg.goType(x.Ty), strings.Join(args, ", ")), nil
	case "splat":
		if x.Ty.Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4i{%s, %s, %s, %s}", args[0], args[0], args[0], args[0]), nil
		}
		if x.Ty.Kind == ir.TypeVec16u8 {
			return fmt.Sprintf("kdVec16u8{%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s,%[1]s}", args[0]), nil
		}
		return fmt.Sprintf("kdVec4f{%s, %s, %s, %s}", args[0], args[0], args[0], args[0]), nil
	case "add":
		if x.Ty.Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4iAdd(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kdVec4fAdd(%s, %s)", args[0], args[1]), nil
	case "sub":
		if x.Ty.Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4iSub(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kdVec4fSub(%s, %s)", args[0], args[1]), nil
	case "mul":
		if len(x.Args) == 2 && x.Args[0].Type().Kind == ir.TypeMat4f {
			return fmt.Sprintf("kdMat4fMulVec4(%s, %s)", args[0], args[1]), nil
		}
		if x.Ty.Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4iMul(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kdVec4fMul(%s, %s)", args[0], args[1]), nil
	case "div":
		if x.Ty.Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4iDiv(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kdVec4fDiv(%s, %s)", args[0], args[1]), nil
	case "fma":
		return fmt.Sprintf("kdVec4fFma(%s, %s, %s)", args[0], args[1], args[2]), nil
	case "dot":
		if len(x.Args) > 0 && x.Args[0].Type().Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4iDot(%s, %s)", args[0], args[1]), nil
		}
		return fmt.Sprintf("kdVec4fDot(%s, %s)", args[0], args[1]), nil
	case "hsum":
		if len(x.Args) > 0 && x.Args[0].Type().Kind == ir.TypeVec4i {
			return fmt.Sprintf("kdVec4iHsum(%s)", args[0]), nil
		}
		return fmt.Sprintf("kdVec4fHsum(%s)", args[0]), nil
	case "min":
		return fmt.Sprintf("kdVec4fMin(%s, %s)", args[0], args[1]), nil
	case "max":
		return fmt.Sprintf("kdVec4fMax(%s, %s)", args[0], args[1]), nil
	case "clamp":
		return fmt.Sprintf("kdVec4fClamp(%s, %s, %s)", args[0], args[1], args[2]), nil
	default:
		return fe.cg.zeroVal(x.Ty), nil
	}
}

func (fe *fnEmit) emitMathUnary(x *ir.MathUnary, depth int) (string, error) {
	a, err := fe.emitExpr(x.Arg, depth)
	if err != nil {
		return "", err
	}
	switch x.Op {
	case "f32_sqrt":
		return goliteral.Arithmetic(x.Ty, "sqrt", a, ""), nil
	case "f32_abs":
		return fmt.Sprintf("float32(math.Abs(float64(%s)))", a), nil
	case "f64_bits":
		return fmt.Sprintf("math.Float64bits(float64(%s))", a), nil
	case "f64_from_bits":
		return fmt.Sprintf("math.Float64frombits(uint64(%s))", a), nil
	case "f32_bits":
		return fmt.Sprintf("math.Float32bits(%s)", a), nil
	case "f32_from_bits":
		return fmt.Sprintf("math.Float32frombits(%s)", a), nil
	case "f64_sqrt":
		return goliteral.Arithmetic(x.Ty, "sqrt", a, ""), nil
	case "f64_abs":
		return fmt.Sprintf("math.Abs(%s)", a), nil
	default:
		return a, nil
	}
}

func (fe *fnEmit) emitMathBinary(x *ir.MathBinary, depth int) (string, error) {
	a, err := fe.emitExpr(x.A, depth)
	if err != nil {
		return "", err
	}
	b, err := fe.emitExpr(x.B, depth)
	if err != nil {
		return "", err
	}
	switch x.Op {
	case "f32_min":
		return fmt.Sprintf("float32(math.Min(float64(%s), float64(%s)))", a, b), nil
	case "f32_max":
		return fmt.Sprintf("float32(math.Max(float64(%s), float64(%s)))", a, b), nil
	case "f64_min":
		return fmt.Sprintf("math.Min(%s, %s)", a, b), nil
	case "f64_max":
		return fmt.Sprintf("math.Max(%s, %s)", a, b), nil
	default:
		return a, nil
	}
}

func (fe *fnEmit) emitCall(x *ir.Call, depth int) (string, error) {
	if len(x.Args) == 2 && x.Args[0].Type().Kind == ir.TypeOptional &&
		(x.FuncName == "opt::unwrap_or" || x.FuncName == "unwrap_or" || strings.HasSuffix(x.FuncName, ".unwrap_or")) {
		// Evaluate the receiver once and keep any fallback statements inside
		// the branch, including calls that can return early.
		opt, err := fe.emitExpr(x.Args[0], depth)
		if err != nil {
			return "", err
		}
		tmp := fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s := %s\n", tmp, opt)
		fe.indent(depth)
		fmt.Fprintf(fe.b, "if !%s.HasVal {\n", tmp)
		fallback, err := fe.emitExpr(x.Args[1], depth+1)
		if err != nil {
			return "", err
		}
		fallback = fe.coerce(x.Ty, x.Args[1], fallback)
		fe.indent(depth + 1)
		fmt.Fprintf(fe.b, "%s.Val = %s\n", tmp, fallback)
		fe.indent(depth)
		fe.b.WriteString("}\n")
		return tmp + ".Val", nil
	}
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		av, err := fe.emitExpr(a, depth)
		if err != nil {
			return "", err
		}
		args[i] = av
	}

	switch x.FuncName {
	case "println", "fmt::println", "io::println":
		return fmt.Sprintf("kdWrite(os.Stdout, true%s)", joinCommaArgs(args)), nil
	case "print", "fmt::print":
		return fmt.Sprintf("kdWrite(os.Stdout, false%s)", joinCommaArgs(args)), nil
	case "eprintln", "fmt::eprintln":
		return fmt.Sprintf("kdWrite(os.Stderr, true%s)", joinCommaArgs(args)), nil
	case "eprint", "fmt::eprint":
		return fmt.Sprintf("kdWrite(os.Stderr, false%s)", joinCommaArgs(args)), nil
	case "log::debug":
		return fmt.Sprintf("func() { kdWrite(os.Stderr, false, %q); kdWrite(os.Stderr, true%s) }()", "[DEBUG] ", joinCommaArgs(args)), nil
	case "log::info":
		return fmt.Sprintf("func() { kdWrite(os.Stderr, false, %q); kdWrite(os.Stderr, true%s) }()", "[INFO] ", joinCommaArgs(args)), nil
	case "log::warn":
		return fmt.Sprintf("func() { kdWrite(os.Stderr, false, %q); kdWrite(os.Stderr, true%s) }()", "[WARN] ", joinCommaArgs(args)), nil
	case "log::error":
		return fmt.Sprintf("func() { kdWrite(os.Stderr, false, %q); kdWrite(os.Stderr, true%s) }()", "[ERROR] ", joinCommaArgs(args)), nil
	case "os::argc":
		return "kdOSArgc()", nil
	case "os::argv":
		return fmt.Sprintf("kdOSArgv(uint64(%s))", args[0]), nil
	case "os::env":
		ot := fe.cg.goType(x.Ty)
		if x.Ty.Kind != ir.TypeOptional {
			ot = fe.cg.optTypeName(ir.TyStr)
		}
		tv, tok := fe.cg.nextTmp(), fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s, %s := os.LookupEnv(%s)\n", tv, tok, args[0])
		return fmt.Sprintf("%s{HasVal: %s, Val: %s}", ot, tok, tv), nil
	case "os::exit":
		return fmt.Sprintf("os.Exit(int(%s))", args[0]), nil
	case "fs::exists":
		return fmt.Sprintf("kdFSExists(%s)", args[0]), nil
	case "fs::read_file":
		rt := fe.cg.goType(x.Ty)
		td, te := fe.cg.nextTmp(), fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s, %s := kdFSReadBytes(%s, %s)\n", td, te, args[0], args[1])
		return fmt.Sprintf("%s{Val: %s, Err: %s}", rt, td, te), nil
	case "fs::write_file", "fs::create_executable":
		data := fe.coerce(ir.TySliceU8, x.Args[1], args[1])
		rt := fe.cg.goType(x.Ty)
		tn, te := fe.cg.nextTmp(), fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s, %s := kdFSWriteBytes(%s, %s, %t)\n", tn, te, args[0], data, x.FuncName == "fs::create_executable")
		return fmt.Sprintf("%s{Val: %s, Err: %s}", rt, tn, te), nil
	case "fs::mmap_ro":
		rt := fe.cg.goType(x.Ty)
		td, te := fe.cg.nextTmp(), fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s, %s := kdFSMmapRO(%s)\n", td, te, args[0])
		return fmt.Sprintf("%s{Val: %s, Err: %s}", rt, td, te), nil
	case "fs::munmap":
		return fmt.Sprintf("_ = (%s)", args[0]), nil
	case "os::cpu_count", "sys::cpu_count", "par::cpu_count", "cpu::count":
		return "uint64(runtime.NumCPU())", nil
	case "atomic::load_i64":
		return fmt.Sprintf("atomic.LoadInt64(%s)", args[0]), nil
	case "atomic::store_i64":
		return fmt.Sprintf("atomic.StoreInt64(%s, int64(%s))", args[0], args[1]), nil
	case "atomic::add_i64":
		return fmt.Sprintf("kdAtomicAddI64(%s, int64(%s))", args[0], args[1]), nil
	case "atomic::sub_i64":
		return fmt.Sprintf("kdAtomicSubI64(%s, int64(%s))", args[0], args[1]), nil
	case "atomic::cas_i64":
		return fmt.Sprintf("atomic.CompareAndSwapInt64(%s, int64(%s), int64(%s))", args[0], args[1], args[2]), nil
	case "atomic::xchg_i64":
		return fmt.Sprintf("atomic.SwapInt64(%s, int64(%s))", args[0], args[1]), nil
	case "atomic::fence":
		return "kdAtomicFence()", nil
	case "cancel::token":
		return "kdCancelToken()", nil
	case "cancel::trigger":
		return fmt.Sprintf("kdCancelTrigger(uint64(%s))", args[0]), nil
	case "cancel::is_cancelled":
		return fmt.Sprintf("kdCancelIsCancelled(uint64(%s))", args[0]), nil
	case "mem::rss_bytes":
		return "kdMemRSSBytes()", nil
	case "disk::set_write_budget":
		return fmt.Sprintf("kdDiskSetWriteBudget(uint64(%s))", args[0]), nil
	case "disk::bytes_written":
		return "kdDiskBytesWrittenVal()", nil
	case "timeout", "time::timeout", "alt::timeout":
		return fmt.Sprintf("int64(%s)", args[0]), nil
	case "io::read_stdin":
		return fmt.Sprintf("kdIOReadStdin(%s)", args[0]), nil
	case "clock::mono", "clock::mono_ns":
		if x.Ty.Kind == ir.TypeResult {
			return fmt.Sprintf("%s{Val: kdClockMonoNs(), Err: 0}", fe.cg.goType(x.Ty)), nil
		}
		return "kdClockMonoNs()", nil
	case "clock::wall_ns":
		if x.Ty.Kind == ir.TypeResult {
			return fmt.Sprintf("%s{Val: kdClockWallNs(), Err: 0}", fe.cg.goType(x.Ty)), nil
		}
		return "kdClockWallNs()", nil
	case "rand::u64":
		return "kdRandU64()", nil
	case "str::eq", "str.eq":
		return fmt.Sprintf("((%s) == (%s))", args[0], args[1]), nil
	case "str::starts_with", "str.starts_with":
		return fmt.Sprintf("strings.HasPrefix(%s, %s)", args[0], args[1]), nil
	case "str::contains", "str.contains":
		return fmt.Sprintf("strings.Contains(%s, %s)", args[0], args[1]), nil
	case "str::index_of", "str.index_of":
		return fmt.Sprintf("int64(strings.Index(%s, %s))", args[0], args[1]), nil
	case "str::len", "str.len":
		return fmt.Sprintf("uint64(len(%s))", args[0]), nil
	case "str::from_bytes":
		return fmt.Sprintf("string(%s)", fe.coerce(ir.TySliceU8, x.Args[0], args[0])), nil
	case "str::as_bytes", "str.as_bytes":
		return fmt.Sprintf("[]uint8(%s)", args[0]), nil
	case "str::slice", "str.slice":
		return fmt.Sprintf("kdStrSlice(%s, uint64(%s), uint64(%s))", args[0], args[1], args[2]), nil
	case "str::split_line", "str.split_line":
		return fmt.Sprintf("kdStrSplitLine(%s, uint64(%s))", args[0], args[1]), nil
	case "str::parse_i64", "str.parse_i64":
		ot := fe.cg.goType(x.Ty)
		if x.Ty.Kind != ir.TypeOptional {
			ot = fe.cg.optTypeName(ir.TyI64)
		}
		tv, tok := fe.cg.nextTmp(), fe.cg.nextTmp()
		fe.indent(depth)
		fmt.Fprintf(fe.b, "%s, %s := kdStrParseI64(%s)\n", tv, tok, args[0])
		return fmt.Sprintf("%s{HasVal: %s, Val: %s}", ot, tok, tv), nil
	case "arena::alloc", "Arena.alloc", "&mut Arena.alloc", "Arena.buf", "&mut Arena.buf":
		align := "16"
		if len(args) >= 3 {
			align = fmt.Sprintf("uint64(%s)", args[2])
		}
		return fmt.Sprintf("kdArenaAlloc(%s, uint64(%s), %s)", args[0], args[1], align), nil
	case "arena::alloc_zeroed", "Arena.alloc_zeroed", "&mut Arena.alloc_zeroed":
		align := "16"
		if len(args) >= 3 {
			align = fmt.Sprintf("uint64(%s)", args[2])
		}
		return fmt.Sprintf("kdArenaAllocZeroed(%s, uint64(%s), %s)", args[0], args[1], align), nil
	case "arena::alloc_bytes", "Arena.alloc_bytes", "&mut Arena.alloc_bytes":
		return fmt.Sprintf("kdArenaAlloc(%s, uint64(%s), 1)", args[0], args[1]), nil
	case "arena::remaining", "Arena.remaining", "&mut Arena.remaining":
		return fmt.Sprintf("kdArenaRemaining(%s)", args[0]), nil
	case "arena::reset", "Arena.reset", "&mut Arena.reset":
		return fmt.Sprintf("kdArenaReset(%s)", args[0]), nil
	case "money_mul_bps", "money::mul_bps", "Money.mul_bps":
		return fmt.Sprintf("kdMoneyMulBps(int64(%s), int64(%s))", args[0], args[1]), nil
	case "opt::is_some", "is_some":
		return fmt.Sprintf("(%s).HasVal", args[0]), nil
	case "opt::is_none", "is_none":
		return fmt.Sprintf("(!(%s).HasVal)", args[0]), nil
	case "some":
		if x.Ty.Kind == ir.TypeOptional {
			return fmt.Sprintf("%s{HasVal: true, Val: %s}", fe.cg.goType(x.Ty), args[0]), nil
		}
		return args[0], nil
	case "none", "opt::none":
		return fe.cg.zeroVal(x.Ty), nil
	case "assert":
		fe.indent(depth)
		fmt.Fprintf(fe.b, "if !(%s) { panic(\"kuda assertion failed\") }\n", args[0])
		return "", nil
	case "panic", "trap":
		return "panic(\"kuda trap\")", nil
	case "p9::open", "plan9::open":
		mode := "0"
		if len(args) >= 2 {
			mode = fmt.Sprintf("uint64(%s)", args[1])
		}
		call := fmt.Sprintf("kdP9Open(%s, %s)", args[0], mode)
		if x.Ty.Kind == ir.TypeResult {
			return fmt.Sprintf("%s{Val: %s, Err: 0}", fe.cg.goType(x.Ty), call), nil
		}
		return call, nil
	case "p9::walk", "plan9::walk":
		call := fmt.Sprintf("kdP9Walk(uint32(%s), %s)", args[0], args[1])
		if x.Ty.Kind == ir.TypeResult {
			tmp := fe.cg.nextTmp()
			fe.indent(depth)
			fmt.Fprintf(fe.b, "%s := %s\n", tmp, call)
			fe.indent(depth)
			errV := fe.cg.nextTmp()
			fmt.Fprintf(fe.b, "var %s int32\n", errV)
			fe.indent(depth)
			fmt.Fprintf(fe.b, "if %s == 0xffffffff { %s = 2 }\n", tmp, errV)
			return fmt.Sprintf("%s{Val: %s, Err: %s}", fe.cg.goType(x.Ty), tmp, errV), nil
		}
		return call, nil
	case "p9::read", "plan9::read":
		buf := args[1]
		bt := x.Args[1].Type()
		if bt.Kind == ir.TypeArray {
			buf = buf + "[:]"
		}
		if len(args) >= 3 {
			buf = fmt.Sprintf("%s[:%s]", buf, args[2])
		}
		call := fmt.Sprintf("kdP9Read(uint32(%s), %s)", args[0], buf)
		if x.Ty.Kind == ir.TypeResult {
			return fe.wrapI64Result(call, x.Ty, 13, depth), nil
		}
		return call, nil
	case "p9::write", "plan9::write":
		buf := fe.coerce(ir.TySliceU8, x.Args[1], args[1])
		if len(args) >= 3 {
			buf = fmt.Sprintf("%s[:%s]", buf, args[2])
		}
		call := fmt.Sprintf("kdP9Write(uint32(%s), %s)", args[0], buf)
		if x.Ty.Kind == ir.TypeResult {
			return fe.wrapI64Result(call, x.Ty, 13, depth), nil
		}
		return call, nil
	case "p9::stat", "plan9::stat":
		call := fmt.Sprintf("kdP9Stat(uint32(%s))", args[0])
		if x.Ty.Kind == ir.TypeResult {
			return fe.wrapI64Result(call, x.Ty, 9, depth), nil
		}
		return call, nil
	case "p9::ctl", "plan9::ctl":
		call := fmt.Sprintf("kdP9Ctl(uint32(%s), %s)", args[0], args[1])
		if x.Ty.Kind == ir.TypeResult {
			return fe.wrapI64Result(call, x.Ty, 22, depth), nil
		}
		return call, nil
	case "p9::clunk", "plan9::clunk", "clunk":
		return fmt.Sprintf("kdP9Clunk(uint32(%s))", args[0]), nil
	case "memfs::new", "memfs::faulty":
		return `"memfs:/"`, nil
	case "memfs::reset":
		return "kdMemFSReset()", nil
	case "chan::close":
		return fmt.Sprintf("close(%s)", args[0]), nil
	case "abs_f32":
		return fmt.Sprintf("float32(math.Abs(float64(%s)))", args[0]), nil
	case "sqrt_f32":
		return fmt.Sprintf("float32(math.Sqrt(float64(%s)))", args[0]), nil
	case "min_f32":
		return fmt.Sprintf("float32(math.Min(float64(%s), float64(%s)))", args[0], args[1]), nil
	case "max_f32":
		return fmt.Sprintf("float32(math.Max(float64(%s), float64(%s)))", args[0], args[1]), nil
	case "dot_f32":
		return fmt.Sprintf("kdVec4fDot(%s, %s)", args[0], args[1]), nil
	case "wire::read_u16le":
		return fmt.Sprintf("binary.LittleEndian.Uint16(%s[:2])", args[0]), nil
	case "wire::read_u32le":
		return fmt.Sprintf("binary.LittleEndian.Uint32(%s[:4])", args[0]), nil
	case "wire::read_u64le":
		return fmt.Sprintf("binary.LittleEndian.Uint64(%s[:8])", args[0]), nil
	case "wire::read_i32le":
		return fmt.Sprintf("int32(binary.LittleEndian.Uint32(%s[:4]))", args[0]), nil
	case "wire::read_u16be":
		return fmt.Sprintf("binary.BigEndian.Uint16(%s[:2])", args[0]), nil
	case "wire::read_u32be":
		return fmt.Sprintf("binary.BigEndian.Uint32(%s[:4])", args[0]), nil
	case "wire::read_u64be":
		return fmt.Sprintf("binary.BigEndian.Uint64(%s[:8])", args[0]), nil
	}

	if len(args) >= 1 && x.Args[0].Type().Kind == ir.TypeOptional {
		switch {
		case strings.HasSuffix(x.FuncName, ".is_some"):
			return fmt.Sprintf("(%s).HasVal", args[0]), nil
		case strings.HasSuffix(x.FuncName, ".is_none"):
			return fmt.Sprintf("(!(%s).HasVal)", args[0]), nil
		}
	}
	if len(args) >= 1 && x.Args[0].Type().Kind == ir.TypeChan && strings.HasSuffix(x.FuncName, ".close") {
		return fmt.Sprintf("close(%s)", args[0]), nil
	}

	if fn, ok := fe.cg.funcs[x.FuncName]; ok {
		for i := 0; i < len(args) && i < len(fn.Params); i++ {
			args[i] = fe.coerce(fn.Params[i].Type, x.Args[i], args[i])
		}
		return fmt.Sprintf("kdFn_%s(%s)", sanitizeIdent(fn.Name), strings.Join(args, ", ")), nil
	}
	if expr, ok := fe.cg.emitScalarMath(x, args); ok {
		return expr, nil
	}

	return fe.cg.zeroVal(x.Ty), nil
}

func (fe *fnEmit) wrapI64Result(call string, rt ir.Type, errCode int32, depth int) string {
	tmp := fe.cg.nextTmp()
	errV := fe.cg.nextTmp()
	fe.indent(depth)
	fmt.Fprintf(fe.b, "%s := %s\n", tmp, call)
	fe.indent(depth)
	fmt.Fprintf(fe.b, "var %s int32\n", errV)
	fe.indent(depth)
	fmt.Fprintf(fe.b, "if %s < 0 { %s = %d }\n", tmp, errV, errCode)
	valCast := tmp
	if rt.Elem != nil && rt.Elem.Kind != ir.TypeI64 && rt.Elem.Kind != ir.TypeVoid {
		valCast = fmt.Sprintf("%s(%s)", fe.cg.goType(*rt.Elem), tmp)
	}
	return fmt.Sprintf("%s{Val: %s, Err: %s}", fe.cg.goType(rt), valCast, errV)
}

func (fe *fnEmit) effType(e ir.Expr) ir.Type {
	if e == nil {
		return ir.TyInvalid
	}
	if fg, ok := e.(*ir.FieldGet); ok {
		bt := fe.effType(fg.Base)
		if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil {
			bt = *bt.Elem
		}
		if bt.Kind == ir.TypeResult {
			if fg.Field == "err" {
				if bt.ErrType != nil {
					return *bt.ErrType
				}
				return ir.TyI32
			}
			if fg.Field == "val" && bt.Elem != nil {
				return *bt.Elem
			}
		}
	}
	return e.Type()
}

func (fe *fnEmit) fieldType(baseTy ir.Type, name string) ir.Type {
	bt := baseTy
	if (bt.Kind == ir.TypeRef || bt.Kind == ir.TypePtr) && bt.Elem != nil {
		bt = *bt.Elem
	}
	if bt.Kind == ir.TypeStruct {
		if sd, ok := fe.cg.structs[bt.Name]; ok {
			if fl, ok := sd.ByName[name]; ok {
				return fl.Type
			}
		}
	}
	return ir.TyInvalid
}

func (cg *codegen) zeroVal(t ir.Type) string {
	switch t.Kind {
	case ir.TypeVoid:
		return ""
	case ir.TypeBool:
		return "false"
	case ir.TypeStr:
		return `""`
	case ir.TypeSlice, ir.TypeChan, ir.TypePtr, ir.TypeRef, ir.TypeArena, ir.TypeAny:
		return "nil"
	case ir.TypeOptional, ir.TypeResult, ir.TypeStruct, ir.TypeArray, ir.TypeTuple, ir.TypeGrant, ir.TypeVec4f, ir.TypeVec4i, ir.TypeVec16u8, ir.TypeMat4f:
		return cg.goType(t) + "{}"
	case ir.TypeEnum:
		if ed, ok := cg.enums[t.Name]; ok && ed.HasPayload {
			return cg.goType(t) + "{}"
		}
		return "0"
	default:
		return "0"
	}
}

func containsTryExpr(e ir.Expr) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *ir.TryExpr:
		return true
	case *ir.Unary:
		return containsTryExpr(x.Operand)
	case *ir.Binary:
		return containsTryExpr(x.Left) || containsTryExpr(x.Right)
	case *ir.Cast:
		return containsTryExpr(x.Src)
	case *ir.Call:
		for _, a := range x.Args {
			if containsTryExpr(a) {
				return true
			}
		}
	}
	return false
}

func isVoidCall(e ir.Expr) bool {
	c, ok := e.(*ir.Call)
	if !ok {
		return false
	}
	switch c.FuncName {
	case "println", "print", "eprintln", "eprint",
		"fmt::println", "fmt::print", "fmt::eprintln", "fmt::eprint",
		"log::debug", "log::info", "log::warn", "log::error", "io::println",
		"os::exit", "assert", "panic", "trap",
		"atomic::store_i64", "atomic::fence", "cancel::trigger",
		"fs::munmap", "disk::set_write_budget",
		"p9::clunk", "plan9::clunk", "clunk", "memfs::reset",
		"arena::reset", "Arena.reset", "&mut Arena.reset", "chan::close":
		return true
	}
	return strings.HasSuffix(c.FuncName, ".close")
}

func isShiftOp(op string) bool {
	return op == "<<" || op == ">>"
}

func vecLaneIndex(field string) int {
	switch field {
	case "x", "r":
		return 0
	case "y", "g":
		return 1
	case "z", "b":
		return 2
	case "w", "a":
		return 3
	default:
		return 0
	}
}

func joinCommaArgs(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return ", " + strings.Join(args, ", ")
}

func byteSliceLit(data []byte) string {
	if len(data) == 0 {
		return "[]uint8{}"
	}
	parts := make([]string, len(data))
	for i, b := range data {
		parts[i] = strconv.Itoa(int(b))
	}
	return "[]uint8{" + strings.Join(parts, ", ") + "}"
}

func sanitizeIdent(s string) string {
	if s == "" {
		return "anon"
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func (cg *codegen) emitDiskReserveSnippet() string {
	if !cg.feat.diskBudget {
		return ""
	}
	return "\tif !kdDiskReserveWrite(uint64(len(data))) {\n\t\treturn 0, 28\n\t}\n"
}

func (cg *codegen) emitDiskReleaseSnippet() string {
	if !cg.feat.diskBudget {
		return ""
	}
	return "\t\tkdDiskReleaseWrite(uint64(len(data)-n))\n"
}

func (cg *codegen) emitDiskReleaseAllSnippet() string {
	if !cg.feat.diskBudget {
		return ""
	}
	return "\t\t\tkdDiskReleaseWrite(uint64(len(data)))\n"
}

func timeoutArmDurExpr(arm ir.AltArm) (ir.Expr, bool) {
	if c, ok := arm.Channel.(*ir.Call); ok &&
		(c.FuncName == "timeout" || c.FuncName == "time::timeout" || c.FuncName == "alt::timeout") &&
		len(c.Args) == 1 {
		return c.Args[0], true
	}
	if arm.Channel == nil && !arm.IsDefault {
		if c, ok := arm.SendVal.(*ir.Call); ok &&
			(c.FuncName == "timeout" || c.FuncName == "time::timeout" || c.FuncName == "alt::timeout") &&
			len(c.Args) == 1 {
			return c.Args[0], true
		}
	}
	return nil, false
}

func fieldIdent(name string) string {
	return "F_" + sanitizeIdent(name)
}
