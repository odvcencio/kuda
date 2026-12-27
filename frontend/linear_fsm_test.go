package frontend

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/kuda/emit/c23"
)

func hasLinearDiagCode(diags []diag.Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func parseMustSucceed(t *testing.T, name, src string) *File {
	t.Helper()
	file, diags, err := Parse(name, []byte(src))
	if err != nil || file == nil {
		t.Fatalf("Parse(%s) failed: %v\n%s", name, err, RenderDiagnostics([]byte(src), diags))
	}
	return file
}

func TestLinearTypesAllNegativesKD3101ToKD3106(t *testing.T) {
	cases := []struct {
		name string
		code string
		src  string
	}{
		{
			name: "KD3101_unconsumed_linear",
			code: "KD3101",
			src: `pkg lin1
linear struct Token { id: u64 }
pub func leak() -> void {
    let t: Token = Token.{ id: 1 };
}
`,
		},
		{
			name: "KD3101_overwrite_live_linear",
			code: "KD3101",
			src: `pkg lin1b
linear struct Token { id: u64 }
pub func overwrite() -> u64 {
    var t: Token = Token.{ id: 1 };
    t = Token.{ id: 2 };
    return t.id;
}
`,
		},
		{
			name: "KD3102_use_after_move",
			code: "KD3102",
			src: `pkg lin2
linear struct Conn { id: u64 }
func close_conn(c: Conn) -> void {}
pub func twice(c: Conn) -> void {
    close_conn(c);
    close_conn(c);
}
`,
		},
		{
			name: "KD3103_illegal_typestate_transition",
			code: "KD3103",
			src: `pkg lin3
@fsm(initial = Idle, terminal = "Done")
@transition("Idle -> Auth", "Auth -> Done")
pub enum ConnState : u8 { Idle = 0, Auth = 1, Done = 2 }

@typestate(ConnState)
linear struct Conn { fd: i64 }

@transition("Auth -> Done")
pub func finish(c: Conn) -> Conn {
    return c;
}

pub func bad() -> void {
    let c: Conn = Conn.{ fd: 1 };
    let c2: Conn = finish(c);
    let _x: i64 = c2.fd;
}
`,
		},
		{
			name: "KD3104_typestate_dropped_non_terminal",
			code: "KD3104",
			src: `pkg lin4
@fsm(initial = Open, terminal = "Closed")
@transition("Open -> Closed")
pub enum PortState : u8 { Open = 0, Closed = 1 }

@typestate(PortState)
linear struct Port { id: i64 }

pub func forget_close() -> void {
    let p: Port = Port.{ id: 7 };
}
`,
		},
		{
			name: "KD3105_alt_cancel_unsafe_outer_mutation",
			code: "KD3105",
			src: `pkg lin5
pub func unsafe_alt(ch: chan<i64>) -> i64 {
    var n: i64 = 0;
    alt {
        v := <-ch => { n = v; }
        timeout(10ms) => { n = -1; }
    }
    return n;
}
`,
		},
		{
			name: "KD3106_drop_alloc_and_panic",
			code: "KD3106",
			src: `pkg lin6
linear struct BadRes { id: i64 }
pub func (self: &mut BadRes) drop() -> void {
    arena tmp(1KiB) {}
    assert(self.id >= 0);
}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := parseMustSucceed(t, tc.name+".kd", tc.src)
			diags := CheckLinearAndCancelSafety(f)
			if !hasLinearDiagCode(diags, tc.code) {
				t.Fatalf("expected diagnostic %s, got:\n%s", tc.code, RenderDiagnostics([]byte(tc.src), diags))
			}
		})
	}
}

func TestTypestateLinearHandleValidAndAltCancelSafe(t *testing.T) {
	const src = `pkg ts_ok
@fsm(initial = Open, terminal = "Closed")
@transition("Open -> Closed")
pub enum ConnState : u8 { Open = 0, Closed = 1 }

@typestate(ConnState)
linear struct Conn { fd: i64 }

pub func (self: &mut Conn) drop() -> void {}

@transition("Open -> Closed")
pub func close_conn(c: Conn) -> Conn {
    return c;
}

pub func happy() -> void {
    let c: Conn = Conn.{ fd: 4 };
    let closed: Conn = close_conn(c);
    let _done: Conn = closed;
}

@atomic_step
pub func safe_alt_atomic(ch: chan<i64>) -> i64 {
    var n: i64 = 0;
    alt {
        v := <-ch => { n = v; }
        timeout(10ms) => { n = -1; }
    }
    return n;
}

pub func safe_alt_defer(ch: chan<i64>) -> i64 {
    var n: i64 = 0;
    alt {
        v := <-ch => {
            defer { n = 0; }
            n = v;
        }
        timeout(10ms) => {
            let local: i64 = -1;
            let _k: i64 = local;
        }
    }
    return n;
}
`
	f := parseMustSucceed(t, "ts_ok.kd", src)
	diags := CheckLinearAndCancelSafety(f)
	if len(diags) != 0 {
		t.Fatalf("expected 0 diagnostics on valid typestate handle + cancellation-safe alt, got:\n%s", RenderDiagnostics([]byte(src), diags))
	}
}

func TestLinearLIFODropLiveC23Execution(t *testing.T) {
	const src = `pkg lifo_demo

linear struct Resource {
    id: i64,
}

pub func (self: &mut Resource) drop() -> void {
    println("DROP {}", self.id);
    self.id = 0;
}

pub func run_early_return(flag: bool) -> i64 {
    var a: Resource = Resource.{ id: 1 };
    var b: Resource = Resource.{ id: 2 };
    if flag {
        return a.id + b.id;
    }
    var c: Resource = Resource.{ id: 3 };
    return a.id + b.id + c.id;
}

pub func main() -> i32 {
    let r: i64 = run_early_return(true);
    println("RES={}", r);
    return 0;
}
`
	file := parseMustSucceed(t, "lifo_demo.kd", src)
	linDiags := CheckLinearAndCancelSafety(file)
	if len(linDiags) != 0 {
		t.Fatalf("expected 0 linear diagnostics, got:\n%s", RenderDiagnostics([]byte(src), linDiags))
	}

	mod, diags, err := Compile("lifo_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: %v\n%s", err, RenderDiagnostics([]byte(src), diags))
	}
	// Verify Compile (via Lower) inserted deterministic LIFO drops automatically,
	// and re-running InsertLIFODrops directly is strictly idempotent (0 new drops).
	if second := InsertLIFODrops(file, mod); second != 0 {
		t.Fatalf("expected InsertLIFODrops to be idempotent after Compile, inserted %d extra drop calls", second)
	}
	t.Logf("InsertLIFODrops idempotence verified (0 duplicate calls on second pass)")

	ftlcBin, ferr := c23.FindFTLC()
	if ferr != nil {
		t.Skip("ftlc not available on PATH")
	}
	tmp := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	emitOpts := c23.DefaultOptions()
	runRes, rerr := c23.Run(ctx, mod, c23.BuildOptions{
		FTLCPath:          ftlcBin,
		OutputPath:        filepath.Join(tmp, "lifo_demo"),
		CSourcePath:       filepath.Join(tmp, "lifo_demo.c"),
		EmitOptions:       &emitOpts,
		VerifyAssertFacts: true,
		SourceBytes:       []byte(src),
	})
	if rerr != nil || runRes.ExitCode != 0 {
		t.Fatalf("c23.Run failed: err=%v exit=%d stdout=%q stderr=%q", rerr, runRes.ExitCode, runRes.Stdout, runRes.Stderr)
	}
	if runRes.Build.Receipt != nil {
		for _, fn := range runRes.Build.Receipt.Functions {
			if fn.Effects.Allocates != nil {
				t.Fatalf("expected zero-alloc function %s, got allocates=%+v", fn.Name, fn.Effects.Allocates)
			}
		}
	}
	want := "DROP 2\nDROP 1\nRES=3\n"
	if runRes.Stdout != want {
		t.Fatalf("unexpected LIFO drop stdout:\ngot:  %q\nwant: %q", runRes.Stdout, want)
	}
	t.Logf("LIFO C23 ELF=%d B zero_alloc=true stdout=%q", runRes.Build.BinarySize, runRes.Stdout)
}
