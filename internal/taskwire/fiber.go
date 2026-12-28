package taskwire

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/odvcencio/kuda/ir"
)

type Entry func(context.Context, []byte) ([]byte, error)
type Dispatcher struct {
	Manifest  Manifest
	Grants    uint64
	Entries   map[uint32]Entry
	mu        sync.Mutex
	Remaining ir.TaskBudget
}

func (d *Dispatcher) Dispatch(ctx context.Context, frame []byte, cell *CellSpec) ([]byte, error) {
	if cell != nil {
		return nil, errors.New("cell executor required")
	}
	e, err := DecodeEnvelope(frame)
	if err != nil {
		return nil, err
	}
	if err = d.Manifest.Admit(e, d.Grants); err != nil {
		return nil, err
	}
	f := d.Entries[e.FnTableID]
	if f == nil || e.Budget.TimeoutMillis > uint64((1<<63-1)/time.Millisecond) {
		return nil, ErrFrame
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(e.Budget.TimeoutMillis)*time.Millisecond)
	defer cancel()
	d.mu.Lock()
	next, ok := Reserve(d.Remaining, e.Budget)
	if ok && ctx.Err() == nil {
		d.Remaining = next
	} else {
		ok = false
	}
	d.mu.Unlock()
	if !ok {
		return nil, errors.New("deadline or task budget exhausted")
	}
	defer func() { d.mu.Lock(); d.Remaining.MaxThreads += e.Budget.MaxThreads; d.mu.Unlock() }()
	out, err := f(ctx, e.Env)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, err
}

func ParMap[A, B any](xs []A, workers int, f func(A) B) []B {
	out := make([]B, len(xs))
	n := min(len(xs), max(1, workers))
	var wg sync.WaitGroup
	for w := range n {
		wg.Go(func() {
			for i := w; i < len(xs); i += n {
				out[i] = f(xs[i])
			}
		})
	}
	wg.Wait()
	return out
}

func fold[T any](xs []T, workers int, identity T, op func(T, T) T) T {
	if len(xs) == 0 {
		return identity
	}
	var leaves [][]T
	for len(xs) > 0 {
		n := min(len(xs), ir.ParFoldLeafSize)
		leaves = append(leaves, xs[:n])
		xs = xs[n:]
	}
	level := ParMap(leaves, workers, func(xs []T) T {
		v := xs[0]
		for _, x := range xs[1:] {
			v = op(v, x)
		}
		return v
	})
	for len(level) > 1 {
		for i := 0; i < len(level); i += 2 {
			v := level[i]
			if i+1 < len(level) {
				v = op(v, level[i+1])
			}
			level[i/2] = v
		}
		level = level[:(len(level)+1)/2]
	}
	return level[0]
}

func ParFoldI64(xs []int64, w int, id int64, f func(int64, int64) int64) int64 {
	return fold(xs, w, id, f)
}

func ParFoldF64(xs []float64, w int, id float64, f func(float64, float64) float64) float64 {
	return fold(xs, w, id, f)
}
