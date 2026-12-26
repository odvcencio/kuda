package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/odvcencio/kuda/lint"
)

func cmdLint(args []string) (int, error) {
	fs := flag.NewFlagSet("lint", flag.ContinueOnError)
	strict := fs.Bool("strict", false, "treat warnings as errors")
	arch := fs.Bool("arch", false, "run repository-level Watch-Out architectural guardrail audit (KD7001-KD7004)")
	asJSON := fs.Bool("json", false, "output lint report as JSON")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}

	paths := pos
	if len(paths) == 0 {
		paths = []string{"."}
	}

	combined := &lint.Report{
		Findings: []lint.Finding{},
		Passed:   true,
	}
	for _, p := range paths {
		var rep *lint.Report
		if *arch {
			rep, err = lint.AuditRepoArchitecture(p)
		} else {
			rep, err = lint.LintPath(p, lint.Options{
				Strict:              *strict,
				CheckArchInvariants: true,
			})
		}
		if err != nil {
			return 1, fmt.Errorf("lint %s: %w", p, err)
		}
		combined.FilesChecked += rep.FilesChecked
		combined.Errors += rep.Errors
		combined.Warnings += rep.Warnings
		if len(rep.Findings) > 0 {
			combined.Findings = append(combined.Findings, rep.Findings...)
		}
		if !rep.Passed || (*strict && rep.Warnings > 0) {
			combined.Passed = false
		}
	}

	if *asJSON {
		raw, merr := json.MarshalIndent(combined, "", "  ")
		if merr != nil {
			return 1, merr
		}
		fmt.Println(string(raw))
	} else {
		for _, f := range combined.Findings {
			fmt.Fprintln(os.Stderr, f.String())
			if f.Hint != "" {
				fmt.Fprintf(os.Stderr, "  hint: %s\n", f.Hint)
			}
		}
		mode := "lint"
		if *arch {
			mode = "lint --arch"
		}
		fmt.Printf("%s: files=%d errors=%d warnings=%d passed=%v\n",
			mode, combined.FilesChecked, combined.Errors, combined.Warnings, combined.Passed)
	}

	if !combined.Passed {
		return 1, nil
	}
	return 0, nil
}
