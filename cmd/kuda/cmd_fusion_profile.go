package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

// CounterProfileReport is the JSON document written by `kuda run --profile-out <path>`.
// Kept strictly separate from deterministic `.kdreceipt.json` build receipts.
type CounterProfileReport struct {
	Module   string             `json:"module"`
	Overflow bool               `json:"overflow"`
	Sites    []CounterSiteValue `json:"sites"`
	ExitVal  int64              `json:"exit_val"`
}

// CounterSiteValue pairs a static CounterSite with its measured saturating u64 count.
type CounterSiteValue struct {
	ID      uint32              `json:"id"`
	SiteKey string              `json:"site_key"`
	Func    string              `json:"func"`
	Kind    ir.CounterEventKind `json:"kind"`
	Line    int                 `json:"line,omitempty"`
	Count   uint64              `json:"count"`
}

func runWithCounterProfile(mod *ir.Module, outPath string) (int, error) {
	ct, err := verify.InstrumentCounts(mod, "counts")
	if err != nil {
		return 1, err
	}
	entry := mod.FuncByName("main")
	if entry == nil {
		return 1, fmt.Errorf("profile-out: module %s has no main function", mod.Package)
	}
	res, err := verify.EvalMIRI(mod, "main", nil, verify.MiriConfig{MaxSteps: 5_000_000, StrictOverflow: true})
	if err != nil {
		return 1, err
	}
	rep := CounterProfileReport{
		Module:   mod.Package,
		Overflow: res.CounterOverflow,
		ExitVal:  res.Value.Int,
	}
	if ct != nil {
		rep.Sites = make([]CounterSiteValue, len(ct.Sites))
		for i, s := range ct.Sites {
			var cnt uint64
			if i < len(res.Counters) {
				cnt = res.Counters[i]
			}
			rep.Sites[i] = CounterSiteValue{
				ID:      s.ID,
				SiteKey: s.SiteKey,
				Func:    s.Func,
				Kind:    s.Kind,
				Line:    s.Line,
				Count:   cnt,
			}
		}
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return 1, err
	}
	if err := os.WriteFile(outPath, append(data, '\n'), 0o644); err != nil {
		return 1, err
	}
	if !res.OK {
		return 1, fmt.Errorf("%s", res.Format())
	}
	return int(res.Value.Int), nil
}
