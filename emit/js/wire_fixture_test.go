package js_test

import (
	"encoding/binary"
	"hash/crc32"

	"github.com/odvcencio/kuda/emit/js"
)

// Self-contained GSXM & KGPU v2 wire fixture helpers for emit/js tests
// (decoupled from the retired Go std/web and std/gfx3d packages).
const (
	fxPatchSetText = uint8(0)
	fxPatchSetAttr = uint8(1)

	fxGpuUsageIndex     = uint32(16)
	fxGpuUsageCopyDst   = uint32(8)
	fxGpuFormatRGBA8    = uint32(1)
	fxGpuTextureCopyDst = uint32(2)
	fxGpuTextureBinding = uint32(4)
	fxGpuLoadClear      = uint32(0)
	fxGpuStoreStore     = uint32(0)
	fxGpuIndexUint16    = uint32(0)
	fxGpuFrameSurface   = uint32(1)
	fxGpuFrameCapture   = uint32(2)
)

type fxPatchOp struct {
	kind     uint8
	path     string
	attrName string
	text     string
}

func fxEncodePatchMailbox(islandID string, requestID uint32, ops []fxPatchOp) []byte {
	var body []byte
	putField := func(s string) {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(s)))
		body = append(body, s...)
	}
	putField(islandID)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(ops)))
	for _, op := range ops {
		body = append(body, op.kind)
		putField(op.path)
		putField("") // tag
		putField(op.text)
		putField(op.attrName)
		body = binary.LittleEndian.AppendUint32(body, 0) // children len
	}
	out := make([]byte, 24+len(body))
	binary.LittleEndian.PutUint32(out[0:], 0x4d585347) // "GSXM"
	binary.LittleEndian.PutUint32(out[4:], 0x00030001) // v1, ABI 5
	binary.LittleEndian.PutUint32(out[8:], requestID)
	binary.LittleEndian.PutUint32(out[12:], uint32(len(body)))
	binary.LittleEndian.PutUint32(out[16:], 0)
	binary.LittleEndian.PutUint32(out[20:], 1)
	copy(out[24:], body)
	return out
}

type fxBulkPatch struct {
	cmdPos  int
	wordIdx int
}

type fxGPUEncoder struct {
	commands    []byte
	bulk        []byte
	bulkPatches []fxBulkPatch
	records     uint32
	passes      uint32
	resources   uint32
}

func (e *fxGPUEncoder) Bulk(data []byte) uint32 {
	if len(data) == 0 {
		return 0
	}
	off := (len(e.bulk) + 15) &^ 15
	e.bulk = append(e.bulk, make([]byte, off-len(e.bulk))...)
	e.bulk = append(e.bulk, data...)
	return uint32(off) + 1
}

func (e *fxGPUEncoder) BulkWords(words ...uint32) uint32 {
	b := make([]byte, len(words)*4)
	for i, w := range words {
		binary.LittleEndian.PutUint32(b[i*4:], w)
	}
	return e.Bulk(b)
}

func fxBulkWordIndices(op uint32) []int {
	switch op {
	case js.GpuResShader, js.GpuOpWriteBuffer:
		return []int{2}
	case js.GpuOpWriteTexture:
		return []int{7}
	case js.GpuResBindGroup:
		return []int{4}
	case js.GpuOpBeginRenderPass:
		return []int{2, 3}
	case js.GpuOpSetBindGroup, js.GpuOpBarrier:
		return []int{3}
	default:
		return nil
	}
}

func (e *fxGPUEncoder) Record(op uint32, words ...uint32) {
	size := (8 + len(words)*4 + 7) &^ 7
	start := len(e.commands)
	e.commands = append(e.commands, make([]byte, size)...)
	b := e.commands[start:]
	binary.LittleEndian.PutUint16(b[0:], uint16(op))
	binary.LittleEndian.PutUint32(b[4:], uint32(size))
	for i, w := range words {
		binary.LittleEndian.PutUint32(b[8+4*i:], w)
	}
	for _, wi := range fxBulkWordIndices(op) {
		if wi < len(words) && words[wi] != 0 {
			e.bulkPatches = append(e.bulkPatches, fxBulkPatch{cmdPos: start, wordIdx: wi})
		}
	}
	e.records++
	if op == js.GpuOpBeginRenderPass || op == js.GpuOpBeginComputePass {
		e.passes++
	}
	if op >= js.GpuResBuffer && op <= js.GpuResSurfaceView && op != js.GpuResRelease {
		e.resources++
	}
}

func (e *fxGPUEncoder) Finalize(id uint64, epoch, flags uint32) []byte {
	bulk := (96 + len(e.commands) + 15) &^ 15
	size := (bulk + len(e.bulk) + 15) &^ 15
	b := make([]byte, size)
	copy(b, "KGPU")
	binary.LittleEndian.PutUint16(b[4:], 2)
	binary.LittleEndian.PutUint16(b[6:], 96)
	binary.LittleEndian.PutUint32(b[8:], uint32(size))
	binary.LittleEndian.PutUint32(b[12:], flags)
	binary.LittleEndian.PutUint64(b[16:], id)
	for i, w := range []uint32{epoch, e.records, 96, uint32(len(e.commands)), uint32(bulk), uint32(size - bulk), e.passes, e.resources} {
		binary.LittleEndian.PutUint32(b[24+i*4:], w)
	}
	copy(b[96:], e.commands)
	copy(b[bulk:], e.bulk)
	for _, bp := range e.bulkPatches {
		at := 96 + bp.cmdPos + 8 + 4*bp.wordIdx
		tok := binary.LittleEndian.Uint32(b[at:])
		binary.LittleEndian.PutUint32(b[at:], uint32(bulk)+tok-1)
	}
	binary.LittleEndian.PutUint32(b[56:], crc32.Checksum(b, crc32.MakeTable(crc32.Castagnoli)))
	return b
}
