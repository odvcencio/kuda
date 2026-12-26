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
	Name      string           `json:"name"`
	Kind      PassKind         `json:"kind"`
	Reads     []string         `json:"reads,omitempty"`
	Writes    []string         `json:"writes,omitempty"`
	Kernel    *ComputeKernelIR `json:"kernel,omitempty"` // optional Elio gather check for compute passes
	Shader    string           `json:"shader,omitempty"` // optional sealed shader artifact hash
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
