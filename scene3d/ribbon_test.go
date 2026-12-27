package scene3d

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/odvcencio/kuda/std/gfx3d"
)

func ribbonCamera() Camera {
	c := DefaultCamera(1920.0 / 1080)
	c.LookAt(gfx3d.Vec3f{}, gfx3d.Vec3f{Z: -1}, gfx3d.Vec3f{Y: 1})
	return c
}

func TestRibbonProjection(t *testing.T) {
	for _, c := range []Camera{ribbonCamera(), DefaultCamera(1920.0 / 1080)} {
		vp, _ := c.ViewProjection(1920.0 / 1080)
		project := func(p [3]float32) (float64, float64) {
			row := func(i int) float64 {
				return float64(vp[i]*p[0] + vp[i+4]*p[1] + vp[i+8]*p[2] + vp[i+12])
			}
			return 960 * row(0) / row(3), 540 * row(1) / row(3)
		}
		// The same projected path at two distances. The right end also
		// recedes from the camera, away from the optical axis.
		forward := c.Target.Sub(c.Eye).Normalize()
		right := forward.Cross(c.Up).Normalize()
		up := right.Cross(forward)
		for _, depth := range []float32{2, 32} {
			var points [3]gfx3d.Vec3f
			for i := range points {
				z := depth * (1 + float32(i)/2)
				x := z * (.12 + .17*float32(i))
				y := z * (.21 - .12*float32(i))
				points[i] = c.Eye.Add(gfx3d.Vec3f{
					X: z*forward.X + x*right.X + y*up.X,
					Y: z*forward.Y + x*right.Y + y*up.Y,
					Z: z*forward.Z + x*right.Z + y*up.Z,
				})
			}
			var dst [12]Vertex
			n, err := c.WriteRibbon(dst[:], points[:], 1080, 3.6, .55)
			if err != nil || n != len(dst) {
				t.Fatalf("depth %g: %d vertices, %v", depth, n, err)
			}
			if dst[5] != dst[6] || dst[2] != dst[7] {
				t.Fatal("adjacent quads must share their join")
			}
			for i, pair := range [][2]int{{0, 1}, {6, 7}, {11, 8}} {
				a, b := dst[pair[0]], dst[pair[1]]
				ax, ay := project(a.Pos)
				bx, by := project(b.Pos)
				u := float32(i) / 2
				want := 3.6 + (.55-3.6)*float64(u)
				if got := math.Hypot(ax-bx, ay-by); !(math.Abs(got-want) < .002) {
					t.Fatalf("depth %g, point %d: projected width %g, want %g px", depth, i, got, want)
				}
				if math.Abs((ax-bx)*.17-(ay-by)*.12) > .001 {
					t.Fatalf("point %d: ribbon edge is not perpendicular to the projected path", i)
				}
				if a.UV != [2]float32{u, 0} || b.UV != [2]float32{u, 1} {
					t.Fatalf("wrong fade order at %d: %v %v", i, a.UV, b.UV)
				}
			}
		}
	}
}

func TestRibbonClipAndDegeneracies(t *testing.T) {
	c := ribbonCamera()
	c.Near, c.Far = 1, 5
	a, b := gfx3d.Vec3f{X: -1, Z: -3}, gfx3d.Vec3f{X: 1, Z: -3}
	var dst [18]Vertex
	for _, tc := range []struct {
		name string
		path []gfx3d.Vec3f
		want int
	}{
		{"reversal", []gfx3d.Vec3f{a, b, a}, 12},
		{"duplicate", []gfx3d.Vec3f{a, a, b, b}, 6},
		{"stationary", []gfx3d.Vec3f{a, a, a}, 0},
		{"end-on", []gfx3d.Vec3f{{Z: -2}, {Z: -4}}, 0},
		{"behind-eye", []gfx3d.Vec3f{{Z: 2}, {X: 1, Z: 1}}, 0},
		{"single", []gfx3d.Vec3f{a}, 0},
		{"empty", nil, 0},
	} {
		n, err := c.WriteRibbon(dst[:], tc.path, 1080, 4, 1)
		if err != nil || n != tc.want {
			t.Fatalf("%s: %d vertices, %v", tc.name, n, err)
		}
		for i, v := range dst {
			if i >= n && v != (Vertex{}) || !(math.Abs(float64(v.Pos[1])) < .01) {
				t.Fatalf("%s: stale or unbounded vertex %d: %+v", tc.name, i, v)
			}
		}
	}
	path := []gfx3d.Vec3f{{X: -.5, Z: 1}, {X: 1, Z: -7}}
	n, err := c.WriteRibbon(dst[:], path, 1080, 4, 0)
	if err != nil || n != 6 || dst[0].Pos[2] != -1 || dst[5].Pos[2] != -5 || dst[0].UV[0] != .25 || dst[5].UV[0] != .75 {
		t.Fatalf("clipping must retain progress across both planes: %v, %+v", err, dst[:6])
	}
	// A right-angle bend shares one diagonal edge and tapers to a point.
	bend := []gfx3d.Vec3f{a, {Z: -3}, {Y: 1, Z: -3}}
	n, err = c.WriteRibbon(dst[:], bend, 1080, 4, 0)
	x, y := dst[6].Pos[0], dst[6].Pos[1]
	if err != nil || n != 12 || dst[5] != dst[6] || dst[2] != dst[7] || x >= 0 || x != -y || dst[8].Pos != dst[11].Pos {
		t.Fatalf("invalid join or taper at right angle: %v, %+v", err, dst[:12])
	}
}

func TestRibbonObliqueStationary(t *testing.T) {
	// A portrait view moved four units off the overhead axis.
	c := DefaultCamera(.5)
	h := float32(130.2 / (2 * math.Tan(float64(c.FovY)/2)))
	c.LookAt(gfx3d.Vec3f{X: 4, Y: h + .002, Z: -50}, gfx3d.Vec3f{Y: .002, Z: -50}, gfx3d.Vec3f{Z: -1})
	c.Near, c.Far = h/4, h*2
	a := gfx3d.Vec3f{X: 12, Y: 5, Z: -40}
	b := a
	b.X = math.Nextafter32(b.X, 0)
	var dst [18]Vertex
	check := func(name string, want int, path ...gfx3d.Vec3f) {
		t.Helper()
		n, err := c.WriteRibbon(dst[:], path, 1536, 3.6, .55)
		if err != nil || n != want {
			t.Fatalf("%s: %d vertices, want %d, %v", name, n, want, err)
		}
		for i, v := range dst[n:] {
			if v != (Vertex{}) {
				t.Fatalf("%s: stale vertex %d", name, n+i)
			}
		}
	}
	check("one step", 6, a, b)
	check("stationary", 0, a, a)
	check("repeated corner", 12, b, a, a, gfx3d.Vec3f{X: 12, Y: 5, Z: -41})
	if dst[5].UV[0] != 1.0/3 || dst[6].UV[0] != 2.0/3 || dst[5].Pos == dst[6].Pos {
		t.Fatal("a skipped segment must keep separate ends and the original fade position")
	}
	// Distinct endpoints can be on exactly the same viewing ray.
	c.LookAt(gfx3d.Vec3f{}, gfx3d.Vec3f{X: 1, Y: -2, Z: -3}, gfx3d.Vec3f{Y: 1})
	a, b = gfx3d.Vec3f{X: 12, Y: -5, Z: -64}, gfx3d.Vec3f{X: 24, Y: -10, Z: -128}
	check("same ray", 0, a, b)
	b.X = math.Nextafter32(b.X, 0)
	check("adjacent ray", 6, a, b)
	c = ribbonCamera()
	check("tiny step", 6, gfx3d.Vec3f{Z: -2}, gfx3d.Vec3f{X: math.SmallestNonzeroFloat32, Z: -2})
}

func TestRibbonRotatedRightAngle(t *testing.T) {
	c := ribbonCamera()
	for _, sign := range []float32{-1, 1} {
		p := []gfx3d.Vec3f{{X: -3, Y: -4, Z: -10}, {Z: -10}, {X: 4 * sign, Y: -3 * sign, Z: -10}}
		var dst [12]Vertex
		for _, wantJoin := range []bool{true, false} {
			n, err := c.WriteRibbon(dst[:], p, 1080, 4, 4)
			joined := dst[5] == dst[6] && dst[2] == dst[7]
			if err != nil || n != 12 || joined != wantJoin {
				t.Fatalf("turn to %v: %d vertices, joined=%v, want %v, %v", p[2], n, joined, wantJoin, err)
			}
			// One representable step past the right angle requires butt ends.
			p[2].Y = math.Nextafter32(p[2].Y, -4)
		}
	}
}

func TestRibbonUnequalRightAngles(t *testing.T) {
	c := ribbonCamera()
	var dst [12]Vertex
	for _, sign := range []float32{-1, 1} {
		p := []gfx3d.Vec3f{{X: -1, Y: -3, Z: -10}, {Z: -10}, {X: 21 * sign, Y: -7 * sign, Z: -10}}
		for _, turn := range []int{0, -1, 1} {
			p[2].Y = -7 * sign
			if turn != 0 {
				p[2].Y = math.Nextafter32(p[2].Y, float32(turn)*math.MaxFloat32)
			}
			n, err := c.WriteRibbon(dst[:], p, 1080, 4, 4)
			joined := dst[5] == dst[6] && dst[2] == dst[7]
			if err != nil || n != 12 || joined != (turn >= 0) {
				t.Fatalf("turn to %v: %d vertices, joined=%v, %v", p[2], n, joined, err)
			}
		}
	}
}

func TestRibbonInvalidInput(t *testing.T) {
	c := ribbonCamera()
	path := []gfx3d.Vec3f{{Z: -3}, {X: 1, Z: -3}}
	dst := make([]Vertex, 6)
	dst[0].Pos[1] = 2
	before := slices.Clone(dst)
	bad := c
	bad.Up = bad.Target
	near := c
	near.Near = 0
	fov := c
	fov.FovY = float32(math.Pi)
	nan := float32(math.NaN())
	for _, tc := range []struct {
		camera Camera
		out    []Vertex
		points []gfx3d.Vec3f
		height uint32
		width  float32
	}{
		{bad, dst, path, 1080, 1},
		{near, dst, path, 1080, 1},
		{fov, dst, path, 1080, 1},
		{c, dst[:5], path, 1080, 1},
		{c, dst, append(path, path[0]), 1080, 1},
		{c, dst, path, 0, 1},
		{c, dst, path, 1080, -1},
		{c, dst, path, 1080, nan},
		{c, dst, []gfx3d.Vec3f{path[0], {X: nan}}, 1080, 1},
	} {
		if _, err := tc.camera.WriteRibbon(tc.out, tc.points, tc.height, tc.width, 0); err == nil || !slices.Equal(dst, before) {
			t.Fatal("invalid ribbon input accepted or changed the destination")
		}
	}
}

// Shrinking the path preserves the first edge and updates only a suffix.
type ribbonDevice struct {
	*mipDevice
	offset uint32
}

func (d *ribbonDevice) Queue() gfx3d.ReplayQueue { return d }
func (d *ribbonDevice) WriteBuffer(_ gfx3d.ReplayResource, offset uint32, data []byte) error {
	if offset%32 != 0 || len(data)%32 != 0 {
		d.t.Fatal("misaligned ribbon upload")
	}
	d.offset = offset
	return nil
}

func TestRibbonVertexReplay(t *testing.T) {
	const capacity = 96
	s := NewScene()
	s.Camera = ribbonCamera()
	dst := make([]Vertex, 6*(capacity-1))
	mat := MatteMaterial("trail", 1, 1, 1, 1)
	mat.PBR.BaseColor.W = .48
	id, err := s.AddMesh("trail", -1, gfx3d.IdentityTransform(), Mesh{Vertices: dst}, mat)
	if err != nil {
		t.Fatal(err)
	}
	ramp := &RGBA8Texture{Width: 2, Height: 1, Pixels: []byte{255, 255, 255, 255, 255, 255, 255, 0}}
	caps := gfx3d.ReplayCapabilities{SurfaceWidth: 1920, SurfaceHeight: 1080, SurfaceFormat: gfx3d.GpuFormatBGRA8}
	p, err := BuildBrowserPlanV2WithOptions(s, caps, BrowserPlanOptionsV2{BaseColorTextures: map[ObjectID]*RGBA8Texture{id: ramp}})
	if err != nil {
		t.Fatal(err)
	}
	d := &ribbonDevice{mipDevice: &mipDevice{indexedDevice: &indexedDevice{t: t}}}
	player := gfx3d.NewWGPUPlayer(d, d, p.Manifest, gfx3d.DefaultDeviceLimits(), caps)
	defer player.Close()
	replay := func(frameID uint64) uint64 {
		t.Helper()
		frame, err := p.Frame(frameID, 1)
		if err != nil {
			t.Fatal(err)
		}
		r, err := player.Replay(frame)
		if err != nil || r.Draws != 1 || len(d.uploads) != 1 || d.draws[len(d.draws)-1] != "draw 570" {
			t.Fatalf("frame %d: %+v, %v", frameID, r, err)
		}
		return r.UploadedBytes
	}
	replay(1)
	var points [capacity]gfx3d.Vec3f
	for i := range points {
		points[i] = gfx3d.Vec3f{X: float32(i)/48 - 1, Y: .25, Z: -4}
	}
	write := func(path []gfx3d.Vec3f) {
		n, err := p.Camera.WriteRibbon(dst, path, caps.SurfaceHeight, 3.6, .55)
		if err != nil || n != max(0, len(path)-1)*6 {
			t.Fatalf("wrote %d vertices: %v", n, err)
		}
		if err := p.UpdateVertices(id, 0, dst); err != nil {
			t.Fatal(err)
		}
	}
	write(points[:])
	if got := replay(2); got != uint64(32*len(dst)) {
		t.Fatalf("full ribbon uploaded %d bytes", got)
	}
	// The first and last vertices sample opposite ends of the ramp.
	u := func(i int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(p.vertices[i*32+24:]))
	}
	if u(0) != 0 || u(len(dst)-1) != 1 || d.uploads[0].data != string(ramp.Pixels) ||
		binary.LittleEndian.Uint32(p.materials[12:]) != math.Float32bits(.48) || binary.LittleEndian.Uint32(p.uniforms[120:]) != math.Float32bits(1) {
		t.Fatal("head-to-tail alpha ramp or material opacity changed")
	}
	write(points[:])
	if replay(3) != 0 {
		t.Fatal("identical path triggered a new upload")
	}
	if got := testing.AllocsPerRun(100, func() {
		points[capacity-1].X += .001
		write(points[:])
	}); got != 0 {
		t.Fatalf("moving ribbon update allocated %g objects", got)
	}
	write(points[:2])
	if got := replay(4); d.offset != 2*32 || got != uint64(32*(len(dst)-2)) {
		t.Fatalf("shortening the path wrote %d bytes at byte %d", got, d.offset)
	}
	write(nil)
	if got := replay(5); got != 6*32 {
		t.Fatalf("clearing one remaining quad uploaded %d bytes", got)
	}
	for _, b := range p.vertices {
		if b != 0 {
			t.Fatal("stale vertices after clearing the path")
		}
	}
}

func BenchmarkWriteRibbon96(b *testing.B) {
	c := ribbonCamera()
	var points [96]gfx3d.Vec3f
	var dst [6 * (len(points) - 1)]Vertex
	for i := range points {
		points[i] = gfx3d.Vec3f{X: float32(i)/48 - 1, Y: .25, Z: -4 - float32(i)/64}
	}
	b.ReportAllocs()
	for b.Loop() {
		points[0].Y = -points[0].Y
		if _, err := c.WriteRibbon(dst[:], points[:], 1080, 3.6, .55); err != nil {
			b.Fatal(err)
		}
	}
}

// At a shared corner the diagonal must span the requested width when
// projected onto each adjacent segment normal. A unit bisector pinches
// both segments by cos(angle/2).
func TestRibbonCornerWidth(t *testing.T) {
	c := ribbonCamera()
	const height = 1080
	scale := height / (2 * math.Tan(float64(c.FovY)/2))
	for _, turn := range []float64{-90, -60, -30, 0, 30, 60, 90} {
		angle := turn * math.Pi / 180
		sine, cosine := math.Sincos(angle)
		for _, depth := range []float32{2, 16, 64} {
			points := []gfx3d.Vec3f{
				{X: -depth / 2, Z: -depth / 2},
				{Z: -depth},
				{X: float32(cosine) * depth, Y: float32(sine) * depth, Z: -depth * 1.25},
			}
			var dst [12]Vertex
			n, err := c.WriteRibbon(dst[:], points, height, 32, 16)
			if n != 12 || err != nil {
				t.Fatalf("turn %g: %d vertices, %v", turn, n, err)
			}
			a, b := dst[6].Pos, dst[7].Pos
			dx := scale * float64(a[0]-b[0]) / float64(depth)
			dy := scale * float64(a[1]-b[1]) / float64(depth)
			if math.Abs(dy-24) > 0.001 || math.Abs(cosine*dy-sine*dx-24) > 0.001 || math.Hypot(dx, dy) > 24*math.Sqrt2+.001 {
				t.Fatalf("turn %g, depth %g: projected join %.5f, %.5f", turn, depth, dx, dy)
			}
			if dst[5] != dst[6] || dst[2] != dst[7] || dst[4] != dst[7] {
				t.Fatal("disconnected corner")
			}
		}
	}
}
