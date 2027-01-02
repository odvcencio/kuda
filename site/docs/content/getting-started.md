# Getting started

[[toc]]

Kuda is a language for programs that you want small, fast and easy to reason about: servers, command-line tools, numeric code and graphics. In this chapter you install it, write a program, run a script and start a project.

Here is a whole program:

```kuda
pkg main

func main() uses /io/stdout:wo {
    println("hello, kuda")
}
```

```text
hello, kuda
```

`uses /io/stdout:wo` says that the program may write to standard output. The words after `uses` on `main` name everything that the program may touch, and the compiler checks that nothing is missing. Leave that part out, and the program does not build:

```text
hello.kd:4 near '(': KD4201 missing capability: main needs /io (stdout) in uses
```

## Install Kuda

Kuda is one static program, `kuda` (`18,020,850` bytes on `linux/amd64`, ~`18.0 MB`), with all **62** embedded `std.*` modules built in. It needs no C compiler, linker, assembler, or Go. Release archives ship for all four native hosts:

- **Linux:** `kuda-selfhost-linux-amd64.tar.gz`, `kuda-selfhost-linux-arm64.tar.gz` (plus Debian/Ubuntu `kuda_0.26.0_{amd64,arm64}.deb` via `scripts/package_dist.kd`)
- **macOS (Apple Silicon):** `kuda-selfhost-darwin-arm64.tar.gz`
- **Windows (`x64`):** `kuda-selfhost-windows-amd64.zip` (pure-Kuda PKZIP archive) and `kuda-selfhost-windows-amd64.tar.gz`
- **Package manifests & container:** Homebrew formula (`packaging/homebrew/kuda.rb`), WinGet 1.6 (`packaging/winget/M31Labs.Kuda*.yaml`, `InstallerType: zip`), and minimal `FROM scratch` Docker image (`packaging/docker/Dockerfile.scratch`)

1. Download the archive and the `.sha256` file beside it from the [releases page](https://github.com/odvcencio/kuda/releases).
2. Check the archive with `sha256sum`.
3. Unpack it and go to its folder.
4. Check the files in it.
5. Put the folder `bin` on your `PATH`.
6. Check that the compiler starts.

```sh
sha256sum -c kuda-selfhost-linux-amd64.tar.gz.sha256
tar -xzf kuda-selfhost-linux-amd64.tar.gz
cd kuda-selfhost-linux-amd64
sha256sum -c SHA256SUMS
export PATH="$PWD/bin:$PATH"
kuda version
kuda doctor
```

`kuda doctor` shows the version, the platform, the folder for downloaded modules and whether `git` is there.

:::tip
You can also copy `bin/kuda` alone to a folder that is on your `PATH`. The standard library is inside the program. For Debian/Ubuntu, install the `.deb` with `sudo dpkg -i kuda_0.26.1_amd64.deb`. See [Fast builds & distribution](/docs/fast-builds-and-distribution) for `Dockerfile.scratch`, Homebrew, WinGet 1.6, and current external tap/code-signing status.
:::

## Write your first program

Save the program from the top of this page as `hello.kd`, then run it and build it:

```sh
kuda run hello.kd
kuda build -o hello hello.kd
./hello
wc -c hello
```

```text
hello, kuda
hello, kuda
730 hello
```

The built program is one static file for Linux (`730` bytes in `v0.26.0`; `bench/flagship`'s `println("hello")` measures `730 B` and `159.86 us` median warm launch). It loads no libraries, not even the C library. To build for another system, add `--platform`, for example `--platform=darwin/arm64`. [Compilation targets](/docs/targets) lists all of them.

## Write a script

A script is a file that you start by its name. Its first line names the program that runs it:

```text
#!/usr/bin/env -S kuda run
```

Save that line as `greet.kd`, and put this program below it. A script needs no `pkg` line.

```kuda no_check
func main() uses /io/stdout:wo {
    if os.argc() < 2 {
        println("usage: greet.kd <name>")
        return
    }
    println("hello, {}", os.argv(1))
}
```

```sh
chmod +x greet.kd
./greet.kd Ada
```

```text
hello, Ada
```

`kuda run` compiles the script in memory each time and then starts it. There is no cache to clear.

### Read standard input

This script counts lines, like `wc -l`. An arena is a block of memory with a size that you choose. Kuda frees it at the end of the block.

```kuda no_check
func main() uses /io/stdin:ro, /io/stdout:wo {
    var lines = 0
    arena scratch(64KiB) {
        let text = io.read_stdin(scratch)
        for b in text {
            if b == 10 {
                lines += 1
            }
        }
        println("{} lines, {} bytes", lines, text.len)
    }
}
```

```sh
printf 'one\ntwo\n' | kuda run lines.kd
```

```text
2 lines, 8 bytes
```

### Start another program

`proc.run` starts a program without a shell, so a space or a `$` in an argument has no special meaning. It needs the permission `/proc:exec`.

```kuda no_check
func main() uses /proc:exec, /io/stdout:wo {
    let args: [1]str = ["from echo"]
    var out: [256]u8
    var n: usize
    let status = proc.run("/bin/echo", args, b"", out, &mut n, 2000) ?? -1
    print("status {}: {}", status, out[0..n].as_str())
}
```

```text
status 0: from echo
```

The arguments are the program, its arguments, its standard input, a buffer for its output, a place for the length of the output, and a time limit in milliseconds.

## Start a project

`kuda new` makes a folder with a manifest and a program:

```sh
kuda new hello
cd hello
kuda run .
```

```text
created kuda project "hello" in hello
hello from kuda
```

`kuda init` does the same in the folder where you are. The manifest is `kuda.toml`:

```toml
[package]
name = "hello"
version = "0.1.0"
edition = "2026"

[capabilities]
allow = ["/io/stdout:wo"]
```

The list `allow` is an upper limit for the whole project. A program that needs more is refused with `KD4202`. When you give your program a new permission, add it here too.

One folder is one package:

- All files of a folder start with the same `pkg` line. A different name is the error `KD5005`.
- A name that starts with a capital letter, such as `ReadFrame`, can be used from other packages. Any other name is private to its folder.
- A folder called `internal` can only be imported from inside the folder that holds it (`KD5004`).
- Files that end in `_test.kd` hold tests. `kuda build` skips them.

### Add a test

Save this as `math_test.kd` next to `main.kd`, and run `kuda test .`:

```kuda
pkg main

test "two and two" {
    assert(2 + 2 == 4)
}
```

```text
PASS two and two
tests=1 passed=1 failed=0
```

### Add a dependency

Name a module and its version in `kuda.toml`, and let `kuda get` fetch it:

```toml
[dependencies]
deltadb = "github.com/odvcencio/deltadb@v0.5.0"
```

```sh
kuda get
```

Builds never use the network. They read the module from the cache and stop with `KD5014` if it is not there. [Commands and editors](/docs/tooling) covers local copies, private modules and the lock file.

## The daily loop

| Command | What it does |
| --- | --- |
| `kuda fmt main.kd` | Print the file in the standard format |
| `kuda fmt --check main.kd` | Print nothing if the format is standard; else fail and name the first line that differs |
| `kuda check .` | Report errors, and write no program |
| `kuda lint --strict .` | Report code issues, one-spelling rules (`KD7015`–`KD7019`), and test-layout checks (`KD7020`–`KD7021`) |
| `kuda test ./...` | Run `test` blocks recursively across packages (respects nested `kuda.toml` boundaries) |
| `kuda verify --strict .` | Fail closed (exit `1`) on any `COUNTEREXAMPLE` or `UNPROVEN` obligation |
| `kuda daemon start` | Keep a warm CoW fork server running on Linux for **2.4×–2.7×** faster cached builds |
| `kuda run .` | Build the program and start it |
| `kuda build -o hello .` | Write the program to a file |
| `kuda style` / `kuda idioms` | Print the offline project-level style guide and idiomatic Kuda guide |

Each of them takes one file, and all but `fmt` also take a folder. When a message has a code such as `KD4201`, ask for its meaning:

```sh
kuda explain-error KD4201
```

## Where to go next

- [Language tour](/docs/tour) shows the language in one page.
- [Style guide](/docs/style) (`kuda style`) covers project layout, capabilities, testing, verification, and release checks.
- [Idiomatic Kuda](/docs/idioms) (`kuda idioms`) covers naming, guards, errors, and zero-alloc patterns.
- [Capabilities](/docs/capabilities) explains the words after `uses`.
- The [playground](/playground) runs Kuda without an installation.
