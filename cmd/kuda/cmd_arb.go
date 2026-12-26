package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/odvcencio/kuda/dsl/arbiter"
)

func cmdArb(args []string) (int, error) {
	if len(args) < 1 {
		return 2, fmt.Errorf("usage: kuda arb <compile|verify|eval> <file.arb> [flags]")
	}
	sub := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]

	switch sub {
	case "compile":
		return cmdArbCompile(rest)
	case "verify":
		return cmdArbVerify(rest)
	case "eval":
		return cmdArbEval(rest)
	default:
		return 2, fmt.Errorf("unknown arb subcommand %q (expected compile, verify, or eval)", sub)
	}
}

func loadArbPolicy(path string) (*arbiter.Policy, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	p, diags, err := arbiter.Parse(path, src)
	if err != nil {
		if len(diags) > 0 {
			var lines []string
			for _, d := range diags {
				lines = append(lines, d.Error())
			}
			return nil, fmt.Errorf("parse %s:\n%s", path, strings.Join(lines, "\n"))
		}
		return nil, err
	}
	return p, nil
}

func cmdArbCompile(args []string) (int, error) {
	fs := flag.NewFlagSet("arb compile", flag.ContinueOnError)
	outDir := fs.String("out-dir", "", "output directory for C23, gopkg, and wasm32 artifacts")
	goPkg := fs.String("pkg", "", "optional Go package name override for gopkg")
	emitParity := fs.Bool("emit-parity-test", false, "emit parity and -race tests in gopkg")
	pureGo := fs.Bool("purego", false, "emit pure-Go only gopkg")
	skipC23Bin := fs.Bool("skip-c23-bin", false, "emit C23 source without running ftlc")
	asJSON := fs.Bool("json", false, "output compilation receipt as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	p, err := loadArbPolicy(inFile)
	if err != nil {
		return 1, err
	}

	if *outDir != "" {
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			return 1, err
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	bundle, err := arbiter.CompileAll(ctx, p, arbiter.CompileOptions{
		OutDir:         *outDir,
		GoPkgName:      *goPkg,
		EmitParityTest: *emitParity,
		PureGoOnly:     *pureGo,
		SkipC23Binary:  *skipC23Bin,
	})
	if err != nil {
		return 1, err
	}

	if *asJSON {
		raw, err := json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
		return 0, nil
	}

	asmCount := 0
	textBytes := 0
	if bundle.GoPkgResult != nil {
		asmCount = len(bundle.GoPkgResult.AsmKernels)
		textBytes = bundle.GoPkgResult.TotalTextBytes
	}
	fmt.Printf("arb compile %s (policy=%s)\n", inFile, p.Name)
	fmt.Printf("  c23:    elf=%d B zero_alloc=%v sha256=%s (%.2f ms)\n",
		bundle.C23BinBytes, bundle.C23ZeroAlloc, bundle.C23SHA256[:min(16, len(bundle.C23SHA256))],
		float64(bundle.C23Time.Microseconds())/1000.0)
	fmt.Printf("  gopkg:  asm_kernels=%d text=%d B (%.2f ms)\n",
		asmCount, textBytes, float64(bundle.GoPkgTime.Microseconds())/1000.0)
	fmt.Printf("  wasm32: raw=%d B gzip=%d B (%.2f ms)\n",
		bundle.WasmRawBytes, bundle.WasmGzBytes, float64(bundle.WasmTime.Microseconds())/1000.0)
	if *outDir != "" {
		fmt.Printf("  out:    %s\n", *outDir)
	}
	return 0, nil
}

func cmdArbVerify(args []string) (int, error) {
	fs := flag.NewFlagSet("arb verify", flag.ContinueOnError)
	emitTLA := fs.String("emit-tla", "", "directory to write TLC-ready .tla + .cfg files")
	emitLean := fs.String("emit-lean", "", "directory to write Lean 4 .lean proof file")
	maxStates := fs.Int("max-states", 0, "optional BFS state limit")
	asJSON := fs.Bool("json", false, "output proof summary as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	p, err := loadArbPolicy(inFile)
	if err != nil {
		return 1, err
	}

	proof, err := arbiter.VerifyPolicy(p, arbiter.VerifyOptions{
		EmitTLADir:  *emitTLA,
		EmitLeanDir: *emitLean,
		MaxStates:   *maxStates,
	})
	if err != nil {
		return 1, err
	}

	if *asJSON {
		raw, err := json.MarshalIndent(proof, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		fmt.Printf("arb verify %s (policy=%s) -> ok=%v\n", inFile, proof.PolicyName, proof.OK())
		fmt.Printf("  tla+:  safety=%v quiescent=%v states=%d edges=%d cycle=%v\n",
			proof.TLASafetyProved, proof.TLAQuiescentProved, proof.TLAStatesVisited, proof.TLAEdgesExplored, proof.TLACycleDetected)
		fmt.Printf("  lean4: contradiction_free=%v exhaustive=%v theorems=%d contradictions=%d\n",
			proof.LeanContradictionFree, proof.LeanExhaustive, proof.LeanTheoremCount, len(proof.Contradictions))
		for _, c := range proof.Contradictions {
			fmt.Printf("    contradiction: %s (%s) vs %s (%s): %s\n", c.RuleA, c.ActionA, c.RuleB, c.ActionB, c.Reason)
		}
		if len(proof.TLAPaths) > 0 {
			fmt.Printf("  tla_files: %v\n", proof.TLAPaths)
		}
		if proof.LeanPath != "" {
			fmt.Printf("  lean_file: %s\n", proof.LeanPath)
		}
	}

	if !proof.OK() {
		return 1, nil
	}
	return 0, nil
}

func cmdArbEval(args []string) (int, error) {
	fs := flag.NewFlagSet("arb eval", flag.ContinueOnError)
	inputJSON := fs.String("input", "{}", "JSON object mapping context field names to values")
	inputFile := fs.String("input-file", "", "path to JSON input object file")
	asJSON := fs.Bool("json", false, "output EvalReport as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	p, err := loadArbPolicy(inFile)
	if err != nil {
		return 1, err
	}
	_, spec, err := arbiter.Lower(p)
	if err != nil {
		return 1, err
	}

	rawInput := []byte(*inputJSON)
	if *inputFile != "" {
		rawInput, err = os.ReadFile(*inputFile)
		if err != nil {
			return 1, err
		}
	}
	var input map[string]any
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return 1, fmt.Errorf("parse input JSON: %w", err)
	}

	rep := arbiter.EvalReference(p, spec, input)
	if *asJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
		return 0, nil
	}
	fmt.Printf("arb eval %s (policy=%s): action=%s winning_rule=%d matched_count=%d arbitrace_hash=0x%016x matched=%v\n",
		inFile, rep.PolicyName, rep.Decision.Action, rep.Decision.WinningRule, rep.Decision.MatchedCount, rep.ArbitraceHash, rep.MatchedRules)
	return 0, nil
}
