package native

import "github.com/odvcencio/kuda/ir"

// Linux direct backend. Use the same descriptor ABI and disk accounting
// as whole-file I/O. The caller rejects these operations on other kernels.
const linuxCwd = ^uint64(99) // AT_FDCWD

func (g *compiler) linuxFourth() reg {
	if g.arm {
		return d
	}
	return f
}

// The fourth syscall argument lives in x3 or r10, not rcx. Reload every
// argument when an interrupted call is retried.
func (g *compiler) linuxRetry(emit func(), failed *label) {
	retry := new(label)
	g.mark(retry)
	emit()
	g.imm(b, ^uint64(3)) // -EINTR
	g.cmp(a, b)
	g.branch(equal, retry)
	g.checkedFileCall(failed)
}

func (g *compiler) linuxOpenAt(path int, flags, mode uint64, failed *label) {
	g.linuxRetry(func() {
		g.imm(a, linuxCwd)
		g.lea(b, fp, path)
		g.imm(c, flags)
		g.imm(g.linuxFourth(), mode)
		g.sys(0, 257, 56) // openat
	}, failed)
}

func (g *compiler) chargeDiskWrite(count int) {
	g.address(d, g.diskState())
	g.load(a, d, 8, 8, false)
	g.reload(b, count)
	g.add(a, b)
	g.store(a, d, 8, 8)
}

func (g *compiler) writeDescriptor(x *ir.Call, out int) {
	g.value(x.Args[0])
	g.extend(4, true)
	fd := g.save(a)
	var offset *int
	if x.FuncName == "fs::pwrite" {
		g.value(x.Args[1])
		pos := g.save(a)
		offset = &pos
	}
	data := g.slot(ir.TySliceU8)
	g.assign(x.Args[len(x.Args)-1], data, ir.TySliceU8)
	g.clear(out, g.size(x.Ty))
	count := out + g.valueOffset(x.Ty)
	bad, invalid, full, stalled, failed, charge, done := new(label), new(label), new(label), new(label), new(label), new(label), new(label)
	g.writeLock(true)
	g.reload(a, fd)
	g.test(a)
	g.branch(less, bad)
	g.reload(a, data+8)
	g.test(a)
	g.branch(equal, done)
	g.reload(a, data)
	g.test(a)
	g.branch(equal, invalid)
	if offset != nil {
		g.reload(a, *offset)
		g.test(a)
		g.branch(less, invalid)
	}
	g.checkDiskLimit(data+8, full)
	g.fileIO(fd, ioBuffer{data, data + 8}, count, true, offset, failed, stalled)
	g.jump(charge)
	g.mark(bad)
	g.imm(a, 9)
	g.jump(failed)
	g.mark(invalid)
	g.imm(a, 22)
	g.jump(failed)
	g.mark(full)
	g.imm(a, 28)
	g.jump(failed)
	g.mark(stalled)
	g.imm(a, 5)
	g.mark(failed)
	g.store(a, fp, out, 4)
	g.mark(charge)
	g.chargeDiskWrite(count) // Includes a partial write followed by an error.
	g.mark(done)
	g.writeLock(false)
}

func (g *compiler) durableOp(x *ir.Call, out int) {
	invalid, failed, done := new(label), new(label), new(label)
	g.clear(out, g.size(x.Ty))
	switch x.FuncName {
	case "fs::fsync", "fs::truncate":
		g.value(x.Args[0])
		g.extend(4, true)
		fd := g.save(a)
		var size int
		if len(x.Args) == 2 {
			g.value(x.Args[1])
			size = g.save(a)
		}
		valid := new(label)
		g.reload(a, fd)
		g.test(a)
		g.branch(greaterEq, valid)
		g.imm(a, 9)
		g.jump(failed)
		g.mark(valid)
		if len(x.Args) == 2 {
			g.reload(a, size)
			g.test(a)
			g.branch(less, invalid)
			g.linuxRetry(func() {
				g.reload(a, fd)
				g.reload(b, size)
				g.sys(0, 77, 46) // ftruncate
			}, failed)
		} else {
			g.linuxSync(fd, failed)
		}
	case "fs::rename":
		from, to := g.tempValue(x.Args[0]), g.tempValue(x.Args[1])
		oldPath, newPath := g.filePath(from, invalid), g.filePath(to, invalid)
		g.linuxRetry(func() {
			g.imm(a, linuxCwd)
			g.lea(b, fp, oldPath)
			g.imm(c, linuxCwd)
			g.lea(g.linuxFourth(), fp, newPath)
			g.sys(0, 264, 38) // renameat
		}, failed)
	case "fs::sync_dir":
		path := g.filePath(g.tempValue(x.Args[0]), invalid)
		g.linuxOpenAt(path, g.directoryFlag(), 0, failed)
		fd := g.save(a)
		syncFailed, closeFD := new(label), new(label)
		g.linuxSync(fd, syncFailed)
		g.jump(closeFD)
		g.mark(syncFailed)
		g.store(a, fp, out, 4)
		g.mark(closeFD)
		g.closeFile(fd)
	case "fs::mkdir_all":
		path := g.filePath(g.tempValue(x.Args[0]), invalid)
		g.linuxMkdirAll(path, failed)
	}
	g.jump(done)
	g.mark(invalid)
	g.imm(a, 22)
	g.mark(failed)
	g.store(a, fp, out, 4)
	g.mark(done)
}

func (g *compiler) linuxSync(fd int, failed *label) {
	g.linuxRetry(func() {
		g.reload(a, fd)
		g.sys(0, 74, 82) // fsync
	}, failed)
}

func (g *compiler) directoryFlag() uint64 {
	if g.arm {
		return 0x4000
	}
	return 0x10000 // O_DIRECTORY
}

// Visit each slash-delimited prefix in a private, NUL-checked copy.
// O_PATH | O_DIRECTORY distinguishes a pre-existing file from a directory
// without requiring read permission or opening a FIFO for reading.
func (g *compiler) linuxMkdirAll(path int, failed *label) {
	loop, prefix, exists, restore, next, done := new(label), new(label), new(label), new(label), new(label), new(label)
	g.lea(a, fp, path+1)
	cursor := g.save(a)
	g.mark(loop)
	g.reload(b, cursor)
	g.load(a, b, 0, 1, false)
	g.test(a)
	g.branch(equal, prefix)
	g.imm(c, '/')
	g.cmp(a, c)
	g.branch(notEqual, next)
	g.mark(prefix)
	saved := g.save(a)
	g.imm(a, 0)
	g.store(a, b, 0, 1)
	g.linuxRetry(func() {
		g.imm(a, linuxCwd)
		g.lea(b, fp, path)
		g.imm(c, 0700)
		g.sys(0, 258, 34) // mkdirat
	}, exists)
	g.jump(restore)
	g.mark(exists)
	g.imm(b, 17)
	g.cmp(a, b)
	g.branch(notEqual, failed)
	g.linuxOpenAt(path, 0x200000|g.directoryFlag(), 0, failed)
	g.closeFile(g.save(a))
	g.mark(restore)
	g.reload(a, saved)
	g.test(a)
	g.branch(equal, done)
	g.reload(b, cursor)
	g.store(a, b, 0, 1)
	g.mark(next)
	g.reload(a, cursor)
	g.lea(a, a, 1)
	g.store(a, fp, cursor, 8)
	g.jump(loop)
	g.mark(done)
}
