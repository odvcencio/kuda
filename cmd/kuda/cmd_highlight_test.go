package main

import (
	"bytes"
	"encoding/json"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func TestCmdHighlightCLIModesAndEscaping(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "kuda")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-buildvcs=false")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build kuda: %v\n%s", err, out)
	}

	const sample = `pkg play
// <script>alert(1)</script> & "quote" 'apos'
@wire(size = 8, align = 4)
linear struct PacketHeader {
    magic: u32le,
    count: u32,
}
func Run() -> bool uses /proc:exec {
    let _x = .Invalid
    return true
}
`
	filePath := filepath.Join(t.TempDir(), "sample.kd")
	if err := os.WriteFile(filePath, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Default HTML mode with explicit --grammar and --query.
	grammarPath := filepath.Join("..", "..", "grammar", "kuda.bin")
	queryPath := filepath.Join("..", "..", "grammar", "highlights.scm")
	cmd := exec.Command(bin, "highlight", "--grammar", grammarPath, "--query", queryPath, filePath)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("kuda highlight file: %v", err)
	}
	htmlOut := string(out)
	if strings.Contains(htmlOut, "<script>") {
		t.Fatalf("unescaped <script> in output: %s", htmlOut)
	}
	if strings.HasPrefix(htmlOut, "<pre") {
		t.Fatalf("expected raw HTML fragment without <pre> wrapper: %s", htmlOut)
	}
	for _, want := range []string{
		`<span class="tk-at">@wire</span>`,
		`<span class="tk-const">.Invalid</span>`,
		`<span class="tk-mod">linear</span>`,
		`<span class="tk-mod">exec</span>`,
		`<span class="tk-path">/proc</span>`,
		`<span class="tk-ty">u32le</span>`,
		`<span class="tk-bool">true</span>`,
	} {
		if !strings.Contains(htmlOut, want) {
			t.Errorf("HTML output missing %s\nfull output:\n%s", want, htmlOut)
		}
	}
	spanRe := regexp.MustCompile(`<span class="[^"]*">|</span>`)
	if roundTrip := html.UnescapeString(spanRe.ReplaceAllString(htmlOut, "")); roundTrip != sample {
		t.Fatalf("HTML round-trip mismatch:\ngot:  %q\nwant: %q", roundTrip, sample)
	}

	// 2. JSON mode via stdin ("-").
	cmdJSON := exec.Command(bin, "highlight", "--json", "-")
	cmdJSON.Stdin = bytes.NewBufferString(sample)
	jsonOut, err := cmdJSON.Output()
	if err != nil {
		t.Fatalf("kuda highlight --json -: %v", err)
	}
	var spans []frontend.HighlightSpan
	if err := json.Unmarshal(jsonOut, &spans); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, jsonOut)
	}
	if len(spans) == 0 {
		t.Fatal("expected non-empty JSON spans")
	}
	foundAtWire := false
	for _, sp := range spans {
		if sp.Class == "tk-at" && sample[sp.Start:sp.End] == "@wire" {
			foundAtWire = true
			break
		}
	}
	if !foundAtWire {
		t.Fatalf("expected coalesced @wire tk-at span in JSON output: %+v", spans)
	}
}
