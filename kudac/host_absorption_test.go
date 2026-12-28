package kudac

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestHostAbsorptionDocTestAndDirPkg(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	dir := t.TempDir()
	bin := buildNativeCLI(t, dir)
	blob := filepath.Join(dir, "kuda.gtsv3raw")

	// 1. `kudac doc` and `kudac doc --json`
	docSrc := `pkg sample

/// Add returns the sum of two integers.
func Add(a: i64, b: i64) -> i64 {
    return a + b
}

/// Pair stores two coordinates.
struct Pair {
    x: i32,
    y: i32,
}

func hidden() -> i32 {
    return 0
}
`
	docFile := filepath.Join(dir, "sample.kd")
	if err := os.WriteFile(docFile, []byte(docSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	outMD, err := exec.Command(bin, "doc", docFile, blob).CombinedOutput()
	if err != nil {
		t.Fatalf("kudac doc failed: %v\n%s", err, outMD)
	}
	if !strings.Contains(string(outMD), "Add") || !strings.Contains(string(outMD), "Pair") || strings.Contains(string(outMD), "hidden") {
		t.Fatalf("unexpected kudac doc markdown:\n%s", outMD)
	}
	outJSON, err := exec.Command(bin, "doc", "--json", docFile, blob).CombinedOutput()
	if err != nil {
		t.Fatalf("kudac doc --json failed: %v\n%s", err, outJSON)
	}
	if !strings.Contains(string(outJSON), `"module":"sample"`) || !strings.Contains(string(outJSON), `"Add"`) || !strings.Contains(string(outJSON), `"Pair"`) {
		t.Fatalf("unexpected kudac doc json:\n%s", outJSON)
	}

	// 2. `kudac test` and `kudac test --emit-harness`
	testSrc := `pkg testsample

func double_val(x: i64) -> i64 {
    return x * 2
}

test "double positive" {
    if double_val(3) != 6 {
        fail 1
    }
}

func test_zero() -> bool {
    return double_val(0) == 0
}
`
	testFile := filepath.Join(dir, "sample_test.kd")
	if err := os.WriteFile(testFile, []byte(testSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	outTest, err := exec.Command(bin, "test", testFile, blob).CombinedOutput()
	if err != nil {
		t.Fatalf("kudac test failed: %v\n%s", err, outTest)
	}
	if !strings.Contains(string(outTest), "tests=2") || !strings.Contains(string(outTest), "blocks=1") || !strings.Contains(string(outTest), "funcs=1") {
		t.Fatalf("unexpected kudac test discovery output:\n%s", outTest)
	}
	outHarness, err := exec.Command(bin, "test", "--emit-harness", testFile, blob).CombinedOutput()
	if err != nil {
		t.Fatalf("kudac test --emit-harness failed: %v\n%s", err, outHarness)
	}
	if !strings.Contains(string(outHarness), "func main()") || !strings.Contains(string(outHarness), "SUMMARY") {
		t.Fatalf("unexpected kudac test harness:\n%s", outHarness)
	}

	// 3. `kudac pkg <dir>` accepts a project directory directly (auto-resolving kuda.toml).
	projDir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(projDir, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := "[package]\nname = \"proj\"\nversion = \"0.1.0\"\n"
	if err := os.WriteFile(filepath.Join(projDir, "kuda.toml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	outPkg, err := exec.Command(bin, "pkg", projDir).CombinedOutput()
	if err != nil {
		t.Fatalf("kudac pkg <dir> failed: %v\n%s", err, outPkg)
	}
	if !strings.Contains(string(outPkg), "package=proj") {
		t.Fatalf("unexpected kudac pkg output:\n%s", outPkg)
	}
}
