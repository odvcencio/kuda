package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/odvcencio/kuda/pkg"
)

func cmdLock(args []string) error {
	target := "."
	if len(args) > 0 {
		target = args[0]
	}

	proj, err := pkg.LoadProject(target)
	if err != nil {
		return fmt.Errorf("load project %s: %w", target, err)
	}
	lock, err := pkg.GenerateLockfile(proj)
	if err != nil {
		return fmt.Errorf("generate lockfile: %w", err)
	}
	outDir := target
	if info, serr := os.Stat(target); serr == nil && !info.IsDir() {
		outDir = filepath.Dir(target)
	}
	lockPath := filepath.Join(outDir, pkg.DefaultLockFile)
	if err := pkg.WriteLockfile(lockPath, lock); err != nil {
		return fmt.Errorf("write %s: %w", lockPath, err)
	}
	fmt.Printf("locked %s (packages=%d stdlib_digest=%s compiler=%s)\n",
		lockPath, len(lock.Packages), shortHash(lock.StdlibDigest), lock.CompilerVersion)
	return nil
}
