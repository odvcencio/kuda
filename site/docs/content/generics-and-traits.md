# Generics, Const Generics, and Traits

[[toc]]

Kuda compiles generic functions, structs, receiver methods, and traits using static monomorphization. Every instantiated specialization generates concrete unboxed machine code with zero heap boxing and zero runtime vtable overhead.

## Parametric Functions and Structs

Declare type parameters inside angle brackets `<T>` on functions, structs, enums, and type aliases. The checker infers type arguments at call sites and rejects arity mismatches (`KD2501`), conflicting inferences (`KD2502`), uninferred parameters (`KD2503`), and recursive instantiation cycles (`KD2504`).

```kuda
pkg generics_demo

struct Pair<A, B> {
    first: A,
    second: B,
}

func MakePair<A, B>(a: A, b: B) -> Pair<A, B> {
    return Pair.{ first: a, second: b }
}

func Swap<A, B>(p: Pair<A, B>) -> Pair<B, A> {
    return Pair.{ first: p.second, second: p.first }
}
```

Unbound generic templates are never lowered into final machine code. Only concrete specializations reachable from exports or `main` appear in the binary, keeping unused generics at zero bytes.

### Parameters that appear in no field

A type parameter can be there only to tell two types apart. The compiler calls
such a parameter phantom. Use it for a coordinate space, a colour encoding or a
state. It changes neither the size nor the layout of the struct.

```kuda
pkg spaces_demo

struct World {}
struct View {}

struct Pos<S> {
    x: i64,
    y: i64,
}

func Gap<S>(a: Pos<S>, b: Pos<S>) -> i64 {
    return (a.x - b.x) * (a.x - b.x) + (a.y - b.y) * (a.y - b.y)
}

func InWorld(a: Pos<World>, b: Pos<World>) -> i64 {
    return Gap(a, b)
}
```

`Gap` accepts two positions in any one space. A call with a `Pos<World>` and a
`Pos<View>` is a compile error: `KD2004` in the full compiler and `KD2015` in
the self-hosted one. The [`std.space`](stdlib.md#stdspace-stdlibspacekd)
module of the self-hosted compiler defines 3D positions, transforms and colours
in this way.

## Const Generics `<T, N>`

Const generics parameterize structs and functions by compile-time integer values, unlocking fixed-capacity stack collections with zero dynamic allocation.

```kuda
pkg const_demo

struct Buffer<T, N: usize> {
    items: [N]T,
    len: usize,
}

func ZeroBuffer() -> Buffer<u32, 16> {
    var b: Buffer<u32, 16>
    b.len = 0u32 as usize
    return b
}
```

### Canonical Monomorphization

Constant expressions evaluate to canonical integers before specialization lookup. In Kuda v0.11.0, `ArrayVec<u32, 16>`, `ArrayVec<u32, 0x10>`, and `ArrayVec<u32, {8 + 8}>` all resolve to the exact same canonical `ir.Specialization`, emitting one shared layout and one copy of each method.

### Arithmetic Array Dimensions

Type definitions can compute fixed array dimensions directly from const parameters:

```kuda
pkg bitset_shape

struct BitWords<N: usize> {
    words: [1 + (N - 1) / 64]u64,
}
```

On 32-bit targets (`wasm32`), Kuda statically verifies that computed generic layouts cannot overflow addressable bounds (`KD2907`).

### `@requires` Const Bounds

Constrain const generic parameters with `@requires(...)` so invalid capacities fail at compile time with `KD2906` instead of producing awkward zero-length arrays or division errors:

```kuda
pkg const_bounds

@requires(N >= 1)
struct BoundedFrame<T, const N: usize> {
    data: [N]T,
}
```

## Generic Receiver Methods

Methods attach directly to generic and const-generic types using Go-style receivers (`&T`, `&mut T`, or `T`):

```kuda
pkg generic_methods

struct Stack<T, N: usize> {
    data: [N]T,
    len: usize,
}

func (s: &Stack<u32, 8>) Len() -> usize {
    return s.len
}

func (s: &mut Stack<u32, 8>) Clear() {
    s.len = 0
}
```

When a struct or enum defines a shared-receiver method `Items(&self) -> []T` with no extra arguments, Kuda also supports direct iteration via `for item in collection` and `for index, item in collection`.

## Traits and Static Dispatch

Traits specify compile-time behavioral contracts without runtime interfaces or fat pointers. Implement them explicitly with `impl Trait for Type`.

```kuda
pkg traits_demo

trait Measurable {
    func Bytes(self: &Self) -> usize
}

struct Header {
    magic: u32,
    size: u32,
}

impl Measurable for Header {
    func Bytes(self: &Header) -> usize {
        return self.size as usize
    }
}

func TotalBytes<T: Measurable>(items: []T) -> usize {
    var sum: usize = 0
    for item in items {
        sum = sum + item.Bytes()
    }
    return sum
}
```

### Impl blocks, defaults and functions of a type

An `impl` block without a trait declares the methods of a type together. A
function without `self` belongs to the type. A method with a body in a trait is
the default for each `impl` that does not give it.

```kuda
pkg blocks_demo

trait Shape {
    func Area(self: &Self) -> i64
    func Unit() -> Self
    func Twice(self: &Self) -> i64 {
        return self.Area() * 2
    }
}

struct Rect {
    w: i64,
    h: i64,
}

impl Rect {
    func Square(side: i64) -> Self {
        return Self.{ w: side, h: side }
    }
}

impl Shape for Rect {
    func Area(self: &Rect) -> i64 {
        return self.w * self.h
    }
    func Unit() -> Rect {
        return Rect.Square(1)
    }
}

func UnitArea<T: Shape>(like: &T) -> i64 {
    return T.Unit().Twice()
}
```

The bounds `T: Eq` and `T: Ord` need no `impl`. They allow `==` and `<` on
values of `T`, and a type without the operator stops the build with `KD2802`.

### Trait Diagnostics and Coherence

| Code | Meaning |
| --- | --- |
| `KD2501` | Generic type argument arity mismatch |
| `KD2502` | Conflicting generic type inference |
| `KD2503` | Uninferred generic type parameter |
| `KD2504` | Recursive generic cycle or instantiation limit |
| `KD2906` | Const generic `@requires(...)` bound violated |
| `KD2907` | 32-bit generic layout overflow |
| `KD2801` | Missing required trait method |
| `KD2802` | Unsatisfied trait bound at generic call site |
| `KD2803` | Name that a type has twice, or ambiguous `impl` witness |
| `KD2804` | Overlapping or invalid `@specialize` impl |

Use `@specialize` only when refining a generic `impl` for a narrower concrete type without creating overlapping ambiguity.

## `@derive(...)` Expansions

Standard boilerplate derives expand directly at check time and can be inspected with `kuda explain --line <N>`:

```kuda
pkg derive_demo

@derive(Eq, Clone)
struct Point {
    x: i32,
    y: i32,
}
```

Because derives lower to regular Typed MIR, generated equality and clone helpers participate in bounds checking, optimization, and receipt generation identically to hand-written functions.

## Zero-Alloc Fixed Collections in `std.collections`

Kuda v0.11.0 ships both concrete stage-B helpers (`BitSet256`, `Ring64`) and const-generic zero-allocation containers inside `std.collections`.

| Collection | Parameters | Backing Storage | Key Methods |
| --- | --- | --- | --- |
| `ArrayVec<T, N>` | element type, capacity | Inline `[N]T` + `len` | `push`, `pop`, `get`, `as_slice`, `clear` |
| `Ring<T, N>` | element type, capacity | Inline circular `[N]T` | FIFO push/pop across wraparound |
| `BitSet<N>` | bit capacity | `[1 + (N - 1) / 64]u64` | set, clear, test, popcount |
| `SmallVec<T, N>` | element type, inline cap | Inline `[N]T` first | stack-first storage before fallback |

### Using `ArrayVec<T, N>`

`ArrayVec` gives growable-length semantics entirely on the stack, returning `bool` on overflow and optionals `?T` on access:

```kuda
pkg arrayvec_demo

import std.collections

@budget(stack = 32KiB, alloc = 0)
func CollectFour() -> u32 {
    var v: collections.ArrayVec<u32, 4>
    let _a = v.push(10u32)
    let _b = v.push(20u32)
    let _c = v.push(30u32)
    let s = v.as_slice()
    return s[0] + s[1] + (v.get(2) ?? 0u32)
}
```

### Using `Ring<T, N>`

`Ring<T, N>` handles fixed-size queues cleanly across arbitrary wraparound cycles without heap allocation or shifting elements. Combine it with `ArrayVec` and `BitSet` inside `@realtime` and freestanding `wasm32` modules where `malloc` does not exist.

:::tip
Inspect specialized generic instantiations in build receipts: Kuda records `specialization` on each emitted `FuncReceipt` inside `.kdreceipt.json` (receipt version 2), making monomorphization bloat immediately visible in CI.
:::
