package pkg

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

// CapDiff records every capability, unsafe, budget, or @shareable contract
// escalation detected for a single package compared against kuda.lock.
type CapDiff struct {
	Package           string
	AddedUses         []string
	WidenedUses       []string
	AddedUnsafe       []string
	RemovedShareable  []string
	BudgetEscalations []string
}

// HasEscalation reports whether d contains any unauthorized expansion or contract drop.
func (d CapDiff) HasEscalation() bool {
	return len(d.AddedUses) > 0 ||
		len(d.WidenedUses) > 0 ||
		len(d.AddedUnsafe) > 0 ||
		len(d.RemovedShareable) > 0 ||
		len(d.BudgetEscalations) > 0
}

// CapAuditReport summarizes a capability-diff supply-chain audit against kuda.lock.
type CapAuditReport struct {
	Passed  bool
	Diffs   []CapDiff
	Summary string
}

type pkgEnvelope struct {
	Uses           []string
	UnsafeRows     []string
	MaxArenaBytes  int64
	MaxThreads     int
	MaxDiskWrite   int64
	MaxStackBytes  int64
	HasNoPanic     bool
	ShareableTypes []string
}

// AuditCapabilities compares live compiled package capability, unsafe, budget,
// and @shareable envelopes in proj against the ceilings pinned in lock.
// Mode narrowing (e.g. rw -> ro), capability removal, and budget tightening pass.
func AuditCapabilities(proj *Project, lock *Lockfile) (*CapAuditReport, error) {
	return auditCapabilitiesWithAllow(proj, lock, nil)
}

func auditCapabilitiesWithAllow(proj *Project, lock *Lockfile, allowCapDiff map[string]bool) (*CapAuditReport, error) {
	if proj == nil {
		return nil, errors.New("KD4305: cannot audit capabilities for nil project")
	}
	if lock == nil {
		return nil, errors.New("KD4305: cannot audit capabilities against nil lockfile")
	}

	actual, err := GenerateLockfile(proj)
	if err != nil {
		return nil, err
	}
	return auditCapabilitiesWithActual(actual, lock, allowCapDiff), nil
}

func auditCapabilitiesWithActual(actual, lock *Lockfile, allowCapDiff map[string]bool) *CapAuditReport {
	wantMap := make(map[string]LockedPackage, len(lock.Packages))
	for _, p := range lock.Packages {
		wantMap[p.Name] = p
	}
	gotMap := make(map[string]LockedPackage, len(actual.Packages))
	for _, p := range actual.Packages {
		gotMap[p.Name] = p
	}

	nameSet := make(map[string]bool, len(wantMap)+len(gotMap))
	for k := range wantMap {
		nameSet[k] = true
	}
	for k := range gotMap {
		nameSet[k] = true
	}
	names := make([]string, 0, len(nameSet))
	for k := range nameSet {
		names = append(names, k)
	}
	sort.Strings(names)

	var diffs []CapDiff
	for _, name := range names {
		if allowCapDiff != nil && allowCapDiff[name] {
			continue
		}
		want, okW := wantMap[name]
		got, okG := gotMap[name]
		if !okG {
			// Package removed from project; not a capability escalation.
			continue
		}
		if !okW {
			// Brand-new package: flag any uses or unsafe rows it introduces.
			d := CapDiff{
				Package:     name,
				AddedUses:   sortedCopy(got.Uses),
				AddedUnsafe: sortedCopy(got.UnsafeRows),
			}
			if d.HasEscalation() {
				diffs = append(diffs, d)
			}
			continue
		}
		d := diffPackageEnvelope(want, got)
		if d.HasEscalation() {
			diffs = append(diffs, d)
		}
	}

	report := &CapAuditReport{
		Passed: len(diffs) == 0,
		Diffs:  diffs,
	}
	report.Summary = formatCapAuditSummary(report)
	return report
}

func diffPackageEnvelope(want, got LockedPackage) CapDiff {
	d := CapDiff{Package: got.Name}

	wantUses := parseUsesRows(want.Uses)
	gotUses := parseUsesRows(got.Uses)
	for _, need := range gotUses {
		if ir.UsesSubsumes(wantUses, need) {
			continue
		}
		if matched, prev := findCoveringPathRow(wantUses, need.Path); matched {
			d.WidenedUses = append(d.WidenedUses, prev.String()+" -> "+need.String())
		} else {
			d.AddedUses = append(d.AddedUses, need.String())
		}
	}
	sort.Strings(d.AddedUses)
	sort.Strings(d.WidenedUses)

	wantUnsafe := parseUsesRows(want.UnsafeRows)
	gotUnsafe := parseUsesRows(got.UnsafeRows)
	for _, need := range gotUnsafe {
		if !ir.UsesSubsumes(wantUnsafe, need) {
			if matched, prev := findCoveringPathRow(wantUnsafe, need.Path); matched {
				d.AddedUnsafe = append(d.AddedUnsafe, prev.String()+" -> "+need.String())
			} else {
				d.AddedUnsafe = append(d.AddedUnsafe, need.String())
			}
		}
	}
	sort.Strings(d.AddedUnsafe)

	if want.MaxArenaBytes > 0 && (got.MaxArenaBytes == 0 || got.MaxArenaBytes > want.MaxArenaBytes) {
		d.BudgetEscalations = append(d.BudgetEscalations, formatBudgetEscalation("max_arena_bytes", want.MaxArenaBytes, got.MaxArenaBytes))
	}
	if want.MaxThreads > 0 && (got.MaxThreads == 0 || got.MaxThreads > want.MaxThreads) {
		d.BudgetEscalations = append(d.BudgetEscalations, formatBudgetEscalation("max_threads", int64(want.MaxThreads), int64(got.MaxThreads)))
	}
	if want.MaxDiskWrite > 0 && (got.MaxDiskWrite == 0 || got.MaxDiskWrite > want.MaxDiskWrite) {
		d.BudgetEscalations = append(d.BudgetEscalations, formatBudgetEscalation("max_disk_write", want.MaxDiskWrite, got.MaxDiskWrite))
	}
	if want.MaxStackBytes > 0 && (got.MaxStackBytes == 0 || got.MaxStackBytes > want.MaxStackBytes) {
		d.BudgetEscalations = append(d.BudgetEscalations, formatBudgetEscalation("max_stack_bytes", want.MaxStackBytes, got.MaxStackBytes))
	}
	if want.HasNoPanic && !got.HasNoPanic {
		d.BudgetEscalations = append(d.BudgetEscalations, "no_panic: true -> false")
	}
	sort.Strings(d.BudgetEscalations)

	gotShareable := make(map[string]bool, len(got.ShareableTypes))
	for _, s := range got.ShareableTypes {
		gotShareable[s] = true
	}
	for _, s := range want.ShareableTypes {
		if !gotShareable[s] {
			d.RemovedShareable = append(d.RemovedShareable, s)
		}
	}
	sort.Strings(d.RemovedShareable)

	return d
}

func formatBudgetEscalation(field string, want, got int64) string {
	if got == 0 {
		return fmt.Sprintf("%s: %d -> unlimited", field, want)
	}
	return fmt.Sprintf("%s: %d -> %d", field, want, got)
}

func formatCapAuditSummary(r *CapAuditReport) string {
	if r.Passed {
		return "capability audit passed: no escalations detected"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "capability audit failed (%d package(s) escalated):", len(r.Diffs))
	for _, d := range r.Diffs {
		fmt.Fprintf(&b, "\n  package %s:", d.Package)
		if len(d.AddedUses) > 0 {
			fmt.Fprintf(&b, " added_uses=%v", d.AddedUses)
		}
		if len(d.WidenedUses) > 0 {
			fmt.Fprintf(&b, " widened_uses=%v", d.WidenedUses)
		}
		if len(d.AddedUnsafe) > 0 {
			fmt.Fprintf(&b, " added_unsafe=%v", d.AddedUnsafe)
		}
		if len(d.BudgetEscalations) > 0 {
			fmt.Fprintf(&b, " budget_escalations=%v", d.BudgetEscalations)
		}
		if len(d.RemovedShareable) > 0 {
			fmt.Fprintf(&b, " removed_shareable=%v", d.RemovedShareable)
		}
	}
	return b.String()
}

func formatCapAuditError(r *CapAuditReport) error {
	hasUnsafe := false
	hasOther := false
	for _, d := range r.Diffs {
		if len(d.AddedUnsafe) > 0 {
			hasUnsafe = true
		}
		if len(d.AddedUses) > 0 || len(d.WidenedUses) > 0 || len(d.BudgetEscalations) > 0 || len(d.RemovedShareable) > 0 {
			hasOther = true
		}
	}
	if hasUnsafe && hasOther {
		return fmt.Errorf("KD4306 / KD4305: %s", r.Summary)
	}
	if hasUnsafe {
		return fmt.Errorf("KD4306: %s", r.Summary)
	}
	return fmt.Errorf("KD4305: %s", r.Summary)
}

func parseUsesRows(entries []string) []ir.UsesRow {
	rows := make([]ir.UsesRow, 0, len(entries))
	for _, e := range entries {
		path := strings.TrimSpace(e)
		if path == "" {
			continue
		}
		mode := ir.CapRO
		if idx := strings.LastIndexByte(path, ':'); idx > 0 {
			if m, ok := ir.ParseCapMode(path[idx+1:]); ok {
				mode = m
			}
			path = path[:idx]
		}
		rows = append(rows, ir.UsesRow{Path: path, Mode: mode})
	}
	return rows
}

func findCoveringPathRow(have []ir.UsesRow, targetPath string) (bool, ir.UsesRow) {
	bestLen := -1
	var best ir.UsesRow
	for _, h := range have {
		if ir.CapPrefixSubsumes(h.Path, targetPath) && len(h.Path) > bestLen {
			bestLen = len(h.Path)
			best = h
		}
	}
	return bestLen >= 0, best
}

func isUnsafePath(path string) bool {
	p := strings.TrimSpace(path)
	return p == "/unsafe" || strings.HasPrefix(p, "/unsafe/")
}

// extractProjectEnvelopes extracts deterministic capability, unsafe, budget,
// @no_panic, and @shareable envelopes for every package in proj without mutating
// proj.Packages[i].ASTs. It compiles a fresh copy through frontend.Check+Lower
// when possible so inferred transitive `uses` rows and folded `@budget` values
// are captured accurately, falling back to AST-level extraction otherwise.
func extractProjectEnvelopes(proj *Project) map[string]pkgEnvelope {
	type pkgAcc struct {
		usesSet      map[string]bool
		unsafeSet    map[string]bool
		shareableSet map[string]bool
		maxArena     int64
		maxThreads   int
		maxDiskWrite int64
		maxStack     int64
		pubFuncs     int
		pubNoPanic   int
		fnOwner      map[string]bool
	}
	accs := make(map[string]*pkgAcc, len(proj.Packages))
	ownerByFunc := make(map[string]string)

	for _, lp := range proj.Packages {
		acc := &pkgAcc{
			usesSet:      make(map[string]bool),
			unsafeSet:    make(map[string]bool),
			shareableSet: make(map[string]bool),
			fnOwner:      make(map[string]bool),
		}
		accs[lp.Name] = acc

		for _, af := range lp.ASTs {
			for _, sd := range af.Structs {
				if sd.Pub && hasASTAttr(sd.Attrs, "shareable") {
					acc.shareableSet[sd.Name] = true
				}
			}
			for _, ed := range af.Enums {
				if ed.Pub && hasASTAttr(ed.Attrs, "shareable") {
					acc.shareableSet[ed.Name] = true
				}
			}
			for _, ex := range af.Externs {
				for _, u := range ex.Uses {
					recordUsesRow(acc.usesSet, acc.unsafeSet, u.Path, u.Mode)
				}
			}
			for _, fn := range af.Funcs {
				fnName := fn.Name
				if fn.Receiver != nil && fn.Receiver.TypeRef != nil {
					recv := strings.TrimLeft(fn.Receiver.TypeRef.Name, "&*")
					if recv != "" {
						fnName = recv + "__" + fn.Name
					}
				}
				acc.fnOwner[fnName] = true
				ownerByFunc[fnName] = lp.Name
				if fn.Pub {
					acc.pubFuncs++
					if hasASTAttr(fn.Attrs, "no_panic") {
						acc.pubNoPanic++
					}
				}
				for _, u := range fn.Uses {
					recordUsesRow(acc.usesSet, acc.unsafeSet, u.Path, u.Mode)
				}
				applyASTBudgetAttrs(fn.Attrs, &acc.maxArena, &acc.maxThreads, &acc.maxDiskWrite, &acc.maxStack)
			}
		}
	}

	// Best-effort fresh Check+Lower pass to capture inferred `uses` rows and folded `@budget` values.
	if mod := compileFreshForEnvelope(proj); mod != nil {
		for _, fn := range mod.Funcs {
			owner, ok := ownerByFunc[fn.Name]
			if !ok {
				continue
			}
			acc := accs[owner]
			if acc == nil {
				continue
			}
			for _, u := range fn.Uses {
				recordUsesRow(acc.usesSet, acc.unsafeSet, u.Path, u.Mode.String())
			}
			applyIRBudgetAttrs(fn.Attrs, &acc.maxArena, &acc.maxThreads, &acc.maxDiskWrite, &acc.maxStack)
		}
	}

	out := make(map[string]pkgEnvelope, len(accs))
	for name, acc := range accs {
		out[name] = pkgEnvelope{
			Uses:           sortedKeys(acc.usesSet),
			UnsafeRows:     sortedKeys(acc.unsafeSet),
			MaxArenaBytes:  acc.maxArena,
			MaxThreads:     acc.maxThreads,
			MaxDiskWrite:   acc.maxDiskWrite,
			MaxStackBytes:  acc.maxStack,
			HasNoPanic:     acc.pubFuncs > 0 && acc.pubNoPanic == acc.pubFuncs,
			ShareableTypes: sortedKeys(acc.shareableSet),
		}
	}
	return out
}

func compileFreshForEnvelope(proj *Project) *ir.Module {
	if proj.Module != nil {
		return proj.Module
	}
	clone := &Project{
		RootDir:      proj.RootDir,
		ManifestPath: proj.ManifestPath,
		Manifest:     proj.Manifest,
		Packages:     make([]*LoadedPackage, 0, len(proj.Packages)),
		PkgByName:    make(map[string]*LoadedPackage, len(proj.Packages)),
	}
	for _, lp := range proj.Packages {
		fnames := make([]string, 0, len(lp.Sources))
		for fn := range lp.Sources {
			fnames = append(fnames, fn)
		}
		sort.Strings(fnames)
		asts := make([]*frontend.File, 0, len(fnames))
		for _, fn := range fnames {
			af, _, err := frontend.Parse(lp.Name+"/"+fn, lp.Sources[fn])
			if err != nil {
				return nil
			}
			asts = append(asts, af)
		}
		clp := &LoadedPackage{
			Name:    lp.Name,
			IsStd:   lp.IsStd,
			Files:   fnames,
			Sources: lp.Sources,
			ASTs:    asts,
		}
		clone.Packages = append(clone.Packages, clp)
		clone.PkgByName[clp.Name] = clp
	}
	merged, err := mergeProjectASTs(clone)
	if err != nil {
		return nil
	}
	cf, diags := frontend.Check(merged, frontend.WithPtrSize(8))
	if len(diags) > 0 {
		return nil
	}
	mod, err := frontend.Lower(cf)
	if err != nil {
		return nil
	}
	return mod
}

func recordUsesRow(usesSet, unsafeSet map[string]bool, rawPath, rawMode string) {
	path := strings.TrimSpace(rawPath)
	if path == "" {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(rawMode))
	if mode == "" {
		mode = "ro"
	}
	canon := path + ":" + mode
	usesSet[canon] = true
	if isUnsafePath(path) {
		unsafeSet[canon] = true
	}
}

func hasASTAttr(attrs []frontend.Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}

func applyASTBudgetAttrs(attrs []frontend.Attr, maxArena *int64, maxThreads *int, maxDiskWrite, maxStack *int64) {
	for _, a := range attrs {
		if a.Name != "budget" {
			continue
		}
		for _, arg := range a.Args {
			val, ok := parseByteOrIntLiteral(arg.Value)
			if !ok {
				continue
			}
			switch strings.TrimSpace(arg.Key) {
			case "arena":
				if val > *maxArena {
					*maxArena = val
				}
			case "threads":
				if int(val) > *maxThreads {
					*maxThreads = int(val)
				}
			case "disk_write":
				if val > *maxDiskWrite {
					*maxDiskWrite = val
				}
			case "stack":
				if val > *maxStack {
					*maxStack = val
				}
			}
		}
	}
}

func applyIRBudgetAttrs(attrs []string, maxArena *int64, maxThreads *int, maxDiskWrite, maxStack *int64) {
	for _, a := range attrs {
		s := strings.TrimSpace(a)
		if !strings.HasPrefix(s, "budget(") || !strings.HasSuffix(s, ")") {
			continue
		}
		inner := s[len("budget(") : len(s)-1]
		for _, part := range strings.Split(inner, ",") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			val, ok := parseByteOrIntLiteral(v)
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "arena":
				if val > *maxArena {
					*maxArena = val
				}
			case "threads":
				if int(val) > *maxThreads {
					*maxThreads = int(val)
				}
			case "disk_write":
				if val > *maxDiskWrite {
					*maxDiskWrite = val
				}
			case "stack":
				if val > *maxStack {
					*maxStack = val
				}
			}
		}
	}
}

func parseByteOrIntLiteral(raw string) (int64, bool) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "_", "")
	if s == "" {
		return 0, false
	}
	mult := int64(1)
	suffixes := []struct {
		sfx string
		mul int64
	}{
		{"GiB", 1 << 30},
		{"MiB", 1 << 20},
		{"KiB", 1 << 10},
		{"GB", 1_000_000_000},
		{"MB", 1_000_000},
		{"KB", 1_000},
		{"B", 1},
	}
	for _, sf := range suffixes {
		if strings.HasSuffix(s, sf.sfx) {
			s = strings.TrimSuffix(s, sf.sfx)
			mult = sf.mul
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n * mult, true
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// CheckDependencyCeilings enforces default-deny per-dependency capability,
// unsafe (default false), pure, and max_arena ceilings transitively across
// the entire dependency subgraph rooted at every declared dependency.
func CheckDependencyCeilings(proj *Project) error {
	if proj == nil || proj.Manifest == nil || len(proj.Manifest.Dependencies) == 0 {
		return nil
	}
	envelopes := extractProjectEnvelopes(proj)
	depNames := make([]string, 0, len(proj.Manifest.Dependencies))
	for k := range proj.Manifest.Dependencies {
		depNames = append(depNames, k)
	}
	sort.Strings(depNames)

	var unsafeViolations []string
	var capViolations []string

	for _, depName := range depNames {
		spec := proj.Manifest.Dependencies[depName]
		rootLP, ok := proj.PkgByName[depName]
		if !ok || rootLP == nil {
			continue
		}
		allowedRows := parseUsesRows(spec.Caps)
		var maxArena int64
		if spec.MaxArena != "" {
			n, ok := parseByteOrIntLiteral(spec.MaxArena)
			if !ok {
				capViolations = append(capViolations, fmt.Sprintf("dependency %s: invalid max_arena %q", depName, spec.MaxArena))
				continue
			}
			maxArena = n
		}

		// Deterministic BFS tracking the shortest transitive path from depName.
		type qitem struct {
			name string
			path []string
		}
		visited := map[string]bool{depName: true}
		queue := []qitem{{name: depName, path: []string{depName}}}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			env := envelopes[cur.name]
			blame := strings.Join(cur.path, " -> ")

			// Default-deny /unsafe/* unless explicitly enabled on the root dependency spec.
			if !spec.Unsafe && len(env.UnsafeRows) > 0 {
				unsafeViolations = append(unsafeViolations,
					fmt.Sprintf("dependency %s (%s): unapproved unsafe %v (unsafe = false)", depName, blame, env.UnsafeRows))
			}

			// Explicit pure = true forbids all ambient capability rows.
			if spec.Pure && len(env.Uses) > 0 {
				for _, u := range env.Uses {
					if isUnsafePath(strings.Split(u, ":")[0]) {
						unsafeViolations = append(unsafeViolations,
							fmt.Sprintf("dependency %s (%s): uses %s violates pure = true", depName, blame, u))
					} else {
						capViolations = append(capViolations,
							fmt.Sprintf("dependency %s (%s): uses %s violates pure = true", depName, blame, u))
					}
				}
			}

			// Explicit caps = [...] enforces strict default-deny allowlist.
			if spec.HasCaps {
				for _, need := range parseUsesRows(env.Uses) {
					if ir.UsesSubsumes(allowedRows, need) {
						continue
					}
					if isUnsafePath(need.Path) {
						unsafeViolations = append(unsafeViolations,
							fmt.Sprintf("dependency %s (%s): uses %s exceeds caps %v", depName, blame, need.String(), spec.Caps))
					} else {
						capViolations = append(capViolations,
							fmt.Sprintf("dependency %s (%s): uses %s exceeds caps %v", depName, blame, need.String(), spec.Caps))
					}
				}
			}

			if maxArena > 0 && env.MaxArenaBytes > maxArena {
				capViolations = append(capViolations,
					fmt.Sprintf("dependency %s (%s): max_arena_bytes %d exceeds ceiling %d", depName, blame, env.MaxArenaBytes, maxArena))
			}

			lp := proj.PkgByName[cur.name]
			if lp == nil {
				continue
			}
			for _, imp := range sortedCopy(lp.Imports) {
				if visited[imp] {
					continue
				}
				visited[imp] = true
				nextPath := make([]string, len(cur.path)+1)
				copy(nextPath, cur.path)
				nextPath[len(cur.path)] = imp
				queue = append(queue, qitem{name: imp, path: nextPath})
			}
		}
	}

	if len(unsafeViolations) == 0 && len(capViolations) == 0 {
		return nil
	}
	var all []string
	all = append(all, unsafeViolations...)
	all = append(all, capViolations...)
	sort.Strings(all)
	switch {
	case len(unsafeViolations) > 0 && len(capViolations) > 0:
		return fmt.Errorf("KD4306 / KD4305: dependency ceiling violation:\n  - %s", strings.Join(all, "\n  - "))
	case len(unsafeViolations) > 0:
		return fmt.Errorf("KD4306: dependency unsafe ceiling violation:\n  - %s", strings.Join(all, "\n  - "))
	default:
		return fmt.Errorf("KD4305: dependency capability ceiling violation:\n  - %s", strings.Join(all, "\n  - "))
	}
}
