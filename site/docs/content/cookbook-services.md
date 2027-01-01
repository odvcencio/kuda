# Cookbook: zero-dependency verifiable services

[[toc]]

This cookbook walks through building a small, auditable HTTP/JSON service core using only Kuda's bundled standard library (`std.http`, `std.web`, `std.json`, and `std.text`), hardened with `@constant_time`, least-privilege capabilities, `--seal`, and `--facts`. It is grounded directly in [`examples/sealed_service/`](https://github.com/odvcencio/kuda/tree/main/examples/sealed_service).

At the end, we map clearly where Kuda stops and where [Shimu](https://github.com/odvcencio/shimu) steps in for web framework utilities.

## 1. Lock down the capability allowlist (`kuda.toml`)

Start with a minimal manifest that grants only what the service core actually needs — no `/net:rw` or `/fs:rw` until you bind a socket or read files:

```toml
[package]
name = "sealed_service"
version = "0.1.0"
edition = "2026"

[targets]
enabled = ["bin", "native"]

[capabilities]
allow = ["/clock:ro", "/io/stdout:wo"]
```

Because `KD4202` enforces `[capabilities] allow` transitively across every module you import, any accidental filesystem or network call fails the build immediately.

## 2. Declare constants, error enum, and `@constant_time` tag check

Group fixed protocol sizes in `const (...)`, model failures as a named enum, and protect secret comparisons with `@constant_time` so the compiler verifies there are no secret-dependent branches, table lookups, mutable-memory aliases, or variable-latency divisions:

```kuda no_check
// Snippet from examples/sealed_service/main.kd
const (
    SessionTtlSec: i64 = 3600
    SessionIdLen: usize = 16
    TokenLen: usize = 76
    ResponseCap: usize = 256
    TagLen: usize = 16
)

enum ServiceErr {
    BadRequest,
    Unauthorized,
    EncodeFailed,
}

@constant_time
func TagsEqual(a: [TagLen]u8, b: [TagLen]u8) -> bool {
    var diff: u8
    for i in 0..TagLen {
        diff |= a[i] ^ b[i]
    }
    return diff == 0
}
```

## 3. Issue and verify signed sessions (`std.web`)

[`std.web`](/api/std.web) encodes and validates HMAC-authenticated, expiration-checked session tokens directly into caller-owned buffers (`TokenLen == 76` bytes for a 16-byte session ID):

```kuda no_check
// Snippet from examples/sealed_service/main.kd
func IssueSessionToken(key: []u8, session_id: []u8, now: i64, mut out: []mut u8) -> usize ! ServiceErr {
    guard session_id.len == SessionIdLen && out.len >= TokenLen else {
        fail ServiceErr.BadRequest
    }
    let n = web.SignSession(key, session_id, now + SessionTtlSec, out)
    guard n == TokenLen else {
        fail ServiceErr.EncodeFailed
    }
    return n
}

func VerifySessionToken(key: []u8, token: []u8, now: i64, mut out_id: []mut u8) -> bool {
    guard token.len == TokenLen && out_id.len >= SessionIdLen else {
        return false
    }
    return web.OpenSession(key, token, now, out_id)
}
```

In production, load `key` from a secret source (never hardcode a sample key) and generate each `session_id` from cryptographic randomness.

## 4. Encode JSON and handle HTTP requests in-process

Keeping request decoding and JSON encoding pure (no socket handle needed) makes every route unit-testable in milliseconds using `http.Decode` and `json.JsonInit`:

```kuda no_check
// Snippet from examples/sealed_service/main.kd
func EncodeStatusJSON(ok: bool, session_id: []u8, mut out: []mut u8) -> []u8 ! ServiceErr {
    var j = json.JsonInit(out.len)
    json.ObjBegin(&mut j, out)
    json.Key(&mut j, out, b"ok")
    json.BoolVal(&mut j, out, ok)
    json.Key(&mut j, out, b"session")
    json.StrVal(&mut j, out, session_id)
    json.ObjEnd(&mut j, out)
    match json.JsonText(&j, out) {
        Result.Ok(v) => {
            return v
        },
        _ => {
            fail ServiceErr.EncodeFailed
        },
    }
}

func HandleRawRequest(key: []u8, raw_req: []u8, now: i64, mut out: []mut u8) -> []u8 ! ServiceErr {
    var req: http.Request
    match http.Decode(0, raw_req) {
        Result.Ok(r) => {
            req = r
        },
        _ => {
            fail ServiceErr.BadRequest
        },
    }
    guard req.Is(.Get, b"/api/session") else {
        fail ServiceErr.BadRequest
    }
    let cookie = req.Cookie(b"kuda_session") ?? b""
    var id: [SessionIdLen]u8
    guard VerifySessionToken(key, cookie, now, id[..]) else {
        fail ServiceErr.Unauthorized
    }
    return EncodeStatusJSON(true, id[..], out)
}
```

When you are ready to accept live TCP connections, bind with `http.Bind("127.0.0.1:8080")`, add `/net:rw` to `main` and `kuda.toml`, and call `res.JSON(200, b"", body)` — or serve TLS 1.3 directly with [`std.tls`](/api/std.tls) (client & server, mTLS, ALPN, PQ `X25519MLKEM768`).

## 5. Run a complete standalone session + JSON program

You can test the exact `std.web` + `std.json` round-trip in one self-contained file (or open [Playground preset `signed-session`](/playground?preset=signed-session)):

```kuda
pkg main

import (
    std.json
    std.web
)

const (
    SessionTtlSec: i64 = 3600
    IdLen: usize = 16
)

func main() -> i32 uses /clock:ro, /io/stdout:wo {
    let key: [32]u8 = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32]
    let session_id: []u8 = b"user-session-001"
    let now: i64 = clock.wall_ns() / 1_000_000_000
    var token: [76]u8
    let token_len = web.SignSession(key[..], session_id[..], now + SessionTtlSec, token[..])
    guard token_len == 76 else {
        return 1
    }
    var recovered: [16]u8
    let ok = web.OpenSession(key[..], token[0..token_len], now, recovered[..])
    guard ok else {
        return 2
    }
    var buf: [256]u8
    var j = json.JsonInit(buf.len)
    json.ObjBegin(&mut j, buf[..])
    json.Key(&mut j, buf[..], b"ok")
    json.BoolVal(&mut j, buf[..], ok)
    json.Key(&mut j, buf[..], b"id")
    json.StrVal(&mut j, buf[..], recovered[0..IdLen])
    json.ObjEnd(&mut j, buf[..])
    let out = json.JsonText(&j, buf[..]) ?? b"{}"
    println("token_len={} json={}", token_len, out)
    return 0
}
```

```text
token_len=76 json={"ok":true,"id":"user-session-001"}
```

## 6. Test, lint, seal, and verify receipts

Run the package tests and self-test from the repository root:

```sh
kuda test examples/sealed_service
kuda run examples/sealed_service
kuda lint --strict examples/sealed_service
```

Then build a sealed Linux binary with a measured `.facts.json` sidecar and (optionally) an ML-DSA-65 signing key:

```sh
kuda build --seal --facts -o /tmp/sealed_service examples/sealed_service
kuda facts --fn TagsEqual examples/sealed_service
kuda verify-receipt --require-facts --require-ct /tmp/sealed_service
```

Pass `--sign-key="$SIGNING_KEY"` at build time and `--require-signed --pubkey "$TRUSTED_PUBKEY"` to `verify-receipt` in production deployment pipelines. See [Cells, sealing, and sandboxing](/docs/cells-and-sealing) and [Profiling, cost facts, and replay](/docs/profiling-and-replay) for full flag details.

## Where Shimu steps in

Stop at `std.http` + `std.web` + `std.json` when you want a minimal, static, audited API binary with zero external dependencies. Layer [Shimu](https://github.com/odvcencio/shimu) on top when you need web framework utilities:

- File-based routing (`app/`), chunked SSR, static `ETag`/precompressed serving, graceful drain
- `shimu split` compiling single-file reactive `.kdm` (`@query`, `@derive`, `@action`, `@live`, `@optimistic`) into 7 capability-gated artifacts with SMT-proved escape/leak/binding guards
- CSRF/OAuth/session flows, KDB v1 live binary patches + `optimistic.js`, HTTP/2/ALPN/PQ mesh hub
- Reactive DAG + DeltaDB CMS / PGWire group-commit
- `shimu verify --app`, `shimu plan`, `shimu release` (receipts + CycloneDX SBOM), `shimu replay`
- SEO/feeds, assetpipe, imagepipe, content, ratelimit, highlight, apiref, telemetry, WebMCP, and UI components

See [Web servers and pages](/docs/web-and-kdm) and [Kuda Markup (`.kdm`)](/docs/kuda-markup) for the full comparison.
