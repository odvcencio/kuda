package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/stdlib"
)

func buildFactsSummary(receipt *ir.Receipt, forceZeroAlloc bool) attest.FactsSummary {
	var fs attest.FactsSummary
	if receipt == nil {
		return fs
	}
	zeroAlloc := true
	syscallFree := true
	for _, f := range receipt.Functions {
		fs.FunctionCount++
		if f.Effects.Allocates != nil {
			zeroAlloc = false
		}
		if f.Effects.Syscall != nil {
			syscallFree = false
		}
		if f.Codegen != nil {
			fs.CodeBytes += f.Codegen.CodeBytes
			if f.Codegen.FrameBytes > fs.MaxFrameBytes {
				fs.MaxFrameBytes = f.Codegen.FrameBytes
			}
			if f.Codegen.SpillSlots > fs.MaxSpillSlots {
				fs.MaxSpillSlots = f.Codegen.SpillSlots
			}
			for _, lp := range f.Codegen.Loops {
				if lp.Vectorized {
					fs.SIMDLoops++
				}
			}
		}
	}
	if forceZeroAlloc {
		fs.ZeroAlloc = true
	} else {
		fs.ZeroAlloc = zeroAlloc && len(receipt.Functions) > 0
	}
	fs.SyscallFree = syscallFree && len(receipt.Functions) > 0
	return fs
}

type attestMeta struct {
	Platform      string
	Toolchain     string
	TargetRuntime string
}

func emitAttestationFiles(artifactPath string, artifactBytes []byte, target string, mod *ir.Module, receipt *ir.Receipt, forceZeroAlloc bool, inFile string, src []byte, proj *pkg.Project) (slsaPath, sbomPath string, err error) {
	return emitAttestationFilesWithMeta(artifactPath, artifactBytes, target, mod, receipt, forceZeroAlloc, inFile, src, proj, attestMeta{})
}

func emitAttestationFilesWithMeta(artifactPath string, artifactBytes []byte, target string, mod *ir.Module, receipt *ir.Receipt, forceZeroAlloc bool, inFile string, src []byte, proj *pkg.Project, meta attestMeta) (slsaPath, sbomPath string, err error) {
	ev := attest.BuildEvidence{
		ArtifactName:    filepath.Base(artifactPath),
		ArtifactBytes:   artifactBytes,
		Target:          target,
		TargetRuntime:   meta.TargetRuntime,
		Platform:        meta.Platform,
		Toolchain:       meta.Toolchain,
		CompilerName:    "kuda",
		CompilerVersion: pkg.CompilerVersion,
		BuilderID:       attest.DefaultBuilderID,
		ModuleName:      mod.Package,
		WireContracts:   len(mod.Structs),
		Facts:           buildFactsSummary(receipt, forceZeroAlloc),
	}
	if receipt != nil {
		ev.Capabilities = append([]string(nil), receipt.Capabilities...)
		if len(receipt.WireLayouts) > 0 {
			ev.WireContracts = len(receipt.WireLayouts)
		}
	}
	if (target == "c23" || target == "gopkg") && (meta.Toolchain == "" || meta.Toolchain == "ftlc") {
		if ftlcPath, ferr := c23.FindFTLC(); ferr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			ev.FTLCVersion = runOneLine(ctx, ftlcPath, "--version")
			cancel()
		}
	}
	if proj != nil {
		if proj.Manifest != nil {
			ev.ModuleName = proj.Manifest.Package.Name
			ev.ModuleVersion = proj.Manifest.Package.Version
		}
		if proj.ManifestPath != "" {
			if mBytes, merr := os.ReadFile(proj.ManifestPath); merr == nil {
				ev.ManifestPath = pkg.DefaultManifestFile
				ev.ManifestBytes = mBytes
			}
		}
		for _, lp := range proj.Packages {
			if lp.IsStd {
				if raw, ok := stdlib.Source(lp.Name); ok {
					ev.StdlibModules = append(ev.StdlibModules, attest.SourceFile{
						Path:    "std." + strings.TrimPrefix(strings.TrimPrefix(lp.Name, "std::"), "std."),
						Name:    "std." + strings.TrimPrefix(strings.TrimPrefix(lp.Name, "std::"), "std."),
						Content: raw,
					})
				}
				continue
			}
			isDep := proj.Manifest != nil && lp.Name != proj.Manifest.Package.Name
			for _, f := range lp.Files {
				raw := lp.Sources[f]
				rel := f
				if r, rerr := filepath.Rel(proj.RootDir, f); rerr == nil && !strings.HasPrefix(r, "..") {
					rel = filepath.ToSlash(r)
				} else {
					rel = filepath.Base(f)
				}
				sf := attest.SourceFile{
					Path:    rel,
					Name:    lp.Name,
					Content: raw,
				}
				if isDep {
					ev.LocalDeps = append(ev.LocalDeps, sf)
				} else {
					ev.Sources = append(ev.Sources, sf)
				}
			}
		}
	} else if inFile != "" {
		ev.Sources = append(ev.Sources, attest.SourceFile{
			Path:    filepath.Base(inFile),
			Name:    mod.Package,
			Content: src,
		})
	}

	_, slsaJSON, err := attest.GenerateProvenance(ev)
	if err != nil {
		return "", "", fmt.Errorf("generate SLSA provenance: %w", err)
	}
	_, sbomJSON, err := attest.GenerateSBOM(ev)
	if err != nil {
		return "", "", fmt.Errorf("generate CycloneDX SBOM: %w", err)
	}

	slsaPath = artifactPath + ".slsa.json"
	sbomPath = artifactPath + ".cdx.json"
	if err := os.MkdirAll(filepath.Dir(slsaPath), 0o755); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(slsaPath, slsaJSON, 0o644); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(sbomPath, sbomJSON, 0o644); err != nil {
		return "", "", err
	}
	return slsaPath, sbomPath, nil
}

func digestGoPkgDir(dir string) ([]byte, map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	files := make(map[string][]byte)
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".s") {
			raw, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				return nil, nil, err
			}
			files[name] = raw
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var manifest strings.Builder
	for _, name := range names {
		fmt.Fprintf(&manifest, "%s %s\n", attest.SHA256Hex(files[name]), name)
	}
	return []byte(manifest.String()), files, nil
}

type verifyReceiptReport struct {
	OK         bool                  `json:"ok"`
	Artifact   string                `json:"artifact"`
	Target     string                `json:"target"`
	Provenance *attest.VerifyResult  `json:"provenance"`
	SBOMValid  *bool                 `json:"sbom_valid,omitempty"`
	SBOMError  string                `json:"sbom_error,omitempty"`
	Audit      *attest.ArtifactAudit `json:"audit,omitempty"`
	AuditError string                `json:"audit_error,omitempty"`
}

func cmdVerifyReceipt(args []string) (int, error) {
	fs := flag.NewFlagSet("verify-receipt", flag.ContinueOnError)
	sbomPath := fs.String("sbom", "", "optional CycloneDX 1.5 SBOM (*.cdx.json) to validate")
	targetFlag := fs.String("target", "", "override artifact kind: auto, elf, macho, pe, wasm32, js, or gopkg")
	allowImports := fs.String("allow-import", "", "comma-separated allowed WASM import names")
	asJSON := fs.Bool("json", false, "output verification report as JSON")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 1, err
	}
	if len(pos) < 2 {
		return 1, fmt.Errorf("usage: kuda verify-receipt <artifact|gopkg-dir> <file.slsa.json> [--sbom file.cdx.json] [--allow-import ...] [--json]")
	}
	artPath := pos[0]
	slsaPath := pos[1]

	slsaJSON, err := os.ReadFile(slsaPath)
	if err != nil {
		return 1, fmt.Errorf("read provenance %s: %w", slsaPath, err)
	}

	info, err := os.Stat(artPath)
	if err != nil {
		return 1, fmt.Errorf("stat artifact %s: %w", artPath, err)
	}

	var artBytes []byte
	var goPkgFiles map[string][]byte
	target := strings.ToLower(strings.TrimSpace(*targetFlag))
	if info.IsDir() {
		artBytes, goPkgFiles, err = digestGoPkgDir(artPath)
		if err != nil {
			return 1, fmt.Errorf("read gopkg dir %s: %w", artPath, err)
		}
		if target == "" {
			target = "gopkg"
		}
	} else {
		artBytes, err = os.ReadFile(artPath)
		if err != nil {
			return 1, fmt.Errorf("read artifact %s: %w", artPath, err)
		}
		if target == "" {
			ext := strings.ToLower(filepath.Ext(artPath))
			switch ext {
			case ".wasm":
				target = "wasm32"
			case ".js", ".mjs":
				target = "js"
			default:
				target = "auto"
			}
		}
	}

	rep := verifyReceiptReport{
		OK:       true,
		Artifact: filepath.Base(artPath),
		Target:   target,
	}

	vres, verr := attest.VerifyProvenance(artBytes, slsaJSON)
	if verr != nil {
		rep.OK = false
		if vres == nil {
			vres = &attest.VerifyResult{Valid: false, Errors: []string{verr.Error()}}
		}
	} else if !vres.Valid {
		rep.OK = false
	}
	rep.Provenance = vres

	if *sbomPath != "" {
		sbomJSON, err := os.ReadFile(*sbomPath)
		valid := false
		if err != nil {
			rep.SBOMError = err.Error()
			rep.OK = false
		} else if serr := attest.ValidateSBOM(sbomJSON); serr != nil {
			rep.SBOMError = serr.Error()
			rep.OK = false
		} else {
			valid = true
		}
		rep.SBOMValid = &valid
	}

	var audit *attest.ArtifactAudit
	var aerr error
	switch target {
	case "auto", "elf", "c23", "macho", "macho64", "pe", "pe32+":
		audit, aerr = attest.AuditBinaryAuto(artBytes)
		if aerr == nil && audit != nil && target == "auto" {
			rep.Target = audit.Kind
		}
	case "wasm", "wasm32":
		var allowed []string
		for _, s := range strings.Split(*allowImports, ",") {
			if s = strings.TrimSpace(s); s != "" {
				allowed = append(allowed, s)
			}
		}
		audit, aerr = attest.AuditWASM(artBytes, allowed)
	case "js":
		audit, aerr = attest.AuditJS(string(artBytes))
	case "gopkg":
		if goPkgFiles == nil {
			aerr = fmt.Errorf("gopkg target requires a directory")
		} else {
			audit, aerr = attest.AuditGoPkg(goPkgFiles)
		}
	default:
		aerr = fmt.Errorf("unsupported --target=%q (expected auto, elf, macho, pe, wasm32, js, or gopkg)", target)
	}
	if aerr != nil {
		rep.AuditError = aerr.Error()
		rep.OK = false
	} else {
		rep.Audit = audit
		if !audit.OK {
			rep.OK = false
		}
	}

	if *asJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		status := "PASS"
		if !rep.OK {
			status = "FAIL"
		}
		fmt.Printf("verify-receipt %s (%s, target=%s)\n", status, rep.Artifact, rep.Target)
		if rep.Provenance != nil {
			fmt.Printf("  provenance: valid=%v digest=%s\n", rep.Provenance.Valid, rep.Provenance.ActualSHA256)
			for _, e := range rep.Provenance.Errors {
				fmt.Printf("    error: %s\n", e)
			}
		}
		if rep.SBOMValid != nil {
			fmt.Printf("  sbom: ok=%v", *rep.SBOMValid)
			if rep.SBOMError != "" {
				fmt.Printf(" error=%s", rep.SBOMError)
			}
			fmt.Println()
		}
		if rep.Audit != nil {
			fmt.Printf("  audit(%s): ok=%v findings=%d\n", rep.Audit.Kind, rep.Audit.OK, len(rep.Audit.Findings))
			for _, f := range rep.Audit.Findings {
				fmt.Printf("    [%s] %s: %s\n", f.Severity, f.Check, f.Message)
			}
		} else if rep.AuditError != "" {
			fmt.Printf("  audit: error=%s\n", rep.AuditError)
		}
	}

	if !rep.OK {
		return 1, nil
	}
	return 0, nil
}
