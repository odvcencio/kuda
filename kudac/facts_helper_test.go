package kudac

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func buildSyscallMapFromFacts(facts []ir.FtlcFact) map[string]string {
	m := make(map[string]string, len(facts))
	for _, f := range facts {
		m[f.Name] = strings.TrimSpace(string(f.Syscall))
	}
	return m
}

func buildSyscallMapFromRaw(rawFacts []byte) (map[string]string, error) {
	var doc struct {
		Functions []struct {
			Name    string          `json:"name"`
			Syscall json.RawMessage `json:"syscall"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(rawFacts, &doc); err != nil {
		return nil, err
	}
	m := make(map[string]string, len(doc.Functions))
	for _, f := range doc.Functions {
		m[f.Name] = strings.TrimSpace(string(f.Syscall))
	}
	return m, nil
}

// assertPurePassNoAmbientSyscalls allows null/false or a transitive chain
// ending solely in the memory-safety trap guard `kd_trap`. Any direct OS/FS/IO
// syscall or non-kd_trap callee fails closed.
func assertPurePassNoAmbientSyscalls(t *testing.T, fnName string, rawSyscall json.RawMessage, byName map[string]string) {
	t.Helper()
	cur := strings.TrimSpace(string(rawSyscall))
	seen := make(map[string]bool)
	for cur != "" && cur != "null" && cur != "false" {
		var entry struct {
			Callee string `json:"callee"`
		}
		if err := json.Unmarshal([]byte(cur), &entry); err != nil || entry.Callee == "" {
			t.Fatalf("pure function %s unexpectedly invokes ambient syscall: %s", fnName, cur)
		}
		if entry.Callee == "kd_trap" {
			return
		}
		if seen[entry.Callee] {
			t.Fatalf("pure function %s has cyclic syscall fact at callee %s: %s", fnName, entry.Callee, cur)
		}
		seen[entry.Callee] = true
		nxt, ok := byName[entry.Callee]
		if !ok {
			t.Fatalf("pure function %s calls unresolved syscall callee %s: %s", fnName, entry.Callee, cur)
		}
		cur = strings.TrimSpace(nxt)
	}
}
