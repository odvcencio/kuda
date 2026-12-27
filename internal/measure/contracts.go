package measure

import (
	"fmt"
	"slices"
	"time"

	"github.com/odvcencio/kuda/ir"
)

type observedCalls struct {
	ns        []int64
	maxAllocs uint64
}

type Contract struct {
	Function  string `json:"function"`
	Calls     int    `json:"calls"`
	P99       int64  `json:"p99_ns"`
	Max       int64  `json:"max_ns"`
	MaxAllocs uint64 `json:"max_allocs"`
}

func (r Contract) String() string {
	return fmt.Sprintf("%s: calls=%d p99=%s max=%s peak allocs/call=%d", r.Function, r.Calls, time.Duration(r.P99), time.Duration(r.Max), r.MaxAllocs)
}

// Check annotated callback bodies in a separate run. A parent benchmark's
// throughput cannot establish a child function's latency or allocation budget.
func callbackBudgets(m *ir.Module, except string) (map[string]Budget, error) {
	budgets := map[string]Budget{}
	for _, fn := range m.Funcs {
		if fn.Name == except {
			continue
		}
		b, err := budget(fn.Attrs)
		if err != nil {
			return nil, err
		}
		if b.P99 != 0 || b.Allocs != nil {
			budgets[fn.Name] = b
		}
	}
	return budgets, nil
}
func (p *Profile) evaluate(budgets map[string]Budget) {
	if p.Dropped != 0 {
		p.Failures = append(p.Failures, "incomplete callback trace, shorten the measurement")
	}
	names := []string{}
	for name := range budgets {
		names = append(names, name)
	}
	for name := range p.calls {
		if _, ok := budgets[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names {
		data := p.calls[name]
		if data == nil {
			p.Failures = append(p.Failures, name+": performance budget was not exercised")
			continue
		}
		slices.Sort(data.ns)
		n := len(data.ns)
		sample := Contract{name, n, data.ns[(n*99-1)/100], data.ns[n-1], data.maxAllocs}
		p.Contracts = append(p.Contracts, sample)
		b := budgets[name]
		if b.P99 > 0 && time.Duration(sample.P99) > b.P99 {
			p.Failures = append(p.Failures, fmt.Sprintf("%s p99 %s exceeds %s", name, time.Duration(sample.P99), b.P99))
		}
		if b.Allocs != nil && sample.MaxAllocs > *b.Allocs {
			p.Failures = append(p.Failures, fmt.Sprintf("%s peak allocations %d exceeds %d", name, sample.MaxAllocs, *b.Allocs))
		}
	}
}
