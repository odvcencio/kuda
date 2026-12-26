package c23

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func compileAndRunKD(t *testing.T, name, src string) *RunResult {
	t.Helper()
	mod, diags, err := frontend.Compile(name, []byte(src))
	if err != nil {
		t.Fatalf("frontend.Compile(%s) failed: %v\n%s", name, err, frontend.RenderDiagnostics([]byte(src), diags))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rr, err := Run(ctx, mod, BuildOptions{SourceBytes: []byte(src), VerifyAssertFacts: true})
	if err != nil {
		csrc := ""
		if rr != nil && rr.Build != nil {
			csrc = rr.Build.CSource
		}
		t.Fatalf("Run(%s) failed: %v\nC source:\n%s", name, err, csrc)
	}
	return rr
}

func TestSingleThreadedHelloCellUnchangedNoConcurrency(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	srcBytes, err := os.ReadFile(filepath.Join("..", "..", "examples", "hello_cell.kd"))
	if err != nil {
		t.Fatalf("read examples/hello_cell.kd: %v", err)
	}
	mod, diags, err := frontend.Compile("hello_cell.kd", srcBytes)
	if err != nil {
		t.Fatalf("frontend.Compile(hello_cell.kd) failed: %v\n%s", err, frontend.RenderDiagnostics(srcBytes, diags))
	}

	emitted, err := Emit(mod, DefaultOptions())
	if err != nil {
		t.Fatalf("Emit(hello_cell.kd): %v", err)
	}
	if strings.Contains(emitted.Source, "KUDA_NEED_CONCURRENCY") || strings.Contains(emitted.Source, "<pthread.h>") {
		t.Fatalf("single-threaded hello_cell.kd must NOT emit concurrency runtime or <pthread.h>")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	binPath := filepath.Join(t.TempDir(), "hello_cell")
	recPath := filepath.Join(t.TempDir(), "hello_cell.kdreceipt.json")
	br, err := Build(ctx, mod, BuildOptions{
		OutputPath:        binPath,
		ReceiptPath:       recPath,
		SourceBytes:       srcBytes,
		VerifyAssertFacts: true,
	})
	if err != nil {
		t.Fatalf("Build(hello_cell.kd): %v", err)
	}
	if !br.AllZeroAlloc {
		t.Fatalf("expected hello_cell.kd AllZeroAlloc=true")
	}
	if br.BinarySize > 1536 {
		t.Fatalf("expected hello_cell.kd minimal static ELF (<=1536 B, baseline 1280 B), got %d B", br.BinarySize)
	}
	t.Logf("hello_cell.kd: static_elf=%d B, zero_alloc=%v, concurrency_included=false", br.BinarySize, br.AllZeroAlloc)
}

func TestAlefProducerConsumerChannelPipeline(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	// Backpressure test: buffer cap=4 while sending 200 items across producer -> consumer!
	const src = `
pkg alef_pipe

pub fn main() -> i32 {
    let ch: chan<i64> = chan<i64>(4);
    let mut sum: i64 = 0;

    par {
        {
            for i in 1..=200 {
                ch <- (i as i64);
            }
        }
        {
            for j in 0..200 {
                let v: i64 = <-ch;
                sum = sum + v;
            }
        }
    }

    println(sum);
    if sum == 20100 {
        return 0;
    }
    return 1;
}
`
	for iter := 0; iter < 5; iter++ {
		rr := compileAndRunKD(t, "alef_pipe.kd", src)
		if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "20100" {
			t.Fatalf("iter %d: exit=%d stdout=%q stderr=%q", iter, rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if iter == 0 {
			if !rr.Build.AllZeroAlloc {
				t.Fatalf("expected zero user-level allocations in ftlc --facts")
			}
			if !strings.Contains(rr.Build.CSource, "KUDA_NEED_CONCURRENCY") {
				t.Fatalf("expected KUDA_NEED_CONCURRENCY in emitted C")
			}
			t.Logf("alef_pipe.kd: static_elf=%d B compile=%s run=%s zero_alloc=%v",
				rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond), rr.Build.AllZeroAlloc)
		}
	}
}

func TestAlefFanOutFanInWorkersAndLargeCap(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	// 4 concurrent producer workers sending 100 items each into a cap=128 channel
	// (testing stack ext_ring > kudaChanInlineCap=64) + consumer draining all 400.
	const src = `
pkg alef_fanin

pub fn worker_send(ch: chan<i64>, base: i64, count: i64) -> void {
    for i in 0..count {
        ch <- (base + (i as i64));
    }
}

pub fn main() -> i32 {
    let ch: chan<i64> = chan<i64>(128);
    let mut total: i64 = 0;

    par {
        { worker_send(ch, 1, 100); }
        { worker_send(ch, 101, 100); }
        { worker_send(ch, 201, 100); }
        { worker_send(ch, 301, 100); }
        {
            for k in 0..400 {
                let v: i64 = <-ch;
                total = total + v;
            }
        }
    }

    println(total);
    // sum(1..=400) == 400 * 401 / 2 == 80200
    if total == 80200 {
        return 0;
    }
    return 1;
}
`
	for iter := 0; iter < 5; iter++ {
		rr := compileAndRunKD(t, "alef_fanin.kd", src)
		if rr.ExitCode != 0 || strings.TrimSpace(rr.Stdout) != "80200" {
			t.Fatalf("iter %d: exit=%d stdout=%q stderr=%q", iter, rr.ExitCode, rr.Stdout, rr.Stderr)
		}
		if iter == 0 {
			if !rr.Build.AllZeroAlloc {
				t.Fatalf("expected zero user-level allocations in ftlc --facts")
			}
			t.Logf("alef_fanin.kd (5 concurrent branches, cap=128): static_elf=%d B compile=%s run=%s",
				rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond))
		}
	}
}

func TestAlefAltSelectMultiChannelAndDefault(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	const src = `
pkg alef_alt

pub fn main() -> i32 {
    let ch1: chan<i64> = chan<i64>(8);
    let ch2: chan<i64> = chan<i64>(8);
    let mut def_hits: i64 = 0;

    // 1. Default arm fires immediately when both channels are empty.
    alt {
        a := <-ch1 => { def_hits = def_hits + a; },
        b := <-ch2 => { def_hits = def_hits + b; },
        _ => { def_hits = 77; },
    }

    // 2. Blocking multi-channel alt receives all 60 values from 2 concurrent producers.
    let mut total: i64 = 0;
    par {
        {
            for i in 1..=30 {
                ch1 <- (i as i64);
            }
        }
        {
            for j in 31..=60 {
                ch2 <- (j as i64);
            }
        }
        {
            let mut got: i64 = 0;
            while got < 60 {
                alt {
                    a := <-ch1 => {
                        total = total + a;
                        got = got + 1;
                    },
                    b := <-ch2 => {
                        total = total + b;
                        got = got + 1;
                    },
                }
            }
        }
    }

    println(def_hits);
    println(total);
    // sum(1..=60) == 1830
    if def_hits == 77 && total == 1830 {
        return 0;
    }
    return 1;
}
`
	for iter := 0; iter < 5; iter++ {
		rr := compileAndRunKD(t, "alef_alt.kd", src)
		want := "77\n1830\n"
		if rr.ExitCode != 0 || rr.Stdout != want {
			t.Fatalf("iter %d: exit=%d stdout=%q want=%q stderr=%q", iter, rr.ExitCode, rr.Stdout, want, rr.Stderr)
		}
		if iter == 0 {
			if !rr.Build.AllZeroAlloc {
				t.Fatalf("expected zero user-level allocations in ftlc --facts")
			}
			t.Logf("alef_alt.kd: static_elf=%d B compile=%s run=%s",
				rr.Build.BinarySize, rr.Build.CompileTime.Round(time.Millisecond), rr.Duration.Round(time.Microsecond))
		}
	}
}

func TestAlefAltSendArmAndNestedPar(t *testing.T) {
	if _, err := FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	const src = `
pkg alef_nested

pub fn main() -> i32 {
    let ch: chan<i64> = chan<i64>(2);
    let mut nested_val: i64 = 0;
    let mut sent_ok: i64 = 0;

    // Nested par writing to a local captured through two levels of par.
    par {
        {
            par {
                { nested_val = 42; }
                {
                    let v: i64 = 10;
                    alt {
                        ch <- v => { sent_ok = 1; },
                        _ => { sent_ok = 99; },
                    }
                }
            }
        }
        {
            let got: i64 = <-ch;
            assert(got == 10);
        }
    }

    println(nested_val);
    println(sent_ok);
    if nested_val == 42 && sent_ok == 1 {
        return 0;
    }
    return 1;
}
`
	rr := compileAndRunKD(t, "alef_nested.kd", src)
	if rr.ExitCode != 0 || rr.Stdout != "42\n1\n" {
		t.Fatalf("exit=%d stdout=%q stderr=%q\nC:\n%s", rr.ExitCode, rr.Stdout, rr.Stderr, rr.Build.CSource)
	}
}

func TestChanReturnEscapeRejected(t *testing.T) {
	mod := ir.NewModule("escape_chan")
	chTy := ir.ChanOf(ir.TyI64)
	mod.Funcs = []*ir.Func{
		{
			Name:    "bad",
			Pub:     true,
			Targets: ir.TargetC23,
			Ret:     chTy,
			Locals:  []ir.Local{{ID: 0, Name: "ch", RawName: "ch", Type: chTy}},
			Body: []ir.Stmt{
				&ir.LocalSet{LocalID: 0, Val: &ir.ChanMake{Cap: &ir.ConstInt{Ty: ir.TyUsize, Val: 4}, Ty: chTy}},
				&ir.Return{Val: &ir.LocalGet{LocalID: 0, Ty: chTy}},
			},
		},
	}
	if _, err := Emit(mod, DefaultOptions()); err == nil || !strings.Contains(err.Error(), "stack-allocated chan") {
		t.Fatalf("expected error rejecting returning stack-allocated chan<T>, got %v", err)
	}
}
