package stdlib_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func findFTLC() string {
	if p := strings.TrimSpace(os.Getenv("FTLC")); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, rel := range []string{".ftlc/bin/ftlc", ".local/bin/ftlc"} {
			cand := filepath.Join(home, rel)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand
			}
		}
	}
	return ""
}

func TestStdlibLiveExecutionAndZeroAlloc(t *testing.T) {
	ftlc := findFTLC()
	if ftlc == "" {
		t.Skip("ftlc not found")
	}

	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "kuda.toml")
	manifest := `[package]
name = "stdlib_exec"
version = "0.1.0"

[targets]
enabled = ["bin"]
`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	wantCRC := crc32.ChecksumIEEE([]byte("123456789"))
	h := fnv.New64a()
	_, _ = h.Write([]byte("123456789"))
	wantFNV := h.Sum64()

	appSrc := fmt.Sprintf(`pkg stdlib_exec
import std.core
import std.wire
import std.decimal
import std.math
import std.sci

func test_core() -> i32 {
    let max_i64: i64 = 9223372036854775807
    let min_i64: i64 = (0 - 9223372036854775807) - 1
    if core.SatAddI64(max_i64 - 5, 100) != max_i64 { return 10; }
    if core.SatAddI64(min_i64 + 5, -100) != min_i64 { return 11; }
    if core.SatAddI64(20, 22) != 42 { return 12; }
    if core.SatSubI64(0, min_i64) != max_i64 { return 13; }
    if core.SatSubI64(-5, max_i64) != min_i64 { return 14; }
    if core.SatSubI64(50, 8) != 42 { return 15; }

    let h: u64 = core.Fnv1a64(b"123456789")
    if h != %du64 { return 16; }

    if core.PopcountU64(0) != 0 { return 17; }
    if core.PopcountU64(0xffffffffffffffff) != 64 { return 18; }
    if core.PopcountU64(0x123456789abcdef0) != 32 { return 19; }

    if core.NextPow2U64(0) != 1 { return 20; }
    if core.NextPow2U64(1) != 1 { return 21; }
    if core.NextPow2U64(5) != 8 { return 22; }
    if core.NextPow2U64(1024) != 1024 { return 23; }
    if core.NextPow2U64(1025) != 2048 { return 24; }

    if !core.IsAsciiDigit(55) || core.IsAsciiDigit(65) { return 25; }
    if !core.IsAsciiAlpha(65) || !core.IsAsciiAlpha(122) || core.IsAsciiAlpha(48) { return 26; }
    if !core.IsAsciiSpace(32) || !core.IsAsciiSpace(10) || core.IsAsciiSpace(65) { return 27; }
    if core.ToLowerAscii(65) != 97 || core.ToLowerAscii(90) != 122 || core.ToLowerAscii(48) != 48 { return 28; }
    return 0
}

func test_wire() -> i32 {
    let crc: u32 = wire.Crc32Ieee(b"123456789")
    if crc != %du32 { return 40; }
    return 0
}

func test_decimal() -> i32 {
    if decimal.FeeBpsI64(10000, 250) != 250 { return 50; }
    if decimal.FeeBpsI64(1000, 155) != 16 { return 51; }
    if decimal.FeeBpsI64(-1000, 155) != -16 { return 52; }
    if decimal.FeeBpsI64(10000000000000000, 250) != 250000000000000 { return 53; }
    if decimal.DiscountBpsI64(10000, 250) != 9750 { return 54; }
    if decimal.ClampScaled(500, 100, 200) != 200 { return 55; }
    if decimal.ClampScaled(50, 100, 200) != 100 { return 56; }
    if decimal.SplitEven(100, 4) != 25 { return 57; }
    if decimal.SplitEven(100, 0) != 0 { return 58; }
    return 0
}

func test_sci() -> i32 {
    if math.LerpF64(10.0, 20.0, 0.25) != 12.5 { return 60; }
    if sci.SmoothstepF64(0.0, 1.0, -0.5) != 0.0 { return 61; }
    if sci.SmoothstepF64(0.0, 1.0, 0.5) != 0.5 { return 62; }
    if sci.SmoothstepF64(0.0, 1.0, 1.5) != 1.0 { return 63; }
    return 0
}

func TestSciSlices(a: []f64, b: []f64) -> i32 {
    if sci.DotF64(a, b) != 70.0 { return 64; }
    if sci.SumF64(a) != 10.0 { return 65; }
    if sci.MeanF64(a) != 2.5 { return 66; }
    if sci.L2SqF64(a) != 30.0 { return 67; }
    return 0
}

func TestSortAndSearch(mut xs: []mut i64) -> i32 {
    core.SortI64(xs)
    for i in 1..xs.len {
        if xs[i - 1] > xs[i] { return 29; }
    }
    if xs[0] != -100 || xs[9] != 99 { return 30; }
    return 0
}

func TestBsearch(xs: []i64) -> i32 {
    if core.BsearchI64(xs, -100) != 0 { return 31; }
    if core.BsearchI64(xs, 99) != 9 { return 32; }
    if core.BsearchI64(xs, 42) != 8 { return 33; }
    if core.BsearchI64(xs, 7) != -1 { return 34; }
    return 0
}

func TestUvarint(mut buf: []mut u8) -> i32 {
    let vals: [7]u64 = [0, 127, 128, 300, 16384, 123456789012345, 0xffffffffffffffff]
    let want_lens: [7]usize = [1, 1, 2, 2, 3, 7, 10]
    for i in 0..7 {
        let v: u64 = vals[i]
        let wl: usize = want_lens[i]
        if wire.UvarintLen(v) != wl { return 41; }
        let n: usize = wire.UvarintEncode(v, buf)
        if n != wl { return 42; }
    }
    return 0
}

func TestUvarintRt(mut buf: []mut u8, ro: []u8) -> i32 {
    let vals: [7]u64 = [0, 127, 128, 300, 16384, 123456789012345, 0xffffffffffffffff]
    for i in 0..7 {
        let v: u64 = vals[i]
        let n: usize = wire.UvarintEncode(v, buf)
        if n == 0 { return 44; }
        if wire.UvarintDecode(ro) != v { return 43; }
    }
    return 0
}

func RunScalarChecks() -> i32 {
    let r1: i32 = test_core()
    if r1 != 0 { return r1; }
    let r2: i32 = test_wire()
    if r2 != 0 { return r2; }
    let r3: i32 = test_decimal()
    if r3 != 0 { return r3; }
    let r4: i32 = test_sci()
    if r4 != 0 { return r4; }
    return 0
}
`, wantFNV, wantCRC)
	if err := os.WriteFile(filepath.Join(tmpDir, "main.kd"), []byte(appSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	mod, _, err := pkg.CompileProject(manifestPath, pkg.Options{
		Target: ir.TargetC23,
	})
	if err != nil {
		t.Fatalf("pkg.CompileProject failed: %v", err)
	}

	c23Res, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	cPath := filepath.Join(tmpDir, "stdlib_exec.c")
	binPath := filepath.Join(tmpDir, "stdlib_exec")
	factsPath := filepath.Join(tmpDir, "facts.json")
	cDriver := `
#include <stdio.h>
int main(void) {
    int32_t rc = stdlib_exec_RunScalarChecks();
    if (rc != 0) { printf("FAIL_SCALAR=%d\n", rc); return rc; }

    int64_t xs[10] = {42, -7, 13, 0, 99, -100, 13, 5, 1, -1};
    rc = stdlib_exec_TestSortAndSearch((kd_slice_mut_i64){xs, 10});
    if (rc != 0) { printf("FAIL_SORT=%d\n", rc); return rc; }
    rc = stdlib_exec_TestBsearch((kd_slice_i64){xs, 10});
    if (rc != 0) { printf("FAIL_BSEARCH=%d\n", rc); return rc; }

    uint8_t buf[16] = {0};
    rc = stdlib_exec_TestUvarint((kd_slice_mut_u8){buf, 16});
    if (rc != 0) { printf("FAIL_UVARINT=%d\n", rc); return rc; }
    rc = stdlib_exec_TestUvarintRt((kd_slice_mut_u8){buf, 16}, (kd_slice_u8){buf, 16});
    if (rc != 0) { printf("FAIL_UVARINT_RT=%d\n", rc); return rc; }

    double a[4] = {1.0, 2.0, 3.0, 4.0};
    double b[4] = {5.0, 6.0, 7.0, 8.0};
    rc = stdlib_exec_TestSciSlices((kd_slice_f64){a, 4}, (kd_slice_f64){b, 4});
    if (rc != 0) { printf("FAIL_SCI_SLICES=%d\n", rc); return rc; }

    printf("STDLIB_EXEC_OK\n");
    return 0;
}
`
	if err := os.WriteFile(cPath, []byte(c23Res.Source+"\n"+cDriver), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror",
		"--facts="+factsPath, cPath, "-o", binPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s", err, string(out))
	}

	factsRaw, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		Functions []struct {
			Name      string `json:"name"`
			Runtime   bool   `json:"runtime"`
			Allocates any    `json:"allocates"`
		} `json:"functions"`
	}
	if err := json.Unmarshal(factsRaw, &facts); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, fn := range facts.Functions {
		if fn.Runtime {
			continue
		}
		checked++
		if fn.Allocates != nil {
			t.Fatalf("ftlc --facts reported heap allocation in %s: %v", fn.Name, fn.Allocates)
		}
	}
	if checked == 0 {
		t.Fatalf("expected >= 1 non-runtime function in ftlc --facts, got 0")
	}

	runOut, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("stdlib_exec failed (exit err=%v): %s", err, string(runOut))
	}
	if got := string(bytes.TrimSpace(runOut)); got != "STDLIB_EXEC_OK" {
		t.Fatalf("unexpected stdout: %q, want %q", got, "STDLIB_EXEC_OK")
	}
	fi, _ := os.Stat(binPath)
	t.Logf("STDLIB_EXEC_OK: crc32=0x%08x fnv1a=0x%016x facts_non_runtime_funcs=%d (total_facts=%d, inlined by ftlc -O3) zero_alloc=true elf=%dB",
		wantCRC, wantFNV, checked, len(facts.Functions), fi.Size())
}
