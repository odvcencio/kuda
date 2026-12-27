package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/lint"
)

type fixItem struct {
	Code         string            `json:"code"`
	Severity     string            `json:"severity"`
	Line         int               `json:"line"`
	Col          int               `json:"col"`
	Message      string            `json:"message"`
	Title        string            `json:"title,omitempty"`
	Hint         string            `json:"hint,omitempty"`
	PatchPreview string            `json:"patch_preview,omitempty"`
	GoodExample  string            `json:"good_example,omitempty"`
	AutoFix      *frontend.AutoFix `json:"auto_fix,omitempty"`
}

type fixReport struct {
	File  string    `json:"file"`
	Count int       `json:"count"`
	Fixes []fixItem `json:"fixes"`
}

func cmdFix(args []string) (int, error) {
	fs := flag.NewFlagSet("fix", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output structured AutoFix report as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	src, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}
	lines := strings.Split(string(src), "\n")
	lineAt := func(ln int) string {
		if ln >= 1 && ln <= len(lines) {
			return lines[ln-1]
		}
		return ""
	}

	rep := fixReport{
		File:  inFile,
		Fixes: []fixItem{},
	}
	seen := make(map[string]bool)
	addItem := func(code, sev string, ln, col int, msg, hint string) {
		key := fmt.Sprintf("%s:%d:%d:%s", code, ln, col, msg)
		if seen[key] {
			return
		}
		seen[key] = true
		item := fixItem{
			Code:     code,
			Severity: sev,
			Line:     ln,
			Col:      col,
			Message:  msg,
			Hint:     hint,
		}
		if doc, ok := frontend.LookupDiag(code); ok {
			item.Title = doc.Title
			if item.Hint == "" {
				item.Hint = doc.Remediation
			}
			item.GoodExample = doc.GoodExample
		}
		if af := frontend.SuggestFix(code, lineAt(ln)); af != nil {
			item.AutoFix = af
			item.PatchPreview = af.PatchPreview
			if item.Hint == "" {
				item.Hint = af.Hint
			}
		}
		rep.Fixes = append(rep.Fixes, item)
	}

	file, pdiags, _ := frontend.Parse(inFile, src)
	for _, d := range pdiags {
		addItem(d.Code, string(d.Severity), d.Line, d.Col, d.Message, d.Hint)
	}
	if file != nil {
		_, cdiags := frontend.Check(file)
		for _, d := range cdiags {
			addItem(d.Code, string(d.Severity), d.Line, d.Col, d.Message, d.Hint)
		}
	}
	if lrep, lerr := lint.LintKDSource(inFile, src, lint.Options{CheckArchInvariants: true}); lerr == nil {
		for _, f := range lrep.Findings {
			addItem(f.Code, string(f.Severity), f.Line, f.Col, f.Message, f.Hint)
		}
	}
	rep.Count = len(rep.Fixes)

	if *asJSON {
		raw, merr := json.MarshalIndent(rep, "", "  ")
		if merr != nil {
			return 1, merr
		}
		fmt.Println(string(raw))
	} else {
		fmt.Printf("fix %s: %d suggestion(s)\n", inFile, rep.Count)
		for _, it := range rep.Fixes {
			fmt.Printf("  [%s] %d:%d %s\n", it.Code, it.Line, it.Col, it.Message)
			if it.Hint != "" {
				fmt.Printf("    hint: %s\n", it.Hint)
			}
			if it.PatchPreview != "" {
				fmt.Printf("    patch: %s\n", it.PatchPreview)
			}
		}
	}
	return 0, nil
}
