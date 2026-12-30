# Selena Color Spaces and Tonemapping

Selena provides nine on-demand color-space conversion and tonemapping
intrinsics that emit identically to both WGSL and Metal via
`librarySelection` (zero bytes emitted when unreferenced in a shader).
Matching double-precision CPU reference functions live in
[`std.selena`](../stdlib/selena/geometry/color.kd).

| Selena Intrinsic | `std.selena` CPU Reference | Description |
|---|---|---|
| `linearToSRGB(rgb: vec3) -> vec3` | `LinearToSRGB(rgb: Vec3) -> Vec3` | IEC 61966-2-1 piecewise linear-to-sRGB transfer function (clamped `[0, 1]`). |
| `srgbToLinear(rgb: vec3) -> vec3` | `SRGBToLinear(rgb: Vec3) -> Vec3` | IEC 61966-2-1 piecewise sRGB-to-linear inverse transfer function (clamped `[0, 1]`). |
| `toneACES(linearRgb: vec3) -> vec3` | `ToneACES(linearRgb: Vec3) -> Vec3` | Narkowicz ACES filmic approximation clamped to `[0, 1]`. |
| `toneReinhard(linearRgb: vec3) -> vec3` | `ToneReinhard(linearRgb: Vec3) -> Vec3` | Luminance-preserving Reinhard operator (`c / (1 + luma)`). |
| `toneKhronosPBR(linearRgb: vec3) -> vec3` | `ToneKhronosPBR(linearRgb: Vec3) -> Vec3` | Khronos PBR Neutral tone mapper preserving midtone hue with smooth HDR roll-off. Negative input counts as `0`; the result is clamped to `[0, 1]`. |
| `rgbToOklab(linearRgb: vec3) -> vec3` | `RGBToOklab(linearRgb: Vec3) -> Vec3` | Bjorn Ottosson linear RGB to OKLab perceptual space conversion. |
| `oklabToRgb(lab: vec3) -> vec3` | `OklabToRGB(lab: Vec3) -> Vec3` | Bjorn Ottosson OKLab to linear RGB inverse conversion. |
| `rgbToHsv(rgb: vec3) -> vec3` | `RGBToHSV(rgb: Vec3) -> Vec3` | Clamped `[0, 1]` RGB to HSV (`h` in `[0, 1)`, `s` in `[0, 1]`, `v` in `[0, 1]`). |
| `hsvToRgb(hsv: vec3) -> vec3` | `HSVToRGB(hsv: Vec3) -> Vec3` | Branchless HSV-to-RGB inverse with wrapped hue. |

For filmic AgX Punch tonemapping, use the existing `toneAgX` / `ToneAgX` intrinsic documented in [`SELENA_PBR.md`](SELENA_PBR.md).

## Examples

Compile and check [`examples/selena/post/color_spaces.sel`](../examples/selena/post/color_spaces.sel)
and [`examples/selena/color/agx_grading.sel`](../examples/selena/color/agx_grading.sel):

```sh
kuda selena --check examples/selena/post/color_spaces.sel
kuda selena --wgsl examples/selena/post/color_spaces.sel
kuda selena --metal examples/selena/post/color_spaces.sel
kuda selena --check examples/selena/color/agx_grading.sel
```

User-defined functions with the same name override the built-in intrinsic
and suppress emission of unused helpers.
