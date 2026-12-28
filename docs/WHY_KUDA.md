# Why Kuda (`δ&`): Plan 9 Orthogonality Without Toolchain Bloat

---

## 1. What's in the Name: Bell Labs -> Lucent -> Kuda (`δ&`, *Delta Andromedae*)

Two lineages converge in this repository:

### 1.1 The Bell Labs / Plan 9 / Lucent Lineage
Between 1988 and 2000, the Computing Sciences Research Center at Bell Labs — later spun out under **Lucent Technologies**, which released Plan 9 and Inferno under the **Lucent Public License** — built four pieces of software whose clarity has rarely been matched since:
- **Plan 9 Namespaces (`rfork`, `bind`, `mount`, 9P)** *(Rob Pike, Ken Thompson, Dave Presotto)*: Eliminated ambient global device and service APIs by representing every capability — files, network stacks (`/net`), graphics (`/dev/draw`), processes (`/proc`), and environment (`/env`) — as a per-process synthetic file hierarchy spoken to over one 7-verb protocol.
- **Alef & Limbo (`par`, `alt`, `chan`)** *(Phil Winterbottom, Sean Dorward)*: Structured lexical fork-join concurrency (`par { ... }`) and deterministic channel multiplexing (`alt { ... }`) years before `async`/`await` colored the modern ecosystem.
- **`8c` / `8a` / `mk`** *(Ken Thompson)*: An entire multi-architecture optimizing compiler and Plan 9 assembler in `< 25,000` lines of C — compiling whole kernels in seconds, and later surviving directly inside the Go toolchain as Go's `cmd/asm`.
- **`acid`** *(Phil Winterbottom)*: Replaced opaque debugger black boxes with a tiny programmable structural language over typed program state.

### 1.2 Kuda (`δ&` / *Delta Andromedae*)
In M31 Labs' Andromeda (`Messier 31`) ecosystem — alongside `gotreesitter`, `canopy`, `cells`, `gosx`, `eusocia`, `arbiter`, and `eos` — **Delta Andromedae (`δ And`)** gives the language its symbol **`δ&`** (*Delta And*):
- **`δ` (Delta)**: Incremental `gotreesitter/overlay` Merkle AST/signature deltas (`0.50 ms` re-checks), `cells` `O(changed)` CoW workspace deltas, and zero-GC arena reverse-mode automatic differentiation gradients ($\delta L / \delta \theta$).
- **`&` (And / Reference)**: Second-class non-aliasing borrows (`&T`, `&mut T` -> C23 `restrict`) that deliver Fortran-beating SIMD throughput without Rust's `<'a, 'b: 'a>` lifetime noise.
- **Vendor-Independent Compute**: Scientific, ML, and 3D compute (`stdlib/sci.kd` tensors/math, AVX2 FMA & `wasm32+simd128` codegen, and browser/desktop `/gpu` Plan 9 capability mounts) in a compact modular toolchain — zero 4 GiB proprietary GPU SDK required.

---

## 2. Core Design Choices: Why Orthogonality Wins

Kuda is engineered around a small set of orthogonal primitives rather than stacking separate language layers for DI, sandboxing, web rendering, serialization, and testing:

| Engineering Dimension | **Kuda Design** |
| --- | --- |
| **Toolchain & Host Dependencies** | Single self-contained `CGO_ENABLED=0` `kuda` binary + compact zero-dependency static `ftlc` (`0` mandatory host Clang/LLVM/LLD, `0` `node_modules`) |
| **Memory Ownership Soundness** | **3-Rule Stratified Local Discipline**: `Copy` values + linear handles (`Fid`, `Arena`, `chan`) + lexical `ArenaDepth` second-class views + 4-byte `Idx<T>` indices — linear-time local check, bit-identical deterministic builds |
| **Authority & Isolation** | **One Primitive — Plan 9 Namespaces (`uses` + `rfork`/`mount`/`bind`)**: lowers to Linux `cells` (`cap9p` + Landlock + Seccomp-BPF), hermetic `kuda verify` (`memfs::faulty` + `simclock`), and browser `Fid` slabs |
| **Incremental `check` & Parallel Agents** | Sub-millisecond `p50` 1-line body re-check over `gotreesitter/overlay` with lock-free `overlay.Fork()` for concurrent edits and `acid` structural inspection |
| **Grammar & Polyglot Ecosystem** | Backed by **`gotreesitter`** (`GLR=0` `kuda.bin`, zero external scanners) + **`canopy`** for incremental parsing, structural queries, and LSP/highlighting |
| **Go Ecosystem Interop** | **`--target=gopkg` Zero-CGo Dual-Mode Package**: `NOSPLIT` Plan 9 `.s` (`ftlc -O3` AVX2, `1.22–1.40 ns` call, `0 allocs`) + `-race` pure-Go MIR twin |
| **Formal Verification & Receipts** | Static checks + TLA+ / Lean 4 obligation export + deterministic v2 `.kdreceipt.json` receipts sealing byte layouts, allocations, capabilities, and loop-fusion proofs |

---

## 3. Seven Architectural Multipliers Across M31

1. **Zero-Node Web & Browser Runtime**: One `.kd` source compiles to freestanding `.wasm` modules plus minified `@target(js)` MIR ES2022 runtimes (`boot.js` `8,161 B` raw / `3,787 B` gz-9 + lazy `gpu.js` `10,989 B` raw / `4,607 B` gz-9) with zero hand-written `.js` files and zero V8 GC pauses in frame kernels.
2. **Eliminating Go Self-Reexec & Unpack Tax in `cells`**: `ftlc -O3`-compiled C23 shims (`58.5 KiB` total across 4 binaries, `0/207` heap allocations in `ftlc --facts`) spawn Tier-1 Linux namespace+Landlock cells in `6.0 ms`, attach 32 MiB `CELLBIN\x01` images in **`58.6 µs` with `0 B` written to disk**, and serve synthetic `9P2000.L` capabilities in `36.35 KiB` RAM.
3. **Penalty-Free Drop-In Acceleration for Pure-Go Repos**: `--target=gopkg` delivers **`147.7–151.2 GB/s` AVX2 `f32` SIMD (`9.9x` faster than `cmd/compile`)** and **`1.22 ns` wire calls (`41x` faster than CGo)** without giving up `CGO_ENABLED=0`, `go test -race`, or cross-builds.
4. **Zero-Drift C23 Parsing (`emit/c23parser`)**: Exporting `kuda.bin` parse/lex tables directly to a standalone zero-alloc C23 batch CST parser yields a compact static parser with **100/100 byte-identical parity** against `gotreesitter`'s `ccore`.
5. **Exact Financial Decimal Arithmetic (`std.decimal`)**: Exact scaled 128-bit fixed-point arithmetic (`Dec128`) in `stdlib/decimal.kd` avoids `float64` rounding drift. *(The pre-`v0.12.0` Go legacy-porting package was retired in `v0.12.0` `#140`.)*
6. **Zero-GC Scientific & ML Compute (`std.sci` & `x.turboquant`)**: Pure-Kuda modules in `stdlib/sci.kd` and `x/turboquant.kd` plus CUDA PTX generators in `scripts/ptx_*.kd` run without garbage collection (`allocates: null` verified by `ftlc --facts`).
7. **Agent-Native Determinism by Construction**: Every edit updates Merkle digests in `< 1 ms`, `acid` answers capability and blast-radius queries in microseconds, and every `kuda build` emits a sealed `.kdreceipt.json` proving exact byte layouts, allocations, syscalls, and vectorization decisions.

---

## 4. The M31 Grand Unification: Every Experiment Becomes a First-Class Primitive

Kuda (`δ&` / *Delta And*) brings every M31 language, runtime, and compiler building block together as **one fast, readable, agent-native systems / web / science programming language**:

| M31 Component | What It Proved | How Kuda (`δ&`) Integrates It |
| --- | --- | --- |
| **`gotreesitter` + `canopy` + `taproot`** | Compact `GLR=0` GTSV3 blobs, incremental `overlay.Layer`, structural queries | Core front-end (`grammar/kuda.bin`), `< 1 ms` Merkle `check`/`test`, turnkey `kuda lsp`, `kuda highlight`, & `/acid` |
| **`cells`** (`dataplane`, `cap9p`, `seccomp`) | `4 KiB` `CELLBIN\x01`, zero-alloc C23 shims, `9P2000.L`, Landlock + cBPF | Plan 9 `uses` + `rfork`/`mount`/`bind` + `kuda cell-run` |
| **`gosx`** (`SSR`, islands, `GSXM`, `scene3d`) | Server-first zero-JS web + reactive islands without app bundlers | **`x.web`** + **`.kdm`** + [`odvcencio/shimu`](https://github.com/odvcencio/shimu) (HTTP/WS/SSE, KDB, Scene3D; see [`WEB_AND_GFX3D.md`](WEB_AND_GFX3D.md)) |
| **`selena` + `elio` + `eos`** | One shader source across WGSL/GLSL/MSL, WebGL2 Gather, `FrameGraph`, quantized ML | **`x.scene3d`**, **`x.turboquant`**, **`std.sci`**, & pure-Kuda `scripts/ptx_*.kd` |
| **`eusocia`** | Physical units (`Duration`, `Bytes`, `Money`), pure compile, sealed receipts | First-class nominal units & `.kdreceipt.json` merging `canopy` + `ftlc --facts` + `VerificationLedger` |
| **`cobolift`** | Exact legacy financial/scientific migration without `float64` drift | **`std.decimal`** (`stdlib/decimal.kd`; Go legacy-port CLI retired in `v0.12.0`) |
| **DeltaDB** | Embedded/versioned data layer for pure-Kuda apps | External repo [`odvcencio/deltadb`](https://github.com/odvcencio/deltadb) |
| **Formal Methods** | Bounded tests alone miss crash windows & contradictions | **`verify/`** 3-tier ladder: static interval/diff-logic prover -> TLA+ BFS/Tarjan-SCC + `.tla`/`.cfg` -> Lean 4 `.lean` theorems ([`VERIFICATION.md`](VERIFICATION.md)) |

### 4.1 **Arbiter (`.arb`) as a DSL Over Kuda (`δ&`)**
`.arb` keeps its crisp, governed domain syntax (`rule`, `strategy`, `flag`, `expert`, `arbiter`, `segment`, `rollout`, `kill_switch`) and lowers directly to Kuda `ir.Module`:
1. **Native & `CGO_ENABLED=0` Go Evaluation**: Compiling lowered decision rules via `emit/c23 -> ftlc -O3` and `emit/gopkg` (`NOSPLIT` Plan 9 `.s`) eliminates bytecode dispatch, map lookups, and heap allocations (`0 B/op`, `allocates: null`) while preserving full `-race` safety through the generated `purego` twin.
2. **`< 4 KiB` Freestanding `wasm32` Edge & Browser Bundles**: Replaces separate bytecode VM runtimes with one tiny zero-import `.wasm` artifact emitted by `emit/wasm32` — bit-identical across `amd64`, `arm64`, and browser runtimes.
3. **Exact `Dec128` Money & Physical Units**: Tax brackets, pricing thresholds, and fraud windows use Kuda's native `Dec128`, `Money`, and `Duration` types directly with zero `float64` rounding drift.
4. **Formal Quiescence & Contradiction-Freedom Proofs via `kuda verify`**: Forward-chaining `expert` rule graphs lower cleanly to **TLA+ BFS / Tarjan-SCC quiescence & termination checks** and **Lean 4 contradiction-freedom / mutual-exclusion theorems**.
