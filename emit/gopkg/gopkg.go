// Package gopkg implements Kuda's `--target=gopkg` Dual-Mode Go Package Emitter.
//
// Given a checked/lowered `*ir.Module`, Emit produces a 100% `CGO_ENABLED=0` Go package
// combining two semantically identical execution paths from the same Typed MIR:
//
//  1. `<pkg>_amd64.go` + `<pkg>_amd64.s` (`//go:build amd64 && !race && !purego`):
//     `//go:noescape` typed Go wrappers and `NOSPLIT` Plan 9 Go assembly (`cmd/asm`)
//     embedding position-independent `ftlc -std=gnu23 -O3` AVX2 machine code (`.text` +
//     in-symbol `.rodata`) after verifying 5 Go runtime ABI safety gates:
//     - Gate 1: `allocates == nil` and `syscall == nil` in `ftlc --facts`.
//     - Gate 2: Strict leaf `.text` (`0` `call` / `syscall` instructions; private helpers inlined).
//     - Gate 3: Bounded `NOSPLIT` stack frame (`frame_bytes <= 256` within Go's 800 B redzone).
//     - Gate 4: `R14` (Go `g` pointer) and `BP` (frame-pointer unwinder) 100% untouched,
//     plus balanced callee-saved register preservation.
//     - Gate 5: `VZEROUPPER` (`c5 f8 77`) before `RET` whenever 256-bit `YMM` registers are used,
//     preventing ~70-cycle AVX-to-SSE transition stalls on Go's post-ABI0 `XORPS X15, X15`.
//
//  2. `<pkg>_generic.go` (`//go:build race || !amd64 || purego`) + `<pkg>_mir_purego.go`:
//     Zero-alloc pure-Go Typed MIR lowering providing 100% `go test -race` ThreadSanitizer
//     visibility and instant zero-C-compiler cross-compilation (`wasip1/wasm`, `js/wasm`,
//     `darwin/arm64`, `windows/amd64`, `linux/386`, `linux/riscv64`, `plan9/amd64`).
package gopkg

import (
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/odvcencio/kuda/ir"
)

// Options configures `--target=gopkg` Go package emission.
type Options struct {
	// PackageName overrides mod.Package as the generated Go package identifier.
	PackageName string
	// ModulePath, when non-empty, writes a standalone `go.mod` in OutDir.
	ModulePath string
	// FTLCPath overrides automatic `ftlc` binary discovery ($FTLC -> PATH -> ~/.local/bin/ftlc).
	FTLCPath string
	// March sets the x86-64 target microarchitecture for `ftlc` (defaults to "haswell" for AVX2).
	March string
	// EmitParityTest emits `<pkg>_parity_test.go` (1,000-trial `.s == purego` differential test)
	// and `<pkg>_race_test.go` (`-race` ThreadSanitizer kernel-read instrumentation test).
	EmitParityTest bool
	// PureGoOnly disables `ftlc` `.s` generation and emits a pure-Go package.
	PureGoOnly bool
	// AllowPureGoFallback permits falling back to pure-Go when `ftlc` is absent on the host.
	AllowPureGoFallback bool
}

// AsmKernelReport summarizes one verified `ftlc -O3` machine-code kernel embedded in `<pkg>_amd64.s`.
type AsmKernelReport struct {
	GoName       string `json:"go_name"`
	CSymbol      string `json:"c_symbol"`
	TextBytes    int    `json:"text_bytes"`
	RodataBytes  int    `json:"rodata_bytes"`
	FrameBytes   int    `json:"frame_bytes"`
	SpillSlots   int    `json:"spill_slots"`
	UsesYMM      bool   `json:"uses_ymm"`
	HasVZeroUp   bool   `json:"has_vzeroupper"`
	Vectorized   bool   `json:"vectorized"`
	PassViaFrame bool   `json:"pass_via_frame"`
}

// Result reports the generated files, verified `ftlc -O3` assembly metrics, and merged `.kdreceipt.json`.
type Result struct {
	PackageName     string            `json:"package_name"`
	OutDir          string            `json:"out_dir,omitempty"`
	Files           []string          `json:"files"`
	AsmKernels      []AsmKernelReport `json:"asm_kernels,omitempty"`
	PureGoOnlyFuncs []string          `json:"purego_only_funcs,omitempty"`
	PureGoDemotions map[string]string `json:"purego_demotions,omitempty"`
	TotalTextBytes  int               `json:"total_text_bytes"`
	FTLCVersion     string            `json:"ftlc_version,omitempty"`
	Receipt         *ir.Receipt       `json:"receipt"`
}

// FindFTLC locates the `ftlc` C23 compiler via explicit path, `$FTLC`, `$PATH`, or staged binary.
func FindFTLC(explicit string) (string, error) {
	candidates := []string{explicit, os.Getenv("FTLC")}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, nil
		}
		return "", fmt.Errorf("gopkg: configured ftlc binary %q not found", c)
	}
	if p, err := exec.LookPath("ftlc"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		cand := filepath.Join(home, ".local", "bin", "ftlc")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("gopkg: ftlc binary not found in $FTLC, $PATH, or ~/.local/bin/ftlc")
}

// Emit lowers `mod` into a complete `CGO_ENABLED=0` Dual-Mode Go Package inside `outDir`.
func Emit(mod *ir.Module, outDir string, opts Options) (*Result, error) {
	files, res, err := EmitFiles(mod, opts)
	if err != nil {
		return nil, err
	}
	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(absOut, 0o755); err != nil {
		return nil, err
	}
	res.OutDir = absOut
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	res.Files = make([]string, 0, len(names))
	for _, name := range names {
		full := filepath.Join(absOut, name)
		if err := os.WriteFile(full, files[name], 0o644); err != nil {
			return nil, err
		}
		res.Files = append(res.Files, full)
	}
	return res, nil
}

// EmitFiles renders all Go and Plan 9 `.s` files in memory and returns the build receipt.
func EmitFiles(rawMod *ir.Module, opts Options) (map[string][]byte, *Result, error) {
	if rawMod == nil {
		return nil, nil, fmt.Errorf("gopkg: nil ir.Module")
	}
	mod := rawMod.DCE(ir.TargetGoPkg)
	layout, err := ir.LayoutForTarget(mod, 8)
	if err != nil {
		return nil, nil, fmt.Errorf("gopkg: %w", err)
	}
	for _, ed := range layout.Enums {
		if ed.HasPayload && ed.Align > 8 {
			return nil, nil, fmt.Errorf("gopkg: %s requires %d-byte payload alignment, exceeding Go's 8-byte limit", ed.Name, ed.Align)
		}
	}
	mod.Structs, mod.Enums = layout.Structs, layout.Enums
	pkgName := SanitizePkgName(opts.PackageName)
	if opts.PackageName == "" {
		pkgName = SanitizePkgName(mod.Package)
	}
	if opts.March == "" {
		opts.March = "haswell"
	}

	ctx, err := buildEmitContext(mod, pkgName)
	if err != nil {
		return nil, nil, err
	}

	receipt := ir.BuildReceipt(mod, "gopkg")
	res := &Result{
		PackageName: pkgName,
		Receipt:     receipt,
	}

	extracted := make(map[string]*extractedKernel)
	if !opts.PureGoOnly && len(ctx.asmEligibleFuncs()) > 0 {
		ftlcBin, findErr := FindFTLC(opts.FTLCPath)
		if findErr != nil {
			if !opts.AllowPureGoFallback {
				return nil, nil, findErr
			}
		} else {
			extMap, facts, ver, compErr := compileAndExtractFTLC(ftlcBin, opts.March, ctx)
			if compErr != nil {
				return nil, nil, compErr
			}
			res.FTLCVersion = ver
			extracted = extMap
			receipt.MergeFtlcFacts(facts)
			if assertErrs := receipt.VerifyAssertFacts(mod); len(assertErrs) > 0 {
				return nil, nil, assertErrs[0]
			}
		}
	}

	for _, fn := range ctx.exported {
		if ext, ok := extracted[fn.cSymbol]; ok {
			vec := false
			for _, lp := range ext.fact.Loops {
				if lp.Vectorized {
					vec = true
					break
				}
			}
			res.AsmKernels = append(res.AsmKernels, AsmKernelReport{
				GoName:       fn.goName,
				CSymbol:      fn.cSymbol,
				TextBytes:    ext.textBytes,
				RodataBytes:  ext.rodataBytes,
				FrameBytes:   ext.fact.FrameBytes,
				SpillSlots:   ext.fact.SpillSlots,
				UsesYMM:      ext.usesYMM,
				HasVZeroUp:   ext.hasVZeroUp,
				Vectorized:   vec,
				PassViaFrame: fn.passViaFrame,
			})
			res.TotalTextBytes += len(ext.blob)
		} else {
			res.PureGoOnlyFuncs = append(res.PureGoOnlyFuncs, fn.goName)
			if fn.ineligibleWhy != "" {
				if res.PureGoDemotions == nil {
					res.PureGoDemotions = make(map[string]string)
				}
				res.PureGoDemotions[fn.goName] = fn.ineligibleWhy
			}
		}
	}

	rawFiles := make(map[string]string)
	rawFiles[pkgName+"_types.go"] = renderTypesFile(ctx)
	rawFiles[pkgName+"_mir_purego.go"] = renderPureGoMIRFile(ctx)
	if ctx.renderErr != nil {
		return nil, nil, ctx.renderErr
	}

	if len(extracted) > 0 {
		rawFiles[pkgName+"_generic.go"] = renderGenericDispatchFile(ctx, true)
		rawFiles[pkgName+"_amd64.go"] = renderAMD64GoFile(ctx, extracted)
		rawFiles[pkgName+"_amd64.s"] = renderAMD64AsmFile(ctx, extracted, res.FTLCVersion)
	} else {
		// Pure-Go package (no assembly kernels eligible or PureGoOnly requested)
		rawFiles[pkgName+"_generic.go"] = renderGenericDispatchFile(ctx, false)
	}

	if opts.EmitParityTest {
		rawFiles[pkgName+"_parity_test.go"] = renderParityTestFile(ctx)
		if raceSrc := renderRaceProofTestFile(ctx); raceSrc != "" {
			rawFiles[pkgName+"_race_test.go"] = raceSrc
		}
	}

	outFiles := make(map[string][]byte, len(rawFiles)+2)
	for name, src := range rawFiles {
		if strings.HasSuffix(name, ".go") {
			formatted, fmtErr := format.Source([]byte(src))
			if fmtErr != nil {
				return nil, nil, fmt.Errorf("gopkg: gofmt failed on generated %s: %w\n--- SOURCE ---\n%s", name, fmtErr, src)
			}
			outFiles[name] = formatted
		} else {
			outFiles[name] = []byte(src)
		}
	}

	if opts.ModulePath != "" {
		outFiles["go.mod"] = []byte(fmt.Sprintf("module %s\n\ngo 1.25.0\n", strings.TrimSpace(opts.ModulePath)))
	}
	if rcptJSON, err := receipt.MarshalJSONIndent(); err == nil {
		outFiles[pkgName+".kdreceipt.json"] = append(rcptJSON, '\n')
	}

	return outFiles, res, nil
}

// SanitizePkgName normalizes a Kuda module path (e.g. "gosx::interop") into a valid lowercase Go package name.
func SanitizePkgName(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.LastIndex(s, "::"); idx >= 0 {
		s = s[idx+2:]
	}
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		s = s[idx+1:]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9' && b.Len() > 0) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	switch out {
	case "", "package", "type", "func", "var", "const", "go", "select", "chan", "map", "interface", "struct", "internal", "main":
		if out == "main" {
			return "kudapkg"
		}
		return "kuda" + out + "pkg"
	default:
		return out
	}
}

// ExportGoName converts a Kuda snake_case or explicit export identifier to an exported Go PascalCase identifier.
func ExportGoName(name string) string {
	name = strings.TrimSpace(name)
	if idx := strings.LastIndex(name, "::"); idx >= 0 {
		name = name[idx+2:]
	}
	if name == "" {
		return "ExportedFn"
	}
	if !strings.Contains(name, "_") && unicode.IsUpper(rune(name[0])) {
		return sanitizeGoIdent(name, true)
	}
	parts := strings.Split(name, "_")
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		up := strings.ToUpper(p)
		switch up {
		case "ID", "GSXM", "AABB", "BVH", "SIMD", "F32", "F64", "U8", "U16", "U32", "U64", "I32", "I64", "LE", "BE", "SOA", "AOS", "UBO", "DOM", "GPU", "URL", "HTTP", "RPC", "CRC32", "CRC32C", "SHA256":
			b.WriteString(up)
		default:
			runes := []rune(p)
			b.WriteRune(unicode.ToUpper(runes[0]))
			for _, r := range runes[1:] {
				b.WriteRune(r)
			}
		}
	}
	if b.Len() == 0 {
		return "ExportedFn"
	}
	return sanitizeGoIdent(b.String(), true)
}

func sanitizeGoIdent(s string, exported bool) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsLetter(r) || r == '_' || (i > 0 && unicode.IsDigit(r)) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		if exported {
			return "Ident"
		}
		return "ident"
	}
	runes := []rune(out)
	if exported {
		runes[0] = unicode.ToUpper(runes[0])
	} else {
		runes[0] = unicode.ToLower(runes[0])
	}
	res := string(runes)
	// Keep parameters and locals from masking generated scalar math calls.
	switch strings.TrimRight(res, "_") {
	case "math", "min", "max":
		return res + "_"
	}
	switch res {
	case "type", "func", "var", "const", "range", "map", "chan", "go", "select", "defer", "return", "switch", "case", "default", "break", "continue", "for", "if", "else", "struct", "interface", "package", "import", "fallthrough", "goto":
		return res + "_"
	}
	return res
}

// ── ABI & Emit Context ────────────────────────────────────────────────────────

type abiSlot struct {
	name       string
	goType     string
	cType      string
	cFieldName string
	size       int
	align      int
	offset     int
	isFloatReg bool // true if scalar float32/float64 passed in XMM when !passViaFrame
	isF64      bool
	fromParam  int    // index into ir.Func.Params
	slicePart  string // "" | "ptr" | "len"
}

type funcPlan struct {
	fn            *ir.Func
	goName        string
	pureGoName    string
	asmStubName   string
	cSymbol       string
	isExported    bool
	asmEligible   bool
	ineligibleWhy string
	passViaFrame  bool
	abiSlots      []abiSlot
	abiRetGoType  string
	abiRetCType   string
	abiRetSize    int
	abiRetOff     int
	abiTotalSize  int
}

type structPlan struct {
	def             *ir.StructDef
	goName          string
	cName           string
	naturalGoLayout bool // true when every field sits at valid Go alignment (with explicit _ [N]byte pad if needed)
	hasU64Align     bool
}

type emitContext struct {
	mod       *ir.Module
	pkgName   string
	structs   []*structPlan
	structMap map[string]*structPlan
	enums     map[string]*ir.EnumDef
	funcs     []*funcPlan
	funcMap   map[string]*funcPlan
	exported  []*funcPlan

	usesSincos   bool
	renderErr    error
	payloadCode  strings.Builder
	payloadNames map[string]string
}

func (c *emitContext) asmEligibleFuncs() []*funcPlan {
	var out []*funcPlan
	for _, f := range c.exported {
		if f.asmEligible {
			out = append(out, f)
		}
	}
	return out
}

func buildEmitContext(mod *ir.Module, pkgName string) (*emitContext, error) {
	ctx := &emitContext{
		mod:       mod,
		pkgName:   pkgName,
		structMap: make(map[string]*structPlan, len(mod.Structs)),
		enums:     make(map[string]*ir.EnumDef, len(mod.Enums)),
		funcMap:   make(map[string]*funcPlan, len(mod.Funcs)),
	}
	for _, e := range mod.Enums {
		ctx.enums[e.Name] = e
	}
	for _, s := range mod.Structs {
		sp := planStruct(s, ctx)
		ctx.structs = append(ctx.structs, sp)
		ctx.structMap[s.Name] = sp
	}
	// Check field alignment validity once all struct plans exist:
	for _, sp := range ctx.structs {
		sp.naturalGoLayout, sp.hasU64Align = checkNaturalGoStructLayout(sp.def, ctx)
	}

	for _, fn := range mod.Funcs {
		if fn.IsTest || fn.IsVerify {
			continue
		}
		fp := planFunc(fn, ctx)
		ctx.funcs = append(ctx.funcs, fp)
		ctx.funcMap[fn.Name] = fp
		if fp.isExported {
			ctx.exported = append(ctx.exported, fp)
		}
	}
	return ctx, nil
}

func planStruct(s *ir.StructDef, _ *emitContext) *structPlan {
	return &structPlan{
		def:    s,
		goName: ExportGoName(s.Name),
		cName:  "kd_struct_" + sanitizeCIdent(s.Name),
	}
}

func checkNaturalGoStructLayout(s *ir.StructDef, ctx *emitContext) (natural bool, hasU64 bool) {
	for _, f := range s.Fields {
		al64, al32, ok := goNaturalAlign64And32(f.Type, ctx)
		if !ok {
			return false, false
		}
		if al64 == 8 && al32 == 4 {
			hasU64 = true
		}
		if f.Offset%uint32(al64) != 0 || f.Offset%uint32(al32) != 0 {
			return false, hasU64
		}
	}
	if s.Align == 8 {
		hasU64 = true
	}
	// Total struct size must also be a multiple of Go's natural struct alignment on both 64-bit & 32-bit:
	var max64, max32 uint32 = 1, 1
	for _, f := range s.Fields {
		al64, al32, _ := goNaturalAlign64And32(f.Type, ctx)
		if uint32(al64) > max64 {
			max64 = uint32(al64)
		}
		if uint32(al32) > max32 {
			max32 = uint32(al32)
		}
	}
	if s.Size%max64 != 0 || s.Size%max32 != 0 {
		return false, hasU64
	}
	return true, hasU64
}

func goNaturalAlign64And32(t ir.Type, ctx *emitContext) (al64 int, al32 int, ok bool) {
	if t.Kind == ir.TypeEnum {
		if ed := ctx.enums[t.Name]; ed != nil && ed.HasPayload {
			a := int(ed.Align)
			return a, min(a, 4), a > 0 && a <= 8
		}
	}
	switch t.EffectiveKind() {
	case ir.TypeBool, ir.TypeU8, ir.TypeI8:
		return 1, 1, true
	case ir.TypeU16, ir.TypeI16:
		return 2, 2, true
	case ir.TypeU32, ir.TypeI32, ir.TypeF32:
		return 4, 4, true
	case ir.TypeU64, ir.TypeI64, ir.TypeF64:
		return 8, 4, true
	case ir.TypeUsize, ir.TypeIsize:
		return 8, 4, true
	case ir.TypeVec4f, ir.TypeVec4i, ir.TypeMat4f:
		return 4, 4, true
	case ir.TypeVec16u8:
		return 1, 1, true
	case ir.TypeArray:
		if t.Elem == nil {
			return 0, 0, false
		}
		return goNaturalAlign64And32(*t.Elem, ctx)
	case ir.TypeStruct:
		if sp, found := ctx.structMap[t.Name]; found {
			var m64, m32 = 1, 1
			for _, f := range sp.def.Fields {
				a64, a32, fok := goNaturalAlign64And32(f.Type, ctx)
				if !fok {
					return 0, 0, false
				}
				if a64 > m64 {
					m64 = a64
				}
				if a32 > m32 {
					m32 = a32
				}
			}
			return m64, m32, true
		}
		return 0, 0, false
	default:
		return 0, 0, false
	}
}

func planFunc(fn *ir.Func, ctx *emitContext) *funcPlan {
	expName := fn.Name
	if fn.ExportName != "" {
		expName = fn.ExportName
	}
	goName := ExportGoName(expName)
	isExp := fn.Pub || fn.ExportName != ""
	fp := &funcPlan{
		fn:          fn,
		goName:      goName,
		pureGoName:  "PureGo" + goName,
		asmStubName: sanitizeGoIdent(goName, false) + "Asm",
		cSymbol:     "kd_gopkg_" + sanitizeCIdent(fn.Name),
		isExported:  isExp,
	}
	if !isExp {
		return fp
	}
	if !fn.IsPure() {
		fp.ineligibleWhy = "uses Plan 9 host capabilities"
		return fp
	}
	if !canLowerStmtListToC23(fn.Body, ctx) {
		fp.ineligibleWhy = "contains non-leaf/host MIR construct"
		return fp
	}

	// Flatten parameters across Go ABI0 <-> Plan 9 .s <-> SysV C23:
	var slots []abiSlot
	gpCount := 0
	xmmCount := 0
	forceFrame := false

	for idx, p := range fn.Params {
		pName := sanitizeGoIdent(p.Name, false)
		cField := "p_" + sanitizeCIdent(p.Name)
		switch p.Type.Kind {
		case ir.TypeSlice:
			if p.Type.Elem == nil {
				fp.ineligibleWhy = "untyped slice parameter"
				return fp
			}
			elemGo, elemC, _, _, ok := scalarOrStructElemABI(*p.Type.Elem, ctx)
			if !ok {
				fp.ineligibleWhy = "unsupported slice element type " + p.Type.Elem.String()
				return fp
			}
			qual := "const " + elemC + " * restrict"
			if p.Type.Mutable {
				qual = elemC + " * restrict"
			}
			slots = append(slots,
				abiSlot{name: pName + "Ptr", goType: "*" + elemGo, cType: qual, cFieldName: cField + "_ptr", size: 8, align: 8, fromParam: idx, slicePart: "ptr"},
				abiSlot{name: pName + "Len", goType: "uintptr", cType: "size_t", cFieldName: cField + "_len", size: 8, align: 8, fromParam: idx, slicePart: "len"},
			)
			gpCount += 2

		case ir.TypeStr:
			slots = append(slots,
				abiSlot{name: pName + "Ptr", goType: "*byte", cType: "const uint8_t * restrict", cFieldName: cField + "_ptr", size: 8, align: 8, fromParam: idx, slicePart: "ptr"},
				abiSlot{name: pName + "Len", goType: "uintptr", cType: "size_t", cFieldName: cField + "_len", size: 8, align: 8, fromParam: idx, slicePart: "len"},
			)
			gpCount += 2

		case ir.TypePtr, ir.TypeRef:
			if p.Type.Elem == nil {
				fp.ineligibleWhy = "untyped pointer/ref parameter"
				return fp
			}
			elemGo, elemC, _, _, ok := scalarOrStructElemABI(*p.Type.Elem, ctx)
			if !ok {
				fp.ineligibleWhy = "unsupported pointer target " + p.Type.Elem.String()
				return fp
			}
			// Out-pointers to unaligned packed @wire structs stay on pure-Go codec path.
			if p.Type.Elem.Kind == ir.TypeStruct {
				if sp := ctx.structMap[p.Type.Elem.Name]; sp == nil || !sp.naturalGoLayout {
					fp.ineligibleWhy = "pointer to packed/unaligned wire struct"
					return fp
				}
			}
			qual := "const " + elemC + " * restrict"
			if p.Type.Mutable {
				qual = elemC + " * restrict"
			}
			slots = append(slots, abiSlot{
				name: pName, goType: "*" + elemGo, cType: qual, cFieldName: cField,
				size: 8, align: 8, fromParam: idx,
			})
			gpCount++

		case ir.TypeVec4f:
			// Pass 4 float32 components flat on ABI0 stack and use zero-copy LEAQ frame pointer!
			forceFrame = true
			slots = append(slots,
				abiSlot{name: pName + "X", goType: "float32", cType: "float", cFieldName: cField + "_x", size: 4, align: 4, fromParam: idx, slicePart: "vec4_x"},
				abiSlot{name: pName + "Y", goType: "float32", cType: "float", cFieldName: cField + "_y", size: 4, align: 4, fromParam: idx, slicePart: "vec4_y"},
				abiSlot{name: pName + "Z", goType: "float32", cType: "float", cFieldName: cField + "_z", size: 4, align: 4, fromParam: idx, slicePart: "vec4_z"},
				abiSlot{name: pName + "W", goType: "float32", cType: "float", cFieldName: cField + "_w", size: 4, align: 4, fromParam: idx, slicePart: "vec4_w"},
			)

		default:
			goT, cT, sz, al, isFlt, isF64, ok := scalarParamABI(p.Type, ctx)
			if !ok {
				fp.ineligibleWhy = "non-scalar value parameter " + p.Type.String()
				return fp
			}
			slots = append(slots, abiSlot{
				name: pName, goType: goT, cType: cT, cFieldName: cField,
				size: sz, align: al, isFloatReg: isFlt, isF64: isF64, fromParam: idx,
			})
			if isFlt {
				xmmCount++
			} else {
				gpCount++
			}
		}
	}

	if gpCount > 6 || xmmCount > 4 {
		forceFrame = true
	}

	// Return type check:
	if fn.Ret.Kind == ir.TypeVoid {
		fp.abiRetGoType = ""
		fp.abiRetCType = "void"
		fp.abiRetSize = 0
	} else {
		goT, cT, sz, _, _, _, ok := scalarParamABI(fn.Ret, ctx)
		if !ok {
			fp.ineligibleWhy = "non-scalar return type " + fn.Ret.String()
			return fp
		}
		fp.abiRetGoType = goT
		fp.abiRetCType = cT
		fp.abiRetSize = sz
	}

	// Compute exact Go ABI0 stack offsets (`0(FP)..`):
	off := 0
	for i := range slots {
		al := slots[i].align
		if rem := off % al; rem != 0 {
			off += al - rem
		}
		slots[i].offset = off
		off += slots[i].size
	}
	fp.abiSlots = slots
	fp.passViaFrame = forceFrame
	if fp.abiRetSize > 0 {
		if rem := off % 8; rem != 0 {
			off += 8 - rem
		}
		fp.abiRetOff = off
		fp.abiTotalSize = off + fp.abiRetSize
	} else {
		fp.abiTotalSize = off
	}
	fp.asmEligible = true
	return fp
}

func scalarOrStructElemABI(t ir.Type, ctx *emitContext) (goT, cT string, size, align int, ok bool) {
	if t.Kind == ir.TypeStruct {
		if sp, found := ctx.structMap[t.Name]; found && sp.naturalGoLayout {
			return sp.goName, sp.cName, int(sp.def.Size), int(sp.def.Align), true
		}
		return "", "", 0, 0, false
	}
	if t.Kind == ir.TypeVec4f {
		return "Vec4f", "kd_vec4f_t", 16, 4, true
	}
	goT, cT, size, align, _, _, ok = scalarParamABI(t, ctx)
	return goT, cT, size, align, ok
}

func scalarParamABI(t ir.Type, ctx *emitContext) (goT, cT string, size, align int, isFloat, isF64, ok bool) {
	if t.Kind == ir.TypeEnum {
		if ed, found := ctx.enums[t.Name]; found && !ed.HasPayload {
			goT, cT, size, align, _, _, ok = scalarParamABI(ir.Type{Kind: ed.Repr}, ctx)
			if ok {
				return ExportGoName(ed.Name), cT, size, align, false, false, true
			}
		}
		return "", "", 0, 0, false, false, false
	}
	switch t.EffectiveKind() {
	case ir.TypeBool:
		return "bool", "bool", 1, 1, false, false, true
	case ir.TypeU8:
		return "byte", "uint8_t", 1, 1, false, false, true
	case ir.TypeI8:
		return "int8", "int8_t", 1, 1, false, false, true
	case ir.TypeU16:
		return "uint16", "uint16_t", 2, 2, false, false, true
	case ir.TypeI16:
		return "int16", "int16_t", 2, 2, false, false, true
	case ir.TypeU32:
		return "uint32", "uint32_t", 4, 4, false, false, true
	case ir.TypeI32:
		return "int32", "int32_t", 4, 4, false, false, true
	case ir.TypeU64:
		return "uint64", "uint64_t", 8, 8, false, false, true
	case ir.TypeI64:
		return "int64", "int64_t", 8, 8, false, false, true
	case ir.TypeUsize:
		return "uintptr", "size_t", 8, 8, false, false, true
	case ir.TypeIsize:
		return "int", "ptrdiff_t", 8, 8, false, false, true
	case ir.TypeF32:
		return "float32", "float", 4, 4, true, false, true
	case ir.TypeF64:
		return "float64", "double", 8, 8, true, true, true
	default:
		return "", "", 0, 0, false, false, false
	}
}

func sanitizeCIdent(s string) string {
	var b strings.Builder
	for i, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || (i > 0 && r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "id"
	}
	return b.String()
}
