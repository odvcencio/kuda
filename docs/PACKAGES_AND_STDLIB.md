# Kuda packages and embedded modules

Use `import std.math` for core scalar math and `import x.slides` for presentation timing. Kuda embeds both libraries in the compiler, so you can use them offline without adding dependencies to `kuda.toml`.

Outside a project, `kuda build file.kd` and `kuda run file.kd` link the
`std.*` and `x.*` functions the file uses. A standalone build ignores sibling
files. To include local packages and their dependencies, build a directory
or a file inside a project with a `kuda.toml` manifest.

Project builds normally skip `*_test.kd`. Give `kuda check`, `kuda build` or
`kuda run` an explicit test filename to include that file and the ordinary
package sources. Other test files stay out. For an explicit test program
with `func main()`, `kuda build --target=wasm32` exposes `main` and includes
only its reachable code after checking the package permissions.

---

## 1. Project Layout & `kuda.toml` Manifest (`pkg/manifest.go`)

```text
my_service/
├── kuda.toml
├── .gitignore          # ignores .kuda/
├── main.kd
├── math.kd
└── .kuda/
    └── cache/          # content-addressed GOB IR cache
```

```toml
[package]
name = "workspace_demo"
version = "0.1.0"
edition = "2026"

[dependencies]
# helper = { path = "../helper" }

[capabilities]
# Default Plan 9 namespace allowlist enforced with KD4202
allow = ["/fs/workspace:ro", "/clock:ro"]

[targets]
enabled = ["bin", "gopkg", "wasm32", "js"]
```

- **Capability Allowlist Enforcement (`KD4202`)**: When `EnforceCapabilities` is enabled, `pkg.ValidateCapabilities` verifies every function's `uses` row is subsumed by `[capabilities]` in `kuda.toml`.
- The [package resolver](../pkg/resolver.go) loads the `.kd` files in each package directory. It resolves embedded modules, local path dependencies, and subpackages, checks for import cycles (`KD5001`), and merges exported symbols into one checked `ir.Module`.
- **Content-Addressed Build Cache (`pkg/cache.go`)**: `.kuda/cache/` keys lossless `encoding/gob`-serialized `ir.Module` artifacts by the SHA-256 of `(sorted source hashes, manifest hash, target, compiler version)`. On `TestMultiFileProjectStdlibDepsCacheAndC23Run`, warm rebuilds drop from **`45.05 ms` -> `8.89 ms` (`5.07x` speedup)**, and any 1-byte source edit invalidates cleanly.

---

## 2. Where modules live

| Directory | Use | Modules or packages |
|---|---|---|
| `stdlib/*.kd` | 16 core modules imported as `std.*` | `collections`, `core`, `crypto`, `decimal`, `json`, `math`, `math3d`, `path`, `plan9`, `pqc`, `sci`, `sort`, `task`, `text`, `time`, `wire` |
| `x/*.kd` | 7 application and incubator modules imported as `x.*` | `media`, `netplay`, `scene3d`, `slides`, `textlayout`, `turboquant`, `web` |
| `std/*` | Go libraries for the host, GPU, and compiler runtime | `std/decimal`, `std/gfx3d`, `std/netplay`, `std/sci`, `std/task`, `std/turboquant`, `std/web` |

Kuda imports use the final segment as the local name. For example, [`examples/fsm_tx.kd`](../examples/fsm_tx.kd) imports `x.turboquant` and calls `turboquant.FwhtInplaceF32`. Go code can still import `github.com/odvcencio/kuda/std/turboquant`. Kuda has retired the Go package `std/media`. Kuda media helpers live in `x.media`.

Run `kuda doctor` to list both embedded libraries. The Go packages [`stdlib`](../stdlib/stdlib.go) and [`x`](../x/x.go) each expose `Modules()`, `Source(name)`, and `FS()`. For example, `x.Source` accepts `"slides"`, `"x.slides"`, and `"slides.kd"`.

### Build a list, look up names and format a line

Give each collection a buffer. This program looks up two notes, keeps
their order and formats `61,67` in a reusable byte array.

```kuda
pkg notes

import std.collections as c
import std.text

func main() -> i32 {
    var slots: [4]c.MapSlot<str, i32>
    var presets: c.Map<str, i32>
    presets.Init(slots[..])
    if !presets.Put("C♯", 61) || !presets.Put("G", 67) { return 1 }

    var storage: [8]i32
    var notes = c.NewList(storage[..])
    if !notes.Push(presets.Get("C♯") ?? -1) { return 2 }
    if !notes.Push(presets.Get("G") ?? -1) { return 3 }

    var bytes: [32]u8
    var line = text.NewStringBuilder(bytes[..])
    for i, note in notes {
        if i > 0 && !line.Append(",") { return 4 }
        if !line.AppendI64(note as i64) { return 5 }
    }
    if line.String() != "61,67" { return 6 }
    return 0
}
```

- `Map<K, V>`, `OrderedMap<K, V>` and `Set<K>` accept integer and string
  keys. `Get` returns `?V`, so a stored zero differs from a missing key.
  Keep the bytes of a string key alive and unchanged while it is stored.
  `Put` and `Insert` can update an existing key even when all slots are full.
  Use `MapSlot<K, u8>` for a set. Give an ordered map a second buffer of
  `usize` indices at least as long as the first. `At(i)` reads insertion
  order and returns a slot with `state == 0` past the end.
- `List<T>` starts empty. `Push` and `Extend` return false if the entire
  addition cannot fit. `Pop`, `Remove` and `SwapRemove` return `?T`.
  `Remove` preserves order. `SwapRemove` fills the gap with the last item.
  `Items()` and `MutItems()` borrow the occupied part of the buffer.
  A loop over a list calls `Items()` once and visits the occupied elements
  in order. The index starts at zero. Use `MutItems()` explicitly for a
  writable slice.
- `StringBuilder` appends strings, bytes, code points and numbers.
  `AppendF64(value, precision)` uses fixed decimal places and rounds ties
  to even. An append that fails leaves both the length and bytes unchanged.
  `Bytes()` and `String()` borrow the current contents. Finish using each
  view before calling `Reset()` and reusing the buffer.

The same method syntax works on `Ring`, `Deque`, `Slab`, `Heap`, `Vec` and
`SmallVec`. Arena-backed vectors take the arena explicitly, for example
`v.Push(&mut arena, value)`. The existing function APIs remain available.

### Read a decimal length and select the highest scores

`text.ScanU64(bytes, limit)` reads an unsigned ASCII decimal prefix. The
limit is inclusive. A successful scan leaves the delimiter at `consumed`.
Check that delimiter before accepting a frame. When a frame is split after
a digit, wait for more data. If there are no digits or the value exceeds
the limit, `ok` is false, `val` is zero and `consumed` gives the first
rejected offset. Use `ParseU64` or `ParseI64` when the whole field must be
a number.

`sort.PartialSortBy(&order, items, count)` puts the first `count` items
in comparator order, leaving the suffix unordered. It uses an in-place
heap and constant extra space. Zero is a no-op. A count larger than the
slice returns false without changing it. If equal keys need a predictable
order, include a tie-breaker in the comparator.

```kuda
pkg example

import (
    std.sort
    std.text
)

func main() -> i32 {
    let field = text.ScanU64(b"0003\r\n", 6)
    if !field.ok || field.consumed != 4 { return 1 }
    let order = sort.OrderU32.{ descending: true }
    var scores: [6]u32 = [11, 6, 7, 42, 37, 8]
    if !sort.PartialSortBy(&order, scores[0..6], field.val as usize) { return 2 }
    if scores[0] != 42 || scores[1] != 37 || scores[2] != 11 { return 3 }
    return 0
}
```

### Check a frame as it arrives

Use `std.crypto.Crc32cBytes` for CRC-32C (Castagnoli). For a stream, start at
zero and pass the previous result to `Crc32cUpdate` for each chunk.
Empty chunks keep the checksum unchanged. Use `std.wire.Crc32Ieee` for formats
that specify the IEEE polynomial.

```kuda
pkg example

import std.crypto

func main() -> i32 {
    let crc = crypto.Crc32cBytes(b"1234")
    if crypto.Crc32cUpdate(crc, b"56789") != 0xe3069283u32 { return 1 }
    return 0
}
```

### Replaying simulations on Go hosts

Use [`std/sci/detmath`](../std/sci/detmath) when a recorded simulation
depends on the exact binary64 results of `Atan2`, `Acos`, `Sin`, `Cos` and `Exp`. For
example, this function computes the same directional weight on amd64,
arm64 and Go's `js/wasm` target.

```go
import "github.com/odvcencio/kuda/std/sci/detmath"

func directionalWeight(y, x float64) float64 {
    angle := detmath.Atan2(y, x)
    return 1 / (1 + detmath.Exp(-detmath.Cos(angle)))
}
```

Angles are in radians. The functions round intermediate products before
addition to keep results stable on CPUs with fused multiply-add. Apply
the same rule to surrounding calculations, for example
`float64(a*b) + c`. The [bit-pattern tests](../std/sci/detmath/detmath_test.go)
pin the replay results, including signed zeros and exceptional inputs.
This Go package uses only the standard library. Kuda source keeps the
existing `std.math` functions and their own numerical guarantees.

### Apply an impulse away from the center of mass

Use [`rigid.PointImpulse`](../std/sci/rigid/impulse.go) to compute the
velocity changes from one impact. Here a 2 N·s push along +X, one meter
above the center of a 2 kg body, adds 1 m/s along +X and −0.5 rad/s about Z.

```go
import "github.com/odvcencio/kuda/std/sci/rigid"

func impact() (dv, dw [3]float64, ok bool) {
    offset := [3]float64{0, 1, 0}
    impulse := [3]float64{2, 0, 0}
    invInertia := [3][3]float64{{.5, 0, 0}, {0, .5, 0}, {0, 0, .25}}
    return rigid.PointImpulse(offset, impulse, .5, invInertia)
}
```

Use world coordinates for the offset (contact point minus center of mass),
impulse and three **columns** of inverse inertia. Add both deltas to the
current velocities once. Zero inverse mass fixes translation, and a zero
tensor fixes rotation. The function applies no minimum offset. It returns
zero deltas and `false` for negative inverse mass, nonfinite data or overflow.

### Rotate a model and sample its joints in Go

Use [`gfx3d.Quat64`](../std/gfx3d/rotation.go) for replay calculations.
The components are X, Y, Z, W, with W the scalar. Keep the local keys and
the rotation about a joint axis in binary64 until the transform is ready.

```go
import "github.com/odvcencio/kuda/std/gfx3d"

func joint(a, b gfx3d.Quat64, t, radians float64) gfx3d.Transform {
    local := gfx3d.Quat64FromAxisAngle([3]float64{0, 1, 0}, radians)
    tr := gfx3d.IdentityTransform()
    tr.Rotation = a.Slerp(b, t).Mul(local).Normalize().Float32()
    return tr
}
```

`Mul` applies the right operand first. `Slerp` normalizes the two keys,
chooses the shortest arc and normalizes the result. It uses linear
interpolation when the absolute dot product exceeds 0.9995. The replay
operations round products before addition and use `detmath` for trigonometry.
Use finite inputs whose squared lengths fit in binary64. Normalization and
axis-angle construction return the identity for lengths up to 1e-9.

To blend two sampled poses, use `a.Nlerp(b, weight)`. This normalizes
both keys, chooses the closer sign of the second key and normalizes the
linear blend. Angular speed can vary. Animation keys with length below
1e-12 become the identity. For an additive layer, compute the local
change with `delta := rest.Normalize().Conjugate().Mul(key.Normalize())`.
Apply the weighted change with
`pose.Mul(gfx3d.Quat64{W: 1}.Nlerp(delta, weight)).Normalize()`.

For glTF LINEAR rotation tracks, use `tr.SetRotationSlerp(a, b, t)` with
unit `gfx3d.Quat` keys. It computes weights in float64 and blends components
in float32. A twist joint can follow its sibling with
`twist.SetHalfRotation(tr.Rotation)`. The half rotation accepts any finite
scale and treats a zero quaternion as the identity. Both setters leave translation and
scale alone. Call `ToMat4` for the normalized rotation matrix. The setters
defer normalization to that call, so the intermediate components need
not have unit length. These rendering operations use native floating-point
rounding and can differ across hosts. All these operations reuse value
types and allocate no heap storage.

### Reach a point with two bones

Use `gfx3d.SolveTwoBone` for an arm or leg with fixed bone lengths.
Supply the current joint positions and the goal in world space. This
example brings the wrist halfway toward a handle while easing the elbow
toward a pole.

```go
goal := gfx3d.TwoBoneTarget{
    Target: handle, Weight: .5,
    Pole: &[3]float64{0, 1, -1}, FadePole: true,
}
first, second, ok := gfx3d.SolveTwoBone(shoulder, elbow, wrist, goal)
if ok {
    armWorld = first.Mul(armWorld).Normalize()
    forearmWorld = second.Mul(first).Mul(forearmWorld).Normalize()
}
```

The solver blends the target before finding the joint angles. A nil pole
keeps the current bend direction. It clamps unreachable goals to 1e-4
world units inside the folded or straight limit. Zero weight, coincident
adjacent joints or a blended target at the shoulder leave the pose
unchanged and return `false`. Use `gfx3d.Quat64FromTo(from, to, weight)` for
a single joint. Its weight selects a fraction of the angle between the
two directions.

Use `gfx3d.SolveTwoBoneOutsideCapsule` to keep the end joint clear of a
moving obstacle. Build the capsule from the current world positions on the
other body. Include room for the hand in the radius.

```go
wall := gfx3d.Capsule{Start: chest, End: neck, Radius: .22}
first, second, ok := gfx3d.SolveTwoBoneOutsideCapsule(shoulder, elbow, wrist, goal, wall)
```

Apply both rotations in the same order as above. Clearance acts on the
blended, reach-limited wrist position. It can slide along the reach sphere
or change the bend to clear the obstacle. The elbow and links have no
collision constraints. At the centerline the pole or animated bend chooses
the side of the correction. Coincident capsule endpoints define a sphere.

Zero radius gives the ordinary solve. At zero weight only a penetrating
wrist moves, so a released hand can clear a moving surface without pulling
toward the old target. A clear wrist at zero weight, negative weight or
radius, nonfinite inputs, or an obstacle enclosing every reachable point
returns two identities and `false`.

To clear the whole elbow-to-wrist segment, use the **solved** world
positions after the reach. Include the forearm thickness in the capsule
radius. This example allows a positive turn of up to 0.7 radians around
the shoulder-to-wrist axis.

```go
turn, angle, clear := gfx3d.SwivelOutsideCapsule(shoulder, elbow, wrist, wall, 0, .7)
if clear && angle != 0 {
    armWorld = turn.Mul(armWorld).Normalize()
    forearmWorld = turn.Mul(forearmWorld).Normalize()
}
```

These are world rotations. In a local joint hierarchy, apply the swivel
once at the shoulder. The elbow inherits it. The wrist position and both
bone lengths stay fixed. The upper arm has no collision constraint.

Use ordered, inclusive bounds in [−π, π]. The search starts nearest zero
and prefers the positive angle on ties. To keep a moving elbow on one side,
restrict the interval using its previous swivel. Each step skips an arc
where a point on the link stays inside the capsule, then checks the whole
link again. Contact within one ten-billionth of the radius counts as clear.
Invalid inputs, coincident joints, or failure to verify clearance in 48
steps per direction return the identity, zero and `false`. A failure can
mean the search reached its limit near tangency. A wrist inside the capsule
must move before a swivel can help.

Use `gfx3d.ClosestSegmentPoints` to measure clearance between two capsule
axes in the same world space. Subtract the sum of their radii to get the
surface gap. A negative gap means the capsules overlap.

```go
p, q, ok := gfx3d.ClosestSegmentPoints(elbow, wrist, chest, neck)
if ok {
    dx, dy, dz := p[0]-q[0], p[1]-q[1], p[2]-q[2]
    distance := math.Sqrt(dx*dx + dy*dy + dz*dz)
    gap := distance - (armRadius + torsoRadius)
    fmt.Println(gap)
}
```

The vector from `q` to `p` points away from the second axis. At zero
distance there is no unique normal. Equal endpoints describe a point.
Parallel overlaps select the first nearest pair in X, Y, Z order, even
when the endpoints are reversed. Nonfinite coordinates or an unrepresentable
relative scale return two zero points and `false`.

Use `gfx3d.Quat64FromToLimited(from, to, maxAngle, weight)` to bound a
joint's turn from its animated direction. Both directions must use the same
coordinate space. The cap is in radians and applies before the weight.
For example, a quarter turn capped at 0.8 radians with weight 0.5 produces
a 0.4-radian turn. Apply a world-space turn with
`jointWorld = turn.Mul(jointWorld).Normalize()`.

A cap of π or more leaves the arc unrestricted. Opposite directions use
the same stable axis as `Quat64FromTo`. Weights above one clamp to one.
A nonpositive cap or weight, a direction shorter than 1e-6, or any
non-finite input gives the identity rotation.

### Turn a palm toward a surface

After the reach, use `gfx3d.AimEnd` with the new world rotations of the
hand and forearm. Supply the palm direction in hand space, the direction
from elbow to wrist in forearm space and the target normal in world space.

```go
limits := gfx3d.EndAimLimits{MaxSwing: .9, MaxTwist: .3, ForearmTwist: .7}
handLocal, spin := gfx3d.AimEnd(handWorld, forearmWorld, handRestLocal,
    palm, elbowToWrist, normal, weight, limits)
forearmLocal = forearmLocal.Mul(gfx3d.Quat64FromAxisAngle(elbowToWrist, spin))
```

Use unit quaternions. Apply both local rotations together to keep the wrist
in place. The limits are radians from the local rest pose. Twist beyond the
wrist limit passes to the forearm up to its own allowance. Weight zero keeps
the animation, even outside the limits. Weight one applies the full correction.
An invalid target or a direction shorter than 1e-6 leaves the animation alone.

### Animate a spring tip

Keep a `gfx3d.SpringTip` per swinging joint. After posing the parent, pass
the joint position, animated rest direction and nearby spheres in world
space. Use the returned position to turn the joint from its animated pose.

```go
p := gfx3d.SpringParams{
    Length: .35, Stiffness: 5, Drag: .36, Radius: .03,
    Force: [3]float64{0, -6.4, 0},
}
var spring gfx3d.SpringTip
// Each simulation tick, after refreshing root, rest and jointWorld
spheres := []gfx3d.SpringSphere{{Center: center, Radius: .12}}
tip, ok := spring.Step(root, rest, p, spheres, 1.0/30)
if ok {
    dir := [3]float64{tip[0]-root[0], tip[1]-root[1], tip[2]-root[2]}
    jointWorld = gfx3d.Quat64FromTo(rest, dir, 1).Mul(jointWorld).Normalize()
}
```

Use a fixed step in seconds. Drag removes a fraction of the prior tip
displacement per 1/60 second. Each step adds the animated unit direction
times `Stiffness * Length * dt` and the world vector `Force * dt`, then
restores the segment length. Copy the state to checkpoint a replay.
Call `Reset` before teleporting or starting a new sequence.

The first step and changes of length start with zero velocity. Positive
stiffness biases that starting position by `Force / (1 + 60 * Stiffness)`
before projection. A zero time step at a moved root also initializes there.
At an unchanged root it previews contacts without changing the history.

Pass nil for free motion or a short list of nearby spheres. Contacts
constrain the tip only. The solver checks individual contact circles and
their intersections, keeping the first equal-distance solution in list
order. If the spheres leave no room, `Step` returns the unconstrained tip
and `false`. Invalid inputs return the zero vector and `false`. Neither
failure changes the state. Use finite inputs, length and rest magnitude
at least 1e-6, drag in [0, 1] and nonnegative stiffness, time and radii.

### Updating existing projects

1. Change imports for the seven application modules to `x.<name>`. Calls using the short name stay the same.
2. Import `std.collections` for both fixed-capacity and arena-backed collections. The generic `Ring` and `Slab` helpers keep their names. For `Ring64` use `Ring64Init`, `Ring64Push`, and `Ring64Pop`. For `Slab64` use `Slab64Init`, `Slab64Get`, and `Slab64Has`.
3. Use `std.math` for the `F32` and `F64` forms of `Clamp`, `Fract`, `Lerp`, `Remap`, `Saturate`, and `Sign`. Keep using `std.sci` for geometry, signal processing, and statistics.
4. Run `kuda lock` to refresh an existing lockfile. Kuda records embedded modules with paths such as `std://math` and `x://slides` and includes both libraries' imported sources in `stdlib_digest`.

### Save and replay a fixed-step simulation in Go

Import `github.com/odvcencio/kuda/std/netplay/replay`. Implement
`Tick(map[string]replay.Input)`, `Snapshot() []byte` and `Restore([]byte)`.
Take the recording from the live game and play it on a separate instance.

```go
func record(live replay.Simulation, ticks []map[string]replay.Input) ([]byte, error) {
    r := replay.NewRecorder(live, replay.Config{Interval: 24, TickRate: 30})
    r.Mark("Start")
    for _, inputs := range ticks {
        r.Record(inputs)
        if err := r.Err(); err != nil {
            return nil, err
        }
        live.Tick(inputs)
    }
    r.Mark("Finish")
    if err := r.Err(); err != nil {
        return nil, err
    }
    return r.Recording().Marshal(), nil
}
```

Call `Record` just before each tick. It copies input bytes and sorts keys
such as `"team0"` and `"team1"` before encoding. Read inputs by key or
sort keys inside the simulation too. Include all state needed to continue
the simulation in each snapshot.

Read saved bytes with `rec, err := replay.Unmarshal(data)`, then create
`p, err := replay.NewPlayer(review, rec)`. Check each error. The player
starts at `rec.Start()`. Both that tick and `rec.End()` are visible.
`p.Seek(tick)` uses the nearest preceding snapshot for a rewind or a jump
across snapshot intervals. To check a simulation change against the entire
input sequence, use `p.StepForward(n)` from the start. It runs inputs without
loading later snapshots. Check the returned step count and `p.Err()`.
Restore bytes and tick inputs are borrowed until the respective call returns.

For a fixed-step cursor, load a `replay.Tape` with the frame count and
`[]replay.TapeMark` in frame order. Subtract `rec.Start()` from absolute
marker ticks to get frame indices. Call `Open` and then `Tick` once per
fixed step. `Speed` defaults to half speed. `Jump(1)` and `Jump(-1)` pause
at the next and previous marked frame. Seek the player to
`rec.Start() + uint64(tape.Index())` only while the tape is active.

The recorder discards old snapshots and their inputs when closed segments
exceed `Config.MaxBytes` (default 64 MiB). It keeps the latest closed segment
and the open one where hard limits allow. A v1 clip can hold up to 64 MiB
uncompressed, 1,048,576 input ticks, 65,536 segments, 65,536 markers and
256 participants per tick. Labels can hold 65,535 bytes. A recording failure
sets `r.Err()` and makes `r.Recording()` return nil.

The portable GoSX v1 format uses a little-endian header, snapshots, input
streams, markers and an FNV-1a checksum. The checksum detects corruption.
Bound decompression before calling `Unmarshal` and validate application
payloads separately. Implement `RestoreSnapshot([]byte) error` to reject
invalid snapshots without altering simulation state.

---

## 3. Scaffolding, Health Diagnostics & API Docs (`cmd/kuda`)

`kuda build`, `kuda run`, `kuda check`, and `kuda test` accept either a single `.kd` file **or** a directory containing `kuda.toml` (or the path to `kuda.toml` itself):

```sh
# Scaffold a new multi-file project (cli | cell | web | sci | scene3d):
kuda new my_app --template=cell
kuda init --template=cli

# Build, run, check, and test multi-file projects transparently:
kuda check examples/workspace_demo
kuda run examples/workspace_demo

# Probe live host toolchain health (go, ftlc, cells, Vulkan, glslangValidator, spirv-val, naga, node, hypha, stdlib, x)
kuda doctor --json

# Generate structured API docs (doc comments, exported func signatures, uses rows, @wire layouts, @derive, cap, verify):
kuda doc examples/workspace_demo --format=md
kuda doc examples/workspace_demo --format=json
```

See [`SPEC.md`](SPEC.md) for parametric generics monomorphization (`frontend/generics.go`), transparent `@derive(Eq, Wire, Debug, Json)` synthesis (`frontend/derive.go`), and Alef structured concurrency.
