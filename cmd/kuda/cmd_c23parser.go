package main

import (
	"flag"
	"fmt"

	"github.com/odvcencio/kuda/emit/c23parser"
)

func cmdEmitC23Parser(args []string) error {
	fs := flag.NewFlagSet("emit-c23-parser", flag.ContinueOnError)
	outDir := fs.String("o", "dist/c23parser", "output directory for generated C23 parser and static ELF")
	skipParity := fs.Bool("skip-parity", false, "skip 100-file differential CST S-expression parity verification")
	nativeArch := fs.Bool("native", false, "pass -march=native to ftlc")
	keepCorpus := fs.Bool("keep-corpus", false, "retain materialized corpus/*.kd files in output directory")
	if err := fs.Parse(args); err != nil {
		return err
	}

	res, err := c23parser.EmitAndVerify(c23parser.Options{
		OutDir:     *outDir,
		NativeArch: *nativeArch,
		SkipParity: *skipParity,
		KeepCorpus: *keepCorpus,
	})
	if err != nil {
		return err
	}

	fmt.Printf("emit-c23-parser -> %s (%d B static ELF, compile=%.1f ms)\n",
		res.BinaryPath, res.BinaryBytes, res.CompileMs)
	fmt.Printf("  tables: states=%d symbols=%d c23_src=%d B\n",
		res.TableStats.StateCount, res.TableStats.SymbolCount, res.SourceBytes)
	fmt.Printf("  facts:  engine_fns=%d engine_text=%d B allocs=%d syscalls=%d\n",
		res.Facts.EngineFunctions, res.Facts.EngineCodeBytes,
		len(res.Facts.AllocatingEngineFunctions), len(res.Facts.SyscallEngineFunctions))
	if res.Parity != nil {
		fmt.Printf("  parity: %d/%d exact CST S-expr match (%d B, sha256=%s, field_decls=%d==%d, %.1f ms)\n",
			res.Parity.MatchedFiles, res.Parity.TotalFiles, res.Parity.SExprTotalBytes,
			res.Parity.C23SExprSHA256[:min(16, len(res.Parity.C23SExprSHA256))],
			res.Parity.TaprootNamedDecls, res.Parity.C23FieldNamedDecls, res.Parity.ElapsedMs)
	}
	return nil
}
