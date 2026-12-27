package eos

import "math"

// Binary memory units for consumer GPU residency accounting.
const (
	KiB int64 = 1024
	MiB int64 = 1024 * KiB
	GiB int64 = 1024 * MiB

	// DefaultConsumerReserveBytes is the illustrative 2 GiB reserve for
	// runtime workspaces, display overhead, and driver allocations.
	DefaultConsumerReserveBytes int64 = 2 * GiB

	consumerBudgetBasis = "analytic_memory_only_not_runtime_tok_s"
)

// ModelShape describes a transformer's parameter count and KV-cache geometry.
// Parameter count alone cannot determine KV memory; Layers, KVHeads, and
// HeadDim must be specified explicitly.
type ModelShape struct {
	Name            string  `json:"name"`
	ParamsBillions  float64 `json:"params_billions"`
	Layers          int64   `json:"layers"`
	KVHeads         int64   `json:"kv_heads"`
	HeadDim         int64   `json:"head_dim"`
	MaxModelContext int64   `json:"max_model_context,omitempty"`
}

// ModelShape7B returns the 7B GQA reference geometry (32 layers, 8 KV heads, 128 dim).
func ModelShape7B() ModelShape {
	return ModelShape{Name: "7B", ParamsBillions: 7, Layers: 32, KVHeads: 8, HeadDim: 128}
}

// ModelShape8B returns the 8B GQA reference geometry (32 layers, 8 KV heads, 128 dim).
func ModelShape8B() ModelShape {
	return ModelShape{Name: "8B", ParamsBillions: 8, Layers: 32, KVHeads: 8, HeadDim: 128}
}

// ModelShape14B returns the 14B GQA reference geometry (48 layers, 8 KV heads, 128 dim).
func ModelShape14B() ModelShape {
	return ModelShape{Name: "14B", ParamsBillions: 14, Layers: 48, KVHeads: 8, HeadDim: 128}
}

// ModelShape32B returns the 32B GQA reference geometry (64 layers, 8 KV heads, 128 dim).
func ModelShape32B() ModelShape {
	return ModelShape{Name: "32B", ParamsBillions: 32, Layers: 64, KVHeads: 8, HeadDim: 128}
}

// QuantConfig specifies weight quantization, KV-cache precision, batch size,
// target context length, and scratch/runtime reserve bytes.
type QuantConfig struct {
	WeightProfile           string  `json:"weight_profile"`
	WeightBits              float64 `json:"weight_bits"`
	WeightMetadataBytes     int64   `json:"weight_metadata_bytes,omitempty"`
	KVProfile               string  `json:"kv_profile"`
	KVBits                  float64 `json:"kv_bits"`
	KVOverheadBytesPerToken int64   `json:"kv_overhead_bytes_per_token,omitempty"`
	BatchSize               int64   `json:"batch_size,omitempty"`
	ContextTokens           int64   `json:"context_tokens,omitempty"`
	ScratchBytes            int64   `json:"scratch_bytes,omitempty"` // 0 defaults to DefaultConsumerReserveBytes (2 GiB)
}

// QuantQ4IdealFP16KV configures ideal 4-bit weights with FP16 KV cache.
func QuantQ4IdealFP16KV(contextTokens int64) QuantConfig {
	return QuantConfig{
		WeightProfile: "Q4",
		WeightBits:    4.0,
		KVProfile:     "FP16",
		KVBits:        16.0,
		BatchSize:     1,
		ContextTokens: contextTokens,
		ScratchBytes:  DefaultConsumerReserveBytes,
	}
}

// QuantQ4IdealTQ25KV configures ideal 4-bit weights with a 2.5-bit TurboQuant KV cache.
func QuantQ4IdealTQ25KV(contextTokens int64) QuantConfig {
	return QuantConfig{
		WeightProfile: "Q4",
		WeightBits:    4.0,
		KVProfile:     "TQ2.5",
		KVBits:        2.5,
		BatchSize:     1,
		ContextTokens: contextTokens,
		ScratchBytes:  DefaultConsumerReserveBytes,
	}
}

// QuantQ4KFP16KV configures Q4_K (4.5 bpw effective) weights with FP16 KV cache.
func QuantQ4KFP16KV(contextTokens int64) QuantConfig {
	return QuantConfig{
		WeightProfile: "Q4_K",
		WeightBits:    4.5,
		KVProfile:     "FP16",
		KVBits:        16.0,
		BatchSize:     1,
		ContextTokens: contextTokens,
		ScratchBytes:  DefaultConsumerReserveBytes,
	}
}

// QuantQ4KTQ25KV configures Q4_K (4.5 bpw effective) weights with 2.5-bit TurboQuant KV cache.
func QuantQ4KTQ25KV(contextTokens int64) QuantConfig {
	return QuantConfig{
		WeightProfile: "Q4_K",
		WeightBits:    4.5,
		KVProfile:     "TQ2.5",
		KVBits:        2.5,
		BatchSize:     1,
		ContextTokens: contextTokens,
		ScratchBytes:  DefaultConsumerReserveBytes,
	}
}

// QuantQ8IdealFP16KV configures ideal 8-bit weights with FP16 KV cache.
func QuantQ8IdealFP16KV(contextTokens int64) QuantConfig {
	return QuantConfig{
		WeightProfile: "Q8",
		WeightBits:    8.0,
		KVProfile:     "FP16",
		KVBits:        16.0,
		BatchSize:     1,
		ContextTokens: contextTokens,
		ScratchBytes:  DefaultConsumerReserveBytes,
	}
}

// QuantFP16 configures FP16 weights and FP16 KV cache.
func QuantFP16(contextTokens int64) QuantConfig {
	return QuantConfig{
		WeightProfile: "FP16",
		WeightBits:    16.0,
		KVProfile:     "FP16",
		KVBits:        16.0,
		BatchSize:     1,
		ContextTokens: contextTokens,
		ScratchBytes:  DefaultConsumerReserveBytes,
	}
}

// ConsumerGPUBudget holds the deterministic analytic VRAM breakdown for one
// consumer GPU envelope. It computes static memory residency only and never
// extrapolates runtime tokens per second.
type ConsumerGPUBudget struct {
	ModelName        string `json:"model_name"`
	GPUMemGiB        int    `json:"gpu_mem_gib"`
	GPUMemBytes      int64  `json:"gpu_mem_bytes"`
	WeightProfile    string `json:"weight_profile"`
	KVProfile        string `json:"kv_profile"`
	BatchSize        int64  `json:"batch_size"`
	ContextTokens    int64  `json:"context_tokens"`
	WeightsBytes     int64  `json:"weights_bytes"`
	KVBytesPerToken  int64  `json:"kv_bytes_per_token"`
	KVCacheBytes     int64  `json:"kv_cache_bytes"`
	ScratchBytes     int64  `json:"scratch_bytes"`
	TotalBytes       int64  `json:"total_bytes"`
	HeadroomBytes    int64  `json:"headroom_bytes"`
	Fits             bool   `json:"fits"`
	MaxContextTokens int64  `json:"max_context_tokens"`
	Basis            string `json:"basis"`
}

// EstimateConsumerInference computes deterministic weight, KV-cache, scratch,
// headroom, fit status, and maximum context length for a consumer GPU memory
// envelope (for example 8, 16, or 24 GiB). Ideal/effective weight payloads are
// rounded upward to whole MiB page boundaries.
func EstimateConsumerInference(shape ModelShape, q QuantConfig, gpuMemGiB int) ConsumerGPUBudget {
	out := ConsumerGPUBudget{
		ModelName:     shape.Name,
		GPUMemGiB:     gpuMemGiB,
		WeightProfile: q.WeightProfile,
		KVProfile:     q.KVProfile,
		ContextTokens: q.ContextTokens,
		Basis:         consumerBudgetBasis,
	}

	batch := q.BatchSize
	if batch <= 0 {
		batch = 1
	}
	out.BatchSize = batch

	scratch := q.ScratchBytes
	if scratch == 0 {
		scratch = DefaultConsumerReserveBytes
	}
	out.ScratchBytes = scratch

	if gpuMemGiB <= 0 ||
		shape.ParamsBillions <= 0 || math.IsNaN(shape.ParamsBillions) || math.IsInf(shape.ParamsBillions, 0) ||
		shape.Layers <= 0 || shape.KVHeads <= 0 || shape.HeadDim <= 0 ||
		q.WeightBits <= 0 || math.IsNaN(q.WeightBits) || math.IsInf(q.WeightBits, 0) ||
		q.KVBits <= 0 || math.IsNaN(q.KVBits) || math.IsInf(q.KVBits, 0) ||
		q.WeightMetadataBytes < 0 || q.KVOverheadBytesPerToken < 0 ||
		q.ContextTokens < 0 || scratch < 0 {
		out.Basis = "invalid_budget_parameters"
		return out
	}

	gpuBytes := int64(gpuMemGiB) * GiB
	out.GPUMemBytes = gpuBytes

	rawWeightBytes := math.Ceil(shape.ParamsBillions * 1e9 * q.WeightBits / 8.0)
	weightBytes := alignUpMiB(int64(rawWeightBytes) + q.WeightMetadataBytes)
	out.WeightsBytes = weightBytes

	// 2 accounts for both key and value tensors per layer and KV head.
	kvElemsPerTok := float64(2 * shape.Layers * shape.KVHeads * shape.HeadDim)
	kvBytesPerTok := int64(math.Ceil(kvElemsPerTok*q.KVBits/8.0)) + q.KVOverheadBytesPerToken
	out.KVBytesPerToken = kvBytesPerTok

	availForKV := gpuBytes - weightBytes - scratch
	if availForKV > 0 && kvBytesPerTok > 0 {
		maxCtx := availForKV / (batch * kvBytesPerTok)
		if shape.MaxModelContext > 0 && maxCtx > shape.MaxModelContext {
			maxCtx = shape.MaxModelContext
		}
		out.MaxContextTokens = maxCtx
	}

	var kvCacheBytes int64
	if q.ContextTokens > 0 && kvBytesPerTok > 0 {
		perSeq := batch * kvBytesPerTok
		if q.ContextTokens > math.MaxInt64/perSeq {
			kvCacheBytes = math.MaxInt64 / 2
		} else {
			kvCacheBytes = q.ContextTokens * perSeq
		}
	}
	out.KVCacheBytes = kvCacheBytes

	totalBytes := weightBytes + kvCacheBytes + scratch
	if kvCacheBytes >= math.MaxInt64/2 {
		totalBytes = math.MaxInt64 / 2
	}
	out.TotalBytes = totalBytes
	out.HeadroomBytes = gpuBytes - totalBytes
	out.Fits = out.HeadroomBytes >= 0
	return out
}

func alignUpMiB(n int64) int64 {
	if n <= 0 {
		return 0
	}
	return ((n + MiB - 1) / MiB) * MiB
}
