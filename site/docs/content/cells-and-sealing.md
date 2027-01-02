# Cells, sealing, and sandboxing

[[toc]]

Kuda enforces capability declarations (`uses /fs:ro`, `/net:rw`, and so on) at compile time, and carries those same declarations into the compiled binary. With `--seal`, Linux executables lock themselves down with seccomp-BPF and Landlock before `main` does real work. With `kuda cell-run`, you launch a sealed binary inside a Linux user/mount/IPC/UTS namespace sandbox that exposes only the directories you grant. From Kuda code, [`std.cell`](/api/std.cell) supervises sealed Linux workers as well as pinned desktop workers on macOS and Windows.

See [Capabilities](/docs/capabilities) for the compile-time `uses` rules and [Services cookbook](/docs/cookbook-services) for a full service example.

## Build a sealed Linux binary

Save this file-copy utility as `copy.kd`:

```kuda
pkg main

func copy(from: str, to: str) -> !usize uses /fs:rw {
    arena scratch(1MiB) {
        let data = fs.read_file(scratch, from)?
        return fs.write_file(to, data)?
    }
}

func main() -> i32 uses /fs:rw, /io/stdout:wo, /io/stderr:wo {
    guard os.argc() == 3 else {
        eprintln("usage: copy <from> <to>")
        return 2
    }
    let done = copy(os.argv(1), os.argv(2))
    if done.err != 0 {
        eprintln("cannot copy: error {}", done.err)
        return 1
    }
    println("copied {} bytes", done.val)
    return 0
}
```

Compile with `--seal`:

```sh
kuda build --seal -o copy copy.kd
```

`--seal` embeds the binary's syscall allowlist and the `uses` row of `main` inside the `.kuda.seal` ELF section and writes a readable `copy.seal.json` sidecar next to the binary. On Linux startup, the runtime installs a seccomp-BPF filter before running user code; any disallowed syscall terminates the process immediately with signal `SIGSYS` (exit status `159`).

## Restrict paths and syscalls at build time

When a binary always accesses fixed paths or should never invoke certain Linux syscalls, tighten the seal at build time:

| Flag | Effect |
| --- | --- |
| `--seal` | Embeds the syscall allowlist and `main`'s `uses` row; installs seccomp-BPF and read-only FS restriction when `/fs:rw` or `/fs:ctl` is absent |
| `--seal-ro=<path>` | Repeatable absolute path that the sealed binary may read via Landlock (fails with `EACCES` outside) |
| `--seal-rw=<path>` | Repeatable absolute path that the sealed binary may read and write via Landlock |
| `--seal-deny=<name,...>` | Removes specific Linux syscall names from the allowlist (e.g., `--seal-deny=rename,unlink`); unknown names fail the build with status `2` |
| `--seal=strict` | Tightens the seal policy for strict auditing workflows (paired with `--facts` and `--sign-key`) |

```sh
kuda build --seal \
  --seal-ro="$PWD/in" \
  --seal-rw="$PWD/out" \
  --seal-deny=rename,unlink \
  -o copy copy.kd
```

Running `./copy /etc/passwd "$PWD/out/x"` now fails with error `13` (`EACCES`) even without `kuda cell-run`, because Landlock denies access outside the pinned paths.

:::note
A seccomp filter checks syscall **numbers**, not path arguments. Use `--seal-ro`/`--seal-rw` or `kuda cell-run` to confine filesystem access to specific directories.
:::

## Run in a namespace sandbox with `kuda cell-run`

`kuda cell-run` starts a `--seal` Linux/amd64 executable inside a fresh namespace sandbox derived directly from its embedded `uses` row:

```sh
kuda cell-run --ro in --rw out ./copy in/today.csv out/copy.csv
```

```text
copied 12 bytes
```

Attempts outside the granted directories fail inside the sandbox:

- Writing to a `--ro` directory fails with error `30` (`EROFS`).
- Reading `/etc/passwd` fails with error `2` (`ENOENT`) because the rest of the host filesystem is not mounted.
- Passing `--rw out` to a binary whose `main` lacks `/fs:rw` is refused before launch with status `2`.
- Passing a binary compiled without `--seal` is refused because its capabilities are unknown.

| `main` declares | Inside `kuda cell-run` |
| --- | --- |
| nothing | Only its own binary, stdout, and stderr |
| `/fs:ro` | Read-only bind mounts from `--ro` |
| `/fs:rw` or `/fs:ctl` | Read-write bind mounts from `--rw` (plus `--ro`) |
| any `/net` capability | Host network (without `/net`, network is isolated) |
| `/env:ro` | Command environment (otherwise empty) |
| `/io/stdin:ro` | Command stdin (otherwise empty) |

:::warning
`kuda cell-run` does **not** mount X11 or GPU devices. In `kuda.toml`, `[capabilities] allow` recognizes `/window:rw`, `/window:ctl`, `/gpu:rw`, and `/gpu:ctl` (enforced transitively by `KD4202`). Linux `--direct-display` builds (requiring `/window:rw` and `/gpu:rw`) talk directly to `VK_KHR_display` or `VK_EXT_headless_surface` without a display server.
:::

### Exit statuses and sandbox limits

| Exit status | Meaning |
| --- | --- |
| Program status | The sandboxed process ran and exited normally |
| `2` | `cell-run` refused a flag, directory, or unsealed/over-privileged binary |
| `71` | Sandbox setup failed (missing user namespaces or Landlock v3 on Linux `< 6.2`); pass `--allow-weaker` only when you explicitly accept reduced isolation |
| `124` | `--timeout=<ms>` elapsed |
| `159` | Kernel killed the process (`SIGSYS`) for a syscall outside its allowlist |

Keep three operational limits in mind:

1. **Network is all-or-nothing.** Any `/net` capability grants the host network namespace, including loopback services.
2. **Resource caps.** Address space is capped at 2 GiB and open files at 1,024; disk space is not capped.
3. **A seal is not a signature.** Anyone who can overwrite the executable can rewrite `.kuda.seal`. Pair sealing with ML-DSA-65 signed receipts below.
4. Programs with `/proc:exec` cannot spawn child processes inside `kuda cell-run`.

## ML-DSA-65 signed receipts and `verify-receipt`

Attach post-quantum ML-DSA-65 provenance, measured facts (`--facts`), and an optional proof verdict (`--proof`, either `kuda verify --json` or an LRAT `"VERIFIED"` / `"VERIFIED UNSAT"` JSON) during the build so deployers can verify every artifact offline against a pinned public key before running the binary:

```sh
kuda verify --strict --json service.kd > service.verify.json
kuda build --seal=strict --facts --proof=service.verify.json --sign-key="$SIGNING_KEY" -o service service.kd
kuda verify-receipt --require-signed --pubkey "$TRUSTED_PUBLIC_KEY" --require-facts --require-proof service
```

`kuda verify-receipt` checks that:

- The ELF binary and its embedded `.kuda.seal` receipt agree.
- With `--require-signed --pubkey`, the ML-DSA-65 signature verifies against the pinned trusted key (without `--pubkey`, it checks against an embedded key or reports unsigned state, which does not authenticate the signer).
- With `--require-facts`, `service.facts.json` (verified as a regular file via `/proc/self/fd/<fd>` `(dev, ino)` identity, 16 MiB cap) matches the digest embedded in the receipt.
- With `--require-proof` (or `--proof <path>`), `service.proof.json` (verified as a regular file via `/proc/self/fd/<fd>` `(dev, ino)` identity, 4 MiB cap) passes strict RFC 8259 JSON verdict checks and matches `proof_sha256` embedded in the receipt. This confirms the supplied verdict matches the signed digest and passed; it does not independently prove that the verdict was generated from the executable's source.
- Optional `--require-ct` and `--require-rt` flags require at least one annotated `@constant_time` or `@realtime` function in the binary.
- `--json` emits machine-readable output (`proof_sha256`, `proof_verified`; recursive call graphs report `"unbounded"` for `max_stack_bytes`).

For an end-to-end LRAT proof checker built with `--seal=strict --facts` (`17,104 B` ELF, `218.65 MB/s` streaming throughput, `4,728 KiB` peak RSS, `65,540 / 262,144` live clauses with `--stats`), see [`examples/lrat/README.md`](https://github.com/odvcencio/kuda/blob/main/examples/lrat/README.md) and [Fast builds & distribution](/docs/fast-builds-and-distribution). Builds use binary-last 4-file staging (`.proof.json` → `.facts.json` → `.seal.json` → binary) with rollback on detected errors; an abrupt interruption mid-rename can still leave mismatched sidecars.

## Supervise workers from Kuda with `std.cell`

[`std.cell`](/api/std.cell) lets a supervisor launch and communicate with isolated workers over framed pipes:

- **Linux sealed workers:** `Spawn`, `VerifySeal`, `Probe`, `ShmCreate`, and `ShmAttach` enforce the ELF `.kuda.seal` and namespace contracts.
- **Pinned desktop workers (macOS arm64 & Windows amd64):** `SpawnPinned` compares the installed worker binary against embedded trusted bytes (`@embed_bytes`) before launch, preventing tampered worker binaries from executing.

```sh
kuda build --platform=windows/amd64 -o worker.exe worker.kd
kuda build --platform=windows/amd64 --embed worker=worker.exe -o supervisor.exe supervisor.kd
```

```kuda no_check
// Requires --embed worker=worker.exe on macOS arm64 or Windows amd64.
pkg main

import std.cell

func launch(path: str) -> i32 uses /fs:ro, /proc:exec {
    var config: cell.CellConfig
    config.binary_path = path
    config.shm_fd = -1
    var worker = cell.SpawnPinned(config, @embed_bytes("worker"))
    guard worker.err == 0 else {
        return 1
    }
    defer cell.Close(&mut worker.val)
    // Exchange messages with cell.WriteFrame / cell.ReadFrame;
    // workers use cell.ReadFrameStdio / cell.WriteFrameStdio.
    return 0
}
```

- **macOS (`sandbox-exec`):** Launches via `posix_spawn` with an empty environment, two explicit pipe actions, and a deny-by-default sandbox profile allowing only the worker image, system libraries, system queries, and root directory metadata.
- **Windows (AppContainer):** Creates a per-launch AppContainer profile inside a single-process job object that terminates the worker on handle close and removes the profile on normal teardown. Only system/profile directory variables are passed.
- `allow_net` enables outbound IP on macOS or `internetClient` on Windows. Extra CLI arguments, filesystem grants, shared memory, inherited environment, and weaker-isolation flags are rejected before launch.
- Because byte comparison and OS launch are separate path operations, keep both executables in directories not writable by untrusted users.

See [docs/CELLS_RUNTIME.md](https://github.com/odvcencio/kuda/blob/main/docs/CELLS_RUNTIME.md) for the complete host verification steps (`scripts/testdata/desktop_cell.kd`). Note that Windows builds do not support `--seal`, `--tape`, `--facts`, `--instrument`, `--pprof`, or `--io=uring`.
