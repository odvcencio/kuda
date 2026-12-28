package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/odvcencio/kuda/attest"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

type nativeOptions struct {
	platform, output, receipt string
	attest, noCache, locked   bool
	prep                      emitPrepOptions
}

// A request for direct compilation never silently falls back to C23.
func nativeFlags(fs *flag.FlagSet) error {
	var err error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "target", "cc", "o", "platform", "receipt", "attest", "no-cache", "locked", "mir-opt", "no-mir-opt", "opt-dce", "proof-opt":
		default:
			if err == nil {
				err = fmt.Errorf("--target=native does not support --%s", f.Name)
			}
		}
	})
	return err
}

func nativeTargets(list string) ([]native.Target, error) {
	list = strings.TrimSpace(list)
	if list == "all" {
		return native.Targets(), nil
	}
	var out []native.Target
	seen := map[native.Target]bool{}
	for _, name := range strings.Split(list, ",") {
		if list != "" && strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("empty native platform")
		}
		target, err := native.ParseTarget(name)
		if err != nil {
			return nil, err
		}
		if seen[target] {
			return nil, fmt.Errorf("duplicate native platform %s", target)
		}
		seen[target] = true
		out = append(out, target)
	}
	return out, nil
}

type nativeModule struct {
	input, stem string
	src         []byte
	project     *pkg.Project
	mod         *ir.Module
}

func loadNative(path string, opts nativeOptions) (nativeModule, error) {
	unit := nativeModule{input: path, stem: defaultStem(path)}
	var err error
	if isKudaProject(path) {
		unit.mod, unit.project, err = compileProjectTargetLocked(path, ir.TargetNative, opts.noCache, opts.locked)
		if err == nil {
			p := unit.project
			unit.stem = p.Manifest.Package.Name
			if p.EntryPackage != "" && p.EntryPackage != unit.stem && p.EntryDir != "" {
				unit.stem = filepath.Base(p.EntryDir)
			}
		}
	} else {
		if path == "-" {
			unit.src, err = io.ReadAll(os.Stdin)
			unit.input, unit.stem = "<stdin>", "main"
		} else {
			unit.src, err = os.ReadFile(path)
		}
		if err == nil {
			unit.mod, err = compileScriptModule(unit.input, normalizeScriptSource(unit.src), ir.TargetNative)
		}
	}
	return unit, err
}

func auditedNative(mod *ir.Module, t native.Target) (*native.Result, error) {
	result, err := native.Emit(mod, t)
	if err != nil {
		return nil, err
	}
	audit, err := attest.AuditBinaryAuto(result.Image)
	if err != nil {
		return nil, fmt.Errorf("audit native %s: %w", t, err)
	}
	if !audit.OK {
		return nil, fmt.Errorf("audit native %s failed: %v", t, audit.Findings)
	}
	return result, nil
}

func buildNative(input string, opts nativeOptions) error {
	targets, err := nativeTargets(opts.platform)
	if err != nil {
		return err
	}
	var modules []nativeModule
	workspace := isWorkspaceProject(input)
	if opts.receipt != "" && (workspace || len(targets) != 1) {
		return fmt.Errorf("--receipt requires a single native output")
	}
	if workspace {
		if opts.output == "" {
			return fmt.Errorf("native workspace builds need -o <output directory>")
		}
		ws, err := pkg.CompileWorkspace(input, pkg.Options{Target: ir.TargetNative, PtrSize: 8, DisableCache: opts.noCache, EnforceCapabilities: true, Locked: opts.locked})
		if err != nil {
			return err
		}
		for _, name := range ws.Order {
			mod := ws.Modules[name]
			if mod.FuncByName("main") == nil {
				continue
			}
			modules = append(modules, nativeModule{input: input, stem: name, project: ws.Workspace.MemberByName[name], mod: mod})
		}
		if len(modules) == 0 {
			return fmt.Errorf("native workspace has no executable members")
		}
		if err := os.MkdirAll(opts.output, 0755); err != nil {
			return err
		}
	} else {
		unit, err := loadNative(input, opts)
		if err != nil {
			return err
		}
		modules = append(modules, unit)
	}

	type artifact struct {
		target        native.Target
		unit          nativeModule
		file, receipt string
		result        *native.Result
	}
	var outputs []artifact
	var names nativePaths
	if info, err := os.Stat(input); err == nil && info.Mode().IsRegular() {
		names = append(names, nativePath{input, info})
	}
	// Resolve all names and lower every requested platform before replacing
	// files, so an unsupported feature cannot leave a partial matrix.
	for _, unit := range modules {
		prep, err := prepareModuleForEmit(unit.mod, opts.prep)
		if err != nil {
			return err
		}
		if prep.Summary != "" {
			fmt.Println(prep.Summary)
		}
		for _, t := range targets {
			file := formatPlatformOutputPath(opts.output, unit.stem, t.OS, t.Arch, t.ExeSuffix(), len(targets) > 1)
			if len(targets) == 1 && opts.output != "" {
				if info, e := os.Stat(opts.output); (e == nil && info.IsDir()) || strings.HasSuffix(opts.output, "/") {
					file = filepath.Join(opts.output, unit.stem+t.ExeSuffix())
				}
			}
			receipt := opts.receipt
			if receipt == "" {
				receipt = file + ".kdreceipt.json"
			}
			paths := []string{file, receipt}
			if opts.attest {
				paths = append(paths, file+".slsa.json", file+".cdx.json")
			}
			for _, path := range paths {
				if err := names.add(path); err != nil {
					return err
				}
			}
			result, err := auditedNative(unit.mod, t)
			if err != nil {
				return err
			}
			if proof := prep.ProofOpt; proof != nil && proof.Receipt != nil {
				result.Receipt.GuardsElided = proof.Receipt.GuardsElided
				result.Receipt.ProofElisions = proof.Receipt.ProofElisions
			}
			outputs = append(outputs, artifact{t, unit, file, receipt, result})
		}
	}
	sumsFile := filepath.Join(filepath.Dir(outputs[0].file), "SHA256SUMS")
	if len(outputs) > 1 {
		if err := names.add(sumsFile); err != nil {
			return err
		}
	}
	var sums strings.Builder
	for _, out := range outputs {
		img := out.result.Image
		receipt := out.result.Receipt
		raw, err := receipt.MarshalJSONIndent()
		if err != nil {
			return err
		}
		if err := writeNative(out.file, img, 0755); err != nil {
			return err
		}
		if err := writeNative(out.receipt, raw, 0644); err != nil {
			return err
		}
		if opts.attest {
			meta := attestMeta{Platform: out.target.String(), Toolchain: "kuda-native", TargetRuntime: "direct"}
			if _, _, err := emitAttestationFilesWithMeta(out.file, img, "native", out.unit.mod, receipt, false, out.unit.input, out.unit.src, out.unit.project, meta); err != nil {
				return err
			}
		}
		fmt.Fprintf(&sums, "%s  %s\n", receipt.ImageSHA256, filepath.Base(out.file))
		fmt.Printf("built %s (target=native platform=%s size=%d B receipt=%s)\n", out.file, out.target, len(img), out.receipt)
	}
	if len(outputs) > 1 {
		return writeNative(sumsFile, []byte(sums.String()), 0644)
	}
	return nil
}

func writeNative(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return atomicOutputMode(path, mode, func(w io.Writer) error { _, err := w.Write(data); return err })
}

func runNative(input string, args []string, opts nativeOptions) (int, error) {
	t, err := native.ParseTarget("")
	if err != nil {
		return 1, err
	}
	unit, err := loadNative(input, opts)
	if err != nil {
		return 1, err
	}
	if _, err := prepareModuleForEmit(unit.mod, opts.prep); err != nil {
		return 1, err
	}
	result, err := auditedNative(unit.mod, t)
	if err != nil {
		return 1, err
	}
	dir, err := os.MkdirTemp("", "kuda-native-*")
	if err != nil {
		return 1, err
	}
	defer os.RemoveAll(dir)
	bin := filepath.Join(dir, "main"+t.ExeSuffix())
	if err := os.WriteFile(bin, result.Image, 0700); err != nil {
		return 1, err
	}
	// A native program may be a long-running service. Keep control of the
	// child so cancellation also releases the temporary executable.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return execCachedScriptBinary(ctx, bin, args)
}

// Preflight the image, receipts, provenance and manifest together. Reject
// symlinks, aliases and source paths before touching an existing output.
type nativePaths []nativePath

type nativePath struct {
	path string
	info os.FileInfo
}

func (paths *nativePaths) add(name string) error {
	base := filepath.Base(name)
	switch strings.ToLower(base) {
	case "kuda.toml", "kuda.lock":
		return fmt.Errorf("refusing to overwrite project metadata %s", name)
	}
	if ext := strings.ToLower(filepath.Ext(base)); ext == ".kd" || ext == ".kdm" || strings.ContainsAny(base, "\r\n\\") {
		return fmt.Errorf("invalid native output %s", name)
	}
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	path, err := filepath.Abs(filepath.Join(dir, base))
	if err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("native output %s must be a regular file", name)
	}
	for _, prev := range *paths {
		if path == prev.path || info != nil && prev.info != nil && os.SameFile(info, prev.info) {
			return fmt.Errorf("native outputs collide at %s", name)
		}
	}
	*paths = append(*paths, nativePath{path, info})
	return nil
}
