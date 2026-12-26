// Package sci provides Kuda (δ&)'s zero-GC scientific computing and next-gen ML
// standard library: unified Row-Major (C/ML) & Column-Major (Fortran/BLAS)
// strided Tensor/ViewND with 0/1-based IndexBase, deterministic aligned scratch
// Arenas, cache-blocked SGEMM/DGEMM, quantized Q8_0 Block-32 MatVec/GEMV,
// in-place Radix-2 Complex64/128 FFT, Cholesky LL^T solver (DPOTRF/DPOTRS),
// splittable deterministic PRNGs (Philox4x32-10 & PCG64), and forward-mode
// Dual<f64> + zero-GC arena reverse-mode Autodiff (Tape + 2-layer MLP).
//
// Execution is 100% CGO_ENABLED=0 with dual-mode dispatch:
//   - On amd64 (!race && !purego): Plan 9 `.s` microkernels extracted from
//     `ftlc -std=gnu23 -O3 -march=haswell --facts` (AVX2+FMA, zero frame, VZEROUPPER).
//   - On race / !amd64 / -tags purego: Pure-Go reference with full ThreadSanitizer
//     instrumentation and instant cross-compilation.
package sci

import (
	"errors"
	"fmt"
	"unsafe"
)

// MaxRank is the inline rank capacity of ViewND (zero heap allocations).
const MaxRank = 8

// Layout selects physical memory ordering of N-D tensor coordinates.
type Layout uint8

const (
	// LayoutRowMajor places the last dimension contiguous in memory (C / ML).
	LayoutRowMajor Layout = 0
	// LayoutColMajor places the first dimension contiguous in memory (Fortran / BLAS).
	LayoutColMajor Layout = 1
)

func (l Layout) String() string {
	switch l {
	case LayoutRowMajor:
		return "row_major"
	case LayoutColMajor:
		return "col_major"
	default:
		return fmt.Sprintf("layout(%d)", uint8(l))
	}
}

// IndexBase selects logical index origin (0-based C/ML vs 1-based Fortran).
type IndexBase int

const (
	// Base0 uses 0-based indices [0, dim-1] (C / Go / PyTorch).
	Base0 IndexBase = 0
	// Base1 uses 1-based indices [1, dim] (Fortran / BLAS / Julia).
	Base1 IndexBase = 1
)

func (b IndexBase) String() string {
	if b == Base1 {
		return "base1"
	}
	return "base0"
}

var (
	ErrInvalidRank        = errors.New("sci: invalid tensor rank")
	ErrInvalidShape       = errors.New("sci: invalid tensor shape")
	ErrIndexOutOfBounds   = errors.New("sci: index out of bounds")
	ErrNonContiguous      = errors.New("sci: view is not contiguous for zero-copy reshape")
	ErrBroadcastMismatch  = errors.New("sci: shapes are not broadcast-compatible")
	ErrDimensionMismatch  = errors.New("sci: dimension mismatch")
	ErrArenaExhausted     = errors.New("sci: scratch arena capacity exhausted")
	ErrNotPositiveDefinite = errors.New("sci: matrix is not symmetric positive-definite")
	ErrInvalidFFTLength   = errors.New("sci: FFT length must be a power of two")
)

// ViewND is a value-type, zero-allocation N-D strided tensor descriptor.
// It supports both Row-Major (C/ML) and Column-Major (Fortran/BLAS) memory
// layouts, both 0-based and 1-based logical indexing, and O(1) zero-copy
// Transpose, Permute, Slice, Select, Reshape, and BroadcastTo operations.
type ViewND struct {
	Rank    int
	Offset  int
	Shape   [MaxRank]int
	Strides [MaxRank]int
	Layout  Layout
	Base    IndexBase
}

// NewViewND constructs a contiguous strided descriptor for the given layout,
// index base, and dimension extents. Zero heap allocations.
func NewViewND(layout Layout, base IndexBase, shape ...int) (ViewND, error) {
	if len(shape) > MaxRank {
		return ViewND{}, ErrInvalidRank
	}
	if base != Base0 && base != Base1 {
		return ViewND{}, fmt.Errorf("%w: unsupported index base %d", ErrInvalidShape, base)
	}
	v := ViewND{
		Rank:   len(shape),
		Layout: layout,
		Base:   base,
	}
	for i, d := range shape {
		if d < 0 {
			return ViewND{}, ErrInvalidShape
		}
		v.Shape[i] = d
	}
	if v.Rank == 0 {
		return v, nil
	}
	stride := 1
	if layout == LayoutRowMajor {
		for i := v.Rank - 1; i >= 0; i-- {
			v.Strides[i] = stride
			if v.Shape[i] > 0 {
				stride *= v.Shape[i]
			}
		}
	} else {
		for i := 0; i < v.Rank; i++ {
			v.Strides[i] = stride
			if v.Shape[i] > 0 {
				stride *= v.Shape[i]
			}
		}
	}
	return v, nil
}

// RowMajorView constructs a 0-based Row-Major (C/ML) ViewND.
func RowMajorView(shape ...int) (ViewND, error) {
	return NewViewND(LayoutRowMajor, Base0, shape...)
}

// ColMajorView constructs a 0-based Column-Major (BLAS) ViewND.
func ColMajorView(shape ...int) (ViewND, error) {
	return NewViewND(LayoutColMajor, Base0, shape...)
}

// FortranView constructs a 1-based Column-Major (Fortran) ViewND.
func FortranView(shape ...int) (ViewND, error) {
	return NewViewND(LayoutColMajor, Base1, shape...)
}

// Numel returns the total number of logical elements addressed by v.
func (v ViewND) Numel() int {
	if v.Rank == 0 {
		return 1
	}
	n := 1
	for i := 0; i < v.Rank; i++ {
		n *= v.Shape[i]
	}
	return n
}

// MinBackingLen returns the minimum backing slice length needed for all valid
// indices in v. Returns 0 if any dimension has extent 0.
func (v ViewND) MinBackingLen() int {
	if v.Numel() == 0 {
		return 0
	}
	maxOff := v.Offset
	for i := 0; i < v.Rank; i++ {
		if v.Shape[i] > 1 && v.Strides[i] > 0 {
			maxOff += (v.Shape[i] - 1) * v.Strides[i]
		}
	}
	return maxOff + 1
}

// WithBase returns an O(1) view over the same data using a different IndexBase
// (e.g., switching seamlessly between 0-based ML indexing and 1-based Fortran indexing).
func (v ViewND) WithBase(base IndexBase) ViewND {
	v.Base = base
	return v
}

// FlatIndex computes the flat backing-array offset for the given logical
// coordinates (honoring v.Base). Bounds-checked and zero-alloc.
func (v ViewND) FlatIndex(coords ...int) (int, error) {
	if len(coords) != v.Rank {
		return 0, ErrInvalidRank
	}
	off := v.Offset
	base := int(v.Base)
	for i := 0; i < v.Rank; i++ {
		c := coords[i] - base
		if c < 0 || c >= v.Shape[i] {
			return 0, ErrIndexOutOfBounds
		}
		off += c * v.Strides[i]
	}
	return off, nil
}

// Offset1D computes the flat backing offset for a 1D view (honoring v.Base).
func (v ViewND) Offset1D(i int) int {
	return v.Offset + (i-int(v.Base))*v.Strides[0]
}

// Offset2D computes the flat backing offset for a 2D view (honoring v.Base).
func (v ViewND) Offset2D(i, j int) int {
	b := int(v.Base)
	return v.Offset + (i-b)*v.Strides[0] + (j-b)*v.Strides[1]
}

// Offset3D computes the flat backing offset for a 3D view (honoring v.Base).
func (v ViewND) Offset3D(i, j, k int) int {
	b := int(v.Base)
	return v.Offset + (i-b)*v.Strides[0] + (j-b)*v.Strides[1] + (k-b)*v.Strides[2]
}

// IsContiguousRowMajor reports whether v visits elements densely in Row-Major order.
func (v ViewND) IsContiguousRowMajor() bool {
	if v.Rank == 0 {
		return true
	}
	expect := 1
	for i := v.Rank - 1; i >= 0; i-- {
		if v.Shape[i] == 0 {
			return true
		}
		if v.Shape[i] > 1 && v.Strides[i] != expect {
			return false
		}
		expect *= v.Shape[i]
	}
	return true
}

// IsContiguousColMajor reports whether v visits elements densely in Column-Major order.
func (v ViewND) IsContiguousColMajor() bool {
	if v.Rank == 0 {
		return true
	}
	expect := 1
	for i := 0; i < v.Rank; i++ {
		if v.Shape[i] == 0 {
			return true
		}
		if v.Shape[i] > 1 && v.Strides[i] != expect {
			return false
		}
		expect *= v.Shape[i]
	}
	return true
}

// IsContiguous reports whether v is densely contiguous in either Row-Major or
// Column-Major order, returning the matching contiguous layout.
func (v ViewND) IsContiguous() (Layout, bool) {
	if v.Layout == LayoutColMajor {
		if v.IsContiguousColMajor() {
			return LayoutColMajor, true
		}
		if v.IsContiguousRowMajor() {
			return LayoutRowMajor, true
		}
		return LayoutColMajor, false
	}
	if v.IsContiguousRowMajor() {
		return LayoutRowMajor, true
	}
	if v.IsContiguousColMajor() {
		return LayoutColMajor, true
	}
	return LayoutRowMajor, false
}

// Transpose performs an O(1) zero-copy 2D matrix transpose (swapping axes 0 and 1
// and toggling Row-Major <-> Column-Major layout metadata).
func (v ViewND) Transpose() (ViewND, error) {
	if v.Rank != 2 {
		return ViewND{}, ErrInvalidRank
	}
	out := v
	out.Shape[0], out.Shape[1] = v.Shape[1], v.Shape[0]
	out.Strides[0], out.Strides[1] = v.Strides[1], v.Strides[0]
	if v.Layout == LayoutRowMajor {
		out.Layout = LayoutColMajor
	} else {
		out.Layout = LayoutRowMajor
	}
	return out, nil
}

// Permute performs an O(1) zero-copy general N-D axis permutation.
func (v ViewND) Permute(axes ...int) (ViewND, error) {
	if len(axes) != v.Rank {
		return ViewND{}, ErrInvalidRank
	}
	var seen [MaxRank]bool
	out := ViewND{
		Rank:   v.Rank,
		Offset: v.Offset,
		Layout: v.Layout,
		Base:   v.Base,
	}
	for dst, src := range axes {
		if src < 0 || src >= v.Rank || seen[src] {
			return ViewND{}, ErrInvalidRank
		}
		seen[src] = true
		out.Shape[dst] = v.Shape[src]
		out.Strides[dst] = v.Strides[src]
	}
	return out, nil
}

// Slice returns an O(1) zero-copy strided sub-view along axis for half-open
// logical interval [start, stop) with positive stride step (honoring v.Base:
// for Base0, valid start/stop are in [0, dim]; for Base1, [1, dim+1]).
func (v ViewND) Slice(axis, start, stop, step int) (ViewND, error) {
	if axis < 0 || axis >= v.Rank {
		return ViewND{}, ErrInvalidRank
	}
	if step <= 0 {
		return ViewND{}, ErrInvalidShape
	}
	b := int(v.Base)
	s := start - b
	e := stop - b
	if s < 0 || e < s || e > v.Shape[axis] {
		return ViewND{}, ErrIndexOutOfBounds
	}
	out := v
	out.Offset += s * v.Strides[axis]
	out.Shape[axis] = (e - s + step - 1) / step
	out.Strides[axis] = v.Strides[axis] * step
	return out, nil
}

// Select fixes a single coordinate along axis (honoring v.Base) and removes
// that axis, returning an O(1) zero-copy (Rank-1) sub-view.
func (v ViewND) Select(axis, index int) (ViewND, error) {
	if axis < 0 || axis >= v.Rank {
		return ViewND{}, ErrInvalidRank
	}
	idx := index - int(v.Base)
	if idx < 0 || idx >= v.Shape[axis] {
		return ViewND{}, ErrIndexOutOfBounds
	}
	out := ViewND{
		Rank:   v.Rank - 1,
		Offset: v.Offset + idx*v.Strides[axis],
		Layout: v.Layout,
		Base:   v.Base,
	}
	j := 0
	for i := 0; i < v.Rank; i++ {
		if i == axis {
			continue
		}
		out.Shape[j] = v.Shape[i]
		out.Strides[j] = v.Strides[i]
		j++
	}
	return out, nil
}

// Reshape returns an O(1) zero-copy reshaped view when v is contiguous in either
// Row-Major or Column-Major order. Supports at most one `-1` inferred dimension.
func (v ViewND) Reshape(newShape ...int) (ViewND, error) {
	if len(newShape) > MaxRank {
		return ViewND{}, ErrInvalidRank
	}
	layout, ok := v.IsContiguous()
	if !ok {
		return ViewND{}, ErrNonContiguous
	}
	want := v.Numel()
	var resolved [MaxRank]int
	inferAxis := -1
	knownProd := 1
	for i, d := range newShape {
		if d == -1 {
			if inferAxis >= 0 {
				return ViewND{}, ErrInvalidShape
			}
			inferAxis = i
			continue
		}
		if d < 0 {
			return ViewND{}, ErrInvalidShape
		}
		resolved[i] = d
		knownProd *= d
	}
	if inferAxis >= 0 {
		if knownProd == 0 || want%knownProd != 0 {
			return ViewND{}, ErrInvalidShape
		}
		resolved[inferAxis] = want / knownProd
	} else if knownProd != want {
		return ViewND{}, ErrInvalidShape
	}
	out, err := NewViewND(layout, v.Base, resolved[:len(newShape)]...)
	if err != nil {
		return ViewND{}, err
	}
	out.Offset = v.Offset
	return out, nil
}

// BroadcastTo returns an O(1) zero-copy view broadcast to targetShape using
// stride-0 axes (NumPy/PyTorch trailing-dimension alignment semantics).
func (v ViewND) BroadcastTo(targetShape ...int) (ViewND, error) {
	if len(targetShape) < v.Rank || len(targetShape) > MaxRank {
		return ViewND{}, ErrBroadcastMismatch
	}
	out := ViewND{
		Rank:   len(targetShape),
		Offset: v.Offset,
		Layout: v.Layout,
		Base:   v.Base,
	}
	pad := len(targetShape) - v.Rank
	for i, td := range targetShape {
		if td < 0 {
			return ViewND{}, ErrInvalidShape
		}
		out.Shape[i] = td
		if i < pad {
			out.Strides[i] = 0
			continue
		}
		sd := v.Shape[i-pad]
		switch {
		case sd == td:
			out.Strides[i] = v.Strides[i-pad]
		case sd == 1:
			out.Strides[i] = 0
		default:
			return ViewND{}, ErrBroadcastMismatch
		}
	}
	return out, nil
}

// Scalar constrains element types stored in zero-GC Tensor[T] views.
type Scalar interface {
	~float32 | ~float64 | ~complex64 | ~complex128 | ~int8 | ~int32 | ~uint32 | ~uint64
}

// Tensor pairs caller-owned or Arena-owned backing memory with a zero-alloc ViewND.
type Tensor[T Scalar] struct {
	Data []T
	View ViewND
}

// NewTensor binds a ViewND to caller-owned backing data without copying.
func NewTensor[T Scalar](data []T, view ViewND) (Tensor[T], error) {
	if len(data) < view.MinBackingLen() {
		return Tensor[T]{}, ErrDimensionMismatch
	}
	return Tensor[T]{Data: data, View: view}, nil
}

func (t Tensor[T]) At(coords ...int) (T, error) {
	off, err := t.View.FlatIndex(coords...)
	if err != nil {
		var zero T
		return zero, err
	}
	return t.Data[off], nil
}

func (t Tensor[T]) Set(val T, coords ...int) error {
	off, err := t.View.FlatIndex(coords...)
	if err != nil {
		return err
	}
	t.Data[off] = val
	return nil
}

func (t Tensor[T]) At1D(i int) T          { return t.Data[t.View.Offset1D(i)] }
func (t Tensor[T]) Set1D(i int, v T)      { t.Data[t.View.Offset1D(i)] = v }
func (t Tensor[T]) At2D(i, j int) T       { return t.Data[t.View.Offset2D(i, j)] }
func (t Tensor[T]) Set2D(i, j int, v T)   { t.Data[t.View.Offset2D(i, j)] = v }
func (t Tensor[T]) WithBase(b IndexBase) Tensor[T] {
	return Tensor[T]{Data: t.Data, View: t.View.WithBase(b)}
}

func (t Tensor[T]) Transpose() (Tensor[T], error) {
	v, err := t.View.Transpose()
	if err != nil {
		return Tensor[T]{}, err
	}
	return Tensor[T]{Data: t.Data, View: v}, nil
}

func (t Tensor[T]) Permute(axes ...int) (Tensor[T], error) {
	v, err := t.View.Permute(axes...)
	if err != nil {
		return Tensor[T]{}, err
	}
	return Tensor[T]{Data: t.Data, View: v}, nil
}

func (t Tensor[T]) Slice(axis, start, stop, step int) (Tensor[T], error) {
	v, err := t.View.Slice(axis, start, stop, step)
	if err != nil {
		return Tensor[T]{}, err
	}
	return Tensor[T]{Data: t.Data, View: v}, nil
}

func (t Tensor[T]) Select(axis, index int) (Tensor[T], error) {
	v, err := t.View.Select(axis, index)
	if err != nil {
		return Tensor[T]{}, err
	}
	return Tensor[T]{Data: t.Data, View: v}, nil
}

func (t Tensor[T]) Reshape(newShape ...int) (Tensor[T], error) {
	v, err := t.View.Reshape(newShape...)
	if err != nil {
		return Tensor[T]{}, err
	}
	return Tensor[T]{Data: t.Data, View: v}, nil
}

func (t Tensor[T]) BroadcastTo(targetShape ...int) (Tensor[T], error) {
	v, err := t.View.BroadcastTo(targetShape...)
	if err != nil {
		return Tensor[T]{}, err
	}
	return Tensor[T]{Data: t.Data, View: v}, nil
}

// Arena is a deterministic, 64-byte-aligned bump allocator over a single fixed
// backing slab, enabling zero-GC scientific and autodiff loops (`0 B/op`, `0 allocs/op`).
type Arena struct {
	buf  []byte
	used int
}

// NewArena allocates a single backing byte slice with at least capBytes usable
// capacity aligned to a 64-byte cacheline boundary.
func NewArena(capBytes int) *Arena {
	if capBytes < 64 {
		capBytes = 64
	}
	raw := make([]byte, capBytes+64)
	p := uintptr(unsafe.Pointer(unsafe.SliceData(raw)))
	pad := int((64 - (p & 63)) & 63)
	return &Arena{buf: raw[pad : pad+capBytes]}
}

// NewArenaFromBuf creates an Arena over a caller-provided backing byte buffer
// with zero heap allocations.
func NewArenaFromBuf(buf []byte) *Arena {
	return &Arena{buf: buf}
}

func (a *Arena) Reset()        { a.used = 0 }
func (a *Arena) Mark() int     { return a.used }
func (a *Arena) Used() int     { return a.used }
func (a *Arena) Cap() int      { return len(a.buf) }
func (a *Arena) Remaining() int { return len(a.buf) - a.used }

func (a *Arena) Restore(mark int) {
	if mark >= 0 && mark <= len(a.buf) {
		a.used = mark
	}
}

// AllocBytes reserves n bytes aligned to align (power of two, >= 1).
func (a *Arena) AllocBytes(n, align int) ([]byte, error) {
	if n < 0 {
		return nil, ErrInvalidShape
	}
	if n == 0 {
		return a.buf[a.used:a.used:a.used], nil
	}
	if align <= 1 {
		align = 1
	}
	base := uintptr(unsafe.Pointer(unsafe.SliceData(a.buf)))
	cur := base + uintptr(a.used)
	mask := uintptr(align - 1)
	aligned := (cur + mask) &^ mask
	start := int(aligned - base)
	end := start + n
	if end > len(a.buf) || end < start {
		return nil, ErrArenaExhausted
	}
	a.used = end
	return a.buf[start:end:end], nil
}

func allocTypedRaw[T Scalar](a *Arena, n int) ([]T, error) {
	if n < 0 {
		return nil, ErrInvalidShape
	}
	if n == 0 {
		return nil, nil
	}
	var zero T
	elemSize := int(unsafe.Sizeof(zero))
	raw, err := a.AllocBytes(n*elemSize, 64)
	if err != nil {
		return nil, err
	}
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(raw))), n), nil
}

func (a *Arena) AllocF32Raw(n int) ([]float32, error)    { return allocTypedRaw[float32](a, n) }
func (a *Arena) AllocF64Raw(n int) ([]float64, error)    { return allocTypedRaw[float64](a, n) }
func (a *Arena) AllocC64Raw(n int) ([]complex64, error)  { return allocTypedRaw[complex64](a, n) }
func (a *Arena) AllocC128Raw(n int) ([]complex128, error) { return allocTypedRaw[complex128](a, n) }
func (a *Arena) AllocI8Raw(n int) ([]int8, error)        { return allocTypedRaw[int8](a, n) }
func (a *Arena) AllocI32Raw(n int) ([]int32, error)      { return allocTypedRaw[int32](a, n) }
func (a *Arena) AllocU32Raw(n int) ([]uint32, error)     { return allocTypedRaw[uint32](a, n) }

func (a *Arena) AllocF32(n int) ([]float32, error) {
	s, err := a.AllocF32Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocF64(n int) ([]float64, error) {
	s, err := a.AllocF64Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocC64(n int) ([]complex64, error) {
	s, err := a.AllocC64Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocC128(n int) ([]complex128, error) {
	s, err := a.AllocC128Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocI8(n int) ([]int8, error) {
	s, err := a.AllocI8Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocI32(n int) ([]int32, error) {
	s, err := a.AllocI32Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocU32(n int) ([]uint32, error) {
	s, err := a.AllocU32Raw(n)
	if err == nil {
		clear(s)
	}
	return s, err
}

func (a *Arena) AllocU8(n int) ([]uint8, error) {
	raw, err := a.AllocBytes(n, 64)
	if err == nil {
		clear(raw)
	}
	return raw, err
}

// AllocTensorF32 allocates a zeroed, cacheline-aligned float32 Tensor from the Arena.
func (a *Arena) AllocTensorF32(layout Layout, base IndexBase, shape ...int) (Tensor[float32], error) {
	v, err := NewViewND(layout, base, shape...)
	if err != nil {
		return Tensor[float32]{}, err
	}
	data, err := a.AllocF32(v.Numel())
	if err != nil {
		return Tensor[float32]{}, err
	}
	return Tensor[float32]{Data: data, View: v}, nil
}

// AllocTensorF64 allocates a zeroed, cacheline-aligned float64 Tensor from the Arena.
func (a *Arena) AllocTensorF64(layout Layout, base IndexBase, shape ...int) (Tensor[float64], error) {
	v, err := NewViewND(layout, base, shape...)
	if err != nil {
		return Tensor[float64]{}, err
	}
	data, err := a.AllocF64(v.Numel())
	if err != nil {
		return Tensor[float64]{}, err
	}
	return Tensor[float64]{Data: data, View: v}, nil
}
