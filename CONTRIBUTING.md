# Contributing to Kuda

This page is for people who change the compiler, the library or the docs in this repository. It says what you need, how to build and test a change, and which rules every change follows. [AGENTS.md](AGENTS.md) holds the same rules in more detail.

## What you need

- A Linux/amd64 machine and Git.
- A `kuda` binary. The [README](README.md) says how to install one. The compiler is written in Kuda, so it takes a compiler to build the compiler.

Nothing else is needed to build and check the compiler. Some test suites use more tools, for example Bubblewrap, or QEMU for Linux/arm64 programs. The comment at the top of most suites in `scripts/` says what they use.

## Build and check a change

Run these from the top folder of a checkout. `KUDA_BIN` must be an absolute path.

1. Point `KUDA_BIN` at a compiler that you trust.

   ```sh
   export KUDA_BIN="$(command -v kuda)"
   ```

2. Build the compiler from your sources. This compiles it twice, compares the two results byte for byte, and writes `dist/kuda`.

   ```sh
   "$KUDA_BIN" run build.kd -- build
   ```

   The task compiles the compiler with `KUDA_BIN` and again with the result, and compares the two. If `KUDA_BIN` is another version, such as the newest release, it compiles a third time and compares the last two. `compiler rebuild mismatch` means that your change makes the compiler write other bytes each time.

3. Check each file and package that you changed.

   ```sh
   dist/kuda fmt --check stdlib/text.kd
   dist/kuda check kudac/standalone
   ```

4. Run the suites that cover the change. Most suites in `scripts/` take the path of the compiler to test.

   ```sh
   dist/kuda run scripts/test_kudac_cli.kd -- "$PWD/dist/kuda"
   ```

   To run all suites of a release, start them together. Each one gets a private `/tmp`, so they do not disturb each other:

   ```sh
   dist/kuda run scripts/run_suites.kd -- "$PWD/dist/kuda" --out="$PWD/dist/suites"
   ```

5. Check the repository rules against the branch that you will merge into. The last line must start with `check_policy: PASS`.

   ```sh
   dist/kuda run scripts/check_policy.kd -- origin/main
   ```

If you changed the compiler or its runtime, also run the isolated rebuild. It needs Bubblewrap.

```sh
KUDA_BIN="$PWD/dist/kuda" dist/kuda run build.kd -- bootstrap
```

`kuda run build.kd -- help` lists the other tasks. The [self-hosting guide](docs/SELF_HOSTING.md#which-check-should-i-run) shows how to test a single build while editing and [why the isolated check compares stages 2, 3 and 4](docs/SELF_HOSTING.md#why-four-stages).

### Run the suites together

`scripts/run_suites.kd` prints one line for each suite, the first five `FAIL` lines of a suite that has some, and a last line with the total time. The status is 1 if a suite failed.

```text
suite test_kudac_cell: rc=0 pass=66 fail=0 in 2 s
```

| Argument | Meaning |
| --- | --- |
| `<compiler>` | The compiler to test. It must have `rfork`, so it is newer than v0.20.0 |
| `--jobs=N` | How many suites run at once. Without it: one for each processor, at most 8 |
| `--out=<folder>` | A new folder for the output of each suite, `<folder>/<suite>.out`, and for its `/tmp`, `<folder>/tmp/<suite>`. Without it: a folder in `TMPDIR` or `/tmp`, which stays there |
| names, such as `test_kudac_cli` | Run only these suites |

The script needs user namespaces of the Linux kernel. If the kernel refuses them, the script says so and runs one suite after another. The list of the suites is in the script, and `scripts/package_selfhost_native.kd` uses the same list. When you add a suite, add its name there, and its file to the list in the packager.

### Which suite covers what

| You changed | Start with |
| --- | --- |
| Rules of the checker | `test_kudac_verdict.kd`, `test_kudac_errors.kd` |
| The code generator | `test_kudac_codegen.kd`, `test_kudac_vector.kd`, `test_kudac_mir.kd`, `test_kudac_mir_opt.kd` |
| Commands and flags | `test_kudac_cli.kd`, `test_kudac_tools.kd` |
| The build cache, or anything that a program depends on | `test_kudac_cache.kd` |
| The formatter | `test_kudac_fmt.kd` |
| The editor and agent servers | `test_kudac_native_serve.kd` |
| `std` modules | `test_kudac_stdlib.kd`, `test_kudac_collections.kd`, `test_kudac_tls.kd` |
| Seals, the sandbox and private namespaces | `test_kudac_seal.kd`, `test_kudac_cell.kd`, `test_kudac_namespace.kd` |
| Tasks, channels and the network | `test_kudac_net_wakeup.kd`, `test_kudac_uring.kd` |
| Another platform | `test_kudac_arm64.kd`, `test_kudac_darwin.kd`, `test_kudac_windows.kd` |
| Kuda Markup (`.kdm`) | `test_kudac_markup.kd`, `test_kudac_kdm_tools.kd` |

[The map of the compiler](kudac/README.md#suites) lists the other suites.

## Rules for every change

1. **Kuda only.** Write implementations and benchmarks in Kuda. The policy check rejects new Go, C, header and assembly files (`.go`, `.c`, `.h`, `.s`, `.S`, `.asm`), Makefiles and shell scripts. Automation goes into `build.kd` and `scripts/*.kd`.
2. **No host paths.** Commit no home folder, temporary path or machine name. Find tools through environment variables or `PATH`.
3. **Document each error code.** A new `KDxxxx` code needs an entry in the catalogue in `kudac/standalone/tools.kd`, so that `kuda explain-error` can describe it.
4. **No build output.** Keep programs, images, shaders, `.kuda/` and `node_modules` out of Git.
5. **Keep the security checks.** Do not widen a capability list or weaken a check to make a test pass.
6. **Update the docs.** Change the pages under `docs/`, the READMEs and `CHANGELOG.md` together with the code.
7. **The newest release builds the compiler.** Step 2 of "Build and check a change" must work when `KUDA_BIN` is the `kuda` of the newest release. Do not use a language form in the compiler's own source (`kudac/`, and the files that it compiles from `stdlib/`, `x/` and `emit/`) before a release has it.

Code style is in [Idiomatic Kuda](docs/IDIOMATIC_KUDA.md); `kuda idioms` prints it.

## Open a pull request

The [pull request template](.github/pull_request_template.md) asks what changed and why, which rules and platforms it touches, which commands you ran with their results, and what you did not verify. Its checklist names the checks above. Section 5 of [AGENTS.md](AGENTS.md) says how `buckley pr` fills it in.

To report a vulnerability, follow [SECURITY.md](SECURITY.md) and do not open a pull request or an issue.
