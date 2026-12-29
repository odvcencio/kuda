# Selena Post-Processing and Color Grading

Selena provides eight on-demand post-processing and color-grading intrinsics
that emit identically to both WGSL and Metal via `librarySelection` (zero
bytes emitted when unreferenced in a shader). Matching double-precision CPU
reference functions live in [`std.selena`](../stdlib/selena/geometry/post.kd).

| Selena Intrinsic | `std.selena` CPU Reference | Description |
|---|---|---|
| `lumaRec709(rgb: vec3) -> float` | `LumaRec709(rgb: Vec3) -> f64` | Rec. 709 relative luminance (`dot(rgb, vec3(0.2126, 0.7152, 0.0722))`). |
| `bloomSoftKnee(rgb: vec3, threshold: float, knee: float) -> vec3` | `BloomSoftKnee(rgb: Vec3, threshold: f64, knee: f64) -> Vec3` | Smooth quadratic soft-knee bright-pass extraction; clamps negative inputs and guards `knee == 0.0`. |
| `colorGrade(rgb: vec3, exposure: float, contrast: float, saturation: float) -> vec3` | `ColorGrade(rgb: Vec3, exposure: f64, contrast: f64, saturation: f64) -> Vec3` | Stop-based exposure (`exp2(clamp(exposure, -16.0, 16.0))`), contrast around `0.18` mid-grey pivot, and Rec. 709 saturation blend. |
| `vignetteMask(uv: vec2, strength: float, softness: float) -> float` | `VignetteMask(uv: PostUV, strength: f64, softness: f64) -> f64` | Centered radial vignette attenuation in `[0.0, 1.0]`, reaching `1.0 - saturate(strength)` at corners. |
| `chromaticOffset(uv: vec2, center: vec2, strength: float) -> vec2` | `ChromaticOffset(uv: PostUV, center: PostUV, strength: f64) -> PostUV` | Radial cubic chromatic aberration UV offset `(uv - center) * strength * dot(delta, delta)`. |
| `ditherIGN(pixelCoord: vec2) -> float` | `DitherIGN(pixelCoord: PostUV) -> f64` | Interleaved gradient noise in `[0.0, 1.0)` for screen-space debanding. |
| `ditherTriangular(pixelCoord: vec2, amount: float) -> float` | `DitherTriangular(pixelCoord: PostUV, amount: f64) -> f64` | Zero-mean triangular-PDF dither in `[-|amount|, +|amount|]` built from two `ditherIGN` taps. |
| `fxaaLumaWeight(lCenter, lN, lS, lE, lW, edgeThresh, edgeMin, subpix) -> vec2` | `FXAALumaWeight(...) -> PostUV` | Cross-tap FXAA edge classifier and subpixel blend factor `(blendWeight, isHorizontal)`. |

## Examples

Compile and check [`examples/selena/post/fxaa_bloom.sel`](../examples/selena/post/fxaa_bloom.sel)
and [`examples/selena/post/deband_resolve.sel`](../examples/selena/post/deband_resolve.sel):

```sh
kuda selena --check examples/selena/post/fxaa_bloom.sel
kuda selena --wgsl examples/selena/post/fxaa_bloom.sel
kuda selena --metal examples/selena/post/fxaa_bloom.sel
kuda selena --check examples/selena/post/deband_resolve.sel
```

User-defined functions with the same name override the built-in intrinsic
and suppress emission of unused helpers (including transitive `lumaRec709`
when `colorGrade` is overridden).
