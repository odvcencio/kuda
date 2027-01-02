# Run a program in a sandbox

`kuda cell-run` starts a Kuda program in a sandbox on Linux/amd64. You write no policy: the program can use what its `main` declares after `uses`, and nothing else. This page shows one program from the source to the sandbox. From Kuda code, [`std.cell`](PACKAGES_AND_STDLIB.md#files-and-data-formats) supervises both Linux sealed workers (`Spawn`, `VerifySeal`, `Probe`, `ShmCreate`, `ShmAttach`) and [pinned desktop workers](#pinned-desktop-workers) (`SpawnPinned` on macOS arm64 and Windows amd64). The [compiler manual](../kudac/standalone/README.md) has the full rules.

On Linux, the helper that starts a worker closes unrelated supervisor
descriptors before setting the worker's file limit. This lets a program
with many open files or GPU resources start a cell with a smaller
`nofile` limit. The supervisor retains its files.

Use `kuda test --cell engine` on Linux/amd64 to run a package’s self-contained tests in fresh cells (arm64 also has `cell-run` support in code). See [Run each test in a Linux cell](../kudac/standalone/README.md#run-each-test-in-a-linux-cell) for the supported options.

## An example

This program copies a file. Save it as `copy.kd`:

```kuda
pkg main

func copy(from: str, to: str) -> !usize uses /fs:rw {
    arena scratch(1MiB) {
        let data = fs.read_file(scratch, from)?
        return fs.write_file(to, data)?
    }
}

func main() -> i32 uses /fs:rw, /io/stdout:wo, /io/stderr:wo {
    guard os.argc() == 3 else {
        eprintln("usage: copy <from> <to>")
        return 2
    }
    let done = copy(os.argv(1), os.argv(2))
    if done.err != 0 {
        eprintln("cannot copy: error {}", done.err)
        return 1
    }
    println("copied {} bytes", done.val)
    return 0
}
```

1. Build it with `--seal`. This puts a list of the system calls that the program needs, and the `uses` row of `main`, into the program file.

   ```sh
   kuda build --seal -o copy copy.kd
   ```

2. Start it in the sandbox. `--ro` names a folder that it may read, `--rw` one that it may also change.

   ```sh
   kuda cell-run --ro in --rw out ./copy in/today.csv out/copy.csv
   ```

   ```text
   copied 12 bytes
   ```

3. Try what it may not do:

   ```text
   $ kuda cell-run --ro in --rw out ./copy in/today.csv in/copy.csv
   cannot copy: error 30
   $ kuda cell-run --ro in --rw out ./copy /etc/passwd out/x
   cannot copy: error 2
   ```

   Error 30 means that the folder is read-only. Error 2 means that there is no such file: the rest of your file system is not in the sandbox.

## What the program gets

| `main` declares | In the sandbox |
| --- | --- |
| nothing | Its own file, standard output and standard error |
| `/fs:ro` | It can read the folders that you name with `--ro` |
| `/fs:rw` or `/fs:ctl` | It can also change the folders that you name with `--rw` |
| `/net`, in any form | The network of this machine. Without it, there is no network. |
| `/env:ro` | The environment of the command. Without it, the environment is empty. |
| `/io/stdin:ro` | The standard input of the command. Without it, the input is empty. |

In `kuda.toml`, `[capabilities] allow` also recognizes `/window:rw`, `/window:ctl`, `/gpu:rw`, and `/gpu:ctl` (`kudac/pkg.kd`, enforced transitively by `KD4202` and on every non-`main` function by `KD4201`, `#715`). `kuda cell-run` does not mount X11, Wayland, or GPU devices; Linux `--wayland-display` (`#722`) and `--direct-display` builds (which require both `/window:rw` and `/gpu:rw`) talk directly to Wayland Vulkan WSI, `VK_KHR_display`, or `VK_EXT_headless_surface`.

A flag never gives more than the program declares. If you name a folder that the program has no right to, nothing starts:

```text
$ kuda cell-run --rw out ./hello
cell-run: refused --rw out: main of ./hello does not declare /fs:rw
```

A program that was built without `--seal` does not start either, because its rights are not known.

## A seal without the sandbox

A program built with `--seal` protects itself also when you start it directly. The kernel ends it if it makes a system call that is not in its list, and it cannot write files unless `main` declares `/fs:rw` or `/fs:ctl`. The build writes the list to `copy.seal.json`, so you can read it.

The seal looks at the number of a system call, not at its arguments. A sealed program that may open files can open any file that you can read. The sandbox closes that gap.

If the program always works in the same folders, you can also name them in the build. `--seal-ro` names a folder or file that it may read, `--seal-rw` one that it may also change, and you can repeat both. Each path must be absolute:

```sh
kuda build --seal --seal-ro="$PWD/in" --seal-rw="$PWD/out" -o copy copy.kd
```

Now `./copy /etc/passwd "$PWD/out/x"` prints `cannot copy: error 13`, also without the sandbox.

## Exit statuses

| Status | Meaning |
| --- | --- |
| The status of the program | It ran and ended |
| 2 | The command refused a flag, a folder or the program |
| 71 | The sandbox could not be set up, so the program did not start |
| 124 | The time of `--timeout=<ms>` was over |
| 159 | The kernel ended the program because of a system call outside its list |

## What the sandbox does not do

- **The network is all or nothing.** A program with any `/net` capability uses the network of this machine, also its local services.
- **Nothing limits disk space.** Memory is limited to 2 GiB of address space and open files to 1,024.
- **The seal is not a signature.** Who can write the program file can also change what it says. Run only programs that you or someone you trust built.
- A program with `/proc:exec` cannot start another program in the sandbox.

The sandbox needs user namespaces and version 3 of Landlock, the part of Linux that limits which files a program can open. That means Linux 6.2 or later. If one is missing, the command stops with status 71. `--allow-weaker` starts the program anyway and prints what is missing.

## The earlier `cell-run`

The Go-based compiler, now retired, had another command with this name. It took a source file and used the separate `cells` project. Nothing of it is left in this repository. Its measurements are in [Benchmarks](../BENCHMARKS.md).

## Pinned desktop workers

On macOS arm64 and Windows amd64, compile the worker first. Embed the
trusted image into its supervisor so a changed worker fails the comparison
before launch. For example, build the Windows supervisor with these commands.

```sh
kuda build --platform=windows/amd64 -o worker.exe worker.kd
kuda build --platform=windows/amd64 --embed worker=worker.exe -o supervisor.exe supervisor.kd
```

Give the supervisor a trusted, absolute path to the installed worker.

```kuda
var config: cell.CellConfig
config.binary_path = path
config.shm_fd = -1
var worker = cell.SpawnPinned(config, @embed_bytes("worker"))
guard worker.err == 0 else { return 1 }
defer cell.Close(&mut worker.val)
```

The supervisor needs `/fs:ro` and `/proc:exec`. Use `WriteFrame` and
`ReadFrame` on the returned pipes. Workers use `ReadFrameStdio` and
`WriteFrameStdio`. A successful spawn starts the platform launcher. Use
an application handshake to confirm that the worker initialized.

- On macOS the launcher uses `posix_spawn`, an empty environment, two
  explicit pipe actions and a deny-by-default `sandbox-exec` profile. It
  allows the worker image, system libraries, system queries and a read
  of the root directory itself. Launch requires the system sandbox utility.
- On Windows each launch creates an AppContainer profile. Its job limits
  it to one process and ends it when the last job handle closes. Normal
  teardown removes the profile. The startup block includes only the
  application data, profile, Windows and system drive directory variables.
  Install on a local drive. Windows can still grant access to resources
  shared with all application packages.
- `allow_net` enables outbound IP on macOS or the Windows internetClient
  capability. Workers cannot request extra arguments, filesystem grants,
  shared memory, inherited environment, Linux resource limits or weaker
  isolation. Unsupported configurations fail before launch.

A Windows supervisor running a local service can use
`net.listen("unix:service.sock")` with or without parallel tasks. Use a
private working directory. Kuda Factotum clients take an absolute local
drive path. A Windows worker's `internetClient` grant does not request a
loopback exemption.

The supervisor trusts its embedded bytes and the installation directory.
Keep both executables outside directories writable by untrusted users.
The comparison and OS launch use separate path operations. There is no
protection against replacement by a concurrent writer between those steps.
Linux `Spawn`, `VerifySeal`, `Probe` and `cell-run` keep their ELF and
namespace contracts.

To check a desktop host, build `scripts/testdata/desktop_cell.kd` for it,
then run that program with the absolute path of a nonempty private test
file. The supervisor checks its own access first. The worker must fail
both the file read and the connection to the supervisor's loopback listener.
