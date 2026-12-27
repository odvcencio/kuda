package parity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Run several separate processes to catch check-then-open implementations.
// Only the winner can reserve bytes permanently. Existing links, including
// dangling ones, must never select another destination for executable bytes.
const createExecutableProbe = `pkg output
func main() uses /fs:wo, /io/stdout:wo {
    let path = os.argv(1)
    let data = os.argv(2)
    disk.set_write_budget(4B)
    let long = fs.create_executable(path, "toolong".bytes())
    assert(long.err == 28)
    let r = fs.create_executable(path, data.bytes())
    if r.err != 0 {
        assert(disk.bytes_written() == 0B)
        println("exists")
        return
    }
    assert(disk.bytes_written() == 4B)
    println(data)
}
`

func TestCreateExecutable(t *testing.T) {
	for _, backend := range []string{"native", "c23", "portable"} {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			cli := buildDiskProbe(t, backend, dir, []byte(createExecutableProbe))
			dst := filepath.Join(dir, "new file")
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			run := func(path, contents string) (string, error) {
				cmd := exec.CommandContext(ctx, cli, path, contents)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			type result struct {
				data, output string
				err          error
			}
			results := make(chan result, 8)
			for i := range cap(results) {
				go func() {
					data := fmt.Sprintf("%04d", i)
					output, err := run(dst, data)
					results <- result{data, output, err}
				}()
			}
			var winner string
			for range cap(results) {
				r := <-results
				if r.err != nil {
					t.Errorf("create: %v %q", r.err, r.output)
					continue
				}
				if r.output == "exists\n" {
					continue
				}
				if winner != "" || r.output != r.data+"\n" {
					t.Errorf("winner %q then %q for %q", winner, r.output, r.data)
				}
				winner = r.data
			}
			if winner == "" {
				t.Fatal("all creates failed")
			}
			if runtime.GOOS != "windows" {
				st, err := os.Stat(dst)
				if err != nil {
					t.Fatal(err)
				}
				if st.Mode().Perm() != 0700 {
					t.Fatalf("mode %v", st.Mode())
				}
				link := filepath.Join(dir, "link")
				if err := os.Symlink(dst, link); err != nil {
					t.Fatal(err)
				}
				missing := filepath.Join(dir, "absent")
				dangling := filepath.Join(dir, "dangling")
				if err := os.Symlink(missing, dangling); err != nil {
					t.Fatal(err)
				}
				for _, path := range []string{link, dangling} {
					if output, err := run(path, "stop"); err != nil || output != "exists\n" {
						t.Errorf("%s: %q %v", path, output, err)
					}
				}
				if _, err := os.Stat(missing); !os.IsNotExist(err) {
					t.Fatalf("dangling symlink followed: %v", err)
				}
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != winner {
				t.Fatalf("got %q (%v), want %q", got, err, winner)
			}
		})
	}
}
