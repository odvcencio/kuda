package main

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	task "github.com/odvcencio/kuda/internal/taskwire"
)

func TestDurableTaskCLI(t *testing.T) {
	bin := buildTestKudaBin(t)
	dir := t.TempDir()
	t.Setenv("KUDA_DURABLE_RUN_ID", "")
	write := func(t *testing.T, name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	invoke := func(t *testing.T, want int, args ...string) string {
		t.Helper()
		out, msg, code := runKuda(t, bin, dir, args...)
		if code != want || (want == 81 && !strings.Contains(msg, "KD8101")) {
			t.Fatalf("%v: exit %d, stdout %q stderr %q", args, code, out, msg)
		}
		return out
	}
	t.Run("Replay", func(t *testing.T) {
		write(t, "input", []byte("original"))
		write(t, "prog.kd", []byte(`pkg app
@step("load")
func main() -> !i32 uses /fs:ro, /io/stdout:wo {
 arena buf(4KiB) {
 let data = fs.read_file(buf, "input")?
 println("{data.len}")
 }
 return 0
}
`))
		out, msg, code := runKuda(t, bin, dir, "run", "--durable", "--journal", dir, "prog.kd")
		if code != 0 || out != "8\n" {
			t.Fatalf("record %d %q %s", code, out, msg)
		}
		_, id, ok := strings.Cut(strings.TrimSpace(msg), "run_id=")
		raw, err := parseRunID(id)
		if !ok || err != nil {
			t.Fatal(msg, err)
		}
		// Inspection must work even when the executable cannot run.
		artifact := filepath.Join(dir, id+".bin")
		if err = os.Chmod(artifact, 0600); err != nil {
			t.Fatal(err)
		}
		summary := invoke(t, 0, "resume", "--journal", dir, "--inspect", id)
		var got map[string]any
		if err = json.Unmarshal([]byte(summary), &got); err != nil || got["run_id"] != id || got["record_count"] != float64(3) || got["last_seq"] != float64(3) || got["last_kind"] != "run_completed" || got["unresolved_effects"] != float64(0) || got["status"] != "completed" {
			t.Fatal(summary, err)
		}
		if err = os.Chmod(artifact, 0700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"input", "prog.kd"} {
			if err = os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
		}
		if replay := invoke(t, 0, "resume", "--journal", dir, id); replay != out {
			t.Fatal(replay)
		}
		name := id + ".kdj1"
		rs, err := task.Scan(filepath.Join(dir, name), raw)
		if err != nil {
			t.Fatal(err)
		}
		// Change an argument while preserving the record CRC.
		rs[0].Payload[len(rs[0].Payload)-1] ^= 1
		var journal []byte
		for _, r := range rs {
			data, err := r.MarshalBinary()
			if err != nil {
				t.Fatal(err)
			}
			journal = append(journal, data...)
		}
		write(t, name, journal)
		invoke(t, 81, "resume", "--journal", dir, id)
		write(t, name, journal[:len(journal)-1])
		invoke(t, 1, "resume", "--journal", dir, "--inspect", id)
		invoke(t, 2, "resume", "--journal", dir, "--inspect", "../bad")
	})
	t.Run("Frame", func(t *testing.T) {
		path := filepath.Join(dir, "task.kd")
		write(t, "task.kd", []byte(`pkg app
@wire
struct Input { id: u32 }
@task
func Zulu(x: Input) -> u32 uses /fs:ro { return x.id; }
@task
func Alpha(x: Input) {}
`))
		out := invoke(t, 0, "task", "manifest", "--json", path)
		m, err := compileTaskManifest(path)
		if err != nil {
			t.Fatal(err)
		}
		var report struct {
			Digest string `json:"code_digest"`
			Tasks  []struct {
				Name   string
				Budget []uint64
			}
		}
		if err = json.Unmarshal([]byte(out), &report); err != nil || report.Digest != "sha256:"+hex.EncodeToString(m.CodeDigest[:]) || len(report.Tasks) != 2 || report.Tasks[0].Name != "Alpha" || len(report.Tasks[1].Budget) != 7 {
			t.Fatal(out, err)
		}
		entry := m.Entries[1]
		e := task.Envelope{CodeDigest: m.CodeDigest, FnTableID: entry.FnTableID, UsesMask: entry.UsesMask, Budget: entry.Budget, Env: make([]byte, entry.EnvSize)}
		frame, err := e.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		check := func(data []byte, want int) {
			write(t, "frame.bin", data)
			invoke(t, want, "task", "inspect", "--manifest", path, "frame.bin")
		}
		check(frame, 0)
		check(frame[:151], 1)
		frame[148] ^= 1
		check(frame, 1)
		check(make([]byte, task.MaxFrameLen+1), 1)
		e.CodeDigest[0] ^= 1
		stale, err := e.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		check(stale, 1)
	})
}
