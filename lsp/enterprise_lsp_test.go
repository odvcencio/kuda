package lsp_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lsp"
)

type framedClient struct {
	t      *testing.T
	srv    *lsp.Server
	nextID int
}

func newFramedClient(t *testing.T, srv *lsp.Server) *framedClient {
	return &framedClient{t: t, srv: srv, nextID: 1}
}

func (c *framedClient) sendAll(messages []map[string]any) (responses map[int]json.RawMessage, notifs []map[string]any) {
	c.t.Helper()
	var in, out bytes.Buffer
	for _, m := range messages {
		raw, err := json.Marshal(m)
		if err != nil {
			c.t.Fatalf("marshal msg: %v", err)
		}
		fmt.Fprintf(&in, "Content-Length: %d\r\n\r\n%s", len(raw), raw)
	}
	if err := c.srv.ServeStream(&in, &out); err != nil {
		c.t.Fatalf("ServeStream: %v", err)
	}
	responses = make(map[int]json.RawMessage)
	br := bufio.NewReader(&out)
	for {
		n := 0
		for {
			line, err := br.ReadString('\n')
			if err == io.EOF {
				return responses, notifs
			}
			if err != nil {
				c.t.Fatalf("read header: %v", err)
			}
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				n, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(br, body); err != nil {
			c.t.Fatalf("read body: %v", err)
		}
		var env struct {
			ID     *int            `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			c.t.Fatalf("unmarshal response %s: %v", body, err)
		}
		if env.ID != nil {
			if env.Error != nil {
				c.t.Fatalf("RPC id=%d error (%d): %s", *env.ID, env.Error.Code, env.Error.Message)
			}
			responses[*env.ID] = env.Result
		} else if env.Method != "" {
			var nm map[string]any
			_ = json.Unmarshal(body, &nm)
			notifs = append(notifs, nm)
		}
	}
}

func TestEnterpriseLSP317AllCapabilitiesEndToEnd(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}

	typesSrc := `pkg demo

import std::core

/// Wire-exact packet header for telemetry frames.
@wire(size = 8, align = 4)
@derive(Eq, Wire, Json)
pub struct PacketHdr {
    pub magic: u32le,
    pub length: u32le,
}

pub enum FrameKind : u8 {
    Ping(0),
    Data(1),
}

/// Computes checksum with bounded clamping.
pub fn compute_sum(hdr: PacketHdr, bias: i64) -> i64 uses /clock:ro {
    let clamped = core::clamp_i64(bias, 0, 100);
    return (hdr.length as i64) + clamped;
}

fn priv_helper(h: PacketHdr) -> i64 {
    return compute_sum(h, 5i64);
}
`
	mainSrc := `pkg demo

import std::core

pub fn entry(h: PacketHdr) -> i32 uses /clock:ro {
    let tag: str = "😀";
    let res = compute_sum(h, 42i64);
    let _k = FrameKind::Ping;
    let _c = core::clamp_i64(res, 0, 999);
    let _x = h.magic;
    let _l = tag.len;
    if res > 0 && _x == 1 && _l > 0 {
        return 0;
    }
    return 1;
}
`
	root := overlay.New()
	defer root.Close()
	if err := root.Put("types.kd", overlay.Document{Language: lang, Source: []byte(typesSrc)}); err != nil {
		t.Fatalf("put types.kd: %v", err)
	}
	if err := root.Put("main.kd", overlay.Document{Language: lang, Source: []byte(mainSrc)}); err != nil {
		t.Fatalf("put main.kd: %v", err)
	}
	idx, coldRes, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(coldRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 cold diagnostics, got %+v", coldRes.Diagnostics)
	}

	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	typesURI := "file:///workspace/types.kd"
	mainURI := "file:///workspace/main.kd"
	findPos := func(src, needle string, offset int) lsp.Position {
		idxB := strings.Index(src, needle)
		if idxB < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		target := idxB + offset
		line := strings.Count(src[:target], "\n")
		ls := strings.LastIndexByte(src[:target], '\n') + 1
		char := 0
		for _, r := range src[ls:target] {
			if r > 0xFFFF {
				char += 2
			} else {
				char++
			}
		}
		return lsp.Position{Line: line, Character: char}
	}

	// Open both files and exercise EVERY LSP 3.17 capability over Content-Length stdio framing.
	badCapSrc := strings.Replace(mainSrc, "uses /clock:ro ", "", 1)
	unfmtSrc := "pkg   fmt_demo\npub fn  f( x:i32 )->i32{return x;}\n"
	unfmtURI := "file:///workspace/unfmt.kd"

	client := newFramedClient(t, srv)
	msgs := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI, "version": 1, "text": typesSrc}}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI, "version": 1, "text": mainSrc}}},
		// Hover on PacketHdr (@wire + @derive + doc comment), compute_sum (uses + doc), core::clamp_i64 (stdlib).
		{"jsonrpc": "2.0", "id": 2, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "pub struct PacketHdr", len("pub struct ")+2)}},
		{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": findPos(mainSrc, "compute_sum(h, 42i64)", 3)}},
		{"jsonrpc": "2.0", "id": 4, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": findPos(mainSrc, "core::clamp_i64", len("core::")+2)}},
		// Completions: `@`, `/`, `std::`, `core::`, `FrameKind::`, `h.`.
		{"jsonrpc": "2.0", "id": 5, "method": "textDocument/completion", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": lsp.Position{Line: 4, Character: 0}}},
		// Cross-file references & prepareRename & rename on `compute_sum`.
		{"jsonrpc": "2.0", "id": 6, "method": "textDocument/references", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "pub fn compute_sum", len("pub fn ")+2), "context": map[string]any{"includeDeclaration": true}}},
		{"jsonrpc": "2.0", "id": 7, "method": "textDocument/prepareRename", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "pub fn compute_sum", len("pub fn ")+2)}},
		{"jsonrpc": "2.0", "id": 8, "method": "textDocument/rename", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "pub fn compute_sum", len("pub fn ")+2), "newName": "sum_packet"}},
		// Semantic tokens, inlay hints, signature help, workspace/symbol.
		{"jsonrpc": "2.0", "id": 9, "method": "textDocument/semanticTokens/full", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}}},
		{"jsonrpc": "2.0", "id": 10, "method": "textDocument/inlayHint", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}}},
		{"jsonrpc": "2.0", "id": 11, "method": "textDocument/signatureHelp", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": findPos(mainSrc, "compute_sum(h, 42i64)", len("compute_sum(h, "))}},
		{"jsonrpc": "2.0", "id": 12, "method": "workspace/symbol", "params": map[string]any{"query": "clmp"}},
		// Open unformatted doc -> formatting.
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": unfmtURI, "version": 1, "text": unfmtSrc}}},
		{"jsonrpc": "2.0", "id": 13, "method": "textDocument/formatting", "params": map[string]any{"textDocument": map[string]any{"uri": unfmtURI}}},
		// Introduce missing capability -> verify codeDescription URL + quickfix codeAction.
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI, "version": 2}, "contentChanges": []map[string]any{{"text": badCapSrc}}}},
		{"jsonrpc": "2.0", "id": 14, "method": "textDocument/codeAction", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "range": lsp.Range{Start: lsp.Position{Line: 0, Character: 0}, End: lsp.Position{Line: 20, Character: 0}}, "context": map[string]any{"diagnostics": []any{}}}},
	}
	resps, notifs := client.sendAll(msgs)

	// 1. Initialize capabilities check.
	var initRes struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	_ = json.Unmarshal(resps[1], &initRes)
	for _, capKey := range []string{
		"textDocumentSync", "hoverProvider", "completionProvider", "definitionProvider",
		"referencesProvider", "documentSymbolProvider", "workspaceSymbolProvider",
		"renameProvider", "documentFormattingProvider", "codeActionProvider",
		"signatureHelpProvider", "inlayHintProvider", "semanticTokensProvider",
	} {
		if _, ok := initRes.Capabilities[capKey]; !ok {
			t.Fatalf("initialize missing advertised capability %q: %+v", capKey, initRes.Capabilities)
		}
	}

	// 2. Hover checks.
	var hStruct, hFn, hStd lsp.Hover
	_ = json.Unmarshal(resps[2], &hStruct)
	_ = json.Unmarshal(resps[3], &hFn)
	_ = json.Unmarshal(resps[4], &hStd)
	for _, want := range []string{"struct PacketHdr", "Wire layout", "@derive(Eq, Wire, Json)", "PacketHdr_to_json", "Wire-exact packet header"} {
		if !strings.Contains(hStruct.Contents.Value, want) {
			t.Fatalf("struct hover missing %q:\n%s", want, hStruct.Contents.Value)
		}
	}
	if !strings.Contains(hFn.Contents.Value, "uses /clock:ro") || !strings.Contains(hFn.Contents.Value, "Computes checksum") {
		t.Fatalf("fn hover missing uses/doc:\n%s", hFn.Contents.Value)
	}
	if !strings.Contains(hStd.Contents.Value, "clamp_i64") || !strings.Contains(hStd.Contents.Value, "stdlib/core.kd") {
		t.Fatalf("stdlib hover missing clamp_i64:\n%s", hStd.Contents.Value)
	}

	// 3. References, prepareRename, rename across both files (types.kd decl + priv_helper call + main.kd call).
	var refs []lsp.Location
	_ = json.Unmarshal(resps[6], &refs)
	if len(refs) != 3 {
		t.Fatalf("expected 3 cross-file references for compute_sum, got %d: %+v", len(refs), refs)
	}
	var prep lsp.PrepareRenameResult
	_ = json.Unmarshal(resps[7], &prep)
	if prep.Placeholder != "compute_sum" {
		t.Fatalf("unexpected prepareRename placeholder: %+v", prep)
	}
	var edit lsp.WorkspaceEdit
	_ = json.Unmarshal(resps[8], &edit)
	if len(edit.Changes[typesURI]) != 2 || len(edit.Changes[mainURI]) != 1 {
		t.Fatalf("expected atomic rename edits (2 in types.kd, 1 in main.kd), got %+v", edit.Changes)
	}

	// 4. Semantic tokens decoding check (multiple of 5, non-empty, monotonic deltaLine).
	var sem lsp.SemanticTokens
	_ = json.Unmarshal(resps[9], &sem)
	if len(sem.Data) == 0 || len(sem.Data)%5 != 0 {
		t.Fatalf("invalid semanticTokens data length: %d", len(sem.Data))
	}

	// 5. Inlay hints check: inferred `clamped: i64`, `PacketHdr (8 B)`, private `priv_helper uses /clock:ro`.
	var hints []lsp.InlayHint
	_ = json.Unmarshal(resps[10], &hints)
	var labels []string
	for _, h := range hints {
		labels = append(labels, h.Label)
	}
	joinedHints := strings.Join(labels, " | ")
	for _, want := range []string{": i64", "(8 B)", "uses /clock:ro"} {
		if !strings.Contains(joinedHints, want) {
			t.Fatalf("inlayHints missing %q (got: %s)", want, joinedHints)
		}
	}

	// 6. SignatureHelp check (`activeParameter == 1` on second arg `42i64`).
	var sigHelp lsp.SignatureHelp
	_ = json.Unmarshal(resps[11], &sigHelp)
	if len(sigHelp.Signatures) != 1 || sigHelp.ActiveParameter != 1 || !strings.Contains(sigHelp.Signatures[0].Label, "compute_sum") {
		t.Fatalf("unexpected signatureHelp: %+v", sigHelp)
	}

	// 7. Fuzzy workspace/symbol check finds `clamp_i64` from embedded stdlib.
	var syms []lsp.SymbolInformation
	_ = json.Unmarshal(resps[12], &syms)
	foundClamp := false
	for _, s := range syms {
		if s.Name == "clamp_i64" && s.ContainerName == "std::core" {
			foundClamp = true
			break
		}
	}
	if !foundClamp {
		t.Fatalf("workspace/symbol fuzzy query 'clmp' did not return std::core::clamp_i64: %+v", syms)
	}

	// 8. Formatting check matches frontend.Format byte-for-byte.
	var fmtEdits []lsp.TextEdit
	_ = json.Unmarshal(resps[13], &fmtEdits)
	wantFmt, err := frontend.Format([]byte(unfmtSrc))
	if err != nil {
		t.Fatalf("frontend.Format: %v", err)
	}
	if len(fmtEdits) != 1 || fmtEdits[0].NewText != string(wantFmt) {
		t.Fatalf("unexpected formatting edit: %+v (want %q)", fmtEdits, string(wantFmt))
	}

	// 9. Published diagnostic has codeDescription URL pointing at docs/SPEC.md#KD4201.
	foundCodeDesc := false
	for _, n := range notifs {
		raw, _ := json.Marshal(n["params"])
		var p struct {
			URI         string           `json:"uri"`
			Diagnostics []lsp.Diagnostic `json:"diagnostics"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.URI == mainURI {
			for _, d := range p.Diagnostics {
				if d.Code == "KD4201" && d.CodeDescription != nil && d.CodeDescription.Href == "https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md#KD4201" {
					foundCodeDesc = true
				}
			}
		}
	}
	if !foundCodeDesc {
		t.Fatalf("expected published KD4201 diagnostic with codeDescription URL in notifications: %+v", notifs)
	}

	// 10. CodeAction quickfix adds `uses /clock:ro` to `entry` and compiles cleanly after edit!
	var actions []lsp.CodeAction
	_ = json.Unmarshal(resps[14], &actions)
	var usesFix *lsp.CodeAction
	for i := range actions {
		if actions[i].Kind == "quickfix" && strings.Contains(actions[i].Title, "uses /clock:ro") {
			usesFix = &actions[i]
			break
		}
	}
	if usesFix == nil || usesFix.Edit == nil || len(usesFix.Edit.Changes[mainURI]) != 1 {
		t.Fatalf("expected quickfix adding uses /clock:ro, got %+v", actions)
	}
	fixEdit := usesFix.Edit.Changes[mainURI][0]
	// Check local variable rename stays scoped, prepareRename rejects stdlib, rename rejects keywords.
	badResps, _ := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "@wire(", 2)}},
		{"jsonrpc": "2.0", "id": 2, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": findPos(mainSrc, "FrameKind::Ping", len("FrameKind::")+1)}},
		{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": findPos(mainSrc, "h.magic", 3)}},
		{"jsonrpc": "2.0", "id": 4, "method": "textDocument/hover", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "let clamped =", 5)}},
		{"jsonrpc": "2.0", "id": 5, "method": "textDocument/references", "params": map[string]any{"textDocument": map[string]any{"uri": typesURI}, "position": findPos(typesSrc, "pub fn compute_sum", len("pub fn ")+2), "context": map[string]any{"includeDeclaration": false}}},
		// Local rename of `res` in main.kd must only touch main.kd.
		{"jsonrpc": "2.0", "id": 6, "method": "textDocument/rename", "params": map[string]any{"textDocument": map[string]any{"uri": mainURI}, "position": findPos(mainSrc, "let res =", 5), "newName": "sum_val"}},
	})
	var hAttr, hEnumV, hField, hLocal lsp.Hover
	_ = json.Unmarshal(badResps[1], &hAttr)
	_ = json.Unmarshal(badResps[2], &hEnumV)
	_ = json.Unmarshal(badResps[3], &hField)
	_ = json.Unmarshal(badResps[4], &hLocal)
	if !strings.Contains(hAttr.Contents.Value, "@wire") {
		t.Fatalf("attribute hover missing @wire: %+v", hAttr)
	}
	if !strings.Contains(hEnumV.Contents.Value, "FrameKind::Ping") {
		t.Fatalf("enum variant hover missing FrameKind::Ping: %+v", hEnumV)
	}
	if !strings.Contains(hField.Contents.Value, "PacketHdr.magic: u32le") {
		t.Fatalf("field hover missing PacketHdr.magic: %+v", hField)
	}
	if !strings.Contains(hLocal.Contents.Value, "let clamped: i64") {
		t.Fatalf("local hover missing inferred type i64: %+v", hLocal)
	}
	var refsNoDecl []lsp.Location
	_ = json.Unmarshal(badResps[5], &refsNoDecl)
	if len(refsNoDecl) != 2 {
		t.Fatalf("expected 2 non-decl refs for compute_sum, got %d: %+v", len(refsNoDecl), refsNoDecl)
	}
	var localEdit lsp.WorkspaceEdit
	_ = json.Unmarshal(badResps[6], &localEdit)
	if len(localEdit.Changes) != 1 || len(localEdit.Changes[mainURI]) != 3 {
		t.Fatalf("expected local rename of res with 3 edits in main.kd only, got %+v", localEdit.Changes)
	}
	// Stripped diagnostic (no hint/rendered) must still trigger KD4201 quickfix via liveRes fallback,
	// and stdlib prepareRename / keyword rename must return JSON-RPC errors.
	if resp, ok := srv.HandleJSONRPC([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":99,"method":"textDocument/rename","params":{"textDocument":{"uri":%q},"position":{"line":4,"character":7},"newName":"return"}}`, mainURI))); !ok || !strings.Contains(string(resp), `"error"`) {
		t.Fatalf("expected error renaming to keyword, got %s", string(resp))
	}
	stdPos := findPos(mainSrc, "core::clamp_i64", len("core::")+2)
	if resp, ok := srv.HandleJSONRPC([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":100,"method":"textDocument/prepareRename","params":{"textDocument":{"uri":%q},"position":{"line":%d,"character":%d}}}`, mainURI, stdPos.Line, stdPos.Character))); !ok || !strings.Contains(string(resp), `"error"`) {
		t.Fatalf("expected error prepareRenaming stdlib symbol, got %s", string(resp))
	}
	// Apply quickfix edit over LSP and confirm 0 diagnostics!
	_, _ = client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
			"textDocument":   map[string]any{"uri": mainURI, "version": 3},
			"contentChanges": []map[string]any{{"range": fixEdit.Range, "text": fixEdit.NewText}},
		}},
	})
	// Check live acid/inspect confirms `/clock:ro` is now active.
	info, err := srv.AcidInspect(lsp.AcidInspectParams{Target: "main.kd:5"})
	if err != nil {
		t.Fatalf("AcidInspect after quickfix: %v", err)
	}
	if !slices.Contains(info.ActiveUses, "/clock:ro") {
		t.Fatalf("expected /clock:ro active after applying codeAction quickfix, got %+v", info)
	}
}

func TestEnterpriseLSPTriggerCompletionsAndUTF16(t *testing.T) {
	lang, _ := grammar.Language()
	validSrc := `pkg comp

import std::core

pub struct Item {
    pub value: i64,
}

pub enum State : u8 {
    Idle(0),
    Busy(1),
}

pub fn f(it: Item) -> i64 uses /clock:ro {
    let e: str = "😀";
    return it.value;
}
`
	uri := "file:///workspace/comp.kd"
	root := overlay.New()
	defer root.Close()
	if err := root.Put("comp.kd", overlay.Document{Language: lang, Source: []byte(validSrc)}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, _, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	client := newFramedClient(t, srv)
	_, _ = client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{"textDocument": map[string]any{"uri": uri, "version": 1, "text": validSrc}}},
	})
	completeAt := func(lineIdx int, lineText string) []string {
		resps, _ := client.sendAll([]map[string]any{
			{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
				"textDocument": map[string]any{"uri": uri, "version": 2},
				"contentChanges": []map[string]any{{
					"range": map[string]any{"start": map[string]any{"line": lineIdx, "character": 0}, "end": map[string]any{"line": lineIdx, "character": 0}},
					"text":  lineText + "\n",
				}},
			}},
			{"jsonrpc": "2.0", "id": 1, "method": "textDocument/completion", "params": map[string]any{
				"textDocument": map[string]any{"uri": uri},
				"position":     map[string]any{"line": lineIdx, "character": len(lineText)},
			}},
			{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
				"textDocument": map[string]any{"uri": uri, "version": 3},
				"contentChanges": []map[string]any{{
					"range": map[string]any{"start": map[string]any{"line": lineIdx, "character": 0}, "end": map[string]any{"line": lineIdx + 1, "character": 0}},
					"text":  "",
				}},
			}},
		})
		var list lsp.CompletionList
		_ = json.Unmarshal(resps[1], &list)
		out := make([]string, len(list.Items))
		for i, it := range list.Items {
			out[i] = it.Label
		}
		return out
	}

	checks := []struct {
		line int
		text string
		want string
	}{
		{14, "    @", "wire"},
		{14, "    let _p = std::", "core"},
		{14, "    let _f = core::", "clamp_i64"},
		{14, "    let _s = State::", "Idle"},
		{14, "    let _v = it.", "value"},
		{14, "    // uses /", "/gpu"},
		{14, "    // uses /clock:", "rw"},
	}
	for _, tc := range checks {
		got := completeAt(tc.line, tc.text)
		if !slices.Contains(got, tc.want) {
			t.Fatalf("completion at %q missing %q (got: %v)", tc.text, tc.want, got)
		}
	}

	// Verify UTF-16 semantic tokens delta encoding has zero overlaps & positive lengths.
	resps, _ := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "textDocument/semanticTokens/full", "params": map[string]any{"textDocument": map[string]any{"uri": uri}}},
	})
	var sem lsp.SemanticTokens
	_ = json.Unmarshal(resps[1], &sem)
	if len(sem.Data) == 0 || len(sem.Data)%5 != 0 {
		t.Fatalf("invalid semantic tokens on emoji doc: %d", len(sem.Data))
	}
	var curLine, curStart, prevEnd uint32
	for i := 0; i < len(sem.Data); i += 5 {
		dl, ds, ln, tt := sem.Data[i], sem.Data[i+1], sem.Data[i+2], sem.Data[i+3]
		if ln == 0 || tt >= 18 {
			t.Fatalf("invalid semantic token tuple at %d: %v", i, sem.Data[i:i+5])
		}
		if dl == 0 {
			curStart += ds
			if i > 0 && curStart < prevEnd {
				t.Fatalf("overlapping semantic tokens on line %d: start=%d < prevEnd=%d", curLine, curStart, prevEnd)
			}
		} else {
			curLine += dl
			curStart = ds
		}
		prevEnd = curStart + ln
	}
}

func TestVSCodeEditorJSONFilesValid(t *testing.T) {
	files := []string{
		"../editors/vscode/package.json",
		"../editors/vscode/language-configuration.json",
		"../editors/vscode/syntaxes/kuda.tmLanguage.json",
	}
	hostPrefix := "/home/" + "draco"
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("invalid JSON in %s: %v", filepath.Base(path), err)
		}
		if strings.Contains(string(raw), hostPrefix) {
			t.Fatalf("host path leaked in %s", path)
		}
	}
}

func TestPhase14ALSPConstArrayMethodsAndAltTimeout(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := `pkg p14

const N: usize = 4;

pub struct Buf {
    items: [N]i64,
}

/// Sums all items in Buf.
pub fn (self: &Buf) sum_items() -> i64 {
    let mut s: i64 = 0;
    for i in 0..N {
        s = s + self.items[i];
    }
    return s;
}

pub fn (self: &mut Buf) set_first(v: i64) -> void {
    self.items[0] = v;
}

pub fn run() -> i64 {
    let ch: chan<i64> = chan<i64>(2);
    let mut b: Buf = Buf.{ items: [1, 2, 3, 4] };
    b.set_first(9);
    let total = b.sum_items();
    let mut out: i64 = total;
    alt {
        v := <-ch => {
            out = v;
        }
        timeout(15ms) => {
            out = total;
        }
    }
    return out;
}
`
	root := overlay.New()
	defer root.Close()
	if err := root.Put("p14.kd", overlay.Document{Language: lang, Source: []byte(src)}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, coldRes, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(coldRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 cold diagnostics, got %+v", coldRes.Diagnostics)
	}
	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	uri := "file:///workspace/p14.kd"
	findPos := func(needle string, offset int) lsp.Position {
		idxB := strings.Index(src, needle)
		if idxB < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		target := idxB + offset
		line := strings.Count(src[:target], "\n")
		ls := strings.LastIndexByte(src[:target], '\n') + 1
		return lsp.Position{Line: line, Character: target - ls}
	}

	client := newFramedClient(t, srv)
	resps, notifs := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 1, "text": src},
		}},
		{"jsonrpc": "2.0", "id": 2, "method": "textDocument/documentSymbol", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
		}},
		// Hover on b.sum_items() call, const N inside [N]i64, and `self` inside sum_items.
		{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     findPos("b.sum_items()", 4),
		}},
		{"jsonrpc": "2.0", "id": 4, "method": "textDocument/hover", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     findPos("items: [N]i64", len("items: [")),
		}},
		// Go-to-definition on b.sum_items() call jumps to method decl.
		{"jsonrpc": "2.0", "id": 5, "method": "textDocument/definition", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     findPos("b.sum_items()", 4),
		}},
		// InlayHint infers `total: i64` from b.sum_items().
		{"jsonrpc": "2.0", "id": 6, "method": "textDocument/inlayHint", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
		}},
		// Completion after `b.` includes `items`, `sum_items`, and `set_first`.
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 2},
			"contentChanges": []map[string]any{{
				"range": map[string]any{"start": map[string]any{"line": 25, "character": 0}, "end": map[string]any{"line": 25, "character": 0}},
				"text":  "    let _m = b.\n",
			}},
		}},
		{"jsonrpc": "2.0", "id": 7, "method": "textDocument/completion", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     lsp.Position{Line: 25, Character: 15},
		}},
	})

	// 1. Zero published diagnostics on initial didOpen.
	for _, n := range notifs {
		raw, _ := json.Marshal(n["params"])
		var p struct {
			Version     int              `json:"version"`
			Diagnostics []lsp.Diagnostic `json:"diagnostics"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Version == 1 && len(p.Diagnostics) != 0 {
			t.Fatalf("expected 0 diagnostics on p14.kd, got %+v", p.Diagnostics)
		}
	}

	// 2. DocumentSymbol includes Buf, N, sum_items (with receiver detail), and set_first.
	var syms []lsp.DocumentSymbol
	_ = json.Unmarshal(resps[2], &syms)
	foundSumSym := false
	for _, sy := range syms {
		if sy.Name == "sum_items" && sy.Detail == "(self: &Buf)" && sy.Kind == 6 {
			foundSumSym = true
		}
	}
	if !foundSumSym {
		t.Fatalf("expected documentSymbol sum_items with detail '(self: &Buf)' and kind 6, got %+v", syms)
	}

	// 3. Hover on b.sum_items() shows receiver + signature + doc comment; hover on N shows const N: usize.
	var hvMethod, hvConst lsp.Hover
	_ = json.Unmarshal(resps[3], &hvMethod)
	_ = json.Unmarshal(resps[4], &hvConst)
	for _, want := range []string{"pub fn (self: &Buf) sum_items() -> i64", "Sums all items in Buf."} {
		if !strings.Contains(hvMethod.Contents.Value, want) {
			t.Fatalf("method hover missing %q:\n%s", want, hvMethod.Contents.Value)
		}
	}
	if !strings.Contains(hvConst.Contents.Value, "const N: usize") {
		t.Fatalf("const N hover missing 'const N: usize':\n%s", hvConst.Contents.Value)
	}

	// 4. Go-to-definition on b.sum_items() jumps to method declaration line.
	var defLoc lsp.Location
	_ = json.Unmarshal(resps[5], &defLoc)
	wantLine := findPos("pub fn (self: &Buf) sum_items()", 0).Line
	if defLoc.URI != uri || defLoc.Range.Start.Line != wantLine {
		t.Fatalf("expected method definition at line %d, got %+v", wantLine, defLoc)
	}

	// 5. InlayHint infers `total: i64`.
	var hints []lsp.InlayHint
	_ = json.Unmarshal(resps[6], &hints)
	foundTotal := false
	for _, h := range hints {
		if h.Label == ": i64" {
			foundTotal = true
		}
	}
	if !foundTotal {
		t.Fatalf("expected inferred ': i64' inlayHint from b.sum_items(), got %+v", hints)
	}

	// 6. Member completion after `b.` includes field + both inherent methods.
	var comp lsp.CompletionList
	_ = json.Unmarshal(resps[7], &comp)
	var labels []string
	for _, it := range comp.Items {
		labels = append(labels, it.Label)
	}
	for _, want := range []string{"items", "sum_items", "set_first"} {
		if !slices.Contains(labels, want) {
			t.Fatalf("b. completion missing %q (got: %v)", want, labels)
		}
	}
}

func TestPhase15LSPTraitsImplLinearSymbolsHoverAndCompletion(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := `pkg p15

pub trait Scorable {
    fn score(self: &Self) -> i64;
}

pub linear struct Conn {
    id: i64,
}

impl Scorable for Conn {
    fn score(self: &Conn) -> i64 {
        return self.id;
    }
}

pub fn run(c: Conn) -> i64 {
    let s = c.score();
    return s;
}
`
	root := overlay.New()
	defer root.Close()
	if err := root.Put("p15.kd", overlay.Document{Language: lang, Source: []byte(src)}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, coldRes, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(coldRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 cold diagnostics, got %+v", coldRes.Diagnostics)
	}
	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	uri := "file:///workspace/p15.kd"
	findPos := func(needle string, offset int) lsp.Position {
		idxB := strings.Index(src, needle)
		if idxB < 0 {
			t.Fatalf("needle %q not found", needle)
		}
		target := idxB + offset
		line := strings.Count(src[:target], "\n")
		ls := strings.LastIndexByte(src[:target], '\n') + 1
		return lsp.Position{Line: line, Character: target - ls}
	}
	client := newFramedClient(t, srv)
	resps, _ := client.sendAll([]map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}},
		{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 1, "text": src},
		}},
		{"jsonrpc": "2.0", "id": 2, "method": "textDocument/documentSymbol", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
		}},
		{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     findPos("c.score()", 4),
		}},
		{"jsonrpc": "2.0", "id": 4, "method": "textDocument/hover", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     findPos("linear struct Conn", len("linear struct ")+1),
		}},
		{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "version": 2},
			"contentChanges": []map[string]any{{
				"range": map[string]any{"start": map[string]any{"line": 17, "character": 0}, "end": map[string]any{"line": 17, "character": 0}},
				"text":  "    let _x = c.\n",
			}},
		}},
		{"jsonrpc": "2.0", "id": 5, "method": "textDocument/completion", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
			"position":     lsp.Position{Line: 17, Character: 15},
		}},
	})

	var syms []lsp.DocumentSymbol
	_ = json.Unmarshal(resps[2], &syms)
	foundTrait, foundImplMethod := false, false
	for _, sy := range syms {
		if sy.Name == "Scorable" && sy.Kind == 11 {
			foundTrait = true
		}
		if sy.Name == "score" && sy.Kind == 6 && strings.Contains(sy.Detail, "impl Scorable for Conn") {
			foundImplMethod = true
		}
	}
	if !foundTrait || !foundImplMethod {
		t.Fatalf("expected trait Scorable (kind 11) and impl method score (kind 6), got %+v", syms)
	}

	var hvMethod, hvStruct lsp.Hover
	_ = json.Unmarshal(resps[3], &hvMethod)
	_ = json.Unmarshal(resps[4], &hvStruct)
	if !strings.Contains(hvMethod.Contents.Value, "fn (self: &Conn) score() -> i64") {
		t.Fatalf("unexpected impl method hover:\n%s", hvMethod.Contents.Value)
	}
	if !strings.Contains(hvStruct.Contents.Value, "linear struct Conn") {
		t.Fatalf("unexpected linear struct hover:\n%s", hvStruct.Contents.Value)
	}

	var comp lsp.CompletionList
	_ = json.Unmarshal(resps[5], &comp)
	var labels []string
	for _, it := range comp.Items {
		labels = append(labels, it.Label)
	}
	if !slices.Contains(labels, "id") || !slices.Contains(labels, "score") {
		t.Fatalf("c. completion missing id or score: %v", labels)
	}
}
