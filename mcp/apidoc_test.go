package mcp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMCPAPIDocToolsAndResources(t *testing.T) {
	srv := NewServer(Options{Name: "kuda-test", Version: "0.11.0", WorkspaceDir: t.TempDir()})

	// 1. kuda_api overview, topic, module, search, compact.
	ov := srv.toolAPI(nil)
	if ov.IsError || !strings.Contains(ov.Content[0].Text, "std.math") || !strings.Contains(ov.Content[0].Text, "x.scene3d") {
		t.Fatalf("unexpected kuda_api overview: %+v", ov)
	}
	topic := srv.toolAPI(json.RawMessage(`{"topic":"capabilities"}`))
	if topic.IsError || !strings.Contains(topic.Content[0].Text, "log.info") {
		t.Fatalf("unexpected kuda_api capabilities: %+v", topic)
	}
	search := srv.toolAPI(json.RawMessage(`{"search":"split_at_mut"}`))
	if search.IsError || !strings.Contains(search.Content[0].Text, "split_at_mut") {
		t.Fatalf("unexpected kuda_api search: %+v", search)
	}
	compact := srv.toolAPI(json.RawMessage(`{"module":"std.collections","compact":true}`))
	if compact.IsError || !strings.Contains(compact.Content[0].Text, "ArrayVec") {
		t.Fatalf("unexpected kuda_api compact: %+v", compact)
	}

	// 2. kuda_doc on embedded std.math.
	doc := srv.toolDoc(json.RawMessage(`{"target":"std.math","short":true,"format":"md"}`))
	if doc.IsError || !strings.Contains(doc.Content[0].Text, "Package `std.math`") {
		t.Fatalf("unexpected kuda_doc std.math: %+v", doc)
	}

	// 3. kuda://api resource and kuda://spec uses `bin` (not `c23`).
	resList := srv.listResources()
	foundAPI := false
	for _, r := range resList {
		if r.URI == "kuda://api" {
			foundAPI = true
		}
	}
	if !foundAPI {
		t.Fatal("missing kuda://api resource in listResources")
	}
	apiRes, err := srv.readResource("kuda://api")
	if err != nil || !strings.Contains(apiRes.Text, "Offline API Reference") {
		t.Fatalf("unexpected kuda://api: err=%v text=%q", err, apiRes.Text)
	}
	specRes, err := srv.readResource("kuda://spec")
	if err != nil || strings.Contains(specRes.Text, "`c23`") || !strings.Contains(specRes.Text, "`bin`") {
		t.Fatalf("expected kuda://spec fallback to use `bin` not `c23`: err=%v text=%q", err, specRes.Text)
	}
}
