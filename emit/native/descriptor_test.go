package native_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeReadAt(t *testing.T) {
	bin := nativeProgram(t, `pkg readat
var calls: i32
func index() -> usize { calls = calls+1; return 1 }
func main() ! uses /fs:ro {
    var buf: [6]u8 = [80, 81, 82, 83, 84, 85]
    let absent = fs.open_ro("missing")
    assert(absent.err == 2 && absent.val == -1)
    let invalid = fs.open_ro("safe\x00bad")
    assert(invalid.err == 22 && invalid.val == -1)
    let neg = fs.pread(-1, 0, buf[index()..1])
    assert(neg.err == 9 && neg.val == 0 && calls == 1)
    let first = fs.open_ro(os.argv(1))?
    let second = fs.open_ro(os.argv(2))?
    defer fs.close(second)
    assert(first != second)
    let n = fs.fsize(first)?
    let empty = fs.fsize(second)?
    assert(n == 9 && empty == 0)
    let tail = fs.pread(first, 7, buf[1..5])?
    assert(tail == 2 && buf[0] == 80 && buf[1] == 104 && buf[2] == 105 && buf[3] == 83)
    let mid = fs.pread(first, 2, buf[1..5])?
    assert(mid == 4 && buf[1] == 99 && buf[4] == 102 && buf[5] == 85)
    let past = fs.pread(first, 500, buf[..])?
    let eof = fs.pread(second, 0, buf[..])?
    assert(eof == 0 && past == 0 && buf[1] == 99)
    let huge = fs.pread(first, 0x8000000000000000u64, buf[..])
    assert(huge.err == 22 && huge.val == 0)
    let zero = fs.pread(first, 0xffffffffffffffffu64, buf[0..0])?
    assert(zero == 0)
    fs.close(first)
    let closed = fs.pread(first, 0, buf[..])
    let size = fs.fsize(first)
    assert(closed.err == 9 && size.err == 9 && size.val == 0)
    fs.close(first)
    fs.close(-1)
    let still_open = fs.fsize(second)?
    assert(still_open == 0)
    for i in 0..1040 {
        let fd = fs.open_ro(os.argv(1))?
        defer fs.close(fd)
    }
}`)
	dir := t.TempDir()
	name := "a λ🎹"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("abcdefghi"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "empty"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	runProgram(t, bin, dir, 0, "", name, "empty")
}

func TestNativeReadAtLargeOffset(t *testing.T) {
	bin := nativeProgram(t, `pkg offset
func main() ! uses /fs:ro {
    let fd = fs.open_ro(os.argv(1))?
    defer fs.close(fd)
    let n = fs.fsize(fd)?
    assert(n == 4294967315u64)
    var data: [2]u8
    let got = fs.pread(fd, 4294967313u64, data[..])?
    assert(got == 2 && data[0] == 111 && data[1] == 107)
}`)
	// Do not create a 4 GiB file on hosts without sparse files by default.
	if runtime.GOOS == "windows" {
		t.Skip("requires a sparse file")
	}
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "large"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte("ok"), 1<<32+17)
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Skipf("sparse fixture unavailable: %v", err)
	}
	runProgram(t, bin, dir, 0, "", "large")
}

func TestNativeTryInInfallibleCaller(t *testing.T) {
	run(t, `pkg cleanup
func mark(n: i32) { println(n) }
func read() -> !i32 {
    defer mark(2)
    errdefer mark(3)
    fail 17
}
func main() -> i32 {
    defer mark(1)
    return read()?
}`, "", "3\n2\n1\n", 70)
}
