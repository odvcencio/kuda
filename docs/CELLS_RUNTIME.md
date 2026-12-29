# Executing Kuda Inside Hardened `cells` Sandboxes (`cellrun/`, `emit/c23/`)

> **This page describes the `cell-run` of the retired Go-based compiler (v0.15.1, tag `bootstrap-go-archive`).** That command took a source file and made `CELLBIN` artifacts. The self-hosted compiler has a different `kuda cell-run`: it starts a program built with `--seal` in new Linux namespaces with Landlock rules for files, and it uses no `cap9p`, `CELLBIN` or overlayfs. See "Run a sealed program in a sandbox" in [`kudac/standalone/README.md`](../kudac/standalone/README.md).

Kuda and `cells` (`github.com/odvcencio/cells`) are co-designed around Plan 9's foundational principle: **process isolation, filesystem layering, and network egress policy are all namespace mounts**.

With `kuda cell-run <file.kd>` (backed by `cellrun/`, `emit/c23/`, and `../cells/{dataplane,cap9p,seccomp}`), any `.kd` source file compiles in milliseconds via `ftlc -std=gnu23 -O3 --facts` into a `< 20 KB` static zero-dependency ELF, verifies zero unexpected heap allocations via `.kdreceipt.json`, and executes inside a hardened **Tier-1 Linux namespace + Landlock + Seccomp-BPF + 9P2000.L cell**.

---

## 1. End-to-End `kuda cell-run` Pipeline

```text
hello_cell.kd
  │
  ├─► 1. frontend/ (parse kuda.bin + sema uses /fs, /clock, /cap/net + @wire check)
  │
  ├─► 2. emit/c23/ (#line-mapped GNU23/C23 + synthesized Landlock/Seccomp receipt)
  │        └─► ftlc 0.4.23 -std=gnu23 -O3 -Wall -Wextra --facts=facts.json
  │              └─► Static ELF (~10–19 KB) + .kdreceipt.json (@assert_fact verified!)
  │
  └─► 3. cellrun/ -> cells Tier-1 Hardened Sandbox (`trust_boundary: shared-kernel`)
           • CLONE_NEWUSER | CLONE_NEWNS | CLONE_NEWPID | CLONE_NEWUTS | CLONE_NEWIPC | CLONE_NEWNET
           • Zero-copy CELLBIN\x01 mmap / kernel overlayfs + pivot_root + PR_SET_NO_NEW_PRIVS
           • Landlock ABI 1–7 filesystem write/refer/truncate confinement
           • 52-instruction Seccomp-BPF filter (20/20 dangerous & raw AF_INET syscalls blocked)
           • Optional cap9p AF_UNIX 9P2000.L synthetic capability tree (/ctl, /clock, /env, /net/allowlist, /pkg)
           └─► Captures stdout/stderr, exit code, wall latency, child Peak RSS, and build receipt
```

---

## 2. Verified `cells` Data-Plane & Plan 9 VFS Performance (`ftlc 0.4.23 -O3`)

Replacing Go's `_CELLS_INIT_STAGE=1` self-reexec JSON shim and full-directory `format.Materialize` unpack with static zero-allocation C23 components (`0 / 273` heap-allocating functions across all `ftlc --facts` audits) transforms container startup and disk hygiene:

| Subsystem | Previous Go `cells` Baseline | **`ftlc -O3` C23 Data Plane + `cap9p` + `seccomp`** | Measured Gain |
|---|---|---|---|
| **Data-Plane Binary Size** | `cmd/cells` (`7.18 MB`) + `cells-guest-init` (`6.37 MB`) = **`13.55 MB`** | `cells-shim` (`19.5 KB`) + `cells-zygote` (`16.6 KB`) + `cells-cellmount` (`13.4 KB`) + `cells-guest-init` (`10.4 KB`) = **`59.9 KB`** | **`226.2x` smaller** (`0 / 66` allocs) |
| **Tier-1 `linux-ns` Spawn + Exec (`/bin/true`)** | `p50 = 13.22 – 15.15 ms`, `p99 = 40.71 ms`, **`7.15 MB` child RSS** | `cells-zygote`: **`p50 = 6.34 – 6.96 ms`**, **`p99 = 11.30 ms`**, **`1.22 MB` child RSS + `36–40 KiB` zygote RSS** | **`2.2x` faster `p50`, `3.6x` lower `p99`, `5.8x` lower RSS** |
| **8-Way Parallel Verification Burst** | `266 – 270 cells/sec` (`28.5 ms` wall) | **`660 – 716 cells/sec`** (`10.9 ms` wall, **`1.36 ms/cell`** effective) | **`2.48x – 2.65x` higher throughput** |
| **32 MiB `CELLBIN\x01` `.cell` Attach** | `format.Materialize`: `66.3 – 87.2 ms`, **`32.00 MiB` unpacked to disk**, `137.5 MiB` Go heap churn | `cellbin_mmap` (`PROT_READ, MAP_SHARED`): **`58.6 – 82.5 µs` attach**, **`0 B` disk writes**, `0 B` heap (`2.58 – 3.18 GiB/s` SHA-NI verify) | **`>1,050x` faster attach, `100%` unpack disk I/O eliminated** |
| **9P2000.L Synthetic Capability Server (`cap9p`)** | External HTTP/JSON gateway only | `36.35 KiB` (`< 64 KiB`) zero-alloc C23 `9P2000.L` server: **`4.70 µs`** hot `Tread`, **`22.2 µs`** full `Twalk+Tlopen+Tread+Tclunk`, **`1.8 – 5.1 GiB/s`** zero-copy `/pkg/*` `writev` | Microsecond Plan 9 capability mounts over `AF_UNIX` / `virtio-9p` |
| **Kernel Seccomp-BPF Enforcement (`cells/seccomp`)** | `Capabilities.Seccomp = false` on `linux-ns` | `52`-insn (`416 B`) stack-built cBPF (`179 ns` build, `102–142 µs` `TSYNC` install, `+16.9 ns` `getpid` delta) blocking **`20 / 20` dangerous syscalls** | Closes kernel attack surface (`kexec_load`, `bpf`, `ptrace`, `userfaultfd`, `io_uring`, post-pivot `mount`, raw `AF_INET`) |
| **Tier-2 MicroVM `cells-guest-init` RPC** | `27.07 – 27.56 ms` (25 ms readiness poll), `11.4 – 12.3 MiB` RSS | Push-ready binary `CELLRPC1`: **`0.80 – 0.90 ms` `p50`**, **`44 – 48 KiB` daemon RSS** | **`30x – 34.5x` faster RPC, `270x` lower guest RAM** |

---

## 3. How `uses` Capability Rows Synthesize Cell Policy (`ir.SandboxReceipt`)

When a Kuda program is compiled via `emit/c23`, `ir.BuildReceipt` (`ir/receipt.go`) inspects every function's `uses` row and records the exact `SynthesizedSandbox` policy in `.kdreceipt.json`:

```kuda
pkg demo::hello_cell;

@wire(size=152, align=8)
struct CellbinProbe {
    magic:         [8]u8 = b"CELLBIN\x01",
    version:       u32le = 1,
    flags:         u32le,
    alignment:     u64le = 4KiB,
    manifest_off:  u64le,
    manifest_len:  u64le,
    toc_off:       u64le,
    toc_size:      u64le,
    entry_count:   u64le,
    payload_off:   u64le,
    payload_len:   u64le,
    unpacked_size: u64le,
    merkle_root:   [32]u8,
    base_abi_hash: [32]u8,
}

@assert_fact(allocates == none)
fn main() -> i32 uses /fs/workspace:ro, /clock:ro {
    let budget: Bytes = 64KiB;
    let limit: Duration = 10ms;
    if @sizeof(CellbinProbe) != 152 {
        return 1;
    }
    return 0;
}
```

From `uses /fs/workspace:ro, /clock:ro` (notice `/net` is **absent** and `:rw` is **absent**!):
1. **Namespace Flags**: `cellrun` configures `CLONE_NEWUSER | CLONE_NEWNS | CLONE_NEWPID | CLONE_NEWNET | CLONE_NEWUTS | CLONE_NEWIPC` (`NetworkPolicy{Mode: "none"}`).
2. **Landlock Ruleset**: Grants read/execute on the immutable cell root and `/workspace` (`ReadOnlyPaths: ["/fs/workspace"]`, `ReadWritePaths: []`), denying writes everywhere outside `/dev/null`.
3. **Seccomp-BPF Filter**: Installs the 52-instruction cBPF filter denying `socket(AF_INET)`, `socket(AF_INET6)`, `socket(AF_PACKET)`, post-pivot `mount`/`umount2`/`pivot_root`/`open_tree`, `ptrace`, `bpf`, `userfaultfd`, `perf_event_open`, `kexec_load`, and `io_uring_setup`.
4. **9P2000.L Synthetic Capabilities (`cap9p`)**: When a program declares `uses /cap/net:ro` or deterministic `/clock:ro`, `cellrun` attaches an `AF_UNIX` `cap9p` descriptor serving `/clock`, `/ctl`, `/env`, `/net/allowlist` (enforcing `cells/gateway.go` loopback/RFC1918/CGNAT `100.64.0.0/10` blocks), and zero-copy `/pkg/*` entries directly from `CELLBIN\x01` `mmap` pages.
