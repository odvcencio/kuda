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

`stdlib/stdlib.go` embeds 7 canonical `.kd` modules (`//go:embed *.kd`), exposed via `stdlib.Modules()`, `stdlib.Source(name)`, and `stdlib.FS()`. All **7 / 7** modules parse with `0` CST errors under `grammar/kuda.bin` and compile with `0` diagnostics:

| Import Path | Source Size | Contents |
|---|---:|---|
| `import std::core` | `1,350 B` | `9` core utility functions |
| `import std::decimal` | `1,063 B` | `15` exact `Dec128` / `COMP-3` financial helpers |
| `import std::plan9` | `1,495 B` | `3` Plan 9 capability schemas + `15` `Fid` / namespace helpers |
| `import std::scene3d` | `1,450 B` | `1` `/gpu` capability schema + `11` retained 3D helpers |
| `import std::sci` | `1,687 B` | `18` tensor, BLAS, FFT, PRNG & autodiff helpers |
| `import std::web` | `1,392 B` | `1` `/dom`/`/nav` capability schema + `9` SSR/signal/island helpers |
| `import std::wire` | `1,473 B` | `13` endian-exact `@wire` / `GSXM` / `CELLBIN` codec helpers |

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

# Generate structured API docs (doc comments, pub fn signatures, uses rows, @wire layouts, @derive, cap, verify):
kuda doc examples/workspace_demo --format=md
kuda doc examples/workspace_demo --format=json
```

See [`SPEC.md`](SPEC.md) for parametric generics monomorphization (`frontend/generics.go`), transparent `@derive(Eq, Wire, Debug, Json)` synthesis (`frontend/derive.go`), and Alef structured concurrency.
