# Compile a Selena pass graph

A graph connects compute, render and post-processing passes. Kuda checks the
shaders and their bindings together, schedules the work and assigns transient
textures to physical slots. Start in the Kuda checkout with a fresh output
directory.

```sh
kuda check examples/selena/graph/scene.sel
kuda selena --plan examples/selena/graph/scene.sel
kuda build -o enamel examples/selena/graph/scene.sel
```

The [example](../examples/selena/graph/scene.sel) places eight copies of an
indexed mesh. It uses [one shader file](../examples/selena/graph/enamel.sel)
for both the placement kernel and the material. A [second file](../examples/selena/graph/resolve.sel)
filters highlights and tone maps the result.

```selena
@budget(maxSide = 1024, vram = 13MiB, commands = 2048)
graph Enamel(size: uvec2) {
    uniform view: enamel
    buffer span: upload(u32, 2)
    buffer poses: storage(vec4, 8)
    buffer draws: storage(u32, 5)
    resource hdr: texture2d(rgba16float, size)
    resource depth: textureDepth2d(size)

    pass finish = post resolve(view, selScene: hdr) -> color(swapchain)
    pass shade = render enamel(view) indirect(poses, draws, 1)
        -> color(hdr), depth(depth) clear(0.014, 0.024, 0.036, 1)
    pass arrange = compute enamel.place(frame: view, ranges: span,
        instances: poses, args: draws) dispatch(1, 1, 1)
}
```

## Follow the data

1. `arrange` dispatches one workgroup of eight threads. The application
   supplies two unsigned 32-bit words in `span`, the first index and the
   index count. The kernel writes eight poses and one five-word indexed
   draw command. Change `orbit.x` in the view uniform to turn the ring.
2. `shade` reads the poses and draw command. It uses the application's
   vertex and index buffers, transforms and viewport. It clears the depth
   and HDR targets and shades the mesh with a clear coat.
3. `finish` samples `hdr` through the post shader's `selScene` binding and
   writes the display color to `swapchain`.

The resolver is declared first. Kuda places it last because its input comes
from `shade`. The plan lists passes in execution order. Each `index`, entry
in `needs` and `pipeline` owner uses the zero-based **declaration** index.
For this example the order is `[2, 1, 0]`. A pipeline owner identifies the
first pass that uses the same shader alias and stage.

## Find sources and use the output

A pass that uses `render enamel(view)` reads `enamel.sel` beside the graph.
A compute pass also names the kernel, as in `compute enamel.place(...)`.
A uniform block belongs to its declared shader. A reader may use a prefix
of that block with matching names, types, counts and offsets.

Use `--shader` to supply a different source or select a material from one
file. Paths supplied this way start at the working directory. Each alias
accepts at most one override.

```sh
kuda selena --check --shader enamel=examples/selena/graph/enamel.sel#Enamel examples/selena/graph/scene.sel
```

The build writes one directory per alias. Each contains its own
`plan.json`, WGSL and Metal stage files and any uniform defaults.
The compiler writes the root `plan.json` last. Treat it as the completion
marker. The graph compiler produces the inputs to a renderer. A host still
has to allocate resources, supply mesh and frame data, and submit the
commands. `std.selena.DispatchCompute` runs standalone storage kernels only.

The version 1 root plan contains the following data.

| Field | Meaning |
| --- | --- |
| `shaders` | Relative plan paths and the stages used by the graph |
| `uniforms` | Names and shader owners of parameter blocks |
| `textures` | Format, optional fixed extent, sampling, repeat mode and physical slot for each owned target |
| `buffers` | Element type, count, bytes, mode and use as instance or indirect data |
| `passes` | Dependencies, program owners, materials, binding sources, dispatch sizes and attachments |
| `firstCommands`, `nextCommands` | Command bytes before application uploads on the first and following frames |
| `frameBytes` | First-frame storage including the KGPU header, commands, WGSL, binding records and declared buffer uploads |
| `slots` | Persistent KGPU slots needed by the plan |

A texture with no width or height follows the surface size unless marked
external. Physical slot zero is valid. External textures and the swapchain
have no physical slot. For render inputs, `binding` and `samplerBinding`
refer to the WGSL group. Metal uses `metalIndex` in the texture and sampler
tables. Compute bindings keep their declared indices.

## Set a budget

At 1024 × 1024, `rgba16float` takes 8 MiB and `depth32float` takes 4 MiB.
The three buffers add 156 bytes. The 13 MiB budget admits the graph.
Changing it to 12 MiB makes `kuda check` reject the graph. The budget covers
physical targets at the declared maximum size and declared GPU buffers.
Account separately for external textures, the swapchain, mesh uploads,
driver allocations and application memory. Each buffer is limited to 16 MiB.

Use `once` before the pass kind to retain an initialization result. The
scheduler keeps those targets live across frames. Other targets of equal
format and extent can reuse a slot **after** the last read. A read and a
clear in the same pass cannot share the slot. Use `load(hdr)` to layer
additional draws over an earlier color clear.

Optional passes share one `when(count)` gate. Only gated passes can read a
gated texture. A regular compute pass reading a conditionally written buffer
must supply a compatible upload, for example `pyramid: pyramid or noDepth`.
The plan records the alternate binding and the disabled command counts.
`tiles(n)` on a dispatch X or Y axis means round the corresponding surface
extent up to groups of `n` pixels.

## Compile from Kuda

```sh
kuda run examples/selena/graph
kuda test examples/selena/graph
```

The [Kuda program](../examples/selena/graph/main.kd) reads the three files
and prints the same plan as `kuda selena --plan`. Use `GraphSources` to
discover distinct aliases, fill their `source` fields and call
`CompileGraph`. Both functions run in memory without file or GPU access.
The aliases borrow the graph source. Keep all source text alive until
compilation returns. The result owns its plan and diagnostic bytes.

On failure, read `line` and `message[..messageBytes]`. A nonzero
`failedShader` names the source at index `failedShader - 1` in the supplied
shader slice. A graph can contain up to 64 passes. The graph source is
limited to 128 KiB, and the CLI reads the graph and its shaders into a
shared 6 MiB source buffer.
