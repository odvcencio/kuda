package native

import "github.com/odvcencio/kuda/ir"

// Unix descriptors fit the language's i32 ABI. Windows HANDLEs do not have
// that type. Keep full-width handles in a lazily emitted, single-worker
// table. Reserve 0..2 for the process streams. Only live table entries can
// reach ReadFile, GetFileSizeEx or CloseHandle.
const windowsFiles = 1024

func (g *compiler) windowsFiles() *label {
	if g.descriptors == nil {
		g.descriptors = g.data(windowsFiles*8, 8)
	}
	return g.descriptors
}

// Keep the handle on success and return the slot number plus three in a.
func (g *compiler) registerFile(handle int, failed *label) {
	loop, found := new(label), new(label)
	g.address(d, g.windowsFiles())
	g.imm(a, 3)
	g.mark(loop)
	g.load(b, d, 0, 8, false)
	g.test(b)
	g.branch(equal, found)
	g.lea(a, a, 1)
	g.lea(d, d, 8)
	g.imm(b, windowsFiles+3)
	g.cmp(a, b)
	g.branch(below, loop)
	g.closeFile(handle)
	g.imm(a, 24) // EMFILE
	g.jump(failed)
	g.mark(found)
	g.reload(b, handle)
	g.store(b, d, 0, 8)
}

// Resolve an already evaluated descriptor. A close retires its table entry
// even when the OS reports an error. Never retry close on a recycled number.
func (g *compiler) fileHandle(fd int, closing bool, bad *label) int {
	if g.target.OS != "windows" {
		return fd
	}
	g.reload(a, fd)
	g.lea(a, a, -3)
	g.imm(b, windowsFiles)
	g.cmp(a, b)
	g.branch(aboveEq, bad)
	g.imm(b, 8)
	g.mul(a, b)
	g.address(d, g.windowsFiles())
	g.add(d, a)
	g.load(a, d, 0, 8, false)
	g.test(a)
	g.branch(equal, bad)
	if closing {
		g.imm(b, 0)
		g.store(b, d, 0, 8)
	}
	return g.save(a)
}

func (g *compiler) openDescriptor(x *ir.Call, out int) {
	path := g.tempValue(x.Args[0])
	g.clear(out, g.size(x.Ty))
	value := out + g.valueOffset(x.Ty)
	g.imm(a, ^uint64(0))
	g.store(a, fp, value, 4)
	invalid, failed, report, done, retry := new(label), new(label), new(label), new(label), new(label)
	name := g.filePath(path, invalid)
	g.mark(retry)
	if x.FuncName == "fs::open_ro" {
		fd := g.openFile(name, false, false, failed)
		if g.target.OS == "windows" {
			g.registerFile(fd, report)
		}
	} else {
		flags := uint64(0x42) // O_RDWR | O_CREAT, never truncate.
		if x.FuncName == "fs::open_append" {
			flags |= 0x400
		}
		g.linuxOpenAt(name, flags, 0600, failed)
	}
	g.store(a, fp, value, 4)
	g.jump(done)
	g.mark(failed)
	if g.target.OS == "windows" {
		g.winFileError()
	} else {
		g.imm(b, 4) // EINTR
		g.cmp(a, b)
		g.branch(equal, retry)
	}
	g.jump(report)
	g.mark(invalid)
	g.imm(a, 22)
	g.mark(report)
	g.store(a, fp, out, 4)
	g.mark(done)
}

func (g *compiler) descriptor(x *ir.Call, out int) {
	g.value(x.Args[0])
	g.extend(4, true)
	fd := g.save(a)
	done := new(label)
	if x.FuncName == "fs::close" {
		g.test(a)
		g.branch(less, done)
		g.closeFile(g.fileHandle(fd, true, done))
		g.mark(done)
		return
	}
	// Evaluate all arguments once and left to right, even for EBADF.
	read := x.FuncName == "fs::pread"
	var offset, buf int
	if read {
		g.value(x.Args[1])
		offset = g.save(a)
		buf = g.slot(ir.TySliceMutU8)
		g.assign(x.Args[2], buf, ir.TySliceMutU8)
	}
	g.clear(out, g.size(x.Ty))
	value := out + g.valueOffset(x.Ty)
	bad, invalid, failed, report := new(label), new(label), new(label), new(label)
	g.reload(a, fd)
	g.test(a)
	g.branch(less, bad)
	if read {
		g.reload(a, buf+8)
		g.test(a)
		g.branch(equal, done)
		g.reload(a, buf)
		g.test(a)
		g.branch(equal, invalid)
		g.reload(a, offset)
		g.test(a)
		g.branch(less, invalid)
	}
	handle := g.fileHandle(fd, false, bad)
	if read {
		g.readAt(handle, buf, offset, failed)
	} else {
		g.fileSize(handle, failed)
		ok := new(label)
		g.test(a)
		g.branch(greaterEq, ok)
		g.imm(a, 5) // EIO
		g.jump(report)
		g.mark(ok)
	}
	g.store(a, fp, value, 8)
	g.jump(done)
	g.mark(failed)
	if g.target.OS == "windows" {
		g.windows("GetLastError")
		g.extend(4, false)
		if read {
			g.imm(b, 38) // ERROR_HANDLE_EOF
			g.cmp(a, b)
			g.branch(equal, done)
		}
		g.translateFileError()
	}
	g.jump(report)
	g.mark(bad)
	g.imm(a, 9) // EBADF
	g.jump(report)
	g.mark(invalid)
	g.imm(a, 22) // EINVAL
	g.mark(report)
	g.store(a, fp, out, 4)
	g.mark(done)
}

// One positional transfer. A short read is observable to the caller.
// Do not implement this by seeking, which would race with other readers.
func (g *compiler) readAt(fd, buf, offset int, failed *label) {
	if g.target.OS == "windows" {
		// Synchronous handle, explicit 64-bit OVERLAPPED.Offset and
		// OffsetHigh. Keep the remaining fields and event handle zero.
		ov, count := g.reserve(32, 8), g.reserve(4, 4)
		g.clear(ov, 32)
		g.reload(a, offset)
		g.store(a, fp, ov+16, 8)
		g.reload(a, buf+8)
		g.imm(b, 1<<30)
		n := new(label)
		g.cmp(a, b)
		g.branch(belowEq, n)
		g.mov(a, b)
		g.mark(n)
		limit := g.save(a)
		g.windows("ReadFile", winLoad(fd), winLoad(buf), winLoad(limit), winPtr(count), winPtr(ov))
		g.checkedFileCall(failed)
		g.load(a, fp, count, 4, false)
		return
	}
	retry := new(label)
	g.mark(retry)
	g.reload(a, fd)
	g.reload(b, buf)
	g.reload(c, buf+8)
	if g.arm {
		g.reload(d, offset) // x3
	} else {
		g.reload(f, offset) // r10 (syscall overwrites rcx)
	}
	nr := 153
	if g.target.OS == "freebsd" {
		nr = 475
	}
	g.sys(nr, 17, 67)
	g.imm(b, ^uint64(3)) // -EINTR
	g.cmp(a, b)
	g.branch(equal, retry)
	g.checkedFileCall(failed)
}
