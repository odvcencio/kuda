package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/legacy"
	"github.com/odvcencio/kuda/std/decimal"
)

func cmdPort(args []string) (int, error) {
	if len(args) < 1 {
		return 2, fmt.Errorf("usage: kuda port <cobol|fortran> [-o dir] [--verify] [--cases N] <file>")
	}
	lang, ok := legacy.ParseLanguage(args[0])
	rest := args[1:]
	if !ok {
		// Allow `kuda port [-o dir] <file.cob|file.f90>` auto-detection too.
		rest = args
	}

	fs := flag.NewFlagSet("port", flag.ContinueOnError)
	outDir := fs.String("o", "", "output directory for lowered .kd, .c, and .port-receipt.json")
	pkgName := fs.String("pkg", "", "package name override")
	doVerify := fs.Bool("verify", true, "run differential golden + property equivalence oracle via ftlc")
	cases := fs.Int("cases", legacy.DefaultVerifyCases, "number of oracle verification cases")
	seed := fs.Uint64("seed", 0, "deterministic oracle seed")
	ebcdic := fs.Bool("ebcdic", false, "use CP037 EBCDIC wire encoding for COBOL records")
	bankers := fs.Bool("bankers", false, "use RoundHalfEven (banker's rounding) for COBOL ROUNDED")
	if err := fs.Parse(rest); err != nil {
		return 2, err
	}
	if fs.NArg() < 1 {
		return 2, fmt.Errorf("missing legacy source file")
	}
	inFile := fs.Arg(0)
	if !ok {
		lang, ok = legacy.DetectLanguage(inFile)
		if !ok {
			return 2, fmt.Errorf("could not detect legacy language for %q; pass `cobol` or `fortran`", inFile)
		}
	}

	src, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}

	t0 := time.Now()
	opts := legacy.PortOptions{
		PackageName: *pkgName,
	}
	if *ebcdic {
		opts.WireEncoding = decimal.EncodingEBCDIC
	}
	if *bankers {
		opts.HasRoundedMode = true
		opts.RoundedMode = decimal.RoundHalfEven
	}

	res, err := legacy.PortSource(lang, inFile, src, opts)
	if err != nil {
		return 1, err
	}

	var vsum *legacy.VerifySummary
	if *doVerify {
		vsum, err = legacy.VerifyPort(res, legacy.VerifyOptions{
			NumCases:     *cases,
			Seed:         *seed,
			WireEncoding: opts.WireEncoding,
		})
		if err != nil {
			return 1, err
		}
	}

	if *outDir != "" {
		if err := os.MkdirAll(*outDir, 0o755); err != nil {
			return 1, err
		}
		stem := strings.ToLower(res.UnitName)
		if stem == "" {
			stem = defaultStem(inFile)
		}
		lcPath := filepath.Join(*outDir, stem+".kd")
		cPath := filepath.Join(*outDir, stem+".c")
		recPath := filepath.Join(*outDir, stem+".port-receipt.json")
		if err := os.WriteFile(lcPath, []byte(res.KudaSource), 0o644); err != nil {
			return 1, err
		}
		if err := os.WriteFile(cPath, []byte(res.C23Source), 0o644); err != nil {
			return 1, err
		}
		recJSON, err := res.Receipt.MarshalJSONIndent()
		if err != nil {
			return 1, err
		}
		if err := os.WriteFile(recPath, recJSON, 0o644); err != nil {
			return 1, err
		}
		fmt.Printf("port %s %s -> %s (unit=%s hazards=%d elapsed=%.1f ms)\n",
			lang, inFile, *outDir, res.UnitName, len(res.Receipt.Hazards),
			float64(time.Since(t0).Microseconds())/1000.0)
	} else {
		fmt.Print(res.KudaSource)
	}

	if vsum != nil {
		passed := vsum.TotalCases - vsum.FailedCases
		fmt.Printf("  oracle: passed=%d/%d max_abs_err=%.3e zero_alloc=%v vectorized_loops=%d\n",
			passed, vsum.TotalCases, vsum.MaxAbsErr, vsum.FTLCZeroAlloc, vsum.FTLCVectorizedLoops)
		if !vsum.Passed {
			return 1, nil
		}
	}
	return 0, nil
}
