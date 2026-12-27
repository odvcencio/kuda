package scene3d

import (
	"math"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func TestWorldNormalMatrixColumns(t *testing.T) {
	for _, sx := range []float32{2, -2} {
		// A quarter turn about Z after scaling. The local normal (1,1,1)
		// must still be perpendicular to transformed tangent (1,-1,0).
		world := gfx3d.Transform{
			Rotation:    gfx3d.Quat{Z: 1, W: 1},
			Scale:       gfx3d.Vec3f{X: sx, Y: 3, Z: .5},
			Translation: gfx3d.Vec3f{X: 17, Y: -1, Z: 32},
		}.ToMat4()
		m := normalMat3Padded(world)
		// WGSL mat3x3<f32> has three columns at offsets 0,16,32.
		n := gfx3d.Vec3f{X: m[0] + m[4] + m[8], Y: m[1] + m[5] + m[9], Z: m[2] + m[6] + m[10]}
		tangent := gfx3d.Vec3f{X: world[0] - world[4], Y: world[1] - world[5], Z: world[2] - world[6]}
		if math.Abs(float64(n.Dot(tangent))) > 1e-5 || math.Abs(float64(n.X)+1.0/3) > 1e-5 || math.Abs(float64(n.Y-1/sx)) > 1e-5 || math.Abs(float64(n.Z)-2) > 1e-5 {
			t.Errorf("scale x=%g: transformed normal %+v, tangent %+v, dot %g", sx, n, tangent, n.Dot(tangent))
		}
	}
	// Singular transforms have no inverse. Keep the linear part as the
	// fallback and discard translation and padding.
	flat := gfx3d.Mat4f{0, 2, 0, 0, -3, 0, 0, 0, 0, 0, 0, 0, 4, 5, 6, 1}
	if got := normalMat3Padded(flat); got != [12]float32{0, 2, 0, 0, -3, 0, 0, 0} {
		t.Fatalf("singular fallback = %v", got)
	}
}
