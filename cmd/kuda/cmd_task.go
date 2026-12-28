package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/odvcencio/kuda/frontend"
	task "github.com/odvcencio/kuda/internal/taskwire"
)

func compileTaskManifest(path string) (task.Manifest, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return task.Manifest{}, err
	}
	m, diags, err := frontend.Compile(path, src)
	if err != nil {
		if len(diags) > 0 {
			return task.Manifest{}, errors.New(frontend.RenderDiagnostics(src, diags))
		}
		return task.Manifest{}, err
	}
	return task.BuildManifest(m)
}

func cmdTask(args []string) error {
	if len(args) == 0 || (args[0] != "manifest" && args[0] != "inspect") {
		return errors.New("expected task manifest or task inspect")
	}
	fs := flag.NewFlagSet("task "+args[0], flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	var manifest string
	if args[0] == "inspect" {
		fs.StringVar(&manifest, "manifest", "", "check frame against this Kuda source")
	}
	path, extra, err := parseInterspersed(fs, args[1:])
	if err != nil {
		return err
	}
	if len(extra) != 0 {
		return errors.New("expected one input file")
	}
	enc := json.NewEncoder(os.Stdout)
	if !*asJSON {
		enc.SetIndent("", "  ")
	}
	if args[0] == "manifest" {
		m, err := compileTaskManifest(path)
		if err != nil {
			return err
		}
		entries := make([]map[string]any, 0, len(m.Entries))
		// BuildManifest checks the canonical order and consecutive function IDs.
		for _, t := range m.Entries {
			entries = append(entries, map[string]any{
				"fn_table_id": t.FnTableID, "name": t.Name,
				"env_type": t.EnvType.String(), "env_size": t.EnvSize, "env_align": t.EnvAlign,
				"ret_type": t.RetType.String(), "ret_size": t.RetSize,
				"uses": append([]string{}, t.Uses...), "uses_mask": t.UsesMask, "budget": task.Slots(t.Budget),
			})
		}
		return enc.Encode(map[string]any{"code_digest": fmt.Sprintf("sha256:%x", m.CodeDigest), "uses_dict": append([]string{}, m.Classes...), "tasks": entries})
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, task.MaxFrameLen+1))
	if err != nil {
		return err
	}
	e, err := task.DecodeEnvelope(data)
	if err != nil {
		return err
	}
	if manifest != "" {
		m, err := compileTaskManifest(manifest)
		if err != nil {
			return err
		}
		if err = m.Admit(e, ^uint64(0)); err != nil {
			return fmt.Errorf("manifest mismatch: %w", err)
		}
	}
	return enc.Encode(map[string]any{
		"code_digest": fmt.Sprintf("sha256:%x", e.CodeDigest), "fn_table_id": e.FnTableID,
		"env_len": len(e.Env), "uses_mask": e.UsesMask, "budget": task.Slots(e.Budget),
		"parent_run_id": fmt.Sprintf("%x", e.ParentRunID), "task_id": fmt.Sprintf("%x", e.TaskID),
	})
}
