package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func callRPC(t *testing.T, srv *Server, id int, method string, params any) RPCResponse {
	t.Helper()
	var pb json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		pb = b
	}
	raw, err := json.Marshal(RPCRequest{
		JSONRPC: "2.0",
		ID:      json.RawMessage(fmt.Sprintf("%d", id)),
		Method:  method,
		Params:  pb,
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	respBytes, has := srv.HandleMessage(raw)
	if !has {
		t.Fatalf("expected response for %s", method)
	}
	var resp RPCResponse
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("unmarshal response for %s: %v\nraw=%s", method, err, string(respBytes))
	}
	return resp
}

func decodeToolJSON(t *testing.T, resp RPCResponse) (ToolCallResult, map[string]any) {
	t.Helper()
	if resp.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", resp.Error)
	}
	b, _ := json.Marshal(resp.Result)
	var tr ToolCallResult
	if err := json.Unmarshal(b, &tr); err != nil {
		t.Fatalf("unmarshal ToolCallResult: %v", err)
	}
	if len(tr.Content) == 0 {
		t.Fatalf("empty tool content: %+v", tr)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(tr.Content[0].Text), &obj); err != nil {
		t.Fatalf("tool content is not JSON: %v\ntext=%s", err, tr.Content[0].Text)
	}
	return tr, obj
}

func TestMCPStdioBothFramingsInitializeToolsResourcesPrompts(t *testing.T) {
	srv := NewServer(Options{
		WorkspaceDir: filepath.Join(".."),
	})

	// 1. Newline-delimited stdio session.
	var inBuf bytes.Buffer
	inBuf.WriteString(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"test"}}}` + "\n")
	inBuf.WriteString(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n")
	inBuf.WriteString(`{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n")
	inBuf.WriteString(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}` + "\n")
	inBuf.WriteString(`{"jsonrpc":"2.0","id":4,"method":"resources/list"}` + "\n")
	inBuf.WriteString(`{"jsonrpc":"2.0","id":5,"method":"prompts/list"}` + "\n")
	var outBuf bytes.Buffer
	if err := srv.ServeStdio(&inBuf, &outBuf); err != nil {
		t.Fatalf("ServeStdio newline: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 newline responses (notification silent), got %d:\n%s", len(lines), outBuf.String())
	}
	var initResp RPCResponse
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil {
		t.Fatal(err)
	}
	initRes, _ := initResp.Result.(map[string]any)
	if initRes["protocolVersion"] != ProtocolVersion {
		t.Fatalf("protocolVersion mismatch: %+v", initRes)
	}

	// Verify all 22 tools expose valid JSON Schema objects.
	var toolsResp RPCResponse
	if err := json.Unmarshal([]byte(lines[2]), &toolsResp); err != nil {
		t.Fatal(err)
	}
	toolsBytes, _ := json.Marshal(toolsResp.Result)
	var toolList struct {
		Tools []ToolDef `json:"tools"`
	}
	if err := json.Unmarshal(toolsBytes, &toolList); err != nil {
		t.Fatal(err)
	}
	if len(toolList.Tools) != 22 {
		t.Fatalf("expected 22 registered tools, got %d", len(toolList.Tools))
	}
	seenTools := make(map[string]bool, len(toolList.Tools))
	for _, td := range toolList.Tools {
		seenTools[td.Name] = true
		var schema map[string]any
		if err := json.Unmarshal(td.InputSchema, &schema); err != nil || schema["type"] != "object" {
			t.Fatalf("tool %q has invalid JSON Schema: %s", td.Name, string(td.InputSchema))
		}
	}
	for _, want := range []string{"kuda_lint", "kuda_audit", "kuda_miri", "kuda_abi", "kuda_fix", "kuda_k8s_emit"} {
		if !seenTools[want] {
			t.Fatalf("expected %s in registered tools list", want)
		}
	}

	// Verify all 8 embedded kuda://stdlib/* resources are listed (incl. turboquant).
	var resResp RPCResponse
	if err := json.Unmarshal([]byte(lines[3]), &resResp); err != nil {
		t.Fatal(err)
	}
	resBytes, _ := json.Marshal(resResp.Result)
	var resList struct {
		Resources []ResourceDef `json:"resources"`
	}
	if err := json.Unmarshal(resBytes, &resList); err != nil {
		t.Fatal(err)
	}
	var stdlibURIs []string
	hasTurboQuant := false
	for _, r := range resList.Resources {
		if strings.HasPrefix(r.URI, "kuda://stdlib/") {
			stdlibURIs = append(stdlibURIs, r.URI)
			if r.URI == "kuda://stdlib/turboquant" {
				hasTurboQuant = true
			}
		}
	}
	if len(stdlibURIs) < 8 || !hasTurboQuant {
		t.Fatalf("expected >=8 kuda://stdlib/* resources incl. turboquant, got %d: %v", len(stdlibURIs), stdlibURIs)
	}
	tqRes := callRPC(t, srv, 19, "resources/read", map[string]string{"uri": "kuda://stdlib/turboquant"})
	if tqRes.Error != nil || !strings.Contains(string(mustMarshal(tqRes.Result)), "turboquant") {
		t.Fatalf("kuda://stdlib/turboquant read failed: %+v", tqRes)
	}

	// 2. Content-Length framing session.
	msg1 := `{"jsonrpc":"2.0","id":10,"method":"ping"}`
	msg2 := `{"jsonrpc":"2.0","id":11,"method":"resources/read","params":{"uri":"kuda://stdlib/core"}}`
	var clIn, clOut bytes.Buffer
	fmt.Fprintf(&clIn, "Content-Length: %d\r\n\r\n%s", len(msg1), msg1)
	fmt.Fprintf(&clIn, "Content-Length: %d\r\n\r\n%s", len(msg2), msg2)
	if err := srv.ServeStdio(&clIn, &clOut); err != nil {
		t.Fatalf("ServeStdio Content-Length: %v", err)
	}
	br := bufio.NewReader(&clOut)
	body1, fr1, err := readFrame(br)
	if err != nil || fr1 != FramingContentLength || !strings.Contains(string(body1), `"id":10`) {
		t.Fatalf("Content-Length response 1 mismatch: fr=%d err=%v body=%s", fr1, err, string(body1))
	}
	body2, fr2, err := readFrame(br)
	if err != nil || fr2 != FramingContentLength || !strings.Contains(string(body2), "kuda://stdlib/core") {
		t.Fatalf("Content-Length response 2 mismatch: fr=%d err=%v body=%s", fr2, err, string(body2))
	}

	// Verify kuda://diagnostics and kuda://spec resources.
	diagRes := callRPC(t, srv, 20, "resources/read", map[string]string{"uri": "kuda://diagnostics"})
	if diagRes.Error != nil || !strings.Contains(string(mustMarshal(diagRes.Result)), "KD3") {
		t.Fatalf("kuda://diagnostics failed: %+v", diagRes)
	}
	specRes := callRPC(t, srv, 21, "resources/read", map[string]string{"uri": "kuda://spec"})
	if specRes.Error != nil || !strings.Contains(string(mustMarshal(specRes.Result)), "Kuda") {
		t.Fatalf("kuda://spec failed: %+v", specRes)
	}

	// Verify prompts/get for all 4 prompts.
	for i, tc := range []struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}{
		{"port-cobol-to-kuda", map[string]string{"path": "ledger.cob", "rounding": "half_even"}},
		{"write-verified-cell", map[string]string{"purpose": "hash packets"}},
		{"audit-capabilities", map[string]string{"target": "examples/hello_cell.kd"}},
		{"build-kdm-page", map[string]string{"purpose": "counter dashboard", "interactive": "true"}},
	} {
		pr := callRPC(t, srv, 30+i, "prompts/get", tc)
		if pr.Error != nil || !strings.Contains(string(mustMarshal(pr.Result)), "messages") {
			t.Fatalf("prompts/get %s failed: %+v", tc.Name, pr)
		}
	}
}

func TestMCPAllLiveToolCalls(t *testing.T) {
	tmp := t.TempDir()
	srv := NewServer(Options{
		WorkspaceDir: filepath.Join(".."),
		DoctorFunc: func() (any, error) {
			return map[string]any{"ok": true, "injected": true}, nil
		},
		DiagLookupFunc: func(code string) (any, bool) {
			if code == "KD4201" {
				return map[string]any{"code": "KD4201", "injected": true, "title": "Capability Escalation"}, true
			}
			return nil, false
		},
	})

	const sampleKD = `pkg mcp_demo

@wire(size = 8, align = 4)
pub struct Pair {
    pub a: u32le,
    pub b: u32le,
}

@target(wasm32)
pub fn add_pair(x: u32, y: u32) -> u32 {
    return x + y;
}

test "pair math" {
    let s = add_pair(2, 3);
    assert(s == 5);
}
`
	// 1. kuda_check (clean & error)
	_, chk := decodeToolJSON(t, callRPC(t, srv, 1, "tools/call", map[string]any{
		"name":      "kuda_check",
		"arguments": map[string]any{"source": sampleKD, "filename": "demo.kd"},
	}))
	if chk["clean"] != true {
		t.Fatalf("expected clean kuda_check, got %+v", chk)
	}
	_, badChk := decodeToolJSON(t, callRPC(t, srv, 2, "tools/call", map[string]any{
		"name":      "kuda_check",
		"arguments": map[string]any{"source": "pkg bad\npub fn f() -> u32 { let x = ; }\n"},
	}))
	if badChk["clean"] != false {
		t.Fatalf("expected failing kuda_check on syntax error, got %+v", badChk)
	}

	// 2. kuda_fmt
	_, fmtRes := decodeToolJSON(t, callRPC(t, srv, 3, "tools/call", map[string]any{
		"name":      "kuda_fmt",
		"arguments": map[string]any{"source": "pkg  fmt_test\npub   fn  hi()->u32{return 1;}\n"},
	}))
	if fmtRes["ok"] != true || fmtRes["changed"] != true {
		t.Fatalf("unexpected kuda_fmt result: %+v", fmtRes)
	}

	// 3. kuda_explain
	_, expRes := decodeToolJSON(t, callRPC(t, srv, 4, "tools/call", map[string]any{
		"name":      "kuda_explain",
		"arguments": map[string]any{"source": sampleKD, "filename": "demo.kd", "line": 4},
	}))
	if !strings.Contains(fmt.Sprint(expRes["explain"]), "Pair") {
		t.Fatalf("unexpected kuda_explain result: %+v", expRes)
	}

	// 4. kuda_acid_inspect
	_, acidRes := decodeToolJSON(t, callRPC(t, srv, 5, "tools/call", map[string]any{
		"name":      "kuda_acid_inspect",
		"arguments": map[string]any{"source": sampleKD, "filename": "demo.kd", "line": 10},
	}))
	if acidRes["symbol"] != "mcp_demo::add_pair" {
		t.Fatalf("unexpected kuda_acid_inspect result: %+v", acidRes)
	}

	// 5. kuda_build (wasm32 + js)
	tr, bld := decodeToolJSON(t, callRPC(t, srv, 6, "tools/call", map[string]any{
		"name":      "kuda_build",
		"arguments": map[string]any{"source": sampleKD, "target": "wasm32", "out_dir": filepath.Join(tmp, "wasm")},
	}))
	if tr.IsError || bld["target"] != "wasm32" || bld["bytes"].(float64) == 0 {
		t.Fatalf("unexpected kuda_build wasm32 result: %+v (err=%v)", bld, tr.IsError)
	}

	// 6. kuda_test & kuda_verify (including Lean 4 export)
	tr, tst := decodeToolJSON(t, callRPC(t, srv, 7, "tools/call", map[string]any{
		"name":      "kuda_test",
		"arguments": map[string]any{"source": sampleKD, "filename": "demo.kd"},
	}))
	if tr.IsError || tst["ok"] != true {
		t.Fatalf("unexpected kuda_test result: %+v", tst)
	}
	leanDir := filepath.Join(tmp, "lean")
	tr, ver := decodeToolJSON(t, callRPC(t, srv, 8, "tools/call", map[string]any{
		"name":      "kuda_verify",
		"arguments": map[string]any{"source": sampleKD, "include_tests": true, "emit_lean_dir": leanDir},
	}))
	if tr.IsError || ver["ok"] != true || ver["lean_file"] == "" {
		t.Fatalf("unexpected kuda_verify result: %+v", ver)
	}

	// 7. kuda_arb_verify & kuda_arb_compile
	const arbPolicy = `policy demo_gate {
    feature tx from "payments" {
        amount: decimal<currency>
        risk: number
    }
    rule deny_high priority 100 {
        when { tx.amount > $1000.00 and tx.risk >= 80 }
        then deny { reason: "high_risk" }
    }
    rule allow_ok priority 10 {
        when { tx.amount <= $1000.00 }
        then allow { reason: "ok" }
    }
}
`
	tr, arbV := decodeToolJSON(t, callRPC(t, srv, 9, "tools/call", map[string]any{
		"name":      "kuda_arb_verify",
		"arguments": map[string]any{"source": arbPolicy, "filename": "demo_gate.arb"},
	}))
	if tr.IsError || arbV["ok"] != true {
		t.Fatalf("unexpected kuda_arb_verify result: %+v", arbV)
	}
	tr, arbC := decodeToolJSON(t, callRPC(t, srv, 10, "tools/call", map[string]any{
		"name":      "kuda_arb_compile",
		"arguments": map[string]any{"source": arbPolicy, "skip_c23_binary": true, "pure_go_only": true},
	}))
	if tr.IsError || arbC["ok"] != true || arbC["wasm_raw_bytes"].(float64) == 0 {
		t.Fatalf("unexpected kuda_arb_compile result: %+v", arbC)
	}

	// 8. kuda_port_legacy (COBOL)
	const cobolSrc = `       IDENTIFICATION DIVISION.
       PROGRAM-ID. LEDGER01.
       DATA DIVISION.
       WORKING-STORAGE SECTION.
       01 WS-BAL PIC S9(7)V99 COMP-3 VALUE 100.00.
       01 WS-AMT PIC S9(7)V99 COMP-3 VALUE 25.00.
       PROCEDURE DIVISION.
           ADD WS-AMT TO WS-BAL.
           STOP RUN.
`
	tr, portRes := decodeToolJSON(t, callRPC(t, srv, 11, "tools/call", map[string]any{
		"name":      "kuda_port_legacy",
		"arguments": map[string]any{"language": "cobol", "source": cobolSrc, "filename": "ledger01.cob"},
	}))
	if tr.IsError || !strings.Contains(fmt.Sprint(portRes["kuda_source"]), "Dec128") {
		t.Fatalf("unexpected kuda_port_legacy result: %+v (err=%v)", portRes, tr.IsError)
	}

	// 9. Injected kuda_explain_error & kuda_doctor
	_, errDoc := decodeToolJSON(t, callRPC(t, srv, 12, "tools/call", map[string]any{
		"name":      "kuda_explain_error",
		"arguments": map[string]any{"code": "kd4201"},
	}))
	if errDoc["injected"] != true {
		t.Fatalf("expected injected diag lookup, got %+v", errDoc)
	}
	_, docRes := decodeToolJSON(t, callRPC(t, srv, 13, "tools/call", map[string]any{
		"name":      "kuda_doctor",
		"arguments": map[string]any{},
	}))
	if docRes["injected"] != true {
		t.Fatalf("expected injected doctor result, got %+v", docRes)
	}

	// 10. Fallback kuda_explain_error & kuda_doctor + error codes.
	plain := NewServer(Options{})
	_, fbDoc := decodeToolJSON(t, callRPC(t, plain, 14, "tools/call", map[string]any{
		"name":      "kuda_explain_error",
		"arguments": map[string]any{"code": "KD3003"},
	}))
	if fbDoc["category"] != "memory-safety" {
		t.Fatalf("unexpected fallback diag doc: %+v", fbDoc)
	}
	for i, code := range []string{"KD2701", "KD2702", "KD2703"} {
		_, d := decodeToolJSON(t, callRPC(t, plain, 170+i, "tools/call", map[string]any{
			"name":      "kuda_explain_error",
			"arguments": map[string]any{"code": code},
		}))
		if d["category"] != "fsm" || d["code"] != code {
			t.Fatalf("unexpected fallback doc for %s: %+v", code, d)
		}
	}
	for i, code := range []string{"KD6000", "KD6001", "KD6002", "KD6003", "KD6004", "KD6005", "KD6006", "KD6007", "KD6008"} {
		_, d := decodeToolJSON(t, callRPC(t, plain, 180+i, "tools/call", map[string]any{
			"name":      "kuda_explain_error",
			"arguments": map[string]any{"code": code},
		}))
		if d["category"] != "kdm" || d["code"] != code {
			t.Fatalf("unexpected fallback doc for %s: %+v", code, d)
		}
	}
	_, fbDoctor := decodeToolJSON(t, callRPC(t, plain, 15, "tools/call", map[string]any{
		"name":      "kuda_doctor",
		"arguments": map[string]any{},
	}))
	if fbDoctor["protocol"] != ProtocolVersion {
		t.Fatalf("unexpected fallback doctor: %+v", fbDoctor)
	}
	if r := callRPC(t, plain, 16, "tools/call", map[string]any{"name": "no_such_tool"}); r.Error == nil || r.Error.Code != CodeMethodNotFound {
		t.Fatalf("expected -32601 for unknown tool, got %+v", r)
	}
	if r := callRPC(t, plain, 17, "no/method", nil); r.Error == nil || r.Error.Code != CodeMethodNotFound {
		t.Fatalf("expected -32601 for unknown method, got %+v", r)
	}
	malformed, has := plain.HandleMessage([]byte("{bad json"))
	if !has || !strings.Contains(string(malformed), "-32700") {
		t.Fatalf("expected -32700 parse error, got %s", string(malformed))
	}

	// 12. Kuda Markup (.kdm) tools: kuda_kdm_check (clean + KD6001), kuda_kdm_build (static 0 B + @island < 2 KiB), and kuda_fmt on .kdm.
	const staticKDM = `package docs_page;
pub component Home() {
  <main class="shell">
    <h1>Hello Kuda Markup</h1>
    <Link href="/about" prefetch="hover" transition>About</Link>
    <Slot />
    <style>.shell { padding: 1rem; }</style>
  </main>
}
`
	const badKDM = `package bad_page;
pub component Bad() {
  <button onclick="alert(1)">Boom</button>
}
`
	const islandKDM = `package counter_app;
@island component Counter(initial: i64) uses /dom/counter:rw {
  signal count: i64 = initial;
  derived doubled: i64 = count * 2;
  fn inc() {
    count = count + 1;
  }
  <section class="counter">
    <p>{count}</p>
    <div><span>{doubled}</span></div>
    <button @click={inc}>+</button>
  </section>
}
`
	_, kdmOk := decodeToolJSON(t, callRPC(t, srv, 200, "tools/call", map[string]any{
		"name":      "kuda_kdm_check",
		"arguments": map[string]any{"source": staticKDM, "filename": "home.kdm"},
	}))
	if kdmOk["clean"] != true {
		t.Fatalf("expected clean kuda_kdm_check, got %+v", kdmOk)
	}
	_, kdmBad := decodeToolJSON(t, callRPC(t, srv, 201, "tools/call", map[string]any{
		"name":      "kuda_kdm_check",
		"arguments": map[string]any{"source": badKDM, "filename": "bad.kdm"},
	}))
	if kdmBad["has_errors"] != true || !strings.Contains(fmt.Sprint(kdmBad["rendered"]), "KD6001") {
		t.Fatalf("expected KD6001 from kuda_kdm_check, got %+v", kdmBad)
	}
	tr, kdmStatic := decodeToolJSON(t, callRPC(t, srv, 202, "tools/call", map[string]any{
		"name":      "kuda_kdm_build",
		"arguments": map[string]any{"source": staticKDM, "filename": "home.kdm", "title": "Docs"},
	}))
	if tr.IsError || kdmStatic["client_wasm_bytes"].(float64) != 0 || kdmStatic["client_js_bytes"].(float64) != 0 {
		t.Fatalf("static .kdm must emit 0 client JS/WASM bytes, got %+v (err=%v)", kdmStatic, tr.IsError)
	}
	if !strings.Contains(fmt.Sprint(kdmStatic["csp_header"]), "script-src 'none'") {
		t.Fatalf("expected strict script-src 'none' CSP on static .kdm, got %+v", kdmStatic)
	}
	kdmOutDir := filepath.Join(tmp, "kdm_dist")
	tr, kdmIsl := decodeToolJSON(t, callRPC(t, srv, 203, "tools/call", map[string]any{
		"name":      "kuda_kdm_build",
		"arguments": map[string]any{"source": islandKDM, "filename": "counter.kdm", "component": "Counter", "title": "Counter", "out_dir": kdmOutDir},
	}))
	if tr.IsError || kdmIsl["client_wasm_bytes"].(float64) <= 0 || kdmIsl["client_wasm_bytes"].(float64) >= 2048 {
		t.Fatalf("expected @island .kdm wasm in (0, 2048), got %+v (err=%v)", kdmIsl, tr.IsError)
	}
	if !strings.Contains(fmt.Sprint(kdmIsl["sri_hashes"]), "sha384-") {
		t.Fatalf("expected sha384 SRI hash in kuda_kdm_build, got %+v", kdmIsl)
	}
	_, kdmFmt := decodeToolJSON(t, callRPC(t, srv, 204, "tools/call", map[string]any{
		"name":      "kuda_fmt",
		"arguments": map[string]any{"source": "package p;\npub component C(){<div>hi</div>}\n", "filename": "c.kdm"},
	}))
	if kdmFmt["ok"] != true || !strings.Contains(fmt.Sprint(kdmFmt["formatted"]), "pub component C()") {
		t.Fatalf("unexpected kuda_fmt .kdm result: %+v", kdmFmt)
	}

	// 13. kuda_kdm_verify on clean verified Checkout (21 states, Lean CST valid, sha384- bound) and buggy empty-cart Checkout (KD6008 trace).
	const verifiedCheckout = `package shop;
@island pub component Checkout() uses /dom/checkout:rw {
  signal step: i64 = 0;
  signal items: i64 = 1;
  signal locked: bool = false;
  derived total_cents: i64 = items * 1500;
  derived can_submit: bool = step == 0 && items > 0 && !locked;

  @invariant(step >= 0 && step <= 3)
  @invariant(items >= 0 && items <= 5)
  @invariant(step != 1 || locked)
  @invariant(step != 2 || items > 0)
  @eventually(step == 0 || step == 2 || step == 3)
  @fair(on_ok)
  @fair(on_err)

  @requires(step == 0 && items < 5)
  @ensures(items == old(items) + 1)
  fn add_item() { items = items + 1; }
  @requires(step == 0 && items > 0)
  @ensures(items == old(items) - 1)
  fn remove_item() { items = items - 1; }
  fn submit() { if (!locked && step == 0 && items > 0) { locked = true; step = 1; } }
  fn on_ok() { if (step == 1) { locked = false; step = 2; } }
  fn on_err() { if (step == 1) { locked = false; step = 3; } }
  fn retry() { if (step == 3) { locked = false; step = 0; } }
  fn reset() { if (step == 2) { locked = false; items = 1; step = 0; } }

  <div class="checkout">
    <output>{step}</output>
    <span>{items}</span>
    <span>{total_cents}</span>
    <span>{locked}</span>
    <button type="button" @click={add_item}>Add</button>
    <button type="button" @click={remove_item}>Remove</button>
    <button type="button" @click={submit}>Pay</button>
    <button type="button" @click={reset}>Reset</button>
  </div>
}
`
	buggyCheckout := strings.ReplaceAll(verifiedCheckout, "if (!locked && step == 0 && items > 0)", "if (!locked && step == 0)")

	tr, kvOK := decodeToolJSON(t, callRPC(t, srv, 210, "tools/call", map[string]any{
		"name":      "kuda_kdm_verify",
		"arguments": map[string]any{"source": verifiedCheckout, "filename": "checkout.kdm", "bind_wasm": true, "include_artifacts": true},
	}))
	if tr.IsError || kvOK["verified"] != true {
		t.Fatalf("expected verified=true from kuda_kdm_verify, got %+v (err=%v)", kvOK, tr.IsError)
	}
	compsOK := kvOK["components"].([]any)
	c0 := compsOK[0].(map[string]any)
	if c0["states_explored"].(float64) != 21 || c0["lean_cst_valid"] != true || !strings.HasPrefix(fmt.Sprint(c0["wasm_sri"]), "sha384-") {
		t.Fatalf("unexpected verified Checkout proof: %+v", c0)
	}
	if !strings.Contains(fmt.Sprint(c0["tla_source"]), "MODULE") || !strings.Contains(fmt.Sprint(c0["lean_source"]), "theorem") {
		t.Fatalf("expected TLA+ and Lean 4 artifacts when include_artifacts=true")
	}

	tr, kvBad := decodeToolJSON(t, callRPC(t, srv, 211, "tools/call", map[string]any{
		"name":      "kuda_kdm_verify",
		"arguments": map[string]any{"source": buggyCheckout, "filename": "buggy.kdm"},
	}))
	if tr.IsError || kvBad["verified"] != false {
		t.Fatalf("expected verified=false on buggy Checkout, got %+v", kvBad)
	}
	badJSON := fmt.Sprint(kvBad["components"])
	for _, want := range []string{"remove_item", "submit", "on_ok"} {
		if !strings.Contains(badJSON, want) {
			t.Fatalf("expected counterexample trace to contain %q, got: %s", want, badJSON)
		}
	}

	// 14. kuda_eos_verify: clean pipeline with compile_all + include_lean, VRAM oversubscription caught, and syntax error.
	const sampleEOS = `
@budget(vram = 64MiB)
param docs: q4[64, 128] @weight("weights/docs") @frozen
param proj: q8[128, 128] @weight("weights/proj") @frozen

pipeline score(query: f16[128]) -> f32[64] {
    let norm_q = rms_norm(query, proj, 1e-5)
    let scores = cosine(norm_q, docs)
    return scores
}
`
	tr, eosOK := decodeToolJSON(t, callRPC(t, srv, 220, "tools/call", map[string]any{
		"name": "kuda_eos_verify",
		"arguments": map[string]any{
			"source":            sampleEOS,
			"filename":          "score.eos",
			"vram_budget_bytes": 67108864,
			"compile_all":       true,
			"include_lean":      true,
		},
	}))
	if tr.IsError || eosOK["verified"] != true || eosOK["lean_cst_valid"] != true {
		t.Fatalf("expected verified=true and lean_cst_valid=true from kuda_eos_verify, got %+v (err=%v)", eosOK, tr.IsError)
	}
	if eosOK["lean_theorem_count"].(float64) <= 0 || !strings.Contains(fmt.Sprint(eosOK["lean_source"]), "theorem") {
		t.Fatalf("expected non-empty Lean 4 theorems from kuda_eos_verify, got %+v", eosOK)
	}
	if len(eosOK["pipelines"].([]any)) != 1 || len(eosOK["errors"].([]any)) != 0 {
		t.Fatalf("unexpected pipelines/errors from kuda_eos_verify: %+v", eosOK)
	}
	vramEst := eosOK["vram_estimate"].(map[string]any)
	if vramEst["total_bytes"].(float64) <= 0 || vramEst["within_budget"] != true {
		t.Fatalf("unexpected vram_estimate: %+v", vramEst)
	}
	tgts := eosOK["targets"].(map[string]any)
	for _, k := range []string{"cuda_ptx_bytes", "metal_msl_bytes", "vulkan_glsl_bytes", "webgpu_wgsl_bytes", "webgl2_gather_bytes", "c23_source_bytes", "gopkg_bytes", "wasm32_bytes"} {
		if tgts[k].(float64) <= 0 {
			t.Fatalf("expected %s > 0 in kuda_eos_verify compile_all output, got %+v", k, tgts)
		}
	}

	tr, eosOver := decodeToolJSON(t, callRPC(t, srv, 221, "tools/call", map[string]any{
		"name": "kuda_eos_verify",
		"arguments": map[string]any{
			"source":            sampleEOS,
			"filename":          "score.eos",
			"vram_budget_bytes": 1024,
		},
	}))
	if tr.IsError || eosOver["verified"] != false {
		t.Fatalf("expected verified=false on VRAM oversubscription, got %+v (err=%v)", eosOver, tr.IsError)
	}
	if !strings.Contains(strings.ToLower(fmt.Sprint(eosOver["errors"])), "vram") {
		t.Fatalf("expected VRAM violation error, got %+v", eosOver["errors"])
	}

	tr, eosBad := decodeToolJSON(t, callRPC(t, srv, 222, "tools/call", map[string]any{
		"name":      "kuda_eos_verify",
		"arguments": map[string]any{"source": "pipeline broken( {\n", "filename": "broken.eos"},
	}))
	if !tr.IsError || eosBad["verified"] != false {
		t.Fatalf("expected parse error result on malformed .eos, got %+v (err=%v)", eosBad, tr.IsError)
	}

	// 15. kuda_lint: Watch-Outs KD7001/KD7003/KD7004 negative + clean, .kdm, path, and repo arch audit.
	const badLintKD = `pkg bad_watchouts
pub cap Wide at "/a/b/c/d" {
    file "c1": ctl u32,
    file "c2": ctl u32,
}
pub fn gpu_loop() -> i32 uses /gpu/buf:rw {
    let fd: Fid = plan9::open("/gpu/buf/0", 2);
    for i in 0..4 {
        plan9::write(fd, "px");
    }
    plan9::clunk(fd);
    return 0;
}
@grad
pub fn pure_memfs(x: f64) -> f64 {
    let fd: Fid = memfs::open("/tmp/x", 0);
    p9::clunk(fd);
    return x;
}
`
	tr, lintBad := decodeToolJSON(t, callRPC(t, srv, 230, "tools/call", map[string]any{
		"name":      "kuda_lint",
		"arguments": map[string]any{"mode": "kd", "source": badLintKD, "filename": "bad.kd"},
	}))
	if tr.IsError || lintBad["passed"] != false || lintBad["mode"] != "kd" {
		t.Fatalf("expected failing kuda_lint kd result, got %+v (err=%v)", lintBad, tr.IsError)
	}
	badFindings := fmt.Sprint(lintBad["findings"])
	for _, want := range []string{"KD7001", "KD7003", "KD7004"} {
		if !strings.Contains(badFindings, want) {
			t.Fatalf("expected %s in kuda_lint findings, got: %s", want, badFindings)
		}
	}

	const cleanLintKD = `pkg clean_watchouts
pub cap GpuSmall at "/gpu" {
    file "ctl": ctl u32,
    dir "buf": rw []u8,
}
pub fn batch() -> i32 uses /gpu/buf:rw {
    let fd: Fid = plan9::open("/gpu/buf/0", 2);
    plan9::write(fd, "frame");
    plan9::clunk(fd);
    return 0;
}
@grad
pub fn sq(x: f64) -> f64 {
    return x * x;
}
`
	tr, lintClean := decodeToolJSON(t, callRPC(t, srv, 231, "tools/call", map[string]any{
		"name":      "kuda_lint",
		"arguments": map[string]any{"mode": "kd", "source": cleanLintKD, "strict": true},
	}))
	if tr.IsError || lintClean["passed"] != true || lintClean["errors"].(float64) != 0 || lintClean["warnings"].(float64) != 0 {
		t.Fatalf("expected clean kuda_lint kd result, got %+v (err=%v)", lintClean, tr.IsError)
	}

	tr, lintKDM := decodeToolJSON(t, callRPC(t, srv, 232, "tools/call", map[string]any{
		"name":      "kuda_lint",
		"arguments": map[string]any{"mode": "kdm", "source": verifiedCheckout, "filename": "checkout.kdm", "strict": true},
	}))
	if tr.IsError || lintKDM["passed"] != true || lintKDM["mode"] != "kdm" {
		t.Fatalf("expected clean kuda_lint kdm result, got %+v (err=%v)", lintKDM, tr.IsError)
	}

	tr, lintPath := decodeToolJSON(t, callRPC(t, srv, 233, "tools/call", map[string]any{
		"name":      "kuda_lint",
		"arguments": map[string]any{"mode": "path", "path": "examples/verified_checkout.kdm", "strict": true},
	}))
	if tr.IsError || lintPath["passed"] != true || lintPath["files_checked"].(float64) != 1 {
		t.Fatalf("expected clean kuda_lint path result, got %+v (err=%v)", lintPath, tr.IsError)
	}

	tr, lintArch := decodeToolJSON(t, callRPC(t, plain, 234, "tools/call", map[string]any{
		"name":      "kuda_lint",
		"arguments": map[string]any{"mode": "arch", "path": ".."},
	}))
	if tr.IsError || lintArch["passed"] != true || lintArch["errors"].(float64) != 0 || lintArch["warnings"].(float64) != 0 || lintArch["files_checked"].(float64) < 20 {
		t.Fatalf("expected clean kuda_lint arch audit on repo root, got %+v (err=%v)", lintArch, tr.IsError)
	}

	// 10b. Enterprise systems MCP tools: kuda_audit, kuda_miri, kuda_abi, kuda_fix.
	tr, auditRes := decodeToolJSON(t, callRPC(t, srv, 240, "tools/call", map[string]any{
		"name":      "kuda_audit",
		"arguments": map[string]any{"path": "examples/workspace_demo"},
	}))
	if tr.IsError || auditRes["passed"] != true {
		t.Fatalf("expected clean kuda_audit on examples/workspace_demo, got %+v (err=%v)", auditRes, tr.IsError)
	}

	const miriSrc = `pkg miri_mcp
pub fn add_ok(a: i64, b: i64) -> i64 {
    return a + b;
}
pub fn div_bad(a: i64, b: i64) -> i64 {
    return a / b;
}
`
	tr, miriOK := decodeToolJSON(t, callRPC(t, plain, 241, "tools/call", map[string]any{
		"name":      "kuda_miri",
		"arguments": map[string]any{"source": miriSrc, "func": "add_ok", "args": []any{19, 23}},
	}))
	if tr.IsError || miriOK["passed"] != true || miriOK["value"].(float64) != 42 {
		t.Fatalf("expected kuda_miri add_ok == 42, got %+v (err=%v)", miriOK, tr.IsError)
	}
	tr, miriBad := decodeToolJSON(t, callRPC(t, plain, 242, "tools/call", map[string]any{
		"name":      "kuda_miri",
		"arguments": map[string]any{"source": miriSrc, "func": "div_bad", "args": []any{10, 0}},
	}))
	if tr.IsError || miriBad["passed"] != false || miriBad["ub_code"] != "KD8001" {
		t.Fatalf("expected kuda_miri div_bad to catch KD8001, got %+v (err=%v)", miriBad, tr.IsError)
	}

	const abiSrc = `pkg abi_mcp
@wire(size = 8, align = 4)
pub struct Pair {
    pub a: u32le,
    pub b: u32le,
}
pub fn sum_pair(p: Pair) -> u32 {
    return (p.a as u32) + (p.b as u32);
}
`
	tr, abiRes := decodeToolJSON(t, callRPC(t, plain, 243, "tools/call", map[string]any{
		"name":      "kuda_abi",
		"arguments": map[string]any{"source": abiSrc, "targets": []string{"c", "ts", "py", "lean"}},
	}))
	filesMap, _ := abiRes["files"].(map[string]any)
	if tr.IsError || abiRes["wire_layouts"].(float64) < 1 || len(filesMap) != 4 {
		t.Fatalf("expected 4 ABI files from kuda_abi, got %+v (err=%v)", abiRes, tr.IsError)
	}

	const badFixSrc = `pkg fix_mcp
pub fn oops() -> i32 uses /fs:ro {
    let x: i32 = "wrong";
    return x;
}
`
	tr, fixRes := decodeToolJSON(t, callRPC(t, plain, 244, "tools/call", map[string]any{
		"name":      "kuda_fix",
		"arguments": map[string]any{"source": badFixSrc, "verify": true},
	}))
	fixList, _ := fixRes["fixes"].([]any)
	if tr.IsError || fixRes["verified"] != false || len(fixList) == 0 {
		t.Fatalf("expected actionable fixes from kuda_fix, got %+v (err=%v)", fixRes, tr.IsError)
	}

	// 10b. kuda_k8s_emit (pure deny-all, networked CellPool, and KD4306 fail-closed /unsafe).
	const pureK8sSrc = `pkg pure_svc
pub fn answer() -> i32 {
    return 42;
}
`
	tr, k8sPure1 := decodeToolJSON(t, callRPC(t, plain, 245, "tools/call", map[string]any{
		"name":      "kuda_k8s_emit",
		"arguments": map[string]any{"source": pureK8sSrc, "name": "pure-svc"},
	}))
	if tr.IsError {
		t.Fatalf("kuda_k8s_emit pure failed: %+v", k8sPure1)
	}
	tr, k8sPure2 := decodeToolJSON(t, callRPC(t, plain, 246, "tools/call", map[string]any{
		"name":      "kuda_k8s_emit",
		"arguments": map[string]any{"source": pureK8sSrc, "name": "pure-svc"},
	}))
	if tr.IsError || k8sPure1["sha256"] != k8sPure2["sha256"] || k8sPure1["sha256"] == "" {
		t.Fatalf("expected deterministic sha256 from kuda_k8s_emit, got %v vs %v", k8sPure1["sha256"], k8sPure2["sha256"])
	}
	purePol, _ := k8sPure1["policy_summary"].(map[string]any)
	pureYAML, _ := k8sPure1["yaml"].(string)
	if purePol["read_only_root_fs"] != true || purePol["deny_all_net"] != true || !strings.Contains(pureYAML, "readOnlyRootFilesystem: true") || !strings.Contains(pureYAML, "NetworkPolicy") {
		t.Fatalf("expected read-only deny-all policy for pure_svc, got pol=%+v yaml=%s", purePol, pureYAML)
	}

	const netCellSrc = `pkg api_cell
@budget(arena = 64MiB, threads = 2)
pub fn serve() -> i32 uses /net/tcp:rw {
    return 0;
}
`
	tr, k8sCell := decodeToolJSON(t, callRPC(t, plain, 247, "tools/call", map[string]any{
		"name": "kuda_k8s_emit",
		"arguments": map[string]any{
			"source":         netCellSrc,
			"name":           "api-cell",
			"namespace":      "prod",
			"runtime_class":  "cells",
			"emit_cell_pool": true,
			"expose_port":    8080,
			"replicas":       2,
		},
	}))
	cellYAML, _ := k8sCell["yaml"].(string)
	cellPol, _ := k8sCell["policy_summary"].(map[string]any)
	if tr.IsError || cellPol["deny_all_net"] != false || !strings.Contains(cellYAML, "kind: CellPool") || !strings.Contains(cellYAML, "runtimeClassName: cells") || !strings.Contains(cellYAML, "port: 8080") {
		t.Fatalf("unexpected CellPool manifest: err=%v pol=%+v yaml=%s", tr.IsError, cellPol, cellYAML)
	}

	const unsafeK8sSrc = `pkg unsafe_svc
pub fn peek(p: *i64) -> i64 uses /unsafe/raw:ro {
    return *p;
}
`
	unsafeResp := callRPC(t, plain, 248, "tools/call", map[string]any{
		"name":      "kuda_k8s_emit",
		"arguments": map[string]any{"source": unsafeK8sSrc},
	})
	ub, _ := json.Marshal(unsafeResp.Result)
	var unsafeTR ToolCallResult
	_ = json.Unmarshal(ub, &unsafeTR)
	if !unsafeTR.IsError || len(unsafeTR.Content) == 0 || !strings.Contains(unsafeTR.Content[0].Text, "KD4306") {
		t.Fatalf("expected KD4306 fail-closed on /unsafe/raw without allow_unsafe, got %+v", unsafeTR)
	}
	tr, unsafeOK := decodeToolJSON(t, callRPC(t, plain, 249, "tools/call", map[string]any{
		"name":      "kuda_k8s_emit",
		"arguments": map[string]any{"source": unsafeK8sSrc, "allow_unsafe": true},
	}))
	if tr.IsError || unsafeOK["sha256"] == "" {
		t.Fatalf("expected allow_unsafe=true to succeed, got %+v (err=%v)", unsafeOK, tr.IsError)
	}

	// 11. Concurrent -race stress test.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			r := callRPC(t, plain, 100+id, "tools/call", map[string]any{
				"name":      "kuda_fmt",
				"arguments": map[string]any{"source": "pkg p\npub fn f()->u32{return 1;}\n"},
			})
			if r.Error != nil {
				t.Errorf("concurrent kuda_fmt error: %+v", r.Error)
			}
		}(i)
	}
	wg.Wait()
}
