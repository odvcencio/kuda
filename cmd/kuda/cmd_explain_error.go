package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/frontend"
)

func cmdExplainError(args []string) error {
	fs := flag.NewFlagSet("explain-error", flag.ContinueOnError)
	showAll := fs.Bool("all", false, "list all documented KDxxxx diagnostic codes")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON output")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}

	if *showAll {
		docs := frontend.AllDiagDocs()
		if *asJSON {
			raw, err := json.MarshalIndent(docs, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		var b strings.Builder
		for _, d := range docs {
			fmt.Fprintf(&b, "%-6s  %-8s  %-14s  %s\n", d.Code, d.Severity, d.Category, d.Title)
		}
		fmt.Print(b.String())
		return nil
	}

	if len(pos) < 1 {
		return fmt.Errorf("usage: kuda explain-error [--all] [--json] <KDxxxx>")
	}
	code := pos[0]
	doc, ok := frontend.LookupDiag(code)
	if !ok {
		return fmt.Errorf("unknown diagnostic code %q (run `kuda explain-error --all` to list all codes)", code)
	}
	if *asJSON {
		raw, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	fmt.Print(frontend.FormatDiagMarkdown(doc))
	return nil
}
