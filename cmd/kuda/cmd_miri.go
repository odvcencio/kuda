package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/verify"
)

func cmdMIRI(args []string) (int, error) {
	fs := flag.NewFlagSet("miri", flag.ContinueOnError)
	fnName := fs.String("fn", "", "function name to interpret (defaults to main or first function)")
	maxSteps := fs.Int("max-steps", 100000, "maximum interpreter steps")
	asJSON := fs.Bool("json", false, "output MIRI report as JSON")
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

	targetFn := *fnName
	if targetFn == "" {
		if mod.FuncByName("main") != nil {
			targetFn = "main"
		} else if len(mod.Funcs) > 0 {
			targetFn = mod.Funcs[0].Name
		} else {
			return 1, fmt.Errorf("module %s has no functions to interpret", inFile)
		}
	}

	res, err := verify.EvalMIRI(mod, targetFn, nil, verify.MiriConfig{
		MaxSteps:         *maxSteps,
		StrictOverflow:   true,
		StrictAliasing:   true,
		CheckEnumDiscrim: true,
	})
	if err != nil {
		return 1, err
	}

	if *asJSON {
		raw, merr := json.MarshalIndent(res, "", "  ")
		if merr != nil {
			return 1, merr
		}
		fmt.Println(string(raw))
	} else {
		fmt.Printf("miri %s (%s): %s\n", inFile, targetFn, res.Format())
	}

	if !res.OK {
		return 1, nil
	}
	return 0, nil
}
