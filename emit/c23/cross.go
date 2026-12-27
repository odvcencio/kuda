package c23

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// Platform identifies a native OS/CPU target pair for C23 cross-compilation.
type Platform struct {
	OS   string
	Arch string
}

// String returns the canonical "<os>/<arch>" form.
func (p Platform) String() string {
	return p.OS + "/" + p.Arch
}

// ExeSuffix returns ".exe" for Windows targets and "" otherwise.
func (p Platform) ExeSuffix() string {
	if p.OS == "windows" {
		return ".exe"
	}
	return ""
}

// HostPlatform returns the host machine's native OS/CPU platform.
func HostPlatform() Platform {
	return Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// DefaultReleaseMatrix returns the 6-platform native release matrix supported by Kuda C23.
func DefaultReleaseMatrix() []Platform {
	return []Platform{
		{OS: "linux", Arch: "amd64"},
		{OS: "linux", Arch: "arm64"},
		{OS: "darwin", Arch: "arm64"},
		{OS: "darwin", Arch: "amd64"},
		{OS: "windows", Arch: "amd64"},
		{OS: "windows", Arch: "arm64"},
	}
}

// ParsePlatform parses strings such as "linux/amd64", "darwin/arm64", "windows/amd64",
// "macos/aarch64", or "host".
func ParsePlatform(s string) (Platform, error) {
	raw := strings.ToLower(strings.TrimSpace(s))
	if raw == "" || raw == "host" || raw == "native" {
		return HostPlatform(), nil
	}
	osPart, archPart, ok := strings.Cut(raw, "/")
	if !ok {
		return Platform{}, fmt.Errorf("emit/c23: invalid platform %q (want <os>/<arch>)", s)
	}
	switch osPart {
	case "linux":
	case "darwin", "macos":
		osPart = "darwin"
	case "windows", "win32", "win":
		osPart = "windows"
	default:
		return Platform{}, fmt.Errorf("emit/c23: unsupported OS %q in platform %q", osPart, s)
	}
	switch archPart {
	case "amd64", "x86_64", "x64":
		archPart = "amd64"
	case "arm64", "aarch64":
		archPart = "arm64"
	default:
		return Platform{}, fmt.Errorf("emit/c23: unsupported arch %q in platform %q", archPart, s)
	}
	return Platform{OS: osPart, Arch: archPart}, nil
}

// CompilerKind identifies which C23 compiler backend produces a native executable.
type CompilerKind string

const (
	CompilerAuto  CompilerKind = "auto"
	CompilerFTLC  CompilerKind = "ftlc"
	CompilerZig   CompilerKind = "zig"
	CompilerClang CompilerKind = "clang"
	CompilerGCC   CompilerKind = "gcc"
)

// ToolchainInfo records discovered native C23 compiler paths on the host.
type ToolchainInfo struct {
	FTLC  string
	Zig   string
	Clang string
	GCC   string
}

// DetectToolchains discovers available native compilers portably via environment
// overrides ($FTLC, $ZIG, $CC), PATH, and ~/.local/bin/ftlc / ~/.ftlc/bin/ftlc.
func DetectToolchains() ToolchainInfo {
	var info ToolchainInfo
	if p, err := FindFTLC(); err == nil {
		info.FTLC = p
	}
	if p := findEnvOrPath("ZIG", "zig"); p != "" {
		info.Zig = p
	}
	if cc := strings.TrimSpace(os.Getenv("CC")); cc != "" {
		low := strings.ToLower(filepath.Base(cc))
		if p, err := exec.LookPath(cc); err == nil && isExecFile(p) {
			if strings.Contains(low, "clang") {
				info.Clang = p
			} else if strings.Contains(low, "gcc") {
				info.GCC = p
			}
		}
	}
	if info.Clang == "" {
		if p, err := exec.LookPath("clang"); err == nil && isExecFile(p) {
			info.Clang = p
		}
	}
	if info.GCC == "" {
		if p, err := exec.LookPath("gcc"); err == nil && isExecFile(p) {
			info.GCC = p
		}
	}
	return info
}

func findEnvOrPath(envKey, binName string) string {
	if env := strings.TrimSpace(os.Getenv(envKey)); env != "" {
		low := strings.ToLower(env)
		if low == "none" || low == "off" || low == "false" {
			return ""
		}
		if isExecFile(env) {
			return env
		}
		if p, err := exec.LookPath(env); err == nil && isExecFile(p) {
			return p
		}
		return ""
	}
	if p, err := exec.LookPath(binName); err == nil && isExecFile(p) {
		return p
	}
	return ""
}

// NativeBuildOptions configures multi-platform, multi-toolchain native compilation.
type NativeBuildOptions struct {
	Platform   Platform
	Compiler   CompilerKind
	OptLevel   string
	OutputPath string
	EmitFacts  bool
	Static     bool
	EmitOpts   *Options
}

// NativeBuildResult summarizes a compiled native executable across any supported toolchain.
type NativeBuildResult struct {
	Platform      Platform
	Compiler      CompilerKind
	ToolchainPath string
	OutputPath    string
	CSource       []byte
	SizeBytes     int64
	SHA256        string
	Duration      time.Duration
	ZeroAlloc     bool
	FactsJSON     []byte
}

// BuildNative emits portable C23 for mod and compiles it to a native executable for
// opts.Platform using the requested or auto-selected toolchain (ftlc, zig cc, clang, gcc).
func BuildNative(ctx context.Context, mod *ir.Module, opts NativeBuildOptions) (*NativeBuildResult, error) {
	if mod == nil {
		return nil, fmt.Errorf("emit/c23: nil module")
	}
	if strings.TrimSpace(opts.OutputPath) == "" {
		return nil, fmt.Errorf("emit/c23: NativeBuildOptions.OutputPath is required")
	}
	plat := opts.Platform
	if plat.OS == "" || plat.Arch == "" {
		plat = HostPlatform()
	}
	if _, err := ParsePlatform(plat.String()); err != nil {
		return nil, err
	}

	emitOpts := DefaultOptions()
	if opts.EmitOpts != nil {
		emitOpts = *opts.EmitOpts
	}
	emitted, err := Emit(mod, emitOpts)
	if err != nil {
		return nil, err
	}

	kind, toolPath, err := selectToolchain(plat, opts.Compiler)
	if err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "kuda-native-*")
	if err != nil {
		return nil, fmt.Errorf("emit/c23: create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	cPath := filepath.Join(tmpDir, "module.c")
	if err := os.WriteFile(cPath, []byte(emitted.Source), 0o644); err != nil {
		return nil, fmt.Errorf("emit/c23: write c source: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(opts.OutputPath), 0o755); err != nil {
		return nil, fmt.Errorf("emit/c23: mkdir output: %w", err)
	}

	optFlag := normalizeOptFlag(opts.OptLevel, kind)
	needConc := strings.Contains(emitted.Source, "KUDA_NEED_CONCURRENCY")
	needOSIO := strings.Contains(emitted.Source, "KD_NEED_OS_IO")
	needBudget := strings.Contains(emitted.Source, "KD_NEED_BUDGET")
	factsPath := filepath.Join(tmpDir, "module.facts.json")

	var args []string
	switch kind {
	case CompilerFTLC:
		args = []string{"-std=gnu23", optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror"}
		if opts.EmitFacts {
			args = append(args, "--facts="+factsPath)
		}
		args = append(args, cPath, "-o", opts.OutputPath)

	case CompilerZig:
		target, err := zigTargetTriple(plat)
		if err != nil {
			return nil, err
		}
		args = []string{"cc", "-target", target, "-std=gnu23", optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror"}
		if plat.OS == "linux" {
			args = append(args, "-static")
		}
		if plat.OS == "windows" {
			args = append(args, "-Wl,--nxcompat", "-Wl,--dynamicbase")
		}
		args = append(args, cPath, "-o", opts.OutputPath)
		if plat.OS == "linux" || plat.OS == "darwin" {
			args = append(args, "-lm")
			if needConc && plat.OS == "linux" {
				args = append(args, "-lpthread")
			}
		} else if plat.OS == "windows" {
			if needOSIO {
				args = append(args, "-ladvapi32")
			}
			if needBudget {
				args = append(args, "-lpsapi")
			}
		}

	case CompilerClang:
		args = []string{"-std=gnu23", optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror"}
		if opts.Static && plat.OS == "linux" {
			args = append(args, "-static")
		}
		args = append(args, cPath, "-o", opts.OutputPath)
		if plat.OS != "windows" {
			args = append(args, "-lm")
			if needConc && plat.OS == "linux" {
				args = append(args, "-lpthread")
			}
		} else if needOSIO {
			args = append(args, "-ladvapi32")
		}

	case CompilerGCC:
		stdFlag := gccStdFlag(ctx, toolPath)
		args = []string{stdFlag, optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror"}
		if opts.Static && plat.OS == "linux" {
			args = append(args, "-static")
		}
		args = append(args, cPath, "-o", opts.OutputPath)
		if plat.OS != "windows" {
			args = append(args, "-lm")
			if needConc && plat.OS == "linux" {
				args = append(args, "-lpthread")
			}
		} else if needOSIO {
			args = append(args, "-ladvapi32")
		}
	default:
		return nil, fmt.Errorf("emit/c23: unsupported compiler %q", kind)
	}

	if emitOpts.Debug {
		args = append(args, "-g")
	}
	t0 := time.Now()
	cmd := exec.CommandContext(ctx, toolPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		combined := strings.TrimSpace(string(append(outBuf.Bytes(), errBuf.Bytes()...)))
		return nil, fmt.Errorf("emit/c23: %s (%s) failed for %s: %w\n%s", kind, toolPath, plat, err, combined)
	}
	dur := time.Since(t0)

	binBytes, err := os.ReadFile(opts.OutputPath)
	if err != nil {
		return nil, fmt.Errorf("emit/c23: read built binary: %w", err)
	}
	sum := sha256.Sum256(binBytes)

	res := &NativeBuildResult{
		Platform:      plat,
		Compiler:      kind,
		ToolchainPath: toolPath,
		OutputPath:    opts.OutputPath,
		CSource:       []byte(emitted.Source),
		SizeBytes:     int64(len(binBytes)),
		SHA256:        hex.EncodeToString(sum[:]),
		Duration:      dur,
	}

	if kind == CompilerFTLC && opts.EmitFacts {
		if factsRaw, ferr := os.ReadFile(factsPath); ferr == nil {
			res.FactsJSON = factsRaw
			if _, allZero, _, perr := ParseFTLCFactsDetailed(factsRaw); perr == nil {
				res.ZeroAlloc = allZero
			}
		}
	}
	return res, nil
}

func selectToolchain(plat Platform, want CompilerKind) (CompilerKind, string, error) {
	info := DetectToolchains()
	host := HostPlatform()
	if want == "" {
		want = CompilerAuto
	}

	if want != CompilerAuto {
		switch want {
		case CompilerFTLC:
			if plat.OS != "linux" || plat.Arch != "amd64" {
				return "", "", fmt.Errorf("emit/c23: ftlc only targets linux/amd64 (got %s)", plat)
			}
			if info.FTLC == "" {
				return "", "", ErrFTLCNotFound
			}
			return CompilerFTLC, info.FTLC, nil
		case CompilerZig:
			if info.Zig == "" {
				return "", "", fmt.Errorf("emit/c23: zig compiler not found in PATH or $ZIG")
			}
			return CompilerZig, info.Zig, nil
		case CompilerClang:
			if info.Clang == "" {
				return "", "", fmt.Errorf("emit/c23: clang compiler not found")
			}
			return CompilerClang, info.Clang, nil
		case CompilerGCC:
			if plat.OS == "linux" && plat.Arch == "arm64" && host != plat {
				if p, err := exec.LookPath("aarch64-linux-gnu-gcc"); err == nil && isExecFile(p) {
					return CompilerGCC, p, nil
				}
			}
			if plat.OS == "windows" && plat.Arch == "amd64" && host != plat {
				if p, err := exec.LookPath("x86_64-w64-mingw32-gcc"); err == nil && isExecFile(p) {
					return CompilerGCC, p, nil
				}
			}
			if plat.OS == "windows" && plat.Arch == "arm64" && host != plat {
				if p, err := exec.LookPath("aarch64-w64-mingw32-gcc"); err == nil && isExecFile(p) {
					return CompilerGCC, p, nil
				}
			}
			if info.GCC == "" {
				return "", "", fmt.Errorf("emit/c23: gcc compiler not found")
			}
			return CompilerGCC, info.GCC, nil
		default:
			return "", "", fmt.Errorf("emit/c23: unknown compiler kind %q", want)
		}
	}

	switch plat.OS {
	case "linux":
		if plat.Arch == "amd64" {
			if info.FTLC != "" {
				return CompilerFTLC, info.FTLC, nil
			}
			if info.Zig != "" {
				return CompilerZig, info.Zig, nil
			}
			if info.Clang != "" && host == plat {
				return CompilerClang, info.Clang, nil
			}
			if info.GCC != "" && host == plat {
				return CompilerGCC, info.GCC, nil
			}
		} else if plat.Arch == "arm64" {
			if info.Zig != "" {
				return CompilerZig, info.Zig, nil
			}
			if p, err := exec.LookPath("aarch64-linux-gnu-gcc"); err == nil && isExecFile(p) {
				return CompilerGCC, p, nil
			}
			if host == plat {
				if info.Clang != "" {
					return CompilerClang, info.Clang, nil
				}
				if info.GCC != "" {
					return CompilerGCC, info.GCC, nil
				}
			}
		}
	case "darwin":
		if info.Zig != "" {
			return CompilerZig, info.Zig, nil
		}
		if host.OS == "darwin" && info.Clang != "" {
			return CompilerClang, info.Clang, nil
		}
	case "windows":
		if info.Zig != "" {
			return CompilerZig, info.Zig, nil
		}
		if plat.Arch == "amd64" {
			if p, err := exec.LookPath("x86_64-w64-mingw32-gcc"); err == nil && isExecFile(p) {
				return CompilerGCC, p, nil
			}
		} else if plat.Arch == "arm64" {
			if p, err := exec.LookPath("aarch64-w64-mingw32-gcc"); err == nil && isExecFile(p) {
				return CompilerGCC, p, nil
			}
		}
	}
	return "", "", fmt.Errorf("emit/c23: no available C23 toolchain for %s", plat)
}

func zigTargetTriple(plat Platform) (string, error) {
	switch plat.String() {
	case "linux/amd64":
		return "x86_64-linux-musl", nil
	case "linux/arm64":
		return "aarch64-linux-musl", nil
	case "darwin/arm64":
		return "aarch64-macos", nil
	case "darwin/amd64":
		return "x86_64-macos", nil
	case "windows/amd64":
		return "x86_64-windows-gnu", nil
	case "windows/arm64":
		return "aarch64-windows-gnu", nil
	default:
		return "", fmt.Errorf("emit/c23: unsupported zig target platform %s", plat)
	}
}

func normalizeOptFlag(opt string, kind CompilerKind) string {
	s := strings.TrimSpace(opt)
	if s == "" {
		if kind == CompilerFTLC {
			return "-O3"
		}
		return "-O2"
	}
	if !strings.HasPrefix(s, "-") {
		s = "-" + s
	}
	return s
}

func gccStdFlag(ctx context.Context, gccPath string) string {
	out, err := exec.CommandContext(ctx, gccPath, "-dumpversion").Output()
	if err == nil {
		ver := strings.TrimSpace(string(out))
		majorStr, _, _ := strings.Cut(ver, ".")
		if major, perr := strconv.Atoi(majorStr); perr == nil && major > 0 && major < 14 {
			return "-std=gnu2x"
		}
	}
	return "-std=gnu23"
}
