# Selena Color Spaces and Tonemapping

Tone mapping turns light of any brightness into a color that a display can
show. This material maps the light, turns the hue a little and encodes the
result as sRGB:

```selena
material Grade kind screen {
    param exposure: float = 1.6
    param hueShift: float = 0.04
    surface(screen) -> color {
        let light = vec3(screen.uv.x*3.0,screen.uv.y*2.0,0.35)*exposure
        let mapped = toneKhronosPBR(light)
        let hsv = rgbToHsv(mapped)
        let shifted = hsvToRgb(vec3(hsv.x+hueShift,hsv.y,hsv.z))
        return linearToSRGB(shifted)
    }
}
```

Selena has nine functions for tone mapping and color spaces. The compiler
writes a function to the WGSL or Metal output only if your shader calls it.
[`std.selena`](../stdlib/selena/geometry/color.kd) has the same nine functions
for Kuda programs, in double precision.

| Selena function | `std.selena` function | Description |
|---|---|---|
| `linearToSRGB(rgb: vec3) -> vec3` | `LinearToSRGB(rgb: Vec3) -> Vec3` | Encodes linear color as sRGB, with the curve of IEC 61966-2-1. The input is clamped to `[0, 1]`. |
| `srgbToLinear(rgb: vec3) -> vec3` | `SRGBToLinear(rgb: Vec3) -> Vec3` | The inverse of `linearToSRGB`. The input is clamped to `[0, 1]`. |
| `toneACES(linearRgb: vec3) -> vec3` | `ToneACES(linearRgb: Vec3) -> Vec3` | Narkowicz's approximation of the ACES film curve. The result is clamped to `[0, 1]`. |
| `toneReinhard(linearRgb: vec3) -> vec3` | `ToneReinhard(linearRgb: Vec3) -> Vec3` | The Reinhard curve by luminance: `c / (1 + luma)`. It divides all three channels by the same number, so their ratio stays the same. The result is then clamped to `[0, 1]`, which can change the hue of a bright, saturated color. |
| `toneKhronosPBR(linearRgb: vec3) -> vec3` | `ToneKhronosPBR(linearRgb: Vec3) -> Vec3` | The Khronos PBR Neutral curve. It keeps the hue, compresses only bright colors and moves the brightest ones toward white. Negative input counts as `0`; the result is clamped to `[0, 1]`. |
| `rgbToOklab(linearRgb: vec3) -> vec3` | `RGBToOklab(linearRgb: Vec3) -> Vec3` | Linear RGB to Bjorn Ottosson's OKLab, a color space with a lightness close to what people see. Negative input counts as `0`. |
| `oklabToRgb(lab: vec3) -> vec3` | `OklabToRGB(lab: Vec3) -> Vec3` | The inverse of `rgbToOklab`. The result is not clamped. A color that RGB cannot show gives channels below `0` or above `1`. |
| `rgbToHsv(rgb: vec3) -> vec3` | `RGBToHSV(rgb: Vec3) -> Vec3` | RGB, clamped to `[0, 1]`, to hue, saturation and value (`h` in `[0, 1)`, `s` in `[0, 1]`, `v` in `[0, 1]`). |
| `hsvToRgb(hsv: vec3) -> vec3` | `HSVToRGB(hsv: Vec3) -> Vec3` | The inverse of `rgbToHsv`. The hue wraps around at `1`, and the saturation is clamped to `[0, 1]`. A value above `1` gives channels above `1`. |

The tone mapping functions return linear color. For the AgX Punch curve, use
`toneAgX` in Selena or `ToneAgX` in Kuda; see [`SELENA_PBR.md`](SELENA_PBR.md).

## Examples

Compile and check [`examples/selena/post/color_spaces.sel`](../examples/selena/post/color_spaces.sel)
and [`examples/selena/color/agx_grading.sel`](../examples/selena/color/agx_grading.sel):

```sh
kuda selena --check examples/selena/post/color_spaces.sel
kuda selena --wgsl examples/selena/post/color_spaces.sel
kuda selena --metal examples/selena/post/color_spaces.sel
kuda selena --check examples/selena/color/agx_grading.sel
```

If your shader defines a function with one of these names, the compiler uses
yours and leaves out the built-in one and its helpers.
