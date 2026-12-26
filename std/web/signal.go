package web

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	emitjs "github.com/odvcencio/kuda/emit/js"
)

// GoSX GSXM wire contract constants (exact match with gosx/client/runtime/wasm/{abi,mailbox}.go
// and gosx/client/vm/ops.go, plus kuda/emit/js/cap_bridge.go).
const (
	GSXMMagic          uint32 = 0x4d585347 // "GSXM" little-endian
	GSXMHeaderSize            = 24
	GSXMMailboxVersion uint16 = 1
	GSXMABIVersion     uint32 = 5
	GSXMFlagResponse   uint32 = 1 << 0
	GSXMStatusOK       int32  = 0
	GSXMMaxPayload     uint32 = 64 << 20

	OpcodeHandshake uint16 = 1
	OpcodePing      uint16 = 2
	OpcodePatches   uint16 = 3

	FeatureCore    uint32 = 1 << 0
	FeatureEngine  uint32 = 1 << 1
	FeatureCollab  uint32 = 1 << 2
	FeatureScene3D uint32 = 1 << 3
	FeatureIslands uint32 = 1 << 4
)

// PatchKind matches gosx/client/vm/ops.go PatchKind wire discriminants.
type PatchKind uint8

const (
	PatchSetText        PatchKind = 0
	PatchSetAttr        PatchKind = 1
	PatchRemoveAttr     PatchKind = 2
	PatchCreateElement  PatchKind = 3
	PatchCreateText     PatchKind = 4
	PatchRemoveElement  PatchKind = 5
	PatchReplaceElement PatchKind = 6
	PatchReorder        PatchKind = 7
	PatchSetValue       PatchKind = 8
	PatchSetHTML        PatchKind = 9
	PatchSetDispatch    PatchKind = 10
	PatchRemoveDispatch PatchKind = 11
)

// GSXMHeader is the fixed 24-byte little-endian GoSX mailbox header.
type GSXMHeader struct {
	Magic       uint32
	Version     uint16
	Opcode      uint16
	RequestID   uint32
	PayloadSize uint32
	Status      int32
	Flags       uint32
}

// PatchOp is one DOM mutation matching gosx/client/vm/ops.go.
type PatchOp struct {
	Kind     PatchKind
	Path     string
	Tag      string
	Text     string
	AttrName string
	Children []int
}

// HandshakePayload matches gosx/client/runtime/wasm/mailbox.go Handshake encoding.
type HandshakePayload struct {
	ABIVersion     uint32
	FeatureMask    uint32
	MailboxVersion uint16
	Variant        string
	ManifestHash   string
}

// EncodeGSXMMailbox serializes one complete 24-byte-prefixed GSXM frame.
func EncodeGSXMMailbox(opcode uint16, requestID uint32, status int32, flags uint32, payload []byte) ([]byte, error) {
	if uint64(len(payload)) > uint64(GSXMMaxPayload) {
		return nil, fmt.Errorf("web: GSXM payload too large: %d", len(payload))
	}
	out := make([]byte, GSXMHeaderSize+len(payload))
	binary.LittleEndian.PutUint32(out[0:4], GSXMMagic)
	binary.LittleEndian.PutUint16(out[4:6], GSXMMailboxVersion)
	binary.LittleEndian.PutUint16(out[6:8], opcode)
	binary.LittleEndian.PutUint32(out[8:12], requestID)
	binary.LittleEndian.PutUint32(out[12:16], uint32(len(payload)))
	binary.LittleEndian.PutUint32(out[16:20], uint32(status))
	binary.LittleEndian.PutUint32(out[20:24], flags)
	copy(out[GSXMHeaderSize:], payload)
	return out, nil
}

// DecodeGSXMHeader validates and splits a 24-byte GSXM mailbox frame.
func DecodeGSXMHeader(data []byte) (GSXMHeader, []byte, error) {
	if len(data) < GSXMHeaderSize {
		return GSXMHeader{}, nil, errors.New("web: GSXM mailbox shorter than 24 bytes")
	}
	hdr := GSXMHeader{
		Magic:       binary.LittleEndian.Uint32(data[0:4]),
		Version:     binary.LittleEndian.Uint16(data[4:6]),
		Opcode:      binary.LittleEndian.Uint16(data[6:8]),
		RequestID:   binary.LittleEndian.Uint32(data[8:12]),
		PayloadSize: binary.LittleEndian.Uint32(data[12:16]),
		Status:      int32(binary.LittleEndian.Uint32(data[16:20])),
		Flags:       binary.LittleEndian.Uint32(data[20:24]),
	}
	if hdr.Magic != GSXMMagic {
		return GSXMHeader{}, nil, fmt.Errorf("web: invalid GSXM magic 0x%x", hdr.Magic)
	}
	if hdr.Version != GSXMMailboxVersion {
		return GSXMHeader{}, nil, fmt.Errorf("web: unsupported GSXM mailbox version %d", hdr.Version)
	}
	if hdr.PayloadSize > GSXMMaxPayload || uint64(GSXMHeaderSize)+uint64(hdr.PayloadSize) != uint64(len(data)) {
		return GSXMHeader{}, nil, fmt.Errorf("web: GSXM payload length mismatch: hdr=%d total=%d", hdr.PayloadSize, len(data))
	}
	return hdr, data[GSXMHeaderSize:], nil
}

// EncodeHandshakeMailbox encodes an ABIVersion=5 GSXM Handshake frame.
func EncodeHandshakeMailbox(requestID uint32, hs HandshakePayload) ([]byte, error) {
	if hs.ABIVersion == 0 {
		hs.ABIVersion = GSXMABIVersion
	}
	if hs.MailboxVersion == 0 {
		hs.MailboxVersion = GSXMMailboxVersion
	}
	if hs.FeatureMask == 0 {
		hs.FeatureMask = FeatureCore | FeatureIslands
	}
	if hs.Variant == "" {
		hs.Variant = "core"
	}
	var p []byte
	p = binary.LittleEndian.AppendUint32(p, hs.ABIVersion)
	p = binary.LittleEndian.AppendUint32(p, hs.FeatureMask)
	p = binary.LittleEndian.AppendUint16(p, hs.MailboxVersion)
	p = appendLenStr(p, hs.Variant)
	p = appendLenStr(p, hs.ManifestHash)
	return EncodeGSXMMailbox(OpcodeHandshake, requestID, GSXMStatusOK, 0, p)
}

// EncodePingMailbox encodes a GSXM Ping frame.
func EncodePingMailbox(requestID uint32) ([]byte, error) {
	return EncodeGSXMMailbox(OpcodePing, requestID, GSXMStatusOK, 0, nil)
}

// EncodePatchMailbox encodes an island patch batch as a 24-byte-prefixed GSXM frame.
func EncodePatchMailbox(islandID string, requestID uint32, patches []PatchOp) ([]byte, error) {
	var p []byte
	p = appendLenStr(p, islandID)
	p = binary.LittleEndian.AppendUint32(p, uint32(len(patches)))
	for i := range patches {
		op := &patches[i]
		p = append(p, byte(op.Kind))
		p = appendLenStr(p, op.Path)
		p = appendLenStr(p, op.Tag)
		p = appendLenStr(p, op.Text)
		p = appendLenStr(p, op.AttrName)
		p = binary.LittleEndian.AppendUint32(p, uint32(len(op.Children)))
		for _, ch := range op.Children {
			p = binary.LittleEndian.AppendUint32(p, uint32(int32(ch)))
		}
	}
	return EncodeGSXMMailbox(OpcodePatches, requestID, GSXMStatusOK, GSXMFlagResponse, p)
}

// DecodePatchMailbox validates and decodes a GSXM OpcodePatches frame.
func DecodePatchMailbox(data []byte) (GSXMHeader, string, []PatchOp, error) {
	hdr, payload, err := DecodeGSXMHeader(data)
	if err != nil {
		return GSXMHeader{}, "", nil, err
	}
	if hdr.Opcode != OpcodePatches {
		return GSXMHeader{}, "", nil, fmt.Errorf("web: expected OpcodePatches (3), got %d", hdr.Opcode)
	}
	r := &gsxmReader{b: payload}
	islandID, err := r.str()
	if err != nil {
		return GSXMHeader{}, "", nil, err
	}
	cnt, err := r.u32()
	if err != nil {
		return GSXMHeader{}, "", nil, err
	}
	const minPatch = 1 + 4*4 + 4
	if uint64(cnt) > uint64(len(r.b)-r.pos)/minPatch {
		return GSXMHeader{}, "", nil, fmt.Errorf("web: patch count %d exceeds remaining bytes", cnt)
	}
	ops := make([]PatchOp, cnt)
	for i := range ops {
		kind, err := r.u8()
		if err != nil {
			return GSXMHeader{}, "", nil, err
		}
		path, err := r.str()
		if err != nil {
			return GSXMHeader{}, "", nil, err
		}
		tag, err := r.str()
		if err != nil {
			return GSXMHeader{}, "", nil, err
		}
		text, err := r.str()
		if err != nil {
			return GSXMHeader{}, "", nil, err
		}
		attr, err := r.str()
		if err != nil {
			return GSXMHeader{}, "", nil, err
		}
		cc, err := r.u32()
		if err != nil {
			return GSXMHeader{}, "", nil, err
		}
		if uint64(cc) > uint64(len(r.b)-r.pos)/4 {
			return GSXMHeader{}, "", nil, fmt.Errorf("web: child count %d exceeds remaining bytes", cc)
		}
		kids := make([]int, cc)
		for j := range kids {
			v, err := r.u32()
			if err != nil {
				return GSXMHeader{}, "", nil, err
			}
			kids[j] = int(int32(v))
		}
		ops[i] = PatchOp{Kind: PatchKind(kind), Path: path, Tag: tag, Text: text, AttrName: attr, Children: kids}
	}
	if r.pos != len(r.b) {
		return GSXMHeader{}, "", nil, fmt.Errorf("web: GSXM patch payload has %d trailing bytes", len(r.b)-r.pos)
	}
	return hdr, islandID, ops, nil
}

// BinaryDOMOp encodes one 4-byte word-aligned command matching emit/js cap_bridge.go.
type BinaryDOMOp struct {
	Opcode    uint8 // emitjs.DomOpSetText .. DomOpAddListener
	NodeKind  uint8 // emitjs.DomNodeHTML/SVG/Text (for InsertNode)
	EventCode uint8 // 1..8 (for AddListener)
	Flags     uint16
	TargetFid uint32
	SlotFid   uint32
	BeforeFid uint32
	HandlerID uint32
	Key       string
	Value     string
}

// EncodeBinaryDOMStream serializes ops into a 4-byte-aligned command stream plus
// its trailing UTF-8 string pool, returning (fullBytes, cmdByteLen, err).
// Callers write fullBytes into linear memory at baseAddr and pass cmdByteLen as
// streamLen to `p9_dom.write(fid, baseAddr, cmdByteLen)`.
func EncodeBinaryDOMStream(ops []BinaryDOMOp, baseAddr uint32) ([]byte, int, error) {
	// First compute fixed command word area size so string offsets are exact.
	wordBytes := 0
	for _, op := range ops {
		switch op.Opcode {
		case emitjs.DomOpSetText:
			wordBytes += 12
		case emitjs.DomOpSetAttr:
			wordBytes += 16
		case emitjs.DomOpRemoveAttr:
			wordBytes += 12
		case emitjs.DomOpInsertNode:
			wordBytes += 20
		case emitjs.DomOpRemoveNode:
			wordBytes += 8
		case emitjs.DomOpAddListener:
			wordBytes += 12
		default:
			return nil, 0, fmt.Errorf("web: unknown binary DOM opcode %d", op.Opcode)
		}
	}
	var strPool []byte
	addStr := func(s string) (uint32, uint32) {
		if len(s) == 0 {
			return 0, 0
		}
		off := baseAddr + uint32(wordBytes+len(strPool))
		strPool = append(strPool, s...)
		return off, uint32(len(s))
	}
	out := make([]byte, 0, wordBytes+len(strPool)+64)
	for _, op := range ops {
		switch op.Opcode {
		case emitjs.DomOpSetText:
			ptr, n := addStr(op.Value)
			w0 := uint32(op.Opcode) | (n << 16)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, op.TargetFid)
			out = binary.LittleEndian.AppendUint32(out, ptr)
		case emitjs.DomOpSetAttr:
			kp, kn := addStr(op.Key)
			vp, vn := addStr(op.Value)
			w0 := uint32(op.Opcode) | ((kn & 0xff) << 8) | (vn << 16)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, op.TargetFid)
			out = binary.LittleEndian.AppendUint32(out, kp)
			out = binary.LittleEndian.AppendUint32(out, vp)
		case emitjs.DomOpRemoveAttr:
			kp, kn := addStr(op.Key)
			w0 := uint32(op.Opcode) | ((kn & 0xff) << 8)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, op.TargetFid)
			out = binary.LittleEndian.AppendUint32(out, kp)
		case emitjs.DomOpInsertNode:
			lp, ln := addStr(op.Value)
			w0 := uint32(op.Opcode) | (uint32(op.NodeKind) << 8) | (ln << 16)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, op.TargetFid)
			out = binary.LittleEndian.AppendUint32(out, op.SlotFid)
			out = binary.LittleEndian.AppendUint32(out, op.BeforeFid)
			out = binary.LittleEndian.AppendUint32(out, lp)
		case emitjs.DomOpRemoveNode:
			out = binary.LittleEndian.AppendUint32(out, uint32(op.Opcode))
			out = binary.LittleEndian.AppendUint32(out, op.TargetFid)
		case emitjs.DomOpAddListener:
			w0 := uint32(op.Opcode) | (uint32(op.EventCode) << 8) | (uint32(op.Flags) << 16)
			out = binary.LittleEndian.AppendUint32(out, w0)
			out = binary.LittleEndian.AppendUint32(out, op.TargetFid)
			out = binary.LittleEndian.AppendUint32(out, op.HandlerID)
		}
	}
	out = append(out, strPool...)
	return out, wordBytes, nil
}

func appendLenStr(dst []byte, s string) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

type gsxmReader struct {
	b   []byte
	pos int
}

func (r *gsxmReader) u8() (byte, error) {
	if r.pos+1 > len(r.b) {
		return 0, errors.New("web: truncated GSXM byte")
	}
	v := r.b[r.pos]
	r.pos++
	return v, nil
}

func (r *gsxmReader) u32() (uint32, error) {
	if r.pos+4 > len(r.b) {
		return 0, errors.New("web: truncated GSXM u32")
	}
	v := binary.LittleEndian.Uint32(r.b[r.pos : r.pos+4])
	r.pos += 4
	return v, nil
}

func (r *gsxmReader) str() (string, error) {
	n, err := r.u32()
	if err != nil {
		return "", err
	}
	if uint64(n) > uint64(len(r.b)-r.pos) {
		return "", errors.New("web: truncated GSXM string")
	}
	s := string(r.b[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return s, nil
}

// ── Fine-Grained Reactive Signal / Computed / Effect Graph ───────────────────

// ReadSignal exposes read-only reactive access.
type ReadSignal[T any] interface {
	Get() T
	Peek() T
}

type depNode struct {
	id          uint64
	isEffect    bool
	dirty       bool
	disposed    bool
	deps        map[*depNode]struct{}
	subs        map[*depNode]struct{}
	onInvalidate func()
}

// Runtime owns a reactive dependency graph and deterministically batches DOM
// patch mutations into GoSX 24-byte GSXM OpcodePatches mailbox frames.
type Runtime struct {
	mu           sync.Mutex
	nextID       uint64
	nextReqID    uint32
	batchDepth   int
	flushing     bool
	activeStack  []*depNode
	dirtyEffects []*depNode
	inQueue      map[uint64]bool
	pendingByIsl map[string][]PatchOp
	islandOrder  []string
	onFrame      func(islandID string, frame []byte)
	frames       [][]byte
}

// NewRuntime creates a deterministic reactive signal runtime.
func NewRuntime(onFrame ...func(islandID string, frame []byte)) *Runtime {
	rt := &Runtime{
		inQueue:      make(map[uint64]bool),
		pendingByIsl: make(map[string][]PatchOp),
	}
	if len(onFrame) > 0 {
		rt.onFrame = onFrame[0]
	}
	return rt
}

func (rt *Runtime) newNode(isEffect bool, onInv func()) *depNode {
	rt.mu.Lock()
	rt.nextID++
	id := rt.nextID
	rt.mu.Unlock()
	return &depNode{
		id:           id,
		isEffect:     isEffect,
		deps:         make(map[*depNode]struct{}),
		subs:         make(map[*depNode]struct{}),
		onInvalidate: onInv,
	}
}

func (rt *Runtime) track(src *depNode) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if len(rt.activeStack) == 0 {
		return
	}
	sub := rt.activeStack[len(rt.activeStack)-1]
	if sub.disposed {
		return
	}
	src.subs[sub] = struct{}{}
	sub.deps[src] = struct{}{}
}

func (rt *Runtime) detachDeps(sub *depNode) {
	for d := range sub.deps {
		delete(d.subs, sub)
		delete(sub.deps, d)
	}
}

func (rt *Runtime) notify(src *depNode) {
	rt.mu.Lock()
	subs := make([]*depNode, 0, len(src.subs))
	for s := range src.subs {
		subs = append(subs, s)
	}
	rt.mu.Unlock()

	// Sort deterministically by registration id.
	for i := 1; i < len(subs); i++ {
		cur := subs[i]
		j := i - 1
		for j >= 0 && subs[j].id > cur.id {
			subs[j+1] = subs[j]
			j--
		}
		subs[j+1] = cur
	}

	for _, s := range subs {
		if s.disposed {
			continue
		}
		if s.isEffect {
			rt.mu.Lock()
			if !rt.inQueue[s.id] {
				rt.inQueue[s.id] = true
				rt.dirtyEffects = append(rt.dirtyEffects, s)
			}
			rt.mu.Unlock()
		} else {
			rt.mu.Lock()
			s.dirty = true
			rt.mu.Unlock()
			rt.notify(s)
		}
	}
	rt.mu.Lock()
	doFlush := rt.batchDepth == 0 && !rt.flushing
	rt.mu.Unlock()
	if doFlush {
		rt.flush()
	}
}

// Batch coalesces all signal updates executed inside fn into a single
// deterministic effect run and GSXM patch-frame flush.
func (rt *Runtime) Batch(fn func()) {
	rt.mu.Lock()
	rt.batchDepth++
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.batchDepth--
		doFlush := rt.batchDepth == 0
		rt.mu.Unlock()
		if doFlush {
			rt.flush()
		}
	}()
	fn()
}

// EmitPatch enqueues one DOM patch op for islandID; flushed immediately when
// outside a Batch, or coalesced into one GSXM frame at the end of Batch.
func (rt *Runtime) EmitPatch(islandID string, op PatchOp) {
	rt.mu.Lock()
	if _, exists := rt.pendingByIsl[islandID]; !exists {
		rt.islandOrder = append(rt.islandOrder, islandID)
	}
	rt.pendingByIsl[islandID] = append(rt.pendingByIsl[islandID], op)
	shouldFlush := rt.batchDepth == 0 && !rt.flushing && len(rt.dirtyEffects) == 0
	rt.mu.Unlock()
	if shouldFlush {
		rt.flushPatches()
	}
}

// DrainFrames returns and clears all encoded GSXM frames produced since the last drain.
func (rt *Runtime) DrainFrames() [][]byte {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := rt.frames
	rt.frames = nil
	return out
}

func (rt *Runtime) flush() {
	rt.mu.Lock()
	if rt.flushing {
		rt.mu.Unlock()
		return
	}
	rt.flushing = true
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.flushing = false
		rt.mu.Unlock()
	}()
	for {
		rt.mu.Lock()
		if len(rt.dirtyEffects) == 0 {
			rt.mu.Unlock()
			break
		}
		batch := rt.dirtyEffects
		rt.dirtyEffects = nil
		for _, ef := range batch {
			delete(rt.inQueue, ef.id)
		}
		rt.mu.Unlock()
		for _, ef := range batch {
			if !ef.disposed && ef.onInvalidate != nil {
				ef.onInvalidate()
			}
		}
	}
	rt.flushPatches()
}

func (rt *Runtime) flushPatches() {
	rt.mu.Lock()
	if len(rt.islandOrder) == 0 {
		rt.mu.Unlock()
		return
	}
	order := rt.islandOrder
	byIsl := rt.pendingByIsl
	rt.islandOrder = nil
	rt.pendingByIsl = make(map[string][]PatchOp)
	cb := rt.onFrame
	rt.mu.Unlock()

	for _, isl := range order {
		ops := byIsl[isl]
		if len(ops) == 0 {
			continue
		}
		rt.mu.Lock()
		rt.nextReqID++
		reqID := rt.nextReqID
		rt.mu.Unlock()
		frame, err := EncodePatchMailbox(isl, reqID, ops)
		if err != nil {
			continue
		}
		rt.mu.Lock()
		rt.frames = append(rt.frames, frame)
		rt.mu.Unlock()
		if cb != nil {
			cb(isl, frame)
		}
	}
}

// Signal holds reactive mutable state.
type Signal[T comparable] struct {
	rt   *Runtime
	node *depNode
	val  T
}

// NewSignal registers a new signal initialized to initial.
func NewSignal[T comparable](rt *Runtime, initial T) *Signal[T] {
	return &Signal[T]{
		rt:   rt,
		node: rt.newNode(false, nil),
		val:  initial,
	}
}

// Get reads the value and subscribes the currently running Computed/Effect.
func (s *Signal[T]) Get() T {
	s.rt.track(s.node)
	s.rt.mu.Lock()
	v := s.val
	s.rt.mu.Unlock()
	return v
}

// Peek reads the value without creating a reactive dependency.
func (s *Signal[T]) Peek() T {
	s.rt.mu.Lock()
	v := s.val
	s.rt.mu.Unlock()
	return v
}

// Set replaces the value and notifies subscribers only when the value changed.
func (s *Signal[T]) Set(v T) {
	s.rt.mu.Lock()
	changed := s.val != v
	if changed {
		s.val = v
	}
	s.rt.mu.Unlock()
	if changed {
		s.rt.notify(s.node)
	}
}

// Update transforms the current value functionally.
func (s *Signal[T]) Update(fn func(T) T) {
	s.Set(fn(s.Peek()))
}

// Computed caches a lazily recomputed derived value.
type Computed[T comparable] struct {
	rt   *Runtime
	node *depNode
	fn   func() T
	val  T
	init bool
}

// NewComputed defines a derived signal whose dependencies are tracked dynamically.
func NewComputed[T comparable](rt *Runtime, fn func() T) *Computed[T] {
	n := rt.newNode(false, nil)
	n.dirty = true
	return &Computed[T]{rt: rt, node: n, fn: fn}
}

// Get recomputes only when dirty and subscribes the caller.
func (c *Computed[T]) Get() T {
	c.rt.track(c.node)
	c.rt.mu.Lock()
	need := !c.init || c.node.dirty
	c.rt.mu.Unlock()
	if need {
		c.recompute()
	}
	c.rt.mu.Lock()
	v := c.val
	c.rt.mu.Unlock()
	return v
}

// Peek reads the computed value without subscribing the caller.
func (c *Computed[T]) Peek() T {
	c.rt.mu.Lock()
	need := !c.init || c.node.dirty
	c.rt.mu.Unlock()
	if need {
		c.recompute()
	}
	c.rt.mu.Lock()
	v := c.val
	c.rt.mu.Unlock()
	return v
}

func (c *Computed[T]) recompute() {
	c.rt.mu.Lock()
	c.rt.detachDeps(c.node)
	c.rt.activeStack = append(c.rt.activeStack, c.node)
	c.rt.mu.Unlock()

	val := c.fn()

	c.rt.mu.Lock()
	c.rt.activeStack = c.rt.activeStack[:len(c.rt.activeStack)-1]
	c.val = val
	c.init = true
	c.node.dirty = false
	c.rt.mu.Unlock()
}

// Effect runs fn immediately and re-runs whenever any tracked signal changes.
// Call the returned disposer to unsubscribe cleanly.
func (rt *Runtime) Effect(fn func()) (dispose func()) {
	var node *depNode
	run := func() {
		rt.mu.Lock()
		if node.disposed {
			rt.mu.Unlock()
			return
		}
		rt.detachDeps(node)
		rt.activeStack = append(rt.activeStack, node)
		rt.mu.Unlock()

		fn()

		rt.mu.Lock()
		rt.activeStack = rt.activeStack[:len(rt.activeStack)-1]
		rt.mu.Unlock()
	}
	node = rt.newNode(true, run)
	run()
	return func() {
		rt.mu.Lock()
		node.disposed = true
		rt.detachDeps(node)
		rt.mu.Unlock()
	}
}

// BindText reactively binds sig to PatchSetText on islandID/path.
func BindText(rt *Runtime, islandID, path string, sig ReadSignal[string]) func() {
	return rt.Effect(func() {
		rt.EmitPatch(islandID, PatchOp{
			Kind: PatchSetText,
			Path: path,
			Text: sig.Get(),
		})
	})
}

// BindAttr reactively binds sig to PatchSetAttr (or PatchRemoveAttr when empty).
func BindAttr(rt *Runtime, islandID, path, attrName string, sig ReadSignal[string]) func() {
	return rt.Effect(func() {
		val := sig.Get()
		if val == "" {
			rt.EmitPatch(islandID, PatchOp{Kind: PatchRemoveAttr, Path: path, AttrName: attrName})
			return
		}
		rt.EmitPatch(islandID, PatchOp{Kind: PatchSetAttr, Path: path, AttrName: attrName, Text: val})
	})
}

// BindInsertNode emits a PatchCreateElement (INSERT_NODE) mutation on islandID/parentPath.
func BindInsertNode(rt *Runtime, islandID, parentPath, tag, text string) {
	rt.EmitPatch(islandID, PatchOp{Kind: PatchCreateElement, Path: parentPath, Tag: tag, Text: text})
}

// BindRemoveNode emits a PatchRemoveElement (REMOVE_NODE) mutation on islandID/path.
func BindRemoveNode(rt *Runtime, islandID, path string) {
	rt.EmitPatch(islandID, PatchOp{Kind: PatchRemoveElement, Path: path})
}

// BindListener emits a PatchSetDispatch (ADD_LISTENER) mutation on islandID/path.
func BindListener(rt *Runtime, islandID, path, eventName, handlerID string) {
	rt.EmitPatch(islandID, PatchOp{Kind: PatchSetDispatch, Path: path, AttrName: eventName, Text: handlerID})
}
