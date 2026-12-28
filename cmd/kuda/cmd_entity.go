package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/odvcencio/gotreesitter/overlay"
	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/internal/entity"
)

func cmdEntity(args []string) (int, error) {
	const usage = "usage: kuda entity list [--json] <file.kd|dir> or kuda entity diff [--json] <old> <new>"
	if len(args) == 0 {
		return 2, fmt.Errorf(usage)
	}
	fs := flag.NewFlagSet("entity "+args[0], flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "emit JSON")
	pos, _, err := parseInterspersedMulti(fs, args[1:])
	if err != nil {
		return 2, err
	}
	if !(args[0] == "list" && len(pos) == 1 || args[0] == "diff" && len(pos) == 2) {
		return 2, fmt.Errorf(usage)
	}
	ds, err := entity.List(pos[0])
	if err != nil {
		return 1, err
	}
	if args[0] == "list" {
		if *asJSON {
			return 0, json.NewEncoder(os.Stdout).Encode(ds)
		}
		for _, d := range ds {
			var uses []string
			for _, u := range d.Uses {
				uses = append(uses, u.Path+":"+u.Mode)
			}
			fmt.Printf("%s\t%s\tsig_digest=%s\tbody_digest=%s\tattrs=%v\tuses=%v\t%s:%d\n", d.ID, d.Kind, d.SigDigest, d.BodyDigest, d.Attrs, uses, d.File, d.Line)
		}
		return 0, nil
	}
	next, err := entity.List(pos[1])
	if err != nil {
		return 1, err
	}
	changes, err := entity.Diff(ds, next)
	if err != nil {
		return 1, err
	}
	if *asJSON {
		return 0, json.NewEncoder(os.Stdout).Encode(changes)
	}
	for _, c := range changes {
		fmt.Printf("%s\t%s", c.Kind, c.ID)
		if c.Kind == "moved" {
			fmt.Printf("\t%s -> %s", c.OldFile, c.File)
		}
		if len(c.Widenings) > 0 {
			fmt.Printf("\t%s", strings.Join(c.Widenings, ", "))
		}
		fmt.Println()
	}
	return 0, nil
}

func cmdMerge(args []string) (int, error) {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	base := fs.String("base", "", "common ancestor for a three-way merge")
	allow := fs.Bool("allow-cap-widening", false, "allow new paths and stronger uses modes")
	verify := fs.Bool("check", false, "check the merged source before writing it")
	asJSON := fs.Bool("json", false, "emit merged source and conflicts as JSON")
	output := fs.String("o", "", "output path for merged Kuda source")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	if len(pos) != 2 {
		return 2, fmt.Errorf("usage: kuda merge [flags] <ours.kd> <theirs.kd>")
	}
	return mergePaths(*base, pos[0], pos[1], *output, *allow, *verify, *asJSON)
}

func cmdMergeDriver(args []string) (int, error) {
	if len(args) < 3 || len(args) > 4 {
		return 2, fmt.Errorf("usage: kuda merge-driver <base> <ours> <theirs> [path]")
	}
	return mergePaths(args[0], args[1], args[2], args[1], false, false, false)
}

func mergePaths(base, ours, theirs, output string, allow, verify, asJSON bool) (int, error) {
	a, err := os.ReadFile(ours)
	if err != nil {
		return 1, err
	}
	b, err := os.ReadFile(theirs)
	if err != nil {
		return 1, err
	}
	opts := entity.MergeOptions{AllowCapWidening: allow}
	var result *entity.MergeResult
	if base != "" {
		orig, err := os.ReadFile(base)
		if err != nil {
			return 1, err
		}
		result, err = entity.Merge3(orig, a, b, opts)
		if err != nil {
			return 1, err
		}
	} else {
		result, err = entity.Join(a, b, opts)
		if err != nil {
			return 1, err
		}
	}
	if verify && result.Clean {
		if err := checkMerged(result.Merged); err != nil {
			return 1, err
		}
	}
	if output != "" {
		if err := os.WriteFile(output, result.Merged, 0644); err != nil {
			return 1, err
		}
	}
	if asJSON {
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			return 1, err
		}
	} else {
		if output == "" {
			if _, err := os.Stdout.Write(result.Merged); err != nil {
				return 1, err
			}
		}
		for _, c := range result.Conflicts {
			fmt.Fprintf(os.Stderr, "%s: %s %s\n", c.ID, c.Kind, c.Detail)
		}
	}
	if !result.Clean {
		return 1, nil
	}
	return 0, nil
}

// Check the candidate in memory using the same overlay as kuda check.
func checkMerged(src []byte) error {
	lang, err := grammar.Language()
	if err != nil {
		return err
	}
	layer := overlay.New()
	defer layer.Close()
	if err := layer.Put("merged.kd", overlay.Document{Language: lang, Source: frontend.InsertSemicolons(src)}); err != nil {
		return err
	}
	_, res, err := check.BuildWorkspaceIndex(lang, layer)
	if err != nil {
		return err
	}
	var diagnostics []string
	for _, d := range res.Diagnostics {
		diagnostics = append(diagnostics, fmt.Sprintf("%s: %s", d.Diag.Code, d.Diag.Message))
	}
	if len(diagnostics) > 0 {
		return fmt.Errorf("merged source failed check: %s", strings.Join(diagnostics, "\n"))
	}
	return nil
}
