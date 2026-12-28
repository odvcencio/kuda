package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPAPIDocToolsAndResources(t *testing.T) {
	srv := NewServer(Options{Name: "kuda-test", Version: "0.11.0", WorkspaceDir: t.TempDir()})

	// 1. initialize instructions + kuda_api overview, topic, sugar, fmt, source, search, compact.
	initResp := callRPC(t, srv, 1, "initialize", map[string]any{"protocolVersion": ProtocolVersion})
	if initMap, _ := initResp.Result.(map[string]any); initMap == nil || !strings.Contains(initMap["instructions"].(string), "sugar") || !strings.Contains(initMap["instructions"].(string), "kuda_fmt") {
		t.Fatalf("unexpected initialize instructions: %+v", initResp.Result)
	}
	ov := srv.toolAPI(nil)
	if ov.IsError || !strings.Contains(ov.Content[0].Text, "std.math") || !strings.Contains(ov.Content[0].Text, "x.scene3d") {
		t.Fatalf("unexpected kuda_api overview: %+v", ov)
	}
	for _, tc := range []struct{ args, want string }{
		{`{"topic":"capabilities"}`, "log.info"},
		{`{"topic":"sugar"}`, "guard "},
		{`{"topic":"fmt"}`, "kuda fmt"},
		{`{"module":"std.math","source":true}`, "pkg "},
		{`{"search":"split_at_mut"}`, "split_at_mut"},
		{`{"module":"std.collections","compact":true}`, "ArrayVec"},
	} {
		r := srv.toolAPI(json.RawMessage(tc.args))
		if r.IsError || !strings.Contains(r.Content[0].Text, tc.want) {
			t.Fatalf("kuda_api %s: %+v", tc.args, r)
		}
	}

	// 2. kuda_doc on embedded std.math.
	doc := srv.toolDoc(json.RawMessage(`{"target":"std.math","short":true,"format":"md"}`))
	if doc.IsError || !strings.Contains(doc.Content[0].Text, "Package `std.math`") {
		t.Fatalf("unexpected kuda_doc std.math: %+v", doc)
	}

	// 3. kuda://api, kuda://api/sugar, kuda://api/fmt resources and kuda://spec uses `bin`.
	seen := map[string]bool{}
	for _, r := range srv.listResources() {
		seen[r.URI] = true
	}
	for _, uri := range []string{"kuda://api", "kuda://api/sugar", "kuda://api/fmt"} {
		if !seen[uri] {
			t.Fatalf("missing resource %s", uri)
		}
	}
	if r, err := srv.readResource("kuda://api"); err != nil || !strings.Contains(r.Text, "Offline API Reference") {
		t.Fatalf("unexpected kuda://api: err=%v text=%q", err, r.Text)
	}
	if r, err := srv.readResource("kuda://api/sugar"); err != nil || !strings.Contains(r.Text, "func (") {
		t.Fatalf("unexpected kuda://api/sugar: err=%v text=%q", err, r.Text)
	}
	if r, err := srv.readResource("kuda://api/fmt"); err != nil || !strings.Contains(r.Text, "kuda_fmt") {
		t.Fatalf("unexpected kuda://api/fmt: err=%v text=%q", err, r.Text)
	}
	specRes, err := srv.readResource("kuda://spec")
	if err != nil || strings.Contains(specRes.Text, "`c23`") || !strings.Contains(specRes.Text, "`bin`") {
		t.Fatalf("expected kuda://spec fallback to use `bin` not `c23`: err=%v text=%q", err, specRes.Text)
	}

	// 4. kuda_fmt write=true on temp file and directory.
	wsDir := t.TempDir()
	fsrv := NewServer(Options{Name: "kuda-test", Version: "0.13.0", WorkspaceDir: wsDir})
	sub := filepath.Join(wsDir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.kd"), []byte("pkg  a\nfunc  hi()->i32{return 1}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, dirRes := decodeToolJSON(t, callRPC(t, fsrv, 2, "tools/call", map[string]any{
		"name": "kuda_fmt", "arguments": map[string]any{"path": ".", "write": true},
	}))
	if dirRes["ok"] != true || dirRes["changed"] != true || dirRes["written"] != true {
		t.Fatalf("unexpected dir kuda_fmt: %+v", dirRes)
	}
	_, chkRes := decodeToolJSON(t, callRPC(t, fsrv, 3, "tools/call", map[string]any{
		"name": "kuda_fmt", "arguments": map[string]any{"path": ".", "check_only": true},
	}))
	if chkRes["ok"] != true || chkRes["changed"] != false {
		t.Fatalf("expected formatted dir after write=true: %+v", chkRes)
	}
}
