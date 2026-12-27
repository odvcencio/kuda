package ptx

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Elementwise and block maps take a slice address or scalar for each
// parameter and one trailing element count. A batch uses the same fields
// in an array of naturally aligned, eight-byte padded descriptors.
type mapArguments struct {
	args  []mapArg
	bytes int
}

type mapArg struct {
	kind, reg string
	offset    int
}

func (b *mapArguments) addArg(kind, reg string, align int) {
	b.bytes = (b.bytes + align - 1) &^ (align - 1)
	b.args = append(b.args, mapArg{kind, reg, b.bytes})
	b.bytes += align
}

func (b *mapArguments) stride() int { return (b.bytes + 7) &^ 7 }

func (b *mapArguments) prepare(k *kernel, mod *ir.Module, base string) error {
	_, elementwise := k.grouped.(*elementMap)
	for _, p := range k.fn.Params {
		if elementwise && p.Type.Kind == ir.TypeU32 {
			k.values[p.ID] = k.wordTemp()
			b.addArg("u32", k.values[p.ID], 4)
			continue
		}
		if p.Type.Kind == ir.TypeF32 {
			k.values[p.ID] = k.temp()
			b.addArg("f32", k.values[p.ID], 4)
			continue
		}
		if elementwise && p.Type.Kind == ir.TypeSlice && p.Type.Elem != nil && p.Type.Elem.Kind == ir.TypeU32 {
			k.slices[p.ID] = buffer{stride: 4, writable: p.Type.Mutable, word: true}
		} else {
			buf, err := layout(mod, p.Type)
			if err != nil {
				return fmt.Errorf("%s: %w", p.Name, err)
			}
			k.slices[p.ID] = buf
		}
		b.addArg("u64", fmt.Sprintf("%%%s%d", base, p.ID), 8)
	}
	b.addArg("u32", "%n", 4)
	return nil
}

func (a mapArg) name(i int) string {
	if strings.HasPrefix(a.reg, "%pitch") {
		return "kd_" + a.reg[1:]
	}
	switch a.reg {
	case "%matrix_ids", "%slots", "%banks":
		return "kd_" + a.reg[1:]
	case "%rows":
		return "kd_rows"
	case "%batch":
		return "kd_batch"
	case "%cols":
		return "kd_cols"
	case "%n", "%k":
		return "kd_" + a.reg[1:]
	}
	return fmt.Sprintf("kd_arg%d", i)
}

func (b *mapArguments) writeParameters(out *strings.Builder, groups int) {
	if groups > 0 {
		fmt.Fprintf(out, "    .param .align 8 .b8 kd_jobs[%d]\n", groups*b.stride())
		return
	}
	for i, a := range b.args {
		if i > 0 {
			out.WriteString(",\n")
		}
		fmt.Fprintf(out, "    .param .%s %s", a.kind, a.name(i))
	}
	out.WriteByte('\n')
}

// The caller sets %job from grid.y and rejects extra launch dimensions.
func (b *mapArguments) loadParameters(out *strings.Builder, groups int) {
	fmt.Fprintf(out, "    setp.ge.u32 %%p, %%job, %d;\n    @%%p bra kd_end;\n", max(1, groups))
	if groups > 0 {
		out.WriteString("    mov.u64 %jobs, kd_jobs;\n")
		fmt.Fprintf(out, "    mad.wide.u32 %%task, %%job, %d, %%jobs;\n", b.stride())
	}
	for i, a := range b.args {
		arg := a.name(i)
		if groups > 0 {
			arg = fmt.Sprintf("%%task+%d", a.offset)
		}
		fmt.Fprintf(out, "    ld.param.%s %s, [%s];\n", a.kind, a.reg, arg)
	}
}
