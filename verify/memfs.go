package verify

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Errno models POSIX / Plan 9 Rlerror codes returned by synthetic capability servers.
type Errno int32

const (
	ErrnoOK       Errno = 0
	ErrnoPerm     Errno = 1  // EPERM
	ErrnoNotFound Errno = 2  // ENOENT
	ErrnoEIO      Errno = 5  // EIO (injected disk read/write fault)
	ErrnoBadFid   Errno = 9  // EBADF
	ErrnoAccess   Errno = 13 // EACCES
	ErrnoExists   Errno = 17 // EEXIST
	ErrnoIsDir    Errno = 21 // EISDIR
	ErrnoInvalid  Errno = 22 // EINVAL
	ErrnoENOSPC   Errno = 28 // ENOSPC (injected quota / full-disk fault)
)

func (e Errno) Error() string {
	switch e {
	case ErrnoOK:
		return "ok"
	case ErrnoPerm:
		return "EPERM"
	case ErrnoNotFound:
		return "ENOENT"
	case ErrnoEIO:
		return "EIO"
	case ErrnoBadFid:
		return "EBADF"
	case ErrnoAccess:
		return "EACCES"
	case ErrnoExists:
		return "EEXIST"
	case ErrnoIsDir:
		return "EISDIR"
	case ErrnoInvalid:
		return "EINVAL"
	case ErrnoENOSPC:
		return "ENOSPC"
	default:
		return fmt.Sprintf("ERRNO(%d)", int32(e))
	}
}

// OpenMode specifies Plan 9 `Tlopen` / `plan9::open` modes.
type OpenMode uint8

const (
	OpenReadOnly OpenMode = iota
	OpenWriteOnly
	OpenReadWrite
	OpenCreateTrunc
	OpenCreateAppend
	OpenControl
)

// FsCtlKind enumerates structured Plan 9 filesystem control barriers (`plan9::ctl`).
type FsCtlKind uint8

const (
	FsCtlFsyncData FsCtlKind = iota // Flushes target file's dirty page-cache bytes to durable storage
	FsCtlFsyncDir                   // Flushes directory dentries (renames/creates/unlinks) to durable storage
	FsCtlRename                     // Atomically rebinds `From -> To` in volatile page-cache dentries
	FsCtlRemove                     // Unlinks `From` in volatile page-cache dentries
	FsCtlTruncate                   // Truncates file to `Size` bytes in volatile page cache
)

// FsCtl represents a typed control operation sent to a file Fid or `/ctl` directory Fid.
type FsCtl struct {
	Kind FsCtlKind
	From string
	To   string
	Size uint64
}

// FaultPolicy configures deterministic I/O fault and crash-consistency semantics for `FaultyMemFs`.
type FaultPolicy struct {
	EIOPct               uint8  `json:"eio_pct"`                // 0..100 probability per write/fsync
	ENOSPCPct            uint8  `json:"enospc_pct"`             // 0..100 probability per write
	MaxBytes             uint64 `json:"max_bytes"`              // 0 = unlimited, >0 = hard disk byte cap
	TornTailOnCrash      bool   `json:"torn_tail_on_crash"`     // Tear unsynced trailing writes on power cut
	DropUnfsyncedRenames bool   `json:"drop_unfsynced_renames"` // Revert renames/creates if FsyncDir wasn't called
}

type memInode struct {
	id          uint64
	volatileBuf []byte // Live page-cache view visible before a crash
	durableBuf  []byte // Bytes committed by the most recent FsyncData
	dirtyFrom   int    // Lowest byte offset modified since last FsyncData (-1 if clean)
	dataSynced  bool   // True iff volatileBuf matches durableBuf
}

type openFid struct {
	inodeID uint64
	isCtl   bool
	dirPath string
	mode    OpenMode
	offset  int64
	append  bool
}

// FaultyMemFs implements Kuda's synthetic Plan 9 `memfs::faulty` server.
// It separates volatile OS page-cache state (file buffers and directory dentries)
// from durable platter/NVMe state (`FsyncData` and `FsyncDir`), allowing `kuda verify`
// to expose missing fsync barriers, torn WAL frames, and EIO/ENOSPC error paths
// entirely in memory at >1M operations/sec with zero host disk syscalls.
type FaultyMemFs struct {
	policy         FaultPolicy
	rngState       uint64
	tape           *Tape // optional attached Tape so fault choices shrink alongside inputs
	nextInodeID    uint64
	nextFid        uint32
	inodes         map[uint64]*memInode
	volatileDentry map[string]uint64 // normalized relPath -> inodeID (live page cache)
	durableDentry  map[string]uint64 // normalized relPath -> inodeID (committed via FsyncDir)
	dirSynced      bool
	fids           map[uint32]*openFid
	crashes        int
	injectedFaults int
	orphanedNotes  []string // recorded on SimulatePowerCut for `kuda acid` post-mortem inspection
}

// NewFaultyMemFs constructs a deterministic in-memory filesystem seeded with `seed`.
func NewFaultyMemFs(seed uint64, policy FaultPolicy) *FaultyMemFs {
	st := seed ^ 0x4d454d46535f5039 // "MEMFS_P9"
	if st == 0 {
		st = 1
	}
	return &FaultyMemFs{
		policy:         policy,
		rngState:       st,
		nextInodeID:    1,
		nextFid:        1,
		inodes:         make(map[uint64]*memInode),
		volatileDentry: make(map[string]uint64),
		durableDentry:  make(map[string]uint64),
		dirSynced:      true,
		fids:           make(map[uint32]*openFid),
	}
}

// AttachTape binds fs's fault-injection draws (`EIO`, `ENOSPC`, torn-byte prefix)
// directly to t so counterexample shrinking minimizes fault schedules too.
func (fs *FaultyMemFs) AttachTape(t *Tape) {
	fs.tape = t
}

// Clone produces a deep copy of fs (excluding open transient Fids or preserving them)
// for finite-state BFS exploration.
func (fs *FaultyMemFs) Clone() *FaultyMemFs {
	cp := &FaultyMemFs{
		policy:         fs.policy,
		rngState:       fs.rngState,
		nextInodeID:    fs.nextInodeID,
		nextFid:        fs.nextFid,
		inodes:         make(map[uint64]*memInode, len(fs.inodes)),
		volatileDentry: make(map[string]uint64, len(fs.volatileDentry)),
		durableDentry:  make(map[string]uint64, len(fs.durableDentry)),
		dirSynced:      fs.dirSynced,
		fids:           make(map[uint32]*openFid, len(fs.fids)),
		crashes:        fs.crashes,
		injectedFaults: fs.injectedFaults,
	}
	for id, ino := range fs.inodes {
		vBuf := make([]byte, len(ino.volatileBuf))
		copy(vBuf, ino.volatileBuf)
		dBuf := make([]byte, len(ino.durableBuf))
		copy(dBuf, ino.durableBuf)
		cp.inodes[id] = &memInode{
			id:          ino.id,
			volatileBuf: vBuf,
			durableBuf:  dBuf,
			dirtyFrom:   ino.dirtyFrom,
			dataSynced:  ino.dataSynced,
		}
	}
	for k, v := range fs.volatileDentry {
		cp.volatileDentry[k] = v
	}
	for k, v := range fs.durableDentry {
		cp.durableDentry[k] = v
	}
	for k, f := range fs.fids {
		fcp := *f
		cp.fids[k] = &fcp
	}
	if len(fs.orphanedNotes) > 0 {
		cp.orphanedNotes = append([]string(nil), fs.orphanedNotes...)
	}
	return cp
}

// Crashes returns the number of power-cut crashes simulated on fs.
func (fs *FaultyMemFs) Crashes() int { return fs.crashes }

// InjectedFaults returns the total count of EIO/ENOSPC faults injected so far.
func (fs *FaultyMemFs) InjectedFaults() int { return fs.injectedFaults }

func normRelPath(p string) string {
	cleaned := path.Clean("/" + strings.TrimSpace(p))
	return strings.TrimPrefix(cleaned, "/")
}

func (fs *FaultyMemFs) drawPct(pct uint8) bool {
	if pct == 0 {
		return false
	}
	if pct >= 100 {
		return true
	}
	var roll uint64
	if fs.tape != nil {
		// Draw 0 = no fault so ShortLex shrinking toward 0 turns off unnecessary faults!
		roll = fs.tape.DrawRange(0, 99)
		return roll >= uint64(100-pct)
	}
	roll = SplitMix64(&fs.rngState) % 100
	return roll < uint64(pct)
}

func (fs *FaultyMemFs) totalVolatileBytes() uint64 {
	var sum uint64
	seen := make(map[uint64]bool, len(fs.volatileDentry))
	for _, id := range fs.volatileDentry {
		if !seen[id] {
			seen[id] = true
			if ino := fs.inodes[id]; ino != nil {
				sum += uint64(len(ino.volatileBuf))
			}
		}
	}
	return sum
}

// Open opens a synthetic file or `/ctl` endpoint and returns a 1-indexed Plan 9 Fid.
func (fs *FaultyMemFs) Open(relPath string, mode OpenMode) (uint32, Errno) {
	rel := normRelPath(relPath)
	if rel == "ctl" || strings.HasSuffix(rel, "/ctl") || mode == OpenControl {
		dir := ""
		if strings.HasSuffix(rel, "/ctl") {
			dir = strings.TrimSuffix(rel, "/ctl")
		}
		fid := fs.nextFid
		fs.nextFid++
		fs.fids[fid] = &openFid{isCtl: true, dirPath: dir, mode: OpenControl}
		return fid, ErrnoOK
	}
	if rel == "" || rel == "." {
		return 0, ErrnoIsDir
	}

	inoID, exists := fs.volatileDentry[rel]
	switch mode {
	case OpenReadOnly:
		if !exists {
			return 0, ErrnoNotFound
		}
	case OpenWriteOnly, OpenReadWrite:
		if !exists {
			return 0, ErrnoNotFound
		}
	case OpenCreateTrunc:
		if !exists {
			ino := fs.allocInode()
			inoID = ino.id
			fs.volatileDentry[rel] = inoID
			fs.dirSynced = false
		} else {
			ino := fs.inodes[inoID]
			if len(ino.volatileBuf) > 0 {
				ino.volatileBuf = ino.volatileBuf[:0]
				ino.dirtyFrom = 0
				ino.dataSynced = len(ino.durableBuf) == 0
			}
		}
	case OpenCreateAppend:
		if !exists {
			ino := fs.allocInode()
			inoID = ino.id
			fs.volatileDentry[rel] = inoID
			fs.dirSynced = false
		}
	default:
		return 0, ErrnoInvalid
	}

	ino := fs.inodes[inoID]
	var off int64
	isAppend := mode == OpenCreateAppend
	if isAppend {
		off = int64(len(ino.volatileBuf))
	}
	fid := fs.nextFid
	fs.nextFid++
	fs.fids[fid] = &openFid{
		inodeID: inoID,
		mode:    mode,
		offset:  off,
		append:  isAppend,
	}
	return fid, ErrnoOK
}

func (fs *FaultyMemFs) allocInode() *memInode {
	id := fs.nextInodeID
	fs.nextInodeID++
	ino := &memInode{
		id:         id,
		dirtyFrom:  -1,
		dataSynced: true,
	}
	fs.inodes[id] = ino
	return ino
}

// Clunk closes an open Plan 9 Fid (note: closing a file does NOT implicitly fsync it!).
func (fs *FaultyMemFs) Clunk(fid uint32) Errno {
	if _, ok := fs.fids[fid]; !ok {
		return ErrnoBadFid
	}
	delete(fs.fids, fid)
	return ErrnoOK
}

// Read reads up to n bytes from fid at its current cursor (and advances cursor).
func (fs *FaultyMemFs) Read(fid uint32, n int) ([]byte, Errno) {
	of, ok := fs.fids[fid]
	if !ok {
		return nil, ErrnoBadFid
	}
	if of.isCtl {
		txt := fs.DumpAcidState("")
		if of.offset >= int64(len(txt)) {
			return nil, ErrnoOK
		}
		end := min(len(txt), int(of.offset)+n)
		chunk := []byte(txt[of.offset:end])
		of.offset = int64(end)
		return chunk, ErrnoOK
	}
	if of.mode == OpenWriteOnly {
		return nil, ErrnoAccess
	}
	ino := fs.inodes[of.inodeID]
	if ino == nil || of.offset >= int64(len(ino.volatileBuf)) || n <= 0 {
		return nil, ErrnoOK
	}
	end := min(len(ino.volatileBuf), int(of.offset)+n)
	out := make([]byte, end-int(of.offset))
	copy(out, ino.volatileBuf[of.offset:end])
	of.offset = int64(end)
	return out, ErrnoOK
}

// ReadFile reads the full current contents of relPath without modifying state.
func (fs *FaultyMemFs) ReadFile(relPath string) ([]byte, Errno) {
	rel := normRelPath(relPath)
	if rel == "ctl" || strings.HasSuffix(rel, "/ctl") {
		return []byte(fs.DumpAcidState("")), ErrnoOK
	}
	id, ok := fs.volatileDentry[rel]
	if !ok {
		return nil, ErrnoNotFound
	}
	ino := fs.inodes[id]
	if ino == nil {
		return nil, ErrnoNotFound
	}
	out := make([]byte, len(ino.volatileBuf))
	copy(out, ino.volatileBuf)
	return out, ErrnoOK
}

// Write appends or writes data at fid's current offset in the volatile page cache.
func (fs *FaultyMemFs) Write(fid uint32, data []byte) (int, Errno) {
	of, ok := fs.fids[fid]
	if !ok {
		return 0, ErrnoBadFid
	}
	if of.isCtl {
		err := fs.execTextCtl(of.dirPath, string(data))
		if err != ErrnoOK {
			return 0, err
		}
		return len(data), ErrnoOK
	}
	if of.mode == OpenReadOnly {
		return 0, ErrnoAccess
	}

	if fs.drawPct(fs.policy.EIOPct) {
		fs.injectedFaults++
		return 0, ErrnoEIO
	}
	if fs.drawPct(fs.policy.ENOSPCPct) {
		fs.injectedFaults++
		return 0, ErrnoENOSPC
	}

	ino := fs.inodes[of.inodeID]
	if ino == nil {
		return 0, ErrnoBadFid
	}
	writeOff := int(of.offset)
	if of.append {
		writeOff = len(ino.volatileBuf)
	}
	endOff := writeOff + len(data)
	if fs.policy.MaxBytes > 0 {
		added := 0
		if endOff > len(ino.volatileBuf) {
			added = endOff - len(ino.volatileBuf)
		}
		if fs.totalVolatileBytes()+uint64(added) > fs.policy.MaxBytes {
			fs.injectedFaults++
			return 0, ErrnoENOSPC
		}
	}

	if len(data) == 0 {
		return 0, ErrnoOK
	}
	if endOff > len(ino.volatileBuf) {
		grown := make([]byte, endOff)
		copy(grown, ino.volatileBuf)
		ino.volatileBuf = grown
	}
	copy(ino.volatileBuf[writeOff:endOff], data)
	of.offset = int64(endOff)

	if ino.dirtyFrom < 0 || writeOff < ino.dirtyFrom {
		ino.dirtyFrom = writeOff
	}
	ino.dataSynced = false
	return len(data), ErrnoOK
}

// WriteFile is a convenience helper creating/truncating relPath and writing data (un-fsynced).
func (fs *FaultyMemFs) WriteFile(relPath string, data []byte) Errno {
	fid, err := fs.Open(relPath, OpenCreateTrunc)
	if err != ErrnoOK {
		return err
	}
	_, werr := fs.Write(fid, data)
	_ = fs.Clunk(fid)
	return werr
}

// Ctl executes a structured Plan 9 filesystem control operation (`FsyncData`, `FsyncDir`, `Rename`, `Remove`, `Truncate`).
func (fs *FaultyMemFs) Ctl(fid uint32, op FsCtl) Errno {
	of, ok := fs.fids[fid]
	if !ok {
		return ErrnoBadFid
	}
	switch op.Kind {
	case FsCtlFsyncData:
		if of.isCtl {
			return ErrnoInvalid
		}
		if fs.drawPct(fs.policy.EIOPct) {
			fs.injectedFaults++
			return ErrnoEIO
		}
		ino := fs.inodes[of.inodeID]
		if ino == nil {
			return ErrnoBadFid
		}
		ino.durableBuf = make([]byte, len(ino.volatileBuf))
		copy(ino.durableBuf, ino.volatileBuf)
		ino.dirtyFrom = -1
		ino.dataSynced = true
		return ErrnoOK

	case FsCtlFsyncDir:
		if fs.drawPct(fs.policy.EIOPct) {
			fs.injectedFaults++
			return ErrnoEIO
		}
		fs.syncDirPrefix(of.dirPath)
		return ErrnoOK

	case FsCtlRename:
		fromRel := joinDirRel(of.dirPath, op.From)
		toRel := joinDirRel(of.dirPath, op.To)
		srcID, exists := fs.volatileDentry[fromRel]
		if !exists {
			return ErrnoNotFound
		}
		delete(fs.volatileDentry, fromRel)
		fs.volatileDentry[toRel] = srcID
		fs.dirSynced = false
		return ErrnoOK

	case FsCtlRemove:
		targetRel := joinDirRel(of.dirPath, op.From)
		if _, exists := fs.volatileDentry[targetRel]; !exists {
			return ErrnoNotFound
		}
		delete(fs.volatileDentry, targetRel)
		fs.dirSynced = false
		return ErrnoOK

	case FsCtlTruncate:
		if of.isCtl {
			return ErrnoInvalid
		}
		ino := fs.inodes[of.inodeID]
		if ino == nil {
			return ErrnoBadFid
		}
		sz := int(op.Size)
		if sz < len(ino.volatileBuf) {
			ino.volatileBuf = ino.volatileBuf[:sz]
		} else if sz > len(ino.volatileBuf) {
			grown := make([]byte, sz)
			copy(grown, ino.volatileBuf)
			ino.volatileBuf = grown
		}
		ino.dirtyFrom = 0
		ino.dataSynced = false
		return ErrnoOK

	default:
		return ErrnoInvalid
	}
}

func joinDirRel(dir, name string) string {
	n := normRelPath(name)
	if dir == "" || strings.HasPrefix(n, dir+"/") {
		return n
	}
	return normRelPath(dir + "/" + n)
}

func (fs *FaultyMemFs) syncDirPrefix(dir string) {
	if dir == "" {
		clear(fs.durableDentry)
		for k, v := range fs.volatileDentry {
			fs.durableDentry[k] = v
		}
		fs.dirSynced = true
		return
	}
	prefix := dir + "/"
	for k := range fs.durableDentry {
		if k == dir || strings.HasPrefix(k, prefix) {
			delete(fs.durableDentry, k)
		}
	}
	for k, v := range fs.volatileDentry {
		if k == dir || strings.HasPrefix(k, prefix) {
			fs.durableDentry[k] = v
		}
	}
	// Check if entire tree now matches durableDentry.
	if len(fs.durableDentry) == len(fs.volatileDentry) {
		allEq := true
		for k, v := range fs.volatileDentry {
			if fs.durableDentry[k] != v {
				allEq = false
				break
			}
		}
		fs.dirSynced = allEq
	}
}

func (fs *FaultyMemFs) execTextCtl(dirPath, raw string) Errno {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "fsync_dir", "fsyncdir", "sync_dir":
			if fs.drawPct(fs.policy.EIOPct) {
				fs.injectedFaults++
				return ErrnoEIO
			}
			fs.syncDirPrefix(dirPath)
		case "rename":
			if len(fields) != 3 {
				return ErrnoInvalid
			}
			fromRel := joinDirRel(dirPath, fields[1])
			toRel := joinDirRel(dirPath, fields[2])
			id, ok := fs.volatileDentry[fromRel]
			if !ok {
				return ErrnoNotFound
			}
			delete(fs.volatileDentry, fromRel)
			fs.volatileDentry[toRel] = id
			fs.dirSynced = false
		case "remove", "unlink":
			if len(fields) != 2 {
				return ErrnoInvalid
			}
			target := joinDirRel(dirPath, fields[1])
			if _, ok := fs.volatileDentry[target]; !ok {
				return ErrnoNotFound
			}
			delete(fs.volatileDentry, target)
			fs.dirSynced = false
		case "power_cut", "crash":
			fs.SimulatePowerCut()
		default:
			return ErrnoInvalid
		}
	}
	return ErrnoOK
}

// SimulatePowerCut models an instantaneous power loss:
//  1. All open volatile Fids are closed (`fids` cleared).
//  2. If `DropUnfsyncedRenames` is enabled and `dirSynced == false`, volatile dentries
//     revert to `durableDentry` (recording orphaned inodes for `kuda acid` post-mortem).
//  3. Every un-fsynced inode reverts to `durableBuf` — or, when `TornTailOnCrash` is enabled
//     and the inode grew past `len(durableBuf)`, keeps a partial torn prefix of the unsynced
//     tail so crash-recovery parsers must validate length & CRC32C rather than trusting EOF!
func (fs *FaultyMemFs) SimulatePowerCut() {
	fs.crashes++
	clear(fs.fids)
	fs.orphanedNotes = nil

	if fs.policy.DropUnfsyncedRenames && !fs.dirSynced {
		// Record diagnostic forensics for dentries lost across the crash!
		vKeys := sortedKeys(fs.volatileDentry)
		for _, k := range vKeys {
			vID := fs.volatileDentry[k]
			dID, inDurable := fs.durableDentry[k]
			if !inDurable || dID != vID {
				ino := fs.inodes[vID]
				sz := 0
				synced := false
				if ino != nil {
					sz = len(ino.durableBuf)
					synced = ino.dataSynced
				}
				fs.orphanedNotes = append(fs.orphanedNotes,
					fmt.Sprintf("inode#%d (bound to %q, durable=%dB, data_synced=%v) -> reverted: parent dir lacked FsCtl::FsyncDir",
						vID, k, sz, synced))
			}
		}
		clear(fs.volatileDentry)
		for k, v := range fs.durableDentry {
			fs.volatileDentry[k] = v
		}
		fs.dirSynced = true
	} else if !fs.policy.DropUnfsyncedRenames {
		clear(fs.durableDentry)
		for k, v := range fs.volatileDentry {
			fs.durableDentry[k] = v
		}
		fs.dirSynced = true
	}

	// Reconcile each inode's page cache against its last FsyncData buffer.
	for _, ino := range fs.inodes {
		if ino.dataSynced {
			continue
		}
		baseLen := len(ino.durableBuf)
		volLen := len(ino.volatileBuf)
		if fs.policy.TornTailOnCrash && volLen > baseLen && (ino.dirtyFrom < 0 || ino.dirtyFrom >= baseLen) {
			extra := volLen - baseLen
			var keepExtra int
			if extra > 1 {
				if fs.tape != nil {
					keepExtra = int(fs.tape.DrawRange(0, uint64(extra-1)))
				} else {
					keepExtra = int(SplitMix64(&fs.rngState) % uint64(extra))
				}
			}
			torn := make([]byte, baseLen+keepExtra)
			copy(torn[:baseLen], ino.durableBuf)
			if keepExtra > 0 {
				copy(torn[baseLen:], ino.volatileBuf[baseLen:baseLen+keepExtra])
			}
			ino.volatileBuf = torn
			ino.durableBuf = make([]byte, len(torn))
			copy(ino.durableBuf, torn)
		} else {
			ino.volatileBuf = make([]byte, baseLen)
			copy(ino.volatileBuf, ino.durableBuf)
		}
		ino.dirtyFrom = -1
		ino.dataSynced = true
	}
}

// Digest computes a deterministic SHA-256 fingerprint over both volatile and
// durable filesystem state (suitable for BFS state-space deduplication).
func (fs *FaultyMemFs) Digest() string {
	h := sha256.New()
	var b8 [8]byte

	writeMap := func(tag byte, m map[string]uint64) {
		h.Write([]byte{tag})
		keys := sortedKeys(m)
		binary.LittleEndian.PutUint64(b8[:], uint64(len(keys)))
		h.Write(b8[:])
		for _, k := range keys {
			binary.LittleEndian.PutUint64(b8[:], uint64(len(k)))
			h.Write(b8[:])
			h.Write([]byte(k))
			ino := fs.inodes[m[k]]
			if ino == nil {
				h.Write(make([]byte, 16))
				continue
			}
			binary.LittleEndian.PutUint64(b8[:], uint64(len(ino.volatileBuf)))
			h.Write(b8[:])
			h.Write(ino.volatileBuf)
			binary.LittleEndian.PutUint64(b8[:], uint64(len(ino.durableBuf)))
			h.Write(b8[:])
			h.Write(ino.durableBuf)
		}
	}

	writeMap('V', fs.volatileDentry)
	writeMap('D', fs.durableDentry)
	return hex.EncodeToString(h.Sum(nil))
}

// DumpAcidState formats a Plan 9 `kuda acid` forensic view of the dentry table,
// dirty vs durable byte lengths, and any orphaned crash dentries.
func (fs *FaultyMemFs) DumpAcidState(mountPrefix string) string {
	pfx := strings.TrimSuffix(mountPrefix, "/")
	if pfx == "" {
		pfx = "/fs"
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s dentry table (crashes=%d faults=%d dir_synced=%v):\n",
		pfx, fs.crashes, fs.injectedFaults, fs.dirSynced)

	keys := sortedKeys(fs.volatileDentry)
	if len(keys) == 0 {
		sb.WriteString("  (empty volatile directory)\n")
	}
	for _, k := range keys {
		id := fs.volatileDentry[k]
		ino := fs.inodes[id]
		_, durOK := fs.durableDentry[k]
		fmt.Fprintf(&sb, "  %s/%s -> inode#%d (volatile=%dB durable=%dB data_synced=%v dentry_synced=%v)\n",
			pfx, k, id, len(ino.volatileBuf), len(ino.durableBuf), ino.dataSynced, durOK && fs.durableDentry[k] == id)
	}
	for _, note := range fs.orphanedNotes {
		fmt.Fprintf(&sb, "  [power-cut forensic] %s\n", note)
	}
	return sb.String()
}

// ParseIntFile helper reads an integer file if present.
func (fs *FaultyMemFs) ParseIntFile(relPath string) (int64, bool) {
	b, err := fs.ReadFile(relPath)
	if err != ErrnoOK {
		return 0, false
	}
	v, perr := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if perr != nil {
		return 0, false
	}
	return v, true
}

func sortedKeys(m map[string]uint64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
