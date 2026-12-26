package cellrun

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/odvcencio/cells"
	"github.com/odvcencio/kuda/emit/c23"
)

const minimalHelloCellLC = `
pkg hello_cell

@wire(size = 24, align = 4)
@derive(Eq, Debug, Wire)
pub struct GsxmHeader {
    pub magic: u32le = 0x4d585347,
    pub version: u16le = 1,
    pub opcode: u16le,
    pub request_id: u32le,
    pub payload_size: u32le,
    pub status: i32le,
    pub flags: u32le,
}

@assert_fact(allocates == none)
pub fn verify_budget(budget_t: Duration, budget_b: Bytes) -> u64 {
    let total_t: Duration = budget_t + 10ms;
    let total_b: Bytes = budget_b + 64KiB;
    return total_t.as_u64() + total_b.as_u64();
}

@assert_fact(allocates == none)
pub fn main() -> i32 uses /fs/workspace:ro, /clock:ro {
    let hdr: GsxmHeader = GsxmHeader.{
        opcode: 3,
        request_id: 7,
        payload_size: 64,
        status: 0,
        flags: 1,
    };
    let score: u64 = verify_budget(5ms, 4KiB);
    arena scratch(4KiB) {
        let buf = scratch.alloc_zeroed(64);
        assert(buf.len == 64);
    }
    println("HELLO_KUDA_TIER1_CELL");
    println(score);
    if hdr.magic == 0x4d585347 && hdr.version == 1 && @sizeof(GsxmHeader) == 24 {
        return 0;
    }
    return 1;
}
`

func requireLinuxCellEnv(t *testing.T) {
	t.Helper()
	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	if runtime.GOOS != "linux" {
		t.Skipf("Tier-1 Linux namespace cell test requires linux (got %s)", runtime.GOOS)
	}
}

func TestCompileAndRunMinimalKudaInTier1Cell(t *testing.T) {
	requireLinuxCellEnv(t)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	tmpDir := t.TempDir()
	lcPath := filepath.Join(tmpDir, "hello_cell.kd")
	if err := os.WriteFile(lcPath, []byte(minimalHelloCellLC), 0o644); err != nil {
		t.Fatalf("write hello_cell.kd: %v", err)
	}
	receiptPath := filepath.Join(tmpDir, "hello_cell.kdreceipt.json")
	binSavePath := filepath.Join(tmpDir, "hello_cell.elf")

	opts := DefaultOptions()
	opts.ReceiptPath = receiptPath
	opts.BinaryOutputPath = binSavePath
	opts.DiffOpt = true

	res, err := RunFile(ctx, lcPath, opts)
	if err != nil {
		t.Fatalf("RunFile failed: %v", err)
	}

	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0, got exit=%d signal=%q reason=%q stdout=%q stderr=%q",
			res.ExitCode, res.Signal, res.Reason, res.Stdout, res.Stderr)
	}
	if !strings.Contains(res.Stdout, "HELLO_KUDA_TIER1_CELL\n") {
		t.Fatalf("unexpected stdout: %q", res.Stdout)
	}
	// 5ms + 10ms = 15_000_000 ns; 4KiB + 64KiB = 69632 B => sum = 15069632
	if !strings.Contains(res.Stdout, "15069632\n") {
		t.Fatalf("expected physical unit sum 15069632 in stdout, got: %q", res.Stdout)
	}
	if res.BinarySize <= 0 || res.BinarySize >= 20*1024 {
		t.Fatalf("expected tiny <20KB static ELF, got %d bytes", res.BinarySize)
	}
	if !res.AllZeroAlloc {
		t.Fatalf("expected 100%% zero-alloc (allocates: null) in ftlc --facts")
	}
	if res.Tier != cells.TierHardened {
		t.Fatalf("expected TierHardened (Tier 1), got tier %d", res.Tier)
	}
	if res.LandlockABI < 1 {
		t.Fatalf("expected Landlock ABI >= 1, got %d", res.LandlockABI)
	}
	if !res.OverlayFS {
		t.Fatalf("expected private overlayfs mount in Tier-1 cell")
	}
	if !res.NetworkIsolated {
		t.Fatalf("expected network isolation (--network none)")
	}
	if !res.Seccomp.Enabled || res.Seccomp.FilterInsns == 0 || !res.Seccomp.InProcessHook {
		t.Fatalf("expected seccomp enforcement active, got %+v", res.Seccomp)
	}
	if !res.DiffOptAgreed {
		t.Fatalf("expected ftlc --diff-opt -O0 vs -O3 agreement")
	}

	// Verify saved ELF and `.kdreceipt.json`.
	if st, err := os.Stat(binSavePath); err != nil || st.Size() != res.BinarySize {
		t.Fatalf("saved ELF mismatch: err=%v stat=%v", err, st)
	}
	recRaw, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatalf("read receipt: %v", err)
	}
	if !strings.Contains(string(recRaw), `"allocates": null`) {
		t.Fatalf("receipt missing allocates: null proof:\n%s", string(recRaw))
	}

	t.Logf("\n%s", res.FormatSummary())
}

func TestSealedBuildCellAndRunInTier1Cell(t *testing.T) {
	requireLinuxCellEnv(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	opts := DefaultOptions()
	opts.SealedBuild = true
	opts.ReceiptPath = filepath.Join(t.TempDir(), "sealed.kdreceipt.json")

	res, err := RunSource(ctx, "hello_sealed.kd", []byte(minimalHelloCellLC), opts)
	if err != nil {
		t.Fatalf("RunSource(SealedBuild=true) failed: %v", err)
	}
	if !res.SealedBuildUsed {
		t.Fatalf("expected SealedBuildUsed=true")
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "HELLO_KUDA_TIER1_CELL") {
		t.Fatalf("unexpected sealed build execution: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
	if !res.AllZeroAlloc {
		t.Fatalf("expected zero-alloc proof from sealed build cell")
	}
	t.Logf("sealed build cell -> static_elf=%d B compile=%s cell_exec=%s dataplane=%s",
		res.BinarySize, res.CompileTime.Round(time.Millisecond), res.CellExecTime.Round(time.Microsecond), res.DataplaneMode)
}

func TestCap9PPlan9NamespaceIntegration(t *testing.T) {
	requireLinuxCellEnv(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	opts := DefaultOptions()
	opts.EnableCap9P = true
	opts.Cap9PClockFreezeNS = 123456789

	res, err := RunSource(ctx, "hello_cap9p.kd", []byte(minimalHelloCellLC), opts)
	if err != nil {
		t.Fatalf("RunSource(EnableCap9P=true) failed: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "HELLO_KUDA_TIER1_CELL") {
		t.Fatalf("unexpected cap9p execution: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
	}
	if !res.Cap9P.Active {
		t.Fatalf("expected Cap9P.Active=true")
	}
	if !res.Cap9P.ServerZeroAlloc {
		t.Fatalf("expected cap9p C23 server to be 100%% zero-alloc")
	}
	if res.Cap9P.ClockValue != "123456789" {
		t.Fatalf("expected frozen cap9p /clock == 123456789, got %q", res.Cap9P.ClockValue)
	}
	if len(res.Cap9P.RootEntries) == 0 {
		t.Fatalf("expected non-empty 9P2000.L root entries")
	}
	t.Logf("cap9p active: entries=%v clock=%s ctl=%q", res.Cap9P.RootEntries, res.Cap9P.ClockValue, res.Cap9P.CtlStatus)
}

func TestConcurrentTier1CellRunsRaceSafe(t *testing.T) {
	requireLinuxCellEnv(t)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	const workers = 4
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			res, err := RunSource(ctx, "concurrent.kd", []byte(minimalHelloCellLC), DefaultOptions())
			if err != nil {
				errs <- err
				return
			}
			if res.ExitCode != 0 || !strings.Contains(res.Stdout, "HELLO_KUDA_TIER1_CELL") || !res.AllZeroAlloc {
				errs <- os.ErrInvalid
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent cellrun failed: %v", err)
	}
}

func TestTier1CellEnforcesRealKernelSeccomp(t *testing.T) {
	requireLinuxCellEnv(t)

	// Program omits /net from `uses`, so synthesized cBPF seccomp denies socket(AF_INET)
	// with EPERM while still permitting socket(AF_UNIX) for Plan 9 /cap sockets.
	const seccompProbeLC = `
pkg seccomp_probe

extern "c" fn socket(domain: i32, ty: i32, proto: i32) -> i32;
extern "c" fn close(fd: i32) -> i32;

@assert_fact(allocates == none)
pub fn main() -> i32 uses /fs/workspace:ro {
    let inet_fd: i32 = socket(2, 1, 0);
    let unix_fd: i32 = socket(1, 1, 0);
    if unix_fd >= 0 {
        close(unix_fd);
    }
    if inet_fd < 0 && unix_fd >= 0 {
        println("SECCOMP_ENFORCED_AF_INET_DENIED_AF_UNIX_OK");
        return 0;
    }
    println("SECCOMP_UNEXPECTED");
    return 2;
}
`
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	opts := DefaultOptions()
	opts.EnableSeccomp = true

	res, err := RunSource(ctx, "seccomp_probe.kd", []byte(seccompProbeLC), opts)
	if err != nil {
		t.Fatalf("RunSource(seccomp_probe) failed: %v", err)
	}
	if res.ExitCode != 0 || !strings.Contains(res.Stdout, "SECCOMP_ENFORCED_AF_INET_DENIED_AF_UNIX_OK") {
		t.Fatalf("expected kernel seccomp to deny AF_INET and allow AF_UNIX; exit=%d stdout=%q stderr=%q",
			res.ExitCode, res.Stdout, res.Stderr)
	}
	if !res.AllZeroAlloc {
		t.Fatalf("expected zero-alloc proof on seccomp_probe")
	}
	t.Logf("kernel seccomp verified live inside Tier-1 cell: %s (ELF=%d B, exec=%.2f ms)",
		strings.TrimSpace(res.Stdout), res.BinarySize, res.WallTimeMS)
}
