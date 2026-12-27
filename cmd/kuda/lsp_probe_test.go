package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/odvcencio/kuda/lsp"
)

func TestLSPProbeCLI(t *testing.T) {
	// Give the probe an open, idle stdin. A regression into ServeStream must time out.
	if i := slices.Index(os.Args, "--"); i >= 0 && os.Getenv("KUDA_PROBE_CHILD") == "1" {
		code, _ := cmdLSP(os.Args[i+1:])
		os.Exit(code)
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	probe := func(want int, args ...string) lsp.ProbeReport {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestLSPProbeCLI$", "--", "--probe", "--json"}, args...)...)
		cmd.Env = append(os.Environ(), "KUDA_PROBE_CHILD=1", "GORACE=atexit_sleep_ms=0")
		in, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		out, err := cmd.Output()
		if ctx.Err() != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("%v: want %d, got %v %v %s", args, want, err, ctx.Err(), out)
		}
		var r lsp.ProbeReport
		if want != 2 {
			if err := json.Unmarshal(out, &r); err != nil || r.Mode != "probe" || !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(r.GrammarDigest) || r.StrictOK != (want == 0) {
				t.Fatalf("%v: %v %s", args, err, out)
			}
			if want == 1 && !slices.ContainsFunc(r.Diagnostics, func(d lsp.ProbeDiagnostic) bool { return d.Code == "KD8214" && d.Severity == "warning" }) {
				t.Fatal(r.Diagnostics)
			}
		}
		return r
	}
	for _, name := range []string{"neovim", "helix", "vscode", "zed"} {
		if got := probe(0, "--client", name).ClientProfile; got != name+"-v1" {
			t.Fatal(got)
		}
	}
	probe(1, "--strict", "--root", filepath.Join(dir, "missing"))
	probe(1, "--strict", "--client-capabilities", write("empty.json", "{}"))
	probe(2, "--client", "unknown")
	probe(2, "--client-capabilities", write("bad.json", "{"))
	probe(2, "--unknown")
}
