package ir

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// CaptureLayout describes one value captured by a fused closure stage.
type CaptureLayout struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Offset uint32 `json:"offset"`
	Size   uint32 `json:"size"`
}

// FusionChecks records the independent validation predicates for a fused pipeline.
type FusionChecks struct {
	SingleTraversal  bool `json:"single_traversal"`
	Ordered          bool `json:"ordered"`
	NoEscape         bool `json:"no_escape"`
	NoIntermediate   bool `json:"no_intermediate"`
	EffectsPreserved bool `json:"effects_preserved"`
	BoundsPreserved  bool `json:"bounds_preserved"`
}

// AllPassed reports whether every fusion safety predicate holds.
func (c FusionChecks) AllPassed() bool {
	return c.SingleTraversal && c.Ordered && c.NoEscape &&
		c.NoIntermediate && c.EffectsPreserved && c.BoundsPreserved
}

// FusionProof binds pre-fusion iterator stage descriptions and capture layout
// to the lowered single-traversal loop ID and digests.
type FusionProof struct {
	ID           string          `json:"id"`
	Func         string          `json:"func"`
	LoopID       string          `json:"loop_id,omitempty"`
	Source       string          `json:"source"`
	Stages       []string        `json:"stages,omitempty"`
	Sink         string          `json:"sink"`
	Captures     []CaptureLayout `json:"captures,omitempty"`
	BeforeDigest string          `json:"before_digest"`
	AfterDigest  string          `json:"after_digest"`
	Checks       FusionChecks    `json:"checks"`
	Reason       string          `json:"reason,omitempty"`
}

// CounterEventKind classifies deterministic profiling counter sites.
type CounterEventKind string

const (
	CounterCall         CounterEventKind = "call"
	CounterLoopEntry    CounterEventKind = "loop_entry"
	CounterSourceElem   CounterEventKind = "source_elem"
	CounterAcceptedElem CounterEventKind = "accepted_elem"
	CounterVectorChunk  CounterEventKind = "vector_chunk"
	CounterScalarTail   CounterEventKind = "scalar_tail"
	CounterFailure      CounterEventKind = "failure"
	CounterCapOp        CounterEventKind = "cap_op"
)

// CounterSite identifies one statically assigned saturating u64 counter slot.
type CounterSite struct {
	ID      uint32           `json:"id"`
	SiteKey string           `json:"site_key"`
	Func    string           `json:"func"`
	Kind    CounterEventKind `json:"kind"`
	Line    int              `json:"line,omitempty"`
}

// CounterTable holds the ordered, fixed-size counter layout when
// `--instrument=counts` is enabled. Nil means zero instrumentation.
type CounterTable struct {
	Sites []CounterSite `json:"sites,omitempty"`
}

// StableLoopID derives a deterministic loop ID from package, function, and
// pre-optimization lexical ordinal.
func StableLoopID(pkg, fn string, ordinal int) string {
	return fmt.Sprintf("%s.%s#L%d", pkg, fn, ordinal)
}

// HashLoopBody computes a deterministic SHA-256 digest of a loop's MIR body
// and condition so any post-fusion mutation invalidates the proof.
func HashLoopBody(stmts []Stmt) string {
	h := sha256.New()
	var walkE func(Expr)
	var walkS func([]Stmt)
	walkE = func(e Expr) {
		if e == nil {
			h.Write([]byte("nil;"))
			return
		}
		switch x := e.(type) {
		case *ConstInt:
			fmt.Fprintf(h, "I(%s:%d);", x.Ty, x.Val)
		case *ConstInt128:
			fmt.Fprintf(h, "I128(%s:%d:%d);", x.Ty, x.Bits.Lo, x.Bits.Hi)
		case *ConstFloat:
			fmt.Fprintf(h, "F(%s:%g);", x.Ty, x.Val)
		case *ConstBool:
			fmt.Fprintf(h, "B(%t);", x.Val)
		case *ConstStr:
			fmt.Fprintf(h, "S(%q);", x.Val)
		case *LocalGet:
			fmt.Fprintf(h, "LG(%d:%s);", x.LocalID, x.Ty)
		case *GlobalGet:
			fmt.Fprintf(h, "GG(%d:%s);", x.GlobalID, x.Ty)
		case *Unary:
			fmt.Fprintf(h, "U(%s,", x.Op)
			walkE(x.Operand)
			h.Write([]byte(");"))
		case *Binary:
			fmt.Fprintf(h, "BIN(%s,", x.Op)
			walkE(x.Left)
			walkE(x.Right)
			h.Write([]byte(");"))
		case *MulHigh:
			h.Write([]byte("MH("))
			walkE(x.Left)
			walkE(x.Right)
			fmt.Fprintf(h, ":%s);", x.Ty)
		case *Cast:
			fmt.Fprintf(h, "CST(%s,", x.DstTy)
			walkE(x.Src)
			h.Write([]byte(");"))
		case *FieldGet:
			fmt.Fprintf(h, "FG(%s@%d,", x.Field, x.Offset)
			walkE(x.Base)
			h.Write([]byte(");"))
		case *IndexGet:
			h.Write([]byte("IG("))
			walkE(x.Base)
			walkE(x.Index)
			h.Write([]byte(");"))
		case *SliceLen:
			h.Write([]byte("SLN("))
			walkE(x.Slice)
			h.Write([]byte(");"))
		case *Call:
			fmt.Fprintf(h, "CALL(%s,", x.FuncName)
			for _, a := range x.Args {
				walkE(a)
			}
			h.Write([]byte(");"))
		default:
			fmt.Fprintf(h, "E(%T);", e)
		}
	}
	walkS = func(list []Stmt) {
		for _, st := range list {
			switch s := st.(type) {
			case *LocalSet:
				fmt.Fprintf(h, "LS(%d,", s.LocalID)
				walkE(s.Val)
				h.Write([]byte(");"))
			case *GlobalSet:
				fmt.Fprintf(h, "GS(%d,", s.GlobalID)
				walkE(s.Val)
				h.Write([]byte(");"))
			case *IndexSet:
				h.Write([]byte("IS("))
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
				h.Write([]byte(");"))
			case *If:
				h.Write([]byte("IF("))
				walkE(s.Cond)
				walkS(s.Then)
				h.Write([]byte("ELSE"))
				walkS(s.Else)
				h.Write([]byte(");"))
			case *While:
				fmt.Fprintf(h, "WH(%s,", s.LoopID)
				walkE(s.Cond)
				walkS(s.Body)
				h.Write([]byte(");"))
			case *ForRange:
				fmt.Fprintf(h, "FR(%s,%d,%t,", s.LoopID, s.ItemID, s.Inclusive)
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
				h.Write([]byte(");"))
			case *Break:
				h.Write([]byte("BRK;"))
			case *Continue:
				h.Write([]byte("CNT;"))
			case *Return:
				h.Write([]byte("RET("))
				walkE(s.Val)
				h.Write([]byte(");"))
			case *CounterAdd:
				// Exclude instrumentation-only counters so receipts/proofs remain
				// identical whether profiling is enabled or disabled.
			case *Eval:
				h.Write([]byte("EV("))
				walkE(s.Expr)
				h.Write([]byte(");"))
			default:
				fmt.Fprintf(h, "ST(%T);", st)
			}
		}
	}
	walkS(stmts)
	return hex.EncodeToString(h.Sum(nil))
}

// ComputeFusionBeforeDigest hashes the pre-fusion pipeline specification
// (package, function, source, stages, sink, and sorted capture layout).
func ComputeFusionBeforeDigest(fn, source string, stages []string, sink string, caps []CaptureLayout) string {
	h := sha256.New()
	fmt.Fprintf(h, "kuda.fusion.before.v1|fn=%s|src=%s|sink=%s\n", fn, source, sink)
	for _, st := range stages {
		fmt.Fprintf(h, "stage=%s\n", st)
	}
	sortedCaps := append([]CaptureLayout(nil), caps...)
	sort.Slice(sortedCaps, func(i, j int) bool {
		if sortedCaps[i].Name != sortedCaps[j].Name {
			return sortedCaps[i].Name < sortedCaps[j].Name
		}
		return sortedCaps[i].Type < sortedCaps[j].Type
	})
	for _, c := range sortedCaps {
		fmt.Fprintf(h, "cap=%s:%s@%d(%d)\n", c.Name, c.Type, c.Offset, c.Size)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ComputeFusionID derives a stable fusion proof ID.
func ComputeFusionID(fn, loopID string, stages []string, sink string) string {
	raw := fn + "|" + loopID + "|" + strings.Join(stages, "->") + "->" + sink
	sum := sha256.Sum256([]byte(raw))
	return "fp_" + hex.EncodeToString(sum[:8])
}
