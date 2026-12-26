package sci

import "math"

// =========================================================================
// Forward-Mode Dual<f64> Automatic Differentiation
// =========================================================================

// Dual represents a first-order dual number (Val + Der*ε, ε^2 = 0) for exact
// forward-mode automatic differentiation with zero heap allocations.
type Dual struct {
	Val float64
	Der float64
}

func DualConst(v float64) Dual       { return Dual{Val: v, Der: 0} }
func DualVar(v float64) Dual         { return Dual{Val: v, Der: 1} }
func (a Dual) Add(b Dual) Dual       { return Dual{a.Val + b.Val, a.Der + b.Der} }
func (a Dual) Sub(b Dual) Dual       { return Dual{a.Val - b.Val, a.Der - b.Der} }
func (a Dual) Neg() Dual             { return Dual{-a.Val, -a.Der} }
func (a Dual) Scale(s float64) Dual  { return Dual{a.Val * s, a.Der * s} }
func (a Dual) Mul(b Dual) Dual       { return Dual{a.Val * b.Val, a.Der*b.valOr(b) + a.Val*b.Der} }
func (a Dual) valOr(b Dual) float64  { return b.Val }
func (a Dual) Square() Dual          { return Dual{a.Val * a.Val, 2.0 * a.Val * a.Der} }

func (a Dual) Div(b Dual) Dual {
	inv := 1.0 / b.Val
	return Dual{a.Val * inv, (a.Der*b.Val - a.Val*b.Der) * inv * inv}
}

func (a Dual) Sqrt() Dual {
	s := math.Sqrt(a.Val)
	return Dual{s, a.Der / (2.0 * s)}
}

func (a Dual) Exp() Dual {
	e := math.Exp(a.Val)
	return Dual{e, a.Der * e}
}

func (a Dual) Log() Dual {
	return Dual{math.Log(a.Val), a.Der / a.Val}
}

func (a Dual) Sin() Dual {
	s, c := math.Sincos(a.Val)
	return Dual{s, a.Der * c}
}

func (a Dual) Cos() Dual {
	s, c := math.Sincos(a.Val)
	return Dual{c, -a.Der * s}
}

func (a Dual) Tanh() Dual {
	t := math.Tanh(a.Val)
	return Dual{t, a.Der * (1.0 - t*t)}
}

func (a Dual) Sigmoid() Dual {
	s := 1.0 / (1.0 + math.Exp(-a.Val))
	return Dual{s, a.Der * s * (1.0 - s)}
}

func (a Dual) ReLU() Dual {
	if a.Val > 0 {
		return a
	}
	return Dual{}
}

func (a Dual) Pow(p float64) Dual {
	return Dual{math.Pow(a.Val, p), a.Der * p * math.Pow(a.Val, p-1)}
}

// ForwardGrad computes the exact gradient of a scalar objective fn([]Dual) Dual
// at x into gradOut using forward-mode Dual numbers (0 allocs when work != nil).
func ForwardGrad(fn func([]Dual) Dual, x, gradOut []float64, work []Dual) float64 {
	n := len(x)
	if len(work) < n {
		work = make([]Dual, n)
	}
	work = work[:n]
	var val float64
	for d := 0; d < n; d++ {
		for i := 0; i < n; i++ {
			if i == d {
				work[i] = Dual{Val: x[i], Der: 1.0}
			} else {
				work[i] = Dual{Val: x[i], Der: 0.0}
			}
		}
		res := fn(work)
		if d == 0 {
			val = res.Val
		}
		gradOut[d] = res.Der
	}
	return val
}

// RosenbrockValue evaluates the N-D Rosenbrock benchmark objective.
func RosenbrockValue(x []float64) float64 {
	var sum float64
	for i := 0; i+1 < len(x); i++ {
		t1 := x[i+1] - x[i]*x[i]
		t2 := 1.0 - x[i]
		sum += 100.0*t1*t1 + t2*t2
	}
	return sum
}

// DualRosenbrockGrad evaluates the N-D Rosenbrock objective and its exact
// forward-mode Dual gradient into gradOut with 0 heap allocations.
func DualRosenbrockGrad(x, gradOut []float64) float64 {
	n := len(x)
	var fval float64
	for d := 0; d < n; d++ {
		sum := Dual{}
		for i := 0; i+1 < n; i++ {
			var di, di1 float64
			if i == d {
				di = 1.0
			}
			if i+1 == d {
				di1 = 1.0
			}
			xi := Dual{Val: x[i], Der: di}
			xi1 := Dual{Val: x[i+1], Der: di1}
			t1 := xi1.Sub(xi.Square())
			t2 := DualConst(1.0).Sub(xi)
			sum = sum.Add(t1.Square().Scale(100.0)).Add(t2.Square())
		}
		if d == 0 {
			fval = sum.Val
		}
		gradOut[d] = sum.Der
	}
	return fval
}

// =========================================================================
// Zero-GC Arena Reverse-Mode Autodiff (Tape / Grad)
// =========================================================================

// TapeOp identifies an elementary differentiable operation on a Tape.
type TapeOp uint8

const (
	OpVar TapeOp = iota
	OpAdd
	OpSub
	OpMul
	OpDiv
	OpSquare
	OpSqrt
	OpExp
	OpLog
	OpSin
	OpCos
	OpTanh
	OpSigmoid
	OpReLU
	OpScale
)

// NodeID is a compact 32-bit handle into a Tape's flat Arena-backed arrays.
type NodeID int32

// Tape is a zero-GC reverse-mode automatic differentiation Wengert tape
// allocated once inside a deterministic *Arena. Reset() reuses all memory
// across iterations with 0 B/op and 0 allocs/op.
type Tape struct {
	op   []uint8
	lhs  []int32
	rhs  []int32
	val  []float64
	grad []float64
	aux  []float64
	len  int
	cap  int
}

// NewTape allocates a fixed-capacity reverse-mode Tape inside arena.
func NewTape(arena *Arena, capacity int) (*Tape, error) {
	if capacity <= 0 {
		return nil, ErrInvalidShape
	}
	var op []uint8
	var lhs, rhs []int32
	var val, grad, aux []float64
	var err error
	if arena != nil {
		if op, err = arena.AllocU8(capacity); err != nil {
			return nil, err
		}
		if lhs, err = arena.AllocI32Raw(capacity); err != nil {
			return nil, err
		}
		if rhs, err = arena.AllocI32Raw(capacity); err != nil {
			return nil, err
		}
		if val, err = arena.AllocF64Raw(capacity); err != nil {
			return nil, err
		}
		if grad, err = arena.AllocF64Raw(capacity); err != nil {
			return nil, err
		}
		if aux, err = arena.AllocF64Raw(capacity); err != nil {
			return nil, err
		}
	} else {
		op = make([]uint8, capacity)
		lhs = make([]int32, capacity)
		rhs = make([]int32, capacity)
		val = make([]float64, capacity)
		grad = make([]float64, capacity)
		aux = make([]float64, capacity)
	}
	return &Tape{
		op: op, lhs: lhs, rhs: rhs, val: val, grad: grad, aux: aux, cap: capacity,
	}, nil
}

// Reset rewinds the tape length to 0 without freeing or reallocating memory.
func (t *Tape) Reset()   { t.len = 0 }
func (t *Tape) Len() int { return t.len }
func (t *Tape) Cap() int { return t.cap }

func (t *Tape) push(op TapeOp, l, r NodeID, v, aux float64) NodeID {
	id := t.len
	if id >= t.cap {
		panic("sci: autodiff tape capacity exceeded")
	}
	t.len = id + 1
	t.op[id] = uint8(op)
	t.lhs[id] = int32(l)
	t.rhs[id] = int32(r)
	t.val[id] = v
	t.grad[id] = 0
	t.aux[id] = aux
	return NodeID(id)
}

func (t *Tape) Val(id NodeID) float64  { return t.val[id] }
func (t *Tape) Grad(id NodeID) float64 { return t.grad[id] }

func (t *Tape) Var(v float64) NodeID        { return t.push(OpVar, -1, -1, v, 0) }
func (t *Tape) Const(v float64) NodeID      { return t.push(OpVar, -1, -1, v, 0) }
func (t *Tape) Add(a, b NodeID) NodeID      { return t.push(OpAdd, a, b, t.val[a]+t.val[b], 0) }
func (t *Tape) Sub(a, b NodeID) NodeID      { return t.push(OpSub, a, b, t.val[a]-t.val[b], 0) }
func (t *Tape) Mul(a, b NodeID) NodeID      { return t.push(OpMul, a, b, t.val[a]*t.val[b], 0) }
func (t *Tape) Div(a, b NodeID) NodeID      { return t.push(OpDiv, a, b, t.val[a]/t.val[b], 0) }
func (t *Tape) Square(a NodeID) NodeID      { v := t.val[a]; return t.push(OpSquare, a, -1, v*v, 0) }
func (t *Tape) Sqrt(a NodeID) NodeID        { return t.push(OpSqrt, a, -1, math.Sqrt(t.val[a]), 0) }
func (t *Tape) Exp(a NodeID) NodeID         { return t.push(OpExp, a, -1, math.Exp(t.val[a]), 0) }
func (t *Tape) Log(a NodeID) NodeID         { return t.push(OpLog, a, -1, math.Log(t.val[a]), 0) }
func (t *Tape) Sin(a NodeID) NodeID         { return t.push(OpSin, a, -1, math.Sin(t.val[a]), 0) }
func (t *Tape) Cos(a NodeID) NodeID         { return t.push(OpCos, a, -1, math.Cos(t.val[a]), 0) }
func (t *Tape) Tanh(a NodeID) NodeID        { return t.push(OpTanh, a, -1, math.Tanh(t.val[a]), 0) }
func (t *Tape) Scale(a NodeID, s float64) NodeID {
	return t.push(OpScale, a, -1, t.val[a]*s, s)
}

func (t *Tape) Sigmoid(a NodeID) NodeID {
	s := 1.0 / (1.0 + math.Exp(-t.val[a]))
	return t.push(OpSigmoid, a, -1, s, 0)
}

func (t *Tape) ReLU(a NodeID) NodeID {
	v := t.val[a]
	if v < 0 {
		v = 0
	}
	return t.push(OpReLU, a, -1, v, 0)
}

// Backward runs reverse-mode adjoint propagation from root (setting d(root)/d(root) = 1).
// Zero heap allocations.
func (t *Tape) Backward(root NodeID) {
	clear(t.grad[:t.len])
	t.grad[root] = 1.0
	for i := int(root); i >= 0; i-- {
		g := t.grad[i]
		if g == 0 {
			continue
		}
		l := t.lhs[i]
		r := t.rhs[i]
		switch TapeOp(t.op[i]) {
		case OpAdd:
			t.grad[l] += g
			t.grad[r] += g
		case OpSub:
			t.grad[l] += g
			t.grad[r] -= g
		case OpMul:
			t.grad[l] += g * t.val[r]
			t.grad[r] += g * t.val[l]
		case OpDiv:
			vr := t.val[r]
			inv := 1.0 / vr
			t.grad[l] += g * inv
			t.grad[r] -= g * t.val[l] * inv * inv
		case OpSquare:
			t.grad[l] += g * 2.0 * t.val[l]
		case OpSqrt:
			t.grad[l] += g / (2.0 * t.val[i])
		case OpExp:
			t.grad[l] += g * t.val[i]
		case OpLog:
			t.grad[l] += g / t.val[l]
		case OpSin:
			t.grad[l] += g * math.Cos(t.val[l])
		case OpCos:
			t.grad[l] -= g * math.Sin(t.val[l])
		case OpTanh:
			tv := t.val[i]
			t.grad[l] += g * (1.0 - tv*tv)
		case OpSigmoid:
			sv := t.val[i]
			t.grad[l] += g * sv * (1.0 - sv)
		case OpReLU:
			if t.val[l] > 0 {
				t.grad[l] += g
			}
		case OpScale:
			t.grad[l] += g * t.aux[i]
		}
	}
}

// TapeRosenbrockGrad differentiates the N-D Rosenbrock objective via reverse-mode
// Tape in O(N) time (vs O(N^2) for forward mode) with 0 heap allocations.
func TapeRosenbrockGrad(t *Tape, x, gradOut []float64) float64 {
	t.Reset()
	n := len(x)
	base := t.len
	for i := 0; i < n; i++ {
		t.Var(x[i])
	}
	one := t.Const(1.0)
	var sum NodeID
	hasSum := false
	for i := 0; i+1 < n; i++ {
		xi := NodeID(base + i)
		xi1 := NodeID(base + i + 1)
		t1 := t.Sub(xi1, t.Square(xi))
		t2 := t.Sub(one, xi)
		term := t.Add(t.Scale(t.Square(t1), 100.0), t.Square(t2))
		if !hasSum {
			sum = term
			hasSum = true
		} else {
			sum = t.Add(sum, term)
		}
	}
	t.Backward(sum)
	for i := 0; i < n; i++ {
		gradOut[i] = t.Grad(NodeID(base + i))
	}
	return t.Val(sum)
}

// =========================================================================
// Zero-GC Arena 2-Layer MLP Forward + Reverse-Mode Backward Pass
// =========================================================================

// MLP2Params holds parameter slices for a 2-layer MLP:
//
//	h = tanh(X * W1^T + b1)   where X:[B, Din], W1:[H, Din], b1:[H]
//	y = h * W2^T + b2         where W2:[Dout, H], b2:[Dout]
//	L = (1 / (B * Dout)) * sum((y - target)^2)
type MLP2Params struct {
	Din, H, Dout int
	W1           []float64 // [H * Din]
	B1           []float64 // [H]
	W2           []float64 // [Dout * H]
	B2           []float64 // [Dout]
}

// MLP2Grads holds accumulated parameter gradients matching MLP2Params.
type MLP2Grads struct {
	DW1 []float64 // [H * Din]
	DB1 []float64 // [H]
	DW2 []float64 // [Dout * H]
	DB2 []float64 // [Dout]
}

// MLP2Loss computes forward-only MSE loss for a batch X:[B, Din], target:[B, Dout].
func MLP2Loss(p MLP2Params, batch int, x, target []float64, scratch *Arena) (float64, error) {
	mark := 0
	var h []float64
	var err error
	if scratch != nil {
		mark = scratch.Mark()
		h, err = scratch.AllocF64Raw(p.H)
		if err != nil {
			return 0, err
		}
		defer scratch.Restore(mark)
	} else {
		h = make([]float64, p.H)
	}
	var loss float64
	for s := 0; s < batch; s++ {
		xs := x[s*p.Din : (s+1)*p.Din]
		for j := 0; j < p.H; j++ {
			z := p.B1[j] + dotF64Kernel(p.W1[j*p.Din:(j+1)*p.Din], xs, p.Din)
			h[j] = math.Tanh(z)
		}
		ts := target[s*p.Dout : (s+1)*p.Dout]
		for o := 0; o < p.Dout; o++ {
			pred := p.B2[o] + dotF64Kernel(p.W2[o*p.H:(o+1)*p.H], h, p.H)
			diff := pred - ts[o]
			loss += diff * diff
		}
	}
	return loss / float64(batch*p.Dout), nil
}

// MLP2ForwardBackward computes exact MSE loss and reverse-mode parameter
// gradients (DW1, DB1, DW2, DB2) inside scratch *Arena with 0 heap allocations.
// Matches `c23/kuda_sci.h` `kuda_mlp2_fwd_bwd` and uses AVX2+FMA `dotF64` / `axpyF64`.
func MLP2ForwardBackward(p MLP2Params, g MLP2Grads, batch int, x, target []float64, scratch *Arena) (float64, error) {
	return mlp2FwdBwdImpl(p, g, batch, x, target, scratch, false)
}

// MLP2ForwardBackwardPureGo is the pure-Go reference implementation of MLP2ForwardBackward.
func MLP2ForwardBackwardPureGo(p MLP2Params, g MLP2Grads, batch int, x, target []float64, scratch *Arena) (float64, error) {
	return mlp2FwdBwdImpl(p, g, batch, x, target, scratch, true)
}

func mlp2FwdBwdImpl(p MLP2Params, g MLP2Grads, batch int, x, target []float64, scratch *Arena, forcePureGo bool) (float64, error) {
	if batch <= 0 || p.Din <= 0 || p.H <= 0 || p.Dout <= 0 {
		return 0, ErrDimensionMismatch
	}
	if len(x) < batch*p.Din || len(target) < batch*p.Dout ||
		len(p.W1) < p.H*p.Din || len(p.B1) < p.H || len(p.W2) < p.Dout*p.H || len(p.B2) < p.Dout ||
		len(g.DW1) < p.H*p.Din || len(g.DB1) < p.H || len(g.DW2) < p.Dout*p.H || len(g.DB2) < p.Dout {
		return 0, ErrDimensionMismatch
	}

	var hAct, dy, dh []float64
	if scratch != nil {
		mark := scratch.Mark()
		var err error
		if hAct, err = scratch.AllocF64Raw(batch * p.H); err != nil {
			scratch.Restore(mark)
			return 0, err
		}
		if dy, err = scratch.AllocF64Raw(batch * p.Dout); err != nil {
			scratch.Restore(mark)
			return 0, err
		}
		if dh, err = scratch.AllocF64Raw(p.H); err != nil {
			scratch.Restore(mark)
			return 0, err
		}
		defer scratch.Restore(mark)
	} else {
		hAct = make([]float64, batch*p.H)
		dy = make([]float64, batch*p.Dout)
		dh = make([]float64, p.H)
	}

	clear(g.DW1[:p.H*p.Din])
	clear(g.DB1[:p.H])
	clear(g.DW2[:p.Dout*p.H])
	clear(g.DB2[:p.Dout])

	dot := dotF64Kernel
	axpy := axpyF64Kernel
	if forcePureGo {
		dot = pureGoDotF64
		axpy = pureGoAxpyF64
	}

	invBD := 1.0 / float64(batch*p.Dout)
	var loss float64

	// Forward pass
	for s := 0; s < batch; s++ {
		xs := x[s*p.Din : (s+1)*p.Din]
		hs := hAct[s*p.H : (s+1)*p.H]
		for j := 0; j < p.H; j++ {
			z := p.B1[j] + dot(p.W1[j*p.Din:(j+1)*p.Din], xs, p.Din)
			hs[j] = math.Tanh(z)
		}
		ts := target[s*p.Dout : (s+1)*p.Dout]
		dys := dy[s*p.Dout : (s+1)*p.Dout]
		for o := 0; o < p.Dout; o++ {
			pred := p.B2[o] + dot(p.W2[o*p.H:(o+1)*p.H], hs, p.H)
			diff := pred - ts[o]
			loss += diff * diff
			dys[o] = 2.0 * diff * invBD
		}
	}
	loss *= invBD

	// Reverse-mode backward pass
	for s := 0; s < batch; s++ {
		xs := x[s*p.Din : (s+1)*p.Din]
		hs := hAct[s*p.H : (s+1)*p.H]
		dys := dy[s*p.Dout : (s+1)*p.Dout]
		clear(dh)

		for o := 0; o < p.Dout; o++ {
			goVal := dys[o]
			g.DB2[o] += goVal
			axpy(goVal, hs, g.DW2[o*p.H:(o+1)*p.H], p.H)
			axpy(goVal, p.W2[o*p.H:(o+1)*p.H], dh, p.H)
		}
		for j := 0; j < p.H; j++ {
			hv := hs[j]
			dz := dh[j] * (1.0 - hv*hv)
			g.DB1[j] += dz
			axpy(dz, xs, g.DW1[j*p.Din:(j+1)*p.Din], p.Din)
		}
	}
	return loss, nil
}

// TapeMLP2ForwardBackward differentiates the exact same 2-layer MLP through the
// general scalar reverse-mode Tape inside a fixed Arena (zero heap churn),
// verifying exact agreement between the general Tape AD engine and fused MLP2.
func TapeMLP2ForwardBackward(t *Tape, p MLP2Params, g MLP2Grads, batch int, x, target []float64) float64 {
	t.Reset()
	w1Base := t.len
	for i := 0; i < p.H*p.Din; i++ {
		t.Var(p.W1[i])
	}
	b1Base := t.len
	for i := 0; i < p.H; i++ {
		t.Var(p.B1[i])
	}
	w2Base := t.len
	for i := 0; i < p.Dout*p.H; i++ {
		t.Var(p.W2[i])
	}
	b2Base := t.len
	for i := 0; i < p.Dout; i++ {
		t.Var(p.B2[i])
	}

	var totalSq NodeID
	hasTotal := false
	// Stack-sized hidden buffer for small/medium MLPs, zero heap alloc up to H<=256
	var hStack [256]NodeID
	hNodes := hStack[:p.H]
	if p.H > len(hStack) {
		hNodes = make([]NodeID, p.H)
	}

	for s := 0; s < batch; s++ {
		xs := x[s*p.Din : (s+1)*p.Din]
		ts := target[s*p.Dout : (s+1)*p.Dout]
		for j := 0; j < p.H; j++ {
			acc := NodeID(b1Base + j)
			rowBase := w1Base + j*p.Din
			for k := 0; k < p.Din; k++ {
				xk := t.Const(xs[k])
				acc = t.Add(acc, t.Mul(NodeID(rowBase+k), xk))
			}
			hNodes[j] = t.Tanh(acc)
		}
		for o := 0; o < p.Dout; o++ {
			acc := NodeID(b2Base + o)
			rowBase := w2Base + o*p.H
			for j := 0; j < p.H; j++ {
				acc = t.Add(acc, t.Mul(NodeID(rowBase+j), hNodes[j]))
			}
			diff := t.Sub(acc, t.Const(ts[o]))
			sq := t.Square(diff)
			if !hasTotal {
				totalSq = sq
				hasTotal = true
			} else {
				totalSq = t.Add(totalSq, sq)
			}
		}
	}
	lossNode := t.Scale(totalSq, 1.0/float64(batch*p.Dout))
	t.Backward(lossNode)

	for i := 0; i < p.H*p.Din; i++ {
		g.DW1[i] = t.Grad(NodeID(w1Base + i))
	}
	for i := 0; i < p.H; i++ {
		g.DB1[i] = t.Grad(NodeID(b1Base + i))
	}
	for i := 0; i < p.Dout*p.H; i++ {
		g.DW2[i] = t.Grad(NodeID(w2Base + i))
	}
	for i := 0; i < p.Dout; i++ {
		g.DB2[i] = t.Grad(NodeID(b2Base + i))
	}
	return t.Val(lossNode)
}
