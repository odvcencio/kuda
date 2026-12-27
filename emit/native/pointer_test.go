package native_test

import (
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/native"
)

func TestNativeObjectPointer(t *testing.T) {
	run(t, `pkg ptr
struct Stereo { left: i32, right: i32 }
func copy<T>(a: T) -> T {
    var b: T
    let src = (&a) as *u8
    let dst = (&mut b) as *mut u8
    for i in 0..@sizeof(T) { dst[i] = src[i] }
    return b
}
func main() -> i32 {
    var v = copy(Stereo.{left: 9, right: 67})
    let p = (&mut v) as *mut i32
    let q = p
    q[1] = q[0] + 2
    return v.left + copy(v.right)
}
`, "", "", 20)
	run(t, `pkg ptr
func read(i: usize) -> i32 {
    var v: [3]u16
    let p = (&v) as *u32
    return p[i] as i32
}
func main() -> i32 { return read(1) }
`, "", "", 70)
	run(t, `pkg ptr
func write(i: usize) {
    var v: i64
    let p = (&mut v) as *mut u8
    p[i] = 9u8
}
func main() { write(8) }
`, "", "", 70)
}

func TestNativeUnknownPointer(t *testing.T) {
	for _, source := range []string{`pkg ptr
func value(p: *u8) -> u8 { return p[0] }
func main() -> i32 {
    let v: u8 = 8
    return value((&v) as *u8) as i32
}
`, `pkg ptr
struct Wide { head: u64, tail: u64 }
func main() -> i32 {
    var v = 6u8
    let p = (&mut v) as *mut Wide
    let q = (&mut p.tail) as *mut u8
    q[0] = 87u8
    return v as i32
}
`} {
		m := module(t, source)
		for _, target := range native.Targets() {
			if r, err := native.Emit(m, target); err == nil || r != nil || !strings.Contains(err.Error(), "cannot prove storage extent") {
				t.Fatalf("%s: unbounded pointer should be rejected: %v", target, err)
			}
		}
	}
}
