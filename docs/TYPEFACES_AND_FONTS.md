# Kuda Native Font Engine & `.kdfont` Architecture

This document defines the architecture, module boundaries, binary formats, and
closed-loop agent workbench for authoring, transforming, subsetting, linting,
and delivering typefaces in pure Kuda.

## 1. Repository Boundaries

| Layer | Owner | Responsibilities |
| --- | --- | --- |
| Parsing, shaping, layout, SDF/MSDF | `x.textlayout` (`x/textlayout.kd`) | SFNT/TTF parser, `cmap` (4/12), `hmtx`, `kern`/`GPOS`, `GSUB` ligatures, line breaking, shelf-packed glyph atlas, SDF/MSDF rasterizer. Zero globals, zero heap allocations. |
| Authoring, encoding, subsetting, linting, specimen | `x.font` (`x/font.kd`) | Two-layer `.kdfont` IR (`ParametricDNA` + direct contour overrides), procedural ASCII glyph synthesis, TTF decompile/fork/transform, deterministic TTF & WOFF1 codecs, composite-safe `SubsetTTF`, `KF001`–`KF009` linter, SVG specimen proof sheets. |
| CLI & MCP workbench | `kudac/standalone/font.kd`, `kudac/mcp.kd` | `kuda font <inspect\|lint\|specimen\|build\|subset\|decompile>` and MCP tools (`kuda_font_lint`, `kuda_font_specimen`, `kuda_api` topic `"font"`). |
| Web delivery & 3D/HUD MSDF | `odvcencio/shimu` (`web/font`, `scene3d/text`, `scene3d/shaders/text_msdf.sel`) | Sanitized `@font-face` / preload emitter, `unicode-range` codepoint collector, GPU MSDF quad builder, Selena MSDF fragment shader. |

## 2. Two-Layer `.kdfont` Authoring IR

A `.kdfont` file is a deterministic, line-oriented plain-text font source with
two composable layers:

1. **Parametric DNA (`[dna]` + `axis` lines)**: compact typographic design
   space — `units_per_em`, `ascender`, `descender`, `line_gap`, `cap_height`,
   `x_height`, `overshoot`, `italic_angle`, `stem_weight`, `contrast`,
   `pen_angle`, `superellipse_n`, `corner_radius`, `ink_trap`, `serif_style`
   (`0` none, `1` slab, `2` bracketed, `3` wedge), `serif_length`, `tracking`,
   `mono_advance`, and variable axis ranges (`axis <tag> <min> <def> <max>` for
   `wght`, `wdth`, `opsz`, `slnt`, or custom 4-char tags).
2. **Direct Contours & Overrides (`[glyph <cp> <adv>]`, `kern`, `ligature`)**:
   explicit TrueType quadratic contours (`M`/`L`/`Q`/`Z` with on-curve flags),
   Unicode or PUA brand glyphs, custom kerning pairs (`kern <lcp> <rcp> <val>`),
   and ligature rules (`ligature <cp1> <cp2> <out_cp>`) that layer cleanly over
   generated procedural outlines or decompiled `.ttf` faces.

Parsing a `.kdfont` file regenerates baseline printable ASCII (`0x20`–`0x7E`)
from its `ParametricDNA` when present, then applies every explicit override,
kerning pair, and ligature rule in deterministic order. Decompiled faces emit
`procedural 0` inside `[dna]` so metrics and transformed parameters round-trip
without regenerating procedural ASCII outlines.

## 3. Binary Codecs & Future Roadmap

### Phase 1 (Implemented)
- **SFNT / TrueType (`EncodeTTF`)**: deterministic tag-sorted, 4-byte-aligned
  binary with `OS/2`, `cmap` (Format 4 + Format 12), `glyf`, `head` (exact
  `checkSumAdjustment = 0xB1B0AFBA - sum`), `hhea`, `hmtx`, sorted `kern`
  (Format 0), `loca` (format 1 long offsets), `maxp` (v1.0), `name`
  (Platform 1 Mac Roman + Platform 3 UTF-16BE), and `post` (v3.0). Every
  emitted `.ttf` round-trips cleanly through `x.textlayout.ParseFont` →
  `LookupGlyph` → `ExtractGlyphOutline` → `LookupKernUnits` →
  `RasterizeSDF`/`RasterizeMSDF`.
- **W3C WOFF 1.0 (`EncodeWOFF1` / `DecodeWOFF1`)**: `0x774F4646` magic,
  44-byte header, 20-byte sorted table directory, 4-byte-aligned uncompressed
  table payloads (`compLength == origLength`), exact SFNT checksums and
  `totalSfntSize`, byte-exact round-trip with `EncodeTTF`. Compressed WOFF1
  streams fail closed with `KF_ERR_BAD_WOFF` until Phase 2 integrates
  `std.flate` decompression.
- **Subsetting (`SubsetTTF`)**: preserves `.notdef` (gid 0), resolves target
  codepoints via `x.textlayout.LookupGlyph`, recursively retains composite
  glyph component dependencies (cycle-safe, depth-bounded), remaps composite
  component GIDs and `kern` pairs, and rewrites a minimal valid `.ttf`.

### Phase 2 (Implemented)
- **Variable Fonts (`fvar`, `avar`, `gvar`, `HVAR`, `STAT`)**: `.kdfont` accepts
  both inline `axis <tag> <min> <def> <max>` and `[[axis]]` blocks (`tag`,
  `min`, `default`, `max`), optional `avar <tag> <from>:<to> ...` segment maps,
  and explicit master point deltas (`[master <tag>=<peak>]`, `delta <cp> <dadv>`,
  `D <dx> <dy>`). When `axis_count > 0`, `EncodeTTF` emits tag-sorted `HVAR`
  (v1.0 `ItemVariationStore`), `STAT` (v1.2), optional `avar` (v1.0), `fvar`
  (v1.0 with `nameID >= 256` axis display names), and `gvar` (v1.0 shared peak
  tuples, phantom advance deltas, run-length packed deltas). Procedural axes
  (`wght`, `wdth`, `slnt`, `opsz`, `TRAP`) synthesize clean deltas when no
  explicit override exists. `InstanceVariableFace(doc, tags, vals, out_doc)`
  evaluates normalized coordinates through `avar` to produce a static instance.
  `x.textlayout` parses `fvar`, `avar`, `gvar`, `HVAR`, and `STAT` spans and
  exposes `HasVariableTables`, `GetVarAxisCount`, `GetVarAxis`,
  `NormalizeVarCoord`, and `GetVarAdvanceDelta`.
- **Pure-Kuda WOFF 2.0 & RFC 7932 Brotli (`EncodeWOFF2WithScratch` /
  `DecodeWOFF2WithScratch`, `BrotliCompress` / `BrotliDecompress`)**: spec-compliant
  `wOF2` (`0x774F4632`) 48-byte header, `UIntBase128` / `255UInt16` codecs,
  known-table directory flags, transformed 7-stream `glyf`/`loca` (triplet
  encoding/decoding for simple and composite glyphs), and zero-alloc pure-Kuda
  RFC 7932 Brotli (LZ77 + canonical Huffman simple/complex prefix codes with
  uncompressed meta-block fallback). Round-trips through both `x.textlayout` and
  `fontTools`/`brotli`.
- **CLI flags**: `kuda font build` accepts `.woff2`, `--format=ttf|woff|woff2`,
  and `--instance wght=700,TRAP=40`. `inspect`/`lint`/`specimen`/`decompile`
  auto-decode `.woff2` inputs.

### Phase 3+ Roadmap
- Zlib-compressed WOFF1 via `std.flate`.
- CFF2 OpenType outlines.
- Multi-block-type Brotli decoding and static dictionary support.

## 4. Optical & Geometry Linter (`KF001`–`KF009`)

| Code | Rule |
| --- | --- |
| `KF001` | Missing or empty `.notdef` glyph. |
| `KF002` | Contour winding error (outer contours must be CW; inner holes CCW). |
| `KF003` | Self-intersecting contour segments. |
| `KF004` | Missing on-curve extrema at bounding-box limits. |
| `KF005` | Overshoot / vertical metric bound violation. |
| `KF006` | Zero advance width on a visible glyph. |
| `KF007` | Extreme bounding box or coordinate (`> 3 * units_per_em`). |
| `KF008` | Unkerned colliding ink bounding boxes between neighboring glyphs. |
| `KF009` | Non-finite or out-of-range metric / `ParametricDNA` parameter. |

## 5. Closed-Loop Agent Workbench

Agents iterate on a typeface in sub-second loops with zero external tools:

1. Generate or edit a `.kdfont` source (or `kuda font decompile base.ttf out.kdfont`).
2. Lint geometry and spacing: `kuda font lint face.kdfont` (or MCP `kuda_font_lint`).
3. Render an SVG proof sheet: `kuda font specimen face.kdfont out.svg` (or MCP `kuda_font_specimen`), containing dark/light bands, 12px–72px waterfall, `A–Z a–z 0–9` grid, `AV To Wa LT` kern line, metric guides, and a zoomed hero-glyph control-point plot.
4. Build shippable binaries: `kuda font build face.kdfont out.ttf` / `out.woff`.
5. Subset for web/HUD payloads: `kuda font subset in.ttf out.ttf "Hello"`.
6. Inspect any `.ttf`/`.woff`/`.kdfont`: `kuda font inspect path`.

## 6. Retiring `slides/ttf_font.kd`

`slides/ttf_font.kd` currently duplicates SFNT table scanning and glyph
outline extraction independently of `x.textlayout`. Once `x.font` and
`x.textlayout` cover every metric and raster path required by `x.slides`,
`slides/ttf_font.kd` will be migrated to delegate parsing/outlines to
`x.textlayout` and encoding/subsetting to `x.font`, removing duplicate binary
code without changing slide output hashes.
