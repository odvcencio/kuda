// Package abi emits deterministic, zero-build.rs polyglot ABI artifacts
// (.h, .d.ts, .pyi, .lean) and pure in-memory optimizer equivalence certificates
// directly from a Kuda Typed MIR Module (ir.Module).
//
// Strictly pure: zero memfs, zero host build scripts, zero external dependencies
// beyond the Go standard library and github.com/odvcencio/kuda/ir.
package abi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Target identifies a polyglot ABI output format emitted from an ir.Module.
type Target string

const (
	TargetC    Target = "c"
	TargetTS   Target = "ts"
	TargetPy   Target = "py"
	TargetLean Target = "lean"
)

// AllTargets returns every supported polyglot ABI target in canonical order.
func AllTargets() []Target {
	return []Target{TargetC, TargetTS, TargetPy, TargetLean}
}

// Bundle contains deterministic, SHA-256-sealed ABI artifacts for one ir.Module.
type Bundle struct {
	ModuleName    string            `json:"module_name"`
	Files         map[string][]byte `json:"-"`
	SHA256        map[string]string `json:"sha256"`
	WireLayouts   int               `json:"wire_layouts"`
	ExportedFuncs int               `json:"exported_funcs"`
}

type layoutCtx struct {
	pkg     string
	structs []*ir.StructDef
	enums   []*ir.EnumDef
	sMap    map[string]*ir.StructDef
	eMap    map[string]*ir.EnumDef
	funcs   []*ir.Func
}

// Emit generates sealed, byte-for-byte deterministic ABI files for the requested targets.
// If targets is empty, all four targets (c, ts, py, lean) are emitted.
// Emit never mutates mod (deep-copies struct/enum layouts before computing ptrSize=8 offsets).
func Emit(mod *ir.Module, targets []Target) (*Bundle, error) {
	if mod == nil {
		return nil, fmt.Errorf("abi: nil ir.Module")
	}
	if len(targets) == 0 {
		targets = AllTargets()
	}

	seen := make(map[Target]bool, len(targets))
	ordered := make([]Target, 0, len(targets))
	for _, t := range targets {
		switch t {
		case TargetC, TargetTS, TargetPy, TargetLean:
		default:
			return nil, fmt.Errorf("abi: unsupported target %q", t)
		}
		if !seen[t] {
			seen[t] = true
			ordered = append(ordered, t)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })

	ctx, err := buildLayoutCtx(mod)
	if err != nil {
		return nil, err
	}

	wireCount := 0
	for _, sd := range ctx.structs {
		if sd.Repr == ir.ReprWire || sd.Repr == ir.ReprC || sd.Repr == ir.ReprPacked {
			wireCount++
		}
	}

	b := &Bundle{
		ModuleName:    ctx.pkg,
		Files:         make(map[string][]byte, len(ordered)),
		SHA256:        make(map[string]string, len(ordered)),
		WireLayouts:   wireCount,
		ExportedFuncs: len(ctx.funcs),
	}

	base := sanitizeIdent(ctx.pkg)
	if base == "" {
		base = "kuda_module"
	}

	addFile := func(name string, data []byte) {
		b.Files[name] = data
		sum := sha256.Sum256(data)
		b.SHA256[name] = hex.EncodeToString(sum[:])
	}

	for _, t := range ordered {
		switch t {
		case TargetC:
			addFile(base+".h", emitCHeader(ctx))
		case TargetTS:
			addFile(base+".d.ts", emitTSDTS(ctx))
		case TargetPy:
			addFile(base+".pyi", emitPyPYI(ctx))
		case TargetLean:
			addFile(base+".lean", emitLeanHeader(ctx))
		}
	}
	return b, nil
}

func buildLayoutCtx(mod *ir.Module) (*layoutCtx, error) {
	pkg := mod.Package
	if pkg == "" {
		pkg = "kuda_module"
	}
	eMap := make(map[string]*ir.EnumDef, len(mod.Enums))
	enums := make([]*ir.EnumDef, 0, len(mod.Enums))
	for _, ed := range mod.Enums {
		if ed == nil {
			continue
		}
		cp := cloneEnumDef(ed)
		if err := cp.ComputeLayout(8, nil, nil); err != nil {
			return nil, fmt.Errorf("abi: enum %s: %w", cp.Name, err)
		}
		eMap[cp.Name] = cp
		enums = append(enums, cp)
	}

	sMap := make(map[string]*ir.StructDef, len(mod.Structs))
	structs := make([]*ir.StructDef, 0, len(mod.Structs))
	for _, sd := range mod.Structs {
		if sd == nil {
			continue
		}
		cp := cloneStructDef(sd)
		sMap[cp.Name] = cp
		structs = append(structs, cp)
	}

	// Two layout passes resolve nested struct/payload-enum references cleanly.
	for pass := 0; pass < 2; pass++ {
		for _, sd := range structs {
			if err := sd.ComputeLayout(8, sMap, eMap); err != nil && pass == 1 {
				return nil, fmt.Errorf("abi: struct %s: %w", sd.Name, err)
			}
		}
		for _, ed := range enums {
			if ed.HasPayload {
				if err := ed.ComputeLayout(8, sMap, eMap); err != nil && pass == 1 {
					return nil, fmt.Errorf("abi: enum %s: %w", ed.Name, err)
				}
			}
		}
	}

	funcs := make([]*ir.Func, 0, len(mod.Funcs))
	for _, fn := range mod.Funcs {
		if fn == nil || fn.IsTest || fn.IsVerify {
			continue
		}
		if fn.Pub || fn.ExportName != "" {
			funcs = append(funcs, fn)
		}
	}

	return &layoutCtx{
		pkg:     pkg,
		structs: structs,
		enums:   enums,
		sMap:    sMap,
		eMap:    eMap,
		funcs:   funcs,
	}, nil
}

func exportedFuncName(fn *ir.Func) string {
	if fn.ExportName != "" {
		return fn.ExportName
	}
	return fn.Name
}

func sanitizeIdent(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "kuda_abi"
	}
	return out
}

func cloneStructDef(sd *ir.StructDef) *ir.StructDef {
	cp := *sd
	cp.ByName = nil
	if len(sd.Fields) > 0 {
		cp.Fields = make([]ir.FieldLayout, len(sd.Fields))
		for i, f := range sd.Fields {
			fc := f
			if len(f.DefaultBytes) > 0 {
				fc.DefaultBytes = append([]byte(nil), f.DefaultBytes...)
			}
			cp.Fields[i] = fc
		}
	}
	if len(sd.Derives) > 0 {
		cp.Derives = append([]string(nil), sd.Derives...)
	}
	return &cp
}

func cloneEnumDef(ed *ir.EnumDef) *ir.EnumDef {
	cp := *ed
	cp.ByName = nil
	if len(ed.Variants) > 0 {
		cp.Variants = make([]ir.EnumVariant, len(ed.Variants))
		for i, v := range ed.Variants {
			vc := v
			if len(v.PayloadTypes) > 0 {
				vc.PayloadTypes = append([]ir.Type(nil), v.PayloadTypes...)
			}
			if len(v.PayloadFields) > 0 {
				vc.PayloadFields = append([]ir.FieldLayout(nil), v.PayloadFields...)
			}
			cp.Variants[i] = vc
		}
	}
	if len(ed.Derives) > 0 {
		cp.Derives = append([]string(nil), ed.Derives...)
	}
	return &cp
}
