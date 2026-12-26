package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/odvcencio/kuda/frontend"
)

func cmdFmt(args []string) error {
	fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
	write := fs.Bool("w", false, "write formatted output back to source files")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("missing input <file.kd>")
	}
	for _, f := range fs.Args() {
		src, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		formatted, err := frontend.Format(src)
		if err != nil {
			return fmt.Errorf("format %s: %w", f, err)
		}
		if *write {
			if err := os.WriteFile(f, formatted, 0o644); err != nil {
				return fmt.Errorf("write %s: %w", f, err)
			}
		} else {
			os.Stdout.Write(formatted)
		}
	}
	return nil
}

func cmdExplain(args []string) error {
	fs := flag.NewFlagSet("explain", flag.ContinueOnError)
	line := fs.Int("line", 0, "focus explanation on the declaration enclosing this 1-based line")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("missing input <file.kd>")
	}
	inFile := fs.Arg(0)
	src, err := os.ReadFile(inFile)
	if err != nil {
		return fmt.Errorf("read %s: %w", inFile, err)
	}
	out, err := frontend.Explain(inFile, src, *line)
	if err != nil {
		return err
	}
	fmt.Print(out)
	return nil
}
