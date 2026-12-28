package main

import (
	"encoding/json"
	"encoding/xml"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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
	"github.com/odvcencio/kuda/verify/testrun"
)

func cmdCheck(args []string) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache for kuda.toml projects")
	locked := fs.Bool("locked", false, "fail closed unless kuda.lock matches all sources, manifests, and stdlib (KD5010)")
	mirOpt := fs.Bool("opt", false, "run pure deterministic Typed MIR optimizer (ir.OptimizeModule) on compiled project modules")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	target := "."
	if len(pos) > 0 {
		target = enclosingPackage(pos[0])
	}

	t0 := time.Now()
	if filepath.Ext(target) == ".kdm" {
		src, rerr := os.ReadFile(target)
		if rerr != nil {
			return 1, fmt.Errorf("read %s: %w", target, rerr)
		}
		file, all := kdm.CheckEntry(target, src, "")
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
	if isWorkspaceProject(target) {
		wsRes, cerr := pkg.CompileWorkspace(target, pkg.Options{
			Target:              ir.TargetC23,
			PtrSize:             8,
			DisableCache:        *noCache,
			EnforceCapabilities: true,
			Locked:              *locked,
		})
		if cerr != nil {
			return 1, cerr
		}
		optNote := ""
		if *mirOpt {
			var st ir.OptStats
			for _, name := range wsRes.Order {
				ms := ir.OptimizeModule(wsRes.Modules[name])
				st.Passes += ms.Passes
				st.FoldedExprs += ms.FoldedExprs
				st.PrunedBranches += ms.PrunedBranches
				st.EliminatedStmts += ms.EliminatedStmts
				st.EliminatedFuncs += ms.EliminatedFuncs
				st.PropagatedCopies += ms.PropagatedCopies
			}
			optNote = fmt.Sprintf(" mir_opt=folded:%d,pruned:%d,stmts:%d,funcs:%d", st.FoldedExprs, st.PrunedBranches, st.EliminatedStmts, st.EliminatedFuncs)
		}
		fmt.Printf("check workspace %s: members=%d order=%v diags=0%s (%.2f ms)\n",
			target, len(wsRes.Order), wsRes.Order, optNote,
			float64(time.Since(t0).Microseconds())/1000.0)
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
				file, all := kdm.CheckEntry(kf, src, projDir)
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
		mod, proj, cerr := compileProjectTargetLocked(target, defTarget, *noCache, *locked)
		if cerr != nil {
			return 1, cerr
		}
		optNote := ""
		if *mirOpt {
			st := ir.OptimizeModule(mod)
			optNote = fmt.Sprintf(" mir_opt=passes:%d,folded:%d,pruned:%d,stmts:%d,funcs:%d,copies:%d",
				st.Passes, st.FoldedExprs, st.PrunedBranches, st.EliminatedStmts, st.EliminatedFuncs, st.PropagatedCopies)
		}
		pkgLabel := proj.Manifest.Package.Name
		if proj.EntryPackage != "" {
			pkgLabel = proj.EntryPackage
		}
		fmt.Printf("check %s: pkg=%s target=%s pkgs=%d funcs=%d diags=0 merkle=%s cache_hit=%v%s (%.2f ms)\n",
			target, pkgLabel, defTarget, len(proj.Order), len(mod.Funcs),
			shortHash(mod.BodyDigest), proj.CacheHit, optNote,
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
				file, all := kdm.CheckEntry(kf, src, target)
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

type junitTestSuites struct {
	XMLName xml.Name         `xml:"testsuites"`
	Suites  []junitTestSuite `xml:"testsuite"`
}

type junitTestSuite struct {
	Name     string          `xml:"name,attr"`
	Tests    int             `xml:"tests,attr"`
	Failures int             `xml:"failures,attr"`
	Time     string          `xml:"time,attr"`
	Cases    []junitTestCase `xml:"testcase"`
}

type junitTestCase struct {
	Name      string        `xml:"name,attr"`
	ClassName string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Body    string `xml:",chardata"`
}

type testJSONReport struct {
	Target   string               `json:"target"`
	Passed   int                  `json:"passed"`
	Failed   int                  `json:"failed"`
	Filter   string               `json:"filter,omitempty"`
	Duration float64              `json:"duration_ms"`
	Reports  []verify.ProofReport `json:"reports"`
}

func filterModuleByRegex(mod *ir.Module, re *regexp.Regexp) *ir.Module {
	if re == nil || mod == nil {
		return mod
	}
	clone := *mod
	keptFuncs := make(map[string]bool)
	var vers []*ir.VerifySpec
	for _, vs := range mod.Verifies {
		if re.MatchString(vs.Name) || re.MatchString(vs.FuncName) {
			vers = append(vers, vs)
			keptFuncs[vs.FuncName] = true
		}
	}
	clone.Verifies = vers
	var funcs []*ir.Func
	for _, fn := range mod.Funcs {
		if (fn.IsVerify || fn.IsTest) && !keptFuncs[fn.Name] && !re.MatchString(fn.Name) {
			continue
		}
		funcs = append(funcs, fn)
	}
	clone.Funcs = funcs
	return &clone
}

func writeJUnitFile(path, suiteName string, reports []verify.ProofReport, elapsed time.Duration) error {
	suite := junitTestSuite{
		Name:  suiteName,
		Tests: len(reports),
		Time:  fmt.Sprintf("%.6f", elapsed.Seconds()),
	}
	for _, r := range reports {
		tc := junitTestCase{
			Name:      r.Name,
			ClassName: suiteName,
			Time:      fmt.Sprintf("%.6f", r.Duration.Seconds()),
		}
		if !r.Verdict.OK() {
			msg := string(r.Verdict)
			body := r.Format()
			if r.Witness != nil && r.Witness.Message != "" {
				msg = r.Witness.Message
			}
			tc.Failure = &junitFailure{Message: msg, Body: body}
			suite.Failures++
		}
		suite.Cases = append(suite.Cases, tc)
	}
	raw, err := xml.MarshalIndent(junitTestSuites{Suites: []junitTestSuite{suite}}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(xml.Header), append(raw, '\n')...), 0o644)
}

func cmdTest(args []string) (int, error) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var perf measurementFlags
	perf.flags(fs)
	seed := fs.Uint64("seed", 1, "deterministic seed for test/verify blocks")
	trials := fs.Int("trials", 32, "property trials per verify block")
	filter := fs.String("filter", "", "regex filter for test/verify names")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache for kuda.toml projects")
	locked := fs.Bool("locked", false, "fail closed unless kuda.lock matches all sources, manifests, and stdlib (KD5010)")
	junitOut := fs.String("junit", "", "write JUnit XML test report to file")
	asJSON := fs.Bool("json", false, "print structured JSON test report")
	simMode := fs.Bool("sim", false, "run deterministic simulation testing (verify.RunSimulation)")
	simRuns := fs.Int("runs", 16, "number of simulation seeds/runs for --sim")
	simFaults := fs.String("faults", "crash,drop,reorder,latency,skew", "comma-separated simulation fault classes for --sim")
	var suite testrun.RunOptions
	tier := fs.String("tier", "unit", "comma-separated test tiers (unit, integration, e2e)")
	fs.Func("tag", "require a tag (repeatable)", func(tag string) error { suite.Tags = append(suite.Tags, tag); return nil })
	fs.Func("exclude-tag", "exclude a tag (repeatable)", func(tag string) error { suite.ExcludeTags = append(suite.ExcludeTags, tag); return nil })
	fs.BoolVar(&suite.Slow, "slow", false, "include slow cases")
	fs.BoolVar(&suite.ListOnly, "list", false, "list selected cases without running them")
	fs.IntVar(&suite.Jobs, "jobs", runtime.GOMAXPROCS(0), "maximum concurrent workers")
	fs.DurationVar(&suite.Timeout, "timeout", 30*time.Second, "time limit per case")
	fs.BoolVar(&suite.FailFast, "fail-fast", false, "stop scheduling after a failure")
	fs.BoolVar(&suite.PropertyOnly, "property", false, "select property campaigns only")
	fs.IntVar(&suite.Shrink, "shrink", 1000, "maximum shrink attempts")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	var filterRe *regexp.Regexp
	if *filter != "" {
		filterRe, err = regexp.Compile(*filter)
		if err != nil {
			return 2, fmt.Errorf("invalid --filter regex %q: %w", *filter, err)
		}
	}
	if perf.enabled(fs) {
		return perf.run(fs, pos, filterRe, suite.Timeout, *locked, *asJSON, suite.ListOnly)
	}
	target := "."
	if len(pos) > 0 {
		target = pos[0]
	}

	t0 := time.Now()
	if *simMode {
		var faults []verify.SimFaultKind
		for _, tok := range strings.Split(*simFaults, ",") {
			if s := strings.ToLower(strings.TrimSpace(tok)); s != "" {
				faults = append(faults, verify.SimFaultKind(s))
			}
		}
		// Building an executable eliminates the test and verify roots.
		// As with verify, a named source loads its ordinary package. Include
		// *_test.kd siblings for directory, manifest and *_test.kd inputs.
		mod, _, cerr := loadVerifyTarget(target, filepath.Ext(target) != ".kd", *noCache, *locked)
		if cerr != nil {
			return 1, cerr
		}
		srep, serr := verify.RunSimulation(mod, verify.SimConfig{
			Filter: filterRe,
			Seed:   *seed,
			Runs:   *simRuns,
			Faults: faults,
		})
		if serr != nil {
			return 1, serr
		}
		if *asJSON {
			raw, merr := json.MarshalIndent(srep, "", "  ")
			if merr != nil {
				return 1, merr
			}
			fmt.Println(string(raw))
		} else {
			fmt.Println(srep.Format())
		}
		if !srep.Passed {
			return 1, nil
		}
		return 0, nil
	}
	allReports := make([]verify.ProofReport, 0)
	finish := func(suiteName string, passed, failed int, human string) (int, error) {
		dur := time.Since(t0)
		if *junitOut != "" {
			if jerr := writeJUnitFile(*junitOut, suiteName, allReports, dur); jerr != nil {
				return 1, fmt.Errorf("write junit %s: %w", *junitOut, jerr)
			}
		}
		if *asJSON {
			raw, merr := json.MarshalIndent(testJSONReport{
				Target:   target,
				Passed:   passed,
				Failed:   failed,
				Filter:   *filter,
				Duration: float64(dur.Microseconds()) / 1000.0,
				Reports:  allReports,
			}, "", "  ")
			if merr != nil {
				return 1, merr
			}
			fmt.Println(string(raw))
		} else if human != "" {
			fmt.Print(human)
		}
		if failed > 0 {
			return 1, nil
		}
		return 0, nil
	}

	runModTests := func(mod *ir.Module) (int, int, error) {
		filtered := filterModuleByRegex(mod, filterRe)
		if len(filtered.Verifies) == 0 {
			hasFn := false
			for _, fn := range filtered.Funcs {
				if fn.IsVerify || fn.IsTest {
					hasFn = true
					break
				}
			}
			if !hasFn {
				return 0, 0, nil
			}
		}
		rep, verr := verify.VerifyModule(filtered, verify.Options{
			Seed:         *seed,
			Trials:       *trials,
			IncludeTests: true,
		})
		if verr != nil {
			return 0, 0, verr
		}
		if !*asJSON && len(rep.Reports) > 0 {
			fmt.Print(rep.Format())
		}
		allReports = append(allReports, rep.Reports...)
		return rep.Passed, rep.Failed, nil
	}

	if filepath.Ext(target) == ".kdm" {
		src, rerr := os.ReadFile(target)
		if rerr != nil {
			return 1, fmt.Errorf("read %s: %w", target, rerr)
		}
		file, all := kdm.CheckEntry(target, src, "")
		if len(all) > 0 {
			fmt.Fprintln(os.Stderr, kdm.RenderDiagnostics(all))
		}
		human := fmt.Sprintf("check %s: pkg=%s components=%d diags=%d (%.2f ms)\n",
			target, file.Package, len(file.Components), len(all),
			float64(time.Since(t0).Microseconds())/1000.0)
		failed := 0
		if kdm.HasErrors(all) {
			failed = 1
		}
		return finish(target, 0, failed, human)
	}
	// Keep ordinary files and projects without test files on the legacy path.
	suite.Target = target
	if filepath.Base(target) == pkg.DefaultManifestFile {
		suite.Target = filepath.Dir(target)
	}
	useSuite := filepath.Base(target) == "..." || strings.HasSuffix(target, "_test.kd")
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "tier":
			for _, name := range strings.Split(*tier, ",") {
				suite.Tiers = append(suite.Tiers, ir.TestTier(strings.TrimSpace(name)))
			}
			useSuite = true
		case "tag", "exclude-tag", "slow", "list", "jobs", "timeout", "fail-fast", "property", "shrink":
			useSuite = true
		}
	})
	if !useSuite {
		if info, err := os.Stat(suite.Target); err == nil && info.IsDir() {
			found, walkErr := testrun.HasTestFiles(suite.Target)
			if walkErr != nil {
				return 3, walkErr
			}
			useSuite = found
		}
	}
	if useSuite {
		if *locked {
			root := suite.Target
			if filepath.Base(root) == "..." || strings.HasSuffix(root, ".kd") {
				root = filepath.Dir(root)
			}
			if isWorkspaceProject(root) {
				_, err = pkg.CompileWorkspace(root, pkg.Options{Target: ir.TargetC23, PtrSize: 8, DisableCache: *noCache, EnforceCapabilities: true, Locked: true})
			} else if isKudaProject(root) {
				_, _, err = compileProjectTargetLocked(root, ir.TargetC23, *noCache, true)
			}
			if err != nil {
				return 1, err
			}
		}
		suite.Seed, suite.Trials, suite.Filter = *seed, *trials, filterRe
		suite.JSON, suite.JUnitPath = *asJSON, *junitOut
		report, code, runErr := testrun.RunSuite(suite)
		if *asJSON {
			if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
				return 3, err
			}
		} else {
			fmt.Print(testrun.FormatText(report))
		}
		return code, runErr
	}
	if isWorkspaceProject(target) {
		wsRes, cerr := pkg.CompileWorkspace(target, pkg.Options{
			Target:              ir.TargetC23,
			PtrSize:             8,
			DisableCache:        *noCache,
			EnforceCapabilities: true,
			Locked:              *locked,
		})
		if cerr != nil {
			return 1, cerr
		}
		passed, failed := 0, 0
		for _, name := range wsRes.Order {
			p, f, verr := runModTests(wsRes.Modules[name])
			if verr != nil {
				return 1, verr
			}
			passed += p
			failed += f
		}
		human := fmt.Sprintf("test workspace %s: members=%d executed_passed=%d executed_failed=%d (%.2f ms)\n",
			target, len(wsRes.Order), passed, failed, float64(time.Since(t0).Microseconds())/1000.0)
		return finish(target, passed, failed, human)
	}
	if isKudaProject(target) {
		mod, proj, cerr := compileProjectTargetLocked(target, ir.TargetC23, *noCache, *locked)
		if cerr != nil {
			return 1, cerr
		}
		passed, failed, verr := runModTests(mod)
		if verr != nil {
			return 1, verr
		}
		human := fmt.Sprintf("test %s: pkg=%s pkgs=%d executed_passed=%d executed_failed=%d merkle=%s cache_hit=%v (%.2f ms)\n",
			target, proj.Manifest.Package.Name, len(proj.Order), passed, failed,
			shortHash(mod.BodyDigest), proj.CacheHit,
			float64(time.Since(t0).Microseconds())/1000.0)
		return finish(proj.Manifest.Package.Name, passed, failed, human)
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
		mod, _, cerr := compileProjectTargetLocked(projDir, defaultProjectTarget(projDir), *noCache, *locked)
		if cerr != nil {
			return 1, fmt.Errorf("compile project %s: %w", projDir, cerr)
		}
		p, f, verr := runModTests(mod)
		if verr != nil {
			return 1, fmt.Errorf("verify project %s: %w", projDir, verr)
		}
		totalPassed += p
		totalFailed += f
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
		p, fa, verr := runModTests(mod)
		if verr != nil {
			return 1, fmt.Errorf("verify %s: %w", f, verr)
		}
		totalPassed += p
		totalFailed += fa
	}

	human := fmt.Sprintf("test %s: files=%d decls=%d indexed_tests=%d executed_passed=%d executed_failed=%d merkle=%s (%.2f ms)\n",
		target, len(idx.Files), res.Stats.TotalDecls, res.Stats.TotalTests,
		totalPassed, totalFailed, res.Stats.MerkleRoot[:min(16, len(res.Stats.MerkleRoot))],
		float64(time.Since(t0).Microseconds())/1000.0)
	return finish(target, totalPassed, totalFailed, human)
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

func cmdLSP(args []string) (int, error) {
	fs := flag.NewFlagSet("lsp", flag.ContinueOnError)
	root := fs.String("root", ".", "workspace directory to index")
	probe := fs.Bool("probe", false, "report capabilities without starting the server")
	asJSON := fs.Bool("json", false, "print the probe report as JSON")
	var opts lsp.ProbeOptions
	fs.StringVar(&opts.Client, "client", "", "client profile (neovim, helix, vscode, zed)")
	fs.BoolVar(&opts.Strict, "strict", false, "fail if a required capability is unavailable")
	fs.StringVar(&opts.ClientCapabilitiesPath, "client-capabilities", "", "client capabilities JSON file")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if fs.NArg() != 0 {
		return 2, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *probe {
		return runLSPProbe(*root, *asJSON, opts)
	}
	if *asJSON || opts.Strict || opts.Client != "" || opts.ClientCapabilitiesPath != "" {
		return 2, fmt.Errorf("client and report flags require --probe")
	}
	idx, _, err := check.CheckPath(*root)
	if err != nil {
		return 1, err
	}
	defer idx.Layer.Close()

	srv, err := lsp.NewServer(idx, nil)
	if err != nil {
		return 1, err
	}
	defer srv.Close()
	if err := srv.ServeStream(os.Stdin, os.Stdout); err != nil {
		return 1, err
	}
	return 0, nil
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
