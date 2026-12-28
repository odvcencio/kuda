package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

func waveServer(t *testing.T, files map[string]string) *Server {
	t.Helper()
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	root := overlay.New()
	t.Cleanup(root.Close)
	for path, text := range files {
		if err := root.Put(path, overlay.Document{Language: lang, Source: []byte(text)}); err != nil {
			t.Fatal(err)
		}
	}
	idx, _, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(idx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	for path, text := range files {
		if err := s.didOpen(pathToURI(path), 1, text); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func request(t *testing.T, s *Server, method string, p any) any {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	res, e := s.dispatch(method, data)
	if e != nil {
		t.Fatalf("%s: %v", method, e)
	}
	return res
}
func TestWaveNavigation(t *testing.T) {
	const src = `pkg demo
trait Scorable {
    func score(self: &Self) -> i64
}
struct Conn { id: i64, }
impl Scorable for Conn {
    func score(self: &Conn) -> i64 {
        return self.id
    }
}
func helper(value: i64) -> i64 { return value }
func compute(c: Conn) -> i64 {
    let x = c.score()
    return helper(x)
}
`
	s := waveServer(t, map[string]string{"main.kd": src})
	uri := pathToURI("main.kd")
	at := func(m string, l, c int) any {
		return request(t, s, "textDocument/"+m, map[string]any{"textDocument": docID{URI: uri}, "position": Position{l, c}})
	}
	for _, tc := range []struct {
		m          string
		l, c, line int
	}{{"typeDefinition", 11, 13, 4}, {"implementation", 2, 10, 6}, {"implementation", 6, 10, 2}, {"implementation", 1, 7, 5}, {"implementation", 4, 8, 5}, {"implementation", 12, 15, 2}} {
		locs, ok := at(tc.m, tc.l, tc.c).([]Location)
		if !ok || len(locs) != 1 || locs[0].Range.Start.Line != tc.line {
			t.Errorf("%+v got %+v", tc, locs)
		}
	}
	for _, tc := range []struct {
		l       int
		m, name string
	}{{1, "subtypes", "Conn"}, {4, "supertypes", "Scorable"}} {
		items := at("prepareTypeHierarchy", tc.l, 8).([]TypeHierarchyItem)
		if len(items) != 1 {
			t.Fatal(items)
		}
		got := request(t, s, "typeHierarchy/"+tc.m, map[string]any{"item": items[0]}).([]TypeHierarchyItem)
		if len(got) != 1 || got[0].Name != tc.name {
			t.Error(got)
		}
	}
	calls := at("prepareCallHierarchy", 11, 6).([]CallHierarchyItem)
	if len(calls) != 1 {
		t.Fatal(calls)
	}
	outgoing := request(t, s, "callHierarchy/outgoingCalls", map[string]any{"item": calls[0]}).([]CallHierarchyOutgoingCall)
	found := false
	for _, call := range outgoing {
		if call.To.Name == "helper" && len(call.FromRanges) == 1 {
			found = true
		}
	}
	if !found {
		t.Errorf("outgoing %+v", outgoing)
	}
	refs, _ := s.references(uri, Position{2, 10}, true)
	if len(refs) != 3 {
		t.Errorf("method references %+v", refs)
	}
	hints, _ := s.inlayHints(uri, nil)
	if !strings.Contains(hintLabels(hints), "value:") {
		t.Error(hints)
	}
}

func hintLabels(hints []InlayHint) string {
	var names []string
	for _, h := range hints {
		names = append(names, h.Label)
	}
	return strings.Join(names, ",")
}

func TestWaveLenses(t *testing.T) {
	const src = `pkg demo
test "smoke" { assert(true) }
test "smoke extra" { assert(false) }
verify "check" { assert(true) }
func bench_sum() {}
`
	s := waveServer(t, map[string]string{"test.kd": src})
	lenses := s.lensesLocked("test.kd")
	if len(lenses) != 6 {
		t.Fatal(lenses)
	}
	cmd := lenses[0].Command
	raw, _ := json.Marshal(cmd)
	if _, e := s.executeCommand(raw); e == nil || e.Code != -32002 {
		t.Fatal(e)
	}
	s.SetTrustedWorkspace(true)
	for i, want := range []string{"passed", "failed", "passed", "passed", "passed", "passed"} {
		result := request(t, s, "workspace/executeCommand", lenses[i].Command).(map[string]any)
		if result["status"] != want {
			t.Errorf("lens %d: %+v", i, result)
		}
	}
	s.didClose(pathToURI("test.kd"))
	if _, e := s.executeCommand(raw); e == nil || e.Code != -32001 || !strings.HasPrefix(e.Message, "KD8213: stale snapshot") {
		t.Fatal(e)
	}
}

func TestWaveActions(t *testing.T) {
	const src = `pkg demo
import std.core // keep
enum E : u8 { A(0), B(1), C(2), }
func work(x: E) {
    let fd = plan9.open("file", 0)
    match x {
        E.A => {}
    }
    log(1 + 2)
}
`
	s := waveServer(t, map[string]string{"a.kd": src})
	for _, tc := range []struct {
		line, start, end int
		title            string
	}{{1, 7, 7, "Remove unused import"}, {4, 9, 9, "Add defer"}, {5, 7, 7, "Fill exhaustive"}, {8, 8, 13, "Extract var"}, {8, 4, 14, "Extract func"}} {
		r := Range{Position{tc.line, tc.start}, Position{tc.line, tc.end}}
		p := CodeActionParams{TextDocument: docID{URI: pathToURI("a.kd")}, Range: r}
		if tc.line == 1 {
			p.Context.Diagnostics = []Diagnostic{{Code: "KD2050", Range: r}}
		}
		actions, err := s.codeAction(p)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, a := range actions {
			if strings.HasPrefix(a.Title, tc.title) {
				found = true
				doc := s.openDocs[p.TextDocument.URI]
				edited := src
				edits := a.Edit.Changes[doc.uri]
				limit := uint32(len(src))
				for i := len(edits) - 1; i >= 0; i-- {
					edit := edits[i]
					lo, hi := doc.byteForUTF16(doc.offsetUTF16(edit.Range.Start)), doc.byteForUTF16(doc.offsetUTF16(edit.Range.End))
					if hi > limit || lo > hi {
						t.Fatalf("overlapping edits: %v", edits)
					}
					edited = edited[:lo] + edit.NewText + edited[hi:]
					limit = lo
				}
				if !strings.Contains(edited, "// keep") {
					t.Fatal("lost comment")
				}
				if _, diags, err := frontend.Parse("a.kd", []byte(edited)); err != nil || len(diags) != 0 {
					t.Errorf("%s: %v %v\n%s", tc.title, err, diags, edited)
				}
			}
		}
		if !found {
			t.Errorf("missing %s", tc.title)
		}
	}
}

func TestWaveDocuments(t *testing.T) {
	const src = `pkg app
import lib as l
import std.core
func compute(a: i64) -> i64 {
    let file = "😀"
    let path = "lib.kd"
    var b = l.Double(a)
    if true {
        let b = 0
        log(b)
    }
    b = a
    return b
}
`
	s := waveServer(t, map[string]string{"lib.kd": "pkg lib\nfunc Double(value: i64) -> i64 { return value + value }\n", "app.kd": src})
	uri := pathToURI("app.kd")
	doc := s.openDocs[uri]
	if h := s.highlightsLocked(doc, Position{6, 8}); len(h) != 3 || h[0].Kind != 3 || h[1].Kind != 3 || h[2].Kind != 2 {
		t.Errorf("highlights %+v", h)
	}
	if links := s.linksLocked(doc); len(links) != 2 || links[0].Target != pathToURI("lib.kd") {
		t.Errorf("links %+v", links)
	}
	if folds := s.folds(doc); len(folds) < 3 || folds[0].Kind != "imports" {
		t.Error(folds)
	}
	for sel := selections(doc, []Position{{4, 17}})[0]; sel.Parent != nil; sel = sel.Parent {
		if sel.Range == sel.Parent.Range || !containsRange(sel.Parent.Range, sel.Range) {
			t.Fatal(sel)
		}
	}
	for _, tc := range []struct {
		pos   Position
		files int
	}{{Position{1, 14}, 1}, {Position{6, 15}, 2}} {
		edit, err := s.rename(uri, tc.pos, "fresh")
		if err != nil || len(edit.Changes) != tc.files {
			t.Errorf("rename %v %+v %v", tc.pos, edit, err)
		}
	}
	if _, err := s.rename(uri, Position{6, 8}, "a"); err == nil {
		t.Fatal("local conflict accepted")
	}
	if _, err := s.rename(uri, Position{6, 15}, "a"); err == nil {
		t.Fatal("shadowing accepted")
	}
	hints, _ := s.inlayHints(uri, nil)
	if !strings.Contains(hintLabels(hints), "value:") {
		t.Error(hints)
	}
	request(t, s, "workspace/didChangeConfiguration", map[string]any{"settings": map[string]any{"kuda": map[string]any{"inlayHints": map[string]bool{"parameters": false, "types": false}}}})
	if hints, _ := s.inlayHints(uri, nil); len(hints) > 0 {
		t.Error(hints)
	}
}

func TestWaveDeltaAndProfiles(t *testing.T) {
	s := waveServer(t, map[string]string{"demo.kd": "pkg demo\nfunc hello() {}\n"})
	for _, profile := range []string{"neovim", "helix", "vscode", "zed"} {
		report, err := s.Probe(ProbeOptions{Client: profile, WorkspaceReady: true})
		if err != nil || !report.StrictOK || len(report.Commands) != 5 {
			t.Fatal(profile, err, report)
		}
		for _, p := range report.Providers {
			if p.Available != s.HasMethod(p.Method) {
				t.Fatal(p)
			}
		}
	}
	uri := pathToURI("demo.kd")
	full, err := s.semanticTokens(uri, "")
	if err != nil {
		t.Fatal(err)
	}
	first := full.(*SemanticTokens)
	if err := s.didChange(uri, 2, []ContentChange{{Text: "pkg demo\nfunc hello(n: i32) {}\n"}}); err != nil {
		t.Fatal(err)
	}
	delta, _ := s.semanticTokens(uri, first.ResultID)
	d := delta.(SemanticTokensDelta)
	if d.ResultID == first.ResultID || len(d.Edits) != 1 {
		t.Fatal(d)
	}
	edit := d.Edits[0]
	data := append([]uint32{}, first.Data[:edit.Start]...)
	data = append(data, edit.Data...)
	data = append(data, first.Data[edit.Start+edit.DeleteCount:]...)
	fallback, _ := s.semanticTokens(uri, "missing")
	if !slices.Equal(fallback.(*SemanticTokens).Data, data) {
		t.Fatal("delta differs from full")
	}
}

func TestWaveSimulation(t *testing.T) {
	s := waveServer(t, map[string]string{"sim.kd": `pkg demo
@sim
func scenario() { assert(true) }
`})
	lenses := s.lensesLocked("sim.kd")
	if len(lenses) != 1 {
		t.Fatal(lenses)
	}
	result := request(t, s, "initialize", map[string]any{"initializationOptions": map[string]any{"trustedWorkspace": true}})
	if result == nil || !s.TrustedWorkspace() {
		t.Fatal("workspace trust not initialized")
	}
	res := request(t, s, "workspace/executeCommand", lenses[0].Command).(map[string]any)
	if res["status"] != "passed" {
		t.Fatal(res)
	}
}

func TestWaveSimulationPropagatesFailure(t *testing.T) {
	s := waveServer(t, map[string]string{"sim.kd": `pkg demo
@sim
func scenario() { verify.invariant(false, "simulation failed") }
`})
	request(t, s, "initialize", map[string]any{"initializationOptions": map[string]any{"trustedWorkspace": true}})
	lenses := s.lensesLocked("sim.kd")
	if len(lenses) != 1 {
		t.Fatal(lenses)
	}
	result := request(t, s, "workspace/executeCommand", lenses[0].Command).(map[string]any)
	if result["status"] != "failed" || !strings.Contains(result["summary"].(string), "simulation failed") {
		t.Fatal(result)
	}
}

func TestWaveOverlay(t *testing.T) {
	const src = `pkg demo
@no_alloc
@budget(stack=128)
func one() {}
func two() {}
func main() { one() }
func simulation() uses /sim { }
`
	s := waveServer(t, map[string]string{"main.kd": src})
	uri := pathToURI("main.kd")
	hints, _ := s.inlayHints(uri, nil)
	if labels := hintLabels(hints); !strings.Contains(labels, "@no_alloc") || !strings.Contains(labels, "128") {
		t.Error(labels)
	}
	if lenses := s.lensesLocked("main.kd"); len(lenses) != 1 {
		t.Error(lenses)
	}
	old := s.hierarchyItem(s.lookupPkgExportLocked("demo", "one"))
	if err := s.didChange(uri, 2, []ContentChange{{Text: strings.Replace(src, "{ one() }", "{ two() }", 1)}}); err != nil {
		t.Fatal(err)
	}
	current := s.hierarchyItem(s.lookupPkgExportLocked("demo", "two"))
	if got := s.callsLocked(old, true).([]CallHierarchyIncomingCall); len(got) != 0 {
		t.Error(got)
	}
	if got := s.callsLocked(current, true).([]CallHierarchyIncomingCall); len(got) != 1 || len(got[0].FromRanges) != 1 {
		t.Error(got)
	}
}
