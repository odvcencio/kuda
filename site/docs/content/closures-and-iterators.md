# Closures and iterators

[[toc]]

A closure is a small function that you write where you need it. This program sorts numbers from large to small with one:

```kuda
pkg main

import std.sort

func main() uses /io/stdout:wo {
    var xs: [4]i64 = [3, 12, 40, 7]
    sort.SortWith(xs[..], |a: &i64, b: &i64| *a > *b)
    for x in xs {
        println("{x}")
    }
}
```

```text
40
12
7
3
```

This chapter is about walking over data: with loops, which build everywhere, and with chains such as `xs.iter().map(...).sum()`, which build in one form of the compiler only. It also shows how to pass a function to a function, how to keep functions in a table, and how to return two values.

## Loops

A loop over a slice is the usual way. This one adds a bias to each number, keeps the results above 3 and adds them up:

```kuda
pkg main

func total(xs: []i64, bias: i64) -> i64 {
    var sum: i64 = 0
    for x in xs {
        let shifted = x + bias
        if shifted > 3 {
            sum += shifted
        }
    }
    return sum
}

func main() uses /io/stdout:wo {
    let xs: [4]i64 = [1, 2, 3, 4]
    println("total {}", total(xs[..], 1))
}
```

```text
total 9
```

### Number the items, or walk over two slices

`for i, x in xs` gives you the position too. For two slices, count up to the shorter length:

```kuda
pkg main

func dot(a: []i64, b: []i64) -> i64 {
    let n = if a.len < b.len { a.len } else { b.len }
    var sum: i64 = 0
    for i in 0..n {
        sum += a[i] * b[i]
    }
    return sum
}

func main() uses /io/stdout:wo {
    let names: [3]str = ["one", "two", "three"]
    for i, name in names {
        println("{i} {name}")
    }
    let a: [4]i64 = [1, 2, 3, 4]
    let b: [2]i64 = [10, 20]
    println("dot {}", dot(a[..], b[..]))
}
```

```text
0 one
1 two
2 three
dot 50
```

### Stop early

Return from the loop as soon as you know the answer:

```kuda
pkg main

func first_above(xs: []i32, limit: i32) -> ?i32 {
    for x in xs {
        if x > limit {
            return some(x)
        }
    }
    return none
}

func main() uses /io/stdout:wo {
    let xs: [4]i32 = [2, 5, 8, 3]
    println("{} {}", first_above(xs[..], 4) ?? -1, first_above(xs[..], 9) ?? -1)
}
```

```text
5 -1
```

## Iterator chains

The same total as a chain. `|x| x + bias` is a closure: a small function that can use the names around it.

```kuda no_check
// Builds with --target=native for a single file only. See below.
pkg main

@prove_fused
func total(xs: []i32, bias: i32) -> i32 {
    return xs.iter().map(|x| x + bias).filter(|x| x > 3).sum()
}

func main() -> i32 {
    let xs: [4]i32 = [1, 2, 3, 4]
    return total(xs[..], 1)
}
```

The program ends with the exit status 9, the total. The compiler turns a chain into one loop. It makes no list between the steps and allocates nothing. `@prove_fused` makes that a promise: if the function has no such loop, the build fails with `KD3401`.

:::note
Chains build with the single-file form of the compiler only:

`kuda build --target=native --platform=linux/amd64 total.kd total`

All other builds, and `kuda run` and `kuda check` of a program, refuse `iter()` with `KD2415`. Use a loop there.
:::

### The steps of a chain

A chain starts with `xs.iter()` on an array or a slice.

| Step | What it does |
| --- | --- |
| `.map(\|x\| ...)` | Changes each item |
| `.filter(\|x\| ...)` | Keeps the items for which the closure is true |
| `.enumerate()` | Pairs each item with its number, from 0 |
| `.zip(other)` | Pairs the items of two lists, up to the shorter one |

It ends with one of these:

| End | Result |
| --- | --- |
| `.sum()` | The sum |
| `.fold(start, \|acc, x\| ...)` | One value, built up from `start` |
| `.reduce(\|a, b\| ...)` | One value, or nothing for an empty list |
| `.any(\|x\| ...)`, `.all(\|x\| ...)` | A `bool`. They stop as soon as they know |
| `.find(\|x\| ...)` | The first item that fits, or nothing |

`reduce` and `find` may have no result, so add a value for that case with `.unwrap_or(-1)`. The operator `??` does not build in this form of the compiler.

The steps run in the order that you write them. After a `filter`, `enumerate` numbers only the items that are left:

```kuda no_check
// Builds with --target=native for a single file only. The result is 16.
pkg main

func numbered() -> i64 {
    let xs: [5]i32 = [1, 2, 3, 4, 5]
    return xs.iter().filter(|x| (x % 2i32) == 0i32).enumerate().fold(0i64, |acc, p| {
        let (i, value) = p;
        acc + (i as i64) * 10i64 + (value as i64)
    })
}

func main() -> i32 {
    return numbered() as i32
}
```

The items 2 and 4 get the numbers 0 and 1, so the result is `(0 * 10 + 2) + (1 * 10 + 4)`.

## Tuples

A tuple returns two values without a struct:

```kuda
pkg main

func split(a: i64, b: i64) -> (i64, i64) {
    return (a / b, a % b)
}

func main() uses /io/stdout:wo {
    let (quotient, rest) = split(17, 5)
    println("{quotient} rest {rest}")
}
```

```text
3 rest 2
```

`let (quotient, rest) = ...` is the way to read the parts: there is no `t.0`. When a reader must know what each value means, return a small struct with named fields. [Tuples](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#tuples) in the manual says where a tuple can stand.

## Closures as arguments

A parameter of the type `&func(i64) -> bool` takes a function, or a closure that uses the names around it. Write the type of each parameter of the closure:

```kuda
pkg main

import std.sort

func count(xs: []i64, keep: &func(i64) -> bool) -> usize {
    var n: usize = 0
    for x in xs {
        if keep(x) {
            n += 1
        }
    }
    return n
}

func main() uses /io/stdout:wo {
    let limit = 10
    var xs: [4]i64 = [3, 12, 40, 7]
    println("{} above {limit}", count(xs[..], |x: i64| x > limit))
    sort.SortWith(xs[..], |a: &i64, b: &i64| *a < *b)
    for x in xs {
        println("{x}")
    }
}
```

```text
2 above 10
3
7
12
40
```

A closure copies the names that it uses, so it cannot change them: `n += 1` in a closure is the error `KD3005`.

### Keep functions in a table

A function that you store in a struct or return has the type `func(i64) -> bool`, without `&`. If the function touches something, the type says so, as a signature does:

```kuda
pkg main

type Handler = func([]u8) -> i32 uses /io/stdout:wo

struct Route {
    path: str,
    run: Handler,
}

func hello(request: []u8) -> i32 uses /io/stdout:wo {
    println("hello")
    return 200
}

func missing(request: []u8) -> i32 uses /io/stdout:wo {
    println("not here")
    return 404
}

func main() uses /io/stdout:wo {
    let routes: [2]Route = [Route.{ path: "/", run: hello }, Route.{ path: "*", run: missing }]
    for route in routes {
        let status = route.run(b"GET /")
        println("{route.path} {status}")
    }
}
```

```text
hello
/ 200
not here
* 404
```

- A function that needs more than its type allows is refused with `KD4201`.
- A closure of this type cannot use local names (`KD3302`, `KD2015`), because it can live longer than they do.
- A call of a value that is not set stops the program with status 70.

[The compiler's manual](https://github.com/odvcencio/kuda/blob/main/kudac/standalone/README.md#function-values-and-closures) has all rules.

## Closures as event handlers

The target `browser` takes closures too. There they become JavaScript functions, and you assign them to an event of the page. [Web servers and pages](/docs/web-and-kdm) has an example.

## Count what a loop does

Build with `--instrument=counts`, and the program prints at its end how often each loop and call ran. Here `total.kd` is the program from "Loops":

```sh
kuda build --instrument=counts -o counted total.kd
./counted
```

```text
total 9
kuda-count main.main:call#0 line=14 count=1
kuda-count main.total:call#0 line=3 count=1
kuda-count main.total:loop_entry#0 line=5 count=1
kuda-count main.total:source_elem#0 line=5 count=4
```

`source_elem` counts the items: the loop saw each of the four once. A function marked `@realtime` cannot be counted (`KD3402`).
