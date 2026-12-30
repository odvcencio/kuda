# Typefaces and fonts

`kuda font` makes, checks, edits and shrinks TrueType fonts, with or without variable axes, and writes them as TTF, WOFF or WOFF 2.0. This page is for people who design a small typeface, change an existing one, or prepare a font for a web page or a 3D scene. The library behind the command is [`std.textlayout`](../stdlib/textlayout/font_author.kd).

## Make a font

A `.kdfont` file is a font in plain text. The lines under `[dna]` describe the design, and Kuda draws the 95 printable ASCII characters from them. Lines after that add or replace glyphs.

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
# A square brand mark on code point 57344 (U+E000).
[glyph 57344 700]
M 100 0
L 100 500
L 600 500
L 600 0
Z
```

1. Save the text as `face.kdfont`.
2. Check the outlines and the spacing.

   ```sh
   kuda font lint face.kdfont
   ```

   ```text
   {"ok":true,"count":0,"diagnostics":[]}
   ```

3. Draw a proof sheet and open it in a browser.

   ```sh
   kuda font specimen face.kdfont proof.svg
   ```

4. Build the font.

   ```sh
   kuda font build face.kdfont face.ttf
   kuda font inspect face.ttf
   ```

   ```text
   format=ttf upm=1000 glyphs=97 ascender=800 descender=-200 cmap_format=12 axes=0
   ```

## Commands

| Command | Result |
|---|---|
| `kuda font inspect <file>` | One line with the format, the metrics, the number of glyphs and, for a binary font, the number of axes. Reads `.kdfont`, `.ttf`, `.woff` and `.woff2`. |
| `kuda font lint <file> [out.json]` | The findings as JSON. Reads the same files as `inspect`. The exit code is 0 for no findings, 1 for findings and 2 for a file that it cannot read. |
| `kuda font specimen <file> <out.svg> [code point]` | A proof sheet: text at several sizes on light and dark, guide lines, kerning pairs, and one glyph enlarged with its points. Reads the same files as `inspect`. The code point is a decimal number and selects that glyph (default 65, the letter A). |
| `kuda font build <file.kdfont> <out.ttf>` | A TrueType font. An output name that ends in `.woff` gives a WOFF 1.0 file (Web Open Font Format), and `.woff2` gives a WOFF 2.0 file. Any other name gives TrueType. `--format=ttf`, `--format=woff` or `--format=woff2` sets the format without regard to the name. Give a WOFF 1.0 file a name that ends in `.woff`, because the other commands know that format only by its name. |
| `kuda font build <file.kdfont> <out.ttf> --instance wght=700,TRAP=40` | A font without axes, fixed at these values. See [Make a variable font](#make-a-variable-font). |
| `kuda font subset <in.ttf> <out.ttf> <text>` | A font with only the characters of the text, the glyphs that they are made of, their kerning and the missing-character glyph. It reads and writes TrueType only, whatever the name of the output is, and it drops the axes, ligatures and marks. |
| `kuda font decompile <in.ttf> <out.kdfont>` | An editable `.kdfont` with the printable ASCII characters of the font. Also reads `.woff` and `.woff2`. |

The commands refuse to write over their input file. A coding agent that speaks the Model Context Protocol (MCP) can use the tools `kuda_font_lint` and `kuda_font_specimen` of `kuda mcp`.

## Change an existing font

```sh
kuda font decompile face.ttf edit.kdfont
kuda font lint edit.kdfont
kuda font build edit.kdfont edit.ttf
```

The result names the family `Decompiled`, so change the `family` line. It contains `procedural 0`, which means that Kuda does not draw the ASCII characters again and uses the outlines in the file. Characters outside ASCII, ligatures, marks and the axes of a variable font are left out.

## Make a variable font

A variable font holds a range of designs in one file, and a page or a program chooses a value for each axis.

1. Save this text as `var.kdfont`. It has a weight axis and an axis named `TRAP`, and it changes one glyph by hand.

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
   # At TRAP=100 the letter A gets 20 units wider, and its first point moves.
   [master TRAP=100]
   delta 65 20
   D 12 8
   ```

2. Build it.

   ```sh
   kuda font build var.kdfont var.woff2
   kuda font inspect var.woff2
   ```

   ```text
   format=woff2 upm=1000 glyphs=96 ascender=800 descender=-200 cmap_format=12 axes=2
   ```

3. If you need one design from the range, give the values. The result has no axes.

   ```sh
   kuda font build var.kdfont bold.woff2 --instance wght=700,TRAP=40
   ```

Kuda draws the changes for the axes `wght`, `wdth`, `slnt`, `opsz` and `TRAP` itself. Your own `delta` lines replace them for that glyph. An axis with any other tag changes only what your `delta` lines say. For `--instance`, a value outside the range is set to the nearest end, an axis that you leave out keeps its default, and an axis that the font does not have is ignored.

## The `.kdfont` format

The first line is `kdfont 1`. A line that starts with `#` is a comment. An unknown line is an error.

### Design lines

All lengths are in font units. A line that you leave out has the default value. One design line, or `[dna]`, is enough to turn on the ASCII characters. Put these lines before the first `[glyph ...]` line, because that line starts the drawing.

| Line | Meaning | Allowed | Default |
|---|---|---|---:|
| `units_per_em` | Font units in one em | 16 to 16,384 | 1000 |
| `ascender`, `descender`, `line_gap` | Line metrics | `ascender` above `descender` | 800, -200, 100 |
| `cap_height`, `x_height` | Height of capitals and of small letters | Above 0; `x_height` at most `cap_height` | 700, 500 |
| `overshoot` | How far round shapes pass the line | 0 or more | 16 |
| `stem_weight` | Width of vertical strokes | Above 0, below `units_per_em` | 84 |
| `contrast` | Horizontal stroke width divided by `stem_weight` | Above 0, up to 4 | 0.88 |
| `italic_angle` | Slant in degrees | -45 to 45 | 0 |
| `serif_style`, `serif_length` | Serifs. Set both: a style from 1 to 3 and a length above 0. The three styles draw the same shape. | 0 to 3; 0 or more | 0, 0 |
| `tracking` | Extra space per character | Any | 24 |
| `mono_advance` | One width for all characters, if above 0 | Any | 0 |
| `procedural` | 0 turns off the drawn ASCII characters | 0 or 1 | 1 |

The format also reads `pen_angle`, `superellipse_n`, `corner_radius` and `ink_trap`. They stay in the document, but they do not change the outlines or the built font.

### Glyph lines

| Line | Meaning |
|---|---|
| `[glyph <code point> <advance>]` | Start a glyph. It replaces a drawn glyph with the same code point. Code point 0 is the glyph for missing characters. |
| `M <x> <y>` | Start a contour at a point on the curve |
| `MQ <x> <y>` | Start a contour at a control point |
| `L <x> <y>` | A point on the curve |
| `Q <x> <y>` | A control point. The next `L` ends the curve. Between two `Q` lines there is a point on the curve halfway. |
| `Z` | Close the contour |
| `kern <left> <right> <units>` | Change the space between two code points |
| `ligature <first> <second> <glyph>` | Draw one glyph in place of two characters, such as `ligature 102 105 64257` for "fi". It becomes a rule of the feature `liga`. |

For components, cubic curves, kerning by class, marks and font information, see [more `.kdfont` lines](#expressive-kdfont-directives-and-os-level-opentype-tables).

Outer contours run clockwise and holes run counterclockwise, with Y upward.

### Axis lines

These lines make a variable font. An `axis` line belongs to the design lines, and `avar` and `[master ...]` come after the axis that they name.

| Line | Meaning |
|---|---|
| `axis <tag> <min> <default> <max>` | An axis. The tag has four characters. |
| `[[axis]]`, then `tag = "TRAP"`, `min = 0`, `default = 0`, `max = 100` | The same as a block, with one value per line |
| `avar <tag> <from>:<to> ...` | How the values between the ends are spread. The numbers run from -1 (minimum) through 0 (default) to 1 (maximum). Give 3 to 8 pairs, and include `-1:-1`, `0:0` and `1:1`. |
| `[master <tag>=<peak>]` | Start your own changes for one end of the axis. A peak above the default means the maximum, and one below it the minimum. |
| `delta <code point> <advance change>` | The change of one glyph at that end |
| `D <dx> <dy>` | The change of one point of that glyph. The first line is for the first point. |

## What the linter finds

| Code | Finding |
|---|---|
| `KF001` | The glyph for missing characters is not there or is empty |
| `KF002` | A contour runs in the wrong direction |
| `KF003` | A contour crosses itself |
| `KF004` | A side of the glyph's bounding box has no point on the curve |
| `KF005` | A glyph goes more than a quarter em above the ascender or below the descender |
| `KF006` | A visible glyph has an advance of zero |
| `KF007` | A glyph is larger than 3 em, or lies more than 3 em from the origin |
| `KF008` | The ink of one glyph reaches the ink of the next, and there is no kerning pair for the two |
| `KF009` | A design value is outside its range |

Each finding has the code point, the second code point for `KF008`, and a detail number. The output lists the first 64 findings; `count` is the total. A design value outside its range in a font with drawn characters stops the command with `failed to parse`.

## Limits

| Part | Limit |
|---|---|
| An input file | 2,097,152 bytes |
| An output file | 1,048,576 bytes |
| One `.kdfont` document | 384 glyphs, 4,096 contours, 32,768 points, 512 kerning pairs, 64 kerning classes, 128 ligatures, 128 `sub` rules, 512 anchors, 64 components, 8 axes, 8 masters, 16 named instances |
| One glyph | 16 contours, 256 points |
| `kuda font subset` | Fonts with at most 384 glyphs. A larger font ends with `failed (err=2)`. |
| WOFF 1.0 | Uncompressed tables only, in both directions. The commands refuse compressed WOFF, which other tools such as fontTools write. |
| WOFF 2.0 | The reader has no static dictionary of Brotli and reads only one block type, so it refuses many files of other tools, for example of fontTools. Other tools can read the files that Kuda writes. |

- `kuda font decompile` writes class kerning as single pairs. It keeps the first 512 pairs and drops the rest without a message.
- CFF and CFF2 outlines are not supported.
- WOFF 1.0 here saves no space, and WOFF 2.0 does: `face.ttf` has 11,776 bytes, `face.woff` has 11,860 and `face.woff2` has 4,028. The subset `kuda font subset face.ttf hello.ttf Hello` has 1,168 bytes.

A built font has the tables `OS/2`, `cmap` (formats 4 and 12), `gasp`, `glyf`, `head`, `hhea`, `hmtx`, `kern` (format 0), `loca` (long offsets), `maxp` (version 1.0), `name` (Mac Roman and Windows Unicode) and `post` (version 3.0). Kerning and marks add `GPOS`, ligatures and `sub` rules add `GSUB`, and ligatures, `sub` rules and marks also add `GDEF`. The same input always gives the same bytes.

A variable font also has these tables:

| Table | Contents |
|---|---|
| `fvar` (1.0) | The axes. Their display names have IDs from 256 up in `name`. |
| `avar` (1.0) | The pairs of the `avar` lines, only if there are any |
| `gvar` (1.0) | The change of each point, with shared peak tuples and packed runs. The changes of the advance are in the phantom points. |
| `HVAR` (1.0) | The changes of the advance widths, in an `ItemVariationStore` |
| `STAT` (1.2) | The description of the axes |

A WOFF 2.0 file has the 48-byte header with the signature `wOF2`, a directory with short codes for known tables, and the outlines of simple and composite glyphs in the seven streams of the format. Kuda compresses it with its own Brotli code (RFC 7932). Data that Brotli would make larger is stored as it is.

## Use the library

`std.textlayout` has the same font authoring functions for a Kuda program. It has no global state and does not allocate: you pass the document and the buffers.

```kuda
pkg main

import std.textlayout

// The document and the output are large, so keep them out of the stack.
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

| Task | Calls |
|---|---|
| Start a design | `DefaultSansDNA`, `DefaultMonoDNA`, `DefaultSerifDNA`, `DocInit`, `GenerateParametricASCII` |
| Edit | `SetGlyphOutline`, `SetKernPair`, `AddLigature`, `TransformFace` (weight, slant, width, spacing) |
| Add components, kerning by class, `sub` rules, anchors and named instances | `AddComponent`, `SetKernClass`, `SetClassKern`, `AddSubstRule`, `AddAnchor`, `AddVarInstance` |
| Make a variable font, or fix one at given values | `SetAxisAvar`, `SetMasterDelta`, `InstanceVariableFace(doc, tags, vals, out_doc)` |
| Read and write `.kdfont` | `ParseKdfont`, `FormatKdfont` |
| Read and write fonts | `DecompileFont`, `EncodeTTF`, `EncodeWOFF1`, `DecodeWOFF1`, `EncodeWOFF2WithScratch`, `DecodeWOFF2WithScratch`, `SubsetTTF` |
| Compress with Brotli | `BrotliCompress`, `BrotliDecompress` |
| Check and show | `LintFace`, `RenderSpecimenSVG` |

`DecompileFont` takes a list of code points, so a program can import characters outside ASCII, up to `KF_MAX_GLYPHS` (384) glyphs. The two `WithScratch` calls also need work buffers from you.

### Expressive `.kdfont` directives and OS-level OpenType tables

A `.kdfont` file can also hold these lines. This one draws the ligature "fi" from two copies of a square, moves V and W closer to A and À, and names the font:

```text
kdfont 1
family Example Sans
style Regular
[meta]
designer A Person
version Version 1.002
[dna]
units_per_em 1000
class @A 65 192
class @V 86 87
kern_class @A @V -80
ligature 102 105 64257
[component dot]
M 0 0
L 0 100
L 100 100
L 100 0
Z
[glyph 64257 500]
use dot 10 0
use dot 200 300
[glyph 192 600]
M 0 0
C 0 200 100 300 300 300
L 300 0
Z
```

- **Cubic curves:** `C x1 y1 x2 y2 x y` in a `[glyph ...]` or `[component ...]`. Each one becomes two quadratic curves, always with the same number of points, so it also works in a variable font.
- **Components:** `[component <name>]` with the lines of a glyph, then `use <name> <dx> <dy>` in a glyph draws a moved copy. The name must exist, or the file is refused.
- **Font information (`[meta]`):** `copyright`, `version`, `designer`, `vendor`, `vendor_url`, `license`, `postscript_name`, `panose` and 10 numbers, `family_class`, `underline_pos`, `underline_thick`, and `use_typo_metrics` with 0 or 1.
- **Kerning by class:** `class <@name> <code point> ...` and `kern_class <@left> <@right> <units>`. A `kern` line for a single pair wins over the class.
- **OpenType features:** `[feature <tag>]`, then `sub <code point> -> <code point>` for a replacement, or two or three code points before the arrow for a ligature.
- **Marks:** `anchor <code point> <group> <x> <y>` on a letter and `mark_anchor <code point> <group> <x> <y>` on an accent put the accent at the anchor.
- **Named instances:** `instance <Name> <axis>=<value> ...` gives a point in the range of a variable font a name, such as `instance Bold wght=700`.

`EncodeTTF` writes them to these tables:

| Table | Contents |
|---|---|
| `GPOS` | The feature `kern`, with single pairs before class kerning, and the feature `mark` |
| `GSUB` | A lookup for each feature. A longer ligature comes before a shorter one |
| `GDEF` | The class of each glyph: base, ligature or mark |
| `kern` | The same kerning as single pairs, for programs that do not read `GPOS`. It holds at most 512 pairs: the `kern` lines first, then the classes with the largest values |
| `OS/2`, `post`, `name`, `head` | The values of `[meta]`, the weight class, the ranges of characters and the names of axes and instances |
| `gasp` | Smooth drawing at every size |

WOFF 1.0 and WOFF 2.0 files hold all of these tables.

### Shape and draw text

[`std.textlayout`](../stdlib/textlayout/layout.kd) reads a font and lays out text with it (including i18n script segmentation, BiDi reordering, Arabic joining, grapheme clusters, fallback font chains, vertical writing modes, and hit-testing/caret geometry).

| Task | Calls |
|---|---|
| Read a font and find glyphs | `ParseFont`, `LookupGlyph`, `GetGlyphMetrics`, `ExtractGlyphOutline` |
| Read the axes of a variable font | `HasVariableTables`, `GetVarAxisCount`, `GetVarAxis`, `NormalizeVarCoord`, `GetVarAdvanceDelta` |
| Shape a line, with ligatures (`GSUB`) and kerning (`GPOS` or `kern`) | `ShapeText`, `MeasureTextWidth` |
| Break text into lines | `PrepareTokens`, `MeasureTokensFont`, `LayoutRanges` |
| Draw glyphs for a GPU as signed distance fields, with one channel (SDF) or three (MSDF) | `RasterizeSDF`, `RasterizeMSDF` |
| Pack glyphs into one texture | `AtlasInit`, `AtlasPack`, `AtlasLookup`, `AtlasEvict` |

`ShapeTextFallback` and `MeasureTextWidthFallback` take a second font for characters that the first one does not have.

## Put a font on a page or in a scene

[Shimu](https://github.com/odvcencio/shimu) has the code that delivers a font. These paths are in its repository.

| Package | Calls |
|---|---|
| `web/font` | `WriteFontFaceCSS` and `WritePreloadLinkHTML` write the CSS and the preload tag. `CollectCodepoints` and `FormatUnicodeRange` write the `unicode-range` for the characters of a page. |
| `scene3d/text` | `BuildTextQuads`, `BuildHUDQuads` and `BuildBillboardQuads` place text from an MSDF texture. |
| `scene3d/shaders` | `text_msdf.sel` is the Selena shader for that text. |

See [WEB_AND_GFX3D.md](WEB_AND_GFX3D.md) for pages and scenes without Shimu.
