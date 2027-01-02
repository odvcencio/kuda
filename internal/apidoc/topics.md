<!-- topic: overview | What Kuda is, its targets, and where to look next. -->
Kuda is a systems language without a garbage collector (`v0.26.1`).
- Every non-hidden function (exported or private) and callback declares minimal
  `uses` rows, such as `func main() uses /fs:ro`. The compiler refuses any
  function that reaches more (`KD4201`). `@audited_unsafe` encapsulates `/unsafe/*`.
- A name that starts with a capital letter is exported from its package.
- `kuda build -o app main.kd` writes one static program. `--platform` selects the
  system (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`, `ios/*`).
- `--jobs=<N>` / `KUDA_JOBS=<N>` runs parallel MIR codegen with a 4-target
  bit-exact `.kfc` cache. `kuda daemon start` enables the Linux warm CoW fork server.
- Other targets: `--target=wasm32`, `--target=gopkg`, `--target=ptx|wgsl|metal|spirv`,
  `--target=browser`, and `--target=webgpu`.
  `kuda targets` lists the targets and the platforms.

Next: `kuda api syntax`, `kuda api sugar`, `kuda api modules`, `kuda idioms`, `kuda style`.
`kuda help <command>` prints the usage of a command.
`kuda explain-error KD3203` describes a diagnostic.

<!-- topic: syntax | Functions, bindings, control flow, structs, enums and generics. -->
pkg main

struct Point {
    x: f32,
    y: f32,
}

enum State {
    Idle,
    Running,
}

func Add(a: i32, b: i32) -> i32 {
    return a + b
}

func (self: &Point) NormSq() -> f32 {
    return self.x * self.x + self.y * self.y
}

func Larger<T>(a: T, b: T) -> T {
    return if a > b { a } else { b }
}

func main() uses /io/stdout:wo {
    let p = Point.{ x: 3.0, y: 4.0 }      // let: never changes
    var state = State.Idle                // var: can change
    if p.NormSq() > 1.0 {
        state = .Running
    }
    let busy = match state { .Idle => 0, .Running => 1, }
    println("{} {} {}", Add(1, 2), busy, Larger(4, 9))
}

A line break ends a statement, so you write no semicolons.
The compiler finds the type arguments of a generic call. You do not write them.
`kuda api sugar` has guard, optionals, imports, const blocks and common mistakes.

<!-- topic: sugar | Short forms: guard, optionals, loops, imports, text blocks; mistakes. -->
1. Receiver methods. &T reads, &mut T changes the value:
   func (self: &Point) NormSq() -> f32 { return self.x * self.x + self.y * self.y }
   func (self: &mut Counter) Inc() { self.n += 1 }

2. Leave early with guard:
   guard buf.len >= 4 else { return none }

3. Optionals (?T). ?? and unwrap_or give a default:
   func Find(id: u32) -> ?u32 { return if id > 0 { some(id) } else { none } }
   let port = os.env("PORT") ?? "8080"
   Ask with opt.is_some() and opt.is_none().

4. Loops:
   for b in slice { ... }       // elements
   for i, b in slice { ... }    // index and element
   for i in 0..n { ... }        // 0 to n - 1
   for i in 0..=n { ... }       // 0 to n
   while cond { ... }

5. Import and const blocks. Imports come before all other declarations:
   import (
       std.text
       std.time
   )
   const (
       CR: u8 = 13
       LF: u8 = 10
   )
   A const can hold a table: const Weights: [3]u32 = [1, 2, 4]
   "std/text" is another spelling of std.text. With `module = "example.com/you/app"`
   under [package] in kuda.toml, "example.com/you/app/store" imports your own package.

6. Text over several lines. The indentation of the block is removed, and so is the line
   break before the closing quotes:
   let body = """
       hello
       world
       """
   b"..." gives bytes ([]u8) and takes \r, \n and \x41.

7. Enum shorthand, struct literals, errors and clean-up:
   var state: State = .Idle
   let cfg = Config.{ host: "127.0.0.1", port: 8080 }
   func load() -> i32 ! (ParseErr | IoErr) { return step()? }
   defer fs.close(fd)
   errdefer fs.unlink(partial)

8. Dependencies in kuda.toml:
   [dependencies]
   shimu = "github.com/odvcencio/shimu@v0.1.0"
   [replace]
   shimu = "../shimu"
   `kuda get` fetches what the manifest names. See `kuda help get`.

9. Common mistakes:
   - There is no character literal such as 'x'. Use the number, or a named const.
   - Do not use these words as names: alt arena as break cap chan const continue defer
     else enum errdefer extern fail false for func guard if impl import in let linear
     match module mut none par pkg return rfork struct test trait true type uses var
     verify while.
   - buf[0..mid] and buf[mid..buf.len] can be passed to two mut parameters of one call.
     Two mut slices that overlap are refused (KD3002).
   - "{" starts a value inside the text of println. Write {{ for a brace.

<!-- topic: fmt | Format a file with kuda fmt, or an agent with kuda_fmt. -->
kuda fmt <file.kd>            print the file in the standard format; the file is not changed
kuda fmt --check <file.kd>    exit with status 1 and name the first line that differs when the file is not in that format

One file for each call. Comments and a `#!` line are kept.

The tool `kuda_fmt` of `kuda mcp` takes {"source": "..."} and returns the formatted text.

<!-- topic: types | Numbers, text, slices, units, layouts and vectors. -->
Numbers: i8 i16 i32 i64 isize, u8 u16 u32 u64 usize, f32 f64.
math.bf16_bits(x) and math.bf16_from_bits(b) convert between f32 and BF16 bits in a u16.
An integer literal without a context is i64, and a float literal is f64.
bool, str (text), void.
[N]T is an array, []T a slice that reads, []mut T a slice that writes.
?T is an optional, !T a value or an operating-system error, T ! E a value or an E.
(A, B) is a tuple: `let (a, b) = pair` takes it apart.
func(T) -> R is a function: a name, or a closure `|x: i64| x + 1` that uses no local
variable. &func(T) -> R in a parameter also takes a closure that uses local variables.
enum Shape { Dot, Circle(i64) } holds data. Read it with match:
   match s { .Dot => 0, .Circle(r) if r > 9 => 9, .Circle(r) => r, }
&T and &mut T are references. &[]mut T is a reference to a slice.

Units: Duration (ns us ms s m h), Bytes (B KiB MiB GiB, and KB MB GB in steps of 1000)
and Money ($2.50, in millionths of a dollar).
   const Limit: Bytes = 4KiB
A value with one of these types works in + - and comparisons with a value of its own type.
Other operators, and two different units, are an error (KD2101).

Wire types with a byte order: u16le u32le u64le u16be u32be u64be, and i16le to i64be.
@derive(Wire) writes a struct in that order: `packet.ToWire(buf)`.
@sizeof(T) and @offsetof(T, field) give the layout in memory.

Vectors: Vec<T, N>, Mask<N>, vec4f, vec4i, vec16u8, mat4f. See `kuda api simd`.

<!-- topic: memory | Borrows, arenas and linear values. -->
1. A reference or a slice cannot outlive what it points to (KD3002).
2. An arena gives memory for one block. It is released at the end of the block:
   arena a(4KiB) {
       let buf = a.alloc_zeroed(256)      // []mut u8
   }
   A slice of the arena cannot leave the block (KD3002). When the arena is full, the
   program stops with status 70.
3. A `linear struct` value must be used exactly once (KD3101, KD3102).
4. Two mutable references to the same place cannot be passed to one call (KD3005).
   Split a slice instead: f(buf[0..mid], buf[mid..buf.len]).

Without an arena, a value lives in its function, or in a global `var`.

<!-- topic: errors | Results, error enums, ?, match, defer and errdefer. -->
An operating-system error is a number:
   func open(path: str) -> !i32 uses /fs:ro { return fs.open_ro(path)? }
   let fd = open("in.txt")          // fd.err is 0 when it worked, fd.val is the value

An error enum names the causes:
   enum PortErr { Empty, NotDigit }
   func parse(text: str) -> u16 ! PortErr { fail PortErr.Empty }
A function that can fail in both ways returns T ! (PortErr | Errno). In a match,
.Errno(n) takes the number.
A function without a value writes `!void`, or `!` alone.

?                 pass the error on to the caller
?? or unwrap_or   take a default
match             handle each cause:
   match parse(text) {
       Result.Ok(port) => println("{}", port),
       PortErr.Empty => println("no port"),
       _ => println("not a number"),
   }

A call that drops the result of a function in the same package is refused (KD3203).
Write `let _ = f()` to drop it. The rule does not cover methods, functions of other
packages and runtime calls such as fs.write_file. Check those results yourself.
defer runs at every end of the block, errdefer only when the function fails.

<!-- topic: capabilities | What a function may touch: uses /path:mode. -->
func main() uses /fs:ro, /io/stdout:wo { ... }

Modes: none < stat < ro and wo < rw < ctl. exec starts programs. Write the mode: a path without one does not cover a call that needs ro.
A longer path is covered by a shorter one: /fs covers /fs/journal, not /fs2.

What the calls of the runtime need:
   println, print                     /io/stdout:wo
   eprintln, eprint                   /io/stderr:wo
   io.read_stdin                      /io/stdin:ro
   fs calls that read, fs.exists      /fs:ro
   fs calls that write                /fs:rw
   clock.*                            /clock:ro
   os.env                             /env:ro
   os.random                          /rand:ro
   proc.*                             /proc:exec
   proc.fork, proc.try_wait           /proc/fork:ctl
   rfork(1) { ... }                   /proc/ns:ctl
   factotum.*                         /factotum:rw
   net.* on TCP and UDP               /net:rw, or /net/tcp and /net/udp with a mode
   net.poll                           /net:stat
   os.argc, os.argv, os.pid           nothing
   format, panic, assert              nothing

Every non-hidden function (exported or private) and callback must declare a `uses`
row covering everything it does directly or reaches through callees (`KD4201`).
Pure functions need no `uses` row. `@audited_unsafe` encapsulates `/unsafe/*`
rights so pure callers do not inherit them.
[capabilities] allow in kuda.toml limits the project and every package that it imports
(KD4202).
`kuda build --seal` adds a check by the Linux kernel: it kills the program at a system
call that the compiler did not put into it. `kuda cell-run` starts it in a sandbox.

<!-- topic: concurrency | par, channels, alt, atomics and cancellation. -->
par { left(); right() }       run both, then go on. Each statement is one branch.
A branch cannot write what another branch reads or writes (KD3007). Use atomic.* or a
channel for shared values.

let c = chan<u64>(16)         a channel of integers with 1 to 256 places
c <- 7                        send
let v = <-c                   receive
alt { timeout(10ms) => { } }  wait. This is the only arm that the compiler builds today.

atomic.add_i64(&mut n, 1)     also sub_i64, load_i64, store_i64, xchg_i64, cas_i64
let t = cancel.token()        cancel.trigger(t) and cancel.is_cancelled(t)
@budget(threads = 2)          at most 2 branches in each par of the function (KD3006)

Tasks work in native programs for Linux, macOS and Windows. A program has 128 fibers,
or 4,096 when it is built with --io=uring.
rfork(CAP_IO_STDOUT) { println("ok") }  limit the operations in a block
os.isolate(CAP_NONE, f)                 run f() -> i32 in a child on Linux
rfork(CAP_ISOLATE | CAP_IO_STDOUT) { println("ok") }  run a block in a child
Both child forms need /proc/fork:ctl. Use @budget(threads = 1) with par.
Not built yet (KD2415): par for, alt with receive arms, channels of structs.
`par for` builds with --target=ptx. It then describes a CUDA kernel.

<!-- topic: simd | Vectors: Vec<T, N>, Mask<N> and the simd calls. -->
func main() uses /io/stdout:wo {
    let xs: [4]f32 = [1.0, 2.0, 3.0, 4.0]
    let a: Vec<f32, 4> = simd.load(xs[..], 0)
    let two: Vec<f32, 4> = simd.splat(2.0)
    let big = a > two                       // Mask<4>
    let b = simd.select(big, a * two, a)
    println("{}", simd.reduce_add(b))       // 17.000000
}

N is a power of two from 2 to 64, and a vector has at most 64 bytes (KD2410).
vec4f is Vec<f32, 4>, vec4i is Vec<i32, 4>, vec16u8 is Vec<u8, 16>.
Explicit Vec<f32, 4>, Vec<f64, 2>, Vec<i32, 4>, and Vec<u32, 4> also lower on
--target=wasm32 using simd128 (0xfd prefix), matching amd64 SSE2/AVX2 and arm64 NEON.

make splat               build a vector
load store               read or write xs at an element offset
load_masked store_masked gather scatter
select shuffle min max clamp
fma dot                  floats; fma rounds after the multiply and after the add
sat_add sat_sub sat_mul  integers that stop at the limit
reduce_add reduce_mul reduce_min reduce_max any all count

`kuda build --simd=scalar` uses no vector instructions.

<!-- topic: web | Pages, browser modules, GPU scenes and HTTP servers. -->
kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
   Writes one HTML page that runs a Selena pass graph on WebGPU. See
   `kuda api std.selena` for assets, motion and GPU feedback.

kuda web-build -o site main.kd
   Compiles main.kd to site/app.wasm and writes site/boot.js and site/index.html. The
   program must compute only: no files, no prints. --scene3d adds a WebGPU canvas.

kuda build --target=browser -o app.js main.kd
   Writes a JavaScript module that calls the browser. Values of the browser have the
   type browser.Value:
   import x.browser
   func main() {
       let page = browser.Global().document
       page.title = "Kuda"
   }
   browser.Try, browser.TryAsync and browser.Await handle exceptions and promises, and
   browser.Invoke calls a method if it exists. @export("name") exports a function or a
   constant, and `import "./counter.js" as counter` reads another module.

kuda build --target=wasm32 wave.kd wave.wasm
   Writes a WebAssembly module of functions that only compute. @export("name") before a
   function sets its name in the module.

Servers: std.http reads requests and sends responses. std.web has WebSocket, server-sent
events, signed sessions and page patches. std.scene3d writes GPU commands for scenes.
Pages: a .kdm file in the folder of a package holds HTML components. `kuda check` and
`kuda build` compile it with the package. See docs/KUDA_MARKUP.md of the Kuda repository.

<!-- topic: modules | The std and x modules inside the compiler. -->
Import a module by name: `import std.text`, then `text.Trim...`. No download is needed.
The compiler embeds 64 `std.*` modules (61 named `std.*=` entries plus compiler-linked
`std.text`, `std.crypto`, and `std.sort`). Run `kuda api tiers` for the Tier-1 core (26)
and Tier-2 frontier (38) split.

Text and data
   std.text  std.json  std.toml  std.xml  std.csv  std.cbor  std.wire
   std.time  std.decimal  std.path  std.collections  std.sort  std.core  std.base64
   std.hex  std.uuid  std.mdpp
Files, sandboxes and archives
   std.fs  std.tar  std.flate  std.env  std.cell  std.evdev
Network
   std.http  std.https  std.url  std.tls  std.x509  std.mesh  std.web
Cryptography
   std.crypto  std.sha512  std.aead  std.x25519  std.ec  std.rsa  std.bigmod  std.pqc
   std.mldsa  std.factotum
Numbers and space
   std.math  std.math3d  std.sci  std.space  std.keyframes
Graphics, fonts, scenes and media
   std.audio  std.camera  std.color  std.gpu  std.image  std.imageqa  std.media  std.mtlx
   std.render  std.scene  std.scene3d  std.selena  std.stage  std.studio  std.textlayout
   std.usda  std.window
Protocols
   std.plan9  std.task

x.browser and 7 --browser= WebGPU modules in v0.26.0 (including std.water and
std.openpbr; std.gpu.pprof added post-v0.26.0 in #733) exist only in a build
with --target=browser. See `kuda api web`.
`kuda doc <file.kd>` prints the exported declarations of a file.
Every module has an entry in docs/PACKAGES_AND_STDLIB.md of the Kuda repository.

<!-- topic: cli | The commands of kuda and the flags used most. -->
kuda new <name>                        make a project in a new folder
kuda init [name]                       make a project in this folder
kuda run <file.kd|dir> [-- args...]    compile a program and start it
kuda build -o <output> <file.kd|dir>   compile a program
kuda check <file.kd|dir|kuda.toml>     report errors, and write no program; also *.sel
kuda test [--cell] [--embed n=p] [--changed] <file.kd|dir>  run test blocks
kuda verify [--strict] [--json] <path> check, and prove contracts and layouts
kuda lint [--strict] <file.kd>         report doubtful code
kuda fix [--write] <file.kd>           propose main uses & KD7015/KD7019 rewrites
kuda fmt [--check] <file.kd>           print a file in the standard format
kuda daemon start|stop|status          manage the Linux warm CoW fork server
kuda get                               fetch the dependencies of kuda.toml
kuda lock [--verify], kuda audit       write or check kuda.lock
kuda doc <file.kd>                     print the documentation of a file
kuda md render -                       turn Markdown from standard input into HTML
kuda highlight <file|->                print code as HTML with colours
kuda api [topic|word]                  search these topics and the reference
kuda idioms [section]                  print the idioms guide
kuda style [section]                   print the project-level style guide
kuda explain-error <KDxxxx|--all>      describe a diagnostic
kuda facts <file.kd|dir>               print what each function costs
kuda pprof top [--cum] [--focus NAME]  inspect CPU/GPU profiles (--focus post-v0.26.0)
kuda lsp, kuda mcp                     serve an editor, serve an agent

Common flags of build:
   --platform=<os/arch>   the system of the program; `kuda targets` lists them
   --target=<t>           wasm32, gopkg, ptx, wgsl, metal, spirv, browser, webgpu
   --jobs=<N>, -j <N>     parallel MIR codegen (1..16; 4-target .kfc cache)
   --daemon               send check/build to the warm kuda daemon (Linux only)
   --direct-display       direct Vulkan VK_KHR_display/headless (Linux amd64)
   --wayland-display      pure-GPU Wayland Vulkan WSI (Linux amd64)
   --seal                 let the Linux kernel refuse other system calls
   --seal=strict          also deny undeclared network and process calls
   --proof=<verdict.json> bind a verify/LRAT verdict into the signed receipt
   --sign-key=<file>      sign the sealed program with a mod keygen key
kuda verify-receipt --require-signed --pubkey <trusted-hex> [--require-facts] [--require-proof] <program>
   --pprof                sample CPU use
   --embed <name>=<path>  put a file into the program

`kuda help` lists every command, and `kuda help <command>` prints its usage.

<!-- topic: builtins | Functions that need no import. -->
Output      println print eprintln eprint. {} takes the next argument, {name} prints a
            value, and {n:04} {x:.2} {n:#x} {name:<10} print it in a format.
Format      format(buf[..], "{host}:{port}") -> ?str writes into buf, and gives none when
            the text does not fit.
Stop        panic("no route to {name}") and assert(n == 4, "{n} of 4 rows") print the file
            and the line, and end the program with status 70.
Values      some none assert min max abs sqrt
Results     .err .val .unwrap_or(x)      Optionals  .is_some() .is_none() .unwrap_or(x)
Text        .len .bytes() .contains(x), and str.slice str.trim str.contains
            str.starts_with str.ends_with str.split_line str.index_of str.from_bytes
Files       fs.open_ro fs.open_rw fs.open_new fs.open_append fs.close fs.read_fd
            fs.write_fd fs.pread fs.pwrite fs.append fs.fsize fs.read_file fs.write_file
            fs.mmap_ro fs.munmap fs.exists fs.list fs.mkdir_all fs.rename fs.unlink
            fs.rmdir fs.chmod fs.mode fs.symlink fs.readlink fs.truncate fs.fsync
            fs.sync_dir fs.create_executable fs.unlink_checked
Disk        disk.set_write_budget(n) limits all bytes written to files; disk.bytes_written
System      os.argc os.argv os.env os.exit os.pid os.random os.self_exe os.windows
Input       io.read_stdin io.read_stdin_some
Clock       clock.wall_ns clock.mono_ns clock.sleep_ms
Processes   proc.run proc.exec proc.spawn proc.start proc.start_pipes proc.wait_nb proc.kill
            proc.fork proc.try_wait
Namespace   rfork(1) { bind("work", "/tmp") ... } on Linux: a program that the block
            starts sees the folder work at /tmp. bind(from, to, 8) is read only.
Memory      storage.copy(dst, src) storage.select_bank
Network     net.listen net.accept net.dial net.read net.write net.close net.shutdown
            net.try_read net.try_peek net.try_write, which do not wait
            net.udp_bind net.udp_send_to net.udp_recv_from, and forms with a timeout
            net.poll net.peer_addr net.local_port
            net.wss_dial net.wss_send net.wss_close, only on Windows and without tasks
Window      window.open window.poll window.present window.wait window.close: see
            docs/NATIVE.md of the Kuda repository. They draw on Windows only
Numbers     math.sqrt math.exp math.sin math.cos math.tan math.asin math.acos
            math.atan2(y, x) math.floor math.ceil math.trunc math.round math.round_even
            math.copysign math.hypot math.f32_bits math.f64_bits math.f32_from_bits
            math.f64_from_bits
Compile time  @sizeof @offsetof @embed_bytes @embed_str @mdpp @mdpp_file
            @mdpp("# Title") and @mdpp_file("page.md") are the HTML of a Markdown text,
            as []u8, made during the build. The page lies in the folder of the .kd file
            or below it (KD5003).

std.math has ExpF64, LogF64, TanF64 and more, with stated error bounds.
In the language but not built yet (KD2415): @bytes, iterator methods, mul_hi,
mul_wide, len(x). Write x.len instead of len(x).

<!-- topic: diagnostics | The ranges of KD codes and how to look one up. -->
KD1xxx  syntax
KD2xxx  types, literals, patterns, units, generics. KD2415: not built yet
KD3xxx  memory and errors: a borrow that escapes (KD3002), two mutable borrows
        (KD3005), a race (KD3007), an unread result (KD3203), @realtime (KD3405)
KD4xxx  capabilities: missing in uses (KD4201), outside the allow list (KD4202);
        unsafe code (KD4301), @constant_time (KD4401)
KD5xxx  packages, manifests and downloads
KD6xxx  .kdm components
KD7xxx  lint findings, such as a call of a deprecated function (KD7018)
KD8xxx  recursion and stack size (KD8003), limits on steps (KD8005), checks of an
        interpreter

kuda explain-error KD3203    the meaning of one code, with the fix
kuda explain-error --all     every code
kuda check --json <path>     the diagnostics as JSON

<!-- topic: recipes | Small programs to copy. -->
1. Hello:
   pkg main
   func main() uses /io/stdout:wo {
       println("hello")
   }

2. A script. Make the file executable and start it by name:
   #!/usr/bin/env -S kuda run
   func main() uses /io/stdout:wo {
       println("{} arguments", os.argc() - 1)
   }

3. Read a file:
   pkg main
   func main() uses /fs:ro, /io/stdout:wo {
       arena a(1MiB) {
           let text = fs.read_file(a, "notes.txt")
           guard text.err == 0 else {
               println("error {}", text.err)
               return
           }
           println("{} bytes", text.val.len)
       }
   }

4. A program that fails with a status:
   pkg main
   func main() -> i32 uses /io/stderr:wo {
       eprintln("no input")
       return 2
   }

5. A test, started with `kuda test double.kd`:
   pkg double
   func Double(x: i32) -> i32 { return x * 2 }
   test "double" { assert(Double(4) == 8) }

6. Build for other systems:
   kuda build --platform=linux/arm64 -o app-arm64 main.kd
   kuda build --platform=darwin/arm64 -o app-mac main.kd
   kuda build --platform=windows/amd64 -o app.exe main.kd

<!-- topic: std.scene | Compose layers of scene edits into one object. -->
import std.scene

let asset = [scene.Edit.{ path: "/Library/Ball", fields: scene.Diameter,
    values: scene.Values.{ diameterUm: 25000 } }]
let world = [scene.Edit.{ path: "/World/Ball", fields: scene.Reference | scene.Dynamic,
    reference: "/Library/Ball", values: scene.Values.{ dynamic: true } }]
let layers = [scene.Layer.{ name: "asset", edits: asset[..] },
              scene.Layer.{ name: "layout", edits: world[..] }]
let ball = scene.Resolve(layers[..], "/World/Ball")
assert(ball.status == scene.Ok && ball.values.diameterUm == 25000)
assert(scene.Source(&ball, scene.Diameter).layer == "asset")

Order layers from weakest to strongest. A field that an edit names wins, also when its
value is false or zero.
scene.Validate(layers[..]) checks every path. scene.SameGeometry(&a, &b) and
scene.Changes(&a, &b) tell which of the mesh, render data, physical properties and
placement must be built again.

Edit.weights is a slice of scene.Weight.{ name: "face:smile", value: 0.5 }.
ResolveWeight(layers[..], path, name) returns one channel with status, authored, value
and origin. Zero is an explicit value. ResolveWeights(layers[..], path, names[..],
out[..]) resolves the named channels and the ordinary fields together. WeightChanges
compares one channel, so a deformation can keep the same mesh.

<!-- topic: std.selena | Run WebGPU and Metal graphs, compile shaders and make solids. -->
Run a graph in a browser with WebGPU
   kuda build --target=webgpu -o pulse.html examples/selena/feedback/scene.sel
   Open pulse.html to see a compute pass animate ten bars and set the
   indirect draw arguments. Open pulse.html?feedback to receive
   16 words per frame in selena-feedback events on the canvas.

   kuda run examples/selena/metal -- --web mesh
   kuda build --target=webgpu --assets mesh --motion examples/selena/metal/motion.kd -o brooch.html examples/selena/metal/scene.sel
   Choose a new directory and a new HTML file. The page includes the
   assets, shaders and motion. Drag to turn, scroll to zoom and press
   Space to pause. Open a window on an Apple Silicon Mac with
   kuda run examples/selena/metal -- --live

Stream virtual geometry from GPU feedback
   kuda run examples/selena/stream -- reef
   kuda build --target=webgpu --assets reef --pages reef/geometry.bin --motion examples/selena/stream/motion.kd -o parallax.html examples/selena/stream/scene.sel
   Add --accumulate water for a WebGPU lens. Press F for a still, then
   use [ and ] to change focus. The motion file must also export Expose.
   Add --focus-depth z to tap a surface and focus with FocusDistance.
   Select Save EXR after the last sample to download a linear HALF frame.
   Open parallax.html for a standalone scene. Replace --pages with
   --stream-pages and use -o reef/live.html for byte-range delivery.
   Run kuda run scripts/selena_serve -- reef/live.html reef/geometry.bin 8080
   and open the printed address. Drag to change which pages are resident.
   See docs/SELENA_GRAPHS.md for PackMeshPages, slot selection and retry.
   On Apple Silicon, kuda run examples/selena/stream -- --exr flight.exr 24 8
   saves frame 24 with eight shutter samples before grading. Use --exr-wide
   for the million-instance scene. Supply a new filename.
   kuda run examples/selena/stream -- --png focused.png 0 32 --lens 2.78 1.2
   takes a 16-bit proof focused at 2.78 meters and f/1.2 on Apple Silicon.
   See docs/SELENA_FILM.md for SampleLens and FocusedCameraRay.

Shaders on the command line:
   kuda check paint.sel                 check a shader
   kuda build -o paint paint.sel        write WGSL, Metal, a JSON plan and defaults
   kuda selena --wgsl paint.sel         print one stage; --compute selects the other one
   --material <name> selects a material. `kuda help selena` prints the full usage.

These pages in docs/ of the Kuda repository describe the functions inside a shader:
   SELENA_SAMPLING.md (hemispheres, disks and cones), SELENA_GGX.md (reflection),
   SELENA_RAY_FRAMES.md (camera rays, refraction), SELENA_PBR.md (materials, sky light)
   and SELENA_COLOR.md (tone mapping, color spaces).

Pass graphs on the command line:
   kuda check scene.sel                 check a graph with its shaders
   kuda selena --plan scene.sel         print the order of the passes as JSON
   kuda build -o frame scene.sel        write the files of all stages
   For a shader alias, Kuda reads alias.sel beside the graph.
   kuda selena --check --shader alias=file.sel#Material scene.sel takes another one.
   kuda run examples/selena/metal -- brooch.png --verify
   On Apple Silicon macOS this runs the graph and saves a new PNG file.
   kuda run examples/selena/metal -- orbit.png --loop
   This writes a three-second animated PNG from 72 GPU frames.
   kuda test examples/selena/graph_tests checks inputs without a GPU.

Shaders in a program:
   import std.selena
   var out: selena.ShaderOutput
   if !selena.CompileShader(source, "", &mut out) { ... }   // "" is the default material
   Read out.renderWGSL[0..out.renderBytes], renderMetal[0..metalBytes],
   computeWGSL[0..computeBytes], computeMetal[0..kernelBytes], plan[0..planBytes] and
   defaults[0..defaultBytes]. After an error, read out.line and
   out.message[0..out.messageBytes]. The same value can be used again.

Graphs in a program: selena.GraphSources(source, shaders[..], &mut out) -> usize finds
the aliases. It needs an array of selena.GraphShader and a selena.GraphOutput. Fill in
source for each alias. selena.CompileGraph(source, shaders[..count], &mut out) -> bool
checks the bindings, orders the passes and enforces the budgets for memory and commands.
Neither call needs a capability. The plan is out.plan[..out.planBytes]. out.order lists
the passes in the order in which they run, by their place in the source. out.needs[i] has
one bit for each pass that pass i needs directly. After an error,
shaders[out.failedShader - 1] is the shader with the problem, unless failedShader is 0.
See examples/selena/graph.

Run a pass graph on Metal
   var program: selena.NativeGraph
   var stages: [131072]u8
   var out: selena.GraphOutput
   selena.CompileNativeGraph(source, shaders[..], stages[..], &mut program, &mut out)
   returns true when the graph links and the byte pool fits. Keep the source
   strings and stages alive while using program. Set width and height on a
   selena.GraphFrame and name uploads and uniforms with selena.GraphBinding.
   GraphDefaults(&program, stages[..], name, block[..]) copies a uniform block.
   CheckGraphFrame(&program, stages[..], &frame, inputs[..], rgba.len, 0)
   returns 0 for valid inputs on any platform.

   For a live session, set perFrame on each binding that changes.
   OpenGraph(&program, stages[..], &frame, inputs[..], slots, &mut session)
   needs /gpu:rw, a GraphSession and 1 to 3 frame slots. For presentation,
   call OpenGraphWindow on the main thread, then OpenWindowGraph with
   the window handle just before the session. Both need /window:rw and
   /gpu:rw. PollGraphWindow reads input and the drawable size.

   SubmitGraph(&session, updates[..]) returns a ticket or GraphBusy if
   all slots are in use. Supply exactly the perFrame bindings. PollGraph
   checks a ticket. CollectGraph(&session, ticket, pixels[..], feedback[..])
   releases the slot on completion. Both return GraphPending while the
   GPU works. Use an empty pixel slice for a window.
   Collect every ticket before ResizeGraph(&session, width, height).
   Resizing retains pipelines, geometry, history and fixed targets.
   CloseGraph(&mut session) drains the queue. Then call CloseGraphWindow
   if you opened a window. See examples/selena/metal/live.kd.

   selena.RenderGraph(&program, stages[..], &frame, inputs[..], rgba[..])
   returns !void and needs /gpu:rw. Compute, indexed or procedural draws
   and post effects share one command buffer per frame. Each output has
   width * height * 4 bytes in RGBA order from the top left. Set frame.repeats
   and use perFrame bindings for changing uniforms or uploads. Set captureAll
   to receive an image for each frame. Use RenderGraphWithFeedback with
   an extra output slice to get the final 64-byte feedback buffer.
   In a post shader, screenSize() measures the output viewport in pixels
   and sceneSize() measures the scene texture.
   GraphMessage(code) describes errors. Other platforms return GraphUnsupported.
   See docs/SELENA_GRAPHS.md and examples/selena/metal.

Compute on this machine:
   DispatchCompute(&result, inputs, output, items, repeats) -> !void uses /gpu:rw
   runs a compute shader that you compiled, with storage arrays whose length is known
   only when it runs. Pass the buffers for reading in the order of their bindings, and
   the last read_write buffer as output. The shader must guard the last workgroup, which
   can be larger than the rest of the data. Repeats use the same memory on the device.
   It uses Metal on darwin/arm64. Other platforms return ComputeUnsupported, and
   ComputeMessage(code) describes an error. See examples/selena/transport.

Solids: TurnPlan and TurnMesh make a turned solid from a profile, TurnBezier makes the
profile, and LoftPlan and LoftMesh join rings. Lengths are integer micrometres. The mesh
goes into your buffers: f64 positions in millimetres and u32 triangle indices.
SolidProperties(xyz, indices) gives volume in mm³, area in mm², centroid in mm and
inertia for density 1.

Geometry: BeginSculpt edits triangles, PatchWeights, EvaluatePatch and OffsetPatch sample
a bicubic surface, BuildBVH and RefitBVH prepare ray queries, FieldFractal gives a value
and a gradient, VolumeStep composites a medium. Sample2D gives scrambled Sobol samples,
GGXReflection a reflection with its probability density, and RayOrigin the start of a new
ray outside the error bounds of its triangle.

Files: EncodePngRGBA8 writes display-ready sRGB bytes with straight alpha.
For animation, set the frame count and delay fraction on ApngOptions.
Reserve ApngFrameSize(width, height, options, 0) bytes. Append the result
of EncodeApngFrameRGBA8(width, height, options, frame, rgba, dst) to one
file for each frame, starting with frame zero. See docs/SELENA_FILM.md.
EncodeExr writes named float channels. PngSize and EncodePng write a picture for a
screen. FilmOptions sets the exposure in stops, the order of the channels, the bit depth
and the tone mapping; with FilmOptions.data the PNG holds linear material data.
GlbSize(&mesh) and EncodeGlb(&mesh, bytes) write a model, and return 0 for wrong input.
A GlbMesh has positions, normals, indices, metersPerUnit and linear PBR factors. Add
texcoords to embed PNG images for base color, metallic-roughness and normals. UVSplit.Split
doubles the vertices at seams. TexelGutter picks covered texels near an edge, to fill the
border that texture filters read.

GPU commands: Dispatch, Draw, DispatchIndirect and DrawIndirect write commands of 20
bytes. Give the returned offset to the next command; 0 means that the write failed.
AdvanceSimulation carries the rest of a fixed time step to the next frame.
The Kuda repository has runnable programs in examples/selena.

<!-- topic: std.image | Zero-alloc image header probing, resizing, GIF89a, baseline JPEG, and VP8L lossless WebP. -->
std.image provides zero-allocation, caller-owned-buffer image codecs and resampling:

Probing: Probe(data: []u8) -> ImageInfo ! ImageErr detects PNG (with IHDR color-type,
bit-depth, compression, filter, and interlace checks), JPEG (SOF0/SOF2), WebP
(VP8/VP8L/VP8X), and GIF (87a/89a). CheckDimensions enforces side <= 16384 and
pixels <= 67108864; SMT verify blocks prove the corresponding bounded pixel, byte-size,
and RIFF chunk arithmetic invariants.

Scaling: ScaleScratchLen, ScalePlane, and ScaleRgba8 resize via separable 2-pass
Bilinear, CatmullRom, or Lanczos3 filters into caller-owned scratch and output buffers.

GIF89a: EncodeGif, EncodeGifAnim, and DecodeGif implement LZW encode/decode, median-cut
palette quantization with 2 Lloyd passes, Floyd-Steinberg dithering (widths <= 4096),
transparency, interlace, disposal methods 0..3, and animated GIF output.

JPEG: EncodeJpeg and DecodeJpeg implement baseline DCT JPEG (SOF0, 8x8 FDCT/IDCT,
standard Annex K quantization & Huffman tables, YCbCr 4:4:4 and 4:2:0, quality 1..100,
strict SOS & EOI checks, restart markers).

WebP: ProbeWebp, WebpScratchLen, EncodeWebpLossless, and DecodeWebp implement RIFF/WebP
containers (with VP8X consistency & padding checks), VP8 keyframe header probing, and
bit-exact VP8L lossless encode/decode (all 4 transforms, color cache, meta prefix codes).

<!-- topic: std.audio | Zero-alloc WAV, resampling, BS.1770-4 loudness, and Ogg/Opus framing. -->
Zero-allocation audio utilities using caller-owned buffers and typed `AudioErr`
returns:

- RIFF/WAVE: `ProbeWav`, `DecodeWavPcm16`, `DecodeWavF32` (PCM16, PCM24, IEEE
  F32, and `WAVE_FORMAT_EXTENSIBLE`), `EncodeWavPcm16`, `EncodeWavF32` (18-byte
  `fmt ` chunk with `fact` chunk).
- Resampling & remixing: `ResampledFrames`, `ResampleF32`, `ResamplePcm16`
  (cascaded 2x half-band decimation + Kaiser-sinc polyphase filter),
  `RemixChannels`, `RemixChannelsWithMask` (ITU-R BS.775), `Pcm16ToF32`,
  `F32ToPcm16`.
- Loudness (ITU-R BS.1770-4 / EBU R128): `MakeKWeight`, `MeasureLoudness`,
  `MeasureLoudnessWithMask`, `MeasureTruePeak`, `NormalizeLoudness` (two-pass
  gated LUFS/LRA, 4x/2x/1x oversampled true-peak detector by sample rate,
  verified look-ahead brickwall limiter).
- Ogg / Opus framing (RFC 3533 / RFC 7845): `OggCrc32`, `OggCrc32Update`,
  `ParseOggPage`, `WriteOggPage`, `ParseOpusHead`, `WriteOpusHead`,
  `WriteOpusTags`.
