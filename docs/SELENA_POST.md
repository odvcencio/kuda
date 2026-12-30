# Selena Post-Processing and Color Grading

These functions finish a rendered image. This material takes linear light, adds
bloom, grades the color, darkens the corners and adds a little noise against
visible steps in a gradient:

```selena
material Finish kind screen {
    param exposure: float = 0.25
    surface(screen) -> color {
        let light = vec3(screen.uv.x*3.0,screen.uv.y*2.0,0.35)
        let bright = bloomSoftKnee(light,0.85,0.35)
        let graded = colorGrade(light+bright*0.3,exposure,1.1,1.05)
        let framed = graded*vignetteMask(screen.uv,0.4,0.5)
        let grain = ditherTriangular(screen.fragCoord.xy,1.0/255.0)
        return linearToSRGB(toneKhronosPBR(framed))+vec3(grain)
    }
}
```

`bloomSoftKnee` gives the bright part of one pixel. For a glow around bright
areas, blur that part in a pass of its own. The page
[Selena Color Spaces and Tonemapping](SELENA_COLOR.md) describes
`toneKhronosPBR` and `linearToSRGB`.

Selena has eight functions for this work. The compiler writes a function to
the WGSL or Metal output only if your shader calls it.
[`std.selena`](../stdlib/selena/geometry/post.kd) has the same eight functions
for Kuda programs, in double precision. `PostUV` holds two `f64` values, `x`
and `y`.

| Selena function | `std.selena` function | Description |
|---|---|---|
| `lumaRec709(rgb: vec3) -> float` | `LumaRec709(rgb: Vec3) -> f64` | Relative luminance with the Rec. 709 weights: `dot(rgb, vec3(0.2126, 0.7152, 0.0722))`. |
| `bloomSoftKnee(rgb: vec3, threshold: float, knee: float) -> vec3` | `BloomSoftKnee(rgb: Vec3, threshold: f64, knee: f64) -> Vec3` | The part of a color that is brighter than `threshold`. The largest channel counts as the brightness. The result starts at `threshold - knee` and grows as a parabola up to `threshold + knee`, so there is no hard edge. A `knee` of `0.0` gives a hard edge. Negative input counts as `0`. |
| `colorGrade(rgb: vec3, exposure: float, contrast: float, saturation: float) -> vec3` | `ColorGrade(rgb: Vec3, exposure: f64, contrast: f64, saturation: f64) -> Vec3` | Exposure in stops (`exp2(clamp(exposure, -16.0, 16.0))`), then contrast around middle gray (`0.18`), then saturation as a blend with the Rec. 709 luminance. |
| `vignetteMask(uv: vec2, strength: float, softness: float) -> float` | `VignetteMask(uv: PostUV, strength: f64, softness: f64) -> f64` | A factor that darkens the corners. It is `1.0` in the center and falls to about `1.0 - saturate(strength)` in the corners, for a `softness` of `0.01` or more. A larger `softness` starts the fall closer to the center. |
| `chromaticOffset(uv: vec2, center: vec2, strength: float) -> vec2` | `ChromaticOffset(uv: PostUV, center: PostUV, strength: f64) -> PostUV` | The offset for a color fringe that grows with the third power of the distance: `delta * strength * dot(delta, delta)`, with `delta = uv - center`. Add it to `uv` for one channel. |
| `ditherIGN(pixelCoord: vec2) -> float` | `DitherIGN(pixelCoord: PostUV) -> f64` | Interleaved gradient noise in `[0.0, 1.0)`: a fixed pattern that depends only on the pixel. |
| `ditherTriangular(pixelCoord: vec2, amount: float) -> float` | `DitherTriangular(pixelCoord: PostUV, amount: f64) -> f64` | Noise between `-abs(amount)` and `abs(amount)`: the difference of two `ditherIGN` values, so values near zero are the most frequent. |
| `fxaaLumaWeight(lCenter, lN, lS, lE, lW, edgeThresh, edgeMin, subpix) -> vec2` | `FXAALumaWeight(...) -> PostUV` | Finds an edge from the luminance of a pixel and its four neighbors, for antialiasing (FXAA). `x` is the blend weight. `y` is `1.0` for a horizontal edge and `0.0` for a vertical one. Both are `0.0` where there is no edge. All eight arguments are `float` in Selena and `f64` in Kuda. |

## Examples

Compile and check [`examples/selena/post/fxaa_bloom.sel`](../examples/selena/post/fxaa_bloom.sel)
and [`examples/selena/post/deband_resolve.sel`](../examples/selena/post/deband_resolve.sel):

```sh
kuda selena --check examples/selena/post/fxaa_bloom.sel
kuda selena --wgsl examples/selena/post/fxaa_bloom.sel
kuda selena --metal examples/selena/post/fxaa_bloom.sel
kuda selena --check examples/selena/post/deband_resolve.sel
```

If your shader defines a function with one of these names, the compiler uses
yours and leaves out the built-in one and its helpers. For example, your own
`colorGrade` also removes the built-in `lumaRec709`, unless the shader calls it
elsewhere.
