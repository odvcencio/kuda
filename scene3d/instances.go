package scene3d

import (
	"encoding/binary"
	"fmt"
	"math"
)

const (
	// InstanceTransformStrideFloats is one column-major 4x4 matrix.
	InstanceTransformStrideFloats = 16
	// InstanceStrideFloats is one column-major 4x4 matrix followed by linear RGBA.
	InstanceStrideFloats = InstanceTransformStrideFloats + 4
)

type instanceStream struct {
	data   []float32
	stride int // zero denotes an ordinary mesh, even when an explicit stream would be empty
}

// SetInstances replaces the object's browser instance stream. Each record applies
// its transform in object space and multiplies the base color and opacity. Data is
// copied, so the caller may reuse its buffer. An empty stream issues no draw.
func (s *Scene) SetInstances(id ObjectID, data []float32) error {
	return s.setInstances(id, data, InstanceStrideFloats)
}

// SetInstanceTransforms copies a stream of column-major 4x4 transforms.
// Each copy uses the object's material without a per-instance tint.
func (s *Scene) SetInstanceTransforms(id ObjectID, data []float32) error {
	return s.setInstances(id, data, InstanceTransformStrideFloats)
}

// ResetInstances removes the browser instance stream and restores one ordinary mesh.
func (s *Scene) ResetInstances(id ObjectID) error {
	return s.setInstances(id, nil, 0)
}

func (s *Scene) setInstances(id ObjectID, data []float32, stride int) error {
	if s == nil || id < 0 || int(id) >= len(s.Objects) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	dst := &s.Objects[id].instances
	if stride == 0 {
		*dst = instanceStream{}
		return nil
	}
	if err := validateInstanceRows(data, stride); err != nil {
		return err
	}
	dst.data = append(dst.data[:0], data...)
	dst.stride = stride
	return nil
}

// UpdateInstances copies whole transform and color records starting at the
// zero-based instance index first. It cannot resize the stream or change its
// layout. A failed update changes no rows.
func (s *Scene) UpdateInstances(id ObjectID, first int, data []float32) error {
	return s.updateInstances(id, first, data, InstanceStrideFloats)
}

// UpdateInstanceTransforms copies whole matrices into a transform-only stream.
func (s *Scene) UpdateInstanceTransforms(id ObjectID, first int, data []float32) error {
	return s.updateInstances(id, first, data, InstanceTransformStrideFloats)
}

func (s *Scene) updateInstances(id ObjectID, first int, data []float32, stride int) error {
	if s == nil || id < 0 || int(id) >= len(s.Objects) {
		return fmt.Errorf("scene3d: invalid object id %d", id)
	}
	dst := s.Objects[id].instances
	if dst.stride != stride {
		return fmt.Errorf("scene3d: object %d has no instance stream with stride %d", id, stride)
	}
	count := len(dst.data) / stride
	if first < 0 || first > count || len(data)/stride > count-first {
		return fmt.Errorf("scene3d: update of %d instances at %d exceeds count %d", len(data)/stride, first, count)
	}
	if err := validateInstanceRows(data, stride); err != nil {
		return err
	}
	copy(dst.data[first*stride:], data)
	return nil
}

func validateInstanceRows(data []float32, stride int) error {
	if len(data)%stride != 0 {
		return fmt.Errorf("scene3d: instance stream length %d must be a multiple of %d floats", len(data), stride)
	}
	if uint64(len(data)) > math.MaxUint32/4 {
		return fmt.Errorf("scene3d: instance stream exceeds /gpu buffer size")
	}
	for i, v := range data {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("scene3d: non-finite instance value at float %d", i)
		}
	}
	return nil
}

// instanceCount includes the implicit identity draw for an ordinary mesh.
func (obj *Object) instanceCount() int {
	if !obj.Visible || len(obj.Mesh.Vertices) == 0 {
		return 0
	}
	if obj.instances.stride == 0 {
		return 1
	}
	return len(obj.instances.data) / obj.instances.stride
}

// appendTo widens transform-only rows in a mixed pass as it writes the final
// little-endian upload buffer. An ordinary mesh consumes one identity row.
func (stream instanceStream) appendTo(dst []byte, stride int) []byte {
	if stream.stride == 0 {
		stream = instanceStream{identityInstance[:stride], stride}
	}
	for data := stream.data; len(data) > 0; data = data[stream.stride:] {
		for _, v := range data[:stream.stride] {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
		}
		for i := stream.stride; i < stride; i++ {
			dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(1))
		}
	}
	return dst
}
