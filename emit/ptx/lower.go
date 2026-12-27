package ptx

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/odvcencio/kuda/ir"
)

func (k *kernel) line(format string, args ...any) {
	fmt.Fprintf(&k.body, "    "+format+"\n", args...)
}

func (k *kernel) temp() string {
	reg := fmt.Sprintf("%%f%d", k.floats)
	k.floats++
	return reg
}

// Ordinary accesses must use the loop index. Row maps may also read
// the first value of an immutable slice dedicated to a broadcast.
func (k *kernel) address(base, index ir.Expr, field string, write bool) (string, error) {
	p, ok := base.(*ir.LocalGet)
	if !ok || k.index < 0 {
		return "", fmt.Errorf("every slice access must use the loop index directly")
	}
	b, ok := k.slices[p.LocalID]
	if !ok || write && !b.writable {
		return "", fmt.Errorf("invalid slice access to %s", k.fn.LocalByID(p.LocalID).Name)
	}
	reg := "base"
	if i, isIndex := index.(*ir.LocalGet); isIndex && i.LocalID == k.index {
		b.indexed = true
	} else if _, block := k.grouped.(*blockMap); block && k.rowVariants && !b.writable && isBroadcastIndex(index) {
		b.broadcast = true
		reg = "arg"
	} else {
		return "", fmt.Errorf("every slice access must use the loop index directly")
	}
	if b.indexed && b.broadcast {
		return "", fmt.Errorf("a broadcast slice cannot also be indexed per element")
	}
	k.slices[p.LocalID] = b
	if b.record == nil && field == "" {
		return fmt.Sprintf("[%%%s%d]", reg, p.LocalID), nil
	}
	if b.record != nil {
		for _, f := range b.record.Fields {
			if f.Name == field {
				return fmt.Sprintf("[%%%s%d+%d]", reg, p.LocalID, f.Offset), nil
			}
		}
	}
	return "", fmt.Errorf("expected a named f32 field of an indexed record")
}

func (k *kernel) access(x *ir.IndexGet, field string) (string, error) {
	if p, ok := k.grouped.(*topKPlan); ok {
		if field != "" {
			return "", fmt.Errorf("top-k requires a scalar f32 load")
		}
		return p.match.load(x, k.index)
	}
	if k.row != nil {
		return k.row.load(k, x, field)
	}
	if k.slices[localID(x.Base)].word {
		return "", fmt.Errorf("cannot load u32 as f32")
	}
	addr, err := k.address(x.Base, x.Index, field, false)
	if err != nil {
		return "", err
	}
	dst := k.temp()
	k.line("ld.global.f32 %s, %s;", dst, addr)
	return dst, nil
}

// Scalar registers of both kinds share the local map. Check the
// declaration as well as the expression before choosing a PTX operand.
func (k *kernel) localValue(x *ir.LocalGet) (string, error) {
	local := k.fn.LocalByID(x.LocalID)
	if x.Ty.Kind != local.Type.Kind {
		return "", fmt.Errorf("local %s declared as %s, used as %s", local.Name, local.Type, x.Ty)
	}
	if v := k.values[x.LocalID]; v != "" {
		return v, nil
	}
	return "", fmt.Errorf("uninitialized local %s", local.Name)
}

func (k *kernel) value(expr ir.Expr) (string, error) {
	if expr == nil || expr.Type().Kind != ir.TypeF32 {
		return "", fmt.Errorf("expected f32 expression, got %T", expr)
	}
	switch x := expr.(type) {
	case *ir.Call:
		switch x.NumericOp {
		case "f32_exp2_approx", "f32_exp_approx":
			if x.IsExtern || x.FuncName != "__kd_num_f32_"+x.NumericOp || len(x.Args) != 1 || k.fn == nil || !slices.Contains(k.fn.Attrs, "fastmath") {
				return "", fmt.Errorf("expected math.%s(x) in an @fastmath kernel", x.NumericOp)
			}
			if x.NumericOp == "f32_exp2_approx" {
				return k.unary("ex2.approx", x.Args[0])
			}
			src, err := k.value(x.Args[0])
			if err != nil {
				return "", err
			}
			dst := k.temp()
			writeExp(&k.body, dst, src)
			return dst, nil
		}
		return k.scalarCall(x)
	case *ir.LocalGet:
		return k.localValue(x)
	case *ir.ConstInt128, *ir.MulHigh:
		return "", fmt.Errorf("ptx: unsupported wide integer expression %T", x)
	case *ir.ConstInt:
		// Unsuffixed integers can take f32 from their assignment context.
		return fmt.Sprintf("0f%08X", math.Float32bits(float32(x.Val))), nil
	case *ir.ConstFloat:
		return fmt.Sprintf("0f%08X", math.Float32bits(float32(x.Val))), nil
	case *ir.IndexGet:
		return k.access(x, "")
	case *ir.FieldGet:
		if rec, ok := x.Base.(*ir.IndexGet); ok {
			return k.access(rec, x.Field)
		}
	case *ir.Unary:
		if x.Op == "-" {
			return k.unary("neg", x.Operand)
		}
	case *ir.Cast:
		if k.row != nil && x.Src != nil && x.Src.Type().Kind == ir.TypeU32 {
			src, err := k.row.word(k, x.Src)
			if err != nil {
				return "", err
			}
			dst := k.temp()
			k.line("cvt.rn.f32.u32 %s, %s;", dst, src)
			return dst, nil
		}
	case *ir.MathUnary:
		switch x.Op {
		case "f32_from_bits":
			// The frontend uses an explicit bit pattern for negative zero.
			if c, ok := x.Arg.(*ir.ConstInt); ok && c.Ty.Kind == ir.TypeU32 && c.Val <= math.MaxUint32 {
				return fmt.Sprintf("0f%08X", c.Val), nil
			}
			if k.row != nil {
				bits, err := k.row.word(k, x.Arg)
				if err != nil {
					return "", err
				}
				dst := k.temp()
				k.line("mov.b32 %s, %s;", dst, bits)
				return dst, nil
			}
		case "f32_sqrt":
			return k.unary("sqrt.rn", x.Arg)
		case "f32_abs":
			return k.unary("abs", x.Arg)
		}
	case *ir.Binary:
		if k.row != nil {
			if f, ok := k.row.matchCentered(x); ok {
				return k.row.unpack(k, f)
			}
		}
		op := map[string]string{"+": "add", "-": "sub", "*": "mul", "/": "div"}[x.Op]
		if op == "" {
			return "", fmt.Errorf("unsupported f32 operator %q", x.Op)
		}
		a, err := k.value(x.Left)
		if err != nil {
			return "", err
		}
		b, err := k.value(x.Right)
		if err != nil {
			return "", err
		}
		dst := k.temp()
		// Explicit rounding prevents the assembler contracting mul and add.
		k.line("%s.rn.f32 %s, %s, %s;", op, dst, a, b)
		return dst, nil
	}
	return "", fmt.Errorf("unsupported f32 expression %T", expr)
}

func (k *kernel) unary(op string, arg ir.Expr) (string, error) {
	src, err := k.value(arg)
	if err != nil {
		return "", err
	}
	dst := k.temp()
	k.line("%s.f32 %s, %s;", op, dst, src)
	return dst, nil
}

func (k *kernel) store(base, index ir.Expr, field string, val ir.Expr) error {
	addr, err := k.address(base, index, field, true)
	if err != nil {
		return err
	}
	if k.slices[localID(base)].word {
		src, err := k.wordValue(val)
		if err != nil {
			return err
		}
		k.line("st.global.u32 %s, %s;", addr, src)
		return nil
	}
	src, err := k.value(val)
	if err != nil {
		return err
	}
	if src[0] != '%' {
		reg := k.temp()
		k.line("mov.f32 %s, %s;", reg, src)
		src = reg
	}
	k.line("st.global.f32 %s, %s;", addr, src)
	return nil
}

func (k *kernel) stmts(body []ir.Stmt) error {
	for _, stmt := range body {
		switch s := stmt.(type) {
		case *ir.LocalSet:
			local := k.fn.LocalByID(s.LocalID)
			if s.LocalID < len(k.fn.Params) || s.LocalID == k.index {
				return fmt.Errorf("expected a private local, got %s", local.Name)
			}
			kind, temp, value := "f32", k.temp, k.value
			if _, ok := k.grouped.(*elementMap); ok && local.Type.Kind == ir.TypeU32 {
				kind, temp, value = "u32", k.wordTemp, k.wordValue
			} else if local.Type.Kind != ir.TypeF32 {
				return fmt.Errorf("unsupported local %s of type %s", local.Name, local.Type)
			}
			src, err := value(s.Val)
			if err != nil {
				return err
			}
			dst := k.values[s.LocalID]
			if dst == "" {
				dst = temp()
				k.values[s.LocalID] = dst
			}
			k.line("mov.%s %s, %s;", kind, dst, src)
		case *ir.IndexSet:
			if err := k.store(s.Base, s.Index, "", s.Val); err != nil {
				return err
			}
		case *ir.FieldSet:
			rec, ok := s.Base.(*ir.IndexGet)
			if !ok {
				return fmt.Errorf("field assignment requires an indexed record")
			}
			if err := k.store(rec.Base, rec.Index, s.Field, s.Val); err != nil {
				return err
			}
		case *ir.If:
			if err := k.branch(s); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported loop statement %T", stmt)
		}
	}
	return nil
}

func (k *kernel) branch(s *ir.If) error {
	cmp, ok := s.Cond.(*ir.Binary)
	if !ok {
		return fmt.Errorf("expected f32 comparison in if")
	}
	// Only != is true when either operand is NaN.
	op := map[string]string{"<": "lt", "<=": "le", ">": "gt", ">=": "ge", "==": "eq", "!=": "neu"}[cmp.Op]
	if op == "" {
		return fmt.Errorf("unsupported comparison %q", cmp.Op)
	}
	a, err := k.value(cmp.Left)
	if err != nil {
		return err
	}
	b, err := k.value(cmp.Right)
	if err != nil {
		return err
	}
	n := k.labels
	k.labels++
	k.line("setp.%s.f32 %%p, %s, %s;", op, a, b)
	k.line("@!%%p bra kd_else%d;", n)
	// Assignments to outer locals update the same registers in either
	// branch. Branch-local declarations are private to that branch.
	outer := k.values
	k.values = maps.Clone(outer)
	if err := k.stmts(s.Then); err != nil {
		return err
	}
	k.line("bra kd_join%d;", n)
	k.line("kd_else%d:", n)
	k.values = maps.Clone(outer)
	if err := k.stmts(s.Else); err != nil {
		return err
	}
	k.line("kd_join%d:", n)
	k.values = outer
	return nil
}
