# Architectural Invariants & the Four Watch-Outs (`KD7001`–`KD7004`)

Plan 9 namespaces, 9P-style capability handles, and freestanding WebAssembly are extraordinarily clean when placed at **real trust and hardware boundaries** — and disastrously slow or complex when forced inside tight inner loops or pure algorithms.

This document codifies Kuda's four permanent architectural watch-outs, mechanically enforced by `kuda lint` (`lint/`) and `lint/arch_guard_test.go` (`AuditRepoArchitecture`).

---

## 1. `KD7001` — Keep `/gpu` as a Coarse Command/Buffer Boundary

**Rule**: Pass bulk buffers and `FrameGraph` command streams across `/gpu`. Never perform element-wise, per-pixel, or per-tensor 9P I/O inside loops.

**Why**: Crossing a capability/IPC boundary (9P2000.L, WebGPU host call, Vulkan command submission, or JS `Fid` slab) costs hundreds of nanoseconds to microseconds per call. Uploading a 64 KiB `UniformSlab` or submitting one batched command stream amortizes that cost across millions of FLOPs; writing one `vec4f` or pixel at a time stalls both CPU and GPU pipelines.

**Don't (`KD7001` violation)**:

```kuda
fn upload_per_item(fd: &mut Fid, buf: []u8, count: usize) uses /gpu:wo {
    for i in 0..count {
        let _n = p9::write(fd, buf);
    }
}
```

**Do (coarse batched upload outside the loop)**:

```kuda
fn upload_batch(fd: &mut Fid, cmd_stream: []u8) -> !usize uses /gpu:wo {
    return p9::write(fd, cmd_stream);
}
```

In `x/scene3d.kd` (and the app-layer 3D/web framework in [`odvcencio/shimu`](https://github.com/odvcencio/shimu)), all per-frame work packs into aligned `UniformSlab` buffers and a single `FrameGraph` binary command stream before one `/gpu` submit.

---

## 2. `KD7002` — Keep `.kdm` DOM Patches Coarse and Batched

**Rule**: Keep all `signal`, `derived`, and state-machine logic inside pure WASM locals/globals and emit **at most one fused 24-byte `GSXM` diff per event dispatch** across `/dom/<island>/patches`.

**Why**: Each WASM-to-JS boundary crossing pays ABI marshaling and DOM scheduler overhead. Emitting one `p9.write` per updated field turns a single button click into N host calls and intermediate inconsistent DOM states. Fusing all dirty bindings into a single atomic `GSXM` frame keeps interactive `@island` bundles tiny (`Counter.wasm` `906 B`, verified `Checkout.wasm` `1,277 B`) and updates live DOM `textContent` cleanly in one pass (`0` `innerHTML`, `0` leaked `Fid`s).

**Don't (chatty multi-write mental model)**: Calling `p9.write` separately after updating `step`, again after `locked`, and again after `items` inside one `submit` dispatch (`> 1` `/dom/.../patches` writes per handler).

**Do (single fused state update & single `GSXM` frame per event)**:

```kdm
package demo;

@island component Counter(initial: i64) uses /dom/counter:rw {
  signal count: i64 = initial;
  derived doubled: i64 = count * 2;

  fn increment() {
    count = count + 1;
  }

  <div class="counter">
    <output>{count}</output>
    <span>{doubled}</span>
    <button type="button" @click={increment}>+</button>
  </div>
}
```

`kdm/client.go` computes `count` and `doubled` inside freestanding WASM32 globals, packs both binding diffs into one arena-allocated `GSXM` buffer, and executes exactly one `p9.write` before `defer clunk` unwinds.

---

## 3. `KD7003` — Never Wrap Pure In-Memory Data Structures or Compiler Passes as Synthetic Files

**Rule**: Use `memfs` strictly for **testing**, **sandboxing**, and **genuine `rfork` boundary substitution**. Never design internal algorithms, AST/MIR passes, tensor kernels, or self-hosted compiler stages around synthetic file hierarchies.

**Why**: Turning in-memory graphs into string paths and `read`/`write` streams destroys static typing, defeats `ArenaDepth` escape checking, obscures data flow from optimizers (`ir/opt.go`, `ftlc -O3`), and creates unnecessary serialization overhead. Plan 9 shines where a process meets the outside world (`/fs`, `/net`, `/clock`, `/dom`, `/gpu`) — inside memory, typed structs, slices, `arena` bump allocators, and 4-byte `Idx<T>` slabs are faster, simpler, and statically verified.

**Don't (`KD7003` violation)**:

```kuda
fn bad_pure_pass(x: i64) {
    let _f = memfs::faulty(x as u64);
}
```

**Do (pure typed in-memory arenas and slices)**:

```kuda
fn pure_pass(xs: []mut i64) -> i64 {
    var acc: i64 = 0;
    for i in 0..xs.len {
        acc = acc + xs[i];
    }
    return acc;
}
```

Kuda's own `ir/`, `frontend/`, `stdlib/sci.kd`, `x/turboquant.kd`, and `selfhost/compiler.kd` contain zero `memfs` usage.

---

## 4. `KD7004` — Keep `cap` Schemas Minimal

**Rule**: Expose small, stable **7-verb** Plan 9 capability interfaces (`open`/`walk`, `read`, `write`, `ctl`, `stat`, `watch`, `clunk`) with shallow paths (`<= 3` segments) and bounded entry counts (`<= 16` entries per `cap` block).

**Why**: Deep virtual hierarchies and proliferating bespoke `ctl` sub-protocols recreate the very API sprawl that Plan 9 eliminated. Minimal `cap` schemas make `uses /path:mode` rows immediately readable to humans, easy for agents to audit, trivial to enforce via Landlock/Seccomp/browser `allowedCaps`, and stable across compiler versions.

**Do (compact, shallow 7-verb schema)**:

```kuda
cap WalStore at "/fs/wal" {
    file "active": rw u64,
    file "meta": ro u64,
}
```

Avoid >16 entries in a single `cap` declaration or nested paths deeper than three segments; split genuinely independent trust domains into separate minimal `cap` blocks instead.

---

## 5. Additional Code-Quality Lints (`KD7010`–`KD7018`) & Enforcement

| Code | Rule |
|---|---|
| `KD7001` | Coarse `/gpu` boundary (no per-element `p9::read`/`p9::write` in loops) |
| `KD7002` | Coarse batched `.kdm` DOM patches (`<= 1` `p9.write` to `/dom/.../patches` per handler) |
| `KD7003` | No `memfs::*` / `p9::*` inside pure algorithmic functions or core packages |
| `KD7004` | Minimal 7-verb `cap` schemas (`<= 16` entries, `<= 3` path segments) |
| `KD7010` | Unused local variable (ignoring `_`-prefixed names) |
| `KD7011` | Dead constant branch (`if true`, `if false`, `while false`) |
| `KD7012` | `fs::write_file` in `fn` without `@budget(disk_write=...)` or `disk::set_write_budget` |
| `KD7013` | `.kdm` `@island` with `signal`s lacking `@invariant` or `@eventually` specs |
| `KD7014` | Unused `import` declaration |
| `KD7015` | Self-assignment with a compound form (`x = x + y`; write `x += y`). Self-hosted linter, `--strict` only |
| `KD7016` | `module` used as the package clause (write `pkg`). Self-hosted linter, `--strict` only |
| `KD7017` | `{name}` in a string outside a print call, where `name` is a parameter or local. Self-hosted linter, `--strict` only |
| `KD7018` | Call of a function marked `@deprecated`. Self-hosted linter and `kuda check <dir>`; fails only under `--strict` |

`KD7015`, `KD7016` and `KD7017` ask for one spelling where the language accepts
several. The self-hosted linter reports them only with `kuda lint --strict
<file.kd>`. Plain `kuda lint` keeps the same findings as the Go linter's
`--strict` mode, which does not have these rules.

Run `kuda lint <path>` in CI and locally; `lint/arch_guard_test.go` (`AuditRepoArchitecture`) continuously verifies Kuda's own repository against `KD7001`–`KD7004`.

See [`SPEC.md`](SPEC.md), [`KUDA_MARKUP.md`](KUDA_MARKUP.md), and [`MULTIPLATFORM_AND_CONCURRENCY.md`](MULTIPLATFORM_AND_CONCURRENCY.md).
