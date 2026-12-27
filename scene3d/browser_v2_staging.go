package scene3d

import (
	"fmt"
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

type textureStagingV2 struct {
	budget  uint32 // caller's snapshot pixel budget
	reserve uint32 // upper bound on scratch bytes for any single batch
	ends    []int  // exclusive texture index at each submission boundary
	done    int    // acknowledged batches in the plan's current epoch
	busy    bool
}

// Partition whole images, including their mip chains, before cloning any
// pixels. A failed submission can only touch textures it just created.
func (p *BrowserPlanV2) partitionTextures(limits gfx3d.DeviceLimits) error {
	const headerAndSubmit = 96 + 8
	maxBytes := uint64(limits.MaxFrameBytes &^ 15)
	maxRecords := uint64(limits.MaxRecords)
	var total uint64
	var ends []int
	var reserve uint32
	used, records := uint64(headerAndSubmit), uint64(1)
	for i, base := range p.textures {
		levels := p.mipmaps[i]
		writes := uint64(1 + len(levels))
		// KGPU v2: 40 bytes per create, 48 per upload, 16-byte bulk alignment.
		size := 40 + 48*writes + uploadSizeV2(base.Pixels)
		total += uint64(len(base.Pixels))
		for _, mip := range levels {
			total += uint64(len(mip.Pixels))
			size += uploadSizeV2(mip.Pixels)
		}
		if total > uint64(p.staging.budget) || total > math.MaxInt {
			return fmt.Errorf("scene3d: staged textures exceed %d-byte snapshot budget", p.staging.budget)
		}
		if headerAndSubmit+size > maxBytes || writes+2 > maxRecords {
			return fmt.Errorf("scene3d: texture %d with mipmaps exceeds one GPU v2 submission", i)
		}
		if used+size > maxBytes || records+1+writes > maxRecords {
			ends = append(ends, i)
			used, records = headerAndSubmit, 1
		}
		used += size
		reserve = max(reserve, uint32(used)) // already bounded by MaxFrameBytes
		records += 1 + writes
	}
	p.staging.ends = append(ends, len(p.textures))
	p.staging.reserve = reserve
	return nil
}

// PrepareTextures submits the staged textures for one epoch without acquiring
// or presenting a surface. Pass the same player's Replay method for every
// submission. No wait between packets is needed. The returned ID is the next
// unused frame ID, including on error. Retry with that ID and the same epoch
// to resume at the failed batch, or increase the epoch to start over.
//
// Plans without staged textures and already prepared epochs consume no IDs.
// Call Frame with the returned ID to submit the complete scene.
func (p *BrowserPlanV2) PrepareTextures(id uint64, epoch uint32, replay func([]byte) (gfx3d.FrameReceipt, error)) (uint64, error) {
	if p == nil || p.Manifest == nil {
		return id, fmt.Errorf("scene3d: uninitialized browser plan")
	}
	s := p.staging
	if s == nil {
		return id, nil
	}
	if s.busy || s.done != 0 && (epoch < p.epoch || id <= p.lastID) {
		return id, fmt.Errorf("scene3d: busy or stale texture preparation")
	}
	index, begin := 0, 0
	if epoch == p.epoch && s.done != 0 {
		index, begin = s.done, s.ends[s.done-1]
	}
	if index == len(s.ends) {
		return id, nil
	}
	if replay == nil || id > math.MaxUint64-uint64(len(s.ends)-index) {
		return id, fmt.Errorf("scene3d: texture preparation requires Replay and enough frame IDs for the scene")
	}
	s.busy = true
	defer func() { s.busy = false }()
	limits := gfx3d.DefaultDeviceLimits()
	var e gfx3d.GPUCommandEncoderV2
	if err := e.ReserveBulk(s.reserve); err != nil {
		return id, err
	}
	for ; index < len(s.ends); index++ {
		var flags uint32
		if index == 0 && s.done != 0 {
			flags = gfx3d.GpuFrameResourceReset
		}
		e.Reset()
		for i := begin; i < s.ends[index]; i++ {
			p.uploadTexture(&e, i)
		}
		e.Record(gfx3d.GpuOpSubmit)
		packet, err := e.Finalize(p.Manifest, id, epoch, flags)
		if err != nil {
			return id, err
		}
		want, err := gfx3d.DecodeAndValidateGPUFrameV2(packet, p.Manifest, limits)
		if err != nil {
			return id, err
		}
		receipt, err := replay(packet)
		if err != nil {
			return id, err
		}
		if receipt != want.FrameReceipt {
			return id, fmt.Errorf("scene3d: unexpected texture upload receipt")
		}
		// Commit only after Replay has accepted this packet, including the
		// epoch change. The first subsequent drawing frame still needs setup.
		p.surfaceHandle, p.lastID, p.epoch = 0, id, epoch
		s.done, begin = index+1, s.ends[index]
		id++
	}
	return id, nil
}
