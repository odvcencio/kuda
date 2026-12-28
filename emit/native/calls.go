package native

import (
	"strings"

	"github.com/odvcencio/kuda/internal/mathcall"
	"github.com/odvcencio/kuda/ir"
)

func (g *compiler) invoke(x *ir.Call, out int) {
	args := x.Args
	fn := g.functions[x.FuncName]
	if fn == nil && !x.IsExtern && g.target.OS == "linux" && linuxCalls[x.FuncName] != "" {
		if !strings.HasPrefix(x.FuncName, "cancel::") {
			g.service = x.FuncName
		}
		fn = g.linux().functions[linuxCalls[x.FuncName]]
	}
	if fn != nil && !x.IsExtern {
		if len(args) != len(fn.fn.Params) || !x.Ty.Equal(fn.fn.Ret) {
			g.fail("inconsistent call to %s", x.FuncName)
		}
		p := g.reserve(fn.block.size, 16)
		for i, arg := range args {
			g.assign(arg, p+fn.block.params[i], fn.fn.Params[i].Type)
		}
		g.lea(a, fp, p)
		g.call(&fn.entry)
		if fn.block.regResult {
			if out != 0 {
				g.store(a, fp, out, g.width(x.Ty))
			}
		} else {
			g.transfer(out, p, g.size(x.Ty))
		}
		return
	}
	if x.IsExtern && g.private {
		g.linuxIntrinsic(x, out)
		return
	}
	if x.IsExtern {
		g.fail("external call %s requires a foreign ABI", x.FuncName)
	}
	require := func(n int) {
		if len(args) != n {
			g.fail("%s needs %d arguments", x.FuncName, n)
		}
	}
	switch x.FuncName {
	case "print", "fmt::print", "println", "fmt::println", "io::println":
		g.print(1, strings.HasSuffix(x.FuncName, "ln"), args)
	case "eprint", "fmt::eprint", "eprintln", "fmt::eprintln", "io::eprintln":
		g.print(2, strings.HasSuffix(x.FuncName, "ln"), args)
	case "atomic::fence", "atomic::load_i64", "atomic::store_i64", "atomic::add_i64", "atomic::sub_i64", "atomic::cas_i64", "atomic::xchg_i64":
		g.atomicCall(x, out)
	case "assert":
		require(1)
		g.value(args[0])
		g.test(a)
		g.branch(equal, &g.trap)
	case "panic", "trap":
		g.jump(&g.trap)
	case "str::as_bytes", "str::from_bytes", "[]mut u8.as_bytes", "[]u8.as_bytes":
		require(1)
		g.put(args[0], out)
	case "str::eq", "str::starts_with", "str::contains", "str::index_of":
		require(2)
		g.searchString(x, out)
	case "str::len":
		require(1)
		_, n, _ := g.bounds(args[0])
		g.reload(a, n)
		g.store(a, fp, out, g.width(x.Ty))
	case "str::split_line", "str::slice":
		if x.FuncName == "str::split_line" {
			require(2)
		} else {
			require(3)
		}
		g.stringView(args, out)
	case "str::parse_i64":
		require(1)
		g.parseI64(x, out)
	case "arena::alloc", "Arena.alloc", "&mut Arena.alloc", "Arena.buf", "&mut Arena.buf",
		"arena::alloc_zeroed", "Arena.alloc_zeroed", "&mut Arena.alloc_zeroed",
		"arena::alloc_bytes", "Arena.alloc_bytes", "&mut Arena.alloc_bytes":
		g.allocate(x, out)
	case "arena::remaining", "Arena.remaining", "&mut Arena.remaining":
		require(1)
		g.place(args[0])
		g.load(b, a, 8, 8, false)
		g.load(a, a, 16, 8, false)
		g.sub(a, b)
		g.store(a, fp, out, g.width(x.Ty))
	case "os::env":
		if g.target.OS != "linux" {
			g.fail("unsupported call %q", x.FuncName)
		}
		require(1)
		g.environment(x, out)
	case "clock::mono_ns", "clock::wall_ns":
		if g.target.OS != "linux" {
			g.fail("unsupported call %q", x.FuncName)
		}
		require(0)
		g.service = x.FuncName
		if x.FuncName == "clock::mono_ns" {
			g.clockNS(1)
		} else {
			g.clockNS(0)
		}
		g.store(a, fp, out, 8)
	case "os::argc":
		require(0)
		g.argument(nil, out)
	case "os::argv":
		require(1)
		g.argument(args[0], out)
	case "os::exit":
		require(1)
		g.value(args[0])
		g.exit()
	case "fs::open_rw", "fs::open_append", "fs::open_ro":
		if x.FuncName != "fs::open_ro" && g.target.OS != "linux" {
			g.fail("unsupported call %q", x.FuncName)
		}
		require(1)
		g.fileCall = x.FuncName
		g.openDescriptor(x, out)
	case "fs::close", "fs::fsize", "fs::pread":
		if x.FuncName == "fs::pread" {
			require(3)
		} else {
			require(1)
		}
		g.fileCall = x.FuncName
		g.descriptor(x, out)
	case "fs::pwrite", "fs::append", "fs::truncate", "fs::fsync", "fs::mkdir_all", "fs::sync_dir", "fs::rename":
		if g.target.OS != "linux" {
			g.fail("unsupported call %q", x.FuncName)
		}
		g.fileCall = x.FuncName
		switch x.FuncName {
		case "fs::pwrite":
			require(3)
			g.writeDescriptor(x, out)
		case "fs::append":
			require(2)
			g.writeDescriptor(x, out)
		case "fs::truncate", "fs::rename":
			require(2)
			g.durableOp(x, out)
		default:
			require(1)
			g.durableOp(x, out)
		}
	case "fs::exists":
		require(1)
		g.fileCall = x.FuncName
		g.exists(g.tempValue(args[0]), out)
	case "fs::read_file", "fs::write_file", "fs::create_executable":
		require(2)
		g.fileCall = x.FuncName
		g.wholeFile(x, out)
	case "disk::set_write_budget":
		require(1)
		value := g.tempValue(args[0])
		g.writeLock(true)
		g.scalar(fp, value, args[0].Type())
		g.address(b, g.diskState())
		g.store(a, b, 0, 8)
		g.writeLock(false)
	case "disk::bytes_written":
		require(0)
		g.writeLock(true)
		g.address(b, g.diskState())
		g.load(a, b, 8, 8, false)
		g.store(a, fp, out, 8)
		g.writeLock(false)
	case "io::write_stdout":
		g.didIO = true
		switch len(args) {
		case 1:
			p := g.tempValue(args[0])
			g.reload(b, p)
			g.reload(c, p+8)
		case 2:
			g.value(args[0])
			p := g.save(a)
			g.value(args[1])
			g.mov(c, a)
			g.reload(b, p)
		default:
			g.fail("invalid write_stdout arguments")
		}
		g.call(&g.writes[0])
	case "io::read_stdin":
		require(1)
		g.didIO = true
		g.readStdin(args[0], out)
	case "is_some", "opt::is_some", "is_none", "opt::is_none", "unwrap_or", "opt::unwrap_or", "some", "none", "opt::none":
		g.optional(x, out)
	default:
		if g.intrinsic(x, out) {
			return
		}
		g.fail("unsupported call %q", x.FuncName)
	}
}

func (g *compiler) intrinsic(x *ir.Call, out int) bool {
	op := mathcall.Builtin(x)
	if x.NumericOp != "" {
		op = x.NumericOp
	}
	switch op {
	case "sqrt", "abs":
		g.value(x.Args[0])
		if !x.Ty.IsFloat() {
			return false
		}
		g.floatUnary(op, x.Ty)
	case "min", "max":
		if !x.Ty.IsInteger() {
			return false
		}
		g.operands(x.Args[0], x.Args[1])
		cc, _ := compare("<=", x.Ty.IsSigned())
		if op == "max" {
			cc, _ = compare(">=", x.Ty.IsSigned())
		}
		end := new(label)
		g.cmp(a, b)
		g.branch(cc, end)
		g.mov(a, b)
		g.mark(end)
	case "f32_bits", "f64_bits", "f32_from_bits", "f64_from_bits":
		g.value(x.Args[0])
	default:
		return false
	}
	g.store(a, fp, out, g.width(x.Ty))
	return true
}

func (g *compiler) optionalLayout(t ir.Type) (off, width int) {
	if t.Elem == nil || t.Kind != ir.TypeOptional {
		g.fail("expected an optional, got %s", t)
	}
	switch t.Elem.Kind {
	case ir.TypeFid, ir.TypeIdx:
		return 0, 4
	case ir.TypePtr, ir.TypeRef, ir.TypeSlice:
		return 0, 8
	default:
		_, align := g.alignSize(*t.Elem)
		return round(1, align), 1
	}
}

// Fid and Idx use all-ones as the absent value. Pointer-like options
// use a null address, and the remaining layouts have a leading bool.
func nicheID(t ir.Type) bool {
	return t.Kind == ir.TypeOptional && t.Elem != nil && (t.Elem.Kind == ir.TypeFid || t.Elem.Kind == ir.TypeIdx)
}
func (g *compiler) zero(out int, t ir.Type) {
	if nicheID(t) {
		g.imm(a, 0xffffffff)
		g.store(a, fp, out, 4)
		return
	}
	g.clear(out, g.size(t))
}
func (g *compiler) present(x ir.Expr) int {
	_, width := g.optionalLayout(x.Type())
	p := g.tempValue(x)
	g.load(a, fp, p, width, false)
	if nicheID(x.Type()) {
		g.imm(b, 0xffffffff)
		g.cmp(a, b)
	} else {
		g.test(a)
	}
	return p
}
func (g *compiler) optional(x *ir.Call, out int) {
	name := strings.TrimPrefix(x.FuncName, "opt::")
	if name == "none" {
		g.zero(out, x.Ty)
		return
	}
	if len(x.Args) == 0 {
		g.fail("missing argument to %s", name)
	}
	if name == "some" {
		off, _ := g.optionalLayout(x.Ty)
		if off != 0 {
			g.clear(out, g.size(x.Ty))
			g.imm(a, 1)
			g.store(a, fp, out, 1)
		}
		g.assign(x.Args[0], out+off, *x.Ty.Elem)
		return
	}
	off, _ := g.optionalLayout(x.Args[0].Type())
	p := g.present(x.Args[0])
	switch name {
	case "is_some":
		g.flag(notEqual)
		g.store(a, fp, out, 1)
	case "is_none":
		g.flag(equal)
		g.store(a, fp, out, 1)
	case "unwrap_or":
		if len(x.Args) != 2 {
			g.fail("missing default for optional")
		}
		none, done := new(label), new(label)
		g.branch(equal, none)
		g.transfer(out, p+off, g.size(x.Ty))
		g.jump(done)
		g.mark(none)
		g.assign(x.Args[1], out, x.Ty)
		g.mark(done)
	}
}

func (g *compiler) arenaHeader(x ir.Expr) int {
	if t := g.place(x); t.Kind != ir.TypeArena {
		g.fail("expected an arena, got %s", t)
	}
	return g.save(a)
}

func (g *compiler) allocate(x *ir.Call, out int) {
	if len(x.Args) < 2 || len(x.Args) > 3 {
		g.fail("invalid arena allocation arguments")
	}
	arena := g.arenaHeader(x.Args[0])
	g.value(x.Args[1])
	n := g.save(a)
	if len(x.Args) == 3 {
		g.value(x.Args[2])
		g.mov(b, a)
	} else {
		g.imm(b, 16)
	}
	aligned, hasAlign, fail, done := new(label), new(label), new(label), new(label)
	g.test(b)
	g.branch(notEqual, hasAlign)
	g.imm(b, 16)
	g.mark(hasAlign)
	g.reload(d, arena)
	g.load(a, d, 8, 8, false)
	g.mov(e, a)
	g.divmod(false)
	g.test(c)
	g.branch(equal, aligned)
	g.sub(b, c)
	g.add(e, b)
	g.cmp(e, b)
	g.branch(below, fail)
	g.mark(aligned)
	g.load(a, d, 16, 8, false)
	g.cmp(e, a)
	g.branch(above, fail)
	g.sub(a, e)
	g.reload(b, n)
	g.cmp(b, a)
	g.branch(above, fail)
	g.mov(c, e)
	g.add(c, b)
	g.store(c, d, 8, 8)
	g.load(a, d, 0, 8, false)
	g.add(a, e)
	g.store(a, fp, out, 8)
	if x.Ty.Kind == ir.TypeSlice {
		g.store(b, fp, out+8, 8)
	}
	if strings.HasSuffix(x.FuncName, "alloc_zeroed") {
		g.mov(dst, a)
		g.mov(c, b)
		g.forward(true)
	}
	g.jump(done)
	g.mark(fail)
	g.clear(out, g.size(x.Ty))
	g.mark(done)
}

func (g *compiler) readStdin(arg ir.Expr, out int) {
	arena := g.arenaHeader(arg)
	g.clear(out, 16)
	g.reload(d, arena)
	g.load(a, d, 8, 8, false)
	g.lea(a, a, 15)
	g.imm(b, ^uint64(15))
	g.bitwise("&")
	g.load(c, d, 16, 8, false)
	empty, loop, done := new(label), new(label), new(label)
	g.cmp(a, c)
	g.branch(aboveEq, empty)
	aligned := g.save(a)
	g.sub(c, a)
	room := g.save(c)
	g.load(b, d, 0, 8, false)
	g.add(b, a)
	g.store(b, fp, out, 8)
	g.mark(loop)
	g.reload(a, out+8)
	g.reload(c, room)
	g.cmp(a, c)
	g.branch(aboveEq, done)
	g.sub(c, a)
	g.reload(b, out)
	g.add(b, a)
	g.io(true, 0)
	g.test(a)
	g.branch(lessEq, done)
	g.reload(b, out+8)
	g.add(a, b)
	g.store(a, fp, out+8, 8)
	g.jump(loop)
	g.mark(done)
	g.reload(a, out+8)
	g.reload(b, aligned)
	g.add(a, b)
	g.reload(d, arena)
	g.store(a, d, 8, 8)
	g.mark(empty)
}
