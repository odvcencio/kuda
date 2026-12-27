package gfx3d

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
)

type fakeGPU struct {
	calls []string
	fail  string
	live  int
	pass  string
}

type fakeResource struct {
	d    *fakeGPU
	name string
	dead bool
}

func (o *fakeResource) Destroy() {
	if o.dead {
		panic("double destroy")
	}
	o.dead = true
	o.d.live--
	o.d.call("-" + o.name)
}

func (d *fakeGPU) call(s string) error {
	d.calls = append(d.calls, s)
	if d.fail == s {
		return errors.New("backend failure")
	}
	return nil
}

func (d *fakeGPU) new(s string) (ReplayResource, error) {
	if err := d.call(s); err != nil {
		return nil, err
	}
	d.live++
	return &fakeResource{d, s, false}, nil
}

func (d *fakeGPU) CreateBuffer(uint32, uint32) (ReplayResource, error) { return d.new("buffer") }

func (d *fakeGPU) CreateTexture(uint32, uint32, uint32, uint32, uint32, uint32, uint32) (ReplayResource, error) {
	return d.new("texture")
}

func (d *fakeGPU) CreateTextureView(ReplayResource, uint32, uint32, uint32, uint32, uint32, uint32) (ReplayResource, error) {
	return d.new("view")
}

func (d *fakeGPU) CreateSampler(uint32, uint32, uint32, uint32, uint32, uint32, uint32, uint32) (ReplayResource, error) {
	return d.new("sampler")
}

func (d *fakeGPU) AcquireSurfaceView() (ReplayResource, error) { return d.new("surface") }

func (d *fakeGPU) CreateShaderModule(b []byte) (ReplayResource, error) {
	if string(b) != "shader" {
		panic("wrong shader")
	}
	return d.new("shader")
}

func (d *fakeGPU) CreatePipeline(_ ReplayResource, p PipelineDescriptor) (ReplayResource, error) {
	return d.new(fmt.Sprint("pipeline", p.Kind))
}

func (d *fakeGPU) CreateBindGroup(_ ReplayResource, g uint32, b []ReplayBinding) (ReplayResource, error) {
	if g != 0 || len(b) != 3 || !b[0].Dynamic || b[0].Size != 64 || b[2].Kind != GpuBindingSampler {
		panic("wrong group")
	}
	return d.new("group")
}

func (d *fakeGPU) Queue() ReplayQueue { d.call("queue"); return d }

func (d *fakeGPU) WriteBuffer(_ ReplayResource, off uint32, b []byte) error {
	return d.call(fmt.Sprintf("write%d/%d", off, len(b)))
}

func (d *fakeGPU) WriteTextureLevelLayer(_ ReplayResource, m, l, w, h, p, r uint32, b []byte) error {
	if m != 0 || l != 0 || w != 4 || h != 4 || p != 16 || r != 4 || len(b) != 64 {
		panic("wrong upload")
	}
	return d.call("upload")
}

func (d *fakeGPU) Submit(ReplayCommandEncoder) error {
	if d.pass != "" {
		panic("open pass")
	}
	return d.call("submit")
}

func (d *fakeGPU) CreateCommandEncoder() (ReplayCommandEncoder, error) { return d, d.call("encoder") }

func (d *fakeGPU) BeginRenderPass(c []ReplayColor, z *ReplayDepth, s uint32) (ReplayRenderPass, error) {
	if d.pass != "" || len(c) != 1 || c[0].Resolve == nil || s != 4 || z == nil || z.Aspects != 3 || z.DepthClear != 1 {
		panic("wrong render pass")
	}
	d.pass = "render"
	return d, d.call("render")
}

func (d *fakeGPU) BeginComputePass() (ReplayComputePass, error) {
	if d.pass != "" {
		panic("nested pass")
	}
	d.pass = "compute"
	return d, d.call("compute")
}

func (d *fakeGPU) End() error {
	if d.pass == "" {
		panic("no pass")
	}
	d.pass = ""
	return d.call("end")
}

func (d *fakeGPU) Barrier(a, b uint32, e []ReplayEdge) error {
	if a != 1 || b != 2 || len(e) != 1 || e[0].Previous != 2 || e[0].Next != 1 {
		panic("wrong barrier")
	}
	return d.call("barrier")
}

func (d *fakeGPU) CopyTextureToBuffer(ReplayResource, uint32, uint32, ReplayResource, uint32, uint32, uint32, uint32, uint32) error {
	return d.call("copy")
}

func (d *fakeGPU) SetPipeline(r ReplayResource) error { return d.call("set" + r.(*fakeResource).name) }

func (d *fakeGPU) SetBindGroupDynamic(_ uint32, _ ReplayResource, a []uint32) error {
	return d.call(fmt.Sprint("bind", a))
}

func (d *fakeGPU) SetVertexBufferRange(uint32, ReplayResource, uint32, uint32) error {
	return d.call("vertex")
}

func (d *fakeGPU) SetIndexBufferRange(ReplayResource, uint32, uint32, uint32) error {
	return d.call("index")
}

func (d *fakeGPU) Draw(uint32, uint32, uint32, uint32) error { return d.call("draw") }

func (d *fakeGPU) DrawIndexed(_, _, _ uint32, base int32, _ uint32) error {
	return d.call(fmt.Sprint("indexed", base))
}

func (d *fakeGPU) DrawIndirect(ReplayResource, uint32) error { return d.call("indirect") }

func (d *fakeGPU) DrawIndexedIndirect(ReplayResource, uint32) error { return d.call("indexedIndirect") }

func (d *fakeGPU) SetViewport(_, _, w, h, lo, hi float32) error {
	if w != 4 || h != 4 || lo != 0 || hi != 1 {
		panic("wrong viewport")
	}
	return d.call("viewport")
}

func (d *fakeGPU) SetScissorRect(uint32, uint32, uint32, uint32) error { return d.call("scissor") }

func (d *fakeGPU) SetStencilReference(r uint32) error { return d.call(fmt.Sprint("stencil", r)) }

func (d *fakeGPU) Dispatch(uint32, uint32, uint32) error { return d.call("dispatch") }

func (d *fakeGPU) DispatchIndirect(ReplayResource, uint32) error { return d.call("dispatchIndirect") }

func testGPU(t *testing.T, m *GraphManifest) (*fakeGPU, *WGPUPlayer) {
	t.Helper()
	d := new(fakeGPU)
	return d, NewWGPUPlayer(d, d, m, DefaultDeviceLimits(), ReplayCapabilities{4, 4, GpuFormatRGBA8, false})
}

func gpuCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testGraph(t *testing.T) (*CompiledGraph, *GraphManifest) {
	t.Helper()
	g := NewFrameGraph("sample")
	gpuCheck(t, g.AddBuffer(BufferDesc{Name: "data", SizeBytes: 1024}))
	gpuCheck(t, g.AddPass(PassDesc{Name: "consumer", Kind: PassCompute, Reads: []string{"data"}}))
	gpuCheck(t, g.AddPass(PassDesc{Name: "producer", Kind: PassRender, Writes: []string{"data"}}))
	cg, err := g.Compile(false)
	gpuCheck(t, err)
	m, err := cg.BuildManifest(ManifestOptions{
		Shaders: []ApprovedShaderArtifact{{7, sha256.Sum256([]byte("shader"))}},
		Pipelines: []PipelineDescriptor{
			{ID: 11, Kind: 1, ComputeEntry: "cs", SampleCount: 1},
			{ID: 10, VertexEntry: "vs", FragmentEntry: "fs", VertexStrides: []uint32{4}, ColorFormats: []uint32{GpuFormatRGBA8}, DepthFormat: GpuFormatDepth24PlusStencil8, SampleCount: 4, MinBindingSizes: []BindingSize{{0, 0, 64}}},
		},
	})
	gpuCheck(t, err)
	return cg, m
}

const gpuBase = 1 << 16

func goldenPrefix(e *GPUCommandEncoderV2, h uint32) []GraphPassOps {
	e.Record(GpuResBuffer, h+1, 1024, GpuUsageCopyDst|GpuUsageStorage|GpuUsageUniform|GpuUsageVertex|GpuUsageIndex|GpuUsageIndirect)
	e.Record(GpuResTexture, h+2, 4, 4, 1, 1, 7, 1, 1)
	e.Record(GpuResTextureView, h+3, h+2, 1, 1, 0, 1, 0, 1)
	e.Record(GpuResTexture, h+4, 4, 4, 1, 1, 16, 1, 4)
	e.Record(GpuResTextureView, h+5, h+4, 1, 1, 0, 1, 0, 1)
	e.Record(GpuResTexture, h+6, 4, 4, 1, GpuFormatDepth24PlusStencil8, 16, 1, 4)
	e.Record(GpuResTextureView, h+7, h+6, 1, GpuFormatDepth24PlusStencil8, 0, 1, 0, 1)
	e.Record(GpuResSurfaceView, h+8)
	e.Record(GpuResSampler, h+9, 1, 1, 1, 0, 0, 0, 0, 1)
	e.Record(GpuResShader, h+10, 7, e.Bulk([]byte("shader")), 6)
	e.Record(GpuResPipeline, h+11, 0, h+10, 10)
	e.Record(GpuResPipeline, h+12, 1, h+10, 11)
	entries := e.BulkWords(0, 1, h+1, 0, 64, 1, 1, 4, h+3, 0, 0, 0, 2, 5, h+9, 0, 0, 0)
	e.Record(GpuResBindGroup, h+13, h+11, 0, 3, entries)
	e.Record(GpuOpWriteBuffer, h+1, 0, e.BulkWords(42), 4)
	e.Record(GpuOpWriteTexture, h+2, 0, 0, 4, 4, 16, 4, e.Bulk(make([]byte, 64)), 64)
	one, four := math.Float32bits(1), math.Float32bits(4)
	return []GraphPassOps{
		{Samples: 4, Colors: [][8]uint32{{h + 5, h + 8, 0, 0, 0, 0, 0, one}}, Depth: &[8]uint32{h + 7, 3, 0, 0, one, 0, 0, 0}, Encode: func(e *GPUCommandEncoderV2) error {
			e.Record(GpuOpSetPipeline, h+11)
			e.Record(GpuOpSetBindGroup, 0, h+13, 1, e.BulkWords(256))
			e.Record(GpuOpSetViewport, 0, 0, four, four, 0, one)
			e.Record(GpuOpSetScissor, 0, 0, 4, 4)
			e.Record(GpuOpSetStencilReference, 5)
			e.Record(GpuOpSetVertexBuffer, 0, h+1, 0, 64)
			e.Record(GpuOpSetIndexBuffer, h+1, 0, 0, 16)
			e.Record(GpuOpDraw, 3, 1, 0, 0)
			e.Record(GpuOpDrawIndexed, 3, 1, 0, ^uint32(1), 0)
			e.Record(GpuOpDrawIndirect, h+1, 16)
			return e.Record(GpuOpDrawIndexedIndirect, h+1, 32)
		}},
		{Buffers: map[string]uint32{"data": h + 1}, Encode: func(e *GPUCommandEncoderV2) error {
			e.Record(GpuOpSetPipeline, h+12)
			e.Record(GpuOpDispatch, 1, 2, 3)
			return e.Record(GpuOpDispatchIndirect, h+1, 64)
		}},
	}
}

func goldenGPU(t *testing.T, m *GraphManifest) []byte {
	e := new(GPUCommandEncoderV2)
	ops := goldenPrefix(e, gpuBase)
	e.Record(GpuOpBeginRenderPass, 1, 1, e.BulkWords(ops[0].Colors[0][:]...), e.BulkWords(ops[0].Depth[:]...), 4)
	gpuCheck(t, ops[0].Encode(e))
	e.Record(GpuOpEndPass)
	e.Record(GpuOpBarrier, 1, 2, 1, e.BulkWords(gpuBase+1, 2, 1, 0))
	e.Record(GpuOpBeginComputePass, 2)
	gpuCheck(t, ops[1].Encode(e))
	e.Record(GpuOpEndPass)
	e.Record(GpuOpCopyTextureToBuffer, gpuBase+2, 0, 0, gpuBase+1, 0, 256, 4, 4, 4)
	for _, i := range []uint32{13, 12, 11, 10, 9, 7, 6, 5, 4, 3, 2, 1} {
		e.Record(GpuResRelease, gpuBase+i)
	}
	e.Record(GpuOpSubmit)
	b, err := e.Finalize(m, 1, 1, 3)
	gpuCheck(t, err)
	return b
}

func TestGPUV2Golden(t *testing.T) {
	_, m := testGraph(t)
	b := goldenGPU(t, m)
	f, err := DecodeAndValidateGPUFrameV2(b, m, DefaultDeviceLimits())
	gpuCheck(t, err)
	d, p := testGPU(t, m)
	r, err := p.Replay(b)
	gpuCheck(t, err)
	if r != f.FrameReceipt || r.FrameID != 1 || r.Epoch != 1 || r.Passes != 2 || r.Draws != 4 || r.Dispatches != 2 || r.UploadedBytes != 68 || r.GraphDigest != m.Digest || d.live != 0 {
		t.Fatalf("receipt %+v live %d", r, d.live)
	}
	const want = "buffer texture view texture view texture view surface sampler shader pipeline0 pipeline1 group queue write0/4 queue upload encoder render setpipeline0 bind[256] viewport scissor stencil5 vertex index draw indexed-2 indirect indexedIndirect end barrier compute setpipeline1 dispatch dispatchIndirect end copy queue submit -group -pipeline1 -pipeline0 -shader -sampler -view -texture -view -texture -view -texture -buffer -surface"
	if got := strings.Join(d.calls, " "); got != want {
		t.Fatal(got)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != "a980e55699f80174d2450a37649c88e5d93a4c7bc6ac446ed2ae7dfa5214aac2" {
		t.Fatalf("wire digest %s", got)
	}
	if got := fmt.Sprintf("%x", r.CommandDigest); got != "cfa937de764f4b1e5bbcffda20d579aa5085f5d478eca5b626bb38dfe2e2f280" {
		t.Fatalf("command digest %s", got)
	}
}

func TestGPUV2Graph(t *testing.T) {
	cg, m := testGraph(t)
	e := new(GPUCommandEncoderV2)
	d, p := testGPU(t, m)
	var first []byte
	var digest [32]byte
	for i := uint32(0); i < 2; i++ {
		e.Reset()
		if i == 1 {
			e.Bulk(make([]byte, 32))
		}
		ops := goldenPrefix(e, gpuBase+i*100)
		b, err := cg.EncodeFrameV2(e, m, uint64(i+1), 1, 1, ops)
		gpuCheck(t, err)
		r, err := p.Replay(b)
		gpuCheck(t, err)
		if i == 0 {
			first = b
			digest = r.CommandDigest
		} else if digest != r.CommandDigest || leGPU.Uint64(first[16:]) != 1 || bytes.Equal(first, b) {
			t.Fatal("unstable digest or reused frame storage")
		}
	}
	p.Close()
	if d.live != 0 {
		t.Fatal("resources leaked")
	}
	cg.Passes[1].Writes = []string{"data"}
	if _, err := cg.BuildManifest(ManifestOptions{}); err == nil {
		t.Fatal("accepted ambiguous writer")
	}
}

func resealGPU(b []byte) { leGPU.PutUint32(b[56:], frameCRC(b)) }

func rejectGPU(t *testing.T, name string, d *fakeGPU, p *WGPUPlayer, b []byte) {
	t.Helper()
	before := len(d.calls)
	_, err := p.Replay(b)
	var re *ReplayError
	if !errors.As(err, &re) || len(d.calls) != before {
		t.Fatalf("%s: error %v, calls %v", name, err, d.calls[before:])
	}
}

func TestGPUV2Invalid(t *testing.T) {
	_, m := testGraph(t)
	b := goldenGPU(t, m)
	f, err := DecodeAndValidateGPUFrameV2(b, m, DeviceLimits{})
	gpuCheck(t, err)
	at := map[uint32]int{}
	for _, r := range f.Records {
		if at[r.Opcode] == 0 {
			at[r.Opcode] = int(r.Offset)
		}
	}
	bulk := int(leGPU.Uint32(b[40:]))
	data := func(op uint32, i int) int { return int(leGPU.Uint32(b[at[op]+8+4*i:])) }
	entries := data(GpuResBindGroup, 4)
	d, p := testGPU(t, m)
	cases := []struct {
		name string
		off  int
		word uint32
	}{
		{"magic", 0, 0}, {"version", 4, 96<<16 | 1}, {"header", 4, 80<<16 | 2}, {"frame size", 8, math.MaxUint32},
		{"reserved", 60, 1}, {"flags", 12, 8}, {"reset", 12, 7}, {"manifest", 64, 0},
		{"offset", 32, 0}, {"overflow", 36, math.MaxUint32}, {"bulk", 40, 0}, {"bulk size", 44, math.MaxUint32},
		{"record count", 28, 65537}, {"pass count", 48, 4097}, {"resources", 52, 65536},
		{"prefix flags", 96, GpuResBuffer | 1<<16}, {"unknown opcode", 96, 0xffff}, {"padding", 116, 1},
		{"bulk padding", data(GpuResShader, 2) + 12, 1}, {"shader padding", data(GpuResShader, 2) + 8, 1},
		{"truncated record", at[GpuOpSubmit] + 4, 16}, {"oversize record", 100, math.MaxUint32},
		{"missing submit", at[GpuOpSubmit], GpuOpEndPass}, {"early submit", at[GpuOpEndPass], GpuOpSubmit},
		{"nested pass", at[GpuOpSetPipeline], GpuOpBeginComputePass},
		{"draw in compute", at[GpuOpDispatch], GpuOpDraw}, {"dispatch in render", at[GpuOpDraw], GpuOpDispatch},
		{"slot zero", 104, gpuBase}, {"generation zero", 104, 1}, {"duplicate", at[GpuResTexture] + 8, gpuBase + 1},
		{"same slot", at[GpuResTexture] + 8, 2*gpuBase + 1}, {"parent live", at[GpuResRelease] + 8, gpuBase + 1},
		{"shader live", at[GpuResRelease] + 8, gpuBase + 10}, {"texture live", at[GpuResRelease] + 8, gpuBase + 2},
		{"pipeline live", at[GpuResRelease] + 8, gpuBase + 11}, {"wrong binding order", entries + 24, 0},
		{"view offset", entries + 36, 4}, {"sampler offset", entries + 60, 4}, {"bad binding", entries + 4, 6},
		{"binding size", entries + 16, 32}, {"binding overflow", entries + 12, 0xffffff00},
		{"unaligned bulk", at[GpuResShader] + 16, uint32(bulk + 1)}, {"shader hash", data(GpuResShader, 2), 0},
		{"count overflow", at[GpuResBindGroup] + 20, math.MaxUint32}, {"unknown descriptor", at[GpuResPipeline] + 20, 99},
		{"write offset", at[GpuOpWriteBuffer] + 12, 1}, {"write length", at[GpuOpWriteBuffer] + 20, 3},
		{"vertex offset", at[GpuOpSetVertexBuffer] + 16, 1}, {"index offset", at[GpuOpSetIndexBuffer] + 16, 1},
		{"index format", at[GpuOpSetIndexBuffer] + 12, 2}, {"dynamic offset", data(GpuOpSetBindGroup, 3), 1},
		{"dynamic bounds", data(GpuOpSetBindGroup, 3), 1024}, {"index range", at[GpuOpDrawIndexed] + 16, math.MaxUint32},
		{"vertex range", at[GpuOpDraw] + 8, 17}, {"indirect range", at[GpuOpDrawIndexedIndirect] + 12, 1008},
		{"readback pitch", at[GpuOpCopyTextureToBuffer] + 28, 32}, {"texture pitch", at[GpuOpWriteTexture] + 28, 4},
		{"readback bounds", at[GpuOpCopyTextureToBuffer] + 24, 512}, {"upload mip", at[GpuOpWriteTexture] + 12, 1},
		{"nan", at[GpuOpSetViewport] + 8, 0x7fc00000}, {"infinity", at[GpuOpSetViewport] + 16, 0x7f800000},
		{"inverted", at[GpuOpSetViewport] + 24, math.Float32bits(2)}, {"scissor", at[GpuOpSetScissor] + 8, math.MaxUint32},
		{"always", at[GpuResSampler] + 36, CompareAlways}, {"address", at[GpuResSampler] + 24, 3},
		{"dispatch", at[GpuOpDispatch] + 16, 65536}, {"edge reserved", data(GpuOpBarrier, 3) + 12, 1},
		{"edge access", data(GpuOpBarrier, 3) + 4, 1024}, {"samples", at[GpuOpBeginRenderPass] + 24, 2},
		{"load", data(GpuOpBeginRenderPass, 2) + 8, 2}, {"aspect", data(GpuOpBeginRenderPass, 3) + 4, 16},
		{"texture format", at[GpuResTexture] + 24, 10}, {"view dimension", at[GpuResTextureView] + 16, 5},
		{"undersized graph buffer", 108, 900}, {"command padding", at[GpuOpDrawIndexed] + 28, 1},
		{"unsupported compare", at[GpuResSampler] + 36, 9}, {"barrier target", at[GpuOpBarrier] + 12, 3},
		{"buffer usage", 112, 512}, {"release after release", at[GpuResRelease] + 24, gpuBase + 13},
	}
	for _, tc := range cases {
		bad := bytes.Clone(b)
		if leGPU.Uint32(bad[tc.off:]) == tc.word {
			t.Fatal("ineffective mutation", tc.name)
		}
		leGPU.PutUint32(bad[tc.off:], tc.word)
		if tc.name == "nested pass" {
			leGPU.PutUint32(bad[at[GpuOpBeginComputePass]:], GpuOpSetPipeline)
		}
		resealGPU(bad)
		rejectGPU(t, tc.name, d, p, bad)
	}
	bad := bytes.Clone(b)
	bad[56] ^= 1
	rejectGPU(t, "crc", d, p, bad)
	rejectGPU(t, "short", d, p, b[:95])
	p.limits.MaxFrameBytes = uint32(len(b) - 1)
	rejectGPU(t, "frame limit", d, p, b)
	p.limits = DefaultDeviceLimits()

	for _, ops := range [][]uint32{{GpuOpEndPass, GpuOpSubmit}, {GpuOpSubmit, GpuOpSubmit}, {GpuOpBeginComputePass, GpuOpSubmit}, {GpuOpBeginComputePass, GpuOpBeginComputePass, GpuOpEndPass, GpuOpSubmit}} {
		e := new(GPUCommandEncoderV2)
		cg := new(CompiledGraph)
		for i, op := range ops {
			if op == GpuOpBeginComputePass {
				cg.Passes = append(cg.Passes, CompiledPass{Kind: PassCompute})
				e.Record(op, uint32(i+1))
			} else {
				e.Record(op)
			}
		}
		schedule, err := cg.BuildManifest(ManifestOptions{})
		gpuCheck(t, err)
		d, p = testGPU(t, schedule)
		b, err := e.Finalize(schedule, 1, 1, 0)
		gpuCheck(t, err)
		rejectGPU(t, "pass pairing", d, p, b)
	}
	t.Logf("%d malformed frames rejected before replay", len(cases)+7)
}

func TestGPUV2Session(t *testing.T) {
	for _, version := range []uint16{0, 1, 2, 3, 65535} {
		got, err := NegotiateGPUStreamVersion(version)
		if (version == 1 || version == 2) != (err == nil && got == version) {
			t.Fatal(version)
		}
	}
	m, err := (&CompiledGraph{}).BuildManifest(ManifestOptions{})
	gpuCheck(t, err)
	d, p := testGPU(t, m)
	frame := func(id uint64, epoch, flags, h uint32, release bool) []byte {
		e := new(GPUCommandEncoderV2)
		e.Record(GpuResBuffer, h, 16, GpuUsageCopyDst)
		if release {
			e.Record(GpuResRelease, h)
		}
		e.Record(GpuOpSubmit)
		b, err := e.Finalize(m, id, epoch, flags)
		gpuCheck(t, err)
		return b
	}
	play := func(b []byte) { t.Helper(); _, err := p.Replay(b); gpuCheck(t, err) }
	play(frame(1, 1, 0, gpuBase+1, true))
	rejectGPU(t, "stale", d, p, frame(2, 1, 0, gpuBase+1, false))
	rejectGPU(t, "same ID", d, p, frame(1, 1, 0, gpuBase+2, false))
	rejectGPU(t, "reset", d, p, frame(2, 1, 4, gpuBase+2, false))
	play(frame(2, 1, 0, 0xffff0001, true))
	rejectGPU(t, "wrap", d, p, frame(3, 1, 0, gpuBase+1, false))
	play(frame(3, 2, 4, gpuBase+1, false))
	e := new(GPUCommandEncoderV2)
	e.Record(GpuOpWriteBuffer, gpuBase+1, 0, e.BulkWords(7), 4)
	e.Record(GpuOpSubmit)
	b, err := e.Finalize(m, 4, 2, 0)
	gpuCheck(t, err)
	play(b)
	p.HandleDeviceLost()
	if d.live != 0 {
		t.Fatal("lost device retained resources")
	}
	rejectGPU(t, "lost", d, p, frame(5, 3, 4, gpuBase+1, false))
	gpuCheck(t, p.Reset(3))
	play(frame(5, 3, 4, gpuBase+1, false))
	gpuCheck(t, p.Reset(4))
	if d.live != 0 {
		t.Fatal("reset retained resources")
	}
	play(frame(6, 4, 0, gpuBase+1, false))
	e.Reset()
	e.Record(GpuResBuffer, gpuBase+2, 64, GpuUsageCopyDst)
	e.Record(GpuResRelease, gpuBase+1)
	e.Record(GpuOpSubmit)
	b, err = e.Finalize(m, 7, 4, 0)
	gpuCheck(t, err)
	d.fail = "submit"
	if _, err = p.Replay(b); err == nil || d.live != 1 {
		t.Fatal("failed submission changed ownership")
	}
	d.fail = ""
	play(b)
	p.Close()
	p.Close()
	if d.live != 0 {
		t.Fatal("close retained resources")
	}
	rejectGPU(t, "closed", d, p, frame(7, 5, 4, gpuBase+1, false))
}

type destroyCallback func()

func (f destroyCallback) Destroy() { f() }

func TestGPUV2CloseDuringRetirement(t *testing.T) {
	m, err := (&CompiledGraph{}).BuildManifest(ManifestOptions{})
	gpuCheck(t, err)
	for _, action := range []string{"release", "new-epoch"} {
		t.Run(action, func(t *testing.T) {
			d, p := testGPU(t, m)
			var e GPUCommandEncoderV2
			play := func(id uint64, epoch, flags uint32) {
				e.Record(GpuOpSubmit)
				frame, err := e.Finalize(m, id, epoch, flags)
				gpuCheck(t, err)
				_, err = p.Replay(frame)
				gpuCheck(t, err)
				e.Reset()
			}
			e.Record(GpuResBuffer, gpuBase+1, 16, GpuUsageCopyDst)
			play(1, 1, 0)
			old := p.table.live[gpuBase+1]
			buffer := old.object
			calls := 0
			old.object = destroyCallback(func() {
				calls++
				if calls == 1 {
					buffer.Destroy()
					p.Close()
				}
			})
			e.Record(GpuResBuffer, gpuBase+2, 16, GpuUsageCopyDst)
			if action == "release" {
				e.Record(GpuResRelease, gpuBase+1)
				play(2, 1, 0)
			} else {
				play(2, 2, GpuFrameResourceReset)
			}
			if calls != 1 || !p.closed || d.live != 0 || len(p.table.live) != 0 {
				t.Fatalf("destroys=%d closed=%t live resources=%d retained handles=%d", calls, p.closed, d.live, len(p.table.live))
			}
		})
	}
}

func TestGPUV2Rollback(t *testing.T) {
	_, m := testGraph(t)
	b := goldenGPU(t, m)
	for _, failure := range []string{"texture", "group", "encoder", "indexed-2", "submit"} {
		d, p := testGPU(t, m)
		d.fail = failure
		_, err := p.Replay(b)
		var re *ReplayError
		if !errors.As(err, &re) || re.FrameID != 1 || re.RecordOffset < 96 || re.Opcode == 0 || re.Reason != "backend failure" || d.live != 0 {
			t.Fatalf("%s: %v live %d", failure, err, d.live)
		}
		d.fail = ""
		d.pass = ""
		_, err = p.Replay(b)
		gpuCheck(t, err)
	}
}
