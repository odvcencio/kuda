package sci

// Pure-Go reference microkernels.
// Active under `//go:build race || !amd64 || purego`, and directly callable by
// differential parity tests and head-to-head benchmarks on every platform.

func pureGoSGEMMUK6x16(k int, ap, bp, c []float32, ldc int) {
	var c0, c1, c2, c3, c4, c5 [16]float32
	copy(c0[:], c[0*ldc:0*ldc+16])
	copy(c1[:], c[1*ldc:1*ldc+16])
	copy(c2[:], c[2*ldc:2*ldc+16])
	copy(c3[:], c[3*ldc:3*ldc+16])
	copy(c4[:], c[4*ldc:4*ldc+16])
	copy(c5[:], c[5*ldc:5*ldc+16])

	for p := 0; p < k; p++ {
		a := ap[p*6 : p*6+6 : p*6+6]
		b := bp[p*16 : p*16+16 : p*16+16]
		a0, a1, a2, a3, a4, a5 := a[0], a[1], a[2], a[3], a[4], a[5]
		for j := 0; j < 16; j++ {
			bj := b[j]
			c0[j] += a0 * bj
			c1[j] += a1 * bj
			c2[j] += a2 * bj
			c3[j] += a3 * bj
			c4[j] += a4 * bj
			c5[j] += a5 * bj
		}
	}

	copy(c[0*ldc:0*ldc+16], c0[:])
	copy(c[1*ldc:1*ldc+16], c1[:])
	copy(c[2*ldc:2*ldc+16], c2[:])
	copy(c[3*ldc:3*ldc+16], c3[:])
	copy(c[4*ldc:4*ldc+16], c4[:])
	copy(c[5*ldc:5*ldc+16], c5[:])
}

func pureGoDGEMMUK4x8(k int, ap, bp, c []float64, ldc int) {
	var c0, c1, c2, c3 [8]float64
	copy(c0[:], c[0*ldc:0*ldc+8])
	copy(c1[:], c[1*ldc:1*ldc+8])
	copy(c2[:], c[2*ldc:2*ldc+8])
	copy(c3[:], c[3*ldc:3*ldc+8])

	for p := 0; p < k; p++ {
		a := ap[p*4 : p*4+4 : p*4+4]
		b := bp[p*8 : p*8+8 : p*8+8]
		a0, a1, a2, a3 := a[0], a[1], a[2], a[3]
		for j := 0; j < 8; j++ {
			bj := b[j]
			c0[j] += a0 * bj
			c1[j] += a1 * bj
			c2[j] += a2 * bj
			c3[j] += a3 * bj
		}
	}

	copy(c[0*ldc:0*ldc+8], c0[:])
	copy(c[1*ldc:1*ldc+8], c1[:])
	copy(c[2*ldc:2*ldc+8], c2[:])
	copy(c[3*ldc:3*ldc+8], c3[:])
}

func pureGoQ8Gemv4Rows(y4 []float32, qs4 []int8, sc4 []float32, x []float32, nblocks int) {
	rowStride := nblocks * Q8BlockSize
	q0 := qs4[0*rowStride : 1*rowStride]
	q1 := qs4[1*rowStride : 2*rowStride]
	q2 := qs4[2*rowStride : 3*rowStride]
	q3 := qs4[3*rowStride : 4*rowStride]
	s0 := sc4[0*nblocks : 1*nblocks]
	s1 := sc4[1*nblocks : 2*nblocks]
	s2 := sc4[2*nblocks : 3*nblocks]
	s3 := sc4[3*nblocks : 4*nblocks]

	var a0, a1, a2, a3 float32
	for b := 0; b < nblocks; b++ {
		off := b * Q8BlockSize
		xb := x[off : off+Q8BlockSize : off+Q8BlockSize]
		q0b := q0[off : off+Q8BlockSize : off+Q8BlockSize]
		q1b := q1[off : off+Q8BlockSize : off+Q8BlockSize]
		q2b := q2[off : off+Q8BlockSize : off+Q8BlockSize]
		q3b := q3[off : off+Q8BlockSize : off+Q8BlockSize]
		var p0, p1, p2, p3 float32
		for j := 0; j < Q8BlockSize; j++ {
			xv := xb[j]
			p0 += float32(q0b[j]) * xv
			p1 += float32(q1b[j]) * xv
			p2 += float32(q2b[j]) * xv
			p3 += float32(q3b[j]) * xv
		}
		a0 += p0 * s0[b]
		a1 += p1 * s1[b]
		a2 += p2 * s2[b]
		a3 += p3 * s3[b]
	}
	y4[0] = a0
	y4[1] = a1
	y4[2] = a2
	y4[3] = a3
}

func pureGoDotF64(a, b []float64, n int) float64 {
	if n <= 0 {
		return 0
	}
	a = a[:n:n]
	b = b[:n:n]
	var s0, s1, s2, s3 float64
	i := 0
	for ; i+4 <= n; i += 4 {
		s0 += a[i+0] * b[i+0]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	sum := (s0 + s1) + (s2 + s3)
	for ; i < n; i++ {
		sum += a[i] * b[i]
	}
	return sum
}

func pureGoAxpyF64(alpha float64, x, y []float64, n int) {
	if n <= 0 {
		return
	}
	x = x[:n:n]
	y = y[:n:n]
	for i := 0; i < n; i++ {
		y[i] += alpha * x[i]
	}
}

func pureGoFFTStageF64(re, im, twRe, twIm []float64, n, half int) {
	step := half << 1
	re = re[:n:n]
	im = im[:n:n]
	twRe = twRe[:half:half]
	twIm = twIm[:half:half]
	for j := 0; j < n; j += step {
		r0 := re[j : j+half : j+half]
		i0 := im[j : j+half : j+half]
		r1 := re[j+half : j+step : j+step]
		i1 := im[j+half : j+step : j+step]
		for k := 0; k < half; k++ {
			wr := twRe[k]
			wi := twIm[k]
			vr, vi := r1[k], i1[k]
			tr := vr*wr - vi*wi
			ti := vr*wi + vi*wr
			ur, ui := r0[k], i0[k]
			r0[k] = ur + tr
			i0[k] = ui + ti
			r1[k] = ur - tr
			i1[k] = ui - ti
		}
	}
}

func pureGoPhiloxFillU32(out []uint32, nblocks int, c0Start, c1, c2, c3, k0, k1 uint32) {
	for i := 0; i < nblocks; i++ {
		ctr0 := c0Start + uint32(i)
		carry := uint32(0)
		if ctr0 < c0Start {
			carry = 1
		}
		blk := Philox4x32Block([4]uint32{ctr0, c1 + carry, c2, c3}, [2]uint32{k0, k1})
		base := i * 4
		out[base+0] = blk[0]
		out[base+1] = blk[1]
		out[base+2] = blk[2]
		out[base+3] = blk[3]
	}
}
