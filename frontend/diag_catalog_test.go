package frontend_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/kdm"
)

func TestDiagCatalogCoversEveryEmittedCode(t *testing.T) {
	reCode := regexp.MustCompile(`\bKD[0-9]{4}\b`)
	roots := []string{"../frontend", "../pkg", "../check", "../emit", "../kdm", "../lint"}
	found := make(map[string][]string)

	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			// Do not count the catalog itself as an emitter.
			if filepath.Clean(path) == filepath.Clean("../frontend/diag_catalog.go") {
				return nil
			}
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			for _, code := range reCode.FindAllString(string(raw), -1) {
				found[code] = append(found[code], path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}

	if len(found) == 0 {
		t.Fatal("expected at least one KDxxxx code emitted in repository source")
	}

	var missing []string
	for code := range found {
		if _, ok := frontend.LookupDiag(code); !ok {
			missing = append(missing, code)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Fatalf("undocumented KDxxxx diagnostic code(s) missing from frontend.AllDiagDocs(): %v", missing)
	}

	// Verify case-insensitive + whitespace-trimmed LookupDiag and sorted AllDiagDocs.
	docs := frontend.AllDiagDocs()
	if len(docs) < len(found) {
		t.Fatalf("catalog size %d < discovered code count %d", len(docs), len(found))
	}
	for i := 1; i < len(docs); i++ {
		if docs[i-1].Code >= docs[i].Code {
			t.Fatalf("AllDiagDocs not strictly sorted: %s >= %s", docs[i-1].Code, docs[i].Code)
		}
	}
	d, ok := frontend.LookupDiag("  kd4201 \n")
	if !ok || d.Code != "KD4201" {
		t.Fatalf("case-insensitive LookupDiag failed: got (%+v, %v)", d, ok)
	}
	if _, ok := frontend.LookupDiag("KD9999"); ok {
		t.Fatal("expected KD9999 lookup to return false")
	}

	md := frontend.FormatDiagMarkdown(d)
	if !strings.Contains(md, "## KD4201") || !strings.Contains(md, "```kuda") || !strings.Contains(md, "**Remediation:**") {
		t.Fatalf("unexpected FormatDiagMarkdown output:\n%s", md)
	}
	t.Logf("Verified 100%% coverage: %d documented KDxxxx codes covering %d emitted codes across frontend/pkg/check/emit/kdm/lint", len(docs), len(found))
}

func TestDiagCatalogGoodExamplesParseCleanly(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	parser := gts.NewParser(lang)

	docs := frontend.AllDiagDocs()
	for _, doc := range docs {
		if strings.TrimSpace(doc.GoodExample) == "" {
			t.Fatalf("%s has empty GoodExample", doc.Code)
		}
		if strings.TrimSpace(doc.Title) == "" || strings.TrimSpace(doc.Summary) == "" || strings.TrimSpace(doc.Remediation) == "" {
			t.Fatalf("%s has incomplete metadata: %+v", doc.Code, doc)
		}
		if strings.HasPrefix(doc.Code, "KD6") || doc.Code == "KD7002" || doc.Code == "KD7013" {
			file, parseDiags := kdm.Parse(doc.Code+".kdm", []byte(doc.GoodExample))
			if kdm.HasErrors(parseDiags) || file == nil {
				t.Fatalf("%s GoodExample failed kdm.Parse:\n%s\ndiags:\n%s",
					doc.Code, doc.GoodExample, kdm.RenderDiagnostics(parseDiags))
			}
			checkDiags := kdm.Check(file)
			if len(checkDiags) > 0 {
				t.Fatalf("%s GoodExample failed kdm.Check (expected 0 diagnostics):\n%s\ndiags:\n%s",
					doc.Code, doc.GoodExample, kdm.RenderDiagnostics(checkDiags))
			}
			if doc.Code == "KD6007" || doc.Code == "KD6008" {
				prog, compDiags, cerr := kdm.Compile(doc.Code+".kdm", []byte(doc.GoodExample))
				if cerr != nil || len(compDiags) > 0 {
					t.Fatalf("%s GoodExample failed kdm.Compile: %v\ndiags:\n%s",
						doc.Code, cerr, kdm.RenderDiagnostics(compDiags))
				}
				rep := kdm.VerifyProgram(prog, []byte(doc.GoodExample))
				if !rep.Verified || len(rep.Diagnostics) > 0 {
					t.Fatalf("%s GoodExample failed kdm.VerifyProgram: verified=%v diags=%s",
						doc.Code, rep.Verified, kdm.RenderDiagnostics(rep.Diagnostics))
				}
			}
			continue
		}
		tree, perr := parser.Parse([]byte(doc.GoodExample))
		if perr != nil {
			t.Fatalf("%s GoodExample parse error: %v\n%s", doc.Code, perr, doc.GoodExample)
		}
		root := tree.RootNode()
		hasErr := root != nil && root.HasError()
		stopped := tree.ParseStoppedEarly()
		reason := tree.ParseStopReason()
		if root == nil || hasErr || stopped {
			sexpr := ""
			if root != nil {
				sexpr = root.SExpr(lang)
			}
			tree.Release()
			t.Fatalf("%s GoodExample failed grammar/kuda.bin CST check! (hasErr=%v stopped=%v reason=%v)\nSource:\n%s\nCST:\n%s",
				doc.Code, hasErr, stopped, reason, doc.GoodExample, sexpr)
		}
		sexpr := root.SExpr(lang)
		tree.Release()
		if strings.Contains(sexpr, "(ERROR") || strings.Contains(sexpr, "(MISSING") {
			t.Fatalf("%s GoodExample CST contains ERROR/MISSING:\n%s\nCST:\n%s", doc.Code, doc.GoodExample, sexpr)
		}
	}
}
