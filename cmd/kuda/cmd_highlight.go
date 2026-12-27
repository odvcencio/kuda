package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/odvcencio/kuda/frontend"
)

func cmdHighlight(args []string) error {
	var (
		jsonOut     bool
		htmlOut     bool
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
			fmt.Fprintln(os.Stdout, "Usage: kuda highlight [--html|--json] [--grammar <kuda.bin>] [--query <highlights.scm>] [file.kd|-]")
			return nil
		default:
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

	out, herr := frontend.HighlightHTML(src, opts)
	if herr != nil {
		return herr
	}
	_, err = io.WriteString(os.Stdout, out)
	return err
}
