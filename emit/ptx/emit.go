package ptx

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/emit/internal/parfor"
	"github.com/odvcencio/kuda/ir"
)

var entryName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Emit lowers exported elementwise loops, row and block reductions, and
// bounded top-k selections. Top-k appends u32 candidate and rank counts.
// Pass arguments in declaration order and append the common u32 length
// for elementwise and block kernels or u32 rows and columns for row reductions. The
// caller must keep writable slices disjoint from the other arguments.
func Emit(mod *ir.Module, target string) (string, error) {
	return EmitWithGroups(mod, target, 0)
}

// EmitWithGroups also emits a <name>_grouped entry for each kernel
// when groups is positive. Its one by-value argument contains groups
// records with naturally aligned arguments and an eight-byte stride alignment.
func EmitWithGroups(mod *ir.Module, target string, groups int) (string, error) {
	return EmitWithOptions(mod, target, Options{Groups: groups})
}

// Options selects additional PTX launch layouts. The zero value emits
// only the ordinary entry point for each exported kernel.
type Options struct {
	Groups      int  // number of descriptors for _grouped entries, or zero
	Rows        bool // also emit _rows entries for block reductions with a map
	BlockRows   bool // also emit 256-thread _block entries for @fastmath row sums
	IndexedRows bool // also select row-major matrices by device ID in _indexed entries
	BatchRows   int  // number of vectors per warp for _batch entries, or zero
	SplitRows   bool // also split row argmax and fast column-major sums
}

// EmitWithOptions preserves the ordinary entry points and checks all
// generated names and parameter sizes before returning any code.
func EmitWithOptions(mod *ir.Module, target string, opt Options) (string, error) {
	// A helper or record can be looked up before its own turn in the
	// module, so check the entire declaration list before emitting.
	if mod == nil || slices.Contains(mod.Funcs, nil) || slices.Contains(mod.Structs, nil) {
		return "", fmt.Errorf("ptx: missing module or declaration")
	}
	groups := opt.Groups
	if groups < 0 || groups > 32 {
		return "", fmt.Errorf("ptx: --ptx-groups must be between 0 and 32")
	}
	if opt.BatchRows != 0 && (opt.BatchRows < 2 || opt.BatchRows > 8) {
		return "", fmt.Errorf("ptx: --ptx-batch-rows must be zero or between 2 and 8")
	}
	header, err := Header(target)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.WriteString(header)
	seen := make(map[string]bool)
	for _, fn := range mod.Funcs {
		name := fn.ExportName
		if name == "" || fn.Targets != 0 && !fn.Targets.Has(ir.TargetPTX) {
			continue
		}
		if !entryName.MatchString(name) || seen[name] {
			return "", fmt.Errorf("ptx: invalid or duplicate entry name %q", name)
		}
		seen[name] = true
		k := &kernel{mod: mod, fn: fn, rowVariants: opt.Rows, slices: map[int]buffer{}, values: map[int]string{}}
		if err := k.emit(mod, &out); err != nil {
			return "", fmt.Errorf("ptx: %s: %w", name, err)
		}

		extra := func(suffix string, plan groupedKernel, count int) error {
			entry := name + suffix
			if seen[entry] {
				return fmt.Errorf("ptx: duplicate entry name %q", entry)
			}
			seen[entry] = true
			if plan.stride() > 4096/max(1, count) {
				return fmt.Errorf("ptx: %s parameters exceed 4096 bytes", entry)
			}
			fmt.Fprintf(&out, "\n.visible .entry %s(\n", entry)
			plan.writeKernel(k, &out, count)
			return nil
		}
		if groups > 0 {
			if err := extra("_grouped", k.grouped, groups); err != nil {
				return "", err
			}
		}
		if _, ok := k.grouped.(*argmaxPlan); opt.SplitRows && ok {
			if err := extra("_parts", newArgmaxPlan(argmaxParts), 0); err != nil {
				return "", err
			}
			if err := extra("_finish", newArgmaxPlan(argmaxFinish), 0); err != nil {
				return "", err
			}
		}
		if row, ok := k.grouped.(*reduction); opt.SplitRows && ok && row.columns != nil {
			if err := extra("_tile4", &columnParts{reduction: row, loop: k, short: true}, 0); err != nil {
				return "", err
			}
			if err := extra("_parts", &columnParts{reduction: row, loop: k}, 0); err != nil {
				return "", err
			}
			if row.canPackColumns() {
				packed, err := row.packColumns(k)
				if err != nil {
					return "", fmt.Errorf("ptx: %s packed columns: %w", name, err)
				}
				if err := extra("_parts8", packed, 0); err != nil {
					return "", err
				}
			}
			if err := extra("_finish", newColumnFinish(), 0); err != nil {
				return "", err
			}
		}
		if row, ok := k.grouped.(*reduction); opt.IndexedRows && ok {
			if indexed := row.indexedRows(k); indexed != nil {
				if err := extra("_indexed", indexed, 0); err != nil {
					return "", err
				}
			}
		}
		if row, ok := k.grouped.(*reduction); opt.BatchRows != 0 && ok && row.batchBody != nil {
			batch, err := row.batchRows(k, opt.BatchRows)
			if err != nil {
				return "", fmt.Errorf("ptx: %s batched rows: %w", name, err)
			}
			if err := extra("_batch", batch, 0); err != nil {
				return "", err
			}
		}
		if row, ok := k.grouped.(*reduction); opt.BlockRows && ok && row.schedule == warpRow && row.second == 0 {
			block := *row
			block.schedule = blockRow
			if err := extra("_block", &block, 0); err != nil {
				return "", err
			}
			if groups > 0 {
				if err := extra("_block_grouped", &block, groups); err != nil {
					return "", err
				}
			}
		}
		if block, ok := k.grouped.(*blockMap); opt.Rows && ok {
			rows := block.withRows()
			if err := extra("_rows", rows, 0); err != nil {
				return "", err
			}
			if groups > 0 {
				if err := extra("_rows_grouped", rows, groups); err != nil {
					return "", err
				}
			}
		}
	}
	if len(seen) == 0 {
		return "", fmt.Errorf("ptx: no @export kernels")
	}
	return out.String(), nil
}

type buffer struct {
	broadcast, indexed bool
	stride             uint32
	record             *ir.StructDef
	writable           bool
	word               bool
}

func layout(mod *ir.Module, t ir.Type) (buffer, error) {
	if t.Kind != ir.TypeSlice || t.Elem == nil {
		return buffer{}, fmt.Errorf("expected f32 or slice, got %s", t)
	}
	if t.Elem.Kind == ir.TypeF32 {
		return buffer{stride: 4, writable: t.Mutable}, nil
	}
	s := mod.StructByName(t.Elem.Name)
	if t.Elem.Kind != ir.TypeStruct || s == nil || s.Repr != ir.ReprC || len(s.Fields) == 0 || s.Align != 4 || s.Size != 4*uint32(len(s.Fields)) {
		return buffer{}, fmt.Errorf("expected a slice of f32 or flat @repr(c) f32 records, got %s", t)
	}
	for i, f := range s.Fields {
		if f.Type.Kind != ir.TypeF32 || f.Offset != uint32(i)*4 || f.Size != 4 || f.BitWidth != 0 {
			return buffer{}, fmt.Errorf("unsupported field %s.%s", s.Name, f.Name)
		}
	}
	return buffer{stride: s.Size, record: s, writable: t.Mutable}, nil
}

type groupedKernel interface {
	stride() int
	writeKernel(k *kernel, out *strings.Builder, groups int)
}

type kernel struct {
	mod            *ir.Module
	rowVariants    bool
	grouped        groupedKernel
	fn             *ir.Func
	index          int
	slices         map[int]buffer
	values         map[int]string
	body           strings.Builder
	floats, labels int
	wordRegs       int
	row            *reduction
}

func (k *kernel) emit(mod *ir.Module, out *strings.Builder) error {
	fn := k.fn
	if fn.Ret.Kind != ir.TypeVoid || !fn.IsPure() || fn.Task != nil || len(fn.AssertFacts) > 0 {
		return fmt.Errorf("expected a pure void function without tasks or facts")
	}
	// Parameter IDs select descriptor fields in declaration order. The
	// emitter can receive MIR directly, without a frontend validation pass.
	for i, p := range fn.Params {
		if p.ID != i {
			return fmt.Errorf("parameter %s has ID %d, expected %d", p.Name, p.ID, i)
		}
	}
	var reduce, deterministic bool
	for _, a := range fn.Attrs {
		switch a {
		case "export", "target":
		case "fastmath":
			reduce = true
		case "deterministic":
			deterministic = true
		default:
			return fmt.Errorf("unsupported attribute @%s", a)
		}
	}
	body := fn.Body
	if len(body) > 1 {
		if ret, ok := body[len(body)-1].(*ir.Return); ok && ret != nil && ret.Val == nil {
			body = body[:len(body)-1]
		}
	}
	if reduce && !deterministic {
		if m := matchTopK(fn, body); m != nil {
			return m.emit(k, out)
		}
	}
	if len(body) != 1 && !(reduce && len(body) >= 3) {
		return fmt.Errorf("expected one par for loop")
	}
	loop, ok := body[len(body)-1].(*ir.ForRange)
	if !ok || loop == nil || !loop.Parallel || loop.Inclusive {
		return fmt.Errorf("expected an independent half-open par for loop")
	}
	start, ok1 := loop.Start.(*ir.ConstInt)
	end, ok2 := loop.End.(*ir.SliceLen)
	if !ok1 || start == nil || start.Val != 0 || !ok2 || end == nil || start.Ty.Kind != ir.TypeUsize || fn.LocalByID(loop.ItemID).Type.Kind != ir.TypeUsize {
		return fmt.Errorf("expected usize range 0..slice.len")
	}
	param, ok := end.Slice.(*ir.LocalGet)
	if !ok || param == nil || param.LocalID < 0 || param.LocalID >= len(fn.Params) || param.Ty.Kind != ir.TypeSlice || !param.Ty.Equal(fn.Params[param.LocalID].Type) {
		return fmt.Errorf("loop bound must be a slice parameter length")
	}
	if parfor.Analyze(fn, loop).Serial {
		return fmt.Errorf("expected an independent half-open par for loop")
	}
	k.index = loop.ItemID
	fmt.Fprintf(out, "\n.visible .entry %s(\n", fn.ExportName)
	if reduce {
		if deterministic {
			return fmt.Errorf("reductions cannot be @deterministic")
		}
		if len(body) > 1 {
			return k.emitBlock(mod, out, body[:len(body)-1], loop, end)
		}
		return k.emitReduction(mod, out, loop, end, warpRow)
	}
	if matchArgmax(fn, loop, end) {
		plan := newArgmaxPlan(argmaxWhole)
		k.grouped = plan
		plan.writeKernel(k, out, 0)
		return nil
	}
	if len(loop.Body) >= 3 {
		if _, ok := loop.Body[1].(*ir.ForRange); ok {
			return k.emitReduction(mod, out, loop, end, orderedRow)
		}
	}
	plan := &elementMap{}
	k.grouped = plan
	if err := plan.prepare(k, mod, "base"); err != nil {
		return err
	}
	for _, p := range fn.Params {
		if b, ok := k.slices[p.ID]; ok {
			k.line("mad.wide.u32 %%base%d, %%i, %d, %%base%d;", p.ID, b.stride, p.ID)
		}
	}
	if k.slices[param.LocalID].stride == 0 {
		return fmt.Errorf("loop bound must be a slice parameter length")
	}
	if err := k.stmts(loop.Body); err != nil {
		return err
	}
	plan.writeKernel(k, out, 0)
	return nil
}

type elementMap struct{ mapArguments }

func (b *elementMap) writeKernel(k *kernel, out *strings.Builder, groups int) {
	b.writeParameters(out, groups)
	out.WriteString(")\n{\n")
	fmt.Fprintf(out, "    .reg .b64 %%base<%d>;\n", len(k.fn.Params))
	if k.floats > 0 {
		fmt.Fprintf(out, "    .reg .f32 %%f<%d>;\n", k.floats)
	}
	if k.wordRegs > 0 {
		fmt.Fprintf(out, "    .reg .b32 %%word<%d>;\n", k.wordRegs)
	}
	// Keep the index wide until the bounds check. Ignore extra rows and
	// planes of a multidimensional launch to preserve single ownership.
	out.WriteString(`    .reg .pred %p;
    .reg .b32 %i, %n, %block, %threads, %lane, %extra, %job;
    .reg .b64 %index, %wide, %limit;
`)
	if groups > 0 {
		out.WriteString("    .reg .b64 %jobs, %task;\n")
	}
	out.WriteString(`    mov.u32 %extra, %ctaid.z;
    mov.u32 %lane, %tid.y;
    or.b32 %extra, %extra, %lane;
    mov.u32 %lane, %tid.z;
    or.b32 %extra, %extra, %lane;
    setp.ne.u32 %p, %extra, 0;
    @%p bra kd_end;
    mov.u32 %job, %ctaid.y;
`)
	b.loadParameters(out, groups)
	out.WriteString(`    mov.u32 %block, %ctaid.x;
    mov.u32 %threads, %ntid.x;
    mov.u32 %lane, %tid.x;
    mul.wide.u32 %index, %block, %threads;
    cvt.u64.u32 %wide, %lane;
    add.u64 %index, %index, %wide;
    cvt.u64.u32 %limit, %n;
    setp.ge.u64 %p, %index, %limit;
    @%p bra kd_end;
    cvt.u32.u64 %i, %index;
`)
	out.WriteString(k.body.String())
	out.WriteString("kd_end:\n    ret;\n}\n")
}
