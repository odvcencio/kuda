package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKDMCommandsResolveSameImports(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "preview.kdm")
	helper := filepath.Join(dir, "voices.kd")
	page := `package app
import "./voices.kd"
component Preview() {
    <section>@for (v in voices.Pair(7)) key={v} {<b>{v}</b>}</section>
}`
	if err := os.WriteFile(entry, []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("pkg voices\nfunc Pair(n:i64)->[2]i64{return [n,n+1]}"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, present := range []bool{true, false} {
		dest := filepath.Join(dir, "site")
		if !present {
			if err := os.Remove(helper); err != nil {
				t.Fatal(err)
			}
			dest = filepath.Join(dir, "broken")
		}
		if status, err := cmdCheck([]string{entry}); (status == 0 && err == nil) != present {
			t.Fatalf("check %v: %d %v", present, status, err)
		}
		if status, err := cmdVerify([]string{entry}); (status == 0 && err == nil) != present {
			t.Fatalf("verify %v: %d %v", present, status, err)
		}
		err := cmdWebBuild([]string{"--verify", "-o", dest, entry})
		if (err == nil) != present {
			t.Fatalf("web-build %v: %v", present, err)
		}
		html, err := os.ReadFile(filepath.Join(dest, "index.html"))
		if !present {
			if !os.IsNotExist(err) {
				t.Fatal("wrote output with missing imports")
			}
			continue
		}
		if err != nil || !strings.Contains(string(html), `<b data-kd-key="7">7</b><b data-kd-key="8">8</b>`) {
			t.Fatalf("rendered %s: %v", html, err)
		}
	}
}
