package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func (e *emitter) registerVecType(t ir.Type) {
	if !t.IsVector() && !t.IsMask() {
		return
	}
	k := ir.VecCTypeName(t)
	if k == "" {
		return
	}
	if _, ok := e.vecTypes[k]; !ok {
		e.vecTypes[k] = t
		e.vecOrder = append(e.vecOrder, k)
	}
}

func (e *emitter) emitVecTypedefs(b *strings.Builder) {
	if len(e.vecOrder) == 0 || e.vecTypedefsEmitted {
		return
	}
	e.vecTypedefsEmitted = true
	// Emit exact portable helper primitives once when any Vec/Mask is used.
	// Zero bytes added to modules without portable SIMD (e.g. hello_cell.kd).
	b.WriteString(`static inline bool kd_simd_signbit_f32(float x) {
    uint32_t u;
    memcpy(&u, &x, 4);
    return (u >> 31) != 0;
}
static inline bool kd_simd_signbit_f64(double x) {
    uint64_t u;
    memcpy(&u, &x, 8);
    return (u >> 63) != 0;
}
static inline float kd_simd_min_f32(float a, float b) {
    if (a != a || b != b) return 0.0f / 0.0f;
    if (a == 0.0f && b == 0.0f) return (kd_simd_signbit_f32(a) || kd_simd_signbit_f32(b)) ? -0.0f : 0.0f;
    return a < b ? a : b;
}
static inline float kd_simd_max_f32(float a, float b) {
    if (a != a || b != b) return 0.0f / 0.0f;
    if (a == 0.0f && b == 0.0f) return (kd_simd_signbit_f32(a) && kd_simd_signbit_f32(b)) ? -0.0f : 0.0f;
    return a > b ? a : b;
}
static inline double kd_simd_min_f64(double a, double b) {
    if (a != a || b != b) return 0.0 / 0.0;
    if (a == 0.0 && b == 0.0) return (kd_simd_signbit_f64(a) || kd_simd_signbit_f64(b)) ? -0.0 : 0.0;
    return a < b ? a : b;
}
static inline double kd_simd_max_f64(double a, double b) {
    if (a != a || b != b) return 0.0 / 0.0;
    if (a == 0.0 && b == 0.0) return (kd_simd_signbit_f64(a) && kd_simd_signbit_f64(b)) ? -0.0 : 0.0;
    return a > b ? a : b;
}
static inline int64_t kd_simd_sat_add_i64(int64_t a, int64_t b) {
    if (b > 0 && a > INT64_MAX - b) return INT64_MAX;
    if (b < 0 && a < INT64_MIN - b) return INT64_MIN;
    return a + b;
}
static inline int64_t kd_simd_sat_sub_i64(int64_t a, int64_t b) {
    if (b < 0 && a > INT64_MAX + b) return INT64_MAX;
    if (b > 0 && a < INT64_MIN + b) return INT64_MIN;
    return a - b;
}
static inline int64_t kd_simd_sat_mul_i64(int64_t a, int64_t b) {
    int64_t r;
    if (__builtin_mul_overflow(a, b, &r)) {
        return ((a < 0) ^ (b < 0)) ? INT64_MIN : INT64_MAX;
    }
    return r;
}
static inline uint64_t kd_simd_sat_add_u64(uint64_t a, uint64_t b) {
    uint64_t r = a + b;
    return r < a ? UINT64_MAX : r;
}
static inline uint64_t kd_simd_sat_sub_u64(uint64_t a, uint64_t b) {
    return a < b ? 0 : a - b;
}
static inline uint64_t kd_simd_sat_mul_u64(uint64_t a, uint64_t b) {
    uint64_t r;
    if (__builtin_mul_overflow(a, b, &r)) return UINT64_MAX;
    return r;
}
static inline int32_t kd_simd_sat_add_i32(int32_t a, int32_t b) {
    int64_t r = (int64_t)a + (int64_t)b;
    return r > INT32_MAX ? INT32_MAX : (r < INT32_MIN ? INT32_MIN : (int32_t)r);
}
static inline int32_t kd_simd_sat_sub_i32(int32_t a, int32_t b) {
    int64_t r = (int64_t)a - (int64_t)b;
    return r > INT32_MAX ? INT32_MAX : (r < INT32_MIN ? INT32_MIN : (int32_t)r);
}
static inline int32_t kd_simd_sat_mul_i32(int32_t a, int32_t b) {
    int64_t r = (int64_t)a * (int64_t)b;
    return r > INT32_MAX ? INT32_MAX : (r < INT32_MIN ? INT32_MIN : (int32_t)r);
}
static inline uint32_t kd_simd_sat_add_u32(uint32_t a, uint32_t b) {
    uint64_t r = (uint64_t)a + (uint64_t)b;
    return r > UINT32_MAX ? UINT32_MAX : (uint32_t)r;
}
static inline uint32_t kd_simd_sat_sub_u32(uint32_t a, uint32_t b) {
    return a < b ? 0 : a - b;
}
static inline uint32_t kd_simd_sat_mul_u32(uint32_t a, uint32_t b) {
    uint64_t r = (uint64_t)a * (uint64_t)b;
    return r > UINT32_MAX ? UINT32_MAX : (uint32_t)r;
}
static inline int16_t kd_simd_sat_add_i16(int16_t a, int16_t b) {
    int32_t r = (int32_t)a + (int32_t)b;
    return r > INT16_MAX ? INT16_MAX : (r < INT16_MIN ? INT16_MIN : (int16_t)r);
}
static inline int16_t kd_simd_sat_sub_i16(int16_t a, int16_t b) {
    int32_t r = (int32_t)a - (int32_t)b;
    return r > INT16_MAX ? INT16_MAX : (r < INT16_MIN ? INT16_MIN : (int16_t)r);
}
static inline int16_t kd_simd_sat_mul_i16(int16_t a, int16_t b) {
    int32_t r = (int32_t)a * (int32_t)b;
    return r > INT16_MAX ? INT16_MAX : (r < INT16_MIN ? INT16_MIN : (int16_t)r);
}
static inline uint16_t kd_simd_sat_add_u16(uint16_t a, uint16_t b) {
    uint32_t r = (uint32_t)a + (uint32_t)b;
    return r > UINT16_MAX ? UINT16_MAX : (uint16_t)r;
}
static inline uint16_t kd_simd_sat_sub_u16(uint16_t a, uint16_t b) {
    return a < b ? 0 : a - b;
}
static inline uint16_t kd_simd_sat_mul_u16(uint16_t a, uint16_t b) {
    uint32_t r = (uint32_t)a * (uint32_t)b;
    return r > UINT16_MAX ? UINT16_MAX : (uint16_t)r;
}
static inline int8_t kd_simd_sat_add_i8(int8_t a, int8_t b) {
    int32_t r = (int32_t)a + (int32_t)b;
    return r > INT8_MAX ? INT8_MAX : (r < INT8_MIN ? INT8_MIN : (int8_t)r);
}
static inline int8_t kd_simd_sat_sub_i8(int8_t a, int8_t b) {
    int32_t r = (int32_t)a - (int32_t)b;
    return r > INT8_MAX ? INT8_MAX : (r < INT8_MIN ? INT8_MIN : (int8_t)r);
}
static inline int8_t kd_simd_sat_mul_i8(int8_t a, int8_t b) {
    int32_t r = (int32_t)a * (int32_t)b;
    return r > INT8_MAX ? INT8_MAX : (r < INT8_MIN ? INT8_MIN : (int8_t)r);
}
static inline uint8_t kd_simd_sat_add_u8(uint8_t a, uint8_t b) {
    uint32_t r = (uint32_t)a + (uint32_t)b;
    return r > UINT8_MAX ? UINT8_MAX : (uint8_t)r;
}
static inline uint8_t kd_simd_sat_sub_u8(uint8_t a, uint8_t b) {
    return a < b ? 0 : a - b;
}
static inline uint8_t kd_simd_sat_mul_u8(uint8_t a, uint8_t b) {
    uint32_t r = (uint32_t)a * (uint32_t)b;
    return r > UINT8_MAX ? UINT8_MAX : (uint8_t)r;
}
`)
	for _, k := range e.vecOrder {
		t := e.vecTypes[k]
		if t.IsMask() {
			fmt.Fprintf(b, "typedef struct { uint8_t v[%d]; } %s;\n", t.ArrayLen, k)
		} else if t.IsVector() {
			fmt.Fprintf(b, "typedef struct { %s v[%d]; } %s;\n", e.cType(*t.Elem), t.ArrayLen, k)
		}
	}
	b.WriteByte('\n')
}

func (e *emitter) isPortableSimdExpr(x *ir.SimdOp) bool {
	if x.Ty.IsVector() || x.Ty.IsMask() {
		return true
	}
	for _, a := range x.Args {
		if a.Type().IsVector() || a.Type().IsMask() {
			return true
		}
	}
	switch x.Op {
	case "eq", "ne", "lt", "le", "gt", "ge", "select", "any", "all", "count",
		"reduce_add", "reduce_mul", "reduce_min", "reduce_max",
		"gather", "scatter", "shuffle", "sat_add", "sat_sub", "sat_mul",
		"from_vec4f", "to_vec4f", "from_vec4i", "to_vec4i", "from_vec16u8", "to_vec16u8":
		return true
	}
	return false
}

func (e *emitter) emitPortableSimdOp(x *ir.SimdOp) (string, error) {
	e.registerVecType(x.Ty)
	for _, a := range x.Args {
		e.registerVecType(a.Type())
	}
	args := make([]string, len(x.Args))
	for i, a := range x.Args {
		s, err := e.emitExpr(a)
		if err != nil {
			return "", err
		}
		args[i] = s
	}
	cRet := e.cType(x.Ty)
	e.tmpSeq++
	id := e.tmpSeq
	stmtExpr := func(body string, ret string) string {
		return fmt.Sprintf("({ %s %s; })", body, ret)
	}

	switch x.Op {
	case "splat":
		elem := *x.Ty.Elem
		n := int(x.Ty.ArrayLen)
		ec := e.cType(elem)
		return stmtExpr(
			fmt.Sprintf("%s _v%d = (%s)(%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { _r%d.v[_i] = _v%d; }",
				ec, id, ec, args[0], cRet, id, n, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "make":
		n := int(x.Ty.ArrayLen)
		elemC := e.cType(*x.Ty.Elem)
		parts := make([]string, n)
		for i := 0; i < n; i++ {
			parts[i] = fmt.Sprintf("(%s)(%s)", elemC, args[i])
		}
		return fmt.Sprintf("((%s){ { %s } })", cRet, strings.Join(parts, ", ")), nil

	case "load":
		elem := *x.Ty.Elem
		n := int(x.Ty.ArrayLen)
		bytes := n * int(vecElemBytes(elem))
		srcTy := x.Args[0].Type()
		if srcTy.Kind == ir.TypeArray {
			return stmtExpr(
				fmt.Sprintf("size_t _o%d = (size_t)(%s); if (_o%d + %d > %d) kd_trap(2); %s _r%d; memcpy(_r%d.v, &((%s)[_o%d]), %d);",
					id, args[1], id, n, srcTy.ArrayLen, cRet, id, id, args[0], id, bytes),
				fmt.Sprintf("_r%d", id),
			), nil
		}
		return stmtExpr(
			fmt.Sprintf("%s _s%d = (%s); size_t _o%d = (size_t)(%s); if (_o%d + %d > _s%d.len) kd_trap(2); %s _r%d; memcpy(_r%d.v, _s%d.ptr + _o%d, %d);",
				e.cType(srcTy), id, args[0], id, args[1], id, n, id, cRet, id, id, id, id, bytes),
			fmt.Sprintf("_r%d", id),
		), nil

	case "store":
		vecTy := x.Args[2].Type()
		elem := *vecTy.Elem
		n := int(vecTy.ArrayLen)
		bytes := n * int(vecElemBytes(elem))
		dstTy := x.Args[0].Type()
		if dstTy.Kind == ir.TypeArray {
			return stmtExpr(
				fmt.Sprintf("size_t _o%d = (size_t)(%s); %s _v%d = (%s); if (_o%d + %d > %d) kd_trap(2); memcpy(&((%s)[_o%d]), _v%d.v, %d);",
					id, args[1], e.cType(vecTy), id, args[2], id, n, dstTy.ArrayLen, args[0], id, id, bytes),
				"(void)0",
			), nil
		}
		return stmtExpr(
			fmt.Sprintf("%s _s%d = (%s); size_t _o%d = (size_t)(%s); %s _v%d = (%s); if (_o%d + %d > _s%d.len) kd_trap(2); memcpy(_s%d.ptr + _o%d, _v%d.v, %d);",
				e.cType(dstTy), id, args[0], id, args[1], e.cType(vecTy), id, args[2], id, n, id, id, id, id, bytes),
			"(void)0",
		), nil

	case "add", "sub", "mul", "div":
		n := int(x.Ty.ArrayLen)
		elem := *x.Ty.Elem
		ec := e.cType(elem)
		op := map[string]string{"add": "+", "sub": "-", "mul": "*", "div": "/"}[x.Op]
		loopBody := fmt.Sprintf("_r%d.v[_i] = (%s)(_a%d.v[_i] %s _b%d.v[_i]);", id, ec, id, op, id)
		if x.Op == "div" && elem.IsInteger() {
			if elem.IsSigned() {
				minExpr := map[ir.TypeKind]string{ir.TypeI8: "INT8_MIN", ir.TypeI16: "INT16_MIN", ir.TypeI32: "INT32_MIN", ir.TypeI64: "INT64_MIN"}[elem.Kind]
				loopBody = fmt.Sprintf("if (_b%d.v[_i] == 0 || (_a%d.v[_i] == %s && _b%d.v[_i] == -1)) kd_trap(1); _r%d.v[_i] = (%s)(_a%d.v[_i] / _b%d.v[_i]);",
					id, id, minExpr, id, id, ec, id, id)
			} else {
				loopBody = fmt.Sprintf("if (_b%d.v[_i] == 0) kd_trap(1); _r%d.v[_i] = (%s)(_a%d.v[_i] / _b%d.v[_i]);", id, id, ec, id, id)
			}
		}
		return stmtExpr(
			fmt.Sprintf("%s _a%d = (%s); %s _b%d = (%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { %s }",
				cRet, id, args[0], cRet, id, args[1], cRet, id, n, loopBody),
			fmt.Sprintf("_r%d", id),
		), nil

	case "sat_add", "sat_sub", "sat_mul":
		n := int(x.Ty.ArrayLen)
		tag := ir.VecElemTag(*x.Ty.Elem)
		return stmtExpr(
			fmt.Sprintf("%s _a%d = (%s); %s _b%d = (%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { _r%d.v[_i] = kd_simd_%s_%s(_a%d.v[_i], _b%d.v[_i]); }",
				cRet, id, args[0], cRet, id, args[1], cRet, id, n, id, x.Op, tag, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "eq", "ne", "lt", "le", "gt", "ge":
		vTy := x.Args[0].Type()
		n := int(vTy.ArrayLen)
		vc := e.cType(vTy)
		op := map[string]string{"eq": "==", "ne": "!=", "lt": "<", "le": "<=", "gt": ">", "ge": ">="}[x.Op]
		return stmtExpr(
			fmt.Sprintf("%s _a%d = (%s); %s _b%d = (%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { _r%d.v[_i] = (_a%d.v[_i] %s _b%d.v[_i]) ? 0xffu : 0x00u; }",
				vc, id, args[0], vc, id, args[1], cRet, id, n, id, id, op, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "select":
		mTy := x.Args[0].Type()
		n := int(x.Ty.ArrayLen)
		return stmtExpr(
			fmt.Sprintf("%s _m%d = (%s); %s _a%d = (%s); %s _b%d = (%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { _r%d.v[_i] = _m%d.v[_i] ? _a%d.v[_i] : _b%d.v[_i]; }",
				e.cType(mTy), id, args[0], cRet, id, args[1], cRet, id, args[2], cRet, id, n, id, id, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "any":
		mTy := x.Args[0].Type()
		n := int(mTy.ArrayLen)
		return stmtExpr(
			fmt.Sprintf("%s _m%d = (%s); bool _r%d = false; for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) { _r%d = true; break; } }",
				e.cType(mTy), id, args[0], id, n, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "all":
		mTy := x.Args[0].Type()
		n := int(mTy.ArrayLen)
		return stmtExpr(
			fmt.Sprintf("%s _m%d = (%s); bool _r%d = true; for (int _i = 0; _i < %d; _i++) { if (!_m%d.v[_i]) { _r%d = false; break; } }",
				e.cType(mTy), id, args[0], id, n, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "count":
		mTy := x.Args[0].Type()
		n := int(mTy.ArrayLen)
		return stmtExpr(
			fmt.Sprintf("%s _m%d = (%s); uint32_t _r%d = 0u; for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) { _r%d++; } }",
				e.cType(mTy), id, args[0], id, n, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "reduce_add", "reduce_mul", "reduce_min", "reduce_max":
		vTy := x.Args[0].Type()
		elem := *vTy.Elem
		n := int(vTy.ArrayLen)
		ec := e.cType(elem)
		var step string
		switch x.Op {
		case "reduce_add":
			step = fmt.Sprintf("_r%d = (%s)(_r%d + _v%d.v[_i]);", id, ec, id, id)
		case "reduce_mul":
			step = fmt.Sprintf("_r%d = (%s)(_r%d * _v%d.v[_i]);", id, ec, id, id)
		case "reduce_min":
			if elem.IsFloat() {
				step = fmt.Sprintf("_r%d = kd_simd_min_%s(_r%d, _v%d.v[_i]);", id, ir.VecElemTag(elem), id, id)
			} else {
				step = fmt.Sprintf("if (_v%d.v[_i] < _r%d) _r%d = _v%d.v[_i];", id, id, id, id)
			}
		case "reduce_max":
			if elem.IsFloat() {
				step = fmt.Sprintf("_r%d = kd_simd_max_%s(_r%d, _v%d.v[_i]);", id, ir.VecElemTag(elem), id, id)
			} else {
				step = fmt.Sprintf("if (_v%d.v[_i] > _r%d) _r%d = _v%d.v[_i];", id, id, id, id)
			}
		}
		return stmtExpr(
			fmt.Sprintf("%s _v%d = (%s); %s _r%d = _v%d.v[0]; for (int _i = 1; _i < %d; _i++) { %s }",
				e.cType(vTy), id, args[0], ec, id, id, n, step),
			fmt.Sprintf("_r%d", id),
		), nil

	case "gather":
		n := int(x.Ty.ArrayLen)
		xsTy := x.Args[0].Type()
		mTy := x.Args[2].Type()
		if xsTy.Kind == ir.TypeArray {
			return stmtExpr(
				fmt.Sprintf("uint32_t _ix%d[%d]; memcpy(_ix%d, %s, %d); %s _m%d = (%s); %s _f%d = (%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) { if (_ix%d[_i] >= %d) kd_trap(2); _r%d.v[_i] = (%s)[_ix%d[_i]]; } else { _r%d.v[_i] = _f%d.v[_i]; } }",
					id, n, id, args[1], n*4, e.cType(mTy), id, args[2], cRet, id, args[3], cRet, id, n, id, id, xsTy.ArrayLen, id, args[0], id, id, id),
				fmt.Sprintf("_r%d", id),
			), nil
		}
		return stmtExpr(
			fmt.Sprintf("%s _xs%d = (%s); uint32_t _ix%d[%d]; memcpy(_ix%d, %s, %d); %s _m%d = (%s); %s _f%d = (%s); %s _r%d; for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) { if (_ix%d[_i] >= _xs%d.len) kd_trap(2); _r%d.v[_i] = _xs%d.ptr[_ix%d[_i]]; } else { _r%d.v[_i] = _f%d.v[_i]; } }",
				e.cType(xsTy), id, args[0], id, n, id, args[1], n*4, e.cType(mTy), id, args[2], cRet, id, args[3], cRet, id, n, id, id, id, id, id, id, id, id),
			fmt.Sprintf("_r%d", id),
		), nil

	case "shuffle":
		n := int(x.Ty.ArrayLen)
		var body strings.Builder
		fmt.Fprintf(&body, "%s _a%d = (%s); %s _b%d = (%s); %s _r%d;", cRet, id, args[0], cRet, id, args[1], cRet, id)
		for i := 0; i < n; i++ {
			lane := 0
			if i < len(x.Indices) {
				lane = int(x.Indices[i])
			}
			if lane < n {
				fmt.Fprintf(&body, " _r%d.v[%d] = _a%d.v[%d];", id, i, id, lane)
			} else {
				fmt.Fprintf(&body, " _r%d.v[%d] = _b%d.v[%d];", id, i, id, lane-n)
			}
		}
		return stmtExpr(body.String(), fmt.Sprintf("_r%d", id)), nil

	case "from_vec4f":
		return stmtExpr(fmt.Sprintf("kd_vec4f _v%d = (%s);", id, args[0]),
			fmt.Sprintf("((%s){ { _v%d[0], _v%d[1], _v%d[2], _v%d[3] } })", cRet, id, id, id, id)), nil
	case "to_vec4f":
		return stmtExpr(fmt.Sprintf("%s _v%d = (%s);", e.cType(x.Args[0].Type()), id, args[0]),
			fmt.Sprintf("((kd_vec4f){ _v%d.v[0], _v%d.v[1], _v%d.v[2], _v%d.v[3] })", id, id, id, id)), nil
	case "from_vec4i":
		return stmtExpr(fmt.Sprintf("kd_vec4i _v%d = (%s);", id, args[0]),
			fmt.Sprintf("((%s){ { _v%d[0], _v%d[1], _v%d[2], _v%d[3] } })", cRet, id, id, id, id)), nil
	case "to_vec4i":
		return stmtExpr(fmt.Sprintf("%s _v%d = (%s);", e.cType(x.Args[0].Type()), id, args[0]),
			fmt.Sprintf("((kd_vec4i){ _v%d.v[0], _v%d.v[1], _v%d.v[2], _v%d.v[3] })", id, id, id, id)), nil
	case "from_vec16u8":
		return stmtExpr(fmt.Sprintf("kd_vec16u8 _v%d = (%s); %s _r%d; memcpy(_r%d.v, &_v%d, 16);", id, args[0], cRet, id, id, id),
			fmt.Sprintf("_r%d", id)), nil
	case "to_vec16u8":
		return stmtExpr(fmt.Sprintf("%s _v%d = (%s); kd_vec16u8 _r%d; memcpy(&_r%d, _v%d.v, 16);", e.cType(x.Args[0].Type()), id, args[0], id, id, id),
			fmt.Sprintf("_r%d", id)), nil
	}
	return "", fmt.Errorf("emit/c23: unsupported portable SimdOp %q", x.Op)
}

func (e *emitter) emitSimdStore(b *strings.Builder, s *ir.SimdStore, depth int) error {
	pad := indentStr(depth)
	valTy := s.Value.Type()
	n := int(valTy.ArrayLen)
	dstTy := s.Base.Type()
	e.registerVecType(valTy)
	e.registerVecType(s.Mask.Type())

	base, err := e.emitExpr(s.Base)
	if err != nil {
		return err
	}
	idx, err := e.emitExpr(s.Index)
	if err != nil {
		return err
	}
	val, err := e.emitExpr(s.Value)
	if err != nil {
		return err
	}
	mask, err := e.emitExpr(s.Mask)
	if err != nil {
		return err
	}
	if s.Index.Type().Kind == ir.TypeArray {
		// Scatter: validate ALL active indices before writing; highest active lane wins duplicates.
		e.tmpSeq++
		t := e.tmpSeq
		fmt.Fprintf(b, "%s{\n", pad)
		fmt.Fprintf(b, "%s    %s _v%d = %s; %s _m%d = %s; uint32_t _ix%d[%d];\n",
			pad, e.cType(valTy), t, val, e.cType(s.Mask.Type()), t, mask, t, n)
		fmt.Fprintf(b, "%s    memcpy(_ix%d, %s, %d);\n", pad, t, idx, n*4)
		if dstTy.Kind == ir.TypeArray {
			fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i] && _ix%d[_i] >= %d) kd_trap(2); }\n", pad, n, t, t, dstTy.ArrayLen)
			fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) (%s)[_ix%d[_i]] = _v%d.v[_i]; }\n", pad, n, t, base, t, t)
		} else {
			fmt.Fprintf(b, "%s    %s _d%d = %s;\n", pad, e.cType(dstTy), t, base)
			fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i] && _ix%d[_i] >= _d%d.len) kd_trap(2); }\n", pad, n, t, t, t)
			fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) _d%d.ptr[_ix%d[_i]] = _v%d.v[_i]; }\n", pad, n, t, t, t, t)
		}
		fmt.Fprintf(b, "%s}\n", pad)
		return nil
	}
	// Masked contiguous store: validate active lanes before writing.
	e.tmpSeq++
	t := e.tmpSeq
	fmt.Fprintf(b, "%s{\n", pad)
	fmt.Fprintf(b, "%s    %s _v%d = %s; %s _m%d = %s; size_t _o%d = (size_t)(%s);\n",
		pad, e.cType(valTy), t, val, e.cType(s.Mask.Type()), t, mask, t, idx)
	if dstTy.Kind == ir.TypeArray {
		fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i] && _o%d + _i >= %d) kd_trap(2); }\n", pad, n, t, t, dstTy.ArrayLen)
		fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) (%s)[_o%d + _i] = _v%d.v[_i]; }\n", pad, n, t, base, t, t)
	} else {
		fmt.Fprintf(b, "%s    %s _d%d = %s;\n", pad, e.cType(dstTy), t, base)
		fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i] && _o%d + _i >= _d%d.len) kd_trap(2); }\n", pad, n, t, t, t)
		fmt.Fprintf(b, "%s    for (int _i = 0; _i < %d; _i++) { if (_m%d.v[_i]) _d%d.ptr[_o%d + _i] = _v%d.v[_i]; }\n", pad, n, t, t, t, t)
	}
	fmt.Fprintf(b, "%s}\n", pad)
	return nil
}

func vecElemBytes(elem ir.Type) uint32 {
	sz, _, _ := ir.TypeSizeAlign(elem, 8, nil, nil)
	return sz
}
