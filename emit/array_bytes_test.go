package emit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/frontend"
)

// The two buffers match the command and upload sizes used by scene clients.
// A view must observe later changes to the array, even on value-array targets.
func TestFixedArrayBytes(t *testing.T) {
	const src = `pkg main
const Capacity: usize = 2048
type Packet = [Capacity]u8
struct Frame { id: u32, tag: [3]u8 }
func End(bytes: []u8) -> u8 { return bytes[bytes.len - 1] }
func Probe() -> i32 {
    var cmd: [160]u8
    var data: Packet
    cmd[0] = 9
    data[2047] = 255
    let a = cmd.as_bytes()
    let b = data.as_bytes()
    if a.len != 160 || b.len != 2048 { return 1 }
    if a[0] != 9 || b[2047] != 255 { return 2 }
    cmd[159] = 37
    data[0] = 42
    if a[159] != 37 || b[0] != 42 { return 3 }
    var frame = Frame.{id: 1, tag: [11, 12, 13]}
    let tag = frame.tag.as_bytes()
    frame.tag[2] = 83
    if tag.len != 3 || End(tag) != 83 { return 4 }
    let small: [2]u8 = [7, 29]
    if End(small.as_bytes()) != 29 { return 5 }
    return 0
}
func main() -> i32 { return Probe() }
`
	mod, diags, err := frontend.Compile("bytes.kd", []byte(src))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(src), diags))
	}
	mod.FuncByName("main").Pub = true
	testExecutableTargets(t, mod)
	testGoPkg := func(t *testing.T, pureGo bool) {
		t.Helper()
		out := t.TempDir()
		_, err := gopkg.Emit(mod, out, gopkg.Options{
			PackageName: "views", ModulePath: "example.com/views",
			PureGoOnly: pureGo, AllowPureGoFallback: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		const test = `package views
import "testing"
func TestBytes(t *testing.T) {
    if n := Probe(); n != 0 { t.Fatal(n) }
}
`
		if err := os.WriteFile(filepath.Join(out, "views_test.go"), []byte(test), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", ".")
		cmd.Dir = out
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		if log, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generated package: %v\n%s", err, log)
		}
	}
	t.Run("gopkg/purego", func(t *testing.T) { testGoPkg(t, true) })
	t.Run("gopkg/default", func(t *testing.T) { testGoPkg(t, false) })
}
