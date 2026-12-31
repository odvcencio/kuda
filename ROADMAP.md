# Kuda roadmap

This page says what is planned for Kuda and which version shipped what. The [changelog](CHANGELOG.md) has the details of each version, and the [language specification](docs/SPEC.md) describes the language as it is.

## Proposed for `v0.24.0` — Native verifiers and reproducible grading

Someone receiving a Kuda verifier should be able to check which executable ran, which resources it can use and how to reproduce a disputed verdict. A proof checker and a grader for model outputs need the same three things.

1. **Check the build.** Carry the results of `@assert_fact`, `@realtime` and `@constant_time` through compilation and bind the per-function facts to the sealed executable. A recipient who pins the publisher's key should be able to reject a changed program, policy or facts file offline. Report skipped checks and unknown bounds explicitly.
2. **Check the proof.** Start with [a streaming LRAT checker](examples/lrat/README.md). Compare its verdicts with an independent checker on real solver output and invalid certificates. Publish binary size, peak resident memory, bytes per second and the live clause limits alongside the inputs. The initial Linux/amd64 executable target is under 200 kB.
3. **Reproduce the verdict.** Grade the same Lean declarations with one worker and with a preloaded pool. Require the same decisions, including rejections and resource limits. Replay a disputed submission in one worker and identify the first difference. Today a tape cannot follow a fork. Keep the replay build separate from the measured release build.

### Where the language goes next

| Direction | Evidence needed before a guarantee |
| --- | --- |
| Compiler and parser verification | Compare operations in static single assignment form (SSA) with emitted instructions, including traps. Record which functions use the optimizing compiler and where it falls back. |
| Interval arithmetic and analytic certificates | Make rounding part of each checked operation. Compare enclosures against exact reference values on amd64 and arm64, including subnormals and overflow. Keep reassociation and contraction out of strict calculations. |
| Constant-time code | Extend the native machine-code checks across calls and mutable memory. State the supported instructions and targets in the receipt. Refuse a requested guarantee when analysis is incomplete. |
| Inference and portable kernels | Start with `@fsm` for constrained decoding and a bounded cache. Compare one typed `@kernel` with a scalar reference on real NVIDIA, Apple and WebGPU devices before extending it to attention and quantization. |
| Training and simulation | Define strided views and `@grad` rules on the shared intermediate representation. Check gradients against independent examples. Separate replay of host inputs from numerical agreement on devices. |

## Planned: `v1.0.0`, held

`v1.0.0` is a promise of stability, so it is held on purpose until all three of these are true:

- Kuda has users outside the project.
- Applications written in Kuda run reliably in production on its platforms.
- The maintainer signs it off.

When that is so, `v1.0.0` will:

- freeze the language contract in [docs/SPEC.md](docs/SPEC.md),
- freeze the format of `kuda.lock`,
- ship signed releases for several platforms.

Until then, versions are `v0.x.y`, and a new one can change the language.

## Shipped

Each line names what that version added and the repository still has.

| Version | Main additions |
| --- | --- |
| `v0.24.0` | `docs/KUDA_STYLE_GUIDE.md` + offline `kuda style`, Go-style `kuda test ./...` & `KD7020`/`KD7021`, zero-arg `||` lambdas, `net.local_addr`/`fs.remove_all`/`os.arg`, signed `kuda verify` + guarded arithmetic, and browser/wasm32/`scan_package`/`CapGpuCtl` dogfood fixes |
| `v0.23.0` | Deep CGI `std.render` engine (`envmap`, `volume_transport`, `guiding`, `gpu_scene`, `pipeline`, OpenEXR 2.0+, Naga WGSL), `gpu.dispatch_spirv` stub + Vulkan override, `--target=wasm32` zero-import `std.text`/`std.json`, selective imports (with aliases, constant-only imports, local shadowing), and full `T ! E` / `void ! E` error-union lowering (`std.json.ReadU64`) |
| `v0.22.0` | Wave 2 FTLC + MIR overdrive (signed magic div, AVX2+FMA dot/SIMD, self-TCO, `gtsv3raw` cache, PGO-in-MIR), whole-codebase idiomatic Kuda pass (280 `.kd` files, `mir_loops.kd` refactor), flat `lw_match`, zero `kuda lint` overflows, `--strict` `KD7019`, hardened `IDIOMATIC_KUDA.md`, doubled `.bss` capacity tables (`image`/`library` 32 MiB, `tokens` 4M, `decls`/`funcs` 65k), early/bundle/per-package check caches |
| `v0.21.0` | FTLC MIR overdrive (`--time`/`--diff-opt`/`--facts`, `proc.cell_seccomp`, `proc.cell_overlay`), `mem.map_rw`/`mem.unmap`, 16 MiB bundled sources, first-class `/factotum` + Vault Shamir/Transit, RFC 8446 hybrid PQ mTLS 1.3 (`X25519MLKEM768`) + `std.mesh`, `--target=webgpu` Selena graphs, promoted `x.*` stdlib, RFC 9110 HTTP status texts |
| `v0.20.0` | Programs for Windows, iPhone and iPad, `--target=browser`, tuples, enums with data, function values and closures, number formats and `format`, `impl` blocks, post-quantum key exchange in `std.tls`, `kuda lock` and `kuda audit` |
| `v0.19.0` | Selena shaders in the compiler (`kuda selena`) with tools for ray tracing, `x.font` (now in `std.textlayout`) and `kuda font` with variable fonts and WOFF 2.0, `std.base64` and `std.url`, processes with pipes, Unix sockets |
| `v0.18.0` | Tasks and networking on macOS, `--io=uring`, `--mir`, compiled PTX kernels, `kuda get` without Git, JSON, XML, TOML, CSV and CBOR modules, `@derive` |
| `v0.17.0` | CPU profiles, `kuda cell-run`, a TLS 1.3 client, module versions by commit, `kuda idioms`, `verify` blocks |
| `v0.16.0` | The compiler written in Kuda as the only compiler; no Go, Makefiles or shell scripts in the repository |
| `v0.14.0` | `std.http`, and imports by module path |
| `v0.13.0` | `build.kd` and `scripts/*.kd`, merge by declaration, versioned and private modules |
| `v0.12.0` | Direct native code, `kuda api`, `kuda doc`, `proc.run` |
| `v0.11.0` | `i128` and `u128`, const generics, SIMD vectors, closures and tuples, error sets, `capability` types, `@realtime` |
| `v0.10.0` | Export by capital letter, multi-line strings, grouped declarations, `internal/` packages, TCP and file operations |
| `v0.9.0` | `std.text`, `std.json`, `std.path`, and the first editor and agent servers written in Kuda |
| `v0.8.0` | Today's syntax (`func`, `guard`, `??`, string interpolation), scripts that start with `#!` |
| `v0.7.0` | The compiler library `kudac`, written in Kuda, and `std.crypto`, `std.math3d`, `std.pqc` |
| `v0.6.0` | Traits, `linear` types, `T ! E`, units, `@no_panic`, `std.collections` |
| `v0.5.0` | `kuda lint`, and a grammar without ambiguities |
| `v0.4.0` | `@fsm`, `par`, atomics, `@budget`, file, clock and random operations |
| `v0.1.0`–`v0.3.0` | The language with its capabilities, and the first packages, targets and editor support |

Versions up to `v0.15.1` came with an earlier compiler, written in Go. Its source is at the Git tag `bootstrap-go-archive`.

## Principles

- **No hidden authority.** Every outside effect is a capability after `uses`.
- **Memory without a garbage collector or lifetime annotations.** Values, arenas with a scope, borrows that cannot escape, and `linear` handles.
- **Small programs and few tools.** No C compiler, no linker and no `node_modules`.
- **One language for every target.** Native code, WebAssembly, Go files and GPU kernels come from the same checked source.
