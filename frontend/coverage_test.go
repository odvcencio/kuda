package frontend

import (
	"bytes"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/grammar"
)

const testingSource = `pkg demo
@fast
integration "café" uses /fs {
 before all { start() }
 after each { stop() }
 let x = 3
 @tag
 given "input" {
  before each { expect ready() }
  when "run" {
   then "ok" {
    expect x matches {
     value: 3,
     text: "// /*",
    }
    reject x matches Between(4, 5) // end
   }
  }
 }
}
unit "u" { expect true }
e2e "browser" { reject false }
table "cases" [
 {x: 1, y: "α",},
 {x: 2, y: "β"},
] |row| { expect row.x > 0 }
property "identity" (x: i64) uses /fs { expect x == x }
test T { expect true }
verify V {
 verify.invariant(true, "ok")
 reject false
}
`

func TestTestingAST(t *testing.T) {
	f, _, err := Parse("demo_test.kd", []byte(testingSource))
	if err != nil {
		t.Fatalf("%v\n%s", err, InsertSemicolons([]byte(testingSource)))
	}
	s := f.Suites[0]
	if len(f.Decls) != 7 || f.Decls[0] != s || f.Decls[3] != f.Tables[0] || f.Decls[4] != f.Properties[0] ||
		s.Tier != "integration" || s.Name != "café" || len(s.Attrs) != 1 || len(s.Uses) != 1 || len(s.Stmts) != 1 || s.Hooks[0].Timing != "before" || s.Hooks[1].Scope != "each" {
		t.Fatalf("suite: %+v", s)
	}
	given := s.Scenarios[0]
	then := given.Scenarios[0].Scenarios[0]
	a := then.Stmts[0].(*AssertStmt)
	b := then.Stmts[1].(*AssertStmt)
	if given.Kind != "given" || len(given.Attrs) != 1 || given.Hooks[0].Scope != "each" || then.Kind != "then" || len(a.Pattern) != 2 || a.Pattern[1].Name != "text" || a.Negated || !b.Negated || b.Matcher == nil || len(b.Matcher.Args) != 2 {
		t.Fatalf("assertions: %+v %+v", a, b)
	}
	if string(f.Src[b.Pos.StartByte:b.EndPos.EndByte]) != "reject x matches Between(4, 5)" {
		t.Fatal("incorrect original range", b.Pos)
	}
	table, prop := f.Tables[0], f.Properties[0]
	if table.RowParam != "row" || len(table.Rows) != 2 || len(table.Rows[0].Fields) != 2 || len(prop.Params) != 1 || len(prop.Uses) != 1 {
		t.Fatal(table, prop)
	}
	ids := map[uint64]bool{}
	for _, id := range []uint64{s.OriginID, s.Hooks[0].OriginID, given.OriginID, then.OriginID, a.OriginID, b.OriginID, table.OriginID, table.Rows[0].OriginID, table.Rows[1].OriginID, prop.OriginID} {
		if id == 0 || ids[id] {
			t.Fatal("invalid origin", id)
		}
		ids[id] = true
	}
}

func TestCoverageCorpus(t *testing.T) {
	for _, dir := range []string{"../examples", "../stdlib"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(path) != ".kd" {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if _, _, err := Parse(path, src); err != nil {
				t.Errorf("%s: %v", path, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, src := range []string{"", " \r\n", "#!kuda", "// α\n/* β */", "/*a*/pkg demo/*b*/\ntest T { expect \"//\" == \"//\"/*c*/ }\n", "#!/bin/kuda\r\n" + strings.ReplaceAll(testingSource, "\n", "\r\n")} {
		if _, _, err := Parse("sample.kd", []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAssertionEndings(t *testing.T) {
	for _, src := range []string{
		`test T { expect (x == 1) }`,
		`test T { reject x matches {field: 1} }`,
		`test T { expect if ready { true } else { false } }`,
		`test T { expect match x { _ => true, } }`,
	} {
		f, _, err := Parse("t.kd", []byte(src))
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		if _, ok := f.Verifies[0].Body.Stmts[0].(*AssertStmt); !ok {
			t.Errorf("lost assertion in %s", src)
		}
	}
}

func TestASIMap(t *testing.T) {
	src := []byte("#!kuda\r\ntest T {\r\n expect true // ok\r\n reject false\r\n}\r\n")
	out, m := InsertSemicolonsWithMap(src)
	if m.ShebangLen != 7 || len(m.InsertedOffsets) != 2 || !bytes.Equal(out, InsertSemicolons(src)) {
		t.Fatal(m, string(out))
	}
	for i, off := range m.InsertedOffsets {
		a, b := m.ProjectRange(uint32(off), uint32(off+1))
		if out[off] != ';' || a != b || int(a) != off-i {
			t.Fatal(m, a, b)
		}
	}
	if m.ProjectOffset(uint32(len(out))) != uint32(len(src)) {
		t.Fatal("end offset")
	}
}

func TestUnownedBytes(t *testing.T) {
	for _, src := range []string{"bad pkg a", "pkg bad a", "pkg a bad", "pkg a /* ok */ bad", "pkg a // ok\r\nbad", "pkg a bad // ok", "pkg a /*bad"} {
		off := strings.Index(src, "bad")
		clean := bytes.Replace([]byte(src), []byte("bad"), []byte("   "), 1)
		if strings.HasSuffix(src, "/*bad") {
			clean = []byte("pkg a")
			off -= 2
		}
		root, w, err := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), clean)
		if err != nil {
			t.Fatal(err)
		}
		ds := CheckSourceCoverage([]byte(src), ASIMap{}, root, w, nil)
		if len(ds) != 1 || ds[0].Code != "KD8210" || ds[0].Severity != diag.SeverityError || ds[0].Col != off-strings.LastIndexByte(src[:off], '\n') || ds[0].Line != 1+strings.Count(src[:off], "\n") {
			t.Fatalf("%q: %v", src, ds)
		}
		for _, code := range []string{"KD1001", "KD1002"} {
			if got := CheckSourceCoverage([]byte(src), ASIMap{}, root, w, []diag.Diagnostic{{Code: code, Line: ds[0].Line}}); len(got) != 0 {
				t.Fatal(got)
			}
		}
	}
}

func TestAssertionPreservation(t *testing.T) {
	expected := []AssertionOrigin{{1, "expect", 1, 2, "emitted"}, {2, "reject", 2, 3, ""}, {3, "expect", 3, 4, "rejected"}, {4, "expect", 4, 5, "discharged"}, {5, "expect", 5, 6, "filtered"}}
	if ds := CheckAssertionPreservation(5, []uint64{1, 1}, "t", expected); len(ds) != 1 || ds[0].Code != "KD8211" || ds[0].Line != 2 {
		t.Fatal(ds)
	}
	if ds := CheckAssertionPreservation(4, []uint64{1, 2}, "t", expected); len(ds) != 1 || ds[0].Code != "KD8212" {
		t.Fatal(ds)
	}
	if ds := CheckAssertionPreservation(5, []uint64{1, 2}, "t", expected); len(ds) != 0 {
		t.Fatal(ds)
	}
}

// Compare CST obligations with the actual AST, including nested scenarios.
func TestAssertionMutations(t *testing.T) {
	const name = "mutation_test.kd"
	rng := rand.New(rand.NewSource(8210))
	const seed = `unit "α" {
 given "input" { then "result" {
  expect x matches {value: "β",}
  reject wrong() // comment
 } }
}
`
	padding := "/*" + strings.Repeat("x", 1024) + "*/\n"
	edits := []string{"{", "}", ",", ";", "\n", "\r\n", "α", "\"", "//", "/*", "*/", " ", "", "()"}
	successes := 0
	for i := 0; i < 200; i++ {
		at := rng.Intn(len(seed))
		src := []byte(seed[:at] + edits[i%len(edits)] + seed[at+1:] + padding)
		f, ds, err := Parse(name, src)
		if err != nil {
			if len(ds) == 0 {
				t.Fatalf("mutation %d failed without diagnostics", i)
			}
			continue
		}
		successes++
		buf, m := InsertSemicolonsWithMap(src)
		root, w, err := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), buf)
		if err != nil || root.HasErrorOrMissing() || len(CheckSourceCoverage(src, m, root, w, nil)) != 0 {
			t.Fatalf("mutation %d lost source", i)
		}
		p := parser{filename: name, w: w, mapping: m}
		var expected []AssertionOrigin
		var visit func(*gts.Node)
		visit = func(n *gts.Node) {
			if w.Type(n) == "assertion_stmt" {
				pos := p.pos(n)
				expected = append(expected, AssertionOrigin{p.origin(n), p.fieldText(n, "kind"), pos.Line, pos.Col, "emitted"})
			}
			for j := 0; j < n.ChildCount(); j++ {
				visit(n.Child(j))
			}
		}
		visit(root)
		var ids []uint64
		var collect func([]Stmt, []*ScenarioDecl)
		collect = func(stmts []Stmt, children []*ScenarioDecl) {
			for _, st := range stmts {
				if a, ok := st.(*AssertStmt); ok {
					ids = append(ids, a.OriginID)
				}
			}
			for _, c := range children {
				collect(c.Stmts, c.Scenarios)
			}
		}
		for _, s := range f.Suites {
			collect(s.Stmts, s.Scenarios)
		}
		if got := CheckAssertionPreservation(len(expected), ids, name, expected); len(got) != 0 || len(ids) != len(expected) {
			t.Fatalf("mutation %d: %v", i, got)
		}
	}
	if successes == 0 {
		t.Fatal("all mutations rejected")
	}
}

func TestSyntaxErrorWithoutCoverageDuplicate(t *testing.T) {
	// The lexer already diagnoses this byte, so coverage must not repeat it.
	src := []byte("pkg demo\n\x00test T { expect true; }")
	f, ds, err := Parse("suffix.kd", src)
	if err == nil || f != nil || len(ds) != 1 || ds[0].Code != "KD1001" {
		t.Fatalf("unexpected result: %v %v", f, ds)
	}
}

func TestASIBraceEndings(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"return Voice.{note: 1} }", "return Voice.{note: 1}; }"},
		{"return Track.{voice: Voice.{note: 1}} /* ok */ }", "return Track.{voice: Voice.{note: 1}}; /* ok */ }"},
		{"return if b { Voice.{note: 1} } else { v } }", "return if b { Voice.{note: 1} } else { v }; }"},
		{"var v = Voice.{note: 1} }", "var v = Voice.{note: 1}; }"},
		{"v = Voice.{note: 1} }", "v = Voice.{note: 1}; }"},
		{"Voice.{note: 1} }", "Voice.{note: 1} }"},
		{"Voice.{note: 1}\r\n}", "Voice.{note: 1}\r\n}"},
		{"return Voice.{note: 1}.note }", "return Voice.{note: 1}.note; }"},
	} {
		const prefix = "func f() -> Voice { "
		src := []byte(prefix + tc.src)
		got, positions := InsertSemicolonsWithMap(src)
		if string(got) != prefix+tc.want {
			t.Errorf("%q becomes %q, want %q", src, got, prefix+tc.want)
		}
		for _, off := range positions.InsertedOffsets {
			a, b := positions.ProjectRange(uint32(off), uint32(off+1))
			if a != b || got[off] != ';' || string(src[:a]) != string(got[:off]) {
				t.Errorf("offset %d in %q projected to %d..%d", off, got, a, b)
			}
		}
	}
}
