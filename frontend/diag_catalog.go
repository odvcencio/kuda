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

// AutoFix is a structured, machine-applicable remediation hint for one KDxxxx diagnostic.
type AutoFix struct {
	Code         string `json:"code"`
	Title        string `json:"title"`
	Hint         string `json:"hint"`
	PatchPreview string `json:"patch_preview"`
}

// SuggestFix returns a concrete AutoFix suggestion for agent-facing diagnostic codes.
func SuggestFix(code, sourceLine string) *AutoFix {
	norm := strings.ToUpper(strings.TrimSpace(code))
	doc, ok := diagCatalogByCode[norm]
	if !ok {
		return nil
	}
	trimmed := strings.TrimSpace(sourceLine)
	var patch string
	switch norm {
	case "KD2801":
		patch = "impl Trait for Type { func required(self: &Type) -> ... { ... } }"
	case "KD2802":
		patch = "impl Trait for ConcreteType { ... }"
	case "KD3101":
		patch = "func (self: &mut Type) drop() { ... }"
	case "KD3102":
		patch = "pass &value before the final consuming call"
	case "KD3103":
		patch = "follow a declared @transition(\"From -> To\") edge"
	case "KD3104":
		patch = "transition handle to a state listed in @fsm(terminal = \"...\")"
	case "KD3105":
		if trimmed != "" {
			patch = "@atomic_step // or add defer rollback before: " + trimmed
		} else {
			patch = "@atomic_step"
		}
	case "KD3106":
		patch = "remove allocation/panic from drop(); move fallible cleanup to close(self)"
	case "KD3201":
		patch = "add missing error variant arm or `_ => ...`"
	case "KD3202":
		patch = "widen caller return signature to `T ! (ErrA | ErrB)`"
	case "KD3203":
		if trimmed != "" {
			patch = "let _ = " + strings.TrimSuffix(trimmed, ";") + ";"
		} else {
			patch = "let _ = call_returning_error();"
		}
	case "KD3204":
		patch = "guard partial op explicitly (e.g. `if b == 0 { return 0; }`) or return `T ! Err`"
	case "KD3205":
		patch = "use defer or declare a fallible return type"
	case "KD3206":
		patch = "remove the duplicate or unreachable error match arm"
	case "KD3207":
		patch = "add `@trace(trace)` and `trace: &mut ErrorTrace` to the enclosing function"
	case "KD3208":
		patch = "pass a static UTF-8 string literal (<= 65535 bytes) to `.context(...)`"
	case "KD3209":
		patch = "ensure `@realtime` specialization erases all `.context(...)` trace operations"
	case "KD3210":
		patch = "declare the error member in the return error set and pass valid payload fields"
	case "KD3301":
		patch = "add explicit parameter types, e.g. `|x: i32| x + 1`"
	case "KD3302":
		patch = "keep the closure local or inline its computation before returning"
	case "KD3303":
		patch = "borrow the resource explicitly or avoid capturing linear handles"
	case "KD3304":
		patch = "match the tuple element count and use unique binding names"
	case "KD3305":
		patch = "use a valid iterator stage signature and consume each iterator pipeline once"
	case "KD3306":
		patch = "complete collection iteration before mutating the collection"
	case "KD4201":
		patch = "add minimal `uses /path:mode` clause to function signature"
	case "KD4210":
		patch = "use one of the 7 Plan 9 verbs (open/walk, read, write, ctl, stat, watch, clunk) with its canonical signature"
	case "KD4211":
		patch = "add `@entry(\"<entry>\")` matching a schema entry whose mode subsumes the interface"
	case "KD4212":
		patch = "attenuate delegation to an equal or descendant path, subsumed mode, and subset of verbs"
	case "KD4213":
		patch = "implement the required capability interface for the concrete schema"
	case "KD4214":
		patch = "clunk the revoked grant instead of invoking operations on it"
	case "KD4215":
		patch = "limit delegation depth to 8 and stay inside the parent namespace"
	case "KD4301":
		patch = "uses /unsafe/raw:rw"
	case "KD4302":
		patch = "uses /unsafe/ffi:ctl"
	case "KD4303":
		patch = "uses /unsafe/mmio:rw"
	case "KD4304":
		patch = "uses /unsafe/asm:ctl"
	case "KD4305":
		patch = "revert widened uses/budget/@shareable or approve explicitly in kuda.lock"
	case "KD4306":
		patch = "remove unapproved /unsafe/* row or build hooks before packing .kdmod"
	case "KD4401":
		patch = "replace secret branch/lookup/div with branchless bitwise mask `ct_select` (`std.pqc`)"
	case "KD7001":
		patch = "batch /gpu commands into a FrameGraph/GPUCommandEncoder outside the loop"
	case "KD7002":
		patch = "accumulate state updates locally and flush one fused /dom/<island>/patches write"
	case "KD7003":
		patch = "keep pure/comptime/@grad code strictly in memory with zero memfs/Plan 9 I/O"
	case "KD7004":
		patch = "collapse cap schema to <= 16 entries, shallow path depth, and at most one `ctl` file"
	case "KD8001":
		patch = "guard bounds, initialization, shifts, divisors, and arena lifetime before access"
	case "KD8002":
		patch = "preserve disjoint &mut ownership and derive raw pointers from their base allocation"
	case "KD8003":
		patch = "convert unbounded recursion to iteration or raise @budget(stack = ...)"
	case "KD8004":
		patch = "replay the minimal `kdv1_` token with `kuda test --sim --replay=<token>`"
	case "KD8005":
		patch = "bound loop trip counts statically or raise @budget(steps = N)"
	case "KD8006":
		patch = "verify differential output with `--no-mir-opt` or raise step fuel budget"
	default:
		return nil
	}
	if trimmed != "" && norm != "KD3105" && norm != "KD3203" {
		patch = patch + "  // near: " + trimmed
	}
	return &AutoFix{
		Code:         doc.Code,
		Title:        doc.Title,
		Hint:         doc.Remediation,
		PatchPreview: patch,
	}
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
		GoodExample: "pkg app\nfunc main() -> i32 { return 0; }\n",
		Remediation: "Rebuild the toolchain from a clean checkout and verify `grammar/kuda.bin` passes `go test ./grammar`.",
	},
	{
		Code:        "KD1001",
		Category:    "syntax",
		Severity:    "error",
		Title:       "Syntax error",
		Summary:     "The concrete syntax tree contains an `ERROR` node indicating unexpected tokens, malformed expressions, or invalid declaration syntax.",
		BadExample:  "pkg app\nfunc main( -> i32 { return 0; }\n",
		GoodExample: "pkg app\nfunc main() -> i32 { return 0; }\n",
		Remediation: "Fix the unexpected token at the reported line and column; run `kuda fmt` after correcting delimiters.",
	},
	{
		Code:        "KD1002",
		Category:    "syntax",
		Severity:    "error",
		Title:       "Missing token",
		Summary:     "The parser recovered by inserting a missing delimiter, semicolon, parenthesis, brace, or required keyword.",
		BadExample:  "pkg app\nfunc main() -> i32 {\n    let x: i32 = 1\n    return x;\n}\n",
		GoodExample: "pkg app\nfunc main() -> i32 {\n    let x: i32 = 1;\n    return x;\n}\n",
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
		BadExample:  "pkg app\nfunc f(x: NoSuchType) -> i32 { return 0; }\n",
		GoodExample: "pkg app\nfunc f(x: i32) -> i32 { return x; }\n",
		Remediation: "Fix the type spelling, declare the type in the module, or add the missing `import` declaration.",
	},
	{
		Code:        "KD2006",
		Category:    "type",
		Severity:    "error",
		Title:       "Wrong argument count",
		Summary:     "A function or builtin call in the incremental checker received fewer or more arguments than its signature accepts.",
		BadExample:  "pkg app\nfunc add(a: i32, b: i32) -> i32 { return a + b; }\nfunc main() -> i32 { return add(1); }\n",
		GoodExample: "pkg app\nfunc add(a: i32, b: i32) -> i32 { return a + b; }\nfunc main() -> i32 { return add(1, 2); }\n",
		Remediation: "Pass the exact number of arguments required by the callee signature.",
	},
	{
		Code:        "KD2010",
		Category:    "attribute",
		Severity:    "error",
		Title:       "Unknown @target backend",
		Summary:     "An `@target(...)` attribute specified a target name outside Kuda's supported backend set.",
		BadExample:  "pkg app\n@target(sparc)\nfunc run() -> i32 { return 0; }\n",
		GoodExample: "pkg app\n@target(bin)\nfunc run() -> i32 { return 0; }\n",
		Remediation: "Use one or more supported `@target` names: `bin`, `gopkg`, `wasm32`, `js`, `ptx`, `native`, or `all`.",
	},
	{
		Code:        "KD2015",
		Category:    "type",
		Severity:    "error",
		Title:       "Type mismatch",
		Summary:     "An expression's inferred or declared type does not match the expected type in an assignment, call argument, return value, field initializer, or match arm.",
		BadExample:  "pkg app\nfunc main() -> i32 {\n    let x: i32 = true;\n    return x;\n}\n",
		GoodExample: "pkg app\nfunc main() -> i32 {\n    let x: i32 = 1;\n    return x;\n}\n",
		Remediation: "Change the expression type, fix the annotation, or perform an explicit cast (`as T`) when a conversion is intended.",
	},
	{
		Code:        "KD2020",
		Category:    "type",
		Severity:    "error",
		Title:       "Non-boolean condition",
		Summary:     "An `if` or `while` condition expression evaluated to a non-`bool` type. Kuda does not perform implicit integer-to-boolean truthiness conversion.",
		BadExample:  "pkg app\nfunc main() -> i32 {\n    let n: i32 = 1;\n    if n { return 1; }\n    return 0;\n}\n",
		GoodExample: "pkg app\nfunc main() -> i32 {\n    let n: i32 = 1;\n    if n != 0 { return 1; }\n    return 0;\n}\n",
		Remediation: "Write an explicit boolean comparison such as `n != 0` or `flag == true`.",
	},
	{
		Code:        "KD2030",
		Category:    "type",
		Severity:    "error",
		Title:       "Unknown struct field",
		Summary:     "A field access, struct literal initializer, or `@offsetof` intrinsic named a field that does not exist on the target struct.",
		BadExample:  "pkg app\nstruct Pair { a: i32, b: i32 }\nfunc get(p: Pair) -> i32 { return p.c; }\n",
		GoodExample: "pkg app\nstruct Pair { a: i32, b: i32 }\nfunc get(p: Pair) -> i32 { return p.a; }\n",
		Remediation: "Correct the field name to match the struct definition, or add the field to the struct.",
	},
	{
		Code:        "KD2040",
		Category:    "type",
		Severity:    "error",
		Title:       "Function call arity mismatch",
		Summary:     "A call to a regular or generic function supplied a different number of arguments than the function declares.",
		BadExample:  "pkg app\nfunc inc(x: i32) -> i32 { return x + 1; }\nfunc main() -> i32 { return inc(1, 2); }\n",
		GoodExample: "pkg app\nfunc inc(x: i32) -> i32 { return x + 1; }\nfunc main() -> i32 { return inc(1); }\n",
		Remediation: "Match the number of call arguments to the function's parameter list.",
	},
	{Code: "KD2041", Category: "type", Severity: "error", Title: "Conflicting floating-point modes",
		Summary:     "A deterministic function cannot enable fast math or call a function that enables it.",
		BadExample:  "pkg app\n@fastmath func fast(x: f64) -> f64 { return x*x }\n@deterministic func f(x: f64) -> f64 { return fast(x) }\n",
		GoodExample: "pkg app\n@deterministic func f(x: f64) -> f64 { return x*x }\n",
		Remediation: "Remove @fastmath from the callee or use a deterministic implementation."},
	{
		Code:        "KD2101",
		Category:    "units",
		Severity:    "error",
		Title:       "Incompatible physical unit operation",
		Summary:     "Physical units (`Duration`, `Bytes`, `Money`) cannot be mixed implicitly with each other or with raw integers, and arena capacities require `Bytes` or integer sizes. Only `+`, `-`, and comparisons are valid directly on matching units.",
		BadExample:  "pkg app\nfunc bad(d: Duration, b: Bytes) -> Duration { return d + b; }\n",
		GoodExample: "pkg app\nfunc ok(a: Duration, b: Duration) -> Duration { return a + b; }\n",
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
		BadExample:  "pkg app\nenum State { Idle, Run }\nfunc code(s: State) -> i32 {\n    return match s {\n        State.Idle => 0,\n    };\n}\n",
		GoodExample: "pkg app\nenum State { Idle, Run }\nfunc code(s: State) -> i32 {\n    return match s {\n        State.Idle => 0,\n        State.Run => 1,\n    };\n}\n",
		Remediation: "Add match arms for every missing variant or add a `_ => ...` fallback arm.",
	},
	{
		Code:        "KD2302",
		Category:    "match",
		Severity:    "error",
		Title:       "Invalid or mismatched enum variant pattern",
		Summary:     "A qualified enum value or `match` arm references an unknown variant name or a different enum than the scrutinee.",
		BadExample:  "pkg app\nenum Color { Red, Blue }\nfunc is_red(c: Color) -> bool {\n    return match c {\n        Color.Green => true,\n        _ => false,\n    };\n}\n",
		GoodExample: "pkg app\nenum Color { Red, Blue }\nfunc is_red(c: Color) -> bool {\n    return match c {\n        Color.Red => true,\n        Color.Blue => false,\n    };\n}\n",
		Remediation: "Use a variant belonging to the scrutinee's enum type and check spelling.",
	},
	{
		Code:        "KD2050",
		Category:    "imports",
		Severity:    "error",
		Title:       "Unused import",
		Summary:     "An imported package, alias, or symbol is never referenced anywhere in the file.",
		BadExample:  "pkg app\nimport std.math\nfunc main() -> i32 { return 0 }\n",
		GoodExample: "pkg app\nimport std.math as _\nfunc main() -> i32 { return 0; }\n",
		Remediation: "Remove the unused import, reference the imported symbol, or mark an intentional side-effect/placeholder import with `as _`.",
	},
	{
		Code:        "KD2401",
		Category:    "numerics",
		Severity:    "error",
		Title:       "Integer literal magnitude exceeds contextual type",
		Summary:     "An integer literal (including 128-bit literals) cannot fit in the expected or suffixed integer type without overflow or underflow.",
		BadExample:  "pkg app\nfunc bad() -> i128 { return 170141183460469231731687303715884105728i128; }\n",
		GoodExample: "pkg app\nfunc ok() -> i128 { return -170141183460469231731687303715884105728i128; }\n",
		Remediation: "Use a literal value within the destination type's range, or choose a wider integer type such as `u128`.",
	},
	{
		Code:        "KD2402",
		Category:    "numerics",
		Severity:    "error",
		Title:       "Invalid wide integer intrinsic or unsupported conversion",
		Summary:     "A call to `mul_hi` or `mul_wide` had the wrong argument count or operand types, or an unsupported wide-integer conversion was requested.",
		BadExample:  "pkg app\nfunc bad(a: u64, b: i64) -> u128 { return mul_wide(a, b); }\n",
		GoodExample: "pkg app\nfunc ok(a: u64, b: u64) -> u128 { return mul_wide(a, b); }\n",
		Remediation: "Pass two matching integer arguments (`u64`/`i64` for `mul_wide`, or matching `u64`/`i64`/`u128`/`i128` for `mul_hi`).",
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
		BadExample:  "pkg app\nfunc pick<T>(a: T, b: T) -> T { return a; }\nfunc main() -> i64 { return pick(1i64, 2.0f64); }\n",
		GoodExample: "pkg app\nfunc pick<T>(a: T, b: T) -> T { return a; }\nfunc main() -> i64 { return pick(1i64, 2i64); }\n",
		Remediation: "Ensure all arguments mapped to the same type parameter share the same concrete type or cast explicitly.",
	},
	{
		Code:        "KD2503",
		Category:    "generics",
		Severity:    "error",
		Title:       "Uninferred generic type parameter",
		Summary:     "The compiler could not infer one or more type parameters on a generic function call or generic struct literal from arguments or binding context.",
		BadExample:  "pkg app\nstruct Box<T> { val: T }\nfunc main() -> i64 {\n    let b = Box.{ val: 1 };\n    return b.val;\n}\n",
		GoodExample: "pkg app\nstruct Box<T> { val: T }\nfunc main() -> i64 {\n    let b: Box<i64> = Box.{ val: 1i64 };\n    return b.val;\n}\n",
		Remediation: "Add an explicit concrete type annotation on the binding, e.g. `let b: Box<i64> = Box.{ val: 1i64 };`.",
	},
	{
		Code:        "KD2504",
		Category:    "generics",
		Severity:    "error",
		Title:       "Recursive generic cycle or instantiation limit",
		Summary:     "A generic type forms a cycle or a specialization exceeds the depth, symbol length, or per-package count limit.",
		BadExample:  "pkg app\nstruct Node<T> { val: T, next: Node<T> }\n",
		GoodExample: "pkg app\nstruct Node<T> { val: T, next: Idx<Node<T>> }\n",
		Remediation: "Break recursive value cycles using arena handles (`Idx<T>`) or pointers (`*T`). Check whether recursive calls grow their types or the package uses too many distinct specializations.",
	},
	{
		Code:        "KD2505",
		Category:    "contracts",
		Severity:    "error",
		Title:       "@prove_elided check could not be proven static",
		Summary:     "A function annotated with `@prove_elided` retained a bounds, div-by-zero, or overflow check that the DBM/interval contract prover could not prove statically redundant.",
		BadExample:  "pkg app\n@prove_elided\nfunc at_idx(xs: []i64, i: usize) -> i64 { return xs[i]; }\n",
		GoodExample: "pkg app\n@prove_elided\nfunc first_or_zero(xs: []i64) -> i64 {\n    if xs.len > 0 {\n        return xs[0];\n    }\n    return 0;\n}\n",
		Remediation: "Add a dominating `@requires(...)` precondition or guard branch establishing `0 <= i < xs.len` / `d != 0`, or remove `@prove_elided` if the runtime check is intended.",
	},
	{
		Code:        "KD2601",
		Category:    "contracts",
		Severity:    "error",
		Title:       "Invalid @requires or @ensures contract",
		Summary:     "A function precondition (`@requires`) or postcondition (`@ensures`) could not be parsed, referenced an unknown identifier, used `result` outside a non-void `@ensures`, or did not evaluate to `bool`.",
		BadExample:  "pkg app\n@requires(result > 0)\nfunc abs_i64(x: i64) -> i64 { return x; }\n",
		GoodExample: "pkg app\n@requires(d != 0)\n@ensures(\"result * d <= n || d < 0\")\nfunc safe_div(n: i64, d: i64) -> i64 { return n / d; }\n",
		Remediation: "Write a valid boolean expression over parameters (and `result` in non-void `@ensures`), quoting compound expressions such as `@requires(\"a > 0 && b != 0\")`.",
	},
	{
		Code:        "KD2602",
		Category:    "autodiff",
		Severity:    "error",
		Title:       "Invalid @grad function signature or effect",
		Summary:     "A function annotated with `@grad` declared Plan 9 capabilities (`uses`) or returned a non-floating-point type. Built-in reverse-mode autodiff requires pure scalar `f64` or `f32` loss functions.",
		BadExample:  "pkg app\n@grad\nfunc bad(x: i64) -> i64 { return x * x; }\n",
		GoodExample: "pkg app\n@grad\nfunc sq(x: f64) -> f64 { return x * x; }\n",
		Remediation: "Keep `@grad` functions pure (no `uses` rows) and return `f64` or `f32`.",
	},
	{
		Code:        "KD2701",
		Category:    "fsm",
		Severity:    "error",
		Title:       "Invalid @fsm or @transition specification",
		Summary:     "An `@fsm` or `@transition` annotation on an `enum` referenced an unknown variant, used malformed edge syntax, omitted or duplicated `initial`, or declared `@transition` without `@fsm`.",
		BadExample:  "pkg app\n@fsm(initial = Missing)\n@transition(\"Idle -> Done\")\nenum S : u8 { Idle = 0, Done = 1 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\nenum S : u8 { Idle = 0, Done = 1 }\n",
		Remediation: "Declare `@fsm(initial = <State>, terminal = \"...\")` and quote every edge as `\"From -> To\"` or `\"From -> To1 | To2\"` using declared enum variants.",
	},
	{
		Code:        "KD2702",
		Category:    "fsm",
		Severity:    "error",
		Title:       "Unreachable @fsm state",
		Summary:     "Static BFS reachability from the `@fsm` `initial` state found an enum variant with no incoming transition path (dead state).",
		BadExample:  "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\nenum S : u8 { Idle = 0, Orphan = 1, Done = 2 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Active\", \"Active -> Done\")\nenum S : u8 { Idle = 0, Active = 1, Done = 2 }\n",
		Remediation: "Add a `@transition` path from `initial` reaching the variant, or remove the unreachable variant.",
	},
	{
		Code:        "KD2703",
		Category:    "fsm",
		Severity:    "error",
		Title:       "Non-terminal dead-end @fsm state",
		Summary:     "An `@fsm` enum variant not listed in `terminal = \"...\"` has zero outgoing transitions, forming a silent sink/dead-end state.",
		BadExample:  "pkg app\n@fsm(initial = Idle)\n@transition(\"Idle -> Stuck\")\nenum S : u8 { Idle = 0, Stuck = 1 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\nenum S : u8 { Idle = 0, Done = 1 }\n",
		Remediation: "Add an outgoing `@transition` edge from the state, or mark it as terminal in `@fsm(terminal = \"...\")`.",
	},
	{
		Code:        "KD2801",
		Category:    "traits",
		Severity:    "error",
		Title:       "Missing required trait method",
		Summary:     "An `impl Trait for Type` block did not implement a required method declared without a default body in `trait Trait`.",
		BadExample:  "pkg app\ntrait Eq { func eq(self: &Self, other: &Self) -> bool; }\nstruct Id { v: u64 }\nimpl Eq for Id {}\n",
		GoodExample: "pkg app\ntrait Eq { func eq(self: &Self, other: &Self) -> bool; }\nstruct Id { v: u64 }\nimpl Eq for Id {\n    func eq(self: &Id, other: &Id) -> bool { return self.v == other.v; }\n}\n",
		Remediation: "Implement every abstract method required by the trait (or provide a default body on the trait).",
	},
	{
		Code:        "KD2802",
		Category:    "traits",
		Severity:    "error",
		Title:       "Unsatisfied trait bound at generic call site",
		Summary:     "A concrete type argument passed to a bounded generic function or type (`<T: Trait>`) has no lexically visible `impl Trait for Type` witness.",
		BadExample:  "pkg app\ntrait Eq { func eq(self: &Self, other: &Self) -> bool; }\nstruct Raw { v: u64 }\nfunc same<T: Eq>(a: &T, b: &T) -> bool { return a.eq(b); }\n",
		GoodExample: "pkg app\ntrait Eq { func eq(self: &Self, other: &Self) -> bool; }\nstruct Id { v: u64 }\nimpl Eq for Id {\n    func eq(self: &Id, other: &Id) -> bool { return self.v == other.v; }\n}\nfunc same<T: Eq>(a: &T, b: &T) -> bool { return a.eq(b); }\n",
		Remediation: "Define an `impl Trait for Type` in the current package or import the module providing the impl witness.",
	},
	{
		Code:        "KD2803",
		Category:    "traits",
		Severity:    "error",
		Title:       "Ambiguous lexically imported impl witness",
		Summary:     "Two or more equally specific `impl Trait for Type` witnesses are visible in lexical scope during monomorphization.",
		BadExample:  "pkg app\ntrait Show { func show(self: &Self) -> str; }\nstruct Id { v: u64 }\nimpl Show for Id { func show(self: &Id) -> str { return \"a\"; } }\nimpl Show for Id { func show(self: &Id) -> str { return \"b\"; } }\n",
		GoodExample: "pkg app\ntrait Show { func show(self: &Self) -> str; }\nstruct Id { v: u64 }\nimpl Show for Id { func show(self: &Id) -> str { return \"id\"; } }\n",
		Remediation: "Keep a single unambiguous impl witness in scope, or narrow the import to select the intended implementation.",
	},
	{
		Code:        "KD2804",
		Category:    "traits",
		Severity:    "error",
		Title:       "Overlapping or invalid @specialize impl",
		Summary:     "Two `@specialize impl` blocks match the same concrete type with equal specificity, or `@specialize` was applied without a concrete base impl.",
		BadExample:  "pkg app\ntrait Hash { func hash(self: &Self) -> u64; }\nstruct K { v: u64 }\n@specialize\nimpl Hash for K { func hash(self: &K) -> u64 { return self.v; } }\n@specialize\nimpl Hash for K { func hash(self: &K) -> u64 { return 0; } }\n",
		GoodExample: "pkg app\ntrait Hash { func hash(self: &Self) -> u64; }\nstruct K { v: u64 }\n@specialize\nimpl Hash for K { func hash(self: &K) -> u64 { return self.v; } }\n",
		Remediation: "Provide at most one `@specialize` implementation per concrete target type.",
	},
	{
		Code:        "KD2805",
		Category:    "traits",
		Severity:    "error",
		Title:       "Trait method receiver or signature mismatch",
		Summary:     "An `impl` method's receiver mutability, parameter types, return type, or `uses` capability row does not match the trait declaration.",
		BadExample:  "pkg app\ntrait Score { func score(self: &Self) -> i64; }\nstruct Item { s: i64 }\nimpl Score for Item { func score(self: &Item) -> f64 { return 0.0; } }\n",
		GoodExample: "pkg app\ntrait Score { func score(self: &Self) -> i64; }\nstruct Item { s: i64 }\nimpl Score for Item { func score(self: &Item) -> i64 { return self.s; }\n}\n",
		Remediation: "Match the trait method's receiver mode, parameter list, return type, and compatible `uses` effect row exactly.",
	},
	{
		Code:        "KD2806",
		Category:    "traits",
		Severity:    "error",
		Title:       "Recursive trait bound cycle",
		Summary:     "A trait supertrait hierarchy or generic bound forms a cycle that cannot be resolved statically.",
		BadExample:  "pkg app\ntrait A: B {}\ntrait B: A {}\n",
		GoodExample: "pkg app\ntrait Eq { func eq(self: &Self, other: &Self) -> bool; }\ntrait Ord: Eq { func lt(self: &Self, other: &Self) -> bool; }\n",
		Remediation: "Break the cycle so trait bounds form a strict directed acyclic graph.",
	},
	{
		Code:        "KD2901",
		Category:    "const_generics",
		Severity:    "error",
		Title:       "Const generic argument mismatch or invalid expression",
		Summary:     "A `const N: usize` generic argument did not match the expected type, arity, or compile-time equality constraint.",
		BadExample:  "pkg app\nstruct Mat<T, const R: usize, const C: usize> { data: [R]T }\nfunc bad(m: Mat<f32, 2>) -> i64 { return 0; }\n",
		GoodExample: "pkg app\nstruct Mat<T, const R: usize, const C: usize> { data: [R]T }\nfunc ok(m: Mat<f32, 2, 3>) -> i64 { return 0; }\n",
		Remediation: "Supply the exact number and type of compile-time constant arguments required by the generic declaration.",
	},
	{
		Code:        "KD2902",
		Category:    "const_generics",
		Severity:    "error",
		Title:       "Const expression overflow or division by zero",
		Summary:     "Evaluating a compile-time constant or `const` generic expression overflowed its integer width or divided by zero.",
		BadExample:  "pkg app\nconst BAD: usize = 1 / 0;\n",
		GoodExample: "pkg app\nconst GOOD: usize = 64 / 4;\n",
		Remediation: "Fix the constant expression so every intermediate result stays within bounds and divisors are non-zero.",
	},
	{
		Code:        "KD2903",
		Category:    "units",
		Severity:    "error",
		Title:       "Incompatible physical or currency dimension operation",
		Summary:     "An operation combined values with incompatible `@unit` rational-exponent dimensions (such as adding `Money` and `Duration`, or meters and seconds).",
		BadExample:  "pkg app\n@unit(m/s)\nconst SPEED: f64 = 10.0;\nfunc bad() -> f64 { return SPEED + 1.0; }\n",
		GoodExample: "pkg app\n@unit(m/s)\nconst SPEED: f64 = 10.0;\nfunc ok(scale: f64) -> f64 { return SPEED * scale; }\n",
		Remediation: "Convert operands explicitly to matching dimensions before adding, subtracting, or comparing.",
	},
	{
		Code:        "KD2904",
		Category:    "units",
		Severity:    "error",
		Title:       "Non-dimensionless argument to unitless function",
		Summary:     "A value carrying a non-zero `@unit` dimension was passed to a transcendental or dimensionless function (such as `exp`, `log`, `sin`, or `cos`).",
		BadExample:  "pkg app\n@unit(m)\nconst LEN: f64 = 2.0;\n",
		GoodExample: "pkg app\nconst RATIO: f64 = 2.0;\n",
		Remediation: "Divide out the unit to produce a dimensionless scalar ratio before calling transcendental math functions.",
	},
	{
		Code:        "KD2905",
		Category:    "layout",
		Severity:    "error",
		Title:       "Invalid @wire @bits bitfield layout",
		Summary:     "The packed `@bits(N)` field widths in a `@wire` struct did not sum to an exact aligned integer or byte boundary, or used an invalid `@bitorder`.",
		BadExample:  "pkg app\n@wire(size = 1, align = 1)\n@bitorder(lsb)\nstruct BadFlags { @bits(3) a: u8, @bits(4) b: u8 }\n",
		GoodExample: "pkg app\n@wire(size = 1, align = 1)\n@bitorder(lsb)\nstruct GoodFlags { @bits(4) a: u8, @bits(4) b: u8 }\n",
		Remediation: "Pad or adjust `@bits(N)` widths so they sum cleanly to the declared `@wire` byte/word boundary with `@bitorder(lsb)` or `@bitorder(msb)`.",
	},
	{
		Code:        "KD2906",
		Category:    "const_generics",
		Severity:    "error",
		Title:       "Failed const parameter bound",
		Summary:     "A compile-time `@requires(...)` predicate on a const-generic specialization evaluated to false.",
		BadExample:  "pkg app\n@requires(N >= 1)\nstruct Buf<T, const N: usize> { data: [N]T }\nfunc bad(b: Buf<u32, 0>) -> i64 { return 0; }\n",
		GoodExample: "pkg app\n@requires(N >= 1)\nstruct Buf<T, const N: usize> { data: [N]T }\nfunc ok(b: Buf<u32, 4>) -> i64 { return 0; }\n",
		Remediation: "Supply a const generic argument that satisfies the declared `@requires(...)` constraint.",
	},
	{
		Code:        "KD2907",
		Category:    "const_generics",
		Severity:    "error",
		Title:       "Concrete layout exceeds target range",
		Summary:     "The concrete byte size or aligned field offset of a const-generic instantiation exceeds the 32-bit target layout range.",
		BadExample:  "pkg app\nstruct Huge<T, const N: usize> { data: [N]T }\nfunc bad(h: Huge<u64, 1073741824>) -> i64 { return 0; }\n",
		GoodExample: "pkg app\nstruct Buf<T, const N: usize> { data: [N]T }\nfunc ok(h: Buf<u64, 16>) -> i64 { return 0; }\n",
		Remediation: "Reduce the const generic capacity or element size so total byte size and offsets fit within target layout limits.",
	},
	{
		Code:        "KD3001",
		Category:    "memory",
		Severity:    "error",
		Title:       "Unsupported reference storage",
		Summary:     "An enum payload cannot hold a borrowed reference. A structure of arrays also has no single element address to borrow.",
		BadExample:  "pkg app\nenum Holder { Item(&u32) }\n",
		GoodExample: "pkg app\nstruct Holder { item: &u32 }\nfunc read(x: Holder) -> u32 { return *x.item; }\n",
		Remediation: "Keep borrowed references in a local struct or store an owned value or typed index in the enum.",
	},
	{
		Code:        "KD3002",
		Category:    "memory",
		Severity:    "error",
		Title:       "Escaping or overlapping borrow",
		Summary:     "A view must stay within the lifetime of its storage. When a call or struct combines multiple views of the same storage and one is mutable, the compiler must prove they are disjoint.",
		BadExample:  "pkg app\nfunc process(a: []mut u8, b: []mut u8) {}\nfunc bad(buf: []mut u8) { process(buf, buf); }\n",
		GoodExample: "pkg app\nfunc process(a: []mut u8, b: []mut u8) {}\nfunc ok(buf: []mut u8, mid: usize) { process(buf[0..mid], buf[mid..buf.len]); }\n",
		Remediation: "Keep the view local or borrow storage supplied by the caller. For mutable slices, use non-overlapping constant ranges or share one split index.",
	},
	{
		Code:        "KD3003",
		Category:    "memory",
		Severity:    "error",
		Title:       "Unconsumed linear handle (Rule 2)",
		Summary:     "A linear Plan 9 handle (such as `Fid`, `Arena`, or `chan<T>`) reached scope exit or was overwritten without being closed/consumed via `plan9.clunk`.",
		BadExample:  "pkg app\nfunc open_leak() uses /fs:ro {\n    let fd: Fid = plan9.open(\"/fs/a\", 0);\n}\n",
		GoodExample: "pkg app\nfunc open_clean() uses /fs:ro {\n    let fd: Fid = plan9.open(\"/fs/a\", 0);\n    plan9.clunk(fd);\n}\n",
		Remediation: "Consume the handle explicitly with `plan9.clunk(fd)` or register `defer plan9.clunk(fd);` immediately after opening.",
	},
	{
		Code:        "KD3004",
		Category:    "memory",
		Severity:    "error",
		Title:       "Use after move of linear handle (Rule 2)",
		Summary:     "A linear handle (`Fid`, `Arena`, or `chan<T>`) was used after it had already been moved or clunked.",
		BadExample:  "pkg app\nfunc double_clunk() uses /fs:ro {\n    let fd: Fid = plan9.open(\"/fs/a\", 0);\n    plan9.clunk(fd);\n    plan9.clunk(fd);\n}\n",
		GoodExample: "pkg app\nfunc single_clunk() uses /fs:ro {\n    let fd: Fid = plan9.open(\"/fs/a\", 0);\n    plan9.clunk(fd);\n}\n",
		Remediation: "Move or close each linear handle exactly once; remove the duplicate use after consumption.",
	},
	{
		Code:        "KD3005",
		Category:    "memory",
		Severity:    "error",
		Title:       "Invalid mutation or overlapping references",
		Summary:     "Mutation requires writable storage. A mutable reference cannot overlap another reference in the same call.",
		BadExample:  "pkg app\nfunc swap(a: &mut u32, b: &mut u32) {}\nfunc bad() { var x: u32; swap(&mut x, &mut x); }\n",
		GoodExample: "pkg app\nfunc swap(a: &mut u32, b: &mut u32) {}\nfunc ok() { var x: u32; var y: u32; swap(&mut x, &mut y); }\n",
		Remediation: "Use a mutable binding or view for writes. Pass references to separate variables or disjoint fields.",
	},
	{
		Code:        "KD3006",
		Category:    "budget",
		Severity:    "error",
		Title:       "Static @budget resource limit exceeded",
		Summary:     "A function annotated with `@budget(arena = ..., threads = ..., disk_write = ...)` exceeded its declared peak lexical arena capacity or concurrent `par` thread count, or specified an invalid budget argument.",
		BadExample:  "pkg app\n@budget(arena = 16KiB, threads = 2)\nfunc over() -> void {\n    arena a(32KiB) {}\n}\n",
		GoodExample: "pkg app\n@budget(arena = 64KiB, threads = 4, disk_write = 1MiB)\nfunc within() -> void {\n    arena a(32KiB) {}\n}\n",
		Remediation: "Shrink nested arena capacities, reduce concurrent `par` branches, or raise the declared `@budget(...)` limit.",
	},
	{
		Code:        "KD3007",
		Category:    "concurrency",
		Severity:    "error",
		Title:       "Data race across par branches",
		Summary:     "Two branches of a `par` block perform a conflicting write-write, read-write, or mixed atomic/non-atomic access on the same captured outer variable without channel or atomic synchronization.",
		BadExample:  "pkg app\nfunc race() -> i64 {\n    var x: i64 = 0;\n    par {\n        { x = 1; }\n        { x = 2; }\n    }\n    return x;\n}\n",
		GoodExample: "pkg app\nfunc safe() -> i64 {\n    var x: i64 = 0;\n    par {\n        { atomic.add_i64(&mut x, 1); }\n        { atomic.add_i64(&mut x, 1); }\n    }\n    return x;\n}\n",
		Remediation: "Write to disjoint branch-local variables, communicate via bounded `chan<T>`, or synchronize shared counters with `atomic.*`.",
	},
	{
		Code:        "KD3101",
		Category:    "linear",
		Severity:    "error",
		Title:       "Unconsumed linear value at scope exit or overwrite",
		Summary:     "A `linear struct` or `linear enum` value reached scope exit, `return`, `?`, `break`, or overwrite without being consumed or dropped.",
		BadExample:  "pkg app\nlinear struct Token { id: u64 }\nfunc leak() { let t = Token.{ id: 1 }; }\n",
		GoodExample: "pkg app\nlinear struct Token { id: u64 }\nfunc consume(t: Token) -> u64 { return t.id; }\n",
		Remediation: "Consume every `linear` value along all control-flow paths or implement a deterministic `func drop(self: &mut T)` destructor.",
	},
	{
		Code:        "KD3102",
		Category:    "linear",
		Severity:    "error",
		Title:       "Use after move of linear value",
		Summary:     "A `linear` binding was read, borrowed, or moved again after ownership had already been transferred.",
		BadExample:  "pkg app\nlinear struct Conn { id: u64 }\nfunc close(c: Conn) {}\nfunc twice(c: Conn) { close(c); close(c); }\n",
		GoodExample: "pkg app\nlinear struct Conn { id: u64 }\nfunc close(c: Conn) {}\nfunc once(c: Conn) { close(c); }\n",
		Remediation: "Use or consume each `linear` value exactly once, or pass `&T` before the final consuming call.",
	},
	{
		Code:        "KD3103",
		Category:    "typestate",
		Severity:    "error",
		Title:       "Illegal typestate @fsm transition",
		Summary:     "A transition on a typestate `linear` handle attempted an edge not permitted by the underlying `@fsm` transition graph.",
		BadExample:  "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\nenum S : u8 { Idle = 0, Done = 1 }\n",
		GoodExample: "pkg app\n@fsm(initial = Idle, terminal = \"Done\")\n@transition(\"Idle -> Done\")\nenum S : u8 { Idle = 0, Done = 1 }\n",
		Remediation: "Follow a declared `@transition` path from the handle's current state to the target state.",
	},
	{
		Code:        "KD3104",
		Category:    "typestate",
		Severity:    "error",
		Title:       "Typestate handle dropped in non-terminal state",
		Summary:     "A typestate `linear` handle exited scope while in a state not listed in `@fsm(terminal = \"...\")`.",
		BadExample:  "pkg app\n@fsm(initial = Open, terminal = \"Closed\")\n@transition(\"Open -> Closed\")\nenum ConnState : u8 { Open = 0, Closed = 1 }\n",
		GoodExample: "pkg app\n@fsm(initial = Open, terminal = \"Closed\")\n@transition(\"Open -> Closed\")\nenum ConnState : u8 { Open = 0, Closed = 1 }\n",
		Remediation: "Transition the typestate handle to a declared terminal state before returning or leaving scope.",
	},
	{
		Code:        "KD3105",
		Category:    "concurrency",
		Severity:    "error",
		Title:       "Cancellation-unsafe mutation inside alt arm",
		Summary:     "An `alt` arm racing against `timeout(...)` or peer channels mutates outer state or consumes a `linear` handle across a blocking operation without a `defer` rollback or `@atomic_step` proof.",
		BadExample:  "pkg app\nfunc unsafe_alt(ch: chan<i64>) -> i64 {\n    var n: i64 = 0;\n    alt {\n        v := <-ch => { n = v; }\n        timeout(10ms) => { n = -1; }\n    }\n    return n;\n}\n",
		GoodExample: "pkg app\n@atomic_step\nfunc safe_alt(ch: chan<i64>) -> i64 {\n    var n: i64 = 0;\n    alt {\n        v := <-ch => { n = v; }\n        timeout(10ms) => { n = -1; }\n    }\n    return n;\n}\n",
		Remediation: "Add a `defer` rollback handler, keep mutations arm-local until completion, or annotate the step `@atomic_step`.",
	},
	{
		Code:        "KD3106",
		Category:    "linear",
		Severity:    "error",
		Title:       "Linear drop violates @no_drop_alloc or @no_panic",
		Summary:     "A `func drop(self: &mut T)` destructor performed heap/arena allocation or called a potentially panicking operation.",
		BadExample:  "pkg app\nlinear struct Res { id: u64 }\nimpl Res {\n    @no_drop_alloc\n    func drop(self: &mut Res) {}\n}\n",
		GoodExample: "pkg app\nlinear struct Res { id: u64 }\nimpl Res {\n    @no_drop_alloc\n    func drop(self: &mut Res) {}\n}\n",
		Remediation: "Keep `drop` strictly non-allocating and panic-free; surface fallible cleanup via an explicit consuming `func close(self: T)`.",
	},
	{
		Code:        "KD3201",
		Category:    "errors",
		Severity:    "error",
		Title:       "Non-exhaustive error union match",
		Summary:     "A `match` over a `T ! (A | B)` unboxed error union omitted one or more error variants without a wildcard arm.",
		BadExample:  "pkg app\nenum ErrA { Fail }\nenum ErrB { Bad }\nfunc f() -> i64 ! (ErrA | ErrB) { return 0; }\n",
		GoodExample: "pkg app\nenum ErrA { Fail }\nenum ErrB { Bad }\nfunc f() -> i64 ! (ErrA | ErrB) { return 0; }\n",
		Remediation: "Handle every variant in the error union explicitly or add a wildcard `_ => ...` arm.",
	},
	{
		Code:        "KD3202",
		Category:    "errors",
		Severity:    "error",
		Title:       "Incompatible error propagation via ?",
		Summary:     "Applying `?` attempted to propagate an error type not contained in the enclosing function's `T ! E` or `T ! (A | B)` return error union.",
		BadExample:  "pkg app\nenum ErrA { Fail }\nenum ErrB { Bad }\nfunc f() -> i64 ! ErrA { return 0; }\n",
		GoodExample: "pkg app\nenum ErrA { Fail }\nenum ErrB { Bad }\nfunc f() -> i64 ! (ErrA | ErrB) { return 0; }\n",
		Remediation: "Widen the caller's error union to include the propagated error variant, or map/handle the error locally.",
	},
	{
		Code:        "KD3203",
		Category:    "errors",
		Severity:    "error",
		Title:       "Discarded unhandled T ! E result",
		Summary:     "A call returning an unboxed error union `T ! E` was ignored without matching, propagating via `?`, or explicitly discarding it.",
		BadExample:  "pkg app\nenum IoErr { Eof }\nfunc read() -> i64 ! IoErr { return 0; }\n",
		GoodExample: "pkg app\nenum IoErr { Eof }\nfunc read() -> i64 ! IoErr { return 0; }\n",
		Remediation: "Propagate the error with `?`, inspect it with `match`, or handle it explicitly.",
	},
	{
		Code:        "KD3204",
		Category:    "errors",
		Severity:    "error",
		Title:       "@no_panic function can panic",
		Summary:     "A function annotated with `@no_panic` (or compiled under `--profile freestanding`) reaches an unchecked bounds, division, overflow, or panic call across its call graph.",
		BadExample:  "pkg app\n@no_panic\nfunc div(a: i64, b: i64) -> i64 { return a / b; }\n",
		GoodExample: "pkg app\n@no_panic\nfunc safe_div(a: i64, b: i64) -> i64 {\n    if b == 0 {\n        return 0;\n    }\n    return a / b;\n}\n",
		Remediation: "Guard partial operations explicitly or return a `T ! E` error union instead of trapping.",
	},
	{
		Code:        "KD3205",
		Category:    "errors",
		Severity:    "error",
		Title:       "errdefer requires a fallible function",
		Summary:     "An infallible function has no error exit on which to run errdefer.",
		BadExample:  "pkg app\nfunc cleanup() {}\nfunc run() { errdefer cleanup(); }\n",
		GoodExample: "pkg app\nfunc cleanup() {}\nfunc main() ! { errdefer cleanup(); fail 1; }\n",
		Remediation: "Use defer for unconditional cleanup or declare a fallible return type.",
	},
	{
		Code:        "KD3206",
		Category:    "errors",
		Severity:    "error",
		Title:       "Duplicate or unreachable error pattern",
		Summary:     "A `match` over a typed error union contains an unguarded arm covering a success or error variant already matched by an earlier unguarded arm.",
		BadExample:  "pkg app\nenum ErrA { Fail }\nfunc f() -> i64 ! ErrA { return 0; }\nfunc g() -> i64 {\n    let r = f();\n    return match r {\n        Result.Ok(v) => v,\n        ErrA.Fail => -1,\n        ErrA.Fail => -2,\n    };\n}\n",
		GoodExample: "pkg app\nenum ErrA { Fail }\nfunc f() -> i64 ! ErrA { return 0; }\nfunc g() -> i64 {\n    let r = f();\n    return match r {\n        Result.Ok(v) => v,\n        ErrA.Fail => -1,\n    };\n}\n",
		Remediation: "Remove or merge the duplicate error arm, or move any guarded arm before the unguarded catch-all arm.",
	},
	{
		Code:        "KD3207",
		Category:    "errors",
		Severity:    "error",
		Title:       "Missing, escaping, or aliased context buffer",
		Summary:     "A `.context(...)` call requires an explicit caller-owned `@trace(trace)` binding referencing a `trace: &mut ErrorTrace` parameter that does not escape or alias another mutable borrow.",
		BadExample:  "pkg app\nenum ErrA { Fail }\nfunc step() -> i64 ! ErrA { return 1; }\nfunc run() -> i64 ! ErrA { return step().context(\"step\")?; }\n",
		GoodExample: "pkg app\nenum ErrA { Fail }\nfunc step() -> i64 ! ErrA { return 1; }\n@trace(trace)\nfunc run(trace: &mut ErrorTrace) -> i64 ! ErrA { return step().context(\"step\")?; }\n",
		Remediation: "Add `@trace(trace)` and a `trace: &mut ErrorTrace` parameter, and avoid returning or aliasing the trace buffer.",
	},
	{
		Code:        "KD3208",
		Category:    "errors",
		Severity:    "error",
		Title:       "Nonliteral or oversized error context",
		Summary:     "`.context(...)` accepts only a single static UTF-8 string literal of at most 65,535 bytes so error propagation stays zero-allocation.",
		BadExample:  "pkg app\nenum ErrA { Fail }\nfunc step() -> i64 ! ErrA { return 1; }\n@trace(trace)\nfunc run(trace: &mut ErrorTrace, msg: str) -> i64 ! ErrA { return step().context(msg)?; }\n",
		GoodExample: "pkg app\nenum ErrA { Fail }\nfunc step() -> i64 ! ErrA { return 1; }\n@trace(trace)\nfunc run(trace: &mut ErrorTrace) -> i64 ! ErrA { return step().context(\"step\")?; }\n",
		Remediation: "Replace the dynamic argument with a static UTF-8 string literal no longer than 65,535 bytes.",
	},
	{
		Code:        "KD3209",
		Category:    "errors",
		Severity:    "error",
		Title:       "Trace operation survives @realtime specialization",
		Summary:     "A `TraceAppend` or traced `TryExpr` survived lowering or specialization inside a `@realtime` function or its reachable call graph.",
		BadExample:  "pkg app\nenum ErrA { Fail }\nfunc step() -> i64 ! ErrA { return 1; }\n@realtime\nfunc run() -> i64 ! ErrA { return step().context(\"step\")?; }\n",
		GoodExample: "pkg app\nenum ErrA { Fail }\nfunc step() -> i64 ! ErrA { return 1; }\n@realtime\nfunc run() -> i64 ! ErrA { return step()?; }\n",
		Remediation: "Ensure `@realtime` callers strip trace appends and trace-only literals transitively.",
	},
	{
		Code:        "KD3210",
		Category:    "errors",
		Severity:    "error",
		Title:       "Undeclared error member or malformed payload",
		Summary:     "A `fail` statement constructed an error variant not declared in the enclosing function's return error set, omitted a required payload field, or supplied a wrong payload type.",
		BadExample:  "pkg app\nenum ErrA { Bad { code: u32 } }\nenum ErrB { Other }\nfunc run() -> i64 ! ErrA { fail ErrB.Other; }\n",
		GoodExample: "pkg app\nenum ErrA { Bad { code: u32 } }\nfunc run() -> i64 ! ErrA { fail ErrA.Bad.{code: 1}; }\n",
		Remediation: "Widen the function's return error set to include the error type and supply matching payload fields.",
	},
	{
		Code:        "KD3301",
		Category:    "closures",
		Severity:    "error",
		Title:       "Closure parameter or return type cannot be inferred",
		Summary:     "A lambda expression had a parameter or return type with no expected signature or explicit type annotation.",
		BadExample:  "pkg app\nfunc demo() { let f = |x| x + 1; }\n",
		GoodExample: "pkg app\nfunc demo() -> i32 {\n    let f = |x: i32| x + 1;\n    return f(1);\n}\n",
		Remediation: "Annotate lambda parameters explicitly (`|x: i32| ...`) or pass the lambda where an expected element/callback type is known.",
	},
	{
		Code:        "KD3302",
		Category:    "closures",
		Severity:    "error",
		Title:       "Closure or captured view escapes its region",
		Summary:     "Unboxed zero-allocation closures cannot be returned, stored in globals or escaping aggregates, sent over channels, or passed to opaque foreign calls.",
		BadExample:  "pkg app\nfunc make_adder(k: i32) -> i32 {\n    let f = |x: i32| x + k;\n    return f;\n}\n",
		GoodExample: "pkg app\nfunc add_with(x: i32, k: i32) -> i32 {\n    let f = |v: i32| v + k;\n    return f(x);\n}\n",
		Remediation: "Keep closures within their defining scope and invoke them directly or via a fused iterator pipeline.",
	},
	{
		Code:        "KD3303",
		Category:    "closures",
		Severity:    "error",
		Title:       "Invalid linear capture or unsupported callback storage",
		Summary:     "A closure implicitly captured a linear ownership handle (`Fid`, `Arena`, `chan<T>`) or attempted to discard a linear value with `_`.",
		BadExample:  "pkg app\nfunc bad(c: chan<i32>) {\n    let f = |x: i32| x;\n    let _ = c;\n}\n",
		GoodExample: "pkg app\nfunc ok(x: i32) -> i32 {\n    let f = |v: i32| v + x;\n    return f(1);\n}\n",
		Remediation: "Do not implicitly capture linear handles inside closures or discard linear values with `_`.",
	},
	{
		Code:        "KD3304",
		Category:    "closures",
		Severity:    "error",
		Title:       "Tuple shape, binding count, or duplicate binding mismatch",
		Summary:     "A tuple literal, type, or destructuring pattern had fewer than two elements, mismatched arity, or duplicate binding names.",
		BadExample:  "pkg app\nfunc bad() -> i32 {\n    let (a, b, c) = (1, 2);\n    return a + b + c;\n}\n",
		GoodExample: "pkg app\nfunc ok() -> i32 {\n    let (a, b) = (1, 2);\n    return a + b;\n}\n",
		Remediation: "Match the number of bindings to the tuple arity and ensure each non-wildcard binding name is unique.",
	},
	{
		Code:        "KD3305",
		Category:    "iterators",
		Severity:    "error",
		Title:       "Consumed iterator reused or invalid stage signature",
		Summary:     "An iterator pipeline stage received an invalid argument count/signature, or an iterator value was reused after being consumed.",
		BadExample:  "pkg app\nfunc bad(xs: []i32) -> i32 {\n    return xs.iter().map().sum();\n}\n",
		GoodExample: "pkg app\nfunc ok(xs: []i32) -> i32 {\n    return xs.iter().map(|x| x + 1).sum();\n}\n",
		Remediation: "Pass the expected stage closure/argument and build a fresh `.iter()` pipeline for each traversal.",
	},
	{
		Code:        "KD3306",
		Category:    "iterators",
		Severity:    "error",
		Title:       "Structural mutation during collection iteration",
		Summary:     "A collection or map was mutated (inserted into, removed from, or mutably aliased) while an active shared-borrow iterator scanned it.",
		BadExample:  "pkg app\nfunc bad(xs: []mut i32) {\n    for x in xs {\n        xs[0] = x;\n    }\n}\n",
		GoodExample: "pkg app\nfunc ok(xs: []i32) -> i32 {\n    var total: i32 = 0;\n    for x in xs {\n        total = total + x;\n    }\n    return total;\n}\n",
		Remediation: "Finish iterating over the collection before mutating or rehashing it.",
	},
	{
		Code:        "KD3401",
		Category:    "fusion",
		Severity:    "error",
		Title:       "Required loop fusion could not be established",
		Summary:     "A function annotated with `@prove_fused` or `@assert_fact(fused = true)` does not have a verified single-traversal fused iterator loop.",
		BadExample:  "pkg app\n@prove_fused\nfunc f(xs: []i64) -> i64 { return xs.len as i64; }\n",
		GoodExample: "pkg app\n@prove_fused\nfunc f(xs: []i64) -> i64 { return xs.iter().map(|x| x * 2).sum(); }\n",
		Remediation: "Rewrite the computation as a fused iterator pipeline (e.g. `iter().map(...).filter(...).sum()`) or remove `@prove_fused`.",
	},
	{
		Code:        "KD3402",
		Category:    "profiling",
		Severity:    "error",
		Title:       "Unsupported instrumentation mode or incompatible @realtime instrumentation",
		Summary:     "An unknown `--instrument` mode was requested or profiling instrumentation attempted to insert hooks incompatible with `@realtime`.",
		BadExample:  "pkg app\n@realtime\nfunc tick(x: i64) -> i64 { return x + 1; }\n",
		GoodExample: "pkg app\nfunc tick(x: i64) -> i64 { return x + 1; }\n",
		Remediation: "Use `--instrument=counts` on non-realtime workloads or keep clock/profiling calls outside `@realtime` kernels.",
	},
	{
		Code:        "KD4200",
		Category:    "capability",
		Severity:    "error",
		Title:       "Invalid Plan 9 capability mode",
		Summary:     "A `cap` entry or `uses /path:mode` clause declared a mode outside the Plan 9 permission lattice.",
		BadExample:  "pkg app\nfunc read_cfg() uses /fs:admin {}\n",
		GoodExample: "pkg app\nfunc read_cfg() uses /fs:ro {}\n",
		Remediation: "Use a valid capability mode from the lattice: `none`, `stat`, `ro`, `wo`, `rw`, `ctl`, or `exec`.",
	},
	{
		Code:        "KD4201",
		Category:    "capability",
		Severity:    "error",
		Title:       "Missing Plan 9 capability in uses row",
		Summary:     "A function performs a Plan 9 namespace operation or calls a callee requiring `/path:mode`, without declaring a subsuming `uses` row on its own signature.",
		BadExample:  "pkg app\nfunc touch_net() {\n    plan9.open(\"/net/tcp\", 0);\n}\n",
		GoodExample: "pkg app\nfunc touch_net() uses /net:ro {\n    let fd: Fid = plan9.open(\"/net/tcp\", 0);\n    plan9.clunk(fd);\n}\n",
		Remediation: "Add the minimal required `uses /path:mode` row to the enclosing function signature, or remove the capability-bearing call.",
	},
	{
		Code:        "KD4202",
		Category:    "capability",
		Severity:    "error",
		Title:       "Capability exceeds kuda.toml manifest allowlist",
		Summary:     "A function in a `kuda.toml` project declares a Plan 9 capability row that is not subsumed by the project's `[capabilities]` allowlist.",
		BadExample:  "pkg app\nfunc write_disk() uses /fs:rw {}\n",
		GoodExample: "pkg app\nfunc read_clock() uses /clock:ro {}\n",
		Remediation: "Grant the minimal required `/path:mode` under `[capabilities]` in `kuda.toml`, or downgrade the function's `uses` row.",
	},
	{
		Code:        "KD4210",
		Category:    "capability",
		Severity:    "error",
		Title:       "Unknown capability verb or invalid interface signature",
		Summary:     "A `capability` interface declared a verb outside the 7 Plan 9 verbs or with a signature that does not match its canonical contract.",
		BadExample:  "pkg app\ncapability Bad {\n    teleport(x: i32) -> !usize\n}\n",
		GoodExample: "pkg app\ncapability ReadSamples {\n    read(dst: []mut u8) -> !usize\n}\n",
		Remediation: "Use one of `open`, `walk`, `read`, `write`, `ctl`, `stat`, `watch`, or `clunk` with its checked signature.",
	},
	{
		Code:        "KD4211",
		Category:    "capability",
		Severity:    "error",
		Title:       "Missing, ambiguous, or incompatible capability schema binding",
		Summary:     "An `impl Iface for Schema {}` binding referenced a missing entry, ambiguous duplicate binding, or an entry whose mode does not subsume the interface.",
		BadExample:  "pkg app\ncapability WriteSamples { write(src: []u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl WriteSamples for Samples {}\n",
		GoodExample: "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		Remediation: "Bind to an existing schema entry with `@entry(\"name\")` whose access mode subsumes every method in the interface.",
	},
	{
		Code:        "KD4212",
		Category:    "capability",
		Severity:    "error",
		Title:       "Delegation widens path, mode, or verb authority",
		Summary:     "A `delegate(&parent)` derivation attempted to widen the parent grant's path prefix, access mode, or verb bitmask.",
		BadExample:  "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncapability WriteSamples { write(src: []u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": rw u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n@entry(\"pcm\")\nimpl WriteSamples for Samples {}\n",
		GoodExample: "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": rw u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		Remediation: "Delegate only to an equal or descendant path, a subsumed mode (e.g. `rw` to `ro`), and a subset of verbs.",
	},
	{
		Code:        "KD4213",
		Category:    "capability",
		Severity:    "error",
		Title:       "Capability constraint lacks a valid witness",
		Summary:     "A generic function constrained by `C: ReadSamples` was instantiated with a schema that does not implement the required capability interface.",
		BadExample:  "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Other at \"/other\" { file \"x\": ro u8, }\n",
		GoodExample: "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		Remediation: "Provide an `@entry(\"...\") impl Interface for Schema {}` binding for the schema.",
	},
	{
		Code:        "KD4214",
		Category:    "capability",
		Severity:    "error",
		Title:       "Statically known revoked grant use",
		Summary:     "A capability operation was invoked on a `Grant` handle after `revoke(&g)` in the same control path.",
		BadExample:  "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		GoodExample: "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		Remediation: "Call `clunk(g)` after revoking instead of invoking operations on the revoked handle.",
	},
	{
		Code:        "KD4215",
		Category:    "capability",
		Severity:    "error",
		Title:       "Invalid delegation depth or namespace escape",
		Summary:     "A grant delegation chain exceeded the maximum depth of 8 or attempted to escape the parent namespace.",
		BadExample:  "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		GoodExample: "pkg app\ncapability ReadSamples { read(dst: []mut u8) -> !usize }\ncap Samples at \"/samples\" { file \"pcm\": ro u8, }\n@entry(\"pcm\")\nimpl ReadSamples for Samples {}\n",
		Remediation: "Keep delegation depth at or below 8 and restrict paths inside the parent grant prefix.",
	},
	{
		Code:        "KD4301",
		Category:    "unsafe",
		Severity:    "error",
		Title:       "Raw pointer dereference without /unsafe/raw",
		Summary:     "A function dereferenced a raw pointer (`*T` or `*mut T`) without declaring `uses /unsafe/raw:ro` or `/unsafe/raw:rw` (or `/unsafe`).",
		BadExample:  "pkg app\nfunc load(p: *i64) -> i64 { return *p; }\n",
		GoodExample: "pkg app\nfunc load(p: *i64) -> i64 uses /unsafe/raw:ro { return *p; }\n",
		Remediation: "Prefer safe references (`&T`) or slices (`[]T`), or explicitly declare `uses /unsafe/raw:ro` / `/unsafe/raw:rw` on the function.",
	},
	{
		Code:        "KD4302",
		Category:    "unsafe",
		Severity:    "error",
		Title:       "extern \"C\" call without /unsafe/ffi",
		Summary:     "A function invoked an `extern \"C\"` foreign symbol without declaring `uses /unsafe/ffi:ctl` (or `/unsafe`).",
		BadExample:  "pkg app\nextern \"c\" func puts(s: str) -> i32;\nfunc hi() { puts(\"hi\"); }\n",
		GoodExample: "pkg app\nextern \"c\" func puts(s: str) -> i32;\nfunc hi() uses /unsafe/ffi:ctl { puts(\"hi\"); }\n",
		Remediation: "Declare `uses /unsafe/ffi:ctl` on the caller or wrap the FFI call behind a small audited safe adapter.",
	},
	{
		Code:        "KD4303",
		Category:    "unsafe",
		Severity:    "error",
		Title:       "volatile / MMIO access without /unsafe/mmio",
		Summary:     "A function called `volatile_load` / `volatile_store` or accessed memory-mapped hardware registers without declaring `uses /unsafe/mmio:rw`.",
		BadExample:  "pkg app\nfunc peek(p: *u32) -> u32 { return *p; }\n",
		GoodExample: "pkg app\nfunc peek(p: *u32) -> u32 uses /unsafe/mmio:ro { return *p; }\n",
		Remediation: "Declare `uses /unsafe/mmio:ro` or `uses /unsafe/mmio:rw` to isolate hardware register access in the capability row.",
	},
	{
		Code:        "KD4304",
		Category:    "unsafe",
		Severity:    "error",
		Title:       "Inline assembly without /unsafe/asm",
		Summary:     "A function emitted inline assembly without declaring `uses /unsafe/asm:ctl` (or `/unsafe`).",
		BadExample:  "pkg app\nfunc nop() {}\n",
		GoodExample: "pkg app\nfunc nop() uses /unsafe/asm:ctl {}\n",
		Remediation: "Declare `uses /unsafe/asm:ctl` on the function and keep inline assembly wrapped in minimal target-gated helpers.",
	},
	{
		Code:        "KD4305",
		Category:    "supply_chain",
		Severity:    "error",
		Title:       "Dependency capability, budget, or @shareable regression vs kuda.lock",
		Summary:     "A dependency widened its `uses` capability mode, expanded a `@budget(...)` limit, or dropped a public `@shareable` contract relative to the pinned `kuda.lock` envelope.",
		BadExample:  "pkg dep\nfunc read() uses /fs/data:rw {}\n",
		GoodExample: "pkg dep\nfunc read() uses /fs/data:ro {}\n",
		Remediation: "Inspect the capability diff printed by `kuda audit` / `--locked`, revert unexpected authority widening, or explicitly approve the change.",
	},
	{
		Code:        "KD4306",
		Category:    "supply_chain",
		Severity:    "error",
		Title:       "Unapproved /unsafe capability introduced in dependency",
		Summary:     "A dependency gained a new `/unsafe/*` capability row that was not approved in `kuda.lock`.",
		BadExample:  "pkg dep\nfunc raw() uses /unsafe/raw:rw {}\n",
		GoodExample: "pkg dep\nfunc safe() -> i64 { return 0; }\n",
		Remediation: "Audit the dependency's new `/unsafe/*` sites before approving the updated envelope in `kuda.lock`.",
	},
	{
		Code:        "KD4401",
		Category:    "security",
		Severity:    "error",
		Title:       "Constant-time timing side-channel violation",
		Summary:     "A `@constant_time` function (or code handling `secret*` / `@secret` tainted values) leaked secret data through a secret-dependent branch/loop condition (`if`, `switch`, `while`, `for`), a cache-timing table lookup index (`IndexGet`/`IndexSet`), or a variable-time division/modulo (`/` or `%`).",
		BadExample:  "pkg crypto\n@constant_time\nfunc pick(secret_cond: u32, a: u32, b: u32) -> u32 {\n    if secret_cond != 0 {\n        return a;\n    }\n    return b;\n}\n",
		GoodExample: "pkg crypto\n@constant_time\nfunc ct_select_u32(secret_mask: u32, a: u32, b: u32) -> u32 {\n    return (a & secret_mask) | (b & ~secret_mask);\n}\n",
		Remediation: "Replace secret-dependent branches, loop bounds, table indices, and `/` or `%` with branchless bitwise masks (`ct_select` / `std.pqc` primitives) and re-run `VerifyConstantTimeAfterOpt`.",
	},
	{
		Code:        "KD5001",
		Category:    "package",
		Severity:    "error",
		Title:       "Circular package import cycle",
		Summary:     "Two or more local packages or source modules form a directed import cycle, preventing deterministic topological compilation.",
		BadExample:  "pkg a\nimport b\nfunc fa() -> i32 { return b.fb(); }\n",
		GoodExample: "pkg a\nimport std.core\nfunc fa(x: i64) -> i64 { return core.ClampI64(x, 0, 10); }\n",
		Remediation: "Extract shared types or functions into a third lower-level package imported by both modules.",
	},
	{
		Code:        "KD5002",
		Category:    "package",
		Severity:    "error",
		Title:       "Unknown embedded module",
		Summary:     "A `std.*` or `x.*` import names a module that Kuda does not embed.",
		BadExample:  "pkg app\nimport std.quantum\n",
		GoodExample: "pkg app\nimport std.core\nfunc main() -> i64 { return core.ClampI64(5, 0, 10); }\n",
		Remediation: "Run `kuda doctor` to list the embedded modules. Use the correct namespace, such as `std.core` or `x.web`.",
	},
	{
		Code:        "KD5003",
		Category:    "package",
		Severity:    "error",
		Title:       "Imported package path not found or unsupported relative import",
		Summary:     "A module-rooted dotted import path or dependency declared in a source file or `kuda.toml` does not exist on disk, or used a disallowed quoted relative import (`\"./foo\"` / `\"../foo\"`).",
		BadExample:  "pkg app\nimport missing_pkg\n",
		GoodExample: "pkg app\nimport std.wire\nfunc ok() -> i32 { return 0 }\n",
		Remediation: "Use module-rooted dotted imports (for example `import myapp.storage` or `import std.wire`), check spelling, or add external dependencies under `[dependencies]` in `kuda.toml`.",
	},
	{
		Code:        "KD5004",
		Category:    "package",
		Severity:    "error",
		Title:       "Use of internal package outside allowed parent tree",
		Summary:     "A package path containing an `internal` directory segment may only be imported by packages rooted at the parent directory of that `internal/` segment.",
		BadExample:  "pkg outside\nimport myapp.internal.engine\n",
		GoodExample: "pkg myapp\nimport myapp.internal.engine\nfunc ok() -> i32 { return 0 }\n",
		Remediation: "Move the importing package beneath the parent directory of `internal/`, or expose a public wrapper package outside `internal/`.",
	},
	{
		Code:        "KD5005",
		Category:    "package",
		Severity:    "error",
		Title:       "Mixed package declarations in one directory",
		Summary:     "Kuda enforces one directory = one package. Two `.kd` files in the same directory declared different `pkg` names.",
		BadExample:  "pkg alpha\nfunc one() -> i32 { return 1 }\n",
		GoodExample: "pkg alpha\nfunc one() -> i32 { return 1 }\nfunc two() -> i32 { return 2 }\n",
		Remediation: "Give every `.kd` file in the same directory the same `pkg <name>` declaration, or move files for distinct packages into their own directories.",
	},
	{
		Code:        "KD5010",
		Category:    "package",
		Severity:    "error",
		Title:       "Lockfile verification failure",
		Summary:     "A `--locked` build detected a missing, unreadable, or tampered `kuda.lock` whose SHA-256 source/dependency digests do not match the current project.",
		BadExample:  "pkg app\n// editing util.kd without regenerating kuda.lock\n",
		GoodExample: "pkg app\nfunc ok() -> i32 { return 0; }\n",
		Remediation: "Inspect the modified files reported by the lockfile diff, revert unintended edits, or regenerate `kuda.lock` explicitly.",
	},
	{Code: "KD5011", Category: "package", Severity: "error", Title: "Duplicate workspace member name", Summary: "A Kuda workspace declares two member directories resolving to the same package name.", BadExample: "pkg shared\n// declared in two separate workspace member directories\n", GoodExample: "pkg shared_core\nfunc ok() -> i32 { return 0; }\n", Remediation: "Give every workspace member package a unique name in its `kuda.toml`."},
	{Code: "KD5014", Category: "package", Severity: "error", Title: "Module not found in local module cache", Summary: "A versioned module dependency in `kuda.toml` is missing from `$KUDA_MOD_CACHE` and has no `[replace]` override.", BadExample: "pkg app\nimport shimu.net.http\n", GoodExample: "pkg app\nfunc ok() -> i32 { return 0; }\n", Remediation: "Run `kuda run scripts/kuda_get.kd -- <module>@<version>` or add a `[replace]` entry."},
	{
		Code:        "KD6000",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Kuda Markup (.kdm) syntax error or duplicate component",
		Summary:     "The `.kdm` parser encountered unexpected markup, directive, or expression syntax, or a file declared two components with the same name.",
		BadExample:  "package app;\ncomponent Hero() {\n  <main><h1>Hi\n}\n",
		GoodExample: "package app;\ncomponent Hero() {\n  <main><h1>Hi</h1></main>\n}\n",
		Remediation: "Close every open tag, match directive braces cleanly, and give each component a unique name within the `.kdm` file.",
	},
	{
		Code:        "KD6001",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Raw HTML inline event attribute forbidden",
		Summary:     "A `.kdm` element used a raw HTML `on*` string attribute (such as `onclick=\"...\"` or `onerror=\"...\"`), which bypasses compile-time safety and enables XSS.",
		BadExample:  "package app;\ncomponent Bad() {\n  <button onclick=\"alert(1)\">Go</button>\n}\n",
		GoodExample: "package app;\n@island component Good(initial: i64) uses /dom/good:rw {\n  signal count: i64 = initial;\n  func bump() { count = count + 1; }\n  <button @click={bump}>{count}</button>\n}\n",
		Remediation: "Replace raw `on*=\"...\"` attributes with typed `@click={handler}`, `@input={handler}`, or `@submit={handler}` bindings inside an `@island` component.",
	},
	{
		Code:        "KD6002",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Dangerous raw HTML tag forbidden in .kdm",
		Summary:     "A `.kdm` component rendered a high-risk raw HTML element (`<script>`, `<object>`, `<embed>`, `<applet>`, `<base>`, `<iframe srcdoc=...>`, or `<meta http-equiv=\"refresh\">`).",
		BadExample:  "package app;\ncomponent Bad() {\n  <script>alert(1)</script>\n}\n",
		GoodExample: "package app;\ncomponent Good() {\n  <section><p>Safe static markup</p></section>\n}\n",
		Remediation: "Remove raw executable/embedding tags; express interactivity via capability-gated `@island` components compiled to freestanding WASM32.",
	},
	{
		Code:        "KD6003",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Unsafe URL scheme in .kdm attribute",
		Summary:     "A URL-bearing attribute (`href`, `src`, `action`, `formaction`, etc.) used a dangerous or obfuscated scheme such as `javascript:`, `vbscript:`, `data:text/html`, or whitespace/entity-smuggled variants.",
		BadExample:  "package app;\ncomponent Bad() {\n  <a href=\"javascript:alert(1)\">Click</a>\n}\n",
		GoodExample: "package app;\ncomponent Good() {\n  <Link href=\"/docs\" prefetch=\"hover\">Docs</Link>\n}\n",
		Remediation: "Use safe relative paths, `https://`, `http://`, or `mailto:` URLs; dynamic URLs are also fail-closed validated by `SafeURL` during SSR.",
	},
	{
		Code:        "KD6004",
		Category:    "kdm",
		Severity:    "warning",
		Title:       "Accessibility or @for key requirement in .kdm",
		Summary:     "A `.kdm` element omitted required accessibility metadata (`<img alt=\"...\">`, labeled `<button>`), or an `@for` loop omitted `key={...}` (an error inside interactive `@island` components and a warning in static components).",
		BadExample:  "package app;\ncomponent Bad() {\n  <img src=\"/hero.png\" />\n}\n",
		GoodExample: "package app;\ncomponent Good() {\n  <img src=\"/hero.png\" alt=\"Hero preview\" />\n}\n",
		Remediation: "Provide `alt` text on every `<img>`, text or `aria-label` on every `<button>`, and a stable `key={item.id}` on every `@for` loop.",
	},
	{
		Code:        "KD6005",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Unsafe or malformed CSS in .kdm <style>",
		Summary:     "A `.kdm` `<style>` block or inline `style` attribute contained forbidden directives or obfuscated payloads (`javascript:`, `expression(`, `@import`, `behavior:`, `</style>` breakouts, or unbalanced braces).",
		BadExample:  "package app;\ncomponent Bad() {\n  <style>.x { background: url(javascript:alert(1)); }</style>\n  <div class=\"x\">Hi</div>\n}\n",
		GoodExample: "package app;\ncomponent Good() {\n  <style>.x { color: #111827; padding: 12px; }</style>\n  <div class=\"x\">Hi</div>\n}\n",
		Remediation: "Keep component CSS strictly scoped inside `<style>` with balanced braces and safe property values free of `@import`, `expression(`, `behavior:`, or script URLs.",
	},
	{
		Code:        "KD6006",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Missing Plan 9 capability or invalid @island binding",
		Summary:     "An interactive `@island` component, typed `@event={handler}` binding, or inline handler accessed `/dom`, `/nav`, or `plan9.open(...)` without declaring a subsuming `uses` row (or used reactive state outside an `@island`).",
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
		BadExample:  "package app;\n@island component BadCounter() uses /dom/bad:rw {\n  signal count: i64 = 0;\n  @invariant(count >= 0 && count <= 2)\n  @ensures(count == old(count) + 1)\n  func inc() { count = count + 2; }\n  <button type=\"button\" @click={inc}>{count}</button>\n}\n",
		GoodExample: "package app;\n@island component SafeCounter() uses /dom/safe:rw {\n  signal count: i64 = 0;\n  @invariant(count >= 0 && count <= 2)\n  @eventually(count >= 0)\n  @requires(count < 2)\n  @ensures(count == old(count) + 1)\n  func inc() { count = count + 1; }\n  <button type=\"button\" @click={inc}>{count}</button>\n}\n",
		Remediation: "Inspect the reported counterexample trace or fairness lasso, add the missing state guard or transition, and keep `@fair(handler)` referencing declared handlers and `old(...)` strictly inside `@ensures(...)`.",
	},
	{
		Code:        "KD6009",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Invalid .kd module import or call in .kdm",
		Summary:     "A `.kdm` component failed to load an imported `.kd` module, called a missing or private `.kd` function, or mismatched the imported `.kd` function's argument count.",
		BadExample:  "package app\nimport \"./missing.kd\" as m\ncomponent Bad() {\n  <p>{m.score()}</p>\n}\n",
		GoodExample: "package app\ncomponent Ok(label: str) {\n  <p>{label}</p>\n}\n",
		Remediation: "Ensure the imported `.kd` file exists, export the target function with an uppercase leading letter, and match the declared parameter arity.",
	},
	{
		Code:        "KD6010",
		Category:    "kdm",
		Severity:    "error",
		Title:       "Invalid child component prop in .kdm",
		Summary:     "A parent `.kdm` component passed an unknown prop, wrong prop type, or omitted a required prop when rendering a child `.kdm` component.",
		BadExample:  "package app\ncomponent Card(title: str) {\n  <h2>{title}</h2>\n}\ncomponent Bad() {\n  <Card />\n}\n",
		GoodExample: "package app\ncomponent Card(title: str) {\n  <h2>{title}</h2>\n}\ncomponent Ok() {\n  <Card title=\"Board\" />\n}\n",
		Remediation: "Pass every required prop with a compatible type and remove unknown prop names.",
	},
	{
		Code:        "KD7001",
		Category:    "arch",
		Severity:    "error",
		Title:       "Coarse GPU boundary violation (per-iteration /gpu I/O)",
		Summary:     "Watch-Out #1 (`coarse-gpu-boundary`): `p9.*`/`plan9.*` I/O targeting `/gpu` ran inside a `for`/`while` loop (or in `std/gfx3d` / `std/sci/gpu_ml.go`), defeating batched command submission across the Plan 9 boundary.",
		BadExample:  "pkg app\nfunc draw_many(n: i64) -> i64 uses /gpu:ctl {\n  for i in 0..n {\n    p9.write(\"/gpu/cmd\", \"draw\");\n  }\n  return 0;\n}\n",
		GoodExample: "pkg app\nfunc submit_frame(cmd: str) -> i64 uses /gpu:ctl {\n  p9.write(\"/gpu/cmd\", cmd);\n  return 0;\n}\n",
		Remediation: "Batch per-draw or per-op commands into a `FrameGraph` or `GPUCommandEncoder` and submit once outside the loop.",
	},
	{
		Code:        "KD7002",
		Category:    "arch",
		Severity:    "error",
		Title:       "Coarse .kdm DOM patch violation",
		Summary:     "Watch-Out #2 (`coarse-kdm-dom-patches`): a compiled `.kdm` `@island` handler emitted more than one `p9_write`/`p9.write` call per dispatch (or emitted one inside a loop) targeting `/dom/<island>/patches`.",
		BadExample:  "// Inside a compiled @island handler:\n// p9_write(\"/dom/counter/patches\", patch1);\n// p9_write(\"/dom/counter/patches\", patch2);\n",
		GoodExample: "package app;\n@island component Counter() uses /dom/counter:rw {\n  signal count: i64 = 0;\n  @invariant(count >= 0)\n  func bump() { count = count + 1; }\n  <button type=\"button\" @click={bump}>{count}</button>\n}\n",
		Remediation: "Compute signal, derived, and FSM updates in WASM locals/globals and flush a single fused GSXM patch batch per dispatch.",
	},
	{
		Code:        "KD7003",
		Category:    "arch",
		Severity:    "error",
		Title:       "memfs or Plan 9 I/O inside pure code",
		Summary:     "Watch-Out #3 (`no-memfs-in-pure-algo`): a pure `.kd` function (no `uses`, not `test_*`, or `@grad`) called `memfs.*`/`p9.*`/`plan9.*` or mounted `memfs:...`, or a pure Go package (`ir`, `frontend`, `std/sci`, `std/turboquant`) / `selfhost/*.kd` referenced `memfs`.",
		BadExample:  "pkg app\n@grad\nfunc loss(x: f64) -> f64 {\n  let _fd = memfs.open(\"/tmp/x\");\n  return x * x;\n}\n",
		GoodExample: "pkg app\n@grad\nfunc loss(x: f64) -> f64 {\n  return x * x;\n}\n",
		Remediation: "Keep pure compiler passes, math libraries, and `@grad` functions strictly in memory; restrict `memfs` to testing, sandboxing, and `rfork` boundaries.",
	},
	{
		Code:        "KD7004",
		Category:    "arch",
		Severity:    "error",
		Title:       "Capability schema exceeds minimal 7-verb limits",
		Summary:     "Watch-Out #4 (`minimal-cap-schema`): a `cap` declaration exceeded Kuda's shallow Plan 9 tree limits (`> 16` entries, mount depth `> 3` segments, entry depth `> 3` or `mount+entry > 4`, or `> 1` `ctl` entry).",
		BadExample:  "pkg app\ncap TooBig at \"/a/b/c/d\" {\n  file \"ctl\": ctl str,\n  file \"ctl2\": ctl str,\n}\n",
		GoodExample: "pkg app\ncap KvStore at \"/kv\" {\n  file \"ctl\": ctl str,\n  file \"data\": rw str,\n}\n",
		Remediation: "Collapse bespoke endpoints into a shallow minimal 7-verb Plan 9 capability tree with at most one canonical `ctl` file.",
	},
	{
		Code:        "KD7010",
		Category:    "lint",
		Severity:    "warning",
		Title:       "Unused local variable",
		Summary:     "Rule `unused-local`: a local binding (not prefixed with `_`) is never read after initialization; plain assignment (`x = expr`) does not count as a read, while compound assignment (`x += expr`) does.",
		BadExample:  "pkg app\nfunc sum(a: i64, b: i64) -> i64 {\n  let dead = a;\n  return a + b;\n}\n",
		GoodExample: "pkg app\nfunc sum(a: i64, b: i64) -> i64 {\n  let total = a + b;\n  let _ignored = a;\n  return total;\n}\n",
		Remediation: "Remove the unused binding or prefix its name with `_` if it is intentionally discarded.",
	},
	{
		Code:        "KD7011",
		Category:    "lint",
		Severity:    "warning",
		Title:       "Dead branch or unreachable loop",
		Summary:     "Rule `dead-branch`: a constant boolean condition (`if true`, `if false`, or `while false`) leaves a branch or loop body unreachable.",
		BadExample:  "pkg app\nfunc pick(x: i64) -> i64 {\n  if false {\n    return 0;\n  }\n  return x;\n}\n",
		GoodExample: "pkg app\nfunc clamp_pos(x: i64) -> i64 {\n  if x < 0 {\n    return 0;\n  }\n  return x;\n}\n",
		Remediation: "Remove the dead loop/branch or replace the constant literal with the intended runtime condition.",
	},
	{
		Code:        "KD7012",
		Category:    "lint",
		Severity:    "warning",
		Title:       "Unbudgeted disk write in public function",
		Summary:     "Rule `unbudgeted-disk-write`: an exported function calls `fs.write_file` without declaring `@budget(disk_write = ...)` on the function or calling `disk.set_write_budget(...)`.",
		BadExample:  "pkg app\nfunc save(path: str, data: str) -> !usize uses /fs:rw {\n  return fs.write_file(path, data);\n}\n",
		GoodExample: "pkg app\n@budget(disk_write = 1MiB)\nfunc save(path: str, data: str) -> !usize uses /fs:rw {\n  return fs.write_file(path, data);\n}\n",
		Remediation: "Declare `@budget(disk_write = <size>)` on the function or call `disk.set_write_budget(<size>)` before writing.",
	},
	{
		Code:        "KD7013",
		Category:    "lint",
		Severity:    "warning",
		Title:       "Unverified .kdm @island component",
		Summary:     "Rule `unverified-kdm-island`: a `.kdm` `@island` declares one or more `signal` bindings without any `@invariant` or `@eventually` specification.",
		BadExample:  "package app;\n@island component Counter() uses /dom/counter:rw {\n  signal count: i64 = 0;\n  func bump() { count = count + 1; }\n  <button type=\"button\" @click={bump}>{count}</button>\n}\n",
		GoodExample: "package app;\n@island component Counter() uses /dom/counter:rw {\n  signal count: i64 = 0;\n  @invariant(count >= 0)\n  func bump() { count = count + 1; }\n  <button type=\"button\" @click={bump}>{count}</button>\n}\n",
		Remediation: "Add `@invariant(...)` or `@eventually(...)` properties so `kuda kdm verify` can prove safety and liveness for the island.",
	},
	{
		Code:        "KD7014",
		Category:    "lint",
		Severity:    "warning",
		Title:       "Unused import or imported item",
		Summary:     "Rule `unused-import`: an imported module qualifier or named item in `import path.{item}` is never referenced in the `.kd` file.",
		BadExample:  "pkg app\nimport std.math.{sqrt}\nfunc id(x: i64) -> i64 {\n  return x;\n}\n",
		GoodExample: "pkg app\nfunc id(x: i64) -> i64 {\n  return x;\n}\n",
		Remediation: "Remove the unused import declaration or unused item from the import list.",
	},
	{
		Code:        "KD8001",
		Category:    "miri",
		Severity:    "error",
		Title:       "Undefined behavior detected by kuda miri",
		Summary:     "The strict Typed MIR interpreter detected uninitialized memory read, out-of-bounds access, dangling arena reference, shift/integer overflow, division by zero, or an invalid enum discriminant.",
		BadExample:  "pkg app\nfunc div0(x: i64) -> i64 { return x / 0; }\n",
		GoodExample: "pkg app\nfunc safe_div(x: i64, d: i64) -> i64 {\n    if d == 0 {\n        return 0;\n    }\n    return x / d;\n}\n",
		Remediation: "Fix the offending operation or guard bounds, initialization, lifetimes, and divisors before executing.",
	},
	{
		Code:        "KD8002",
		Category:    "miri",
		Severity:    "error",
		Title:       "Pointer provenance or aliasing violation in /unsafe/raw",
		Summary:     "The strict Typed MIR interpreter detected a stacked-borrows-lite aliasing conflict, out-of-object pointer arithmetic, or forged provenance on an `/unsafe/raw` access.",
		BadExample:  "pkg app\nfunc alias_bad(a: *mut i64, b: *mut i64) uses /unsafe/raw:rw {\n    *a = 1;\n    *b = 2;\n}\n",
		GoodExample: "pkg app\nfunc disjoint(a: &mut i64, b: &mut i64) {\n    *a = 1;\n    *b = 2;\n}\n",
		Remediation: "Preserve disjoint mutable ownership and derive pointers only from their originating allocation.",
	},
	{
		Code:        "KD8003",
		Category:    "freestanding",
		Severity:    "error",
		Title:       "Freestanding call-graph stack budget exceeded or unbounded recursion",
		Summary:     "Static worst-case stack analysis for `@budget(stack = ...)` or `--profile freestanding` exceeded the declared stack ceiling or hit recursion without `@stack_bound`.",
		BadExample:  "pkg app\n@budget(stack = 4KiB)\nfunc rec(n: i64) -> i64 { return rec(n + 1); }\n",
		GoodExample: "pkg app\n@budget(stack = 4KiB)\nfunc iter_sum(n: i64) -> i64 {\n    var s: i64 = 0;\n    for i in 0..n {\n        s += i;\n    }\n    return s;\n}\n",
		Remediation: "Convert unbounded recursion to iteration, reduce frame-local buffer sizes, or raise the declared `@budget(stack = ...)` ceiling.",
	},
	{
		Code:        "KD8004",
		Category:    "dst",
		Severity:    "error",
		Title:       "Deterministic simulation testing (DST) invariant failure",
		Summary:     "`kuda test --sim` discovered an invariant or contract failure under injected `/clock`, `/fs`, or `/net` faults and emitted a minimal `kdv1_` replay token.",
		BadExample:  "pkg app\nfunc write_unflushed() uses /fs:rw {}\n",
		GoodExample: "pkg app\nfunc write_safe() uses /fs:rw {}\n",
		Remediation: "Replay the minimal `kdv1_` token with `kuda test --sim --replay=...` to isolate and fix the fault-handling bug.",
	},
	{
		Code:        "KD8005",
		Category:    "budget",
		Severity:    "error",
		Title:       "Loop-fuel WCET @budget(steps = N) exceeded or unproven",
		Summary:     "Static loop-bound analysis could not prove termination within `@budget(steps = N)`, or dynamic fuel metering exhausted the allotted step budget.",
		BadExample:  "pkg app\n@budget(steps = 100)\nfunc spin(mut x: i64) { while x > 0 { x += 1; } }\n",
		GoodExample: "pkg app\n@budget(steps = 100)\nfunc bounded(n: i64) -> i64 {\n    var s: i64 = 0;\n    for i in 0..10 {\n        s += i;\n    }\n    return s;\n}\n",
		Remediation: "Bound loop trip counts explicitly or raise `@budget(steps = N)` to cover the proven worst-case path.",
	},
	{
		Code:        "KD8006",
		Category:    "opt_cert",
		Severity:    "error",
		Title:       "Optimizer equivalence certificate mismatch",
		Summary:     "Differential MIR validation detected divergent output between the unoptimized and optimized module when building `.kdreceipt.json`'s `opt_equiv_sha256` certificate.",
		BadExample:  "pkg app\nfunc compute(x: i64) -> i64 { return x + 1; }\n",
		GoodExample: "pkg app\nfunc compute(x: i64) -> i64 { return x + 1; }\n",
		Remediation: "Disable the offending optimization pass with `--no-mir-opt` and file a minimal reproducer for the optimizer divergence.",
	},
	{
		Code:        "KD8101",
		Category:    "durability",
		Severity:    "error",
		Title:       "Durable replay divergence",
		Summary:     "A run, step, or occurrence differs from the replay log. Replay stops before external dispatch with exit code 81.",
		BadExample:  "pkg app\n@step(\"renamed\")\nfunc Load() {}\n",
		GoodExample: "pkg app\n@step(\"load-input\")\nfunc Load() {}\n",
		Remediation: "Restore the recorded step keys and order or start a new run.",
	},
	{
		Code:        "KD8102",
		Category:    "task",
		Severity:    "error",
		Title:       "Non-serializable @task capture",
		Summary:     "A bounded @wire record cannot contain pointers, slices, references, strings, channels, arenas or ordinary structs, even through aliases.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: str }\n@task\nfunc Run(x: Input) {}\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run(x: Input) {}\n",
		Remediation: "Replace borrowed data with fixed arrays or bounded @wire fields.",
	},
	{
		Code:        "KD8103",
		Category:    "task",
		Severity:    "error",
		Title:       "Illegal linear capture or transfer in @task",
		Summary:     "Linear values cannot cross the task boundary. The ownership checks in KD3102 still apply.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: Fid }\n@task\nfunc Run(x: Input) {}\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run(x: Input) {}\n",
		Remediation: "Consume the resource to produce a transferable descriptor before capture.",
	},
	{
		Code:        "KD8104",
		Category:    "task",
		Severity:    "error",
		Title:       "Task capability escalation",
		Summary:     "The entry requirements must fit both the task request and the parent grant.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: u32 }\nfunc Read() uses /fs:ro {}\n@task\nfunc Run(x: Input) { Read(); }\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\nfunc Read() uses /fs:ro {}\n@task\nfunc Run(x: Input) uses /fs:ro { Read(); }\n",
		Remediation: "Declare the required uses and check that the parent grants them.",
	},
	{
		Code:        "KD8105",
		Category:    "task",
		Severity:    "error",
		Title:       "Unsupported @task entry or unresolved layout",
		Summary:     "A task needs a concrete, non-generic function with one @wire environment parameter and a bounded, trivially copyable result or void.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run() {}\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run(x: Input) {}\n",
		Remediation: "Use one concrete @wire parameter and resolve all field and result layouts.",
	},
	{
		Code:        "KD8106",
		Category:    "task",
		Severity:    "error",
		Title:       "Task environment exceeds the KDT1 inline limit",
		Summary:     "The 152-byte header leaves 65,384 bytes for the environment in a 65,536-byte record.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: [65385]u8 }\n@task\nfunc Run(x: Input) {}\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run(x: Input) {}\n",
		Remediation: "Reduce the environment to at most 65,384 bytes.",
	},
	{
		Code:        "KD8107",
		Category:    "task",
		Severity:    "error",
		Title:       "Unprovable @task budget containment",
		Summary:     "MaxThreads must be at least 1 and TimeoutMillis must be positive. Each resolved limit must fit the static parent ceiling.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: u32 }\n@budget(threads = 0)\n@task\nfunc Run(x: Input) {}\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\n@budget(threads = 1, timeout = 1000)\n@task\nfunc Run(x: Input) {}\n",
		Remediation: "Use positive thread and timeout limits and keep all limits within the parent budget.",
	},
	{
		Code:        "KD8108",
		Category:    "task",
		Severity:    "error",
		Title:       "Capability dictionary exceeds 64-bit UsesMask capacity",
		Summary:     "KDT1 ABI v1 allows at most 64 distinct capability classes across all tasks.",
		BadExample:  "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run(x: Input) uses /c0:ro, /c1:ro, /c2:ro, /c3:ro, /c4:ro, /c5:ro, /c6:ro, /c7:ro, /c8:ro, /c9:ro, /c10:ro, /c11:ro, /c12:ro, /c13:ro, /c14:ro, /c15:ro, /c16:ro, /c17:ro, /c18:ro, /c19:ro, /c20:ro, /c21:ro, /c22:ro, /c23:ro, /c24:ro, /c25:ro, /c26:ro, /c27:ro, /c28:ro, /c29:ro, /c30:ro, /c31:ro, /c32:ro, /c33:ro, /c34:ro, /c35:ro, /c36:ro, /c37:ro, /c38:ro, /c39:ro, /c40:ro, /c41:ro, /c42:ro, /c43:ro, /c44:ro, /c45:ro, /c46:ro, /c47:ro, /c48:ro, /c49:ro, /c50:ro, /c51:ro, /c52:ro, /c53:ro, /c54:ro, /c55:ro, /c56:ro, /c57:ro, /c58:ro, /c59:ro, /c60:ro, /c61:ro, /c62:ro, /c63:ro, /c64:ro {}\n",
		GoodExample: "pkg app\n@wire\nstruct Input { id: u32 }\n@task\nfunc Run(x: Input) uses /c0:ro {}\n",
		Remediation: "Remove unused capability requests or split tasks across modules.",
	},
	{
		Code:        "KD8201",
		Category:    "testing",
		Severity:    "error",
		Title:       "Invalid test declaration or discovery",
		Summary:     "The runner cannot identify a test or found two cases with the same name.",
		BadExample:  "pkg app\nunit Add {}\n",
		GoodExample: "pkg app\nunit \"addition\" {}\n",
		Remediation: "Give each case a distinct literal description.",
	},
	{
		Code:        "KD8202",
		Category:    "testing",
		Severity:    "error",
		Title:       "Invalid assertion or matcher",
		Summary:     "The actual value does not match the expected type or matcher signature.",
		BadExample:  "pkg app\ntest T { expect 1 == true; }\n",
		GoodExample: "pkg app\ntest T { expect 1 == 1; }\n",
		Remediation: "Check the operand types and pass the arguments the matcher requires.",
	},
	{
		Code:        "KD8203",
		Category:    "testing",
		Severity:    "error",
		Title:       "Invalid fixture, factory, or double",
		Summary:     "A fixture has an invalid definition or lifetime.",
		BadExample:  "pkg app\nunit \"counter\" { before all { var n = 0; } }\n",
		GoodExample: "pkg app\nunit \"counter\" { before each { var n = 0; } }\n",
		Remediation: "Create mutable state in a setup hook for each case.",
	},
	{
		Code:        "KD8204",
		Category:    "testing",
		Severity:    "error",
		Title:       "Invalid capability substitution",
		Summary:     "A replacement requests access outside the declared capabilities.",
		BadExample:  "pkg app\nintegration \"read\" uses /fs:bad {}\n",
		GoodExample: "pkg app\nintegration \"read\" uses /fs:ro {}\n",
		Remediation: "Declare the required path and restrict access to the modes the test needs.",
	},
	{
		Code:        "KD8205",
		Category:    "testing",
		Severity:    "error",
		Title:       "Invalid generator, corpus, or replay",
		Summary:     "A generated input or saved example does not fit the property parameters.",
		BadExample:  "pkg app\nproperty \"sign\" (n: bool) { expect n > 0; }\n",
		GoodExample: "pkg app\nproperty \"identity\" (n: i64) { expect n == n; }\n",
		Remediation: "Match input types to the parameters and replay the saved example.",
	},
	{
		Code:        "KD8206",
		Category:    "testing",
		Severity:    "error",
		Title:       "Execution resource or budget failure",
		Summary:     "The test exhausted its time, memory or step limit.",
		BadExample:  "pkg app\ntest T { while true {} }\n",
		GoodExample: "pkg app\ntest T { for i in 0..3 { verify.invariant(i < 3, \"bound\"); } }\n",
		Remediation: "Bound the work in each case and check the configured limit.",
	},
	{
		Code:        "KD8207",
		Category:    "testing",
		Severity:    "error",
		Title:       "Invalid snapshot or comparison artifact",
		Summary:     "A saved result is missing, unreadable or incompatible with the current comparison.",
		BadExample:  "pkg app\ntest T { expect LoadMissingSnapshot(); }\n",
		GoodExample: "pkg app\ntest T { expect \"ok\" == \"ok\"; }\n",
		Remediation: "Check the saved result and regenerate it only after reviewing the change.",
	},
	{
		Code:        "KD8208",
		Category:    "testing",
		Severity:    "error",
		Title:       "Silent-drop contract violation",
		Summary:     "A compiler stage encountered a test node it cannot process.",
		BadExample:  "pkg app\nunit \"case\" { unknown \"step\" {} }\n",
		GoodExample: "pkg app\nunit \"case\" { then \"step\" { expect true; } }\n",
		Remediation: "Report the unsupported node with a small example and stop compilation.",
	},
	{
		Code:        "KD8210",
		Category:    "testing",
		Severity:    "error",
		Title:       "Uncovered meaningful source bytes",
		Summary:     "The syntax tree leaves source text outside every token and comment.",
		BadExample:  "pkg app\ntest T {} ???\n",
		GoodExample: "pkg app\ntest T {} // complete\n",
		Remediation: "Inspect the reported byte range and the preceding delimiter.",
	},
	{
		Code:        "KD8211",
		Category:    "testing",
		Severity:    "error",
		Title:       "Semantic preservation failure",
		Summary:     "An assertion disappeared during translation without a recorded reason.",
		BadExample:  "pkg app\ntest T { expect true; reject false; }\n",
		GoodExample: "pkg app\ntest T { expect true; reject false; }\n",
		Remediation: "Trace its source ID and retain the check or record why it was removed.",
	},
	{
		Code:        "KD8212",
		Category:    "testing",
		Severity:    "error",
		Title:       "Test inventory mismatch",
		Summary:     "The expected and recorded test identities disagree.",
		BadExample:  "pkg app\nunit \"a\" {} unit \"a\" {}\n",
		GoodExample: "pkg app\nunit \"a\" {} unit \"b\" {}\n",
		Remediation: "Compare the discovered, selected and executed IDs for missing or repeated entries.",
	},
	{
		Code:        "KD8213",
		Category:    "tooling",
		Severity:    "error",
		Title:       "Stale snapshot targeted by tooling operation",
		Summary:     "An edit, CodeLens, or command targets a snapshot that a newer document version has superseded. The server rejects the operation to protect current edits.",
		BadExample:  "pkg app\n// Apply an edit from snap-2 after opening snap-3.\nfunc count() -> i64 { return 3; }\n",
		GoodExample: "pkg app\n// Request the edit again against snap-3.\nfunc count() -> i64 { return 3; }\n",
		Remediation: "Refresh the document and request a new edit, CodeLens, or command against the current snapshot.",
	},
	{
		Code:        "KD8214",
		Category:    "tooling",
		Severity:    "warning",
		Title:       "Tooling capability unavailable or incompatible",
		Summary:     "The client, server, or workspace cannot support a requested feature. This warning appears only in kuda lsp --probe and tooling reports.",
		BadExample:  "pkg app\n// Request full semantic tokens from a client with only range support.\nfunc count() -> i64 { return 3; }\n",
		GoodExample: "pkg app\n// Enable full semantic tokens in the client.\nfunc count() -> i64 { return 3; }\n",
		Remediation: "Check the reported capability, enable compatible client settings or open a valid workspace, then run kuda lsp --probe again.",
	},
	{
		Code:        "KD2410",
		Category:    "type",
		Severity:    "error",
		Title:       "Unsupported portable SIMD vector or mask shape",
		Summary:     "Vec<T, N> supports only i8, u8, i16, u16, i32, u32, i64, u64, f32, and f64 with lane counts 2, 4, 8, 16, 32, or 64 and total width at most 64 bytes. Mask<N> supports the same lane counts.",
		BadExample:  "pkg app\nfunc bad(v: Vec<f64, 16>) -> f64 { return simd.reduce_add(v); }\n",
		GoodExample: "pkg app\nfunc ok(v: Vec<f32, 8>) -> f32 { return simd.reduce_add(v); }\n",
		Remediation: "Choose a supported scalar element type and lane count so sizeof(T) * N <= 64.",
	},
	{
		Code:        "KD2411",
		Category:    "type",
		Severity:    "error",
		Title:       "Incompatible portable SIMD operands, mask, or index shape",
		Summary:     "A portable SIMD operation received operands with mismatched vector types, wrong mask width, wrong index array shape, or an immutable destination slice.",
		BadExample:  "pkg app\nfunc bad(a: Vec<f32, 4>, b: Vec<f32, 8>) -> Vec<f32, 4> { return a + b; }\n",
		GoodExample: "pkg app\nfunc ok(a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return a + b; }\n",
		Remediation: "Match operand element types, lane counts, Mask<N> widths, and [N]u32 index arrays.",
	},
	{
		Code:        "KD2412",
		Category:    "type",
		Severity:    "error",
		Title:       "Non-constant or out-of-range SIMD shuffle index",
		Summary:     "simd.shuffle requires a compile-time [N]u8 array literal whose lane indices lie strictly within [0, 2*N).",
		BadExample:  "pkg app\nfunc bad(a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return simd.shuffle(a, b, [0u8, 1u8, 2u8, 9u8]); }\n",
		GoodExample: "pkg app\nfunc ok(a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return simd.shuffle(a, b, [3u8, 2u8, 1u8, 0u8]); }\n",
		Remediation: "Supply N constant integer indices in [0, 2*N).",
	},
	{
		Code:        "KD2413",
		Category:    "type",
		Severity:    "error",
		Title:       "Unsupported SIMD saturating or reduction operation",
		Summary:     "Saturating arithmetic (sat_add, sat_sub, sat_mul) applies only to integer Vec<T, N> types, and horizontal reductions require a Vec<T, N> operand.",
		BadExample:  "pkg app\nfunc bad(a: Vec<f32, 4>, b: Vec<f32, 4>) -> Vec<f32, 4> { return simd.sat_add(a, b); }\n",
		GoodExample: "pkg app\nfunc ok(a: Vec<u8, 16>, b: Vec<u8, 16>) -> Vec<u8, 16> { return simd.sat_add(a, b); }\n",
		Remediation: "Use integer vectors for saturating ops and Vec<T, N> for reductions.",
	},
	{
		Code:        "KD2414",
		Category:    "type",
		Severity:    "error",
		Title:       "Requested SIMD CPU feature unavailable for target",
		Summary:     "The explicitly requested --simd feature is not supported on the selected compilation target.",
		BadExample:  "pkg app\nfunc main() -> i32 { return 0; }\n",
		GoodExample: "pkg app\nfunc main() -> i32 { return 0; }\n",
		Remediation: "Pass --simd=auto, --simd=scalar, or a feature matching the target (avx2/neon for bin/gopkg/native, simd128 for wasm32/js).",
	},
	{
		Code:        "KD9000",
		Category:    "backend",
		Severity:    "error",
		Title:       "C23 / ftlc backend diagnostic",
		Summary:     "Fallback diagnostic code assigned when `ftlc` reports a backend compile, optimization, or linking diagnostic without a more specific Kuda error code.",
		BadExample:  "pkg app\nextern \"c\" func nonexistent_sym() -> i32;\nfunc main() -> i32 { return nonexistent_sym(); }\n",
		GoodExample: "pkg app\nfunc main() -> i32 { return 0; }\n",
		Remediation: "Inspect the attached `ftlc` message, notes, and `#line`-mapped source location to resolve the backend error.",
	},
}
