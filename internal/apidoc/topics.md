<!-- topic: overview | Kuda v0.14.0 architecture, core invariants, and zero-GC systems model. -->
Kuda (Delta Andromedae) is a Plan 9-native, zero-GC systems language and toolchain.
- Exports follow Go-style capitalization (zero visibility keyword; do NOT write pre-v0.10 modifiers).
- Canonical native binary target is --target=bin (default for kuda build; cross-compile via --platform=linux/amd64,darwin/arm64,windows/amd64 or --platform=all).
- Other targets: --target=wasm32, --target=gopkg, --target=js, --target=ptx, --target=native.
- Single Typed MIR lowers all targets with deterministic compile-time layout and safety checks.
- Grammar: GLR=0, zero external scanners.
- Modern syntax sugar: run `kuda api sugar` (or MCP `kuda_api` with `topic="sugar"`).
- Canonical formatter: run `kuda api fmt` (or MCP `kuda_api` with `topic="fmt"`).

<!-- topic: syntax | Functions, bindings, control flow, structs, enums, traits, and generics. -->
pkg main
func Add(a: i32, b: i32) -> i32 { return a + b }
let x: i32 = 1         // immutable binding
var y: i32 = 2         // mutable binding
struct Point { x: f32, y: f32 }
let p = Point.{ x: 1.0f32, y: 2.0f32 }   // .{} struct literals
enum State { Idle, Running { hz: u32 } }
let s = State.Running.{ hz: 60 }         // dot paths or .Idle shorthand
func (self: &Point) NormSq() -> f32 { return self.x * self.x + self.y * self.y }
trait Show { func Name(self: &Self) -> str }
impl Show for Point { func Name(self: &Point) -> str { return "Point" } }
Go-style ASI inserts semicolons automatically.
See `kuda api sugar` for receiver methods, guard, ?T/??, multiline strings, grouped import/const, and common gotchas.

<!-- topic: sugar | Modern Kuda 0.14.0 syntax sugar, idioms, module deps, and common gotchas. -->
1. Receiver methods (same-package or cross-package):
   func (self: &Point) NormSq() -> f32 { return self.x * self.x + self.y * self.y }
   func (mut self: &mut Counter) Inc() { self.n = self.n + 1 }

2. Early-exit guard:
   guard len(buf) >= 4 else { return none }

3. Optionals (?T) and nil-coalescing (??):
   func Find(id: u32) -> ?u32 { ... }
   let port = os.env("PORT") ?? "8080"
   let v = opt.unwrap_or(0) // opt.is_some(), opt.is_none(), some(x), none

4. Loops:
   for i, b in slice { ... }    // indexed iteration
   for b in slice { ... }       // element iteration
   for i in 0..n { ... }        // half-open range
   for i in 0..=n { ... }       // inclusive range
   par for i in 0..n { ... }    // race-checked parallel loop

5. Grouped Go-style imports and const blocks:
   import (
       "std/text"
       "github.com/odvcencio/shimu/net/http"
   )
   const (
       CR: u8 = 13u8
       LF: u8 = 10u8
   )
   Set `module = "github.com/you/app"` under `[package]` in kuda.toml to use Go-style imports with short `pkg server` names (`kuda fmt` automatically groups 2+ imports). Dotted imports remain supported.

6. Dedented multiline strings:
   let body = """
       hello
       world
   """
   Wrap with str.as_bytes("""...""") for []u8 when escape-free.
   Keep b"..." for byte strings containing \r, \n, or \x.. escapes.

7. Dot-enum shorthand, struct literals, tuples, errors, cleanup:
   let st = .Idle
   let cfg = Config.{ host: "127.0.0.1", port: 8080 }
   let (a, b) = pair
   func load() -> i32 ! (ParseErr | IoErr) { let x = step()?; return x }
   defer { close() }
   errdefer { rollback() }
   Exports use Go-style capitalization (no pub keyword). Go-style ASI inserts semicolons.

8. Go-style module deps in kuda.toml:
   [dependencies]
   shimu = "github.com/odvcencio/shimu@v0.1.0"
   # Unpublished commits: full 40-char or short 7..39-char lowercase hex SHA,
   # or Go-style pseudo-version (v0.0.0-YYYYMMDDHHMMSS-<12..40 hex>,
   # vX.Y.Z-0.YYYYMMDDHHMMSS-<hex>, or vX.Y.Z-pre.0.YYYYMMDDHHMMSS-<hex>).
   [replace]
   shimu = "../shimu"
   "github.com/odvcencio/shimu" = "../shimu"
   # Precedence: KUDA_REPLACE > root [replace] > dependency [replace].
   # Relative paths in KUDA_REPLACE and root [replace] resolve against the root
   # project directory; module identity is still enforced (KD5014).
   [modules]
   private = ["github.com/your-org/*"]   # or $KUDA_PRIVATE
   kuda get (manifest mode) skips replaced deps; explicit kuda get <module>@<tag|sha|pseudo-version> [--repo <url>] fetches the requested ref.

9. Common gotchas:
   - `at` is a reserved grammar keyword (cap X at "/path"); never name variables `at`.
   - No single-quote char literals ('x'); use u8 literals (e.g. 58u8) or named consts.
   - Use split_at_mut_left(s, mid) / split_at_mut_right(s, mid) for disjoint slice halves.
   - In .kdm templates, interpolate {"Vec<T, N>"} instead of raw &lt; to avoid double escaping.

<!-- topic: fmt | Canonical kuda fmt CLI and MCP kuda_fmt usage guide. -->
CLI usage:
  kuda fmt                       Format current directory (.) recursively in-place, printing modified paths.
  kuda fmt .                     Same as bare `kuda fmt`.
  kuda fmt ./...                 Recursively format .kd and .kdm files in-place, printing modified paths.
  kuda fmt <dir>                 Recursively format directory in-place (skips .git, .kuda, dist, node_modules, vendor, .cache).
  kuda fmt -w <file|dir>         Explicit in-place formatting.
  kuda fmt <file.kd>             Format a single file and print canonical output to stdout (pipe/editor mode).
  kuda fmt -                     Read stdin and write formatted output to stdout.
  kuda fmt -l [paths...]         List unformatted files without modifying them (defaults to .).
  kuda fmt --check [paths...]    CI gate: list unformatted files and exit non-zero (defaults to .).
  kuda fmt --stdout [paths...]   Write formatted output to stdout even for directories/multiple files.

Notes:
  - Preserves leading `#!` shebangs and comments (leading, block, trailing, and inline).
  - Strictly deterministic and idempotent: Format(Format(x)) == Format(x).

MCP tool `kuda_fmt`:
  - Format inline source: {"source": "...", "filename": "main.kd"} (or "page.kdm").
  - Check inline or path: {"path": ".", "check_only": true}.
  - Format file or directory in-place: {"path": ".", "write": true}.

<!-- topic: types | Scalars, wide ints, endian wire types, units, @wire, and @repr. -->
Scalars: bool, str, void, any, usize, isize, i8..i128, u8..u128, f32, f64.
Endian wire types: u16le, u32le, u64le, u16be, u32be, u64be, i16le..i64be.
Physical unit literals: Duration (ns, us, ms, s, m, h), Bytes (B, KiB, MiB, GiB, KB, MB, GB), Money ($1.00 = 1_000_000).
@unit("m/s") checks dimensional compatibility statically in expressions and const initializers (KD2903).
@wire(size = N, align = A) enforces zero implicit padding with @sizeof(T) and @offsetof(T, field).
Tuples: (T, U), destructure with let (a, b) = pair.

<!-- topic: memory | 3-rule zero-GC memory safety: borrows, lexical arena, linear handles. -->
1. Non-escaping borrows: &T and &mut T cannot outlive their owner (KD3002).
2. Lexical arenas: arena a(4KiB) { ... } bump-allocates without GC; slices cannot escape a.
3. Linear handles and disjointness: linear struct/enum values (and Fid, Grant) must be consumed once (KD3101); no overlapping &mut aliasing (KD3005/KD3002); split slices with split_at_mut_left / split_at_mut_right.
Fiber stacks: 4 KiB / 32 KiB enforced via @budget(stack = 32KiB, alloc = 0).

<!-- topic: errors | Errno results (!T), typed error unions, optionals (?T), defer/errdefer. -->
Fallible errno return: func open() -> !Fid  (or shorthand ! for void).
Typed error union: func load() -> i32 ! (ParseErr | IoErr).
Propagate with ?; handle optionals (?T) with ?? fallback, is_some(), is_none(), unwrap_or().
Note: for niche slice optionals (?[]u8) on C23, prefer .unwrap_or(b"").
LIFO cleanup: defer { ... } runs on every exit; errdefer { ... } runs only on error return.

<!-- topic: capabilities | Plan 9 uses /path:mode, Grant<Schema, Iface>, and 3-layer print/log model. -->
Mode lattice: none < stat < ro, wo < rw < ctl (exec for /proc:exec).
Declare capabilities on functions: func main() -> ! uses /fs:ro, /io/stdout:wo.
3-layer output/diagnostic model:
  1. println/print/eprintln/eprint WITH uses /io/stdout:wo (/io/stderr:wo): always emitted program output.
  2. log.debug/log.info/log.warn/log.error: zero-capability-contagion stderr diagnostics, filtered at compile time by --log-level=off|error|warn|info|debug (default info in release, debug with --debug or kuda test; always elided in @realtime).
  3. Bare println (no capability): debug-exempt; elided in release builds and @realtime, emitted with --debug/-g or kuda test.
Typed grants: cap Store at "/store" { file "data": rw u64, } + capability Reader { ... } + Store_open_data_as_Reader() -> !Grant<Store, Reader> with delegate (attenuation-only, KD4212), revoke, clunk.

<!-- topic: concurrency | M:N work-stealing fibers, par, chan<T>, alt, rfork, race-free rules. -->
Default runtime: --runtime=fibers (M:N work-stealing with epoll netpoll); alternative --runtime=pthread.
Fork-join: par { branchA; branchB } — write-write and read-write races rejected statically (KD3007).
Channels & select: chan<T>, send/recv, alt { x := <-ch => ..., timeout(10ms) => ... }.
Isolated child namespace: rfork(0) { ... }.

<!-- topic: simd | Portable Vec<T, N>, Mask<N>, vec4f/vec4i/vec16u8, @deterministic/@fastmath. -->
Portable vectors: Vec<f32, 4> (interchangeable with vec4f), Vec<i32, 4> (vec4i), Vec<u8, 16> (vec16u8), Mask<N>.
Built-in ops: simd.fma, simd.dot_f32, simd.splat.
Dispatch flags: --simd=auto|scalar|avx2|neon|simd128.
Use @deterministic for bit-exact reductions; @fastmath enables reassociation/FMA.

<!-- topic: web | Kuda Markup (.kdm), SSR, islands, KGPU v2, and Shimu (x.web, x.scene3d). -->
.kdm compiles to zero-VDOM SSR HTML + scoped CSS + Nonce CSP L3; static pages ship 0 B JS.
Interactive @island components emit freestanding WASM32 + GSXM 24-byte DOM patches using data-shimu-* attributes and X-Shimu-Nav/X-Shimu-Redirect headers.
x.scene3d encodes KSCN v2 -> KGPU v2 binary frames for WebGPU replay (0 host imports in client.wasm).

<!-- topic: mdpp | Compile-time @mdpp / @mdpp_file intrinsics and kuda md subcommands. -->
@mdpp("# Title\n...") and @mdpp_file("rel.md") render Markdown++ HTML into .rodata ([]u8) at compile time with gotreesitter Kuda/.kdm fence highlighting.
@mdpp_file rejects absolute paths and .. traversal (KD5003).
CLI: kuda md render|fmt|lint|parse|check-examples; kuda doc --format=md|mdpp|html|json.

<!-- topic: cli | Core kuda CLI commands and flags. -->
kuda api [topic|std.mod|x.mod|mod.Sym|search <q>] [--json|--compact|--all|--source]
kuda doc [--format=md|mdpp|html|json] [--short] <file|dir|std.mod[.Sym]> [Sym[.Member]]
kuda check [--no-cache] [--locked] <file|dir|kuda.toml>
kuda build [--target=bin|native|gopkg|wasm32|js|ptx] [--platform=os/arch,...|all] [--debug|-g] [--log-level=off|error|warn|info|debug] [-o out] <input>
kuda run [--debug|-g] [--log-level=...] <file.kd|dir> [-- args...]
kuda test [--filter re] [--sim] [--bench re] <file|dir>
kuda verify [--emit-tla dir] [--emit-lean dir] <file.kd|.kdm>
kuda fmt [-w] [-l] [--check] [--stdout] [path|dir|./...|-]
kuda highlight [--html|--json] [--lang kuda|kdm] [file|-]
kuda md <render|fmt|lint|parse|check-examples> [file.md|-]
kuda explain-error <KDxxxx|--all>
kuda lsp / kuda mcp / kuda doctor

<!-- topic: builtins | Summary of built-in functions, scoped namespaces, and attributes. -->
Use 'kuda api search <name>' to find any builtin, attribute, or std.*/x.* symbol.
Output & logs: println, print, eprintln, eprint, log.debug, log.info, log.warn, log.error.
Core: len, some, none, is_some, is_none, unwrap_or, assert, assert_eq, clunk, mul_hi, mul_wide.
Iterators: .iter().map/filter/fold/reduce/sum/count/any/all/find/zip/enumerate/take/skip/chunks/windows.
OS/Plan 9: fs.*, os.*, io.*, net.*, proc.run, clock.*, rand.*, plan9.*, atomic.*, cancel.*, mem.*, disk.*, arena.*.

<!-- topic: diagnostics | KDxxxx diagnostic code ranges and remediation workflow. -->
KD1xxx: syntax (GLR=0 parser)
KD2xxx: types, @wire layouts, units (KD2903), generics, derives
KD3xxx: memory safety — borrows/arena escape (KD3002), &mut alias (KD3005), par race (KD3007), linear leak (KD3101), errdefer (KD3205)
KD4xxx: Plan 9 capabilities (KD4201), allowlist (KD4202), delegation attenuation (KD4212), supply chain (KD4305/KD4306)
KD5xxx: packages, manifests, @mdpp_file path safety (KD5003), lockfile (KD5010)
KD6xxx: .kdm markup, XSS, A11y, DAG (KD6007), liveness (KD6008)
KD7xxx: lints & architectural Watch-Out guards
KD8xxx: MIRI UB checks (KD8001/KD8002), fusion verifier (KD8101/KD8102)
Run 'kuda explain-error KDxxxx' for bad/good examples and exact remediation.

<!-- topic: recipes | Minimal copy-paste Kuda v0.14.0 recipes for common tasks. -->
1. Hello binary (with explicit stdout capability):
   pkg main
   func main() -> i32 uses /io/stdout:wo { println("hello"); return 0 }

2. Single-file KudaScript:
   #!/usr/bin/env -S kuda run
   uses /io/stdout:wo
   func main() -> i32 { log.info("running"); println("ok"); return 0 }

3. Arena + file read:
   func load(mut a: &mut Arena, path: str) -> !usize uses /fs:ro {
       let data = fs.read_file(a, path)?
       return data.len
   }

4. Wire packet:
   @wire(size = 8, align = 4)
   struct Hdr { magic: u32le, version: u16le, flags: u16le }

5. Cross-compile ELF, Mach-O, PE:
   kuda build --platform=linux/amd64,darwin/arm64,windows/amd64 -o dist/app .

6. Format project and verify in CI:
   kuda fmt
   kuda fmt --check ./...

<!-- topic: std.scene | Compose layers and references for shared rendering and physics inputs. -->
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

Order layers weakest to strongest. An authored field wins even when false or zero.
Use scene.Validate(layers[..]) to check every path. Compare two resolved values
with scene.SameGeometry(&a, &b) and scene.Changes(&a, &b) before rebuilding a mesh,
render data, physical properties or placement. See also std.selena.

Edit.weights is a slice of scene.Weight.{ name: "face:smile", value: 0.5f32 }.
ResolveWeight(layers[..], path, name) returns a channel with status, authored,
value and origin. Zero is an explicit override. ResolveWeights(layers[..], path,
names[..], out[..]) resolves all requested channels and ordinary fields together.
Combine WeightChanges(&a, &b) per channel with Changes for the ordinary fields.
A deformation can reuse the same rest mesh.

<!-- topic: std.selena | Compile shaders, generate solids and encode GPU commands. -->
import std.selena
Check a shader with kuda check paint.sel. Run kuda build -o paint paint.sel
to create a directory with WGSL, Metal, a JSON binding plan and any uniform
defaults. Use kuda selena --wgsl paint.sel to inspect a stage on stdout.
Add --compute for a compute stage alongside a material, or --material Name
to select a material. Run kuda help selena for the full command.

CompileShader(source, material, &mut result) -> bool needs no I/O.
Declare result as selena.ShaderOutput. Pass "" for the default material.
Read result.renderWGSL[0..result.renderBytes] or the matching computeWGSL,
renderMetal, computeMetal, plan and defaults prefixes. On error, read line
and message[0..messageBytes]. The same workspace can be used again.

Check a pass graph with kuda check scene.sel. Kuda reads alias.sel beside
the graph for each shader alias. Use kuda selena --plan scene.sel to print
the schedule or kuda build -o frame scene.sel to write the stage bundles.
Use kuda selena --check --shader alias=file.sel#Material scene.sel to
override a shader. A renderer submits the passes to the GPU.

GraphSources(source, shaders[..], &mut out) -> usize discovers the aliases.
Use an array of selena.GraphShader and a selena.GraphOutput. Fill in source
for each alias. CompileGraph(source, shaders[..count], &mut out) -> bool
checks the bindings, schedules the passes and enforces memory and command
budgets. Neither call needs I/O. The plan is out.plan[..out.planBytes].
out.order lists declaration indices in execution order. out.needs[i] is
the bit mask of direct predecessors for declaration i. On error a nonzero
failedShader points to shaders[failedShader - 1]. See examples/selena/graph.

DispatchCompute(&result, inputs, output, items, repeats) -> !void uses /gpu:rw.
Compile a standalone compute kernel with runtime-sized storage arrays.
Pass its read-only buffers in binding order and its last read_write buffer
as output. Guard the last partial workgroup. Repeats share device storage.
On darwin/arm64 this uses Metal. Other targets return ComputeUnsupported.
ComputeMessage(code) describes a dispatch error. See examples/selena/transport.

GlbSize(&mesh) and EncodeGlb(&mesh, bytes) return zero on invalid input.
GlbMesh takes positions, normals, indices, metersPerUnit and linear PBR
factors. Include texcoords for embedded base color, metallic-roughness
and normal PNG images. FilmOptions.data writes linear material data.
UVSplit.Split duplicates vertices at seams. TexelGutter selects nearby
covered texels for padding across texture filtering footprints.

Use TurnBezier and TurnPlan for a lathed profile, or LoftPlan for matching rings.
TurnMesh and LoftMesh take integer micrometres and fill caller-provided buffers
of f64 positions in millimetres and u32 triangle indices. Check status before use.
SolidProperties(xyz, indices) gives volume in mm³, surface area in mm², centroid
in mm and inertia for unit density. Multiply volume by 1e-9 and density in kg/m³
for kilograms. See std.scene for composing dimensions and material overrides.

Use BeginSculpt to edit indexed triangles. PatchWeights and EvaluatePatch
sample a regular bicubic limit surface. OffsetPatch differentiates its
displaced normal. BuildBVH and RefitBVH prepare accelerated ray queries.
FieldFractal returns a value and gradient with a sampling footprint.
VolumeStep composites a medium from front to back. EncodeExr writes named
float image channels. Use PngSize and EncodePng for display images. FilmOptions
sets exposure in stops, channel order, bit depth and tone mapping.
Sample2D and GGXReflection pair a scrambled Sobol sample and a matching
reflection PDF. RayOrigin offsets a new ray using triangle error bounds.
The Kuda repository includes runnable examples under
examples/selena with checks against matching shader results.

AdvanceSimulation carries the remainder of a fixed time step between frames.
Dispatch, Draw, DispatchIndirect and DrawIndirect encode 20-byte commands.
Pass the returned byte offset to the next command. Zero means the write failed.
