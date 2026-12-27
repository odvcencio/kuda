package mcp

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/emit/abi"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/k8s"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/pkg"
	"github.com/odvcencio/kuda/verify"
)

func (s *Server) toolAudit(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path          string `json:"path"`
		Lockfile      string `json:"lockfile"`
		CheckCeilings *bool  `json:"check_ceilings"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	projPath := strings.TrimSpace(in.Path)
	if projPath == "" {
		if s.opts.WorkspaceDir != "" {
			projPath = s.opts.WorkspaceDir
		} else {
			projPath = "."
		}
	} else {
		projPath = s.resolvePath(projPath)
	}
	proj, err := pkg.LoadProject(projPath)
	if err != nil {
		return errorToolResult("load project: " + err.Error())
	}
	checkCeilings := true
	if in.CheckCeilings != nil {
		checkCeilings = *in.CheckCeilings
	}
	ceilingErr := ""
	if checkCeilings {
		if cerr := pkg.CheckDependencyCeilings(proj); cerr != nil {
			ceilingErr = cerr.Error()
		}
	}
	lockPath := strings.TrimSpace(in.Lockfile)
	if lockPath == "" {
		lockPath = filepath.Join(proj.RootDir, "kuda.lock")
	} else {
		lockPath = s.resolvePath(lockPath)
	}
	var lock *pkg.Lockfile
	if data, rerr := os.ReadFile(lockPath); rerr == nil {
		lock, err = pkg.ParseLockfile(data)
		if err != nil {
			return errorToolResult("parse lockfile: " + err.Error())
		}
	} else if os.IsNotExist(rerr) {
		// No pinned kuda.lock present: compare generated envelope cleanly against itself
		// while still surfacing any dependency ceiling violation.
		lock, err = pkg.GenerateLockfile(proj)
		if err != nil {
			return errorToolResult("generate lockfile baseline: " + err.Error())
		}
	} else {
		return errorToolResult("read lockfile: " + rerr.Error())
	}
	rep, err := pkg.AuditCapabilities(proj, lock)
	if err != nil {
		return errorToolResult(err.Error())
	}
	diffs := rep.Diffs
	if diffs == nil {
		diffs = []pkg.CapDiff{}
	}
	passed := rep.Passed && ceilingErr == ""
	summary := rep.Summary
	if ceilingErr != "" {
		if summary != "" {
			summary += "; "
		}
		summary += ceilingErr
	}
	return jsonTextResult(map[string]any{
		"passed":        passed,
		"diffs":         diffs,
		"summary":       summary,
		"ceiling_error": ceilingErr,
		"lockfile":      lockPath,
	}, false)
}

func (s *Server) toolMIRI(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
		Func     string `json:"func"`
		Args     []any  `json:"args"`
		MaxSteps int    `json:"max_steps"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	if strings.TrimSpace(in.Func) == "" {
		return errorToolResult("func is required")
	}
	filename, src, err := s.readInput(in.Path, in.Source, defaultStr(in.Filename, "main.kd"))
	if err != nil {
		return errorToolResult(err.Error())
	}
	mod, diags, err := frontend.Compile(filename, src)
	if err != nil {
		return jsonTextResult(map[string]any{
			"passed":  false,
			"ub_code": "",
			"message": frontend.RenderDiagnostics(src, diags),
		}, false)
	}
	args := make([]verify.MiriValue, 0, len(in.Args))
	for _, a := range in.Args {
		switch v := a.(type) {
		case float64:
			if v == math.Trunc(v) && v >= math.MinInt64 && v <= math.MaxInt64 {
				args = append(args, verify.MiriValue{Kind: verify.MiriInt, Int: int64(v)})
			} else {
				args = append(args, verify.MiriValue{Kind: verify.MiriFloat, Float: v})
			}
		case bool:
			args = append(args, verify.MiriValue{Kind: verify.MiriBool, Bool: v})
		case string:
			args = append(args, verify.MiriValue{Kind: verify.MiriStr, Str: v})
		default:
			args = append(args, verify.MiriValue{Kind: verify.MiriVoid})
		}
	}
	res, err := verify.EvalMIRI(mod, in.Func, args, verify.MiriConfig{
		MaxSteps:         in.MaxSteps,
		StrictOverflow:   true,
		StrictAliasing:   true,
		CheckEnumDiscrim: true,
	})
	if err != nil {
		return errorToolResult(err.Error())
	}
	var valOut any
	switch res.Value.Kind {
	case verify.MiriInt:
		valOut = res.Value.Int
	case verify.MiriUint:
		valOut = res.Value.Uint
	case verify.MiriFloat:
		valOut = res.Value.Float
	case verify.MiriBool:
		valOut = res.Value.Bool
	case verify.MiriStr:
		valOut = res.Value.Str
	case verify.MiriEnum:
		valOut = fmt.Sprintf("%s(%d)", res.Value.EnumName, res.Value.Discrim)
	default:
		valOut = nil
	}
	ubCode, msg := "", ""
	if len(res.Violations) > 0 {
		ubCode = res.Violations[0].Code
		msg = res.Violations[0].Message
	}
	return jsonTextResult(map[string]any{
		"passed":     res.OK,
		"value":      valOut,
		"ub_code":    ubCode,
		"message":    msg,
		"steps":      res.Steps,
		"violations": res.Violations,
	}, false)
}

func (s *Server) toolABI(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string   `json:"path"`
		Source   string   `json:"source"`
		Filename string   `json:"filename"`
		Targets  []string `json:"targets"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	filename, src, err := s.readInput(in.Path, in.Source, defaultStr(in.Filename, "main.kd"))
	if err != nil {
		return errorToolResult(err.Error())
	}
	mod, diags, err := frontend.Compile(filename, src)
	if err != nil {
		return errorToolResult("compile failed:\n" + frontend.RenderDiagnostics(src, diags))
	}
	var targets []abi.Target
	for _, t := range in.Targets {
		targets = append(targets, abi.Target(strings.ToLower(strings.TrimSpace(t))))
	}
	bundle, err := abi.Emit(mod, targets)
	if err != nil {
		return errorToolResult(err.Error())
	}
	filesText := make(map[string]string, len(bundle.Files))
	for k, v := range bundle.Files {
		filesText[k] = string(v)
	}
	return jsonTextResult(map[string]any{
		"module":         bundle.ModuleName,
		"wire_layouts":   bundle.WireLayouts,
		"exported_funcs": bundle.ExportedFuncs,
		"files":          filesText,
		"sha256":         bundle.SHA256,
	}, false)
}

func (s *Server) toolFix(raw json.RawMessage) ToolCallResult {
	var in struct {
		Path     string `json:"path"`
		Source   string `json:"source"`
		Filename string `json:"filename"`
		Verify   bool   `json:"verify"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	filename, src, err := s.readInput(in.Path, in.Source, defaultStr(in.Filename, "main.kd"))
	if err != nil {
		return errorToolResult(err.Error())
	}
	type fixItem struct {
		Code        string `json:"code"`
		Severity    string `json:"severity"`
		Line        int    `json:"line"`
		Col         int    `json:"col"`
		Message     string `json:"message"`
		Title       string `json:"title"`
		FixHint     string `json:"fix_hint"`
		GoodExample string `json:"good_example,omitempty"`
	}
	fixes := make([]fixItem, 0, 8)
	errCount, warnCount := 0, 0
	enrich := func(code, sev string, line, col int, msg, hint string) fixItem {
		item := fixItem{
			Code:     code,
			Severity: sev,
			Line:     line,
			Col:      col,
			Message:  msg,
			FixHint:  hint,
		}
		if doc, ok := frontend.LookupDiag(code); ok {
			item.Title = doc.Title
			if item.FixHint == "" {
				item.FixHint = doc.Remediation
			}
			item.GoodExample = doc.GoodExample
		} else if fb, ok := fallbackDiagDoc(code); ok {
			item.Title = fb["category"]
			if item.FixHint == "" {
				item.FixHint = fb["remediation"]
			}
		}
		return item
	}

	_, diags, _ := frontend.Compile(filename, src)
	for _, d := range diags {
		sev := strings.ToLower(string(d.Severity))
		if sev == "" {
			sev = "error"
		}
		if sev == "warning" {
			warnCount++
		} else {
			errCount++
		}
		fixes = append(fixes, enrich(d.Code, sev, d.Line, d.Col, d.Message, d.Hint))
	}
	if rep, lerr := lint.LintKDSource(filename, src, lint.Options{}); lerr == nil && rep != nil {
		for _, f := range rep.Findings {
			fsev := string(f.Severity)
			if strings.EqualFold(fsev, "error") {
				errCount++
			} else {
				warnCount++
			}
			fixes = append(fixes, enrich(f.Code, fsev, f.Line, f.Col, f.Message, f.Hint))
		}
	}
	verified := errCount == 0 && warnCount == 0
	return jsonTextResult(map[string]any{
		"error_count":   errCount,
		"warning_count": warnCount,
		"verified":      verified,
		"fixes":         fixes,
	}, false)
}

func (s *Server) toolK8sEmit(raw json.RawMessage) ToolCallResult {
	var in struct {
		Source       string `json:"source"`
		Filename     string `json:"filename"`
		Name         string `json:"name"`
		Namespace    string `json:"namespace"`
		Image        string `json:"image"`
		RuntimeClass string `json:"runtime_class"`
		Replicas     int    `json:"replicas"`
		EmitCellPool bool   `json:"emit_cell_pool"`
		ExposePort   int    `json:"expose_port"`
		AllowUnsafe  bool   `json:"allow_unsafe"`
		LockTOML     string `json:"lock_toml"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult("invalid arguments: " + err.Error())
	}
	if strings.TrimSpace(in.Source) == "" {
		return errorToolResult("source is required")
	}
	filename := defaultStr(in.Filename, "main.kd")
	src := []byte(in.Source)
	mod, diags, err := frontend.Compile(filename, src)
	if err != nil {
		return errorToolResult("compile failed:\n" + frontend.RenderDiagnostics(src, diags))
	}
	rec := ir.BuildReceipt(mod, "c23")
	var lock *pkg.Lockfile
	if strings.TrimSpace(in.LockTOML) != "" {
		lock, err = pkg.ParseLockfile([]byte(in.LockTOML))
		if err != nil {
			return errorToolResult("parse lock_toml: " + err.Error())
		}
	}
	bundle, err := k8s.EmitFromModule(mod, rec, lock, k8s.Options{
		Name:         in.Name,
		Namespace:    in.Namespace,
		Image:        in.Image,
		RuntimeClass: in.RuntimeClass,
		Replicas:     in.Replicas,
		EmitCellPool: in.EmitCellPool,
		ExposePort:   in.ExposePort,
		AllowUnsafe:  in.AllowUnsafe,
	})
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(map[string]any{
		"sha256":         bundle.SHA256,
		"resources":      bundle.Resources,
		"policy_summary": bundle.PolicySummary,
		"yaml":           string(bundle.YAML),
	}, false)
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
