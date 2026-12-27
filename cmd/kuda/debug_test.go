package main

import (
	"debug/elf"
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
)

func debugScript(t *testing.T) string {
	t.Helper()
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	path := filepath.Join(t.TempDir(), "sample.kd")
	if err := os.WriteFile(path, []byte("pkg sample\nfunc main() -> i32 {\n    return 0\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkDebugScript(t *testing.T, bin string, debug bool) {
	t.Helper()
	f, err := elf.Open(bin)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if (f.Section(".debug_line") != nil) != debug {
		t.Fatalf("%s: expected debug=%t", bin, debug)
	}
	if !debug {
		return
	}
	data, err := f.DWARF()
	if err != nil {
		t.Fatal(err)
	}
	cu, err := data.Reader().Next()
	if err != nil || cu == nil {
		t.Fatalf("missing compilation unit: %v", err)
	}
	lines, err := data.LineReader(cu)
	if err != nil || lines == nil {
		t.Fatalf("missing line table: %v", err)
	}
	for _, file := range lines.Files() {
		if file != nil && filepath.Base(file.Name) == "sample.kd" {
			return
		}
	}
	t.Fatalf("%s: no sample.kd in DWARF", bin)
}

func TestDebugBuild(t *testing.T) {
	src := debugScript(t)
	for _, args := range [][]string{{"--debug"}, {"-g"}, {"--cc=ftlc", "-g"}} {
		bin := filepath.Join(t.TempDir(), "sample")
		if err := cmdBuild(append(args, "-o", bin, src)); err != nil {
			t.Fatal(err)
		}
		checkDebugScript(t, bin, true)
	}
}

func TestDebugRun(t *testing.T) {
	src := debugScript(t)
	cache := t.TempDir()
	t.Setenv("KUDA_SCRIPT_CACHE", cache)
	seen := make(map[string]bool)
	for _, tc := range []struct {
		args  []string
		count int
	}{
		{nil, 1},
		{[]string{"--debug"}, 2},
		{[]string{"-g"}, 2},
		{[]string{"-g", "--opt=-O3"}, 3},
		{[]string{"--debug", "--opt=-O0"}, 3},
	} {
		if code, err := cmdRun(append(tc.args, src)); err != nil || code != 0 {
			t.Fatalf("%v: exit %d: %v", tc.args, code, err)
		}
		entries, err := os.ReadDir(cache)
		if err != nil || len(entries) != tc.count {
			t.Fatalf("%v: got %d cached binaries, want %d: %v", tc.args, len(entries), tc.count, err)
		}
		for _, entry := range entries {
			if !seen[entry.Name()] {
				checkDebugScript(t, filepath.Join(cache, entry.Name()), tc.args != nil)
				seen[entry.Name()] = true
			}
		}
	}
}

func TestDebugCacheKey(t *testing.T) {
	key := func(debug bool) string {
		return scriptCacheKey([]byte("sample"), "-O3", "", "fibers", emitPrepOptions{}, "", debug)
	}
	if key(false) == key(true) {
		t.Fatal("debug and release keys collide at -O3")
	}
}
