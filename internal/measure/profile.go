package measure

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Keep these indices in sync with the observer's event types.
var modes = []string{"", "cpu", "allocs", "stack", "fiber", "block", "steal", "cap", "gpu", "realtime", "heap", "arena"}

type Frame struct {
	Function string `json:"function"`
	File     string `json:"file"`
	Line     int    `json:"line"`
}

type Hotspot struct {
	Frame
	Count     int64 `json:"count"`
	ElapsedNS int64 `json:"elapsed_ns,omitempty"`
	Value     int64 `json:"value"`
}

type Profile struct {
	TransferNS int64      `json:"transfer_ns,omitempty"`
	PeakBytes  int64      `json:"peak_bytes,omitempty"`
	Contracts  []Contract `json:"contracts,omitempty"`
	Failures   []string   `json:"failures,omitempty"`
	calls      map[string]*observedCalls
	Period     int64      `json:"period_ns,omitempty"`
	Kind       string     `json:"kind"`
	Unit       string     `json:"unit"`
	Samples    int64      `json:"samples"`
	Dropped    uint64     `json:"dropped"`
	Hotspots   []*Hotspot `json:"hotspots"`
	locations  map[Frame]int
	frames     []Frame
	stacks     map[string]*sample
	flat       map[Frame]*Hotspot
}
type sample struct {
	ids                   []int
	count, value, elapsed int64
}

func newProfile(mode string) *Profile {
	unit := "count"
	switch mode {
	case "allocs", "arena", "heap", "stack", "cap", "gpu":
		unit = "bytes"
	case "cpu", "realtime", "block":
		unit = "nanoseconds"
	}
	return &Profile{calls: map[string]*observedCalls{}, Kind: mode, Unit: unit, locations: map[Frame]int{}, stacks: map[string]*sample{}, flat: map[Frame]*Hotspot{}}
}

func (p *Profile) add(stack []Frame, value, elapsed int64) {
	var key []byte
	var ids []int
	for _, f := range stack {
		id := p.locations[f]
		if id == 0 {
			p.frames = append(p.frames, f)
			id = len(p.frames)
			p.locations[f] = id
		}
		ids = append(ids, id)
		key = binary.AppendUvarint(key, uint64(id))
	}
	s := p.stacks[string(key)]
	if s == nil {
		s = &sample{ids: ids}
		p.stacks[string(key)] = s
	}
	s.count++
	s.value += value
	s.elapsed += elapsed
	p.TransferNS += elapsed
	p.Samples++
	if p.Kind == "stack" {
		p.PeakBytes = max(p.PeakBytes, value)
	}
	f := stack[0]
	h := p.flat[f]
	if h == nil {
		h = &Hotspot{Frame: f}
		p.flat[f] = h
		p.Hotspots = append(p.Hotspots, h)
	}
	h.Count++
	h.Value += value
	h.ElapsedNS += elapsed
}

func (p *Profile) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d samples, %d dropped", p.Kind, p.Samples, p.Dropped)
	if p.TransferNS > 0 {
		fmt.Fprintf(&b, ", %d ns in transfers", p.TransferNS)
	}
	if p.PeakBytes > 0 {
		fmt.Fprintf(&b, ", %d B peak", p.PeakBytes)
	}
	if p.Samples == 0 && p.Kind == "cpu" {
		b.WriteString(" (workload too short for sampling, increase --bench-time)")
	}
	for _, c := range p.Contracts {
		fmt.Fprintf(&b, "\n  %s", c)
	}
	for _, fail := range p.Failures {
		fmt.Fprintf(&b, "\n  FAIL %s", fail)
	}
	top := slices.Clone(p.Hotspots)
	slices.SortStableFunc(top, func(a, b *Hotspot) int {
		if a.Value > b.Value {
			return -1
		}
		if a.Value < b.Value {
			return 1
		}
		return 0
	})
	for _, h := range top[:min(len(top), 10)] {
		fmt.Fprintf(&b, "\n  %d %s  %s %s:%d", h.Value, p.Unit, h.Function, h.File, h.Line)
	}
	return b.String()
}

// profile.proto needs only length-delimited fields and unsigned varints here.
// Use unpacked repeated fields, accepted by both protobuf and pprof decoders.
type message []byte

func (m *message) num(field int, value int64) {
	*m = binary.AppendUvarint(*m, uint64(field<<3))
	*m = binary.AppendUvarint(*m, uint64(value))
}
func (m *message) data(field int, b []byte) {
	*m = binary.AppendUvarint(*m, uint64(field<<3|2))
	*m = binary.AppendUvarint(*m, uint64(len(b)))
	*m = append(*m, b...)
}

// Write emits a gzip-compressed google/pprof profile with source locations
// and leaf-first stacks. No external symbol files or Go runtime are needed.
func (p *Profile) Write(w io.Writer) error {
	var root message
	table := []string{""}
	index := map[string]int64{"": 0}
	intern := func(s string) int64 {
		if i, ok := index[s]; ok {
			return i
		}
		i := int64(len(table))
		index[s] = i
		table = append(table, s)
		return i
	}
	valueType := func(name, unit string) message {
		var v message
		v.num(1, intern(name))
		v.num(2, intern(unit))
		return v
	}
	root.data(1, valueType("samples", "count"))
	transfer := p.Kind == "cap" || p.Kind == "gpu"
	if transfer {
		root.data(1, valueType("elapsed", "nanoseconds"))
	}
	root.data(1, valueType(p.Kind, p.Unit))
	if p.Kind == "cpu" {
		root.data(11, valueType("cpu", "nanoseconds"))
		root.num(12, p.Period)
	}
	funcs := map[[2]string]int64{}
	for i, f := range p.frames {
		key := [2]string{f.Function, f.File}
		id := funcs[key]
		if id == 0 {
			id = int64(len(funcs) + 1)
			funcs[key] = id
			var fn message
			fn.num(1, id)
			fn.num(2, intern(f.Function))
			fn.num(3, intern(f.Function))
			fn.num(4, intern(f.File))
			root.data(5, fn)
		}
		var loc, line message
		line.num(1, id)
		line.num(2, int64(f.Line))
		loc.num(1, int64(i+1))
		loc.data(4, line)
		root.data(4, loc)
	}
	keys := make([]string, 0, len(p.stacks))
	for k := range p.stacks {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		s := p.stacks[k]
		var sample message
		for _, id := range s.ids {
			sample.num(1, int64(id))
		}
		sample.num(2, s.count)
		if transfer {
			sample.num(2, s.elapsed)
		}
		sample.num(2, s.value)
		root.data(2, sample)
	}
	for _, s := range table {
		root.data(6, []byte(s))
	}
	gz := gzip.NewWriter(w)
	if _, err := io.Copy(gz, bytes.NewReader(root)); err != nil {
		return err
	}
	return gz.Close()
}
