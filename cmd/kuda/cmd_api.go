package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/apidoc"
)

func cmdAPI(args []string) error {
	fs := flag.NewFlagSet("api", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit machine-readable JSON output")
	compact := fs.Bool("compact", false, "emit signatures, attrs, and capabilities only (zero prose comments)")
	all := fs.Bool("all", false, "dump the complete offline API reference")
	source := fs.Bool("source", false, "print raw .kd source for an embedded std.*/x.* module or symbol")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}

	cat := apidoc.DefaultCatalog()
	if len(cat.ParseErrors) > 0 {
		return fmt.Errorf("embedded catalog parse errors: %s", strings.Join(cat.ParseErrors, "; "))
	}

	if *all {
		if *jsonOut {
			return writeAPIJSON(cat)
		}
		fmt.Print(cat.RenderAll(*compact))
		return nil
	}

	if len(pos) == 0 {
		if *jsonOut {
			stdNames, xNames := cat.ModuleNames()
			return writeAPIJSON(map[string]any{
				"topics":      cat.Topics,
				"std_modules": stdNames,
				"x_modules":   xNames,
				"builtins":    len(cat.Builtins),
				"attributes":  len(cat.Attributes),
				"diagnostics": len(cat.Diagnostics),
			})
		}
		fmt.Print(cat.RenderOverview(*compact))
		return nil
	}

	if pos[0] == "search" {
		if len(pos) < 2 {
			return fmt.Errorf("usage: kuda api search <query>")
		}
		query := strings.Join(pos[1:], " ")
		hits := cat.Search(query)
		if *jsonOut {
			return writeAPIJSON(hits)
		}
		if len(hits) == 0 {
			fmt.Printf("no API matches for %q\n", query)
			return nil
		}
		limit := len(hits)
		if limit > 40 {
			limit = 40
		}
		for _, h := range hits[:limit] {
			if *compact && h.Signature != "" {
				fmt.Printf("[%-7s] %s  %s\n", h.Kind, h.Name, h.Signature)
			} else if h.Signature != "" && h.Summary != "" {
				fmt.Printf("[%-7s] %s\n  %s\n  %s\n", h.Kind, h.Name, h.Signature, h.Summary)
			} else if h.Signature != "" {
				fmt.Printf("[%-7s] %s\n  %s\n", h.Kind, h.Name, h.Signature)
			} else {
				fmt.Printf("[%-7s] %s — %s\n", h.Kind, h.Name, h.Summary)
			}
		}
		return nil
	}

	target := pos[0]
	if len(pos) >= 2 && (strings.HasPrefix(target, "std.") || strings.HasPrefix(target, "x.")) {
		target = target + "." + pos[1]
	}

	if *source {
		raw, label, ok := cat.RawSource(target)
		if !ok {
			return fmt.Errorf("no embedded source found for %q", target)
		}
		if *jsonOut {
			return writeAPIJSON(map[string]string{"target": target, "source_file": label, "source": string(raw)})
		}
		_, err = os.Stdout.Write(raw)
		return err
	}

	item, ok := cat.Lookup(target)
	if !ok {
		return fmt.Errorf("unknown API target %q (try `kuda api` or `kuda api search %s`)", target, target)
	}
	if *jsonOut {
		return writeAPIJSON(item)
	}

	switch v := item.(type) {
	case apidoc.GuideTopic:
		fmt.Printf("# %s\n\n%s\n\n%s\n", v.Name, v.Summary, v.Body)
	case *apidoc.PackageDoc:
		fmt.Print(v.RenderText(*compact))
	case *apidoc.SymbolDoc:
		fmt.Print(v.RenderText(*compact))
	case *apidoc.MemberDoc:
		fmt.Printf("%s\n", v.Signature)
		if !*compact && v.Doc != "" {
			fmt.Printf("%s\n", v.Doc)
		}
	case apidoc.BuiltinDoc:
		fmt.Printf("%s\n", v.Signature)
		if v.Uses != "" {
			fmt.Printf("uses: %s\n", v.Uses)
		}
		if !*compact && v.Summary != "" {
			fmt.Printf("%s\n", v.Summary)
		}
	case apidoc.AttrDoc:
		fmt.Printf("%s\n", v.Syntax)
		if !*compact && v.Summary != "" {
			fmt.Printf("%s\n", v.Summary)
		}
	case frontend.DiagDoc:
		fmt.Printf("%s (%s/%s): %s\n%s\nRemediation: %s\n", v.Code, v.Category, v.Severity, v.Title, v.Summary, v.Remediation)
	default:
		return writeAPIJSON(item)
	}
	return nil
}

func writeAPIJSON(v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(os.Stdout, "%s\n", raw)
	return err
}
