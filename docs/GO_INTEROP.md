# Penalty-Free `CGO_ENABLED=0` Go Toolchain Interop (`--target=gopkg`)

Every production Go repository in the M31 ecosystem (`gotreesitter`, `cells`, `gosx`, `arbiter`, `eusocia`, `canopy`) mandates **`CGO_ENABLED=0`** for fast cross-compilation, single-file static binaries, `go install` reproducibility, and `go test -race` safety.

Kuda (`emit/gopkg`) turns a 35-year-old Plan 9 historical fact into an asymmetric superpower: **Go's built-in assembler (`cmd/asm`) literally IS Ken Thompson's Plan 9 assembler (`TEXT ·Fn(SB), NOSPLIT, $0-...`)**. By pairing `ftlc -O3` position-independent machine code inside `NOSPLIT` Plan 9 `.s` files with an auto-generated pure-Go MIR twin from the exact same `.kd` source, `kuda build --target=gopkg` delivers **native AVX2/NEON SIMD throughput and ~1.2 ns call latency with zero CGo**.

---

## 1. Why CGo (`import "C"`) Is Unacceptable — Measured Head-to-Head

Measured on Linux `x86_64` (`GOMAXPROCS=1`, Go 1.26 / `ftlc 0.4.23 -std=gnu23 -O3 -march=haswell`):

| Workload | Idiomatic Pure Go (`cmd/compile`) | CGo (`import "C"`) | **Kuda `--target=gopkg` (`CGO_ENABLED=0` Plan 9 `.s`)** | Advantage |
|---|---:|---:|---:|---|
| `NoopWirePing` (raw boundary call) | `0.84 ns/op` | `47.99 – 50.24 ns/op` | **`1.22 – 1.40 ns/op`** (`0 B/op`, `0 allocs`) | **`34x – 41x` faster than CGo** (`+0.5 ns` vs inline Go) |
| `VerifyCellMagic` (`152 B` `CELLBIN\x01`) | `1.59 ns/op` | `53.75 ns/op` | **`2.33 ns/op`** (`0 B/op`, `0 allocs`) | **`23.1x` faster than CGo** |
| `DecodeGSXMHeader` (`24 B` `GSXM`) | `2.40 ns/op` | `49.20 ns/op` | **`3.08 ns/op`** (`0 B/op`, `0 allocs`) | **`16.0x` faster than CGo** |
| `DotProductF32` (`16,384` `float32`s, `131 KB`) | `8,334 ns/op` (`15.7 GB/s`) | `1,333 ns/op` (`98.3 GB/s`) | **`866.8 – 887.4 ns/op` (`147.7 – 151.2 GB/s`)** | **`9.4x – 9.9x` faster than Go**, `1.5x` faster than CGo |
| `BatchAABBFrustumCullF32` (`16K` boxes, `328 KB`) | `9,167 ns/op` (`35.7 GB/s`) | `2,968 ns/op` (`110.4 GB/s`) | **`2,852 ns/op` (`114.9 GB/s` p50 / `126.5 GB/s` peak)** | **`3.21x` faster than Go**, zero CGo |

---

## 2. Generated Dual-Mode Package Architecture (`emit/gopkg`)

Given a zero-allocation Kuda SIMD & wire kernel module:

```kuda
pkg kernels::interop;

@wire(size=24, align=4)
@derive(Eq, Wire)
struct GsxmHeader {
    magic:        u32le = 0x4d58_5347,
    version:      u16le = 1,
    opcode:       u16le,
    request_id:   u32le,
    payload_size: u32le,
    status:       i32le,
    flags:        u32le,
}

@target(gopkg, bin)
@assert_fact(allocates == none)
@assert_fact(vectorized == true)
fn dot_f32(a: []f32, b: []f32, n: usize) -> f32 {
    var sum: f32 = 0.0f32;
    for i in 0..n {
        sum += a[i] * b[i];
    }
    return sum;
}
```

Running:

```sh
kuda build --target=gopkg -o internal/genpkg examples/gopkg_kernel.kd
```

emits a self-contained, zero-external-dependency Go package containing four synchronized files:

```text
internal/genpkg/
├── types.go            # Shared @wire / @repr(c) Go structs, compile-time unsafe.Offsetof proofs, zero-copy slice views
├── kernel_amd64.go     # //go:build amd64 && !race && !purego  -> //go:noescape declarations
├── kernel_amd64.s      # //go:build amd64 && !race && !purego  -> NOSPLIT Plan 9 asm embedding ftlc -O3 .text
├── kernel_generic.go   # //go:build race || !amd64 || purego   -> Auto-lowered zero-alloc pure Go from identical MIR
└── parity_test.go      # Differential 1,000+ input IEEE-754 bit-exact (.s == purego) + -race + SIGURG preemption tests
```

### 2.1 Path 1: `NOSPLIT` Plan 9 `.s` Fast Path (`!race && !purego`)
1. `emit/gopkg` lowers `ir.Module` leaf/arena kernels to hermetic C23 (`restrict` slice pointers, signed 64-bit counted loop induction variables for `ftlc` `"float lanes"` / `"integer lanes"` vectorization) and compiles via `ftlc -std=gnu23 -O3 --facts`.
2. The ELF lifter extracts `.text` via Go's standard `debug/elf` and enforces **five compile-time Go ABI safety gates** before emitting `kernel_amd64.s`:
   - **Gate 1 — Zero Heap / Zero Syscall (`ftlc --facts`)**: `allocates == null`, `syscall == null`, and `calls == []` (100% self-contained leaf `.text` with `0` external relocations).
   - **Gate 2 — `NOSPLIT` Red-Zone & `pcsp` Invariance**: `frame_bytes == 0` and `spill_slots == 0` (or bounded `<= 128 B` red-zone verified against Go's ~792 B `NOSPLIT` stack limit); dynamic working memory is passed explicitly as a caller-owned `scratch []byte` `Arena` slice!
   - **Gate 3 — Goroutine & Unwinder Register Preservation**: Machine-code scan verifies `R14` (Go's active `*runtime.g` pointer on `amd64`; `R28` on `arm64`), `BP` (`pprof` frame pointer), `SP`, and Go callee-saved registers are never clobbered.
   - **Gate 4 — AVX-to-SSE Cleanliness (`VZEROUPPER`)**: Whenever 256-bit `YMM` AVX2 instructions are emitted, `VZEROUPPER` (`BYTE $0xc5; BYTE $0xf8; BYTE $0x77`) executes immediately before `RET` — preventing ~70-cycle AVX-SSE transition stalls on Go's `XORPS X15, X15` zeroing idioms.
   - **Gate 5 — `//go:noescape` & Preemption Tiling**: Pointer parameters carry `//go:noescape` so caller buffers remain stack-allocated (`0 B/op`, `0 allocs/op`), and large batch loops tile at bounded slice chunks so `SIGURG` async goroutine preemption and `SIGPROF` `pprof` sampling remain sub-microsecond.

### 2.2 Path 2: Pure-Go MIR Twin (`//go:build race || !amd64 || purego`)
Because Go's ThreadSanitizer (`-race`) cannot see memory loads/stores inside `.s` assembly files, `kernel_generic.go` is generated **automatically from the exact same `ir.Module`**.
- Running `CGO_ENABLED=0 go test -race ./...` compiles `kernel_generic.go`, giving **100% race-detector instrumentation** across every byte read and written inside the kernel (verified by `TestRaceDetectorInstrumentsKernelReads`).
- Cross-compiling to **any** Go target works in `< 50 ms` with zero C compiler installed.

#### Scalar math

The Go package preserves the bits of a Kuda floating-point constant.
Go constants cannot represent negative zero, infinity or a NaN payload.
For those values the generator exports a variable initialized from the
bits. Treat it as read-only. Kuda functions use the original value even
if Go code assigns to the variable. Other finite constants stay constants.

Use `math.hypot(x, y)` to compute a length without squaring large values first.
For example, `func Radius(x: f64, y: f64) -> f64 { return math.hypot(x, y) }`
exports `Radius` to Go.

The Go package target supports `math.abs`, `math.sqrt`, `math.sin`, `math.cos`,
`math.tan`, `math.min`, `math.max` and `math.hypot`. Angles are in radians.
These functions take floating-point inputs. An `f64` operand promotes the
result to `f64`. Untyped literals follow the other operand, so
`math.min(0.5, x)` returns `f32` when `x` is `f32`.

You can also call `abs`, `sqrt`, `sin`, `cos`, `min` and `max` without the
`math.` prefix. Bare `min` and `max` also accept two integers of the same
type and preserve their full precision. A function you declare takes
precedence over a prelude function of the same name.

With or without `--purego`, generated Go uses the built-in `min` and `max`
for bounds and the `math` package for the other operations.

For a local `f64` angle, `return [math.sin(angle), math.cos(angle)]` lets
the Go backend compute both values with `math.Sincos`. This also works
with a two-field `f64` struct or two consecutive local assignments.
The backend keeps separate calls when the arguments might change between
evaluations or when either function is user-defined. Paired calls retain
the signed zeros and NaN payloads of the original scalar operations.
On s390x the generated code keeps the hardware-specific scalar functions.

#### Calling Kuda library functions

Use `import std.math` and call `math.Atan2F64(y, x)`, or use
`import std.math as scalar` and call `scalar.Atan2F64(y, x)`. A standalone
`kuda build --target=gopkg` resolves embedded imports and includes the
Kuda functions reachable from your entry points. This also works with
`--purego`.

In Go, pass the module returned by `pkg.CompileGoPkgFile` to `gopkg.Emit`.
Use `pkg.CompilePackage` for a package with sibling files or local dependencies.

### 2.3 Zero-Copy `@wire` & `@repr(c)` Layout Proofs
`types.go` emits bidirectional unsigned underflow constants verifying at Go compile time that Go's struct layout matches Kuda's `ir.StructDef` (`Size`, `Align`, and every `Field.Offset`) to the exact byte:

```go
// Compile-time layout proof: fails `go build` if Go and Kuda ever disagree by 1 byte.
const (
	_ = uint(24 - unsafe.Sizeof(GsxmHeader{}))
	_ = uint(unsafe.Sizeof(GsxmHeader{}) - 24)
	_ = uint(12 - unsafe.Offsetof(GsxmHeader{}.PayloadSize))
	_ = uint(unsafe.Offsetof(GsxmHeader{}.PayloadSize) - 12)
)
```

---

## 3. Verified 13-Target Go Toolchain Compatibility Matrix

Every `--target=gopkg` package passes the complete `CGO_ENABLED=0` Go matrix out of the box:

| Command / Target | Active Path | Build / Run Time | Status |
|---|---|---:|---|
| `CGO_ENABLED=0 go build ./...` (`linux/amd64`) | Plan 9 `.s` (`ftlc -O3` AVX2) | `34 ms` | **PASS** |
| `CGO_ENABLED=0 go vet ./...` | Plan 9 `.s` + ABI check | `158 ms` | **PASS** |
| `CGO_ENABLED=0 go test ./...` (1,024-input bit-exact parity + `SIGURG`/`SIGPROF`) | Plan 9 `.s` vs `purego` | `480 ms` | **PASS** |
| `CGO_ENABLED=0 go test -tags purego ./...` | `purego` MIR twin | `462 ms` | **PASS** |
| `go test -race ./...` (ThreadSanitizer visibility verified) | `purego` MIR twin | `1,985 ms` | **PASS** |
| `CGO_ENABLED=0 go install ./...` | Plan 9 `.s` (`ftlc -O3` AVX2) | `246 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=wasip1 GOARCH=wasm go build` | `purego` MIR twin | `38 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=js GOARCH=wasm go build` | `purego` MIR twin | `43 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build` | `purego` / `arm64` | `45 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build` | Plan 9 `.s` (`ftlc -O3` AVX2) | `46 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=linux GOARCH=386 go build` | `purego` MIR twin | `45 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=linux GOARCH=riscv64 go build` | `purego` MIR twin | `37 ms` | **PASS** |
| `CGO_ENABLED=0 GOOS=plan9 GOARCH=amd64 go build` | Plan 9 `.s` (`ftlc -O3` AVX2) | `37 ms` | **PASS** |
