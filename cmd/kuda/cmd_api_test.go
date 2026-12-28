package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCmdAPIAndGoDocCrossFile(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "kuda")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build kuda: %v\n%s", err, out)
	}

	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("kuda %s failed: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	// Overview, modules, topics, search, JSON, compact, source.
	ov := run("api")
	if !strings.Contains(ov, "std.math") || !strings.Contains(ov, "x.scene3d") {
		t.Fatalf("unexpected kuda api overview:\n%s", ov)
	}
	if out := run("api", "std.math"); !strings.Contains(out, "pkg std.math") {
		t.Fatalf("unexpected kuda api std.math:\n%s", out)
	}
	if out := run("api", "x.scene3d"); !strings.Contains(out, "pkg x.scene3d") {
		t.Fatalf("unexpected kuda api x.scene3d:\n%s", out)
	}
	if out := run("api", "capabilities"); !strings.Contains(out, "log.info") {
		t.Fatalf("unexpected kuda api capabilities:\n%s", out)
	}
	if out := run("api", "search", "split_at_mut"); !strings.Contains(out, "split_at_mut") {
		t.Fatalf("unexpected kuda api search:\n%s", out)
	}
	wireJSON := run("api", "--json", "std.wire")
	var parsed map[string]any
	if err := json.Unmarshal([]byte(wireJSON), &parsed); err != nil {
		t.Fatalf("invalid JSON from kuda api --json std.wire: %v", err)
	}
	if out := run("api", "--compact", "std.collections"); !strings.Contains(out, "ArrayVec") {
		t.Fatalf("unexpected kuda api --compact std.collections:\n%s", out)
	}
	if out := run("api", "--source", "std.math"); !strings.Contains(out, "pkg ") {
		t.Fatalf("unexpected kuda api --source std.math:\n%s", out)
	}
	if out := run("doc", "std.math"); !strings.Contains(out, "std.math") {
		t.Fatalf("unexpected kuda doc std.math:\n%s", out)
	}

	// Cross-file kuda doc <tmpdir> MyStruct (a.kd struct, b.kd impl, c.kd [OtherType]).
	pkgDir := filepath.Join(dir, "samplepkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "a.kd"), []byte(`pkg sample
// MyStruct holds state and links to [OtherType].
struct MyStruct {
    // Active count.
    count: u64 // Inline note.
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "b.kd"), []byte(`pkg sample
impl MyStruct {
    // Inc bumps count.
    func Inc(mut self: &mut MyStruct) {
        self.count = self.count + 1
    }
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "c.kd"), []byte(`pkg sample
// OtherType is linked by [MyStruct].
struct OtherType {
    id: u32,
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	docOut := run("doc", pkgDir, "MyStruct")
	for _, want := range []string{"MyStruct", "count: u64", "Active count", "Inc", "OtherType", "See also:"} {
		if !strings.Contains(docOut, want) {
			t.Fatalf("kuda doc cross-file missing %q:\n%s", want, docOut)
		}
	}
}
