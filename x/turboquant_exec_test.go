package x_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func TestTurboQuantStdlibLiveExecutionAndZeroAlloc(t *testing.T) {
	ftlc, err := c23.FindFTLC()
	if err != nil {
		t.Skip("ftlc not found")
	}

	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "kuda.toml")
	manifest := `[package]
name = "tq_exec"
version = "0.1.0"

[targets]
enabled = ["c23"]
`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	appSrc := `pkg tq_exec
import x.turboquant

func CheckFwhtAndNorm(mut v: []mut f32, ro: []f32) -> i32 {
    let n0: f32 = turboquant.L2NormSqF32(ro)
    turboquant.FwhtInplaceF32(v)
    let n1: f32 = turboquant.L2NormSqF32(ro)
    // Parseval identity for unnormalized FWHT of length 8: ||H*x||^2 = 8 * ||x||^2
    let diff: f32 = n1 - 8.0f32 * n0
    if diff < -0.01f32 || diff > 0.01f32 {
        return 10
    }
    return 0
}

func CheckPack2(idx: []u8, mut packed: []mut u8, packed_ro: []u8, mut out: []mut u8, out_ro: []u8) -> i32 {
    let n: usize = turboquant.Pack2bit(idx, packed)
    if n != 2 { return 20; }
    turboquant.Unpack2bit(packed_ro, out, idx.len)
    for i in 0..idx.len {
        if out_ro[i] != (idx[i] & 3) { return 21; }
    }
    return 0
}

func CheckPack3(idx: []u8, mut packed: []mut u8, packed_ro: []u8, mut out: []mut u8, out_ro: []u8) -> i32 {
    let n: usize = turboquant.Pack3bit(idx, packed)
    if n != 3 { return 30; }
    turboquant.Unpack3bit(packed_ro, out, idx.len)
    for i in 0..idx.len {
        if out_ro[i] != (idx[i] & 7) { return 31; }
    }
    return 0
}

func CheckPack4AndAdc(idx: []u8, mut packed: []mut u8, packed_ro: []u8, mut out: []mut u8, out_ro: []u8, lut: []f32) -> i32 {
    let n: usize = turboquant.Pack4bit(idx, packed)
    if n != 4 { return 40; }
    turboquant.Unpack4bit(packed_ro, out, idx.len)
    for i in 0..idx.len {
        if out_ro[i] != (idx[i] & 15) { return 41; }
    }
    let score: f32 = turboquant.AdcScoreLut4bit(packed_ro, lut, idx.len)
    var want: f32 = 0.0f32
    for i in 0..idx.len {
        want = want + lut[i * 16 + ((idx[i] & 15) as usize)]
    }
    let d: f32 = score - want
    if d < -0.001f32 || d > 0.001f32 { return 42; }
    return 0
}

func CheckQjlDot(a: []u64, b: []u64) -> i64 {
    return turboquant.QjlSignDotU64(a, b)
}
`
	if err := os.WriteFile(filepath.Join(tmpDir, "main.kd"), []byte(appSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	mod, _, err := pkg.CompileProject(manifestPath, pkg.Options{Target: ir.TargetC23})
	if err != nil {
		t.Fatalf("pkg.CompileProject(tq_exec) failed: %v", err)
	}
	c23Res, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit(tq_exec) failed: %v", err)
	}

	cDriver := `
#include <stdio.h>
int main(void) {
    float v[8] = {1.0f, -2.0f, 3.0f, -4.0f, 0.5f, 1.5f, -0.25f, 2.25f};
    int32_t rc = tq_exec_CheckFwhtAndNorm((kd_slice_mut_f32){v, 8}, (kd_slice_f32){v, 8});
    if (rc != 0) { printf("FAIL_FWHT=%d\n", rc); return rc; }

    uint8_t idx2[8] = {0, 1, 2, 3, 3, 2, 1, 0};
    uint8_t p2[2] = {0}, o2[8] = {0};
    rc = tq_exec_CheckPack2((kd_slice_u8){idx2, 8}, (kd_slice_mut_u8){p2, 2}, (kd_slice_u8){p2, 2}, (kd_slice_mut_u8){o2, 8}, (kd_slice_u8){o2, 8});
    if (rc != 0) { printf("FAIL_PACK2=%d\n", rc); return rc; }

    uint8_t idx3[8] = {0, 1, 2, 3, 4, 5, 6, 7};
    uint8_t p3[3] = {0}, o3[8] = {0};
    rc = tq_exec_CheckPack3((kd_slice_u8){idx3, 8}, (kd_slice_mut_u8){p3, 3}, (kd_slice_u8){p3, 3}, (kd_slice_mut_u8){o3, 8}, (kd_slice_u8){o3, 8});
    if (rc != 0) { printf("FAIL_PACK3=%d\n", rc); return rc; }

    uint8_t idx4[8] = {0, 3, 7, 15, 12, 9, 5, 1};
    uint8_t p4[4] = {0}, o4[8] = {0};
    float lut[8 * 16];
    for (int i = 0; i < 8 * 16; ++i) lut[i] = (float)(i + 1) * 0.125f;
    rc = tq_exec_CheckPack4AndAdc((kd_slice_u8){idx4, 8}, (kd_slice_mut_u8){p4, 4}, (kd_slice_u8){p4, 4}, (kd_slice_mut_u8){o4, 8}, (kd_slice_u8){o4, 8}, (kd_slice_f32){lut, 8 * 16});
    if (rc != 0) { printf("FAIL_PACK4_ADC=%d\n", rc); return rc; }

    uint64_t a[2] = {0xffffffffffffffffULL, 0xaaaaaaaaaaaaaaaaULL};
    uint64_t b[2] = {0xffffffffffffffffULL, 0x5555555555555555ULL};
    int64_t dot = tq_exec_CheckQjlDot((kd_slice_u64){a, 2}, (kd_slice_u64){b, 2});
    /* word 0: 64 matches (+64), word 1: 0 matches (-64) => total 0 */
    if (dot != 0) { printf("FAIL_QJL=%ld\n", (long)dot); return 50; }
    dot = tq_exec_CheckQjlDot((kd_slice_u64){a, 2}, (kd_slice_u64){a, 2});
    if (dot != 128) { printf("FAIL_QJL_SELF=%ld\n", (long)dot); return 51; }

    printf("TURBOQUANT_STDLIB_OK\n");
    return 0;
}
`
	cPath := filepath.Join(tmpDir, "tq_exec.c")
	binPath := filepath.Join(tmpDir, "tq_exec")
	factsPath := filepath.Join(tmpDir, "facts.json")
	if err := os.WriteFile(cPath, []byte(c23Res.Source+"\n"+cDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror",
		"--facts="+factsPath, cPath, "-o", binPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile tq_exec.c failed: %v\n%s", err, string(out))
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
	for _, fn := range facts.Functions {
		if !fn.Runtime && fn.Allocates != nil {
			t.Fatalf("ftlc --facts reported heap allocation in %s: %v", fn.Name, fn.Allocates)
		}
	}

	out, err := exec.Command(binPath).CombinedOutput()
	if err != nil {
		t.Fatalf("tq_exec failed: %v\n%s", err, string(out))
	}
	if got := string(bytes.TrimSpace(out)); got != "TURBOQUANT_STDLIB_OK" {
		t.Fatalf("unexpected stdout: %q", got)
	}
	fi, _ := os.Stat(binPath)
	t.Logf("TURBOQUANT_STDLIB_OK: zero_alloc=true elf=%dB (fwht+l2+pack2/3/4+qjl_dot+adc_lut_4bit)", fi.Size())
}
