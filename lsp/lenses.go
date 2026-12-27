package lsp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

var testCommands = []string{"kuda.test.run", "kuda.test.sim", "kuda.test.verify", "kuda.test.bench"}

type CodeLens struct {
	Range   Range   `json:"range"`
	Command Command `json:"command"`
}
type Command struct {
	Title     string         `json:"title"`
	Command   string         `json:"command"`
	Arguments []TestArgument `json:"arguments"`
}
type TestArgument struct {
	TestID     string         `json:"testID"`
	SnapshotID string         `json:"snapshotID"`
	Mode       string         `json:"mode"`
	Seed       uint64         `json:"seed"`
	File       string         `json:"file"`
	Options    map[string]any `json:"options"`
}

func hasAttr(d *check.DeclHIR, attr string) bool {
	for _, a := range d.Attrs {
		if name, _, _ := strings.Cut(a, "("); strings.TrimSpace(name) == attr {
			return true
		}
	}
	return false
}

func lensModes(d *check.DeclHIR) []string {
	var modes []string
	switch d.Kind {
	case check.KindVerify:
		modes = append(modes, "verify", "run")
	case check.KindTest:
		modes = append(modes, "run")
	case check.KindFn:
	default:
		return nil
	}
	sim := hasAttr(d, "@sim")
	for _, call := range d.RawCalls {
		if call.Scope == "sim" {
			sim = true
		}
	}
	for _, use := range d.UsesStrings() {
		if strings.HasPrefix(use, "/sim:") || use == "/sim" || strings.HasPrefix(use, "/sim/") {
			sim = true
		}
	}
	if sim {
		modes = append(modes, "sim")
	}
	if hasAttr(d, "@bench") || strings.HasPrefix(strings.Trim(d.Name, "\""), "bench_") {
		modes = append(modes, "bench")
	}
	return modes
}

func (s *Server) lensesLocked(path string) []CodeLens {
	out := []CodeLens{}
	titles := map[string]string{"run": "Run Test", "verify": "Verify", "sim": "Sim", "bench": "Bench"}
	if fi := s.fileIndexLocked(path); fi != nil {
		for _, d := range fi.Decls {
			for _, mode := range lensModes(d) {
				arg := TestArgument{d.ID, s.snapshotIDLocked(), mode, 1, path, map[string]any{}}
				out = append(out, CodeLens{s.hierarchyItem(d).SelectionRange, Command{titles[mode], "kuda.test." + mode, []TestArgument{arg}}})
			}
		}
	}
	return out
}

func (s *Server) commandSource(cmd Command) (*check.DeclHIR, []byte, *rpcError) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := cmd.Arguments[0]
	current := s.snapshotIDLocked()
	if a.SnapshotID != current {
		return nil, nil, &rpcError{Code: -32001, Message: "KD8213: stale snapshot " + a.SnapshotID, Data: map[string]string{"code": "KD8213", "currentSnapshot": current}}
	}
	if !s.trustedWorkspace {
		return nil, nil, &rpcError{Code: -32002, Message: "test execution requires a trusted workspace"}
	}
	for _, path := range s.workspacePathsLocked() {
		if path != a.File {
			continue
		}
		fi := s.fileIndexLocked(path)
		if fi == nil {
			continue
		}
		for _, d := range fi.Decls {
			if d.ID != a.TestID {
				continue
			}
			for _, mode := range lensModes(d) {
				if a.Mode == mode && cmd.Command == "kuda.test."+mode {
					if src, ok := s.fileSourceLocked(path); ok {
						return d, src, nil
					}
				}
			}
		}
	}
	return nil, nil, &rpcError{Code: -32602, Message: "unknown testID or unsupported command"}
}

func (s *Server) executeCommand(raw json.RawMessage) (any, *rpcError) {
	cmd, e := decodeRPC[Command](raw)
	if e != nil || len(cmd.Arguments) != 1 {
		return nil, &rpcError{Code: -32602, Message: "expected one test argument"}
	}
	d, src, e := s.commandSource(cmd)
	if e != nil {
		return nil, e
	}
	start := time.Now()
	a := cmd.Arguments[0]
	result := func(status, summary string, passed, failed int, reports any) (any, *rpcError) {
		return map[string]any{"status": status, "elapsedMs": time.Since(start).Milliseconds(), "passed": passed, "failed": failed, "summary": summary, "reports": reports}, nil
	}
	fail := func(err any) (any, *rpcError) { return result("failed", fmt.Sprint(err), 0, 1, []any{}) }
	if a.Mode == "bench" {
		return result("unsupported", "Benchmark runner unavailable", 0, 0, []any{})
	}
	file, diags, err := frontend.Parse(d.File, src)
	if err != nil {
		return fail(err)
	}
	if file == nil || len(diags) > 0 {
		return fail(diags)
	}
	checked, diags := frontend.Check(file)
	if checked == nil || len(diags) > 0 {
		return fail(diags)
	}
	mod, err := frontend.Lower(checked)
	if err != nil {
		return fail(err)
	}
	name := d.Name
	if d.Kind != check.KindFn {
		// Restrict execution to one exact entry even for overlapping test names.
		others := map[string]bool{}
		for _, v := range mod.Verifies {
			others[v.FuncName] = true
		}
		for i, v := range mod.Verifies {
			if v.Pos.Line == d.NameLine && v.Name == strings.Trim(d.Name, "\"") && v.IsTest == (d.Kind == check.KindTest) {
				mod.Verifies = mod.Verifies[i : i+1]
				name = v.FuncName
				break
			}
		}
		delete(others, name)
		// The verifier also discovers generated functions without a matching entry.
		mod.Funcs = slices.DeleteFunc(mod.Funcs, func(f *ir.Func) bool { return others[f.Name] })
		if name == d.Name {
			return fail("test entry unavailable")
		}
	}
	if a.Mode == "sim" {
		r, err := verify.RunSimulation(mod, verify.SimConfig{Seed: a.Seed, FuncName: name})
		if err != nil {
			return fail(err)
		}
		if !r.Passed {
			return result("failed", r.Format(), 0, 1, []any{r})
		}
		return result("passed", r.Format(), 1, 0, []any{r})
	}
	r, err := verify.VerifyModule(mod, verify.Options{Seed: a.Seed, IncludeTests: true})
	if err != nil {
		return fail(err)
	}
	status := "passed"
	if !r.OK() {
		status = "failed"
	}
	return result(status, r.Format(), r.Passed, r.Failed, r.Reports)
}
