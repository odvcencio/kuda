package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/odvcencio/kuda/pkg"
)

type auditJSONReport struct {
	Target       string        `json:"target"`
	Passed       bool          `json:"passed"`
	LockPresent  bool          `json:"lock_present"`
	CeilingOK    bool          `json:"ceiling_ok"`
	CeilingError string        `json:"ceiling_error,omitempty"`
	Diffs        []pkg.CapDiff `json:"diffs"`
	Summary      string        `json:"summary"`
}

func cmdAudit(args []string) (int, error) {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	strict := fs.Bool("strict", false, "fail if kuda.lock is missing or any capability diff exists")
	asJSON := fs.Bool("json", false, "output capability audit report as JSON")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	target := "."
	if len(pos) > 0 {
		target = pos[0]
	}

	proj, err := pkg.LoadProject(target)
	if err != nil {
		return 1, fmt.Errorf("load project %s: %w", target, err)
	}

	rep := auditJSONReport{
		Target:    target,
		Passed:    true,
		CeilingOK: true,
		Diffs:     []pkg.CapDiff{},
	}

	if cerr := pkg.CheckDependencyCeilings(proj); cerr != nil {
		rep.CeilingOK = false
		rep.CeilingError = cerr.Error()
		rep.Passed = false
	}

	dir := target
	if st, serr := os.Stat(target); serr == nil && !st.IsDir() {
		dir = filepath.Dir(target)
	}
	lockPath := filepath.Join(dir, pkg.DefaultLockFile)
	var lock *pkg.Lockfile
	if l, lerr := pkg.ReadLockfile(lockPath); lerr == nil {
		lock = l
		rep.LockPresent = true
	} else if *strict {
		rep.Passed = false
		rep.Summary = fmt.Sprintf("missing %s (strict mode)", lockPath)
	}

	if lock != nil {
		capRep, aerr := pkg.AuditCapabilities(proj, lock)
		if capRep != nil {
			if len(capRep.Diffs) > 0 {
				rep.Diffs = capRep.Diffs
			}
			for _, d := range capRep.Diffs {
				if d.HasEscalation() {
					rep.Passed = false
				}
			}
		}
		if aerr != nil {
			rep.Passed = false
			if rep.Summary == "" {
				rep.Summary = aerr.Error()
			}
		}
	}

	if rep.Summary == "" {
		if rep.Passed {
			rep.Summary = fmt.Sprintf("audit PASS (lock=%v ceilings_ok=%v diffs=%d)", rep.LockPresent, rep.CeilingOK, len(rep.Diffs))
		} else {
			rep.Summary = fmt.Sprintf("audit FAIL (lock=%v ceilings_ok=%v diffs=%d)", rep.LockPresent, rep.CeilingOK, len(rep.Diffs))
		}
	}

	if *asJSON {
		raw, merr := json.MarshalIndent(rep, "", "  ")
		if merr != nil {
			return 1, merr
		}
		fmt.Println(string(raw))
	} else {
		fmt.Println(rep.Summary)
		if rep.CeilingError != "" {
			fmt.Fprintf(os.Stderr, "  ceiling: %s\n", rep.CeilingError)
		}
		for _, d := range rep.Diffs {
			fmt.Printf("  pkg %s: added_uses=%v widened_uses=%v added_unsafe=%v budget_escalations=%v removed_shareable=%v\n",
				d.Package, d.AddedUses, d.WidenedUses, d.AddedUnsafe, d.BudgetEscalations, d.RemovedShareable)
		}
	}

	if !rep.Passed {
		return 1, nil
	}
	return 0, nil
}
