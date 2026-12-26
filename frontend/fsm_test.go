package frontend

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
)

func TestPhase13AFSMPrimitivesAndLiveC23Execution(t *testing.T) {
	src := `
pkg fsm_demo

@fsm(initial = Idle, terminal = "Committed | Aborted")
@transition("Idle -> Preparing", "Preparing -> Committed | Aborted", "Aborted -> Idle")
pub enum TxState : u8 {
    Idle = 0,
    Preparing = 1,
    Committed = 2,
    Aborted = 3,
}

@fsm(initial = Closed, terminal = "Closed", allow_self = true)
@transition("Closed -> Connecting", "Connecting -> Open | Closed")
@transition("Open -> Closing | Closed", "Closing -> Closed")
pub enum ConnState : u8 {
    Closed = 0,
    Connecting = 1,
    Open = 2,
    Closing = 3,
}

pub fn check_illegal_idle_to_committed() -> !TxState {
    let s0: TxState = TxState_initial();
    return TxState_transition(s0, TxState::Committed);
}

pub fn run_fsm_checks() -> !i32 {
    assert(TxState_state_count() == 4);
    assert(ConnState_state_count() == 4);
    let s0: TxState = TxState_initial();
    assert(!TxState_is_terminal(s0));
    assert(TxState_is_terminal(TxState::Committed));
    assert(TxState_is_terminal(TxState::Aborted));
    assert(!TxState_is_terminal(TxState::Preparing));

    assert(TxState_can_transition(s0, TxState::Preparing));
    assert(!TxState_can_transition(s0, TxState::Committed));
    assert(TxState_can_transition(TxState::Preparing, TxState::Committed));
    assert(TxState_can_transition(TxState::Preparing, TxState::Aborted));
    assert(TxState_can_transition(TxState::Aborted, TxState::Idle));

    let s1: TxState = TxState_transition(s0, TxState::Preparing)?;
    let s2: TxState = TxState_transition(s1, TxState::Aborted)?;
    let s3: TxState = TxState_transition(s2, TxState::Idle)?;
    let s4: TxState = TxState_transition(s3, TxState::Preparing)?;
    let s5: TxState = TxState_transition(s4, TxState::Committed)?;
    assert(TxState_is_terminal(s5));

    // ConnState has allow_self = true.
    let c0: ConnState = ConnState_initial();
    assert(ConnState_can_transition(c0, c0));
    assert(ConnState_can_transition(ConnState::Open, ConnState::Open));
    let c1: ConnState = ConnState_transition(c0, ConnState::Connecting)?;
    let c2: ConnState = ConnState_transition(c1, ConnState::Open)?;
    let c3: ConnState = ConnState_transition(c2, ConnState::Closing)?;
    let c4: ConnState = ConnState_transition(c3, ConnState::Closed)?;
    assert(ConnState_is_terminal(c4));

    return 0;
}

pub fn main() -> i32 {
    let rc = run_fsm_checks();
    let bad = check_illegal_idle_to_committed();
    if bad.err == 1 && rc.err == 0 {
        println("FSM_C23_OK");
        return 0;
    }
    return 1;
}
`
	mod, diags, err := Compile("fsm_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}

	txEnum := mod.EnumByName("TxState")
	if txEnum == nil {
		t.Fatalf("missing TxState enum")
	}
	wantMeta := "fsm(initial=Idle;terminal=Committed,Aborted;edges=Idle->Preparing,Preparing->Committed,Preparing->Aborted,Aborted->Idle)"
	foundMeta := false
	for _, d := range txEnum.Derives {
		if d == wantMeta {
			foundMeta = true
		}
	}
	if !foundMeta {
		t.Fatalf("expected canonical FSM metadata %q in TxState.Derives, got %v", wantMeta, txEnum.Derives)
	}

	for _, name := range []string{
		"TxState_initial", "TxState_state_count", "TxState_is_terminal", "TxState_can_transition", "TxState_transition",
		"ConnState_initial", "ConnState_state_count", "ConnState_is_terminal", "ConnState_can_transition", "ConnState_transition",
	} {
		fn := mod.FuncByName(name)
		if fn == nil || !fn.Pub {
			t.Fatalf("expected pub synthesized FSM helper %s, got %+v", name, fn)
		}
	}

	// Execute live via emit/c23 -> ftlc -O3 --facts (proving zero-alloc + EPERM on illegal edge).
	ftlcPath, err := c23.FindFTLC()
	if err != nil {
		t.Skipf("ftlc not found: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, err := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:    ftlcPath,
		OutputPath:  filepath.Join(t.TempDir(), "fsm_demo"),
		EmitOptions: &emitOpts,
	})
	if err != nil {
		t.Fatalf("c23.Run failed: %v", err)
	}
	if runRes.ExitCode != 0 || strings.TrimSpace(runRes.Stdout) != "FSM_C23_OK" {
		t.Fatalf("unexpected FSM run: exit=%d stdout=%q stderr=%q", runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
	zeroAlloc := true
	if runRes.Build.Receipt != nil && runRes.Build.Receipt.Functions != nil {
		for _, f := range runRes.Build.Receipt.Functions {
			if f.Effects.Allocates != nil {
				zeroAlloc = false
				t.Fatalf("expected zero-alloc FSM function %s, got allocates=%+v", f.Name, f.Effects.Allocates)
			}
		}
	}
	t.Logf("FSM C23 ELF: %dB compile=%v run=%v zero_alloc=%v stdout=%q",
		runRes.Build.BinarySize, runRes.Build.CompileTime, runRes.Duration, zeroAlloc, strings.TrimSpace(runRes.Stdout))
}

func TestPhase13AFSMDiagnosticsKD2701ToKD2703(t *testing.T) {
	cases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "unknown_initial_state",
			code: "KD2701",
			src: `pkg f1
@fsm(initial = Ghost, terminal = "Done")
@transition("Idle -> Done")
pub enum S : u8 { Idle = 0, Done = 1 }`,
		},
		{
			name: "unknown_transition_target",
			code: "KD2701",
			src: `pkg f2
@fsm(initial = Idle, terminal = "Done")
@transition("Idle -> Nowhere")
pub enum S : u8 { Idle = 0, Done = 1 }`,
		},
		{
			name: "malformed_edge_syntax",
			code: "KD2701",
			src: `pkg f3
@fsm(initial = Idle, terminal = "Done")
@transition("Idle => Done")
pub enum S : u8 { Idle = 0, Done = 1 }`,
		},
		{
			name: "duplicate_initial",
			code: "KD2701",
			src: `pkg f4
@fsm(initial = Idle, initial = Done, terminal = "Done")
@transition("Idle -> Done")
pub enum S : u8 { Idle = 0, Done = 1 }`,
		},
		{
			name: "transition_without_fsm",
			code: "KD2701",
			src: `pkg f5
@transition("Idle -> Done")
pub enum S : u8 { Idle = 0, Done = 1 }`,
		},
		{
			name: "unreachable_state",
			code: "KD2702",
			src: `pkg f6
@fsm(initial = Idle, terminal = "Done")
@transition("Idle -> Done")
pub enum S : u8 { Idle = 0, Orphan = 1, Done = 2 }`,
		},
		{
			name: "non_terminal_dead_end_sink",
			code: "KD2703",
			src: `pkg f7
@fsm(initial = Idle, terminal = "Done")
@transition("Idle -> Stuck | Done")
pub enum S : u8 { Idle = 0, Stuck = 1, Done = 2 }`,
		},
	}

	for _, tc := range cases {
		_, diags, err := Compile(tc.name+".kd", []byte(tc.src))
		if err == nil || !hasDiagCode(diags, tc.code) {
			t.Fatalf("%s: expected %s, got err=%v diags=%+v", tc.name, tc.code, err, diags)
		}
	}
}
