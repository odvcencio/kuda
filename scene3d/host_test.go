//go:build !wasm

package scene3d

import (
	"os/exec"
	"strings"
	"testing"
)

func TestScene3DNoStdWebImport(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps: %v\n%s", err, string(out))
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.Contains(dep, "kuda/std/web") || strings.Contains(dep, "gotreesitter") || strings.Contains(dep, "grammargen") || strings.Contains(dep, "kuda/emit/") {
			t.Fatalf("scene3d must stay independent of std/web, parsers, and emitters; found dep %q", dep)
		}
	}
}
