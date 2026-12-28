// Package kudac assembles the pure Kuda command driver from its source units.
package kudac

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
)

// Keep the bootstrap seed, command driver and test harnesses separate. The
// order here is part of the deterministic input to the native compiler.
//
//go:embed *.kd
var sources embed.FS

// DriverSource returns one self-contained Kuda translation unit. A nil root
// uses the distribution sources. A nil grammar enables the traditional
// external grammar file for bootstrapping and parity tests.
func DriverSource(root fs.FS, grammar []byte) ([]byte, error) {
	if root == nil {
		root = sources
	}
	var out bytes.Buffer
	out.WriteString("pkg kudac\n")
	for _, name := range []string{
		"gtsv3", "ast", "sema", "ir", "lower", "emit_c23", "emit_wasm32", "emit_gopkg", "pkg",
		"native_image", "native_machine", "native_number", "emit_native",
		"lint", "fmt", "verify", "doc", "test_runner", "entity", "cli_main",
	} {
		data, err := fs.ReadFile(root, name+".kd")
		if err != nil {
			return nil, fmt.Errorf("kudac: %w", err)
		}
		// Some units start with a comment before the package name.
		pre, post, ok := bytes.Cut(data, []byte("pkg kudac\n"))
		if !ok {
			return nil, fmt.Errorf("kudac: expected package kudac in %s.kd", name)
		}
		out.Write(pre)
		out.Write(post)
		out.WriteByte('\n')
	}
	// Byte escapes preserve arbitrary table bytes, including invalid UTF-8
	// and NUL, without a file lookup or a decoding loop at runtime.
	out.WriteString("\nfunc cli_builtin_grammar() -> []u8 {\n    return str.as_bytes(\"")
	const digits = "0123456789abcdef"
	out.Grow(4 * len(grammar))
	for _, b := range grammar {
		out.WriteByte('\\')
		out.WriteByte('x')
		out.WriteByte(digits[b>>4])
		out.WriteByte(digits[b&15])
	}
	out.WriteString("\")\n}\n")
	return out.Bytes(), nil
}
