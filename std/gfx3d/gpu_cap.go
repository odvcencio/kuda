package gfx3d

import (
	"encoding/binary"
	"fmt"
)

// Plan 9 `/gpu` binary command stream opcodes — locked 1-to-1 with emit/js/cap_bridge.go.
const (
	GpuResBuffer      uint32 = 16 // 0x10
	GpuResShader      uint32 = 17 // 0x11
	GpuResPipeline    uint32 = 18 // 0x12
	GpuResBindGroup   uint32 = 19 // 0x13
	GpuResTextureView uint32 = 20 // 0x14

	GpuOpBeginRenderPass  uint32 = 32 // 0x20
	GpuOpSetPipeline      uint32 = 33 // 0x21
	GpuOpSetBindGroup     uint32 = 34 // 0x22
	GpuOpSetVertexBuffer  uint32 = 35 // 0x23
	GpuOpDraw             uint32 = 36 // 0x24
	GpuOpEndPass          uint32 = 37 // 0x25
	GpuOpBeginComputePass uint32 = 38 // 0x26
	GpuOpDispatch         uint32 = 39 // 0x27
	GpuOpSubmit           uint32 = 40 // 0x28

	GpuUsageVertex  uint32 = 0x0020
	GpuUsageUniform uint32 = 0x0040
	GpuUsageStorage uint32 = 0x0080
	GpuUsageCopyDst uint32 = 0x0008
)

// GPUCommandEncoder encodes 4-byte word-aligned binary `/gpu` command streams
// consumed directly by `emit/js`'s `p9_gpu.write` Fid slab (zero JSON, zero copy).
type GPUCommandEncoder struct {
	words []uint32
}

// Reset clears the command buffer while retaining backing capacity (zero-GC).
func (e *GPUCommandEncoder) Reset() {
	e.words = e.words[:0]
}

// BeginRenderPass appends GpuOpBeginRenderPass (loadOp: 0=clear, 1=load; rgba packed little-endian).
func (e *GPUCommandEncoder) BeginRenderPass(viewFid uint32, loadOp uint8, clearRGBA uint32) {
	e.words = append(e.words, GpuOpBeginRenderPass|(uint32(loadOp)<<8), viewFid, clearRGBA)
}

// SetPipeline appends GpuOpSetPipeline.
func (e *GPUCommandEncoder) SetPipeline(pipelineFid uint32) {
	e.words = append(e.words, GpuOpSetPipeline, pipelineFid)
}

// SetBindGroup appends GpuOpSetBindGroup.
func (e *GPUCommandEncoder) SetBindGroup(slot uint8, bindGroupFid uint32) {
	e.words = append(e.words, GpuOpSetBindGroup|(uint32(slot)<<8), bindGroupFid)
}

// SetVertexBuffer appends GpuOpSetVertexBuffer.
func (e *GPUCommandEncoder) SetVertexBuffer(slot uint8, bufFid, offset, size uint32) {
	e.words = append(e.words, GpuOpSetVertexBuffer|(uint32(slot)<<8), bufFid, offset, size)
}

// Draw appends GpuOpDraw.
func (e *GPUCommandEncoder) Draw(vertexCount, instanceCount, firstVertex, firstInstance uint32) {
	e.words = append(e.words, GpuOpDraw, vertexCount, instanceCount, firstVertex, firstInstance)
}

// BeginComputePass appends GpuOpBeginComputePass.
func (e *GPUCommandEncoder) BeginComputePass() {
	e.words = append(e.words, GpuOpBeginComputePass)
}

// Dispatch appends GpuOpDispatch.
func (e *GPUCommandEncoder) Dispatch(x, y, z uint32) {
	e.words = append(e.words, GpuOpDispatch, x, y, z)
}

// EndPass appends GpuOpEndPass.
func (e *GPUCommandEncoder) EndPass() {
	e.words = append(e.words, GpuOpEndPass)
}

// Submit appends GpuOpSubmit.
func (e *GPUCommandEncoder) Submit() {
	e.words = append(e.words, GpuOpSubmit)
}

// Words returns the encoded uint32 words.
func (e *GPUCommandEncoder) Words() []uint32 {
	return e.words
}

// Bytes encodes the command stream as little-endian bytes for `p9_gpu.write` / WASM linear memory.
func (e *GPUCommandEncoder) Bytes() []byte {
	out := make([]byte, len(e.words)*4)
	for i, w := range e.words {
		binary.LittleEndian.PutUint32(out[i*4:], w)
	}
	return out
}

// MockGPURecord captures every decoded binary command for hermetic GPU-free CI verification.
type MockGPURecord struct {
	Op   string
	Arg0 uint32
	Arg1 uint32
	Arg2 uint32
	Arg3 uint32
}

// MockGPU deterministically executes and records a `/gpu` binary command stream without hardware.
type MockGPU struct {
	Records        []MockGPURecord
	BuffersCreated int
	BytesWritten   uint64
	RenderPasses   int
	ComputePasses  int
	DrawCalls      int
	Dispatches     int
	Submissions    int
	InPass         bool
}

// CreateBuffer registers a mock buffer handle.
func (m *MockGPU) CreateBuffer(_ uint32, _ uint32) int {
	m.BuffersCreated++
	return m.BuffersCreated
}

// WriteBuffer records a zero-copy buffer upload.
func (m *MockGPU) WriteBuffer(data []byte) {
	m.BytesWritten += uint64(len(data))
}

// Execute decodes and validates a binary `/gpu` command stream produced by GPUCommandEncoder.
func (m *MockGPU) Execute(stream []byte) (int, error) {
	if len(stream)%4 != 0 {
		return 0, fmt.Errorf("mockgpu: stream byte length %d is not 4-byte aligned", len(stream))
	}
	nWords := len(stream) / 4
	rd := func(i int) uint32 {
		return binary.LittleEndian.Uint32(stream[i*4:])
	}
	count := 0
	for i := 0; i < nWords; {
		w0 := rd(i)
		op := w0 & 0xFF
		switch op {
		case GpuOpBeginRenderPass:
			if i+3 > nWords {
				return count, fmt.Errorf("mockgpu: truncated BeginRenderPass")
			}
			if m.InPass {
				return count, fmt.Errorf("mockgpu: nested BeginRenderPass")
			}
			m.InPass = true
			m.RenderPasses++
			m.Records = append(m.Records, MockGPURecord{Op: "begin_render_pass", Arg0: rd(i + 1), Arg1: (w0 >> 8) & 0xFF, Arg2: rd(i + 2)})
			i += 3
		case GpuOpSetPipeline:
			if i+2 > nWords || !m.InPass {
				return count, fmt.Errorf("mockgpu: invalid SetPipeline")
			}
			m.Records = append(m.Records, MockGPURecord{Op: "set_pipeline", Arg0: rd(i + 1)})
			i += 2
		case GpuOpSetBindGroup:
			if i+2 > nWords || !m.InPass {
				return count, fmt.Errorf("mockgpu: invalid SetBindGroup")
			}
			m.Records = append(m.Records, MockGPURecord{Op: "set_bind_group", Arg0: (w0 >> 8) & 0xFF, Arg1: rd(i + 1)})
			i += 2
		case GpuOpSetVertexBuffer:
			if i+4 > nWords || !m.InPass {
				return count, fmt.Errorf("mockgpu: invalid SetVertexBuffer")
			}
			m.Records = append(m.Records, MockGPURecord{Op: "set_vertex_buffer", Arg0: (w0 >> 8) & 0xFF, Arg1: rd(i + 1), Arg2: rd(i + 2), Arg3: rd(i + 3)})
			i += 4
		case GpuOpDraw:
			if i+5 > nWords || !m.InPass {
				return count, fmt.Errorf("mockgpu: invalid Draw")
			}
			m.DrawCalls++
			m.Records = append(m.Records, MockGPURecord{Op: "draw", Arg0: rd(i + 1), Arg1: rd(i + 2), Arg2: rd(i + 3), Arg3: rd(i + 4)})
			i += 5
		case GpuOpBeginComputePass:
			if m.InPass {
				return count, fmt.Errorf("mockgpu: nested BeginComputePass")
			}
			m.InPass = true
			m.ComputePasses++
			m.Records = append(m.Records, MockGPURecord{Op: "begin_compute_pass"})
			i++
		case GpuOpDispatch:
			if i+4 > nWords || !m.InPass {
				return count, fmt.Errorf("mockgpu: invalid Dispatch")
			}
			m.Dispatches++
			m.Records = append(m.Records, MockGPURecord{Op: "dispatch", Arg0: rd(i + 1), Arg1: rd(i + 2), Arg2: rd(i + 3)})
			i += 4
		case GpuOpEndPass:
			if !m.InPass {
				return count, fmt.Errorf("mockgpu: EndPass outside pass")
			}
			m.InPass = false
			m.Records = append(m.Records, MockGPURecord{Op: "end_pass"})
			i++
		case GpuOpSubmit:
			if m.InPass {
				return count, fmt.Errorf("mockgpu: Submit inside open pass")
			}
			m.Submissions++
			m.Records = append(m.Records, MockGPURecord{Op: "submit"})
			i++
		default:
			return count, fmt.Errorf("mockgpu: unknown opcode %d at word %d", op, i)
		}
		count++
	}
	return count, nil
}

const (
	GpuStreamV1        = 1
	GpuStreamV2        = 2
	GpuCtlNegotiateABI = 1
	GpuCtlSubmitFrame  = 2
	GpuCtlResetEpoch   = 3
)

func NegotiateGPUStreamVersion(requested uint16) (uint16, error) {
	switch requested {
	case GpuStreamV1, GpuStreamV2:
		return requested, nil
	}
	return 0, fmt.Errorf("unsupported GPU stream version %d", requested)
}
