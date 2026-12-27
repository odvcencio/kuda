package kdm

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestProjectionInputs(t *testing.T) {
	slice := ir.SliceOf(ir.TyI64, false)
	cycle := ListVal(NullVal())
	cycle.List[0] = cycle
	recursive := slice
	recursive.Elem = &recursive
	pair := ListVal(IntVal(1), IntVal(2))
	for _, tc := range []struct {
		name   string
		v      Value
		ty     ir.Type
		budget int
		ok     bool
	}{
		{"two", pair, slice, 3, true},
		{"empty", ListVal(), slice, 1, true},
		{"over-limit", pair, slice, 2, false},
		{"recursive", cycle, recursive, kdCallBudget, false},
		{"wrong-shape", pair, ir.ArrayOf(ir.TyI64, 3), 4, false},
		{"mutable", pair, ir.SliceOf(ir.TyI64, true), 4, false},
		{"nested", ListVal(pair), slice, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := projection{remaining: tc.budget}
			if got := p.argument(tc.v, tc.ty, 0) != nil; got != tc.ok {
				t.Fatalf("accepted = %v, want %v", got, tc.ok)
			}
		})
	}
}

func TestProjectedVariantsAndFaults(t *testing.T) {
	src := []byte(`pkg mix
func Lookup(n:i64)->?i64 {
    if n>0 { return some(n) }
    return none
}
func Read(n:i64)->!i64 {
    if n>0 { return n }
    fail 8
}
func Increment(n:i64)->i64 { return n+1 }`)
	mod, ds, err := frontend.Compile("mix.kd", src)
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics(src, ds))
	}
	alias := localModuleName("")
	km := &KDModule{Module: mod, Alias: alias, Funcs: map[string]*ir.Func{}}
	for _, fn := range mod.Funcs {
		km.Funcs[fn.Name] = fn
	}
	modules := map[string]*KDModule{alias: km}
	eval := func(name string, n int64) (Value, bool) {
		return evalKDCall(modules, &IdentExpr{Name: name}, []Value{IntVal(n)})
	}
	for _, n := range []int64{0, 5} {
		opt, ok := eval("Lookup", n)
		if !ok || opt.Fields["has_val"].Kind != ValBool || opt.Fields["has_val"].Bool != (n > 0) {
			t.Fatalf("optional %+v", opt)
		}
		res, ok := eval("Read", n)
		if !ok || res.Fields["err"].Kind != ValInt || (n == 0 && res.Fields["err"].Int != 8) || (n > 0 && res.Fields["err"].Int != 0) {
			t.Fatalf("result %+v", res)
		}
		for _, body := range []Value{opt, res} {
			v, exists := body.Fields["val"]
			if exists != (n > 0) || v.Int != n {
				t.Fatalf("inactive or missing payload %+v", body)
			}
		}
	}
	if v, ok := eval("Increment", 6); !ok || v.Int != 7 {
		t.Fatal("valid scalar rejected", v)
	}
	if _, ok := eval("Increment", math.MaxInt64); ok {
		t.Fatal("strict overflow accepted")
	}
}

func BenchmarkKudaReport(b *testing.B) {
	for _, width := range []int{1, 4, 12, 32} {
		b.Run(fmt.Sprint(width), func(b *testing.B) {
			fields := []string{}
			values := []string{}
			for i := 0; i < width; i++ {
				fields = append(fields, fmt.Sprintf("f%d:i64", i))
				values = append(values, fmt.Sprintf("f%d:total+%d", i, i))
			}
			src := []byte(fmt.Sprintf(`pkg mix
struct Strip { %s }
func Calculate(gain:i64)->Strip {
    var total:i64
    for i in 0..64 { total+=gain+(i as i64) }
    return Strip.{ %s }
}
`, strings.Join(fields, ","), strings.Join(values, ",")))
			mod, ds, err := frontend.Compile("mix.kd", src)
			if err != nil {
				b.Fatal(frontend.RenderDiagnostics(src, ds))
			}
			fn := mod.FuncByName("Calculate")
			km := &KDModule{Module: mod}
			args := []Value{IntVal(3)}
			for i, a := range fields {
				fields[i] = strings.Split(a, ":")[0]
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				v, ok := evalProjected(km, fn, args)
				if !ok || len(v.Fields) != width {
					b.Fatal("report", v)
				}
				for j, f := range fields {
					if v.Fields[f].Int != 2208+int64(j) {
						b.Fatal(f, v.Fields[f])
					}
				}
			}
		})
	}
}
