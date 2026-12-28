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
func eq_digest(d: &Sha256Digest, want: [32]u8) -> bool {
    for i in 0..32 {
        if d.bytes[i] != want[i] {
            return false
        }
    }
    return true
}

@target(bin, wasm32)
func VerifyCrypto() -> u64 {
    // 1. NIST FIPS 180-4 SHA-256 vectors ("" / "abc" / 56-byte multi-block padding).
    var d0: Sha256Digest = Sha256Digest.{}
    let w0: [32]u8 = %s
    Sha256Oneshot(b"", &mut d0)
    if !eq_digest(&d0, w0) {
        return 10u64
    }

    var d1: Sha256Digest = Sha256Digest.{}
    let w1: [32]u8 = %s
    Sha256Oneshot(b"abc", &mut d1)
    if !eq_digest(&d1, w1) {
        return 11u64
    }

    // Exercise streaming sha256_update across chunk boundary + 56-byte padding block spill.
    var st: Sha256State = Sha256State.{}
    var d2: Sha256Digest = Sha256Digest.{}
    let w2: [32]u8 = %s
    Sha256Init(&mut st)
    Sha256Update(&mut st, b"abcdbcdecdefdefgefghfghighijhijk")
    Sha256Update(&mut st, b"ijkljklmklmnlmnomnopnopq")
    Sha256Final(&mut st, &mut d2)
    if !eq_digest(&d2, w2) {
        return 12u64
    }

    // 2. Castagnoli CRC-32C iSCSI vector ("123456789" == 0xe3069283).
    let crc_full: u32 = Crc32cBytes(b"123456789")
    let crc_split: u32 = Crc32cUpdate(Crc32cBytes(b"1234"), b"56789")
    if crc_full != 0xe3069283u32 || crc_split != 0xe3069283u32 {
        return 20u64
    }

    // 3. FNV-64a parity check.
    let fh: u64 = Fnv64aBytes(b"kuda-crypto")
    if fh != 0x%016xu64 {
        return 30u64
    }

    // 4. Official SipHash-2-4 test vector (key=00..0f, msg=00..0e len 15).
    let msg15: [15]u8 = [0u8, 1u8, 2u8, 3u8, 4u8, 5u8, 6u8, 7u8, 8u8, 9u8, 10u8, 11u8, 12u8, 13u8, 14u8]
    let k0: u64 = 0x0706050403020100u64
    let k1: u64 = 0x0f0e0d0c0b0a0908u64
    let sip: u64 = Siphash24U64(k0, k1, msg15)
    if sip != 0x%016xu64 {
        return 40u64
    }

    // 5. Hybrid Logical Clock monotonicity, 20-bit carry, and remote merge invariants.
    let t0: u64 = HlcPack(1000u64, 0u32)
    let t1: u64 = HlcTick(t0, 999u64) // clock skew backwards stays monotonic
    let t2: u64 = HlcTick(t1, 1000u64)
    let t3: u64 = HlcTick(t2, 1005u64) // wall advances -> resets logical to 0
    if !(t1 > t0 && t2 > t1 && t3 > t2) {
        return 50u64
    }
    if HlcPhysMs(t1) != 1000u64 || HlcLogical(t1) != 1u32 || HlcLogical(t3) != 0u32 {
        return 51u64
    }
    let remote: u64 = HlcPack(1005u64, 7u32)
    let merged: u64 = HlcMerge(t3, remote, 1002u64)
    if !(merged > t3 && merged > remote) || HlcPhysMs(merged) != 1005u64 || HlcLogical(merged) != 8u32 {
        return 52u64
    }
    let max_log: u64 = HlcPack(2000u64, 0xfffffu32)
    let carried: u64 = HlcTick(max_log, 2000u64)
    if !(carried > max_log) || HlcPhysMs(carried) != 2001u64 || HlcLogical(carried) != 0u32 {
        return 53u64
    }

    // Fold all results into a single checksum for bit-exact C23 == WASM32 comparison.
    var acc: u64 = (crc_full as u64) ^ fh ^ sip ^ merged ^ carried
    acc = acc ^ (d2.bytes[0] as u64) ^ ((d2.bytes[31] as u64) << 8u64)
    return acc
}

func main() -> i32 {
    let r: u64 = VerifyCrypto()
    if r == 0u64 || r <= 60u64 {
        return r as i32
    }
    println("CRYPTO_C23_OK={r}")
    return 0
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
	wMod = wMod.DCE(ir.TargetWasm32, "VerifyCrypto")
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
const got = BigInt.asUintN(64, exp.VerifyCrypto());
if (got <= 60n) throw new Error("VerifyCrypto failed with code " + got.toString());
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

// The oracle is independent of the table and chunking used in Kuda.
func TestStreamingCRC32C(t *testing.T) {
	src := checkStdlibSourceClean(t, "crypto")
	const size = 4097
	input := make([]byte, size)
	for i := range input {
		input[i] = byte((i * 197) ^ (i >> 3))
	}
	table := crc32.MakeTable(crc32.Castagnoli)
	var driver strings.Builder
	driver.WriteString(`
func CheckCrc(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    if Crc32cBytes(b"123456789") != 0xe3069283u32 { return 1 }
    if Crc32cUpdate(0x89abcdefu32, b"") != 0x89abcdefu32 { return 2 }
    for i in 0..buf.len { buf[i] = ((i*197) ^ (i>>3)) as u8 }
`)
	for i, n := range []int{0, 1, 2, 7, 8, 15, 16, 31, 32, 63, 64, 76, 80, 255, 256, 257, 4095, 4096, size} {
		want := crc32.Checksum(input[:n], table)
		fmt.Fprintf(&driver, "    if Crc32cBytes(ro[0..%d]) != 0x%08xu32 { return %d }\n", n, want, 10+i)
	}
	fmt.Fprintf(&driver, `
    for i in 0..82 {
        let first = Crc32cBytes(ro[1..i+1])
        if Crc32cUpdate(first, ro[i+1..82]) != 0x%08xu32 { return 40 }
    }
    if Crc32cUpdate(0x89abcdefu32, ro) != 0x%08xu32 { return 41 }
    return 0
}
`, crc32.Checksum(input[1:82], table), crc32.Update(0x89abcdef, table, input))
	runDualC23AndWasm32Buf(t, "std_crypto", "crypto", string(src)+driver.String(), "CheckCrc", size, 0, true)
}
