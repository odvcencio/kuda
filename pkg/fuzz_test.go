package pkg_test

import (
	"testing"

	"github.com/odvcencio/kuda/pkg"
)

func FuzzParseManifest(f *testing.F) {
	seeds := []string{
		`[package]
name = "demo"
version = "0.1.0"
edition = "2026"

[dependencies]
math = { path = "../math" }

capabilities = ["/clock:ro", "/fs/data:rw"]
targets = ["bin", "gopkg", "wasm32", "js"]
`,
		`[package]
name = "bare"
version = "1.2.3"
`,
		`[package]
name = "cap_section"
[capabilities]
paths = ["/net:rw", "/gpu:ctl"]
[targets]
enabled = ["bin"]
`,
		``,
		`# comment only`,
		`[[[[broken = ]]]]`,
		"[package]\nname = \"unterminated\nversion = 123\n[dependencies]\na = { path = \"",
		"[capabilities]\nallow = [\"/fs:invalid_mode\", 42, true]\n\x00\xff",
		"key = \"value\\n\\t\\\"escaped\\\"\"\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		m, err := pkg.ParseManifest(data)
		if err == nil && m != nil {
			_ = m.Format()
			_ = m.Hash()
			_, _ = m.ParsedCapabilities()
		}
	})
}
