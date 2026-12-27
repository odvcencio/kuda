# Multi-Platform Native Builds, Concurrency & Resource Budgets

The [direct native backend](NATIVE.md) builds executables for eight platforms
with `kuda build --target=native --platform=all`.
It currently targets single-threaded code. For the hosted concurrency
runtime, use the C23 options below.

Kuda (`δ&`) targets **6 native C23 platforms** across **4 C compilers** (`ftlc`, `zig cc`, `clang`, `gcc`) plus **9 zero-C portable targets** (`emit/portable/`), while guaranteeing compile-time `par` data-race freedom (`KD3007`), static deadlock freedom (`verify/concurrency.go`), and bounded arena/thread/disk budgets (`KD3006` + fail-closed `err=28`).

---

## 1. Two-Tier Portable Multi-Platform Builds

```sh
kuda build examples/kdgrep --platform=all --attest -o dist/kdgrep
kuda build examples/kdgrep --platform=linux/arm64,darwin/arm64,windows/amd64 --cc=zig
kuda build examples/kdgrep --cc=portable --platform=darwin/arm64,plan9/amd64,wasip1/wasm
kuda verify-receipt dist/kdgrep-darwin-arm64 dist/kdgrep-darwin-arm64.slsa.json --sbom dist/kdgrep-darwin-arm64.cdx.json
kuda doctor
```

Multi-platform builds emit `<base>-<os>-<arch>[.exe]`, `SHA256SUMS`, and (with `--attest`) deterministic SLSA v1.0 `.slsa.json` + CycloneDX 1.5 `.cdx.json` carrying `Platform` and `Toolchain` properties. `kuda verify-receipt` dispatches automatically via `attest.AuditBinaryAuto` across ELF64 (`EM_X86_64`/`EM_AARCH64`), Mach-O 64 (`CpuArm64`/`CpuAmd64`), PE32+ (`AMD64`/`ARM64`, enforcing `NX_COMPAT` + `DYNAMIC_BASE`), and WASM32.

### 1.1 Tier 1 — Portable C23 Native Cross-Compiler (`emit/c23/cross.go`)

Auto-selection prefers `ftlc` (fastest, `--facts` zero-alloc proofs) -> `zig cc` (musl static on Linux, `-Wl,--nxcompat -Wl,--dynamicbase` on Windows PE32+) -> `clang` -> `gcc`. Platform-specific headers guard x86-64 inline asm strictly to `#if defined(__linux__) && defined(__x86_64__)`, using `getrandom(2)` on `linux/arm64`, `arc4random_buf` on macOS, and `SystemFunction036` + `QueryPerformanceCounter` + zero-heap `SRWLOCK`/`CONDITION_VARIABLE`/`CreateThread` on Windows.

**4-Compiler Parity on `linux/amd64` (`examples/kdgrep`, identical stdout & exit `0`)**:

| Compiler | Size | Compile Time | Notes |
|---|---:|---:|---|
| `ftlc` | **`6,400 B`** | **`14 ms`** | `zero_alloc=true`, `sha=0a01edc7d36f` |
| `zig cc` (musl static) | `866,896 B` | `222 ms` | `dt_needed_count=0`, `sha=7f7e0fc5192f` |
| `clang 18.1.3` | `17,416 B` | `203 ms` | `sha=65c056f53cef` |
| `gcc 13.3.0` (`-std=gnu2x`) | `17,384 B` | `160 ms` | `sha=aaa90c8597e5` |

**6-Platform Native Matrix (`attest.AuditBinaryAuto` `OK == true` on `15/15` binaries: `6` `hello_cell` + `6` `kdgrep` + `3` `par`+`chan`)**:

| Platform | Compiler | `hello_cell` | `kdgrep` | Format & Hardening |
|---|---|---:|---:|---|
| `linux/amd64` | `ftlc` | **`1,280 B`** (`11 ms`) | **`6,400 B`** (`31 ms`) | `ELF64`, `EM_X86_64`, `dt_needed=0`, `zero_alloc=true` |
| `linux/arm64` | `zig cc` | `842,256 B` (`78 ms`) | `897,024 B` (`154 ms`) | `ELF64`, `EM_AARCH64`, `dt_needed=0` |
| `darwin/arm64` | `zig cc` | `50,328 B` (`84 ms`) | `51,008 B` (`166 ms`) | `Mach-O 64`, `CpuArm64`, `TypeExec` |
| `darwin/amd64` | `zig cc` | `17,257 B` (`78 ms`) | `17,652 B` (`172 ms`) | `Mach-O 64`, `CpuAmd64`, `TypeExec` |
| `windows/amd64` | `zig cc` | `169,472 B` (`368 ms`) | `173,056 B` (`444 ms`) | `PE32+`, `AMD64`, `nx_compat=true`, `dynamic_base=true` |
| `windows/arm64` | `zig cc` | `158,208 B` (`173 ms`) | `160,768 B` (`259 ms`) | `PE32+`, `ARM64`, `nx_compat=true`, `dynamic_base=true` |

Cross-platform Alef concurrency (`par` + `chan`): `linux/arm64` `980,912 B` (`76 ms`), `darwin/arm64` `51,328 B` (`94 ms`), `windows/amd64` `169,984 B` (`347 ms`). `examples/hello_cell.kd` stays untouched at **`1,280 B`** (`zero_alloc=true`, `sha=fde4277400bf`).

### 1.2 Tier 2 — Zero-C Portable Executable Builder (`emit/portable/`)

When `--cc=portable` is selected (or no C compiler is installed), `emit/portable.BuildExecutable` emits pure-Go `package main` code and compiles with `CGO_ENABLED=0 GOWORK=off go build -trimpath -buildvcs=false -ldflags="-s -w -buildid="` with **zero external dependencies and zero `syscall` imports**:

| Target | Format | Size | Build Time |
|---|---|---:|---:|
| `linux/amd64` | `elf64` (`EM_X86_64`) | `1,618,046 B` | `101 ms` (live exec PASS) |
| `linux/arm64` | `elf64` (`EM_AARCH64`) | `1,638,526 B` | `100 ms` |
| `darwin/arm64` | `macho64` (`CpuArm64`) | `1,674,546 B` | `108 ms` |
| `darwin/amd64` | `macho64` (`CpuAmd64`) | `1,731,120 B` | `96 ms` |
| `windows/amd64` | `pe32+` (`AMD64` `.exe`) | `1,700,864 B` | `112 ms` |
| `windows/arm64` | `pe32+` (`ARM64` `.exe`) | `1,608,192 B` | `101 ms` |
| `freebsd/amd64` | `elf64` (`ELFOSABI_FREEBSD`) | `1,577,096 B` | `90 ms` |
| `plan9/amd64` | `plan9` (`0x00008a97`) | `1,488,168 B` | `86 ms` |
| `wasip1/wasm` | `wasm32` (`\x00asm\x01\x00\x00\x00`) | `2,612,088 B` | `104 ms` |

Reproducible across separate temp dirs (`sha256=a334ec84a6b4a5d98fc6221e2ebebcd5271c7d18151f23c00abff6f4a66b08f2`). Supports full Phase 11 atomics, cancellation, `alt` `timeout(dur)`, `os::cpu_count()`, `mem::rss_bytes()`, `fs::mmap_ro`/`munmap`, and `disk::*` budgets across all 9 targets.

### 1.3 Multi-Platform Binary Auditing (`attest/audit_multiplatform.go`)

- `AuditMachO(bin)` (`debug/macho`): validates `Magic64`, `CpuArm64`/`CpuAmd64`, `TypeExec`; flags non-system dylibs outside `/usr/lib/` and `/System/Library/`.
- `AuditPE(bin)` (`debug/pe`): validates PE32+ `OptionalHeader64`, `AMD64`/`ARM64`, and enforces `NX_COMPAT` (`0x0100`) + `DYNAMIC_BASE` (`0x0040`).
- `AuditBinaryAuto(bin)`: auto-sniffs ELF, Mach-O 64, PE32+, or WASM magic and dispatches (`8/8` `-race` PASS in `attest/`).

---

## 2. Concurrency, Data-Race Freedom & Host Resource Budgets

### 2.1 Compile-Time Safety (`frontend/par_race.go`, `frontend/budget.go`, `check/`)

- **`KD3007` — `par` Data-Race Freedom**: Analyzes every `par { ... }` branch against outer captured locals and globals; rejects write-write, read-write, and mixed atomic/non-atomic conflicts with the exact variable and branch indices. Disjoint locals, read-read sharing, `chan<T>`, and all-`atomic::*` accesses pass cleanly.
- **`KD3006` — `@budget(...)` Enforcement**: `@budget(arena = 64KiB, threads = 4, disk_write = 1MiB)` statically enforces peak nested lexical `arena` capacity and peak concurrent `par` thread count (folding `Bytes` unit literals and `const` refs), preserving `budget(arena=...,threads=...,disk_write=...)` in `ir.Func.Attrs`.

### 2.2 Hardware Lock-Free & Host-Conscious Primitives

| Primitive | Required `uses` | `emit/c23` Runtime (`allocates: null`) | `emit/gopkg` / `emit/portable` |
|---|---|---|---|
| `atomic::{load,store,add,sub,cas,xchg}_i64`, `atomic::fence` | Pure | `#ifdef KD_NEED_ATOMICS` (`__atomic_*` builtins, `28,416 B` 4-thread `par` ELF = `4,000` exact) | `sync/atomic` (old-value `add_i64`/`sub_i64` parity) |
| `cancel::{token,trigger,is_cancelled}` | Pure | Cache-line-padded `_Alignas(64)` 64-slot lock-free table | Lock-free `atomic.Bool` slab |
| `os::cpu_count() -> usize` | Pure | `sysconf(_SC_NPROCESSORS_ONLN)` / `GetSystemInfo` (`[1..1024]`) | `runtime.NumCPU()` |
| `alt` `timeout(dur)` arm | Pure | `pthread_cond_timedwait` / `SleepConditionVariableSRW` (`6,464 B` ELF, **`15.09 ms`** on `15 ms` deadline) | `<-time.After(time.Duration(dur))` |
| `fs::mmap_ro(path) -> ![]u8`, `fs::munmap(view)` | `/fs:ro` (`KD4201`) | `#ifdef KD_NEED_MMAP` (`mmap(PROT_READ, MAP_PRIVATE)` + `MADV_SEQUENTIAL` / `MapViewOfFile`, **`36 KiB` RSS**) | Portable `os.ReadFile` view (zero `syscall`) |
| `mem::rss_bytes() -> Bytes` | Pure | `/proc/self/statm` / `getrusage` / `GetProcessMemoryInfo` | `runtime.ReadMemStats().Sys` |
| `disk::set_write_budget(limit)`, `disk::bytes_written()` | Pure | `#ifdef KD_NEED_BUDGET`: fail-closed `kd_fs_write_file` returns **`err=28` (`ENOSPC`)** before touching disk | CAS-reserved atomic counter (`err=28`) |

The native, C23 and portable backends enforce the smallest active
`@budget(disk_write = ...)` ceiling through nested calls and deferred
cleanup. A zero-byte ceiling rejects nonempty writes. The explicit
`disk.set_write_budget(0B)` call clears only the separate process limit.
C23 and portable workers share the byte counter and active ceilings.
Overlapping calls keep each ceiling active until its last caller exits.
Write reservations count toward the limit while I/O is in progress.
On failure the runtime releases the unwritten portion. This includes
`fs.write_file` and the C23 descriptor operations `fs.append` and `fs.pwrite`.

C23 compute fibers default to 4 KiB of stack. A module that passes paths
to ordinary file or mapping helpers reserves 8 KiB per fiber to fit the
4 KiB path buffer. Durable filesystem and network modules default to
32 KiB per fiber. The emitter rejects explicit stack sizes that cannot
fit the required path buffers plus the base 4 KiB.

Note: `examples/concurrent_pipeline.kd` showcases `@budget`, `par` + `atomic::add_i64` + `cancel::token`, `os::cpu_count()`, `fs::mmap_ro` + `defer fs::munmap`, `mem::rss_bytes()`, and `disk::set_write_budget`.

### 2.3 Formal Deadlock & Call-Graph Budget Verification (`verify/concurrency.go`)

`kuda verify` runs two static analyzers on `.kd` modules (`19/19` `-race` PASS in `verify/`):

- **`VerifyConcurrency(mod)`**: Lowers `ParBlock`, `ChanMake`, `SendStmt`, `RecvExpr`, and `AltBlock` (incl. `default` and `timeout(...)`) into branch CFGs and runs exhaustive BFS `ExploreModel`: proves deadlock freedom (bounded FIFO + unbuffered rendezvous), catches AB/BA circular waits with minimal trace witnesses, and verifies peak `MaxOccupancy <= Capacity`.
- **`VerifyResourceBudgets(mod)`**: Cycle-safe call-graph `PeakArenaBytes` (nested arenas + callees add; sequential max; parallel branches add), `MaxThreads`, `disk_write` caps, plus `mmap_leak` and `fd_leak` checks.

See [`SPEC.md`](SPEC.md), [`TOOLING_AND_ENTERPRISE.md`](TOOLING_AND_ENTERPRISE.md), and [`KUDA_MARKUP.md`](KUDA_MARKUP.md).
