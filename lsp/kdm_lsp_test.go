package lsp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/lsp"
)

func TestKDMLSPDiagnosticsFormatSymbolsHoverAndCompletion(t *testing.T) {
	srv, err := lsp.NewServer(nil, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	badURI := "file:///workspace/bad.kdm"
	badSrc := `package demo;

pub component UnsafeCard() {
  <div onclick="alert(1)"><img src="/logo.png" /></div>
}
`
	client := newFramedClient(t, srv)
	_, badNotifs := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
			"textDocument": map[string]any{"uri": badURI, "version": 1, "text": badSrc},
		}},
	})
	var gotKD6001, gotKD6004, gotCodeDesc bool
	for _, n := range badNotifs {
		raw, _ := json.Marshal(n["params"])
		var p struct {
			URI         string           `json:"uri"`
			Diagnostics []lsp.Diagnostic `json:"diagnostics"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.URI != badURI {
			continue
		}
		for _, d := range p.Diagnostics {
			if d.Code == "KD6001" {
				gotKD6001 = true
				if d.CodeDescription != nil && d.CodeDescription.Href == "https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md#KD6001" {
					gotCodeDesc = true
				}
			}
			if d.Code == "KD6004" {
				gotKD6004 = true
			}
		}
	}
	if !gotKD6001 || !gotKD6004 || !gotCodeDesc {
		t.Fatalf("expected KD6001+KD6004 with codeDescription URL on bad.kdm, gotKD6001=%v gotKD6004=%v gotCodeDesc=%v notifs=%+v",
			gotKD6001, gotKD6004, gotCodeDesc, badNotifs)
	}

	// Clean interactive @island component with signal, derived, fn, scoped style, and unformatted spacing.
	goodURI := "file:///workspace/counter.kdm"
	goodSrc := `package demo;

@island pub component Counter(initial: i64) uses /dom/counter:rw {
  signal count: i64 = initial;
  derived doubled: i64 = count * 2;
  fn increment() {
    count += 1;
  }
  <style>
    .btn { color: #111827; }
  </style>
  <div>
    <span>{count}</span>
    <span>{doubled}</span>
    <button @click={increment}>+</button>
  </div>
}
`
	resps, goodNotifs := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI, "version": 1, "text": goodSrc},
		}},
		{"jsonrpc": "2.0", "id": 2, "method": "textDocument/documentSymbol", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
		}},
		{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
			"position":     lsp.Position{Line: 2, Character: 25}, // Counter
		}},
		{"jsonrpc": "2.0", "id": 4, "method": "textDocument/formatting", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
		}},
		// Incremental UTF-16 probe for `@` directive completions & `<` tag completions.
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI, "version": 2},
			"contentChanges": []map[string]any{{
				"range": map[string]any{"start": map[string]any{"line": 12, "character": 0}, "end": map[string]any{"line": 12, "character": 0}},
				"text":  "    @\n",
			}},
		}},
		{"jsonrpc": "2.0", "id": 5, "method": "textDocument/completion", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
			"position":     lsp.Position{Line: 12, Character: 5},
		}},
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI, "version": 3},
			"contentChanges": []map[string]any{{
				"range": map[string]any{"start": map[string]any{"line": 12, "character": 0}, "end": map[string]any{"line": 13, "character": 0}},
				"text":  "    <\n",
			}},
		}},
		{"jsonrpc": "2.0", "id": 6, "method": "textDocument/completion", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
			"position":     lsp.Position{Line: 12, Character: 5},
		}},
		// Safe no-panic checks on .kdm for semanticTokens/inlayHint/references.
		{"jsonrpc": "2.0", "id": 7, "method": "textDocument/semanticTokens/full", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
		}},
		{"jsonrpc": "2.0", "id": 8, "method": "textDocument/inlayHint", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
		}},
		{"jsonrpc": "2.0", "id": 9, "method": "textDocument/references", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
			"position":     lsp.Position{Line: 2, Character: 25},
			"context":      map[string]any{"includeDeclaration": true},
		}},
	})

	// Clean .kdm must publish 0 error diagnostics on initial didOpen.
	for _, n := range goodNotifs {
		raw, _ := json.Marshal(n["params"])
		var p struct {
			URI         string           `json:"uri"`
			Version     int              `json:"version"`
			Diagnostics []lsp.Diagnostic `json:"diagnostics"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.URI == goodURI && p.Version == 1 && len(p.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics on clean counter.kdm, got %+v", p.Diagnostics)
		}
	}

	// DocumentSymbol must expose Counter -> count, doubled, increment.
	var syms []lsp.DocumentSymbol
	_ = json.Unmarshal(resps[2], &syms)
	if len(syms) != 1 || syms[0].Name != "Counter" || len(syms[0].Children) != 3 {
		t.Fatalf("unexpected .kdm documentSymbol tree: %+v", syms)
	}
	var childNames []string
	for _, ch := range syms[0].Children {
		childNames = append(childNames, ch.Name)
	}
	for _, want := range []string{"count", "doubled", "increment"} {
		if !slices.Contains(childNames, want) {
			t.Fatalf("documentSymbol missing child %q: %v", want, childNames)
		}
	}

	// Hover on Counter shows signature, @island stats, and Plan 9 uses.
	var hv lsp.Hover
	_ = json.Unmarshal(resps[3], &hv)
	for _, want := range []string{"@island pub component Counter", "uses /dom/counter:rw", "signal(s)"} {
		if !strings.Contains(hv.Contents.Value, want) {
			t.Fatalf("Counter hover missing %q:\n%s", want, hv.Contents.Value)
		}
	}

	// Formatting matches kdm.FormatKDM exactly.
	var fmtEdits []lsp.TextEdit
	_ = json.Unmarshal(resps[4], &fmtEdits)
	wantFmt, err := kdm.FormatKDM([]byte(goodSrc))
	if err != nil {
		t.Fatalf("kdm.FormatKDM: %v", err)
	}
	if string(wantFmt) != goodSrc {
		if len(fmtEdits) != 1 || fmtEdits[0].NewText != string(wantFmt) {
			t.Fatalf("unexpected .kdm formatting edit: %+v (want %q)", fmtEdits, string(wantFmt))
		}
	}

	// Directive completions (`@`) and tag completions (`<`).
	var dirComp, tagComp lsp.CompletionList
	_ = json.Unmarshal(resps[5], &dirComp)
	_ = json.Unmarshal(resps[6], &tagComp)
	var dirLabels, tagLabels []string
	for _, it := range dirComp.Items {
		dirLabels = append(dirLabels, it.Label)
	}
	for _, it := range tagComp.Items {
		tagLabels = append(tagLabels, it.Label)
	}
	for _, want := range []string{"@if", "@for", "@match", "@click", "@input", "@submit", "@island"} {
		if !slices.Contains(dirLabels, want) {
			t.Fatalf(".kdm @ completion missing %q (got: %v)", want, dirLabels)
		}
	}
	for _, want := range []string{"Slot", "Link", "CanvasBoard", "Counter"} {
		if !slices.Contains(tagLabels, want) {
			t.Fatalf(".kdm < completion missing %q (got: %v)", want, tagLabels)
		}
	}

	// Verify kdm.tmLanguage.json is valid JSON and host-path clean.
	tmPath := "../editors/vscode/syntaxes/kdm.tmLanguage.json"
	raw, err := os.ReadFile(tmPath)
	if err != nil {
		t.Fatalf("read %s: %v", tmPath, err)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("invalid JSON in %s: %v", filepath.Base(tmPath), err)
	}
	if strings.Contains(string(raw), "/home/"+"draco") {
		t.Fatalf("host path leaked in %s", tmPath)
	}
}

func TestKDMLSPFormalVerificationLiveDiagnosticsAndHover(t *testing.T) {
	const verifiedCheckout = `package shop;

@island pub component Checkout() uses /dom/checkout:rw {
  signal step: i64 = 0;
  signal items: i64 = 1;
  signal locked: bool = false;
  derived total_cents: i64 = items * 1500;

  @invariant(step >= 0 && step <= 3)
  @invariant(items >= 0 && items <= 5)
  @invariant(step != 1 || locked)
  @invariant(step != 2 || items > 0)
  @eventually(step == 0 || step == 2 || step == 3)
  @fair(on_ok)
  @fair(on_err)

  @requires(step == 0 && items < 5)
  @ensures(items == old(items) + 1)
  fn add_item() {
    items = items + 1;
  }

  @requires(step == 0 && items > 0)
  @ensures(items == old(items) - 1)
  fn remove_item() {
    items = items - 1;
  }

  fn submit() {
    if (!locked && step == 0 && items > 0) {
      locked = true;
      step = 1;
    }
  }

  fn on_ok() {
    if (step == 1) {
      locked = false;
      step = 2;
    }
  }

  fn on_err() {
    if (step == 1) {
      locked = false;
      step = 3;
    }
  }

  fn retry() {
    if (step == 3) {
      locked = false;
      step = 0;
    }
  }

  fn reset() {
    if (step == 2) {
      locked = false;
      items = 1;
      step = 0;
    }
  }

  <div>
    <span>{step}</span>
    <button type="button" @click={submit}>Pay</button>
  </div>
}
`
	buggyCheckout := strings.Replace(verifiedCheckout, "if (!locked && step == 0 && items > 0)", "if (!locked && step == 0)", 1)

	srv, err := lsp.NewServer(nil, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	client := newFramedClient(t, srv)
	buggyURI := "file:///workspace/buggy_checkout.kdm"
	goodURI := "file:///workspace/checkout.kdm"

	resps, notifs := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
			"textDocument": map[string]any{"uri": buggyURI, "version": 1, "text": buggyCheckout},
		}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI, "version": 1, "text": verifiedCheckout},
		}},
		{"jsonrpc": "2.0", "id": 2, "method": "textDocument/hover", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
			"position":     lsp.Position{Line: 2, Character: 25}, // Checkout
		}},
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI, "version": 2},
			"contentChanges": []map[string]any{{
				"range": map[string]any{"start": map[string]any{"line": 6, "character": 0}, "end": map[string]any{"line": 6, "character": 0}},
				"text":  "  @\n",
			}},
		}},
		{"jsonrpc": "2.0", "id": 3, "method": "textDocument/completion", "params": map[string]any{
			"textDocument": map[string]any{"uri": goodURI},
			"position":     lsp.Position{Line: 6, Character: 3},
		}},
	})

	// 1. Buggy empty-cart Checkout publishes live KD6008 with counterexample trace & codeDescription URL.
	foundBuggyKD6008 := false
	goodInitialDiags := -1
	for _, n := range notifs {
		raw, _ := json.Marshal(n["params"])
		var p struct {
			URI         string           `json:"uri"`
			Version     int              `json:"version"`
			Diagnostics []lsp.Diagnostic `json:"diagnostics"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.URI == buggyURI {
			for _, d := range p.Diagnostics {
				if d.Code == "KD6008" &&
					strings.Contains(d.Message, "remove_item") &&
					strings.Contains(d.Message, "submit") &&
					d.CodeDescription != nil &&
					d.CodeDescription.Href == "https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md#KD6008" {
					foundBuggyKD6008 = true
				}
			}
		}
		if p.URI == goodURI && p.Version == 1 {
			goodInitialDiags = len(p.Diagnostics)
		}
	}
	if !foundBuggyKD6008 {
		t.Fatalf("expected live KD6008 diagnostic with remove_item->submit counterexample trace, got notifs=%+v", notifs)
	}
	if goodInitialDiags != 0 {
		t.Fatalf("expected 0 diagnostics on verified checkout.kdm, got %d", goodInitialDiags)
	}

	// 2. Hover on verified Checkout returns formal proof summary.
	var hv lsp.Hover
	_ = json.Unmarshal(resps[2], &hv)
	for _, want := range []string{"Verified (`true`)", "states=21, edges=35", "4` invariants proven", "1` liveness proven", "DAG depth=1", "0 dead handlers"} {
		if !strings.Contains(hv.Contents.Value, want) {
			t.Fatalf("Checkout hover missing %q:\n%s", want, hv.Contents.Value)
		}
	}

	// 3. Spec annotations appear in `@` completion.
	var comp lsp.CompletionList
	_ = json.Unmarshal(resps[3], &comp)
	var labels []string
	for _, it := range comp.Items {
		labels = append(labels, it.Label)
	}
	for _, want := range []string{"@invariant", "@eventually", "@fair", "@requires", "@ensures"} {
		if !slices.Contains(labels, want) {
			t.Fatalf(".kdm spec completion missing %q (got: %v)", want, labels)
		}
	}
}
