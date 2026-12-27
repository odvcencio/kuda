package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/measure"
)

// Native execution is deliberately opt-in. Never accept inline programs,
// shell commands, compiler flags or client-chosen output files here.
func (s *Server) toolBenchmark(raw json.RawMessage) ToolCallResult {
	var in struct{ Path, Name, Profile string }
	if !s.opts.AllowBenchmarks {
		return errorToolResult("native benchmarks disabled")
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return errorToolResult(err.Error())
	}
	if !filepath.IsLocal(in.Path) || filepath.Ext(in.Path) != ".kd" || in.Name == "" {
		return errorToolResult("expected a workspace .kd path and an exact benchmark name")
	}
	root, err := os.OpenRoot(s.opts.WorkspaceDir)
	if err != nil {
		return errorToolResult(err.Error())
	}
	defer root.Close()
	data, err := root.ReadFile(in.Path)
	if err != nil {
		return errorToolResult(err.Error())
	}
	m, _, err := frontend.Compile(in.Path, data)
	if err != nil {
		return errorToolResult(err.Error())
	}
	cases, err := measure.Discover(m, false, regexp.MustCompile("^"+regexp.QuoteMeta(in.Name)+"$"))
	if err != nil {
		return errorToolResult(err.Error())
	}
	if len(cases) != 1 {
		return errorToolResult(fmt.Sprintf("expected one benchmark, found %d", len(cases)))
	}
	report, err := measure.Run(context.Background(), m, cases, measure.Options{Target: "c23", Count: 3, Duration: 100 * time.Millisecond, Timeout: 15 * time.Second, Profile: in.Profile})
	if err != nil {
		return errorToolResult(err.Error())
	}
	return jsonTextResult(report, len(report.Benchmarks[0].Failures) > 0)
}
