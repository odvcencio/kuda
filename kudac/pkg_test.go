package kudac

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
)

func TestPkgPureKudaManifestDAGCapFirewallAndLockVerify(t *testing.T) {
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	srcKD, err := os.ReadFile("pkg.kd")
	if err != nil {
		t.Fatalf("read pkg.kd: %v", err)
	}

	// 1. Strict lint audit (Watch-Out #3 pure in-memory, 0 errors, 0 warnings).
	lintRep, err := lint.LintKDSource("pkg.kd", srcKD, lint.Options{
		Strict:              true,
		CheckArchInvariants: true,
	})
	if err != nil {
		t.Fatalf("lint pkg.kd failed: %v", err)
	}
	if !lintRep.Passed {
		t.Fatalf("lint pkg.kd reported %d errors, %d warnings: %+v", lintRep.Errors, lintRep.Warnings, lintRep.Findings)
	}

	// 2. Standalone frontend compile check (0 diagnostics) + zero OS/memfs runtime check.
	libMod, libDiags, err := frontend.Compile("pkg.kd", srcKD)
	if err != nil {
		t.Fatalf("frontend.Compile(pkg.kd) failed: %v\n%s", err, frontend.RenderDiagnostics(srcKD, libDiags))
	}
	if len(libDiags) != 0 {
		t.Fatalf("unexpected diagnostics compiling pkg.kd: %v", libDiags)
	}
	libC23, err := c23.Emit(libMod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatalf("c23.Emit(pkg.kd): %v", err)
	}
	for _, forbidden := range []string{"KD_NEED_OS_IO", "KD_NEED_PLAN9_NS", "KD_NEED_MMAP", "KUDA_NEED_CONCURRENCY"} {
		if strings.Contains(libC23.Source, forbidden) {
			t.Fatalf("pure kudac/pkg.kd unexpectedly pulled in %s", forbidden)
		}
	}

	// 3. Build real manifest + SHA-256 test vectors in Go and compile combined driver via ftlc -O3.
	const sampleToml = `[package]
name = "demo_app"
version = "0.5.0"
edition = "2026"

[workspace]
members = ["core", "cli"]

[targets]
enabled = ["c23", "wasm32"]

[capabilities]
allow = ["/fs:ro", "/clock:ro"]

[dependencies]
mathlib = { path = "../mathlib", version = "1.0.0", pure = true, caps = [] }
storage = { path = "../storage", version = "1.2.0", caps = ["/fs:rw"] }
lowlevel = { path = "../lowlevel", version = "0.3.0", caps = ["/unsafe/raw:rw"], unsafe = true }
`
	const srcPayload = "pkg demo_app\npub fn main() -> i32 { return 0; }\n"
	wantSHA := sha256.Sum256([]byte(srcPayload))
	var shaBytesLit strings.Builder
	shaBytesLit.WriteString("[")
	for i, b := range wantSHA {
		if i > 0 {
			shaBytesLit.WriteString(", ")
		}
		fmt.Fprintf(&shaBytesLit, "%du8", b)
	}
	shaBytesLit.WriteString("]")

	// Also verify real repo examples/kdgrep/kuda.toml parses cleanly.
	kdgrepToml, err := os.ReadFile(filepath.Join("..", "examples", "kdgrep", "kuda.toml"))
	if err != nil {
		t.Fatalf("read examples/kdgrep/kuda.toml: %v", err)
	}

	driverKD := fmt.Sprintf(`
pub fn main() -> i32 {
    // 1. Parse rich kuda.toml manifest.
    let m: []u8 = str::as_bytes(%q);
    let sum: ManifestSummary = pkg_parse_manifest(m);
    if !sum.ok || sum.err_code != PKG_OK { return 1; }
    if sum.member_count != 2 || sum.dep_count != 3 || sum.target_count != 2 { return 2; }
    if sum.caps_mask != (PKG_CAP_FS_RO | PKG_CAP_CLOCK_RO) { return 3; }

    // 2. Parse real examples/kdgrep/kuda.toml.
    let km: []u8 = str::as_bytes(%q);
    let ksum: ManifestSummary = pkg_parse_manifest(km);
    if !ksum.ok || ksum.target_count != 1 { return 4; }
    // Restore demo_app slabs for ceiling checks.
    let _rsum: ManifestSummary = pkg_parse_manifest(m);

    // 3. Capability-ceiling firewall checks (KD4305 / KD4306).
    if pkg_check_ceiling(0, 0u64) != PKG_OK { return 5; }
    if pkg_check_ceiling(0, PKG_CAP_FS_RO) != PKG_ERR_CAP_ESC { return 6; }
    if pkg_check_ceiling(0, PKG_CAP_UNSAFE_RAW) != PKG_ERR_UNSAFE { return 7; }
    if pkg_check_ceiling(1, PKG_CAP_FS_RO) != PKG_OK { return 8; }
    if pkg_check_ceiling(1, PKG_CAP_FS_RW) != PKG_OK { return 9; }
    if pkg_check_ceiling(1, PKG_CAP_NET_RO) != PKG_ERR_CAP_ESC { return 10; }
    if pkg_check_ceiling(1, PKG_CAP_UNSAFE_FFI) != PKG_ERR_UNSAFE { return 11; }
    if pkg_check_ceiling(2, PKG_CAP_UNSAFE_RAW) != PKG_OK { return 12; }
    if pkg_check_ceiling(2, PKG_CAP_UNSAFE_ASM) != PKG_ERR_CAP_ESC { return 13; }

    // 4. 4-package diamond DAG topological sort: 0(app) -> 1(b), 2(c); 1,2 -> 3(base).
    if pkg_dag_reset(4) != PKG_OK { return 14; }
    if pkg_dag_add_dep(0, 1) != PKG_OK { return 15; }
    if pkg_dag_add_dep(0, 2) != PKG_OK { return 16; }
    if pkg_dag_add_dep(1, 3) != PKG_OK { return 17; }
    if pkg_dag_add_dep(2, 3) != PKG_OK { return 18; }
    let tr: TopoResult = pkg_dag_topo_sort();
    if !tr.ok || tr.sorted_count != 4 { return 19; }
    let t0: u32 = pkg_dag_sorted_at(0);
    let t1: u32 = pkg_dag_sorted_at(1);
    let t2: u32 = pkg_dag_sorted_at(2);
    let t3: u32 = pkg_dag_sorted_at(3);
    if t0 != 3 || t1 != 1 || t2 != 2 || t3 != 0 {
        return 20;
    }

    // 5. Import cycle detection (KD5001): 0 -> 1 -> 2 -> 0.
    if pkg_dag_reset(3) != PKG_OK { return 21; }
    let _e1: u32 = pkg_dag_add_dep(0, 1);
    let _e2: u32 = pkg_dag_add_dep(1, 2);
    let _e3: u32 = pkg_dag_add_dep(2, 0);
    let cyc: TopoResult = pkg_dag_topo_sort();
    if cyc.ok || cyc.err_code != PKG_ERR_CYCLE { return 22; }

    // 6. SHA-256 lockfile digest verification + 1-byte tamper detection (KD5010).
    let payload: []u8 = str::as_bytes(%q);
    let expected: [32]u8 = %s;
    if pkg_verify_sha256(payload, expected) != PKG_OK { return 23; }
    if pkg_sha_word(0) != %du32 { return 25; }
    let tampered: []u8 = str::as_bytes(%q);
    if pkg_verify_sha256(tampered, expected) != PKG_ERR_TAMPER { return 24; }

    println("PKG_OK deps={} members={} topo={},{},{},{} cycle={} cap={} unsafe={} tamper={}",
        sum.dep_count, sum.member_count,
        t0, t1, t2, t3,
        cyc.err_code, PKG_ERR_CAP_ESC, PKG_ERR_UNSAFE, PKG_ERR_TAMPER);
    return 0;
}
`, sampleToml, string(kdgrepToml), srcPayload, shaBytesLit.String(), binary.BigEndian.Uint32(wantSHA[:4]), "pkg demo_app\npub fn main() -> i32 { return 1; }\n")

	// Note: driver uses println for human-readable assertion output, while pure pkg_* funcs keep syscall: null.
	combined := string(srcKD) + "\n" + driverKD
	mod, diags, err := frontend.Compile("pkg_combined.kd", []byte(combined))
	if err != nil {
		t.Fatalf("frontend.Compile(combined) failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(combined), diags))
	}
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	outBin := filepath.Join(t.TempDir(), "kudac_pkg_test")
	rr, err := c23.Run(ctx, mod, c23.BuildOptions{
		OutputPath: outBin,
		OptLevel:   "-O3",
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v\nstdout=%q stderr=%q", err, rr.Stdout, rr.Stderr)
	}
	if rr.ExitCode != 0 {
		t.Fatalf("kudac_pkg_test exited %d stdout=%q stderr=%q", rr.ExitCode, rr.Stdout, rr.Stderr)
	}
	if !rr.Build.AllZeroAlloc {
		t.Fatalf("expected AllZeroAlloc=true on kudac/pkg.kd, facts=%s", string(rr.Build.FactsRaw))
	}
	// Verify every pure pkg_* function has syscall: null and allocates: null!
	pureChecked := 0
	for _, f := range rr.Build.Facts {
		if strings.Contains(f.Name, "pkg_") {
			pureChecked++
			if f.Allocates != nil {
				t.Fatalf("pure func %s allocated: %+v", f.Name, f.Allocates)
			}
			if len(f.Syscall) != 0 && string(f.Syscall) != "null" {
				t.Fatalf("pure func %s made syscall: %s", f.Name, string(f.Syscall))
			}
		}
	}
	if pureChecked == 0 {
		t.Fatalf("expected pure pkg_* functions in ftlc --facts output")
	}
	t.Logf("kudac/pkg.kd (ftlc): elf=%d B zero_alloc=%v pure_funcs=%d out=%q",
		rr.Build.BinarySize, rr.Build.AllZeroAlloc, pureChecked, strings.TrimSpace(rr.Stdout))
}
