package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/cells"
	"github.com/odvcencio/cells/dataplane"
	"github.com/odvcencio/cells/seccomp"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/x"
)

type doctorCheck struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Version string `json:"version,omitempty"`
	Path    string `json:"path,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type doctorReport struct {
	KudaVersion    string        `json:"kuda_version"`
	GOOS           string        `json:"goos"`
	GOARCH         string        `json:"goarch"`
	DefaultRuntime string        `json:"default_runtime"`
	Checks         []doctorCheck `json:"checks"`
}

func cmdDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output doctor report as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rep := collectDoctorReport(ctx)

	if *asJSON {
		raw, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}

	fmt.Printf("kuda doctor (kuda %s, %s/%s, default_runtime=%s)\n", rep.KudaVersion, rep.GOOS, rep.GOARCH, rep.DefaultRuntime)
	for _, c := range rep.Checks {
		status := "OK  "
		if !c.OK {
			status = "MISS"
		}
		parts := []string{}
		if c.Version != "" {
			parts = append(parts, c.Version)
		}
		if c.Path != "" {
			parts = append(parts, c.Path)
		}
		if c.Detail != "" {
			parts = append(parts, c.Detail)
		}
		fmt.Printf("  [%s] %-10s %s\n", status, c.Name, strings.Join(parts, " | "))
	}
	return nil
}

func collectDoctorReport(ctx context.Context) doctorReport {
	var checks []doctorCheck

	// 1. Go toolchain
	goPath, err := exec.LookPath("go")
	if err != nil {
		checks = append(checks, doctorCheck{Name: "go", OK: false, Detail: err.Error()})
	} else {
		ver := runOneLine(ctx, goPath, "version")
		checks = append(checks, doctorCheck{Name: "go", OK: true, Path: goPath, Version: ver})
	}

	// 2. Native C23 cross-compilers (ftlc, zig cc, clang, gcc)
	tc := c23.DetectToolchains()
	if tc.FTLC == "" {
		checks = append(checks, doctorCheck{Name: "ftlc", OK: false, Detail: c23.ErrFTLCNotFound.Error()})
	} else {
		ver := runOneLine(ctx, tc.FTLC, "--version")
		checks = append(checks, doctorCheck{Name: "ftlc", OK: true, Path: tc.FTLC, Version: ver, Detail: "targets=linux/amd64"})
	}
	if tc.Zig == "" {
		checks = append(checks, doctorCheck{Name: "zig", OK: false, Detail: "not found in ZIG or PATH (optional: 6-platform native cross-compile)"})
	} else {
		ver := runOneLine(ctx, tc.Zig, "version")
		checks = append(checks, doctorCheck{Name: "zig", OK: true, Path: tc.Zig, Version: "zig " + ver, Detail: "targets=linux/amd64,linux/arm64,darwin/arm64,darwin/amd64,windows/amd64,windows/arm64"})
	}
	if tc.Clang == "" {
		checks = append(checks, doctorCheck{Name: "clang", OK: false, Detail: "not found in PATH"})
	} else {
		ver := runOneLine(ctx, tc.Clang, "--version")
		checks = append(checks, doctorCheck{Name: "clang", OK: true, Path: tc.Clang, Version: ver})
	}
	if tc.GCC == "" {
		checks = append(checks, doctorCheck{Name: "gcc", OK: false, Detail: "not found in PATH"})
	} else {
		ver := runOneLine(ctx, tc.GCC, "--version")
		checks = append(checks, doctorCheck{Name: "gcc", OK: true, Path: tc.GCC, Version: ver})
	}

	// 3. cells sandbox runtime (Tier-1, Landlock, overlayfs, Seccomp, dataplane)
	checks = append(checks, probeCellsDoctor(ctx))

	// 4. Vulkan / SPIR-V stack
	checks = append(checks, probeVulkanDoctor())

	// 5. naga (WGSL validator)
	checks = append(checks, probeOptionalBin(ctx, "naga", "--version",
		filepath.Join(userHomeDir(), ".cargo", "bin", "naga")))

	// 6. Node.js (WASM32 / JS execution)
	checks = append(checks, probeNodeDoctor(ctx))

	// 7. Hyphae knowledge tool
	checks = append(checks, probeOptionalBin(ctx, "hypha", "--version",
		filepath.Join(userHomeDir(), ".local", "bin", "hypha")))

	// 8. Default execution runtime & 3-way DDC readiness (ftlc, gcc, clang + scripts/bootstrap_zero_go.sh)
	defaultRuntime := "pthread"
	runtimeDetail := "default_runtime=pthread (--runtime=fibers opt-in)"
	if c23.DefaultOptions().UseFibers {
		defaultRuntime = "fibers"
		runtimeDetail = "default_runtime=fibers (M:N work-stealing; --runtime=pthread opt-in)"
	}
	checks = append(checks, doctorCheck{
		Name:    "runtime",
		OK:      true,
		Version: defaultRuntime,
		Detail:  runtimeDetail,
	})
	checks = append(checks, probeDDCDoctor(tc))

	// 9. Verify both embedded Kuda libraries.
	checks = append(checks,
		probeEmbeddedLibrary("stdlib", stdlib.Modules(), stdlib.Source),
		probeEmbeddedLibrary("x", x.Modules(), x.Source),
	)

	return doctorReport{
		KudaVersion:    kudaVersion,
		GOOS:           runtime.GOOS,
		GOARCH:         runtime.GOARCH,
		DefaultRuntime: defaultRuntime,
		Checks:         checks,
	}
}

func probeEmbeddedLibrary(name string, modules []string, source func(string) ([]byte, bool)) doctorCheck {
	check := doctorCheck{
		Name:    name,
		OK:      len(modules) > 0,
		Version: fmt.Sprintf("%d modules", len(modules)),
		Detail:  strings.Join(modules, ", "),
	}
	for _, module := range modules {
		if src, ok := source(module); !ok || len(src) == 0 {
			check.OK = false
			check.Detail = "missing source for " + module
			break
		}
	}
	return check
}

func runOneLine(ctx context.Context, bin string, args ...string) string {
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[0])
}

func userHomeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func probeNodeDoctor(ctx context.Context) doctorCheck {
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return doctorCheck{Name: "node", OK: true, Path: p, Version: runOneLine(ctx, p, "--version")}
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return doctorCheck{Name: "node", OK: true, Path: p, Version: runOneLine(ctx, p, "--version")}
	}
	if home := userHomeDir(); home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return doctorCheck{Name: "node", OK: true, Path: cand, Version: runOneLine(ctx, cand, "--version")}
			}
		}
	}
	return doctorCheck{Name: "node", OK: false, Detail: "not found in KUDA_NODE, NODE, PATH, or ~/.nvm"}
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

func probeOptionalBin(ctx context.Context, name, verFlag, fallback string) doctorCheck {
	p, err := exec.LookPath(name)
	if err != nil && fallback != "" {
		if st, serr := os.Stat(fallback); serr == nil && !st.IsDir() {
			p = fallback
			err = nil
		}
	}
	if err != nil {
		return doctorCheck{Name: name, OK: false, Detail: "not found in PATH"}
	}
	return doctorCheck{Name: name, OK: true, Path: p, Version: runOneLine(ctx, p, verFlag)}
}

func probeCellsDoctor(ctx context.Context) doctorCheck {
	tmp, err := os.MkdirTemp("", "kuda-doctor-cells-*")
	if err != nil {
		return doctorCheck{Name: "cells", OK: false, Detail: err.Error()}
	}
	defer os.RemoveAll(tmp)

	ws := filepath.Join(tmp, "ws")
	st := filepath.Join(tmp, "state")
	ca := filepath.Join(tmp, "cache")
	for _, d := range []string{ws, st, ca} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return doctorCheck{Name: "cells", OK: false, Detail: err.Error()}
		}
	}
	rt, err := cells.New(cells.WithWorkDir(ws), cells.WithStateDir(st), cells.WithCacheDir(ca))
	if err != nil {
		return doctorCheck{Name: "cells", OK: false, Detail: err.Error()}
	}
	defer rt.Close()

	caps, err := rt.Probe(ctx)
	if err != nil {
		return doctorCheck{Name: "cells", OK: false, Detail: err.Error()}
	}
	insns, _ := seccomp.BuildFilterX86_64(seccomp.DefaultHardenedPolicy(seccomp.NetNone))
	dpDetail := "go-fallback"
	if dataplane.Supported() {
		dpDetail = "ftlc-dataplane"
	}
	detail := fmt.Sprintf("backend=%s max_tier=%d landlock=abi%d overlayfs=%v seccomp_insns=%d dataplane=%s",
		caps.Backend, caps.MaxTier, caps.LandlockABI, caps.OverlayFS, len(insns), dpDetail)
	return doctorCheck{Name: "cells", OK: caps.MaxTier >= uint8(cells.TierHardened), Detail: detail}
}

func probeDDCDoctor(tc c23.ToolchainInfo) doctorCheck {
	var found, missing []string
	if tc.FTLC != "" {
		found = append(found, "ftlc")
	} else {
		missing = append(missing, "ftlc")
	}
	if tc.GCC != "" {
		found = append(found, "gcc")
	} else {
		missing = append(missing, "gcc")
	}
	if tc.Clang != "" {
		found = append(found, "clang")
	} else {
		missing = append(missing, "clang")
	}
	scriptPath := findBootstrapScript()
	details := []string{
		fmt.Sprintf("compilers=%d/3", len(found)),
	}
	if len(found) > 0 {
		details = append(details, "present="+strings.Join(found, ","))
	}
	if len(missing) > 0 {
		details = append(details, "missing="+strings.Join(missing, ","))
	}
	if scriptPath != "" {
		details = append(details, "script=scripts/bootstrap_zero_go.sh")
	} else {
		details = append(details, "script=not-found-in-tree")
	}
	return doctorCheck{
		Name:    "ddc",
		OK:      len(found) == 3 && scriptPath != "",
		Version: fmt.Sprintf("%d/3 compilers", len(found)),
		Path:    scriptPath,
		Detail:  strings.Join(details, " | "),
	}
}

func findBootstrapScript() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		cand := filepath.Join(dir, "scripts", "bootstrap_zero_go.sh")
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
			return cand
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func probeVulkanDoctor() doctorCheck {
	var foundLib string
	for _, cand := range []string{
		"/usr/lib/x86_64-linux-gnu/libvulkan.so.1",
		"/usr/lib64/libvulkan.so.1",
		"/usr/lib/libvulkan.so.1",
		"/usr/local/lib/libvulkan.so.1",
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			foundLib = cand
			break
		}
	}
	glslang, _ := exec.LookPath("glslangValidator")
	spirvVal, _ := exec.LookPath("spirv-val")
	var details []string
	if foundLib != "" {
		details = append(details, "libvulkan="+foundLib)
	} else {
		details = append(details, "libvulkan=missing")
	}
	if glslang != "" {
		details = append(details, "glslangValidator=ok")
	} else {
		details = append(details, "glslangValidator=missing")
	}
	if spirvVal != "" {
		details = append(details, "spirv-val=ok")
	} else {
		details = append(details, "spirv-val=missing")
	}
	return doctorCheck{
		Name:   "vulkan",
		OK:     foundLib != "" && glslang != "" && spirvVal != "",
		Path:   foundLib,
		Detail: strings.Join(details, ", "),
	}
}
