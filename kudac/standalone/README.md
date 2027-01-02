# Kuda compiler manual

This manual covers the commands and build options of `kuda`, the Kuda compiler. It is for people who write, build and ship Kuda programs. On `linux/amd64`, the `v0.26.0` compiler is one static program of about 18 MB (`18,020,850` bytes) and needs no other toolchain.

Save this as `hello.kd`:

```kuda
pkg main

func main() uses /io/stdout:wo {
    println("hello")
}
```

Run it, then build it as a program:

```sh
./bin/kuda run hello.kd
./bin/kuda build -o hello hello.kd
./hello
```

Both print `hello`. The program for Linux/amd64 has `730` bytes and needs no library.

`uses /io/stdout:wo` declares a **capability**: a path and a mode that say what a function may touch, here to write to standard output. Capability rows are enforced on every function, not only `main`, covering both direct runtime operations and transitive calls to other functions or function values. Otherwise the build stops with `KD4201`. [Section 4.1 of `docs/SPEC.md`](../../docs/SPEC.md#41-paths-and-modes) has the rules, and the rest of that file describes the language.

The commands in this manual run in the folder of an extracted release archive, where the compiler is `bin/kuda`. Check the archive first with `sha256sum -c SHA256SUMS`. If `kuda` is on your `PATH`, write `kuda` instead of `./bin/kuda`. Paths such as `docs/SPEC.md` start at the top of the Kuda repository. The archive holds only some of those files.

## Find a section

| You want to | Read |
|---|---|
| Take the first steps | [Get help](#get-help), [Run a program or rebuild from a checkout](#run-a-program-or-rebuild-from-a-checkout), [Build a program again](#build-a-program-again) |
| Write and check code | [Check a package and inspect a file](#check-a-package-and-inspect-a-file), [Typed errors](#typed-errors), [Tuples](#tuples), [Enums with data and `match`](#enums-with-data-and-match), [Generic types and functions](#generic-types-and-functions), [Function values and closures](#function-values-and-closures), [Print values in a text](#print-values-in-a-text), [Constants and float output](#constants-and-float-output), [Copy elements between two slices](#copy-elements-between-two-slices), [Keep two copies of a package variable](#keep-two-copies-of-a-package-variable), [Markdown pages](#markdown-pages), [Serve an editor or an agent](#serve-an-editor-or-an-agent) |
| Test | [Run tests](#run-tests) |
| Build for another platform or target | [Build for Linux on arm64](#build-for-linux-on-arm64), [Build for macOS on Apple Silicon](#build-for-macos-on-apple-silicon), [Build a browser module](#build-a-browser-module), [Build for Windows](#build-for-windows), [Compile a shader graph](#compile-a-shader-graph), [Render a Selena graph](#render-a-selena-graph), [Compile arithmetic for NVIDIA GPUs](#compile-arithmetic-for-nvidia-gpus), [Select native source files by target](#select-native-source-files-by-target) |
| Make a program safer | [Seal a program](#seal-a-program), [Run a sealed program in a sandbox](#run-a-sealed-program-in-a-sandbox), [Verify a realtime function](#verify-a-realtime-function) |
| See what a program costs, or make it faster | [See what each function costs](#see-what-each-function-costs), [Count calls and loop iterations](#count-calls-and-loop-iterations), [Speed of Linux/amd64 programs](#speed-of-linuxamd64-programs), [Serve many connections with io_uring](#serve-many-connections-with-io_uring) |
| Record a run and replay it | [Record and replay a program](#record-and-replay-a-program) |
| Use libraries and modules | [Bundled libraries](#bundled-libraries), [Fetch a module](#fetch-a-module), [Resolve dependencies offline](#resolve-dependencies-offline), [Check a manifest](#check-a-manifest), [Write and check a lockfile](#write-and-check-a-lockfile), [Fetch a file over HTTPS](#fetch-a-file-over-https) |
| Start other programs, or call the system directly | [Fork a child process](#fork-a-child-process), [Start a program in a private namespace](#start-a-program-in-a-private-namespace), [Core process, descriptor, Unix socket, and cell primitives](#core-process-descriptor-unix-socket-and-cell-primitives) |
| Rebuild, verify or package the compiler | [Verify the bootstrap in isolation](#verify-the-bootstrap-in-isolation), [Package a verified compiler](#package-a-verified-compiler), [Generate a parser table](#generate-a-parser-table), [Build DeltaDB](#build-deltadb) |
| Know the limits | [Scope and trust](#scope-and-trust), [Size limits](#size-limits), [Runtime limits](#runtime-limits) |

## Get help

| Command | Prints | Status |
|---|---|---|
| `kuda help`, `kuda --help`, `kuda -h` | One line for each command | 0 |
| `kuda` | The same list, on standard error | 2 |
| `kuda help build`, `kuda build --help` | The usage and the flags of one command | 0 |

`kuda help <command>` is the reference for flags. This manual says what they are for.

A wrong command line exits with status 2 and names the word that is wrong:

```text
$ ./bin/kuda biuld
kuda: unknown command "biuld"
did you mean "build"?
run "kuda help" for the list
$ ./bin/kuda lint --arch calc.kd
kuda: unknown flag "--arch" for "kuda lint"
usage: kuda lint [--strict] [--json] <file.kd>
```

Use `kuda miri main.kd` to check one execution or `kuda sim main.kd` to repeat a program with controlled seeds. The [tooling guide](../../docs/TOOLING_AND_ENTERPRISE.md#inspect-a-program) covers both commands, `acid`, `fix`, `mod`, `pprof` and `verify-receipt`.

Use `kuda md render -` and `kuda highlight --html -` to render standard input. [Native markup](../../docs/KUDA_MARKUP.md) compiles `.kdm` components in packages.

The retired commands are `bootstrap`, `emit-c23-parser`, `eval`, `k8s`, `resume` and `task`.

`kuda build` keeps the programs that it makes, and `--no-cache` turns that off. See [The build cache](#the-build-cache). `check`, `verify` and `run` accept the option and ignore it, because they use no cache.

These options of `kuda build` have no section of their own:

| Option | Effect |
|---|---|
| `--embed <name>=<path>` | Puts a file into the program. The source reads it as `@embed_bytes("name")` or `@embed_str("name")` and never sees the path. `check`, `verify`, `test` and `run` take the option too (up to 256 assets, 16 MiB total; paths are relative to the working directory; `test` rejects `--embed` with `--list` or `--emit-harness` and accepts it with `--cell`). |
| `--pprof` | Builds a program that writes a CPU profile in the pprof format when you start it with `--cpuprofile=<path>`. Read the profile with `kuda pprof top <path>` |
| `--target=browser` | Writes JavaScript for a `.kd` file or package directory. See [Build a browser module](#build-a-browser-module) |
| `--target=webgpu` | Writes a web page that draws a Selena graph. See [Open a graph in a browser](../../docs/SELENA_GRAPHS.md#open-a-graph-in-a-browser) |
| `--target=gopkg` | Writes a Go package that a Go program can import. See `docs/GO_INTEROP.md` |

#### Commands without a section of their own

| Command | Use |
|---|---|
| `kuda new app`, `kuda init` | Make a project with `kuda.toml` and `main.kd`, in a new folder or in this one |
| `kuda fmt file.kd` | Prints the file in the standard format and does not change it. `--check` prints nothing if the file is in the standard format. If it is not, it exits with status 1 and names the file and the first line that differs on the error stream, as `main.kd:12: the format differs from the output of kuda fmt, first on this line` |
| `kuda doc file.kd` | Prints the declarations of a file with their comments, as Markdown |
| `kuda highlight file.kd` | Prints the code as HTML with a `<span class="tk-kw">` around each coloured part, for a page that shows code. `-` reads standard input. See [Print code as HTML](#print-code-as-html) |
| `kuda explain file.kd`, `kuda explain folder` | Prints the capabilities, the layout of each struct, and size and stack of each function: of one file, or of a whole package |
| `kuda explain-error KD4201` | Prints the cause of an error code and how to fix it. `--all` lists every code |
| `kuda idioms`, `kuda style`, `kuda api syntax` | Print the idioms guide, the project-level style guide, and a short reference by topic |
| `kuda entity list a.kd`, `kuda entity diff a.kd b.kd` | List the declarations of a file, and compare two files by declaration. A `capability_widened` line names the entries that a function gains |
| `kuda merge --base base.kd ours.kd theirs.kd` | Merges two versions of a file by declaration and prints the result. Order, groups and comments stay. `--check` checks the result with the other files of its package. Status 1 means that it contains conflict markers, and status 2 is an error |
| `kuda merge-driver` | The same for Git, which calls it with the names of three files. It writes the result into the second one |
| `kuda selena --check fill.sel` | Checks a Selena shader or a graph of shader passes, as `kuda check fill.sel` does. `--wgsl` and `--metal` print a shader for WebGPU and for Metal, and `--plan` prints the plan of a compute shader or a graph as JSON |
| `kuda font inspect file.ttf` | Reads, checks, cuts down and builds font files. `docs/TYPEFACES_AND_FONTS.md` has the details |
| `kuda web-build app -o dist` | Makes a web page: `app.wasm`, `boot.js` and `index.html`. It compiles one file, so a call of a function in `std` or `x` does not build this way. [Build a folder for WebAssembly](#build-a-folder-for-webassembly) instead |
| `kuda mll-dir` | Lists the sections of an MLL model file that it reads from standard input |
| `kuda daemon start\|stop\|status` | Manages the Linux warm CoW fork server (`AF_UNIX` `KDD1`, `SO_PEERCRED`, `2.4×–2.7×` faster warm cached builds with `--daemon` or `KUDA_DAEMON=1`; `#720`, `#725`) |
| `kuda doctor` | Prints the version, the module cache, the temporary folder and whether `git` is there |

### What changed in `v0.26.0`

- **Full non-`main` `uses` enforcement (`#715`):** every non-hidden function (exported or private) and callback declares minimal `uses` rows (`KD4201`), `@audited_unsafe` encapsulates `/unsafe/*`, and `KD4202` allowlists are preserved.
- **`kuda verify --strict` (`#712`):** exits `1` on any `UNPROVEN` obligation (including locked `kuda.toml` projects); add `--json` (`kuda verify --strict --json`) for seal-compatible `"status":"FAIL"`/`"PROVED"` JSON. MCP `kuda_verify` reports `contracts` (`div_non_zero`, `slice_bounds`) without a top-level `"status"` field.
- **Fast builds (`#669`, `#675`, `#718`, `#719`, `#720`, `#725`, `#726`):** lazy on-demand bundled stdlib checking, 4-target bit-exact `KDFN1`/`.kfc` per-function machine-code caching, `--jobs=<N>` / `KUDA_JOBS=<N>` parallel MIR codegen, and warm CoW `kuda daemon`.
- **Windows `amd64` parity (`#714`, `#716`, `#724`, `#726`):** MIR codegen (`97.6%`, `5,908 / 6,050` functions), `readlink` `sys_89`, 32 MiB `PEImports`, and pure-Kuda `kuda-selfhost-windows-amd64.zip`.
- **Compute, GPU & display (`#631`, `#668`, `#670`, `#713`, `#714`, `#722`):** explicit `Vec<f32, 4>`/`Vec<f64, 2>`/`Vec<i32, 4>`/`Vec<u32, 4>` on `wasm32` `simd128`, portable `@kernel` (`ptx|wgsl|metal|spirv`; real GPU silicon dispatch parity remains unverified), MIR-lowered `@grad_of`/`@value_and_grad` (`KD2602`), certified `Interval64` transcendentals, and Linux `--wayland-display` pure-GPU Wayland Vulkan WSI.
- **4-platform release archives (`#709`, `#724`):** `scripts/package_selfhost_native.kd --all-platforms` and `scripts/package_dist.kd` emit tarballs, Windows `.zip`, Debian `.deb`s, Homebrew formula, WinGet 1.6 (`InstallerType: zip`), and `packaging/docker/Dockerfile.scratch`. External tap submissions and OS code signing are not yet automated.

### Print code as HTML

`kuda highlight` writes the code of a file as HTML, so that a web page can show it with colours. It writes the code only: put the output inside `<pre><code>` yourself.

```console
$ ./bin/kuda highlight hello.kd
<span class="tk-kw">pkg</span> main

<span class="tk-kw">func</span> <span class="tk-fn">main</span>() -&gt; <span class="tk-ty">i32</span> {
    <span class="tk-kw">return</span> <span class="tk-num">0</span>
}
$ ./bin/kuda highlight --html - < hello.kd
```

| Part | Rule |
|---|---|
| Input | One file, or `-` for standard input, of 2,097,152 bytes at most. Longer input ends with status 1 and prints no HTML |
| `--lang` | `kuda` (the default, also `kd`), `toml` and `sh` (also `bash`, `shell`) get colours. `kdm` is accepted and written without colours |
| Classes | The same as for code blocks in `@mdpp` pages: `tk-kw`, `tk-ty`, `tk-fn`, `tk-str`, `tk-num`, `tk-com`, `tk-const`, `tk-param`, `tk-prop`, `tk-path`, `tk-at`, `tk-mod`, `tk-bool` and `tk-ns` for Kuda, and `hl-keyword`, `hl-string`, `hl-comment`, `hl-number`, `hl-operator` and `hl-punctuation` for TOML and shell lines |
| Escaping | Each `&`, `<`, `>`, `"` and `'` of the code is written as `&amp;`, `&lt;`, `&gt;`, `&#34;` and `&#39;`. The only tags in the output are `<span class="...">` with one of the classes above and `</span>`, so a page can hold the output as it is, also when a stranger wrote the code |
| Long code | Code of more than 65,536 bytes is escaped and gets no colours |
| `--html`, `--grammar <file>`, `--query <file>` | Accepted so that a caller of the retired compiler still works. `--html` is the only format, and the grammar is part of this program, so the two files are not read |

The retired compiler also had `--json`. This one refuses it as an unknown flag.

## Compile a shader graph

Selena is the shader language of Kuda. The archive holds a small graph of shaders and a program that uses it. The output name `enamel` must be new:

```sh
./bin/kuda check examples/selena/graph/scene.sel
./bin/kuda build -o enamel examples/selena/graph/scene.sel
./bin/kuda run examples/selena/graph
```

The build writes the shaders as WGSL and Metal, and `plan.json` with the order of a compute pass, an indirect mesh draw and the effects after it. The program compiles the same graph in memory with `std.selena` and prints its plan. `docs/SELENA_GRAPHS.md` describes the input buffers, the format of the plan and the memory budget.

`./bin/kuda run examples/selena/compile` compiles one material. `examples/selena/dispatch` runs a compute shader on Metal, in a build for Apple Silicon.

## Render a Selena graph

The Linux archive can check the graph and build a native Apple Silicon
executable without an Apple SDK.

```sh
./bin/kuda test examples/selena/graph_tests
./bin/kuda test examples/selena/metal
./bin/kuda build --platform=darwin/arm64 -o brooch examples/selena/metal
```

On an Apple Silicon Mac, run `./brooch brooch.png --verify` from a directory
containing `examples/selena/metal` and choose a new PNG filename. With a
native Mac compiler, `kuda run examples/selena/metal -- brooch.png --verify`
builds and runs the same scene. The GPU places eight meshes, draws them into
a shadow map and an HDR texture, then resolves and tone maps the image.
An archive made from `main` includes the full example and `docs/SELENA_GRAPHS.md`. The v0.20.0 archive has the document and not `examples/selena/metal`.

## Compile arithmetic for NVIDIA GPUs

`--target=ptx` compiles functions that compute one array element at a time to PTX, the assembly language of NVIDIA GPUs. The output is PTX 6.5 for `sm_75` and later. The build does not need CUDA. Your host program loads the file through the CUDA driver.

```kuda
pkg maps

func residual(dst: []mut f32, delta: []f32) {
    par for i in 0..dst.len {
        dst[i] += delta[i]
    }
}
```

```sh
./bin/kuda build --target=ptx maps.kd maps.ptx
```

Each function becomes an entry with its own name. The name cannot be `_`, which PTX reserves.

To launch an entry:

1. Pass one 64-bit device pointer for each slice, in the order of the parameters.
2. Then pass **one** unsigned 32-bit element count, which all slices share. For `residual` the arguments are `dst`, `delta` and the count.
3. Make the buffers disjoint, of that length, and aligned to the size of their element.
4. Use a one-dimensional grid of one-dimensional blocks with at least as many threads as elements. Extra threads exit before they load data.
5. Skip the launch for zero elements.

What a function may contain:

| Part | Rule |
|---|---|
| Parameters | 1 to 16 slices of `f32` or `u16`. Exactly one is mutable: the destination. |
| Body | One `par for` from 0 to the length of the destination. It ends with one assignment to the current element. |
| Expression | Element `i` of any slice, the destination included, with `+`, `-`, `*`, `/` and parentheses. A constant needs the suffix `f32`. |
| Assignment | `=`. For an `f32` destination also `+=`, `-=`, `*=` and `/=`. |
| Rounding | Each operator rounds on its own, to nearest, ties to even |
| Nesting | At most 15 pairs of parentheses inside each other, each with an operator |

Anything else fails the build. A failed build leaves the earlier output file as it was.

### Reuse a value within a lane

A lane is the work for one element. Up to 16 `let` bindings before the assignment each keep one `f32` value in a register of the lane:

```kuda
pkg maps

func gate(x: []f32, dst: []mut f32) {
    par for i in 0..dst.len {
        let t = tanh(0.5f32 * x[i])
        dst[i] = 1.0f32 - t * t
    }
}
```

This computes `tanh` once for each element. A binding can read earlier ones. Its name must differ from the parameters, the loop index, `math` and `tanh`. The compiler rounds a decimal constant once, to `f32`. `tanh` is an approximation: it uses the GPU instructions for an approximate base-2 exponential and reciprocal.

### Use BF16 storage with FP32 arithmetic

BF16 is a 16-bit float. Kuda stores it in a `u16`. Two functions convert it, in native programs and in PTX maps:

| Function | Result |
|---|---|
| `math.bf16_from_bits(u16)` | The value as `f32` |
| `math.bf16_bits(f32)` | The nearest BF16 value as `u16`, ties to even. Signed zero and infinity stay. A NaN keeps its sign and high payload bits and becomes quiet. |

```kuda
func add(dst: []mut u16, delta: []u16) {
    par for i in 0..dst.len {
        dst[i] = math.bf16_bits(math.bf16_from_bits(dst[i]) + math.bf16_from_bits(delta[i]))
    }
}
```

An argument must have exactly the type in the table, so cast a wider value: `math.bf16_bits(x as f32)` for an `f64`.

In a PTX map, wrap each `u16` load in `math.bf16_from_bits` and each `u16` store in `math.bf16_bits`. A map can mix `f32` and `u16` slices. The count is in elements for both. The output uses bit operations, so the same file also works on GPUs without BF16 instructions.

## Build a program again

`kuda build -o app` replaces `app` if it exists. The compiler writes the new program under another name in the same folder and renames it at the end:

- A build that fails leaves the old file as it was.
- You can replace a program while it runs. The running copy keeps the old code.
- The new file has mode 755, less the bits of your umask. It does not keep the mode or the owner of the old file.
- If `app` is a symbolic link, the build replaces the link. The file that it points to stays.

The build replaces `app.seal.json` and `app.facts.json` together with the program and gives them mode 644, less the umask. Without `--seal` or `--facts` it deletes the old ones, so they never describe another program. The forms of the command that name the output last do the same.

The build refuses an output that is a folder, a device or a pipe, and an output that it also reads. Each refusal has status 1:

```text
$ ./bin/kuda build -o calc.kd calc.kd
kuda: cannot write calc.kd: the build reads this file
```

If you kill a compiler while it writes, it can leave a file such as `.kuda-build-4711` beside the output. You can delete it.

#### Build a folder for WebAssembly

```sh
./bin/kuda build --target=wasm32 ./geometry geometry.wasm
```

Each folder is one package. The compiler reads its visible `.kd` files in the order of their names, leaves out `_test.kd` files, and links the packages that it imports. The module exports the functions of the first package. This target is for numeric code. A build stops at an operation that it lacks and names it.

A package can use methods, `guard`, optional results inside the module, and numeric functions of the libraries. `@export` gives a function another name in the module:

```kuda
pkg shop

import std.math

struct Box { w: f64, h: f64 }

func (b: &Box) Area() -> f64 { return b.w * b.h }

@export("price")
func Price(w: f64, h: f64) -> f64 {
    let b = Box.{ w: w, h: h }
    return math.LerpF64(2.0, b.Area(), 0.5)
}
```

In JavaScript, `price(2, 3)` returns 4. The module does not export the method `Area`. A library function builds only if everything that it calls builds for this target. [WebAssembly in `docs/WEB_AND_GFX3D.md`](../../docs/WEB_AND_GFX3D.md#compile-a-numeric-function-to-webassembly) shows how to load a module and pass arrays.

### The build cache

`kuda build -o` keeps a copy of each program. The next build with the same input copies the program and does not generate its code again:

```sh
./bin/kuda build -o ./report ./cmd/report              # generates code
./bin/kuda build -o ./report ./cmd/report              # copies the program
./bin/kuda build --no-cache -o ./report ./cmd/report   # generates code
```

The compiler still reads and checks the sources each time, so you see the same errors. All three programs have the same bytes.

The copies are in the first of these folders whose variable is set. With none of the three there is no cache:

| Variable | Folder |
|---|---|
| `KUDA_CACHE_DIR` | The folder that it names. Use one that holds nothing else |
| `XDG_CACHE_HOME` | `$XDG_CACHE_HOME/kuda/build` |
| `HOME` | `$HOME/.cache/kuda/build` |

Each program has two files. `<key>.bin` is the program and `<key>.sha` is its SHA-256. If the two do not agree, the compiler deletes both and compiles.

The key is a SHA-256 of everything that decides the bytes of a program. If one byte of this changes, the compiler makes a new program:

- The compiler: each byte of its file, with the libraries inside it.
- The platform, and each argument except `-o` and its file.
- The variables `HOME`, `XDG_CACHE_HOME`, `KUDA_MOD_CACHE` and `KUDA_REPLACE`, which decide where imports come from.
- The folder of `kuda.toml`, and the text of `kuda.toml` and `kuda.lock`.
- The name and the text of each source, also of imported packages and of bundled libraries, and the files that `--embed` and `@mdpp_file` put into the program.

The dates of files do not count.

To turn the cache off for one build, use `--no-cache`. To turn it off for all, set `KUDA_NO_CACHE` to any text, for example `KUDA_NO_CACHE=1`. To clear it, delete the folder. The next build makes it again:

```sh
rm -r ~/.cache/kuda/build
```

The following builds always generate the executable again. When a bundle includes `grammar/kuda.gtsv3raw`, the compiler can still reuse a parser table built from the same grammar and compiler. The cache options above apply to both.

- A build that prints a line `note: ...`. You see the note each time.
- A build with an option that prints a report or writes another file, such as `--facts`, `--seal`, `--tape`, `--pprof`, `--instrument=counts` or `--mir=count`, and a build with `--pgo`, `--bundle` or `--tables`.
- The forms that name the output last, the other targets such as `--target=wasm32`, and `kuda run` and `kuda test`.

Limits:

- Executables and parser tables share a limit of 512 entries and 268,435,456 bytes. Above either limit, the compiler trims the cache to three quarters of the limits. It does not look for the oldest one.
- **Keep the folder to yourself.** The SHA-256 finds a damaged file, not a forged one. A person who can write to the folder can give you another program.
- A small program gains little or nothing, because its code takes about as long as the search for the copy. On one Linux machine `examples/hello_cell.kd` took 9.3 ms with a copy and 9.8 ms without. A database server of 308,729 bytes took 66 ms with a copy and 105 ms without.
- If the cache cannot read or write a file, the build goes on without it and prints nothing.
- If you kill a compiler while it writes, a file whose name starts with `.tmp-` can stay in the folder. Clear the cache to delete it.

## Run a program or rebuild from a checkout

`kuda run` compiles a file or a package folder for the machine that it runs on, and starts the program. The first `--` separates the source from the arguments of the program:

```sh
./bin/kuda run examples/hello_cell.kd
./bin/kuda run examples/wc_script.kd -- README.md
```

#### Rebuild the compiler from the archive

The compiler can rebuild itself, and the result has the same bytes:

```sh
./bin/kuda build -o ./rebuilt kudac/standalone
cmp bin/kuda rebuilt
./rebuilt build --bundle kudac/standalone/native.libs -o ./next kudac/standalone
cmp rebuilt next
```

The first build uses the library sources inside `bin/kuda`. The build with `--bundle` reads them from the disk and makes the parser tables again from `grammar/kuda.rules`. Use that form after you edit the grammar, the runtime or the standard library.

`native.libs` lists the modules of the compiler, the runtime and the libraries. Its paths start at the working directory. **Use only a list that you trust**, because it defines the runtime of every program and the system calls in it. For older seeds whose bundle limit cannot load `native.libs` directly (such as `v0.20.0`'s 8 MiB cap), `kudac/standalone/bootstrap.libs` (122 entries, ~4.55 MiB framed at `c83d12eb`) is used automatically by `build.kd` as a slim stage-0 bundle.

#### Rebuild the compiler from a checkout

A checkout has no compiler in it. Set `KUDA_BIN` to the absolute path of one that you trust:

```sh
"$KUDA_BIN" run build.kd -- build
./dist/kuda version
```

The task builds the compiler twice, compares every byte, and installs the second one as `dist/kuda` only if both are the same. With a compiler of another version, such as the newest release, it builds a third time and compares the last two. `"$KUDA_BIN" run build.kd -- help` lists the other tasks. The task `bootstrap` runs the checks of [Verify the bootstrap in isolation](#verify-the-bootstrap-in-isolation).

## Run tests

`kuda test` builds the `test` blocks of one file or one package and runs them. Save this as `calc.kd`:

```kuda
pkg calc

func Add(a: i32, b: i32) -> i32 { return a + b }

test "adds" { assert(Add(2, 2) == 4) }
test "is wrong" { assert(Add(2, 2) == 5) }
```

```text
$ ./bin/kuda test calc.kd
PASS adds
calc.kd:6: assertion failed: Add(2, 2) == 5
FAIL is wrong
tests=2 passed=1 failed=1
```

`PASS`, `FAIL` and the summary go to standard output. The cause of a failure goes to standard error, on the line before its `FAIL`.

| Status | Meaning |
|---|---|
| 0 | Every test that ran passed, or there are no tests |
| 1 | A test failed, or the test program could not be started |
| 2 | The command line is wrong, or the tests do not compile |

- A test passes only if it runs to its end. A failed `assert`, an index out of range, a crash, an error that leaves the test, and any call of `os.exit` are failures.
- Each test runs in its own process, with fresh package variables. A failure does not stop the later tests.
- There is no per-test time limit when running one target. A test that never ends stops the run. Discovery and `--json` mode apply a 300-second timeout per package.
- A test needs no `uses` list. It can call any function of its package and of the packages it imports.
- `verify.invariant(condition, "message")` works like `assert` inside a test.
- `kuda test` prints a note when it skips `verify` blocks or `func test_name()` functions. It ignores `@skip`, and it does not build `expect`, suites, tables, properties or benchmarks.

`check` and `build` report only two mistakes inside a test block: a call of an unknown function and a wrong number of arguments. `kuda test` finds the others, such as a wrong type or an undefined variable. `build` and `run` leave `test` and `verify` blocks out of the program.

To run the tests of one file of a larger package, pass that file. `kuda test` then reads the other files of the package too: see [Name one file of a package](#name-one-file-of-a-package).

To test a package, pass its folder. The command then also reads the `*_test.kd` files, which `build`, `run` and `check` skip. They need the same `pkg` name. `kuda test` compares them neither with `kuda.lock` nor with the capability list in `kuda.toml`. This holds for `kuda test` only: a `build` or `run` that names a `*_test.kd` file reads it as source and [checks both](#build-a-test-program-in-a-project-with-a-lockfile). Tests in imported packages do not run.

`kuda test --list calc.kd` prints the tests of one file and runs nothing. `kuda test --emit-harness calc.kd` prints the source of a program that runs them.

### Run each test in a Linux cell

```sh
./bin/kuda test --cell --require-tests calc.kd
```

The `calc.kd` example above contains one failing assertion, so this command exits with status 1.

The compiler builds and seals the test program on the host. Each test runs in a fresh `cell-run` sandbox with a private filesystem containing the test executable, no project-directory grants, no network, no inherited environment, and no inherited standard input. The application’s `main` grants do not apply. Use this for self-contained tests such as parsers and interpreters. Tests that need host resources or dynamically linked graphics libraries require a different setup.

The sandbox requires user namespaces and Landlock ABI 3 (Linux 6.2); see [Kernels with less](#kernels-with-less). The command fails if it cannot seal the program or start the cell (status 2 for a launcher setup failure). It never retries a test outside the cell. You can combine `--cell` with package discovery, `--json`, `--fn` and `--changed`. The last option uses a separate `.kuda/test-cell-digests` file. `--cell` cannot be combined with `--list` or `--emit-harness`.

### Run only some tests

```sh
./bin/kuda test --fn Add calc.kd
./bin/kuda test --changed calc.kd
```

Both options print a count first, such as `selected=1 skipped=1`.

`--fn Name` runs the tests that reach the function `Name`, directly or through other functions. Write `Type.Name` for the method of one type and `pkg.Name` for a function of an imported package of your project. An unknown name has status 2. The selection goes by the name of a method and not by its receiver, so a call of `x.Push()` selects the tests for every method named `Push`.

`--changed` runs the tests whose code differs from the last time they passed. It keeps one line for each test in `.kuda/test-digests` (or `.kuda/test-cell-digests` with `--cell`), beside the tested file or inside the tested folder. A line is a digest of the test and of every function, type, constant and package variable that it reaches, also in imported packages of your project. Do not commit `.kuda/`.

- A change of layout alone selects nothing.
- A function name without `(` counts as a use of that function, also where a local variable has the same name. Such a test can run more often than it must, and never less often.
- Every test runs if that file is missing or comes from another build of the compiler.
- The digest covers source code, the pages of [`@mdpp_file`](#markdown-pages) (individually length-prefixed), and the names and contents of files passed with `--embed` (order-sensitive, so reordering conservatively re-runs). If a test reads a file at run time, the environment or the clock, use plain `kuda test`: `--changed` does not notice when such an input changes.

## Generate a parser table

`kuda grammar` turns a list of grammar rules into a parser table in the format GTSV3RAW. You need it when you change the syntax of Kuda.

```sh
./bin/kuda grammar grammar/kuda.rules a.raw
./bin/kuda check --json examples/wc_script.kd a.raw
```

```text
rules=752 symbols=367 terminals=180 states=1407 items=23997 conflicts=0
{"ok":true,"stage":"sema","errors":0,"decls":2,"codes":[]}
```

The same rules give the same bytes. The command does not replace an existing output. A conflict that the precedences do not settle stops it.

Each line of `grammar/kuda.rules` has a nonterminal, a precedence and one production:

| Notation | Meaning |
|---|---|
| `"par"` | A literal token |
| `-` | No precedence |
| `9L`, `9R` | Level 9, left or right associative |
| `9P` | Level 9, precedence only |
| `_name` | A node that the visible tree leaves out |
| `"..."@id` | A keyword that the visible tree shows as an identifier |

Only the start symbol can have an empty production. The character classes for numbers, comments, strings and paths are in `kudac/standalone/generator/generate_lex.kd`.

A build of the compiler with `--bundle` generates the table and parses every bundled Kuda file with it, so a syntax error in an unused module shows too. It does not check the types of those modules. `--tables FILE` compares the generated table with a file and stops the build if a byte differs.

## Check a package and inspect a file

```sh
./bin/kuda check kudac/standalone
./bin/kuda check --json kudac/standalone
./bin/kuda lint kudac/standalone/scan.kd
```

`check` reports errors and writes no program. Pass a folder to check a package: the compiler reads its `.kd` files in the order of their names, leaves out `_test.kd` files, and requires one package name. `verify` takes the same arguments and also looks for counterexamples.

Give `check` the folder and not one of its files. It reads a single file alone, so each name from another file gets `KD2002` or `KD2005`.

### Name one file of a package

`kuda test`, `kuda verify` and `kuda explain` also take one file of a larger package. Save these two files in a folder `shop`:

```kuda
pkg shop

struct Item {
    price: i64,
}

test "free" {
    assert(Item.{ price: 0 }.price == 0)
}
```

```kuda
pkg shop

func Total(items: []Item) -> i64 {
    var sum: i64 = 0
    for item in items {
        sum += item.price
    }
    return sum
}

test "total" {
    let items: [2]Item = [Item.{ price: 3 }, Item.{ price: 4 }]
    assert(Total(items) == 7)
}
```

The second file, `cart.kd`, uses `Item` from the first one, `item.kd`:

```text
$ ./bin/kuda test shop/cart.kd
PASS total
tests=1 passed=1 failed=0
$ ./bin/kuda test shop
PASS total
PASS free
tests=2 passed=2 failed=0
```

| Command | With a file | With a folder |
|---|---|---|
| `kuda test` | Runs the tests of this file | Runs the tests of every file |
| `kuda verify` | Reports on this file | Reports on every file |
| `kuda explain` | Shows the types and functions of this file | Shows those of every file |

`--fn` and `--changed` select from the same tests. The other files of the package are the `.kd` files in the same folder with the same `pkg` name. The command reads them only if the file uses one of their names:

- A program or a script that needs no other file is read alone. An error in a file next to it does not matter.
- Each file with `func main` is a program of its own if the folder has several. It can use the files without `main`.
- Another `_test.kd` file is read only if the file uses a name from a `_test.kd` file.
- An error in one of the other files stops the command, and the message names that file.
- `kuda verify --protocol` compiles every function of the package, because a protocol can name any of them.

What is still refused:

- `check`, `build`, `run`, `facts` and `lint` read a single file alone. So do `kuda test --list` and `--emit-harness`.
- A name from another package needs an `import`, also when that file is in the same folder. The message names the packages of the folder:

```text
$ ./bin/kuda test both/app.kd
both/app.kd:3:13: KD2005 at byte 21: unknown type
package check failed for app
note: this folder holds more than one package: app (app.kd), far (far.kd). The files of app do not see the others
```

- A folder with two packages is refused with `KD5005`:

```text
$ ./bin/kuda test both
both/far.kd:1 near 'far': KD5005 different package; this folder holds more than one package: app (app.kd), far (far.kd)
```

### What `check` compiles

`check` and `verify` give the verdict of `build`. After the checker has passed the package, the command loads and checks the imported packages and compiles the program in memory. It writes no file. An error from this second part has the stage `build`:

```text
kuda: build failed (1 errors)
cmd/main.kd:4:12: KD3201 at byte 59: match does not cover every error case: parse.ParseErr.NotDigit
```

`kuda build` prints the same code and reason in its own form:

```text
cmd/main.kd:4 near 'match': KD3201 match does not cover every error case: parse.ParseErr.NotDigit
```

The checker reports all errors that it finds. The second part stops at its first error.

If the folder holds `.kdm` files, the command compiles them too and reports an error at its place in the `.kdm` file, with a code from `KD6000` to `KD6010`. [Diagnostics in `docs/KUDA_MARKUP.md`](../../docs/KUDA_MARKUP.md#diagnostics-kd6000kd6010) lists them.

What the command compiles depends on its argument:

| Argument | Compiled |
|---|---|
| A folder with `func main` | `main` and every function that it reaches, as in a build |
| A folder without `func main` | Every function and method with a body, except generic ones that nothing calls |
| A folder of the package `main` without `func main` | Nothing. The command fails with `KD2002`, as `build` does |
| A file that declares `func main` | The program in that file with its imports, as `kuda build -o app file.kd` does |
| With `verify`, a file that uses names of other files, or `@realtime` | Every function of that file, or `main`, and what they reach |
| Any other file | Nothing. Only the checker reads it |

Differences between `check` and `build` that remain:

- `build` refuses a package without `func main`. `check` passes it if its functions compile.
- Neither command compiles a function that `main` does not reach, a generic function that nothing calls, or a test. The checker still reads the functions.
- `check <folder>` compares the manifest with the capabilities of all sources in the project, `build` only with those of the program. A second program with a capability that the manifest does not allow stops `check` only.
- `check` compiles for the platform it runs on and takes no build options. A refusal that depends on `--platform`, `--seal`, `--tape`, `--instrument` or `--pgo` comes from `build` only.
- `check` of a package without `func main` verifies `@realtime` but not `@assert_fact`. `kuda facts` does that.
- A false `@assert_fact` is reported in the form of `build`. With `--json` that line goes to standard error and the JSON object to standard output.

### Use native iterator pipelines and format buffers

```kuda
func oddSquares(xs: &[5]i32) -> i32 {
    return xs.iter().filter(|x: i32| x % 2 == 1).map(|x: i32| x * x).sum()
}
```

A pipeline over an array or slice can contain up to 16 `map` and `filter` stages. Finish it with `sum`, `count`, `fold`, `any` or `all`. A parameter annotation must match the type at that stage. These stages run in one loop.

`fmt.append(buf[..], &mut pos, "x={}", x)` advances the cursor by the number of bytes written and returns that count. If the complete result does not fit, the call returns zero, leaves the cursor unchanged and preserves the prefix before it. Only read up to the cursor. `str.parse_f64(s)` uses `std.text.ParseFloat` and reports error 22 for invalid syntax and 34 for a range error.

### Forms that the native compiler does not support

The checker accepts more of the language than the native compiler can build. For such a form, `check`, `build` and `run` report `KD2415` and name it. The code means that the compiler lacks the form, not that the program is wrong:

```text
app/main.kd:3:9: KD2415 at byte 38: not supported by the native compiler yet: the syntax at 'for'
```

| Area | Forms that stop with `KD2415` |
|---|---|
| Functions | More than 32 parameters or a call to a dynamic `extern "c"` symbol from a static native executable |
| Loops | Names in parentheses after `for`, as in `for (a, b) in pairs`, and iterator pipelines with more than 16 stages |
| Types | `i128`, `u128`, a type alias with `@unit` |
| `match` | A value that is a struct, a tuple, an array or an optional |
| Operators | `+` on text or slices, `~` on a float. To join two texts, use [`format`](#build-a-text-in-a-buffer) |
| Built-in functions | `mul_hi`, `money_mul_bps`, checked arithmetic such as `n.checked_add(1)` |
| Tasks | `return`, `fail` or `?` directly inside a `par` branch, a channel item larger than eight bytes, and channel methods such as `c.try_send(1)` |
| Initial values | A package [table](#tables) of structs, an element of a table in the value of a constant, and `%` on floats or `@offsetof` in a constant |
| `main` | Parameters, and a result other than nothing, `i32` or a result that can fail |
| Text | Text with fields inside a field of another text |
| Other | The clause `module name` in place of `pkg name`, and a value as the last expression of a function in place of `return` |

Three more forms are missing and give another code:

- `log.info` and the other functions of `log` (`KD2002`)
- a struct or an enum with data as a printed value, also with `@derive(Debug)` (`KD2015`). Print the fields
- a width or a precision from an argument, as in `{:*}` (`KD1001`)

[Function values and closures](#function-values-and-closures), [Enums with data and `match`](#enums-with-data-and-match), [Generic types and functions](#generic-types-and-functions), [Print values in a text](#print-values-in-a-text) and [Typed errors](#typed-errors) list the forms of their own areas. If the compiler cannot name a form, the message gives the token at which it stopped.

### Match patterns and lines that start with an operator

A `match` on an integer, on text (`str`) or on bytes (`[]u8`) compares the value with each pattern. `|` joins alternatives. Text and bytes are compared by content. A pattern is a literal, a constant or a package variable. Any other name takes every value and stands for it in the arm. [Enums with data and `match`](#enums-with-data-and-match) lists all forms of an arm.

```kuda
const Put = "put"

func isWrite(verb: str) -> bool {
    return match verb {
        Put | "delete" => true,
        _ => false,
    }
}
```

A pattern of another type than the value stops the build with `KD2015`.

A line that starts with a binary operator continues the expression of the line before it:

```kuda
func total(a: i64, b: i64) -> i64 {
    let sum = a
        + b
    return sum
}
```

There is one exception. A line that starts with `*`, a name and an assignment, such as `*p = 7`, is a store through a reference and starts a new statement.

### Read the messages

A message has the file, the line, the column, the code, the byte offset and the reason:

```text
kuda: sema failed (1 errors)
storage/mvcc.kd:58:5: KD3203 at byte 1764: fallible result discarded: handle it, propagate it with ?, or bind it with let _ =
```

`kuda explain-error KD3203` describes a code. An indented second line says what the compiler read and how to write the other meaning:

```text
app.kd:4:14: KD2015 at byte 50: incompatible operation: u8 & bool
    this means flags & (4 == 0); write (flags & 4) == 0
```

You get this line when a comparison of two numbers, written without parentheses, is an operand of `&`, `^` or `|` and the other operand is a number too.

#### JSON output

With `--json`, `check` and `verify` print one object. `codes` lists the errors, and `locations` gives the place of each one in the same order:

```text
{"ok":false,"stage":"sema","errors":1,"decls":2,"codes":["KD2015"],"locations":[{"file":"app.kd","offset":50,"line":4,"column":14}]}
```

- `offset` counts bytes from 0. `line` and `column` count from 1. A column is a byte, so a character outside ASCII takes more than one.
- An error without a place in a source, such as a folder without Kuda files, has no `locations`.
- `verify` lists counterexamples under `contracts`. For a package, `offsets` counts through all files together, `sources` gives the start of each file, and `locations` gives the place in the file. For one file of a package, `offsets` counts in that file and there are no `sources`.
- `lint --json` has the list `findings`, and each finding has a `location`.

#### Ask for one spelling

Kuda sometimes accepts several spellings. `lint --strict` asks for one of them. A finding makes the command exit with status 1:

| Code | Rule |
|---|---|
| `KD7015` | Write `x += y`, not `x = x + y`. It covers `+ - * / % \| & ^`, and `<<` and `>>` with a decimal literal as the count. It skips a target that makes a call, because `a[next()] = a[next()] + 1` calls `next` twice. |
| `KD7016` | Write `pkg name`, not `module name` |
| `KD7017` | Only the text of a print call, `format`, `assert` or `panic` fills in `"{name}"`. The rule reports a string elsewhere if `name` is a parameter or a local in scope. |
| `KD7018` | A call of a function marked `@deprecated`. `lint` without `--strict` prints it too and exits with status 0. Same-package `test` blocks are skipped so deprecation-compatibility tests stay quiet. |
| `KD7019` | Write `var x: T`, not `var x: T = 0`, `= 0.0`, or `= false` on an explicit scalar type. Untyped `var x = 0` is allowed. |
| `KD7020` | Do not declare `func main()` inside `*_test.kd`; prefer named `test "..."` blocks. |
| `KD7021` | Do not place `verify` blocks inside `*_test.kd`; directory `kuda verify` skips `*_test.kd`. Move them beside production code or into `*_verify.kd`. |

### Calls of deprecated functions

Mark a function with `@deprecated("message")`. `check` on a folder, or on a file that declares `func main`, then prints a line for each call of it and keeps its exit status:

```text
check passed (3 declarations)
app/main.kd:6:13: KD7018 at byte 107: Make is deprecated: use New
app/main.kd:7:15: KD7018 at byte 133: Box.Value is deprecated: use Box.Get
```

What each command sees:

| Declaration of the deprecated function | `lint file.kd` | `check <folder>` | `check file.kd` with `func main` |
| --- | --- | --- | --- |
| Same file | yes | yes | yes |
| Another file of the package | no | yes | no |
| An imported package, including `std` and `x` | no | yes | yes |

`check --json`, `check` of a file without `func main`, `verify`, `build` and `run` do not report `KD7018`. `lint --json` does, with the text in `message`.

The checker reports a method call when it knows the type of the receiver. If it does not know an imported type, it reports the call only when every imported method of that name is deprecated and the package has no member of that name. It does not report:

- a method declared inside an `impl` block, or a method call inside a `test` or `verify` block
- a function used as a value and not called
- a call in a `_test.kd` file, which a folder check skips
- a call from one deprecated function to another in the same package

### Check handler protocols

A protocol file says in which order a function may do things, for example that a server must save a record before it publishes it. `kuda verify --protocol` follows the branches and loops of the compiled function and refuses any path that breaks the order. It never runs the function.

Save this as `main.kd`:

```kuda
pkg main
var shown: usize
func persist(n: usize) ! { if n == 0 { fail 1 } }
func publish(n: usize) ! {
    persist(n)?
    shown = n
}
func main() ! { publish(1)? }
```

Save this as `handler.protocol`. It requires a successful `persist` before the store to `shown`:

```text
check main.publish
args main.persist n
0 ok.main.persist 1
1 set.shown=n 2
2 return 2
```

```text
$ ./bin/kuda verify --protocol handler.protocol main.kd
verified 1 protocols, 3 transitions, 6 reachable states
verify passed
```

If `publish` stores to `shown` first, the command exits with status 1 and prints the events that led there:

```text
main.publish line 5, state 0, event set.shown=n: forbidden transition
  line 5 state 0 held 0 before set.shown=n
```

A check starts in state 0. Each row has a source state, an event and the next state. These rules apply:

- An event that the check lists needs a row for the current state. An event that it does not list leaves the state unchanged. A normal return always needs a row.
- Every row must be reachable.
- `forever` on a line of its own requires a loop that the function can reach and never leaves normally.
- Rows with the event `fail` limit the exits with an error. The number after `fail` must be provably nonzero. If the compiler cannot prove it, use an error variant or pass a result on with `?`.
- Both sides of a branch are followed, even when an earlier test makes one of them impossible.

| Event | Meaning |
|---|---|
| `call.pkg.f` | A direct call with any arguments |
| `call.pkg.f(x,n+1)` | A direct call with these arguments |
| `ok.pkg.f` | The success path of a call that `?` follows at once |
| `unchecked.pkg.f` | A result without `?`. List a row for this case if the check also uses `ok.pkg.f`. |
| `okvar.r` | The success path of `r?` |
| `guard.pkg.f` | What follows `if !f(args) { ... }`, if the body always leaves and there is no `else` |
| `yes.hit`, `not.hit` | The two outcomes of a boolean name or field tested directly by `if` |
| `yes.x>y`, `not.x>y` | The two outcomes of a comparison of a field or name with a field, name or integer |
| `let.x=expr`, `set.x=expr` | The first value of a `let`, or a store to a name or field. Without `=expr` only the target counts. |
| `set.rows[i]=x` | A write of this expression to this indexed element. A field can follow the subscript. |
| `take.name`, `give.name` | A receive from or a send to a named permit channel |

When you list an indexed write, list every direct write to that array,
including whole-array replacement. An unexpected index fails even if a
later write uses the right one. Subscripts can use names, fields, integer
constants, addition and subtraction. The check compares source tokens.
It cannot prove that two indices are different at runtime or see a
write through another name.

Name functions with their package. Only functions that are not generic and have no receiver can be checked. Write arguments and expressions as the source tokens without spaces and without string literals. **The check compares spellings.** It does not know whether two different names hold the same value, or whether two equal names mean the same storage.

If several steps call the same function, write the arguments in each event. This check requires the two calls in this order:

```text
0 call.main.persist(n) 1
1 call.main.persist(n+1) 2
```

Every direct call of `main.persist` must then match one of the listed forms. For one function, a check cannot have events with arguments and events without them. A line with `args` still applies to all calls.

#### Check tasks that share permits

A permit channel holds one token and works as a lock. Put `locks gate db` and `schedule main.serve main.serve` before the first check to model two tasks that run `main.serve` and share two such channels.

- List the permits that a function needs at its start after its name: `check main.flush gate db`. Each exit must hold the same set again.
- Tasks must take permits in the order of the `locks` line, also inside the functions that they call.
- An inline `par` group in a checked function is refused. Check each task on its own.
- A service that never returns marks the end of one request with `idle 1 give.gate`. The row `1 give.gate 0` must then release the last permit and lead to state 0, and every point that the program can reach must lead to such a release or to an exit.

The search follows every order in which the tasks can take turns. A busy permit makes a task wait. A task that returns or fails starts again in state 0. Every combination that can occur must have a way back to state 0 for all tasks.

This shows that the tasks can recover. It does not show that a task gets its turn. For that, put `liveness strong` on the line after `schedule`. The search then requires that each task returns to state 0 on every run that is strongly fair, which means that a task that can move again and again also moves again and again. Several tasks may compete for one permit as often as they like. The rule does not say that a task takes each of its branches. Each task must leave state 0 at least once in the search.

Use `liveness strong ranked` to also refuse a loop inside a request. Between
leaving state 0 and coming back to it, a scheduled function may then not
pass the same point of its code twice. A loop in a nonzero state fails even
if it ends or has no event that the check lists. Put such a loop in a
helper function and check it there. The search of the schedule still runs.
`--json` reports `ranked_roles`, the number of different scheduled functions,
and `max_active_points`, the most points of the code that one request passes.
This counts neither instructions inside called functions nor time spent
waiting.

With `ranked`, the result holds for any number of tasks that run these
functions, not only for the number in `schedule`. Each task makes a limited
number of steps before it is back in state 0. Two tasks cannot wait for each
other forever, because all take the permits in the same order. This assumes
that calls end, that each wait needs one permit, that all permits are
different and free at the start, that the scheduling is strongly fair, that
no task crashes, and that input and output make progress. It says nothing
about when a task leaves state 0.

How the search decides: for each task it leaves out the states where that task is in state 0, and looks for groups of states that can all reach each other in a circle (strongly connected components). If every task that can move in such a group has a move that stays inside it, a fair run can stay there forever, and the check fails. Otherwise the search removes the states in which a task without such a move can move, and looks again. `--json` reports the number of tasks as `strong_fair_tasks` when the check passes.

The result is about the states and events of the protocol file. It assumes that the work between two events ends, that input and output ends, that the channels hold the right tokens at the start, and that the runtime is fair. It gives no time limit, and it does not promise that a task in state 0 gets its first permit. No check looks inside a function that has no check of its own.

| Limit | Value |
|---|---|
| Permits | 8 |
| Tasks in `schedule` | 2 to 8 |
| Checks | 127 |
| States in one check | 64 |
| Rows in all | 2,048 |
| Combinations that the search can reach | 65,535 |
| Steps between them | 524,287 |
| Steps that `liveness strong` follows | 33,554,432 |

`--json` adds the counts under `protocols`.

### Verify declarations

`kuda verify` tries zero values and empty slices as arguments of each function. It follows guards, short-circuit operators and direct calls that pass on a length check with `?`. A bounds error or a division by zero that it finds is a counterexample:

```text
$ ./bin/kuda verify probe.kd
probe.kd:2:44: slice_bounds COUNTEREXAMPLE at byte 53
probe.kd:3:44: div_non_zero COUNTEREXAMPLE at byte 104
```

A division of floats by zero gives an infinity or a NaN and does not stop the program. It is reported when the verifier knows the divisor is zero where it is used. Examples include `0.0` or `-0.0`, a constant of the same package that is zero, or a `let` or `var` that has no other value at that place. A test such as `if d == 0.0` also establishes zero inside that branch. If the verifier does not know the type of a division, as in `func f<T>(a: T, b: T) -> T { return a / b }`, the line has `UNPROVEN` in place of `COUNTEREXAMPLE`, and the exit status is 1 too. With `--json` it is an entry of its own in `contracts`, with that `status`. The verifier does not look at `/=` and `%=`, and it does not follow a divisor through a cast or a reference.

An `assert` that stops such an argument is not an error. `--json` counts it in `assertion_exits`. **An empty list of counterexamples does not prove that a function is safe for every input.**

#### Prove a rule used by the program

Keep a small decision function and its proof in the same file. For example, a majority has more votes than the rest, so two separate groups can never both be one:

```kuda
pkg votes

func Majority(yes: usize, other: usize) -> bool {
    return yes > other
}

verify "intersection"(a: usize, outsideA: usize, b: usize, outsideB: usize) {
    verify.invariant(!Majority(a,outsideA) || !Majority(b,outsideB) ||
        a > outsideB || b > outsideA, "majorities intersect")
}
```

```text
$ ./bin/kuda verify votes.kd
votes.kd:7:1: verify block 1 PROVED (1 invariants)
verify passed
```

The verifier reads the `return` expression of the function. The proof assumes that both groups count voters of one fixed electorate. The verifier does not know how the caller counted them.

A function that a proof can use has one to eight Boolean or unsigned parameters and one Boolean `return`, and no other statement or attribute. It can call other such functions in the same file, up to eight calls deep and without recursion.

The verifier proves formulas of unsigned comparisons, Boolean equality, `!`, `&&` and `||`. It tries to make the formula false and follows the lower bounds that the comparisons give. The formula is proved if every way to make it false contradicts itself. The search handles 32 different terms and 64 open steps. Beyond a limit the rule stays unproven.

#### Check a verification block

A `verify` block states an invariant about values that it computes. This one checks that a durable log position never passes the appended position:

```kuda
pkg log

verify "ordered"(a: u8, b: u8) {
    let appended: u64 = (a as u64) + 1
    var durable: u64 = b as u64
    if durable > appended { durable = appended }
    verify.invariant(durable <= appended, "durable <= appended")
}
```

| Verdict | Meaning | Status |
|---|---|---|
| `PROVED` | The invariants hold for all values, inside the model below | 0 |
| `COUNTEREXAMPLE` | A condition is false, a transition is not allowed, or a folder entry can be lost | 1 |
| `UNPROVEN` | An operation outside the model, a possible overflow, or no invariant | 1 |

`--json` lists the blocks under `verify_blocks`. The tool `kuda_verify` of `kuda mcp` returns the same entries.

When a comparison is false or open, the verifier runs the block with up to 256 sets of arguments: zero and the highest value of each parameter, and constants from the block with their neighbors. If one fails, `inputs` lists the values in the order of the parameters. Without the `if` in the example above:

```text
bad.kd:6:22: verify block 1 COUNTEREXAMPLE (0 invariants) false_invariant inputs [0,255]
```

These trials can find a counterexample. They cannot prove an invariant.

The verifier also uses that a number is zero or above zero where the
formula says so. It proves `take != 0 || rank < offset || rank >= offset + take`:
the only way to make it false needs `take == 0`, and then no `rank` is both
at least `offset` and below `offset + take`.

For `==` and `!=`, the verifier can multiply out both sides and compare the
terms that remain. So it proves that two formulas of unsigned sums and
products are the same without trying the inputs one by one. For example, it
proves this equality for every combination of three row counts:

```kuda
pkg bags

verify "partition"(a: u32, b: u16, c: u16) {
    let x = a as u64
    let y = b as u64
    let z = c as u64
    verify.invariant(x * (y + z) == x * y + x * z)
}
```

No step of the calculation may overflow its type. A comparison can have
2,048 terms after multiplying out, and all blocks of a file share 4,194,304
steps for this check. If the terms differ or a limit is reached, the other
checks go on. That alone does not mean that the two values differ.

If the search finds a possible counterexample, the verifier can also try
every combination of the inputs that the formula uses. This works for up to
65,536 combinations, such as two bytes or one 16-bit value. It needs
unsigned arithmetic that cannot overflow, and an invariant that is not
inside an `if`. All blocks of a file share 33,554,432 evaluations of terms
for this. If they do not suffice, or if the search itself reached a limit,
the formula stays unproven. An input that fails runs through the block once
more before the verifier reports it.

What the model covers:

- **Numbers.** The full range of unsigned parameters, sums and products that cannot overflow, bounds from a conditional assignment, and deadlines. A difference needs a proof that it is not negative. For a cursor `start` at or below `end`, limit `end - start` by a budget: that is safe even where `start + budget` could overflow.
- **State machines.** The graph of an `@fsm` enum with its tags, terminal states and transitions that can fail.
- **Storage.** One file and one atomic replacement, in an isolated `rfork(1)`. A write appends a byte string, or an array such as `[a, 0, b]` that can hold unsigned byte parameters. Both files together have at most 65,536 bytes. File control 0 makes durable what has been written so far, and directory control 1 the name.
- **Contents of a file.** After `let data = plan9.read_file("/fs/log/commit")?`, `verify.bytes_equal(data, b"\x00A\xff")` compares the length and all bytes, and `data[0] == a` compares one byte. The verifier must know the value of the index. A read outside the file fails the verification.
- **Replacement of a file.** Once both are durable, write and close a second file and call `plan9.rename(temp, original)?`. A simulated power cut before the directory sync checks both the old and the new binding, and after it only the new one. Bytes without a sync are lost.
- **Time.** A clock that an unsigned duration moves forward.

General function calls, arbitrary branches, devices and tasks that run at the same time are outside the model. The verifier does no input or output, so a result says nothing about a real disk. In a checkout, `kuda verify examples/verify_wal.kd` checks the recovery of a log and an expiry time.

#### Choose a platform

`kuda build -o <output>` compiles a package for the platform that the compiler runs on. `--platform` chooses another one:

```sh
./bin/kuda build --platform=linux/arm64 -o ./hello-arm examples/hello_cell.kd
./bin/kuda build --platform=darwin/arm64 -o ./hello-mac examples/hello_cell.kd
./bin/kuda build --platform=windows/amd64 -o ./hello.exe examples/hello_cell.kd
```

`kuda targets` lists the platforms and what each one leaves out. For an iPhone and its simulator, see [iOS apps](../../docs/NATIVE.md#ios-apps). `kuda run` works for the host platform only. To start a program for another one, move it there or use an emulator.

There is a second, smaller native compiler for one file with a numeric kernel. You get it when the output comes last and there is no `-o`:

```sh
./bin/kuda build --target=native --platform=linux/amd64 kernel.kd kernel
```

This manual calls it the single-file driver. It covers other parts of the language: it builds iterator methods, `u128` and closures of its own, but no imports, tasks, function types or enum values with data. It has other platforms too, and an unknown `--platform` prints the list. Everything else in this manual is about builds with `-o`.

#### Build for Windows

`--platform=windows/amd64` writes a program for 64-bit Windows directly, with no Windows SDK. It uses the system libraries for Unicode paths and arguments, redirected streams, memory maps, clocks, and TCP and UDP sockets. For windows, pens and sound, see [Windows on a screen](../../docs/NATIVE.md#windows-on-a-screen).

- `par`, channels and `alt` work as on Linux. See [Tasks on Windows](#tasks-on-windows).
- The build refuses the options `--seal`, `--tape`, `--facts`, `--instrument`, `--pprof` and `--io=uring`.
- Network addresses are numeric, such as `127.0.0.1:8080` or `[::1]:8080`. A process can have 1,024 open sockets and wait for 256 at once.
- The program supports address randomization (ASLR) and commits a stack of 64 MiB at its start.
- A file replacement goes through to the disk. A directory sync checks the folder but cannot flush it as on Linux.
- A program keeps the low 8 bits of its status, as on Linux: `os.exit(300)` gives 44, and 256 gives 0.
- A path of 260 characters or more fails with error 36, unless it starts with `\\?\`.
- `fs.mode` gives a file the permissions 0666, or 0444 if it is read-only, and a folder 0777.

Three functions help a program that runs on several systems:

| Function | Use |
|---|---|
| `os.windows()` | True in a program for Windows |
| `path.ToSlash(name, buf)` from `std.path` | Turns `\` in a path from the command line into `/`. Elsewhere it returns the text unchanged. It returns an empty text if `buf` is too small. It does not check that the path is allowed. |
| `fs.open_new(path)` | Creates a file and never replaces one: error 17 means that the name exists. On Linux the file has mode 600, less the umask. Close the descriptor when you are done. |

`proc.run`, `proc.spawn` and `proc.exec` start another program on Windows:

- Give the path of the program with its extension, as in `proc.run("./tool.exe", ...)`. If Windows cannot start it, the call fails with the error, such as 2 for a missing file. On Linux and macOS the call succeeds then, and the status is 127.
- A `.bat` or `.cmd` file fails with error 8. Windows would start `cmd.exe`, which splits the arguments by other rules, so a part of an argument could run as a command.
- The path and the arguments together have at most about 32,000 characters. More fail with error 7.
- `proc.exec` waits for the other program and ends with its status, because a Windows process cannot replace its program.
- `proc.run` keeps the input of the child in the folder for temporary files. Windows deletes that file when the last program closes it.
- The child gets three standard streams, and no file or connection that this program opened. If the processor stops it, the status is the one of Linux, such as 139 after a stack overflow.

`proc.start_pipes` starts an ordinary child with separate stdin and stdout pipes. Pass an empty environment list and an empty working directory to inherit both. Other values return error 38. Close both pipe ends and collect the exit status with `proc.wait_nb`, or stop the child with `proc.cell_kill_wait`. Serialize process launches and waits in the supervisor. For an isolated worker use `std.cell.SpawnPinned`.

`proc.fork` and `proc.start` fail with error 38.

#### Tasks on Windows

Programs with `par`, channels and `alt` need no change for Windows:

```kuda
pkg main

func send(to: chan<i32>) {
    for i in 0..3 { to <- i * 10 }
}

func show(from: chan<i32>) uses /io/stdout:wo {
    for i in 0..3 { println("got {}", <-from) }
}

func run() uses /io/stdout:wo {
    let items = chan<i32>(4)
    par {
        send(items)
        show(items)
    }
}

func main() uses /io/stdout:wo { run() }
```

```sh
./bin/kuda build --platform=windows/amd64 -o ./items.exe items.kd
```

The [limits](#runtime-limits) are those of Linux, such as 128 tasks at the same time. With `@budget(threads = 1)` the tasks also run in the same order. `@budget(threads = N)` sets the number of threads, from 1 to 64, and without it there are four.

A task that waits in `net` lets the other tasks run. A thread with no task to run waits in Windows until there is work, in `WaitForMultipleObjects` or, if its tasks wait for sockets, in `WSAPoll`.

These points differ from Linux:

- `clock.sleep_ms` lets the other tasks run. On Linux it stops every task of its thread. In a program without tasks it returns at once.
- A program that uses `net` without `par`, `chan` and `alt` has one thread and no scheduler, so a wait in `net` stops the whole program.
- `net.listen("unix:/path")` and `net.dial("unix:/path")` fail with error 97.
- `net.poll` can return up to 1 ms late when a descriptor has news that the caller did not ask for.
- A task takes 1.25 MiB of memory when it starts. A later task uses the same memory again.
- Use the functions of `window` from `main` only. Windows sends the events of a window to the thread that opened it, and `main` stays on the first thread.
- The build refuses `net.wss_dial`, `net.wss_send`, `net.wss_close` and `window.caption` with `KD2415`. They wait inside Windows, which would stop the other tasks of the thread.

#### Send binary messages from a Windows window

A program for Windows can open a secure WebSocket (`wss://`) to a server and send binary messages:

```kuda
pkg main

func main() uses /window:rw, /net:rw, /io/stdout:wo {
    guard window.open("Sender", 320, 120, true) else {
        return
    }
    defer window.close()
    window.caption("Connecting")
    let link = net.wss_dial("example.org", 443, "/controller", "")
    if link.err != 0 {
        println("no connection: error {}", link.err)
        return
    }
    defer net.wss_close(link.val)
    window.caption("Connected")
    let sent = net.wss_send(link.val, b"hello")
    if sent.err != 0 {
        println("not sent: error {}", sent.err)
    }
}
```

| Call | Use | Row of `main` |
|---|---|---|
| `net.wss_dial(host, port, path, bearer) -> !i32` | Opens a connection. `host` is a DNS name and `path` starts with `/`. `bearer` goes into the `Authorization` header, and an empty one omits it. The result is the handle of one of 16 connections. | `/net:rw` |
| `net.wss_send(handle, bytes) -> !usize` | Sends one binary message, which cannot be empty | `/net/tcp:wo` |
| `net.wss_close(handle)` | Says goodbye to the server and frees the handle. Call it after a send error too. | `/net/tcp:stat` |
| `window.caption(title) -> bool` | Changes the title of the open window. It is false if no window is open or the title is empty. | `/window:rw` |

The runtime uses WinHTTP over TLS. Windows checks the certificate and the host name, and a program cannot turn that off. A redirect is refused. The handles are not those of TCP sockets, so `net.write` and `net.close` do not take them.

`net.wss_dial` looks up the name of the host, so `/net/tcp:rw` alone does not allow it (`KD4201`).

| Error | Meaning |
|---|---|
| 5 | Windows refused to prepare the request |
| 9 | The handle is not open |
| 22 | The host, port, path, bearer or message is not valid |
| 24 | 16 connections are open |
| 71 | The server did not change to a WebSocket |
| 104 | The server did not answer, or the connection broke |
| 111 | The host name is unknown, or the server cannot be reached |
| 129 | Windows could not make a secure connection: it refused the certificate of the server, or the server does not speak TLS |

These limits hold:

- **Nothing reads the connection.** There is no call to receive. A server that waits for an answer to its pings can drop the program, and one that sends much can get stuck.
- **A dial can block for up to 13.5 s:** 3 s to look up the name, 4 s to connect, 1.5 s to send the request and 5 s for the answer. The window does not react in that time.
- `net.wss_close` waits up to 1 s for the goodbye of the server. That gives the server time to read the last message.
- **Only the failures have run on Windows so far.** On Windows 11 with servers on 127.0.0.1: the input checks pass, a closed port gives 111 after about 2 s, and a self-signed certificate and a server without TLS give 129. A dial that succeeds, a send, the goodbye and `window.caption` have not run on Windows.
- A program with `par`, `chan` or `alt`, in its own code or in an imported package that is not bundled with the compiler, cannot use the four calls (`KD2415`).
- `net.wss_dial`, `net.wss_send` and `net.wss_close` build only for `windows/amd64`. On Linux and macOS, `window.caption` returns false.

#### Run the compiler on Windows

The compiler itself is one of these programs:

```sh
./bin/kuda build --platform=windows/amd64 -o ./kuda.exe kudac/standalone
```

- On Windows it builds for `windows/amd64` by default and takes paths with `\` or `/`. For example, run `kuda.exe build -o enamel.exe examples\selena\graph` in the top folder of the archive. The Selena driver finds the shaders beside a graph with both kinds of slashes.
- `run` and `test` build their program in the folder that `TMPDIR`, `TMP` or `TEMP` names.
- `kuda get` stops there with `kuda get is not supported on windows/amd64`.

#### Read a request without a scheduler

`net.try_peek(fd, dst)` copies up to `dst.len` bytes from a TCP connection, leaves them there, and does not wait. It needs `/net/tcp:ro`. Error 11 means that nothing has arrived. A count of 0 means that the other side has finished, or that `dst` is empty.

`net.try_read(fd, dst)` does the same and takes the bytes. `net.try_write(fd, src)` sends what fits and returns that count, which can be less than `src.len`. It needs `/net/tcp:wo`, and error 11 means that there is no room now.

`std.web` reads an HTTP request with a fixed length in two steps:

1. Call `web.ReadFixedHead(fd, buf, timeoutMs)`. Check the route, the permissions and the declared length before you go on. State 0 means that the body is not complete.
2. Pass the same bytes at the start of a large enough buffer to `web.ReadFixedBody(fd, buf, head, timeoutMs)`. Read `buf[msg.body..msg.used]` only in state 1.

Each read has its own timeout. Close the connection after one request. The functions refuse a chunked body.

#### What the checker covers

`check`, `verify` and `build` run the checker on each local package, one package at a time. The compiler then resolves calls and types across packages. The checker finds many mistakes in code that it can see directly, but it is not a complete proof. The table shows how far each rule goes:

| Subject | What the checker does | What it does not see |
|---|---|---|
| Borrows and `linear` values | Follows moves and borrows of locals, each branch at the end of a scope, and typestate transitions. Reports unsafe cleanup and cancellation. | Aliases and indirect calls |
| Errors | Reports unhandled results, a wrong `?` and an incomplete `match` | |
| `@fsm` | Checks the first state, the transition names, states that nothing reaches, and states without a way out that are not terminal | |
| `@no_panic` | Follows direct calls in the package. Accepts a division by a nonzero literal, or a return right after a guard against zero. | Longer proofs and indirect calls. `check` and `build` refuse the operation with `KD3204`. |
| Traits and types | Compares method signatures, checks bounds, and refuses a type that contains itself. Checks `@wire` sizes and bit counts when it knows the field sizes. | |
| Units | Follows products, ratios and integer powers of `@unit` types and constants, and square roots of even powers | Inferred types and indirect calls. The native compiler does not build a type alias with a unit. |
| Fused loops | For `@prove_fused` and `@assert_fact(fused = true)`, requires one iterator loop with one step, no inner loop and no copy (`KD3401`) | The native compiler does not build iterator methods, so this rule serves `check` of a file and the single-file driver |
| `par` groups (`KD3006`, `KD3007`) | Compares literal arena sizes and the number of branches with `@budget`. Finds two branches that use one captured name if one of them writes it. The build refuses a branch that can call a function value. | Aliases, methods and other packages |
| Unsafe code | Asks for a separate capability for raw pointers, device memory, foreign calls and assembly. Read access to `/unsafe/mmio` does not allow a raw pointer. | |

The rules for unsafe calls go by the names `raw`, `ffi`, `asm` and `mmio`. A local with such a name is fine: `raw.as_str()` with a parameter `raw` is a plain method call and needs no capability.

#### Budgets for stack and steps

`@budget(stack = 4KiB)` before a function limits its stack. The checker estimates the stack from the declared types and stops with `KD8003`. A build then checks the real frames along the longest chain of direct calls. `check` applies both limits for the platform it runs on. A build with other options can have larger frames and still fail.

`@budget(steps = 100)` limits the number of statements, direct calls and loop rounds. `KD8005` means that the limit is exceeded, or that the checker found no bound. It knows the bound of a range with literal ends, and of a `while` whose body only counts, such as `var i: usize = 0` and then `while i < 10 { i += 1 }`. For any other loop put `@loop_bound(10)` before the function.

A recursive function needs `@stack_bound(128B)` for a stack estimate. Its number of steps has no proven bound.

`@loop_bound` and `@stack_bound` are promises that you make. Nothing enforces them at run time. Steps are not a measure of time.

#### Check code that handles secrets

`@constant_time` before a function promises that the time it takes does not depend on the values of its arguments. The lengths of slices are public. Every other argument counts as a secret.

`check` and `build` refuse such a function with `KD4401` if it, or a function that it calls, has one of these:

- A division or a remainder that the machine code does with a hardware instruction, because its time depends on the numbers.
- A branch, a loop bound or an `assert` that depends on a secret.
- An index or a slice bound that depends on a secret.

```text
keys.kd:6 near 'Pick': KD4401 @constant_time violated in main.Pick: variable-latency div at +0xe (amd64)
```

- `check` and `build` look at the functions that the program uses. For a library without `main`, and for a function that nothing calls, use `kuda verify`, which checks the source only.
- `--tape` and `--instrument=counts` skip this check, and the build prints a note.
- `check`, `build`, `verify`, and `facts --json` also audit callees of single `return g(x)` tail-call wrappers and inlined callees.
- The check does not follow a secret that a called function writes through a `&mut` argument or into a slice. A variable that is filled that way counts as public in the caller, so a branch on it passes. Return the value instead, or keep the code that branches out of the function with `@constant_time`.
- **The check finds known causes. It does not measure time**, and it knows nothing about a certain processor.

### Rules that reject a silent zero

Each rule here refuses a program that would otherwise read a zero or lose a failure without a word. `check`, `verify` and `build` apply them to each function in a package.

| Code | The checker rejects | Write this instead |
|---|---|---|
| KD3203 | A call that can fail, used as a statement | Pass the error on with `?`, handle the result, or write `let _ = call()` |
| KD2016 | A function that declares a value and can reach its closing brace | End each path with `return`, `fail` or `panic` |
| KD2415 | A value as the last expression of such a function, as in `func f() -> i32 { 5 }` | Write `return` before the value |
| KD2018 | A declaration without a first value, or a record literal without a field, if the type has no zero value | Give a value |
| KD2301 | A `match` on integers, floats or texts without a `_` arm and without an arm that is a name. A `match` on an enum or a `bool` that misses a case. An arm with a condition does not count. | Add the missing arm or a `_` arm |
| KD2402 | An implicit conversion that can lose values: between integers, from `f64` to `f32`, or from a float to an integer | Cast with `as` |
| KD2015 | A struct, an array, an optional or a result as an argument of `print`, `println`, `eprint` or `eprintln` | Print the fields, or test the optional first |
| KD2015 | An operator with a `bool` on one side and a number on the other, such as `flags & 4 == 0`, `f + 1` or `f == 1`. Also a `bool` on both sides of `+ - * / % << >> < <= > >=`, and `-f` and `~f`. | Put parentheses around the bit operation: `(flags & 4) == 0`. Cast to mix them on purpose: `(f as u8) ^ 0x5a`. |
| KD2015, KD2020 | A struct, a tuple, an array, a slice, a text or an optional where the program needs a number or a `bool`: an index, a bound of a slice or a range, the condition of `assert` and `while`, the argument of `os.exit`, the operand of `-`, `~` and `!` | Read the field or the element that you mean, or test `has_val` |
| KD2017 | `.val` of an optional that no test covers | Test `has_val`, `is_some()` or `is_none()` first, or use `??` or `unwrap_or` |
| KD2002 | A `{name}` in a printed text that names nothing in scope | Correct the name |
| KD3007 | A package variable that one `par` branch stores and another branch uses, also through a function that the branch calls | Use `atomic` operations, send the state through a channel, or mark the variable `@guarded` |
| KD2004 | A whole number that its type cannot hold, such as `let v: u8 = 300`, and a negative literal for an unsigned type | Write a value of the type, use a wider type, or cast: `300 as u8` |
| KD2401 | A whole number above the range of `u64`, and a float that is too large for its type or so small that it rounds to zero | Write a value of the type |

**KD2016.** A `while true` loop without `break` does not reach the closing brace.

**KD2018.** These types have no zero value: a reference, a record with a field of such a type and no default, a tuple with an element of such a type, an array of such a type, an enum whose explicit numbers all differ from zero, and an enum with data if the data of its first variant has none. The rule covers declarations inside functions. Of the package variables it covers only those of a tuple type.

**KD2402.** An integer converts by itself to a type of the same signedness that is at least as wide, and an unsigned integer also to a wider signed type. `usize` and `isize` count as 64 bits. The rule covers first values, assignments, arguments, record fields and returns when both types are known.

**KD2004.** The type of a literal is its suffix, or else the type that its place expects: the declared type, the parameter, or the other operand. With neither, a whole number is an `i64`. A minus sign directly before the literal reaches the lowest value of a signed type, so `let v: i8 = -128` is accepted. A [constant](#constants-and-float-output) without a type follows the same rule: with `const C = 300`, `let w: u8 = C` is refused.

A hexadecimal or binary literal follows the same ranges: `0xff` is not an `i8`. The first value of a package variable follows them too, also when it is a sum: `var v: u16 = 65000 + 536` is refused.

A cast takes an operand of any type and cuts it. So `300 as u8` is 44, `-1 as u64` is the highest `u64`, and `(1000 / 4) as u8` is 250, because the expression in parentheses is not computed as a `u8`.

**KD2401.** `1.0e-400` is too small for `f64`, and `1.0e-46` for `f32`. A literal that rounds to a value below the smallest normal number is accepted, for example `4.9e-324`.

**KD2015 on an operator.** `==` and `!=` bind tighter than `&`, `^` and `|`, as in C, so these two conditions mean something else than they seem to say:

| Written | Means |
|---|---|
| `flags & 4 == 0` | `flags & (4 == 0)` |
| `back[k] != out[k] ^ 0x5a` | `(back[k] != out[k]) ^ 0x5a` |

The rule also covers the assignment forms, such as `n += f`, and the values of constants and package variables.

`&`, `|`, `^`, `==` and `!=` accept a `bool` on both sides. `&` and `|` always compute the right side: `f & ready()` calls `ready` even when `f` is false, and `f && ready()` does not. A constant or package variable without a type is a `bool` when its value is one.

These forms still build: an enum with a `bool` or a number, `!n` for a number `n`, a number as an operand of `&&` or `||`, and `!flags & 4 == 0`, because `!flags` is a `bool`. A message calls a number without a suffix `integer` or `float` when the checker does not know its width.

**KD2017.** A presence test covers these places:

- the body of an `if` or a `while` that tests the optional
- the statements after a `guard` on it, and after an `if` whose taken branch ends with `return`, `fail`, `break` or `continue`
- the right operand of `&&` after the test, or of `||` after its negation
- the statements after `assert(x.has_val)`
- the statements after a store of `some(...)` or of `has_val = true`

`item == none` and `item != none` are tests too. A store to a name in the tested expression ends the test, and so does taking `&mut` of it. A loop ends the tests that its body can change. The tested expression cannot contain a call, so bind the result of a call to a local first.

The checker knows that a value is optional from a declared type, a parameter, a record field, an element, or the result of a function in the same package. It does not know the result type of a function in another package. Write the type to have such a result checked:

```kuda
import std.text

func beforeEqual(line: []u8) -> usize {
    let at: ?usize = text.Find(line, b"=")
    guard at.has_val else { return 0 }
    return at.val
}
```

**KD3007.** The checker follows direct calls to functions in the same package to any depth and reports each variable once. It does not follow methods or calls into other packages, and it does not see a store through a pointer or slice that a branch passes on. A branch that can call a function value stops the build (`KD2415`).

`@guarded` before a `var` states that the program orders the access itself, for example with a channel that holds one token. The checker then accepts access through calls and **does not verify the statement**. It still refuses two branches that both name the variable themselves.

```kuda
struct Session { user: u64 }
@guarded
var sessions: [64]Session
```

Parentheses around the target of a store change nothing: `(n) = 1` follows the rules of `n = 1`.

**KD3306.** A loop body cannot store to the source of its loop, and it cannot give the source away for a store. For `for i in n..4` or `for x in xs`, each of these stops the build:

- `&mut n`, `&mut xs`, or a part such as `&mut xs[0]`
- `xs` or a part such as `xs[1..3]` as the argument of a `[]mut T` parameter
- a method on `n` or `xs` whose receiver is a `&mut T` or a `[]mut T`

The rule covers a loop over the plain name of a local or a parameter, and a range that starts with such a name. It does not cover a loop over a field, a slice expression or a package variable, or the end of a range.

The rule goes by names: with `let r = &mut n` before the loop, `*r = 3` in the body builds. The program reads the range or the slice once, at the start of the loop, so such a store does not change how often the body runs. To change an array while you go over it, use the indexes: `for i in 0..xs.len { zero(xs) }`.

### Arguments for reference parameters

A parameter of type `&T` or `&mut T` takes a reference to a `T`. `check` and `build` refuse any other argument with `KD2015`. The messages name `usize` as `u64`:

| Argument | Parameter | Result |
|---|---|---|
| `n`, a `usize` | `&mut usize` | `KD2015 type mismatch: expected &mut u64, found u64` |
| `n`, a `usize` | `&usize` | `KD2015 type mismatch: expected &u64, found u64` |
| `&b`, where `b` is a `u8` | `&usize` | `KD2015 type mismatch: expected &u64, found &u8` |
| `&n` | `&mut usize` | `KD2015 type mismatch: expected &mut u64, found &u64` |
| `&mut n` | `&usize` | Accepted |

A function can pass its `&mut T` parameter on as `&T` or `&mut T`, and its `&T` parameter only as `&T`. A method call takes the reference to its receiver for you. The name of an arena is a `&mut` reference. In the same way a `[]mut T` can stand for a `[]T`, and not the other way.

Unary and binary arithmetic, ordering, bitwise, and logical operators reject `&T`, `&mut T`, and `chan<T>` with `KD2015` (dereference references explicitly with `*p`). Only `==` and `!=` between matching reference or channel types, and `??`, are accepted; reference equality preserves array lengths and handles inferred locals.

### Stores through something held for reading only

A program holds a value for reading only through a `&T`, a `[]T`, a `str`, a `let`, a parameter or a loop variable. `check` and `build` refuse a store through any of them:

| Program | Message |
|---|---|
| `*p = v`, `p.f = v` or `p.a[i] = v`, where `p` is a `&Box` | `KD3005 cannot assign through immutable &Box` |
| `xs[i] = v` or `xs[i].f = v`, where `xs` is a `[]u8` | `KD3005 cannot mutate through immutable []u8` |
| `x = v`, or `x.f = v` and `x[i] = v` for a struct or an array `x`, where `x` is a `let`, a parameter or a loop variable | `KD3005 cannot assign to immutable binding "x"` |
| `&mut x`, `&mut x.f` or `&mut x[i]` for the same `x` | `KD3005 cannot take &mut of immutable binding "x"` |
| `x` for a `[]mut u8`, where `x` is an array in a `let` | `KD3005 cannot take []mut u8 of immutable binding "x"` |
| `xs as []mut u8`, where `xs` is a `[]u8` | `KD3005 cannot cast []u8 to []mut u8` |
| `xs` for a `[]mut u8`, where `xs` is a `[]u8` | `KD2015 type mismatch: expected []mut u8, found []u8` |
| `x.Grow()`, where `Grow` has a `&mut` receiver and `x` is a `let` | `KD2015 cannot call &mut method Box.Grow on immutable binding "x"` |
| `atomic.add_i64(p, 1)`, where `p` is a `&i64` | `KD2015 type mismatch: expected &mut i64, found &i64` |
| `(&x) as *mut usize`, where `x` is a `let` | `KD3005 cannot cast a read-only reference to mutable` |

`+=` and the other compound stores follow the same rules. To allow a store, declare the name with `var`, write `mut` before the name of the parameter, or give the parameter the type `&mut T` or `[]mut T`:

```kuda
struct Box { n: i64 }

func grow(b: &mut Box) { b.n = b.n + 1 }
func fill(xs: []mut u8) { xs[0] = 9 }
func next(mut n: usize) -> usize { n = n + 1; return n }
```

These programs are valid:

- `let p = &mut x` and `let s = a[0..4]`, where `x` and `a` are a `var`. The name keeps its first value, and `*p = v` and `s[0] = v` change `x` and `a`.
- `p = q` for a parameter of type `&mut T` or `[]mut T`
- `h.p.n = v`, where `h` is a `let` and its field `p` is a `&mut Box`

Two limits: these rules read the code that a build compiles, so a mistake in a function that `main` does not reach is not reported, and the language server does not report them either. An address that became a number loses the rule: a store through `((&x) as *usize) as usize as *mut usize` is not refused.

### Views that outlive their storage

`check` and `build` refuse a program that lets a view leave the function or the
block that owns its storage (`KD3002`). A view is a `&T`, a `[]T` or a `str`,
also inside a struct, a tuple, an enum, an optional, a result or an array:

~~~kuda
struct Held { view: []u8 }

func Make(p: []u8) -> Held { return Held.{ view: p } }

func lost() -> Held {
    var room: [8]u8
    let v = room[..]
    let h = Make(v)
    return h
}
~~~

~~~text
app/main.kd:11:12: KD3002 at byte 187: escaping or overlapping borrow
~~~

`room` ends with `lost`, so the caller would read memory that another call uses.
Let the caller own the array and give a view of it to the function, or return
the array itself. A view of a parameter can be returned, because the caller owns
that storage.

| The view leaves | Example |
|---|---|
| As a result | `return h`, `return some(v)`, `return (v, 1)` |
| In an error | `fail Bad.Text(v)`, and `read(v)?` if the error can hold `v` |
| In a package variable | `kept = v`, `kept.view = v`, `table[0] = v` |
| Through a parameter | `out.view = v`, `*out = v`, `rows[0] = v`, `list.Push(v)` |
| In a variable of an outer block | `h = Make(v)` in an `if`, a loop or an `arena` block |
| Over a channel that a parameter gives | `c <- v` |

The checker reads the body of each function that a program calls, also in
imported packages and in the bundled library. So a result borrows only from the
arguments that it can come from. For the result of a function value, a trait
bound and an `extern` function it goes by the types. "Results that hold a view"
in `docs/SPEC.md` has the rule.

A table keeps its slots and its contents apart. The slots of this one end with
`word`, but the texts in it do not, so `word` can return one of them:

~~~kuda
import std.collections

func word(n: i64, text: str) -> str {
    var slots: [16]collections.MapSlot<i64, str>
    var m: collections.Map<i64, str>
    m.Init(slots[..])
    let _a = m.Put(1, "one")
    let _b = m.Put(2, text)
    return m.Get(n) ?? "many"
}
~~~

#### Two arguments of one call

A call may not get two views of the same storage if it can change one of them.
Fields, constant indexes and ranges that share a bound count apart, so this
program is right:

~~~kuda
struct Hash { words: [8]u32, block: [64]u8 }

func load(words: []mut u32, block: []u8) { words[0] = block[0] as u32 }

func step(h: &mut Hash) { load(h.words[..], h.block[..]) }
~~~

| Arguments, if the first can change | Result |
|---|---|
| `b[0..8]` and `b[8..12]`, or `b[..m]` and `b[m..]` | Accepted |
| `b[0..8]` and `b[4..12]` | `KD3002` |
| `&mut b[i]` and `&mut b[j]` | `KD3005 mutable reference overlaps another reference in this call` |

#### Still accepted, although wrong

The check does not find the mistakes in this section. The examples use this
type and this function:

~~~kuda
struct Held { view: []u8 }

func Put(h: &mut Held, v: []u8) { h.view = v }
~~~

**A function that keeps its parameter in a package variable.** The call
`Keep(room[..])` passes, and `kept` then shows memory of `f` after `f` ends:

~~~kuda
var kept: []u8

func Keep(p: []u8) { kept = p }

func f() {
    var room: [8]u8
    Keep(room[..])
}
~~~

**A store by a function that the compiler does not know.** That is a method of
a type with a trait bound, an `extern` function, and a function that is in a
field of a parameter or that another function puts in a package variable:

~~~kuda
struct Tool { put: func(&mut Held, []u8) }

trait Sink { func Set(self: &Self, h: &mut Held, v: []u8) }

func run<T: Sink>(s: &T, t: &Tool, h: &mut Held) {
    var room: [8]u8
    s.Set(h, room[..])
    t.put(h, room[..])
}
~~~

**A view of a local that such a method gives:**

~~~kuda
trait Bytes { func View(self: &Self) -> []u8 }

func f<T: Bytes>(t: T) -> []u8 {
    let own = t
    return own.View()
}
~~~

**An `if`, or a `match` with a block in an arm, that is an argument itself.**
With `let v = if ...` and `Put(h, v)` the check finds it:

~~~kuda
func f(h: &mut Held, p: []u8) {
    var room: [8]u8
    let own: []u8 = room[..]
    Put(h, if p.len > 3 { own } else { p })
}
~~~

**A view that the condition of a `while` gets from the body of the loop:**

~~~kuda
func Kept(h: &mut Held, v: []u8) -> bool { h.view = v; return v.len > 3 }

func f(h: &mut Held, p: []u8) {
    var room: [8]u8
    var v = p
    while Kept(h, v) { v = room[..] }
}
~~~

**Views that `storage.copy` copies:**

~~~kuda
func f(rows: []mut []u8) {
    var room: [8]u8
    var own: [1][]u8 = [room[..]]
    let _n = storage.copy(rows, own[..])
}
~~~

**A method that changes its receiver while an argument is a view of it:**

~~~kuda
struct Buf { data: [8]u8, first: u8 }

func (b: &mut Buf) Take(v: []u8) { b.data[0] = 1; b.first = v[0] }

func f() {
    var s: Buf
    s.Take(s.data[..])
}
~~~

**Two mutable views of one storage that meet by way of names, fields or a
struct.** Between two arguments the check compares the storage that they name.
`two(b[0..4], b[2..6])` and `two(a, a)` are refused, but the calls of `two` here
pass:

~~~kuda
struct Pair { x: []mut u8, y: []mut u8 }

func two(x: []mut u8, y: []mut u8) { x[2] = 1; y[0] = 2 }

func f() {
    var b: [8]u8
    let a = b[0..4]
    let c = b[2..6]
    two(a, c)
    two((a), a)
    let s = Pair.{ x: b[..], y: b[..] }
    two(s.x, s.y)
}
~~~

**The same in one call, if the function comes from an imported package:**

~~~kuda
import app.buf

func f() {
    var b: [8]u8
    buf.Two(b[0..4], b[2..6])
}
~~~

**A reference from a call, next to what it can point to.** The check knows that
`w` points to some part of `a`, but not to which one:

~~~kuda
func same(x: &mut i64) -> &mut i64 { return x }

func add(x: &mut i64, y: &mut i64) { *x += 1; *y += 1 }

func f() {
    var a: i64 = 0
    let w = same(&mut a)
    add(w, &mut a)
}
~~~

**A closure, next to a reference that it has copied:**

~~~kuda
func run(step: &func(i64), n: &mut i64) { step(1); *n += 1 }

func f() {
    var n: i64 = 0
    let r = &mut n
    let add = |k: i64| { *r += k }
    run(add, r)
}
~~~

**A bound that another argument of the same call changes:**

~~~kuda
func low(m: &mut usize) -> i64 { *m = 1; return 0 }

func two(x: []mut u8, n: i64, y: []mut u8) { x[2] = 1; y[1] = 2 }

func f() {
    var b: [8]u8
    var m: usize = 4
    two(b[..m], low(&mut m), b[m..])
}
~~~

**An address that became a number:**

~~~kuda
func f() -> usize {
    var room: [8]u8
    return (&room[0]) as usize
}
~~~

#### Still refused, although right

The check does not follow every detail, so it also refuses some correct
programs. It refuses each example here.

**An array counts as a whole.** So do a tuple, an enum and a struct in a field.
The fields of a struct variable count apart: use those, or two variables.

~~~kuda
func f(p: []u8) -> []u8 {
    var room: [8]u8
    var xs: [2][]u8 = [p, p]
    xs[0] = room[..]
    return xs[1]
}
~~~

**A field that got a view of a local keeps it.** `return h.b` passes here. An
assignment to the whole variable, `h = Two.{ a: p, b: p }`, ends the old views:

~~~kuda
struct Two { a: []u8, b: []u8 }

func f(p: []u8) -> Two {
    var room: [8]u8
    var h = Two.{ a: p, b: p }
    h.a = room[..]
    h.a = p
    return h
}
~~~

**An argument counts as a whole.** `Next` returns a part of `text` only, but the
check gives its result all that the views in `r` lead to:

~~~kuda
struct Reader { text: []u8, room: []mut u8 }

func (r: &Reader) Next() -> []u8 { return r.text[1..] }

func f(p: []u8) -> []u8 {
    var room: [8]u8
    let r = Reader.{ text: p, room: room[..] }
    return r.Next()
}
~~~

The same holds for what a function stores. The check assumes here that `Set` can
store in the memory of `p` too, although bytes can hold no view:

~~~kuda
struct Cur { at: &mut Held, name: []u8 }

func (c: &mut Cur) Set(v: []u8) { c.at.view = v }

func f(p: []u8) {
    var room: [8]u8
    var h = Held.{ view: p }
    var c = Cur.{ at: &mut h, name: p }
    c.Set(room[..])
}
~~~

**A name in a called function lends all values that it ever had.** Here that is
`a` too:

~~~kuda
func last(a: []u8, b: []u8) -> []u8 { var x = a; x = b; return x }

func f(p: []u8) -> []u8 {
    var room: [8]u8
    return last(room[..], p)
}
~~~

**Views behind views behind views.** The check keeps the storage that a value
points to apart from what that storage points to, and from what comes after
that. All that is deeper counts as one, as in a list of lists or in a chain of
frames:

~~~kuda
struct Frame { up: ?&Frame, text: str }

func top(f: &Frame) -> str {
    let up = f.up
    if up.is_some() { return top(up.val) }
    return f.text
}

func f(p: str) -> str {
    let a = Frame.{ up: none, text: p }
    let b = Frame.{ up: some(&a), text: "b" }
    return top(&b)
}
~~~

**A `defer` can get each value that a name has in the function.** It also counts
the values from before the `defer`:

~~~kuda
func f(h: &mut Held, p: []u8) {
    var room: [8]u8
    var v: []u8 = room[..]
    v = p
    defer { h.view = v }
}
~~~

**Two tests of one condition count apart:**

~~~kuda
func f(p: []u8, own: bool) -> []u8 {
    var room: [8]u8
    var v = p
    if own { v = room[..] }
    if own { return p }
    return v
}
~~~

**A name that gets its old value back before the block ends.** The check refuses
the first assignment, because `v` lives longer than `room`:

~~~kuda
func f(p: []u8) -> []u8 {
    var v = p
    for i in 0..3 {
        var room: [8]u8
        v = room[..]
        v = p
    }
    return v
}
~~~

**A new value in the `else` block of a `guard`:**

~~~kuda
func f(p: []u8) -> []u8 {
    var room: [8]u8
    var v: []u8 = room[..]
    guard p.len > 3 else { v = p; return v }
    return p
}
~~~

**A package variable that gets a view of a local for a while.** The check does
not look at what the package variable gets after that:

~~~kuda
var now: []u8

func f() {
    var room: [8]u8
    now = room[..]
    now = b""
}
~~~

A check of one file of a library cannot follow calls into the packages that the
file imports, and lets their results pass. Check the folder instead.

### Comparisons of slices and text

`==` and `!=` work on two slices. `<`, `<=`, `>` and `>=` work on two texts.

`==` and `!=` on two slices compare the lengths and then every element. Both sides must be slices of the same element type, and the elements must be integers, `bool`, an enum or references. A `str` counts as a slice of `u8`, and a `[]mut T` compares with a `[]T`.

```kuda
func same(a: []u32, b: []u32) -> bool { return a == b }
```

`check` and `build` refuse every other pair with `KD2015`:

| Program | Message |
|---|---|
| `s != 1`, `s == true` or `s == n`, where `s` is a `[]u8` | `KD2015 incompatible operation: []u8 != i64` |
| `t == 2`, where `t` is a `str` | `KD2015 incompatible operation: str == i64` |
| `s == a`, where `a` is a `[4]u8` | `KD2015 incompatible operation: []u8 == [4]u8` |
| `s == w`, where `w` is a `[]u32` | `KD2015 incompatible operation: []u8 == []u32` |
| `ps == qs`, where both are a `[]P` and `P` is a struct | `KD2015 incompatible operation: []P == []P: a slice of P has no == or !=, compare the elements in a loop` |
| `xs == ys`, where both are a `[]f64` | the same message with `f64` |

`<`, `<=`, `>` and `>=` take two `str`, two `[]u8`, or one of each. They compare byte by byte, as unsigned numbers. If one text is the start of the other, the shorter one is the smaller one.

```kuda
func inOrder(a: str, b: str) -> bool { return a <= b }
```

`"apple" < "banana"`, `"app" < "apple"` and `"Z" < "a"` are true. This is the order of the bytes, so it does not sort the letters of a language. Every other pair is `KD2015`, such as `s < 1` or two `[]u32`.

A `match` on a slice follows the same rules as `==` for each pattern. Slices of structs, floats, arrays and slices have no `==`, because the comparison reads bytes: a struct can have unused bytes between its fields, and two floats can be equal with different bytes. To compare two arrays, or an array with a slice, write `a[0..4]`.

### Messages from a failed check at runtime

A failed check writes one line to standard error, and the program stops with status 70:

```text
calc.kd:4: assertion failed: Add(2, 2) == 5
calc.kd:9: index out of range
calc.kd:12: slice bounds out of range
calc.kd:15: division by zero
calc.kd:18: assertion failed: 3 of 4 rows
calc.kd:21: panic: no route to worker-0007
```

The last two lines come from an `assert` with a text and from `panic`:

```kuda
assert(rows == 4, "{rows} of 4 rows")
panic("no route to worker-{id:04}")
```

The text is a string literal with the [fields](#print-values-in-a-text) of `println`. The fields of an `assert` run only if the condition is false. A function that ends in `panic` needs no `return`. Neither call needs a capability. A `@realtime` function can use only a text without fields (`KD3405`).

- After a failed check, `defer` does not run.
- The file is relative to the folder that holds `kuda.toml`. Without a manifest it is the last folder and the file name. So the program does not depend on where the checkout lives.
- The single-file driver prints `line N:` for an `assert` and no place for the other checks. A division by zero there also ends with the signal of the processor, which a shell reports as 136.
- An error number that cannot enter a typed error set prints `error number is in the range of typed errors`. See [The error code at run time](#the-error-code-at-run-time).
- A stack overflow in a task prints `stack overflow`. A worker thread that cannot start prints `cannot start a worker thread`.
- A program without checks carries no message text. A division by a nonzero literal has no check.
- A program built with `--tape` also prints the callers. See [Look inside a replay](#look-inside-a-replay).

An error that leaves `main` through `fail` or `?` writes no message. It only sets the exit status.

## Count calls and loop iterations

`--instrument=counts` builds a program that counts how often its functions and loops run:

```sh
./bin/kuda build --instrument=counts -o ./counted kudac/standalone/testdata/counts.kd
./counted
```

When `main` returns, the program writes the counts to standard error:

```text
kuda-count profile.main:call#0 line=7 count=1
kuda-count profile.main:loop_entry#0 line=10 count=1
kuda-count profile.main:source_elem#0 line=10 count=5
kuda-count profile.work:call#0 line=3 count=4
kuda-count profile.work:loop_entry#0 line=4 count=4
kuda-count profile.work:source_elem#0 line=4 count=8000
kuda-count profile.touch:call#0 line=2 count=8000
```

| Counter | Counts |
|---|---|
| `call` | Entries to a function |
| `loop_entry` | Times that the program reached a loop |
| `source_elem` | Iterations that entered the body of a loop |

- A counter stops at the largest unsigned 64-bit value.
- The counts cover the code of the application that `main` reaches, not the helper functions of the runtime.
- A program that ends in a failed check or in `os.exit` prints no counts.
- The build refuses a program with `@realtime` (`KD3402`).

### Use vector values

`Vec<T,N>` holds `N` numbers, and one operation works on all of them:

```kuda
pkg example

func main() {
    let a: Vec<i32,4> = simd.make(1,2,3,4)
    let b: Vec<i32,4> = simd.splat(3i32)
    assert(simd.reduce_add(a*b) == 30)
}
```

The lane count is a power of two from 2 to 64, and a vector has at most 64 bytes. Other shapes give `KD2410`.

| Form | Meaning |
|---|---|
| `a < b` | A comparison gives a `Mask<N>` |
| `simd.select(mask, a, b)` | Takes each lane from `a` where the mask is true, otherwise from `b` |
| `simd.load(xs, offset)`, `simd.store(xs, offset, v)` | Read or write `N` elements from the element `offset`. A store needs a `[]mut` slice |
| `simd.load_masked(xs, offset, mask, fill)` | Reads only the lanes where the mask is true. The others keep the value of `fill` |
| `simd.gather`, `simd.scatter` | Read or write one element for each active lane, at the index in that lane |
| `simd.reduce_add(v)` and other reductions | Combine the lanes in the order of the source |
| `simd.fma(a, b, c)` | Multiplies, rounds, then adds and rounds again |
| `vec4f`, `vec4i`, `vec16u8` | Short names for common shapes. Each takes one value or all lanes |
| `mat4f` | A matrix of four columns, each a `vec4f` |

By default the program uses SSE2 or NEON instructions for supported arithmetic and for `simd.select` on whole blocks of 16 bytes. `simd.select` keeps the bits of each element, also those of a negative zero or a NaN. Short vectors use scalar instructions.

`--simd=scalar` turns off packed arithmetic on vectors and the [loop optimizations](#loops-that-handle-16-bytes-per-step). Any other value than `auto` and `scalar` gives `KD2414`.

`vectors.kd` uses masked access, a scene transform, integer saturation and reductions:

```sh
./bin/kuda run kudac/standalone/testdata/vectors.kd
```

A masked operation checks the bounds of its active lanes only. `kuda verify` looks for a vector access that can leave its slice, and reports the call site:

```text
m.kd:2:65: slice_bounds COUNTEREXAMPLE at byte 73
```

It tries empty slices for loads and stores, and checks fixed arrays, literal offsets, and masks and indices that are written as literals. A computed index or mask still has its check at run time. A vector call that can fail this check counts for `@no_panic` (`KD3204`). In a `@constant_time` function, use fixed offsets and masks that do not depend on a secret.

## Sign and verify a sealed program

```sh
kuda mod keygen --out release.key
kuda build --seal=strict --facts --sign-key=release.key -o hello examples/hello_cell.kd
kuda verify-receipt --require-signed --pubkey "$TRUSTED_PUBLIC_KEY" --require-facts ./hello
```

Keep `release.key` private. Give the verifier the 3904 hexadecimal digits of the ML-DSA-65 public key through a trusted channel. Set `TRUSTED_PUBLIC_KEY` to that value. `--require-signed` requires `--pubkey`, and refuses an unsigned program, a different signer or a change to the signed manifest or loaded program image.

When you combine `--seal` and `--facts`, the compiler includes the SHA-256 digest of the exact [facts file](#the-facts-file) in the embedded receipt. The optional signature covers that digest too. The facts report the size of the finished executable, including its receipt.

`--require-facts` reads `<binary>.facts.json` beside the executable. It requires a regular file and refuses symbolic links. It exits with status 1 if the receipt lacks the digest, the file is missing or unreadable, or any byte differs. Keep the file as written, including its final newline. The verifier takes the digest from the executable, so it needs no separate `.seal.json` file.

For a receipt with this field, `--json` returns `facts_sha256` and `facts_verified`. Without `--require-facts`, the verifier leaves the file unopened and reports `facts_verified: false`. This lets you inspect a binary on its own. A match establishes which report the build produced. It does not repeat the compiler's analysis or prove a particular run correct.

Without a pinned key, `verify-receipt` can report the manifest of an unsigned program or check a signed program against its own embedded key. Neither identifies a trusted signer. Use `--json` for machine-readable results. Add `--require-ct` or `--require-rt` to require at least one verified constant-time or real-time function respectively. These fields count annotated functions only. The `max_stack_bytes` estimate covers the measured call graph. A recursive graph reports `"unbounded"`.

`--seal=strict` also removes network and process calls that the program lacks permission to use. It keeps the calls needed by scheduler workers and declared forks. A Linux child created with [`os.isolate`](../../docs/SPEC.md#capability-scopes) inherits the parent seal and adds its own limits.

## Seal a program

`kuda build --seal` makes a Linux program that can make only the system calls that it needs. The kernel kills the program if it makes any other call. You write no policy: the compiler emits every system call itself, so it knows the list.

```sh
./bin/kuda build --seal -o ./wc examples/wc_script.kd
./wc README.md
cat wc.seal.json
```

Before `main` runs, and before any worker thread starts, a sealed program does this:

1. It sets `no_new_privs`, so that it cannot gain rights through a setuid file.
2. It denies itself every file write with Landlock, if `main` does not declare `/fs:rw` or `/fs:ctl`. If `main` names folders, it keeps itself to those. See [Keep a program to some folders](#keep-a-program-to-some-folders).
3. It installs a seccomp filter with the numbers of the allowed system calls.

All threads and child processes inherit these limits. A build without `--seal` contains none of this code.

| Option | Effect |
|---|---|
| `--seal` | Filters system calls. Denies file writes unless `main` declares `/fs:rw` or `/fs:ctl` |
| `--seal=seccomp` | Filters system calls only. Use it for kernels without Landlock ABI 3 (Linux 6.2) |
| `--seal-ro=<path>` | Lets the program only read this path. Needs `--seal`, not `--seal=seccomp` |
| `--seal-rw=<path>` | Lets the program read and write this path. Needs `--seal`, not `--seal=seccomp` |
| `--seal-deny=name,...` | Removes calls from the list, for example `--seal-deny=rename,unlink`. Needs `--seal` |

`--seal-deny` takes the Linux names of the calls that this compiler can emit. Another name stops the build with status 2. If the program needs a call that you removed, the kernel kills it at that call.

### Keep a program to some folders

Put a folder into the `uses` row of `main`, and a sealed program can open nothing outside of it. `/fs/usr/share:ro` stands for the folder `/usr/share`:

```kuda
pkg main

func main() -> i32 uses /fs/usr/share:ro, /io/stdout:wo {
    println("inside {}", fs.open_ro("/usr/share").err)
    println("outside {}", fs.open_ro("/etc/passwd").err)
    return 0
}
```

Built with `--seal`, it prints `inside 0` and `outside 13`: the kernel refuses the second file with error 13. **Without `--seal`, or with `--seal=seccomp`, nothing keeps the program to the folder**, and it prints 0 twice.

| `main` declares | The sealed program can |
|---|---|
| `/fs:ro` | Read every file, write none |
| `/fs/srv/in:ro, /fs/srv/out:rw` | Read `/srv/in`, read and write `/srv/out`, and open nothing else |
| `/fs:ro, /fs/srv/out:rw` | Read every file, write only in `/srv/out` |
| `/fs:rw, /fs/srv/out:rw` | Read and write only `/srv/out` |

`--seal-ro=<path>` and `--seal-rw=<path>` add folders when you build. With one of them, the program can use only the folders of the flags and of the row, also if `main` declares `/fs:ro` or `/fs:rw`.

- A path starts with `/` and has no `..`. It can name one file. `/` and `/proc` are refused, and a program can have at most 16 paths.
- Each path must exist when the program starts. If one is missing, the program ends with status 71.
- Do not declare `/fs:ro` together with a folder that is `:ro` too, such as `/fs/srv/in:ro`. The build accepts it, but the program always ends with status 71. `/fs:ro` alone already covers the folder.
- Under [`kuda cell-run`](#run-a-sealed-program-in-a-sandbox), also give each folder with `--ro` or `--rw`. A folder that you leave out does not exist in the sandbox.

### Exit statuses

| Event | Message on standard error | Status |
|---|---|---|
| A call outside the list | none | killed by `SIGSYS`; a shell reports 159 |
| The kernel refuses the filter | `seal: cannot install system call filter` | 71 |
| The kernel cannot deny file writes | `seal: cannot deny file writes: needs Landlock ABI 3 (Linux 6.2); --seal=seccomp omits this` | 71 |
| The kernel cannot keep the program to its folders, or one is missing | `seal: cannot apply per-path Landlock rules: needs Landlock ABI 3 (Linux 6.2) and existing paths; --seal=seccomp omits this` | 71 |

With status 71, `main` did not run. A file that Landlock refuses gives error 13 and does not end the program.

### The manifest

The build also writes `<output>.seal.json`, which says what the program may do. For a program that prints one line:

```json
{
  "format": "kuda-seal-1",
  "platform": "linux/amd64",
  "main_uses": ["/io/stdout:wo"],
  "operations": {
    "io": ["stdout"]
  },
  "file_writes": "denied",
  "system_calls": [
    {"number": 1, "name": "write"},
    {"number": 231, "name": "exit_group"}
  ],
  "seal_deny": []
}
```

| Field | Content |
|---|---|
| `main_uses` | The capabilities of `main`, in the order of the source |
| `operations` | The operations that need a capability, by group |
| `file_writes` | `denied` when Landlock stops every write, `scoped` when the program is kept to some folders, otherwise `not restricted` |
| `landlock_paths` | Only with `scoped`: each path, with `access` `ro` or `rw` |
| `system_calls` | The complete list in the filter, by number |
| `seal_deny` | The calls named with `--seal-deny` |
| `ring_operations` | Only with `--io=uring`: the operations that the rings of the program accept |

- The same input gives the same bytes. The file holds no time and no path of the build machine.
- If the build cannot write the manifest, it writes no program and exits with status 1.
- The program does not read this file, so a change to it has no effect. The program file holds the same text, with a checksum, in the ELF section `.kuda.seal`. `kuda cell-run` reads that copy.

Some calls come from the runtime and not from an operation in your source:

| Your program has | The runtime adds |
|---|---|
| `par`, `chan`, `alt` or `net` | The scheduler: `clone`, `futex`, `ppoll`, `eventfd2`, `read`, `write` and `clock_gettime` |
| A bounds check, a division check or an `assert` | `writev`, for the message |
| `poll` | `restart_syscall`, because the kernel resumes an interrupted `poll` under that number |

### What a seal does not do

- The filter checks the numbers of system calls, not their arguments. A program that may call `connect` may connect to any address. A program that may call `open` may open any path that its user can read, unless you [name its folders](#keep-a-program-to-some-folders).
- The list covers all code that `main` can reach, so it can hold calls that a given run never makes. A function whose name is used as a value counts as reachable.
- `file_writes` covers creating, opening for writing, truncating, renaming and removing files. It does not cover files that were open at the start, such as standard output. It limits reads only if it is `scoped`.
- A seal is not a memory limit, a time limit or a namespace. [`kuda cell-run`](#run-a-sealed-program-in-a-sandbox) adds namespaces and rules for files.
- The kernel enforces the list, but the compiler wrote it. You still have to trust the compiler.

### Programs that start other programs

A child process inherits the seal, and nothing can remove it. A child runs only if it stays inside the list of its parent:

- Most programs that use a C library do not. They call `mmap` and `brk` at the start and end with status 159.
- A sealed child also fails, because the calls that install its own seal are outside the list of its parent.

The build prints a note when a sealed program can start others:

```text
note: a program that p starts inherits the seal; any other system call kills it
```

The same applies to a sealed compiler. It can `build` and `check` everything, but `run` works only for programs whose calls are all in the list of the compiler. A program with `par` or `net` ends with status 159, and so does every program under `cell-run`. Do not seal the compiler if you need `run` or `cell-run`.

### Limits of this version

- `--seal` works for package builds for Linux/amd64 and Linux/arm64. For another platform the build stops with a line such as `--seal is not supported on darwin/arm64`.
- `kuda run` and the [single-file driver](#choose-a-platform) do not accept `--seal`.
- `rfork` needs `/fs:rw` on `main`, or `--seal=seccomp`, because Landlock forbids every mount. See [Start a program in a private namespace](#start-a-program-in-a-private-namespace).
- If the system-call number in a runtime of your own is not a literal, the build stops and names the function.

## Run a sealed program in a sandbox

`kuda cell-run` starts a program built with `--seal` inside a sandbox. You write no policy: the limits come from the capabilities of its `main`. It needs Linux/amd64, but no other program, no root user and no configuration.

```sh
./bin/kuda build --seal -o ./report report.kd
./bin/kuda cell-run --ro ./input --rw ./output ./report input/today.csv
```

| `main` declares | The program gets |
|---|---|
| nothing | Its own file, standard output and standard error. No other file, no network, an empty environment and an empty standard input |
| `/fs:ro` | It can read the folders that you name with `--ro`. Without `--ro` there are none |
| `/fs:rw` or `/fs:ctl` | It can also change the folders that you name with `--rw` |
| a folder, such as `/fs/srv/in:ro` | It can use that folder if you also name it with `--ro` or `--rw`. If you do not, it ends with status 71 |
| `/net` in any form | The network of this host. Without it, the program has an empty network of its own |
| `/env:ro` | The environment of the command |
| `/io/stdin:ro` | The standard input of the command |

A flag never gives more than the program declares. If it asks for more, the command stops with status 2 before anything starts:

```text
$ ./bin/kuda cell-run --rw out ./report
cell-run: refused --rw out: main of ./report does not declare /fs:rw
```

- Each folder keeps the path that you gave, so `input/today.csv` means the same inside and outside.
- A folder of `--ro` can lie inside a folder of `--rw`, or the other way round. The inner flag wins.
- The rest of the file system is not there: opening it gives error 2. A write to a folder of `--ro` gives error 30.
- `/` and folders in `/proc` are refused.
- The program is process 2 and cannot see or signal a process of the host. If `cell-run` ends, for any reason, the program ends too.

### Which program can start

`cell-run` takes the capabilities from the program file itself, never from `<program>.seal.json`. A copy of the program keeps them. If you build the same name again without `--seal`, the build deletes the old `.seal.json`, and `cell-run` refuses the new program:

```text
$ ./bin/kuda cell-run ./report
cell-run: ./report holds no seal, so its permissions are not known: build it with kuda build --seal
```

If an earlier version of the compiler sealed the program, build it again.

`cell-run` checks an embedded signature when one is present. It also accepts unsigned programs. Check the [release signature](#sign-and-verify-a-sealed-program) with `--require-signed` and a trusted public key before running a program from another source.

### Statuses

| Event | Status |
|---|---|
| The program ends | its own status |
| A signal ends the program | 128 plus the signal, with a line on standard error |
| A system call outside the seal | 159, and `cell-run: the kernel ended ./report: it made a system call that its seal does not allow` |
| The time of `--timeout=<ms>` is over | 124, and `cell-run: timed out after 300 ms; killed ./report` |
| A refusal or a wrong command line | 2 |
| The sandbox cannot be set up | 71, and the step that failed; the program did not start |

`cell-run` prints no line for Ctrl-C (130) and for a closed output (141). It also does not learn of a refused file: only the program sees error 2, 13 or 30.

### Kernels with less

The command needs user namespaces and Landlock ABI 3 (Linux 6.2). If one is missing, it stops with status 71. `--allow-weaker` starts the program anyway and prints a line for each missing part. On a complete kernel the flag changes nothing. Without Landlock, a program that does not declare `/fs:rw` also needs `--seal=seccomp`.

### What the sandbox does not do

- A program with any `/net` capability uses the network of the host, also its local services. `/net/udp:rw` gives as much as `/net:rw`.
- There is no limit on disk space. The other limits are in the table below.
- Standard output and standard error always pass, also when they are a terminal.
- A program with `/proc:exec` can start no other program: `proc.run` gives status 127.
- Devices in the folders do not open.
- `/env` and `/io/stdin` pass as a whole. You cannot name single variables.

| Limit | Value |
|---|---|
| Open files (`RLIMIT_NOFILE`) | 1024 |
| Address space (`RLIMIT_AS`) | 2 GiB |
| Processes of this user on the whole host (`RLIMIT_NPROC`) | 4096 |
| Time (`--timeout=<ms>`) | none, unless you give one of up to 86400000 ms (24 hours) |

A limit that was already lower stays as it is.

The program has a session of its own, so a terminal that it writes to is not its controlling terminal, and the program cannot put input into it. A Ctrl-C therefore reaches `cell-run`, and the program ends with it.

### How it is set up

`cell-run` does these steps on itself, in this order, and starts the program last. If one fails, the program does not start.

1. Read the record in the program, compare its `seal_sha256` with the manifest and the code of the program, and compare the flags with it.
2. Make new user, mount, PID, IPC and UTS namespaces, and a network namespace unless the program declares `/net`.
3. Make an empty file system in memory. Show in it the program (read-only), the `--ro` folders (read-only) and the `--rw` folders.
4. Let go of the file system of the host, and check that each path still leads to the same file or folder as in step 1.
5. Give up all capabilities of the process and set `no_new_privs`.
6. Apply the Landlock rules: read and execute the program, read the `--ro` folders, and read and change the `--rw` folders. This repeats what the mounts already say, so one mistake does not open a folder.
7. Close all files except the three standard ones, set the limits, give the program a session of its own and start it. The program then installs its own seal, which therefore needs none of the calls above.

## See what each function costs

`kuda facts` compiles a package in memory and prints one line for each function of the program, largest first. It writes no file.

```kuda
pkg mean

@assert_fact(frame_bytes <= 128, system_calls == none)
func Mean(xs: []u8) -> usize {
    var total: usize = 0
    for x in xs { total += x as usize }
    return total / xs.len
}

func main() -> i32 uses /io/stdout:wo {
    println("{}", Mean(b"abcd"))
    return 0
}
```

```text
$ ./bin/kuda facts mean.kd
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
    309      88        248      2       2      1     no  system.printNumber  [write]
    234     112        152      2       0      1     no  system.printText  [write]
    121      72        328      3       0      0     no  mean.main  [write]
    114      24         32      0       1      1     no  mean.Mean  []
     58      16         32      0       0      0     no  system.sys  [write]
     36      16         32      0       0      0     no  system.borrow  []
     31      16         32      0       0      0     no  system.readWord  []
functions=7 code=903 file=1418 data=578904 stack=328
```

`code`, `frame` and `stack` are bytes. The last line gives the totals of the program: functions, code in functions, size of the file, memory for package variables including those of the runtime, and the deepest stack of `main`.

| Command | Effect |
|---|---|
| `kuda facts <file or folder>` | Prints the table |
| `kuda facts --json <file or folder>` | Prints the facts file instead |
| `--fn Name` | Shows only the functions with this name. `Name`, `Type.Name` and `pkg.Name` work, and a generic function gives one line for each instance |
| `--all` | Also compiles the functions of the package that `main` does not reach, and marks them `not in the program`. A package without `main` always gets all its functions. A generic function that nothing calls has no code and no line |
| `--platform=linux/arm64` | Facts of the arm64 program. `darwin/arm64` works too |
| `kuda facts --schema <folder>` | Prints the sources, records and functions of a program instead of their cost. See [Print the schema of a program](#print-the-schema-of-a-program) |
| `kuda build --facts -o <out> <package>` | Writes `<out>.facts.json` without changing the instructions. With `--seal`, the [receipt](#sign-and-verify-a-sealed-program) also includes the report's digest. |

The same source gives the same facts file each time. `build --facts` does not work together with `--instrument=counts` or `--tape`, because those programs contain extra code.

### What the numbers mean

All numbers describe the machine code in the program. Nothing is estimated, and nothing says how long a function takes.

| Fact | Meaning |
|---|---|
| `code_bytes` | Bytes of the function, from its first instruction to the end of its failure paths. The code that prints a check message is shared by the whole program and belongs to no function |
| `frame_bytes` | Stack that one call reserves for locals, temporary values and saved registers |
| `stack_bytes_max` | Stack of the deepest chain of calls that starts at this function, with the return address of each call. `unbounded` if the chain can contain a recursive call |
| `calls` | Functions that this function calls directly, each counted once |
| `expanded` | `true` if every call of the function was [expanded](#small-functions-expanded-at-their-calls), so the function has no code of its own. Its byte counts are 0 and its `address` is `null` |
| `allocates` | Whether the function, or one that it calls, opens an `arena`, takes memory from one, or takes memory from the kernel (`mmap`, `brk`) |
| `uses_arena` | Whether the function, or one that it calls, opens an `arena` or takes memory from one. The memory of an arena is part of the frame of the function that opens it |
| `system_calls` | Linux system calls that the function can reach, directly or through a function that it calls, when no check fails |
| `failure_calls` | What a failed check adds: `writev` for the message and `exit_group` to stop |
| `checks` | Checks at run time: `bounds` for an index or a slice, `division` for a zero divisor, `assert` for `assert`, `error_number` for the range of the number in `fail` |
| `loops` | Loops in the code of the function |
| `constant_time` | `true` if the check of [`@constant_time`](#check-code-that-handles-secrets) finds nothing in this function and the functions that it calls, with every parameter treated as a secret. If it is `false`, `constant_time_reason` names the first place |

A function that calls a function value, or can reach one that does, has the word `unknown` for `stack_bytes_max`, `allocates`, `uses_arena`, `system_calls` and `failure_calls`, because the compiler does not know the function in the value. The JSON object then has `known_system_calls` too, the calls that need no function value. `calls_a_function_value` marks a function that makes such a call itself, and `checks` counts these calls as `function_value`.

Details that explain a number you did not expect:

- **Expanded functions.** The code, the checks and the stack of an expanded function count for the function that contains it.
- **Checks.** Arithmetic has no overflow check and `.val` has no check, so there are no counts for them. The compiler leaves out a bounds check that it can prove.
- **Conditions and `defer`.** An `assert` counts once, however many conditions it has. A check in a `defer` counts once for each exit in the code.
- **Shared failure paths.** Two checks on one source line share one failure path, so an instance of a generic function can be smaller than an earlier one.
- **Return address.** It takes 8 bytes for each call on amd64, or 16 where the function also saves a frame pointer: in the bundled runtime, and in a function with a `par` branch that uses its locals. On arm64 it is one of the saved registers and part of the frame, and frames are multiples of 16 bytes.
- **Recursion.** Functions that call each other in a circle are recursive, whatever the program does at run time. The number does not take `@stack_bound` into account.
- **Failed checks.** The message of a failed check needs up to 64 bytes of stack more.
- **System calls of the runtime.** A runtime function such as `system.sys` gets the number of the call from its caller. Its line lists the calls that this program passes to it.
- **Tasks.** In a program with `par`, `chan`, `alt` or `net`, a function that calls others, or whose frame is larger than 1 KiB, checks its stack when it starts. That adds about 20 bytes of code, and all functions get both `failure_calls`. A library function can therefore be larger in a server than on its own.
- **Names on arm64.** A system call has the name of the amd64 call, such as `open`, even where Linux/arm64 has only `openat`.

### The facts file

This example shows one entry of each list:

```json
{
  "format": "kuda-facts-1",
  "platform": "linux/amd64",
  "package": "mean",
  "program": {
    "file_bytes": 1418,
    "functions": 7,
    "code_bytes": 903,
    "data_bytes": 578904,
    "stack_bytes_max": 328,
    "checks": 3,
    "startup_calls": ["writev", "exit_group"],
    "system_calls": ["write", "writev", "exit_group"]
  },
  "largest": [
    {"name": "system.printNumber", "code_bytes": 309}
  ],
  "functions": [
    {"name": "mean.Mean", "file": "mean.kd", "line": 4, "address": "0x40019d", "code_bytes": 114, "frame_bytes": 24, "stack_bytes_max": 32, "calls": [], "allocates": false, "uses_arena": false, "system_calls": [], "failure_calls": ["writev", "exit_group"], "checks": {"bounds": 0, "division": 1, "assert": 0, "error_number": 0}, "loops": 1, "expanded": false, "constant_time": false, "constant_time_reason": "variable-latency div at +0x5c (amd64)"}
  ]
}
```

| Field | Content |
|---|---|
| `program` | The totals. `null` for a package without `main` |
| `startup_calls` | The calls of the code before and after `main` |
| `system_calls` in `program` | Everything that the program can ask the kernel for: the same calls that [`--seal`](#seal-a-program) allows |
| `largest` | Up to ten functions |
| `functions` | All functions, in the order in which they lie in the program |
| `file` | The name that the message of a failed check shows |
| `address` | Where the function starts in memory, or `null` for an expanded function and for one that is not in the program |
| `stack_bytes_max` | A number, `"unbounded"`, or [`"unknown"`](#what-the-numbers-mean) |

### Assert a fact

`@assert_fact` before a function states what its cost must be. If the measured value differs, the command fails:

```text
mean.kd:3:1: KD3403 @assert_fact(frame_bytes <= 16) is false for mean.Mean: frame_bytes is 24
```

| Command | On a false assertion |
|---|---|
| `kuda build`, `kuda run` | Status 2, and no program |
| `kuda check` | Status 1, for a program with `main` |
| `kuda facts` | Prints its table first, then status 1. It also covers a package without `main`, and with `--all` the functions that `main` does not reach |
| `kuda test` | Does not read assertions |
| `kuda build` with `--instrument=counts` or `--tape` | Prints a note and skips the assertions |

| Fact | Comparisons | Values |
|---|---|---|
| `code_bytes`, `frame_bytes`, `calls`, `checks`, `loops` | `==` `!=` `<` `<=` `>` `>=` | A whole number, alone or with `B`, `KiB`, `MiB` or `GiB` |
| `stack_bytes_max` | the same | The same, or `unbounded`, which is above every number |
| `allocates`, `uses_arena`, `constant_time` | `==` `!=` | `true` or `false`. `none` and `null` mean `false` |
| `system_calls`, `failure_calls` | `==` `!=` `<=` | `none`, one name, or a string with names: `system_calls <= "read, write"`. `<=` means that the function can reach no other call |

`=` means the same as `==`. One attribute can hold several assertions with commas between them, and all must be true. For `fused`, see [What the checker covers](#what-the-checker-covers).

- `KD3403` means that an assertion is false. The message gives the position, the assertion and the measured value. A fact that is `unknown` is not true either: the message then names the call of a function value.
- `KD3404` means that the compiler cannot check the assertion: a fact that it does not measure, such as `vectorized`, a value of the wrong kind, or an attribute that is not on a function.
- An assertion on a generic function must be true for every instance in the program.
- The values are those of the platform that you build for. An assertion on bytes can be true for amd64 and false for arm64.
- An assertion adds no code. A function with an assertion is never expanded at its calls, so the assertion is about code that exists.

`kuda facts` exits with status 0 if everything is true, 1 if an assertion is false and 2 if the command line is wrong, the package does not compile or a function breaks its `@realtime` promise.

### Print the schema of a program

`kuda facts --schema .` lists what the compiler sees in a program, for tools that write documentation or generate code. It prints JSON and writes no file. This is a part of its output:

```json
{"format":"kuda-schema-1","platform":"linux/amd64",
 "sources":[{"package":"main","file":"main.kd","module":"app"}],
 "records":[{"package":"main","file":"main.kd","module":"app","line":3,"offset":17,"name":"Point","fields":[
   {"name":"y","type":"?i64","optional":true,"has_default":false,"line":5}]}],
 "functions":[{"package":"main","file":"main.kd","module":"app","line":15,"offset":146,"name":"main.main","uses":["/io/stdout:wo"]}]}
```

| Array | Content |
|---|---|
| `sources` | The files of the program and of its dependencies, with package, file name without the folder and, if there is one, the module of the manifest. The libraries of the compiler are not in it |
| `records` | Each struct with its fields, also each instance of a generic struct. `has_default` says that the source gives the field a default value. A type without a name to print is `null` |
| `functions` | The functions that the compiler builds, with their `uses` rows. The compiler checks capabilities on its own, so use these rows for documentation only |

- `--all` adds the functions of the package that `main` does not reach. `--fn` and `--lens` do not work together with `--schema`.
- Lines start at 1 and `offset`, the position in bytes, at 0.
- Two modules can have files of the same name, so use the package together with the file name.
- Types have the names of the compiler: `usize` appears as `u64`.
- A listed file can hold functions that the program never calls. `kuda pkg` looks at all dependencies of the manifest, also at those that the program does not import.

### Limits of this version

- `kuda facts` needs a package that `kuda build` accepts.
- On macOS the column is `[libSystem calls]`, and `system_calls` cannot be asserted (`KD3404`).
- The byte counts, the calls, the stack, the checks and the system calls were compared with the disassembled amd64 programs, and `loops` and `uses_arena` with the source. For arm64, only `code_bytes`, `frame_bytes`, the calls and the stack were compared.

## Verify a realtime function

An audio callback or a control loop must return before a deadline. One print or one wait in a helper can make it late, and a test seldom shows that. Put `@realtime` before the function. `check`, `build`, `run`, `test` and `facts` then verify the function and everything that it can call:

```kuda
pkg audio

struct Voice { gain: f32, clipped: usize }

func (v: &mut Voice) Report() uses /io/stderr:wo {
    eprintln("{} samples clipped", v.clipped)
}
func (v: &mut Voice) Render(out: []mut f32) {
    for i in 0..out.len {
        out[i] = out[i] * v.gain
        if out[i] > 1.0 { out[i] = 1.0; v.clipped += 1 }
    }
}

@realtime(max_stack = 1KiB, alloc = 0)
func mix(v: &mut Voice, out: []mut f32) { v.Render(out) }

func main() -> i32 uses /io/stderr:wo {
    var v = Voice.{ gain: 2.0, clipped: 0 }
    var out: [128]f32
    for i in 0..out.len { out[i] = (i as f32) / 128.0 }
    mix(&mut v, out[0..out.len])
    v.Report()
    return 0
}
```

This program builds, because only `main` prints. Now call `v.Report()` at the end of `Render`, and add `uses /io/stderr:wo` to `Render` and `mix`. The build stops with status 2:

```text
audio.kd:17 near 'mix': KD3405 mix is @realtime but can block in the system call write: mix -> Voice.Render -> Voice.Report -> system.printText
```

The message names the function with the attribute and the calls from it to the cause. The path follows the source, so it also shows functions that the compiler expands at their calls. The compiler stops at the first broken promise.

| Argument | Promise |
|---|---|
| `max_stack = 4KiB` | The deepest chain of calls that starts at the function needs at most this many bytes of stack, the function included. A whole number, alone or with `B`, `KiB`, `MiB`, `GiB`, `KB`, `MB` or `GB`. The measured value is `stack_bytes_max` of [`kuda facts`](#see-what-each-function-costs) |
| `alloc = 0` | No memory from an arena. The attribute promises this without the argument too. No other value is accepted |

You can leave out both: `@realtime` verifies every rule except the number of bytes. Put the attribute on the callback itself. Its helpers need none; a helper that has one is verified on its own as well.

### What a realtime function cannot do

| Refused | Message after `mix is @realtime but` |
|---|---|
| More stack than `max_stack` | `KD8003` `needs 5080 bytes of stack, 5056 of them in render, and max_stack is 4096: mix -> render -> fill` |
| A call that can come back to a function on the way, also with `@stack_bound` | `KD8003` `reaches a recursive call, so its stack has no bound: mix -> walk -> walk` |
| An `arena` block, also one of fixed size | `KD3405` `takes memory from an arena: mix -> system.Region.alloc_zeroed` |
| A system call that can wait, such as `write` | `KD3405` `can block in the system call write: ...` |
| A send, a receive or a new channel | `KD3405` `can block in a channel operation: ...` |
| `alt` | `KD3405` `can block in alt: ...` |
| `par` | `KD3405` `can block in par, which waits for its branches: ...` |
| `net.*` | `KD3405` `can block in a network operation: ...` |
| `os.exit` | `KD3405` `can end the program with os.exit: ...` |
| `rfork` | `KD3405` `opens a namespace with rfork, and the kernel can make a program wait there` |
| A call of a function value | `KD3405` `calls through a function value, and that function can block: ...` |
| A function that declares `/fs`, `/net`, `/proc` or `/rand` after `uses`, even if it does not use it | `KD3405` `declares /fs, and that access can block: ...` |

A call counts wherever it stands in the source: in a `defer`, in an error path and in a branch that a condition never lets run.

`KD3406` means that the compiler cannot verify the attribute as you wrote it: an unknown argument, `alloc` with a value other than 0, a `max_stack` that is not a number of bytes, two attributes on one function, or an attribute on something that is not a function. The compiler never skips a promise that it cannot read.

### Which system calls count as blocking

Two system calls are allowed, because they read a number and return:

| Allowed | Used by |
|---|---|
| `clock_gettime` | `clock.mono_ns`, `clock.wall_ns`, `clock.unix_sec` (Linux; Windows uses `GetSystemTimeAsFileTime`, which is also allowed; macOS uses `mac_gettimeofday`, which is not currently in `readsDarwin`) |
| `getpid` | `os.pid` |

Every other system call counts as blocking, because it can wait for a device, another process or a lock in the kernel. That includes all calls for files, processes, signals, the network and threads. The list of allowed calls is the function `neverWaits` in `kudac/standalone/realtime.kd`; a call that is not in it is refused.

On macOS and Windows the same three functions are allowed. The compiler refuses each other function of the runtime that calls the system, with the text `can block in a system call of macOS` or `can block in a Windows API call`.

### What the check does not prove

- **Time.** The compiler does not count instructions. A loop without an end, a loop that waits for an `atomic` value and a long computation pass.
- **Failed checks.** An `assert`, an index check or a division check that fails writes a message and ends the program. The verification does not count this, and the message needs up to 64 bytes of stack more. `checks` in `kuda facts` says how many there are.
- **The machine.** Page faults, interrupts and the scheduler can stop any program. The compiler sets no priority and locks no memory.

| Not verified | What the compiler does |
|---|---|
| A function that nothing calls | Prints `note: @realtime is not verified for mix, because nothing calls it`. `check` and `facts` of a package without `main` compile all functions, so they verify all of them, except generic functions without an instance |
| One file of a package without `main` | `check file.kd` prints a note. Check the folder |
| A build with `--tape` | Prints a note, because the tape adds calls that record the run |
| A file in the editor | `kuda lsp` and `kuda mcp` do not compile, so they do not report a broken promise |

A build with `--instrument=counts` refuses a program with `@realtime` (`KD3402`).

The attribute adds no code: a program that passes has the same bytes without it. The stack is that of the platform you build for. Frames on arm64 are multiples of 16 bytes and can be larger than on amd64, so leave room if you build for both.

Run the tests of this feature with the compiler to test:

```sh
./bin/kuda run scripts/test_kudac_realtime.kd -- ./bin/kuda
```

## Record and replay a program

`kuda build --tape` makes a program that can record a run in a file, the **tape**, and later run again from that file. The tape holds everything that the kernel told the program: the clock, the arguments, files, standard input, network traffic, the results of child programs, and the environment variables that the program names. The second run prints the same output and ends with the same status.

Use it to keep a run that failed and repeat it as often as you need. Record a server while real clients use it, then replay the session without a client and without a network. The replay can run on another computer: a tape from Linux/amd64 also replays on Linux/arm64 and on a Mac.

```sh
./bin/kuda build --tape -o ./report report.kd
KUDA_RECORD=run.tape ./report july.csv < answers.txt
rm july.csv
KUDA_REPLAY=run.tape ./report
```

The last line prints what the second line printed. It needs neither the arguments nor the input, and ignores any that you give.

| Variable | Effect |
|---|---|
| `KUDA_RECORD=<file>` | Runs normally and writes a new tape. An existing file is not overwritten |
| `KUDA_REPLAY=<file>` | Runs from the tape |

Without a variable, or with both, the program prints how to set them and does not run `main`. An empty value counts as not set. The program itself and its children never see the two variables, nor those of [Look inside a replay](#look-inside-a-replay).

**A tape can hold passwords**, because it holds the arguments and everything that the program read. It is created with mode 0600. Look at it before you send it to anyone. Of the environment it holds only the variables that the program can read, as the next section says.

### Choose the variables on a tape

A tape is made to be sent to someone else, and the environment of a shell often holds keys. So a tape keeps a variable only if the program names it. The compiler collects the name in each call `os.env("NAME")` that it compiles into the program: in your functions, in the packages that they use and in the runtime. A program without such a call keeps no variable. This needs no option:

```kuda
pkg report

func main() uses /env:ro, /io/stdout:wo {
    println("region {}", os.env("REGION") ?? "none")
}
```

```text
$ ./bin/kuda build --tape -o ./report report.kd
$ env -i REGION=north API_KEY=0123 KUDA_RECORD=run.tape ./report
region north
$ ./bin/kuda tape list run.tape
0 start result=1 bytes=22 args=1 vars=1 names=REGION
1 write result=7 bytes=0
2 write result=5 bytes=0
3 write result=1 bytes=0
4 exit_group result=0 bytes=0
calls=4 bytes=22 tape=246 platform=linux/amd64 exit=0
```

The tape has neither the name nor the value of `API_KEY`.

If a program computes a name, as in `os.env(os.argv(1))`, the compiler cannot know which variable it reads. A constant counts as computed too. The build then stops and names the call:

```text
report.kd:4 near 'env': --tape cannot tell which variable os.env reads here: add --tape-env=NAME,... to keep the variables with these names on the tape, or --tape-env=all to keep the whole environment
```

| Option of `build --tape` | The tape keeps |
|---|---|
| none | The variables that the program names |
| `--tape-env=NAME,NAME,...` | These too |
| `--tape-env=all` | The whole environment, with every password in it |

- **What `os.env` finds.** In a tape build it finds the variables that the tape keeps and no others, in a recording as in a replay. With `--tape-env=REGION`, `os.env(os.argv(1))` gives `none` for `API_KEY` even if it is set. The same program built without `--tape` finds it.
- **Children.** A child of `proc.run` or `proc.spawn` gets the whole environment without the settings of the tape, as in a normal build.
- **A password that the program names** is on the tape with its value, because a replay needs it. The DeltaDB server names `DELTADB_PASSWORD`, so its tapes hold the password. Record with a password that you use nowhere else.
- **Other ways to the environment** are not covered. What a child prints to `proc.run` is on the tape, and so is what the program reads from a file such as `/proc/self/environ`.
- **A changed build** that names one more variable gets `none` for it when it replays an old tape.
- **Limits.** A program can name 1,024 variables. The arguments and the kept variables take at most 2 MiB together. With more, a recording stops with status 72 before it makes the tape. Variables that are not kept do not count.
- **Old tapes.** Compilers up to 0.18.0 kept the whole environment. `kuda tape list` shows which names an old tape has. A program that replays such a tape sees all its variables.

### What a replay does

Only two kinds of system call really happen in a replay: writes to standard output and standard error, and the exit. All others return what the tape says. No file is opened, changed or deleted. No child starts, no signal is sent, no socket is made, and a wait takes no time.

For each call, a replay compares what the program asks for with the tape: the system call, each argument that is not an address, the path, and every byte to be written. It therefore reports a program that writes other bytes to a file, although it does not write the file.

You can replay a tape with a changed build of the program. The replay runs as long as the new build asks for the same things.

All problems below end the program with status 72. The event number counts system calls from 1.

| Problem | Message on standard error |
|---|---|
| The program makes another call | `replay diverged at event 7: expected read, got open` |
| The same call with other arguments or bytes | `replay diverged at event 7: expected write, got write with different arguments` |
| The tape is too short | `replay stopped at event 7: the tape ends before write` |
| The tape was changed | `replay stopped at event 7: the tape is damaged` |
| Another file or version | `run.tape is not a Kuda tape`, or its version number |
| Another platform | `run.tape was recorded on platform 3, and this program replays tapes from linux/amd64 (1) and linux/arm64 (2)` |
| The tape cannot be written | `cannot write the tape (error 28)`; the program stops and does not go on without a tape |

After each of the first three messages, the program also prints its place in the source, as in [Look inside a replay](#look-inside-a-replay).

A replay always reports a changed byte in the tape. If the byte belongs to the call number or to the request, the message says that the replay diverged.

The recorder writes each event before the program continues. After a crash or `kill -9`, the tape holds every call that had finished. A crash that the program causes itself, such as a stack overflow, happens again in the replay at the same point.

### Record a server

```sh
./bin/kuda build --tape -o ./server ./cmd/server
KUDA_RECORD=session.tape ./server &
# use it with any client, then stop it
KUDA_REPLAY=session.tape ./server
```

A server that you stop with a signal cannot record its own end. The replay repeats everything up to the last call that finished, and then stops with status 72 and a message such as `replay stopped at event 616: the tape ends before ppoll`. A server that ends by itself replays with its own exit status.

After you fix a bug, build again and replay the old tape. The first answer that differs is reported as a divergence with its event number.

### Replay on another platform

| Program built with `--tape` for | Records | Replays |
|---|---|---|
| Linux/amd64 | yes | tapes from Linux/amd64 and Linux/arm64 |
| Linux/arm64 | yes | tapes from Linux/amd64 and Linux/arm64 |
| macOS on Apple Silicon | no | tapes from Linux/amd64 and Linux/arm64 |

`--tape` does not work for Windows.

For example, a server fails on Linux/amd64 and you want to look at the run on your Mac:

1. Take the source that the server was built from.
2. Build it for the Mac, on Linux:

   ```sh
   ./bin/kuda build --tape --platform=darwin/arm64 -o ./server-mac ./cmd/server
   ```

3. Copy `server-mac` and the tape to the Mac and start the replay there:

   ```sh
   KUDA_REPLAY=session.tape ./server-mac
   ```

The program prints what the server printed and ends with the same status. Stops, places, values and the messages about a divergence are the same too. The Mac needs none of the files, ports or programs of the server.

A program that replays a tape sees the platform of the tape. `os.arm64()` and `os.darwin()` return what they returned in the recording, so code that asks them takes the same way.

These things can differ between the platforms:

| What | Why |
|---|---|
| An address, such as the one that a stop prints for a slice | Memory has another layout. A program that prints an address itself diverges |
| A local for which a stop prints `?` | Each platform keeps other locals in registers |
| The sign of a NaN that an invalid operation makes | It is set on amd64 and clear on arm64. Only `math.f64_bits`, `math.f32_bits` and `math.copysign` show it |
| `os.image_sum()`, the digest of the program itself | It is not on the tape |
| The point of a stack overflow | Frames have another size, so a replay can end a few calls earlier or later, and the number in `and 218 more callers` can change. macOS ends the program with `SIGBUS`, Linux with `SIGSEGV` |
| The names of source files in messages | They change if you build in another folder. In a folder with a `kuda.toml` they do not depend on where the folder is |

`KUDA_RECORD` stops a program for macOS with status 72, because a tape has the calls and the data structures of Linux:

```text
this program was built with --tape for macOS, where it can only replay: set KUDA_REPLAY=<file> to a tape from Linux
```

### Look inside a replay

A replay can stop where you choose and show where the program is. These settings work together with `KUDA_REPLAY`:

| Variable | Effect |
|---|---|
| `KUDA_REPLAY_UNTIL=<n>` | Stops before event `n` |
| `KUDA_REPLAY_BREAK=<file>:<line>` | Stops when the program reaches this line |
| `KUDA_REPLAY_BREAK=<file>:<line>:<count>` | Stops when it reaches this line for the `count`-th time |
| `KUDA_REPLAY_TRACE=<file>` | Writes a new file with one line for each event and its place in the source |

This program, `prices.kd`, fails on the third day because `parts` is zero:

```kuda
pkg main

func share(total: i64, parts: i64) -> i64 { return total / parts }

func report(day: usize, total: i64, parts: i64) uses /io/stdout:wo {
    println("day {}: {}", day, share(total, parts))
}

func main() uses /clock:ro, /io/stdout:wo {
    let totals: [3]i64 = [90, 160, 70]
    let parts: [3]i64 = [2, 2, 0]
    for i in 0..totals.len {
        let start = clock.mono_ns()
        report(i + 1, totals[i], parts[i])
    }
}
```

Stop it at the third call on line 6:

```text
$ KUDA_REPLAY=run.tape KUDA_REPLAY_BREAK=prices.kd:6:3 ./prices
day 1: 45
day 2: 80
replay stopped at prices.kd:6, time 3, before event 14
  at prices.kd:6 in report
    day = 3
    total = 70
    parts = 0
  from prices.kd:14 in main
```

The first line under the message is the place of the current call. Its parameters and locals follow, and then one line for each caller. After 32 lines the rest is a number, such as `and 20 more callers`. A stop ends the program with status 73.

A divergence, the end of a tape and a failed check print the place and the callers too, without any setting. Their exit statuses stay as they are. A failed check does so in a recording as well:

```text
prices.kd:3: division by zero
  at prices.kd:3 in share
  from prices.kd:6 in report
  from prices.kd:14 in main
```

These lines are not on the tape. To see the locals at a failed check, stop before the event that writes its message. That is the `writev` near the end of the trace.

A trace has the lines of `kuda tape list` with a place after each one. It does not change what the replay does.

```text
12 write result=1 bytes=0 at prices.kd:6 in report
13 clock_gettime result=0 bytes=16 at prices.kd:13 in main
```

The places are those of the program that replays. If you replay an old tape with a changed build, you see the lines of the changed source.

#### What it means to reach a line

A stop needs a call: a function, a method, a print, or an operation on a channel. The replay stops before the first call that a statement makes on that line. You can see this in the count:

- A print counts once, however many writes it makes.
- Two statements on one line count twice, for example `if ready(n) { send(n) }` when `ready` returns true.
- In `a && f() || g()`, the calls of `f` and `g` count separately, because one can run without the other.
- Arithmetic, an assignment without a call, an atomic operation, and the start and the end of a `par` branch do not count.

If the line has no call, the replay takes the next line in the file that has one and says so: `replay stopped at prices.kd:13, the first call at or after line 12, before event 1`.

`<file>` is the end of the path that messages show, such as `main.kd` or `server/main.kd`. The part must begin after a `/`.

These problems end the program with status 72. The first four are reported before `main` runs, the last two when the program or the tape ends:

| Problem | Message |
|---|---|
| No such file | `KUDA_REPLAY_BREAK=price.kd:6: no function of this program comes from that file` |
| Two files with that name | `KUDA_REPLAY_BREAK=part.kd:2 names more than one file: a/part.kd and b/part.kd` |
| No call from there on | `KUDA_REPLAY_BREAK=prices.kd:15: no call at or after this line, the last one in prices.kd is on line 14` |
| A setting without a replay | `KUDA_REPLAY_UNTIL, KUDA_REPLAY_TRACE and KUDA_REPLAY_BREAK need KUDA_REPLAY=<file>` |
| The line was reached less often | `KUDA_REPLAY_BREAK=prices.kd:13:4 was not reached: the replay came to prices.kd:13 3 times` |
| The run has fewer events | `KUDA_REPLAY_UNTIL=23 was not reached: the replay ended at event 18` |

#### Stops in a program with branches

The number of the branch follows its place. The callers of a branch go on with the function that contains the `par`:

```text
replay stopped at waits.kd:6, time 3, before event 22
  at waits.kd:6 in worker, branch 1
    name = "a"
    turn = 2
  from waits.kd:12 in main
```

When every branch waits, the scheduler itself reads the clock and asks the kernel which connections are ready. Such an event belongs to no branch. Its place is `in the scheduler after` the last call that ran, and a stop then lists where the others wait:

```text
replay stopped before event 6: ppoll
  in the scheduler after waits.kd:5 in worker, branch 2
    name = "b"
    turn = 1
  from waits.kd:13 in main
  main waits at waits.kd:14 in main
  branch 1 waits at waits.kd:5 in worker
```

#### Which values you see

A stop prints the parameters and locals of the innermost function that are integers, booleans, enums without data, `str` or slices. An enum shows its number, a text its first 60 bytes, and a slice its address and length. Structs, enums with data, arrays, floats, optionals and references are left out. The values can include passwords and the data of users, as the tape can.

A branch can use locals of the function around it. If such a local is in a register that the branch uses for something else, the stop prints `? (in a register that has another value now)`.

### Branches in a tape build

The order in which threads run is not on a tape. A tape build therefore runs all branches of `par` on one thread, whatever `@budget(threads = N)` says. A branch then changes only when the program waits, and the next one depends on the clock and on which connections are ready. Both are on the tape.

- Branches take turns. Work that is spread over branches to save time takes longer in a recording.
- A loop that waits for another branch with an atomic, such as `while atomic.load_i64(&mut ready) == 0 {}`, gives the others a turn after every 1,000 atomic operations.
- `io.read_stdin`, `proc.run` and `proc.spawn` let other branches run while they wait.

**A loop that waits for another branch without a wait and without an atomic hangs in the recording.** An example is a loop that calls `fs.exists` until another branch has made the file. The compiler does not detect this. Put `alt { timeout(1ms) => {}, }` in the loop.

A program with `@budget(threads = 1)` runs in a tape build as it does in a normal one. It gets no extra turns, so the second and third points do not apply to it.

### What it costs

| Program | Platform | Size without | Size with `--tape` |
|---|---|---|---|
| One that prints a line | Linux/amd64 | 0.7 KB | 40.3 KB |
| | Linux/arm64 | 3.1 KB | 40.7 KB |
| | macOS | 33.3 KB | 66.4 KB |
| The DeltaDB server | Linux/amd64 | 310 KB | 357 KB |
| | Linux/arm64 | 270 KB | 397 KB |
| | macOS | 298 KB | 430 KB |
| This compiler | Linux/amd64 | 10,499 KB | 10,710 KB |

A KB is 1,000 bytes here. To measure your own program, build it with and without `--tape` and compare the files.

About 40 KB are code that every tape build has. The rest is the table of places, which holds each call in the source with its names and locals. The program reads the table only for a stop, a trace or a message. On arm64, 16 bytes of code before each call in the source also ask whether the replay stops there.

A call takes 40 bytes on the tape plus the bytes that the kernel returned. Bytes that the program writes are not stored, only their digest. A build without `--tape` contains none of this code.

### The format

All numbers are little-endian words of 8 bytes.

| Part | Contents |
|---|---|
| Header | The 8 bytes `KUDATAPE`, the version, 2, and the platform: 1 for linux/amd64, 2 for linux/arm64 |
| Event | `number`, `request`, `result`, `size` and `check`, then `size` bytes of data |

| Field | Meaning |
|---|---|
| `number` | The system-call number of Linux/amd64, on each platform. A program for Linux/arm64 makes another call for some of them, such as `openat` for `open`, and the tape still has `open` |
| `request` | A digest of the call and its arguments. The flags are those of Linux/amd64 |
| `result` | What the kernel returned. A negative value is an error number |
| data | What the kernel wrote into the memory of the program, as it wrote it. If a call returns data in more than one place, such as a datagram and the address of its sender, the places follow one another. The layout differs between the platforms for `fstat` only |
| `check` | A digest of all events up to and including this one, and of the platform |

Event 0 is not a call. Its data holds the arguments, then each kept variable that was set as `NAME=value`, in the order of the environment. Each string ends in a zero byte. Its result is the number of arguments. The result of `exit_group` is the exit status.

The digest finds damage. It does not protect against someone who edits a tape on purpose.

A tape of version 1, written by an older compiler, has no platform and comes from Linux/amd64. Programs and `kuda tape` still read it.

### Read a tape

`kuda tape list` prints one line per event and then a summary:

```text
$ ./bin/kuda tape list run.tape
0 start result=1 bytes=9 args=1 vars=0
1 clock_gettime result=0 bytes=16
2 write result=4 bytes=0
...
17 writev result=30 bytes=0
18 exit_group result=70 bytes=0
calls=18 bytes=57 tape=841 platform=linux/amd64 exit=70
```

Each line has the event number, the system call, its result, and the number of bytes that the kernel returned. The summary has the number of calls, the bytes returned, the size of the tape, the platform of the recording and the exit status. `exit=none` means that the program did not end by itself. The command does not print the data, but the tape file itself holds the arguments, the kept variables and all input.

The line of event 0 also has the number of arguments, the number of variables and their names, never a value. In a name, a byte that is not a plain character is printed as `\x2c`. An empty name is printed as `""`, and a string without an equals sign as `?`.

`kuda tape diff` compares two tapes and prints the first event that differs:

```text
$ ./bin/kuda tape diff first.tape second.tape
first difference: data
< 1 clock_gettime result=0 bytes=16
> 1 clock_gettime result=0 bytes=16
```

The first line says what differs: `call`, `arguments`, `result`, `data`, or `end of tape` if one tape is shorter. Two recordings of a program that reads the clock differ at the first clock call. The tapes may have different versions and platforms.

| Exit status | Meaning |
|---|---|
| 0 | `list` read the whole tape; `diff` found no difference |
| 1 | `diff` found a difference |
| 2 | Wrong command line, not a tape, or a damaged tape |

Both commands check the header and the digest of every event, and name a damaged event: `run.tape: the tape is damaged at event 7`.

### Seal a tape build

With `--tape --seal`, the filter also allows the calls that the recorder makes itself: `read`, `write`, `writev` and `exit_group`. The manifest then describes the tape build and not the program that you ship. It says so in two more fields:

```json
  "tape": "built with --tape: system_calls includes recorder_calls, which the recorder makes itself",
  "recorder_calls": [
    {"number": 0, "name": "read"},
    {"number": 1, "name": "write"},
    {"number": 20, "name": "writev"},
    {"number": 231, "name": "exit_group"}
  ]
```

Such a program opens its tape before the seal applies, so a program without write access to `/fs` can still record. `--seal-deny` refuses the four calls of the recorder in a tape build.

### Limits of this version

- `--tape` refuses `proc.exec`, because another program takes over, and `proc.fork` and `proc.try_wait`, because a tape cannot replay a second process. It also refuses `rfork` and `fs.mmap_ro`. `clock.sleep_ms` (`nanosleep`, syscall `35`) is recorded and replayed, including restoring the 16-byte `rem` timespec on `EINTR` (`-4`).
- `--tape` supports package builds. `kuda run`, `kuda test` and the [single-file driver](#choose-a-platform) do not accept it.
- A child of `proc.spawn` writes to the terminal itself. Its exit status is on the tape and its output is not. `proc.run` returns the output to the program, so it replays in full.
- The program always has a stack of 8 MiB, whatever `ulimit -s` says. The tape uses file descriptor 200, so `ulimit -n` must be higher than that.
- A program that a signal ends has no exit event. Its replay stops with status 72 at the end of the tape, not with the status of the signal. If the signal comes from the program itself, for example at a null pointer, it prints no place.
- `@budget(stack)` is checked for the program as a normal build runs it. A wait in a tape build can need up to 1 KiB more. A branch has 1 MiB.
- Recordings and replays of `par` programs do not show errors that need two threads at the same time, such as a data race.
- If the program closes standard output and opens another file in its place, a replay prints what the program wrote to that file.
- A replay cannot stop at a line without a call, run backwards or change a value.
- The Linux/arm64 programs were tested in an emulator only.

## Serve an editor or an agent

`kuda lsp` serves an editor through the Language Server Protocol. `kuda mcp` serves an agent through the Model Context Protocol. Both read requests from standard input and write replies to standard output. They take no options and make no network calls.

A checkout has settings for four editors in `editors/`: VS Code, Neovim, Helix and Zed. Each starts `kuda lsp`. If `kuda` is not on your `PATH`, give the editor the path of the binary; in VS Code that is the setting `kuda.lsp.command`.

To try the servers by hand:

```sh
request='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'
printf 'Content-Length: %d\r\n\r\n%s' "${#request}" "$request" | ./bin/kuda lsp
printf '%s\n' "$request" | ./bin/kuda mcp
```

| | `kuda lsp` | `kuda mcp` |
|---|---|---|
| Framing | `Content-Length` header | One JSON object per line |
| Largest message | 1,048,576 bytes | 1,048,576 bytes |
| Largest source | 262,144 bytes per document, 128 open documents | 262,144 bytes per call |
| Largest reply | 1,048,416 bytes | 1,048,576 bytes |
| Status 0 | `shutdown`, then `exit` | End of input |
| Status 1 | `exit` without `shutdown`, or end of input without `exit` | |
| Files it reads | The other `.kd` files in the folder of a document. For definition and hover also `kuda.toml` and the folder of an imported package, and for a rename the `.kdm` files in the folder | None |
| Child processes | `kuda facts`, for `textDocument/codeLens` | `kuda font`, for the two font tools |

A message or a reply above its limit gives the JSON-RPC error `-32602`, and the server reads the next message normally.

### Editor requests

| Method | Answer |
|---|---|
| `textDocument/didOpen`, `didChange`, `didSave`, `didClose` | The first two publish diagnostics from the parser, `check` and `lint` |
| `textDocument/hover` | The type of a local or a field, or the signature of a declaration and its comment |
| `textDocument/definition` | The place where the name is declared, or `null` |
| `textDocument/references` | Each use of the name in the package |
| `textDocument/prepareRename` | The range of the name, or `null` if it cannot change |
| `textDocument/rename` | The edits in each file of the package, or an error |
| `textDocument/completion` | The fields and methods of a value, the variants of an enum, or the names in scope |
| `textDocument/documentSymbol` | The declarations of the document |
| `textDocument/formatting` | The formatted text, up to 131,072 bytes. A larger document gets no edits, and `kuda fmt` rejects it too |
| `textDocument/codeLens` | See [Costs above each function](#costs-above-each-function) |

`initialize`, `initialized`, `shutdown` and `exit` work as the protocol says. Any other request gets `-32601`, and any other notification is ignored.

The server announces `textDocumentSync: 2`, so a client can send only the text that changed. Positions count lines and UTF-16 units, as the protocol specifies.

[Names](#names) describes the answers about names.

The server applies the changes of a notification in order and then checks the document once. A change without a `range` replaces the whole text. If any range is outside the document, the server answers with `-32602` and applies none of the changes in that notification.

Each change checks the whole document again, together with the other files of its package, so the time grows with the size of the package.

#### What the diagnostics cover

The server checks a document together with the other files of its package, so a name or a type that another file defines is not a problem. It shows only the problems in the document itself, with the same code and message that `check` prints.

- A folder is one package if all its `.kd` files name the same package and at most one has a `main`. Files that end in `_test.kd` and hidden files do not count. In any other folder, for example a folder of scripts, each document is checked alone. A document that is not a file on this machine is also checked alone.
- The text of the document is the one in the editor. The other files are read from disk at each check. Save a file to make its new names known to the other documents.
- The server runs only the checker and does not compile. It does not report a misuse of an imported package, an undefined variable or a [form that the native compiler does not support](#forms-that-the-native-compiler-does-not-support) (`KD2415`). Run `kuda check` on the folder for the complete result.
- A `.kdm` document gets the errors of the [markup compiler](../../docs/KUDA_MARKUP.md#diagnostics-kd6000kd6010), `KD6000` to `KD6010`. A name in `{...}` that nothing defines is not reported; `kuda check` on the folder finds it.

In four cases the server cannot use the other files: one of them does not parse, one cannot be read, together they are larger than 1,048,576 bytes, or the folder has more entries than fit into a 65,536-byte list. It then checks the document alone and leaves out `KD2002` and `KD2005`, because another file could define the name or the type. A name that nothing defines is then not reported either.

#### Documents that are too large

A document that the server cannot check completely gets one `KD1000` diagnostic instead of a partial result. The reasons are:

- The text is larger than 262,144 bytes.
- The source fills a table of the parser or the checker, for example with more than 254 comment lines in a row or more than 128 levels of nesting. See [Size limits](#size-limits).
- 128 other documents are open. `textDocument/didClose` makes room for another one.

If an edit makes a document too large, the server drops its text and repeats `KD1000` on each change. Send the full text or open the document again to bring it back.

### Names

The server knows what a name stands for: a function, a method, a struct, an enum, a variant, a field, a constant, a package variable, a type, a trait, a parameter or a local. Two locals with the same name in two functions are two names.

With these two files in one folder, and the cursor on the `Sum` of `start.Sum()`:

```kuda
pkg demo

struct Point { x: i64, y: i64 }

// Sum adds both numbers.
func (p: &Point) Sum() -> i64 {
    return p.x + p.y
}
```

```kuda
pkg demo

func total() -> i64 {
    let start = Point.{ x: 1, y: 2 }
    return start.Sum()
}
```

| Request | Answer |
|---|---|
| Definition | `Sum` in the first file |
| References | The `Sum` in `start.Sum()`, and with `includeDeclaration` also the declaration |
| Rename to `Add` | Two edits, one in each file |
| Hover | `func (p: &Point) Sum() -> i64`, and below it `Sum adds both numbers.` |
| Hover on `start`, or on the `x` in `x: 1` | `start: Point`, or `Point.x: i64` |
| Completion after `start.` | `x`, `y` and `Sum`, each with its type or signature |

Completion after an enum, as in `Color.`, lists its variants. Anywhere else it lists the locals and parameters in scope, the declarations of the package and the keywords. It also works in a line that is not finished, such as `let a = start.`, if the rest of the document parses. A list holds at most 200 items. If there are more, `isIncomplete` is `true` and the list holds only names that begin like the word at the cursor.

The other files of the package are those of the [diagnostics](#what-the-diagnostics-cover), with three differences:

- A file that is open in the editor counts with the text in the editor, also before you save it.
- Files that end in `_test.kd` count too, so a rename changes the tests.
- Declarations of the same name in files for different platforms, such as `sound.linux.kd` and `sound.windows.kd`, are one name. A rename changes all of them. Definition goes to the one for the platform of the document, or for this machine if the document is for all platforms.

Definition and hover also find a function, method or type of an imported package, if the package belongs to the same module and its folder is on disk. References and rename stay in one package. **If other packages use an exported name, change them yourself after a rename.**

#### What has no answer

The server never guesses. Where it is not sure, definition, hover and `prepareRename` answer `null`, and references and completion give an empty list. This holds for:

- Keywords, literals, comments, built-in functions such as `println`, and the types of the language
- Names from the standard library and from another module
- A name that the package declares twice
- A field or a method of a value whose type the server cannot tell
- References to a name of the package while one of its files does not parse or cannot be read
- A document that does not parse. Completion alone also works in one with a single unfinished line
- `.kdm` documents. They have no lenses either. Hover works there, and shows the component around the cursor

Hover has one exception in a `.kd` document: on a keyword, a literal, a comment or a type such as `i64`, it shows the signature of the declaration around the cursor.

#### When a rename is refused

A rename changes each use or nothing. The server makes the edits, reads the result again and compares what each name means before and after. If it refuses the rename, the error `-32602` holds the reason:

| Message | Meaning |
|---|---|
| `not a valid name: 2nd` | A name begins with a letter or `_`, and letters, digits and `_` follow |
| `while is a word of the language` | A keyword, or a built-in name such as `print` or `Duration` that always means the built-in. A field, a method or a variant can be called `print` |
| `the package already declares Sum`, `the function already has a local x`, `the type already has a member x` | The new name is taken. A field, a parameter or a local also cannot get the name of a declaration of the package |
| `x would change what another name means` | The new name would hide another one, or another one would hide it. The other one can be a built-in function that the package calls, such as `min` |
| `there is no name here that can change` | `prepareRename` answers `null` for the same place |
| `main cannot change: a program starts at main` | Other names that stay are `self`, an `extern` function, a capability, a name that the package declares twice, and a method of a trait from another package. The message says which one it is |
| `a file of the package cannot be read, so the rename could miss a use of Sum` | A file does not parse, or the package is too large. `a text with fields cannot be read` has the same effect: the use could be in a text such as `"{p.x}"` |
| `the meaning of x in line 12 of draw.kd is not known, so the rename could miss it` | The line uses a field or a method with this name, and the server cannot tell the type of the value |
| `a .kdm document of the package uses Sum, and a rename does not change it` | Change the page and the name by hand |
| `the rename has too many edits`, `the edits do not fit in one reply` | The limits are 65,536 edits and the largest reply. `the document is too large` means more than 262,144 bytes |

A rename does not change comments or other text. In three places a name is visible outside of the program, and a rename changes what a user sees:

- If a struct is written as JSON, the name of a field is its key.
- A failed `assert` prints the text of its condition.
- If `main` can return errors of several types, the exit status is the place of the type in alphabetical order.

#### Limits for names

A request about names covers a package of at most 512 files, and the files besides the document may have 1,048,576 bytes together. In a larger package the server uses only the document itself. It still answers for locals, and it finds the declarations in the document. References to a name of the package give an empty list, and a rename of one is refused.

### Costs above each function

`kuda lsp` answers `textDocument/codeLens` with one line for each function of the document:

```text
code 114 B · frame 24 B · no calls · no allocation · no system calls
code 121 B · frame 72 B · 3 calls · no allocation · write
```

The numbers are those of [`kuda facts`](#see-what-each-function-costs) for Linux/amd64. A lens is only a title; it has no command.

| Title | Meaning |
|---|---|
| `allocates (arena)` in place of `no allocation` | The function uses an arena |
| `not in the program` at the end | `main` does not reach the function. It is compiled for its lens only |
| `not measured` | The function is in the text but not in the saved file. If a function that `main` does not reach does not compile, that function and those after it also have this title |
| `generic · not used in this package` | A generic function that nothing calls. One with several instances shows its largest instance |

- The numbers belong to the saved package. The server compiles it when the editor asks for lenses for the first time after the document was opened or saved, and keeps the result until the next save. While you type, the lenses move with their functions and keep the old numbers.
- If the folder is not one package, the server compiles the document alone.
- If the package does not compile, if it needs more than 10 seconds, or if the document is not a file on this machine, there are no lenses and no error.
- The server answers no other request while it compiles.

### Tools for agents

`kuda mcp` supports `initialize`, `ping`, `tools/list` and `tools/call`, and has no resources or prompts. Notifications get no reply. Each tool except `kuda_api` takes the text in `source`, not a path:

| Tool | Result |
|---|---|
| `kuda_check` | Parse and check result with codes, byte offsets and lines |
| `kuda_lint` | Lint findings and counts per rule |
| `kuda_fmt` | Formatted source |
| `kuda_verify` | Contract check counts and violations |
| `kuda_symbols` | Declarations with kind, line and byte range |
| `kuda_font_lint` | Lint report for the text of a `.kdfont` font source |
| `kuda_font_specimen` | An SVG picture of the font |
| `kuda_api` | Short help on a `topic`: `sugar`, `idioms`, `fmt`, `font`, `syntax`, `capabilities`, `errors`, `modules` or `kdm` |

`kuda_check` and `kuda_verify` check the given text alone, and do not compile it.

To test both servers, run their test suite against a compiler:

```sh
./bin/kuda run scripts/test_kudac_native_serve.kd -- ./bin/kuda
```

## Build for Linux on arm64

`--platform=linux/arm64` writes a program for Linux on a 64-bit Arm processor:

```sh
./bin/kuda build --platform=linux/arm64 -o ./hello-arm examples/hello_cell.kd
```

It starts on kernels with pages of 4, 16 or 64 KiB. A failed check prints the same message as on Linux/amd64. `--io=uring` and `--pprof` are not available. [Speed of macOS programs](#speed-of-macos-programs) lists what differs from amd64 in the generated code. The programs were tested in an emulator only, so there are no times for them.

Results are the same as on Linux/amd64, with these differences:

- An invalid operation on floats, such as `0.0 / 0.0`, gives a NaN with the sign bit clear. On amd64 it is set. `println` prints `nan` for both. Only `math.f64_bits`, `math.f32_bits` and `math.copysign` show the sign.
- Frames are multiples of 16 bytes, so `@budget(stack = ...)` and an assertion on bytes can need another number.
- `--seal` builds, and the manifest names the platform `linux/arm64`. A sealed program for this platform has not run on an Arm kernel yet. In `qemu-aarch64` it ends at once with status 71 and `seal: cannot install system call filter`, because the emulator does not take the filter.

### Test these programs without an Arm machine

An emulator can run them. Set `KUDA_ARM64_RUNNER` to the path of a program that takes a Linux/arm64 program and its arguments, for example `qemu-aarch64`:

```sh
export KUDA_ARM64_RUNNER="$(command -v qemu-aarch64)"
./bin/kuda run scripts/test_kudac_arm64.kd -- ./bin/kuda
```

This suite builds fixed programs and 600 generated ones for both Linux platforms, runs them, and requires the same text and the same status. To print one generated program and its output, give its number after the compiler. Without the variable, the suite reads the header and the instructions of the output but runs no arm64 program.

These suites in `scripts` read the same variable:

| Suite | With an emulator |
|---|---|
| `test_kudac_codegen.kd`, `test_kudac_vector.kd`, `test_kudac_darwin.kd`, `test_kudac_format.kd`, `test_kudac_collections.kd`, `test_kudac_const.kd`, `test_kudac_borrow.kd`, `test_kudac_enum.kd`, `test_kudac_funcval.kd`, `test_kudac_generic.kd`, `test_kudac_mdpp.kd`, `test_kudac_tuple.kd` | Runs its programs on Linux/arm64 too, except one that starts itself, and prints how many ran |
| `test_kudac_mir.kd` | Runs the programs that it builds with and without [the intermediate form](#compile-through-the-intermediate-form) |
| `test_kudac_tape.kd`, `test_kudac_where.kd` | Runs each case a second time for Linux/arm64 |
| `test_kudac_tape_cross.kd` | Replays each tape on the platform that did not record it |

An emulator on an x86-64 machine keeps the memory order of that machine, which is stricter than that of an Arm processor. It says nothing about speed.

## Build for macOS on Apple Silicon

`--platform=darwin/arm64` writes a program for macOS on Apple Silicon. You can build it on Linux or on the Mac, and the bytes are the same. The build needs no Mac, Xcode, SDK, linker or `codesign`.

```sh
./bin/kuda build --platform=darwin/arm64 -o ./hello-mac examples/hello_cell.kd
./bin/kuda build --platform=darwin/arm64 -o ./lines-mac examples/wc_script.kd
./bin/kuda build --platform=darwin/arm64 -o ./kuda-mac kudac/standalone
```

Copy the files to the Mac with a tool that keeps the file mode, such as `scp -p`, and start them. The third one is the compiler itself. On the Mac it builds programs for the Mac by default, runs tests, serves editors and builds itself.

The output is a Mach-O file with an ad-hoc signature, which Apple Silicon requires of every program. An ad-hoc signature names no developer, and the file is not notarized, so use it on your own machines. To distribute a program to others, sign and notarize it with Apple's tools.

### What is missing on macOS

`par`, channels, `alt`, `net`, `atomic` operations, `proc.run`, `proc.spawn`, `proc.exec`, files, standard input, the environment and the clocks work. macOS on Intel processors is not a target.

| Feature | On macOS |
| --- | --- |
| `--seal`, `--io=uring`, `--instrument=counts`, `--pprof` | The build stops, for example with `--seal is not supported on darwin/arm64` |
| `--tape` | The program only [replays tapes from Linux](#replay-on-another-platform). It stops when you set `KUDA_RECORD` |
| `--facts` and `kuda facts` | Work. They name imported functions of `libSystem` in place of Linux system calls |
| `@assert_fact` on `system_calls` or `failure_calls` | `KD3404 @assert_fact: system_calls is not measured on darwin/arm64`. Assertions on the other facts are checked |
| `@realtime` | Works. A message says `can block in a system call of macOS` and does not name the call |
| `kuda get` | Starts `git` for every module from the network, because `std.https` can read no trust store on macOS. `--archive` needs no `git` |

### What is different on macOS

- Error numbers in a program are those of Linux, for example 39 for a folder that is not empty. A `match` on an error code needs no change.
- The main thread has a stack of 16 MiB. Linux uses `ulimit -s`, usually 8 MiB. A stack that overflows ends the program with `SIGSEGV` on both.
- `clock.wall_ns()` has a resolution of 1 microsecond.
- `fs.fsync` asks the drive to empty its cache (`F_FULLFSYNC`), so it can take longer than on Linux.
- `proc.run` keeps the input of the child in a file. The file has a name for a moment, in the folder that `TMPDIR` names or else in `/tmp`. `kuda run` and `kuda test` build their program in the same folder.
- `fs.list` returns the record layout of Linux.
- An invalid operation on floats gives a NaN with the sign bit clear, as in [programs for Linux/arm64](#build-for-linux-on-arm64).
- `@budget(stack = ...)`, `max_stack` and `stack_bytes_max` count the stack of the program's own functions. What a function of macOS uses while it runs is not included.

### Tasks and the network on macOS

Programs with `par`, channels, `alt` and `net` need no change for macOS. Tasks have the same limits as on Linux, such as 128 at the same time, and with one thread they run in the same order. `@budget(threads = N)` sets the number of threads, and without it there are four, as on Linux.

A thread with no task to run waits in `kevent` and uses no processor time. One call of `kevent` says which descriptors the tasks wait for and returns those that are ready, so many connections do not need a call each.

Error numbers of `net` and the bits that `net.poll` returns are those of Linux. A write to a connection that the other side has closed returns an error and does not end the program with `SIGPIPE`. These points differ:

- The first write after the other side has reset the connection returns 32 on macOS, where Linux returns 104 once and then 32. Treat both as closed.
- `net.close` ends the waits of other tasks for that connection with error 9 on all threads. Do not close a connection with `fs.close`: a task that waits for it then waits until its time limit, or for good.
- `net.poll` can return up to 1 ms late when a descriptor has news that the caller did not ask for, such as an end that only `0x2000` reports.
- A second thread does not help a server that does nothing but echo, because such a server spends nearly all its time in the kernel.

A server with many connections meets three limits of macOS:

| Limit | What happens | What to do |
|---|---|---|
| More than 128 connections wait for `net.accept` | A Mac drops some of them. `net.dial` can then return 104, or succeed for a connection that the server never sees. Linux makes the client wait instead | Accept in several tasks |
| 256 open descriptors, unless the shell says otherwise | Opening another one fails | Run `ulimit -Sn 4096` before you start the server |
| 16,384 ports for outgoing connections | macOS keeps the port of a closed connection for 30 seconds on the side that closed first. More than about 500 new connections per second for a long time use up the ports | Keep connections open and use them again |

### How a program calls macOS

A program calls functions of `/usr/lib/libSystem.B.dylib`, such as `open`, `write` and `fork`, as a C program does. It holds no kernel call (`svc`) of its own, because Apple keeps the functions of this library from one release to the next and does not promise that for the numbers of the kernel calls.

The file names only the functions that the program uses:

| Program | Functions |
|---|---|
| Prints a text | `write`, `__error` and `_exit` |
| Has checks that can fail | also `writev` |
| Has tasks | also `kqueue` and `kevent` |
| Has more than one thread | also `pthread_create`, `os_unfair_lock_lock` and `os_unfair_lock_unlock` |
| Uses `net` | also `socket` and the functions that belong to it |
| Built with `--tape` | only `read`, `write`, `open`, `close`, `fcntl`, `mprotect`, `_exit` and `__error`, whatever it does |

`dyld`, the loader of macOS, looks them up before the program starts, and refuses to start a program when one is missing. Then it makes the table of their addresses read-only. To see the names on a Mac:

```sh
dyld_info -imports ./hello-mac
```

The table takes one page of 16 KiB in the file, so the smallest program has about 33 KB.

The file declares macOS 12.0 as the oldest version, because it uses the form that Apple calls chained fixups (`DYLD_CHAINED_PTR_64_OFFSET`). All functions that a program can name are in macOS 12.0 too. The programs were run on macOS 27.3.1 only.

This section is about `kuda build -o`. The [single-file driver](#choose-a-platform) with `--platform=darwin/arm64` builds kernels that only compute a number. They take `_exit` from the same library in the same way.

### Check a build on Linux

```sh
./bin/kuda run scripts/test_kudac_darwin.kd -- ./bin/kuda
./bin/kuda run scripts/test_kudac_darwin_tasks.kd -- ./bin/kuda
```

The first suite runs none of the programs for macOS. It does this:

- It builds programs for macOS, reads their headers and load commands, and compares each page hash of the signature with the SHA-256 of the page.
- It reads the names of the functions that a program imports. It fails for a name that is not in its list `allowed`, and for an instruction that enters the kernel. A new function of macOS in the runtime needs an entry in that list.
- It checks the size of the code, the frames and the number of checks of a few functions with `@assert_fact`.
- It builds fourteen of the fifteen programs of the next section for the machine that it runs on and compares their output. It builds the other one, `mir-globals`, for macOS only. With an [emulator](#test-these-programs-without-an-arm-machine) it also runs thirteen of them for Linux/arm64, which uses the same code generator. The last one starts itself, and the kernel of an x86-64 machine cannot start an arm64 program.

The second suite has the programs with tasks and the network. On Linux it builds each one for both systems, runs the one for Linux and checks its output, and reads the names that the one for macOS imports.

### Check a build on a Mac

Four suites run on the Mac. For each one, you build the suite for macOS on Linux, copy it to the Mac together with `kuda-mac` and a folder, and start it there. A suite starts only the compiler and the programs that it built.

**Programs.** Each of the fifteen programs gives another output or status if the compiler loses a register, a frame, a check or an argument. Two of them, `files` and `children`, call macOS for files, folders, child processes, pipes and clocks.

1. On Linux, build the suite:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./suite-mac scripts/test_kudac_darwin.kd
   ```

2. Copy `suite-mac` and `kuda-mac` to the Mac and make an empty folder `programs` next to them.
3. On the Mac, run the suite with the compiler and the folder. It prints fifteen `PASS` lines and exits with status 0:

   ```sh
   ./suite-mac ./kuda-mac ./programs
   ```

`programs` then holds the sources and binaries, and you can delete it.

**[Loops with vector code](#loops-that-handle-16-bytes-per-step).** The cases cover every length from 0 to 70 at every start offset from 0 to 17, overlapping slices, ranges that end outside a slice, and slices that end where the memory of the program ends. Each case runs twice: with the default options and with `--direct`. The suite on Linux writes the output and the status of each program to `results.txt` in the folder, and the Mac must give the same.

1. On Linux, build the suite, and run it with a new folder as the second argument:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./vector-mac scripts/test_kudac_vector.kd
   mkdir ./vectors
   ./bin/kuda run scripts/test_kudac_vector.kd -- ./bin/kuda ./vectors
   ```

2. Copy `vector-mac`, `kuda-mac` and the folder `vectors` to the Mac.
3. On the Mac, run the suite with the compiler and the folder. The last line ends with `0 failed`. Linux runs a few more cases, for example those for `--tape`:

   ```sh
   ./vector-mac ./kuda-mac ./vectors
   ```

**Tasks and the network.** An error in a scheduler can show once in many runs, so the suite runs each program 20 times and stops at the first run that differs from Linux.

1. On Linux, build the suite, and run it with a new folder as the second argument:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./tasks-mac scripts/test_kudac_darwin_tasks.kd
   mkdir ./tasks
   ./bin/kuda run scripts/test_kudac_darwin_tasks.kd -- ./bin/kuda ./tasks
   ```

2. Copy `tasks-mac`, `kuda-mac` and the folder `tasks` to the Mac.
3. On the Mac, run the suite with the compiler and the folder. It prints 22 `PASS` lines and `each program ran 20 times`, and exits with status 0. A number after the folder sets another number of runs:

   ```sh
   ./tasks-mac ./kuda-mac ./tasks
   ```

The programs listen on 127.0.0.1 only, on ports from 20000 to 29999. The suite starts `/bin/sh` for the program that has 1,000 connections at the same time, because that one needs more than 256 descriptors.

**Tapes from Linux.** The suite on Linux records sixteen programs with `--tape`, for Linux/amd64 and for Linux/arm64, and leaves the tapes and what each program printed in a folder. The Mac must print the same.

1. On Linux, build the suite, and run it with a new folder as the second argument. Without `KUDA_ARM64_RUNNER` it records on Linux/amd64 only:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./cross-mac scripts/test_kudac_tape_cross.kd
   mkdir ./tapes
   ./bin/kuda run scripts/test_kudac_tape_cross.kd -- ./bin/kuda ./tapes
   ```

2. Copy `cross-mac`, `kuda-mac` and the folder `tapes` to the Mac.
3. On the Mac, run the suite with the compiler and the folder. Give both with their full paths. It ends with the number of replays and status 0:

   ```sh
   ./cross-mac "$PWD/kuda-mac" "$PWD/tapes"
   ```

#### Cases to run by hand

Start in the folder of the archive or the checkout, with the three programs from the start of this section and the Linux compiler in `bin/kuda`. Save these two programs as `calc.kd` and `deep.kd`:

```kuda
pkg calc

func Add(a: i32, b: i32) -> i32 { return a + b }

test "adds" { assert(Add(2, 2) == 4) }
test "adds wrongly" { assert(Add(2, 2) == 5) }
```

```kuda
pkg deep

func down(n: i64) -> i64 { return down(n + 1) + 1 }
func main() -> i32 { return down(0) as i32 }
```

| Command | Expected output | Status |
| --- | --- | --- |
| `codesign -v ./hello-mac` | none | 0 |
| `codesign -dv ./hello-mac` | among others `Identifier=kuda.native` and `flags=0x20002(adhoc,linker-signed)` | 0 |
| `dyld_info -imports ./hello-mac` | names, each with `(from libSystem)` | 0 |
| `./hello-mac` | `HELLO_KUDA_TIER1_CELL` and `15069632` | 0 |
| `./lines-mac LICENSE` | `LICENSE: 21 lines, 1077 bytes` | 0 |
| `./lines-mac missing` | `missing file: missing` | 1 |
| `./kuda-mac version` | `kuda` and the version, then `darwin/arm64` in brackets | 0 |
| `./kuda-mac test calc.kd` | `PASS adds`, `calc.kd:6: assertion failed: Add(2, 2) == 5` and `FAIL adds wrongly` | 1 |
| `./kuda-mac run deep.kd` | none from the program | 139 |
| `./kuda-mac build -o ./rebuilt kudac/standalone` | none | 0 |
| `cmp kuda-mac rebuilt` | none | 0 |
| `./kuda-mac build --platform=linux/amd64 -o ./kuda-linux kudac/standalone` | none | 0 |
| `cmp bin/kuda kuda-linux` | none, if `bin/kuda` was built from this source for Linux/amd64 | 0 |

## Build a browser module

`--target=browser` writes JavaScript from a `.kd` file or a directory. `check` runs the same compiler passes without writing an output file.

```sh
./bin/kuda check --target=browser view.kd
./bin/kuda build --target=browser view.kd view.js
```

```kuda
pkg view

import x.browser

func connect(panel: browser.Value) {
    let env = browser.Global()
    let opts = browser.Object.{ scale: 2, values: browser.Array(1, 2) }
    let item = browser.New(env.Widget, panel, opts)
    item.oninput = | e: browser.Value | {
        if browser.Type(e.data) == "number" {
            panel.value = e.data * opts.scale
        }
    }
}

func main() {
    let env = browser.Global()
    connect(env.document)
}
```

| In Kuda | In JavaScript |
|---|---|
| `browser.Global()` | `globalThis` |
| A field of a `browser.Value` | A property of the object |
| `browser.Object.{ ... }` | An object literal |
| `browser.Array(...)` | An array |
| `browser.New(class, arguments...)` | `new class(arguments...)` |
| `browser.Type(value)` | `typeof value` |
| `\| e: browser.Value \| { ... }` | A function |
| `browser.Await(promise)` | `await promise`. The function around it returns a promise |
| `browser.Invoke(item, "close", ...)` | A call of a method that may be missing |
| `browser.Try(run, recover)`, `browser.TryAsync(run, recover)`, `browser.Throw(error)` | `try`, `catch` and `throw` |

[The language of the browser target](../../docs/WEB_AND_GFX3D.md#the-language-of-the-browser-target) lists the functions and describes `defer`, `@embed_str` and exported constants.

Browser builds can [link a 3D scene or camera](../../docs/WEB_AND_GFX3D.md#link-a-3d-scene-or-camera) using `import std.scene`, `import std.scene3d`, `import std.water` or `import std.camera`. The compiler includes the camera WebAssembly module automatically when the program uses `scene.show` or `camera.createCamera`. You only need to serve the emitted JavaScript module alongside your page.

For a package, run `kuda build --target=browser -o view.mjs view`. Kuda reads the visible `.kd` files in `view` in filename order and skips `_test.kd` files. With a project named `app`, `import app.math` links the local `math` package. Only the entry package publishes ES exports. See [Build a browser package](../../docs/WEB_AND_GFX3D.md#build-a-browser-package) for a complete example.

The output runs in strict mode and calls `main` when present. Use `import "./view.js" as view` for a local ES module and `@export("render")` on a function to publish it. A library with exports can omit `main`. Load an ES module with `<script type="module">`. See [the two-file example](../../docs/WEB_AND_GFX3D.md#import-and-export-es-modules).

The target refuses what it cannot translate and gives the position. For example, a variable without an initial value gives `browser bindings require an initializer`. A failed build writes no file. `docs/WEB_AND_GFX3D.md` has more about programs for a web page.

`kuda build --target=browser --compact` writes a shorter module, with short names and no line breaks. Exported names stay. The module of the program above has 212 bytes with the flag and 379 without it.

## Speed of Linux/amd64 programs

The compiler does five things to make programs faster. They need no flag, and they also apply to Linux/arm64 and macOS:

- It keeps the most used locals of each function in registers.
- It passes scalar arguments and results in registers and gives a function only the stack frame that it needs.
- It leaves out an index or division check when a stated rule proves that the check cannot fail.
- It expands a very small function at its calls.
- It handles 16 bytes per step in a loop that fills, copies or compares an array or slice, or adds up its elements.

Most functions go through [an intermediate form](#compile-through-the-intermediate-form), which chooses registers and frames by rules of its own. The two sections about [locals](#locals-in-registers) and [calls](#calls-and-stack-frames) describe the functions that do not, and every function of a build with `--mir=off`.

The checks that remain, their messages, the exit statuses and integer wrapping do not change. The same input produces the same bytes.

The table shows the best of 15 runs, or of nine for the last line, on one Intel Core Ultra 9 285 host. Other work ran on the host at the same time. All times are from before the intermediate form became the default. The first column was measured earlier on the same host. The last column also used `-fno-tree-vectorize`. The last line compiles one fixed version of the compiler's source.

| Program | Locals on the stack | Locals in registers | Now | `gcc -O0` | `gcc -O2` |
| --- | --- | --- | --- | --- | --- |
| Prime sieve | 490 ms | 144 ms | 112 ms | 488 ms | 96 ms |
| Recursive Fibonacci | 226 ms | 112 ms | 30 ms | 160 ms | 21 ms |
| FNV hash over 1 MiB, 200 rounds | 307 ms | 145 ms | 145 ms | 327 ms | 146 ms |
| Matrix multiplication | 75 ms | 18 ms | 15 ms | 44 ms | 14 ms |
| The compiler compiling itself | 2,968 ms | 596 ms | 471 ms | | |

### Locals in registers

A local can live in a register when it holds one value of 8 bytes or less: an integer, bool, float, enum, pointer or reference. These stay on the stack:

- A local whose address the function takes, for example with `&mut x`.
- A local that a `par` branch or a `defer` body uses.
- Structs, slices, strings, optionals and arrays.
- Whatever is left when the registers run out. A local that is live across a call has five registers to compete for, or four in a program with `par` or channels. A local with no call in its scope has three more.

The compiler counts how often each local appears and multiplies by eight for each enclosing loop. It emits every function three times: once to count, once with the chosen registers, and once when it knows how large the frame has to be.

### Calls and stack frames

The first four scalar parameters travel in registers and a scalar result comes back in one. Everything else goes through a block that the caller reserves. The functions of the bundled runtime keep all their parameters in that block.

- A function that needs no stack slots has no frame.
- A function that calls nothing and needs at most 128 bytes keeps its slots below the stack pointer and does not move it.
- In a program with `par`, a function that calls nothing and needs at most 1,024 bytes relies on the stack check of its caller.
- Statements such as `if n < 2 { return n }` at the start of a function run before its frame exists.

The registers that a function saves are part of its frame, so `@budget(stack = ...)` includes them. An expanded function adds its locals to the frame of its caller. If a budget does not hold that way, the compiler builds the program again without expansion and with every parameter in the block, and then checks the budget.

A program built with `--tape` has larger frames, because a stop in a replay walks them and reads the parameters. Every function there keeps a frame pointer and a slot for each parameter, and no call is expanded. A stack budget is a promise about the program that ships, so the compiler checks it on the frames of the normal build. A budget that holds in a normal build holds with `--tape`.

### Checks that a proof makes unnecessary

The program checks an index into an array or slice at run time. The compiler leaves the check out only when it can prove that the index is at least 0 and less than the length. It does the same for a divisor that it can prove is not 0. Slice bounds such as `s[a..b]` always keep their check.

A proof uses facts of the form `a - b <= c`. Here `a` and `b` are integer locals, lengths of slice locals or zero, and `c` is a constant. Facts come from:

- `for i in a..b` and `for i, x in s`, inside the loop.
- The condition of an `if`, `while` or `guard`, on the path where it holds or fails. In `a && b`, the check in `b` can use `a`.
- An assignment such as `let half = n / 2`.

These loops need no check:

```kuda
func sum(s: []u8) -> usize {
    var t: usize = 0
    for i in 0..s.len { t += s[i] as usize }
    return t
}

func equal(s: []u8) -> bool {
    var same = true
    for i in 1..s.len { same = same && s[i] == s[i - 1] }
    return same
}

func before(s: []u8, stop: u8) -> usize {
    var i: usize = 0
    while i < s.len && s[i] != stop { i += 1 }
    return i
}
```

The compiler drops a fact when it might not hold any more:

- An assignment to a local or slice drops the facts about it. `i += 1` shifts them instead, if the sum cannot wrap.
- A loop first drops the facts about everything that its body assigns.
- After an `if` or a `match`, only what holds on every path remains.
- A local whose address the function takes, or that a method is called on, has no facts. Neither do package variables and struct fields.
- An operation that could wrap gives no fact. For example `s.len - 1` wraps for an empty slice, so `while i < s.len - 1` proves nothing on its own. After `guard s.len > 0 else { return 0 }` it does.
- Code in a `par` branch keeps all its checks.

If the compiler finds no proof, the check stays. That costs time and nothing else. A common case is `for i in 0..n { sum += s[i] }` with no comparison of `n` and `s.len`. Put `guard n <= s.len else { return 0 }` before the loop, and the check goes away.

`--proof-opt` controls this:

| Option | Effect |
| --- | --- |
| `--proof-opt=on` | Leaves out proven checks. This is the default |
| `--proof-opt=off` | Checks every index, so every loop handles one element at a time. Use it to compare a program with and without the proofs |
| `--proof-opt=count` | As `on`, and prints how many checks were left out and how many loops got [vector code](#loops-that-handle-16-bytes-per-step) |

For the compiler itself:

```text
$ ./bin/kuda build --proof-opt=count -o ./rebuilt kudac/standalone
proof-opt: removed 2099 of 26613 index checks and 44 of 103 division checks
proof-opt: loops with vector code: 145
```

The numbers count places in the emitted code, so a function that is expanded twice counts twice. A division by a literal other than 0 has no check and is not counted.

### Loops that handle 16 bytes per step

These three loops handle 16 bytes per step instead of one element:

```kuda
func fill(xs: []mut u8, n: usize, c: u8) {
    for i in 0..n { xs[i] = c }
}

func copy(xs: []mut u8, ys: []u8, n: usize, at: usize) {
    for i in 0..n { xs[i + at] = ys[i] }
}

func equal(xs: []u8, ys: []u8, n: usize) -> bool {
    for i in 0..n { if xs[i] != ys[i] { return false } }
    return true
}
```

The program behaves as if each loop took one element at a time. That includes slices that overlap and an index check that fails.

This section describes the direct path of the compiler, which writes the code of a function in one pass. A default build also uses [an intermediate form](#compile-through-the-intermediate-form), which has vector code for more loops, such as a sum. [Which loops get vector code](#which-loops-get-vector-code) compares the two.

The direct path looks for these shapes and no others:

| Shape | The whole body of the `for` loop | Elements |
| --- | --- | --- |
| Fill | `xs[i] = c` | `bool` and integers of 1, 2, 4 or 8 bytes |
| Copy | `xs[i] = ys[i]`, both with the same element type | the same |
| Compare | `if xs[i] != ys[i] { ... }` without `else`, both with the same element type. The block can hold anything | the same |

- `i` is a `usize`. The range can be `a..b` or `a..=b`. In `for i, x in ys`, `x` can stand for `ys[i]`.
- An index is `i` plus or minus `usize` values that the loop does not change: numbers, constants, variables, struct fields, `.len`, casts to `usize`, and products of these. `row * width + i` and `i - 1` are fine. `2 * i`, `n - i` and `ys[order[i]]` are not.
- `xs` and `ys` are arrays or slices, given by a name or by struct fields as in `self.data[i]`. A reference to an array works too.
- `c` is a value that the loop does not change. It can use arithmetic and casts, but no call, no element of an array, `/` or `%`.

On the direct path, a loop that differs in any point runs one element at a time. So does a loop in a `par` branch or a `defer` body, a fill or copy over a constant range of fewer than 32 elements, and a compare of fewer than 64 bytes.

The compiler emits the usual loop and puts a faster one in front of it. When the program reaches the loop, the faster one does this:

1. It counts the elements in the range that lie inside the slices. A fill or a copy does nothing below 8 elements or 16 bytes, a compare below 64 bytes.
2. A copy compares the two addresses. If the target starts 1 to 15 bytes after the source, or 1 to 31 bytes on arm64, it does nothing, because each step would read bytes that it has yet to write. Every other overlap is safe.
3. It handles as many steps of 16 bytes as fit and moves `i` past them. A comparison stops before the step that holds a difference. On arm64 a fill and a copy take 32 bytes per step, after one step of 16 bytes if their number is odd.

The usual loop then does the rest: the last elements, the element that differs, and an index check that fails, with its usual message.

The table shows the best of 15 runs with 1 MiB of `u8`, 400 rounds, on the Linux host described above. [Speed of macOS programs](#speed-of-macos-programs) has the numbers for a Mac.

| Loop | One element at a time | 16 bytes per step | `gcc -O2` | `gcc -O2 -fno-tree-vectorize` |
| --- | --- | --- | --- | --- |
| Fill | 44.8 ms | 4.9 ms | 5.2 ms | 5.2 ms |
| Copy | 108.3 ms | 6.7 ms | 6.0 ms | 6.2 ms |
| Compare | 134.6 ms | 10.6 ms | 57.7 ms | 58.6 ms |

GCC calls `memset` and `memcpy` for the first two.

For MIR loops, `--cpu=generic` keeps the SSE2 or NEON baseline. On Linux amd64, `--cpu=native` enables features found on the build machine. `--cpu=haswell` selects AVX2 and FMA for an amd64 target without checking the machine that will run the binary. Use `--fast-math` to permit regrouping floating-point reductions and using fused multiply-add in dot products. The result can round differently. Integer dot products on 64-bit elements still use scalar multiplication.

For the baseline, the code uses SSE2 on x86-64 and NEON on arm64. `--simd=scalar` leaves it out and keeps the proofs. `--proof-opt=off` leaves out both. A program built with `--tape` or `--instrument=counts` also handles one element at a time, because a replay and a count refer to single iterations.

### Small functions expanded at their calls

A call has a cost even when the function does little. The compiler puts the body in place of the call when all of this holds:

- The body is one `return` statement of at most 36 tokens. For a function that calls itself, any simple body of at most 40 tokens will do.
- The function returns one scalar value or nothing.
- The body has no loop, `match`, `defer`, `par`, `fail`, `?`, `assert` or print call, and no parameter or local above 32 bytes.
- The function is not generic and has no `@budget`, `@stack_bound`, `@assert_fact` or disk limit. A function with `@realtime` can be expanded.
- The call is not in a `par` branch or a `defer` body.

Expansions go at most five deep and add at most 2,400 tokens to a function, so a function that calls itself can grow a lot. `kuda facts` shows this function with 2,672 bytes of code, and with 76 bytes when an `@assert_fact` keeps it from being expanded:

```kuda
func fib(n: i32) -> i32 { if n < 2 { return n } return fib(n - 1) + fib(n - 2) }
```

A build with `--instrument=counts` or `--tape` expands nothing, so its report counts every call and a stop shows every call.

### Use measured counts

Loop depth is a guess. A shallow loop can run far more often than a deep one. Give the compiler a counts report to use measured numbers instead:

```sh
F=kudac/standalone/testdata/pgo.kd
./bin/kuda build --instrument=counts -o ./counted $F
./counted 2> counts.txt
./bin/kuda build --pgo=counts.txt -o ./tuned $F
./tuned
```

This example is made to show the largest effect. Expect less from ordinary programs: many compile to the same bytes with and without a profile.

A profile changes which locals get registers and which functions are expanded. A simple function of up to 120 tokens is expanded if it was called at least 1,000 times. A function that never ran is not expanded.

An entry counts when the package, function, line and loop number all match. Make a new report when you edit the source. The [intermediate form](#compile-through-the-intermediate-form) uses loop counts relative to calls of the enclosing function to prioritize values in frequently executed blocks when assigning registers. Without useful counts, the compiler estimates the frequency from the loop depth. When nothing matches, the compiler prints a note and continues. It skips the program's own lines in the file, and you can append reports from several runs.

On Linux, when the host and target architectures match, you can do all three steps in one build.

```sh
./bin/kuda build --pgo-train="README.md" -o ./tuned examples/wc_script.kd
```

The compiler runs the instrumented program with a 60-second time limit. The program can have side effects. It must exit successfully. Its standard output goes to `/dev/null` and its standard error supplies the counts. Reports such as `--time` and `--mir=count` describe the final build. Use `--pgo-train=` for no arguments. The compiler splits the value at whitespace without invoking a shell. For arguments that contain spaces, longer runs, or counts from several inputs, use the separate commands above.

- The build stops with `KD3402` and writes no output when the file is missing, has no `kuda-count` line, or has a damaged one.
- For a macOS program, make the counts with a Linux/amd64 build, because `--instrument=counts` does not build for macOS.
- `kuda run` and the [single-file driver](#choose-a-platform) do not accept `--pgo`.

### Compile through the intermediate form

The compiler has two ways to write the machine code of a function. The direct path reads the function and writes its code in one pass. The other way puts an intermediate form between the two, called MIR, and improves the function there. A default build uses MIR for each function that it can express, and the direct path for the others. `--direct` turns MIR off. In v0.20.0 and before, you had to ask for MIR with `--mir`.

`--mir=count` prints how much of the program went through MIR. For the compiler itself:

```text
$ ./bin/kuda build --mir=count -o ./rebuilt kudac/standalone
mir: 5226 of 5289 functions (98.8 percent) went through MIR, 63 fell back
mir: 61 fell back: a loop with vector code
mir: 2 fell back: a function value
```

The numbers belong to this one program. They count each function that gets code, so a function that is [expanded at all its calls](#small-functions-expanded-at-their-calls) does not count. `100.0 percent` means that no function of the program fell back. It does not mean that MIR knows the whole language, and the next program can have another share.

A function that falls back is compiled as with `--direct`, so a program that builds with `--direct` also builds without it. Both programs print the same text, stop at the same checks with the same messages and end with the same status.

| Flag | Effect |
| --- | --- |
| `--mir`, `-O2` | Uses MIR for each function that it can express. This is the default |
| `--direct`, `--mir=off`, `--fast`, `-O0` | Uses the direct path for all functions |
| `--mir=count` | The same, and prints the counts and the first reason of each function that fell back |
| `--mir=print` | The same, and writes the MIR of each function that did not fall back to standard output |
| `--mir=verify` | The same, and checks the MIR after it is built and after each pass. A broken rule stops the build |
| `--mir=check:FILE` | Reads what `--mir=print` wrote from `FILE` and checks it against the functions of the program. This writes no program. The status is 1 if a function breaks a rule |

You can give the flag more than once, for example `--mir=count --mir=verify`.

This function multiplies each element of a slice:

```kuda
func scale(out: []mut i64, k: i64) {
    for i in 0..out.len { out[i] = out[i] * k }
}
```

`--mir=print` writes it like this. Each value has one definition, and `phi` picks a value by the edge that led to the block. The index check is gone because `i` stays below `out.len`:

```text
func main.scale(ptr, u64, i64) {
b1:
  %1: ptr = out
  %4: i64 = param 1
  %2: ptr = load [%1]
  %3: u64 = load [%1 + 8]
  %6: bool = cmp.ugt %3, 0
  branch %6, b5, b3
b5:
  jump b2
b2:
  %10: u64 = phi b2.0 %18, b5.0 0
  %13: i64 = load [%2 + %10 << 3]
  %15: i64 = mul %13, %4
  store i64 [%2 + %10 << 3], %15
  %18: u64 = add %10, 1
  %19: bool = cmp.ult %18, %3
  branch %19, b2, b3
b3:
  ret
}
```

MIR covers these statements: `let`, `var`, assignments, `if`, `guard`, `while`, `for`, `match`, `break`, `continue`, `defer`, `errdefer`, `return`, `fail`, `arena` and calls. It covers numbers, text, slices, arrays, structs, tuples, references, optionals, results with `?` and `??`, enums without data, the `atomic` functions, `os.resources` and `print`. A function falls back when it has one of these:

- A loop with vector code that only the direct path has. See [the next section](#which-loops-get-vector-code).
- `par`, `alt`, channels or network calls.
- Vector values or matrices.
- A [`@banked` variable](#keep-two-copies-of-a-package-variable), or `proc.fork` in a program with tasks.
- `@assert_fact` or a budget for disk writes.
- An enum with data, or a `match` with a condition, a name for the value or a block that gives a value.
- A [function value or a closure](#function-values-and-closures).
- More than 32,768 instructions, 2,048 blocks or 512 variables.

The passes compute constants, remove copies, repeated and unused work, and move work that does not change out of a loop. They turn `/` and `%` of an unsigned number by a power of two into a shift or a mask, and leave out a store that a later store covers. In a loop that calls nothing and has one exit, an index check that would run in each step runs once before the loop, for the last index.

This is the median of 15 runs on a host with the same processor as the first table, with other work running:

| Program | `--direct` | Default |
| --- | --- | --- |
| Prime sieve | 167 ms | 167 ms |
| Recursive Fibonacci | 51 ms | 59 ms |
| FNV hash over 1 MiB, 200 rounds | 231 ms | 227 ms |
| Matrix multiplication | 24 ms | 16 ms |
| Comparison of 1 MiB of `u8`, 2,000 rounds | 73 ms | 77 ms |

The default is slower for Fibonacci. Measure your program with both.

What to know:

- MIR works for Linux/amd64, Linux/arm64 and macOS. Programs for Windows and iOS take the direct path. The Linux/arm64 programs were tested in an emulator only.
- `--tape`, `--instrument=counts`, `--pprof`, `kuda test` and a build of a library without `main` do not use MIR.
- The two paths give a function frames of other sizes. When a stack limit or an `@assert_fact` does not hold because of MIR, the whole program takes the direct path. A limit that holds only with the smaller frames of MIR passes a default build and stops one with `--direct`.
- `kuda build --facts` describes the code of that build. `kuda facts` has no flag for the path.

### Which loops get vector code

A loop with vector code handles 16 bytes per step instead of one element. Each path knows some loops that the other does not:

| Loop | Direct path | MIR |
| --- | --- | --- |
| Fill, `xs[i] = c`, or copy, `xs[i] = ys[i]` | `bool` and integers | Any number, also in a `while` loop. The index is `i`, and no index check stays in the loop |
| Fill or copy with an offset, `xs[at + i] = ys[i]` | `bool` and integers | No, unless all index checks are proven or run before the loop |
| Compare, `if xs[i] != ys[i] { ... }` | `bool` and integers | No |
| Sum, `total += xs[i] as u64` | No | `u8`. On amd64 also `u32`, `u64` and `i64` |
| `xs[i] = ys[i] + zs[i]`, or with `-` or `*` | No | `i32`, `u32`, `f32` and `f64` |

On amd64, MIR also packs independent `f32` operations in an exact `for i in 0..4` loop. These can include division, `math.sqrt` and ordered minimum and maximum selections. For example, `out[i] = 1.0f32 / math.sqrt(lengths[i])` can use packed square root followed by packed division. The scalar and packed paths round at both steps. The optimizer supports scalar `sqrt` on both amd64 and arm64 for `f32` and `f64`.

A default build never loses vector code that the direct path has. When the direct path has vector code for a loop and MIR does not, the whole function takes the direct path. So this function has vector code for the comparison and adds one element at a time:

```kuda
func check(xs: []u8, ys: []u8) -> u64 {
    guard xs.len == ys.len else { return 0 }
    var total: u64 = 0
    for i in 0..xs.len { total += xs[i] as u64 }
    for i in 0..xs.len { if xs[i] != ys[i] { return 0 } }
    return total
}
```

Put the two loops in two functions, and both have vector code. `--proof-opt=count` prints how many loops got it. `--simd=scalar` and `--proof-opt=off` leave out all of it, on both paths.

### Speed of macOS programs

Programs for macOS on Apple Silicon use all five methods. The times in this section are from v0.20.0 or before, when a build did not use [the intermediate form](#compile-through-the-intermediate-form) by itself. The first table shows the effect of the first four methods. It has the best of seven runs, or of five for the last line, on one Apple Silicon Mac with macOS 27.3.1 and Apple clang 21.0.0. The last column also used `-fno-vectorize -fno-slp-vectorize`. The last line compiles one version of the compiler's source on the Mac.

| Program | Locals on the stack | First four | `cc -O0` | `cc -O2` | `cc -O2`, no vectors |
| --- | --- | --- | --- | --- | --- |
| Prime sieve | 653 ms | 105 ms | 211 ms | 67 ms | 87 ms |
| Recursive Fibonacci | 266 ms | 37 ms | 134 ms | 64 ms | 66 ms |
| FNV hash over 1 MiB, 200 rounds | 714 ms | 192 ms | 276 ms | 193 ms | 193 ms |
| Matrix multiplication | 124 ms | 19 ms | 35 ms | 12 ms | 16 ms |
| The compiler compiling itself | 2,715 ms | 396 ms | | | |

Fibonacci is faster than the C program because the compiler expands the function into itself five deep.

The second table shows [vector code](#loops-that-handle-16-bytes-per-step) in the three loops that have it. It has the best of 15 runs on the same Mac. Each program repeats its loop 400 times over 1 MiB, or 25,600 times over 16 KiB. The time includes the start of the program, about 2 ms:

| Loop | Data | One element at a time | Now | `cc -O2` | `cc -O2`, no vectors |
| --- | --- | --- | --- | --- | --- |
| Fill, `u8` | 1 MiB | 95.1 ms | 5.3 ms | 4.8 ms | 4.7 ms |
| Copy, `u8` | 1 MiB | 191.4 ms | 8.5 ms | 6.7 ms | 6.9 ms |
| Compare, `u8` | 1 MiB | 200.3 ms | 9.2 ms | 10.2 ms | 97.9 ms |
| Fill, `u8` | 16 KiB | 95.3 ms | 5.1 ms | 4.9 ms | 4.9 ms |
| Copy, `u8` | 16 KiB | 142.0 ms | 5.6 ms | 5.5 ms | 5.3 ms |
| Compare, `u8` | 16 KiB | 190.8 ms | 9.3 ms | 9.8 ms | 93.7 ms |

The C compiler calls `memset` and `memcpy` for a fill and a copy.

What differs from Linux/amd64, here and in programs for Linux/arm64:

| | Linux/amd64 | arm64 |
|---|---|---|
| Registers for a local that is live across a call | 5, or 4 with `par` or channels | 10 (x19 to x28), or 9 with `par` or channels, where x19 holds the worker |
| More registers for a local with no call in its scope | 3 | 6 (x8 to x13) |
| Scalar parameters in registers | 4 | 8 (x8 to x15) |
| Slots below the stack pointer, for a function that calls nothing and needs at most 128 bytes | yes | macOS only, where Apple's rules allow it. Linux promises nothing about that memory on arm64 |

On arm64, registers that no local wants can also hold the address of a package variable or a large constant that a loop uses.

## Fetch a module

`kuda get` puts a module into the module cache, where `check`, `build` and `run` find it. On Linux it fetches a public module on GitHub with `git` if `git` is installed. Without `git` it uses its own HTTPS client, so a machine with only the `kuda` binary can build a project with dependencies.

```sh
./bin/kuda get github.com/odvcencio/deltadb@v0.5.0
./bin/kuda get
```

The second form fetches each module in the section `[dependencies]` of the `kuda.toml` in this folder. If a module is in the cache already, `kuda get` prints `cached:` and uses no network.

| Module | How it comes |
| --- | --- |
| `github.com/<owner>/<repo>`, public, on Linux, with `git` on the `PATH` | with `git clone` |
| the same module without `git` on the `PATH`, or with `--https` | as an archive from `codeload.github.com`, with [`std.https`](#fetch-a-file-over-https) |
| any module with `--archive <file.tar.gz>` | from an archive on the disk, without a network |
| a private module, `--repo <url>`, another host, `--git`, a commit or a pseudo-version, or any module on macOS | with `git`, so `git` must be on the `PATH` |

The line that `kuda get` prints ends with the way that a module came from the network: `(with git)` or `(over HTTPS with the built-in client)`.

To find `git`, `kuda get` looks for a file that you can start with that name in each folder of `PATH`. An empty part of `PATH`, which stands for the current folder, does not count. `--https` uses the built-in client even if `git` is there. It takes only a public module `github.com/<owner>/<repo>` with a tag or a branch, on Linux, and ends with status 2 for any other module.

The version is a tag. If there is no such tag, `kuda get` takes the branch of that name. If both exist, `git clone` takes the branch, and the built-in client takes the tag.

`kuda get` never changes from one way to the other after an error. If `git` fails, the server cannot be reached or its certificate is not valid, it prints the reason and stops with status 1. The built-in client does not work in these cases, so install `git` for them:

- The machine has no file `/etc/ssl/certs/ca-certificates.crt`.
- The network needs a proxy, or has only IPv6. `std.https` supports neither.
- The version has a character that cannot stand in an address, such as `%`.

**Nobody outside this project has reviewed the built-in TLS client.** `git` uses the one of your system, and that is why `kuda get` prefers `git`. `kuda get` compares a module with no known digest, so in both cases the connection is what protects you from a changed module.

After a module that came as an archive, `kuda get` prints the SHA-256 of the archive and the commit that the archive names. Nothing checks that commit.

```text
fetched: github.com/odvcencio/deltadb@v0.5.0 -> cache/github.com/odvcencio/deltadb@v0.5.0 (over HTTPS with the built-in client)
  sha256 ba5537225552af529d80b86346e3490220afea5eb17738f1c3b4fa1f09b748dd
  commit 3a44dc627da512edb6b7e193cdfc9691fb6ac8b1
```

The archive has the same files, bytes and modes as a clone without its `.git` folder. There is one exception: GitHub applies the attributes `export-ignore` and `export-subst` of a `.gitattributes` file, which leave files out or change them. Use `git` for a module that has them. Submodules are missing in both cases.

### What an archive may contain

`kuda get` treats the archive as hostile. It unpacks it into a temporary folder beside the final one and renames that folder at the end. After an error it prints the reason, removes the temporary folder and stops with status 1.

| Part | Rule |
|---|---|
| Entry | A file, a folder or a symbolic link. A hard link, a device or a FIFO is refused |
| Path | All paths start with one folder, which is left out. A path is refused if it is absolute, occurs twice, or has a part that is empty, `.`, `..` or `.git` |
| Backslash in a path or in the target of a link | Refused. It is a byte of a name on Linux and macOS and parts two names on Windows, so the same archive would give two trees |
| Target of a symbolic link | Must stay in the module. Its `..` parts must come first, so `../a/b` is accepted and `a/../b` is refused. The links are made after all files, so no file can land behind one |
| Mode | 755 for a folder and for a file that its owner may start, else 644. The umask takes bits away, as with `git`. Owners and times are ignored |

| Limit | Value |
| --- | --- |
| Compressed archive | 256 MiB |
| Unpacked archive | 1 GiB |
| Unpacked size, compared with the compressed one | 100 times, after the first 16 MiB |
| Entries | 100,000 |
| Bytes in a path | 4,096, together with the folder of the cache |
| Folders in each other | 128 |
| Symbolic links | 4,096, with 1 MiB for their paths and targets |

DEFLATE can turn 1 byte into 1,032, and source code gives 3 to 10. An archive that gives more than 100 is made to fill the disk, so `kuda get` stops soon after 16 MiB.

This suite tests the unpacking without a network:

```sh
./bin/kuda run scripts/test_kudac_archive.kd -- ./bin/kuda
```

It also tests which way `kuda get` takes, with a made-up program `git`.

## Resolve dependencies offline

A build never uses the network. It reads modules from the cache, which [`kuda get`](#fetch-a-module) fills, or from a folder that you name.

To use the DeltaDB client, declare the module in `kuda.toml`:

```toml
[dependencies]
deltadb = "github.com/odvcencio/deltadb@v0.5.0"
```

Then write `import deltadb.client` and call `client.Port(b"localhost:5432")`.

The compiler looks for a module in this order:

| Order | Place | Example |
|---|---|---|
| 1 | The environment variable `KUDA_REPLACE` | `KUDA_REPLACE=deltadb=../deltadb` |
| 2 | The section `[replace]` of the manifest | `deltadb = "../deltadb"` |
| 3 | A dependency with a path | `deltadb = { path = "../deltadb" }` |
| 4 | The requested version in the module cache | `deltadb = "github.com/odvcencio/deltadb@v0.5.0"` |

The first two take an alias or a full module path. Relative paths start at the folder of the manifest that imports the module. Use the first or the second one while you change both projects.

`KUDA_MOD_CACHE` sets the cache. The default is `$XDG_CACHE_HOME/kuda/mod` or `$HOME/.cache/kuda/mod`. The compiler looks for `private/<module>@<version>` before `<module>@<version>`.

The names of dependency and package must match. The compiler rejects conflicting versions of one module and does not choose between them.

| Code | Meaning |
|---|---|
| `KD5001` | Packages import each other in a circle |
| `KD5002` | There is no bundled library with this name |
| `KD5003` | The import is missing, relative, or names a module that the manifest does not declare |
| `KD5004` | The import is an `internal` package of another parent folder |
| `KD5005` | The files of a folder name different packages. The message lists each package with one of its files, and `check --json` has them under `packages` |
| `KD5011` | A file imports two packages whose names end in the same word |
| `KD5014` | The version is not in the cache, or the manifest in the cache has another name or version |

`check`, `verify` and `build` report these codes. `kuda pkg` checks the manifests, the capabilities and the lockfile, and does not read the imports of the sources.

## Check a manifest

`kuda pkg` checks a `kuda.toml`, its dependencies and the capabilities of its sources:

```text
$ ./bin/kuda pkg app
package=app deps=1 members=0 targets=0
```

It reads the `.kd` files under `src` if that folder exists, otherwise those of the project folder. It skips hidden folders, nested projects and test files.

If the manifest has a list of allowed capabilities, a source that declares another one is an error. An empty list denies every capability:

```toml
[capabilities]
allow = ["/fs:ro", "/io/stdout:wo"]
```

```text
$ ./bin/kuda pkg app
app/main.kd at byte 26: KD4202 /proc:exec is outside the root capability allowlist
```

`/proc:exec` permits a program to start others. `/proc:rw` does not grant that.

- `kuda build` checks the same list for the sources that the program uses, including local imports, before it writes the program.
- `kuda check` and `kuda verify` of a folder check the manifest before the sources. For a file with `func main`, they check the capabilities as in a build.
- `kuda check --json path/to/kuda.toml` prints the result for a tool to read.

If there is a `kuda.lock`, the compiler compares the digests of the manifest and the sources with it. [`kuda lock`](#write-and-check-a-lockfile) writes this file.

| Code | Meaning |
|---|---|
| `KD5010` | A source is not in the lockfile, or it changed |
| `KD4305` | Broader capabilities, or lost contracts |
| `KD4306` | Unsafe capabilities that nobody approved |

The compiler does not enforce every policy that a workspace can declare.

### Write and check a lockfile

`kuda lock` writes `kuda.lock` beside the manifest. The file has the version, the digests and the capabilities of your package and of each dependency, also of a dependency with a path. For each package it lists the SHA-256 digests of the files:

- `[package.sources]` has each `.kd` and `.kdm` file, without the tests. A path starts at `src/` if the package has that folder, and otherwise at the folder of the package.
- `[package.tests]` has each `*_test.kd` file, also one outside `src/`. A path starts at the folder of the package. A package without such a file has no such table.

Both leave out a folder with a `kuda.toml` of its own and the folders `.git`, `.kuda`, `.k8d`, `.cache`, `.eusocia` and `dist`.

```text
$ ./bin/kuda lock app
kuda lock: wrote app/kuda.lock (2 package(s))
$ ./bin/kuda lock --verify app
kuda lock: ok (2 package(s) verified)
```

The same files give the same lock. After a source of the dependency changed, the checks fail:

```text
$ ./bin/kuda lock --verify app
kuda lock: KD5010 [app] kuda.lock drift at line 22
```

| Command | What it does |
|---|---|
| `kuda lock` | Writes the file |
| `kuda lock --verify` | Compares the file with the sources and the tests and writes nothing |
| `kuda audit` | The same comparison. It also reports a dependency that needs more than the manifest allows (`KD4202`, `KD4305`, `KD4306`), and a version that is neither a version tag nor a commit, because its content can change (`KD5015`) |
| `check`, `build` | Refuse a package whose sources do not match an existing file |

`--json` works with `lock` and `audit`. All of them end with status 1 when something does not match, except `build`, which ends with status 2.

`kuda lock` writes version 1 of the format. The compiler also reads version 2, which records capabilities, the four budgets of the package, the exported `@no_panic` functions and the exported `@shareable` types.

### Build a test program in a project with a lockfile

A `*_test.kd` file can be a program of its own, with `pkg main` and a `main`:

```sh
./bin/kuda lock
./bin/kuda build -o ./e2e tests/e2e_test.kd
```

- `build`, `run` and `check` compare the file that you name with `[package.tests]`. They stop with `KD5010` if it changed or is not in the table. Run `kuda lock` again after a change that you want.
- A changed test that you do not name stops no build. `kuda lock --verify` and `kuda audit` report it.
- `uses` in the lock leaves out the capabilities of the tests. The program itself can use only what `[capabilities]` in `kuda.toml` allows (`KD4202`).

A native `check` of one file without a `main` and a single-file build with `--target=wasm32` or `--target=gopkg` skip the lock. Browser builds check the lock for a directory or a file that imports local Kuda packages.

A lock without `[package.tests]`, for example one from v0.20.0, stays valid, but a build that names a `*_test.kd` file stops with `KD5010` until you run `kuda lock`. The other way round does not work: if the lock has the table, `build`, `run`, `check` and `test` of v0.20.0 stop with `KD5010`.

A lock has at most 8,192 files in the tables of all packages together, and at most 1 MiB. `kuda lock` leaves out a test with `"`, `\`, `=` or a control character in its path, so a build that names that file stops with `KD5010`.

## Build DeltaDB

DeltaDB is a database server written in Kuda. Point `db` at a checkout of it. The server keeps its test data in the empty folder that the last line creates:

```sh
db=../deltadb
./bin/kuda build -o ./deltadbd "$db/cmd/deltadbd"
./deltadbd --self-check --data "$(mktemp -d)"
```

The last line prints `DELTADB_SELF_CHECK_OK`. The build needs no C toolchain, assembler, linker, shared library or cache: the compiler reads the Kuda files, resolves the imports and writes the program directly.

The checkout also has rules for [`kuda verify`](#verify-declarations). Run these commands in its folder:

| Command | What it checks |
|---|---|
| `kuda verify --json storage/raft_safety.kd` | The rules for votes and for recovery |
| `kuda verify storage/values.kd` | The selection of SQL values and the bounds of a frame |
| `kuda verify tests/deltadb_verify.kd` | The exact bytes after a power cut, also both files that can remain if the power fails between a rename and the sync of the folder |
| `kuda verify --protocol tests/server.protocol cmd/deltadbd` | The order of the steps of a request, and with `liveness strong` that each task comes back to state 0. See [Check handler protocols](#check-handler-protocols) |

## Verify the bootstrap in isolation

The verifier rebuilds the compiler four times. The installed compiler makes stage 1, which makes stage 2. These can differ when the installed compiler generates different code. Stage 2 must reproduce its own bytes in stage 3. Stage 3 repeats the build without `--bundle`, reading the standalone source with its embedded grammar and libraries. Stage 4 must match stage 3. This last comparison checks the embedded bundle before packaging.

The verifier needs the usual Linux command-line tools, `readelf`, and Bubblewrap (`bwrap`) with unprivileged namespaces. Choose a new output folder.

```sh
./bin/kuda build -o ./verify scripts/selfhost_native.kd
./verify ./bin/kuda ./proof
```

It ends with `standalone compiler checks passed`. Each rebuild runs with an empty environment and no network, and sees only one compiler and read-only source files. The verifier also changes the version of the compiler in a test input to see that the result changes, runs a test with files written at the same time, and checks error messages.

To include DeltaDB, give the folder of its checkout as the last argument. The verifier then also builds the server with two of the compilers and compares the results. Its live protocol tests need Python:

```sh
./verify ./bin/kuda ./proof-db "$db"
python3 "$db/tests/e2e_live_test.py" --binary ./proof-db/serverB/program
```

## Package a verified compiler

The packager makes the release archive. Run it in a clean checkout on Linux/amd64, with `kuda` on your `PATH`. The output folder must be new:

```sh
kuda build -o "$TMPDIR/package-native" scripts/package_selfhost_native.kd
"$TMPDIR/package-native" "$(command -v kuda)" ./dist/standalone
```

It does these steps, and stops at the first one that fails:

1. It runs the [verifier](#verify-the-bootstrap-in-isolation). Its first three builds use the grammar and the runtime sources of the checkout, the fourth uses the copy inside the rebuilt compiler. Builds two to four must be the same, byte for byte.
2. It copies the sources, this manual, the Git revision and the compiler into a folder.
3. It rebuilds the compiler from that folder and compares the bytes.
4. It runs the test suites from that folder with `scripts/run_suites.kd`, several at the same time. Their output is in the folder `suites` of the output folder.
5. It writes the archive and its SHA-256.

With `qemu-aarch64` on the `PATH`, the tests also run arm64 programs. Without it, they only check the headers of the arm64 files.

`--both` after the output folder also makes the archive with the compiler for Linux/arm64, and needs `qemu-aarch64`. The arm64 compiler must reproduce itself and the amd64 compiler. The task `release` of `build.kd` uses `--both`. `--all-platforms` additionally packages the cross-compiled `darwin/arm64` and `windows/amd64` compiler archives without executing them on Linux, and runs `linux/arm64` tests when `qemu-aarch64` is available.

## Scope and trust

The compiler runs on Linux/amd64 and Linux/arm64. You can also build it for [macOS on Apple Silicon](#build-for-macos-on-apple-silicon) and for [Windows](#run-the-compiler-on-windows). There is no release archive for these two.

**Where the compiler comes from.** The first compiler of this kind was built with the Go-based compiler. To rebuild the compiler from the sources in the archive, you need only the compiler in the archive. If the rebuild gives the same bytes, the build is reproducible. That does not show that the compiler you started with is honest, so check where your copy came from before you trust it.

**Compile only programs that you trust.** What the compiler checks and what it does not check:

| It checks | It does not check |
|---|---|
| That `main` declares the capabilities for each operation that the program reaches | That a file or a connection is closed, on every path or at all |
| Bounds of arrays and slices, division by zero | Aliases of references, and data races, beyond the cases in [What the checker covers](#what-the-checker-covers) |
| Limits on threads, stack and disk writes that you declare with `@budget` | The whole program with a formal proof. [`kuda verify`](#verify-declarations) covers the contracts that you write |

[Forms that the native compiler does not support](#forms-that-the-native-compiler-does-not-support) lists the parts of the language that stop a build.

A build of a folder reads its `.kd` files in the order of their names and leaves out `_test.kd` files. To build a test program, name its file.

## Bundled libraries

The compiler contains its libraries, so an import needs no file and no network:

```kuda
pkg main

import std.collections

func main() uses /io/stdout:wo, /io/stderr:wo {
    var slots: [64]collections.MapSlot<str, u64>
    var counts: collections.Map<str, u64>
    counts.Init(slots[..])
    let words: [4]str = ["to", "be", "or", "to"]
    for w in words {
        if !counts.Put(w, (counts.Get(w) ?? 0) + 1) { eprintln("full") }
    }
    println("{} different, to: {}", counts.Len(), counts.Get("to") ?? 0)
}
```

| Purpose | Modules |
|---|---|
| Text and data in memory | `std.text`, `std.collections`, `std.sort`, `std.core` |
| Formats | `std.base64`, `std.cbor`, `std.csv`, `std.decimal`, `std.hex`, `std.json`, `std.time`, `std.toml`, `std.uuid`, `std.wire`, `std.xml`, [`std.mdpp`](#markdown-pages) |
| Files and archives | `std.env`, `std.flate`, `std.fs`, `std.path`, `std.tar` |
| Network | `std.http`, `std.https`, `std.url`, `std.tls`, `std.x509`, `std.mesh`, `std.plan9`, `std.web` |
| Cryptography | `std.crypto`, `std.aead`, `std.bigmod`, `std.ec`, `std.factotum`, `std.mldsa`, `std.pqc`, `std.rsa`, `std.sha512`, `std.x25519` |
| Mathematics | `std.math`, `std.math3d`, `std.sci`, `std.space` |
| Tasks | `std.task` |
| Graphics, sound and text | `std.keyframes`, `std.media`, `std.scene`, `std.scene3d`, `std.selena`, `std.textlayout` |

`kuda doc` prints the declarations of a library with their comments, for example `./bin/kuda doc stdlib/json.kd`. `stdlib/README.md` in a checkout describes the libraries.

- `import std.wire` and `import "std/wire"` mean the same.
- A project can have a package `wire` of its own. One file cannot import both (`KD5011`).
- Some functions use forms that this compiler [does not support](#forms-that-the-native-compiler-does-not-support). A program that calls one stops with `KD2415`.

To try them:

```sh
./bin/kuda build -o ./libraries kudac/standalone/testdata/libraries.kd
./libraries
```

### Notes on single libraries

**`std.base64`** encodes and decodes Base64 (RFC 4648) and takes no memory of its own. `EncodedLen(n)` and `DecodedMaxLen(n)` give the size of the buffer that you need.

| Function | Text |
|---|---|
| `Encode`, `Decode` | The usual alphabet with `+` and `/`, with `=` at the end |
| `EncodeURL`, `EncodeURLRaw` | The alphabet for addresses with `-` and `_`. The first one writes `=` at the end and the second one does not |
| `DecodeURL` | The alphabet for addresses, with or without `=` |

`Decode` needs a length that is a multiple of 4. Both decoders refuse a `=` in the wrong place and bits at the end that are not zero. The errors are `Base64Err.BadLength`, `Base64Err.BadByte(i)` with the position of the byte, and `Base64Err.Short` for a buffer that is too small.

**`std.hex`** writes bytes as hexadecimal text and reads them back. It takes no memory of its own. `EncodedLen(n)` is `n * 2` and `DecodedLen(n)` is `n / 2`. `Encode` writes `a` to `f` and `EncodeUpper` writes `A` to `F`. `Decode` accepts both. `IsValid` tells whether a text has an even length and only hexadecimal digits. The errors are `HexErr.OddLength`, `HexErr.InvalidByte` and `HexErr.BufferTooSmall`.

**`std.uuid`** makes, writes and reads random UUIDs, which are identifiers of 16 bytes (RFC 4122, version 4). It takes no memory of its own. `V4()` makes one from random bytes of the system and needs `/rand:ro`. `Format` writes the 36 characters in small letters, and `Parse` reads 36 characters in small or capital letters. `IsValid` tells whether `Parse` accepts a text, and `Equal` compares two values. The errors are `UuidErr.InvalidLength`, `UuidErr.InvalidHex`, `UuidErr.InvalidDash` and `UuidErr.BufferTooSmall`.

**`std.collections`** has maps, sets, vectors, rings, heaps and lists over memory that the caller provides. A key is an integer, a `str` or an enum with an `impl` of `collections.TableKey`. A struct cannot be a key, because the map compares keys with `==`. Another type stops the build at the first call of a map function:

```text
app.kd:11 near '(': KD2802 type bool does not satisfy trait bound TableKey (in stdlib/collections.kd:257)
```

**`std.crypto`** compares two secrets with `ConstantTimeEq(a, b)`, which looks at every byte and carries [`@constant_time`](#check-code-that-handles-secrets). `ConstTimeEq` is the same function. `HmacSha256Hex(key, msg, out)` writes an HMAC-SHA256 (RFC 2104) as 64 lower-case hexadecimal digits, and fails with `ENOSPC` (28) if `out` is shorter. `HmacSha256` and `HmacSha256Into` give the 32 bytes.

**`std.env`** reads environment variables and takes no memory of its own. `Get`, `GetOr`, `Has`, `Bool`, `Int` and `Uint` read a variable by its name and need `/env:ro`. `ParseBool`, `ParseInt` and `ParseUint` do the same with a text that you give and need no capability. They ignore blanks at both ends. True is `1`, `true`, `yes` or `on`, and false is `0`, `false`, `no` or `off`, in small or capital letters. A number is decimal and has at most 64 bits. For any other text you get the `fallback` that you pass.

**`std.flate` and `std.tar`** unpack and do not pack. `std.flate` reads gzip files and DEFLATE data, and checks the CRC-32 and the length of a gzip file. `std.tar` reads ustar, pax and GNU long names. Both work on pieces and take no memory of their own, so a program can unpack a file of any size while it arrives. This function unpacks a small file that is in memory:

```kuda
import std.flate

// About 120 KB, so it is a package variable.
var z: flate.Reader

func Gunzip(data: []u8, out: []mut u8) -> usize ! flate.FlateErr {
    flate.StartGzip(&mut z)
    return flate.Unpack(&mut z, data, out)?
}
```

The comments at the top of `stdlib/flate.kd` and `stdlib/tar.kd` have the loops for pieces. `std.tar` refuses paths and links that leave the archive. It cannot know what is on the disk, so make the links after all files, and create each file as a new one.

**`std.fs`** adds functions for whole trees to the built-in `fs`:

| Function | Effect |
|---|---|
| `DirStart`, `DirNext` | Go through the entries that `fs.list` returned, without `.` and `..` |
| `CopyFile`, `CopyExecutable`, `CopyFilePreserveMode` | Copy one file. The second gives the copy mode 755; the third copies `fs.mode(src) & 0o7777` |
| `IsDir`, `IsRegular`, `IsExecutable` | Tell whether a path is a folder, a file, or a file that can be started. After an error the answer is `false` |
| `FileSize(path)` | The size of a file in bytes |
| `EnsureDir(path)` | Makes a folder with its parents if it is not there. It fails with `EEXIST` (17) if the path is something else than a folder |
| `RemoveIfExists(path)` | Deletes a file. A file that does not exist is no error |
| `CopyTree` | Copies a folder of up to 16 levels and keeps symbolic links. It fails with `ENOSPC` if one folder has more than 16 KiB of entries |
| `RemoveAll` | Deletes a folder and what is in it |
| `Sha256File` | Digest of a file |
| `ReadFileAll(path, dst)` | Reads a whole file. It fails with `ENOSPC` (28) if `dst` is smaller than the file |
| `ReadTrimmed(path, dst)` | As `ReadFileAll`, and returns the text without blanks, tabs and line ends at both ends |
| `AppendFile(path, data)` | Writes `data` at the end of a file, and makes the file if it does not exist |
| `WriteFileAtomic(path, data)` | Writes a file `<path>.tmp.` with 16 random hexadecimal digits, flushes it with `fs.fsync` and renames it to `path`. A reader sees the old content or the new one. After an error it deletes the new file. The result has mode 600 |
| `TempDir(prefix, dst)` | Makes the folder `/tmp/<prefix>` with 16 random hexadecimal digits at the end, and returns its path in `dst`. It refuses a prefix with `/` or `..` |

`WriteFileAtomic` and `TempDir` need `/rand:ro` for the random part of the name.

The import takes the name `fs`. If you also call the built-in functions, write `import std.fs as stdfs`.

**`std.http`** has functions for large files and requests:

| Function | Effect |
|---|---|
| `SendFileStream(fd, status, mime, extraHeaders, filePath)` | Sends a file of any size in parts of 8 KiB. It never holds the whole file in memory. It gives up when the other side takes nothing for 500 ms, and then returns `false` |
| `ReceiveLimit(fd, buf, timeoutMs, maxBytes)` | Reads one request of at most `maxBytes` or `buf.len` bytes, whichever is smaller. The limit counts the headers and the marks between chunks. The request line and the headers together also have a limit of 16 KiB |
| `ReceiveUntil(fd, buf, http.After(ms))` | Reads one request of at most 16 KiB, with one time limit for all of it. In the other functions, each read has its own time limit |
| `BeginFile`, `PumpFile`, `FileDone` | Send a file in parts, so that the program can do other work in between. They also answer a request for one range of bytes. See [Send a file over HTTP](../../docs/PACKAGES_AND_STDLIB.md#send-a-file-over-http) |
| `RequestHeader(wire, hdrEnd, name)` | The value of a header of a request as `?[]u8`, without blanks at both ends. Upper and lower case of the name do not matter. `hdrEnd` is the place in `wire` where the headers end |
| `ResponseHeader(wire, hdrEnd, name)` | The same for an answer |
| `Do(addr, method, path, extraHeaders, reqBody, respBuf, timeoutMs)` | Sends a request without encryption and reads the whole answer into `respBuf`. The result is `ClientResp ! (ReceiveErr \| Errno)` |
| `DoToFile(addr, method, path, extraHeaders, reqBody, outPath, hdrBuf, timeoutMs)` | The same, but the body of the answer goes to the file `outPath` in parts of 32 KiB, and only the headers go into `hdrBuf` |
| `BearerToken(wire, hdrEnd)` | The token of the header `Authorization: Bearer ...` as `?[]u8` |
| `QueryString(target)` | The part of an address after `?` and before `#`, or `b""` |
| `StatusText(code)` | The usual text for a status, such as `Not Found` for 404, or `Status` for a code that it does not know |
| `WriteJSON(fd, status, body)`, `WriteText(fd, status, body)` | Write a whole answer with `Content-Type`, `Content-Length` and `Connection: close` |
| `WriteNoContent(fd)` | Writes the answer 204, which has no body, with `Connection: close` |

**`std.pqc`** has key exchange that is meant to resist quantum computers, and the hash functions that it needs:

| Part | Functions |
|---|---|
| ML-KEM-768 (FIPS 203) | `MlKem768KeyGen`, `MlKem768Encaps`, `MlKem768Decaps` |
| X25519MLKEM768, both methods together | `X25519MlKem768KeyGen`, `X25519MlKem768Encaps`, `X25519MlKem768Decaps` |
| Hash functions (FIPS 202) | SHA3-256, SHA3-512, SHAKE128, SHAKE256 |

The functions return `false` for a wrong length or a key that is not valid. Those that make a key or a ciphertext take random bytes from the system and declare `/rand:ro`. A program that calls them needs `/rand:ro` in the row of `main`; without it the build stops with `KD4201`. The constants `MLKEM768_PK_BYTES`, `MLKEM768_SK_BYTES`, `MLKEM768_CT_BYTES` and `MLKEM768_SS_BYTES` give the sizes of the buffers.

The inner functions that work on secrets carry [`@constant_time`](#check-code-that-handles-secrets), so `check` and `build` refuse a known cause of a timing leak in their machine code. The functions in the table do not carry it, because they check the lengths and the public key first. No command measures that the code takes the same time for each secret. **Do not rely on it for secret keys.**

**`std.mldsa`** makes and checks signatures with ML-DSA-65 (FIPS 204), which are meant to resist quantum computers:

```kuda
pkg main

import std.mldsa

var pk: [mldsa.MLDSA65_PK_BYTES]u8

var sk: [mldsa.MLDSA65_SK_BYTES]u8

var sig: [mldsa.MLDSA65_SIG_BYTES]u8

func main() -> i32 uses /rand:ro, /io/stdout:wo {
    if !mldsa.MlDsa65KeyGen(pk, sk) || !mldsa.MlDsa65Sign(sk, b"a message", b"my app", sig) {
        return 1
    }
    println("{}", mldsa.MlDsa65Verify(pk, b"a message", b"my app", sig))
    println("{}", mldsa.MlDsa65Verify(pk, b"another one", b"my app", sig))
    return 0
}
```

It prints `true` and `false`. The third argument is a context of up to 255 bytes, and the check needs the same one. The functions return `false` for a buffer of the wrong length. What the last paragraph says about secret keys holds here too.

**`std.factotum`** keeps secret keys in one place, so the rest of a program can use a key and never hold it. A `Vault` has room for 32 keys of at most 256 bytes. It signs with HMAC-SHA256 and seals with ChaCha20-Poly1305, and its list shows the name, the kind and the SHA-256 of each key, not the key:

```kuda
pkg main

import std.factotum

func main() -> !i32 uses /io/stdout:wo {
    var v: factotum.Vault
    factotum.VaultInit(&mut v)
    factotum.VaultPut(&mut v, "webhook", "prod", factotum.KEY_HMAC, b"a secret of the service")?
    var sig: [64]u8
    let n = factotum.VaultSignHMAC(&v, "webhook", b"order 42", sig)?
    println("{} hex digits", n)
    println("{}", factotum.VaultVerifyHMAC(&v, "webhook", b"order 42", sig[..])?)
    println("{}", factotum.VaultVerifyHMAC(&v, "webhook", b"order 43", sig[..])?)
    var list: [512]u8
    let m = factotum.VaultListKeysJSON(&v, list)?
    println("{}", list[0..m].as_str())
    return 0
}
```

It prints:

```text
64 hex digits
true
false
[{"name":"webhook","namespace":"prod","kind":"hmac","key_sha256":"998ad57e9a8e90c6aacf3c086e3c7acfb0e38d85223e6172549595ff89257556"}]
```

One program can keep the vault for others. `HandleFrame` and `ServeConn` serve it as files of the 9P2000.L protocol, and `ClientDialUnix` connects to it through a Unix socket. A client needs only `/factotum:ctl` and `/clock:ro`: no files, no network and no environment. The module rests on four runtime calls, `factotum.dial_unix`, `factotum.read`, `factotum.write` and `factotum.close`, which need `/factotum:rw`. The message for `factotum.dial_unix` asks for `ctl`, and the compiler also accepts `rw`. `scripts/test_std_factotum.kd` runs a server and a sealed client on Linux for amd64. A call builds for Linux on arm64, macOS and Windows too; no test runs one there.

**`std.space`** gives positions, directions, transforms and colors a type that names their space, so a call that mixes two spaces does not build.

**`std.url`** takes an address apart. `url.Parse(text)` accepts `http`, `https` and `unix` addresses and returns a `URL` with `scheme`, `host`, `port`, `path`, `query` and `fragment`, which are parts of the text that you gave. If the address names no port, `has_port` is `false` and `port` is 80 or 443. An IPv6 address needs brackets, as in `http://[::1]:8080/`. An address with a user name or a password is refused.

`QueryParam(query, key)` returns the first value of a key as it stands there. `PercentEncode` and `PercentDecode` (RFC 3986) convert the bytes of a part. The errors are of the type `UrlErr`.

**Typed errors.** The input functions in `std.cbor`, `std.csv`, `std.decimal`, `std.http`, `std.json`, `std.path`, `std.text`, `std.time`, `std.toml`, `std.wire` and `std.xml` report [typed errors](#typed-errors). Older names with an optional, `0` or `-1` also work and are marked `@deprecated`, so `check <folder>` names the replacement for each call.

### Test the libraries

```sh
./bin/kuda run scripts/test_kudac_stdlib.kd -- ./bin/kuda
./bin/kuda run scripts/test_kudac_collections.kd -- ./bin/kuda
./bin/kuda run scripts/test_kudac_space.kd -- ./bin/kuda
```

The first suite covers the typed functions of the eleven modules above. The second one runs a program for each type of `std.collections` and compares the output with stored results.

`kuda test stdlib/json.kd` runs the test blocks of one library. It refuses the source files of `std.text`, `std.crypto`, `std.sort` and `std.sci` with `cannot extend bundled package`, because every build loads these four. The first suite runs a copy of `stdlib/text.kd` under another package name.

## Fetch a file over HTTPS

`std.https` fetches one file with TLS 1.3 and checks the certificate of the server. It is written in Kuda and starts no other program. If a sandbox denies a UDP bind, DNS uses TCP to the same resolver. The resolver must accept TCP on its DNS port.

**Nobody outside this project has reviewed this code.** It passes the published test vectors and the cases below, but that is not an audit. Do not use it where a mistake in TLS would do serious harm.

This program prints the size of a page:

```kuda
pkg main

import std.https

// About 80 KB, so it is a package variable.
var client: https.Client

var data: [65536]u8

func main() -> i32 uses /net:rw, /fs:ro, /clock:ro, /rand:ro, /io/stdout:wo, /io/stderr:wo {
    let opened = https.Get(&mut client, b"https://example.com/")
    if opened.err != 0 {
        eprintln("{}", https.Reason(opened))
        return 1
    }
    var size: usize = 0
    while true {
        let n = https.Read(&mut client, data[..])
        if n.err != 0 {
            eprintln("{}", https.Reason(n))
            return 1
        }
        if n.val == 0 {
            break
        }
        size += n.val
    }
    https.Close(&mut client)
    println("{} bytes", size)
    return 0
}
```

`Read` returns 0 only after the whole body. If the connection breaks off, it returns an error, so throw away what you have. The program needs `/fs:ro` for the trust store and the name servers, `/rand:ro` for the random bytes of the handshake, and `/clock:ro` for the dates in the certificates.

`Get` fails for any status except 200. These functions do more:

| Function | Effect |
|---|---|
| `https.Do(&mut client, method, url, headers, body)` | Sends another method, headers and a body, and returns the status of the answer, whatever it is. It refuses a header line that is not valid |
| `https.ResponseHeader(&client, name)` | A header of the answer, or an empty text. Upper and lower case do not matter. Call it before the first `Read`, because the body can overwrite the buffer that holds the headers |
| `https.GetFrom`, `https.DoFrom` | The same as `Get` and `Do` with a trust store and a server address that you give |

Two fields of the client describe the last answer. `client.status` is its status, also after an error of `Get`. `client.headEnd` is the position in `client.buf` where its headers end, or 0 when they are no longer there.

`Get` and `Do` follow one redirect (status 301, 302, 303, 307 or 308) to an `https` address. `Do` and `DoFrom` send the same method and body again, also to another host. After a 303 they send `GET` without a body.

If the redirect goes to another host or to another port, only these header fields go along: `Accept`, `Accept-Language`, `Content-Type`, `Content-Language`, `Content-Encoding` and `User-Agent`. Every other field, such as `Authorization`, `Cookie` or `X-Api-Key`, goes to the host and port of the first request only. To send another field to a second host, send the request to that host's URL. A redirect on the same host and port carries every field.

### What the client checks

It refuses the connection with an error unless all of this holds:

- Each certificate has a valid signature of its issuer, and the chain ends at a certificate in `/etc/ssl/certs/ca-certificates.crt`.
- The current time is inside the dates of each certificate on the path.
- The host in the address matches a DNS name in the certificate. `*` stands for exactly one label, and the common name does not count.
- Each issuer is a certificate authority, may sign certificates, and allows the number of authorities below it.
- No certificate on the path has a critical extension that the client does not know.
- The server proves that it has the key of its certificate, and the handshake arrives unchanged.

No flag, environment variable or build option turns a check off. To use a trust store of your own, for example in a test, pass its certificates to `https.GetFrom`. The checks are the same.

### What it supports

| Part | Supported | Everything else |
| --- | --- | --- |
| Version | TLS 1.3 | refused |
| Key exchange | X25519MLKEM768, which joins X25519 and ML-KEM-768 from [`std.pqc`](#notes-on-single-libraries), or X25519 alone. The client offers both and the server chooses | refused |
| Cipher suite | `TLS_CHACHA20_POLY1305_SHA256` | refused |
| Signatures | ECDSA P-256 with SHA-256, ECDSA P-384 with SHA-384, RSA of 2048 to 4096 bits with SHA-256 or SHA-384 | refused |
| HTTP | HTTP/1.1, a body with a length, in chunks or up to the end, one redirect to an `https` address | refused |
| Network | IPv4 | not used |

These parts are missing:

- The client does not ask whether a certificate was revoked (CRL, OCSP).
- It refuses an issuer with name constraints, because it does not check them.
- On macOS and Windows there is no trust store that it can read. `https.Get` returns an error there before it connects.
- It does not use a proxy.
- A server with TLS 1.2 only, or with AES only, cannot be reached.

X25519 and ChaCha20-Poly1305 have no branch and no array index that depends on a secret. `kuda verify` checks that in their source, and `check` and `build` check the functions with [`@constant_time`](#check-code-that-handles-secrets) also in the machine code. The inner functions of `std.pqc` that work on secrets carry `@constant_time` too. So do `SignDeterministic` of `std.ec` and the functions below `PublicKey` for P-256, which work on a private key. The time of `std.bigmod`, of `std.rsa` and of the rest of `std.ec` depends on the input: use them for public keys and for checking signatures only.

### Verify with the TLS suite

[`kuda get`](#fetch-a-module) uses the same client on a machine without `git`, and with `--https`. The suite of the client has the published test vectors, certificate chains that must fail, a server that breaks the rules of TLS 1.3, and `openssl s_server` on 127.0.0.1. It uses no other network.

```sh
./bin/kuda run scripts/test_kudac_tls.kd -- ./bin/kuda
```

### Programs that use the network through a library

A program that calls `net` only through a bundled library, such as `std.https` or `std.http`, gets the scheduler that `net` needs. It need not name `net`, `par`, `chan` or `alt` itself. In a program for Windows, `net` works without the scheduler.

## Generic types and functions

A struct, an enum, a function, an `impl` block and a type alias take at most 16 parameters each, const parameters included. One more stops the build with `KD2415` and a message that names the limit. A parameter does not have to appear in a field. "Phantom type parameters" in `docs/SPEC.md` explains when that is useful.

The compiler takes type arguments from the arguments of the call, or from the type that the result must have. It does not take them inside an expression, so write the type of the variable:

```kuda
struct Box<T> { value: T }

func Wrap<T>(value: T) -> Box<T> { return Box.{ value: value } }

func Sum() -> i64 {
    let a: Box<i64> = Box.{ value: 1 }
    let b = Wrap(2i64)
    return a.value + b.value
}
```

Two instances of a generic type never convert to each other, by value or by reference:

```text
KD2015 type mismatch: expected Pos<View>, found Pos<World>
```

Each instance of a function is compiled on its own. A function used with `Pos<World>` and with `Pos<View>` is in the program twice, even if both copies hold the same instructions. An error that depends on a type argument, such as a field that the type does not have, is reported only if the program uses such an instance.

Put the generic struct before the numbers in a parameter list. On Linux/amd64, a number in front of the argument that settles the type costs one more store and load for each call. A method has no such cost, because its receiver comes first.

### Const parameters

A parameter `const N: usize` stands for a number. Code reads it like a constant. An array length can use it, alone or with `+`, `-`, `*`, `/`, `%` and parentheses.

```kuda
const Rows: usize = 8

struct Grid<T, const N: usize> { cells: [N * 2]T, count: usize }

func (g: &Grid<T, N>) Room() -> usize { return N * 2 }
func Same<const N: usize>(a: &[N]i32, b: &[N]i32) -> bool {
    for i in 0..N { if a[i] != b[i] { return false } }
    return true
}

var small: Grid<u8, 3>
var large: Grid<u8, Rows>
var extra: Grid<u8, {Rows + 1}>
```

The argument is a number, a constant or a const parameter. Each number gives a type of its own, so a `Grid<u8, 3>` cannot go where a `Grid<u8, 4>` is expected (`KD2015`).

`@requires(N >= 1)` before the struct is checked for each type that the program uses.

| Code | Cause |
|---|---|
| `KD2901` | A type in the place of a number, or a number in the place of a type |
| `KD2902` | An array length of 0 or below, a negative constant, or a number that does not fit the type of the parameter |
| `KD2906` | A number that breaks a `@requires` |

`std.collections` has two structs with the name `Ring`: `Ring<T>` and `Ring<T, const N: usize>`. Two structs can share a name if one of them has a const parameter and the other has none. Give their methods different names.

### Methods in an impl block

`impl Rect { ... }` declares the methods of a type together. A function whose first parameter is `self` is a method, and `r.Area()` calls it. A function without `self` belongs to the type, and `Rect.Square(3)` calls it. Inside the block, `Self` is the type.

```kuda
pkg main

struct Rect {
    w: i64,
    h: i64,
}

impl Rect {
    func Square(side: i64) -> Self {
        return Self.{ w: side, h: side }
    }
    func Area(self: &Self) -> i64 {
        return self.w * self.h
    }
}

struct Stack<T, const N: usize> {
    items: [N]T,
    used: usize,
}

impl<T, const N: usize> Stack<T, N> {
    func Empty() -> Self {
        var s: Stack<T, N>
        return s
    }
    func Push(self: &mut Self, item: T) -> bool {
        if self.used == N {
            return false
        }
        self.items[self.used] = item
        self.used += 1
        return true
    }
    func Top(self: &Self) -> ?T {
        if self.used == 0 {
            return none
        }
        return some(self.items[self.used - 1])
    }
}

func main() -> i32 uses /io/stdout:wo {
    println("area {}", Rect.Square(3).Area())
    var s: Stack<str, 1> = Stack.Empty()
    println("{} {} {}", s.Push("one"), s.Push("two"), s.Top() ?? "nothing")
    return 0
}
```

```text
area 9
true false one
```

- A method in a block and `func (r: &Rect) Area() -> i64` are the same thing. A type can have both forms and several blocks. A name that a block declares and the type has already stops the build with `KD2803`.
- `impl<T> Box<T>` gives its functions to each instance of `Box`, and `impl Box<i64>` to that one only. `impl<T: Eq> Box<T>` gives them to the instances whose argument satisfies the bound. A function in a block can have type parameters of its own.
- The arguments of the call, or the type that the call must produce, settle the type parameters of the block: `Box.New(1)`, and `let b: Box<u8> = Box.New(1)`. An expression cannot name them, as `Box<u8>.New(1)` would. Give the type a name with an alias: `type Bytes = Box<u8>`, and then `Bytes.New(1)`.
- An enum can have a block too, also one with data and a generic one: `impl<T> Opt<T>`. Inside, `Self.Some(x)` names a variant in a value and in a pattern. A function without `self` cannot have the name of a variant (`KD2803`).
- The rules of a function hold in a block too, among them `uses`, `@requires`, `@budget(stack = ...)`, `@realtime` and `@deprecated`. The checker proves `@no_panic`, `@deterministic`, `@grad`, `@target` and `@budget(steps = N)` only for a function outside of a block. In a block they stop the build with `KD2415`. Declare such a method with a receiver.
- `@no_panic` before a function outside of a block does not look into the methods that the function calls, in a block or with a receiver.

### Traits and impl blocks

A trait names methods. An `impl` block gives these methods for one type, which can be a struct, an enum, a tuple, a number type, `bool` or `str`. A bound such as `T: Area` accepts the types that have an `impl`, and the function can then call the methods.

```kuda
trait Area { func Area(self: &Self) -> i64 }

struct Rect { w: i64, h: i64 }

impl Area for Rect { func Area(self: &Rect) -> i64 { return self.w * self.h } }
impl Area for i64 { func Area(self: &i64) -> i64 { return *self } }

func Total<T: Area>(items: []T) -> i64 {
    var sum: i64 = 0
    for i in 0..items.len { sum = sum + items[i].Area() }
    return sum
}
```

- A call goes directly to the method of the type. There is no table at run time, and a trait adds no bytes to a value.
- `T: Area + Named` asks for two traits. `trait Shape: Area` asks for an `impl` of `Area` for each type that a `Shape` bound gets.
- A trait or a type from another package works, as in `impl collections.TableKey for Color`.
- If a type has its own method with the same name, a call uses that one.

| Message | Cause |
|---|---|
| `KD2801` | The `impl` block lacks a method of the trait that has no default |
| `KD2802` | A type argument without an `impl`. The text is `type does not implement the required trait` or `type P does not satisfy trait bound Area`, and the place is the first call that needs the `impl` |
| `KD2803` | Two `impl` blocks of one trait for one type, a name that a type has twice, or a call that can mean the method of two traits |
| `KD2805` | A method whose parameters or result differ from the trait |

### Default methods and trait functions without self

A method with a body in a trait is a default. An `impl` that does not give the method gets the default, compiled for its type. A trait function without `self` is called on a type: `Dot.Unit()`, or `T.Unit()` in generic code whose bound has the function.

```kuda
pkg main

trait Shape {
    func Area(self: &Self) -> i64
    func Unit() -> Self
    func Name(self: &Self) -> str {
        return "shape"
    }
    func Describe(self: &Self) uses /io/stdout:wo {
        println("{} of {}, unit {}", self.Name(), self.Area(), Self.Unit().Area())
    }
}

struct Dot {
    x: i64,
}

struct Rect {
    w: i64,
    h: i64,
}

impl Shape for Dot {
    func Area(self: &Dot) -> i64 {
        return 0
    }
    func Unit() -> Dot {
        return Dot.{ x: 5 }
    }
}

impl Shape for Rect {
    func Area(self: &Rect) -> i64 {
        return self.w * self.h
    }
    func Unit() -> Rect {
        return Rect.{ w: 1, h: 1 }
    }
    func Name(self: &Rect) -> str {
        return "rect"
    }
}

func Fresh<T: Shape>() -> T {
    return T.Unit()
}

func main() -> i32 uses /io/stdout:wo {
    let d: Dot = Fresh()
    d.Describe()
    let r = Rect.{ w: 3, h: 4 }
    r.Describe()
    return 0
}
```

```text
shape of 0, unit 0
rect of 12, unit 1
```

A default calls the other methods of its trait, and those of the traits that its trait asks for. It has no fields to read, because each type has its own.

If more than one declaration has the name of a call, the compiler takes the first of these that has one:

1. the type itself, in a block or with a receiver
2. a trait of the package that makes the call, or a bound of the function
3. another trait

Two traits in one of these steps stop the build with `KD2803`.

### The bounds Eq and Ord

`T: Eq` allows `==` and `!=` on values of `T`. `T: Ord` allows `<`, `<=`, `>` and `>=` too. The compiler answers these two bounds, so a type needs no `impl`.

```kuda
pkg main

func Largest<T: Ord>(items: []T, least: T) -> T {
    var best = least
    for v in items {
        if v > best {
            best = v
        }
    }
    return best
}

func main() -> i32 uses /io/stdout:wo {
    let xs: [3]i64 = [4, 11, 7]
    let fs: [2]f64 = [0.5, -1.0]
    println("{} {}", Largest(xs[..], 0), Largest(fs[..], 0.0))
    return 0
}
```

```text
11 0.500000
```

| Type | `Eq` | `Ord` |
|---|---|---|
| Whole numbers, floats and enums without data or type parameters | yes | yes |
| `str` and `[]u8` | yes | yes |
| `bool` | yes | no |
| Other slices whose elements compare, see "Comparisons of slices and text" | yes | no |
| Slices of floats, structs, tuples, enums with data, arrays, optionals and references | no | no |

- `@derive(Eq)` does not give a struct or an enum with data the operator `==`, so such a type does not satisfy `Eq`.
- A type that does not satisfy the bound stops the build with `KD2802` at the first call that needs it.
- A package that declares a trait of its own with the name `Eq` or `Ord` uses its own. An `impl Eq for Rect` for the bound of the language gets `KD2415`.
- Floats compare as in other code: NaN equals nothing, itself included.

`std.collections` has `Contains(items, want)` for a type with `Eq` and `Max(items)` for a type with `Ord`.

### Type aliases

`type Table = collections.Map<str, u32>` gives a type a second name. Both names mean the same type. An alias that leads back to itself stops the build with `KD2504`.

An alias can have type parameters and const parameters, up to 16:

```kuda
import std.collections

type Row<T> = []T
type Table<V> = collections.Map<str, V>
type Block<const N: usize> = [N]u8
type Pair<T> = (T, T)

func Sum(xs: Row<i64>) -> i64 {
    var sum: i64 = 0
    for x in xs { sum += x }
    return sum
}
```

`Table<u32>` and `collections.Map<str, u32>` are the same type, also in a message. `std.collections` uses `type SetSlot<T> = MapSlot<T, u8>` for the memory of a set. With `type Maybe<T> = Opt<T>` for a generic enum, `Maybe.Some(3)` is a value and `Maybe.Some(x)` a pattern where the type is known.

### The bytes of a value

`(&x) as *u8` gives a pointer to the first byte of `x`, so a generic container can copy a value of any type as bytes:

```kuda
func Store<T>(value: T, out: []mut u8) {
    let p = (&value) as *u8
    for i in 0..@sizeof(T) { out[i] = p[i] }
}
```

In a `let`, the pointer keeps the size of `x`, and an index beyond it stops the program with status 70. In a `var`, a field, a parameter or a result it is a plain `*u8`, whose only valid index is 0.

`@at(Header, buffer)` reads and writes the start of an array of bytes as a `Header`. The array must be a variable and at least as large as `Header` (`KD2015`). A slice in its place gets `KD2415`.

### What generic code cannot use yet

Each of these stops the build with `KD2415` and a text that names the form:

- more than 16 parameters
- a trait with type parameters, or a trait method with type parameters
- an `impl` block for every type, as in `impl<T> Named for T`
- a bound that no package declares, such as `T: Hash`
- type arguments in an expression, as in `Box<i64>.New(1)`
- `@no_panic`, `@deterministic`, `@grad`, `@target` and `@budget(steps = N)` in an `impl` block or a trait
- an `impl` for `u64` and another one for `usize` with different methods. These are one type in this compiler, and so are `i64` and `isize`. Two `impl` blocks with the same methods, as in `std.collections`, are accepted.

`dyn` gets `KD1001`.

## Function values and closures

A function type is written like a declaration: `func(i64, i64) -> i64`. A value of this type is the name of a function, or a closure that uses no local variable. You can keep it in a field, an array, a tuple, the data of an enum, an optional or a package variable, pass it, return it and call it.

A parameter that only calls its function has the type `&func(...)`. It also takes a closure that uses local variables. This program picks a handler from a table, counts with a closure and sorts with one:

```kuda
pkg main

import std.sort

type Handler = func(request: []u8) -> i32 uses /io/stdout:wo

struct Route { path: str, run: Handler }

func Hello(request: []u8) -> i32 uses /io/stdout:wo {
    println("hello")
    return 200
}

func Missing(request: []u8) -> i32 uses /io/stdout:wo {
    println("not here")
    return 404
}

func Count(items: []i64, keep: &func(i64) -> bool) -> usize {
    var n: usize = 0
    for v in items {
        if keep(v) { n += 1 }
    }
    return n
}

struct Person { name: str, age: i64 }

func main() -> i32 uses /io/stdout:wo {
    let routes: [2]Route = [Route.{ path: "/", run: Hello }, Route.{ path: "*", run: Missing }]
    let status = routes[0].run(b"GET /")
    println("{status}")

    let limit: i64 = 10
    let xs: [4]i64 = [3, 12, 40, 7]
    println("{Count(xs[..], |v: i64| v > limit)} above {limit}")

    var people: [3]Person = [Person.{ name: "ann", age: 41 }, Person.{ name: "bob", age: 7 }, Person.{ name: "cy", age: 30 }]
    sort.SortWith(people[..], |a: &Person, b: &Person| a.age < b.age)
    for p in people { println("{p.name} {p.age}") }
    return 0
}
```

```text
hello
200
2 above 10
bob 7
cy 30
ann 41
```

`r.run(request)` calls the function in the field `run`. If the type also has a method `run`, the call could mean both, so it stops the build with `KD2803`: give the field or the method another name.

### Which type to write

| Type | Holds | Where it can stand |
|---|---|---|
| `func(T) -> R` | The address of a function, 8 bytes. | Everywhere |
| `&func(T) -> R` | A function, or a closure with its captured values. | A parameter, a `let`, a capture |
| `?func(T) -> R` | Maybe a function. | Everywhere |

"Everywhere" includes a tuple and the data of an enum. Take the function out with `let` or with an arm of `match`, and call it:

```kuda
enum Step { Skip, Map(func(i64) -> i64) }

func Apply(step: Step, x: i64) -> i64 {
    return match step {
        .Skip => x,
        .Map(f) => f(x),
    }
}

func Twice(x: i64) -> i64 { return x * 2 }

func main() -> i32 {
    let (f, n) = (Twice, 20)
    let more = |x: i64| Step.Map(|y: i64| y + 1)
    return Apply(more(0), Apply(.Map(f), n)) as i32
}
```

The program ends with status 41. A closure can return a tuple or an enum, take one as a parameter, and have a `match` as its body.

A `func` converts to a `&func`, not the other way round. The parameters, their `mut` and the result with its errors must be the same as in the type (`KD2015`). Names of parameters in a type are for the reader. `func(T) -> R ! E` is a function that can fail.

A variable without a value is not set. A call of it stops the program with status 70:

```text
app.kd:12: call of a function value that is not set
```

### What a function may do

The type names the rights of the function, as a declaration does:

```kuda
type Handler = func([]u8) -> i32 uses /io/stdout:wo
```

- A function becomes a value only if all its rights are in the type. Every non-hidden function (exported or private) declares its own minimal `uses` row (`KD4201`, `#715`), and the compiler verifies that both its declared row and its transitive effects fit the function type.
- A call through a value needs the rights of the type, whichever function the value holds.
- Both errors are `KD4201`.

For a parameter and a field, the type takes one right after `uses`, because the next comma ends the type. Give the type a name with `type` if it needs more, if it is a result, or if it stands in a tuple or in the parentheses of an enum variant.

### What a closure captures

A closure copies each local variable that it names, at the place where you write it. A later change of the variable does not show in the closure, and the closure cannot change its copy (`KD3005`). To change something outside, capture a reference:

```kuda
var total: i64 = 0
let sum = &mut total
collections.TableEach(&stock, |name: str, count: i64| { *sum += count })
```

The copies are in the frame of the function that holds the closure. So a closure that names a local cannot outlive this function: it cannot be returned, and no field, array element, tuple, enum, channel or package variable can hold it (`KD3302`, `KD2015`). A closure cannot capture a linear value, a tuple or an enum that holds one, or a channel (`KD3303`), and cannot return a reference to its own copies (`KD3002`).

If the result of a call through a value can hold a reference or a slice, the checker takes it for a part of each argument that is or holds one, and of what the closure borrows. It cannot leave the function that owns that storage (`KD3002`). See "Views that outlive their storage". A linear or an optional result has the rules of a call by name (`KD3101`, `KD2017`).

A closure costs no memory from an arena, and passing it down costs one register.

### What the checks say about a call through a value

The compiler does not know which function such a call reaches. A check that depends on it refuses, or says `unknown`:

| Check | What it does |
|---|---|
| `par` | A branch cannot call a function value, reach a function that calls one, or hold a closure. |
| `@realtime`, `@budget(stack = ...)`, `@budget(steps = ...)` | The build stops, and the message names the call (`KD3405`, `KD8003`, `KD8005`). |
| `kuda facts` | `unknown` for the stack, the allocations and the system calls of each function that can reach the call. |
| `@assert_fact` | A fact that is `unknown` does not hold (`KD3403`). |
| `@constant_time` | The function cannot call a function value, or reach a function that calls one (`KD4401`). |
| `--seal` | The list also holds the calls of each function whose name is used as a value, and of no function that the program does not use. |
| `--mir` | A function that uses function values or closures does not go through [the intermediate form](#compile-through-the-intermediate-form). |

### What does not work yet

- A method, a generic function, a built-in function and `main` cannot be a value. Write a closure: `|x: i64| Max(x, 0)`.
- A closure takes zero (`|| expr`) or more (`|x: T| expr`) parameters; each parameter needs a type.
- In a closure with braces, only `return` gives a result. The last expression of the block does not.
- A closure cannot stand directly in an arm of `if` or `match`. Bind it with `let` first.
- A `const` and the default of a field cannot be a function value. A package variable can start with the name of a function, not with a closure.
- A cast to a function type, `==` and `println` of a function value are errors.
- Inline iterator closures are supported. See [Native iterator pipelines](#use-native-iterator-pipelines-and-format-buffers).
- Function values exist on each platform of a package build: Linux, macOS, iOS and Windows. The targets `wasm32`, `gopkg`, `ptx` and `browser` have no function types. Neither has the single-file driver `--target=native`. This driver and `browser` have closures of their own.

Run the suite with the compiler to test:

```sh
./bin/kuda run scripts/test_kudac_funcval.kd -- ./bin/kuda
```

## Print values in a text

`print`, `println`, `eprint` and `eprintln` fill in the fields of a text. The text must be a string literal and the first argument of the call. `eprint` is `eprintln` without the line end.

```kuda
pkg main

func half(n: i64) -> !i64 { if n % 2 != 0 { fail 22 } return n / 2 }

func main() -> i32 uses /io/stdout:wo {
    let n: i64 = 6
    let xs: [3]i64 = [7, 9, 11]
    println("{n} {-n} {xs[1]} {n * 2 + 1} {half(n) ?? 0}")
    println("{} of {}, and {xs.len} in all", xs[0], xs[2])
    println("{{n}} is {n}")
    return 0
}
```

```text
6 -6 9 13 3
7 of 11, and 3 in all
{n} is 6
```

| In the text | Prints |
|---|---|
| `{expression}` | The value of an expression that `println(x)` accepts. Blanks around it are allowed. |
| `{}` | The next argument after the text. The number of `{}` and of arguments must match (`KD2006`). |
| `{expression:format}` and `{:format}` | The value in a [format](#formats) |
| `{{` and `}}` | One brace, in a text that has an `{expression}` and in a call with more arguments |

An enum without data prints its number, and bytes print as text. A struct cannot be printed (`KD2015`). [Float output](#constants-and-float-output) has its own section.

The compiler treats a field like an argument:

- The checker applies the same rules to it. An unknown name is `KD2002`, a call that the `uses` row of `main` does not cover is `KD4201`, and `{r.val}` needs a presence test (`KD2017`).
- Fields run from left to right, each one after the text before it is printed.
- An index out of range or a division by zero stops the program with the line of the field.
- `?` in a field ends the function.

#### Braces that are text

- `{ }`, and an open brace that no brace closes, if a blank, a quote or the end of the text follows it
- JSON, that is a brace before a string and a colon: `{"n": {n}}`
- in a call with more arguments, a brace before a sign that starts no expression, as in `{%b0,%b1}`
- in a call with more arguments, a pair that starts with a blank or a quote and holds a `:`, `;`, `,`, another brace or a line end, as in `{ color: {} }`

A text that is the only argument and has no `{expression}` prints as it is: `println("{{n}}")` prints `{{n}}` with both braces. To print any other text as it is, write `println("{}", text)`.

#### Fields that stop the build

| Code | Cause |
|---|---|
| `KD2415` | A form that this compiler does not support: an escape other than `\"`, a comment, a field on more than one line, or a text with fields inside a field |
| `KD1001` | A field that is not one expression or has no closing brace, and a format that cannot be read |
| `KD1001` | `}}` after two open braces that print as text. `println("{\"a\": {\"b\": {}}}", n)` would lose a brace, so write `} }`, or `{{` and `}}` for all of them |

The [single-file driver](#choose-a-platform) fills in `{name}` and `{name.len}` only and refuses other fields.

### Formats

A format follows a colon in a field. This program uses the forms of this section and the next one:

```kuda
pkg main

func label(out: []mut u8, id: u32, load: f64) -> ?str {
    return format(out, "worker-{id:04} {load:.1}%")
}

func half(n: i64) -> i64 {
    if n % 2 != 0 {
        panic("{n} is odd")
    }
    return n / 2
}

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    let id: u64 = 255
    let part: f64 = 2.0 / 3.0
    let name = "disk"
    println("{id:x} {id:#06x} {id:b} {-7:03}")
    println("[{id:6}] [{id:<6}] [{name:>6}] [{name:*^8}]")
    println("{part} {part:.2} {part:8.3} {:x}", 4096)
    var line: [24]u8
    println("{}", label(line[..], 7, 99.25) ?? "too long")
    println("{}", label(line[0..10], 7, 99.25) ?? "too long")
    eprint("half of {half(6)}, ")
    assert(name < "tape" && 7.5 % 2.0 == 1.5, "the order of {name}")
    eprintln("and of 5:")
    return half(5) as i32
}
```

It prints this and ends with status 70. The last three lines are standard error:

```text
ff 0x00ff 11111111 -07
[   255] [255   ] [  disk] [**disk**]
0.666667 0.67    0.667 1000
worker-0007 99.2%
too long
half of 3, and of 5:
app.kd:9: panic: 5 is odd
```

A format is `[[fill]align][#][0][width][.precision][type]`. Each part can be left out:

| Part | Meaning |
|---|---|
| align | `<` left, `>` right, `^` centre. Without it a number stands right and other values stand left. If the blanks around a centred value are an odd number, the extra one is on the right. |
| fill | One ASCII character before the align sign, instead of the blank. It cannot be `}`. |
| `#` | Writes `0x`, `0b` or `0o` before the digits, also before 0. |
| `0` | Fills the width with zeros, after the sign and after `0x`. |
| width | The least number of bytes, up to 255. A longer value prints in full. |
| .precision | For a float: the number of digits after the point, up to 255. |
| type | For a whole number: `x` or `X` for hexadecimal digits, `b` for binary, `o` for octal. |

- A negative number prints a minus sign and the digits of its absolute value: `{-255:x}` is `-ff`.
- A precision rounds the exact value of the float, and a tie goes to the even digit. So 99.25 with `.1` is `99.2`, and 0.125 with `.2` is `0.12`. The C function `printf` gives the same digits. A float without a precision prints six digits and rounds a tie up, as before.
- The width counts bytes. A text with letters outside ASCII gets less fill than the eye expects.
- There is no blank between the colon and the format.

A format that cannot be read is `KD1001`. A format that does not fit the type of the value is `KD2015`, for example a precision for a text or `x` for a float. Both messages show the format:

```text
app.kd:5 near '{n:300}': KD1001 a format takes a width and digits after the point of at most 255: 300
app.kd:6 near '.2': KD2015 the format .2 gives digits after the point, which only a float has, found str
```

The format starts at the first colon that is not inside parentheses, brackets, braces or a string. A colon in an expression is therefore safe in a call, in an index and in a struct literal: `{area(P.{ w: 2, h: 3 }):4}` calls `area` and prints in four bytes. The format ends at the next closing brace. A field that is only a string literal takes no format, because `{"n": 4}` is JSON and prints as it is.

The compiler reads the format while it builds. The program holds one number for each format and no format text, and it takes no memory from a heap. A program without formats does not grow. On Linux/amd64 the first format adds 1.5 to 1.7 KB for a text or a whole number and 3.7 KB for a float with a precision.

### Build a text in a buffer

`format(out, "text {field}", args...)` writes a text into `out`, a `[]mut u8`. It takes the fields and the formats of `println`. The result is a `?str`: the part of `out` that holds the text, or `none` if the text does not fit. Use `??` for a default, or test it first:

```kuda
enum DialErr {
    Address,
}

func dial(host: str, port: u16) -> i32 ! (DialErr | Errno) uses /net:rw {
    var line: [64]u8
    let address = format(line[..], "{host}:{port}")
    guard address.has_val else {
        fail DialErr.Address
    }
    return net.dial(address.val)?
}
```

- `none` never comes with a part of the text. `out` can hold the bytes of the fields that did fit, but nothing is written after its end.
- All fields run once, from left to right, also after `out` is full.
- The call needs no capability, and it can stand in a `@realtime` function.
- The text lives as long as `out`. A function cannot return the text of a local buffer (`KD3002`).
- Do not use a part of `out` as a field. The call writes over it while it builds the text, and the compiler does not report this.
- If a package declares a function `format`, `panic` or `eprint`, a call in that package takes the declared one, and its texts are plain texts.

### Unit literals

A number with a unit has a type of its own. The unit follows the digits without a blank:

| Type | Units | Holds |
|---|---|---|
| `Duration` | `ns`, `us`, `ms`, `s`, `m`, `h` | nanoseconds |
| `Bytes` | `B`, `KB`, `MB`, `GB` (steps of 1000) and `KiB`, `MiB`, `GiB` (steps of 1024) | bytes |
| `Money` | `$2.00`, with up to six digits after the point | millionths of a dollar |

```kuda
pkg main

func main() -> i32 uses /io/stdout:wo {
    let wait: Duration = 1m + 500ms
    let block = 5KB
    let price: Money = $2.50
    println("{wait} {block} {price} {2h / 5m} {5KB / 7B} {wait < 2m}")
    return 0
}
```

```text
60500000000 5000 2500000 24 714 true
```

A quantity prints as its number. Two quantities of different types do not add or compare (`KD2101`). A value that does not fit its type is `KD2004`, or `KD2401` if it is above the range of `u64`. An amount with more than six digits after the point is `KD2004`.

Three things differ from the language specification:

- A `Duration` is a `u64` and not an `i64`. `-5ms` is refused (`KD2004`), and `5ms - 6ms` wraps to a large number.
- A plain number next to a unit literal is accepted, as in `5m + 5` and `let d: Duration = 5`.
- `d * 2` and `d / 2` are refused (`KD2101`) if `d` was declared with the type `Duration`, `Bytes` or `Money`. `5m * 2` works, and so does `d * 2` after `let d = 5m`.

One suite covers formats, `format`, `panic`, `assert` with a text, the order of texts, `%` on floats and unit literals:

```sh
./bin/kuda run scripts/test_kudac_format.kd -- ./bin/kuda
```

## Constants and float output

A constant or variable outside a function can hold text, bytes, a float, an integer or a `bool`:

```kuda
const greeting: str = "hello"
const magic: []u8 = b"KUDA"
const half: f64 = 0.5
const label = "open"
const cells = 4 * 16
const wide = cells > 32
var rate: f64 = 1.5e3
```

A declaration without a type takes its type from the value:

| Value | Type |
|---|---|
| String literal | `str` |
| Byte literal | `[]u8` |
| Number with a decimal point, such as `0.5` or `1.0e25` | `f64` |
| A value computed with a float in it, such as `1.5 * 2` | `f64`, or `f32` as the same expression has in a function body |
| `true`, `false` or a comparison | `bool` |
| A value that ends with a cast, such as `(N + 1) as u8` | The type of the cast |
| A whole number, or a sum or difference of whole numbers, also with a suffix such as `10i32` | `u64` |
| A whole number computed with another operator, such as `4 * 16` or `1 << 5` | `i64` |

A constant below zero needs a type: `const Low: i64 = -3`. Without a type, `const Low = -3` is refused with `KD2004`, because it would be the `u64` with the same bits, 18446744073709551613.

A constant without a type that is a whole number stands for that number. Where a function names it, it has the whole-number type that the place asks for, as a literal has, or `i64`, or `u64` for a value above the range of `i64`. With `const B = 3` and `const C = 300`:

| In a function | Result |
|---|---|
| `let y: i64 = -B / 2` | -1 |
| `let z = -B` | The `i64` -3 |
| `let f: f32 = -B` | -3.0 |
| `-B < 0` | `true` |
| `let w: u8 = C` | `KD2004`: `the constant C is 300, which overflows type u8` |
| `let w: u8 = -B` | `KD2004`: `the constant B is 3, and -3 underflows unsigned type u8` |
| `let w: u8 = C as u8` | 44, because the cast says what becomes of the number |

Where a float is wanted, the constant stays a whole number and the result converts, as in a constant: with `const N = 7`, `let r: f64 = N / 2` is 3.0. The literal takes the float type there: `let r: f64 = 7 / 2` is 3.5. A constant with a written type keeps that type in a function.

| Declaration | Values that it accepts |
|---|---|
| Integer or `bool` constant | Literals, other constants and the operators between them, such as `4 * 2 + N`, `1 << 5` or `(A \| 3) % 7`. A signed value compares and shifts as a signed number |
| Float constant | Literals, other constants, parentheses, `+`, `-`, `*`, `/` and comparisons, such as `(N + 1) * 0.5` or `Rate < 1.5`. The operators `%`, `~` and `!` on a float get `KD2415` |
| Cast | `as` between number types, such as `(N + 1) as u8` or `N as f64`. A float cast to a whole-number type drops the fraction and stops at the ends of the type, as in a function body |
| Size of a type | `@sizeof(T)` is the size in bytes: `const N: usize = @sizeof(u64)` is 8. Each other intrinsic, such as `@offsetof`, gets `KD2415` |
| Text or bytes constant | A literal or another constant |
| Package variable | A constant expression, a record literal or a value of an enum with data |
| Constant or package variable with a type such as `[4]u32` | An array literal. See [Tables](#tables) |

The value must have the kind of the declared type: text for `str` and `[]u8`, `true` or `false` for `bool`, and a number for a number type or an enum. Another kind gets `KD2015`, as it does in a `let`: `const X: i32 = "abc"`, `const Big: bool = 2 * 3`, `const N: i32 = true`, and `var s: S = 1` for a struct `S`. A cast converts where the language has one: `const N: i32 = true as i32`. Text as a term of a sum of numbers is an incompatible operation, also with `KD2015`: `const X: i32 = 5 + "abc"`.

A constant can use one declared later. A constant that needs itself gets `KD2902`. The compiler checks the kind and range of each field in a record or enum initializer. Package constants are read-only, including through a method receiver.

A whole-number constant is computed exactly. Each operator gives the number that it gives in arithmetic, without a limit of 8, 16 or 32 bits, and a step whose result 64 bits cannot hold gets `KD2004`. The result then has to be a value of the type of the constant:

- With `const B = 3`, `const Half: i64 = -B / 2` is -1 and `const Low: bool = -B < 0` is true.
- `const X: u32 = 1 << 32`, `const X: u64 = 1 << 64` and `const D: u16 = 70000 as u32` get `KD2004`.
- A result of a bit operator can also be a pattern of bits: `const Top: i32 = 1 << 31` is -2147483648, and `const Mask: u64 = ~0` has all bits set.
- A constant holds its value as its type does. With `const Ones: u8 = ~0`, `const Wide: u32 = Ones` is 255.
- A constant without a type whose value is above the range of `i64` gets `KD2004`. Write the type: `const Big: u64 = 18446744073709551615 / 1`.
- A float outside the range of its type gets `KD2401`: `const F: f32 = 1.0e39`. The first value of a package variable follows the same rule.
- An array length takes a constant that is a whole number. A constant of text, `bool` or a float as a length gets `KD2015`.

A tag of an enum that starts with a number takes the same operators, and it is computed exactly too: `enum Bit: u8 { Read = 1 << 0, Write = 1 << 1 }`. A tag outside the type of the enum gets `KD2003`.

For a value that fits, a constant has the value that the same expression has in a function body:

- A whole-number literal next to a float is a float: `const T = 2 * 1.5` is 3.0.
- An operand takes the type of the operand on its left. `7 / 2 * 1.0` is 3.0, because `7 / 2` is a division of whole numbers. `1.0 + 7 / 2` is 4.5.
- A constant with a float type converts a whole-number result: `const Half: f64 = Room * 0.5`.
- A float value in a constant with a whole-number type gets `KD2402`. Write the cast: `const N: i64 = (1.5 * 2) as i64`.
- A division by zero gets `KD2902`, and a float result outside the range of its type gets `KD2003`.

Limits:

- A constant without a type that is a whole number or a sum is a `u64` where another constant uses it, and a suffix such as `10i32` does not change that. Write the type.
- A constant with a whole-number type fits itself to the type that a use asks for, without a range check: with `const E: i64 = -1`, `let d: u64 = E` is 18446744073709551615.
- `%` on floats works in a function body and not in a constant.
- A function body does not refuse a shift by the width of the type or more: `let x: u32 = 1 << 32` builds, and its value depends on the processor.

One suite computes 121 expressions as a constant and in a function body and compares the two:

```sh
./bin/kuda run scripts/test_kudac_const.kd -- ./bin/kuda
```

#### Tables

A table is an array literal as the first value of a constant or a variable outside a function:

```kuda
pkg app

enum Color { Red, Green, Blue }

const Size = 4
const Weights: [Size]u32 = [1, 2, 1 << 4, Last - 1]
const Last: u32 = 100
const Grid: [2][3]i16 = [[1, 2, 3], [-4, 5, 6]]
const Words: [3]str = ["a", "bb", "ccc"]
const Order: [2]Color = [.Blue, .Red]
var counts: [3]i64 = [7, 8, 9]

func sum(xs: []u32) -> u32 {
    var s: u32 = 0
    for x in xs {
        s += x
    }
    return s
}

func main() uses /io/stdout:wo {
    counts[1] += 10
    println("{sum(Weights)} {Weights.len} {Grid[1][0]} {Words[2]} {counts[1]}")
    if Order[0] == .Blue {
        println("blue first")
    }
}
```

It prints `118 4 -4 ccc 18` and `blue first`.

- Write the type with the number of elements. `const K = [1, 2]` and `const K: []u8 = [1, 2]` get `KD2415`.
- The literal has as many elements as the type says. `const K: [4]u32 = [1, 2, 3]` gets `KD2015 expected 4 elements in array literal, found 3`.
- An element is a number, a `bool`, a text, bytes, a value of an enum without data, or a row of such elements.
- An element is written as a constant of the element type: literals, other constants, operators, casts and `@sizeof`. The elements of a `var` follow the same rule, so `[2 * 3, N + 1]` works there too.
- A number outside the range of the element type gets `KD2004`, also when it is computed: `const K: [1]u8 = [200 + 100]`. A value of another kind gets `KD2015`.
- A `const` table is read-only. A store to an element, `&mut` of it and the table as a `[]mut T` get `KD3005`, as they do for a `let` array.
- A `var` table has its first values at each start of the program and in each test.
- Another package reads an exported table as `lib.Weights[i]`.
- An element of a table, or its `.len`, cannot be a part of the value of another constant or package variable (`KD2415`).
- `kuda fmt` writes a table on one line, unless a comment stands between its elements.

`kuda build` keeps the numbers of a table in the program file and copies them to the memory of the variable before `main` starts. On Linux/amd64 a program with a `const` table of 256 `u32` is 1,072 bytes larger than the same program without it.

`--target=wasm32` and `--target=gopkg` accept these tables too, but not with text or bytes, and not with `@sizeof` or a quantity such as `5ms` in an element. They refuse such a table with a message that names the target. All tables of a module together have at most 262,144 elements. For `wasm32` they also have less than 393,216 bytes, and a Go file has at most 524,288.

#### Float output

Without a [format](#formats), `print`, `println`, `eprint` and `eprintln` write a float as its whole part and six decimal places, rounded half up:

| Value | Output |
|---|---|
| `0.5` | `0.500000` |
| `0.9999996` | `1.000000` |
| `1.0e25` | `10000000000000000905969664.000000` |
| Negative zero | `0.000000` |
| Infinity | `inf` or `-inf` |
| Not a number | `nan` |

#### Float literals

A float literal needs a decimal point: `1.0e25`, not `1e25`. It is the nearest value of its type. When two values are equally near, it is the one whose last bit is 0. A literal in an `f32` place, such as `let x: f32 = 0.1`, is rounded once, to `f32`.

The compiler finds the bits with whole-number arithmetic, so a program for each platform holds the same bits. Any exponent that the type can hold works: `1.7976931348623157e308` and `4.9e-324` are `f64` literals. A larger one gets `KD2401`. Digits after the first 800 only say that the value is above the digits before them.

#### The remainder of two floats

`%` on two floats is the remainder with the sign of the left side, as the C function `fmod` gives it: `7.5 % 2.0` is 1.5 and `-7.5 % 2.0` is -1.5. The result is exact, and each platform gives the same bits. With 0 on the right or infinity on the left it is not a number.

#### Conversions

A `u64` converts to `f64` and `f32` as an unsigned number. A float converts to a whole number like this, on every platform:

| Float | Result |
|---|---|
| In the range of the type | The part before the decimal point: `300.7 as u64` is 300 |
| Outside the range | The nearest value of the type: `-5.5 as u64` is 0, and `300.7 as u8` is 255 |
| Not a number | 0 |

## Markdown pages

`@mdpp("text")` and `@mdpp_file("page.md")` are the HTML of a Markdown text, as
`[]u8`. The compiler renders the text while it builds. The program holds only
the HTML, so it needs no Markdown code and does not read the file.

```kuda
pkg main

const Hello: []u8 = @mdpp("# Hello\n\nThis is **Markdown**.")

func main() -> i32 uses /io/stdout:wo {
    print("{}", Hello.as_str())
    return 0
}
```

This prints:

~~~text
<h1 id="hello">Hello</h1>
<p>This is <strong>Markdown</strong>.</p>
~~~

Both take one string literal. A text with several lines can stand in `"""`. The
expressions work where a byte literal works: as the value of a constant or a
package variable, as an argument, in an arm of `match`. `check`, `build`, `run`,
`test`, `facts` and `explain` read the pages, for each platform. The targets
`wasm32` and `gopkg` refuse them.

`@mdpp_file` takes a path from the folder of its `.kd` file. The path must stay
in that folder or below it. These stop the build with `KD5003`:

- an absolute path, and a path that leaves the folder with `..`
- a path with `\` or `:`. Write `/` on every platform.
- a missing file, and a folder

~~~text
site/docs.kd:4 near '../page.md': KD5003 the path of @mdpp_file must not leave the folder of its source file: ../page.md
~~~

The HTML follows Markdown++ 0.6.3 (`m31labs.dev/mdpp`):

| Markdown | HTML |
|---|---|
| Headings | `<h2 id="...">`. Two headings with the same text have the same `id` |
| Tables | `<table>` in `<div class="mdpp-table">` |
| `:::note`, `:::tip`, `:::warning` and others | `<div class="admonition admonition-note">` with a title |
| `[[toc]]` | `<nav class="mdpp-toc">` with links to the headings |
| Fences `kuda` and `kd` | `<pre class="code-block">` with colours: `<span class="tk-kw">` and others |
| Fences `sh`, `bash`, `shell`, `toml` | colours with `hl-` classes |
| Other fences | the code without colours |
| Mathematics, `$a + b$` in a line and `$$...$$` as a block | MathML: `<math>` with `<mi>`, `<mfrac>` and others |
| Footnotes: `text[^1]`, and `[^1]: The note.` in a line of its own | a link with a small number, and the notes in `<section class="footnotes">` at the end |
| Components, `<Card tone="a"/>` or `<Card>...</Card>` | `<div class="mdpp-component" data-component="Card" data-prop-tone="a">` |
| Raw HTML | the text of the tags, such as `&lt;br&gt;` |

The compiler does not run a component. It writes the element, and a script or a
style sheet of the page can use it.

A form that the renderer does not know stops the build with `KD2415`, the page
and the line:

~~~text
site/docs.kd:4 near 'page.md': KD2415 not supported by the native compiler yet: @mdpp_file with a definition list at site/page.md:13
~~~

These forms stop it: emoji names (`:rocket:`), definition lists,
`[[embed:...]]`, diagrams as code fences, `{name}` in a heading, a `:::` block
that does not start in the first column, a named character other than the common
ones (write the character itself), and a link with the scheme `javascript`,
`vbscript`, `file` or `data`. So do a footnote that the page does not define, a
TeX command that the renderer does not know, and a component with an attribute
such as `onclick`. A `\` before `$`, `:`, `{` or `[` makes it a plain character.

`\|` in a table is a `|` in its cell, in each page. Markdown++ 0.6.3 cut the row
there in a page of 2,048 bytes or more with at least three headings, and 33 rows
of the manuals lost their layout. The constant `MdSplitEscapedPipes` in
`stdlib/mdpp/blocks.kd` brings that HTML back, to compare a page with
Markdown++ 0.6.3. A row with fewer cells than the heading gets no empty cells.

Limits: 1,048,576 bytes and 65,534 blocks in one page, 65,536 bytes of text in
one paragraph, 64 nested blocks, 256 columns in a table, and 1,024 pages with
16,777,216 bytes of HTML in one build. A page has at most 256 footnotes. A code
block of more than 65,536 bytes has no colours.

A program can also render Markdown while it runs, with the same renderer.
`import std.mdpp` puts it into the program:

```kuda
pkg main

import std.mdpp

var html: [65536]u8

func main() -> i32 uses /io/stdout:wo, /io/stderr:wo {
    let page = mdpp.Render(b"# Hello\n\nIt is **live**.\n", html[..])
    if page.reason != "" {
        eprintln("line {}: {}", page.line, page.reason)
        return 1
    }
    print("{}", html[..page.size].as_str())
    return 0
}
```

`Render` takes no memory from a heap. It works in package variables, so let only
one task call it at a time. After an error `reason` is not empty, and the buffer
can hold a part of the page, so do not publish it.

One suite covers the forms, the paths and the limits:

```sh
./bin/kuda run scripts/test_kudac_mdpp.kd -- ./bin/kuda
```

## Keep two copies of a package variable

`@banked` before a package variable gives it two copies. Both are zero at the start. `storage.select_bank(false)` selects the first copy and `storage.select_bank(true)` the second, for all `@banked` variables of the program at once. A variable without `@banked` has one copy.

```kuda
pkg main

@banked var count: i64

func main() -> i32 uses /io/stdout:wo {
    count = 7
    storage.select_bank(true)
    println("{count}")
    storage.select_bank(false)
    println("{count}")
    return 0
}
```

This prints `0` and then `7`.

- A `@banked` variable takes no first value: `@banked var x: usize = 1` is refused with `KD2415`.
- The selection is one setting for the whole process. If more than one task uses `@banked` variables, let one of them make every switch.
- A reference that you took before a switch still points at the copy that it was taken from. A switch copies nothing and moves nothing.

## Copy elements between two slices

`storage.copy(dst, src)` copies whole elements from `src` to `dst` and returns the count, which is the shorter of the two lengths. Both slices have the same element type. They may overlap: the result is the same as a copy through a third slice.

```kuda
pkg main

func main() -> i32 uses /io/stdout:wo {
    var a: [5]u32 = [1, 2, 3, 4, 5]
    let n = storage.copy(a[1..], a[..4])
    println("{} {} {} {} {} {}", n, a[0], a[1], a[2], a[3], a[4])
    return 0
}
```

This prints `4 1 1 2 3 4`.

## Fork a child process

`proc.fork()` starts a child process with its own copy of the program's memory. It returns 0 in the child and the process number of the child in the parent. Both processes share the open files, so close in each one the files that it does not use.

`proc.try_wait(pid)` returns the exit status of that child without waiting. Error 11 means that the child still runs. A child that a signal ended gives 128 plus the number of the signal. A `pid` of 0 or less fails with error 22, so the call never waits for a group of processes.

```kuda
pkg main

func main() -> i32 uses /proc/fork:ctl, /io/stdout:wo {
    let child = proc.fork()
    if child.err != 0 {
        return 1
    }
    if child.val == 0 {
        os.exit(7)
    }
    while true {
        let status = proc.try_wait(child.val)
        if status.err == 11 {
            continue
        }
        if status.err != 0 {
            return 2
        }
        println("the child ended with {}", status.val)
        return 0
    }
    return 3
}
```

This prints `the child ended with 7`.

- **Capability.** Both calls need `/proc/fork:ctl`. `/proc:ctl` grants it, and `/proc:exec` does not.
- **Tasks.** In a program with `par`, `chan`, `alt` or `net`, `main` must have `@budget(threads = 1)`, and a call from inside a task fails with error 16.
- **Tapes.** `--tape` refuses both calls, because a tape cannot replay a second process.
- **Platforms.** The calls work on Linux and macOS. In a Windows program, `proc.fork` fails at run time.

To start another program, use [`proc.start`](#child-processes).

## Start a program in a private namespace

On Linux, `rfork(1) { ... }` gives the programs that a block starts a view of the files of their own. In the block, `bind(from, to)` puts the folder or file `from` at the path `to`. Save this as `private.kd`:

```kuda
pkg main

import std.plan9

func main() -> !i32 uses /fs:rw, /proc:exec, /proc/ns:ctl {
    fs.mkdir_all("work/tmp")?
    let args: [2]str = ["-c", "echo one > /tmp/note; /bin/cat /tmp/note"]
    rfork(plan9.RFNAMEG) {
        bind("work/tmp", "/tmp")
        return proc.spawn("/bin/sh", args[..])?
    }
}
```

`./bin/kuda run private.kd` prints `one`. The file is `work/tmp/note`, and the real `/tmp` has no `note`. So two programs that both write `/tmp/note` can run at the same time. `scripts/run_suites.kd` starts the test suites of the compiler this way.

#### What the block does

- **Which programs.** A binding counts from its statement to the end of the block, for each program that `proc.run`, `proc.spawn`, `proc.start` or `proc.start_pipes` starts. A function that the block calls can start the program. Everything that this program starts sees the same files.
- **Your own program** keeps its view, and so does every other program.
- **The end.** Every way out of the block removes its bindings: its end, `return`, `break`, `continue`, `?` and `fail`. A program that still runs keeps its view.
- **Order.** The bindings are made in the order of the source, and `from` is read with the bindings before it. A block in a block adds its bindings to those of the outer one.
- **Capability.** `rfork` needs `/proc/ns:ctl`, and the calls that start programs need `/proc:exec`. `/proc:ctl` grants both.

| Statement | Flags |
|---|---|
| `rfork(1)` | 1 is a new namespace, `plan9.RFNAMEG`. The other flags of Plan 9 are refused |
| `bind(from, to)`, `bind(from, to, 0)` | Read and write. 1, `plan9.MOUNT_REPL`, means the same |
| `bind(from, to, 8)` | Read only, `plan9.MOUNT_READONLY`, also for the mounts below `from`. A write fails with error 30 |

#### What the started program can do

The program runs in a new user and mount namespace. It has the same user and group, and it reads and writes the same files as without the block, apart from the bindings.

- It has no rights in the new namespace, so it cannot undo a binding.
- `sudo` and other programs that change the user get no more rights.
- Files of other users belong to `nobody` there.

#### When a program does not start

The kernel makes the bindings when a program starts. If one of them fails, the call fails with the error number, and the program does not run. It never runs without its bindings.

| Error | Cause |
|---|---|
| 1 | The kernel gives this user no namespaces, for example in a changed root folder |
| 2 | `from` or `to` does not exist. A binding makes no folder and no file |
| 2, for the folder | The current folder is not there in the new view. Pass an absolute `cwd` to `proc.start`, or change the bindings |
| 7 | More than 64 bindings in the open blocks, or more than 65,536 bytes of paths |
| 20 | One of the two paths is a folder and the other one is a file |
| 22 | A path is empty, has more than 4,095 bytes or holds a zero byte, or `to` is the root folder |
| 28 | The limit in `/proc/sys/user/max_user_namespaces` is reached |
| 38 | A read-only binding on a kernel before Linux 5.12 |
| 95 | `proc.exec` in a function that the block calls. The new program would not see the bindings |

#### Which view a path uses

| Path | View |
|---|---|
| The program, and `cwd` of `proc.start` and `proc.start_pipes` | The new one |
| The files for input, output and errors of `proc.start` | The one of your program |
| `from` and `to` | The new one, with the bindings before this one. A relative path starts at the current folder of your program |
| A path in a function that the block calls, such as `fs.open_ro(path)` | The one of your program. The compiler refuses this only in the block itself |
| `net.listen("unix:/path")` | The one of your program |

#### What the compiler refuses

| Refused | Message |
|---|---|
| An `fs` call with a path in the block | `fs.open_ro in an rfork block: the bindings are only for the programs that the block starts, not for its own file calls. Do the file work before the block, or in the started program` |
| `proc.exec` in the block | `proc.exec in an rfork block: the program that replaces this one does not see the bindings. Use proc.spawn or proc.start` |
| `bind` without a block around it | `bind outside an rfork block: ...` |
| `bind` in a closure | `bind in a closure: write it in the rfork block itself` |
| Another flag, or one that is not a constant | `rfork with these flags: this compiler builds only rfork(1), a new namespace. ...` |
| A program with `par`, `chan` or `alt` | `rfork in a program with tasks: another task could start a program while the block is open. par is at main.kd:5` |
| `@realtime` code | `KD3405 tick is @realtime but opens a namespace with rfork, and the kernel can make a program wait there` |
| `--tape` | `--tape cannot replay a program with rfork: a tape does not hold what the started programs see` |
| `--seal` with rules for files | `--seal cannot build rfork with file rules: Landlock forbids every mount. Declare /fs:rw on main, or use --seal=seccomp` |
| macOS, Windows, iOS and WebAssembly | `rfork on darwin/arm64: a private namespace needs Linux` |

- Calls with an open file, such as `fs.read_fd`, `fs.write_fd` and `fs.close`, work in the block.
- In a sealed program, the started program [inherits the seal](#programs-that-start-other-programs). It needs a list that covers its own calls.
- `kuda verify` runs a `verify` block with `rfork` in [its own model](#check-a-verification-block), on every platform.
- `mount` is not built.
- The bindings were tested on Linux/amd64. `qemu-aarch64` cannot make a user namespace, so a call that starts a program fails there with error 22. Test a Linux/arm64 program with `rfork` on its own system.

## Size limits

A package can hold up to 11,534,336 bytes (11 MiB) of source. `check` and `build` count its files together, excluding test files. Both commands reject a larger package before checking it.

```text
package app exceeds checker capacity: 11536384 bytes of source, limit 11534336 (2048 too many)
```

A smaller package can fill a table of the checker. The message then names the table, its limit and the place where the checker stopped. The package fails, even if no error was found up to that place:

```text
app/a.kd:32770:1: checker capacity: more than 32768 declarations (stopped at byte 665916 of 670788)
```

With `--json` the report has an empty `codes` array and the members `full`, `limit`, `offset` and `size`. For a package above the size limit it has `"stage":"package size"`.

#### Limits of the checker

| In one | Limit |
|---|---|
| package | 32,768 declarations, 65,536 attributes, 131,072 calls of functions declared in the package, 1,572,864 nodes in the syntax tree |
| struct | 256 fields |
| enum | 1,024 variants |
| array literal | About 130,000 elements, in a function and in a [table](#tables) |
| function | 32 parameters, 2,048 locals |
| `match` | 1,024 patterns, without `_` |
| block | About 131,000 statements |
| nested blocks | 62 levels of `if` or `while`, one inside the other. An `else if` chain can have 124 arms |
| expression | About 124 operators, nested calls or nested parentheses. In an argument and in the value of a `let`, 11 nested parentheses |
| comment | About 250 comment lines in a row |

#### Limits of a whole program

The compiler counts the program with all imported packages. The message starts with `compiler capacity:` and names the limit.

| What | Limit |
|---|---|
| Source files | 1,023, including runtime and imported files |
| Source | 25,165,824 bytes (24 MiB) |
| Token table | 4,194,304 slots, including space for lookahead |
| Functions | Up to 32,767. Calls through function values share this space with functions |
| Declarations | 65,535 |
| Machine code and data | 33,554,432 bytes (32 MiB) |
| `rfork` blocks | 512 |
| Calls in a program with `@realtime` | 131,071. A call inside an expanded function counts at each place where it is expanded |

#### Memory

The compiler reserves virtual address space for fixed-size tables at startup. Physical memory use depends on how much of each table the compiler touches.

The largest package of this repository is the checker library, the files with `kudac=` in `kudac/standalone/native.libs`. A build of the compiler embeds them without a check. This suite checks them as one package and tests the limits:

```sh
./bin/kuda run scripts/test_kudac_capacity.kd -- ./bin/kuda
```

## Tuples

A tuple holds two or more values of any types. Use one where a function has several results and a struct would exist only to carry them:

```kuda
pkg app

func divMod(a: i64, b: i64) -> (i64, i64) {
    return (a / b, a % b)
}

func find(xs: []i64, want: i64) -> ?(usize, i64) {
    for i, x in xs {
        if x == want {
            return some((i, x))
        }
    }
    return none
}

func swap<T, U>(a: T, b: U) -> (U, T) {
    return (b, a)
}

func main() -> i32 uses /io/stdout:wo {
    let (q, r) = divMod(17, 5)
    println("{q} {r}")
    let xs = [4i64, 5, 6]
    let (at, x) = find(xs[..], 6) ?? (0, -1)
    println("{at} {x}")
    let (word, _) = swap(7, "seven")
    println("{word}")
    return 0
}
```

It prints `3 2`, `2 6` and `seven`.

`let (a, b) = value` takes a tuple apart. It is the only way to read an element: there is no `t.0`. `_` skips an element. The names cannot change. A pattern has one name or `_` for each element, or the build stops with `KD3304`. A pattern inside a pattern is a syntax error. Take the inner tuple apart in a second `let`.

A tuple type can stand where a struct type can: a parameter, a local with `let` or `var`, a field, an array element, a type argument, an optional such as `?(usize, i64)` and a result that can fail such as `!(i64, bool)` or `(i64, bool) ! ReadErr`. Two tuple types are the same type if they have the same element types in the same order. `type Span = (usize, usize)` gives the type a second name, and `type Pair<T> = (T, T)` names a tuple for each `T`.

A tuple is a value. It has the size and the alignment of a struct with the same fields, goes through a call in the same way, and is copied when you assign it. It takes no memory from an arena. The elements of `(f(), g())` are computed from left to right.

The rules for a struct with the same fields hold for a tuple:

- A tuple with a slice of a local, or with a reference to it, cannot leave the function (`KD3002`).
- A `linear` value in a tuple is moved once. If you skip it with `_`, or do not use the name, the build stops with `KD3101`.
- `var t: (&i32, i32)` needs a value, because a reference has no zero value (`KD2018`).
- An integer literal takes the type of its place in the tuple. Another value that the place cannot hold needs a cast (`KD2402`).

These uses stop the build:

| Use | Code |
|---|---|
| `t == u`, `-t`, `t as i64`, printing a tuple | `KD2015` |
| `t.f0` | `KD2030` |
| `(a, b) = (b, a)` | `KD2415` |
| `for (a, b) in pairs { ... }`: write `for p in pairs { let (a, b) = p ... }` | `KD2415`, or `KD2002` at the first use of `a` or `b` |
| a tuple in a `@wire` struct, a channel of tuples, more than 64 elements | `KD2415` |
| a tuple in a struct with `@derive(Json)`, `@derive(Xml)` or `@derive(Wire)` | `KD2605` |

Prefer a struct when a reader must know what each value means at the place where it is read: `span.start` says more than the first of two `usize`.

## Enums with data and `match`

An enum can hold one of several things, and each variant can carry its own data. A `match` takes the value apart, and the compiler checks that every variant is handled:

```kuda
pkg main

enum Shape { Dot, Circle(i64), Rect { w: i64, h: i64 } }

func Area(s: Shape) -> i64 {
    return match s {
        Shape.Dot => 0,
        Shape.Circle(r) => 3 * r * r,
        Shape.Rect { w, h } if w == h => {
            let side = w
            side * side
        }
        Shape.Rect { w, h } => w * h,
    }
}

func main() -> i32 uses /io/stdout:wo {
    let shapes: [3]Shape = [.Dot, .Circle(2), Shape.Rect.{ w: 2, h: 5 }]
    var total: i64 = 0
    for s in shapes { total += Area(s) }
    println("{total} square units")
    return 0
}
```

The program prints `22 square units`.

### Build a value

| Declaration | Value | Short form |
|---|---|---|
| `Dot` | `Shape.Dot` | `.Dot` |
| `Circle(i64)` | `Shape.Circle(2)` | `.Circle(2)` |
| `Rect { w: i64, h: i64 }` | `Shape.Rect.{ w: 2, h: 5 }` | `.Rect.{ w: 2, h: 5 }` |

The short form works where the type is known: in a `let` with a type, an argument, a field, an element of an array, a `return` and an assignment. Data that is missing, that is too much or that has the wrong form stops the build with `KD2040`, and the message says what the variant takes:

```text
app/main.kd:6:21: KD2040 at byte 109: the variant Shape.Circle takes a value in ( )
```

A value with data is copied like a struct. It lives in a variable, a field, an array, a parameter or a result, and it takes no memory from a heap. The tag starts at byte 0. The data of every variant starts at the same offset, which fits the variant with the largest alignment. `Shape` takes 24 bytes: 4 for the tag, 4 unused and 16 for `w` and `h`. The tag is an `i32`, or the integer type that the declaration names, as in `enum Shape : u8 { ... }`.

Before this form a program used a struct with a number for the kind and the fields of all kinds. The compiler could not see a read of a field that the kind does not have.

There is no way to read the data except a `match`. `s.w` stops the build with `KD2030`, and a cast to a number stops it with `KD2015`.

### Forms of an arm

These forms work in a `match` on a number, a `bool`, text, bytes, an enum with or without data, and a result:

| Arm | When it is taken |
|---|---|
| `Shape.Circle(r) => ...`, `.Circle(r) => ...` | For this variant. `r` is a copy of the data that the arm cannot change. |
| `Shape.Rect { w, h } => ...` | For this variant. Each name is the name of a field. |
| `Shape.Rect { w } => ...`, `.Circle(_) => ...` | The same without a part. A field can be left out, and `_` skips a part in `( )`. The program does not copy that part. |
| `.Dot \| .Circle(_) => ...`, `1 \| 2 => ...` | For each of the alternatives. They cannot give names to data. |
| `n => ...` | For every value that is left. `n` is a copy of the value. |
| `_ => ...` | For every value that is left. |
| `pattern if condition => ...` | If the pattern fits and the condition is true. If not, the next arm is tried. |
| `pattern => { ... }` | A block. In a `match` that gives a value, the last expression of the block is the value, or the block leaves with `return`, `fail`, `break` or `continue`. |

```kuda
pkg main

enum Step { Skip, Add(i64), Text { bytes: []u8, times: usize } }

func Grade(points: i64) -> str {
    return match points {
        0 => "none",
        n if n < 0 => "invalid",
        n => {
            let half = n / 2
            if half >= 25 { return "passed" }
            "failed"
        }
    }
}

func Run(steps: []Step) -> i64 {
    var sum: i64 = 0
    for step in steps {
        match step {
            .Skip => {}
            .Add(n) => { sum += n }
            .Text { bytes } if bytes.len == 0 => { break }
            .Text { bytes, times } => { sum += (bytes.len * times) as i64 }
        }
    }
    return sum
}

func main() -> i32 uses /io/stdout:wo {
    let steps: [4]Step = [.Add(40), .Skip, .Text.{ bytes: b"four", times: 5 }, .Add(-2)]
    let sum = Run(steps[..])
    println("{} {}", sum, Grade(sum))
    return 0
}
```

The program prints `58 passed`.

The compiler evaluates the value once and tries the arms from top to bottom. A condition runs only if its pattern fits. The function `next` below is called once, also when the condition is false:

```kuda
match next() {
    n if ready(n) => start(n),
    n => wait(n),
}
```

A block of an arm holds the same statements as any other block. It can take a tuple apart, and its last line can start with `(`:

```kuda
let total = match pair {
    .Both(p) => {
        let (low, high) = p
        let width = high - low
        (width + 1) * 2
    }
    .One(n) => n,
}
```

A `(` that starts a line begins a new statement or the value of the block. It does not call the local that ends the line before, so the block above gives `(width + 1) * 2` and does not call `low`.

A name in a pattern is a new name. If a local or a parameter has it already, the build stops with `KD2302`. A constant or a package variable as the whole pattern is compared with the value. In the data of a variant it stops the build with `KD2302`. Write a condition there: `.Circle(r) if r == Limit`.

### What the compiler checks

| Code | Cause |
|---|---|
| `KD2301` | A variant without an arm. The message names it. An arm with a condition does not count, because the condition can be false. In a `match` on a result the code is `KD3201`. |
| `KD2302` | An arm that is never taken, because the arms before it take every value that it fits. In a `match` on a result the code is `KD3206`. |
| `KD2302` | A variant that the enum does not have, or a name that is taken. |
| `KD2040` | A pattern that does not fit the data of the variant. |
| `KD2015` | `==`, `<`, arithmetic, a cast or a print of an enum with data. Use `match`. |
| `KD2504` | An enum that contains itself. Store a slice of it or an index. |
| `KD3001` | A reference in the data of a variant, as in a struct. |
| `KD2018` | A `var` without a value, if the data of the first variant has no zero value. |
| `KD3203` | A result that can hold an error, dropped at the end of an arm. |

A `var` of an enum with data and without a value has the tag 0. An enum that has no variant with this tag needs a value (`KD2018`).

Bytes that come from outside, for example through `@at`, can hold a tag that no variant has. A `match` without `_` then stops the program with status 70.

If the value is behind a reference, write `match *s { ... }`. A pattern for the reference itself stops the build with `KD2015`. Such a `match` used to compare the address, so no arm with a number was ever taken.

### Generic enums

An enum can take up to 16 type parameters. The place where the value goes names the types, as for a generic struct:

```kuda
pkg main

enum Found<T> { Nothing, At(usize), Value(T) }

func First<T>(items: []T, from: usize) -> Found<T> {
    if items.len == 0 { return .Nothing }
    if from >= items.len { return .At(items.len) }
    return .Value(items[from])
}

func main() -> i32 uses /io/stdout:wo {
    let words: [2]str = ["alder", "birch"]
    match First(words[..], 1) {
        .Nothing => println("empty"),
        .At(n) => println("only {n}"),
        .Value(w) => println("{w}"),
    }
    return 0
}
```

The program prints `birch`. `Found.Value(5)` in a `let` without a type stops the build with `KD2503`, and so does `Found<i64>.Value(5)`. Write `let f: Found<i64> = .Value(5)`.

### Limits

Each of these stops the build with `KD2415`, except where the list gives another code.

- A `match` on a struct, an array or an optional.
- A generic enum as an error type.
- A default value or an attribute on the data of a variant, and more than 256 parts in one variant.
- A comparison of two values with `==` (`KD2015`). `@derive(Eq)` does not change that, as for a struct. `@derive(Json)`, `@derive(Xml)` and `@derive(Wire)` on an enum with data stop with `KD2603`.
- An enum with data in a field of a `@wire` struct (`KD2201`).
- A channel of any item larger than eight bytes, including a large payload enum.

A function that uses an enum with data, a condition, a name as a pattern or a block with a value does not go through [the intermediate form](#compile-through-the-intermediate-form). The rest of the program does.

## Typed errors

A function can name its errors: `T ! E` for one error enum and `T ! (A | B)` for several.

```kuda
pkg main

enum ParseErr { Empty, NotDigit }
enum RangeErr { TooBig { digit: u8 } }

func Digit(s: []u8) -> u8 ! ParseErr {
    if s.len == 0 { fail ParseErr.Empty }
    if s[0] < 48 || s[0] > 57 { fail ParseErr.NotDigit }
    return s[0] - 48
}

func Small(s: []u8) -> u8 ! (ParseErr | RangeErr) {
    let d = Digit(s)?
    if d > 5 { fail RangeErr.TooBig.{digit: d} }
    return d
}

func main() -> i32 uses /io/stdout:wo {
    println("{}", Digit(b"x") ?? 0)
    return match Small(b"9") {
        Result.Ok(v) => v as i32,
        ParseErr.Empty | ParseErr.NotDigit => 100,
        RangeErr.TooBig { digit } => 100 + digit as i32,
    }
}
```

The program prints `0` and exits with status 109.

| Form | What it does |
|---|---|
| `T ! E`, `T ! (A \| B)`, `void ! E` | A result with a set of error types. The order in the set does not matter. An enum can come from an imported package |
| `Errno` in a set | Lets the numbers of an untyped `!T` result into the set |
| `fail E.Variant`, `fail e`, `fail 22` | Fails with a variant, with a variable of the enum type and its data, or with a number if the set has `Errno` |
| `r?`, `return r` | Passes a result on. Every error type of `r` must be in the set of the function |
| `match r { ... }` | Takes `Result.Ok(v)`, `E.Variant`, a whole error enum `E`, `A.X \| A.Y`, `.Errno(code)`, `_` and a name for the whole result. An arm can have a condition and a block, see [Enums with data and `match`](#enums-with-data-and-match). It also works on an untyped result |
| `r ?? value`, `r.val` | Work as they do on an untyped result |
| `r.err` | 0 for success. A number is that number. An enum error is a code that names the variant |

`check` and `build` report:

| Code | Cause |
|---|---|
| `KD3202` | `?` or `return` with an error type that is not in the set. An untyped `!T` function cannot pass a typed error on either |
| `KD3210` | `fail` with an error type that is not in the set, or `fail r.err`. Write `r?` or `return r` |
| `KD3201` | A `match` that misses a case |
| `KD3206` | A repeated or unreachable arm |
| `KD3211` | A comparison of the `.err` of a typed result with a number other than 0 |

`r.err == 22` is false for every enum error, which is why it stops the build. To test for a number, write `match r { .Errno(n) => n == 22, _ => false, }`. The compiler looks at the expression itself, so it does not find the same mistake in a copy such as `let e = r.err`.

A `test` block can use `?` on any result. `kuda test` prints the code of a typed error as a number: `test returned error 1114832897`.

The standard library uses the same form. This function passes on what `text.ParseUint` reports and adds a limit of its own:

```kuda
import std.text

func Port(field: []u8) -> u16 ! text.NumberErr {
    let n = text.ParseUint(field)?
    if n > 65535 { fail text.NumberErr.Range }
    return n as u16
}
```

When `main` returns a typed error, the exit status is the position of the error type in the set, counted from 1 with the names in alphabetical order. For `main() -> i32 ! (ParseErr | Errno)` a number gives status 1 and a `ParseErr` gives status 2. The status does not name the variant.

### The error code at run time

A typed result has the layout of an untyped one: a 4-byte code at offset 0 and the value at offset 8. The data of a variant takes the place of the value, so a result is as large as the larger of the two. The code is 0 for success. For an error it is

```text
0x40000000 + 65536 * declaration + variant
```

`declaration` is the index of the enum among all declarations of the program, and `variant` is the number of the variant. So each variant in the program has its own code, a wider set needs no translation, and one comparison finds an arm.

The code can change when any declaration is added or moved. Compare it within one run, but do not store it or send it.

Numbers from `fail 22` and from the system keep their value. A number from 0x40000000 to 0x5fffffff would read as a typed error. If such a number enters a set that also holds an enum, the program stops with status 70 and `error number is in the range of typed errors`. Linux error numbers are far below this range.

### Limits

Each of these stops the build with `KD2415`, except where the list gives another code:

- `ErrorTrace` and `.context("...")`, which can also give `KD2005` or `KD3207`. The [single-file driver](#choose-a-platform) compiles them.
- An arm for all errors (`Result.Err(e)`) and an arm for a whole enum. Write one arm for each variant, `_`, or a name for the whole result.
- A struct or a generic enum as an error type, an error enum in which two variants have the same number, and a variant number above 65535.
- `fail` with an enum in an untyped `!T` function (`KD3210`). The number of the first variant is 0, which means success. `fail e as i32` passes the number on.

## Serve many connections with io_uring

`build --io=uring` makes a Linux/amd64 program whose tasks use io_uring to read, write and accept connections and to wait for the disk. io_uring is a Linux interface that takes many operations with one system call. The source stays the same:

```sh
./bin/kuda build --io=uring -o ./server server.kd
```

| Program | Gain |
|---|---|
| A server with one task for each connection, and many connections | More requests per second, and far fewer system calls per request |
| A server that uses `net.poll` for its connections | Little. Write one task for each connection |
| One connection | None |
| Work that waits for one disk flush after the other | None. Tasks that flush files of their own do not wait for each other |

### What goes through a ring

Each thread of the program has a ring of its own. A task that reads from a connection leaves an entry in the ring and waits, and the thread runs its other tasks. When none of them can run, one `io_uring_enter` hands over all entries and waits for the first result.

| Operation | With `--io=uring` |
|---|---|
| `net.read`, `net.write`, `net.accept` and their forms with a time limit | An operation of the ring. A task that has called `net.poll` tries a plain call first, because the descriptor is ready |
| `net.dial`, `net.udp_recv_from` | The wait is an operation of the ring |
| `net.poll` | `ppoll`, which also watches the ring |
| `fs.pread` | A plain call for bytes in memory, the ring for the disk |
| `fs.fsync`, `fs.sync_dir` | An operation of the ring |
| `fs.pwrite`, `fs.append` and all others | Plain calls. The kernel would hand a write from a ring to a thread of its own, which is slower |

A file operation is a plain call if the thread has no other task that could run in the meantime. A program without `par`, `chan`, `alt` and `net` has no rings, and the build prints a note.

### What else differs from a build without the flag

| Subject | With `--io=uring` |
|---|---|
| Tasks | 4,096 at the same time, not 128. Their stacks reserve 4 GiB of addresses, and only the pages that a task touches need memory. Under a limit on the address space (`ulimit -v`) the program goes on with fewer tasks |
| Queue of `net.listen` | 4,096 connections, not 128. The kernel lowers that to `net.core.somaxconn` |
| Port in use | `net.listen` tries for 100 ms before it reports error 98, because the kernel needs some milliseconds to free the ports of a program that has ended |
| Channels | An item goes to the task that has waited longest, if that task runs on the same thread or has waited for about a millisecond. Without the flag, [tasks always take turns in the order of their arrival](#runtime-limits) |
| File descriptors | One more for each thread |

#### Close a descriptor that another task uses

`net.close` ends the operations of other tasks on that descriptor, also on other threads:

- A read, a write, an accept or a UDP receive ends with error 9, with or without a time limit.
- A `net.poll` that lists the descriptor returns with 32 (`POLLNVAL`) in its entry.
- A write that is complete when the close overtakes it reports its bytes. The rest of a write that was cut short is never sent to the next connection that gets the same number.
- A call that begins while another task closes the descriptor fails with error 9.

The number becomes free only when no thread has a call or a wait in flight on it. So `net.close` can wait until a task that computes on another thread comes to its next wait. Close each descriptor once. A second `net.close` during the first one returns at once.

### When the kernel gives no rings

The program needs Linux 6.1 or later, and tries once at its start. It gets no rings in these cases:

- The kernel is older.
- `kernel.io_uring_disabled` is set.
- A filter forbids the calls, as in many containers.
- No file descriptor is left.

The program then waits with `ppoll` and makes the calls of a build without the flag. The results are the same, and the other differences of the last section stay, except that the port is free at once. The program prints nothing about this. To see whether a running program has rings, look at its open files:

```sh
ls -l /proc/<pid>/fd | grep io_uring
```

### With a seal, a tape and other platforms

| Together with | Effect |
|---|---|
| `--seal` | Works. See below |
| `kuda cell-run` | A sealed program with rings runs in the sandbox as others do |
| `--tape` | The build stops. A tape holds the result of each system call, and the results of a ring arrive in shared memory without a call |
| `--platform=linux/arm64` | The build stops with `--io=uring supports linux/amd64 only` |
| `--platform=darwin/arm64` | The build stops with `--io=uring is not supported on darwin/arm64` |
| `kuda run`, `kuda test`, the single-file driver | They do not have the flag |

A sealed program makes its rings before the seal applies. The filter then allows `io_uring_enter` and `io_uring_register` but not `io_uring_setup`.

A filter does not see the operations of a ring. So each ring has a list of the operations that the code can reach, and the kernel refuses all others with error 13. The manifest has this list as `ring_operations`. `--seal-deny` with the name of a call, for example `accept4`, also denies the operation of the ring that does the same.

### Limits of this version

- `net.poll` takes at most 256 descriptors.
- A task that computes without waiting keeps its thread.
- The process limit on open files also limits how many descriptors one `net.poll` can take, with the ring and the wakeup descriptor of the thread. Above the limit it returns error 22.

This suite compares each program without the flag, with rings, and with rings that the kernel refuses:

```sh
./bin/kuda run scripts/test_kudac_uring.kd -- ./bin/kuda
```

The language server and the agent server read standard input and have no tasks, so a compiler that is built with the flag has no rings either. This command tests them in such a compiler:

```sh
./bin/kuda run scripts/test_kudac_native_serve.kd -- ./bin/kuda --io=uring
```

## Runtime limits

| What | Limit |
|---|---|
| Tasks at the same time, with `main` | 128, or 4,096 with [`--io=uring`](#serve-many-connections-with-io_uring) |
| Buffer of a channel | 1 to 256 items. Each item must be copyable and fit in eight bytes. |
| `alt` | Up to 16 channel arms plus a default or a timeout. See [parallel loops and channels](../../docs/SPEC.md#52-structured-concurrency). |
| Stack arena | 1 MiB per computed reservation, 6 MiB per literal. The available stack still limits nested calls. |
| Descriptors of one `net.poll` | 256 |
| Bindings in the open [`rfork` blocks](#start-a-program-in-a-private-namespace) | 64, with 65,536 bytes of paths |

Tasks that wait to send to a channel take turns in the order of their arrival. Tasks that wait to receive have a queue of their own. A task that comes later cannot take the next item or the next free place from a task in the queue. This is no time limit: a waiting task goes on only when a thread runs it, and when another task sends an item or frees a place. With `--io=uring` the [order can differ](#what-else-differs-from-a-build-without-the-flag).

## Core process, descriptor, Unix socket, and cell primitives

These functions need no import. `docs/SPEC.md` describes the language around them.

#### Descriptors and files

| Function | Capability | Effect |
|---|---|---|
| `io.read_stdin_some(mut data: []mut u8) -> !usize` | `/io/stdin:ro` | One read from standard input. It returns what has arrived, and 0 at the end |
| `fs.read_fd(fd: i32, mut data: []mut u8) -> !usize` | `/fs:ro` | One read from an open descriptor |
| `fs.write_fd(fd: i32, data: []u8) -> !usize` | `/fs:rw` | Writes all bytes to an open descriptor |
| `fs.rmdir(path: str) -> !void` | `/fs:rw` | Deletes an empty folder |
| `fs.remove_all(path: str) -> !void` | `/fs:rw` | Iteratively deletes a file, symlink, or directory tree without following symlinks |
| `net.local_addr(fd: i32, mut out: []mut u8) -> !usize` | `/net/tcp:stat` | Formats the socket's local endpoint (`ip:port` or `[ipv6]:port`) using `getsockname` |
| `os.arg(index: usize) -> ?str` | (none) | Returns `some(os.argv(index))` if `index < os.argc()`, else `none` |
| `fs.chmod(path: str, mode: usize) -> !void` | `/fs:rw` | Sets the mode, as in `0o644` |
| `fs.mode(path: str) -> !usize` | `/fs:ro` | The kind and the mode of a file, as in `st_mode` of POSIX: `0o100644` for a file that all can read. `& 0o777` gives the mode alone |
| `fs.symlink(target: str, linkpath: str) -> !void` | `/fs:rw` | Makes a symbolic link |
| `fs.readlink(path: str, mut buf: []mut u8) -> !usize` | `/fs:ro` | Reads the target of a symbolic link |
| `clock.sleep_ms(ms: u32)` | `/clock:ro` | Waits. In a program with tasks use `alt { timeout(5ms) => {}, }`, which lets other tasks run |

A read, a write or a `clock.sleep_ms` that a signal interrupts goes on. Under `--tape`, `nanosleep` (syscall `35`) is recorded and replayed, restoring the 16-byte `rem` timespec on `EINTR` (`-4`).

#### Child processes

All of them need `/proc:exec`.

| Function | Effect |
|---|---|
| `proc.start(bin, args, env, cwd, stdin_path, stdout_path, stderr_path) -> !i32` | Starts a program and returns its process number at once |
| `proc.start_pipes(bin, args, env, cwd, stdin_w, stdout_r) -> !i32` | The same with a pipe to its input and one from its output. The two `&mut i32` receive the descriptors of the parent, which closes them with `fs.close` |
| `proc.wait_nb(pid: i32, exit_code: &mut i32) -> !bool` | `false` while the program runs. `true` when it has ended, with its status in `exit_code`: 128 plus the signal number if a signal ended it |
| `proc.kill(pid: i32, sig: i32) -> !void` | Sends a signal |

`args` does not contain the name of the program. An empty `env` passes on the environment of the parent, and any other list replaces it. An empty path keeps the folder or the stream of the parent. If `stdout_path` and `stderr_path` name the same file, both go to one descriptor. A program that cannot start ends with status 127.

This program sends four bytes through `cat`:

```kuda
pkg main

func main() -> !i32 uses /proc:exec, /fs:rw, /clock:ro, /io/stdout:wo {
    let empty: [0]str
    var to: i32 = 0
    var from: i32 = 0
    let pid = proc.start_pipes("/bin/cat", empty[..], empty[..], "", &mut to, &mut from)?
    fs.write_fd(to, b"ping")?
    fs.close(to)
    var buf: [16]u8
    let n = fs.read_fd(from, buf[..])?
    fs.close(from)
    println(buf[..n])
    var code: i32 = 0
    while !(proc.wait_nb(pid, &mut code)?) { clock.sleep_ms(1) }
    return code
}
```

#### Unix sockets

`net.listen("unix:/path")` and `net.dial("unix:/path")` accept paths of 1 to 103 bytes without a zero byte, on Linux and macOS. The socket file stays after the program ends, and the next `net.listen` reports error 98. Remove it with `fs.unlink`.

#### Kernel sandbox

`proc.cell_landlock()` returns the version of Landlock in the kernel, or 0 if there is none. `proc.cell_limit(resource, ceiling)` lowers a resource limit of Linux, the soft and the hard one, to at most `ceiling`. `resource` is the number of the limit in Linux, such as 4 for `RLIMIT_CORE`, 7 for `RLIMIT_NOFILE` and 9 for `RLIMIT_AS`. It never raises a hard limit. The other `proc.cell_*` functions are the steps of [`kuda cell-run`](#run-a-sealed-program-in-a-sandbox). They change the running process for good, and their order matters: read `kudac/standalone/cell.kd` before you call one. They need `/proc:exec`. They work on Linux on amd64 and arm64. On macOS they fail with error 38, and `proc.cell_landlock()` returns 0.

#### On Windows

[`proc.run`, `proc.spawn`, `proc.exec` and `proc.start_pipes`](#build-for-windows) work on Windows. Use `proc.wait_nb` to collect a pipe child's exit status. `fs.readlink` (`sys_89`) is implemented on Windows via Win32 reparse-point inspection (`#714`). Windows lacks `proc.fork`, `proc.start`, `fs.chmod`, `fs.mode`, `fs.rmdir`, `fs.remove_all` and `fs.symlink`. The program builds, and such a call fails with error 38. `clock.sleep_ms` waits even in a program without tasks.

## Select native source files by target

When building a directory, put the Linux implementation in `render.linux.kd` and the Windows one in `render.windows.kd`. Keep common code in `render.kd`. The compiler uses the target set by `--platform`. The other suffixes are `.darwin.kd` for macOS and `.ios.kd` for both iOS targets. The same selection applies to dependencies and to tests such as `render.linux_test.kd`. Use a dot before the platform. Names like `render_linux.kd` remain common to all builds.

Directory checks and tests use the host target. Explicit file arguments still select the named files.
