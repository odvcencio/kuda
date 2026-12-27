package frontend_test

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func hasErgoDiagCode(diags []diagLike, code string) bool {
	for _, d := range diags {
		if d.code == code {
			return true
		}
	}
	return false
}

type diagLike struct{ code string }

func TestWave20ErgonomicsEndToEndAndFormat(t *testing.T) {
	const src = `
pkg ergo_demo

@soa
struct Node {
    kind: u32,
    val: i64,
}

enum DeclKind: u32 {
    Pkg = 1,
    Import,
    Fn,
}

struct Counter {
    n: i64,
}

var g_nodes: [4]Node;
var g_counts: [4]u32;

fn shadow_len(g_nodes: []u8) -> usize {
    return g_nodes.len;
}

fn next_row(counter: &mut i64) -> usize {
    *counter += 1;
    return 1;
}

fn get_ctr(p: &mut Counter, calls: &mut i64) -> &mut Counter {
    *calls += 1;
    return p;
}

fn sum_col(xs: []u32) -> u32 {
    let mut acc: u32 = 0;
    for x in xs {
        acc += x;
    }
    return acc;
}

fn check_kind(k: DeclKind) -> i64 {
    guard k == .Fn else {
        return -1;
    }
    return k as i64;
}

fn side_idx(counter: &mut i64) -> usize {
    *counter += 1;
    return 1;
}

fn try_opt(flag: bool) -> ?i64 {
    if flag {
        return some(40);
    }
    return none;
}

pub fn main() -> i32 {
    // 1. Zero-init var shorthand + @soa global columns.
    var local_buf: [4]u32;
    if local_buf[0] != 0 || g_counts[3] != 0 { return 1; }

    g_nodes[0].kind = 10;
    g_nodes[0].val = 100;
    g_nodes[1].kind = 20;
    g_nodes[1].val = 200;
    g_nodes[2] = Node.{ kind: 30, val: 300 };
    let n2: Node = g_nodes[2];
    if n2.kind != 30 || n2.val != 300 { return 2; }
    if g_nodes.len != 4 { return 3; }

    // 2. Column slice passed straight to element 'for x in xs' loop!
    let col_sum: u32 = sum_col(g_nodes.kind);
    if col_sum != 60 { return 4; }

    // 3. Indexed 'for i, b in b"abc"' + byte-slice equality.
    let raw: []u8 = b"abc";
    let mut bsum: u32 = 0;
    for i, b in raw {
        bsum += (b as u32) + (i as u32);
    }
    if bsum != (97 + 0 + 98 + 1 + 99 + 2) { return 5; }
    if !(raw == b"abc") { return 6; }
    if raw != b"abc" { return 7; }
    if raw == b"abd" { return 8; }

    // 4. Contextual untyped integer literals + range type inference + compact u8 index.
    let limit: u32 = 4;
    let mut rsum: u32 = 0;
    for i in 0..limit {
        if 0 <= i {
            rsum += i;
        }
    }
    if rsum != 6 { return 9; }
    let idx8: u8 = 2;
    local_buf[idx8] = 77;
    if local_buf[2] != 77 { return 10; }

    // 5. Single-eval compound assign.
    let mut calls: i64 = 0;
    let mut arr: [3]i64 = [5, 10, 15];
    arr[side_idx(&mut calls)] += 25;
    if calls != 1 || arr[1] != 35 { return 11; }

    // 6. Auto-incrementing typed enum + guard + contextual .Variant.
    let k: DeclKind = .Fn;
    if check_kind(k) != 3 { return 12; }
    if check_kind(.Import) != -1 { return 13; }

    // 7. Coalescing ?? (Some & None lazy fallback).
    let a: i64 = try_opt(true) ?? 99;
    let b: i64 = try_opt(false) ?? 42;
    if a != 40 || b != 42 { return 14; }

    // 8. Local @soa array + 'par for' with disjoint loop-indexed writes.
    var lnodes: [4]Node;
    par for i in 0..4 {
        lnodes[i].kind = (i as u32) + 1;
    }
    if lnodes[3].kind != 4 { return 15; }

    // 9. #584 regressions: @soa param shadow, single-eval whole-struct read, i8=-128, single-eval field +=.
    if shadow_len(b"ab") != 2 { return 16; }
    let mut sh_acc: usize = 0;
    for g_nodes in 0..2usize {
        sh_acc += g_nodes;
    }
    if sh_acc != 1 { return 21; }
    let mut rcalls: i64 = 0;
    let nw: Node = g_nodes[next_row(&mut rcalls)];
    if rcalls != 1 || nw.kind != 20 || nw.val != 200 { return 17; }
    let min_i8: i8 = -128;
    if (min_i8 as i32) != -128 { return 18; }
    let mut ctr: Counter = Counter.{ n: 10 };
    let mut fcalls: i64 = 0;
    get_ctr(&mut ctr, &mut fcalls).n += 7;
    if fcalls != 1 || ctr.n != 17 { return 19; }
    let mut ctrs: [3]Counter = [Counter.{ n: 1 }, Counter.{ n: 2 }, Counter.{ n: 3 }];
    let mut ccalls: i64 = 0;
    ctrs[side_idx(&mut ccalls)].n += 5;
    if ccalls != 1 || ctrs[1].n != 7 { return 20; }

    println("ERGO_OK col={} bsum={} rsum={} arr1={} k={} co={},{}", col_sum, bsum, rsum, arr[1], k as u32, a, b);
    return 0;
}
`
	file, pdiags, err := frontend.Parse("ergo_demo.kd", []byte(src))
	if err != nil {
		t.Fatalf("Parse failed: %v\n%s", err, frontend.RenderDiagnostics([]byte(src), pdiags))
	}
	if len(pdiags) != 0 {
		t.Fatalf("unexpected parse diags: %s", frontend.RenderDiagnostics([]byte(src), pdiags))
	}

	// Verify canonical formatting keeps @soa, guard, .Variant, zero-init var, par for, and indexed for intact & idempotent.
	fmtBytes, err := frontend.Format([]byte(src))
	if err != nil {
		t.Fatalf("Format failed: %v", err)
	}
	formatted := string(fmtBytes)
	for _, want := range []string{"@soa", "var g_nodes: [4]Node;", "for i, b in raw", "guard k == .Fn else", "par for i in 0..4", "??"} {
		if !strings.Contains(formatted, want) {
			t.Fatalf("Format missing %q:\n%s", want, formatted)
		}
	}
	fmtBytes2, err := frontend.Format(fmtBytes)
	if err != nil {
		t.Fatalf("second Format failed: %v", err)
	}
	if string(fmtBytes2) != formatted {
		t.Fatalf("Format not idempotent:\n--- first ---\n%s\n--- second ---\n%s", formatted, string(fmtBytes2))
	}

	// Check & Lower (also confirm ForRange.Parallel is set on `par for`).
	cf, cdiags := frontend.Check(file)
	if len(cdiags) != 0 {
		t.Fatalf("Check failed:\n%s", frontend.RenderDiagnostics([]byte(src), cdiags))
	}
	mod, err := frontend.Lower(cf)
	if err != nil {
		t.Fatalf("Lower failed: %v", err)
	}
	sawPar := false
	for _, fn := range mod.Funcs {
		if fn.Name == "main" {
			for _, st := range fn.Body {
				if fr, ok := st.(*ir.ForRange); ok && fr.Parallel {
					sawPar = true
				}
			}
		}
	}
	if !sawPar {
		t.Fatalf("expected ir.ForRange{Parallel: true} for `par for`")
	}

	if _, err := c23.FindFTLC(); err != nil {
		t.Skipf("ftlc unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	outBin := filepath.Join(t.TempDir(), "ergo_demo")
	res, err := c23.BuildNative(ctx, mod, c23.NativeBuildOptions{
		Platform:   c23.Platform{OS: "linux", Arch: "amd64"},
		Compiler:   c23.CompilerFTLC,
		OutputPath: outBin,
		EmitFacts:  true,
		Static:     true,
	})
	if err != nil {
		em, eerr := c23.Emit(mod, c23.DefaultOptions())
		if eerr != nil {
			t.Fatalf("BuildNative(ftlc) failed: %v (Emit also failed: %v)", err, eerr)
		}
		t.Fatalf("BuildNative(ftlc) failed: %v\nC:\n%s", err, em.Source)
	}
	if !res.ZeroAlloc {
		t.Fatalf("expected ZeroAlloc=true, facts=%s", string(res.FactsJSON))
	}
	cmd := exec.CommandContext(ctx, outBin)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("ergo_demo run failed: %v stdout=%q stderr=%q", err, outBuf.String(), errBuf.String())
	}
	const wantOut = "ERGO_OK col=60 bsum=297 rsum=6 arr1=35 k=3 co=40,42\n"
	if outBuf.String() != wantOut {
		t.Fatalf("stdout=%q, want %q", outBuf.String(), wantOut)
	}
	t.Logf("ergo_demo (ftlc): size=%d B zero_alloc=%v out=%q", res.SizeBytes, res.ZeroAlloc, strings.TrimSpace(outBuf.String()))
}

func TestWave20ErgonomicsNegatives(t *testing.T) {
	cases := []struct {
		name string
		src  string
		code string
	}{
		{
			name: "guard_non_diverging",
			src: `pkg g
pub fn f(x: i32) -> i32 {
    guard x > 0 else {
        let _y: i32 = 1;
    }
    return x;
}
`,
			code: "KD2004",
		},
		{
			name: "u8_literal_overflow",
			src: `pkg o
pub fn f() -> u8 {
    let x: u8 = 300;
    return x;
}
`,
			code: "KD2004",
		},
		{
			name: "soa_element_addr_rejected",
			src: `pkg s
@soa
struct Pt { x: u32, y: u32 }
var pts: [4]Pt;
pub fn f() -> i32 {
    let _p = &pts[0];
    return 0;
}
`,
			code: "KD3001",
		},
		{
			name: "ambiguous_dot_variant",
			src: `pkg d
enum Color: u32 { Red = 1, Blue }
pub fn f() -> i32 {
    let _x = .Red;
    return 0;
}
`,
			code: "KD2004",
		},
		{
			name: "par_for_outer_scalar_race",
			src: `pkg p
pub fn f() -> i32 {
    let mut total: i64 = 0;
    par for i in 0..4 {
        total += i as i64;
    }
    return total as i32;
}
`,
			code: "KD3007",
		},
		{
			name: "i8_literal_underflow",
			src: `pkg o
pub fn f() -> i8 {
    let x: i8 = -129;
    return x;
}
`,
			code: "KD2004",
		},
		{
			name: "u8_literal_negative",
			src: `pkg o
pub fn f() -> u8 {
    let x: u8 = -1;
    return x;
}
`,
			code: "KD2004",
		},
		{
			name: "par_for_outer_field_race",
			src: `pkg p
struct S { count: i64 }
pub fn f() -> i32 {
    let mut s: S = S.{ count: 0 };
    par for _i in 0..4 {
        s.count += 1;
    }
    return s.count as i32;
}
`,
			code: "KD3007",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file, pdiags, err := frontend.Parse(tc.name+".kd", []byte(tc.src))
			if err != nil || len(pdiags) != 0 {
				t.Fatalf("Parse failed: err=%v diags=%s", err, frontend.RenderDiagnostics([]byte(tc.src), pdiags))
			}
			_, cdiags := frontend.Check(file)
			var got []diagLike
			for _, d := range cdiags {
				got = append(got, diagLike{code: d.Code})
			}
			if !hasErgoDiagCode(got, tc.code) {
				t.Fatalf("expected diagnostic %s, got:\n%s", tc.code, frontend.RenderDiagnostics([]byte(tc.src), cdiags))
			}
		})
	}
}
