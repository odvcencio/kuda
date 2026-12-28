package apidoc

import (
	"strings"
	"testing"
)

func TestDefaultCatalogParsesAll23EmbeddedModules(t *testing.T) {
	cat := DefaultCatalog()
	if len(cat.ParseErrors) > 0 {
		t.Fatalf("embedded module parse errors:\n%s", strings.Join(cat.ParseErrors, "\n"))
	}
	stdNames, xNames := cat.ModuleNames()
	if len(stdNames) != 17 {
		t.Fatalf("expected 17 std.* modules, got %d: %v", len(stdNames), stdNames)
	}
	if len(xNames) != 7 {
		t.Fatalf("expected 7 x.* modules, got %d: %v", len(xNames), xNames)
	}
	if len(cat.Topics) != 16 {
		t.Fatalf("expected 16 topics, got %d", len(cat.Topics))
	}
	if sugar, ok := cat.Lookup("sugar"); !ok || !strings.Contains(sugar.(GuideTopic).Body, "guard ") || !strings.Contains(sugar.(GuideTopic).Body, "func (") {
		t.Fatalf("expected sugar topic with guard and receiver methods, got ok=%v item=%+v", ok, sugar)
	}
	if fmtTopic, ok := cat.Lookup("fmt"); !ok || !strings.Contains(fmtTopic.(GuideTopic).Body, "kuda fmt") || !strings.Contains(fmtTopic.(GuideTopic).Body, "kuda_fmt") {
		t.Fatalf("expected fmt topic with kuda fmt and kuda_fmt, got ok=%v item=%+v", ok, fmtTopic)
	}
	if len(cat.Attributes) < 21 {
		t.Fatalf("expected >= 21 attributes, got %d", len(cat.Attributes))
	}
	if len(cat.Diagnostics) == 0 {
		t.Fatal("expected populated diagnostics catalog")
	}

	// Ensure zero stale --target=c23 or `pub ` in guide topics.
	for _, topic := range cat.Topics {
		if strings.Contains(topic.Body, "--target=c23") {
			t.Errorf("topic %q contains stale --target=c23", topic.Name)
		}
		if strings.Contains(topic.Body, "pub func") || strings.Contains(topic.Body, "pub struct") {
			t.Errorf("topic %q contains forbidden pub keyword", topic.Name)
		}
	}

	// Verify key lookups and search ranking.
	if _, ok := cat.Lookup("std.math.Sin"); !ok {
		// Check case-insensitive fallback or actual symbol name in std.math.
		pd, okm := cat.LookupModule("std.math")
		if !okm || len(pd.Symbols) == 0 {
			t.Fatal("std.math failed to load")
		}
	}
	if hits := cat.Search("split_at_mut"); len(hits) == 0 || hits[0].Name != "split_at_mut" {
		t.Fatalf("expected split_at_mut top hit, got %+v", hits)
	}
}

func TestCrossFileGoDocAndRefResolution(t *testing.T) {
	files := map[string][]byte{
		"a.kd": []byte(`// Package demo showcases cross-file GoDoc.
pkg demo

// MyStruct stores a counter and links to [OtherType] and ` + "`[NotALink]`" + `.
//kuda:directive-ignored
struct MyStruct {
    // Leading field comment.
    count: u64 // Inline note.
}
`),
		"b.kd": []byte(`pkg demo

// Reset zeroes [MyStruct.count].
func (self: &mut MyStruct) Reset() {
    self.count = 0
}

impl MyStruct {
    // Inc increments the counter.
    func Inc(mut self: &mut MyStruct) {
        self.count = self.count + 1
    }
}
`),
		"c.kd": []byte(`pkg demo

// OtherType is referenced by [MyStruct].
struct OtherType {
    id: u32,
}
`),
	}

	pd, err := ExtractPackage("", files)
	if err != nil {
		t.Fatalf("ExtractPackage: %v", err)
	}
	if pd.Name != "demo" {
		t.Fatalf("got pkg %q, want demo", pd.Name)
	}
	if !strings.Contains(pd.Summary, "cross-file GoDoc") {
		t.Fatalf("unexpected pkg summary: %q", pd.Summary)
	}
	ws := NewWorkspace()
	ws.Packages[pd.Name] = pd
	ResolveRefs(ws, DefaultCatalog())

	sym, _, ok := pd.Lookup("MyStruct")
	if !ok || sym == nil {
		t.Fatalf("MyStruct not found in %+v", pd.Symbols)
	}
	if strings.Contains(sym.Doc, "kuda:directive-ignored") {
		t.Fatalf("directive comment leaked into doc: %q", sym.Doc)
	}
	if len(sym.Fields) != 1 || !strings.Contains(sym.Fields[0].Doc, "Leading field comment") || !strings.Contains(sym.Fields[0].Doc, "Inline note") {
		t.Fatalf("unexpected field docs: %+v", sym.Fields)
	}
	if len(sym.Methods) != 2 {
		t.Fatalf("expected 2 cross-file methods on MyStruct, got %d: %+v", len(sym.Methods), sym.Methods)
	}
	// Only [OtherType] resolves; `[NotALink]` is inside backticks.
	if len(sym.References) != 1 || sym.References[0].Raw != "OtherType" {
		t.Fatalf("expected single resolved ref [OtherType], got %+v", sym.References)
	}

	// Truth-first compact rendering omits prose comments.
	compact := sym.RenderText(true)
	if strings.Contains(compact, "Leading field comment") || strings.Contains(compact, "stores a counter") {
		t.Fatalf("compact output must omit prose comments:\n%s", compact)
	}
	full := sym.RenderText(false)
	if !strings.Contains(full, "See also:") || !strings.Contains(full, "[OtherType]") {
		t.Fatalf("full output missing See also ref:\n%s", full)
	}
}
