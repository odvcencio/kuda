# Source files of the Kuda compiler

This file is a map for people who change the compiler. It has one line for each source file, grouped by what happens in a build. To use the compiler, read [`standalone/README.md`](standalone/README.md).

The compiler is written in Kuda and builds itself. It has two parts:

| Folder | Package | Part |
|---|---|---|
| `kudac/` | `kudac` | The **checker library**: parser, checker, linter, formatter, verifier, manifests, editor and agent servers, and the generators for a single file |
| `kudac/standalone/` | `main` | The program `kuda`: the command line and the **native compiler**, which turns a package into a program for Linux, macOS, Windows or iOS |

All data is in tables of a fixed size, so each limit is a constant in the source. Most files start with a comment that explains their data. `docs/IDIOMATIC_KUDA.md` has the coding rules.

## Change the compiler

Run these from the top folder of the repository. `kuda` is a released compiler or one that you built before.

1. Check both packages:

```sh
kuda check kudac
kuda check kudac/standalone
```

2. Build the changed compiler:

```sh
kuda build --bundle kudac/standalone/native.libs -o ./kuda-new kudac/standalone
```

3. Run the suites of the part that you changed. [Suites](#suites) has the list. Most take the path of the compiler:

```sh
kuda run scripts/test_kudac_cli.kd -- ./kuda-new
```

`--bundle` puts the files of `standalone/native.libs` into the compiler: the checker library, the runtime, the standard library and the parser table. Add a new file there, or the compiler does not contain it. A new file of `kudac/standalone/` itself needs no entry.

A compiler that builds itself must reach a **fixed point**: the second and the third generation have the same bytes. `scripts/selfhost_native.kd` checks this. The manual has the commands in "Verify the bootstrap in isolation" and "Package a verified compiler".

## How a build goes

1. `standalone/packages.kd` reads the command line, finds the package and loads its imports.
2. The checker library checks each package. An error stops the build here.
3. `standalone/index.kd` collects the declarations. From here on, only functions that the program can reach count.
4. The native compiler goes through the tokens of each function and writes machine code directly. It writes each function three times: first to see how the locals are used, then with locals in registers, then with a stack frame of the exact size.
5. The writer of the platform puts code, texts and tables into one file.
6. `standalone/output.kd` replaces the output file at the end, so a build that fails changes nothing.

For Linux and macOS, a default build then sends each function that it can express through a second path between steps 4 and 5: the typed intermediate form MIR and its passes. `build --direct`, or `--mir=off`, leaves this out. [Compile through the intermediate form](standalone/README.md#compile-through-the-intermediate-form) says which functions keep the code of step 4.

## The checker library

### Parse

| File | What it does |
|---|---|
| `gtsv3.kd` | Lexer and parser. It reads the parser table that `kuda grammar` makes and builds the syntax tree |
| `ast.kd` | List of declarations from the syntax tree |
| `ast_test.kd` | Test that a parse leaves nothing of the previous package behind |

### Check

| File | What it does |
|---|---|
| `sema.kd` | Names, types, capabilities, contracts and the state rules of handles |
| `match.kd` | Rules for enums with data and for the arms of `match` |
| `borrow.kd` | Rules for borrows: which places overlap, and what a value borrows from |
| `lint.kd` | Rules of `kuda lint` (`KD70xx`) |
| `verify.kd` | Rules of `kuda verify` on the source, such as `@constant_time`, `@no_panic` and layouts |
| `verify_blocks.kd` | Proofs of `verify` blocks |
| `verify_order.kd` | The solver for comparisons that those proofs use |
| `verify_finite.kd` | Tries every value of a small domain when the solver cannot decide |
| `verify_polynomial.kd` | Equality of sums and products of checked unsigned numbers |
| `pkg.kd` | `kuda.toml` and `kuda.lock`: dependencies, cycles, capability ceilings and digests |

### Tools on source files

| File | What it does |
|---|---|
| `fmt.kd` | `kuda fmt` |
| `doc.kd` | `kuda doc` |
| `entity.kd` | `kuda entity`: the names, digests and capabilities of declarations |
| `merge.kd` | `kuda merge` and `kuda merge-driver` |
| `test_runner.kd` | Finds `test` and `verify` blocks |
| `lsp.kd` | Replies of the language server |
| `lsp_names.kd` | Its replies about names: definition, references, rename, completion and hover |
| `names.kd` | What each name in a package stands for, and the types of values |
| `mcp.kd` | Replies of the agent server |
| `kdm_tools.kd` | Kuda Markup (`.kdm`) in `lint`, `fmt`, `web-build` and the editor and agent servers |
| `cli_main.kd` | The commands that work on one file, and the entry point of the package `kudac` |

### Generate code for a single file

`build --target=wasm32`, `gopkg`, `ptx` and `browser`, and the single-file driver of `--target=native`, use these files.

| File | What it does |
|---|---|
| `ir.kd` | Tables of the intermediate form of this path, and passes over them |
| `mir_core.kd` | Shared MIR opcode catalog, comparison relation codes, and pure integer / IEEE-754 folding helpers used by `kudac` and `kudac/standalone` |
| `lower.kd` | Syntax tree to that form |
| `wasm_link.kd` | Several packages in one WebAssembly module |
| `emit_wasm32.kd` | WebAssembly |
| `emit_browser.kd` | JavaScript for `x.browser`, directly from the syntax tree |
| `emit_gopkg.kd` | A Go package |
| `emit_gopkg_asm.kd` | Its assembly for amd64 and arm64 |
| `emit_gopkg_mir_amd64.kd` | Assembly for amd64 from any function over whole numbers and slices that calls no other |
| `emit_ptx.kd` | PTX for NVIDIA GPUs, directly from the syntax tree |
| `emit_native.kd` | Machine code of the single-file driver |
| `native_machine.kd` | Its instructions for amd64 and arm64 |
| `native_number.kd` | Its numbers and conversions |
| `native_image.kd` | Its program file |
| `ir_types_test.kd` | Test of the type tables |

## The native compiler

### Commands

| File | What it does |
|---|---|
| `standalone/packages.kd` | `main` of `kuda`, and the loader of packages, imports and scripts |
| `standalone/commands.kd` | List of commands, their usage and their flags |
| `standalone/tools.kd` | `get`, `api`, `idioms`, `init`, `new`, `explain`, `explain-error`, `doctor` and `web-build` |
| `standalone/check.kd` | `check` and `verify` on a package: the checker, then the native compiler in memory |
| `standalone/merge.kd` | `kuda merge --check` on the package of the merged file |
| `standalone/lock.kd` | `kuda lock` and `kuda audit` |
| `standalone/report.kd` | Error messages of the loader and the native compiler |
| `standalone/deprecated.kd` | Deprecated functions of imported packages |
| `standalone/serve.kd` | Input and output of `lsp` and `mcp` |
| `standalone/serve_names.kd` | Reads the files of a package for the requests about names |
| `standalone/testing.kd` | `kuda test` |
| `standalone/part.kd` | One file of a package as the argument of `test`, `verify` or `explain`: whether it needs the other files, and which ones |
| `standalone/embed.kd` | `--embed`, and reading the pages of `@mdpp_file` |
| `standalone/mdpp.kd` | `@mdpp` and `@mdpp_file`: the path rules, and the HTML as a value of the program |
| `standalone/markdown.kd`, `standalone/markdown_code.kd` | `kuda md`, and the calls into `std.mdpp`, which turns Markdown into HTML and colours code |
| `standalone/markdown_text.kd` | Empty. Its code is in `stdlib/mdpp/inline.kd` |
| `standalone/highlight.kd` | `kuda highlight` |
| `standalone/markup.kd` | Compiles Kuda Markup (`.kdm`) to Kuda, with the checks `KD6000` to `KD6010` |
| `standalone/host.kd` | Embedded library, and reading source files |
| `standalone/output.kd` | Replaces output files after a complete build |
| `standalone/cache.kd` | The build cache: its key and its files |
| `standalone/get.kd` | Starts the program that downloads modules |
| `standalone/get/main.kd` | That program. It is separate because the compiler has no right to use the network |
| `standalone/fetch.kd` | A trial command for `std.https` that `kuda help` does not list |
| `standalone/fetch/main.kd` | The program behind it |
| `standalone/font.kd` | Starts the program of `kuda font` |
| `standalone/font/main.kd` | That program |
| `standalone/generator/generate.kd` | `kuda grammar`: parser states from grammar rules |
| `standalone/generator/generate_lex.kd` | Its lexer rows |
| `standalone/generator/generate_blob.kd` | Its output file |

### Tokens, declarations and types

| File | What it does |
|---|---|
| `standalone/scan.kd` | Tokens, string literals and the fields of format texts |
| `standalone/format.kd` | Formats in the fields of a text, `format(out, ...)`, and the texts of `panic` and `assert` |
| `standalone/decimal.kd` | Float literals, computed with whole numbers |
| `standalone/index.kd` | Declarations, constants, and which functions the program reaches |
| `standalone/types.kd` | Type table and layouts |
| `standalone/tuple.kd` | Tuples |
| `standalone/callable.kd` | Function types |
| `standalone/constants.kd` | Const parameters and array lengths |
| `standalone/tables.kd` | Array literals as the first value of package constants and variables |
| `standalone/infer.kd` | Type arguments of generic functions |
| `standalone/traits.kd` | Traits, `impl` blocks and type aliases |
| `standalone/methods.kd` | What a block gives beyond its trait: `impl` without a trait, default methods, functions without `self`, and the bounds `Eq` and `Ord` |
| `standalone/enum.kd` | Enums without data |
| `standalone/union.kd` | Enums with data, and generic enums |
| `standalone/match.kd` | `match`: patterns, conditions and the value of an arm |
| `standalone/errors.kd` | Typed errors |
| `standalone/derive.kd` | Codecs of `@derive` |
| `standalone/access.kd` | Which places can be written |
| `standalone/truth.kd` | Refuses an operator between a `bool` and a number |
| `standalone/authority.kd` | Capabilities of `main` against everything that the program reaches |
| `standalone/protocol.kd` | Protocols of handles and permits along the control flow |
| `standalone/protocol_schedule.kd` | The same for tasks that run together |
| `standalone/realtime.kd` | `@realtime`: stack, arena memory and blocking calls |
| `standalone/constant_time.kd` | `@constant_time`: checks the machine code of each such function |

### Statements and expressions to machine code

| File | What it does |
|---|---|
| `standalone/statement.kd` | Statements and whole functions |
| `standalone/expression.kd` | Expressions |
| `standalone/calls.kd` | Calls, built-in functions and `print` |
| `standalone/through.kd` | Calls through a function value, and what the other checks say about them |
| `standalone/closure.kd` | Closures |
| `standalone/convention.kd` | Where arguments and results travel |
| `standalone/expand.kd` | Small functions built in place of a call |
| `standalone/operand.kd` | Values that have no instruction yet |
| `standalone/sequence.kd` | Index, slice and element access |
| `standalone/numeric.kd` | Number operators and conversions |
| `standalone/operators.kd` | `<` on texts and `%` on floats |
| `standalone/lanes.kd` | `Vec` and `Mask` |
| `standalone/vector.kd` | Loops that handle 16 bytes in one step |
| `standalone/parallel.kd` | `par`, `chan` and `alt` on amd64 |
| `standalone/scheduler.kd` | Whether a program needs the scheduler because of a library |
| `standalone/bounds.kd` | Index and division checks that cannot fail |
| `standalone/registers.kd` | Which locals live in registers |
| `standalone/stack.kd` | Largest stack of a call chain |
| `standalone/banks.kd` | `@banked` variables |
| `standalone/profile.kd` | `--pgo` |

### Processors and platforms

| File | What it does |
|---|---|
| `standalone/machine.kd` | Instructions of amd64, and the layout of a Linux program file |
| `standalone/linux.kd` | Runtime operations and failed checks on Linux/amd64 |
| `standalone/literals.kd` | Table of string literals |
| `standalone/arm64.kd` | Instructions that Linux and macOS on arm64 share |
| `standalone/arm64_operand.kd` | Pending values, locals and frames on arm64 |
| `standalone/arm64_image.kd` | Texts, messages and system calls in an arm64 program |
| `standalone/arm64_vector.kd` | Steps of `vector.kd` for arm64 |
| `standalone/arm64_parallel.kd` | Tasks on arm64 |
| `standalone/darwin.kd` | Choice of the platform, and the entry of a macOS program |
| `standalone/darwin_parallel.kd` | Tasks on macOS |
| `standalone/libsystem.kd` | Calls into the system library of macOS |
| `standalone/macho.kd` | Program file and signature for macOS and iOS |
| `standalone/ios.kd` | Functions of UIKit that the iOS runtime calls |
| `standalone/windows.kd` | Calls into Windows, and the Windows program file |
| `standalone/windows_parallel.kd` | Tasks on Windows |

### The intermediate form MIR

| File | What it does |
|---|---|
| `standalone/mir.kd` | Data model, and the order of the steps |
| `standalone/mir_build.kd` | Statements to MIR |
| `standalone/mir_expr.kd` | Expressions to MIR |
| `standalone/mir_call.kd` | Calls and matches to MIR |
| `standalone/mir_format.kd` | Texts with formats to MIR |
| `standalone/mir_ssa.kd` | Variables to values that are written once |
| `standalone/mir_verify.kd` | Rules of the form, for `--mir=verify` |
| `standalone/mir_opt.kd` | Passes |
| `standalone/mir_loops.kd` | Passes over branches and loops |
| `standalone/mir_alloc.kd` | Registers |
| `standalone/mir_emit.kd` | Machine code: the part that both processors share |
| `standalone/mir_amd64.kd` | Its instructions for amd64 |
| `standalone/mir_arm64.kd` | Its instructions for arm64 |
| `standalone/mir_print.kd` | `--mir=print` |
| `standalone/mir_read.kd` | `--mir=check:FILE` |

### Options that add to a program or report on it

| File | What it does |
|---|---|
| `standalone/facts.kd` | `--facts`, `kuda facts` and `@assert_fact` |
| `standalone/schema.kd` | `kuda facts --schema` |
| `standalone/counts.kd` | `--instrument=counts` |
| `standalone/pprof.kd` | `--pprof` |
| `standalone/seal.kd` | `--seal` |
| `standalone/cell.kd` | `kuda cell-run` |
| `standalone/uring.kd` | `--io=uring` |
| `standalone/tape.kd` | `--tape`: one gate for all system calls |
| `standalone/tape_arm64.kd` | The same for arm64 |
| `standalone/tape_env.kd` | Which environment variables a tape keeps, and `--tape-env` |
| `standalone/where.kd` | Positions in the source for a replay |
| `standalone/tapefile.kd` | `kuda tape list` and `kuda tape diff` |

### Selena shaders

`standalone/selena_driver.kd` handles `kuda selena` and `kuda build` of a `.sel` file. These files make the page of `--target=webgpu`:

| File | What it does |
|---|---|
| `standalone/asset_webgpu.kd` | The HTML page, with the shaders, assets and meshes in it |
| `standalone/webgpu_motion.kd` | Checks the WebAssembly module of `--motion` |
| `standalone/webgpu_pages.kd` | `--pages` and `--stream-pages`: parts of a mesh that load on demand |
| `standalone/webgpu_texture.kd` | Texture files and depth maps |

The other files are a package of their own:

| File | What it does |
|---|---|
| `standalone/selena/tokens.kd` | Tokens |
| `standalone/selena/discovery.kd` | Finds the shaders in a file |
| `standalone/selena/selection.kd` | Picks one material and those that it extends |
| `standalone/selena/parameters.kd` | Fields and their layout |
| `standalone/selena/bindings.kd` | Alignment and size in WGSL |
| `standalone/selena/expressions.kd` | Expressions |
| `standalone/selena/functions.kd` | Built-in functions |
| `standalone/selena/values.kd` | Constants, colors and local arrays |
| `standalone/selena/textures.kd` | Textures and samplers |
| `standalone/selena/stages.kd` | Compute blocks |
| `standalone/selena/compute_helpers.kd` | Helper functions that read arrays of the kernel |
| `standalone/selena/shader.kd` | Compute kernels |
| `standalone/selena/materials.kd` | Materials |
| `standalone/selena/surface.kd` | Lighting |
| `standalone/selena/points.kd` | Points |
| `standalone/selena/feedback.kd` | Passes that read the last result |
| `standalone/selena/queries.kd` | Ray queries |
| `standalone/selena/fibers.kd`, `standalone/selena/fiberbind.kd` | Hair and fibers |
| `standalone/selena/fractal.kd` | Fractal noise |
| `standalone/selena/volume.kd` | Volumes |
| `standalone/selena/ggx.kd` | Reflection of brushed, polished and rough metal |
| `standalone/selena/pbr.kd` | Clearcoat, Fresnel rim, sheen, light from the surroundings and the AgX tone curve |
| `standalone/selena/color.kd` | Color spaces and the other tone curves |
| `standalone/selena/post.kd` | Bloom, color grading, dithering and other effects on a finished image |
| `standalone/selena/sampling.kd` | Sobol samples, and random points on disks, spheres, cones and hemispheres |
| `standalone/selena/rayframe.kd` | Points on a triangle, safe origins for the next ray, camera rays and refraction |
| `standalone/selena/outputs.kd` | Color and depth outputs |
| `standalone/selena/plan.kd` | The JSON plan of the bindings |
| `standalone/selena/translate.kd` | Entry point: source to WGSL and Metal |
| `standalone/selena/graph.kd` | Parser of a pass graph |
| `standalone/selena/graph_link.kd` | Entry point for a graph: finds its shaders and links them |
| `standalone/selena/graph_shader.kd` | Compares the bindings of each shader with the graph |
| `standalone/selena/graph_schedule.kd` | Order of the passes, and which targets share memory |
| `standalone/selena/graph_budget.kd` | Limits on memory and commands |
| `standalone/selena/graph_plan.kd` | The JSON plan of the graph |
| `standalone/selena/graph_indirect.kd` | The compute shader that checks indirect draws |
| `standalone/selena/graph_native.kd` | A graph with its Metal shaders, for a program that runs it |
| `standalone/selena/paging.kd`, `standalone/selena/page_data.kd` | Files of mesh parts that load on demand. `page_data.kd` also runs in the page, as WebAssembly |
| `standalone/selena/checks.kd` | Tests that `kuda selena --self-test` runs |
| `standalone/selena/bitops_test.kd`, `standalone/selena/color_test.kd`, `standalone/selena/dispatch_test.kd`, `standalone/selena/expressions_test.kd`, `standalone/selena/fractal_test.kd`, `standalone/selena/ggx_test.kd`, `standalone/selena/pbr_test.kd`, `standalone/selena/post_test.kd`, `standalone/selena/queries_test.kd`, `standalone/selena/rayframe_test.kd`, `standalone/selena/sampling_test.kd`, `standalone/selena/volume_test.kd` | Tests of shaders |
| `standalone/selena/graph_test.kd`, `standalone/selena/graph_budget_test.kd`, `standalone/selena/graph_indirect_test.kd`, `standalone/selena/graph_native_test.kd`, `standalone/selena/graph_schedule_test.kd`, `standalone/selena/graph_shader_test.kd`, `standalone/selena/paging_test.kd` | Tests of graphs |

## The runtime

The compiler carries these files and puts the parts that a program uses into it. The Linux scheduler and network are in `emit/native/linux.kd`, outside this folder.

| File | What it does |
|---|---|
| `standalone/runtime/system.kd` | Files, clocks, environment and standard streams |
| `standalone/runtime/process.kd` | Child processes, and some functions of `str` |
| `standalone/runtime/channel.kd` | Channels |
| `standalone/runtime/cell.kd` | Namespaces and Landlock for `kuda cell-run` |
| `standalone/runtime/math_str.kd` | `math`, `str` and `cancel` |
| `standalone/runtime/format.kd` | Formats of printed fields, and `format(out, ...)` |
| `standalone/runtime/operators.kd` | The order of two texts, and the remainder of two floats |
| `standalone/runtime/math_angles.kd` | Sine, cosine, tangent, their inverse functions and `exp` for native programs and WebAssembly |
| `standalone/runtime/derive_json.kd` | Helpers of the JSON codecs |
| `standalone/runtime/derive_xml.kd` | Helpers of the XML codecs |
| `standalone/runtime/darwin.kd` | The functions of `system.kd` that differ on macOS |
| `standalone/runtime/darwin_tasks.kd` | The scheduler on macOS |
| `standalone/runtime/darwin_net.kd` | The network on macOS |
| `standalone/runtime/darwin_metal.kd` | Runs a Selena compute shader with Metal on macOS |
| `standalone/runtime/darwin_graph.kd` | Runs one frame of a Selena pass graph with Metal |
| `standalone/runtime/darwin_graph_decode.kd` | Reads the description of the graph |
| `standalone/runtime/darwin_graph_resources.kd`, `standalone/runtime/darwin_graph_pipeline.kd` | Its buffers and textures, and its pipelines and samplers |
| `standalone/runtime/darwin_graph_encode.kd` | The compute and draw passes of a frame |
| `standalone/runtime/darwin_graph_indirect.kd` | Checks indirect draws before they run |
| `standalone/runtime/darwin_graph_live.kd`, `standalone/runtime/darwin_graph_frames.kd` | A graph that stays open: its session, and the frames in flight |
| `standalone/runtime/darwin_graph_window.kd` | The window of a live graph |
| `standalone/runtime/ios.kd` | Window, touch and frames on iOS |
| `standalone/runtime/ios_net.kd` | Datagrams on iOS |
| `standalone/runtime/windows.kd` | The functions of `system.kd` that differ on Windows |
| `standalone/runtime/windows_net.kd` | The network on Windows |
| `standalone/runtime/windows_tasks.kd` | The scheduler on Windows, and the network in a program with tasks |
| `standalone/runtime/uring.kd` | The scheduler and the network with `--io=uring` |
| `standalone/runtime/uring_files.kd` | Files with `--io=uring` |
| `standalone/runtime/tape.kd` | Records and plays a tape |
| `standalone/runtime/tape_turns.kd` | Order of the tasks in a tape build |
| `standalone/runtime/tape_system.kd` | System calls of a tape build for arm64 |
| `standalone/runtime/tape_where.kd` | Positions, callers and locals in a replay |
| `standalone/runtime/pprof.kd` | Sampling and the profile file of `--pprof` |

Four more files are part of the compiler only:

| File | What it does |
|---|---|
| `standalone/runtime/modules.kd` | Finds modules for the loader and reads manifests |
| `standalone/runtime/grammar.kd` | Loads the parser table, and runs the checker and the linter on a package |
| `standalone/runtime/serve.kd` | Calls the language and agent servers |
| `standalone/runtime/output.kd` | Operations that only the compiler needs: files of a build, its own image, large memory pages |

`standalone/runtime/get.kd` belongs to the program of `kuda get`.

## Suites

Each suite is a program in `scripts/`. The first comment of most suites says what they test, what they take and which tools they need.

| You changed | Run |
|---|---|
| Checker, or what `check` and `build` accept | `test_kudac_verdict.kd`, `test_kudac_wave5_lang.kd`, `test_kudac_errors.kd`, `test_kudac_derive.kd` |
| Borrows: overlapping views, and views that outlive their storage | `test_kudac_borrow.kd` |
| Enums and `match`, tuples, function values, generic code and methods, formats, constants | `test_kudac_enum.kd`, `test_kudac_tuple.kd`, `test_kudac_funcval.kd`, `test_kudac_generic.kd`, `test_kudac_format.kd`, `test_kudac_const.kd` |
| Command line | `test_kudac_cli.kd`, `test_kudac_cache.kd`, `test_kudac_tools.kd`, `test_kudac_capacity.kd`, `test_kudac_lock.kd`, `test_kuda_lock_multipkg.kd`, `test_mll_directory.kd` |
| Formatter | `test_kudac_fmt.kd` |
| Markdown pages (`@mdpp`, `@mdpp_file`) | `test_kudac_mdpp.kd` |
| Kuda Markup (`.kdm`) | `test_kudac_markup.kd`, `test_kudac_kdm_tools.kd` |
| Editor and agent servers | `test_kudac_native_serve.kd` |
| Code for amd64 | `test_kudac_codegen.kd`, `test_kudac_vector.kd`, `test_kudac_proof_fuzz.kd`, `test_kudac_native_io.kd`, `test_kudac_native_v011.kd` |
| Code for arm64 | `test_kudac_arm64.kd` |
| macOS, Windows | `test_kudac_darwin.kd`, `test_kudac_darwin_tasks.kd`, `test_kudac_windows.kd` |
| Browser target | `test_kudac_browser.kd` |
| WebAssembly target | `test_kudac_wasm_methods.kd` |
| Go target | `test_kudac_gopkg.kd` |
| WebGPU pages | `test_kudac_webgpu.kd`, `test_kudac_webgpu_texture.kd` |
| Generators of GPU kernels (`scripts/ptx_*.kd`) | `test_ptx_decode.kd`, `test_ptx_packed.kd`, `test_ptx_prefill.kd`, `test_ptx_projection.kd` |
| MIR | `test_kudac_mir.kd`, `test_kudac_mir_opt.kd` |
| Facts, `@realtime`, `@constant_time`, profiles | `test_kudac_facts.kd`, `test_kudac_realtime.kd`, `test_kudac_constant_time.kd`, `test_kudac_pprof.kd` |
| Seal and sandbox | `test_kudac_seal.kd`, `test_kudac_cell.kd` |
| Private namespaces (`rfork`, `bind`) | `test_kudac_namespace.kd` |
| Child processes and Unix sockets | `test_native_proc_unix_cell.kd` |
| Tape | `test_kudac_tape.kd`, `test_kudac_where.kd`, `test_kudac_tape_cross.kd` |
| Scheduler and network | `test_kudac_net_wakeup.kd`, `test_kudac_uring.kd` |
| Libraries | `test_kudac_stdlib.kd`, `test_kudac_collections.kd`, `test_kudac_space.kd`, `test_kudac_tls.kd`, `test_kudac_archive.kd`, `test_kudac_font.kd`, `test_kudac_math3d.kd`, `test_kudac_pqc.kd`, `test_kudac_mldsa.kd`, `test_std_plan9.kd`, `test_sci_remainders.kd`, `test_http_client_and_cell_limit.kd`, `test_stdlib_ergonomics.kd`, `test_stdlib_env_fs_http.kd`, `test_stdlib_fs_https.kd`, `test_stdlib_hex_fs_http.kd`, `test_stdlib_url_http_mode.kd`, `test_stdlib_uuid_fs_http.kd` |
| Faults that v0.13.0 and v0.14.0 fixed | `test_v013_fixes.kd`, `test_v014_fixes.kd` |

`kuda run scripts/run_suites.kd -- <path-to-kuda>` runs the suites of a release at the same time. The list is in that script. Name one or more suites after the compiler to run only those.

`kuda run scripts/check_policy.kd` checks that a branch adds no Go file, no Makefile and no shell script. It needs a Git checkout with `origin/main`.
