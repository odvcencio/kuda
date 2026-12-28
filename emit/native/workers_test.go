package native_test

import (
	"testing"
)

func TestLinuxWorkerPool(t *testing.T) {
	t.Run("ranges", func(t *testing.T) {
		bin := linuxProgram(t, `pkg ranges
var calls: usize
func limit() -> usize { calls = calls+1; return 127 }
@budget(threads = 4)
func main() {
    var data: [128]usize
    par for i in 2..limit() {
        let twice = i*2
        var local: usize = twice
        for j in 1..5 { local = local+j }
        data[i] = local
    }
    par for i in 0..2 { data[i] = i+101 }
    par for i in 8..3 { data[i] = 1 }
    assert(data[0] == 101 && data[1] == 102 && calls == 1)
    for i in 2..127 { assert(data[i] == 2*i+10) }
    assert(data[127] == 0)
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
	t.Run("contention", func(t *testing.T) {
		bin := linuxProgram(t, `pkg contend
func add(ch: chan<usize>) {
    for i in 0..500 {
        let n = <-ch
        ch <- n+1
    }
}
func group(ch: chan<usize>) { par { add(ch); add(ch); add(ch); add(ch) } }
@budget(threads = 4)
func main() {
    let ch = chan<usize>(1)
    ch <- 0
    par { group(ch); group(ch); group(ch); group(ch) }
    let result = <-ch
    assert(result == 8000)
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
	t.Run("workerTrap", func(t *testing.T) {
		bin := linuxProgram(t, `pkg abort
func stop() { assert(false) }
func wait() uses /clock:ro { alt { timeout(500ms) => {}, } }
func main() uses /clock:ro { par {stop();wait()} }`)
		runProgram(t, bin, t.TempDir(), 70, "")
	})
}

func TestNativeAtomics(t *testing.T) {
	bin := linuxProgram(t, `pkg atomicops
var counter: i64
func add() {
    for i in 0..20000 {
        atomic.add_i64(&mut counter,1)
    }
}
func main() {
    let token = cancel.token()
    assert(os.cpu_count() > 0 && !cancel.is_cancelled(token))
    atomic.store_i64(&mut counter,-3)
    assert(atomic.xchg_i64(&mut counter,4) == -3)
    assert(atomic.sub_i64(&mut counter,5) == 4)
    assert(!atomic.cas_i64(&mut counter,0,5))
    assert(atomic.cas_i64(&mut counter,-1,0))
    par { add(); add(); add(); { add(); cancel.trigger(token) } }
    atomic.fence()
    assert(atomic.load_i64(&counter) == 80000)
    assert(cancel.is_cancelled(token))
    var other: u64 = 0
    for i in 0..4096 { other = cancel.token() }
    cancel.trigger(token)
    assert(cancel.is_cancelled(token) && !cancel.is_cancelled(other))
    assert(!cancel.is_cancelled(0))
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}

func TestNativeRegisterLifetimes(t *testing.T) {
	bin := linuxProgram(t, `pkg regs
func step(n: usize) -> usize {
    if n == 0 { return 1 }
    return step(n-1)+n
}
func bump(mut n: &mut usize) { *n = *n+1 }
func exchange(send: chan<usize>, receive: chan<usize>) {
    var sum: usize = 0
    var exposed: usize = 0
    for i in 0..200 {
        let x = step(4)+i
        send <- x
        let y = <-receive
        assert(x == y && x == 11+i)
        sum = sum+y
        bump(&mut exposed)
        assert(exposed == i+1 && exposed > 0)
    }
    assert(sum == 22100 && exposed == 200)
}
func main() {
    let a = chan<usize>(1)
    let b = chan<usize>(1)
    par { exchange(a,b); exchange(b,a) }
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}

func TestNativeDecimalDivide(t *testing.T) {
	bin := linuxProgram(t, `pkg digits
func check(n: u64, divisor: u64) { assert(n / 10u64 == n / divisor) }
func main() {
    for i in 0..10000 {
        check(i as u64,10)
        check(0xffffffffffffffffu64 - (i as u64),10)
    }
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}

func TestNativeForwardCopy(t *testing.T) {
	const source = `pkg forward
func slide(mut dst: []mut u8, off: usize) {
    let src = dst[0..dst.len-off]
    for i in 0..src.len { dst[off+i] = src[i] }
}
func copyBytes(mut dst: []mut u8, off: usize, src: []u8) {
    for i in 0..src.len { dst[off+i] = src[i] }
}
func main() {
    var buf: [32]u8
    buf[0] = 77
`
	bin := linuxProgram(t, source+`
    slide(buf,1)
    for i in 0..32 { assert(buf[i] == 77) }
    copyBytes(buf,33,b"")
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
	short := linuxProgram(t, source+`    copyBytes(buf,31,b"12")
}`)
	runProgram(t, short, t.TempDir(), 70, "")
}

func TestNativeWorkerBudgets(t *testing.T) {
	bin := linuxProgram(t, `pkg budget
func write(fd: i32, offset: u64, ch: chan<i32>) uses /fs:rw {
    let status = fs.pwrite(fd,offset,b"1234")
    ch <- status.err
}
@budget(threads = 2)
func main() ! uses /fs:rw {
    let fd = fs.open_rw("bounded")?
    disk.set_write_budget(4B)
    let ch = chan<i32>(2)
    par {write(fd,0,ch);write(fd,4,ch)}
    let x = <-ch
    let y = <-ch
    assert((x == 0 && y == 28) || (x == 28 && y == 0))
    assert(disk.bytes_written() == 4B)
    fs.close(fd)
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}

func TestNativeRangeBoundaries(t *testing.T) {
	bin := linuxProgram(t, `pkg edges
func main() {
    var out: [18]usize
    par for i in 1..=17 { out[i] = i+1 }
    assert(out[0] == 0)
    for i in 1..=17 { assert(out[i] == i+1) }
    par for i in 1..=1 { out[i] = i+2 }
    assert(out[1] == 3)
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}

func TestNativeShortCircuitAndReturn(t *testing.T) {
	bin := linuxProgram(t, `pkg returns
var count: i32
func effect() -> bool { count = count+1; return true }
func f(x: i32) -> i32 {
    defer effect()
    if x < 0 || (x == 0 && effect()) { return count-3 }
    if !(x == 1 || effect()) { return 42 }
    return count+3
}
func main() {
    assert(f(-1) == -3 && count == 1)
    assert(f(0) == -1 && count == 3)
    assert(f(1) == 6 && count == 4)
    assert(f(2) == 8 && count == 6)
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}

func TestNativeWordComparison(t *testing.T) {
	bin := linuxProgram(t, `pkg same
func main() {
    var a: [35]u8
    var b: [36]u8
    for n in 0..34 {
        assert(str.eq(a[1..n+1].as_str(),b[2..n+2].as_str()))
        for i in 0..n {
            b[i+2] = 255
            assert(!str.eq(a[1..n+1].as_str(),b[2..n+2].as_str()))
            b[i+2] = 0
        }
    }
}`)
	runProgram(t, bin, t.TempDir(), 0, "")
}
