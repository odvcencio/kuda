package ptx

import (
	"fmt"

	"github.com/odvcencio/kuda/ir"
)

// Inline one level of scalar helpers. Only the caller can address slices.
// The child gets fresh locals and shares the register and label numbering
// so two calls in one map cannot capture each other's state.
func (k *kernel) scalarCall(call *ir.Call) (string, error) {
	if k.mod == nil || k.row != nil || call.IsExtern || call.NumericOp != "" {
		return "", fmt.Errorf("unsupported PTX call to %q", call.FuncName)
	}
	// A module passed directly to the emitter may not have run the
	// CLI verifier. Never choose a body by declaration order.
	var fn *ir.Func
	for _, candidate := range k.mod.Funcs {
		if candidate.Name != call.FuncName {
			continue
		}
		if fn != nil {
			return "", fmt.Errorf("ambiguous PTX helper %q", call.FuncName)
		}
		fn = candidate
	}
	if fn == nil || fn.ExportName != "" || !fn.IsPure() || fn.Task != nil || fn.IsTest || fn.IsVerify || len(fn.AssertFacts) != 0 ||
		(fn.Targets != 0 && !fn.Targets.Has(ir.TargetPTX)) ||
		fn.Ret.Kind != ir.TypeF32 || len(fn.Params) != len(call.Args) || len(fn.Body) == 0 {
		return "", fmt.Errorf("expected a pure scalar f32 helper for %q", call.FuncName)
	}
	for _, a := range fn.Attrs {
		if a != "target" {
			return "", fmt.Errorf("unsupported attribute @%s on PTX helper %q", a, fn.Name)
		}
	}
	last := len(fn.Body) - 1
	ret, ok := fn.Body[last].(*ir.Return)
	if !ok || ret.Val == nil {
		return "", fmt.Errorf("PTX helper %q needs a final f32 return", fn.Name)
	}
	// Evaluate arguments in the caller, once, before reserving any
	// registers for the helper. A nil module rules out nested calls.
	args := make(map[int]string, len(fn.Params))
	for i, p := range fn.Params {
		if p.ID != i || p.Type.Kind != ir.TypeF32 {
			return "", fmt.Errorf("PTX helper %q expects f32 parameters", fn.Name)
		}
		v, err := k.value(call.Args[i])
		if err != nil {
			return "", err
		}
		args[i] = v
	}
	child := kernel{fn: fn, index: -1, values: args, floats: k.floats, labels: k.labels}
	if err := child.stmts(fn.Body[:last]); err != nil {
		return "", fmt.Errorf("PTX helper %q: %w", fn.Name, err)
	}
	v, err := child.value(ret.Val)
	if err != nil {
		return "", fmt.Errorf("PTX helper %q: %w", fn.Name, err)
	}
	k.body.WriteString(child.body.String())
	k.floats, k.labels = child.floats, child.labels
	return v, nil
}
