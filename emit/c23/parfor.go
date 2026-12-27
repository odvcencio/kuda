package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/emit/internal/parfor"
	"github.com/odvcencio/kuda/ir"
)

func (e *emitter) emitParFor(b *strings.Builder, loop *ir.ForRange, plan parfor.Plan, start, end string, depth int) error {
	e.tmpSeq++
	name := fmt.Sprintf("_kd_range_%d", e.tmpSeq)
	item := e.curFunc.LocalByID(loop.ItemID)
	ty := e.cType(item.Type)
	limit := parfor.Workers(e.curFunc)
	if e.opts.UseFibers && e.opts.MaxFibers > 0 {
		limit = min(limit, e.opts.MaxFibers)
	}
	refs, ptrs := map[int]string{}, map[int]string{}
	var fields, inits strings.Builder
	for _, l := range plan.Captured {
		field := e.localCName(l)
		ref := "_kd_ctx->" + field
		decl, value := e.cDecl(l.Type, field), e.localRef(l)
		// Preserve array storage and addresses used by atomic operations.
		// C array parameters have already decayed to pointers.
		if l.Type.Kind == ir.TypeArray && l.ID < len(e.curFunc.Params) && l.Type.Elem != nil {
			decl = e.ptrFieldDecl(*l.Type.Elem, field)
			refs[l.ID], ptrs[l.ID] = ref, "&"+ref
		} else if l.Type.Kind == ir.TypeArray || plan.Addressed[l.ID] {
			decl, value = e.ptrFieldDecl(l.Type, field), e.localAddrExpr(l)
			refs[l.ID], ptrs[l.ID] = "(*"+ref+")", ref
		} else {
			refs[l.ID], ptrs[l.ID] = ref, "&"+ref
		}
		fmt.Fprintf(&fields, "    %s;\n", decl)
		fmt.Fprintf(&inits, "%s            _kd_job->%s = %s;\n", indentStr(depth), field, value)
	}
	body, channels, alts, err := e.workerBody(loop.Body, refs, ptrs, name, 2)
	if err != nil {
		return err
	}
	h := &e.hoistedDefs
	h.WriteString("typedef struct {\n    uint64_t first, last;\n")
	if e.opts.UseFibers {
		h.WriteString("    kd_fiber_done_t done;\n")
	}
	h.WriteString(fields.String())
	fmt.Fprintf(h, "} %s_ctx;\n", name)
	if e.opts.UseFibers {
		fmt.Fprintf(h, "static void %s([[maybe_unused]] kd_fiber_sched_t *_kd_sched, void *_kd_arg) {\n", name)
	} else {
		fmt.Fprintf(h, "static void *%s(void *_kd_arg) {\n", name)
	}
	fmt.Fprintf(h, "    %s_ctx *_kd_ctx = (%s_ctx *)_kd_arg;\n", name, name)
	e.emitChanSlotDecls(h, channels, 1)
	for _, decl := range alts {
		fmt.Fprintf(h, "    %s\n", decl)
	}
	// Test the last value before advancing, including on continue. Unsigned
	// arithmetic also covers signed ranges crossing zero and UINT64_MAX.
	h.WriteString("    for (uint64_t _kd_i = _kd_ctx->first, _kd_more = 1; _kd_more; _kd_more = (_kd_i != _kd_ctx->last), ++_kd_i) {\n")
	fmt.Fprintf(h, "        [[maybe_unused]] %s %s = (%s)_kd_i;\n", ty, e.localCName(item), ty)
	for _, l := range plan.Private {
		fmt.Fprintf(h, "        [[maybe_unused]] %s = %s;\n", e.cDecl(l.Type, e.localCName(l)), e.zeroValue(l.Type))
	}
	h.WriteString(body)
	h.WriteString("    }\n")
	e.emitChanCleanups(h, channels, 1)
	if e.opts.UseFibers {
		h.WriteString("    kd_fiber_done_store(&_kd_ctx->done, 1u);\n")
	} else {
		h.WriteString("    return NULL;\n")
	}
	h.WriteString("}\n\n")

	line := func(format string, args ...any) { fmt.Fprintf(b, indentStr(depth)+format+"\n", args...) }
	cmp, adjust := "<", " - 1u"
	if loop.Inclusive {
		cmp, adjust = "<=", ""
	}
	line("{")
	line("    const %s _kd_lo = (%s)(%s);", ty, ty, start)
	line("    const %s _kd_hi = (%s)(%s);", ty, ty, end)
	line("    if (_kd_lo %s _kd_hi) {", cmp)
	// Use count minus one so even the full 64-bit domain fits.
	line("        uint64_t _kd_span = (uint64_t)_kd_hi - (uint64_t)_kd_lo%s;", adjust)
	line("        uint32_t _kd_n = _kd_span < %du ? (uint32_t)_kd_span + 1u : %du;", limit, limit)
	line("        %s_ctx _kd_jobs[%d];", name, limit)
	if e.opts.UseFibers {
		line("        kd_fiber_sched_t *_kd_fs = kd_fiber_default_sched();")
	} else {
		line("        pthread_t _kd_threads[%d];", limit)
		line("        bool _kd_started[%d];", limit)
	}
	line("        uint64_t _kd_first = (uint64_t)_kd_lo;")
	line("        for (uint32_t _kd_w = 0; _kd_w < _kd_n; ++_kd_w) {")
	line("            %s_ctx *_kd_job = &_kd_jobs[_kd_w];", name)
	line("            _kd_job->first = _kd_first;")
	line("            _kd_job->last = _kd_first + _kd_span / _kd_n - (_kd_w > _kd_span %% _kd_n);")
	line("            _kd_first = _kd_job->last + 1u;")
	b.WriteString(inits.String())
	if e.opts.UseFibers {
		line("            kd_fiber_done_store(&_kd_job->done, 0u);")
		line("            if (_kd_n == 1u || kd_fiber_spawn(_kd_fs, %s, _kd_job) < 0) %s(_kd_fs, _kd_job);", name, name)
	} else {
		line("            _kd_started[_kd_w] = _kd_n > 1u && pthread_create(&_kd_threads[_kd_w], NULL, %s, _kd_job) == 0;", name)
		line("            if (!_kd_started[_kd_w]) (void)%s(_kd_job);", name)
	}
	line("        }")
	line("        for (uint32_t _kd_w = 0; _kd_w < _kd_n; ++_kd_w) {")
	if e.opts.UseFibers {
		line("            if (!kd_fiber_done_load(&_kd_jobs[_kd_w].done)) kd_fiber_join_group(_kd_fs, &_kd_jobs[_kd_w].done, 1u);")
		line("            if (kd_fiber_overflows(_kd_fs)) kd_trap(75);")
	} else {
		line("            if (_kd_started[_kd_w]) (void)pthread_join(_kd_threads[_kd_w], NULL);")
	}
	line("        }")
	line("    }")
	line("}")
	return nil
}
