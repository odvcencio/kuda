package gfx3d

import (
	"context"
	"errors"
	"strings"
	"syscall/js"
	"testing"
	"time"
)

const submittedMethod = "onSubmittedWorkDone"

func TestBrowserWGPUWaitForSubmittedWork(t *testing.T) {
	s, p, manifest := browserMesh(t)
	s.method(s.queue, submittedMethod, js.Global().Get("Promise").Call("resolve"))
	_, err := p.Replay(meshFrame(t, manifest, 1, true, true, 1, 1))
	gpuCheck(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := p.WaitForSubmittedWork(ctx); !errors.Is(err, context.Canceled) || s.count(submittedMethod) != 0 {
		t.Fatalf("Replay or a canceled wait touched the queue fence: %v", err)
	}
	gpuCheck(t, p.WaitForSubmittedWork(context.Background()))
	if s.count(submittedMethod) != 1 || s.count("submit") != 1 {
		t.Fatal("expected one submission and one explicit completion request")
	}
}

func TestBrowserWGPUWaitFailures(t *testing.T) {
	s, p, m := browserMesh(t)
	promise := js.Global().Get("Promise")
	fail := func(want string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := p.WaitForSubmittedWork(ctx); err == nil || !strings.Contains(err.Error(), want) || p.Err() != nil {
			t.Fatalf("wait error %v, want %q and a usable player, got %v", err, want, p.Err())
		}
	}
	fail(submittedMethod)
	s.queue.Set(submittedMethod, 4)
	fail(submittedMethod)
	// Calling Map.clear on a non-Map throws a native TypeError.
	throws := js.Global().Get("Map").Get("prototype").Get("clear")
	js.Global().Get("Object").Call("defineProperty", s.device, "queue", map[string]any{"get": throws})
	if _, err := NewBrowserWGPUPlayer(s.device, s.context, GpuFormatBGRA8, m, DeviceLimits{}); err == nil {
		t.Fatal("accepted a throwing queue getter")
	}
	s.queue.Set(submittedMethod, throws)
	fail(submittedMethod)
	for _, value := range []js.Value{js.Null(), js.Undefined(), js.ValueOf(7), js.ValueOf(map[string]any{"then": throws})} {
		s.method(s.queue, submittedMethod, value)
		fail("promise")
	}
	for _, queue := range []js.Value{js.Undefined(), js.Null(), js.ValueOf(4), js.Global().Get("Object").Call("defineProperty",
		js.Global().Get("Object").New(), submittedMethod, map[string]any{"get": throws})} {
		p.gpu.queue = queue
		fail(submittedMethod)
	}
	p.gpu.queue = s.queue
	s.method(s.queue, submittedMethod, promise.Call("reject", js.Global().Get("Error").New("queue failed")))
	fail("queue failed")
	s.method(s.queue, submittedMethod, promise.Call("reject", js.Null()))
	fail("no message")
	s.method(s.queue, submittedMethod, promise.Call("resolve"))
	gpuCheck(t, p.WaitForSubmittedWork(context.Background()))
}

type pendingSubmission struct {
	resolve, reject js.Value
	result          chan error
}

func beginSubmission(t *testing.T, s *browserDeviceSpy, p *BrowserWGPUPlayer, ctx context.Context) *pendingSubmission {
	t.Helper()
	wait := &pendingSubmission{result: make(chan error, 1)}
	init := js.FuncOf(func(_ js.Value, args []js.Value) any {
		wait.resolve, wait.reject = args[0], args[1]
		return nil
	})
	promise := js.Global().Get("Promise").New(init)
	init.Release()
	called := make(chan struct{})
	method := js.FuncOf(func(this js.Value, args []js.Value) any {
		if !this.Equal(s.queue) || len(args) != 0 {
			t.Error("wrong receiver or arguments to GPUQueue.onSubmittedWorkDone")
		}
		close(called)
		return promise
	})
	s.functions = append(s.functions, method)
	s.queue.Set(submittedMethod, method)
	go func() { wait.result <- p.WaitForSubmittedWork(ctx) }()
	select {
	case <-called:
	case <-time.After(time.Second):
		t.Fatal("queue wait did not start")
	}
	flushWebGPUPromises(t)
	select {
	case err := <-wait.result:
		t.Fatalf("returned before completion: %v", err)
	default:
	}
	return wait
}

func (w *pendingSubmission) finish(t *testing.T) error {
	t.Helper()
	select {
	case err := <-w.result:
		return err
	case <-time.After(time.Second):
		t.Fatal("queue wait did not finish")
		return nil
	}
}

// syscall/js logs a call to a released js.Func rather than panicking.
func checkLateSubmissionCallbacks(t *testing.T) {
	t.Helper()
	console := js.Global().Get("console")
	previous := console.Get("error")
	report := js.FuncOf(func(_ js.Value, args []js.Value) any {
		t.Errorf("unexpected console error: %v", args)
		return nil
	})
	console.Set("error", report)
	t.Cleanup(func() {
		console.Set("error", previous)
		report.Release()
	})
}

func TestBrowserWGPUWaitCancellation(t *testing.T) {
	checkLateSubmissionCallbacks(t)
	s, p, _ := browserMesh(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := beginSubmission(t, s, p, ctx)
	second := beginSubmission(t, s, p, context.Background())
	cancel()
	if err := first.finish(t); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait returned %v", err)
	}
	first.reject.Invoke(js.Global().Get("Error").New("late rejection"))
	flushWebGPUPromises(t)
	select {
	case err := <-second.result:
		t.Fatalf("canceling the first wait interrupted a second wait: %v", err)
	default:
	}
	second.resolve.Invoke()
	gpuCheck(t, second.finish(t))
}

func TestBrowserWGPUWaitTermination(t *testing.T) {
	checkLateSubmissionCallbacks(t)
	for _, why := range []string{"close", "loss", "uncaptured error"} {
		t.Run(why, func(t *testing.T) {
			s, p, _ := browserMesh(t)
			ctx := context.Background()
			first := beginSubmission(t, s, p, ctx)
			second := beginSubmission(t, s, p, ctx)
			switch why {
			case "close":
				p.Close()
			case "loss":
				s.lost.Invoke(map[string]any{"message": "lost during submission"})
			case "uncaptured error":
				s.onError.Invoke(map[string]any{"error": map[string]any{"message": "invalid pass"}})
			}
			for _, err := range []error{first.finish(t), second.finish(t), p.WaitForSubmittedWork(ctx)} {
				if why == "close" {
					if err == nil || !strings.Contains(err.Error(), "closed") {
						t.Fatalf("wait after Close: %v", err)
					}
				} else if err == nil || err != p.Err() {
					t.Fatalf("terminal error %v, observed %v", p.Err(), err)
				}
			}
			p.Close()
			first.resolve.Invoke()
			second.reject.Invoke(js.Null())
			flushWebGPUPromises(t)
		})
	}
}

func TestBrowserWGPUWaitReentrantClose(t *testing.T) {
	s, p, _ := browserMesh(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The queue call itself can reenter Go before it returns a promise.
	stop := js.FuncOf(func(js.Value, []js.Value) any {
		cancel()
		p.Close()
		return js.Global().Get("Promise").Call("resolve")
	})
	defer stop.Release()
	s.queue.Set(submittedMethod, stop)
	if err := p.WaitForSubmittedWork(ctx); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("reentrant Close must win over cancellation and success: %v", err)
	}
}
