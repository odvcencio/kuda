# Generics and traits

[[toc]]

A generic function or struct works for many types. The compiler makes a separate copy for each type that you use, so there is no cost when the program runs, and an unused generic adds nothing.

```kuda
pkg main

struct Pair<A, B> {
    first: A,
    second: B,
}

func swap<A, B>(p: Pair<A, B>) -> Pair<B, A> {
    return Pair.{ first: p.second, second: p.first }
}

func largest<T>(xs: []T, start: T) -> T {
    var best = start
    for x in xs {
        if x > best {
            best = x
        }
    }
    return best
}

func main() uses /io/stdout:wo {
    let p: Pair<i64, str> = Pair.{ first: 1, second: "one" }
    let q = swap(p)
    println("{} {}", q.first, q.second)

    let xs: [3]i64 = [4, 9, 2]
    let ys: [2]f64 = [0.5, 0.25]
    println("{} {}", largest(xs[..], 0), largest(ys[..], 0.0))
}
```

```text
one 1
9 0.500000
```

The compiler works out the types from the arguments. When it cannot, give the variable its type, as `p` has here. Otherwise you see `KD2503`.

## Say what a type must do

A trait is a list of methods. `impl Area for Square` gives them to a type, and `<T: Area>` accepts only types that have them:

```kuda
pkg main

trait Area {
    func area(self: &Self) -> f64
}

struct Square {
    side: f64,
}

struct Circle {
    radius: f64,
}

impl Area for Square {
    func area(self: &Square) -> f64 {
        return self.side * self.side
    }
}

impl Area for Circle {
    func area(self: &Circle) -> f64 {
        return 3.14159 * self.radius * self.radius
    }
}

func show<T: Area>(name: str, shape: &T) uses /io/stdout:wo {
    println("{name} {}", shape.area())
}

func main() uses /io/stdout:wo {
    let square = Square.{ side: 2.0 }
    let circle = Circle.{ radius: 1.0 }
    show("square", &square)
    show("circle", &circle)
}
```

```text
square 4.000000
circle 3.141590
```

- `<T: Area + Name>` asks for two traits.
- You can implement a trait for a built-in type too, such as `impl Area for i64`.
- The method to call is fixed when you build. For a list that holds squares and circles, put them in an enum with data, such as `enum Shape { Square(Square), Circle(Circle) }`.

A type without the trait is the error `KD2802`, and an `impl` that forgets a method is `KD2801`.

Two traits need no `impl`: `T: Eq` allows `==` on values of `T`, and `T: Ord` allows `<`. A type without the operator stops the build with `KD2802`.

## Give a type functions of its own

An `impl` block without a trait holds the functions of one type together. A function with `self` is a method. A function without `self` belongs to the type, and you call it on the name: `Rect.Square(3)`. A method with a body in a trait is the default for each `impl` that does not have it:

```kuda
pkg main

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

func main() uses /io/stdout:wo {
    let r = Rect.Square(3)
    println("{} {} {}", r.Area(), r.Twice(), UnitArea(&r))
}
```

```text
9 18 2
```

Inside a block, `Self` is the type that the block is for. A name that a type has twice is the error `KD2803`.

## A number as a parameter

`const N: usize` makes a size part of the type. This stack keeps its items inside the struct, so it needs no allocation:

```kuda
pkg main

@requires(N >= 1)
struct Stack<T, const N: usize> {
    data: [N]T,
    len: usize,
}

func (s: &mut Stack<T, N>) push(value: T) -> bool {
    if s.len == N {
        return false
    }
    s.data[s.len] = value
    s.len += 1
    return true
}

func (s: &mut Stack<T, N>) pop() -> ?T {
    if s.len == 0 {
        return none
    }
    s.len -= 1
    return some(s.data[s.len])
}

func main() uses /io/stdout:wo {
    var s: Stack<i32, 2>
    println("{} {} {}", s.push(10), s.push(32), s.push(99))
    println("{} {}", s.pop() ?? 0, s.pop() ?? 0)
}
```

```text
true true false
32 10
```

- `@requires(N >= 1)` refuses a `Stack<i32, 0>` when you build (`KD2906`).
- `Stack<i32, 16>`, `Stack<i32, 0x10>` and `Stack<i32, {8 + 8}>` are the same type.
- An array in the struct can compute its length: `[1 + (N - 1) / 64]u64` holds one bit for each of `N` items.

## Types that only differ in name

A parameter does not have to appear in a field. Use it to keep two kinds of value apart, such as meters and feet, or positions in the world and on the screen:

```kuda
pkg main

struct Meters {}

struct Feet {}

struct Length<Unit> {
    value: f64,
}

func add<Unit>(a: Length<Unit>, b: Length<Unit>) -> Length<Unit> {
    return Length.{ value: a.value + b.value }
}

func main() uses /io/stdout:wo {
    let a: Length<Meters> = Length.{ value: 3.0 }
    let b: Length<Meters> = Length.{ value: 4.5 }
    println("{} m", add(a, b).value)
}
```

```text
7.500000 m
```

Give `b` the type `Length<Feet>`, and the build stops:

```text
main.kd:18:28: KD2015 at byte 360: type mismatch: expected Length<Meters>, found Length<Feet>
```

The parameter changes neither the size nor the layout of the struct. The module [`std.space`](/docs/stdlib) defines 3D positions, transforms and colors this way.

## Let the compiler write the methods

`@derive` generates code from the fields of a struct. `@derive(Json)` writes and reads JSON:

```kuda
pkg main

@derive(Json)
struct User {
    id: i64,
    name: str,
    admin: bool,
}

func main() uses /io/stdout:wo {
    let ada = User.{ id: 7, name: "Ada", admin: true }
    var out: [128]u8
    let text = ada.ToJson(out[..]) ?? b""
    println("{}", text.as_str())

    let back = UserFromJson(text)
    if back.err == 0 {
        println("id {}, name {}", back.val.id, back.val.name)
    }
}
```

```text
{"id":7,"name":"Ada","admin":true}
id 7, name Ada
```

You give the buffer, and the result is a part of it. `UserFromJson` is strict: each field must be there once and have the right type, and a name that the struct does not have is an error. Only a field of a type such as `?str` can be missing.

`Xml` and `Wire` work in the same way for XML and for packed binary data. `ToXml` takes the name of the outer tag before the buffer. `@derive(Eq, Clone)` is accepted, but it gives you no `==` for the struct: compare the fields that matter.

## Collections with a fixed size

`std.collections` has containers that keep their items inside:

| Type | What it is | Methods |
| --- | --- | --- |
| `ArrayVec<T, N>` | A list of up to `N` items | `push`, `pop`, `get`, `as_slice`, `clear` |
| `Ring<T, N>` | A queue of up to `N` items | `push`, `pop`, `peek` |
| `BitSet<N>` | One bit for each of `N` numbers | `set`, `clear`, `test`, `count`, `union`, `intersect` |
| `SmallVec<T, N>` | A list that continues in a slice of yours when `N` is not enough | `attach_spill`, `push`, `pop`, `as_slice` |

```kuda
pkg main

import std.collections

func main() uses /io/stdout:wo {
    var v: collections.ArrayVec<u32, 3>
    for i in 0..4 {
        println("push {i}: {}", v.push((i * 10) as u32))
    }
    println("{} items, last {}", v.as_slice().len, v.pop() ?? 0)
}
```

```text
push 0: true
push 1: true
push 2: true
push 3: false
3 items, last 20
```

`push` returns `false` when the container is full, so a full list is never an overflow. For any slice, `collections.Contains(items, want)` looks for an item, and `collections.Max(items)` gives the largest one or `none`. The [standard library](/docs/stdlib) chapter has the full signatures, also for maps.

## When the build stops

| Code | Meaning |
| --- | --- |
| `KD2501` | The number of type arguments is wrong |
| `KD2502` | Two arguments ask for different types |
| `KD2503` | A type cannot be worked out: write it down |
| `KD2504` | A generic uses itself without end |
| `KD2801` | An `impl` misses a method |
| `KD2802` | A type does not have the trait that is asked for |
| `KD2803` | A type has a name twice, or two `impl` blocks fit |
| `KD2906` | A number breaks the rule in `@requires` |
| `KD2907` | The struct is too large for a 32-bit target |

A function, a struct, an enum, an `impl` block or a `type` alias takes up to 16 type parameters. The manual has [the full rules](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#generic-types-and-functions).
