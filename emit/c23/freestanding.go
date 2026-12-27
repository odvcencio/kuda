package c23

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// FreestandingOptions configures zero-libc freestanding C23 emission (`-ffreestanding -nostdlib`).
type FreestandingOptions struct {
	// EntryFunc names the Kuda entry function invoked by `_start` (defaults to "main").
	EntryFunc string
	// StackLimitBytes annotates the verified call-graph stack bound in the generated header.
	StackLimitBytes int64
	// EmitStartStub emits a minimal Linux `_start` raw-syscall `exit_group` entry stub.
	EmitStartStub bool
	// PanicHook names a custom `void hook(uint32_t code)` panic trap (defaults to `__builtin_trap()`).
	PanicHook string
	// EmitLineDirectives emits `#line` mappings back to `.kd` source.
	EmitLineDirectives bool
	// EnableDCE runs target-aware dead-code elimination before emission.
	EnableDCE bool
}

// DefaultFreestandingOptions returns standard zero-libc freestanding options.
func DefaultFreestandingOptions() FreestandingOptions {
	return FreestandingOptions{
		EntryFunc:          "main",
		EmitStartStub:      true,
		EmitLineDirectives: true,
		EnableDCE:          true,
	}
}

// FreestandingBuildOptions configures compilation of a zero-libc freestanding ELF.
type FreestandingBuildOptions struct {
	Compiler     CompilerKind
	OutputPath   string
	OptLevel     string
	Platform     Platform
	EmitFacts    bool
	Freestanding FreestandingOptions
}

// FreestandingBuildResult records the generated freestanding C23 source, ELF metadata, and `ftlc --facts`.
type FreestandingBuildResult struct {
	OutputPath string
	Compiler   CompilerKind
	SizeBytes  int64
	CSource    string
	SHA256     string
	ZeroAlloc  bool
	FactsJSON  []byte
	Duration   time.Duration
}

// EmitFreestandingC23 lowers mod into pure freestanding ISO C23 source with zero libc headers
// (no stdio.h, stdlib.h, string.h, math.h, errno.h, pthread.h, or unistd.h), custom panic trap,
// optional `@section("...")` attributes, and a minimal raw-syscall Linux `_start` stub.
func EmitFreestandingC23(mod *ir.Module, opts FreestandingOptions) ([]byte, error) {
	if mod == nil {
		return nil, fmt.Errorf("emit/c23: nil module passed to EmitFreestandingC23")
	}
	if opts.EntryFunc == "" {
		opts.EntryFunc = "main"
	}
	workMod := mod
	if opts.EnableDCE {
		workMod = mod.DCE(ir.TargetC23)
	}

	e := &emitter{
		mod:          workMod,
		freestanding: true,
		opts: Options{
			EmitLineDirectives: opts.EmitLineDirectives,
			EmitMainWrapper:    false,
			EnableDCE:          false,
		},
		structsByNam: make(map[string]*ir.StructDef, len(workMod.Structs)),
		enumsByNam:   make(map[string]*ir.EnumDef, len(workMod.Enums)),
		funcsByNam:   make(map[string]*ir.Func, len(workMod.Funcs)),
		externsByNam: make(map[string]*ir.ExternDecl, len(workMod.Externs)),
		globalsByID:  make(map[int]*ir.Global, len(workMod.Globals)),
		funcCNames:   make(map[string]string, len(workMod.Funcs)),
		sliceTypes:   make(map[string]ir.Type),
		optTypes:     make(map[string]ir.Type),
		resTypes:     make(map[string]ir.Type),
		chanTypes:    make(map[string]ir.Type),
	}
	for _, s := range workMod.Structs {
		e.structsByNam[s.Name] = s
	}
	for _, ed := range workMod.Enums {
		e.enumsByNam[ed.Name] = ed
	}
	for _, fn := range workMod.Funcs {
		e.funcsByNam[fn.Name] = fn
		e.funcCNames[fn.Name] = e.mangleFuncName(fn)
	}
	for _, ex := range workMod.Externs {
		e.externsByNam[ex.Name] = ex
	}
	for _, g := range workMod.Globals {
		e.globalsByID[g.ID] = g
	}
	for _, ed := range workMod.Enums {
		if ed.Size == 0 || ed.Align == 0 {
			if err := ed.ComputeLayout(8, e.structsByNam, e.enumsByNam); err != nil {
				return nil, fmt.Errorf("emit/c23: enum %s layout: %w", ed.Name, err)
			}
		}
	}
	for _, s := range workMod.Structs {
		if s.Align == 0 || (len(s.Fields) > 0 && s.Size == 0) {
			if err := s.ComputeLayout(8, e.structsByNam, e.enumsByNam); err != nil {
				return nil, fmt.Errorf("emit/c23: struct %s layout: %w", s.Name, err)
			}
		}
	}
	if e.hasConcurrency() {
		return nil, fmt.Errorf("emit/c23: freestanding profile forbids pthread concurrency; use fiber_sched.go")
	}
	feat := e.scanRuntimeFeatures()
	if feat.needOSIO || feat.needDurableFS || feat.needMmap || feat.needBudget || feat.needPlan9NS {
		return nil, fmt.Errorf("emit/c23: freestanding profile forbids host OS/IO, mmap, budget, or Plan 9 host runtime")
	}

	e.collectCompoundTypes()
	e.feat = feat
	if feat.needStrOps {
		e.registerType(ir.OptionalOf(ir.TyI64))
	}

	var b strings.Builder
	emitFreestandingPreamble(&b, opts, feat)
	if feat.needNetIO {
		b.WriteString("#define KD_NO_SOCKETS 1\n")
		emitNetIORuntime(&b)
	}
	if feat.needProcExec {
		b.WriteString("#define KD_NO_PROC 1\n")
		emitProcExecRuntime(&b)
	}

	if len(workMod.Data) > 0 {
		e.emitRodata(&b)
	}
	e.emitPreTypeCompoundTypedefs(&b)
	e.emitTypes(&b)
	e.emitCompoundTypedefs(&b)
	e.emitCapTables(&b)
	e.emitConstsAndGlobals(&b)
	e.emitExternDecls(&b)

	// Attach `@section("...")` attributes via forward declarations before emitting bodies.
	for _, fn := range workMod.Funcs {
		if sec := parseSectionAttr(fn.Attrs); sec != "" {
			cname := e.funcCNames[fn.Name]
			fmt.Fprintf(&b, "%s__attribute__((section(%s))) %s %s(%s);\n",
				e.funcStorageClass(fn),
				escapeCString(sec),
				e.functionResult(fn),
				cname,
				e.formatParams(fn.Params, false),
			)
		}
	}
	e.emitFuncForwardDecls(&b)

	for _, fn := range workMod.Funcs {
		if err := e.emitFunc(&b, fn); err != nil {
			return nil, err
		}
	}

	if opts.EmitStartStub {
		emitFreestandingStartStub(&b, e, opts.EntryFunc)
	}

	b.WriteString("#pragma GCC diagnostic pop\n")
	return []byte(b.String()), nil
}

func emitFreestandingPreamble(b *strings.Builder, opts FreestandingOptions, feat runtimeFeatures) {
	b.WriteString("/* Generated by kuda/emit/c23 --profile freestanding (zero-libc, no_std) */\n")
	if opts.StackLimitBytes > 0 {
		fmt.Fprintf(b, "/* Verified stack ceiling: %d bytes */\n", opts.StackLimitBytes)
	}
	b.WriteString("#define KD_FREESTANDING 1\n")
	b.WriteString("#define KD_NO_LIBC 1\n")
	b.WriteString("#pragma GCC diagnostic push\n")
	b.WriteString("#if defined(__clang__)\n")
	b.WriteString("#pragma clang diagnostic ignored \"-Wunknown-warning-option\"\n")
	b.WriteString("#pragma clang diagnostic ignored \"-Wunused-function\"\n")
	b.WriteString("#pragma clang diagnostic ignored \"-Wunused-value\"\n")
	b.WriteString("#pragma clang diagnostic ignored \"-Wparentheses-equality\"\n")
	b.WriteString("#pragma clang diagnostic ignored \"-Wunused-field\"\n")
	b.WriteString("#elif defined(__FTLC__)\n")
	b.WriteString("#pragma GCC diagnostic ignored \"-Wunused-field\"\n")
	b.WriteString("#endif\n")
	// Only ISO C freestanding headers are permitted.
	b.WriteString("#include <stdint.h>\n")
	b.WriteString("#include <stddef.h>\n")
	b.WriteString("#include <stdbool.h>\n\n")

	b.WriteString("#define KD_SECTION(sec) __attribute__((section(sec)))\n\n")

	// Minimal freestanding memcpy/memset/memcmp for compiler-lowered struct copies under -nostdlib.
	b.WriteString("#if !defined(__FTLC__)\n")
	b.WriteString("[[maybe_unused]] void *memcpy(void *dst, const void *src, size_t n) {\n")
	b.WriteString("    uint8_t *d = (uint8_t *)dst;\n")
	b.WriteString("    const uint8_t *s = (const uint8_t *)src;\n")
	b.WriteString("    for (size_t i = 0; i < n; i++) d[i] = s[i];\n")
	b.WriteString("    return dst;\n")
	b.WriteString("}\n")
	b.WriteString("[[maybe_unused]] void *memset(void *dst, int c, size_t n) {\n")
	b.WriteString("    uint8_t *d = (uint8_t *)dst;\n")
	b.WriteString("    uint8_t v = (uint8_t)c;\n")
	b.WriteString("    for (size_t i = 0; i < n; i++) d[i] = v;\n")
	b.WriteString("    return dst;\n")
	b.WriteString("}\n")
	b.WriteString("[[maybe_unused]] int memcmp(const void *a, const void *b, size_t n) {\n")
	b.WriteString("    const uint8_t *pa = (const uint8_t *)a;\n")
	b.WriteString("    const uint8_t *pb = (const uint8_t *)b;\n")
	b.WriteString("    for (size_t i = 0; i < n; i++) {\n")
	b.WriteString("        if (pa[i] != pb[i]) return (int)pa[i] - (int)pb[i];\n")
	b.WriteString("    }\n")
	b.WriteString("    return 0;\n")
	b.WriteString("}\n")
	b.WriteString("#endif\n\n")

	emitFloatBits(b)
	b.WriteString("#define sqrt __builtin_sqrt\n#define sqrtf __builtin_sqrtf\n#define fabs __builtin_fabs\n#define fabsf __builtin_fabsf\n")
	// Configurable freestanding panic trap hook.
	if strings.TrimSpace(opts.PanicHook) != "" {
		fmt.Fprintf(b, "extern void %s(uint32_t code);\n", sanitizeCIdent(opts.PanicHook))
		fmt.Fprintf(b, "[[maybe_unused]] static inline void kd_panic_trap(uint32_t code) { %s(code); __builtin_trap(); }\n", sanitizeCIdent(opts.PanicHook))
	} else {
		b.WriteString("[[maybe_unused]] static inline void kd_panic_trap(uint32_t code) { (void)code; __builtin_trap(); }\n")
	}
	b.WriteString("[[maybe_unused]] static inline void kd_trap(int code) { kd_panic_trap((uint32_t)code); }\n\n")

	b.WriteString("enum {\n    KD_FID_NONE = 0xFFFFFFFFu,\n    KD_IDX_NONE = 0xFFFFFFFFu,\n};\n\n")
	b.WriteString("typedef uint32_t kd_fid_t;\n")
	b.WriteString("typedef uint32_t kd_idx_t;\n")
	b.WriteString("typedef int64_t  kd_duration_t;\n")
	b.WriteString("typedef uint64_t kd_bytes_t;\n")
	b.WriteString("typedef int64_t  kd_money_t;\n")
	b.WriteString("typedef struct { const uint8_t *ptr; size_t len; } kd_str_t;\n")
	b.WriteString("typedef struct { const uint8_t *ptr; size_t len; } kd_slice_u8;\n")
	b.WriteString("typedef struct { uint8_t * restrict ptr; size_t len; } kd_slice_mut_u8;\n\n")

	b.WriteString("typedef float   kd_vec4f   __attribute__((vector_size(16)));\n")
	b.WriteString("typedef int32_t kd_vec4i   __attribute__((vector_size(16)));\n")
	b.WriteString("typedef uint8_t kd_vec16u8 __attribute__((vector_size(16)));\n")
	b.WriteString("typedef struct __attribute__((aligned(16))) { kd_vec4f col[4]; } kd_mat4f;\n\n")

	b.WriteString("typedef struct { uint8_t *base; size_t off; size_t cap; } kd_arena_t;\n")
	b.WriteString("[[maybe_unused]] static inline kd_arena_t kd_arena_init(uint8_t *buf, size_t cap) { return (kd_arena_t){ .base = buf, .off = 0, .cap = cap }; }\n")
	b.WriteString("[[maybe_unused]] static inline void kd_arena_reset(kd_arena_t *a) { if (a) a->off = 0; }\n")
	b.WriteString("[[maybe_unused]] static inline uint8_t *kd_arena_alloc(kd_arena_t *a, size_t size, size_t align) {\n")
	b.WriteString("    if (!a || !a->base) return NULL;\n")
	b.WriteString("    if (align == 0) align = 16;\n")
	b.WriteString("    size_t rem = a->off % align;\n")
	b.WriteString("    size_t pad = rem == 0 ? 0 : (align - rem);\n")
	b.WriteString("    if (pad > a->cap || a->off > a->cap - pad) return NULL;\n")
	b.WriteString("    size_t aligned = a->off + pad;\n")
	b.WriteString("    if (size > a->cap - aligned) return NULL;\n")
	b.WriteString("    uint8_t *p = a->base + aligned;\n")
	b.WriteString("    a->off = aligned + size;\n")
	b.WriteString("    return p;\n")
	b.WriteString("}\n\n")

	// Minimal capability schema types needed when cap tables are emitted.
	b.WriteString("typedef struct { const char *kind; const char *name; uint32_t mode; const char *type; } kd_cap_schema_entry_t;\n")
	b.WriteString("typedef struct { const char *path; uint32_t mode; uint32_t flags; } kd_cap_mount_t;\n\n")

	// Zero-libc big-endian byte-swap helpers.
	b.WriteString("[[maybe_unused]] static inline uint16_t kd_bswap16(uint16_t x) { return __builtin_bswap16(x); }\n")
	b.WriteString("[[maybe_unused]] static inline uint32_t kd_bswap32(uint32_t x) { return __builtin_bswap32(x); }\n")
	b.WriteString("[[maybe_unused]] static inline uint64_t kd_bswap64(uint64_t x) { return __builtin_bswap64(x); }\n\n")

	// Minimal unit/str helpers when requested.
	if feat.needMoneyBps {
		b.WriteString("[[maybe_unused]] static inline kd_money_t kd_money_mul_bps(kd_money_t m, int64_t bps) {\n")
		b.WriteString("    __int128 prod = (__int128)m * (__int128)bps;\n")
		b.WriteString("    __int128 adj = prod >= 0 ? prod + 5000 : prod - 5000;\n")
		b.WriteString("    return (kd_money_t)(adj / 10000);\n")
		b.WriteString("}\n\n")
	}
	if feat.needArenaOps {
		b.WriteString("[[maybe_unused]] static inline kd_slice_mut_u8 kd_arena_alloc_bytes(kd_arena_t *a, size_t n) {\n")
		b.WriteString("    uint8_t *p = kd_arena_alloc(a, n, 16);\n")
		b.WriteString("    return p ? (kd_slice_mut_u8){ .ptr = p, .len = n } : (kd_slice_mut_u8){ .ptr = NULL, .len = 0 };\n")
		b.WriteString("}\n")
		b.WriteString("[[maybe_unused]] static inline size_t kd_arena_remaining(const kd_arena_t *a) {\n")
		b.WriteString("    return (!a || a->off >= a->cap) ? 0u : (a->cap - a->off);\n")
		b.WriteString("}\n\n")
	}
	if feat.needStrOps {
		b.WriteString("[[maybe_unused]] static inline bool kd_str_eq(kd_str_t a, kd_str_t b) {\n")
		b.WriteString("    if (a.len != b.len) return false;\n")
		b.WriteString("    for (size_t i = 0; i < a.len; i++) if (a.ptr[i] != b.ptr[i]) return false;\n")
		b.WriteString("    return true;\n")
		b.WriteString("}\n\n")
	}
}

func emitFreestandingStartStub(b *strings.Builder, e *emitter, entryFunc string) {
	entrySym := "main"
	if fn, ok := e.funcsByNam[entryFunc]; ok {
		entrySym = e.funcCNames[fn.Name]
	}
	retVoid := false
	if fn, ok := e.funcsByNam[entryFunc]; ok && fn.Ret.Kind == ir.TypeVoid {
		retVoid = true
	}
	b.WriteString("#if !defined(__FTLC__) && defined(__linux__) && defined(__x86_64__)\n")
	b.WriteString("__attribute__((noreturn)) void _start(void) {\n")
	if retVoid {
		fmt.Fprintf(b, "    %s();\n", entrySym)
		b.WriteString("    int64_t rc = 0;\n")
	} else {
		fmt.Fprintf(b, "    int64_t rc = (int64_t)%s();\n", entrySym)
	}
	b.WriteString("    __asm__ volatile(\"syscall\" : : \"a\"(231), \"D\"(rc) : \"rcx\", \"r11\", \"memory\");\n")
	b.WriteString("    __builtin_unreachable();\n")
	b.WriteString("}\n")
	b.WriteString("#elif !defined(__FTLC__) && defined(__linux__) && defined(__aarch64__)\n")
	b.WriteString("__attribute__((noreturn)) void _start(void) {\n")
	if retVoid {
		fmt.Fprintf(b, "    %s();\n", entrySym)
		b.WriteString("    int64_t rc = 0;\n")
	} else {
		fmt.Fprintf(b, "    int64_t rc = (int64_t)%s();\n", entrySym)
	}
	b.WriteString("    register int64_t x0 __asm__(\"x0\") = rc;\n")
	b.WriteString("    register int64_t x8 __asm__(\"x8\") = 94;\n")
	b.WriteString("    __asm__ volatile(\"svc #0\" : : \"r\"(x0), \"r\"(x8) : \"memory\");\n")
	b.WriteString("    __builtin_unreachable();\n")
	b.WriteString("}\n")
	if entrySym != "main" {
		b.WriteString("#elif defined(__FTLC__)\n")
		b.WriteString("int main(void) {\n")
		if retVoid {
			fmt.Fprintf(b, "    %s();\n    return 0;\n", entrySym)
		} else {
			fmt.Fprintf(b, "    return (int)%s();\n", entrySym)
		}
		b.WriteString("}\n")
	}
	b.WriteString("#endif\n\n")
}

func parseSectionAttr(attrs []string) string {
	for _, raw := range attrs {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if !strings.HasPrefix(s, "section(") || !strings.HasSuffix(s, ")") {
			continue
		}
		inner := strings.TrimSpace(s[len("section(") : len(s)-1])
		inner = strings.Trim(inner, "\"")
		if inner != "" {
			return inner
		}
	}
	return ""
}

// BuildFreestandingELF compiles mod into a zero-libc static executable using
// `-ffreestanding -nostdlib -static` (gcc/clang/zig) or `ftlc` static mode with `--facts`.
func BuildFreestandingELF(ctx context.Context, mod *ir.Module, opts FreestandingBuildOptions) (*FreestandingBuildResult, error) {
	if strings.TrimSpace(opts.OutputPath) == "" {
		return nil, fmt.Errorf("emit/c23: FreestandingBuildOptions.OutputPath is required")
	}
	plat := opts.Platform
	if plat.OS == "" || plat.Arch == "" {
		plat = HostPlatform()
	}
	fsOpts := opts.Freestanding
	if fsOpts.EntryFunc == "" {
		fsOpts = DefaultFreestandingOptions()
	}
	cBytes, err := EmitFreestandingC23(mod, fsOpts)
	if err != nil {
		return nil, err
	}

	kind, toolPath, err := selectFreestandingCompiler(opts.Compiler)
	if err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "kuda-freestanding-*")
	if err != nil {
		return nil, fmt.Errorf("emit/c23: freestanding tempdir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	cPath := filepath.Join(tmpDir, "freestanding.c")
	if err := os.WriteFile(cPath, cBytes, 0o644); err != nil {
		return nil, fmt.Errorf("emit/c23: write freestanding.c: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(opts.OutputPath), 0o755); err != nil {
		return nil, fmt.Errorf("emit/c23: mkdir output: %w", err)
	}

	optFlag := normalizeOptFlag(opts.OptLevel, kind)
	factsPath := filepath.Join(tmpDir, "freestanding.facts.json")

	var args []string
	switch kind {
	case CompilerFTLC:
		args = []string{"-std=gnu23", optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror"}
		if opts.EmitFacts {
			args = append(args, "--facts="+factsPath)
		}
		args = append(args, cPath, "-o", opts.OutputPath)
	case CompilerGCC:
		stdFlag := gccStdFlag(ctx, toolPath)
		args = []string{
			stdFlag, optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror",
			"-ffreestanding", "-nostdlib", "-static",
			"-fno-stack-protector", "-fno-asynchronous-unwind-tables",
			"-fno-pie", "-no-pie",
			"-Wl,-e,_start", "-Wl,--build-id=none",
			cPath, "-o", opts.OutputPath,
		}
	case CompilerClang:
		args = []string{
			"-std=gnu23", optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror",
			"-ffreestanding", "-nostdlib", "-static",
			"-fno-stack-protector", "-fno-asynchronous-unwind-tables",
			"-fno-pie",
			"-Wl,-e,_start", "-Wl,--build-id=none",
			cPath, "-o", opts.OutputPath,
		}
	case CompilerZig:
		target, terr := zigTargetTriple(plat)
		if terr != nil {
			return nil, terr
		}
		args = []string{
			"cc", "-target", target,
			"-std=gnu23", optFlag, "-ffp-contract=off", "-Wall", "-Wextra", "-Werror",
			"-ffreestanding", "-nostdlib", "-static",
			"-fno-stack-protector", "-fno-asynchronous-unwind-tables",
			"-Wl,-e,_start", "-Wl,--build-id=none",
			cPath, "-o", opts.OutputPath,
		}
	default:
		return nil, fmt.Errorf("emit/c23: unsupported freestanding compiler %q", kind)
	}

	t0 := time.Now()
	cmd := exec.CommandContext(ctx, toolPath, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("emit/c23: freestanding compile (%s) failed: %w\nstdout:\n%s\nstderr:\n%s",
			kind, err, outBuf.String(), errBuf.String())
	}
	dur := time.Since(t0)

	binBytes, err := os.ReadFile(opts.OutputPath)
	if err != nil {
		return nil, fmt.Errorf("emit/c23: read freestanding binary: %w", err)
	}
	sum := sha256.Sum256(binBytes)
	res := &FreestandingBuildResult{
		OutputPath: opts.OutputPath,
		Compiler:   kind,
		SizeBytes:  int64(len(binBytes)),
		CSource:    string(cBytes),
		SHA256:     hex.EncodeToString(sum[:]),
		Duration:   dur,
	}
	if kind == CompilerFTLC && opts.EmitFacts {
		if raw, ferr := os.ReadFile(factsPath); ferr == nil {
			res.FactsJSON = raw
			if _, allZero, _, perr := ParseFTLCFactsDetailed(raw); perr == nil {
				res.ZeroAlloc = allZero
			}
		}
	}
	return res, nil
}

func selectFreestandingCompiler(requested CompilerKind) (CompilerKind, string, error) {
	info := DetectToolchains()
	if requested == "" || requested == CompilerAuto {
		switch {
		case info.GCC != "":
			return CompilerGCC, info.GCC, nil
		case info.Clang != "":
			return CompilerClang, info.Clang, nil
		case info.Zig != "":
			return CompilerZig, info.Zig, nil
		case info.FTLC != "":
			return CompilerFTLC, info.FTLC, nil
		default:
			return "", "", fmt.Errorf("emit/c23: no C23 compiler available for freestanding build")
		}
	}
	switch requested {
	case CompilerGCC:
		if info.GCC != "" {
			return CompilerGCC, info.GCC, nil
		}
	case CompilerClang:
		if info.Clang != "" {
			return CompilerClang, info.Clang, nil
		}
	case CompilerZig:
		if info.Zig != "" {
			return CompilerZig, info.Zig, nil
		}
	case CompilerFTLC:
		if info.FTLC != "" {
			return CompilerFTLC, info.FTLC, nil
		}
	}
	return "", "", fmt.Errorf("emit/c23: requested freestanding compiler %q not installed", requested)
}
