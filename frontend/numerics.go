package frontend

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func (c *checker) numericArgs(ex *CallExpr, ctx *fnCheckCtx, name string, sig ir.NumericSignature, start int) ir.Type {
	if len(ex.Args) != len(sig.Args) {
		c.errf(ex.Pos, "KD2040", "", "%s expects %d arguments, got %d", name, len(sig.Args), len(ex.Args))
	}
	for i := start; i < len(ex.Args) && i < len(sig.Args); i++ {
		a := ex.Args[i]
		want := sig.Args[i]
		if got := c.checkExpr(a, ctx, want); !want.Equal(got) {
			c.errf(a.ExprPos(), "KD2004", "", "argument %d of %s expects %s, got %s", i+1, name, want, got)
		}
	}
	return sig.Result
}

// Lower composite operations to ordinary typed functions. Each argument is
// evaluated once, and all targets use the same overflow and rounding rules.
func (l *lowerer) numericCall(op string, args []ir.Expr, result ir.Type) ir.Expr {
	t := args[0].Type()
	name := "__kd_num_" + t.String() + "_" + op
	if l.numeric == nil {
		l.numeric = map[string]string{}
	}
	if _, ok := l.numeric[name]; !ok {
		params := make([]string, len(args))
		for i, a := range args {
			params[i] = []string{"x", "y", "z"}[i] + ": " + a.Type().String()
		}
		size, _, _ := ir.TypeSizeAlign(t, l.cf.PtrSize, nil, nil)
		var body string
		if t.IsInteger() {
			body = integerBody(op, t, int(size)*8)
		} else {
			body = floatBody(op, t)
		}
		l.numeric[name] = fmt.Sprintf("func %s(%s) -> %s {\n%s\n}\n", name, strings.Join(params, ", "), result, body)
		if pair := ir.NumericPair(result.Name); pair != nil {
			l.numeric[name] = fmt.Sprintf("struct %s { %s: %s, %s: %s }\n", pair.Name, pair.Fields[0].Name, pair.Fields[0].Type, pair.Fields[1].Name, pair.Fields[1].Type) + l.numeric[name]
		}
	}
	return &ir.Call{FuncName: name, Args: args, Ty: result, NumericOp: op}
}

func (l *lowerer) linkNumeric() error {
	if len(l.numeric) == 0 {
		return nil
	}
	names := make([]string, 0, len(l.numeric))
	for name := range l.numeric {
		names = append(names, name)
	}
	sort.Strings(names)
	var src strings.Builder
	src.WriteString("pkg numeric\n")
	for _, name := range names {
		if l.mod.FuncByName(name) != nil {
			return fmt.Errorf("reserved numeric helper %s", name)
		}
		src.WriteString(l.numeric[name])
	}
	helpers, _, err := Compile("numeric.kd", []byte(src.String()), WithPtrSize(l.cf.PtrSize))
	if err != nil {
		return fmt.Errorf("numeric lowering: %w", err)
	}
	l.mod.Funcs = append(l.mod.Funcs, helpers.Funcs...)
	return nil
}

func integerBody(op string, t ir.Type, width int) string {
	pointer := t.Kind == ir.TypeUsize || t.Kind == ir.TypeIsize
	mask := uint64(1)<<width - 1
	sign := uint64(1) << (width - 1)
	replace := strings.NewReplacer("TYPE", t.String(), "MASK", fmt.Sprintf("%du64", mask), "SIGN", fmt.Sprintf("%du64", sign), "LAST", fmt.Sprintf("%du64", width-1), "WIDTH", fmt.Sprintf("%du64", width))
	a := "let a = (x as u64) & MASK\n"
	ab := a + "let b = (y as u64) & MASK\n"
	var body string
	switch op {
	case "from_le", "to_le":
		body = "return x"
	case "swap_bytes", "from_be", "to_be":
		body = `var v = (x as u64) & MASK
var r = 0u64
var n = WIDTH
while n > 0u64 {
    r = (r << 8u64) | (v & 255u64)
    v = v >> 8u64
    n = n - 8u64
}
return r as TYPE`
	case "rotate_left", "rotate_right":
		if op == "rotate_right" {
			a += "let n = (0u64 - (y as u64)) & LAST\n"
		} else {
			a += "let n = (y as u64) & LAST\n"
		}
		body = a + "return ((a << n) | (a >> ((0u64 - n) & LAST))) as TYPE"
	case "leading_zeros", "trailing_zeros", "count_ones":
		body = "var v = (x as u64) & MASK\nvar n = 0u32\n"
		switch op {
		case "count_ones":
			body += "while v != 0u64 { v = v & (v - 1u64); n = n + 1u32 }"
		case "leading_zeros":
			body += "while (v & SIGN) == 0u64 && (n as u64) < WIDTH { v = v << 1u64; n = n + 1u32 }"
		case "trailing_zeros":
			body += "while (v & 1u64) == 0u64 && (n as u64) < WIDTH { v = v >> 1u64; n = n + 1u32 }"
		}
		body += "\nreturn n"
	case "wrapping_neg":
		body = a + "return (0u64 - a) as TYPE"
	case "mul_high", "widening_mul":
		body = ab + highProduct
		if pointer {
			body += "if WIDTH == 32u64 { hi = (a*b) >> 32u64 }\n"
		} else if width < 64 {
			body = ab + "var hi = (a * b) >> WIDTH\n"
		}
		if t.IsSigned() {
			body += "if (a & SIGN) != 0u64 { hi = hi - b }\nif (b & SIGN) != 0u64 { hi = hi - a }\n"
		}
		if op == "mul_high" {
			body += "return hi as TYPE"
		} else {
			body += "return __kd_widening_mul_TYPE.{low: (a*b) as TYPE, high: hi as TYPE}"
		}
	case "carrying_add":
		body = ab + `let sum = (a+b) & MASK
var r = sum
if z { r = (sum + 1u64) & MASK }
return __kd_carrying_add_TYPE.{value: r as TYPE, carry: sum < a || r < sum}`
	case "borrowing_sub":
		body = ab + `let diff = (a-b) & MASK
var r = diff
if z { r = (diff - 1u64) & MASK }
return __kd_borrowing_sub_TYPE.{value: r as TYPE, borrow: a < b || r > diff}`
	default:
		kind := op[strings.LastIndex(op, "_")+1:]
		symbol := map[string]string{"add": "+", "sub": "-", "mul": "*"}[kind]
		body = ab + "let r = (a " + symbol + " b) & MASK\n"

		if strings.HasPrefix(op, "checked_") || strings.HasPrefix(op, "saturating_") {
			overflow := map[string]string{"add": "r < a", "sub": "a < b", "mul": "b != 0u64 && a > MASK / b"}[kind]
			limit := "return MASK as TYPE"
			if kind == "sub" {
				limit = "return 0"
			}
			if t.IsSigned() {
				limit = "if (a & SIGN) != 0u64 { return -((SIGN - 1u64) as TYPE) - 1 } return (SIGN - 1u64) as TYPE"
				switch kind {
				case "add":
					overflow = "((a ^ r) & (b ^ r) & SIGN) != 0u64"
				case "sub":
					overflow = "((a ^ b) & (a ^ r) & SIGN) != 0u64"
				case "mul":
					body += `var ax = a
var ay = b
if (a & SIGN) != 0u64 { ax = (0u64 - a) & MASK }
if (b & SIGN) != 0u64 { ay = (0u64 - b) & MASK }
var bound = SIGN - 1u64
if ((a ^ b) & SIGN) != 0u64 { bound = SIGN }
`
					overflow = "ay != 0u64 && ax > bound / ay"
					limit = "return bound as TYPE"
				}
			}
			if strings.HasPrefix(op, "checked_") {
				limit = "fail 1"
			}
			body += "if " + overflow + " { " + limit + " }\n"
		}
		body += "return r as TYPE"
	}
	// A module can be emitted for both 32- and 64-bit targets. Compute
	// the pointer mask in the target integer type, before widening to u64.
	if pointer && strings.Contains(body, "MASK") {
		prefix := "let word = x as usize\nlet mask = (word | (~word)) as u64\n"
		if strings.Contains(body, "WIDTH") || strings.Contains(body, "LAST") {
			prefix += "var width = 64u64\nif mask == 4294967295u64 { width = 32u64 }\n"
		}
		body = prefix + strings.NewReplacer("MASK", "mask", "SIGN", "(mask ^ (mask >> 1u64))", "WIDTH", "width", "LAST", "(width - 1u64)").Replace(body)
	}

	return replace.Replace(body)
}

// Multiply four 32-bit limbs without requiring a native 128-bit type.
const highProduct = `let al = a & 4294967295u64
let bl = b & 4294967295u64
let ah = a >> 32u64
let bh = b >> 32u64
let mid = ah * bl + ((al * bl) >> 32u64)
var hi = ah * bh + (mid >> 32u64) + (((mid & 4294967295u64) + al * bh) >> 32u64)
`

func floatBody(op string, t ir.Type) string {
	frac, bias := 52, 1023
	if t.Kind == ir.TypeF32 {
		frac, bias = 23, 127
	}
	word := "u" + t.String()[1:]
	replace := strings.NewReplacer("BITS", "math."+t.String()+"_bits", "FROM", "math."+t.String()+"_from_bits", "WORD", word,
		"SIGN", fmt.Sprintf("%du64", uint64(bias+1)<<(frac+1)), "INF", fmt.Sprintf("%du64", uint64(2*bias+1)<<frac),
		"ONE", fmt.Sprintf("%du64", uint64(1)<<frac), "FRAC", fmt.Sprintf("%du64", frac), "BIAS", fmt.Sprintf("%di32", bias), "SHIFT", fmt.Sprintf("%du64", 62-frac))
	var body string
	switch op {
	case "f32_exp2_approx":
		return exp2ApproxBody
	case "f32_exp_approx":
		return expApproxBody
	case "copysign":
		body = `return FROM((((BITS(x) as u64) & (SIGN - 1u64)) | ((BITS(y) as u64) & SIGN)) as WORD)`
	case "min", "max":
		cmp, bit := "<", "|"
		if op == "max" {
			cmp, bit = ">", "&"
		}
		body = "if x != x || x " + cmp + " y { return x }\nif x == y { return FROM(BITS(x) " + bit + " BITS(y)) }\nreturn y"
	case "hypot":
		body = `var a = math.abs(x)
var b = math.abs(y)
if (BITS(a) as u64) == INF { return a }
if (BITS(b) as u64) == INF { return b }
if b > a { let tmp = a; a = b; b = tmp }
if b == 0.0 { return a }
let q = b / a
return a * math.sqrt(1.0 + q * q)`
	case "fma":
		body = fusedBody
	default:
		body = `let raw = BITS(x) as u64
let mag = raw & (SIGN - 1u64)
let exp = ((mag >> FRAC) as i32) - BIAS
if exp >= (FRAC as i32) || mag == 0u64 { return x }
var unit = ONE
var whole = 0u64
if exp >= 0i32 {
    unit = ONE >> (exp as u64)
    whole = mag & (0u64 - unit)
}
let base = FROM(((raw & SIGN) | whole) as WORD)
`
		if op != "trunc" {
			body += `let delta = math.abs(x - base)
`
		}
		switch op {
		case "floor":
			body += "if x < 0.0 && delta != 0.0 { return base - 1.0 }\n"
		case "ceil":
			body += "if x > 0.0 && delta != 0.0 { return base + 1.0 }\n"
		case "round", "round_even":
			cond := "delta >= 0.5"
			if op == "round_even" {
				cond = "delta > 0.5 || (delta == 0.5 && (whole & unit) != 0u64)"
			}
			body += "if " + cond + " { if x < 0.0 { return base - 1.0 } return base + 1.0 }\n"
		}
		body += "return base"
	}
	return replace.Replace(body)
}

// Reduce to |r| <= ln(2)/2. Nine Taylor terms after the constant
// leave an absolute remainder below 1e-11 over this interval. Construct
// the power of two in f64 so the final cast handles f32 subnormals.
const exp2ApproxBody = `
if x != x { return x }
if x >= 128.0f32 { return math.f32_from_bits(2139095040u32) }
if x <= -150.0f32 { return 0.0f32 }
let exponent = x as f64
` + powerOfTwoBody

const expApproxBody = `
if x != x { return x }
if x >= 89.0f32 { return math.f32_from_bits(2139095040u32) }
if x <= -104.0f32 { return 0.0f32 }
let exponent = (x as f64) * 1.4426950408889634
` + powerOfTwoBody

const powerOfTwoBody = `
var n = exponent as i32
let delta = exponent - (n as f64)
if delta > 0.5 { n = n + 1i32 }
if delta < -0.5 { n = n - 1i32 }
let r = (exponent - (n as f64)) * 0.6931471805599453
var p = 1.0 / 362880.0
p = 1.0 / 40320.0 + r * p
p = 1.0 / 5040.0 + r * p
p = 1.0 / 720.0 + r * p
p = 1.0 / 120.0 + r * p
p = 1.0 / 24.0 + r * p
p = 1.0 / 6.0 + r * p
p = 0.5 + r * p
p = 1.0 + r * p
let scale = math.f64_from_bits(((n + 1023i32) as u64) << 52u64)
return (scale * (1.0 + r * p)) as f32
`

// Keep the exact product in two words with the leading bit at position
// 126. Alignment folds discarded bits into a sticky bit. Round just once,
// after cancellation and adjustment for gradual underflow.
const fusedBody = `
let bx = BITS(x) as u64
let by = BITS(y) as u64
let bz = BITS(z) as u64
if x == 0.0 || y == 0.0 || (bx & INF) == INF || (by & INF) == INF { return x*y + z }
if (bz & INF) == INF { return z }
if z == 0.0 { return x*y }
var ex = ((bx & INF) >> FRAC) as i32
var ey = ((by & INF) >> FRAC) as i32
var ez = ((bz & INF) >> FRAC) as i32
var mx = (bx & (ONE - 1u64)) | ONE
var my = (by & (ONE - 1u64)) | ONE
var mz = (bz & (ONE - 1u64)) | ONE
if ex == 0i32 { mx = mx - ONE; ex = 1i32 }
if ey == 0i32 { my = my - ONE; ey = 1i32 }
if ez == 0i32 { mz = mz - ONE; ez = 1i32 }
while mx < ONE { mx = mx << 1u64; ex = ex - 1i32 }
while my < ONE { my = my << 1u64; ey = ey - 1i32 }
while mz < ONE { mz = mz << 1u64; ez = ez - 1i32 }
let a = mx << (SHIFT + 1u64)
let b = my << (SHIFT + 1u64)
var lo = a * b
` + highProduct + `
var ep = ex + ey - BIAS
var sign = (bx ^ by) & SIGN
let opposite = sign != (bz & SIGN)
var zh = mz << SHIFT
var zl = 0u64
if (hi >> 63u64) != 0u64 {
    lo = (lo >> 1u64) | (hi << 63u64)
    hi = hi >> 1u64
    ep = ep + 1i32
}
if ep < ez || (ep == ez && hi < zh) {
    let tmp = ep; ep = ez; ez = tmp
    let top = hi; hi = zh; zh = top
    zl = lo; lo = 0u64
    sign = bz & SIGN
}
if ep - ez > 127i32 { zh = 0u64; zl = 1u64; ez = ep }
while ep > ez {
    zl = (zl & 1u64) | (zl >> 1u64) | (zh << 63u64)
    zh = zh >> 1u64
    ez = ez + 1i32
}
if opposite {
    if lo < zl { hi = hi - 1u64 }
    lo = lo - zl
    hi = hi - zh
    if (hi | lo) == 0u64 { return 0.0 }
    while (hi >> 62u64) == 0u64 {
        hi = (hi << 1u64) | (lo >> 63u64)
        lo = lo << 1u64
        ep = ep - 1i32
    }
} else {
    lo = lo + zl
    hi = hi + zh
    if lo < zl { hi = hi + 1u64 }
    if (hi >> 63u64) != 0u64 {
        lo = lo | (hi & 1u64)
        hi = hi >> 1u64
        ep = ep + 1i32
    }
}
if ep > BIAS + BIAS { return FROM((sign | INF) as WORD) }
if ep < 0i32 - (FRAC as i32) { return FROM(sign as WORD) }
while ep < 1i32 {
    lo = lo | (hi & 1u64)
    hi = hi >> 1u64
    ep = ep + 1i32
}
let halfway = 1u64 << (SHIFT - 1u64)
let tail = hi & ((halfway << 1u64) - 1u64)
var mant = hi >> SHIFT
if tail > halfway || (tail == halfway && (lo | (mant & 1u64)) != 0u64) { mant = mant + 1u64 }
return FROM((sign | ((((ep - 1i32) as u64) << FRAC) + mant)) as WORD)
`
