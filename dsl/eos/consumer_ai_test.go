package eos

import (
	"errors"
	"strings"
	"testing"
)

func TestPlacementStrictDeviceFailsClosed(t *testing.T) {
	// Device targets without bound compute pipelines must fail closed under
	// strict mode (and when mode is empty), naming both target and missing kernel.
	for _, target := range []BackendTarget{BackendVulkan, BackendWebGPU, BackendDirectML} {
		for _, mode := range []PlacementMode{PlacementStrictDevice, ""} {
			_, err := ResolveBackendPlacement(target, mode)
			if err == nil {
				t.Fatalf("target=%s mode=%q: expected strict failure, got nil", target, mode)
			}
			if !errors.Is(err, ErrDeviceKernelUnavailable) {
				t.Fatalf("target=%s mode=%q: expected ErrDeviceKernelUnavailable, got %v", target, mode, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, string(target)) {
				t.Fatalf("target=%s: error missing target name: %s", target, msg)
			}
			if !strings.Contains(msg, string(target)+":device_compute_pipeline") {
				t.Fatalf("target=%s: error missing kernel identifier: %s", target, msg)
			}
		}
	}

	// CUDA and Metal have active device paths and execute without fallback.
	for _, target := range []BackendTarget{BackendCUDA, BackendMetal} {
		dec, err := ResolveBackendPlacement(target, PlacementStrictDevice)
		if err != nil {
			t.Fatalf("target=%s: unexpected error: %v", target, err)
		}
		if dec.ExecutedOn != target || dec.UsedHostFallback {
			t.Fatalf("target=%s: expected native device execution, got %+v", target, dec)
		}
		if !strings.Contains(dec.Provenance, "host_fallback=false") {
			t.Fatalf("target=%s: provenance missing host_fallback=false: %s", target, dec.Provenance)
		}
	}

	// Explicit CPU execution is always valid and is not marked as a fallback.
	cpuDec, err := ResolveBackendPlacement(BackendCPU, PlacementStrictDevice)
	if err != nil {
		t.Fatalf("cpu: unexpected error: %v", err)
	}
	if cpuDec.ExecutedOn != BackendCPU || cpuDec.UsedHostFallback {
		t.Fatalf("cpu: unexpected decision %+v", cpuDec)
	}
}

func TestPlacementAllowHostFallbackProvenance(t *testing.T) {
	for _, target := range []BackendTarget{BackendVulkan, BackendWebGPU, BackendDirectML} {
		dec, err := ResolveBackendPlacement(target, PlacementAllowHostFallback)
		if err != nil {
			t.Fatalf("target=%s allow fallback: unexpected error: %v", target, err)
		}
		if dec.Target != target || dec.ExecutedOn != BackendCPU || !dec.UsedHostFallback {
			t.Fatalf("target=%s: expected explicit host fallback decision, got %+v", target, dec)
		}
		if dec.MissingKernel == "" || dec.FallbackReason == "" {
			t.Fatalf("target=%s: fallback missing metadata: %+v", target, dec)
		}
		if !strings.Contains(dec.Provenance, "host_fallback=true") ||
			!strings.Contains(dec.Provenance, "missing_kernel="+dec.MissingKernel) {
			t.Fatalf("target=%s: provenance incomplete: %s", target, dec.Provenance)
		}
	}
}

func TestPlacementPerKernelCapabilityMatrix(t *testing.T) {
	cat := DefaultBackendCatalog()
	cat[BackendVulkan] = BackendStatus{
		Target:     BackendVulkan,
		DevicePath: true,
		SupportedKernels: map[string]bool{
			"q4_q8_matvec": true,
		},
		Reason: "partial vulkan compute rollout",
	}

	// Supported kernel runs on Vulkan device path.
	okDec, err := ResolveBackendPlacementForKernel(BackendVulkan, "q4_q8_matvec", cat, PlacementStrictDevice)
	if err != nil {
		t.Fatalf("vulkan q4_q8_matvec: unexpected error: %v", err)
	}
	if okDec.ExecutedOn != BackendVulkan || okDec.UsedHostFallback || okDec.Kernel != "q4_q8_matvec" {
		t.Fatalf("unexpected vulkan decision: %+v", okDec)
	}

	// Missing kernel fails closed under strict mode and names the kernel.
	_, err = ResolveBackendPlacementForKernel(BackendVulkan, "turbo_sparse_attention", cat, PlacementStrictDevice)
	if err == nil || !errors.Is(err, ErrDeviceKernelUnavailable) || !strings.Contains(err.Error(), "turbo_sparse_attention") {
		t.Fatalf("expected strict missing kernel error naming turbo_sparse_attention, got %v", err)
	}

	// Same missing kernel falls back explicitly when allowed.
	fbDec, err := ResolveBackendPlacementForKernel(BackendVulkan, "turbo_sparse_attention", cat, PlacementAllowHostFallback)
	if err != nil {
		t.Fatalf("vulkan fallback: unexpected error: %v", err)
	}
	if fbDec.ExecutedOn != BackendCPU || !fbDec.UsedHostFallback || fbDec.MissingKernel != "turbo_sparse_attention" {
		t.Fatalf("unexpected fallback decision: %+v", fbDec)
	}

	// Invalid targets and modes fail closed.
	if _, err := ResolveBackendPlacement("unknown", PlacementStrictDevice); err == nil {
		t.Fatal("expected error for unknown target")
	}
	if _, err := ResolveBackendPlacement(BackendCUDA, "silent"); err == nil {
		t.Fatal("expected error for unknown placement mode")
	}
}

func TestConsumerAIVRAMBudgetReferenceTables(t *testing.T) {
	// Verify exact byte math and max-context upper bounds across 8, 16, and 24 GiB
	// consumer GPU envelopes with ideal Q4 weights and 2 GiB reserve.
	cases := []struct {
		name           string
		shape          ModelShape
		gpuGiB         int
		wantWeightMiB  int64
		wantKVAvailMiB int64
		wantFP16Tokens int64
		wantTQ25Tokens int64
	}{
		{
			name:           "8GiB_7B",
			shape:          ModelShape7B(),
			gpuGiB:         8,
			wantWeightMiB:  3338,
			wantKVAvailMiB: 2806,
			wantFP16Tokens: 22448,
			wantTQ25Tokens: 143667,
		},
		{
			name:           "16GiB_14B",
			shape:          ModelShape14B(),
			gpuGiB:         16,
			wantWeightMiB:  6676,
			wantKVAvailMiB: 7660,
			wantFP16Tokens: 40853,
			wantTQ25Tokens: 261461,
		},
		{
			name:           "24GiB_32B",
			shape:          ModelShape32B(),
			gpuGiB:         24,
			wantWeightMiB:  15259,
			wantKVAvailMiB: 7269,
			wantFP16Tokens: 29076,
			wantTQ25Tokens: 186086,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fp16 := EstimateConsumerInference(tc.shape, QuantQ4IdealFP16KV(0), tc.gpuGiB)
			tq25 := EstimateConsumerInference(tc.shape, QuantQ4IdealTQ25KV(0), tc.gpuGiB)

			if fp16.WeightsBytes != tc.wantWeightMiB*MiB {
				t.Fatalf("weights = %d MiB, want %d MiB", fp16.WeightsBytes/MiB, tc.wantWeightMiB)
			}
			kvAvailMiB := (fp16.GPUMemBytes - fp16.WeightsBytes - fp16.ScratchBytes) / MiB
			if kvAvailMiB != tc.wantKVAvailMiB {
				t.Fatalf("kv avail = %d MiB, want %d MiB", kvAvailMiB, tc.wantKVAvailMiB)
			}
			if fp16.MaxContextTokens != tc.wantFP16Tokens {
				t.Fatalf("fp16 max ctx = %d, want %d", fp16.MaxContextTokens, tc.wantFP16Tokens)
			}
			if tq25.MaxContextTokens != tc.wantTQ25Tokens {
				t.Fatalf("tq25 max ctx = %d, want %d", tq25.MaxContextTokens, tc.wantTQ25Tokens)
			}
			if fp16.Basis != consumerBudgetBasis || tq25.Basis != consumerBudgetBasis {
				t.Fatalf("unexpected basis: fp16=%q tq25=%q", fp16.Basis, tq25.Basis)
			}
		})
	}
}

func TestConsumerAIVRAMBudget8BAndEnvelopes(t *testing.T) {
	// 8B Q4_K (4.5 bpw) + 2.5-bit TurboQuant KV fits 8k and 32k inside 8 GiB,
	// whereas FP16 KV OOMs at 32k inside 8 GiB.
	b8kTQ := EstimateConsumerInference(ModelShape8B(), QuantQ4KTQ25KV(8192), 8)
	b32kTQ := EstimateConsumerInference(ModelShape8B(), QuantQ4KTQ25KV(32768), 8)
	b32kFP16 := EstimateConsumerInference(ModelShape8B(), QuantQ4KFP16KV(32768), 8)

	if !b8kTQ.Fits || !b32kTQ.Fits {
		t.Fatalf("expected 8B Q4_K + TQ2.5 to fit 8k/32k in 8 GiB: 8k=%+v 32k=%+v", b8kTQ, b32kTQ)
	}
	if b32kTQ.WeightsBytes != 4292*MiB {
		t.Fatalf("8B Q4_K weights = %d MiB, want 4292 MiB", b32kTQ.WeightsBytes/MiB)
	}
	if b32kTQ.KVCacheBytes != 640*MiB {
		t.Fatalf("8B TQ2.5 32k KV = %d MiB, want 640 MiB", b32kTQ.KVCacheBytes/MiB)
	}
	if b32kTQ.HeadroomBytes != 1212*MiB {
		t.Fatalf("8B TQ2.5 32k headroom = %d MiB, want 1212 MiB", b32kTQ.HeadroomBytes/MiB)
	}
	if b32kFP16.Fits || b32kFP16.HeadroomBytes >= 0 {
		t.Fatalf("expected 8B Q4_K + FP16 KV at 32k to OOM on 8 GiB, got %+v", b32kFP16)
	}
	if b32kFP16.KVCacheBytes != 4096*MiB {
		t.Fatalf("8B FP16 32k KV = %d MiB, want 4096 MiB", b32kFP16.KVCacheBytes/MiB)
	}

	// Deterministic equality across repeated calls.
	if again := EstimateConsumerInference(ModelShape8B(), QuantQ4KTQ25KV(32768), 8); again != b32kTQ {
		t.Fatalf("non-deterministic budget: first=%+v second=%+v", b32kTQ, again)
	}

	// 14B Q4_K + TQ2.5 fits 128k inside 16 GiB; 32B Q4_K + TQ2.5 fits 128k inside 24 GiB.
	if b14 := EstimateConsumerInference(ModelShape14B(), QuantQ4KTQ25KV(131072), 16); !b14.Fits {
		t.Fatalf("expected 14B Q4_K + TQ2.5 128k to fit 16 GiB, got %+v", b14)
	}
	if b32 := EstimateConsumerInference(ModelShape32B(), QuantQ4KTQ25KV(131072), 24); !b32.Fits {
		t.Fatalf("expected 32B Q4_K + TQ2.5 128k to fit 24 GiB, got %+v", b32)
	}
	if b32FP16 := EstimateConsumerInference(ModelShape32B(), QuantQ4KFP16KV(32768), 24); b32FP16.Fits {
		t.Fatalf("expected 32B Q4_K + FP16 KV 32k to exceed 24 GiB, got %+v", b32FP16)
	}

	// Q8 residency across 8, 16, and 24 GiB with 2 GiB reserve.
	if EstimateConsumerInference(ModelShape7B(), QuantQ8IdealFP16KV(0), 8).Fits {
		t.Fatal("7B Q8 must exceed 8 GiB budget with 2 GiB reserve")
	}
	if !EstimateConsumerInference(ModelShape14B(), QuantQ8IdealFP16KV(0), 16).Fits {
		t.Fatal("14B Q8 ideal weights must fit 16 GiB budget with 2 GiB reserve")
	}
	if EstimateConsumerInference(ModelShape32B(), QuantQ8IdealFP16KV(0), 24).Fits {
		t.Fatal("32B Q8 must exceed 24 GiB budget with 2 GiB reserve")
	}

	// Model max-context clamping and invalid input handling.
	capped := ModelShape8B()
	capped.MaxModelContext = 65536
	if b := EstimateConsumerInference(capped, QuantQ4KTQ25KV(32768), 8); b.MaxContextTokens != 65536 {
		t.Fatalf("expected max context clamp to 65536, got %d", b.MaxContextTokens)
	}
	if bad := EstimateConsumerInference(ModelShape8B(), QuantQ4KTQ25KV(32768), 0); bad.Fits || bad.MaxContextTokens != 0 {
		t.Fatalf("expected invalid 0 GiB budget to fail closed, got %+v", bad)
	}
	if fp16 := EstimateConsumerInference(ModelShape7B(), QuantFP16(0), 8); fp16.Fits {
		t.Fatalf("expected 7B FP16 to exceed 8 GiB, got %+v", fp16)
	}
}
