# Standard library

[[toc]]

These **62** embedded `std.*` modules (59 registered plus compiler-linked `std.text`, `std.sort`, and `std.crypto`) are inside the compiler. `x.browser` is linked only under `--target=browser`, alongside 7 `--browser=` WebGPU modules in `v0.26.0` (plus `std.gpu.pprof` added post-release in `fb025dea`). You import a module by its name, and there is nothing to download:

```kuda
pkg main

import std.collections

func main() uses /io/stdout:wo {
    var slots: [8]collections.MapSlot<str, i64>
    var ages: collections.Map<str, i64>
    ages.Init(slots)
    ages.Put("Ada", 36)
    ages.Put("Grace", 85)
    println("Ada is {}, Bob is {}", ages.Get("Ada") ?? 0, ages.Get("Bob") ?? 0)

    var room: [3]i64
    var squares: collections.List<i64> = collections.NewList(room)
    for n in 1..5 {
        println("{} fits: {}", n * n, squares.Push(n * n))
    }
    println("taken out: {}", squares.Pop() ?? 0)
}
```

```text
Ada is 36, Bob is 0
1 fits: true
4 fits: true
9 fits: true
16 fits: false
taken out: 9
```

Only the functions that you call end up in your program. Find a declaration by name in the [API reference](/api) or choose a module below to see its signatures and source files.

## The modules

| Module | What it is for |
| --- | --- |
| [`std.text`](/api/std.text) | Search, split, trim, parse and format text |
| [`std.json`](/api/std.json) | Read and write JSON |
| [`std.csv`](/api/std.csv) | Read and write CSV |
| [`std.toml`](/api/std.toml) | Read and write TOML |
| [`std.xml`](/api/std.xml) | Read and write XML |
| [`std.cbor`](/api/std.cbor) | Read and write CBOR |
| [`std.base64`](/api/std.base64) | Read and write Base64 |
| [`std.hex`](/api/std.hex) | Read and write hexadecimal digits |
| [`std.uuid`](/api/std.uuid) | Make and check random ids (UUID) |
| [`std.wire`](/api/std.wire) | Read and write numbers in binary data |
| [`std.decimal`](/api/std.decimal) | Money and other exact decimals |
| [`std.time`](/api/std.time) | Dates and times |
| [`std.collections`](/api/std.collections) | Lists, maps, sets, queues and arenas |
| [`std.sort`](/api/std.sort) | Sort, search and select |
| [`std.core`](/api/std.core) | Small helpers for numbers and bytes |
| [`std.task`](/api/std.task) | Checksums and parallel sums |
| [`std.path`](/api/std.path) | Take paths apart and join them |
| [`std.fs`](/api/std.fs) | Copy, delete and check whole trees, read and replace files |
| [`std.env`](/api/std.env) | Read settings from environment variables |
| [`std.http`](/api/std.http) | Write a web server, or send a request without encryption |
| [`std.https`](/api/std.https) | Fetch a file over HTTPS |
| [`std.url`](/api/std.url) | Take addresses apart and encode their parts |
| [`std.tls`](/api/std.tls) | TLS 1.3 client and server (`Accept`, `AcceptMtls`, `OfferAlpn`, hybrid PQ `X25519MLKEM768`) |
| [`std.web`](/api/std.web) | HTTP message helpers, WebSockets, SSE, signed sessions/CSRF, and GSXM DOM patches |
| [`std.mdpp`](/api/std.mdpp) | Render Markdown++ and TeX math into HTML at run time |
| [`std.textlayout`](/api/std.textlayout) | UTF-8, font parsing/authoring (`.kdfont`, TTF/WOFF), i18n/BiDi shaping, line breaking, and SDF/MSDF atlases |
| [`std.media`](/api/std.media) | Bitstream readers, IMA ADPCM, BT.709 YUV/RGB, and clamped PCM mixing |
| [`std.tar`](/api/std.tar) | Read tar archives |
| [`std.flate`](/api/std.flate) | Unpack gzip and DEFLATE data |
| [`std.plan9`](/api/std.plan9) | Read and write files over the 9P protocol, and check the seal of a program |
| [`std.cell`](/api/std.cell) | Supervise Linux sealed workers and pinned macOS/Windows desktop workers over framed pipes |
| [`std.mesh`](/api/std.mesh) | Post-quantum mesh handshakes, replay windows, and authenticated UDP sessions |
| [`std.crypto`](/api/std.crypto) | SHA-256, HMAC, checksums and safe comparison |
| [`std.aead`](/api/std.aead) | Encrypt and check a message |
| [`std.sha512`](/api/std.sha512) | SHA-384 and SHA-512 |
| [`std.x25519`](/api/std.x25519) | Agree on a key with another machine |
| [`std.x509`](/api/std.x509) | Read and check certificates |
| [`std.ec`](/api/std.ec) | Check ECDSA signatures |
| [`std.rsa`](/api/std.rsa) | Check RSA signatures |
| [`std.bigmod`](/api/std.bigmod) | Arithmetic with very large numbers |
| [`std.pqc`](/api/std.pqc) | Agree on a key with ML-KEM-768 |
| [`std.mldsa`](/api/std.mldsa) | Sign and check with ML-DSA-65 |
| [`std.factotum`](/api/std.factotum) | Keep secret keys in one place, and sign and seal with them |
| [`std.math`](/api/std.math) | Exponentials, logarithms, angles and rounding |
| [`std.sci`](/api/std.sci) | Statistics, signals, certified `Interval64` transcendentals, strided views, reverse-mode AD, and TurboQuant |
| [`std.math3d`](/api/std.math3d) | Vectors, rotations and matrices |
| [`std.space`](/api/std.space) | Positions that know their space |
| [`std.keyframes`](/api/std.keyframes) | Values that change over time, and soft starts and stops |
| [`std.camera`](/api/std.camera) | Right-handed cameras, 35 mm lenses, rays, focus, and WebGPU projections |
| [`std.color`](/api/std.color) | CIE 1931 colorimetry, color-space matrices, spectral transport, and ACES 2.0 transforms |
| [`std.imageqa`](/api/std.imageqa) | CIEDE2000, SSIM, high-pass ratios, luminance stats, and worst-tile diffing |
| [`std.window`](/api/std.window) | Native desktop windows, frame/Vulkan presentation, overlays, and input polling |
| [`std.evdev`](/api/std.evdev) | Pure Linux `input_event` mouse packet decoder for direct display and replay tests |
| [`std.gpu`](/api/std.gpu) | Coarse `/gpu` KFG4 frame graphs, cache keys, lease-aware LRU, and compute dispatches |
| [`std.scene`](/api/std.scene) | Describe a scene in layers |
| [`std.scene3d`](/api/std.scene3d) | Wire packets and WebGPU command encoding for 3D scenes |
| [`std.stage`](/api/std.stage) | USD-like layered composition with opinions, references, variants, and time samples |
| [`std.usda`](/api/std.usda) | OpenUSD ASCII (`#usda 1.0`) import/export into caller-owned `std.stage` buffers |
| [`std.mtlx`](/api/std.mtlx) | MaterialX 1.39.4 OpenPBR XML export (including texture maps) |
| [`std.render`](/api/std.render) | CPU/GPU path tracer with ReSTIR, SVGF denoising, inverse OpenPBR, and LPE AOVs |
| [`std.studio`](/api/std.studio) | Studio rendering sessions with CLI and MCP JSON bridges |
| [`std.selena`](/api/std.selena) | Compile shaders, run graphs of GPU passes, work on meshes, write images |

Some functions need no module at all. `fs`, `net`, `io`, `os`, `proc`, `clock`, `str` and parts of `math` are built in, and `kuda api builtins` lists them.

## How the functions work

### You give the memory

A function that makes a text takes a buffer and gives back the part that it filled. Nothing allocates in secret.

### The result says how it can fail

Four forms cover nearly all functions:

| Result | When | How to use it |
| --- | --- | --- |
| `?T` | There may be no answer, or the buffer is too short | `text.FindByte(line, 61) ?? line.len` |
| `T ! Err` | The cause matters. Each cause has a name. | `?` passes it on, `match` handles each |
| `!T` | The system refused, for example because a file is missing. The error is its number. | `?` passes it on, `.err` is the number |
| `bool` | A question, or a write that did not fit | `if !list.Push(4) { ... }` |

[Errors and recovery](/docs/errors-and-recovery) explains the first three. A module that has been replaced in part keeps its old names. They still work, and `kuda check .` tells you the new one with `KD7018`.

### Permissions are in the signature

A signature with `uses /net:rw` says that the function needs the network. One that takes random bytes from the system, such as `uuid.V4`, says `uses /rand:ro`. The functions without such a line only compute.

As of `v0.26.0` (`#715`), **every non-hidden function (exported or private) and every callback** must declare its minimal `uses` rows (`KD4201`). Transitive capabilities propagate through every caller up to `main`, and `kuda.toml` allowlists enforce a project-wide upper bound (`KD4202`). [Capabilities](/docs/capabilities) lists all resources and `@audited_unsafe`.

## Text and data formats

### std.text

The functions take and give bytes, `[]u8`. `line[..]` and `s.bytes()` make bytes from other texts, and `.as_str()` makes a `str`. `StringBuilder` builds a longer text in a buffer that you give it.

```kuda
pkg main

import std.text

func main() uses /io/stdout:wo {
    let line = b"port = 8080"
    let at = text.FindByte(line, 61) ?? line.len
    println("name: {}", text.TrimAscii(line[..at]))

    match text.ParseUint(text.TrimAscii(line[at + 1..])) {
        Result.Ok(n) => println("number: {}", n),
        text.NumberErr.Empty => println("no number"),
        text.NumberErr.BadDigit(place) => println("wrong digit at {}", place),
        text.NumberErr.Range => println("too large"),
    }

    var space: [64]u8
    println("{}", text.EscapeHtml(b"a < b", space) ?? b"")
    println("{}", text.EncodeBase64(b"kuda", space) ?? b"")
}
```

```text
name: port
number: 8080
a &lt; b
a3VkYQ==
```

`Cut` splits at the first separator and gives both sides as a tuple. 61 is the character `=`.

```kuda
pkg main

import std.text

func main() uses /io/stdout:wo {
    let (name, value) = text.Cut(b"port = 8080", 61) ?? (b"", b"")
    println("{} is {}", text.TrimAscii(name), text.TrimAscii(value))
}
```

```text
port is 8080
```

`Splice` replaces one part of a text and `SpliceMany` several. `ParseUintList` reads numbers with a separator, such as `3,15,7`.

For a short text with values in it you need no module: `format(space, "{name}-{id:04}")` writes into the buffer `space` and gives a `?str`. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#build-a-text-in-a-buffer) has the rules.

- Types: `SplitSpan`, `Parsed<T>`, `Edit`, `DecimalScan`, `Codepoint`, `StringBuilder`, `DecimalDigits`.
- Errors of `NumberErr`: `Empty`, `BadDigit(usize)`, `Range`.
- Errors of `Utf8Err`: `End`, `Truncated`, `Invalid`.
- Errors of `CodecErr`: `Truncated`, `BadByte(usize)`, `Short`.
- Old names: `IndexOfByte` (use `FindByte`), `LastIndexOfByte` (use `FindLastByte`), `IndexOfSub` (use `Find`), `ParseU64` (use `ParseUint`), `ParseI64` (use `ParseInt`), `ParseHexU64` (use `ParseHex`), `FmtU64` (use `FormatU64`), `FmtI64` (use `FormatI64`), `FmtHexU64` (use `FormatHexU64`), `UTF8Next` (use `NextCodepoint`), `AppendByte` (use `StringBuilder.AppendByte`).
- More old names: `AppendStr` (use `StringBuilder.Append`), `AppendCodepoint` (use `StringBuilder.AppendCodepoint`), `BuilderString` (use `StringBuilder.String`), `BuilderReset` (use `StringBuilder.Reset`), `ParseF64` (use `ParseFloat`), `FmtF64` (use `FormatF64`), `Base64Encode` (use `EncodeBase64`), `Base64Decode` (use `FromBase64`).
- More old names: `Base64UrlEncode` (use `EncodeBase64Url`), `Base64UrlDecode` (use `FromBase64Url`), `HtmlEscape` (use `EscapeHtml`), `UrlEncode` (use `EncodeUrl`), `UrlDecode` (use `FromUrl`), `FormDecode` (use `FromForm`).

```text
func IsAsciiWs(b: u8) -> bool
func FindByte(data: []u8, needle: u8) -> ?usize
func FindLastByte(data: []u8, needle: u8) -> ?usize
func Find(hay: []u8, needle: []u8) -> ?usize
func EqIgnoreAsciiCase(a: []u8, b: []u8) -> bool
func TrimAscii(data: []u8) -> []u8
func TrimPrefix(data: []u8, prefix: []u8) -> []u8
func TrimSuffix(data: []u8, suffix: []u8) -> []u8
func Splice(src: []u8, start: usize, end: usize, replacement: []u8, mut dst: []mut u8) -> ?usize
func SpliceMany(src: []u8, edits: []Edit, mut dst: []mut u8) -> ?usize
func SplitNextStart(data: []u8, pos: usize, delim: u8) -> usize
func SplitNextEnd(data: []u8, start: usize, delim: u8) -> usize
func SplitNext(data: []u8, pos: usize, delim: u8) -> ?SplitSpan
func Cut(data: []u8, delim: u8) -> ?([]u8, []u8)
func ScanU64(data: []u8, limit: u64) -> DecimalScan
func ParseUint(data: []u8) -> u64 ! NumberErr
func ParseUintList(data: []u8, separator: u8, mut out: []mut u64) -> ?usize
func ParseInt(data: []u8) -> i64 ! NumberErr
func ParseHex(data: []u8) -> u64 ! NumberErr
func FormatU64(v: u64, mut out: []mut u8) -> ?[]u8
func FormatI64(v: i64, mut out: []mut u8) -> ?[]u8
func FormatHexU64(v: u64, mut out: []mut u8) -> ?[]u8
func NextCodepoint(data: []u8, pos: usize) -> Codepoint ! Utf8Err
func ValidUTF8(data: []u8) -> bool
func LowerASCII(b: u8) -> u8
func UpperASCII(b: u8) -> u8
func NewStringBuilder(mut buf: []mut u8) -> StringBuilder
func (b: &StringBuilder) Len() -> usize
func (b: &StringBuilder) Cap() -> usize
func (b: &StringBuilder) Remaining() -> usize
func (b: &StringBuilder) Bytes() -> []u8
func (b: &StringBuilder) String() -> str
func (b: &mut StringBuilder) Reset()
func (b: &mut StringBuilder) Append(s: str) -> bool
func (b: &mut StringBuilder) AppendByte(value: u8) -> bool
func (b: &mut StringBuilder) AppendCodepoint(cp: u32) -> bool
func (b: &mut StringBuilder) AppendI64(value: i64) -> bool
func (b: &mut StringBuilder) AppendU64(value: u64) -> bool
func (b: &mut StringBuilder) AppendHex(value: u64) -> bool
func (b: &mut StringBuilder) AppendF64(value: f64, precision: usize) -> bool
func LowerUnicode(cp: u32) -> u32
func UpperUnicode(cp: u32) -> u32
func ParseFloat(data: []u8) -> f64 ! NumberErr
func FormatF64(value: f64, precision: usize, scientific: bool, width: usize, pad: u8, mut out: []mut u8) -> ?[]u8
func Bad() -> usize
func Put(mut dst: []mut u8, at: usize, src: []u8) -> usize
func Byte(mut dst: []mut u8, at: usize, b: u8) -> usize
func EqIgnoreCaseASCII(a: []u8, b: []u8) -> bool
func Equal(a: []u8, b: []u8) -> bool
func FromBase64(data: []u8, mut out: []mut u8) -> []u8 ! CodecErr
func FromBase64Url(data: []u8, mut out: []mut u8) -> []u8 ! CodecErr
func FromUrl(data: []u8, mut out: []mut u8) -> []u8 ! CodecErr
func FromForm(data: []u8, mut out: []mut u8) -> []u8 ! CodecErr
func EncodeBase64(data: []u8, mut out: []mut u8) -> ?[]u8
func EncodeBase64Url(data: []u8, mut out: []mut u8) -> ?[]u8
func EscapeHtml(data: []u8, mut out: []mut u8) -> ?[]u8
func EncodeUrl(data: []u8, mut out: []mut u8) -> ?[]u8
```

### std.json

To turn a struct into JSON and back, use `@derive(Json)`: [Generics and traits](/docs/generics-and-traits) shows how. This module is for JSON without a fixed shape. A writer keeps its first error, so you check once, with `JsonText`.

```kuda
pkg main

import std.json

func main() uses /io/stdout:wo {
    var space: [128]u8
    var w = json.JsonInit(space.len)
    json.ObjBegin(&mut w, space)
    json.Key(&mut w, space, b"name")
    json.StrVal(&mut w, space, b"Ada \"the first\"")
    json.Key(&mut w, space, b"age")
    json.I64Val(&mut w, space, 36)
    json.ObjEnd(&mut w, space)
    let written = json.JsonText(&w, space)
    guard written.err == 0 else {
        return
    }
    println("{}", written.val)

    match json.Field(written.val, b"age") {
        Result.Ok(span) => println("age: {}", written.val[span.start..span.end]),
        _ => println("no age"),
    }
}
```

```text
{"name":"Ada \"the first\"","age":36}
age: 36
```

- Types: `JsonBuf`, `JsonSpan`, `JsonI64`, `JsonBool`, `ArrIter`, `ObjIter`, `JsonEntry`.
- Errors of `JsonWriteErr`: `Short`, `Unbalanced`.
- Errors of `JsonErr`: `End`, `Syntax(usize)`, `Range(usize)`, `Depth(usize)`.
- Errors of `KeyErr`: `Missing`.
- Constants: `MaxDepth` = 64.
- Old names: `ScanString` (use `ReadString`), `ScanBool` (use `ReadBool`), `ScanI64` (use `ReadI64`), `SkipValue` (use `ReadValue`), `FindFieldValue` (use `Field`).

```text
func JsonInit(cap: usize) -> JsonBuf
func JsonText(w: &JsonBuf, out: []u8) -> []u8 ! JsonWriteErr
func ObjBegin(w: &mut JsonBuf, mut out: []mut u8)
func ObjEnd(w: &mut JsonBuf, mut out: []mut u8)
func ArrBegin(w: &mut JsonBuf, mut out: []mut u8)
func ArrEnd(w: &mut JsonBuf, mut out: []mut u8)
func Key(w: &mut JsonBuf, mut out: []mut u8, name: []u8)
func StrVal(w: &mut JsonBuf, mut out: []mut u8, val: []u8)
func U64Val(w: &mut JsonBuf, mut out: []mut u8, val: u64)
func I64Val(w: &mut JsonBuf, mut out: []mut u8, val: i64)
func F64Val(w: &mut JsonBuf, mut out: []mut u8, val: f64)
func BoolVal(w: &mut JsonBuf, mut out: []mut u8, val: bool)
func NullVal(w: &mut JsonBuf, mut out: []mut u8)
func SkipWs(data: []u8, pos: usize) -> usize
func ReadString(data: []u8, pos: usize) -> JsonSpan ! JsonErr
func UnescapeString(raw: []u8, mut out: []mut u8) -> []u8 ! JsonErr
func ReadBool(data: []u8, pos: usize) -> JsonBool ! JsonErr
func ReadI64(data: []u8, pos: usize) -> JsonI64 ! JsonErr
func ReadU64(s: []u8) -> u64 ! JsonErr
func ReadF64(s: []u8) -> f64 ! JsonErr
func ReadValue(data: []u8, pos: usize) -> JsonSpan ! JsonErr
func NewArrIter(data: []u8) -> ArrIter ! JsonErr
func (it: &mut ArrIter) Next() -> []u8 ! JsonErr
func NewObjIter(data: []u8) -> ObjIter ! JsonErr
func (it: &mut ObjIter) Next() -> JsonEntry ! JsonErr
func Field(data: []u8, key: []u8) -> JsonSpan ! (JsonErr | KeyErr)
```

### std.csv

The separator is a tab or any printable ASCII character but `"`. 44 is the comma.

```kuda
pkg main

import std.csv

func show(data: []u8) -> void ! csv.CsvErr uses /io/stdout:wo {
    var reader = csv.NewReader(data, 44)?
    var space: [64]u8
    while true {
        let field = csv.Next(&mut reader, space)?
        if field.eof {
            return
        }
        println("{}, last in its row: {}", field.value, field.row_end)
    }
}

func main() uses /io/stdout:wo {
    match show(b"name,city\nAda,\"London, UK\"\n") {
        Result.Ok => println("done"),
        csv.CsvErr.Syntax(place) => println("wrong at byte {}", place),
        _ => println("cannot read this"),
    }
}
```

```text
name, last in its row: false
city, last in its row: true
Ada, last in its row: false
London, UK, last in its row: true
done
```

- Types: `CsvReader`, `CsvField`, `CsvWriter`.
- Errors of `CsvErr`: `Delimiter`, `Syntax(usize)`, `End`, `Short`.
- Constants: `Comma` = 44.

```text
func NewReader(data: []u8, delimiter: u8) -> CsvReader ! CsvErr
func Next(r: &mut CsvReader, mut out: []mut u8) -> CsvField ! CsvErr
func NewWriter(mut out: []mut u8, delimiter: u8, crlf: bool) -> CsvWriter ! CsvErr
func WriteField(w: &mut CsvWriter, value: []u8)
func EndRow(w: &mut CsvWriter)
func Written(w: &CsvWriter) -> []u8 ! CsvErr
```

### std.toml

`Next` gives one table or one key at a time. Read until `Eof` to check the whole file.

```kuda
pkg main

import std.toml

func show(data: []u8) -> void ! toml.TomlErr uses /io/stdout:wo {
    var reader = toml.NewReader(data)
    while true {
        let token = toml.Next(&mut reader)?
        if token.kind == toml.TomlKind.Eof {
            return
        }
        if token.kind == toml.TomlKind.Table {
            println("table {}", token.key)
        } else if token.kind == toml.TomlKind.Integer {
            println("{} is the number {}", token.key, toml.ReadInt(token.raw)?)
        } else {
            println("{} is {}", token.key, token.raw)
        }
    }
}

func main() uses /io/stdout:wo {
    match show(b"[server]\nport = 8080\nname = \"kuda\"\n") {
        Result.Ok => println("done"),
        _ => println("this is not TOML"),
    }
}
```

```text
table server
port is the number 8080
name is "kuda"
done
```

- Types: `TomlToken`, `KeyPart`, `TomlReader`, `Container`, `TomlBuf`.
- Values of `TomlKind`: `Eof`, `Table`, `ArrayTable`, `String`, `Integer`, `Float`, `Boolean`, `Array`, `Inline`, `DateTime`.
- Values of `Number`: `Integer(i64)`, `Real(f64)`.
- Values of `KeyKind`: `Implicit`, `Dotted`, `Table`, `ArrayTable`, `Value`.
- Errors of `TomlErr`: `Syntax`, `Range`, `Duplicate`, `Depth`, `Capacity`, `Short`.
- Constants: `MaxDepth` = 32.

```text
func ReadString(raw: []u8, mut out: []mut u8) -> []u8 ! TomlErr
func ReadInt(raw: []u8) -> i64 ! TomlErr
func ReadFloat(raw: []u8) -> f64 ! TomlErr
func ReadBool(raw: []u8) -> bool ! TomlErr
func NewReader(data: []u8) -> TomlReader
func Items(raw: []u8) -> TomlReader ! TomlErr
func Next(r: &mut TomlReader) -> TomlToken ! TomlErr
func Validate(data: []u8) -> void ! TomlErr
func ReadValue(raw: []u8) -> TomlToken ! TomlErr
func TomlInit(mut out: []mut u8) -> TomlBuf
func Table(w: &mut TomlBuf, name: []u8)
func TablePath(w: &mut TomlBuf, path: [][]u8)
func Key(w: &mut TomlBuf, name: []u8)
func KeyPath(w: &mut TomlBuf, path: [][]u8)
func StringVal(w: &mut TomlBuf, data: []u8)
func IntVal(w: &mut TomlBuf, n: i64)
func FloatVal(w: &mut TomlBuf, n: f64)
func BoolVal(w: &mut TomlBuf, v: bool)
func ArrBegin(w: &mut TomlBuf)
func ArrEnd(w: &mut TomlBuf)
func RawVal(w: &mut TomlBuf, raw: []u8)
func TomlText(w: &TomlBuf) -> []u8 ! TomlErr
```

### std.xml

It reads one document of UTF-8 text. Document types (DTDs) and entities of your own are refused. An element can have 32 attributes, and 64 levels fit into each other. `@derive(Xml)` reads and writes structs.

- Types: `Reference`, `XmlBuf`, `XmlTok`, `XmlAttr`, `XmlReader`.
- Values of `XmlKind`: `Start`, `Empty`, `End`, `Text`, `CData`, `Comment`, `PI`, `Decl`, `EOF`.
- Errors of `XmlErr`: `Syntax`, `End`, `Mismatch`, `Duplicate`, `Limit`, `Short`.

```text
func UnescapeEntity(raw: []u8, mut out: []mut u8) -> []u8 ! XmlErr
func XmlInit(mut out: []mut u8) -> XmlBuf
func Decl(w: &mut XmlBuf)
func ElemBegin(w: &mut XmlBuf, name: []u8)
func Attr(w: &mut XmlBuf, name: []u8, value: []u8)
func Text(w: &mut XmlBuf, value: []u8)
func ElemEnd(w: &mut XmlBuf, name: []u8)
func EmptyElem(w: &mut XmlBuf, name: []u8)
func XmlText(w: &XmlBuf) -> []u8 ! XmlErr
func NewXmlReader(data: []u8) -> XmlReader
func NextAttr(r: &mut XmlReader) -> XmlAttr ! XmlErr
func Next(r: &mut XmlReader) -> XmlTok ! XmlErr
```

### std.cbor

CBOR is a binary format like JSON (RFC 8949). The writer gives the same bytes for the same data each time. The keys of a map must come in order.

- Types: `FloatWord`, `Encoder`, `Item`, `Frame`, `Decoder`.
- Values of `EncodeStatus`: `Ok`, `Short`, `Reserved`.
- Values of `Kind`: `Uint`, `Nint`, `Bytes`, `Text`, `Array`, `Map`, `Bool`, `Null`, `Undefined`, `Simple`, `Float`.
- Errors of `CborErr`: `End`, `Short`, `Syntax`, `NonCanonical`, `Utf8`, `Depth`, `Trailing`.
- Constants: `MajorUint` = 0, `MajorNint` = 32, `MajorBytes` = 64, `MajorText` = 96, `MajorArray` = 128, `MajorMap` = 160, `MajorSimple` = 224, `SimpleFalse` = 20, `SimpleTrue` = 21, `SimpleNull` = 22, `SimpleUndefined` = 23.

```text
func NewEncoder(mut out: []mut u8) -> Encoder
func WriteUint(w: &mut Encoder, n: u64)
func WriteNint(w: &mut Encoder, n: u64)
func WriteInt(w: &mut Encoder, n: i64)
func WriteBytes(w: &mut Encoder, data: []u8)
func WriteText(w: &mut Encoder, data: []u8)
func WriteArray(w: &mut Encoder, count: u64)
func WriteMap(w: &mut Encoder, pairs: u64)
func WriteSimple(w: &mut Encoder, n: u8)
func WriteBool(w: &mut Encoder, value: bool)
func WriteNull(w: &mut Encoder)
func WriteUndefined(w: &mut Encoder)
func WriteF64(w: &mut Encoder, value: f64)
func WriteF32(w: &mut Encoder, value: f32)
func Written(w: &Encoder) -> []u8 ! CborErr
func NewDecoder(data: []u8) -> Decoder
func Next(r: &mut Decoder) -> Item ! CborErr
func Finish(r: &Decoder) -> void ! CborErr
func Validate(data: []u8) -> void ! CborErr
```

### std.base64

`Encode` and `Decode` use the usual alphabet with `+` and `/`. The functions with `URL` in the name use `-` and `_`, for addresses and file names. `EncodedLen` and `DecodedMaxLen` say how large your buffer must be. The decoders refuse everything that is not exact Base64.

```kuda
pkg main

import std.base64

func main() uses /io/stdout:wo {
    var space: [64]u8
    let n = base64.Encode(b"Kuda!", space)
    println("{}", space[0..n.val].as_str())

    var back: [64]u8
    let m = base64.Decode(space[0..n.val], back)
    println("{} bytes, error {}", m.val, m.err)
    println("{}", back[0..m.val].as_str())
}
```

```text
S3VkYSE=
5 bytes, error 0
Kuda!
```

- Errors of `Base64Err`: `BadLength`, `BadByte(usize)`, `Short`.

```text
func EncodedLen(n: usize) -> usize
func DecodedMaxLen(n: usize) -> usize
func Encode(src: []u8, mut dst: []mut u8) -> usize ! Base64Err
func Decode(src: []u8, mut dst: []mut u8) -> usize ! Base64Err
func EncodeURL(src: []u8, mut dst: []mut u8) -> usize ! Base64Err
func EncodeURLRaw(src: []u8, mut dst: []mut u8) -> usize ! Base64Err
func DecodeURL(src: []u8, mut dst: []mut u8) -> usize ! Base64Err
```

### std.hex

Two digits stand for each byte. `Encode` writes small letters and `EncodeUpper` capital ones. `Decode` takes both. `EncodedLen` and `DecodedLen` say how large your buffer must be.

```kuda
pkg main

import std.hex

func main() uses /io/stdout:wo {
    var space: [16]u8
    let n = hex.Encode(b"Kuda", space) ?? 0
    println("{}", space[0..n].as_str())

    var back: [8]u8
    match hex.Decode(b"4b75zz", back) {
        Result.Ok(m) => println("{} bytes", m),
        hex.HexErr.OddLength => println("a digit is missing"),
        hex.HexErr.InvalidByte => println("not a hex digit"),
        hex.HexErr.BufferTooSmall => println("buffer too small"),
    }
}
```

```text
4b756461
not a hex digit
```

- Errors of `HexErr`: `OddLength`, `InvalidByte`, `BufferTooSmall`.

```text
func EncodedLen(n: usize) -> usize
func DecodedLen(n: usize) -> usize
func Encode(src: []u8, mut dst: []mut u8) -> usize ! HexErr
func EncodeUpper(src: []u8, mut dst: []mut u8) -> usize ! HexErr
func Decode(src: []u8, mut dst: []mut u8) -> usize ! HexErr
func IsValid(src: []u8) -> bool
```

### std.uuid

A UUID is an id of 16 bytes that a program can make without asking anyone. `V4` makes a random one (version 4 of RFC 4122), so it needs `/rand:ro`. `Format` writes it as 36 characters, such as `9f1c2e4a-0b7d-4c55-8a3e-6d2f90b1c7e4`. `Parse` reads that form, with small or capital letters.

```kuda
pkg main

import std.uuid

func main() uses /rand:ro, /io/stdout:wo {
    let id = uuid.V4()
    guard id.err == 0 else {
        return
    }
    var space: [36]u8
    let n = uuid.Format(id.val, space) ?? 0
    let same = uuid.Parse(space[0..n])
    println("{} characters, same: {}", n, same.err == 0 && uuid.Equal(id.val, same.val))
    println("{}", uuid.IsValid(b"not-an-id"))
}
```

```text
36 characters, same: true
false
```

- Types: `Uuid`.
- Errors of `UuidErr`: `InvalidLength`, `InvalidHex`, `InvalidDash`, `BufferTooSmall`.

```text
func V4() -> !Uuid uses /rand:ro
func Format(u: Uuid, mut dst: []mut u8) -> usize ! UuidErr
func Parse(s: []u8) -> Uuid ! UuidErr
func IsValid(s: []u8) -> bool
func Equal(a: Uuid, b: Uuid) -> bool
```

### std.wire

A reader keeps its first error, so you can read several values and check once. `LE` means that the lowest byte comes first, and `BE` the highest. For a fixed layout, `@wire` structs are shorter: see [Types and wire layout](/docs/types-and-wire).

```kuda
pkg main

import std.wire

func read(data: []u8) -> u32 ! wire.WireErr {
    var r = wire.NewByteReader(data)
    let kind = wire.ReadU16BE(&mut r)
    let size = wire.ReadU32LE(&mut r)
    r.Check()?
    return size + kind as u32
}

func main() uses /io/stdout:wo {
    println("{}", read(b"\x00\x01\x05\x00\x00\x00") ?? 0)
    println("{}", read(b"\x00\x01\x05") ?? 0)
}
```

```text
6
0
```

- Types: `GsxmHeader`, `CellbinHeader`, `ByteReader`, `ByteWriter`.
- Errors of `HeaderErr`: `Magic`, `Version(u32)`, `Size(u32)`, `Alignment(u64)`.
- Errors of `WireErr`: `End`, `Overflow`, `Short`.
- Errors of `CursorError`: `Ok`, `Eof`, `Overflow`.
- Constants: `GSXM_MAGIC` = 1297634119, `GSXM_VERSION` = 1, `GSXM_ABI_VERSION` = 5.
- Old names: `GsxmHeaderValid` (use `CheckGsxmHeader`), `CellbinHeaderValid` (use `CheckCellbinHeader`), `UvarintEncode` (use `EncodeUvarint`), `UvarintDecode` (use `DecodeUvarint`).

```text
func CheckGsxmHeader(hdr: GsxmHeader) -> void ! HeaderErr
func CheckCellbinHeader(hdr: CellbinHeader) -> void ! HeaderErr
func WirePageAlign4k(size: u64) -> u64
func Crc32Ieee(data: []u8) -> u32
func UvarintLen(v: u64) -> usize
func EncodeUvarint(v: u64, mut dst: []mut u8) -> ?[]u8
func DecodeUvarint(src: []u8) -> u64 ! WireErr
func NewByteReader(data: []u8) -> ByteReader
func NewByteWriter(mut data: []mut u8) -> ByteWriter
func (r: &ByteReader) Check() -> void ! WireErr
func (w: &ByteWriter) Written() -> []u8 ! WireErr
func ReadU8(r: &mut ByteReader) -> u8
func WriteU8(w: &mut ByteWriter, value: u8) -> bool
func ReadI8(r: &mut ByteReader) -> i8
func WriteI8(w: &mut ByteWriter, value: i8) -> bool
func ReadU16LE(r: &mut ByteReader) -> u16
func WriteU16LE(w: &mut ByteWriter, value: u16) -> bool
func ReadI16LE(r: &mut ByteReader) -> i16
func WriteI16LE(w: &mut ByteWriter, value: i16) -> bool
func ReadU16BE(r: &mut ByteReader) -> u16
func WriteU16BE(w: &mut ByteWriter, value: u16) -> bool
func ReadI16BE(r: &mut ByteReader) -> i16
func WriteI16BE(w: &mut ByteWriter, value: i16) -> bool
func ReadU32LE(r: &mut ByteReader) -> u32
func WriteU32LE(w: &mut ByteWriter, value: u32) -> bool
func ReadI32LE(r: &mut ByteReader) -> i32
func WriteI32LE(w: &mut ByteWriter, value: i32) -> bool
func ReadF32LE(r: &mut ByteReader) -> f32
func WriteF32LE(w: &mut ByteWriter, value: f32) -> bool
func ReadU32BE(r: &mut ByteReader) -> u32
func WriteU32BE(w: &mut ByteWriter, value: u32) -> bool
func ReadI32BE(r: &mut ByteReader) -> i32
func WriteI32BE(w: &mut ByteWriter, value: i32) -> bool
func ReadF32BE(r: &mut ByteReader) -> f32
func WriteF32BE(w: &mut ByteWriter, value: f32) -> bool
func ReadU64LE(r: &mut ByteReader) -> u64
func WriteU64LE(w: &mut ByteWriter, value: u64) -> bool
func ReadI64LE(r: &mut ByteReader) -> i64
func WriteI64LE(w: &mut ByteWriter, value: i64) -> bool
func ReadF64LE(r: &mut ByteReader) -> f64
func WriteF64LE(w: &mut ByteWriter, value: f64) -> bool
func ReadU64BE(r: &mut ByteReader) -> u64
func WriteU64BE(w: &mut ByteWriter, value: u64) -> bool
func ReadI64BE(r: &mut ByteReader) -> i64
func WriteI64BE(w: &mut ByteWriter, value: i64) -> bool
func ReadF64BE(r: &mut ByteReader) -> f64
func WriteF64BE(w: &mut ByteWriter, value: f64) -> bool
func ReadUvarint(r: &mut ByteReader) -> u64
func WriteUvarint(w: &mut ByteWriter, value: u64) -> bool
func ReadZigZag(r: &mut ByteReader) -> i64
func WriteZigZag(w: &mut ByteWriter, value: i64) -> bool
func ReadBytes(r: &mut ByteReader) -> []u8
func WriteBytes(w: &mut ByteWriter, data: []u8) -> bool
```

### std.decimal

Amounts are whole numbers of the smallest unit. A rate is in basis points: 250 is 2.5 percent.

```kuda
pkg main

import std.decimal

func main() uses /io/stdout:wo {
    let price: i64 = 1999
    match decimal.Fee(price, 250) {
        Result.Ok(cents) => println("2.5 percent of 19.99 is {} cents", cents),
        _ => println("too large"),
    }
}
```

```text
2.5 percent of 19.99 is 50 cents
```

- Types: `Dec64`.
- Values of `RoundMode`: `Trunc`, `HalfUp`, `HalfEven`.
- Errors of `DecimalErr`: `Scale`, `Overflow`, `NoParts`.
- Old names: `Dec64Add` (use `Dec64.Add`), `Dec64Sub` (use `Dec64.Sub`), `FeeBpsI64` (use `Fee`), `DiscountBpsI64` (use `Discount`), `SplitEven` (use `Share`).

```text
func Dec64FromCents(cents: i64) -> Dec64
func (a: Dec64) Add(b: Dec64) -> Dec64 ! DecimalErr
func (a: Dec64) Sub(b: Dec64) -> Dec64 ! DecimalErr
func Dec64IsZero(d: Dec64) -> bool
func Dec64IsNegative(d: Dec64) -> bool
func Comp3ByteLen(total_digits: u32) -> u32
func RoundModeIsBankers(mode: RoundMode) -> bool
func Fee(amount: i64, bps: i64) -> i64 ! DecimalErr
func Discount(amount: i64, bps: i64) -> i64 ! DecimalErr
func Share(total: i64, parts: i64) -> i64 ! DecimalErr
func ClampScaled(v: i64, lo: i64, hi: i64) -> i64
```

### std.time

The calendar is UTC from the year 0000 to 9999, without leap seconds. The current time comes from the built-in function `clock.wall_ns()`.

```kuda
pkg main

import std.time

func main() uses /io/stdout:wo {
    let start = time.ParseTimestamp(b"2026-12-29T08:30:00Z")
    guard start.err == 0 else {
        println("not a time")
        return
    }
    var space: [40]u8
    let later = time.AddDuration(start.val, 5400s) ?? start.val
    println("{}", later.FormatRFC3339(space) ?? b"")
    println("leap year: {}", time.IsLeapYear(2028))

    match time.ParseDate(b"2026-02-30") {
        Result.Ok(_) => println("a date"),
        _ => println("not a date"),
    }
}
```

```text
2026-12-29T10:00:00Z
leap year: true
not a date
```

- Types: `CivilDate`, `Instant`.
- Errors of `TimeErr`: `Syntax(usize)`, `Range`.
- Old names: `DaysFromCivil` (use `CivilDate.Days`), `CivilFromDays` (use `DateFromDays`), `ParseISODate` (use `ParseDate`), `ParseRFC3339` (use `ParseTimestamp`), `ParseISO8601` (use `ParseInstant`), `FormatISODate` (use `CivilDate.FormatISO`), `FormatRFC3339` (use `Instant.FormatRFC3339`), `FormatISO8601` (use `Instant.FormatRFC3339`).

```text
func IsLeapYear(y: i64) -> bool
func ValidDate(d: CivilDate) -> bool
func (d: CivilDate) Days() -> ?i64
func DateFromDays(days: i64) -> ?CivilDate
func CivilFromDaysInto(days: i64, date: &mut CivilDate) -> bool
func UnixUTC(seconds: i64, nanos: i64) -> ?Instant
func AddDuration(t: Instant, nanos: i64) -> ?Instant
func DurationBetween(a: Instant, b: Instant) -> ?i64
func ParseDate(src: []u8) -> CivilDate ! TimeErr
func ParseTimestamp(src: []u8) -> Instant ! TimeErr
func ParseInstant(src: []u8) -> Instant ! TimeErr
func (d: CivilDate) FormatISO(mut dst: []mut u8) -> ?[]u8
func (t: Instant) FormatRFC3339(mut dst: []mut u8) -> ?[]u8
func BeforeExpiry(now: i64, expires: i64) -> bool
```

## Lists, maps and order

### std.collections

You give each container its memory, so a full one says `false` and never grows in secret.

The program at the top of this page uses a map and a list. `TableEach` calls a function for each entry of a map. A closure changes a local variable through a reference, as `sum` shows:

```kuda
pkg main

import std.collections

func main() uses /io/stdout:wo {
    var slots: [8]collections.MapSlot<str, i64>
    var stock: collections.Map<str, i64>
    stock.Init(slots)
    stock.Put("apples", 3)
    stock.Put("pears", 4)
    var total: i64 = 0
    let sum = &mut total
    collections.TableEach(&stock, |name: str, count: i64| {
        *sum += count
    })
    println("{} pieces of fruit", total)
}
```

```text
7 pieces of fruit
```

- Types: `BitSet256`, `GenHandle`, `Slab64`, `MapSlot<K, V>`, `Map<K, V>`, `Set<T>`, `OrderedMap<K, V>`, `SlabArena`, `ArenaBlock`, `Vec<T>`, `ArenaMap`, `TestingAllocator`, `Ring<T>`, `Deque<T>`, `GenIdx<T>`, `SlabSlot<T>`, `Slab<T>`, `SmallVec<T>`, `Heap<T>`, `List<T>`, `ArrayVec<T, const N: usize>`, `RingSegments<T>`, `Ring<T, const N: usize>`.
- More types: `BitSet<const N: usize>`, `SmallVec<T, const N: usize>`.
- Traits: `TableKey`, for the keys of a map. Whole numbers and `str` have it, and an enum can get it with `impl`.
- Errors of `ArenaErr`: `Ok`, `OutOfMemory`, `InvalidArg`, `Full`, `NotFound`, `LeakDetected`, `UnexpectedAlloc`.

`ArenaVecU8`, `ArenaVecU32`, `ArenaVecI64`, `ArenaVecF32` and `ArenaVecF64` are other names for `Vec` with that type. Each has the functions of `Vec` under its own name, such as `ArenaVecU8Push`.

```text
func BitsetInit(bs: &mut BitSet256)
func BitsetSet(bs: &mut BitSet256, bit: u32)
func BitsetClear(bs: &mut BitSet256, bit: u32)
func BitsetHas(bs: &BitSet256, bit: u32) -> bool
func BitsetCount(bs: &BitSet256) -> u32
func BitsetPopcount(bs: &BitSet256) -> u32
func BitsetFirstSet(bs: &BitSet256) -> i32
func Slab64Init(s: &mut Slab64)
func SlabAlloc(s: &mut Slab64, val: i64) -> GenHandle
func Slab64Has(s: &Slab64, h: GenHandle) -> bool
func Slab64Get(s: &Slab64, h: GenHandle) -> i64
func SlabFree(s: &mut Slab64, h: GenHandle) -> bool
func TableInit<K, V>(m: &mut Map<K, V>, mut slots: []mut MapSlot<K, V>)
func TableFind<K, V>(m: &Map<K, V>, key: K) -> usize
func TableGet<K, V>(m: &Map<K, V>, key: K) -> MapSlot<K, V>
func TableEach<K, V>(m: &Map<K, V>, visit: &func(key: K, value: V))
func TablePut<K, V>(m: &mut Map<K, V>, key: K, value: V) -> bool
func TableDelete<K, V>(m: &mut Map<K, V>, key: K) -> bool
type SetSlot<T> = MapSlot<T, u8>
func SetInit<T>(s: &mut Set<T>, mut slots: []mut SetSlot<T>)
func SetInsert<T>(s: &mut Set<T>, key: T) -> bool
func SetHas<T>(s: &Set<T>, key: T) -> bool
func SetDelete<T>(s: &mut Set<T>, key: T) -> bool
func OrderedMapInit<K, V>(m: &mut OrderedMap<K, V>, mut slots: []mut MapSlot<K, V>, mut order: []mut usize) -> bool
func OrderedMapPut<K, V>(m: &mut OrderedMap<K, V>, key: K, value: V) -> bool
func OrderedMapAt<K, V>(m: &OrderedMap<K, V>, pos: usize) -> MapSlot<K, V>
func OrderedMapDelete<K, V>(m: &mut OrderedMap<K, V>, key: K) -> bool
func ArenaInit(mut slab: []mut u8) -> SlabArena
func ArenaUsed(a: &SlabArena) -> usize
func ArenaRemaining(a: &SlabArena) -> usize
func ArenaHighWater(a: &SlabArena) -> usize
func ArenaReset(a: &mut SlabArena)
func ArenaAlloc(a: &mut SlabArena, size: usize) -> ArenaBlock
func VecInit<T>(v: &mut Vec<T>)
func VecLen<T>(v: &Vec<T>) -> usize
func VecCap<T>(v: &Vec<T>) -> usize
func VecClear<T>(v: &mut Vec<T>)
func VecReserve<T>(v: &mut Vec<T>, a: &mut SlabArena, needed: usize) -> ArenaErr
func VecSet<T>(v: &Vec<T>, a: &mut SlabArena, index: usize, value: T) -> ArenaErr
func VecPush<T>(v: &mut Vec<T>, a: &mut SlabArena, value: T) -> ArenaErr
func VecGet<T>(v: &Vec<T>, a: &SlabArena, index: usize) -> ?T
func VecPop<T>(v: &mut Vec<T>, a: &SlabArena) -> ?T
func ArenaMapLen(m: &ArenaMap) -> usize
func ArenaMapCap(m: &ArenaMap) -> usize
func ArenaMapTombstones(m: &ArenaMap) -> usize
func ArenaMapInit(m: &mut ArenaMap, a: &mut SlabArena, slots: usize) -> ArenaErr
func ArenaMapReclaim(m: &mut ArenaMap, a: &mut SlabArena)
func ArenaMapPut(m: &mut ArenaMap, a: &mut SlabArena, key: u64, value: u64) -> ArenaErr
func ArenaMapGet(m: &ArenaMap, a: &SlabArena, key: u64) -> ?u64
func ArenaMapHas(m: &ArenaMap, a: &SlabArena, key: u64) -> bool
func ArenaMapDelete(m: &mut ArenaMap, a: &mut SlabArena, key: u64) -> ArenaErr
func StringBufInit(b: &mut StringBuf)
func StringBufLen(b: &StringBuf) -> usize
func StringBufCap(b: &StringBuf) -> usize
func StringBufReset(b: &mut StringBuf)
func StringBufAsStr(b: &StringBuf, a: &SlabArena) -> str
func StringBufAppendByte(b: &mut StringBuf, a: &mut SlabArena, x: u8) -> ArenaErr
func StringBufAppendStr(b: &mut StringBuf, a: &mut SlabArena, s: str) -> ArenaErr
func StringBufAppendI64(b: &mut StringBuf, a: &mut SlabArena, x: i64) -> ArenaErr
func StringBufAppendF64(b: &mut StringBuf, a: &mut SlabArena, value: f64) -> ArenaErr
func TestingAllocatorInit(mut slab: []mut u8) -> TestingAllocator
func TestingAllocatorAlloc(t: &mut TestingAllocator, size: usize) -> ArenaBlock
func TestingAllocatorFree(t: &mut TestingAllocator, start: usize) -> ArenaErr
func TestingAllocatorAllocCount(t: &TestingAllocator) -> usize
func TestingAllocatorFreeCount(t: &TestingAllocator) -> usize
func TestingAllocatorLiveBytes(t: &TestingAllocator) -> usize
func TestingAllocatorPeakBytes(t: &TestingAllocator) -> usize
func TestingAllocatorAssertNoLeaks(t: &TestingAllocator) -> ArenaErr
func TestingAllocatorAssertZeroAlloc(t: &TestingAllocator) -> ArenaErr
func RingInit<T>(r: &mut Ring<T>, mut data: []mut T)
func RingPush<T>(r: &mut Ring<T>, x: T) -> ArenaErr
func RingPop<T>(r: &mut Ring<T>) -> ?T
func DequeInit<T>(d: &mut Deque<T>, mut data: []mut T)
func DequePushBack<T>(d: &mut Deque<T>, x: T) -> ArenaErr
func DequePopFront<T>(d: &mut Deque<T>) -> ?T
func DequePushFront<T>(d: &mut Deque<T>, x: T) -> ArenaErr
func DequePopBack<T>(d: &mut Deque<T>) -> ?T
func SlabInit<T>(s: &mut Slab<T>, mut slots: []mut SlabSlot<T>) -> ArenaErr
func SlabInsert<T>(s: &mut Slab<T>, x: T) -> GenIdx<T>
func SlabHas<T>(s: &Slab<T>, id: GenIdx<T>) -> bool
func SlabGet<T>(s: &Slab<T>, id: GenIdx<T>) -> ?T
func SlabRemove<T>(s: &mut Slab<T>, id: GenIdx<T>) -> ArenaErr
func SmallVecInit<T>(v: &mut SmallVec<T>)
func SmallVecPush<T>(v: &mut SmallVec<T>, a: &mut SlabArena, x: T) -> ArenaErr
func SmallVecGet<T>(v: &SmallVec<T>, a: &SlabArena, i: usize) -> ?T
func HeapInit<T>(h: &mut Heap<T>, mut data: []mut T)
func HeapPush<T>(h: &mut Heap<T>, x: T) -> ArenaErr
func HeapPop<T>(h: &mut Heap<T>) -> ?T
func Contains<T: Eq>(items: []T, want: T) -> bool
func Max<T: Ord>(items: []T) -> ?T
func (m: &mut Map<K, V>) Init(mut slots: []mut MapSlot<K, V>)
func (m: &Map<K, V>) Len() -> usize
func (m: &Map<K, V>) Has(key: K) -> bool
func (m: &Map<K, V>) Get(key: K) -> ?V
func (m: &mut Map<K, V>) Put(key: K, value: V) -> bool
func (m: &mut Map<K, V>) Delete(key: K) -> bool
func (s: &mut Set<T>) Init(mut slots: []mut SetSlot<T>)
func (s: &Set<T>) Len() -> usize
func (s: &Set<T>) Has(key: T) -> bool
func (s: &mut Set<T>) Insert(key: T) -> bool
func (s: &mut Set<T>) Delete(key: T) -> bool
func (m: &mut OrderedMap<K, V>) Init(mut slots: []mut MapSlot<K, V>, mut order: []mut usize) -> bool
func (m: &OrderedMap<K, V>) Len() -> usize
func (m: &OrderedMap<K, V>) Has(key: K) -> bool
func (m: &OrderedMap<K, V>) Get(key: K) -> ?V
func (m: &OrderedMap<K, V>) At(index: usize) -> MapSlot<K, V>
func (m: &mut OrderedMap<K, V>) Put(key: K, value: V) -> bool
func (m: &mut OrderedMap<K, V>) Delete(key: K) -> bool
func NewList<T>(mut data: []mut T) -> List<T>
func (v: &List<T>) Len() -> usize
func (v: &List<T>) Cap() -> usize
func (v: &mut List<T>) Clear()
func (v: &List<T>) Items() -> []T
func (v: &mut List<T>) MutItems() -> []mut T
func (v: &mut List<T>) Push(value: T) -> bool
func (v: &mut List<T>) Extend(items: []T) -> bool
func (v: &mut List<T>) Pop() -> ?T
func (v: &mut List<T>) Remove(index: usize) -> ?T
func (v: &mut List<T>) SwapRemove(index: usize) -> ?T
func (v: &mut Vec<T>) Init()
func (v: &Vec<T>) Len() -> usize
func (v: &Vec<T>) Cap() -> usize
func (v: &mut Vec<T>) Clear()
func (v: &mut Vec<T>) Reserve(a: &mut SlabArena, needed: usize) -> ArenaErr
func (v: &Vec<T>) Set(a: &mut SlabArena, index: usize, value: T) -> ArenaErr
func (v: &mut Vec<T>) Push(a: &mut SlabArena, value: T) -> ArenaErr
func (v: &Vec<T>) Get(a: &SlabArena, index: usize) -> ?T
func (v: &mut Vec<T>) Pop(a: &SlabArena) -> ?T
func (v: &mut SmallVec<T>) Init()
func (v: &SmallVec<T>) Len() -> usize
func (v: &mut SmallVec<T>) Push(a: &mut SlabArena, x: T) -> ArenaErr
func (v: &SmallVec<T>) Get(a: &SlabArena, i: usize) -> ?T
func (r: &mut Ring<T>) Init(mut data: []mut T)
func (r: &Ring<T>) Len() -> usize
func (r: &Ring<T>) Cap() -> usize
func (r: &mut Ring<T>) Push(x: T) -> ArenaErr
func (r: &mut Ring<T>) Pop() -> ?T
func (d: &mut Deque<T>) Init(mut data: []mut T)
func (d: &Deque<T>) Len() -> usize
func (d: &Deque<T>) Cap() -> usize
func (d: &mut Deque<T>) PushBack(x: T) -> ArenaErr
func (d: &mut Deque<T>) PopFront() -> ?T
func (d: &mut Deque<T>) PushFront(x: T) -> ArenaErr
func (d: &mut Deque<T>) PopBack() -> ?T
func (h: &mut Heap<T>) Init(mut data: []mut T)
func (h: &Heap<T>) Len() -> usize
func (h: &Heap<T>) Cap() -> usize
func (h: &mut Heap<T>) Push(x: T) -> ArenaErr
func (h: &mut Heap<T>) Pop() -> ?T
func (s: &mut Slab<T>) Init(mut slots: []mut SlabSlot<T>) -> ArenaErr
func (s: &Slab<T>) Len() -> usize
func (s: &Slab<T>) Cap() -> usize
func (s: &mut Slab<T>) Insert(x: T) -> GenIdx<T>
func (s: &Slab<T>) Has(id: GenIdx<T>) -> bool
func (s: &Slab<T>) Get(id: GenIdx<T>) -> ?T
func (s: &mut Slab<T>) Remove(id: GenIdx<T>) -> ArenaErr
```

### std.sort

An order is a struct with a method `less`. For plain numbers there are ready functions, such as `SortI64`.

```kuda
pkg main

import std.sort

struct Player {
    name: str,
    points: i64,
}

struct MostPoints {}

func (o: &MostPoints) less(a: Player, b: Player) -> bool {
    return a.points > b.points
}

func main() uses /io/stdout:wo {
    var players: [3]Player = [
        Player.{ name: "Ada", points: 12 },
        Player.{ name: "Grace", points: 40 },
        Player.{ name: "Alan", points: 27 },
    ]
    let order = MostPoints.{  }
    sort.SortBy(&order, players[..])
    for p in players {
        println("{} {}", p.points, p.name)
    }
}
```

```text
40 Grace
27 Alan
12 Ada
```

`SortWith` takes the order as a function or a closure, so you need no struct:

```kuda
pkg main

import std.sort

func main() uses /io/stdout:wo {
    var words: [3]str = ["pear", "fig", "banana"]
    sort.SortWith(words, |a: &str, b: &str| a.len < b.len)
    println("{} {} {}", words[0], words[1], words[2])
}
```

```text
fig pear banana
```

- Types: `OrderU32`, `OrderI64`, `OrderU64`, `OrderF64`, `EqualRun`.
- Old names: `BinarySearch` (use `Search`).

```text
func Heapify<C, T>(order: &C, mut a: []mut T)
func HeapPush<C, T>(order: &C, mut a: []mut T)
func HeapPop<C, T>(order: &C, mut a: []mut T) -> usize
func Partition<C, T>(order: &C, mut a: []mut T, pivot: T) -> usize
func SortBy<C, T>(order: &C, mut a: []mut T)
func PartialSortBy<C, T>(order: &C, mut a: []mut T, count: usize) -> bool
func StableSortBy<C, T>(order: &C, mut a: []mut T, mut scratch: []mut T) -> bool
func NthElement<C, T>(order: &C, mut a: []mut T, nth: usize) -> bool
func LowerBound<C, T>(order: &C, a: []T, key: T) -> usize
func UpperBound<C, T>(order: &C, a: []T, key: T) -> usize
func Search<C, T>(order: &C, a: []T, key: T) -> ?usize
func Dedup<C, T>(order: &C, mut a: []mut T) -> usize
func SortU32(mut a: []mut u32)
func SortI64(mut a: []mut i64)
func SortU64(mut a: []mut u64)
func SortF64(mut a: []mut f64)
func SortWith<T>(mut items: []mut T, less: &func(a: &T, b: &T) -> bool)
```

### std.core

Limits, alignment, additions that stop at the largest value, and tests for ASCII characters.

- Types: `Pair<A, B>`, `Box<T>`.

```text
func Id<T>(x: T) -> T
func MinI64(a: i64, b: i64) -> i64
func MaxI64(a: i64, b: i64) -> i64
func ClampI64(v: i64, lo: i64, hi: i64) -> i64
func AbsI64(v: i64) -> i64
func MinF64(a: f64, b: f64) -> f64
func MaxF64(a: f64, b: f64) -> f64
func ClampF64(v: f64, lo: f64, hi: f64) -> f64
func IsPowerOfTwo(x: u64) -> bool
func AlignUp(v: u64, align: u64) -> u64
func SatAddI64(a: i64, b: i64) -> i64
func SatSubI64(a: i64, b: i64) -> i64
func Fnv1a64(data: []u8) -> u64
func BsearchI64(xs: []i64, target: i64) -> i64
func SortI64(mut xs: []mut i64)
func PopcountU64(x: u64) -> u32
func NextPow2U64(x: u64) -> u64
func IsAsciiDigit(b: u8) -> bool
func IsAsciiAlpha(b: u8) -> bool
func IsAsciiSpace(b: u8) -> bool
func ToLowerAscii(b: u8) -> u8
```

### std.task

It checks the headers of two file formats for long tasks, `KDT1` and `KDJ1`, and adds up lists in a fixed order, so the result does not depend on the machine.

```text
func Crc32cUpdate(seed: u32, data: []u8) -> u32
func Crc32cFinish(crc: u32) -> u32
func Crc32c(data: []u8) -> u32
func Kdt1HeaderLen() -> usize
func Kdt1MaxFrameLen() -> usize
func Kdt1MaxEnvLen() -> usize
func Kdj1HeaderLen() -> usize
func Kdt1ValidateHeader(data: []u8) -> bool
func Kdj1RecordBytes(n: usize) -> usize
func Kdj1ValidateHeader(data: []u8) -> bool
func ParFoldLeafSumI64(xs: []i64) -> i64
func ParFoldTreeSumI64(xs: []i64) -> i64
func ParFoldLeafSumF64(xs: []f64) -> f64
func ParFoldTreeSumF64(xs: []f64) -> f64
```

## Files and the network

### std.path

It works on the text of a path and opens nothing. `IsSafeRel` says whether a path from outside stays in its folder. In a Windows program `ToSlash` turns each `\` of a path into `/`. On other platforms it changes nothing.

```kuda
pkg main

import std.path

func main() uses /io/stdout:wo {
    let p = b"notes/2026/../plan.md"
    var space: [64]u8
    println("{} {} {}", path.Basename(p), path.Stem(p), path.Ext(p))
    let short = path.Normalize(p, space)
    println("{}", short.val)
    println("{} {}", path.IsSafeRel(b"a/b.txt"), path.IsSafeRel(b"../b.txt"))
}
```

```text
plan.md plan .md
notes/plan.md
true false
```

- Errors of `PathErr`: `Short`, `TooDeep`.
- Old names: `Join` (use `JoinInto`), `Clean` (use `Normalize`).

```text
func ToSlash(p: str, mut dst: []mut u8) -> str
func IsAbs(p: []u8) -> bool
func Basename(p: []u8) -> []u8
func Dirname(p: []u8) -> []u8
func Ext(p: []u8) -> []u8
func Stem(p: []u8) -> []u8
func HasExt(p: []u8, want: []u8) -> bool
func JoinInto(a: []u8, b: []u8, mut out: []mut u8) -> ?[]u8
func Normalize(p: []u8, mut out: []mut u8) -> []u8 ! PathErr
func IsSafeRel(p: []u8) -> bool
```

### std.fs

The built-in functions `fs.open_ro`, `fs.pread` and so on need no import. This module has the same short name and would hide them, so import it under another name: `import std.fs as files`.

`ReadFileAll` reads a whole file into your buffer, and fails with error 28 if it does not fit. `ReadTrimmed` does the same and leaves out spaces and line ends around the text. `WriteFileAtomic` writes a new file and then gives it the name, so a reader sees the old content or the new one. `TempDir` makes a new folder in `/tmp`. `WriteFileAtomic` and `TempDir` need `/rand:ro`, because a part of the name is random.

```kuda
pkg main

import std.fs as files

func save(path: str) -> !void uses /fs:rw, /rand:ro, /io/stdout:wo {
    files.EnsureDir("notes")?
    let _saved = files.WriteFileAtomic(path, b"buy milk\n")?
    let _more = files.AppendFile(path, b"call Ada\n")?
    var space: [256]u8
    println("{} bytes", files.FileSize(path)?)
    println("{}", files.ReadTrimmed(path, space)?)
    files.RemoveAll("notes")?
    println("still there: {}", files.IsDir("notes"))
}

func main() uses /fs:rw, /rand:ro, /io/stdout:wo {
    let r = save("notes/today.txt")
    if r.err != 0 {
        println("error {}", r.err)
    }
}
```

```text
18 bytes
buy milk
call Ada
still there: false
```

`EnsureDir` and `RemoveIfExists` also succeed when there is nothing to do. `IsDir`, `IsRegular` and `IsExecutable` give `false` when they cannot look at the path. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#notes-on-single-libraries) says what each function does in detail.

- Types: `DirEntry`, `DirIter`.
- Values of `EntryKind`: `Unknown`, `File`, `Dir`, `Symlink`, `Other`.

```text
func DirStart(it: &mut DirIter, raw: []u8)
func DirNext(it: &mut DirIter) -> ?DirEntry
func CopyFile(src: str, dst: str) -> !u64 uses /fs:rw
func CopyExecutable(src: str, dst: str) -> !u64 uses /fs:rw
func IsDir(path: str) -> bool uses /fs:ro
func IsRegular(path: str) -> bool uses /fs:ro
func IsExecutable(path: str) -> bool uses /fs:ro
func FileSize(path: str) -> !u64 uses /fs:ro
func EnsureDir(path: str) -> !void uses /fs:rw
func RemoveIfExists(path: str) -> !void uses /fs:rw
func CopyFilePreserveMode(src: str, dst: str) -> !u64 uses /fs:rw
func RemoveAll(root: str) -> !void uses /fs:rw
func CopyTree(src: str, dst: str) -> !void uses /fs:rw
func Sha256File(path: str, mut hexOut: []mut u8) -> !usize uses /fs:ro
func ReadFileAll(path: str, mut dst: []mut u8) -> !usize uses /fs:ro
func ReadTrimmed(path: str, mut dst: []mut u8) -> ![]u8 uses /fs:ro
func AppendFile(path: str, data: []u8) -> !usize uses /fs:rw
func WriteFileAtomic(path: str, data: []u8) -> !usize uses /fs:rw, /rand:ro
func TempDir(prefix: str, mut dst: []mut u8) -> !str uses /fs:rw, /rand:ro
```

### std.env

Most functions take the name of a variable and the value to use when the variable is missing or cannot be read.

```kuda
pkg main

import std.env

func main() uses /env:ro, /io/stdout:wo {
    println("port: {}", env.Uint("APP_PORT", 8080))
    println("debug: {}", env.Bool("APP_DEBUG", false))
    println("color: {}", env.GetOr("APP_COLOR", "blue"))
}
```

Without these variables the program prints:

```text
port: 8080
debug: false
color: blue
```

`Bool` knows `1`, `true`, `yes` and `on`, and `0`, `false`, `no` and `off`, in small or capital letters. The functions with `Parse` in the name do the same with a text that you have already, and need no permission. If you build with `--tape`, name the variables with `--tape-env=APP_PORT,APP_DEBUG`, because the compiler cannot see which ones these functions read.

```text
func ParseBool(s: []u8, fallback: bool) -> bool
func ParseInt(s: []u8, fallback: i64) -> i64
func ParseUint(s: []u8, fallback: u64) -> u64
func Get(name: str) -> str uses /env:ro
func GetOr(name: str, fallback: str) -> str uses /env:ro
func Has(name: str) -> bool uses /env:ro
func Bool(name: str, fallback: bool) -> bool uses /env:ro
func Int(name: str, fallback: i64) -> i64 uses /env:ro
func Uint(name: str, fallback: u64) -> u64 uses /env:ro
```

### std.http

[Web servers and pages](/docs/web-and-kdm) builds a server with it.

`Do` sends a request over HTTP/1.1 and reads the whole answer into your buffer, for example from a service on the same machine. It does not encrypt: use [std.https](#stdhttps) for that.

```kuda
pkg main

import std.http

var answer: [65536]u8

func main() uses /net:rw, /io/stdout:wo {
    match http.Do("127.0.0.1:8080", b"GET", b"/health", b"", b"", answer, 2000) {
        Result.Ok(r) => println("{} {}", r.status, r.body),
        http.ReceiveErr.Timeout => println("no answer in 2 seconds"),
        http.ReceiveErr.TooLarge => println("more than 64 KiB"),
        http.ReceiveErr.Closed => println("the server closed the connection"),
        .Errno(code) => println("error {}", code),
    }
}
```

`DoToFile` writes the body of the answer into a file.

A server sends a file of any size with `SendFileStream`. `BeginFile` and `PumpFile` send it in parts, so the program can do other work between two parts, and they also answer a request for one range of bytes. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#notes-on-single-libraries) and [the guide to sending a file](https://github.com/odvcencio/kuda/blob/main/docs/PACKAGES_AND_STDLIB.md#send-a-file-over-http) have the details.

- Types: `Message`, `ByteSpan`, `Request`, `Response`, `ChunkWriter`, `Listener`, `Deadline`, `Reader`, `FileTransfer`, `ClientResp`.
- Values of `Method`: `Unknown`, `Get`, `Post`, `Put`, `Delete`, `Head`, `Options`, `Patch`.
- Errors of `RequestErr`: `Malformed`, `Incomplete`.
- Errors of `ReceiveErr`: `Closed`, `Timeout`, `TooLarge`.
- Errors of `AcceptErr`: `Timeout`.
- Errors of `FieldErr`: `Missing`, `BadEscape(usize)`, `Short`.
- Errors of `RangeErr`: `Syntax`, `Unsatisfiable`.
- Constants: `MAX_REQ_BYTES` = 16384, `METHOD_UNKNOWN` = 0, `METHOD_GET` = 1, `METHOD_POST` = 2, `METHOD_PUT` = 3, `METHOD_DELETE` = 4, `METHOD_HEAD` = 5, `METHOD_OPTIONS` = 6, `METHOD_PATCH` = 7.
- Old names: `ByteRange` (use `Range`), `Query` (use `QueryValue`), `FormField` (use `FormValue`), `ReadReq` (use `Receive`), `ReadRequest` (use `Receive`), `Parse` (use `Decode`), `Request.Query` (use `Request.QueryValue`), `Request.Form` (use `Request.FormValue`), `Listener.Accept` (use `Listener.AcceptClient`).

```text
func MethodFromCode(code: usize) -> Method
func MethodCode(m: Method) -> usize
func ParseMethod(v: []u8) -> usize
func IsHead(method: usize) -> bool
func (m: Method) IsSafe() -> bool
func SafeValue(v: []u8) -> bool
func StatusText(code: usize) -> []u8
func EscapeHTML(mut out: []mut u8, pos: usize, src: []u8) -> usize
func StripQuery(target: []u8) -> []u8
func QueryString(target: []u8) -> []u8
func Param1(prefix: []u8, path: []u8) -> ?[]u8
func Param2First(prefix: []u8, path: []u8) -> ?[]u8
func Param2Second(prefix: []u8, path: []u8) -> ?[]u8
func Range(value: []u8, size: usize) -> ByteSpan ! RangeErr
func Header(src: []u8, headersOff: usize, key: []u8) -> []u8
func RequestHeader(wire: []u8, hdrEnd: usize, name: []u8) -> ?[]u8
func BearerToken(wire: []u8, hdrEnd: usize) -> ?[]u8
func AcceptsEncoding(src: []u8, headersOff: usize, enc: []u8) -> bool
func Cookie(cookieHeader: []u8, name: []u8) -> ?[]u8
func QueryValue(target: []u8, key: []u8, mut out: []mut u8) -> []u8 ! FieldErr
func FormValue(body: []u8, key: []u8, mut out: []mut u8) -> []u8 ! FieldErr
func ParseWire(src: []u8) -> Message
func After(timeoutMs: u32) -> Deadline uses /clock:ro
func (d: &Deadline) RemainingMillis() -> i32 uses /clock:ro
func (d: &Deadline) Write(fd: i32, data: []u8) -> !void uses /net:rw, /clock:ro
func ParseRequest(fd: i32, raw: []u8, m: Message) -> Request
func Receive(fd: i32, mut buf: []mut u8, timeoutMs: i32) -> Request ! (RequestErr | ReceiveErr | Errno) uses /net:rw
func ReceiveLimit(fd: i32, mut buf: []mut u8, timeoutMs: i32, maxBytes: usize) -> Request ! (RequestErr | ReceiveErr | Errno) uses /net:rw
func ReceiveUntil(fd: i32, mut buf: []mut u8, deadline: Deadline) -> Request ! (RequestErr | ReceiveErr | Errno) uses /net:rw, /clock:ro
func Decode(fd: i32, raw: []u8) -> Request ! RequestErr
func (r: &Request) IsGet() -> bool
func (r: &Request) IsPost() -> bool
func (r: &Request) Is(want: Method, path: []u8) -> bool
func (r: &Request) Prefix(want: Method, prefix: []u8) -> ?[]u8
func (r: &Request) Param(prefix: []u8) -> ?[]u8
func (r: &Request) Param2First(prefix: []u8) -> ?[]u8
func (r: &Request) Param2Second(prefix: []u8) -> ?[]u8
func (r: &Request) Header(name: []u8) -> []u8
func (r: &Request) Host() -> []u8
func (r: &Request) Cookies() -> []u8
func (r: &Request) Cookie(name: []u8) -> ?[]u8
func (r: &Request) QueryValue(key: []u8, mut out: []mut u8) -> []u8 ! FieldErr
func (r: &Request) FormValue(key: []u8, mut out: []mut u8) -> []u8 ! FieldErr
func (r: &Request) QueryEquals(key: []u8, want: []u8) -> bool
func (r: &Request) QueryString() -> []u8
func (r: &Request) AcceptsEncoding(enc: []u8) -> bool
func (r: &Request) PeerIP(mut out: []mut u8) -> []u8 uses /net:rw
func Head(mut out: []mut u8, code: usize, extraSecurity: []u8) -> usize
func SendBytes(fd: i32, status: usize, mime: []u8, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func SendPlain(fd: i32, status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func SendJSON(fd: i32, status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func WriteJSON(fd: i32, status: usize, body: []u8) -> bool uses /net:rw
func WriteText(fd: i32, status: usize, body: []u8) -> bool uses /net:rw
func WriteNoContent(fd: i32) -> bool uses /net:rw
func SendXML(fd: i32, status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func SendRedirect(fd: i32, status: usize, location: []u8) -> bool uses /net:rw
func SendNotModified(fd: i32, etag: []u8, cacheControl: []u8) -> bool uses /net:rw
func StartChunkedHead(fd: i32, status: usize, mime: []u8, extraHeaders: []u8) -> bool uses /net:rw
func SendChunk(fd: i32, data: []u8) -> bool uses /net:rw
func EndChunks(fd: i32) -> bool uses /net:rw
func StreamFile(fd: i32, path: str, mime: []u8, extraHeaders: []u8, headOnly: bool) -> bool uses /net:rw, /fs:ro
func BeginFile(t: &mut FileTransfer, req: &Request, size: usize, mime: []u8, extra: []u8) -> bool
func PumpFile(t: &mut FileTransfer, socket: i32, file: i32, mut scratch: []mut u8) -> i32 uses /net:rw, /fs:ro
func FileDone(t: &FileTransfer) -> bool
func SendFileStream(fd: i32, status: usize, mime: []u8, extraHeaders: []u8, filePath: str) -> bool uses /fs:ro, /net:rw
func NewWriter(fd: i32) -> ChunkWriter
func (w: &mut ChunkWriter) Flush() -> bool uses /net:rw
func (w: &mut ChunkWriter) Write(data: []u8) uses /net:rw
func (w: &mut ChunkWriter) WriteStr(s: str) uses /net:rw
func (w: &mut ChunkWriter) WriteEsc(data: []u8) uses /net:rw
func (w: &mut ChunkWriter) WriteByte(b: u8) uses /net:rw
func (w: &mut ChunkWriter) WriteU64(v: u64) uses /net:rw
func (w: &mut ChunkWriter) Finish() -> bool uses /net:rw
func NewResponse(fd: i32, req: &Request) -> Response
func (res: &Response) Send(status: usize, mime: []u8, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func (res: &Response) EmbeddedHTML(status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func (res: &Response) Text(status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func (res: &Response) OK(body: []u8) -> bool uses /net:rw
func (res: &Response) HTML(status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func (res: &Response) JSON(status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func (res: &Response) XML(status: usize, extraHeaders: []u8, body: []u8) -> bool uses /net:rw
func (res: &Response) Redirect(status: usize, location: []u8) -> bool uses /net:rw
func (res: &Response) NotModified(etag: []u8, cacheControl: []u8) -> bool uses /net:rw
func (res: &Response) BadRequest(msg: []u8) -> bool uses /net:rw
func (res: &Response) Unauthorized(msg: []u8) -> bool uses /net:rw
func (res: &Response) Forbidden(msg: []u8) -> bool uses /net:rw
func (res: &Response) NotFound(msg: []u8) -> bool uses /net:rw
func (res: &Response) MethodNotAllowed(allow: []u8) -> bool uses /net:rw
func (res: &Response) PayloadTooLarge(msg: []u8) -> bool uses /net:rw
func (res: &Response) TooManyRequests(msg: []u8) -> bool uses /net:rw
func (res: &Response) InternalError(msg: []u8) -> bool uses /net:rw
func (res: &Response) StartStream(status: usize, mime: []u8, extraHeaders: []u8) -> bool uses /net:rw
func (res: &Response) StartHTML(status: usize, extraHeaders: []u8) -> bool uses /net:rw
func (res: &Response) Writer() -> ChunkWriter
func (res: &Response) StreamFile(path: str, mime: []u8, extraHeaders: []u8) -> bool uses /net:rw, /fs:ro
func ResponseHeader(wire: []u8, hdrEnd: usize, name: []u8) -> ?[]u8
func Do(addr: str, method: []u8, path: []u8, extraHeaders: []u8, reqBody: []u8, mut respBuf: []mut u8, timeoutMs: i32) -> ClientResp ! (ReceiveErr | Errno) uses /net:rw
func DoToFile(addr: str, method: []u8, path: []u8, extraHeaders: []u8, reqBody: []u8, outPath: str, mut hdrBuf: []mut u8, timeoutMs: i32) -> ClientResp ! (ReceiveErr | Errno) uses /net:rw, /fs:rw
func Bind(addr: str) -> !Listener uses /net:rw
func (l: &Listener) AcceptClient(timeoutMs: i32) -> i32 ! (AcceptErr | Errno) uses /net:rw
func (l: &Listener) LocalPort() -> !u16 uses /net:rw
func (l: &Listener) Close() uses /net:rw
func NowSeconds() -> i64 uses /clock:ro
func NowMillis() -> i64 uses /clock:ro
```

### std.https

Every connection checks the certificate of the server against the trust store of the system. Nothing turns that off.

```kuda
pkg main

import std.https

// About 80 KB, so it is a package variable.
var client: https.Client

func main() uses /net:rw, /fs:ro, /clock:ro, /rand:ro, /io/stdout:wo {
    let status = https.Get(&mut client, b"https://example.com/")
    if status.err != 0 {
        println("{}", https.Reason(status))
        return
    }
    var buf: [4096]u8
    while true {
        let n = https.Read(&mut client, buf) ?? 0
        if n == 0 {
            break
        }
        print("{}", buf[0..n].as_str())
    }
    https.Close(&mut client)
}
```

`Get` fails for every status but 200. `Do` sends another method, headers and a body, and gives you the status, whatever it is. [The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#fetch-a-file-over-https) lists what the client checks and what it does not support.

- Types: `Client`, `Addresses`, `Request`, `Head`.
- Values of `Part`: `Closed`, `Length`, `Chunks`, `UntilEnd`, `Done`.
- Errors of `HttpErr`: `Url`, `Name`, `Head`, `HeadTooLarge`, `Status(u16)`, `Redirect`, `Body`.
- `Do` and `Get` follow one redirect. When it goes to another host or port, only these fields of `extra_headers` go along: `Accept`, `Accept-Language`, `Content-Type`, `Content-Language`, `Content-Encoding` and `User-Agent`.

```text
func DoFrom(c: &mut Client, method: []u8, url: []u8, extra_headers: []u8, req_body: []u8, roots: []u8, address: str) -> u16 ! (HttpErr | tls.TlsErr | x509.CertErr | x509.StoreErr | Errno) uses /net:rw, /fs:ro, /clock:ro, /rand:ro
func Do(c: &mut Client, method: []u8, url: []u8, extra_headers: []u8, req_body: []u8) -> u16 ! (HttpErr | tls.TlsErr | x509.CertErr | x509.StoreErr | Errno) uses /net:rw, /fs:ro, /clock:ro, /rand:ro
func GetFrom(c: &mut Client, url: []u8, roots: []u8, address: str) -> usize ! (HttpErr | tls.TlsErr | x509.CertErr | x509.StoreErr | Errno) uses /net:rw, /fs:ro, /clock:ro, /rand:ro
func Get(c: &mut Client, url: []u8) -> usize ! (HttpErr | tls.TlsErr | x509.CertErr | x509.StoreErr | Errno) uses /net:rw, /fs:ro, /clock:ro, /rand:ro
func Read(c: &mut Client, out: []mut u8) -> usize ! (HttpErr | tls.TlsErr | x509.CertErr | x509.StoreErr | Errno) uses /net:rw, /clock:ro
func Close(c: &mut Client) uses /net:rw, /clock:ro
func Host(c: &Client) -> []u8
func ResponseHeader(c: &Client, name: []u8) -> []u8
func Reason(r: usize ! (HttpErr | tls.TlsErr | x509.CertErr | x509.StoreErr | Errno)) -> str
```

### std.url

`Parse` takes an address with `http`, `https` or `unix` apart. The parts are pieces of your text, so nothing is copied. An address with a user name or a password is refused. `QueryParam` gives a value as it stands in the address, and `PercentDecode` turns `%20` and the like back into bytes.

```kuda
pkg main

import std.url

func main() uses /io/stdout:wo {
    let u = url.Parse("https://example.com/notes?page=2&sort=new")
    if u.err != 0 {
        println("not an address")
        return
    }
    println("{} {} {}", u.val.scheme, u.val.host, u.val.port)
    println("{}", u.val.path)
    println("{}", url.QueryParam(u.val.query, "page") ?? "1")
}
```

```text
https example.com 443
/notes
2
```

- Types: `URL`.
- Errors of `UrlErr`: `Empty`, `InvalidScheme`, `InvalidHost`, `InvalidPort`, `InvalidEscape`, `BufferTooSmall`.

```text
func Parse(raw: str) -> URL ! UrlErr
func QueryParam(query: str, key: str) -> ?str
func PercentEncode(src: []u8, mut dst: []mut u8) -> usize ! UrlErr
func PercentDecode(src: []u8, mut dst: []mut u8) -> usize ! UrlErr
```

### std.tls

`std.https` uses it. It has two key exchanges: X25519MLKEM768, which is meant to resist quantum computers too, and X25519. `Connect` offers both and prefers the first. `ConnectHybrid` offers only the first, so a server without it is refused. `IsPostQuantum` is `true` when the connection uses the first, and `NegotiatedGroup` gives the number of the method. There is one cipher suite, `TLS_CHACHA20_POLY1305_SHA256`. The module has no earlier version of TLS, no session resumption, no early data and no client certificate. Nothing turns off the check of the certificate.

:::warning
Nobody outside this project has reviewed this code.
:::

- Types: `Keys`, `Conn`, `Writer`, `Reader`.
- Values of `Phase`: `Idle`, `Hello`, `Extensions`, `Certificates`, `Proof`, `Finish`, `Open`, `Closed`, `Failed`.
- Errors of `TlsErr`: `Random`, `Host`, `Truncated`, `Record`, `BadRecord`, `Message`, `Unexpected`, `Version`, `CipherSuite`, `Retry`, `KeyShare`, `Extension`, `Scheme`, `BadSignature`, `BadFinished`, `NoCertificate`, `ClientCertificate`, `TooLarge`, `Alert(u8)`.
- Constants: `GROUP_X25519` = 29, `GROUP_X25519_MLKEM768` = 4588.

```text
func HkdfExtract(salt: []u8, secret: []u8, out: []mut u8) -> bool
func HkdfExpand(key: []u8, info: []u8, out: []mut u8) -> bool
func ExpandLabel(secret: []u8, label: []u8, context: []u8, out: []mut u8) -> bool
func HandshakeSecret(shared: []u8, out: []mut u8) -> bool
func MasterSecret(handshake: []u8, out: []mut u8) -> bool
func FinishedMac(secret: []u8, transcript: []u8, out: []mut u8) -> bool
func RecordNonce(iv: []u8, sequence: u64, out: []mut u8)
func Pending(c: &Conn) -> []u8
func Sent(c: &mut Conn)
func Start(c: &mut Conn, host: []u8, roots: []u8, now: i64, random: []u8, private: []u8) -> void ! TlsErr
func StartHybrid(c: &mut Conn, host: []u8, roots: []u8, now: i64, random: []u8, x25519Sk: []u8, mlkemD: []u8, mlkemZ: []u8, allowFallback: bool) -> void ! TlsErr
func Clear(c: &mut Conn)
func Take(c: &mut Conn, record: []u8) -> void ! (TlsErr | x509.CertErr)
func Data(c: &mut Conn, out: []mut u8) -> usize
func IsOpen(c: &Conn) -> bool
func NegotiatedGroup(c: &Conn) -> usize
func IsPostQuantum(c: &Conn) -> bool
func Random(out: []mut u8) -> void ! TlsErr uses /rand:ro
func Connect(c: &mut Conn, fd: i32, host: []u8, roots: []u8, ms: u32) -> void ! (TlsErr | x509.CertErr | Errno) uses /net:rw, /fs:ro, /clock:ro, /rand:ro
func ConnectHybrid(c: &mut Conn, fd: i32, host: []u8, roots: []u8, ms: u32) -> void ! (TlsErr | x509.CertErr | Errno) uses /net:rw, /fs:ro, /clock:ro, /rand:ro
func Read(c: &mut Conn, fd: i32, out: []mut u8) -> usize ! (TlsErr | x509.CertErr | Errno) uses /net:rw, /clock:ro
func Write(c: &mut Conn, fd: i32, data: []u8) -> void ! (TlsErr | Errno) uses /net:rw, /clock:ro
func Close(c: &mut Conn, fd: i32) uses /net:rw, /clock:ro
```

### std.tar

It works on one piece at a time, so the archive does not have to fit into memory. It opens no file: you get each entry and then its data.

- Types: `Step`, `Reader`.
- Values of `Kind`: `File`, `Folder`, `Link`.
- Values of `Event`: `More`, `Entry`, `Data`, `End`.
- Values of `State`: `Header`, `Data`, `Padding`, `Pax`, `Global`, `LongPath`, `LongLink`, `End`.
- Values of `Field`: `Unknown`, `Path`, `Link`, `Size`, `Comment`.
- Errors of `TarErr`: `Magic`, `Checksum`, `Number`, `Type(u8)`, `Size`, `Extended`, `Long`, `Empty`, `Zero`, `Absolute`, `Part`, `Target`, `Truncated`, `Extra`.

```text
func Start(t: &mut Reader)
func Path(t: &Reader) -> []u8
func Target(t: &Reader) -> []u8
func Comment(t: &Reader) -> []u8
func CheckPath(path: []u8) -> void ! TarErr
func Inside(path: []u8, target: []u8) -> bool
func Next(t: &mut Reader, input: []u8) -> Step ! TarErr
func Finish(t: &Reader) -> Step ! TarErr
func Reason(r: Step ! TarErr) -> str
```

### std.flate

It also works on one piece at a time. It does not pack.

- Types: `Code`, `Reader`.
- Values of `State`: `Head`, `Block`, `StoredHead`, `Stored`, `Counts`, `CodeLengths`, `Lengths`, `Symbols`, `Trailer`, `Done`.
- Errors of `FlateErr`: `Header`, `Method`, `HeaderSum`, `BlockType`, `StoredLength`, `Lengths`, `Code`, `Distance`, `Sum`, `Length`, `Truncated`, `Extra`, `Short`.

```text
func StartGzip(z: &mut Reader)
func StartRaw(z: &mut Reader)
func Next(z: &mut Reader, input: []u8) -> usize ! FlateErr
func Output(z: &Reader) -> []u8
func Finish(z: &Reader) -> usize ! FlateErr
func Unpack(z: &mut Reader, data: []u8, out: []mut u8) -> usize ! FlateErr
func Reason(r: usize ! FlateErr) -> str
```

### std.plan9

9P is the file protocol of the operating system Plan 9. This module speaks 9P2000.L, the form that Linux uses. Each message is a frame with its size, its type, a tag and its fields. The answer carries the tag of its request.

```kuda
pkg main

import std.plan9

func main() -> !void uses /io/stdout:wo {
    // From file 1 to docs/readme.md. The server is to call the result 2.
    var space: [128]u8
    let n = plan9.EncodeTwalk(space, 7, 1, 2, ["docs", "readme.md"])?
    let frame = space[0..n]
    let head = plan9.ParseHeader(frame)?
    let walk = plan9.DecodeTwalk(frame)?
    println("{} bytes, tag {}, walk: {}", n, head.tag, head.msg_type == plan9.P9_TWALK)
    for i in 0..walk.nwname {
        println("{}", plan9.WalkName(frame, &walk, i))
    }
}
```

```text
34 bytes, tag 7, walk: true
docs
readme.md
```

A name with `T`, such as `EncodeTwalk`, is for a request, and one with `R` is for the answer. `Encode...` gives back the length of the frame. The error is 28 (`P9_ERR_NOSPC`) if your buffer is too short. `Decode...` gives error 22 (`P9_EINVAL`) for a frame of another type or with a wrong length.

A client calls `ClientDial` with `host:port` or `unix:/path`, then `ClientHandshake`. After that, `ClientReadFile` and `ClientWriteFile` move a file. `ClientWriteFile` empties the file first and does not create a new one. All times are in milliseconds. The connection is not encrypted.

A server can keep its open files in a `FidTable`. It has room for 64 files with paths of up to 256 bytes, and `FidInit` prepares it.

`VerifyElfSeal` reads a program that `kuda build --seal` made. If `Valid` is true, the record in the file has the right form, and its checksum fits the program. The other fields then say what the program may do, for example `Network`. Your buffer gets the record as JSON. `SEAL_LIMIT` bytes are always enough. The checksum finds damage. It does not tell you who built the program, because whoever changes a program can write a new checksum. [Seal a program](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#seal-a-program) describes the seal.

The module also declares three capabilities, `ClockTree`, `FsTree` and `NetTree`.

- Types: `P9Header`, `P9Qid`, `VersionMsg`, `AttachReq`, `WalkReq`, `WalkResp`, `LopenReq`, `RlopenResp`, `GetattrReq`, `Attr`, `ReadReq`, `WriteReq`, `ReaddirReq`, `Dirent`, `FidEntry`, `FidTable`, `SealInfo`, `Client`.
- Values of `OpenMode`: `Read`, `Write`, `RdWr`, `Append`.
- Constants: `MOUNT_REPL` = 1, `MOUNT_BEFORE` = 2, `MOUNT_AFTER` = 4, `MOUNT_READONLY` = 8, `P9_TVERSION` = 100, `P9_TATTACH` = 104, `P9_TWALK` = 110, `P9_TLOPEN` = 12, `P9_TREAD` = 116, `P9_TWRITE` = 118, `P9_TCLUNK` = 120, `P9_QTFILE` = 0, `P9_QTDIR` = 128.
- More constants, for the other messages: `P9_RLERROR` = 7, `P9_TSTATFS` = 8, `P9_RSTATFS` = 9, `P9_RLOPEN` = 13, `P9_TGETATTR` = 24, `P9_RGETATTR` = 25, `P9_TREADDIR` = 40, `P9_RREADDIR` = 41, `P9_RVERSION` = 101, `P9_RATTACH` = 105, `P9_TFLUSH` = 108, `P9_RFLUSH` = 109, `P9_RWALK` = 111, `P9_RREAD` = 117, `P9_RWRITE` = 119, `P9_RCLUNK` = 121.
- More constants, for fields: `P9_PROTO_9P2000L` = `9P2000.L`, `P9_NOTAG` = 65535, `P9_NOFID` = 4294967295, `P9_DOTL_RDONLY` = 0, `P9_DOTL_WRONLY` = 1, `P9_DOTL_RDWR` = 2, `P9_DOTL_CREATE` = 64, `P9_DOTL_TRUNC` = 512, `P9_DOTL_APPEND` = 1024, `P9_GETATTR_BASIC` = 2047, `P9_S_IFDIR` = 16384, `P9_S_IFREG` = 32768, `P9_DT_DIR` = 4, `P9_DT_REG` = 8.
- More constants, for error numbers: `P9_ENOENT` = 2, `P9_EIO` = 5, `P9_EBADF` = 9, `P9_EACCES` = 13, `P9_EEXIST` = 17, `P9_ENOTDIR` = 20, `P9_EISDIR` = 21, `P9_EINVAL` = 22, `P9_EROFS` = 30, `P9_ENOSYS` = 38, `P9_ERR_NOSPC` = 28, `P9_ERR_MSGSIZE` = 90, `P9_ERR_PROTONOSUPPORT` = 93, `P9_ERR_CONNRESET` = 104, `P9_ERR_TIMEDOUT` = 110.
- More constants, for sizes: `P9_HDR_SIZE` = 7, `P9_QID_SIZE` = 13, `P9_RGETATTR_PAYLOAD_SIZE` = 153, `P9_MAX_WALK_NAMES` = 16, `P9_FID_SLOTS` = 64, `P9_FID_PATH_MAX` = 256, `P9_DEFAULT_MSIZE` = 65536, `P9_CLIENT_BUF_SIZE` = 4096, `P9_CLIENT_IO_SIZE` = 16384, `SEAL_LIMIT` = 65536, `SEAL_MIN_LOAD_END` = 232, `SEAL_MAX_SCOPES` = 16.

```text
func P9IsDir(qid: P9Qid) -> bool
func P9ModeAllowsWrite(mode: OpenMode) -> bool
func PutU16(mut dst: []mut u8, off: usize, val: u16) -> !usize
func PutU32(mut dst: []mut u8, off: usize, val: u32) -> !usize
func PutU64(mut dst: []mut u8, off: usize, val: u64) -> !usize
func PutStr(mut dst: []mut u8, off: usize, s: []u8) -> !usize
func PutQid(mut dst: []mut u8, off: usize, qid: P9Qid) -> !usize
func GetU16(src: []u8, off: usize, out: &mut usize) -> !u16
func GetU32(src: []u8, off: usize, out: &mut usize) -> !u32
func GetU64(src: []u8, off: usize, out: &mut usize) -> !u64
func GetStr(src: []u8, off: usize, out: &mut usize) -> ![]u8
func GetQid(src: []u8, off: usize, out: &mut usize) -> !P9Qid
func FinishFrame(mut dst: []mut u8, total: usize) -> !usize
func ParseHeader(frame: []u8) -> !P9Header
func VersionBytes(frame: []u8, msg: &VersionMsg) -> []u8
func EncodeTversion(mut dst: []mut u8, tag: u16, msize: u32, version: []u8) -> !usize
func EncodeRversion(mut dst: []mut u8, tag: u16, msize: u32, version: []u8) -> !usize
func DecodeVersion(frame: []u8) -> !VersionMsg
func AttachUname(frame: []u8, req: &AttachReq) -> []u8
func AttachAname(frame: []u8, req: &AttachReq) -> []u8
func EncodeTattach(mut dst: []mut u8, tag: u16, fid: u32, afid: u32, uname: []u8, aname: []u8, n_uname: u32) -> !usize
func DecodeTattach(frame: []u8) -> !AttachReq
func EncodeRattach(mut dst: []mut u8, tag: u16, qid: P9Qid) -> !usize
func DecodeRattach(frame: []u8) -> !P9Qid
func WalkName(frame: []u8, req: &WalkReq, idx: usize) -> []u8
func EncodeTwalk(mut dst: []mut u8, tag: u16, fid: u32, newfid: u32, names: []str) -> !usize
func DecodeTwalk(frame: []u8) -> !WalkReq
func EncodeRwalk(mut dst: []mut u8, tag: u16, qids: []P9Qid) -> !usize
func DecodeRwalk(frame: []u8) -> !WalkResp
func EncodeTlopen(mut dst: []mut u8, tag: u16, fid: u32, flags: u32) -> !usize
func DecodeTlopen(frame: []u8) -> !LopenReq
func EncodeRlopen(mut dst: []mut u8, tag: u16, qid: P9Qid, iounit: u32) -> !usize
func DecodeRlopen(frame: []u8) -> !RlopenResp
func EncodeTgetattr(mut dst: []mut u8, tag: u16, fid: u32, request_mask: u64) -> !usize
func DecodeTgetattr(frame: []u8) -> !GetattrReq
func EncodeRgetattr(mut dst: []mut u8, tag: u16, attr: &Attr) -> !usize
func DecodeRgetattr(frame: []u8) -> !Attr
func EncodeTread(mut dst: []mut u8, tag: u16, fid: u32, offset: u64, count: u32) -> !usize
func DecodeTread(frame: []u8) -> !ReadReq
func EncodeRread(mut dst: []mut u8, tag: u16, data: []u8) -> !usize
func DecodeRread(frame: []u8) -> ![]u8
func WriteData(frame: []u8, req: &WriteReq) -> []u8
func EncodeTwrite(mut dst: []mut u8, tag: u16, fid: u32, offset: u64, data: []u8) -> !usize
func DecodeTwrite(frame: []u8) -> !WriteReq
func EncodeRwrite(mut dst: []mut u8, tag: u16, count: u32) -> !usize
func DecodeRwrite(frame: []u8) -> !u32
func EncodeTreaddir(mut dst: []mut u8, tag: u16, fid: u32, offset: u64, count: u32) -> !usize
func DecodeTreaddir(frame: []u8) -> !ReaddirReq
func EncodeRreaddir(mut dst: []mut u8, tag: u16, data: []u8) -> !usize
func DecodeRreaddir(frame: []u8) -> ![]u8
func DirentName(buf: []u8, ent: &Dirent) -> []u8
func AppendDirent(mut dst: []mut u8, off: usize, qid: P9Qid, next_offset: u64, dtype: u8, name: []u8) -> !usize
func ReadDirent(src: []u8, off: usize, out: &mut usize) -> !Dirent
func EncodeTclunk(mut dst: []mut u8, tag: u16, fid: u32) -> !usize
func DecodeTclunk(frame: []u8) -> !u32
func EncodeRclunk(mut dst: []mut u8, tag: u16) -> !usize
func EncodeTflush(mut dst: []mut u8, tag: u16, oldtag: u16) -> !usize
func DecodeTflush(frame: []u8) -> !u16
func EncodeRflush(mut dst: []mut u8, tag: u16) -> !usize
func EncodeRlerror(mut dst: []mut u8, tag: u16, ecode: u32) -> !usize
func DecodeRlerror(frame: []u8) -> !u32
func FidInit(tbl: &mut FidTable)
func FidFind(tbl: &FidTable, fid: u32) -> ?usize
func FidInsert(tbl: &mut FidTable, fid: u32, qid: P9Qid, kind: u8, node_id: u64, path: []u8) -> !usize
func FidClone(tbl: &mut FidTable, old_fid: u32, new_fid: u32) -> !usize
func FidRemove(tbl: &mut FidTable, fid: u32) -> bool
func FidPath(tbl: &FidTable, slot: usize) -> []u8
func VerifyElfSeal(path: str, mut manifest_out: []mut u8, mut out_len: &mut usize) -> !SealInfo uses /fs:ro
func ReadFrame(fd: i32, mut buf: []mut u8, timeout_ms: u32) -> !usize uses /net:rw, /clock:ro
func WriteFrame(fd: i32, frame: []u8, timeout_ms: u32) -> !void uses /net:rw, /clock:ro
func ClientDial(addr: str, timeout_ms: u32) -> !Client uses /net:rw, /clock:ro
func ClientClose(c: &mut Client) uses /net:rw, /clock:ro
func ClientHandshake(c: &mut Client, msize: u32, uname: []u8, aname: []u8, timeout_ms: u32) -> !P9Qid uses /net:rw, /clock:ro
func ClientWalk(c: &mut Client, start_fid: u32, names: []str, timeout_ms: u32) -> !u32 uses /net:rw, /clock:ro
func ClientOpen(c: &mut Client, fid: u32, mode: u32, timeout_ms: u32) -> !RlopenResp uses /net:rw, /clock:ro
func ClientGetattr(c: &mut Client, fid: u32, mask: u64, timeout_ms: u32) -> !Attr uses /net:rw, /clock:ro
func ClientRead(c: &mut Client, fid: u32, offset: u64, mut out: []mut u8, timeout_ms: u32) -> !usize uses /net:rw, /clock:ro
func ClientWrite(c: &mut Client, fid: u32, offset: u64, data: []u8, timeout_ms: u32) -> !u32 uses /net:rw, /clock:ro
func ClientReaddir(c: &mut Client, fid: u32, offset: u64, mut out: []mut u8, timeout_ms: u32) -> !usize uses /net:rw, /clock:ro
func ClientClunk(c: &mut Client, fid: u32, timeout_ms: u32) -> !void uses /net:rw, /clock:ro
func ClientReadFile(c: &mut Client, path: str, mut out: []mut u8, timeout_ms: u32) -> !usize uses /net:rw, /clock:ro
func ClientWriteFile(c: &mut Client, path: str, data: []u8, timeout_ms: u32) -> !usize uses /net:rw, /clock:ro
```

## Security

### std.crypto

Compare secrets with `ConstTimeEq` or `ConstantTimeEq`, which do the same: for two texts of one length they look at every byte, also after a difference. SHA-1, CRC-32C and FNV are here for old formats and for checksums. They do not protect against an attacker.

```kuda
pkg main

import std.crypto

func main() uses /io/stdout:wo {
    var digest: [32]u8
    crypto.Sha256Into(b"kuda", digest)
    println("the first byte is {}", digest[0])

    var tag: [32]u8
    var other: [32]u8
    crypto.HmacSha256Into(b"a secret key", b"a message", tag)
    crypto.HmacSha256Into(b"a secret key", b"b message", other)
    println("same: {}", crypto.ConstTimeEq(tag, other))
}
```

```text
the first byte is 26
same: false
```

- Types: `Sha256Digest`, `Sha256State`, `SipState`, `HybridLogicalClock`, `Sha1Digest`, `Sha1State`.
- Constants: `HLC_LOGICAL_BITS` = 20, `HLC_LOGICAL_MASK` = 1048575, `HLC_PHYS_MASK` = 17592186044415, `FNV64A_OFFSET_BASIS` = 14695981039346656037, `FNV64A_PRIME` = 1099511628211, `CRC32C_POLY_REV` = 2197175160.

```text
func Sha256Init(st: &mut Sha256State)
func Sha256Update(st: &mut Sha256State, data: []u8)
func Sha256Final(st: &mut Sha256State, out: &mut Sha256Digest)
func Sha256Oneshot(data: []u8, out: &mut Sha256Digest)
func Crc32cUpdate(crc: u32, data: []u8) -> u32
func Crc32cBytes(data: []u8) -> u32
func Fnv64aInit() -> u64
func Fnv64aUpdate(h: u64, data: []u8) -> u64
func Fnv64aBytes(data: []u8) -> u64
func Siphash24U64(k0: u64, k1: u64, data: []u8) -> u64
func HlcPack(phys_ms: u64, logical: u32) -> u64
func HlcPhysMs(ts: u64) -> u64
func HlcLogical(ts: u64) -> u32
func HlcTick(prev: u64, now_ms: u64) -> u64
func HlcMerge(local: u64, remote: u64, now_ms: u64) -> u64
func ConstTimeEq(a: []u8, b: []u8) -> bool
func ConstantTimeEq(a: []u8, b: []u8) -> bool
func Sha1Init(st: &mut Sha1State)
func Sha1Update(st: &mut Sha1State, data: []u8)
func Sha1Final(st: &mut Sha1State, out: &mut Sha1Digest)
func Sha1Oneshot(data: []u8, out: &mut Sha1Digest)
func HmacSha256(key: []u8, msg: []u8, out: &mut Sha256Digest)
func Sha1Into(data: []u8, mut out: []mut u8) -> bool
func HmacSha256Into(key: []u8, msg: []u8, mut out: []mut u8) -> bool
func HmacSha256Hex(key: []u8, msg: []u8, mut hexOut: []mut u8) -> !usize
func Sha256Into(data: []u8, mut out: []mut u8) -> bool
```

### std.aead

ChaCha20-Poly1305 (RFC 8439). `Seal` encrypts all of the buffer but its last 16 bytes, and writes a tag there. `Open` returns `false` when somebody changed the message.

:::warning
Never use a nonce twice with one key.
:::

- Types: `Poly1305`.
- Constants: `KEY_BYTES` = 32, `NONCE_BYTES` = 12, `TAG_BYTES` = 16.

```text
func ChaCha20Block(key: []u8, counter: u32, nonce: []u8, out: []mut u8)
func ChaCha20Xor(key: []u8, counter: u32, nonce: []u8, data: []mut u8)
func Poly1305Begin(p: &mut Poly1305, key: []u8)
func Poly1305End(p: &Poly1305, tag: []mut u8)
func Poly1305Tag(key: []u8, data: []u8, tag: []mut u8)
func Seal(key: []u8, nonce: []u8, aad: []u8, buf: []mut u8) -> bool
func Open(key: []u8, nonce: []u8, aad: []u8, buf: []mut u8) -> bool
```

### std.sha512

`Begin384` or `Begin512`, `Update` for each piece, `Finish`. `Sha512Into` does it in one call.

- Types: `State`.

```text
func Begin384(st: &mut State)
func Begin512(st: &mut State)
func Update(st: &mut State, data: []u8)
func Finish(st: &mut State, out: []mut u8) -> bool
func Sha384Into(data: []u8, out: []mut u8) -> bool
func Sha512Into(data: []u8, out: []mut u8) -> bool
```

### std.x25519

The X25519 key exchange (RFC 7748). `Public` makes your public key from the private one, and `Shared` gives both sides the same secret.

- Constants: `KEY_BYTES` = 32.

```text
func Shared(out: []mut u8, private: []u8, peer: []u8) -> bool
func Public(out: []mut u8, private: []u8) -> bool
```

### std.x509

`Verify` checks the chain of a TLS server and refuses what it does not know. It does not ask whether a certificate was revoked.

- Types: `PublicKey`, `Certificate`, `Der`, `Search`.
- Values of `KeyKind`: `Other`, `Rsa`, `P256`, `P384`.
- Values of `Algorithm`: `Other`, `Pkcs1Sha256`, `Pkcs1Sha384`, `PssSha256`, `PssSha384`, `EcdsaSha256`, `EcdsaSha384`.
- Errors of `CertErr`: `Syntax`, `Version`, `Algorithm`, `Key`, `CriticalExtension`, `NameConstraints`, `Expired`, `NotYetValid`, `HostName`, `Purpose`, `NotAuthority`, `PathLength`, `BadSignature`, `SelfSigned`, `UnknownRoot`, `TooLong`.
- Errors of `StoreErr`: `Unsupported`, `Missing`.
- Constants: `STORE_PATH` = `/etc/ssl/certs/ca-certificates.crt`, `MAX_CHAIN` = 10.

```text
func Parse(der: []u8) -> Certificate ! CertErr
func CheckSignature(key: &PublicKey, algorithm: Algorithm, message: []u8, signature: []u8) -> void ! CertErr
func ValidHost(host: []u8) -> bool
func NextPem(text: []u8, at: &mut usize, out: []mut u8) -> ?usize
func SystemRoots() -> []u8 ! StoreErr uses /fs:ro
func Verify(chain: [][]u8, host: []u8, roots: []u8, now: i64) -> PublicKey ! CertErr
```

### std.ec

For the curves P-256 and P-384. It only checks signatures and does not make them.

- Types: `Field`, `Point`.
- Values of `Curve`: `P256`, `P384`.

```text
func Size(c: Curve) -> usize
func ValidKey(c: Curve, key: []u8) -> bool
func Verify(c: Curve, key: []u8, hash: []u8, r: []u8, s: []u8) -> bool
```

### std.rsa

PKCS #1 v1.5 and PSS, with SHA-256 or SHA-384. It only checks signatures.

- Constants: `MIN_BITS` = 2048, `MAX_BITS` = 4096.

```text
func ValidKey(modulus: []u8, exponent: []u8) -> bool
func VerifyPkcs1(modulus: []u8, exponent: []u8, digest: []u8, signature: []u8) -> bool
func VerifyPss(modulus: []u8, exponent: []u8, digest: []u8, signature: []u8) -> bool
```

### std.bigmod

For signature checks with up to 4,096 bits.

:::warning
The time of these functions depends on the values. Do not use them with a private key.
:::

- Types: `Modulus`.

```text
func Trim(b: []u8) -> []u8
func Read(b: []u8, out: []mut u32) -> bool
func Write(a: []u32, out: []mut u8)
func Less(a: []u32, b: []u32) -> bool
func IsZero(a: []u32) -> bool
func Same(a: []u32, b: []u32) -> bool
func Add(m: &Modulus, a: []u32, b: []u32, out: []mut u32)
func Sub(m: &Modulus, a: []u32, b: []u32, out: []mut u32)
func Mul(m: &Modulus, a: []u32, b: []u32, out: []mut u32)
func Enter(m: &Modulus, a: []u32, out: []mut u32)
func Leave(m: &Modulus, a: []u32, out: []mut u32)
func Power(m: &Modulus, a: []u32, exponent: []u8, out: []mut u32)
func Set(m: &mut Modulus, b: []u8) -> bool
```

### std.pqc

Two machines agree on a key with ML-KEM-768 (FIPS 203), a method that is meant to resist quantum computers. One side makes a pair of keys with `MlKem768KeyGen`, the other side calls `MlKem768Encaps` with the public one, and `MlKem768Decaps` gives the first side the same secret. The functions with `X25519MlKem768` in the name add the older X25519 method. The module also has SHA3, SHAKE, choices without a branch, and intervals.

```kuda
pkg main

import std.pqc

var public: [pqc.MLKEM768_PK_BYTES]u8
var private: [pqc.MLKEM768_SK_BYTES]u8
var sealed: [pqc.MLKEM768_CT_BYTES]u8

func main() uses /rand:ro, /io/stdout:wo {
    var ours: [32]u8
    var theirs: [32]u8
    // One side makes the keys and sends `public`.
    if !pqc.MlKem768KeyGen(public, private) {
        return
    }
    // The other side makes a secret and sends `sealed`.
    if !pqc.MlKem768Encaps(public, sealed, theirs) {
        return
    }
    if !pqc.MlKem768Decaps(private, sealed, ours) {
        return
    }
    println("{} bytes sent, same secret: {}", sealed.len, ours[..] == theirs[..])
}
```

```text
1088 bytes sent, same secret: true
```

The functions give `false` for a wrong length or a key that is not valid.

:::warning
Nobody has measured that these functions take the same time for each secret. Do not rely on them for secret keys.
:::

- Types: `IntervalI64`, `IntervalF64`.
- Constants: `MLKEM_Q` = 3329, `MLKEM_QINV` = -3327, `MLKEM_NINV` = 3303, `MLKEM768_K` = 3, `MLKEM768_ETA1` = 2, `MLKEM768_ETA2` = 2, `MLKEM768_DU` = 10, `MLKEM768_DV` = 4, `MLKEM768_PK_BYTES` = 1184, `MLKEM768_SK_BYTES` = 2400, `MLKEM768_CT_BYTES` = 1088, `MLKEM768_SS_BYTES` = 32, `MLKEM768_D_BYTES` = 32, `MLKEM768_Z_BYTES` = 32, `MLKEM768_M_BYTES` = 32.
- More constants: `X25519MLKEM768_PK_BYTES` = 1216, `X25519MLKEM768_SK_BYTES` = 2432, `X25519MLKEM768_CT_BYTES` = 1120, `X25519MLKEM768_SS_BYTES` = 64.

```text
func CtSelectU32(mask: u32, a: u32, b: u32) -> u32
func CtSelectI16(mask: i32, a: i16, b: i16) -> i16
func CtLtU32(a: u32, b: u32) -> u32
func CtEqU64(a: u64, b: u64) -> u64
func CtEqBytes32(a: []u8, b: []u8) -> u64
func KeccakF1600(mut st: []mut u64)
func Sha3256Oneshot(msg: []u8, mut st: []mut u64, st_ro: []u64, mut out32: []mut u8)
func Sha3512Oneshot(msg: []u8, mut st: []mut u64, st_ro: []u64, mut out64: []mut u8)
func Shake256Squeeze(msg: []u8, mut st: []mut u64, st_ro: []u64, mut out: []mut u8, out_len: usize)
func Shake128Squeeze(msg: []u8, mut st: []mut u64, st_ro: []u64, mut out: []mut u8, out_len: usize)
func BarrettReduce(a: i16) -> i16
func MontgomeryReduce(a: i32) -> i16
func Ntt256(mut r: []mut i16, r_ro: []i16)
func InvNtt256(mut r: []mut i16, r_ro: []i16)
func MlKem768KeyGenInternal(d: []u8, z: []u8, mut ek_out: []mut u8, mut dk_out: []mut u8) -> bool
func MlKem768EncapsInternal(ek: []u8, m: []u8, mut ct_out: []mut u8, mut ss_out: []mut u8) -> bool
func MlKem768Decaps(dk: []u8, ct: []u8, mut ss_out: []mut u8) -> bool
func MlKem768KeyGen(mut ek_out: []mut u8, mut dk_out: []mut u8) -> bool uses /rand:ro
func MlKem768Encaps(ek: []u8, mut ct_out: []mut u8, mut ss_out: []mut u8) -> bool uses /rand:ro
func X25519MlKem768KeyGenInternal(mlkem_d: []u8, mlkem_z: []u8, x25519_sk: []u8, mut pk_out: []mut u8, mut sk_out: []mut u8) -> bool
func X25519MlKem768EncapsInternal(pk: []u8, mlkem_m: []u8, x25519_eph_sk: []u8, mut ct_out: []mut u8, mut ss_out: []mut u8) -> bool
func X25519MlKem768Decaps(sk: []u8, ct: []u8, mut ss_out: []mut u8) -> bool
func X25519MlKem768KeyGen(mut pk_out: []mut u8, mut sk_out: []mut u8) -> bool uses /rand:ro
func X25519MlKem768Encaps(pk: []u8, mut ct_out: []mut u8, mut ss_out: []mut u8) -> bool uses /rand:ro
func HybridCombineSha3256(ss64: []u8, mut out32: []mut u8) -> bool
func IvI64Add(a: IntervalI64, b: IntervalI64) -> IntervalI64
func IvI64Sub(a: IntervalI64, b: IntervalI64) -> IntervalI64
func IvI64Mul(a: IntervalI64, b: IntervalI64) -> IntervalI64
func IvI64Contains(iv: IntervalI64, x: i64) -> bool
func IvF64Add(a: IntervalF64, b: IntervalF64) -> IntervalF64
func IvF64Sub(a: IntervalF64, b: IntervalF64) -> IntervalF64
func IvF64Mul(a: IntervalF64, b: IntervalF64) -> IntervalF64
func IvF64Contains(iv: IntervalF64, x: f64) -> bool
```

### std.mldsa

Signatures with ML-DSA-65 (FIPS 204), a method that is meant to resist quantum computers. The secret key signs, and everyone with the public key can check. The third argument is a context of at most 255 bytes, so a signature for one purpose does not count for another one.

```kuda
pkg main

import std.mldsa

var public: [mldsa.MLDSA65_PK_BYTES]u8
var secret: [mldsa.MLDSA65_SK_BYTES]u8
var signature: [mldsa.MLDSA65_SIG_BYTES]u8

func main() uses /rand:ro, /io/stdout:wo {
    if !mldsa.MlDsa65KeyGen(public, secret) {
        return
    }
    if !mldsa.MlDsa65Sign(secret, b"version 1.2", b"releases", signature) {
        return
    }
    println("{}", mldsa.MlDsa65Verify(public, b"version 1.2", b"releases", signature))
    println("{}", mldsa.MlDsa65Verify(public, b"version 1.3", b"releases", signature))
}
```

```text
true
false
```

A public key has 1,952 bytes, a secret key 4,032 and a signature 3,309. `MlDsa65SignDeterministic` takes no random bytes and gives the same signature each time.

:::warning
Nobody has measured that signing takes the same time for each key. Do not rely on it for secret keys.
:::

- Constants: `MLDSA65_PK_BYTES` = 1952, `MLDSA65_SK_BYTES` = 4032, `MLDSA65_SIG_BYTES` = 3309, `MLDSA65_SEED_BYTES` = 32, `MLDSA65_RND_BYTES` = 32.

```text
func Ntt256(mut r: []mut i32)
func InvNtt256(mut r: []mut i32)
func MlDsa65KeyGenInternal(xi: []u8, mut pk_out: []mut u8, mut sk_out: []mut u8) -> bool
func MlDsa65KeyGen(mut pk_out: []mut u8, mut sk_out: []mut u8) -> bool uses /rand:ro
func MlDsa65SignInternal(sk: []u8, msg: []u8, rnd: []u8, mut sig_out: []mut u8) -> bool
func MlDsa65SignDeterministic(sk: []u8, msg: []u8, ctx: []u8, mut sig_out: []mut u8) -> bool
func MlDsa65Sign(sk: []u8, msg: []u8, ctx: []u8, mut sig_out: []mut u8) -> bool uses /rand:ro
func MlDsa65VerifyInternal(pk: []u8, msg: []u8, sig: []u8) -> bool
func MlDsa65Verify(pk: []u8, msg: []u8, ctx: []u8, sig: []u8) -> bool
```

### std.factotum

A vault keeps secret keys in one place, so the rest of a program can use a key and never hold it. A `Vault` has room for 32 keys of at most 256 bytes each. It signs with HMAC-SHA256 and seals with ChaCha20-Poly1305. Its list shows the name, the kind and the SHA-256 of each key, and not the key.

```kuda
pkg main

import std.factotum

func main() -> !i32 uses /io/stdout:wo {
    var v: factotum.Vault
    factotum.VaultInit(&mut v)
    factotum.VaultPut(&mut v, "webhook", "prod", factotum.KEY_HMAC, b"a secret of the service")?
    var sig: [64]u8
    let n = factotum.VaultSignHMAC(&v, "webhook", b"order 42", sig)?
    println("{} hex digits", n)
    println("{}", factotum.VaultVerifyHMAC(&v, "webhook", b"order 42", sig[..])?)
    println("{}", factotum.VaultVerifyHMAC(&v, "webhook", b"order 43", sig[..])?)
    var list: [512]u8
    let m = factotum.VaultListKeysJSON(&v, list)?
    println("{}", list[0..m].as_str())
    return 0
}
```

```text
64 hex digits
true
false
[{"name":"webhook","namespace":"prod","kind":"hmac","key_sha256":"998ad57e9a8e90c6aacf3c086e3c7acfb0e38d85223e6172549595ff89257556"}]
```

One program can keep the vault for others. `ServeConn` serves it as files of the 9P2000.L protocol, and `ClientDialUnix` connects to it through a Unix socket. A client needs only `/factotum:ctl` and `/clock:ro`: no files, no network and no environment.

:::note
Read the [package reference](/api/std.factotum) for the declarations included in this build.
:::

- Types: `Vault`, `VaultSlot`, `ServerState`, `Client`.
- Kinds of key: `KEY_HMAC`, `KEY_AEAD`, `KEY_OPAQUE`.

```text
func VaultInit(v: &mut Vault)
func VaultPut(v: &mut Vault, name: str, namespace: str, kind: u8, key_bytes: []u8) -> !void
func VaultDelete(v: &mut Vault, name: str) -> bool
func VaultWipe(v: &mut Vault)
func VaultCount(v: &Vault) -> usize
func VaultListKeysJSON(v: &Vault, mut out: []mut u8) -> !usize
func VaultSignHMAC(v: &Vault, name: str, msg: []u8, mut hex_out: []mut u8) -> !usize
func VaultVerifyHMAC(v: &Vault, name: str, msg: []u8, expected_hex: []u8) -> !bool
func VaultSealAEAD(v: &Vault, name: str, nonce: []u8, aad: []u8, plaintext: []u8, mut out: []mut u8) -> !usize
func VaultOpenAEAD(v: &Vault, name: str, nonce: []u8, aad: []u8, sealed: []u8, mut out: []mut u8) -> !usize
func VaultScrub(v: &Vault, mut buf: []mut u8) -> usize
func VaultScrubInto(v: &Vault, src: []u8, mut out: []mut u8) -> !usize
func ServerInit(st: &mut ServerState)
func HandleFrame(v: &mut Vault, st: &mut ServerState, req: []u8, mut resp: []mut u8) -> !usize
func ServeConn(v: &mut Vault, fd: i32, timeout_ms: u32) -> !void uses /net:rw, /clock:ro
func ClientDialUnix(sock_path: str, timeout_ms: u32) -> !Client uses /factotum:ctl, /clock:ro
func ClientDial(addr: str, timeout_ms: u32) -> !Client uses /factotum:ctl, /net:rw, /clock:ro
func ClientClose(c: &mut Client) uses /factotum:ctl, /clock:ro
func ClientListKeys(c: &mut Client, mut out: []mut u8, timeout_ms: u32) -> !usize uses /factotum:ctl, /clock:ro
func ClientSignHMAC(c: &mut Client, name: str, msg: []u8, mut hex_out: []mut u8, timeout_ms: u32) -> !usize uses /factotum:ctl, /clock:ro
func ClientVerifyHMAC(c: &mut Client, name: str, msg: []u8, expected_hex: []u8, timeout_ms: u32) -> !bool uses /factotum:ctl, /clock:ro
func ClientSealAEAD(c: &mut Client, name: str, nonce: []u8, aad: []u8, plaintext: []u8, mut out: []mut u8, timeout_ms: u32) -> !usize uses /factotum:ctl, /clock:ro
func ClientOpenAEAD(c: &mut Client, name: str, nonce: []u8, aad: []u8, sealed: []u8, mut out: []mut u8, timeout_ms: u32) -> !usize uses /factotum:ctl, /clock:ro
```

## Numbers and graphics

### std.math

`math.sqrt`, `math.sin`, `math.floor` and some others are built in and need no import. [SIMD and math](/docs/simd-and-math) explains the choice.

```kuda
pkg main

import std.math

func main() uses /io/stdout:wo {
    println("{}", math.ExpF64(1.0))
    println("{}", math.LogF64(10.0))
}
```

```text
2.718282
2.302585
```

- Types: `FrexpResultF64`, `FrexpResultF32`, `SinCosResultF64`, `SinCosResultF32`.

These eight are in the module but do not build yet, because they need a step that the compiler refuses with `KD2415`: `FmaF64`, `FmaF32`, `SinPiF64`, `CosPiF64`, `SinPiF32`, `CosPiF32`, `SinTurnsF64` and `SinTurnsF32`.

```text
func IsFiniteF32(x: f32) -> bool
func IsFiniteF64(x: f64) -> bool
func IsNaNF32(x: f32) -> bool
func IsNaNF64(x: f64) -> bool
func IsSubnormalF32(x: f32) -> bool
func IsSubnormalF64(x: f64) -> bool
func CopySignF32(x: f32, sign: f32) -> f32
func CopySignF64(x: f64, sign: f64) -> f64
func FlushSubnormalF32(x: f32) -> f32
func FlushSubnormalF64(x: f64) -> f64
func LdexpF64(x: f64, exponent: i32) -> f64
func LdexpF32(x: f32, exponent: i32) -> f32
func FrexpF64(x: f64) -> FrexpResultF64
func FrexpF32(x: f32) -> FrexpResultF32
func NextAfterF64(x: f64, y: f64) -> f64
func NextAfterF32(x: f32, y: f32) -> f32
func UlpF64(x: f64) -> f64
func UlpF32(x: f32) -> f32
func FmaF64(x: f64, y: f64, z: f64) -> f64
func FmaF32(x: f32, y: f32, z: f32) -> f32
func FloorF64(x: f64) -> f64
func FloorF32(x: f32) -> f32
func CeilF64(x: f64) -> f64
func CeilF32(x: f32) -> f32
func RoundF64(x: f64) -> f64
func RoundF32(x: f32) -> f32
func RoundEvenF64(x: f64) -> f64
func RoundEvenF32(x: f32) -> f32
func TruncF64(x: f64) -> f64
func TruncF32(x: f32) -> f32
func FractF64(x: f64) -> f64
func FractF32(x: f32) -> f32
func ClampF64(x: f64, lo: f64, hi: f64) -> f64
func ClampF32(x: f32, lo: f32, hi: f32) -> f32
func SignF64(x: f64) -> f64
func SignF32(x: f32) -> f32
func SaturateF64(x: f64) -> f64
func SaturateF32(x: f32) -> f32
func LerpF64(a: f64, b: f64, t: f64) -> f64
func LerpF32(a: f32, b: f32, t: f32) -> f32
func RemapF64(x: f64, a: f64, b: f64, lo: f64, hi: f64) -> f64
func RemapF32(x: f32, a: f32, b: f32, lo: f32, hi: f32) -> f32
func ExpF64(x: f64) -> f64
func Exp2F64(x: f64) -> f64
func Expm1F64(x: f64) -> f64
func LogF64(x: f64) -> f64
func Log2F64(x: f64) -> f64
func Log10F64(x: f64) -> f64
func Log1pF64(x: f64) -> f64
func ExpF32(x: f32) -> f32
func Exp2F32(x: f32) -> f32
func Expm1F32(x: f32) -> f32
func LogF32(x: f32) -> f32
func Log2F32(x: f32) -> f32
func Log10F32(x: f32) -> f32
func Log1pF32(x: f32) -> f32
func SinCosF64(x: f64) -> SinCosResultF64
func SinCosF32(x: f32) -> SinCosResultF32
func SinF64(x: f64) -> f64
func CosF64(x: f64) -> f64
func TanF64(x: f64) -> f64
func SinF32(x: f32) -> f32
func CosF32(x: f32) -> f32
func TanF32(x: f32) -> f32
func SinRadiansF64(x: f64) -> f64
func CosRadiansF64(x: f64) -> f64
func SinRadiansF32(x: f32) -> f32
func CosRadiansF32(x: f32) -> f32
func SinPiF64(x: f64) -> f64
func CosPiF64(x: f64) -> f64
func SinPiF32(x: f32) -> f32
func CosPiF32(x: f32) -> f32
func SinTurnsF64(phase: f64) -> f64
func SinTurnsF32(phase: f64) -> f32
func AtanF64(x: f64) -> f64
func Atan2F64(y: f64, x: f64) -> f64
func Atan2F32(y: f32, x: f32) -> f32
func SinhF64(x: f64) -> f64
func CoshF64(x: f64) -> f64
func TanhF64(x: f64) -> f64
func SinhF32(x: f32) -> f32
func CoshF32(x: f32) -> f32
func TanhF32(x: f32) -> f32
```

### std.sci

Zero-allocation numerical primitives covering compensated sums, statistics, FFT, resampling, outward-rounded interval arithmetic, strided views, reverse-mode autodiff, and TurboQuant vector packing. Compiles for both native targets and zero-import `wasm32`.

- Core types: `TensorShape2D`, `Dual64`, `Vec3`, `WelfordState`.
- Intervals & AD types: `Eft64`, `Interval64`, `Interval32`, `View2DF64`, `View2DF32`, `View3DF64`, `GradTape64`.
- Values of `MemOrder`: `RowMajor`, `ColMajor`.
- Values of `IndexBase`: `ZeroBased`, `OneBased`.

```text
func TensorNumel2d(shape: TensorShape2D) -> u64
func TensorOffset2d(shape: TensorShape2D, row: u64, col: u64) -> u64
func DotF32Slice(a: []f32, b: []f32) -> f32
func AxpyF32Slice(alpha: f32, x: []f32, mut y: []mut f32)
func DualAdd(a: Dual64, b: Dual64) -> Dual64
func DualMul(a: Dual64, b: Dual64) -> Dual64
func SmoothstepF64(edge0: f64, edge1: f64, x: f64) -> f64
func DotF64(a: []f64, b: []f64) -> f64
func SumF64(xs: []f64) -> f64
func MeanF64(xs: []f64) -> f64
func L2SqF64(xs: []f64) -> f64
func HypotF64(x: f64, y: f64) -> f64
func HypotF32(x: f32, y: f32) -> f32
func ModF64(x: f64, y: f64) -> f64
func RemainderF64(x: f64, y: f64) -> f64
func ModF32(x: f32, y: f32) -> f32
func RemainderF32(x: f32, y: f32) -> f32
func Normalize3(v: Vec3) -> Vec3
func Cross3(a: Vec3, b: Vec3) -> Vec3
func Distance3(a: Vec3, b: Vec3) -> f64
func FFT(mut re: []mut f64, mut im: []mut f64) -> bool
func IFFT(mut re: []mut f64, mut im: []mut f64) -> bool
func Convolve1D(x: []f64, h: []f64, mut dst: []mut f64) -> usize
func CatmullRomF64(a: f64, b: f64, c: f64, d: f64, t: f64) -> f64
func ResampleLinear(src: []f64, mut dst: []mut f64) -> usize
func ResampleCubic(src: []f64, mut dst: []mut f64) -> usize
func ResampleSinc(src: []f64, mut dst: []mut f64, radius: usize) -> usize
func KahanSumF64(xs: []f64) -> f64
func NeumaierSumF64(xs: []f64) -> f64
func WelfordUpdate(s: WelfordState, x: f64) -> WelfordState
func VarianceF64(xs: []f64) -> f64
func StdDevF64(xs: []f64) -> f64
func QuantileF64(xs: []f64, q: f64, mut scratch: []mut f64) -> f64
func MedianF64(xs: []f64, mut scratch: []mut f64) -> f64
func NextUpF64(x: f64) -> f64
func NextDownF64(x: f64) -> f64
func TwoSum64(a: f64, b: f64) -> Eft64
func TwoProd64(a: f64, b: f64) -> Eft64
func AddDownF64(a: f64, b: f64) -> f64
func AddUpF64(a: f64, b: f64) -> f64
func MulDownF64(a: f64, b: f64) -> f64
func MulUpF64(a: f64, b: f64) -> f64
func DivDownF64(a: f64, b: f64) -> f64
func DivUpF64(a: f64, b: f64) -> f64
func SqrtDownF64(x: f64) -> f64
func SqrtUpF64(x: f64) -> f64
func IvEmpty() -> Interval64
func IvEntire() -> Interval64
func IvPoint(x: f64) -> Interval64
func IvRange(lo: f64, hi: f64) -> Interval64
func IvContains(a: Interval64, x: f64) -> bool
func IvOverlaps(a: Interval64, b: Interval64) -> bool
func Iv32Range(lo: f32, hi: f32) -> Interval32
func Iv32Add(a: Interval32, b: Interval32) -> Interval32
func Iv32Sub(a: Interval32, b: Interval32) -> Interval32
func Iv32Mul(a: Interval32, b: Interval32) -> Interval32
func Iv32Div(a: Interval32, b: Interval32) -> Interval32
func Iv32Sqrt(a: Interval32) -> Interval32
func View2DMakeContig(rows: usize, cols: usize) -> View2DF64
func View2DGet(data: []f64, v: View2DF64, r: usize, c: usize) -> !f64
func View2DSet(mut data: []mut f64, v: View2DF64, r: usize, c: usize, val: f64) -> !bool
func View2DTranspose(v: View2DF64) -> View2DF64
func View2DSlice(v: View2DF64, r0: usize, c0: usize, rows: usize, cols: usize) -> !View2DF64
func View2DMatMul(a_data: []f64, a: View2DF64, b_data: []f64, b: View2DF64, mut c_data: []mut f64, c: View2DF64) -> !bool
func View3DF64MakeContig(d0: usize, d1: usize, d2: usize) -> !View3DF64
func TapeInit(t: &mut GradTape64)
func TapeConst(t: &mut GradTape64, x: f64) -> usize
func TapeVar(t: &mut GradTape64, x: f64) -> usize
func TapeAdd(t: &mut GradTape64, a: usize, b: usize) -> usize
func TapeSub(t: &mut GradTape64, a: usize, b: usize) -> usize
func TapeMul(t: &mut GradTape64, a: usize, b: usize) -> usize
func TapeDiv(t: &mut GradTape64, a: usize, b: usize) -> usize
func TapeSqrt(t: &mut GradTape64, a: usize) -> usize
func TapeSqr(t: &mut GradTape64, a: usize) -> usize
func TapeRelu(t: &mut GradTape64, a: usize) -> usize
func TapeDot(t: &mut GradTape64, a: []usize, b: []usize) -> usize
func TapeBackward(t: &mut GradTape64, loss: usize)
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

See [SIMD and math](/docs/simd-and-math#statistics-signals-intervals-and-autodiff) and [`/api/std.sci`](/api/std.sci) for the full list including `F32` variants.

### std.math3d

For `f32`, and with `Fx` in the name for whole numbers with 16 binary places. Those give the same result on each machine.

- Types: `Vec3f`, `Quat`, `Mat4f`, `AABB3f`, `Vec3Fx`, `Plane4f`, `Frustum6`.
- Constants: `FX_ONE` = 65536, `FX_HALF_PI` = 102944, `FX_PI` = 205887, `FX_TWO_PI` = 411775.

```text
func Vec3Add(a: Vec3f, b: Vec3f) -> Vec3f
func Vec3Dot(a: Vec3f, b: Vec3f) -> f32
func Vec3Cross(a: Vec3f, b: Vec3f) -> Vec3f
func QuatIdentity() -> Quat
func QuatMul(a: Quat, b: Quat) -> Quat
func QuatNorm(q: Quat) -> Quat
func QuatRotateVec3(q: Quat, v: Vec3f) -> Vec3f
func QuatSlerpApprox(a: Quat, b: Quat, t: f32) -> Quat
func Mat4Identity() -> Mat4f
func Mat4Translate(tx: f32, ty: f32, tz: f32) -> Mat4f
func Mat4Scale(sx: f32, sy: f32, sz: f32) -> Mat4f
func Mat4Perspective(tan_half_fov: f32, aspect: f32, near: f32, far: f32) -> Mat4f
func Mat4Mul(a: Mat4f, b: Mat4f) -> Mat4f
func Mat4TransformVec3(m: Mat4f, v: Vec3f) -> Vec3f
func AabbIntersects(a: AABB3f, b: AABB3f) -> bool
func RayAabbHit(origin: Vec3f, inv_dir: Vec3f, box_v: AABB3f) -> bool
func SpringStepF32(pos: f32, vel: f32, target: f32, omega: f32, dt: f32) -> f32
func FxMul(a: i64, b: i64) -> i64
func FxDiv(a: i64, b: i64) -> i64
func FxSqrt(x: i64) -> i64
func FxSin(angle: i64) -> i64
func FxCos(angle: i64) -> i64
func FxVec3Dot(a: Vec3Fx, b: Vec3Fx) -> i64
func FxVec3Dist2(a: Vec3Fx, b: Vec3Fx) -> i64
func Vec3Sub(a: Vec3f, b: Vec3f) -> Vec3f
func Vec3Scale(a: Vec3f, s: f32) -> Vec3f
func Vec3Lerp(a: Vec3f, b: Vec3f, t: f32) -> Vec3f
func Vec3Len(a: Vec3f) -> f32
func Vec3Norm(a: Vec3f) -> Vec3f
func Vec3Dist(a: Vec3f, b: Vec3f) -> f32
func Vec3Reflect(v: Vec3f, n: Vec3f) -> Vec3f
func Vec3Project(v: Vec3f, onto: Vec3f) -> Vec3f
func QuatConj(q: Quat) -> Quat
func QuatFromAxisAngle(axis: Vec3f, angle: f32) -> Quat
func QuatFromEulerYXZ(yaw: f32, pitch: f32, roll: f32) -> Quat
func QuatToMat4(q_in: Quat) -> Mat4f
func QuatSlerpExact(a: Quat, b: Quat, t: f32) -> Quat
func QuatLookRotation(forward: Vec3f, up: Vec3f) -> Quat
func Mat4LookAt(eye: Vec3f, target: Vec3f, up: Vec3f) -> Mat4f
func Mat4Ortho(left: f32, right: f32, bottom: f32, top: f32, near: f32, far: f32) -> Mat4f
func Mat4FromTRS(pos: Vec3f, rot: Quat, scale: Vec3f) -> Mat4f
func Mat4InverseRigid(m: Mat4f) -> Mat4f
func Mat4TransformPoint(m: Mat4f, p: Vec3f) -> Vec3f
func Mat4TransformDir(m: Mat4f, d: Vec3f) -> Vec3f
func FrustumFromViewProj(vp: Mat4f) -> Frustum6
func FrustumTestSphere(fr: Frustum6, center: Vec3f, radius: f32) -> bool
func FrustumTestAABB(fr: Frustum6, box_v: AABB3f) -> bool
func SmoothstepF32(edge0: f32, edge1: f32, x: f32) -> f32
func SmootherstepF32(edge0: f32, edge1: f32, x: f32) -> f32
func DampF32(cur: f32, target: f32, lambda: f32, dt: f32) -> f32
func ColorSRGBToLinear(c_in: f32) -> f32
func ColorLinearToSRGB(c_in: f32) -> f32
```

### std.space

A position in the world and a position on the screen are different types here, so you cannot mix them up. The type costs nothing at run time.

```kuda
pkg main

import std.space

func main() uses /io/stdout:wo {
    let eye: space.Pos<space.World> = space.Pos.{ x: 0.0, y: 0.0, z: 5.0 }
    let door: space.Pos<space.World> = space.Pos.{ x: 3.0, y: 4.0, z: 5.0 }
    println("{}", eye.Distance(door))
}
```

```text
5.000000
```

- Types: `Model`, `World`, `View`, `Clip`, `Tangent`, `Linear`, `Srgb`, `Pos<S>`, `Dir<S>`, `Xform<From, To>`, `Color<S>`.

```text
func (p: Pos<S>) Add(d: Dir<S>) -> Pos<S>
func (p: Pos<S>) Sub(q: Pos<S>) -> Dir<S>
func (p: Pos<S>) Lerp(q: Pos<S>, t: f32) -> Pos<S>
func (p: Pos<S>) Distance(q: Pos<S>) -> f32
func (p: Pos<S>) Raw() -> math3d.Vec3f
func (d: Dir<S>) Add(e: Dir<S>) -> Dir<S>
func (d: Dir<S>) Sub(e: Dir<S>) -> Dir<S>
func (d: Dir<S>) Scale(k: f32) -> Dir<S>
func (d: Dir<S>) Dot(e: Dir<S>) -> f32
func (d: Dir<S>) Cross(e: Dir<S>) -> Dir<S>
func (d: Dir<S>) Len() -> f32
func (d: Dir<S>) Unit() -> ?Dir<S>
func (d: Dir<S>) Raw() -> math3d.Vec3f
func Identity<S>() -> Xform<S, S>
func Compose<A, B, C>(first: Xform<A, B>, second: Xform<B, C>) -> Xform<A, C>
func (t: &Xform<From, To>) Point(p: Pos<From>) -> Pos<To>
func (t: &Xform<From, To>) Project(p: Pos<From>) -> ?Pos<To>
func (t: &Xform<From, To>) Direction(d: Dir<From>) -> Dir<To>
func (c: Color<Srgb>) ToLinear() -> Color<Linear>
func (c: Color<Linear>) ToSrgb() -> Color<Srgb>
func (c: Color<Linear>) Mix(d: Color<Linear>, t: f32) -> Color<Linear>
func (c: Color<Linear>) Over(d: Color<Linear>) -> Color<Linear>
```

### std.keyframes

A list of points with straight lines between them, for animations and controls. `Evaluate` gives the value at one moment. It divides by 100 here, because the values are percent. `cursor` remembers the place in the list, so the next call is quick.

```kuda
pkg main

import std.keyframes

func main() uses /io/stdout:wo {
    // Loudness in percent: up in 24 frames, then down until frame 72.
    let fade: [3]keyframes.Point = [
        keyframes.Point.{ Frame: 0, Value: 0 },
        keyframes.Point.{ Frame: 24, Value: 100 },
        keyframes.Point.{ Frame: 72, Value: 50 },
    ]
    var cursor: usize = 0
    for frame in 0..4 {
        let at = frame * 24
        println("frame {}: {:.2}", at, keyframes.Evaluate(fade, at as u64, 1, 100, &mut cursor))
    }
}
```

```text
frame 0: 0.00
frame 24: 1.00
frame 48: 0.75
frame 72: 0.50
```

Check a list once with `Valid`: the frames must grow and no value may be above `MaxValue`. `Simplify` leaves out points that hardly matter, and `Overlay` replaces a part of a list with another list.

For a single movement you need no list. `CueProgress` says how much of it is done, from 0 to 1, and an `Ease...` function makes it start or stop softly:

```kuda
pkg main

import std.keyframes

func main() uses /io/stdout:wo {
    var ms: i64 = 0
    while ms <= 1000 {
        let p = keyframes.CueProgress(ms, 0, 1000)
        println("{} ms: {:.4}", ms, keyframes.EaseInOutCubic(p))
        ms += 250
    }
}
```

```text
0 ms: 0.0000
250 ms: 0.0625
500 ms: 0.5000
750 ms: 0.9375
1000 ms: 1.0000
```

`EaseCubicBezier` takes the four numbers of `cubic-bezier` in CSS. `SpringDamped` can swing past 1 before it settles there. `BeatPulse` is 1 on the beat and falls to 0 before the next one. `FrameToMs`, `BeatToMs` and their opposites convert times. Up to version 0.20.0, these functions were in `x.slides`, a module that is gone.

- Types: `Point`.
- Constants: `MaxValue` = 10000, `MaxRate` = 384000.

```text
func Valid(points: []Point) -> bool
func Evaluate(points: []Point, clock: u64, rate: u32, divisor: u32, cursor: &mut usize) -> f64
func SampleRatio(points: []Point, frame: usize, rate: u32, divisor: u32, cursor: &mut usize) -> f64
func Simplify(points: []Point, tolerance: u32, mut dst: []mut Point) -> ?usize
func Overlay(base: []Point, pass: []Point, fallback: u32, final: u32, mut dst: []mut Point) -> ?usize
func OverlayMany(base: []Point, pass: []Point, starts: []usize, fallback: u32, final: u32, mut dst: []mut Point) -> ?usize
func Clamp01(x: f64) -> f64
func FrameToMs(frame: i64, fps: i64) -> i64
func MsToFrame(ms: i64, fps: i64) -> i64
func BeatToMs(beat: f64, bpm: f64) -> i64
func MsToBeat(ms: i64, bpm: f64) -> f64
func CueProgress(elapsed_ms: i64, delay_ms: i64, duration_ms: i64) -> f64
func EaseLinear(t: f64) -> f64
func EaseInCubic(t: f64) -> f64
func EaseOutCubic(t: f64) -> f64
func EaseInOutCubic(t: f64) -> f64
func EaseCubicBezier(t: f64, x1: f64, y1: f64, x2: f64, y2: f64) -> f64
func EaseSteps(t: f64, steps: i64) -> f64
func SpringDamped(t: f64, stiffness: f64, damping: f64) -> f64
func BeatPulse(beat_phase: f64) -> f64
```

### std.scene

[Resolve an object from two layers](/docs/scene3d#build-a-scene-from-layers) and trace a value to its source. [`std.scene`](/api/std.scene) also reports which geometry, rendering and physics fields changed between two revisions.

- Types: `Values`, `Weight`, `Edit`, `Layer`, `Origin`, `Result`, `WeightResult`.
- Constants: `Asset` = 1, `Position` = 2, `Diameter` = 4, `Bore` = 8, `Height` = 16, `Grooves` = 32, `Tolerance` = 64, `Color` = 128, `Metallic` = 256, `Roughness` = 512, `Visible` = 1024, `Density` = 2048, `Collision` = 4096, `Dynamic` = 8192, `Reference` = 16384, `GeometryFields` = 125, `RenderFields` = 1920, `PhysicsFields` = 14336, `Ok` = 0, `InvalidLayer` = 1.
- More constants: `InvalidPath` = 2, `DuplicateEdit` = 3, `InvalidField` = 4, `MissingTarget` = 5, `ReferenceCycle` = 6, `InvalidValue` = 7, `InvalidWeightName` = 8, `DuplicateWeight` = 9, `ShortBuffer` = 10, `GeometryChange` = 1, `RenderChange` = 2, `PhysicsChange` = 4, `TransformChange` = 8, `DeformationChange` = 16.

```text
func Source(result: &Result, field: u32) -> Origin
func Resolve(layers: []Layer, path: str) -> Result
func ResolveWeight(layers: []Layer, path: str, name: str) -> WeightResult
func ResolveWeights(layers: []Layer, path: str, names: []str, mut out: []mut WeightResult) -> Result
func Validate(layers: []Layer) -> Result
func SameGeometry(a: &Result, b: &Result) -> bool
func WeightChanges(before: &WeightResult, after: &WeightResult) -> u32
func Changes(before: &Result, after: &Result) -> u32
```

### std.selena

[Build an interactive scene](/docs/scene3d#build-parallax), [compile a material](/api/std.selena#CompileShader) or [look up a mesh, lighting or export function](/api/std.selena). For a first image, this program writes four pixels to a PNG buffer.

```kuda
pkg main

import std.selena

func main() uses /io/stdout:wo {
    // Four pixels in RGBA: red, green, blue and white.
    let pixels: [16]u8 = [255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255]
    let options = selena.FilmOptions.{ depth: 8, alpha: true }
    println("the file needs {} bytes", selena.PngSize(2, 2, options))
    var file: [256]u8
    let n = selena.EncodePngRGBA8(2, 2, pixels, file)
    println("{} bytes written: {}", n, file[1..4])
}
```

```text
the file needs 159 bytes
159 bytes written: PNG
```

| To do this | Begin with | Guide |
| --- | --- | --- |
| Compile a shader to WGSL and Metal | `CompileShader` | [3D scenes](/docs/scene3d) |
| Run a graph of passes on a Mac | `CompileNativeGraph`, `RenderGraph`, `OpenGraph` | [Graphs](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md) |
| Write PNG, animated PNG or OpenEXR | `EncodePng`, `EncodeApngFrameRGBA8`, `EncodeExr` | [Images](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_FILM.md) |
| Write a 3D model to one file (GLB) | `EncodeGlb` | [Models](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GLB.md) |
| Shade metal, cloth and skin | `PBRDirect`, `PBRSheen`, `GGXReflection` | [Materials](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_PBR.md), [GGX](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GGX.md) |
| Send rays through a camera or into glass | `CameraRay`, `RefractRay`, `FresnelDielectric` | [Ray frames](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_RAY_FRAMES.md) |
| Convert colors and map tones | `LinearToSRGB`, `ToneKhronosPBR` | [Color](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_COLOR.md) |
| Sample lights and directions | `Sample2D`, `UniformDisk`, `UniformCone` | [Sampling](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_SAMPLING.md) |
| Smooth a cage of quads | `LimitSurface` | [Limit surfaces](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_LIMITS.md) |

`CompileNativeGraph` and `CheckGraphFrame` work on every platform. The functions that draw or open a window need a Mac with Apple Silicon and `/gpu:rw`, and those for windows `/window:rw` too. On other platforms they fail with `GraphUnsupported`. To run a graph in a browser, use [`kuda build --target=webgpu`](https://github.com/odvcencio/kuda/blob/main/docs/SELENA_GRAPHS.md#open-a-graph-in-a-browser).

- Types: `LoftPoint`, `LoftLayout`, `SolidMoments`, `SolidSum`, `TurnPoint`, `TurnLayout`, `TurnCurve`, `BakeView`, `BVHNode`, `BVHBox`, `BVHBin`, `BVHWork`, `BVHRay`, `BVHHit`, `DepthTarget`, `ExrLayout`, `FiberSample`, `Field`, `MicroEdge`, `MicroPatch`, `MicroSample`, `MicroView`, `MicroOptions`, `MicroMesh`, `PatchAxis`, `PatchStencil`, `PatchWeight`, `PatchSample`.
- More types: `PatchFrame`, `SculptView`, `SurfaceSample`, `Pin`, `PlyCounts`, `Hit`, `Brush`, `Sculptor`, `CurveFrame`, `Strand`, `CurveOffset`, `Ribbon`, `Vec3`, `FreeFlight`, `PhaseSample`, `Volume`, `SimulationAdvance`.
- Types for shaders and graphs: `ShaderOutput`, `GraphShader`, `GraphOutput`, `NativeGraph`, `GraphFrame`, `GraphBinding`, `GraphPacket`, `GraphSession`, `GraphUpdate`, `DisplayWindow`, `MeshPage`, `MeshPageInfo`, `MeshPages`.
- Types for images, materials and surfaces: `FilmOptions`, `ApngOptions`, `VoronoiSample`, `DissolveMask`, `GGXSample`, `GlbTangent`, `GlbMesh`, `LimitCorner`, `LimitCrease`, `LimitSurface`, `LimitCoordinate`, `LimitDicer`, `LimitFace`, `PostUV`, `RefractSample`, `HemisphereSample`, `TexelRaster`, `UVSplit`.
- Constants: `CommandBytes` = 20, `LoftBadCount` = 1, `LoftBadCoordinate` = 2, `LoftBadHeight` = 3, `LoftBadSection` = 4, `LoftFold` = 5, `LoftShortBuffer` = 6, `SolidBadCount` = 1, `SolidBadCoordinate` = 2, `SolidBadIndex` = 3, `SolidDegenerate` = 4, `SolidOpen` = 5, `SolidInverted` = 6, `SolidUnstable` = 7, `TurnBadCount` = 1, `TurnBadCoordinate` = 2, `TurnBadTolerance` = 3.
- More constants: `TurnDegenerate` = 4, `TurnIntersection` = 5, `TurnBadAxis` = 6, `TurnShortBuffer` = 7, `TurnCurveLimit` = 8, `LimitValence` = 32, `LimitSharp` = 10.0.
- Error numbers of `DispatchCompute`: `ComputeInvalid` = 1, `ComputeUnsupported` = 2, `ComputeDevice` = 3, `ComputeLibrary` = 4, `ComputePipeline` = 5, `ComputeBuffers` = 6, `ComputeEncode` = 7, `ComputeExecution` = 8. `ComputeMessage` gives the text of one.
- Error numbers of the graph functions: `GraphInvalid` = 1, `GraphUnsupported` = 2, `GraphDevice` = 3, `GraphLibrary` = 4, `GraphPipeline` = 5, `GraphResources` = 6, `GraphEncode` = 7, `GraphExecution` = 8, `GraphBindings` = 9, `GraphMesh` = 10, `GraphExtent` = 11, `GraphIndirect` = 12, `GraphBusy` = 13, `GraphStale` = 14, `GraphPending` = 15, `GraphWindow` = 16. `GraphMessage` gives the text of one.
- Ways to open a window: `WindowForeground` = 0, `WindowPassive` = 1, `WindowHidden` = 2, `WindowLockAspect` = 4.

```text
func CompileNativeGraph(source: str, shaders: []GraphShader, mut data: []mut u8, native: &mut NativeGraph, out: &mut GraphOutput) -> bool
func GraphDefaults(program: &NativeGraph, data: []u8, name: str, mut block: []mut u8) -> bool
func GraphMessage(code: i32) -> str
func CheckGraphFrame(program: &NativeGraph, data: []u8, frame: &GraphFrame, inputs: []GraphBinding, pixelBytes: usize, feedbackBytes: usize) -> i32
func RenderGraphWithFeedback(program: &NativeGraph, data: []u8, frame: &GraphFrame, inputs: []GraphBinding, mut pixels: []mut u8, mut feedback: []mut u8) -> !void uses /gpu:rw
func RenderGraph(program: &NativeGraph, data: []u8, frame: &GraphFrame, inputs: []GraphBinding, mut pixels: []mut u8) -> !void uses /gpu:rw
func OpenGraph(program: &NativeGraph, data: []u8, frame: &GraphFrame, inputs: []GraphBinding, slots: usize, session: &mut GraphSession) -> i32 uses /gpu:rw
func OpenWindowGraph(program: &NativeGraph, data: []u8, frame: &GraphFrame, inputs: []GraphBinding, slots: usize, window: usize, session: &mut GraphSession) -> i32 uses /gpu:rw, /window:rw
func ResizeGraph(session: &GraphSession, width: usize, height: usize) -> i32 uses /gpu:rw
func SubmitGraph(session: &GraphSession, updates: []GraphBinding) -> !usize uses /gpu:rw
func PollGraph(session: &GraphSession, ticket: usize) -> i32 uses /gpu:rw
func CollectGraph(session: &GraphSession, ticket: usize, mut pixels: []mut u8, mut feedback: []mut u8) -> i32 uses /gpu:rw
func CloseGraph(session: &mut GraphSession) -> i32 uses /gpu:rw
func LoftPlan(zUm: []i32, rings: []LoftPoint) -> LoftLayout
func LoftMesh(zUm: []i32, rings: []LoftPoint, mut xyz: []mut f64, mut indices: []mut u32, mut normals: []mut f64) -> LoftLayout
func SolidProperties(xyz: []f64, indices: []u32) -> SolidMoments
func PackMeshPages(meshes: []MeshPage, slots: usize, baseVertices: usize, baseIndices: usize, mut dst: []mut u8) -> usize
func MeshPageDirectoryBytes(header: []u8) -> usize
func ReadMeshPages(directory: []u8, fileBytes: usize, out: &mut MeshPages) -> bool
func CheckMeshPage(info: MeshPageInfo, payload: []u8) -> bool
func CheckMeshPageChunk(info: MeshPageInfo, offset: usize, bytes: []u8, hash: &mut u32) -> bool
func RebaseMeshPage(mut payload: []mut u8, vertices: usize, indices: usize, base: u32, hash: u32) -> bool
func CompileShader(source: str, material: str, result: &mut ShaderOutput) -> bool
func GraphSources(source: str, mut list: []mut GraphShader, result: &mut GraphOutput) -> usize
func CompileGraph(source: str, shaders: []GraphShader, result: &mut GraphOutput) -> bool
func ComputeMessage(code: i32) -> str
func DispatchCompute(program: &ShaderOutput, inputs: [][]u8, mut output: []mut u8, items: usize, repeats: usize) -> !void uses /gpu:rw
func TurnBezier(control: []TurnPoint, fitUm: u32, mut dst: []mut TurnPoint) -> TurnCurve
func TurnPlan(profile: []TurnPoint, toleranceUm: u32) -> TurnLayout
func TurnMesh(profile: []TurnPoint, toleranceUm: u32, mut xyz: []mut f64, mut indices: []mut u32, mut normals: []mut f64) -> TurnLayout
func OpenGraphWindow(title: str, width: usize, height: usize) -> !DisplayWindow uses /window:rw, /gpu:rw
func OpenGraphWindowMode(title: str, width: usize, height: usize, mode: usize) -> !DisplayWindow uses /window:rw, /gpu:rw
func PollGraphWindow(w: &mut DisplayWindow) -> !void uses /window:rw
func ResizeGraphWindow(w: &mut DisplayWindow, width: usize, height: usize) -> !void uses /window:rw
func CloseGraphWindow(w: &mut DisplayWindow) -> !void uses /window:rw
func BakeMap(side: usize, origin: Vec3, right: Vec3, up: Vec3, span: f64, rest: []Vec3, edited: []Vec3, normals: []Vec3, indices: []u32, mut data: []mut f32) -> bool
func BuildBVH(points: []Vec3, indices: []u32, mut nodes: []mut BVHNode, mut order: []mut u32) -> usize
func RefitBVH(points: []Vec3, indices: []u32, mut nodes: []mut BVHNode, order: []u32) -> bool
func PackBVHNodes(nodes: []BVHNode, mut dst: []mut u8) -> bool
func PackBVHTriangles(points: []Vec3, indices: []u32, order: []u32, mut dst: []mut u8) -> bool
func ClosestBVH(points: []Vec3, indices: []u32, nodes: []BVHNode, order: []u32, ray: BVHRay) -> BVHHit
func AnyBVH(points: []Vec3, indices: []u32, nodes: []BVHNode, order: []u32, ray: BVHRay) -> bool
func LinearToSRGB(rgb: Vec3) -> Vec3
func SRGBToLinear(rgb: Vec3) -> Vec3
func ToneACES(linearRgb: Vec3) -> Vec3
func ToneReinhard(linearRgb: Vec3) -> Vec3
func RGBToOklab(linearRgb: Vec3) -> Vec3
func OklabToRGB(lab: Vec3) -> Vec3
func ToneKhronosPBR(linearRgb: Vec3) -> Vec3
func RGBToHSV(rgb: Vec3) -> Vec3
func HSVToRGB(hsv: Vec3) -> Vec3
func FitDepth(view: SculptView, targets: []DepthTarget, mut points: []mut Vec3, mut normals: []mut Vec3, indices: []u32, mask: []f64, tolerance: f64, mut scratch: []mut Vec3) -> bool
func ExrSize(width: usize, height: usize, names: []str) -> usize
func EncodeExr(width: usize, height: usize, names: []str, interleaved: []f32, mut dst: []mut u8) -> usize
func FiberScatter(t: Vec3, v: Vec3, l: Vec3, sigmaA: Vec3, optics: [4]f64, h: f64) -> Vec3
func FiberLobe(t: Vec3, v: Vec3, l: Vec3, sigmaA: Vec3, optics: [4]f64, h: f64, order: i32) -> Vec3
func FiberPdf(t: Vec3, v: Vec3, l: Vec3, sigmaA: Vec3, optics: [4]f64, h: f64) -> f64
func SampleFiber(t: Vec3, v: Vec3, xi: [4]f64, sigmaA: Vec3, optics: [4]f64, h: f64) -> FiberSample
func FieldWeight(q: Vec3, radii: Vec3) -> Field
func FieldFiber(q: Vec3, base: Vec3, tip: Vec3, radius: f64) -> Field
func FieldSphere(q: Vec3, r: f64) -> Field
func FieldCapsule(q: Vec3, a: Vec3, b: Vec3, r: f64) -> Field
func FieldUnion(a: Field, b: Field, k: f64) -> Field
func DeformNormal(n: Vec3, dx: Vec3, dy: Vec3, dz: Vec3) -> Vec3
func PngSize(width: usize, height: usize, options: FilmOptions) -> usize
func EncodePng(width: usize, height: usize, options: FilmOptions, interleaved: []f32, mut dst: []mut u8) -> usize
func EncodePngRGBA8(width: usize, height: usize, rgba: []u8, mut dst: []mut u8) -> usize
func ApngFrameSize(width: usize, height: usize, options: ApngOptions, frame: usize) -> usize
func EncodeApngFrameRGBA8(width: usize, height: usize, options: ApngOptions, frame: usize, rgba: []u8, mut dst: []mut u8) -> usize
func BumpNormal(normal: Vec3, gradient: Vec3) -> Vec3
func FieldNoise(p: Vec3, seed: u32) -> Field
func FieldFractal(p: Vec3, seed: u32, octaves: u32, lacunarity: f64, gain: f64, footprint: f64) -> Field
func FieldRidged(p: Vec3, seed: u32, octaves: u32, lacunarity: f64, gain: f64, footprint: f64) -> Field
func FieldCurl(p: Vec3, seed: u32, octaves: u32, lacunarity: f64, gain: f64, footprint: f64) -> Vec3
func FieldWarp(p: Vec3, seed: u32, octaves: u32, lacunarity: f64, gain: f64, warpAmp: f64, footprint: f64) -> Field
func FieldVoronoi(p: Vec3, seed: u32, jitter: f64) -> VoronoiSample
func FieldDissolveMask(fieldVal: f64, threshold: f64, edgeWidth: f64) -> DissolveMask
func GGXVisible(v: Vec3, alpha: [2]f64, xi: [2]f64) -> Vec3
func GGXPDF(v: Vec3, l: Vec3, alpha: [2]f64) -> f64
func GGXReflection(v: Vec3, alpha: [2]f64, xi: [2]f64) -> GGXSample
func GGXBRDF(v: Vec3, l: Vec3, alpha: [2]f64, f0: Vec3) -> Vec3
func GGXConductorFresnel(cosTheta: f64, eta: Vec3, k: Vec3) -> Vec3
func GGXEnergyCompensation(nv: f64, roughness: f64, f0: Vec3) -> Vec3
func GlbSize(mesh: &GlbMesh) -> usize
func EncodeGlb(mesh: &GlbMesh, mut dst: []mut u8) -> usize
func (s: &mut LimitSurface) Build(creases: []LimitCrease, mut table: []mut u32) -> bool
func (s: &LimitSurface) Coordinate(m: &MicroMesh, triangle: usize, corner: usize) -> LimitCoordinate
func (d: &mut LimitDicer) Seed(s: &LimitSurface, m: &mut MicroMesh, options: MicroOptions) -> bool
func (d: &mut LimitDicer) Submit(s: &LimitSurface, m: &mut MicroMesh, point: Vec3) -> bool
func (s: &LimitSurface) Dice(m: &mut MicroMesh, options: MicroOptions, mut owners: []mut u32) -> bool
func (s: &LimitSurface) Prepare(index: usize, out: &mut LimitFace) -> bool
func (f: &LimitFace) Sample(u: f64, v: f64) -> PatchSample
func (s: &LimitSurface) Evaluate(index: usize, u: f64, v: f64) -> PatchSample
func (m: &MicroMesh) Normals(mut normals: []mut Vec3) -> bool
func (m: &mut MicroMesh) Begin(n: usize, f: usize, o: MicroOptions) -> bool
func (m: &mut MicroMesh) Place(point: Vec3) -> bool
func (m: &mut MicroMesh) Raise(height: f64) -> bool
func PatchWeights(u: f64, v: f64) -> PatchStencil
func (w: &PatchStencil) Coefficient(index: usize) -> PatchWeight
func EvaluatePatch(control: []Vec3, weights: &PatchStencil) -> PatchSample
func SamplePatch(control: []Vec3, u: f64, v: f64) -> PatchSample
func OffsetPatch(p: &PatchSample, height: f64, hu: f64, hv: f64) -> PatchFrame
func GridPatch(src: []Vec3, width: usize, rows: usize, x: usize, y: usize, wrapU: bool, wrapV: bool, mut control: []mut Vec3) -> bool
func PBRDirect(n: Vec3, v: Vec3, l: Vec3, albedo: Vec3, metallic: f64, roughness: f64) -> Vec3
func PBRClearcoat(n: Vec3, v: Vec3, l: Vec3, coatWeight: f64, coatRoughness: f64) -> f64
func PBRFresnelRim(n: Vec3, v: Vec3, color: Vec3, power: f64, roughness: f64) -> Vec3
func ToneAgX(linearRgb: Vec3) -> Vec3
func PBRSubsurfaceWrap(n: Vec3, v: Vec3, l: Vec3, scatterColor: Vec3, wrap: f64, thickness: f64) -> Vec3
func PBRSheen(n: Vec3, v: Vec3, l: Vec3, sheenColor: Vec3, sheenRoughness: f64) -> Vec3
func PBRAnisotropic(n: Vec3, t: Vec3, v: Vec3, l: Vec3, f0: Vec3, roughness: f64, anisotropy: f64) -> Vec3
func PBREnvBRDFApprox(nv: f64, roughness: f64) -> [2]f64
func PBRSkyIrradiance(n: Vec3, groundColor: Vec3, horizonColor: Vec3, zenithColor: Vec3) -> Vec3
func FrontView() -> SculptView
func PickSurface(view: SculptView, x: f64, y: f64, points: []Vec3, normals: []Vec3, indices: []u32) -> SurfaceSample
func FitPins(pins: []Pin, mut coefficients: []mut Vec3, mut matrix: []mut f64) -> bool
func Pinned(p: Vec3, pins: []Pin, coefficients: []Vec3) -> Vec3
func PinnedNormal(p: Vec3, n: Vec3, pins: []Pin, coefficients: []Vec3) -> Vec3
func PlySize(vertices: usize, triangles: usize) -> usize
func EncodePly(points: []Vec3, normals: []Vec3, indices: []u32, mut dst: []mut u8) -> usize
func PlyLayout(data: []u8) -> PlyCounts
func DecodePly(data: []u8, mut points: []mut Vec3, mut normals: []mut Vec3, mut indices: []mut u32) -> bool
func LumaRec709(rgb: Vec3) -> f64
func BloomSoftKnee(rgb: Vec3, threshold: f64, knee: f64) -> Vec3
func ColorGrade(rgb: Vec3, exposure: f64, contrast: f64, saturation: f64) -> Vec3
func VignetteMask(uv: PostUV, strength: f64, softness: f64) -> f64
func ChromaticOffset(uv: PostUV, center: PostUV, strength: f64) -> PostUV
func DitherIGN(pixelCoord: PostUV) -> f64
func DitherTriangular(pixelCoord: PostUV, amount: f64) -> f64
func FXAALumaWeight(lCenter: f64, lN: f64, lS: f64, lE: f64, lW: f64, edgeThresh: f64, edgeMin: f64, subpix: f64) -> PostUV
func RayTriangle(origin: Vec3, direction: Vec3, a: Vec3, b: Vec3, c: Vec3) -> Hit
func TrianglePoint(a: Vec3, b: Vec3, c: Vec3, uv: [2]f64) -> Vec3
func TriangleNormal(a: Vec3, b: Vec3, c: Vec3) -> Vec3
func TriangleError(a: Vec3, b: Vec3, c: Vec3, uv: [2]f64) -> Vec3
func RayOrigin(p: Vec3, normal: Vec3, outgoing: Vec3, error: Vec3) -> Vec3
func LocalToWorld(n: Vec3, d: Vec3) -> Vec3
func WorldToLocal(n: Vec3, d: Vec3) -> Vec3
func CameraRay(uv: [2]f64, right: Vec3, up: Vec3, forward: Vec3, tanHalfFov: f64, aspect: f64) -> Vec3
func RefractRay(incident: Vec3, normal: Vec3, eta: f64) -> RefractSample
func FresnelDielectric(cosThetaI: f64, etaI: f64, etaT: f64) -> f64
func Sample1D(pixel: u32, index: u32, dimension: u32) -> f64
func Sample2D(pixel: u32, index: u32, dimension: u32) -> [2]f64
func CosineHemisphere(xi: [2]f64) -> HemisphereSample
func PowerHeuristic(a: f64, b: f64) -> f64
func UniformDisk(xi: [2]f64) -> [2]f64
func UniformSphere(xi: [2]f64) -> HemisphereSample
func UniformCone(cosThetaMax: f64, xi: [2]f64) -> HemisphereSample
func Sculpt(mut points: []mut Vec3, normals: []Vec3, indices: []u32, mask: []f64, brush: Brush, mut scratch: []mut Vec3) -> bool
func BeginSculpt(mut points: []mut Vec3, mut normals: []mut Vec3, indices: []u32, mut mask: []mut f64, mut scratch: []mut Vec3, mut log: []mut u8) -> Sculptor
func (s: &mut Sculptor) Probe(x: f64, y: f64) -> SurfaceSample
func (s: &mut Sculptor) ClearMask()
func (s: &mut Sculptor) Displace(offsets: []Vec3) -> bool
func (s: &mut Sculptor) Stamp(brush: Brush) -> bool
func (s: &mut Sculptor) Inflate(x: f64, y: f64, radius: f64, strength: f64) -> bool
func (s: &mut Sculptor) Flatten(x: f64, y: f64, radius: f64, strength: f64) -> bool
func (s: &mut Sculptor) Pinch(x: f64, y: f64, radius: f64, strength: f64) -> bool
func (s: &mut Sculptor) Crease(x: f64, y: f64, radius: f64, strength: f64) -> bool
func (s: &mut Sculptor) Smooth(x: f64, y: f64, radius: f64, strength: f64) -> bool
func (s: &mut Sculptor) Mask(x: f64, y: f64, radius: f64, strength: f64) -> bool
func (s: &mut Sculptor) Fit(targets: []DepthTarget, tolerance: f64) -> bool
func (s: &mut Sculptor) Finish() -> bool
func CurveAt(points: []Vec3, t: f64, normal: Vec3) -> CurveFrame
func StrandOffset(t: f64, shape: Strand) -> CurveOffset
func TaperWidth(root: f64, tip: f64, t: f64) -> f64
func RibbonAt(frame: CurveFrame, offset: CurveOffset, roll: f64, halfWidth: f64) -> Ribbon
func CatmullClark(src: []Vec3, width: usize, rows: usize, wrap: bool, mut dst: []mut Vec3) -> bool
func MeshTangents(positions: []Vec3, normals: []Vec3, texcoords: []Vec3, indices: []u32, mut tangents: []mut GlbTangent) -> bool
func (r: &mut TexelRaster) Begin(a: Vec3, b: Vec3, c: Vec3, width: usize, height: usize) -> bool
func (r: &mut TexelRaster) Next() -> bool
func TransportNormals(before: []Vec3, after: []Vec3, mut normals: []mut Vec3, indices: []u32, mut scratch: []mut Vec3) -> bool
func (s: &mut UVSplit) Split(indices: []u32, corners: []Vec3) -> bool
func TexelGutter(width: usize, height: usize, radius: usize, mut owner: []mut u32, mut queue: []mut u32) -> bool
func VolumeExtinction(absorption: Vec3, scattering: Vec3, density: f64) -> Vec3
func VolumeTransmittance(sigmaT: Vec3, d: f64) -> Vec3
func VolumeSource(sigmaT: Vec3, source: Vec3, d: f64) -> Vec3
func VolumeComposite(color: Vec3, sigmaT: Vec3, source: Vec3, mediumDepth: f64, surfaceDepth: f64) -> Vec3
func VolumeStart() -> Volume
func VolumeStep(volume: &mut Volume, sigmaT: Vec3, source: Vec3, d: f64) -> bool
func VolumeRatio(sigmaT: Vec3, majorant: f64) -> Vec3
func SampleFreeFlight(sigmaT: Vec3, limit: f64, xi: [2]f64) -> FreeFlight
func Equiangular(light: Vec3, direction: Vec3, reach: f64, xi: f64) -> [2]f64
func PhaseHG(cosTheta: f64, g: f64) -> f64
func SampleHG(forward: Vec3, g: f64, xi: [2]f64) -> PhaseSample
func VolumeHeightOpticalDepth(y0: f64, dy: f64, dist: f64, density: f64, falloff: f64) -> f64
func VolumeGodRay(origin: Vec3, dir: Vec3, lightPos: Vec3, lightColor: Vec3, sigmaS: Vec3, sigmaT: Vec3, g: f64, maxDist: f64, steps: u32) -> Vec3
func AdvanceSimulation(remainder: u32, elapsedMicros: u32, hz: u32, maxSteps: u32) -> SimulationAdvance
func Dispatch(mut dst: []mut u8, pos: usize, kernel: u32, x: u32, y: u32, z: u32) -> usize
func Draw(mut dst: []mut u8, pos: usize, vertices: u32, instances: u32) -> usize
func DrawIndexed(mut dst: []mut u8, pos: usize, indices: u32, instances: u32) -> usize
func DispatchIndirect(mut dst: []mut u8, pos: usize, kernel: u32, offset: u32) -> usize
func DrawIndirect(mut dst: []mut u8, pos: usize, offset: u32, indexed: bool) -> usize
func GridFits(width: u32, height: u32, layers: u32, groupX: u32, groupY: u32, groupZ: u32) -> bool
func GridSize(mut out: []mut u32, width: u32, height: u32, layers: u32, groupX: u32, groupY: u32, groupZ: u32) -> bool
func DispatchGrid(mut dst: []mut u8, pos: usize, kernel: u32, width: u32, height: u32, layers: u32, groupX: u32, groupY: u32, groupZ: u32) -> usize
func DispatchGridDraw(mut dst: []mut u8, pos: usize, kernel: u32, width: u32, height: u32, layers: u32, groupX: u32, groupY: u32, groupZ: u32, vertices: u32, instances: u32, indexed: bool) -> usize
func DispatchGridDrawIndirect(mut dst: []mut u8, pos: usize, kernel: u32, width: u32, height: u32, layers: u32, groupX: u32, groupY: u32, groupZ: u32, drawOffset: u32, indexed: bool) -> usize
func DispatchDrawIndirect(mut dst: []mut u8, pos: usize, kernel: u32, dispatchOffset: u32, drawOffset: u32, indexed: bool) -> usize
func DispatchBatch(mut dst: []mut u8, pos: usize, firstKernel: u32, count: u32, x: u32, y: u32, z: u32) -> usize
func PackU32(mut dst: []mut u8, pos: usize, value: u32) -> bool
func PackI32(mut dst: []mut u8, pos: usize, value: i32) -> bool
func PackBool(mut dst: []mut u8, pos: usize, value: bool) -> bool
func PackF32(mut dst: []mut u8, pos: usize, value: f32) -> bool
func PackVec4(mut dst: []mut u8, pos: usize, values: []f32) -> bool
func PackMat3(mut dst: []mut u8, pos: usize, values: []f32) -> bool
func PackMat4(mut dst: []mut u8, pos: usize, values: []f32) -> bool
func PackFrustum(mut dst: []mut u8, pos: usize, clip: []f32) -> bool
func MaterialRuns(mut starts: []mut usize, records: []u8, count: usize, stride: usize, keyBytes: usize) -> usize
func MaterialGroups(mut order: []mut usize, mut slots: []mut usize, records: []u8, count: usize, stride: usize, keyBytes: usize) -> usize
func PackSceneBounds(mut dst: []mut u8, snapshot: []u8, bounds: []f32) -> usize
func MaterialOrder(mut order: []mut usize, slots: []usize, bounds: []f32) -> usize
func PoseUpdates(mut spans: []mut usize, previous: []u8, current: []u8) -> i32
```

## Web, documents, fonts and media

### std.web

HTTP message parsing/formatting, WebSocket framing, server-sent events, signed session/CSRF/flash cookies, cache/ETag helpers, CSS rule helpers, and binary GSXM DOM patch encoding/decoding. See [Web servers and pages](/docs/web-and-kdm) and [`/api/std.web`](/api/std.web).

### std.mdpp

Renders Markdown++ (admonitions, TeX-to-MathML formulas, syntax highlighting, footnotes, frontmatter, slide splitting, and directives) into caller-owned HTML buffers at run time. Use `@mdpp_file` for compile-time pages. See [`/api/std.mdpp`](/api/std.mdpp).

### std.textlayout

UTF-8 decoding, TrueType/WOFF/WOFF 2.0 parsing and authoring (`.kdfont`, subsetting, linting `KF001`–`KF009`, SVG specimens), i18n/BiDi and Arabic shaping, line breaking, paragraph presentation, and SDF/MSDF glyph atlas packing. See [`/api/std.textlayout`](/api/std.textlayout).

### std.media

Zero-alloc bitstream readers (`ReadBit`, `ReadBits`, `ReadUe`, `ReadRice`), IMA ADPCM audio encode/decode, `Sad4x4`, integer BT.709 `YuvToRgbPixel`, lock-free audio ring indices, and clamped PCM mixing (`MixPcm16Clamped`). See [`/api/std.media`](/api/std.media).

## Isolation and mesh networking

### std.cell

Supervises Linux sealed workers (`Probe`, `VerifySeal`, `Spawn`, `ShmCreate`, `ShmAttach`, `Poll`, `Kill`, `Close`) and pinned macOS arm64 / Windows amd64 workers (`SpawnPinned`) over framed pipes (`WriteFrame`, `ReadFrame`, `WriteFrameStdio`, `ReadFrameStdio`). See [Capabilities](/docs/capabilities) and [`/api/std.cell`](/api/std.cell).

### std.mesh

Post-quantum mesh identity generation (`GenerateIdentity`, `IdentityFingerprint`), replay windows (`ReplayInit`, `ReplayCheck`, `ReplayAccept`), handshake state machine (`BuildHandshakeInit`, `RespondHandshake`, `CompleteHandshake`), authenticated packet framing (`SealPacket`, `OpenPacket`), and UDP binding (`UdpBind`). See [`/api/std.mesh`](/api/std.mesh).

## Desktop graphics, path tracing and scene interchange

### std.window

Opens native desktop windows (`Open`, `Present`, `Poll`, `SetTitle`, `Wait`, `Close`, `PackRgb`, `uses /window:rw`) across Linux (XCB or `--direct-display` Vulkan), macOS, and Windows (including `window.accelerate()` and `window.overlay()`). See [3D scenes](/docs/scene3d#native-desktop-rendering) and [`/api/std.window`](/api/std.window).

### std.evdev

Zero-capability decoder for 24-byte little-endian Linux `input_event` mouse packets (64-bit `timeval`). Provides `ConsoleMouse` (`x`, `y`, `buttons`, `dx`, `dy`, `wheel`, `pending`, `dropped`) and `MousePacket(m: &mut ConsoleMouse, packet: []u8, width: i32, height: i32, wheel: &mut i32) -> !bool`. Returns `true` on a button edge or sync loss (`SYN_DROPPED`), and publishes motion and buttons together on `SYN_REPORT`. Shared by `--direct-display` console input and headless virtual-mouse replay tests. See [`/api/std.evdev`](/api/std.evdev).

### std.gpu

Coarse `/gpu` boundary primitives: backend-independent KFG4 frame-graph encode/decode/validate, domain-separated 128-bit cache keys, lease-aware LRU index (zero implicit destruction), 48-byte `CacheHeader` framing, and alignment/row-copy helpers. See [`/api/std.gpu`](/api/std.gpu).

### std.camera

Right-handed camera rigs in metres with a 35 mm default lens, shift/roll, WebGPU `[0, 1]` depth projection, thin-lens defocus blur coefficient, `Depth`, `FocusAt`, `Compose`, `Resolve`, and column-major matrix packing (`Write`). See [`/api/std.camera`](/api/std.camera).

### std.color

CIE 1931 2-degree standard observer tables, exact chromaticity-derived 3×3 color-space matrices (`ACEScg`, `AP0`, `Rec709`, `Rec2020`, `XYZ`), hero-wavelength spectral transport, Abbe-Cauchy dispersion, and ACES 2.0-style JMh output transforms. See [`/api/std.color`](/api/std.color).

### std.imageqa

Perceptual image comparison helpers for rendered outputs: CIEDE2000 (`DeltaE00`), `ComputeSSIM`, `HpRatio`, luminance statistics (`ComputeLumaStats`), `FindWorstTiles`, and thresholded `CompareImages`. See [`/api/std.imageqa`](/api/std.imageqa).

### std.scene3d

Wire-format scene delta packets (`SceneBeginWire`, `ScenePutCamera`, `ScenePutTransform`, `ScenePutMaterial`, `ScenePutInstances`, `ScenePutMesh*`, `SceneSealWire`) and WebGPU command-buffer encoding (`SceneEncodeFrameV2`, `SceneEncodeMeshFrameV2`). See [3D scenes](/docs/scene3d#send-scene-updates) and [`/api/std.scene3d`](/api/std.scene3d).

### std.stage

USD-style layered scene composition with opinions, reference arcs, variant selections, instance bindings, typed attribute resolution, and rational `TimeCode` / subframe sampling. See [`/api/std.stage`](/api/std.stage).

### std.usda

Zero-alloc OpenUSD ASCII (`#usda 1.0`) subset import/export backed by caller-owned `UsdaLayerBuf` storage, preserving declared USD attribute types and unnormalized `float4` time samples alongside `std.stage` layers. See [`/api/std.usda`](/api/std.usda).

### std.mtlx

Schema-clean MaterialX 1.39.4 XML export for OpenPBR 1.1.1 surfaces (`MtlxExportOpenPBRWithUIName` and `MtlxExportOpenPBRTextures` for sRGB base color, raw scalar maps, and tangent-space normal maps), reusing `std.xml`. See [`/api/std.mtlx`](/api/std.mtlx).

### std.render

Zero-alloc CPU/GPU path tracer with thin-lens `CameraRay`, `CpuReferenceTrace` / `CpuReferenceTracePackedScene`, physical sky baking (`BakePhysicalSkyEnv`), optical post-processing (`ApplyOpticalPost`), adaptive sampling, ReSTIR, SVGF denoising, inverse OpenPBR, and LPE AOVs. See [`/api/std.render`](/api/std.render).

### std.studio

Headless studio rendering session controller (`StudioSessionInit`, `StudioExecCommand`, `StudioLoadTakeJson`, `StudioSaveTakeJson`) with an MCP JSON bridge (`StudioMcpHandle`, `StudioMcpHandleStatus`). See [`/api/std.studio`](/api/std.studio).
