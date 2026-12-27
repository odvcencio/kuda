package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/cellrun"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func cmdRun(args []string) (int, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	optLevel := fs.String("opt", "-O3", "ftlc optimization level")
	march := fs.String("march", "", "target microarchitecture")
	diffOpt := fs.Bool("diff-opt", false, "verify -O0 vs -O3 agreement before running")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache")
	mirOpt := fs.Bool("mir-opt", true, "run pure deterministic Typed MIR optimizer (ir.OptimizeModule) before running (default: true)")
	noMIROpt := fs.Bool("no-mir-opt", false, "disable default Typed MIR optimizer before running")
	optDCE := fs.Bool("opt-dce", false, "enable call-graph dead-function elimination with --mir-opt")
	proofOpt := fs.Bool("proof-opt", false, "run proof-guided optimization before running")
	inFile, progArgs, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	var mod *ir.Module
	var src []byte
	if isKudaProject(inFile) {
		var proj *pkg.Project
		mod, proj, err = compileProjectTarget(inFile, ir.TargetC23, *noCache)
		if err != nil {
			return 1, err
		}
		_ = proj
	} else {
		src, err = os.ReadFile(inFile)
		if err != nil {
			return 1, fmt.Errorf("read %s: %w", inFile, err)
		}
		if strings.Contains(string(src), "import std::") {
			tmpDir, terr := os.MkdirTemp("", "kuda-single-std-*")
			if terr != nil {
				return 1, terr
			}
			defer os.RemoveAll(tmpDir)
			srcDir := filepath.Join(tmpDir, "src")
			if merr := os.MkdirAll(srcDir, 0o755); merr != nil {
				return 1, merr
			}
			pkgName := defaultStem(inFile)
			manifest := fmt.Sprintf("[package]\nname = %q\nversion = \"0.1.0\"\n\n[targets]\nenabled = [\"c23\"]\n", pkgName)
			mPath := filepath.Join(tmpDir, pkg.DefaultManifestFile)
			if werr := os.WriteFile(mPath, []byte(manifest), 0o600); werr != nil {
				return 1, werr
			}
			if werr := os.WriteFile(filepath.Join(srcDir, "main.kd"), src, 0o600); werr != nil {
				return 1, werr
			}
			mod, _, err = pkg.CompileProject(mPath, pkg.Options{
				Target:              ir.TargetC23,
				PtrSize:             8,
				DisableCache:        true,
				EnforceCapabilities: true,
			})
			if err != nil {
				return 1, err
			}
		} else {
			compiled, rawDiags, cerr := frontend.CompileForTarget(inFile, src, ir.TargetC23)
			if cerr != nil {
				if len(rawDiags) > 0 {
					return 1, fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, rawDiags))
				}
				return 1, cerr
			}
			mod = compiled
		}
	}

	if _, perr := prepareModuleForEmit(mod, emitPrepOptions{
		MIROpt:   *mirOpt && !*noMIROpt,
		OptDCE:   *optDCE,
		ProofOpt: *proofOpt,
	}); perr != nil {
		return 1, perr
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	bopts := c23.BuildOptions{
		OptLevel:          *optLevel,
		March:             *march,
		VerifyAssertFacts: true,
		SourceBytes:       src,
	}
	if *diffOpt {
		dres, derr := c23.DiffOpt(ctx, mod, bopts, progArgs...)
		if derr != nil {
			return 1, fmt.Errorf("diff-opt: %w", derr)
		}
		if !dres.Agreed {
			return 1, fmt.Errorf("diff-opt mismatch:\n%s", dres.Output)
		}
	}

	res, err := c23.Run(ctx, mod, bopts, progArgs...)
	if err != nil {
		return 1, err
	}
	if res.Stdout != "" {
		os.Stdout.WriteString(res.Stdout)
	}
	if res.Stderr != "" {
		os.Stderr.WriteString(res.Stderr)
	}
	return res.ExitCode, nil
}

func cmdCellRun(args []string) (int, error) {
	fs := flag.NewFlagSet("cell-run", flag.ContinueOnError)
	optLevel := fs.String("opt", "-O3", "ftlc optimization level")
	network := fs.String("network", "none", "cells network policy: none, gateway, host")
	sealedBuild := fs.Bool("sealed-build", false, "compile inside an offline Tier-1 cells build cell")
	enableCap9P := fs.Bool("cap9p", false, "attach Plan 9 9P2000.L cap9p synthetic capability server")
	cap9pClockNS := fs.Int64("cap9p-clock-ns", 0, "optional frozen cap9p /clock nanosecond timestamp")
	diffOpt := fs.Bool("diff-opt", false, "verify ftlc --diff-opt (-O0 vs -O3) before sandbox execution")
	receiptPath := fs.String("receipt", "", "write .kdreceipt.json to path")
	outBin := fs.String("o", "", "save compiled static ELF copy to path")
	quiet := fs.Bool("quiet", false, "suppress sandbox telemetry footer (print only guest stdout/stderr)")
	inFile, progArgs, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	opts := cellrun.DefaultOptions()
	opts.OptLevel = *optLevel
	opts.NetworkMode = *network
	opts.SealedBuild = *sealedBuild
	opts.EnableCap9P = *enableCap9P
	opts.Cap9PClockFreezeNS = *cap9pClockNS
	opts.DiffOpt = *diffOpt
	opts.ReceiptPath = *receiptPath
	opts.BinaryOutputPath = *outBin
	opts.Args = progArgs

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	res, err := cellrun.RunFile(ctx, inFile, opts)
	if err != nil {
		return 1, err
	}

	if res.Stdout != "" {
		os.Stdout.WriteString(res.Stdout)
		if !strings.HasSuffix(res.Stdout, "\n") {
			os.Stdout.WriteString("\n")
		}
	}
	if res.Stderr != "" {
		os.Stderr.WriteString(res.Stderr)
	}
	if !*quiet {
		fmt.Fprint(os.Stderr, res.FormatSummary())
	}
	return res.ExitCode, nil
}

// parseInterspersed parses flags that appear before or after the single
// positional <file.kd> argument. Arguments after a literal "--" are passed
// verbatim to the guest program.
func parseInterspersed(fs *flag.FlagSet, args []string) (string, []string, error) {
	pos, guest, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return "", nil, err
	}
	if len(pos) < 1 {
		return "", nil, fmt.Errorf("missing input path")
	}
	return pos[0], append(pos[1:], guest...), nil
}

// parseInterspersedMulti parses flags interspersed with zero or more positional
// arguments. Arguments after a literal "--" are returned separately.
func parseInterspersedMulti(fs *flag.FlagSet, args []string) ([]string, []string, error) {
	var guest []string
	for i, a := range args {
		if a == "--" {
			guest = append([]string(nil), args[i+1:]...)
			args = args[:i]
			break
		}
	}
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	return positional, guest, nil
}
