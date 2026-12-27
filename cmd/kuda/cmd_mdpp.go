package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"m31labs.dev/mdpp"
)

func cmdMDPP(args []string) (int, error) {
	if len(args) == 0 {
		printMDPPUsage(os.Stderr)
		return 2, fmt.Errorf("expected subcommand: render, fmt, lint, parse, or check-examples")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "render":
		return 0, cmdMDPPRender(rest)
	case "fmt":
		return cmdMDPPFmt(rest)
	case "lint":
		return cmdMDPPLint(rest)
	case "parse":
		return 0, cmdMDPPParse(rest)
	case "check-examples":
		return cmdMDPPCheckExamples(rest)
	case "-h", "--help", "help":
		printMDPPUsage(os.Stdout)
		return 0, nil
	default:
		printMDPPUsage(os.Stderr)
		return 2, fmt.Errorf("unknown md subcommand %q", sub)
	}
}

func printMDPPUsage(w *os.File) {
	fmt.Fprint(w, `Usage:
  kuda md render [--heading-ids=true] [--unique-heading-ids] [--format html|slides] [--grammar <kuda.bin>] [--query <highlights.scm>] [file.md|-]
  kuda md fmt [--check|--write] [file.md|-]
  kuda md lint [--json] [file.md|-]
  kuda md parse --json [file.md|-]
  kuda md check-examples [file.md...]
`)
}

func readMDPPInput(files []string) ([]byte, string, error) {
	if len(files) > 1 {
		return nil, "", fmt.Errorf("expected at most one input file, got %d", len(files))
	}
	if len(files) == 0 || files[0] == "-" {
		raw, err := io.ReadAll(os.Stdin)
		if err != nil {
			return nil, "", fmt.Errorf("read stdin: %w", err)
		}
		return raw, "<stdin>", nil
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", files[0], err)
	}
	return raw, files[0], nil
}

func cmdMDPPRender(args []string) error {
	fs := flag.NewFlagSet("md render", flag.ContinueOnError)
	headingIDs := fs.Bool("heading-ids", true, "emit heading id attributes")
	uniqueHeadingIDs := fs.Bool("unique-heading-ids", false, "use unique outline IDs for headings")
	format := fs.String("format", "html", "output format: html or slides")
	grammarPath := fs.String("grammar", "", "optional path to kuda.bin grammar blob")
	queryPath := fs.String("query", "", "optional path to highlights.scm query")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	slides := false
	switch strings.ToLower(strings.TrimSpace(*format)) {
	case "html":
	case "slides":
		slides = true
	default:
		return fmt.Errorf("unknown --format=%q (expected html or slides)", *format)
	}
	src, _, err := readMDPPInput(pos)
	if err != nil {
		return err
	}
	out, err := frontend.RenderMDPP(src, frontend.MDPPRenderOptions{
		HeadingIDs:       *headingIDs,
		UniqueHeadingIDs: *uniqueHeadingIDs,
		HighlightCode:    true,
		Slides:           slides,
		GrammarBlobPath:  *grammarPath,
		QueryPath:        *queryPath,
	})
	if err != nil {
		return err
	}
	_, err = io.WriteString(os.Stdout, out)
	return err
}

func cmdMDPPFmt(args []string) (int, error) {
	fs := flag.NewFlagSet("md fmt", flag.ContinueOnError)
	check := fs.Bool("check", false, "exit 1 if formatting would change the input")
	write := fs.Bool("write", false, "rewrite file in place")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	if *check && *write {
		return 2, fmt.Errorf("specify only one of --check or --write")
	}
	src, name, err := readMDPPInput(pos)
	if err != nil {
		return 1, err
	}
	formatted, err := frontend.FormatMDPP(src)
	if err != nil {
		return 1, err
	}
	if *check {
		if !bytes.Equal(src, formatted) {
			return 1, fmt.Errorf("%s is not formatted", name)
		}
		return 0, nil
	}
	if *write {
		if name == "<stdin>" {
			return 2, fmt.Errorf("--write requires a file path")
		}
		if err := os.WriteFile(name, formatted, 0o644); err != nil {
			return 1, err
		}
		return 0, nil
	}
	_, err = os.Stdout.Write(formatted)
	return 0, err
}

func cmdMDPPLint(args []string) (int, error) {
	fs := flag.NewFlagSet("md lint", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit diagnostics as JSON")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	src, name, err := readMDPPInput(pos)
	if err != nil {
		return 1, err
	}
	diags, err := frontend.LintMDPP(src)
	if err != nil {
		return 1, err
	}
	if *jsonOut {
		raw, err := json.Marshal(diags)
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		for _, d := range diags {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: %s %s: %s\n", name, d.Line, d.Col, d.Severity, d.Code, d.Message)
		}
	}
	for _, d := range diags {
		if d.Severity == "error" {
			return 1, nil
		}
	}
	return 0, nil
}

func cmdMDPPParse(args []string) error {
	fs := flag.NewFlagSet("md parse", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "emit parsed AST summary as JSON")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	_ = jsonOut
	src, _, err := readMDPPInput(pos)
	if err != nil {
		return err
	}
	doc, err := mdpp.Parse(src)
	if err != nil {
		return err
	}
	type nodeJSON struct {
		Type     string            `json:"type"`
		Attrs    map[string]string `json:"attrs,omitempty"`
		Literal  string            `json:"literal,omitempty"`
		Line     int               `json:"line,omitempty"`
		Children []nodeJSON        `json:"children,omitempty"`
	}
	var convert func(*mdpp.Node) nodeJSON
	convert = func(n *mdpp.Node) nodeJSON {
		out := nodeJSON{
			Type:    n.Type.String(),
			Attrs:   n.Attrs,
			Literal: n.Literal,
			Line:    n.Range.StartLine,
		}
		for _, ch := range n.Children {
			out.Children = append(out.Children, convert(ch))
		}
		return out
	}
	raw, err := json.MarshalIndent(convert(doc.Root), "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

func cmdMDPPCheckExamples(args []string) (int, error) {
	if len(args) == 0 {
		return 2, fmt.Errorf("expected one or more markdown files")
	}
	failed := false
	for _, f := range args {
		raw, err := os.ReadFile(f)
		if err != nil {
			return 1, err
		}
		fences, err := frontend.ExtractMDPPKudaFences(raw)
		if err != nil {
			return 1, err
		}
		for _, fence := range fences {
			_, diags, perr := frontend.Parse(f, []byte(fence.Source))
			if perr == nil && len(diags) == 0 {
				continue
			}
			failed = true
			if len(diags) == 0 && perr != nil {
				fmt.Fprintf(os.Stderr, "%s:%d: %v\n", f, fence.StartLine, perr)
				continue
			}
			for _, d := range diags {
				line := fence.StartLine + d.Line
				if d.Line <= 0 {
					line = fence.StartLine
				}
				fmt.Fprintf(os.Stderr, "%s:%d: %s %s\n", f, line, d.Code, d.Message)
			}
		}
	}
	if failed {
		return 1, nil
	}
	return 0, nil
}
