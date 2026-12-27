package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/frontend"
)

func cmdHighlight(args []string) error {
	var (
		jsonOut     bool
		htmlOut     bool
		langFlag    string
		grammarPath string
		queryPath   string
		files       []string
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--json":
			jsonOut = true
		case "--html":
			htmlOut = true
		case "--lang":
			if i+1 >= len(args) {
				return fmt.Errorf("--lang requires a language (kuda or kdm)")
			}
			i++
			langFlag = args[i]
		case "--grammar":
			if i+1 >= len(args) {
				return fmt.Errorf("--grammar requires a path")
			}
			i++
			grammarPath = args[i]
		case "--query":
			if i+1 >= len(args) {
				return fmt.Errorf("--query requires a path")
			}
			i++
			queryPath = args[i]
		case "-h", "--help":
			fmt.Fprintln(os.Stdout, "Usage: kuda highlight [--html|--json] [--lang kuda|kdm] [--grammar <kuda.bin>] [--query <highlights.scm>] [file.kd|file.kdm|-]")
			return nil
		default:
			if strings.HasPrefix(a, "--lang=") {
				langFlag = strings.TrimPrefix(a, "--lang=")
				continue
			}
			if len(a) > 1 && a[0] == '-' {
				return fmt.Errorf("unknown flag %q", a)
			}
			files = append(files, a)
		}
	}
	if jsonOut && htmlOut {
		return fmt.Errorf("specify only one of --html or --json")
	}
	if len(files) > 1 {
		return fmt.Errorf("expected at most one input file, got %d", len(files))
	}

	var (
		src []byte
		err error
	)
	if len(files) == 0 || files[0] == "-" {
		src, err = io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
	} else {
		src, err = os.ReadFile(files[0])
		if err != nil {
			return fmt.Errorf("read %s: %w", files[0], err)
		}
	}

	opts := frontend.HighlightOptions{
		GrammarBlobPath: grammarPath,
		QueryPath:       queryPath,
	}
	lang := strings.ToLower(strings.TrimSpace(langFlag))
	if lang == "" && len(files) == 1 && strings.EqualFold(filepath.Ext(files[0]), ".kdm") {
		lang = "kdm"
	}
	if lang != "" && lang != "kuda" && lang != "kd" && lang != "kdm" {
		return fmt.Errorf("unknown --lang=%q (expected kuda or kdm)", langFlag)
	}
	if jsonOut {
		spans, herr := frontend.HighlightSpans(src, opts)
		if herr != nil {
			return herr
		}
		if spans == nil {
			spans = []frontend.HighlightSpan{}
		}
		enc, merr := json.Marshal(spans)
		if merr != nil {
			return merr
		}
		_, err = fmt.Fprintf(os.Stdout, "%s\n", enc)
		return err
	}

	var (
		out  string
		herr error
	)
	if lang == "kdm" {
		out, herr = frontend.HighlightKDMHTML(src, opts)
	} else {
		out, herr = frontend.HighlightHTML(src, opts)
	}
	if herr != nil {
		return herr
	}
	_, err = io.WriteString(os.Stdout, out)
	return err
}
