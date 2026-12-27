package pkg

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ModuleVersion identifies one concrete module path and semantic version.
type ModuleVersion struct {
	Path    string
	Version string
}

// ModuleReq records a single directed version requirement (From requires Require).
type ModuleReq struct {
	From    ModuleVersion
	Require ModuleVersion
}

type semver struct {
	major int
	minor int
	patch int
	pre   string
}

func parseSemver(raw string) (semver, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return semver{}, fmt.Errorf("empty version string")
	}
	s = strings.TrimPrefix(s, "v")
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	core, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return semver{}, fmt.Errorf("invalid semver %q", raw)
	}
	nums := [3]int{}
	for i, p := range parts {
		if p == "" {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, fmt.Errorf("invalid semver %q", raw)
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2], pre: pre}, nil
}

// CompareSemver compares two semantic version strings (-1, 0, +1).
func CompareSemver(a, b string) (int, error) {
	sa, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	sb, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	if sa.major != sb.major {
		return cmpInt(sa.major, sb.major), nil
	}
	if sa.minor != sb.minor {
		return cmpInt(sa.minor, sb.minor), nil
	}
	if sa.patch != sb.patch {
		return cmpInt(sa.patch, sb.patch), nil
	}
	// Release versions sort higher than pre-release versions.
	if sa.pre == sb.pre {
		return 0, nil
	}
	if sa.pre == "" {
		return 1, nil
	}
	if sb.pre == "" {
		return -1, nil
	}
	if sa.pre < sb.pre {
		return -1, nil
	}
	return 1, nil
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// SelectMVS performs deterministic Go-style Minimal Version Selection over reqs,
// selecting the highest explicitly required version for each module path with
// zero backtracking and zero SAT solver surprises.
func SelectMVS(reqs []ModuleReq) ([]ModuleVersion, error) {
	selected := make(map[string]string)

	update := func(mv ModuleVersion) error {
		if mv.Path == "" {
			return nil
		}
		if mv.Version == "" {
			return fmt.Errorf("module %q missing version", mv.Path)
		}
		if _, err := parseSemver(mv.Version); err != nil {
			return fmt.Errorf("module %q: %w", mv.Path, err)
		}
		cur, exists := selected[mv.Path]
		if !exists {
			selected[mv.Path] = mv.Version
			return nil
		}
		cmp, err := CompareSemver(mv.Version, cur)
		if err != nil {
			return err
		}
		if cmp > 0 {
			selected[mv.Path] = mv.Version
		}
		return nil
	}

	for _, r := range reqs {
		if err := update(r.From); err != nil {
			return nil, err
		}
		if err := update(r.Require); err != nil {
			return nil, err
		}
	}

	paths := make([]string, 0, len(selected))
	for p := range selected {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	out := make([]ModuleVersion, len(paths))
	for i, p := range paths {
		out[i] = ModuleVersion{Path: p, Version: selected[p]}
	}
	return out, nil
}

// ModCacheDir returns the content-addressed, deduplicated module store directory
// for a SHA-256 Merkle root digest (zero duplicate node_modules trees).
func ModCacheDir(cacheRoot, merkleHex string) (string, error) {
	h := strings.ToLower(strings.TrimSpace(merkleHex))
	h = strings.TrimPrefix(h, "sha256:")
	if len(h) != 64 {
		return "", fmt.Errorf("invalid merkle digest %q (expected 64 hex chars)", merkleHex)
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
		if !isHex {
			return "", fmt.Errorf("invalid hex character in merkle digest %q", merkleHex)
		}
	}
	return filepath.Join(cacheRoot, "sha256", h[:2], h), nil
}
