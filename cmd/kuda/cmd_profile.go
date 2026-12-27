package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/measure"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify/testrun"
)

type profileOutput struct{ kind, path string }

func (p *profileOutput) flags(fs *flag.FlagSet) {
	set := func(kind, path string) error {
		if kind == "" || path == "" || p.kind != "" {
			return errors.New("choose one profile and a nonempty file path")
		}

		if !slices.Contains([]string{"cpu", "arena", "allocs", "heap", "stack", "fiber", "block", "steal", "cap", "gpu", "realtime"}, kind) {
			return fmt.Errorf("unknown profile %q", kind)
		}
		p.kind, p.path = kind, path
		return nil
	}
	fs.Func("cpuprofile", "write a sampled CPU profile", func(s string) error { return set("cpu", s) })
	fs.Func("memprofile", "write a cumulative allocation profile", func(s string) error { return set("allocs", s) })
	fs.Func("profile", "write kind=path (cpu, arena, allocs, heap, stack, fiber, block, steal, cap, gpu, realtime)", func(s string) error {
		k, path, _ := strings.Cut(s, "=")
		return set(k, path)
	})
}

// Never truncate a source file on an incomplete run or follow a symlink.
func atomicOutput(path string, write func(io.Writer) error) error {
	return atomicOutputMode(path, 0600, write)
}

func atomicOutputMode(path string, mode os.FileMode, write func(io.Writer) error) error {
	if ext := filepath.Ext(path); ext == ".kd" || ext == ".kdm" || filepath.Base(path) == pkg.DefaultManifestFile || filepath.Base(path) == pkg.DefaultLockFile {
		return fmt.Errorf("refusing to replace source or manifest %s", path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".kuda-output-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	if err == nil {
		err = f.Chmod(mode)
	}
	cerr := f.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	return os.Rename(f.Name(), path)
}
func (p profileOutput) save(profile *measure.Profile) error {
	if profile == nil {
		return errors.New("missing profile")
	}
	if err := atomicOutput(p.path, profile.Write); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, profile.Summary())
	return nil
}
func (p profileOutput) run(ctx context.Context, m *ir.Module, proj *pkg.Project, mode string, args []string) (int, error) {
	cfg := c23EmitOptions(proj, true, mode == "fibers")
	profile, err := measure.RunProgram(ctx, m, cfg, p.kind, args)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode(), err
		}
		return 1, err
	}
	if err = p.save(profile); err != nil {
		return 1, err
	}
	if len(profile.Failures) > 0 {
		return 1, nil
	}
	return 0, nil
}

// cmdPprof keeps analysis local, including the optional loopback web server.
// Positional arguments are local files, never forwarded as arbitrary flags.
func cmdPprof(args []string) error {
	fs := flag.NewFlagSet("pprof", flag.ContinueOnError)
	web := fs.Bool("web", false, "open local pprof viewer")
	top := fs.Bool("top", false, "print hottest functions")
	diff := fs.String("diff", "", "subtract a baseline profile")
	list := fs.String("list", "", "annotate matching functions")
	files, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	if len(files) != 1 || flagCount(*web, *top, *list != "") > 1 {
		return fmt.Errorf("usage: kuda pprof [--web|--top|--list REGEX] [--diff BASE] FILE")
	}
	argv := []string{"tool", "pprof"}
	switch {
	case *web:
		// pprof picks and advertises a free port only for an empty
		// port string. A literal zero produces an unusable browser URL.
		argv = append(argv, "-http=127.0.0.1:")
	case *top:
		argv = append(argv, "-top")
	case *list != "":
		argv = append(argv, "-list="+*list)
	}
	if *diff != "" {
		files = append(files, *diff)
	}
	for i, path := range files {
		name, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected regular file %s", name)
		}
		files[i] = name
	}
	if len(files) == 2 {
		argv = append(argv, "-diff_base="+files[1])
	}
	cmd := exec.Command("go", append(argv, files[0])...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
func flagCount(v ...bool) int {
	n := 0
	for _, b := range v {
		if b {
			n++
		}
	}
	return n
}

type measurementFlags struct {
	opt                                 measure.Options
	profile                             profileOutput
	bench, duration, compare, coverfile string
	maxRegression                       float64
}

func (f *measurementFlags) flags(fs *flag.FlagSet) {
	f.profile.flags(fs)
	fs.StringVar(&f.bench, "bench", "", "benchmark @bench or bench_ functions matching regex")
	fs.StringVar(&f.duration, "bench-time", "100ms", "duration per sample or exact iterations (e.g. 500x)")
	fs.IntVar(&f.opt.Count, "count", 5, "independent benchmark rounds")
	fs.DurationVar(&f.opt.Deadline, "deadline", 0, "fail if a latency observation exceeds this duration")
	fs.StringVar(&f.opt.Target, "target", "bin", "compiled runner: bin, gopkg, wasm32")
	fs.StringVar(&f.compare, "compare", "", "baseline JSON report")
	fs.Float64Var(&f.maxRegression, "max-regression", 5, "allowed median slowdown in percent")
	fs.BoolVar(&f.opt.Cover, "cover", false, "gather native Kuda source coverage")
	fs.StringVar(&f.coverfile, "coverprofile", "", "write source coverage JSON")
	fs.BoolVar(&f.opt.Race, "race", false, "execute native test blocks with ThreadSanitizer")
}
func (f *measurementFlags) enabled(fs *flag.FlagSet) bool {
	enabled := false
	fs.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "bench", "bench-time", "count", "deadline", "target", "compare", "max-regression", "cover", "coverprofile", "race", "cpuprofile", "memprofile", "profile":
			enabled = true
		}
	})
	return enabled
}

func compileMeasurement(path string, target string, locked, tests bool, filter *regexp.Regexp) (*ir.Module, error) {
	var ptr uint32 = 8
	if target == "wasm32" {
		ptr = 4
	}
	if filepath.Ext(path) == ".kd" {
		if locked {
			return nil, fmt.Errorf("--locked requires a package")
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		file, _, err := frontend.Parse(path, src)
		if err != nil {
			return nil, err
		}
		if tests {
			if err = testrun.CheckCompiledTests(file, filter); err != nil {
				return nil, err
			}
		}
		cf, ds := frontend.Check(file, frontend.WithPtrSize(ptr))
		if len(ds) > 0 {
			return nil, &frontend.DiagnosticError{Src: src, Diags: ds}
		}
		return frontend.Lower(cf)
	}
	// Discover before DCE, which otherwise removes private test entrypoints.
	mod, proj, err := pkg.CompilePackage(path, pkg.Options{IncludeTests: true, DisableCache: true, EnforceCapabilities: true, PtrSize: ptr, Locked: locked})
	if err == nil && tests {
		for _, file := range proj.PkgByName[proj.EntryPackage].ASTs {
			if err = testrun.CheckCompiledTests(file, filter); err != nil {
				return nil, err
			}
		}
	}
	return mod, err
}

func (f measurementFlags) run(fs *flag.FlagSet, paths []string, filter *regexp.Regexp, timeout time.Duration, locked, asJSON, list bool) (int, error) {
	var bad string
	fs.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "bench", "bench-time", "count", "deadline", "target", "compare", "max-regression", "cover", "coverprofile", "race", "cpuprofile", "memprofile", "profile", "timeout", "json", "filter", "locked", "list", "no-cache":
		default:
			bad = v.Name
		}
		if v.Name == "max-regression" && f.compare == "" || f.bench == "" && slices.Contains([]string{"count", "bench-time", "compare", "bench", "deadline"}, v.Name) {
			bad = v.Name
		}
	})
	if bad != "" {
		return 2, fmt.Errorf("--%s incompatible with selected measurement mode", bad)
	}
	if len(paths) > 1 {
		return 2, fmt.Errorf("expected one package, file or ./...")
	}
	path := "."
	if len(paths) == 1 {
		path = paths[0]
	}
	o := f.opt
	o.Timeout = timeout
	o.Tests = f.bench == ""
	o.Profile = f.profile.kind
	o.Cover = o.Cover || f.coverfile != ""
	if o.Cover && o.Profile != "" {
		return 2, fmt.Errorf("collect coverage separately from profiles")
	}
	if o.Cover && !o.Tests {
		return 2, fmt.Errorf("collect coverage on tests separately from benchmarks")
	}
	if !o.Tests {
		if filter != nil {
			return 2, fmt.Errorf("use --bench REGEX instead of --filter for benchmarks")
		}
		var err error
		if filter, err = regexp.Compile(f.bench); err != nil {
			return 2, err
		}
	}
	var err error
	if strings.HasSuffix(f.duration, "x") {
		o.Iterations, err = strconv.Atoi(strings.TrimSuffix(f.duration, "x"))
		o.Duration = time.Millisecond
		if err != nil || o.Iterations <= 0 {
			return 2, fmt.Errorf("invalid benchmark iterations")
		}
	} else if o.Duration, err = time.ParseDuration(f.duration); err != nil {
		return 2, err
	}
	if f.maxRegression < 0 || math.IsNaN(f.maxRegression) || math.IsInf(f.maxRegression, 0) {
		return 2, fmt.Errorf("invalid --max-regression")
	}
	var base measure.Report
	if f.compare != "" {
		data, err := os.ReadFile(f.compare)
		if err != nil {
			return 1, err
		}
		if err = json.Unmarshal(data, &base); err != nil {
			return 1, err
		}
	}
	var report *measure.Report
	dirs := []string{path}
	if filepath.Base(path) == "..." {
		dirs = nil
		root := filepath.Dir(path)
		err = filepath.WalkDir(root, func(dir string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			if dir != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			if dirHasKDFiles(dir) {
				dirs = append(dirs, dir)
			}
			return nil
		})
		if err != nil {
			return 1, err
		}
	}
	type selection struct {
		mod   *ir.Module
		cases []measure.Case
	}
	var jobs []selection
	var selected []measure.Case
	for _, dir := range dirs {
		m, err := compileMeasurement(dir, o.Target, locked, o.Tests, filter)
		if err != nil {
			return 1, err
		}
		cases, err := measure.Discover(m, o.Tests, filter)
		if err != nil {
			return 1, err
		}
		if len(cases) == 0 {
			continue
		}
		if len(dirs) > 1 {
			for i := range cases {
				cases[i].Name = filepath.ToSlash(dir) + "/" + cases[i].Name
			}
		}
		jobs = append(jobs, selection{m, cases})
		selected = append(selected, cases...)
	}
	if len(selected) == 0 {
		return 1, fmt.Errorf("no matching compiled workloads in %s", path)
	}
	if list {
		if asJSON {
			return 0, json.NewEncoder(os.Stdout).Encode(selected)
		}
		for _, c := range selected {
			fmt.Println(c.Name)
		}
		return 0, nil
	}
	if o.Profile != "" && len(selected) > 1 {
		return 2, errors.New("select a single workload per profile")
	}
	for _, job := range jobs {
		r, err := measure.Run(context.Background(), job.mod, job.cases, o)
		if err != nil {
			return 1, err
		}
		if report == nil {
			report = r
		} else {
			report.Benchmarks = append(report.Benchmarks, r.Benchmarks...)
		}
	}
	if f.compare != "" {
		if err = report.Compare(base, f.maxRegression); err != nil {
			return 1, err
		}
	}
	if o.Profile != "" {
		if err = f.profile.save(report.Benchmarks[0].Profile); err != nil {
			return 1, err
		}
	}
	if f.coverfile != "" {
		if err = atomicOutput(f.coverfile, func(w io.Writer) error { return json.NewEncoder(w).Encode(report) }); err != nil {
			return 1, err
		}
	}
	failed := false
	for _, r := range report.Benchmarks {
		if len(r.Failures) > 0 {
			failed = true
		}
		if asJSON {
			continue
		}
		for _, c := range r.Contracts {
			fmt.Println(c)
		}
		fmt.Printf("%s  %s", r.Name, report.Target)
		if !o.Tests {
			fmt.Printf("  %d ops  %.2f ns/op", r.Iterations, r.Median)
		}
		if r.Allocs != nil {
			fmt.Printf("  %.3g B/op  %.3g allocs/op", *r.Bytes, *r.Allocs)
		}
		if r.Delta != nil {
			fmt.Printf("  %+.2f%%", *r.Delta)
		}
		if l := r.Latency; l != nil {
			fmt.Printf("  p50=%s p95=%s p99=%s p99.9=%s max=%s misses=%d/%d", time.Duration(l.P50), time.Duration(l.P95), time.Duration(l.P99), time.Duration(l.P999), time.Duration(l.Max), l.Misses, l.Count)
		}
		if o.Cover {
			hits := 0
			for _, v := range r.Coverage {
				if v.Hits > 0 {
					hits++
				}
			}
			fmt.Printf("  covered=%d/%d sites", hits, len(r.Coverage))
		}
		if len(r.Failures) > 0 {
			fmt.Printf("  FAIL %s", strings.Join(r.Failures, ", "))
		} else {
			fmt.Print("  PASS")
		}
		fmt.Println()
	}
	if asJSON {
		if err = json.NewEncoder(os.Stdout).Encode(report); err != nil {
			return 1, err
		}
	}
	if failed {
		return 1, nil
	}
	return 0, nil
}
