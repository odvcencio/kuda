# Multi-File Packages (`kuda.toml`), Content-Addressed Cache & Embedded `stdlib/`

Kuda (`δ&`) supports multi-file projects, local path dependencies, embedded standard-library modules, and deterministic content-addressed caching via `pkg/` and `stdlib/` — with **zero external Go dependencies** and **zero imports of the 206-grammar `gotreesitter/grammars` catalog**.

---

## 1. Project Layout & `kuda.toml` Manifest (`pkg/manifest.go`)

```text
my_service/
├── kuda.toml
├── .gitignore          # ignores .kuda/
├── src/
│   ├── main.kd
│   └── math.kd
└── .kuda/
    └── cache/          # content-addressed GOB IR cache
```

```toml
[package]
name = "workspace_demo"
version = "0.1.0"
edition = "2026"

[dependencies]
# helper = { path = "../helper" }

[capabilities]
# Default Plan 9 namespace allowlist enforced with KD4202
allow = ["/fs/workspace:ro", "/clock:ro"]

[targets]
enabled = ["c23", "gopkg", "wasm32", "js"]
```

- **Capability Allowlist Enforcement (`KD4202`)**: When `EnforceCapabilities` is enabled, `pkg.ValidateCapabilities` verifies every function's `uses` row is subsumed by `[capabilities]` in `kuda.toml`.
- **Import Resolution & Cycle Detection (`pkg/resolver.go`)**: `LoadProject`, `CompilePackage`, and `CompileProject` discover `src/*.kd`, resolve embedded `import std::*` modules, local path dependencies, and subpackages, run **3-color DFS cycle detection (`KD5001`)**, and merge exported symbols cleanly into one checked `ir.Module`.
- **Content-Addressed Build Cache (`pkg/cache.go`)**: `.kuda/cache/` keys lossless `encoding/gob`-serialized `ir.Module` artifacts by the SHA-256 of `(sorted source hashes, manifest hash, target, compiler version)`. On `TestMultiFileProjectStdlibDepsCacheAndC23Run`, warm rebuilds drop from **`45.05 ms` -> `8.89 ms` (`5.07x` speedup)**, and any 1-byte source edit invalidates cleanly.

---

## 2. Embedded `.kd` Standard Library (`stdlib/`)

`stdlib/stdlib.go` embeds **8** canonical `.kd` modules (`//go:embed *.kd`), exposed via `stdlib.Modules()`, `stdlib.Source(name)`, and `stdlib.FS()`. All **8 / 8** modules parse with `0` CST errors under `grammar/kuda.bin` and compile with `0` diagnostics (`check/engine.go` loads `stdlib.Modules()` dynamically):

| Import Path | Source Size | Contents |
|---|---:|---|
| `import std::core` | `4,025 B` | `20` core funcs (`sat_add_i64`, `sat_sub_i64`, `fnv1a_64`, `bsearch_i64`, `sort_i64`, `popcount_u64`, `next_pow2_u64`, ASCII helpers) |
| `import std::decimal` | `1,767 B` | `19` exact `Dec128` / `COMP-3` financial helpers (incl. overflow-safe `fee_bps_i64`, `discount_bps_i64`, `clamp_scaled`, `split_even`) |
| `import std::plan9` | `1,495 B` | `3` Plan 9 capability schemas + `15` `Fid` / namespace helpers |
| `import std::scene3d` | `1,450 B` | `1` `/gpu` capability schema + `11` retained 3D helpers |
| `import std::sci` | `2,763 B` | `24` tensor, BLAS, FFT, PRNG, autodiff, and vector helpers (incl. `lerp_f64`, `smoothstep_f64`, `dot_f64`, `sum_f64`, `mean_f64`, `l2_sq_f64`) |
| `import std::turboquant` | `4,976 B` | `11` optimal quantization funcs (`fwht_inplace_f32`, `l2_norm_sq_f32`, `pack`/`unpack_{2,3,4}bit`, `qjl_sign_dot_u64`, `adc_score_lut_4bit`; `4,544 B` ELF `zero_alloc=true`, see [`EOS_AND_TURBOQUANT.md`](EOS_AND_TURBOQUANT.md)) |
| `import std::web` | `1,392 B` | `1` `/dom`/`/nav` capability schema + `9` SSR/signal/island helpers |
| `import std::wire` | `2,813 B` | `17` endian-exact `@wire` / `GSXM` / `CELLBIN` codec helpers (incl. IEEE `crc32_ieee`, `uvarint_{len,encode,decode}`) |

Live compiled verification (`stdlib/stdlib_exec_test.go`, `pkg.CompileProject` -> `emit/c23` -> `ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts`): `crc32_ieee("123456789") = 0xcbf43926` (exact Go `hash/crc32.ChecksumIEEE`), `fnv1a_64("123456789") = 0x06d5573923c6cdfc` (exact Go `fnv.New64a()`), `sort_i64` + `bsearch_i64`, `uvarint` round-trip (`0`..`u64::MAX`), `fee_bps_i64` (`1e16` zero overflow), `dot_f64`/`mean_f64`/`smoothstep_f64` — **`zero_alloc=true` (`allocates: null`), `elf=4,736 B`**.

See `examples/kdgrep/` (`kuda.toml` + `src/main.kd`) for a complete dogfood CLI tool built over `std::core`, `os::argc`/`argv`, `fs::exists`/`read_file` inside a lexical `arena`, `str::from_bytes`/`split_line`/`contains`, and multi-arg `println("{}:{}: {}", ...)`.

---

## 3. Scaffolding, Health Diagnostics & API Docs (`cmd/kuda`)

`kuda build`, `kuda run`, `kuda check`, and `kuda test` accept either a single `.kd` file **or** a directory containing `kuda.toml` (or the path to `kuda.toml` itself):

```sh
# Scaffold a new multi-file project (cli | cell | web | sci | scene3d):
kuda new my_app --template=cell
kuda init --template=cli

# Build, run, check, and test multi-file projects transparently:
kuda check examples/workspace_demo
kuda run examples/workspace_demo

# Probe live host toolchain health (go, ftlc, cells, Vulkan, glslangValidator, spirv-val, naga, node, hypha, stdlib):
kuda doctor --json

# Generate structured API docs (doc comments, exported func signatures, uses rows, @wire layouts, @derive, cap, verify):
kuda doc examples/workspace_demo --format=md
kuda doc examples/workspace_demo --format=json
```

See [`SPEC.md`](SPEC.md) for parametric generics monomorphization (`frontend/generics.go`), transparent `@derive(Eq, Wire, Debug, Json)` synthesis (`frontend/derive.go`), and Alef structured concurrency.
