# Kuda packages and embedded modules

This page is for people who write Kuda programs. It shows how to lay out a project, how to use code from other projects, and which library modules the compiler contains.

Library modules are inside the compiler. Import one and use it, also without a network:

```kuda
pkg main

import std.text

func main() uses /io/stdout:wo {
    match text.ParseInt(b"42") {
        Result.Ok(n) => println("{n + 1}"),
        _ => println("not a number"),
    }
}
```

### Standard library completeness vs. layered dependencies

One self-hosted pure-Kuda binary bundles the compiler, formatter, strict linter, test runner, formal verifier, LSP/MCP servers, and **64 embedded `std.*` modules** (61 named `std.*=` entries in `kudac/standalone/native.libs` plus compiler-linked `std.text`, `std.crypto`, and `std.sort`, split into **26 Tier-1 core** and **38 Tier-2 frontier** modules; inspect offline with `kuda api tiers` or `kuda api std.<mod>`). Most CLI tools, network services, cryptographic protocols, data-format parsers, CGI renderers, native windows, and sandboxed workers need **zero external dependencies**.

Pull in an external package only when it adds a substantial architectural layer above `std.*`:

- **[Shimu](https://github.com/odvcencio/shimu)** (`github.com/odvcencio/shimu`): Web framework and reactive UI layer built on Kuda's `std.http` and `std.web` — file-based routing, zero-alloc chunked SSR, `shimu split` 7-artifact SMT-verified reactive `.kdm` components (`@query`, `@derive`, `@action`, `@live`, `@optimistic`), CSRF/OAuth/session actions (`web/auth`, `web/action`, `web/oauth`), KDB v1 binary DOM patches + `optimistic.js` (2,501 B), reactive DAG + DeltaDB CMS/PGWire group-commit, HTTP/2 + ALPN + PQ mesh hub, `shimu verify --app`/`plan`/`release`/`replay`, and web utilities (SEO/feeds, assetpipe/imagepipe, content, rate limiting, traps, syntax highlighting, API reference, telemetry, WebMCP, UI components). Kuda owns 3D rendering entirely (`std.selena`, `std.render`, `std.mtlx`, `std.usda`, `std.camera`, `std.scene`, `std.scene3d`, `std.stage`, `std.studio`, `std.keyframes`, `std.color`, `std.gpu`, `std.window`, and `stdlib/browser/*`).
- **[DeltaDB](https://github.com/odvcencio/deltadb)** (`github.com/odvcencio/deltadb`): Multimodel persistent and distributed state engine (SQL, KV, vector, full-text, and Raft consensus).

---

## 1. Projects and `kuda.toml`

### Start a project

1. Run `kuda new svc`. It creates the folder `svc` with a `kuda.toml` and a `main.kd`. `kuda init` does the same in the current folder.
2. Run `kuda run svc`.
3. Add more files next to `main.kd` with the same `pkg` line, or put a package into a folder of its own.

```text
svc/
  kuda.toml         name, version, dependencies, limits
  main.kd           pkg main
  main_test.kd      tests of this package
  store/
    store.kd        pkg store
```

`main.kd` uses the package `store` with `import svc.store`, where `svc` is the name in `kuda.toml`. The name after `pkg` must be the name of the folder (`KD5003`). [`SPEC.md`](SPEC.md) has the rules for imports, `internal` folders and exported names.

`kuda build`, `run`, `check`, `test` and `verify` take a file or a folder. `kuda check`, `verify` and `pkg` also take the path of a `kuda.toml`.

### The manifest

```toml
[package]
name = "svc"
version = "0.1.0"
edition = "2026"

[dependencies]
deltadb = "github.com/odvcencio/deltadb@v0.5.0"
helper = { path = "../helper" }

[capabilities]
allow = ["/fs:ro", "/io/stdout:wo"]
```

| Section | Keys | Meaning |
|---|---|---|
| `[package]` | `name`, `version`, `edition`, `module` | `name` is the first part of an import. `module` is the full path of a published module, such as `github.com/you/svc` |
| `[dependencies]` | one line for each package | see "Dependencies" below |
| `[replace]` | a name or a module path | a local folder that stands in for a dependency |
| `[modules]` | `private` | patterns for modules that `kuda get` treats as private |
| `[capabilities]` | `allow` | the largest set of capabilities of the program (`KD4202`) |
| `[workspace]` | `members` | folders with more projects; `kuda pkg` and `kuda check` also check their manifests |
| `[targets]` | `enabled` | read, without an effect on a build |

Write each value on one line. A list over several lines stops the build with `KD5000`.

### Limit what a program can do

`allow` lists capabilities as in a `uses` row. The build stops with `KD4202` when a function of the project, or of a package that it imports, declares one that is not in the list. A project without `allow` has no limit. An empty list allows nothing.

`allow` and `caps` know these entries:

| Path | Modes |
|---|---|
| `/fs` | `ro`, `rw` |
| `/net`, `/net/tcp`, `/net/udp` | `stat`, `ro`, `wo`, `rw` |
| `/clock`, `/rand`, `/env`, `/io/stdin` | `ro` |
| `/io/stdout`, `/io/stderr` | `wo` |
| `/proc` | `exec`, `ctl` |
| `/proc/fork` | `ctl` |
| `/gpu` | `rw`, `ctl` |
| `/window` | `rw`, `ctl` |
| `/unsafe`, `/unsafe/raw`, `/unsafe/ffi`, `/unsafe/mmio`, `/unsafe/asm` | without a mode, or with the usual one |

- **Any other entry allows nothing, and there is no message.** Examples are `/fs:ctl` and `/fs/data:ro`. A program that declares one of these builds only without `allow`.
- `rw` covers `ro`, and for `/net` also `wo` and `stat`. `/net` covers `/net/tcp` and `/net/udp`. `/proc:ctl` covers `/proc:exec` and `/proc/fork:ctl`. `/gpu:ctl` covers `/gpu:rw`. `/window:rw` and `/window:ctl` map to the window capability bit in `kudac/pkg.kd`.
- Only the manifest of the project that you build counts. The `allow` row of a dependency does not limit that dependency.
- `caps` on a dependency limits what that dependency declares, and `pure = true` allows it to declare nothing. More than that stops the build with `KD4305`.

These checks compare `uses` rows across the project and all transitively imported packages. Every non-hidden function (exported or private) and callback must declare its minimal `uses` rows (`KD4201`, `#715`), and `@audited_unsafe` encapsulates `/unsafe/*` rights. When you run `kuda check kuda.toml` on a project without `kuda.lock`, the CLI also checks its source directory (`src/` or the manifest directory) so transitive `KD4202` errors are caught consistently. [`SPEC.md`](SPEC.md#41-paths-and-modes) has the rules for rows.

To enforce limits on the running program, use [`kuda build --seal`](../kudac/standalone/README.md#seal-a-program) or [`kuda cell-run`](../kudac/standalone/README.md#run-a-sealed-program-in-a-sandbox).

### Dependencies

| Line in `[dependencies]` | Where the package comes from |
|---|---|
| `helper = { path = "../helper" }` | a folder; a relative path starts at this `kuda.toml` |
| `lib = "example.com/you/lib@v1.2.0"` | the module cache, at exactly this version |
| `lib = { module = "example.com/you/lib", version = "v1.2.0" }` | the same, in the long form |
| `lib = { path = "../lib", caps = ["/net:ro"] }` | with a limit on its capabilities; `pure = true` allows none |
| `lib = { module = "...", version = "...", private = true }` | a private module |

The name on the left must be the `name` in the manifest of that package (`KD5000`). A package that you name by its module path also needs the same path as `module` in its own manifest (`KD5014`). `import lib` uses its top folder, and `import lib.util` its folder `util`.

A build uses no network. Fetch modules first:

```sh
kuda get                              # everything in [dependencies]
kuda get github.com/odvcencio/deltadb@v0.5.0
```

On Linux, `kuda get` fetches a public module from GitHub with `git`, if `git` is on your `PATH`. Otherwise it uses an HTTPS client of its own, which nobody outside this project has reviewed. [Fetch a module](../kudac/standalone/README.md#fetch-a-module) has the options.

The compiler looks for a package in this order:

1. `KUDA_REPLACE`, a list such as `lib=../lib,db=../db`, with a name or a module path on the left;
2. `[replace]` in the project that you build, then `[replace]` in the manifest that names the dependency;
3. the `path` of the dependency;
4. the module cache: `private/<module>@<version>`, then `<module>@<version>`.

A relative path in the first step, or in the `[replace]` of the project, starts at the folder of the project. Any other one starts at the manifest that has it.

The cache is `$KUDA_MOD_CACHE`, or `$XDG_CACHE_HOME/kuda/mod`, or `$HOME/.cache/kuda/mod`. The compiler does not choose between versions: a cached module with another version in its manifest is refused.

| Code | Meaning |
|---|---|
| `KD5000` | `kuda.toml` cannot be read |
| `KD5001` | packages import each other in a circle |
| `KD5002` | no such `std.` or `x.` module |
| `KD5003` | the package is not found or not declared |
| `KD5004` | an `internal` package is used from outside its parent folder |
| `KD5005` | one folder has two `pkg` names; the message lists them with a file of each |
| `KD5010` | a source does not match `kuda.lock` |
| `KD5011` | one file imports two packages with the same last name; give one another name with `as` |
| `KD5014` | the module is not in the cache, or its manifest has another module path or version |
| `KD5015` | `kuda audit`: a version is neither a version tag nor a commit |

### The lockfile

`kuda lock` writes `kuda.lock` with a digest of each source and each `*_test.kd` file of your project and its dependencies:

```sh
kuda lock              # write kuda.lock
kuda lock --verify     # compare it with the files
kuda audit             # the same, and check capabilities and versions
```

Keep the file with your sources. When it is there, `kuda check` and `kuda build` refuse a source that changed (`KD5010`). Run `kuda lock` again after a change that you want.

`kuda test` reads the `*_test.kd` files without the lock, so you can change a test and run it. A `build`, `run` or `check` that names such a file, for example `kuda build -o e2e tests/e2e_test.kd`, compares it with the lock like any other source. Use a current compiler (older pre-v0.21 builds reject locks that list tests). The [compiler manual](../kudac/standalone/README.md#write-and-check-a-lockfile) has the details.

### Private modules

A module is private when its line has `private = true`, when `kuda get` gets `--private`, or when a pattern in `[modules]` `private`, `$KUDA_PRIVATE` or `$GOPRIVATE` matches it.

- `kuda get` always fetches a private module with `git`, never from a public archive.
- It uses the token in `$KUDA_GIT_TOKEN`, `$GITHUB_TOKEN` or `$GH_TOKEN`, in this order, over HTTPS. Without a token it uses SSH, if `$SSH_AUTH_SOCK` is set or `~/.ssh/id_ed25519` or `~/.ssh/id_rsa` exists.
- For the time of the download, the token is in a temporary git configuration file in the cache folder with mode 0600. It is not on a command line. `kuda get` deletes the file afterwards.
- `git` cannot ask for a password (`GIT_TERMINAL_PROMPT=0`).
- The files go to `private/` in the cache, in a folder with mode 0700.

The [compiler manual](../kudac/standalone/README.md#fetch-a-module) describes `kuda get --archive`, the limits for archives, and what happens on macOS.

---

## 2. Where modules live

`std.*` modules are in `stdlib/`, and `x.*` modules, which are for applications, in `x/`. An import gives a module the last part of its path as a name. `import std.collections as c` gives it another one.

- `kuda doc stdlib/text.kd` prints the public declarations of a module, from a copy of this repository.
- Modules allocate no memory. Where a result needs room, you pass a buffer.
- A function that can fail says why with a typed error such as `NumberErr`. A search that finds nothing, and a formatter whose buffer is too short, return `none`. [`stdlib/README.md`](../stdlib/README.md) has the full rule.
- `kuda doc` also shows the `uses` row of each function that needs a capability. A module can have more of them than the one call in the table.
- The manual has [notes on single modules](../kudac/standalone/README.md#notes-on-single-libraries), such as the functions of `std.fs` and `std.http`.
- `import std.fs` hides the built-in `fs` calls. Write `import std.fs as stdfs` to use both.

### Stability tiers (Tier-1 core vs. Tier-2 frontier)

The source-generated reference `internal/apidoc/modules.json` (produced by `scripts/gen_apidoc.kd` and served via `kuda api tiers` / `kuda api std.<mod>`) tags every bundled `std.*` module with its stability tier, matching [`SPEC.md`](SPEC.md#9-release-candidate-contract-baseline-targeting-v0300):

- **Tier-1 core (`core`, 26 modules):** `std.core`, `std.text`, `std.json`, `std.path`, `std.collections`, `std.crypto`, `std.aead`, `std.x25519`, `std.ec`, `std.pqc`, `std.mldsa`, `std.tls`, `std.http`, `std.sci`, `std.cell`, `std.window`, `std.fs`, `std.env`, `std.time`, `std.sort`, `std.hex`, `std.base64`, `std.uuid`, `std.url`, `std.wire`, `std.math`.
- **Tier-2 frontier (`frontier`, 38 modules):** `std.audio`, `std.bigmod`, `std.camera`, `std.cbor`, `std.color`, `std.csv`, `std.decimal`, `std.evdev`, `std.factotum`, `std.flate`, `std.gpu`, `std.https`, `std.image`, `std.imageqa`, `std.keyframes`, `std.math3d`, `std.mdpp`, `std.media`, `std.mesh`, `std.mtlx`, `std.plan9`, `std.render`, `std.rsa`, `std.scene`, `std.scene3d`, `std.selena`, `std.sha512`, `std.space`, `std.stage`, `std.studio`, `std.tar`, `std.task`, `std.textlayout`, `std.toml`, `std.usda`, `std.web`, `std.x509`, `std.xml`.

### Text, numbers and time

| Module | Use it to | One call |
|---|---|---|
| `std.text` | search, split, parse and format text; Base64, hexadecimal and URL encoding | `ParseInt(data: []u8) -> i64 ! NumberErr` |
| `std.base64` | encode and decode Base64, and get the size of the buffer first | `Encode(src: []u8, mut dst: []mut u8) -> usize ! Base64Err` |
| `std.hex` | encode, decode and check hexadecimal text | `Encode(src: []u8, mut dst: []mut u8) -> usize ! HexErr` |
| `std.uuid` | make random UUIDs (version 4), read and write them | `V4() -> !Uuid uses /rand:ro` |
| `std.core` | clamp, align and hash small values; typed IDs | `ClampI64(v: i64, lo: i64, hi: i64) -> i64` |
| `std.sort` | sort slices in place, also with your own order | `SortU32(mut a: []mut u32)` |
| `std.collections` | lists, maps, sets, rings, heaps and arenas over your buffers | `NewList<T>(mut data: []mut T) -> List<T>` |
| `std.decimal` | amounts of money without rounding errors of floats | `Fee(amount: i64, bps: i64) -> i64 ! DecimalErr` |
| `std.time` | read, write and calculate dates in UTC | `ParseTimestamp(src: []u8) -> Instant ! TimeErr` |
| `std.math` | sine, exponential and other functions for `f32` and `f64` | `SinF64(x: f64) -> f64` |
| `std.math3d` | vectors, matrices and fixed-point numbers for 3D | `Vec3Dot(a: Vec3f, b: Vec3f) -> f32` |
| [`std.camera`](CAMERA.md) | frame a subject with a physical lens and WebGPU depth | `Compose(subject: math3d.Vec3f) -> Frame` |
| `std.space` | give positions and transforms a type for their space | `Compose<A, B, C>(first: Xform<A, B>, second: Xform<B, C>) -> Xform<A, C>` |
| `std.sci` | statistics, Fourier transforms, geometry, outward-rounded intervals, strided views and reverse-mode AD | `IvAdd(a: Interval64, b: Interval64) -> Interval64` |
| `std.keyframes` | read a control curve at any sample rate; convert between frames, beats and milliseconds; ease a movement | `Evaluate(points: []Point, clock: u64, rate: u32, divisor: u32, cursor: &mut usize) -> f64` |

### Files and data formats

| Module | Use it to | One call |
|---|---|---|
| `std.fs` | copy and remove folders, hash files, read a whole file, replace a file in one step | `WriteFileAtomic(path: str, data: []u8) -> !usize uses /fs:rw, /rand:ro` |
| `std.path` | join and normalize paths | `JoinInto(a: []u8, b: []u8, mut out: []mut u8) -> ?[]u8` |
| `std.env` | read an environment variable as text, a number or a `bool`, with a default | `Int(name: str, fallback: i64) -> i64 uses /env:ro` |
| `std.json` | read and write JSON | `ReadU64(s: []u8) -> u64 ! JsonErr` |
| `std.toml` | read and write TOML 1.0 | `Next(r: &mut TomlReader) -> TomlToken ! TomlErr` |
| `std.csv` | read and write CSV | `NewReader(data: []u8, delimiter: u8) -> CsvReader ! CsvErr` |
| `std.xml` | read and write XML 1.0 | `Next(r: &mut XmlReader) -> XmlTok ! XmlErr` |
| `std.cbor` | read and write CBOR in its deterministic form | `WriteUint(w: &mut Encoder, n: u64)` |
| `std.wire` | read and write binary fields; CRC-32 (IEEE) | `EncodeUvarint(v: u64, mut dst: []mut u8) -> ?[]u8` |
| `std.flate` | unpack gzip files and DEFLATE data | `Unpack(z: &mut Reader, data: []u8, out: []mut u8) -> usize ! FlateErr` |
| `std.tar` | read tar archives | `CheckPath(path: []u8) -> void ! TarErr` |
| `std.mdpp` | turn Markdown into HTML while the program runs, with formulas and footnotes | `Render(src: []u8, out: []mut u8) -> Result` |
| `std.plan9` | read and write the messages of 9P2000.L, a protocol for files over a network, with `Tstatfs`, `Tlcreate`, `Tmkdir` and `Tunlinkat` (incl. `P9_DOTL_CREAT`); keep a table of open files; serve a folder of the host, read only if you ask (`ExportDirHandleFrame`, which refuses symbolic links with `P9_ELOOP` on the root leaf and every relative component and filters them from `TREADDIR`); talk to a server over TCP or a Unix socket; check the seal of a program file (incl. `Factotum`) | `VerifyElfSeal(path: str, mut manifest_out: []mut u8, mut out_len: &mut usize) -> !SealInfo uses /fs:ro`, `ExportDirHandleFrame(root_dir: str, read_only: bool, st: &mut ExportDirState, req: []u8, mut resp: []mut u8) -> !usize uses /fs:rw` |
| `std.factotum` | keep up to 32 secret keys in memory (`Vault`) with 4-version Transit rotation/rewrap, HMAC-SHA256, ChaCha20-Poly1305 AEAD, keyless ECDSA P-256 signing (`KEY_P256`, `VaultSignP256`, `/sign-p256/<name>`, `ClientSignP256`), metadata-only JSON, scrub and wipe; Shamir Secret Sharing over GF(256) (`ShamirSplit`, `ShamirSplitRand`, `ShamirCombine`, hex codecs); MEK wrapping and encrypted-at-rest storage (`WrapKey`, `UnwrapKey`, `EncryptSecretAtRest`, `DecryptSecretAtRest`); serve the keys as 9P2000.L files (`HandleFrame`, `HandleFrameScoped` with `PolicyScope`, `ServeConn`); a client that needs only `/factotum:ctl` and `/clock:ro` (`ClientDialUnix`) | `VaultSignP256(v: &Vault, name: str, digest32: []u8, mut der_sig_out: []mut u8) -> !usize`, `ClientSignP256(c: &mut Client, name: str, digest32: []u8, mut der_sig_out: []mut u8, timeout_ms: u32) -> !usize uses /factotum:ctl, /clock:ro`, `ShamirSplit(secret: []u8, total: u8, threshold: u8, entropy: []u8, mut shares_out: []mut u8) -> !usize`, `VaultTransitRewrap(v: &Vault, name: str, new_nonce12: []u8, aad: []u8, old_token: []u8, mut new_token: []mut u8) -> !usize`, `HandleFrameScoped(v: &mut Vault, st: &mut ServerState, scope: &PolicyScope, now_ms: i64, req: []u8, mut resp: []mut u8) -> !usize`, `ClientDialUnix(sock_path: str, timeout_ms: u32) -> !Client uses /factotum:ctl, /clock:ro` |
| `std.task` | check KDT1 and KDJ1 frames; add up numbers in a fixed tree order | `Crc32c(data: []u8) -> u32` |
| `std.cell` | supervise Linux sealed ELF workers and pinned macOS/Windows workers over framed pipes; Linux shared memory helpers | `Spawn(cfg: CellConfig) -> CellHandle ! CellErr uses /fs:ro, /proc:exec`, `SpawnPinned(cfg: CellConfig, image: []u8) -> CellHandle ! CellErr uses /fs:ro, /proc:exec`, `VerifySeal`, `Probe`, `ShmCreate`, `ShmAttach` |
| `std.window` | thin cross-platform native window surface (static X11 wire-protocol runtime on Linux with zero CGo/`dlopen`, Win32 GDI on Windows; XRGB8888 top-down buffers) | `Open(title: str, width: usize, height: usize, visible: bool) -> Window ! WindowErr uses /window:rw`, `PackRgb(r: u8, g: u8, b: u8) -> u32` |
| `std.evdev` | pure zero-capability decoder for 24-byte little-endian Linux `input_event` mouse packets (64-bit `timeval`), shared by direct-display console input and replay tests (`kudac/standalone/runtime/pointer/pointer.kd`) | `MousePacket(m: &mut ConsoleMouse, packet: []u8, width: i32, height: i32, wheel: &mut i32) -> !bool` |

### Network

| Module | Use it to | One call |
|---|---|---|
| `std.http` | write an HTTP/1.1 server | `Bind(addr: str) -> !Listener uses /net:rw` |
| `std.https` | fetch a file over HTTPS | `Read(c: &mut Client, out: []mut u8) -> usize ! (HttpErr \| tls.TlsErr \| x509.CertErr \| x509.StoreErr \| Errno) uses /net:rw, /clock:ro` |
| `std.url` | take an `http`, `https` or `unix` address apart; percent-encoding | `Parse(raw: str) -> URL ! UrlErr` |
| `std.tls` | TLS 1.3 client and server (RFC 8446) with hybrid post-quantum `X25519MLKEM768` (`0x11EC`), RFC 7301 ALPN (`OfferAlpn`, `NegotiatedAlpn`), mutual TLS 1.3 (mTLS), and keyless Factotum P-256 signing hooks | `Connect`, `ConnectHybrid`, `ConnectMtls`, `ConnectHybridMtls`, `ConnectMtlsBegin`, `ConnectMtlsComplete`, `Accept`, `AcceptBegin`, `AcceptComplete`, `AcceptMtls`, `AcceptMtlsBegin`, `AcceptMtlsComplete`, `OfferAlpn`, `NegotiatedAlpn`, `PeerCommonName`, `PeerIssuerCommonName`, `PeerCertSha256`, `PeerCertNotAfter`, `IsMutualTls` |
| `std.x509` | read certificates, verify server and client chains, extract subject and issuer CN, generate self-signed and CA-issued P-256 v3 DER certs (local or keyless), and encode PEM | `Parse`, `Verify`, `VerifyClient`, `SubjectCN`, `IssuerCN`, `MakeSelfSignedP256`, `BuildLeafTbsP256`, `AssembleSignedCertP256`, `SignLeafCertP256`, `DerToPem` |
| `std.mesh` | post-quantum zero-trust UDP mesh (`X25519` + `ML-KEM-768` + `ML-DSA-65` + `ChaCha20-Poly1305`) with a 64-packet sliding `ReplayWindow`; see [the guide](#talk-to-another-node-over-udp) | `BuildHandshakeInit(local_id: &Identity, peer_pk: []u8, sender_id: u32, mut hs: &mut Handshake, mut out: []mut u8) -> !usize uses /rand:ro`, `RespondHandshake`, `CompleteHandshake`, `SealPacket`, `OpenPacket`, `CloseSession`, `WipeHandshake`, `UdpBind`, `UdpSendPacket`, `UdpRecvPacket` |
| `std.web` | WebSocket, server-sent events, signed sessions, page patches | `WsEncode(mut out: []mut u8, op: u8, data: []u8, mask: []u8) -> usize` |

Nobody outside this project has reviewed `std.tls` and `std.mesh`. `std.x509` does not ask whether a certificate was revoked. Automated verification covers the vendored `C2SP/wycheproof` corpus (`1,977 / 1,977` PASS) and the OpenSSL 3.0.13 differential oracle (`168 / 168` PASS; skips with exit `0` when `/usr/bin/openssl` is absent). `std.ec` does not expose an ECDH `Shared` API. See [`CRYPTO_VERIFICATION.md`](CRYPTO_VERIFICATION.md).

For mutual TLS with `std.tls`:

- `AcceptMtls` refuses a client that has no certificate, a certificate that does not lead to `client_roots`, or a certificate without its key. In TLS 1.3 the client is done first: its `ConnectMtls` returns without an error, and its next `Read` gives `TlsErr.Alert(code)`. That holds for a client that reads before it writes. If the client writes first and the server has already closed the socket, the `Write` can fail, and the next `Read` then gives `TlsErr.Unexpected`. A server that wants such a client to get the reason calls `net.shutdown(fd, 1)` after the refusal and reads until the end before it closes the socket. The code is 50 for no certificate, 48 for an unknown authority, 45 for a certificate outside its dates, 42 or 43 for another fault of the certificate, and 51 for the wrong key.
- Take the two steps from one pair: `AcceptBegin` with `AcceptComplete`, or `AcceptMtlsBegin` with `AcceptMtlsComplete`. A mix fails with `TlsErr.Unexpected`.
- After an error of a connect or an accept, the `Conn` is closed and names no peer, also if it held an open connection before.
- `PeerCommonName` is empty if no client was authenticated, and also if the certificate has no common name that can be read. `IsMutualTls` tells the two apart. Two certificates can have the same common name. `PeerCertSha256` is the digest of the whole certificate.
- `PeerIssuerCommonName` is the common name in the issuer field of the client's certificate. That is the authority that signed the client's certificate: an intermediate authority if the chain has one, and not the root above it. A certificate whose issuer name is longer than 256 bytes ends the handshake with `x509.CertErr.TooLong`.
- `x509.VerifyClient` fails with `CertErr.TooLong` if the name does not fit the buffer that you pass. `AcceptMtls` takes names of up to 256 bytes.
- `ConnectMtls` signs with ECDSA, P-256 and SHA-256 only. If the server does not take that, it fails with `TlsErr.Scheme` and does not send the certificate.

For RFC 7301 ALPN with `std.tls`:

- `OfferAlpn(c: &mut Conn, protocols: []u8) -> bool` configures a comma-separated list of protocol names (for example `b"h2,http/1.1"`). It accepts printable ASCII bytes without whitespace or control characters (`0x21..0x7e`), up to 32 bytes per entry and 64 bytes total. It returns `false` unless `c` is in `Phase.Idle`, `Phase.Closed`, or `Phase.Failed`.
- `NegotiatedAlpn(c: &Conn) -> []u8` returns the selected protocol name, or `b""` when none was negotiated.
- On the server, the first protocol in the server's offer that also appears in the client's list is selected. If both sides offer ALPN with no overlap, the server flushes fatal alert `120` (`no_application_protocol`) encrypted under handshake keys and fails with `TlsErr.Alert(120)`.
- `clearKeepAlpn` preserves the configured offer across server and mTLS handshake resets (`AcceptBegin`, `AcceptMtlsBegin`, `ServerStartHandshake`, and client mTLS starts), and client `Start`/`StartHybrid` preserve it too.

### Cryptography

| Module | Use it to | One call |
|---|---|---|
| `std.crypto` | SHA-256, HMAC, SHA-1, CRC-32C, SipHash, comparison in constant time | `Sha256Into(data: []u8, mut out: []mut u8) -> bool` |
| `std.sha512` | SHA-384 and SHA-512 | `Sha512Into(data: []u8, out: []mut u8) -> bool` |
| `std.aead` | encrypt with ChaCha20-Poly1305 | `Seal(key: []u8, nonce: []u8, aad: []u8, buf: []mut u8) -> bool` |
| `std.x25519` | agree on a key | `Shared(out: []mut u8, private: []u8, peer: []u8) -> bool` |
| `std.ec` | verify ECDSA signatures on P-256 and P-384, derive public keys, sign deterministically on P-256 (RFC 6979), and encode DER signatures | `Verify(c: Curve, key: []u8, hash: []u8, r: []u8, s: []u8) -> bool`, `PublicKey(c: Curve, priv: []u8, mut pub_out: []mut u8) -> bool`, `SignDeterministic(c: Curve, priv: []u8, hash: []u8, mut r_out: []mut u8, mut s_out: []mut u8) -> bool`, `EncodeDerSig(r: []u8, s: []u8, mut der_out: []mut u8) -> usize` |
| `std.rsa` | verify RSA signatures | `VerifyPss(modulus: []u8, exponent: []u8, digest: []u8, signature: []u8) -> bool` |
| `std.bigmod` | calculate modulo a public odd number of up to 4,096 bits | `Set(m: &mut Modulus, b: []u8) -> bool` |
| `std.pqc` | agree on a key with ML-KEM-768, alone or together with X25519; SHA3 and SHAKE | `MlKem768Encaps(ek: []u8, mut ct_out: []mut u8, mut ss_out: []mut u8) -> bool uses /rand:ro` |
| `std.mldsa` | sign with ML-DSA-65 and verify the signature | `MlDsa65Verify(pk: []u8, msg: []u8, ctx: []u8, sig: []u8) -> bool` |

- `std.bigmod` and `std.rsa` take a time that depends on their inputs. Use them with public values only. The same holds for `std.ec`, except for `SignDeterministic` and `PublicKey`.
- `SignDeterministic` and `PublicKey` work on P-256 only and refuse P-384. They have no branch, index, loop count or division that depends on the private key or on the nonce.
- `SignDeterministic` computes four candidates for the nonce of RFC 6979 each time and takes the first good one. It returns `false` if it refuses all four, which has a probability of about 2^-128.
- `SignDeterministic` and `PublicKey` write zeros over the stack that they used before they return, so no copy of the private key or of the nonce stays there. They need about 8.4 KB of stack. They do not clear your own copies of the key, the registers of the processor or the stacks of other threads: overwrite the array with the key yourself when you no longer need it.
- `Seal` encrypts `buf` in place and puts the tag into its last 16 bytes.
- Pass the same array of 25 `u64` as `st` and `st_ro` to `Sha3256Oneshot`. With two arrays the digest is wrong, and there is no message.
- `kuda check` and `kuda build` refuse a function with `@constant_time` if its machine code divides with a hardware instruction, or if a branch or an index depends on a secret (`KD4401`). No command measures the time. Do not rely on `std.pqc` or `std.mldsa` for secret keys. `std.mesh` uses both with secret keys, so this limit holds for it too.

### Graphics, sound and games

| Module | Use it to | One call |
|---|---|---|
| `std.color` | CIE 1931 2° colorimetry, color-space matrices, hero-wavelength spectral transport, Abbe-Cauchy dispersion, and ACES 2.0-style output transform with 3D LUT baking | `XyzToACEScg(xyz: [3]f64) -> [3]f64` |
| `std.gpu` | GPU buffer alignment/layout, fixed-capacity resource lease tracker, N-slot frame ring, cache headers, deterministic host simulator, and coarse KFG4 frame-graph packets | `Kfg4Encode(g: &Kfg4Graph, data: []u8, mut outWords: []mut u32) -> Kfg4EncodeResult` |
| `std.imageqa` | perceptual rendering QA: exact CIEDE2000, 11×11 Gaussian SSIM, high-pass contrast ratio, worst-tile localization, and luma percentile stats | `ComputeSSIM(refRgb: []f32, candRgb: []f32, width: usize, height: usize) -> f64` |
| `std.render` | shared-material OpenPBR + 4-hero spectral CPU/GPU path tracer, TLAS+BLAS instancing with motion blur, volumetric tracking, SSS, path guiding, A-Trous denoising, and multi-part OpenEXR 2.0+ export | `DefaultCgiConfig(width: usize, height: usize, spp: u32) -> CgiConfig` |
| `std.scene` | describe objects once and place them by reference | `Resolve(layers: []Layer, path: str) -> Result` |
| `std.stage` | layered non-destructive USD-style scene stage, `--set` override engine, rational frame clock, quaternion math, and time-sample tracks | `AttrFloat(v: f64, domain: ParamDomain) -> AttrValue` |
| `std.studio` | programmable studio look-dev session, A/B render QA comparison, JSON take persistence, and 6-tool JSON-RPC 2.0 MCP bridge | `StudioMcpHandle(sess: &mut StudioSession, reqJson: []u8, mut respBuf: []mut u8) -> i64 uses /fs:rw` |
| `std.usda` | zero-allocation OpenUSD ASCII (`#usda 1.0`) subset import and export for `std.stage` | `UsdaImportLayer(src: []u8, layerId: str, mut outMeta: &mut UsdaMeta, mut outLayer: &mut stage.StageLayer, mut buf: &mut UsdaLayerBuf, mut strBuf: []mut u8) -> void ! UsdaErr` |
| `std.selena` | compile shaders to WGSL and Metal; build and measure shapes | `CompileShader(source: str, material: str, result: &mut ShaderOutput) -> bool` |
| [`std.mtlx`](#export-a-textured-openpbr-material) | read constant OpenPBR parameters and write constant or textured MaterialX surfaces | `MtlxExportOpenPBRTextures(name, label, &surface, &maps, out)` |
| `std.scene3d` | write the data of 3D scenes and frames | `SceneEncodeFrameV2(mut state: []mut u8, packet: []u8, mut b: []mut u8) -> u32` |
| `std.textlayout` | shape text (incl. i18n/BiDi/Arabic), break lines, present paragraphs, draw glyphs, and read/author/subset/encode fonts (`.kdfont`, TTF, TTC, WOFF1, WOFF2, Brotli). Keep the original file for glyph calls. Use index zero for a standalone font or a zero-based collection index. | `ParseFont(data: []u8) -> FontParseResult`, `ParseFontFace(data: []u8, index: usize) -> FontParseResult`, `EncodeTTF(doc: &FontDoc, mut out: []mut u8) -> EncodeResult` |
| `std.media` | sound codecs, bit readers, PCM mixing and pixel helpers | `ReadBits(data: []u8, start_bit: usize, n: usize) -> u32` |
| `std.sci` | tensor indexes, signal processing, statistics, dual numbers, outward-rounded intervals (including certified `IvExp`, `IvLog`, `IvSin`, `IvCos`, `IvPowInt`, `IvPow`, `#713`), strided views, reverse-mode AD tape, and TurboQuant primitives (2/3/4-bit packing, FWHT, QJL sign dot, ADC LUT) | `Pack4bit(indices: []u8, mut dst: []mut u8) -> usize` |

In `--target=browser` builds, the compiler also bundles browser-specific modules from `stdlib/browser/` (`scene3d`, `water`, `openpbr`, `camera`, `scene`, `render`, and `rig` in `v0.26.0`, plus `pprof` on `main` post-`v0.26.0` in `#733`). `x.browser` exists only in `--target=browser` builds; `browser.Global()` gives such a program the objects of the page. `kuda api web` has an example.

---

## 3. Guides

### Export a textured OpenPBR material

Put the texture images next to the MaterialX file. Pass their relative names so a renderer can find the images after you move the folder.

```kuda
pkg materials

import (
    std.mtlx
    std.selena
)

func enamel(mut out: []mut u8) -> usize ! mtlx.MtlxErr {
    var surface = selena.DefaultOpenPBR()
    surface.coatWeight = 0.6
    surface.coatRoughness = 0.15
    let maps = mtlx.OpenPBRTextures.{
        baseColor: "enamel.png",
        specularRoughness: "rough.png",
        normal: "normal.png",
    }
    return mtlx.MtlxExportOpenPBRTextures("Enamel", "Blue enamel", &surface, &maps, out)
}
```

Write the first `n` bytes of `out` to a `.mtlx` file, where `n` is the returned length. The exporter writes XML only. It never opens the named files.

| Texture field | MaterialX 1.39 connection |
| --- | --- |
| `baseColor` | An sRGB color image drives `base_color`. |
| `metalness`, `specularRoughness` | Raw scalar images drive `base_metalness` and `specular_roughness`. |
| `normal` | A raw RGB image feeds a `normalmap` node, which supplies `geometry_normal`. |
| `occlusion`, `height` | Separate raw scalar nodes let the renderer choose how to apply occlusion and how far to displace the surface. |

Omit a filename to keep the matching value on `surface`. Use `MtlxExportOpenPBR` for a material you want to read back with `MtlxImportOpenPBR`. The importer accepts constant parameters and rejects texture graphs.

### Build a list, look up names and format a line

Give each collection a buffer. This program looks up two notes, keeps their order and formats `61,67`:

```kuda
pkg notes

import (
    std.collections as c
    std.text
)

func main() -> i32 {
    var slots: [4]c.MapSlot<str, i32>
    var presets: c.Map<str, i32>
    presets.Init(slots[..])
    if !presets.Put("C♯", 61) || !presets.Put("G", 67) {
        return 1
    }
    var storage: [8]i32
    var notes = c.NewList(storage[..])
    if !notes.Push(presets.Get("C♯") ?? -1) {
        return 2
    }
    if !notes.Push(presets.Get("G") ?? -1) {
        return 3
    }
    var bytes: [32]u8
    var line = text.NewStringBuilder(bytes[..])
    for i, note in notes.Items() {
        if i > 0 && !line.Append(",") {
            return 4
        }
        if !line.AppendI64(note as i64) {
            return 5
        }
    }
    if line.String() != "61,67" {
        return 6
    }
    return 0
}
```

**Maps and sets.**

- A key is an integer or a `str`. Another type needs an `impl` of `collections.TableKey` (`KD2802`). Keep the bytes of a text key unchanged while it is in the map.
- `Get` returns `?V`, so a stored zero differs from a missing key.
- `Put` and `Insert` return false when there is no room. A key that is there already can always be updated.
- A `Set<K>` uses slots of the type `SetSlot<K>`, which is `MapSlot<K, u8>`.
- An `OrderedMap` also needs a buffer of `usize`, at least as long as its slots. `At(i)` reads in the order of insertion. Past the end it returns a slot with `state == 0`.

**Lists.**

- `Push` and `Extend` return false and change nothing when the whole addition does not fit.
- `Pop`, `Remove` and `SwapRemove` return `?T`. `Remove` keeps the order; `SwapRemove` moves the last item into the gap.
- `Items()` is a view for reading and `MutItems()` one for writing.

**`StringBuilder`.**

- It appends text, bytes, code points and numbers. `AppendF64(value, precision)` rounds a tie to the even digit.
- An append that does not fit returns false and changes nothing.
- `Bytes()` and `String()` are views of the buffer. Stop using them before you call `Reset()`.

**Search in a slice.** `Contains(items, want)` works for each element type that `==` accepts. `Max(items)` returns the largest element as a `?T`, or `none` for an empty slice. It skips NaN.

`Ring`, `Deque`, `Slab`, `Heap`, `Vec` and `SmallVec` have methods in the same style. A `Vec` takes its arena as an argument: `v.Push(&mut arena, value)`.

An array length can name a constant of another module: `var values: [keyframes.MaxValue]u8`.

### Read JSON and other formats piece by piece

Each call of `Next` returns a view of the input. For JSON, an empty view marks the end:

```kuda
pkg example

import std.json

func main() -> i32 ! json.JsonErr {
    var it = json.NewArrIter(b"[42, 1.25]")?
    let id = json.ReadU64(it.Next()?)?
    let amount = json.ReadF64(it.Next()?)?
    if id != 42 || amount != 1.25 || it.Next()?.len != 0 {
        return 1
    }
    return 0
}
```

Read to the end of the document, because an error can come late. Keep the input unchanged while you use the views. A writer keeps its first error, so check only its last call.

| Module | Read | Write |
|---|---|---|
| [`std.json`](../stdlib/json.kd) | `NewObjIter` gives a key and a value at a time. `UnescapeString` decodes a text. | `F64Val` writes 17 significant digits. End with `JsonText`. |
| [`std.xml`](../stdlib/xml.kd) | `Next` until `XmlKind.EOF`. `NextAttr` until the name is empty. `UnescapeEntity` decodes references. | `XmlInit`, `ElemBegin`, `Attr`, `Text`, `EmptyElem`, `ElemEnd`; end with `XmlText`. |
| [`std.toml`](../stdlib/toml.kd) | `Next` until `TomlKind.Eof`. `Items` opens an array or an inline table. `ReadFloat` also reads `inf` and `nan`. | `TablePath` and `KeyPath` write dotted names. End with `TomlText`. |
| [`std.csv`](../stdlib/csv.kd) | `Next` returns a field with `row_end` and `eof`. A field with doubled quotes uses the buffer that you pass. | `NewWriter(out, csv.Comma, true)` ends lines with CRLF, `false` with LF. End with `Written`. |
| [`std.cbor`](../stdlib/cbor.kd) | `Next` and `Finish` for one item, or `Validate`. Forms that are not deterministic are refused. | Write the keys of a map in the order of their encoded bytes. `Written` checks it. |

| Format | Limits |
|---|---|
| JSON, CBOR | 64 levels |
| XML | 64 levels, 32 attributes for each element, UTF-8 only, no DTD. Line ends and white space in attributes are not normalized. |
| TOML | 32 levels, 32 parts in a dotted name, 128 parts of keys at the same time, 1,024 bytes for a float with `_` in it |
| CSV | the delimiter is a tab or a printable ASCII character except `"` |

### Turn a struct into JSON, XML or bytes

```kuda
@derive(Json, Xml, Wire)
struct Sample {
    @json("sensor")
    @xml(attr)
    id: u32be,
    reading: ?i16,
}
```

The compiler adds these functions:

```text
func (self: &Sample) ToJson(mut out: []mut u8) -> []u8 ! json.JsonWriteErr
func SampleFromJson(data: []u8) -> Sample ! json.JsonErr
func (self: &Sample) ToXml(tag: []u8, mut out: []mut u8) -> []u8 ! xml.XmlErr
func SampleFromXml(data: []u8, tag: []u8) -> Sample ! xml.XmlErr
func (self: &Sample) ToWire(mut out: []mut u8) -> []u8 ! wire.WireErr
func SampleFromWire(data: []u8) -> Sample ! wire.WireErr
```

For `id` 7 and `reading` -3 they write:

```text
{"sensor":7,"reading":-3}
<sample id="7"><reading><item>-3</item></reading></sample>
00 00 00 07  01  fd ff
```

Import `std.json`, `std.xml` or `std.wire` only to name an error type.

- **Errors.** A writer fails with `Short` when `out` is too small. A result that you ignore is refused (`KD3203`).
- **Views.** A `str` or `[]u8` field points into the input, so keep the input. A text with escapes is decoded into a static buffer of 64 KiB for each struct type; the next call of the same reader overwrites it.
- **Your own buffer.** `SampleFromJsonInto(data, scratch)` and `SampleFromXmlInto(data, tag, scratch)` decode into `scratch`. Use them in parallel branches (`KD3007`), for longer texts, and for values that you keep.
- **Nested structs** need the same `@derive` (`KD2605`).

| Format | Rules |
|---|---|
| JSON | Unknown, repeated and missing keys are refused. An optional can be `null` or missing. `@json("name")` renames a key, `@json(omitempty)` leaves out an empty value, `@json(skip)` leaves out the field. An enum is its number. |
| XML | Fields are elements in the order of the struct. `@xml(attr)` makes an attribute, `@xml("name")` renames, `@xml(skip)` leaves out. An array and an optional hold `item` elements. |
| Wire | Fields follow each other without padding, little-endian unless the type says `be`. A `bool` and the mark of an optional take one byte. An enum takes its declared width. A text starts with its length as an unsigned LEB128 number. `@wire(size = N, align = A)` checks the size. |

### Read a length, or pick the highest scores

`text.ScanU64(bytes, limit)` reads the digits at the start of `bytes`. `limit` is the largest value that it accepts.

- On success, `consumed` is the position after the digits. Check the byte there before you accept a frame.
- Without digits, or above the limit, `ok` is false and `consumed` is the position of the first byte that was refused.
- `ParseUint` and `ParseInt` read a whole field instead.

`sort.PartialSortBy(&order, items, count)` puts the first `count` items in order and leaves the others in any order. It returns false for a count above the length. Items that compare equal can come in any order.

```kuda
pkg example

import (
    std.sort
    std.text
)

func main() -> i32 {
    let field = text.ScanU64(b"0003\r\n", 6)
    if !field.ok || field.consumed != 4 {
        return 1
    }
    let order = sort.OrderU32.{ descending: true }
    var scores: [6]u32 = [11, 6, 7, 42, 37, 8]
    if !sort.PartialSortBy(&order, scores[0..6], field.val as usize) {
        return 2
    }
    if scores[0] != 42 || scores[1] != 37 || scores[2] != 11 {
        return 3
    }
    return 0
}
```

### Read a setting and write an ID

`std.env` gives a default for a variable that is not set or is not a number. `std.hex` and `std.uuid` write text into your buffer:

```kuda
pkg example

import (
    std.env
    std.hex
    std.uuid
)

func main() -> i32 ! (hex.HexErr | uuid.UuidErr | Errno) uses /env:ro, /rand:ro, /io/stdout:wo {
    println("port {}", env.Int("PORT", 8080))
    var digits: [8]u8
    let n = hex.Encode(b"KUDA", digits)?
    println("{}", digits[0..n].as_str())
    var id: [36]u8
    let size = uuid.Format(uuid.V4()?, id)?
    println("{}", id[0..size].as_str())
    return 0
}
```

Without `PORT`, this prints `port 8080`, then `4b554441` and a UUID that is new for each run.

### Split a line into a name and a value

`text.Cut(bytes, delim)` returns the bytes before the first delimiter and the bytes after it as a tuple, or `none` if there is no delimiter. Both parts are slices of the input, so nothing is copied.

```kuda
pkg example

import std.text

func main() -> i32 uses /io/stdout:wo {
    let (name, value) = text.Cut(b"path=/a=b", 61u8) ?? (b"", b"")
    println("{} is {}", name.as_str(), value.as_str())
    return 0
}
```

This prints `path is /a=b`. `examples/settings_script.kd` reads a whole file of such lines. `text.SplitNext` is for a list of words: it skips delimiters that follow each other and returns offsets.

### Check a frame as it arrives

`crypto.Crc32cBytes` computes CRC-32C (Castagnoli). For data in pieces, pass the previous result to `Crc32cUpdate`. `wire.Crc32Ieee` uses the other common polynomial.

```kuda
pkg example

import std.crypto

func main() -> i32 {
    let crc = crypto.Crc32cBytes(b"1234")
    if crypto.Crc32cUpdate(crc, b"56789") != 0xe3069283u32 {
        return 1
    }
    return 0
}
```

### Encode text and speak web protocols

**`std.text`.**

- `EncodeBase64`, `FormatU64` and similar calls write to the start of your buffer and return the part that they wrote, or `none`.
- `FromBase64`, `FromBase64Url`, `FromUrl` and `FromForm` fail with `CodecErr.Truncated`, `CodecErr.BadByte(offset)` or `CodecErr.Short`. Discard the output after an error.
- `FromBase64` needs the padding `=`, and `FromBase64Url` refuses it. `FromForm` reads `+` as a space, and `FromUrl` does not.
- `Put` and `Byte` return the next position, or `text.Bad()`. A chain of them needs one test at its end.

**`std.crypto`.**

- SHA-1 is there for the WebSocket handshake only. Use `HmacSha256` to authenticate data.
- `ConstTimeEq` looks at every byte of two inputs of the same length. The lengths are not secret. `ConstantTimeEq` is another name for it.
- `HmacSha256Hex` writes the HMAC as 64 hexadecimal digits.

**`std.web`.** Writers return the end of what they wrote, or `text.Bad()`.

| Calls | Rules |
|---|---|
| `Parse`, `ParseEOF`, `Unchunk` | `Parse` reads HTTP/1.1. `state` is 0 when it needs more bytes, 1 when it used `used` bytes, and -1 on an error. Pass `true` for the answer to a `HEAD` request. Call `ParseEOF` when the connection closes. `Unchunk` takes the bytes from `body` on. |
| `ReadFixedHead`, `ReadFixedBody` | They read one request from a connection in two steps, so you can check the headers first. See [the manual](../kudac/standalone/README.md#read-a-request-without-a-scheduler). |
| `Status`, `Security`, `Cookie`, `Body`, `Chunk` | They write the parts of a response into your buffer. |
| `WsEncode`, `WsDecode` | They work on whole frames. A client passes a new mask of four bytes from `os.random` for each frame. A server passes an empty mask and refuses frames without one. |
| `SseEncode`, `SseNext` | `SseNext` reads events from a buffer that grows. Keep the buffer and the output between calls. |
| `GsxmBegin`, `GsxmAppend`, `GsxmOpen`, `GsxmNext` | They write and read a batch of page patches. `GsxmNext` returns 0 at the end and -1 on an error. |
| `SignSession`, `SignCsrf` | They need a key of at least 32 bytes, an ID of 16 bytes and the end of the validity in Unix seconds. The token has 76 bytes. It is signed, not encrypted. |
| `OpenSession`, `VerifyCsrf` | They check the signature and the time. `VerifyCsrf` also checks the ID. |

### Limit the time for a whole HTTP request

`http.Receive` takes a timeout for each read. A client that sends one byte at a time can therefore hold a connection for long. Set one deadline for the request instead:

```kuda
import std.http

func Serve(fd: i32) -> void ! (http.RequestErr | http.ReceiveErr | Errno) uses /net:rw, /clock:ro {
    var buf: [16384]u8
    let deadline = http.After(2500)
    let request = http.ReceiveUntil(fd, buf[..], deadline)?
    deadline.Write(fd, b"HTTP/1.1 204 No Content\r\n\r\n")?
}
```

- The headers and the body share the 2.5 seconds. After that the call fails with `ReceiveErr.Timeout`.
- A request can have up to 16 KiB, as with `Receive`. `ReceiveLimit(fd, buf, timeoutMs, maxBytes)` takes a longer body, up to the size of your buffer, but has a time limit for each read only. Its request line and headers still have at most 16 KiB.
- `RemainingMillis()` is 0 when the time is up. It rounds a part of a millisecond up.
- Close the socket when `Write` fails, because the other side may have a part of the answer.

### Send a file over HTTP

`http.BeginFile` answers a request with a file, and `http.PumpFile` sends one part of it. The program can do other work between two parts:

```kuda
import std.http

func Send(socket: i32, file: i32, request: &http.Request) -> !void uses /net:rw, /fs:ro, /clock:ro {
    var t: http.FileTransfer
    var scratch: [16384]u8
    let size = fs.fsize(file)? as usize
    if !http.BeginFile(&mut t, request, size, b"audio/mpeg", b"") {
        fail 5
    }
    while !http.FileDone(&t) {
        let sent = http.PumpFile(&mut t, socket, file, scratch[..])
        if sent < 0 {
            fail 5
        }
        if sent == 0 {
            clock.sleep_ms(1)
        }
    }
}
```

- `BeginFile` returns false for another method than `GET` or `HEAD`, and for a header that it cannot write. `HEAD` gets the headers only.
- `PumpFile` returns the number of bytes that it sent. 0 means that the socket has no room at the moment. Below 0 the transfer has failed.
- Several transfers can share the `scratch` buffer.
- A request for one range of bytes gets status 206, or 416 when the range is outside the file. The whole file goes out for several ranges, for a range that cannot be read, and for a request with `If-Range`.
- You close the socket and the file.

If the program has nothing else to do, `http.SendFileStream(fd, 200, b"audio/mpeg", b"", path)` sends the whole file with one call, in parts of 8 KiB. It does not answer a request for a range.

`Response.EmbeddedHTML` sends an HTML page that a page of the same origin may show in a frame. Use `Send` for all other pages.

### Talk to another node over UDP

`std.mesh` gives two nodes an encrypted connection over UDP. Each node has an `Identity`, a pair of ML-DSA-65 keys, and knows the public key of the other one. This program plays both nodes, `a` and `b`:

```kuda
pkg main

import std.mesh

func main() -> !void uses /net/udp:rw, /net/tcp:stat, /rand:ro, /io/stdout:wo {
    var a: mesh.Identity
    var b: mesh.Identity
    guard mesh.GenerateIdentity(&mut a) && mesh.GenerateIdentity(&mut b) else {
        fail 5
    }
    let fa = mesh.UdpBind("127.0.0.1:0")?
    let fb = mesh.UdpBind("127.0.0.1:0")?
    var at: [64]u8
    let toB = format(at[..], "127.0.0.1:{net.local_port(fb)?}") ?? ""
    var from: [64]u8
    var wire: [8221]u8
    var first: [mesh.MESH_INIT_LEN]u8
    var answer: [mesh.MESH_RESP_LEN]u8
    // a names b and sends the first packet.
    var hs: mesh.Handshake
    let n1 = mesh.BuildHandshakeInit(&a, b.Pk[..], 1, &mut hs, first[..])?
    mesh.UdpSendPacket(fa, toB, first[0..n1])?
    // b answers a packet of a.
    var sb: mesh.Session
    let n2 = mesh.UdpRecvPacket(fb, wire[..], from[..], 1000)?
    let n3 = mesh.RespondHandshake(&b, a.Pk[..], wire[0..n2], 2, &mut sb, answer[..])?
    var len: usize
    while len < from.len && from[len] != 0 {
        len += 1
    }
    mesh.UdpSendPacket(fb, from[0..len].as_str(), answer[0..n3])?
    // a has its session, and sends first.
    var sa: mesh.Session
    let n4 = mesh.UdpRecvPacket(fa, wire[..], from[..], 1000)?
    mesh.CompleteHandshake(&mut hs, wire[0..n4], &mut sa)?
    let n5 = mesh.SealPacket(&mut sa, b"hello", wire[..])?
    mesh.UdpSendPacket(fa, toB, wire[0..n5])?
    var text: [mesh.MESH_MAX_PAYLOAD]u8
    let n6 = mesh.UdpRecvPacket(fb, wire[..], from[..], 1000)?
    let n7 = mesh.OpenPacket(&mut sb, wire[0..n6], text[..])?
    println("{text[0..n7].as_str()}, established: {sb.Established}")
    mesh.CloseSession(&mut sa)
    mesh.CloseSession(&mut sb)
}
```

It prints `hello, established: true`.

| Packet | What it carries | What its ML-DSA-65 signature covers |
|---|---|---|
| First, 4,562 bytes | number of the initiator, SHA-256 of the public key of the responder, X25519 key, ML-KEM-768 key | the role "initiator", the SHA-256 of both public keys, and the packet up to the signature |
| Answer, 4,438 bytes | both numbers, X25519 key, ML-KEM-768 ciphertext | the role "responder", the SHA-256 of both public keys, the whole first packet, and the answer up to the signature |

- **Keys.** Both sides derive one ChaCha20-Poly1305 key for each direction from the two shared secrets, both public keys and both packets. The library draws the secrets for each handshake and wipes them after it.
- **The initiator sends first.** The session of the responder is `Pending` until it opens a packet of the initiator, and `SealPacket` fails with 13 until then. Seal an empty payload if the initiator has nothing to say. Trust `PeerFp` only when `Established` is true.
- **Lost packets.** Send the same bytes again. A second call of `RespondHandshake` or `CompleteHandshake` for a session that is in use fails with 114 and changes nothing.
- **A peer that stays silent.** `CloseSession` and `WipeHandshake` wipe the state, and you can use the variable again.
- **Do not copy** a `Session` or a `Handshake`. Two copies would use the same packet numbers under the same key.
- **Not included.** Each first packet costs the responder one signature check, also a forged one, because there is no cookie. A recorded first packet that comes again gives a session that stays `Pending`. So use a `Session` of its own for each first packet that you answer.
- **Nobody outside this project has reviewed `std.mesh`.** It uses `std.pqc` and `std.mldsa` with secret keys, and no command measures their time.

### Compose a shared scene for rendering and physics

`std.scene` describes an object once and places it by reference. This program changes the finish of one placement and leaves its size and density alone:

```kuda
pkg pair

import std.scene

func main() {
    let hub = scene.Values.{ asset: "hub", diameterUm: 80000, densityKgM3: 7850.0 }
    let parts = [scene.Edit.{ path: "/Parts/Hub", values: hub, fields: scene.Asset | scene.Diameter | scene.Density }]
    let layout = [
        scene.Edit.{ path: "/Left", fields: scene.Reference, reference: "/Parts/Hub" },
        scene.Edit.{ path: "/Right", fields: scene.Reference | scene.Position, reference: "/Parts/Hub", values: scene.Values.{ positionUm: [100000i32, 0, 0] } },
    ]
    let paint = [scene.Edit.{ path: "/Right", fields: scene.Roughness, values: scene.Values.{ roughness: 0.32f32 } }]
    let layers = [
        scene.Layer.{ name: "library", edits: parts[..] },
        scene.Layer.{ name: "placement", edits: layout[..] },
        scene.Layer.{ name: "finish", edits: paint[..] },
    ]
    assert(scene.Validate(layers[..]).status == scene.Ok)
    let left = scene.Resolve(layers[..], "/Left")
    let before = scene.Resolve(layers[..2], "/Right")
    let right = scene.Resolve(layers[..], "/Right")
    assert(scene.SameGeometry(&left, &right))
    assert(scene.Changes(&before, &right) == scene.RenderChange)
    assert(scene.Source(&right, scene.Density).path == "/Parts/Hub")
    assert(scene.Source(&right, scene.Roughness).layer == "finish")
}
```

1. Give each layer its own name, and order the layers from weak to strong. A path starts with `/`. A layer edits a path once.
2. Set a bit in `fields` for each value that you want to write. A value with its bit set wins over a weaker layer, also when it is zero or false. Leave the bit out to inherit. `scene.Reference` with an empty target removes a reference.
3. Call `Validate` when the layers change, and check `status` before you use `values`. After an error, `problem.layer` and `problem.path` name the place, and `reference` a target that is missing or part of a circle.
4. Keep the result of `Resolve`, because each call reads all layers.
5. `Source` takes one bit and names the layer and the path that set the value. It is empty for a value that nobody set.

The layers hold views, so keep the arrays and texts while you use the results.

| Fields that changed | What `Changes` reports |
|---|---|
| `Asset`, `Diameter`, `Bore`, `Height`, `Grooves`, `Tolerance` | geometry, rendering and physics |
| `Position` | transform, rendering and physics |
| `Color`, `Metallic`, `Roughness`, `Visible` | rendering |
| `Density`, `Collision`, `Dynamic` | physics |

The layers follow ideas of OpenUSD. The module does not read USD files and does not simulate physics.

### Layer a pose over a shared mesh

An edit can carry weights. A name is made of identifiers with `:` between them. A weight is any finite `f32`; your program decides what it does to the mesh.

```kuda
pkg expression

import std.scene

func main() {
    let pose = [
        scene.Weight.{ name: "face:smile", value: 0.8f32 },
        scene.Weight.{ name: "face:blink", value: 0.7f32 },
    ]
    let open = [scene.Weight.{ name: "face:blink", value: 0.0f32 }]
    let cast = [
        scene.Edit.{ path: "/Actor", weights: pose[..] },
        scene.Edit.{ path: "/Shot/Actor", fields: scene.Reference, reference: "/Actor" },
    ]
    let take = [scene.Edit.{ path: "/Shot/Actor", weights: open[..] }]
    let layers = [
        scene.Layer.{ name: "cast", edits: cast[..] },
        scene.Layer.{ name: "take", edits: take[..] },
    ]
    let names = ["face:smile", "face:blink"]
    var channels: [2]scene.WeightResult
    let actor = scene.ResolveWeights(layers[..], "/Shot/Actor", names[..], channels[..])
    assert(actor.status == scene.Ok && channels[0].origin.layer == "cast")
    assert(channels[1].authored && channels[1].value == 0.0f32)
}
```

- `ResolveWeight` reads one weight. `ResolveWeights` also resolves the other fields. Use its output only when `status` is `scene.Ok`.
- A weight that nobody set has `authored == false`.
- A wrong name, a value that is not finite and a repeated name in one edit are errors. `problemWeight` names the weight.
- `WeightChanges` compares one weight, as `Changes` does for the other fields. `SameGeometry` ignores weights, so placements can share a mesh.

### Compile a shader with `std.selena`

Save this source as `glaze.sel`:

```selena
material Glaze {
    param absorption: vec3 = vec3(0.125, 0.5, 1.0)
    surface(geo) -> color {
        return volumeTransmittance(absorption, 0.5)
    }
}
```

```sh
kuda check glaze.sel
kuda build -o glaze glaze.sel
kuda selena --wgsl glaze.sel
```

`kuda build` creates the folder `glaze` with `render.wgsl`, `render.metal`, the default values in `defaults.bin`, and `plan.json` with the bindings and the layout. A compute stage adds `compute.wgsl` and `compute.metal`. `kuda selena` prints one stage; `--metal`, `--compute` and `--material Glaze` select it. The compiler writes source text. Your graphics API still has to compile it.

A program can also compile a shader in memory, without a capability: see [`examples/selena/compile/main.kd`](../examples/selena/compile/main.kd). `CompileShader` fills a `ShaderOutput`. After an error, all lengths are 0, and `line` and `message[0..messageBytes]` describe the problem.

| Buffer | Its length |
|---|---|
| `renderWGSL` | `renderBytes` |
| `renderMetal` | `metalBytes` |
| `computeWGSL` | `computeBytes` |
| `computeMetal` | `kernelBytes` |
| `plan` | `planBytes` |
| `defaults` | `defaultBytes` |

### Link shader passes with `std.selena`

A Selena graph connects compute, render and post-processing passes. This example has a compute shader that writes a draw command, a mesh and a post shader:

```sh
kuda check examples/selena/graph/scene.sel
kuda selena --plan examples/selena/graph/scene.sel
```

`--plan` prints a JSON schedule with the memory that the graph needs and the binding numbers. [Compile a Selena pass graph](SELENA_GRAPHS.md) explains the example.

A program can do the same in memory, without a capability:

1. Call `selena.GraphSources(source, shaders[..], &mut out)` with an array of `selena.GraphShader` and a `selena.GraphOutput`. It writes the name of each shader that the graph uses into `alias` and returns their number.
2. Fill in the `source` of each one.
3. Call `selena.CompileGraph(source, shaders[..count], &mut out)`, and read the plan from `out.plan[..out.planBytes]`. [`examples/selena/graph/main.kd`](../examples/selena/graph/main.kd) is a complete program.

### Run a graph in a WebGPU browser

```sh
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
```

Open `pulse.html` to see a compute pass animate ten bars and issue
an indirect draw. The file contains the player, shaders and graph.
Append `?feedback` to read the frame and instance counts asynchronously.
For a generated mesh, shadows, post-processing and interactive camera
controls, try the [live brooch](SELENA_GRAPHS.md#play-the-same-scene-in-a-browser-and-on-a-mac).

### Run a graph on Apple Silicon

```sh
kuda run examples/selena/metal -- --live
kuda run examples/selena/metal -- brooch.png --verify
```

Use `CompileNativeGraph` to keep the scheduled passes and Metal stages in
memory. Set the viewport on a `GraphFrame`, supply uploads with named
`GraphBinding` values and call `RenderGraph` with `/gpu:rw`. The compute
kernel writes the poses and draw arguments. Both shadow and material passes
read them on the GPU. A final post pass produces RGBA8 pixels. See
[running a graph on Metal](SELENA_GRAPHS.md#run-a-graph-on-metal) for a
complete Kuda program and the frame layout.

For live rendering, `OpenGraph` or `OpenWindowGraph` creates a persistent
session. `SubmitGraph` returns a ticket for later polling and collection.
After collecting all tickets, call `ResizeGraph` to change the viewport
while retaining the mesh, pipelines, fixed textures and simulation history.
See [persistent GPU resources](SELENA_GRAPHS.md#keep-gpu-resources-between-frames)
for input lifetimes, backpressure and window resizing.

### Build and measure a solid with `std.selena`

This program turns a section around the Z axis and computes the mass of a steel ring:

```kuda
pkg ring

import std.selena

func main() -> i32 uses /io/stdout:wo {
    // Bore radius 5 mm, outer radius 10 mm, height 20 mm.
    let profile = [
        selena.TurnPoint.{ radiusUm: 5000, zUm: 0 },
        selena.TurnPoint.{ radiusUm: 10000, zUm: 0 },
        selena.TurnPoint.{ radiusUm: 10000, zUm: 20000 },
        selena.TurnPoint.{ radiusUm: 5000, zUm: 20000 },
    ]
    var xyz: [900]f64
    var indices: [1800]u32
    var normals: [1800]f64
    let mesh = selena.TurnMesh(profile, 10, xyz[..], indices[..], normals[..])
    if mesh.status != 0 {
        return 1
    }
    let solid = selena.SolidProperties(xyz[..mesh.vertices * 3], indices[..mesh.triangles * 3])
    println("{solid.volumeMm3} mm3, {solid.volumeMm3 * 7850.0 / 1000000000.0} kg")
    return 0
}
```

- Sizes go in as whole micrometers. Positions come out in millimeters.
- `TurnPlan` and `LoftPlan` tell the number of vertices and triangles before you build. The mesh needs 3 `f64` for each vertex, and 3 indices and 3 normal values for each triangle.
- `LoftMesh` connects a stack of outlines instead of turning one.
- `SolidProperties` needs a closed mesh. It measures the triangles, not the ideal shape. The second argument of `TurnPlan`, in micrometers, sets how close they are.
- For a density in kg/m³, multiply the volume by the density and 10⁻⁹ for kg, and the six inertia values by the density and 10⁻¹⁵ for kg·m².

More pages about `std.selena`:

| Subject | Pages |
|---|---|
| Shapes | [curved patches](SELENA_PATCHES.md), [quad surfaces with creases](SELENA_LIMITS.md), [displacement](SELENA_MICROPOLYGONS.md), [procedural fields](SELENA_FRACTALS.md) |
| Materials | [physically based shading](SELENA_PBR.md), [anisotropic GGX](SELENA_GGX.md), [fibers](SELENA_FIBERS.md), [volumes](SELENA_VOLUME.md) |
| Ray tracing | [triangle hierarchies](SELENA_BVH.md), [rays in a compute shader](SELENA_RAYS.md), [ray origins and shading frames](SELENA_RAY_FRAMES.md), [sampling and multiple importance weights](SELENA_SAMPLING.md) |
| A whole picture | [a studio scene](SELENA_TRANSPORT.md), traced by a Kuda program in double precision and by a compute shader that improves the picture step by step |
| Files | [linear OpenEXR, and PNG with 8 or 16 bits](SELENA_FILM.md), [GLB with textures for a glTF viewer](SELENA_GLB.md) |

### Read a control at another sample rate

`std.keyframes` reads a curve at any time. This ramp goes from 0% to 100% in one second. Its points count time in steps of 1/48,000 second, and the sound has 44,100 samples per second:

```kuda
pkg example

import std.keyframes

func main() -> i32 {
    let points: [2]keyframes.Point = [
        keyframes.Point.{ Frame: 0, Value: 0 },
        keyframes.Point.{ Frame: 48000, Value: 100 },
    ]
    var cursor: usize
    if !keyframes.Valid(points) {
        return 1
    }
    let ratio = keyframes.SampleRatio(points, 22050, 44100, 100, &mut cursor)
    if ratio != 0.5 {
        return 2
    }
    return 0
}
```

- Check the points once with `Valid`. The frames must increase, and a value goes from 0 to 10,000.
- `Evaluate(points, clock, rate, divisor, &mut cursor)` reads at the time `clock / rate`, for points in another time base.
- Both calls divide the result by `divisor`. Before the first and after the last point they return the value of that point.
- The rate goes from 1 to 384,000 and the divisor from 1 to 10,000.
- Give each reader its own cursor. It can go forward and back.

To edit a curve:

- `Simplify(points, tolerance, scratch)` returns how many points at the start of `scratch` to keep. With tolerance 0 the curve stays exactly the same. The first and the last point always stay.
- `Overlay(base, pass, fallback, final, dst)` replaces the part of `base` under `pass`. It adds a point one frame before and after, so the rest of the curve does not change. An empty base counts as a line at `fallback`. Nothing is added after the frame `final`.
- `OverlayMany(base, points, starts, fallback, final, dst)` does so for several parts. `starts = [0, 3]` with five points means two parts: points 0 to 2, and points 3 and 4.

These three return `none` for wrong data or a buffer that is too short. Use a separate buffer for each argument.

The module also has the timing of an animation. This program moves a value from 0 to 200, starts after 100 ms and takes 400 ms:

```kuda
pkg example

import std.keyframes

func main() uses /io/stdout:wo {
    for step in 0..6 {
        let now = 100 * step
        let t = keyframes.CueProgress(now, 100, 400)
        println("{} ms: {:.1}", now, 200.0 * keyframes.EaseInOutCubic(t))
    }
}
```

```text
0 ms: 0.0
100 ms: 0.0
200 ms: 12.5
300 ms: 100.0
400 ms: 187.5
500 ms: 200.0
```

- `FrameToMs`, `MsToFrame`, `BeatToMs` and `MsToBeat` convert between frames, beats and milliseconds.
- `EaseInCubic`, `EaseOutCubic`, `EaseCubicBezier`, `EaseSteps` and `SpringDamped` are other ways to move.

### Wrap a phase or take the shortest turn

For a period of one turn, `sci.ModF64(1.75, 1.0)` is 0.75. To turn from 0.125 to 0.875, `sci.RemainderF64(0.875 - 0.125, 1.0)` is -0.25, a quarter turn back.

| Functions | Rounds the quotient |
|---|---|
| `ModF32`, `ModF64` | toward zero, so the result has the sign of the first argument |
| `RemainderF32`, `RemainderF64` | to the nearest integer, and a tie to the even one |

An infinite second argument returns the first one. A zero second argument, an infinite first one, or a NaN gives NaN. A zero result keeps the sign of the first argument.

### Outward-rounded intervals, strided views, and reverse-mode AD

[`stdlib/sci_interval.kd`](../stdlib/sci_interval.kd) extends `std.sci` with three zero-allocation numerical building blocks that do not mutate CPU rounding-mode state. The entire `std.sci` package (including intervals, strided views, `GradTape64`, `Dual64`, `DotF64`, `HypotF64`, and TurboQuant) also links into zero-import `--target=wasm32` modules (both whole `import std.sci` and selective imports):

- **Bit-exact rounding and EFT (`Eft64`)**: `NextUpF64`, `NextDownF64`, `NextUpF32`, `NextDownF32`, `TwoSum64`, and `TwoProd64`, plus directed-rounding operations `AddDownF64`/`AddUpF64`, `SubDownF64`/`SubUpF64`, `MulDownF64`/`MulUpF64`, `DivDownF64`/`DivUpF64`, `SqrtDownF64`/`SqrtUpF64`, and matching `F32` variants.
- **Intervals (`Interval64`, `Interval32`)**: `IvEmpty`, `IvEntire`, `IvPoint`, `IvRange`, `IvIsEmpty`, `IvContains`, `IvOverlaps`, `IvIsFinite`, `IvWidth`, `IvMid`, `IvRad`, `IvAdd`, `IvSub`, `IvNeg`, `IvAbs`, `IvMul`, `IvSqr`, `IvDiv`, `IvSqrt`, `IvHull`, and `IvIntersect`, with `Iv32*` equivalents for `f32`.
- **Strided views (`View2DF64`, `View2DF32`, `View3DF64`)**: `View2DMake`, `View2DMakeContig`, `View2DIndex`, `View2DGet`, `View2DSet`, `View2DTranspose`, `View2DSlice`, and `View2DMatMul` (plus `View2DF32*` and `View3DF64*` helpers). Bounds, shape, and overflow errors return `!T` with `SciErrBounds` (`1`), `SciErrOverflow` (`2`), or `SciErrShape` (`3`).
- **Reverse-mode AD tape (`GradTape64`, `TapeCap = 1024`)**: `TapeInit`, `TapeConst`, `TapeVar`, `TapeAdd`, `TapeSub`, `TapeMul`, `TapeDiv`, `TapeNeg`, `TapeSqrt`, `TapeSqr`, `TapeRelu`, `TapeDot`, and `TapeBackward`. Exceeding `TapeCap` or passing mismatched slices sets `tape.full = true` instead of panicking or allocating; `TapeBackward` clears `grad` and skips propagation when `tape.full` is set.
