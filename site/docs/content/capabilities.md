# Capabilities

[[toc]]

The words after `uses` say what a function may touch. They are its capabilities: a path that names a resource, and a mode that says how the function may use it. As of `v0.26.0` (`#715`), **every non-hidden function — exported or private — and every callback** must declare its minimal `uses` rows, and `main` must cover everything the whole program reaches.

```kuda
pkg main

func area(w: f64, h: f64) -> f64 {
    return w * h
}

func save(path: str, text: str) -> !usize uses /fs:rw {
    return fs.write_file(path, text.bytes())
}

func main() uses /fs:rw, /io/stdout:wo {
    println("area {}", area(3.0, 4.5))
    println("wrote {} bytes", save("note.txt", "hello") ?? 0)
}
```

```text
area 13.500000
wrote 5 bytes
```

Every missing entry on `main`, on a private helper, on an exported function, or on a callback stops the build with `KD4201`:

- `area` has no `uses` row because it performs only pure arithmetic. If it calls `println`, `clock.mono_ns()`, `fs.*`, `net.*`, or `proc.*`, the build fails with `KD4201` until `area` declares that capability.
- Transitive capabilities propagate through every caller, across packages and callbacks, all the way up to `main`.
- `[capabilities] allow` in `kuda.toml` enforces a project-wide upper bound (`KD4202`), including capabilities pulled in transitively from imported packages.
- Functions decorated with `@audited_unsafe` encapsulate `/unsafe/*` capabilities explicitly so review focuses on small audited boundaries.

`kuda facts` also shows the system calls each function can reach at the machine-code level. The [specification](https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md#41-paths-and-modes) §4.1 has the full rule.

## The resources

| Path | What it covers |
| --- | --- |
| `/fs` | Files and folders: `fs.*` |
| `/net`, `/net/tcp`, `/net/udp` | Connections and servers: `net.*` |
| `/proc` | Other programs: `proc.*` |
| `/proc/fork` | A copy of your own program: `proc.fork` and `proc.try_wait` |
| `/proc/ns` | A private view of the files for the programs that you start: `rfork` |
| `/io/stdin`, `/io/stdout`, `/io/stderr` | The three standard streams, each on its own |
| `/clock` | The time and waiting: `clock.*` |
| `/env` | Environment variables: `os.env` |
| `/rand` | Random bytes from the system: `os.random` |
| `/factotum` | A program that keeps secret keys for others: `factotum.*`, which `std.factotum` uses |
| `/window`, `/audio`, `/gpu` | Windows, sound, and GPU resources: `/window:rw`, `/window:ctl`, `/audio`, `/gpu:rw`, `/gpu:ctl` |
| `/unsafe/raw` | To follow a raw pointer |

`print` and `println` need `/io/stdout:wo`. `eprint` and `eprintln` need `/io/stderr:wo`. Only the last message of a program that stops by itself needs no permission, for example after a false `assert`, a `panic` or an index out of range.

`os.random` needs `/rand:ro`. The standard library functions that draw random bytes declare it too: `tls.Connect`, the requests of `std.https`, the key functions of `std.pqc` and `std.mldsa`, `uuid.V4`, and `WriteFileAtomic` and `TempDir` of `std.fs`. A program that reaches one of them without `/rand:ro` in `main` does not build (`KD4201`).

## The modes

| Mode | Allows | Also covers |
| --- | --- | --- |
| `ro` | Reading | `stat` |
| `wo` | Writing | `stat` |
| `rw` | Reading and writing | `ro`, `wo`, `stat` |
| `exec` | Starting programs, with `/proc` | Nothing else |
| `ctl` | Everything on that path | All modes |
| `stat` | Looking at names and sizes | |
| `none` | Nothing | |

`/proc:rw` does not allow starting a program: only `exec` and `ctl` do. `proc.fork` needs `ctl`, as `/proc/fork:ctl` or `/proc:ctl`, and `rfork` needs `/proc/ns:ctl` or `/proc:ctl`. A word that is not a mode, such as `/fs:read`, is the error `KD4200`.

The functions of `fs` ask for `ro` when they only read and for `rw` when they change something. To test whether a file exists already needs `/fs:ro`.

### Paths below a path

You can be more exact: `uses /fs/etc:ro` stands for the folder `/etc`. A caller with `/fs:ro` may call that function, because `/fs` includes everything below it. `/fsx` is a different path.

A path on `main` becomes a real limit when you build with `--seal`. The kernel then refuses every file outside the folder:

```kuda
pkg main

func main() uses /fs/etc:ro, /io/stdout:wo {
    println("hosts: error {}", fs.open_ro("/etc/hosts").err)
    println("version: error {}", fs.open_ro("/proc/version").err)
}
```

```sh
kuda build --seal -o look look.kd
./look
```

```text
hosts: error 0
version: error 13
```

Error 13 means "permission denied". The folder must exist when the program starts, or the program ends with status 71.

:::warning
Without `--seal`, the part after `/fs` is only a promise between functions. The compiler compares it from caller to callee, but it does not compare it with the file that `fs.open_ro` opens. Run the program above with `kuda run`, and both errors are 0.
:::

## A limit for the whole project

`kuda.toml` holds the most that any program of the project may ask for:

```toml
[capabilities]
allow = ["/fs:ro", "/clock:ro", "/proc:exec"]
```

A function outside this list — including **transitive** capabilities reached through imported packages and dependencies — is refused with `KD4202`. An empty list allows nothing, and a project without the list has no limit. That makes every new permission visible in review: it changes `kuda.toml`.

The allowlist recognizes `/window:rw`, `/window:ctl`, and `/gpu:ctl` in addition to `/fs`, `/net`, `/proc`, `/io`, `/clock`, `/env`, `/rand`, and `/factotum`. Check the `capabilities` section of `kuda style` (`/docs/style#6-keep-dependencies-and-capabilities-local`) for keeping dependency allowlists least-privilege.

## Start another program

`proc.run` needs `/proc:exec`. It takes the program and its arguments apart from each other and uses no shell, so nothing in an argument can become a command.

```kuda
pkg main

func main() uses /proc:exec, /io/stdout:wo {
    let args: [1]str = ["-l"]
    var out: [64]u8
    var n: usize
    let status = proc.run("/usr/bin/wc", args, b"one\ntwo\n", out, &mut n, 2000) ?? -1
    print("status {}, lines {}", status, out[..n].as_str())
}
```

```text
status 0, lines 2
```

The six arguments are:

1. The path of the program.
2. Its arguments, without the name of the program itself.
3. The bytes for its standard input.
4. A buffer for its output.
5. A place for the length of the output.
6. A time limit in milliseconds.

The result is the exit status. A program that takes too long is stopped, and you get the error 110. A program that does not exist gives the status 127.

:::note
A program that you start has all the rights of your user. `/proc:exec` is therefore the widest permission that a Kuda program can have.
:::

## Make the kernel enforce it

The checks above happen when you build. `--seal` adds a check while the program runs. On Linux for amd64, it lets the kernel stop the program at any system call that the compiler did not put in:

```sh
kuda build --seal -o hello hello.kd
./hello
```

The build writes the list to `hello.seal.json`. Unless `main` declares `/fs` or a path below it with `rw` or `ctl`, the program cannot write files either.

`kuda cell-run` starts a sealed program in a sandbox of its own. The program sees only the folders that you name, and no network unless `main` declares `/net`:

```sh
kuda cell-run --ro ./data ./report
```

From Kuda code, [`std.cell`](/api/std.cell) supervises both Linux sealed workers (`Spawn`, `VerifySeal`, `Probe`, shared memory) and **pinned desktop cells** on macOS arm64 and Windows amd64 (`SpawnPinned` compares the worker executable against trusted bytes embedded with `@embed_bytes`, launching under `sandbox-exec` on macOS or an AppContainer single-process job object on Windows). See [CELLS_RUNTIME.md](https://github.com/odvcencio/kuda/blob/main/docs/CELLS_RUNTIME.md) for the exact isolation boundaries.

:::warning
A seal checks which calls a program makes, not their arguments. A program with plain `/fs:ro` may open every file that its user can read. Name a folder on `main`, or use `cell-run`, to limit the folders.
:::

[Compilation targets](/docs/targets) has more on both, and the manual has [every detail](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#seal-a-program).

## Pointers and other unsafe code

To read through a raw pointer needs `/unsafe/raw:ro` (`KD4301`). The checker knows three more paths: `/unsafe/ffi` for foreign functions, `/unsafe/mmio` for device memory, and `/unsafe/asm` for assembly. Foreign functions themselves do not build in a native program (`KD2415`). Wrap unavoidable low-level operations in small functions annotated with `@audited_unsafe` so unsafe capability boundaries stay explicit in code review and lockfile audits (`KD4306`).

## Typed handles for a resource

A `cap` block describes a resource as a small tree of files, and a `capability` lists what a holder may do with it. A `Grant` is a handle that you can pass on, narrow and take back.

```kuda no_check
// Builds with --target=native for a single file only. It prints "hello".
pkg main

capability Writer {
    write(src: []u8) -> !usize
}

cap Streams at "/io" {
    file "stdout": wo u8,
}

@entry("stdout")
impl Writer for Streams {}

func greet() -> !usize uses /io/stdout:wo {
    let parent = Streams_open_stdout_as_Writer()?
    let child: Grant<Streams, Writer> = delegate(&parent)?
    let n = child.write(b"hello\n")?
    clunk(child)
    clunk(parent)
    return n
}

func main() -> i32 uses /io/stdout:wo {
    let r = greet()
    return r.err
}
```

- `delegate(&parent)?` makes a handle with the same rights or fewer. To add a right is refused.
- `revoke(&handle)` makes a handle and all handles made from it useless.
- `clunk(handle)` gives a handle back. Each handle must be given back once.
- A handle that is no longer valid fails with error 9, "bad file descriptor".

:::note
Grants build with the single-file form of the compiler, `kuda build --target=native --platform=linux/amd64 file.kd out`. Every other build refuses them with `KD2415`. A `cap` block on its own builds everywhere.
:::

## When the build stops

| Code | Meaning |
| --- | --- |
| `KD4200` | A mode that does not exist |
| `KD4201` | A capability is missing after `uses` |
| `KD4202` | `kuda.toml` does not allow it |
| `KD4210` to `KD4215` | A `capability` or a `Grant` is used against its rules, for example to add a right |
| `KD4301` | Unsafe code without its permission |
