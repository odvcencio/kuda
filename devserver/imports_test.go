package devserver

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatchImportedHelper(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "dashboard.kdm")
	helper := filepath.Join(dir, "model.kd")
	write := func(path, src string) {
		t.Helper()
		tmp := path + ".next"
		if err := os.WriteFile(tmp, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			t.Fatal(err)
		}
	}
	write(entry, "package app\nimport \"./model.kd\"\ncomponent App(){<b>{model.Read()}</b>}")
	write(helper, "pkg model\nfunc Read()->i64{return 6}")
	s, err := New(Options{EntryPath: entry, DevMode: true, Verify: true, WatchInterval: 15 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.watchLoop(ctx) }()
	defer func() { cancel(); <-done }()
	wait := func(prev uint64, expected string) *BuildSnapshot {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			snap := s.Snapshot()
			if snap != nil && snap.Version > prev {
				if expected == "" {
					if !snap.VerifyFailed || snap.Verified || snap.Program != nil {
						t.Fatal("missing helper accepted")
					}
					return snap
				}
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
				if !snap.Verified || snap.VerifyReport == nil || snap.VerifyReport.SourceSHA256 != snap.SourceSHA256 || !strings.Contains(w.Body.String(), expected) {
					t.Fatalf("wanted %q, body %s, error %s", expected, w.Body.String(), snap.Error)
				}
				return snap
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("missing update")
		return nil
	}
	first := wait(0, "<b>6</b>")
	write(helper, "pkg model\nfunc Read()->i64{return 9}")
	second := wait(first.Version, "<b>9</b>")
	if second.SourceSHA256 == first.SourceSHA256 {
		t.Fatal("stale dependency hash")
	}
	if err := os.Remove(helper); err != nil {
		t.Fatal(err)
	}
	missing := wait(second.Version, "")
	write(helper, "pkg model\nfunc Read()->i64{return 6}")
	if wait(missing.Version, "<b>6</b>").SourceSHA256 != first.SourceSHA256 {
		t.Fatal("inconsistent hash after recovery")
	}
}
