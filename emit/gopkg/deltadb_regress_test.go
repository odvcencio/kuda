package gopkg_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/frontend"
)

func TestDeltaDBDogfoodingFixes(t *testing.T) {
	// Covers all 4 DeltaDB dogfooding patterns:
	//  1. Fixed array [N]T -> []T slice coercion (arr[:])
	//  2. Void calls (wire::put_u32le, void helpers, drop()) emitted without `_ =`
	//  3. Distinct @fsm u8 enums returning !Enum (ResTxState vs ResPgState, zero collision) + `?` try
	//  4. Intra-module exported -> exported helper call in C23 (`kd_hlp_*` inlining)
	//     and non-PIC switch jump-table demotion (6-state PgState_can_transition -> mir-purego)
	const src = `
pkg gopkg_regress

@fsm(initial = Open, terminal = "Committed | Aborted")
@transition("Open -> Prepared | Aborted", "Prepared -> Committed | Aborted")
enum TxState : u8 { Open = 0, Prepared = 1, Committed = 2, Aborted = 3, }

@fsm(initial = Closed, terminal = "Closed")
@transition("Closed -> Ready | Closed", "Ready -> Query | Exec | Sync | Closed", "Query -> Sync | Error | Ready | Closed", "Exec -> Sync | Error | Ready | Closed", "Sync -> Ready | Closed", "Error -> Ready | Closed")
enum PgState : u8 { Closed = 0, Ready = 1, Query = 2, Exec = 3, Sync = 4, Error = 5, }

struct FrameBuf {
    data: [16]u8,
}

var g_buf: FrameBuf = FrameBuf.{};
var g_neg: i32 = -7;
var g_big: u64 = 1311768467463790320;
var g_pi: f64 = 3.25;
var g_flag: bool = true;
var g_label: str = "delta";

enum Event {
    Stop,
    Tick(u32, i64),
}

@export("read_globals_check")
func read_globals_check() -> i64 {
    if !g_flag || g_neg != -7 || g_big != 1311768467463790320 || g_pi != 3.25 || g_label != "delta" {
        return -1;
    }
    return (g_big as i64) + (g_neg as i64);
}

@export("make_and_tag_event")
func make_and_tag_event(kind: u32, seq: u32, delta: i64) -> u32 {
    var e: Event = Event.Stop;
    if kind != 0u32 {
        e = Event.Tick(seq, delta);
    }
    match e {
        Event.Stop => { return 0u32; }
        Event.Tick(s, d) => { return s + (d as u32); }
    }
}

func write_u32_tag(dst: []mut u8, tag: u32) {
    wire.put_u32le(dst, tag);
}

@export("write_and_read_frame")
func write_and_read_frame(tag: u32) -> u32 {
    write_u32_tag(g_buf.data, tag);
    return wire.u32le(g_buf.data);
}

@export("catalog_count")
func catalog_count(oid: u32) -> u32 {
    if oid == 100u32 {
        return 4u32;
    }
    return 0u32;
}

@export("catalog_has_index")
func catalog_has_index(oid: u32) -> bool {
    return catalog_count(oid) > 0u32;
}

@export("run_tx_cycle")
func run_tx_cycle() -> !TxState {
    var s: TxState = TxState_initial();
    s = TxState_transition(s, TxState.Prepared)?;
    s = TxState_transition(s, TxState.Committed)?;
    return s;
}

@export("run_pg_step")
func run_pg_step() -> !PgState {
    var s: PgState = PgState_initial();
    s = PgState_transition(s, PgState.Ready)?;
    s = PgState_transition(s, PgState.Query)?;
    s = PgState_transition(s, PgState.Sync)?;
    return s;
}
`
	mod, diags, err := frontend.Compile("regress.kd", []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	outDir := t.TempDir()
	res, err := gopkg.Emit(mod, outDir, gopkg.Options{
		PackageName:         "regress",
		ModulePath:          "example.com/regress",
		AllowPureGoFallback: true,
	})
	if err != nil {
		t.Fatalf("gopkg.Emit failed: %v", err)
	}
	t.Logf("emitted files=%d asm_kernels=%d purego_only=%v text=%d B",
		len(res.Files), len(res.AsmKernels), res.PureGoOnlyFuncs, res.TotalTextBytes)

	// Write a runtime test inside the generated Go package exercising every fix under both default (asm) and -race (purego)!
	testSrc := `package regress

import "testing"

func TestAllRegressions(t *testing.T) {
	if got := WriteAndReadFrame(0x3142444b); got != 0x3142444b {
		t.Fatalf("WriteAndReadFrame got 0x%x want 0x3142444b", got)
	}
	if !CatalogHasIndex(100) || CatalogHasIndex(99) {
		t.Fatalf("CatalogHasIndex mismatch")
	}
	tx := RunTxCycle()
	if tx.Err != 0 || tx.Val != TxState(2) {
		t.Fatalf("RunTxCycle got %+v want {Val:2 Err:0}", tx)
	}
	pg := RunPgStep()
	if pg.Err != 0 || pg.Val != PgState(4) {
		t.Fatalf("RunPgStep got %+v want {Val:4 Err:0}", pg)
	}
	if got := ReadGlobalsCheck(); got != 1311768467463790313 {
		t.Fatalf("ReadGlobalsCheck got %d want 1311768467463790313", got)
	}
	if got := MakeAndTagEvent(0, 10, 5); got != 0 {
		t.Fatalf("MakeAndTagEvent(Stop) got %d want 0", got)
	}
	if got := MakeAndTagEvent(1, 10, 5); got != 15 {
		t.Fatalf("MakeAndTagEvent(Tick) got %d want 15", got)
	}
}
`
	if err := os.WriteFile(filepath.Join(outDir, "regress_test.go"), []byte(testSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		env  []string
		args []string
	}{
		{"vet", []string{"GOWORK=off", "CGO_ENABLED=0"}, []string{"vet", "."}},
		{"test_default_asm", []string{"GOWORK=off", "CGO_ENABLED=0"}, []string{"test", "-v", "-count=1", "."}},
		{"test_race_purego", []string{"GOWORK=off"}, []string{"test", "-race", "-v", "-count=1", "."}},
		{"wasm", []string{"GOWORK=off", "CGO_ENABLED=0", "GOOS=wasip1", "GOARCH=wasm"}, []string{"build", "."}},
		{"darwin_arm64", []string{"GOWORK=off", "CGO_ENABLED=0", "GOOS=darwin", "GOARCH=arm64"}, []string{"build", "."}},
	} {
		cmd := exec.Command("go", tc.args...)
		cmd.Dir = outDir
		cmd.Env = append(os.Environ(), tc.env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", tc.name, err, string(out))
		}
	}
}
