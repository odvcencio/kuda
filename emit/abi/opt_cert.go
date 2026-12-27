package abi

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"

	"github.com/odvcencio/kuda/ir"
)

var (
	errEvalDivZero = errors.New("div_zero")
	errEvalRemZero = errors.New("rem_zero")
)

func isEvalTrap(err error) bool {
	return errors.Is(err, errEvalDivZero) || errors.Is(err, errEvalRemZero)
}

// OptEquivCertificate attests that unoptimized and optimized Typed MIR modules
// produced identical bit-exact results across deterministic seeded differential vectors.
type OptEquivCertificate struct {
	ModuleName    string      `json:"module_name"`
	Seed          uint64      `json:"seed"`
	VectorsTested int         `json:"vectors_tested"`
	FuncsChecked  []string    `json:"funcs_checked"`
	UnoptDigest   string      `json:"unopt_digest"`
	OptDigest     string      `json:"opt_digest"`
	Equivalent    bool        `json:"equivalent"`
	FirstMismatch string      `json:"first_mismatch,omitempty"`
	OptStats      ir.OptStats `json:"opt_stats"`
}

const optCertVectorsPerFunc = 16
const optCertStepLimit = 100000

type mirVal struct {
	ty   ir.Type
	u64  uint64
	f64  float64
	flds map[string]mirVal
}

type splitMix64 struct{ state uint64 }

func (r *splitMix64) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// BuildOptEquivCert runs deterministic seeded differential vectors comparing pure
// exported scalar/struct functions between unopt and opt using a pure in-memory
// MIR evaluator (zero memfs, zero I/O).
func BuildOptEquivCert(unopt, opt *ir.Module, stats ir.OptStats, seed uint64) (*OptEquivCertificate, error) {
	if unopt == nil || opt == nil {
		return nil, fmt.Errorf("abi: nil module passed to BuildOptEquivCert")
	}
	cert := &OptEquivCertificate{
		ModuleName: unopt.Package,
		Seed:       seed,
		OptStats:   stats,
		Equivalent: true,
	}

	optByName := make(map[string]*ir.Func, len(opt.Funcs))
	for _, fn := range opt.Funcs {
		if fn != nil {
			optByName[fn.Name] = fn
		}
	}

	var names []string
	unoptByName := make(map[string]*ir.Func, len(unopt.Funcs))
	for _, fn := range unopt.Funcs {
		if fn == nil || fn.IsTest || fn.IsVerify || !fn.IsPure() {
			continue
		}
		if !(fn.Pub || fn.ExportName != "") {
			continue
		}
		if !isCertEligibleFunc(fn) {
			continue
		}
		if _, ok := optByName[fn.Name]; !ok {
			cert.Equivalent = false
			if cert.FirstMismatch == "" {
				cert.FirstMismatch = fmt.Sprintf("missing optimized export %s", fn.Name)
			}
			continue
		}
		unoptByName[fn.Name] = fn
		names = append(names, fn.Name)
	}
	sort.Strings(names)

	rng := &splitMix64{state: seed ^ 0x51a7f3c9d0e2b4a1}
	hu := sha256.New()
	ho := sha256.New()

	for _, name := range names {
		uf := unoptByName[name]
		of := optByName[name]
		cert.FuncsChecked = append(cert.FuncsChecked, name)

		for v := 0; v < optCertVectorsPerFunc; v++ {
			args := genSeededArgs(uf.Params, v, rng)
			rvU, errU := evalPureFunc(unopt, uf, args)
			rvO, errO := evalPureFunc(opt, of, args)
			if (errU != nil && !isEvalTrap(errU)) || (errO != nil && !isEvalTrap(errO)) {
				return nil, fmt.Errorf("abi: opt-equiv eval %s vec %d failed (unopt=%v, opt=%v)", name, v, errU, errO)
			}
			var su, so string
			if isEvalTrap(errU) {
				su = "TRAP:" + errU.Error()
			} else {
				su = encodeMirVal(rvU)
			}
			if isEvalTrap(errO) {
				so = "TRAP:" + errO.Error()
			} else {
				so = encodeMirVal(rvO)
			}
			fmt.Fprintf(hu, "%s#%d=%s\n", name, v, su)
			fmt.Fprintf(ho, "%s#%d=%s\n", name, v, so)
			cert.VectorsTested++
			if su != so && cert.Equivalent {
				cert.Equivalent = false
				cert.FirstMismatch = fmt.Sprintf("%s vec#%d: unopt=%s opt=%s", name, v, su, so)
			}
		}
	}

	cert.UnoptDigest = hex.EncodeToString(hu.Sum(nil))
	cert.OptDigest = hex.EncodeToString(ho.Sum(nil))
	if cert.UnoptDigest != cert.OptDigest {
		cert.Equivalent = false
	}
	if cert.VectorsTested == 0 {
		cert.Equivalent = false
		if cert.FirstMismatch == "" {
			cert.FirstMismatch = "no eligible pure exported functions tested (vacuous certificate)"
		}
	}
	return cert, nil
}

func isCertScalarOrStruct(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeBool,
		ir.TypeU8, ir.TypeU16, ir.TypeU32, ir.TypeU64, ir.TypeUsize,
		ir.TypeI8, ir.TypeI16, ir.TypeI32, ir.TypeI64, ir.TypeIsize,
		ir.TypeU16LE, ir.TypeU32LE, ir.TypeU64LE, ir.TypeI16LE, ir.TypeI32LE, ir.TypeI64LE,
		ir.TypeU16BE, ir.TypeU32BE, ir.TypeU64BE, ir.TypeI16BE, ir.TypeI32BE, ir.TypeI64BE,
		ir.TypeDuration, ir.TypeBytes, ir.TypeMoney,
		ir.TypeF32, ir.TypeF64, ir.TypeEnum, ir.TypeStruct:
		return true
	default:
		return false
	}
}

func isCertEligibleFunc(fn *ir.Func) bool {
	if !isCertScalarOrStruct(fn.Ret) && fn.Ret.Kind != ir.TypeVoid {
		return false
	}
	for _, p := range fn.Params {
		if !isCertScalarOrStruct(p.Type) || p.Type.Kind == ir.TypeStruct {
			return false
		}
	}
	return true
}

func genSeededArgs(params []ir.Local, vecIdx int, rng *splitMix64) []mirVal {
	args := make([]mirVal, len(params))
	edgeInts := []int64{0, 1, -1, 2, 7, 100, -100, 10000}
	for i, p := range params {
		var mv mirVal
		mv.ty = p.Type
		switch {
		case p.Type.Kind == ir.TypeBool:
			mv.u64 = (rng.next() ^ uint64(vecIdx+i)) & 1
		case p.Type.IsFloat():
			var fv float64
			switch vecIdx {
			case 0:
				fv = 0
			case 1:
				fv = 1.5
			case 2:
				fv = -2.25
			default:
				fv = float64(int32(rng.next()%2000)-1000) / 16.0
			}
			if p.Type.Kind == ir.TypeF32 {
				mv.f64 = float64(float32(fv))
			} else {
				mv.f64 = fv
			}
		default:
			var iv uint64
			if vecIdx < len(edgeInts) {
				if p.Type.IsSigned() {
					iv = uint64(edgeInts[vecIdx])
				} else if edgeInts[vecIdx] < 0 {
					iv = uint64(-edgeInts[vecIdx])
				} else {
					iv = uint64(edgeInts[vecIdx])
				}
			} else {
				iv = rng.next() % 100000
				if p.Type.IsSigned() && (rng.next()&1) == 1 {
					iv = uint64(-int64(iv))
				}
			}
			mv.u64 = maskToType(iv, p.Type)
		}
		args[i] = mv
	}
	return args
}

func maskToType(u uint64, t ir.Type) uint64 {
	switch t.EffectiveKind() {
	case ir.TypeBool:
		if u != 0 {
			return 1
		}
		return 0
	case ir.TypeU8, ir.TypeI8:
		return u & 0xFF
	case ir.TypeU16, ir.TypeI16:
		return u & 0xFFFF
	case ir.TypeU32, ir.TypeI32, ir.TypeEnum:
		return u & 0xFFFFFFFF
	default:
		return u
	}
}

func signExtend(u uint64, t ir.Type) int64 {
	switch t.EffectiveKind() {
	case ir.TypeI8:
		return int64(int8(u))
	case ir.TypeI16:
		return int64(int16(u))
	case ir.TypeI32:
		return int64(int32(u))
	default:
		return int64(u)
	}
}

func encodeMirVal(v mirVal) string {
	switch {
	case v.ty.Kind == ir.TypeVoid:
		return "void"
	case v.ty.IsFloat():
		var buf [8]byte
		if v.ty.Kind == ir.TypeF32 {
			binary.LittleEndian.PutUint32(buf[:4], math.Float32bits(float32(v.f64)))
			return fmt.Sprintf("f32:%08x", binary.LittleEndian.Uint32(buf[:4]))
		}
		binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v.f64))
		return fmt.Sprintf("f64:%016x", binary.LittleEndian.Uint64(buf[:]))
	case v.ty.Kind == ir.TypeStruct:
		keys := make([]string, 0, len(v.flds))
		for k := range v.flds {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := "struct{"
		for i, k := range keys {
			if i > 0 {
				out += ","
			}
			out += k + "=" + encodeMirVal(v.flds[k])
		}
		return out + "}"
	default:
		return fmt.Sprintf("i:%016x", maskToType(v.u64, v.ty))
	}
}

type evalCtrl uint8

const (
	ctrlNone evalCtrl = iota
	ctrlReturn
	ctrlBreak
	ctrlContinue
)

type evalState struct {
	mod    *ir.Module
	steps  int
	retVal mirVal
	ctrl   evalCtrl
}

func evalPureFunc(mod *ir.Module, fn *ir.Func, args []mirVal) (mirVal, error) {
	st := &evalState{mod: mod}
	return st.call(fn, args, 0)
}

func (st *evalState) call(fn *ir.Func, args []mirVal, depth int) (mirVal, error) {
	if depth > 32 {
		return mirVal{}, fmt.Errorf("call depth exceeded in %s", fn.Name)
	}
	locals := make(map[int]mirVal, len(fn.Params)+len(fn.Locals))
	for i, p := range fn.Params {
		if i < len(args) {
			locals[p.ID] = args[i]
		} else {
			locals[p.ID] = mirVal{ty: p.Type}
		}
	}
	for _, l := range fn.Locals {
		locals[l.ID] = mirVal{ty: l.Type}
	}
	savedCtrl, savedRet := st.ctrl, st.retVal
	st.ctrl = ctrlNone
	st.retVal = mirVal{ty: fn.Ret}
	if err := st.execStmts(fn.Body, locals, depth); err != nil {
		return mirVal{}, err
	}
	out := st.retVal
	st.ctrl = savedCtrl
	st.retVal = savedRet
	return out, nil
}

func (st *evalState) execStmts(ss []ir.Stmt, locals map[int]mirVal, depth int) error {
	for _, s := range ss {
		st.steps++
		if st.steps > optCertStepLimit {
			return fmt.Errorf("step limit exceeded")
		}
		switch x := s.(type) {
		case *ir.LocalSet:
			v, err := st.evalExpr(x.Val, locals, depth)
			if err != nil {
				return err
			}
			v.ty = locals[x.LocalID].ty
			if v.ty.Kind == ir.TypeInvalid {
				v.ty = x.Val.Type()
			}
			locals[x.LocalID] = v
		case *ir.Return:
			if x.Val != nil {
				v, err := st.evalExpr(x.Val, locals, depth)
				if err != nil {
					return err
				}
				st.retVal = v
			}
			st.ctrl = ctrlReturn
			return nil
		case *ir.Break:
			st.ctrl = ctrlBreak
			return nil
		case *ir.Continue:
			st.ctrl = ctrlContinue
			return nil
		case *ir.Eval:
			if _, err := st.evalExpr(x.Expr, locals, depth); err != nil {
				return err
			}
		case *ir.If:
			cv, err := st.evalExpr(x.Cond, locals, depth)
			if err != nil {
				return err
			}
			if cv.u64 != 0 {
				if err := st.execStmts(x.Then, locals, depth); err != nil {
					return err
				}
			} else if len(x.Else) > 0 {
				if err := st.execStmts(x.Else, locals, depth); err != nil {
					return err
				}
			}
			if st.ctrl != ctrlNone {
				return nil
			}
		case *ir.While:
			for {
				st.steps++
				if st.steps > optCertStepLimit {
					return fmt.Errorf("while step limit exceeded")
				}
				cv, err := st.evalExpr(x.Cond, locals, depth)
				if err != nil {
					return err
				}
				if cv.u64 == 0 {
					break
				}
				if err := st.execStmts(x.Body, locals, depth); err != nil {
					return err
				}
				if st.ctrl == ctrlBreak {
					st.ctrl = ctrlNone
					break
				}
				if st.ctrl == ctrlContinue {
					st.ctrl = ctrlNone
					continue
				}
				if st.ctrl == ctrlReturn {
					return nil
				}
			}
		case *ir.ForRange:
			sv, err := st.evalExpr(x.Start, locals, depth)
			if err != nil {
				return err
			}
			ev, err := st.evalExpr(x.End, locals, depth)
			if err != nil {
				return err
			}
			itemTy := locals[x.ItemID].ty
			cur := signExtend(sv.u64, itemTy)
			end := signExtend(ev.u64, itemTy)
			for (x.Inclusive && cur <= end) || (!x.Inclusive && cur < end) {
				locals[x.ItemID] = mirVal{ty: itemTy, u64: maskToType(uint64(cur), itemTy)}
				if err := st.execStmts(x.Body, locals, depth); err != nil {
					return err
				}
				if st.ctrl == ctrlBreak {
					st.ctrl = ctrlNone
					break
				}
				if st.ctrl == ctrlContinue {
					st.ctrl = ctrlNone
				} else if st.ctrl == ctrlReturn {
					return nil
				}
				cur++
			}
		case *ir.Switch:
			sv, err := st.evalExpr(x.Scrutinee, locals, depth)
			if err != nil {
				return err
			}
			matched := false
			for _, cs := range x.Cases {
				for _, tv := range cs.TagValues {
					if int64(sv.u64) == tv || signExtend(sv.u64, x.Scrutinee.Type()) == tv {
						matched = true
						break
					}
				}
				if matched {
					if err := st.execStmts(cs.Body, locals, depth); err != nil {
						return err
					}
					break
				}
			}
			if !matched && len(x.Default) > 0 {
				if err := st.execStmts(x.Default, locals, depth); err != nil {
					return err
				}
			}
			if st.ctrl != ctrlNone {
				return nil
			}
		case *ir.ArenaBlock:
			if err := st.execStmts(x.Body, locals, depth); err != nil {
				return err
			}
			if st.ctrl != ctrlNone {
				return nil
			}
		default:
			return fmt.Errorf("unsupported stmt %T in opt-equiv evaluator", s)
		}
	}
	return nil
}

func (st *evalState) evalExpr(e ir.Expr, locals map[int]mirVal, depth int) (mirVal, error) {
	switch x := e.(type) {
	case *ir.ConstInt:
		return mirVal{ty: x.Ty, u64: maskToType(x.Val, x.Ty)}, nil
	case *ir.ConstFloat:
		fv := x.Val
		if x.Ty.Kind == ir.TypeF32 {
			fv = float64(float32(fv))
		}
		return mirVal{ty: x.Ty, f64: fv}, nil
	case *ir.ConstBool:
		var u uint64
		if x.Val {
			u = 1
		}
		return mirVal{ty: ir.TyBool, u64: u}, nil
	case *ir.LocalGet:
		return locals[x.LocalID], nil
	case *ir.GlobalGet:
		for _, g := range st.mod.Globals {
			if g.ID == x.GlobalID {
				return mirVal{ty: g.Type, u64: g.InitU64, f64: g.InitF64}, nil
			}
		}
		return mirVal{}, fmt.Errorf("unknown global %d", x.GlobalID)
	case *ir.Unary:
		ov, err := st.evalExpr(x.Operand, locals, depth)
		if err != nil {
			return mirVal{}, err
		}
		switch x.Op {
		case "-":
			if x.Ty.IsFloat() {
				return mirVal{ty: x.Ty, f64: -ov.f64}, nil
			}
			return mirVal{ty: x.Ty, u64: maskToType(0-ov.u64, x.Ty)}, nil
		case "!":
			var r uint64
			if ov.u64 == 0 {
				r = 1
			}
			return mirVal{ty: ir.TyBool, u64: r}, nil
		case "~":
			return mirVal{ty: x.Ty, u64: maskToType(^ov.u64, x.Ty)}, nil
		default:
			return mirVal{}, fmt.Errorf("unsupported unary %q", x.Op)
		}
	case *ir.Binary:
		if x.Op == "&&" {
			lv, err := st.evalExpr(x.Left, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			if lv.u64 == 0 {
				return mirVal{ty: ir.TyBool, u64: 0}, nil
			}
			rv, err := st.evalExpr(x.Right, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			var r uint64
			if rv.u64 != 0 {
				r = 1
			}
			return mirVal{ty: ir.TyBool, u64: r}, nil
		}
		if x.Op == "||" {
			lv, err := st.evalExpr(x.Left, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			if lv.u64 != 0 {
				return mirVal{ty: ir.TyBool, u64: 1}, nil
			}
			rv, err := st.evalExpr(x.Right, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			var r uint64
			if rv.u64 != 0 {
				r = 1
			}
			return mirVal{ty: ir.TyBool, u64: r}, nil
		}
		lv, err := st.evalExpr(x.Left, locals, depth)
		if err != nil {
			return mirVal{}, err
		}
		rv, err := st.evalExpr(x.Right, locals, depth)
		if err != nil {
			return mirVal{}, err
		}
		return evalBinaryVal(x.Op, lv, rv, x.Ty)
	case *ir.Cast:
		sv, err := st.evalExpr(x.Src, locals, depth)
		if err != nil {
			return mirVal{}, err
		}
		if x.DstTy.IsFloat() {
			var fv float64
			if sv.ty.IsFloat() {
				fv = sv.f64
			} else if sv.ty.IsSigned() {
				fv = float64(signExtend(sv.u64, sv.ty))
			} else {
				fv = float64(sv.u64)
			}
			if x.DstTy.Kind == ir.TypeF32 {
				fv = float64(float32(fv))
			}
			return mirVal{ty: x.DstTy, f64: fv}, nil
		}
		if sv.ty.IsFloat() {
			if x.DstTy.IsSigned() {
				return mirVal{ty: x.DstTy, u64: maskToType(uint64(int64(sv.f64)), x.DstTy)}, nil
			}
			return mirVal{ty: x.DstTy, u64: maskToType(uint64(sv.f64), x.DstTy)}, nil
		}
		return mirVal{ty: x.DstTy, u64: maskToType(sv.u64, x.DstTy)}, nil
	case *ir.StructLit:
		flds := make(map[string]mirVal, len(x.Fields))
		for _, f := range x.Fields {
			fv, err := st.evalExpr(f.Val, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			flds[f.Name] = fv
		}
		return mirVal{ty: x.Ty, flds: flds}, nil
	case *ir.TupleLit:
		flds := make(map[string]mirVal, len(x.Elems))
		for i, el := range x.Elems {
			fv, err := st.evalExpr(el, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			flds[fmt.Sprintf("f%d", i)] = fv
		}
		return mirVal{ty: x.Ty, flds: flds}, nil
	case *ir.TupleGet:
		bv, err := st.evalExpr(x.Base, locals, depth)
		if err != nil {
			return mirVal{}, err
		}
		if fv, ok := bv.flds[fmt.Sprintf("f%d", x.Index)]; ok {
			return fv, nil
		}
		return mirVal{ty: x.Ty}, nil
	case *ir.FieldGet:
		bv, err := st.evalExpr(x.Base, locals, depth)
		if err != nil {
			return mirVal{}, err
		}
		if fv, ok := bv.flds[x.Field]; ok {
			return fv, nil
		}
		return mirVal{ty: x.Ty}, nil
	case *ir.Call:
		callee := st.mod.FuncByName(x.FuncName)
		if callee == nil {
			return mirVal{}, fmt.Errorf("unresolved pure call %q", x.FuncName)
		}
		cargs := make([]mirVal, len(x.Args))
		for i, a := range x.Args {
			av, err := st.evalExpr(a, locals, depth)
			if err != nil {
				return mirVal{}, err
			}
			cargs[i] = av
		}
		return st.call(callee, cargs, depth+1)
	default:
		return mirVal{}, fmt.Errorf("unsupported expr %T in opt-equiv evaluator", e)
	}
}

func evalBinaryVal(op string, l, r mirVal, ty ir.Type) (mirVal, error) {
	bval := func(b bool) mirVal {
		var u uint64
		if b {
			u = 1
		}
		return mirVal{ty: ir.TyBool, u64: u}
	}
	if l.ty.IsFloat() || r.ty.IsFloat() {
		lf, rf := l.f64, r.f64
		switch op {
		case "+":
			return mirVal{ty: ty, f64: lf + rf}, nil
		case "-":
			return mirVal{ty: ty, f64: lf - rf}, nil
		case "*":
			return mirVal{ty: ty, f64: lf * rf}, nil
		case "/":
			return mirVal{ty: ty, f64: lf / rf}, nil
		case "==":
			return bval(lf == rf), nil
		case "!=":
			return bval(lf != rf), nil
		case "<":
			return bval(lf < rf), nil
		case "<=":
			return bval(lf <= rf), nil
		case ">":
			return bval(lf > rf), nil
		case ">=":
			return bval(lf >= rf), nil
		}
	}
	lu, ru := maskToType(l.u64, l.ty), maskToType(r.u64, r.ty)
	ls, rs := signExtend(lu, l.ty), signExtend(ru, r.ty)
	signed := l.ty.IsSigned()
	switch op {
	case "+":
		return mirVal{ty: ty, u64: maskToType(lu+ru, ty)}, nil
	case "-":
		return mirVal{ty: ty, u64: maskToType(lu-ru, ty)}, nil
	case "*":
		return mirVal{ty: ty, u64: maskToType(lu*ru, ty)}, nil
	case "/":
		if ru == 0 {
			return mirVal{}, errEvalDivZero
		}
		if signed {
			return mirVal{ty: ty, u64: maskToType(uint64(ls/rs), ty)}, nil
		}
		return mirVal{ty: ty, u64: maskToType(lu/ru, ty)}, nil
	case "%":
		if ru == 0 {
			return mirVal{}, errEvalRemZero
		}
		if signed {
			return mirVal{ty: ty, u64: maskToType(uint64(ls%rs), ty)}, nil
		}
		return mirVal{ty: ty, u64: maskToType(lu%ru, ty)}, nil
	case "&":
		return mirVal{ty: ty, u64: maskToType(lu&ru, ty)}, nil
	case "|":
		return mirVal{ty: ty, u64: maskToType(lu|ru, ty)}, nil
	case "^":
		return mirVal{ty: ty, u64: maskToType(lu^ru, ty)}, nil
	case "<<":
		return mirVal{ty: ty, u64: maskToType(lu<<(ru&63), ty)}, nil
	case ">>":
		if signed {
			return mirVal{ty: ty, u64: maskToType(uint64(ls>>(ru&63)), ty)}, nil
		}
		return mirVal{ty: ty, u64: maskToType(lu>>(ru&63), ty)}, nil
	case "==":
		return bval(lu == ru), nil
	case "!=":
		return bval(lu != ru), nil
	case "<":
		if signed {
			return bval(ls < rs), nil
		}
		return bval(lu < ru), nil
	case "<=":
		if signed {
			return bval(ls <= rs), nil
		}
		return bval(lu <= ru), nil
	case ">":
		if signed {
			return bval(ls > rs), nil
		}
		return bval(lu > ru), nil
	case ">=":
		if signed {
			return bval(ls >= rs), nil
		}
		return bval(lu >= ru), nil
	default:
		return mirVal{}, fmt.Errorf("unsupported binary op %q", op)
	}
}
