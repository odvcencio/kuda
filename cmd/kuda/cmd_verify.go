package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func projectEntrySource(proj *pkg.Project) []byte {
	if proj == nil {
		return nil
	}
	lp := proj.PkgByName[proj.EntryPackage]
	if lp == nil {
		return nil
	}
	files := append([]string(nil), lp.Files...)
	sort.Strings(files)
	var b bytes.Buffer
	for _, f := range files {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.Write(lp.Sources[f])
	}
	return b.Bytes()
}

func loadVerifyTarget(inFile string, includeTests, noCache, locked bool) (*ir.Module, []byte, error) {
	target := enclosingPackage(inFile)
	if isKudaProject(target) {
		var ptrSize uint32 = 8
		if defaultProjectTarget(target) == ir.TargetWasm32 {
			ptrSize = 4
		}
		withTests := includeTests || strings.HasSuffix(filepath.Base(inFile), "_test.kd")
		opts := pkg.Options{
			PtrSize:             ptrSize,
			EnforceCapabilities: true,
			IncludeTests:        withTests,
			DisableCache:        noCache,
			Locked:              locked,
		}
		var (
			mod  *ir.Module
			proj *pkg.Project
			err  error
		)
		if info, serr := os.Stat(target); serr == nil && info.IsDir() {
			mod, proj, err = pkg.CompilePackage(target, opts)
		} else {
			mod, proj, err = pkg.CompileProject(target, opts)
		}
		if err != nil {
			return nil, nil, err
		}
		return mod, projectEntrySource(proj), nil
	}
	src, err := os.ReadFile(inFile)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", inFile, err)
	}
	mod, diags, err := pkg.CompileFileForTarget(inFile, src, 0)
	if err != nil {
		if len(diags) > 0 {
			return nil, nil, fmt.Errorf("compile %s:\n%s", inFile, frontend.RenderDiagnostics(src, diags))
		}
		return nil, nil, err
	}
	return mod, src, nil
}

func cmdVerify(args []string) (int, error) {
	// Route .kdm files cleanly to the formal component verifier.
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && filepath.Ext(a) == ".kdm" {
			return cmdVerifyKDM(args)
		}
	}

	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	seed := fs.Uint64("seed", 1, "deterministic PRNG seed")
	trials := fs.Int("trials", 64, "property trials per verify block")
	maxSteps := fs.Int("max-steps", 0, "optional step limit per trial")
	replay := fs.String("replay", "", "optional lcv1_ counterexample replay token")
	filter := fs.String("filter", "", "substring filter on verify name")
	includeTests := fs.Bool("include-tests", false, "also execute test \"...\" blocks")
	emitTLA := fs.String("emit-tla", "", "export TLC-ready .tla + .cfg model files into dir")
	emitLean := fs.String("emit-lean", "", "export Lean 4 .lean proof-obligation module into dir")
	mermaidOut := fs.String("mermaid-out", "", "export @fsm Mermaid stateDiagram-v2 (.mmd) files into dir")
	constantTime := fs.Bool("constant-time", false, "enforce constant-time taint verification (KD4401) pre- and post-optimization")
	fusionCheck := fs.Bool("fusion", false, "independently verify loop-fusion proofs and @prove_fused (KD3401/KD8101)")
	asJSON := fs.Bool("json", false, "print verification report as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}
	mod, src, err := loadVerifyTarget(inFile, *includeTests, false, false)
	if err != nil {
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

	rt, err := verify.VerifyRealtime(mod)
	if err != nil {
		return 1, err
	}
	concRep := verify.VerifyConcurrency(mod)
	budgetRep := verify.VerifyResourceBudgets(mod)
	fsmRep := verify.VerifyFSMs(mod)
	var fusionRep *verify.FusionReport
	if *fusionCheck || len(mod.FusionProofs) > 0 {
		fusionRep = verify.VerifyFusion(mod)
	}
	var ctRep *verify.ConstTimeReport
	var ctErr error
	if *constantTime {
		ctRep, ctErr = verify.VerifyConstantTimeAfterOpt(mod)
	} else {
		ctRep, ctErr = verify.VerifyConstantTime(mod)
	}
	if ctErr != nil {
		return 1, ctErr
	}
	if fsmRep != nil && len(fsmRep.FSMs) > 0 {
		specs, serr := verify.ParseFSMSpecs(mod)
		if serr == nil {
			for _, sp := range specs {
				if *emitTLA != "" {
					if err := os.MkdirAll(*emitTLA, 0o755); err != nil {
						return 1, err
					}
					if tb, terr := verify.EmitFSMTLA(sp); terr == nil {
						if tb.TLA != "" {
							_ = os.WriteFile(filepath.Join(*emitTLA, sp.Name+".tla"), []byte(tb.TLA), 0o644)
						}
						if tb.CFG != "" {
							_ = os.WriteFile(filepath.Join(*emitTLA, sp.Name+".cfg"), []byte(tb.CFG), 0o644)
						}
					}
				}
				if *emitLean != "" {
					if err := os.MkdirAll(*emitLean, 0o755); err != nil {
						return 1, err
					}
					if leanSrc, lerr := verify.EmitFSMLean(sp); lerr == nil && leanSrc != "" {
						_ = os.WriteFile(filepath.Join(*emitLean, sp.Name+".lean"), []byte(leanSrc), 0o644)
					}
				}
				if *mermaidOut != "" {
					if err := os.MkdirAll(*mermaidOut, 0o755); err != nil {
						return 1, err
					}
					mmd := verify.EmitFSMMermaid(sp)
					if err := os.WriteFile(filepath.Join(*mermaidOut, sp.Name+".mmd"), []byte(mmd), 0o644); err != nil {
						return 1, err
					}
				}
			}
		}
	}
	hasDeclaredBudget := false
	if budgetRep != nil {
		for _, fn := range budgetRep.Functions {
			if fn.Budget.ArenaBytes > 0 || fn.Budget.Threads > 0 || fn.Budget.DiskWriteBytes > 0 {
				hasDeclaredBudget = true
				break
			}
		}
	}

	if *asJSON {
		payload := struct {
			*verify.ModuleReport
			Realtime     *verify.RealtimeReport    `json:"realtime,omitempty"`
			Contracts    *verify.ContractReport    `json:"contracts,omitempty"`
			Concurrency  *verify.ConcurrencyReport `json:"concurrency,omitempty"`
			Budgets      *verify.BudgetReport      `json:"budgets,omitempty"`
			FSMs         *verify.FSMReport         `json:"fsms,omitempty"`
			Fusion       *verify.FusionReport      `json:"fusion,omitempty"`
			ConstantTime *verify.ConstTimeReport   `json:"constant_time,omitempty"`
		}{
			ModuleReport: rep, Realtime: rt,
			Contracts:    contractRep,
			Concurrency:  concRep,
			Budgets:      budgetRep,
			FSMs:         fsmRep,
			Fusion:       fusionRep,
			ConstantTime: ctRep,
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		fmt.Print(rep.Format())
		if rt.CheckedFuncs > 0 {
			fmt.Printf("realtime: checked=%d violations=%d\n", rt.CheckedFuncs, len(rt.Violations))
			if !rt.Passed {
				fmt.Println(rt.Format())
			}
		}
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
		if concRep != nil && (len(concRep.Functions) > 0 || !concRep.DeadlockFree) {
			fmt.Print(concRep.Format())
		}
		if budgetRep != nil && (!budgetRep.OK || hasDeclaredBudget || budgetRep.PeakArenaBytes > 0 || budgetRep.MaxThreads > 1) {
			fmt.Print(budgetRep.Format())
		}
		if fsmRep != nil && (len(fsmRep.FSMs) > 0 || len(fsmRep.Errors) > 0) {
			fmt.Print(fsmRep.Format())
		}
		if fusionRep != nil && (*fusionCheck || fusionRep.Checked > 0 || !fusionRep.Passed) {
			fmt.Println(fusionRep.Format())
		}
		if ctRep != nil && (*constantTime || ctRep.CheckedFuncs > 0 || !ctRep.Passed) {
			fmt.Printf("constant-time: checked=%d passed=%v violations=%d\n",
				ctRep.CheckedFuncs, ctRep.Passed, len(ctRep.Violations))
			for _, v := range ctRep.Violations {
				fmt.Fprintf(os.Stderr, "  %s [%s] %s: %s\n", v.Code, v.Kind, v.Func, v.Detail)
			}
		}
		if len(rep.TLAFiles) > 0 {
			fmt.Printf("  tla+:   %v\n", rep.TLAFiles)
		}
		if rep.LeanFile != "" {
			fmt.Printf("  lean4:  %s\n", rep.LeanFile)
		}
	}
	contractsOK := contractRep == nil || (contractRep.Summary.Counterexamples == 0 && contractRep.Summary.AttenuationOK)
	concOK := concRep == nil || concRep.DeadlockFree
	budgetOK := budgetRep == nil || budgetRep.OK
	fusionOK := fusionRep == nil || fusionRep.Passed
	if !fusionOK && *fusionCheck {
		return 1, fmt.Errorf("%s", fusionRep.Format())
	}
	fsmOK := fsmRep == nil || fsmRep.AllVerified
	ctOK := ctRep == nil || ctRep.Passed
	hasChecks := rt.CheckedFuncs > 0 || len(rep.Reports) > 0 ||
		(contractRep != nil && (contractRep.Summary.TotalObligations > 0 || contractRep.Attenuation != nil)) ||
		(concRep != nil && len(concRep.Functions) > 0) ||
		(fsmRep != nil && len(fsmRep.FSMs) > 0) ||
		(ctRep != nil && ctRep.CheckedFuncs > 0) ||
		hasDeclaredBudget ||
		(budgetRep != nil && len(budgetRep.Violations) > 0)
	if !rt.Passed || rep.Failed > 0 || !contractsOK || !concOK || !budgetOK || !fsmOK || !ctOK || !hasChecks {
		return 1, nil
	}
	return 0, nil
}

func cmdVerifyKDM(args []string) (int, error) {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	tlaOut := fs.String("tla-out", "", "export TLC-ready .tla + .cfg files into dir")
	leanOut := fs.String("lean-out", "", "export Lean 4 .lean proof modules into dir")
	proofOut := fs.String("proof-out", "", "export .kdmproof.json certificate(s) to file or dir")
	maxStates := fs.Int("max-states", 50000, "maximum BFS states to explore per @island component")
	asJSON := fs.Bool("json", false, "print verification report as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}
	src, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}
	prog, diags, err := kdm.CompileEntry(inFile, src, nil)
	if err != nil {
		if len(diags) > 0 {
			return 1, fmt.Errorf("compile %s:\n%s", inFile, kdm.RenderDiagnostics(diags))
		}
		return 1, err
	}
	bundle, err := kdm.CompileBundle(prog)
	if err != nil {
		return 1, err
	}
	wasmMap := make(map[string]*kdm.IslandArtifact, len(bundle.Islands))
	for _, isl := range bundle.Islands {
		wasmMap[isl.Name] = isl
	}

	rep := kdm.VerifyProgram(prog, src, kdm.VerifyOptions{
		MaxStates:       *maxStates,
		WasmArtifacts:   wasmMap,
		ValidateLeanCST: true,
	})

	if *tlaOut != "" {
		if err := os.MkdirAll(*tlaOut, 0o755); err != nil {
			return 1, err
		}
		for _, cp := range rep.Components {
			if cp.TLA != "" {
				if err := os.WriteFile(filepath.Join(*tlaOut, cp.Component+".tla"), []byte(cp.TLA), 0o644); err != nil {
					return 1, err
				}
			}
			if cp.TLACFG != "" {
				if err := os.WriteFile(filepath.Join(*tlaOut, cp.Component+".cfg"), []byte(cp.TLACFG), 0o644); err != nil {
					return 1, err
				}
			}
		}
	}
	if *leanOut != "" {
		if err := os.MkdirAll(*leanOut, 0o755); err != nil {
			return 1, err
		}
		for _, cp := range rep.Components {
			if cp.Lean != "" {
				if err := os.WriteFile(filepath.Join(*leanOut, cp.Component+".lean"), []byte(cp.Lean), 0o644); err != nil {
					return 1, err
				}
			}
		}
	}
	if *proofOut != "" {
		isSingleFile := strings.HasSuffix(strings.ToLower(*proofOut), ".json") && len(rep.Components) == 1
		if isSingleFile {
			if err := os.MkdirAll(filepath.Dir(*proofOut), 0o755); err != nil {
				return 1, err
			}
			raw, err := kdm.MarshalProofReceipt(rep.Components[0].Receipt)
			if err != nil {
				return 1, err
			}
			if err := os.WriteFile(*proofOut, raw, 0o644); err != nil {
				return 1, err
			}
		} else {
			if err := os.MkdirAll(*proofOut, 0o755); err != nil {
				return 1, err
			}
			for _, cp := range rep.Components {
				raw, err := kdm.MarshalProofReceipt(cp.Receipt)
				if err != nil {
					return 1, err
				}
				if err := os.WriteFile(filepath.Join(*proofOut, cp.Component+".kdmproof.json"), raw, 0o644); err != nil {
					return 1, err
				}
			}
		}
	}

	if *asJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		fmt.Printf("verify %s: verified=%v components=%d\n", inFile, rep.Verified, len(rep.Components))
		for _, cp := range rep.Components {
			fmt.Printf("  component %s: verified=%v states=%d edges=%d exhausted=%v dag_valid=%v dag_depth=%d invariants=%d ensures=%d liveness=%d dead_handlers=%d lean_cst_valid=%v\n",
				cp.Component, cp.Verified, cp.StatesExplored, cp.TransitionsExplored, cp.Exhausted,
				cp.DAG.Valid, cp.DAG.MaxDepth, len(cp.InvariantsProven), len(cp.EnsuresProven),
				len(cp.LivenessProven), len(cp.DeadHandlers), cp.LeanCSTValid)
			if cp.TLASHA256 != "" || cp.LeanSHA256 != "" {
				fmt.Printf("    digests: tla_sha256=%s lean_sha256=%s wasm_sri=%s\n",
					shortHash(cp.TLASHA256), shortHash(cp.LeanSHA256), cp.Receipt.WasmSRI)
			}
			for _, d := range cp.Diagnostics {
				fmt.Fprintf(os.Stderr, "    %s %s: %s\n", d.Code, d.Severity, d.Message)
			}
			for _, ce := range cp.Counterexamples {
				fmt.Printf("    counterexample(%s) %s: %s\n", ce.Kind, ce.Property, ce.Message)
				if len(ce.Steps) > 0 {
					fmt.Printf("      steps: %v state=%v\n", ce.Steps, ce.State)
				}
				if len(ce.LassoCycle) > 0 {
					fmt.Printf("      lasso: stem=%v cycle=%v\n", ce.LassoStem, ce.LassoCycle)
				}
			}
		}
	}

	if !rep.Verified {
		return 1, nil
	}
	return 0, nil
}
