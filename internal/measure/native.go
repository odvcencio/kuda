package measure

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
)

//go:embed support/observer.h
var observer string

//go:embed support/bench.h
var harness string

func hostID() string {
	// Avoid publishing the workstation name in CI artifacts.
	name, _ := os.Hostname()
	return fmt.Sprintf("%x", sha256.Sum256([]byte(name)))[:12]
}

// FTLC reports only functions reached from a linked entrypoint. Never
// execute the receipt binary, or include instrumentation in its facts.
func verifyFacts(ctx context.Context, m *ir.Module, cfg c23.Options, entry string) error {
	if !slices.ContainsFunc(m.Funcs, func(f *ir.Func) bool { return len(f.AssertFacts) != 0 }) {
		return nil
	}
	tmp, err := os.MkdirTemp("", "kuda-profile-facts-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	cfg.Observe = false
	cfg.FactEntry = entry
	result, err := c23.Build(ctx, m, c23.BuildOptions{
		OutputPath:        filepath.Join(tmp, "check"),
		VerifyAssertFacts: true,
		EmitOptions:       &cfg,
	})
	if err != nil {
		return err
	}
	if result.Receipt == nil {
		return fmt.Errorf("missing FTLC receipt for @assert_fact")
	}
	for _, fn := range m.Funcs {
		if len(fn.AssertFacts) == 0 {
			continue
		}
		symbol, ok := result.FuncNames[fn.Name]
		// An application build may prune functions outside main's graph.
		if !ok && entry == "" {
			continue
		}
		if !slices.ContainsFunc(result.Facts, func(f ir.FtlcFact) bool { return f.Name == symbol || f.Name == fn.Name }) {
			return fmt.Errorf("missing FTLC facts for %s", fn.Name)
		}
	}
	return nil
}

func runNative(ctx context.Context, m *ir.Module, c Case, opt Options, r *Result) (string, []int64, error) {
	cfg := c23.DefaultOptions()
	cfg.EnableDCE = false
	cfg.EmitMainWrapper = false
	if err := verifyFacts(ctx, m, cfg, c.Function); err != nil {
		return "", nil, err
	}
	cfg.Observe = true
	src, err := c23.Emit(m, cfg)
	if err != nil {
		return "", nil, err
	}
	sym := src.FuncNames[c.Function]
	for i, site := range src.Sites {
		if site.Function == c.Function {
			src.Sites[i].Function = c.Name
		}
	}
	if sym == "" {
		return "", nil, fmt.Errorf("no C23 entry for %s", c.Function)
	}
	runner := fmt.Sprintf(`
#define KD_COUNT %d
#define KD_ITERS %d
#define KD_TEST %t
#define KD_DURATION %dULL
#define KD_LATENCY %t
static __typeof__(&%s) volatile kd_bench_entry=&%s;
#define KD_MANUAL %d
`, opt.Count, opt.Iterations, opt.Tests, opt.Duration, opt.Deadline > 0 || c.Budget.P99 > 0 || opt.Profile == "realtime", sym, sym, flagInt(c.Manual)) + harness
	mode := ""
	if opt.Tests {
		mode = opt.Profile
	}
	cc, lat, err := execute(ctx, src, "#define KD_PROFILE_ITERS 1\n"+runner, opt, mode, r, nil, nil)
	if err != nil || opt.Tests {
		return cc, lat, err
	}
	budgets, err := callbackBudgets(m, c.Function)
	if err != nil {
		return "", nil, err
	}
	if len(budgets) > 0 {
		n := min(r.Iterations/int64(opt.Count), 4096)
		var trial Result
		_, _, e := execute(ctx, src, fmt.Sprintf("#define KD_PROFILE_ITERS %dULL\n", n)+runner, opt, "realtime", &trial, nil, nil)
		if e != nil {
			return "", nil, e
		}
		trial.Profile.evaluate(budgets)
		r.Contracts = trial.Profile.Contracts
		r.Failures = append(r.Failures, trial.Profile.Failures...)
		if opt.Profile == "realtime" {
			r.Profile = trial.Profile
			return cc, lat, nil
		}
	}
	if opt.Profile == "" {
		return cc, lat, err
	}
	if opt.Profile == "realtime" {
		p := newProfile("realtime")
		for _, ns := range lat {
			p.add([]Frame{{c.Name, c.File, c.Line}}, ns, 0)
		}
		r.Profile = p
		return cc, lat, nil
	}
	_, _, err = execute(ctx, src, fmt.Sprintf("#define KD_PROFILE_ITERS %dULL\n", r.Iterations/int64(opt.Count))+runner, opt, opt.Profile, &Result{}, nil, &r.Profile)
	return cc, lat, err
}

// RunProgram profiles the emitted application rather than the Go compiler.
// Run it once, with the caller's arguments, environment and standard streams.
func RunProgram(ctx context.Context, m *ir.Module, cfg c23.Options, kind string, args []string) (*Profile, error) {
	if err := verifyFacts(ctx, m, cfg, ""); err != nil {
		return nil, err
	}
	cfg.Observe = true
	src, err := c23.Emit(m, cfg)
	if err != nil {
		return nil, err
	}
	if src.FuncNames["main"] == "" {
		return nil, fmt.Errorf("no main entry")
	}
	var result Result
	_, _, err = execute(ctx, src, "", Options{}, kind, &result, args, nil)
	if err == nil && kind == "realtime" {
		budgets, e := callbackBudgets(m, "")
		if e != nil {
			return nil, e
		}
		result.Profile.evaluate(budgets)
		if len(budgets) == 0 && result.Profile.Samples == 0 {
			return nil, fmt.Errorf("no @performance or @realtime callbacks observed")
		}
	}
	return result.Profile, err
}

func execute(ctx context.Context, src *c23.Result, runner string, opt Options, mode string, r *Result, args []string, out **Profile) (string, []int64, error) {
	id := slices.Index(modes, mode)
	if id < 0 {
		return "", nil, fmt.Errorf("unsupported profile %q", mode)
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return "", nil, fmt.Errorf("native measurements require Linux or macOS")
	}
	if mode == "heap" && runtime.GOOS != "linux" {
		return "", nil, fmt.Errorf("direct heap tracking requires Linux linker wrapping")
	}
	cc := opt.CC
	if cc == "" {
		cc = "cc"
		// Prefer Clang's ThreadSanitizer when installed. GCC's runtime can
		// fail to reserve shadow memory on Linux hosts with high ASLR.
		if opt.Race && runtime.GOOS == "linux" {
			if clang, e := exec.LookPath("clang"); e == nil {
				cc = clang
			}
		}
	}
	tmp, err := os.MkdirTemp("", "kuda-measure-*")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(tmp)
	binary := filepath.Join(tmp, "workload")
	flags := []string{"-std=gnu2x", "-O3", "-ffp-contract=off", "-g", "-pthread", "-o", binary}
	if opt.Race {
		flags = append(flags, "-fsanitize=thread", "-fno-omit-frame-pointer")
	}
	if runtime.GOOS == "linux" && !opt.Race {
		flags = append(flags, "-DKD_WRAP_HEAP", "-Wl,--wrap=malloc,--wrap=calloc,--wrap=realloc,--wrap=free")
	}
	flags = append(flags, "-x", "c", "-", "-lm")
	prefix := fmt.Sprintf("#define _GNU_SOURCE 1\n#define KD_MODE %d\n#define KD_COVER %d\n#define KD_SITES %d\n", id, flagInt(opt.Cover), len(src.Sites))
	prefix += fmt.Sprintf("#define KD_CONTRACTS %d\n", flagInt(mode == "realtime"))
	if runner == "" {
		runner = "\n__attribute__((constructor)) static void kd_start_observer(void) { kd_begin(); }\n"
	}
	cmd := exec.CommandContext(ctx, cc, flags...)
	cmd.Stdin = io.MultiReader(strings.NewReader(prefix), strings.NewReader(observer), strings.NewReader(src.Source), strings.NewReader(runner))
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		return "", nil, fmt.Errorf("build with %s: %w\n%s", cc, err, stderr.String())
	}
	f, err := os.CreateTemp(tmp, "observations")
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	cmd = exec.CommandContext(ctx, binary, args...)
	cmd.ExtraFiles = []*os.File{f}
	stderr.Reset()
	cmd.Stderr = &stderr
	if opt.Count == 0 {
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}
	if err = cmd.Run(); err != nil {
		return "", nil, fmt.Errorf("workload: %w %s", err, stderr.String())
	}
	if _, err = f.Seek(0, 0); err != nil {
		return "", nil, err
	}
	lat, err := parseMeasurements(io.LimitReader(f, 64<<20), src.Sites, mode, r)
	if out != nil {
		*out = r.Profile
	}
	version, _ := exec.CommandContext(ctx, cc, "--version").Output()
	label, _, _ := strings.Cut(string(version), "\n")
	return label + " -O3", lat, err
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len() < 16384 {
		b.Buffer.Write(p[:min(n, 16384-b.Len())])
	}
	return n, nil
}

func flagInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

type Line struct {
	Frame
	Hits uint64 `json:"hits"`
}

func parseMeasurements(src io.Reader, sites []c23.Site, mode string, r *Result) ([]int64, error) {
	scan := bufio.NewScanner(src)
	var lat []int64
	var allocs, allocBytes uint64
	var p *Profile
	if mode != "" {
		p = newProfile(mode)
		r.Profile = p
	}
	live := map[uint64]allocation{}
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) == 0 {
			return nil, fmt.Errorf("missing measurement tag")
		}
		tag := fields[0]
		var values []uint64
		for _, s := range fields[1:] {
			v, e := strconv.ParseUint(s, 10, 64)
			if e != nil {
				return nil, e
			}
			values = append(values, v)
		}
		switch {
		case tag == "sample" && len(values) == 5 && values[0] > 0:
			r.Iterations += int64(values[0])
			r.Samples = append(r.Samples, float64(values[1])/float64(values[0]))
			allocs += values[2]
			allocBytes += values[3]
			r.PeakArena = max(r.PeakArena, values[4])
		case tag == "period" && len(values) == 1 && mode == "cpu":
			p.Period = int64(values[0])
		case tag == "rss" && len(values) == 1:
			r.PeakRSS = values[0]
		case tag == "lat" && len(values) == 1:
			lat = append(lat, int64(values[0]))
		case tag == "dropped" && len(values) == 1 && p != nil:
			p.Dropped = values[0]
			if mode == "heap" {
				return nil, fmt.Errorf("heap trace overflow, shorten the workload")
			}
		case tag == "hit" && len(values) == 2:
			site, err := sourceFrame(sites, values[0])
			if err != nil {
				return nil, err
			}
			r.Coverage = append(r.Coverage, Line{site, values[1]})
		case tag == "event" && len(values) >= 2 && p != nil:
			stack := []Frame{}
			for _, id := range values[2:] {
				frame, err := sourceFrame(sites, id)
				if err != nil {
					return nil, err
				}
				stack = append(stack, frame)
			}
			if len(stack) == 0 {
				stack = append(stack, Frame{Function: "[runtime]"})
			}
			if mode == "heap" {
				if values[0] == 0 {
					delete(live, values[1])
				} else {
					live[values[1]] = allocation{stack, int64(values[0])}
				}
			} else {
				value := int64(values[0])
				if mode == "cpu" {
					value *= p.Period
				}
				if mode == "realtime" {
					name := stack[0].Function
					rec := p.calls[name]
					if rec == nil {
						rec = &observedCalls{}
						p.calls[name] = rec
					}
					rec.ns = append(rec.ns, value)
					rec.maxAllocs = max(rec.maxAllocs, values[1])
				}
				if mode == "arena" {
					p.PeakBytes = max(p.PeakBytes, int64(values[1]))
				}
				var elapsed int64
				if mode == "gpu" || mode == "cap" {
					elapsed = int64(values[1])
				}
				p.add(stack, value, elapsed)
			}
		case tag == "done":
			if r.Iterations > 0 {
				n, b := float64(allocs)/float64(r.Iterations), float64(allocBytes)/float64(r.Iterations)
				r.Allocs = &n
				r.Bytes = &b
			}
			for _, a := range live {
				p.add(a.stack, a.bytes, 0)
			}
			return lat, nil
		default:
			return nil, fmt.Errorf("bad measurement record %q", tag)
		}
	}
	if scan.Err() != nil {
		return nil, scan.Err()
	}
	return nil, fmt.Errorf("missing measurement trailer (workload exited early)")
}

type allocation struct {
	stack []Frame
	bytes int64
}

func sourceFrame(sites []c23.Site, id uint64) (Frame, error) {
	if id == 0 || id > uint64(len(sites)) {
		return Frame{}, fmt.Errorf("invalid source site %d", id)
	}
	s := sites[id-1]
	file := s.Pos.File
	if filepath.IsAbs(file) {
		file = filepath.Base(file)
	}
	return Frame{s.Function, filepath.ToSlash(file), s.Pos.Line}, nil
}
