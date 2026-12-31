# Architectural invariants and lint rules

[[toc]]

Kuda keeps programs fast, predictable, and auditable by drawing hard boundaries where data leaves memory (GPU, browser, filesystem, and network). The four architectural watch-outs (`KD7001`–`KD7004`) describe how to cross those borders; the lint rules (`KD7010`–`KD7021`) catch dead code, style drift, deprecated APIs, and misplaced tests.

Run `kuda lint` on a file or directory, and pass `--strict` in CI:

```sh
kuda lint --strict src/
```

A finding exits with status `1`. Run `kuda explain-error KD7001` (or any code below) for inline explanations and remediation steps.

## The four architectural watch-outs (`KD7001`–`KD7004`)

The shared rule: **a capability marks a real boundary.** Cross it rarely, with bulk data or command buffers. Inside the program, stay in typed structs, slices, and arenas.

| Code | Rule | Checked by `kuda lint`? |
| --- | --- | --- |
| `KD7001` | Keep `/gpu` as a coarse command/buffer boundary | Yes (always) |
| `KD7002` | Keep `.kdm` DOM patches coarse and batched | No (legacy retired Go check; documented in `explain-error`) |
| `KD7003` | Never wrap pure in-memory data structures or compiler passes as `memfs` files | Yes (always) |
| `KD7004` | Keep `cap` schemas minimal (`<= 3` path segments, `<= 16` entries, `<= 1` `ctl`) | Yes (always) |

### `KD7001` — Batch GPU work across `/gpu`

Collect draws, dispatches, and buffer uploads in memory, then submit once outside the loop. Making `plan9.` or `p9.` calls per pixel, vertex, or tensor inside a `/gpu` loop turns crossing overhead into the bottleneck:

```kuda no_check
// Illustrative lint violation (KD7001); Fid is not lowered natively.
func Upload(fd: &mut Fid, buf: []u8, count: usize) uses /gpu:wo {
    for i in 0..count {
        let _n = plan9.write(fd, buf)
    }
}
```

Prefer accumulating a command buffer and writing it once:

```kuda no_check
// Compliant coarse GPU submission.
func Upload(fd: &mut Fid, commands: []u8) -> !usize uses /gpu:wo {
    return plan9.write(fd, commands)
}
```

[`std.selena`](/api/std.selena) and [`std.gpu`](/api/std.gpu) follow this pattern: `selena.Dispatch` and `selena.Draw` append commands into caller-owned buffers and submit them together.

### `KD7002` — One DOM patch batch per event

Interactive components should finish computing their next state in locals/globals and emit at most one fused 24-byte `GSXM` diff per handler dispatch across `/dom/<island>/patches`, avoiding torn intermediate frames and repeated WASM-to-JS crossings. `kuda lint` does not report `KD7002` today (the check lived in the retired Go markup compiler); `kuda explain-error KD7002` preserves the contract.

### `KD7003` — Keep pure data in memory, not `memfs`

Use structs, slices, and `arena` blocks for compiler passes, caches, and tensors. Reserve `memfs` for tests, sandboxing, and genuine `rfork` boundary substitution. `kuda lint` flags `memfs.` calls inside any function that has no `uses` row:

```kuda no_check
// Illustrative lint violation (KD7003); memfs is not lowered natively.
func Pass(x: i64) {
    let _f = memfs.faulty(x as u64)
}
```

### `KD7004` — Keep `cap` schemas minimal

A `cap` declaration defines a small, auditable Plan 9 capability interface:

```kuda no_check
// Valid cap schema: 2 entries, 0 ctl files, 2 path segments.
cap WalStore at "/fs/wal" {
    file "active": rw u64,
    file "meta": ro u64,
}
```

`kuda lint` rejects a `cap` block if it has:

- More than `16` entries,
- More than `1` `ctl` entry, or
- A path deeper than `3` segments (counting the segments after `at`).

Split oversized schemas along trust boundaries.

## General and `--strict` lint rules (`KD7010`–`KD7021`)

All rules live in [`kudac/lint.kd`](https://github.com/odvcencio/kuda/blob/main/kudac/lint.kd) and are described offline by `kuda explain-error`. Unused **imports** are not lint findings — `kuda check` rejects them directly as error `KD2050`.

| Code | Rule | When reported | Notes |
| --- | --- | --- | --- |
| `KD7010` | Unused local variable | Always | Prefix intentionally discarded bindings with `_` |
| `KD7011` | Dead branch or unreachable loop | Always | Flags `if true`, `if false`, `while false` |
| `KD7012` | Unbudgeted disk write in public function | Not reported today | Catalog entry only (`@budget(disk_write = ...)`) |
| `KD7013` | Unverified `.kdm` `@island` component | Not reported today | Catalog entry only (see [Kuda Markup](/docs/kuda-markup)) |
| `KD7014` | Unused import or imported item | Not reported today | Replaced by `kuda check` error `KD2050` |
| `KD7015` | Assignment repeats its target (`x = x + y`) | `--strict` | Use compound ops (`x += y`); covers `+ - * / % \| & ^`, plus `<<` and `>>` with decimal literals. Skips targets with calls such as `a[next()]` |
| `KD7016` | `module` used as package clause | `--strict` | Write `pkg name` |
| `KD7017` | `{name}` inside a non-print string | `--strict` | Interpolation only expands in `print`/`println`/`eprint`/`eprintln`/`format`/`assert`/`panic`; flags `{name}` when `name` is in scope |
| `KD7018` | Call to `@deprecated("...")` function or method | Always (warns; fails under `--strict`) | Skipped inside same-package `test` blocks so compatibility tests stay quiet; also emitted by `lint --json` |
| `KD7019` | Redundant zero initializer on typed scalar (`var x: T = 0`, `= 0.0`, `= false`) | `--strict` | Write `var x: T`; untyped `var x = 0` is allowed |
| `KD7020` | `func main()` inside `*_test.kd` | Always | Use named `test "..."` blocks in `*_test.kd` instead |
| `KD7021` | `verify` block inside `*_test.kd` | Always | Directory `kuda verify` skips `*_test.kd`; move `verify` blocks beside production code or into `*_verify.kd` |

:::tip
`kuda lint --json <path>` emits structured findings including `KD7018` deprecation messages. Note that `kuda check --json`, `kuda verify`, `kuda build`, and `kuda run` do not emit `KD7018`.
:::

## Clean examples that pass `kuda lint --strict`

Here is a small idiomatic function using zero-init declarations (`KD7019`), compound assignment (`KD7015`), and `pkg` (`KD7016`):

```kuda
pkg main

func sum_scaled(xs: []i64, factor: i64) -> i64 {
    var total: i64
    for x in xs {
        total += x * factor
    }
    return total
}

func main() uses /io/stdout:wo {
    let data: [4]i64 = [1, 2, 3, 4]
    println("total = {}", sum_scaled(data[..], 3))
}
```

```text
total = 30
```

See [Idiomatic Kuda](/docs/idioms), [Diagnostics](/docs/diagnostics), and [docs/ARCHITECTURE_INVARIANTS.md](https://github.com/odvcencio/kuda/blob/main/docs/ARCHITECTURE_INVARIANTS.md) for the complete reference.
