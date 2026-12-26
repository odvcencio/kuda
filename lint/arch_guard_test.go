package lint

import (
	"path/filepath"
	"testing"
)

func TestRepoArchitectureWatchOutsPass(t *testing.T) {
	repoRoot := filepath.Join("..")
	rep, err := AuditRepoArchitecture(repoRoot)
	if err != nil {
		t.Fatalf("AuditRepoArchitecture(%s): %v", repoRoot, err)
	}
	t.Logf("AuditRepoArchitecture checked %d files: errors=%d warnings=%d passed=%v",
		rep.FilesChecked, rep.Errors, rep.Warnings, rep.Passed)
	if rep.FilesChecked < 20 {
		t.Fatalf("expected AuditRepoArchitecture to scan >= 20 repo files, got %d", rep.FilesChecked)
	}
	if !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		for _, f := range rep.Findings {
			t.Errorf("%s", f.String())
		}
		t.Fatalf("repository violated Watch-Out invariant(s): errors=%d warnings=%d", rep.Errors, rep.Warnings)
	}
}
