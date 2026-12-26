package sci

// Cache-blocking constants tuned for AVX2/FMA L1d (48 KiB) & L2 (3 MiB).
const (
	sgemmMR = 6
	sgemmNR = 16
	sgemmKC = 256
	sgemmMC = 96
	sgemmNC = 256

	dgemmMR = 4
	dgemmNR = 8
	dgemmKC = 128
	dgemmMC = 64
	dgemmNC = 128
)

// SGEMM computes C = alpha * op(A) * op(B) + beta * C for Row-Major float32
// matrices (M x K) * (K x N) -> (M x N).
// Passing a pre-allocated scratch *Arena guarantees 0 heap allocations (`0 B/op`).
// On amd64 (!race && !purego), the packed 6x16 inner microkernel executes
// `ftlc -O3` AVX2+FMA machine code through the CGO_ENABLED=0 Plan 9 `.s` bridge.
func SGEMM(transA, transB bool, m, n, k int,
	alpha float32, a []float32, lda int,
	b []float32, ldb int,
	beta float32, c []float32, ldc int,
	scratch *Arena) error {
	return sgemmImpl(transA, transB, m, n, k, alpha, a, lda, b, ldb, beta, c, ldc, scratch, false)
}

// SGEMMPureGo is the pure-Go reference implementation of SGEMM (identical blocking
// and mathematical semantics, without the Plan 9 `.s` AVX2+FMA bridge).
func SGEMMPureGo(transA, transB bool, m, n, k int,
	alpha float32, a []float32, lda int,
	b []float32, ldb int,
	beta float32, c []float32, ldc int,
	scratch *Arena) error {
	return sgemmImpl(transA, transB, m, n, k, alpha, a, lda, b, ldb, beta, c, ldc, scratch, true)
}

func sgemmImpl(transA, transB bool, m, n, k int,
	alpha float32, a []float32, lda int,
	b []float32, ldb int,
	beta float32, c []float32, ldc int,
	scratch *Arena, forcePureGo bool) error {
	if m < 0 || n < 0 || k < 0 {
		return ErrDimensionMismatch
	}
	if m == 0 || n == 0 {
		return nil
	}
	if ldc < n || len(c) < (m-1)*ldc+n {
		return ErrDimensionMismatch
	}
	// Scale C by beta
	if beta == 0 {
		for i := 0; i < m; i++ {
			clear(c[i*ldc : i*ldc+n])
		}
	} else if beta != 1 {
		for i := 0; i < m; i++ {
			row := c[i*ldc : i*ldc+n]
			for j := range row {
				row[j] *= beta
			}
		}
	}
	if alpha == 0 || k == 0 {
		return nil
	}
	if !transA {
		if lda < k || len(a) < (m-1)*lda+k {
			return ErrDimensionMismatch
		}
	} else {
		if lda < m || len(a) < (k-1)*lda+m {
			return ErrDimensionMismatch
		}
	}
	if !transB {
		if ldb < n || len(b) < (k-1)*ldb+n {
			return ErrDimensionMismatch
		}
	} else {
		if ldb < k || len(b) < (n-1)*ldb+k {
			return ErrDimensionMismatch
		}
	}

	var packA, packB []float32
	var mark int
	usedArena := false
	needA := sgemmMC * sgemmKC
	needB := sgemmKC * sgemmNC
	if scratch != nil {
		mark = scratch.Mark()
		var errA, errB error
		packA, errA = scratch.AllocF32Raw(needA)
		packB, errB = scratch.AllocF32Raw(needB)
		if errA == nil && errB == nil {
			usedArena = true
			defer scratch.Restore(mark)
		} else {
			scratch.Restore(mark)
		}
	}
	if !usedArena {
		packA = make([]float32, needA)
		packB = make([]float32, needB)
	}

	var cEdge [sgemmMR * sgemmNR]float32

	for jc := 0; jc < n; jc += sgemmNC {
		nc := sgemmNC
		if jc+nc > n {
			nc = n - jc
		}
		for pc := 0; pc < k; pc += sgemmKC {
			kc := sgemmKC
			if pc+kc > k {
				kc = k - pc
			}

			// Pack B[pc:pc+kc, jc:jc+nc] into NR=16 micro-panels
			for jr := 0; jr < nc; jr += sgemmNR {
				nr := sgemmNR
				if jr+nr > nc {
					nr = nc - jr
				}
				dstBase := jr * kc
				if !transB && nr == sgemmNR {
					for p := 0; p < kc; p++ {
						src := b[(pc+p)*ldb+jc+jr : (pc+p)*ldb+jc+jr+sgemmNR]
						copy(packB[dstBase+p*sgemmNR:dstBase+(p+1)*sgemmNR], src)
					}
				} else if !transB {
					for p := 0; p < kc; p++ {
						src := b[(pc+p)*ldb+jc+jr : (pc+p)*ldb+jc+jr+nr]
						dst := packB[dstBase+p*sgemmNR : dstBase+(p+1)*sgemmNR]
						copy(dst[:nr], src)
						clear(dst[nr:])
					}
				} else {
					for p := 0; p < kc; p++ {
						dst := packB[dstBase+p*sgemmNR : dstBase+(p+1)*sgemmNR]
						for j := 0; j < nr; j++ {
							dst[j] = b[(jc+jr+j)*ldb+pc+p]
						}
						clear(dst[nr:])
					}
				}
			}

			for ic := 0; ic < m; ic += sgemmMC {
				mc := sgemmMC
				if ic+mc > m {
					mc = m - ic
				}

				// Pack A[ic:ic+mc, pc:pc+kc] into MR=6 micro-panels, folding alpha
				for ir := 0; ir < mc; ir += sgemmMR {
					mr := sgemmMR
					if ir+mr > mc {
						mr = mc - ir
					}
					dstBase := ir * kc
					if !transA {
						for p := 0; p < kc; p++ {
							dst := packA[dstBase+p*sgemmMR : dstBase+(p+1)*sgemmMR]
							for i := 0; i < mr; i++ {
								dst[i] = alpha * a[(ic+ir+i)*lda+pc+p]
							}
							clear(dst[mr:])
						}
					} else {
						for p := 0; p < kc; p++ {
							dst := packA[dstBase+p*sgemmMR : dstBase+(p+1)*sgemmMR]
							srcRow := (pc + p) * lda
							for i := 0; i < mr; i++ {
								dst[i] = alpha * a[srcRow+ic+ir+i]
							}
							clear(dst[mr:])
						}
					}
				}

				// Macro-kernel loop
				for jr := 0; jr < nc; jr += sgemmNR {
					nr := sgemmNR
					if jr+nr > nc {
						nr = nc - jr
					}
					bp := packB[jr*kc : jr*kc+kc*sgemmNR]
					for ir := 0; ir < mc; ir += sgemmMR {
						mr := sgemmMR
						if ir+mr > mc {
							mr = mc - ir
						}
						ap := packA[ir*kc : ir*kc+kc*sgemmMR]
						cp := c[(ic+ir)*ldc+jc+jr:]
						if mr == sgemmMR && nr == sgemmNR {
							if forcePureGo {
								pureGoSGEMMUK6x16(kc, ap, bp, cp, ldc)
							} else {
								sgemmUK6x16Kernel(kc, ap, bp, cp, ldc)
							}
						} else {
							clear(cEdge[:])
							if forcePureGo {
								pureGoSGEMMUK6x16(kc, ap, bp, cEdge[:], sgemmNR)
							} else {
								sgemmUK6x16Kernel(kc, ap, bp, cEdge[:], sgemmNR)
							}
							for i := 0; i < mr; i++ {
								cRow := cp[i*ldc : i*ldc+nr]
								eRow := cEdge[i*sgemmNR : i*sgemmNR+nr]
								for j := 0; j < nr; j++ {
									cRow[j] += eRow[j]
								}
							}
						}
					}
				}
			}
		}
	}
	return nil
}

// DGEMM computes C = alpha * op(A) * op(B) + beta * C for Row-Major float64
// matrices (M x K) * (K x N) -> (M x N).
func DGEMM(transA, transB bool, m, n, k int,
	alpha float64, a []float64, lda int,
	b []float64, ldb int,
	beta float64, c []float64, ldc int,
	scratch *Arena) error {
	return dgemmImpl(transA, transB, m, n, k, alpha, a, lda, b, ldb, beta, c, ldc, scratch, false)
}

// DGEMMPureGo is the pure-Go reference implementation of DGEMM.
func DGEMMPureGo(transA, transB bool, m, n, k int,
	alpha float64, a []float64, lda int,
	b []float64, ldb int,
	beta float64, c []float64, ldc int,
	scratch *Arena) error {
	return dgemmImpl(transA, transB, m, n, k, alpha, a, lda, b, ldb, beta, c, ldc, scratch, true)
}

func dgemmImpl(transA, transB bool, m, n, k int,
	alpha float64, a []float64, lda int,
	b []float64, ldb int,
	beta float64, c []float64, ldc int,
	scratch *Arena, forcePureGo bool) error {
	if m < 0 || n < 0 || k < 0 {
		return ErrDimensionMismatch
	}
	if m == 0 || n == 0 {
		return nil
	}
	if ldc < n || len(c) < (m-1)*ldc+n {
		return ErrDimensionMismatch
	}
	if beta == 0 {
		for i := 0; i < m; i++ {
			clear(c[i*ldc : i*ldc+n])
		}
	} else if beta != 1 {
		for i := 0; i < m; i++ {
			row := c[i*ldc : i*ldc+n]
			for j := range row {
				row[j] *= beta
			}
		}
	}
	if alpha == 0 || k == 0 {
		return nil
	}
	if !transA {
		if lda < k || len(a) < (m-1)*lda+k {
			return ErrDimensionMismatch
		}
	} else {
		if lda < m || len(a) < (k-1)*lda+m {
			return ErrDimensionMismatch
		}
	}
	if !transB {
		if ldb < n || len(b) < (k-1)*ldb+n {
			return ErrDimensionMismatch
		}
	} else {
		if ldb < k || len(b) < (n-1)*ldb+k {
			return ErrDimensionMismatch
		}
	}

	var packA, packB []float64
	var mark int
	usedArena := false
	needA := dgemmMC * dgemmKC
	needB := dgemmKC * dgemmNC
	if scratch != nil {
		mark = scratch.Mark()
		var errA, errB error
		packA, errA = scratch.AllocF64Raw(needA)
		packB, errB = scratch.AllocF64Raw(needB)
		if errA == nil && errB == nil {
			usedArena = true
			defer scratch.Restore(mark)
		} else {
			scratch.Restore(mark)
		}
	}
	if !usedArena {
		packA = make([]float64, needA)
		packB = make([]float64, needB)
	}

	var cEdge [dgemmMR * dgemmNR]float64

	for jc := 0; jc < n; jc += dgemmNC {
		nc := dgemmNC
		if jc+nc > n {
			nc = n - jc
		}
		for pc := 0; pc < k; pc += dgemmKC {
			kc := dgemmKC
			if pc+kc > k {
				kc = k - pc
			}

			for jr := 0; jr < nc; jr += dgemmNR {
				nr := dgemmNR
				if jr+nr > nc {
					nr = nc - jr
				}
				dstBase := jr * kc
				if !transB && nr == dgemmNR {
					for p := 0; p < kc; p++ {
						src := b[(pc+p)*ldb+jc+jr : (pc+p)*ldb+jc+jr+dgemmNR]
						copy(packB[dstBase+p*dgemmNR:dstBase+(p+1)*dgemmNR], src)
					}
				} else if !transB {
					for p := 0; p < kc; p++ {
						src := b[(pc+p)*ldb+jc+jr : (pc+p)*ldb+jc+jr+nr]
						dst := packB[dstBase+p*dgemmNR : dstBase+(p+1)*dgemmNR]
						copy(dst[:nr], src)
						clear(dst[nr:])
					}
				} else {
					for p := 0; p < kc; p++ {
						dst := packB[dstBase+p*dgemmNR : dstBase+(p+1)*dgemmNR]
						for j := 0; j < nr; j++ {
							dst[j] = b[(jc+jr+j)*ldb+pc+p]
						}
						clear(dst[nr:])
					}
				}
			}

			for ic := 0; ic < m; ic += dgemmMC {
				mc := dgemmMC
				if ic+mc > m {
					mc = m - ic
				}
				for ir := 0; ir < mc; ir += dgemmMR {
					mr := dgemmMR
					if ir+mr > mc {
						mr = mc - ir
					}
					dstBase := ir * kc
					if !transA {
						for p := 0; p < kc; p++ {
							dst := packA[dstBase+p*dgemmMR : dstBase+(p+1)*dgemmMR]
							for i := 0; i < mr; i++ {
								dst[i] = alpha * a[(ic+ir+i)*lda+pc+p]
							}
							clear(dst[mr:])
						}
					} else {
						for p := 0; p < kc; p++ {
							dst := packA[dstBase+p*dgemmMR : dstBase+(p+1)*dgemmMR]
							srcRow := (pc + p) * lda
							for i := 0; i < mr; i++ {
								dst[i] = alpha * a[srcRow+ic+ir+i]
							}
							clear(dst[mr:])
						}
					}
				}

				for jr := 0; jr < nc; jr += dgemmNR {
					nr := dgemmNR
					if jr+nr > nc {
						nr = nc - jr
					}
					bp := packB[jr*kc : jr*kc+kc*dgemmNR]
					for ir := 0; ir < mc; ir += dgemmMR {
						mr := dgemmMR
						if ir+mr > mc {
							mr = mc - ir
						}
						ap := packA[ir*kc : ir*kc+kc*dgemmMR]
						cp := c[(ic+ir)*ldc+jc+jr:]
						if mr == dgemmMR && nr == dgemmNR {
							if forcePureGo {
								pureGoDGEMMUK4x8(kc, ap, bp, cp, ldc)
							} else {
								dgemmUK4x8Kernel(kc, ap, bp, cp, ldc)
							}
						} else {
							clear(cEdge[:])
							if forcePureGo {
								pureGoDGEMMUK4x8(kc, ap, bp, cEdge[:], dgemmNR)
							} else {
								dgemmUK4x8Kernel(kc, ap, bp, cEdge[:], dgemmNR)
							}
							for i := 0; i < mr; i++ {
								cRow := cp[i*ldc : i*ldc+nr]
								eRow := cEdge[i*dgemmNR : i*dgemmNR+nr]
								for j := 0; j < nr; j++ {
									cRow[j] += eRow[j]
								}
							}
						}
					}
				}
			}
		}
	}
	return nil
}

// SGEMMView multiplies two 2D Tensor[float32] views (supporting Row-Major,
// Column-Major / Fortran, O(1) transposed views, and 0/1-based IndexBase)
// storing C = alpha * A * B + beta * C into dst.
func SGEMMView(alpha float32, a, b Tensor[float32], beta float32, dst Tensor[float32], scratch *Arena) error {
	if a.View.Rank != 2 || b.View.Rank != 2 || dst.View.Rank != 2 {
		return ErrInvalidRank
	}
	m, k := a.View.Shape[0], a.View.Shape[1]
	if b.View.Shape[0] != k || dst.View.Shape[0] != m || dst.View.Shape[1] != b.View.Shape[1] {
		return ErrDimensionMismatch
	}
	n := b.View.Shape[1]

	// Fast path: C is Row-Major contiguous (stride1 == 1) and A/B are contiguous in either order.
	if dst.View.Strides[1] == 1 &&
		(a.View.Strides[1] == 1 || a.View.Strides[0] == 1) &&
		(b.View.Strides[1] == 1 || b.View.Strides[0] == 1) {
		transA := a.View.Strides[0] == 1 && a.View.Strides[1] != 1
		lda := a.View.Strides[0]
		if transA {
			lda = a.View.Strides[1]
		}
		transB := b.View.Strides[0] == 1 && b.View.Strides[1] != 1
		ldb := b.View.Strides[0]
		if transB {
			ldb = b.View.Strides[1]
		}
		return SGEMM(transA, transB, m, n, k,
			alpha, a.Data[a.View.Offset:], lda,
			b.Data[b.View.Offset:], ldb,
			beta, dst.Data[dst.View.Offset:], dst.View.Strides[0], scratch)
	}

	// Fast path: C is Column-Major (Fortran/BLAS): C_cm = A * B  <=>  C^T_rm = B^T * A^T!
	if dst.View.Strides[0] == 1 &&
		(a.View.Strides[1] == 1 || a.View.Strides[0] == 1) &&
		(b.View.Strides[1] == 1 || b.View.Strides[0] == 1) {
		// Treating C^T as (N x M) Row-Major with ldc = dst.View.Strides[1]
		// B^T is (N x K): Row-Major if B was Col-Major (b.Strides[0] == 1)
		transBT := b.View.Strides[1] == 1 && b.View.Strides[0] != 1
		ldBT := b.View.Strides[1]
		if transBT {
			ldBT = b.View.Strides[0]
		}
		// A^T is (K x M): Row-Major if A was Col-Major (a.Strides[0] == 1)
		transAT := a.View.Strides[1] == 1 && a.View.Strides[0] != 1
		ldAT := a.View.Strides[1]
		if transAT {
			ldAT = a.View.Strides[0]
		}
		return SGEMM(transBT, transAT, n, m, k,
			alpha, b.Data[b.View.Offset:], ldBT,
			a.Data[a.View.Offset:], ldAT,
			beta, dst.Data[dst.View.Offset:], dst.View.Strides[1], scratch)
	}

	// General arbitrary-stride fallback (e.g. strided slice views)
	for i := 0; i < m; i++ {
		for j := 0; j < n; j++ {
			var sum float32
			for p := 0; p < k; p++ {
				av := a.Data[a.View.Offset+i*a.View.Strides[0]+p*a.View.Strides[1]]
				bv := b.Data[b.View.Offset+p*b.View.Strides[0]+j*b.View.Strides[1]]
				sum += av * bv
			}
			coff := dst.View.Offset + i*dst.View.Strides[0] + j*dst.View.Strides[1]
			if beta == 0 {
				dst.Data[coff] = alpha * sum
			} else {
				dst.Data[coff] = alpha*sum + beta*dst.Data[coff]
			}
		}
	}
	return nil
}

// DGEMMView multiplies two 2D Tensor[float64] views (Row-Major, Col-Major /
// Fortran, transposed, or strided) storing C = alpha * A * B + beta * C into dst.
func DGEMMView(alpha float64, a, b Tensor[float64], beta float64, dst Tensor[float64], scratch *Arena) error {
	if a.View.Rank != 2 || b.View.Rank != 2 || dst.View.Rank != 2 {
		return ErrInvalidRank
	}
	m, k := a.View.Shape[0], a.View.Shape[1]
	if b.View.Shape[0] != k || dst.View.Shape[0] != m || dst.View.Shape[1] != b.View.Shape[1] {
		return ErrDimensionMismatch
	}
	n := b.View.Shape[1]

	if dst.View.Strides[1] == 1 &&
		(a.View.Strides[1] == 1 || a.View.Strides[0] == 1) &&
		(b.View.Strides[1] == 1 || b.View.Strides[0] == 1) {
		transA := a.View.Strides[0] == 1 && a.View.Strides[1] != 1
		lda := a.View.Strides[0]
		if transA {
			lda = a.View.Strides[1]
		}
		transB := b.View.Strides[0] == 1 && b.View.Strides[1] != 1
		ldb := b.View.Strides[0]
		if transB {
			ldb = b.View.Strides[1]
		}
		return DGEMM(transA, transB, m, n, k,
			alpha, a.Data[a.View.Offset:], lda,
			b.Data[b.View.Offset:], ldb,
			beta, dst.Data[dst.View.Offset:], dst.View.Strides[0], scratch)
	}

	if dst.View.Strides[0] == 1 &&
		(a.View.Strides[1] == 1 || a.View.Strides[0] == 1) &&
		(b.View.Strides[1] == 1 || b.View.Strides[0] == 1) {
		transBT := b.View.Strides[1] == 1 && b.View.Strides[0] != 1
		ldBT := b.View.Strides[1]
		if transBT {
			ldBT = b.View.Strides[0]
		}
		transAT := a.View.Strides[1] == 1 && a.View.Strides[0] != 1
		ldAT := a.View.Strides[1]
		if transAT {
			ldAT = a.View.Strides[0]
		}
		return DGEMM(transBT, transAT, n, m, k,
			alpha, b.Data[b.View.Offset:], ldBT,
			a.Data[a.View.Offset:], ldAT,
			beta, dst.Data[dst.View.Offset:], dst.View.Strides[1], scratch)
	}

	for i := 0; i < m; i++ {
		for j := 0; j < n; j++ {
			var sum float64
			for p := 0; p < k; p++ {
				av := a.Data[a.View.Offset+i*a.View.Strides[0]+p*a.View.Strides[1]]
				bv := b.Data[b.View.Offset+p*b.View.Strides[0]+j*b.View.Strides[1]]
				sum += av * bv
			}
			coff := dst.View.Offset + i*dst.View.Strides[0] + j*dst.View.Strides[1]
			if beta == 0 {
				dst.Data[coff] = alpha * sum
			} else {
				dst.Data[coff] = alpha*sum + beta*dst.Data[coff]
			}
		}
	}
	return nil
}

// DotF64 computes the inner product of two float64 vectors using the active backend.
func DotF64(a, b []float64) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	if n == 0 {
		return 0
	}
	return dotF64Kernel(a, b, n)
}

// AxpyF64 computes y[i] += alpha * x[i] for i in [0, min(len(x), len(y))).
func AxpyF64(alpha float64, x, y []float64) {
	n := len(x)
	if len(y) < n {
		n = len(y)
	}
	if n == 0 {
		return
	}
	axpyF64Kernel(alpha, x, y, n)
}
