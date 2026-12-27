package stdlib_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
)

func sha256ArrayLiteral(s string) string {
	sum := sha256.Sum256([]byte(s))
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("0x%02xu8", b)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func TestStdlibCryptoVectorsC23AndWasm32(t *testing.T) {
	srcBytes, err := os.ReadFile("crypto.kd")
	if err != nil {
		t.Fatalf("read crypto.kd: %v", err)
	}

	// 1. Parse + frontend.Compile (0 diagnostics).
	_, diags, err := frontend.Compile("crypto.kd", srcBytes)
	if err != nil || len(diags) != 0 {
		t.Fatalf("crypto.kd compile failed: err=%v\n%s", err, frontend.RenderDiagnostics(srcBytes, diags))
	}

	// 2. Architectural Watch-Out + quality lint (0 errors, 0 warnings, KD7003 clean).
	rep, err := lint.LintKDSource("crypto.kd", srcBytes, lint.Options{Strict: true, CheckArchInvariants: true})
	if err != nil {
		t.Fatalf("lint.LintKDSource error: %v", err)
	}
	if !rep.Passed || rep.Errors != 0 || rep.Warnings != 0 {
		t.Fatalf("crypto.kd lint failed: errors=%d warnings=%d findings=%+v", rep.Errors, rep.Warnings, rep.Findings)
	}

	// Cross-check reference vectors in Go.
	iscsi := crc32.Checksum([]byte("123456789"), crc32.MakeTable(crc32.Castagnoli))
	if iscsi != 0xe3069283 {
		t.Fatalf("unexpected Go CRC-32C vector: 0x%08x", iscsi)
	}
	fnvH := fnv.New64a()
	_, _ = fnvH.Write([]byte("kuda-crypto"))
	wantFNV := fnvH.Sum64()

	// Official SipHash-2-4 test vector: key = 00..0f, msg = 00..0e (15 bytes) -> 0xa129ca6149be45e5.
	const wantSip = uint64(0xa129ca6149be45e5)

	// Confirm NIST SHA-256 prefixes match Go stdlib.
	for _, tc := range []struct {
		msg    string
		prefix string
	}{
		{"", "e3b0c44298fc1c14"},
		{"abc", "ba7816bf8f01cfea"},
		{"abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq", "248d6a61d20638b8"},
	} {
		sum := sha256.Sum256([]byte(tc.msg))
		got := hex.EncodeToString(sum[:])
		if !strings.HasPrefix(got, tc.prefix) {
			t.Fatalf("Go sha256(%q) = %s missing prefix %s", tc.msg, got, tc.prefix)
		}
	}

	driver := fmt.Sprintf(`
fn eq_digest(d: &Sha256Digest, want: [32]u8) -> bool {
    for i in 0..32 {
        if d.bytes[i] != want[i] {
            return false;
        }
    }
    return true;
}

@target(c23, wasm32)
pub fn verify_crypto() -> u64 {
    // 1. NIST FIPS 180-4 SHA-256 vectors ("" / "abc" / 56-byte multi-block padding).
    let mut d0: Sha256Digest = Sha256Digest.{};
    let w0: [32]u8 = %s;
    sha256_oneshot(b"", &mut d0);
    if !eq_digest(&d0, w0) {
        return 10u64;
    }

    let mut d1: Sha256Digest = Sha256Digest.{};
    let w1: [32]u8 = %s;
    sha256_oneshot(b"abc", &mut d1);
    if !eq_digest(&d1, w1) {
        return 11u64;
    }

    // Exercise streaming sha256_update across chunk boundary + 56-byte padding block spill.
    let mut st: Sha256State = Sha256State.{};
    let mut d2: Sha256Digest = Sha256Digest.{};
    let w2: [32]u8 = %s;
    sha256_init(&mut st);
    sha256_update(&mut st, b"abcdbcdecdefdefgefghfghighijhijk");
    sha256_update(&mut st, b"ijkljklmklmnlmnomnopnopq");
    sha256_final(&mut st, &mut d2);
    if !eq_digest(&d2, w2) {
        return 12u64;
    }

    // 2. Castagnoli CRC-32C iSCSI vector ("123456789" == 0xe3069283).
    let crc_full: u32 = crc32c_bytes(b"123456789");
    let crc_split: u32 = crc32c_update(crc32c_bytes(b"1234"), b"56789");
    if crc_full != 0xe3069283u32 || crc_split != 0xe3069283u32 {
        return 20u64;
    }

    // 3. FNV-64a parity check.
    let fh: u64 = fnv64a_bytes(b"kuda-crypto");
    if fh != 0x%016xu64 {
        return 30u64;
    }

    // 4. Official SipHash-2-4 test vector (key=00..0f, msg=00..0e len 15).
    let msg15: [15]u8 = [0u8, 1u8, 2u8, 3u8, 4u8, 5u8, 6u8, 7u8, 8u8, 9u8, 10u8, 11u8, 12u8, 13u8, 14u8];
    let k0: u64 = 0x0706050403020100u64;
    let k1: u64 = 0x0f0e0d0c0b0a0908u64;
    let sip: u64 = siphash24_u64(k0, k1, msg15);
    if sip != 0x%016xu64 {
        return 40u64;
    }

    // 5. Hybrid Logical Clock monotonicity, 20-bit carry, and remote merge invariants.
    let t0: u64 = hlc_pack(1000u64, 0u32);
    let t1: u64 = hlc_tick(t0, 999u64); // clock skew backwards stays monotonic
    let t2: u64 = hlc_tick(t1, 1000u64);
    let t3: u64 = hlc_tick(t2, 1005u64); // wall advances -> resets logical to 0
    if !(t1 > t0 && t2 > t1 && t3 > t2) {
        return 50u64;
    }
    if hlc_phys_ms(t1) != 1000u64 || hlc_logical(t1) != 1u32 || hlc_logical(t3) != 0u32 {
        return 51u64;
    }
    let remote: u64 = hlc_pack(1005u64, 7u32);
    let merged: u64 = hlc_merge(t3, remote, 1002u64);
    if !(merged > t3 && merged > remote) || hlc_phys_ms(merged) != 1005u64 || hlc_logical(merged) != 8u32 {
        return 52u64;
    }
    let max_log: u64 = hlc_pack(2000u64, 0xfffffu32);
    let carried: u64 = hlc_tick(max_log, 2000u64);
    if !(carried > max_log) || hlc_phys_ms(carried) != 2001u64 || hlc_logical(carried) != 0u32 {
        return 53u64;
    }

    // Fold all results into a single checksum for bit-exact C23 == WASM32 comparison.
    let mut acc: u64 = (crc_full as u64) ^ fh ^ sip ^ merged ^ carried;
    acc = acc ^ (d2.bytes[0] as u64) ^ ((d2.bytes[31] as u64) << 8u64);
    return acc;
}

pub fn main() -> i32 {
    let r: u64 = verify_crypto();
    if r == 0u64 || r <= 60u64 {
        return r as i32;
    }
    println("CRYPTO_C23_OK={}", r);
    return 0;
}
`,
		sha256ArrayLiteral(""),
		sha256ArrayLiteral("abc"),
		sha256ArrayLiteral("abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq"),
		wantFNV,
		wantSip,
	)

	combined := string(srcBytes) + driver

	// 3. Native C23 compilation via ftlc -O3 --facts (zero_alloc=true!).
	cMod, cDiags, err := frontend.Compile("crypto_driver.kd", []byte(combined))
	if err != nil {
		t.Fatalf("combined C23 compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(combined), cDiags))
	}
	if _, ferr := c23.FindFTLC(); ferr != nil {
		t.Fatalf("ftlc required for zero-alloc proof: %v", ferr)
	}
	rr, err := c23.Run(context.Background(), cMod, c23.BuildOptions{
		OutputPath: filepath.Join(t.TempDir(), "crypto_bin"),
		NoCache:    true,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if rr.ExitCode != 0 {
		t.Fatalf("c23 crypto driver failed exit=%d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true across crypto functions, facts=%s", string(rr.Build.FactsRaw))
	}
	t.Logf("C23 crypto OK: binary=%d B zero_alloc=%v user_funcs=%d stdout=%s",
		rr.Build.BinarySize, rr.Build.AllZeroAlloc, rr.Build.UserFuncCount, strings.TrimSpace(rr.Stdout))

	// 4. Freestanding WASM32 (0 host imports) + live Node differential parity vs C23!
	wMod, wDiags, err := frontend.Compile("crypto_driver.kd", []byte(combined), frontend.WithPtrSize(4))
	if err != nil {
		t.Fatalf("combined WASM32 compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(combined), wDiags))
	}
	wMod = wMod.DCE(ir.TargetWasm32, "verify_crypto")
	wasmBytes, err := wasm32.Emit(wMod)
	if err != nil {
		t.Fatalf("wasm32.Emit failed: %v", err)
	}
	nodeBin, nerr := exec.LookPath("node")
	if nerr != nil {
		if envNode := os.Getenv("KUDA_NODE"); envNode != "" {
			if _, serr := os.Stat(envNode); serr == nil {
				nodeBin, nerr = envNode, nil
			}
		}
	}
	if nerr != nil {
		if home, herr := os.UserHomeDir(); herr == nil && home != "" {
			matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
			if len(matches) > 0 {
				nodeBin, nerr = matches[len(matches)-1], nil
			}
		}
	}
	if nerr != nil {
		t.Fatalf("node required for live WASM32 proof: %v", nerr)
	}
	jsCheck := `
const fs = require("fs");
const mod = new WebAssembly.Module(fs.readFileSync(process.argv[2]));
const imports = WebAssembly.Module.imports(mod);
if (imports.length !== 0) throw new Error("expected 0 host imports, got " + imports.length + ": " + JSON.stringify(imports));
const exp = new WebAssembly.Instance(mod).exports;
const got = BigInt.asUintN(64, exp.verify_crypto());
if (got <= 60n) throw new Error("verify_crypto failed with code " + got.toString());
console.log("CRYPTO_WASM_OK=" + got.toString());
`
	tmp := t.TempDir()
	pw := filepath.Join(tmp, "crypto.wasm")
	pj := filepath.Join(tmp, "run.js")
	_ = os.WriteFile(pw, wasmBytes, 0o644)
	_ = os.WriteFile(pj, []byte(jsCheck), 0o644)
	out, err := exec.Command(nodeBin, pj, pw).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "CRYPTO_WASM_OK=") {
		t.Fatalf("Node WASM32 crypto check failed: %v\n%s", err, string(out))
	}
	c23Dec := strings.TrimPrefix(strings.TrimSpace(rr.Stdout), "CRYPTO_C23_OK=")
	wasmDec := strings.TrimPrefix(strings.TrimSpace(string(out)), "CRYPTO_WASM_OK=")
	if c23Dec != wasmDec {
		t.Fatalf("C23 vs WASM32 digest mismatch: c23=%s wasm=%s", c23Dec, wasmDec)
	}
	t.Logf("WASM32 crypto OK: size=%d B imports=0 parity=EXACT (%s == %s)", len(wasmBytes), c23Dec, wasmDec)
}
