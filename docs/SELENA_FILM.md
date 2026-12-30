# Resolve a linear film to PNG

`std.selena` turns rendered pixels into image files. Keep the floating-point
OpenEXR as your linear master. Use
`std.selena.EncodePng` for an sRGB proof, a transparent layer or a
16-bit image for editing. Both encoders can read the same pixel buffer.

## Save a WebGPU still

Build the [WebGPU lens example](SELENA_GRAPHS.md#focus-a-still-in-webgpu),
select **Lens** and wait for the sample count to say **ready**. Select
**Save EXR** to download `selena.exr`. The player copies the completed
linear target once. Saving does not render another frame.

The file stores uncompressed B, G and R scanlines as 16-bit floating-point
samples (HALF). Values above 1 survive. The file omits alpha, row padding
and the display grade. Its dimensions come from the accumulated texture.
Parallax exports 1536 × 1536 even when the canvas is smaller. The Kuda
encoder rejects nonfinite components. The readback must fit the device's
buffer limit and each side must fit 8192 pixels.

## Capture a linear HDR pass on Metal

For a working example, run
`kuda run examples/selena/stream -- --exr flight.exr 24 8` on Apple Silicon.
[Parallax](SELENA_GRAPHS.md#export-an-ungraded-frame) integrates eight
shutter samples before encoding the frame.

Keep the scene in an internal `rgba16float` target named `beauty`. Write
linear RGB to it, then tone map it in a separate pass for the display.
With `std.selena` imported as `film`, the following code reads the target
and stores its BGR channels as floating-point OpenEXR samples.

```kuda
func capture(program: &film.NativeGraph, data: []u8, frame: &film.GraphFrame,
    inputs: []film.GraphBinding, width: usize, height: usize,
    mut raw: []mut u8, mut bgr: []mut f32, mut master: []mut u8) -> !usize uses /gpu:rw {
    let channels = ["B", "G", "R"]
    let size = film.ExrSize(width, height, channels[..])
    if size == 0 || master.len < size || raw.len != width * height * 8 ||
       bgr.len != width * height * 3 { fail 22 }
    var feedback: [64]u8
    film.RenderGraphTexture(program, data, frame, inputs, "beauty", raw, feedback[..0])?
    if !film.UnpackRGBA16Float(raw, true, bgr) { fail 22 }
    let n = film.EncodeExr(width, height, channels[..], bgr, master)
    if n != size { fail 22 }
    return n
}
```

Use the target's dimensions, which may differ from the display size.
Reserve separate buffers. Rows start at the top left and contain eight
bytes per pixel in little-endian RGBA half-float order. The unpacker
takes three or four floats per pixel. Pass `false` for RGB or RGBA, or
`true` for BGR or ABGR. It rejects nonfinite input before writing any
pixels. Negative values and highlights above 1 survive the conversion.

Use `feedback[..]` in place of `feedback[..0]` to collect a declared
64-byte feedback buffer from the same submission. To validate the
request without a GPU, pass the target name and the two byte lengths
to `CheckGraphTexture`. Both calls require a single frame, with
`captureAll` disabled. The requested attachment must still hold its
own data at the end of the active passes. If a later pass overwrites
the same physical slot, capture the final output instead.

The [Metal graph tests](../examples/selena/graph_tests/main.kd) show an
executable example with different texture and viewport sizes.

## Focus a ray and a raster camera

Use the same units for the pupil radius, the camera position and the
distance to the focus plane. Here a 32.04 mm lens at f/1.2 has a radius
of 0.01335 meters. Divide the focal length by twice the f-number.

```kuda
let xi = film.Sample2D(0, sampleIndex, 0)
let lens = film.SampleLens(2.78, 0.01335, xi)
let ray = film.FocusedCameraRay(eye, uv, right, up, forward, 1.0 / 1.78, 1.0, lens)
```

Check `ray.valid` before tracing from `ray.origin` along `ray.direction`.
The three camera axes must be perpendicular. UV starts at the top left.
The last two numbers before `lens` are the tangent of half the vertical
field of view and the aspect ratio. A zero pupil radius returns the
original pinhole direction.

For rasterization, use `lens.pupil` as the camera-plane offset and
`lens.slope` as the projection correction. For a point `p` in camera
space with positive forward depth, project
`(p.xy - pupil) / p.z + slope` before applying the focal scale. At the
focus distance the two lens terms cancel. Keep the depth test and use
the displaced eye for highlights. [Parallax](SELENA_GRAPHS.md#focus-through-an-aperture)
shows how to add subpixel offsets and keep the whole aperture inside
the culling bounds.

## Resolve one frame twice

This example keeps highlights above 1 in the EXR. The PNG compresses the
highlights smoothly and has 16 bits per channel. The second pixel has 50%
coverage.

```kd
pkg proof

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
    guard a != 0 && b != 0 else { return 1; }
    println("EXR {} bytes, PNG {} bytes", a, b)
    return 0
}
```

```text
EXR 379 bytes, PNG 158 bytes
```

Save `master[..a]` and `proof[..b]` to separate files. For larger frames,
call `ExrSize(width, height, channels[..])` and
`PngSize(width, height, options)` before reserving the output buffers.
Use a destination distinct from the input. You can reuse it for the
second format after saving the first file.

## Save a display-ready GPU frame

Use `EncodePngRGBA8` when the final shader already wrote sRGB codes to
an RGBA8 target. Supply tightly packed rows from the top left, with
straight alpha. The encoder copies all four bytes of each pixel,
including RGB at zero coverage, and marks the file as sRGB.

```kd
pkg readback

import std.selena as film

func main() -> i32 uses /io/stdout:wo {
    let rgba = [12u8, 34, 56, 0, 167, 211, 245, 255]
    let options = film.FilmOptions.{ depth: 8, alpha: true }
    var png: [150]u8
    let n = film.EncodePngRGBA8(2, 1, rgba[..], png[..])
    guard n > 0 && n == film.PngSize(2, 1, options) else { return 1; }
    println("RGBA frame {} bytes", n)
    return 0
}
```

Reserve a separate destination with `PngSize` and the options above.
This path skips the intermediate float buffer and the color transform.
For a linear frame, use `EncodePng` to apply the sRGB transfer curve.

## Stream a sequence of GPU frames

`EncodeApngFrameRGBA8` accepts the same display-ready bytes as
`EncodePngRGBA8`. It writes one part of an
[animated PNG](https://www.w3.org/TR/png-3/#11acTL). You can reuse a
single output buffer for a long animation.

```kd
let clip = selena.ApngOptions.{ frames: 72, delayNumerator: 1, delayDenominator: 24 }
let needed = selena.ApngFrameSize(width, height, clip, frame)
let n = selena.EncodeApngFrameRGBA8(width, height, clip, frame, rgba, part)
```

1. Set the total number of frames and the time per frame in seconds.
   Both terms of the fraction must be positive. For 29.97 fps, use
   `1001` and `30000`. Set `plays` to the number of plays or leave it
   zero for an infinite loop.
2. Pass each full frame in order, starting at zero. Keep the dimensions
   and options fixed. A zero size or result signals invalid inputs.
   Use separate source and destination buffers.
3. Append exactly `part[..n]` for each frame to one new file. The first
   part includes the header. The last part closes the file. A reader
   that displays only still PNGs sees the first frame.

The first part needs the most space. Size the buffer with
`ApngFrameSize(width, height, clip, 0)`. Each frame replaces all pixels,
including transparent ones. The encoder uses stored DEFLATE blocks, so
allow a little over four bytes per pixel per frame on disk.

See [the Metal program](../examples/selena/metal/loop.kd) for a complete
example that writes one frame at a time from a batch of GPU captures.

## Select the input order

Supply interleaved `f32` samples in rows from top to bottom, starting at
the upper left. For a color image, use scene-linear RGB with Rec.709
primaries and a D65 white point. Convert other primaries before export.

| `alpha` | `reverse` | Input | PNG |
| --- | --- | --- | --- |
| false | false | R G B | RGB |
| true | false | R G B A | RGBA |
| false | true | B G R | RGB |
| true | true | A B G R | RGBA |

Use `reverse: true` for the alphabetically ordered channel names in the
example. Supply straight alpha: if your RGB values are already multiplied
by alpha, divide them by alpha first.
The resolver clamps alpha to [0, 1] and preserves color at zero coverage.

## Store material maps

Set `data: true` for roughness, metallic, occlusion, normal or
displacement textures. This example packs occlusion, roughness and
metalness into one RGB texel.

```kd
pkg material

import std.selena as film

func main() -> i32 uses /io/stdout:wo {
    let channels = [1.0f32, 0.5, 0.0]
    let options = film.FilmOptions.{ depth: 8, data: true }
    var map: [72]u8
    let bytes = film.EncodePng(1, 1, options, channels[..], map[..])
    guard bytes == map.len else { return 1; }
    println("Material map {} bytes", bytes)
    return 0
}
```

Data mode clamps each channel to [0, 1] and rounds directly. A value
of 0.5 becomes 128 at 8 bits or 32,768 at 16 bits. Map a signed
normal component `n` to `0.5 * n + 0.5` first. The fourth channel
stays independent, even when it is zero. Channel order follows the
same table as color images.

Keep `exposure` at zero and `filmic` off. Both PNG functions return
zero for conflicting options. Data maps omit the sRGB transfer curve
and the three color chunks, saving 73 bytes. Select a linear texture
format in your renderer to read these values directly.

## Control highlights in color images

Set `exposure` in stops. One stop doubles linear RGB. A value of −1 halves
it. Negative channel values become zero. Alpha is independent of exposure.

- With `filmic: false`, each RGB channel clips at 1.
- With `filmic: true`, the peak RGB value `p` is unchanged up to 0.5.
  Above 0.5 the peak becomes `1 − 0.25 / p`. The resolver multiplies all
  three channels by the same factor, preserving their ratios. A peak of
  1 maps to 0.75 and a peak of 4 maps to 0.9375 in display-linear space.

The resolver then applies the [sRGB transfer function](https://www.w3.org/TR/css-color-4/#color-conversion-code)
to RGB and rounds to the nearest code. Set `depth` to 8 or 16. A 16-bit
PNG has finer display-referred steps. Keep the EXR for further lighting
adjustments, compositing and recovering unclipped scene values.

## Budget memory

PNG functions return a byte count, or zero on failure. The encoder
rejects unsupported depths, zero dimensions, nonfinite values, mismatched
sample counts and short destinations before writing. The encoded zlib
stream must fit in one PNG chunk of at most 2,147,483,647 bytes.

For a 1200 × 1500 RGBA frame, supply 7,200,000 `f32` samples. The exact
output sizes are 7,202,186 bytes at 8 bits and 14,402,736 bytes at
16 bits. The encoder uses the destination for temporary scan lines.

Color files include [PNG sRGB, gAMA and cHRM metadata](https://www.w3.org/TR/png-3/#11sRGB).
Both modes use one IDAT and big-endian 16-bit samples when requested. Stored
[DEFLATE blocks](https://www.rfc-editor.org/rfc/rfc1951#section-3.2.4)
make the output size deterministic and keep it close to the raw byte
count. Each chunk carries a CRC-32 and the [zlib stream](https://www.rfc-editor.org/rfc/rfc1950)
carries an Adler-32 checksum.
