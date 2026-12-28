package pkg

import (
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// CompilerVersion is folded into every build cache key so upgrades invalidate stale entries.
const CompilerVersion = "kuda-0.14.0"

func init() {
	// Register all concrete ir.Stmt implementations for lossless gob round-tripping.
	gob.Register(&ir.LocalSet{})
	gob.Register(&ir.GlobalSet{})
	gob.Register(&ir.FieldSet{})
	gob.Register(&ir.IndexSet{})
	gob.Register(&ir.MemStore{})
	gob.Register(&ir.SimdStore{})
	gob.Register(&ir.MemCopy{})
	gob.Register(&ir.MemZero{})
	gob.Register(&ir.HostSetProp{})
	gob.Register(&ir.HostSetIndex{})
	gob.Register(&ir.If{})
	gob.Register(&ir.While{})
	gob.Register(&ir.ForRange{})
	gob.Register(&ir.Switch{})
	gob.Register(&ir.Break{})
	gob.Register(&ir.Continue{})
	gob.Register(&ir.Return{})
	gob.Register(&ir.Fail{})
	gob.Register(&ir.TraceAppend{})
	gob.Register(&ir.Defer{})
	gob.Register(&ir.ArenaBlock{})
	gob.Register(&ir.RforkBlock{})
	gob.Register(&ir.MountStmt{})
	gob.Register(&ir.BindStmt{})
	gob.Register(&ir.ParBlock{})
	gob.Register(&ir.AltBlock{})
	gob.Register(&ir.SendStmt{})
	gob.Register(&ir.CapRevoke{})
	gob.Register(&ir.CapClunk{})
	gob.Register(&ir.Eval{})
	gob.Register(&ir.CounterAdd{})

	// Register all concrete ir.Expr implementations.
	gob.Register(&ir.ConstInt{})
	gob.Register(&ir.ConstInt128{})
	gob.Register(&ir.MulHigh{})
	gob.Register(&ir.ConstFloat{})
	gob.Register(&ir.ConstBool{})
	gob.Register(&ir.ConstStr{})
	gob.Register(&ir.ConstBytes{})
	gob.Register(&ir.ConstNull{})
	gob.Register(&ir.LocalGet{})
	gob.Register(&ir.GlobalGet{})
	gob.Register(&ir.Unary{})
	gob.Register(&ir.Binary{})
	gob.Register(&ir.Cast{})
	gob.Register(&ir.FieldGet{})
	gob.Register(&ir.IndexGet{})
	gob.Register(&ir.StructLit{})
	gob.Register(&ir.ArrayLit{})
	gob.Register(&ir.TupleLit{})
	gob.Register(&ir.TupleGet{})
	gob.Register(&ir.CapAcquire{})
	gob.Register(&ir.CapInvoke{})
	gob.Register(&ir.CapDelegate{})
	gob.Register(&ir.MakeEnum{})
	gob.Register(&ir.TagOf{})
	gob.Register(&ir.MemLoad{})
	gob.Register(&ir.MemEq{})
	gob.Register(&ir.SliceMake{})
	gob.Register(&ir.SlicePtr{})
	gob.Register(&ir.SliceLen{})
	gob.Register(&ir.SliceSub{})
	gob.Register(&ir.SimdOp{})
	gob.Register(&ir.MathUnary{})
	gob.Register(&ir.MathBinary{})
	gob.Register(&ir.Call{})
	gob.Register(&ir.ChanMake{})
	gob.Register(&ir.RecvExpr{})
	gob.Register(&ir.TryExpr{})
	gob.Register(&ir.ResultMake{})
	gob.Register(&ir.ResultTag{})
	gob.Register(&ir.ResultPayload{})
	gob.Register(&ir.HostGetProp{})
	gob.Register(&ir.HostGetIndex{})
	gob.Register(&ir.HostCallMethod{})
	gob.Register(&ir.HostCallValue{})
	gob.Register(&ir.JSIntrinsic{})
	gob.Register(&ir.Specialization{})
	gob.Register(ir.ConstArg{})
	gob.Register(ir.Uint128{})
}

// BuildCache implements content-addressed `.kuda/cache/` storage for compiled ir.Modules.
type BuildCache struct {
	Dir string
}

// OpenCache creates (if needed) a BuildCache rooted at dir.
func OpenCache(dir string) (*BuildCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache dir %s: %w", dir, err)
	}
	return &BuildCache{Dir: dir}, nil
}

// CacheKey computes the deterministic SHA-256 key over sorted source hashes,
// manifest hash, target mask, pointer width, and compiler version.
func CacheKey(sourceHashes map[string]string, manifestHash string, target ir.Target, ptrSize uint32, compilerVersion string) string {
	if compilerVersion == "" {
		compilerVersion = CompilerVersion
	}
	h := sha256.New()
	// v4 adds TypeTuple; v5 adds 128-bit & error-set MIR; v6 adds Specialization metadata; v7 adds TypeGrant/Cap*, CounterAdd/FusionProof.
	fmt.Fprintf(h, "kuda.buildcache.v7|ver=%s|target=%s|ptr=%d|manifest=%s\n",
		compilerVersion, target.String(), ptrSize, manifestHash)
	keys := make([]string, 0, len(sourceHashes))
	for k := range sourceHashes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "%s:%s\n", k, sourceHashes[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (c *BuildCache) entryPath(key string) string {
	return filepath.Join(c.Dir, key+".modcache")
}

// Gob skips zero-valued struct members, including negative zero. Carry
// the exact bits of declaration values separately. Embedded expression
// constants use ir.ConstFloat's own encoding.
type cachedModule struct {
	Module     *ir.Module
	ConstBits  []uint64
	GlobalBits []uint64
}

func cacheImage(m *ir.Module) cachedModule {
	v := cachedModule{Module: m, ConstBits: make([]uint64, len(m.Consts)), GlobalBits: make([]uint64, len(m.Globals))}
	for i, c := range m.Consts {
		v.ConstBits[i] = math.Float64bits(c.ValF64)
	}
	for i, g := range m.Globals {
		v.GlobalBits[i] = math.Float64bits(g.InitF64)
	}
	return v
}

func (v cachedModule) restore() (*ir.Module, bool) {
	m := v.Module
	if m == nil || len(v.ConstBits) != len(m.Consts) || len(v.GlobalBits) != len(m.Globals) {
		return nil, false
	}
	for i, c := range m.Consts {
		c.ValF64 = math.Float64frombits(v.ConstBits[i])
	}
	for i, g := range m.Globals {
		g.InitF64 = math.Float64frombits(v.GlobalBits[i])
	}
	return m, true
}

// Get loads a cached *ir.Module by key. Returns (nil, false) on miss or corrupt entry.
func (c *BuildCache) Get(key string) (*ir.Module, bool) {
	if c == nil || c.Dir == "" {
		return nil, false
	}
	f, err := os.Open(c.entryPath(key))
	if err != nil {
		return nil, false
	}
	defer f.Close()

	var mod cachedModule
	if err := gob.NewDecoder(f).Decode(&mod); err != nil {
		return nil, false
	}
	return mod.restore()
}

// Put atomically stores mod under key in the cache directory.
func (c *BuildCache) Put(key string, mod *ir.Module) error {
	if c == nil || c.Dir == "" || mod == nil {
		return nil
	}
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		return err
	}
	dst := c.entryPath(key)
	tmp := dst + fmt.Sprintf(".tmp.%d", os.Getpid())
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	encErr := gob.NewEncoder(f).Encode(cacheImage(mod))
	closeErr := f.Close()
	if encErr != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("encode cache entry: %w", encErr)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, dst)
}

// HashBytes returns the hex SHA-256 digest of b.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func projectSourceHashes(p *Project) map[string]string {
	out := make(map[string]string)
	for _, lp := range p.Packages {
		for fname, src := range lp.Sources {
			key := lp.Name + "/" + fname
			out[key] = HashBytes(src)
		}
	}
	return out
}

// Stats returns the number of cached entries and total bytes on disk.
func (c *BuildCache) Stats() (entries int, bytes int64, err error) {
	if c == nil || c.Dir == "" {
		return 0, 0, nil
	}
	des, err := os.ReadDir(c.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0, nil
		}
		return 0, 0, err
	}
	for _, de := range des {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".modcache") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		entries++
		bytes += info.Size()
	}
	return entries, bytes, nil
}
