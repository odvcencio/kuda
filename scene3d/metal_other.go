//go:build !darwin

package scene3d

// MetalAvailable reports whether Apple Metal execution is available on this OS.
func MetalAvailable() bool {
	return false
}

func renderMetalOffscreen(_ *Scene, _, _ int) (*RenderFrame, error) {
	return nil, ErrMetalUnavailable
}
