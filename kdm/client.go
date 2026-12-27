package kdm

import (
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

// BundleOptions configures client WASM32 compilation for @island components.
type BundleOptions struct {
	WasmOptions wasm32.Options
	// MaxIslandBytes enforces a per-island raw WASM32 byte ceiling (defaults to 2048).
	MaxIslandBytes int
}

// IslandArtifact holds one compiled freestanding WASM32 @island binary plus
// its Plan 9 capability manifest, SRI sha384 hash, and DOM binding table.
type IslandArtifact struct {
	Name      string          `json:"name"`
	IslandID  string          `json:"island_id"`
	Wasm      []byte          `json:"-"`
	WasmBytes int             `json:"wasm_bytes"`
	SRI       string          `json:"sri"`
	Uses      []ir.UsesRow    `json:"uses,omitempty"`
	Exports   []string        `json:"exports"`
	Bindings  []IslandBinding `json:"bindings,omitempty"`
	Events    []EventBinding  `json:"events,omitempty"`
	PatchPath string          `json:"patch_path"`
	Receipt   *ir.Receipt     `json:"receipt,omitempty"`
	Module    *ir.Module      `json:"-"`
}

// Bundle is the complete client-side build output of CompileBundle.
// Pure static .kdm programs produce zero islands and 0 client bytes.
type Bundle struct {
	Package              string            `json:"package"`
	Islands              []*IslandArtifact `json:"islands,omitempty"`
	TotalClientWasmBytes int               `json:"total_client_wasm_bytes"`
	TotalClientJSBytes   int               `json:"total_client_js_bytes"`
	ScopedCSS            string            `json:"scoped_css,omitempty"`
}

// CompileBundle compiles every @island in prog into a real Kuda ir.Module and
// emits a freestanding sub-2 KiB wasm32 binary writing surgical 24-byte GSXM
// binary DOM patch frames over Plan 9 p9.{open,write,clunk} capabilities.
// Pure static programs with zero @island components return 0 client bytes.
func CompileBundle(prog *Program, opts ...BundleOptions) (*Bundle, error) {
	if prog == nil {
		return nil, fmt.Errorf("kdm: nil program")
	}
	var opt BundleOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	maxBytes := opt.MaxIslandBytes
	if maxBytes <= 0 {
		maxBytes = 2048
		if len(prog.KDModules) > 0 {
			maxBytes = 4096
		}
	}

	out := &Bundle{
		Package:   prog.Package,
		ScopedCSS: prog.AllCSS,
	}
	if len(prog.Islands) == 0 {
		return out, nil
	}

	for _, isl := range prog.Islands {
		art, err := compileIslandArtifact(prog.Package, isl, opt.WasmOptions)
		if err != nil {
			return nil, fmt.Errorf("kdm: island %s: %w", isl.Name, err)
		}
		if art.WasmBytes > maxBytes {
			return nil, fmt.Errorf("kdm: island %s wasm size %d B exceeds budget %d B", isl.Name, art.WasmBytes, maxBytes)
		}
		out.Islands = append(out.Islands, art)
		out.TotalClientWasmBytes += art.WasmBytes
	}
	return out, nil
}

func compileIslandArtifact(pkg string, isl *ComponentPlan, wOpts wasm32.Options) (*IslandArtifact, error) {
	islandID := strings.ToLower(isl.Name)
	patchPath := selectDOMPatchPath(isl.Uses, islandID)

	mod := ir.NewModule(pkg + "." + islandID)
	mod.MemoryPages = 2

	// Map component params -> default initial values if constant.
	paramDefaults := make(map[string]int64, len(isl.Params))
	for _, p := range isl.Params {
		if v, ok := evalConstInt(p.Default, nil); ok {
			paramDefaults[p.Name] = v
		}
	}

	// Register reactive signals as mutable WASM globals (preserving bool vs i64).
	sigGlobals := make(map[string]int, len(isl.Signals))
	sigTypes := make(map[string]ir.Type, len(isl.Signals))
	for i, s := range isl.Signals {
		ty := kdmTypeToIR(s.TypeName)
		if ty.Kind == ir.TypeVoid {
			ty = ir.TyI64
		}
		initVal, err := initialSignal(s, paramDefaults, isl.kdModules)
		if err != nil {
			return nil, err
		}
		mod.Globals = append(mod.Globals, &ir.Global{
			ID:      i,
			Name:    s.Name,
			Type:    ty,
			Targets: ir.TargetWasm32,
			InitU64: uint64(initVal),
		})
		sigGlobals[s.Name] = i
		sigTypes[s.Name] = ty
	}

	// Derived expressions map for inline evaluation during GSXM patch emission.
	derivedMap := make(map[string]Expr, len(isl.Derived))
	for _, d := range isl.Derived {
		derivedMap[d.Name] = d.Expr
	}

	// Least-privilege Plan 9 p9.{open,write,clunk} host capability imports
	// matching emit/js/cap_bridge.go verbatim.
	mod.Externs = []*ir.ExternDecl{
		{
			Name:       "p9_open",
			ImportMod:  "p9",
			ImportName: "open",
			Targets:    ir.TargetWasm32,
			Uses:       isl.Uses,
			Params: []ir.Local{
				{ID: 0, Name: "path_ptr", Type: ir.TyU32},
				{ID: 1, Name: "path_len", Type: ir.TyU32},
				{ID: 2, Name: "mode", Type: ir.TyU32},
			},
			Ret: ir.TyI32,
		},
		{
			Name:       "p9_write",
			ImportMod:  "p9",
			ImportName: "write",
			Targets:    ir.TargetWasm32,
			Uses:       isl.Uses,
			Params: []ir.Local{
				{ID: 0, Name: "fid", Type: ir.TyU32},
				{ID: 1, Name: "ptr", Type: ir.TyU32},
				{ID: 2, Name: "len", Type: ir.TyU32},
				{ID: 3, Name: "off", Type: ir.TyU32},
			},
			Ret: ir.TyI32,
		},
		{
			Name:       "p9_clunk",
			ImportMod:  "p9",
			ImportName: "clunk",
			Targets:    ir.TargetWasm32,
			Uses:       isl.Uses,
			Params: []ir.Local{
				{ID: 0, Name: "fid", Type: ir.TyU32},
			},
			Ret: ir.TyVoid,
		},
	}

	// Helper 1: write_lp_str(dst: u32, s: str) -> u32
	fnWriteStr := &ir.Func{
		Name:    "write_lp_str",
		Targets: ir.TargetWasm32,
		Params: []ir.Local{
			{ID: 0, Name: "dst", Type: ir.TyU32, IsParam: true},
			{ID: 1, Name: "s", Type: ir.TyStr, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "n", Type: ir.TyU32},
		},
		Ret: ir.TyU32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 2, Val: &ir.SliceLen{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TyStr}}},
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Val: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}},
			&ir.MemCopy{
				Dst: addU32(&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, 4),
				Src: &ir.SlicePtr{Slice: &ir.LocalGet{LocalID: 1, Ty: ir.TyStr}, Ty: ir.TyU32},
				Len: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
			},
			&ir.Return{Val: &ir.Binary{
				Op:    "+",
				Left:  addU32(&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, 4),
				Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
				Ty:    ir.TyU32,
			}},
		},
	}

	// Helper 2: write_lp_i64(dst: u32, val: i64) -> u32
	// Formats signed 64-bit decimal into disjoint scratch area [dst+32..dst+56]
	// (handling 0, negative values, and INT64_MIN accurately).
	fnWriteI64 := &ir.Func{
		Name:    "write_lp_i64",
		Targets: ir.TargetWasm32,
		Params: []ir.Local{
			{ID: 0, Name: "dst", Type: ir.TyU32, IsParam: true},
			{ID: 1, Name: "val", Type: ir.TyI64, IsParam: true},
		},
		Locals: []ir.Local{
			{ID: 2, Name: "neg", Type: ir.TyBool},
			{ID: 3, Name: "u", Type: ir.TyU64},
			{ID: 4, Name: "pos", Type: ir.TyU32},
			{ID: 5, Name: "n", Type: ir.TyU32},
			{ID: 6, Name: "end", Type: ir.TyU32},
		},
		Ret: ir.TyU32,
		Body: []ir.Stmt{
			&ir.LocalSet{LocalID: 6, Val: addU32(&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, 56)},
			&ir.LocalSet{LocalID: 4, Val: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}},
			&ir.If{
				Cond: &ir.Binary{Op: "<", Left: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 2, Val: &ir.ConstBool{Val: true}},
					&ir.LocalSet{LocalID: 3, Val: &ir.Binary{
						Op:    "-",
						Left:  &ir.ConstInt{Ty: ir.TyU64, Val: 0},
						Right: &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, DstTy: ir.TyU64},
						Ty:    ir.TyU64,
					}},
				},
				Else: []ir.Stmt{
					&ir.LocalSet{LocalID: 2, Val: &ir.ConstBool{Val: false}},
					&ir.LocalSet{LocalID: 3, Val: &ir.Cast{Src: &ir.LocalGet{LocalID: 1, Ty: ir.TyI64}, DstTy: ir.TyU64}},
				},
			},
			&ir.If{
				Cond: &ir.Binary{Op: "==", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 4, Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 1}, Ty: ir.TyU32}},
					&ir.MemStore{Kind: ir.TypeU8, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Val: &ir.ConstInt{Ty: ir.TyU32, Val: '0'}},
				},
				Else: []ir.Stmt{
					&ir.While{
						Cond: &ir.Binary{Op: ">", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 0}, Ty: ir.TyBool},
						Body: []ir.Stmt{
							&ir.LocalSet{LocalID: 4, Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 1}, Ty: ir.TyU32}},
							&ir.MemStore{
								Kind: ir.TypeU8,
								Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32},
								Val: &ir.Binary{
									Op: "+",
									Left: &ir.Cast{
										Src:   &ir.Binary{Op: "%", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 10}, Ty: ir.TyU64},
										DstTy: ir.TyU32,
									},
									Right: &ir.ConstInt{Ty: ir.TyU32, Val: '0'},
									Ty:    ir.TyU32,
								},
							},
							&ir.LocalSet{LocalID: 3, Val: &ir.Binary{Op: "/", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyU64}, Right: &ir.ConstInt{Ty: ir.TyU64, Val: 10}, Ty: ir.TyU64}},
						},
					},
				},
			},
			&ir.If{
				Cond: &ir.LocalGet{LocalID: 2, Ty: ir.TyBool},
				Then: []ir.Stmt{
					&ir.LocalSet{LocalID: 4, Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 1}, Ty: ir.TyU32}},
					&ir.MemStore{Kind: ir.TypeU8, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Val: &ir.ConstInt{Ty: ir.TyU32, Val: '-'}},
				},
			},
			&ir.LocalSet{LocalID: 5, Val: &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 6, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Ty: ir.TyU32}},
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, Val: &ir.LocalGet{LocalID: 5, Ty: ir.TyU32}},
			&ir.MemCopy{
				Dst: addU32(&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, 4),
				Src: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32},
				Len: &ir.LocalGet{LocalID: 5, Ty: ir.TyU32},
			},
			&ir.Return{Val: &ir.Binary{
				Op:    "+",
				Left:  addU32(&ir.LocalGet{LocalID: 0, Ty: ir.TyU32}, 4),
				Right: &ir.LocalGet{LocalID: 5, Ty: ir.TyU32},
				Ty:    ir.TyU32,
			}},
		},
	}

	// Helper 3: emit_patches(req_id: u32) -> i32
	// Writes a 24-byte GSXM OpcodePatches frame into an O(1) lexical bump arena,
	// sends it to Plan 9 p9.open(patchPath, 1) -> p9.write -> defer p9.clunk.
	pathLit := &ir.ConstStr{Val: patchPath}
	arenaStmts := []ir.Stmt{
		&ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "__kd_arena_alloc", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU32, Val: 512}}, Ty: ir.TyU32}},
		&ir.LocalSet{LocalID: 3, Val: &ir.Call{
			FuncName: "p9_open",
			IsExtern: true,
			Args: []ir.Expr{
				&ir.SlicePtr{Slice: pathLit, Ty: ir.TyU32},
				&ir.SliceLen{Slice: pathLit},
				&ir.ConstInt{Ty: ir.TyU32, Val: 1}, // O_WRONLY (cap_bridge normMode(1) = CapWO)
			},
			Ty: ir.TyI32,
		}},
		&ir.If{
			Cond: &ir.Binary{Op: "<=", Left: &ir.LocalGet{LocalID: 3, Ty: ir.TyI32}, Right: &ir.ConstInt{Ty: ir.TyI32, Val: 0}, Ty: ir.TyBool},
			Then: []ir.Stmt{&ir.Return{Val: &ir.LocalGet{LocalID: 3, Ty: ir.TyI32}}},
		},
		&ir.Defer{
			Body: []ir.Stmt{
				&ir.Eval{Expr: &ir.Call{
					FuncName: "p9_clunk",
					IsExtern: true,
					Args:     []ir.Expr{&ir.Cast{Src: &ir.LocalGet{LocalID: 3, Ty: ir.TyI32}, DstTy: ir.TyU32}},
					Ty:       ir.TyVoid,
				}},
			},
		},
		// Payload cursor p = buf + 24
		&ir.LocalSet{LocalID: 4, Val: addU32(&ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, 24)},
		// islandID lp-str
		&ir.LocalSet{LocalID: 4, Val: &ir.Call{
			FuncName: "write_lp_str",
			Args:     []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, &ir.ConstStr{Val: islandID}},
			Ty:       ir.TyU32,
		}},
		// patch count u32le
		&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Val: &ir.ConstInt{Ty: ir.TyU32, Val: uint64(len(isl.IslandBindings))}},
		&ir.LocalSet{LocalID: 4, Val: addU32(&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, 4)},
	}

	lc := &mirLowerCtx{
		sigGlobals: sigGlobals,
		sigTypes:   sigTypes,
		derivedMap: derivedMap,
		locals:     make(map[string]localInfo),
		kdModules:  isl.kdModules,
		linker:     newKDImportLinker(mod, isl.kdModules),
	}

	// Emit one GSXM PatchSetText (kind=0) per reactive DOM binding.
	for _, b := range isl.IslandBindings {
		valExpr := lc.lowerExpr(b.Expr, 0)
		if lc.err != nil {
			return nil, lc.err
		}
		if b.match != nil {
			var err error
			valExpr, err = lc.matchText(b, valExpr)
			if err != nil {
				return nil, err
			}
		}
		var textStmt ir.Stmt
		if valExpr.Type().Kind == ir.TypeStr {
			textStmt = &ir.LocalSet{LocalID: 4, Val: &ir.Call{FuncName: "write_lp_str", Args: []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, valExpr}, Ty: ir.TyU32}}
		} else if valExpr.Type().Kind == ir.TypeBool {
			textStmt = &ir.If{
				Cond: valExpr,
				Then: []ir.Stmt{&ir.LocalSet{LocalID: 4, Val: &ir.Call{
					FuncName: "write_lp_str",
					Args:     []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, &ir.ConstStr{Val: "true"}},
					Ty:       ir.TyU32,
				}}},
				Else: []ir.Stmt{&ir.LocalSet{LocalID: 4, Val: &ir.Call{
					FuncName: "write_lp_str",
					Args:     []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, &ir.ConstStr{Val: "false"}},
					Ty:       ir.TyU32,
				}}},
			}
		} else {
			if valExpr.Type().Kind != ir.TypeI64 {
				valExpr = &ir.Cast{Src: valExpr, DstTy: ir.TyI64}
			}
			textStmt = &ir.LocalSet{LocalID: 4, Val: &ir.Call{
				FuncName: "write_lp_i64",
				Args:     []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, valExpr},
				Ty:       ir.TyU32,
			}}
		}
		// kind = 0 (PatchSetText)
		arenaStmts = append(arenaStmts,
			&ir.MemStore{Kind: ir.TypeU8, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			&ir.LocalSet{LocalID: 4, Val: addU32(&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, 1)},
			// path lp-str
			&ir.LocalSet{LocalID: 4, Val: &ir.Call{
				FuncName: "write_lp_str",
				Args:     []ir.Expr{&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, &ir.ConstStr{Val: b.Path}},
				Ty:       ir.TyU32,
			}},
			// empty tag lp-str (u32le 0)
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			&ir.LocalSet{LocalID: 4, Val: addU32(&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, 4)},
			// text lp-str (formatted reactive expression)
			textStmt,
			// empty attr lp-str (u32le 0) + childrenCount (u32le 0)
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Offset: 4, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0}},
			&ir.LocalSet{LocalID: 4, Val: addU32(&ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, 8)},
		)
	}

	// Write 24-byte GSXM header at buf and transmit frame.
	totalLen := &ir.Binary{Op: "-", Left: &ir.LocalGet{LocalID: 4, Ty: ir.TyU32}, Right: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Ty: ir.TyU32}
	payLen := &ir.Binary{Op: "-", Left: totalLen, Right: &ir.ConstInt{Ty: ir.TyU32, Val: 24}, Ty: ir.TyU32}
	arenaStmts = append(arenaStmts,
		&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 0, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 0x4d585347}},
		&ir.MemStore{Kind: ir.TypeU16LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 4, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 1}},
		&ir.MemStore{Kind: ir.TypeU16LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 6, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 3}},
		&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 8, Val: &ir.LocalGet{LocalID: 0, Ty: ir.TyU32}},
		&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 12, Val: payLen},
		&ir.MemStore{Kind: ir.TypeI32LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 16, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 0}},
		&ir.MemStore{Kind: ir.TypeU32LE, Addr: &ir.LocalGet{LocalID: 2, Ty: ir.TyU32}, Offset: 20, Val: &ir.ConstInt{Ty: ir.TyU32, Val: 1}},
		&ir.Return{Val: &ir.Call{
			FuncName: "p9_write",
			IsExtern: true,
			Args: []ir.Expr{
				&ir.Cast{Src: &ir.LocalGet{LocalID: 3, Ty: ir.TyI32}, DstTy: ir.TyU32},
				&ir.LocalGet{LocalID: 2, Ty: ir.TyU32},
				totalLen,
				&ir.ConstInt{Ty: ir.TyU32, Val: 0},
			},
			Ty: ir.TyI32,
		}},
	)

	arenaCap := uint64(1024)
	allocSz := uint64(512)
	if len(isl.IslandBindings) > 6 {
		allocSz = uint64(128 + len(isl.IslandBindings)*96)
		arenaCap = allocSz + 512
	}
	arenaStmts[0] = &ir.LocalSet{LocalID: 2, Val: &ir.Call{FuncName: "__kd_arena_alloc", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU32, Val: allocSz}}, Ty: ir.TyU32}}

	fnEmitPatches := &ir.Func{
		Name:        "emit_patches",
		Targets:     ir.TargetWasm32,
		Uses:        isl.Uses,
		AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
		Params:      []ir.Local{{ID: 0, Name: "req_id", Type: ir.TyU32, IsParam: true}},
		Locals: []ir.Local{
			{ID: 1, Name: "frame", Type: ir.TyArena},
			{ID: 2, Name: "buf", Type: ir.TyU32},
			{ID: 3, Name: "fid", Type: ir.TyI32},
			{ID: 4, Name: "p", Type: ir.TyU32},
		},
		Ret: ir.TyI32,
		Body: []ir.Stmt{
			&ir.ArenaBlock{
				LocalID:  1,
				Name:     "frame",
				Capacity: &ir.ConstInt{Ty: ir.TyU32, Val: arenaCap},
				Body:     arenaStmts,
			},
		},
	}

	mod.Funcs = append(mod.Funcs, fnWriteStr, fnWriteI64, fnEmitPatches)
	var exports []string

	// Export init(params...) if island declares params matching signals.
	primarySigTy := ir.TyI64
	if len(isl.Signals) > 0 {
		primarySigTy = sigTypes[isl.Signals[0].Name]
	}
	if len(isl.Params) > 0 && len(isl.Signals) > 0 {
		initParams := make([]ir.Local, len(isl.Params))
		var initBody []ir.Stmt
		for i, p := range isl.Params {
			pty := kdmTypeToIR(p.TypeName)
			if pty.Kind == ir.TypeVoid {
				pty = ir.TyI64
			}
			initParams[i] = ir.Local{ID: i, Name: p.Name, Type: pty, IsParam: true}
		}
		initCtx := *lc
		initCtx.locals = map[string]localInfo{}
		for i, p := range initParams {
			initCtx.locals[p.Name] = localInfo{id: i, ty: p.Type}
		}
		for i, s := range isl.Signals {
			if s.Init == nil {
				continue
			}
			val := initCtx.lowerExpr(s.Init, 0)
			if initCtx.err != nil {
				return nil, initCtx.err
			}
			initBody = append(initBody, &ir.GlobalSet{GlobalID: i, Val: coerceIRType(val, sigTypes[s.Name])})
		}
		initBody = append(initBody, &ir.Eval{
			Expr: &ir.Call{FuncName: "emit_patches", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU32, Val: 0}}, Ty: ir.TyI32},
		})
		initBody = append(initBody, &ir.Return{Val: &ir.GlobalGet{GlobalID: 0, Ty: primarySigTy}})
		mod.Funcs = append(mod.Funcs, &ir.Func{
			Name:        "init",
			ExportName:  "init",
			Pub:         true,
			Targets:     ir.TargetWasm32,
			Uses:        isl.Uses,
			AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
			Params:      initParams,
			Ret:         primarySigTy,
			Body:        initBody,
		})
		exports = append(exports, "init")
	}

	// Lower each inline Kuda func handler into an exported WASM32 function.
	for _, fn := range isl.Fns {
		retTy := primarySigTy
		if fn.Fallible {
			retTy = ir.ResultOf(ir.TyVoid, nil)
		} else if strings.HasPrefix(fn.RetType, "!") {
			retTy = ir.ResultOf(kdmTypeToIR(fn.RetType[1:]), nil)
		} else if fn.RetType != "" {
			retTy = kdmTypeToIR(fn.RetType)
		} else if len(isl.Signals) == 0 {
			retTy = ir.TyVoid
		}
		fctx := &mirLowerCtx{
			sigGlobals:   sigGlobals,
			sigTypes:     sigTypes,
			derivedMap:   derivedMap,
			locals:       make(map[string]localInfo),
			kdModules:    isl.kdModules,
			linker:       lc.linker,
			retTy:        retTy,
			primarySigTy: primarySigTy,
		}
		var params []ir.Local
		for i, p := range fn.Params {
			ty := kdmTypeToIR(p.TypeName)
			params = append(params, ir.Local{ID: i, Name: p.Name, Type: ty, IsParam: true})
			fctx.locals[p.Name] = localInfo{id: i, ty: ty}
		}
		fctx.nextLocalID = len(params)
		body := fctx.lowerStmts(fn.Body, len(isl.Signals) > 0)
		if fctx.err != nil {
			return nil, fctx.err
		}
		// Ensure signal-mutating handlers emit binary GSXM patch frame and return primary signal.
		hasExplicitReturn := len(body) > 0
		if hasExplicitReturn {
			if _, ok := body[len(body)-1].(*ir.Return); !ok {
				hasExplicitReturn = false
			}
		}
		if !hasExplicitReturn {
			if len(isl.Signals) > 0 {
				body = append(body, &ir.Eval{
					Expr: &ir.Call{FuncName: "emit_patches", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU32, Val: 0}}, Ty: ir.TyI32},
				})
			}
			if retTy.Kind == ir.TypeResult {
				if retTy.Elem != nil && retTy.Elem.Kind != ir.TypeVoid {
					return nil, fmt.Errorf("fallible handler %s needs a return value", fn.Name)
				}
				body = append(body, &ir.Return{})
			} else if retTy.Kind != ir.TypeVoid && len(isl.Signals) > 0 {
				body = append(body, &ir.Return{Val: &ir.GlobalGet{GlobalID: 0, Ty: primarySigTy}})
			}
		}
		mod.Funcs = append(mod.Funcs, &ir.Func{
			Name:        fn.Name,
			ExportName:  fn.Name,
			Pub:         true,
			Targets:     ir.TargetWasm32,
			Uses:        mergeUses(isl.Uses, fn.Uses),
			AssertFacts: []ir.AssertFact{{Field: "allocates", Op: "==", Value: "none"}},
			Params:      params,
			Locals:      fctx.extraLocals,
			Ret:         retTy,
			Body:        body,
		})
		exports = append(exports, fn.Name)
	}

	for _, event := range isl.EventBindings {
		if event.call == nil {
			continue
		}
		thunk, err := lc.bindEvent(event, mod)
		if err != nil {
			return nil, err
		}
		mod.Funcs = append(mod.Funcs, thunk)
		exports = append(exports, thunk.Name)
	}
	art, err := wasm32.EmitArtifact(mod, wOpts)
	if err != nil {
		return nil, err
	}

	sriSum := sha512.Sum384(art.Bytes)
	sri := "sha384-" + base64.StdEncoding.EncodeToString(sriSum[:])

	return &IslandArtifact{
		Name:      isl.Name,
		IslandID:  islandID,
		Wasm:      art.Bytes,
		WasmBytes: len(art.Bytes),
		SRI:       sri,
		Uses:      isl.Uses,
		Exports:   exports,
		Bindings:  isl.IslandBindings,
		Events:    isl.EventBindings,
		PatchPath: patchPath,
		Receipt:   art.Receipt,
		Module:    mod,
	}, nil
}

type localInfo struct {
	id int
	ty ir.Type
}

type mirLowerCtx struct {
	sigGlobals   map[string]int
	sigTypes     map[string]ir.Type
	derivedMap   map[string]Expr
	locals       map[string]localInfo
	extraLocals  []ir.Local
	nextLocalID  int
	kdModules    map[string]*KDModule
	linker       *kdImportLinker
	retTy        ir.Type
	primarySigTy ir.Type
	err          error
}

func (c *mirLowerCtx) lowerStmts(stmts []Stmt, emitPatchOnReturn bool) []ir.Stmt {
	var out []ir.Stmt
	for _, st := range stmts {
		switch x := st.(type) {
		case *LetStmt:
			var init ir.Expr
			if x.Init != nil {
				init = c.lowerExpr(x.Init, 0)
			}
			ty := ir.TyI64
			if init != nil {
				ty = init.Type()
			}
			if x.TypeName != "" && ty.Kind != ir.TypeStruct && ty.Kind != ir.TypeResult && ty.Kind != ir.TypeEnum {
				ty = kdmTypeToIR(x.TypeName)
			}
			id := c.nextLocalID
			c.nextLocalID++
			c.extraLocals = append(c.extraLocals, ir.Local{ID: id, Name: x.Name, Type: ty, Mutable: x.Mutable})
			c.locals[x.Name] = localInfo{id: id, ty: ty}
			if x.Init != nil {
				out = append(out, &ir.LocalSet{LocalID: id, Val: coerceIRType(init, ty)})
			}
		case *AssignStmt:
			val := c.lowerExpr(x.Val, 0)
			if gid, ok := c.sigGlobals[x.Target]; ok {
				sty := c.sigTypes[x.Target]
				if sty.Kind == ir.TypeInvalid {
					sty = ir.TyI64
				}
				val = coerceIRType(val, sty)
				if x.Op != "=" {
					op := strings.TrimSuffix(x.Op, "=")
					val = &ir.Binary{Op: op, Left: &ir.GlobalGet{GlobalID: gid, Ty: sty}, Right: val, Ty: sty}
				}
				out = append(out, &ir.GlobalSet{GlobalID: gid, Val: val})
			} else if li, ok := c.locals[x.Target]; ok {
				val = coerceIRType(val, li.ty)
				if x.Op != "=" {
					op := strings.TrimSuffix(x.Op, "=")
					val = &ir.Binary{Op: op, Left: &ir.LocalGet{LocalID: li.id, Ty: li.ty}, Right: val, Ty: li.ty}
				}
				out = append(out, &ir.LocalSet{LocalID: li.id, Val: val})
			}
		case *GuardStmt:
			out = append(out, &ir.If{
				Cond: &ir.Unary{Op: "!", Operand: c.lowerExpr(x.Cond, 0), Ty: ir.TyBool},
				Then: c.lowerStmts(x.Else, emitPatchOnReturn),
			})
		case *IfStmt:
			out = append(out, &ir.If{
				Cond: c.lowerExpr(x.Cond, 0),
				Then: c.lowerStmts(x.Then, emitPatchOnReturn),
				Else: c.lowerStmts(x.Else, emitPatchOnReturn),
			})
		case *ReturnStmt:
			if emitPatchOnReturn {
				out = append(out, &ir.Eval{
					Expr: &ir.Call{FuncName: "emit_patches", Args: []ir.Expr{&ir.ConstInt{Ty: ir.TyU32, Val: 0}}, Ty: ir.TyI32},
				})
			}
			if c.retTy.Kind == ir.TypeResult {
				var val ir.Expr
				if x.Val != nil {
					val = c.lowerExpr(x.Val, 0)
				}
				out = append(out, &ir.Return{Val: val})
			} else if x.Val != nil {
				out = append(out, &ir.Return{Val: coerceIRType(c.lowerExpr(x.Val, 0), c.retTy)})
			} else if emitPatchOnReturn && c.retTy.Kind != ir.TypeVoid && c.primarySigTy.Kind != ir.TypeInvalid {
				out = append(out, &ir.Return{Val: &ir.GlobalGet{GlobalID: 0, Ty: c.primarySigTy}})
			} else {
				out = append(out, &ir.Return{})
			}
		case *ExprStmt:
			out = append(out, &ir.Eval{Expr: c.lowerExpr(x.Expr, 0)})
		}
	}
	return out
}

func (c *mirLowerCtx) lowerExpr(e Expr, depth int) ir.Expr {
	if e == nil || depth > 8 {
		return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
	}
	switch x := e.(type) {
	case *IntLitExpr:
		return &ir.ConstInt{Ty: ir.TyI64, Val: uint64(x.Val)}
	case *FloatLitExpr:
		return &ir.ConstFloat{Val: x.Val, Ty: ir.TyF64}
	case *BoolLitExpr:
		return &ir.ConstBool{Val: x.Val}
	case *StrLitExpr:
		return &ir.ConstStr{Val: x.Val}
	case *ParenExpr:
		return c.lowerExpr(x.Inner, depth)
	case *IdentExpr:
		if li, ok := c.locals[x.Name]; ok {
			return &ir.LocalGet{LocalID: li.id, Ty: li.ty}
		}
		if gid, ok := c.sigGlobals[x.Name]; ok {
			sty := c.sigTypes[x.Name]
			if sty.Kind == ir.TypeInvalid {
				sty = ir.TyI64
			}
			return &ir.GlobalGet{GlobalID: gid, Ty: sty}
		}
		if de, ok := c.derivedMap[x.Name]; ok {
			return c.lowerExpr(de, depth+1)
		}
		return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
	case *UnaryExpr:
		op := c.lowerExpr(x.Operand, depth)
		if x.Op == "?" {
			if c.retTy.Kind != ir.TypeResult || op.Type().Kind != ir.TypeResult || op.Type().Elem == nil {
				c.err = fmt.Errorf("invalid ? on %s", FormatExpr(x.Operand))
				return &ir.ConstInt{Ty: ir.TyI64}
			}
			return &ir.TryExpr{Operand: op, Ty: *op.Type().Elem}
		}
		if x.Op == "-" {
			return &ir.Binary{Op: "-", Left: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Right: op, Ty: ir.TyI64}
		}
		return &ir.Unary{Op: x.Op, Operand: op, Ty: op.Type()}
	case *BinaryExpr:
		l := c.lowerExpr(x.Left, depth)
		r := c.lowerExpr(x.Right, depth)
		ty := ir.TyI64
		switch x.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			ty = ir.TyBool
			if x.Op == "&&" || x.Op == "||" {
				l = coerceIRType(l, ir.TyBool)
				r = coerceIRType(r, ir.TyBool)
			} else if l.Type().Kind != r.Type().Kind {
				l = coerceIRType(l, ir.TyI64)
				r = coerceIRType(r, ir.TyI64)
			}
		default:
			l = coerceIRType(l, ir.TyI64)
			r = coerceIRType(r, ir.TyI64)
		}
		return &ir.Binary{Op: x.Op, Left: l, Right: r, Ty: ty}
	case *MemberExpr:
		base := c.lowerExpr(x.Base, depth+1)
		if ty, off, ok := fieldType(c.linker.islandMod, base.Type(), x.Field); ok {
			return &ir.FieldGet{Base: base, Field: x.Field, Ty: ty, Offset: off}
		}
		c.err = fmt.Errorf("unknown field %q on %s", x.Field, base.Type().Name)
	case *CallExpr:
		if km, fn, matched := lookupKDModuleAlias(c.kdModules, x.Callee); matched && c.linker != nil {
			if fn == nil {
				c.err = fmt.Errorf("module %q does not define function %q", km.Alias, exprCalleeName(x.Callee))
				return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
			}
			if !visibleKD(km, fn, x.Callee) {
				c.err = fmt.Errorf("cannot call private function %s.%s", km.Alias, fn.Name)
				return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
			}
			mangled, srcFn, err := c.linker.ensureFunc(km.Alias, fn.Name)
			if err != nil {
				c.err = err
				return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
			}
			args := make([]ir.Expr, len(x.Args))
			for i, a := range x.Args {
				la := c.lowerExpr(a, depth+1)
				if i < len(srcFn.Params) {
					la = coerceIRType(la, srcFn.Params[i].Type)
				}
				args[i] = la
			}
			call := &ir.Call{FuncName: mangled, Args: args, Ty: srcFn.Ret}
			return call
		}
	}
	return &ir.ConstInt{Ty: ir.TyI64, Val: 0}
}

func coerceIRType(e ir.Expr, target ir.Type) ir.Expr {
	if e == nil || target.Kind == ir.TypeInvalid || target.Kind == ir.TypeVoid {
		return e
	}
	if e.Type().Kind == target.Kind {
		return e
	}
	if target.Kind == ir.TypeBool {
		return &ir.Binary{Op: "!=", Left: coerceIRType(e, ir.TyI64), Right: &ir.ConstInt{Ty: ir.TyI64, Val: 0}, Ty: ir.TyBool}
	}
	return &ir.Cast{Src: e, DstTy: target}
}

func selectDOMPatchPath(uses []ir.UsesRow, islandID string) string {
	for _, u := range uses {
		if ir.CapPrefixSubsumes("/dom", u.Path) && u.Mode.Subsumes(ir.CapWO) {
			p := strings.TrimSuffix(u.Path, "/")
			if p == "/dom" {
				return "/dom/island/" + islandID + "/patches"
			}
			if strings.HasSuffix(p, "/patches") {
				return p
			}
			return p + "/patches"
		}
	}
	return "/dom/island/" + islandID + "/patches"
}

func evalConstInt(e Expr, env map[string]int64) (int64, bool) {
	if e == nil {
		return 0, false
	}
	switch x := e.(type) {
	case *BoolLitExpr:
		if x.Val {
			return 1, true
		}
		return 0, true
	case *IntLitExpr:
		return x.Val, true
	case *IdentExpr:
		if env != nil {
			v, ok := env[x.Name]
			return v, ok
		}
	case *UnaryExpr:
		v, ok := evalConstInt(x.Operand, env)
		if ok && x.Op == "-" {
			return -v, true
		}
	case *BinaryExpr:
		l, ok1 := evalConstInt(x.Left, env)
		r, ok2 := evalConstInt(x.Right, env)
		if !ok1 || !ok2 {
			return 0, false
		}
		switch x.Op {
		case "+":
			return l + r, true
		case "-":
			return l - r, true
		case "*":
			return l * r, true
		case "/":
			if r != 0 {
				return l / r, true
			}
		}
	case *ParenExpr:
		return evalConstInt(x.Inner, env)
	}
	return 0, false
}

func kdmTypeToIR(name string) ir.Type {
	switch name {
	case "i32":
		return ir.TyI32
	case "u32":
		return ir.TyU32
	case "i64", "Duration", "Money":
		return ir.TyI64
	case "u64", "Bytes":
		return ir.TyU64
	case "f32":
		return ir.TyF32
	case "f64":
		return ir.TyF64
	case "bool":
		return ir.TyBool
	case "str":
		return ir.TyStr
	case "void", "":
		return ir.TyVoid
	default:
		return ir.TyI64
	}
}

func addU32(base ir.Expr, n uint32) ir.Expr {
	return &ir.Binary{Op: "+", Left: base, Right: &ir.ConstInt{Ty: ir.TyU32, Val: uint64(n)}, Ty: ir.TyU32}
}
