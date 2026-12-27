package js

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// wideIntRuntimeJS implements 128-bit signed/unsigned integers in JS using four
// unsigned 32-bit limbs (little-endian: [l0, l1, l2, l3]), Math.imul, carry
// arithmetic, 16-bit partial products, bounded 128-iteration unsigned divmod,
// and preallocated output slots backed by a fixed 256-byte scratch buffer.
// Zero per-operation heap allocations and zero recursion.
const wideIntRuntimeJS = `
const __kd_w_buf = new ArrayBuffer(256);
const __kd_w_pool = [];
for (let __i = 0; __i < 16; __i++) __kd_w_pool.push(new Uint32Array(__kd_w_buf, __i * 16, 4));
const __kd_w_div_q = __kd_w_pool[12];
const __kd_w_div_r = __kd_w_pool[13];
const __kd_w_tmp0  = __kd_w_pool[14];
const __kd_w_tmp1  = __kd_w_pool[15];
const __kd_w_m32   = new Uint32Array(8);
const __kd_w_p16   = new Uint32Array(16);
const __kd_w_zero  = new Uint32Array(4);
function __kd_w_lit(o, l0, l1, l2, l3) {
  o[0] = l0 >>> 0; o[1] = l1 >>> 0; o[2] = l2 >>> 0; o[3] = l3 >>> 0;
  return o;
}
function __kd_w_copy(o, a) { o[0] = a[0]; o[1] = a[1]; o[2] = a[2]; o[3] = a[3]; return o; }
function __kd_w_from_u64(o, x) {
  const b = BigInt.asUintN(64, BigInt(x));
  o[0] = Number(b & 0xffffffffn) >>> 0;
  o[1] = Number((b >> 32n) & 0xffffffffn) >>> 0;
  o[2] = 0; o[3] = 0;
  return o;
}
function __kd_w_from_i64(o, x) {
  const b = BigInt.asIntN(64, BigInt(x));
  const u = BigInt.asUintN(64, b);
  o[0] = Number(u & 0xffffffffn) >>> 0;
  o[1] = Number((u >> 32n) & 0xffffffffn) >>> 0;
  const s = b < 0n ? 0xffffffff : 0;
  o[2] = s; o[3] = s;
  return o;
}
function __kd_w_to_u64(a) {
  return (BigInt(a[1] >>> 0) << 32n) | BigInt(a[0] >>> 0);
}
function __kd_w_to_i64(a) {
  return BigInt.asIntN(64, __kd_w_to_u64(a));
}
function __kd_w_is_zero(a) { return (a[0] | a[1] | a[2] | a[3]) === 0; }
function __kd_w_eq(a, b) { return a[0] === b[0] && a[1] === b[1] && a[2] === b[2] && a[3] === b[3]; }
function __kd_w_cmp_u(a, b) {
  for (let i = 3; i >= 0; i--) {
    const x = a[i] >>> 0, y = b[i] >>> 0;
    if (x < y) return -1;
    if (x > y) return 1;
  }
  return 0;
}
function __kd_w_cmp_s(a, b) {
  const an = (a[3] >>> 31) !== 0, bn = (b[3] >>> 31) !== 0;
  if (an !== bn) return an ? -1 : 1;
  return __kd_w_cmp_u(a, b);
}
function __kd_w_add(o, a, b) {
  let s = (a[0] >>> 0) + (b[0] >>> 0); o[0] = s >>> 0; let c = s > 0xffffffff ? 1 : 0;
  s = (a[1] >>> 0) + (b[1] >>> 0) + c; o[1] = s >>> 0; c = s > 0xffffffff ? 1 : 0;
  s = (a[2] >>> 0) + (b[2] >>> 0) + c; o[2] = s >>> 0; c = s > 0xffffffff ? 1 : 0;
  s = (a[3] >>> 0) + (b[3] >>> 0) + c; o[3] = s >>> 0;
  return o;
}
function __kd_w_sub(o, a, b) {
  let d = (a[0] >>> 0) - (b[0] >>> 0); o[0] = d >>> 0; let br = d < 0 ? 1 : 0;
  d = (a[1] >>> 0) - (b[1] >>> 0) - br; o[1] = d >>> 0; br = d < 0 ? 1 : 0;
  d = (a[2] >>> 0) - (b[2] >>> 0) - br; o[2] = d >>> 0; br = d < 0 ? 1 : 0;
  d = (a[3] >>> 0) - (b[3] >>> 0) - br; o[3] = d >>> 0;
  return o;
}
function __kd_w_neg(o, a) { return __kd_w_sub(o, __kd_w_zero, a); }
function __kd_w_not(o, a) { o[0] = (~a[0])>>>0; o[1] = (~a[1])>>>0; o[2] = (~a[2])>>>0; o[3] = (~a[3])>>>0; return o; }
function __kd_w_and(o, a, b) { o[0] = (a[0]&b[0])>>>0; o[1] = (a[1]&b[1])>>>0; o[2] = (a[2]&b[2])>>>0; o[3] = (a[3]&b[3])>>>0; return o; }
function __kd_w_or(o, a, b)  { o[0] = (a[0]|b[0])>>>0; o[1] = (a[1]|b[1])>>>0; o[2] = (a[2]|b[2])>>>0; o[3] = (a[3]|b[3])>>>0; return o; }
function __kd_w_xor(o, a, b) { o[0] = (a[0]^b[0])>>>0; o[1] = (a[1]^b[1])>>>0; o[2] = (a[2]^b[2])>>>0; o[3] = (a[3]^b[3])>>>0; return o; }
function __kd_w_mul256(a, b) {
  // Eight 16-bit limbs each -> 16 16-bit accumulator limbs via Math.imul.
  const acc = __kd_w_p16;
  for (let i = 0; i < 16; i++) acc[i] = 0;
  for (let i = 0; i < 8; i++) {
    const ai = (a[i >> 1] >>> ((i & 1) << 4)) & 0xffff;
    let carry = 0;
    for (let j = 0; j < 8; j++) {
      const bj = (b[j >> 1] >>> ((j & 1) << 4)) & 0xffff;
      const sum = acc[i + j] + Math.imul(ai, bj) + carry;
      acc[i + j] = sum & 0xffff;
      carry = sum >>> 16;
    }
    acc[i + 8] += carry;
  }
  const out = __kd_w_m32;
  for (let k = 0; k < 8; k++) out[k] = (acc[2 * k] | (acc[2 * k + 1] << 16)) >>> 0;
  return out;
}
function __kd_w_mul(o, a, b) {
  const m = __kd_w_mul256(a, b);
  o[0] = m[0]; o[1] = m[1]; o[2] = m[2]; o[3] = m[3];
  return o;
}
function __kd_w_mulhi_u(o, a, b) {
  const m = __kd_w_mul256(a, b);
  o[0] = m[4]; o[1] = m[5]; o[2] = m[6]; o[3] = m[7];
  return o;
}
function __kd_w_mulhi_s(o, a, b) {
  const an = (a[3] >>> 31) !== 0, bn = (b[3] >>> 31) !== 0;
  const m = __kd_w_mul256(a, b);
  o[0] = m[4]; o[1] = m[5]; o[2] = m[6]; o[3] = m[7];
  if (an) __kd_w_sub(o, o, b);
  if (bn) __kd_w_sub(o, o, a);
  return o;
}
function __kd_w_shl(o, a, n) {
  n &= 127;
  const w = n >>> 5, s = n & 31;
  const a0 = a[0]>>>0, a1 = a[1]>>>0, a2 = a[2]>>>0, a3 = a[3]>>>0;
  const src = [a0, a1, a2, a3];
  for (let i = 3; i >= 0; i--) {
    const j = i - w;
    if (j < 0) { o[i] = 0; continue; }
    let v = (src[j] << s) >>> 0;
    if (s !== 0 && j > 0) v = (v | (src[j - 1] >>> (32 - s))) >>> 0;
    o[i] = v;
  }
  return o;
}
function __kd_w_shr_u(o, a, n) {
  n &= 127;
  const w = n >>> 5, s = n & 31;
  const src = [a[0]>>>0, a[1]>>>0, a[2]>>>0, a[3]>>>0];
  for (let i = 0; i < 4; i++) {
    const j = i + w;
    if (j > 3) { o[i] = 0; continue; }
    let v = src[j] >>> s;
    if (s !== 0 && j < 3) v = (v | (src[j + 1] << (32 - s))) >>> 0;
    o[i] = v;
  }
  return o;
}
function __kd_w_shr_s(o, a, n) {
  n &= 127;
  const w = n >>> 5, s = n & 31;
  const fill = (a[3] >>> 31) ? 0xffffffff : 0;
  const src = [a[0]>>>0, a[1]>>>0, a[2]>>>0, a[3]>>>0];
  for (let i = 0; i < 4; i++) {
    const j = i + w;
    if (j > 3) { o[i] = fill; continue; }
    let v = (j === 3) ? ((src[j] >> s) >>> 0) : (src[j] >>> s);
    if (s !== 0) {
      const next = (j < 3) ? src[j + 1] : fill;
      v = (v | (next << (32 - s))) >>> 0;
    }
    o[i] = v;
  }
  return o;
}
function __kd_w_divmod_u(n, d) {
  if (__kd_w_is_zero(d)) throw new RangeError("kuda: division by zero");
  const q = __kd_w_div_q, r = __kd_w_div_r;
  q[0] = q[1] = q[2] = q[3] = 0;
  r[0] = r[1] = r[2] = r[3] = 0;
  for (let i = 127; i >= 0; i--) {
    const c0 = r[0] >>> 31, c1 = r[1] >>> 31, c2 = r[2] >>> 31;
    r[3] = ((r[3] << 1) | c2) >>> 0;
    r[2] = ((r[2] << 1) | c1) >>> 0;
    r[1] = ((r[1] << 1) | c0) >>> 0;
    const w = i >>> 5, bit = (n[w] >>> (i & 31)) & 1;
    r[0] = ((r[0] << 1) | bit) >>> 0;
    if (__kd_w_cmp_u(r, d) >= 0) {
      __kd_w_sub(r, r, d);
      q[w] = (q[w] | (1 << (i & 31))) >>> 0;
    }
  }
}
function __kd_w_div_u(o, a, b) { __kd_w_divmod_u(a, b); return __kd_w_copy(o, __kd_w_div_q); }
function __kd_w_rem_u(o, a, b) { __kd_w_divmod_u(a, b); return __kd_w_copy(o, __kd_w_div_r); }
function __kd_w_div_s(o, a, b) {
  if (__kd_w_is_zero(b)) throw new RangeError("kuda: division by zero");
  if (a[0] === 0 && a[1] === 0 && a[2] === 0 && a[3] === 0x80000000 &&
      b[0] === 0xffffffff && b[1] === 0xffffffff && b[2] === 0xffffffff && b[3] === 0xffffffff) {
    throw new RangeError("kuda: signed overflow");
  }
  const an = (a[3] >>> 31) !== 0, bn = (b[3] >>> 31) !== 0;
  const ua = an ? __kd_w_neg(__kd_w_tmp0, a) : __kd_w_copy(__kd_w_tmp0, a);
  const ub = bn ? __kd_w_neg(__kd_w_tmp1, b) : __kd_w_copy(__kd_w_tmp1, b);
  __kd_w_divmod_u(ua, ub);
  __kd_w_copy(o, __kd_w_div_q);
  if (an !== bn) __kd_w_neg(o, o);
  return o;
}
function __kd_w_rem_s(o, a, b) {
  if (__kd_w_is_zero(b)) throw new RangeError("kuda: division by zero");
  if (a[0] === 0 && a[1] === 0 && a[2] === 0 && a[3] === 0x80000000 &&
      b[0] === 0xffffffff && b[1] === 0xffffffff && b[2] === 0xffffffff && b[3] === 0xffffffff) {
    o[0] = o[1] = o[2] = o[3] = 0; return o;
  }
  const an = (a[3] >>> 31) !== 0, bn = (b[3] >>> 31) !== 0;
  const ua = an ? __kd_w_neg(__kd_w_tmp0, a) : __kd_w_copy(__kd_w_tmp0, a);
  const ub = bn ? __kd_w_neg(__kd_w_tmp1, b) : __kd_w_copy(__kd_w_tmp1, b);
  __kd_w_divmod_u(ua, ub);
  __kd_w_copy(o, __kd_w_div_r);
  if (an) __kd_w_neg(o, o);
  return o;
}
function __kd_w_to_f64_u(a) {
  const b = (BigInt(a[3]>>>0)<<96n)|(BigInt(a[2]>>>0)<<64n)|(BigInt(a[1]>>>0)<<32n)|BigInt(a[0]>>>0);
  if (b === 0n) return 0;
  const s = b.toString(2);
  if (s.length <= 53) return Number(b);
  const shift = s.length - 53;
  let m = b >> BigInt(shift);
  const half = 1n << BigInt(shift - 1);
  const rem = b & ((1n << BigInt(shift)) - 1n);
  if (rem > half || (rem === half && (m & 1n) !== 0n)) m += 1n;
  return Number(m) * Math.pow(2, shift);
}
function __kd_w_to_f32_u(a) {
  const b = (BigInt(a[3]>>>0)<<96n)|(BigInt(a[2]>>>0)<<64n)|(BigInt(a[1]>>>0)<<32n)|BigInt(a[0]>>>0);
  if (b === 0n) return 0;
  const s = b.toString(2);
  if (s.length <= 24) return Math.fround(Number(b));
  const shift = s.length - 24;
  let m = b >> BigInt(shift);
  const half = 1n << BigInt(shift - 1);
  const rem = b & ((1n << BigInt(shift)) - 1n);
  if (rem > half || (rem === half && (m & 1n) !== 0n)) m += 1n;
  return Math.fround(Number(m) * Math.pow(2, shift));
}
function __kd_w_to_f64_s(a) {
  if ((a[3] >>> 31) !== 0) return -__kd_w_to_f64_u(__kd_w_neg(__kd_w_tmp0, a));
  return __kd_w_to_f64_u(a);
}
function __kd_w_to_f32_s(a) {
  if ((a[3] >>> 31) !== 0) return Math.fround(-__kd_w_to_f32_u(__kd_w_neg(__kd_w_tmp0, a)));
  return __kd_w_to_f32_u(a);
}
function __kd_w_from_f64_u(o, f) {
  if (!Number.isFinite(f)) throw new RangeError("kuda: float to u128 overflow");
  const t = Math.trunc(f);
  if (t < 0 || t >= 340282366920938463463374607431768211456) throw new RangeError("kuda: float to u128 overflow");
  const b = BigInt(t);
  o[0] = Number(b & 0xffffffffn) >>> 0;
  o[1] = Number((b >> 32n) & 0xffffffffn) >>> 0;
  o[2] = Number((b >> 64n) & 0xffffffffn) >>> 0;
  o[3] = Number((b >> 96n) & 0xffffffffn) >>> 0;
  return o;
}
function __kd_w_from_f64_s(o, f) {
  if (!Number.isFinite(f)) throw new RangeError("kuda: float to i128 overflow");
  const t = Math.trunc(f);
  if (t === 0) { o[0] = o[1] = o[2] = o[3] = 0; return o; }
  const neg = t < 0;
  const b = BigInt(neg ? -t : t);
  const limit = neg ? (1n << 127n) : ((1n << 127n) - 1n);
  if (b > limit) throw new RangeError("kuda: float to i128 overflow");
  const v = neg ? BigInt.asUintN(128, -b) : b;
  o[0] = Number(v & 0xffffffffn) >>> 0;
  o[1] = Number((v >> 32n) & 0xffffffffn) >>> 0;
  o[2] = Number((v >> 64n) & 0xffffffffn) >>> 0;
  o[3] = Number((v >> 96n) & 0xffffffffn) >>> 0;
  return o;
}
function __kd_u64_mul_hi(a, b) {
  return (BigInt.asUintN(64, BigInt(a)) * BigInt.asUintN(64, BigInt(b))) >> 64n;
}
function __kd_i64_mul_hi(a, b) {
  return BigInt.asIntN(64, (BigInt.asIntN(64, BigInt(a)) * BigInt.asIntN(64, BigInt(b))) >> 64n);
}
`

func (c *emitCtx) jsWideLit(bits ir.Uint128) string {
	return fmt.Sprintf("__kd_w_lit(%s,%d,%d,%d,%d)",
		c.nextWideSlot(), uint32(bits.Lo), uint32(bits.Lo>>32), uint32(bits.Hi), uint32(bits.Hi>>32))
}

func (c *emitCtx) nextWideSlot() string {
	s := fmt.Sprintf("__kd_w_pool[%d]", c.wideSlot%12)
	c.wideSlot++
	return s
}

func (c *emitCtx) jsWideToU(t ir.Type, expr string) string {
	if t.Is128Bit() {
		return expr
	}
	if t.IsSigned() {
		return fmt.Sprintf("__kd_w_from_i64(%s,%s)", c.nextWideSlot(), expr)
	}
	return fmt.Sprintf("__kd_w_from_u64(%s,%s)", c.nextWideSlot(), expr)
}

func (c *emitCtx) emitJSWideBinary(op string, ty, lt, rt ir.Type, l, r string) string {
	lu := c.jsWideToU(lt, l)
	ru := c.jsWideToU(rt, r)
	cmpSigned := lt.IsSigned() || rt.IsSigned()
	if lt.IsUnsigned() || rt.IsUnsigned() {
		cmpSigned = false
	}
	out := c.nextWideSlot()
	switch op {
	case "+":
		return fmt.Sprintf("__kd_w_add(%s,%s,%s)", out, lu, ru)
	case "-":
		return fmt.Sprintf("__kd_w_sub(%s,%s,%s)", out, lu, ru)
	case "*":
		return fmt.Sprintf("__kd_w_mul(%s,%s,%s)", out, lu, ru)
	case "/":
		if ty.IsSigned() {
			return fmt.Sprintf("__kd_w_div_s(%s,%s,%s)", out, lu, ru)
		}
		return fmt.Sprintf("__kd_w_div_u(%s,%s,%s)", out, lu, ru)
	case "%":
		if ty.IsSigned() {
			return fmt.Sprintf("__kd_w_rem_s(%s,%s,%s)", out, lu, ru)
		}
		return fmt.Sprintf("__kd_w_rem_u(%s,%s,%s)", out, lu, ru)
	case "&":
		return fmt.Sprintf("__kd_w_and(%s,%s,%s)", out, lu, ru)
	case "|":
		return fmt.Sprintf("__kd_w_or(%s,%s,%s)", out, lu, ru)
	case "^":
		return fmt.Sprintf("__kd_w_xor(%s,%s,%s)", out, lu, ru)
	case "<<":
		return fmt.Sprintf("__kd_w_shl(%s,%s,(%s)[0]>>>0)", out, lu, ru)
	case ">>":
		if ty.IsSigned() {
			return fmt.Sprintf("__kd_w_shr_s(%s,%s,(%s)[0]>>>0)", out, lu, ru)
		}
		return fmt.Sprintf("__kd_w_shr_u(%s,%s,(%s)[0]>>>0)", out, lu, ru)
	case "==":
		return fmt.Sprintf("__kd_w_eq(%s,%s)", lu, ru)
	case "!=":
		return fmt.Sprintf("(!__kd_w_eq(%s,%s))", lu, ru)
	case "<", "<=", ">", ">=":
		if cmpSigned {
			return fmt.Sprintf("(__kd_w_cmp_s(%s,%s)%s0)", lu, ru, op)
		}
		return fmt.Sprintf("(__kd_w_cmp_u(%s,%s)%s0)", lu, ru, op)
	}
	return lu
}

func (c *emitCtx) emitJSWideCast(src, dst ir.Type, expr string) string {
	if src.Is128Bit() && dst.Is128Bit() {
		return fmt.Sprintf("__kd_w_copy(%s,%s)", c.nextWideSlot(), expr)
	}
	if dst.Is128Bit() {
		if src.IsFloat() {
			if dst.Kind == ir.TypeI128 {
				return fmt.Sprintf("__kd_w_from_f64_s(%s,%s)", c.nextWideSlot(), expr)
			}
			return fmt.Sprintf("__kd_w_from_f64_u(%s,%s)", c.nextWideSlot(), expr)
		}
		return c.jsWideToU(src, expr)
	}
	if dst.IsFloat() {
		if src.Kind == ir.TypeI128 {
			if dst.Kind == ir.TypeF32 {
				return fmt.Sprintf("__kd_w_to_f32_s(%s)", expr)
			}
			return fmt.Sprintf("__kd_w_to_f64_s(%s)", expr)
		}
		if dst.Kind == ir.TypeF32 {
			return fmt.Sprintf("__kd_w_to_f32_u(%s)", expr)
		}
		return fmt.Sprintf("__kd_w_to_f64_u(%s)", expr)
	}
	if dst.Kind == ir.TypeBool {
		return fmt.Sprintf("(!__kd_w_is_zero(%s))", expr)
	}
	switch dst.EffectiveKind() {
	case ir.TypeU64:
		return fmt.Sprintf("__kd_w_to_u64(%s)", expr)
	case ir.TypeI64:
		return fmt.Sprintf("__kd_w_to_i64(%s)", expr)
	case ir.TypeU32, ir.TypeUsize:
		return fmt.Sprintf("((%s)[0]>>>0)", expr)
	case ir.TypeI32, ir.TypeIsize:
		return fmt.Sprintf("((%s)[0]|0)", expr)
	case ir.TypeU16:
		return fmt.Sprintf("((%s)[0]&65535)", expr)
	case ir.TypeI16:
		return fmt.Sprintf("(((%s)[0]<<16)>>16)", expr)
	case ir.TypeU8:
		return fmt.Sprintf("((%s)[0]&255)", expr)
	case ir.TypeI8:
		return fmt.Sprintf("(((%s)[0]<<24)>>24)", expr)
	default:
		return fmt.Sprintf("((%s)[0]>>>0)", expr)
	}
}

func (c *emitCtx) emitJSWideMulHigh(ty ir.Type, l, r string) string {
	if ty.Is128Bit() {
		if ty.IsSigned() {
			return fmt.Sprintf("__kd_w_mulhi_s(%s,%s,%s)", c.nextWideSlot(), l, r)
		}
		return fmt.Sprintf("__kd_w_mulhi_u(%s,%s,%s)", c.nextWideSlot(), l, r)
	}
	if ty.IsSigned() {
		return fmt.Sprintf("__kd_i64_mul_hi(%s,%s)", l, r)
	}
	return fmt.Sprintf("__kd_u64_mul_hi(%s,%s)", l, r)
}

func init() { _ = strings.TrimSpace }
