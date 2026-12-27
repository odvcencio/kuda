package ir

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type TestTier string
type TestKind string
type TestVerdict string

const (
	TestSchema                  = "kuda.test.v1"
	TierUnit        TestTier    = "unit"
	TierIntegration TestTier    = "integration"
	TierE2E         TestTier    = "e2e"
	KindBDD         TestKind    = "bdd"
	KindTable       TestKind    = "table"
	KindProperty    TestKind    = "property"
	KindTest        TestKind    = "test"
	KindVerify      TestKind    = "verify"
	VerdictPassed   TestVerdict = "passed"
	VerdictViolated TestVerdict = "violated"
	VerdictSampled  TestVerdict = "sampled"
	VerdictProved   TestVerdict = "proved"
	VerdictUnknown  TestVerdict = "unknown"
	VerdictSkipped  TestVerdict = "skipped"
	VerdictError    TestVerdict = "error"
)

type TestDescriptor struct {
	ID       string    `json:"id"`
	Package  string    `json:"package"`
	Kind     TestKind  `json:"kind"`
	Tier     TestTier  `json:"tier"`
	Name     string    `json:"name"`
	File     string    `json:"file"`
	Line     int       `json:"line"`
	Tags     []string  `json:"tags"`
	Slow     bool      `json:"slow"`
	Skip     bool      `json:"skip"`
	OriginID uint64    `json:"origin_id"`
	Seed     uint64    `json:"seed"`
	Uses     []UsesRow `json:"uses"`
	RowName  string    `json:"row_name"`
	RowIndex int       `json:"row_index"`
}
type TestReport struct {
	Schema      string           `json:"schema"`
	Target      string           `json:"target"`
	Seed        uint64           `json:"seed"`
	SeedStr     string           `json:"seed_str"`
	Passed      int              `json:"passed"`
	Failed      int              `json:"failed"`
	Skipped     int              `json:"skipped"`
	DurationMS  float64          `json:"duration_ms"`
	Reports     []CaseReport     `json:"reports"`
	Descriptors []TestDescriptor `json:"descriptors,omitempty"`
	Diagnostics []string         `json:"diagnostics,omitempty"`
}
type CaseReport struct {
	ID         string      `json:"id"`
	Kind       TestKind    `json:"kind"`
	Tier       TestTier    `json:"tier"`
	Status     string      `json:"status"`
	Verdict    TestVerdict `json:"verdict"`
	File       string      `json:"file"`
	Line       int         `json:"line"`
	DurationMS float64     `json:"duration_ms"`
	Trial      int         `json:"trial"`
	Seed       uint64      `json:"seed"`
	SeedStr    string      `json:"seed_str"`
	Actual     string      `json:"actual,omitempty"`
	Expected   string      `json:"expected,omitempty"`
	Delta      string      `json:"delta,omitempty"`
	Message    string      `json:"message,omitempty"`
	Witness    string      `json:"witness,omitempty"`
	Artifact   string      `json:"artifact,omitempty"`
	Tags       []string    `json:"tags,omitempty"`
	Origins    []uint64    `json:"origins,omitempty"`
	Accepted   int         `json:"accepted"`
	Rejected   int         `json:"rejected"`
	Attempted  int         `json:"attempted"`
}

func (r TestReport) MarshalJSON() ([]byte, error) {
	type report TestReport
	r.Schema = TestSchema
	r.SeedStr = strconv.FormatUint(r.Seed, 10)
	if r.Reports == nil {
		r.Reports = []CaseReport{}
	}
	return json.Marshal(report(r))
}
func (r CaseReport) MarshalJSON() ([]byte, error) {
	type report CaseReport
	r.SeedStr = strconv.FormatUint(r.Seed, 10)
	return json.Marshal(report(r))
}

// Escape separators within names so a single label cannot impersonate a nested path.
func DeterministicCaseID(pkg string, kind TestKind, pathParts ...string) string {
	escape := strings.NewReplacer("%", "%25", "/", "%2F")
	parts := []string{escape.Replace(pkg), string(kind)}
	for _, s := range pathParts {
		parts = append(parts, escape.Replace(s))
	}
	return strings.Join(parts, "/")
}

func ReconcileInventory(discovered, selected, executed []string) error {
	var prev map[string]bool
	for i, list := range [][]string{discovered, selected, executed} {
		stage := []string{"discovery", "selection", "execution"}[i]
		seen := map[string]bool{}
		for _, id := range list {
			if id == "" || seen[id] {
				return fmt.Errorf("KD8212: empty or duplicate ID %q in %s", id, stage)
			}
			if i > 0 && !prev[id] {
				return fmt.Errorf("KD8212: unexpected ID %q in %s", id, stage)
			}
			seen[id] = true
		}
		prev = seen
	}
	for _, id := range selected {
		if !prev[id] {
			return fmt.Errorf("KD8212: missing result for %q", id)
		}
	}
	return nil
}
