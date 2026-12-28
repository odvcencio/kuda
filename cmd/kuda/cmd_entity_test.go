package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func entityFixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("pkg p\n"+body+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return path
}

func entityCLI(t *testing.T, want int, args ...string) string {
	t.Helper()
	var code int
	out := captureStdout(t, func() error { code = run(args); return nil })
	if code != want {
		t.Fatalf("kuda %v exited %d, want %d: %s", args, code, want, out)
	}
	return out
}

func TestEntityCLI(t *testing.T) {
	dir := t.TempDir()
	a := entityFixture(t, dir, "old/a.kd", "@derive(Eq)\nstruct A { x: u32 }\nfunc f() {}\nfunc g() {}\nfunc gone() {}")
	b := entityFixture(t, dir, "new/b.kd", "@derive(Eq)\nstruct A { x: u32 }\nfunc f() uses /fs:ro {}\nfunc g() {return}\nfunc added() {}")
	out := entityCLI(t, 0, "entity", "list", "--json", b)
	var list []struct {
		ID    string
		Sig   string `json:"sig_digest"`
		Body  string `json:"body_digest"`
		Line  int
		Attrs []string
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list) != 4 || list[3].ID != "p::struct::A" || len(list[3].Sig) != 64 || len(list[3].Body) != 64 || list[3].Line != 2 || len(list[3].Attrs) != 1 {
		t.Fatalf("listing %s (%v)", out, err)
	}
	out = entityCLI(t, 0, "entity", "list", filepath.Dir(b))
	if !strings.Contains(out, "uses=[/fs:ro]") || !strings.Contains(out, "b.kd:4") {
		t.Fatal(out)
	}
	out = entityCLI(t, 0, "entity", "diff", filepath.Dir(a), filepath.Dir(b), "--json")
	if !json.Valid([]byte(out)) {
		t.Fatal(out)
	}
	for _, change := range []string{"added", "removed", "sig_changed", "body_changed", "moved", "cap_widened"} {
		if !strings.Contains(out, `"kind":"`+change+`"`) {
			t.Errorf("missing %s in %s", change, out)
		}
	}
}

func TestMergeCLI(t *testing.T) {
	dir := t.TempDir()
	base := entityFixture(t, dir, "base.kd", "func f() {}")
	ours := entityFixture(t, dir, "ours.kd", "func f() uses /fs:ro {}")
	theirs := entityFixture(t, dir, "theirs.kd", "func f() uses /fs:wo {}")
	out := entityCLI(t, 1, "merge", "--json", ours, theirs)
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"clean":false`) || !strings.Contains(out, "capability_widening") {
		t.Fatal(out)
	}
	dst := filepath.Join(dir, "out.kd")
	out = entityCLI(t, 0, "merge", "--base", base, "--allow-cap-widening", "-o", dst, "--json", ours, theirs)
	src, err := os.ReadFile(dst)
	if err != nil || !strings.Contains(string(src), "/fs:rw") || !strings.Contains(out, `"clean":true`) || !strings.Contains(out, "/fs:rw") {
		t.Fatalf("%v %s %s", err, src, out)
	}
	other := entityFixture(t, dir, "other.kd", "func g() {}")
	out = entityCLI(t, 0, "merge", "--check", base, other)
	if !strings.Contains(out, "func f()") || !strings.Contains(out, "func g()") {
		t.Fatal(out)
	}
	bad := entityFixture(t, dir, "bad.kd", "func g() -> u32 { return Missing() }")
	entityCLI(t, 1, "merge", "--check", "-o", dst, base, bad)
	if got, err := os.ReadFile(dst); err != nil || string(got) != string(src) {
		t.Fatal("failed check overwrote destination")
	}
}

func TestMergeDriver(t *testing.T) {
	dir := t.TempDir()
	base := entityFixture(t, dir, "base", "func f() -> u32 {return 1}")
	ours := entityFixture(t, dir, "ours", "func f() -> u32 {return 2}")
	theirs := entityFixture(t, dir, "theirs", "func f() -> u32 {return 1}\nfunc g() {}")
	entityCLI(t, 0, "merge-driver", base, ours, theirs, "input.kd")
	out, err := os.ReadFile(ours)
	if err != nil || !strings.Contains(string(out), "return 2") || !strings.Contains(string(out), "func g()") {
		t.Fatalf("%v %s", err, out)
	}
	entityFixture(t, dir, "theirs", "func f() -> u32 {return 3}")
	entityCLI(t, 1, "merge-driver", base, ours, theirs)
	out, err = os.ReadFile(ours)
	if err != nil || !strings.Contains(string(out), "<<<<<<< ours\n") || !strings.Contains(string(out), "\n=======\n") || !strings.Contains(string(out), "\n>>>>>>> theirs\n") {
		t.Fatalf("%v %s", err, out)
	}
	entityFixture(t, dir, "theirs", "func broken(")
	entityCLI(t, 1, "merge-driver", base, ours, theirs)
	if got, err := os.ReadFile(ours); err != nil || string(got) != string(out) {
		t.Fatal("syntax error overwrote ours")
	}
}
