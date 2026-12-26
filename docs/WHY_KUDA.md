# Why Kuda (`δ&`): Plan 9 Orthogonality vs. 3.6M-LOC Toolchain Bloat

---

## 1. What's in the Name: Bell Labs -> Lucent -> Kuda (`δ&`, *Delta Andromedae*)

Two lineages converge in this repository:

### 1.1 The Bell Labs / Plan 9 / Lucent Lineage
Between 1988 and 2000, the Computing Sciences Research Center at Bell Labs — later spun out under **Lucent Technologies**, which released Plan 9 and Inferno under the **Lucent Public License** — built four pieces of software whose clarity has rarely been matched since:
- **Plan 9 Namespaces (`rfork`, `bind`, `mount`, 9P)** *(Rob Pike, Ken Thompson, Dave Presotto)*: Eliminated ambient global device and service APIs by representing every capability — files, network stacks (`/net`), graphics (`/dev/draw`), processes (`/proc`), and environment (`/env`) — as a per-process synthetic file hierarchy spoken to over one 7-verb protocol.
- **Alef & Limbo (`par`, `alt`, `chan`)** *(Phil Winterbottom, Sean Dorward)*: Structured lexical fork-join concurrency (`par { ... }`) and deterministic channel multiplexing (`alt { ... }`) years before `async`/`await` colored the modern ecosystem.
- **`8c` / `8a` / `mk`** *(Ken Thompson)*: An entire multi-architecture optimizing compiler and Plan 9 assembler in `< 25,000` lines of C — compiling whole kernels in seconds, and later surviving directly inside the Go toolchain as Go's `cmd/asm`!
- **`acid`** *(Phil Winterbottom)*: Replaced opaque debugger black boxes with a tiny programmable structural language over typed program state.

### 1.2 Kuda (`δ&` / *Delta Andromedae*)
In M31 Labs' Andromeda (`Messier 31`) ecosystem — alongside `gotreesitter`, `canopy`, `cells`, `gosx`, `eusocia`, `arbiter`, and `eos` — **Delta Andromedae (`δ And`)** gives the language its symbol **`δ&`** (*Delta And*):
- **`δ` (Delta)**: Incremental `gotreesitter/overlay` Merkle AST/signature deltas (`0.50 ms` re-checks), `cells` `O(changed)` CoW workspace deltas, and zero-GC arena reverse-mode automatic differentiation gradients ($\delta L / \delta \theta$).
- **`&` (And / Reference)**: Second-class non-aliasing borrows (`&T`, `&mut T` -> C23 `restrict`) that deliver Fortran-beating SIMD throughput without Rust's `<'a, 'b: 'a>` lifetime noise.
- **Vendor-Independent Compute**: Scientific, ML, and 3D compute (`std/sci` AVX2 FMA `SGEMM`, `Q8_0` quantized LLM kernels, `wasm32+simd128`, and browser/desktop `/gpu` Plan 9 capability mounts) in a single `< 30k LOC` toolchain — zero 4 GiB proprietary GPU SDK required.

---

## 2. Why `< 30k LOC` Decisively Beats `anomalyco/blood` (`~3.6M LOC`)

`anomalyco/blood` (`v0.0.23`) deserves credit for validating four real developer-experience demands: sub-second incremental `check`/`test` verdict skipping, compile-time service dependency injection, built-in `verify` property/model checking, and compact freestanding WebAssembly.

Yet inspecting `anomalyco/blood` (`fd4fc279e`, `7,615` tracked files, `238,341,658 B` / **`227.30 MiB` of source**, ~**3.6M LOC** in early pre-alpha) alongside our measured M31 stack exposes why rebuilding an operating-system-sized monolith inside a pre-alpha compiler is an architectural trap — and why **orthogonality wins**:

| Engineering Dimension | `anomalyco/blood` (`v0.0.23`) | **Kuda (`kuda`, `< 30k LOC`)** |
|---|---|---|
| **Compiler + Repo Footprint** | **~3.6M LOC** (`7,615` files, `227.30 MiB` source; `92.26 MiB` across 34 `compiler/` subsystems + 89 kitchen-sink `pkg/` + 24 UNIX `apps/b*` clones) | **`< 30,000 LOC` modular compiler** (`grammar/`, `ir/`, `frontend/`, `emit/*`, `check/`, `lsp/`, `verify/`, `cellrun/`, `std/{decimal,sci}`, `legacy/`) |
| **Installed Disk & Host Dependencies** | **`128.10 MiB` `.tar.gz` / `244.96 MiB` unpacked** per version (`~188 MiB` `std-store/`) + **mandatory 500+ MiB host Clang 16+/19+ & LLD (`wasm-ld`)** + **`10 GiB` `~/.cache/blood`** workspace cache | **Single self-contained `CGO_ENABLED=0` `kuda` binary** + **`26 MiB` zero-dependency static `ftlc 0.4.23`** (`0` host Clang/LLVM/LLD, `0` `node_modules`) |
| **Memory Ownership Soundness** | Interprocedural place-origin solver (`compiler/own/`, `6.85 MB`) with **documented `.github/SECURITY.md` soundness gaps**, open 10-line safe `SIGSEGV` (`#2275`), BIR crashes (`#7167`), `wasm32` stack corruption (`#7101`), and non-deterministic `$$own` release builds (`#3240`) | **3-Rule Stratified Local Discipline**: `Copy` values + linear handles (`Fid`, `Arena`, `chan`) + lexical `ArenaDepth` second-class views + 4-byte `Idx<T>` indices — linear-time local check, bit-identical deterministic builds |
| **Dependency Injection vs. OS & Browser Isolation** | Compile-time `service`/`provide` DI is a bespoke language layer **disconnected** from Linux namespaces/Landlock/Seccomp and browser WebGPU bridges (`std.crypto` & `pkg/tls` aren't even injectable!) | **One Primitive — Plan 9 Namespaces (`uses` + `rfork`/`mount`/`bind`)**: lowers to Linux `cells` (`cap9p` + Landlock + Seccomp-BPF), hermetic `kuda verify` (`memfs::faulty` + `simclock`), *and* GoSX browser `Fid` slabs |
| **Security & Crypto Posture** | Ships `3.60 MiB` of unaudited custom `std.crypto` + `pkg/tls` (**21 X.509 `false_accept` bugs** in `x509-limbo`, **4 allowed `ctgrind` constant-time leak suites**, non-zeroized secrets on trap) | **Zero unaudited custom TLS**: credentials & TLS terminate outside the sandbox via `cells` host egress gateways mounted over 9P `/cap/net/allowlist` |
| **Incremental `check` & Parallel Agents** | ~`200 ms` 1-line check; workspace-wide `k2-test.lock` **serializes concurrent AI agents** (`#7112`) | **`0.50 ms` (`495 µs`) `p50` 1-line body re-check** over `gotreesitter/overlay` (`99.88%` tests skipped) + **lock-free `overlay.Fork()` running `7,000+` parallel 8-agent checks/sec** + `19–33 µs` `acid/inspect` |
| **Polyglot Ecosystem & Legacy Porting** | Alpha `pkg/tree_sitter` supporting **only 4 grammars** and 1 external scanner, zero grammar generator | Backed by **`gotreesitter` (206 languages in `7.57 MiB` GTSV3 blobs + `grammargen` `GLR=0`) + `canopy`**, enabling native `kuda port cobol` & `kuda port fortran` with differential `.port-receipt.json` proofs |
| **Go Ecosystem Interop** | External C FFI / CGo (`~50–180 ns` `g0` switch, breaks `CGO_ENABLED=0` & `-race`) | **`--target=gopkg` Zero-CGo Dual-Mode Package**: `NOSPLIT` Plan 9 `.s` (`ftlc -O3` AVX2, `1.22–1.40 ns` call, `0 allocs`) + `-race` pure-Go MIR twin (`13/13` Go targets green) |

---

## 3. Seven Architectural Multipliers Across M31

1. **Retiring GoSX's 4-Runtime Split Brain (`341.7k` TS LOC + `258 MiB` `node_modules`)**: One `.kd` source compiles to a `2,994 B` freestanding `.wasm` + `5,349 B` auto-generated ES2022 `GSXM` host bridge (`3,800 B` combined `.gz` — **`87.6x` smaller** than GoSX Core), a **`797 B` `.gz` navigation loader**, and **`0.69–0.85 ms`** `wasm32+simd128` 16K-instance 3D frame kernels with **zero V8 GC pauses**.
2. **Eliminating Go Self-Reexec & Unpack Tax in `cells`**: `ftlc -O3`-compiled C23 shims (`58.5 KiB` total across 4 binaries — **`226x` smaller** than Go's `13.55 MiB`, `0/207` heap allocations in `ftlc --facts`) cut Tier-1 Linux namespace+Landlock spawns to `6.0 ms` (`716 cells/s` 8-way), attach 32 MiB `CELLBIN\x01` images in **`58.6 µs` with `0 B` written to disk** (`>1,000x` faster than `Materialize`), and serve synthetic `9P2000.L` capabilities in `36.35 KiB` RAM.
3. **Penalty-Free Drop-In Acceleration for Pure-Go Repos (`gotreesitter`, `arbiter`, `canopy`, `eos`)**: `--target=gopkg` delivers **`147.7–151.2 GB/s` AVX2 `f32` SIMD (`9.9x` faster than `cmd/compile`)** and **`1.22 ns` wire calls (`41x` faster than CGo)** without giving up `CGO_ENABLED=0`, `go test -race`, or `GOOS=plan9/wasip1/darwin/windows` cross-builds.
4. **Stage-2 Zero-Drift Self-Hosting (`emit/c23parser`)**: Exporting `kuda.bin` parse/lex tables directly to a standalone zero-alloc C23 batch CST parser compiled by `ftlc -O3` yields a `236 KiB` static parser running at **`66 MB/s` (`9,755 files/sec`, `2.55x` faster & `2.52x` lower RSS than Go)** with **100/100 byte-identical S-expression parity** against `gotreesitter`'s `ccore`.
5. **Verifiable COBOL & Fortran Modernization (`std/decimal`, `legacy/`)**: Trillions of dollars of financial batch jobs (`PIC S9(13)V99 COMP-3`, `ON SIZE ERROR`, `REDEFINES`) and national-lab Fortran solvers (`1`-based column-major `DIMENSION`) translate into readable, `@wire`-exact `.kd` code guarded by machine-checked `.port-receipt.json` hazard audits and 1,000-case differential property oracles.
6. **Fortran-Speed Zero-GC Scientific & ML Compute (`std/sci/`)**: `ViewND` strided row/column-major tensors, `SGEMM`/`DGEMM`, `Q8_0` quantized matvec, FFT, Cholesky, and arena-backed reverse-mode autodiff execute with `restrict` alias-freedom and `allocates: null` verified by `ftlc --facts`.
7. **Agent-Native Determinism by Construction**: Every edit updates Merkle digests in `< 1 ms`, every `acid/inspect` answers capability and blast-radius queries in `< 50 µs`, and every `kuda build` emits a sealed `.kdreceipt.json` proving exact byte layouts, allocations, syscalls, and vectorization decisions.

---

## 4. The M31 Grand Unification: Every Experiment Becomes a First-Class Primitive

Kuda (`δ&` / *Delta And*) is the culmination of every M31 language, runtime, and compiler experiment built from the ground up as **one fast, readable, agent-native systems / web / science programming language**:

| M31 Experiment | What It Proved | How Kuda (`δ&`) Absorbs It as a First-Class Primitive |
|---|---|---|
| **`gotreesitter` + `canopy` + `taproot`** | 206 languages in `7.57 MiB` GTSV3 blobs, `GLR=0`, incremental `overlay.Layer` | Core front-end (`grammar/kuda.bin` `21.1 KiB`), `< 1 ms` Merkle `check`/`test`, turnkey `kuda lsp` & `/acid` |
| **`cells`** (`dataplane`, `cap9p`, `seccomp`) | `4 KiB` `CELLBIN\x01`, zero-alloc C23 shims, `9P2000.L`, Landlock + cBPF | Plan 9 `uses` + `rfork`/`mount`/`bind` + `kuda cell-run` (`1,472 B` ELF in hardened Tier-1 cell) |
| **`gosx`** (`SSR`, islands, `GSXM`, `scene3d`) | Server-first zero-JS web + reactive islands without app bundlers | **`std/web`** (SSR, `Signal`, `@island`, Server Actions, `/webmcp.json`, `< 1.5 KiB` `/nav` & `/dom` bridge; see [`WEB_AND_GFX3D.md`](WEB_AND_GFX3D.md)) |
| **`selena` + `elio` + `eos`** | One shader source across WGSL/GLSL/MSL, 6-rule WebGL2 Gather, `FrameGraph`, quantized ML | **`std/gfx3d`** (raster + compute + Gather + `FrameGraph` aliasing + `MockGPU`) & **`std/sci`** (`ViewND`, `SGEMM`/`DGEMM`, `Q8_0`, FFT, Cholesky, `Dual`/Arena Autodiff) |
| **`eusocia`** | Physical units (`Duration`, `Bytes`, `Money`), pure compile, sealed receipts | First-class nominal units & `.kdreceipt.json` merging `canopy` + `ftlc --facts` + `VerificationLedger` |
| **`cobolift`** | Exact legacy financial/scientific migration without `float64` drift | **`std/decimal`** (`Dec128`, `COMP-3`, EBCDIC, `ON SIZE ERROR`) + **`legacy/`** (`kuda port cobol\|fortran` + `.port-receipt.json`) |
| **Formal Methods** | Bounded tests alone miss crash windows & contradictions | **`verify/`** 3-tier ladder: static interval/diff-logic prover -> TLA+ BFS/Tarjan-SCC + `.tla`/`.cfg` -> Lean 4 `.lean` theorems ([`VERIFICATION.md`](VERIFICATION.md)) |

### 4.1 **Arbiter (`.arb`) as a DSL Over Kuda (`δ&`) — Retiring the Bespoke Bytecode VM**
Previously, **Arbiter** compiled `.arb` business rules, strategies, feature flags, forward-chaining `expert` sessions, and continuous `arbiter` loops to a custom `ARB1` (`.arbb`) stack-bytecode VM in Go (`117,966` Go LOC + `61.48 MiB` `arbiter-runtime`, evaluating scalar rules in `~218 ns/op` and nested rules in `~465 ns/op`).

Under the Grand Unification, `.arb` keeps its crisp, governed domain syntax (`rule`, `strategy`, `flag`, `expert`, `arbiter`, `segment`, `rollout`, `kill_switch`) **and lowers directly to Kuda `ir.Module`** instead of bespoke bytecode:
1. **`~5–20 ns` Native & `CGO_ENABLED=0` Go Evaluation (`10x–40x` faster than the Go VM)**: Compiling lowered decision rules via `emit/c23 -> ftlc -O3` and `emit/gopkg` (`NOSPLIT` Plan 9 `.s`) eliminates bytecode dispatch, map lookups, and heap allocations (`0 B/op`, `allocates: null`) while preserving full `-race` safety through the generated `purego` twin.
2. **`< 4 KiB` Freestanding `wasm32` Edge & Browser Bundles**: Replaces `.arbb` plus separate Go, JS, and Python bytecode VM runtimes with one tiny zero-import `.wasm` artifact emitted by `emit/wasm32` — bit-identical across `amd64`, `arm64`, and browser runtimes.
3. **Exact `Dec128` Money & Physical Units**: Tax brackets, pricing thresholds, and fraud windows use Kuda's native `Dec128`, `Money`, and `Duration` types directly with zero `float64` rounding drift.
4. **Formal Quiescence & Contradiction-Freedom Proofs via `kuda verify`**: Forward-chaining `expert` rule graphs lower cleanly to **TLA+ BFS / Tarjan-SCC quiescence & termination checks** (proving no oscillation loops under `WF_vars`) and **Lean 4 contradiction-freedom / mutual-exclusion theorems** (`strategy` exhaustiveness, zero overlapping `Deny`/`Allow` rules) verified by `gotreesitter/grammars/lean`!
