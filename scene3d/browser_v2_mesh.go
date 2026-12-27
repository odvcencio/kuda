package scene3d

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/odvcencio/kuda/std/gfx3d"
)

type meshRangeV2 struct {
	vertexOffset, vertexCount            uint32
	indexOffset, indexCount, indexFormat uint32
	materialGroup                        uint32
	instanceRangeV2
}

// snapshotMeshes packs local indices. Binding each draw's own vertex range
// keeps indices small even when the combined buffer contains over 65536 vertices.
func (p *BrowserPlanV2) snapshotMeshes(s *Scene, indices map[ObjectID][]int, capacity map[ObjectID]int) error {
	for id := range indices {
		if id < 0 || int(id) >= len(s.Objects) {
			return fmt.Errorf("scene3d: indices supplied for unknown object %d", id)
		}
	}
	for i, node := range s.Graph.Nodes {
		if node.Parent < -1 || int(node.Parent) >= i {
			return fmt.Errorf("scene3d: invalid parent for node %d", i)
		}
	}
	limits := gfx3d.DefaultDeviceLimits()
	// A basic frame needs at most 19 setup/pass commands and four per
	// object, plus one index binding per indexed mesh. Include hidden draws
	// so that making them visible cannot exceed the record budget.
	drawRecords := 4*uint64(len(s.Objects)) + uint64(len(indices))
	if len(s.Objects) == 0 || drawRecords+19 > uint64(limits.MaxRecords) {
		return fmt.Errorf("scene3d: invalid object count %d for GPU v2", len(s.Objects))
	}
	p.state.Graph.Nodes = slices.Clone(s.Graph.Nodes)
	p.ranges = make([]meshRangeV2, len(s.Objects))
	p.state.Objects = make([]Object, len(s.Objects))
	var vertexSize, indexSize uint64
	for i, obj := range s.Objects {
		if obj.ID != ObjectID(i) || obj.NodeID < 0 || int(obj.NodeID) >= len(s.Graph.Nodes) {
			return fmt.Errorf("scene3d: invalid object or graph node at %d", i)
		}
		verts := obj.Mesh.Vertices
		idx, indexed := indices[obj.ID]
		if indexed && (len(idx) == 0 || len(idx)%3 != 0) || !indexed && len(verts)%3 != 0 {
			return fmt.Errorf("scene3d: object %d requires complete triangles", i)
		}
		if uint64(len(verts)) > uint64(limits.MaxFrameBytes)/32 || uint64(len(idx)) > uint64(limits.MaxFrameBytes)/2 {
			return fmt.Errorf("scene3d: object %d exceeds GPU v2 frame size", i)
		}
		r := meshRangeV2{vertexOffset: uint32(vertexSize), vertexCount: uint32(len(verts)), indexOffset: uint32(indexSize), indexCount: uint32(len(idx))}
		for _, n := range idx {
			if n < 0 || n >= len(verts) {
				return fmt.Errorf("scene3d: object %d index %d outside %d vertices", i, n, len(verts))
			}
			if n > math.MaxUint16 {
				r.indexFormat = gfx3d.GpuIndexUint32
			}
		}
		vertexSize += uint64(len(verts)) * 32
		indexSize += (uint64(r.indexBytes()) + 3) &^ 3
		if vertexSize+indexSize+uint64(len(s.Objects))*2*uniformStrideV2 > uint64(limits.MaxFrameBytes) {
			return fmt.Errorf("scene3d: geometry exceeds GPU v2 frame size")
		}
		r.materialGroup = materialGroupV2
		p.ranges[i] = r
		// Copy values only. Neither the original vertex slices nor later scene
		// changes are consulted when the plan renders its immutable geometry.
		p.state.Objects[i] = Object{ID: obj.ID, NodeID: obj.NodeID, Material: obj.Material, Visible: obj.Visible}
	}
	if vertexSize == 0 {
		return fmt.Errorf("scene3d: no mesh vertices")
	}
	remaining := uint64(limits.MaxFrameBytes) - vertexSize - indexSize - uint64(len(s.Objects))*2*uniformStrideV2
	if err := p.snapshotInstances(s, capacity, remaining, uint64(limits.MaxRecords)-drawRecords); err != nil {
		return err
	}
	p.vertices = make([]byte, 0, vertexSize)
	p.indices = make([]byte, indexSize)
	for i, obj := range s.Objects {
		data := verticesToBytes(obj.Mesh.Vertices)
		for j := 0; j < len(data); j += 4 {
			if binary.LittleEndian.Uint32(data[j:])&0x7f800000 == 0x7f800000 {
				return fmt.Errorf("scene3d: object %d has a non-finite vertex attribute", i)
			}
		}
		p.vertices = append(p.vertices, data...)
		r := p.ranges[i]
		dst := p.indices[r.indexOffset:]
		for _, idx := range indices[obj.ID] {
			if r.indexFormat == gfx3d.GpuIndexUint16 {
				binary.LittleEndian.PutUint16(dst, uint16(idx))
				dst = dst[2:]
			} else {
				binary.LittleEndian.PutUint32(dst, uint32(idx))
				dst = dst[4:]
			}
		}
	}
	return nil
}

func (r meshRangeV2) indexBytes() uint32 { return r.indexCount * (2 << r.indexFormat) }
