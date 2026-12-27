package check_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/check"
)

func TestRawPointerIndexingRetainsElementType(t *testing.T) {
	dir := t.TempDir()
	valid := `pkg ptridx

func CopyByte(dst: []mut u8, val: u64) -> u64 {
	let p = (&val) as *u8
	dst[0] = p[0]
	var out: u64 = 0
	let q = (&mut out) as *mut u8
	q[0] = dst[0]
	return out
}
`
	validPath := filepath.Join(dir, "valid.kd")
	if err := os.WriteFile(validPath, []byte(valid), 0o600); err != nil {
		t.Fatalf("write valid.kd: %v", err)
	}
	idx, res, err := check.CheckPath(validPath)
	if err != nil {
		t.Fatalf("CheckPath(valid.kd): %v", err)
	}
	idx.Layer.Close()
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics for raw pointer indexing, got %d; first:\n%s",
			len(res.Diagnostics), res.Diagnostics[0].Rendered)
	}

	invalid := `pkg ptridx

func BadIndex(v: u8) -> u8 {
	return v[0]
}
`
	invalidPath := filepath.Join(dir, "invalid.kd")
	if err := os.WriteFile(invalidPath, []byte(invalid), 0o600); err != nil {
		t.Fatalf("write invalid.kd: %v", err)
	}
	idx2, res2, err := check.CheckPath(invalidPath)
	if err != nil {
		t.Fatalf("CheckPath(invalid.kd): %v", err)
	}
	idx2.Layer.Close()
	foundKD2004 := false
	for _, d := range res2.Diagnostics {
		if d.Diag.Code == "KD2004" {
			foundKD2004 = true
			break
		}
	}
	if !foundKD2004 {
		t.Fatalf("expected KD2004 for indexing non-pointer u8, got %+v", res2.Diagnostics)
	}
}
