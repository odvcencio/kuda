package check_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
)

func TestMerkleIncrementalCheckAndParallelAgents250Files(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	proj := check.GenerateSyntheticWorkspace(250)
	if proj.TotalLines < 48000 {
		t.Fatalf("expected ~50k lines, got %d", proj.TotalLines)
	}
	root, err := check.PopulateOverlay(lang, proj)
	if err != nil {
		t.Fatalf("PopulateOverlay: %v", err)
	}
	defer root.Close()

	idx, coldRes, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(coldRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 cold diagnostics, got %d (first: %+v)", len(coldRes.Diagnostics), coldRes.Diagnostics[0])
	}
	if idx.TotalTests != 1000 {
		t.Fatalf("expected 1000 tests, got %d", idx.TotalTests)
	}

	// 1. Body-only 1-line edit inside overlay.Fork():
	targetFile := "pkg_12/unit_02.kd"
	orig := proj.Files[targetFile]
	oldPat := []byte("weight: delta + 5, flags: 1")
	newPat := []byte("weight: delta + 99, flags: 1")
	if !bytes.Contains(orig, oldPat) {
		t.Fatalf("missing target pattern in %s", targetFile)
	}
	bodyEdited := bytes.Replace(orig, oldPat, newPat, 1)

	fk1, err := root.Fork()
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	defer fk1.Close()
	_ = fk1.Put(targetFile, overlay.Document{Language: lang, Source: frontend.InsertSemicolons(bodyEdited)})

	resBody, err := idx.CheckFork(fk1)
	if err != nil {
		t.Fatalf("CheckFork body: %v", err)
	}
	if len(resBody.Diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics on valid body edit: %+v", resBody.Diagnostics)
	}
	if resBody.Stats.SigChangedDecls != 0 || resBody.Stats.BodyOnlyDecls != 1 || resBody.Stats.DeclsRechecked != 1 {
		t.Fatalf("expected sigChanged=0 bodyOnly=1 rechecked=1, got %+v", resBody.Stats)
	}
	if resBody.Stats.SkippedTestsPct < 99.0 {
		t.Fatalf("expected >99%% unaffected tests skipped, got %.2f%%", resBody.Stats.SkippedTestsPct)
	}

	// 2. Recheck all six callers even if the new signature remains compatible.
	// The full frontend allows integer widths to differ. A family change must
	// still report KD2004 in a caller, even if the edited body has other errors.
	sigOld := []byte("func Compute_02_fn0(seed: i32, delta: i32) -> i32")
	for _, ty := range []string{"i64", "bool"} {
		sigNew := []byte("func Compute_02_fn0(seed: i32, delta: " + ty + ") -> i32")
		sigEdited := bytes.Replace(orig, sigOld, sigNew, 1)
		fk2, err := root.Fork()
		if err != nil {
			t.Fatalf("Fork2: %v", err)
		}
		_ = fk2.Put(targetFile, overlay.Document{Language: lang, Source: frontend.InsertSemicolons(sigEdited)})
		resSig, err := idx.CheckFork(fk2)
		fk2.Close()
		if err != nil {
			t.Fatalf("CheckFork sig: %v", err)
		}
		if resSig.Stats.SigChangedDecls != 1 || resSig.Stats.DeclsRechecked != 7 {
			t.Fatalf("expected sigChanged=1 and 7 direct callers+self rechecked for %s, got %+v", ty, resSig.Stats)
		}
		if ty == "i64" && len(resSig.Diagnostics) != 0 {
			t.Fatalf("integer width change rejected: %+v", resSig.Diagnostics[0])
		}
		callerMismatch := false
		for _, d := range resSig.Diagnostics {
			if d.Diag.Code == "KD2004" && d.File != targetFile {
				callerMismatch = true
			}
		}
		if ty == "bool" && !callerMismatch {
			t.Fatalf("expected KD2004 in a caller after i32 to bool signature change, got %+v", resSig.Diagnostics)
		}
	}

	// 3. Plan 9 capability escalation edit (`uses /gpu:rw` -> `uses /gpu:rw, /secrets:ro`):
	capOld := []byte("func Compute_02_fn0(seed: i32, delta: i32) -> i32 uses /gpu:rw")
	capNew := []byte("func Compute_02_fn0(seed: i32, delta: i32) -> i32 uses /gpu:rw, /secrets:ro")
	capEdited := bytes.Replace(orig, capOld, capNew, 1)

	fk3, err := root.Fork()
	if err != nil {
		t.Fatalf("Fork3: %v", err)
	}
	defer fk3.Close()
	_ = fk3.Put(targetFile, overlay.Document{Language: lang, Source: frontend.InsertSemicolons(capEdited)})

	resCap, err := idx.CheckFork(fk3)
	if err != nil {
		t.Fatalf("CheckFork cap: %v", err)
	}
	hasCapErr := false
	for _, d := range resCap.Diagnostics {
		if d.Diag.Code == "KD4201" && strings.Contains(d.Diag.Message, "/secrets:ro") {
			hasCapErr = true
			break
		}
	}
	if !hasCapErr {
		t.Fatalf("expected KD4201 Plan 9 capability violation in callers lacking /secrets:ro, got %+v", resCap.Diagnostics)
	}

	// 4. InspectAt on private helper fn9 (verifies inferred `-> i32` and inferred `uses /gpu:rw` from fn0!):
	lines := strings.Split(string(orig), "\n")
	fn9Line := 1
	for i, ln := range lines {
		if strings.Contains(ln, "func compute_02_fn9(") {
			fn9Line = i + 2
			break
		}
	}
	info, err := idx.InspectAt(targetFile, fn9Line, nil)
	if err != nil {
		t.Fatalf("InspectAt: %v", err)
	}
	if !strings.Contains(info.InferredSignature, "-> i32") || !strings.Contains(info.InferredSignature, "/gpu:rw") {
		t.Fatalf("expected inferred `-> i32` and inferred `uses /gpu:rw` on private fn9, got %q", info.InferredSignature)
	}

	// 5. Parallel 8-agent speculative overlay.Fork() race test.
	var wg sync.WaitGroup
	for a := 0; a < 8; a++ {
		wg.Add(1)
		go func(agent int) {
			defer wg.Done()
			f := proj.FileOrder[agent*30]
			edited := bytes.Replace(proj.Files[f], []byte("weight: delta + 1, flags: 1"), []byte("weight: delta + 777, flags: 1"), 1)
			fk, err := root.Fork()
			if err != nil {
				t.Errorf("agent %d fork: %v", agent, err)
				return
			}
			defer fk.Close()
			_ = fk.Put(f, overlay.Document{Language: lang, Source: frontend.InsertSemicolons(edited)})
			r, err := idx.CheckFork(fk)
			if err != nil || len(r.Diagnostics) != 0 || r.Stats.DeclsRechecked != 1 {
				t.Errorf("agent %d failed: err=%v diags=%d stats=%+v", agent, err, len(r.Diagnostics), r.Stats)
			}
		}(a)
	}
	wg.Wait()
}

func TestCheckPathAndWireSizeVerification(t *testing.T) {
	dir := t.TempDir()
	kdSrc := `pkg demo

@wire(size = 8, align = 4)
struct Header {
    magic: u32le
    len: u32le
}

func helper(h: Header) {
    return h.magic + h.len
}

func validate(h: Header) -> u32le uses /fs:ro {
    return helper(h)
}

test "header_sum" uses /fs:ro {
    let h: Header = Header.{ magic: 10, len: 20 }
    let v: u32le = validate(h)
}
`
	fPath := filepath.Join(dir, "header.kd")
	if err := os.WriteFile(fPath, []byte(kdSrc), 0o644); err != nil {
		t.Fatalf("write temp .kd: %v", err)
	}
	idx, res, err := check.CheckPath(dir)
	if err != nil {
		t.Fatalf("CheckPath: %v", err)
	}
	defer idx.Layer.Close()
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics, got %+v", res.Diagnostics)
	}
	info, err := idx.InspectAt("header.kd", 10, nil)
	if err != nil {
		t.Fatalf("InspectAt: %v", err)
	}
	if !strings.Contains(info.InferredSignature, "-> u32le") || len(info.AffectedTests) != 1 {
		t.Fatalf("unexpected InspectAt on helper: %+v", info)
	}
}

func TestExamplesAndBenchScene3DCheckWithZeroDiagnostics(t *testing.T) {
	for _, rel := range []string{"../examples", "../stdlib", "../x", "../bench/scene3d/scene3d.kd"} {
		if _, err := os.Stat(rel); err != nil {
			continue
		}
		idx, res, err := check.CheckPath(rel)
		if err != nil {
			t.Fatalf("CheckPath(%s): %v", rel, err)
		}
		idx.Layer.Close()
		if len(res.Diagnostics) != 0 {
			t.Fatalf("CheckPath(%s) emitted %d diagnostics; first:\n%s", rel, len(res.Diagnostics), res.Diagnostics[0].Rendered)
		}
	}
}

func TestGenericsDeriveStdlibAndSliceCoercion(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := frontend.InsertSemicolons([]byte(`pkg phase5_test

import std.core
import std.decimal

@derive(Eq, Debug)
struct Holder<T> {
    value: T
}

type I64Holder = Holder<i64>

@wire(size = 8, align = 4)
@derive(Eq, Debug, Wire, Json)
struct Sample {
    a: u32le
    b: i32le
}

func pick_max<T>(a: T, b: T) -> T {
    if a > b {
        return a
    }
    return b
}

func unbox<T>(h: Holder<T>) -> T {
    return h.value
}

func verify_all() -> i32 {
    let hi: i64 = pick_max(21i64, 42i64)
    let clamped: i64 = core.ClampI64(hi, 0, 100)
    let h1: Holder<i64> = Holder.{ value: clamped }
    let h2: I64Holder = Holder.{ value: 42i64 }
    let same: bool = Holder__i64_eq(h1, h2)
    let inner: i64 = unbox(h1)

    let d: decimal.Dec64 = decimal.Dec64FromCents(inner)
    let s: Sample = Sample.{ a: 1, b: 2 }
    let wsz: usize = SAMPLE_WIRE_SIZE
    let ok_wire: bool = Sample_wire_size() == 8 && Sample_eq(s, s) && wsz == 8 && !decimal.Dec64IsNegative(d)

    arena scratch(128B) {
        let buf: []mut u8 = scratch.alloc_zeroed(64)
        let n: usize = Sample_to_json(s, buf)
        let ro: []u8 = buf[0..n]
        if same && ok_wire && ro.len == n {
            return 0
        }
    }
    return 1
}
`))
	root := overlay.New()
	defer root.Close()
	if err := root.Put("main.kd", overlay.Document{Language: lang, Source: src}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics, got %d:\n%s", len(res.Diagnostics), res.Diagnostics[0].Rendered)
	}
	info, err := idx.InspectAt("main.kd", 22, nil)
	if err != nil {
		t.Fatalf("InspectAt generic fn: %v", err)
	}
	if !strings.Contains(info.InferredSignature, "func pick_max<T>(a: T, b: T) -> T") {
		t.Fatalf("expected generic signature in InspectAt, got %q", info.InferredSignature)
	}

	// Verify incremental CheckFork on a file importing std.core & std.decimal also produces 0 diagnostics.
	fk, err := root.Fork()
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	defer fk.Close()
	edited := bytes.Replace(src, []byte("core.ClampI64(hi, 0, 100)"), []byte("core.ClampI64(hi, 1, 99)"), 1)
	if err := fk.Put("main.kd", overlay.Document{Language: lang, Source: edited}); err != nil {
		t.Fatalf("fk.Put: %v", err)
	}
	forkRes, err := idx.CheckFork(fk)
	if err != nil {
		t.Fatalf("CheckFork: %v", err)
	}
	if len(forkRes.Diagnostics) != 0 {
		t.Fatalf("expected 0 CheckFork diagnostics, got %d:\n%s", len(forkRes.Diagnostics), forkRes.Diagnostics[0].Rendered)
	}
	if forkRes.Stats.BodyOnlyDecls != 1 || forkRes.Stats.SigChangedDecls != 0 {
		t.Fatalf("expected body-only incremental edit, got %+v", forkRes.Stats)
	}
}

func TestPhase9AOSFSIOClockRandPrelude(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := frontend.InsertSemicolons([]byte(`pkg cli_demo

func main() ! uses /env:ro, /fs:rw, /clock:ro, /rand:ro, /io/stdin:ro {
    let argc: usize = os.argc()
    let prog: str = os.argv(0)
    let home: ?str = os.env("HOME")
    let home_val: str = home ?? "/tmp"
    let exists: bool = fs.exists(prog)
    let t0: Duration = clock.mono_ns()
    let wall: i64 = clock.wall_ns()
    let nonce: u64 = rand.u64()

    arena scratch(64KiB) {
        let stdin_bytes: []u8 = io.read_stdin(scratch)
        let raw: []u8 = fs.read_file(scratch, home_val)?
        let written: usize = fs.write_file("/tmp/out.txt", raw)?
        let txt: str = str.from_bytes(raw)
        let first: str = str.split_line(txt, 0)
        let sub: str = str.slice(first, 0, 8)
        let raw2: []u8 = str.as_bytes(sub)
        let trimmed: str = sub.trim()
        let has_a: bool = trimmed.contains("a")
        if exists && has_a && argc > 0 && raw2.len <= stdin_bytes.len && written > 0 {
            println("{}:{}: {}", prog, wall, sub)
            print("{} ", t0)
            eprintln("nonce={}", nonce)
            eprint("done={}", argc)
        }
    }
    if wall == 0 {
        os.exit(1)
    }
    return
}
`))
	root := overlay.New()
	defer root.Close()
	if err := root.Put("cli_demo.kd", overlay.Document{Language: lang, Source: src}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	_, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics on Phase 9A CLI program, got %d:\n%s", len(res.Diagnostics), res.Diagnostics[0].Rendered)
	}
}

func TestPhase11AConcurrencyAndBudgetPrelude(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := frontend.InsertSemicolons([]byte(`pkg phase11_demo

@budget(arena = 64KiB, threads = 4, disk_write = 1MiB)
func run_worker(path: str) -> !i32 uses /fs:ro {
    disk.set_write_budget(1MiB)
    var counter: i64 = 0
    let tok: u64 = cancel.token()
    let cpus: usize = os.cpu_count()
    let rss: Bytes = mem.rss_bytes()
    let deadline: Duration = timeout(10ms)

    let prev: i64 = atomic.add_i64(&mut counter, 1)
    let _sub: i64 = atomic.sub_i64(&mut counter, 0)
    let _swapped: i64 = atomic.xchg_i64(&mut counter, prev + 1)
    let _ok: bool = atomic.cas_i64(&mut counter, prev + 1, 2)
    atomic.store_i64(&mut counter, 3)
    let cur: i64 = atomic.load_i64(&counter)
    atomic.fence()

    let view: []u8 = fs.mmap_ro(path)?
    let vlen: usize = view.len
    fs.munmap(view)

    let written: Bytes = disk.bytes_written()
    if cur == 3 && cpus > 0 && rss > 0B && written <= 1MiB && deadline == 10ms && vlen >= 0 && !cancel.is_cancelled(tok) {
        cancel.trigger(tok)
        return 0
    }
    return 1
}
`))
	root := overlay.New()
	defer root.Close()
	if err := root.Put("phase11.kd", overlay.Document{Language: lang, Source: src}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	_, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		var msgs []string
		for _, d := range res.Diagnostics {
			msgs = append(msgs, d.Rendered)
		}
		t.Fatalf("expected 0 diagnostics on Phase 11A program, got %d:\n%s", len(res.Diagnostics), strings.Join(msgs, "\n"))
	}
}

func TestPhase13AFSMHelpersAndDynamicStdlib(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := frontend.InsertSemicolons([]byte(`pkg phase13_fsm

@fsm(initial = Idle, terminal = "Committed | Aborted")
@transition("Idle -> Preparing", "Preparing -> Committed | Aborted", "Aborted -> Idle")
enum TxState : u8 {
    Idle = 0
    Preparing = 1
    Committed = 2
    Aborted = 3
}

func run_tx() -> !i32 {
    let s0: TxState = TxState_initial()
    let n: u32 = TxState_state_count()
    let can: bool = TxState_can_transition(s0, TxState.Preparing)
    let s1: TxState = TxState_transition(s0, .Preparing)?
    let s2: TxState = TxState_transition(s1, TxState.Committed)?
    let done: bool = TxState_is_terminal(s2)
    if n == 4 && can && done {
        return 0
    }
    return 1
}
`))
	root := overlay.New()
	defer root.Close()
	if err := root.Put("fsm_demo.kd", overlay.Document{Language: lang, Source: src}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		var msgs []string
		for _, d := range res.Diagnostics {
			msgs = append(msgs, d.Rendered)
		}
		t.Fatalf("expected 0 diagnostics on Phase 13A @fsm program, got %d:\n%s", len(res.Diagnostics), strings.Join(msgs, "\n"))
	}
	if !idx.Symbols["phase13_fsm.TxState"].HasFSM {
		t.Fatal("expected TxState.HasFSM == true")
	}
}

func TestPhase14AConstArrayReceiverMethodsAndAltTimeout(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := frontend.InsertSemicolons([]byte(`pkg phase14_demo

const N: usize = 4

struct Point {
    x: i64
    y: i64
}

struct Counter {
    val: i64
}

struct Buf {
    items: [N]i64
}

func (self: Point) manhattan() -> i64 {
    return self.x + self.y
}

func (self: &mut Counter) inc(delta: i64) -> void {
    self.val = self.val + delta
}

func (self: &Counter) get() -> i64 {
    return self.val
}

func (self: &Buf) sum_items() -> i64 {
    var s: i64 = 0
    for i in 0..N {
        s = s + self.items[i]
    }
    return s
}

func test_timeout() -> i64 {
    let ch: chan<i64> = chan<i64>(2)
    var out: i64 = 0
    alt {
        v := <-ch => {
            out = v
        }
        timeout(15ms) => {
            out = 77
        }
    }
    return out
}

func run_all() -> i32 {
    let b: Buf = Buf.{ items: [1, 2, 3, 4] }
    let arr_sum: i64 = b.sum_items()
    var zeroed: [N]i64
    let xs: [N]i64 = [1, 2, 3, 4]
    let x0: i64 = xs[0] + zeroed[0]

    let p: Point = Point.{ x: 3, y: 7 }
    let d1: i64 = p.manhattan()

    var c: Counter = Counter.{ val: 10 }
    c.inc(5)
    let cv: i64 = c.get()

    let tv: i64 = test_timeout()
    if arr_sum == 10 && x0 == 1 && d1 == 10 && cv == 15 && tv == 77 {
        return 0
    }
    return 1
}
`))
	root := overlay.New()
	defer root.Close()
	if err := root.Put("maturity.kd", overlay.Document{Language: lang, Source: src}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		var msgs []string
		for _, d := range res.Diagnostics {
			msgs = append(msgs, d.Rendered)
		}
		t.Fatalf("expected 0 diagnostics on Phase 14A program, got %d:\n%s", len(res.Diagnostics), strings.Join(msgs, "\n"))
	}
	m := idx.Symbols["phase14_demo.Buf.sum_items"]
	if m == nil || m.Receiver == nil || m.Receiver.Type != "&Buf" {
		t.Fatalf("expected Buf.sum_items with receiver &Buf, got %+v", m)
	}
	if !strings.Contains(m.FormatSignature(), "func (self: &Buf) sum_items() -> i64") {
		t.Fatalf("unexpected method signature: %q", m.FormatSignature())
	}

	// Verify bad timeout(42) emits KD2004 Duration mismatch.
	bad := bytes.Replace(src, []byte("timeout(15ms)"), []byte("timeout(42)"), 1)
	fk, err := root.Fork()
	if err != nil {
		t.Fatalf("Fork: %v", err)
	}
	defer fk.Close()
	if err := fk.Put("maturity.kd", overlay.Document{Language: lang, Source: bad}); err != nil {
		t.Fatalf("fk.Put: %v", err)
	}
	badRes, err := idx.CheckFork(fk)
	if err != nil {
		t.Fatalf("CheckFork: %v", err)
	}
	hasTimeoutErr := false
	for _, d := range badRes.Diagnostics {
		if d.Diag.Code == "KD2004" && strings.Contains(d.Diag.Message, "Duration") {
			hasTimeoutErr = true
		}
	}
	if !hasTimeoutErr {
		t.Fatalf("expected KD2004 Duration error on timeout(42), got %+v", badRes.Diagnostics)
	}
}

func TestPhase15TraitsImplLinearErrorUnionAndConstGenerics(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatalf("grammar.Language: %v", err)
	}
	src := frontend.InsertSemicolons([]byte(`pkg phase15_demo

enum IoErr {
    NotFound
}

enum ParseErr {
    BadSyntax
}

@shareable
trait Scorable {
    func score(self: &Self) -> i64
}

@unit("m/s")
@no_panic
@prove_elided
func clamp_speed(v: i64) -> i64 {
    guard v >= 0 else {
        return 0
    }
    return v
}

struct Mat<T, const R: usize, const C: usize> {
    data: T
}

@shareable
linear struct Handle {
    fd: i32
}

@specialize
impl Scorable for Handle {
    func score(self: &Handle) -> i64 {
        return self.fd as i64
    }
}

func open_and_score(h: Handle) -> i64 ! (IoErr | ParseErr) {
    return h.score()
}

@atomic_step
@step(hz = 60)
func tick() -> void {
}
`))
	root := overlay.New()
	defer root.Close()
	if err := root.Put("phase15.kd", overlay.Document{Language: lang, Source: src}); err != nil {
		t.Fatalf("root.Put: %v", err)
	}
	idx, res, err := check.BuildWorkspaceIndex(lang, root)
	if err != nil {
		t.Fatalf("BuildWorkspaceIndex: %v", err)
	}
	if len(res.Diagnostics) != 0 {
		var msgs []string
		for _, d := range res.Diagnostics {
			msgs = append(msgs, d.Rendered)
		}
		t.Fatalf("expected 0 diagnostics on Phase 15 program, got %d:\n%s", len(res.Diagnostics), strings.Join(msgs, "\n"))
	}
	if h := idx.Symbols["phase15_demo.Handle"]; h == nil || !h.IsLinear {
		t.Fatalf("expected Handle.IsLinear == true, got %+v", h)
	}
	if sc := idx.Symbols["phase15_demo.Scorable"]; sc == nil || sc.Kind != check.KindTrait || len(sc.Methods) != 1 {
		t.Fatalf("expected trait Scorable with 1 method, got %+v", sc)
	}
	if im := idx.Symbols["phase15_demo.Handle.score"]; im == nil || im.Receiver == nil {
		t.Fatalf("expected impl method Handle.score indexed, got %+v", im)
	}
}
