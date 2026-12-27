package kdm_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

func TestEntryImportsAndReceipts(t *testing.T) {
	src := []byte(`package app
import "./ui/child.kdm"
component Main(){<Gauge />}
`)
	child := `package widgets
import "./reading.kd"
@island component Gauge() uses /dom/gauge:rw {
    signal level:i64 = reading.Start()
    @invariant(level==7)
    <b>{level}</b>
}
`
	valid := "pkg reading\nfunc Start()->i64 {return 7}\n"
	var initial string
	for range 2 {
		dir := t.TempDir()
		entry := writeComposeFile(t, dir, "main.kdm", string(src))
		parsed, _ := kdm.Parse("main.kdm", src)
		if kdm.VerifyFile(parsed, src).Verified || kdm.VerifyProgram(nil, src).Verified {
			t.Fatal("verified an unresolved or absent component")
		}
		writeComposeFile(t, dir, "ui/child.kdm", child)
		write := func(body string) { writeComposeFile(t, dir, "ui/reading.kd", body) }
		verify := func(w *kdm.SourceWatch, want bool) string {
			t.Helper()
			p, diags, err := kdm.CompileEntry(entry, src, w)
			if err != nil {
				t.Fatal(err, kdm.RenderDiagnostics(diags))
			}
			if _, err := kdm.CompileBundle(p); err != nil {
				t.Fatal(err)
			}
			r := kdm.VerifyProgram(p, src)
			if kdm.VerifyProgram(p, []byte("package changed")).Verified {
				t.Fatal("verified the wrong entry source")
			}
			if len(r.Components) != 1 || r.Verified != want || r.Components[0].Receipt.SourceSHA256 != r.SourceSHA256 {
				t.Fatalf("child verification %v: %+v", want, r)
			}
			if r.SourceSHA256 != p.File.SourceSHA256(src) || w.Changed() {
				t.Fatal("inconsistent build inputs")
			}
			return r.SourceSHA256
		}
		var missing kdm.SourceWatch
		if p, d, err := kdm.CompileEntry(entry, src, &missing); err == nil || p != nil || !kdm.HasErrors(d) || missing.Changed() {
			t.Fatal("missing import accepted or unstable")
		}
		write(valid)
		if !missing.Changed() {
			t.Fatal("missed newly created helper")
		}
		var watch kdm.SourceWatch
		h := verify(&watch, true)
		if initial != "" && h != initial {
			t.Fatal("host path in proof digest")
		}
		initial = h
		writeComposeFile(t, dir, "unrelated.kd", "pkg ignored")
		if watch.Changed() {
			t.Fatal("unrelated file invalidated the page")
		}
		write(strings.Replace(valid, "7", "8", 1))
		if !watch.Changed() || verify(nil, false) == h {
			t.Fatal("helper changed without invalidating proof")
		}
		write(valid)
		writeComposeFile(t, dir, "ui/child.kdm", child+"\n")
		if verify(nil, true) == h {
			t.Fatal("changed child has stale proof")
		}
		if _, _, err := kdm.Compile(entry, src); err == nil {
			t.Fatal("inline source used filename to import local files")
		}
	}
	plain := []byte("package x\ncomponent Plain(){<p>ok</p>}")
	prog, _, err := kdm.Compile("x.kdm", plain)
	if err != nil || prog.File.SourceSHA256(plain) != fmt.Sprintf("%x", sha256.Sum256(plain)) {
		t.Fatal("standalone digest changed")
	}
}

func TestEntrySymlinkRetarget(t *testing.T) {
	dir := t.TempDir()
	inside := filepath.Join(dir, "site")
	src := "package app\nimport \"./meter.kd\"\ncomponent Meter(){<i>{meter.Get()}</i>}"
	path := writeComposeFile(t, inside, "app.kdm", src)
	target := writeComposeFile(t, inside, "real.kd", "pkg meter\nfunc Get()->i64{return 5}")
	outside := writeComposeFile(t, dir, "other.kd", "pkg meter\nfunc Get()->i64{return 7}")
	link := filepath.Join(inside, "meter.kd")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	var w kdm.SourceWatch
	if _, _, err := kdm.CompileEntry(path, []byte(src), &w); err != nil || w.Changed() {
		t.Fatal("valid link", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if !w.Changed() {
		t.Fatal("retargeted link undetected")
	}
	if _, _, err := kdm.CompileEntry(path, []byte(src), nil); err == nil {
		t.Fatal("read outside the entry directory")
	}
}

func TestCallFaultPreventsRenderAndProof(t *testing.T) {
	dir := t.TempDir()
	writeComposeFile(t, dir, "volume.kd", `pkg volume
func Gain(n:i64)->i64 {return 12/n}
`)
	for _, expression := range []string{"volume.Gain(0)", "1"} {
		src := []byte(fmt.Sprintf(`package app
import "./volume.kd"
@island component Mixer() uses /dom/mixer:rw {
    signal input:i64 = %s
    derived gain:i64 = volume.Gain(input-1)
    @invariant(input>=0)
    <b>{gain}</b>
}`, expression))
		p, ds, err := kdm.CompileEntry(filepath.Join(dir, "mixer.kdm"), src, nil)
		if err != nil {
			t.Fatal(err, kdm.RenderDiagnostics(ds))
		}
		var html bytes.Buffer
		if err := kdm.RenderSSR(&html, p, "Mixer", nil, nil); err == nil || !strings.Contains(err.Error(), "Gain") {
			t.Fatalf("bad call rendered as %s: %v", html.String(), err)
		}
		if expression != "1" {
			if _, err := kdm.CompileBundle(p); err == nil {
				t.Fatal("accepted invalid signal initialization")
			}
		}
		if r := kdm.VerifyProgram(p, src); r.Verified || !strings.Contains(kdm.RenderDiagnostics(r.Diagnostics), "Gain") {
			t.Fatalf("invalid call certified: %+v", r)
		}
	}
}
