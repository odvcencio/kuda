package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/dsl/eos"
)

func cmdEOS(args []string) (int, error) {
	if len(args) == 0 {
		return 2, fmt.Errorf("usage: kuda eos <verify|compile> <file.eos> [--vram-budget bytes] [--lean-out file] [--out-dir dir] [--json]")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "verify":
		return cmdEOSVerify(rest)
	case "compile":
		return cmdEOSCompile(rest)
	default:
		return 2, fmt.Errorf("unknown eos subcommand %q (expected verify or compile)", sub)
	}
}

func cmdEOSVerify(args []string) (int, error) {
	fs := flag.NewFlagSet("eos verify", flag.ContinueOnError)
	vramFlag := fs.String("vram-budget", "", "optional VRAM budget override (bytes or unit like 64MiB)")
	leanOut := fs.String("lean-out", "", "optional path to write Lean 4 theorem module (.lean)")
	asJSON := fs.Bool("json", false, "output verification report as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	raw, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}
	prog, diags, err := eos.Parse(inFile, raw)
	if err != nil {
		return 1, fmt.Errorf("parse %s: %w (diags=%d)", inFile, err, len(diags))
	}

	var budget eos.BudgetOptions
	if s := strings.TrimSpace(*vramFlag); s != "" {
		v, ok := eos.ParseByteSize(s)
		if !ok || v <= 0 {
			return 2, fmt.Errorf("invalid --vram-budget=%q", s)
		}
		budget.MaxVRAMBytes = v
	}

	rep, err := eos.VerifyGraph(prog, nil, eos.VerifyOptions{Budget: budget})
	if err != nil {
		return 1, err
	}
	if *leanOut != "" {
		if err := os.MkdirAll(filepath.Dir(*leanOut), 0o755); err != nil {
			return 1, err
		}
		if err := os.WriteFile(*leanOut, []byte(rep.LeanSource), 0o644); err != nil {
			return 1, err
		}
		rep.LeanPath = *leanOut
	}

	if *asJSON {
		out, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(out))
	} else {
		fmt.Printf("eos verify %s: ok=%v weights=%d B kv=%d B transient=%d B saved=%d B total=%d B within_budget=%v lean_theorems=%d lean_sha256=%s\n",
			inFile, rep.OK,
			rep.Memory.WeightBytes, rep.Memory.KVCacheBytes,
			rep.Memory.TransientPeakBytes, rep.Memory.SavedTransientBytes,
			rep.Memory.TotalBytes, rep.Memory.WithinBudget,
			rep.LeanTheoremCount, shortHash(rep.LeanSHA256))
		for _, v := range rep.Memory.Violations {
			fmt.Fprintf(os.Stderr, "  vram violation: %s\n", v)
		}
		for _, sc := range rep.Shapes {
			if !sc.OK {
				fmt.Fprintf(os.Stderr, "  shape fail [%s] %s: %s (%s)\n", sc.Kind, sc.Subject, sc.Formula, sc.Reason)
			}
		}
		if rep.LeanPath != "" {
			fmt.Printf("  lean4: %s\n", rep.LeanPath)
		}
	}

	if !rep.OK {
		return 1, nil
	}
	return 0, nil
}

func cmdEOSCompile(args []string) (int, error) {
	fs := flag.NewFlagSet("eos compile", flag.ContinueOnError)
	outDir := fs.String("out-dir", "", "output directory for 6-target artifacts + .mll.receipt.json")
	cudaTarget := fs.String("cuda-target", "sm_90", "CUDA PTX target arch (sm_80, sm_89, sm_90, sm_120)")
	vramFlag := fs.String("vram-budget", "", "optional VRAM budget override (bytes or unit like 64MiB)")
	asJSON := fs.Bool("json", false, "output compilation summary as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	raw, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}
	prog, diags, err := eos.Parse(inFile, raw)
	if err != nil {
		return 1, fmt.Errorf("parse %s: %w (diags=%d)", inFile, err, len(diags))
	}

	var budget eos.BudgetOptions
	if s := strings.TrimSpace(*vramFlag); s != "" {
		v, ok := eos.ParseByteSize(s)
		if !ok || v <= 0 {
			return 2, fmt.Errorf("invalid --vram-budget=%q", s)
		}
		budget.MaxVRAMBytes = v
	}

	dest := *outDir
	if dest == "" {
		dest = defaultStem(inFile) + "_eos"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	bundle, err := eos.CompileAll(ctx, prog, eos.CompileOptions{
		OutDir:     dest,
		CUDATarget: *cudaTarget,
		Budget:     budget,
	})
	if err != nil {
		return 1, err
	}

	if *asJSON {
		out, err := json.MarshalIndent(bundle, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(out))
	} else {
		fmt.Printf("eos compile %s -> %s (ptx=%d B [%s] msl=%d B glsl=%d B wgsl=%d B c23_zero_alloc=%v c23_elf=%d B wasm=%d B [%d B gz] lean_theorems=%d compile=%.2f ms)\n",
			inFile, dest,
			len(bundle.PTX), bundle.PTXTarget,
			len(bundle.MSL), len(bundle.GLSL450), len(bundle.WGSL),
			bundle.C23ZeroAlloc, bundle.C23BinBytes,
			bundle.WasmRawBytes, bundle.WasmGzBytes,
			bundle.Proof.LeanTheoremCount,
			float64(bundle.CompileTime.Microseconds())/1000.0)
	}

	if bundle.Proof != nil && !bundle.Proof.OK {
		return 1, nil
	}
	return 0, nil
}
