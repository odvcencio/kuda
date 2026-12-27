package main

import (
	"fmt"
	"syscall/js"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// Build with GOOS=js GOARCH=wasm go test -c -o test.wasm ./examples/browser-scene.
// Load with wasm_exec.html. The last picture is the ordinary example.
func TestCanvasTransfer(t *testing.T) {
	doc := js.Global().Get("document")
	if doc.IsUndefined() {
		t.Skip("requires a browser with WebGPU")
	}
	canvas, status := newCanvas()
	fail := func(format string, args ...any) {
		t.Helper()
		message := fmt.Sprintf(format, args...)
		status.Set("textContent", "Render failed: "+message)
		t.Fatal(message)
	}
	device, surface, native, err := gfx3d.AcquireBrowserWGPU(canvas)
	if err != nil {
		fail("%v", err)
	}
	defer nextFrame()
	defer device.Call("destroy")
	srgb := uint32(gfx3d.GpuFormatBGRA8SRGB)
	if native == gfx3d.GpuFormatRGBA8 {
		srgb = gfx3d.GpuFormatRGBA8SRGB
	}

	// Transfer the final linear result, including straight-alpha blending.
	// For glass over teal, encoding before blending would yield red ~118.
	for pass, format := range []uint32{srgb, native} {
		if err := draw(canvas, device, surface, format); err != nil {
			fail("surface %d: %v", format, err)
		}
		image := doc.Call("getElementById", "scene")
		row := image.Call("getContext", "2d").Call("getImageData", 0, size/2, size, 1).Get("data")
		for _, sample := range []struct {
			x   int
			rgb [2][3]int // sRGB view, default unorm view
		}{
			{20, [2][3]int{{63, 75, 93}, {13, 18, 28}}},       // slate clear
			{144, [2][3]int{{212, 149, 23}, {169, 77, 2}}},    // amber
			{256, [2][3]int{{161, 163, 167}, {91, 93, 98}}},   // glass on slate
			{310, [2][3]int{{156, 210, 206}, {85, 164, 157}}}, // glass on teal
			{380, [2][3]int{{23, 208, 200}, {2, 160, 147}}},   // teal
		} {
			for i, want := range sample.rgb[pass] {
				got := row.Index(4*sample.x + i).Int()
				if got < want-3 || got > want+3 {
					fail("surface %d x=%d channel %d: got %d, want %d ±3", format, sample.x, i, got, want)
				}
			}
		}
		if pass == 0 {
			image.Call("replaceWith", canvas)
		}
	}
	status.Set("textContent", "Rendered 3 frames")
}
