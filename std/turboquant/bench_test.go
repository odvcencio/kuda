package turboquant

import (
	"math/rand"
	"testing"
)

func BenchmarkMSEQuantize128_4Bit(b *testing.B) {
	q, _ := NewQuantizer(128, 4, 42)
	rng := rand.New(rand.NewSource(1))
	x := randVec(rng, 128, 1.0)
	dst := make([]byte, q.PackedBytes())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = q.Quantize(x, dst)
	}
}

func BenchmarkMSEScorePrepared128_4Bit(b *testing.B) {
	q, _ := NewQuantizer(128, 4, 42)
	rng := rand.New(rand.NewSource(2))
	x := randVec(rng, 128, 1.0)
	y := randVec(rng, 128, 1.0)
	dst := make([]byte, q.PackedBytes())
	norm, _ := q.Quantize(x, dst)
	var pq PreparedQuery
	_ = q.PrepareQuery(y, &pq)
	b.ReportAllocs()
	b.ResetTimer()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += q.ScorePrepared(dst, norm, &pq)
	}
	_ = sink
}

func BenchmarkIPScorePrepared128_3Bit(b *testing.B) {
	q, _ := NewIPQuantizer(128, 3, 42)
	rng := rand.New(rand.NewSource(3))
	x := randVec(rng, 128, 1.0)
	y := randVec(rng, 128, 1.0)
	code, _ := q.Quantize(x)
	var pq PreparedQuery
	_ = q.PrepareQuery(y, &pq)
	b.ReportAllocs()
	b.ResetTimer()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += q.ScorePrepared(&code, &pq)
	}
	_ = sink
}

func BenchmarkKVCacheAttention64x128(b *testing.B) {
	page, _ := NewKVCachePage(128, 4, 128, 4, 64, 42)
	rng := rand.New(rand.NewSource(4))
	for i := 0; i < 64; i++ {
		_ = page.Append(randVec(rng, 128, 1.0), randVec(rng, 128, 1.0))
	}
	y := randVec(rng, 128, 1.0)
	out := make([]float32, 128)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = page.AttentionOutput(y, 0.08838835, out)
	}
}
