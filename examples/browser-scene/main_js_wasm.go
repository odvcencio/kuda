// Build with GOOS=js GOARCH=wasm go build -o test.wasm ./examples/browser-scene.
// Run on localhost with the Go toolchain's wasm_exec.html and wasm_exec.js.
package main

import (
	"fmt"
	"math"
	"syscall/js"

	"github.com/odvcencio/kuda/scene3d"
	"github.com/odvcencio/kuda/std/gfx3d"
)

const size = 512

func main() {
	doc := js.Global().Get("document")
	status := doc.Call("createElement", "p")
	status.Set("id", "scene-status")
	status.Call("setAttribute", "role", "status")
	canvas := doc.Call("createElement", "canvas")
	canvas.Set("id", "scene")
	canvas.Set("width", size)
	canvas.Set("height", size)
	canvas.Call("setAttribute", "aria-label", "Amber and teal diamonds with a translucent diamond between them")
	doc.Get("body").Call("replaceChildren", canvas, status)
	defer func() {
		if problem := recover(); problem != nil {
			status.Set("textContent", fmt.Sprint("Render failed: ", problem))
		}
	}()
	if err := render(canvas); err != nil {
		status.Set("textContent", "Render failed: "+err.Error())
		return
	}
	status.Set("textContent", "Rendered 3 frames")
}

// One column-major translation matrix followed by a linear RGBA tint.
func tile(x, z, r, g, b float32) []float32 {
	m := gfx3d.IdentityMat4()
	m[12], m[14] = x, z
	return append(m[:], r, g, b, 1)
}

func render(canvas js.Value) error {
	device, context, format, err := gfx3d.AcquireBrowserWGPU(canvas)
	if err != nil {
		return err
	}
	defer nextFrame() // Let the player's loss watcher detach before Go exits.
	defer device.Call("destroy")

	s := scene3d.NewScene()
	s.Camera.LookAt(gfx3d.Vec3f{Z: 2}, gfx3d.Vec3f{}, gfx3d.Vec3f{Y: 1})
	s.Camera.FovY = math.Pi / 2
	vertex := func(x, y float32) scene3d.Vertex {
		return scene3d.Vertex{Pos: [3]float32{x, y, 0}, Normal: [3]float32{0, 0, 1}, UV: [2]float32{.5, .5}}
	}
	diamond := scene3d.Mesh{Vertices: []scene3d.Vertex{
		vertex(0, 1.25), vertex(-.75, 0), vertex(0, -1.25), vertex(.75, 0),
	}}
	white := scene3d.MatteMaterial("white", 1, 1, 1, .5)
	pair, err := s.AddMesh("tiles", -1, gfx3d.IdentityTransform(), diamond, white)
	if err != nil {
		return err
	}
	// Depth puts amber in front of the glass and teal behind it.
	rows := append(tile(-.875, .02, 1, .35, .03), tile(.65, -.02, .03, .9, .77)...)
	if err := s.SetInstances(pair, rows); err != nil {
		return err
	}
	white.PBR.BaseColor.W = .5
	glass, err := s.AddMesh("glass", -1, gfx3d.IdentityTransform(), diamond, white)
	if err != nil {
		return err
	}
	caps := gfx3d.ReplayCapabilities{SurfaceWidth: size, SurfaceHeight: size, SurfaceFormat: format}
	faces := []int{0, 1, 2, 0, 2, 3}
	plan, err := scene3d.BuildBrowserPlanV2WithInstanceCapacity(s, caps,
		map[scene3d.ObjectID][]int{pair: faces, glass: faces}, map[scene3d.ObjectID]int{pair: 2})
	if err != nil {
		return err
	}
	player, err := gfx3d.NewBrowserWGPUPlayer(device, context, format, plan.Manifest, gfx3d.DeviceLimits{})
	if err != nil {
		return err
	}
	defer player.Close()

	for i, epoch := range []uint32{1, 1, 2} {
		nextFrame()
		switch i {
		case 1: // Upload only the second row.
			err = plan.UpdateInstances(pair, 1, tile(.875, -.02, .03, .9, .77))
		case 2: // Rebuild GPU resources from the updated snapshot.
			err = player.Reset(epoch)
		}
		if err != nil {
			return err
		}
		frame, err := plan.Frame(uint64(i+1), epoch)
		if err != nil {
			return err
		}
		if _, err = player.Replay(frame); err != nil {
			return err
		}
	}
	// Copy the last surface before presentation expires it and Close
	// unconfigures the WebGPU canvas.
	image := canvas.Call("cloneNode")
	image.Call("getContext", "2d").Call("drawImage", canvas, 0, 0)
	if err := waitForQueue(device.Get("queue")); err != nil {
		return err
	}
	nextFrame() // Allow uncaptured WebGPU errors to reach the player.
	if err := player.Err(); err != nil {
		return err
	}
	canvas.Call("replaceWith", image)
	return nil
}

func nextFrame() {
	ready := make(chan struct{})
	callback := js.FuncOf(func(js.Value, []js.Value) any { close(ready); return nil })
	defer callback.Release()
	js.Global().Call("requestAnimationFrame", callback)
	<-ready
}

func waitForQueue(queue js.Value) error {
	done := make(chan error, 1)
	ok := js.FuncOf(func(js.Value, []js.Value) any { done <- nil; return nil })
	fail := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- fmt.Errorf("GPU queue: %s", js.Global().Get("String").Invoke(args[0]).String())
		return nil
	})
	defer ok.Release()
	defer fail.Release()
	queue.Call("onSubmittedWorkDone").Call("then", ok, fail)
	return <-done
}
