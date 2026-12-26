package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/verify"
)

func cmdVerify(args []string) (int, error) {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	seed := fs.Uint64("seed", 1, "deterministic PRNG seed")
	trials := fs.Int("trials", 64, "property trials per verify block")
	maxSteps := fs.Int("max-steps", 0, "optional step limit per trial")
	replay := fs.String("replay", "", "optional lcv1_ counterexample replay token")
	filter := fs.String("filter", "", "substring filter on verify name")
	includeTests := fs.Bool("include-tests", false, "also execute test \"...\" blocks")
	emitTLA := fs.String("emit-tla", "", "export TLC-ready .tla + .cfg model files into dir")
	emitLean := fs.String("emit-lean", "", "export Lean 4 .lean proof-obligation module into dir")
	asJSON := fs.Bool("json", false, "print verification report as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}
	src, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}
	mod, diags, err := frontend.Compile(inFile, src)
	if err != nil {
		if len(diags) > 0 {
			return 1, fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return 1, err
	}

	rep, err := verify.VerifyModule(mod, verify.Options{
		Seed:             *seed,
		Trials:           *trials,
		MaxStepsPerTrial: *maxSteps,
		ReplayToken:      *replay,
		Filter:           *filter,
		IncludeTests:     *includeTests,
		EmitTLADir:       *emitTLA,
		EmitLeanDir:      *emitLean,
	})
	if err != nil {
		return 1, err
	}

	contractRep, cerr := verify.CheckModuleContracts(mod, src)
	if cerr != nil {
		return 1, cerr
	}

	if *asJSON {
		payload := struct {
			*verify.ModuleReport
			Contracts *verify.ContractReport `json:"contracts,omitempty"`
		}{
			ModuleReport: rep,
			Contracts:    contractRep,
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		fmt.Print(rep.Format())
		if rep.Ledger != nil {
			fmt.Printf("  ledger: static_proven=%d unproven=%d states=%d lasso_violations=%d\n",
				len(rep.Ledger.ProvenStatic), len(rep.Ledger.UnprovenObligations),
				rep.Ledger.ModelCheckedStates, len(rep.Ledger.LassoViolations))
		}
		if contractRep != nil {
			fmt.Printf("  contracts: total=%d proven_static=%d counterexamples=%d runtime_guards=%d guards_elided=%d attenuation_ok=%v\n",
				contractRep.Summary.TotalObligations, contractRep.Summary.ProvenStatic,
				contractRep.Summary.Counterexamples, contractRep.Summary.RuntimeGuards,
				contractRep.Summary.GuardsElided, contractRep.Summary.AttenuationOK)
		}
		if len(rep.TLAFiles) > 0 {
			fmt.Printf("  tla+:   %v\n", rep.TLAFiles)
		}
		if rep.LeanFile != "" {
			fmt.Printf("  lean4:  %s\n", rep.LeanFile)
		}
	}
	contractsOK := contractRep == nil || (contractRep.Summary.Counterexamples == 0 && contractRep.Summary.AttenuationOK)
	hasChecks := len(rep.Reports) > 0 || (contractRep != nil && (contractRep.Summary.TotalObligations > 0 || contractRep.Attenuation != nil))
	if rep.Failed > 0 || !contractsOK || !hasChecks {
		return 1, nil
	}
	return 0, nil
}
