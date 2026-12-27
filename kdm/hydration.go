package kdm

import (
	"encoding/json"
	"fmt"
	"io"
)

// Match the positional init ABI in client.go. Only scalar props that directly
// initialize signals cross the boundary. Keep placeholders for server-only
// arguments so a later signal still receives its own value.
func writeIslandInit(w io.Writer, cp *ComponentPlan, scope *envFrame) error {
	args := make([]string, len(cp.Params))
	used := false
	for i, p := range cp.Params {
		args[i] = "0"
		for _, sig := range cp.Signals {
			id, ok := sig.Init.(*IdentExpr)
			if !ok || id.Name != p.Name {
				continue
			}
			v, _ := scope.get(p.Name)
			switch v.Kind {
			case ValInt, ValFloat:
				args[i] = valueToString(v)
			case ValBool:
				if v.Bool {
					args[i] = "1"
				}
			case ValNull:
				continue
			default:
				return fmt.Errorf("kdm: %s.%s requires a scalar island initializer", cp.Name, p.Name)
			}
			used = true
			break
		}
	}
	if !used {
		return nil
	}
	// Decimal strings preserve i64 values beyond Number.MAX_SAFE_INTEGER.
	// Wasm converts each string according to the exported parameter type.
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, ` data-kd-init='`+string(raw)+`'`)
	return err
}
