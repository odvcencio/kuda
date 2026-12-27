package lsp

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type params map[string]any

func TestProviderParity(t *testing.T) {
	s := waveServer(t, nil)
	report, err := s.Probe(ProbeOptions{Client: "vscode", WorkspaceReady: true})
	if err != nil {
		t.Fatal(err)
	}
	caps := s.InitializeCapabilities()
	// Independently expand shared capabilities into their protocol methods.
	methods := strings.Fields("initialize initialized shutdown exit workspace/didChangeConfiguration")
	for key, value := range caps {
		group, _ := value.(map[string]any)
		switch key {
		case "positionEncoding":
			if value != "utf-16" {
				t.Fatal(value)
			}
		case "textDocumentSync":
			if group["openClose"] == true {
				methods = append(methods, "textDocument/didOpen", "textDocument/didClose")
			}
			if group["change"] == 2 {
				methods = append(methods, "textDocument/didChange")
			}
			if group["save"] != nil {
				methods = append(methods, "textDocument/didSave")
			}
		case "experimental":
			for k, v := range group {
				if v != true {
					t.Fatal(k, v)
				}
				if k == "acidInspect" {
					k = "inspect"
				}
				methods = append(methods, "acid/"+k)
			}
		case "semanticTokensProvider":
			full, _ := group["full"].(map[string]any)
			if full != nil || group["full"] == true {
				methods = append(methods, "textDocument/semanticTokens/full")
			}
			if full["delta"] == true {
				methods = append(methods, "textDocument/semanticTokens/full/delta")
			}
			if group["range"] != nil && group["range"] != false {
				methods = append(methods, "textDocument/semanticTokens/range")
			}
		case "executeCommandProvider":
			if !reflect.DeepEqual(group["commands"], report.Commands) || len(report.Commands) != 5 {
				t.Fatal(group, report.Commands)
			}
			methods = append(methods, "workspace/executeCommand")
		case "workspaceSymbolProvider":
			methods = append(methods, "workspace/symbol")
		case "documentFormattingProvider":
			methods = append(methods, "textDocument/formatting")
		case "callHierarchyProvider":
			methods = append(methods, "textDocument/prepareCallHierarchy", "callHierarchy/incomingCalls", "callHierarchy/outgoingCalls")
		case "typeHierarchyProvider":
			methods = append(methods, "textDocument/prepareTypeHierarchy", "typeHierarchy/supertypes", "typeHierarchy/subtypes")
		default:
			name := strings.TrimSuffix(key, "Provider")
			methods = append(methods, "textDocument/"+name)
			if group["prepareProvider"] == true {
				methods = append(methods, "textDocument/prepareRename")
			}
			if group["resolveProvider"] == true {
				methods = append(methods, name+"/resolve")
			}
		}
		if value == false || value == nil {
			t.Fatal(key)
		}
	}
	var enabled []string
	for _, p := range report.Providers {
		if p.Enabled != s.HasMethod(p.Method) || p.Available != p.Enabled {
			t.Error(p)
		}
		if p.Enabled {
			enabled = append(enabled, p.Method)
			// Invalid params may fail validation, but must reach a registered handler.
			if _, failure := s.dispatch(p.Method, json.RawMessage("[]")); failure != nil && failure.Code == -32601 {
				t.Errorf("missing handler for %s", p.Method)
			}
		}
	}
	slices.Sort(methods)
	slices.Sort(enabled)
	if !slices.Equal(methods, enabled) {
		t.Fatalf("initialize %v\nprobe %v", methods, enabled)
	}
}

func TestProbeProfilesAndCaptures(t *testing.T) {
	for _, name := range []string{"neovim", "helix", "vscode", "zed"} {
		r, err := ProbeDefault(ProbeOptions{Client: name, WorkspaceReady: true})
		if err != nil || !r.StrictOK || r.ClientProfile != name+"-v1" || len(r.Diagnostics) != 0 {
			t.Fatal(name, r, err)
		}
	}
	path := filepath.Join(t.TempDir(), "client.json")
	for _, wrapped := range []bool{false, true} {
		for _, missing := range []bool{false, true} {
			var caps map[string]any
			raw, err := json.Marshal(baselineV1)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(raw, &caps); err != nil {
				t.Fatal(err)
			}
			if missing {
				delete(caps["textDocument"].(map[string]any), "hover")
			}
			if wrapped {
				caps = map[string]any{"capabilities": caps}
			}
			raw, err = json.Marshal(caps)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			r, err := ProbeDefault(ProbeOptions{ClientCapabilitiesPath: path, WorkspaceReady: true})
			if err != nil || r.StrictOK == missing || r.ClientProfile != "custom" {
				t.Fatal(r, err)
			}
			if missing {
				if len(r.Diagnostics) != 1 {
					t.Fatal(r.Diagnostics)
				}
				d := r.Diagnostics[0]
				if d.Code != "KD8214" || d.Feature != "hover" || d.Severity != "warning" {
					t.Fatal(d)
				}
			}
		}
	}
}

type parityClient struct {
	t      *testing.T
	server *Server
	uri    string
	id     int
}

func (c *parityClient) send(method string, p any, notify bool, wantError int) json.RawMessage {
	c.t.Helper()
	msg := params{"jsonrpc": "2.0", "method": method, "params": p}
	if !notify {
		c.id++
		msg["id"] = c.id
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		c.t.Fatal(err)
	}
	data, ok := c.server.HandleJSONRPC(raw)
	if ok == notify {
		c.t.Fatalf("%s response %s", method, data)
	}
	if notify {
		return nil
	}
	var response struct {
		JSONRPC string
		ID      int
		Result  json.RawMessage
		Error   *rpcError
	}
	if err := json.Unmarshal(data, &response); err != nil || response.JSONRPC != "2.0" || response.ID != c.id {
		c.t.Fatalf("%s: %s", method, data)
	}
	if response.Error != nil {
		if wantError == 0 || response.Error.Code != wantError {
			c.t.Fatalf("%s: %s", method, data)
		}
		return data
	}
	if wantError != 0 || response.Result == nil {
		c.t.Fatalf("%s: %s", method, data)
	}
	return response.Result
}

func (c *parityClient) notify(method string, p any) { c.t.Helper(); c.send(method, p, true, 0) }
func rpcResult[T any](c *parityClient, method string, p any) T {
	c.t.Helper()
	raw := c.send(method, p, false, 0)
	var result T
	if err := json.Unmarshal(raw, &result); err != nil {
		c.t.Fatalf("%s: %s: %v", method, raw, err)
	}
	return result
}
func (c *parityClient) at(line, col int) params {
	return params{"textDocument": params{"uri": c.uri}, "position": Position{line, col}}
}
func (c *parityClient) change(src string) {
	c.notify("textDocument/didChange", params{"textDocument": docID{URI: c.uri, Version: 2}, "contentChanges": []ContentChange{{Text: src}}})
}
func openParity(t *testing.T, src string, trusted bool) *parityClient {
	t.Helper()
	c := &parityClient{t: t, server: waveServer(t, nil), uri: pathToURI("main.kd")}
	published := false
	c.server.notify = func(method string, payload any) {
		if method == "textDocument/publishDiagnostics" {
			msg := payload.(map[string]any)
			if msg["uri"] == c.uri && msg["version"] == 1 && msg["diagnostics"] != nil {
				published = true
			}
		}
	}
	rpcResult[params](c, "initialize", params{"initializationOptions": params{"trustedWorkspace": trusted}})
	c.notify("initialized", params{})
	c.notify("textDocument/didOpen", params{"textDocument": docID{URI: c.uri, Version: 1, Text: src}})
	if !published {
		t.Fatal("didOpen did not publish diagnostics")
	}
	t.Cleanup(func() {
		c.notify("textDocument/didSave", c.at(0, 0))
		c.notify("textDocument/didClose", c.at(0, 0))
		rpcResult[params](c, "shutdown", nil)
		c.notify("exit", nil)
	})
	return c
}

func TestParityHierarchy(t *testing.T) {
	c := openParity(t, `pkg demo
trait Scorable {
    func score(self: &Self) -> i64
}
struct Conn { id: i64, }
impl Scorable for Conn {
    func score(self: &Conn) -> i64 { return self.id }
}
func helper(value: i64) -> i64 { return value }
func compute(c: Conn) -> i64 {
    return helper(c.score())
}
test "smoke" { assert(true) }
verify "check" { assert(true) }
`, false)
	for _, tc := range []struct {
		method          string
		line, col, want int
	}{{"typeDefinition", 9, 13, 4}, {"implementation", 2, 10, 6}} {
		loc := rpcResult[[]Location](c, "textDocument/"+tc.method, c.at(tc.line, tc.col))
		if len(loc) != 1 || loc[0].Range.Start.Line != tc.want || loc[0].URI != c.uri {
			t.Fatal(tc, loc)
		}
	}
	prepare := func(kind string, line, col int) params {
		items := rpcResult[[]CallHierarchyItem](c, "textDocument/prepare"+kind+"Hierarchy", c.at(line, col))
		if len(items) != 1 || items[0].Data == "" {
			t.Fatal(items)
		}
		return params{"item": items[0]}
	}
	sub := rpcResult[[]TypeHierarchyItem](c, "typeHierarchy/subtypes", prepare("Type", 1, 8))
	sup := rpcResult[[]TypeHierarchyItem](c, "typeHierarchy/supertypes", prepare("Type", 4, 8))
	if len(sub) != 1 || sub[0].Name != "Conn" || len(sup) != 1 || sup[0].Name != "Scorable" {
		t.Fatal(sub, sup)
	}
	outgoing := rpcResult[[]CallHierarchyOutgoingCall](c, "callHierarchy/outgoingCalls", prepare("Call", 9, 6))
	incoming := rpcResult[[]CallHierarchyIncomingCall](c, "callHierarchy/incomingCalls", prepare("Call", 8, 6))
	if !slices.ContainsFunc(outgoing, func(x CallHierarchyOutgoingCall) bool { return x.To.Name == "helper" && len(x.FromRanges) == 1 }) || len(incoming) != 1 || incoming[0].From.Name != "compute" || len(incoming[0].FromRanges) != 1 {
		t.Fatal(outgoing, incoming)
	}
	syms := rpcResult[[]DocumentSymbol](c, "textDocument/documentSymbol", c.at(0, 0))
	for line, kind := range map[int]int{1: 11, 5: 5, 12: 12, 13: 12} {
		if !slices.ContainsFunc(syms, func(s DocumentSymbol) bool {
			return s.Kind == kind && s.Range.Start.Line == line && s.Name != "" && (line >= 12 || len(s.Children) == 1 && s.Children[0].Name == "score")
		}) {
			t.Errorf("line %d: %+v", line, syms)
		}
	}
}

func TestParityTokens(t *testing.T) {
	c := openParity(t, "pkg demo\nfunc hello() {}\n", false)
	const method = "textDocument/semanticTokens/full"
	p := c.at(0, 0)
	first := rpcResult[SemanticTokens](c, method, p)
	c.change("pkg demo\nfunc hello(n: i32) { log(n) }\n")
	p["previousResultId"] = first.ResultID
	delta := rpcResult[SemanticTokensDelta](c, method+"/delta", p)
	if len(first.Data) == 0 || first.ResultID == "" || delta.ResultID == first.ResultID || len(delta.Edits) == 0 {
		t.Fatal(first, delta)
	}
	data := slices.Clone(first.Data)
	for i := len(delta.Edits) - 1; i >= 0; i-- {
		e := delta.Edits[i]
		data = slices.Replace(data, e.Start, e.Start+e.DeleteCount, e.Data...)
	}
	delete(p, "previousResultId")
	full := rpcResult[SemanticTokens](c, method, p)
	p["previousResultId"] = "unknown"
	fallback := rpcResult[SemanticTokens](c, method+"/delta", p)
	if fallback.ResultID == "" || !slices.Equal(full.Data, data) || !slices.Equal(fallback.Data, data) || slices.Equal(first.Data, data) {
		t.Fatal(first, delta, full, fallback)
	}
}

func TestParityLenses(t *testing.T) {
	const src = `pkg demo
test "smoke" { assert(true) }
verify "check" { assert(true) }
@sim
func scenario() { assert(true) }
func bench_sum() {}
`
	for _, trusted := range []bool{false, true} {
		c := openParity(t, src, trusted)
		lenses := rpcResult[[]CodeLens](c, "textDocument/codeLens", c.at(0, 0))
		want := map[string]string{"kuda.test.run": "passed", "kuda.test.sim": "passed", "kuda.test.verify": "passed", "kuda.test.bench": "passed", "kuda.test.profile": "passed"}
		seen := map[string]bool{}
		const run = "workspace/executeCommand"
		for _, lens := range lenses {
			resolved := rpcResult[CodeLens](c, "codeLens/resolve", lens)
			if !reflect.DeepEqual(resolved, lens) {
				t.Fatal(lens, resolved)
			}
			cmd := resolved.Command
			if !trusted {
				c.send(run, cmd, false, -32002)
			} else {
				res := rpcResult[params](c, run, cmd)
				if res["status"] != want[cmd.Command] {
					t.Fatal(cmd, res)
				}
			}
			seen[cmd.Command] = true
		}
		if len(seen) != len(want) {
			t.Fatal(seen)
		}
		c.change(src + "\n")
		if raw := c.send(run, lenses[0].Command, false, -32001); !bytes.Contains(raw, []byte("KD8213")) {
			t.Fatal(string(raw))
		}
	}
}

func TestEditorDependencies(t *testing.T) {
	err := filepath.WalkDir("../editors", func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "node_modules" {
			t.Error(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func(file string) []byte {
		data, err := os.ReadFile("../editors/vscode/" + file)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var manifest params
	if err := json.Unmarshal(read("package.json"), &manifest); err != nil {
		t.Fatal(err)
	}
	for key := range manifest {
		if strings.HasSuffix(strings.ToLower(key), "dependencies") {
			t.Error(key)
		}
	}
	if manifest["main"] != "./extension.js" {
		t.Fatal(manifest["main"])
	}
	js := read("extension.js")
	var contributions struct {
		Contributes struct {
			Commands []struct{ Command string }
		}
	}
	if err := json.Unmarshal(read("package.json"), &contributions); err != nil {
		t.Fatal(err)
	}
	for _, command := range testCommands {
		if !slices.ContainsFunc(contributions.Contributes.Commands, func(c struct{ Command string }) bool { return c.Command == command }) || !bytes.Contains(js, []byte("'"+command+"'")) {
			t.Errorf("VS Code does not expose %s", command)
		}
	}
	allowed := regexp.MustCompile(`^\s*['"](vscode|child_process|fs|path)['"]\s*$`)
	for _, m := range regexp.MustCompile(`\brequire\s*\(([^)]*)\)`).FindAllSubmatch(js, -1) {
		if !allowed.Match(m[1]) {
			t.Error(string(m[0]))
		}
	}
	if node, err := exec.LookPath("node"); err == nil {
		if out, err := exec.Command(node, "--check", "../editors/vscode/extension.js").CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
}

func TestParityDocuments(t *testing.T) {
	c := openParity(t, `pkg app
import lib as l
import std.core
func compute(a: i64) -> i64 {
    var b = l.Double(a)
    b = a
    return b
}
`, false)
	lib := pathToURI("lib.kd")
	c.notify("textDocument/didOpen", params{"textDocument": docID{URI: lib, Version: 1, Text: "pkg lib\nfunc Double(value: i64) -> i64 { return value + value }\n"}})
	p := c.at(4, 15)
	folds := rpcResult[[]FoldingRange](c, "textDocument/foldingRange", p)
	if len(folds) < 2 || folds[0].Kind != "imports" {
		t.Error(folds)
	}
	p["positions"] = []Position{{4, 15}}
	sel := rpcResult[[]SelectionRange](c, "textDocument/selectionRange", p)
	if len(sel) != 1 || sel[0].Parent == nil || !containsRange(sel[0].Parent.Range, sel[0].Range) || sel[0].Range == sel[0].Parent.Range {
		t.Error(sel)
	}
	h := rpcResult[[]DocumentHighlight](c, "textDocument/documentHighlight", c.at(4, 8))
	if len(h) != 3 || h[0].Kind != 3 || h[1].Kind != 3 || h[2].Kind != 2 {
		t.Error(h)
	}
	links := rpcResult[[]DocumentLink](c, "textDocument/documentLink", p)
	if len(links) == 0 || links[0].Target != lib {
		t.Error(links)
	}
	prep := rpcResult[PrepareRenameResult](c, "textDocument/prepareRename", p)
	if prep.Placeholder != "Double" || prep.Range.Start != (Position{4, 14}) {
		t.Error(prep)
	}
	c.send("textDocument/prepareRename", c.at(3, 0), false, -32602)
	keyword := c.at(3, 0)
	keyword["newName"] = "other"
	c.send("textDocument/rename", keyword, false, -32602)
	p["newName"] = "a"
	c.send("textDocument/rename", p, false, -32602)
	p["newName"] = "Twice"
	edit := rpcResult[WorkspaceEdit](c, "textDocument/rename", p)
	for _, uri := range []string{lib, c.uri} {
		changes := edit.Changes[uri]
		if len(changes) != 1 || changes[0].NewText != "Twice" {
			t.Error(edit)
		}
	}
}

func TestParityHintsAndQueries(t *testing.T) {
	c := openParity(t, `pkg demo
struct Header { id: i64, }
@no_alloc
@budget(stack=128)
func checked() {}
func helper(value: i64) -> i64 uses /clock:ro { return value }
func compute(a: i64) -> i64 {
    let n = helper(a)
    return n
}
`, false)
	p := c.at(7, 13)
	if got := rpcResult[Location](c, "textDocument/definition", p); got.Range.Start.Line != 5 {
		t.Error(got)
	}
	if got := rpcResult[Hover](c, "textDocument/hover", p); !strings.Contains(got.Contents.Value, "helper") {
		t.Error(got)
	}
	if got := rpcResult[CompletionList](c, "textDocument/completion", p); len(got.Items) == 0 {
		t.Error(got)
	}
	if got := rpcResult[SignatureHelp](c, "textDocument/signatureHelp", c.at(7, 19)); len(got.Signatures) == 0 || !strings.Contains(got.Signatures[0].Label, "helper") {
		t.Error(got)
	}
	p["context"] = params{"includeDeclaration": true}
	if got := rpcResult[[]Location](c, "textDocument/references", p); len(got) != 2 {
		t.Error(got)
	}
	if got := rpcResult[[]SymbolInformation](c, "workspace/symbol", params{"query": "helper"}); len(got) == 0 || got[0].Name != "helper" {
		t.Error(got)
	}
	if got := rpcResult[params](c, "acid/inspect", params{"uri": c.uri, "line": 8}); got["acidSummary"] == nil {
		t.Error(got)
	}
	if got := rpcResult[int](c, "acid/highlights", params{"uri": c.uri}); got == 0 {
		t.Error(got)
	}
	p["range"] = Range{Position{}, Position{10, 0}}
	hints := func() []InlayHint { return rpcResult[[]InlayHint](c, "textDocument/inlayHint", p) }
	all := hints()
	for _, h := range all {
		if (strings.Contains(h.Label, "stack") || strings.Contains(h.Label, "alloc")) && h.Position.Line != 4 {
			t.Error("unannotated function", h)
		}
	}
	for category, label := range map[string]string{"types": ": i64", "parameters": "value:", "sizes": "(8 B)", "uses": "uses /clock:ro", "allocFacts": "@no_alloc"} {
		cfg := params{"types": false, "parameters": false, "sizes": false, "uses": false, "allocFacts": false}
		cfg[category] = true
		c.notify("workspace/didChangeConfiguration", params{"settings": params{"kuda": params{"inlayHints": cfg}}})
		got := hints()
		if !strings.Contains(hintLabels(all), label) || !strings.Contains(hintLabels(got), label) {
			t.Error(category, got, all)
		}
		for _, h := range got {
			if h.Label != label && !(category == "allocFacts" && h.Label == "stack ≤ 128 B") {
				t.Error(category, h)
			}
		}
		if category == "allocFacts" && len(got) != 2 {
			t.Error(got)
		}
	}
}

func TestParityActions(t *testing.T) {
	c := openParity(t, `pkg demo
import std.core
enum E : u8 { A(0), B(1), C(2), }
func work(x: E) {
    let fd = plan9.open("file", 0)
    match x {
        E.A => {}
    }
    log(1 + 2)
}
`, false)
	formatted := rpcResult[[]TextEdit](c, "textDocument/formatting", c.at(0, 0))
	if len(formatted) == 0 {
		t.Fatal("expected formatting edits")
	}
	for _, tc := range []struct {
		line, start, end           int
		code, message, title, text string
	}{
		{1, 7, 7, "KD2050", "", "Remove unused import", ""},
		{4, 9, 9, "", "", "Add defer", "defer plan9.clunk(fd)"},
		{5, 7, 7, "", "", "Fill exhaustive match", "E.B"},
		{8, 8, 13, "", "", "Extract var", "let extracted_"},
		{8, 4, 14, "", "", "Extract func", "func extracted_"},
		{4, 14, 14, "KD4001", `missing capability "/file"`, "Add uses", "uses /file:ro"},
		{4, 14, 14, "KD2005", `package "std.plan9" is not imported`, "Add import", "import std.plan9"},
		{0, 0, 0, "", "", "Format document", "pkg demo"},
	} {
		r := Range{Position{tc.line, tc.start}, Position{tc.line, tc.end}}
		p := CodeActionParams{TextDocument: docID{URI: c.uri}, Range: r}
		if tc.code != "" {
			p.Context.Diagnostics = []Diagnostic{{Range: r, Code: tc.code, Message: tc.message}}
		}
		actions := rpcResult[[]CodeAction](c, "textDocument/codeAction", p)
		i := slices.IndexFunc(actions, func(a CodeAction) bool { return strings.HasPrefix(a.Title, tc.title) })
		if i < 0 || actions[i].Edit == nil {
			t.Errorf("%s missing: %+v", tc.title, actions)
			continue
		}
		edits := actions[i].Edit.Changes[c.uri]
		if !slices.ContainsFunc(edits, func(e TextEdit) bool {
			if tc.text == "" {
				return e.NewText == "" && e.Range.Start != e.Range.End
			}
			return strings.Contains(e.NewText, tc.text)
		}) {
			t.Error(tc.title, edits)
		}
		if tc.line == 0 && !reflect.DeepEqual(edits, formatted) {
			t.Error(edits, formatted)
		}
	}
}

func TestParityUnverifiedHints(t *testing.T) {
	c := openParity(t, `pkg demo
@budget(stack=1)
func tooLarge(value: i64) -> i64 { return value }
`, false)
	if got := rpcResult[[]InlayHint](c, "textDocument/inlayHint", c.at(0, 0)); len(got) > 0 {
		t.Fatalf("exceeded stack budget: %+v", got)
	}
	c.change(`pkg demo
@no_alloc
func broken() { unknownCall() }
`)
	if got := rpcResult[[]InlayHint](c, "textDocument/inlayHint", c.at(0, 0)); len(got) > 0 {
		t.Fatalf("unverified allocation or stack facts: %+v", got)
	}
}
