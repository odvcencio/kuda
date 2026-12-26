// Package portable compiles Kuda Typed MIR modules into self-contained,
// zero-CGo native executables across Linux, macOS, Windows, FreeBSD, Plan 9,
// and WASI/WebAssembly using only the Go toolchain (CGO_ENABLED=0).
package portable

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// Target identifies an OS/architecture pair supported by the zero-C portable builder.
type Target struct {
	OS   string
	Arch string
}

// String returns the canonical "os/arch" representation of t.
func (t Target) String() string {
	return t.OS + "/" + t.Arch
}

// ExeSuffix returns the platform executable filename extension.
func (t Target) ExeSuffix() string {
	switch t.OS {
	case "windows":
		return ".exe"
	case "wasip1", "js":
		return ".wasm"
	default:
		return ""
	}
}

var supportedTargets = []Target{
	{OS: "linux", Arch: "amd64"},
	{OS: "linux", Arch: "arm64"},
	{OS: "darwin", Arch: "arm64"},
	{OS: "darwin", Arch: "amd64"},
	{OS: "windows", Arch: "amd64"},
	{OS: "windows", Arch: "arm64"},
	{OS: "freebsd", Arch: "amd64"},
	{OS: "plan9", Arch: "amd64"},
	{OS: "wasip1", Arch: "wasm"},
}

// SupportedTargets returns a copy of all targets supported by BuildExecutable.
func SupportedTargets() []Target {
	out := make([]Target, len(supportedTargets))
	copy(out, supportedTargets)
	return out
}

// ParseTarget parses and validates a target string of the form "os/arch".
func ParseTarget(s string) (Target, error) {
	norm := strings.ToLower(strings.TrimSpace(s))
	osName, archName, ok := strings.Cut(norm, "/")
	if !ok || osName == "" || archName == "" {
		return Target{}, fmt.Errorf("portable: invalid target %q (expected os/arch)", s)
	}
	cand := Target{OS: osName, Arch: archName}
	for _, st := range supportedTargets {
		if st == cand {
			return st, nil
		}
	}
	return Target{}, fmt.Errorf("portable: unsupported target %q", s)
}

// BuildOptions configures a zero-C cross-platform executable build.
type BuildOptions struct {
	Target       Target
	OutputPath   string
	Strip        bool
	Reproducible bool
}

// BuildResult reports the artifact metadata for a completed executable build.
type BuildResult struct {
	Target     Target
	OutputPath string
	SizeBytes  int64
	SHA256     string
	Duration   time.Duration
	Format     string
}

// DetectBinaryFormat inspects executable header bytes and returns a canonical
// format label ("elf64", "elf32", "macho64", "macho32", "pe32+", "pe32",
// "wasm32", "plan9", or "unknown").
func DetectBinaryFormat(data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}) {
		return "wasm32"
	}
	if len(data) >= 5 && bytes.Equal(data[:4], []byte{0x7f, 'E', 'L', 'F'}) {
		switch data[4] {
		case 2:
			return "elf64"
		case 1:
			return "elf32"
		}
	}
	if len(data) >= 4 {
		magicBE := binary.BigEndian.Uint32(data[:4])
		magicLE := binary.LittleEndian.Uint32(data[:4])
		switch magicBE {
		case 0xfeedfacf, 0xcffaedfe:
			return "macho64"
		case 0xfeedface, 0xcefaedfe:
			return "macho32"
		}
		switch magicLE {
		case 0xfeedfacf:
			return "macho64"
		case 0xfeedface:
			return "macho32"
		}
		// Plan 9 a.out big-endian header magics (amd64=0x8a97, 386=0x01eb, arm=0x0647, arm64=0x0b97).
		switch magicBE {
		case 0x00008a97, 0x000001eb, 0x00000407, 0x00000647, 0x00000927, 0x00000b97:
			return "plan9"
		}
	}
	if len(data) >= 64 && data[0] == 'M' && data[1] == 'Z' {
		peOff := int(binary.LittleEndian.Uint32(data[60:64]))
		if peOff >= 0 && len(data) >= peOff+26 && bytes.Equal(data[peOff:peOff+4], []byte{'P', 'E', 0, 0}) {
			optMagic := binary.LittleEndian.Uint16(data[peOff+24 : peOff+26])
			switch optMagic {
			case 0x020b:
				return "pe32+"
			case 0x010b:
				return "pe32"
			}
		}
	}
	return "unknown"
}

// BuildExecutable compiles mod into a standalone executable for opts.Target
// with CGO_ENABLED=0 and no external C toolchain.
func BuildExecutable(ctx context.Context, mod *ir.Module, opts BuildOptions) (*BuildResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if mod == nil {
		return nil, errors.New("portable: nil module")
	}
	if strings.TrimSpace(opts.OutputPath) == "" {
		return nil, errors.New("portable: empty output path")
	}
	target, err := ParseTarget(opts.Target.String())
	if err != nil {
		return nil, err
	}

	start := time.Now()

	src, err := EmitGoSource(mod)
	if err != nil {
		return nil, fmt.Errorf("portable: emit go source: %w", err)
	}

	absOut, err := filepath.Abs(opts.OutputPath)
	if err != nil {
		return nil, fmt.Errorf("portable: resolve output path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return nil, fmt.Errorf("portable: mkdir output dir: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "kuda-portable-*")
	if err != nil {
		return nil, fmt.Errorf("portable: create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte("module kudaportable\n\ngo 1.26\n"), 0o644); err != nil {
		return nil, fmt.Errorf("portable: write go.mod: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "main.go"), src, 0o644); err != nil {
		return nil, fmt.Errorf("portable: write main.go: %w", err)
	}

	args := []string{"build", "-trimpath", "-buildvcs=false"}
	var ldflags []string
	if opts.Strip {
		ldflags = append(ldflags, "-s", "-w")
	}
	if opts.Reproducible {
		ldflags = append(ldflags, "-buildid=")
	}
	if len(ldflags) > 0 {
		args = append(args, "-ldflags="+strings.Join(ldflags, " "))
	}
	args = append(args, "-o", absOut, ".")

	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = tmpDir
	cmd.Env = buildEnv(target)

	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("portable: go build %s failed: %w\n%s", target, err, outBuf.String())
	}

	bin, err := os.ReadFile(absOut)
	if err != nil {
		return nil, fmt.Errorf("portable: read output binary: %w", err)
	}
	sum := sha256.Sum256(bin)
	return &BuildResult{
		Target:     target,
		OutputPath: absOut,
		SizeBytes:  int64(len(bin)),
		SHA256:     hex.EncodeToString(sum[:]),
		Duration:   time.Since(start),
		Format:     DetectBinaryFormat(bin),
	}, nil
}

func buildEnv(target Target) []string {
	overrides := map[string]string{
		"CGO_ENABLED": "0",
		"GOWORK":      "off",
		"GOOS":        target.OS,
		"GOARCH":      target.Arch,
	}
	base := os.Environ()
	env := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if ok {
			if _, skip := overrides[k]; skip {
				continue
			}
		}
		env = append(env, entry)
	}
	for k, v := range overrides {
		env = append(env, k+"="+v)
	}
	return env
}
