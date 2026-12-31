# Fonts, shaping, and text layout

[[toc]]

[`std.textlayout`](/api/std.textlayout) gives Kuda zero-dependency typography end to end: parametric font authoring (`.kdfont`), TrueType/WOFF/WOFF 2.0 encoding and inspection, variable-font axes, UTF-8 decoding, Unicode script segmentation, BiDi reordering, Arabic joining, grapheme clusters, line breaking, fallback font chains, hit-testing/caret placement, and SDF/MSDF glyph rasterization.

The same library powers the `kuda font` CLI command and requires zero heap allocation and no global state — callers supply every document and output buffer.

## Author and inspect a font with `kuda font`

A `.kdfont` file describes a typeface in plain text. Under `[dna]`, Kuda generates all 95 printable ASCII glyphs parametrically; `[glyph ...]` blocks add or replace individual code points.

```text
kdfont 1
family Example Sans
style Regular
[dna]
units_per_em 1000
ascender 800
descender -200
cap_height 700
x_height 500
stem_weight 84
# Move V closer to A.
kern 65 86 -60
# Square mark at U+E000.
[glyph 57344 700]
M 100 0
L 100 500
L 600 500
L 600 0
Z
```

Check outlines, generate an SVG proof sheet, and compile to TrueType or WOFF 2.0:

```sh
kuda font lint face.kdfont
kuda font specimen face.kdfont proof.svg
kuda font build face.kdfont face.ttf
kuda font build face.kdfont face.woff2
kuda font inspect face.ttf
```

```text
format=ttf upm=1000 glyphs=97 ascender=800 descender=-200 cmap_format=12 axes=0
```

| Command | Purpose |
| --- | --- |
| `kuda font inspect <file>` | Prints format, metrics, glyph count, and variable axis count (`.kdfont`, `.ttf`, `.woff`, `.woff2`) |
| `kuda font lint <file> [out.json]` | Emits JSON outline/spacing diagnostics (`KF001`–`KF009`); exits `0` clean, `1` findings, `2` I/O error |
| `kuda font specimen <file> <out.svg> [cp]` | Writes an SVG proof sheet with multi-size samples, guides, kerning pairs, and one enlarged glyph (default `65` = `A`) |
| `kuda font build <in.kdfont> <out>` | Compiles to TTF, WOFF 1.0 (`.woff`), or WOFF 2.0 (`.woff2`); override with `--format=ttf\|woff\|woff2` |
| `kuda font build <in.kdfont> <out> --instance wght=700,TRAP=40` | Instantiates a static font fixed at the given axis coordinates |
| `kuda font subset <in.ttf> <out.ttf> <text>` | Keeps only characters in `<text>` plus `.notdef` and kerning (TTF only; drops axes, ligatures, and marks) |
| `kuda font decompile <in> <out.kdfont>` | Exports printable ASCII outlines back to editable `.kdfont` (`procedural 0`) |

All commands refuse to overwrite their input file. Under `kuda mcp`, agents can invoke `kuda_font_lint` and `kuda_font_specimen`.

## Variable fonts and OpenType tables

Declare axes under `[dna]` and add per-axis `avar` mappings or `[master ...]` glyph deltas:

```text
kdfont 1
family Example Var
style Regular
[dna]
units_per_em 1000
ascender 800
descender -200
cap_height 700
x_height 500
stem_weight 84
axis wght 100 400 900
avar wght -1:-1 0:0 0.5:0.7 1:1
axis TRAP 0 0 100
[master TRAP=100]
delta 65 20
D 12 8
```

Kuda generates deltas automatically for `wght`, `wdth`, `slnt`, `opsz`, and `TRAP`; manual `delta` lines override them for that glyph. Built fonts emit deterministic OpenType tables (`OS/2`, `cmap` formats 4/12, `gasp`, `glyf`, `head`, `hhea`, `hmtx`, `kern`, `loca`, `maxp`, `name`, `post`), plus `GPOS`/`GSUB`/`GDEF` when kerning, marks, ligatures, or substitutions exist, and `fvar`/`avar`/`gvar`/`HVAR`/`STAT` for variable fonts.

### Format limits and compatibility

| Part | Limit / caveat |
| --- | --- |
| Input / output file size | `2 MiB` input / `1 MiB` output |
| Document capacity | `384` glyphs, `4,096` contours, `32,768` points, `512` kern pairs, `64` kern classes, `128` ligatures, `128` `sub` rules, `512` anchors, `64` components, `8` axes, `8` masters, `16` named instances |
| Per-glyph capacity | `16` contours, `256` points |
| `kuda font subset` | Maximum `384` glyphs in input TTF |
| WOFF 1.0 | Uncompressed tables only in both directions (rejects zlib-compressed WOFF from external tools) |
| WOFF 2.0 | Uses Kuda's built-in Brotli encoder (RFC 7932); decoder omits the static Brotli dictionary and reads one block type, so third-party WOFF2 files may be rejected even though external tools read Kuda's output |
| Outlines | TrueType quadratic (`.kdfont` cubic `C` curves convert cleanly to pairs of quadratics); CFF/CFF2 unsupported |

## Generate a font from Kuda code

Keep `FontDoc` and large output buffers at package scope (not on the stack):

```kuda
pkg main

import std.textlayout

var doc: textlayout.FontDoc

var ttf: [262144]u8

func main() -> i32 uses /fs:rw, /io/stdout:wo, /io/stderr:wo {
    let dna = textlayout.DefaultMonoDNA()
    textlayout.DocInit(&mut doc, "Example Mono", "Regular", dna)
    if textlayout.GenerateParametricASCII(&mut doc, dna) != textlayout.KF_OK {
        eprintln("invalid design parameters")
        return 1
    }
    var found: [64]textlayout.LintDiag
    let lint = textlayout.LintFace(&doc, found)
    let out = textlayout.EncodeTTF(&doc, ttf)
    if out.err != textlayout.KF_OK || fs.write_file("mono.ttf", ttf[0..out.len]).err != 0 {
        eprintln("cannot write mono.ttf")
        return 1
    }
    println("mono.ttf: {} bytes, {} findings", out.len, lint.count)
    return 0
}
```

```text
mono.ttf: 17504 bytes, 0 findings
```

Key authoring entry points in [`stdlib/textlayout/font_author.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/textlayout/font_author.kd):

- **Presets & setup:** `DefaultSansDNA`, `DefaultMonoDNA`, `DefaultSerifDNA`, `DocInit`, `GenerateParametricASCII`, `ValidateDNA`
- **Outlines & features:** `SetGlyphOutline`, `SetKernPair`, `AddLigature`, `AddComponent`, `SetKernClass`, `SetClassKern`, `AddSubstRule`, `AddAnchor`, `AddVarInstance`
- **Variable fonts:** `SetAxisAvar`, `SetMasterDelta`, `InstanceVariableFace`
- **Codecs & compression:** `ParseKdfont`, `FormatKdfont`, `DecompileFont`, `EncodeTTF`, `EncodeWOFF1`, `DecodeWOFF1`, `EncodeWOFF2WithScratch`, `DecodeWOFF2WithScratch`, `SubsetTTF`, `BrotliCompress`, `BrotliDecompress`
- **QA:** `LintFace`, `RenderSpecimenSVG`

## UTF-8, i18n, BiDi, Arabic shaping, and complex scripts

[`stdlib/textlayout/i18n.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/textlayout/i18n.kd) handles Unicode text segmentation and script shaping without external ICU data:

| Area | Functions |
| --- | --- |
| UTF-8 | `DecodeUtf8`, `IsValidUtf8`, `CountUtf8Runes` |
| Locales & plural rules | `ParseLocale`, `LocaleDefaultDirection`, `LocaleOpenTypeLangTag`, `SelectPlural` |
| Script segmentation | `CodepointScript`, `ScriptOpenTypeTag`, `SegmentScripts`, `IsCombiningMark`, `IsZeroWidthCodepoint` |
| Grapheme clusters | `NextGraphemeEnd`, `PrevGraphemeStart`, `SegmentGraphemes` |
| East Asian width & CJK breaks | `EastAsianWidth`, `IsIdeographicBreakable` |
| BiDi (RTL/LTR) | `CodepointBidiClass`, `BidiMirrorCodepoint`, `ResolveBidiParagraph`, `ReorderBidiRunsVisual`, `FormatBidiIsolated` |
| Arabic & complex joining | `ArabicJoinType`, `ArabicPresentationForm`, `ArabicLamAlefForm`, `ResolveArabicJoining` |

## Paragraph layout, line breaking, fallback chains, and hit testing

[`stdlib/textlayout/layout.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/textlayout/layout.kd) and [`stdlib/textlayout/present.kd`](https://github.com/odvcencio/kuda/blob/main/stdlib/textlayout/present.kd) inspect binary fonts and lay out paragraphs with fallback chains, vertical writing modes, and interactive caret geometry:

| Task | Functions |
| --- | --- |
| Parse & inspect font binary | `ParseFont`, `LookupGlyph`, `GetGlyphMetrics`, `GlyphAdvanceEm`, `ExtractGlyphOutline`, `GetGlyphDataRange` |
| Variable font queries | `HasVariableTables`, `GetVarAxisCount`, `GetVarAxis`, `NormalizeVarCoord`, `GetVarAdvanceDelta` |
| Kerning & ligatures | `LookupKernUnits`, `LookupKernEm`, `LookupLigature` |
| Shaping & presentation | `ResolveFallbackGlyph`, `ShapeTextI18n`, `PresentParagraph`, `ShapeText`, `MeasureTextWidth`, `ShapeTextFallback`, `MeasureTextWidthFallback` |
| Line breaking | `PrepareTokens`, `MeasureTokensFont`, `LayoutRanges` |
| Interactive editing | `HitTestPoint`, `CaretForByteOffset` |
| GPU glyph atlases | `RasterizeSDF`, `RasterizeMSDF`, `AtlasInit`, `AtlasPack`, `AtlasLookup`, `AtlasEvict` |

```kuda
pkg main

import std.textlayout

func main() uses /io/stdout:wo {
    let text = "Hello مرحبا".bytes()
    var runs: [16]textlayout.BidiRun
    let res = textlayout.ResolveBidiParagraph(text, 0, runs[..])
    var grapheme_buf: [32]textlayout.GraphemeCluster
    let clusters = textlayout.SegmentGraphemes(text, grapheme_buf[..])
    println("valid_utf8={} bidi_runs={} graphemes={}", textlayout.IsValidUtf8(text), res.run_count, clusters)
}
```

## Lint codes (`KF001`–`KF009`)

| Code | Meaning |
| --- | --- |
| `KF001` | Missing or empty `.notdef` glyph (code point `0`) |
| `KF002` | Contour winding runs in the wrong direction (outer clockwise, holes counterclockwise, Y up) |
| `KF003` | Self-intersecting contour |
| `KF004` | Missing on-curve extremum point |
| `KF005` | Glyph exceeds ascender or descender by more than `0.25 em` |
| `KF006` | Visible glyph has zero advance width |
| `KF007` | Glyph larger than `3 em` or farther than `3 em` from origin |
| `KF008` | Adjacent glyphs collide with no kerning pair |
| `KF009` | Design parameter out of range |

For web font delivery helpers (`@font-face` CSS, `<link rel="preload">`, and `unicode-range` subsetting), [Shimu](https://github.com/odvcencio/shimu) provides `web/font` (`WriteFontFaceCSS`, `WritePreloadLinkHTML`, `CollectCodepoints`, `FormatUnicodeRange`). See [docs/TYPEFACES_AND_FONTS.md](https://github.com/odvcencio/kuda/blob/main/docs/TYPEFACES_AND_FONTS.md) for the complete `.kdfont` specification.
