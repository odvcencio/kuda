# Concurrency

[[toc]]

`par` runs several blocks at the same time and waits for all of them. This program adds up two halves of a list in two tasks:

```kuda
pkg main

func sum(xs: []i64) -> i64 {
    var total: i64 = 0
    for x in xs {
        total += x
    }
    return total
}

func main() uses /io/stdout:wo {
    let xs: [6]i64 = [1, 2, 3, 4, 5, 6]
    var left: i64 = 0
    var right: i64 = 0
    par {
        { left = sum(xs[0..3]) }
        { right = sum(xs[3..6]) }
    }
    println("{} + {} = {}", left, right, left + right)
}
```

```text
6 + 15 = 21
```

Each inner block is a branch. No branch outlives the `par` block, so the branches can use the variables of the function. There are no tasks in the background.

## The compiler refuses a data race

Two branches must not write the same variable, and one must not read what another writes:

```kuda no_check
func count() -> i64 {
    var total: i64 = 0
    par {
        { total += 1 }
        { total += 2 } // KD3007: data race
    }
    return total
}
```

There are three ways out:

- Give each branch its own variable, and join the results after the block.
- Send the results through a channel.
- Use an atomic operation in every branch.

A branch cannot use `?` or `return`, and it cannot call a function that a variable or a parameter holds (`KD2415`). Handle the error inside the branch, or store it in a variable for after the block.

:::warning
The check compares names. It does not see that two slices with different names point into one array: after `let a = xs[..]` and `let b = xs[..]`, one branch can write `a[0]` and the other `b[0]`. When two branches get slices, cut them so that they cannot overlap, as `xs[0..3]` and `xs[3..6]` above.
:::

## Channels

A channel carries values from one task to another. `chan<i64>(4)` has room for four numbers.

```kuda
pkg main

func main() uses /io/stdout:wo {
    let numbers = chan<i64>(4)
    var total: i64 = 0
    par {
        {
            for i in 1..=5 {
                numbers <- i
            }
            numbers <- 0
        }
        {
            while true {
                let n = <-numbers
                if n == 0 {
                    break
                }
                total += n
            }
        }
    }
    println("total {total}")
}
```

```text
total 15
```

- `numbers <- i` sends. It waits while the channel is full.
- `<-numbers` receives. It waits while the channel is empty.
- A channel has room for 1 to 256 values. The values are numbers or `bool`.
- A channel has no end signal. Agree on a value that means "no more", such as the 0 above.

:::warning
If every task waits for another one, the program ends with status 35 and prints no message. `kuda verify` does not look for this. Draw the order of your sends and receives when a program ends that way.
:::

## Wait for a time

`alt` with a `timeout` waits for a fixed time and lets other tasks run:

```kuda
pkg main

func main() uses /io/stdout:wo {
    println("start")
    alt {
        timeout(20ms) => {
            println("20 ms later")
        }
    }
}
```

```text
start
20 ms later
```

The language also has arms for channels, such as `v := <-replies => { ... }`. They do not build yet and stop with `KD2415`.

## Atomic operations

Tasks can share a counter with atomic operations:

```kuda
pkg main

func main() uses /io/stdout:wo {
    var hits: i64 = 0
    par {
        {
            for i in 0..1000 {
                let _ = atomic.add_i64(&mut hits, 1)
            }
        }
        {
            for i in 0..1000 {
                let _ = atomic.add_i64(&mut hits, 1)
            }
        }
    }
    println("{}", atomic.load_i64(&hits))
}
```

```text
2000
```

| Function | What it does | Returns |
| --- | --- | --- |
| `atomic.load_i64(&x)` | Reads | The value |
| `atomic.store_i64(&mut x, v)` | Writes | Nothing |
| `atomic.add_i64(&mut x, n)`, `atomic.sub_i64(&mut x, n)` | Adds, subtracts | The value before |
| `atomic.xchg_i64(&mut x, v)` | Replaces | The value before |
| `atomic.cas_i64(&mut x, old, new)` | Writes `new` if the value is `old` | `true` if it wrote |

## Stop a task early

A cancel token tells a task that it is time to stop. The task must ask:

```kuda
pkg main

func main() uses /io/stdout:wo, /clock:ro {
    let stop = cancel.token()
    var rounds: i64 = 0
    par {
        {
            while !cancel.is_cancelled(stop) {
                rounds += 1
                clock.sleep_ms(1)
            }
        }
        {
            clock.sleep_ms(20)
            cancel.trigger(stop)
        }
    }
    println("stopped, did some work: {}", rounds > 0)
}
```

```text
stopped, did some work: true
```

## How tasks run

A program with `par`, channels or the network has a small scheduler inside. It spreads the tasks over four threads and moves on to another task when one waits for a channel, a time or the network. A task that only computes keeps its thread until it is done.

| Limit | Value |
| --- | --- |
| Tasks at the same time, `main` included | 128, or 4,096 in a build with `--io=uring` |
| Threads | 4, or the number in `@budget(threads = N)` on `main` |
| Room in a channel | 1 to 256 values |

`--io=uring` makes a program for Linux on amd64 that hands its network and disk work to the kernel in batches. It helps a server with one task for each of many connections:

```sh
kuda build --io=uring -o server server.kd
```

Programs for Windows, for macOS and for Linux on arm64 have `par`, `chan` and `alt` too.

## Limit what a function may use

```kuda
pkg main

@budget(disk_write = 4B)
func save() -> !usize uses /fs:rw {
    return fs.write_file("out.bin", b"12345678")
}

func main() uses /fs:rw, /io/stdout:wo {
    let r = save()
    println("error {}", r.err)
}
```

```text
error 28
```

| Budget | What it limits | When it is checked |
| --- | --- | --- |
| `stack` | The stack of the function and all it calls | When you build: `KD8003` |
| `arena` | The arenas that are open at the same time | When you build: `KD3006` |
| `threads` | The branches that run at the same time | When you build: `KD3006` |
| `disk_write` | The bytes written to files | When the program runs: error 28, "no space left on device" |

`disk.set_write_budget(1MiB)` sets a limit for the whole program while it runs.
