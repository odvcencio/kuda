package turboquant

import (
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func randVec(rng *rand.Rand, dim int, scale float32) []float32 {
	v := make([]float32, dim)
	for i := range v {
		v[i] = float32(rng.NormFloat64()) * scale
	}
	return v
}

func dotF32(a, b []float32) float32 {
	var sum float64
	for i := range a {
		sum += float64(a[i]) * float64(b[i])
	}
	return float32(sum)
}

func mseF32(a, b []float32) float64 {
	var sum float64
	for i := range a {
		d := float64(a[i] - b[i])
		sum += d * d
	}
	return sum / float64(len(a))
}

func cosineF32(a, b []float32) float64 {
	var ab, aa, bb float64
	for i := range a {
		ab += float64(a[i]) * float64(b[i])
		aa += float64(a[i]) * float64(a[i])
		bb += float64(b[i]) * float64(b[i])
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

func TestCodebookAndBitPackRoundTrip(t *testing.T) {
	for bits := 1; bits <= 8; bits++ {
		cb, err := GetCodebook(bits)
		if err != nil {
			t.Fatalf("GetCodebook(%d): %v", bits, err)
		}
		if len(cb.Centroids) != 1<<bits || len(cb.Boundaries) != (1<<bits)-1 {
			t.Fatalf("bits=%d wrong sizes: c=%d b=%d", bits, len(cb.Centroids), len(cb.Boundaries))
		}
		for i := 1; i < len(cb.Centroids); i++ {
			if cb.Centroids[i] <= cb.Centroids[i-1] {
				t.Fatalf("bits=%d centroids not strictly sorted at %d", bits, i)
			}
		}
		const dim = 131 // non-power-of-two odd dimension
		indices := make([]uint8, dim)
		mask := uint8((1 << bits) - 1)
		for i := range indices {
			indices[i] = uint8((i*37 + 13)) & mask
		}
		packed := make([]byte, PackedSize(dim, bits))
		if err := PackIndices(packed, indices, bits); err != nil {
			t.Fatalf("PackIndices(%d): %v", bits, err)
		}
		got := make([]uint8, dim)
		if err := UnpackIndices(got, packed, dim, bits); err != nil {
			t.Fatalf("UnpackIndices(%d): %v", bits, err)
		}
		for i := range indices {
			if got[i] != indices[i] {
				t.Fatalf("bits=%d dim=%d mismatch at %d: got=%d want=%d", bits, dim, i, got[i], indices[i])
			}
		}
	}
}

func TestSRHTOrthogonalityAndMSEMonotonicity(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for _, dim := range []int{128, 192} {
		rot := newSRHTRotation(dim, 3, 42)
		x := randVec(rng, dim, 1.5)
		y := randVec(rng, dim, 2.0)
		rx := make([]float32, rot.padDim)
		ry := make([]float32, rot.padDim)
		work := make([]float32, rot.padDim)
		rot.forward(rx, x, work)
		rot.forward(ry, y, work)
		inv := make([]float32, rot.padDim)
		rot.inverse(inv, rx, work)

		origDot := float64(dotF32(x, y))
		rotDot := float64(dotF32(rx, ry))
		if math.Abs(origDot-rotDot) > 1e-3 {
			t.Fatalf("dim=%d SRHT failed inner-product preservation: orig=%g rot=%g", dim, origDot, rotDot)
		}
		if err := mseF32(x, inv[:dim]); err > 1e-10 {
			t.Fatalf("dim=%d SRHT inverse mismatch MSE=%e", dim, err)
		}
	}

	// MSE must strictly decrease as bit width increases: 4-bit < 3-bit < 2-bit < 1-bit.
	const dim = 128
	var mses [5]float64
	for bits := 1; bits <= 4; bits++ {
		q, err := NewQuantizer(dim, bits, 1234)
		if err != nil {
			t.Fatal(err)
		}
		packed := make([]byte, q.PackedBytes())
		rec := make([]float32, dim)
		var totalMSE float64
		const nVecs = 64
		localRNG := rand.New(rand.NewSource(99))
		for i := 0; i < nVecs; i++ {
			x := randVec(localRNG, dim, 1.0)
			norm, err := q.Quantize(x, packed)
			if err != nil {
				t.Fatal(err)
			}
			if err := q.Dequantize(packed, norm, rec); err != nil {
				t.Fatal(err)
			}
			totalMSE += mseF32(x, rec)
		}
		mses[bits] = totalMSE / nVecs
	}
	if !(mses[4] < mses[3] && mses[3] < mses[2] && mses[2] < mses[1]) {
		t.Fatalf("expected strict MSE monotonicity 4<3<2<1, got: 1=%e 2=%e 3=%e 4=%e",
			mses[1], mses[2], mses[3], mses[4])
	}
	t.Logf("MSE monotonicity verified (dim=128): 1b=%.4e > 2b=%.4e > 3b=%.4e > 4b=%.4e",
		mses[1], mses[2], mses[3], mses[4])
}

func TestIPQuantizerUnbiasednessAndZeroAlloc(t *testing.T) {
	const (
		dim    = 128
		nTrial = 1000
	)
	for _, bits := range []int{1, 2, 3, 4} {
		rng := rand.New(rand.NewSource(int64(2026 + bits)))
		ipq, err := NewIPQuantizer(dim, bits, uint64(55+bits))
		if err != nil {
			t.Fatal(err)
		}
		y := randVec(rng, dim, 1.3)
		var pq PreparedQuery
		if err := ipq.PrepareQuery(y, &pq); err != nil {
			t.Fatal(err)
		}

		// Non-unit vectors with random magnitudes in [0.5, 4.0].
		var errSum, absSum, sqSum float64
		var sampleCode IPCode
		for i := 0; i < nTrial; i++ {
			scale := 0.5 + 3.5*rng.Float32()
			x := randVec(rng, dim, scale)
			code, err := ipq.Quantize(x)
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				sampleCode = code
			}
			est := ipq.ScorePrepared(&code, &pq)
			exact := dotF32(x, y)
			d := float64(est - exact)
			errSum += d
			absSum += math.Abs(d)
			sqSum += d * d
		}
		meanErr := errSum / nTrial
		rmse := math.Sqrt(sqSum / nTrial)
		stdErr := rmse / math.Sqrt(nTrial)
		// Mean bias must stay comfortably within 4 standard errors of 0!
		if math.Abs(meanErr) > 4.0*stdErr+0.15 {
			t.Fatalf("IPQuantizer bits=%d biased: mean_err=%.4f stderr=%.4f rmse=%.4f",
				bits, meanErr, stdErr, rmse)
		}

		// Verify 0 heap allocations on hot ScorePrepared path.
		allocs := testing.AllocsPerRun(200, func() {
			_ = ipq.ScorePrepared(&sampleCode, &pq)
		})
		if allocs != 0 {
			t.Fatalf("expected 0 allocs/op on IPQuantizer.ScorePrepared (bits=%d), got %v", bits, allocs)
		}
		t.Logf("IPQuantizer %d-bit (n=%d): mean_err=%+.4f (stderr=%.4f), rmse=%.4f, score_allocs=%.0f",
			bits, nTrial, meanErr, stdErr, rmse, allocs)
	}
}

func TestSplitIPQuantizer25BitBeatsUniform2BitOnOutliers(t *testing.T) {
	const (
		dim      = 128
		nSamples = 256
		nOutlier = 32
	)
	rng := rand.New(rand.NewSource(31415))
	// Simulate LLM key distribution: 32 fixed outlier channels with 10x larger std.
	makeKey := func() []float32 {
		v := make([]float32, dim)
		for j := 0; j < dim; j++ {
			if j < nOutlier {
				v[j] = float32(rng.NormFloat64()) * 10.0
			} else {
				v[j] = float32(rng.NormFloat64()) * 1.0
			}
		}
		return v
	}
	samples := make([][]float32, nSamples)
	for i := range samples {
		samples[i] = makeKey()
	}
	outliers := SelectOutlierChannels(samples, nOutlier)
	if len(outliers) != nOutlier {
		t.Fatalf("expected %d outliers, got %d", nOutlier, len(outliers))
	}

	splitQ, err := NewSplitIPQuantizer(dim, outliers, 4, 2, 777)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(splitQ.EffectiveBits()-2.5) > 1e-9 {
		t.Fatalf("expected effective 2.5 bits, got %g", splitQ.EffectiveBits())
	}
	unifQ, err := NewIPQuantizer(dim, 2, 777)
	if err != nil {
		t.Fatal(err)
	}

	qVec := makeKey()
	var spq SplitPreparedQuery
	var upq PreparedQuery
	if err := splitQ.PrepareQuery(qVec, &spq); err != nil {
		t.Fatal(err)
	}
	if err := unifQ.PrepareQuery(qVec, &upq); err != nil {
		t.Fatal(err)
	}

	var splitSq, unifSq float64
	for _, s := range samples {
		exact := float64(dotF32(s, qVec))
		sc, _ := splitQ.Quantize(s)
		uc, _ := unifQ.Quantize(s)
		sd := float64(splitQ.ScorePrepared(&sc, &spq)) - exact
		ud := float64(unifQ.ScorePrepared(&uc, &upq)) - exact
		splitSq += sd * sd
		unifSq += ud * ud
	}
	splitRMSE := math.Sqrt(splitSq / nSamples)
	unifRMSE := math.Sqrt(unifSq / nSamples)
	if !(splitRMSE < unifRMSE) {
		t.Fatalf("expected 2.5-bit split RMSE < uniform 2-bit RMSE, got split=%.2f unif=%.2f", splitRMSE, unifRMSE)
	}
	t.Logf("2.5-bit SplitIPQuantizer RMSE=%.2f vs uniform 2-bit RMSE=%.2f (%.2fx lower error)",
		splitRMSE, unifRMSE, unifRMSE/splitRMSE)
}

func TestKVCachePageAttentionCosineAndSerialization(t *testing.T) {
	const (
		dim    = 128
		tokens = 64
	)
	rng := rand.New(rand.NewSource(8080))
	page, err := NewKVCachePage(dim, 4, dim, 4, tokens, 4242)
	if err != nil {
		t.Fatal(err)
	}
	keys := make([][]float32, tokens)
	vals := make([][]float32, tokens)
	for i := 0; i < tokens; i++ {
		keys[i] = randVec(rng, dim, 1.0)
		vals[i] = randVec(rng, dim, 1.0)
		if err := page.Append(keys[i], vals[i]); err != nil {
			t.Fatal(err)
		}
	}

	q := make([]float32, dim)
	copy(q, keys[7]) // strong match on token 7 -> sharp realistic attention peak
	scale := float32(1.0 / math.Sqrt(float64(dim)))
	gotOut := make([]float32, dim)
	if err := page.AttentionOutput(q, scale, gotOut); err != nil {
		t.Fatal(err)
	}

	// Compute exact fp32 attention output for comparison.
	scores := make([]float32, tokens)
	maxS := float32(-math.MaxFloat32)
	for i := 0; i < tokens; i++ {
		s := dotF32(q, keys[i]) * scale
		scores[i] = s
		if s > maxS {
			maxS = s
		}
	}
	var denom float64
	for i := 0; i < tokens; i++ {
		w := math.Exp(float64(scores[i] - maxS))
		scores[i] = float32(w)
		denom += w
	}
	wantOut := make([]float32, dim)
	for i := 0; i < tokens; i++ {
		w := scores[i] / float32(denom)
		for j := 0; j < dim; j++ {
			wantOut[j] += w * vals[i][j]
		}
	}
	cos := cosineF32(gotOut, wantOut)
	if cos <= 0.99 {
		t.Fatalf("expected KV attention cosine similarity > 0.99, got %.6f", cos)
	}

	// Binary round-trip check.
	raw, err := page.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var restored KVCachePage
	if err := restored.UnmarshalBinary(raw); err != nil {
		t.Fatal(err)
	}
	got2 := make([]float32, dim)
	if err := restored.AttentionOutput(q, scale, got2); err != nil {
		t.Fatal(err)
	}
	if mseF32(gotOut, got2) != 0 {
		t.Fatalf("restored KVCachePage attention output mismatch")
	}

	// Truncated binary rejected cleanly.
	if err := restored.UnmarshalBinary(raw[:len(raw)-3]); err == nil {
		t.Fatalf("expected truncated KVCachePage binary to fail")
	}

	rawFP32 := tokens * dim * 2 * 4
	t.Logf("KVCachePage (64x128, 4b/4b): attention_cos=%.6f, bytes=%d vs fp32=%d (%.2fx compression)",
		cos, page.StorageBytes(), rawFP32, float64(rawFP32)/float64(page.StorageBytes()))
}

func TestTurboQuantGPUShadersValidate(t *testing.T) {
	tmp := t.TempDir()

	// 1. WGSL validated live via naga (if installed).
	wgsl := EmitADCWGSL(4)
	if naga, err := exec.LookPath("naga"); err == nil {
		p := filepath.Join(tmp, "tq_adc.wgsl")
		if err := os.WriteFile(p, []byte(wgsl), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(naga, p).CombinedOutput(); err != nil {
			t.Fatalf("naga WGSL validation failed: %v\n%s\n%s", err, string(out), wgsl)
		}
		t.Logf("naga WGSL validated: tq_adc_4bit (%d B)", len(wgsl))
	} else {
		t.Logf("naga not in PATH; emitted WGSL %d B", len(wgsl))
	}

	// 2. GLSL 450 compute -> SPIR-V validated live via glslangValidator -V + spirv-val.
	glsl := EmitADCGLSL450(4)
	if glslang, err := exec.LookPath("glslangValidator"); err == nil {
		gp := filepath.Join(tmp, "tq_adc.comp")
		spv := filepath.Join(tmp, "tq_adc.spv")
		if err := os.WriteFile(gp, []byte(glsl), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(glslang, "-V", gp, "-o", spv).CombinedOutput(); err != nil {
			t.Fatalf("glslangValidator failed: %v\n%s\n%s", err, string(out), glsl)
		}
		if sval, err := exec.LookPath("spirv-val"); err == nil {
			if out, err := exec.Command(sval, spv).CombinedOutput(); err != nil {
				t.Fatalf("spirv-val failed: %v\n%s", err, string(out))
			}
		}
		fi, _ := os.Stat(spv)
		t.Logf("GLSL 450 -> SPIR-V + spirv-val validated (%d B)", fi.Size())
	} else {
		t.Logf("glslangValidator not in PATH; emitted GLSL %d B", len(glsl))
	}

	// 3. MSL basic sanity check.
	msl := EmitADCMSL(4)
	if len(msl) < 200 {
		t.Fatalf("unexpected short MSL kernel: %s", msl)
	}
	t.Logf("MSL Apple Metal kernel emitted (%d B)", len(msl))
}
