package gfx3d

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

type FrameReceipt struct {
	FrameID                    uint64
	Epoch                      uint32
	GraphDigest, CommandDigest [32]byte
	Passes, Draws, Dispatches  uint32
	UploadedBytes              uint64
}

type ReplayError struct {
	FrameID              uint64
	RecordOffset, Opcode uint32
	Reason               string
}

func (e *ReplayError) Error() string {
	return fmt.Sprintf("GPU frame %d at %d opcode %#x: %s", e.FrameID, e.RecordOffset, e.Opcode, e.Reason)
}

type ReplayCapabilities struct {
	SurfaceWidth, SurfaceHeight, SurfaceFormat uint32
	DistinctCompareAlways                      bool
}

type ReplayResource interface{ Destroy() }

type ReplayBinding struct {
	Binding, Kind uint32
	Resource      ReplayResource
	Offset, Size  uint32
	Dynamic       bool
}

type ReplayColor struct {
	View, Resolve ReplayResource
	Load, Store   uint32
	Clear         [4]float32
}

type ReplayDepth struct {
	View                                    ReplayResource
	Aspects, DepthLoad, DepthStore          uint32
	DepthClear                              float32
	StencilLoad, StencilStore, StencilClear uint32
}

type ReplayEdge struct {
	Resource       ReplayResource
	Previous, Next uint32
}

type ReplayDevice interface {
	CreateBuffer(size, usage uint32) (ReplayResource, error)
	CreateShaderModule(code []byte) (ReplayResource, error)
	CreatePipeline(shader ReplayResource, descriptor PipelineDescriptor) (ReplayResource, error)
	CreateBindGroup(pipeline ReplayResource, group uint32, entries []ReplayBinding) (ReplayResource, error)
	CreateTexture(width, height, layers, format, usage, mips, samples uint32) (ReplayResource, error)
	CreateTextureView(texture ReplayResource, dimension, format, mip, mips, layer, layers uint32) (ReplayResource, error)
	CreateSampler(mag, min, mip, u, v, w, compare, anisotropy uint32) (ReplayResource, error)
	CreateCommandEncoder() (ReplayCommandEncoder, error)
	Queue() ReplayQueue
}

type ReplayQueue interface {
	WriteBuffer(buffer ReplayResource, offset uint32, data []byte) error
	WriteTextureLevelLayer(texture ReplayResource, mip, layer, width, height, rowBytes, rows uint32, data []byte) error
	Submit(ReplayCommandEncoder) error
}

type ReplaySurface interface {
	AcquireSurfaceView() (ReplayResource, error)
}

type ReplayCommandEncoder interface {
	BeginRenderPass([]ReplayColor, *ReplayDepth, uint32) (ReplayRenderPass, error)
	BeginComputePass() (ReplayComputePass, error)
	Barrier(src, dst uint32, edges []ReplayEdge) error
	CopyTextureToBuffer(texture ReplayResource, mip, layer uint32, buffer ReplayResource, offset, rowBytes, rows, width, height uint32) error
}

type replayPass interface {
	SetPipeline(ReplayResource) error
	SetBindGroupDynamic(group uint32, bg ReplayResource, offsets []uint32) error
	End() error
}

type ReplayRenderPass interface {
	replayPass
	SetVertexBufferRange(slot uint32, buffer ReplayResource, offset, size uint32) error
	SetIndexBufferRange(buffer ReplayResource, format, offset, size uint32) error
	Draw(vertices, instances, firstVertex, firstInstance uint32) error
	DrawIndexed(indices, instances, firstIndex uint32, baseVertex int32, firstInstance uint32) error
	DrawIndirect(buffer ReplayResource, offset uint32) error
	DrawIndexedIndirect(buffer ReplayResource, offset uint32) error
	SetViewport(x, y, width, height, minDepth, maxDepth float32) error
	SetScissorRect(x, y, width, height uint32) error
	SetStencilReference(reference uint32) error
}

type ReplayComputePass interface {
	replayPass
	Dispatch(x, y, z uint32) error
	DispatchIndirect(buffer ReplayResource, offset uint32) error
}

// WGPUPlayer owns resources created through Replay. The host owns the device and surface.
type WGPUPlayer struct {
	device                                      ReplayDevice
	surface                                     ReplaySurface
	manifest                                    *GraphManifest
	limits                                      DeviceLimits
	caps                                        ReplayCapabilities
	table                                       handleTable
	epoch                                       uint32
	last                                        uint64
	started, hasEpoch, lost, closed, transition bool
}

func NewWGPUPlayer(device ReplayDevice, surface ReplaySurface, m *GraphManifest, l DeviceLimits, caps ReplayCapabilities) *WGPUPlayer {
	if l == (DeviceLimits{}) {
		l = DefaultDeviceLimits()
	}
	return &WGPUPlayer{device: device, surface: surface, manifest: m, limits: l, caps: caps}
}

func (t handleTable) destroy() {
	// Children precede their parents. Handles break ties for deterministic cleanup.
	handles := make([]uint32, 0, len(t.live))
	for h := range t.live {
		handles = append(handles, h)
	}
	sort.Slice(handles, func(i, j int) bool { return handles[i] < handles[j] })
	for _, op := range []uint32{GpuResBindGroup, GpuResTextureView, GpuResPipeline, GpuResShader, GpuResSampler, GpuResBuffer, GpuResTexture, GpuResSurfaceView} {
		for _, h := range handles {
			if r := t.live[h]; r.op == op {
				r.object.Destroy()
			}
		}
	}
}

// Destroy can call back into the player. Publish the new session state and
// detach the handles before calling the backend so each resource has one owner.
func (p *WGPUPlayer) retireResources() {
	old := p.table
	p.table = handleTable{}
	old.destroy()
}

func (p *WGPUPlayer) Reset(epoch uint32) error {
	if p.closed || p.hasEpoch && epoch <= p.epoch {
		return fmt.Errorf("invalid reset epoch")
	}
	p.transition = p.hasEpoch
	p.hasEpoch = true
	p.epoch = epoch
	p.lost = false
	p.retireResources()
	if p.closed || p.lost {
		return fmt.Errorf("player unavailable during reset")
	}
	return nil
}

func (p *WGPUPlayer) HandleDeviceLost() {
	p.lost = true
	p.retireResources()
}

func (p *WGPUPlayer) Close() {
	p.closed = true
	p.retireResources()
}

// RGBA8Asset is a tightly packed, row-major rgba8unorm atlas. ID must
// match the nonzero asset ID in the mesh snapshot.
type RGBA8Asset struct {
	ID, Width, Height uint32
	RGBA              []byte
}

// ReplayWithTextureAsset borrows pixels for one mesh snapshot. Resubmit
// them with each replacement snapshot. Use Replay for ordinary deltas.
func (p *WGPUPlayer) ReplayWithTextureAsset(frame []byte, asset RGBA8Asset) (FrameReceipt, error) {
	return p.replay(frame, &asset)
}

func (p *WGPUPlayer) Replay(frame []byte) (FrameReceipt, error) {
	return p.replay(frame, nil)
}

func (p *WGPUPlayer) replay(frame []byte, asset *RGBA8Asset) (FrameReceipt, error) {
	var id uint64
	if len(frame) >= 24 {
		id = leGPU.Uint64(frame[16:])
	}
	fail := func(reason string) (FrameReceipt, error) { return FrameReceipt{}, &ReplayError{id, 0, 0, reason} }
	if p.closed || p.lost || p.device == nil || p.limits.MinUniformBufferOffsetAlignment == 0 {
		return fail("player unavailable")
	}
	f, err := decodeRecords(frame, p.manifest, p.limits, asset)
	if err != nil {
		var re *ReplayError
		if errors.As(err, &re) {
			return FrameReceipt{}, re
		}
		return fail(err.Error())
	}
	if p.started && id <= p.last {
		return fail("frame ID did not increase")
	}
	change := p.hasEpoch && f.Epoch > p.epoch
	if asset != nil && p.started && !change && !p.transition {
		return fail("texture asset requires a new epoch")
	}
	reset := f.Flags&GpuFrameResourceReset != 0
	if p.hasEpoch && f.Epoch < p.epoch || change && !reset || reset && !change && !p.transition {
		return fail("invalid epoch transition")
	}
	if f.Flags&GpuFrameSurface != 0 && p.surface == nil {
		return fail("no surface")
	}
	base := p.table
	if change {
		base = handleTable{}
	}
	v := gpuValidation{handleTable: base.shadow(), m: p.manifest, f: f, limits: p.limits, caps: p.caps}
	if err = v.validate(); err != nil {
		if re, ok := err.(*ReplayError); ok {
			return FrameReceipt{}, re
		}
		return fail(err.Error())
	}
	run := replayRun{player: p, base: base, created: v.created}
	for _, r := range f.Records {
		if err = run.execute(r); err != nil {
			for i := len(run.owned) - 1; i >= 0; i-- {
				run.owned[i].Destroy()
			}
			return FrameReceipt{}, &ReplayError{id, r.Offset, r.Opcode, err.Error()}
		}
	}
	// Submission succeeded. A Close during retirement must see the surviving
	// resources and must never reacquire a handle being destroyed.
	old := p.table
	surface := v.live[v.surface]
	if surface != nil {
		delete(v.live, v.surface)
	}
	p.table = v.handleTable
	p.epoch = f.Epoch
	p.last = id
	p.hasEpoch = true
	p.started = true
	p.transition = false
	if change {
		old.destroy()
	}
	for _, r := range f.Records {
		if r.Opcode == GpuResRelease {
			run.get(r.Words[0]).Destroy()
		}
	}
	if surface != nil {
		surface.object.Destroy()
	}
	return f.FrameReceipt, nil
}

type replayRun struct {
	player  *WGPUPlayer
	base    handleTable
	created map[uint32]*gpuResource
	owned   []ReplayResource
	encoder ReplayCommandEncoder
	pass    replayPass
	render  ReplayRenderPass
	compute ReplayComputePass
}

func (x *replayRun) get(h uint32) ReplayResource {
	if h == 0 {
		return nil
	}
	if r := x.created[h]; r != nil {
		return r.object
	}
	return x.base.live[h].object
}

func (x *replayRun) create(r GPURecordV2) (ReplayResource, error) {
	d, w := x.player.device, r.Words
	switch r.Opcode {
	case GpuResBuffer:
		return d.CreateBuffer(w[1], w[2])
	case GpuResShader:
		return d.CreateShaderModule(r.Data)
	case GpuResPipeline:
		return d.CreatePipeline(x.get(w[2]), x.player.manifest.pipelines[w[3]].clone())
	case GpuResBindGroup:
		var entries []ReplayBinding
		for b := gpuReadWords(r.Data); len(b) > 0; b = b[6:] {
			entries = append(entries, ReplayBinding{b[0], b[1], x.get(b[2]), b[3], b[4], b[5] != 0})
		}
		return d.CreateBindGroup(x.get(w[1]), w[2], entries)
	case GpuResTexture:
		return d.CreateTexture(w[1], w[2], w[3], w[4], w[5], w[6], w[7])
	case GpuResTextureView:
		return d.CreateTextureView(x.get(w[1]), w[2], w[3], w[4], w[5], w[6], w[7])
	case GpuResSampler:
		return d.CreateSampler(w[1], w[2], w[3], w[4], w[5], w[6], w[7], w[8])
	case GpuResSurfaceView:
		return x.player.surface.AcquireSurfaceView()
	}
	return nil, fmt.Errorf("unknown resource")
}

func (x *replayRun) beginRender(r GPURecordV2) error {
	var colors []ReplayColor
	for b := gpuReadWords(r.Data); len(b) > 0; b = b[8:] {
		a := ReplayColor{View: x.get(b[0]), Resolve: x.get(b[1]), Load: b[2], Store: b[3]}
		for i := range a.Clear {
			a.Clear[i] = math.Float32frombits(b[4+i])
		}
		colors = append(colors, a)
	}
	var depth *ReplayDepth
	if b := gpuReadWords(r.Depth); len(b) > 0 {
		depth = &ReplayDepth{x.get(b[0]), b[1], b[2], b[3], math.Float32frombits(b[4]), b[5], b[6], b[7]}
	}
	pass, err := x.encoder.BeginRenderPass(colors, depth, r.Words[4])
	if pass == nil && err == nil {
		return fmt.Errorf("nil render pass")
	}
	x.render, x.pass = pass, pass
	return err
}

func (x *replayRun) execute(r GPURecordV2) error {
	d, w, op := x.player.device, r.Words, r.Opcode
	var queue ReplayQueue
	if op == GpuOpWriteBuffer || op == GpuOpWriteTexture || op == GpuOpWriteTextureAsset || op == GpuOpSubmit {
		queue = d.Queue()
		if queue == nil {
			return fmt.Errorf("nil device queue")
		}
	}
	switch op {
	case GpuResRelease:
		return nil // Retire only after a successful submission.
	case GpuOpWriteBuffer:
		return queue.WriteBuffer(x.get(w[0]), w[1], r.Data)
	case GpuOpWriteTexture:
		return queue.WriteTextureLevelLayer(x.get(w[0]), w[1], w[2], w[3], w[4], w[5], w[6], r.Data)
	case GpuOpWriteTextureAsset:
		return queue.WriteTextureLevelLayer(x.get(w[0]), 0, 0, w[2], w[3], 4*w[2], w[3], r.Data)
	}
	if op < 0x20 {
		obj, err := x.create(r)
		if obj != nil {
			x.owned = append(x.owned, obj)
			x.created[w[0]].object = obj
		} else if err == nil {
			return fmt.Errorf("nil resource")
		}
		return err
	}
	if x.encoder == nil {
		enc, err := d.CreateCommandEncoder()
		if err != nil {
			return err
		}
		if enc == nil {
			return fmt.Errorf("nil command encoder")
		}
		x.encoder = enc
	}
	switch op {
	case GpuOpBeginRenderPass:
		return x.beginRender(r)
	case GpuOpBeginComputePass:
		pass, err := x.encoder.BeginComputePass()
		if pass == nil && err == nil {
			return fmt.Errorf("nil compute pass")
		}
		x.compute, x.pass = pass, pass
		return err
	case GpuOpEndPass:
		return x.pass.End()
	case GpuOpSetPipeline:
		return x.pass.SetPipeline(x.get(w[0]))
	case GpuOpSetBindGroup:
		return x.pass.SetBindGroupDynamic(w[0], x.get(w[1]), gpuReadWords(r.Data))
	case GpuOpSetVertexBuffer:
		return x.render.SetVertexBufferRange(w[0], x.get(w[1]), w[2], w[3])
	case GpuOpSetIndexBuffer:
		return x.render.SetIndexBufferRange(x.get(w[0]), w[1], w[2], w[3])
	case GpuOpDraw:
		return x.render.Draw(w[0], w[1], w[2], w[3])
	case GpuOpDrawIndexed:
		return x.render.DrawIndexed(w[0], w[1], w[2], int32(w[3]), w[4])
	case GpuOpDrawIndirect:
		return x.render.DrawIndirect(x.get(w[0]), w[1])
	case GpuOpDrawIndexedIndirect:
		return x.render.DrawIndexedIndirect(x.get(w[0]), w[1])
	case GpuOpSetViewport:
		f := math.Float32frombits
		return x.render.SetViewport(f(w[0]), f(w[1]), f(w[2]), f(w[3]), f(w[4]), f(w[5]))
	case GpuOpSetScissor:
		return x.render.SetScissorRect(w[0], w[1], w[2], w[3])
	case GpuOpSetStencilReference:
		return x.render.SetStencilReference(w[0])
	case GpuOpDispatch:
		return x.compute.Dispatch(w[0], w[1], w[2])
	case GpuOpDispatchIndirect:
		return x.compute.DispatchIndirect(x.get(w[0]), w[1])
	case GpuOpBarrier:
		var edges []ReplayEdge
		for b := gpuReadWords(r.Data); len(b) > 0; b = b[4:] {
			edges = append(edges, ReplayEdge{x.get(b[0]), b[1], b[2]})
		}
		return x.encoder.Barrier(w[0], w[1], edges)
	case GpuOpCopyTextureToBuffer:
		return x.encoder.CopyTextureToBuffer(x.get(w[0]), w[1], w[2], x.get(w[3]), w[4], w[5], w[6], w[7], w[8])
	case GpuOpSubmit:
		return queue.Submit(x.encoder)
	}
	return fmt.Errorf("unknown command")
}
