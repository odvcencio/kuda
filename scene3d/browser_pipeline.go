package scene3d

// BrowserUniformStride keeps each draw's two uniform bindings aligned in
// instanced plans, including on WebGPU devices with 256-byte offset alignment.
const BrowserUniformStride = 256

var identityInstance = [InstanceStrideFloats]float32{
	1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1,
	1, 1, 1, 1,
}

// PipelineDescriptor returns /gpu pipeline words for vs_main and fs_main.
// The pointers refer to those two UTF-8 strings in the caller's linear memory.
// The target is bgra8unorm unless rgba8 selects rgba8unorm.
func (p *BrowserPlan) PipelineDescriptor(shader, vertexPtr, fragmentPtr uint32, rgba8 bool) []uint32 {
	packed := uint32(len("vs_main") | len("fs_main")<<8)
	if rgba8 {
		packed |= 1 << 16
	}
	// After the existing four words: alpha blend, then tightly packed
	// float buffers (step mode, attribute count, components per attribute).
	desc := []uint32{shader, vertexPtr, fragmentPtr, packed, 0, 0, 3, 3, 3, 2}
	if p.InstanceStrideBytes > 0 {
		desc[4] = 1
		columns := uint32(p.InstanceStrideBytes / 16)
		desc = append(desc, 1, columns)
		for range columns {
			desc = append(desc, 4)
		}
	}
	return desc
}

// BindGroupDescriptors returns /gpu bind group words for an instanced pass.
// Each draw binds its own 128-byte frame at group 0 and 64-byte material at
// group 1. Ordinary plans retain their original single group placeholder.
func (p *BrowserPlan) BindGroupDescriptors(pipeline, frame, material uint32) [][5]uint32 {
	if len(p.InstanceBytes) == 0 {
		return nil
	}
	groups := make([][5]uint32, 0, p.DrawCalls*2)
	for i := range p.DrawCalls {
		off := uint32(i) * BrowserUniformStride
		groups = append(groups, [5]uint32{pipeline, frame, off, 128, 0}, [5]uint32{pipeline, material, off, 64, 1})
	}
	return groups
}
