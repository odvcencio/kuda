package native

import "github.com/odvcencio/kuda/ir"

// The explicit budget and charged bytes are process-wide. The scoped
// ceiling travels with a fiber and lives in its worker while running.
func (g *compiler) diskState() *label {
	if g.disk == nil {
		g.disk = g.data(24, 8)
	}
	return g.disk
}

// Store the scoped limit plus one. Zero-initialized storage decodes to
// MaxUint64 and a zero-byte budget is distinct from an absent budget.
func (g *compiler) pushDiskLimit(limit uint64) int {
	g.scopedAddress(d)
	g.load(a, d, 16, 8, false)
	previous := g.save(a)
	g.lea(a, a, -1)
	g.imm(b, limit)
	g.cmp(a, b)
	keep := new(label)
	g.branch(belowEq, keep)
	g.lea(b, b, 1)
	g.store(b, d, 16, 8)
	g.mark(keep)
	return previous
}

// Validate the entire counted string before passing a terminated path to an
// OS API. Interior NULs must never change which file the caller requested.
func (g *compiler) filePath(path int, invalid *label) int {
	size := 4096
	windows := g.target.OS == "windows"
	if windows {
		size *= 2
	}
	buf := g.reserve(size, 16)
	g.reload(src, path)
	g.test(src)
	g.branch(equal, invalid)
	g.reload(c, path+8)
	g.test(c)
	g.branch(equal, invalid)
	g.imm(a, 4096)
	g.cmp(c, a)
	g.branch(aboveEq, invalid)
	g.lea(dst, fp, buf)
	next := new(label)
	g.mark(next)
	g.load(a, src, 0, 1, false)
	g.test(a)
	g.branch(equal, invalid)
	if !windows {
		g.store(a, dst, 0, 1)
		g.lea(dst, dst, 1)
	}
	g.lea(src, src, 1)
	g.lea(c, c, -1)
	g.test(c)
	g.branch(notEqual, next)
	if windows {
		// CP_UTF8, MB_ERR_INVALID_CHARS. Leave room for the UTF-16 NUL.
		g.windows("MultiByteToWideChar", winInt(65001), winInt(8), winLoad(path), winLoad(path+8), winPtr(buf), winInt(4095))
		g.extend(4, false)
		g.test(a)
		g.branch(equal, invalid)
		g.lea(dst, fp, buf)
		g.add(a, a)
		g.add(dst, a)
		g.imm(a, 0)
		g.store(a, dst, 0, 2)
	} else {
		g.imm(a, 0)
		g.store(a, dst, 0, 1)
	}
	return buf
}

func (g *compiler) exists(path, out int) {
	invalid, done := new(label), new(label)
	buf := g.filePath(path, invalid)
	switch {
	case g.target.OS == "windows":
		g.windows("GetFileAttributesW", winPtr(buf))
		g.extend(4, false)
		g.imm(b, 0xffffffff)
		g.cmp(a, b)
		g.flag(notEqual)
	case g.arm && g.target.OS == "linux":
		g.imm(a, ^uint64(99)) // AT_FDCWD
		g.lea(b, fp, buf)
		g.imm(c, 0)
		g.sys(0, 0, 48) // faccessat
		g.test(a)
		g.flag(equal)
	default:
		g.lea(a, fp, buf)
		g.imm(b, 0)
		g.sys(33, 21, 0) // access
		g.test(a)
		g.flag(equal)
	}
	g.jump(done)
	g.mark(invalid)
	g.imm(a, 0)
	g.mark(done)
	g.store(a, fp, out, 1)
}

// A failed call jumps to the supplied exit with a positive errno in a.
// Windows API failures use a common GetLastError translation per operation.
func (g *compiler) checkedFileCall(errExit *label) {
	if g.target.OS == "windows" {
		g.extend(4, false)
		g.test(a)
		g.branch(equal, errExit)
		return
	}
	ok := new(label)
	g.test(a)
	g.branch(greaterEq, ok)
	g.negate(a)
	g.jump(errExit)
	g.mark(ok)
}

func (g *compiler) openFile(buf int, write, executable bool, fail *label) int {
	if g.target.OS == "windows" {
		access, create := uint64(0x80000000), uint64(3) // GENERIC_READ, OPEN_EXISTING
		if write {
			access, create = 0x40000000, 2
			if executable {
				create = 1 // CREATE_NEW, including when the last component is a link
			}
		}
		g.windows("CreateFileW", winPtr(buf), winInt(access), winInt(7), winInt(0), winInt(create), winInt(0x80), winInt(0))
		g.imm(b, ^uint64(0))
		g.cmp(a, b)
		g.branch(equal, fail)
	} else {
		flags, mode := uint64(0), uint64(0644)
		if executable {
			// O_WRONLY | O_CREAT | O_EXCL. An existing destination is never
			// followed, chmodded or truncated.
			flags, mode = 0xa01, 0700
			if g.target.OS == "linux" {
				flags = 0xc1
			}
		} else if write {
			flags = 0x601 // O_WRONLY | O_CREAT | O_TRUNC
			if g.target.OS == "linux" {
				flags = 0x241
			}
		}
		if g.arm && g.target.OS == "linux" {
			g.imm(a, ^uint64(99))
			g.lea(b, fp, buf)
			g.imm(c, flags)
			g.imm(d, mode)
			g.sys(0, 0, 56) // openat
		} else {
			g.lea(a, fp, buf)
			g.imm(b, flags)
			g.imm(c, mode)
			g.sys(5, 2, 0)
		}
		g.checkedFileCall(fail)
	}
	return g.save(a)
}

func (g *compiler) closeFile(fd int) {
	if g.target.OS == "windows" {
		g.windows("CloseHandle", winLoad(fd))
	} else {
		g.reload(a, fd)
		g.sys(6, 3, 57)
	}
}

func (g *compiler) winFileError() {
	g.windows("GetLastError")
	g.extend(4, false)
	g.translateFileError()
}

func (g *compiler) translateFileError() {
	end := new(label)
	// File/path missing, access denied, invalid name, disk full and memory.
	for _, pair := range [][2]uint64{{2, 2}, {3, 2}, {5, 13}, {32, 13}, {6, 9}, {87, 22}, {123, 22}, {112, 28}, {8, 12}, {14, 12}} {
		next := new(label)
		g.imm(b, pair[0])
		g.cmp(a, b)
		g.branch(notEqual, next)
		g.imm(a, pair[1])
		g.jump(end)
		g.mark(next)
	}
	g.imm(a, 5) // EIO
	g.mark(end)
}

func (g *compiler) checkDiskLimit(n int, full *label) {
	g.address(d, g.diskState())
	g.load(a, d, 0, 8, false)
	if g.poolWorkers != nil {
		g.load(b, worker, diskCeiling, 8, false)
	} else {
		g.load(b, d, 16, 8, false)
	}
	g.lea(b, b, -1)
	// disk.set_write_budget(0B) disables only the explicit limit.
	g.test(a)
	scoped, check := new(label), new(label)
	g.branch(equal, scoped)
	g.cmp(a, b)
	g.branch(belowEq, check)
	g.mark(scoped)
	g.mov(a, b)
	g.mark(check)
	g.load(b, d, 8, 8, false)
	g.cmp(a, b)
	g.branch(below, full)
	g.sub(a, b)
	g.reload(b, n)
	g.cmp(a, b)
	g.branch(below, full)
}

// ioBuffer is a pair of frame slots. fileIO reads at most limit bytes and
// writes all bytes unless the platform reports an error.
type ioBuffer struct{ ptr, limit int }

func (g *compiler) fileIO(fd int, buf ioBuffer, done int, write bool, offset *int, fail, stalled *label) {
	retry, finish := new(label), new(label)
	g.mark(retry)
	g.reload(a, done)
	g.reload(c, buf.limit)
	g.cmp(a, c)
	g.branch(aboveEq, finish)
	g.sub(c, a)
	g.reload(b, buf.ptr)
	g.add(b, a)
	// Bound every transfer, including the DWORD-sized Windows API.
	enough := new(label)
	g.imm(a, 1<<30)
	g.cmp(c, a)
	g.branch(belowEq, enough)
	g.mov(c, a)
	g.mark(enough)
	if g.target.OS == "windows" {
		ptr, n := g.save(b), g.save(c)
		count := g.reserve(4, 4)
		api := "ReadFile"
		if write {
			api = "WriteFile"
		}
		g.windows(api, winLoad(fd), winLoad(ptr), winLoad(n), winPtr(count), winInt(0))
		g.checkedFileCall(fail)
		g.load(a, fp, count, 4, false)
	} else {
		if offset != nil {
			// A short positional write advances the buffer and file offset
			// together. The descriptor's current position stays unchanged.
			pos := g.linuxFourth()
			g.reload(pos, *offset)
			g.reload(a, done)
			g.add(pos, a)
			valid := new(label)
			g.test(pos)
			g.branch(greaterEq, valid)
			g.imm(a, 22)
			g.jump(fail)
			g.mark(valid)
		}
		g.reload(a, fd)
		if offset != nil {
			g.sys(0, 18, 68) // pwrite64
		} else if write {
			g.sys(4, 1, 64)
		} else {
			g.sys(3, 0, 63)
		}
		g.imm(b, ^uint64(3)) // -EINTR
		g.cmp(a, b)
		g.branch(equal, retry)
		g.checkedFileCall(fail)
	}
	g.test(a)
	if write {
		g.branch(equal, stalled)
	} else {
		g.branch(equal, finish)
	}
	g.reload(b, done)
	g.add(a, b)
	g.store(a, fp, done, 8)
	g.jump(retry)
	g.mark(finish)
}

// statLayout describes fstat(2) on the supported 64-bit process ABIs.
// The scratch buffer holds the whole stat, including unused trailing fields.
func (g *compiler) statLayout() (syscall, mode, size int) {
	switch g.target.OS {
	case "darwin":
		return 339, 4, 96 // fstat64
	case "freebsd":
		return 551, 24, 112
	default:
		if g.arm {
			return 80, 16, 48
		}
		return 5, 24, 48
	}
}

// fileSize leaves st_size in a and returns the frame offset of st_mode
// on Unix. Windows has no mode field.
func (g *compiler) fileSize(fd int, failed *label) int {
	if g.target.OS == "windows" {
		size := g.reserve(8, 8)
		g.windows("GetFileSizeEx", winLoad(fd), winPtr(size))
		g.checkedFileCall(failed)
		g.reload(a, size)
		return 0
	}
	stat := g.reserve(256, 16)
	nr, mode, size := g.statLayout()
	g.reload(a, fd)
	g.lea(b, fp, stat)
	g.sys(nr, nr, nr)
	g.checkedFileCall(failed)
	g.load(a, fp, stat+size, 8, true)
	return stat + mode
}

// readBuffer reserves a 16-byte aligned region in the caller's arena. A
// regular empty file succeeds without consuming storage. Devices and pipes
// with no advertised size use just the remaining capacity.
func (g *compiler) readBuffer(fd, arena int, failed, nomem, invalid *label) (buf ioBuffer, start int) {
	buf = ioBuffer{g.reserve(8, 8), g.reserve(8, 8)}
	start = g.reserve(8, 8)
	reserve, ready := new(label), new(label)
	mode := g.fileSize(fd, failed)
	g.store(a, fp, buf.limit, 8)
	g.test(a)
	g.branch(less, invalid)
	g.branch(notEqual, reserve)
	if g.target.OS != "windows" {
		g.load(a, fp, mode, 2, false)
		g.imm(b, 0xf000)
		g.bitwise("&")
		g.imm(b, 0x8000) // S_IFREG
		g.cmp(a, b)
		g.branch(notEqual, reserve)
	}
	g.reload(d, arena)
	g.load(a, d, 8, 8, false)
	g.store(a, fp, start, 8)
	g.load(b, d, 0, 8, false)
	g.add(b, a)
	g.store(b, fp, buf.ptr, 8)
	g.jump(ready)

	g.mark(reserve)
	g.reload(d, arena)
	g.load(a, d, 8, 8, false)
	g.lea(a, a, 15)
	g.imm(b, ^uint64(15))
	g.bitwise("&")
	g.load(c, d, 16, 8, false)
	g.cmp(a, c)
	g.branch(aboveEq, nomem)
	g.store(a, fp, start, 8)
	g.sub(c, a)
	g.load(b, d, 0, 8, false)
	g.add(b, a)
	g.store(b, fp, buf.ptr, 8)
	g.reload(a, buf.limit)
	g.cmp(a, c)
	g.branch(above, nomem)
	g.test(a)
	g.branch(notEqual, ready)
	g.store(c, fp, buf.limit, 8)
	g.mark(ready)
	return
}

func (g *compiler) wholeFile(x *ir.Call, out int) {
	executable := x.FuncName == "fs::create_executable"
	write := x.FuncName == "fs::write_file" || executable
	var path, arena int
	var buf ioBuffer
	if write {
		path = g.tempValue(x.Args[0])
		s := g.slot(ir.TySliceU8)
		g.assign(x.Args[1], s, ir.TySliceU8)
		buf = ioBuffer{s, s + 8}
	} else {
		arena = g.arenaHeader(x.Args[0])
		path = g.tempValue(x.Args[1])
	}
	g.clear(out, g.size(x.Ty))
	value := out + g.valueOffset(x.Ty)
	invalid, full, openFailed, done := new(label), new(label), new(label), new(label)
	badSize, failed, noMem, stalled, saveErr, closeFD := new(label), new(label), new(label), new(label), new(label), new(label)
	if write {
		g.writeLock(true)
	}
	name := g.filePath(path, invalid)
	if write {
		g.checkDiskLimit(buf.limit, full)
	}
	fd := g.openFile(name, write, executable, openFailed)
	var start int
	if !write {
		buf, start = g.readBuffer(fd, arena, failed, noMem, badSize)
	}
	count := value
	if !write {
		count += 8
	}
	g.fileIO(fd, buf, count, write, nil, failed, stalled)
	if !write {
		g.reload(a, buf.ptr)
		g.store(a, fp, value, 8)
		g.reload(a, start)
		g.reload(b, count)
		g.add(a, b)
		g.reload(d, arena)
		g.store(a, d, 8, 8)
	}
	g.jump(closeFD)

	if write {
		g.mark(stalled)
		g.imm(a, 5)
		g.jump(saveErr)
	} else {
		g.mark(noMem)
		g.imm(a, 12)
		g.jump(saveErr)
		g.mark(badSize)
		g.imm(a, 22)
		g.jump(saveErr)
	}
	g.mark(failed)
	if g.target.OS == "windows" {
		g.winFileError()
	}
	g.mark(saveErr)
	g.store(a, fp, out, 4)
	if !write {
		g.clear(value, 16)
	}
	g.mark(closeFD)
	if write {
		g.chargeDiskWrite(count)
	}
	g.closeFile(fd)
	if write {
		// close can report a deferred write error. Keep the first error
		// if the transfer already failed, and never retry a closed handle.
		g.load(b, fp, out, 4, false)
		g.test(b)
		g.branch(notEqual, done)
		g.checkedFileCall(openFailed)
	}
	g.jump(done)

	g.mark(openFailed)
	if g.target.OS == "windows" {
		g.winFileError()
	}
	g.store(a, fp, out, 4)
	g.jump(done)
	if write {
		g.mark(full)
		g.imm(a, 28)
		g.store(a, fp, out, 4)
		g.jump(done)
	}
	g.mark(invalid)
	g.imm(a, 22)
	g.store(a, fp, out, 4)
	g.mark(done)
	if write {
		g.writeLock(false)
	}
}
