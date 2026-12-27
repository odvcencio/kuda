package scene3d

import (
	"bytes"
	"fmt"
)

// Every object keeps its own input layout and fixed slice of the shared
// instance buffer. Ordinary draws share one identity row at firstInstance 0.
type instanceRangeV2 struct {
	firstInstance, instanceCount int
	stride, capacity             int
	dirtyStart, dirtyEnd         int // absolute byte interval, empty when end is zero
}

func (p *BrowserPlanV2) snapshotInstances(s *Scene, capacity map[ObjectID]int, budget, records uint64) error {
	for id, n := range capacity {
		if id < 0 || int(id) >= len(s.Objects) || s.Objects[id].instances.stride == 0 || n < 0 {
			return fmt.Errorf("scene3d: invalid instance reservation for object %d", id)
		}
	}
	var rows, streams uint64
	ordinary := false
	for i := range s.Objects {
		src := s.Objects[i].instances
		r := &p.ranges[i]
		if src.stride == 0 {
			r.instanceCount = 1
			ordinary = true
			continue
		}
		r.stride = src.stride
		r.instanceCount = len(src.data) / src.stride
		r.capacity = r.instanceCount
		if n, ok := capacity[ObjectID(i)]; ok {
			if n < r.instanceCount || uint64(n) > budget/uint64(4*src.stride) {
				return fmt.Errorf("scene3d: invalid capacity %d for object %d", n, i)
			}
			r.capacity = n
		}
		if r.capacity > 0 {
			p.instanceStride = max(p.instanceStride, src.stride)
			rows += uint64(r.capacity)
			streams++
		}
	}
	if rows == 0 {
		return nil
	}
	if ordinary {
		rows++
	}
	// Setup adds buffer creation, upload and binding. A delta needs at
	// most eight common records plus one dirty upload per reserved stream.
	if rows > budget/uint64(4*p.instanceStride) || max(22, 8+streams) > records {
		return fmt.Errorf("scene3d: instance streams exceed GPU v2 frame limits")
	}
	p.instances = make([]byte, int(rows)*4*p.instanceStride)
	first := 0
	if ordinary {
		instanceStream{}.appendTo(p.instances[:0], p.instanceStride)
		first++
	}
	for i := range p.ranges {
		r := &p.ranges[i]
		if r.capacity != 0 {
			r.firstInstance = first
			s.Objects[i].instances.appendTo(p.instances[first*4*p.instanceStride:][:0], p.instanceStride)
			first += r.capacity
		}
	}
	return nil
}

// SetInstances replaces a declared matrix/RGBA stream up to its capacity.
// Passing an empty slice suppresses its draw until rows are supplied again.
func (p *BrowserPlanV2) SetInstances(id ObjectID, data []float32) error {
	return p.writeInstances(id, 0, data, InstanceStrideFloats, true)
}

// SetInstanceTransforms replaces a declared transform-only stream.
func (p *BrowserPlanV2) SetInstanceTransforms(id ObjectID, data []float32) error {
	return p.writeInstances(id, 0, data, InstanceTransformStrideFloats, true)
}

// UpdateInstances changes whole matrix/RGBA rows without changing the count.
func (p *BrowserPlanV2) UpdateInstances(id ObjectID, first int, data []float32) error {
	return p.writeInstances(id, first, data, InstanceStrideFloats, false)
}

// UpdateInstanceTransforms changes whole transform rows without resizing.
func (p *BrowserPlanV2) UpdateInstanceTransforms(id ObjectID, first int, data []float32) error {
	return p.writeInstances(id, first, data, InstanceTransformStrideFloats, false)
}

func (p *BrowserPlanV2) writeInstances(id ObjectID, first int, data []float32, stride int, replace bool) error {
	if p == nil || id < 0 || int(id) >= len(p.ranges) || p.ranges[id].stride != stride {
		return fmt.Errorf("scene3d: object %d has no instance stream with stride %d", id, stride)
	}
	r := &p.ranges[id]
	limit := r.instanceCount
	if replace {
		limit = r.capacity
	}
	count := len(data) / stride
	if first < 0 || first > limit || count > limit-first {
		return fmt.Errorf("scene3d: instance write outside %d rows on object %d", limit, id)
	}
	if err := validateInstanceRows(data, stride); err != nil {
		return err
	}
	if replace {
		r.instanceCount = count
	}
	// Pack directly into the snapshot. A count-only change needs no upload.
	// Combine pending edits to this object into one bulk write at Frame.
	var row [InstanceStrideFloats * 4]byte
	for i := range count {
		src := instanceStream{data[i*stride : (i+1)*stride], stride}
		packed := src.appendTo(row[:0], p.instanceStride)
		start := (r.firstInstance + first + i) * len(packed)
		end := start + len(packed)
		if !bytes.Equal(p.instances[start:end], packed) {
			copy(p.instances[start:end], packed)
			if r.dirtyEnd == 0 || start < r.dirtyStart {
				r.dirtyStart = start
			}
			r.dirtyEnd = max(r.dirtyEnd, end)
		}
	}
	return nil
}
