package sci

import "math"

// CholeskyFactorize computes the in-place lower-triangular Cholesky
// factorization A = L * L^T (LAPACK DPOTRF) for an n x n symmetric
// positive-definite matrix in either Row-Major (C/ML) or Column-Major (Fortran)
// layout. Zero heap allocations. Returns ErrNotPositiveDefinite if any pivot <= 0.
func CholeskyFactorize(a []float64, n int, layout Layout) error {
	return choleskyFactorizeImpl(a, n, layout, false)
}

// CholeskyFactorizePureGo is the pure-Go reference implementation of DPOTRF.
func CholeskyFactorizePureGo(a []float64, n int, layout Layout) error {
	return choleskyFactorizeImpl(a, n, layout, true)
}

func choleskyFactorizeImpl(a []float64, n int, layout Layout, forcePureGo bool) error {
	if n < 0 || len(a) < n*n {
		return ErrDimensionMismatch
	}
	if n == 0 {
		return nil
	}
	dot := dotF64Kernel
	axpy := axpyF64Kernel
	if forcePureGo {
		dot = pureGoDotF64
		axpy = pureGoAxpyF64
	}

	if layout == LayoutRowMajor {
		// Row-Major Cholesky-Banachiewicz: contiguous row dot products (AVX2+FMA)
		for i := 0; i < n; i++ {
			rowI := a[i*n : (i+1)*n]
			for j := 0; j < i; j++ {
				rowJ := a[j*n : (j+1)*n]
				sum := dot(rowI, rowJ, j)
				rowI[j] = (rowI[j] - sum) / rowJ[j]
			}
			diag := rowI[i] - dot(rowI, rowI, i)
			if !(diag > 0) || math.IsNaN(diag) {
				return ErrNotPositiveDefinite
			}
			rowI[i] = math.Sqrt(diag)
			clear(rowI[i+1:])
		}
		return nil
	}

	// Column-Major (Fortran/LAPACK) left-looking / right-looking DPOTRF:
	// Column j is contiguous at a[j*n + i], so rank-1 trailing updates are contiguous DAXPY!
	for j := 0; j < n; j++ {
		colJ := a[j*n : (j+1)*n]
		// Zero upper triangle above diagonal in column j
		clear(colJ[:j])
		diag := colJ[j]
		if !(diag > 0) || math.IsNaN(diag) {
			return ErrNotPositiveDefinite
		}
		ljj := math.Sqrt(diag)
		colJ[j] = ljj
		invLjj := 1.0 / ljj
		rem := n - (j + 1)
		if rem > 0 {
			tail := colJ[j+1:]
			for idx := range tail {
				tail[idx] *= invLjj
			}
			// Trailing symmetric rank-1 update: for k = j+1..n-1, colK[k..n-1] -= L[k,j] * L[k..n-1, j]
			for k := j + 1; k < n; k++ {
				scale := -colJ[k]
				axpy(scale, colJ[k:n], a[k*n+k:(k+1)*n], n-k)
			}
		}
	}
	return nil
}

// CholeskySolve solves A * x = b in-place (overwriting b with x) given the
// lower-triangular Cholesky factor L from CholeskyFactorize (LAPACK DPOTRS).
// Zero heap allocations.
func CholeskySolve(l []float64, b []float64, n int, layout Layout) error {
	return choleskySolveImpl(l, b, n, layout, false)
}

// CholeskySolvePureGo is the pure-Go reference implementation of DPOTRS.
func CholeskySolvePureGo(l []float64, b []float64, n int, layout Layout) error {
	return choleskySolveImpl(l, b, n, layout, true)
}

func choleskySolveImpl(l []float64, b []float64, n int, layout Layout, forcePureGo bool) error {
	if n < 0 || len(l) < n*n || len(b) < n {
		return ErrDimensionMismatch
	}
	if n == 0 {
		return nil
	}
	dot := dotF64Kernel
	axpy := axpyF64Kernel
	if forcePureGo {
		dot = pureGoDotF64
		axpy = pureGoAxpyF64
	}

	if layout == LayoutRowMajor {
		// Forward substitution: L * y = b (contiguous row dot)
		for i := 0; i < n; i++ {
			rowI := l[i*n : (i+1)*n]
			b[i] = (b[i] - dot(rowI, b, i)) / rowI[i]
		}
		// Backward substitution: L^T * x = y (contiguous row daxpy)
		for i := n - 1; i >= 0; i-- {
			rowI := l[i*n : (i+1)*n]
			xi := b[i] / rowI[i]
			b[i] = xi
			if i > 0 {
				axpy(-xi, rowI, b, i)
			}
		}
		return nil
	}

	// Column-Major (Fortran/LAPACK) triangular solves:
	// Forward substitution: L * y = b (contiguous column daxpy)
	for j := 0; j < n; j++ {
		colJ := l[j*n : (j+1)*n]
		yj := b[j] / colJ[j]
		b[j] = yj
		if j+1 < n {
			axpy(-yj, colJ[j+1:n], b[j+1:n], n-(j+1))
		}
	}
	// Backward substitution: L^T * x = y (contiguous column dot)
	for j := n - 1; j >= 0; j-- {
		colJ := l[j*n : (j+1)*n]
		sum := 0.0
		if j+1 < n {
			sum = dot(colJ[j+1:n], b[j+1:n], n-(j+1))
		}
		b[j] = (b[j] - sum) / colJ[j]
	}
	return nil
}
