package gfx3d

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
)

const (
	GpuFrameSurface       = 1
	GpuFrameCapture       = 2
	GpuFrameResourceReset = 4
	GpuResTexture         = 0x15
	GpuResSampler         = 0x16
	GpuResRelease         = 0x17
	GpuResSurfaceView     = 0x18
)
const (
	GpuOpSetIndexBuffer = 0x29 + iota
	GpuOpDrawIndexed
	GpuOpDrawIndirect
	GpuOpDrawIndexedIndirect
	GpuOpSetViewport
	GpuOpSetScissor
	GpuOpDispatchIndirect
	GpuOpWriteBuffer
	GpuOpWriteTexture
	GpuOpBarrier
	GpuOpCopyTextureToBuffer
	GpuOpSetStencilReference
	GpuOpWriteTextureAsset // 0x35: texture handle, asset ID, width, height
)
const (
	GpuUsageMapRead      = 1
	GpuUsageMapWrite     = 2
	GpuUsageCopySrc      = 4
	GpuUsageIndex        = 16
	GpuUsageIndirect     = 256
	GpuTextureCopySrc    = 1
	GpuTextureCopyDst    = 2
	GpuTextureBinding    = 4
	GpuTextureStorage    = 8
	GpuTextureAttachment = 16
	GpuIndexUint16       = 0
	GpuIndexUint32       = 1
	GpuFilterNearest     = 0
	GpuFilterLinear      = 1
	GpuAddressClamp      = 0
	GpuAddressRepeat     = 1
	GpuAddressMirror     = 2

	GpuLoadClear    = 0
	GpuLoadLoad     = 1
	GpuStoreStore   = 0
	GpuStoreDiscard = 1
)
const (
	GpuFormatRGBA8 = 1 + iota
	GpuFormatBGRA8
	GpuFormatRGBA16Float
	GpuFormatR32Uint
	GpuFormatDepth24Plus
	GpuFormatDepth24PlusStencil8
	GpuFormatDepth32Float
	GpuFormatRGBA8SRGB
	GpuFormatBGRA8SRGB
)

func isDepthFormat(f uint32) bool {
	return f == GpuFormatDepth24Plus || f == GpuFormatDepth24PlusStencil8 || f == GpuFormatDepth32Float
}

func isColorFormat(f uint32) bool {
	return f >= 1 && f <= GpuFormatBGRA8SRGB && !isDepthFormat(f)
}

const (
	GpuView2D = 1 + iota
	GpuView2DArray
	GpuViewCube
	GpuViewCubeArray
)
const (
	GpuBindingUniform = 1 + iota
	GpuBindingReadStorage
	GpuBindingStorage
	GpuBindingView
	GpuBindingSampler
)
const (
	GpuAccessRead = 1 << iota
	GpuAccessWrite
	GpuAccessVertex
	GpuAccessIndex
	GpuAccessUniform
	GpuAccessIndirect
	GpuAccessSample
	GpuAccessAttachment
	GpuAccessCopySrc
	GpuAccessCopyDst
)

type DeviceLimits struct {
	MaxFrameBytes, MaxRecords, MaxPasses, MaxLiveResources       uint32
	MinUniformBufferOffsetAlignment, MaxUniformBufferBindingSize uint32
	MaxWorkgroupsX, MaxWorkgroupsY, MaxWorkgroupsZ               uint32
}

func DefaultDeviceLimits() DeviceLimits {
	return DeviceLimits{64 << 20, 65536, 4096, 65535, 256, 64 << 10, 65535, 65535, 65535}
}

const (
	CompareDisabled = iota
	CompareNever
	CompareLess
	CompareLessEqual
	CompareEqual
	CompareGreater
	CompareGreaterEqual
	CompareNotEqual
	CompareAlways = 8 // Requires a distinct backend value for an unconditional comparison.
)

var leGPU = binary.LittleEndian
var gpuCRC = crc32.MakeTable(crc32.Castagnoli)

func frameCRC(b []byte) uint32 {
	c := crc32.Update(0, gpuCRC, b[:56])
	c = crc32.Update(c, gpuCRC, []byte{0, 0, 0, 0})
	return crc32.Update(c, gpuCRC, b[60:])
}

func ComputeCommandDigest(graphDigest [32]byte, canonicalCommands []byte) [32]byte {
	h := sha256.New()
	h.Write(leGPU.AppendUint32([]byte("KGCD"), 2))
	h.Write(graphDigest[:])
	h.Write(canonicalCommands)
	return [32]byte(h.Sum(nil))
}

// Each entry is one plus the payload word count. Zero marks an unknown opcode.
var gpuWords = [...]uint8{
	0x10: 4, 5, 5, 6, 9, 9, 10, 2, 2,
	0x20: 6, 2, 5, 5, 5, 1, 2, 4, 1, 5, 6, 3, 3, 7, 5, 3,
	0x30: 5, 10, 5, 10, 2, 5,
}

func recordSize(op uint32) (uint64, uint64, error) {
	if op >= uint32(len(gpuWords)) || gpuWords[op] == 0 {
		return 0, 0, fmt.Errorf("unknown opcode %#x", op)
	}
	n := uint64(gpuWords[op] - 1)
	return n, (8 + 4*n + 7) &^ 7, nil
}

func gpuBytes(words ...uint32) []byte {
	b := make([]byte, 0, 4*len(words))
	for _, v := range words {
		b = leGPU.AppendUint32(b, v)
	}
	return b
}

type bulkPatch struct {
	cmdPos  int
	wordIdx int
}

// GPUCommandEncoderV2 encodes KGPU v2 command streams using reusable slices.
// Bulk tokens returned by Bulk/BulkWords are finalized into absolute byte offsets
// from byte 0 of the frame slab (with zero reserved for absent data).
type GPUCommandEncoderV2 struct {
	commands, bulk             []byte
	bulkPatches                []bulkPatch
	records, passes, resources uint32
	err                        error
}

// RecordCount returns the number of records successfully encoded since
// construction or the last Reset. It does not finalize the frame.
func (e *GPUCommandEncoderV2) RecordCount() uint32 { return e.records }

func (e *GPUCommandEncoderV2) Reset() {
	*e = GPUCommandEncoderV2{
		commands:    e.commands[:0],
		bulk:        e.bulk[:0],
		bulkPatches: e.bulkPatches[:0],
	}
}

// ReserveBulk sizes reusable upload storage for a known batch, retaining
// prior data. Reset keeps the capacity. The reservation is bounded by the
// default frame budget and never changes a packet's size or device limits.
func (e *GPUCommandEncoderV2) ReserveBulk(n uint32) error {
	if n > DefaultDeviceLimits().MaxFrameBytes {
		return fmt.Errorf("bulk reservation exceeds GPU frame budget")
	}
	if int(n) > cap(e.bulk) {
		data := make([]byte, len(e.bulk), n)
		copy(data, e.bulk)
		e.bulk = data
	}
	return nil
}

func (e *GPUCommandEncoderV2) Bulk(data []byte) uint32 {
	if len(data) == 0 || e.err != nil {
		return 0
	}
	off := (uint64(len(e.bulk)) + 15) &^ 15
	if off+uint64(len(data))+1 > math.MaxUint32 || off+uint64(len(data)) > math.MaxInt {
		e.err = fmt.Errorf("bulk section too large")
		return 0
	}
	e.bulk = append(e.bulk, make([]byte, off-uint64(len(e.bulk)))...)
	e.bulk = append(e.bulk, data...)
	// Return 1-based token; Finalize adds bulkOffset and subtracts 1 so 0 means absent.
	return uint32(off) + 1
}

func (e *GPUCommandEncoderV2) BulkWords(words ...uint32) uint32 { return e.Bulk(gpuBytes(words...)) }

func bulkWordIndices(op uint32) []int {
	switch op {
	case GpuResShader, GpuOpWriteBuffer:
		return []int{2}
	case GpuOpWriteTexture:
		return []int{7}
	case GpuResBindGroup:
		return []int{4}
	case GpuOpBeginRenderPass:
		return []int{2, 3}
	case GpuOpSetBindGroup, GpuOpBarrier:
		return []int{3}
	default:
		return nil
	}
}

// Record remembers encoding errors until Reset so callers can check Finalize once.
func (e *GPUCommandEncoderV2) Record(op uint32, words ...uint32) error {
	if e.err != nil {
		return e.err
	}
	n, size, err := recordSize(op)
	start := uint64(len(e.commands))
	if err != nil || n != uint64(len(words)) || start+size > min(uint64(math.MaxUint32), uint64(math.MaxInt)) {
		e.err = fmt.Errorf("invalid record %#x with %d words", op, len(words))
		return e.err
	}
	e.commands = append(e.commands, make([]byte, size)...)
	b := e.commands[start:]
	leGPU.PutUint16(b, uint16(op))
	leGPU.PutUint32(b[4:], uint32(size))
	for i, w := range words {
		leGPU.PutUint32(b[8+4*i:], w)
	}
	for _, wi := range bulkWordIndices(op) {
		if wi < len(words) && words[wi] != 0 {
			e.bulkPatches = append(e.bulkPatches, bulkPatch{cmdPos: int(start), wordIdx: wi})
		}
	}
	e.records++
	if op == GpuOpBeginRenderPass || op == GpuOpBeginComputePass {
		e.passes++
	}
	if op < 0x20 && op != GpuResRelease {
		e.resources++
	}
	return nil
}

func (e *GPUCommandEncoderV2) Finalize(m *GraphManifest, id uint64, epoch, flags uint32) ([]byte, error) {
	if e.err != nil {
		return nil, e.err
	}
	if !m.valid() {
		return nil, fmt.Errorf("unsealed graph")
	}
	bulk := (96 + uint64(len(e.commands)) + 15) &^ 15
	size := (bulk + uint64(len(e.bulk)) + 15) &^ 15
	if size > math.MaxUint32 || size > math.MaxInt {
		return nil, fmt.Errorf("frame too large")
	}
	b := make([]byte, size)
	copy(b, "KGPU")
	leGPU.PutUint16(b[4:], 2)
	leGPU.PutUint16(b[6:], 96)
	leGPU.PutUint64(b[16:], id)
	leGPU.PutUint32(b[8:], uint32(size))
	leGPU.PutUint32(b[12:], flags)
	copy(b[24:], gpuBytes(epoch, e.records, 96, uint32(len(e.commands)), uint32(bulk), uint32(size-bulk), e.passes, e.resources))
	copy(b[64:], m.Digest[:])
	copy(b[96:], e.commands)
	copy(b[bulk:], e.bulk)
	for _, bp := range e.bulkPatches {
		at := 96 + bp.cmdPos + 8 + 4*bp.wordIdx
		tok := leGPU.Uint32(b[at:])
		if tok == 0 || uint64(tok-1) >= uint64(len(e.bulk)) {
			return nil, fmt.Errorf("invalid bulk token %d", tok)
		}
		leGPU.PutUint32(b[at:], uint32(bulk)+tok-1)
	}
	leGPU.PutUint32(b[56:], frameCRC(b))
	return b, nil
}

type GPURecordV2 struct {
	Opcode, Offset uint32
	Words          []uint32
	Data, Depth    []byte
}

type DecodedGPUFrameV2 struct {
	FrameReceipt
	Flags   uint32
	Records []GPURecordV2
}

func zeroGPU(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// Mark occupied blocks to bound work even when many records alias a large array.
// Offsets are absolute byte offsets from byte 0 of the frame slab (0 = absent).
type bulkReader struct {
	base uint64
	data []byte
	used []bool
}

func (b bulkReader) span(off, count uint32, stride uint64) ([]byte, error) {
	if count == 0 && off == 0 {
		return nil, nil
	}
	abs := uint64(off)
	if count == 0 || off == 0 || abs < b.base || abs%16 != 0 {
		return nil, fmt.Errorf("invalid bulk span")
	}
	start := abs - b.base
	end := start + uint64(count)*stride // stride is at most 32
	padded := (end + 15) &^ 15
	if padded > uint64(len(b.data)) || !zeroGPU(b.data[end:padded]) {
		return nil, fmt.Errorf("invalid bulk span")
	}
	for i := start / 16; i < padded/16; i++ {
		if b.used[i] {
			return nil, fmt.Errorf("overlapping bulk spans")
		}
		b.used[i] = true
	}
	return b.data[start:end:end], nil
}

func (b bulkReader) read(r *GPURecordV2) error {
	w := r.Words
	var err error
	switch r.Opcode {
	case GpuResShader, GpuOpWriteBuffer:
		r.Data, err = b.span(w[2], w[3], 1)
	case GpuOpWriteTexture:
		r.Data, err = b.span(w[7], w[8], 1)
	case GpuResBindGroup:
		r.Data, err = b.span(w[4], w[3], 24)
	case GpuOpBeginRenderPass:
		r.Data, err = b.span(w[2], w[1], 32)
		if err == nil && w[3] != 0 {
			r.Depth, err = b.span(w[3], 1, 32)
		}
	case GpuOpSetBindGroup:
		r.Data, err = b.span(w[3], w[2], 4)
	case GpuOpBarrier:
		r.Data, err = b.span(w[3], w[2], 16)
	}
	return err
}

// Only the sealed x.scene3d mesh profile can request host pixels. As with
// inline uploads the replay receipt also commits to the actual bytes.
const meshAssetProfile = "\x76\xc1\x3d\x4c\x66\x28\x9a\x20\x6a\x00\x39\x19\x7c\x0e\xcc\x06\x02\x47\x57\x3e\x46\xa4\x5f\xc9\x19\x40\x4b\x18\x5f\x16\x80\x45"

func decodeRecords(frame []byte, m *GraphManifest, l DeviceLimits, asset *RGBA8Asset) (*DecodedGPUFrameV2, error) {
	if len(frame) < 96 || len(frame)%16 != 0 || uint64(len(frame)) > uint64(l.MaxFrameBytes) {
		return nil, fmt.Errorf("invalid frame length")
	}
	u := func(i int) uint32 { return leGPU.Uint32(frame[i:]) }
	if string(frame[:4]) != "KGPU" || u(4) != 96<<16|2 || uint64(u(8)) != uint64(len(frame)) || u(12)&^7 != 0 || u(60) != 0 || u(56) != frameCRC(frame) {
		return nil, fmt.Errorf("invalid header or checksum")
	}
	if !m.valid() || [32]byte(frame[64:96]) != m.Digest {
		return nil, fmt.Errorf("graph digest mismatch")
	}
	end := 96 + uint64(u(36))
	bulk := uint64(u(40))
	if u(32) != 96 || bulk != (end+15)&^15 || bulk+uint64(u(44)) != uint64(len(frame)) || !zeroGPU(frame[end:bulk]) {
		return nil, fmt.Errorf("invalid section layout or padding")
	}
	if u(28) > l.MaxRecords || u(48) > l.MaxPasses || u(52) > l.MaxLiveResources || uint64(u(28))*8 > uint64(u(36)) {
		return nil, fmt.Errorf("invalid sections or counts")
	}
	f := &DecodedGPUFrameV2{FrameReceipt: FrameReceipt{FrameID: leGPU.Uint64(frame[16:]), Epoch: u(24), GraphDigest: m.Digest}, Flags: u(12)}
	br := bulkReader{bulk, frame[bulk:], make([]bool, u(44)/16)}
	var resources uint32
	var bound bool
	for pos := uint64(96); pos < end; {
		if pos+8 > end || len(f.Records) >= int(u(28)) {
			return nil, &ReplayError{f.FrameID, uint32(pos), 0, "truncated or excess record"}
		}
		b := frame[pos:end]
		op := leGPU.Uint32(b)
		n, size, err := recordSize(op)
		if err != nil || pos+size > end || uint64(leGPU.Uint32(b[4:])) != size || !zeroGPU(b[8+4*n:size]) {
			return nil, &ReplayError{f.FrameID, uint32(pos), op, "invalid record prefix or padding"}
		}
		r := GPURecordV2{Opcode: op, Offset: uint32(pos), Words: gpuReadWords(b[8 : 8+4*n])}
		if err := br.read(&r); err != nil {
			return nil, &ReplayError{f.FrameID, r.Offset, op, err.Error()}
		}
		if op == GpuOpWriteTextureAsset {
			w := r.Words
			if bound || asset == nil || asset.ID == 0 || w[1] != asset.ID || w[2] != asset.Width || w[3] != asset.Height ||
				w[2] == 0 || w[2] > 4096 || w[3] == 0 || w[3] > 4096 || uint64(len(asset.RGBA)) != 4*uint64(w[2])*uint64(w[3]) ||
				f.Flags&GpuFrameSurface == 0 || string(f.GraphDigest[:]) != meshAssetProfile {
				return nil, &ReplayError{f.FrameID, r.Offset, op, "missing or invalid RGBA8 mesh asset"}
			}
			r.Data = asset.RGBA
			bound = true
		}
		if asset != nil && op == GpuOpWriteTexture {
			return nil, &ReplayError{f.FrameID, r.Offset, op, "unexpected asset for inline texture"}
		}
		if op < 0x20 && op != GpuResRelease {
			resources++
		}
		if op == GpuOpBeginRenderPass || op == GpuOpBeginComputePass {
			f.Passes++
		}
		f.Records = append(f.Records, r)
		pos += size
	}
	if asset != nil && !bound {
		return nil, fmt.Errorf("unexpected RGBA8 asset")
	}
	for i, used := range br.used {
		if !used && !zeroGPU(br.data[i*16:i*16+16]) {
			return nil, fmt.Errorf("nonzero bulk padding")
		}
	}
	if uint32(len(f.Records)) != u(28) || resources != u(52) || f.Passes != u(48) || len(f.Records) == 0 || f.Records[len(f.Records)-1].Opcode != GpuOpSubmit {
		return nil, fmt.Errorf("bad counts or missing submit")
	}
	return f, nil
}

func gpuReadWords(b []byte) []uint32 {
	w := make([]uint32, len(b)/4)
	for i := range w {
		w[i] = leGPU.Uint32(b[i*4:])
	}
	return w
}

func validSamples(v uint32) bool { return v == 1 || v == 4 }

func finiteGPU(v uint32) bool { return v&0x7f800000 != 0x7f800000 }

func inGPU(offset, size, limit uint32) bool { return uint64(offset)+uint64(size) <= uint64(limit) }

func mipSize(n, level uint32) uint32 { return max(1, n>>level) }

type gpuResource struct {
	op                  uint32
	staged              bool
	w, entries, parents []uint32
	object              ReplayResource
}

type handleTable struct {
	live        map[uint32]*gpuResource
	generations map[uint16]uint16
	refs        map[uint32]int
	uploaded    int // complete textures in manifest order in this epoch
}

func (t handleTable) shadow() handleTable {
	s := handleTable{make(map[uint32]*gpuResource), make(map[uint16]uint16), make(map[uint32]int), t.uploaded}
	for h, r := range t.live {
		s.live[h] = r
	}
	for h, g := range t.generations {
		s.generations[h] = g
	}
	for h, n := range t.refs {
		s.refs[h] = n
	}
	return s
}

type gpuValidation struct {
	created     map[uint32]*gpuResource
	standalone  bool
	edgeBuffers map[string]uint32
	handleTable
	m                                           *GraphManifest
	f                                           *DecodedGPUFrameV2
	limits                                      DeviceLimits
	caps                                        ReplayCapabilities
	canonical                                   []byte
	ids                                         map[uint32]uint32
	idle, retiring                              bool
	pass, passID, surface, pipeline, indexCount uint32
	indexed                                     bool
	width, height, samples, depth, depthAspects uint32
	colors                                      []uint32
	vertices                                    map[uint32]uint32
	groups                                      map[uint32]bool
	edge                                        int
}

// Assign identities in first-use order so renumbering handles preserves the digest.
func (v *gpuValidation) logical(h uint32) uint32 {
	if h != 0 && v.ids[h] == 0 {
		v.ids[h] = uint32(len(v.ids) + 1)
	}
	return v.ids[h]
}

func (v *gpuValidation) resource(h, op uint32) *gpuResource {
	r := v.live[h]
	if r == nil || r.op != op {
		return nil
	}
	return r
}

func (v *gpuValidation) buffer(h, usage, off, size, align uint32) bool {
	r := v.resource(h, GpuResBuffer)
	return r != nil && r.w[2]&usage != 0 && size != 0 && off%align == 0 && inGPU(off, size, r.w[1])
}

// Match the sealed entry against the actual resource, including resources
// retained from earlier frames. The KGPU view itself has no usage flags.
func (e WebGPUBinding) acceptsView(view, texture []uint32) bool {
	dim := e.ViewDimension
	if dim == 0 {
		dim = GpuView2D
	}
	format, usage := view[3], texture[5]
	if view[2] != dim || texture[7] != 1 {
		return false
	}
	if e.StorageFormat != 0 {
		return usage&GpuTextureStorage != 0 && format == e.StorageFormat && view[5] == 1
	}
	return usage&GpuTextureBinding != 0 && e.acceptsSampleFormat(format)
}

func (e WebGPUBinding) acceptsSampleFormat(format uint32) bool {
	// KGPU views select all aspects, so a combined depth/stencil view
	// cannot act as a depth-only shader resource.
	if (e.SampleFormat != 0 && e.SampleFormat != format) || format == GpuFormatDepth24PlusStencil8 {
		return false
	}
	switch e.SampleType {
	case "uint":
		return format == GpuFormatR32Uint
	case "depth":
		return isDepthFormat(format)
	case "unfilterable-float":
		return (isColorFormat(format) || isDepthFormat(format)) && format != GpuFormatR32Uint
	default:
		return isColorFormat(format) && format != GpuFormatR32Uint
	}
}

func (e WebGPUBinding) acceptsSampler(sampler []uint32) bool {
	comparison := sampler[7] != CompareDisabled
	return comparison == (e.SamplerType == "comparison") &&
		(e.SamplerType != "non-filtering" || sampler[1]|sampler[2]|sampler[3] == 0)
}

func (v *gpuValidation) bindings(r *gpuResource, data []uint32) error {
	w := r.w
	pipe := v.resource(w[1], GpuResPipeline)
	if pipe == nil {
		return fmt.Errorf("missing group pipeline")
	}
	r.parents = []uint32{w[1]}
	p := v.m.pipelines[pipe.w[3]]
	var layout []WebGPUBinding
	if p.WebGPU != nil && len(p.WebGPU.BindGroups) != 0 {
		if uint64(w[2]) >= uint64(len(p.WebGPU.BindGroups)) {
			return fmt.Errorf("unknown bind group")
		}
		layout = p.WebGPU.BindGroups[w[2]]
		if len(layout) != len(data)/6 {
			return fmt.Errorf("bind group size mismatch")
		}
		for i, entry := range layout {
			if data[6*i] != entry.Binding || data[6*i+1] != entry.Kind || (data[6*i+5] != 0) != entry.Dynamic {
				return fmt.Errorf("binding layout mismatch")
			}
		}
	}
	r.entries = append([]uint32(nil), data...)
	sizes := make(map[uint32]uint32)
	for i := 0; i < len(data); i += 6 {
		b := data[i : i+6]
		if i > 0 && b[0] <= data[i-6] || b[5] > 1 {
			return fmt.Errorf("invalid binding order or flags")
		}
		h := b[2]
		switch b[1] {
		case GpuBindingUniform, GpuBindingStorage, GpuBindingReadStorage:
			usage, alignment := GpuUsageUniform, v.limits.MinUniformBufferOffsetAlignment
			if b[1] != GpuBindingUniform {
				usage, alignment = GpuUsageStorage, 4
				if b[5] != 0 {
					return fmt.Errorf("dynamic storage binding")
				}
			} else if b[4] > v.limits.MaxUniformBufferBindingSize {
				return fmt.Errorf("uniform too large")
			}
			if !v.buffer(h, usage, b[3], b[4], alignment) {
				return fmt.Errorf("invalid buffer binding")
			}
			sizes[b[0]] = b[4]
		case GpuBindingView, GpuBindingSampler:
			if b[3]|b[4]|b[5] != 0 {
				return fmt.Errorf("range on view or sampler")
			}
			if b[1] == GpuBindingSampler {
				sampler := v.resource(h, GpuResSampler)
				if sampler == nil {
					return fmt.Errorf("missing sampler")
				}
				if layout != nil && !layout[i/6].acceptsSampler(sampler.w) {
					return fmt.Errorf("sampler layout mismatch at group %d binding %d", w[2], b[0])
				}
			} else {
				view := v.resource(h, GpuResTextureView)
				if view == nil || v.live[view.w[1]].w[5]&(GpuTextureBinding|GpuTextureStorage) == 0 {
					return fmt.Errorf("invalid texture binding")
				}
				if layout != nil && !layout[i/6].acceptsView(view.w, v.live[view.w[1]].w) {
					return fmt.Errorf("texture layout mismatch at group %d binding %d", w[2], b[0])
				}
			}
		default:
			return fmt.Errorf("unknown binding kind")
		}
		r.parents = append(r.parents, h)
		b[2] = v.logical(h)
	}
	for _, minSize := range p.MinBindingSizes {
		if minSize.Group == w[2] {
			if n, ok := sizes[minSize.Binding]; !ok || n < minSize.Size {
				return fmt.Errorf("missing or undersized binding")
			}
		}
	}
	return nil
}

func (v *gpuValidation) create(rec GPURecordV2, c, data []uint32) error {
	w := rec.Words
	h := w[0]
	slot, gen := uint16(h), uint16(h>>16)
	last := v.generations[slot]
	if slot == 0 || gen == 0 || gen <= last || v.live[uint32(last)<<16|uint32(slot)] != nil || uint64(len(v.live)) >= uint64(v.limits.MaxLiveResources) {
		return fmt.Errorf("invalid, live or stale handle %#x", h)
	}
	r := &gpuResource{op: rec.Opcode, w: w, staged: v.f.Passes == 0 && len(v.m.uploads) != 0}
	c[0] = v.logical(h)
	switch rec.Opcode {
	case GpuResBuffer:
		if w[1] == 0 || w[2] == 0 || w[2]&^0x1ff != 0 {
			return fmt.Errorf("invalid buffer")
		}
	case GpuResShader:
		if hash, ok := v.m.shaders[w[1]]; !ok || w[3] == 0 || sha256.Sum256(rec.Data) != hash {
			return fmt.Errorf("unapproved shader")
		}
		c[2] = 0
	case GpuResPipeline:
		p, ok := v.m.pipelines[w[3]]
		if !ok || p.Kind != w[1] || v.resource(w[2], GpuResShader) == nil {
			return fmt.Errorf("invalid pipeline")
		}
		r.parents = []uint32{w[2]}
		c[2] = v.logical(w[2])
	case GpuResBindGroup:
		if err := v.bindings(r, data); err != nil {
			return err
		}
		c[1] = v.logical(w[1])
		c[4] = 0
	case GpuResTexture:
		if w[1] == 0 || w[2] == 0 || w[3] == 0 || w[4] < 1 || w[4] > 9 ||
			w[5] == 0 || w[5]&^31 != 0 || w[6] == 0 || max(w[1], w[2])>>(w[6]-1) == 0 ||
			!validSamples(w[7]) || w[7] == 4 && (w[6] != 1 || w[3] != 1) {
			return fmt.Errorf("invalid texture")
		}
		if v.m.webGPUVersion >= 2 && w[5]&GpuTextureStorage != 0 && (w[7] != 1 || !webGPUStorageFormat(w[4])) {
			return fmt.Errorf("unsupported WebGPU storage texture")
		}
	case GpuResTextureView:
		t := v.resource(w[1], GpuResTexture)
		if t == nil || w[3] != t.w[4] || w[5] == 0 || w[7] == 0 ||
			!inGPU(w[4], w[5], t.w[6]) || !inGPU(w[6], w[7], t.w[3]) {
			return fmt.Errorf("invalid view range or format")
		}
		dim, layers := w[2], w[7]
		if dim < GpuView2D || dim > GpuViewCubeArray ||
			dim == GpuView2D && layers != 1 || dim == GpuViewCube && layers != 6 ||
			dim == GpuViewCubeArray && layers%6 != 0 || dim >= GpuViewCube && t.w[1] != t.w[2] {
			return fmt.Errorf("invalid texture view")
		}
		r.parents = []uint32{w[1]}
		c[1] = v.logical(w[1])
	case GpuResSampler:
		if w[1] > 1 || w[2] > 1 || w[3] > 1 || w[4] > 2 || w[5] > 2 || w[6] > 2 || w[7] > CompareAlways || w[7] == CompareAlways && !v.caps.DistinctCompareAlways || w[8] > 16 {
			return fmt.Errorf("unsupported sampler")
		}
		if v.m.webGPUVersion >= 2 && w[8] > 1 && (w[1] != GpuFilterLinear || w[2] != GpuFilterLinear || w[3] != GpuFilterLinear) {
			return fmt.Errorf("anisotropic sampling requires linear filters")
		}
	case GpuResSurfaceView:
		if v.surface != 0 || v.f.Flags&GpuFrameSurface == 0 || !v.standalone && (v.caps.SurfaceWidth == 0 || v.caps.SurfaceHeight == 0 ||
			!isColorFormat(v.caps.SurfaceFormat)) {
			return fmt.Errorf("invalid surface")
		}
		v.surface = h
	}
	for _, parent := range r.parents {
		v.refs[parent]++
	}
	v.created[h] = r
	v.live[h] = r
	v.generations[slot] = gen
	return nil
}

func (v *gpuValidation) attachment(h, samples uint32) (uint32, error) {
	var width, height, format uint32
	if h != 0 && h == v.surface && samples == 1 {
		if v.standalone {
			return 0, nil
		}
		width, height, format = v.caps.SurfaceWidth, v.caps.SurfaceHeight, v.caps.SurfaceFormat
	} else {
		view := v.resource(h, GpuResTextureView)
		if view == nil || view.w[5] != 1 || view.w[7] != 1 {
			return 0, fmt.Errorf("invalid attachment view")
		}
		t := v.live[view.w[1]].w
		if t[5]&GpuTextureAttachment == 0 || t[7] != samples {
			return 0, fmt.Errorf("attachment usage or samples")
		}
		width, height, format = mipSize(t[1], view.w[4]), mipSize(t[2], view.w[4]), t[4]
	}
	if v.width != 0 && (width != v.width || height != v.height) {
		return 0, fmt.Errorf("attachment size mismatch")
	}
	v.width, v.height = width, height
	return format, nil
}

func (v *gpuValidation) render(data, depth []uint32) error {
	if !validSamples(v.samples) || len(data)+len(depth) == 0 {
		return fmt.Errorf("invalid render targets")
	}
	for i := 0; i < len(data); i += 8 {
		a := data[i : i+8]
		f, err := v.attachment(a[0], v.samples)
		// Standalone frames cannot know the host surface format. Only an
		// explicitly declared, single-sample surface may defer this check.
		// Replay supplies the actual format and verifies the pipeline match.
		directSurface := v.standalone && v.surface != 0 && a[0] == v.surface && v.samples == 1
		if err != nil || (!directSurface && !isColorFormat(f)) || a[2] > 1 || a[3] > 1 {
			return fmt.Errorf("invalid color attachment")
		}
		if a[1] != 0 {
			resolve, err := v.attachment(a[1], 1)
			if err != nil || resolve != 0 && resolve != f || v.samples != 4 {
				return fmt.Errorf("invalid resolve target")
			}
		}
		for _, x := range a[4:] {
			if !finiteGPU(x) {
				return fmt.Errorf("invalid clear color")
			}
		}
		v.colors = append(v.colors, f)
		a[0], a[1] = v.logical(a[0]), v.logical(a[1])
	}
	if len(depth) > 0 {
		d := depth
		f, err := v.attachment(d[0], v.samples)
		flags := d[1]
		if err != nil || !isDepthFormat(f) || flags&3 == 0 || flags&^15 != 0 ||
			flags>>2&^flags != 0 || flags&2 != 0 && f != GpuFormatDepth24PlusStencil8 {
			return fmt.Errorf("invalid depth or stencil aspect")
		}
		clearDepth := math.Float32frombits(d[4])
		if d[2] > 1 || d[3] > 1 || d[5] > 1 || d[6] > 1 || !finiteGPU(d[4]) || clearDepth < 0 || clearDepth > 1 {
			return fmt.Errorf("invalid depth attachment")
		}
		v.depth, v.depthAspects = f, flags
		d[0] = v.logical(d[0])
	}
	return nil
}

func (v *gpuValidation) transfer(w []uint32, copyOut bool) error {
	t := v.resource(w[0], GpuResTexture)
	usage, width, height := uint32(GpuTextureCopyDst), w[3], w[4]
	if copyOut {
		usage, width, height = GpuTextureCopySrc, w[7], w[8]
	}
	if t == nil || t.w[5]&usage == 0 || t.w[7] != 1 || w[1] >= t.w[6] || w[2] >= t.w[3] ||
		width == 0 || height == 0 || width > mipSize(t.w[1], w[1]) || height > mipSize(t.w[2], w[1]) || w[6] < height {
		return fmt.Errorf("invalid texture extent")
	}
	pixel := uint64(4)
	if t.w[4] == GpuFormatRGBA16Float {
		pixel = 8
	}
	row := uint64(width) * pixel
	if row > uint64(w[5]) || uint64(w[5])%pixel != 0 {
		return fmt.Errorf("invalid row pitch")
	}
	// The last row needs no trailing padding. row <= pitch bounds this by pitch * height.
	need := (uint64(height)-1)*uint64(w[5]) + row
	if copyOut {
		if w[5]%256 != 0 || need > math.MaxUint32 || !v.buffer(w[3], GpuUsageCopyDst, w[4], uint32(need), 4) {
			return fmt.Errorf("invalid readback")
		}
	} else if need > uint64(w[8]) {
		return fmt.Errorf("short texture upload")
	}
	return nil
}

func (v *gpuValidation) checkGroup(w, data []uint32) error {
	bg := v.resource(w[1], GpuResBindGroup)
	if bg == nil || bg.w[1] != v.pipeline || bg.w[2] != w[0] {
		return fmt.Errorf("incompatible bind group")
	}
	for e := bg.entries; len(e) > 0; e = e[6:] {
		if e[5] == 0 {
			continue
		}
		if len(data) == 0 || data[0]%v.limits.MinUniformBufferOffsetAlignment != 0 || uint64(e[3])+uint64(data[0])+uint64(e[4]) > uint64(v.live[e[2]].w[1]) {
			return fmt.Errorf("invalid dynamic offset")
		}
		data = data[1:]
	}
	if len(data) != 0 {
		return fmt.Errorf("extra dynamic offsets")
	}
	v.groups[w[0]] = true
	return nil
}

func (v *gpuValidation) work(op uint32, w, c []uint32) error {
	if v.pipeline == 0 {
		return fmt.Errorf("missing pipeline")
	}
	p := v.m.pipelines[v.live[v.pipeline].w[3]]
	for _, b := range p.MinBindingSizes {
		if !v.groups[b.Group] {
			return fmt.Errorf("missing bind group")
		}
	}
	if p.WebGPU != nil {
		for group, entries := range p.WebGPU.BindGroups {
			if len(entries) != 0 && !v.groups[uint32(group)] {
				return fmt.Errorf("missing bind group")
			}
		}
	}
	for i, stride := range p.VertexStrides {
		size := v.vertices[uint32(i)]
		if p.WebGPU != nil && p.WebGPU.VertexBuffers[i].Instance {
			if size == 0 || (op == GpuOpDraw || op == GpuOpDrawIndexed) && uint64(w[1])+uint64(w[len(w)-1]) > uint64(size)/uint64(stride) {
				return fmt.Errorf("instance range")
			}
			continue
		}
		if size == 0 || op == GpuOpDraw && uint64(w[0])+uint64(w[2]) > uint64(size)/uint64(stride) {
			return fmt.Errorf("vertex range")
		}
	}
	if op == GpuOpDrawIndexed || op == GpuOpDrawIndexedIndirect {
		if !v.indexed || op == GpuOpDrawIndexed && !inGPU(w[2], w[0], v.indexCount) {
			return fmt.Errorf("index range")
		}
	}
	switch op {
	case GpuOpDrawIndirect, GpuOpDrawIndexedIndirect, GpuOpDispatchIndirect:
		size := uint32(16)
		if op == GpuOpDrawIndexedIndirect {
			size = 20
		} else if op == GpuOpDispatchIndirect {
			size = 12
		}
		if !v.buffer(w[0], GpuUsageIndirect, w[1], size, 4) {
			return fmt.Errorf("invalid indirect range")
		}
		c[0] = v.logical(w[0])
	case GpuOpDispatch:
		if w[0] > v.limits.MaxWorkgroupsX || w[1] > v.limits.MaxWorkgroupsY || w[2] > v.limits.MaxWorkgroupsZ {
			return fmt.Errorf("dispatch too large")
		}
	}
	if v.pass == GpuOpBeginRenderPass {
		v.f.Draws++
	} else {
		v.f.Dispatches++
	}
	return nil
}

func (v *gpuValidation) command(r GPURecordV2, c, data, depth []uint32) error {
	op, w := r.Opcode, r.Words
	if v.uploaded != 0 && v.f.Passes != 0 && (op == GpuResRelease || op == GpuOpWriteTexture) {
		if t := v.live[w[0]]; t != nil && t.staged {
			return fmt.Errorf("staged textures are immutable until reset")
		}
	}
	if op == GpuOpSubmit {
		if v.pass != 0 || r.Offset != v.f.Records[len(v.f.Records)-1].Offset || v.edge != len(v.m.edges) || v.f.Flags&GpuFrameSurface != 0 && v.surface == 0 {
			return fmt.Errorf("invalid submit")
		}
		return nil
	}
	if op == GpuResRelease {
		if v.pass != 0 || v.live[w[0]] == nil || v.refs[w[0]] != 0 {
			return fmt.Errorf("invalid release")
		}
		v.retiring = true
		for _, h := range v.live[w[0]].parents {
			v.refs[h]--
		}
		delete(v.live, w[0])
		delete(v.refs, w[0])
		c[0] = v.logical(w[0])
		return nil
	}
	if v.retiring {
		return fmt.Errorf("command after retirement")
	}
	if op < 0x20 || op == GpuOpWriteTexture || op == GpuOpWriteBuffer || op == GpuOpWriteTextureAsset {
		if v.idle {
			return fmt.Errorf("late resource or upload")
		}
		if op < 0x20 {
			return v.create(r, c, data)
		}
		c[0] = v.logical(w[0])
		if op == GpuOpWriteTextureAsset {
			// Only a fresh, single-layer mesh atlas may receive the upload.
			t := v.created[w[0]]
			if t == nil || t.op != GpuResTexture || t.w[1] != w[2] || t.w[2] != w[3] || t.w[3] != 1 ||
				t.w[4] != GpuFormatRGBA8 || t.w[5] != GpuTextureCopyDst|GpuTextureBinding || t.w[6] != 1 || t.w[7] != 1 {
				return fmt.Errorf("invalid mesh atlas texture")
			}
		} else if op == GpuOpWriteTexture {
			if err := v.transfer(w, false); err != nil {
				return err
			}
			c[7] = 0
		} else {
			if w[3]%4 != 0 || !v.buffer(w[0], GpuUsageCopyDst, w[1], w[3], 4) {
				return fmt.Errorf("invalid buffer upload")
			}
			c[2] = 0
		}
		v.f.UploadedBytes += uint64(len(r.Data))
		return nil
	}
	v.idle = true
	if v.pass == 0 {
		switch op {
		case GpuOpBeginRenderPass, GpuOpBeginComputePass:
			v.passID++
			if w[0] != v.passID || v.edge < len(v.m.edges) && v.m.edges[v.edge].dst <= v.passID {
				return fmt.Errorf("invalid pass order or missing barrier")
			}
			if (op == GpuOpBeginComputePass) != (v.m.passes[v.passID-1] == PassCompute) {
				return fmt.Errorf("pass kind mismatch")
			}
			v.pass = op
			v.pipeline = 0
			v.indexed = false
			v.vertices = make(map[uint32]uint32)
			if op == GpuOpBeginRenderPass {
				v.width, v.height, v.samples, v.depth, v.depthAspects = 0, 0, w[4], 0, 0
				v.colors = nil
				c[2], c[3] = 0, 0
				err := v.render(data, depth)
				if v.standalone && v.width == 0 {
					v.width, v.height = math.MaxUint32, math.MaxUint32
				}
				return err
			}
		case GpuOpCopyTextureToBuffer:
			c[0], c[3] = v.logical(w[0]), v.logical(w[3])
			return v.transfer(w, true)
		case GpuOpBarrier:
			if w[0] == 0 || w[0] > v.passID || w[1] != v.passID+1 || w[1] > v.f.Passes || len(data) == 0 {
				return fmt.Errorf("invalid barrier passes")
			}
			c[3] = 0
			for i := 0; i < len(data); i += 4 {
				a := data[i : i+4]
				res := v.live[a[0]]
				if res == nil || res.op != GpuResBuffer && res.op != GpuResTexture || a[1] == 0 || a[2] == 0 || (a[1]|a[2])&^1023 != 0 || a[3] != 0 {
					return fmt.Errorf("invalid edge")
				}
				if v.edge >= len(v.m.edges) || res.op != GpuResBuffer || a[1] != GpuAccessWrite || a[2] != GpuAccessRead {
					return fmt.Errorf("unexpected graph edge")
				}
				edge := v.m.edges[v.edge]
				if edge.src != w[0] || edge.dst != w[1] || uint64(res.w[1]) < v.m.sizes[edge.name] {
					return fmt.Errorf("incompatible graph edge")
				}
				if h := v.edgeBuffers[edge.name]; h != 0 && h != a[0] {
					return fmt.Errorf("inconsistent graph buffer")
				}
				v.edgeBuffers[edge.name] = a[0]
				v.edge++
				a[0] = v.logical(a[0])
			}
		default:
			return fmt.Errorf("command outside pass")
		}
		return nil
	}
	switch op {
	case GpuOpEndPass:
		v.pass = 0
		return nil
	case GpuOpSetPipeline:
		pipe := v.resource(w[0], GpuResPipeline)
		if pipe == nil || (pipe.w[1] == 1) != (v.pass == GpuOpBeginComputePass) {
			return fmt.Errorf("wrong pipeline kind")
		}
		p := v.m.pipelines[pipe.w[3]]
		if pipe.w[1] == 0 {
			if p.SampleCount != v.samples || p.DepthFormat != v.depth || len(p.ColorFormats) != len(v.colors) {
				return fmt.Errorf("incompatible render targets")
			}
			if s := p.WebGPU; s != nil {
				if s.DepthWrite && v.depthAspects&5 != 1 {
					return fmt.Errorf("depth writes require a writable depth aspect")
				}
				if s.DepthBias != (WebGPUDepthBias{}) && v.depthAspects&1 == 0 {
					return fmt.Errorf("depth bias requires a depth aspect")
				}
			}
			for i, f := range v.colors {
				if f != 0 && p.ColorFormats[i] != f {
					return fmt.Errorf("color format mismatch")
				}
			}
		}
		if v.pipeline != w[0] {
			v.groups = make(map[uint32]bool)
		}
		v.pipeline = w[0]
		c[0] = v.logical(w[0])
		return nil
	case GpuOpSetBindGroup:
		c[1] = v.logical(w[1])
		c[3] = 0
		return v.checkGroup(w, data)
	case GpuOpDispatch, GpuOpDispatchIndirect:
		if v.pass != GpuOpBeginComputePass {
			return fmt.Errorf("dispatch outside compute pass")
		}
		return v.work(op, w, c)
	}
	if v.pass != GpuOpBeginRenderPass {
		return fmt.Errorf("unexpected compute command")
	}
	switch op {
	case GpuOpSetVertexBuffer:
		if w[3]%4 != 0 || !v.buffer(w[1], GpuUsageVertex, w[2], w[3], 4) {
			return fmt.Errorf("invalid vertex buffer")
		}
		v.vertices[w[0]] = w[3]
		c[1] = v.logical(w[1])
	case GpuOpSetIndexBuffer:
		if w[1] > 1 {
			return fmt.Errorf("invalid index format")
		}
		stride := uint32(2) << w[1]
		if w[3]%stride != 0 || !v.buffer(w[0], GpuUsageIndex, w[2], w[3], stride) {
			return fmt.Errorf("invalid index buffer")
		}
		v.indexed = true
		v.indexCount = w[3] / stride
		c[0] = v.logical(w[0])
	case GpuOpDraw, GpuOpDrawIndexed, GpuOpDrawIndirect, GpuOpDrawIndexedIndirect:
		return v.work(op, w, c)
	case GpuOpSetViewport:
		var a [6]float64
		for i, x := range w {
			if !finiteGPU(x) {
				return fmt.Errorf("non-finite viewport")
			}
			a[i] = float64(math.Float32frombits(x))
		}
		if a[0] < 0 || a[1] < 0 || a[2] < 0 || a[3] < 0 || a[0]+a[2] > float64(v.width) || a[1]+a[3] > float64(v.height) || a[4] < 0 || a[5] > 1 || a[4] > a[5] {
			return fmt.Errorf("invalid viewport")
		}
	case GpuOpSetScissor:
		if !inGPU(w[0], w[2], v.width) || !inGPU(w[1], w[3], v.height) {
			return fmt.Errorf("invalid scissor")
		}
	case GpuOpSetStencilReference:
	default:
		return fmt.Errorf("unexpected render command")
	}
	return nil
}

func (v *gpuValidation) validate() error {
	if uint64(len(v.m.uploads)) > uint64(v.limits.MaxLiveResources) {
		return fmt.Errorf("staged textures exceed resource limit")
	}
	if len(v.m.uploads) != 0 && v.f.Passes == 0 {
		if err := v.validateTextureUploads(); err != nil {
			return err
		}
		// No scheduled passes or barriers run in an upload submission.
		v.edge = len(v.m.edges)
	} else if len(v.m.passes) != int(v.f.Passes) {
		return fmt.Errorf("graph pass count mismatch")
	} else if len(v.m.uploads) != 0 {
		if err := v.requireTextureUploads(); err != nil {
			return err
		}
	}
	v.created = make(map[uint32]*gpuResource)
	v.edgeBuffers = make(map[string]uint32)
	v.ids = make(map[uint32]uint32)
	for _, r := range v.f.Records {
		c := append([]uint32(nil), r.Words...)
		var data []uint32
		upload := r.Opcode == GpuResShader || r.Opcode == GpuOpWriteBuffer || r.Opcode == GpuOpWriteTexture || r.Opcode == GpuOpWriteTextureAsset
		if !upload {
			data = gpuReadWords(r.Data)
		}
		depth := gpuReadWords(r.Depth)
		if err := v.command(r, c, data, depth); err != nil {
			return &ReplayError{v.f.FrameID, r.Offset, r.Opcode, err.Error()}
		}
		v.canonical = leGPU.AppendUint32(v.canonical, r.Opcode)
		v.canonical = append(v.canonical, gpuBytes(c...)...)
		if upload {
			h := sha256.Sum256(r.Data)
			v.canonical = append(v.canonical, h[:]...)
		} else {
			v.canonical = append(v.canonical, gpuBytes(data...)...)
			if r.Opcode == GpuOpBeginRenderPass {
				v.canonical = leGPU.AppendUint32(v.canonical, uint32(len(depth)))
			}
			v.canonical = append(v.canonical, gpuBytes(depth...)...)
		}
	}
	v.f.CommandDigest = ComputeCommandDigest(v.m.Digest, v.canonical)
	return nil
}

// DecodeAndValidateGPUFrameV2 checks a self-contained frame or a batch from a
// staged manifest. It assumes declared textures are present for render frames.
// Replay checks actual residency, batch order, surface and sampler capabilities.
func DecodeAndValidateGPUFrameV2(frame []byte, m *GraphManifest, l DeviceLimits) (*DecodedGPUFrameV2, error) {
	if l == (DeviceLimits{}) {
		l = DefaultDeviceLimits()
	}
	f, err := decodeRecords(frame, m, l, nil)
	if err != nil {
		return nil, err
	}
	if l.MinUniformBufferOffsetAlignment == 0 {
		return nil, fmt.Errorf("zero uniform alignment")
	}
	v := gpuValidation{standalone: true, handleTable: handleTable{}.shadow(), m: m, f: f, limits: l, caps: ReplayCapabilities{DistinctCompareAlways: true}}
	if err := v.validate(); err != nil {
		return nil, err
	}
	return f, nil
}
