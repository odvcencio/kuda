package stdlib_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
)

func TestStdlibPQCFIPS202NTTConstantTimeAndIntervals(t *testing.T) {
	ftlc := findFTLC()
	if ftlc == "" {
		t.Skip("ftlc not found")
	}
	node := findNodePortable()
	if node == "" {
		t.Skip("node not found")
	}

	pqcBytes, err := os.ReadFile("pqc.kd")
	if err != nil {
		t.Fatalf("read pqc.kd: %v", err)
	}
	// 1. Strict Watch-Out lint check (0 errors / 0 warnings).
	lrep, err := lint.LintKDSource("stdlib/pqc.kd", pqcBytes, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint.LintKDSource: %v", err)
	}
	if len(lrep.Findings) != 0 {
		t.Fatalf("expected 0 lint findings on pqc.kd, got %+v", lrep.Findings)
	}

	// 2. Append scalar/slice harness functions testing SHA3-256, SHAKE256, ML-KEM NTT round-trip, CT ops, Intervals.
	driverKD := string(pqcBytes) + `
pub fn test_ct() -> i32 {
    if ct_select_u32(0xffffffff, 111, 222) != 111 { return 1; }
    if ct_select_u32(0, 111, 222) != 222 { return 2; }
    if ct_select_i16(-1, -17, 42) != -17 { return 3; }
    if ct_lt_u32(3, 9) != 0xffffffff || ct_lt_u32(9, 3) != 0 || ct_lt_u32(5, 5) != 0 { return 4; }
    if ct_eq_u64(0x1234, 0x1234) != 1 || ct_eq_u64(0x1234, 0x1235) != 0 { return 5; }
    return 0;
}

pub fn test_barrett_mont() -> i32 {
    if barrett_reduce(3329) != 0 { return 10; }
    if barrett_reduce(3330) != 1 { return 11; }
    if barrett_reduce(-1) != 3328 { return 12; }
    if barrett_reduce(-3329) != 0 { return 13; }
    // montgomery_reduce(a) * 2^16 == a (mod 3329)
    let r: i32 = montgomery_reduce(1234567) as i32;
    let check: i32 = ((r * 65536 - 1234567) % 3329 + 3329) % 3329;
    if check != 0 { return 14; }
    return 0;
}

pub fn test_intervals() -> i32 {
    let a: IntervalF64 = IntervalF64.{ lo: 0.1, hi: 0.1 };
    let b: IntervalF64 = IntervalF64.{ lo: 0.2, hi: 0.2 };
    let s: IntervalF64 = iv_f64_add(a, b);
    if !iv_f64_contains(s, 0.3) { return 20; }
    let p: IntervalF64 = iv_f64_mul(IntervalF64.{ lo: -2.0, hi: 3.0 }, IntervalF64.{ lo: -4.0, hi: 5.0 });
    if p.lo > -12.0 || p.hi < 15.0 { return 21; }
    let d: IntervalI64 = iv_i64_sub(IntervalI64.{ lo: 10, hi: 20 }, IntervalI64.{ lo: 1, hi: 5 });
    if d.lo != 5 || d.hi != 19 { return 22; }
    return 0;
}
`
	mod, diags, err := frontend.Compile("stdlib/pqc_test_wrap.kd", []byte(driverKD))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile(pqc) failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(driverKD), diags))
	}

	const (
		wantSHA3Empty  = "a7ffc6f8bf1ed76651c14756a061d662f580ff4de43b49fa82d80a4b80f8434a"
		wantSHA3ABC    = "3a985da74fe225b2045c172d6bd390bd855f086e3e9d525b46bfe24511431532"
		wantSHAKEEmpty = "46b9dd2b0ba88d13233b3feb743eeb243fcd52ea62b81b82b50c27646ed5762f"
	)

	tmp := t.TempDir()

	// 3. Backend A: C23 via ftlc -O3 --facts (zero_alloc=true!)
	cRes, err := c23.Emit(mod, c23.Options{})
	if err != nil {
		t.Fatalf("c23.Emit failed: %v", err)
	}
	cDriver := `
#include <stdio.h>
static void print_hex(const uint8_t *b, int n) {
    for (int i = 0; i < n; ++i) printf("%02x", b[i]);
}
int main(void) {
    int32_t rc = std_pqc_test_ct();
    if (rc != 0) { printf("FAIL_CT=%d\n", rc); return rc; }
    rc = std_pqc_test_barrett_mont();
    if (rc != 0) { printf("FAIL_MOD=%d\n", rc); return rc; }
    rc = std_pqc_test_intervals();
    if (rc != 0) { printf("FAIL_IV=%d\n", rc); return rc; }

    uint64_t st[25] = {0};
    uint8_t out[32] = {0};
    uint8_t empty[1] = {0};
    uint8_t abc[3] = {'a', 'b', 'c'};

    std_pqc_sha3_256_oneshot((kd_slice_u8){empty, 0}, (kd_slice_mut_u64){st, 25}, (kd_slice_u64){st, 25}, (kd_slice_mut_u8){out, 32});
    print_hex(out, 32); printf(" ");

    std_pqc_sha3_256_oneshot((kd_slice_u8){abc, 3}, (kd_slice_mut_u64){st, 25}, (kd_slice_u64){st, 25}, (kd_slice_mut_u8){out, 32});
    print_hex(out, 32); printf(" ");

    std_pqc_shake256_squeeze((kd_slice_u8){empty, 0}, (kd_slice_mut_u64){st, 25}, (kd_slice_u64){st, 25}, (kd_slice_mut_u8){out, 32}, 32);
    print_hex(out, 32); printf(" ");

    int16_t poly[256], orig[256];
    for (int i = 0; i < 256; ++i) {
        poly[i] = (int16_t)((i * 97 + 13) % 3329);
        orig[i] = poly[i];
    }
    std_pqc_ntt_256((kd_slice_mut_i16){poly, 256}, (kd_slice_i16){poly, 256});
    std_pqc_inv_ntt_256((kd_slice_mut_i16){poly, 256}, (kd_slice_i16){poly, 256});
    int ntt_ok = 1;
    for (int i = 0; i < 256; ++i) {
        if (poly[i] != orig[i]) {
            printf("NTT_MISMATCH %d:%d!=%d\n", i, poly[i], orig[i]);
            return 30;
        }
    }
    printf("NTT_OK=%d CT_EQ=%lu\n", ntt_ok, (unsigned long)std_pqc_ct_eq_bytes32((kd_slice_u8){out, 32}, (kd_slice_u8){out, 32}));
    return 0;
}
`
	cp := filepath.Join(tmp, "pqc.c")
	bp := filepath.Join(tmp, "pqc_bin")
	fp := filepath.Join(tmp, "facts.json")
	if err := os.WriteFile(cp, []byte(cRes.Source+"\n"+cDriver), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(ftlc, "--cache=off", "-std=gnu23", "-O3", "-Wall", "-Wextra", "-Werror", "--facts="+fp, cp, "-o", bp).CombinedOutput(); err != nil {
		t.Fatalf("ftlc compile failed: %v\n%s", err, string(out))
	}
	fraw, err := os.ReadFile(fp)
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
	if err := json.Unmarshal(fraw, &facts); err != nil {
		t.Fatal(err)
	}
	for _, fn := range facts.Functions {
		if !fn.Runtime && fn.Allocates != nil {
			t.Fatalf("ftlc --facts found heap allocation in %s: %v", fn.Name, fn.Allocates)
		}
	}
	cOut, err := exec.Command(bp).CombinedOutput()
	if err != nil {
		t.Fatalf("pqc native run failed: %v\n%s", err, string(cOut))
	}
	cFields := strings.Fields(string(bytes.TrimSpace(cOut)))
	if len(cFields) != 5 {
		t.Fatalf("unexpected C23 output: %q", string(cOut))
	}
	if cFields[0] != wantSHA3Empty || cFields[1] != wantSHA3ABC || cFields[2] != wantSHAKEEmpty {
		t.Fatalf("FIPS 202 mismatch:\n  got:  %v\n  want: [%s %s %s]", cFields[:3], wantSHA3Empty, wantSHA3ABC, wantSHAKEEmpty)
	}

	// 4. Backend B: freestanding 0-import WASM32 live in Node!
	art, err := wasm32.EmitArtifact(mod)
	if err != nil {
		t.Fatalf("wasm32.EmitArtifact(pqc) failed: %v", err)
	}
	wp := filepath.Join(tmp, "pqc.wasm")
	if err := os.WriteFile(wp, art.Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	js := `
import fs from "node:fs";
import assert from "node:assert/strict";
const bytes = fs.readFileSync(process.argv[2]);
const { instance } = await WebAssembly.instantiate(bytes, {});
const ex = instance.exports;
const mem = ex.memory;
const sl = (ptr, len) => (BigInt(len) << 32n) | BigInt(ptr);
const hex = (ptr, len) => Array.from(new Uint8Array(mem.buffer, ptr, len)).map(b => b.toString(16).padStart(2, "0")).join("");

assert.equal(ex.test_ct(), 0);
assert.equal(ex.test_barrett_mont(), 0);
assert.equal(ex.test_intervals(), 0);

const stPtr = 16384;
const outPtr = 16384 + 256;
const abcPtr = 16384 + 512;
const polyPtr = 16384 + 1024;
new Uint8Array(mem.buffer, abcPtr, 3).set([97, 98, 99]);

ex.sha3_256_oneshot(sl(abcPtr, 0), sl(stPtr, 25), sl(stPtr, 25), sl(outPtr, 32));
const h0 = hex(outPtr, 32);
ex.sha3_256_oneshot(sl(abcPtr, 3), sl(stPtr, 25), sl(stPtr, 25), sl(outPtr, 32));
const h1 = hex(outPtr, 32);
ex.shake256_squeeze(sl(abcPtr, 0), sl(stPtr, 25), sl(stPtr, 25), sl(outPtr, 32), 32);
const h2 = hex(outPtr, 32);

const orig = new Int16Array(256);
const pv = new Int16Array(mem.buffer, polyPtr, 256);
for (let i = 0; i < 256; i++) {
  orig[i] = (i * 97 + 13) % 3329;
  pv[i] = orig[i];
}
ex.ntt_256(sl(polyPtr, 256), sl(polyPtr, 256));
ex.inv_ntt_256(sl(polyPtr, 256), sl(polyPtr, 256));
const pv2 = new Int16Array(mem.buffer, polyPtr, 256);
for (let i = 0; i < 256; i++) {
  assert.equal(pv2[i], orig[i], "NTT mismatch at " + i);
}
console.log([h0, h1, h2, "NTT_OK=1", "CT_EQ=" + ex.ct_eq_bytes32(sl(outPtr, 32), sl(outPtr, 32))].join(" "));
`
	jp := filepath.Join(tmp, "run.mjs")
	if err := os.WriteFile(jp, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	wOut, err := exec.Command(node, jp, wp).CombinedOutput()
	if err != nil {
		t.Fatalf("node wasm32 pqc failed: %v\n%s", err, string(wOut))
	}
	wFields := strings.Fields(string(bytes.TrimSpace(wOut)))
	if strings.Join(cFields, " ") != strings.Join(wFields, " ") {
		t.Fatalf("C23 vs WASM32 mismatch:\n  C23:  %v\n  WASM: %v", cFields, wFields)
	}
	if _, err := hex.DecodeString(wFields[0]); err != nil {
		t.Fatal(err)
	}
	t.Logf("PQC OK: lint=0 diags=0 ftlc_zero_alloc=true wasm32=%dB C23==WASM32 SHA3/SHAKE256/ML-KEM-NTT-256 bit-exact", len(art.Bytes))
}
