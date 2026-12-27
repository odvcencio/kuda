package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/k8s"
	"github.com/odvcencio/kuda/pkg"
)

type k8sEmitJSON struct {
	SHA256        string            `json:"sha256"`
	Resources     []string          `json:"resources"`
	PolicySummary k8s.PolicySummary `json:"policy_summary"`
	YAML          string            `json:"yaml"`
}

func cmdK8s(args []string) (int, error) {
	if len(args) == 0 {
		return 2, fmt.Errorf("usage: kuda k8s emit [flags] <file.kd|dir>")
	}
	sub := args[0]
	switch sub {
	case "emit":
		return cmdK8sEmit(args[1:])
	default:
		return 2, fmt.Errorf("unknown k8s subcommand %q (expected emit)", sub)
	}
}

func cmdK8sEmit(args []string) (int, error) {
	fs := flag.NewFlagSet("k8s emit", flag.ContinueOnError)
	name := fs.String("name", "", "Kubernetes resource name override")
	namespace := fs.String("namespace", "default", "Kubernetes namespace")
	image := fs.String("image", "", "container image reference")
	runtimeClass := fs.String("runtime", "", "optional runtimeClassName (e.g. cells)")
	replicas := fs.Int("replicas", 1, "replica count")
	cellPool := fs.Bool("cellpool", false, "emit CellPool CRD (cells.m31labs.dev/v1alpha1) instead of Deployment")
	exposePort := fs.Int("port", 0, "optional container/Service port to expose")
	allowUnsafe := fs.Bool("allow-unsafe", false, "allow /unsafe/* capability rows in emitted manifest")
	outPath := fs.String("out", "", "optional output file path (defaults to stdout)")
	asJSON := fs.Bool("json", false, "emit structured JSON containing sha256, resources, policy_summary, and yaml")
	noCache := fs.Bool("no-cache", false, "disable .kuda/cache/ incremental build cache")
	locked := fs.Bool("locked", false, "fail closed unless kuda.lock matches project sources")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	if len(pos) < 1 {
		return 2, fmt.Errorf("missing input <file.kd|dir>")
	}
	inPath := pos[0]

	mod, stem, err := loadCompileSingleOrProject(inPath, ir.TargetC23, *noCache, *locked)
	if err != nil {
		return 1, err
	}
	rec := ir.BuildReceipt(mod, "bin")

	// Read kuda.lock when present beside the target project or file.
	lockDir := inPath
	if info, serr := os.Stat(inPath); serr == nil && !info.IsDir() {
		lockDir = filepath.Dir(inPath)
	}
	var lock *pkg.Lockfile
	lockPath := filepath.Join(lockDir, pkg.DefaultLockFile)
	if _, serr := os.Stat(lockPath); serr == nil {
		lock, err = pkg.ReadLockfile(lockPath)
		if err != nil {
			return 1, fmt.Errorf("read %s: %w", lockPath, err)
		}
	}

	opts := k8s.Options{
		Name:         *name,
		Namespace:    *namespace,
		Image:        *image,
		RuntimeClass: *runtimeClass,
		Replicas:     *replicas,
		EmitCellPool: *cellPool,
		ExposePort:   *exposePort,
		AllowUnsafe:  *allowUnsafe,
	}
	if opts.Name == "" {
		opts.Name = stem
	}
	bundle, err := k8s.EmitFromModule(mod, rec, lock, opts)
	if err != nil {
		return 1, err
	}

	var outBytes []byte
	if *asJSON {
		outBytes, err = json.MarshalIndent(k8sEmitJSON{
			SHA256:        bundle.SHA256,
			Resources:     bundle.Resources,
			PolicySummary: bundle.PolicySummary,
			YAML:          string(bundle.YAML),
		}, "", "  ")
		if err != nil {
			return 1, fmt.Errorf("marshal k8s emit JSON: %w", err)
		}
		outBytes = append(outBytes, '\n')
	} else {
		outBytes = bundle.YAML
	}

	if *outPath != "" {
		if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
			return 1, fmt.Errorf("mkdir %s: %w", filepath.Dir(*outPath), err)
		}
		if err := os.WriteFile(*outPath, outBytes, 0o644); err != nil {
			return 1, fmt.Errorf("write %s: %w", *outPath, err)
		}
		return 0, nil
	}
	_, err = os.Stdout.Write(outBytes)
	if err != nil {
		return 1, err
	}
	return 0, nil
}
