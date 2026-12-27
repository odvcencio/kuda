package gfx3d

import (
	"bytes"
	"math"
	"testing"
)

func TestWebGPUDepthBiasManifest(t *testing.T) {
	p := meshPipeline()
	plain, err := meshManifest(p)
	gpuCheck(t, err)
	p.WebGPU.DepthBias.Clamp = math.Float32frombits(1 << 31)
	zero, err := meshManifest(p)
	gpuCheck(t, err)
	if !bytes.Equal(plain.CanonicalBytes(), zero.CanonicalBytes()) {
		t.Fatal("zero bias changed the legacy manifest")
	}
	bias := WebGPUDepthBias{Constant: -3, SlopeScale: -1.25, Clamp: -.125}
	p.WebGPU.DepthBias = bias
	m, err := meshManifest(p)
	gpuCheck(t, err)
	raw := m.CanonicalBytes()
	i := bytes.Index(raw, []byte("KWGP"))
	if i < 0 || leGPU.Uint32(raw[i+4:]) != 3 {
		t.Fatal("missing KWGP 3 extension")
	}
	last := raw[len(raw)-12:]
	if int32(leGPU.Uint32(last)) != bias.Constant || leGPU.Uint32(last[4:]) != math.Float32bits(bias.SlopeScale) ||
		leGPU.Uint32(last[8:]) != math.Float32bits(bias.Clamp) {
		t.Fatalf("wrong bias words %x", last)
	}
	for _, other := range []WebGPUDepthBias{
		{Constant: 3, SlopeScale: -1.25, Clamp: -.125},
		{Constant: -3, SlopeScale: 1.25, Clamp: -.125},
		{Constant: -3, SlopeScale: -1.25, Clamp: .125},
	} {
		p.WebGPU.DepthBias = other
		next, err := meshManifest(p)
		gpuCheck(t, err)
		if next.Digest == m.Digest || m.pipelines[p.ID].WebGPU.DepthBias != bias {
			t.Fatalf("bias was not independently sealed: %+v", other)
		}
	}
	// A v3 descriptor must still seal the v2 binding options.
	p.WebGPU.BindGroups[0] = append(p.WebGPU.BindGroups[0], WebGPUBinding{
		Binding: 1, Kind: GpuBindingSampler, Visibility: WebGPUFragment, SamplerType: "comparison",
	})
	a, err := meshManifest(p)
	gpuCheck(t, err)
	p.WebGPU.BindGroups[0][1].SamplerType = "filtering"
	b, err := meshManifest(p)
	gpuCheck(t, err)
	if a.Digest == b.Digest {
		t.Fatal("depth bias hid sampler options")
	}
}

func TestWebGPUDepthBiasValidation(t *testing.T) {
	for _, v := range []float32{float32(math.NaN()), float32(math.Inf(-1)), float32(math.Inf(1))} {
		for _, b := range []WebGPUDepthBias{{SlopeScale: v}, {Clamp: v}} {
			p := meshPipeline()
			p.WebGPU.DepthBias = b
			if _, err := meshManifest(p); err == nil {
				t.Fatalf("accepted non-finite depth bias %+v", b)
			}
		}
	}
	noDepth := meshPipeline()
	noDepth.DepthFormat, noDepth.WebGPU.DepthWrite, noDepth.WebGPU.DepthCompare = 0, false, CompareDisabled
	for _, p := range []PipelineDescriptor{noDepth, boundPipeline()} {
		p.WebGPU.DepthBias.Constant = 1
		if _, err := meshManifest(p); err == nil {
			t.Fatal("accepted bias without a render depth target")
		}
	}
	for _, write := range []bool{false, true} {
		p := meshPipeline()
		p.WebGPU.DepthBias.Constant, p.WebGPU.DepthWrite = -1, write
		m, err := meshManifest(p)
		gpuCheck(t, err)
		frame := meshFrame(t, m, 1, true, true, 2, 1)
		f, err := DecodeAndValidateGPUFrameV2(frame, m, DeviceLimits{})
		gpuCheck(t, err)
		for _, r := range f.Records {
			if r.Opcode == GpuOpBeginRenderPass {
				leGPU.PutUint32(frame[r.Words[3]+4:], 5) // depth present, read only
			}
		}
		resealGPU(frame)
		_, err = DecodeAndValidateGPUFrameV2(frame, m, DeviceLimits{})
		if (err != nil) != write {
			t.Fatalf("read-only depth, writes=%v: %v", write, err)
		}
	}
}
