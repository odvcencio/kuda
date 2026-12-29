# Kuda packages and embedded modules

Use `import std.math` for core scalar math and `import x.slides` for presentation timing. Kuda embeds both libraries in the compiler, so you can use them offline without adding dependencies to `kuda.toml`.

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
# Go-style versioned module dependency (resolved from $KUDA_MOD_CACHE):
# shimu = "github.com/odvcencio/shimu@v0.1.0"
#
# Full form with explicit module/version, private flag, and capability ceiling:
# internal_auth = { module = "github.com/myorg/auth", version = "v0.3.0", private = true, caps = ["/net:ro"] }
#
# Monorepo local path dependency:
# helper = { path = "../helper" }

[modules]
# Private module globs (also honored via $KUDA_PRIVATE and $GOPRIVATE):
# private = ["github.com/myorg/*", "corp.internal/*"]

[replace]
# Local development overrides (also honored via $KUDA_REPLACE="shimu=../shimu"):
# shimu = "../shimu"

[capabilities]
# Default Plan 9 namespace allowlist enforced with KD4202
allow = ["/fs/workspace:ro", "/clock:ro"]

[targets]
enabled = ["bin", "gopkg", "wasm32", "js"]
```

- **Go-Style & Private Module Resolution**:
  - Resolution order: (1) `$KUDA_REPLACE` / `[replace]` override (matching alias or module path), (2) explicit `{ path = ... }`, (3) module cache `$KUDA_MOD_CACHE` (default `$XDG_CACHE_HOME/kuda/mod` or `$HOME/.cache/kuda/mod`), checking `private/<module>@<version>` before `<module>@<version>`.
  - Fetch modules with `kuda run scripts/kuda_get.kd -- <module>@<version>` (or no args to fetch all `[dependencies]` from `kuda.toml`). Public modules resolve GitHub/GitLab/Codeberg directly or vanity domains via `?go-get=1`.
  - **Private modules** (`private = true`, `[modules].private`, `$KUDA_PRIVATE`, or `$GOPRIVATE`) never hit public proxies or unauthenticated `?go-get=1` endpoints, auto-select SSH when `$SSH_AUTH_SOCK` or `~/.ssh/id_ed25519` is present, otherwise pass ephemeral HTTPS `Authorization: Bearer` headers from `$KUDA_GIT_TOKEN` / `$GITHUB_TOKEN` / `$GH_TOKEN` (`GIT_TERMINAL_PROMPT=0`, never written to disk), and store cached trees under `private/` with mode `0700`.
  - Missing cached modules fail closed with actionable `KD5014`.

- **Capability Allowlist Enforcement (`KD4202`)**: When `EnforceCapabilities` is enabled, `pkg.ValidateCapabilities` verifies every function's `uses` row is subsumed by `[capabilities]` in `kuda.toml`.
- The [package resolver](../pkg/resolver.go) loads the `.kd` files in each package directory. It resolves embedded modules, local path dependencies, and subpackages, checks for import cycles (`KD5001`), and merges exported symbols into one checked `ir.Module`.
- **Content-Addressed Build Cache (`pkg/cache.go`)**: `.kuda/cache/` keys lossless `encoding/gob`-serialized `ir.Module` artifacts by the SHA-256 of `(sorted source hashes, manifest hash, target, compiler version)`. On `TestMultiFileProjectStdlibDepsCacheAndC23Run`, warm rebuilds drop from **`45.05 ms` -> `8.89 ms` (`5.07x` speedup)**, and any 1-byte source edit invalidates cleanly.

---

## 2. Where modules live

| Directory | Use | Modules or packages |
|---|---|---|
| `stdlib/*.kd` | 37 modules imported as `std.*` | `aead`, `bigmod`, `cbor`, `collections`, `core`, `crypto`, `csv`, `decimal`, `ec`, `flate`, `fs`, `http`, `https`, `json`, `keyframes`, `math`, `math3d`, `path`, `plan9`, `pqc`, `rsa`, `scene`, `sci`, `selena`, `sha512`, `sort`, `space`, `tar`, `task`, `text`, `time`, `tls`, `toml`, `wire`, `x25519`, `x509`, `xml` |
| `x/*.kd` | 7 application and incubator modules imported as `x.*` | `media`, `netplay`, `scene3d`, `slides`, `textlayout`, `turboquant`, `web` |

Kuda imports use the final segment as the local name. For example, [`examples/fsm_tx.kd`](../examples/fsm_tx.kd) imports `x.turboquant` and calls `turboquant.FwhtInplaceF32`.

> **Retired Go mirrors (`v0.12.0`)**: All pre-`v0.12.0` Go packages under `std/` (including `std/decimal`, `std/gfx3d`, `std/media`, `std/netplay`, `std/sci`, `std/task`, `std/turboquant`, and `std/web`) were retired in the `v0.12.0` Spartan Go cut (`#140`). Pure-Kuda modules live in `stdlib/*.kd` and `x/*.kd`. The full-stack web/HTTP/WS/SSE/Scene3D/KDB framework lives at [`https://github.com/odvcencio/shimu`](https://github.com/odvcencio/shimu), and DeltaDB lives at [`https://github.com/odvcencio/deltadb`](https://github.com/odvcencio/deltadb).

### Limit the time for a whole HTTP request

Create a deadline once with `let budget = http.After(2500)`. Pass it to
`http.ReceiveUntil(fd, buf[..], budget)` to give the entire request 2.5 seconds.
Headers and the body share this time even when the client sends one byte at a
time. The 16 KiB limit and errors match `http.Receive`. An expired deadline
returns `http.ReceiveErr.Timeout` without another read.

`budget.RemainingMillis()` returns zero once the time is up. It rounds a
positive fraction of a millisecond up to one. Use `budget.Write(fd, bytes)`
for a raw reply with the same deadline. Close the socket if the write fails
because the peer may already have received part of the reply. These operations
need `/clock:ro` for the monotonic clock. The original `http.Receive` still
takes a timeout per read and needs only `/net:rw`.

### Compose a shared scene for rendering and physics

Use `std.scene` to describe an asset once and place it by reference. Each
path names one scene object. This program changes the finish of one placement
without changing its dimensions or its density.

```kuda
pkg pair

import std.scene

func main() {
    let hub = scene.Values.{ asset: "hub", diameterUm: 80000, densityKgM3: 7850.0 }
    let parts = [scene.Edit.{ path: "/Parts/Hub", values: hub,
        fields: scene.Asset | scene.Diameter | scene.Density }]
    let layout = [
        scene.Edit.{ path: "/Left", fields: scene.Reference, reference: "/Parts/Hub" },
        scene.Edit.{ path: "/Right", fields: scene.Reference | scene.Position,
            reference: "/Parts/Hub", values: scene.Values.{ positionUm: [100000i32, 0, 0] } }
    ]
    let paint = [scene.Edit.{ path: "/Right", fields: scene.Roughness,
        values: scene.Values.{ roughness: 0.32f32 } }]
    let layers = [
        scene.Layer.{ name: "library", edits: parts[..] },
        scene.Layer.{ name: "placement", edits: layout[..] },
        scene.Layer.{ name: "finish", edits: paint[..] }
    ]
    assert(scene.Validate(layers[..]).status == scene.Ok)
    let left = scene.Resolve(layers[..], "/Left")
    let before = scene.Resolve(layers[..2], "/Right")
    let right = scene.Resolve(layers[..], "/Right")
    assert(scene.SameGeometry(&left, &right))
    assert(scene.Changes(&before, &right) == scene.RenderChange)
    assert(scene.Source(&right, scene.Density).path == "/Parts/Hub")
    assert(scene.Source(&right, scene.Roughness).layer == "finish")
}
```

1. Give each layer a unique, nonempty name and order layers from weakest to
   strongest. A path starts with `/` and contains ASCII identifier segments.
   Each layer can edit a given path once. Objects borrow strings and slices
   from the caller. Keep their storage alive while reading the results.
2. Set a bit for each field you want to write. A set bit with zero or false
   wins over a weaker value. Omit a bit to inherit. Set `scene.Reference`
   with an empty target to clear the reference. At each path, the strongest
   local opinion for each field wins before any reference is followed.
3. Call `Validate` when the stack changes. Check `status` before using
   `values`. On error inspect `problem.layer` and `problem.path`. For a
   missing target or cycle, `reference` gives the offending target.
   `Resolve` scans the layers at each hop. Cache the result for each
   placement and reuse it across frames and simulation steps.
4. Read `fields` to distinguish absent values from explicit defaults.
   `Source` takes one bit and returns the winning layer and path. It returns
   an empty origin for absent fields or a mask with several bits.

| Authored fields | What a change invalidates |
|---|---|
| `Asset`, `Diameter`, `Bore`, `Height`, `Grooves`, `Tolerance` | Geometry, rendering and physics |
| `Position` | Transform, rendering and physics |
| `Color`, `Metallic`, `Roughness`, `Visible` | Rendering |
| `Density`, `Collision`, `Dynamic` | Physics |

`Changes` combines `GeometryChange`, `TransformChange`, `RenderChange` and
`PhysicsChange` bits. A different source with identical resolved inputs
requires no rebuild. Both scene paths and references are local to this stack.
This API implements a subset of OpenUSD composition ideas. It does not parse
USD files, compose child namespaces or simulate rigid bodies.

### Layer a pose over a shared mesh

Each edit may supply a slice of `scene.Weight` records. A channel name is
one or more ASCII identifiers separated by colons. A channel can take any
finite `f32`, including negative weights and values above one. The consumer
defines the range and how the mesh moves.

```kuda
pkg expression

import std.scene

func main() {
    let pose = [scene.Weight.{ name: "face:smile", value: 0.8f32 },
                scene.Weight.{ name: "face:blink", value: 0.7f32 }]
    let open = [scene.Weight.{ name: "face:blink", value: 0.0f32 }]
    let cast = [scene.Edit.{ path: "/Actor", weights: pose[..] },
                scene.Edit.{ path: "/Shot/Actor", fields: scene.Reference, reference: "/Actor" }]
    let take = [scene.Edit.{ path: "/Shot/Actor", weights: open[..] }]
    let layers = [scene.Layer.{ name: "cast", edits: cast[..] },
                  scene.Layer.{ name: "take", edits: take[..] }]
    let names = ["face:smile", "face:blink"]
    var channels: [2]scene.WeightResult
    let actor = scene.ResolveWeights(layers[..], "/Shot/Actor", names[..], channels[..])
    assert(actor.status == scene.Ok && channels[0].origin.layer == "cast")
    assert(channels[1].authored && channels[1].value == 0.0f32)
}
```

Use `ResolveWeight` for a single channel. `ResolveWeights` also resolves
the ordinary fields, in one walk through references. Read the output only
on success. An omitted channel has `authored == false`. A malformed name,
nonfinite value or duplicate channel in one edit fails validation. Inspect
`problemWeight` alongside the layer and path.

Compare ordinary fields with `Changes`. Combine that result with
`WeightChanges` for each active channel. A weight change invalidates
deformation, rendering and any collision surface that follows the pose.
`SameGeometry` still allows instances to share their rest mesh.

### Compile a shader with std.selena

Save this source as `glaze.sel` and run `kuda check glaze.sel`.

```selena
material Glaze {
    param absorption: vec3 = vec3(0.125, 0.5, 1.0)
    surface(geo) -> color {
        return volumeTransmittance(absorption, 0.5)
    }
}
```

`kuda build -o glaze glaze.sel` creates a new directory. It writes
`render.wgsl`, `render.metal`, the uniform block in `defaults.bin` and
`plan.json` with the bindings, entry points and layout. A compute stage
adds `compute.wgsl` and `compute.metal`. Use `kuda selena --wgsl glaze.sel`
or `kuda selena --metal glaze.sel` to inspect a stage. Pass `--compute` to
select the compute stage of a mixed file, or `--material Glaze` to choose a
material by name. The compiler emits source. Compile and validate it with
the target graphics API before using it on a device.

To compile a string in memory, see the [Kuda example](../examples/selena/compile/main.kd).
`selena.CompileShader(source, material, &mut out)` accepts a caller-owned
`selena.ShaderOutput` and needs no file or process capabilities. Use the
prefix lengths below. Reusing the output clears every length on failure.
The diagnostic is in `out.line` and `out.message[0..out.messageBytes]`.

| Buffer | Number of valid bytes |
| --- | --- |
| `renderWGSL` | `renderBytes` |
| `renderMetal` | `metalBytes` |
| `computeWGSL` | `computeBytes` |
| `computeMetal` | `kernelBytes` |
| `plan` | `planBytes` |
| `defaults` | `defaultBytes` |

### Link shader passes with std.selena

Run `kuda check examples/selena/graph/scene.sel` to link a compute kernel,
an indirect mesh draw and a post shader. Run `kuda selena --plan` with the
same source for a JSON schedule with budget counts and binding indices.
See [Compile a Selena pass graph](SELENA_GRAPHS.md) for the complete example.

In memory, call `selena.GraphSources(source, shaders[..], &mut out)` with
an array of `selena.GraphShader` and a `selena.GraphOutput`. Fill in the
source of each alias and pass the populated slice to
`selena.CompileGraph(source, shaders[..count], &mut out)`. Read the plan
from `out.plan[..out.planBytes]`. The compiler needs no I/O capabilities.

### Generate and measure a solid with std.selena

Describe dimensions and positions in integer micrometres. Use `TurnPlan` for
a revolved profile or `LoftPlan` for a stack of rings. Check `status` and
allocate three `f64` values per vertex and three `u32` indices per triangle.
`TurnMesh` and `LoftMesh` write positions in millimetres. For a closed
triangle mesh, `SolidProperties` returns volume in mm³, centroid in mm and
six inertia terms in mm⁵. With density in kg/m³, multiply volume by density
and 10⁻⁹ for mass in kg. Multiply the inertia terms by density and 10⁻¹⁵
for kg·m². These properties describe the tessellation at the chosen tolerance.

For other shapes, start with a [regular subdivision patch](SELENA_PATCHES.md)
or a [quad surface with creases](SELENA_LIMITS.md), then add
[adaptive displacement](SELENA_MICROPOLYGONS.md). Build a
[triangle hierarchy](SELENA_BVH.md) and [trace rays](SELENA_RAYS.md)
against it from a compute shader. You can
also use the same [procedural field](SELENA_FRACTALS.md),
[anisotropic GGX](SELENA_GGX.md), [strand scattering](SELENA_FIBERS.md)
and [volume](SELENA_VOLUME.md)
controls from Kuda and a Selena shader. For path tracing, see
[sampling and multiple importance weights](SELENA_SAMPLING.md) and
[ray origins and shading frames](SELENA_RAY_FRAMES.md). Save linear
values in an OpenEXR master and export [8-bit or 16-bit PNG](SELENA_FILM.md)
for display. [Trace a complete studio scene](SELENA_TRANSPORT.md) to compare
the double-precision Kuda reference with a progressive Selena compute shader.
Use [GLB export](SELENA_GLB.md) to take the textured geometry into a
glTF viewer.

Run `kuda api std.scene` and `kuda api std.selena` for offline help. The
[standalone library manifest](../kudac/standalone/native.libs) lists the
sources embedded in the compiler.

An array length can name a constant from another module. For example,
after `import std.keyframes`, `var values: [keyframes.MaxValue]u8`
reserves one byte per level below the maximum. Changes to the published
limit also change the array size at compile time.

### Interpolate a control at another sample rate

Use `std.keyframes` to read a control at an absolute time. For example,
a one-second ramp from 0% to 100% reaches 50% at sample 22,050 of a
44.1 kHz output. The control points use a 48 kHz clock.

```kuda
pkg example
import std.keyframes

func main() -> i32 {
    let points: [2]keyframes.Point = [
        keyframes.Point.{ Frame: 0, Value: 0 },
        keyframes.Point.{ Frame: 48000, Value: 100 },
    ]
    var cursor = 0usize
    if !keyframes.Valid(points) {
        return 1
    }
    let ratio = keyframes.SampleRatio(points, 22050, 44100, 100, &mut cursor)
    if ratio != 0.5 {
        return 2
    }
    return 0
}
```

Validate the points once. Frames are strictly increasing `u32` values.
Each control value ranges from 0 to 10,000. For another time base,
`Evaluate(points, clock, rate, divisor, &mut cursor)` samples at
`clock / rate` in the points' frame units. Both functions divide the
interpolated result by `divisor` and hold the nearest endpoint outside
the range. Use a rate from 1 to 384,000 and a divisor from 1 to 10,000.

Give each reader its own cursor. It follows sequential reads and can
seek in either direction without a reset. The reader never allocates.

To edit a lane, first pass an ordered gesture to
`keyframes.Simplify(points, tolerance, scratch)`. The result is the
number of points to keep from the beginning of `scratch`. At tolerance
zero the reduced curve reproduces every sample exactly. At larger values,
the maximum vertical error is bounded in the same units as the points.
Both endpoints survive, even for a constant curve.

Use `keyframes.Overlay(base, pass, fallback, final, dst)` to replace the
inclusive interval from the first to the last point of the pass. The
result keeps every exterior point. When needed, it inserts a guard one
frame on either side, rounded to the nearest value unit. An empty base
uses `fallback`. No guard follows the inclusive final frame.

For several gestures, simplify each one separately. Concatenate the
results in frame order and pass the index of each first point to
`keyframes.OverlayMany(base, points, starts, fallback, final, dst)`.
For example, `starts = [0, 3]` with five points replaces two intervals.
The first uses points 0 through 2 and the second uses points 3 and 4.
The lane between the gestures keeps its original points. A gap of one
frame gets one guard sampled from the original lane.

All three operations return `none` on invalid data or insufficient space.
Supply separate slices. Discard partial scratch output if simplification
fails. Both overlay operations check capacity before writing anything.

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
  Use `SetSlot<K>`, which is `MapSlot<K, u8>`, for a set. Give an ordered map a second buffer of
  `usize` indices at least as long as the first. `At(i)` reads insertion
  order and returns a slot with `state == 0` past the end.
- `List<T>` starts empty. `Push` and `Extend` return false if the entire
  addition cannot fit. `Pop`, `Remove` and `SwapRemove` return `?T`.
  `Remove` preserves order. `SwapRemove` fills the gap with the last item.
  `Items()` and `MutItems()` borrow the occupied part of the buffer.
- `Contains(items, want)` searches a slice of any type that `==` accepts.
  `Max(items)` returns the largest element as a `?T`, or `none` for an empty
  slice. It skips NaN.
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

### Stream a document with caller-owned buffers

Use `json.NewArrIter` to read one value at a time. Each call to `Next`
returns a slice of the input. The empty slice marks the end of the array.

```kuda
pkg example

import std.json

func main() -> i32 ! json.JsonErr {
    var it = json.NewArrIter(b"[42, 1.25]")?
    let id = json.ReadU64(it.Next()?)?
    let amount = json.ReadF64(it.Next()?)?
    if id != 42 || amount != 1.25 || it.Next()?.len != 0 { return 1 }
    return 0
}
```

Read through the end of the document to detect malformed or trailing data.
Keep the input alive while using borrowed slices. Writers keep the first
failure. Use the bytes only after the final call succeeds.

| Module | Reader | Writer and limits |
|---|---|---|
| [`std.json`](../stdlib/json.kd) | `NewObjIter` returns raw key and value slices. An empty value marks the end. Pass a quoted string or its contents to `UnescapeString`. | `F64Val` writes finite numbers with 17 significant digits. Check `JsonText` before using the buffer. Arrays and objects nest up to 64 levels. |
| [`std.xml`](../stdlib/xml.kd) | Call `Next` on a `NewXmlReader` through `XmlKind.EOF`. Use `NextAttr` until the name is empty. `UnescapeEntity` decodes predefined and numeric references. Literal CR and attribute whitespace are preserved rather than normalized (unlike XML 1.0 §§2.11/3.3.3). | Use `XmlInit`, `ElemBegin`, `Attr`, `Text`, `EmptyElem`, `ElemEnd` and `XmlText`. UTF-8 XML 1.0 supports 64 levels and 32 attributes per element. DTDs are rejected. |
| [`std.toml`](../stdlib/toml.kd) | Use `NewReader` and `Next` through `TomlKind.Eof`. `Items` opens an array or inline table. `ReadFloat` accepts signed `inf` and `nan`. Floats with separators allow 1,024 bytes after removing underscores. | Start with `TomlInit` and finish with `TomlText`. Use `TablePath` or `KeyPath` for dotted paths. Limits are 32 nested containers, 32 components per path and 128 live key components. |
| [`std.csv`](../stdlib/csv.kd) | `Next` on a `NewReader` returns `row_end` and `eof` separately. Fields with doubled quotes borrow the scratch buffer. Other fields borrow the input. | `NewWriter(out, csv.Comma, true)` selects CRLF. Use `false` for LF. Call `WriteField`, `EndRow` and `Written`. Delimiters may be a tab or a printable ASCII byte except a double quote. |
| [`std.cbor`](../stdlib/cbor.kd) | Use `NewDecoder`, `Next` and `Finish` for one untagged item, or call `Validate`. Indefinite lengths and noncanonical encodings fail. | Supply map keys to `NewEncoder` in strictly increasing order of their encoded bytes. `Written` checks order and counts. Floats use the shortest exact width and a single NaN encoding. Containers nest up to 64 levels. |

### Derive native codecs for a struct

```kuda
@derive(Json, Xml, Wire)
struct Sample {
    @json("sensor")
    @xml(attr)
    id: u32be,
    reading: ?i16,
}
```

Use one codec, a list, or repeated `@derive` attributes. The native compiler
loads the codecs. Import a module explicitly when naming its error types.
For `Sample` the generated methods and package functions are

```kuda
func (self: &Sample) ToJson(mut out: []mut u8) -> []u8 ! json.JsonWriteErr
func SampleFromJson(data: []u8) -> Sample ! json.JsonErr
func (self: &Sample) ToXml(tag: []u8, mut out: []mut u8) -> []u8 ! xml.XmlErr
func SampleFromXml(data: []u8, tag: []u8) -> Sample ! xml.XmlErr
func (self: &Sample) ToWire(mut out: []mut u8) -> []u8 ! wire.WireErr
func SampleFromWire(data: []u8) -> Sample ! wire.WireErr
```

Writers return a slice of `out` or fail with `Short` if it is too small.
Handle each codec result, propagate it with `?`, or explicitly bind it
with `let _ =`. Discarding a call reports `KD3203`, even inside parentheses
or in an uncalled function. This includes writers on imported records.
Readers consume exactly one value. Keep the input alive for borrowed
`str` and `[]u8` fields, which require UTF-8 in all three formats.
Escaped strings and joined XML text use 64 KiB of static scratch per
record type and text codec. The next call to that decoder can overwrite
them. The checker reports `KD3007` when parallel branches reach the same
static buffer through direct calls or named helpers, including imported
package functions. For concurrent calls, larger strings or retained values,
use `SampleFromJsonInto(data, scratch)`
or `SampleFromXmlInto(data, tag, scratch)`. Their last parameter is
`mut scratch: []mut u8`. Give each branch its own scratch. The checker
reports `KD3002` when it can trace overlapping input and scratch to the
same storage, or a returned view to a local buffer. Slicing, indexing a
record array and converting text with `.as_str()` or `.bytes()` preserve
the borrow. Copied numbers and booleans do not borrow the buffer. These
checks also apply to package-qualified decoders.

- JSON rejects unknown, duplicate and missing required keys. `@json("name")`
  renames a key. `@json(omitempty)` omits false, zero, empty text and absent
  optionals. Optional fields also accept `null` or a missing key.
- XML reads named children in field order and `@xml(attr)` scalars in any
  order. `@xml("name")` renames either. Arrays contain `item` children.
  An optional element contains one `item` when present and is self-closing
  when absent. Absent optional attributes are omitted. Unknown names fail.
  Scalar elements join ordinary text and CDATA, ignore comments and reject
  nested elements. Only ordinary text expands character references.
- `@json(skip)` and `@xml(skip)` exclude a field from that codec. Skipped
  and omitted fields need a valid zero value (`KD2018`). A skipped optional
  starts as `none`, even if its payload is a reference or an enum with data.
  Nested records need the same derive. Plain enums require distinct tags
  that fit the declared representation.
- Wire packs fields in order without padding. Numbers default to little
  endian and honor `le` and `be` suffixes. Enums use their declared width
  (default `u32`). Booleans and optional presence flags use one byte, 0 or 1.
  A present optional includes its value. Fixed arrays have no length prefix.
  Text has a canonical unsigned LEB128 byte count. A struct with
  `@wire(size = N, align = A)` requires a fixed packed size of exactly
  `N` bytes and a power-of-two alignment that divides `N`.

### Read a decimal length and select the highest scores

`text.ScanU64(bytes, limit)` reads an unsigned ASCII decimal prefix. The
limit is inclusive. A successful scan leaves the delimiter at `consumed`.
Check that delimiter before accepting a frame. When a frame is split after
a digit, wait for more data. If there are no digits or the value exceeds
the limit, `ok` is false, `val` is zero and `consumed` gives the first
rejected offset. Use `ParseUint` or `ParseInt` when the whole field must be
a number. They fail with `text.NumberErr`, which says whether the field was
empty, at which offset it stopped being a number, or that it was out of range.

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

### Split a line into a name and a value

`text.Cut(bytes, delim)` returns the bytes before the first delimiter and the
bytes after it as a tuple, or `none` if there is no delimiter. Both parts are
slices of the input, so nothing is copied.

```kuda
pkg example

import std.text

func main() -> i32 uses /io/stdout:wo {
    let (name, value) = text.Cut(b"path=/a=b", 61u8) ?? (b"", b"")
    println("{} is {}", name.as_str(), value.as_str())
    return 0
}
```

This prints `path is /a=b`. `examples/settings_script.kd` reads a whole file of
such lines. `text.SplitNext` is for a list of words: it skips delimiters that
follow each other and returns offsets.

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

### Wrap a phase or take the shortest turn

Import `std.sci` to work with periodic coordinates. For a period of one turn,
`sci.ModF64(1.75, 1.0)` gives the phase `0.75`. To turn from `0.125` to
`0.875`, use `sci.RemainderF64(0.875 - 0.125, 1.0)`. The result is
`-0.25`, a quarter turn backwards.

| Functions | Integer quotient used for the remainder |
| --- | --- |
| `ModF32`, `ModF64` | Truncated toward zero. A negative dividend gives a negative or zero result. |
| `RemainderF32`, `RemainderF64` | Nearest integer, with ties going to the even integer. |

Both operations preserve the dividend's sign on zero. A finite dividend
passes through unchanged for an infinite divisor. A zero divisor, an
infinite dividend or either argument being NaN gives NaN.

### Historical Go host helper notes (retired in `v0.12.0`)

The pre-`v0.12.0` Go helper packages documented below (`std/sci/detmath`, `std/sci/rigid`, `std/gfx3d`, and `std/netplay/replay`) were removed from this repository in the `v0.12.0` Spartan Go cut (`#140`). For current pure-Kuda modules, use `std.sci`, `std.math3d`, `x.scene3d`, and `x.netplay`.

### Replaying simulations on Go hosts (retired `std/sci/detmath`)

The retired `github.com/odvcencio/kuda/std/sci/detmath` package computed reproducible binary64 results of `Atan2`, `Acos`, `Sin`, `Cos` and `Exp` across amd64, arm64 and Go's `js/wasm` target.

```go
import "github.com/odvcencio/kuda/std/sci/detmath"

func directionalWeight(y, x float64) float64 {
    angle := detmath.Atan2(y, x)
    return 1 / (1 + detmath.Exp(-detmath.Cos(angle)))
}
```

Angles are in radians. The functions rounded intermediate products before
addition to keep results stable on CPUs with fused multiply-add. Apply
the same rule to surrounding calculations, for example
`float64(a*b) + c`. The package used only the standard library. Kuda source
keeps the existing `std.math` functions and their own numerical guarantees.

### Apply an impulse away from the center of mass (retired `std/sci/rigid`)

The retired `rigid.PointImpulse` computed the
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

### Rotate a model and sample its joints in Go (retired `std/gfx3d`)

The retired `gfx3d.Quat64` provided replay quaternion calculations.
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
2. Import `std.collections` for both fixed-capacity and arena-backed collections. Use the generic `Ring<T, N>`, `Ring<T>`, `Map<K, V>`, `Set<T>`, `OrderedMap<K, V>`, `ArrayVec<T, N>`, `SmallVec<T, N>`, and `Slab<T>` APIs with receiver methods returning `?T` / `?V`. For `Slab64` use `Slab64Init`, `Slab64Get`, and `Slab64Has`. (Legacy non-generic `Ring64`, `HashMap64`, and `MapU64` have been retired.)
3. Use `std.math` for the `F32` and `F64` forms of `Clamp`, `Fract`, `Lerp`, `Remap`, `Saturate`, and `Sign`. Keep using `std.sci` for geometry, signal processing, and statistics.
4. Run `kuda lock` to refresh an existing lockfile. Kuda records embedded modules with paths such as `std://math` and `x://slides` and includes both libraries' imported sources in `stdlib_digest`.

### Save and replay a fixed-step simulation in Go (retired `std/netplay/replay`)

The retired `github.com/odvcencio/kuda/std/netplay/replay` package was removed in `v0.12.0` (`#140`). It implemented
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
