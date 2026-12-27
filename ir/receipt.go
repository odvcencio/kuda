package ir

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// ReceiptVersion is the schema version emitted in `.kdreceipt.json`.
const ReceiptVersion = 2

// ProofElisionRecord captures one statically proven check elided from MIR.
type ProofElisionRecord struct {
	Func            string `json:"func"`
	Op              string `json:"op"`
	Site            string `json:"site"`
	ProofMethod     string `json:"proof_method"`
	LeanTheoremHash string `json:"lean_theorem_hash,omitempty"`
}

// Receipt is the unified `.kdreceipt.json` build receipt combining AST/MIR
// capability rows, exact `@wire` layouts, Merkle digests, proof-guided check
// elisions, and `ftlc --facts` machine-code telemetry.
type Receipt struct {
	Version       int                  `json:"kdreceipt_version"`
	CanopySchema  string               `json:"canopy_schema,omitempty"`
	Module        string               `json:"module"`
	Target        string               `json:"target"`
	Platform      string               `json:"platform,omitempty"`
	ImageSHA256   string               `json:"image_sha256,omitempty"`
	Merkle        MerkleDigest         `json:"merkle"`
	WireLayouts   []WireLayoutReceipt  `json:"wire_layouts,omitempty"`
	Capabilities  []string             `json:"capabilities,omitempty"`
	GuardsElided  int                  `json:"guards_elided,omitempty"`
	ProofElisions []ProofElisionRecord `json:"proof_elisions,omitempty"`
	FusionProofs  []FusionProof        `json:"fusion_proofs,omitempty"`
	Functions     []FuncReceipt        `json:"functions,omitempty"`
}

// MerkleDigest stores two-tier signature and body hashes for incremental check/test.
type MerkleDigest struct {
	SigDigest  string `json:"sig_digest,omitempty"`
	BodyDigest string `json:"body_digest,omitempty"`
}

// WireLayoutReceipt records the verified byte layout of a `@wire` or `@repr(c)` struct.
type WireLayoutReceipt struct {
	Name   string             `json:"name"`
	Repr   string             `json:"repr"`
	Size   uint32             `json:"size"`
	Align  uint32             `json:"align"`
	Fields []WireFieldReceipt `json:"fields,omitempty"`
}

type WireFieldReceipt struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Offset uint32 `json:"offset"`
	Size   uint32 `json:"size"`
}

// ResourceProof records verified or measured per-function stack and allocation bounds.
type ResourceProof struct {
	FrameBytes   int64  `json:"frame_bytes"`
	PeakBytes    int64  `json:"peak_bytes"`
	RuntimeBytes int64  `json:"runtime_bytes"`
	AllocBytes   int64  `json:"alloc_bytes"`
	Evidence     string `json:"evidence"` // "static_proof", "machine_code", "runtime", or "unavailable"
	Complete     bool   `json:"complete"`
}

// FuncReceipt records per-function capability rows, effects, and `ftlc --facts` codegen metrics.
type FuncReceipt struct {
	Name               string          `json:"name"`
	At                 string          `json:"at,omitempty"`
	Pub                bool            `json:"pub"`
	SigDigest          string          `json:"sig_digest,omitempty"`
	BodyDigest         string          `json:"body_digest,omitempty"`
	Specialization     string          `json:"specialization,omitempty"`
	Uses               []string        `json:"uses,omitempty"`
	SynthesizedSandbox *SandboxReceipt `json:"synthesized_sandbox,omitempty"`
	Effects            EffectsReceipt  `json:"effects"`
	Resources          *ResourceProof  `json:"resources,omitempty"`
	Codegen            *CodegenReceipt `json:"codegen,omitempty"`
	Callees            []string        `json:"callees,omitempty"`
}

// SandboxReceipt captures the Landlock/Seccomp policy synthesized from `uses` rows.
type SandboxReceipt struct {
	CloneFlags            []string `json:"clone_flags,omitempty"`
	LandlockABI           int      `json:"landlock_abi,omitempty"`
	ReadOnlyPaths         []string `json:"read_only_paths,omitempty"`
	ReadWritePaths        []string `json:"read_write_paths,omitempty"`
	SeccompDeniedSyscalls []string `json:"seccomp_denied_syscalls,omitempty"`
}

// EffectsReceipt unifies MIR static effect facts with `ftlc --facts` dynamic proofs.
// Allocates and Syscall are nullable JSON pointers so `"allocates": null` matches
// `ftlc --facts` zero-allocation proofs directly.
type EffectsReceipt struct {
	Allocates  *FactSite `json:"allocates"`
	Syscall    *FactSite `json:"syscall"`
	MayThrow   *FactSite `json:"may_throw"`
	MayBlock   bool      `json:"may_block,omitempty"`
	ArenasUsed []string  `json:"arenas_used,omitempty"`
}

// FactSite matches `ftlc --facts` callsite attribution (`{"callee": "...", "line": ...}`).
type FactSite struct {
	Callee string `json:"callee,omitempty"`
	Line   int    `json:"line,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// CodegenReceipt stores optimizer & machine-code metrics from `ftlc --facts` or direct emitters.
type CodegenReceipt struct {
	IRBefore   int        `json:"ir_before,omitempty"`
	IRAfter    int        `json:"ir_after,omitempty"`
	CodeBytes  int        `json:"code_bytes,omitempty"`
	FrameBytes int        `json:"frame_bytes,omitempty"`
	SpillSlots int        `json:"spill_slots"`
	Inlined    []string   `json:"inlined,omitempty"`
	Loops      []LoopFact `json:"loops,omitempty"`
}

// LoopFact matches `ftlc --facts` per-loop vectorization and fusion reports.
type LoopFact struct {
	ID             string `json:"id,omitempty"`
	At             string `json:"at,omitempty"`
	Line           int    `json:"line,omitempty"`
	Vectorized     bool   `json:"vectorized"`
	Fused          bool   `json:"fused,omitempty"`
	StageCount     int    `json:"stage_count,omitempty"`
	TraversalCount int    `json:"traversal_count,omitempty"`
	ScalarTail     bool   `json:"scalar_tail,omitempty"`
	How            string `json:"how,omitempty"`
	Why            string `json:"why,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// FtlcFact mirrors the JSON object emitted per function by `ftlc --facts=<path>`.
type FtlcFact struct {
	Name       string          `json:"name"`
	IRBefore   int             `json:"ir_before"`
	IRAfter    int             `json:"ir_after"`
	CodeBytes  int             `json:"code_bytes"`
	FrameBytes int             `json:"frame_bytes"`
	SpillSlots int             `json:"spill_slots"`
	Inlined    []FactSite      `json:"inlined,omitempty"`
	MayThrow   *FactSite       `json:"may_throw"`
	Allocates  *FactSite       `json:"allocates"`
	Syscall    json.RawMessage `json:"syscall"`
	Loops      []LoopFact      `json:"loops,omitempty"`
}

// ParseFtlcFacts parses JSON output from `ftlc --facts=<file>` (supporting either
// a top-level JSON array or an object with a `"functions"` field).
func ParseFtlcFacts(data []byte) ([]FtlcFact, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var facts []FtlcFact
		if err := json.Unmarshal(data, &facts); err != nil {
			return nil, fmt.Errorf("parse ftlc facts array: %w", err)
		}
		return facts, nil
	}
	var wrapper struct {
		Functions []FtlcFact `json:"functions"`
	}
	if err := json.Unmarshal(data, &wrapper); err != nil {
		return nil, fmt.Errorf("parse ftlc facts object: %w", err)
	}
	return wrapper.Functions, nil
}

// BuildReceipt constructs the baseline Receipt from a checked/lowered ir.Module.
func BuildReceipt(mod *Module, target string) *Receipt {
	r := &Receipt{
		Version:      ReceiptVersion,
		CanopySchema: "0.3.0",
		Module:       mod.Package,
		Target:       target,
		Merkle: MerkleDigest{
			SigDigest:  mod.SigDigest,
			BodyDigest: mod.BodyDigest,
		},
		FusionProofs: append([]FusionProof(nil), mod.FusionProofs...),
	}

	for _, s := range mod.Structs {
		wl := WireLayoutReceipt{
			Name:  s.Name,
			Repr:  s.Repr.String(),
			Size:  s.Size,
			Align: s.Align,
		}
		for _, f := range s.Fields {
			wl.Fields = append(wl.Fields, WireFieldReceipt{
				Name:   f.Name,
				Type:   f.Type.String(),
				Offset: f.Offset,
				Size:   f.Size,
			})
		}
		r.WireLayouts = append(r.WireLayouts, wl)
	}

	capSeen := make(map[string]bool)
	for _, fn := range mod.Funcs {
		var uses []string
		var roPaths, rwPaths []string
		hasNet := false
		for _, u := range fn.Uses {
			s := u.String()
			uses = append(uses, s)
			if !capSeen[s] {
				capSeen[s] = true
				r.Capabilities = append(r.Capabilities, s)
			}
			if CapPrefixSubsumes("/net", u.Path) {
				hasNet = true
			}
			if u.Mode == CapRO || u.Mode == CapStat {
				roPaths = append(roPaths, u.Path)
			} else if u.Mode == CapRW || u.Mode == CapWO || u.Mode == CapCtl {
				rwPaths = append(rwPaths, u.Path)
			}
		}

		fr := FuncReceipt{
			Name:       fn.Name,
			At:         fn.Pos.String(),
			Pub:        fn.Pub,
			SigDigest:  fn.SigDigest,
			BodyDigest: fn.BodyDigest,
			Uses:       uses,
			Callees:    fn.DirectCallees(),
		}
		if len(uses) > 0 {
			denied := []string{"kexec_load", "bpf", "ptrace", "userfaultfd", "perf_event_open", "mount@post_pivot"}
			if !hasNet {
				denied = append(denied, "socket(AF_INET)", "socket(AF_INET6)")
			}
			fr.SynthesizedSandbox = &SandboxReceipt{
				CloneFlags:            []string{"CLONE_NEWUSER", "CLONE_NEWNS", "CLONE_NEWPID", "CLONE_NEWNET", "CLONE_NEWUTS", "CLONE_NEWIPC"},
				LandlockABI:           3,
				ReadOnlyPaths:         roPaths,
				ReadWritePaths:        rwPaths,
				SeccompDeniedSyscalls: denied,
			}
		}
		r.Functions = append(r.Functions, fr)
		r.ProofElisions = append(r.ProofElisions, collectProofElisions(fn)...)
	}
	r.GuardsElided = len(r.ProofElisions)
	return r
}

// MergeFtlcFacts attaches `ftlc --facts` metrics onto matching functions in r
// (matching exact name or C-mangled suffix `_<name>`).
func (r *Receipt) MergeFtlcFacts(facts []FtlcFact) {
	byName := make(map[string]int, len(r.Functions))
	for i := range r.Functions {
		byName[r.Functions[i].Name] = i
	}

	for _, f := range facts {
		idx, found := byName[f.Name]
		if !found {
			for i := range r.Functions {
				if strings.HasSuffix(f.Name, "_"+r.Functions[i].Name) ||
					strings.ReplaceAll(r.Functions[i].Name, "::", "_") == f.Name {
					idx = i
					found = true
					break
				}
			}
		}
		if !found {
			idx = len(r.Functions)
			r.Functions = append(r.Functions, FuncReceipt{Name: f.Name})
			byName[f.Name] = idx
		}
		target := &r.Functions[idx]

		target.Effects.Allocates = f.Allocates
		target.Effects.MayThrow = f.MayThrow
		target.Effects.Syscall = parseSyscallField(f.Syscall)

		inlined := make([]string, 0, len(f.Inlined))
		for _, inl := range f.Inlined {
			if inl.Callee != "" {
				inlined = append(inlined, inl.Callee)
			}
		}
		loops := make([]LoopFact, len(f.Loops))
		copy(loops, f.Loops)
		for li := range loops {
			if loops[li].At != "" {
				// Strip ephemeral build-directory prefixes (e.g. kuda-c23-*/module.c:419)
				// so receipts stay byte-for-byte deterministic across clean builds.
				loops[li].At = filepath.Base(loops[li].At)
			}
		}
		target.Codegen = &CodegenReceipt{
			IRBefore:   f.IRBefore,
			IRAfter:    f.IRAfter,
			CodeBytes:  f.CodeBytes,
			FrameBytes: f.FrameBytes,
			SpillSlots: f.SpillSlots,
			Inlined:    inlined,
			Loops:      loops,
		}
	}
}

func parseSyscallField(raw json.RawMessage) *FactSite {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" || s == "false" {
		return nil
	}
	if s == "true" {
		return &FactSite{Reason: "syscall"}
	}
	var fs FactSite
	if err := json.Unmarshal(raw, &fs); err == nil {
		return &fs
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil && str != "" {
		return &FactSite{Callee: str}
	}
	return &FactSite{Reason: s}
}

// VerifyAssertFacts checks all `@assert_fact(...)` constraints declared on mod's
// functions against the merged receipt r. Missing function entries or unavailable
// codegen/loop telemetry fail closed instead of silently waiving assertions.
func (r *Receipt) VerifyAssertFacts(mod *Module) []error {
	byName := make(map[string]FuncReceipt, len(r.Functions))
	for _, fr := range r.Functions {
		byName[fr.Name] = fr
	}
	var errs []error
	for _, fn := range mod.Funcs {
		if len(fn.AssertFacts) == 0 {
			continue
		}
		fr, ok := byName[fn.Name]
		if !ok {
			for _, af := range fn.AssertFacts {
				errs = append(errs, fmt.Errorf("%s: @assert_fact(%s %s %s) failed: function missing from receipt", fn.Name, af.Field, af.Op, af.Value))
			}
			continue
		}
		for _, af := range fn.AssertFacts {
			switch af.Field {
			case "allocates":
				if (af.Value == "none" || af.Value == "null") && fr.Effects.Allocates != nil {
					errs = append(errs, fmt.Errorf("%s: @assert_fact(allocates == none) failed: allocates via %s", fn.Name, fr.Effects.Allocates.Callee))
				}
			case "code_bytes":
				if fr.Codegen == nil {
					errs = append(errs, fmt.Errorf("%s: @assert_fact(code_bytes %s %s) failed: codegen facts unavailable", fn.Name, af.Op, af.Value))
					continue
				}
				if limit, err := strconv.Atoi(af.Value); err == nil {
					if af.Op == "<=" && fr.Codegen.CodeBytes > limit {
						errs = append(errs, fmt.Errorf("%s: @assert_fact(code_bytes <= %d) failed: got %d", fn.Name, limit, fr.Codegen.CodeBytes))
					}
				}
			case "spill_slots":
				if fr.Codegen == nil {
					errs = append(errs, fmt.Errorf("%s: @assert_fact(spill_slots %s %s) failed: codegen facts unavailable", fn.Name, af.Op, af.Value))
					continue
				}
				if limit, err := strconv.Atoi(af.Value); err == nil {
					if fr.Codegen.SpillSlots > limit {
						errs = append(errs, fmt.Errorf("%s: @assert_fact(spill_slots <= %d) failed: got %d", fn.Name, limit, fr.Codegen.SpillSlots))
					}
				}
			case "vectorized":
				if af.Value != "true" {
					continue
				}
				if fr.Codegen == nil || len(fr.Codegen.Loops) == 0 {
					errs = append(errs, fmt.Errorf("%s: @assert_fact(vectorized == true) failed: loop telemetry unavailable", fn.Name))
					continue
				}
				anyVec := false
				for _, l := range fr.Codegen.Loops {
					if l.Vectorized {
						anyVec = true
						break
					}
				}
				if !anyVec {
					errs = append(errs, fmt.Errorf("%s: @assert_fact(vectorized == true) failed: no vectorized loops", fn.Name))
				}
			case "fused":
				if af.Value != "true" {
					continue
				}
				foundFused := false
				for _, fp := range r.FusionProofs {
					if fp.Func == fn.Name && fp.Checks.AllPassed() {
						foundFused = true
						break
					}
				}
				if !foundFused {
					errs = append(errs, fmt.Errorf("%s: KD3401 @assert_fact(fused = true) failed: no verified fusion proof", fn.Name))
				}
			}
		}
	}
	return errs
}

// MarshalJSONIndent serializes r into canonical pretty-printed `.kdreceipt.json`.
func (r *Receipt) MarshalJSONIndent() ([]byte, error) {
	return json.MarshalIndent(r, "", "  ")
}

// UnmarshalReceipt parses a `.kdreceipt.json` document.
// Supports schema version 1 by preserving records and explicitly marking
// missing resource evidence as unavailable rather than assuming zero allocation.
func UnmarshalReceipt(data []byte) (*Receipt, error) {
	var r Receipt
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	if r.Version == 1 {
		for i := range r.Functions {
			if r.Functions[i].Resources == nil {
				r.Functions[i].Resources = &ResourceProof{
					Evidence: "unavailable",
					Complete: false,
				}
			}
		}
	}
	return &r, nil
}
