package frontend

import (
	"fmt"
	"sort"
	"strings"
)

// DiagDoc is a machine-readable specification record for one Kuda diagnostic code (`KDxxxx`).
type DiagDoc struct {
	Code        string `json:"code"`
	Category    string `json:"category"`
	Severity    string `json:"severity"` // "error" | "warning"
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	BadExample  string `json:"bad_example"`
	GoodExample string `json:"good_example"`
	Remediation string `json:"remediation"`
}

// LookupDiag looks up a diagnostic code case-insensitively (trimming whitespace).
func LookupDiag(code string) (DiagDoc, bool) {
	norm := strings.ToUpper(strings.TrimSpace(code))
	doc, ok := diagCatalogByCode[norm]
	return doc, ok
}

// AllDiagDocs returns every documented Kuda diagnostic sorted deterministically by Code.
func AllDiagDocs() []DiagDoc {
	out := make([]DiagDoc, len(diagCatalog))
	copy(out, diagCatalog)
	return out
}

// FormatDiagMarkdown renders a concise Markdown documentation card for d (used by LSP hover,
// MCP `kuda_explain_error`, and CLI help output).
func FormatDiagMarkdown(d DiagDoc) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "## %s — %s\n\n", d.Code, d.Title)
	fmt.Fprintf(&sb, "- **Category:** %s\n", d.Category)
	fmt.Fprintf(&sb, "- **Severity:** %s\n\n", d.Severity)
	fmt.Fprintf(&sb, "%s\n\n", d.Summary)
	if strings.TrimSpace(d.BadExample) != "" {
		sb.WriteString("### Bad\n\n```kuda\n")
		sb.WriteString(strings.TrimRight(d.BadExample, "\n"))
		sb.WriteString("\n```\n\n")
	}
	if strings.TrimSpace(d.GoodExample) != "" {
		sb.WriteString("### Good\n\n```kuda\n")
		sb.WriteString(strings.TrimRight(d.GoodExample, "\n"))
		sb.WriteString("\n```\n\n")
	}
	fmt.Fprintf(&sb, "**Remediation:** %s\n", d.Remediation)
	return sb.String()
}

var diagCatalogByCode = func() map[string]DiagDoc {
	sort.Slice(diagCatalog, func(i, j int) bool {
		return diagCatalog[i].Code < diagCatalog[j].Code
	})
	m := make(map[string]DiagDoc, len(diagCatalog))
	for _, d := range diagCatalog {
		m[d.Code] = d
	}
	return m
}()

var diagCatalog = []DiagDoc{
	{
		Code:        "KD1000",
		Category:    "syntax",
		Severity:    "error",
		Title:       "Grammar initialization failure",
		Summary:     "The embedded Kuda parser grammar (`grammar/kuda.bin`) could not be loaded or instantiated by the frontend parser.",
		BadExample:  "pkg broken\n// triggered only when parser grammar blob is corrupt",
		GoodExample: "pkg app\npub fn main() -> i32 { return 0; }\n",
		Remediation: "Rebuild the toolchain from a clean checkout and verify `grammar/kuda.bin` passes `go test ./grammar`.",
	},
	{
		Code:        "KD1001",
		Category:    "syntax",
		Severity:    "error",
		Title:       "Syntax error",
		Summary:     "The concrete syntax tree contains an `ERROR` node indicating unexpected tokens, malformed expressions, or invalid declaration syntax.",
		BadExample:  "pkg app\npub fn main( -> i32 { return 0; }\n",
		GoodExample: "pkg app\npub fn main() -> i32 { return 0; }\n",
		Remediation: "Fix the unexpected token at the reported line and column; run `kuda fmt` after correcting delimiters.",
	},
	{
		Code:        "KD1002",
		Category:    "syntax",
		Severity:    "error",
		Title:       "Missing token",
		Summary:     "The parser recovered by inserting a missing delimiter, semicolon, parenthesis, brace, or required keyword.",
		BadExample:  "pkg app\npub fn main() -> i32 {\n    let x: i32 = 1\n    return x;\n}\n",
		GoodExample: "pkg app\npub fn main() -> i32 {\n    let x: i32 = 1;\n    return x;\n}\n",
		Remediation: "Insert the missing token named in the diagnostic message (for example `;`, `)`, `}`, or `:`).",
	},
	{
		Code:        "KD1003",
		Category:    "syntax",
		Severity:    "error",
		Title:       "Invalid physical unit literal",
		Summary:     "A duration, byte-size, or currency unit literal could not be parsed or overflowed its 64-bit scaled representation.",
		BadExample:  "pkg app\nconst TIMEOUT: Duration = 10lightyears;\n",
		GoodExample: "pkg app\nconst TIMEOUT: Duration = 10ms;\nconst SLAB: Bytes = 64KiB;\nconst FEE: Money = $2.50;\n",
		Remediation: "Use a supported unit suffix (`ns`, `us`, `ms`, `s`, `m`, `h`, `B`, `KB`, `KiB`, `MB`, `MiB`, `GB`, `GiB`) or dollar amount (`$2.50`).",
	},
	{
		Code:        "KD2001",
		Category:    "type",
		Severity:    "error",
		Title:       "Duplicate declaration or unknown type",
		Summary:     "In `frontend`, a struct or enum name was declared more than once in the same module. In the incremental `check` engine, a referenced struct or field type could not be resolved.",
		BadExample:  "pkg app\nstruct Header { magic: u32 }\nstruct Header { version: u32 }\n",
		GoodExample: "pkg app\nstruct Header { magic: u32, version: u32 }\n",
		Remediation: "Rename duplicate type declarations or declare/import the missing struct or enum type before referencing it.",
	},
	{
		Code:        "KD2002",
		Category:    "type",
		Severity:    "error",
		Title:       "Invalid enum repr or undefined symbol",
		Summary:     "In `frontend`, an enum declared a non-integer `@repr` discriminant type. In the incremental `check` engine, an identifier or function name is undefined in the current scope.",
		BadExample:  "pkg app\n@repr(str)\nenum Mode { Fast, Safe }\n",
		GoodExample: "pkg app\n@repr(u8)\nenum Mode { Fast, Safe }\n",
		Remediation: "Use an integer enum repr (`u8`, `u16`, `u32`, `u64`, `i8`, `i16`, `i32`, `i64`), or declare/import the missing variable or function.",
	},
	{
		Code:        "KD2003",
		Category:    "type",
		Severity:    "error",
		Title:       "Invalid enum discriminant or missing member",
		Summary:     "In `frontend`, an enum variant discriminant is not a constant integer expression. In the incremental `check` engine, the referenced struct field or enum variant does not exist.",
		BadExample:  "pkg app\nenum Status { Ok = \"yes\" }\n",
		GoodExample: "pkg app\nenum Status { Ok = 0, Err = 1 }\n",
		Remediation: "Specify a constant integer discriminant on enum variants, and verify field or variant names match the type declaration.",
	},
	{
		Code:        "KD2004",
		Category:    "type",
		Severity:    "error",
		Title:       "Duplicate struct field or type mismatch",
		Summary:     "In `frontend`, a struct declares the same field name twice. In the incremental `check` engine, an initializer, argument, operator operand, condition, or return expression has an incompatible type.",
		BadExample:  "pkg app\nstruct Point { x: i32, x: i32 }\n",
		GoodExample: "pkg app\nstruct Point { x: i32, y: i32 }\n",
		Remediation: "Keep struct field names unique and ensure expressions match their declared parameter, field, condition, or return types.",
	},
	{
		Code:        "KD2005",
		Category:    "type",
		Severity:    "error",
		Title:       "Unknown type or unimported package",
		Summary:     "In `frontend`, a referenced primitive or user-defined type name does not exist in scope. In the incremental `check` engine, a scoped call references a package that has not been imported.",
		BadExample:  "pkg app\npub fn f(x: NoSuchType) -> i32 { return 0; }\n",
		GoodExample: "pkg app\npub fn f(x: i32) -> i32 { return x; }\n",
		Remediation: "Fix the type spelling, declare the type in the module, or add the missing `import` declaration.",
	},
	{
		Code:        "KD2006",
		Category:    "type",
		Severity:    "error",
		Title:       "Wrong argument count",
		Summary:     "A function or builtin call in the incremental checker received fewer or more arguments than its signature accepts.",
		BadExample:  "pkg app\nfn add(a: i32, b: i32) -> i32 { return a + b; }\npub fn main() -> i32 { return add(1); }\n",
		GoodExample: "pkg app\nfn add(a: i32, b: i32) -> i32 { return a + b; }\npub fn main() -> i32 { return add(1, 2); }\n",
		Remediation: "Pass the exact number of arguments required by the callee signature.",
	},
	{
		Code:        "KD2010",
		Category:    "attribute",
		Severity:    "error",
		Title:       "Unknown @target backend",
		Summary:     "An `@target(...)` attribute specified a target name outside Kuda's supported backend set.",
		BadExample:  "pkg app\n@target(sparc)\npub fn run() -> i32 { return 0; }\n",
		GoodExample: "pkg app\n@target(c23)\npub fn run() -> i32 { return 0; }\n",
		Remediation: "Use one or more supported `@target` names: `c23`, `gopkg`, `wasm32`, `js`, or `all`.",
	},
	{
		Code:        "KD2015",
		Category:    "type",
		Severity:    "error",
		Title:       "Type mismatch",
		Summary:     "An expression's inferred or declared type does not match the expected type in an assignment, call argument, return value, field initializer, or match arm.",
		BadExample:  "pkg app\npub fn main() -> i32 {\n    let x: i32 = true;\n    return x;\n}\n",
		GoodExample: "pkg app\npub fn main() -> i32 {\n    let x: i32 = 1;\n    return x;\n}\n",
		Remediation: "Change the expression type, fix the annotation, or perform an explicit cast (`as T`) when a conversion is intended.",
	},
	{
		Code:        "KD2020",
		Category:    "type",
		Severity:    "error",
		Title:       "Non-boolean condition",
		Summary:     "An `if` or `while` condition expression evaluated to a non-`bool` type. Kuda does not perform implicit integer-to-boolean truthiness conversion.",
		BadExample:  "pkg app\npub fn main() -> i32 {\n    let n: i32 = 1;\n    if n { return 1; }\n    return 0;\n}\n",
		GoodExample: "pkg app\npub fn main() -> i32 {\n    let n: i32 = 1;\n    if n != 0 { return 1; }\n    return 0;\n}\n",
		Remediation: "Write an explicit boolean comparison such as `n != 0` or `flag == true`.",
	},
	{
		Code:        "KD2030",
		Category:    "type",
		Severity:    "error",
		Title:       "Unknown struct field",
		Summary:     "A field access, struct literal initializer, or `@offsetof` intrinsic named a field that does not exist on the target struct.",
		BadExample:  "pkg app\nstruct Pair { a: i32, b: i32 }\npub fn get(p: Pair) -> i32 { return p.c; }\n",
		GoodExample: "pkg app\nstruct Pair { a: i32, b: i32 }\npub fn get(p: Pair) -> i32 { return p.a; }\n",
		Remediation: "Correct the field name to match the struct definition, or add the field to the struct.",
	},
	{
		Code:        "KD2040",
		Category:    "type",
		Severity:    "error",
		Title:       "Function call arity mismatch",
		Summary:     "A call to a regular or generic function supplied a different number of arguments than the function declares.",
		BadExample:  "pkg app\nfn inc(x: i32) -> i32 { return x + 1; }\npub fn main() -> i32 { return inc(1, 2); }\n",
		GoodExample: "pkg app\nfn inc(x: i32) -> i32 { return x + 1; }\npub fn main() -> i32 { return inc(1); }\n",
		Remediation: "Match the number of call arguments to the function's parameter list.",
	},
	{
		Code:        "KD2101",
		Category:    "units",
		Severity:    "error",
		Title:       "Incompatible physical unit operation",
		Summary:     "Physical units (`Duration`, `Bytes`, `Money`) cannot be mixed implicitly with each other or with raw integers, and arena capacities require `Bytes` or integer sizes. Only `+`, `-`, and comparisons are valid directly on matching units.",
		BadExample:  "pkg app\npub fn bad(d: Duration, b: Bytes) -> Duration { return d + b; }\n",
		GoodExample: "pkg app\npub fn ok(a: Duration, b: Duration) -> Duration { return a + b; }\n",
		Remediation: "Keep unit operands homogeneous, use unit literals (`10ms`, `64KiB`, `$2.50`), or unwrap explicitly via `.as_u64()` / `.as_i64()`.",
	},
	{
		Code:        "KD2201",
		Category:    "layout",
		Severity:    "error",
		Title:       "Struct layout or @wire size mismatch",
		Summary:     "A struct's byte layout could not be computed or its packed `@wire(size = N)` field sizes do not sum exactly to `N` bytes (implicit padding is forbidden on `@wire`).",
		BadExample:  "pkg app\n@wire(size = 16, align = 4)\nstruct BadHdr { magic: u32le, version: u32le }\n",
		GoodExample: "pkg app\n@wire(size = 8, align = 4)\nstruct GoodHdr { magic: u32le, version: u32le }\n",
		Remediation: "Adjust `@wire(size = N)` to match the exact field byte sum or insert explicit padding fields (e.g. `_pad: [N]u8`).",
	},
	{
		Code:        "KD2202",
		Category:    "layout",
		Severity:    "error",
		Title:       "Invalid @wire attribute parameter",
		Summary:     "An `@wire(size = ..., align = ...)` attribute argument is not a valid non-negative integer literal.",
		BadExample:  "pkg app\n@wire(size = big, align = 4)\nstruct Hdr { magic: u32le }\n",
		GoodExample: "pkg app\n@wire(size = 4, align = 4)\nstruct Hdr { magic: u32le }\n",
		Remediation: "Pass positive decimal integer literals to `@wire(size = N, align = A)`.",
	},
	{
		Code:        "KD2203",
		Category:    "layout",
		Severity:    "error",
		Title:       "Enum layout computation error",
		Summary:     "The compiler could not compute the unboxed tag/payload size and alignment of an enum (often due to an invalid repr or unresolved payload type).",
		BadExample:  "pkg app\n@repr(u8)\nenum Bad { Wrap(MissingType) }\n",
		GoodExample: "pkg app\n@repr(u8)\nenum Good { Empty, Value(u32) }\n",
		Remediation: "Ensure every enum payload type is defined, sized, and non-recursive (use `Idx<T>` or `*T` to break cycles).",
	},
	{
		Code:        "KD2301",
		Category:    "match",
		Severity:    "error",
		Title:       "Non-exhaustive match expression",
		Summary:     "A `match` expression on an enum does not cover every declared variant and lacks a wildcard `_ => ...` fallback arm.",
		BadExample:  "pkg app\nenum State { Idle, Run }\npub fn code(s: State) -> i32 {\n    return match s {\n        State::Idle => 0,\n    };\n}\n",
		GoodExample: "pkg app\nenum State { Idle, Run }\npub fn code(s: State) -> i32 {\n    return match s {\n        State::Idle => 0,\n        State::Run => 1,\n    };\n}\n",
		Remediation: "Add match arms for every missing variant or add a `_ => ...` fallback arm.",
	},
	{
		Code:        "KD2302",
		Category:    "match",
		Severity:    "error",
		Title:       "Invalid or mismatched enum variant pattern",
		Summary:     "A qualified enum value or `match` arm references an unknown variant name or a different enum than the scrutinee.",
		BadExample:  "pkg app\nenum Color { Red, Blue }\npub fn is_red(c: Color) -> bool {\n    return match c {\n        Color::Green => true,\n        _ => false,\n    };\n}\n",
		GoodExample: "pkg app\nenum Color { Red, Blue }\npub fn is_red(c: Color) -> bool {\n    return match c {\n        Color::Red => true,\n        Color::Blue => false,\n    };\n}\n",
		Remediation: "Use a variant belonging to the scrutinee's enum type and check spelling.",
	},
	{
		Code:        "KD2501",
		Category:    "generics",
		Severity:    "error",
		Title:       "Generic type argument arity mismatch",
		Summary:     "A generic struct, enum, type alias, or function was instantiated with the wrong number of type arguments.",
		BadExample:  "pkg app\nstruct Pair<A, B> { first: A, second: B }\ntype Bad = Pair<i64>;\n",
		GoodExample: "pkg app\nstruct Pair<A, B> { first: A, second: B }\ntype Good = Pair<i64, bool>;\n",
		Remediation: "Provide one concrete type argument for each declared type parameter `<T, U, ...>`.",
	},
	{
		Code:        "KD2502",
		Category:    "generics",
		Severity:    "error",
		Title:       "Conflicting generic type inference",
		Summary:     "Unifying a generic function's type parameter against multiple arguments produced incompatible concrete types (for example `i64` and `f64`).",
		BadExample:  "pkg app\nfn pick<T>(a: T, b: T) -> T { return a; }\npub fn main() -> i64 { return pick(1i64, 2.0f64); }\n",
		GoodExample: "pkg app\nfn pick<T>(a: T, b: T) -> T { return a; }\npub fn main() -> i64 { return pick(1i64, 2i64); }\n",
		Remediation: "Ensure all arguments mapped to the same type parameter share the same concrete type or cast explicitly.",
	},
	{
		Code:        "KD2503",
		Category:    "generics",
		Severity:    "error",
		Title:       "Uninferred generic type parameter",
		Summary:     "The compiler could not infer one or more type parameters on a generic function call or generic struct literal from arguments or binding context.",
		BadExample:  "pkg app\nstruct Box<T> { val: T }\npub fn main() -> i64 {\n    let b = Box.{ val: 1 };\n    return b.val;\n}\n",
		GoodExample: "pkg app\nstruct Box<T> { val: T }\npub fn main() -> i64 {\n    let b: Box<i64> = Box.{ val: 1i64 };\n    return b.val;\n}\n",
		Remediation: "Add an explicit concrete type annotation on the binding, e.g. `let b: Box<i64> = Box.{ val: 1i64 };`.",
	},
	{
		Code:        "KD2504",
		Category:    "generics",
		Severity:    "error",
		Title:       "Recursive generic cycle or instantiation limit",
		Summary:     "Monomorphizing a generic struct, enum, or function created an infinite value recursion or exceeded the compiler's instantiation depth limit.",
		BadExample:  "pkg app\nstruct Node<T> { val: T, next: Node<T> }\n",
		GoodExample: "pkg app\nstruct Node<T> { val: T, next: Idx<Node<T>> }\n",
		Remediation: "Break recursive generic value cycles using 4-byte arena handles (`Idx<T>`) or raw pointers (`*T`), and ensure recursive generic functions terminate on concrete types.",
	},
	{
		Code:        "KD2601",
		Category:    "contracts",
		Severity:    "error",
		Title:       "Invalid @requires or @ensures contract",
		Summary:     "A function precondition (`@requires`) or postcondition (`@ensures`) could not be parsed, referenced an unknown identifier, used `result` outside a non-void `@ensures`, or did not evaluate to `bool`.",
		BadExample:  "pkg app\n@requires(result > 0)\npub fn abs_i64(x: i64) -> i64 { return x; }\n",
		GoodExample: "pkg app\n@requires(d != 0)\n@ensures(\"result * d <= n || d < 0\")\npub fn safe_div(n: i64, d: i64) -> i64 { return n / d; }\n",
		Remediation: "Write a valid boolean expression over parameters (and `result` in non-void `@ensures`), quoting compound expressions such as `@requires(\"a > 0 && b != 0\")`.",
	},
	{
		Code:        "KD2602",
		Category:    "autodiff",
		Severity:    "error",
		Title:       "Invalid @grad function signature or effect",
		Summary:     "A function annotated with `@grad` declared Plan 9 capabilities (`uses`) or returned a non-floating-point type. Built-in reverse-mode autodiff requires pure scalar `f64` or `f32` loss functions.",
		BadExample:  "pkg app\n@grad\npub fn bad(x: i64) -> i64 { return x * x; }\n",
		GoodExample: "pkg app\n@grad\npub fn sq(x: f64) -> f64 { return x * x; }\n",
		Remediation: "Keep `@grad` functions pure (no `uses` rows) and return `f64` or `f32`.",
	},
	{
		Code:        "KD2701",
		Category:    "fsm",
		Severity:    "error",
		Title:       "Invalid @fsm or @transition specification",
		Summary:     "An `@fsm` or `@transition` annotation on an `enum` referenced an unknown variant, used malformed edge syntax, omitted or duplicated `initial`, or declared `@transition` without `@fsm`.",
		BadExample:  "pkg app\n@fsm(initial = Missing)\n@transition(\"Idle -> Done\")\npub enum S : u8 { Idle = 0, Done = 1 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\npub enum S : u8 { Idle = 0, Done = 1 }\n",
		Remediation: "Declare `@fsm(initial = <State>, terminal = \"...\")` and quote every edge as `\"From -> To\"` or `\"From -> To1 | To2\"` using declared enum variants.",
	},
	{
		Code:        "KD2702",
		Category:    "fsm",
		Severity:    "error",
		Title:       "Unreachable @fsm state",
		Summary:     "Static BFS reachability from the `@fsm` `initial` state found an enum variant with no incoming transition path (dead state).",
		BadExample:  "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\npub enum S : u8 { Idle = 0, Orphan = 1, Done = 2 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Active\", \"Active -> Done\")\npub enum S : u8 { Idle = 0, Active = 1, Done = 2 }\n",
		Remediation: "Add a `@transition` path from `initial` reaching the variant, or remove the unreachable variant.",
	},
	{
		Code:        "KD2703",
		Category:    "fsm",
		Severity:    "error",
		Title:       "Non-terminal dead-end @fsm state",
		Summary:     "An `@fsm` enum variant not listed in `terminal = \"...\"` has zero outgoing transitions, forming a silent sink/dead-end state.",
		BadExample:  "pkg app\n@fsm(initial = Idle)\n@transition(\"Idle -> Stuck\")\npub enum S : u8 { Idle = 0, Stuck = 1 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\npub enum S : u8 { Idle = 0, Done = 1 }\n",
		Remediation: "Add an outgoing `@transition` edge from the state, or mark it as terminal in `@fsm(terminal = \"...\")`.",
	},
	{
		Code:        "KD3001",
		Category:    "memory",
		Severity:    "error",
		Title:       "Stored second-class view in struct or enum (Rule 1)",
		Summary:     "Kuda enforces lifetime-free memory safety by forbidding borrowed views (`&T`, `&mut T`, and `[]T` slices where disallowed) inside structs or enum payloads.",
		BadExample:  "pkg app\nstruct Holder { ref_val: &u32 }\n",
		GoodExample: "pkg app\nstruct Holder { slot: Idx<u32> }\n",
		Remediation: "Store owned values, 4-byte typed arena indices (`Idx<T>`), or copy scalars in aggregates; pass `&T`/`&mut T` strictly as function parameters.",
	},
	{
		Code:        "KD3002",
		Category:    "memory",
		Severity:    "error",
		Title:       "Arena-scoped view escape (Rule 1)",
		Summary:     "A view allocated inside a lexical `arena` block cannot be returned from its function, assigned to an outer binding, or written into an outer buffer.",
		BadExample:  "pkg app\npub fn leak() -> []u8 {\n    arena a: 4KiB {\n        let buf: []u8 = a.alloc(16);\n        return buf;\n    }\n}\n",
		GoodExample: "pkg app\npub fn ok(out: &mut Arena) -> []u8 {\n    let buf: []u8 = out.alloc(16);\n    return buf;\n}\n",
		Remediation: "Copy plain values out before the `arena` block ends, or allocate return views into a caller-supplied `&mut Arena`.",
	},
	{
		Code:        "KD3003",
		Category:    "memory",
		Severity:    "error",
		Title:       "Unconsumed linear handle (Rule 2)",
		Summary:     "A linear Plan 9 handle (such as `Fid`, `Arena`, or `chan<T>`) reached scope exit or was overwritten without being closed/consumed via `plan9::clunk`.",
		BadExample:  "pkg app\npub fn open_leak() uses /fs:ro {\n    let fd: Fid = plan9::open(\"/fs/a\", 0);\n}\n",
		GoodExample: "pkg app\npub fn open_clean() uses /fs:ro {\n    let fd: Fid = plan9::open(\"/fs/a\", 0);\n    plan9::clunk(fd);\n}\n",
		Remediation: "Consume the handle explicitly with `plan9::clunk(fd)` or register `defer plan9::clunk(fd);` immediately after opening.",
	},
	{
		Code:        "KD3004",
		Category:    "memory",
		Severity:    "error",
		Title:       "Use after move of linear handle (Rule 2)",
		Summary:     "A linear handle (`Fid`, `Arena`, or `chan<T>`) was used after it had already been moved or clunked.",
		BadExample:  "pkg app\npub fn double_clunk() uses /fs:ro {\n    let fd: Fid = plan9::open(\"/fs/a\", 0);\n    plan9::clunk(fd);\n    plan9::clunk(fd);\n}\n",
		GoodExample: "pkg app\npub fn single_clunk() uses /fs:ro {\n    let fd: Fid = plan9::open(\"/fs/a\", 0);\n    plan9::clunk(fd);\n}\n",
		Remediation: "Move or close each linear handle exactly once; remove the duplicate use after consumption.",
	},
	{
		Code:        "KD3005",
		Category:    "memory",
		Severity:    "error",
		Title:       "Aliased mutable borrow (Rule 3)",
		Summary:     "Two overlapping `&mut` / `[]mut` arguments were passed in the same call expression, violating Kuda's aliasing-freedom guarantee.",
		BadExample:  "pkg app\nfn swap_bufs(a: []mut u8, b: []mut u8) {}\npub fn bad(buf: []mut u8) { swap_bufs(buf, buf); }\n",
		GoodExample: "pkg app\nfn swap_bufs(a: []mut u8, b: []mut u8) {}\npub fn ok(a: []mut u8, b: []mut u8) { swap_bufs(a, b); }\n",
		Remediation: "Pass disjoint mutable slices or fields, or split a single slice via `slice.split_mut(mid)` before calling.",
	},
	{
		Code:        "KD3006",
		Category:    "budget",
		Severity:    "error",
		Title:       "Static @budget resource limit exceeded",
		Summary:     "A function annotated with `@budget(arena = ..., threads = ..., disk_write = ...)` exceeded its declared peak lexical arena capacity or concurrent `par` thread count, or specified an invalid budget argument.",
		BadExample:  "pkg app\n@budget(arena = 16KiB, threads = 2)\npub fn over() -> void {\n    arena a(32KiB) {}\n}\n",
		GoodExample: "pkg app\n@budget(arena = 64KiB, threads = 4, disk_write = 1MiB)\npub fn within() -> void {\n    arena a(32KiB) {}\n}\n",
		Remediation: "Shrink nested arena capacities, reduce concurrent `par` branches, or raise the declared `@budget(...)` limit.",
	},
	{
		Code:        "KD3007",
		Category:    "concurrency",
		Severity:    "error",
		Title:       "Data race across par branches",
		Summary:     "Two branches of a `par` block perform a conflicting write-write, read-write, or mixed atomic/non-atomic access on the same captured outer variable without channel or atomic synchronization.",
		BadExample:  "pkg app\npub fn race() -> i64 {\n    let mut x: i64 = 0;\n    par {\n        { x = 1; }\n        { x = 2; }\n    }\n    return x;\n}\n",
		GoodExample: "pkg app\npub fn safe() -> i64 {\n    let mut x: i64 = 0;\n    par {\n        { atomic::add_i64(&mut x, 1); }\n        { atomic::add_i64(&mut x, 1); }\n    }\n    return x;\n}\n",
		Remediation: "Write to disjoint branch-local variables, communicate via bounded `chan<T>`, or synchronize shared counters with `atomic::*`.",
	},
	{
		Code:        "KD4200",
		Category:    "capability",
		Severity:    "error",
		Title:       "Invalid Plan 9 capability mode",
		Summary:     "A `cap` entry or `uses /path:mode` clause declared a mode outside the Plan 9 permission lattice.",
		BadExample:  "pkg app\npub fn read_cfg() uses /fs:admin {}\n",
		GoodExample: "pkg app\npub fn read_cfg() uses /fs:ro {}\n",
		Remediation: "Use a valid capability mode from the lattice: `none`, `stat`, `ro`, `wo`, `rw`, or `ctl`.",
	},
	{
		Code:        "KD4201",
		Category:    "capability",
		Severity:    "error",
		Title:       "Missing Plan 9 capability in uses row",
		Summary:     "A function performs a Plan 9 namespace operation or calls a callee requiring `/path:mode`, without declaring a subsuming `uses` row on its own signature.",
		BadExample:  "pkg app\npub fn touch_net() {\n    plan9::open(\"/net/tcp\", 0);\n}\n",
		GoodExample: "pkg app\npub fn touch_net() uses /net:ro {\n    let fd: Fid = plan9::open(\"/net/tcp\", 0);\n    plan9::clunk(fd);\n}\n",
		Remediation: "Add the minimal required `uses /path:mode` row to the enclosing function signature, or remove the capability-bearing call.",
	},
	{
		Code:        "KD4202",
		Category:    "capability",
		Severity:    "error",
		Title:       "Capability exceeds kuda.toml manifest allowlist",
		Summary:     "A function in a `kuda.toml` project declares a Plan 9 capability row that is not subsumed by the project's `[capabilities]` allowlist.",
		BadExample:  "pkg app\npub fn write_disk() uses /fs:rw {}\n",
		GoodExample: "pkg app\npub fn read_clock() uses /clock:ro {}\n",
		Remediation: "Grant the minimal required `/path:mode` under `[capabilities]` in `kuda.toml`, or downgrade the function's `uses` row.",
	},
	{
		Code:        "KD5001",
		Category:    "package",
		Severity:    "error",
		Title:       "Circular package import cycle",
		Summary:     "Two or more local packages or source modules form a directed import cycle, preventing deterministic topological compilation.",
		BadExample:  "pkg a\nimport b\npub fn fa() -> i32 { return b::fb(); }\n",
		GoodExample: "pkg a\nimport std::core\npub fn fa(x: i64) -> i64 { return core::clamp_i64(x, 0, 10); }\n",
		Remediation: "Extract shared types or functions into a third lower-level package imported by both modules.",
	},
	{
		Code:        "KD5002",
		Category:    "package",
		Severity:    "error",
		Title:       "Unknown stdlib module",
		Summary:     "An `import std::...` declaration named a module that is not in Kuda's embedded `.kd` standard library.",
		BadExample:  "pkg app\nimport std::quantum\n",
		GoodExample: "pkg app\nimport std::core\npub fn main() -> i64 { return core::clamp_i64(5, 0, 10); }\n",
		Remediation: "Import one of the built-in stdlib modules: `core`, `decimal`, `plan9`, `scene3d`, `sci`, `web`, or `wire`.",
	},
	{
		Code:        "KD5003",
		Category:    "package",
		Severity:    "error",
		Title:       "Imported package path not found",
		Summary:     "A local import path or dependency declared in a source file or `kuda.toml` does not exist on disk.",
		BadExample:  "pkg app\nimport missing_pkg\n",
		GoodExample: "pkg app\nimport std::wire\npub fn ok() -> i32 { return 0; }\n",
		Remediation: "Check the package path spelling, add the dependency under `[dependencies]` in `kuda.toml`, or create the missing directory.",
	},
	{
		Code:        "KD6000",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Kuda Markup (.kdm) syntax error or duplicate component",
		Summary:     "The `.kdm` parser encountered unexpected markup, directive, or expression syntax, or a file declared two components with the same name.",
		BadExample:  "package app;\npub component Hero() {\n  <main><h1>Hi\n}\n",
		GoodExample: "package app;\npub component Hero() {\n  <main><h1>Hi</h1></main>\n}\n",
		Remediation: "Close every open tag, match directive braces cleanly, and give each component a unique name within the `.kdm` file.",
	},
	{
		Code:        "KD6001",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Raw HTML inline event attribute forbidden",
		Summary:     "A `.kdm` element used a raw HTML `on*` string attribute (such as `onclick=\"...\"` or `onerror=\"...\"`), which bypasses compile-time safety and enables XSS.",
		BadExample:  "package app;\npub component Bad() {\n  <button onclick=\"alert(1)\">Go</button>\n}\n",
		GoodExample: "package app;\n@island component Good(initial: i64) uses /dom/good:rw {\n  signal count: i64 = initial;\n  fn bump() { count = count + 1; }\n  <button @click={bump}>{count}</button>\n}\n",
		Remediation: "Replace raw `on*=\"...\"` attributes with typed `@click={handler}`, `@input={handler}`, or `@submit={handler}` bindings inside an `@island` component.",
	},
	{
		Code:        "KD6002",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Dangerous raw HTML tag forbidden in .kdm",
		Summary:     "A `.kdm` component rendered a high-risk raw HTML element (`<script>`, `<object>`, `<embed>`, `<applet>`, `<base>`, `<iframe srcdoc=...>`, or `<meta http-equiv=\"refresh\">`).",
		BadExample:  "package app;\npub component Bad() {\n  <script>alert(1)</script>\n}\n",
		GoodExample: "package app;\npub component Good() {\n  <section><p>Safe static markup</p></section>\n}\n",
		Remediation: "Remove raw executable/embedding tags; express interactivity via capability-gated `@island` components compiled to freestanding WASM32.",
	},
	{
		Code:        "KD6003",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Unsafe URL scheme in .kdm attribute",
		Summary:     "A URL-bearing attribute (`href`, `src`, `action`, `formaction`, etc.) used a dangerous or obfuscated scheme such as `javascript:`, `vbscript:`, `data:text/html`, or whitespace/entity-smuggled variants.",
		BadExample:  "package app;\npub component Bad() {\n  <a href=\"javascript:alert(1)\">Click</a>\n}\n",
		GoodExample: "package app;\npub component Good() {\n  <Link href=\"/docs\" prefetch=\"hover\">Docs</Link>\n}\n",
		Remediation: "Use safe relative paths, `https://`, `http://`, or `mailto:` URLs; dynamic URLs are also fail-closed validated by `SafeURL` during SSR.",
	},
	{
		Code:        "KD6004",
		Category:    "kdm",
		Severity:    "warning",
		Title:       "Accessibility or @for key requirement in .kdm",
		Summary:     "A `.kdm` element omitted required accessibility metadata (`<img alt=\"...\">`, labeled `<button>`), or an `@for` loop omitted `key={...}` (an error inside interactive `@island` components and a warning in static components).",
		BadExample:  "package app;\npub component Bad() {\n  <img src=\"/hero.png\" />\n}\n",
		GoodExample: "package app;\npub component Good() {\n  <img src=\"/hero.png\" alt=\"Hero preview\" />\n}\n",
		Remediation: "Provide `alt` text on every `<img>`, text or `aria-label` on every `<button>`, and a stable `key={item.id}` on every `@for` loop.",
	},
	{
		Code:        "KD6005",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Unsafe or malformed CSS in .kdm <style>",
		Summary:     "A `.kdm` `<style>` block or inline `style` attribute contained forbidden directives or obfuscated payloads (`javascript:`, `expression(`, `@import`, `behavior:`, `</style>` breakouts, or unbalanced braces).",
		BadExample:  "package app;\npub component Bad() {\n  <style>.x { background: url(javascript:alert(1)); }</style>\n  <div class=\"x\">Hi</div>\n}\n",
		GoodExample: "package app;\npub component Good() {\n  <style>.x { color: #111827; padding: 12px; }</style>\n  <div class=\"x\">Hi</div>\n}\n",
		Remediation: "Keep component CSS strictly scoped inside `<style>` with balanced braces and safe property values free of `@import`, `expression(`, `behavior:`, or script URLs.",
	},
	{
		Code:        "KD6006",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Missing Plan 9 capability or invalid @island binding",
		Summary:     "An interactive `@island` component, typed `@event={handler}` binding, or inline handler accessed `/dom`, `/nav`, or `plan9::open(...)` without declaring a subsuming `uses` row (or used reactive state outside an `@island`).",
		BadExample:  "package app;\n@island component Bad(initial: i64) {\n  signal count: i64 = initial;\n  <p>{count}</p>\n}\n",
		GoodExample: "package app;\n@island component Good(initial: i64) uses /dom/good:rw {\n  signal count: i64 = initial;\n  <p>{count}</p>\n}\n",
		Remediation: "Declare `@island` on stateful/event-handling components and add the minimal required `uses /dom/<name>:rw` (or `/nav:ctl` / path) capability row.",
	},
	{
		Code:        "KD6007",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Cyclic reactive derived dependency graph",
		Summary:     "Two or more `derived` expressions inside a `.kdm` `@island` component reference each other in a cycle, preventing deterministic acyclic topological evaluation.",
		BadExample:  "package app;\n@island component Cyclic() uses /dom/cyclic:rw {\n  derived a: i64 = b + 1;\n  derived b: i64 = a + 1;\n  <p>{a}</p>\n}\n",
		GoodExample: "package app;\n@island component Acyclic() uses /dom/acyclic:rw {\n  signal base: i64 = 1;\n  derived doubled: i64 = base * 2;\n  derived total: i64 = doubled + 1;\n  <p>{total}</p>\n}\n",
		Remediation: "Break the cycle so every `derived` value depends strictly on `signal` inputs or earlier acyclic `derived` bindings.",
	},
	{
		Code:        "KD6008",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Component formal verification failure",
		Summary:     "An `@island` component failed `.kdm` formal verification: a safety `@invariant` or `@ensures(old(...))` postcondition was violated, a temporal `@eventually` liveness property hit a Tarjan-SCC lasso/stutter cycle, or `@fair`/`old(...)` was placed invalidly.",
		BadExample:  "package app;\n@island component BadCounter() uses /dom/bad:rw {\n  signal count: i64 = 0;\n  @invariant(count >= 0 && count <= 2)\n  @ensures(count == old(count) + 1)\n  fn inc() { count = count + 2; }\n  <button type=\"button\" @click={inc}>{count}</button>\n}\n",
		GoodExample: "package app;\n@island component SafeCounter() uses /dom/safe:rw {\n  signal count: i64 = 0;\n  @invariant(count >= 0 && count <= 2)\n  @eventually(count >= 0)\n  @requires(count < 2)\n  @ensures(count == old(count) + 1)\n  fn inc() { count = count + 1; }\n  <button type=\"button\" @click={inc}>{count}</button>\n}\n",
		Remediation: "Inspect the reported counterexample trace or fairness lasso, add the missing state guard or transition, and keep `@fair(handler)` referencing declared handlers and `old(...)` strictly inside `@ensures(...)`.",
	},
	{
		Code:        "KD9000",
		Category:    "backend",
		Severity:    "error",
		Title:       "C23 / ftlc backend diagnostic",
		Summary:     "Fallback diagnostic code assigned when `ftlc` reports a backend compile, optimization, or linking diagnostic without a more specific Kuda error code.",
		BadExample:  "pkg app\nextern \"c\" fn nonexistent_sym() -> i32;\npub fn main() -> i32 { return nonexistent_sym(); }\n",
		GoodExample: "pkg app\npub fn main() -> i32 { return 0; }\n",
		Remediation: "Inspect the attached `ftlc` message, notes, and `#line`-mapped source location to resolve the backend error.",
	},
}
