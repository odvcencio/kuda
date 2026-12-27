package scene3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// BrowserFresnelV2 modulates a material's base color and opacity according
// to the viewing angle. Face and Rim are straight linear RGBA factors in
// [0,1]. Power controls the falloff toward the rim and must be positive.
// Glint adds linear RGB and an opacity boost at the specular highlight.
// For a nonzero Glint, set a positive GlintPower and a world-space
// LightDirection pointing toward the light. Its length does not matter.
type BrowserFresnelV2 struct {
	Face, Rim      gfx3d.Vec4f
	Power          float32
	Glint          gfx3d.Vec4f
	GlintPower     float32
	LightDirection gfx3d.Vec3f
}

func finiteFresnel(v float32) bool { return math.Float32bits(v)&0x7f800000 != 0x7f800000 }

func (f BrowserFresnelV2) write(dst []byte) error {
	for _, c := range [2]gfx3d.Vec4f{f.Face, f.Rim} {
		for _, x := range [4]float32{c.X, c.Y, c.Z, c.W} {
			if !(x >= 0 && x <= 1) {
				return fmt.Errorf("face and rim require RGBA in [0,1]")
			}
		}
	}
	if !finiteFresnel(f.Power) || f.Power <= 0 || !finiteFresnel(f.GlintPower) || f.GlintPower < 0 {
		return fmt.Errorf("invalid Fresnel or glint power")
	}
	g := f.Glint
	if g.W > 1 {
		return fmt.Errorf("glint opacity boost exceeds one")
	}
	for _, x := range [4]float32{g.X, g.Y, g.Z, g.W} {
		if !finiteFresnel(x) || x < 0 {
			return fmt.Errorf("invalid glint RGBA")
		}
	}
	d := f.LightDirection
	if !finiteFresnel(d.X) || !finiteFresnel(d.Y) || !finiteFresnel(d.Z) {
		return fmt.Errorf("non-finite light direction")
	}
	var light gfx3d.Vec4f
	if g != (gfx3d.Vec4f{}) {
		x, y, z := float64(d.X), float64(d.Y), float64(d.Z)
		n := math.Sqrt(x*x + y*y + z*z)
		if n == 0 || f.GlintPower == 0 {
			return fmt.Errorf("glint requires a light direction and positive power")
		}
		light = gfx3d.Vec4f{X: float32(x / n), Y: float32(y / n), Z: float32(z / n), W: f.GlintPower}
	}
	// Keep the canonical 64-byte PBR block at the front of the row.
	for _, c := range [5]gfx3d.Vec4f{f.Face, f.Rim, g, light, {X: f.Power}} {
		for _, x := range [4]float32{c.X, c.Y, c.Z, c.W} {
			binary.LittleEndian.PutUint32(dst, math.Float32bits(x))
			dst = dst[4:]
		}
	}
	return nil
}

func (p *BrowserPlanV2) snapshotFresnel(src map[ObjectID]BrowserFresnelV2) error {
	if len(src) > len(p.ranges) {
		return fmt.Errorf("scene3d: more Fresnel layers than objects")
	}
	p.fresnel = make(map[ObjectID]BrowserFresnelV2, len(src))
	for id, f := range src {
		if id < 0 || int(id) >= len(p.ranges) {
			return fmt.Errorf("scene3d: Fresnel supplied for unknown object %d", id)
		}
		if err := f.write(p.materials[int(id)*uniformStrideV2+64:]); err != nil {
			return fmt.Errorf("scene3d: object %d: %w", id, err)
		}
		p.fresnel[id] = f
	}
	return nil
}

// SetFresnel replaces an existing object's angle-dependent material
// factors. Overlay membership and the underlying PBR material stay fixed.
func (p *BrowserPlanV2) SetFresnel(id ObjectID, f BrowserFresnelV2) error {
	if p == nil {
		return fmt.Errorf("scene3d: uninitialized browser plan")
	}
	prev, ok := p.fresnel[id]
	if !ok {
		return fmt.Errorf("scene3d: object %d has no Fresnel layer", id)
	}
	if prev == f {
		return nil
	}
	at := int(id) * uniformStrideV2
	if err := f.write(p.materials[at+64:]); err != nil {
		return fmt.Errorf("scene3d: object %d: %w", id, err)
	}
	p.fresnel[id] = f
	// Coalesce changes into one write, like other material updates.
	if p.fresnelEnd == 0 || at+64 < p.fresnelStart {
		p.fresnelStart = at + 64
	}
	p.fresnelEnd = max(p.fresnelEnd, at+int(p.materialSize))
	return nil
}

// Supply world space separately from the existing VP * model matrix.
// Skinning and instancing are applied in the vertex shader before world.
func putFresnelFrame(dst []byte, world gfx3d.Mat4f, eye gfx3d.Vec3f) error {
	for _, x := range world {
		if !finiteFresnel(x) {
			return fmt.Errorf("scene3d: non-finite world matrix")
		}
		binary.LittleEndian.PutUint32(dst, math.Float32bits(x))
		dst = dst[4:]
	}
	for _, x := range [4]float32{eye.X, eye.Y, eye.Z, 1} {
		if !finiteFresnel(x) {
			return fmt.Errorf("scene3d: non-finite camera eye")
		}
		binary.LittleEndian.PutUint32(dst, math.Float32bits(x))
		dst = dst[4:]
	}
	return nil
}
