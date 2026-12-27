package frontend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func lowerTasks(cf *CheckedFile, m *ir.Module) {
	for _, fn := range m.Funcs {
		sig := cf.FnSigs[fn.Name]
		if sig == nil || sig.taskBudget == nil {
			continue
		}
		env := fn.Params[0].Type
		sd := cf.Structs[env.Name]
		retSize, _, _ := ir.TypeSizeAlign(fn.Ret, cf.PtrSize, cf.Structs, cf.Enums)
		task := &ir.TaskSpec{
			Name: fn.Name, SourcePos: fn.Pos, Budget: *sig.taskBudget,
			EnvType: env, EnvSize: sd.Size, EnvAlign: sd.Align,
			RetType: fn.Ret, RetSize: retSize,
		}
		for _, f := range sd.Fields {
			task.EnvFields = append(task.EnvFields, ir.TaskField{Name: f.Name, Offset: f.Offset, Size: f.Size, Align: f.Align, Type: f.Type})
		}
		for _, u := range fn.Uses {
			task.Uses = append(task.Uses, u.String())
		}
		slices.Sort(task.Uses)
		task.Uses = slices.Compact(task.Uses)
		m.UsesDict = append(m.UsesDict, task.Uses...)
		m.Tasks = append(m.Tasks, task)
		fn.Task = task
	}
	if len(m.Tasks) == 0 {
		return
	}
	ir.AssignTaskIDs(m.Tasks)
	slices.Sort(m.UsesDict)
	m.UsesDict = slices.Compact(m.UsesDict)
	for _, t := range m.Tasks {
		for _, u := range t.Uses {
			bit, _ := slices.BinarySearch(m.UsesDict, u)
			t.UsesMask |= 1 << bit
		}
	}
	m.CodeDigest = taskCodeDigest(*m)
}

// Hash the span-independent MIR in canonical function order without changing
// the source order used by backends. Include the dispatch contract and keys.
func taskCodeDigest(m ir.Module) string {
	m.Funcs = slices.Clone(m.Funcs)
	slices.SortFunc(m.Funcs, func(a, b *ir.Func) int { return strings.Compare(a.Name, b.Name) })
	m.Structs = slices.Clone(m.Structs)
	slices.SortFunc(m.Structs, func(a, b *ir.StructDef) int { return strings.Compare(a.Name, b.Name) })
	m.Enums = slices.Clone(m.Enums)
	slices.SortFunc(m.Enums, func(a, b *ir.EnumDef) int { return strings.Compare(a.Name, b.Name) })
	m.Caps = slices.Clone(m.Caps)
	slices.SortFunc(m.Caps, func(a, b *ir.CapDecl) int { return strings.Compare(a.Name, b.Name) })
	computeModuleDigests(&m)
	h := sha256.New()
	fmt.Fprintln(h, "KDT1", m.BodyDigest)
	for _, fn := range m.Funcs {
		if fn.StepKey != "" {
			fmt.Fprintf(h, "%q %q\n", fn.Name, fn.StepKey)
		}
	}
	enc := json.NewEncoder(h)
	for _, g := range m.Globals {
		fmt.Fprintf(h, "global %q %s %d %x %q %x %t\n", g.Name, g.Type, g.InitU64, g.InitF64, g.InitStr, g.InitBytes, g.InitNull)
	}
	for _, t := range m.Tasks {
		entry := *t
		entry.SourcePos = ir.Pos{}
		enc.Encode(entry)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
