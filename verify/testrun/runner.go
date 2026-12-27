package testrun

import (
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"hash/fnv"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/odvcencio/gotreesitter/taproot/diag"
	f "github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/verify"
)

type RunOptions struct {
	Target                  string
	Tiers                   []ir.TestTier
	Tags, ExcludeTags       []string
	Slow                    bool
	Filter                  *regexp.Regexp
	ListOnly, PropertyOnly  bool
	Seed                    uint64
	Trials, Shrink, Jobs    int
	Timeout                 time.Duration
	FailFast, JSON          bool
	JUnitPath, ArtifactsDir string
}

type testPackage struct {
	files   []*f.File
	funcs   map[string]*f.FnDecl
	structs map[string]*f.StructDecl
}

type DiscoveredCase struct {
	ir.TestDescriptor
	Origins []uint64
	pkg     *testPackage
	path    []string
	levels  []suiteLevel
	body    *f.Block
	params  []f.ParamDecl
	table   *f.TableDecl
	legacy  *ir.Module
}

func (c *DiscoveredCase) inherit(attrs []f.Attr) {
	c.Tags = slices.Clone(c.Tags)
	for _, a := range attrs {
		switch a.Name {
		case "slow":
			c.Slow = true
		case "skip":
			c.Skip = true
		case "tag":
			for _, arg := range a.Args {
				c.Tags = append(c.Tags, arg.Value)
			}
		}
	}
}

// Walk the source tree independently of expansion, including nested blocks
// in expression positions. Only frontend nodes can contain assertions.
func assertions(node any) []*f.AssertStmt {
	var out []*f.AssertStmt
	var visit func(reflect.Value)
	visit = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface:
			if v.IsNil() {
				return
			}
			if v.Kind() == reflect.Pointer && v.Type() == reflect.TypeOf((*f.AssertStmt)(nil)) {
				out = append(out, v.Interface().(*f.AssertStmt))
			}
			visit(v.Elem())
		case reflect.Struct:
			if v.Type().PkgPath() != reflect.TypeOf(f.Block{}).PkgPath() {
				return
			}
			for i := 0; i < v.NumField(); i++ {
				visit(v.Field(i))
			}
		case reflect.Slice:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i))
			}
		}
	}
	visit(reflect.ValueOf(node))
	return out
}

// CheckCompiledTests prevents an instrumented native run from silently
// dropping assertions or executing cases skipped by the suite evaluator.
func CheckCompiledTests(file *f.File, filter *regexp.Regexp) error {
	if len(file.Suites)+len(file.Tables)+len(file.Properties) > 0 {
		// A filter can select both a compiled test and cases implemented
		// by the suite runner. Match expanded names, rows and stable IDs.
		inventory := &testPackage{funcs: make(map[string]*f.FnDecl)}
		for _, fn := range file.Funcs {
			inventory.funcs[fn.Name] = fn
		}
		cases, _, err := expandDeclarations(file, inventory, 1, true)
		if err != nil {
			return err
		}
		for _, c := range cases {
			name := c.Name
			if c.RowName != "" {
				name += "/" + c.RowName
			}
			if filter == nil || filter.MatchString(name) || filter.MatchString(c.Name) || filter.MatchString(c.ID) {
				return fmt.Errorf("%s: %q requires the default test runner, or select a compiled test with --filter", file.Filename, name)
			}
		}
	}
	for _, d := range file.Verifies {
		if !d.IsTest || (filter != nil && !filter.MatchString(d.Name)) {
			continue
		}
		if len(assertions(d.Body)) != 0 {
			return fmt.Errorf("%s: test %q uses expect or reject, which require the default test runner", file.Filename, d.Name)
		}
		for _, a := range d.Attrs {
			if a.Name == "skip" || a.Name == "slow" {
				return fmt.Errorf("%s: test %q uses @%s, which requires the default test runner", file.Filename, d.Name, a.Name)
			}
		}
	}
	return nil
}

func checkOrigins(file *f.File, cases []DiscoveredCase) []diag.Diagnostic {
	var expected []f.AssertionOrigin
	var emitted []uint64
	var ds []diag.Diagnostic
	checked := map[uint64]bool{}
	for _, a := range assertions(file.Decls) {
		kind := "expect"
		if a.Negated {
			kind = "reject"
		}
		expected = append(expected, f.AssertionOrigin{ID: a.OriginID, Kind: kind, Line: a.Pos.Line, Col: a.Pos.Col, Disposition: "emitted"})
	}
	for i := range cases {
		c := &cases[i]
		types := map[string]string{}
		for _, p := range c.params {
			types[p.Name] = p.TypeRef.String()
		}
		// Assertions are direct members of test and suite bodies.
		add := func(block *f.Block) {
			if block == nil {
				return
			}
			for _, stmt := range block.Stmts {
				if l, ok := stmt.(*f.LetStmt); ok {
					if l.TypeRef != nil {
						types[l.Name] = l.TypeRef.String()
					} else {
						types[l.Name] = rowType(l.Value, c.pkg)
					}
				}
				a, ok := stmt.(*f.AssertStmt)
				if !ok {
					continue
				}
				if len(a.Pattern) > 0 && !checked[a.OriginID] {
					checked[a.OriginID] = true
					ty := rowType(a.Expr, c.pkg)
					if id, ok := a.Expr.(*f.IdentExpr); ok {
						ty = types[id.Name]
					}
					st := c.pkg.structs[ty]
					seen := map[string]bool{}
					for _, field := range a.Pattern {
						if seen[field.Name] || st != nil && !slices.ContainsFunc(st.Fields, func(d f.FieldDecl) bool { return d.Name == field.Name }) {
							ds = append(ds, diag.Diagnostic{Code: "KD8202", Severity: diag.SeverityError, Line: field.Pos.Line, Col: field.Pos.Col, Message: "unknown or duplicate field " + ty + "." + field.Name})
						}
						seen[field.Name] = true
					}
				}
				emitted = append(emitted, a.OriginID)
				c.Origins = append(c.Origins, a.OriginID)
			}
		}
		for _, l := range c.levels {
			for _, hook := range l.hooks {
				if hook.Timing == "before" {
					add(hook.Body)
				}
			}
			add(l.body)
			for _, hook := range l.hooks {
				if hook.Timing == "after" {
					add(hook.Body)
				}
			}
		}
		add(c.body)
	}
	return append(ds, f.CheckAssertionPreservation(len(expected), emitted, file.Filename, expected)...)
}

func compileLegacy(pkg *testPackage, file *f.File, d *f.VerifyDecl) (*ir.Module, []diag.Diagnostic, error) {
	merged := *file
	merged.Verifies = []*f.VerifyDecl{d}
	for _, other := range pkg.files {
		if other == file {
			continue
		}
		merged.Funcs = append(slices.Clip(merged.Funcs), other.Funcs...)
		merged.Structs = append(slices.Clip(merged.Structs), other.Structs...)
		merged.Enums = append(slices.Clip(merged.Enums), other.Enums...)
		merged.Globals = append(slices.Clip(merged.Globals), other.Globals...)
		merged.Consts = append(slices.Clip(merged.Consts), other.Consts...)
	}
	cf, ds := f.Check(&merged)
	if len(ds) > 0 {
		return nil, ds, &f.DiagnosticError{Src: file.Src, Diags: ds}
	}
	mod, err := f.Lower(cf)
	return mod, nil, err
}
func expandFile(file *f.File, pkg *testPackage, seed uint64) ([]DiscoveredCase, []diag.Diagnostic, error) {
	out, ds, err := expandDeclarations(file, pkg, seed, false)
	if err != nil {
		return nil, ds, err
	}
	if ds = checkOrigins(file, out); len(ds) > 0 {
		return nil, ds, &f.DiagnosticError{Src: file.Src, Diags: ds}
	}
	return out, nil, nil
}

// The compiled runner checks ordinary test blocks in its own module and
// only needs the suite, property and table inventory from this pass.
func expandDeclarations(file *f.File, pkg *testPackage, seed uint64, inventoryOnly bool) ([]DiscoveredCase, []diag.Diagnostic, error) {
	var out []DiscoveredCase
	for _, decl := range file.Decls {
		pos := decl.DeclPos()
		makeCase := func(kind ir.TestKind, name string, id uint64, attrs []f.Attr, uses []f.UsesDecl) DiscoveredCase {
			c := DiscoveredCase{pkg: pkg, TestDescriptor: ir.TestDescriptor{ID: ir.DeterministicCaseID(file.Package, kind, name), Package: file.Package, Name: name, File: file.Filename, Line: pos.Line, OriginID: id, Kind: kind, Tier: ir.TierUnit, Seed: seed}}
			c.inherit(attrs)
			for _, u := range uses {
				mode, _ := ir.ParseCapMode(u.Mode)
				c.Uses = append(c.Uses, ir.UsesRow{Path: u.Path, Mode: mode, Pos: u.Pos})
			}
			return c
		}
		var cases []DiscoveredCase
		var err error
		switch d := decl.(type) {
		case *f.SuiteDecl:
			c := makeCase(ir.KindBDD, d.Name, d.OriginID, d.Attrs, d.Uses)
			c.path = []string{d.Name}
			c.Tier = ir.TestTier(d.Tier)
			c.levels = []suiteLevel{{d.OriginID, d.Hooks, &f.Block{Pos: d.Pos, Stmts: d.Stmts, Tail: d.Tail}}}
			cases, err = expandSuite(c, d.Scenarios)
		case *f.TableDecl:
			cases, err = expandTable(makeCase(ir.KindTable, d.Name, d.OriginID, d.Attrs, nil), d)
		case *f.PropertyDecl:
			c := makeCase(ir.KindProperty, d.Name, d.OriginID, d.Attrs, d.Uses)
			c.body = d.Body
			c.params = d.Params
			cases = []DiscoveredCase{c}
		case *f.VerifyDecl:
			if inventoryOnly {
				continue
			}
			kind := ir.KindVerify
			if d.IsTest {
				kind = ir.KindTest
			}
			h := fnv.New64a()
			fmt.Fprintf(h, "%s:%d:%s", file.Filename, pos.StartByte, kind)
			c := makeCase(kind, d.Name, h.Sum64(), d.Attrs, d.Uses)
			c.body = d.Body
			c.params = d.Params
			if len(assertions(d.Body)) == 0 {
				var ds []diag.Diagnostic
				c.legacy, ds, err = compileLegacy(pkg, file, d)
				if err != nil {
					return nil, ds, err
				}
			}
			cases = []DiscoveredCase{c}
		}
		if err != nil {
			return nil, []diag.Diagnostic{{Code: strings.SplitN(err.Error(), ":", 2)[0], Severity: diag.SeverityError, Line: pos.Line, Col: pos.Col, Message: err.Error()}}, err
		}
		out = append(out, cases...)
	}
	return out, nil, nil
}

func walkTests(target string, visit func(string) error) error {
	if filepath.Base(target) == "..." {
		target = filepath.Dir(target)
	}
	return filepath.WalkDir(target, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".kuda", "testdata":
				return filepath.SkipDir
			}
		} else if strings.HasSuffix(path, "_test.kd") || path == target && strings.HasSuffix(path, ".kd") {
			return visit(path)
		}
		return nil
	})
}

// HasTestFiles checks whether directory discovery would select any test files.
func HasTestFiles(dir string) (bool, error) {
	found := false
	err := walkTests(dir, func(string) error { found = true; return fs.SkipAll })
	return found, err
}

func Discover(o RunOptions) ([]DiscoveredCase, []diag.Diagnostic, error) {
	if o.Seed == 0 {
		o.Seed = 1
	}
	target := o.Target
	if target == "" {
		target = "."
	}
	var paths []string
	err := walkTests(target, func(path string) error {
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	var out []DiscoveredCase
	cache := map[string]*f.File{}
	parse := func(path string) (*f.File, []diag.Diagnostic, error) {
		if file := cache[path]; file != nil {
			return file, nil, nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		file, ds, err := f.Parse(path, src)
		cache[path] = file
		return file, ds, err
	}
	for _, path := range paths {
		file, ds, err := parse(path)
		if err != nil {
			return nil, ds, err
		}
		pkg := &testPackage{files: []*f.File{file}, funcs: map[string]*f.FnDecl{}, structs: map[string]*f.StructDecl{}}
		dir := filepath.Dir(path)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || name == filepath.Base(path) || !strings.HasSuffix(name, ".kd") || strings.HasSuffix(name, "_test.kd") {
				continue
			}
			other, ds, err := parse(filepath.Join(dir, name))
			if err != nil {
				return nil, ds, err
			}
			if other.Package == file.Package {
				pkg.files = append(pkg.files, other)
			}
		}
		for _, src := range pkg.files {
			for _, fn := range src.Funcs {
				pkg.funcs[fn.Name] = fn
			}
			for _, st := range src.Structs {
				pkg.structs[st.Name] = st
			}
		}
		cases, ds, err := expandFile(file, pkg, o.Seed)
		if err != nil {
			return nil, ds, err
		}
		out = append(out, cases...)
	}
	ids := make([]string, len(out))
	for i, c := range out {
		ids[i] = c.ID
	}
	if err := ir.ReconcileInventory(ids, nil, nil); err != nil {
		return nil, []diag.Diagnostic{{Code: "KD8212", Severity: diag.SeverityError, Message: err.Error()}}, err
	}
	return out, nil, nil
}

func (o RunOptions) selected(c DiscoveredCase) bool {
	if o.PropertyOnly && c.Kind != ir.KindProperty {
		return false
	}
	if !slices.Contains(o.Tiers, c.Tier) || c.Slow && !o.Slow || o.Filter != nil && !o.Filter.MatchString(c.ID) {
		return false
	}
	for _, t := range o.Tags {
		if !slices.Contains(c.Tags, t) {
			return false
		}
	}
	for _, t := range o.ExcludeTags {
		if slices.Contains(c.Tags, t) {
			return false
		}
	}
	return true
}
func recordFailure(r *ir.CaseReport, fail *caseFailure) {
	if fail == nil {
		return
	}
	if r.Status == "failed" || r.Status == "error" {
		r.Message += "; " + fail.message
		return
	}
	r.Status = "error"
	r.Verdict = ir.VerdictError
	if fail.violated {
		r.Status = "failed"
		r.Verdict = ir.VerdictViolated
	}
	if fail.pos.Line > 0 {
		r.Line = fail.pos.Line
		r.File = fail.pos.File
	}
	r.Message = fail.message
	r.Actual = fail.actual
	r.Expected = fail.expected
	r.Delta = fail.delta
}

func execute(c DiscoveredCase, o RunOptions, r *ir.CaseReport, fixture *evaluator) {
	start := time.Now()
	deadline := start.Add(o.Timeout)
	r.Message = ""
	r.Status = "passed"
	r.Verdict = ir.VerdictPassed
	defer func() {
		if x := recover(); x != nil {
			recordFailure(r, &caseFailure{message: fmt.Sprint(x)})
		}
		r.DurationMS = float64(time.Since(start)) / 1e6
		if time.Now().After(deadline) {
			r.Status = "error"
			r.Verdict = ir.VerdictError
			r.Message = "KD8206: case timeout"
		}
	}()
	switch {
	case c.legacy != nil:
		trials := o.Trials
		if c.Kind == ir.KindTest {
			trials = 1
		}
		if len(c.legacy.Verifies) != 1 {
			panic("KD8212: expected one legacy entry")
		}
		result, err := verify.VerifyModule(c.legacy, verify.Options{Seed: o.Seed, Trials: trials, MaxShrinkReplays: o.Shrink, IncludeTests: true})
		if err != nil {
			panic(err)
		}
		if len(result.Reports) != 1 {
			panic("KD8212: expected one legacy report")
		}
		p := result.Reports[0]
		r.Accepted = p.Accepted
		r.Rejected = p.Rejected
		r.Attempted = p.Accepted + p.Rejected
		if !p.Verdict.OK() {
			r.Status = "failed"
			r.Message = p.StopReason
		}
		if c.Kind == ir.KindVerify || !p.Verdict.OK() {
			r.Verdict = ir.TestVerdict(p.Verdict)
		}
		if p.Witness != nil {
			r.Witness = p.Witness.ReplayToken
			r.Message = p.Witness.Message
			r.Trial = p.Witness.TrialIndex
		}
	case c.Kind == ir.KindProperty || len(c.params) > 0:
		recordFailure(r, campaign(c, o, r, deadline))
	default:
		e := &evaluator{pkg: c.pkg, deadline: deadline}
		if fixture != nil {
			e = fixture.fork()
			e.deadline = deadline
		} else if fail := e.capture(e.init); fail != nil {
			recordFailure(r, fail)
			return
		}
		if len(c.levels) > 0 {
			recordFailure(r, e.scenario(c.levels))
			return
		}
		recordFailure(r, e.capture(func() {
			if c.table != nil {
				e.runRow(c)
			} else {
				e.block(c.body)
			}
		}))
	}
}

// Each worker owns its report slots. A suite with shared hooks is a single
// job. Recursive ranges enter and leave nested fixtures in source order.
type scheduler struct {
	opts    RunOptions
	cases   []DiscoveredCase
	reports []ir.CaseReport
	stopped atomic.Bool
}

func (s *scheduler) run(indices []int, depth int, parent *evaluator) {
	if len(indices) == 0 || s.stopped.Load() {
		return
	}
	first := indices[0]
	c := s.cases[first]
	if depth >= len(c.levels) {
		execute(c, s.opts, &s.reports[first], parent)
		s.stopOnFailure(first)
		return
	}
	level := c.levels[depth]
	e := &evaluator{pkg: c.pkg, deadline: time.Now().Add(s.opts.Timeout)}
	var fail *caseFailure
	if parent == nil {
		fail = e.capture(e.init)
	} else {
		e = parent.fork()
		e.deadline = time.Now().Add(s.opts.Timeout)
	}
	e.scopes = append(e.scopes, bindings{})
	if fail == nil {
		fail = e.hooks(level, "before", "all")
	}
	last := first
	if fail != nil {
		for _, i := range indices {
			recordFailure(&s.reports[i], fail)
			s.stopOnFailure(i)
		}
	} else {
		for len(indices) > 0 && !s.stopped.Load() {
			n := 1
			for n < len(indices) && len(s.cases[indices[n]].levels) > depth+1 && s.cases[indices[n]].levels[depth+1].id == s.cases[indices[0]].levels[depth+1].id {
				n++
			}
			s.run(indices[:n], depth+1, e)
			for _, i := range indices[:n] {
				if s.reports[i].Status != "" {
					last = i
				}
			}
			indices = indices[n:]
		}
	}
	e.deadline = time.Now().Add(s.opts.Timeout)
	if cleanup := e.hooks(level, "after", "all"); cleanup != nil {
		recordFailure(&s.reports[last], cleanup)
		s.stopOnFailure(last)
	}
}
func (s *scheduler) stopOnFailure(i int) {
	if s.opts.FailFast && (s.reports[i].Status == "failed" || s.reports[i].Status == "error") {
		s.stopped.Store(true)
	}
}
func (s *scheduler) schedule() {
	var jobs [][]int
	groups := map[uint64]int{}
	for i, c := range s.cases {
		if c.Skip {
			continue
		}
		shared := false
		for _, l := range c.levels {
			for _, h := range l.hooks {
				if h.Scope == "all" {
					shared = true
				}
			}
		}
		if shared {
			id := c.levels[0].id
			if j, ok := groups[id]; ok {
				jobs[j] = append(jobs[j], i)
				continue
			}
			groups[id] = len(jobs)
		}
		jobs = append(jobs, []int{i})
	}
	var wg sync.WaitGroup
	var next atomic.Int64
	for range min(len(jobs), s.opts.Jobs) {
		wg.Go(func() {
			for !s.stopped.Load() {
				j := int(next.Add(1)) - 1
				if j >= len(jobs) {
					return
				}
				indices := jobs[j]
				s.run(indices, 0, nil)
			}
		})
	}
	wg.Wait()
}

func RunSuite(o RunOptions) (r *ir.TestReport, code int, err error) {
	start := time.Now()
	if o.Target == "" {
		o.Target = "."
	}
	if o.Seed == 0 {
		o.Seed = 1
	}
	if o.Trials == 0 {
		o.Trials = 32
	}
	if o.Shrink == 0 {
		o.Shrink = 1000
	}
	if o.Jobs == 0 {
		o.Jobs = runtime.GOMAXPROCS(0)
	}
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Second
	}
	explicit := o.PropertyOnly || len(o.Tiers) > 0 || len(o.Tags) > 0 || len(o.ExcludeTags) > 0 || o.Filter != nil
	if len(o.Tiers) == 0 {
		o.Tiers = []ir.TestTier{ir.TierUnit}
	}
	r = &ir.TestReport{Schema: ir.TestSchema, Target: o.Target, Seed: o.Seed, SeedStr: strconv.FormatUint(o.Seed, 10)}
	defer func() {
		r.DurationMS = float64(time.Since(start)) / 1e6
		if err != nil && len(r.Diagnostics) == 0 {
			r.Diagnostics = append(r.Diagnostics, err.Error())
		}
		if o.JUnitPath != "" {
			if writeErr := writeJUnit(o.JUnitPath, r); writeErr != nil {
				code = 3
				err = writeErr
				r.Diagnostics = append(r.Diagnostics, err.Error())
			}
		}
	}()
	if o.Trials < 0 || o.Jobs < 0 || o.Shrink < 0 || o.Timeout < 0 {
		return r, 2, fmt.Errorf("negative run option")
	}
	for _, t := range o.Tiers {
		if t != ir.TierUnit && t != ir.TierIntegration && t != ir.TierE2E {
			return r, 2, fmt.Errorf("invalid tier %q", t)
		}
	}
	all, ds, err := Discover(o)
	if err != nil {
		for _, d := range ds {
			r.Diagnostics = append(r.Diagnostics, fmt.Sprintf("%s %d:%d %s", d.Code, d.Line, d.Col, d.Message))
		}
		if _, ok := err.(*fs.PathError); ok {
			return r, 3, err
		}
		return r, 1, err
	}
	var selected []DiscoveredCase
	var ids []string
	for _, c := range all {
		if !o.selected(c) {
			continue
		}
		selected = append(selected, c)
		ids = append(ids, c.ID)
		item := ir.CaseReport{ID: c.ID, Kind: c.Kind, Tier: c.Tier, File: c.File, Line: c.Line, Tags: c.Tags, Origins: c.Origins, Seed: o.Seed, SeedStr: r.SeedStr, Status: "skipped", Verdict: ir.VerdictSkipped}
		if o.ListOnly {
			r.Descriptors = append(r.Descriptors, c.TestDescriptor)
		} else if !c.Skip {
			item.Status = ""
			item.Verdict = ""
		}
		r.Reports = append(r.Reports, item)
	}
	if len(ids) == 0 && explicit {
		return r, 2, fmt.Errorf("no tests matched selection")
	}
	if o.ListOnly {
		return r, 0, nil
	}
	s := scheduler{opts: o, cases: selected, reports: r.Reports}
	s.schedule()
	var executed []string
	for i := range r.Reports {
		item := &r.Reports[i]
		if item.Status == "" {
			if !s.stopped.Load() {
				continue
			}
			item.Status = "skipped"
			item.Verdict = ir.VerdictSkipped
			item.Message = "fail-fast"
		}
		executed = append(executed, item.ID)
		switch item.Status {
		case "passed":
			r.Passed++
		case "skipped":
			r.Skipped++
		default:
			r.Failed++
		}
	}
	if err := ir.ReconcileInventory(ids, ids, executed); err != nil {
		return r, 3, err
	}
	if o.ArtifactsDir != "" {
		for i := range r.Reports {
			item := &r.Reports[i]
			if item.Witness == "" {
				continue
			}
			if err := os.MkdirAll(o.ArtifactsDir, 0755); err != nil {
				return r, 3, err
			}
			digest := sha256.Sum256([]byte(item.ID + "\x00" + item.Witness))
			path := filepath.Join(o.ArtifactsDir, fmt.Sprintf("%x.kdv", digest))
			if err := os.WriteFile(path, []byte(item.Witness+"\n"), 0644); err != nil {
				return r, 3, err
			}
			item.Artifact = path
		}
	}
	if r.Failed > 0 {
		return r, 1, nil
	}
	return r, 0, nil
}

func MarshalJSON(r *ir.TestReport) ([]byte, error) { return json.Marshal(r) }
func FormatText(r *ir.TestReport) string {
	var b strings.Builder
	listing := len(r.Reports) > 0 && r.Passed+r.Skipped+r.Failed == 0
	for _, c := range r.Reports {
		if listing {
			fmt.Fprintln(&b, c.ID)
			continue
		}
		label := map[string]string{"failed": "FAIL", "passed": "PASS", "skipped": "SKIP", "error": "ERROR"}[c.Status]
		name := c.ID
		if parts := strings.SplitN(c.ID, "/", 3); c.Kind == ir.KindTable && len(parts) == 3 {
			name = parts[2]
		}
		fmt.Fprintf(&b, "%s %s  %s:%d\n", label, name, c.File, c.Line)
		if c.Kind == ir.KindProperty {
			fmt.Fprintf(&b, "  %s (%d accepted, %d rejected, %d attempted)\n", c.Verdict, c.Accepted, c.Rejected, c.Attempted)
		}
		if c.Message != "" {
			fmt.Fprintln(&b, " ", c.Message)
		}
		if c.Expected != "" || c.Actual != "" {
			fmt.Fprintf(&b, "  expected  %s\n  actual    %s\n", c.Expected, c.Actual)
		}
		if c.Delta != "" {
			fmt.Fprintln(&b, "  delta    ", c.Delta)
		}
		if c.Witness != "" {
			fmt.Fprintln(&b, "  witness  ", c.Witness)
		}
	}
	for _, d := range r.Diagnostics {
		fmt.Fprintln(&b, d)
	}
	if !listing {
		fmt.Fprintf(&b, "%d passed, %d failed, %d skipped\n", r.Passed, r.Failed, r.Skipped)
	}
	return b.String()
}

func writeJUnit(path string, r *ir.TestReport) error {
	type item struct {
		Name    string  `xml:"name,attr"`
		Time    float64 `xml:"time,attr"`
		Failure *string `xml:"failure,omitempty"`
		Error   *string `xml:"error,omitempty"`
		Skipped *string `xml:"skipped,omitempty"`
		Output  string  `xml:"system-out"`
	}
	type suite struct {
		Name     string `xml:"name,attr"`
		Tests    int    `xml:"tests,attr"`
		Failures int    `xml:"failures,attr"`
		Errors   int    `xml:"errors,attr"`
		Skipped  int    `xml:"skipped,attr"`
		Cases    []item `xml:"testcase"`
	}
	var doc struct {
		XMLName xml.Name `xml:"testsuites"`
		Suites  []*suite `xml:"testsuite"`
	}
	groups := map[string]*suite{}
	for _, c := range r.Reports {
		pkg, _, _ := strings.Cut(c.ID, "/")
		g := groups[pkg]
		if g == nil {
			g = &suite{Name: pkg}
			groups[pkg] = g
			doc.Suites = append(doc.Suites, g)
		}
		it := item{Name: c.ID, Time: c.DurationMS / 1000, Output: fmt.Sprintf("%s seed=%s %s %s", c.Verdict, c.SeedStr, c.Witness, c.Artifact)}
		msg := fmt.Sprintf("%s:%d %s expected %s actual %s", c.File, c.Line, c.Message, c.Expected, c.Actual)
		switch c.Status {
		case "failed":
			it.Failure = &msg
			g.Failures++
		case "error":
			it.Error = &msg
			g.Errors++
		case "skipped":
			it.Skipped = &c.Message
			g.Skipped++
		}
		g.Tests++
		g.Cases = append(g.Cases, it)
	}
	if len(r.Diagnostics) > 0 {
		msg := strings.Join(r.Diagnostics, "\n")
		doc.Suites = append(doc.Suites, &suite{Name: r.Target, Tests: 1, Errors: 1, Cases: []item{{Name: "discovery", Error: &msg}}})
	}
	data, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
