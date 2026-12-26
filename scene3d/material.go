package scene3d

import "github.com/odvcencio/kuda/std/gfx3d"

// Material wraps std/gfx3d's std140/std430/Metal-exact 64-byte MaterialPBR record.
type Material struct {
	Name string
	PBR  gfx3d.MaterialPBR
}

// MatteMaterial creates a non-metallic PBR material.
func MatteMaterial(name string, r, g, b, roughness float32) Material {
	return Material{
		Name: name,
		PBR: gfx3d.MaterialPBR{
			BaseColor:          gfx3d.Vec4f{X: r, Y: g, Z: b, W: 1},
			Roughness:          roughness,
			Metalness:          0.0,
			IOR:                1.5,
			ClearcoatRoughness: 0.25,
		},
	}
}

// MetallicMaterial creates a conductor PBR material with optional clearcoat.
func MetallicMaterial(name string, r, g, b, roughness, metalness, clearcoat float32) Material {
	return Material{
		Name: name,
		PBR: gfx3d.MaterialPBR{
			BaseColor:          gfx3d.Vec4f{X: r, Y: g, Z: b, W: 1},
			Roughness:          roughness,
			Metalness:          metalness,
			IOR:                1.5,
			Clearcoat:          clearcoat,
			ClearcoatRoughness: 0.12,
		},
	}
}

// EmissiveMaterial creates a glowing PBR accent material.
func EmissiveMaterial(name string, r, g, b, strength float32) Material {
	return Material{
		Name: name,
		PBR: gfx3d.MaterialPBR{
			BaseColor:          gfx3d.Vec4f{X: r * 0.4, Y: g * 0.4, Z: b * 0.4, W: 1},
			Roughness:          0.35,
			Metalness:          0.1,
			IOR:                1.5,
			Emissive:           gfx3d.Vec4f{X: r, Y: g, Z: b, W: strength},
			ClearcoatRoughness: 0.2,
		},
	}
}
