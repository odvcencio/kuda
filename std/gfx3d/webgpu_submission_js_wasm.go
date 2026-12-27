package gfx3d

import (
	"context"
	"errors"
	"fmt"
	"syscall/js"
)

// WaitForSubmittedWork waits for GPUQueue.onSubmittedWorkDone on the player's
// queue, covering all work submitted before that call. Display presentation
// and asynchronous validation errors can arrive later. Replay never waits.
//
// Call from a Go goroutine outside a syscall/js callback. Multiple waits may
// overlap. Context cancellation stops just this wait. Close and terminal
// device errors interrupt every pending wait. If several outcomes are ready
// together, a terminal player error takes precedence, then cancellation.
func (p *BrowserWGPUPlayer) WaitForSubmittedWork(ctx context.Context) error {
	if ctx == nil {
		return errors.New("WebGPU queue wait requires a context")
	}
	if p == nil || p.gpu == nil {
		return errors.New("uninitialized WebGPU player")
	}
	if err := p.waitStatus(ctx); err != nil {
		return err
	}
	err := webWaitForQueue(ctx, p.gpu.queue, p.stopped)
	if status := p.waitStatus(ctx); status != nil {
		return status
	}
	return err
}

func (p *BrowserWGPUPlayer) waitStatus(ctx context.Context) error {
	if p.err != nil {
		return p.err
	}
	if p.closed {
		return errors.New("closed WebGPU player")
	}
	return ctx.Err()
}

func webWaitForQueue(ctx context.Context, queue js.Value, stopped <-chan struct{}) error {
	work, err := webInvoke(queue, "onSubmittedWorkDone")
	if err != nil {
		return err
	}
	// Require a real promise before racing. Promise.race alone would
	// treat a missing return value as successful completion.
	work, err = webThen(work)
	if err != nil {
		return fmt.Errorf("WebGPU onSubmittedWorkDone expected a promise: %w", err)
	}
	race, cancel := webCancelable(work)
	done := make(chan error, 1)
	ok := js.FuncOf(func(js.Value, []js.Value) any { done <- nil; return nil })
	defer ok.Release()
	fail := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- fmt.Errorf("WebGPU onSubmittedWorkDone: %s", webErrorMessage(args, false))
		return nil
	})
	defer fail.Release()
	if _, err := webThen(race, ok, fail); err != nil {
		return err
	}
	// Drain the one race callback before releasing either function. The
	// original queue work continues even when the caller stops waiting.
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	case <-stopped:
	}
	cancel.Invoke()
	return <-done
}
