package verify

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// MountFlag models Plan 9 `mount`/`bind` placement flags (`MREPL`, `MBEFORE`, `MAFTER`).
type MountFlag uint8

const (
	MountRepl MountFlag = iota
	MountBefore
	MountAfter
)

type nsFidKind uint8

const (
	nsFidMemFs nsFidKind = iota + 1
	nsFidClock
)

type nsFidEntry struct {
	kind     nsFidKind
	mountPfx string
	subpath  string
	fs       *FaultyMemFs
	innerFid uint32
	clock    *VirtualClock
	mode     OpenMode
	readDone bool
}

// Namespace implements a Plan 9 per-process lexical capability namespace
// (`rfork(NS_CLEAN)`, `mount`, `bind`, and 7-verb linear `Fid` routing) for
// hermetic `kuda verify` executions.
type Namespace struct {
	fsMounts    map[string]*FaultyMemFs
	clockMounts map[string]*VirtualClock
	binds       map[string]string // targetPrefix -> sourcePrefix
	fids        map[uint32]*nsFidEntry
	nextFid     uint32
}

// NewNamespace creates an empty clean Plan 9 namespace (`NS_CLEAN`).
func NewNamespace() *Namespace {
	return &Namespace{
		fsMounts:    make(map[string]*FaultyMemFs),
		clockMounts: make(map[string]*VirtualClock),
		binds:       make(map[string]string),
		fids:        make(map[uint32]*nsFidEntry),
		nextFid:     1,
	}
}

// ForkMountTable copies the namespace mount/bind table (`rfork(RFNAMEG)`),
// allowing inner `mount`/`bind` mutations without polluting the parent scope.
// If clean is true (`rfork(NS_CLEAN)`), an empty unmounted table is returned.
func (ns *Namespace) ForkMountTable(clean bool) *Namespace {
	if clean {
		return NewNamespace()
	}
	child := NewNamespace()
	for k, v := range ns.fsMounts {
		child.fsMounts[k] = v
	}
	for k, v := range ns.clockMounts {
		child.clockMounts[k] = v
	}
	for k, v := range ns.binds {
		child.binds[k] = v
	}
	return child
}

// MountMemFs mounts a synthetic `FaultyMemFs` server at mountPath (e.g. `"/fs/wal"`).
func (ns *Namespace) MountMemFs(mountPath string, fs *FaultyMemFs, _ MountFlag) {
	p := cleanAbsPath(mountPath)
	delete(ns.clockMounts, p)
	ns.fsMounts[p] = fs
}

// MountClock mounts a synthetic `VirtualClock` server at mountPath (e.g. `"/clock"`).
func (ns *Namespace) MountClock(mountPath string, clk *VirtualClock, _ MountFlag) {
	p := cleanAbsPath(mountPath)
	delete(ns.fsMounts, p)
	ns.clockMounts[p] = clk
}

// Bind aliases `targetPath` onto `sourcePath` inside the current namespace.
func (ns *Namespace) Bind(sourcePath, targetPath string) {
	ns.binds[cleanAbsPath(targetPath)] = cleanAbsPath(sourcePath)
}

func cleanAbsPath(p string) string {
	s := strings.TrimSpace(p)
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	c := path.Clean(s)
	if c == "." {
		return "/"
	}
	return c
}

func (ns *Namespace) rewriteBinds(abs string) string {
	cur := abs
	// Longest-prefix bind resolution (bounded to 8 hops to prevent bind cycles).
	for hop := 0; hop < 8; hop++ {
		bestTarget := ""
		bestSource := ""
		for tgt, src := range ns.binds {
			if matchMountPrefix(tgt, cur) && len(tgt) > len(bestTarget) {
				bestTarget = tgt
				bestSource = src
			}
		}
		if bestTarget == "" {
			break
		}
		suffix := strings.TrimPrefix(cur, bestTarget)
		cur = cleanAbsPath(bestSource + "/" + suffix)
	}
	return cur
}

func matchMountPrefix(mountPfx, fullPath string) bool {
	if mountPfx == "/" {
		return strings.HasPrefix(fullPath, "/")
	}
	return fullPath == mountPfx || strings.HasPrefix(fullPath, mountPfx+"/")
}

func trimMountPrefix(mountPfx, fullPath string) string {
	if mountPfx == "/" {
		return strings.TrimPrefix(fullPath, "/")
	}
	if fullPath == mountPfx {
		return ""
	}
	return strings.TrimPrefix(fullPath, mountPfx+"/")
}

// ResolveFs finds the longest-prefix `FaultyMemFs` mounted covering fullPath.
func (ns *Namespace) ResolveFs(fullPath string) (*FaultyMemFs, string, string, bool) {
	resolved := ns.rewriteBinds(cleanAbsPath(fullPath))
	bestPfx := ""
	var bestFs *FaultyMemFs
	for pfx, fs := range ns.fsMounts {
		if matchMountPrefix(pfx, resolved) && len(pfx) >= len(bestPfx) {
			bestPfx = pfx
			bestFs = fs
		}
	}
	if bestFs == nil {
		return nil, "", "", false
	}
	return bestFs, bestPfx, trimMountPrefix(bestPfx, resolved), true
}

// ResolveClock finds the longest-prefix `VirtualClock` mounted covering fullPath.
func (ns *Namespace) ResolveClock(fullPath string) (*VirtualClock, string, string, bool) {
	resolved := ns.rewriteBinds(cleanAbsPath(fullPath))
	bestPfx := ""
	var bestClk *VirtualClock
	for pfx, clk := range ns.clockMounts {
		if matchMountPrefix(pfx, resolved) && len(pfx) >= len(bestPfx) {
			bestPfx = pfx
			bestClk = clk
		}
	}
	if bestClk == nil {
		return nil, "", "", false
	}
	return bestClk, bestPfx, trimMountPrefix(bestPfx, resolved), true
}

// Open opens fullPath against the active namespace mounts and returns a namespace Fid.
func (ns *Namespace) Open(fullPath string, mode OpenMode) (uint32, Errno) {
	if clk, pfx, sub, ok := ns.ResolveClock(fullPath); ok {
		if mode != OpenReadOnly && mode != OpenControl && sub != "ctl" {
			return 0, ErrnoAccess
		}
		// Validate path existence for read.
		if mode == OpenReadOnly {
			if _, err := clk.ReadSyntheticFile(sub); err != ErrnoOK {
				return 0, err
			}
		}
		fid := ns.nextFid
		ns.nextFid++
		ns.fids[fid] = &nsFidEntry{
			kind:     nsFidClock,
			mountPfx: pfx,
			subpath:  sub,
			clock:    clk,
			mode:     mode,
		}
		return fid, ErrnoOK
	}

	if fs, pfx, sub, ok := ns.ResolveFs(fullPath); ok {
		inner, err := fs.Open(sub, mode)
		if err != ErrnoOK {
			return 0, err
		}
		fid := ns.nextFid
		ns.nextFid++
		ns.fids[fid] = &nsFidEntry{
			kind:     nsFidMemFs,
			mountPfx: pfx,
			subpath:  sub,
			fs:       fs,
			innerFid: inner,
			mode:     mode,
		}
		return fid, ErrnoOK
	}
	return 0, ErrnoNotFound
}

// Read reads up to n bytes from an open namespace Fid.
func (ns *Namespace) Read(fid uint32, n int) ([]byte, Errno) {
	ent, ok := ns.fids[fid]
	if !ok {
		return nil, ErrnoBadFid
	}
	switch ent.kind {
	case nsFidClock:
		if ent.readDone {
			return nil, ErrnoOK
		}
		b, err := ent.clock.ReadSyntheticFile(ent.subpath)
		if err != ErrnoOK {
			return nil, err
		}
		ent.readDone = true
		if n > 0 && len(b) > n {
			b = b[:n]
		}
		return b, ErrnoOK
	case nsFidMemFs:
		return ent.fs.Read(ent.innerFid, n)
	default:
		return nil, ErrnoBadFid
	}
}

// Write writes data to an open namespace Fid.
func (ns *Namespace) Write(fid uint32, data []byte) (int, Errno) {
	ent, ok := ns.fids[fid]
	if !ok {
		return 0, ErrnoBadFid
	}
	switch ent.kind {
	case nsFidClock:
		if ent.subpath != "ctl" && ent.mode != OpenControl {
			return 0, ErrnoAccess
		}
		if err := ent.clock.WriteControl(string(data)); err != ErrnoOK {
			return 0, err
		}
		return len(data), ErrnoOK
	case nsFidMemFs:
		return ent.fs.Write(ent.innerFid, data)
	default:
		return 0, ErrnoBadFid
	}
}

// Ctl invokes a structured filesystem or clock control verb on fid.
func (ns *Namespace) Ctl(fid uint32, op FsCtl) Errno {
	ent, ok := ns.fids[fid]
	if !ok {
		return ErrnoBadFid
	}
	if ent.kind == nsFidMemFs {
		return ent.fs.Ctl(ent.innerFid, op)
	}
	return ErrnoInvalid
}

// Clunk releases a namespace Fid.
func (ns *Namespace) Clunk(fid uint32) Errno {
	ent, ok := ns.fids[fid]
	if !ok {
		return ErrnoBadFid
	}
	delete(ns.fids, fid)
	if ent.kind == nsFidMemFs {
		return ent.fs.Clunk(ent.innerFid)
	}
	return ErrnoOK
}

// ReadFile reads an entire synthetic or in-memory file by path.
func (ns *Namespace) ReadFile(fullPath string) ([]byte, Errno) {
	if clk, _, sub, ok := ns.ResolveClock(fullPath); ok {
		return clk.ReadSyntheticFile(sub)
	}
	if fs, _, sub, ok := ns.ResolveFs(fullPath); ok {
		return fs.ReadFile(sub)
	}
	return nil, ErrnoNotFound
}

// DumpAcidSnapshot renders the active Plan 9 mount table, virtual clocks, and
// faulty filesystem forensic state for `kuda acid` failure diagnostics.
func (ns *Namespace) DumpAcidSnapshot() string {
	var sb strings.Builder
	clkPaths := make([]string, 0, len(ns.clockMounts))
	for k := range ns.clockMounts {
		clkPaths = append(clkPaths, k)
	}
	sort.Strings(clkPaths)
	for _, p := range clkPaths {
		clk := ns.clockMounts[p]
		fmt.Fprintf(&sb, "%s: mono=%s (%dns) frozen=%v\n",
			p, FormatDuration(clk.MonoNs()), clk.MonoNs(), clk.Frozen())
	}

	fsPaths := make([]string, 0, len(ns.fsMounts))
	for k := range ns.fsMounts {
		fsPaths = append(fsPaths, k)
	}
	sort.Strings(fsPaths)
	for _, p := range fsPaths {
		sb.WriteString(ns.fsMounts[p].DumpAcidState(p))
	}
	return sb.String()
}
