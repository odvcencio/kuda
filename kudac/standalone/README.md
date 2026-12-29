# Rebuild Kuda with the standalone Linux compiler

Run these commands from the extracted Linux/amd64 or Linux/arm64 bundle.
`kuda help` lists the commands, and a build replaces an earlier output.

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
modules, runtime and library sources. The second form also regenerates
the parser tables from `grammar/kuda.rules`. Use it after editing the
grammar, runtime or standard library. Manifest paths are relative to the
working directory. Only use a trusted library manifest. It defines the private
Linux runtime and its system call interface.

## Compile a shader graph

The bundle includes Selena, a small shader graph, and its Kuda application.
Run these commands from the extracted directory. Choose a new output path
for `enamel`.

```sh
./bin/kuda check examples/selena/graph/scene.sel
./bin/kuda build -o enamel examples/selena/graph/scene.sel
./bin/kuda run examples/selena/graph
```

The build writes WGSL, Metal, and a schedule for compute, indirect mesh
drawing and post-processing. The application uses `std.selena` to compile
the same graph in memory and print the schedule. See `docs/SELENA_GRAPHS.md`
for the input buffers, output format and memory budget.

Use `./bin/kuda run examples/selena/compile` for a single material.
The separate `examples/selena/dispatch` application runs a compute kernel
on Metal when built for Apple Silicon.

## Get help

`kuda help`, `kuda --help` and `kuda -h` print one line for each command and
exit with status 0. `kuda` alone prints the same list on standard error and
exits with status 2. `kuda help build` and `kuda build --help` print the usage
of one command.

A wrong command line exits with status 2 and names the word that is wrong:

~~~text
$ ./bin/kuda biuld
kuda: unknown command "biuld"
did you mean "build"?
run "kuda help" for the list
$ ./bin/kuda lint --arch calc.kd
kuda: unknown flag "--arch" for "kuda lint"
usage: kuda lint [--strict] [--json] <file.kd>
~~~

The last group of the list holds four commands that only the older compiler,
written in Go, has: `fix`, `miri`, `mod` and `verify-receipt`.
That compiler is retired. Its source is at the tag `bootstrap-go-archive`, and
v0.15.1 is its last release. This program does not have these commands. It says
so, exits with status 2, and never starts another program for them:

~~~text
$ ./bin/kuda mod
kuda: the command "mod" needs the Go-based compiler, which is a separate program
that compiler is retired; its last release has it: go install github.com/odvcencio/kuda/cmd/kuda@v0.15.1
then start it by its own path: this program does not start it for you
~~~

Ten more commands of the older compiler have no successor: `acid`, `bootstrap`,
`emit-c23-parser`, `eval`, `highlight`, `k8s`, `md`, `pprof`, `resume` and
`task`. This program treats them as any other unknown command. To read a profile
that `--cpuprofile` wrote, use `go tool pprof`.

`check`, `verify`, `build` and `run` accept `--no-cache` and do nothing with
it, because this compiler has no cache. The flag lets one script serve both
compilers.

## Compile arithmetic for NVIDIA GPUs

Run `kuda build --target=ptx maps.kd maps.ptx`. The compiler emits PTX 6.5
for `sm_75` and later. You can build the file on a machine without CUDA.
A host program loads the image through the CUDA driver.

```kuda
pkg maps

func residual(dst: []mut f32, delta: []f32) {
    par for i in 0..dst.len {
        dst[i] += delta[i]
    }
}
```

Each function becomes an entry with the same name. PTX reserves the name
`_`, so give every function a name with at least one other character.
Pass one 64-bit device
pointer per slice in declaration order, followed by **one** unsigned 32-bit
element count shared by every slice. For `residual`, pass `dst`, `delta` and
the count. Provide disjoint buffers of that length, aligned to the size of each element.
Use a one-dimensional grid of one-dimensional blocks. Launch at least
as many threads as there are elements.
Extra threads exit before loading data. Skip the launch for zero elements.

Use one to sixteen `f32` or `u16` slices with exactly one mutable slice. Each function
must contain one `par for` from zero up to the mutable slice's exclusive
length and one assignment to its current element. The expression may read
the same index of any slice, including the destination. Combine those reads
with parentheses and `+`, `-`, `*` or `/`. For an `f32` destination, `+=`,
`-=`, `*=` and `/=` produce the same PTX as the expanded assignments.
Operators round individually to
nearest, ties to even. Expressions can have up to 32 levels, including
parentheses and the leaf read. Other statements, attributes, types and
index expressions fail the build. A failed build preserves the previous
output even when earlier functions compiled successfully.

### Reuse a value within a lane

```kuda
pkg maps

func gate(x: []f32, dst: []mut f32) {
    par for i in 0..dst.len {
        let t = tanh(0.5f32 * x[i])
        dst[i] = 1.0f32 - t * t
    }
}
```

Use up to 16 immutable `let name = expression` bindings before the final
assignment. Each stores one FP32 value in a register for the current lane.
A binding can read earlier bindings. Give each a distinct name that does
not shadow a parameter, the loop index, `math` or `tanh`. Use finite decimal
coefficients with the `f32` suffix. The compiler rounds them once to FP32.
The `tanh` builtin uses an approximate base-2 exponential and reciprocal
with a nonpositive exponent to avoid overflow. The example computes `tanh`
once per element.

### Use BF16 storage with FP32 arithmetic

Use `math.bf16_from_bits(u16)` to expand a BF16 word to `f32` and
`math.bf16_bits(f32)` to narrow the result to `u16`. These functions work
in native programs and PTX maps. Narrowing rounds to the nearest BF16 value,
with ties going to the even result. It keeps signed zero and infinity.
A NaN keeps its sign and high payload bits and becomes quiet.

```kuda
func add(dst: []mut u16, delta: []u16) {
    par for i in 0..dst.len {
        dst[i] = math.bf16_bits(math.bf16_from_bits(dst[i]) + math.bf16_from_bits(delta[i]))
    }
}
```

A typed argument must have the exact input type. Cast wider values explicitly.
For example, use `math.bf16_bits(x as f32)` when `x` has type `f64`.

In PTX maps, wrap each `u16` load directly in `math.bf16_from_bits` and
each `u16` store expression in `math.bf16_bits`. FP32 slices can appear
alongside packed slices. The count is in elements for both. A `u16` slice
contains two bytes per element. The target uses bit operations on SM 75
and later, so the same image works on devices without BF16 instructions.

## Build a program again

`kuda build -o app` replaces `app` if it exists. The compiler writes the new
program under another name in the same folder and renames it at the end:

- A build that fails leaves the old file as it was.
- A program can be replaced while it runs. The running copy goes on with the
  old code, and the next start runs the new code.
- The new file has mode 755, less the bits of your umask. It does not keep the
  mode or the owner of the old file.
- A symbolic link named `app` is replaced. The file that it points to stays.

`app.seal.json` and `app.facts.json` are replaced in the same way, together with
the program. They have mode 644, less the umask. A build without `--seal` or
`--facts` deletes an earlier `app.seal.json` or `app.facts.json` after the new
program is published, so stale metadata never sits beside a rebuilt output. The
positional forms, `--target=wasm32`, `gopkg`, `ptx` and `native`, replace their
output and remove stale side files too.

For numeric kernels, build a visible source directory with
`kuda build --target=wasm32 ./geometry geometry.wasm`. Each directory is one
package and can have any name. The compiler reads visible `.kd` files in lexical
order, excludes `_test.kd` files, and links dependencies before their importers.
Aliases belong to the importing file. The root package exports its functions
and optional memory. Each package must fit the numeric kernel subset.
The compiler rejects bundled standard library imports and host calls for
this target.

The build refuses an output that is a folder, a device or a pipe, and an output
that it also reads, such as a source file or `kuda.toml`:

~~~text
$ ./bin/kuda build -o calc.kd calc.kd
kuda: cannot write calc.kd: the build reads this file
~~~

These refusals exit with status 1. A compiler that is killed while it writes can
leave a file with a name such as `.kuda-build-4711` beside the output. You can
delete it.

## Run a program or rebuild from a checkout

```sh
./bin/kuda run examples/hello_cell.kd
./bin/kuda run examples/wc_script.kd -- README.md
```

The driver accepts a source file or a package directory. The first
`--` separates the input from program arguments. The standalone driver
does not consult `KUDA_STAGE0` or execute a neighboring `kuda-stage0`.
Run a separate legacy CLI explicitly for unsupported tools and targets.
`kuda help` lists the commands that need it.

In a source checkout, set `KUDA_BIN` to the absolute path of the current
compiler and run `"$KUDA_BIN" run build.kd -- build`. The build task compiles
twice from the source bundle, compares every byte and renames the second
executable to `dist/kuda` only on success. The bootstrap task runs the
isolation checks described below on Linux/amd64. The Go test, race, vet
and fuzz tasks still use the legacy toolchain.

## Run tests

`kuda test` builds the `test` blocks of one file or one package and runs
them. Save this as `calc.kd`:

~~~kuda
pkg calc

func Add(a: i32, b: i32) -> i32 { return a + b }

test "adds" { assert(Add(2, 2) == 4) }
test "is wrong" { assert(Add(2, 2) == 5) }
~~~

~~~text
$ ./bin/kuda test calc.kd
PASS adds
calc.kd:6: assertion failed: Add(2, 2) == 5
FAIL is wrong
tests=2 passed=1 failed=1
~~~

`PASS`, `FAIL` and the summary go to standard output. The cause of a failure
goes to standard error, on the line before its `FAIL`.

| Exit status | Meaning |
|---|---|
| 0 | Every test that ran passed, or there are no tests |
| 1 | A test failed, or the test program could not be started |
| 2 | The command line is wrong, or the tests do not compile |

- A test passes only if it runs to its end. A failed `assert`, an index out of
  range, a crash, an error that leaves the test through `?` or `fail`, and a
  call to `os.exit` with any status are all failures.
- Each test runs in its own process. A failure does not stop the later tests,
  and each test starts with fresh package variables. There is no time limit:
  a test that never ends stops the run.
- A test block needs no `uses` list. It can call any function of its package
  and of the packages it imports.
- The checker applies the rules for function bodies to test blocks here.
  `kuda check` and `kuda build` check only the names, types and argument
  counts in them, and do not compile them.
- Inside a test, `verify.invariant(condition, "message")` works like `assert`.
  The command does not run `verify` blocks or `func test_name()` functions, and
  prints a note when it skips some. It has no support for `expect`, suites,
  tables, properties and benchmarks, and it ignores `@skip`.

Pass a directory to test a package. The command also reads the `*_test.kd`
files in that directory, which every other command skips, so they must have
the same `pkg` name. They ship in no build, so `kuda.lock` and the capability
list in `kuda.toml` do not cover them. Tests in imported packages do not run.
The modules `std.text`, `std.crypto`, `std.sort` and `x.turboquant` are always
loaded from the compiler, so it cannot test their source files.

`build` and `run` leave `test` and `verify` blocks out of the program.

`kuda test --list calc.kd` prints the tests of one file and runs nothing.
`kuda test --emit-harness calc.kd` prints a harness program.

### Run only some tests

~~~sh
./bin/kuda test --fn Add calc.kd
./bin/kuda test --fn storage.TblInsert tests/tables_test.kd
./bin/kuda test --changed calc.kd
~~~

`--fn Name` runs the tests that reach the function `Name`, directly or through
other functions. `Name` is a function or a method of the package under test.
Write `Type.Name` for the method of one type and `pkg.Name` for a function in
an imported project package. An unknown name exits with status 2. Selection
follows method names and not receiver types, so a call to `x.Push()` selects
the tests for every method named `Push`.

`--changed` runs the tests whose code differs from the last time they passed.
Both options print a count before the tests:

~~~text
selected=1 skipped=1
~~~

`--changed` stores one line per test in `.kuda/test-digests`, next to the
tested file or inside the tested directory, and prints the path when it
creates the file. A line holds one SHA-256 digest over the body digests that
`kuda entity list` prints, for the test and for every function, type, constant
and package variable that it reaches, including those in imported project
packages. The entry changes only when that test passes. A change of layout
alone selects nothing.

- With no file, or with a file from another compiler build, every test runs.
- The digest covers source code only. A test that reads a file, the
  environment or the clock does not run again when that input changes. Use
  plain `kuda test` for it.
- Do not commit `.kuda/`.

## Generate a parser table

Run the generator twice from the extracted bundle. Each invocation reads
only the grammar source and writes a new GTSV3RAW file.

```sh
./bin/kuda grammar grammar/kuda.rules a.raw
./rebuilt grammar grammar/kuda.rules b.raw
cmp a.raw b.raw
./bin/kuda check --json examples/wc_script.kd a.raw
```

Each line in `grammar/kuda.rules` lists a nonterminal, precedence and one
production. Quote literal tokens. Use `-` for no precedence, `9L` or `9R` for
left or right associativity at level 9, or `9P` for precedence alone. A
leading underscore hides a node in the visible tree. Append `@id` to a
keyword literal to expose it as an identifier. Only the start symbol
can have an empty production. The generator builds lexical states, LR
kernels, LALR lookaheads and compressed action rows. Unresolved conflicts
stop generation. The lexical classes for numbers, comments, strings and
paths live in `kudac/standalone/generator/generate_lex.kd`.

Every source-bundle build parses all bundled Kuda files using the newly
generated table. This catches syntax errors in unused modules. It does
not type-check the compiler library as a single package.

The source bundle treats `--tables FILE` as an optional byte comparison.
A mismatching file stops the build. The standalone generator targets
GTSV3RAW. The frozen Go frontend uses a different grammar format.

## Check a package and inspect a file

~~~sh
./bin/kuda check --json kudac/standalone
./bin/kuda check --json kudac/standalone/scan.kd
./bin/kuda verify --json kudac/standalone/scan.kd
./bin/kuda targets
~~~

A directory check parses each file separately, requires one package name
and checks declarations together in filename order. It skips test files.
A package can hold up to 1,572,864 bytes of source. See "Size limits".
The same directory form works for `verify`. For a single file, the CLI also
accepts `lint`, `fmt`, `doc`, `test` and `verify`.

### What `check` compiles

`check` and `verify` give the verdict of `build`. After the checker has passed
the package, the command loads the imported packages, checks each of them and
compiles the program in memory. It writes no file, so it works in a folder
that you cannot write to. `verify` also searches for counterexamples, so it can
refuse a program that builds. An error in the added part has the stage `build`:

~~~text
kuda: build failed (1 errors)
cmd/main.kd:4:12: KD3201 at byte 72: match does not cover every error case: parse.ParseErr.NotDigit
~~~

`kuda build` prints the same code and reason for the same line, in its own form:

~~~text
cmd/main.kd:4 near 'match': KD3201 match does not cover every error case: parse.ParseErr.NotDigit
~~~

The compiler stops at its first error, so this part reports one error for each
run. The checker still reports all errors that it finds in the package.

What the command compiles depends on its argument:

| Argument | Compiled |
|---|---|
| A directory with `func main` | `main` and every function that it reaches, as in a build |
| A directory without `func main` | Every function and method with a body, except generic ones that no other function calls |
| A directory of the package `main` without `func main` | Nothing. The command fails with KD2002, as `build` does |
| A file that declares `func main` | The program in that file with its imports, as `kuda build file.kd` does |
| Any other file | Nothing. Only the checker reads it, because its siblings can declare what it uses. Check the directory |

These differences between `check` and `build` remain:

- `build` refuses a package without `func main`. `check` passes it if its
  functions compile.
- A function that `main` does not reach is not compiled by either command. The
  checker still reads it. The same is true for a generic function that nothing
  calls, and for `test` blocks and `_test.kd` files. `kuda test` compiles the
  tests.
- `check <dir>` inspects the manifest permissions of all sources in the
  project. `build` inspects the sources of the program. A second program with a
  missing permission therefore stops `check` only.
- `check` compiles for the platform it runs on and takes no build options. A
  refusal that depends on `--platform`, `--seal`, `--tape`, `--instrument` or
  `--pgo` comes from `build` only.
- `build` can fail to write its output file.
- `check` of a package without `func main` does not check `@assert_fact`.
  `kuda facts` does. It does check `@realtime`.
- A false `@assert_fact` is reported in the form of `build`, without the line
  `kuda: build failed`. `check --json` prints that line on standard error and
  the JSON object on standard output.

### Forms that the native compiler does not support

The checker accepts more of the language than the native compiler can build.
For such a form, `check`, `build` and `run` report `KD2415` and name the form:

~~~text
app/main.kd:3:9: KD2415 at byte 38: not supported by the native compiler yet: the syntax at 'for'
~~~

The code says that the compiler lacks the form. It does not say that the
program is wrong. Examples are iterator methods, `par for`, and the forms listed
under "Enums with data and `match`", under "Typed errors", under "What generic
code cannot use yet" and under "Function values and closures". For a form that the
compiler cannot name, the message gives the token at which it stopped.

These forms for text and output are not supported either:

- `log.info` and the other functions of `log`
- a struct or an enum as a printed value, also with `@derive(Debug)`. Print the
  fields.
- `+` on two texts. Use [`format`](#build-a-text-in-a-buffer).
- a field in a field: a text with `{name}` in it, inside the field of another
  text
- a width or a precision from an argument, as in `{:*}`
- `money_mul_bps`, and arithmetic on floats in a constant

### Match patterns and lines that start with an operator

A `match` on an integer, on text (`str`) or on bytes (`[]u8`) compares the
value with each pattern. Patterns joined with `|` are alternatives: the arm
`1 | 2 => ...` is taken for 1 and for 2, and `"get" | "put" => ...` for
either text. Text and bytes are compared by content. A pattern in a match on
text or bytes is a literal, a constant or a package variable. Any other name
takes every value and stands for it in the arm. "Enums with data and `match`"
lists all forms of an arm.

A pattern of another type than the value stops the build with `KD2015`. A
match on a struct, an array or an optional stops it with `KD2415`.

A line that starts with a binary operator continues the expression of the
line before it, as the language specification says:

~~~kuda
let sum = a
    + b
~~~

A line that starts with `*`, a name and an assignment, such as `*p = 7`, is
a store through a reference. It starts a new statement.

Before this rule the compiler built three wrong programs without a message.
It read `1 | 2` in a pattern as the number 3. It compared the addresses of
two texts, so an arm with a text pattern was never taken. It ended the
statement at the line break, so `sum` above was `a`, and a following line
such as `- b` was computed and dropped.

### Read the messages

JSON errors from parsing, semantic checks and verification include a
`locations` array in the order of `codes`. Each entry gives the input
`file`, its zero-based byte `offset`, and the one-based `line` and byte
`column`. Positions refer to the original file before automatic semicolon
insertion. A multibyte UTF-8 character uses more than one byte column.
Lint findings carry a `location` object. Contract counterexamples include
file-local `locations` alongside their combined `offsets`. The existing
`sources` array gives the start of each file in a combined package.

Without `--json`, each diagnostic line gives the file, line and column,
the code and its byte offset, and then says what is wrong:

~~~text
kuda: sema failed (1 errors)
storage/mvcc.kd:58:5: KD3203 at byte 1764: fallible result discarded: handle it, propagate it with ?, or bind it with let _ =
~~~

An indented second line belongs to the diagnostic above it. It says what the
compiler read and how to write the other meaning:

~~~text
app.kd:4:14: KD2015 at byte 65: incompatible operation: u8 & bool
    this means flags & (4 == 0); write (flags & 4) == 0
~~~

You get this line when a comparison of two numbers, written without
parentheses, is an operand of `&`, `^` or `|` and the other operand is a number
too. The whole expression can have at most 240 bytes. `--json` output does not
have it.

A code with no entry in the message table prints without the last part. An
error that belongs to no place in a source file, such as a directory without
Kuda files, has no position, and its `--json` report has no `locations` member.

Use `lint --strict` to also ask for one spelling where Kuda accepts several:

~~~sh
./bin/kuda lint --strict kudac/standalone/scan.kd
~~~

- `KD7015`: write `x += y`, not `x = x + y`. The rule covers `+ - * / % | & ^`,
  and `<<` and `>>` when the count is a plain decimal literal. It skips a target
  that makes a call, because `a[next()] += 1` calls `next` once and
  `a[next()] = a[next()] + 1` calls it twice. It also skips
  `x = x * 2 + 1`, which groups as `(x * 2) + 1`.
- `KD7016`: write `pkg name`, not `module name`. The native package compiler
  accepts only `pkg`, and `check` and `build` report `KD2415` for `module`.
- `KD7017`: `"{name}"` is filled in only when a print call takes the string.
  Anywhere else the braces stay in the text. The rule reports a string only when
  `name` is a parameter or local in scope, so `"{}"`, `"{{name}}"` and
  `"{unknown}"` pass.

- `KD7018`: a call of a function marked `@deprecated("message")`. Plain `lint`
  prints this finding too, and then exits with status 0. See the next section.

With `--strict`, a finding makes the command exit with status 1, as for the
other rules. Plain `lint` does not report `KD7015` to `KD7017`.

### Calls of deprecated functions

`check` on a directory, or on a file that declares `func main`, prints one line
for each call of a deprecated function and keeps its exit status:

~~~text
check passed (2 declarations)
app/main.kd:4:13: KD7018 at byte 50: Make is deprecated: use New
app/main.kd:7:14: KD7018 at byte 121: Box.Value is deprecated: use Box.Get
~~~

What each command sees:

| Declaration of the deprecated function | `lint file.kd` | `check <dir>` | `check file.kd` with `func main` |
| --- | --- | --- | --- |
| Same file | yes | yes | yes |
| Another file of the package | no | yes | no |
| A package that the checked package imports, including `std` and `x` | no | yes | yes |

`check --json`, `check` of a file without `func main`, `verify`, `build` and
`run` do not report `KD7018`. `lint --json` does, with the text in `message`.

A method call is reported when the checker knows the type of the receiver.
For an imported type that it does not know, the call is reported only when
every imported method of that name is deprecated and the package has no member
of that name. These uses are not reported:

- a method declared inside an `impl` block, or a method call inside a `test` or
  `verify` block
- a function used as a value and not called
- a call in a `_test.kd` file, which a directory check skips
- a call from one deprecated function to another in the same package


The bounds and division probes try zero-valued arguments and empty slices.
They follow short-circuit operators, guards and direct calls that propagate
an entry length check with `?`. An assertion that stops this input increments
`assertion_exits` in JSON. It still traps at runtime. An empty list of
counterexamples does not establish safety for every input.

### Check handler protocols

Run `kuda verify --protocol handler.protocol --json main.kd` on a program
or pass its package directory. The compiler follows branches and loops in
native control flow, with inlining disabled. It never runs the handler.
For example, put these functions in `main.kd`.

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

Use this `handler.protocol` to require a successful write before publication.

```text
check main.publish
args main.persist n
0 ok.main.persist 1
1 set.shown=n 2
2 return 2
```

A check starts in state 0. Each row gives a source state, event and
destination. A listed event needs an edge from the current state.
Normal return always needs one. Other events leave the state unchanged.
Every edge must be reachable. Use `forever` inside a check to require a
reachable loop with no normal exit. Use `fail` edges to constrain error
exits. A numeric failure must stay nonzero in its 32-bit error slot.
Use a declared error variant or propagate a fallible result with `?` when
the compiler cannot establish that bound. Both sides of a branch may
be explored, even for correlated tests.

| Event | Meaning |
|---|---|
| `call.pkg.f` | Direct call |
| `call.pkg.f(x,n+1)` | Direct call with these argument tokens in this state |
| `ok.pkg.f` | Success path of an immediately propagated call with `?` |
| `unchecked.pkg.f` | Result without immediate propagation. List an explicit edge for this case if the check also uses `ok.pkg.f`. |
| `okvar.r` | Success path of `r?` |
| `guard.pkg.f` | Continuation after `if !f(args) { ... }` with no fallthrough from the body and no `else` |
| `yes.x>y`, `not.x>y` | Outcomes of a simple field or name comparison against a field, name or integer |
| `let.x=expr`, `set.x=expr` | Immutable initializer or direct assignment to a name or field path. Omit `=expr` to check only the destination. |
| `take.name`, `give.name` | Receive from or send to a named permit channel |

When different steps call the same function, write the arguments in
each event. For example, `0 call.main.persist(n) 1` followed by
`1 call.main.persist(n+1) 2` requires those two calls in order. In that
check every direct call to `main.persist` must match a listed form.
Mixing plain and argument-specific events for the same callee is an
error. A separate `args` rule still applies to all calls.

Use qualified names for non-generic free functions. Write arguments and
expressions as concatenated source tokens without spaces or string
literals. The verifier compares spellings. It cannot infer value equality,
resolve aliases or establish that two identical names refer to the same
storage. Pair call checks with predicate proofs for the values they use.

For concurrent handlers, put `locks gate db` and
`schedule main.serve main.serve` before the first check. This models two
instances of the handler sharing two distinct, single-permit channels.
List required entry permits after a function name, as in
`check main.flush gate db`. Each exit must restore the entry set.
Acquisitions must follow declaration order, including through selected
callees. Check each task separately. The checker rejects an inline
`par` group in a selected function.

A long-running service may finish a request without returning. Put
`idle 1 give.gate` inside its scheduled check to mark the transition
`1 give.gate 0` as the end of one cycle. It must release the last
permit and return to state zero. Every reachable program point,
including the code after that edge, must be able to reach a release
marked this way or exit. A loop on another branch cannot borrow a
release just because it has the same protocol state.

The scheduler interleaves the listed tasks' projected transitions. A
busy permit blocks acquisition. Returning or failing resets a task to
state zero. Every reachable combination must have a path back to all
zeroes.

Add `liveness strong` immediately after the schedule to require each
instance to return to zero on every strongly fair run. A task enabled
infinitely often must run infinitely often. This allows repeated
competition for a permit. It does not require a task to choose each
enabled branch. Each task must reach a nonzero state at least once
in the search.

For each instance the verifier removes its idle states, then looks for
strongly connected components with a cycle. If every task enabled in
the component has an internal move, a fair run can stay there forever.
Otherwise it removes the states enabling tasks without an internal move
and repeats. JSON reports `strong_fair_tasks` on success. The search
fails if it needs more than 33,554,432 edge visits during decomposition.

This guarantee covers the projected transitions. It assumes eventual
completion of internal work and I/O, correct permit initialization and
a fair runtime. It gives no time bound or guarantee of admission from
idle. Nested calls are summarized at the caller. Work inside unselected
functions, machine traps and unlisted effects are outside the proof.

Use up to 8 permits, 2–8 scheduled instances, 127 checks, 64 states per
check and 2,048 transitions total. The search stops with an error above
65,535 reachable tuples or 524,287 enabled transitions. JSON includes
the counts under `protocols`. A rejected trace prints its recent events
on standard error.

### Verify declarations

#### Prove a rule used by the program

Keep a small decision function and its proof in the same source file.
For example, a majority must have more votes than the rest of the
electorate. Two disjoint groups would each fit outside the other.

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

The verifier reads the function's return expression. Give it one to
eight Boolean or unsigned parameters with matching types and a single
Boolean return. A predicate can call other predicates in the same file.
Arguments are evaluated in the caller. Each function sees only its own
parameters. Recursion, more than eight active calls, captured variables,
attributes and additional statements leave the proof open.

For a formula built from unsigned comparisons, Boolean equality or
inequality, `!`, `&&` and `||`, the
verifier checks whether any branch can make the formula false. It
propagates lower bounds along comparisons. A strict comparison raises
the bound by one. A positive cycle or a bound above a term's maximum
rules out that branch. Every branch must be ruled out to prove the
formula. The search allows 32 distinct terms and 64 pending steps per
path within the block's existing work budget. A limit leaves the proof
open. A possible assignment counts as a counterexample only after
the verifier replays the block and observes the same invariant fail.

The example assumes both groups count distinct voters from one fixed
electorate. The verifier does not infer how the caller collected votes.

#### Check a verification block

A `verify` block states an invariant. For example, this block checks
that a durable log position never exceeds the appended position.

~~~kuda
pkg log

verify "ordered"(a: u8, b: u8) {
    let appended: u64 = (a as u64) + 1
    var durable: u64 = b as u64
    if durable > appended { durable = appended }
    verify.invariant(durable <= appended, "durable <= appended")
}
~~~

Run `kuda verify --json log.kd`. Each entry in `verify_blocks` has a
status, a count of proved invariants, a reason and a source location.
When a comparison fails or remains open, the verifier can replay up to
eight parameters in at most 256 trials per module. It tries combinations
of zero and the maximum of each parameter, then up to 16 constants and
their neighbors with the other parameters set to zero. For seven or eight
parameters it tries a candidate from the order solver first if available.
If a trial fails, `inputs` lists the values in declaration order. Boolean
inputs use 0 for false and 1 for true.
The MCP tool `kuda_verify` returns the same `verify_blocks` entries.
These trials can find a counterexample, but cannot prove an invariant.

A block with no invariant is unproven. Both `UNPROVEN` and
`COUNTEREXAMPLE` make the command exit with status 1.

- `PROVED` covers the stated invariants in the supported model. The
  verifier uses the full ranges of unsigned parameters. It tracks
  nonoverflowing additions and products, bounds from conditional
  assignments, and comparisons of deadlines. Subtraction requires a
  proof that the result is nonnegative. For a log cursor `start` at or
  below `end`, capping `end - start` by a budget makes the advance safe
  even if `start + budget` could overflow. The verifier tracks the
  values used in the subtraction, so changing the cursor invalidates
  that argument.
- The finite state model follows the declared `@fsm` graph, including
  explicit enum tags, terminal states and fallible transitions.
- The storage model covers one file and one optional atomic replacement
  in an isolated `rfork(1)`. A write appends literal bytes. File control
  0 makes the written prefix durable. Directory control 1 makes the
  name durable. Once the original file and its name are durable, write
  and close a second file and call `plan9.rename(temp, original)?`.
  A simulated cut before directory sync checks both the old binding and
  the replacement. After sync only the replacement survives. In either
  case the model discards unsynced bytes. Writes can use byte strings
  or arrays such as `[a, 0, b]` with unsigned byte parameters. At most
  65,536 bytes fit across the original and replacement together.
  After `let data = plan9.read_file("/fs/log/commit")?`, use
  `verify.bytes_equal(data, b"\x00A\xff")` for exact content and
  length or `data[0] == a` for an individual byte. An index must have
  a known value. An out-of-range read fails verification.
  The model also supports a virtual clock advanced by an unsigned
  duration. It performs no host I/O.
- `COUNTEREXAMPLE` identifies a false condition, rejected transition
  or lost directory entry. Unsupported operations, possible overflow
  and conditions the verifier cannot establish give `UNPROVEN`.
  General function calls, arbitrary branches, device behavior and
  concurrent schedules are outside this model.

Try `kuda verify examples/verify_wal.kd` to check both recovery and
expiry. A result for these models makes no claim about a real disk or
the behavior of code outside the blocks.

Use `build -o OUTPUT INPUT` for the package compiler. The single-file
driver takes positional paths, for example
`build --target=native --platform=linux/arm64 input.kd output`. It
has different runtime and language coverage. The package compiler
builds the compiler itself and DeltaDB on Linux/amd64 and Linux/arm64.
It defaults to the host platform. Each compiler can emit all targets.

```sh
./bin/kuda build --platform=linux/arm64 -o ./hello-arm examples/hello_cell.kd
./bin/kuda build --platform=linux/amd64 -o ./hello-x86 examples/hello_cell.kd
./bin/kuda build --platform=darwin/arm64 -o ./hello-mac examples/hello_cell.kd
./bin/kuda build --platform=windows/amd64 -o ./hello.exe examples/hello_cell.kd
```

The third program is for macOS on Apple Silicon. See
[Build for macOS on Apple Silicon](#build-for-macos-on-apple-silicon).
`./bin/kuda targets` prints the platforms and what each one leaves out.

The Windows package target emits a PE32+ executable directly. It uses
Windows system libraries for Unicode paths and arguments, redirected
streams, memory maps, clocks and Winsock TCP and UDP. No C toolchain or
Windows SDK is needed to build it. Use numeric addresses such as
`127.0.0.1:8080` or `[::1]:8080`. A process can open up to 1,024 sockets
and poll up to 256 at once.

On Linux and Windows, `net.try_peek(fd, dst)` copies up to `dst.len`
bytes from a TCP stream without consuming them or waiting for more. Like
`net.read`, it needs `/net/tcp:ro` or broader read access. With a nonempty
buffer, error 11 means no bytes are ready and a successful count of zero
means the peer has finished sending. An empty buffer always returns zero.

For a fixed-length HTTP request, call `web.ReadFixedHead(fd, buf, timeoutMs)`
from `x.web`. Validate the route, permissions and declared length first.
A state of 0 means a body is pending. Pass the same bytes at the start
of a large enough buffer to `web.ReadFixedBody(fd, buf, head, timeoutMs)`.
Read `buf[msg.body..msg.used]` only on state 1. Each read has its own
timeout. Close after one request. These helpers reject chunked input.

Use `fs.open_new(path)` to create a file without replacing existing data.
On Linux and Windows it returns error 17 if the name is already in use.
Linux requests mode `0600`. Close the returned descriptor after writing.

Use `os.windows()` to test the target. For a path from the command line,
`std.path.ToSlash(name, buf)` converts Windows separators to slashes. It
returns the original string on Unix or when no conversion is needed.
A nonempty input returns an empty string if conversion needs a larger
buffer. Validate project members separately from this conversion.

The Windows compiler selects `windows/amd64` for a native build by
default. For example, run `kuda.exe build -o enamel.exe examples\selena\graph`
from the project root. The Selena driver accepts both slash styles when
looking up shaders beside a graph.

File replacement uses write-through moves.
Directory sync checks the directory but cannot flush it as on Linux.

`proc.run`, `proc.spawn` and `proc.exec` start another program on Windows:

- Give the path of the program with its extension, as in
  `proc.run("./tool.exe", ...)`. If Windows cannot start it, the call fails
  with the error, such as 2 for a missing file. On Linux and macOS the call
  succeeds then and the status is 127.
- A `.bat` or `.cmd` file fails with error 8. Windows would start `cmd.exe`,
  which splits the arguments by other rules, so a part of an argument could
  run as a command.
- The path and the arguments together have at most about 32,000 characters.
  More fail with error 7.
- `proc.exec` waits for the other program and ends with its status, because a
  Windows process cannot replace its program.
- `proc.run` keeps the input of the child in the folder for temporary files.
  Windows deletes that file when the last program closes it.
- The child gets three standard streams and no file or connection that this
  program opened. If the processor stops it, the status is the one of Linux,
  such as 139 after a stack overflow.

`proc.fork`, `proc.start`, `proc.start_pipes` and the calls that go with them
fail with error 38.

A program that ends on Windows keeps the low 8 bits of its status, as on
Linux: `os.exit(300)` gives 44, and 256 gives 0. A path of 260 characters or
more fails with error 36, unless it starts with `\\?\`. `fs.mode` gives a file
the permissions 0666, or 0444 if it is read-only, and a folder 0777.

The compiler itself is one of these programs:

```sh
./bin/kuda build --platform=windows/amd64 -o ./kuda.exe kudac/standalone
```

On Windows it builds for Windows by default and takes paths with `\` or `/`.
`run` and `test` build their program in the folder that `TMPDIR`, `TMP` or
`TEMP` names. `kuda get` stops there with
`kuda get is not supported on windows/amd64`.

Windows builds are single-threaded. The compiler rejects `par`, `chan`,
`alt`, Linux syscall policies, tape, facts and instruction counts on this
target. Only the bundled runtime can declare Windows imports. The image
opts into high-entropy address space layout randomization (ASLR). Windows
commits a 64 MiB stack at startup.

Use `run` for the host platform. To execute a cross-compiled file, move it
to a matching host or use a compatible emulator.

Native package builds run the checker on the loaded files for each
local package before code generation. The same limit of 1,572,864 bytes
applies to each package, not to the whole program. The checker diagnoses unresolved direct calls,
argument counts for named functions, duplicate fields and simple
overlapping borrows. For state machines it checks the initial state,
transition names, reachability and nonterminal states with no outgoing
edges. It does not read the declarations of other packages. The code
generator resolves calls and types across packages, and `check` runs it too.
See "What `check` compiles". Aliases and indirect calls still need deeper
analysis.

The checker follows direct moves and borrows of linear locals, checks
each branch at scope exit and verifies calls against declared typestate
transitions. It also diagnoses unsafe cleanup and cancellation, unhandled
typed results, invalid error propagation, incomplete error matches and
invalid trace contexts. Tuple destructuring, closure capture and iterator
checks cover directly visible bindings. These checks do not establish that
every runtime will invoke a destructor.

For `@no_panic`, the checker follows direct calls within the package.
It accepts a division by a nonzero literal or a simple return immediately
after a guard that exits for a zero divisor. More complex proofs and
indirect calls remain incomplete. The verifier reports a concrete
division counterexample once when it identifies the same operation.
The checker and build still reject that operation with `KD3204`.

Use `check` to test a declaration or an expression and `verify` to test
the same program for concrete counterexamples. For instance, a velocity
computed from metres divided by seconds can have the correct unit and
still fail verification for a zero time interval.

The checker compares named trait implementations and method signatures,
checks direct type bounds at calls and rejects recursive value layouts.
It checks fixed-width wire sizes and packed bit counts when the field
sizes are known. For generic arrays it substitutes literal lengths and
checks simple numeric preconditions on the declared structure.

For `@prove_fused` and `@assert_fact(fused = true)`, the driver checks
the native intermediate representation before and after optimization.
It looks for a reachable iterator loop with one cursor advance, no
nested loop and no bulk copy in the loop body. This check covers the
native iterator lowering and does not issue a formal proof receipt.
`build`, `run`, `facts` and `check` of a program check the other facts of
`@assert_fact`, such as `frame_bytes`. See "Assert a fact".

The constant evaluator checks integer arithmetic through 64 bits for
literal expressions and previously defined constants. The unit checker
tracks products, ratios and integer exponents of named units on type
aliases and constants. It checks square roots for even exponents. This
analysis is incomplete for inferred types and indirect calls.

Checks for raw pointers, volatile memory, foreign calls and assembly use
separate permission rows. A read grant for `/unsafe/mmio` permits a
volatile load. It cannot authorize a raw pointer dereference. The rules for
calls go by the names of the built-in packages `raw`, `ffi`, `asm` and `mmio`.
A local, a parameter or a package variable can have such a name too:
`raw.as_str()` with a parameter `raw` is a plain method call and needs no
permission.

The checker, verifier and package build share safety checks. KD3006
compares literal arena capacities and nested parallel groups with the
declared limits. KD3007 detects conflicting direct access to a captured
name across branches, including mixed atomic and ordinary access. It
also follows direct calls within the package to package variables, as
described in "Rules that reject a silent zero". These checks do not
establish race freedom through aliases, methods or other packages. The code
generator refuses a branch that can call a function value.
An arena with an unevaluated capacity fails a declared arena budget.

The native tools report KD8003 when the source estimate for
`@budget(stack = 4KiB)` exceeds the limit. A package build also checks
the final frame sizes along the longest direct call chain for each
reachable specialization. The source estimate uses declared local and
parameter types. It cannot predict all temporaries, alignment, external
calls or runtime stack use. `check` applies both limits, for the platform it
runs on. A build with other options can have larger frames and still fail.

`@budget(steps = 100)` counts statements, direct calls and loop iterations.
KD8005 means the limit was exceeded or the checker could not establish
a bound. A literal range and a simple local counter with a single unit
update have inferred bounds. For other loops, `@loop_bound(10)` supplies a
trusted maximum per loop. A recursive call requires an explicit
`@stack_bound(128B)` for a stack estimate. Recursion still has no proven
step bound. These annotations are assumptions, with no runtime enforcement.
Steps do not measure elapsed time or machine instructions.

### Rules that reject a silent zero

Each rule below rejects a program that used to compile and then read
zero or drop a failure. `check`, `verify` and `build` apply them to each
function in a package.

| Code | The checker rejects | Write this instead |
|---|---|---|
| KD3203 | A call that can fail, used as a statement. This covers `-> !T` and bare `!` functions as well as typed unions. | Propagate with `?`, handle the result, or bind it with `let _ = call()`. |
| KD2016 | A function that declares a value and can reach its closing brace. | End each path with `return` or `fail`. |
| KD2415 | A value as the last expression of a function that declares a value, such as `func f() -> i32 { 5 }`. The checker reads it as the result. The native compiler did not return it, so the function gave zero. | Write `return` before the value. |
| KD2018 | A declaration with no initializer whose type has no zero value. A record literal must also supply each field of such a type. | Give an initializer. |
| KD2301 | A `match` on integer, float or string literals with no `_` arm and no arm that is a name. A `match` on an enum or a `bool` that misses a case. An arm with a condition does not count. | Add the missing arm or a default arm. |
| KD2402 | An implicit integer conversion that can lose values, `f64` to `f32`, and a float to an integer. | Cast with `as`. |
| KD2015 | A struct, an array, an optional or a result as an argument of `print`, `println`, `eprint` or `eprintln`. It printed an address. | Print the fields, or test the optional first. |
| KD2015 | An operator with a `bool` on one side and a number on the other, such as `flags & 4 == 0`, `f + 1` or `f == 1`. Also a `bool` on both sides of `+ - * / % << >> < <= > >=`, and `-f` and `~f`. The program computed with the 0 or 1 that stands for the `bool`. | Put parentheses around the bit operation: `(flags & 4) == 0`. Cast to mix them on purpose: `(f as u8) ^ 0x5a`. |
| KD2015, KD2020 | A struct, a tuple, an array, a slice, a text or an optional where the program needs a number or a `bool`: an index, a bound of a slice or a range, the condition of `assert` and `while`, the argument of `os.exit`, the operand of `-`, `~` and `!`. The program took the address of the value as the number, or crashed. | Read the field or the element that you mean, or test `has_val`. |
| KD2017 | A read of `.val` on an optional with no presence test in force. | Test `has_val`, `is_some()` or `is_none()` first, or use `??` or `unwrap_or`. |
| KD2002 | A `{name}` field in a `print`, `println`, `eprint` or `eprintln` text that names nothing in scope. | Correct the name. |
| KD3007 | A package variable that one `par` branch stores and another branch reads or stores, when a function that the branch calls makes either access. | Use `atomic` operations, send the state through a channel, or mark the variable `@guarded`. |
| KD2004 | A whole-number literal that its type cannot hold, such as `let v: u8 = 300`, and a negative literal for an unsigned type. The program got the low bits, here 44. | Write a value of the type, give the literal a wider type, or cast it: `300 as u8`. |
| KD2401 | A whole-number literal above the range of `u64`, and a float literal that its type cannot hold: one above the range, or one so small that it rounds to zero. | Write a value of the type. |

For KD2016, a `while true` loop with no `break` does not reach the
closing brace. A call to `os.exit`, `panic`, `abort` or `unreachable`
ends a path.

For KD2018, a type has no zero value when it is a reference, a record
with a field of such a type and no default, a tuple with an element of
such a type, an array of such a type, or
an enum whose explicit discriminants all differ from zero. An enum with
data has none either if the data of its first variant has none. The rule
covers declarations inside functions. Of the package variables it covers
only those of a tuple type.

For KD2402, an integer converts implicitly to a type of the same
signedness that is at least as wide, and an unsigned integer converts to
a wider signed type. The checker treats `usize` and `isize` as 64 bits.
It applies the rule to initializers, assignments, arguments, record
fields and returns when it knows both types. An unsuffixed literal takes
the type of its context.

For KD2004, the type of a literal is its suffix, or else the type that
its place expects: the declared type, the parameter, or the other operand
of an operator. With neither, a whole number is an `i64`. A minus sign
directly before the literal lets a signed type reach its lowest value,
so `let v: i8 = -128` is accepted and `-129` is not. A hexadecimal or
binary literal follows the same ranges: `0xff` is not an `i8`. The first
value of a package variable follows them too, also when it is a constant
or a sum of numbers: `var v: u16 = 65000 + 536` is refused.

A cast takes an operand of any type, so the type that the cast gives
does not reach its operand. A literal directly before `as` that the
expected type cannot hold is an `i64`, or a `u64` from 2^63, and the
cast cuts it: `300 as u8` is 44 and `-1 as u64` is the highest `u64`.
An expression in parentheses directly before `as` is compiled without
an expected type, so `(1000 / 4) as u8` is 250 and
`((300 as u16) >> 2) as u8` is 75. Before this rule the first was 58,
because 1000 was cut to a `u8` before the division.

For KD2401, a float literal is too small when it is above zero and
rounds to zero: `1.0e-400` for `f64` and `1.0e-46` for `f32`. A literal
that rounds to a value below the smallest normal number is accepted,
for example `4.9e-324`.

For KD2015 on an operator, `==` and `!=` bind tighter than `&`, `^` and `|`,
as in C. So these lines do not mean what they seem to say:

~~~kuda
if flags & 4 == 0 { ... }            // means flags & (4 == 0)
if back[k] != out[k] ^ 0x5a { ... }  // means (back[k] != out[k]) ^ 0x5a
~~~

The first condition was false for every value of `flags`, and the second was
true for every pair of bytes. Now both stop, and the message shows where the
parentheses belong. The rule also covers the assignment forms, such as
`n += f`, and the value of a constant or a package variable.

`&`, `|` and `^` accept a `bool` on both sides, and so do `==` and `!=`. They
always compute the right side, as `&&` and `||` do not: `f & ready()` calls
`ready` even when `f` is false, and `f && ready()` does not.

A constant or a package variable without a type has the type `bool` when its
value is one: `const Debug = true` prints `true`. It was a number and printed 1.

These forms still build: an enum with a `bool` or a number, `!n` for a number
`n`, and a number as an operand of `&&` or `||`. So does `!flags & 4 == 0`,
because `!flags` is a `bool`. The message calls a number without a suffix on
the left side `integer` or `float` when the checker finds the error, because
the checker does not know its width there.

Use `item == none` or `item != none` to test an optional without comparing
its payload. For example, after `if item == none { return 0 }` you can read
`item.val`.

For KD2017, a presence test is in force in these places:

- the body of an `if` or a `while` that tests it,
- the statements after a `guard` on it, and after an `if` whose taken
  branch ends with `return`, `fail`, `break` or `continue`,
- the right operand of `&&` after the test, or of `||` after its negation,
- the statements after `assert(x.has_val)`,
- the statements after a store of `some(...)` or of `has_val = true`.

A store to a name in the tested expression ends the test. Taking `&mut`
of that name also ends it. A loop ends the tests that its body can
change. The tested expression cannot contain a call, so bind a call
result to a local first. The checker knows that a value is optional from
a declared type, a parameter, a record field, an array or slice element,
or the result of a function in the same package. It does not know the
result type of a function in another package. State the type in the
declaration to have such a result checked:

~~~kuda
let at: ?usize = text.Find(line, b"=")
guard at.has_val else { return 2 }
cut(at.val)
~~~

For KD3007, the checker follows direct calls to functions in the same
package to any depth. It reports each variable once, at an access that a
call reaches. It does not follow methods or calls into
other packages. A branch that can call a function value stops the build
(`KD2415`). The checker does not see a store through a pointer or a slice
that a branch passes to a function. `@guarded` on a `var` declaration states that
the program serializes access itself, for example with a channel that
holds one token. The checker then accepts access to that variable
through calls. It does not verify the statement. A branch that names the
variable directly is still checked.

~~~kuda
@guarded
var sessions: [64]Session
~~~

Parentheses around the target of a store change nothing. The checker
reads `(n) = 1`, `((n)) += 1` and `(p.a) = 1` as it reads the same
store without them. This holds for KD2402, for KD3007, and for the rule
that a loop body cannot store to the collection of its `for` loop
(KD3306). A store to a tested name also ends the test for KD2017.

A loop body cannot give away the source of its loop for a store either.
`check` and `build` stop with KD3306 for each of these in the body, where
the loop is `for i in n..4` or `for x in xs`:

- `&mut n`, `&mut xs`, or a part such as `&mut xs[0]`
- `xs` or a part such as `xs[1..3]` as the argument of a `[]mut T` parameter
- a method on `n` or `xs` whose receiver is a `&mut T` or a `[]mut T`

The rule covers what the assignment rule covers: a loop over the plain name
of a local or a parameter, and a range that starts with such a name. A loop
over a field (`p.xs`), a slice (`xs[0..4]`) or a package variable, and the
end of a range, are not covered. The rule follows names. If you take
`let r = &mut n` before the loop, `*r = 3` in the body builds. The range or
the slice was read once, at the start of the loop, so such a store does not
change how often the body runs. To change an array while you go over it, use
the indexes: `for i in 0..xs.len { zero(xs) }`.

The frozen Go compiler does not apply the rules in this section.

### Arguments for reference parameters

A parameter of type `&T` or `&mut T` takes a reference to a `T`. `check`
and `build` refuse any other argument with KD2015 and name both types:

| Argument | Parameter | Result |
|---|---|---|
| `n`, a `usize` | `&mut usize` | `KD2015 type mismatch: expected &mut u64, found u64` |
| `n`, a `usize` | `&usize` | `KD2015 type mismatch: expected &u64, found u64` |
| `&b`, where `b` is a `u8` | `&usize` | `KD2015 type mismatch: expected &u64, found &u8` |
| `&n` | `&mut usize` | `KD2015 type mismatch: expected &mut u64, found &u64` |
| `&mut n` | `&usize` | Accepted |

The messages name `usize` as `u64`. A function can pass a `&mut T`
parameter on to a `&T` or a `&mut T` parameter. It cannot pass a `&T`
parameter on as `&mut T`. A method call still takes the reference to its
receiver for you, and the name of an arena is a `&mut` reference.

Before this rule, the compiler used a number as the address, and the
program stopped with a memory fault or read other bytes. It also took
`&n` for a `&mut` parameter, so that a function could change a value that
its caller lent for reading.

The same holds for slices: a `[]mut T` can stand for a `[]T`, and not the
other way. See the next section.

### Stores through something held for reading only

`check` and `build` refuse a program that changes a value which it holds for
reading only. A program holds a value for reading only through a `&T`, a
`[]T`, a `str`, a `let`, a parameter or a loop variable:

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

`+=` and the other compound stores follow the same rules. To allow a store,
declare the name with `var`, write `mut` before the name of the parameter, or
give the parameter the type `&mut T` or `[]mut T`:

```kuda
func grow(b: &mut Box) { b.n = b.n + 1 }
func fill(xs: []mut u8) { xs[0] = 9 }
func next(mut n: usize) -> usize { n = n + 1; return n }
```

These programs stay valid:

- `let p = &mut x` and `let s = a[0..4]`, where `x` and `a` are a `var`. The
  name keeps its first value, and `*p = v` and `s[0] = v` change `x` and `a`.
- `p = q` for a parameter of type `&mut T` or `[]mut T`.
- `h.p.n = v`, where `h` is a `let` and its field `p` is a `&mut Box`.

The rules have these limits:

- They read the code that a build compiles. A mistake in a function that
  `main` does not reach is not reported. See "What `check` compiles". The
  language server does not report them either.
- A cast to a raw pointer, such as `(&x) as *mut usize`, still gives write
  access.
- The Go-based compiler has only a part of these rules. It accepts a store to
  a field or an element of a `let` or a parameter, and `&mut x` of a `let`.
  Its `check` accepts every store through a `&T`, and a store to an element
  of a `[]T` other than `[]u8`. Its `build` refuses `*p = v` with `KD3005`.
  For `p.f = v` and `xs[i] = v` it has no rule, but it often stops with an
  error from the C compiler, such as `assignment of read-only location`.

### Comparisons of slices and text

`==` and `!=` work on two slices. `<`, `<=`, `>` and `>=` work on two texts.

`==` and `!=` on two slices compare the lengths and then every element. Both
sides must be slices of the same element type, and the elements must be
integers, `bool`, an enum or references. A `str` counts as a slice of `u8`,
and a `[]mut T` compares with a `[]T`.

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

`<`, `<=`, `>` and `>=` take two `str`, two `[]u8`, or one of each. They
compare byte by byte, as unsigned numbers. If one text is the start of the
other, the shorter one is the smaller one.

```kuda
func inOrder(a: str, b: str) -> bool { return a <= b }
```

`"apple" < "banana"`, `"app" < "apple"` and `"Z" < "a"` are true. The order is
that of the bytes, so it does not sort the letters of a language. Every other
pair is `KD2015`, such as `s < 1` or two `[]u32`.

A `match` on a slice follows the same rules as `==` for each pattern. Slices of
structs, floats, arrays and slices have no `==`, because the comparison reads
bytes: a struct can have unused bytes between its fields, and two floats can
be equal with different bytes. Write `a[0..4]` to compare an array with a
slice.

Before this rule the compiler compared as many bytes as the slices had
elements. Two `[]u32` of four elements that differed in the second, third or
last element were equal. A slice compared with a number built, and the
program stopped with a memory fault. The Go-based compiler still compares
bytes this way.

### Messages from a failed check at runtime

A failed `assert`, an index or slice out of range, and an integer division
or remainder by zero write one line to standard error before the program
stops. The exit status is the same as before: 70, or the CPU's own fault
for a division in a single-file build.

~~~text
calc.kd:4: assertion failed: Add(2, 2) == 5
calc.kd:9: index out of range
calc.kd:12: slice bounds out of range
calc.kd:15: division by zero
calc.kd:18: assertion failed: 3 of 4 rows
calc.kd:21: panic: no route to worker-0007
~~~

The last two lines come from an `assert` with a text and from `panic`:

~~~kuda
assert(rows == 4, "{rows} of 4 rows")
panic("no route to worker-{id:04}")
~~~

The text is a string literal with the [fields](#print-values-in-a-text) of
`println`. The fields of an `assert` run only if the condition is false. `panic`
ends the program with status 70, so a function that ends in `panic` needs no
`return`. Neither call needs a capability. As with every failed check, `defer`
does not run. A function with `@realtime` can use a text without fields only
(`KD3405`).

- `run` and `build -o` print the file and the line. The file is relative to
  the folder that holds `kuda.toml`. Without a manifest it is the last
  folder and the file name, so the image does not depend on where the
  checkout lives.
- The single-file driver (`build --target=native --platform=... in.kd out`)
  prints `line N:` for an assert and no location for the other checks.
- An error number that cannot enter a typed error set prints
  `error number is in the range of typed errors`. See "Typed errors".
- A stack overflow in a fiber prints `stack overflow`. A worker thread that
  cannot start prints `cannot start a worker thread`.
- A program with no check carries no message text. A division by a literal
  from 1 through 127 has no zero check.
- A program built with `--tape` also prints the callers. See "Look inside a
  replay".
- `kuda test` and the harness from `test --emit-harness` print the failed
  condition of each test before its `FAIL` line.

These cases still stop without a message: a `fail` or `?` that leaves
`main`, which sets only the exit status; and in the single-file driver
128-bit arithmetic, checked arithmetic and float casts.

## Count calls and loop iterations

Run this example from the extracted archive.

```sh
./bin/kuda build --instrument=counts -o ./counted kudac/standalone/testdata/counts.kd
./counted
```

After `main` returns, the program writes counts to standard error.
`call` counts function entries, `loop_entry` counts visits to a loop
and `source_elem` counts iterations that entered the body. The numbers
saturate at the largest unsigned 64-bit value. Counts cover reachable
application code. Runtime helpers are excluded. A trap or explicit
process exit skips the report. The compiler rejects instrumentation of
`@realtime` code with KD3402. The default `--instrument=none` emits no
counters. Native package builds accept `--simd=auto`, the default, and
`--simd=scalar`, which disables packed arithmetic on explicit vectors and
the [loop optimizations](#loops-that-handle-16-bytes-per-step).

### Use vector values

```kuda
pkg example

func main() {
    let a: Vec<i32,4> = simd.make(1,2,3,4)
    let b: Vec<i32,4> = simd.splat(3i32)
    assert(simd.reduce_add(a*b) == 30)
}
```

Use a power of two from 2 to 64 for the lane count. A vector holds at
most 64 bytes. Comparisons produce a `Mask<N>`. `simd.select` chooses
between two vectors using a mask. `simd.load` and `simd.store` take
element offsets. Masked operations check just the active lanes. For
example, `simd.load_masked(xs,offset,mask,fill)` keeps the lanes of
`fill` where `mask` is false. A store requires writable storage.

The default uses SSE2 or NEON instructions for supported arithmetic
and for `simd.select` on whole 16-byte blocks. Selection preserves each
chosen element's bits, including signed zero and NaN payloads. Short
vectors use scalar instructions. Reductions keep source order.
`simd.fma` multiplies and then adds, with separate rounding as in
the Kuda lowering pass. `vec4f`, `vec4i` and `vec16u8` accept either
one value or all lanes. `mat4f` has four columns of type `vec4f`.

Run `./bin/kuda run kudac/standalone/testdata/vectors.kd` to exercise
masked access, a scene transform, integer saturation and reductions.

`kuda verify` probes vector loads and stores with empty slice inputs.
It also checks local fixed arrays, full slices, literal offsets and active
lanes from literal and repeated masks. For gather and scatter it pairs
each active lane with its index, including negative signed indices.
A counterexample identifies the call site.
Dynamic indices and masks can still require runtime checks. A call that
can trap also counts toward the caller’s `@no_panic` check. In a
`@constant_time` function, use fixed offsets and public masks.
A forced SIMD feature that this backend cannot emit produces KD2414.

## Seal a program

`build --seal` makes a Linux/amd64 program that can make only the system
calls the compiler put into it. The kernel kills the program if it makes any
other call. You write no policy. The compiler emits every system call itself,
so it derives the list from the program.

```sh
./bin/kuda build --seal -o ./hello examples/hello_cell.kd
./hello
cat hello.seal.json
```

Before `main` runs, and before any worker thread starts, a sealed program:

1. sets `no_new_privs`, so that it cannot gain privileges through a setuid
   file,
2. denies itself every file write with Landlock, if `main` does not declare
   write access to `/fs`,
3. installs a seccomp filter with the allowed system-call numbers.

All threads and child processes inherit these restrictions. A build without
`--seal` contains none of this code.

| Option | Effect |
|---|---|
| `--seal` | Filter system calls. Deny file writes unless `main` declares `/fs:rw` or `/fs:ctl`. |
| `--seal=seccomp` | Filter system calls only. Use it for kernels without Landlock ABI 3 (Linux 6.2). |
| `--seal-deny=name,...` | Remove calls from the list, for example `--seal-deny=rename,unlink`. Needs `--seal`. |

`--seal-deny` accepts the Linux names of the calls that this compiler can
emit. Any other name stops the build with status 2. Denying a call that the
program does not use changes nothing. Denying one that it does use kills the
program at that call.

### Exit statuses

| Event | Message on standard error | Status |
|---|---|---|
| A call outside the list | none | killed by `SIGSYS`; a shell reports 159 |
| The kernel refuses the filter | `seal: cannot install system call filter` | 71 |
| The kernel cannot deny file writes | `seal: cannot deny file writes: needs Landlock ABI 3 (Linux 6.2); --seal=seccomp omits this` | 71 |

With status 71, `main` did not run. A file write that Landlock stops fails
with error 13 and does not end the program.

### The manifest

The build also writes `<output>.seal.json`. If it cannot write that file, it
writes no program either and exits with status 1. The same input gives the same
bytes. The file holds no time and no host path. For a program that prints one
line:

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

- `main_uses` has the capability rows of `main` in source order.
- `operations` has the operations that need a capability, by group.
- `file_writes` is `denied` when Landlock is in use, otherwise
  `not restricted`.
- `system_calls` is the complete list in the filter, in numeric order.
- `seal_deny` has the calls named with `--seal-deny`.
- `ring_operations` is there only with `--io=uring` and has the operations that
  the rings of the program accept.

The manifest describes the program. The program does not read it, and editing
it changes nothing. The program file holds the same text in an ELF section named
`.kuda.seal`, which the kernel does not load. `kuda cell-run` reads that copy.

Some calls come from the runtime and not from an operation. `par`, `chan`,
`alt` and `net` add the scheduler: `clone`, `futex`, `ppoll`, `eventfd2`,
`read`, `write` and `clock_gettime`. A bounds check, division check or
`assert` adds `writev` for its message. `poll` adds `restart_syscall`, because
the kernel resumes an interrupted `poll` under that number.

### What a seal does not do

- The filter checks system-call numbers, not their arguments. A program that
  may call `open` may open any path that its user can read. A program that may
  call `connect` may connect to any address.
- The list covers all reachable code, so it can hold calls that a given run
  never makes. A function whose name is used as a value is reachable.
- `file_writes` covers creating, opening for writing, truncating, renaming and
  removing files. It does not cover descriptors that were open at the start,
  such as standard output, and it does not limit reads.
- It is not a memory limit, a time limit or a namespace. `kuda cell-run` adds
  namespaces and rules for files.
- The kernel enforces the list, but the compiler wrote it. You still need to
  trust the compiler.

### Programs that start other programs

A child inherits the seal, and nothing can remove it. A child runs only if it
stays inside its parent's list. Most programs that use a C library do not,
because they call `mmap` and `brk` at the start. Their status is 159. A sealed
child also fails, because its own installation calls are outside the list of
its parent. The build prints a note when a sealed program uses `proc`.

The same applies to a sealed compiler. It can `build` and `check` everything.
`run` works only for programs whose calls are all in the list of the compiler.
A program with `par` or `net` ends with status 159. So does every program under
`cell-run`, because the seal that it installs needs calls outside that list. Keep
the compiler unsealed if you need `run` or `cell-run`.

### Limits of this version

`--seal` supports package builds for Linux/amd64. For Linux/arm64 it stops
with `--seal supports linux/amd64 only`, and for macOS with
`--seal is not supported on darwin/arm64`. `kuda run` and the single-file driver
do not accept it. If a custom library manifest supplies a runtime whose
system-call number is not a literal, the build stops and names the function.

## Run a sealed program in a sandbox

`kuda cell-run` starts a program built with `--seal` inside a sandbox. You write
no policy: the limits come from the `uses` row of its `main`. It needs
Linux/amd64 and no other program, no root user and no configuration.

```sh
./bin/kuda build --seal -o ./report report.kd
./bin/kuda cell-run --ro ./input --rw ./output ./report input/today.csv
```

| `main` declares | The program gets |
|---|---|
| nothing | Its own file, standard output and standard error. No other file, no network, an empty environment and an empty standard input. |
| `/fs:ro` | It can read the folders that you name with `--ro`. Without `--ro` there are none. |
| `/fs:rw` or `/fs:ctl` | It can also change the folders that you name with `--rw`. |
| `/net` in any form | The network of this host. Without it, the program has a network of its own with nothing in it, and `net.dial` gives error 101. |
| `/env:ro` | The environment of the command. |
| `/io/stdin:ro` | The standard input of the command. |

A flag never gives more than the program declares. `--rw` for a program without
`/fs:rw`, and `--ro` for one without `/fs`, stop the command with status 2 before
anything starts:

~~~text
$ ./bin/kuda cell-run --rw out ./report
cell-run: refused --rw out: main of ./report does not declare /fs:rw
~~~

Each folder keeps the path that you gave, so an argument such as
`input/today.csv` means the same inside and outside. A folder can lie inside
another one with the other flag. The rest of the file system is not there:
opening it gives error 2. A write to a folder of `--ro` gives error 30. `/` and
folders in `/proc` are refused.

The program is process 2 and cannot see or signal a process of the host. If
`cell-run` ends, for any reason, the program ends too.

### Which program can start

`cell-run` takes the permissions from the program file itself, never from
`<program>.seal.json`. A copy of the program keeps them. If you build the same
name again without `--seal`, the old `.seal.json` is deleted, and `cell-run`
refuses the new program:

~~~text
$ ./bin/kuda cell-run ./report
cell-run: ./report holds no seal, so its permissions are not known: build it with kuda build --seal
~~~

A program that an earlier compiler sealed has no record in its file either.
Build it again.

The record is not a signature. A person who can write the program file can also
write another record into it. Run only programs that you or someone you trust
built.

### Statuses

| Event | Status |
|---|---|
| The program ends | its own status |
| A signal ends the program | 128 plus the signal, with a line on standard error |
| A system call outside the seal | 159, and `cell-run: the kernel ended ./report: it made a system call that its seal does not allow` |
| A refusal or a wrong command line | 2 |
| The sandbox cannot be set up | 71, and the step that failed; the program did not start |

Nothing is printed for Ctrl-C (130) and a closed output (141). The kernel does
not report a refused file to `cell-run`. The program sees it as error 2, 13 or 30.

### Kernels with less

The command needs user namespaces and Landlock ABI 3 (Linux 6.2). If one is
missing, it stops with status 71. `--allow-weaker` starts the program anyway and
prints a line for each missing part. On a complete kernel the flag changes
nothing. Without Landlock, a program that does not declare `/fs:rw` also needs
`--seal=seccomp`.

### What the sandbox does not do

- A program with any `/net` permission uses the network of the host, also its
  local services. `/net/udp:rw` gives as much as `/net:rw`.
- There is no limit on disk space. `cell-run` applies baseline `setrlimit`
  caps before `execve` (`RLIMIT_NOFILE=1024`, `RLIMIT_AS=2 GiB`,
  `RLIMIT_NPROC=4096`, clamped without raising inherited hard limits) and
  supports `--timeout=<ms>` (exit status `124` on expiry).
- `.kuda.seal` carries a domain-separated `seal_sha256` binding the manifest
  body and the loadable ELF segment; `cell-run` verifies it from the open file
  descriptor before launch, though the program still installs its own seccomp
  filter at startup.
- Standard output and standard error always pass, also a terminal. The program
  has a session of its own, so that terminal is not its controlling terminal
  and it cannot put input into it. A Ctrl-C therefore reaches `cell-run`, and
  the program ends with it.
- A program with `/proc:exec` can start no other program: `proc.run` gives
  status 127.
- Devices in the folders do not open.
- `/env` and `/io/stdin` pass as a whole. You cannot name single variables.

### How it is set up

`cell-run` does these steps on itself, in this order, and starts the program
last. If one fails, the program does not start.

1. Read the record in the program and compare the flags with it.
2. Make new user, mount, PID, IPC and UTS namespaces, and a network namespace
   unless the program declares `/net`.
3. Make an empty file system in memory. Show in it the program (read-only), the
   `--ro` folders (read-only) and the `--rw` folders.
4. Let go of the file system of the host, and check that each path still leads to
   the same file or folder as in step 1.
5. Give up all capabilities and set `no_new_privs`.
6. Apply the Landlock rules: read and execute the program, read the `--ro`
   folders, and read and change the `--rw` folders. This repeats what the mounts
   already say, so one mistake does not open a folder.
7. Close all files except the three standard ones, give the program a session
   of its own and start it. The program then installs its seal, which therefore
   needs none of the calls above.

A program that prints one line takes about 0.35 ms from start to exit, and 2.1 to
2.6 ms under `cell-run` (the middle values of series of 200 runs on a busy machine
with Linux 6.18). About 0.4 ms of that is the network namespace.

## See what each function costs

`kuda facts` compiles a package in memory and prints one line for each
function of the program, largest first. It writes no file.

~~~kuda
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
~~~

~~~text
$ ./bin/kuda facts mean.kd
   code   frame      stack  calls  checks  loops  arena  function  [system calls]
    338     136        312      2       2      1     no  system.printNumber  [write]
    246     128        168      2       0      1     no  system.printText  [write]
    183      24         32      0       1      1     no  mean.Mean  []
    114      96        416      3       0      0     no  mean.main  [write]
     58      16         32      0       0      0     no  system.sys  [write]
     36      16         32      0       0      0     no  system.borrow  []
     31      16         32      0       0      0     no  system.readWord  []
functions=7 code=1006 file=1474 data=569424 stack=416
~~~

`code`, `frame` and `stack` are bytes. The last line gives the totals of the
program: functions, code in functions, size of the file, memory for variables
and arenas, and the deepest stack of `main`.

| Command | Effect |
|---|---|
| `kuda facts <file or folder>` | Print the table. |
| `kuda facts --json <file or folder>` | Print the facts file instead. |
| `--fn Name` | Only the functions with this name. `Name`, `Type.Name` and `pkg.Name` work, and a generic function gives one line for each instance. |
| `--all` | Also compile the functions of the package that `main` does not reach. A package without `main` always gets all its functions. A generic function that nothing calls has no code and no line. |
| `--platform=linux/arm64` | Facts of the arm64 program. |
| `kuda build --facts -o <out> <package>` | Build as usual and also write `<out>.facts.json`. The program is the same as without `--facts`. |

The same source gives the same facts file each time. `build --facts` does not
work together with `--instrument=counts` or `--tape`, because those programs
contain extra code.

### What the numbers mean

All numbers describe the machine code in the program. Nothing is estimated,
and nothing says how long a function takes.

| Fact | Meaning |
|---|---|
| `code_bytes` | Bytes of the function, from its first instruction to the end of its failure paths. The routines that print a check message are shared by the whole program and belong to no function. |
| `frame_bytes` | Stack that one call reserves for locals, temporary values and the registers that the function saves. A call takes 8 bytes more for the return address, or 16 where the function also saves a frame pointer: the functions of the bundled runtime, and a function with a `par` branch that uses its locals. On arm64 the return address is one of the saved registers, so a call adds nothing, and frames are multiples of 16 bytes. The Go-based compiler includes these bytes in its `frame_bytes`. |
| `stack_bytes_max` | Stack of the deepest chain of calls that starts at this function, with those 8 or 16 bytes for each call. `unbounded` if the chain can contain a recursive call. |
| `calls` | Functions that this function calls directly, each counted once. A function that is expanded at the call is not called: its code, its checks and its stack count for the function that contains it. |
| `expanded` | `true` if every call of the function was expanded, so the function has no code of its own. Its `code_bytes` and `frame_bytes` are 0 and its `address` is `null`. See "Small functions expanded at their calls". |
| `allocates` | Whether the function, or one that it calls, takes memory from the kernel at run time (`mmap`/`brk`) or opens/uses an `arena`. |
| `uses_arena` | Whether the function, or one that it calls, opens an `arena` or takes memory from one. Arenas live in memory that the program has from the start. |
| `system_calls` | Linux system calls that the function can reach, directly or through a function that it calls, when no check fails. |
| `failure_calls` | What a failed check adds: `writev` for the message and `exit_group` to stop. |
| `checks` | Run-time checks in the code: `bounds` for an index or a slice, `division` for a zero divisor, `assert` for `assert`, `error_number` for the range of the number in `fail`. |
| `loops` | Loops in the code of the function. |

A function that calls a function value, or can reach one that does, has the word
`unknown` for `stack_bytes_max`, `allocates`, `uses_arena`, `system_calls` and
`failure_calls`, because the compiler does not know the function in the value.
The JSON object then has `known_system_calls` too, the calls that need no
function value. `calls_a_function_value` marks a function that makes such a call
itself, and `checks` counts these calls as `function_value`.

Details that explain a number you did not expect:

- **Checks.** The compiler emits no check for overflow and none for `.val`,
  so there are no counts for them. It leaves out a bounds check that it can
  prove. An `assert` counts once, however many conditions it has. A `defer`
  with a check that runs at two exits counts twice.
- **Code.** Two checks on the same source line share one failure path. An
  instance of a generic function can therefore be smaller than an earlier one.
- **Stack.** The compiler counts a call as recursive if the functions call each
  other in a circle, whatever the program does at run time. It does not read
  `@stack_bound`. A failed check needs up to 64 bytes more for its message.
- **System calls.** A runtime function such as `system.sys` gets the number of
  the call from its caller. Its line lists the calls that this program passes
  to it.
- **Threads.** In a program with `par`, `chan`, `alt` or `net`, each function
  also checks its stack when it starts. That adds about 10 bytes of code, and
  gives every function both `failure_calls`. A library function can therefore
  be larger in a server than on its own.
- **arm64.** A system call has the name of the amd64 call that the runtime asks
  for, such as `open`, even where Linux/arm64 has only `openat`.

### The facts file

~~~json
{
  "format": "kuda-facts-1",
  "platform": "linux/amd64",
  "package": "mean",
  "program": {
    "file_bytes": 1474,
    "functions": 7,
    "code_bytes": 1006,
    "data_bytes": 569424,
    "stack_bytes_max": 416,
    "checks": 3,
    "startup_calls": ["writev", "exit_group"],
    "system_calls": ["write", "writev", "exit_group"]
  },
  "largest": [
    {"name": "system.printNumber", "code_bytes": 338}
  ],
  "functions": [
    {"name": "mean.Mean", "file": "mean.kd", "line": 4, "address": "0x400166", "code_bytes": 183, "frame_bytes": 24, "stack_bytes_max": 32, "calls": [], "allocates": false, "uses_arena": false, "system_calls": [], "failure_calls": ["writev", "exit_group"], "checks": {"bounds": 0, "division": 1, "assert": 0, "error_number": 0}, "loops": 1, "expanded": false}
  ]
}
~~~

This example shows one entry of each list. `largest` holds up to ten functions.
`functions` holds all of them, in the order in which they lie in the program.
`file` is the name that the message of a failed check shows, and `address` is
where the function starts in memory, or `null` for an expanded function.
`startup_calls` are the calls
of the code before and after `main`. The `system_calls` of the program contain
everything it can ask the kernel for, and are the same calls that `--seal`
allows. `stack_bytes_max` is a number, `"unbounded"` or `"unknown"`. `program` is
`null` for a package without `main`.

### Assert a fact

`@assert_fact` before a function states what its cost must be. A build, a
`run`, a `check` of a program or a `kuda facts` that measures something else
fails:

~~~text
tight.kd:3:1: KD3403 @assert_fact(frame_bytes <= 16) is false for mean.Mean: frame_bytes is 24
~~~

| Fact | Comparisons | Values |
|---|---|---|
| `code_bytes`, `frame_bytes`, `calls`, `checks`, `loops` | `==` `!=` `<` `<=` `>` `>=` | A whole number, also with a unit, such as `4KiB` |
| `stack_bytes_max` | the same | A whole number, or `unbounded`, which is above every number |
| `allocates`, `uses_arena` | `==` `!=` | `true` or `false`. `none` and `null` mean `false`. |
| `system_calls`, `failure_calls` | `==` `!=` `<=` | `none`, one name, or a string with names: `system_calls <= "read, write"`. `<=` means that the function can reach no other call. |

`=` means the same as `==`. One attribute can hold several assertions with
commas between them, and all must be true. The names are those of the table
above. `fused` is checked by the compiler's front end, see `@prove_fused`.

- `KD3403` means that an assertion is false. The message has the position of
  the attribute, the assertion and the measured value. A fact that is `unknown`
  is not true either: the message then names the call of a function value.
- `KD3404` means that the assertion cannot be checked: a fact that this
  compiler does not measure, such as `vectorized`, a value of the wrong kind,
  or an attribute that is not on a function. Earlier versions ignored all
  assertions except `fused`.
- `build` and `run` stop with status 2 and write no program. `check` of a
  program stops with status 1. `kuda facts` prints its table first and exits
  with status 1.
- An assertion on a generic function must be true for every instance in the
  program.
- The measured values are those of the platform that you build for. An
  assertion on bytes can be true for amd64 and false for arm64.
- The compiler checks the functions that are in the program. Use
  `kuda facts --all`, or run `kuda facts` on the library, to check the rest.
- `kuda check` and `kuda test` do not measure code and do not read these
  assertions. A build with `--instrument=counts` or `--tape` prints a note and
  skips them.
- An assertion adds no code. A function with an assertion is never expanded
  at its calls, so the assertion is about code that exists.

`kuda facts` exits with status 0 if everything is true, 1 if an assertion is
false and 2 if the command line is wrong, the package does not compile or a
function breaks its `@realtime` promise.

### Limits of this version

- A package must be one that `kuda build` accepts. The package `kudac` in this
  repository is larger than the size limit, so it has no facts of its own.
- `code_bytes`, `frame_bytes`, the calls, the stack, the checks and the system
  calls were compared with the disassembled amd64 programs, and `loops` and
  `uses_arena` with the source. For arm64 only `code_bytes`, `frame_bytes`, the
  calls and the stack were compared with the program.

## Verify a realtime function

An audio callback or a control loop must return before a deadline. One print
or one wait in a helper can make it late, and a test seldom shows that. Put
`@realtime` before the function. `check`, `build`, `run`, `test` and `facts`
then verify the function and everything that it can call:

~~~kuda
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
~~~

This program builds, because only `main` prints. Call `v.Report()` at the end
of `Render` instead, add `uses /io/stderr:wo` to `Render` and `mix`, and the
build stops with status 2:

~~~text
audio.kd:17 near 'mix': KD3405 mix is @realtime but can block in the system call write: mix -> Voice.Render -> Voice.Report -> system.printText
~~~

The message names the function with the attribute and the calls from it to the
cause. The way follows the source, so it also shows functions that the compiler
expands at their calls. The compiler stops at the first broken promise. A
function of the package that you compile has no prefix, others have the name of
their package.

| Argument | Promise |
|---|---|
| `max_stack = 4KiB` | The deepest chain of calls that starts at the function needs at most this many bytes of stack, the function included. It is a whole number, alone or with `B`, `KiB`, `MiB`, `GiB`, `KB`, `MB` or `GB`. The measured value is `stack_bytes_max` of `kuda facts`. |
| `alloc = 0` | No memory from an arena. The attribute promises this without the argument too. Only 0 is accepted. |

Both arguments can be left out: `@realtime` and `@realtime()` verify every
rule except the number of bytes. Put the attribute on the callback itself.
Its helpers need none. A helper that has one is verified on its own as well.

### What a realtime function cannot do

| Refused | Message after `mix is @realtime but` |
|---|---|
| More stack than `max_stack` | KD8003 `needs 5128 bytes of stack, 5064 of them in render, and max_stack is 4096: mix -> render -> fill` |
| A call that can come back to a function on the way, also with `@stack_bound` | KD8003 `reaches a recursive call, so its stack has no bound: mix -> walk -> walk` |
| An `arena` block, also one of fixed size | KD3405 `takes memory from an arena: mix -> grow -> system.Region.alloc_zeroed` |
| A system call that is not in the list below, such as `write` | KD3405 `can block in the system call write: ...` |
| A send, a receive or a new channel | KD3405 `can block in a channel operation: ...` |
| `par` | KD3405 `can block in par, which waits for its branches: ...` |
| `alt`, whatever its arms | KD3405 `can block in alt: ...` |
| `net.*` | KD3405 `can block in a network operation: ...` |
| `os.exit` | KD3405 `can end the program with os.exit: ...` |
| A call of a function value | KD3405 `calls through a function value, and that function can block: ...` |
| A function that declares `/fs`, `/net`, `/proc` or `/rand` after `uses`, even if it does not use it | KD3405 `declares /fs, and that access can block: ...` |

A call counts wherever it stands in the source: in a `defer`, in an error path
and in a branch that a condition never lets run.

KD3406 means that the compiler cannot verify the attribute as you wrote it: an
unknown argument, `alloc` with a value other than 0, a `max_stack` that is not
a number of bytes, two attributes on one function, or an attribute on something
that is not a function. The compiler never skips a promise that it cannot read.

### Which system calls count as blocking

Two system calls are allowed. Both read a number and return:

| Allowed | Used by |
|---|---|
| `clock_gettime` | `clock.mono_ns`, `clock.wall_ns` |
| `getpid` | `os.pid` |

Every other system call counts as blocking, because it can wait for a device,
another process or a lock in the kernel. These are the ones that the runtime
of this compiler can make today:

| Refused | Calls |
|---|---|
| Files | `open`, `close`, `read`, `write`, `writev`, `pread64`, `pwrite64`, `lseek`, `fstat`, `access`, `readlink`, `getdents64`, `mkdir`, `rename`, `unlink`, `ftruncate`, `fsync`, `dup2`, `pipe2`, `memfd_create` |
| Processes and signals | `fork`, `execve`, `wait4`, `kill`, `exit_group` |
| Network and events | `socket`, `bind`, `listen`, `accept4`, `connect`, `sendto`, `recvfrom`, `shutdown`, `getsockname`, `getpeername`, `getsockopt`, `setsockopt`, `poll`, `ppoll`, `eventfd2` |
| Threads and waiting | `clone`, `futex`, `sched_getaffinity`, `restart_syscall` |

A system call that a later version of the runtime adds is refused until
someone adds it to the first list. The list is the function `neverWaits` in
`kudac/standalone/realtime.kd`.

On macOS the compiler does not record which system call the runtime makes. It
refuses each function of the runtime that calls macOS, with the text
`can block in a system call of macOS`. `clock.mono_ns`, `clock.wall_ns` and
`os.pid` are allowed as on Linux.

### What the check does not prove

- **Time.** The compiler does not count instructions. A loop without an end, a
  loop that waits for an `atomic` value and a long computation pass.
- **Failed checks.** An `assert`, an index check or a division check that fails
  writes a message and ends the program. The check of a realtime function does
  not count this, just as `system_calls` in the facts leaves it out. Look at
  `checks` in `kuda facts` to see how many there are. The message needs up to
  64 bytes of stack more.
- **The machine.** Page faults, interrupts and the scheduler can stop any
  program. The compiler sets no priority and locks no memory.
- **Functions that nothing calls.** They have no code. A program prints
  `note: @realtime is not verified for mix, because nothing calls it` for each
  function of the package that you compile. `check` and `facts` of a package
  without `main` compile all functions, so they verify all of them, except
  generic functions without an instance.
- **One file of a package.** `check file.kd` without a `main` in the file only
  runs the checker. It prints a note. Check the directory.
- **Builds with a tape.** `--tape` adds calls that record the run. The build
  prints a note and skips the check. A tape build is for debugging.
- **The editor.** `kuda lsp` and `kuda mcp` do not compile, so they do not
  report a broken promise.

`--instrument=counts` still refuses a program with `@realtime` (KD3402).

The attribute adds no code. A program that passes has the same bytes as
without it. The stack is that of the platform you build for. Frames on arm64
are multiples of 16 bytes and can be larger than on amd64: leave room if you
build for both.

The Go-based compiler verifies the calls of a `@realtime` function, with or
without arguments, but it does not read the arguments. `max_stack` sets no
limit there: it takes the stack limit from `@budget(stack = ...)`. A function
with `@realtime(max_stack = 64B)` and a local array of 4 KiB builds there
without a message, so verify the stack with this compiler. The Go-based
compiler is stricter in one point: it refuses `assert`, `os.pid` and
`clock.wall_ns`, which it does not know. It removes a `println` that stands
directly in a `@realtime` function. This compiler refuses the function instead.

Run the suite with the compiler to test:

```sh
./bin/kuda run scripts/test_kudac_realtime.kd -- ./bin/kuda
```

## Record and replay a program

`build --tape` makes a program that can write everything the kernel tells it
to a file, the tape, and later run again from that file. The second run gives
the same output and the same exit status. The clock, the
environment, the arguments, files, standard input, network traffic and the
results of child programs all come from the tape. Use it to keep a run that
failed and repeat it as often as you need. This works for a server too: record
it while real clients use it, then replay the session without a client and
without a network. The replay can run on another computer: a tape from a
Linux/amd64 server also replays on Linux/arm64 and on a Mac.

```sh
./bin/kuda build --tape -o ./report report.kd
KUDA_RECORD=run.tape ./report july.csv < answers.txt
rm july.csv
KUDA_REPLAY=run.tape ./report
```

The last line prints what the second line printed. It needs neither the
arguments nor the input. It ignores any that you give.

| Variable | Effect |
|---|---|
| `KUDA_RECORD=<file>` | Run normally and write a new tape. An existing file is not overwritten. |
| `KUDA_REPLAY=<file>` | Run from the tape. |

Without a variable, or with both, the program prints how to set them and does
not run `main`. An empty value counts as not set. The program itself and its
children never see the two variables, nor those of "Look inside a replay".

A tape holds the arguments and everything the program read, so it can hold
passwords. It is created with mode 0600. Look at it before you send it to
anyone. Of the environment it holds only the variables that the program can
read, see below.

### Choose the variables on a tape

A tape is made to be sent to someone else, and the environment of a shell often
holds keys. A tape therefore keeps a variable only if the program names it. The
compiler collects the name in each call `os.env("NAME")` that it compiles into
the program: your functions, the packages they use and the runtime. A program
without such a call keeps no variable. You need no option for this:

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

`API_KEY` is not on the tape, neither its name nor its value.

If a program computes a name, as in `os.env(os.argv(1))`, the compiler cannot
know which variables it reads. A constant counts as computed too. The build then
stops and names the call:

```text
report.kd:4 near 'env': --tape cannot tell which variable os.env reads here: add --tape-env=NAME,... to keep the variables with these names on the tape, or --tape-env=all to keep the whole environment
```

| Option of `build --tape` | The tape keeps |
|---|---|
| none | the variables that the program names |
| `--tape-env=NAME,NAME,...` | these too |
| `--tape-env=all` | the whole environment, with every password in it |

- In a tape build, `os.env` finds the variables on the tape and no others, in a
  recording as in a replay. With `--tape-env=REGION`, `os.env(os.argv(1))`
  gives `none` for `API_KEY` even if it is set. The same program built without
  `--tape` finds it.
- A child of `proc.run` or `proc.spawn` gets the whole environment without the
  settings of the tape, as in a normal build.
- A variable that the program names is on the tape with its value, also if it is
  a password. The DeltaDB server names `DELTADB_PASSWORD`, so its tapes hold
  the password. A replay needs the value, because the program can do anything
  with it. Record with a password that you use nowhere else.
- Other ways to the environment are not covered. What a child prints to
  `proc.run` is on the tape, and so is what the program reads from a file such as
  `/proc/self/environ`. Arguments are on the tape as they are.
- If you replay a tape with a changed build that names one more variable, that
  variable is not on the tape and `os.env` gives `none`.
- A program can name 1,024 variables. The arguments and the kept variables take
  at most 2 MiB together. With more, a recording stops with status 72 before it
  makes the tape. Variables that are not kept do not count.
- Compilers up to 0.18.0 kept the whole environment. `kuda tape list` shows
  what an old tape has. A program that replays such a tape sees all its variables.

### What a replay does

Only two kinds of system call really happen in a replay: writes to standard
output and standard error, and the exit. All others return what the tape says.
Files are not opened, changed or deleted. No child starts, no signal is sent,
no socket is made, and a wait takes no time.

For each call, a replay compares what the program asks for with the tape: the
system call, each argument that is not an address, the path, and every byte to
be written, to any descriptor. A program that writes other bytes to a file is
therefore reported, although the replay does not write the file.

You can replay a tape with a changed build of the program. The replay runs as
long as the new build asks for the same things.

All problems below end the program with status 72. The event number counts
system calls from 1.

| Problem | Message on standard error |
|---|---|
| The program makes another call | `replay diverged at event 7: expected read, got open` |
| The same call with other arguments or bytes | `replay diverged at event 7: expected write, got write with different arguments` |
| The tape is too short | `replay stopped at event 7: the tape ends before write` |
| The tape was changed | `replay stopped at event 7: the tape is damaged` |
| Another file or version | `run.tape is not a Kuda tape`, or its version number |
| Another platform | `run.tape was recorded on platform 3, and this program replays tapes from linux/amd64 (1) and linux/arm64 (2)` |
| The tape cannot be written | `cannot write the tape (error 28)`; the program stops and does not go on without a tape |

After each of the first three messages, the program prints its place in the
source, for example `  at report.kd:31 in total`. See "Look inside a replay".

A change to one byte is always reported. If the byte belongs to the call
number or to the request, the message says that the replay diverged.

The recorder writes each event before the program continues. After a crash or
`kill -9`, the tape holds every call that had finished. A crash that the
program causes itself, such as a stack overflow, happens again in the replay
at the same point.

### Record a server

```sh
./bin/kuda build --tape -o ./server ./cmd/server
KUDA_RECORD=session.tape ./server &
# use it with any client, then stop it
KUDA_REPLAY=session.tape ./server
```

A server that you stop with a signal cannot record its own end. The tape then
ends after the last call that finished. The replay repeats everything up to
that point and stops with status 72 and a message such as
`replay stopped at event 616: the tape ends before ppoll`. A server that ends
by itself replays with its own exit status.

After you fix a bug, build again and replay the old tape. The first answer that
differs is reported as a divergence at its event number.

### Replay on another platform

| Program built with `--tape` for | Records | Replays |
|---|---|---|
| Linux/amd64 | yes | tapes from Linux/amd64 and Linux/arm64 |
| Linux/arm64 | yes | tapes from Linux/amd64 and Linux/arm64 |
| macOS on Apple Silicon | no | tapes from Linux/amd64 and Linux/arm64 |

For example, a server fails on Linux/amd64 and you want to look at the run on
your Mac:

1. Take the source that the server was built from.
2. Build it for the Mac, on Linux or on the Mac itself:

   ```sh
   ./bin/kuda build --tape --platform=darwin/arm64 -o ./server-mac ./cmd/server
   ```

3. Copy `server-mac` and the tape to the Mac and start the replay there:

   ```sh
   KUDA_REPLAY=session.tape ./server-mac
   ```

The program prints what the server printed and ends with the same status.
Stops, places, values and the messages about a divergence are the same too.
The Mac needs none of the files, ports or programs of the server.

A program that replays a tape sees the platform of the tape. `os.arm64()` and
`os.darwin()` return what they returned in the recording, so code that asks
them takes the same way.

These things can differ between the platforms:

- An address, such as the one that a stop prints for a slice. A program that
  prints an address itself diverges on another platform.
- A local for which a stop prints `?` on one platform can have its value on
  another, because each platform keeps other locals in registers.
- The sign of a NaN that an invalid operation makes. It is set on amd64 and
  clear on arm64. Only `math.f64_bits`, `math.f32_bits` and `math.copysign`
  show it.
- `os.image_sum()`, the digest of the program itself. It is not on the tape.
- A stack overflow. Functions have frames of another size on each platform. A
  replay can therefore reach the end of the tape before its own stack is full,
  or overflow a few calls earlier. macOS ends the program with SIGBUS and
  Linux with SIGSEGV. The line `and 218 more callers` can have another number.
- The names of source files in messages, if you build in another folder. In a
  folder with a `kuda.toml` they do not depend on where the folder is.

`KUDA_RECORD` stops a program for macOS with status 72 and this message:

```text
this program was built with --tape for macOS, where it can only replay: set KUDA_REPLAY=<file> to a tape from Linux
```

A tape has the calls and the data structures of Linux. To record on macOS, the
recorder would have to make each of these calls from functions of macOS.

### Look inside a replay

A replay can stop where you choose and show where the program is. These
settings work together with `KUDA_REPLAY`:

| Variable | Effect |
|---|---|
| `KUDA_REPLAY_UNTIL=<n>` | Stop before event `n`. |
| `KUDA_REPLAY_BREAK=<file>:<line>` | Stop when the program reaches this line. |
| `KUDA_REPLAY_BREAK=<file>:<line>:<count>` | Stop when it reaches this line for the `count`-th time. |
| `KUDA_REPLAY_TRACE=<file>` | Write a new file with one line for each event and its place in the source. |

The program below stops on the third day because `parts` is zero:

```text
$ KUDA_REPLAY=run.tape KUDA_REPLAY_BREAK=prices.kd:6:3 ./prices
day 1: 45
day 2: 80
replay stopped at prices.kd:6, time 3, before event 14
  at prices.kd:6 in report
    day = 3
    total = 70
    parts = 0
  from prices.kd:13 in main
```

The first line under the message is the place of the current call. Its
parameters and locals follow, and then one line for each caller. After 32
lines the rest is a number, such as `and 11 more callers`. A stop ends the
program with status 73.

A divergence, the end of a tape and a failed check print the place and the
callers too, without any setting. Their exit statuses stay as they are. A
failed check does so in a recording as well:

```text
prices.kd:3: division by zero
  at prices.kd:3 in share
  from prices.kd:6 in report
  from prices.kd:13 in main
```

The callers after a failed check are not on the tape. To see the locals at a
failed check, stop before the event that writes its message. That is the
`writev` near the end of the trace.

A trace has the lines of `kuda tape list` with a place after each one. It does
not change what the replay does.

```text
12 write result=1 bytes=0 at prices.kd:6 in report
13 clock_gettime result=0 bytes=16 at prices.kd:12 in main
```

The places are those of the program that replays. If you replay an old tape
with a changed build, you see the lines of the changed source.

#### What it means to reach a line

A stop needs a call: a function, a method, a print, or an operation on a
channel. The replay stops before it makes the first call that a statement has
on that line. This has some effects that you can see in the count:

- A print counts once, however many writes it makes.
- Two statements on one line count twice. An example is
  `if ready(n) { send(n) }` when `ready` returns true.
- In `a && f() || g()`, the calls of `f` and `g` count separately, because one
  can run without the other.
- Arithmetic, an assignment without a call, an atomic operation, and the start
  and the end of a `par` branch do not count.

If the line has no call, the replay takes the next line in the file that has
one and says so:
`replay stopped at prices.kd:12, the first call at or after line 11, before event 1`.

`<file>` is the end of the path that messages show: `main.kd` or
`deltadbd/main.kd`. The part must begin after a `/`.

These problems end the program with status 72. The first four are reported
before `main` runs, the last two when the program or the tape ends:

| Problem | Message |
|---|---|
| No such file | `KUDA_REPLAY_BREAK=price.kd:6: no function of this program comes from that file` |
| Two files with that name | `KUDA_REPLAY_BREAK=part.kd:2 names more than one file: a/part.kd and b/part.kd` |
| No call from there on | `KUDA_REPLAY_BREAK=prices.kd:15: no call at or after this line, the last one in prices.kd is on line 13` |
| A setting without a replay | `KUDA_REPLAY_UNTIL, KUDA_REPLAY_TRACE and KUDA_REPLAY_BREAK need KUDA_REPLAY=<file>` |
| The line was reached less often | `KUDA_REPLAY_BREAK=prices.kd:12:4 was not reached: the replay came to prices.kd:12 3 times` |
| The run has fewer events | `KUDA_REPLAY_UNTIL=23 was not reached: the replay ended at event 22` |

#### Stops in a program with branches

The number of the branch follows its place. The callers of a branch go on with
the function that contains the `par`:

```text
replay diverged at event 344: expected sendto, got sendto with different arguments
  at cmd/deltadbd/main.kd:1485 in send, branch 14
    fd = 8
    data = 0x54359d0 len 6
    p = 0
  from cmd/deltadbd/main.kd:1695 in respSession
  from cmd/deltadbd/main.kd:1979 in worker
  from cmd/deltadbd/main.kd:2000 in fourWorkers
  from cmd/deltadbd/main.kd:2007 in respPool, branch 5
  from cmd/deltadbd/main.kd:2036 in serve, branch 1
  from cmd/deltadbd/main.kd:2758 in run
  from cmd/deltadbd/main.kd:2765 in main
```

When every branch waits, the scheduler itself reads the clock and asks the
kernel which connections are ready. Such an event belongs to no branch. Its
place is `in the scheduler after` the last call that ran, and a stop then lists
where the others wait:

```text
  main waits at cmd/deltadbd/main.kd:2040 in serve
  branches 3-4, 15-47 wait at cmd/deltadbd/main.kd:1973 in worker
```

#### Which values you see

A stop prints the parameters and locals of the innermost function that are
integers, booleans, enums without data, `str` or slices. A text shows its
first 60 bytes. A slice shows its address and length. Structs, enums with data,
arrays, floats, optionals and references are left out. The values can include
passwords and the data of users, as the tape can.

A branch can use locals of the function around it. If such a local is in a
register that the branch uses for something else, the stop prints
`? (in a register that has another value now)`.

### Branches in a tape build

The order in which threads run is not on a tape. A tape build therefore runs
all branches of `par` on one thread, whatever `@budget(threads = N)` says. A
branch then changes only when the program waits, and the next one depends on
the clock and on which connections are ready. Both are on the tape.

This has four effects:

- Branches take turns. A recording uses one processor, so work that is spread
  over branches to save time takes longer.
- A loop that waits for another branch with an atomic, such as
  `while atomic.load_i64(&ready) == 0 {}`, gives the others a turn after every
  1,000 atomic operations.
- `io.read_stdin`, `proc.run` and `proc.spawn` let other branches run while
  they wait.
- A loop that waits for another branch without a wait and without an atomic
  hangs in the recording. An example is a loop that calls `fs.exists` until
  another branch has made the file. The compiler does not detect this. Put
  `alt { timeout(1ms) => {}, }` in the loop.

A program with `@budget(threads = 1)` runs in a tape build as it does in a
normal one. It gets no extra turns, so the second and third points do not
apply to it.

### What it costs

| Program | Size without | Size with `--tape` |
|---|---|---|
| One that prints a line | 0.7 KB | 40.1 KB |
| The DeltaDB server | 309 KB | 356 KB |
| This compiler | 6,230 KB | 6,385 KB |

A KB is 1,000 bytes here. The programs are for Linux/amd64. For Linux/arm64
the first one has 39.9 KB with `--tape` and the DeltaDB server 395 KB, and for
macOS 66.4 KB and 430 KB. On arm64, 16 bytes of code before each call in the
source ask whether the replay stops there. The DeltaDB server has 2,021 such
places.

Of these bytes, 39 KB are code that every tape build has. The rest is the
table of places: 9 to 12 bytes for each call in the source, including the names
and the locals. The program reads the table only for a stop, a trace or a
message.

Recording adds about 0.3 microseconds to each call, and 0.15 to 0.35
nanoseconds for each byte read or written. A call takes 40 bytes on the tape plus the bytes
that the kernel returned. Bytes that the program writes are not stored, only
their digest. Measured on one x86-64 machine with Linux 6.18 and ext4. A build
without `--tape` contains none of this code.

A server that answers small requests makes about seven calls and 600 bytes of
tape for each request. On the same machine, a recording DeltaDB server answered
120,000 GET requests per second from 8 clients on one processor. The normal
build answered 129,000 with 5 threads. Both numbers are the median of five
runs. The replay of those 1.5 seconds took 0.4 seconds.

A session in which one client sets and reads ten keys gives a tape of 39 KB
with 474 calls. The client waited 35 ms for its 20 answers while the server
recorded, and 36 ms without a tape. Most of this time is `fsync`. The replay
takes 1 ms on the same machine and 4 to 10 ms on a Mac with an M4 Pro.

### The format

All numbers are little-endian words of 8 bytes.

| Part | Contents |
|---|---|
| Header | The 8 bytes `KUDATAPE`, the version, 2, and the platform: 1 for linux/amd64, 2 for linux/arm64 |
| Event | number, request, result, size, check; then `size` bytes of data |

- `number` is the system-call number of Linux/amd64 on each platform. A
  program for Linux/arm64 makes another call for some of them, such as `openat`
  for `open`, and the tape still has `open`.
- `request` is a digest of the call and its arguments, as described above. The
  flags are those of Linux/amd64.
- `result` is what the kernel returned. A negative value is an error number.
- The data is what the kernel wrote into the memory of the program, as it wrote
  it. The layout differs between the platforms for `fstat` only.
- `check` is a digest of all events up to and including this one, and of the
  platform.

Event 0 is not a call. Its data holds the arguments and then the kept variables
that were set, each as `NAME=value`, in the order of the environment. Each
string ends in a zero byte. Its result is the number of arguments. The
result of `exit_group` is the exit status.

If a call returns data in more than one place, such as the bytes of a datagram
and the address of its sender, `data` holds the places one after the other.

The digest finds damage. It does not protect against someone who edits a tape
on purpose.

Earlier compilers wrote version 1. Its header has no platform and ends after
the version, and `check` covers the events only. Such a tape is from
Linux/amd64. New programs replay it on each platform, and `kuda tape` reads it.
For the same run, a tape of version 2 has 8 bytes more. A program that an
earlier compiler built cannot replay version 2 and says so.

### Read a tape

`kuda tape list` prints one line per event and then a summary:

```text
$ ./bin/kuda tape list run.tape
0 start result=1 bytes=21 args=1 vars=1 names=REGION
1 clock_gettime result=0 bytes=16
2 write result=5 bytes=0
3 exit_group result=0 bytes=0
calls=3 bytes=37 tape=221 platform=linux/amd64 exit=0
```

Each line has the event number, the system call, its result, and the number of
bytes that the kernel returned. The summary has the number of calls, the bytes
returned, the size of the tape, the platform of the recording and the exit
status. `exit=none` means that the
program did not end by itself. The command does not print the data, but the tape
file itself holds the arguments, the kept variables and all input.

The line of event 0 also has the number of arguments, the number of variables
and their names, never a value. A byte of a name that is not a plain character
is printed as `\x2c`, an empty name as `""`, and a string without an equals sign
as `?`.

`kuda tape diff` compares two tapes and prints the first event that differs:

```text
$ ./bin/kuda tape diff first.tape second.tape
first difference: data
< 1 clock_gettime result=0 bytes=16
> 1 clock_gettime result=0 bytes=16
```

The first line says what differs: `call`, `arguments`, `result`, `data`, or
`end of tape` if one tape is shorter. Two recordings of a program that reads
the clock differ at the first clock call. The tapes may have different versions
and platforms.

| Exit status | Meaning |
|---|---|
| 0 | `list` read the whole tape; `diff` found no difference |
| 1 | `diff` found a difference |
| 2 | Wrong command line, not a tape, or a damaged tape |

Both commands check the header and the digest of every event. For a damaged tape
they name the event, for example
`run.tape: the tape is damaged at event 7` or
`run.tape: the tape ends inside event 7`.

### Seal a tape build

With `--tape --seal`, the filter also allows the calls that the recorder makes
itself: `read`, `write`, `writev` and `exit_group`. The manifest then describes
the tape build and not the program that you ship. It says so in two more
fields:

```json
  "tape": "built with --tape: system_calls includes recorder_calls, which the recorder makes itself",
  "recorder_calls": [
    {"number": 0, "name": "read"},
    ...
  ]
```

Such a program opens its tape before the seal applies, so a program without
write access to `/fs` can still record. `--seal-deny` refuses the four calls of
the recorder in a tape build.

### Limits of this version

- `--tape` refuses `proc.exec`, because another program takes over.
- A child of `proc.spawn` writes to the terminal itself. Its exit status is on
  the tape and its output is not. `proc.run` returns the output to the
  program, so it replays in full.
- `--tape` supports package builds. `kuda run`, `kuda test` and the single-file
  driver do not accept it.
- A program for macOS replays and does not record. See "Replay on another
  platform".
- We ran the programs for Linux/arm64 in an emulator only.
- The program always has a stack of 8 MiB, whatever `ulimit -s` says. The
  tape uses file descriptor 200, so `ulimit -n` must be higher than that.
- A program that a signal ends has no exit event. Its replay stops with status
  72 at the end of the tape and not with the status of the signal.
- `@budget(stack)` is checked for the program as a normal build runs it. A wait
  in a tape build can need up to 1 KiB more. A branch has 1 MiB.
- Recordings and replays of `par` programs do not show errors that need two
  threads at the same time, such as a data race.
- If the program closes standard output and opens another file in its place, a
  replay prints what the program wrote to that file.
- A replay cannot stop at a line without a call, run backwards or change a
  value. A program that a signal ends, for example at a null pointer, prints no
  place.

## Serve an editor or an agent

`kuda lsp` answers language server requests and `kuda mcp` answers Model
Context Protocol requests. Both read standard input and write standard
output. They take no options and make no network calls. `kuda mcp` opens no
files. `kuda lsp` opens files for two purposes. To check a document, it reads
the other `.kd` files in the folder of that document. To answer
`textDocument/codeLens`, it starts `kuda facts` as a child process, which
reads the saved package.

```sh
request='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}'
printf 'Content-Length: %d\r\n\r\n%s' "${#request}" "$request" | ./bin/kuda lsp
printf '%s\n' "$request" | ./bin/kuda mcp
```

| | `kuda lsp` | `kuda mcp` |
|---|---|---|
| Framing | `Content-Length` header | One JSON object per line |
| Largest message | 1,048,576 bytes | 65,536 bytes |
| Largest source | 262,144 bytes per document, 128 open documents | 49,152 bytes per call |
| Largest reply | 1,048,416 bytes | 131,072 bytes |
| Status 0 | `shutdown`, then `exit` | End of input |
| Status 1 | `exit` without `shutdown`, or end of input without `exit` | |

A message or a reply above its limit gives the JSON-RPC error `-32602`, and
the server reads the next message normally. To free a document slot, send
`textDocument/didClose`.

A document that the server cannot check completely gets one `KD1000` diagnostic
instead of a partial result. The reasons are:

- The text is larger than 262,144 bytes.
- The source fills a table of the parser or the checker, for example with more
  than 250 comment lines in a row or 128 nested levels. See "Size limits".
- 128 other documents are open.

If an edit makes a document too large, the server drops its text and repeats
`KD1000` on each change. Send the full text or open the document again to
bring it back.

`kuda lsp` supports these methods. Any other request gets `-32601`, and any
other notification is ignored.

- `initialize`, `initialized`, `shutdown` and `exit`
- `textDocument/didOpen` and `didChange`, which publish diagnostics from the
  parser, `check` and `lint`, `didSave` and `didClose`
- `textDocument/hover`, which returns a declaration's signature
- `textDocument/documentSymbol`
- `textDocument/formatting`, for a result of up to 131,072 bytes. A larger
  document gets no edits, and `kuda fmt` rejects it too.
- `textDocument/codeLens`, see "Costs above each function"

The server announces `textDocumentSync: 2`, so a client can send only the text
that changed. Positions count lines and UTF-16 units, as the protocol
specifies. The server applies the changes of a notification in order and then
checks the document once. A change without a `range` replaces the whole text.
If any range is outside the document, the server answers with `-32602` and
applies none of the changes in that notification.

Each change checks the whole document again, together with the other files of
its package. The time grows with the size of the package. On one x86-64 host
a check took about 5 ms for a 6 KB document in a 23 KB package, 34 ms for a
103 KB document in a 113 KB package and 90 ms for a 9 KB document in a 459 KB
package. A document that is checked alone took 5 ms for 21 KB.

The extension in `editors/vscode` works with this server. Set
`kuda.lsp.command` to the path of the binary. See "Use the self-hosted server"
in `editors/vscode/README.md`.

The server checks a document together with the other files of its package,
so a name or a type that another file defines is not a problem. It shows only
the problems in the document itself.

- A folder is one package if all its `.kd` files name the same package and at
  most one has a `main`. This is also the rule of the lenses. Files that end
  in `_test.kd` and hidden files do not count. In any other folder, for
  example a folder of scripts, each document is checked alone.
- The text of the document is the one in the editor. The other files are read
  from disk at each check, also when the editor holds a newer text of them.
  Save a file to make its new names known to the other documents.
- The server cannot use the other files in four cases: one of them does not
  parse, one cannot be read, together they are larger than 1,048,576 bytes,
  or the folder has more entries than fit into a 65,536-byte list. It then
  checks the document alone and leaves out `KD2002` and `KD2005`, because
  another file could define the name or the type. A name that nothing
  defines is then not reported either.
- A document that is not a file on this machine is checked alone.

The server runs only the checker and does not compile. It does not report a
misuse of an imported package, an undefined variable or a form that the
native compiler does not support (`KD2415`). The `kuda_check` and
`kuda_verify` tools of `kuda mcp` have the same limits, and they check the
given text alone. Run `check` on the directory for the package result.
Diagnostics give the code, the range and the same message text that `check`
prints. The server
reads every document as Kuda source, so a `.kdm` file gets `KD1001`.

### Costs above each function

`kuda lsp` answers `textDocument/codeLens` with one line for each function of
the document:

~~~text
code 130 B · frame 32 B · no calls · no allocation · no system calls
code 113 B · frame 112 B · 3 calls · no allocation · write
~~~

The numbers are those of `kuda facts` for Linux/amd64. A lens is only a
title; it has no command.

- The numbers belong to the saved package. The server compiles it when the
  editor asks for lenses for the first time after the document was opened or
  saved, and keeps the result until the next save. While you type, the lenses
  move with their functions and keep the old numbers.
- A function that is in the text but not in the saved file has the title
  `not measured`. If a function that `main` does not reach does not compile,
  that function and those after it also have this title.
- A function that `main` does not reach is compiled for its lens only and has
  `not in the program` at the end. A generic function that nothing calls has
  the title `generic · not used in this package`. One with several instances
  shows its largest instance.
- `allocates (arena)` stands in place of `no allocation` for a function that
  uses an arena.
- The server compiles the folder of the document if all files in it name the
  same package and at most one has a `main`. Otherwise it compiles the document
  alone, as in a folder of scripts.
- If the package does not compile, if it needs more than 10 seconds, or if the
  document is not a file on this machine, there are no lenses and no error.
- The server answers no other request while it compiles.

On one x86-64 host the first answer took 240 ms to 320 ms for files of the
compiler and for DeltaDB's `main.kd`, and 80 ms for a library file of DeltaDB.
Later answers took 3 ms to 37 ms.

### Tools for agents

`kuda mcp` supports `initialize`, `ping`, `tools/list` and `tools/call`, and has
no resources or prompts. Notifications get no reply. Each tool takes the text in
`source`, not a path:

| Tool | Result |
|---|---|
| `kuda_check` | Parse and check result with codes, byte offsets and lines |
| `kuda_lint` | Lint findings and counts per rule |
| `kuda_fmt` | Formatted source |
| `kuda_verify` | Contract check counts and violations |
| `kuda_symbols` | Declarations with kind, line and byte range |
| `kuda_api` | Short help on a `topic`: `sugar`, `fmt`, `syntax`, `capabilities`, `errors` or `modules` |

To test both servers, run the fixture suite against a compiler:

```sh
./bin/kuda run scripts/test_kudac_native_serve.kd -- ./bin/kuda
```

## Build for Linux on arm64

`--platform=linux/arm64` writes a program for Linux on a 64-bit Arm processor.
It starts on kernels with pages of 4, 16 or 64 KiB. The compiler uses the same
[five methods](#speed-of-linuxamd64-programs) as for the other platforms, and a
failed check prints the same message. `--seal` and `--io=uring` are missing.
"Speed of macOS programs" lists what differs from amd64 in the generated code.
The programs ran in an emulator only, so there are no times for them.

Results are the same as on Linux/amd64, with these differences:

- An invalid operation on floats, such as `0.0 / 0.0`, gives a NaN with the
  sign bit clear. On amd64 it is set. `println` prints `nan` for both. Only
  `math.f64_bits`, `math.f32_bits` and `math.copysign` show the sign.
- Frames are multiples of 16 bytes, so `@budget(stack = ...)` and an assertion
  on bytes can need another number.

### Test these programs without an Arm machine

An emulator can run them. Set `KUDA_ARM64_RUNNER` to the path of a program that
takes a Linux/arm64 program and its arguments, for example `qemu-aarch64`:

```sh
export KUDA_ARM64_RUNNER="$(command -v qemu-aarch64)"
./bin/kuda run scripts/test_kudac_arm64.kd -- ./bin/kuda
```

This suite builds fixed programs and 600 generated ones for both Linux
platforms, runs them, and requires the same text and the same status. A number
after the compiler prints one generated program and its output. Without the
variable the suite reads the header and the instructions of the output and
builds the generated programs, but runs none of them for arm64.

`test_kudac_codegen.kd`, `test_kudac_vector.kd`, `test_kudac_darwin.kd`,
`test_kudac_format.kd` and `test_kudac_collections.kd` read the same variable. They then run their programs
on Linux/arm64 too, except one that starts itself, and print how many ran.
`test_kudac_mir.kd` reads it for the programs that it builds with and without
[`--mir`](#compile-through-the-intermediate-form). `test_kudac_tape.kd` and
`test_kudac_where.kd` run each case a second time for Linux/arm64, and
`test_kudac_tape_cross.kd` replays each tape on the platform that did not
record it.

An emulator on an x86-64 machine keeps the memory order of that machine, which
is stricter than that of an Arm processor. It says nothing about speed.

## Build for macOS on Apple Silicon

`--platform=darwin/arm64` writes a program for macOS on Apple Silicon. You
can build it on Linux or on the Mac, and the bytes are the same. The build
needs no Mac, Xcode, SDK, linker or `codesign`.

```sh
./bin/kuda build --platform=darwin/arm64 -o ./hello-mac examples/hello_cell.kd
./bin/kuda build --platform=darwin/arm64 -o ./lines-mac examples/wc_script.kd
./bin/kuda build --platform=darwin/arm64 -o ./kuda-mac kudac/standalone
```

Copy the files to the Mac with a tool that keeps the file mode, such as
`scp -p`, and start them. The third one is the compiler. On the Mac it builds
programs for the Mac by default, runs tests, serves editors and builds
itself.

The output is a Mach-O file with an ad-hoc signature, which Apple Silicon
requires of every program. An ad-hoc signature names no developer. The file
is not notarized, so use it on your own machines. To distribute a program to
others, sign and notarize it with Apple's tools.

### What is missing on macOS

The build stops with a message that names the feature and the platform:

| Feature | Message |
| --- | --- |
| `--seal`, `--io=uring`, `--instrument=counts` | `--seal is not supported on darwin/arm64` |
| `--facts` and `kuda facts` | Supported on `darwin/arm64`; reports imported `libSystem` functions in place of Linux system calls |
| Names of system calls in a message about `@realtime` | `can block in a system call of macOS`. See "Verify a realtime function" |
| `@assert_fact` on `system_calls` or `failure_calls` | `KD3404 @assert_fact: system_calls is not measured on darwin/arm64`. Assertions on the other facts are checked |
| `kuda get` without `git` | `kuda get` starts `git` for every module from the network, as before. There is no trust store on macOS that `std.https` can read. `--archive` needs no `git` |

`par`, channels, `alt`, `net`, `atomic` operations, `proc.run`, `proc.spawn`, `proc.exec`, files, standard
input, the environment and the clocks work. macOS on Intel processors is not
a target. A program built with `--tape` works, but it only replays tapes from
Linux. It stops when you set `KUDA_RECORD`. See
[Replay on another platform](#replay-on-another-platform).

### What is different on macOS

- Error numbers in a program are those of Linux, for example 39 for a folder
  that is not empty. A `match` on an error code needs no change.
- The main thread has a stack of 16 MiB. Linux uses `ulimit -s`, usually
  8 MiB. A stack that overflows ends the program with SIGSEGV on both.
- `clock.wall_ns()` has a resolution of 1 microsecond.
- `fs.fsync` asks the drive to empty its cache (`F_FULLFSYNC`), so it can take
  longer than on Linux.
- `proc.run` keeps the input of the child in a file. The file has a name for a
  moment, in the folder that `TMPDIR` names or else in `/tmp`. `kuda run` and
  `kuda test` build their program in the same folder.
- `fs.list` returns the record layout of Linux.
- An invalid operation on floats gives a NaN with the sign bit clear, as in
  [programs for Linux/arm64](#build-for-linux-on-arm64).
- `@budget(stack = ...)`, `max_stack` and `stack_bytes_max` count the stack of
  the program's own functions. What a function of macOS uses while it runs is
  not included.

### Tasks and the network on macOS

Programs with `par`, channels, `alt` and `net` need no change for macOS. Tasks
have the same limits as on Linux, such as 128 at the same time, and with one
thread they run in the same order. `@budget(threads = N)` sets the number of
threads, and without it there are four, as on Linux.

A thread with no task to run waits in `kevent` and uses no processor time. One
call of `kevent` says which descriptors the tasks wait for and returns those
that are ready, so many connections do not need a call each.

Error numbers of `net` and the bits that `net.poll` returns are those of Linux.
A write to a connection that the other side has closed returns an error and
does not end the program with SIGPIPE. These points differ:

- The first write after the other side has reset the connection returns 32 on
  macOS, where Linux returns 104 once and then 32. Treat both as closed.
- `net.close` ends the waits of other tasks for that connection with error 9
  on all threads. Do not close a connection with `fs.close`: a task that waits
  for it then waits until its time limit, or for good.
- A Mac drops some of the connections that wait for `net.accept` when more than
  128 of them wait. `net.dial` can then return 104, or succeed for a connection
  that the server never sees. Linux makes the client wait instead. Accept in
  several tasks if many clients connect at the same moment.
- macOS lets a program open 256 descriptors unless the shell says otherwise.
  Run `ulimit -Sn 4096` before you start a server with 1,000 connections.
- When a connection ends in the usual way, macOS keeps its port for 30 seconds
  on the side that closed first, and it has 16,384 ports for outgoing
  connections. A program that opens and closes more than about 500 connections
  per second for a long time can run out of them.
- `net.poll` can return up to 1 ms late when a descriptor has news that the
  caller did not ask for, such as an end that only `0x2000` reports.

We measured an echo server with one task for each of 64 connections and
messages of 64 bytes, on 127.0.0.1 of one Apple Silicon Mac with macOS 27.3.1.
The load came from a second Kuda program with four threads. The table has the
middle one of five runs of 5 seconds, and the range. The C server uses `kqueue`
too and ran three times. Other work ran on the Mac at the same time.

| Server | Requests per second | Range |
| --- | --- | --- |
| Kuda, `@budget(threads = 1)` | 271,000 | 218,000 to 281,000 |
| Kuda, `@budget(threads = 2)` | 216,000 | 214,000 to 221,000 |
| C, `cc -O2`, one thread | 243,000 | 191,000 to 266,000 |
| C, `cc -O2`, two threads | 217,000 | 217,000 to 218,000 |

So a second thread does not help a server that does nothing but echo. In both
languages, more than 90% of the processor time was spent in the kernel, where
two threads slowed each other down.

### How a program calls macOS

A program calls functions of `/usr/lib/libSystem.B.dylib`, such as `open`,
`write` and `fork`, as a C program does. It holds no kernel call (`svc`) of its
own. Apple keeps the functions of this library from one release to the next and
does not promise that for the numbers of the kernel calls. Programs from a
compiler without this change call the kernel directly, so build them again.

The file names only the functions that the program uses, three for one that
prints a text: `write`, `__error` and `_exit`. A program with tasks adds
`kqueue` and `kevent`, and with more than one thread `pthread_create`,
`os_unfair_lock_lock` and `os_unfair_lock_unlock`. One with `net` adds `socket`
and the functions that belong to it. A program built with `--tape` imports
eight functions, whatever it does: `read`, `write`, `open`, `close`, `fcntl`,
`mprotect`, `_exit` and `__error`. dyld, the loader of macOS, looks
them up before the program starts, and refuses to start a program when one is
missing. Then it makes the table of their addresses read-only. To see the names
on a Mac:

```sh
dyld_info -imports ./hello-mac
```

The table takes one page of 16 KiB in the file, so a small program has 33 KB
instead of 17 KB. The start of a program takes 0.03 to 0.07 ms longer. In all
it takes 1.0 to 1.5 ms on the Mac that we measured.

The file uses the form that Apple calls chained fixups and declares macOS 12.0
as the oldest version (`DYLD_CHAINED_PTR_64_OFFSET` requires macOS 12). All
functions that a program can name are in macOS 12.0 too: the newest is
`os_unfair_lock_lock`, from macOS 10.12. We ran the programs on macOS 27.3.1
only.

This section is about `kuda build -o`. The other form of the command,
`kuda build --target=native --platform=darwin/arm64 <file.kd> <output>`, builds
kernels that only compute a number and also binds `_exit` from
`libSystem.B.dylib` via chained fixups.

### Check a build on Linux

The suite builds programs for macOS, reads their headers and load commands,
and compares each page hash of the signature with the SHA-256 of the page. It
reads the names of the functions that a program imports, and fails for a name
that is not in the list `allowed` of the suite or for an instruction that
enters the kernel. A new function of macOS in the runtime needs an entry in
that list. The suite also checks the size of the code, the frames and the number of checks of a few
functions with `@assert_fact`. It runs none of the programs for macOS. It
builds the fourteen programs of the next section for the machine that it runs on
and compares their output. With an
[emulator](#test-these-programs-without-an-arm-machine) it also runs thirteen of
them for Linux/arm64, which uses the same code generator. The last one starts
itself, and the kernel of an x86-64 machine cannot start an arm64 program.

```sh
./bin/kuda run scripts/test_kudac_darwin.kd -- ./bin/kuda
./bin/kuda run scripts/test_kudac_darwin_tasks.kd -- ./bin/kuda
```

The second suite has the programs with tasks and the network. On Linux it
builds each one for both systems, runs the one for Linux and checks its output,
and reads the names that the one for macOS imports.

### Check a build on a Mac

First run the test programs of the suite on the Mac. Each one gives another
output or status if the compiler loses a register, a frame, a check or an
argument. The last two call macOS for files, folders, child processes, pipes
and clocks. The expected results are the same on Linux.

1. On Linux, build the suite for macOS:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./suite-mac scripts/test_kudac_darwin.kd
   ```

2. Copy `suite-mac` and `kuda-mac` to the Mac and make an empty folder
   `programs` next to them.
3. On the Mac, run the suite with the compiler and the folder:

   ```sh
   ./suite-mac ./kuda-mac ./programs
   ```

It prints fourteen `PASS` lines and exits with status 0. It starts only the
compiler and the programs that it built. `programs` then holds their sources
and binaries, and you can delete it.

Next run the cases for
[loops with vector code](#loops-that-handle-16-bytes-per-step). They cover
every length from 0 to 70 at every start offset from 0 to 17, overlapping
slices, ranges that end outside a slice, and slices that end where the memory
of the program ends. The suite on Linux writes the output and the status of
each program to a file, and the Mac must give the same.

1. On Linux, build the suite for macOS, and run it with a new folder as the
   second argument. It leaves the file `results.txt` there:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./vector-mac scripts/test_kudac_vector.kd
   mkdir ./vectors
   ./bin/kuda run scripts/test_kudac_vector.kd -- ./bin/kuda ./vectors
   ```

2. Copy `vector-mac`, `kuda-mac` and the folder `vectors` to the Mac.
3. On the Mac, run the suite with the compiler and the folder:

   ```sh
   ./vector-mac ./kuda-mac ./vectors
   ```

It ends with `399 passed, 0 failed` and status 0 after about two minutes.
It starts only the compiler and the programs that it built. Linux runs 407
cases, because eight of them need Linux, for example those for `--tape`.

Next run the programs with tasks and the network. An error in a scheduler can
show once in many runs, so the suite runs each program 20 times and stops at
the first run that differs from Linux.

1. On Linux, build the suite for macOS, and run it with a new folder as the
   second argument:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./tasks-mac scripts/test_kudac_darwin_tasks.kd
   mkdir ./tasks
   ./bin/kuda run scripts/test_kudac_darwin_tasks.kd -- ./bin/kuda ./tasks
   ```

2. Copy `tasks-mac`, `kuda-mac` and the folder `tasks` to the Mac.
3. On the Mac, run the suite with the compiler and the folder:

   ```sh
   ./tasks-mac ./kuda-mac ./tasks
   ```

It prints 22 `PASS` lines and `each program ran 20 times`, and exits with status
0 after about two minutes. A number after the folder sets another number of
runs. The programs listen on 127.0.0.1 only, on ports from 20000 to 29999. The
suite starts `/bin/sh` for the program that has 1,000 connections at the same
time, because that one needs more than 256 descriptors.

Next replay tapes from Linux. The suite on Linux records fourteen programs with
`--tape`, for Linux/amd64 and for Linux/arm64, and leaves the tapes and what
each program printed in a folder. The Mac must print the same.

1. On Linux, build the suite for macOS, and run it with a new folder as the
   second argument. Without `KUDA_ARM64_RUNNER` it records on Linux/amd64 only:

   ```sh
   ./bin/kuda build --platform=darwin/arm64 -o ./cross-mac scripts/test_kudac_tape_cross.kd
   mkdir ./tapes
   ./bin/kuda run scripts/test_kudac_tape_cross.kd -- ./bin/kuda ./tapes
   ```

2. Copy `cross-mac`, `kuda-mac` and the folder `tapes` to the Mac.
3. On the Mac, run the suite with the compiler and the folder. Give both with
   their full paths:

   ```sh
   ./cross-mac "$PWD/kuda-mac" "$PWD/tapes"
   ```

It ends with the number of replays and status 0 after about 12 seconds. The
number is about 750 with the tapes of both platforms. It depends on the length
of the folder's name, because the suite changes each byte of a tape that has
this name. The suite starts only the compiler and the programs that it built.

Then run these cases by hand. Start in the
folder of the bundle or the checkout, with the three programs from the start
of this section and the Linux compiler in `bin/kuda`. Save these two programs
as well:

~~~kuda
pkg calc

func Add(a: i32, b: i32) -> i32 { return a + b }

test "adds" { assert(Add(2, 2) == 4) }
test "adds wrongly" { assert(Add(2, 2) == 5) }
~~~

~~~kuda
pkg deep

func down(n: i64) -> i64 { return down(n + 1) + 1 }
func main() -> i32 { return down(0) as i32 }
~~~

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

`kuda build --target=browser <file.kd> <output.js>` writes one JavaScript
module from a file that imports `x.browser`. `kuda check --target=browser
<file.kd>` reports the same errors and writes nothing.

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

- `browser.Global()` is `globalThis`. A field of a `browser.Value` is a
  property of the JavaScript object.
- `browser.Object.{ ... }` is an object literal, `browser.Array(...)` is an
  array, `browser.New(class, arguments...)` is a `new` expression, and
  `browser.Type(value)` is `typeof`.
- `| e: browser.Value | { ... }` is a function value.
- The module runs in strict mode and calls `main` when it loads. Each Kuda
  name gets the prefix `kd_` in the module.
- The target refuses what it cannot translate and gives the position. For
  example, a variable without an initial value gives `browser bindings
  require an initializer`. A failed build writes no file.

## Speed of Linux/amd64 programs

The package compiler does five things to make Linux/amd64 programs faster.
They need no flag:

- It keeps the most used locals of each function in registers.
- It passes scalar arguments and results in registers and gives a function
  only the stack frame that it needs.
- It leaves out an index or division check when a stated rule proves that
  the check cannot fail.
- It expands a very small function at its calls.
- It handles 16 bytes per step in a loop that fills, copies or compares an
  array or slice (`sum` is retired per ADR-0013; short compares below 64 bytes
  stay scalar per ADR-0015).

Output for Linux/arm64 and macOS has all five, see "Speed of macOS programs".

The table shows the best of 15 runs, or of nine for the last line, on one
Intel Core Ultra 9 285 host. Other work ran on the host at the same time.
The first column was measured earlier on the same host. The last column also
used `-fno-tree-vectorize`. The last line compiles one fixed version of the
compiler's source.

| Program | Locals on the stack | Locals in registers | Now | `gcc -O0` | `gcc -O2` |
| --- | --- | --- | --- | --- | --- |
| Prime sieve | 490 ms | 144 ms | 112 ms | 488 ms | 96 ms |
| Recursive Fibonacci | 226 ms | 112 ms | 30 ms | 160 ms | 21 ms |
| FNV hash over 1 MiB, 200 rounds | 307 ms | 145 ms | 145 ms | 327 ms | 146 ms |
| Matrix multiplication | 75 ms | 18 ms | 15 ms | 44 ms | 14 ms |
| The compiler compiling itself | 2,968 ms | 596 ms | 471 ms | | |

Run-time checks that remain, messages, exit statuses and integer wrapping
are the same as before. The same input still produces the same bytes.

### Locals in registers

A local can live in a register when it holds one value of 8 bytes or less:
an integer, bool, float, enum, pointer or reference. These stay on the
stack:

- A local whose address the function takes, for example with `&mut x`.
- A local that a `par` branch or a `defer` body uses.
- Structs, slices, strings, optionals and arrays.
- Whatever is left when the registers run out. A local that is live across
  a call has five registers to compete for, or four in a program with `par`
  or channels. A local with no call in its scope has three more.

The compiler counts how often each local appears and multiplies by eight
for each enclosing loop. It emits every function three times: once to
count, once with the chosen registers, and once when it knows how large the
frame has to be.

### Calls and stack frames

The first four scalar parameters travel in registers and a scalar result
comes back in one. Everything else goes through a block that the caller
reserves. The functions of the bundled runtime keep all their parameters in
that block.

- A function that needs no stack slots has no frame.
- A function that calls nothing and needs at most 128 bytes keeps its slots
  below the stack pointer and does not move it.
- In a program with `par`, a function that calls nothing and needs at most
  1,024 bytes relies on the stack check of its caller.
- Statements such as `if n < 2 { return n }` at the start of a function run
  before its frame exists.

The registers that a function saves are part of its frame, so
`@budget(stack = ...)` includes them. An expanded function adds its locals
to the frame of its caller. If a budget does not hold that way, the
compiler builds the program again without expansion and with every
parameter in the block, and then checks the budget.

A program built with `--tape` is laid out differently, because a stop in a
replay walks the frames and reads the parameters. Every function there keeps
a frame pointer and a slot for each parameter, and no call is expanded. These
frames are larger. A stack budget is a promise about the program that ships,
so the compiler checks it on the frames of the normal build and then emits the
functions for the tape. A budget that holds in a normal build holds with
`--tape`.

### Checks that a proof makes unnecessary

An index into an array or slice is checked at run time. The compiler leaves
the check out only when it can prove that the index is at least 0 and less
than the length. It does the same for a divisor that it can prove is not 0.
Slice bounds such as `s[a..b]` always keep their check.

A proof uses facts of the form `a - b <= c`. Here `a` and `b` are integer
locals, lengths of slice locals or zero, and `c` is a constant. Facts come
from:

- `for i in a..b` and `for i, x in s`, inside the loop.
- The condition of an `if`, `while` or `guard`, on the path where it holds
  or fails. In `a && b`, the check in `b` can use `a`.
- An assignment such as `let half = n / 2`.

These loops need no check:

```kuda
for i in 0..s.len { sum += s[i] as usize }
for i in 1..s.len { same = same && s[i] == s[i - 1] }
while i < s.len && s[i] != 9 { sum += s[i] as usize; i += 1 }
```

A fact stops being used when it might no longer hold:

- An assignment to a local or slice drops the facts about it. `i += 1`
  shifts them instead, if the sum cannot wrap.
- A loop first drops the facts about everything that its body assigns.
- After an `if` or a `match`, only what holds on every path remains.
- A local whose address the function takes, or that a method is called on,
  has no facts. Neither do package variables and struct fields.
- An operation that could wrap gives no fact. For example `s.len - 1` wraps
  for an empty slice, so `while i < s.len - 1` proves nothing on its own.
  After `guard s.len > 0 else { return 0 }` it does.
- Code in a `par` branch keeps all its checks.

A proof that the compiler does not find costs time and nothing else: the
check stays. A common case is `for i in 0..n { sum += s[i] }` with no
comparison of `n` and `s.len`. Put `guard n <= s.len else { return 0 }`
before the loop, and the check goes away.

`--proof-opt` controls this:

| Option | Effect |
| --- | --- |
| `--proof-opt=on` | Leave out proven checks. This is the default. |
| `--proof-opt=off` | Check every index, so every loop handles one element at a time. Use it to compare a program with and without the proofs. |
| `--proof-opt=count` | As `on`, and print how many checks were left out and how many loops got [vector code](#loops-that-handle-16-bytes-per-step). |

```sh
./bin/kuda build --proof-opt=count -o ./app app.kd
```

```text
proof-opt: removed 3 of 6 index checks and 0 of 0 division checks
proof-opt: loops with vector code: 1
```

The numbers count places in the emitted code, so a function that is expanded
twice counts twice. A division by a literal other than 0 never had a check
and is not counted. In the compiler's own source 541 of 8,641 index checks go
away. Of the programs in the table, matrix multiplication gains about 12% of
its time from the proofs, the sieve about 2% and the hash nothing.

### Loops that handle 16 bytes per step

These three loops handle 16 bytes per step instead of one element:

```kuda
for i in 0..n { xs[i] = c }                                // fill
for i in 0..n { xs[i + at] = ys[i] }                       // copy
for i in 0..n { if xs[i] != ys[i] { return false } }       // compare
```

The program behaves as if each loop took one element at a time. That includes
slices that overlap and an index check that fails.

The compiler looks for these shapes and no others:

| Shape | The whole body of the `for` loop | Elements |
| --- | --- | --- |
| Fill | `xs[i] = c` | `bool` and integers of 1, 2, 4 or 8 bytes |
| Copy | `xs[i] = ys[i]`, both with the same element type | the same |
| Compare | `if xs[i] != ys[i] { ... }` without `else`, both with the same element type. The block can hold anything. | the same |

- `i` is a `usize`. The range can be `a..b` or `a..=b`. In `for i, x in ys`,
  `x` can stand for `ys[i]`.
- An index is `i` plus or minus `usize` values that the loop does not change:
  numbers, constants, variables, struct fields, `.len`, casts to `usize`, and
  products of these. `row * width + i` and `i - 1` are fine. `2 * i`, `n - i`
  and `ys[order[i]]` are not.
- `xs` and `ys` are arrays or slices, given by a name or by struct fields as
  in `self.data[i]`. A reference to an array works too.
- `c` is a value that the loop does not change. It can use arithmetic and
  casts, but no call, no element of an array, `/` or `%`.

A loop that differs in any point runs one element at a time, as before. So
does a loop in a `par` branch or a `defer` body, a fill or copy over a
constant range of fewer than 32 elements, and a compare covering fewer than 64
bytes.

The compiler emits the usual loop and puts a faster one in front of it. When
the program reaches the loop, the faster one does this:

1. It counts the elements in the range. Fill and copy do nothing below 8
   elements or 16 bytes; compare does nothing below 64 bytes (also after
   clamping to slice bounds). It leaves out the elements that lie outside a
   slice.
2. A copy compares the two addresses. If the target starts 1 to 15 bytes
   after the source, or 1 to 31 bytes on arm64, it does nothing, because each
   step would read bytes that it has yet to write. Every other overlap is
   safe.
3. It handles as many steps of 16 bytes as fit and moves `i` past them. A
   comparison stops before the step that holds a difference. On arm64 a fill
   and a copy take 32 bytes per step, after one step of 16 bytes if their
   number is odd.

The usual loop then does the rest: the last elements, the element that
differs, and an index check that fails, with the same message as before.

The table shows the best of 15 runs with 1 MiB of `u8`, 400 rounds, on the
Linux host described above. "Speed of macOS programs" has the numbers for a
Mac.

| Loop | One element at a time | 16 bytes per step | `gcc -O2` | `gcc -O2 -fno-tree-vectorize` |
| --- | --- | --- | --- | --- |
| Fill | 44.8 ms | 4.9 ms | 5.2 ms | 5.2 ms |
| Copy | 108.3 ms | 6.7 ms | 6.0 ms | 6.2 ms |
| Compare | 134.6 ms | 10.6 ms | 57.7 ms | 58.6 ms |

GCC calls `memset` and `memcpy` for the first two. These use wider registers
where the processor has them, so with 16 KiB of data they take half the time
of this code. A comparison of 40 bytes that differ in the first one takes
about 1.5 ns longer than before.

The code uses SSE2, which every x86-64 processor has, or NEON, which every
arm64 processor has. It adds 55 to 150 bytes for each loop on Linux/amd64 and
56 to 160 bytes on arm64. `--simd=scalar` leaves it out and keeps the proofs.
`--proof-opt=off` leaves out both. A program built with `--tape` or
`--instrument=counts` also handles one element at a time, because a replay
and a count refer to single iterations.

### Small functions expanded at their calls

A call has a cost even when the function does little. The compiler puts the
body in place of the call when all of this holds:

- The body is one `return` statement of at most 24 tokens. For a function
  that calls itself, any simple body of at most 40 tokens will do.
- The function returns one scalar value or nothing.
- The body has no loop, `match`, `defer`, `par`, `fail`, `?`, `assert` or
  print call, and no parameter or local above 32 bytes.
- The function is not generic and has no `@budget`, `@stack_bound`,
  `@assert_fact` or disk limit. A function with `@realtime` can be expanded.
- The call is not in a `par` branch or a `defer` body.

Expansions go at most five deep and add at most 2,400 tokens to a function.
Recursive Fibonacci grows from 1,282 to 3,570 bytes this way. A build with
`--instrument=counts` expands nothing, so its report counts every call. A
build with `--tape` expands nothing either, so a stop shows every call.

### Use measured counts

Loop depth is a guess. A shallow loop can run far more often than a deep
one. Give the compiler a counts report to use measured numbers instead.

```sh
F=kudac/standalone/testdata/pgo.kd
./bin/kuda build --instrument=counts -o ./counted $F
./counted 2> counts.txt
./bin/kuda build --pgo=counts.txt -o ./tuned $F
./tuned
```

This example is built to show the largest effect: about 410 ms without the
profile and 120 ms with it. Expect less from ordinary programs. The sieve,
hash and matrix programs in the table above compile to the same bytes with
and without a profile. Fibonacci gets larger and no faster. The compiler
built with a profile of itself executes 0.3% fewer instructions and is 13%
larger.

A profile changes two things: which locals get registers and which functions
are expanded. A simple function of up to 120 tokens is expanded if it was
called at least 1,000 times. A function that never ran is not expanded.
An entry counts when the package, function, line and loop number all match,
so make a new report after you edit the source. Functions without a matching
entry, and functions that never ran, use loop depth. When nothing matches,
the compiler prints a note and continues. The program's own lines in the
report file are skipped. You can append reports from several runs.

The build stops with KD3402 and writes no output when the file is missing,
has no `kuda-count` line, or has a damaged one. For a macOS program, make the
counts with a Linux/amd64
build, because `--instrument=counts` does not build for macOS. The form without
`-o` (`kuda build SOURCE OUTPUT`) and `kuda run` do not accept `--pgo`.

### Compile through the intermediate form

The compiler reads a function and writes its machine code in one pass.
`--mir` puts an intermediate form between the two, called MIR. It is a first
version, for people who work on the compiler and for programs with hot loops
over numbers. It is off by default, and a build without the flag produces the
same bytes as before.

```sh
./bin/kuda build --mir=count -o ./app app.kd
./app
```

`--mir=count` prints how much of the program used it:

```text
mir: 406 of 467 functions (86.9 percent) went through MIR, 61 fell back
mir: 27 fell back: a function of the scheduler
mir: 8 fell back: @assert_fact
```

A function that MIR cannot express is compiled as without the flag, so a
program that builds without `--mir` also builds with it. The program prints
the same text, stops at the same checks with the same messages and ends with
the same status.

| Flag | Effect |
| --- | --- |
| `--mir` | Use MIR for each function that it can express. |
| `--mir=count` | The same, and print the counts and the first reason of each function that fell back. |
| `--mir=print` | The same, and write the MIR of each function to standard output. |
| `--mir=verify` | The same, and check the MIR after it is built and after each pass. A broken rule stops the build. |
| `--mir=check:FILE` | Read MIR in the form of `--mir=print` from `FILE` and check it against the functions of the program. This writes no program. The status is 1 if a function breaks a rule. |

You can give the flag more than once, for example `--mir=count --mir=verify`.

This is a loop that multiplies each element of a slice, as `--mir=print`
writes it. Each value has one definition, and `phi` picks a value by the edge
that led to the block. The index check is gone because `i` stays below
`xs.len`:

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

MIR covers numbers, text, slices, arrays, structs, references, optionals,
results with `?` and `??`, `match` on numbers, text and enums without data,
`if`, `while`, `for`, `break`, `continue`, `defer`, `return`, `fail`, calls and
`print`. A function falls back when it uses `par`, `alt`, channels, `arena`,
network calls, atomics, vector values, matrices, `math` functions,
`@assert_fact`, a budget for disk writes, an enum with data, or a `match` with a
condition, a name for the value or a block that gives a value. It also falls
back when it needs more than 32,768 instructions, 2,048 blocks or 512 variables.

The passes compute constants, remove copies, repeated and unused work, and
move work that does not change out of a loop. In a loop that calls nothing and
has one exit, an index check that would run in each step runs once before the
loop, for the last index.

Measure your program before you decide. This is the best of seven runs on the
host of the table above, with other work running:

| Program | Without `--mir` | With `--mir` | `gcc -O2` |
| --- | --- | --- | --- |
| Prime sieve | 133 ms | 134 ms | 109 ms |
| Recursive Fibonacci | 34 ms | 38 ms | 23 ms |
| FNV hash over 1 MiB, 200 rounds | 162 ms | 161 ms | 162 ms |
| Matrix multiplication | 17 ms | 12 ms | 13 ms |

The compiler itself builds its source in 983 ms instead of 1,107 ms when it is
built with `--mir`. That is the best of 15 runs on one core. Three sets of 15
runs gave 11 to 16 percent less time.

What to know before you use it:

- It works for Linux/amd64 and Linux/arm64. The arm64 programs ran in an
  emulator only, so the times above are those of amd64. For a macOS program
  every function falls back, and the program has the same bytes as without
  the flag.
- `--tape`, `--instrument=counts` and a build of a library without `main` do
  not use MIR. `--pgo` has no effect on a function that goes through MIR.
- MIR has no vector code for a copy, a sum or a comparison yet. Over 1 MiB of
  bytes such a loop takes 7 times as long as without the flag for a copy or a
  sum and 24 times as long for a comparison. A loop that fills an array takes
  the same time.
- Frames have other sizes with `--mir`. When a stack limit or an
  `@assert_fact` does not hold because of that, the whole program is compiled
  without MIR. A limit that holds only with the smaller frames of MIR passes a
  build with `--mir` and stops one without it.
- `--facts` describes the code of that build. `kuda facts` has no `--mir`.

### Speed of macOS programs

Programs for macOS on Apple Silicon use all five methods of the list for
Linux/amd64: registers for locals, registers for arguments with exact frames,
proofs, expansion, and vector code. No flag is needed. The first table shows
the effect of the first four. It has the best of seven runs, or of five for
the last line, on one Apple Silicon Mac with macOS 27.3.1 and Apple clang
21.0.0. The last column also used `-fno-vectorize -fno-slp-vectorize`. The
last line compiles one version of the compiler's source on the Mac.

| Program | Locals on the stack | First four | `cc -O0` | `cc -O2` | `cc -O2`, no vectors |
| --- | --- | --- | --- | --- | --- |
| Prime sieve | 653 ms | 105 ms | 211 ms | 67 ms | 87 ms |
| Recursive Fibonacci | 266 ms | 37 ms | 134 ms | 64 ms | 66 ms |
| FNV hash over 1 MiB, 200 rounds | 714 ms | 192 ms | 276 ms | 193 ms | 193 ms |
| Matrix multiplication | 124 ms | 19 ms | 35 ms | 12 ms | 16 ms |
| The compiler compiling itself | 2,715 ms | 396 ms | | | |

The compiler for macOS is 4.0 MB instead of 6.37 MB. Fibonacci is faster than
the C program because the compiler expands the function into itself five deep.
Vector code then takes the sieve from 100 ms to 83 ms, because the sieve fills
an array of 4 million bytes, and changes the other four lines by less than 1%.

[Vector code](#loops-that-handle-16-bytes-per-step) changes the three loops
that have it (`sum` is retired per ADR-0013). This table shows the best of 15
runs on the same Mac. Each program repeats its loop 400 times over 1 MiB, or
25,600 times over 16 KiB. The time includes the start of the program, about
2 ms:

| Loop | Data | One element at a time | Now | `cc -O2` | `cc -O2`, no vectors |
| --- | --- | --- | --- | --- | --- |
| Fill, `u8` | 1 MiB | 95.1 ms | 5.3 ms | 4.8 ms | 4.7 ms |
| Copy, `u8` | 1 MiB | 191.4 ms | 8.5 ms | 6.7 ms | 6.9 ms |
| Compare, `u8` | 1 MiB | 200.3 ms | 9.2 ms | 10.2 ms | 97.9 ms |
| Fill, `u8` | 16 KiB | 95.3 ms | 5.1 ms | 4.9 ms | 4.9 ms |
| Copy, `u8` | 16 KiB | 142.0 ms | 5.6 ms | 5.5 ms | 5.3 ms |
| Compare, `u8` | 16 KiB | 190.8 ms | 9.3 ms | 9.8 ms | 93.7 ms |

The C compiler calls `memset` and `memcpy` for a fill and a copy.

Short loops: a copy of 16 bytes takes 2.6 ns instead of 6.6 ns, and a fill of
64 bytes 2.8 ns instead of 17 ns. Below 16 bytes the time stays about the
same, with up to 1 ns more. A comparison can lose time when the first
difference is among the first 16 bytes: with 16 bytes that differ in the last
one it takes 13.7 ns instead of 10 ns.

What differs from Linux/amd64, here and in programs for Linux/arm64:

- A local that is live across a call has ten registers to compete for, x19 to
  x28, or nine in a program with `par` or channels, where x19 holds the worker.
  A local with no call in its scope has six more, x8 to x13.
- The first eight scalar parameters travel in registers, x8 to x15.
- Registers that no local wants can hold the address of a package variable or
  a large constant that a loop uses.
- On macOS, a function that calls nothing and needs at most 128 bytes keeps
  its slots below the stack pointer. Apple's rules for arm64 allow this. Linux
  promises nothing about that memory on arm64, so such a function moves the
  stack pointer there.
- `@assert_fact` and `@budget(stack = ...)` measure the new code. Most
  frames, code sizes and numbers of checks are smaller than before, so an
  assertion that failed for arm64 can now hold.

Run-time checks that remain, their messages and exit statuses, and integer
wrapping are the same as before.

## Fetch a module

`kuda get` puts a module into the module cache, where `check`, `build` and
`run` find it. On Linux it fetches a public module on GitHub with `git` if `git`
is installed. Without `git` it uses its own HTTPS client, so a machine with only
the `kuda` binary can build a project with dependencies.

```sh
./bin/kuda get github.com/odvcencio/deltadb@v0.5.0
./bin/kuda get
```

The second form fetches each module in the section `[dependencies]` of the
`kuda.toml` in this folder. A module that is in the cache already is not fetched
again: `kuda get` prints `cached:` and uses no network.

| Module | How it comes |
| --- | --- |
| `github.com/<owner>/<repo>`, public, on Linux, with `git` on the `PATH` | with `git clone` |
| the same module without `git` on the `PATH`, or with `--https` | as an archive from `codeload.github.com`, with [`std.https`](#fetch-a-file-over-https) |
| any module with `--archive <file.tar.gz>` | from an archive on the disk, without a network |
| a private module, `--repo <url>`, another host, `--git`, a commit or a pseudo-version, or any module on macOS | with `git`, so `git` must be on the `PATH` |

The line that `kuda get` prints ends with the way that a module came from the
network: `(with git)` or `(over HTTPS with the built-in client)`.

To find `git`, `kuda get` looks for a file that you can start with that name in
each folder of `PATH`. An empty part of `PATH`, which stands for the current
folder, does not count. `--https` uses the built-in client even if `git` is
there. It takes only a public module `github.com/<owner>/<repo>` with a tag or a
branch, on Linux, and ends with status 2 for any other module.

The version is a tag. If there is no such tag, `kuda get` takes the branch of
that name. If both exist, `git clone` takes the branch, and the built-in client
takes the tag.

On macOS `kuda get` uses `git` for every module from the network, because
`std.https` cannot read the trust store of macOS yet. `--archive` works there.

`kuda get` never changes from one way to the other after an error. If `git`
fails, or the server cannot be reached, or its certificate is not valid, it
prints the reason and stops with status 1. The built-in client does not work in
these cases, so install `git` for them:

- The machine has no file `/etc/ssl/certs/ca-certificates.crt`.
- The network needs a proxy, or has only IPv6. `std.https` supports neither.
- The version has a character that cannot stand in an address, such as `%`.

**Nobody outside this project has reviewed the built-in TLS client.** `git` uses
the one of your system, and that is why `kuda get` prefers `git`. `kuda get`
compares a module with no known digest, so in both cases the connection is what
protects you from a changed module.

After a module that came as an archive, `kuda get` prints the SHA-256 of the
archive and the commit that the archive names. Nothing checks that commit.

```text
fetched: github.com/odvcencio/deltadb@v0.5.0 -> cache/github.com/odvcencio/deltadb@v0.5.0 (over HTTPS with the built-in client)
  sha256 ba5537225552af529d80b86346e3490220afea5eb17738f1c3b4fa1f09b748dd
  commit 3a44dc627da512edb6b7e193cdfc9691fb6ac8b1
```

The archive has the same files, bytes and modes as a clone without its `.git`
folder. There is one exception: GitHub applies the attributes `export-ignore` and
`export-subst` of a `.gitattributes` file, which leave files out or change them.
Use `--git` for a module that has them. Submodules are missing in both cases.

### What an archive may contain

`kuda get` treats the archive as hostile. It unpacks it into a temporary folder
beside the final one and renames that folder at the end. After an error it
prints the reason, removes the temporary folder and stops with status 1.

- An entry is a file, a folder or a symbolic link. A hard link, a device or a FIFO
  is refused.
- All paths start with one folder, which is left out. A path that is absolute, or
  has a part that is empty, `.`, `..` or `.git`, is refused, and so is a path that
  occurs twice.
- A path or the target of a symbolic link with a backslash is refused. A
  backslash is a byte of a name on Linux and macOS and parts two names on
  Windows, so the same archive would give two trees.
- The target of a symbolic link must stay in the module. Its `..` parts must come
  first, so `../a/b` is accepted and `a/../b` is refused. The links are made after
  all files, so no file can land behind one.
- A file gets mode 755 if its owner may start it, and else 644. A folder gets 755.
  The umask takes bits away, as with `git`. Owners and times are ignored.

| Limit | Value |
| --- | --- |
| Compressed archive | 256 MiB |
| Unpacked archive | 1 GiB |
| Unpacked size, compared with the compressed one | 100 times, after the first 16 MiB |
| Entries | 100,000 |
| Bytes in a path | 4,096, together with the folder of the cache |
| Folders in each other | 128 |
| Symbolic links | 4,096, with 1 MiB for their paths and targets |

DEFLATE can turn 1 byte into 1,032, and source code gives 3 to 10. So a file of
more than 100 is made to fill the disk, and `kuda get` stops soon after 16 MiB.

This suite tests the unpacking without a network:

```sh
./bin/kuda run scripts/test_kudac_archive.kd -- ./bin/kuda
```

It also tests which way `kuda get` takes, with a made-up program `git`.

## Resolve dependencies offline

To use the DeltaDB client, declare the module in `kuda.toml`.

```toml
[dependencies]
deltadb = "github.com/odvcencio/deltadb@v0.5.0"
```

Use `import deltadb.client` and call `client.Port(b"localhost:5432")`.
For local development, run the compiler with
`KUDA_REPLACE=deltadb=../deltadb` or set `deltadb = "../deltadb"`
under `[replace]`. The resolver tries the environment override first, then
the manifest override, an explicit `{ path = "../deltadb" }` dependency
and finally the requested version in the module cache. Override keys may
be aliases or full module paths. Relative paths start at the importing
manifest's directory.

Set `KUDA_MOD_CACHE` to choose the cache. The default is
`$XDG_CACHE_HOME/kuda/mod` or `$HOME/.cache/kuda/mod`. The compiler checks
`private/<module>@<version>` before `<module>@<version>`. It reads local
files only. A missing cached version or a mismatched cache manifest
produces KD5014. The native compiler requires matching dependency and
package names. It rejects conflicting versions and does not negotiate a
version or fetch modules. [`kuda get`](#fetch-a-module) fills the cache, also
without a network: `kuda get <module>@<version> --archive <file.tar.gz>`.

`check`, `verify` and native builds diagnose source import
cycles (KD5001), unknown embedded modules (KD5002), missing or relative
imports (KD5003), access outside the parent of an `internal` package
(KD5004) and mixed package declarations (KD5005). `pkg` checks the
manifest graph, capabilities and lockfile, and does not read the imports of
the sources. Run `check` on the source directory for that.

## Check a manifest

Run `./bin/kuda pkg path/to/project` to inspect a package. The Linux
driver scans regular Kuda sources under `src` when present, or the package
root otherwise. It skips hidden directories, nested projects and test
files. A native package build checks the declared capabilities of its
inputs, including local imports, before writing the executable. An
explicit empty `allow` list denies every capability. Unknown requests
cannot use a process-execution grant.

Use `check --json path/to/kuda.toml` for a machine-readable manifest
result. Checking or verifying a directory with a manifest checks the
manifest before the source. For a file that declares `func main`, the
permissions are checked as in a build. `/proc:exec` permits process execution.
`/proc:rw` does not grant that permission.

When `kuda.lock` is present the driver checks manifest and source digests.
An unlisted compiler input or changed content fails with KD5010. Version 2
also checks declared permission paths and modes, the four package budget
maxima, exported `@no_panic` functions and exported `@shareable` types.
KD4305 reports broader permissions or lost contracts. KD4306 reports
unapproved unsafe permissions. The driver reads canonical version 1 and
2 locks with package-local source basenames. It does not infer every
implicit permission, regenerate locks, or enforce all workspace policies.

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
lowers reachable functions, and writes an AMD64 or ARM64 ELF directly. It uses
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

Run the following from a clean Linux/amd64 Kuda checkout with the preview compiler
on your path. The destination must be new. The packager runs the verifier,
includes the Git revision, and rebuilds from the packaged sources. It
runs the native I/O and language tests from the bundle before creating
the archive. Install `qemu-aarch64` to run the ARM64 fixtures as well.
Without it, the tests still check the ARM64 executable headers.

```sh
kuda build -o "$TMPDIR/package-native" scripts/package_selfhost_native.kd
"$TMPDIR/package-native" "$(command -v kuda)" ./dist/standalone
```

Add `--both` after the output directory to require the ARM64 compiler
archive as well. This requires `qemu-aarch64` on the packaging host. The
ARM64 compiler must reproduce itself and the original AMD64 compiler.
The release task runs this mode by default.

Use a seed with the standalone command driver and native grammar
generator. The first three builds use the supplied grammar and runtime
sources. The fourth uses the rebuilt compiler's embedded copy. Stages
two through four must match byte for byte.

## Scope and trust

This preview runs on Linux/amd64 and Linux/arm64. You can build it for macOS
on Apple Silicon. There is no archive for macOS. The initial
seed was bootstrapped with the earlier Go-based Kuda native compiler.
The compiler in this archive generates its parser tables in Kuda.
Rebuilding from the packaged sources requires only the supplied ELF. A fixed
point establishes reproducibility for the given seed. Verify the seed's
provenance independently before trusting it.

Use trusted programs. This compiler implements the language subset used
by its own sources and the DeltaDB server. It checks access to runtime
operations against the entry function and implements bounds checks,
thread counts and scoped disk-write limits. The checker validates
capability signatures, schema entries and direct local handle operations.
It can flag a leak when distinct branches each close a handle. It does
not track every alias or transfer across calls. It lacks complete
workspace policy enforcement, complete borrow and race analysis, formal
verification and diagnostic coverage. Its editor and agent servers support
fewer requests than the Go-based ones. Unsupported syntax
can fail or compile differently. The full compiler's release checks still
apply.

The loader orders regular `.kd` files by name and skips `*_test.kd` in
directories. Pass a test program explicitly to build it. Imported packages
must have distinct final names in a program.

## Bundled libraries

The compiler includes `std.text`, `std.crypto`, `std.sort` and `x.turboquant`.
The following libraries load when imported. Both `import std.wire` and
`import "std/wire"` select the bundled library. A project can use its own
`wire` package when it does not also import `std.wire`.

- `std.base64`, `std.cbor`, `std.collections`, `std.core`, `std.csv`, `std.decimal`, `std.http`, `std.json`
- `std.https`, `std.tls`, `std.x509`, and the packages below them: `std.aead`,
  `std.bigmod`, `std.ec`, `std.rsa`, `std.sha512`, `std.x25519`
- `std.flate`, `std.fs`, `std.tar`
- `std.math`, `std.math3d`, `std.path`, `std.plan9`, `std.pqc`, `std.sci`
- `std.space`, `std.task`, `std.time`, `std.toml`, `std.url`, `std.wire`, `std.xml`
- `x.media`, `x.netplay`, `x.scene3d`, `x.slides`, `x.textlayout`, `x.web`

Run a sample of the bundled libraries from the unpacked archive.

```sh
./bin/kuda build -o ./libraries kudac/standalone/testdata/libraries.kd
./libraries
```

This smoke test exercises selected functions. Some APIs require language
features outside the standalone compiler's current subset. For `std.cbor`,
`std.csv`, `std.toml` and `std.xml`, run `scripts/test_kudac_stdlib.kd` below.

`std.collections` has maps, sets, vectors, rings, heaps and lists over memory
that the caller provides. This program counts words:

~~~kuda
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
~~~

A key is an integer, a `str` or an enum with an `impl` of
`collections.TableKey`. A struct cannot be a key, because the map compares keys
with `==`. A program that uses another type as the key stops at its first call
of a map function:

~~~text
app.kd:7 near '(': KD2802 type bool does not satisfy trait bound TableKey (in stdlib/collections.kd:221)
~~~

One suite runs a program for each type of the module and compares the output
with that of the Go-based compiler.

```sh
./bin/kuda run scripts/test_kudac_collections.kd -- ./bin/kuda
```

`std.flate` unpacks gzip files and DEFLATE data, and checks the CRC-32 and the
length of a gzip file. `std.tar` reads tar archives: ustar, pax and GNU long
names. Neither of them packs. Both work on pieces and take no memory of their
own, so a program can unpack a file of any size while it arrives. This function
unpacks a small file that is in memory:

~~~kuda
import std.flate

// About 120 KB, so it is a package variable.
var z: flate.Reader

func Gunzip(data: []u8, out: []mut u8) -> usize ! flate.FlateErr {
    flate.StartGzip(&mut z)
    return flate.Unpack(&mut z, data, out)?
}
~~~

The comments at the top of `stdlib/flate.kd` and `stdlib/tar.kd` have the loops
for pieces. `std.tar` refuses paths and links that leave the archive. It cannot
know what is on the disk, so make the links after all files, and create each file
as a new one. On one Intel Core Ultra 9 285 host `std.flate` unpacks source code
at 290 to 390 MiB/s, depending on the load, as fast as `gzip -d`.

`std.base64` provides zero-alloc RFC 4648 Base64 encoding and strict decoding
(`EncodedLen`, `DecodedMaxLen`, `Encode`, `Decode`, `EncodeURL`,
`EncodeURLRaw`, `DecodeURL`, returning `Base64Err` with `BadLength`,
`BadByte(usize)`, and `Short`). `Decode` requires `src.len % 4 == 0` and
rejects misplaced padding and non-zero trailing bits; `DecodeURL` accepts
padded or unpadded URL-safe (`-_`) input.

`std.crypto` adds `ConstantTimeEq` (alias to `@constant_time ConstTimeEq`)
and `HmacSha256Hex` (lowercase hex RFC 2104 HMAC-SHA256 into a `>= 64`-byte
buffer, failing `28` / `ENOSPC` if short) alongside existing `HmacSha256` and
`HmacSha256Into`.

`std.fs` adds zero-alloc filesystem helpers on top of the runtime primitives:
`DirIter` (`DirStart`/`DirNext` over `fs.list` `linux_dirent64` records,
skipping `.` and `..`), `CopyFile`, `CopyExecutable` (`0755`), `CopyTree`
(bounded depth `<= 16`, preserving symlinks; fails with `ENOSPC` if a single
directory exceeds 16 KiB of entries), `RemoveAll` (bounded post-order delete),
streaming `Sha256File`, `ReadFileAll` (reads up to `fs.fsize`, failing `28` /
`ENOSPC` if `dst` is too small), `WriteFileAtomic` (writes `<path>.tmp.<16-hex>`
from `os.random`, calls `fs.fsync`, and renames into place, unlinking the temp file on failure),
and `TempDir` (creates `/tmp/<prefix><16-hex>` from `os.random`).
`WriteFileAtomic` and `TempDir` need `/rand:ro` for that name. Importing
`std.fs` binds `fs`, so callers that also call builtin `fs.*` should write
`import std.fs as stdfs`. `std.http` adds `SendFileStream(fd, status, mime,
extraHeaders, filePath)` to stream files of any size in 8 KiB `fs.pread`
chunks via `net.write_timeout` without buffering the whole file in RAM, and
`ReceiveLimit(fd, buf, timeoutMs, maxBytes)` to limit the whole wire request to
`min(maxBytes, buf.len)` bytes, including headers and any chunk framing.
The request line and headers still have a 16 KiB limit. Each read uses
its own timeout. `std.url` provides zero-allocation URL parsing
(`Parse`, `URL`, `UrlErr`, `QueryParam`) and RFC 3986 percent-encoding
(`PercentEncode`, `PercentDecode`). `Parse` accepts HTTP, HTTPS and Unix socket
URLs. Use brackets around IPv6 hosts. A URL with user information is rejected.
The runtime also exposes `fs.rmdir`,
`fs.chmod`, `fs.mode` (`/fs:ro`, POSIX `st_mode`), `fs.symlink`, `fs.readlink`,
and `clock.sleep_ms` (`EINTR`-safe `nanosleep`) on Linux (x86-64 and arm64) and
macOS (`libSystem`). `std.https` adds `Client.status`, `Client.headEnd`, `ResponseHeader`, `Do`, and
`DoFrom` for custom HTTP methods, validated extra headers, request bodies,
`301`/`302`/`303`/`307`/`308` redirects, zero-allocation case-insensitive
response header lookup (read before chunked `Read` reuses `c.buf`), and non-200
status inspection while keeping `Get` and `GetFrom` unchanged.

`Do` and `DoFrom` follow one redirect. If it goes to another host or to another
port, only these fields of `extra_headers` go along: `Accept`,
`Accept-Language`, `Content-Type`, `Content-Language`, `Content-Encoding` and
`User-Agent`. Every other field, such as `Authorization`, `Cookie` or
`X-Api-Key`, goes to the host and port of the first request only. A redirect
on the same host and port carries every field. The request body goes along in
both cases, except after a `303`, which becomes a `GET` without a body. To send
another field to a second host, send the request to that host's URL.

`std.pqc` has SHA3-256, SHAKE256 and the reductions and transforms of ML-KEM.
One thing is different from the Go-based toolchain: `@constant_time` has no
effect in `check` and `build`. This compiler does not verify that the machine
code takes the same time for each secret. Do not rely on it for secret keys.

`std.space` gives positions, directions, transforms and colours a type that
names their space, so a call that mixes two spaces does not build. Its suite
runs from the unpacked archive.

```sh
./bin/kuda run scripts/test_kudac_space.kd -- ./bin/kuda
```

The input functions in `std.cbor`, `std.csv`, `std.decimal`, `std.http`, `std.json`,
`std.path`, `std.text`, `std.time`, `std.toml`, `std.wire` and `std.xml` report
typed errors. See "Typed errors" below and `stdlib/README.md` for the rule. Older names
with an optional, `0` or `-1` still work and are marked `@deprecated`, so
`check <dir>` names the replacement for each call. One suite covers the typed
functions of all eleven modules.

```sh
./bin/kuda run scripts/test_kudac_stdlib.kd -- ./bin/kuda
```

The test block of one of these modules runs with `kuda test stdlib/json.kd`.
`std.text`, `std.crypto`, `std.sort` and `x.turboquant` are part of every
program, so `kuda test` refuses their source files with
`cannot extend bundled package`. The suite runs a copy of `stdlib/text.kd` under
another package name.

## Fetch a file over HTTPS

`std.https` fetches one file with TLS 1.3 and checks the certificate of the
server. It is written in Kuda and starts no other program.

**Nobody outside this project has reviewed this code.** It passes the published
test vectors and the cases below, but that is not an audit. Do not use it where
a mistake in TLS would do serious harm.

This program prints the size of a page:

~~~kuda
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
~~~

`Read` returns 0 only after the whole body. If the connection breaks off, it
returns an error, so throw away what you have. The program needs `/fs:ro` for
the trust store and the name servers, `/rand:ro` for the random bytes of the
handshake, and `/clock:ro` for the dates in the certificates.

### What the client checks

It refuses the connection with an error unless all of this holds:

- Each certificate has a valid signature of its issuer, and the chain ends at a
  certificate in `/etc/ssl/certs/ca-certificates.crt`.
- The current time is inside the dates of each certificate on the path.
- The host in the address matches a DNS name in the certificate. `*` stands for
  exactly one label, and the common name does not count.
- Each issuer is a certificate authority, may sign certificates, and allows the
  number of authorities below it.
- No certificate on the path has a critical extension that the client does not
  know.
- The server proves that it has the key of its certificate, and the handshake
  arrives unchanged.

No flag, environment variable or build option turns a check off. To use a trust
store of your own, for example in a test, pass its certificates to
`https.GetFrom`. The checks are the same.

### What it supports

| Part | Supported | Everything else |
| --- | --- | --- |
| Version | TLS 1.3 | refused |
| Key exchange | X25519 | refused |
| Cipher suite | `TLS_CHACHA20_POLY1305_SHA256` | refused |
| Signatures | ECDSA P-256 with SHA-256, ECDSA P-384 with SHA-384, RSA of 2048 to 4096 bits with SHA-256 or SHA-384 | refused |
| HTTP | `GET` with HTTP/1.1, a body with a length, in chunks or up to the end, one redirect to an `https` address | refused |
| Network | IPv4 | not used |

These parts are missing:

- The client does not ask whether a certificate was revoked (CRL, OCSP).
- It refuses an issuer with name constraints, because it does not check them.
- On macOS there is no trust store that it can read. `https.Get` returns an
  error there before it connects.
- It does not use a proxy.
- A server with TLS 1.2 only, or with AES only, cannot be reached.

X25519 and ChaCha20-Poly1305 have no branch and no array index that depends on a
secret, and `kuda verify` checks that in their source. `check` and `build` do not,
as with `std.pqc`. The packages `std.bigmod`, `std.ec` and `std.rsa` are for
public keys and signatures only. Their time depends on their input.

### Verify with the TLS suite

[`kuda get`](#fetch-a-module) uses the same client on a machine without `git`,
and with `--https`. One suite has the test
vectors, 41 certificate chains, a server that breaks the rules of TLS 1.3,
and `openssl s_server` on 127.0.0.1. It uses no other network.

```sh
./bin/kuda run scripts/test_kudac_tls.kd -- ./bin/kuda
```

### Programs that use the network through a library

A program that calls `net` only through a bundled library, such as `std.https` or
`std.http`, gets the scheduler that `net` needs. Such a program used to build
and then stop at its first call with `kuda: invalid scheduler operation`, unless
it also named `net`, `par`, `chan` or `alt` itself.

## Generic types and functions

A struct, an enum, a function, an `impl` block and a type alias take at most 16
parameters each, const parameters included. One more stops the build with
`KD2415` and a message that names the limit. A parameter does not have to appear
in a field. "Phantom type parameters" in
section 5.1 of `docs/SPEC.md` explains when that is useful.

The compiler infers type arguments from the declared parameter types and then
from the type that the call must produce. It cannot read them in an
expression, so write `let b: Box<i64> = Box.{ value: 1 }`.

Two instances of a generic type never convert to each other, by value or by
reference. The error names both types.

```text
KD2015 type mismatch: expected Pos<View>, found Pos<World>
```

`kuda check` and `kuda build` both report this, also when the generic type
comes from an imported package.

Each instance of a function is compiled separately. A function used with
`Pos<World>` and with `Pos<View>` appears twice in the program, even when both
copies hold the same instructions.

Put the generic struct before the numbers in a parameter list. On Linux/amd64,
a number that comes before the argument that settles the type arguments costs
one extra store and load per call. A method has no such cost, because its
receiver comes first.

### Const parameters

A parameter `const N: usize` stands for a number. An array length can use it,
alone or with `+`, `-`, `*`, `/`, `%` and parentheses, and code can read it like
a constant.

~~~kuda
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
~~~

The argument is a number, a constant or a const parameter. Each number gives a
separate type, so a `Grid<u8, 3>` cannot go where a `Grid<u8, 4>` is expected.
`@requires(N >= 1)` before the struct is checked for each type: another number
stops the build with `KD2906`. A length of 0 or below, a negative constant and a
number that does not fit the type of the parameter stop it with `KD2902`. A type
in the place of a number, or a number in the place of a type, stops it with
`KD2901`.

Two structs can have one name if they take a different number of parameters, as
`Ring<T>` and `Ring<T, N>` do in `std.collections`. Give their methods different
names.

### Methods in an impl block

`impl Rect { ... }` declares the methods of a type together. A function whose
first parameter is `self` is a method, and `r.Area()` calls it. A function
without `self` belongs to the type, and `Rect.Square(3)` calls it. Inside the
block, `Self` is the type.

~~~kuda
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
~~~

~~~text
area 9
true false one
~~~

- A method in a block and `func (r: &Rect) Area() -> i64` are the same thing. A
  type can have both forms and several blocks. A name that a block declares and
  the type has already stops the build with `KD2803`.
- `impl<T> Box<T>` gives its functions to each instance of `Box`, and
  `impl Box<i64>` to that one only. `impl<T: Eq> Box<T>` gives them to the
  instances whose argument satisfies the bound. A function in a block can have
  type parameters of its own.
- The arguments of the call, or the type that the call must produce, settle the
  type parameters of the block: `Box.New(1)`, and `let b: Box<u8> = Box.New(1)`.
  An expression cannot name them, as `Box<u8>.New(1)` would. Give the type a name
  with an alias: `type Bytes = Box<u8>`, and then `Bytes.New(1)`.
- An enum can have a block too, also one with data and a generic one:
  `impl<T> Opt<T>`. Inside, `Self.Some(x)` names a variant in a value and in a
  pattern. A function without `self` cannot have the name of a variant
  (`KD2803`).
- The rules of a function hold in a block too, among them `uses`, `@requires`,
  `@budget(stack = ...)`, `@realtime` and `@deprecated`. The checker proves
  `@no_panic`, `@deterministic`, `@grad`, `@target` and `@budget(steps = N)` only
  for a function outside of a block. In a block they stop the build with
  `KD2415`. Declare such a method with a receiver.
- `@no_panic` before a function outside of a block does not look into the methods
  that the function calls, in a block or with a receiver.

### Traits and impl blocks

A trait names methods. An `impl` block gives these methods for one type, which
can be a struct, an enum, a tuple, a number type, `bool` or `str`. A bound such as
`T: Area` accepts the types that have an `impl`, and the function can then call
the methods.

~~~kuda
trait Area { func Area(self: &Self) -> i64 }

struct Rect { w: i64, h: i64 }

impl Area for Rect { func Area(self: &Rect) -> i64 { return self.w * self.h } }
impl Area for i64 { func Area(self: &i64) -> i64 { return *self } }

func Total<T: Area>(items: []T) -> i64 {
    var sum: i64 = 0
    for i in 0..items.len { sum = sum + items[i].Area() }
    return sum
}
~~~

- A call goes directly to the method of the type. There is no table at run time,
  and a trait adds no bytes to a value.
- `T: Area + Named` asks for two traits. `trait Shape: Area` asks for an `impl`
  of `Area` for each type that has one of `Shape`.
- A trait or a type from another package works, as in
  `impl collections.TableKey for Color`.
- If a type has its own method with the same name, a call uses that one.

| Message | Cause |
|---|---|
| `KD2801` | The `impl` block lacks a method of the trait that has no default |
| `KD2802 type P does not satisfy trait bound Area` | A type argument without an `impl`. The message shows the first call that needs it |
| `KD2803` | Two `impl` blocks of one trait for one type, a name that a type has twice, or a call that can mean the method of two traits |
| `KD2805` | A method whose parameters or result differ from the trait |

### Default methods and trait functions without self

A method with a body in a trait is a default. An `impl` that does not give the
method gets the default, compiled for its type. A trait function without `self`
is called on a type: `Dot.Unit()`, or `T.Unit()` in generic code whose bound has
the function.

~~~kuda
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
~~~

~~~text
shape of 0, unit 0
rect of 12, unit 1
~~~

A default calls the other methods of its trait, and those of the traits that its
trait asks for. It has no fields to read, because each type has its own.

If more than one declaration has the name of a call, the compiler takes the first
of these that has one:

1. the type itself, in a block or with a receiver
2. a trait of the package that makes the call, or a bound of the function
3. another trait

Two traits in one of these steps stop the build with `KD2803`.

### The bounds Eq and Ord

`T: Eq` allows `==` and `!=` on values of `T`. `T: Ord` allows `<`, `<=`, `>` and
`>=` too. The compiler answers these two bounds, so a type needs no `impl`.

~~~kuda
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
~~~

~~~text
11 0.500000
~~~

| Type | `Eq` | `Ord` |
|---|---|---|
| Whole numbers, floats and enums without data or type parameters | yes | yes |
| `str` and `[]u8` | yes | yes |
| `bool` | yes | no |
| Other slices whose elements compare, see "Comparisons of slices and text" | yes | no |
| Slices of floats, structs, tuples, enums with data, arrays, optionals and references | no | no |

- `@derive(Eq)` does not give a struct or an enum with data the operator `==`, so
  such a type does not satisfy `Eq`.
- A type that does not satisfy the bound stops the build with `KD2802` at the
  first call that needs it.
- A package that declares a trait of its own with the name `Eq` or `Ord` uses its
  own. An `impl Eq for Rect` for the bound of the language gets `KD2415`.
- Floats compare as in other code: NaN equals nothing, itself included.

`std.collections` has `Contains(items, want)` for a type with `Eq` and
`Max(items)` for a type with `Ord`.

### Type aliases

`type Table = collections.Map<str, u32>` gives a type a second name. Both names
mean the same type. An alias that leads back to itself stops the build with
`KD2504`.

An alias can have type parameters and const parameters, up to 16:

~~~kuda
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
~~~

`Table<u32>` and `collections.Map<str, u32>` are the same type, also in a message.
`std.collections` uses `type SetSlot<T> = MapSlot<T, u8>` for the memory of a
set. With `type Maybe<T> = Opt<T>` for a generic enum, `Maybe.Some(3)` is a value
and `Maybe.Some(x)` a pattern where the type is known.

### The bytes of a value

A generic container can copy a value of any type as bytes. `(&x) as *u8` gives a
pointer to the first byte of `x`. An index into this pointer is checked against
the size of `x`, so a wrong index stops the program with status 70. It used to
stop for every index above 0.

~~~kuda
func Store<T>(value: T, out: []mut u8) {
    let p = (&value) as *u8
    for i in 0..@sizeof(T) { out[i] = p[i] }
}
~~~

The pointer keeps this size in a `let`. In a `var`, a field, a parameter or a
result it is a plain `*u8`, whose only valid index is 0.

`@at(Header, buffer)` reads and writes the start of an array of bytes as a
`Header`. The array must be a variable and at least as large as `Header`
(`KD2015`). A slice in its place gets `KD2415`.

### What generic code cannot use yet

Each of these stops the build with `KD2415` and its own text:

- more than 16 parameters
- a trait with type parameters, and a trait method with type parameters
- an `impl` block for every type, as in `impl<T> Named for T`
- a bound that no package declares, such as `T: Hash`
- type arguments in an expression, as in `Box<i64>.New(1)`
- `@no_panic`, `@deterministic`, `@grad`, `@target` and `@budget(steps = N)` in an
  `impl` block or a trait
- an `impl` for `u64` and another one for `usize` with different methods. These
  are one type in this compiler, and so are `i64` and `isize`. Two `impl` blocks
  with the same methods, as in `std.collections`, are accepted.

`dyn` gets `KD1001`.

## Function values and closures

A function type is written like a declaration: `func(i64, i64) -> i64`. A value
of this type is the name of a function, or a closure that uses no local
variable. You can keep it in a field, an array, a tuple, the data of an enum, an
optional or a package variable, pass it, return it and call it.

A parameter that only calls its function has the type `&func(...)`. It also
takes a closure that uses local variables. This program picks a handler from a
table, counts with a closure and sorts with one:

~~~kuda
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
~~~

~~~text
hello
200
2 above 10
bob 7
cy 30
ann 41
~~~

`r.run(request)` calls the function in the field `run`. If the type also has a
method `run`, the call could mean both, so it stops the build with `KD2803`:
give the field or the method another name.

### Which type to write

| Type | Holds | Where it can stand |
|---|---|---|
| `func(T) -> R` | The address of a function, 8 bytes. | Everywhere |
| `&func(T) -> R` | A function, or a closure with its captured values. | A parameter, a `let`, a capture |
| `?func(T) -> R` | Maybe a function. | Everywhere |

"Everywhere" includes a tuple and the data of an enum. Take the function out with
`let` or with an arm of `match`, and call it:

~~~kuda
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
~~~

The program ends with status 41. A closure can return a tuple or an enum, take
one as a parameter, and have a `match` as its body.

A `func` converts to a `&func`, not the other way round. The parameters, their
`mut` and the result with its errors must be the same as in the type (`KD2015`).
Names of parameters in a type are for the reader. `func(T) -> R ! E` is a
function that can fail.

A variable without a value is not set. A call of it stops the program with
status 70:

~~~text
app.kd:12: call of a function value that is not set
~~~

### What a function may do

The type names the rights of the function, as a declaration does:

~~~kuda
type Handler = func([]u8) -> i32 uses /io/stdout:wo
~~~

- A function becomes a value only if all its rights are in the type. The
  compiler looks at what the function does, too: a private function that prints
  needs `/io/stdout:wo` in the type, even if its declaration does not say so.
- A call through a value needs the rights of the type, whichever function the
  value holds.
- Both errors are `KD4201`.

For a parameter and a field, the type takes one right after `uses`, because the
next comma ends the type. Give the type a name with `type` if it needs more, if
it is a result, or if it stands in a tuple or in the parentheses of an enum
variant.

### What a closure captures

A closure copies each local variable that it names, at the place where you write
it. A later change of the variable does not show in the closure, and the closure
cannot change its copy (`KD3005`). To change something outside, capture a
reference:

~~~kuda
var total: i64 = 0
let sum = &mut total
collections.TableEach(&stock, |name: str, count: i64| { *sum += count })
~~~

The copies are in the frame of the function that holds the closure. So a closure
that names a local cannot outlive this function: it cannot be returned, and no
field, array element, tuple, enum, channel or package variable can hold it
(`KD3302`, `KD2015`). A closure cannot capture a linear value, a tuple or an enum
that holds one, or a channel (`KD3303`), and cannot return a reference to its own
copies (`KD3002`).

If a call through a value returns a reference or a slice, the checker takes it
for a part of each argument that is one, and of what the closure borrows. It
cannot leave the function that owns that storage (`KD3002`). A linear or an
optional result has the rules of a call by name (`KD3101`, `KD2017`).

A closure costs no memory from an arena, and passing it down costs one register.

### What the checks say about a call through a value

The compiler does not know which function such a call reaches. A check that
depends on it refuses, or says `unknown`:

| Check | What it does |
|---|---|
| `par` | A branch cannot call a function value, reach a function that calls one, or hold a closure. |
| `@realtime`, `@budget(stack = ...)`, `@budget(steps = ...)` | The build stops, and the message names the call (`KD3405`, `KD8003`, `KD8005`). |
| `kuda facts` | `unknown` for the stack, the allocations and the system calls of each function that can reach the call. |
| `@assert_fact` | A fact that is `unknown` does not hold (`KD3403`). |
| `@constant_time` | The function cannot call a function value, or reach a function that calls one (`KD4401`). |
| `--seal` | The list also holds the calls of each function whose name is used as a value, and of no function that the program does not use. |
| `--mir` | A function that uses function values or closures is compiled without it. |

### What does not work yet

- A method, a generic function, a built-in function and `main` cannot be a value.
  Write a closure: `|x: i64| Max(x, 0)`.
- A closure needs at least one parameter, and a type for each parameter.
- In a closure with braces, only `return` gives a result. The last expression of
  the block does not.
- A closure cannot stand directly in an arm of `if` or `match`. Bind it with
  `let` first.
- A `const` and the default of a field cannot be a function value. A package
  variable can start with the name of a function, not with a closure.
- A cast to a function type, `==` and `println` of a function value are errors.
- Iterator chains such as `xs.iter().map(...)` stop the build with `KD2415`.
- Function values exist on each platform of a package build: Linux, macOS, iOS
  and Windows. The targets `wasm32`, `gopkg`, `ptx` and `browser` have no
  function types. Neither has the single-file driver `--target=native`. This
  driver and `browser` have closures of their own.

Run the suite with the compiler to test:

```sh
./bin/kuda run scripts/test_kudac_funcval.kd -- ./bin/kuda
```

## Print values in a text

`print`, `println`, `eprint` and `eprintln` fill in the fields of a text. The
text must be a string literal and the first argument of the call. `eprint` is
`eprintln` without the line end. `log.info` and its siblings take the same
texts, but this compiler does not support them yet (`KD2415`).

~~~kuda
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
~~~

~~~text
6 -6 9 13 3
7 of 11, and 3 in all
{n} is 6
~~~

| In the text | Prints |
|---|---|
| `{expression}` | The value. Any expression of a type that `println(x)` accepts works, with blanks around it if you like. |
| `{}` | The next argument after the text. The number of `{}` and of arguments must match (`KD2006`). |
| `{expression:format}` and `{:format}` | The value in a [format](#formats). |
| `{{` and `}}` | One brace, in a text that has an `{expression}` and in a call with more arguments. |

The compiler treats a field like an argument. The checker applies the same
rules to it: an unknown name is `KD2002`, a missing `uses` is `KD4201`, and
`{r.val}` needs a presence test (`KD2017`). Fields run from left to right,
each after the text before it is printed. A field with an index out of range
or a division by zero stops the program with the line of the field. `?` in a
field ends the function.

These braces are text:

- `{ }`, and an open brace that no brace closes, if a blank, a quote or the end
  of the text follows it
- JSON, that is a brace before a string and a colon: `{"n": {n}}`
- in a call with more arguments, a brace before a sign that starts no
  expression, as in `{%b0,%b1}`, and a pair that starts with a blank or a quote
  and holds a `:`, `;`, `,`, another brace or a line end, as in
  `{ color: {} }`

A text that is the only argument and has no `{expression}` prints as it is.
`println("{{n}}")` prints `{{n}}` with both braces, as in the Go-based
compiler. To print any other text as it is, write `println("{}", text)`.

Everything else between braces stops the build. `KD2415` names a form that
this compiler does not support: an escape other than `\"`, a comment, or a
field on more than one line. `KD1001` names a field that is not one expression
or has no closing brace, and a format that cannot be read. It also names `}}` after two
open braces that print as text. `println("{\"a\": {\"b\": {}}}", n)` would
lose a brace, so write `} }`, or `{{` and `}}` for all of them.

The Go-based compiler differs in four ways. It prints `0` for an unknown name.
In a call with more arguments it prints `{n}` as text and fills in `{}` only.
It reads the JSON above as a field with a format, and prints that wrong. If a
brace is not closed, it prints the whole text as it is.

`kuda build --target=native`, the small backend for one file, prints
`{name}` and `{name.len}` only and refuses other fields.

### Formats

A format follows a colon in a field. This program uses the forms of this
section and the next one:

~~~kuda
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
~~~

It prints this and ends with status 70. The last three lines are standard error:

~~~text
ff 0x00ff 11111111 -07
[   255] [255   ] [  disk] [**disk**]
0.666667 0.67    0.667 1000
worker-0007 99.2%
too long
half of 3, and of 5:
app.kd:9: panic: 5 is odd
~~~

A format is `[[fill]align][#][0][width][.precision][type]`. Each part can be
left out:

| Part | Meaning |
|---|---|
| align | `<` left, `>` right, `^` centre. Without it a number stands right and other values stand left. If the blanks around a centred value are an odd number, the extra one is on the right. |
| fill | One ASCII character before the align sign, instead of the blank. It cannot be `}`. |
| `#` | Writes `0x`, `0b` or `0o` before the digits, also before 0. |
| `0` | Fills the width with zeros, after the sign and after `0x`. |
| width | The least number of bytes, up to 255. A longer value prints in full. |
| .precision | For a float: the number of digits after the point, up to 255. |
| type | For a whole number: `x` or `X` for hexadecimal digits, `b` for binary, `o` for octal. |

- A negative number prints a minus sign and the digits of its absolute value:
  `{-255:x}` is `-ff`.
- A precision rounds the exact value of the float, and a tie goes to the even
  digit. So 99.25 with `.1` is `99.2`, and 0.125 with `.2` is `0.12`. The C
  function `printf` gives the same digits. A float without a precision prints
  six digits and rounds a tie up, as before.
- The width counts bytes. A text with letters outside ASCII gets less fill than
  the eye expects.
- There is no blank between the colon and the format.

A format that cannot be read is `KD1001`. A format that does not fit the type of
the value is `KD2015`, for example a precision for a text or `x` for a float.
Both messages show the format:

~~~text
app.kd:5 near '{n:300}': KD1001 a format takes a width and digits after the point of at most 255: 300
app.kd:6 near '.2': KD2015 the format .2 gives digits after the point, which only a float has, found str
~~~

The format starts at the first colon that is not inside parentheses, brackets,
braces or a string. A colon in an expression is therefore safe in a call, in an
index and in a struct literal: `{area(P.{ w: 2, h: 3 }):4}` calls `area` and
prints in four bytes. The format ends at the next closing brace. A field that is
only a string literal takes no format, because `{"n": 4}` is JSON and prints as
it is.

The compiler reads the format while it builds. The program holds one number for
each format and no format text, and it takes no memory from a heap. A program
without formats does not grow. On Linux/amd64 the first format adds 1.5 to
1.7 KB for a text or a whole number and 3.7 KB for a float with a precision.

### Build a text in a buffer

`format(out, "text {field}", args...)` writes a text into `out`, a `[]mut u8`. It
takes the fields and the formats of `println`. The result is a `?str`: the part
of `out` that holds the text, or `none` if the text does not fit. Use `??` for a
default, or test it first:

~~~kuda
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
~~~

- `none` never comes with a part of the text. `out` can hold the bytes of the
  fields that did fit, but nothing is written after its end.
- All fields run once, from left to right, also after `out` is full.
- The call needs no capability, and it can stand in a `@realtime` function.
- The text lives as long as `out`. A function cannot return the text of a local
  buffer (`KD3002`).
- Do not use a part of `out` as a field. The call writes over it while it
  builds the text, and the compiler does not report this.
- If a package declares a function `format`, `panic` or `eprint`, a call in that
  package takes the declared one, and its texts are plain texts.

### Unit literals

A number with a unit has a type of its own. The unit follows the digits without
a blank:

| Type | Units | Holds |
|---|---|---|
| `Duration` | `ns`, `us`, `ms`, `s`, `m`, `h` | nanoseconds |
| `Bytes` | `B`, `KB`, `MB`, `GB` (steps of 1000) and `KiB`, `MiB`, `GiB` (steps of 1024) | bytes |
| `Money` | `$2.00`, with up to six digits after the point | millionths of a dollar |

~~~kuda
pkg main

func main() -> i32 uses /io/stdout:wo {
    let wait: Duration = 1m + 500ms
    let block = 5KB
    let price: Money = $2.50
    println("{wait} {block} {price} {2h / 5m} {5KB / 7B} {wait < 2m}")
    return 0
}
~~~

~~~text
60500000000 5000 2500000 24 714 true
~~~

A quantity prints as its number. Two quantities of different types do not add or
compare (`KD2101`). A value that does not fit its type is `KD2004`, or `KD2401`
if it is above the range of `u64`. An amount with more than six digits after the
point is `KD2004`.

Three things differ from the language specification:

- A `Duration` is a `u64` and not an `i64`. `-5ms` is refused (`KD2004`), and
  `5ms - 6ms` wraps to a large number.
- A plain number next to a unit literal is accepted, as in `5m + 5` and
  `let d: Duration = 5`.
- `d * 2` and `d / 2` are refused (`KD2101`) if `d` was declared with the type
  `Duration`, `Bytes` or `Money`. `5m * 2` works, and so does `d * 2` after
  `let d = 5m`.

One suite covers formats, `format`, `panic`, `assert` with a text, the order of
texts, `%` on floats and unit literals:

```sh
./bin/kuda run scripts/test_kudac_format.kd -- ./bin/kuda
```

## Constants and float output

A package-level constant or variable can hold text, bytes or a float as well
as an integer:

```kuda
const greeting: str = "hello"
const magic: []u8 = b"KUDA"
const half: f64 = 0.5
const label = "open"
var rate: f64 = 1.5e3
```

- A declaration without a type takes `str` from a string literal, `[]u8`
  from a byte literal and `f64` from a literal with a decimal point or an
  exponent. Any other untyped declaration is a `u64`, as before.
- A text, bytes or float constant is compiled from its initializer at each
  use. It can be a literal, another constant, or a sum or difference of
  literals.
- A text, bytes or float package variable needs a single literal, with an
  optional minus sign. `check` and `build` report anything else with `KD2415`
  and `a package variable needs a single literal`.
- An integer constant or package variable takes a literal or the name of a
  constant declared earlier, each with an optional minus sign. `4 * 2` gives
  `KD2415`.
- A constant that names itself gives `KD2902`.

`print`, `println`, `eprint` and `eprintln` write a float without a
[format](#formats) as its whole part
and six decimal places, rounded half up: `0.5` prints `0.500000` and
`0.9999996` prints `1.000000`. This is the format of the Go-based compiler.
Infinity prints `inf` or `-inf`, a value that is not a number prints `nan`,
and negative zero prints `0.000000`. A value of 2^63 or more prints every
digit of its whole part.

A float literal is the nearest value of its type. When two values are
equally near, it is the one whose last bit is 0. The compiler finds the bits
with whole-number arithmetic while it builds, so the program does no
arithmetic for a literal, and a program for amd64 holds the same bits as one
for arm64. A literal in an `f32` place, such as `let x: f32 = 0.1`, is rounded
once, to `f32`. The exponent can be any that the type holds:
`1.7976931348623157e308` and `4.9e-324` are `f64` literals. Digits after the
first 800 only say that the value is above the digits before them.

`%` on two floats is the remainder with the sign of the left side, as the C
function `fmod` gives it: `7.5 % 2.0` is 1.5 and `-7.5 % 2.0` is -1.5. The result
is exact. With 0 on the right or infinity on the left it is not a number. Each
platform gives the same bits.

A `u64` converts to `f64` and to `f32` as an unsigned number, and a float up
to 2^64 converts to the `u64` below it. A float outside the range of a
whole-number type converts to the nearest value of that type, so `-5.5 as u64`
is 0, and a value that is not a number converts to 0. This is the same on every
platform.

## Keep two copies of a package variable

`@banked` before a package variable gives it two copies. Both are zero at
the start. `storage.select_bank(false)` selects the first copy and
`storage.select_bank(true)` selects the second, for every `@banked` variable
of the program at once. A variable without `@banked` has one copy.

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

## Copy elements between two slices

`storage.copy(dst, src)` copies whole elements from `src` to `dst` and returns
the count. Both slices have one element type, and the count is the shorter of
the two lengths. The slices may overlap: the result is the same as a copy
through a third slice.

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

`proc.fork()` starts a child process that holds a private copy of the
program's memory. It returns 0 in the child and the child's process ID in the
parent. Open files are shared, so close in each process the ones that it does
not use.

`proc.try_wait(pid)` returns the exit status of that child without waiting.
Error 11 means that the child still runs. A `pid` of 0 or less fails with
error 22, so the call never waits for a process group. A child that a signal
ended gives 128 plus the signal number.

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

- **Capability:** both calls need `/proc/fork:ctl`. `/proc:ctl` grants it;
  `/proc:exec` does not.
- **Tasks:** in a program that uses the scheduler (`par`, `chan`, `alt` or
  `net`), `main` must carry `@budget(threads = 1)`, and a call from inside a
  task fails with error 16.
  With `--mir`, a function that calls `proc.fork` in such a program is built
  by the direct path.
- **Tapes:** `--tape` refuses both calls, because a tape cannot replay a
  second process.
- **Platforms:** the calls work on Linux and macOS. A Windows program gets an
  error from `proc.fork` at run time.

- A `@banked` variable takes no initial value: `@banked var x: usize = 1`
  is refused with `KD2415`.
- The selection is one setting for the whole process. If more than one
  task uses `@banked` variables, one owner must make every switch.
- A reference that was taken before a switch still points at the copy it
  was taken from. A switch copies nothing and moves nothing.

## Size limits

A package can hold up to 1,572,864 bytes of source. `check` and `build` count
the files of the package together, without its test files, and refuse a larger
package without checking any of it:

~~~text
package app exceeds checker capacity: 1600582 bytes of source, limit 1572864 (27718 too many)
~~~

A package of any size can also fill one of the tables of the checker. The
message then names the table, its limit and the place where the checker
stopped. The package fails, even if no error was found up to that place:

~~~text
app/a.kd:32770:1: checker capacity: more than 32768 declarations (stopped at byte 480436 of 588932)
~~~

With `--json` the report has an empty `codes` array and the members `full`,
`limit`, `offset` and `size`. A package above the size limit has
`"stage":"package size"`.

These are the limits of the checker that a program is most likely to meet:

| In one | Limit |
|---|---|
| package | 32,768 declarations, 65,536 attributes, 131,072 calls of functions declared in the package |
| package | 131,072 items in one list, such as the elements of an array literal |
| function | 2,048 locals |
| struct or enum | 1,024 fields or variants |
| call | 256 arguments |
| construct | 256 syntax parts. Each comment line counts as one, so about 250 comment lines in a row are too many |
| expression or block | 128 nested levels |

The compiler then has limits for the whole program, with all imported
packages: 1,048,576 tokens, 32,768 functions, 32,768 declarations, 4,194,304
bytes of source and 16,777,216 bytes of machine code and data. A program with
`@realtime` can contain 131,071 calls, where a call inside an expanded
function counts at each place where it is expanded. The message starts with
`compiler capacity:` and also names the limit.

The tables have a fixed size, so the compiler reserves 595 MB of address space
at each start. It uses only the part that a package fills: 16 MB of memory for a
check of a small file, 120 MB for a check of `kudac/standalone`.

These limits apply to the compiler too. A tree whose `kudac/standalone`
package is larger than 262,144 bytes needs a compiler with a larger limit than
the 0.15.1 release, which refuses such a tree. Build an earlier revision of the
tree first and use the result as the seed.

The largest package of this repository is the checker library, the files with
`kudac=` in `kudac/standalone/native.libs`. A build of the compiler embeds them
without a check. `scripts/test_kudac_capacity.kd` runs `kuda check` on them, as
one package. The folder `kudac` itself now holds a single entry point
(`cli_main.kd`) and reads `cli_embedded_grammar` (populated at startup by
`kudac/standalone/runtime/grammar.kd`'s `LoadEmbeddedGrammar`), so
`kuda check kudac` exits 0. (The earlier Stage-1 entry point moved to
`selfhost/kudac_stage1_main.kd`.)

## Tuples

A tuple holds two or more values of any types. Use one where a function has
several results and a struct would exist only to carry them:

~~~kuda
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
~~~

It prints `3 2`, `2 6` and `seven`.

`let (a, b) = value` takes a tuple apart. It is the only way to read an
element: there is no `t.0`. `_` skips an element. The names cannot change.
A pattern has one name or `_` for each element, or the build stops with
`KD3304`. A pattern inside a pattern is a syntax error. Take the inner tuple
apart in a second `let`.

A tuple type can stand where a struct type can: a parameter, a local with `let`
or `var`, a field, an array element, a type argument, an optional such as
`?(usize, i64)` and a result that can fail such as `!(i64, bool)` or
`(i64, bool) ! ReadErr`. Two tuple types are the same type if they have the
same element types in the same order. `type Span = (usize, usize)` gives the
type a second name, and `type Pair<T> = (T, T)` names a tuple for each `T`.

A tuple is a value. It has the size and the alignment of a struct with the
same fields, goes through a call in the same way, and is copied when you
assign it. It takes no memory from an arena. The elements of `(f(), g())` are
computed from left to right.

The rules for a struct with the same fields hold for a tuple:

- A tuple with a slice of a local, or with a reference to it, cannot leave the
  function (`KD3002`).
- A `linear` value in a tuple is moved once. If you skip it with `_`, or do not
  use the name, the build stops with `KD3101`.
- `var t: (&i32, i32)` needs a value, because a reference has no zero value
  (`KD2018`).
- An integer literal takes the type of its place in the tuple. Another value
  that the place cannot hold needs a cast (`KD2402`).

These uses stop the build:

| Use | Code |
|---|---|
| `t == u`, `-t`, `t as i64`, printing a tuple | `KD2015` |
| `t.f0` | `KD2030` |
| `(a, b) = (b, a)` | `KD2415` |
| `for (a, b) in pairs { ... }`: write `for p in pairs { let (a, b) = p ... }` | `KD2415` |
| a tuple in a `@wire` struct, a channel of tuples, more than 64 elements | `KD2415` |
| a tuple in a struct with `@derive(Json)`, `@derive(Xml)` or `@derive(Wire)` | `KD2605` |

Prefer a struct when a reader must know what each value means at the place
where it is read: `span.start` says more than the first of two `usize`.

## Enums with data and `match`

An enum can hold one of several things, and each variant can carry its own
data. A `match` takes the value apart, and the compiler checks that every
variant is handled:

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

The short form works where the type is known: in a `let` with a type, an
argument, a field, an element of an array, a `return` and an assignment. Data
that is missing, that is too much or that has the wrong form stops the build
with `KD2040`, and the message says what the variant takes:

~~~text
app/main.kd:6:21: KD2040 at byte 109: the variant Shape.Circle takes a value in ( )
~~~

A value with data is copied like a struct. It lives in a variable, a field, an
array, a parameter or a result, and it takes no memory from a heap. The tag
starts at byte 0. The data of every variant starts at the same offset, which
fits the variant with the largest alignment. `Shape` takes 24 bytes: 4 for the
tag, 4 unused and 16 for `w` and `h`. The tag is an `i32`, or the integer type
that the declaration names, as in `enum Shape : u8 { ... }`.

Before this form a program used a struct with a number for the kind and the
fields of all kinds. The compiler could not see a read of a field that the kind
does not have.

There is no way to read the data except a `match`. `s.w` stops the build with
`KD2030`, and a cast to a number stops it with `KD2015`.

### Forms of an arm

These forms work in a `match` on a number, a `bool`, text, bytes, an enum with
or without data, and a result:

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

The compiler evaluates the value once and tries the arms from top to bottom. A
condition runs only if its pattern fits. The function `next` below is called
once, also when the condition is false:

~~~kuda
match next() {
    n if ready(n) => start(n),
    n => wait(n),
}
~~~

A block of an arm holds the same statements as any other block. It can take a
tuple apart, and its last line can start with `(`:

~~~kuda
let total = match pair {
    .Both(p) => {
        let (low, high) = p
        let width = high - low
        (width + 1) * 2
    }
    .One(n) => n,
}
~~~

A `(` that starts a line begins a new statement or the value of the block. It
does not call the local that ends the line before, so the block above gives
`(width + 1) * 2` and does not call `low`.

A name in a pattern is a new name. If a local or a parameter has it already, the
build stops with `KD2302`. A constant or a package variable as the whole pattern
is compared with the value. In the data of a variant it stops the build with
`KD2302`. Write a condition there: `.Circle(r) if r == Limit`.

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

A `var` of an enum with data and without a value has the tag 0. An enum that has
no variant with this tag needs a value (`KD2018`).

Bytes that come from outside, for example through `@at`, can hold a tag that no
variant has. A `match` without `_` then stops the program with status 70.

If the value is behind a reference, write `match *s { ... }`. A pattern for the
reference itself stops the build with `KD2015`. Such a `match` used to compare
the address, so no arm with a number was ever taken.

### Generic enums

An enum can take up to 16 type parameters. The place where the value goes names
the types, as for a generic struct:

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

The program prints `birch`. `Found.Value(5)` in a `let` without a type stops
the build with `KD2503`, and so does `Found<i64>.Value(5)`. Write
`let f: Found<i64> = .Value(5)`.

### Limits

Each of these stops the build with `KD2415`, except where the list gives another
code.

- A `match` on a struct, an array or an optional.
- An enum with data as a `const` or as the first value of a package variable.
  A package variable without a value works. So does an assignment in a function.
- A value as a pattern for data, such as `.Circle(5)`. Write
  `.Circle(r) if r == 5`.
- A name for the data in one of several alternatives, such as
  `.Circle(r) | .Square(r)`.
- A generic enum as an error type.
- A default value or an attribute on the data of a variant, and more than 256
  parts in one variant.
- A comparison of two values with `==` (`KD2015`). `@derive(Eq)` does not change
  that, as for a struct. `@derive(Json)`, `@derive(Xml)` and `@derive(Wire)` on an
  enum with data stop with `KD2603`.
- An enum with data in a field of a `@wire` struct (`KD2201`).
- A channel of an enum with data, as of a struct.

`build --mir` compiles a function that uses an enum with data, a condition, a
name as a pattern or a block with a value without the intermediate form. The
rest of the program goes through it.

## Typed errors

A package build compiles functions that name their errors: `T ! E` for one
error enum and `T ! (A | B)` for several.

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
| `T ! E`, `T ! (A \| B)`, `void ! E` | A result with a set of error types. The order and repeats in the set do not matter. An enum can come from an imported package. |
| `Errno` in a set | Lets the numbers of an untyped `!T` result into the set. |
| `fail E.Variant`, `fail e`, `fail 22` | Fails with a variant, with a variable of the enum type and its data, or with a number if the set has `Errno`. |
| `r?`, `return r` | Passes a result on. Every error type of `r` must be in the set of the function. |
| `match r { ... }` | Takes `Result.Ok(v)`, `E.Variant`, `A.X \| A.Y`, `.Errno(code)`, `_` and a name for the whole result. An arm can have a condition and a block, see "Enums with data and `match`". It also works on an untyped result. |
| `r ?? value`, `r.val` | Work as they do on an untyped result. |
| `r.err` | 0 for success. For a number it is that number. For an enum error it is a code that names the variant, not an error number. |

An error type that is not in the set stops the build with KD3202 for `?` and
`return`, and with KD3210 for `fail`. A `match` that misses a case stops it
with KD3201, and a repeated or unreachable arm with KD3206. `check` reports the
same codes, also for the result of an imported function.

Compare the `.err` of a typed result with 0, or with the `.err` of another
result. A comparison with any other number stops the build with KD3211,
because it gives a wrong answer for every enum error: `r.err == 22` is false
for `ParseErr.Empty`, also when 22 was the number of that error before the
function got its error types. To test for a number, write
`match r { .Errno(n) => n == 22, _ => false, }`. `fail r.err` stops the build
with KD3210: pass the result on with `r?` or `return r`. Both rules look at
the expression itself, so a copy such as `let e = r.err` is not checked.

An untyped `!T` function cannot pass on a typed error with `?`. Match the
error there, or name the types in the signature. A `test` block can use `?` on
any result.

The standard library uses the same form. This function passes on what
`text.ParseUint` reports and adds a limit of its own:

```kuda
func Port(field: []u8) -> u16 ! text.NumberErr {
    let n = text.ParseUint(field)?
    if n > 65535 { fail text.NumberErr.Range }
    return n as u16
}
```

When `main` returns a typed error, the exit status is the position of the
error type in the set, counted from 1 with the names in alphabetical order.
For `main() -> i32 ! (ParseErr | Errno)` a number gives status 1 and a
`ParseErr` gives status 2. The status does not name the variant.

### The error code at run time

A typed result has the layout of an untyped one: a 4-byte code at offset 0 and
the value at offset 8. The code is 0 for success. For an error it is

~~~text
0x40000000 + 65536 * declaration + variant
~~~

`declaration` is the index of the enum among all declarations of the program,
and `variant` is the number of the variant. The code is therefore different
for each variant in the program, a wider set needs no translation, and one
comparison finds an arm. The code can change when any declaration is added or
moved. Compare it within one run, but do not store it or send it.

The data of a variant takes the place of the value. A result is as large as
the largest of the two.

Numbers from `fail 22` and from the system keep their value. A number from
0x40000000 to 0x5fffffff would read as a typed error, so a number in that
range stops the program with status 70 and the message
`error number is in the range of typed errors` when it enters a set that also
holds an enum. Linux error numbers are far below this range.

### Limits

`check` and `build` stop and name the form in each of these cases. The code is
`KD2415`, except where the list gives another one.

- `ErrorTrace` and `.context("...")`. The single-file driver
  (`build --target=native --platform=... in.kd out`) compiles them.
- An arm for all errors (`Result.Err(e)`) and an arm for a whole enum. Write one
  arm for each variant, `_`, or a name for the whole result.
- A struct or a generic enum as an error type, an error enum in which two
  variants have the same number, and a variant number above 65535.
- `fail` with an enum in an untyped `!T` function (`KD3210`). The number of the
  first variant is 0, which means success, so the message asks for a typed
  result. `fail e as i32` still passes the number on.

`kuda test` prints the code of a typed error as a number:
`test returned error 1097465857`.

## Serve many connections with io_uring

`build --io=uring` makes a Linux/amd64 program whose tasks read, write and
accept connections, and wait for the disk, through io_uring. That is the
interface of Linux on which a program hands over many operations with one
system call. The source stays the same:

```sh
./bin/kuda build --io=uring -o ./server server.kd
```

Without the flag, or with `--io=poll`, a build is what it was before.

It helps a server that has one task for each connection and many of them.
Measured on one x86-64 machine with Linux 6.18, over 127.0.0.1, with the load
generator on the same machine. Each number is the median of five runs. The
echo server sends back 64 bytes, and DeltaDB answers over the Redis protocol
with 16 sessions:

| Server and connections | Without the flag | With `--io=uring` | System calls for each request |
|---|---|---|---|
| Echo, one thread, 64 | 245,000 requests/s | 331,000 | 3.9 and 0.04 |
| Echo, two threads, 64 | 293,000 | 543,000 | 4.4 and 0.1 |
| Echo, one thread, 1 | 18,200 | 18,400 | 4.1 and 2.0 |
| Echo, one thread, 1,024 tasks | cannot run: 128 tasks | 299,000 | 0.06 |
| The same with `net.poll` in eight tasks | 311,000 | 325,000 | 2.2 and 2.1 |
| DeltaDB `PING`, 16 | 176,000 | 262,000 | 9.1 and 2.0 |
| DeltaDB `GET`, 16 | 160,000 | 233,000 | 8.9 and 1.1 |
| DeltaDB `SET`, 16 | 317 | 304 | 29 and 9.3 |

One connection gains nothing, and neither does work that waits for one disk
flush after the other, such as `SET`. Tasks that flush files of their own no
longer wait for each other: 16 tasks with 20 flushes each on four threads took
123 ms, not 477 ms.

### What goes through a ring

Each thread of the program has its own ring. A task that reads from a
connection leaves an entry in the ring and waits, and the thread runs its
other tasks. When none of them can run, one `io_uring_enter` hands over all
entries and waits for the first result.

| Operation | With `--io=uring` |
|---|---|
| `net.read`, `net.write`, `net.accept` and their forms with a time limit | An operation of the ring. In a task that has called `net.poll`, a plain call first, because the descriptor is ready |
| `net.dial`, `net.udp_recv_from` | The wait is an operation of the ring (`ppoll` under a descriptor lease via `fdWait`) |
| `net.poll` | `ppoll`, which also watches the ring |
| `fs.pread` | A plain call for bytes in memory, the ring for the disk |
| `fs.fsync`, `fs.sync_dir` | An operation of the ring |
| `fs.pwrite`, `fs.append` and all others | Plain calls. The kernel hands a write from a ring to a thread of its own, and 4 KiB writes to ext4 took 10 to 30 times longer |

A file operation is a plain call if the thread has no other task that could
run in the meantime. A program without `par`, `chan`, `alt` and `net` has no
rings, and the build prints a note.

### What else differs from a build without the flag

- 4,096 tasks can exist at the same time, not 128. Their stacks reserve 4 GiB
  of addresses, and only the pages that a task touches need memory. Under
  `ulimit -v` the program goes on with fewer tasks.
- `net.listen` asks for a queue of 4,096 connections, not 128. The kernel
  lowers that to `net.core.somaxconn`.
- `net.close` ends the operations of other tasks on that descriptor with error
  9, also on other threads: a read, a write, an accept and a UDP receive, with
  or without a time limit. A `net.poll` that lists the descriptor returns
  with 32 (`POLLNVAL`) in its entry, also when tasks close several of its
  descriptors at the same time. The number becomes free only when no thread
  has such a call or wait in flight on it. So `net.close` can wait until a
  task on another thread that computes comes to its next wait.
- A call that a close ended does not go on. The kernel gives the number of a
  closed descriptor to the next connection, and the rest of a write that the
  close cut short does not reach that connection. A write that is complete
  when the close overtakes it reports its bytes. A call that begins while
  another task closes the descriptor fails with error 9, and a call on the
  next descriptor that gets the number does not. This holds for all descriptor
  numbers, with rings and without them. A call to `net.shutdown` holds a
  descriptor lease until the system call returns.
- After a program ends, the kernel needs some milliseconds to free its ports.
  `net.listen` therefore tries for 100 ms before it reports error 98 (address
  in use).
- A channel gives an item to the task that has waited longest, if that task
  runs on the same thread or has waited for about a millisecond. Without the
  flag, a task can wait much longer than others.
- Each thread needs one more file descriptor.

### When the kernel gives no rings

The program needs Linux 6.1 or later. It tries at its start, before `main`. If
the kernel is older, if `kernel.io_uring_disabled` is set, if a filter forbids
the calls (many containers do that), or if no file descriptor is left, the
program waits with `ppoll` and makes the calls of a build without the flag. The
results are the same, and the points of the list above hold too, except that
the port is free at once. The program prints nothing about this. To see
whether a running program has rings, look at its open files:

```sh
ls -l /proc/<pid>/fd | grep io_uring
```

### With a seal, a tape and other platforms

- `--seal`: the program makes its rings before the seal applies, so the filter
  allows `io_uring_enter` and `io_uring_register` but not `io_uring_setup`. A
  filter does not see the operations of a ring. So each ring has a list of the
  operations that the code can reach, and the kernel refuses all others with
  error 13. The manifest has this list as `ring_operations`. `--seal-deny`
  with the name of a call, for example `accept4`, also denies the operation of
  the ring that does the same.
- `--tape`: the build stops. A tape holds the result of each system call. The
  results of a ring arrive in shared memory without a call, in an order that
  the kernel chooses.
- `kuda cell-run`: a sealed program with rings runs in the sandbox as others do.
  It makes its rings there, before its seal. If the kernel refuses them, the
  program waits with `ppoll` in the sandbox too.
- Linux/arm64: the build stops with `--io=uring supports linux/amd64 only`,
  because the machine code of this scheduler exists for x86-64 only. For macOS it
  stops with `--io=uring is not supported on darwin/arm64`.
- `kuda run`, `kuda test` and the single-file driver do not accept the flag.

### Limits of this version

- `net.poll` still takes at most 256 descriptors, and a program that uses it
  for its connections gains little. Write one task for each connection.
- A task that computes without waiting keeps its thread, as before.
- The process limit on open files also limits the total number of entries
  a worker can pass to `ppoll`, including its ring and wakeup descriptor.
  If the set exceeds the limit, the waiting calls return error 22.
- Close each descriptor once. A second `net.close` while the first one
  holds the descriptor returns at once.

To test programs built with the flag, run this suite. It compares each program
without the flag, with rings, and with rings that the kernel refuses. The
second command tests the language server and the agent server in a compiler
that is itself built with the flag. They read standard input and have no
tasks, so they have no rings.

```sh
./bin/kuda run scripts/test_kudac_uring.kd -- ./bin/kuda
./bin/kuda run scripts/test_kudac_native_serve.kd -- ./bin/kuda --io=uring
```

## Runtime limits

The native scheduler has
128 fiber slots including the entry fiber, and 4,096 with `--io=uring`.
Buffered scalar channels accept capacities of 1 through 256.
On the default scheduler, blocked senders take turns in arrival order.
Blocked receivers have a separate queue. A later caller cannot take the
next item or free cell from a queued task. Progress requires the worker
to run the woken task and a matching operation to supply an item or
free a cell. This gives no time limit. The optional `--io=uring` scheduler
uses its own handoff policy. The supported `alt` form is a single timeout arm.

## Core process, descriptor, Unix socket, and cell primitives

The core native runtime (`kudac/standalone/runtime/system.kd`, `process.kd`,
`cell.kd`, and `emit/native/linux.kd`) exposes the following primitives to all
programs (gated by standard `uses` capabilities):

- **Streaming descriptor and stdin I/O**:
  - `io.read_stdin_some(mut data: []mut u8) -> !usize` (`/io/stdin:ro`): single `EINTR`-retrying `read(0, ...)`.
  - `fs.read_fd(fd: i32, mut data: []mut u8) -> !usize` (`/fs:ro`): single `EINTR`-retrying `read(fd, ...)`.
  - `fs.write_fd(fd: i32, data: []u8) -> !usize` (`/fs:rw`): writes all bytes to an open descriptor.
- **Async process lifecycle and bidirectional pipes** (`/proc:exec`):
  - `proc.start(bin: str, args: []str, env: []str, cwd: str, stdin_path: str, stdout_path: str, stderr_path: str) -> !i32`: forks and execs immediately, with optional `cwd`, scrubbed `env` (inherits parent when empty), and file redirections (identical non-empty `stdout_path` and `stderr_path` share one descriptor). Returns the child PID.
  - `proc.start_pipes(bin: str, args: []str, env: []str, cwd: str, stdin_w: &mut i32, stdout_r: &mut i32) -> !i32`: forks and execs with `O_CLOEXEC` stdin/stdout pipes, returning the child PID and parent pipe ends.
  - `proc.wait_nb(pid: i32, exit_code: &mut i32) -> !bool`: non-blocking `waitpid(..., WNOHANG)` returning `false` while running or `true` with the decoded exit status (`128 + sig` for signaled exits).
  - `proc.kill(pid: i32, sig: i32) -> !void`: sends `sig` to `pid`.
- **`AF_UNIX` stream sockets**: `net.listen("unix:/path")` and `net.dial("unix:/path")` accept paths of 1 to 103 bytes (no embedded NUL) across Linux (`amd64`, `arm64`) and macOS (`darwin/arm64`). Remove socket files with `fs.unlink`.
- **Kernel sandbox helpers** (`/proc:exec`): `proc.cell_*` (including `proc.cell_landlock()`, `proc.cell_rules`, `proc.cell_allow`, `proc.cell_confine`, `proc.cell_probe`, `proc.cell_spaces`, `proc.cell_root`, `proc.cell_bind`, `proc.cell_enter`, `proc.cell_drop`, `proc.cell_start`) are bundled in the core runtime with Linux `arm64` syscall translations in `armLinux` (including `setsid` and `close_range` for full `proc.cell_start` support). On macOS, unsupported sandbox syscalls return `-38` (`ENOSYS`), so `proc.cell_landlock()` returns `0`.
