# Extended modules

[[toc]]

The `x` modules are for larger jobs: web servers, 3D scenes, fonts, sound and games. Like the [standard library](/docs/stdlib), they are inside the compiler, and you import one by its name:

```kuda
pkg main

import (
    std.text
    x.web
)

func main() uses /io/stdout:wo {
    var space: [128]u8
    let n = web.SseEncode(space, b"7", b"price", -1, b"42")
    guard n != text.Bad() else {
        return
    }
    print("{}", space[0..n].as_str())
}
```

```text
id: 7
event: price
data: 42
```

The same rules hold as for the standard library: you give each function its memory, and only what you call ends up in your program.

## The modules

Select a module to see the declarations from its source files. You can also [search by function or type](/api). The compiler provides `x.browser` directly for browser builds.

| Module | What it is for |
| --- | --- |
| [`x.web`](/api/x.web) | HTTP messages, WebSocket, server-sent events, signed sessions |
| [`x.mdpp`](/api/x.mdpp) | Turn Markdown into HTML while the program runs |
| [`x.scene3d`](/api/x.scene3d) | 3D scenes as bytes, and commands for WebGPU |
| [`x.textlayout`](/api/x.textlayout) | Read fonts, place letters, break lines, draw glyphs |
| [`x.font`](/api/x.font) | Make, check and change font files |
| [`x.media`](/api/x.media) | Pieces of audio and video decoders, and clamped PCM mixing |
| [`x.netplay`](/api/x.netplay) | Games that play the same on each machine |
| [`x.turboquant`](/api/x.turboquant) | Pack vectors into a few bits per number |
| [`x.browser`](/docs/web-and-kdm#write-the-pages-program-in-kuda) | The page and its elements, only with `--target=browser` |

## x.web

Building blocks for web servers and clients: HTTP messages, WebSocket frames, server-sent events, signed sessions and cache headers. The program at the top of this page writes one server-sent event.

The functions that write take your buffer and give back the position after the last byte, or `text.Bad()` when the buffer is too short. Do not use the output then.

`ReadFixedHead` and `ReadFixedBody` read a request in two steps, so a server can look at the address and the headers before it takes the body.

[Web servers and pages](/docs/web-and-kdm) has a complete server and a signed session. The functions with `Gsxm` in the name read and write small updates for a page: the server sends which text or attribute changes, and the page changes only that.

- Types: `Message`, `Field`, `WsFrame`, `SseCursor`, `PatchCursor`, `Signal`, `SharedSignal`.
- Values of `HttpMethod`: `Get`, `Post`, `Put`, `Delete`, `Head`.
- Values of `PatchKind`: `SetText`, `SetAttr`, `RemoveAttr`, `CreateElement`, `CreateText`, `RemoveElement`, `ReplaceElement`, `Reorder`, `SetValue`, `SetHtml`, `SetDispatch`, `RemoveDispatch`.
- Constants: `GSXM_MAGIC` = 1297634119, `GSXM_VERSION_HEADER` = 196609.

```text
func PatchMutatesTopology(kind: PatchKind) -> bool
func HttpStatusOk(code: i32) -> bool
func HttpMethodIsSafe(m: HttpMethod) -> bool
func Ends(a: []u8, suffix: []u8) -> bool
func Find(a: []u8, pos: usize, b: u8) -> usize
func Digit(b: u8) -> usize
func Number(src: []u8, base: usize) -> usize
func Format(mut dst: []mut u8, pos: usize, v: usize, base: usize) -> usize
func Method(v: []u8) -> usize
func SafeValue(v: []u8) -> bool
func Next(src: []u8, at: usize) -> Field
func Header(src: []u8, at: usize, key: []u8) -> []u8
func Has(v: []u8, item: []u8) -> bool
func Unchunk(src: []u8, mut out: []mut u8) -> usize
func Chunk(mut out: []mut u8, pos: usize, data: []u8) -> usize
func ParseEOF(src: []u8, headResponse: bool) -> Message
func Parse(src: []u8, headResponse: bool) -> Message
func ReadFixedHead(fd: i32, mut dst: []mut u8, timeoutMs: i32) -> Message uses /net/tcp:ro
func ReadFixedBody(fd: i32, mut dst: []mut u8, head: Message, timeoutMs: i32) -> Message uses /net/tcp:ro
func Query(target: []u8, name: []u8, mut out: []mut u8) -> usize
func Mime(path: []u8) -> []u8
func Request(mut out: []mut u8, verb: []u8, path: []u8, host: []u8, body: []u8) -> usize
func Status(mut out: []mut u8, code: usize) -> usize
func Security(mut out: []mut u8, at: usize) -> usize
func SecurityWithBlobMedia(mut out: []mut u8, at: usize) -> usize
func Cookie(mut out: []mut u8, at: usize, value: []u8) -> usize
func Cache(mut out: []mut u8, at: usize, tag: []u8, policy: []u8) -> usize
func Body(mut out: []mut u8, at: usize, mime: []u8, length: usize, chunked: bool, keep: bool) -> usize
func Response(mut out: []mut u8, code: usize, mime: []u8, data: []u8) -> usize
func WsAcceptKey(key: []u8, mut out: []mut u8) -> usize
func WsEncode(mut out: []mut u8, op: u8, data: []u8, mask: []u8) -> usize
func WsDecode(src: []u8, masked: bool, mut out: []mut u8) -> WsFrame
func SignSession(key: []u8, id: []u8, expires: i64, mut out: []mut u8) -> usize
func OpenSession(key: []u8, signed: []u8, now: i64, mut id: []mut u8) -> bool
func SignCsrf(key: []u8, id: []u8, expires: i64, mut out: []mut u8) -> usize
func VerifyCsrf(key: []u8, id: []u8, signed: []u8, now: i64) -> bool
func SseEncode(mut out: []mut u8, id: []u8, event: []u8, retry: i32, data: []u8) -> usize
func LastEventID(req: []u8, headers: usize) -> []u8
func SseNext(s: &mut SseCursor, src: []u8, mut out: []mut u8) -> i32
func GsxmBegin(mut dst: []mut u8, island: []u8, request: u32) -> usize
func GsxmAppend(mut dst: []mut u8, at: usize, kind: u8, path: []u8, tag: []u8, value: []u8, attr: []u8, children: []u32) -> usize
func GsxmText(mut dst: []mut u8, island: []u8, request: u32, path: []u8, value: []u8) -> usize
func GsxmOpen(src: []u8, c: &mut PatchCursor) -> bool
func GsxmField(src: []u8, p: usize) -> []u8
func GsxmNext(src: []u8, c: &mut PatchCursor) -> i32
func GsxmChild(src: []u8, c: &PatchCursor, i: usize) -> u32
func SetSignal(s: &mut Signal, value: i32) -> bool
func Derived(s: &Signal, scale: i32, offset: i32) -> i32
func FormField(body: []u8, name: []u8, mut out: []mut u8) -> usize
func ReturnTarget(path: []u8) -> []u8
func WantsJSON(req: []u8, headers: usize) -> bool
func WeakETag(body: []u8, mut out: []mut u8) -> usize
func IfNoneMatch(value: []u8, tag: []u8) -> bool
func CacheControl(personal: bool, immutable: bool) -> []u8
func NavHeaders(mut out: []mut u8, at: usize, partial: bool, target: []u8) -> usize
func SignFlash(key: []u8, msg: []u8, expires: i64, mut out: []mut u8) -> usize
func OpenFlash(key: []u8, signed: []u8, now: i64, mut out: []mut u8) -> usize
func CssValue(value: []u8) -> bool
func CssRule(mut out: []mut u8, at: usize, scope: []u8, class: []u8, property: []u8, value: []u8) -> usize
func CssToken(mut out: []mut u8, at: usize, scope: []u8, name: []u8, value: []u8) -> usize
func Publish(s: &mut SharedSignal, value: i32) -> u32
func SharedBegin(mut out: []mut u8, id: []u8, s: &SharedSignal) -> usize
func SharedText(mut out: []mut u8, at: usize, s: &mut SharedSignal, bit: u32, path: []u8, value: []u8) -> usize
func Escaped(mut out: []mut u8, at: usize, value: []u8) -> usize
func SafeHref(value: []u8) -> bool
```

## x.mdpp

It turns Markdown++ into HTML. Markdown++ is Markdown with colored boxes, mathematics, footnotes and more. Use it for a text that arrives while the program runs, such as a post from a database. For a page that you know beforehand, `@mdpp_file` does the same [during the build](/docs/markdown-and-docs#put-a-page-into-a-program).

```kuda
pkg main

import x.mdpp

func main() uses /io/stdout:wo {
    var space: [4096]u8
    let page = b"# Rain\n\nIt *rains* for $\\frac{1}{2}$ hour."
    let made = mdpp.Render(page, space)
    guard made.reason == "" else {
        println("line {}: {}", made.line, made.reason)
        return
    }
    println("{}", space[0..made.size])
}
```

```text
<h1 id="rain">Rain</h1>
<p>It <em>rains</em> for <math xmlns="http://www.w3.org/1998/Math/MathML"><mfrac><mn>1</mn><mn>2</mn></mfrac></math> hour.</p>
```

If `reason` is not empty, the text has a fault or your buffer is too short. `line` says where. Do not use the output then, because it ends in the middle.

HTML in the text does not become HTML of the page: `<b>` becomes `&lt;b&gt;`. A link with the scheme `javascript`, `vbscript`, `file` or `data` is a fault.

- `Render` also knows mathematics between dollar signs, footnotes, attributes of `:::` boxes, and components such as `<Chart type="bar"/>`. A component becomes a `<div>` with its name and values in `data-` attributes.
- `RenderStrict` refuses these four, and `RenderWithOptions` lets you choose. All three refuse emoji names such as `:smile:`, definition lists and diagrams.
- `RenderMath` turns one formula in TeX into MathML. `Highlight` colors code in the languages `kuda`, `sh` and `toml`, and leaves other code without colors.
- `SplitSlides` cuts a text into slides at each `---` with a blank line before and after it. `ExtractFrontmatter` finds the settings at the top of a text, and `CollectDirectives`, `CollectComponents` and `CollectFootnotes` find the boxes, components and footnotes. All five give positions in your text and copy nothing.

:::warning
The module keeps its work in memory that all threads share, so let one thread render at a time. A program that uses it reserves about 537 MB of addresses. The program above fills less than 12 MB of them.
:::

- Types: `Options`, `Result`, `Frontmatter`, `SlideSlice`, `DirectiveAttr`, `DirectiveHeader`, `DirectiveBlock`, `AdmonitionHeader`, `ComponentAttr`, `ComponentTag`, `FootnoteEntry`.
- More types, for the work inside the module: `CodeSymbols`, `FenceState`, `MdLink`, `MdRun`, `MdBracket`, `MdReferred`, `MdBlock`, `MdTarget`, `MdFootnoteDef`.
- Constants for components: `ComponentReject` = 0, `ComponentEscape` = 1, `ComponentDataTag` = 2.
- Constants for limits: `SourceLimit` = 1048576, `TextLimit` = 2097152, `BlockLimit` = 65536, `DepthLimit` = 64, `TargetLimit` = 4096, `InlineLimit` = 65536, `RunLimit` = 8192, `BracketLimit` = 1024, `FootnoteLimit` = 256, `MathDepthLimit` = 32, `MathInputLimit` = 16384, `MathStepsLimit` = 16384, `CodeLimit` = 65536, `CodeDepth` = 4096, `SlideLimit` = 512, `DirectiveAttrLimit` = 64, `ComponentAttrLimit` = 64.

```text
func Render(src: []u8, out: []mut u8) -> Result
func RenderStrict(src: []u8, out: []mut u8) -> Result
func RenderWithOptions(src: []u8, out: []mut u8, opts: Options) -> Result
func DefaultOptions() -> Options
func StrictOptions() -> Options
func RenderMath(tex: []u8, display: bool, out: []mut u8) -> Result
func Highlight(language: str, code: []u8, out: []mut u8) -> Result
func ExtractFrontmatter(src: []u8) -> Frontmatter
func SplitSlides(src: []u8, mut out: []mut SlideSlice) -> usize
func ParseDirectiveHeader(rawLine: []u8) -> DirectiveHeader
func ParseDirectiveAttrs(attrs: []u8, mut out: []mut DirectiveAttr) -> usize
func ParseAdmonitionHeader(text: []u8) -> AdmonitionHeader
func ParseComponentTag(src: []u8, at: usize, line: usize) -> ComponentTag
func ParseComponentAttrs(attrs: []u8, mut out: []mut ComponentAttr) -> usize
func CollectComponents(src: []u8, mut out: []mut ComponentTag) -> usize
func CollectDirectives(src: []u8, mut out: []mut DirectiveBlock) -> usize
func CollectFootnotes(src: []u8, mut out: []mut FootnoteEntry) -> usize
```

## x.scene3d

[Send scene updates](/docs/scene3d#send-scene-updates) to a WebGPU player with [`x.scene3d`](/api/x.scene3d). The `Scene` functions describe the scene. The `Gpu` functions write draw commands. To schedule compute, indirect draws and post-processing in a graph, see [Selena](/docs/scene3d#build-parallax).

- Types: `DrawCmdHeader`, `Aabb`, `SceneSyncHeader`, `CameraSync`, `TransformSync`, `MaterialSync`, `InstanceDelta`, `MeshSurface`, `MeshSync`.
- Values of `RenderPass`: `Opaque`, `AlphaMask`, `Transparent`, `Shadow`, `PostFX`.
- Constants: `MeshOpaque` = 0, `MeshAlpha` = 1, `MeshIndexUint16` = 0, `MeshIndexUint32` = 1, `SceneMaxPacketBytes` = 1048576.

```text
func RenderPassWritesDepth(pass: RenderPass) -> bool
func TransformPoint(m: mat4f, p: vec4f) -> vec4f
func AabbOverlaps(a: Aabb, b: Aabb) -> bool
func SceneMaxInstanceRows(color: u32) -> u32
func SceneBeginWire(mut b: []mut u8, id: u64, epoch: u32, objects: u32, cameras: u32, transforms: u32, materials: u32, instances: u32) -> usize
func ScenePutCamera(mut b: []mut u8, p: usize, view: []u8, projection: []u8, flags: u32) -> usize
func ScenePutTransform(mut b: []mut u8, p: usize, obj: u32, columns: []u8) -> usize
func ScenePutMaterial(mut b: []mut u8, p: usize, obj: u32, r: f32, g: f32, blue: f32, alpha: f32, roughness: f32, metallic: f32, flags: u32) -> usize
func ScenePutInstances(mut b: []mut u8, p: usize, obj: u32, first: u32, count: u32, color: u32, rows: []u8) -> usize
func SceneSealWire(mut b: []mut u8, n: usize) -> usize
func GpuBeginFrameV2(mut b: []mut u8, commands: usize, id: u64, epoch: u32, flags: u32, digest: []u8) -> bool
func GpuBulk(mut b: []mut u8, data: []u8) -> u32
func GpuResBuffer(mut b: []mut u8, handle: u32, size: u32, usage: u32)
func GpuResShader(mut b: []mut u8, handle: u32, artifact: u32, source: []u8)
func GpuResPipeline(mut b: []mut u8, handle: u32, shader: u32, descriptor: u32)
func GpuResBindGroup(mut b: []mut u8, handle: u32, pipeline: u32, group: u32, count: u32, entries: u32)
func GpuResTextureView(mut b: []mut u8, handle: u32, texture: u32, format: u32)
func GpuResTexture(mut b: []mut u8, handle: u32, width: u32, height: u32, format: u32, usage: u32)
func GpuResSampler(mut b: []mut u8, handle: u32, filter: u32, address: u32)
func GpuResSurfaceView(mut b: []mut u8, handle: u32)
func GpuOpWriteBuffer(mut b: []mut u8, handle: u32, offset: u32, data: []u8)
func GpuOpWriteTexture(mut b: []mut u8, handle: u32, width: u32, height: u32, pitch: u32, data: []u8)
func GpuOpBeginRenderPass(mut b: []mut u8, pass_id: u32, count: u32, colors: u32, depth: u32, samples: u32)
func GpuOpSetPipeline(mut b: []mut u8, handle: u32)
func GpuOpSetBindGroup(mut b: []mut u8, group: u32, handle: u32, count: u32, offsets: u32)
func GpuOpSetVertexBuffer(mut b: []mut u8, slot: u32, handle: u32, offset: u32, size: u32)
func GpuOpSetIndexBuffer(mut b: []mut u8, handle: u32, format: u32, offset: u32, size: u32)
func GpuOpDraw(mut b: []mut u8, vertices: u32, instances: u32, first: u32, first_instance: u32)
func GpuOpDrawIndexed(mut b: []mut u8, indices: u32, instances: u32, first: u32, base: i32, first_instance: u32)
func GpuOpEndPass(mut b: []mut u8)
func GpuOpSubmit(mut b: []mut u8) -> u32
func SceneInit(mut state: []mut u8) -> bool
func SceneNextFrame(state: []u8) -> u64
func SceneApplyWire(mut state: []mut u8, packet: []u8) -> bool
func SceneShader() -> []u8
func SceneDigest() -> []u8
func SceneEncodeFrameV2(mut state: []mut u8, packet: []u8, mut b: []mut u8) -> u32
func SceneBeginMeshWire(mut b: []mut u8, id: u64, epoch: u32, objects: u32, cameras: u32, transforms: u32, materials: u32, instances: u32) -> usize
func ScenePutMeshDrawCount(mut b: []mut u8, p: usize, obj: u32, count: u32) -> usize
func ScenePutMeshSurface(mut b: []mut u8, p: usize, width: u32, height: u32, w: u32, h: u32, rgba: []u8) -> usize
func ScenePutMeshSurfaceAsset(mut b: []mut u8, p: usize, width: u32, height: u32, w: u32, h: u32, id: u32) -> usize
func ScenePutMesh(mut b: []mut u8, p: usize, obj: u32, vertices: []u8, format: u32, indices: []u8) -> usize
func SceneMeshShader() -> []u8
func SceneMeshLitShader() -> []u8
func SceneMeshDigest() -> []u8
func SceneEncodeMeshFrameV2(mut state: []mut u8, packet: []u8, mut b: []mut u8) -> u32
func SceneEncodeMeshFrameWithShaderV2(mut state: []mut u8, packet: []u8, mut b: []mut u8, shader: []u8) -> u32
```

## x.textlayout

It reads TrueType fonts, places the letters with their kerning, breaks lines, and draws letters into a bitmap or an atlas for the graphics card. The sample under `x.font` measures a word with it.

Results with an `err` field use the numbers of the `TL_ERR_...` constants. 0 means that all went well.

- Types: `Utf8Rune`, `TableSpan`, `FontFace`, `FontParseResult`, `GlyphMetrics`, `OutlinePoint`, `OutlineContour`, `OutlineExtractResult`, `LigatureMatch`, `VarAxisInfo`, `OutlineCursor`, `CompFrame`, `ClusterOffset`, `ShapedGlyph`, `ShapeResult`, `LayoutToken`, `PrepareOptions`, `LayoutOptions`, `LineRange`, `LayoutMetrics`, `PrepareResult`, `LayoutResult`, `TokenCursor`.
- More types: `GlyphKey`, `AtlasRect`, `AtlasEntry`, `AtlasPackResult`, `AtlasLookupResult`, `GlyphAtlas`, `ShelfCursor`, `GlyphBitmapInfo`.
- Constants: `TL_OK` = 0, `TL_ERR_TRUNCATED` = 1, `TL_ERR_TTC` = 2, `TL_ERR_TABLE_DIR` = 3, `TL_ERR_TABLE_OOB` = 4, `TL_ERR_MISSING_TABLE` = 5, `TL_ERR_INVALID_METRICS` = 6, `TL_ERR_NO_CMAP` = 7, `TL_ERR_INVALID_UTF8` = 8, `TL_ERR_INVALID_GLYPH` = 9, `TL_ERR_BUFFER_FULL` = 10, `TL_ERR_INVALID_ARG` = 11, `TL_ERR_ATLAS_FULL` = 12, `TL_ERR_INVALID_OUTLINE` = 13.
- More constants: `TL_ERR_INVALID_RANGE` = 14, `WS_NORMAL` = 0, `WS_NOWRAP` = 1, `WS_PRE` = 2, `WS_PRE_WRAP` = 3, `WS_PRE_LINE` = 4, `OVERFLOW_CLIP` = 0, `OVERFLOW_ELLIPSIS` = 1, `DIR_LTR` = 0, `DIR_RTL` = 1, `DIR_TTB` = 2, `TOK_WORD` = 0, `TOK_SPACE` = 1, `TOK_TAB` = 2, `TOK_NEWLINE` = 3, `TOK_SOFT_HYPHEN` = 4, `TOK_BREAK` = 5, `MAX_COMPOSITE_DEPTH` = 4.
- More constants: `MAX_COMPOSITE_COMPONENTS` = 64.

```text
func DecodeUtf8(text: []u8, pos: usize) -> Utf8Rune
func IsValidUtf8(text: []u8) -> bool
func CountUtf8Runes(text: []u8) -> usize
func ParseFont(data: []u8) -> FontParseResult
func HasVariableTables(face: &FontFace) -> bool
func GetVarAxisCount(face: &FontFace) -> u16
func GetVarAxis(face: &FontFace, data: []u8, idx: u16) -> VarAxisInfo
func NormalizeVarCoord(face: &FontFace, data: []u8, axis_idx: u16, user_val: f64) -> f64
func GetVarAdvanceDelta(face: &FontFace, data: []u8, gid: u16, norm_coords: []f64) -> i16
func LookupGlyph(face: &FontFace, data: []u8, cp: u32) -> u16
func GetGlyphMetrics(face: &FontFace, data: []u8, gid: u16) -> GlyphMetrics
func GlyphAdvanceEm(face: &FontFace, data: []u8, gid: u16) -> f64
func LookupKernUnits(face: &FontFace, data: []u8, left_gid: u16, right_gid: u16) -> i16
func LookupKernEm(face: &FontFace, data: []u8, left_gid: u16, right_gid: u16) -> f64
func LookupLigature(face: &FontFace, data: []u8, glyphs: []u16, start: usize) -> LigatureMatch
func GetGlyphDataRange(face: &FontFace, data: []u8, gid: u16) -> TableSpan
func ExtractGlyphOutline(face: &FontFace, data: []u8, gid: u16, scale: f64, flatten_steps: i32, mut pts_out: []mut OutlinePoint, mut contours_out: []mut OutlineContour) -> OutlineExtractResult
func LookupGlyphFallback(primary: &FontFace, primary_data: []u8, fallback: &FontFace, fallback_data: []u8, cp: u32) -> u32
func ShapeText(face: &FontFace, data: []u8, text: []u8, apply_ligatures: bool, apply_kerning: bool, mut out: []mut ShapedGlyph) -> ShapeResult
func ShapeTextFallback(primary: &FontFace, primary_data: []u8, fallback: &FontFace, fallback_data: []u8, text: []u8, apply_ligatures: bool, apply_kerning: bool, mut out: []mut ShapedGlyph) -> ShapeResult
func MeasureTextWidth(face: &FontFace, data: []u8, text: []u8, font_size: f64, apply_kerning: bool) -> f64
func MeasureTextWidthFallback(primary: &FontFace, primary_data: []u8, fallback: &FontFace, fallback_data: []u8, text: []u8, font_size: f64, apply_kerning: bool) -> f64
func IsWhiteSpaceRune(cp: u32) -> bool
func IsLineStartProhibited(cp: u32) -> bool
func IsLineEndProhibited(cp: u32) -> bool
func PrepareTokens(text: []u8, opts: PrepareOptions, mut out: []mut LayoutToken) -> PrepareResult
func MeasureTokensMonospace(text: []u8, advance: f64, white_space: i32, mut tokens: []mut LayoutToken, token_count: usize)
func MeasureTokensFont(face: &FontFace, data: []u8, text: []u8, font_size: f64, white_space: i32, apply_kerning: bool, mut tokens: []mut LayoutToken, token_count: usize)
func MeasureTokensFontFallback(primary: &FontFace, primary_data: []u8, fallback: &FontFace, fallback_data: []u8, text: []u8, font_size: f64, white_space: i32, apply_kerning: bool, mut tokens: []mut LayoutToken, token_count: usize)
func LayoutRanges(text: []u8, tokens: []LayoutToken, token_count: usize, opts: LayoutOptions, mut lines_out: []mut LineRange) -> LayoutResult
func FormatLineText(text: []u8, line: &LineRange, tokens: []LayoutToken, white_space: i32, mut out: []mut u8) -> usize
func AtlasInit(a: &mut GlyphAtlas, width: i32, height: i32, padding: i32, mut entries: []mut AtlasEntry)
func AtlasReset(a: &mut GlyphAtlas, mut entries: []mut AtlasEntry)
func AtlasLen(a: &GlyphAtlas) -> usize
func AtlasOverflowCount(a: &GlyphAtlas) -> u64
func AtlasLookup(a: &GlyphAtlas, entries: []AtlasEntry, key: GlyphKey) -> AtlasLookupResult
func AtlasPack(a: &mut GlyphAtlas, mut entries: []mut AtlasEntry, key: GlyphKey, bitmap_width: i32, bitmap_height: i32) -> AtlasPackResult
func AtlasEvict(a: &mut GlyphAtlas, mut entries: []mut AtlasEntry, key: GlyphKey) -> bool
func Median3(a: f64, b: f64, c: f64) -> f64
func DecodeMSDF(r: f64, g: f64, b: f64) -> f64
func Median3Bytes(r: u8, g: u8, b: u8) -> u8
func DecodeMSDFByte(r: u8, g: u8, b: u8) -> u8
func SignedDistance(encoded: f64, pixel_range: f64) -> f64
func RasterizeSDF(pts: []OutlinePoint, contours: []OutlineContour, width: i32, height: i32, pixel_range: f64, mut pixels_out: []mut u8) -> GlyphBitmapInfo
func RasterizeMSDF(pts: []OutlinePoint, contours: []OutlineContour, width: i32, height: i32, pixel_range: f64, mut pixels_out: []mut u8) -> GlyphBitmapInfo
```

## x.font

This program draws a simple sans-serif font, writes it as a TrueType file in memory and measures a word with it:

```kuda
pkg main

import (
    x.font
    x.textlayout
)

var doc: font.FontDoc
var file: [200000]u8

func main() uses /io/stdout:wo {
    let dna = font.DefaultSansDNA()
    font.DocInit(&mut doc, "Demo", "Regular", dna)
    font.GenerateParametricASCII(&mut doc, dna)
    let made = font.EncodeTTF(&doc, file)
    println("{} bytes, error {}", made.len, made.err)

    let data = file[0..made.len]
    let parsed = textlayout.ParseFont(data)
    println("{} pixels wide", textlayout.MeasureTextWidth(&parsed.face, data, b"hello", 16.0, true))
}
```

```text
17420 bytes, error 0
38.080000 pixels wide
```

The module also reads fonts, checks them, and keeps only the letters that you need. The command `kuda font` does the same with files:

```sh
kuda font inspect demo.ttf
kuda font subset demo.ttf small.ttf hello
kuda font inspect small.ttf
```

```text
format=ttf upm=1000 glyphs=96 ascender=800 descender=-200 cmap_format=12 axes=1
format=ttf upm=1000 glyphs=5 ascender=800 descender=-200 cmap_format=12 axes=0
```

| Command | What it does |
| --- | --- |
| `kuda font inspect` | Shows the format, the number of glyphs, the heights and the number of variable axes |
| `kuda font lint` | Looks for nine kinds of mistakes, `KF001` to `KF009` |
| `kuda font decompile` | Turns a TrueType, WOFF or WOFF 2.0 font into a text file, `.kdfont`, that you can edit |
| `kuda font build` | Turns a `.kdfont` file into TrueType, WOFF or WOFF 2.0. `--instance wght=700` fixes the axes of a variable font. |
| `kuda font subset` | Keeps only the letters of a text |
| `kuda font specimen` | Draws a sheet with the letters as SVG |

Kuda reads its own WOFF files, but it refuses WOFF files with compressed tables and many WOFF 2.0 files that other tools made. [Typefaces and fonts](https://github.com/odvcencio/kuda/blob/main/docs/TYPEFACES_AND_FONTS.md) describes the text format, the limits and what each mistake means.

A document can also hold parts that several letters share (`AddComponent`), one distance for whole groups of letters (`SetKernClass`, `SetClassKern`), letters that replace one to three others (`AddSubstRule`), anchors for accents (`AddAnchor`) and names for points on the axes of a variable font (`AddVarInstance`).

- Types: `VarAxis`, `VarAxisMap`, `VarPointDelta`, `VarGlyphDelta`, `ParametricDNA`, `FontPoint`, `FontContour`, `GlyphEntry`, `KernPair`, `LigatureRule`, `FontDoc`, `EncodeResult`, `LintDiag`, `LintResult`, `TableRec`, `GlyphBuilder`, `KfBrWriter`, `KfBrReader`, `KfHuffDec`, `FontMeta`, `KernClass`, `ClassKern`, `GlyphAnchor`, `FontComponent`, `VarInstance`, `SubstRule`.
- Constants: `KF_OK` = 0, `KF_ERR_INVALID_ARG` = 1, `KF_ERR_BUFFER_FULL` = 2, `KF_ERR_PARSE` = 3, `KF_ERR_NOT_FOUND` = 4, `KF_ERR_BAD_WOFF` = 5, `KF_ERR_BAD_METRICS` = 6, `KF_ERR_BAD_KDFONT` = 7, `SERIF_NONE` = 0, `SERIF_SLAB` = 1, `SERIF_BRACKETED` = 2, `SERIF_WEDGE` = 3, `KF_LINT_MISSING_NOTDEF` = 1, `KF_LINT_WINDING` = 2, `KF_LINT_SELF_INTERSECT` = 3, `KF_LINT_EXTREMA` = 4.
- More constants: `KF_LINT_BASELINE` = 5, `KF_LINT_ADVANCE` = 6, `KF_LINT_BBOX` = 7, `KF_LINT_COLLISION` = 8, `KF_LINT_METRIC` = 9, `KF_MAX_GLYPHS` = 384, `KF_MAX_CONTOURS` = 4096, `KF_MAX_POINTS` = 32768, `KF_MAX_KERNS` = 512, `KF_MAX_LIGATURES` = 128, `KF_MAX_AXES` = 8, `KF_MAX_LINT` = 64.
- Limits of one glyph and of its parts: `KF_MAX_GLYPH_PTS` = 256, `KF_MAX_GLYPH_CONTOURS` = 16, `KF_MAX_COMPONENTS` = 64, `KF_MAX_COMP_PTS` = 2048, `KF_MAX_COMP_CONS` = 256, `KF_MAX_ANCHORS` = 512, `KF_MAX_SUBS` = 128.
- Limits of kerning classes: `KF_MAX_KERN_CLASSES` = 64, `KF_MAX_CLASS_MEMBERS` = 1024, `KF_MAX_CLASS_KERNS` = 512.
- Constants for variable fonts: `KF_MAX_AVAR_STOPS` = 8, `KF_MAX_VAR_REGIONS` = 16, `KF_MAX_MASTERS` = 8, `KF_MAX_MASTER_DELTAS` = 1536, `KF_MAX_MASTER_DPTS` = 98304, `KF_MAX_INSTANCES` = 16.

```text
func DefaultSansDNA() -> ParametricDNA
func DefaultMonoDNA() -> ParametricDNA
func DefaultSerifDNA() -> ParametricDNA
func DocInit(doc: &mut FontDoc, family: str, style: str, dna: ParametricDNA)
func FamilyName(doc: &FontDoc) -> str
func StyleName(doc: &FontDoc) -> str
func ValidateDNA(dna: &ParametricDNA) -> bool
func FindGlyph(doc: &FontDoc, cp: u32) -> i32
func GenerateParametricASCII(doc: &mut FontDoc, dna: ParametricDNA) -> i32
func SetGlyphOutline(doc: &mut FontDoc, cp: u32, advance: u16, pts: []FontPoint, contours: []FontContour) -> i32
func SetKernPair(doc: &mut FontDoc, left_cp: u32, right_cp: u32, value: i16) -> i32
func AddLigature(doc: &mut FontDoc, first_cp: u32, second_cp: u32, glyph_cp: u32) -> i32
func AddComponent(doc: &mut FontDoc, name: []u8, pts: []FontPoint, cons: []FontContour) -> i32
func SetKernClass(doc: &mut FontDoc, name: []u8, members: []u32) -> i32
func SetClassKern(doc: &mut FontDoc, left_name: []u8, right_name: []u8, value: i16) -> i32
func AddSubstRule(doc: &mut FontDoc, tag: u32, in_cps: []u32, out_cp: u32) -> i32
func AddAnchor(doc: &mut FontDoc, cp: u32, group: u8, is_mark: bool, x: i16, y: i16) -> i32
func AddVarInstance(doc: &mut FontDoc, name: []u8, tags: []u32, vals: []f64) -> i32
func SetAxisAvar(doc: &mut FontDoc, tag: u32, from_vals: []f64, to_vals: []f64) -> i32
func SetMasterDelta(doc: &mut FontDoc, tag: u32, peak_user_val: f64, cp: u32, d_adv: i16, dpts: []VarPointDelta) -> i32
func InstanceVariableFace(doc: &FontDoc, tags: []u32, vals: []f64, out_doc: &mut FontDoc) -> i32
func TransformFace(doc: &mut FontDoc, weight_delta: i16, italic_deg: f64, width_scale: f64, tracking_delta: i16, ink_trap: i16, corner_radius: i16) -> i32
func DecompileFont(data: []u8, doc: &mut FontDoc, codepoints: []u32, mut pts_scratch: []mut textlayout.OutlinePoint, mut cons_scratch: []mut textlayout.OutlineContour) -> i32
func FormatKdfont(doc: &FontDoc, mut out: []mut u8) -> usize
func ParseKdfont(src: []u8, doc: &mut FontDoc) -> i32
func EncodeTTF(doc: &FontDoc, mut out: []mut u8) -> EncodeResult
func EncodeWOFF1(ttf: []u8, mut out: []mut u8) -> EncodeResult
func DecodeWOFF1(woff: []u8, mut out: []mut u8) -> EncodeResult
func BrotliCompress(src: []u8, mut out: []mut u8) -> EncodeResult
func BrotliDecompress(src: []u8, mut out: []mut u8) -> EncodeResult
func EncodeWOFF2WithScratch(ttf: []u8, mut out: []mut u8, mut raw_stream: []mut u8, mut xform_buf: []mut u8, mut sub_buf: []mut u8) -> EncodeResult
func DecodeWOFF2WithScratch(woff2: []u8, mut out: []mut u8, mut raw_stream: []mut u8) -> EncodeResult
func SubsetTTF(ttf: []u8, codepoints: []u32, mut out: []mut u8) -> EncodeResult
func LintFace(doc: &FontDoc, mut diags: []mut LintDiag) -> LintResult
func RenderSpecimenSVG(doc: &FontDoc, hero_cp: u32, mut out: []mut u8) -> usize
```

## x.media

Reading single bits, a small audio codec (IMA ADPCM), comparing blocks of pixels, turning YUV colors into RGB, positions in an audio ring buffer, and clamped PCM mixing. The module also declares two capabilities, `MediaVideo` and `MediaAudio`.

- Types: `BitReaderState`, `ImaAdpcmState`, `AudioRingIdx`.

`MixPcm16Clamped` adds two sound samples of 16 bits and keeps the sum between -32767 and 32767.

```text
func BitReaderNew(byte_len: usize) -> BitReaderState
func ReadBit(data: []u8, mut st: BitReaderState) -> i32
func ReadBits(data: []u8, start_bit: usize, n: usize) -> u32
func ReadUe(data: []u8, start_bit: usize) -> u32
func ReadRice(data: []u8, start_bit: usize, k: usize) -> u32
func AdpcmEncodeSample(sample: i32, st: ImaAdpcmState) -> u8
func AdpcmDecodeSample(nib: u8, st: ImaAdpcmState) -> i32
func Sad4x4(a: []u8, stride_a: usize, b: []u8, stride_b: usize) -> u32
func YuvToRgbPixel(y: u8, u: u8, v: u8) -> u32
func AudioRingAvail(r: AudioRingIdx) -> u64
func AudioRingNextSlot(pos: u64, mask: u64) -> usize
func MixPcm16Clamped(a: i32, b: i32) -> i32
```

## x.netplay

In a game over the network, each machine computes the world from the same inputs, and a checksum shows whether they still agree:

```kuda
pkg main

import x.netplay

func play(presses: [3]u16) -> u64 {
    var state: u64 = 1
    for i, buttons in presses {
        state = netplay.RollbackStepWorld(state, i as u32, 0, 0, buttons)
    }
    return state
}

func main() uses /io/stdout:wo {
    println("same keys: {}", play([1, 0, 2]) == play([1, 0, 2]))
    println("other keys: {}", play([1, 0, 2]) == play([1, 1, 2]))
}
```

```text
same keys: true
other keys: false
```

`StepRngNext` gives random numbers that are the same everywhere for the same start. The functions compute only: you send the inputs yourself.

- Types: `InputFrame`, `StepRng`, `RollbackSlot`.
- Constants: `NETPLAY_MAGIC` = 19268, `NETPLAY_VERSION` = 1, `PKT_INPUT_FRAME` = 1, `PKT_INPUT_ACK` = 2, `PKT_CHECKSUM_SYNC` = 3, `PKT_ROLLBACK_REQ` = 4, `FNV64_OFFSET` = 14695981039346656037, `FNV64_PRIME` = 1099511628211.

```text
func StepRngNext(state: u64) -> u64
func Fnv64aStep(hash: u64, b: u8) -> u64
func InputFrameValid(f: InputFrame) -> bool
func RollbackStepWorld(state_hash: u64, frame: u32, ax: i16, ay: i16, buttons: u16) -> u64
```

## x.turboquant

For search in large lists of vectors, as in the TurboQuant paper (arXiv 2504.19874). This program packs four numbers of 4 bits into two bytes and unpacks them again:

```kuda
pkg main

import x.turboquant

func main() uses /io/stdout:wo {
    let codes: [4]u8 = [3, 15, 0, 7]
    var packed: [2]u8
    println("{} bytes", turboquant.Pack4bit(codes, packed))
    var back: [4]u8
    turboquant.Unpack4bit(packed, back, 4)
    println("{} {} {} {}", back[0], back[1], back[2], back[3])
}
```

```text
2 bytes
3 15 0 7
```

The other functions rotate a vector so that its numbers have similar sizes, pack 2 and 3 bits, and compare packed vectors without unpacking them.

```text
func L2NormSqF32(v: []f32) -> f32
func FwhtInplaceF32(mut v: []mut f32)
func Pack2bit(indices: []u8, mut dst: []mut u8) -> usize
func Unpack2bit(packed: []u8, mut dst: []mut u8, dim: usize)
func Pack3bit(indices: []u8, mut dst: []mut u8) -> usize
func Unpack3bit(packed: []u8, mut dst: []mut u8, dim: usize)
func Pack4bit(indices: []u8, mut dst: []mut u8) -> usize
func Unpack4bit(packed: []u8, mut dst: []mut u8, dim: usize)
func QjlSignDotU64(a: []u64, b: []u64) -> i64
func AdcScoreLut4bit(packed: []u8, lut: []f32, dim: usize) -> f32
```

## x.browser

This module exists only in programs for the target `browser`. [Web servers and pages](/docs/web-and-kdm) has a sample. Values of the page have the type `browser.Value`, and you use their fields and methods as in JavaScript. These names do what Kuda has no words for:

| Kuda | JavaScript |
| --- | --- |
| `browser.Global()` | `globalThis` |
| `browser.New(host.Date, 0)` | `new Date(0)` |
| `browser.Object.{ mode: "open", size: 3 }` | `{ mode: "open", size: 3 }` |
| `browser.Array(1, 2, 3)` | `[1, 2, 3]` |
| `browser.Type(value)` | `typeof value` |
| `browser.IsInstance(value, host.Date)` | `value instanceof Date` |
| `browser.Get(options, "width") ?? 640` | `options?.width ?? 640` |
| `browser.Invoke(item, "close")` | `item?.close?.()` |
| `browser.Undefined()` | `undefined` |
| `browser.U32(n)` and `browser.I32(n)` | `n >>> 0` and `n \| 0` |
| `browser.Await(promise)` | `await promise` |
| `browser.Try(run, recover)` | `run()`, and `recover(error)` if it throws |
| `browser.TryAsync(run, recover)` | The same for a function that waits. The result is a promise. |
| `browser.Throw(error)` | `throw error` |
| `browser.Extend(host.Object, setup, "bump", bump)` | A class that extends `Object`, with one method `bump` |

In this table `host` is `browser.Global()`. `setup` and `bump` are functions of your program. Their first parameter is the object itself.

A function or closure that calls `browser.Await` waits without stopping the page. This program loads a text when somebody clicks, and shows another one if that fails:

```kuda no_check
pkg page

import x.browser

func load() -> browser.Value {
    let answer = browser.Await(browser.Global().fetch("/note.txt"))
    return browser.Await(answer.text())
}

func sorry(error: browser.Value) -> str {
    return "No answer"
}

func main() {
    let page = browser.Global().document
    let note = page.querySelector("#note")
    page.querySelector("#load").onclick = |event: browser.Value| {
        note.textContent = "Loading"
        note.textContent = browser.Await(browser.TryAsync(load, sorry))
    }
}
```

```sh
kuda check --target=browser page.kd
kuda build --target=browser page.kd page.js
```

`--compact` after `--target=browser` makes the file smaller: 339 bytes instead of 519 for this program.

`defer` also runs when a promise fails. A file can import other JavaScript modules, and with `@export` it can be one. [The reference for browser programs](https://github.com/odvcencio/kuda/blob/main/docs/WEB_AND_GFX3D.md#write-browser-code-in-kuda) shows both, and lists the parts of Kuda that this target does not support.
