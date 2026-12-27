package measure

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

// Options describes one target. Repeated samples always use the same binary.
type Options struct {
	Target             string
	Duration           time.Duration
	Count, Iterations  int
	Deadline           time.Duration
	Profile            string
	Race, Cover, Tests bool
	CC                 string
	Timeout            time.Duration
}

type Case struct {
	Name, Function, File string
	Line                 int
	Budget               Budget
	Manual               bool
}

type Budget struct {
	P99    time.Duration
	Allocs *uint64
}

// Discover uses typed declarations, never regexes over user source. Tests
// and benchmarks are disjoint so selecting a benchmark cannot run a test.
func Discover(m *ir.Module, tests bool, filter *regexp.Regexp) ([]Case, error) {
	names := map[string]string{}
	for _, v := range m.Verifies {
		if v.IsTest {
			names[v.FuncName] = v.Name
		}
	}
	var cases []Case
	for _, f := range m.Funcs {
		name := f.Name
		if tests {
			if !f.IsTest {
				continue
			}
			if n, ok := names[f.Name]; ok {
				name = n
			}
		} else if f.IsTest || f.IsVerify || (!slices.Contains(f.Attrs, "bench") && !strings.HasPrefix(name, "bench_")) {
			continue
		}
		for _, attr := range f.Attrs {
			if n, found := strings.CutPrefix(attr, "bench.name="); found {
				name = n
			}
		}
		if filter != nil && !filter.MatchString(name) {
			continue
		}
		manual := slices.Contains(f.Attrs, "bench.context")
		if !manual && len(f.Params) != 0 {
			return nil, fmt.Errorf("%s: %s must take no arguments", f.Pos, name)
		}
		if f.Ret.Kind == ir.TypeResult {
			return nil, fmt.Errorf("%s: handle fallible results inside %s", f.Pos, name)
		}
		b, err := budget(f.Attrs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Pos, err)
		}
		cases = append(cases, Case{name, f.Name, filepath.Base(f.Pos.File), f.Pos.Line, b, manual})
	}
	return cases, nil
}

func budget(attrs []string) (b Budget, err error) {
	for _, a := range attrs {
		if a == "performance" {
			return b, fmt.Errorf("@performance needs p99 or allocs")
		}
		if !strings.HasPrefix(a, "performance(") {
			continue
		}
		for _, item := range strings.Split(strings.TrimSuffix(a[len("performance("):], ")"), ",") {
			key, val, _ := strings.Cut(item, "=")
			switch key {
			case "p99":
				d, err := time.ParseDuration(strings.Trim(val, "\""))
				if err != nil || d <= 0 || b.P99 != 0 {
					return b, fmt.Errorf("invalid or duplicate p99 budget %q", val)
				}
				b.P99 = d
			case "allocs":
				n, err := strconv.ParseUint(val, 10, 64)
				if err != nil || b.Allocs != nil {
					return b, fmt.Errorf("invalid or duplicate allocation budget %q", val)
				}
				b.Allocs = &n
			default:
				return b, fmt.Errorf("unknown @performance field %q", key)
			}
		}
	}
	return b, nil
}

type Report struct {
	Version    int      `json:"version"`
	Target     string   `json:"target"`
	Host       string   `json:"host"`
	Compiler   string   `json:"compiler"`
	Benchmarks []Result `json:"benchmarks"`
}
type Result struct {
	Contracts  []Contract `json:"contracts,omitempty"`
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	File       string     `json:"file"`
	Line       int        `json:"line"`
	Iterations int64      `json:"iterations"`
	Samples    []float64  `json:"samples_ns_op,omitempty"`
	Median     float64    `json:"ns_op"`
	Allocs     *float64   `json:"allocs_op,omitempty"`
	Bytes      *float64   `json:"bytes_op,omitempty"`
	PeakArena  uint64     `json:"arena_peak_bytes,omitempty"`
	PeakRSS    uint64     `json:"peak_rss_bytes,omitempty"`
	Latency    *Latency   `json:"latency,omitempty"`
	Delta      *float64   `json:"delta_percent,omitempty"`
	Failures   []string   `json:"failures,omitempty"`
	Profile    *Profile   `json:"profile,omitempty"`
	Coverage   []Line     `json:"coverage,omitempty"`
}
type Latency struct {
	Count      int   `json:"count"`
	P50        int64 `json:"p50_ns"`
	P95        int64 `json:"p95_ns"`
	P99        int64 `json:"p99_ns"`
	P999       int64 `json:"p999_ns"`
	Max        int64 `json:"max_ns"`
	DeadlineNS int64 `json:"deadline_ns"`
	Misses     int   `json:"misses"`
}

func (r *Result) finish(c Case, opt Options, lat []int64) error {
	if !opt.Tests {
		if len(r.Samples) != opt.Count || r.Iterations <= 0 {
			return fmt.Errorf("incomplete benchmark result for %s", c.Name)
		}
		r.Median = median(r.Samples)
		if r.Median <= 0 {
			return fmt.Errorf("%s is below clock resolution, increase --bench-time", c.Name)
		}
	}
	if len(lat) > 0 {
		slices.Sort(lat)
		q := func(p int) int64 { return lat[(len(lat)*p-1)/1000] }
		l := &Latency{Count: len(lat), P50: q(500), P95: q(950), P99: q(990), P999: q(999), Max: q(1000), DeadlineNS: int64(opt.Deadline)}
		r.Latency = l
		if opt.Deadline > 0 {
			for _, v := range lat {
				if v > l.DeadlineNS {
					l.Misses++
				}
			}
			if l.Misses > 0 {
				r.Failures = append(r.Failures, fmt.Sprintf("%d deadline misses above %s", l.Misses, opt.Deadline))
			}
		}
		if c.Budget.P99 > 0 && time.Duration(l.P99) > c.Budget.P99 {
			r.Failures = append(r.Failures, fmt.Sprintf("p99 %s exceeds %s", time.Duration(l.P99), c.Budget.P99))
		}
	} else if c.Budget.P99 > 0 || opt.Deadline > 0 {
		return fmt.Errorf("latency measurements unavailable for %s", c.Name)
	}
	if b := c.Budget.Allocs; b != nil {
		if r.Allocs == nil {
			return fmt.Errorf("allocation measurement unavailable for %s", c.Name)
		}
		if *r.Allocs > float64(*b) {
			r.Failures = append(r.Failures, fmt.Sprintf("%.6g allocations/op exceeds %d", *r.Allocs, *b))
		}
	}
	return nil
}

func median(x []float64) float64 {
	v := slices.Clone(x)
	slices.Sort(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}

// Compare is intentionally conservative. Thresholds require a median shift
// and non-overlapping sample ranges. A resource contract never uses this gate.
func (r *Report) Compare(base Report, threshold float64) error {
	if base.Version != r.Version || base.Target != r.Target || base.Host != r.Host || base.Compiler != r.Compiler {
		return fmt.Errorf("incompatible baseline schema, target, machine or compiler")
	}
	if threshold < 0 || math.IsNaN(threshold) || math.IsInf(threshold, 0) {
		return fmt.Errorf("invalid regression threshold")
	}
	old := map[string][]float64{}
	for _, v := range base.Benchmarks {
		if v.ID == "" || len(v.Samples) == 0 || median(v.Samples) <= 0 || slices.Min(v.Samples) < 0 || len(v.Failures) > 0 || old[v.ID] != nil {
			return fmt.Errorf("invalid baseline for %q", v.Name)
		}
		old[v.ID] = v.Samples
	}
	for i := range r.Benchmarks {
		v := &r.Benchmarks[i]
		prev := old[v.ID]
		if prev == nil {
			return fmt.Errorf("baseline missing %q", v.Name)
		}
		if len(prev) < 3 || len(v.Samples) < 3 {
			return fmt.Errorf("comparison requires at least three samples per benchmark")
		}
		delta := (v.Median/median(prev) - 1) * 100
		v.Delta = &delta
		if delta > threshold && slices.Min(v.Samples) > slices.Max(prev) {
			v.Failures = append(v.Failures, fmt.Sprintf("regression %.2f%% exceeds %.2f%%", delta, threshold))
		}
	}
	return nil
}

func Run(ctx context.Context, m *ir.Module, cases []Case, opt Options) (*Report, error) {
	if len(cases) == 0 {
		return nil, fmt.Errorf("no matching workloads")
	}
	if opt.Count < 1 || opt.Count > 100 || opt.Timeout <= 0 || opt.Iterations < 0 || opt.Iterations > 1000000 || opt.Duration <= 0 || opt.Duration > time.Hour || opt.Deadline < 0 {
		return nil, fmt.Errorf("invalid measurement bounds")
	}
	if opt.Profile == "realtime" && opt.Tests {
		return nil, fmt.Errorf("realtime profile requires --bench")
	}
	if opt.Profile != "" && !slices.Contains(modes, opt.Profile) {
		return nil, fmt.Errorf("unknown profile %q", opt.Profile)
	}
	if opt.Profile != "" && len(cases) != 1 {
		return nil, fmt.Errorf("choose exactly one workload per profile")
	}
	if opt.Target != "bin" && (opt.Profile != "" || opt.Race || opt.Cover) {
		return nil, fmt.Errorf("native instrumentation requires --target=bin")
	}
	if opt.Race && (!opt.Tests || opt.Profile != "" || opt.Cover) {
		return nil, fmt.Errorf("run --race on tests separately from other instrumentation")
	}
	if opt.Tests && opt.Deadline > 0 {
		return nil, fmt.Errorf("--deadline requires --bench")
	}
	rep := &Report{Version: 1, Target: opt.Target, Host: runtime.GOOS + "/" + runtime.GOARCH + "/" + hostID()}
	for _, c := range cases {
		if c.Manual && opt.Target != "bin" {
			return nil, fmt.Errorf("explicit Bench timers require bin, use an automatic benchmark for %s", opt.Target)
		}
		target, ok := ir.ParseTarget(opt.Target)
		if !ok {
			return nil, fmt.Errorf("unknown measurement target %q", opt.Target)
		}
		mod := m.DCE(target, c.Function)
		if len(mod.Funcs) == 0 {
			return nil, fmt.Errorf("%s unavailable on %s", c.Function, opt.Target)
		}
		ct, err := verify.VerifyConstantTime(mod)
		if err != nil {
			return nil, err
		}
		if !ct.Passed {
			return nil, fmt.Errorf("constant-time violation: %v", ct.Violations)
		}
		check, err := verify.VerifyRealtime(mod)
		if err != nil {
			return nil, err
		}
		if !check.Passed {
			return nil, fmt.Errorf("%s", check.Format())
		}
		kind := ir.TestKind("bench")
		if opt.Tests {
			kind = ir.KindTest
		}
		result := Result{ID: ir.DeterministicCaseID(m.Package, kind, c.File, c.Name), Name: c.Name, File: c.File, Line: c.Line}
		sub, cancel := context.WithTimeout(ctx, opt.Timeout)
		var lat []int64
		switch opt.Target {
		case "bin":
			rep.Compiler, lat, err = runNative(sub, mod, c, opt, &result)
		case "wasm32", "gopkg":
			budgets, e := callbackBudgets(mod, c.Function)
			if e != nil || len(budgets) > 0 {
				cancel()
				return nil, fmt.Errorf("nested callback budgets require bin")
			}
			rep.Compiler, lat, err = runPortable(sub, mod, c, opt, &result)
		default:
			err = fmt.Errorf("unsupported measurement target %q", opt.Target)
		}
		if sub.Err() != nil {
			err = sub.Err()
		}
		cancel()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.Name, err)
		}
		if err = result.finish(c, opt, lat); err != nil {
			return nil, err
		}
		rep.Benchmarks = append(rep.Benchmarks, result)
	}
	return rep, nil
}
