package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
)

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	runErr := fn()
	_ = w.Close()
	os.Stdout = orig
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	_ = r.Close()
	if runErr != nil {
		t.Fatalf("command failed: %v\nstdout=%s", runErr, buf.String())
	}
	return buf.String()
}

func findCheck(rep doctorReport, name string) (doctorCheck, bool) {
	for _, c := range rep.Checks {
		if c.Name == name {
			return c, true
		}
	}
	return doctorCheck{}, false
}

func TestDoctorJSONAndTextReportsRuntimeAndDDC(t *testing.T) {
	tc := c23.DetectToolchains()
	wantRuntime := "pthread"
	if c23.DefaultOptions().UseFibers {
		wantRuntime = "fibers"
	}
	wantFound := 0
	for _, p := range []string{tc.FTLC, tc.GCC, tc.Clang} {
		if p != "" {
			wantFound++
		}
	}

	jsonOut := captureStdout(t, func() error {
		return cmdDoctor([]string{"--json"})
	})
	var rep doctorReport
	if err := json.Unmarshal([]byte(jsonOut), &rep); err != nil {
		t.Fatalf("invalid doctor --json output: %v\n%s", err, jsonOut)
	}
	if rep.KudaVersion != kudaVersion {
		t.Fatalf("kuda_version = %q, want %q", rep.KudaVersion, kudaVersion)
	}
	if rep.DefaultRuntime != wantRuntime {
		t.Fatalf("default_runtime = %q, want %q", rep.DefaultRuntime, wantRuntime)
	}

	for name, want := range map[string]string{"stdlib": "16 modules", "x": "7 modules"} {
		if check, ok := findCheck(rep, name); !ok || !check.OK || check.Version != want {
			t.Fatalf("expected %s with %s, got %+v", name, want, check)
		}
	}

	rtCheck, ok := findCheck(rep, "runtime")
	if !ok || !rtCheck.OK || rtCheck.Version != wantRuntime {
		t.Fatalf("unexpected runtime check: %+v (ok=%v)", rtCheck, ok)
	}
	if wantRuntime == "fibers" && (!strings.Contains(rtCheck.Detail, "M:N work-stealing") || !strings.Contains(rtCheck.Detail, "--runtime=pthread")) {
		t.Fatalf("runtime detail missing M:N fiber info: %q", rtCheck.Detail)
	}

	ddcCheck, ok := findCheck(rep, "ddc")
	if !ok {
		t.Fatalf("missing ddc check in doctor report: %+v", rep.Checks)
	}
	wantScript := findBootstrapScript()
	if ddcCheck.Path != wantScript {
		t.Fatalf("ddc path = %q, want %q", ddcCheck.Path, wantScript)
	}
	wantOK := wantFound == 3 && wantScript != ""
	if ddcCheck.OK != wantOK {
		t.Fatalf("ddc ok = %v, want %v (check=%+v)", ddcCheck.OK, wantOK, ddcCheck)
	}
	if wantScript != "" && !strings.Contains(ddcCheck.Detail, "scripts/bootstrap_zero_go.kd") {
		t.Fatalf("ddc detail missing bootstrap script marker: %q", ddcCheck.Detail)
	}
	for _, pair := range []struct {
		name string
		path string
	}{
		{"ftlc", tc.FTLC},
		{"gcc", tc.GCC},
		{"clang", tc.Clang},
	} {
		chk, exists := findCheck(rep, pair.name)
		if !exists || chk.OK != (pair.path != "") || chk.Path != pair.path {
			t.Fatalf("compiler check %s mismatch: got %+v (exists=%v), want path=%q", pair.name, chk, exists, pair.path)
		}
	}

	textOut := captureStdout(t, func() error {
		return cmdDoctor(nil)
	})
	if !strings.Contains(textOut, "default_runtime="+wantRuntime) {
		t.Fatalf("doctor text missing default_runtime=%s:\n%s", wantRuntime, textOut)
	}
	if !strings.Contains(textOut, "runtime") || !strings.Contains(textOut, "ddc") {
		t.Fatalf("doctor text missing runtime/ddc rows:\n%s", textOut)
	}
	if !strings.Contains(textOut, "default_runtime=fibers (M:N work-stealing; --runtime=pthread opt-in)") && wantRuntime == "fibers" {
		t.Fatalf("doctor text missing expected fibers detail:\n%s", textOut)
	}
	t.Logf("doctor OK: default_runtime=%s ddc=%q script=%v", rep.DefaultRuntime, ddcCheck.Version, wantScript != "")
}

func TestDoctorDDCReportsMissingScriptOutsideTree(t *testing.T) {
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	chk := probeDDCDoctor(c23.ToolchainInfo{FTLC: "/x/ftlc", GCC: "/x/gcc", Clang: "/x/clang"})
	if chk.OK {
		t.Fatalf("expected ddc OK=false when bootstrap script is absent from tree, got %+v", chk)
	}
	if chk.Path != "" || !strings.Contains(chk.Detail, "script=not-found-in-tree") {
		t.Fatalf("unexpected missing-script ddc check: %+v", chk)
	}
	if !strings.Contains(chk.Detail, "compilers=3/3") {
		t.Fatalf("expected compilers=3/3 in detail, got %q", chk.Detail)
	}
}
