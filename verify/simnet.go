package verify

import (
	"fmt"
	"sort"
)

// SimNetPolicy configures deterministic packet faults for virtual `/net` simulation.
// This server is strictly a virtual simulation boundary (`kuda test --sim`), never
// invoked by production runtime algorithms.
type SimNetPolicy struct {
	DropPct        uint8 `json:"drop_pct"`
	ReorderPct     uint8 `json:"reorder_pct"`
	DuplicatePct   uint8 `json:"duplicate_pct"`
	MinLatencyNs   int64 `json:"min_latency_ns"`
	MaxLatencyNs   int64 `json:"max_latency_ns"`
	MaxClockSkewNs int64 `json:"max_clock_skew_ns"`
}

// SimPacket represents one in-flight or delivered virtual network frame.
type SimPacket struct {
	Seq         uint64 `json:"seq"`
	From        string `json:"from"`
	To          string `json:"to"`
	Payload     []byte `json:"payload"`
	DeliverAtNs int64  `json:"deliver_at_ns"`
	Duplicate   bool   `json:"duplicate,omitempty"`
}

// SimNet implements a deterministic in-memory virtual packet network with drop,
// reorder, duplicate, bidirectional partition, bounded latency, and clock skew.
type SimNet struct {
	policy     SimNetPolicy
	rngState   uint64
	tape       *Tape
	clock      *VirtualClock
	nextSeq    uint64
	queue      []SimPacket
	partitions map[string]bool
	skews      map[string]int64

	Sent       int64
	Dropped    int64
	Reordered  int64
	Duplicated int64
	Delivered  int64
}

// NewSimNet constructs a deterministic virtual network seeded with seed.
func NewSimNet(seed uint64, clk *VirtualClock, policy SimNetPolicy) *SimNet {
	st := seed ^ 0x53494d4e45545f31 // "SIMNET_1"
	if st == 0 {
		st = 1
	}
	if clk == nil {
		clk = NewVirtualClock(0)
	}
	return &SimNet{
		policy:     policy,
		rngState:   st,
		clock:      clk,
		nextSeq:    1,
		partitions: make(map[string]bool),
		skews:      make(map[string]int64),
	}
}

// AttachTape routes all fault decisions through t so ShortLex shrinking minimizes
// both application inputs and packet-fault schedules together.
func (n *SimNet) AttachTape(t *Tape) {
	n.tape = t
}

func (n *SimNet) rollPct(pct uint8) bool {
	if pct == 0 {
		return false
	}
	if pct >= 100 {
		return true
	}
	if n.tape != nil {
		return n.tape.DrawRange(0, 99) < uint64(pct)
	}
	return SplitMix64(&n.rngState)%100 < uint64(pct)
}

func (n *SimNet) drawRange(lo, hi int64) int64 {
	if hi <= lo {
		return lo
	}
	span := uint64(hi - lo)
	var off uint64
	if n.tape != nil {
		off = n.tape.DrawRange(0, span)
	} else {
		off = SplitMix64(&n.rngState) % (span + 1)
	}
	return lo + int64(off)
}

func partitionKey(a, b string) string {
	if a <= b {
		return a + "\x00" + b
	}
	return b + "\x00" + a
}

// Partition installs a bidirectional drop cut between nodes a and b.
func (n *SimNet) Partition(a, b string) {
	n.partitions[partitionKey(a, b)] = true
}

// Heal removes a partition cut between nodes a and b.
func (n *SimNet) Heal(a, b string) {
	delete(n.partitions, partitionKey(a, b))
}

// HealAll removes all active network partitions.
func (n *SimNet) HealAll() {
	clear(n.partitions)
}

// IsPartitioned reports whether traffic between a and b is currently cut.
func (n *SimNet) IsPartitioned(a, b string) bool {
	return n.partitions[partitionKey(a, b)]
}

// SetClockSkew sets a deterministic clock skew offset for node.
func (n *SimNet) SetClockSkew(node string, skewNs int64) {
	n.skews[node] = skewNs
}

// ClockSkewNs returns the configured or sampled clock skew for node.
func (n *SimNet) ClockSkewNs(node string) int64 {
	if s, ok := n.skews[node]; ok {
		return s
	}
	if n.policy.MaxClockSkewNs <= 0 {
		return 0
	}
	s := n.drawRange(-n.policy.MaxClockSkewNs, n.policy.MaxClockSkewNs)
	n.skews[node] = s
	return s
}

// NodeNowNs returns virtual monotonic time observed at node including skew.
func (n *SimNet) NodeNowNs(node string) int64 {
	return n.clock.MonoNs() + n.ClockSkewNs(node)
}

// Pending returns the number of packets still in flight.
func (n *SimNet) Pending() int { return len(n.queue) }

// Send enqueues a packet from -> to under the active fault policy.
// Returns false if the packet was dropped by partition or DropPct.
func (n *SimNet) Send(from, to string, payload []byte) bool {
	n.Sent++
	if n.IsPartitioned(from, to) || n.rollPct(n.policy.DropPct) {
		n.Dropped++
		if n.tape != nil {
			n.tape.Note("net_drop", fmt.Sprintf("%s->%s (%dB)", from, to, len(payload)))
		}
		return false
	}

	cp := make([]byte, len(payload))
	copy(cp, payload)

	lat := n.drawRange(n.policy.MinLatencyNs, n.policy.MaxLatencyNs)
	if n.rollPct(n.policy.ReorderPct) {
		n.Reordered++
		extra := lat + 1
		if n.policy.MaxLatencyNs > extra {
			extra = n.policy.MaxLatencyNs * 2
		} else {
			extra = max(int64(10_000_000), extra*3)
		}
		lat += extra
		if n.tape != nil {
			n.tape.Note("net_reorder", fmt.Sprintf("%s->%s (+%dns)", from, to, extra))
		}
	}

	seq := n.nextSeq
	n.nextSeq++
	deliverAt := n.clock.MonoNs() + lat
	n.queue = append(n.queue, SimPacket{
		Seq:         seq,
		From:        from,
		To:          to,
		Payload:     cp,
		DeliverAtNs: deliverAt,
	})

	if n.rollPct(n.policy.DuplicatePct) {
		n.Duplicated++
		dupPayload := make([]byte, len(payload))
		copy(dupPayload, payload)
		dupLat := lat + n.drawRange(0, max(int64(1_000_000), n.policy.MaxLatencyNs))
		n.queue = append(n.queue, SimPacket{
			Seq:         seq,
			From:        from,
			To:          to,
			Payload:     dupPayload,
			DeliverAtNs: n.clock.MonoNs() + dupLat,
			Duplicate:   true,
		})
		if n.tape != nil {
			n.tape.Note("net_dup", fmt.Sprintf("%s->%s seq=%d", from, to, seq))
		}
	}
	return true
}

// DeliverReady pops and returns all packets with DeliverAtNs <= nowNs in
// deterministic (DeliverAtNs, Seq, Duplicate) order.
func (n *SimNet) DeliverReady(nowNs int64) []SimPacket {
	if len(n.queue) == 0 {
		return nil
	}
	var ready []SimPacket
	var remain []SimPacket
	for _, pkt := range n.queue {
		if pkt.DeliverAtNs <= nowNs {
			ready = append(ready, pkt)
		} else {
			remain = append(remain, pkt)
		}
	}
	n.queue = remain
	sort.Slice(ready, func(i, j int) bool {
		if ready[i].DeliverAtNs != ready[j].DeliverAtNs {
			return ready[i].DeliverAtNs < ready[j].DeliverAtNs
		}
		if ready[i].Seq != ready[j].Seq {
			return ready[i].Seq < ready[j].Seq
		}
		return !ready[i].Duplicate && ready[j].Duplicate
	})
	n.Delivered += int64(len(ready))
	return ready
}
