package legacy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// PortReceiptVersion is the schema version of `.port-receipt.json`.
const PortReceiptVersion = 1

// RiskLevel grades semantic drift hazards for agent and human porting review.
type RiskLevel string

const (
	RiskLow      RiskLevel = "low"
	RiskMedium   RiskLevel = "medium"
	RiskHigh     RiskLevel = "high"
	RiskCritical RiskLevel = "critical"
)

// PortReceipt is the machine-readable Agent Porting Plan & Equivalence Contract
// emitted as `.port-receipt.json` alongside every lowered Kuda unit.
type PortReceipt struct {
	Version             int                 `json:"port_receipt_version"`
	Language            Language            `json:"source_language"`
	SourceFile          string              `json:"source_file"`
	UnitName            string              `json:"unit_name"`
	ModuleName          string              `json:"module_name,omitempty"`
	SourceSHA256        string              `json:"source_sha256"`
	KudaSHA256          string              `json:"kuda_sha256"`
	Summary             HazardSummary       `json:"summary"`
	Records             []RecordReceipt     `json:"records,omitempty"`
	Arrays              []ArrayReceipt      `json:"arrays,omitempty"`
	Hazards             []PortHazard        `json:"hazards"`
	SourceMap           []SourceMapping     `json:"source_map"`
	EquivalenceContract EquivalenceContract `json:"equivalence_contract"`
	AgentPlan           []AgentPortStep     `json:"agent_plan"`
	LeanProof           *LeanProofReceipt   `json:"lean_proof,omitempty"`
	Verification        *VerifySummary      `json:"verification,omitempty"`
}

// LeanProofReceipt seals a standalone Lean 4 theorem module (e.g. Dec128 double-entry
// monetary conservation, COMP-3 width proofs, OCCURS 1-based bounds, or Fortran
// column-major stride safety) into `.port-receipt.json`.
type LeanProofReceipt struct {
	Namespace        string   `json:"namespace"`
	TheoremCount     int      `json:"theorem_count"`
	Theorems         []string `json:"theorems"`
	Source           string   `json:"source"`
	SHA256           string   `json:"sha256"`
	LeanCSTValid     bool     `json:"lean_cst_valid"`
	CSTError         string   `json:"cst_error,omitempty"`
	ConservationLaws []string `json:"conservation_laws,omitempty"`
}

// HazardSummary rolls up hazard counts by risk level.
type HazardSummary struct {
	TotalHazards   int  `json:"total_hazards"`
	CriticalCount  int  `json:"critical"`
	HighCount      int  `json:"high"`
	MediumCount    int  `json:"medium"`
	LowCount       int  `json:"low"`
	AutoVerifiable bool `json:"auto_verifiable"`
}

// PortHazard records a concrete legacy semantic pitfall (PIC precision, COMP-3,
// REDEFINES, COMMON/EQUIVALENCE, 1-based column-major indexing, missing IMPLICIT NONE, etc.)
// with exact source and Kuda line coordinates.
type PortHazard struct {
	ID             string    `json:"id"`
	Category       string    `json:"category"`
	Risk           RiskLevel `json:"risk"`
	SourceLine     int       `json:"source_line"`
	SourceEndLine  int       `json:"source_end_line,omitempty"`
	KudaLine       int       `json:"kuda_line,omitempty"`
	Symbol         string    `json:"symbol"`
	Construct      string    `json:"construct"`
	Description    string    `json:"description"`
	Mitigation     string    `json:"mitigation"`
	AutoVerifiable bool      `json:"auto_verifiable"`
}

// SourceMapping anchors every lowered Kuda construct back to its exact legacy source lines.
type SourceMapping struct {
	SourceLine    int    `json:"source_line"`
	SourceEndLine int    `json:"source_end_line"`
	KudaLine      int    `json:"kuda_line"`
	KudaEndLine   int    `json:"kuda_end_line,omitempty"`
	Construct     string `json:"construct"`
	Symbol        string `json:"symbol"`
}

// RecordReceipt documents a COBOL @wire(size=N) record and its REDEFINES overlays.
type RecordReceipt struct {
	Name       string               `json:"name"`
	KudaStruct string               `json:"kuda_struct"`
	WireSize   int                  `json:"wire_size"`
	Encoding   string               `json:"encoding"`
	SourceLine int                  `json:"source_line"`
	Fields     []RecordFieldReceipt `json:"fields"`
	Overlays   []OverlayReceipt     `json:"overlays,omitempty"`
}

type RecordFieldReceipt struct {
	Name       string `json:"name"`
	KudaName   string `json:"kuda_name"`
	Pic        string `json:"pic,omitempty"`
	Usage      string `json:"usage,omitempty"`
	Offset     int    `json:"offset"`
	ByteSize   int    `json:"byte_size"`
	Digits     int    `json:"digits,omitempty"`
	Scale      uint8  `json:"scale,omitempty"`
	Signed     bool   `json:"signed,omitempty"`
	Redefines  string `json:"redefines,omitempty"`
	Occurs     int    `json:"occurs,omitempty"`
	SourceLine int    `json:"source_line"`
}

type OverlayReceipt struct {
	Field      string `json:"field"`
	Target     string `json:"target"`
	Offset     int    `json:"offset"`
	ByteSize   int    `json:"byte_size"`
	TargetSize int    `json:"target_size"`
	SourceLine int    `json:"source_line"`
}

// ArrayReceipt documents a Fortran column-major 1-based array contract.
type ArrayReceipt struct {
	Name        string   `json:"name"`
	KudaName    string   `json:"kuda_name"`
	ElementType string   `json:"element_type"`
	Rank        int      `json:"rank"`
	Layout      string   `json:"layout"` // "col_major"
	IndexBase   []string `json:"index_base"`
	Dims        []string `json:"dims"`
	Intent       string   `json:"intent"`
	NonAliasing  bool     `json:"non_aliasing"`
	AssumedShape bool     `json:"assumed_shape,omitempty"`
	SourceLine   int      `json:"source_line"`
}

// EquivalenceContract specifies the exact semantic contract enforced by the
// differential oracle between legacy semantics and lowered Kuda/C23 code.
type EquivalenceContract struct {
	ArithmeticModel   string   `json:"arithmetic_model"`
	RoundingPolicy    string   `json:"rounding_policy"`
	SizeErrorPolicy   string   `json:"size_error_policy"`
	ArrayLayoutPolicy string   `json:"array_layout_policy,omitempty"`
	AliasingPolicy    string   `json:"aliasing_policy,omitempty"`
	InputSymbols      []string `json:"input_symbols,omitempty"`
	OutputSymbols     []string `json:"output_symbols,omitempty"`
	Tolerance         string   `json:"tolerance"`
	GoldenCasesMin    int      `json:"golden_cases_min"`
}

// AgentPortStep gives an ordered, machine-readable checklist for an AI agent or
// human engineer steering the port.
type AgentPortStep struct {
	Step      int      `json:"step"`
	Title     string   `json:"title"`
	Status    string   `json:"status"` // "verified", "auto_mitigated", "needs_review", "blocked"
	HazardIDs []string `json:"hazard_ids,omitempty"`
	Guidance  string   `json:"guidance"`
}

// VerifySummary attaches differential oracle + ftlc --facts verification evidence
// onto `.port-receipt.json`.
type VerifySummary struct {
	Passed               bool            `json:"passed"`
	TotalCases           int             `json:"total_cases"`
	GoldenCases          int             `json:"golden_cases"`
	PropertyCases        int             `json:"property_cases"`
	FailedCases          int             `json:"failed_cases"`
	FTLCCompiled         bool            `json:"ftlc_compiled"`
	FTLCZeroAlloc        bool            `json:"ftlc_zero_alloc"`
	FTLCVectorizedLoops  int             `json:"ftlc_vectorized_loops"`
	LeanProofValid       bool            `json:"lean_proof_valid,omitempty"`
	MaxAbsErr            float64         `json:"max_abs_err"`
	FirstFailure         *Counterexample `json:"first_failure,omitempty"`
	ShrunkCounterexample *Counterexample `json:"shrunk_counterexample,omitempty"`
}

// Counterexample records an original or property-shrunk failing differential case.
type Counterexample struct {
	CaseIndex   int               `json:"case_index"`
	Inputs      map[string]string `json:"inputs"`
	Expected    map[string]string `json:"expected"`
	Actual      map[string]string `json:"actual"`
	ShrinkSteps int               `json:"shrink_steps,omitempty"`
	Reason      string            `json:"reason"`
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func summarizeHazards(hazards []PortHazard) HazardSummary {
	var s HazardSummary
	s.TotalHazards = len(hazards)
	s.AutoVerifiable = true
	for _, h := range hazards {
		switch h.Risk {
		case RiskCritical:
			s.CriticalCount++
		case RiskHigh:
			s.HighCount++
		case RiskMedium:
			s.MediumCount++
		case RiskLow:
			s.LowCount++
		}
		if !h.AutoVerifiable {
			s.AutoVerifiable = false
		}
	}
	return s
}

// MarshalJSONIndent serializes r into canonical pretty-printed `.port-receipt.json`.
func (r *PortReceipt) MarshalJSONIndent() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// UnmarshalPortReceipt parses a `.port-receipt.json` document.
func UnmarshalPortReceipt(data []byte) (*PortReceipt, error) {
	var r PortReceipt
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("legacy: parse .port-receipt.json: %w", err)
	}
	return &r, nil
}
