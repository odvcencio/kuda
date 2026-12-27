package mdppdoc_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/mdppdoc"
)

func hasDiagCode(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestMDPPRenderExtractLintFormat(t *testing.T) {
	const md = "# Kuda Intro\n\nSome **bold** text.\n\n```kuda\npkg demo\nfunc main() -> i32 { return 0 }\n```\n\n```kuda no_check\nnot valid kuda (\n```\n\n```go\npackage main\nfunc main() {}\n```\n"
	htmlOut, err := mdppdoc.Render([]byte(md), frontend.MDPPRenderOptions{
		HeadingIDs:    true,
		HighlightCode: true,
	})
	if err != nil {
		t.Fatalf("mdppdoc.Render: %v", err)
	}
	if !strings.Contains(htmlOut, `id="kuda-intro"`) {
		t.Fatalf("missing heading id in output:\n%s", htmlOut)
	}
	if !strings.Contains(htmlOut, `<span class="tk-kw">func</span>`) {
		t.Fatalf("expected Kuda gotreesitter tk-kw span in output:\n%s", htmlOut)
	}
	if !strings.Contains(htmlOut, `class="language-kuda"`) {
		t.Fatalf("expected language-kuda fence class:\n%s", htmlOut)
	}

	// Slides mode.
	slidesOut, err := mdppdoc.Render([]byte("# Slide 1\n\n---\n\n# Slide 2\n"), frontend.MDPPRenderOptions{
		Slides:        true,
		HeadingIDs:    true,
		HighlightCode: true,
	})
	if err != nil {
		t.Fatalf("mdppdoc.Render(slides): %v", err)
	}
	if !strings.Contains(slidesOut, "Slide 1") || !strings.Contains(slidesOut, "Slide 2") {
		t.Fatalf("expected both slides in output:\n%s", slidesOut)
	}

	// ExtractKudaFences skips no_check and non-kuda fences.
	fences, err := mdppdoc.ExtractKudaFences([]byte(md))
	if err != nil {
		t.Fatalf("ExtractKudaFences: %v", err)
	}
	if len(fences) != 1 || fences[0].Language != "kuda" || !strings.Contains(fences[0].Source, "func main()") {
		t.Fatalf("unexpected fences: %+v", fences)
	}

	// Format & Lint.
	formatted, err := mdppdoc.Format([]byte("# Title\n\nHello   world.\n"))
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	if !strings.Contains(string(formatted), "# Title") {
		t.Fatalf("unexpected formatted output: %q", string(formatted))
	}
	if _, err := mdppdoc.Lint([]byte("# Title\n\nHello world.\n")); err != nil {
		t.Fatalf("Lint: %v", err)
	}

	// Path traversal and missing file rejection.
	if _, err := frontend.RenderMDPPFile("/tmp/dir/a.kd", "../secret.md", frontend.MDPPRenderOptions{}); err == nil {
		t.Fatal("expected traversal rejection for ../secret.md")
	}
	if _, err := frontend.RenderMDPPFile("/tmp/dir/a.kd", "/etc/passwd", frontend.MDPPRenderOptions{}); err == nil {
		t.Fatal("expected absolute path rejection")
	}
	if _, err := frontend.RenderMDPPFile("/tmp/dir/a.kd", "", frontend.MDPPRenderOptions{}); err == nil {
		t.Fatal("expected empty path rejection")
	}
	if _, err := frontend.RenderMDPPFile(filepath.Join(t.TempDir(), "a.kd"), "missing.md", frontend.MDPPRenderOptions{}); err == nil {
		t.Fatal("expected missing file error")
	}
}

func TestMDPPCompileAndRunC23AndWasm32(t *testing.T) {
	dir := t.TempDir()
	mdFile := filepath.Join(dir, "doc.md")
	const docMD = "# Embedded Guide\n\n```kuda\npkg g\nfunc Answer() -> i32 { return 42 }\n```\n"
	if err := os.WriteFile(mdFile, []byte(docMD), 0o600); err != nil {
		t.Fatal(err)
	}

	src := `pkg mdpp_demo

func Inline() -> usize {
    let html: []u8 = @mdpp("# Hello\n\n` + "```kuda\\nfunc Ok() -> i32 { return 1 }\\n```" + `")
    return html.len
}

func Multi() -> usize {
    let html: []u8 = @mdpp("""
        # Multi

        ` + "```kuda\n        func Two() -> i32 { return 2 }\n        ```" + `
    """)
    return html.len
}

func FromFile() -> usize {
    let html: []u8 = @mdpp_file("doc.md")
    return html.len
}

func CheckAll() -> i32 {
    if Inline() == 0 { return 1 }
    if Multi() == 0 { return 2 }
    if FromFile() == 0 { return 3 }
    return 0
}
`
	kdPath := filepath.Join(dir, "main.kd")
	mod, diags, err := frontend.Compile(kdPath, []byte(src))
	if err != nil || len(diags) != 0 {
		t.Fatalf("Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	if !strings.Contains(string(mod.Data), `<span class="tk-kw">func</span>`) {
		t.Fatalf("expected highlighted Kuda tk-kw span in compiled module data segment")
	}
	if !strings.Contains(string(mod.Data), `Embedded Guide`) {
		t.Fatalf("expected rendered @mdpp_file content in compiled module data segment")
	}

	// Verify traversal & missing file fail frontend.Compile with KD5003.
	for _, bad := range []string{`../escape.md`, `/etc/passwd`, `missing.md`} {
		badSrc := "pkg bad\nfunc f() -> usize { let h: []u8 = @mdpp_file(\"" + bad + "\"); return h.len }\n"
		_, bdiags, berr := frontend.Compile(kdPath, []byte(badSrc))
		if berr == nil || !hasDiagCode(bdiags, "KD5003") {
			t.Fatalf("expected KD5003 for @mdpp_file(%q), got err=%v diags=%+v", bad, berr, bdiags)
		}
	}

	// Format round-trip for @mdpp and @mdpp_file.
	formatted, err := frontend.Format([]byte(src))
	if err != nil {
		t.Fatalf("Format: %v", err)
	}
	if !strings.Contains(string(formatted), "@mdpp(") || !strings.Contains(string(formatted), `@mdpp_file("doc.md")`) {
		t.Fatalf("formatted output lost @mdpp/@mdpp_file:\n%s", formatted)
	}

	// Execute on C23 (if ftlc available).
	if ftlc, err := c23.FindFTLC(); err == nil {
		art, err := c23.Emit(mod, c23.Options{})
		if err != nil {
			t.Fatalf("c23.Emit: %v", err)
		}
		bin := filepath.Join(dir, "mdpp_demo")
		driver := art.Source + "\n#include <stdio.h>\nint main(void) { return mdpp_demo_CheckAll(); }\n"
		if _, err := c23.BuildCSource(context.Background(), driver, c23.BuildOptions{FTLCPath: ftlc, OutputPath: bin, NoCache: true}); err != nil {
			t.Fatalf("BuildCSource: %v", err)
		}
		if out, err := exec.Command(bin).CombinedOutput(); err != nil {
			t.Fatalf("c23 run failed: %v\n%s", err, out)
		}
	}

	// Execute on WASM32 (if node available).
	if node, err := exec.LookPath("node"); err == nil {
		art, err := wasm32.EmitArtifact(mod)
		if err != nil {
			t.Fatalf("wasm32.EmitArtifact: %v", err)
		}
		wasmPath := filepath.Join(dir, "mdpp_demo.wasm")
		if err := os.WriteFile(wasmPath, art.Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		script := `const fs=require("fs");(async()=>{const {instance}=await WebAssembly.instantiate(fs.readFileSync(process.argv[1]),{env:{}});process.exit(instance.exports.CheckAll());})();`
		if out, err := exec.Command(node, "-e", script, wasmPath).CombinedOutput(); err != nil {
			t.Fatalf("wasm32 run failed: %v\n%s", err, out)
		}
	}
}
