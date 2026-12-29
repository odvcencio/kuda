# How a library function reports failure

This is the rule for every public function in `stdlib/` and `x/`.

Return an optional, `?T`, when there is one way to have no answer and that is
normal: `Find` found nothing, or a formatter got a buffer that is too short.
Return a typed error, `T ! E`, when the caller can act on the cause: the text is
cut or wrong, the number is out of range, the peer closed the connection. Also
use a typed error for a function that is called in a chain with others that have
one, so that `?` passes every cause on. Keep `!T` for a number that comes from
the operating system, and put `Errno` in the set when a function can fail both
ways. A `bool` answers a question, or says that a write did not fit. A reader or
writer that remembers its first failure gets one typed call for the end, such as
`ByteReader.Check`.

Name the enum after the topic with `Err` at the end (`NumberErr`, `JsonErr`) and
declare it in the same file, above the first function that fails with it. Name each
variant for the cause, never `Ok`. Use the shared words where they fit: `End` or
`Truncated` for missing input, `Short` for an output buffer, `Syntax(offset)`,
`Range` and `Missing`. The order of the variants can change, so do not store or
send a code.

~~~kuda
enum PortErr { Empty, BadDigit(usize), Range }

func Port(s: []u8) -> u16 ! PortErr {
    if s.len == 0 { fail PortErr.Empty }
    var n: u32 = 0
    for i, c in s {
        if c < 48 || c > 57 { fail PortErr.BadDigit(i) }
        n = n * 10 + (c - 48) as u32
        if n > 65535 { fail PortErr.Range }
    }
    return n as u16
}
~~~

To replace a form, add the new one, mark the old one
`@deprecated("use Port")` and keep it for one release.

## What both compilers accept

The shipped compiler builds these modules, and the tests in `stdlib` and `x`
build them with the older Go compiler too. The Go compiler refuses some forms of
typed errors, so inside a module:

- write the data of a variant as `V(usize)`, not `V { at: usize }`,
- use `match` or `?` on a typed result, not `??`, `.err` or `.val`,
- do not write `?T ! E`: use a variant such as `Missing`,
- do not return a slice from inside a `match` on a typed result.

`std.collections` has more programs for its generic structs, traits and const
parameters. For a change in this module:

- `u64` and `usize` are one type in the shipped compiler. Two `impl` blocks for
  them must have the same methods.
- Write a float of 2^63 or more as a product, and convert a float of that size to
  `u64` in two steps, as `StringBufAppendF64` does. The shipped compiler gets the
  literal and the conversion wrong.
- `Contains(items, want)` and `Max(items)` show the bounds `T: Eq` and `T: Ord`,
  which the compiler answers without an `impl`. Use them instead of one function
  for each element type.
- Add a call of each new public function to `scripts/test_kudac_collections.kd`.
  Its expected text is the output of the Go compiler.

`TableEach` and `sort.SortWith` take a function as an argument. Only the
shipped compiler builds a call of them.

Put a `test` block for each variant in the module, and one program per module in
`scripts/test_kudac_stdlib.kd`.
