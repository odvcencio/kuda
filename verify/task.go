package verify

import (
	"path"
	"reflect"
	"strings"

	"github.com/odvcencio/kuda/ir"
	task "github.com/odvcencio/kuda/internal/taskwire"
)

type TaskFinding struct {
	Code, Task, Message string
	Pos                 ir.Pos
}

func taskRows(items []string) ([]ir.UsesRow, bool) {
	var rows []ir.UsesRow
	for _, s := range items {
		mount, mode, found := strings.Cut(s, ":")
		m, ok := ir.ParseCapMode(mode)
		if !found || !ok || mode == "" || !strings.HasPrefix(mount, "/") || path.Clean(mount) != mount {
			return nil, false
		}
		rows = append(rows, ir.UsesRow{Path: mount, Mode: m})
	}
	return rows, true
}

// VerifyModuleTasks treats entries as concurrent siblings and checks every
// reachable function against the entry's own grant.
func VerifyModuleTasks(mod *ir.Module, parentGrants []string, parentBudget ir.TaskBudget) []TaskFinding {
	var findings []TaskFinding
	parent, valid := taskRows(parentGrants)
	classes := append([]string{}, mod.UsesDict...)
	for _, t := range mod.Tasks {
		classes = append(classes, t.Uses...)
	}
	if _, err := task.Dictionary(classes); err != nil {
		findings = append(findings, TaskFinding{Code: "KD8108", Message: err.Error()})
	}
	for _, t := range mod.Tasks {
		report := func(code, msg string) { findings = append(findings, TaskFinding{code, t.Name, msg, t.SourcePos}) }
		rows, ok := taskRows(t.Uses)
		if !valid || !ok {
			report("KD8104", "invalid grant")
		}
		for _, r := range rows {
			if !ir.UsesSubsumes(parent, r) {
				report("KD8104", r.String())
			}
		}
		if next, ok := task.Reserve(parentBudget, t.Budget); ok {
			parentBudget = next
		} else {
			report("KD8107", "sibling budget exceeds parent")
		}
		if t.EnvSize > task.MaxEnvLen {
			report("KD8106", "environment too large")
		}
		seenTypes := map[string]bool{}
		var check func(ir.Type)
		check = func(ty ir.Type) {
			key := ty.String()
			if seenTypes[key] {
				return
			}
			seenTypes[key] = true
			if ty.IsLinear() {
				report("KD8103", ty.String())
				return
			}
			switch ty.Kind {
			case ir.TypeSlice, ir.TypeStr, ir.TypeRef, ir.TypePtr, ir.TypeAny, ir.TypeArena, ir.TypeChan:
				report("KD8102", ty.String())
			case ir.TypeStruct:
				s := mod.StructByName(ty.Name)
				if s == nil {
					report("KD8105", ty.Name)
				} else if s.Repr != ir.ReprWire {
					report("KD8102", ty.Name)
				} else {
					for _, f := range s.Fields {
						check(f.Type)
					}
				}
			case ir.TypeEnum:
				e := mod.EnumByName(ty.Name)
				if e == nil {
					report("KD8105", ty.Name)
				} else {
					for _, v := range e.Variants {
						for _, p := range v.PayloadTypes {
							check(p)
						}
						for _, p := range v.PayloadFields {
							check(p.Type)
						}
					}
				}
			}
			if ty.Elem != nil {
				check(*ty.Elem)
			}
			if ty.ErrType != nil {
				check(*ty.ErrType)
			}
		}
		check(t.EnvType)
		check(t.RetType)
		for _, f := range t.EnvFields {
			check(f.Type)
		}
		visited := map[string]bool{}
		var visit func(string)
		visit = func(name string) {
			if visited[name] {
				return
			}
			visited[name] = true
			fn := mod.FuncByName(name)
			if fn == nil {
				report("KD8105", "unresolved function "+name)
				return
			}
			if name == t.Name {
				if len(fn.Params) != 1 || t.EnvType.Kind != ir.TypeStruct || !fn.Params[0].Type.Equal(t.EnvType) || !fn.Ret.Equal(t.RetType) {
					report("KD8105", "task signature differs from its wire contract")
				} else if sd := mod.StructByName(t.EnvType.Name); sd != nil && (sd.Size != t.EnvSize || sd.Align == 0 || sd.Align != t.EnvAlign) {
					report("KD8105", "task environment layout differs from its wire contract")
				}
			}
			for _, r := range fn.Uses {
				if path.Clean(r.Path) != r.Path || !ir.UsesSubsumes(rows, r) {
					report("KD8104", name+" requires "+r.String())
				}
			}
			walkTaskNodes(reflect.ValueOf(fn.Body), func(node any) {
				switch c := node.(type) {
				case *ir.MountStmt, *ir.BindStmt, *ir.HostCallMethod, *ir.HostCallValue, *ir.HostSetProp, *ir.HostSetIndex, *ir.HostGetProp, *ir.HostGetIndex:
					report("KD8105", "indirect host effect")
				case *ir.Call:
					if c.IsExtern || mod.ExternByName(c.FuncName) != nil {
						report("KD8105", "external effect "+c.FuncName)
						return
					}
					if mod.FuncByName(c.FuncName) != nil {
						visit(c.FuncName)
						return
					}
					switch c.FuncName {
					case "fs::read_file", "fs::exists", "fs::open_ro", "fs::pread", "fs::fsize", "fs::write_file", "fs::create_executable", "fs::open_rw", "fs::append", "fs::pwrite", "clock::mono", "clock::mono_ns", "clock::wall_ns":
						path := "/fs"
						mode := ir.CapRO
						if strings.HasPrefix(c.FuncName, "clock") {
							path = "/clock"
						} else {
							switch c.FuncName {
							case "fs::write_file", "fs::create_executable", "fs::append", "fs::pwrite":
								mode = ir.CapWO
							case "fs::open_rw":
								mode = ir.CapRW
							}
						}
						if !ir.UsesSubsumes(rows, ir.UsesRow{Path: path, Mode: mode}) {
							report("KD8104", c.FuncName)
						}
					default:
						report("KD8105", "unverifiable effect "+c.FuncName)
					}
				}
			})
		}
		visit(t.Name)
	}
	return findings
}

// Visit expressions even inside aggregate initializers and nested branches.
// Skip type graphs, which can contain recursive definitions.
func walkTaskNodes(v reflect.Value, visit func(any)) {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Kind() == reflect.Pointer {
			visit(v.Interface())
		}
		walkTaskNodes(v.Elem(), visit)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		for i := 0; i < v.Len(); i++ {
			walkTaskNodes(v.Index(i), visit)
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[ir.Type]() {
			return
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanInterface() {
				walkTaskNodes(v.Field(i), visit)
			}
		}
	}
}
