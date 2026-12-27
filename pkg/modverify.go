package pkg

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// SealedModuleVersion identifies the canonical .kdmod bundle format version.
const SealedModuleVersion = 1

// DepPolicy defines caller-enforced ceilings evaluated by VerifyModule.
type DepPolicy struct {
	Caps           []string
	HasCaps        bool
	Pure           bool
	AllowUnsafe    bool
	MaxArenaBytes  int64
	MaxDiskWrite   int64
	RequireNoPanic bool
}

// CapabilityCertificate records the compiler-derived capability and purity proof
// embedded in a signed .kdmod bundle. VerifyModule always re-derives and verifies
// this certificate directly from source bytes rather than trusting header claims.
type CapabilityCertificate struct {
	Pure             bool     `json:"pure"`
	Uses             []string `json:"uses,omitempty"`
	UnsafeRows       []string `json:"unsafe_rows,omitempty"`
	MaxArenaBytes    int64    `json:"max_arena_bytes,omitempty"`
	MaxDiskWrite     int64    `json:"max_disk_write,omitempty"`
	HasNoPanic       bool     `json:"has_no_panic,omitempty"`
	ShareableTypes   []string `json:"shareable_types,omitempty"`
	ZeroBuildScripts bool     `json:"zero_build_scripts"`
	ZeroAmbientInit  bool     `json:"zero_ambient_init"`
}

// SealedModule is a cryptographically signed, build-script-free .kdmod module archive.
type SealedModule struct {
	Version       int                   `json:"version"`
	Name          string                `json:"name"`
	ModuleVersion string                `json:"module_version"`
	MerkleRoot    string                `json:"merkle_root"`
	Files         map[string][]byte     `json:"files"`
	Certificate   CapabilityCertificate `json:"certificate"`
	SignerPubKey  []byte                `json:"signer_pub_key,omitempty"`
	Signature     []byte                `json:"signature,omitempty"`
}

// ModuleSafetyVerdict summarizes cryptographic, structural, and compiler-proven
// safety checks produced by VerifyModule.
type ModuleSafetyVerdict struct {
	ProvenBenign     bool
	Pure             bool
	SignatureValid   bool
	MerkleValid      bool
	ZeroBuildScripts bool
	ZeroAmbientInit  bool
	EffectiveUses    []string
	UnsafeRows       []string
	TransitiveBlame  []string
	Findings         []string
}

var forbiddenHookBasenames = map[string]bool{
	"build.rs":       true,
	"makefile":       true,
	"gnumakefile":    true,
	"cmakelists.txt": true,
	"setup.py":       true,
	"preinstall":     true,
	"install":        true,
	"postinstall":    true,
	"prepare":        true,
}

var forbiddenHookExts = map[string]bool{
	".sh":    true,
	".bash":  true,
	".zsh":   true,
	".fish":  true,
	".py":    true,
	".js":    true,
	".mjs":   true,
	".cjs":   true,
	".ts":    true,
	".ps1":   true,
	".bat":   true,
	".cmd":   true,
	".exe":   true,
	".so":    true,
	".dylib": true,
	".dll":   true,
	".o":     true,
	".a":     true,
}

func isForbiddenHookFile(relPath string) bool {
	base := strings.ToLower(filepath.Base(relPath))
	if forbiddenHookBasenames[base] {
		return true
	}
	if strings.HasPrefix(base, "postinstall") || strings.HasPrefix(base, "preinstall") || strings.HasPrefix(base, "build.") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(base))
	return forbiddenHookExts[ext]
}

// PackModule packs a Kuda module directory into a signed, build-script-free
// SealedModule with a compiler-derived CapabilityCertificate.
func PackModule(dir string, signer ed25519.PrivateKey) (*SealedModule, error) {
	if len(signer) != ed25519.PrivateKeySize {
		return nil, errors.New("KD4306: PackModule requires a valid ed25519 private key")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("stat module dir %s: %w", dir, err)
	}

	files := make(map[string][]byte)
	var forbidden []string
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == ".kuda" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if isForbiddenHookFile(relSlash) {
			forbidden = append(forbidden, relSlash)
			return nil
		}
		if filepath.Base(relSlash) == DefaultManifestFile || strings.HasSuffix(relSlash, ".kd") {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[relSlash] = data
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk module dir %s: %w", dir, err)
	}
	if len(forbidden) > 0 {
		sort.Strings(forbidden)
		return nil, fmt.Errorf("KD4306: module contains forbidden build/install hook script(s): %v", forbidden)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("module dir %s contains no %s or .kd files", dir, DefaultManifestFile)
	}

	var manifest *Manifest
	if raw, ok := files[DefaultManifestFile]; ok {
		manifest, err = ParseManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", DefaultManifestFile, err)
		}
	} else {
		manifest = DefaultManifest(dir)
	}

	cert, err := deriveCertificateFromFiles(manifest, files)
	if err != nil {
		return nil, err
	}
	if !cert.ZeroAmbientInit {
		return nil, fmt.Errorf("KD4306: module %s contains forbidden ambient initializer", manifest.Package.Name)
	}

	pub := signer.Public().(ed25519.PublicKey)
	bundle := &SealedModule{
		Version:       SealedModuleVersion,
		Name:          manifest.Package.Name,
		ModuleVersion: manifest.Package.Version,
		MerkleRoot:    computeFilesMerkleRoot(files),
		Files:         files,
		Certificate:   cert,
		SignerPubKey:  append([]byte(nil), pub...),
	}
	bundle.Signature = ed25519.Sign(signer, canonicalSignBytes(bundle))
	return bundle, nil
}

// Marshal deterministically serializes bundle to JSON bytes.
func (m *SealedModule) Marshal() ([]byte, error) {
	if m == nil {
		return nil, errors.New("cannot marshal nil SealedModule")
	}
	return json.Marshal(m)
}

// UnmarshalSealedModule decodes and validates the basic envelope of a .kdmod archive.
func UnmarshalSealedModule(data []byte) (*SealedModule, error) {
	var m SealedModule
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("unmarshal .kdmod: %w", err)
	}
	if m.Version != SealedModuleVersion {
		return nil, fmt.Errorf("unsupported .kdmod version %d (expected %d)", m.Version, SealedModuleVersion)
	}
	if m.Name == "" || len(m.Files) == 0 {
		return nil, errors.New("invalid .kdmod: missing name or files")
	}
	return &m, nil
}

// VerifyModule verifies signature, Merkle integrity, zero hook scripts,
// re-compiles .kd sources to re-derive the true CapabilityCertificate (never
// trusting publisher metadata), and checks caller policy ceilings.
func VerifyModule(bundle *SealedModule, pubKey ed25519.PublicKey, policy DepPolicy) (*ModuleSafetyVerdict, error) {
	verdict := &ModuleSafetyVerdict{}
	if bundle == nil {
		verdict.Findings = append(verdict.Findings, "KD4306: nil SealedModule")
		return verdict, errors.New("KD4306: nil SealedModule")
	}

	var unsafeErrs []string
	var policyErrs []string

	// 1. Reject any build/install hook scripts or binaries inside the archive.
	var forbidden []string
	for rel := range bundle.Files {
		if isForbiddenHookFile(rel) {
			forbidden = append(forbidden, rel)
		}
	}
	sort.Strings(forbidden)
	if len(forbidden) > 0 {
		unsafeErrs = append(unsafeErrs, fmt.Sprintf("forbidden build/install hook script(s): %v", forbidden))
	} else {
		verdict.ZeroBuildScripts = true
	}

	// 2. Verify Merkle root integrity across all bundled files.
	actualMerkle := computeFilesMerkleRoot(bundle.Files)
	if len(actualMerkle) == len(bundle.MerkleRoot) &&
		subtle.ConstantTimeCompare([]byte(actualMerkle), []byte(bundle.MerkleRoot)) == 1 {
		verdict.MerkleValid = true
	} else {
		unsafeErrs = append(unsafeErrs, fmt.Sprintf("merkle root mismatch: claimed=%s actual=%s", bundle.MerkleRoot, actualMerkle))
	}

	// 3. Verify Ed25519 signature against the canonical bundle digest.
	if len(pubKey) != ed25519.PublicKeySize {
		unsafeErrs = append(unsafeErrs, "invalid ed25519 public key length")
	} else if len(bundle.SignerPubKey) > 0 && !bytes.Equal(bundle.SignerPubKey, pubKey) {
		unsafeErrs = append(unsafeErrs, "bundle signer public key does not match trusted key")
	} else if len(bundle.Signature) != ed25519.SignatureSize ||
		!ed25519.Verify(pubKey, canonicalSignBytes(bundle), bundle.Signature) {
		unsafeErrs = append(unsafeErrs, "invalid ed25519 signature")
	} else {
		verdict.SignatureValid = true
	}

	// 4. Re-parse & re-compile bundled sources to independently derive the true certificate.
	manifest := &Manifest{Package: PackageMeta{Name: bundle.Name, Version: bundle.ModuleVersion}}
	if raw, ok := bundle.Files[DefaultManifestFile]; ok {
		if pm, err := ParseManifest(raw); err == nil {
			manifest = pm
		} else {
			unsafeErrs = append(unsafeErrs, fmt.Sprintf("invalid %s: %v", DefaultManifestFile, err))
		}
	}
	actualCert, err := deriveCertificateFromFiles(manifest, bundle.Files)
	if err != nil {
		unsafeErrs = append(unsafeErrs, fmt.Sprintf("source verification compile failed: %v", err))
	} else {
		verdict.ZeroAmbientInit = actualCert.ZeroAmbientInit
		verdict.Pure = actualCert.Pure
		verdict.EffectiveUses = sortedCopy(actualCert.Uses)
		verdict.UnsafeRows = sortedCopy(actualCert.UnsafeRows)

		if !actualCert.ZeroAmbientInit {
			unsafeErrs = append(unsafeErrs, "forbidden ambient initializer detected in source")
		}

		// 5. Reject forged or understated publisher capability certificates.
		if bundle.Certificate.Pure && !actualCert.Pure {
			unsafeErrs = append(unsafeErrs, fmt.Sprintf("forged certificate claims pure=true, but source uses %v", actualCert.Uses))
		}
		claimedUses := parseUsesRows(bundle.Certificate.Uses)
		for _, u := range parseUsesRows(actualCert.Uses) {
			if !ir.UsesSubsumes(claimedUses, u) {
				unsafeErrs = append(unsafeErrs, fmt.Sprintf("forged certificate omits source capability %s", u.String()))
			}
		}
		claimedUnsafe := parseUsesRows(bundle.Certificate.UnsafeRows)
		for _, u := range parseUsesRows(actualCert.UnsafeRows) {
			if !ir.UsesSubsumes(claimedUnsafe, u) {
				unsafeErrs = append(unsafeErrs, fmt.Sprintf("forged certificate omits source unsafe capability %s", u.String()))
			}
		}
		if bundle.Certificate.HasNoPanic && !actualCert.HasNoPanic {
			unsafeErrs = append(unsafeErrs, "forged certificate claims has_no_panic=true")
		}
		if bundle.Certificate.MaxArenaBytes > 0 && actualCert.MaxArenaBytes > bundle.Certificate.MaxArenaBytes {
			unsafeErrs = append(unsafeErrs, fmt.Sprintf("forged certificate understates max_arena_bytes (%d < %d)",
				bundle.Certificate.MaxArenaBytes, actualCert.MaxArenaBytes))
		}

		// 6. Enforce caller DepPolicy ceilings (default-deny unsafe).
		if !policy.AllowUnsafe && len(actualCert.UnsafeRows) > 0 {
			unsafeErrs = append(unsafeErrs, fmt.Sprintf("unapproved unsafe capability %v (allow_unsafe=false)", actualCert.UnsafeRows))
		}
		if policy.Pure && !actualCert.Pure {
			policyErrs = append(policyErrs, fmt.Sprintf("module uses %v, violating pure=true policy", actualCert.Uses))
		}
		if policy.HasCaps {
			allowed := parseUsesRows(policy.Caps)
			for _, u := range parseUsesRows(actualCert.Uses) {
				if ir.UsesSubsumes(allowed, u) {
					continue
				}
				if isUnsafePath(u.Path) {
					unsafeErrs = append(unsafeErrs, fmt.Sprintf("module uses %s, exceeding caps %v", u.String(), policy.Caps))
				} else {
					policyErrs = append(policyErrs, fmt.Sprintf("module uses %s, exceeding caps %v", u.String(), policy.Caps))
				}
			}
		}
		if policy.MaxArenaBytes > 0 && actualCert.MaxArenaBytes > policy.MaxArenaBytes {
			policyErrs = append(policyErrs, fmt.Sprintf("max_arena_bytes %d exceeds policy ceiling %d", actualCert.MaxArenaBytes, policy.MaxArenaBytes))
		}
		if policy.MaxDiskWrite > 0 && actualCert.MaxDiskWrite > policy.MaxDiskWrite {
			policyErrs = append(policyErrs, fmt.Sprintf("max_disk_write %d exceeds policy ceiling %d", actualCert.MaxDiskWrite, policy.MaxDiskWrite))
		}
		if policy.RequireNoPanic && !actualCert.HasNoPanic {
			policyErrs = append(policyErrs, "module lacks @no_panic across all exported functions")
		}
	}

	verdict.Findings = append(verdict.Findings, unsafeErrs...)
	verdict.Findings = append(verdict.Findings, policyErrs...)
	if len(unsafeErrs) == 0 && len(policyErrs) == 0 {
		verdict.ProvenBenign = true
		return verdict, nil
	}
	switch {
	case len(unsafeErrs) > 0 && len(policyErrs) > 0:
		return verdict, fmt.Errorf("KD4306 / KD4305: module %s failed safety verification: %s",
			bundle.Name, strings.Join(verdict.Findings, "; "))
	case len(unsafeErrs) > 0:
		return verdict, fmt.Errorf("KD4306: module %s failed safety verification: %s",
			bundle.Name, strings.Join(verdict.Findings, "; "))
	default:
		return verdict, fmt.Errorf("KD4305: module %s violates dependency policy: %s",
			bundle.Name, strings.Join(verdict.Findings, "; "))
	}
}

func computeFilesMerkleRoot(files map[string][]byte) string {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	h := sha256.New()
	h.Write([]byte("kuda.kdmod.merkle.v1\n"))
	for _, p := range paths {
		fmt.Fprintf(h, "%s:%s\n", p, HashBytes(files[p]))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func canonicalSignBytes(b *SealedModule) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "kuda.kdmod.sig.v1\nversion=%d\nname=%s\nmodule_version=%s\nmerkle=%s\n",
		b.Version, b.Name, b.ModuleVersion, b.MerkleRoot)
	fmt.Fprintf(h, "pure=%t\nzero_scripts=%t\nzero_ambient_init=%t\nhas_no_panic=%t\n",
		b.Certificate.Pure, b.Certificate.ZeroBuildScripts, b.Certificate.ZeroAmbientInit, b.Certificate.HasNoPanic)
	fmt.Fprintf(h, "max_arena=%d\nmax_disk=%d\n",
		b.Certificate.MaxArenaBytes, b.Certificate.MaxDiskWrite)
	fmt.Fprintf(h, "uses=%s\nunsafe=%s\nshareable=%s\n",
		strings.Join(sortedCopy(b.Certificate.Uses), ","),
		strings.Join(sortedCopy(b.Certificate.UnsafeRows), ","),
		strings.Join(sortedCopy(b.Certificate.ShareableTypes), ","))
	return h.Sum(nil)
}

func deriveCertificateFromFiles(manifest *Manifest, files map[string][]byte) (CapabilityCertificate, error) {
	paths := make([]string, 0, len(files))
	for p := range files {
		if strings.HasSuffix(p, ".kd") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		return CapabilityCertificate{}, errors.New("module contains no .kd source files")
	}

	asts := make([]*frontend.File, 0, len(paths))
	zeroAmbientInit := true
	usesSet := make(map[string]bool)
	unsafeSet := make(map[string]bool)
	shareableSet := make(map[string]bool)
	var maxArena, maxDisk, maxStack int64
	var maxThreads, pubFuncs, pubNoPanic int

	for _, p := range paths {
		af, _, err := frontend.Parse(p, files[p])
		if err != nil {
			return CapabilityCertificate{}, fmt.Errorf("parse %s: %w", p, err)
		}
		asts = append(asts, af)

		for _, g := range af.Globals {
			switch g.Value.(type) {
			case *frontend.CallExpr:
				zeroAmbientInit = false
			}
		}
		for _, sd := range af.Structs {
			if sd.Pub && hasASTAttr(sd.Attrs, "shareable") {
				shareableSet[sd.Name] = true
			}
		}
		for _, ed := range af.Enums {
			if ed.Pub && hasASTAttr(ed.Attrs, "shareable") {
				shareableSet[ed.Name] = true
			}
		}
		for _, ex := range af.Externs {
			for _, u := range ex.Uses {
				recordUsesRow(usesSet, unsafeSet, u.Path, u.Mode)
			}
		}
		for _, fn := range af.Funcs {
			if fn.Name == "init" || fn.Name == "__init" {
				zeroAmbientInit = false
			}
			if fn.Pub {
				pubFuncs++
				if hasASTAttr(fn.Attrs, "no_panic") {
					pubNoPanic++
				}
			}
			for _, u := range fn.Uses {
				recordUsesRow(usesSet, unsafeSet, u.Path, u.Mode)
			}
			applyASTBudgetAttrs(fn.Attrs, &maxArena, &maxThreads, &maxDisk, &maxStack)
		}
	}

	// Best-effort full Check+Lower to capture inferred transitive `uses` rows and folded budgets.
	merged := &frontend.File{
		Filename: manifest.Package.Name,
		Package:  manifest.Package.Name,
	}
	for _, af := range asts {
		merged.Caps = append(merged.Caps, af.Caps...)
		merged.Consts = append(merged.Consts, af.Consts...)
		merged.Globals = append(merged.Globals, af.Globals...)
		merged.Aliases = append(merged.Aliases, af.Aliases...)
		merged.Structs = append(merged.Structs, af.Structs...)
		merged.Enums = append(merged.Enums, af.Enums...)
		merged.Externs = append(merged.Externs, af.Externs...)
		merged.Funcs = append(merged.Funcs, af.Funcs...)
		merged.Decls = append(merged.Decls, af.Decls...)
	}
	if cf, diags := frontend.Check(merged, frontend.WithPtrSize(8)); len(diags) == 0 {
		if mod, err := frontend.Lower(cf); err == nil {
			for _, fn := range mod.Funcs {
				for _, u := range fn.Uses {
					recordUsesRow(usesSet, unsafeSet, u.Path, u.Mode.String())
				}
				applyIRBudgetAttrs(fn.Attrs, &maxArena, &maxThreads, &maxDisk, &maxStack)
			}
		}
	}

	uses := sortedKeys(usesSet)
	unsafeRows := sortedKeys(unsafeSet)
	return CapabilityCertificate{
		Pure:             len(uses) == 0 && len(unsafeRows) == 0,
		Uses:             uses,
		UnsafeRows:       unsafeRows,
		MaxArenaBytes:    maxArena,
		MaxDiskWrite:     maxDisk,
		HasNoPanic:       pubFuncs > 0 && pubNoPanic == pubFuncs,
		ShareableTypes:   sortedKeys(shareableSet),
		ZeroBuildScripts: true,
		ZeroAmbientInit:  zeroAmbientInit,
	}, nil
}
