package native_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/native"
)

func TestNativeDurableFiles(t *testing.T) {
	m := module(t, `pkg durable
var calls: usize
func index() -> usize { calls = calls+1; return 1 }

@assert_fact(allocates == none)
func main() ! uses /fs:rw {
    fs.mkdir_all("logs//2026/")?
    fs.mkdir_all("logs/2026")?
    let invalid = fs.open_rw("safe\x00bad")
    assert(invalid.err == 22 && invalid.val == -1)
    let missing = fs.open_append("missing/file")
    assert(missing.err == 2 && missing.val == -1)
    let bad = fs.pwrite(-1,0,b"xyz"[index()..3])
    assert(bad.err == 9 && bad.val == 0 && calls == 1)
    let badsync = fs.fsync(-1)
    assert(badsync.err == 9)
    let fd = fs.open_rw("logs/2026/tmp")?
    let empty = fs.pwrite(fd,0xffffffffffffffffu64,b"")?
    assert(empty == 0)
    let high = fs.pwrite(fd,0x8000000000000000u64,b"!")
    assert(high.err == 22 && high.val == 0)
    let big = fs.truncate(fd,0xffffffffffffffffu64)
    assert(big.err == 22)
    disk.set_write_budget(8B)
    let count = fs.pwrite(fd,0,b"abcdef")?
    let patch = fs.pwrite(fd,2,b"XY")?
    assert(count == 6 && patch == 2)
    let denied = fs.pwrite(fd,1,b"!")
    assert(denied.err == 28 && denied.val == 0)
    fs.truncate(fd,5)?
    fs.fsync(fd)?
    fs.close(fd)
    fs.rename("logs/2026/tmp","logs/2026/state")?
    fs.sync_dir("logs/2026")?
    let nope = fs.mkdir_all("logs/2026/state/child")
    assert(nope.err == 20)
    let file = fs.sync_dir("logs/2026/state")
    assert(file.err == 20)
    let invalidName = fs.rename("logs/2026/state","safe\x00bad")
    assert(invalidName.err == 22)
    let appendfd = fs.open_append("logs/2026/state")?
    let blocked = fs.append(appendfd,b"!")
    assert(blocked.err == 28 && blocked.val == 0)
    disk.set_write_budget(0B)
    let nw = fs.append(appendfd,b"12")?
    assert(nw == 2 && disk.bytes_written() == 10B)
    fs.close(appendfd)
    let again = fs.open_rw("logs/2026/state")?
    let size = fs.fsize(again)?
    assert(size == 7)
    fs.close(again)
    let ro = fs.open_ro("logs/2026/state")?
    let rejected = fs.pwrite(ro,0,b"_")
    assert(rejected.err == 9 && rejected.val == 0 && disk.bytes_written() == 10B)
    fs.close(ro)

    // Exercise the high offset word without writing the intervening bytes.
    let sparse = fs.open_rw("sparse")?
    let highWrite = fs.pwrite(sparse,4294967313u64,b"ok")?
    let highSize = fs.fsize(sparse)?
    assert(highWrite == 2 && highSize == 4294967315u64)
    var tail: [2]u8
    let highRead = fs.pread(sparse,4294967313u64,tail[..])?
    assert(highRead == 2 && tail[0] == 111 && tail[1] == 107)
    fs.truncate(sparse,0)?
    fs.close(sparse)
    assert(disk.bytes_written() == 12B)
}
`)
	for _, target := range native.Targets() {
		t.Run(target.String(), func(t *testing.T) {
			art, err := native.Emit(m, target)
			if target.OS != "linux" {
				if err == nil || !strings.Contains(err.Error(), "unsupported call") {
					t.Fatalf("expected unsupported operation: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if target.OS != runtime.GOOS || target.Arch != runtime.GOARCH {
				return
			}
			dir := t.TempDir()
			bin := filepath.Join(dir, "durable")
			if err := os.WriteFile(bin, art.Image, 0700); err != nil {
				t.Fatal(err)
			}
			runProgram(t, bin, dir, 0, "")
			path := filepath.Join(dir, "logs", "2026", "state")
			if data, err := os.ReadFile(path); err != nil || string(data) != "abXYe12" {
				t.Fatalf("state = %q, %v", data, err)
			}
			for _, p := range []string{path, filepath.Dir(path)} {
				if info, err := os.Stat(p); err != nil || info.Mode().Perm()&0077 != 0 {
					t.Fatalf("unexpected permissions: %v %v", info, err)
				}
			}
		})
	}
}
