# Security policy

This page says how to report a vulnerability in Kuda, and what the compiler and its sandbox protect you from.

## Report a vulnerability

**Please do not open a public GitHub issue.** Report it privately through [GitHub Security Advisories](https://github.com/odvcencio/kuda/security/advisories/new). This covers the compiler, the capability checker, the sandbox runner, the standard library, the editor server and the agent server.

Include as much of this as you can:

- The commit or release, and the target or platform.
- A small `.kd` file or `kuda.toml` that shows the problem, and the exact command.
- What you expected and what happened. Examples: a program did something that its capabilities do not allow, a program left the sandbox, or the compiler crashed.
- What an attacker gains, and whether there is a workaround.

What you can expect:

| Step | Time |
| --- | --- |
| We confirm that we have your report | 3 business days |
| We assess it and its severity | 7 business days |
| We fix it and publish, for high and critical issues | target of 30 days |

You are credited in the advisory and in `CHANGELOG.md` if you wish.

## What protects you

### Capabilities, checked by the compiler

A function states its effects after `uses`: a path and a mode, such as `/fs:ro`. The row of `main` must cover everything that the program can reach, including its dependencies. The compiler checks that row completely, so read it to know what a program can touch.

- `KD4201`: the program does something that the row of `main` does not allow, or a function calls another one whose row needs more than its own.
- `KD4202`: a capability is outside the `[capabilities]` list of the project's `kuda.toml`.

The row of a function other than `main` is not a guarantee. The compiler does not find every missing entry there: a function with the row `/clock:ro` can still print. [Section 4.1 of the specification](docs/SPEC.md#41-paths-and-modes) has the rule.

A row for one folder, such as `/fs/etc:ro`, does not limit file operations to that folder by itself. Build with `--seal`, or run the program in the sandbox, and the kernel enforces the limit.

This check trusts the source. It does not restrict what a finished program file does, for example one that someone else built. Use a seal and the sandbox for that.

### Memory

Slices and arrays are checked at run time. An index outside its bounds, or a division by zero, ends the program with status 70. The compiler refuses a slice that outlives its storage (`KD3002`) where it can see it, and does not track every alias: [the manual](kudac/standalone/README.md#views-that-outlive-their-storage) lists what it misses. Raw pointers (`*T` and `*mut T`), foreign calls and volatile access are outside these checks, so review code that uses them by hand.

### Seals and the sandbox, enforced by the kernel

- `kuda build --seal` makes a program for Linux, on amd64 or arm64, that can make only the system calls the compiler put into it. The kernel ends the program at any other call. Unless `main` declares write access to `/fs`, the program also denies itself every file write. If `main` names only folders, such as `/fs/etc:ro`, opening a file outside them fails with error 13.
- `kuda cell-run` starts a sealed program in new namespaces, with an empty file system that holds only the folders you name, and with no network unless `main` declares `/net`. The limits come from the program's own capabilities, and a flag never gives more than those.

Both stop the program from starting when the kernel cannot apply a limit, unless you ask for less with `--allow-weaker` or `--seal=seccomp`.

**The sandbox shares the kernel of the host.** It is made for programs that you or someone you trust built. It does not replace a virtual machine against an attack on the kernel. Run mutually untrusted code in a virtual machine with a kernel of its own.

Other limits you should know:

- A seal checks the numbers of system calls, not their arguments.
- The record of permissions in a program is not a signature. A person who can write the program file can also change the record.
- A program with any `/net` capability uses the network of the host, including its local services.
- There is no limit on disk space.

A recording can hold secrets. A program built with `--tape` writes what it reads into the tape, with the values of the environment variables that it names. Run `kuda tape list` on a tape before you send it to someone.

[The sandbox](docs/CELLS_RUNTIME.md) shows how to use both. [The compiler manual](kudac/standalone/README.md) lists every limit.

### Dependencies and downloads

- The compiler has no third-party dependencies: no Go modules, no C library and no npm packages.
- `kuda get` fetches a module with `git` when `git` is installed. Without it, it uses its own HTTPS client: that checks the certificate of the server, treats the archive as hostile while it unpacks it, and prints the SHA-256 of the archive. In both cases `kuda get` does not know the right digest of a module, so the connection is what protects you from a changed one.
- With a `kuda.lock` in the project, a build stops with `KD5010` when a source file changed or is not listed. This includes a `*_test.kd` file that you name in the build. Some commands do not make this comparison: `kuda test` for the `*_test.kd` files, a build of one file for `wasm32`, `browser` or `gopkg`, and a `check` of one file without `main`. `kuda lock --verify` and `kuda audit` compare all files, and `kuda audit` also reports a dependency that needs more than your `kuda.toml` allows or whose version can move.
- `std.tls` speaks TLS 1.3 and checks certificates. No flag turns a check off. It does not ask whether a certificate was revoked. **Nobody outside this project has reviewed it.** `kuda get` uses it only without `git` or with `--https`; `git` uses the client of your system.

### The compiler itself

The compiler rebuilds itself from the sources in this repository, and the result is the same byte for byte. This shows that the binary matches the sources *if* you trust the compiler you started with. It does not prove that the first one was honest. A release archive has SHA-256 sums, which find a damaged file but do not say who published it.

## Supported versions

| Version | Security fixes |
| --- | --- |
| `main` | Yes |
