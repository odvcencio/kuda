package scene3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/odvcencio/kuda/std/gfx3d"
)

// SkinVertex holds up to four local palette indices and their weights.
// Weights must be finite and nonnegative. The plan normalizes nonzero
// weights and ignores the indices of zero-weight lanes. An all-zero
// vertex keeps its mesh-space position and normal.
type SkinVertex struct {
	Joints  [4]uint16
	Weights [4]float32
}

// BrowserSkinV2 attaches one influence row per mesh vertex and a fixed-size
// palette to one object. Each column-major affine matrix transforms bind
// positions to posed mesh space, including the inverse bind transform.
// All instances of the object share this pose.
type BrowserSkinV2 struct {
	Influences []SkinVertex
	Palette    []gfx3d.Mat4f
}

const (
	influenceStrideV2 = 24 // four u16 joint indices followed by four f32 weights
	jointStrideV2     = 64 // column-major affine mat4x4<f32>
)

type skinRangeV2 struct {
	start, end int // byte interval in the shared palette, end == 0 for static objects
	dirty      bool
}

type skinStateV2 struct {
	first        uint32 // consecutive storage handles for influences and matrices
	ranges       []skinRangeV2
	storageBytes uint64 // aligned setup budget, checked before allocating either buffer
	influences   []byte
	palette      []byte
	sent         []byte // last encoded pose, to coalesce edits before Frame
}

func (p *BrowserPlanV2) snapshotSkins(src map[ObjectID]BrowserSkinV2) error {
	if len(src) == 0 {
		return nil
	}
	for id := range src {
		if id < 0 || int(id) >= len(p.ranges) {
			return fmt.Errorf("scene3d: skin supplied for unknown object %d", id)
		}
	}
	s := &skinStateV2{first: p.nextSlot(), ranges: make([]skinRangeV2, len(p.ranges))}
	p.skins = s
	// The palette base stays separate from local joint indices so that each
	// object can address a full u16 joint range even in a large shared buffer.
	var vertices, joints uint64
	for i, mesh := range p.ranges {
		skin, ok := src[ObjectID(i)]
		if !ok {
			continue
		}
		if mesh.vertexCount == 0 || len(skin.Influences) != int(mesh.vertexCount) {
			return fmt.Errorf("scene3d: object %d requires one skin row per vertex of a nonempty mesh", i)
		}
		if len(skin.Palette) == 0 || len(skin.Palette) > 1<<16 {
			return fmt.Errorf("scene3d: object %d requires 1 to 65536 joints", i)
		}
		next := joints + uint64(len(skin.Palette))
		if next*jointStrideV2 > uint64(gfx3d.DefaultDeviceLimits().MaxFrameBytes) {
			return fmt.Errorf("scene3d: joint palettes exceed GPU v2 frame size")
		}
		s.ranges[i] = skinRangeV2{start: int(joints * jointStrideV2), end: int(next * jointStrideV2)}
		// Only the first 128 bytes are replaced by camera/transform changes.
		frame := p.uniforms[i*uniformStrideV2:]
		binary.LittleEndian.PutUint32(frame[128:], uint32(vertices))
		binary.LittleEndian.PutUint32(frame[132:], uint32(joints))
		binary.LittleEndian.PutUint32(frame[136:], mesh.vertexCount)
		vertices += uint64(mesh.vertexCount)
		joints = next
	}
	s.storageBytes = (vertices*influenceStrideV2+15)&^15 + joints*jointStrideV2
	if err := p.checkSetupLimits("skin setup"); err != nil {
		return err
	}
	s.influences = make([]byte, vertices*influenceStrideV2)
	s.palette = make([]byte, joints*jointStrideV2)
	s.sent = make([]byte, len(s.palette))
	dst := s.influences
	for i, r := range s.ranges {
		if r.end == 0 {
			continue
		}
		id := ObjectID(i)
		skin := src[id]
		if err := p.SetSkinPalette(id, skin.Palette); err != nil {
			return err
		}
		for j, v := range skin.Influences {
			if err := putSkinInfluence(dst, v, len(skin.Palette)); err != nil {
				return fmt.Errorf("scene3d: object %d skin vertex %d: %w", i, j, err)
			}
			dst = dst[influenceStrideV2:]
		}
	}
	return nil
}

func putSkinInfluence(dst []byte, v SkinVertex, joints int) error {
	var total float64
	for i, w := range v.Weights {
		if w < 0 || math.Float32bits(w)&0x7f800000 == 0x7f800000 {
			return fmt.Errorf("invalid weight in lane %d", i)
		}
		if w != 0 && int(v.Joints[i]) >= joints {
			return fmt.Errorf("joint %d outside palette of %d", v.Joints[i], joints)
		}
		total += float64(w)
	}
	for i, w := range v.Weights {
		if w == 0 {
			continue // leave an in-range zero index even for unused lanes
		}
		binary.LittleEndian.PutUint16(dst[i*2:], v.Joints[i])
		binary.LittleEndian.PutUint32(dst[8+i*4:], math.Float32bits(float32(float64(w)/total)))
	}
	return nil
}

// SetSkinPalette copies a full pose for a skinned object without changing
// topology or bind vertices. Its joint count must match the original palette.
// Frame uploads at most one contiguous span of changed matrices per object.
func (p *BrowserPlanV2) SetSkinPalette(id ObjectID, palette []gfx3d.Mat4f) error {
	if p == nil || p.skins == nil || id < 0 || int(id) >= len(p.ranges) || p.skins.ranges[id].end == 0 {
		return fmt.Errorf("scene3d: object %d has no skin", id)
	}
	r := &p.skins.ranges[id]
	if n := (r.end - r.start) / jointStrideV2; len(palette) != n {
		return fmt.Errorf("scene3d: object %d requires %d joint matrices, got %d", id, n, len(palette))
	}
	// Reject the whole edit before changing any matrix or pending write.
	for i, m := range palette {
		if m[3] != 0 || m[7] != 0 || m[11] != 0 || m[15] != 1 {
			return fmt.Errorf("scene3d: object %d joint %d is not affine", id, i)
		}
		for _, v := range m {
			if math.Float32bits(v)&0x7f800000 == 0x7f800000 {
				return fmt.Errorf("scene3d: object %d joint %d is not finite", id, i)
			}
		}
	}
	dst := p.skins.palette[r.start:r.end]
	for _, m := range palette {
		for j, f := range m {
			binary.LittleEndian.PutUint32(dst[j*4:], math.Float32bits(f))
		}
		dst = dst[jointStrideV2:]
	}
	r.dirty = true
	return nil
}

func (s *skinStateV2) createResources(e *gfx3d.GPUCommandEncoderV2) {
	for i, data := range [2][]byte{s.influences, s.palette} {
		h := s.first + uint32(i)
		e.Record(gfx3d.GpuResBuffer, h, uint32(len(data)), gfx3d.GpuUsageStorage|gfx3d.GpuUsageCopyDst)
		uploadV2(e, h, data)
	}
}

func (p *BrowserPlanV2) createFrameGroup(e *gfx3d.GPUCommandEncoderV2, group, pipeline uint32) {
	s := p.skins
	if s == nil {
		entry := e.BulkWords(0, gfx3d.GpuBindingUniform, uniformsV2, 0, p.frameSize, 1)
		e.Record(gfx3d.GpuResBindGroup, group, pipeline, 0, 1, entry)
		return
	}
	entries := e.BulkWords(
		0, gfx3d.GpuBindingUniform, uniformsV2, 0, p.frameSize, 1,
		1, gfx3d.GpuBindingReadStorage, s.first, 0, uint32(len(s.influences)), 0,
		2, gfx3d.GpuBindingReadStorage, s.first+1, 0, uint32(len(s.palette)), 0)
	e.Record(gfx3d.GpuResBindGroup, group, pipeline, 0, 3, entries)
}

func (s *skinStateV2) uploadChanges(e *gfx3d.GPUCommandEncoderV2) {
	for _, r := range s.ranges {
		if !r.dirty {
			continue
		}
		start, end := r.start, r.end
		for start < end && bytes.Equal(s.palette[start:start+jointStrideV2], s.sent[start:start+jointStrideV2]) {
			start += jointStrideV2
		}
		if start == end {
			continue
		}
		for bytes.Equal(s.palette[end-jointStrideV2:end], s.sent[end-jointStrideV2:end]) {
			end -= jointStrideV2
		}
		e.Record(gfx3d.GpuOpWriteBuffer, s.first+1, uint32(start), e.Bulk(s.palette[start:end]), uint32(end-start))
	}
}

// Commit only once Frame succeeds. A failed encode keeps all pose edits.
func (s *skinStateV2) commit() {
	for i, r := range s.ranges {
		if r.dirty {
			copy(s.sent[r.start:r.end], s.palette[r.start:r.end])
			s.ranges[i].dirty = false
		}
	}
}
