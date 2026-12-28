# Migrating GoSX Browser & 3D Runtimes onto Kuda (`emit/wasm32`, `emit/js`, `emit/gopkg`)

GoSX (`m31labs.dev/gosx`) pioneered writing reactive full-stack web and 3D applications without an application-side JavaScript bundler. Internally, however, GoSX accumulated a **four-runtime split brain**:
1. Go SSR server (`617k` prod Go LOC)
2. Custom bytecode Island VM (`client/vm/`)
3. TinyGo / standard Go WASM runtime (`674.6 KiB – 1.79 MiB` `.wasm`) + `wasm_exec.js` (`16.7 KiB`)
4. **341,684 lines of TypeScript** (`239,678` non-test lines) + **`258 MiB` of `node_modules`** (`client/runtime/host/`, `client/runtime/wasm/`, `client/runtime/scene3d/`) manually mirroring GoSX's 24-byte `GSXM` (`0x4d585347`, `ABIVersion = 5`, `MailboxVersion = 1`) wire protocol. *(In `v0.12.0+`, Kuda's browser data attributes/headers use the `shimu` prefix and [`odvcencio/shimu`](https://github.com/odvcencio/shimu) supersedes legacy `GSXM` framing with KDB.)*

Kuda collapses those four browser/3D layers into **one `< 10 ms` single-source compilation** (`emit/wasm32` + `emit/js` + `emit/gopkg`) driven by Plan 9 capability mounts (`/nav`, `/dom`, `/gpu`).

---

## 1. Verified Before-vs-After Scorecard

| Subsystem / Metric | Current GoSX (`TS + TinyGo + Island VM`) | **Kuda (`emit/wasm32` + `emit/js` + `ftlc`)** | Improvement |
|---|---|---|---|
| **JS/TS Toolchain Disk (`node_modules`)** | **`258 MiB`** (`33 MiB` `client/runtime` + `225 MiB` root/bench) | **`0 B`** (pure-Go `kuda` binary, zero `tsc`/`esbuild`/`npm`) | **100% eliminated** |
| **Compile Latency (`host` / `island`)** | `1,786 – 2,693 ms` (`tsc`) / `2,713 – 7,304 ms` (`tinygo`) | **`7.8 – 8.9 ms`** (`kuda build --target=wasm32\|js`) | **`>200x – 800x` faster** |
| **Managed Navigation Loader** | `navigation-loader.js` `6,246 B` (`2,279 B` `.gz`) + `host-compat.js` (`13,151 B` / `3,803 B` `.gz`) | **`1,436 B` raw / `797 B` `.gz` / `687 B` `.br`** (`emit/js` DCE) | **`2.86x – 4.77x` smaller `.gz`** (beats `< 1.5 KB` / `< 800 B` budget) |
| **Reactive Island Runtime + Host Glue** | `gosx-runtime-core.wasm` + JS glue: **`731,196 B` raw / `303,484 B` `.gz`** (TinyGo min: `71,498 B` / `24,775 B` `.gz`) | `2,994 B` `.wasm` + `5,349 B` `.min.js` = **`8,343 B` raw / `3,800 B` `.gz`** | **`87.6x` smaller raw / `79.9x` smaller `.gz`** (`6.5x` smaller than min TinyGo) |
| **Island Event -> `GSXM` DOM Patch Throughput** | TinyGo `syscall/js`: `14,545 ops/s`; GoSX `patch-managed.js`: `831k – 962k patches/s` (`48 B/op` V8 churn) | **`731,656` full roundtrips/s**; **`3.60M – 3.82M` binary DOM patches/s** (`9.5 B/op`, `0` handle leaks) | **`50x – 681x` faster vs TinyGo**; **`4.2x` faster & `5.0x` lower GC vs `patch-managed.js`** |
| **`scene3d` 16K-Instance Frame (`BVH` + `16K` Bone Skinning + `11.3K` Radix Draw Sort)** | Idiomatic GoSX TS/JS (V8): **`12.13 ms` `p50` / `24.0 ms` `p99`**, **`6.9 MiB/frame` heap churn**, **`305` V8 GCs (`960 ms` pauses)** | **`wasm32+simd128`: `0.69 – 0.85 ms` `p50`** (`5,635 B` `.gz`, **`0` V8 GCs**)<br>**`gosx-native` (`ftlc -O3`): `0.75 – 0.81 ms` `p50`** (`0` allocs) | **`14.5x – 19.4x` faster frame time**, **100% V8 GC jitter eliminated**, **`0.00e+00` bit-exact parity** |

---

## 2. How Plan 9 Capabilities Replace `client/runtime/host/`

Instead of hand-maintaining TypeScript DOM bridges and `WebGPU` wrappers, GoSX browser hosts expose three typed Plan 9 synthetic trees mounted in the island's namespace:

```kuda
pkg gosx::caps;

cap NavTree at "/nav" {
    file "ctl"      : ctl str;      // prefetch, navigate, view-transition control
    file "events"   : ro []u8;      // binary click / popstate / form-submit stream
}

cap DomTree at "/dom" {
    file "patches"  : wo []u8;      // 24-byte GSXM (0x4d585347, v1, ABI 5) + PatchOp batch
    file "events"   : ro []u8;      // delegated listener event ring
}

cap GpuTree at "/gpu" {
    file "buf"      : wo []u8;      // zero-copy WebAssembly.Memory -> GPUQueue.writeBuffer
    file "submit"   : wo []u8;      // binary compute/render pass command stream
    file "ctl"      : ctl str;      // pipeline / bind-group lifecycle
}
```

### 2.1 Single-Source Wire Parity (`@wire(size=24)`)
GoSX's `MailboxHeader` (`client/runtime/wasm/mailbox.go`) is declared **once** in `.kd`:

```kuda
@wire(size=24, align=4)
@derive(Eq, Wire)
struct GsxmHeader {
    magic:        u32le = 0x4d58_5347, // "GSXM"
    version:      u16le = 1,           // MailboxVersion = 1
    opcode:       u16le,               // 1=Handshake, 2=Ping, 3=Patches
    request_id:   u32le,
    payload_size: u32le,
    status:       i32le = 0,
    flags:        u32le = 1,           // MailboxFlagResponse
}
```

From this single declaration:
1. **`emit/wasm32`** emits a freestanding `.wasm` binary (zero WASI, zero libc, zero `wasm_exec.js`) writing `GsxmHeader` + `PatchKind` (`0..11`: `SetText`, `SetAttr`, `RemoveAttr`, `CreateElement`, `CreateText`, `RemoveElement`, `ReplaceElement`, `Reorder`, `SetValue`, `SetHtml`, `SetDispatch`, `RemoveDispatch`) directly into a scoped linear-memory bump `arena`.
2. **`emit/js`** inspects the module's `uses` capability set, dead-code-eliminates every unreferenced capability verb, and generates the compact ES2022 `u32` `Fid` handle slab (`open`, `write`, `ctl`, `close`) using a single `TextDecoder` and zero-copy `device.queue.writeBuffer(gpuBuf, off, wasmMemory.buffer, ptr, len)`.
3. **`emit/gopkg`** emits the matching `CGO_ENABLED=0` Go `GsxmHeader` struct with compile-time `unsafe.Offsetof` proofs for the GoSX SSR server — eliminating `wasmManifestIdentity` drift permanently.

---

## 3. Step-by-Step Migration Playbook for GoSX Packages

| Legacy GoSX Layer | Replacement in Kuda (`odvcencio/kuda`) | Migration Command & Verification Gate |
|---|---|---|
| `client/runtime/host/navigation-loader.ts` + `host-compat.js` | `emit/js` (`@target(js)` `/nav` micro-loader) | `kuda build --target=js` -> verify `.gz <= 800 B`, hover prefetch dedup, `<form data-gosx-action>`, `startViewTransition` |
| `client/runtime/wasm/{abi,mailbox}.{go,ts}` + `patch.ts` | Shared `@wire` `GsxmHeader` + `emit/wasm32` + `emit/js` `/dom` slab | `kuda build --target=wasm32` + `--target=js` -> `0`-byte wire diff on `HANDSHAKE`, `PING`, and `PATCH` frames |
| `client/vm/` + TinyGo island compilation | Direct `.kd` island -> `emit/wasm32` (`< 4 KiB` `.wasm`) | Replace `tinygo build` + `wasm_exec.js` with direct `WebAssembly.instantiate(bytes, { p9 })` |
| `client/runtime/scene3d/*.ts` (`137.4k` LOC) | **`x.scene3d`** (`x/scene3d.kd`) + [`odvcencio/shimu`](https://github.com/odvcencio/shimu) (`scene3d/`) | Build once for freestanding **`wasm32+simd128`** (`kuda web-build --scene3d`), **`--target=bin`** (`ftlc -O3`), **`--target=native`**, and **`--target=gopkg`** |

> **Note (`v0.12.0`)**: The pre-`v0.12.0` Go mirror packages (`std/web`, `std/gfx3d`, `scene3d/`, `devserver/`) were retired from this repository in `v0.12.0` (`#140`). Full-stack web/HTTP/WS/SSE, `.kdm` serving, **KDB (Kuda DOM Binary)**, and application-layer Scene3D live in [`https://github.com/odvcencio/shimu`](https://github.com/odvcencio/shimu) built over Kuda's embedded `x.web` and `x.scene3d` modules. DeltaDB lives in [`https://github.com/odvcencio/deltadb`](https://github.com/odvcencio/deltadb). See [`WEB_AND_GFX3D.md`](WEB_AND_GFX3D.md).
