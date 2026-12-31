# The standard library

This folder holds the `std` modules. The compiler has them inside, so a program needs no files from here: write `import std.text` and call `text.Find`. The [`x/`](../x) directory is reserved strictly for experimental incubator modules (such as `x.browser` for `--target=browser`).

To look something up:

- `kuda api` lists the topics of the built-in reference, and `kuda api json` prints what it says about a word.
- `kuda doc stdlib/text.kd` prints the public functions of a file, with their comments.
- The comment at the top of each file says what the module does and how to use it.
- [Packages and the standard library](../docs/PACKAGES_AND_STDLIB.md) has examples.

## Modules

### Text and data formats

| Module | What it does |
| --- | --- |
| `std.text` | Search, trim, split, parse numbers and format into a buffer, all in UTF-8 |
| `std.json` | Reads and writes JSON |
| `std.xml` | Reads and writes XML 1.0, without DTDs |
| `std.toml` | Reads and writes TOML 1.0 |
| `std.csv` | Reads and writes CSV, with a separator of your choice |
| `std.cbor` | Reads and writes CBOR in its deterministic form |
| `std.base64` | Encodes and decodes Base64, with the usual alphabet or the one for addresses |
| `std.hex` | Encodes, decodes and validates hexadecimal strings |
| `std.uuid` | Generates, formats, parses and validates RFC 4122 UUID v4 values |
| `std.wire` | Reads and writes binary integers and variable-length numbers, and checks CRC-32 |
| `std.mdpp` | Turns Markdown++ into HTML while the program runs, with MathML formulas, footnotes, directives, and safe component data tags |

### Collections, numbers and time

| Module | What it does |
| --- | --- |
| `std.core` | Minimum, maximum, clamp, alignment, search and sort of `i64` |
| `std.collections` | Maps, sets, vectors, rings, heaps and lists in memory that you provide |
| `std.sort` | Sorts and searches slices, with a comparison of your own if you need one |
| `std.math` | Floating-point functions with the same result on every platform |
| `std.math3d` | 3D vectors and matrices, and fixed-point numbers for physics |
| [`std.camera`](../docs/CAMERA.md) | Frame a subject, move a camera, set focus and exposure, project points and cast picking rays |
| `std.sci` | Tensor indexes, signal processing, statistics, dual numbers, and TurboQuant primitives (FWHT, 2/3/4-bit packing, QJL sign dot, ADC LUT scoring) |
| `std.decimal` | Exact amounts of money |
| `std.time` | Dates and times in UTC, years 0000 to 9999 |

### Files and the network

| Module | What it does |
| --- | --- |
| `std.fs` | Lists, copies and removes folder trees, hashes files, reads trimmed files, appends and replaces a file in one step |
| `std.env` | Reads and parses environment variables with zero allocation |
| `std.path` | Joins, cleans and splits paths |
| `std.tar` | Reads tar archives |
| `std.flate` | Unpacks gzip and DEFLATE data |
| `std.http` | HTTP/1.1 requests and responses, and a TCP listener |
| `std.web` | HTTP/1.1 framing, WebSocket, server-sent events, signed sessions/CSRF/flash, cache tags, scoped CSS, safe HTML/URL escaping, and 24-byte GSXM patches |
| `std.https` | Fetches a file over HTTPS |
| `std.url` | Takes `http`, `https` and `unix` addresses apart, and has percent-encoding |
| `std.tls` | TLS 1.3, client and server, with or without a client certificate, and RFC 7301 ALPN (`OfferAlpn`, `NegotiatedAlpn`, fatal alert `120`). Nobody outside this project has reviewed it. |
| `std.x509` | Reads certificates, checks the chain of a server or a client, and makes P-256 certificates |
| `std.mesh` | Encrypted packets between two nodes over UDP, with keys that are meant to resist quantum computers. Nobody outside this project has reviewed it. |
| `std.plan9` | The messages of the 9P2000.L protocol, a small client for TCP and Unix sockets, a server for one folder (refusing symbolic links with `P9_ELOOP` and filtering them from `TREADDIR`), and a check of the seal in a program file |

### Cryptography

| Module | What it does |
| --- | --- |
| `std.crypto` | SHA-256, HMAC, CRC-32C, SipHash, FNV and hybrid logical clocks |
| `std.sha512` | SHA-384 and SHA-512 |
| `std.aead` | Encryption with ChaCha20 and Poly1305 |
| `std.x25519` | Key exchange |
| `std.ec` | Checks ECDSA signatures on P-256 and P-384, and signs and makes public keys on P-256 |
| `std.rsa` | Checks RSA signatures |
| `std.bigmod` | Arithmetic modulo a large public number |
| `std.pqc` | Key exchange with ML-KEM-768, alone or together with X25519, and SHA3 and SHAKE |
| `std.mldsa` | Digital signatures with ML-DSA-65 |
| `std.factotum` | A vault of up to 32 secret keys that signs and seals for other programs and does not give a key out |

`std.rsa` and `std.bigmod` take time that depends on their input. Use them with public values only, never with a private key. In `std.ec` only `SignDeterministic` and `PublicKey` are for private keys: no branch, index, loop count or division in them depends on the key or on the nonce. Both work on P-256 only and refuse P-384. Before they return they write zeros over the stack that they used (about 8.4 KB of stack). They do not clear your own copies of the key, the registers or the stacks of other threads.

### Graphics, animation and tasks

| Module | What it does |
| --- | --- |
| `std.cell` | Programmatic Linux sealed-cell supervisor (`VerifySeal`, `Spawn`, `Probe`), `memfd` shared memory, and length-prefixed IPC framing |
| `std.window` | Thin cross-platform native window surface (`Open`, `Present`, `Poll`, `SetTitle`, `Close`) backed by pure-Kuda Linux X11 and Win32 GDI |
| `std.scene` | Describes a 3D scene in layers and resolves them |
| `std.scene3d` | Standalone 3D scene packets (KSCN) and KGPU v2 WebGPU command stream encoding |
| `std.selena` | Compiles shaders, builds solids and meshes, and runs [compute, draw and post passes on Metal](../docs/SELENA_GRAPHS.md#run-a-graph-on-metal). |
| `std.textlayout` | OpenType/TrueType parsing, i18n/BiDi/Arabic shaping, grapheme/line breaking, paragraph presentation, hit-testing/caret geometry, SDF/MSDF glyph rasterization, shelf atlas, and `.kdfont` font authoring/TTF/WOFF1/WOFF2/Brotli codecs |
| `std.media` | Zero-alloc audio/video bitstream readers, IMA ADPCM, SAD/YUV pixel helpers, audio ring indexing, and clamped PCM mixing |
| `std.space` | Positions and directions whose type names their space, so two spaces cannot be mixed |
| `std.keyframes` | Values that change over time: straight lines between points, easing curves, springs, and conversions between milliseconds, frames and beats |
| `std.task` | Checks the frames of task journals, and adds up slices as a tree |

## How a library function reports failure

This rule holds for every public function in `stdlib/` and `x/`.

| Return | When |
| --- | --- |
| `?T` | There is one way to have no answer, and it is normal: `Find` found nothing, or a buffer is too short. |
| `T ! E` | The caller can act on the cause: the text is cut or wrong, a number is out of range, the peer closed the connection. |
| `!T` | The number of the error comes from the operating system. |
| `bool` | The function answers a question, or says whether a write fitted. |

Also use `T ! E` for a function that is called in a chain with others that have one, so that `?` passes every cause on. When a function can fail in both ways, put `Errno` in its error set. A reader or writer that remembers its first failure gets one typed call for the end, such as `ByteReader.Check`.

Name the enum after the topic with `Err` at the end, such as `NumberErr`, and declare it above the first function that fails with it. Name a variant for the cause, and never `Ok`. Use the shared words where they fit: `End` or `Truncated` for missing input, `Short` for an output buffer, `Syntax(offset)`, `Range` and `Missing`.

```kuda
enum PortErr {
    Empty,
    BadDigit(usize),
    Range,
}

func Port(s: []u8) -> u16 ! PortErr {
    if s.len == 0 {
        fail PortErr.Empty
    }
    var n: u32 = 0
    for i, c in s {
        if c < 48 || c > 57 {
            fail PortErr.BadDigit(i)
        }
        n = n * 10 + (c - 48) as u32
        if n > 65535 {
            fail PortErr.Range
        }
    }
    return n as u16
}
```

The order of the variants can change, so do not store or send the number of one.

To replace a function, add the new one, mark the old one `@deprecated("use Port")` and keep it for one release. `kuda check` then names the replacement at each call.

## When you change a module

1. Put a `test` block for each error variant into the module and run it with `kuda test stdlib/json.kd`. The files of `std.text`, `std.crypto`, `std.sort` and `std.sci` cannot be tested this way, because every program contains them. `std.bigmod`, `std.ec` and `std.tls` cannot either: a check of these files alone stops with `KD3002`. `scripts/test_kudac_tls.kd` tests them as imports, and `scripts/test_std_ec.kd` the signatures of `std.ec`.
2. Add one program for the module to `scripts/test_kudac_stdlib.kd`. For `std.collections`, call each new public function in `scripts/test_kudac_collections.kd`.
3. In `std.collections`, `u64` and `usize` are one type. Two `impl` blocks for them must have the same methods.
4. Use the bounds `T: Eq` and `T: Ord` instead of one function for each element type. The compiler answers them without an `impl`. `Contains(items, want)` and `Max(items)` in `std.collections` show how.
5. `TableEach` and `sort.SortWith` take a function as an argument. A program that calls them needs v0.20.0 or later.
