package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	task "github.com/odvcencio/kuda/internal/taskwire"
)

type durableRun struct {
	dir    string
	RunID  string   `json:"run_id"`
	Source string   `json:"source"`
	Binary string   `json:"binary"`
	Digest string   `json:"digest"`
	Args   []string `json:"args"`
}

func journalDir(dir string) (string, error) {
	if dir == "" {
		dir = filepath.Join(".kuda", "runs")
	}
	return filepath.Abs(dir)
}

func parseRunID(id string) ([16]byte, error) {
	var raw [16]byte
	if len(id) == 32 {
		if _, err := hex.Decode(raw[:], []byte(id)); err == nil {
			return raw, nil
		}
	}
	return raw, errors.New("run_id must be 32 hexadecimal digits")
}

func newDurableRun(dir, source string, args []string) (*durableRun, error) {
	id := os.Getenv("KUDA_DURABLE_RUN_ID")
	if id == "" {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return nil, err
		}
		id = hex.EncodeToString(raw[:])
	} else if _, err := parseRunID(id); err != nil {
		return nil, err
	}
	dir, err := journalDir(dir)
	if err != nil {
		return nil, err
	}
	if source != "-" {
		source, err = filepath.Abs(source)
		if err != nil {
			return nil, err
		}
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &durableRun{dir: dir, RunID: id, Source: source, Binary: filepath.Join(dir, id+".bin"), Args: args}, nil
}

func artifactDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func (r *durableRun) saveAndRun(ctx context.Context, bin string) (int, error) {
	digest, err := artifactDigest(bin)
	if err != nil {
		return 1, err
	}
	r.Digest = digest
	data, err := json.Marshal(r)
	if err != nil {
		return 1, err
	}
	tmp := filepath.Join(filepath.Dir(bin), "meta.json")
	if err = os.WriteFile(tmp, data, 0600); err != nil {
		return 1, err
	}
	// Publish both files without replacing a previous run with the same ID.
	if err = os.Link(bin, r.Binary); err != nil {
		return 1, err
	}
	if err = os.Link(tmp, filepath.Join(r.dir, r.RunID+".meta.json")); err != nil {
		os.Remove(r.Binary)
		return 1, err
	}
	fmt.Fprintf(os.Stderr, "durable run_id=%s\n", r.RunID)
	return r.execute(ctx)
}

func (r *durableRun) execute(ctx context.Context) (int, error) {
	cmd := exec.CommandContext(ctx, r.Binary, r.Args...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "KUDA_DURABLE_INSPECT=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "KUDA_DURABLE_JOURNAL="+r.dir, "KUDA_DURABLE_RUN_ID="+r.RunID)
	return execScript(cmd)
}

func cmdResume(args []string) (int, error) {
	fs := flag.NewFlagSet("resume", flag.ContinueOnError)
	journal := fs.String("journal", "", "durable journal directory")
	inspect := fs.Bool("inspect", false, "summarize the journal without executing the program")
	id, extra, err := parseInterspersed(fs, args)
	if err != nil || len(extra) != 0 {
		return 2, errors.New("expected one run_id")
	}
	raw, err := parseRunID(id)
	if err != nil {
		return 2, err
	}
	dir, err := journalDir(*journal)
	if err != nil {
		return 1, err
	}
	path := filepath.Join(dir, id+".kdj1")
	if *inspect {
		return 0, inspectJournal(path, id, raw)
	}
	st, err := os.Stat(path)
	if err != nil {
		return 1, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return 81, errors.New("KD8101: missing replay data")
	}
	data, err := os.ReadFile(filepath.Join(dir, id+".meta.json"))
	if err != nil {
		return 1, err
	}
	r := durableRun{dir: dir}
	if err = json.Unmarshal(data, &r); err != nil {
		return 1, err
	}
	if r.RunID != id || r.Binary != filepath.Join(dir, id+".bin") {
		return 1, errors.New("invalid run metadata")
	}
	digest, err := artifactDigest(r.Binary)
	if err != nil {
		return 1, err
	}
	if digest != r.Digest {
		return 81, errors.New("KD8101: saved binary digest mismatch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return r.execute(ctx)
}

func inspectJournal(path, id string, raw [16]byte) error {
	rs, err := task.Scan(path, raw)
	if err != nil {
		return err
	}
	if len(rs) == 0 {
		return task.ErrJournal
	}
	pending := make(map[task.Key]bool)
	status := "running"
	for _, r := range rs {
		if _, err := task.DecodeTLV(r.Payload); err != nil {
			return err
		}
		switch r.Kind {
		case task.NodeStarted:
			if r.Flags != 8 {
				pending[r.Key] = true
			}
		case task.EffectResult, task.EffectReconciled, task.NodeCompleted, task.NodeStopped:
			delete(pending, r.Key)
		case task.NodeFaulted:
			status = "faulted"
		case task.RunCompleted:
			status = "completed"
		case task.RunCanceled:
			status = "canceled"
		case task.RunPaused:
			status = "paused"
		case task.RunSuspended:
			status = "suspended"
		case task.RunResumed:
			status = "running"
		}
	}
	last := rs[len(rs)-1]
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"run_id": id, "record_count": len(rs), "last_seq": last.Seq, "last_kind": last.Kind.String(), "unresolved_effects": len(pending), "status": status})
}
