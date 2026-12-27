package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/kdm"
)

func cmdFmt(args []string) error {
	fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
	write := fs.Bool("w", false, "write formatted output back to source files")
	checkOnly := fs.Bool("check", false, "exit non-zero if any file is not canonically formatted")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return fmt.Errorf("missing input <file.kd|file.kdm>")
	}
	var unformatted []string
	for _, f := range pos {
		src, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		var formatted []byte
		if filepath.Ext(f) == ".kdm" {
			formatted, err = kdm.FormatKDM(src)
		} else {
			formatted, err = frontend.Format(src)
		}
		if err != nil {
			return fmt.Errorf("format %s: %w", f, err)
		}
		if *checkOnly {
			if !bytes.Equal(src, formatted) {
				unformatted = append(unformatted, f)
			}
			continue
		}
		if *write {
			if err := os.WriteFile(f, formatted, 0o644); err != nil {
				return fmt.Errorf("write %s: %w", f, err)
			}
		} else {
			os.Stdout.Write(formatted)
		}
	}
	if len(unformatted) > 0 {
		return fmt.Errorf("files not canonically formatted: %v", unformatted)
	}
	return nil
}

func cmdExplain(args []string) error {
	fs := flag.NewFlagSet("explain", flag.ContinueOnError)
	line := fs.Int("line", 0, "focus explanation on the declaration enclosing this 1-based line")
	asJSON := fs.Bool("json", false, "emit machine-readable JSON explanation (including fusion proofs and capture layouts)")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	src, err := os.ReadFile(inFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", inFile, err)
	}
	if *asJSON {
		out, err := frontend.ExplainJSON(inFile, src, *line)
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	out, err := frontend.Explain(inFile, src, *line)
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}
