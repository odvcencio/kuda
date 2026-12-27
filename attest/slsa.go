// Package attest implements offline supply-chain provenance (in-toto Statement v1 /
// SLSA Provenance v1.0), deterministic CycloneDX 1.5 SBOM generation, and hardening
// auditors for Kuda-emitted ELF64, freestanding wasm32, Micro-ES2022 JS, and
// CGO_ENABLED=0 Go packages.
//
// This package uses the Go standard library only and emits canonical deterministic
// JSON with zero timestamps, zero host-specific paths, and sorted collections.
package attest

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

const (
	// InTotoStatementType is the canonical in-toto Statement v1 URI.
	InTotoStatementType = "https://in-toto.io/Statement/v1"
	// SLSAProvenanceType is the canonical SLSA Provenance v1.0 predicate URI.
	SLSAProvenanceType = "https://slsa.dev/provenance/v1"
	// KudaBuildType identifies Kuda's deterministic multi-backend build definition.
	KudaBuildType = "https://github.com/odvcencio/kuda/build/v1"
	// DefaultBuilderID is the default deterministic builder identity URI.
	DefaultBuilderID = "https://github.com/odvcencio/kuda/builder/v1"
	// DefaultCompilerName is the default compiler name recorded in provenance and SBOMs.
	DefaultCompilerName = "kuda"
	// DefaultCompilerVersion is used when BuildEvidence.CompilerVersion is omitted.
	DefaultCompilerVersion = "0.1.0"
)

// SourceFile records a hashed input unit (`.kd` source, embedded module, or local dependency).
type SourceFile struct {
	Path    string `json:"path"`
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Content []byte `json:"-"`
	SHA256  string `json:"sha256,omitempty"`
}

// FactsSummary captures machine-code proof telemetry produced by `ftlc --facts`
// (or equivalent static emitter proofs on wasm32/js/gopkg).
type FactsSummary struct {
	ZeroAlloc     bool `json:"zero_alloc"`
	SIMDLoops     int  `json:"simd_loops"`
	SyscallFree   bool `json:"syscall_free"`
	FunctionCount int  `json:"function_count,omitempty"`
	CodeBytes     int  `json:"code_bytes,omitempty"`
	MaxFrameBytes int  `json:"max_frame_bytes,omitempty"`
	MaxSpillSlots int  `json:"max_spill_slots,omitempty"`
}

// BuildEvidence supplies all inputs needed to emit deterministic SLSA v1.0 provenance
// and a CycloneDX 1.5 SBOM for a Kuda build artifact.
type BuildEvidence struct {
	ArtifactName    string
	ArtifactKind    string // optional: "application" (default) or "library"
	ArtifactBytes   []byte
	ArtifactSHA256  string // optional when ArtifactBytes is empty; cross-checked when both are set
	Target          string
	TargetRuntime   string // optional override for DefaultTargetRuntime(Target)
	Platform        string // optional OS/arch pair, e.g. "darwin/arm64", "linux/arm64", "windows/amd64"
	Toolchain       string // optional compiler toolchain, e.g. "ftlc", "zig-cc", "clang", "gcc", "portable-go"
	CompilerName    string // defaults to "kuda"
	CompilerVersion string // defaults to "0.1.0"
	FTLCVersion     string
	BuilderID       string // defaults to DefaultBuilderID
	ModuleName      string
	ModuleVersion   string
	Sources         []SourceFile
	ManifestPath    string // defaults to "kuda.toml" when manifest bytes or digest are supplied
	ManifestBytes   []byte
	ManifestSHA256  string
	StdlibModules   []SourceFile
	LocalDeps       []SourceFile
	Capabilities    []string
	WireContracts   int
	Facts           FactsSummary
}

// Statement is an in-toto Statement v1 envelope carrying a SLSA Provenance v1.0 predicate.
type Statement struct {
	Type          string              `json:"_type"`
	Subject       []Subject           `json:"subject"`
	PredicateType string              `json:"predicateType"`
	Predicate     ProvenancePredicate `json:"predicate"`
}

// Subject binds an emitted artifact name to its cryptographic digest.
type Subject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

// ProvenancePredicate is the SLSA Provenance v1.0 predicate body.
type ProvenancePredicate struct {
	BuildDefinition BuildDefinition `json:"buildDefinition"`
	RunDetails      RunDetails      `json:"runDetails"`
}

// BuildDefinition describes what was built, how, and from which hashed dependencies.
type BuildDefinition struct {
	BuildType            string               `json:"buildType"`
	ExternalParameters   map[string]any       `json:"externalParameters"`
	InternalParameters   map[string]any       `json:"internalParameters,omitempty"`
	ResolvedDependencies []ResourceDescriptor `json:"resolvedDependencies"`
	Kuda                 *KudaExtension       `json:"kuda"`
}

// ResourceDescriptor identifies a single input dependency in SLSA v1.0 format.
type ResourceDescriptor struct {
	URI         string            `json:"uri"`
	Digest      map[string]string `json:"digest,omitempty"`
	Name        string            `json:"name,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// KudaExtension records Kuda-specific static proofs and Plan 9 capability closure.
type KudaExtension struct {
	Module        string       `json:"module,omitempty"`
	ModuleVersion string       `json:"module_version,omitempty"`
	Target        string       `json:"target"`
	TargetRuntime string       `json:"target_runtime"`
	Platform      string       `json:"platform,omitempty"`
	Toolchain     string       `json:"toolchain,omitempty"`
	Capabilities  []string     `json:"capabilities"`
	WireContracts int          `json:"wire_contracts"`
	FTLCFacts     FactsSummary `json:"ftlc_facts"`
}

// RunDetails identifies the builder that produced the artifact.
type RunDetails struct {
	Builder  BuilderInfo   `json:"builder"`
	Metadata BuildMetadata `json:"metadata"`
}

// BuilderInfo identifies the compiler/builder version.
type BuilderInfo struct {
	ID      string            `json:"id"`
	Version map[string]string `json:"version"`
}

// BuildMetadata stores deterministic build invocation metadata.
type BuildMetadata struct {
	InvocationID string `json:"invocationId"`
}

// VerifyResult summarizes offline verification of a SLSA v1.0 provenance statement
// against raw artifact bytes.
type VerifyResult struct {
	Valid           bool         `json:"valid"`
	ArtifactName    string       `json:"artifact_name,omitempty"`
	ExpectedSHA256  string       `json:"expected_sha256,omitempty"`
	ActualSHA256    string       `json:"actual_sha256,omitempty"`
	PredicateType   string       `json:"predicate_type,omitempty"`
	BuildType       string       `json:"build_type,omitempty"`
	Target          string       `json:"target,omitempty"`
	Capabilities    []string     `json:"capabilities,omitempty"`
	WireContracts   int          `json:"wire_contracts,omitempty"`
	Facts           FactsSummary `json:"ftlc_facts,omitempty"`
	DependencyCount int          `json:"dependency_count,omitempty"`
	Errors          []string     `json:"errors,omitempty"`
}

type normalizedEvidence struct {
	artifactName    string
	artifactKind    string
	artifactSHA256  string
	target          string
	targetRuntime   string
	platform        string
	toolchain       string
	compilerName    string
	compilerVersion string
	ftlcVersion     string
	builderID       string
	moduleName      string
	moduleVersion   string
	sources         []normalizedFile
	hasManifest     bool
	manifestPath    string
	manifestSHA256  string
	stdlib          []normalizedFile
	localDeps       []normalizedFile
	capabilities    []string
	wireContracts   int
	facts           FactsSummary
}

type normalizedFile struct {
	path    string
	name    string
	version string
	sha256  string
}

// SHA256Hex returns the lowercase hexadecimal SHA-256 digest of b.
func SHA256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// DefaultTargetRuntime returns the canonical runtime description for a Kuda target.
func DefaultTargetRuntime(target string) string {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "bin", "bin-ftlc", "elf", "native", "cell":
		return "zero-dep static C23"
	case "gopkg", "go":
		return "CGO_ENABLED=0 GoPkg"
	case "wasm32", "wasm":
		return "freestanding wasm32"
	case "js", "esm", "es2022":
		return "strict ESM js"
	default:
		t := strings.TrimSpace(target)
		if t == "" {
			return "unknown target runtime"
		}
		return t
	}
}

func normalizeDigest(s string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(s))
	if len(d) != 64 {
		return "", fmt.Errorf("attest: invalid sha256 digest length %d (want 64 hex chars)", len(d))
	}
	if _, err := hex.DecodeString(d); err != nil {
		return "", fmt.Errorf("attest: invalid sha256 hex digest: %w", err)
	}
	return d, nil
}

func cleanLogicalPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if p == "" {
		return ""
	}
	return path.Clean(p)
}

func embeddedModuleName(name string) (namespace, module string) {
	if short, ok := strings.CutPrefix(name, "x."); ok {
		return "x", short
	}
	return "std", strings.TrimPrefix(name, "std.")
}

func normalizeFiles(in []SourceFile, role string) ([]normalizedFile, error) {
	out := make([]normalizedFile, 0, len(in))
	seen := make(map[string]string, len(in))
	for i, f := range in {
		lp := cleanLogicalPath(f.Path)
		name := strings.TrimSpace(f.Name)
		if lp == "" && name == "" {
			return nil, fmt.Errorf("attest: %s entry %d has empty path and name", role, i)
		}
		if lp == "" {
			lp = name
		}
		if name == "" {
			name = path.Base(lp)
		}
		var digest string
		if len(f.Content) > 0 {
			digest = SHA256Hex(f.Content)
		}
		if strings.TrimSpace(f.SHA256) != "" {
			explicit, err := normalizeDigest(f.SHA256)
			if err != nil {
				return nil, fmt.Errorf("attest: %s %q: %w", role, lp, err)
			}
			if digest != "" && digest != explicit {
				return nil, fmt.Errorf("attest: %s %q sha256 mismatch (computed %s != declared %s)", role, lp, digest, explicit)
			}
			digest = explicit
		}
		if digest == "" {
			// Empty file bytes still have the canonical empty-input SHA-256.
			digest = SHA256Hex(nil)
		}
		if prev, dup := seen[lp]; dup {
			if prev != digest {
				return nil, fmt.Errorf("attest: duplicate %s path %q with conflicting digests", role, lp)
			}
			continue
		}
		seen[lp] = digest
		out = append(out, normalizedFile{
			path:    lp,
			name:    name,
			version: strings.TrimSpace(f.Version),
			sha256:  digest,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		return out[i].name < out[j].name
	})
	return out, nil
}

func normalizeEvidence(req BuildEvidence) (*normalizedEvidence, error) {
	name := strings.TrimSpace(req.ArtifactName)
	if name == "" {
		return nil, errors.New("attest: ArtifactName is required")
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	if target == "" {
		return nil, errors.New("attest: Target is required")
	}
	if req.WireContracts < 0 {
		return nil, fmt.Errorf("attest: WireContracts cannot be negative (%d)", req.WireContracts)
	}

	var artDigest string
	if len(req.ArtifactBytes) > 0 {
		artDigest = SHA256Hex(req.ArtifactBytes)
	}
	if strings.TrimSpace(req.ArtifactSHA256) != "" {
		explicit, err := normalizeDigest(req.ArtifactSHA256)
		if err != nil {
			return nil, fmt.Errorf("attest: artifact %q: %w", name, err)
		}
		if artDigest != "" && artDigest != explicit {
			return nil, fmt.Errorf("attest: artifact %q sha256 mismatch (computed %s != declared %s)", name, artDigest, explicit)
		}
		artDigest = explicit
	}
	if artDigest == "" {
		return nil, errors.New("attest: ArtifactBytes or ArtifactSHA256 is required")
	}

	kind := strings.TrimSpace(req.ArtifactKind)
	if kind == "" {
		kind = "application"
	}
	runtimeDesc := strings.TrimSpace(req.TargetRuntime)
	if runtimeDesc == "" {
		runtimeDesc = DefaultTargetRuntime(target)
	}
	compName := strings.TrimSpace(req.CompilerName)
	if compName == "" {
		compName = DefaultCompilerName
	}
	compVer := strings.TrimSpace(req.CompilerVersion)
	if compVer == "" {
		compVer = DefaultCompilerVersion
	}
	builderID := strings.TrimSpace(req.BuilderID)
	if builderID == "" {
		builderID = DefaultBuilderID
	}

	sources, err := normalizeFiles(req.Sources, "source")
	if err != nil {
		return nil, err
	}
	stdlib, err := normalizeFiles(req.StdlibModules, "stdlib")
	if err != nil {
		return nil, err
	}
	deps, err := normalizeFiles(req.LocalDeps, "dependency")
	if err != nil {
		return nil, err
	}

	var hasManifest bool
	var manifestPath, manifestDigest string
	if len(req.ManifestBytes) > 0 || strings.TrimSpace(req.ManifestSHA256) != "" {
		hasManifest = true
		manifestPath = cleanLogicalPath(req.ManifestPath)
		if manifestPath == "" {
			manifestPath = "kuda.toml"
		}
		if len(req.ManifestBytes) > 0 {
			manifestDigest = SHA256Hex(req.ManifestBytes)
		}
		if strings.TrimSpace(req.ManifestSHA256) != "" {
			explicit, err := normalizeDigest(req.ManifestSHA256)
			if err != nil {
				return nil, fmt.Errorf("attest: manifest %q: %w", manifestPath, err)
			}
			if manifestDigest != "" && manifestDigest != explicit {
				return nil, fmt.Errorf("attest: manifest %q sha256 mismatch (computed %s != declared %s)", manifestPath, manifestDigest, explicit)
			}
			manifestDigest = explicit
		}
	}

	capSet := make(map[string]struct{}, len(req.Capabilities))
	caps := make([]string, 0, len(req.Capabilities))
	for _, c := range req.Capabilities {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, ok := capSet[c]; !ok {
			capSet[c] = struct{}{}
			caps = append(caps, c)
		}
	}
	sort.Strings(caps)

	modName := strings.TrimSpace(req.ModuleName)
	if modName == "" {
		modName = name
	}

	return &normalizedEvidence{
		artifactName:    name,
		artifactKind:    kind,
		artifactSHA256:  artDigest,
		target:          target,
		targetRuntime:   runtimeDesc,
		platform:        strings.TrimSpace(req.Platform),
		toolchain:       strings.TrimSpace(req.Toolchain),
		compilerName:    compName,
		compilerVersion: compVer,
		ftlcVersion:     strings.TrimSpace(req.FTLCVersion),
		builderID:       builderID,
		moduleName:      modName,
		moduleVersion:   strings.TrimSpace(req.ModuleVersion),
		sources:         sources,
		hasManifest:     hasManifest,
		manifestPath:    manifestPath,
		manifestSHA256:  manifestDigest,
		stdlib:          stdlib,
		localDeps:       deps,
		capabilities:    caps,
		wireContracts:   req.WireContracts,
		facts:           req.Facts,
	}, nil
}

// GenerateProvenance creates a canonical, deterministic in-toto Statement v1
// wrapping a SLSA Provenance v1.0 predicate for req.
func GenerateProvenance(req BuildEvidence) (*Statement, []byte, error) {
	ev, err := normalizeEvidence(req)
	if err != nil {
		return nil, nil, err
	}

	resolved := make([]ResourceDescriptor, 0, len(ev.sources)+len(ev.stdlib)+len(ev.localDeps)+3)
	for _, s := range ev.sources {
		resolved = append(resolved, ResourceDescriptor{
			URI:    "file:" + s.path,
			Digest: map[string]string{"sha256": s.sha256},
			Name:   s.name,
			Annotations: map[string]string{
				"role": "source",
			},
		})
	}
	if ev.hasManifest {
		resolved = append(resolved, ResourceDescriptor{
			URI:    "file:" + ev.manifestPath,
			Digest: map[string]string{"sha256": ev.manifestSHA256},
			Name:   path.Base(ev.manifestPath),
			Annotations: map[string]string{
				"role": "manifest",
			},
		})
	}
	for _, m := range ev.stdlib {
		namespace, modID := embeddedModuleName(m.name)
		resolved = append(resolved, ResourceDescriptor{
			URI:    "kuda-" + namespace + ":" + modID,
			Digest: map[string]string{"sha256": m.sha256},
			Name:   namespace + "." + modID,
			Annotations: map[string]string{
				"role": "stdlib",
			},
		})
	}
	for _, d := range ev.localDeps {
		ann := map[string]string{"role": "dependency"}
		if d.version != "" {
			ann["version"] = d.version
		}
		resolved = append(resolved, ResourceDescriptor{
			URI:         "file:" + d.path,
			Digest:      map[string]string{"sha256": d.sha256},
			Name:        d.name,
			Annotations: ann,
		})
	}
	resolved = append(resolved,
		ResourceDescriptor{
			URI:    "kuda-compiler:" + ev.compilerName + "@" + ev.compilerVersion,
			Digest: map[string]string{"sha256": SHA256Hex([]byte(ev.compilerName + "@" + ev.compilerVersion))},
			Name:   ev.compilerName,
			Annotations: map[string]string{
				"role":    "compiler",
				"version": ev.compilerVersion,
			},
		},
		ResourceDescriptor{
			URI:    "kuda-target:" + ev.target,
			Digest: map[string]string{"sha256": SHA256Hex([]byte(ev.target + ":" + ev.targetRuntime))},
			Name:   ev.target,
			Annotations: map[string]string{
				"role":    "target",
				"runtime": ev.targetRuntime,
			},
		},
	)

	sort.Slice(resolved, func(i, j int) bool {
		if resolved[i].URI != resolved[j].URI {
			return resolved[i].URI < resolved[j].URI
		}
		return resolved[i].Name < resolved[j].Name
	})

	extParams := map[string]any{
		"compiler":         ev.compilerName,
		"compiler_version": ev.compilerVersion,
		"module":           ev.moduleName,
		"target":           ev.target,
		"target_runtime":   ev.targetRuntime,
	}
	if ev.moduleVersion != "" {
		extParams["module_version"] = ev.moduleVersion
	}
	if ev.ftlcVersion != "" {
		extParams["ftlc_version"] = ev.ftlcVersion
	}
	if ev.platform != "" {
		extParams["platform"] = ev.platform
	}
	if ev.toolchain != "" {
		extParams["toolchain"] = ev.toolchain
	}

	builderVers := map[string]string{
		ev.compilerName: ev.compilerVersion,
	}
	if ev.ftlcVersion != "" {
		builderVers["ftlc"] = ev.ftlcVersion
	}

	invSeed := fmt.Sprintf("%s|%s|%s|%s", ev.artifactName, ev.artifactSHA256, ev.target, ev.compilerVersion)
	stmt := &Statement{
		Type: InTotoStatementType,
		Subject: []Subject{
			{
				Name:   ev.artifactName,
				Digest: map[string]string{"sha256": ev.artifactSHA256},
			},
		},
		PredicateType: SLSAProvenanceType,
		Predicate: ProvenancePredicate{
			BuildDefinition: BuildDefinition{
				BuildType:            KudaBuildType,
				ExternalParameters:   extParams,
				ResolvedDependencies: resolved,
				Kuda: &KudaExtension{
					Module:        ev.moduleName,
					ModuleVersion: ev.moduleVersion,
					Target:        ev.target,
					TargetRuntime: ev.targetRuntime,
					Platform:      ev.platform,
					Toolchain:     ev.toolchain,
					Capabilities:  ev.capabilities,
					WireContracts: ev.wireContracts,
					FTLCFacts:     ev.facts,
				},
			},
			RunDetails: RunDetails{
				Builder: BuilderInfo{
					ID:      ev.builderID,
					Version: builderVers,
				},
				Metadata: BuildMetadata{
					InvocationID: "kuda:" + SHA256Hex([]byte(invSeed))[:32],
				},
			},
		},
	}

	raw, err := marshalCanonicalJSON(stmt)
	if err != nil {
		return nil, nil, fmt.Errorf("attest: marshal SLSA provenance: %w", err)
	}
	return stmt, raw, nil
}

// VerifyProvenance performs offline cryptographic verification of an in-toto v1 /
// SLSA Provenance v1.0 JSON document against artifactBytes.
func VerifyProvenance(artifactBytes []byte, slsaJSON []byte) (*VerifyResult, error) {
	actual := SHA256Hex(artifactBytes)
	res := &VerifyResult{
		ActualSHA256: actual,
	}

	var stmt Statement
	if err := decodeStrictJSON(slsaJSON, &stmt); err != nil {
		res.Errors = append(res.Errors, fmt.Sprintf("malformed provenance JSON: %v", err))
		return res, fmt.Errorf("attest: %s", res.Errors[0])
	}

	if stmt.Type != InTotoStatementType {
		res.Errors = append(res.Errors, fmt.Sprintf("unexpected _type %q (want %q)", stmt.Type, InTotoStatementType))
	}
	res.PredicateType = stmt.PredicateType
	if stmt.PredicateType != SLSAProvenanceType {
		res.Errors = append(res.Errors, fmt.Sprintf("unexpected predicateType %q (want %q)", stmt.PredicateType, SLSAProvenanceType))
	}

	bd := stmt.Predicate.BuildDefinition
	res.BuildType = bd.BuildType
	if bd.BuildType != KudaBuildType {
		res.Errors = append(res.Errors, fmt.Sprintf("unexpected buildDefinition.buildType %q (want %q)", bd.BuildType, KudaBuildType))
	}
	res.DependencyCount = len(bd.ResolvedDependencies)
	if bd.Kuda != nil {
		res.Target = bd.Kuda.Target
		res.Capabilities = append([]string(nil), bd.Kuda.Capabilities...)
		res.WireContracts = bd.Kuda.WireContracts
		res.Facts = bd.Kuda.FTLCFacts
	}

	if len(stmt.Subject) == 0 {
		res.Errors = append(res.Errors, "statement has no subject entries")
	} else {
		matched := false
		for i, sub := range stmt.Subject {
			if strings.TrimSpace(sub.Name) == "" {
				res.Errors = append(res.Errors, fmt.Sprintf("subject[%d] has empty name", i))
				continue
			}
			rawDigest := strings.TrimSpace(sub.Digest["sha256"])
			if rawDigest == "" {
				res.Errors = append(res.Errors, fmt.Sprintf("subject[%d] (%q) missing digest.sha256", i, sub.Name))
				continue
			}
			norm, derr := normalizeDigest(rawDigest)
			if derr != nil {
				res.Errors = append(res.Errors, fmt.Sprintf("subject[%d] (%q): %v", i, sub.Name, derr))
				continue
			}
			if i == 0 {
				res.ArtifactName = sub.Name
				res.ExpectedSHA256 = norm
			}
			if subtle.ConstantTimeCompare([]byte(norm), []byte(actual)) == 1 {
				res.ArtifactName = sub.Name
				res.ExpectedSHA256 = norm
				matched = true
			}
		}
		if !matched && res.ExpectedSHA256 != "" {
			res.Errors = append(res.Errors, fmt.Sprintf("artifact sha256 mismatch: expected %s, got %s", res.ExpectedSHA256, actual))
		}
	}

	if len(res.Errors) > 0 {
		return res, fmt.Errorf("attest: provenance verification failed: %s", strings.Join(res.Errors, "; "))
	}
	res.Valid = true
	return res, nil
}

func marshalCanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func decodeStrictJSON(data []byte, dst any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty JSON input")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return errors.New("unexpected trailing data after JSON value")
	}
	return nil
}
