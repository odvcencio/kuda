package native_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/native"
)

// Emit every image on every host and execute the local ABI with PATH empty.
func nativeProgram(t *testing.T, src string) string {
	t.Helper()
	m := module(t, src)
	bin := ""
	for _, target := range native.Targets() {
		art, err := native.Emit(m, target)
		if err != nil {
			t.Fatalf("emit %s: %v", target, err)
		}
		if target.OS == runtime.GOOS && target.Arch == runtime.GOARCH {
			bin = filepath.Join(t.TempDir(), "native probe"+target.ExeSuffix())
			if err := os.WriteFile(bin, art.Image, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if bin == "" {
		t.Skip("host ABI not supported")
	}
	return bin
}

func runProgram(t *testing.T, bin, dir string, code int, want string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH=")
	got, err := cmd.CombinedOutput()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || string(got) != want {
		t.Fatalf("args %q: got %q (%v), want %q and exit %d", args, got, err, want, code)
	}
}

func TestNativeProcessArguments(t *testing.T) {
	p := nativeProgram(t, `pkg argv
func main() uses /io/stdout:wo {
    let n = os.argc()
    assert(n > 0)
    assert(os.argv(0).len > 0)
    assert(os.argv(n).len == 0)
    assert(os.argv(0xffffffffffffffffu64).len == 0)
    println(n)
    for i in 1..n { println(os.argv(i)) }
}
`)
	for _, args := range [][]string{nil, {""}, {"  leading", "trailing ", "two words", "π猫", "🎶"}, {`ab"cd`, `a\\\b`, `ends in \`, `\\`, `\\"`, "a\tb", "", `"`}} {
		want := fmt.Sprintln(len(args) + 1)
		for _, arg := range args {
			want += arg + "\n"
		}
		runProgram(t, p, "", 0, want, args...)
	}
	run(t, "pkg exitcode\nfunc main() { os.exit(219) }\n", "", "", 219)
}

func TestNativeWholeFiles(t *testing.T) {
	p := nativeProgram(t, `pkg files
@assert_fact(allocates == none)
func main() ! uses /fs:rw, /io/stdout:wo {
    let path = os.argv(1)
    let body = "AλB\n"
    disk.set_write_budget(6B)
    let count = fs.write_file(path, body.bytes())?
    assert(count == body.len)
    assert(fs.exists(path))
    let denied = fs.write_file(path, "denied".bytes())
    assert(denied.err == 28)
    assert(disk.bytes_written() == 5B)
    arena scratch(32B) {
        let contents = fs.read_file(scratch, path)?
        assert(contents.len == 5)
        print(contents)
        let second = fs.read_file(scratch, path)?
        assert(second.len == 5)
        assert(second[0] == 65)
        let full = fs.read_file(scratch, path)
        assert(full.err == 12)
    }
    assert(!fs.exists("safe\x00bad"))
    disk.set_write_budget(0B)
    let invalid = fs.write_file("safe\x00bad", body.bytes())
    assert(invalid.err == 22)
    let empty = fs.write_file("", body.bytes())
    assert(empty.err == 22)
    let missing = fs.write_file("nonexistent/a", body.bytes())
    assert(missing.err != 0)
    let too_long = fs.write_file(os.argv(3), body.bytes())
    assert(too_long.err == 22)
    assert(disk.bytes_written() == 5B)
    let zero = fs.write_file(os.argv(2), "".bytes())?
    assert(zero == 0)
    arena tiny(1B) {
        let z = fs.read_file(tiny, os.argv(2))?
        assert(z.len == 0)
        let absent = fs.read_file(tiny, "missing")
        assert(absent.err == 2)
    }
}`)
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const name = " test κ.txt"
	write(name, "old contents must be truncated")
	write("safe", "keep")
	runProgram(t, p, dir, 0, "AλB\n", name, "zero", strings.Repeat("x", 4096))
	for file, want := range map[string]string{name: "AλB\n", "safe": "keep", "zero": ""} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || string(data) != want {
			t.Errorf("%q: got %q (%v), want %q", file, data, err, want)
		}
	}
}

func TestNativeFailedWrite(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux /dev/full")
	}
	if info, err := os.Stat("/dev/full"); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		t.Skip("no /dev/full")
	}
	p := nativeProgram(t, `pkg failed
func main() uses /fs:rw {
    disk.set_write_budget(4B)
    let retry = fs.write_file("/dev/full", "fail".bytes())
    assert(retry.err == 28)
    assert(disk.bytes_written() == 0B)
}`)
	runProgram(t, p, "", 0, "")
}

func TestNativeStringViewsAndNumbers(t *testing.T) {
	p := nativeProgram(t, `pkg scan
func main() uses /io/stdout:wo {
    let text = "a\r\n\nb\nc\r"
    assert(str.eq(str.split_line(text, 0), "a"))
    assert(str.eq(str.split_line(text, 2), ""))
    assert(str.eq(str.split_line(text, 3), ""))
    assert(str.eq(str.split_line(text, 4), "b"))
    assert(str.eq(str.split_line(text, 6), "c"))
    assert(str.split_line(text, text.len).len == 0)
    assert(str.split_line(text, 0xffffffffffffffffu64).len == 0)
    assert(str.eq(str.slice(text, 4, 999), "b\nc\r"))
    assert(str.slice(text, 7, 0).len == 0)
    assert(str.slice(text, 8, 10).len == 0)
    assert(str.eq("  λ  ".trim(), "λ"))
    assert("猫λ".ends_with("λ"))
    for i in 1..os.argc() {
        let x = str.parse_i64(os.argv(i))
        if x.is_some() {
            println(x.unwrap_or(0))
        } else {
            println("absent")
        }
    }
}`)
	args := []string{"", "+", "-", "-0", "300", "+007", "0x01", " 1", "1 ", "λ", "123junk", "000000000000000000000019",
		"9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809", "18446744073709551615"}
	var want string
	for _, s := range args {
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			want += fmt.Sprintln(v)
		} else {
			want += "absent\n"
		}
	}
	runProgram(t, p, "", 0, want, args...)
}
