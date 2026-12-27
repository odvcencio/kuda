package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestKDMToolsResolveDiskImportsOnly(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(Options{WorkspaceDir: dir})
	src := "package app\nimport \"./mixer.kd\"\ncomponent Page(){<b>{mixer.Gain()}</b>}"
	if err := os.WriteFile(filepath.Join(dir, "page.kdm"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(dir, "mixer.kd")
	if err := os.WriteFile(helper, []byte("pkg mixer\nfunc Gain()->i64{return 8}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"file", "inline", "missing"} {
		args := map[string]any{"path": "page.kdm"}
		if mode == "inline" {
			args["source"] = src
			args["path"] = filepath.Join(dir, "page.kdm")
		}
		if mode == "missing" {
			if err := os.Remove(helper); err != nil {
				t.Fatal(err)
			}
		}
		for id, tool := range []string{"kuda_kdm_check", "kuda_kdm_build", "kuda_kdm_verify"} {
			tr, res := decodeToolJSON(t, callRPC(t, srv, 100+id, "tools/call", map[string]any{"name": tool, "arguments": args}))
			key := []string{"clean", "ok", "verified"}[id]
			if res[key] != (mode == "file") || tr.IsError != (mode != "file" && id > 0) {
				t.Fatalf("%s %s: %v %+v", tool, mode, tr.IsError, res)
			}
		}
	}
}
