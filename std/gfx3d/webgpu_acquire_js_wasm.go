package gfx3d

import (
	"errors"
	"fmt"
	"syscall/js"
)

// AcquireBrowserWGPU requests a default GPUDevice and returns it with the
// canvas's WebGPU context and preferred KGPU format for NewBrowserWGPUPlayer.
// Run it in a goroutine outside a syscall/js callback. It blocks until the
// browser settles the requests. The caller owns the device and must destroy
// it after closing any players, even if player creation fails.
func AcquireBrowserWGPU(canvas js.Value) (device, context js.Value, format uint32, err error) {
	gpu := webProperty(webProperty(js.Global(), "navigator"), "gpu")
	if gpu.Type() != js.TypeObject {
		return js.Undefined(), js.Undefined(), 0, errors.New("navigator.gpu unavailable")
	}
	if !webHasMethods(canvas, "getContext") {
		return js.Undefined(), js.Undefined(), 0, errors.New("WebGPU canvas unavailable")
	}
	preferred, err := webInvoke(gpu, "getPreferredCanvasFormat")
	if err != nil {
		return js.Undefined(), js.Undefined(), 0, err
	}
	switch preferred.String() {
	case webFormats[GpuFormatBGRA8]:
		format = GpuFormatBGRA8
	case webFormats[GpuFormatRGBA8]:
		format = GpuFormatRGBA8
	default:
		return js.Undefined(), js.Undefined(), 0, fmt.Errorf("unsupported WebGPU canvas format %q", preferred)
	}
	adapter, err := webRequest(gpu, "requestAdapter")
	if err != nil {
		return js.Undefined(), js.Undefined(), 0, err
	}
	device, err = webRequest(adapter, "requestDevice")
	if err != nil {
		return js.Undefined(), js.Undefined(), 0, err
	}
	context, err = webCanvasContext(device, canvas)
	if err != nil {
		_, _ = webInvoke(device, "destroy")
		return js.Undefined(), js.Undefined(), 0, err
	}
	return device, context, format, nil
}

func webCanvasContext(device, canvas js.Value) (js.Value, error) {
	if !webHasMethods(device, "destroy", "addEventListener", "removeEventListener") ||
		webProperty(device, "queue").Type() != js.TypeObject || webProperty(device, "limits").Type() != js.TypeObject {
		return js.Undefined(), errors.New("invalid WebGPU device")
	}

	// A device can arrive already lost. Chain both promises once so the
	// native then validates device.lost and an existing loss wins the race.
	// Only the short-lived race gets Go callbacks.
	lost, err := webThen(webProperty(device, "lost"))
	if err != nil {
		return js.Undefined(), fmt.Errorf("invalid WebGPU device.lost: %w", err)
	}
	promise := js.Global().Get("Promise")
	ready := js.Global().Get("Object").New()
	race := promise.Call("race", []any{lost, promise.Call("resolve", ready).Call("then")})
	status, err := webAwaitObject(race, "device lost")
	if err != nil {
		return js.Undefined(), err
	}
	if !status.Equal(ready) {
		return js.Undefined(), fmt.Errorf("WebGPU device lost: %s", webErrorMessage([]js.Value{status}, false))
	}
	ctx, err := webInvoke(canvas, "getContext", "webgpu")
	if err != nil {
		return js.Undefined(), err
	}
	if !webHasMethods(ctx, "configure", "unconfigure", "getCurrentTexture") || !webProperty(ctx, "canvas").Equal(canvas) {
		return js.Undefined(), errors.New("getContext returned no usable WebGPU canvas context")
	}
	return ctx, nil
}

// Reflect lets webCall catch throwing getters as well as method exceptions.
func webProperty(receiver js.Value, name string) js.Value {
	value, _ := webCall(js.Global().Get("Reflect"), "get", receiver, name)
	return value
}

func webHasMethods(receiver js.Value, names ...string) bool {
	if receiver.Type() != js.TypeObject {
		return false
	}
	for _, name := range names {
		if webProperty(receiver, name).Type() != js.TypeFunction {
			return false
		}
	}
	return true
}

func webInvoke(receiver js.Value, name string, args ...any) (js.Value, error) {
	method := webProperty(receiver, name)
	if method.Type() != js.TypeFunction {
		return js.Undefined(), fmt.Errorf("WebGPU %s unavailable", name)
	}
	v, err := webCall(js.Global().Get("Reflect"), "apply", method, receiver, args)
	if err != nil {
		return js.Undefined(), fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

func webRequest(receiver js.Value, name string) (js.Value, error) {
	promise, err := webInvoke(receiver, name)
	if err != nil {
		return js.Undefined(), err
	}
	return webAwaitObject(promise, name)
}

// Promise.prototype.then rejects arbitrary thenables that might never call
// a handler or call it repeatedly after the Go functions have been released.
func webThen(promise js.Value, handlers ...any) (js.Value, error) {
	then := js.Global().Get("Promise").Get("prototype").Get("then")
	return webCall(then, "apply", promise, handlers)
}

func webAwaitObject(promise js.Value, name string) (js.Value, error) {
	result := make(chan js.Value, 1)
	failure := make(chan error, 1)
	resolve := js.FuncOf(func(_ js.Value, args []js.Value) any {
		result <- args[0]
		return nil
	})
	defer resolve.Release()
	reject := js.FuncOf(func(_ js.Value, args []js.Value) any {
		failure <- fmt.Errorf("WebGPU %s: %s", name, webErrorMessage(args, false))
		return nil
	})
	defer reject.Release()

	if _, err := webThen(promise, resolve, reject); err != nil {
		return js.Undefined(), fmt.Errorf("WebGPU %s expected a promise: %w", name, err)
	}
	select {
	case v := <-result:
		if v.Type() != js.TypeObject {
			return js.Undefined(), fmt.Errorf("WebGPU %s returned no object", name)
		}
		return v, nil
	case err := <-failure:
		return js.Undefined(), err
	}
}
