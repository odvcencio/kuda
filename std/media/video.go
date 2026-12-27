package media

import "math"

// VideoFormat selects the planar/packed pixel layout of a VideoFrame.
type VideoFormat uint8

const (
	FormatI420 VideoFormat = iota
	FormatNV12
	FormatRGBA8
)

// VideoFrame describes a strided video frame buffer.
type VideoFrame struct {
	Width      int
	Height     int
	Format     VideoFormat
	Y, U, V    []byte
	RGBA       []byte
	StrideY    int
	StrideUV   int
	StrideRGBA int
}

func clampU8(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(v + 0.5)
}

// RGBA8ToI420 converts an RGBA8 frame into planar BT.709 YUV420 (I420) with 0 allocs.
func RGBA8ToI420(dst *VideoFrame, src VideoFrame) error {
	w, h := src.Width, src.Height
	if w <= 0 || h <= 0 || w&1 != 0 || h&1 != 0 {
		return ErrInvalidFormat
	}
	if len(src.RGBA) < (h-1)*src.StrideRGBA+w*4 {
		return ErrBufferTooSmall
	}
	cw, ch := w/2, h/2
	if len(dst.Y) < (h-1)*dst.StrideY+w || len(dst.U) < (ch-1)*dst.StrideUV+cw || len(dst.V) < (ch-1)*dst.StrideUV+cw {
		return ErrBufferTooSmall
	}
	// Full-range BT.709: Kr=0.2126, Kg=0.7152, Kb=0.0722.
	for y := 0; y < h; y++ {
		sr := src.RGBA[y*src.StrideRGBA:]
		dy := dst.Y[y*dst.StrideY:]
		for x := 0; x < w; x++ {
			r := float64(sr[x*4])
			g := float64(sr[x*4+1])
			b := float64(sr[x*4+2])
			dy[x] = clampU8(0.2126*r + 0.7152*g + 0.0722*b)
		}
	}
	for cy := 0; cy < ch; cy++ {
		y0 := cy * 2
		r0 := src.RGBA[y0*src.StrideRGBA:]
		r1 := src.RGBA[(y0+1)*src.StrideRGBA:]
		du := dst.U[cy*dst.StrideUV:]
		dv := dst.V[cy*dst.StrideUV:]
		for cx := 0; cx < cw; cx++ {
			x0 := cx * 2 * 4
			r := 0.25 * (float64(r0[x0]) + float64(r0[x0+4]) + float64(r1[x0]) + float64(r1[x0+4]))
			g := 0.25 * (float64(r0[x0+1]) + float64(r0[x0+5]) + float64(r1[x0+1]) + float64(r1[x0+5]))
			b := 0.25 * (float64(r0[x0+2]) + float64(r0[x0+6]) + float64(r1[x0+2]) + float64(r1[x0+6]))
			luma := 0.2126*r + 0.7152*g + 0.0722*b
			du[cx] = clampU8(128.0 + (b-luma)/(2.0*(1.0-0.0722)))
			dv[cx] = clampU8(128.0 + (r-luma)/(2.0*(1.0-0.2126)))
		}
	}
	dst.Width, dst.Height, dst.Format = w, h, FormatI420
	return nil
}

// I420ToRGBA8 converts a planar BT.709 YUV420 (I420) frame into RGBA8 with 0 allocs.
func I420ToRGBA8(dst *VideoFrame, src VideoFrame) error {
	w, h := src.Width, src.Height
	if w <= 0 || h <= 0 || w&1 != 0 || h&1 != 0 {
		return ErrInvalidFormat
	}
	cw, ch := w/2, h/2
	if len(src.Y) < (h-1)*src.StrideY+w || len(src.U) < (ch-1)*src.StrideUV+cw || len(src.V) < (ch-1)*src.StrideUV+cw {
		return ErrTruncated
	}
	if len(dst.RGBA) < (h-1)*dst.StrideRGBA+w*4 {
		return ErrBufferTooSmall
	}
	for y := 0; y < h; y++ {
		sy := src.Y[y*src.StrideY:]
		su := src.U[(y>>1)*src.StrideUV:]
		sv := src.V[(y>>1)*src.StrideUV:]
		dr := dst.RGBA[y*dst.StrideRGBA:]
		for x := 0; x < w; x++ {
			yv := float64(sy[x])
			u := float64(su[x>>1]) - 128.0
			v := float64(sv[x>>1]) - 128.0
			r := yv + 1.5748*v
			g := yv - 0.187324*u - 0.468124*v
			b := yv + 1.8556*u
			dr[x*4] = clampU8(r)
			dr[x*4+1] = clampU8(g)
			dr[x*4+2] = clampU8(b)
			dr[x*4+3] = 255
		}
	}
	dst.Width, dst.Height, dst.Format = w, h, FormatRGBA8
	return nil
}

// ── 8x8 DCT-II / IDCT-II ──────────────────────────────────────────────────────

var dctCos8 [8][8]float64

func init() {
	for k := 0; k < 8; k++ {
		alpha := 1.0
		if k == 0 {
			alpha = 1.0 / math.Sqrt2
		}
		for n := 0; n < 8; n++ {
			dctCos8[k][n] = 0.5 * alpha * math.Cos(math.Pi*(float64(n)+0.5)*float64(k)/8.0)
		}
	}
}

// ForwardDCT8x8 transforms an 8x8 spatial block into rounded 8x8 DCT-II coefficients.
func ForwardDCT8x8(dst *[64]int32, src *[64]int32) {
	var tmp [64]float64
	for r := 0; r < 8; r++ {
		for k := 0; k < 8; k++ {
			var s float64
			for c := 0; c < 8; c++ {
				s += float64(src[r*8+c]) * dctCos8[k][c]
			}
			tmp[r*8+k] = s
		}
	}
	for c := 0; c < 8; c++ {
		for k := 0; k < 8; k++ {
			var s float64
			for r := 0; r < 8; r++ {
				s += tmp[r*8+c] * dctCos8[k][r]
			}
			dst[k*8+c] = int32(math.Round(s))
		}
	}
}

// InverseDCT8x8 transforms 8x8 DCT-II coefficients back into spatial samples (max err <= 1).
func InverseDCT8x8(dst *[64]int32, coeffs *[64]int32) {
	var tmp [64]float64
	for r := 0; r < 8; r++ {
		for n := 0; n < 8; n++ {
			var s float64
			for k := 0; k < 8; k++ {
				s += float64(coeffs[r*8+k]) * dctCos8[k][n]
			}
			tmp[r*8+n] = s
		}
	}
	for c := 0; c < 8; c++ {
		for n := 0; n < 8; n++ {
			var s float64
			for k := 0; k < 8; k++ {
				s += tmp[k*8+c] * dctCos8[k][n]
			}
			dst[n*8+c] = int32(math.Round(s))
		}
	}
}

// ── Motion Estimation Metrics (SAD, 4x4 WHT, SATD) ────────────────────────────

// SAD4x4 computes the Sum of Absolute Differences between two strided 4x4 blocks.
func SAD4x4(a []byte, strideA int, b []byte, strideB int) uint32 {
	var sum uint32
	for y := 0; y < 4; y++ {
		ra := a[y*strideA:]
		rb := b[y*strideB:]
		for x := 0; x < 4; x++ {
			d := int32(ra[x]) - int32(rb[x])
			if d < 0 {
				d = -d
			}
			sum += uint32(d)
		}
	}
	return sum
}

// WHT4x4 computes the 4x4 Hadamard transform of signed residuals into dst.
func WHT4x4(dst, src *[16]int32) {
	var t [16]int32
	for r := 0; r < 4; r++ {
		b := r * 4
		a0, a1, a2, a3 := src[b], src[b+1], src[b+2], src[b+3]
		s0, s1 := a0+a3, a1+a2
		d0, d1 := a0-a3, a1-a2
		t[b] = s0 + s1
		t[b+1] = d0 + d1
		t[b+2] = s0 - s1
		t[b+3] = d0 - d1
	}
	for c := 0; c < 4; c++ {
		a0, a1, a2, a3 := t[c], t[4+c], t[8+c], t[12+c]
		s0, s1 := a0+a3, a1+a2
		d0, d1 := a0-a3, a1-a2
		dst[c] = s0 + s1
		dst[4+c] = d0 + d1
		dst[8+c] = s0 - s1
		dst[12+c] = d0 - d1
	}
}

// SATD4x4 computes the Sum of Absolute Transformed Differences using a 4x4 Hadamard transform.
func SATD4x4(a []byte, strideA int, b []byte, strideB int) uint32 {
	var diff, trans [16]int32
	for y := 0; y < 4; y++ {
		ra := a[y*strideA:]
		rb := b[y*strideB:]
		for x := 0; x < 4; x++ {
			diff[y*4+x] = int32(ra[x]) - int32(rb[x])
		}
	}
	WHT4x4(&trans, &diff)
	var sum uint32
	for _, v := range trans {
		if v < 0 {
			v = -v
		}
		sum += uint32(v)
	}
	return (sum + 1) >> 1
}

// ── QOI-Style Fast Lossless RGBA8 Frame Codec ─────────────────────────────────

type qoiPixel struct{ r, g, b, a byte }

func qoiHash(p qoiPixel) int {
	return int(uint32(p.r)*3+uint32(p.g)*5+uint32(p.b)*7+uint32(p.a)*11) & 63
}

// EncodeQOI losslessly compresses an RGBA8 pixel slice into caller-owned dst with 0 allocs.
func EncodeQOI(dst, rgba []byte, width, height int) (int, error) {
	numPx := width * height
	if width <= 0 || height <= 0 || len(rgba) < numPx*4 {
		return 0, ErrInvalidFormat
	}
	if len(dst) < 14+8 {
		return 0, ErrBufferTooSmall
	}
	copy(dst[0:4], "qoif")
	dst[4], dst[5], dst[6], dst[7] = byte(width>>24), byte(width>>16), byte(width>>8), byte(width)
	dst[8], dst[9], dst[10], dst[11] = byte(height>>24), byte(height>>16), byte(height>>8), byte(height)
	dst[12] = 4 // RGBA
	dst[13] = 0 // sRGB
	off := 14

	var table [64]qoiPixel
	prev := qoiPixel{a: 255}
	run := 0
	emit := func(b byte) error {
		if off >= len(dst) {
			return ErrBufferTooSmall
		}
		dst[off] = b
		off++
		return nil
	}
	for i := 0; i < numPx; i++ {
		px := qoiPixel{r: rgba[i*4], g: rgba[i*4+1], b: rgba[i*4+2], a: rgba[i*4+3]}
		if px == prev {
			run++
			if run == 62 || i == numPx-1 {
				if err := emit(0xc0 | byte(run-1)); err != nil {
					return 0, err
				}
				run = 0
			}
			continue
		}
		if run > 0 {
			if err := emit(0xc0 | byte(run-1)); err != nil {
				return 0, err
			}
			run = 0
		}
		idx := qoiHash(px)
		if table[idx] == px {
			if err := emit(byte(idx)); err != nil {
				return 0, err
			}
		} else {
			table[idx] = px
			if px.a == prev.a {
				dr := int8(px.r - prev.r)
				dg := int8(px.g - prev.g)
				db := int8(px.b - prev.b)
				dgr := dr - dg
				dgb := db - dg
				if dr >= -2 && dr <= 1 && dg >= -2 && dg <= 1 && db >= -2 && db <= 1 {
					if err := emit(0x40 | byte((dr+2)<<4) | byte((dg+2)<<2) | byte(db+2)); err != nil {
						return 0, err
					}
				} else if dg >= -32 && dg <= 31 && dgr >= -8 && dgr <= 7 && dgb >= -8 && dgb <= 7 {
					if err := emit(0x80 | byte(dg+32)); err != nil {
						return 0, err
					}
					if err := emit(byte((dgr+8)<<4) | byte(dgb+8)); err != nil {
						return 0, err
					}
				} else {
					if err := emit(0xfe); err != nil {
						return 0, err
					}
					if err := emit(px.r); err != nil {
						return 0, err
					}
					if err := emit(px.g); err != nil {
						return 0, err
					}
					if err := emit(px.b); err != nil {
						return 0, err
					}
				}
			} else {
				if err := emit(0xff); err != nil {
					return 0, err
				}
				if err := emit(px.r); err != nil {
					return 0, err
				}
				if err := emit(px.g); err != nil {
					return 0, err
				}
				if err := emit(px.b); err != nil {
					return 0, err
				}
				if err := emit(px.a); err != nil {
					return 0, err
				}
			}
		}
		prev = px
	}
	if off+8 > len(dst) {
		return 0, ErrBufferTooSmall
	}
	copy(dst[off:off+8], []byte{0, 0, 0, 0, 0, 0, 0, 1})
	return off + 8, nil
}

// DecodeQOI losslessly decodes a QOI buffer into caller-owned RGBA8 slice with 0 allocs.
func DecodeQOI(dst, src []byte) (width, height int, err error) {
	if len(src) < 14+8 || string(src[0:4]) != "qoif" {
		return 0, 0, ErrInvalidFormat
	}
	width = int(src[4])<<24 | int(src[5])<<16 | int(src[6])<<8 | int(src[7])
	height = int(src[8])<<24 | int(src[9])<<16 | int(src[10])<<8 | int(src[11])
	numPx := width * height
	if width <= 0 || height <= 0 || len(dst) < numPx*4 {
		return 0, 0, ErrBufferTooSmall
	}
	var table [64]qoiPixel
	px := qoiPixel{a: 255}
	run := 0
	in := 14
	end := len(src) - 8
	for i := 0; i < numPx; i++ {
		if run > 0 {
			run--
		} else if in < end {
			b := src[in]
			in++
			switch {
			case b == 0xfe:
				if in+3 > end {
					return 0, 0, ErrTruncated
				}
				px.r, px.g, px.b = src[in], src[in+1], src[in+2]
				in += 3
			case b == 0xff:
				if in+4 > end {
					return 0, 0, ErrTruncated
				}
				px.r, px.g, px.b, px.a = src[in], src[in+1], src[in+2], src[in+3]
				in += 4
			case b&0xc0 == 0x00:
				px = table[b]
			case b&0xc0 == 0x40:
				px.r += ((b >> 4) & 0x03) - 2
				px.g += ((b >> 2) & 0x03) - 2
				px.b += (b & 0x03) - 2
			case b&0xc0 == 0x80:
				if in >= end {
					return 0, 0, ErrTruncated
				}
				b2 := src[in]
				in++
				dg := (b & 0x3f) - 32
				px.r += dg - 8 + ((b2 >> 4) & 0x0f)
				px.g += dg
				px.b += dg - 8 + (b2 & 0x0f)
			case b&0xc0 == 0xc0:
				run = int(b & 0x3f)
			}
			table[qoiHash(px)] = px
		} else {
			return 0, 0, ErrTruncated
		}
		dst[i*4], dst[i*4+1], dst[i*4+2], dst[i*4+3] = px.r, px.g, px.b, px.a
	}
	return width, height, nil
}
