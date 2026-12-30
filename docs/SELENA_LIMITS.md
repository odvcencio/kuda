# Evaluate and dice a quad cage

A quad cage is a coarse mesh of four-sided faces. Its limit surface is the
smooth surface that repeated Catmull–Clark subdivision comes closer to.
Use `std.selena.LimitSurface` to sample that surface at a
specific face and local coordinates. A regular region goes directly to
a [bicubic Catmull–Clark patch](SELENA_PATCHES.md). Around an irregular
corner or a crease, Kuda refines only the child containing the sample
and its neighboring controls.

## Start with eight controls

This cube has three edges at each vertex. The four creases around the
top soften after two full refinement steps and one partial step.

```kd
pkg sample

import std.selena as geometry

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    let box = [
        geometry.Vec3.{ x: -1, y: -1, z: -1 }, geometry.Vec3.{ x: 1, y: -1, z: -1 },
        geometry.Vec3.{ x: 1, y: 1, z: -1 }, geometry.Vec3.{ x: -1, y: 1, z: -1 },
        geometry.Vec3.{ x: -1, y: -1, z: 1 }, geometry.Vec3.{ x: 1, y: -1, z: 1 },
        geometry.Vec3.{ x: 1, y: 1, z: 1 }, geometry.Vec3.{ x: -1, y: 1, z: 1 },
    ]
    let faces = [4u32,5,6,7, 0,3,2,1, 0,1,5,4, 1,2,6,5, 2,3,7,6, 3,0,4,7]
    var tags: [4]geometry.LimitCrease
    for i in 0..4 {
        tags[i] = geometry.LimitCrease.{ a: faces[i], b: faces[(i+1)%4], sharpness: 2.25 }
    }
    var corners: [24]geometry.LimitCorner
    var first: [8]u32
    var table: [16]u32
    var s = geometry.LimitSurface.{
        points: box[..], quads: faces[..], corners: corners[..], first: first[..],
    }
    guard s.Build(tags[..], table[..]) else {
        eprintln("{}", s.problem)
        return 1
    }
    let p = s.Evaluate(0, 0.25, 0.75)
    guard p.regular else { return 1; }
    println("Point ({}, {}, {})", p.position.x, p.position.y, p.position.z)
    return 0
}
```

```text
Point (-0.430556, 0.430556, 1.000000)
```

Each consecutive group of four indices defines a face. Its corner
coordinates are (0, 0), (1, 0), (1, 1), (0, 1), in that order.
Adjacent faces must traverse a shared edge in opposite directions.

1. Allocate one `LimitCorner` per index and one `first` entry per control.
2. Supply a temporary `u32` table with four slots per three distinct
   edges, rounded up. For a closed manifold, three slots per face
   suffice. Six per face cover disconnected quads.
3. Call `Build`. You can release the temporary table afterward. Keep
   all other buffers alive, distinct and unchanged while sampling.
4. For animation, update the positions in place or rebind `points` to
   an equally sized array. Reuse the topology and prepare the face again
   for each pose. Rebuild after changing any indices or sharpness values.

`Build` rejects invalid indices, repeated vertices in a quad, isolated
controls, disconnected fans, repeated directed edges and more than
two incident faces per edge. A fan is the group of faces around one
vertex. Valence is the number of edges incident to a vertex. The current
maximum is 32.

## Choose how creases soften

A `LimitCrease` names an existing unordered edge by its two vertex
indices. Supply each tag at most once with a finite sharpness in [0, 10].
Zero is smooth. Ten remains sharp. At each step a positive value below
ten decreases by one, stopping at zero. A remaining value of 0.25
blends 25% of the sharp edge midpoint with 75% of the smooth mask.

At a vertex, the second strongest incident edge controls the transition
from smooth to crease. The third strongest controls the transition
from crease to a pinned corner. Each step clamps both weights to one.
An open boundary acts as a sharp curve with single-face corners pinned.
Use a shared index at a crease to keep the surface connected.

These choices follow the regular patch and uniform sharpness concepts
in [OpenSubdiv's surface guide](https://opensubdiv.org/docs/subdivision_surfaces.html).
Kuda uses its own local evaluation code. The supported inputs are
manifold quads. Kuda does not support mixed polygon faces, holes tagged
inside the cage, Chaikin sharpness or independent face-varying attribute
rules.

## Sample an animated face

```kd
var face: geometry.LimitFace
guard s.Prepare(0, &mut face) else { return false; }
let p = face.Sample(0.37, 0.41)
```

`Prepare` copies the four adjacent vertex fans. Call `Sample` repeatedly
on the same prepared face to avoid gathering them again. Its result
uses the [PatchSample fields](SELENA_PATCHES.md#the-calls),
including derivatives in the original face coordinates.

- Check `p.valid` before using the position and `p.regular` before
  using derivatives. Local descent stops after 52 bisections and
  reports an invalid result if it cannot isolate a patch.
- An extraordinary vertex has a valence other than four. Exactly at such a
  vertex the UV derivatives can vanish or
  diverge. Kuda returns the limit position with `regular = false`.
  A smooth fan can still supply a normal from its characteristic
  tangent plane. Check for a zero normal before using it.
- At the endpoint of a single permanently sharp edge, the local
  subdivision iterates until the remaining fan fits within
  4 × 10⁻¹⁵ of the initial fan's coordinate radius. It fails after
  160 iterations if the bound is still unmet.

## Generate triangles across chart boundaries

Use the [MicroMesh buffers and error controls](SELENA_MICROPOLYGONS.md).
Supply `roots` for one source quad ID per output triangle, plus an
`owners` array with one `u32` per `MicroEdge` slot.

```kd
let options = geometry.MicroOptions.{ levels: 10, error: 0.002, maxEdge: 0.1 }
guard s.Dice(&mut m, options, owners[..]) else { return false; }
let uv = s.Coordinate(&m, 0, 2)
guard uv.valid else { return false; }
let corner = s.Evaluate(uv.face, uv.u, uv.v)
```

`Coordinate` recovers the local coordinates of the specified triangle
corner. At a sharp crease, use those coordinates to evaluate a
different normal for each side. `MicroMesh.Normals` averages the adjacent
facets at a shared index and therefore softens the shading there.

To supply a custom displacement, use a `LimitDicer` instead.

```kd
var d = geometry.LimitDicer.{ owners: owners[..] }
guard d.Seed(&s, &mut m, options) else { return false; }
while !m.done {
    var point = d.sample.position
    point.z += 0.03 * point.x * point.y
    guard d.Submit(&s, &mut m, point) else { return false; }
}
```

The lower incident face ID supplies the shared sample. Use a continuous
field across sharp edges to avoid a visible jump in relief. Callers
can use `d.chart` to select face-specific data and `d.sample` for
limit position, derivatives and normal. The same mesh index remains
shared even when the neighboring UV directions differ.

To save the surface, [export a textured GLB](SELENA_GLB.md) or write
a binary PLY with the original shared indices.

Run `kuda test stdlib/selena/geometry` to check seams, crease endpoints
and the [comparison with uniform refinement](../stdlib/selena/geometry/limit_refine_test.kd).
