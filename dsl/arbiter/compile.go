package arbiter

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
)

// CompileOptions configures multi-target Arbiter policy compilation.
type CompileOptions struct {
	OutDir         string // Optional root directory to write generated target artifacts
	FTLCPath       string // Optional override for ftlc path
	NodePath       string // Optional override for node path
	GoPkgName      string // Optional Go package name override for emit/gopkg
	GoModulePath   string // Optional go.mod path for generated gopkg
	EmitParityTest bool   // Emit 1,000-trial parity + -race tests in gopkg
	SkipC23Binary  bool   // Emit C23 source only without invoking ftlc
	PureGoOnly     bool   // Force pure-Go gopkg emission (e.g. hosts without ftlc)
}

// CompiledBundle holds the single lowered Kuda `ir.Module` and all 3 compiled
// backend artifacts produced from one `.arb` policy source.
type CompiledBundle struct {
	Policy       *Policy          `json:"-"`
	Module       *ir.Module       `json:"-"`
	Spec         *LoweredSpec     `json:"spec"`
	C23Source    string            `json:"-"`
	C23SHA256    string            `json:"c23_sha256"`
	C23ZeroAlloc bool              `json:"c23_zero_alloc"`
	C23Facts     []ir.FtlcFact     `json:"c23_facts,omitempty"`
	C23FuncNames map[string]string `json:"c23_func_names,omitempty"`
	C23Time      time.Duration     `json:"c23_time_ns"`
	C23Binary    string            `json:"c23_binary,omitempty"`
	C23BinBytes  int64             `json:"c23_bin_bytes,omitempty"`
	GoPkgFiles   map[string][]byte `json:"-"`
	GoPkgResult  *gopkg.Result    `json:"gopkg_result,omitempty"`
	GoPkgTime    time.Duration    `json:"gopkg_time_ns"`
	WasmBytes    []byte           `json:"-"`
	WasmRawBytes int              `json:"wasm_raw_bytes"`
	WasmGzBytes  int              `json:"wasm_gz_bytes"`
	WasmReceipt  *ir.Receipt      `json:"wasm_receipt,omitempty"`
	WasmTime     time.Duration    `json:"wasm_time_ns"`
}

// EvalReport captures one policy evaluation result and its 64-bit `ArbitraceHash`.
type EvalReport struct {
	PolicyName    string          `json:"policy_name"`
	Decision      DecodedDecision `json:"decision"`
	ArbitraceHash uint64          `json:"arbitrace_hash"`
	Expert        *DecodedExpert  `json:"expert,omitempty"`
	MatchedRules  []string        `json:"matched_rules,omitempty"`
}

// CompileAll lowers `p` once into a Kuda `ir.Module` and compiles that single IR
// to all 3 Kuda backends:
//   1. Native C23 (`emit/c23` -> `ftlc -std=gnu23 -O3 --facts`, zero heap allocs),
//   2. `CGO_ENABLED=0` Go package (`emit/gopkg`, Plan 9 `.s` + `-race` pure-Go twin),
//   3. Freestanding `wasm32` (`emit/wasm32`, target `< 4 KiB` raw `.wasm`).
func CompileAll(ctx context.Context, p *Policy, opts ...CompileOptions) (*CompiledBundle, error) {
	var opt CompileOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	mod, spec, err := Lower(p)
	if err != nil {
		return nil, err
	}

	bundle := &CompiledBundle{
		Policy: p,
		Module: mod,
		Spec:   spec,
	}

	// 1. Native C23 (`emit/c23` -> `ftlc -O3 --facts`).
	t0 := time.Now()
	c23Opts := c23.DefaultOptions()
	c23Opts.EmitMainWrapper = false
	c23Opts.EmitLineDirectives = false
	emittedC, err := c23.Emit(mod, c23Opts)
	if err != nil {
		return nil, fmt.Errorf("arbiter: emit/c23: %w", err)
	}
	bundle.C23Source = emittedC.Source
	bundle.C23SHA256 = emittedC.SourceSHA256
	bundle.C23FuncNames = emittedC.FuncNames

	if !opt.SkipC23Binary {
		ftlcBin := strings.TrimSpace(opt.FTLCPath)
		if ftlcBin == "" {
			if found, ferr := c23.FindFTLC(); ferr == nil {
				ftlcBin = found
			}
		}
		if ftlcBin != "" {
			outDir := opt.OutDir
			tmpDir := ""
			if outDir == "" {
				var terr error
				tmpDir, terr = os.MkdirTemp("", "kuda-arb-c23-*")
				if terr != nil {
					return nil, terr
				}
				defer os.RemoveAll(tmpDir)
				outDir = tmpDir
			}
			cPath := filepath.Join(outDir, mod.Package+".c")
			factsCPath := filepath.Join(outDir, mod.Package+"_facts.c")
			binPath := filepath.Join(outDir, mod.Package)
			factsPath := filepath.Join(outDir, mod.Package+".facts.json")
			if err := os.WriteFile(cPath, []byte(emittedC.Source), 0o644); err != nil {
				return nil, err
			}
			// Append a minimal linked `main()` calling every exported Arbiter entrypoint so
			// `ftlc --facts=` analyzes all policy functions (not dead-stripped) and proves
			// `allocates: null` + `syscall: null` across 100% of user functions.
			probeSrc := buildFactsProbeC(emittedC.Source, emittedC.FuncNames, spec)
			if err := os.WriteFile(factsCPath, []byte(probeSrc), 0o644); err != nil {
				return nil, err
			}
			cmd := exec.CommandContext(ctx, ftlcBin,
				"-std=gnu23", "-O3", "-Wall", "-Wextra",
				"--facts="+factsPath, factsCPath, "-o", binPath)
			out, cerr := cmd.CombinedOutput()
			if cerr != nil {
				return nil, fmt.Errorf("arbiter: ftlc compile C23 failed: %w\n%s", cerr, string(out))
			}
			rawFacts, ferr := os.ReadFile(factsPath)
			if ferr != nil {
				return nil, fmt.Errorf("arbiter: read ftlc facts %s: %w", factsPath, ferr)
			}
			parsedFacts, allZero, userCount, perr := c23.ParseFTLCFactsDetailed(rawFacts)
			if perr != nil {
				return nil, fmt.Errorf("arbiter: parse ftlc facts: %w", perr)
			}
			bundle.C23Facts = parsedFacts
			bundle.C23ZeroAlloc = allZero && userCount > 0
			if st, serr := os.Stat(binPath); serr == nil {
				bundle.C23BinBytes = st.Size()
				if opt.OutDir != "" {
					bundle.C23Binary = binPath
				}
			}
		}
	}
	bundle.C23Time = time.Since(t0)

	// 2. Zero-CGo Go Package (`emit/gopkg`).
	t1 := time.Now()
	gpOpts := gopkg.Options{
		PackageName:         opt.GoPkgName,
		ModulePath:          opt.GoModulePath,
		FTLCPath:            opt.FTLCPath,
		EmitParityTest:      opt.EmitParityTest,
		PureGoOnly:          opt.PureGoOnly,
		AllowPureGoFallback: true,
	}
	gpFiles, gpRes, err := gopkg.EmitFiles(mod, gpOpts)
	if err != nil {
		return nil, fmt.Errorf("arbiter: emit/gopkg: %w", err)
	}
	bundle.GoPkgFiles = gpFiles
	bundle.GoPkgResult = gpRes
	bundle.GoPkgTime = time.Since(t1)

	if opt.OutDir != "" {
		gpDir := filepath.Join(opt.OutDir, "gopkg")
		if err := os.MkdirAll(gpDir, 0o755); err != nil {
			return nil, err
		}
		for name, content := range gpFiles {
			if err := os.WriteFile(filepath.Join(gpDir, name), content, 0o644); err != nil {
				return nil, err
			}
		}
		gpRes.OutDir = gpDir
	}

	// 3. Freestanding WASM32 (`emit/wasm32`).
	t2 := time.Now()
	wasmArt, err := wasm32.EmitArtifact(mod)
	if err != nil {
		return nil, fmt.Errorf("arbiter: emit/wasm32: %w", err)
	}
	bundle.WasmBytes = wasmArt.Bytes
	bundle.WasmRawBytes = len(wasmArt.Bytes)
	bundle.WasmGzBytes = gzipLen(wasmArt.Bytes)
	bundle.WasmReceipt = wasmArt.Receipt
	bundle.WasmTime = time.Since(t2)

	if opt.OutDir != "" {
		if err := os.WriteFile(filepath.Join(opt.OutDir, mod.Package+".wasm"), wasmArt.Bytes, 0o644); err != nil {
			return nil, err
		}
	}

	return bundle, nil
}

func gzipLen(data []byte) int {
	var buf bytes.Buffer
	gw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = gw.Write(data)
	_ = gw.Close()
	return buf.Len()
}

// FindNode locates Node.js for live WASM32 differential verification.
func FindNode(explicit string) (string, error) {
	if s := strings.TrimSpace(explicit); s != "" {
		return s, nil
	}
	for _, env := range []string{"KUDA_NODE", "NODE"} {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" {
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p, nil
			}
		}
	}
	if p, err := exec.LookPath("node"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", "node"))
		sort.Slice(matches, func(i, j int) bool {
			return compareNodeSemver(filepath.Base(filepath.Dir(filepath.Dir(matches[i]))),
				filepath.Base(filepath.Dir(filepath.Dir(matches[j])))) > 0
		})
		for _, cand := range matches {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, nil
			}
		}
	}
	return "", fmt.Errorf("arbiter: node binary not found in KUDA_NODE, NODE, PATH, or ~/.nvm")
}

func compareNodeSemver(a, b string) int {
	pa := strings.Split(strings.TrimPrefix(a, "v"), ".")
	pb := strings.Split(strings.TrimPrefix(b, "v"), ".")
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(pa) {
			ai, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			bi, _ = strconv.Atoi(pb[i])
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

// EvalReference evaluates `p` directly against `input` using exact mirror semantics
// of the lowered Kuda `ir.Module` (returning decision word, 64-bit `ArbitraceHash`,
// matched rule names, and optional expert-session fixpoint output).
func EvalReference(p *Policy, spec *LoweredSpec, input map[string]any) EvalReport {
	ctxVals := spec.EncodeContextI64(input)
	consts := make(map[string]Expr, len(p.Consts))
	for _, c := range p.Consts {
		consts[c.Name] = c.Value
	}
	segs := make(map[string]Expr, len(p.Segments))
	for _, s := range p.Segments {
		segs[s.Name] = s.Cond
	}

	evalBool := func(segName string, cond Expr, rollout RolloutSpec, seed uint64) bool {
		if segName != "" {
			if sc, ok := segs[segName]; ok {
				if !refEvalBool(sc, spec, ctxVals, consts) {
					return false
				}
			}
		}
		if cond != nil {
			if !refEvalBool(cond, spec, ctxVals, consts) {
				return false
			}
		}
		if rollout.Enabled {
			if rollout.Percent <= 0 {
				return false
			}
			if rollout.Percent < 100 {
				path := rollout.By
				if path == "" {
					path = "subject.id"
				}
				var subj uint64
				if idx, ok := spec.FieldByPath[path]; ok {
					subj = uint64(ctxVals[idx])
				}
				bucket := ((subj ^ seed) * 0x9e3779b97f4a7c15) % 100
				if bucket >= uint64(rollout.Percent) {
					return false
				}
			}
		}
		return true
	}

	h := fnvOffset64
	var mask uint64
	var winAct, winRule, count, flagVar uint64
	var matched []string
	ruleIDByName := make(map[string]int, len(p.Rules))
	for i, r := range p.Rules {
		ruleIDByName[r.Name] = i + 1
	}

	for i, r := range p.Rules {
		if r.KillSwitch {
			continue
		}
		rid := uint64(i + 1)
		ok := true
		for _, req := range r.Requires {
			if reqID, found := ruleIDByName[req]; found && reqID <= 63 {
				if (mask & (1 << uint(reqID-1))) == 0 {
					ok = false
					break
				}
			}
		}
		if ok {
			for _, exc := range r.Excludes {
				if excID, found := ruleIDByName[exc]; found && excID <= 63 {
					if (mask & (1 << uint(excID-1))) != 0 {
						ok = false
						break
					}
				}
			}
		}
		if ok && evalBool(r.Segment, r.Cond, r.Rollout, rid*2654435761) {
			evCode := (rid << 8) | uint64(r.Then.Kind)
			h = (h ^ evCode) * fnvPrime64
			if rid <= 63 {
				mask |= 1 << uint(rid-1)
			}
			count++
			matched = append(matched, r.Name)
			if winRule == 0 {
				winRule = rid
				winAct = uint64(r.Then.Kind)
			}
		} else if r.Otherwise != nil {
			fbCode := (rid << 8) | uint64(r.Otherwise.Kind) | 0x80000000
			h = (h ^ fbCode) * fnvPrime64
			if winRule == 0 {
				winRule = rid
				winAct = uint64(r.Otherwise.Kind)
			}
		}
	}

	if len(p.Flags) > 0 && !p.Flags[0].KillSwitch {
		fl := p.Flags[0]
		for rIdx, fr := range fl.Rules {
			varId := uint64(rIdx + 1)
			if fr.IsElse {
				varId = uint64(len(fl.Variants) + 1)
			}
			if flagVar == 0 && (fr.IsElse || evalBool(fr.Segment, fr.Cond, fr.Rollout, 0xF1A90000+varId)) {
				flagVar = varId & 0xF
				h = (h ^ (0xFA000000 | (varId & 0xFF))) * fnvPrime64
			}
		}
	}

	folded := uint32(h ^ (h >> 32))
	word := (winAct & 0xF) |
		((winRule & 0xFFF) << 4) |
		((count & 0xFFF) << 16) |
		((flagVar & 0xF) << 28) |
		(uint64(folded) << 32)

	rep := EvalReport{
		PolicyName:    p.Name,
		Decision:      DecodeDecision(word),
		ArbitraceHash: h,
		MatchedRules:  matched,
	}

	if len(p.Experts) > 0 {
		decExp := refEvalExpert(p, spec, ctxVals, consts, segs)
		rep.Expert = &decExp
	}
	return rep
}

func refEvalExpert(p *Policy, spec *LoweredSpec, ctxVals []int64, consts, segs map[string]Expr) DecodedExpert {
	var facts, fired, round, count uint64
	h := fnvOffset64
	var quies uint64

	ruleID := make(map[string]int, len(p.Experts))
	groupID := make(map[string]int)
	for i, er := range p.Experts {
		ruleID[er.Name] = i + 1
		if er.ActivationGroup != "" {
			if _, ok := groupID[er.ActivationGroup]; !ok {
				groupID[er.ActivationGroup] = len(groupID)
			}
		}
	}

	for round < MaxExpertRounds {
		var changed, groups uint64
		for i, er := range p.Experts {
			if er.KillSwitch || i >= 63 {
				continue
			}
			bit := uint64(1) << uint(i)
			if (fired & bit) != 0 {
				continue
			}
			ok := true
			for _, req := range er.Requires {
				if rid, found := ruleID[req]; found && rid <= 63 {
					if (fired & (1 << uint(rid-1))) == 0 {
						ok = false
						break
					}
				}
			}
			if ok && er.AnyFactSchema != "" {
				if fb, found := spec.FactBitByName[er.AnyFactSchema]; found && fb < 63 {
					if (facts & (1 << uint(fb))) == 0 {
						ok = false
					}
				}
			}
			if ok && er.ActivationGroup != "" {
				gid := groupID[er.ActivationGroup]
				if gid < 63 && (groups&(1<<uint(gid))) != 0 {
					ok = false
				}
			}
			if ok && (er.Segment != "" || (er.Cond != nil && er.AnyFactSchema == "")) {
				if er.Segment != "" {
					if sc, found := segs[er.Segment]; found && !refEvalBool(sc, spec, ctxVals, consts) {
						ok = false
					}
				}
				if ok && er.Cond != nil && er.AnyFactSchema == "" && !refEvalBool(er.Cond, spec, ctxVals, consts) {
					ok = false
				}
			}
			if ok {
				fired |= bit
				changed = 1
				count++
				h = (h ^ ((uint64(i+1) << 16) | uint64(er.Then.Kind))) * fnvPrime64
				if er.ActivationGroup != "" {
					gid := groupID[er.ActivationGroup]
					if gid < 63 {
						groups |= 1 << uint(gid)
					}
				}
				if er.Then.Verb == "assert" {
					if fb, found := spec.FactBitByName[er.Then.Name]; found && fb < 63 {
						facts |= 1 << uint(fb)
					}
				} else if er.Then.Verb == "retract" {
					if fb, found := spec.FactBitByName[er.Then.Name]; found && fb < 63 {
						facts &^= 1 << uint(fb)
					}
				}
			}
		}
		round++
		if changed == 0 {
			quies = 1
			break
		}
	}
	folded := uint32(h ^ (h >> 32))
	word := (quies << 63) | ((round & 0x7FFF) << 48) | ((count & 0xFFFF) << 32) | uint64(folded)
	return DecodeExpert(word)
}

func refEvalBool(e Expr, spec *LoweredSpec, ctxVals []int64, consts map[string]Expr) bool {
	if e == nil {
		return true
	}
	switch ex := e.(type) {
	case *BoolLit:
		return ex.Val
	case *UnaryExpr:
		if ex.Op == "not" || ex.Op == "!" {
			return !refEvalBool(ex.Operand, spec, ctxVals, consts)
		}
	case *BinaryExpr:
		switch ex.Op {
		case "and":
			return refEvalBool(ex.Left, spec, ctxVals, consts) && refEvalBool(ex.Right, spec, ctxVals, consts)
		case "or":
			return refEvalBool(ex.Left, spec, ctxVals, consts) || refEvalBool(ex.Right, spec, ctxVals, consts)
		case "==", "!=", "<", "<=", ">", ">=":
			lVal := refEvalIntScaled(ex.Left, "", ex.Right, spec, ctxVals, consts)
			rVal := refEvalIntScaled(ex.Right, "", ex.Left, spec, ctxVals, consts)
			switch ex.Op {
			case "==":
				return lVal == rVal
			case "!=":
				return lVal != rVal
			case "<":
				return lVal < rVal
			case "<=":
				return lVal <= rVal
			case ">":
				return lVal > rVal
			case ">=":
				return lVal >= rVal
			}
		case "in", "not in":
			rhs := ex.Right
			if fr, ok := rhs.(*FieldRef); ok {
				if cv, isC := consts[fr.Path]; isC {
					rhs = cv
				}
			}
			ll, ok := rhs.(*ListLit)
			if !ok || len(ll.Elems) == 0 {
				return ex.Op == "not in"
			}
			lhs := refEvalInt(ex.Left, spec, ctxVals, consts)
			hit := false
			for _, el := range ll.Elems {
				if lhs == refEvalInt(el, spec, ctxVals, consts) {
					hit = true
					break
				}
			}
			if ex.Op == "not in" {
				return !hit
			}
			return hit
		case "starts_with", "ends_with":
			return refEvalInt(ex.Left, spec, ctxVals, consts) == refEvalInt(ex.Right, spec, ctxVals, consts)
		}
	case *AnyFactExpr:
		return true
	}
	return refEvalInt(e, spec, ctxVals, consts) != 0
}

func refEvalIntScaled(e Expr, _ string, peer Expr, spec *LoweredSpec, ctxVals []int64, consts map[string]Expr) int64 {
	v := refEvalInt(e, spec, ctxVals, consts)
	if il, isInt := e.(*IntLit); isInt {
		if fr, ok := peer.(*FieldRef); ok {
			if idx, found := spec.FieldByPath[fr.Path]; found {
				fm := spec.Fields[idx]
				if fm.IsMoney || fm.IsFloat {
					return il.Val * Dec128MicroScale
				}
			}
		}
	}
	return v
}

func refEvalInt(e Expr, spec *LoweredSpec, ctxVals []int64, consts map[string]Expr) int64 {
	if e == nil {
		return 0
	}
	switch ex := e.(type) {
	case *BoolLit:
		if ex.Val {
			return 1
		}
		return 0
	case *IntLit:
		return ex.Val
	case *MoneyLit:
		return ex.Micros
	case *BpsLit:
		return ex.Bps
	case *DurationLit:
		return ex.Nanos
	case *FloatLit:
		return ex.Micros
	case *StringLit:
		return HashString(ex.Val)
	case *FieldRef:
		if cv, isC := consts[ex.Path]; isC {
			return refEvalInt(cv, spec, ctxVals, consts)
		}
		if idx, ok := spec.FieldByPath[ex.Path]; ok {
			return ctxVals[idx]
		}
		return 0
	case *UnaryExpr:
		if ex.Op == "-" {
			return -refEvalInt(ex.Operand, spec, ctxVals, consts)
		}
		if ex.Op == "not" || ex.Op == "!" {
			if refEvalBool(ex.Operand, spec, ctxVals, consts) {
				return 0
			}
			return 1
		}
	case *BinaryExpr:
		l := refEvalInt(ex.Left, spec, ctxVals, consts)
		r := refEvalInt(ex.Right, spec, ctxVals, consts)
		switch ex.Op {
		case "+":
			return l + r
		case "-":
			return l - r
		case "*":
			return l * r
		case "/":
			if r == 0 {
				return 0
			}
			return l / r
		case "%":
			if r == 0 {
				return 0
			}
			return l % r
		}
	}
	return 0
}

// BatchVectorResult holds parallel outputs produced by one native or WASM32 batch run.
type BatchVectorResult struct {
	Decisions []uint64
	Hashes    []uint64
	Experts   []uint64
	ElapsedNs int64
}

// RunWasmBatch executes `wasmBytes` LIVE in Node.js across all `ctxVecs`, returning
// exact 64-bit `arb_eval_policy`, `arb_trace_hash`, and optional `arb_eval_expert` outputs.
func RunWasmBatch(ctx context.Context, nodeBin string, wasmBytes []byte, ctxVecs [][]byte, hasExpert bool) (*BatchVectorResult, error) {
	if nodeBin == "" {
		var err error
		nodeBin, err = FindNode("")
		if err != nil {
			return nil, err
		}
	}
	if len(ctxVecs) == 0 {
		return &BatchVectorResult{}, nil
	}
	ctxLen := len(ctxVecs[0])
	all := make([]byte, len(ctxVecs)*ctxLen)
	for i, v := range ctxVecs {
		copy(all[i*ctxLen:], v)
	}

	tmpDir, err := os.MkdirTemp("", "kuda-arb-node-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	wasmPath := filepath.Join(tmpDir, "policy.wasm")
	vecPath := filepath.Join(tmpDir, "vecs.bin")
	if err := os.WriteFile(wasmPath, wasmBytes, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(vecPath, all, 0o644); err != nil {
		return nil, err
	}

	jsScript := fmt.Sprintf(`
const fs = require("fs");
const wasmBytes = fs.readFileSync(%q);
const vecs = fs.readFileSync(%q);
const ctxLen = %d;
const count = %d;
const hasExpert = %t;
(async () => {
  const { instance } = await WebAssembly.instantiate(wasmBytes, {});
  const ex = instance.exports;
  const mem = new Uint8Array(ex.memory.buffer);
  const base = ex.__kd_arena_sp ? (ex.__kd_arena_sp.value >>> 0) : 65536;
  const dec = [];
  const hash = [];
  const exp = [];
  const t0 = process.hrtime.bigint();
  for (let i = 0; i < count; i++) {
    mem.set(vecs.subarray(i * ctxLen, (i + 1) * ctxLen), base);
    dec.push(BigInt.asUintN(64, ex.arb_eval_policy(base)).toString());
    hash.push(BigInt.asUintN(64, ex.arb_trace_hash(base)).toString());
    if (hasExpert && ex.arb_eval_expert) {
      exp.push(BigInt.asUintN(64, ex.arb_eval_expert(base)).toString());
    }
  }
  const dt = Number(process.hrtime.bigint() - t0);
  process.stdout.write(JSON.stringify({ decisions: dec, hashes: hash, experts: exp, elapsed_ns: dt }));
})();
`, wasmPath, vecPath, ctxLen, len(ctxVecs), hasExpert)

	cmd := exec.CommandContext(ctx, nodeBin, "-e", jsScript)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("arbiter: node wasm batch failed: %w\nstderr: %s", err, stderr.String())
	}
	var raw struct {
		Decisions []string `json:"decisions"`
		Hashes    []string `json:"hashes"`
		Experts   []string `json:"experts"`
		ElapsedNs int64    `json:"elapsed_ns"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return nil, fmt.Errorf("arbiter: decode node output: %w (%s)", err, stdout.String())
	}
	out := &BatchVectorResult{
		Decisions: make([]uint64, len(raw.Decisions)),
		Hashes:    make([]uint64, len(raw.Hashes)),
		Experts:   make([]uint64, len(raw.Experts)),
		ElapsedNs: raw.ElapsedNs,
	}
	for i, s := range raw.Decisions {
		out.Decisions[i], _ = strconv.ParseUint(s, 10, 64)
	}
	for i, s := range raw.Hashes {
		out.Hashes[i], _ = strconv.ParseUint(s, 10, 64)
	}
	for i, s := range raw.Experts {
		out.Experts[i], _ = strconv.ParseUint(s, 10, 64)
	}
	return out, nil
}

// RunNativeBatch compiles a tiny static C23 runner linking `bundle.C23Source` via
// `ftlc -std=gnu23 -O3` and executes all `ctxVecs` natively, reporting exact outputs
// and per-eval wall timing (`elapsed_ns`).
func RunNativeBatch(ctx context.Context, bundle *CompiledBundle, ctxVecs [][]byte, ftlcOverride string, loops int) (*BatchVectorResult, error) {
	if len(ctxVecs) == 0 {
		return &BatchVectorResult{}, nil
	}
	if loops <= 0 {
		loops = 1
	}
	ftlcBin := strings.TrimSpace(ftlcOverride)
	if ftlcBin == "" {
		var err error
		ftlcBin, err = c23.FindFTLC()
		if err != nil {
			return nil, err
		}
	}

	tmpDir, err := os.MkdirTemp("", "kuda-arb-nat-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	ctxLen := len(ctxVecs[0])
	all := make([]byte, len(ctxVecs)*ctxLen)
	for i, v := range ctxVecs {
		copy(all[i*ctxLen:], v)
	}

	cEvalSym := bundle.C23FuncNames["arb_eval_policy"]
	cHashSym := bundle.C23FuncNames["arb_trace_hash"]
	cExpSym := bundle.C23FuncNames["arb_eval_expert"]
	if cEvalSym == "" {
		cEvalSym = "arb_eval_policy"
	}
	if cHashSym == "" {
		cHashSym = "arb_trace_hash"
	}

	hasExp := bundle.Spec.HasExpertFunc && cExpSym != ""
	var callExp string
	if hasExp {
		callExp = fmt.Sprintf("out_e[i] = %s(&ctxs[i]);", cExpSym)
	}
	var printExp string
	if hasExp {
		printExp = `printf("%llu\n", (unsigned long long)out_e[i]);`
	} else {
		printExp = `puts("0");`
	}

	// Build harness C23 file appending `main()` directly onto `bundle.C23Source`.
	var harness strings.Builder
	harness.WriteString(bundle.C23Source)
	harness.WriteString("\n#include <stdio.h>\n#include <stdint.h>\n#include <time.h>\n")
	fmt.Fprintf(&harness, `
int main(int argc, char **argv) {
    (void)argc;
    FILE *fp = fopen(argv[1], "rb");
    if (!fp) return 2;
    enum { N = %d, LOOPS = %d };
    static struct kd_struct_ArbContext ctxs[N];
    static uint64_t out_d[N];
    static uint64_t out_h[N];
    static uint64_t out_e[N];
    size_t got = fread(ctxs, sizeof(ctxs[0]), N, fp);
    fclose(fp);
    if (got != N) return 3;
    struct timespec t0, t1;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    volatile uint64_t sink = 0;
    for (int r = 0; r < LOOPS; r++) {
        for (int i = 0; i < N; i++) {
            uint64_t d = %s(&ctxs[i]);
            uint64_t h = %s(&ctxs[i]);
            out_d[i] = d;
            out_h[i] = h;
            %s
            sink ^= d ^ h;
        }
    }
    clock_gettime(CLOCK_MONOTONIC, &t1);
    (void)sink;
    long long dt = (long long)(t1.tv_sec - t0.tv_sec) * 1000000000LL + (long long)(t1.tv_nsec - t0.tv_nsec);
    printf("TIME %%lld\n", dt);
    for (int i = 0; i < N; i++) {
        printf("%%llu %%llu ", (unsigned long long)out_d[i], (unsigned long long)out_h[i]);
        %s
    }
    return 0;
}
`, len(ctxVecs), loops, cEvalSym, cHashSym, callExp, printExp)

	// Fix struct name if `emit/c23` uses a different struct naming convention.
	if !strings.Contains(bundle.C23Source, "struct kd_struct_ArbContext") {
		src := harness.String()
		for _, cand := range []string{"kd_ArbContext", "ArbContext"} {
			if strings.Contains(bundle.C23Source, "typedef struct "+cand) || strings.Contains(bundle.C23Source, "} "+cand+";") {
				src = strings.ReplaceAll(src, "struct kd_struct_ArbContext", cand)
				harness.Reset()
				harness.WriteString(src)
				break
			}
		}
	}

	cPath := filepath.Join(tmpDir, "harness.c")
	binPath := filepath.Join(tmpDir, "harness")
	vecPath := filepath.Join(tmpDir, "vecs.bin")
	if err := os.WriteFile(cPath, []byte(harness.String()), 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(vecPath, all, 0o644); err != nil {
		return nil, err
	}
	wFlags := []string{"-std=gnu23", "-O3", cPath, "-o", binPath}
	if out, err := exec.CommandContext(ctx, ftlcBin, wFlags...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("arbiter: ftlc native harness compile failed: %w\n%s", err, string(out))
	}
	runOut, err := exec.CommandContext(ctx, binPath, vecPath).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("arbiter: native harness run failed: %w\n%s", err, string(runOut))
	}

	lines := strings.Split(strings.TrimSpace(string(runOut)), "\n")
	if len(lines) < 1+len(ctxVecs) {
		return nil, fmt.Errorf("arbiter: unexpected native harness output lines=%d", len(lines))
	}
	res := &BatchVectorResult{
		Decisions: make([]uint64, len(ctxVecs)),
		Hashes:    make([]uint64, len(ctxVecs)),
		Experts:   make([]uint64, len(ctxVecs)),
	}
	if strings.HasPrefix(lines[0], "TIME ") {
		res.ElapsedNs, _ = strconv.ParseInt(strings.TrimPrefix(lines[0], "TIME "), 10, 64)
	}
	for i := 0; i < len(ctxVecs); i++ {
		flds := strings.Fields(lines[i+1])
		if len(flds) >= 3 {
			res.Decisions[i], _ = strconv.ParseUint(flds[0], 10, 64)
			res.Hashes[i], _ = strconv.ParseUint(flds[1], 10, 64)
			res.Experts[i], _ = strconv.ParseUint(flds[2], 10, 64)
		}
	}
	return res, nil
}

func detectArbContextCType(cSrc string) string {
	if strings.Contains(cSrc, "struct kd_struct_ArbContext") {
		return "struct kd_struct_ArbContext"
	}
	for _, cand := range []string{"kd_ArbContext", "ArbContext"} {
		if strings.Contains(cSrc, "typedef struct "+cand) || strings.Contains(cSrc, "} "+cand+";") {
			return cand
		}
	}
	return "struct kd_struct_ArbContext"
}

func buildFactsProbeC(cSrc string, funcNames map[string]string, spec *LoweredSpec) string {
	ctxTy := detectArbContextCType(cSrc)
	var b strings.Builder
	b.WriteString(cSrc)
	b.WriteString("\nint main(void) {\n")
	fmt.Fprintf(&b, "    static %s ctx;\n    volatile uint64_t acc = 0;\n", ctxTy)
	for _, kudaFn := range []string{"arb_eval_policy", "arb_trace_hash", "arb_eval_strategy", "arb_eval_flag", "arb_eval_expert"} {
		if sym, ok := funcNames[kudaFn]; ok && sym != "" {
			fmt.Fprintf(&b, "    acc ^= %s(&ctx);\n", sym)
		}
	}
	_ = spec
	b.WriteString("    return (int)(acc & 0x0);\n}\n")
	return b.String()
}

// WriteVecsBinary writes aligned raw context bytes for standalone runners.
func WriteVecsBinary(buf [][]byte) []byte {
	if len(buf) == 0 {
		return nil
	}
	n := len(buf[0])
	out := make([]byte, len(buf)*n)
	for i, b := range buf {
		copy(out[i*n:], b)
	}
	_ = binary.LittleEndian
	return out
}
