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
	roots := []string{"../frontend", "../pkg", "../check", "../emit", "../kdm", "../lint", "../verify"}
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
	t.Logf("Verified 100%% coverage: %d documented KDxxxx codes covering %d emitted codes across frontend/pkg/check/emit/kdm/lint/verify", len(docs), len(found))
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
		tree, perr := parser.Parse(frontend.InsertSemicolons([]byte(doc.GoodExample)))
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

func TestPhase15ASTParseAndFormatRoundTrip(t *testing.T) {
	const src = `pkg systems.syntax

pub trait Eq {
    func eq(self: &Self, other: &Self) -> bool;
}

pub trait Display: Eq {
    func show(self: &Self) -> str {
        return "ok";
    }
}

pub linear struct Conn {
    fd: Fid,
}

pub linear enum Handle {
    Open(Fid),
    Closed,
}

pub struct Mat<T, const R: usize, const C: usize> {
    data: [R]T,
}

@specialize
impl Eq for Conn {
    func eq(self: &Conn, other: &Conn) -> bool {
        return true;
    }
}

impl Conn {
    @no_drop_alloc
    func drop(self: &mut Conn) {
        return;
    }
}

@wire(size = 2, align = 1)
@bitorder(lsb)
pub struct HeaderFlags {
    @bits(4)
    pub ver: u8,
    @bits(4)
    pub kind: u8,
    @bits(8)
    pub tag: u8,
}

@unit(m/s)
pub const MAX_VEL: f64 = 42.0;

@shareable
@no_panic
@prove_elided
@atomic_step
@budget(steps = 1000, stack = 4KiB, alloc = 0B)
pub func sort<T: Ord + Eq>(xs: []mut T) -> i64 ! (IoErr | ParseErr) {
    return 0;
}

pub func wrap(m: Mat<f32, 2, 3>) -> Mat<f32, 2, 3> ! WireErr {
    return m;
}
`
	file, diags, err := frontend.Parse("phase15.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}
	if len(file.Traits) != 2 || file.Traits[1].Name != "Display" || len(file.Traits[1].Bounds) != 1 || file.Traits[1].Bounds[0] != "Eq" {
		t.Fatalf("unexpected Traits: %+v", file.Traits)
	}
	if len(file.Traits[0].Methods) != 1 || file.Traits[0].Methods[0].Name != "eq" || file.Traits[0].Methods[0].Body != nil {
		t.Fatalf("unexpected trait method: %+v", file.Traits[0].Methods)
	}
	if len(file.Impls) != 2 || file.Impls[0].Trait == nil || file.Impls[0].Trait.Name != "Eq" || file.Impls[0].Target.Name != "Conn" {
		t.Fatalf("unexpected trait Impl: %+v", file.Impls)
	}
	if file.Impls[1].Trait != nil || file.Impls[1].Target.Name != "Conn" || len(file.Impls[1].Methods) != 1 || file.Impls[1].Methods[0].Name != "drop" {
		t.Fatalf("unexpected inherent Impl: %+v", file.Impls)
	}
	if !file.Structs[0].IsLinear || !file.Enums[0].IsLinear {
		t.Fatalf("expected linear struct and linear enum: struct=%v enum=%v", file.Structs[0].IsLinear, file.Enums[0].IsLinear)
	}
	mat := file.Structs[1]
	if len(mat.TypeParamSpecs) != 3 || !mat.TypeParamSpecs[1].IsConst || mat.TypeParamSpecs[1].Name != "R" || mat.TypeParamSpecs[1].ConstType.String() != "usize" {
		t.Fatalf("unexpected Mat TypeParamSpecs: %+v", mat.TypeParamSpecs)
	}
	sortFn := file.Funcs[0]
	if len(sortFn.TypeParamSpecs) != 1 || len(sortFn.TypeParamSpecs[0].Bounds) != 2 || sortFn.TypeParamSpecs[0].Bounds[0] != "Ord" || sortFn.TypeParamSpecs[0].Bounds[1] != "Eq" {
		t.Fatalf("unexpected sort TypeParamSpecs: %+v", sortFn.TypeParamSpecs)
	}
	if sortFn.RetType == nil || sortFn.RetType.Kind != "err_union" || sortFn.RetType.ErrUnion == nil || len(sortFn.RetType.ErrUnion.ErrTypes) != 2 {
		t.Fatalf("unexpected sort RetType: %+v", sortFn.RetType)
	}
	if got := sortFn.RetType.String(); got != "i64 ! (IoErr | ParseErr)" {
		t.Fatalf("sort RetType.String() = %q", got)
	}
	wrapFn := file.Funcs[1]
	if wrapFn.RetType.Kind != "err_union" || len(wrapFn.RetType.ErrUnion.ErrTypes) != 1 || wrapFn.RetType.String() != "Mat<f32, 2, 3> ! WireErr" {
		t.Fatalf("unexpected wrap RetType: %q (%+v)", wrapFn.RetType.String(), wrapFn.RetType)
	}
	matParam := wrapFn.Params[0].TypeRef
	if len(matParam.Args) != 3 || matParam.Args[1].Kind != "const_int" || matParam.Args[1].ConstVal != 2 || matParam.Args[2].ConstVal != 3 {
		t.Fatalf("unexpected const generic args: %+v", matParam.Args)
	}
	if file.Consts[0].Attrs[0].Name != "unit" || file.Consts[0].Attrs[0].Args[0].Value != "m/s" {
		t.Fatalf("unexpected @unit attr: %+v", file.Consts[0].Attrs)
	}

	// Verify canonical formatting is idempotent.
	formatted1, err := frontend.Format([]byte(src))
	if err != nil {
		t.Fatalf("Format pass 1 failed: %v", err)
	}
	formatted2, err := frontend.Format(formatted1)
	if err != nil {
		t.Fatalf("Format pass 2 failed: %v\nPass 1:\n%s", err, formatted1)
	}
	if string(formatted1) != string(formatted2) {
		t.Fatalf("Format is not idempotent!\n--- Pass 1 ---\n%s\n--- Pass 2 ---\n%s", formatted1, formatted2)
	}

	// Verify exact catalog count = 102 (98 prior codes + KD4401 + KD2050 + KD6009 + KD6010).
	if got := len(frontend.AllDiagDocs()); got != 102 {
		t.Fatalf("expected 102 diag catalog docs, got %d", got)
	}
	if fix := frontend.SuggestFix("kd4401", "if secret_cond != 0 {"); fix == nil || fix.Code != "KD4401" || !strings.Contains(fix.PatchPreview, "ct_select") {
		t.Fatalf("unexpected SuggestFix(KD4401): %+v", fix)
	}
}
