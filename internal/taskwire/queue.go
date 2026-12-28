package taskwire

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"unicode/utf8"
)

const (
	JournalHeaderLen = 64
	MaxPayload       = 16 << 20
)

type Kind byte

const (
	RunStarted Kind = iota + 1
	NodeCompleted
	NodeWaiting
	NodeFaulted
	ApprovalDecided
	SignalReceived
	RunResumed
	RunPaused
	RunCanceled
	RunCompleted
	NodeStarted
	NodeStopped
	RegionExpanded
	RunSuspended
	RegionAttempt
	RaceWon
	EffectResult
	ClockObserved
	TimerFired
	CheckpointSaved
	EffectReconciled
	RetryAuthorized
)

func (k Kind) String() string {
	switch k {
	case RunStarted:
		return "run_started"
	case NodeCompleted:
		return "node_completed"
	case NodeWaiting:
		return "node_waiting"
	case NodeFaulted:
		return "node_faulted"
	case ApprovalDecided:
		return "approval_decided"
	case SignalReceived:
		return "signal_received"
	case RunResumed:
		return "run_resumed"
	case RunPaused:
		return "run_paused"
	case RunCanceled:
		return "run_canceled"
	case RunCompleted:
		return "run_completed"
	case NodeStarted:
		return "node_started"
	case NodeStopped:
		return "node_stopped"
	case RegionExpanded:
		return "region_expanded"
	case RunSuspended:
		return "run_suspended"
	case RegionAttempt:
		return "region_attempt"
	case RaceWon:
		return "race_won"
	case EffectResult:
		return "effect_result"
	case ClockObserved:
		return "clock_observed"
	case TimerFired:
		return "timer_fired"
	case CheckpointSaved:
		return "checkpoint_saved"
	case EffectReconciled:
		return "effect_reconciled"
	case RetryAuthorized:
		return "retry_authorized"
	}
	return "unknown"
}

type Key struct {
	RunID, StepKey [16]byte
	Occurrence     uint64
}

type Record struct {
	Key
	Kind    Kind
	Flags   uint16
	Seq     uint64
	Payload []byte
}

var ErrJournal = errors.New("invalid KDJ1 record")

func recordSize(h []byte) (int, error) {
	if len(h) < 64 {
		return 0, io.ErrUnexpectedEOF
	}
	n := le.Uint32(h[56:])
	if string(h[:4]) != "KDJ1" || h[4] != 1 || h[5] < 1 || Kind(h[5]) > RetryAuthorized || le.Uint16(h[6:]) > 15 || le.Uint64(h[8:]) == 0 || n > MaxPayload {
		return 0, ErrJournal
	}
	return (64 + int(n) + 7) &^ 7, nil
}

func (r Record) MarshalBinary() ([]byte, error) {
	if len(r.Payload) > MaxPayload {
		return nil, ErrJournal
	}
	p := make([]byte, (64+len(r.Payload)+7)&^7)
	copy(p, "KDJ1")
	p[4] = 1
	p[5] = byte(r.Kind)
	le.PutUint16(p[6:], r.Flags)
	le.PutUint64(p[8:], r.Seq)
	copy(p[16:], r.RunID[:])
	copy(p[32:], r.StepKey[:])
	le.PutUint64(p[48:], r.Occurrence)
	le.PutUint32(p[56:], uint32(len(r.Payload)))
	if _, err := recordSize(p); err != nil {
		return nil, err
	}
	copy(p[64:], r.Payload)
	le.PutUint32(p[60:], CRC32C(p[:64+len(r.Payload)]))
	return p, nil
}

func DecodeRecord(p []byte) (Record, error) {
	var r Record
	n, err := recordSize(p)
	if err != nil {
		return r, err
	}
	if len(p) < n {
		return r, io.ErrUnexpectedEOF
	}
	if len(p) != n {
		return r, ErrJournal
	}
	end := 64 + int(le.Uint32(p[56:]))
	for _, v := range p[end:] {
		if v != 0 {
			return r, ErrJournal
		}
	}
	b := slices.Clone(p[:end])
	clear(b[60:64])
	if CRC32C(b) != le.Uint32(p[60:]) {
		return r, ErrJournal
	}
	r.Kind = Kind(p[5])
	r.Flags = le.Uint16(p[6:])
	r.Seq = le.Uint64(p[8:])
	copy(r.RunID[:], p[16:])
	copy(r.StepKey[:], p[32:])
	r.Occurrence = le.Uint64(p[48:])
	r.Payload = b[64:]
	return r, nil
}

// Fields use a little-endian uint16 tag, byte type and uint32 byte count.
// Nested values and lists contain another ordered field sequence.
type Field struct {
	Tag   uint16
	Type  byte
	Value []byte
}

func EncodeTLV(fields []Field) ([]byte, error) {
	var p []byte
	for _, f := range fields {
		if len(f.Value) > MaxPayload-7-len(p) {
			return nil, ErrJournal
		}
		p = le.AppendUint16(p, f.Tag)
		p = append(p, f.Type)
		p = le.AppendUint32(p, uint32(len(f.Value)))
		p = append(p, f.Value...)
	}
	_, err := DecodeTLV(p)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func DecodeTLV(p []byte) ([]Field, error) { return fields(p, 0) }
func fields(p []byte, depth int) ([]Field, error) {
	if len(p) > MaxPayload || depth > 32 {
		return nil, ErrJournal
	}
	var out []Field
	for len(p) > 0 {
		if len(p) < 7 {
			return nil, ErrJournal
		}
		tag, k, n := le.Uint16(p), p[2], le.Uint32(p[3:])
		if n > uint32(len(p)-7) || len(out) > 0 && tag <= out[len(out)-1].Tag {
			return nil, ErrJournal
		}
		v := p[7 : 7+n]
		p = p[7+n:]
		switch k {
		case 1:
			if n != 4 {
				return nil, ErrJournal
			}
		case 2, 3:
			if n != 8 {
				return nil, ErrJournal
			}
		case 4:
			if n != 1 || v[0] > 1 {
				return nil, ErrJournal
			}
		case 5:
			if !utf8.Valid(v) {
				return nil, ErrJournal
			}
		case 6:
		case 7, 8:
			if _, err := fields(v, depth+1); err != nil {
				return nil, err
			}
		default:
			return nil, ErrJournal
		}
		out = append(out, Field{tag, k, v})
	}
	return out, nil
}

// Append compares Seq with the next sequence under the storage lock.
type Journal interface {
	Scan() ([]Record, error)
	Append(Record) error
}

type WAL struct {
	mu      sync.Mutex
	file    *os.File
	id      [16]byte
	records []Record
	version uint64
}

var ErrConflict = errors.New("stale sequence, checkpoint or lease")

func syncDir(dir string) error {
	f, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}

func OpenRun(path string, id [16]byte) (*WAL, error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	w := &WAL{file: f, id: id}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e == nil {
		e = syncDir(filepath.Dir(path))
	}
	if e == nil {
		e = w.scan(true)
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return w, nil
}

// Scan validates a journal without creating it or repairing a torn tail.
func Scan(path string, id [16]byte) ([]Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return nil, err
	}
	w := WAL{file: f, id: id}
	if err = w.scan(false); err != nil {
		return nil, err
	}
	return w.records, nil
}

func (w *WAL) scan(repair bool) error {
	var off int64
	for {
		h := make([]byte, 64)
		_, err := io.ReadFull(w.file, h)
		if err == io.EOF {
			return nil
		}
		if err == nil {
			n, e := recordSize(h)
			if e != nil {
				return e
			}
			p := make([]byte, n)
			copy(p, h)
			got, readErr := io.ReadFull(w.file, p[64:])
			err = readErr
			if err == nil {
				r, e := DecodeRecord(p)
				if e != nil || r.RunID != w.id || r.Seq != uint64(len(w.records))+1 {
					return ErrJournal
				}
				if r.Kind == CheckpointSaved {
					fields, e := DecodeTLV(r.Payload)
					if e != nil || len(fields) != 3 || fields[0].Tag != 1 || fields[1].Tag != 2 || fields[2].Tag != 3 || fields[0].Type != 2 || fields[1].Type != 2 || fields[2].Type != 6 || le.Uint64(fields[0].Value) != w.version || le.Uint64(fields[1].Value) != w.version+1 {
						return ErrJournal
					}
					w.version++
				}
				w.records = append(w.records, r)
				off += int64(n)
				continue
			}
			p = p[:64+got]
			// A corrupt length must not consume later valid records.
			for i := 64; i+64 <= len(p); i += 8 {
				if size, e := recordSize(p[i:]); e == nil && size <= len(p)-i {
					if _, e = DecodeRecord(p[i : i+size]); e == nil {
						return ErrJournal
					}
				}
			}
		}
		if err != io.ErrUnexpectedEOF && err != io.EOF {
			return err
		}
		if !repair {
			return io.ErrUnexpectedEOF
		}
		if err = w.file.Truncate(off); err != nil {
			return err
		}
		if _, err = w.file.Seek(off, 0); err != nil {
			return err
		}
		return w.file.Sync()
	}
}

func (w *WAL) Scan() ([]Record, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := slices.Clone(w.records)
	for i := range out {
		out[i].Payload = slices.Clone(out[i].Payload)
	}
	return out, nil
}

func (w *WAL) Append(r Record) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if r.Kind == CheckpointSaved {
		return ErrConflict
	}
	return w.append(r)
}

func (w *WAL) append(r Record) error {
	if r.RunID != w.id {
		return ErrJournal
	}
	if r.Seq != uint64(len(w.records))+1 {
		return ErrConflict
	}
	p, e := r.MarshalBinary()
	if e != nil {
		return e
	}
	if _, e = w.file.Write(p); e == nil {
		e = w.file.Sync()
	}
	if e != nil {
		w.file.Close()
		return e
	}
	r.Payload = slices.Clone(r.Payload)
	w.records = append(w.records, r)
	return nil
}

func (w *WAL) CloseRun() error         { w.mu.Lock(); defer w.mu.Unlock(); return w.file.Close() }
func (w *WAL) blob(id [32]byte) string { return fmt.Sprintf("%s.%x", w.file.Name(), id) }
func (w *WAL) PutBlob(p []byte) ([32]byte, error) {
	id := CodeDigest(p)
	path := w.blob(id)
	dir := filepath.Dir(path)
	f, e := os.CreateTemp(dir, ".blob-")
	if e != nil {
		return id, e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(p); e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(f.Name(), path)
	}
	if e == nil {
		e = syncDir(dir)
	}
	return id, e
}

func (w *WAL) GetBlob(id [32]byte) ([]byte, error) {
	p, e := os.ReadFile(w.blob(id))
	if e == nil && CodeDigest(p) != id {
		return nil, ErrJournal
	}
	return p, e
}

func (w *WAL) SaveCheckpoint(parent, version uint64, p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if parent != w.version || version != parent+1 || version == 0 {
		return ErrConflict
	}
	data, e := EncodeTLV([]Field{{1, 2, le.AppendUint64(nil, parent)}, {2, 2, le.AppendUint64(nil, version)}, {3, 6, p}})
	if e != nil {
		return e
	}
	if e = w.append(Record{Key: Key{RunID: w.id}, Seq: uint64(len(w.records)) + 1, Kind: CheckpointSaved, Payload: data}); e == nil {
		w.version = version
	}
	return e
}

type State string

const (
	Prepared               State = "prepared"
	Queued                 State = "queued"
	Leased                 State = "leased"
	Running                State = "running"
	Succeeded              State = "succeeded"
	Failed                 State = "failed"
	Cancelled              State = "cancelled"
	ReconciliationRequired State = "reconciliation_required"
)

type Queue struct{ Journal Journal }

func (q Queue) State(k Key) (State, uint64, error) {
	rs, e := q.Journal.Scan()
	if e != nil {
		return "", 0, e
	}
	return queueState(rs, k)
}

func queueState(rs []Record, k Key) (State, uint64, error) {
	var state State
	var fence uint64
	for _, r := range rs {
		if r.Key == k && r.Flags == 8 {
			f, e := DecodeTLV(r.Payload)
			if e != nil || len(f) != 1 || f[0].Type != 5 {
				return "", 0, ErrJournal
			}
			state = State(f[0].Value)
			if state == Leased {
				fence = r.Seq
			}
		}
	}
	return state, fence, nil
}

// Transition may replace an unstarted lease. Once running, a worker must
// finish or reconcile before any further dispatch.
func (q Queue) Transition(k Key, fence uint64, to State) (uint64, error) {
	rs, e := q.Journal.Scan()
	if e != nil {
		return 0, e
	}
	from, current, e := queueState(rs, k)
	if e != nil {
		return 0, e
	}
	ok := from == "" && to == Prepared || from == Prepared && to == Queued || (from == Queued || from == Leased) && to == Leased || from == Leased && to == Running || from == Running && (to == Succeeded || to == Failed || to == Cancelled || to == ReconciliationRequired)
	if !ok || fence != current {
		return 0, ErrConflict
	}
	seq := uint64(len(rs)) + 1
	kind := map[State]Kind{Prepared: RunStarted, Queued: NodeWaiting, Leased: NodeStarted, Running: NodeStarted, Succeeded: RunCompleted, Failed: NodeFaulted, Cancelled: RunCanceled, ReconciliationRequired: RunSuspended}[to]
	payload, _ := EncodeTLV([]Field{{1, 5, []byte(to)}})
	if e = q.Journal.Append(Record{Key: k, Seq: seq, Kind: kind, Flags: 8, Payload: payload}); e != nil {
		return 0, e
	}
	if to == Leased {
		return seq, nil
	}
	return current, nil
}

type ReplayDivergenceError struct{ Key Key }

func (*ReplayDivergenceError) Code() string  { return "KD8101" }
func (*ReplayDivergenceError) ExitCode() int { return 81 }
func (e *ReplayDivergenceError) Error() string {
	return fmt.Sprintf("KD8101: replay divergence at %x/%x/%d", e.Key.RunID, e.Key.StepKey, e.Key.Occurrence)
}

var ErrReconciliation = errors.New(string(ReconciliationRequired))

type ReplayDispatcher struct{ Journal Journal }

// Replay never invokes a provider, including when the key is absent.
func (d ReplayDispatcher) Replay(k Key, input []byte, idempotent bool) ([]byte, error) {
	return d.Dispatch(k, input, idempotent, nil)
}

func (d ReplayDispatcher) Dispatch(k Key, input []byte, idempotent bool, call func() ([]byte, error)) ([]byte, error) {
	rs, e := d.Journal.Scan()
	if e != nil {
		return nil, e
	}
	started := false
	encoded, err := EncodeTLV([]Field{{1, 6, input}})
	if err != nil {
		return nil, err
	}
	var flags uint16
	if idempotent {
		flags = 1
	}
	for _, r := range rs {
		if r.Key != k || r.Flags == 8 {
			continue
		}
		switch r.Kind {
		case NodeStarted:
			if !bytes.Equal(encoded, r.Payload) || r.Flags != flags {
				return nil, &ReplayDivergenceError{k}
			}
			started = true
		case EffectResult, EffectReconciled:
			if !started {
				return nil, &ReplayDivergenceError{k}
			}
			return eventValue(r.Payload)
		case RetryAuthorized:
			started = false
		}
	}
	if started && !idempotent {
		state, _, err := queueState(rs, k)
		if err != nil {
			return nil, err
		}
		if state != ReconciliationRequired {
			payload, _ := EncodeTLV([]Field{{1, 5, []byte(ReconciliationRequired)}})
			if err = d.Journal.Append(Record{Key: k, Seq: uint64(len(rs)) + 1, Kind: RunSuspended, Flags: 8, Payload: payload}); err != nil {
				return nil, err
			}
		}
		return nil, ErrReconciliation
	}
	if call == nil {
		return nil, &ReplayDivergenceError{k}
	}
	seq := uint64(len(rs)) + 1
	if !started {
		if e = d.Journal.Append(Record{Key: k, Kind: NodeStarted, Flags: flags, Seq: seq, Payload: encoded}); e != nil {
			return nil, e
		}
		seq++
	}
	out, e := call()
	if e != nil {
		return nil, e
	}
	result, e := EncodeTLV([]Field{{1, 6, out}})
	if e != nil {
		return nil, e
	}
	// Another step may have advanced the sequence during the provider call.
	for {
		e = d.Journal.Append(Record{Key: k, Kind: EffectResult, Seq: seq, Payload: result})
		if e != ErrConflict {
			return out, e
		}
		current, err := d.Journal.Scan()
		if err != nil {
			return nil, err
		}
		if uint64(len(current)) < seq {
			return nil, ErrConflict
		}
		for _, r := range current[seq-1:] {
			if r.Key == k {
				return nil, ErrConflict
			}
		}
		seq = uint64(len(current)) + 1
	}
}

func eventValue(p []byte) ([]byte, error) {
	fs, e := DecodeTLV(p)
	if e != nil || len(fs) != 1 || fs[0].Tag != 1 || fs[0].Type != 6 {
		return nil, ErrJournal
	}
	return fs[0].Value, nil
}

func (d ReplayDispatcher) Deliver(k Key, kind Kind, p []byte) (bool, error) {
	p, err := EncodeTLV([]Field{{1, 6, p}})
	if err != nil {
		return false, err
	}
	if kind != ApprovalDecided && kind != SignalReceived {
		return false, ErrJournal
	}
	for {
		rs, e := d.Journal.Scan()
		if e != nil {
			return false, e
		}
		for _, r := range rs {
			if r.Key == k && r.Kind == kind {
				if !bytes.Equal(p, r.Payload) {
					return false, &ReplayDivergenceError{k}
				}
				return false, nil
			}
		}
		e = d.Journal.Append(Record{Key: k, Kind: kind, Seq: uint64(len(rs)) + 1, Payload: p})
		if e != ErrConflict {
			return e == nil, e
		}
	}
}
