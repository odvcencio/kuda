package check_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

func TestEntryCapabilityParity(t *testing.T) {
	const write = `let _n = fs.create_executable("new", "bytes".bytes())?`
	const read = `arena a(4096) { let _data = fs.read_file(a, "old")? }`
	for _, tc := range []struct {
		row, body string
		denied    bool
	}{
		{"", write, true},
		{"", read, true},
		{" uses /fs:ro", read + "\n" + write, true},
		{" uses /fs:wo", write + "\n" + read, true},
		{" uses /fs:rw", write + "\n" + read, false},
		{" uses /fs:wo", write, false},
	} {
		src := "pkg caps\nfunc main() !" + tc.row + " {\n" + tc.body + "\n}\n"
		ds := runCheckOnSingleFile(t, "caps.kd", src)
		bad, report := runBuildOnSingleFile("caps.kd", src)
		if bad != tc.denied || (bad && !strings.Contains(report, "KD4201")) || (len(ds) > 0) != tc.denied || (len(ds) > 0 && ds[0].Diag.Code != "KD4201") {
			t.Errorf("%s\nchecker %+v, frontend %s", src, ds, report)
		}
	}
}

func TestForkRecomputesRecursiveCapabilityRows(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	put := func(layer *overlay.Layer, file, src string) {
		t.Helper()
		if err := layer.Put(file, overlay.Document{Language: lang, Source: frontend.InsertSemicolons([]byte("pkg graph\n" + src + "\n"))}); err != nil {
			t.Fatal(err)
		}
	}
	const pure = "false"
	const stat = `fs.exists("item")`
	leaf := func(expr string) string {
		return "func leaf(n: i64) -> bool { if n>0 {return hop0(n-1)} return " + expr + " }"
	}
	for _, base := range []string{pure, stat} {
		root := overlay.New()
		defer root.Close()
		put(root, "entry.kd", "func main() { let _seen = hop0(1) }")
		for i := range 48 {
			next := fmt.Sprintf("hop%d", i+1)
			if i == 47 {
				next = "leaf"
			}
			put(root, fmt.Sprintf("h%d.kd", i), fmt.Sprintf("func hop%d(n: i64) -> bool {return %s(n)}", i, next))
		}
		put(root, "leaf.kd", leaf(base))
		idx, res, err := check.BuildWorkspaceIndex(lang, root)
		expect := func(got *check.CheckResult, expr string) {
			t.Helper()
			if expr == pure && len(got.Diagnostics) != 0 || expr == stat && (len(got.Diagnostics) != 1 || got.Diagnostics[0].Diag.Code != "KD4201") {
				t.Fatalf("base %s, expression %s: %+v", base, expr, got.Diagnostics)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		expect(res, base)
		for _, expr := range []string{stat, pure, stat, pure} {
			fork, err := root.Fork()
			if err != nil {
				t.Fatal(err)
			}
			put(fork, "leaf.kd", leaf(expr))
			result, err := idx.CheckFork(fork)
			fork.Close()
			if err != nil {
				t.Fatal(err)
			}
			expect(result, expr)
		}
	}
}
