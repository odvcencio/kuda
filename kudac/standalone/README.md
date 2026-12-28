# Rebuild Kuda with the standalone Linux compiler

Run these commands from the extracted Linux/amd64 bundle. Choose new
output names. Native builds create executables exclusively. Use a fresh
output path for each build.

```sh
sha256sum -c SHA256SUMS
./bin/kuda version
./bin/kuda build -o ./rebuilt kudac/standalone
cmp bin/kuda rebuilt
./rebuilt build --bundle kudac/standalone/native.libs -o ./next kudac/standalone
cmp rebuilt next
```

The first build uses the Kuda library sources embedded in the ELF. The
second reads those sources from disk. The manifest names the compiler
modules, runtime and library sources. The seed carries the raw parser
table forward only when the grammar binary matches byte for byte. Use
the second form after editing the runtime or standard library. Manifest paths are relative to the working
directory. Only use a trusted library manifest. It defines the private
Linux runtime and its system call interface.

## Check a package and inspect a file

~~~sh
./bin/kuda check --json kudac/standalone
./bin/kuda check --json kudac/standalone/scan.kd
./bin/kuda verify --json kudac/standalone/scan.kd
./bin/kuda targets
~~~

A directory check parses each file separately, requires one package name
and checks declarations together in filename order. It skips test files.
The normalized package must fit in 256 KiB. The same directory form
works for `verify`. Its JSON `sources` array maps contract offsets to
files. Subtract the last `start` at or below the offset to get the byte
position in that file. Check each imported package
separately. For a single file, the CLI also accepts `lint`, `fmt`,
`doc`, `test` and `verify`. Contract offsets are zero-based byte offsets in
the original file. A single-file check may need a type declared by a sibling.

The bounds and division probes try zero-valued arguments and empty slices.
They follow short-circuit operators, guards and direct calls that propagate
an entry length check with `?`. An assertion that stops this input increments
`assertion_exits` in JSON. It still traps at runtime. An empty list of
counterexamples does not establish safety for every input.

Use `build -o OUTPUT INPUT` for the package compiler. The single-file
driver takes positional paths, for example
`build --target=native --platform=linux/arm64 input.kd output`. It
has different runtime and language coverage. The package compiler
builds the compiler itself and DeltaDB on Linux/amd64.

Native package builds run the checker on the loaded files for each
local package before code generation. The same 256 KiB normalized source
limit applies per package. The checker diagnoses unresolved direct calls,
argument counts for named functions, duplicate fields and simple
overlapping borrows. For state machines it checks the initial state,
transition names, reachability and nonterminal states with no outgoing
edges. Call targets in other packages, type inference, aliases and
indirect calls still need deeper analysis.

The checker, verifier and package build share two safety checks. KD3006
compares literal arena capacities and nested parallel groups with the
declared limits. KD3007 detects conflicting direct access to a captured
name across branches, including mixed atomic and ordinary access. These
checks do not establish race freedom through aliases or function calls.
An arena with an unevaluated capacity fails a declared arena budget.

## Check a manifest

Run `./bin/kuda pkg path/to/project` to inspect a package. The Linux
driver scans regular Kuda sources under `src` when present, or the package
root otherwise. It skips hidden directories, nested projects and test
files. A native package build checks the declared capabilities of its
inputs, including local imports, before writing the executable. An
explicit empty `allow` list denies every capability. Unknown requests
cannot use a process-execution grant.

When `kuda.lock` is present the driver checks the manifest and the recorded
source digests. An unlisted compiler input fails with KD5010. The current
lock format supports package-local basenames. Dependency enumeration,
custom capability paths and full workspace policy still have limits.

## Build DeltaDB

Point `db` at a DeltaDB checkout. Its package directories and `kuda.toml`
must be present. The new server owns its test data under the empty
directory created below.

```sh
db=../deltadb
./next build --target=native -o ./deltadbd "$db/cmd/deltadbd"
./deltadbd --self-check --data "$(mktemp -d)"
```

The standalone compiler reads Kuda files, resolves imports, checks and
lowers reachable functions, and writes an x86-64 ELF directly. It uses
Linux system calls. The compiler and server need no Go installation, C
toolchain, external assembler, linker, shared libraries or source cache.

## Verify the bootstrap in isolation

The optional Kuda verifier needs standard Linux command-line
utilities, `readelf` and Bubblewrap with unprivileged namespaces enabled.
These tools run outside the compiler. Choose a new output directory.

```sh
./bin/kuda build -o ./verify scripts/selfhost_native.kd
./verify ./bin/kuda ./proof "$db"
```

Omit the final argument to check just the compiler. Each compiler invocation
in the rebuild runs with an empty environment and no network. The only
inputs mounted are one ELF and read-only source files. The verifier
compares successive builds, changes the compiler version in a test input,
runs a concurrent file-write test and checks diagnostics. With DeltaDB it
also compares the two server executables. Run the live protocol suite
separately with Python.

```sh
python3 "$db/tests/e2e_live_test.py" --binary ./proof/serverB/program
```

## Package a verified compiler

Run the following from a clean Kuda checkout with the preview compiler
on your path. The destination must be new. The packager runs the verifier,
includes the Git revision, and rebuilds from the packaged sources. It
runs the native I/O and language tests from the bundle before creating
the archive. Install `qemu-aarch64` to run the ARM64 fixtures as well.
Without it, the tests still check the ARM64 executable headers.

```sh
kuda build -o "$TMPDIR/package-native" scripts/package_selfhost_native.kd
"$TMPDIR/package-native" "$(command -v kuda)" ./dist/standalone
```

Use a seed that includes the command driver and parser tables. An older
preview that only supports builds cannot supply these resources.

## Scope and trust

This preview runs on Linux/amd64. The initial
seed was bootstrapped with the earlier Go-based Kuda native compiler.
The parser tables came from the earlier bootstrap driver. Rebuilding
from the packaged sources requires only the supplied compiler ELF. A fixed
point establishes reproducibility for the given seed. Verify the seed's
provenance independently before trusting it.

Use trusted programs. This compiler implements the language subset used
by its own sources and the DeltaDB server. It checks access to runtime
operations against the entry function and implements bounds checks,
thread counts and scoped disk-write limits. It lacks complete
workspace policy enforcement, complete borrow and race analysis, formal
verification, diagnostic coverage and editor tools. Unsupported syntax
can fail or compile differently. The full compiler's release checks still
apply.

The loader orders regular `.kd` files by name and skips `*_test.kd` in
directories. Pass a test program explicitly to build it. Imports resolve
by their final package name. The bundled modules include `std.text`,
`std.crypto`, `std.sort` and `x.turboquant`. The native scheduler has
128 fiber slots including the entry fiber. Buffered scalar channels
accept capacities of 1 through 256. The supported `alt` form is a single
timeout arm.
