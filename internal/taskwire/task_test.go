package taskwire

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/odvcencio/kuda/ir"
)

var limits = ir.TaskBudget{MaxThreads: 1, TimeoutMillis: 1000, MaxSteps: 5}

func TestEnvelope(t *testing.T) {
	if CRC32C([]byte("123456789")) != 0xe3069283 {
		t.Fatal("CRC-32C")
	}
	for _, n := range []int{151, 152, 65535, 65536, 65537} {
		e := Envelope{FnTableID: 1, Budget: limits, Env: make([]byte, max(n-152, 0))}
		p, err := e.MarshalBinary()
		if n > 65536 {
			if err == nil {
				t.Fatal("oversize")
			}
			p = make([]byte, n)
		} else if err != nil {
			t.Fatal(err)
		}
		p = append([]byte{0}, p[:n]...)[1:]
		got, err := DecodeEnvelope(p)
		if (err == nil) != (n >= 152 && n <= 65536) {
			t.Fatal(n, err)
		}
		if err == nil && (got.Budget != limits || len(got.Env) != n-152) {
			t.Fatal(n)
		}
	}
	e := Envelope{FnTableID: 1, Budget: limits, UsesMask: 1, CodeDigest: CodeDigest([]byte("body"))}
	p, _ := e.MarshalBinary()
	for i := range p {
		p[i] ^= 1
		if _, err := DecodeEnvelope(p); err == nil {
			t.Fatal(i)
		}
		p[i] ^= 1
	}
	for _, i := range []int{4, 6, 40, 44, 64, 104, 144} {
		b := slices.Clone(p)
		if i == 44 || i == 144 {
			le.PutUint32(b[i:], math.MaxUint32)
		} else {
			clear(b[i : i+4])
		}
		le.PutUint32(b[148:], CRC32C(b[:148]))
		if _, err := DecodeEnvelope(b); err == nil {
			t.Fatal(i)
		}
	}
	if _, err := DecodeEnvelope(append(p, 0)); err == nil {
		t.Fatal("trailing byte")
	}
	m := Manifest{CodeDigest: e.CodeDigest, Entries: []ir.TaskSpec{{FnTableID: 1, Budget: limits, UsesMask: 1}}}
	if m.Admit(e, 0) == nil {
		t.Fatal("escalation")
	}
	e.CodeDigest[0]++
	if m.Admit(e, 1) == nil {
		t.Fatal("stale")
	}
	e.CodeDigest = m.CodeDigest
	d := Dispatcher{Manifest: m, Grants: 1, Remaining: limits, Entries: map[uint32]Entry{1: func(context.Context, []byte) ([]byte, error) { return nil, nil }}}
	cell := CellSpec{Tier: Hardened, Grants: 1, Limits: limits}
	weak := cell
	weak.Tier = Workspace
	if weak.Admit(cell, e) == nil || cell.Admit(cell, e) != nil {
		t.Fatal("tier")
	}
	if _, err := d.Dispatch(t.Context(), p, &cell); err == nil {
		t.Fatal("downgrade")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.Dispatch(ctx, p, nil); err == nil {
		t.Fatal("deadline")
	}
	if _, err := d.Dispatch(t.Context(), p, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Dispatch(t.Context(), p, nil); err == nil {
		t.Fatal("exhausted")
	}
	var classes []string
	for i := range 65 {
		classes = append(classes, fmt.Sprintf("%02d", i))
	}
	if _, err := Dictionary(classes); err == nil {
		t.Fatal("overflow")
	}
	if mask, err := UsesMask(classes[:64], classes[:64]); err != nil || mask != math.MaxUint64 {
		t.Fatal(mask, err)
	}
}

func TestOrderedFold(t *testing.T) {
	xs := make([]float64, 256*8+1)
	for i := range xs {
		xs[i] = []float64{1e20, 1, -1e20, 3}[i%4]
	}
	add := func(a, b float64) float64 { return a + b }
	for _, w := range []int{1, 2, 4, 8} {
		v := ParFoldF64(xs, w, 100, add)
		if math.Float64bits(v) != math.Float64bits(ParFoldF64(xs, 1, 100, add)) {
			t.Fatal(w)
		}
		if !math.Signbit(ParFoldF64([]float64{math.Copysign(0, -1)}, w, 0, add)) {
			t.Fatal("identity injected")
		}
		if ParFoldI64([]int64{2, 3}, w, 99, func(x, y int64) int64 { return x + y }) != 5 {
			t.Fatal(w)
		}
	}
}

func TestTLV(t *testing.T) {
	fs := []Field{{1, 4, []byte{1}}, {2, 5, []byte("ok")}}
	p, e := EncodeTLV(fs)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = EncodeTLV([]Field{{1, 7, p}, {2, 8, p}}); e != nil {
		t.Fatal(e)
	}
	for _, bad := range [][]Field{{fs[0], fs[0]}, {fs[1], fs[0]}, {{1, 4, []byte{2}}}, {{1, 5, []byte{255}}}, {{1, 7, p[:2]}}} {
		if _, e := EncodeTLV(bad); e == nil {
			t.Fatal(bad)
		}
	}
}

func openTest(t *testing.T, path string) *WAL {
	t.Helper()
	w, e := OpenRun(path, [16]byte{})
	if e != nil {
		t.Fatal(e)
	}
	return w
}

func TestJournalRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run")
	a, _ := (Record{Kind: RunStarted, Seq: 1}).MarshalBinary()
	b, _ := (Record{Kind: NodeStarted, Seq: 2, Payload: []byte("mutation!")}).MarshalBinary()
	for i := 0; i <= len(b); i++ {
		if e := os.WriteFile(path, append(a, b[:i]...), 0600); e != nil {
			t.Fatal(e)
		}
		w := openTest(t, path)
		rs, e := w.Scan()
		if e != nil || len(rs) != 1+i/len(b) {
			t.Fatal(i, rs, e)
		}
		if e = w.CloseRun(); e != nil {
			t.Fatal(e)
		}
		st, e := os.Stat(path)
		if e != nil || int(st.Size()) != len(a)+i/len(b)*len(b) {
			t.Fatal(i, e)
		}
	}
	for _, i := range []int{0, 4, 5, 6, 8, 32, 56, 60} {
		p := append(slices.Clone(a), b...)
		p[i] ^= 128
		if e := os.WriteFile(path, p, 0600); e != nil {
			t.Fatal(e)
		}
		if w, e := OpenRun(path, [16]byte{}); e == nil {
			w.CloseRun()
			t.Fatal("interior corruption", i)
		}
	}
}

func TestQueueFencingAndCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal")
	w := openTest(t, path)
	q := Queue{w}
	k := Key{}
	var token uint64
	advance := func(state State) {
		t.Helper()
		var e error
		token, e = q.Transition(k, token, state)
		if e != nil {
			t.Fatal(e)
		}
	}
	advance(Prepared)
	advance(Queued)
	advance(Leased)
	stale := token
	advance(Leased)
	if _, e := q.Transition(k, stale, Running); e == nil {
		t.Fatal("stale lease")
	}
	advance(Running)
	advance(Succeeded)
	if _, e := q.Transition(k, token, Running); e == nil {
		t.Fatal("terminal")
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if e := w.SaveCheckpoint(0, 1, nil); e == nil {
				wins.Add(1)
			} else if e != ErrConflict {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal(wins.Load())
	}
	h, e := w.PutBlob([]byte("state"))
	if e != nil {
		t.Fatal(e)
	}
	if e = w.CloseRun(); e != nil {
		t.Fatal(e)
	}
	w = openTest(t, path)
	defer w.CloseRun()
	if b, e := w.GetBlob(h); e != nil || string(b) != "state" {
		t.Fatal(e)
	}
	if w.SaveCheckpoint(0, 1, nil) == nil || w.SaveCheckpoint(1, 2, nil) != nil {
		t.Fatal("checkpoint")
	}
}

func TestReplayCrash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wal")
	w := openTest(t, path)
	d := ReplayDispatcher{w}
	k := Key{Occurrence: 1}
	in := []byte("pay")
	count := 0
	mutate := func() ([]byte, error) { count++; return nil, errors.New("lost ack") }
	if _, e := d.Dispatch(k, in, false, mutate); e == nil {
		t.Fatal("expected lost ack")
	}
	if e := w.CloseRun(); e != nil {
		t.Fatal(e)
	}
	w = openTest(t, path)
	defer w.CloseRun()
	d.Journal = w
	if _, e := d.Dispatch(k, in, false, mutate); e != ErrReconciliation {
		t.Fatal(e)
	}
	if state, _, _ := (Queue{w}).State(k); state != ReconciliationRequired {
		t.Fatal(state)
	}
	payload, _ := EncodeTLV([]Field{{1, 6, []byte("done")}})
	if e := w.Append(Record{Key: k, Seq: 3, Kind: EffectReconciled, Payload: payload}); e != nil {
		t.Fatal(e)
	}
	if b, e := d.Dispatch(k, in, false, mutate); e != nil || !bytes.Equal(b, []byte("done")) {
		t.Fatal(b, e)
	}
	_, e := d.Dispatch(k, []byte("change"), false, mutate)
	var diff *ReplayDivergenceError
	if !errors.As(e, &diff) || diff.Code() != "KD8101" || diff.ExitCode() != 81 || count != 1 {
		t.Fatal(count, e)
	}
	for _, kind := range []Kind{ApprovalDecided, SignalReceived} {
		for i := range 2 {
			ok, e := d.Deliver(k, kind, in)
			if e != nil || ok != (i == 0) {
				t.Fatal(kind, e)
			}
		}
	}
}

func TestReplayKey(t *testing.T) {
	w := openTest(t, filepath.Join(t.TempDir(), "wal"))
	defer w.CloseRun()
	d := ReplayDispatcher{w}
	k := Key{Occurrence: 1}
	call := func() ([]byte, error) { return []byte("ok"), nil }
	if _, e := d.Dispatch(k, nil, false, call); e != nil {
		t.Fatal(e)
	}
	if v, e := d.Replay(k, nil, false); e != nil || string(v) != "ok" {
		t.Fatal(v, e)
	}
	for _, bad := range []Key{{Occurrence: 2}, {Occurrence: 1, StepKey: [16]byte{1}}, {Occurrence: 1, RunID: [16]byte{1}}} {
		var diff *ReplayDivergenceError
		if _, e := d.Replay(bad, nil, false); !errors.As(e, &diff) {
			t.Fatal(bad, e)
		}
	}
}

func TestJournalKinds(t *testing.T) {
	for i, k := range []Kind{RunStarted, NodeCompleted, NodeWaiting, NodeFaulted, ApprovalDecided, SignalReceived, RunResumed, RunPaused, RunCanceled, RunCompleted, NodeStarted, NodeStopped, RegionExpanded, RunSuspended, RegionAttempt, RaceWon, EffectResult, ClockObserved, TimerFired, CheckpointSaved, EffectReconciled, RetryAuthorized} {
		b, err := (Record{Kind: k, Seq: 1}).MarshalBinary()
		if err != nil || int(b[5]) != i+1 {
			t.Fatalf("%s: want ID %d, got %d (%v)", k, i+1, k, err)
		}
	}
}
