package attest

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	// CycloneDXFormat is the canonical CycloneDX bomFormat field value.
	CycloneDXFormat = "CycloneDX"
	// CycloneDXSpecVersion is the emitted CycloneDX specification version.
	CycloneDXSpecVersion = "1.5"
)

// CycloneDXBOM is a deterministic minimal CycloneDX 1.5 Software Bill of Materials.
type CycloneDXBOM struct {
	BOMFormat    string          `json:"bomFormat"`
	SpecVersion  string          `json:"specVersion"`
	SerialNumber string          `json:"serialNumber"`
	Version      int             `json:"version"`
	Metadata     *BOMMetadata    `json:"metadata"`
	Components   []BOMComponent  `json:"components"`
	Dependencies []BOMDependency `json:"dependencies"`
}

// BOMMetadata identifies the emitting compiler tools and primary build artifact.
type BOMMetadata struct {
	Tools     []BOMTool     `json:"tools"`
	Component *BOMComponent `json:"component"`
}

// BOMTool identifies a tool that produced the artifact.
type BOMTool struct {
	Vendor  string `json:"vendor,omitempty"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// BOMComponent represents the main artifact, a source file, stdlib module, local
// dependency, or target runtime inside a CycloneDX 1.5 SBOM.
type BOMComponent struct {
	Type       string        `json:"type"`
	BOMRef     string        `json:"bom-ref"`
	Group      string        `json:"group,omitempty"`
	Name       string        `json:"name"`
	Version    string        `json:"version,omitempty"`
	Hashes     []BOMHash     `json:"hashes"`
	Properties []BOMProperty `json:"properties,omitempty"`
}

// BOMHash stores a cryptographic component digest.
type BOMHash struct {
	Alg     string `json:"alg"`
	Content string `json:"content"`
}

// BOMProperty attaches deterministic key-value metadata to a component.
type BOMProperty struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// BOMDependency records directed component dependencies by bom-ref.
type BOMDependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn,omitempty"`
}

// GenerateSBOM creates a valid, byte-for-byte deterministic CycloneDX 1.5 JSON
// SBOM covering the main artifact, project `.kd` sources, `kuda.toml`, imported
// embedded modules, local dependencies, and target runtime.
func GenerateSBOM(req BuildEvidence) (*CycloneDXBOM, []byte, error) {
	ev, err := normalizeEvidence(req)
	if err != nil {
		return nil, nil, err
	}

	mainRef := "artifact:" + ev.artifactName
	mainProps := []BOMProperty{
		{Name: "kuda:target", Value: ev.target},
		{Name: "kuda:runtime", Value: ev.targetRuntime},
		{Name: "kuda:wire_contracts", Value: strconv.Itoa(ev.wireContracts)},
		{Name: "kuda:zero_alloc", Value: strconv.FormatBool(ev.facts.ZeroAlloc)},
		{Name: "kuda:syscall_free", Value: strconv.FormatBool(ev.facts.SyscallFree)},
		{Name: "kuda:simd_loops", Value: strconv.Itoa(ev.facts.SIMDLoops)},
	}
	if len(ev.capabilities) > 0 {
		mainProps = append(mainProps, BOMProperty{
			Name:  "kuda:capabilities",
			Value: strings.Join(ev.capabilities, ","),
		})
	}
	if ev.platform != "" {
		mainProps = append(mainProps, BOMProperty{Name: "kuda:platform", Value: ev.platform})
	}
	if ev.toolchain != "" {
		mainProps = append(mainProps, BOMProperty{Name: "kuda:toolchain", Value: ev.toolchain})
	}
	sort.Slice(mainProps, func(i, j int) bool {
		return mainProps[i].Name < mainProps[j].Name
	})

	mainComp := &BOMComponent{
		Type:       ev.artifactKind,
		BOMRef:     mainRef,
		Name:       ev.artifactName,
		Version:    ev.moduleVersion,
		Hashes:     []BOMHash{{Alg: "SHA-256", Content: ev.artifactSHA256}},
		Properties: mainProps,
	}

	tools := []BOMTool{
		{Vendor: "kuda", Name: ev.compilerName, Version: ev.compilerVersion},
	}
	if ev.ftlcVersion != "" {
		tools = append(tools, BOMTool{Name: "ftlc", Version: ev.ftlcVersion})
	}

	components := make([]BOMComponent, 0, len(ev.sources)+len(ev.stdlib)+len(ev.localDeps)+2)
	childRefs := make([]string, 0, len(ev.sources)+len(ev.stdlib)+len(ev.localDeps)+2)

	for _, s := range ev.sources {
		ref := "src:" + s.path
		components = append(components, BOMComponent{
			Type:   "file",
			BOMRef: ref,
			Name:   s.path,
			Hashes: []BOMHash{{Alg: "SHA-256", Content: s.sha256}},
			Properties: []BOMProperty{
				{Name: "kuda:role", Value: "source"},
			},
		})
		childRefs = append(childRefs, ref)
	}
	if ev.hasManifest {
		ref := "manifest:" + ev.manifestPath
		components = append(components, BOMComponent{
			Type:   "file",
			BOMRef: ref,
			Name:   path.Base(ev.manifestPath),
			Hashes: []BOMHash{{Alg: "SHA-256", Content: ev.manifestSHA256}},
			Properties: []BOMProperty{
				{Name: "kuda:role", Value: "manifest"},
				{Name: "kuda:path", Value: ev.manifestPath},
			},
		})
		childRefs = append(childRefs, ref)
	}
	for _, m := range ev.stdlib {
		namespace, modID := embeddedModuleName(m.name)
		ref := namespace + ":" + modID
		components = append(components, BOMComponent{
			Type:    "library",
			BOMRef:  ref,
			Group:   namespace,
			Name:    modID,
			Version: ev.compilerVersion,
			Hashes:  []BOMHash{{Alg: "SHA-256", Content: m.sha256}},
			Properties: []BOMProperty{
				{Name: "kuda:role", Value: "stdlib"},
			},
		})
		childRefs = append(childRefs, ref)
	}
	for _, d := range ev.localDeps {
		ref := "dep:" + d.path
		components = append(components, BOMComponent{
			Type:    "library",
			BOMRef:  ref,
			Name:    d.name,
			Version: d.version,
			Hashes:  []BOMHash{{Alg: "SHA-256", Content: d.sha256}},
			Properties: []BOMProperty{
				{Name: "kuda:path", Value: d.path},
				{Name: "kuda:role", Value: "dependency"},
			},
		})
		childRefs = append(childRefs, ref)
	}

	runtimeRef := "runtime:" + ev.target
	runtimeHash := SHA256Hex([]byte(ev.target + ":" + ev.targetRuntime + ":" + ev.compilerVersion))
	components = append(components, BOMComponent{
		Type:    "platform",
		BOMRef:  runtimeRef,
		Name:    ev.targetRuntime,
		Version: ev.compilerVersion,
		Hashes:  []BOMHash{{Alg: "SHA-256", Content: runtimeHash}},
		Properties: []BOMProperty{
			{Name: "kuda:role", Value: "runtime"},
			{Name: "kuda:target", Value: ev.target},
		},
	})
	childRefs = append(childRefs, runtimeRef)

	sort.Slice(components, func(i, j int) bool {
		return components[i].BOMRef < components[j].BOMRef
	})
	sort.Strings(childRefs)

	deps := make([]BOMDependency, 0, len(childRefs)+1)
	deps = append(deps, BOMDependency{Ref: mainRef, DependsOn: childRefs})
	for _, ref := range childRefs {
		deps = append(deps, BOMDependency{Ref: ref})
	}

	bom := &CycloneDXBOM{
		BOMFormat:    CycloneDXFormat,
		SpecVersion:  CycloneDXSpecVersion,
		SerialNumber: deterministicURNUUID(ev, components),
		Version:      1,
		Metadata: &BOMMetadata{
			Tools:     tools,
			Component: mainComp,
		},
		Components:   components,
		Dependencies: deps,
	}

	raw, err := marshalCanonicalJSON(bom)
	if err != nil {
		return nil, nil, fmt.Errorf("attest: marshal CycloneDX SBOM: %w", err)
	}
	return bom, raw, nil
}

// ValidateSBOM verifies structural and digest validity of a CycloneDX 1.5 JSON SBOM.
func ValidateSBOM(sbomJSON []byte) error {
	var bom CycloneDXBOM
	if err := decodeStrictJSON(sbomJSON, &bom); err != nil {
		return fmt.Errorf("attest: malformed SBOM JSON: %w", err)
	}
	if bom.BOMFormat != CycloneDXFormat {
		return fmt.Errorf("attest: invalid bomFormat %q (want %q)", bom.BOMFormat, CycloneDXFormat)
	}
	if bom.SpecVersion != CycloneDXSpecVersion {
		return fmt.Errorf("attest: invalid specVersion %q (want %q)", bom.SpecVersion, CycloneDXSpecVersion)
	}
	if !isValidURNUUID(bom.SerialNumber) {
		return fmt.Errorf("attest: invalid serialNumber %q (want urn:uuid:...)", bom.SerialNumber)
	}
	if bom.Version < 1 {
		return fmt.Errorf("attest: invalid SBOM version %d (want >= 1)", bom.Version)
	}
	if bom.Metadata == nil || bom.Metadata.Component == nil {
		return errors.New("attest: SBOM missing metadata.component")
	}
	if err := validateBOMComponent(bom.Metadata.Component, "metadata.component"); err != nil {
		return err
	}
	refs := map[string]struct{}{bom.Metadata.Component.BOMRef: {}}
	for i := range bom.Components {
		c := &bom.Components[i]
		if err := validateBOMComponent(c, fmt.Sprintf("components[%d]", i)); err != nil {
			return err
		}
		if _, dup := refs[c.BOMRef]; dup {
			return fmt.Errorf("attest: duplicate bom-ref %q", c.BOMRef)
		}
		refs[c.BOMRef] = struct{}{}
	}
	for i, d := range bom.Dependencies {
		if _, ok := refs[d.Ref]; !ok {
			return fmt.Errorf("attest: dependencies[%d].ref %q not found in components", i, d.Ref)
		}
		for _, child := range d.DependsOn {
			if _, ok := refs[child]; !ok {
				return fmt.Errorf("attest: dependencies[%d].dependsOn %q not found in components", i, child)
			}
		}
	}
	return nil
}

func validateBOMComponent(c *BOMComponent, label string) error {
	if strings.TrimSpace(c.Type) == "" {
		return fmt.Errorf("attest: %s missing type", label)
	}
	if strings.TrimSpace(c.BOMRef) == "" {
		return fmt.Errorf("attest: %s missing bom-ref", label)
	}
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("attest: %s missing name", label)
	}
	if len(c.Hashes) == 0 {
		return fmt.Errorf("attest: %s (%q) missing hashes", label, c.BOMRef)
	}
	hasSHA256 := false
	for _, h := range c.Hashes {
		if strings.EqualFold(h.Alg, "SHA-256") {
			if _, err := normalizeDigest(h.Content); err != nil {
				return fmt.Errorf("attest: %s (%q): %w", label, c.BOMRef, err)
			}
			hasSHA256 = true
		}
	}
	if !hasSHA256 {
		return fmt.Errorf("attest: %s (%q) missing SHA-256 hash", label, c.BOMRef)
	}
	return nil
}

func deterministicURNUUID(ev *normalizedEvidence, comps []BOMComponent) string {
	h := sha256.New()
	_, _ = h.Write([]byte("kuda-cdx-1.5\x00"))
	_, _ = h.Write([]byte(ev.artifactName + "\x00" + ev.artifactSHA256 + "\x00" + ev.target + "\x00" + ev.compilerVersion + "\x00"))
	for _, c := range comps {
		_, _ = h.Write([]byte(c.BOMRef + "\x00"))
		for _, ch := range c.Hashes {
			_, _ = h.Write([]byte(ch.Alg + ":" + ch.Content + "\x00"))
		}
	}
	sum := h.Sum(nil)
	var b [16]byte
	copy(b[:], sum[:16])
	// Set RFC 4122 version 5 and variant bits deterministically.
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	hx := hex.EncodeToString(b[:])
	return fmt.Sprintf("urn:uuid:%s-%s-%s-%s-%s", hx[0:8], hx[8:12], hx[12:16], hx[16:20], hx[20:32])
}

func isValidURNUUID(s string) bool {
	if !strings.HasPrefix(s, "urn:uuid:") {
		return false
	}
	id := strings.TrimPrefix(s, "urn:uuid:")
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if id[i] != '-' {
				return false
			}
			continue
		}
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
