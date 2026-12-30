# Design rules

These are the rules that keep Kuda code fast and easy to read at its borders: the GPU, the browser, files and the network. This page is for people who write libraries or change the compiler. Each rule says why it exists and whether `kuda lint` checks it.

The idea behind all four: a capability marks a real border, where data leaves the program. Cross it rarely, with a lot of data at once. Inside the program, use plain types.

## Send work to the GPU in batches (`KD7001`)

Collect the commands and data of a frame in memory, and pass them across `/gpu` in one call. Do not make a call for each pixel, vertex or tensor inside a loop, because each crossing costs far more than the work that it carries.

`kuda lint` reports a `plan9.` or `p9.` call inside a loop of a function that uses `/gpu`:

```kuda
func Upload(fd: &mut Fid, buf: []u8, count: usize) uses /gpu:wo {
    for i in 0..count {
        let _n = plan9.write(fd, buf)
    }
}
```

```text
$ kuda lint upload.kd
upload.kd:3:18: KD7001 at byte 107: GPU I/O inside a loop: batch the commands
```

Build the whole command stream first and write it once:

```kuda
func Upload(fd: &mut Fid, commands: []u8) -> !usize uses /gpu:wo {
    return plan9.write(fd, commands)
}
```

`std.selena` works this way: `selena.Dispatch` and `selena.Draw` append commands to a buffer that you own. The native compiler does not compile the type `Fid` yet, so these two functions pass `kuda check` for a file but cannot be part of a native program.

## Update the page once per event (`KD7002`)

An interactive component should compute its whole new state first and then send one update to the page. Several small updates make the page show states that never existed, and each one costs a call from WebAssembly to JavaScript.

`kuda lint` does not check this rule. `kuda explain-error KD7002` still describes it, but the check belonged to the markup compiler of the retired Go-based toolchain.

## Do not turn data in memory into files (`KD7003`)

Use typed structs, slices and arenas inside a program. Do not model a compiler pass, a tensor or a cache as a tree of files: paths and byte streams hide the types from the checker and add copying. `memfs`, a file system in memory, is for tests and for replacing a real border.

`kuda lint` reports a `memfs.` call in a function that has no `uses` row:

```kuda
func Pass(x: i64) {
    let _f = memfs.faulty(x as u64)
}
```

```text
$ kuda lint pass.kd
pass.kd:2:14: KD7003 at byte 33: function without uses performs I/O
```

The native compiler does not compile `memfs` yet.

## Keep capability schemas small (`KD7004`)

A `cap` block describes the files that a capability offers. A small one can be read at a glance and checked by hand.

```kuda
cap WalStore at "/fs/wal" {
    file "active": rw u64,
    file "meta": ro u64,
}
```

`kuda lint` reports a block with more than 16 entries, with more than one `ctl` entry, or with a path of more than three parts, counted with the path after `at`. Split a larger one along lines of trust.

## What `kuda lint` checks

`kuda lint <file.kd>` reads one file, and `kuda lint <folder>` each `.kd` file in a folder and the folders below it. `kuda explain-error <code>` describes a code.

| Code | It reports | When |
| --- | --- | --- |
| `KD7001` | GPU I/O inside a loop | always |
| `KD7003` | `memfs` in a function without `uses` | always |
| `KD7004` | A `cap` block that is too large or too deep | always |
| `KD7010` | A local variable that nothing uses. A name that starts with `_` is allowed. | always |
| `KD7011` | A branch or loop that never runs, such as `if false` | always |
| `KD7015` | `x = x + y`, where `x += y` is shorter | with `--strict` |
| `KD7016` | `module` in place of `pkg` | with `--strict` |
| `KD7017` | `{name}` in a text that is not printed, so it stays as it is | with `--strict` |
| `KD7018` | A call of a function marked `@deprecated` | always (skipped in same-package `test` blocks), fails with `--strict` |
| `KD7019` | `var x: T = 0`, `= 0.0`, or `= false` on an explicit scalar type | with `--strict` |

A finding ends the command with status 1. An import that nothing uses is an error of `kuda check` (`KD2050`), not a lint finding.

These codes are described by `kuda explain-error`, but no command reports them today: `KD7002`, `KD7012`, `KD7013` and `KD7014`.
