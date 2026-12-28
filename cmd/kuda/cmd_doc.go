package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/apidoc"
	"github.com/odvcencio/kuda/internal/mdppdoc"
)

func cmdDoc(args []string) error {
	fs := flag.NewFlagSet("doc", flag.ContinueOnError)
	format := fs.String("format", "md", "output format: md, mdpp, html, or json")
	short := fs.Bool("short", false, "emit compact signatures and contracts without full prose")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	target := "."
	symQuery := ""
	if len(pos) > 0 {
		target = pos[0]
	}
	if len(pos) > 1 {
		symQuery = pos[1]
	}

	var (
		pd  *apidoc.PackageDoc
		sym *apidoc.SymbolDoc
		mem *apidoc.MemberDoc
	)

	// Embedded std.* / x.* module or symbol lookup (zero local files required).
	if strings.HasPrefix(target, "std.") || strings.HasPrefix(target, "x.") {
		cat := apidoc.DefaultCatalog()
		full := target
		if symQuery != "" {
			full = target + "." + symQuery
		}
		item, ok := cat.Lookup(full)
		if !ok {
			return fmt.Errorf("unknown embedded doc target %q", full)
		}
		switch v := item.(type) {
		case *apidoc.PackageDoc:
			pd = v
		case *apidoc.SymbolDoc:
			sym = v
			pd, _ = cat.LookupModule(v.Package)
		case *apidoc.MemberDoc:
			mem = v
		default:
			return fmt.Errorf("unsupported doc target %q", full)
		}
	} else {
		_, loaded, lerr := apidoc.LoadPath(target)
		if lerr != nil {
			return lerr
		}
		pd = loaded
		if symQuery != "" {
			var found bool
			sym, mem, found = pd.Lookup(symQuery)
			if !found {
				return fmt.Errorf("symbol %q not found in package %s", symQuery, pd.Name)
			}
		}
	}

	fmtName := strings.ToLower(strings.TrimSpace(*format))
	switch fmtName {
	case "json":
		var payload any = pd
		if mem != nil {
			payload = mem
		} else if sym != nil {
			payload = sym
		}
		raw, merr := json.MarshalIndent(payload, "", "  ")
		if merr != nil {
			return merr
		}
		fmt.Println(string(raw))
		return nil

	case "md", "markdown":
		if mem != nil {
			fmt.Printf("## `%s`\n\n%s\n", mem.Signature, mem.Doc)
			return nil
		}
		if sym != nil {
			fmt.Print(sym.RenderMarkdown(*short))
			return nil
		}
		fmt.Print(pd.RenderMarkdown(*short))
		return nil

	case "mdpp":
		md := docMDPPText(pd, sym, mem, *short)
		formatted, ferr := mdppdoc.Format([]byte(md))
		if ferr != nil {
			return ferr
		}
		_, err = os.Stdout.Write(formatted)
		return err

	case "html":
		md := docMDPPText(pd, sym, mem, *short)
		rendered, rerr := mdppdoc.Render([]byte(md), frontend.MDPPRenderOptions{
			HeadingIDs:    true,
			HighlightCode: true,
		})
		if rerr != nil {
			return rerr
		}
		fmt.Print(rendered)
		return nil

	default:
		return fmt.Errorf("unknown --format=%q (expected md, mdpp, html, or json)", *format)
	}
}

func docMDPPText(pd *apidoc.PackageDoc, sym *apidoc.SymbolDoc, mem *apidoc.MemberDoc, short bool) string {
	if mem != nil {
		var b strings.Builder
		fmt.Fprintf(&b, "## `%s`\n\n```kuda\n%s\n```\n", mem.Name, mem.Signature)
		if !short && mem.Doc != "" {
			fmt.Fprintf(&b, "\n%s\n", mem.Doc)
		}
		return b.String()
	}
	if sym != nil {
		tmp := &apidoc.PackageDoc{Name: sym.Package, Symbols: []*apidoc.SymbolDoc{sym}}
		return tmp.RenderMDPP(short)
	}
	return pd.RenderMDPP(short)
}
