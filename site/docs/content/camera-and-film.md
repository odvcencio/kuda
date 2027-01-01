# Camera and film

[[toc]]

This chapter covers the camera-to-display pipeline: framing and thin-lens optics in [`std.camera`](/api/std.camera), colorimetry and hero-wavelength spectral transport in [`std.color`](/api/std.color), linear OpenEXR / PNG / APNG encoding in [`std.selena`](/api/std.selena), and Selena's shader-level tone mapping and post-processing intrinsics.

## Frame a subject with `std.camera`

`std.camera` is zero-allocation and requires no capabilities. `camera.Compose(subject)` places the eye 5 m along +Z and 0.6 m above `subject`, aims at it, and focuses there with a 35 mm lens at f/2.8 on a 36 mm sensor (16:9 aspect, clip planes 0.05 m and 1,000 m).

```kuda
pkg main

import (
    std.camera
    std.math3d
)

func main() -> i32 uses /io/stdout:wo {
    let subject = math3d.Vec3f.{ y: 1.5f32 }
    var shot = camera.Default(subject)
    shot.lens.focal_mm = 50.0f32
    shot.lens.aspect = 2560.0f32 / 1440.0f32
    let fitted = camera.Fit(shot, 1.0f32, 0.1f32)
    guard fitted.is_some() else {
        return 1
    }
    let frame = camera.Resolve(fitted.val)
    guard frame.valid else {
        return 1
    }
    var out: [34]f32
    guard camera.Write(frame, out[..]) else {
        return 1
    }
    println("focus {} m, coc {}", out[32], out[33])
    return 0
}
```

```text
focus 5.577349 m, coc 0.002244
```

### Coordinate conventions and `camera.Write` layout

- Right-handed world with +Y up; the camera looks down local −Z.
- `view` and `projection` are column-major `math3d.Mat4f` matrices acting on column vectors (`projection * view * position`).
- WebGPU clip depth runs from `0` at the near plane to `1` at the far plane.
- `lens.shift_x` and `lens.shift_y` shift the projected optical center in normalized device coordinates (+Y up). Positive `roll` follows the right-hand rule around forward.
- `camera.Write(frame, out[..])` writes exactly 34 `f32` values:

| Indices | Contents |
| --- | --- |
| `0..15` | Column-major view matrix |
| `16..31` | Column-major projection matrix (`[0, 1]` WebGPU depth) |
| `32` | Focus distance in metres |
| `33` | Thin-lens blur radius coefficient (`coc`) |

`Resolve` fails closed (`valid == false`, zeroed frame) for degenerate views, non-finite parameters, nonpositive sensor width, focal length, f-stop, or aspect, unordered/nonpositive clip planes, or focus at or inside the focal length.

### Camera moves, picking, focus, and exposure

| Function | Behavior |
| --- | --- |
| `Fit(c, radius_m, padding)` | Sets eye distance to fit a sphere centered on `target` (`padding` in `[0, 1)`) |
| `Orbit(c, azimuth, elevation)` | Rotates around `target` at constant distance (radians) |
| `Dolly(c, distance_m)` | Moves along sight line to an absolute distance |
| `DollyZoom(c, distance_m)` | Adjusts focal length alongside distance to keep subject plane scale fixed |
| `Move(c, eye, target, t)` | Smoothly eases eye and target over `t` in `[0, 1]` |
| `Follow(c, subject, lambda, seconds)` | Exponentially tracks a moving subject (`lambda` in `1/s`) |
| `FocusAt(c, point)` | Sets manual focus to the point's forward axial depth |
| `RackFocus(c, end_m, t)` | Eases focus in reciprocal metres over `t` in `[0, 1]` |
| `ScreenRay(frame, u, v)` | Returns eye origin and unit direction (`(0, 0)` is top-left) |
| `Project(frame, point)` | Reverses `ScreenRay` with WebGPU depth in `Z` (`none` if behind eye plane) |
| `Depth(frame, point)` | Returns positive axial depth in metres |
| `BlurRadius(frame, depth_m)` | Circle-of-confusion **radius** as a fraction of image width (`frame.coc * abs((depth_m - frame.focus_m) / depth_m)`) |
| `EV100(lens, seconds, iso)` | ISO-adjusted exposure value |
| `Exposure(lens, seconds, iso)` | Relative linear gain `2^(lens.exposure_ev - EV100)` |

### Thin-lens defocus in `std.render`

For `render.PackStudioSceneForGpu` and `render.CameraRay`, set `StudioCamera.aperture` to the **pupil diameter** in metres:

`aperture_m = focal_mm / f_stop / 1000.0`

A 50 mm lens at f/2 has `aperture = 0.025` m. Pass resolved `frame.focus_m` as `StudioCamera.focusDist`. Zero in either field selects a pinhole. The 128-byte scene metadata stores aperture and focus distance as little-endian `f32` at byte offsets `120` and `124`.

### WebAssembly camera bridge

Browser builds using `camera.createCamera` or `scene.show` bundle the camera automatically. To drive it directly from JavaScript, compile [`stdlib/browser/rig.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/browser/rig.kd):

```sh
kuda build --target=wasm32 -o rig.wasm stdlib/browser/rig.kd
```

Exports: `SetLens(sensorMm, focalMm, fStop, focusM, nearM, farM, aspect)` (1 on success, 0 on invalid), `Look(eyeX, eyeY, eyeZ, targetX, targetY, targetZ, rollRad)`, `CameraData()` returning `(offset, count)` of the same 34 floats (borrowed until next call — copy to retain), and `CameraValue(i)`.

## Colorimetry and spectral math (`std.color`)

[`std.color`](/api/std.color) provides exact chromaticity-derived matrices, CIE 1931 2-degree colorimetry, D65/D60 white points, Bradford chromatic adaptation, CIELAB, hero-wavelength spectral transport, and Abbe-Cauchy dispersion:

| Group | Functions |
| --- | --- |
| White points & matrices | `WhiteD65`, `WhiteD60`, `Mul3x3`, `Mul3x3Vec`, `Invert3x3`, `BradfordAdapt` |
| Gamut conversions | `XyzToACEScg` / `ACEScgToXyz`, `XyzToAP0` / `AP0ToXyz`, `XyzToRec709` / `Rec709ToXyz`, `XyzToRec2020` / `Rec2020ToXyz` |
| Direct RGB bridges | `Rec709ToACEScg` / `ACEScgToRec709`, `ACEScgToRec2020` / `Rec2020ToACEScg`, `Rec709ToRec2020` / `Rec2020ToRec709` |
| Perceptual color | `XyzToLabD65`, `LabD65ToXyz` (paired with `std.imageqa.DeltaE00`) |
| Hero-wavelength spectral | `CieXyzAt(lambdaNm)`, `SampleVisibleWavelengths(u)`, `CollapseToHero(&mut w)`, `SpectrumToXyz`, `SpectrumToACEScg`, `AbbeCauchyIOR(iorD, abbeVd, lambdaNm)` |

## Resolve a linear film to EXR, PNG, and APNG

Keep floating-point OpenEXR as your scene-linear master (preserving highlights above `1.0` and omitting display grading), and use `EncodePng`, `EncodePngRGBA8`, or `EncodeApngFrameRGBA8` for display proofs, data textures, or animations.

### Encode both EXR and PNG from one linear buffer

```kuda
pkg main

import std.selena as film

func main() -> i32 uses /io/stdout:wo {
    let channels = ["A", "B", "G", "R"]
    let pixels = [1.0f32, 0.08, 0.55, 3.2, 0.5, 0.2, 0.5, 0.1]
    let options = film.FilmOptions.{
        depth: 16, alpha: true, reverse: true, exposure: 0.0, filmic: true,
    }
    var master: [379]u8
    var proof: [158]u8
    let a = film.EncodeExr(2, 1, channels[..], pixels[..], master[..])
    let b = film.EncodePng(2, 1, options, pixels[..], proof[..])
    guard a != 0 && b != 0 else {
        return 1
    }
    println("EXR {} bytes, PNG {} bytes", a, b)
    return 0
}
```

```text
EXR 379 bytes, PNG 158 bytes
```

Call `ExrSize(width, height, channels[..])` and `PngSize(width, height, options)` first for dynamic sizes. For `EncodePng`, input is interleaved top-down straight-alpha `f32` in scene-linear Rec.709 (D65):

| `alpha` | `reverse` | Input order | PNG order |
| --- | --- | --- | --- |
| `false` | `false` | `R G B` | `RGB` |
| `true` | `false` | `R G B A` | `RGBA` |
| `false` | `true` | `B G R` | `RGB` |
| `true` | `true` | `A B G R` | `RGBA` |

- **Data maps** (`data: true`): skips sRGB transfer and color metadata chunks (saving 73 bytes). Keep `exposure: 0` and `filmic: false` — conflicting options return `0`.
- **Exposure and filmic curve**: `exposure` is in stops (`+1` doubles linear RGB, `−1` halves). With `filmic: false`, channels clip at `1.0`. With `filmic: true`, peak RGB `p` stays unchanged up to `0.5` and compresses to `1 - 0.25 / p` above `0.5`, preserving channel ratios.
- **Deterministic sizes**: stored DEFLATE blocks keep output size predictable (a 1200 × 1500 RGBA frame is 7,202,186 bytes at 8-bit and 14,402,736 bytes at 16-bit). Color PNGs embed `sRGB`, `gAMA`, and `cHRM` chunks.

### Capture a linear HDR pass on Metal or WebGPU

- **WebGPU:** Build a graph with `--accumulate <pass>` and select **Save EXR** once sampling settles (`data-exposure="ready"`). The player reads back the accumulated `rgba16float` target once as uncompressed B, G, R HALF scanlines (no alpha, no display grade). Limits: 8192 px per side and device buffer limit.
- **Metal:** Call `selena.RenderGraphTexture(program, data, frame, inputs, "beauty", raw, feedback)` to read an internal `rgba16float` attachment (8 bytes/pixel, little-endian RGBA half-float), then convert with `selena.UnpackRGBA16Float(raw, true, bgr)` and encode with `EncodeExr`. Validate without a GPU using `CheckGraphTexture`. See [`docs/SELENA_FILM.md`](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_FILM.md#capture-a-linear-hdr-pass-on-metal).

### Display-ready RGBA8 and animated PNG (APNG)

When a shader already wrote sRGB RGBA8 bytes, skip float conversion with `EncodePngRGBA8(width, height, rgba, out)`. To stream an animation into one file while reusing a single output buffer, use `ApngOptions` and `EncodeApngFrameRGBA8`:

```kuda no_check
// Streaming APNG snippet: size buffer once for frame 0, then append part[..n] per frame.
let clip = selena.ApngOptions.{ frames: 72, delayNumerator: 1, delayDenominator: 24 }
let needed = selena.ApngFrameSize(width, height, clip, 0)
let n = selena.EncodeApngFrameRGBA8(width, height, clip, frame, rgba, part)
```

Frame 0 writes the header; the last frame closes the file. Set `plays: 0` to loop infinitely. See [`examples/selena/metal/loop.kd`](https://github.com/odvcencio/kuda/blob/main/examples/selena/metal/loop.kd).

## Selena color spaces and tone mapping

Selena emits a color or tone-mapping helper into WGSL or Metal only when your shader calls it. If your shader defines its own function with the same name, yours replaces the built-in and its helpers.

| Selena function | `std.selena` (`f64`) | Description |
| --- | --- | --- |
| `linearToSRGB(rgb)` | `LinearToSRGB(rgb)` | IEC 61966-2-1 linear → sRGB (clamped to `[0, 1]`) |
| `srgbToLinear(rgb)` | `SRGBToLinear(rgb)` | Inverse of `linearToSRGB` (clamped to `[0, 1]`) |
| `toneACES(linearRgb)` | `ToneACES(linearRgb)` | Narkowicz ACES filmic approximation (clamped to `[0, 1]`) |
| `toneReinhard(linearRgb)` | `ToneReinhard(linearRgb)` | Luminance Reinhard `c / (1 + luma)` (clamped to `[0, 1]`) |
| `toneKhronosPBR(linearRgb)` | `ToneKhronosPBR(linearRgb)` | Khronos PBR Neutral curve (preserves hue, desaturates highlights) |
| `toneAgX(linearRgb)` | `ToneAgX(linearRgb)` | Troy Sobotka's AgX with the "Punch" look |
| `rgbToOklab(linearRgb)` | `RGBToOklab(linearRgb)` | Linear RGB → Bjorn Ottosson's perceptual OKLab |
| `oklabToRgb(lab)` | `OklabToRGB(lab)` | Inverse OKLab (unclamped; out-of-gamut colors fall outside `[0, 1]`) |
| `rgbToHsv(rgb)` | `RGBToHSV(rgb)` | RGB (`[0, 1]`) → HSV (`h` in `[0, 1)`) |
| `hsvToRgb(hsv)` | `HSVToRGB(hsv)` | Inverse HSV (`h` wraps at 1; `v > 1` stays above 1) |

Test the shaders from the repository root:

```sh
kuda selena --check examples/selena/post/color_spaces.sel
kuda selena --wgsl examples/selena/post/color_spaces.sel
kuda selena --metal examples/selena/post/color_spaces.sel
kuda selena --check examples/selena/color/agx_grading.sel
```

## Selena post-processing intrinsics

Eight dead-code-eliminated intrinsics finish linear HDR images into display-ready frames:

```selena
material Finish kind screen {
    param exposure: float = 0.25
    surface(screen) -> color {
        let light = vec3(screen.uv.x * 3.0, screen.uv.y * 2.0, 0.35)
        let bright = bloomSoftKnee(light, 0.85, 0.35)
        let graded = colorGrade(light + bright * 0.3, exposure, 1.1, 1.05)
        let framed = graded * vignetteMask(screen.uv, 0.4, 0.5)
        let grain = ditherTriangular(screen.fragCoord.xy, 1.0 / 255.0)
        return linearToSRGB(toneKhronosPBR(framed)) + vec3(grain)
    }
}
```

| Selena function | `std.selena` (`f64`) | Behavior |
| --- | --- | --- |
| `lumaRec709(rgb)` | `LumaRec709(rgb)` | `dot(rgb, vec3(0.2126, 0.7152, 0.0722))` |
| `bloomSoftKnee(rgb, threshold, knee)` | `BloomSoftKnee(...)` | Parabolic bright-pass starting at `threshold - knee` (blur in its own pass) |
| `colorGrade(rgb, exposure, contrast, saturation)` | `ColorGrade(...)` | Stops exposure (`clamp(-16, 16)`), contrast around `0.18`, saturation around Rec.709 luma |
| `vignetteMask(uv, strength, softness)` | `VignetteMask(...)` | `1.0` at center falling to `~1.0 - saturate(strength)` at corners |
| `chromaticOffset(uv, center, strength)` | `ChromaticOffset(...)` | Cubic radial fringe offset `delta * strength * dot(delta, delta)` |
| `ditherIGN(pixelCoord)` | `DitherIGN(...)` | Interleaved gradient noise in `[0, 1)` |
| `ditherTriangular(pixelCoord, amount)` | `DitherTriangular(...)` | Difference of two `ditherIGN` values in `[-abs(amount), abs(amount)]` |
| `fxaaLumaWeight(lC, lN, lS, lE, lW, edgeThresh, edgeMin, subpix)` | `FXAALumaWeight(...)` | Returns `(blendWeight, isHorizontal)` from center + 4 neighbor luminances |

Compile and inspect the examples:

```sh
kuda selena --check examples/selena/post/fxaa_bloom.sel
kuda selena --check examples/selena/post/deband_resolve.sel
```

## Related chapters

- [3D scenes hub](/docs/scene3d) — full 3D stack overview
- [Selena pass graphs](/docs/selena-graphs) — progressive lens exposure and multi-pass HDR resolve
- [Selena materials and volumes](/docs/selena-materials) — PBR, GGX, fibers, volumes, and OpenPBR
- [Selena ray tracing](/docs/selena-raytracing) — thin-lens ray generation and `std.render`
