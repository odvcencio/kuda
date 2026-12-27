package c23_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
)

// An arena that returns on every path has no fallthrough reset or synthetic
// return. A partial branch must still reset the arena and run each defer once.
func TestArenaReturnPaths(t *testing.T) {
	src := []byte(`pkg cleanup
func choose(ok: bool) -> !i32 uses /io/stdout:wo {
    defer { print("outer ") }
    arena work(64B) {
        defer { print("inner ") }
        errdefer { print("error ") }
        if ok {
            return arena.remaining(work) as i32
        } else {
            fail 22
        }
    }
}

func partial(stop: bool) -> i32 uses /io/stdout:wo {
    arena buffer(32B) {
        defer { print("buffer ") }
        if stop { return 1 }
        assert(arena.remaining(buffer) == 32)
    }
    return 2
}

func main() ! uses /io/stdout:wo {
    let value = choose(true)?
    assert(value == 64)
    let bad = choose(false)
    assert(bad.err == 22)
    assert(partial(true) == 1)
    assert(partial(false) == 2)
}
`)
	m, ds, err := frontend.Compile("cleanup.kd", src)
	if err != nil {
		t.Fatalf("frontend: %v\n%s", err, frontend.RenderDiagnostics(src, ds))
	}
	art, err := c23.Emit(m, c23.DefaultOptions())
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(art.Source, "kd_arena_reset(&"); n != 1 {
		t.Fatalf("got %d arena reset calls, want one fallthrough", n)
	}
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	strict := true
	result, err := c23.Run(t.Context(), m, c23.BuildOptions{OutputPath: filepath.Join(t.TempDir(), "cleanup"), WarningsAsErrors: &strict, NoCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || result.Stdout != "inner outer error inner outer buffer buffer " {
		t.Fatalf("cleanup paths: exit %d, stdout %q, stderr %q", result.ExitCode, result.Stdout, result.Stderr)
	}
}
