package gfx3d

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
)

// PassKind classifies a node in a multi-pass FrameGraph DAG.
type PassKind string

const (
	PassCompute         PassKind = "compute"
	PassGatherFragment  PassKind = "gather-fragment"
	PassCPUSimdFallback PassKind = "cpu-wasm32-simd128"
	PassRender          PassKind = "render"
)

// BufferDesc declares a named buffer resource inside a FrameGraph.
type BufferDesc struct {
	Name      string `json:"name"`
	SizeBytes uint64 `json:"size_bytes"`
	External  bool   `json:"external,omitempty"` // external buffers cannot be aliased away
}

// PassDesc declares one compute or render pass and its buffer read/write edges.
type PassDesc struct {
	Name   string           `json:"name"`
	Kind   PassKind         `json:"kind"`
	Reads  []string         `json:"reads,omitempty"`
	Writes []string         `json:"writes,omitempty"`
	Kernel *ComputeKernelIR `json:"kernel,omitempty"` // optional Elio gather check for compute passes
	Shader string           `json:"shader,omitempty"` // optional sealed shader artifact hash
}

// AliasSlot represents one physical GPU buffer slot shared by non-overlapping transient buffers.
type AliasSlot struct {
	SlotID    int      `json:"slot_id"`
	SizeBytes uint64   `json:"size_bytes"`
	Members   []string `json:"members"`
}

// BufferLifetime records the topological pass interval [FirstPass, LastPass] for a resource.
type BufferLifetime struct {
	Name      string `json:"name"`
	FirstPass int    `json:"first_pass"`
	LastPass  int    `json:"last_pass"`
	SizeBytes uint64 `json:"size_bytes"`
	SlotID    int    `json:"slot_id"` // -1 for External buffers
}

// CompiledPass is one topologically scheduled pass with resolved backend routing.
type CompiledPass struct {
	Order           int           `json:"order"`
	Name            string        `json:"name"`
	Kind            PassKind      `json:"kind"`
	ResolvedBackend string        `json:"resolved_backend"`
	Reads           []string      `json:"reads,omitempty"`
	Writes          []string      `json:"writes,omitempty"`
	Gather          *GatherLayout `json:"gather,omitempty"`
	ShaderHash      string        `json:"shader_hash,omitempty"`
}

// CompiledGraph is a validated, topologically sorted, memory-aliased, SHA-256 sealed FrameGraph.
type CompiledGraph struct {
	Name                 string           `json:"name"`
	TargetWebGL2         bool             `json:"target_webgl2"`
	Passes               []CompiledPass   `json:"passes"`
	Lifetimes            []BufferLifetime `json:"lifetimes"`
	AliasSlots           []AliasSlot      `json:"alias_slots"`
	UnaliasedBytes       uint64           `json:"unaliased_bytes"`
	AliasedBytes         uint64           `json:"aliased_bytes"`
	SavedBytes           uint64           `json:"saved_bytes"`
	SealedArtifactDigest string           `json:"sealed_artifact_digest"`
}

// FrameGraph builds a multi-pass compute -> raster DAG (inspired by elio/graph).
type FrameGraph struct {
	name    string
	buffers []BufferDesc
	bufByID map[string]BufferDesc
	passes  []PassDesc
}

// NewFrameGraph starts a new FrameGraph DAG builder.
func NewFrameGraph(name string) *FrameGraph {
	return &FrameGraph{
		name:    name,
		bufByID: make(map[string]BufferDesc),
	}
}

// AddBuffer registers a transient or external buffer resource.
func (fg *FrameGraph) AddBuffer(b BufferDesc) error {
	if b.Name == "" {
		return fmt.Errorf("framegraph %s: empty buffer name", fg.name)
	}
	if _, dup := fg.bufByID[b.Name]; dup {
		return fmt.Errorf("framegraph %s: duplicate buffer %q", fg.name, b.Name)
	}
	fg.buffers = append(fg.buffers, b)
	fg.bufByID[b.Name] = b
	return nil
}

// AddPass appends a compute or render pass to the graph.
func (fg *FrameGraph) AddPass(p PassDesc) error {
	if p.Name == "" {
		return fmt.Errorf("framegraph %s: empty pass name", fg.name)
	}
	for _, r := range p.Reads {
		if _, ok := fg.bufByID[r]; !ok {
			return fmt.Errorf("framegraph %s: pass %q reads unknown buffer %q", fg.name, p.Name, r)
		}
	}
	for _, w := range p.Writes {
		if _, ok := fg.bufByID[w]; !ok {
			return fmt.Errorf("framegraph %s: pass %q writes unknown buffer %q", fg.name, p.Name, w)
		}
	}
	fg.passes = append(fg.passes, p)
	return nil
}

// Compile validates acyclicity, topologically sorts passes via producer->consumer buffer edges,
// routes compute passes on WebGL2 through CheckGather (falling back to wasm32+simd128 / ftlc -O3),
// aliases non-overlapping transient buffers, and seals the graph with SHA-256.
func (fg *FrameGraph) Compile(targetWebGL2 bool) (*CompiledGraph, error) {
	n := len(fg.passes)
	producer := make(map[string]int)
	adj := make([][]int, n)
	indeg := make([]int, n)

	// Two-pass edge construction so passes may be registered in any order:
	// pass 1 maps each written buffer to its producer; pass 2 adds producer -> consumer edges.
	for i, p := range fg.passes {
		for _, w := range p.Writes {
			producer[w] = i
		}
	}
	seenEdge := make(map[[2]int]bool)
	for i, p := range fg.passes {
		for _, r := range p.Reads {
			if src, ok := producer[r]; ok && src != i {
				edge := [2]int{src, i}
				if !seenEdge[edge] {
					seenEdge[edge] = true
					adj[src] = append(adj[src], i)
					indeg[i]++
				}
			}
		}
	}

	// Deterministic Kahn topological sort.
	var queue []int
	for i := 0; i < n; i++ {
		if indeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	var order []int
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		order = append(order, u)
		for _, v := range adj[u] {
			indeg[v]--
			if indeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}
	if len(order) != n {
		return nil, fmt.Errorf("framegraph %s: cycle detected across passes", fg.name)
	}

	cg := &CompiledGraph{
		Name:         fg.name,
		TargetWebGL2: targetWebGL2,
		Passes:       make([]CompiledPass, 0, n),
	}

	ltMap := make(map[string]*BufferLifetime, len(fg.buffers))
	for _, b := range fg.buffers {
		ltMap[b.Name] = &BufferLifetime{Name: b.Name, FirstPass: -1, LastPass: -1, SizeBytes: b.SizeBytes, SlotID: -1}
		if !b.External {
			cg.UnaliasedBytes += b.SizeBytes
		}
	}

	for pos, idx := range order {
		p := fg.passes[idx]
		cp := CompiledPass{
			Order:           pos,
			Name:            p.Name,
			Kind:            p.Kind,
			ResolvedBackend: "webgpu-native",
			Reads:           append([]string(nil), p.Reads...),
			Writes:          append([]string(nil), p.Writes...),
			ShaderHash:      p.Shader,
		}
		if p.Kind == PassCompute && targetWebGL2 && p.Kernel != nil {
			gl := LowerGatherKernel(*p.Kernel)
			cp.Gather = &gl
			if gl.Qualifies {
				cp.Kind = PassGatherFragment
				cp.ResolvedBackend = gl.Backend
				cp.ShaderHash = gl.SHA256
			} else {
				cp.Kind = PassCPUSimdFallback
				cp.ResolvedBackend = gl.Backend
			}
		} else if p.Kind == PassRender && targetWebGL2 {
			cp.ResolvedBackend = "webgl2-raster"
		}
		cg.Passes = append(cg.Passes, cp)

		touch := func(name string) {
			lt := ltMap[name]
			if lt.FirstPass < 0 || pos < lt.FirstPass {
				lt.FirstPass = pos
			}
			if pos > lt.LastPass {
				lt.LastPass = pos
			}
		}
		for _, r := range p.Reads {
			touch(r)
		}
		for _, w := range p.Writes {
			touch(w)
		}
	}

	// Greedy interval coloring for transient buffers (disjoint [FirstPass, LastPass] share one slot).
	// Strictly non-overlapping: a buffer starting at pass T may reuse a slot whose previous occupant
	// ended strictly before T (`slotEnd < lt.FirstPass`).
	var transients []*BufferLifetime
	for _, b := range fg.buffers {
		lt := ltMap[b.Name]
		cg.Lifetimes = append(cg.Lifetimes, *lt)
		if !b.External && lt.FirstPass >= 0 {
			transients = append(transients, lt)
		}
	}
	sort.Slice(transients, func(i, j int) bool {
		if transients[i].FirstPass != transients[j].FirstPass {
			return transients[i].FirstPass < transients[j].FirstPass
		}
		return transients[i].SizeBytes > transients[j].SizeBytes
	})

	type activeSlot struct {
		slotID int
		end    int
		size   uint64
	}
	var slotEnds []activeSlot
	for _, lt := range transients {
		chosen := -1
		for i := range slotEnds {
			if slotEnds[i].end < lt.FirstPass {
				chosen = i
				break
			}
		}
		if chosen < 0 {
			id := len(cg.AliasSlots)
			cg.AliasSlots = append(cg.AliasSlots, AliasSlot{SlotID: id, SizeBytes: lt.SizeBytes, Members: []string{lt.Name}})
			slotEnds = append(slotEnds, activeSlot{slotID: id, end: lt.LastPass, size: lt.SizeBytes})
			lt.SlotID = id
		} else {
			sl := &slotEnds[chosen]
			sl.end = lt.LastPass
			if lt.SizeBytes > sl.size {
				sl.size = lt.SizeBytes
				cg.AliasSlots[sl.slotID].SizeBytes = lt.SizeBytes
			}
			cg.AliasSlots[sl.slotID].Members = append(cg.AliasSlots[sl.slotID].Members, lt.Name)
			lt.SlotID = sl.slotID
		}
	}
	// Sync resolved SlotIDs back into cg.Lifetimes.
	for i := range cg.Lifetimes {
		if lt, ok := ltMap[cg.Lifetimes[i].Name]; ok {
			cg.Lifetimes[i].SlotID = lt.SlotID
		}
	}
	for _, sl := range cg.AliasSlots {
		cg.AliasedBytes += sl.SizeBytes
	}
	if cg.UnaliasedBytes >= cg.AliasedBytes {
		cg.SavedBytes = cg.UnaliasedBytes - cg.AliasedBytes
	}

	h := sha256.New()
	fmt.Fprintf(h, "%s|webgl2=%v|aliased=%d|", cg.Name, cg.TargetWebGL2, cg.AliasedBytes)
	for _, p := range cg.Passes {
		fmt.Fprintf(h, "%d:%s:%s:%s:%s;", p.Order, p.Name, p.Kind, p.ResolvedBackend, p.ShaderHash)
	}
	cg.SealedArtifactDigest = hex.EncodeToString(h.Sum(nil))
	return cg, nil
}

type ApprovedShaderArtifact struct {
	ID     uint32
	SHA256 [32]byte
}

type BindingSize struct{ Group, Binding, Size uint32 }

type PipelineDescriptor struct {
	ID, Kind, SampleCount                    uint32
	VertexEntry, FragmentEntry, ComputeEntry string
	VertexStrides, ColorFormats              []uint32
	DepthFormat                              uint32
	MinBindingSizes                          []BindingSize
	WebGPU                                   *WebGPUState
}

type ManifestOptions struct {
	Shaders   []ApprovedShaderArtifact
	Pipelines []PipelineDescriptor
}

type graphEdge struct {
	src, dst uint32
	name     string
}

// GraphManifest owns the canonical bytes and independent copies of approved descriptors.
type GraphManifest struct {
	Digest        [32]byte
	canonical     []byte
	passes        []PassKind
	edges         []graphEdge
	sizes         map[string]uint64
	shaders       map[uint32][32]byte
	pipelines     map[uint32]PipelineDescriptor
	webGPUVersion uint32
	uploads       []TextureUploadV2
	uploadFormats []uint32 // nil for the original all-sRGB KTEX layout
}

func (m *GraphManifest) valid() bool {
	return m != nil && len(m.canonical) > 0 && sha256.Sum256(m.canonical) == m.Digest
}

func (m *GraphManifest) CanonicalBytes() []byte { return append([]byte(nil), m.canonical...) }

func (p PipelineDescriptor) clone() PipelineDescriptor {
	p.VertexStrides = append([]uint32(nil), p.VertexStrides...)
	p.ColorFormats = append([]uint32(nil), p.ColorFormats...)
	p.MinBindingSizes = append([]BindingSize(nil), p.MinBindingSizes...)
	p.WebGPU = p.WebGPU.clone()
	return p
}

// BuildManifest seals the compiled schedule. Wire pass IDs start at one.
func (cg *CompiledGraph) BuildManifest(opts ManifestOptions) (*GraphManifest, error) {
	m := &GraphManifest{shaders: make(map[uint32][32]byte), pipelines: make(map[uint32]PipelineDescriptor)}
	m.sizes = make(map[string]uint64)
	b := []byte("KGFG")
	put := func(v uint32) { b = leGPU.AppendUint32(b, v) }
	count := func(n int) { put(uint32(n)) }
	str := func(s string) { count(len(s)); b = append(b, s...) }
	names := func(a []string) []string { a = append([]string(nil), a...); sort.Strings(a); return a }
	put(2)
	str(cg.Name)
	life := append([]BufferLifetime(nil), cg.Lifetimes...)
	sort.Slice(life, func(i, j int) bool { return life[i].Name < life[j].Name })
	count(len(life))
	for _, l := range life {
		if _, dup := m.sizes[l.Name]; dup || l.Name == "" {
			return nil, fmt.Errorf("invalid resource %q", l.Name)
		}
		m.sizes[l.Name] = l.SizeBytes
		str(l.Name)
		b = leGPU.AppendUint64(b, l.SizeBytes)
	}
	writers := make(map[string]uint32)
	for i, p := range cg.Passes {
		for _, w := range p.Writes {
			if _, ok := m.sizes[w]; !ok {
				return nil, fmt.Errorf("unknown output %q", w)
			}
			if writers[w] != 0 {
				return nil, fmt.Errorf("multiple writers for %q", w)
			}
			writers[w] = uint32(i + 1)
		}
	}
	count(len(cg.Passes))
	for i, p := range cg.Passes {
		if p.Kind != PassRender && p.Kind != PassCompute && p.Kind != PassGatherFragment {
			return nil, fmt.Errorf("unsupported GPU pass %q", p.Name)
		}
		m.passes = append(m.passes, p.Kind)
		str(p.Name)
		str(string(p.Kind))
		str(p.ResolvedBackend)
		str(p.ShaderHash)
		count(len(p.Reads))
		for _, r := range names(p.Reads) {
			if _, ok := m.sizes[r]; !ok || writers[r] > uint32(i+1) {
				return nil, fmt.Errorf("unknown or unscheduled input %q", r)
			}
			str(r)
			if src := writers[r]; src != 0 && src != uint32(i+1) {
				m.edges = append(m.edges, graphEdge{src, uint32(i + 1), r})
			}
		}
		count(len(p.Writes))
		for _, w := range names(p.Writes) {
			str(w)
		}
	}
	count(len(m.edges))
	for _, e := range m.edges {
		put(e.src)
		put(e.dst)
		str(e.name)
		put(GpuAccessWrite)
		put(GpuAccessRead)
	}
	count(len(life))
	for _, l := range life {
		str(l.Name)
		put(uint32(l.FirstPass))
		put(uint32(l.LastPass))
		put(uint32(l.SlotID))
	}
	count(len(cg.AliasSlots))
	for _, a := range cg.AliasSlots {
		put(uint32(a.SlotID))
		b = leGPU.AppendUint64(b, a.SizeBytes)
		count(len(a.Members))
		for _, s := range names(a.Members) {
			str(s)
		}
	}
	shaders := append([]ApprovedShaderArtifact(nil), opts.Shaders...)
	sort.Slice(shaders, func(i, j int) bool { return shaders[i].ID < shaders[j].ID })
	count(len(shaders))
	for _, s := range shaders {
		if _, ok := m.shaders[s.ID]; ok {
			return nil, fmt.Errorf("duplicate shader %d", s.ID)
		}
		m.shaders[s.ID] = s.SHA256
		put(s.ID)
		b = append(b, s.SHA256[:]...)
	}
	pipes := append([]PipelineDescriptor(nil), opts.Pipelines...)
	sort.Slice(pipes, func(i, j int) bool { return pipes[i].ID < pipes[j].ID })
	count(len(pipes))
	var extended []uint32
	for _, p := range pipes {
		if _, ok := m.pipelines[p.ID]; ok || p.Kind > 1 || !validSamples(p.SampleCount) || p.Kind == 1 && p.SampleCount != 1 {
			return nil, fmt.Errorf("invalid pipeline %d", p.ID)
		}
		p = p.clone()
		put(p.ID)
		put(p.Kind)
		put(p.SampleCount)
		str(p.VertexEntry)
		str(p.FragmentEntry)
		str(p.ComputeEntry)
		count(len(p.VertexStrides))
		for _, v := range p.VertexStrides {
			if v == 0 || v%4 != 0 {
				return nil, fmt.Errorf("invalid stride")
			}
			put(v)
		}
		count(len(p.ColorFormats))
		for _, v := range p.ColorFormats {
			if !isColorFormat(v) {
				return nil, fmt.Errorf("invalid color format")
			}
			put(v)
		}
		if p.DepthFormat != 0 && !isDepthFormat(p.DepthFormat) {
			return nil, fmt.Errorf("invalid depth format")
		}
		put(p.DepthFormat)
		sizes := p.MinBindingSizes
		sort.Slice(sizes, func(i, j int) bool {
			if sizes[i].Group != sizes[j].Group {
				return sizes[i].Group < sizes[j].Group
			}
			return sizes[i].Binding < sizes[j].Binding
		})
		count(len(sizes))
		for i, v := range sizes {
			if i > 0 && sizes[i-1].Group == v.Group && sizes[i-1].Binding == v.Binding {
				return nil, fmt.Errorf("duplicate binding")
			}
			put(v.Group)
			put(v.Binding)
			put(v.Size)
		}
		if p.WebGPU != nil {
			if err := p.validateWebGPU(); err != nil {
				return nil, fmt.Errorf("pipeline %d: %w", p.ID, err)
			}
			extended = append(extended, p.ID)
			m.webGPUVersion = max(m.webGPUVersion, p.WebGPU.layoutVersion())
		}
		m.pipelines[p.ID] = p
	}
	// No extension bytes on existing graphs. The versioned suffix follows
	// the same sorted pipeline order as the original KGFG records.
	if len(extended) != 0 {
		b = append(b, "KWGP"...)
		put(m.webGPUVersion)
		count(len(extended))
		for _, id := range extended {
			put(id)
			m.pipelines[id].WebGPU.seal(m.webGPUVersion, put, str)
		}
	}
	m.canonical = b
	m.Digest = sha256.Sum256(b)
	return m, nil
}

// GraphPassOps supplies render attachments and the commands inside one scheduled pass.
// Buffers maps input names to handles for incoming barriers.
type GraphPassOps struct {
	Colors  [][8]uint32
	Depth   *[8]uint32
	Samples uint32
	Buffers map[string]uint32
	Encode  func(*GPUCommandEncoderV2) error
}

// EncodeFrameV2 appends the schedule after the caller's resource and upload prefix.
func (cg *CompiledGraph) EncodeFrameV2(enc *GPUCommandEncoderV2, m *GraphManifest, frameID uint64, epoch, flags uint32, passOps []GraphPassOps) ([]byte, error) {
	if !m.valid() || len(passOps) != len(cg.Passes) {
		return nil, fmt.Errorf("invalid manifest or pass count")
	}
	var opts ManifestOptions
	for id, h := range m.shaders {
		opts.Shaders = append(opts.Shaders, ApprovedShaderArtifact{id, h})
	}
	for _, p := range m.pipelines {
		opts.Pipelines = append(opts.Pipelines, p)
	}
	expected, err := cg.BuildManifest(opts)
	if err == nil && len(m.uploads) != 0 {
		expected, err = expected.WithTextureUploadFormats(m.uploads, m.uploadFormats)
	}
	if err != nil || expected.Digest != m.Digest {
		return nil, fmt.Errorf("graph does not match manifest")
	}
	edges := m.edges
	for i, p := range passOps {
		id := uint32(i + 1)
		for len(edges) > 0 && edges[0].dst == id {
			edge := edges[0]
			edges = edges[1:]
			off := enc.BulkWords(p.Buffers[edge.name], GpuAccessWrite, GpuAccessRead, 0)
			enc.Record(GpuOpBarrier, edge.src, id, 1, off)
		}
		if m.passes[i] == PassCompute {
			enc.Record(GpuOpBeginComputePass, id)
		} else {
			var colors []uint32
			for _, c := range p.Colors {
				colors = append(colors, c[:]...)
			}
			var depth uint32
			if p.Depth != nil {
				depth = enc.BulkWords(p.Depth[:]...)
			}
			enc.Record(GpuOpBeginRenderPass, id, uint32(len(p.Colors)), enc.BulkWords(colors...), depth, p.Samples)
		}
		if p.Encode != nil {
			if err := p.Encode(enc); err != nil {
				return nil, err
			}
		}
		enc.Record(GpuOpEndPass)
	}
	enc.Record(GpuOpSubmit)
	frame, err := enc.Finalize(m, frameID, epoch, flags)
	if err != nil {
		return nil, err
	}
	if _, err = DecodeAndValidateGPUFrameV2(frame, m, DefaultDeviceLimits()); err != nil {
		return nil, err
	}
	return frame, nil
}
