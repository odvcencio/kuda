package scene3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/odvcencio/kuda/std/gfx3d"
)

type meshRangeV2 struct {
	vertexOffset, vertexCount            uint32
	activeCount                          uint32 // draw prefix in indices for indexed meshes, vertices otherwise
	indexOffset, indexCount, indexFormat uint32
	materialGroup                        uint32
	instanceRangeV2
	vertexDirtyStart, vertexDirtyEnd int // absolute byte interval, empty when end is zero
}

// SetActiveVertexCount draws the first count vertices of a non-indexed mesh.
// The default is the whole mesh. Count must be a multiple of three within
// that capacity. Zero suppresses the draw without changing visibility or
// instance rows. Changing the count never uploads vertices or restricts
// the range writable by UpdateVertices.
func (p *BrowserPlanV2) SetActiveVertexCount(id ObjectID, count int) error {
	if p == nil || id < 0 || int(id) >= len(p.ranges) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	r := &p.ranges[id]
	if r.indexCount != 0 {
		return fmt.Errorf("scene3d: cannot set active vertex count on indexed object %d", id)
	}
	if count < 0 || count > int(r.vertexCount) || count%3 != 0 {
		return fmt.Errorf("scene3d: object %d requires complete triangles within %d vertices, got %d", id, r.vertexCount, count)
	}
	r.activeCount = uint32(count)
	return nil
}

// SetActiveIndexCount draws the first count indices of an indexed mesh.
// The default is the full index list. Count must be a multiple of three
// within that list. Zero suppresses the draw without changing visibility,
// instance rows or the retained mesh. Count changes need no uploads.
func (p *BrowserPlanV2) SetActiveIndexCount(id ObjectID, count int) error {
	if p == nil || id < 0 || int(id) >= len(p.ranges) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	r := &p.ranges[id]
	if r.indexCount == 0 {
		return fmt.Errorf("scene3d: cannot set active index count on non-indexed object %d", id)
	}
	if count < 0 || count > int(r.indexCount) || count%3 != 0 {
		return fmt.Errorf("scene3d: object %d requires complete triangles within %d indices, got %d", id, r.indexCount, count)
	}
	r.activeCount = uint32(count)
	return nil
}

// UpdateVertices copies positions, normals and UVs into an existing mesh.
// first is a local vertex index. Mesh size, indices and instance rows stay
// fixed. Frame uploads one span per changed mesh, even when it is hidden.
func (p *BrowserPlanV2) UpdateVertices(id ObjectID, first int, src []Vertex) error {
	if p == nil || id < 0 || int(id) >= len(p.ranges) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	r := &p.ranges[id]
	if first < 0 || first > int(r.vertexCount) || len(src) > int(r.vertexCount)-first {
		return fmt.Errorf("scene3d: vertex write outside %d vertices on object %d", r.vertexCount, id)
	}
	// Validate the entire patch before writing any of it to the snapshot.
	for i, v := range src {
		for _, f := range [...]float32{v.Pos[0], v.Pos[1], v.Pos[2], v.Normal[0], v.Normal[1], v.Normal[2], v.UV[0], v.UV[1]} {
			if math.Float32bits(f)&0x7f800000 == 0x7f800000 {
				return fmt.Errorf("scene3d: object %d has a non-finite attribute at vertex %d", id, first+i)
			}
		}
	}
	var row [32]byte
	for i, v := range src {
		start := int(r.vertexOffset) + (first+i)*len(row)
		end := start + len(row)
		dst := p.vertices[start:end]
		if p.surfaceHandle == 0 {
			putVertex(dst, v) // setup always uploads the complete snapshot
			continue
		}
		putVertex(row[:], v)
		if bytes.Equal(dst, row[:]) {
			continue
		}
		copy(dst, row[:])
		if r.vertexDirtyEnd == 0 || start < r.vertexDirtyStart {
			r.vertexDirtyStart = start
		}
		r.vertexDirtyEnd = max(r.vertexDirtyEnd, end)
		p.verticesDirty = true
	}
	return nil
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
		r := meshRangeV2{
			vertexOffset: uint32(vertexSize), vertexCount: uint32(len(verts)), activeCount: uint32(len(verts)),
			indexOffset: uint32(indexSize), indexCount: uint32(len(idx)),
		}
		if indexed {
			r.activeCount = r.indexCount
		}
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
		// The snapshot never retains the scene's vertex slices.
		p.state.Objects[i] = Object{ID: obj.ID, NodeID: obj.NodeID, Material: obj.Material, Visible: obj.Visible}
	}
	if vertexSize == 0 {
		return fmt.Errorf("scene3d: no mesh vertices")
	}
	remaining := uint64(limits.MaxFrameBytes) - vertexSize - indexSize - uint64(len(s.Objects))*2*uniformStrideV2
	if err := p.snapshotInstances(s, capacity, remaining, uint64(limits.MaxRecords)-drawRecords); err != nil {
		return err
	}
	p.vertices = make([]byte, vertexSize)
	p.indices = make([]byte, indexSize)
	for i, obj := range s.Objects {
		if err := p.UpdateVertices(obj.ID, 0, obj.Mesh.Vertices); err != nil {
			return err
		}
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
