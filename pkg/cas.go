package pkg

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/odvcencio/kuda/ir"
)

// CASStats summarizes the disk occupancy of a FuncCASStore.
type CASStats struct {
	Entries int
	Bytes   int64
}

// CASCompileStats reports per-function hit/miss counts and elapsed compile time.
type CASCompileStats struct {
	TotalFuncs  int
	CacheHits   int
	CacheMisses int
	Elapsed     time.Duration
}

// FuncCASStore implements a content-addressed, atomically updated disk cache
// keyed by per-function two-tier Merkle digests (signature + body + target + flags).
type FuncCASStore struct {
	RootDir string
	mu      sync.Mutex
}

// NewFuncCASStore creates (if needed) a FuncCASStore rooted at dir.
func NewFuncCASStore(dir string) (*FuncCASStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("cas: empty root directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("cas: create root dir %s: %w", dir, err)
	}
	return &FuncCASStore{RootDir: dir}, nil
}

func validateCASKey(key string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(key))
	k = strings.TrimPrefix(k, "sha256:")
	if len(k) != 64 {
		return "", fmt.Errorf("cas: invalid key %q (expected 64 hex chars)", key)
	}
	for i := 0; i < len(k); i++ {
		c := k[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return "", fmt.Errorf("cas: invalid hex character in key %q", key)
		}
	}
	return k, nil
}

func (s *FuncCASStore) entryPath(hexKey string) string {
	return filepath.Join(s.RootDir, hexKey[:2], hexKey+".cas")
}

// Get retrieves cached bytes for key, returning (nil, false) on miss or invalid key.
func (s *FuncCASStore) Get(key string) ([]byte, bool) {
	if s == nil || s.RootDir == "" {
		return nil, false
	}
	hexKey, err := validateCASKey(key)
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(s.entryPath(hexKey))
	if err != nil {
		return nil, false
	}
	return data, true
}

// Put atomically writes data under key via temp-file rename.
func (s *FuncCASStore) Put(key string, data []byte) error {
	if s == nil || s.RootDir == "" {
		return errors.New("cas: store not initialized")
	}
	hexKey, err := validateCASKey(key)
	if err != nil {
		return err
	}
	dst := s.entryPath(hexKey)
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("cas: mkdir shard %s: %w", dir, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tmp, err := os.CreateTemp(dir, hexKey+".tmp-*")
	if err != nil {
		return fmt.Errorf("cas: create temp entry: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("cas: write temp entry: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cas: close temp entry: %w", err)
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("cas: commit entry %s: %w", hexKey, err)
	}
	return nil
}

// Stats returns the number of cached function entries and total bytes on disk.
func (s *FuncCASStore) Stats() (CASStats, error) {
	if s == nil || s.RootDir == "" {
		return CASStats{}, nil
	}
	var st CASStats
	err := filepath.WalkDir(s.RootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".cas") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		st.Entries++
		st.Bytes += info.Size()
		return nil
	})
	return st, err
}

// Prune evicts the oldest entries until at most maxEntries remain on disk,
// returning the number of removed entries.
func (s *FuncCASStore) Prune(maxEntries int) (int, error) {
	if s == nil || s.RootDir == "" {
		return 0, nil
	}
	if maxEntries < 0 {
		maxEntries = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	type entryInfo struct {
		path    string
		modTime time.Time
	}
	var entries []entryInfo
	err := filepath.WalkDir(s.RootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".cas") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		entries = append(entries, entryInfo{path: path, modTime: info.ModTime()})
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(entries) <= maxEntries {
		return 0, nil
	}

	// Sort newest-first; tie-break deterministically by path.
	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].modTime.Equal(entries[j].modTime) {
			return entries[i].modTime.After(entries[j].modTime)
		}
		return entries[i].path < entries[j].path
	})

	removed := 0
	for _, e := range entries[maxEntries:] {
		if err := os.Remove(e.path); err == nil {
			removed++
		}
	}
	return removed, nil
}

// FuncCASKey computes the deterministic 64-character SHA-256 content-addressed
// cache key for fn, incorporating its signature, body MIR hash, target, and flags.
func FuncCASKey(fn *ir.Func, target, flags string) string {
	h := sha256.New()
	fmt.Fprintf(h, "kuda.funccas.v2|ver=%s|target=%s|flags=%s\n", CompilerVersion, target, flags)
	if fn == nil {
		h.Write([]byte("nil\n"))
		return hex.EncodeToString(h.Sum(nil))
	}
	sigHash := casFuncSigDigest(fn)
	bodyHash := casFuncBodyDigest(fn)
	fmt.Fprintf(h, "name=%s|sig=%s|body=%s|pre_sig=%s|pre_body=%s\n",
		fn.Name, sigHash, bodyHash, fn.SigDigest, fn.BodyDigest)
	return hex.EncodeToString(h.Sum(nil))
}

// CompileModuleWithFuncCAS compiles only functions whose content-addressed key
// (signature + body + referenced type layouts + direct callee signatures + target + flags)
// is absent from store. Editing a single private helper's body hits cache for every caller.
func CompileModuleWithFuncCAS(
	mod *ir.Module,
	store *FuncCASStore,
	target, flags string,
	compileFn func(*ir.Func) ([]byte, error),
) (map[string][]byte, CASCompileStats, error) {
	t0 := time.Now()
	if mod == nil {
		return nil, CASCompileStats{}, errors.New("cas: nil module")
	}
	if compileFn == nil {
		return nil, CASCompileStats{}, errors.New("cas: nil compileFn")
	}

	funcs := make([]*ir.Func, len(mod.Funcs))
	copy(funcs, mod.Funcs)
	sort.Slice(funcs, func(i, j int) bool {
		return funcs[i].Name < funcs[j].Name
	})

	// Precompute per-function signature digests and type layout digests.
	sigByName := make(map[string]string, len(funcs))
	for _, fn := range funcs {
		sigByName[fn.Name] = casFuncSigDigest(fn)
	}
	structDigest := make(map[string]string, len(mod.Structs))
	for _, sd := range mod.Structs {
		structDigest[sd.Name] = casStructDigest(sd)
	}
	enumDigest := make(map[string]string, len(mod.Enums))
	for _, ed := range mod.Enums {
		enumDigest[ed.Name] = casEnumDigest(ed)
	}
	errSetDigest := make(map[string]string, len(mod.ErrorSets))
	for _, es := range mod.ErrorSets {
		errSetDigest[es.Name] = casErrorSetDigest(es)
	}

	out := make(map[string][]byte, len(funcs))
	stats := CASCompileStats{TotalFuncs: len(funcs)}

	for _, fn := range funcs {
		key := moduleFuncCASKey(fn, target, flags, sigByName, structDigest, enumDigest, errSetDigest)
		if store != nil {
			if cached, ok := store.Get(key); ok {
				out[fn.Name] = cached
				stats.CacheHits++
				continue
			}
		}
		artifact, err := compileFn(fn)
		if err != nil {
			stats.Elapsed = time.Since(t0)
			return nil, stats, fmt.Errorf("cas: compile %s: %w", fn.Name, err)
		}
		if store != nil {
			if err := store.Put(key, artifact); err != nil {
				stats.Elapsed = time.Since(t0)
				return nil, stats, err
			}
		}
		out[fn.Name] = artifact
		stats.CacheMisses++
	}

	stats.Elapsed = time.Since(t0)
	return out, stats, nil
}

func moduleFuncCASKey(
	fn *ir.Func,
	target, flags string,
	sigByName, structDigest, enumDigest, errSetDigest map[string]string,
) string {
	base := FuncCASKey(fn, target, flags)
	callees, structs, enums := collectFuncDeps(fn)

	h := sha256.New()
	fmt.Fprintf(h, "kuda.funccas.mod.v1|base=%s\n", base)
	for _, c := range callees {
		if sig, ok := sigByName[c]; ok {
			fmt.Fprintf(h, "callee:%s=%s\n", c, sig)
		}
	}
	for _, s := range structs {
		if dg, ok := structDigest[s]; ok {
			fmt.Fprintf(h, "struct:%s=%s\n", s, dg)
		}
	}
	for _, e := range enums {
		if dg, ok := enumDigest[e]; ok {
			fmt.Fprintf(h, "enum:%s=%s\n", e, dg)
		}
	}
	if len(errSetDigest) > 0 {
		esKeys := make([]string, 0, len(errSetDigest))
		for k := range errSetDigest {
			esKeys = append(esKeys, k)
		}
		sort.Strings(esKeys)
		for _, k := range esKeys {
			fmt.Fprintf(h, "errset:%s=%s\n", k, errSetDigest[k])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func collectFuncDeps(fn *ir.Func) (callees, structs, enums []string) {
	calleeSet := make(map[string]bool)
	structSet := make(map[string]bool)
	enumSet := make(map[string]bool)

	var scanType func(t ir.Type)
	scanType = func(t ir.Type) {
		switch t.Kind {
		case ir.TypeStruct:
			if t.Name != "" {
				structSet[t.Name] = true
			}
		case ir.TypeEnum:
			if t.Name != "" {
				enumSet[t.Name] = true
			}
		}
		if t.Elem != nil {
			scanType(*t.Elem)
		}
		if t.ErrType != nil {
			scanType(*t.ErrType)
		}
		for _, f := range t.Fields {
			scanType(f)
		}
	}

	var scanExpr func(e ir.Expr)
	var scanStmts func(stmts []ir.Stmt)

	scanExpr = func(e ir.Expr) {
		if e == nil {
			return
		}
		scanType(e.Type())
		switch x := e.(type) {
		case *ir.Unary:
			scanExpr(x.Operand)
		case *ir.Binary:
			scanExpr(x.Left)
			scanExpr(x.Right)
		case *ir.Cast:
			scanType(x.DstTy)
			scanExpr(x.Src)
		case *ir.FieldGet:
			scanExpr(x.Base)
		case *ir.IndexGet:
			scanExpr(x.Base)
			scanExpr(x.Index)
		case *ir.StructLit:
			if x.StructName != "" {
				structSet[x.StructName] = true
			}
			for _, f := range x.Fields {
				scanExpr(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				scanExpr(el)
			}
		case *ir.TupleLit:
			for _, el := range x.Elems {
				scanExpr(el)
			}
		case *ir.TupleGet:
			scanExpr(x.Base)
		case *ir.MakeEnum:
			if x.EnumName != "" {
				enumSet[x.EnumName] = true
			}
			for _, p := range x.Payload {
				scanExpr(p)
			}
		case *ir.TagOf:
			scanExpr(x.Val)
		case *ir.MemLoad:
			scanExpr(x.Addr)
		case *ir.MemEq:
			scanExpr(x.A)
			scanExpr(x.B)
			scanExpr(x.Len)
		case *ir.SliceMake:
			scanExpr(x.Ptr)
			scanExpr(x.Len)
		case *ir.SlicePtr:
			scanExpr(x.Slice)
		case *ir.SliceLen:
			scanExpr(x.Slice)
		case *ir.SliceSub:
			scanExpr(x.Slice)
			scanExpr(x.Start)
			scanExpr(x.End)
		case *ir.SimdOp:
			for _, a := range x.Args {
				scanExpr(a)
			}
			scanExpr(x.Active)
		case *ir.MathUnary:
			scanExpr(x.Arg)
		case *ir.MathBinary:
			scanExpr(x.A)
			scanExpr(x.B)
		case *ir.MulHigh:
			scanExpr(x.Left)
			scanExpr(x.Right)
		case *ir.ChanMake:
			scanExpr(x.Cap)
		case *ir.RecvExpr:
			scanExpr(x.Channel)
		case *ir.TryExpr:
			scanExpr(x.Operand)
			scanExpr(x.TraceBuf)
		case *ir.ResultMake:
			scanExpr(x.Value)
		case *ir.ResultTag:
			scanExpr(x.Base)
		case *ir.ResultPayload:
			scanExpr(x.Base)
		case *ir.CapAcquire:
		case *ir.CapInvoke:
			scanExpr(x.Grant)
			for _, a := range x.Args {
				scanExpr(a)
			}
		case *ir.CapDelegate:
			scanExpr(x.Grant)
		case *ir.Call:
			if !x.IsExtern && x.FuncName != "" && x.FuncName != fn.Name {
				calleeSet[x.FuncName] = true
			}
			for _, a := range x.Args {
				scanExpr(a)
			}
		}
	}

	scanStmts = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				scanExpr(s.Val)
			case *ir.GlobalSet:
				scanExpr(s.Val)
			case *ir.FieldSet:
				scanExpr(s.Base)
				scanExpr(s.Val)
			case *ir.IndexSet:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Val)
			case *ir.MemStore:
				scanExpr(s.Addr)
				scanExpr(s.Val)
			case *ir.SimdStore:
				scanExpr(s.Base)
				scanExpr(s.Index)
				scanExpr(s.Value)
				scanExpr(s.Mask)
			case *ir.MemCopy:
				scanExpr(s.Dst)
				scanExpr(s.Src)
				scanExpr(s.Len)
			case *ir.MemZero:
				scanExpr(s.Dst)
				scanExpr(s.Len)
			case *ir.If:
				scanExpr(s.Cond)
				scanStmts(s.Then)
				scanStmts(s.Else)
			case *ir.While:
				scanExpr(s.Cond)
				scanStmts(s.Body)
			case *ir.ForRange:
				scanExpr(s.Start)
				scanExpr(s.End)
				scanStmts(s.Body)
			case *ir.Switch:
				scanExpr(s.Scrutinee)
				for _, c := range s.Cases {
					scanStmts(c.Body)
				}
				scanStmts(s.Default)
			case *ir.Return:
				scanExpr(s.Val)
			case *ir.Fail:
				scanExpr(s.Val)
			case *ir.TraceAppend:
				scanExpr(s.Buffer)
			case *ir.Defer:
				scanStmts(s.Body)
			case *ir.ArenaBlock:
				scanExpr(s.Capacity)
				scanStmts(s.Body)
			case *ir.RforkBlock:
				scanExpr(s.Flags)
				scanStmts(s.Body)
			case *ir.MountStmt:
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ir.BindStmt:
				scanExpr(s.Source)
				scanExpr(s.Target)
				scanExpr(s.Flags)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					scanStmts(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					scanExpr(arm.Channel)
					scanExpr(arm.SendVal)
					scanStmts(arm.Body)
				}
			case *ir.SendStmt:
				scanExpr(s.Channel)
				scanExpr(s.Val)
			case *ir.CapRevoke:
				scanExpr(s.Grant)
			case *ir.CapClunk:
				scanExpr(s.Grant)
			case *ir.Eval:
				scanExpr(s.Expr)
			}
		}
	}

	scanType(fn.Ret)
	for _, p := range fn.Params {
		scanType(p.Type)
	}
	for _, l := range fn.Locals {
		scanType(l.Type)
	}
	scanStmts(fn.Body)
	return sortedKeys(calleeSet), sortedKeys(structSet), sortedKeys(enumSet)
}

func casFuncSigDigest(fn *ir.Func) string {
	var b strings.Builder
	fmt.Fprintf(&b, "kuda.sig.v1|%s|pub=%t|exp=%s|targets=%s|ret=%s|test=%t|verify=%t|",
		fn.Name, fn.Pub, fn.ExportName, fn.Targets, fn.Ret, fn.IsTest, fn.IsVerify)
	for _, p := range fn.Params {
		fmt.Fprintf(&b, "p:%d:%s:%s:%t,", p.ID, p.RawName, p.Type, p.Mutable)
	}
	uses := make([]string, len(fn.Uses))
	for i, u := range fn.Uses {
		uses[i] = u.String()
	}
	sort.Strings(uses)
	fmt.Fprintf(&b, "|uses=%s|", strings.Join(uses, ","))
	for _, af := range fn.AssertFacts {
		fmt.Fprintf(&b, "af:%s%s%s,", af.Field, af.Op, af.Value)
	}
	attrs := sortedCopy(fn.Attrs)
	fmt.Fprintf(&b, "|attrs=%s|spec=%s|", strings.Join(attrs, ","), fn.Spec.DigestKey())
	return HashBytes([]byte(b.String()))
}

func casFuncBodyDigest(fn *ir.Func) string {
	var b strings.Builder
	b.WriteString("kuda.body.v1|locals=")
	for _, l := range fn.Locals {
		fmt.Fprintf(&b, "%d:%s:%s:%t:%d,", l.ID, l.Name, l.Type, l.Mutable, l.ArenaDepth)
	}
	b.WriteByte('|')
	casHashStmts(&b, fn.Body)
	return HashBytes([]byte(b.String()))
}

func casStructDigest(sd *ir.StructDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "struct:%s|repr=%s|size=%d|align=%d|spec=%s|", sd.Name, sd.Repr, sd.Size, sd.Align, sd.Spec.DigestKey())
	for _, f := range sd.Fields {
		fmt.Fprintf(&b, "%s:%s@%d(%d)bits(%d:%d:%s),", f.Name, f.Type, f.Offset, f.Size, f.BitOffset, f.BitWidth, f.BitOrder)
	}
	return HashBytes([]byte(b.String()))
}

func casEnumDigest(ed *ir.EnumDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "enum:%s|repr=%s|size=%d|align=%d|payload=%t|spec=%s|", ed.Name, ed.Repr, ed.Size, ed.Align, ed.HasPayload, ed.Spec.DigestKey())
	for _, v := range ed.Variants {
		fmt.Fprintf(&b, "%s=%d(", v.Name, v.Discriminant)
		for _, pt := range v.PayloadTypes {
			fmt.Fprintf(&b, "%s,", pt)
		}
		for _, pf := range v.PayloadFields {
			fmt.Fprintf(&b, "%s:%s,", pf.Name, pf.Type)
		}
		b.WriteString(");")
	}
	return HashBytes([]byte(b.String()))
}

func casErrorSetDigest(es *ir.ErrorSetDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "errset:%s|", es.Name)
	for i, m := range es.Members {
		var tag uint32 = uint32(i + 1)
		if i < len(es.Tags) {
			tag = es.Tags[i]
		}
		fmt.Fprintf(&b, "%d:%s,", tag, m)
	}
	return HashBytes([]byte(b.String()))
}

func casHashStmts(b *strings.Builder, stmts []ir.Stmt) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.LocalSet:
			fmt.Fprintf(b, "LS(%d=", s.LocalID)
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.GlobalSet:
			fmt.Fprintf(b, "GS(%d=", s.GlobalID)
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.FieldSet:
			b.WriteString("FS(")
			casHashExpr(b, s.Base)
			fmt.Fprintf(b, ".%s=", s.Field)
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.IndexSet:
			fmt.Fprintf(b, "IS(el=%t,pm=%q,lh=%q,", s.CheckElided, s.ProofMethod, s.LeanTheoremHash)
			casHashExpr(b, s.Base)
			b.WriteByte('[')
			casHashExpr(b, s.Index)
			b.WriteString("]=")
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.HostSetProp:
			fmt.Fprintf(b, "HSP(%d.%s=", s.ObjLocalID, s.Prop)
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.HostSetIndex:
			fmt.Fprintf(b, "HSI(%d[", s.ObjLocalID)
			casHashExpr(b, s.Index)
			b.WriteString("]=")
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.MemStore:
			fmt.Fprintf(b, "MST(%s,%d,", s.Kind, s.Offset)
			casHashExpr(b, s.Addr)
			b.WriteByte(',')
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.SimdStore:
			fmt.Fprintf(b, "SST(")
			casHashExpr(b, s.Base)
			b.WriteByte(',')
			casHashExpr(b, s.Index)
			b.WriteByte(',')
			casHashExpr(b, s.Value)
			b.WriteByte(',')
			casHashExpr(b, s.Mask)
			fmt.Fprintf(b, ",%v);", s.Indices)
		case *ir.MemCopy:
			b.WriteString("MCP(")
			casHashExpr(b, s.Dst)
			b.WriteByte(',')
			casHashExpr(b, s.Src)
			b.WriteByte(',')
			casHashExpr(b, s.Len)
			b.WriteString(");")
		case *ir.MemZero:
			b.WriteString("MZ(")
			casHashExpr(b, s.Dst)
			b.WriteByte(',')
			casHashExpr(b, s.Len)
			b.WriteString(");")
		case *ir.If:
			b.WriteString("IF(")
			casHashExpr(b, s.Cond)
			b.WriteString("){")
			casHashStmts(b, s.Then)
			b.WriteString("}EL{")
			casHashStmts(b, s.Else)
			b.WriteString("};")
		case *ir.While:
			fmt.Fprintf(b, "WH(%s,", s.LoopID)
			if s.VecPlan != nil {
				fmt.Fprintf(b, "VP(%d,%d,%t,%s,%t),", s.VecPlan.Width, s.VecPlan.Lanes, s.VecPlan.Tail, s.VecPlan.RequiredFeatures, s.VecPlan.ScalarFallback)
			}
			casHashExpr(b, s.Cond)
			b.WriteString("){")
			casHashStmts(b, s.Body)
			b.WriteString("};")
		case *ir.ForRange:
			fmt.Fprintf(b, "FR(%s,%d,%t,", s.LoopID, s.ItemID, s.Inclusive)
			if s.VecPlan != nil {
				fmt.Fprintf(b, "VP(%d,%d,%t,%s,%t),", s.VecPlan.Width, s.VecPlan.Lanes, s.VecPlan.Tail, s.VecPlan.RequiredFeatures, s.VecPlan.ScalarFallback)
			}
			casHashExpr(b, s.Start)
			b.WriteByte(',')
			casHashExpr(b, s.End)
			b.WriteString("){")
			casHashStmts(b, s.Body)
			b.WriteString("};")
		case *ir.CounterAdd:
			fmt.Fprintf(b, "CNT(%d,%d);", s.CounterID, s.Delta)
		case *ir.Switch:
			b.WriteString("SW(")
			casHashExpr(b, s.Scrutinee)
			b.WriteString("){")
			for _, c := range s.Cases {
				fmt.Fprintf(b, "C%v:", c.TagValues)
				casHashStmts(b, c.Body)
			}
			b.WriteString("D:")
			casHashStmts(b, s.Default)
			b.WriteString("};")
		case *ir.Break:
			b.WriteString("BRK;")
		case *ir.Continue:
			b.WriteString("CNT;")
		case *ir.Return:
			b.WriteString("RET(")
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.Fail:
			b.WriteString("FAIL(")
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.TraceAppend:
			fmt.Fprintf(b, "TRACE(%d,%d,", s.TextOffset, s.TextLen)
			casHashExpr(b, s.Buffer)
			b.WriteString(");")
		case *ir.Defer:
			b.WriteString("DEF{")
			casHashStmts(b, s.Body)
			b.WriteString("};")
		case *ir.ArenaBlock:
			fmt.Fprintf(b, "AR(%d,%d,", s.LocalID, s.Depth)
			casHashExpr(b, s.Capacity)
			b.WriteString("){")
			casHashStmts(b, s.Body)
			b.WriteString("};")
		case *ir.RforkBlock:
			b.WriteString("RF(")
			casHashExpr(b, s.Flags)
			b.WriteString("){")
			casHashStmts(b, s.Body)
			b.WriteString("};")
		case *ir.MountStmt:
			b.WriteString("MT(")
			casHashExpr(b, s.Source)
			b.WriteByte(',')
			casHashExpr(b, s.Target)
			b.WriteByte(',')
			casHashExpr(b, s.Flags)
			b.WriteString(");")
		case *ir.BindStmt:
			b.WriteString("BD(")
			casHashExpr(b, s.Source)
			b.WriteByte(',')
			casHashExpr(b, s.Target)
			b.WriteByte(',')
			casHashExpr(b, s.Flags)
			b.WriteString(");")
		case *ir.ParBlock:
			b.WriteString("PAR{")
			for _, br := range s.Branches {
				b.WriteByte('{')
				casHashStmts(b, br)
				b.WriteByte('}')
			}
			b.WriteString("};")
		case *ir.AltBlock:
			b.WriteString("ALT{")
			for _, arm := range s.Arms {
				fmt.Fprintf(b, "(%t,%t,%t,%d,", arm.IsRecv, arm.IsSend, arm.IsDefault, arm.BindID)
				casHashExpr(b, arm.Channel)
				b.WriteByte(',')
				casHashExpr(b, arm.SendVal)
				b.WriteString("){")
				casHashStmts(b, arm.Body)
				b.WriteByte('}')
			}
			b.WriteString("};")
		case *ir.SendStmt:
			b.WriteString("SND(")
			casHashExpr(b, s.Channel)
			b.WriteByte(',')
			casHashExpr(b, s.Val)
			b.WriteString(");")
		case *ir.CapRevoke:
			b.WriteString("CREV(")
			casHashExpr(b, s.Grant)
			b.WriteString(");")
		case *ir.CapClunk:
			b.WriteString("CCLK(")
			casHashExpr(b, s.Grant)
			b.WriteString(");")
		case *ir.Eval:
			b.WriteString("EV(")
			casHashExpr(b, s.Expr)
			b.WriteString(");")
		}
	}
}

func casHashExpr(b *strings.Builder, e ir.Expr) {
	if e == nil {
		b.WriteString("nil")
		return
	}
	switch x := e.(type) {
	case *ir.ConstInt:
		fmt.Fprintf(b, "I(%s:%d)", x.Ty, x.Val)
	case *ir.ConstInt128:
		fmt.Fprintf(b, "I128(%s:%d:%d)", x.Ty, x.Bits.Lo, x.Bits.Hi)
	case *ir.MulHigh:
		b.WriteString("MH(")
		casHashExpr(b, x.Left)
		b.WriteByte(',')
		casHashExpr(b, x.Right)
		fmt.Fprintf(b, ":%s)", x.Ty)
	case *ir.ConstFloat:
		fmt.Fprintf(b, "F(%s:%x)", x.Ty, math.Float64bits(x.Val))
	case *ir.ConstBool:
		fmt.Fprintf(b, "B(%t)", x.Val)
	case *ir.ConstStr:
		fmt.Fprintf(b, "S(%q)", x.Val)
	case *ir.ConstBytes:
		fmt.Fprintf(b, "BY(%x)", x.Val)
	case *ir.ConstNull:
		fmt.Fprintf(b, "N(%s)", x.Ty)
	case *ir.LocalGet:
		fmt.Fprintf(b, "LG(%d:%s)", x.LocalID, x.Ty)
	case *ir.GlobalGet:
		fmt.Fprintf(b, "GG(%d:%s)", x.GlobalID, x.Ty)
	case *ir.Unary:
		fmt.Fprintf(b, "U(%s,", x.Op)
		casHashExpr(b, x.Operand)
		b.WriteByte(')')
	case *ir.Binary:
		fmt.Fprintf(b, "BIN(%s,el=%t,pm=%q,lh=%q,", x.Op, x.CheckElided, x.ProofMethod, x.LeanTheoremHash)
		casHashExpr(b, x.Left)
		b.WriteByte(',')
		casHashExpr(b, x.Right)
		b.WriteByte(')')
	case *ir.Cast:
		fmt.Fprintf(b, "CST(%s,", x.DstTy)
		casHashExpr(b, x.Src)
		b.WriteByte(')')
	case *ir.FieldGet:
		b.WriteString("FG(")
		casHashExpr(b, x.Base)
		fmt.Fprintf(b, ".%s@%d)", x.Field, x.Offset)
	case *ir.IndexGet:
		fmt.Fprintf(b, "IG(el=%t,pm=%q,lh=%q,", x.CheckElided, x.ProofMethod, x.LeanTheoremHash)
		casHashExpr(b, x.Base)
		b.WriteByte('[')
		casHashExpr(b, x.Index)
		b.WriteString("])")
	case *ir.StructLit:
		fmt.Fprintf(b, "SL(%s{", x.StructName)
		for _, f := range x.Fields {
			fmt.Fprintf(b, "%s:", f.Name)
			casHashExpr(b, f.Val)
			b.WriteByte(',')
		}
		b.WriteString("})")
	case *ir.ArrayLit:
		fmt.Fprintf(b, "AL(%s[", x.Ty)
		for _, el := range x.Elems {
			casHashExpr(b, el)
			b.WriteByte(',')
		}
		b.WriteString("])")
	case *ir.TupleLit:
		fmt.Fprintf(b, "TL(%s(", x.Ty)
		for _, el := range x.Elems {
			casHashExpr(b, el)
			b.WriteByte(',')
		}
		b.WriteString("))")
	case *ir.TupleGet:
		b.WriteString("TG(")
		casHashExpr(b, x.Base)
		fmt.Fprintf(b, ".%d@%d)", x.Index, x.Offset)
	case *ir.CapAcquire:
		fmt.Fprintf(b, "CACQ(%d,%s)", x.BindingID, x.Ty)
	case *ir.CapInvoke:
		fmt.Fprintf(b, "CINV(%s,%d,", x.Verb, x.VerbMask)
		casHashExpr(b, x.Grant)
		for _, a := range x.Args {
			b.WriteByte(',')
			casHashExpr(b, a)
		}
		b.WriteByte(')')
	case *ir.CapDelegate:
		fmt.Fprintf(b, "CDEL(%d,", x.BindingID)
		casHashExpr(b, x.Grant)
		b.WriteByte(')')
	case *ir.MakeEnum:
		fmt.Fprintf(b, "ME(%s::%s=%d(", x.EnumName, x.Variant, x.Tag)
		for _, p := range x.Payload {
			casHashExpr(b, p)
			b.WriteByte(',')
		}
		b.WriteString("))")
	case *ir.TagOf:
		b.WriteString("TAG(")
		casHashExpr(b, x.Val)
		b.WriteByte(')')
	case *ir.MemLoad:
		fmt.Fprintf(b, "ML(%s,%d,", x.Kind, x.Offset)
		casHashExpr(b, x.Addr)
		b.WriteByte(')')
	case *ir.MemEq:
		b.WriteString("MEQ(")
		casHashExpr(b, x.A)
		b.WriteByte(',')
		casHashExpr(b, x.B)
		b.WriteByte(',')
		casHashExpr(b, x.Len)
		b.WriteByte(')')
	case *ir.SliceMake:
		b.WriteString("SM(")
		casHashExpr(b, x.Ptr)
		b.WriteByte(',')
		casHashExpr(b, x.Len)
		b.WriteByte(')')
	case *ir.SlicePtr:
		b.WriteString("SP(")
		casHashExpr(b, x.Slice)
		b.WriteByte(')')
	case *ir.SliceLen:
		b.WriteString("SLN(")
		casHashExpr(b, x.Slice)
		b.WriteByte(')')
	case *ir.SliceSub:
		b.WriteString("SS(")
		casHashExpr(b, x.Slice)
		b.WriteByte('[')
		casHashExpr(b, x.Start)
		b.WriteString("..")
		casHashExpr(b, x.End)
		b.WriteString("])")
	case *ir.SimdOp:
		fmt.Fprintf(b, "SIMD(%s,%v,%v,", x.Op, x.Ordered, x.Indices)
		for _, a := range x.Args {
			casHashExpr(b, a)
			b.WriteByte(',')
		}
		if x.Active != nil {
			casHashExpr(b, x.Active)
		}
		b.WriteByte(')')
	case *ir.MathUnary:
		fmt.Fprintf(b, "MU(%s,", x.Op)
		casHashExpr(b, x.Arg)
		b.WriteByte(')')
	case *ir.MathBinary:
		fmt.Fprintf(b, "MB(%s,", x.Op)
		casHashExpr(b, x.A)
		b.WriteByte(',')
		casHashExpr(b, x.B)
		b.WriteByte(')')
	case *ir.Call:
		fmt.Fprintf(b, "CALL(%s,%t,", x.FuncName, x.IsExtern)
		for _, a := range x.Args {
			casHashExpr(b, a)
			b.WriteByte(',')
		}
		b.WriteByte(')')
	case *ir.ChanMake:
		fmt.Fprintf(b, "CH(%s,", x.Ty)
		casHashExpr(b, x.Cap)
		b.WriteByte(')')
	case *ir.RecvExpr:
		b.WriteString("RCV(")
		casHashExpr(b, x.Channel)
		b.WriteByte(')')
	case *ir.TryExpr:
		b.WriteString("TRY(")
		casHashExpr(b, x.Operand)
		if len(x.TagMap) > 0 {
			fmt.Fprintf(b, ",tm=%v", x.TagMap)
		}
		if x.TraceBuf != nil {
			fmt.Fprintf(b, ",tb=%d:%d:", x.TraceTextOff, x.TraceTextLen)
			casHashExpr(b, x.TraceBuf)
		}
		b.WriteByte(')')
	case *ir.ResultMake:
		fmt.Fprintf(b, "RM(%v,%d,%s,", x.Ok, x.Member, x.Ty)
		casHashExpr(b, x.Value)
		b.WriteByte(')')
	case *ir.ResultTag:
		fmt.Fprintf(b, "RT(%s,", x.Ty)
		casHashExpr(b, x.Base)
		b.WriteByte(')')
	case *ir.ResultPayload:
		fmt.Fprintf(b, "RP(%d,%s,", x.Member, x.Ty)
		casHashExpr(b, x.Base)
		b.WriteByte(')')
	case *ir.HostGetProp:
		fmt.Fprintf(b, "HGP(%s,", x.Prop)
		casHashExpr(b, x.Obj)
		b.WriteByte(')')
	case *ir.HostGetIndex:
		b.WriteString("HGI(")
		casHashExpr(b, x.Obj)
		b.WriteByte('[')
		casHashExpr(b, x.Index)
		b.WriteString("])")
	case *ir.HostCallMethod:
		fmt.Fprintf(b, "HCM(%s,", x.Method)
		casHashExpr(b, x.Obj)
		for _, a := range x.Args {
			b.WriteByte(',')
			casHashExpr(b, a)
		}
		b.WriteByte(')')
	case *ir.HostCallValue:
		b.WriteString("HCV(")
		casHashExpr(b, x.Callee)
		for _, a := range x.Args {
			b.WriteByte(',')
			casHashExpr(b, a)
		}
		b.WriteByte(')')
	case *ir.JSIntrinsic:
		fmt.Fprintf(b, "JSI(%s", x.Name)
		for _, a := range x.Args {
			b.WriteByte(',')
			casHashExpr(b, a)
		}
		b.WriteByte(')')
	default:
		fmt.Fprintf(b, "OT(%T:%s)", e, e.Type())
	}
}
