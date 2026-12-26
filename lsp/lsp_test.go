package lsp_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lsp"
)

func TestTurnkeyUTF16LSPAndAcidInspect(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	proj := check.GenerateSyntheticWorkspace(30)
	root, err := check.PopulateOverlay(lang, proj)
	if err != nil {
		t.Fatalf("PopulateOverlay: %v", err)
	}
	defer root.Close()
	idx, _, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}

	var mu sync.Mutex
	var lastDiags []lsp.Diagnostic
	srv, err := lsp.NewServer(idx, func(method string, params any) {
		if method == "textDocument/publishDiagnostics" {
			raw, _ := json.Marshal(params)
			var p struct {
				Diagnostics []lsp.Diagnostic `json:"diagnostics"`
			}
			_ = json.Unmarshal(raw, &p)
			mu.Lock()
			lastDiags = p.Diagnostics
			mu.Unlock()
		}
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	targetPath := "pkg_01/unit_02.kd"
	uri := "file:///workspace/" + targetPath
	srcText := string(proj.Files[targetPath])

	_, _ = srv.HandleJSONRPC([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`))
	openMsg, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 1, "text": srcText},
		},
	})
	srv.HandleJSONRPC(openMsg)

	mu.Lock()
	if len(lastDiags) != 0 {
		t.Fatalf("expected 0 diagnostics on didOpen, got %+v", lastDiags)
	}
	mu.Unlock()

	// DocumentSymbol via grammar/tags.scm Outliner:
	symResp, _ := srv.HandleJSONRPC([]byte(`{"jsonrpc":"2.0","id":2,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"` + uri + `"}}}`))
	if !strings.Contains(string(symResp), "Frame_012") || !strings.Contains(string(symResp), "compute_02_fn9") {
		t.Fatalf("documentSymbol missing expected symbols: %s", string(symResp))
	}

	// Incremental UTF-16 didChange introducing a Plan 9 capability violation (`mount(1, "/secrets", 0);`)
	// preceded on the same line by a surrogate-pair emoji string `"😀é"` to verify exact UTF-16 column mapping!
	lines := strings.Split(srcText, "\n")
	budgetLine := -1
	for i, ln := range lines {
		if strings.Contains(ln, "let budget: Duration = 10ms;") {
			budgetLine = i
			break
		}
	}
	if budgetLine < 0 {
		t.Fatal("missing budget line")
	}
	// Prefix `    let tag: str = "😀é"; ` = 20 ASCII + 2 CU (`😀`) + 1 CU (`é`) + 3 ASCII (`"; `) = 26 UTF-16 code units!
	replacement := `    let tag: str = "😀é"; mount(1, "/secrets", 0); let budget: Duration = 10ms;`
	chgMsg, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didChange",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 2},
			"contentChanges": []map[string]any{{
				"range": map[string]any{
					"start": map[string]any{"line": budgetLine, "character": 0},
					"end":   map[string]any{"line": budgetLine, "character": len(lines[budgetLine])},
				},
				"text": replacement,
			}},
		},
	})
	srv.HandleJSONRPC(chgMsg)

	mu.Lock()
	diagsAfter := append([]lsp.Diagnostic(nil), lastDiags...)
	mu.Unlock()
	if len(diagsAfter) == 0 || diagsAfter[0].Code != "KD4201" {
		t.Fatalf("expected KD4201 Plan 9 capability diagnostic, got %+v", diagsAfter)
	}
	if diagsAfter[0].Range.Start.Line != budgetLine || diagsAfter[0].Range.Start.Character != 26 {
		t.Fatalf("UTF-16 column mismatch after surrogate pair! got line=%d char=%d, want line=%d char=26",
			diagsAfter[0].Range.Start.Line, diagsAfter[0].Range.Start.Character, budgetLine)
	}

	// Repair via incremental UTF-16 deletion of `mount(1, "/secrets", 0); ` (25 UTF-16 CUs starting at CU 26):
	repairMsg, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didChange",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 3},
			"contentChanges": []map[string]any{{
				"range": map[string]any{
					"start": map[string]any{"line": budgetLine, "character": 26},
					"end":   map[string]any{"line": budgetLine, "character": 51},
				},
				"text": "",
			}},
		},
	})
	srv.HandleJSONRPC(repairMsg)

	mu.Lock()
	diagsFixed := append([]lsp.Diagnostic(nil), lastDiags...)
	mu.Unlock()
	if len(diagsFixed) != 0 {
		t.Fatalf("expected 0 diagnostics after UTF-16 repair, got %+v", diagsFixed)
	}

	// Cross-package go-to-definition (`pkg_00::compute_02_fn0`):
	callLine, callChar := -1, -1
	for i, ln := range strings.Split(srcText, "\n") {
		if pos := strings.Index(ln, "pkg_00::compute_02_fn0"); pos >= 0 {
			callLine = i
			callChar = pos + len("pkg_00::") + 3
			break
		}
	}
	if callLine < 0 {
		t.Fatal("missing cross-package call")
	}
	defReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "textDocument/definition",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     map[string]any{"line": callLine, "character": callChar},
		},
	})
	defResp, _ := srv.HandleJSONRPC(defReq)
	if !strings.Contains(string(defResp), "pkg_00/unit_02.kd") {
		t.Fatalf("expected cross-package definition in pkg_00/unit_02.kd, got %s", string(defResp))
	}

	// Plan 9 `acid/inspect` on private helper fn9 (< 1 ms):
	fn9Line := 1
	for i, ln := range strings.Split(srcText, "\n") {
		if strings.Contains(ln, "fn compute_02_fn9(") {
			fn9Line = i + 2
			break
		}
	}
	t0 := time.Now()
	acidRes, err := srv.AcidInspect(lsp.AcidInspectParams{Target: fmt.Sprintf("%s:%d", targetPath, fn9Line)})
	elapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("AcidInspect: %v", err)
	}
	if elapsed > time.Millisecond {
		t.Fatalf("AcidInspect took %s, want < 1ms", elapsed)
	}
	if !strings.Contains(acidRes.InferredSignature, "-> i32") || len(acidRes.ActiveUses) == 0 || len(acidRes.AffectedTests) == 0 {
		t.Fatalf("unexpected acid/inspect result: %+v", acidRes)
	}
}

func TestStdioContentLengthFraming(t *testing.T) {
	lang, _ := grammar.Language()
	proj := check.GenerateSyntheticWorkspace(5)
	root, _ := check.PopulateOverlay(lang, proj)
	defer root.Close()
	idx, _, _ := check.BuildWorkspaceIndex(lang, root)
	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	var in, out bytes.Buffer
	frame := func(body string) {
		fmt.Fprintf(&in, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}
	frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	frame(`{"jsonrpc":"2.0","id":2,"method":"acid/inspect","params":{"target":"pkg_00/unit_00.kd:30"}}`)
	if err := srv.ServeStream(&in, &out); err != nil {
		t.Fatalf("ServeStream: %v", err)
	}
	if !strings.Contains(out.String(), "kuda-acid-lsp") || !strings.Contains(out.String(), "inferredSignature") {
		t.Fatalf("unexpected framed output: %s", out.String())
	}
}
