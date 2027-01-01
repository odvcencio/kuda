# Frame a subject with std.camera

Pass a world position in metres to `camera.Compose`. It places the eye
5 m along +Z and 0.6 m above the subject, aims at it and focuses there.
The default lens is 35 mm at f/2.8 on a 36 mm wide sensor with a 16:9
aspect ratio. The clip planes are 0.05 m and 1,000 m from the eye.

```kuda
pkg main

import (
    std.camera
    std.math3d
)

func main() -> i32 {
    let subject = math3d.Vec3f.{ y: 1.5f32 }
    let frame = camera.Compose(subject)
    var out: [34]f32
    if !camera.Write(frame, out[..]) { return 1 }
    return 0
}
```

Use `camera.Default(subject)` for an editable rig. Start each shot with
the intended output aspect ratio. Here a 50 mm lens frames a sphere with
a 1 m radius and 10% padding.

```kuda
var shot = camera.Default(subject)
shot.lens.focal_mm = 50.0f32
shot.lens.aspect = 2560.0f32 / 1440.0f32
let fitted = camera.Fit(shot, 1.0f32, 0.1f32)
guard fitted.is_some() else { return 1 }
let frame = camera.Resolve(fitted.val)
guard frame.valid else { return 1 }
```

## Use the frame

The camera looks down local −Z in a right-handed world with +Y up.
`view` and `projection` are column-major `math3d.Mat4f` matrices acting on
column vectors. Multiply `projection × view × position`. WebGPU depth runs
from 0 at the near plane to 1 at the far plane. Positive `roll` follows
the right-hand rule around the forward direction. Adjust `up` on the rig
for a vertical shot. Set `lens.shift_x` and `lens.shift_y` to the projected
optical centre in normalized device coordinates, where +Y points up.

`camera.Write(frame, out[..])` writes 34 floats. Indices 0–15 hold the
view matrix, 16–31 the projection, 32 the focus distance in metres and
33 the blur radius coefficient. Invalid frames and short buffers return
`false` and leave the destination untouched. The library allocates no heap
memory and requires no capabilities.

`Resolve` returns a zeroed frame with `valid == false` for a degenerate
view, non-finite parameters, nonpositive sensor size, focal length, f-stop
or aspect, unordered or nonpositive clip planes, or focus at or inside
the focal length. Helpers that return an option yield `none` when they
cannot produce a valid result.

## Compose a move

| Function | What it changes |
| --- | --- |
| `Fit(c, radius_m, padding)` | Sets the eye distance to contain the sphere centred on the target. Padding is a fraction of the available half-frame in [0, 1). |
| `Orbit(c, azimuth, elevation)` | Rotates around the target at constant distance. Azimuth runs from +Z toward +X, elevation toward +Y, both in radians. |
| `Dolly(c, distance_m)` | Moves along the sight line to an absolute target distance. |
| `DollyZoom(c, distance_m)` | Also adjusts focal length to preserve image scale in the target plane. |
| `Move(c, eye, target, t)` | Eases the eye and aim from the original pose to the given endpoints, with zero speed and acceleration at each end. |
| `Follow(c, subject, lambda, seconds)` | Translates the rig toward a moving subject. Pass the previous pose, response rate in inverse seconds and elapsed time. |
| `FocusAt(c, point)` | Sets manual focus to the point's forward depth. |
| `RackFocus(c, end_m, t)` | Eases between focus settings in reciprocal metres. |

For `Move` and `RackFocus`, pass the original camera and progress `t` in
[0, 1] each frame. A zero `lens.focus_m` tracks the target automatically.
Manual focus stays fixed when moving the rig.

## Pick, focus and expose

- `ScreenRay(frame, u, v)` returns the eye and a unit world direction.
  Use normalized viewport coordinates with (0, 0) at the top left.
  `Project(frame, point)` reverses that mapping and returns WebGPU depth
  in Z. Coordinates may lie outside the viewport. Points on or behind
  the eye plane yield `none`.
- `Depth(frame, point)` returns positive axial depth in metres.
  `BlurRadius(frame, depth_m)` gives the thin-lens circle of confusion
  **radius** as a fraction of image width. For a shader, use
  `frame.coc * abs((depth_m - frame.focus_m) / depth_m)`. Multiply by the
  framebuffer width for pixels. The renderer supplies the blur pass.
- `EV100(lens, seconds, iso)` returns the ISO-adjusted exposure value.
  `Exposure(lens, seconds, iso)` returns the relative linear gain
  `2^(lens.exposure_ev - EV100)`. Raising `exposure_ev` one stop doubles
  the gain. Apply it before tone mapping.

## Sample the aperture across several draws

To resolve a near edge against a distant background, render from several points on the lens and average the images in linear light. Start each draw with the same resolved frame.

```kd
let centre = camera.Resolve(shot)
let left = camera.ApertureSample(centre, -0.5f32, 0.0f32)
let right = camera.ApertureSample(centre, 0.5f32, 0.0f32)
guard left.is_some() && right.is_some() else { return 1 }
```

A sample moves the eye and shifts the projection together. The views stay parallel. Points at the focus distance keep their screen positions. Near and far objects shift in opposite directions. At (1, 0), a point at depth `d` moves horizontally by `BlurRadius(centre, d)` times the image width. Lens shift, roll and exposure stay intact.

Use coordinates inside the unit disk. Positive U moves the eye to the camera's right and positive V moves it up. The center gives the original frame. `ApertureSample` returns `none` for a failed resolve, nonfinite coordinates, points outside the disk or offsets that overflow the camera transform.

In a browser, call `camera.applyApertureSample(rig, frame, u, v)` before each draw. It writes the view, projection and eye into the same 68-float array as `camera.applyCamera`. Other uniforms stay intact. Invalid samples throw before the array changes. Use a centered view for picking. When the samples cover the full aperture, turn off any additional lens blur and reset temporal history between independent stills.

## Trace a thin lens in std.render

`render.PackStudioSceneForGpu` accepts the same aperture and focus
units as `render.CameraRay`. For a scene measured in metres, set
`StudioCamera.aperture` to the pupil **diameter** in metres. Divide
the focal length in millimetres by the f-stop and then by 1,000. A
50 mm lens at f/2 has an aperture of 0.025 m. Pass the resolved
`frame.focus_m` as `StudioCamera.focusDist`. Either field set to
zero selects a pinhole. Resolve automatic focus before packing.

The 128-byte scene metadata stores these values as little-endian
`f32` at byte offsets 120 and 124. Use a positive normal `f32` for
each enabled setting. Both `GpuSceneKernelWgsl` and
`CpuReferenceTracePackedScene` sample a disk and aim rays at the
focus plane. Reset the accumulation buffer and frame number after
changing the lens or pose. These rays already include defocus.

## Use the same camera from WebAssembly

The [browser target](WEB_AND_GFX3D.md#link-a-3d-scene-or-camera) includes the camera automatically when you use `camera.createCamera` or `scene.show`. To use the bridge directly from a JavaScript host, build a separate WebAssembly file from the Kuda source root.

```sh
kuda build --target=wasm32 -o rig.wasm stdlib/browser/rig.kd
```

Each module instance owns one Y-up rig. Call `SetLens` with sensor width
and focal length in millimetres, f-stop, focus in metres (0 for automatic),
near and far distances in metres, and width divided by height. Call `Look`
with eye XYZ, target XYZ and roll in radians. Both return 1 on success
and 0 on invalid input.

```js
const { instance } = await WebAssembly.instantiateStreaming(fetch("rig.wasm"))
const e = instance.exports
if (!e.SetLens(36, 50, 2, 0, 0.1, 100, 16 / 9)) throw Error("invalid lens")
if (!e.Look(0, 0, 5, 0, 0, 0, 0)) throw Error("invalid pose")
const [offset, count] = e.CameraData()
const values = new Float32Array(e.memory.buffer, offset, count)
```

The slice uses the same 34 floats as `camera.Write`. It borrows memory until
the next setup or pose call. Copy it to retain the frame. A failed setup or
pose returns an empty slice. `CameraValue(i)` reads a single float or returns
zero for an invalid frame or index.
