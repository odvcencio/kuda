package verify

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// Options configures `VerifyModule` (`kuda verify` / `kuda test`).
type Options struct {
	Seed             uint64
	Trials           int
	MaxStepsPerTrial int
	MaxShrinkReplays int
	ReplayToken      string
	Filter           string // Optional substring filter on verify/test name
	IncludeTests     bool   // Also execute `test "..."` functions alongside `verify "..."`
	EmitTLADir       string // Optional directory for `--emit-tla <dir>` (.tla + .cfg)
	EmitLeanDir      string // Optional directory for `--emit-lean <dir>` (.lean)
}

// ModuleReport aggregates results for all `verify` (and optional `test`) entries in an `ir.Module`.
type ModuleReport struct {
	PowerCuts int `json:"power_cuts,omitempty"`

	Package  string              `json:"package"`
	Source   string              `json:"source,omitempty"`
	Duration time.Duration       `json:"duration_ns"`
	Passed   int                 `json:"passed"`
	Failed   int                 `json:"failed"`
	Reports  []ProofReport       `json:"reports"`
	Ledger   *VerificationLedger `json:"ledger,omitempty"`
	TLAFiles []string            `json:"tla_files,omitempty"`
	LeanFile string              `json:"lean_file,omitempty"`
}

// OK reports whether every executed spec passed with zero violations and at least one spec ran.
func (mr *ModuleReport) OK() bool {
	return mr.Failed == 0 && len(mr.Reports) > 0
}

// Format renders the full `kuda verify` suite summary.
func (mr *ModuleReport) Format() string {
	var sb strings.Builder
	for _, rep := range mr.Reports {
		sb.WriteString(rep.Format())
	}
	fmt.Fprintf(&sb, "verify %s: %d passed, %d failed (%.2fms)\n",
		mr.Package, mr.Passed, mr.Failed, float64(mr.Duration.Microseconds())/1000.0)
	return sb.String()
}

// VerifyModule discovers and executes all `verify` blocks (and `test` blocks when
// `opts.IncludeTests` is true) in `mod` hermetically over Kuda's Typed MIR,
// automatically shrinking any failed invariant, `assert`, or `fail` down to a
// ShortLex-minimal witness with an `lcv1_` replay token and `/acid/trace` snapshot.
func VerifyModule(mod *ir.Module, opts Options) (*ModuleReport, error) {
	return verifyModule(mod, opts, nil)
}

func verifyModule(mod *ir.Module, opts Options, sim *SimConfig) (*ModuleReport, error) {
	if mod == nil {
		return nil, fmt.Errorf("verify: nil ir.Module")
	}
	start := time.Now()
	out := &ModuleReport{
		Package: mod.Package,
		Source:  mod.SourceFile,
	}

	type targetEntry struct {
		name   string
		fn     *ir.Func
		trials int
		isTest bool
	}
	seenFn := make(map[string]bool)
	var entries []targetEntry

	for _, vs := range mod.Verifies {
		if vs.IsTest && !opts.IncludeTests {
			continue
		}
		if opts.Filter != "" && !strings.Contains(vs.Name, opts.Filter) && !strings.Contains(vs.FuncName, opts.Filter) {
			continue
		}
		fn := mod.FuncByName(vs.FuncName)
		if fn == nil {
			fn = mod.FuncByName(vs.Name)
		}
		if fn == nil {
			continue
		}
		seenFn[fn.Name] = true
		trials := opts.Trials
		if trials <= 0 {
			if vs.IsTest {
				trials = 1
			} else if vs.Seeds > 0 {
				trials = vs.Seeds
			} else {
				trials = 64
			}
		}
		entries = append(entries, targetEntry{
			name:   vs.Name,
			fn:     fn,
			trials: trials,
			isTest: vs.IsTest,
		})
	}

	for _, fn := range mod.Funcs {
		if seenFn[fn.Name] {
			continue
		}
		if !fn.IsVerify && !(opts.IncludeTests && fn.IsTest) && !(sim != nil && sim.selectsFunction(fn)) {
			continue
		}
		if opts.Filter != "" && !strings.Contains(fn.Name, opts.Filter) {
			continue
		}
		trials := opts.Trials
		if trials <= 0 {
			if fn.IsTest && !fn.IsVerify {
				trials = 1
			} else {
				trials = 64
			}
		}
		entries = append(entries, targetEntry{
			name:   fn.Name,
			fn:     fn,
			trials: trials,
			isTest: fn.IsTest && !fn.IsVerify,
		})
	}

	for _, ent := range entries {
		if sim != nil {
			if sim.FuncName != "" && sim.FuncName != ent.name && sim.FuncName != ent.fn.Name {
				continue
			}
			if sim.Filter != nil && !sim.Filter.MatchString(ent.name) && !sim.Filter.MatchString(ent.fn.Name) {
				continue
			}
		}
		first := true
		pOpts := PropertyOptions{
			Name:             ent.name,
			Seed:             opts.Seed,
			Trials:           ent.trials,
			MaxShrinkReplays: opts.MaxShrinkReplays,
			ReplayToken:      opts.ReplayToken,
			LockFailureID:    true,
		}
		rep := runPropertyWithAcid(pOpts, func(t *Tape) (string, error) {
			vm := newMirVM(mod, t, opts.MaxStepsPerTrial)
			// Count the original trial, not the additional runs used for shrinking.
			if first || !t.replaying {
				first = false
				defer func() { out.PowerCuts += vm.powerCuts }()
			}
			err := vm.execVerifyRoot(ent.fn)
			if err != nil {
				if vm.failAcidSnap != "" {
					return vm.failAcidSnap, err
				}
				return vm.ns.DumpAcidSnapshot(), err
			}
			return "", nil
		})
		out.Reports = append(out.Reports, rep)
		if rep.Verdict.OK() {
			out.Passed++
		} else {
			out.Failed++
		}
	}

	out.Ledger = DischargeModule(mod)
	out.Ledger.RecordExplore(0, 0, out.Reports...)

	if opts.EmitTLADir != "" {
		files, err := ExportModuleTLA(mod, opts.EmitTLADir)
		if err != nil {
			return nil, err
		}
		out.TLAFiles = files
	}
	if opts.EmitLeanDir != "" {
		leanBundle, err := EmitModuleLean(mod, out.Ledger)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(opts.EmitLeanDir, 0o755); err != nil {
			return nil, fmt.Errorf("verify: create Lean 4 output dir %q: %w", opts.EmitLeanDir, err)
		}
		leanPath := filepath.Join(opts.EmitLeanDir, leanBundle.Filename)
		if err := os.WriteFile(leanPath, []byte(leanBundle.Source), 0o644); err != nil {
			return nil, fmt.Errorf("verify: write %q: %w", leanPath, err)
		}
		out.LeanFile = leanPath
	}

	out.Duration = time.Since(start)
	return out, nil
}

// ── Hermetic Typed MIR Interpreter ────────────────────────────────────────────

type valKind uint8

const (
	vkVoid valKind = iota
	vkBool
	vkInt   // all signed/unsigned integers, Fids, Idx<T>, physical units, linear pointers
	vkFloat // f32 / f64
	vkStr
	vkBytes // []u8 / slice view into linear memory or standalone buffer
	vkArray // []mirVal
	vkStruct
	vkEnum
	vkChan
	vkMemFs
	vkSimClock
)

type mirChan struct {
	cap   int
	queue []mirVal
}

type mirVal struct {
	kind   valKind
	b      bool
	u      uint64
	hi     uint64 // high 64-bit limb for i128/u128 values
	f      float64
	s      string
	bytes  []byte
	memPtr uint32
	memLen uint32
	inMem  bool
	elems  []mirVal
	fields map[string]mirVal
	tyName string
	tag    int64
	variant string
	ch     *mirChan
	fs     *FaultyMemFs
	clk    *VirtualClock
	isFail bool // Result error payload
	isRes  bool // typed error-set result
	resTag uint32
	resVal *mirVal
}

type ctrlFlow uint8

const (
	cfNone ctrlFlow = iota
	cfReturn
	cfFail
	cfBreak
	cfContinue
)

type mirVM struct {
	powerCuts    int
	mod          *ir.Module
	tape         *Tape
	ns           *Namespace
	failAcidSnap string
	mem          []byte
	arenaSP      uint32
	globals      map[int]mirVal
	consts       map[string]mirVal
	stepsLeft    int
}

func (vm *mirVM) powerCut(fs *FaultyMemFs) {
	fs.SimulatePowerCut()
	vm.powerCuts++
}

func newMirVM(mod *ir.Module, t *Tape, maxSteps int) *mirVM {
	if maxSteps <= 0 {
		maxSteps = 500_000
	}
	pages := mod.MemoryPages
	if pages < 4 {
		pages = 4 // 256 KiB default linear memory for verify arenas
	}
	memSize := int(pages) * 65536
	mem := make([]byte, memSize)
	if len(mod.Data) > 0 && int(mod.DataBase)+len(mod.Data) <= len(mem) {
		copy(mem[mod.DataBase:], mod.Data)
	}
	sp := mod.HostScratchBase
	if sp < mod.DataBase+uint32(len(mod.Data))+64 {
		sp = ir.AlignUp(mod.DataBase+uint32(len(mod.Data))+64, 16)
	}
	if sp == 0 {
		sp = 4096
	}

	ns := NewNamespace()
	// Pre-mount default hermetic `/fs` and `/clock` so verify blocks that don't
	// explicitly `rfork` still never touch the host OS!
	defaultFs := NewFaultyMemFs(t.Seed(), FaultPolicy{})
	defaultFs.AttachTape(t)
	defaultClk := NewVirtualClock(1_000_000_000)
	ns.MountMemFs("/fs", defaultFs, MountRepl)
	ns.MountClock("/clock", defaultClk, MountRepl)

	vm := &mirVM{
		mod:       mod,
		tape:      t,
		ns:        ns,
		mem:       mem,
		arenaSP:   sp,
		globals:   make(map[int]mirVal, len(mod.Globals)),
		consts:    make(map[string]mirVal, len(mod.Consts)),
		stepsLeft: maxSteps,
	}
	for _, c := range mod.Consts {
		vm.consts[c.Name] = constToVal(c)
	}
	for _, g := range mod.Globals {
		vm.globals[g.ID] = globalToVal(g)
	}
	return vm
}

func constToVal(c *ir.ConstDef) mirVal {
	switch {
	case c.Type.IsFloat():
		return mirVal{kind: vkFloat, f: c.ValF64}
	case c.Type.Kind == ir.TypeStr:
		return mirVal{kind: vkStr, s: c.ValStr}
	case len(c.ValBytes) > 0:
		return mirVal{kind: vkBytes, bytes: append([]byte(nil), c.ValBytes...)}
	case c.Type.Kind == ir.TypeBool:
		return mirVal{kind: vkBool, b: c.ValU64 != 0 || c.ValI64 != 0}
	case c.Type.IsSigned():
		return mirVal{kind: vkInt, u: uint64(c.ValI64)}
	default:
		return mirVal{kind: vkInt, u: c.ValU64}
	}
}

func globalToVal(g *ir.Global) mirVal {
	switch {
	case g.Type.IsFloat():
		return mirVal{kind: vkFloat, f: g.InitF64}
	case g.Type.Kind == ir.TypeStr:
		return mirVal{kind: vkStr, s: g.InitStr}
	case len(g.InitBytes) > 0:
		return mirVal{kind: vkBytes, bytes: append([]byte(nil), g.InitBytes...)}
	case g.Type.Kind == ir.TypeBool:
		return mirVal{kind: vkBool, b: g.InitU64 != 0}
	default:
		return mirVal{kind: vkInt, u: g.InitU64}
	}
}

func (vm *mirVM) chargeStep() error {
	vm.stepsLeft--
	if vm.stepsLeft <= 0 {
		return FailTagged("step_budget_exceeded", "verify execution exceeded step budget")
	}
	return nil
}

func (vm *mirVM) execVerifyRoot(fn *ir.Func) error {
	args := make([]mirVal, len(fn.Params))
	for i, p := range fn.Params {
		args[i] = vm.arbitraryForType(p.Type)
	}
	res, err := vm.callFunc(fn, args)
	if err != nil {
		return err
	}
	if res.isFail {
		return FailTagged("uncaught_fail", "verify root %s failed with error value %v", fn.Name, res.format())
	}
	if fn.Ret.Kind == ir.TypeBool && !res.b {
		return FailTagged("property_false", "verify predicate %s returned false", fn.Name)
	}
	return nil
}

func (vm *mirVM) arbitraryForType(ty ir.Type) mirVal {
	switch ty.EffectiveKind() {
	case ir.TypeBool:
		return mirVal{kind: vkBool, b: vm.tape.DrawBool()}
	case ir.TypeU8:
		return mirVal{kind: vkInt, u: vm.tape.DrawRange(0, math.MaxUint8)}
	case ir.TypeU16:
		return mirVal{kind: vkInt, u: vm.tape.DrawRange(0, math.MaxUint16)}
	case ir.TypeU32:
		return mirVal{kind: vkInt, u: vm.tape.DrawRange(0, math.MaxUint32)}
	case ir.TypeU64, ir.TypeUsize:
		return mirVal{kind: vkInt, u: vm.tape.DrawU64()}
	case ir.TypeI8:
		return mirVal{kind: vkInt, u: uint64(vm.tape.DrawIntRange(math.MinInt8, math.MaxInt8))}
	case ir.TypeI16:
		return mirVal{kind: vkInt, u: uint64(vm.tape.DrawIntRange(math.MinInt16, math.MaxInt16))}
	case ir.TypeI32:
		return mirVal{kind: vkInt, u: uint64(vm.tape.DrawIntRange(math.MinInt32, math.MaxInt32))}
	case ir.TypeI64, ir.TypeIsize:
		if ty.Kind == ir.TypeDuration {
			return mirVal{kind: vkInt, u: vm.tape.DrawRange(0, 60_000_000_000)} // 0..60s
		}
		return mirVal{kind: vkInt, u: uint64(vm.tape.DrawIntRange(-1_000_000, 1_000_000))}
	case ir.TypeF32, ir.TypeF64:
		v := float64(vm.tape.DrawIntRange(-100_000, 100_000)) / 100.0
		return mirVal{kind: vkFloat, f: v}
	case ir.TypeStr:
		return mirVal{kind: vkStr, s: vm.tape.DrawASCII(24)}
	case ir.TypeSlice:
		if ty.Elem != nil && ty.Elem.Kind == ir.TypeU8 {
			return mirVal{kind: vkBytes, bytes: vm.tape.DrawBytes(64)}
		}
		n := int(vm.tape.DrawRange(0, 16))
		elems := make([]mirVal, n)
		if ty.Elem != nil {
			for i := 0; i < n; i++ {
				elems[i] = vm.arbitraryForType(*ty.Elem)
			}
		}
		return mirVal{kind: vkArray, elems: elems}
	case ir.TypeStruct:
		if sd := vm.mod.StructByName(ty.Name); sd != nil {
			flds := make(map[string]mirVal, len(sd.Fields))
			for _, fld := range sd.Fields {
				flds[fld.Name] = vm.arbitraryForType(fld.Type)
			}
			return mirVal{kind: vkStruct, tyName: sd.Name, fields: flds}
		}
	case ir.TypeTuple:
		flds := make(map[string]mirVal, len(ty.Fields))
		for i, ft := range ty.Fields {
			flds[fmt.Sprintf("f%d", i)] = vm.arbitraryForType(ft)
		}
		return mirVal{kind: vkStruct, tyName: ty.String(), fields: flds}
	}
	if ty.Kind == ir.TypeEnum {
		if ed := vm.mod.EnumByName(ty.Name); ed != nil && len(ed.Variants) > 0 {
			v := ed.Variants[vm.tape.Pick(len(ed.Variants))]
			var pay []mirVal
			for _, pt := range v.PayloadTypes {
				pay = append(pay, vm.arbitraryForType(pt))
			}
			for _, pf := range v.PayloadFields {
				pay = append(pay, vm.arbitraryForType(pf.Type))
			}
			return mirVal{kind: vkEnum, tyName: ed.Name, variant: v.Name, tag: v.Discriminant, elems: pay}
		}
	}
	return mirVal{kind: vkInt, u: vm.tape.DrawU64()}
}

func (vm *mirVM) callFunc(fn *ir.Func, args []mirVal) (mirVal, error) {
	if err := vm.chargeStep(); err != nil {
		return mirVal{}, err
	}
	locals := make(map[int]mirVal, len(fn.Params)+len(fn.Locals)+4)
	for i, p := range fn.Params {
		if i < len(args) {
			locals[p.ID] = args[i]
		} else {
			locals[p.ID] = zeroVal(p.Type, vm.mod)
		}
	}
	for _, l := range fn.Locals {
		locals[l.ID] = zeroVal(l.Type, vm.mod)
	}

	var defers [][]ir.Stmt
	cf, val, err := vm.execBlock(fn.Body, locals, &defers)
	// Execute deferred statements in LIFO order before returning!
	for i := len(defers) - 1; i >= 0; i-- {
		var nestedDefers [][]ir.Stmt
		_, _, derr := vm.execBlock(defers[i], locals, &nestedDefers)
		if err == nil && derr != nil {
			err = derr
		}
	}
	if err != nil {
		return mirVal{}, err
	}
	if cf == cfFail {
		val.isFail = true
		return val, nil
	}
	return val, nil
}

func zeroVal(ty ir.Type, mod *ir.Module) mirVal {
	switch ty.Kind {
	case ir.TypeVoid:
		return mirVal{kind: vkVoid}
	case ir.TypeBool:
		return mirVal{kind: vkBool}
	case ir.TypeF32, ir.TypeF64:
		return mirVal{kind: vkFloat}
	case ir.TypeStr:
		return mirVal{kind: vkStr}
	case ir.TypeSlice:
		if ty.Elem != nil && ty.Elem.Kind == ir.TypeU8 {
			return mirVal{kind: vkBytes}
		}
		return mirVal{kind: vkArray}
	case ir.TypeArray:
		elems := make([]mirVal, ty.ArrayLen)
		if ty.Elem != nil {
			for i := range elems {
				elems[i] = zeroVal(*ty.Elem, mod)
			}
		}
		return mirVal{kind: vkArray, elems: elems}
	case ir.TypeStruct:
		flds := make(map[string]mirVal)
		if mod != nil {
			if sd := mod.StructByName(ty.Name); sd != nil {
				for _, f := range sd.Fields {
					if f.HasDefault {
						flds[f.Name] = mirVal{kind: vkInt, u: f.DefaultU64}
					} else {
						flds[f.Name] = zeroVal(f.Type, mod)
					}
				}
			}
		}
		return mirVal{kind: vkStruct, tyName: ty.Name, fields: flds}
	case ir.TypeTuple:
		flds := make(map[string]mirVal, len(ty.Fields))
		for i, ft := range ty.Fields {
			flds[fmt.Sprintf("f%d", i)] = zeroVal(ft, mod)
		}
		return mirVal{kind: vkStruct, tyName: ty.String(), fields: flds}
	default:
		return mirVal{kind: vkInt}
	}
}

func (vm *mirVM) execBlock(stmts []ir.Stmt, locals map[int]mirVal, defers *[][]ir.Stmt) (ctrlFlow, mirVal, error) {
	for _, st := range stmts {
		if err := vm.chargeStep(); err != nil {
			return cfNone, mirVal{}, err
		}
		switch s := st.(type) {
		case *ir.LocalSet:
			v, cf, err := vm.evalExpr(s.Val, locals)
			if err != nil || cf != cfNone {
				return cf, v, err
			}
			locals[s.LocalID] = v

		case *ir.GlobalSet:
			v, cf, err := vm.evalExpr(s.Val, locals)
			if err != nil || cf != cfNone {
				return cf, v, err
			}
			vm.globals[s.GlobalID] = v

		case *ir.FieldSet:
			val, cf, err := vm.evalExpr(s.Val, locals)
			if err != nil || cf != cfNone {
				return cf, val, err
			}
			if lg, ok := s.Base.(*ir.LocalGet); ok {
				cur := locals[lg.LocalID]
				if cur.fields == nil {
					cur.fields = make(map[string]mirVal)
				}
				cur.fields[s.Field] = val
				locals[lg.LocalID] = cur
			} else {
				base, bcf, berr := vm.evalExpr(s.Base, locals)
				if berr != nil || bcf != cfNone {
					return bcf, base, berr
				}
				if base.fields != nil {
					base.fields[s.Field] = val
				}
			}

		case *ir.IndexSet:
			idx, icf, ierr := vm.evalExpr(s.Index, locals)
			if ierr != nil || icf != cfNone {
				return icf, idx, ierr
			}
			val, vcf, verr := vm.evalExpr(s.Val, locals)
			if verr != nil || vcf != cfNone {
				return vcf, val, verr
			}
			base, bcf, berr := vm.evalExpr(s.Base, locals)
			if berr != nil || bcf != cfNone {
				return bcf, base, berr
			}
			i := int(idx.u)
			switch base.kind {
			case vkBytes:
				if base.inMem {
					if i < 0 || uint32(i) >= base.memLen {
						return cfNone, mirVal{}, FailTagged("bounds_check", "slice index %d out of bounds (len=%d)", i, base.memLen)
					}
					vm.mem[int(base.memPtr)+i] = byte(val.u)
				} else {
					if i < 0 || i >= len(base.bytes) {
						return cfNone, mirVal{}, FailTagged("bounds_check", "slice index %d out of bounds (len=%d)", i, len(base.bytes))
					}
					base.bytes[i] = byte(val.u)
				}
			case vkArray:
				if i < 0 || i >= len(base.elems) {
					return cfNone, mirVal{}, FailTagged("bounds_check", "array index %d out of bounds (len=%d)", i, len(base.elems))
				}
				base.elems[i] = val
			}

		case *ir.MemStore:
			addr, acf, aerr := vm.evalExpr(s.Addr, locals)
			if aerr != nil || acf != cfNone {
				return acf, addr, aerr
			}
			val, vcf, verr := vm.evalExpr(s.Val, locals)
			if verr != nil || vcf != cfNone {
				return vcf, val, verr
			}
			if err := vm.storeLinear(uint32(addr.u)+s.Offset, s.Kind, val); err != nil {
				return cfNone, mirVal{}, err
			}

		case *ir.MemCopy:
			dst, dcf, derr := vm.evalExpr(s.Dst, locals)
			if derr != nil || dcf != cfNone {
				return dcf, dst, derr
			}
			src, scf, serr := vm.evalExpr(s.Src, locals)
			if serr != nil || scf != cfNone {
				return scf, src, serr
			}
			ln, lcf, lerr := vm.evalExpr(s.Len, locals)
			if lerr != nil || lcf != cfNone {
				return lcf, ln, lerr
			}
			n := int(ln.u)
			dOff, sOff := int(dst.u), int(src.u)
			if dOff < 0 || sOff < 0 || dOff+n > len(vm.mem) || sOff+n > len(vm.mem) {
				return cfNone, mirVal{}, FailTagged("mem_oob", "MemCopy out of linear memory bounds")
			}
			copy(vm.mem[dOff:dOff+n], vm.mem[sOff:sOff+n])

		case *ir.MemZero:
			dst, dcf, derr := vm.evalExpr(s.Dst, locals)
			if derr != nil || dcf != cfNone {
				return dcf, dst, derr
			}
			ln, lcf, lerr := vm.evalExpr(s.Len, locals)
			if lerr != nil || lcf != cfNone {
				return lcf, ln, lerr
			}
			n := int(ln.u)
			dOff := int(dst.u)
			if dOff < 0 || dOff+n > len(vm.mem) {
				return cfNone, mirVal{}, FailTagged("mem_oob", "MemZero out of linear memory bounds")
			}
			clear(vm.mem[dOff : dOff+n])

		case *ir.HostSetProp:
			val, cf, err := vm.evalExpr(s.Val, locals)
			if err != nil || cf != cfNone {
				return cf, val, err
			}
			cur := locals[s.ObjLocalID]
			if cur.fields == nil {
				cur.fields = make(map[string]mirVal)
				cur.kind = vkStruct
			}
			cur.fields[s.Prop] = val
			locals[s.ObjLocalID] = cur

		case *ir.HostSetIndex:
			idx, icf, ierr := vm.evalExpr(s.Index, locals)
			if ierr != nil || icf != cfNone {
				return icf, idx, ierr
			}
			val, vcf, verr := vm.evalExpr(s.Val, locals)
			if verr != nil || vcf != cfNone {
				return vcf, val, verr
			}
			cur := locals[s.ObjLocalID]
			i := int(idx.u)
			if cur.kind == vkBytes {
				b := vm.resolveBytesMut(cur)
				if i < 0 || i >= len(b) {
					return cfNone, mirVal{}, FailTagged("bounds_check", "slice index %d out of bounds (len=%d)", i, len(b))
				}
				b[i] = byte(val.u)
			} else if cur.kind == vkArray {
				if i < 0 || i >= len(cur.elems) {
					return cfNone, mirVal{}, FailTagged("bounds_check", "array index %d out of bounds (len=%d)", i, len(cur.elems))
				}
				cur.elems[i] = val
			}

		case *ir.If:
			cond, ccf, cerr := vm.evalExpr(s.Cond, locals)
			if cerr != nil || ccf != cfNone {
				return ccf, cond, cerr
			}
			branch := s.Else
			if cond.truthy() {
				branch = s.Then
			}
			if len(branch) > 0 {
				cf, val, err := vm.execBlock(branch, locals, defers)
				if err != nil || cf != cfNone {
					return cf, val, err
				}
			}

		case *ir.While:
			for {
				cond, ccf, cerr := vm.evalExpr(s.Cond, locals)
				if cerr != nil || ccf != cfNone {
					return ccf, cond, cerr
				}
				if !cond.truthy() {
					break
				}
				cf, val, err := vm.execBlock(s.Body, locals, defers)
				if err != nil {
					return cfNone, mirVal{}, err
				}
				if cf == cfBreak {
					break
				}
				if cf == cfContinue {
					continue
				}
				if cf != cfNone {
					return cf, val, nil
				}
			}

		case *ir.ForRange:
			lo, lcf, lerr := vm.evalExpr(s.Start, locals)
			if lerr != nil || lcf != cfNone {
				return lcf, lo, lerr
			}
			hi, hcf, herr := vm.evalExpr(s.End, locals)
			if herr != nil || hcf != cfNone {
				return hcf, hi, herr
			}
			cur := int64(lo.u)
			end := int64(hi.u)
			for (s.Inclusive && cur <= end) || (!s.Inclusive && cur < end) {
				locals[s.ItemID] = mirVal{kind: vkInt, u: uint64(cur)}
				cf, val, err := vm.execBlock(s.Body, locals, defers)
				if err != nil {
					return cfNone, mirVal{}, err
				}
				if cf == cfBreak {
					break
				}
				if cf != cfNone && cf != cfContinue {
					return cf, val, nil
				}
				cur++
			}

		case *ir.Switch:
			scr, scf, serr := vm.evalExpr(s.Scrutinee, locals)
			if serr != nil || scf != cfNone {
				return scf, scr, serr
			}
			tag := int64(scr.u)
			if scr.kind == vkEnum {
				tag = scr.tag
			}
			matched := false
			for _, c := range s.Cases {
				for _, tv := range c.TagValues {
					if tv == tag {
						matched = true
						break
					}
				}
				if matched {
					cf, val, err := vm.execBlock(c.Body, locals, defers)
					if err != nil || cf != cfNone {
						return cf, val, err
					}
					break
				}
			}
			if !matched && len(s.Default) > 0 {
				cf, val, err := vm.execBlock(s.Default, locals, defers)
				if err != nil || cf != cfNone {
					return cf, val, err
				}
			}

		case *ir.Break:
			return cfBreak, mirVal{}, nil
		case *ir.Continue:
			return cfContinue, mirVal{}, nil

		case *ir.Return:
			if s.Val == nil {
				return cfReturn, mirVal{kind: vkVoid}, nil
			}
			v, cf, err := vm.evalExpr(s.Val, locals)
			if err != nil || cf != cfNone {
				return cf, v, err
			}
			return cfReturn, v, nil

		case *ir.Fail:
			v, cf, err := vm.evalExpr(s.Val, locals)
			if err != nil || cf != cfNone {
				return cf, v, err
			}
			if v.isRes {
				return cfFail, v, nil
			}
			v.isFail = true
			return cfFail, v, nil

		case *ir.TraceAppend:
			bv, cf, err := vm.evalExpr(s.Buffer, locals)
			if err != nil || cf != cfNone {
				return cf, bv, err
			}
			vm.applyTraceAppend(bv, s.Text)

		case *ir.Defer:
			*defers = append(*defers, s.Body)

		case *ir.ArenaBlock:
			capV, ccf, cerr := vm.evalExpr(s.Capacity, locals)
			if cerr != nil || ccf != cfNone {
				return ccf, capV, cerr
			}
			savedSP := vm.arenaSP
			capBytes := uint32(capV.u)
			base := ir.AlignUp(vm.arenaSP, 16)
			if int(base+capBytes) > len(vm.mem) {
				needed := int(base+capBytes) + 65536
				grown := make([]byte, needed)
				copy(grown, vm.mem)
				vm.mem = grown
			}
			locals[s.LocalID] = mirVal{
				kind:   vkBytes,
				inMem:  true,
				memPtr: base,
				memLen: capBytes,
				u:      uint64(base),
			}
			vm.arenaSP = base + capBytes
			cf, val, err := vm.execBlock(s.Body, locals, defers)
			vm.arenaSP = savedSP
			if err != nil || cf != cfNone {
				return cf, val, err
			}

		case *ir.RforkBlock:
			var flags uint64 = 1 // default NS_CLEAN in verify
			if s.Flags != nil {
				fv, fcf, ferr := vm.evalExpr(s.Flags, locals)
				if ferr != nil || fcf != cfNone {
					return fcf, fv, ferr
				}
				flags = fv.u
			}
			savedNS := vm.ns
			vm.ns = savedNS.ForkMountTable(flags != 0)
			cf, val, err := vm.execBlock(s.Body, locals, defers)
			if (err != nil || cf == cfFail) && vm.failAcidSnap == "" {
				vm.failAcidSnap = vm.ns.DumpAcidSnapshot()
			}
			vm.ns = savedNS
			if err != nil || cf != cfNone {
				return cf, val, err
			}

		case *ir.MountStmt:
			src, scf, serr := vm.evalExpr(s.Source, locals)
			if serr != nil || scf != cfNone {
				return scf, src, serr
			}
			tgt, tcf, terr := vm.evalExpr(s.Target, locals)
			if terr != nil || tcf != cfNone {
				return tcf, tgt, terr
			}
			switch src.kind {
			case vkMemFs:
				vm.ns.MountMemFs(tgt.s, src.fs, MountRepl)
			case vkSimClock:
				vm.ns.MountClock(tgt.s, src.clk, MountRepl)
			default:
				return cfNone, mirVal{}, FailTagged("bad_mount", "mount source onto %q is not a synthetic server", tgt.s)
			}

		case *ir.BindStmt:
			src, scf, serr := vm.evalExpr(s.Source, locals)
			if serr != nil || scf != cfNone {
				return scf, src, serr
			}
			tgt, tcf, terr := vm.evalExpr(s.Target, locals)
			if terr != nil || tcf != cfNone {
				return tcf, tgt, terr
			}
			vm.ns.Bind(src.s, tgt.s)

		case *ir.ParBlock:
			// Deterministic Tape-interleaved fork-join schedule!
			order := make([]int, len(s.Branches))
			for i := range order {
				order[i] = i
			}
			for i := len(order) - 1; i > 0; i-- {
				j := vm.tape.Pick(i + 1)
				order[i], order[j] = order[j], order[i]
			}
			for _, bIdx := range order {
				cf, val, err := vm.execBlock(s.Branches[bIdx], locals, defers)
				if err != nil || cf != cfNone {
					return cf, val, err
				}
			}

		case *ir.SendStmt:
			chV, ccf, cerr := vm.evalExpr(s.Channel, locals)
			if cerr != nil || ccf != cfNone {
				return ccf, chV, cerr
			}
			val, vcf, verr := vm.evalExpr(s.Val, locals)
			if verr != nil || vcf != cfNone {
				return vcf, val, verr
			}
			if chV.ch == nil {
				return cfNone, mirVal{}, FailTagged("nil_chan", "send on nil channel")
			}
			chV.ch.queue = append(chV.ch.queue, val)

		case *ir.AltBlock:
			var ready []int
			defaultIdx := -1
			for i, arm := range s.Arms {
				if arm.IsDefault {
					defaultIdx = i
					continue
				}
				chV, ccf, cerr := vm.evalExpr(arm.Channel, locals)
				if cerr != nil || ccf != cfNone {
					return ccf, chV, cerr
				}
				if chV.ch == nil {
					continue
				}
				if arm.IsRecv && len(chV.ch.queue) > 0 {
					ready = append(ready, i)
				} else if arm.IsSend && (chV.ch.cap == 0 || len(chV.ch.queue) < chV.ch.cap) {
					ready = append(ready, i)
				}
			}
			chosen := -1
			if len(ready) == 1 {
				chosen = ready[0]
			} else if len(ready) > 1 {
				// Driven by `Tape.Pick` so concurrency races shrink deterministically!
				chosen = ready[vm.tape.Pick(len(ready))]
			} else if defaultIdx >= 0 {
				chosen = defaultIdx
			} else {
				return cfNone, mirVal{}, FailTagged("alt_deadlock", "alt block deadlocked: 0 ready channel arms and no default")
			}
			arm := s.Arms[chosen]
			if arm.IsRecv {
				chV, _, _ := vm.evalExpr(arm.Channel, locals)
				msg := chV.ch.queue[0]
				chV.ch.queue = chV.ch.queue[1:]
				if arm.BindID >= 0 {
					locals[arm.BindID] = msg
				}
			} else if arm.IsSend {
				chV, _, _ := vm.evalExpr(arm.Channel, locals)
				sv, scf, serr := vm.evalExpr(arm.SendVal, locals)
				if serr != nil || scf != cfNone {
					return scf, sv, serr
				}
				chV.ch.queue = append(chV.ch.queue, sv)
			}
			cf, val, err := vm.execBlock(arm.Body, locals, defers)
			if err != nil || cf != cfNone {
				return cf, val, err
			}

		case *ir.CounterAdd:
			// Profiling counter (saturating u64) — does not alter program semantics.
		case *ir.Eval:
			v, cf, err := vm.evalExpr(s.Expr, locals)
			if err != nil || cf != cfNone {
				return cf, v, err
			}
		}
	}
	return cfNone, mirVal{kind: vkVoid}, nil
}

func (vm *mirVM) evalExpr(e ir.Expr, locals map[int]mirVal) (mirVal, ctrlFlow, error) {
	if e == nil {
		return mirVal{kind: vkVoid}, cfNone, nil
	}
	switch ex := e.(type) {
	case *ir.ConstInt:
		return mirVal{kind: vkInt, u: ex.Val}, cfNone, nil
	case *ir.ConstInt128:
		return mirVal{kind: vkInt, u: ex.Bits.Lo, hi: ex.Bits.Hi}, cfNone, nil
	case *ir.ConstFloat:
		return mirVal{kind: vkFloat, f: ex.Val}, cfNone, nil
	case *ir.ConstBool:
		return mirVal{kind: vkBool, b: ex.Val}, cfNone, nil
	case *ir.ConstStr:
		return mirVal{kind: vkStr, s: ex.Val}, cfNone, nil
	case *ir.ConstBytes:
		return mirVal{kind: vkBytes, bytes: append([]byte(nil), ex.Val...)}, cfNone, nil
	case *ir.ConstNull:
		return mirVal{kind: vkVoid}, cfNone, nil
	case *ir.LocalGet:
		return locals[ex.LocalID], cfNone, nil
	case *ir.GlobalGet:
		return vm.globals[ex.GlobalID], cfNone, nil

	case *ir.Unary:
		opd, cf, err := vm.evalExpr(ex.Operand, locals)
		if err != nil || cf != cfNone {
			return opd, cf, err
		}
		switch ex.Op {
		case "!":
			return mirVal{kind: vkBool, b: !opd.truthy()}, cfNone, nil
		case "-":
			if opd.kind == vkFloat {
				return mirVal{kind: vkFloat, f: -opd.f}, cfNone, nil
			}
			if ex.Ty.Is128Bit() {
				n := ir.Uint128{Lo: opd.u, Hi: opd.hi}.Neg()
				return mirVal{kind: vkInt, u: n.Lo, hi: n.Hi}, cfNone, nil
			}
			return mirVal{kind: vkInt, u: uint64(-int64(opd.u))}, cfNone, nil
		case "~":
			if ex.Ty.Is128Bit() {
				return mirVal{kind: vkInt, u: ^opd.u, hi: ^opd.hi}, cfNone, nil
			}
			return mirVal{kind: vkInt, u: ^opd.u}, cfNone, nil
		default:
			return opd, cfNone, nil
		}

	case *ir.Binary:
		if ex.Op == "&&" {
			lv, cf, err := vm.evalExpr(ex.Left, locals)
			if err != nil || cf != cfNone || !lv.truthy() {
				return mirVal{kind: vkBool, b: false}, cf, err
			}
			rv, rcf, rerr := vm.evalExpr(ex.Right, locals)
			return mirVal{kind: vkBool, b: rv.truthy()}, rcf, rerr
		}
		if ex.Op == "||" {
			lv, cf, err := vm.evalExpr(ex.Left, locals)
			if err != nil || cf != cfNone {
				return lv, cf, err
			}
			if lv.truthy() {
				return mirVal{kind: vkBool, b: true}, cfNone, nil
			}
			rv, rcf, rerr := vm.evalExpr(ex.Right, locals)
			return mirVal{kind: vkBool, b: rv.truthy()}, rcf, rerr
		}
		lv, lcf, lerr := vm.evalExpr(ex.Left, locals)
		if lerr != nil || lcf != cfNone {
			return lv, lcf, lerr
		}
		rv, rcf, rerr := vm.evalExpr(ex.Right, locals)
		if rerr != nil || rcf != cfNone {
			return rv, rcf, rerr
		}
		res, berr := evalBinaryVal(ex.Op, lv, rv, ex.Left.Type())
		return res, cfNone, berr

	case *ir.Cast:
		sv, cf, err := vm.evalExpr(ex.Src, locals)
		if err != nil || cf != cfNone {
			return sv, cf, err
		}
		if ex.DstTy.IsFloat() {
			if sv.kind == vkFloat {
				return sv, cfNone, nil
			}
			if ex.Src.Type().Is128Bit() {
				u := ir.Uint128{Lo: sv.u, Hi: sv.hi}
				if ex.Src.Type().IsSigned() {
					return mirVal{kind: vkFloat, f: u.Int128ToFloat(ex.DstTy)}, cfNone, nil
				}
				return mirVal{kind: vkFloat, f: u.Uint128ToFloat(ex.DstTy)}, cfNone, nil
			}
			if ex.Src.Type().IsSigned() {
				return mirVal{kind: vkFloat, f: ir.FloatFromInt(sv.u, true, ex.DstTy)}, cfNone, nil
			}
			return mirVal{kind: vkFloat, f: ir.FloatFromInt(sv.u, false, ex.DstTy)}, cfNone, nil
		}
		if ex.DstTy.Is128Bit() {
			if sv.kind == vkFloat {
				var u ir.Uint128
				var ok bool
				if ex.DstTy.IsSigned() {
					u, ok = ir.FloatToInt128(sv.f)
				} else {
					u, ok = ir.FloatToUint128(sv.f)
				}
				if !ok {
					return mirVal{}, cfNone, FailTagged("float_to_int_overflow", "float-to-128-bit conversion out of range or non-finite")
				}
				return mirVal{kind: vkInt, u: u.Lo, hi: u.Hi}, cfNone, nil
			}
			if ex.Src.Type().Is128Bit() {
				return mirVal{kind: vkInt, u: sv.u, hi: sv.hi}, cfNone, nil
			}
			if ex.Src.Type().IsSigned() {
				u := ir.Uint128FromInt64(int64(sv.u))
				return mirVal{kind: vkInt, u: u.Lo, hi: u.Hi}, cfNone, nil
			}
			return mirVal{kind: vkInt, u: sv.u, hi: 0}, cfNone, nil
		}
		if sv.kind == vkFloat {
			return mirVal{kind: vkInt, u: uint64(int64(sv.f))}, cfNone, nil
		}
		return maskIntWidth(sv.u, ex.DstTy), cfNone, nil

	case *ir.FieldGet:
		base, cf, err := vm.evalExpr(ex.Base, locals)
		if err != nil || cf != cfNone {
			return base, cf, err
		}
		if ex.Field == "len" {
			return mirVal{kind: vkInt, u: uint64(base.sliceLen())}, cfNone, nil
		}
		if base.fields != nil {
			if fv, ok := base.fields[ex.Field]; ok {
				return fv, cfNone, nil
			}
		}
		return mirVal{}, cfNone, nil

	case *ir.IndexGet:
		base, cf, err := vm.evalExpr(ex.Base, locals)
		if err != nil || cf != cfNone {
			return base, cf, err
		}
		idx, icf, ierr := vm.evalExpr(ex.Index, locals)
		if ierr != nil || icf != cfNone {
			return idx, icf, ierr
		}
		i := int(idx.u)
		switch base.kind {
		case vkBytes:
			raw := vm.resolveBytes(base)
			if i < 0 || i >= len(raw) {
				return mirVal{}, cfNone, FailTagged("bounds_check", "slice index %d out of bounds (len=%d)", i, len(raw))
			}
			return mirVal{kind: vkInt, u: uint64(raw[i])}, cfNone, nil
		case vkArray:
			if i < 0 || i >= len(base.elems) {
				return mirVal{}, cfNone, FailTagged("bounds_check", "array index %d out of bounds (len=%d)", i, len(base.elems))
			}
			return base.elems[i], cfNone, nil
		default:
			return mirVal{}, cfNone, nil
		}

	case *ir.StructLit:
		v := zeroVal(ex.Ty, vm.mod)
		v.kind = vkStruct
		v.tyName = ex.StructName
		if v.fields == nil {
			v.fields = make(map[string]mirVal, len(ex.Fields))
		}
		for _, f := range ex.Fields {
			fv, cf, err := vm.evalExpr(f.Val, locals)
			if err != nil || cf != cfNone {
				return fv, cf, err
			}
			v.fields[f.Name] = fv
		}
		return v, cfNone, nil
	case *ir.TupleLit:
		v := zeroVal(ex.Ty, vm.mod)
		v.kind = vkStruct
		v.tyName = ex.Ty.String()
		if v.fields == nil {
			v.fields = make(map[string]mirVal, len(ex.Elems))
		}
		for i, el := range ex.Elems {
			ev, cf, err := vm.evalExpr(el, locals)
			if err != nil || cf != cfNone {
				return ev, cf, err
			}
			v.fields[fmt.Sprintf("f%d", i)] = ev
		}
		return v, cfNone, nil
	case *ir.TupleGet:
		base, cf, err := vm.evalExpr(ex.Base, locals)
		if err != nil || cf != cfNone {
			return base, cf, err
		}
		if base.fields == nil {
			return zeroVal(ex.Ty, vm.mod), cfNone, nil
		}
		if fv, ok := base.fields[fmt.Sprintf("f%d", ex.Index)]; ok {
			return fv, cfNone, nil
		}
		return zeroVal(ex.Ty, vm.mod), cfNone, nil

	case *ir.ArrayLit:
		elems := make([]mirVal, len(ex.Elems))
		for i, el := range ex.Elems {
			ev, cf, err := vm.evalExpr(el, locals)
			if err != nil || cf != cfNone {
				return ev, cf, err
			}
			elems[i] = ev
		}
		if ex.Ty.Elem != nil && ex.Ty.Elem.Kind == ir.TypeU8 {
			b := make([]byte, len(elems))
			for i, el := range elems {
				b[i] = byte(el.u)
			}
			return mirVal{kind: vkBytes, bytes: b}, cfNone, nil
		}
		return mirVal{kind: vkArray, elems: elems}, cfNone, nil

	case *ir.MakeEnum:
		pay := make([]mirVal, len(ex.Payload))
		for i, p := range ex.Payload {
			pv, cf, err := vm.evalExpr(p, locals)
			if err != nil || cf != cfNone {
				return pv, cf, err
			}
			pay[i] = pv
		}
		return mirVal{kind: vkEnum, tyName: ex.EnumName, variant: ex.Variant, tag: ex.Tag, elems: pay, u: uint64(ex.Tag)}, cfNone, nil

	case *ir.TagOf:
		v, cf, err := vm.evalExpr(ex.Val, locals)
		if err != nil || cf != cfNone {
			return v, cf, err
		}
		if v.kind == vkEnum {
			return mirVal{kind: vkInt, u: uint64(v.tag)}, cfNone, nil
		}
		return mirVal{kind: vkInt, u: v.u}, cfNone, nil

	case *ir.MemLoad:
		addr, cf, err := vm.evalExpr(ex.Addr, locals)
		if err != nil || cf != cfNone {
			return addr, cf, err
		}
		v, lerr := vm.loadLinear(uint32(addr.u)+ex.Offset, ex.Kind)
		return v, cfNone, lerr

	case *ir.MemEq:
		av, cf, err := vm.evalExpr(ex.A, locals)
		if err != nil || cf != cfNone {
			return av, cf, err
		}
		bv, bcf, berr := vm.evalExpr(ex.B, locals)
		if berr != nil || bcf != cfNone {
			return bv, bcf, berr
		}
		ln, lcf, lerr := vm.evalExpr(ex.Len, locals)
		if lerr != nil || lcf != cfNone {
			return ln, lcf, lerr
		}
		n := int(ln.u)
		aOff, bOff := int(av.u), int(bv.u)
		if aOff < 0 || bOff < 0 || aOff+n > len(vm.mem) || bOff+n > len(vm.mem) {
			return mirVal{}, cfNone, FailTagged("mem_oob", "MemEq out of linear memory bounds")
		}
		return mirVal{kind: vkBool, b: string(vm.mem[aOff:aOff+n]) == string(vm.mem[bOff:bOff+n])}, cfNone, nil

	case *ir.SliceMake:
		ptr, cf, err := vm.evalExpr(ex.Ptr, locals)
		if err != nil || cf != cfNone {
			return ptr, cf, err
		}
		ln, lcf, lerr := vm.evalExpr(ex.Len, locals)
		if lerr != nil || lcf != cfNone {
			return ln, lcf, lerr
		}
		return mirVal{kind: vkBytes, inMem: true, memPtr: uint32(ptr.u), memLen: uint32(ln.u), u: ptr.u}, cfNone, nil

	case *ir.SlicePtr:
		sl, cf, err := vm.evalExpr(ex.Slice, locals)
		if err != nil || cf != cfNone {
			return sl, cf, err
		}
		return mirVal{kind: vkInt, u: uint64(sl.memPtr)}, cfNone, nil

	case *ir.SliceLen:
		sl, cf, err := vm.evalExpr(ex.Slice, locals)
		if err != nil || cf != cfNone {
			return sl, cf, err
		}
		return mirVal{kind: vkInt, u: uint64(sl.sliceLen())}, cfNone, nil

	case *ir.SliceSub:
		sl, cf, err := vm.evalExpr(ex.Slice, locals)
		if err != nil || cf != cfNone {
			return sl, cf, err
		}
		st, scf, serr := vm.evalExpr(ex.Start, locals)
		if serr != nil || scf != cfNone {
			return st, scf, serr
		}
		total := sl.sliceLen()
		end := uint64(total)
		if !ex.UsesBaseLength() {
			en, ecf, eerr := vm.evalExpr(ex.End, locals)
			if eerr != nil || ecf != cfNone {
				return en, ecf, eerr
			}
			end = en.u
		}
		start, end := ir.SliceBounds(st.u, end, uint64(total))
		lo, hi := int(start), int(end)
		if sl.kind == vkBytes {
			if sl.inMem {
				return mirVal{kind: vkBytes, inMem: true, memPtr: sl.memPtr + uint32(lo), memLen: uint32(hi - lo)}, cfNone, nil
			}
			return mirVal{kind: vkBytes, bytes: sl.bytes[lo:hi]}, cfNone, nil
		}
		if sl.kind == vkStr {
			return mirVal{kind: vkStr, s: sl.s[lo:hi]}, cfNone, nil
		}
		return mirVal{kind: vkArray, elems: sl.elems[lo:hi]}, cfNone, nil

	case *ir.ChanMake:
		capN := 0
		if ex.Cap != nil {
			cv, cf, err := vm.evalExpr(ex.Cap, locals)
			if err != nil || cf != cfNone {
				return cv, cf, err
			}
			capN = int(cv.u)
		}
		return mirVal{kind: vkChan, ch: &mirChan{cap: capN}}, cfNone, nil

	case *ir.RecvExpr:
		chV, cf, err := vm.evalExpr(ex.Channel, locals)
		if err != nil || cf != cfNone {
			return chV, cf, err
		}
		if chV.ch == nil || len(chV.ch.queue) == 0 {
			return mirVal{}, cfNone, FailTagged("chan_recv_empty", "receive on empty channel without alt ready check")
		}
		msg := chV.ch.queue[0]
		chV.ch.queue = chV.ch.queue[1:]
		return msg, cfNone, nil

	case *ir.ResultMake:
		var val mirVal
		if ex.Value != nil {
			var cf ctrlFlow
			var err error
			val, cf, err = vm.evalExpr(ex.Value, locals)
			if err != nil || cf != cfNone {
				return val, cf, err
			}
		}
		tag := ex.Member
		if ex.Ok {
			tag = 0
		}
		cp := val
		return mirVal{kind: vkStruct, isRes: true, resTag: tag, resVal: &cp, isFail: tag != 0}, cfNone, nil

	case *ir.ResultTag:
		bv, cf, err := vm.evalExpr(ex.Base, locals)
		if err != nil || cf != cfNone {
			return bv, cf, err
		}
		return mirVal{kind: vkInt, u: uint64(bv.resTag)}, cfNone, nil

	case *ir.ResultPayload:
		bv, cf, err := vm.evalExpr(ex.Base, locals)
		if err != nil || cf != cfNone {
			return bv, cf, err
		}
		if bv.resVal != nil {
			return *bv.resVal, cfNone, nil
		}
		return mirVal{}, cfNone, nil

	case *ir.TryExpr:
		v, cf, err := vm.evalExpr(ex.Operand, locals)
		if err != nil || cf != cfNone {
			return v, cf, err
		}
		if v.isRes {
			if v.resTag != 0 {
				if ex.TraceBuf != nil {
					if bv, bcf, berr := vm.evalExpr(ex.TraceBuf, locals); berr == nil && bcf == cfNone {
						vm.applyTraceAppend(bv, ex.TraceText)
					}
				}
				dstTag := v.resTag
				if int(v.resTag) < len(ex.TagMap) && ex.TagMap[v.resTag] != 0 {
					dstTag = ex.TagMap[v.resTag]
				}
				v.resTag = dstTag
				v.isFail = true
				return v, cfFail, nil
			}
			if v.resVal != nil {
				return *v.resVal, cfNone, nil
			}
			return mirVal{}, cfNone, nil
		}
		if v.isFail {
			if ex.TraceBuf != nil {
				if bv, bcf, berr := vm.evalExpr(ex.TraceBuf, locals); berr == nil && bcf == cfNone {
					vm.applyTraceAppend(bv, ex.TraceText)
				}
			}
			if len(ex.TagMap) > 1 && ex.TagMap[1] != 0 {
				cp := v
				cp.isFail = false
				return mirVal{kind: vkStruct, isRes: true, resTag: ex.TagMap[1], resVal: &cp, isFail: true}, cfFail, nil
			}
			return v, cfFail, nil
		}
		return v, cfNone, nil

	case *ir.MathUnary:
		av, cf, err := vm.evalExpr(ex.Arg, locals)
		if err != nil || cf != cfNone {
			return av, cf, err
		}
		switch ex.Op {
		case "f32_abs", "f64_abs":
			return mirVal{kind: vkFloat, f: math.Abs(av.f)}, cfNone, nil
		case "f32_sqrt", "f64_sqrt":
			return mirVal{kind: vkFloat, f: math.Sqrt(av.f)}, cfNone, nil
		case "f32_bits":
			return mirVal{kind: vkInt, u: uint64(math.Float32bits(float32(av.f)))}, cfNone, nil
		case "f32_from_bits":
			return mirVal{kind: vkFloat, f: float64(math.Float32frombits(uint32(av.u)))}, cfNone, nil
		}
		return av, cfNone, nil

	case *ir.MathBinary:
		av, cf, err := vm.evalExpr(ex.A, locals)
		if err != nil || cf != cfNone {
			return av, cf, err
		}
		bv, bcf, berr := vm.evalExpr(ex.B, locals)
		if berr != nil || bcf != cfNone {
			return bv, bcf, berr
		}
		switch ex.Op {
		case "f32_min", "f64_min":
			return mirVal{kind: vkFloat, f: min(av.f, bv.f)}, cfNone, nil
		case "f32_max", "f64_max":
			return mirVal{kind: vkFloat, f: max(av.f, bv.f)}, cfNone, nil
		}
		return av, cfNone, nil
	case *ir.MulHigh:
		av, cf, err := vm.evalExpr(ex.Left, locals)
		if err != nil || cf != cfNone {
			return av, cf, err
		}
		bv, bcf, berr := vm.evalExpr(ex.Right, locals)
		if berr != nil || bcf != cfNone {
			return bv, bcf, berr
		}
		if ex.Ty.Is128Bit() {
			au := ir.Uint128{Lo: av.u, Hi: av.hi}
			bu := ir.Uint128{Lo: bv.u, Hi: bv.hi}
			if ex.Ty.IsSigned() {
				res := au.MulHighS(bu)
				return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, cfNone, nil
			}
			res := au.MulHighU(bu)
			return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, cfNone, nil
		}
		if ex.Ty.IsSigned() {
			prod := ir.Uint128FromInt64(int64(av.u)).Mul(ir.Uint128FromInt64(int64(bv.u)))
			return mirVal{kind: vkInt, u: prod.Hi}, cfNone, nil
		}
		prod := ir.Uint128{Lo: av.u}.Mul(ir.Uint128{Lo: bv.u})
		return mirVal{kind: vkInt, u: prod.Hi}, cfNone, nil

	case *ir.HostGetProp:
		obj, cf, err := vm.evalExpr(ex.Obj, locals)
		if err != nil || cf != cfNone {
			return obj, cf, err
		}
		if ex.Prop == "len" || ex.Prop == "length" {
			return mirVal{kind: vkInt, u: uint64(obj.sliceLen())}, cfNone, nil
		}
		if obj.fields != nil {
			if fv, ok := obj.fields[ex.Prop]; ok {
				return fv, cfNone, nil
			}
		}
		if obj.kind == vkMemFs && obj.fs != nil {
			switch ex.Prop {
			case "crashes":
				return mirVal{kind: vkInt, u: uint64(obj.fs.Crashes())}, cfNone, nil
			case "faults":
				return mirVal{kind: vkInt, u: uint64(obj.fs.InjectedFaults())}, cfNone, nil
			}
		}
		if obj.kind == vkSimClock && obj.clk != nil && (ex.Prop == "mono" || ex.Prop == "now") {
			return mirVal{kind: vkInt, u: uint64(obj.clk.MonoNs())}, cfNone, nil
		}
		return mirVal{}, cfNone, nil

	case *ir.HostGetIndex:
		obj, cf, err := vm.evalExpr(ex.Obj, locals)
		if err != nil || cf != cfNone {
			return obj, cf, err
		}
		idx, icf, ierr := vm.evalExpr(ex.Index, locals)
		if ierr != nil || icf != cfNone {
			return idx, icf, ierr
		}
		i := int(idx.u)
		switch obj.kind {
		case vkBytes, vkStr:
			raw := vm.resolveBytes(obj)
			if i < 0 || i >= len(raw) {
				return mirVal{}, cfNone, FailTagged("bounds_check", "slice index %d out of bounds (len=%d)", i, len(raw))
			}
			return mirVal{kind: vkInt, u: uint64(raw[i])}, cfNone, nil
		case vkArray:
			if i < 0 || i >= len(obj.elems) {
				return mirVal{}, cfNone, FailTagged("bounds_check", "array index %d out of bounds (len=%d)", i, len(obj.elems))
			}
			return obj.elems[i], cfNone, nil
		}
		return mirVal{}, cfNone, nil

	case *ir.HostCallMethod:
		obj, cf, err := vm.evalExpr(ex.Obj, locals)
		if err != nil || cf != cfNone {
			return obj, cf, err
		}
		args := make([]mirVal, len(ex.Args))
		for i, a := range ex.Args {
			av, acf, aerr := vm.evalExpr(a, locals)
			if aerr != nil || acf != cfNone {
				return av, acf, aerr
			}
			args[i] = av
		}
		switch obj.kind {
		case vkMemFs:
			switch ex.Method {
			case "simulate_power_cut", "power_cut", "crash":
				if obj.fs != nil {
					vm.powerCut(obj.fs)
				}
				return mirVal{kind: vkVoid}, cfNone, nil
			case "crashes":
				if obj.fs != nil {
					return mirVal{kind: vkInt, u: uint64(obj.fs.Crashes())}, cfNone, nil
				}
				return mirVal{kind: vkInt, u: 0}, cfNone, nil
			case "write_file":
				if obj.fs != nil && len(args) >= 2 {
					werr := obj.fs.WriteFile(args[0].s, vm.resolveBytes(args[1]))
					if werr != ErrnoOK {
						return mirVal{kind: vkInt, u: uint64(werr), isFail: true}, cfNone, nil
					}
				}
				return mirVal{kind: vkVoid}, cfNone, nil
			case "read_file":
				if obj.fs != nil && len(args) >= 1 {
					b, rerr := obj.fs.ReadFile(args[0].s)
					if rerr != ErrnoOK {
						return mirVal{kind: vkInt, u: uint64(rerr), isFail: true}, cfNone, nil
					}
					return mirVal{kind: vkBytes, bytes: b}, cfNone, nil
				}
			}
		case vkSimClock:
			switch ex.Method {
			case "advance":
				if obj.clk != nil && len(args) >= 1 {
					obj.clk.Advance(int64(args[0].u))
				}
				return mirVal{kind: vkVoid}, cfNone, nil
			case "now", "mono", "mono_ns":
				if obj.clk != nil {
					return mirVal{kind: vkInt, u: uint64(obj.clk.MonoNs())}, cfNone, nil
				}
			case "freeze":
				if obj.clk != nil {
					obj.clk.SetFrozen(true)
				}
				return mirVal{kind: vkVoid}, cfNone, nil
			case "unfreeze":
				if obj.clk != nil {
					obj.clk.SetFrozen(false)
				}
				return mirVal{kind: vkVoid}, cfNone, nil
			}
		}
		if handled, res, ierr := vm.evalIntrinsic(ex.Method, ex.Ty, append([]mirVal{obj}, args...)); handled {
			return res, cfNone, ierr
		}
		return mirVal{kind: vkVoid}, cfNone, nil

	case *ir.Call:
		args := make([]mirVal, len(ex.Args))
		for i, a := range ex.Args {
			av, cf, err := vm.evalExpr(a, locals)
			if err != nil || cf != cfNone {
				return av, cf, err
			}
			args[i] = av
		}
		if handled, res, err := vm.evalIntrinsic(ex.FuncName, ex.Ty, args); handled {
			return res, cfNone, err
		}
		callee := vm.mod.FuncByName(ex.FuncName)
		if callee == nil {
			return mirVal{}, cfNone, FailTagged("unresolved_call", "unknown function %q in MIR verify", ex.FuncName)
		}
		res, err := vm.callFunc(callee, args)
		return res, cfNone, err
	}
	return mirVal{kind: vkVoid}, cfNone, nil
}

func (vm *mirVM) evalIntrinsic(name string, retTy ir.Type, args []mirVal) (bool, mirVal, error) {
	norm := strings.TrimPrefix(name, "std::")
	norm = strings.TrimPrefix(norm, "testing::")
	norm = strings.TrimPrefix(norm, "sys::")

	switch norm {
	case "assert", "verify::invariant", "ensures", "verify::ensures":
		if len(args) < 1 {
			return true, mirVal{kind: vkVoid}, nil
		}
		if !args[0].truthy() {
			msg := "assertion failed"
			if len(args) >= 2 && args[1].s != "" {
				msg = args[1].s
			}
			return true, mirVal{}, FailTagged("invariant_violated", "%s", msg)
		}
		return true, mirVal{kind: vkVoid}, nil

	case "requires", "verify::requires":
		if len(args) >= 1 && !args[0].truthy() {
			msg := "precondition requires() violated"
			if len(args) >= 2 && args[1].s != "" {
				msg = args[1].s
			}
			return true, mirVal{}, FailTagged("requires_violated", "%s", msg)
		}
		return true, mirVal{kind: vkVoid}, nil

	case "decreases", "verify::decreases":
		return true, mirVal{kind: vkVoid}, nil

	case "dec128::add", "dec128::checked_add":
		if len(args) >= 2 {
			sum, ok := checkedAddI64(int64(args[0].u), int64(args[1].u))
			if !ok {
				return true, mirVal{}, FailTagged("dec128_overflow", "Dec128 checked_add overflow")
			}
			return true, mirVal{kind: vkInt, u: uint64(sum)}, nil
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "dec128::sub", "dec128::checked_sub":
		if len(args) >= 2 {
			diff, ok := checkedSubI64(int64(args[0].u), int64(args[1].u))
			if !ok {
				return true, mirVal{}, FailTagged("dec128_overflow", "Dec128 checked_sub overflow")
			}
			return true, mirVal{kind: vkInt, u: uint64(diff)}, nil
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "dec128::mul", "dec128::checked_mul":
		if len(args) >= 2 {
			prod, ok := checkedMulI64(int64(args[0].u), int64(args[1].u))
			if !ok {
				return true, mirVal{}, FailTagged("dec128_overflow", "Dec128 checked_mul overflow")
			}
			return true, mirVal{kind: vkInt, u: uint64(prod)}, nil
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "assert_eq":
		if len(args) >= 2 && !valsEqual(args[0], args[1]) {
			msg := fmt.Sprintf("assert_eq failed: got %s != want %s", args[0].format(), args[1].format())
			if len(args) >= 3 && args[2].s != "" {
				msg = args[2].s + " (" + msg + ")"
			}
			return true, mirVal{}, FailTagged("assert_eq", "%s", msg)
		}
		return true, mirVal{kind: vkVoid}, nil

	case "verify::seed":
		return true, mirVal{kind: vkInt, u: vm.tape.Seed()}, nil

	case "verify::u64", "verify::draw_u64":
		return true, mirVal{kind: vkInt, u: vm.tape.DrawU64()}, nil

	case "verify::bool":
		return true, mirVal{kind: vkBool, b: vm.tape.DrawBool()}, nil

	case "verify::range", "verify::pick":
		if len(args) == 1 {
			if args[0].u == 0 {
				return true, mirVal{kind: vkInt, u: 0}, nil
			}
			return true, mirVal{kind: vkInt, u: vm.tape.DrawRange(0, args[0].u-1)}, nil
		}
		if len(args) >= 2 {
			return true, mirVal{kind: vkInt, u: vm.tape.DrawRange(args[0].u, args[1].u)}, nil
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "verify::step_count":
		maxS := uint64(32)
		if len(args) >= 1 && args[0].u > 0 {
			maxS = args[0].u
		}
		return true, mirVal{kind: vkInt, u: vm.tape.DrawRange(1, maxS)}, nil

	case "verify::mark_step":
		idx := vm.tape.MarkStep()
		return true, mirVal{kind: vkInt, u: uint64(idx)}, nil

	case "verify::note":
		act, det := "", ""
		if len(args) >= 1 {
			act = args[0].format()
		}
		if len(args) >= 2 {
			det = args[1].format()
		}
		vm.tape.Note(act, det)
		return true, mirVal{kind: vkVoid}, nil

	case "verify::assume":
		if len(args) >= 1 {
			vm.tape.Assume(args[0].truthy())
		}
		return true, mirVal{kind: vkVoid}, nil

	case "verify::choose", "forall":
		return true, vm.arbitraryForType(retTy), nil

	case "memfs::faulty", "memfs::new":
		seed := vm.tape.Seed()
		var pol FaultPolicy
		for _, a := range args {
			if a.kind == vkInt {
				seed = a.u
			} else if a.kind == vkStruct && a.fields != nil {
				if v, ok := a.fields["eio_pct"]; ok {
					pol.EIOPct = uint8(v.u)
				}
				if v, ok := a.fields["enospc_pct"]; ok {
					pol.ENOSPCPct = uint8(v.u)
				}
				if v, ok := a.fields["max_bytes"]; ok {
					pol.MaxBytes = v.u
				}
				if v, ok := a.fields["torn_tail_on_crash"]; ok {
					pol.TornTailOnCrash = v.truthy()
				}
				if v, ok := a.fields["drop_unfsynced_renames"]; ok {
					pol.DropUnfsyncedRenames = v.truthy()
				}
			}
		}
		fs := NewFaultyMemFs(seed, pol)
		fs.AttachTape(vm.tape)
		return true, mirVal{kind: vkMemFs, fs: fs}, nil

	case "memfs::power_cut", "memfs::simulate_power_cut", "simulate_power_cut":
		if len(args) >= 1 && args[0].kind == vkMemFs && args[0].fs != nil {
			vm.powerCut(args[0].fs)
		} else if fs, _, _, ok := vm.ns.ResolveFs("/fs"); ok {
			vm.powerCut(fs)
		}
		return true, mirVal{kind: vkVoid}, nil

	case "simclock::virtual", "simclock::new":
		var startNs int64 = 1_000_000_000
		if len(args) >= 1 {
			startNs = int64(args[0].u)
		}
		return true, mirVal{kind: vkSimClock, clk: NewVirtualClock(startNs)}, nil

	case "simclock::advance", "advance":
		if len(args) >= 2 && args[0].kind == vkSimClock && args[0].clk != nil {
			args[0].clk.Advance(int64(args[1].u))
		} else if len(args) == 1 {
			if clk, _, _, ok := vm.ns.ResolveClock("/clock"); ok {
				clk.Advance(int64(args[0].u))
			}
		}
		return true, mirVal{kind: vkVoid}, nil

	case "clock::mono", "clock::now", "simclock::now":
		if len(args) >= 1 && args[0].kind == vkSimClock && args[0].clk != nil {
			return true, mirVal{kind: vkInt, u: uint64(args[0].clk.MonoNs())}, nil
		}
		if clk, _, _, ok := vm.ns.ResolveClock("/clock"); ok {
			return true, mirVal{kind: vkInt, u: uint64(clk.MonoNs())}, nil
		}
		return true, mirVal{kind: vkInt, u: uint64(ErrnoNotFound), isFail: true}, nil

	case "plan9::open", "open":
		if len(args) < 1 {
			return true, mirVal{kind: vkInt, u: uint64(ErrnoInvalid), isFail: true}, nil
		}
		mode := OpenReadOnly
		if len(args) >= 2 {
			mode = OpenMode(args[1].u)
		}
		fid, err := vm.ns.Open(args[0].s, mode)
		if err != ErrnoOK {
			return true, mirVal{kind: vkInt, u: uint64(err), isFail: true}, nil
		}
		return true, mirVal{kind: vkInt, u: uint64(fid)}, nil

	case "plan9::write", "plan9::write_all", "write", "write_all":
		if len(args) < 2 {
			return true, mirVal{kind: vkInt, u: uint64(ErrnoInvalid), isFail: true}, nil
		}
		data := vm.resolveBytes(args[1])
		n, err := vm.ns.Write(uint32(args[0].u), data)
		if err != ErrnoOK {
			return true, mirVal{kind: vkInt, u: uint64(err), isFail: true}, nil
		}
		return true, mirVal{kind: vkInt, u: uint64(n)}, nil

	case "plan9::read", "read":
		if len(args) < 2 {
			return true, mirVal{kind: vkInt, u: uint64(ErrnoInvalid), isFail: true}, nil
		}
		b, err := vm.ns.Read(uint32(args[0].u), int(args[1].u))
		if err != ErrnoOK {
			return true, mirVal{kind: vkInt, u: uint64(err), isFail: true}, nil
		}
		return true, mirVal{kind: vkBytes, bytes: b}, nil

	case "plan9::read_file", "plan9::read_file_into", "read_file":
		pathArg := args[len(args)-1].s
		b, err := vm.ns.ReadFile(pathArg)
		if err != ErrnoOK {
			return true, mirVal{kind: vkInt, u: uint64(err), isFail: true}, nil
		}
		return true, mirVal{kind: vkBytes, bytes: b}, nil

	case "plan9::ctl", "ctl":
		if len(args) < 2 {
			return true, mirVal{kind: vkInt, u: uint64(ErrnoInvalid), isFail: true}, nil
		}
		fid := uint32(args[0].u)
		var op FsCtl
		if args[1].kind == vkStr {
			if _, werr := vm.ns.Write(fid, []byte(args[1].s)); werr != ErrnoOK {
				return true, mirVal{kind: vkInt, u: uint64(werr), isFail: true}, nil
			}
			return true, mirVal{kind: vkVoid}, nil
		}
		op.Kind = FsCtlKind(args[1].u)
		if args[1].kind == vkEnum {
			op.Kind = FsCtlKind(args[1].tag)
			if len(args[1].elems) >= 2 {
				op.From = args[1].elems[0].s
				op.To = args[1].elems[1].s
			} else if len(args[1].elems) == 1 {
				op.From = args[1].elems[0].s
			}
		} else if len(args) >= 4 {
			op.From = args[2].s
			op.To = args[3].s
		}
		if cerr := vm.ns.Ctl(fid, op); cerr != ErrnoOK {
			return true, mirVal{kind: vkInt, u: uint64(cerr), isFail: true}, nil
		}
		return true, mirVal{kind: vkVoid}, nil

	case "plan9::clunk", "clunk":
		if len(args) >= 1 {
			if cerr := vm.ns.Clunk(uint32(args[0].u)); cerr != ErrnoOK {
				return true, mirVal{kind: vkInt, u: uint64(cerr), isFail: true}, nil
			}
		}
		return true, mirVal{kind: vkVoid}, nil

	case "crc32c::sum", "hash::crc32c::sum":
		if len(args) >= 1 {
			b := vm.resolveBytes(args[0])
			return true, mirVal{kind: vkInt, u: uint64(crc32.Checksum(b, crc32cTab))}, nil
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "wire::put_u32le":
		if len(args) >= 2 {
			b := vm.resolveBytesMut(args[0])
			if len(b) >= 4 {
				binary.LittleEndian.PutUint32(b[:4], uint32(args[1].u))
			}
		}
		return true, mirVal{kind: vkVoid}, nil

	case "wire::get_u32le":
		if len(args) >= 1 {
			b := vm.resolveBytes(args[0])
			if len(b) >= 4 {
				return true, mirVal{kind: vkInt, u: uint64(binary.LittleEndian.Uint32(b[:4]))}, nil
			}
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "wire::put_u64le":
		if len(args) >= 2 {
			b := vm.resolveBytesMut(args[0])
			if len(b) >= 8 {
				binary.LittleEndian.PutUint64(b[:8], args[1].u)
			}
		}
		return true, mirVal{kind: vkVoid}, nil

	case "wire::get_u64le":
		if len(args) >= 1 {
			b := vm.resolveBytes(args[0])
			if len(b) >= 8 {
				return true, mirVal{kind: vkInt, u: binary.LittleEndian.Uint64(b[:8])}, nil
			}
		}
		return true, mirVal{kind: vkInt, u: 0}, nil

	case "Duration::from_ms":
		if len(args) >= 1 {
			return true, mirVal{kind: vkInt, u: args[0].u * 1_000_000}, nil
		}
		return true, mirVal{kind: vkInt}, nil

	case "Duration::from_ns":
		if len(args) >= 1 {
			return true, mirVal{kind: vkInt, u: args[0].u}, nil
		}
		return true, mirVal{kind: vkInt}, nil

	case "Arena.alloc", "Arena.alloc_slice", "Arena.alloc_bytes", "&mut Arena.alloc", "&mut Arena.alloc_slice":
		nBytes := uint32(64)
		if len(args) >= 2 {
			elemSz := uint32(1)
			if retTy.Kind == ir.TypeSlice && retTy.Elem != nil {
				if sz, _, ok := ir.TypeSizeAlign(*retTy.Elem, 8, nil, nil); ok && sz > 0 {
					elemSz = sz
				}
			}
			nBytes = uint32(args[1].u) * elemSz
		}
		base := ir.AlignUp(vm.arenaSP, 8)
		if int(base+nBytes) > len(vm.mem) {
			grown := make([]byte, int(base+nBytes)+65536)
			copy(grown, vm.mem)
			vm.mem = grown
		}
		clear(vm.mem[base : base+nBytes])
		vm.arenaSP = base + nBytes
		return true, mirVal{kind: vkBytes, inMem: true, memPtr: base, memLen: nBytes, u: uint64(base)}, nil

	case "print", "println":
		return true, mirVal{kind: vkVoid}, nil
	}

	return false, mirVal{}, nil
}

func (vm *mirVM) resolveBytes(v mirVal) []byte {
	if v.kind == vkStr {
		return []byte(v.s)
	}
	if v.inMem {
		end := int(v.memPtr + v.memLen)
		if int(v.memPtr) >= 0 && end <= len(vm.mem) {
			return vm.mem[v.memPtr:end]
		}
		return nil
	}
	return v.bytes
}

func (vm *mirVM) resolveBytesMut(v mirVal) []byte {
	if v.inMem {
		end := int(v.memPtr + v.memLen)
		if int(v.memPtr) >= 0 && end <= len(vm.mem) {
			return vm.mem[v.memPtr:end]
		}
		return nil
	}
	return v.bytes
}

func (vm *mirVM) loadLinear(addr uint32, kind ir.TypeKind) (mirVal, error) {
	a := int(addr)
	switch kind {
	case ir.TypeBool, ir.TypeU8, ir.TypeI8:
		if a < 0 || a+1 > len(vm.mem) {
			return mirVal{}, FailTagged("mem_oob", "load8 out of bounds at 0x%x", addr)
		}
		if kind == ir.TypeBool {
			return mirVal{kind: vkBool, b: vm.mem[a] != 0}, nil
		}
		if kind == ir.TypeI8 {
			return mirVal{kind: vkInt, u: uint64(int64(int8(vm.mem[a])))}, nil
		}
		return mirVal{kind: vkInt, u: uint64(vm.mem[a])}, nil
	case ir.TypeU16, ir.TypeI16, ir.TypeU16LE, ir.TypeI16LE:
		if a < 0 || a+2 > len(vm.mem) {
			return mirVal{}, FailTagged("mem_oob", "load16 out of bounds at 0x%x", addr)
		}
		v := binary.LittleEndian.Uint16(vm.mem[a : a+2])
		if kind == ir.TypeI16 || kind == ir.TypeI16LE {
			return mirVal{kind: vkInt, u: uint64(int64(int16(v)))}, nil
		}
		return mirVal{kind: vkInt, u: uint64(v)}, nil
	case ir.TypeU16BE, ir.TypeI16BE:
		if a < 0 || a+2 > len(vm.mem) {
			return mirVal{}, FailTagged("mem_oob", "load16be out of bounds at 0x%x", addr)
		}
		v := binary.BigEndian.Uint16(vm.mem[a : a+2])
		if kind == ir.TypeI16BE {
			return mirVal{kind: vkInt, u: uint64(int64(int16(v)))}, nil
		}
		return mirVal{kind: vkInt, u: uint64(v)}, nil
	case ir.TypeU32, ir.TypeI32, ir.TypeU32LE, ir.TypeI32LE, ir.TypeFid, ir.TypeIdx, ir.TypeF32:
		if a < 0 || a+4 > len(vm.mem) {
			return mirVal{}, FailTagged("mem_oob", "load32 out of bounds at 0x%x", addr)
		}
		v := binary.LittleEndian.Uint32(vm.mem[a : a+4])
		if kind == ir.TypeF32 {
			return mirVal{kind: vkFloat, f: float64(math.Float32frombits(v))}, nil
		}
		if kind == ir.TypeI32 || kind == ir.TypeI32LE {
			return mirVal{kind: vkInt, u: uint64(int64(int32(v)))}, nil
		}
		return mirVal{kind: vkInt, u: uint64(v)}, nil
	case ir.TypeU32BE, ir.TypeI32BE:
		if a < 0 || a+4 > len(vm.mem) {
			return mirVal{}, FailTagged("mem_oob", "load32be out of bounds at 0x%x", addr)
		}
		v := binary.BigEndian.Uint32(vm.mem[a : a+4])
		if kind == ir.TypeI32BE {
			return mirVal{kind: vkInt, u: uint64(int64(int32(v)))}, nil
		}
		return mirVal{kind: vkInt, u: uint64(v)}, nil
	default:
		if kind == ir.TypeI128 || kind == ir.TypeU128 {
			if a < 0 || a+16 > len(vm.mem) {
				return mirVal{}, FailTagged("mem_oob", "load128 out of bounds at 0x%x", addr)
			}
			return mirVal{kind: vkInt, u: binary.LittleEndian.Uint64(vm.mem[a : a+8]), hi: binary.LittleEndian.Uint64(vm.mem[a+8 : a+16])}, nil
		}
		if a < 0 || a+8 > len(vm.mem) {
			return mirVal{}, FailTagged("mem_oob", "load64 out of bounds at 0x%x", addr)
		}
		if kind == ir.TypeU64BE || kind == ir.TypeI64BE {
			return mirVal{kind: vkInt, u: binary.BigEndian.Uint64(vm.mem[a : a+8])}, nil
		}
		v := binary.LittleEndian.Uint64(vm.mem[a : a+8])
		if kind == ir.TypeF64 {
			return mirVal{kind: vkFloat, f: math.Float64frombits(v)}, nil
		}
		return mirVal{kind: vkInt, u: v}, nil
	}
}

func (vm *mirVM) storeLinear(addr uint32, kind ir.TypeKind, val mirVal) error {
	a := int(addr)
	switch kind {
	case ir.TypeBool, ir.TypeU8, ir.TypeI8:
		if a < 0 || a+1 > len(vm.mem) {
			return FailTagged("mem_oob", "store8 out of bounds at 0x%x", addr)
		}
		if val.kind == vkBool {
			if val.b {
				vm.mem[a] = 1
			} else {
				vm.mem[a] = 0
			}
		} else {
			vm.mem[a] = byte(val.u)
		}
	case ir.TypeU16, ir.TypeI16, ir.TypeU16LE, ir.TypeI16LE:
		if a < 0 || a+2 > len(vm.mem) {
			return FailTagged("mem_oob", "store16 out of bounds at 0x%x", addr)
		}
		binary.LittleEndian.PutUint16(vm.mem[a:a+2], uint16(val.u))
	case ir.TypeU16BE, ir.TypeI16BE:
		if a < 0 || a+2 > len(vm.mem) {
			return FailTagged("mem_oob", "store16be out of bounds at 0x%x", addr)
		}
		binary.BigEndian.PutUint16(vm.mem[a:a+2], uint16(val.u))
	case ir.TypeU32, ir.TypeI32, ir.TypeU32LE, ir.TypeI32LE, ir.TypeFid, ir.TypeIdx, ir.TypeF32:
		if a < 0 || a+4 > len(vm.mem) {
			return FailTagged("mem_oob", "store32 out of bounds at 0x%x", addr)
		}
		u := uint32(val.u)
		if kind == ir.TypeF32 {
			u = math.Float32bits(float32(val.f))
		}
		binary.LittleEndian.PutUint32(vm.mem[a:a+4], u)
	case ir.TypeU32BE, ir.TypeI32BE:
		if a < 0 || a+4 > len(vm.mem) {
			return FailTagged("mem_oob", "store32be out of bounds at 0x%x", addr)
		}
		binary.BigEndian.PutUint32(vm.mem[a:a+4], uint32(val.u))
	default:
		if kind == ir.TypeI128 || kind == ir.TypeU128 {
			if a < 0 || a+16 > len(vm.mem) {
				return FailTagged("mem_oob", "store128 out of bounds at 0x%x", addr)
			}
			binary.LittleEndian.PutUint64(vm.mem[a:a+8], val.u)
			binary.LittleEndian.PutUint64(vm.mem[a+8:a+16], val.hi)
			return nil
		}
		if a < 0 || a+8 > len(vm.mem) {
			return FailTagged("mem_oob", "store64 out of bounds at 0x%x", addr)
		}
		u := val.u
		if kind == ir.TypeF64 {
			u = math.Float64bits(val.f)
		}
		if kind == ir.TypeU64BE || kind == ir.TypeI64BE {
			binary.BigEndian.PutUint64(vm.mem[a:a+8], u)
		} else {
			binary.LittleEndian.PutUint64(vm.mem[a:a+8], u)
		}
	}
	return nil
}

func maskIntWidth(u uint64, ty ir.Type) mirVal {
	switch ty.EffectiveKind() {
	case ir.TypeBool:
		return mirVal{kind: vkBool, b: u != 0}
	case ir.TypeU8:
		return mirVal{kind: vkInt, u: u & 0xff}
	case ir.TypeU16:
		return mirVal{kind: vkInt, u: u & 0xffff}
	case ir.TypeU32:
		return mirVal{kind: vkInt, u: u & 0xffff_ffff}
	case ir.TypeI8:
		return mirVal{kind: vkInt, u: uint64(int64(int8(u)))}
	case ir.TypeI16:
		return mirVal{kind: vkInt, u: uint64(int64(int16(u)))}
	case ir.TypeI32:
		return mirVal{kind: vkInt, u: uint64(int64(int32(u)))}
	default:
		return mirVal{kind: vkInt, u: u}
	}
}

func evalBinaryVal(op string, l, r mirVal, operandTy ir.Type) (mirVal, error) {
	if op == "==" {
		return mirVal{kind: vkBool, b: valsEqual(l, r)}, nil
	}
	if op == "!=" {
		return mirVal{kind: vkBool, b: !valsEqual(l, r)}, nil
	}
	if l.kind == vkFloat || r.kind == vkFloat {
		lf, rf := l.asFloat(), r.asFloat()
		switch op {
		case "+":
			return mirVal{kind: vkFloat, f: lf + rf}, nil
		case "-":
			return mirVal{kind: vkFloat, f: lf - rf}, nil
		case "*":
			return mirVal{kind: vkFloat, f: lf * rf}, nil
		case "/":
			return mirVal{kind: vkFloat, f: lf / rf}, nil
		case "<":
			return mirVal{kind: vkBool, b: lf < rf}, nil
		case "<=":
			return mirVal{kind: vkBool, b: lf <= rf}, nil
		case ">":
			return mirVal{kind: vkBool, b: lf > rf}, nil
		case ">=":
			return mirVal{kind: vkBool, b: lf >= rf}, nil
		}
	}
	signed := operandTy.IsSigned()
	if operandTy.Is128Bit() {
		lu, ru := ir.Uint128{Lo: l.u, Hi: l.hi}, ir.Uint128{Lo: r.u, Hi: r.hi}
		switch op {
		case "+":
			res := lu.Add(ru)
			return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, nil
		case "-":
			res := lu.Sub(ru)
			return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, nil
		case "*":
			res := lu.Mul(ru)
			return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, nil
		case "/":
			if ru.IsZero() {
				return mirVal{}, FailTagged("div_by_zero", "integer division by zero")
			}
			if signed {
				q, _, _, ov := lu.DivModS(ru)
				if ov {
					return mirVal{}, FailTagged("signed_overflow", "i128 MIN / -1 overflow")
				}
				return mirVal{kind: vkInt, u: q.Lo, hi: q.Hi}, nil
			}
			q, _, _ := lu.DivModU(ru)
			return mirVal{kind: vkInt, u: q.Lo, hi: q.Hi}, nil
		case "%":
			if ru.IsZero() {
				return mirVal{}, FailTagged("div_by_zero", "integer remainder by zero")
			}
			if signed {
				_, rem, _, ov := lu.DivModS(ru)
				if ov {
					return mirVal{kind: vkInt}, nil
				}
				return mirVal{kind: vkInt, u: rem.Lo, hi: rem.Hi}, nil
			}
			_, rem, _ := lu.DivModU(ru)
			return mirVal{kind: vkInt, u: rem.Lo, hi: rem.Hi}, nil
		case "&":
			return mirVal{kind: vkInt, u: l.u & r.u, hi: l.hi & r.hi}, nil
		case "|":
			return mirVal{kind: vkInt, u: l.u | r.u, hi: l.hi | r.hi}, nil
		case "^":
			return mirVal{kind: vkInt, u: l.u ^ r.u, hi: l.hi ^ r.hi}, nil
		case "<<":
			if ru.Hi != 0 || ru.Lo >= 128 {
				return mirVal{}, FailTagged("shift_overflow", "i128/u128 shift count out of range [0, 128)")
			}
			res := lu.Shl(uint(ru.Lo))
			return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, nil
		case ">>":
			if ru.Hi != 0 || ru.Lo >= 128 {
				return mirVal{}, FailTagged("shift_overflow", "i128/u128 shift count out of range [0, 128)")
			}
			var res ir.Uint128
			if signed {
				res = lu.ShrS(uint(ru.Lo))
			} else {
				res = lu.ShrU(uint(ru.Lo))
			}
			return mirVal{kind: vkInt, u: res.Lo, hi: res.Hi}, nil
		case "<":
			if signed {
				return mirVal{kind: vkBool, b: lu.CmpS(ru) < 0}, nil
			}
			return mirVal{kind: vkBool, b: lu.CmpU(ru) < 0}, nil
		case "<=":
			if signed {
				return mirVal{kind: vkBool, b: lu.CmpS(ru) <= 0}, nil
			}
			return mirVal{kind: vkBool, b: lu.CmpU(ru) <= 0}, nil
		case ">":
			if signed {
				return mirVal{kind: vkBool, b: lu.CmpS(ru) > 0}, nil
			}
			return mirVal{kind: vkBool, b: lu.CmpU(ru) > 0}, nil
		case ">=":
			if signed {
				return mirVal{kind: vkBool, b: lu.CmpS(ru) >= 0}, nil
			}
			return mirVal{kind: vkBool, b: lu.CmpU(ru) >= 0}, nil
		}
		return mirVal{}, FailTagged("bad_binop", "unsupported binary operator %q", op)
	}
	switch op {
	case "+":
		return maskIntWidth(l.u+r.u, operandTy), nil
	case "-":
		return maskIntWidth(l.u-r.u, operandTy), nil
	case "*":
		return maskIntWidth(l.u*r.u, operandTy), nil
	case "/":
		if r.u == 0 {
			return mirVal{}, FailTagged("div_by_zero", "integer division by zero")
		}
		if signed {
			return maskIntWidth(uint64(int64(l.u)/int64(r.u)), operandTy), nil
		}
		return maskIntWidth(l.u/r.u, operandTy), nil
	case "%":
		if r.u == 0 {
			return mirVal{}, FailTagged("div_by_zero", "integer remainder by zero")
		}
		if signed {
			return maskIntWidth(uint64(int64(l.u)%int64(r.u)), operandTy), nil
		}
		return maskIntWidth(l.u%r.u, operandTy), nil
	case "&":
		return mirVal{kind: vkInt, u: l.u & r.u}, nil
	case "|":
		return mirVal{kind: vkInt, u: l.u | r.u}, nil
	case "^":
		return mirVal{kind: vkInt, u: l.u ^ r.u}, nil
	case "<<":
		return maskIntWidth(l.u<<(r.u&63), operandTy), nil
	case ">>":
		if signed {
			return maskIntWidth(uint64(int64(l.u)>>(r.u&63)), operandTy), nil
		}
		return maskIntWidth(l.u>>(r.u&63), operandTy), nil
	case "<":
		if signed {
			return mirVal{kind: vkBool, b: int64(l.u) < int64(r.u)}, nil
		}
		return mirVal{kind: vkBool, b: l.u < r.u}, nil
	case "<=":
		if signed {
			return mirVal{kind: vkBool, b: int64(l.u) <= int64(r.u)}, nil
		}
		return mirVal{kind: vkBool, b: l.u <= r.u}, nil
	case ">":
		if signed {
			return mirVal{kind: vkBool, b: int64(l.u) > int64(r.u)}, nil
		}
		return mirVal{kind: vkBool, b: l.u > r.u}, nil
	case ">=":
		if signed {
			return mirVal{kind: vkBool, b: int64(l.u) >= int64(r.u)}, nil
		}
		return mirVal{kind: vkBool, b: l.u >= r.u}, nil
	}
	return mirVal{}, FailTagged("bad_binop", "unsupported binary operator %q", op)
}

func valsEqual(a, b mirVal) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case vkVoid:
		return true
	case vkBool:
		return a.b == b.b
	case vkInt:
		return a.u == b.u && a.hi == b.hi
	case vkFloat:
		return a.f == b.f
	case vkStr:
		return a.s == b.s
	case vkBytes:
		return string(a.bytes) == string(b.bytes)
	case vkArray:
		if len(a.elems) != len(b.elems) {
			return false
		}
		for i := range a.elems {
			if !valsEqual(a.elems[i], b.elems[i]) {
				return false
			}
		}
		return true
	case vkStruct:
		if len(a.fields) != len(b.fields) {
			return false
		}
		for k, av := range a.fields {
			bv, ok := b.fields[k]
			if !ok || !valsEqual(av, bv) {
				return false
			}
		}
		return true
	case vkEnum:
		if a.tag != b.tag || len(a.elems) != len(b.elems) {
			return false
		}
		for i := range a.elems {
			if !valsEqual(a.elems[i], b.elems[i]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (v mirVal) truthy() bool {
	switch v.kind {
	case vkBool:
		return v.b
	case vkInt:
		return v.u != 0
	case vkFloat:
		return v.f != 0
	case vkStr:
		return v.s != ""
	default:
		return false
	}
}

func (v mirVal) asFloat() float64 {
	if v.kind == vkFloat {
		return v.f
	}
	return float64(v.u)
}

func (v mirVal) sliceLen() int {
	switch v.kind {
	case vkStr:
		return len(v.s)
	case vkBytes:
		if v.inMem {
			return int(v.memLen)
		}
		return len(v.bytes)
	case vkArray:
		return len(v.elems)
	default:
		return 0
	}
}

func (v mirVal) format() string {
	switch v.kind {
	case vkVoid:
		return "()"
	case vkBool:
		if v.b {
			return "true"
		}
		return "false"
	case vkInt:
		return fmt.Sprintf("%d", int64(v.u))
	case vkFloat:
		return fmt.Sprintf("%g", v.f)
	case vkStr:
		return v.s
	case vkBytes:
		return fmt.Sprintf("bytes(len=%d)", len(v.bytes))
	case vkEnum:
		return fmt.Sprintf("%s::%s(tag=%d)", v.tyName, v.variant, v.tag)
	default:
		return fmt.Sprintf("val(kind=%d)", v.kind)
	}
}

func (vm *mirVM) applyTraceAppend(bv mirVal, text string) {
	if bv.fields == nil {
		return
	}
	used := uint32(bv.fields["used"].u)
	sl := bv.fields["bytes"]
	need := uint64(len(text)) + 2
	var avail uint64
	if sl.inMem {
		avail = uint64(sl.memLen)
	} else {
		avail = uint64(len(sl.bytes))
	}
	if uint64(used)+need > avail || len(text) > 65535 {
		bv.fields["truncated"] = mirVal{kind: vkBool, b: true}
		return
	}
	off := int(used)
	if sl.inMem {
		ptr := int(sl.memPtr) + off
		if ptr+int(need) <= len(vm.mem) {
			vm.mem[ptr] = byte(len(text) & 0xff)
			vm.mem[ptr+1] = byte((len(text) >> 8) & 0xff)
			copy(vm.mem[ptr+2:], text)
		}
	} else if off+int(need) <= len(sl.bytes) {
		sl.bytes[off] = byte(len(text) & 0xff)
		sl.bytes[off+1] = byte((len(text) >> 8) & 0xff)
		copy(sl.bytes[off+2:], text)
	}
	bv.fields["used"] = mirVal{kind: vkInt, u: uint64(used + uint32(need))}
}
