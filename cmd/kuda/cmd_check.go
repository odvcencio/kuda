package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/lsp"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func cmdCheck(args []string) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache for kuda.toml projects")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	target := "."
	if len(pos) > 0 {
		target = pos[0]
	}

	t0 := time.Now()
	if filepath.Ext(target) == ".kdm" {
		src, rerr := os.ReadFile(target)
		if rerr != nil {
			return 1, fmt.Errorf("read %s: %w", target, rerr)
		}
		file, pdiags := kdm.Parse(target, src)
		cdiags := kdm.Check(file)
		all := append(pdiags, cdiags...)
		if len(all) > 0 {
			fmt.Fprintln(os.Stderr, kdm.RenderDiagnostics(all))
		}
		fmt.Printf("check %s: pkg=%s components=%d diags=%d (%.2f ms)\n",
			target, file.Package, len(file.Components), len(all),
			float64(time.Since(t0).Microseconds())/1000.0)
		if kdm.HasErrors(all) {
			return 1, nil
		}
		return 0, nil
	}
	if isKudaProject(target) {
		projDir := target
		if info, serr := os.Stat(target); serr == nil && !info.IsDir() {
			projDir = filepath.Dir(target)
		}
		if kdmFiles, kdCount := findProjectKDMFiles(projDir); kdCount == 0 && len(kdmFiles) > 0 {
			totalDiags := 0
			totalComps := 0
			hasErr := false
			for _, kf := range kdmFiles {
				src, rerr := os.ReadFile(kf)
				if rerr != nil {
					return 1, fmt.Errorf("read %s: %w", kf, rerr)
				}
				file, pdiags := kdm.Parse(kf, src)
				cdiags := kdm.Check(file)
				all := append(pdiags, cdiags...)
				totalDiags += len(all)
				totalComps += len(file.Components)
				if len(all) > 0 {
					fmt.Fprintln(os.Stderr, kdm.RenderDiagnostics(all))
				}
				if kdm.HasErrors(all) {
					hasErr = true
				}
			}
			fmt.Printf("check %s: files=%d components=%d diags=%d (%.2f ms)\n",
				target, len(kdmFiles), totalComps, totalDiags,
				float64(time.Since(t0).Microseconds())/1000.0)
			if hasErr {
				return 1, nil
			}
			return 0, nil
		}
		defTarget := defaultProjectTarget(target)
		mod, proj, cerr := compileProjectTarget(target, defTarget, *noCache)
		if cerr != nil {
			return 1, cerr
		}
		fmt.Printf("check %s: pkg=%s target=%s pkgs=%d funcs=%d diags=0 merkle=%s cache_hit=%v (%.2f ms)\n",
			target, proj.Manifest.Package.Name, defTarget, len(proj.Order), len(mod.Funcs),
			shortHash(mod.BodyDigest), proj.CacheHit,
			float64(time.Since(t0).Microseconds())/1000.0)
		return 0, nil
	}

	if info, serr := os.Stat(target); serr == nil && info.IsDir() && !isKudaProject(target) {
		if kdmFiles, kdCount := findProjectKDMFiles(target); kdCount == 0 && len(kdmFiles) > 0 {
			totalDiags := 0
			totalComps := 0
			hasErr := false
			for _, kf := range kdmFiles {
				src, rerr := os.ReadFile(kf)
				if rerr != nil {
					return 1, fmt.Errorf("read %s: %w", kf, rerr)
				}
				file, pdiags := kdm.Parse(kf, src)
				cdiags := kdm.Check(file)
				all := append(pdiags, cdiags...)
				totalDiags += len(all)
				totalComps += len(file.Components)
				if len(all) > 0 {
					fmt.Fprintln(os.Stderr, kdm.RenderDiagnostics(all))
				}
				if kdm.HasErrors(all) {
					hasErr = true
				}
			}
			fmt.Printf("check %s: files=%d components=%d diags=%d (%.2f ms)\n",
				target, len(kdmFiles), totalComps, totalDiags,
				float64(time.Since(t0).Microseconds())/1000.0)
			if hasErr {
				return 1, nil
			}
			return 0, nil
		}
	}

	idx, res, err := check.CheckPath(target)
	if err != nil {
		return 1, err
	}
	defer idx.Layer.Close()

	for _, d := range res.Diagnostics {
		if d.Rendered != "" {
			fmt.Fprintln(os.Stderr, d.Rendered)
		} else {
			fmt.Fprintf(os.Stderr, "%s: %s\n", d.File, d.Diag.Message)
		}
	}

	fmt.Printf("check %s: files=%d decls=%d tests=%d diags=%d merkle=%s (%.2f ms)\n",
		target, len(idx.Files), res.Stats.TotalDecls, res.Stats.TotalTests,
		len(res.Diagnostics), res.Stats.MerkleRoot[:min(16, len(res.Stats.MerkleRoot))],
		float64(time.Since(t0).Microseconds())/1000.0)
	if len(res.Diagnostics) > 0 {
		return 1, nil
	}
	return 0, nil
}

func cmdTest(args []string) (int, error) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	seed := fs.Uint64("seed", 1, "deterministic seed for test/verify blocks")
	trials := fs.Int("trials", 32, "property trials per verify block")
	filter := fs.String("filter", "", "substring filter for test/verify names")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache for kuda.toml projects")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	target := "."
	if len(pos) > 0 {
		target = pos[0]
	}

	t0 := time.Now()
	if filepath.Ext(target) == ".kdm" {
		src, rerr := os.ReadFile(target)
		if rerr != nil {
			return 1, fmt.Errorf("read %s: %w", target, rerr)
		}
		file, pdiags := kdm.Parse(target, src)
		cdiags := kdm.Check(file)
		all := append(pdiags, cdiags...)
		if len(all) > 0 {
			fmt.Fprintln(os.Stderr, kdm.RenderDiagnostics(all))
		}
		fmt.Printf("check %s: pkg=%s components=%d diags=%d (%.2f ms)\n",
			target, file.Package, len(file.Components), len(all),
			float64(time.Since(t0).Microseconds())/1000.0)
		if kdm.HasErrors(all) {
			return 1, nil
		}
		return 0, nil
	}
	if isKudaProject(target) {
		mod, proj, cerr := compileProjectTarget(target, ir.TargetC23, *noCache)
		if cerr != nil {
			return 1, cerr
		}
		passed, failed := 0, 0
		if len(mod.Verifies) > 0 {
			rep, verr := verify.VerifyModule(mod, verify.Options{
				Seed:         *seed,
				Trials:       *trials,
				Filter:       *filter,
				IncludeTests: true,
			})
			if verr != nil {
				return 1, verr
			}
			if len(rep.Reports) > 0 {
				fmt.Print(rep.Format())
			}
			passed, failed = rep.Passed, rep.Failed
		}
		fmt.Printf("test %s: pkg=%s pkgs=%d executed_passed=%d executed_failed=%d merkle=%s cache_hit=%v (%.2f ms)\n",
			target, proj.Manifest.Package.Name, len(proj.Order), passed, failed,
			shortHash(mod.BodyDigest), proj.CacheHit,
			float64(time.Since(t0).Microseconds())/1000.0)
		if failed > 0 {
			return 1, nil
		}
		return 0, nil
	}

	idx, res, err := check.CheckPath(target)
	if err != nil {
		return 1, err
	}
	defer idx.Layer.Close()

	for _, d := range res.Diagnostics {
		if d.Rendered != "" {
			fmt.Fprintln(os.Stderr, d.Rendered)
		} else {
			fmt.Fprintf(os.Stderr, "%s: %s\n", d.File, d.Diag.Message)
		}
	}
	if len(res.Diagnostics) > 0 {
		return 1, fmt.Errorf("check failed with %d diagnostic(s)", len(res.Diagnostics))
	}

	lcFiles, subProjects, err := collectTestTargets(target)
	if err != nil {
		return 1, err
	}

	totalPassed := 0
	totalFailed := 0
	for _, projDir := range subProjects {
		mod, _, cerr := compileProjectTarget(projDir, defaultProjectTarget(projDir), true)
		if cerr != nil {
			return 1, fmt.Errorf("compile project %s: %w", projDir, cerr)
		}
		if len(mod.Verifies) == 0 {
			continue
		}
		rep, verr := verify.VerifyModule(mod, verify.Options{
			Seed:         *seed,
			Trials:       *trials,
			Filter:       *filter,
			IncludeTests: true,
		})
		if verr != nil {
			return 1, fmt.Errorf("verify project %s: %w", projDir, verr)
		}
		if len(rep.Reports) > 0 {
			fmt.Print(rep.Format())
		}
		totalPassed += rep.Passed
		totalFailed += rep.Failed
	}
	for _, f := range lcFiles {
		src, rerr := os.ReadFile(f)
		if rerr != nil {
			return 1, rerr
		}
		mod, diags, cerr := frontend.Compile(f, src)
		if cerr != nil {
			if len(diags) > 0 {
				return 1, fmt.Errorf("compile %s:\n%s", f, frontend.RenderDiagnostics(src, diags))
			}
			return 1, fmt.Errorf("compile %s: %w", f, cerr)
		}
		if len(mod.Verifies) == 0 {
			continue
		}
		rep, verr := verify.VerifyModule(mod, verify.Options{
			Seed:         *seed,
			Trials:       *trials,
			Filter:       *filter,
			IncludeTests: true,
		})
		if verr != nil {
			return 1, fmt.Errorf("verify %s: %w", f, verr)
		}
		if len(rep.Reports) > 0 {
			fmt.Print(rep.Format())
		}
		totalPassed += rep.Passed
		totalFailed += rep.Failed
	}

	fmt.Printf("test %s: files=%d decls=%d indexed_tests=%d executed_passed=%d executed_failed=%d merkle=%s (%.2f ms)\n",
		target, len(idx.Files), res.Stats.TotalDecls, res.Stats.TotalTests,
		totalPassed, totalFailed, res.Stats.MerkleRoot[:min(16, len(res.Stats.MerkleRoot))],
		float64(time.Since(t0).Microseconds())/1000.0)
	if totalFailed > 0 {
		return 1, nil
	}
	return 0, nil
}

func collectTestTargets(target string) (files []string, projects []string, err error) {
	st, err := os.Stat(target)
	if err != nil {
		return nil, nil, err
	}
	if !st.IsDir() {
		return []string{target}, nil, nil
	}
	err = filepath.WalkDir(target, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			if p != target {
				if _, merr := os.Stat(filepath.Join(p, pkg.DefaultManifestFile)); merr == nil {
					projects = append(projects, p)
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasSuffix(p, ".kd") {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	sort.Strings(projects)
	return files, projects, err
}

func collectLCFiles(target string) ([]string, error) {
	st, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return []string{target}, nil
	}
	var out []string
	err = filepath.WalkDir(target, func(p string, d os.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || !strings.HasSuffix(p, ".kd") {
			return werr
		}
		out = append(out, p)
		return nil
	})
	sort.Strings(out)
	return out, err
}

func findProjectKDMFiles(root string) ([]string, int) {
	var kdmFiles []string
	kdCount := 0
	srcDir := filepath.Join(root, "src")
	if info, err := os.Stat(srcDir); err == nil && info.IsDir() {
		root = srcDir
	}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == ".kuda" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(p) {
		case ".kdm":
			kdmFiles = append(kdmFiles, p)
		case ".kd":
			kdCount++
		}
		return nil
	})
	sort.Strings(kdmFiles)
	return kdmFiles, kdCount
}

func cmdLSP(args []string) error {
	fs := flag.NewFlagSet("lsp", flag.ContinueOnError)
	root := fs.String("root", ".", "workspace directory to index")
	if err := fs.Parse(args); err != nil {
		return err
	}
	idx, _, err := check.CheckPath(*root)
	if err != nil {
		return err
	}
	defer idx.Layer.Close()

	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		return err
	}
	defer srv.Close()
	return srv.ServeStream(os.Stdin, os.Stdout)
}

func cmdAcid(args []string) error {
	fs := flag.NewFlagSet("acid", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output acid inspection result as JSON")
	root := fs.String("root", "", "optional workspace root directory (defaults to file directory)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: kuda acid <file.kd:line>")
	}
	target := fs.Arg(0)
	colon := strings.LastIndex(target, ":")
	if colon <= 0 || colon == len(target)-1 {
		return fmt.Errorf("expected <file.kd:line>, got %q", target)
	}
	filePath := target[:colon]
	line, err := strconv.Atoi(target[colon+1:])
	if err != nil || line < 1 {
		return fmt.Errorf("invalid 1-based line number in %q", target)
	}

	indexTarget := *root
	if indexTarget == "" {
		indexTarget = filepath.Dir(filePath)
		if indexTarget == "" {
			indexTarget = "."
		}
	}
	idx, _, err := check.CheckPath(indexTarget)
	if err != nil {
		return err
	}
	defer idx.Layer.Close()

	lookupFile := filePath
	if rel, rerr := filepath.Rel(indexTarget, filePath); rerr == nil && !strings.HasPrefix(rel, "..") {
		lookupFile = filepath.ToSlash(rel)
	}
	info, err := idx.InspectAt(lookupFile, line, nil)
	if err != nil {
		return err
	}

	if *asJSON {
		raw, err := json.MarshalIndent(info, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}

	if info.AcidSummary != "" {
		fmt.Println(info.AcidSummary)
	} else {
		fmt.Printf("%s:%d %s %s\n", info.File, info.Line, info.Kind, info.InferredSignature)
		fmt.Printf("  sig_digest:  %s\n", info.SigDigest)
		fmt.Printf("  body_digest: %s\n", info.BodyDigest)
		fmt.Printf("  uses:        %v\n", info.ActiveUses)
		fmt.Printf("  callees:     %v\n", info.Callees)
		fmt.Printf("  callers:     %v\n", info.Callers)
		fmt.Printf("  tests:       affected=%d/%d (skipped=%.1f%%)\n",
			len(info.AffectedTests), info.TotalTests, info.SkippedTestsPct)
	}
	return nil
}
