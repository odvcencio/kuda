package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/odvcencio/kuda/bootstrap/ddc"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/kudac"
	"github.com/odvcencio/kuda/selfhost"
)

func cmdBootstrap(args []string) (int, error) {
	fs := flag.NewFlagSet("bootstrap", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output BootstrapReport as JSON")
	keepDir := fs.String("keep-dir", "", "optional directory to retain stage1/2/3 artifacts")
	skipParity := fs.Bool("skip-parser-parity", false, "skip 100/100 emit/c23parser CST parity check")
	srcPath := fs.String("source", "", "override selfhost/compiler.kd, or the kudac source directory with --emit-kudac")
	emit := fs.Bool("emit-kudac", false, "print the pure Kuda compiler source with its grammar for kuda build")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}

	if *emit {
		if *asJSON || *keepDir != "" || *skipParity || fs.NArg() != 0 {
			return 2, fmt.Errorf("usage: kuda bootstrap --emit-kudac [--source kudac/]")
		}
		if err := emitKudac(*srcPath); err != nil {
			return 1, err
		}
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	opts := selfhost.BootstrapOptions{
		SourcePath:         *srcPath,
		WorkDir:            *keepDir,
		KeepArtifacts:      *keepDir != "",
		VerifyParserParity: !*skipParity,
	}
	rep, err := selfhost.RunBootstrap(ctx, opts)
	if err != nil {
		return 1, err
	}

	if *asJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return 1, err
		}
		fmt.Println(string(raw))
	} else {
		fmt.Printf("kuda bootstrap (compiler.kd: %d LOC, %d B, cst_errors=%d)\n",
			rep.SelfHostLOC, rep.SelfHostBytes, rep.CSTErrorNodes)
		fmt.Printf("  stage1: c=%d B (%s) elf=%d B (%s) zero_alloc=%v (emit=%.2f ms, compile=%.2f ms)\n",
			rep.Stage1CBytes, shortHash(rep.Stage1CSHA256), rep.Stage1BinBytes, shortHash(rep.Stage1BinSHA256),
			rep.Stage1AllZeroAlloc, rep.Stage0To1EmitMs, rep.Stage1CompileMs)
		fmt.Printf("  stage2: c=%d B (%s) elf=%d B (%s) zero_alloc=%v (emit=%.2f ms, compile=%.2f ms)\n",
			rep.Stage2CBytes, shortHash(rep.Stage2CSHA256), rep.Stage2BinBytes, shortHash(rep.Stage2BinSHA256),
			rep.Stage2AllZeroAlloc, rep.Stage2EmitMs, rep.Stage2CompileMs)
		fmt.Printf("  stage3: c=%d B (%s) elf=%d B (%s) zero_alloc=%v (emit=%.2f ms, compile=%.2f ms)\n",
			rep.Stage3CBytes, shortHash(rep.Stage3CSHA256), rep.Stage3BinBytes, shortHash(rep.Stage3BinSHA256),
			rep.Stage3AllZeroAlloc, rep.Stage3EmitMs, rep.Stage3CompileMs)
		fmt.Printf("  fixed_point: c=%v bin=%v novel_ok=%v neg_diags_ok=%v\n",
			rep.FixedPointC, rep.FixedPointBin, rep.NovelProgramOK, rep.NegativeDiagnosticsOK)
	}

	if !rep.FixedPointC || !rep.FixedPointBin || !rep.NovelProgramOK {
		return 1, nil
	}
	return 0, nil
}

func emitKudac(path string) error {
	var units fs.FS
	if path != "" {
		dir, err := os.OpenRoot(path)
		if err != nil {
			return err
		}
		defer dir.Close()
		units = dir.FS()
	}
	lang, err := grammar.Language()
	if err != nil {
		return err
	}
	blob, err := ddc.EncodeGTSV3Raw(lang)
	if err != nil {
		return err
	}
	src, err := kudac.DriverSource(units, blob)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(src)
	return err
}

func shortHash(h string) string {
	if len(h) > 16 {
		return h[:16]
	}
	return h
}
