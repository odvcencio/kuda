package ir

import "fmt"

type OriginKind string

const (
	OriginDecl      OriginKind = "decl"
	OriginSuite     OriginKind = "suite"
	OriginScenario  OriginKind = "scenario"
	OriginHook      OriginKind = "hook"
	OriginTableDecl OriginKind = "table"
	OriginRow       OriginKind = "row"
	OriginProperty  OriginKind = "property"
	OriginAssert    OriginKind = "assert"
	OriginVerify    OriginKind = "verify"
	OriginTest      OriginKind = "test"
)

type OriginRecord struct {
	ID                         uint64
	Kind                       OriginKind
	File                       string
	Line, Col, EndLine, EndCol int
	ParentID                   uint64
	Label, Disposition         string
}

// OriginTable stores copies so callers cannot change registered records.
type OriginTable struct{ records map[uint64]OriginRecord }

func (t *OriginTable) Add(r OriginRecord) error {
	switch r.Disposition {
	case "emitted", "rejected", "discharged", "filtered":
	default:
		return fmt.Errorf("invalid disposition %q for origin %d", r.Disposition, r.ID)
	}
	if _, ok := t.records[r.ID]; ok || r.ID == 0 {
		return fmt.Errorf("KD8212: duplicate or zero origin %d", r.ID)
	}
	if t.records == nil {
		t.records = make(map[uint64]OriginRecord)
	}
	t.records[r.ID] = r
	return nil
}

func (t *OriginTable) Lookup(id uint64) (OriginRecord, bool) { r, ok := t.records[id]; return r, ok }
