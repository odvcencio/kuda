//go:build darwin

package scene3d

import "fmt"

// MetalAvailable reports whether Apple Metal execution is wired on this host.
func MetalAvailable() bool {
	return false
}

func renderMetalOffscreen(s *Scene, _, _ int) (*RenderFrame, error) {
	plan, err := BuildMetalPlan(s)
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w (MSL plan ready: hash=%s, %d draws)", ErrMetalUnavailable, plan.ShaderHash[:12], plan.DrawCalls)
}
