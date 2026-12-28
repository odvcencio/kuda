package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/kdm"
)

func formatSourceBytes(path string, src []byte) ([]byte, error) {
	if filepath.Ext(path) == ".kdm" {
		return kdm.FormatKDM(src)
	}
	return frontend.Format(src)
}

func cmdFmt(args []string) error {
	fs := flag.NewFlagSet("fmt", flag.ContinueOnError)
	write := fs.Bool("w", false, "write formatted output back to source files")
	listOnly := fs.Bool("l", false, "list files whose formatting differs from kuda fmt")
	checkOnly := fs.Bool("check", false, "exit non-zero if any file is not canonically formatted")
	toStdout := fs.Bool("stdout", false, "write formatted output to stdout even for directories")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}

	if len(pos) == 1 && pos[0] == "-" {
		src, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		formatted, err := frontend.Format(src)
		if err != nil {
			return fmt.Errorf("format stdin: %w", err)
		}
		if *listOnly || *checkOnly {
			if !bytes.Equal(src, formatted) {
				fmt.Println("-")
				if *checkOnly {
					return fmt.Errorf("stdin not canonically formatted")
				}
			}
			return nil
		}
		_, err = os.Stdout.Write(formatted)
		return err
	}

	implicitDir := len(pos) == 0
	if implicitDir {
		pos = []string{"."}
	}
	files, anyDir, err := frontend.CollectFormatFiles(pos)
	if err != nil {
		return err
	}
	writeInPlace := *write || (!*checkOnly && !*listOnly && !*toStdout && (implicitDir || anyDir || len(files) > 1))

	var unformatted []string
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			return fmt.Errorf("stat %s: %w", f, err)
		}
		src, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		formatted, err := formatSourceBytes(f, src)
		if err != nil {
			return fmt.Errorf("format %s: %w", f, err)
		}
		changed := !bytes.Equal(src, formatted)
		if *listOnly || *checkOnly {
			if changed {
				fmt.Println(f)
				unformatted = append(unformatted, f)
			}
			continue
		}
		if writeInPlace {
			if changed {
				mode := info.Mode().Perm()
				if mode == 0 {
					mode = 0o644
				}
				if err := os.WriteFile(f, formatted, mode); err != nil {
					return fmt.Errorf("write %s: %w", f, err)
				}
				fmt.Println(f)
			}
		} else {
			if _, err := os.Stdout.Write(formatted); err != nil {
				return err
			}
		}
	}
	if *checkOnly && len(unformatted) > 0 {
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
