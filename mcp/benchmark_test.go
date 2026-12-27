package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBenchmarkRequiresLocalOptIn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.kd"), []byte("pkg demo\nbench \"mix\" { assert(true) }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	off := NewServer(Options{WorkspaceDir: dir})
	if off.handlers["kuda_benchmark"] != nil {
		t.Fatal("implicit execution enabled")
	}
	s := NewServer(Options{WorkspaceDir: dir, AllowBenchmarks: true})
	for _, path := range []string{"../a.kd", "/a.kd", "a.go", "missing.kd"} {
		args, _ := json.Marshal(map[string]string{"path": path, "name": "mix"})
		if !s.toolBenchmark(args).IsError {
			t.Errorf("accepted %q", path)
		}
	}
	r := s.toolBenchmark(json.RawMessage(`{"path":"a.kd","name":"mix","profile":"stack"}`))
	if r.IsError || len(r.Content) == 0 || !strings.Contains(r.Content[0].Text, "hotspots") {
		t.Fatal(r)
	}
}
