# Selena Color Spaces and Tonemapping

Selena provides six on-demand color-space conversion and tonemapping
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
| `rgbToOklab(linearRgb: vec3) -> vec3` | `RGBToOklab(linearRgb: Vec3) -> Vec3` | Bjorn Ottosson linear RGB to OKLab perceptual space conversion. |
| `oklabToRgb(lab: vec3) -> vec3` | `OklabToRGB(lab: Vec3) -> Vec3` | Bjorn Ottosson OKLab to linear RGB inverse conversion. |

## Example

Compile and check [`examples/selena/post/color_spaces.sel`](../examples/selena/post/color_spaces.sel):

```sh
kuda selena --check examples/selena/post/color_spaces.sel
kuda selena --wgsl examples/selena/post/color_spaces.sel
kuda selena --metal examples/selena/post/color_spaces.sel
```

User-defined functions with the same name override the built-in intrinsic
and suppress emission of unused helpers.
