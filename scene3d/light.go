package scene3d

import "github.com/odvcencio/kuda/std/gfx3d"

// LightKind classifies scene light sources.
type LightKind uint8

const (
	LightDirectional LightKind = iota + 1
	LightHemisphere
	LightPoint
)

// Light describes a retained scene light source.
type Light struct {
	Name      string
	Kind      LightKind
	Direction gfx3d.Vec3f // normalized for directional/hemisphere
	Position  gfx3d.Vec3f // world position for point lights
	Color     gfx3d.Vec3f // linear RGB
	Intensity float32
}

// DirectionalLight constructs a directional key/fill light.
func DirectionalLight(name string, dir, color gfx3d.Vec3f, intensity float32) Light {
	return Light{
		Name:      name,
		Kind:      LightDirectional,
		Direction: dir.Normalize(),
		Color:     color,
		Intensity: intensity,
	}
}

// HemisphereLight constructs a sky/ground hemisphere ambient light.
func HemisphereLight(name string, color gfx3d.Vec3f, intensity float32) Light {
	return Light{
		Name:      name,
		Kind:      LightHemisphere,
		Direction: gfx3d.Vec3f{X: 0, Y: 1, Z: 0},
		Color:     color,
		Intensity: intensity,
	}
}
