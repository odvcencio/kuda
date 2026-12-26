package web

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	emitjs "github.com/odvcencio/kuda/emit/js"
	"github.com/odvcencio/kuda/ir"
)

// Request is a transport-independent HTTP request usable with both net/http and MockHTTP.
type Request struct {
	Method  string
	Path    string
	Query   url.Values
	Headers http.Header
	Body    []byte
	Params  map[string]string
	Session string
	Nonce   ScriptNonce
}

// NewMockRequest constructs an in-memory HTTP request for zero-socket testing.
func NewMockRequest(method, rawURL string, body []byte) *Request {
	u, err := url.Parse(rawURL)
	path := rawURL
	var q url.Values
	if err == nil {
		if u.Path != "" {
			path = u.Path
		}
		q = u.Query()
	}
	if q == nil {
		q = make(url.Values)
	}
	return &Request{
		Method:  strings.ToUpper(method),
		Path:    path,
		Query:   q,
		Headers: make(http.Header),
		Body:    append([]byte(nil), body...),
		Params:  make(map[string]string),
	}
}

// Response captures status, headers, body, and SSE events without network sockets.
type Response struct {
	Status  int
	Headers http.Header
	Body    bytes.Buffer
	Events  []SSEEvent
}

// NewResponse returns an initialized Response defaulting to 200 OK.
func NewResponse() *Response {
	return &Response{
		Status:  http.StatusOK,
		Headers: make(http.Header),
	}
}

func (w *Response) Header() http.Header         { return w.Headers }
func (w *Response) WriteHeader(code int)        { w.Status = code }
func (w *Response) Write(p []byte) (int, error) { return w.Body.Write(p) }

// WriteHTML writes an XSS-safe SSR node fragment with Content-Type text/html.
func (w *Response) WriteHTML(status int, n Node) error {
	w.Headers.Set("Content-Type", "text/html; charset=utf-8")
	w.Status = status
	return RenderHTML(&w.Body, n)
}

// WritePage writes a full HTML5 SSR document.
func (w *Response) WritePage(status int, spec PageSpec) error {
	w.Headers.Set("Content-Type", "text/html; charset=utf-8")
	w.Status = status
	return RenderPage(&w.Body, spec)
}

// WriteJSON encodes v as application/json.
func (w *Response) WriteJSON(status int, v any) error {
	w.Headers.Set("Content-Type", "application/json; charset=utf-8")
	w.Status = status
	return json.NewEncoder(&w.Body).Encode(v)
}

// SSEEvent represents one Server-Sent Event frame.
type SSEEvent struct {
	ID    string
	Event string
	Data  string
	Retry int // Optional retry delay in milliseconds.
}

// SSEStream formats Server-Sent Events directly into a Response.
type SSEStream struct {
	resp *Response
}

// Send appends one RFC-compliant text/event-stream frame.
func (s *SSEStream) Send(ev SSEEvent) error {
	s.resp.Events = append(s.resp.Events, ev)
	if ev.ID != "" {
		if _, err := fmt.Fprintf(&s.resp.Body, "id: %s\n", sanitizeSSELine(ev.ID)); err != nil {
			return err
		}
	}
	if ev.Event != "" {
		if _, err := fmt.Fprintf(&s.resp.Body, "event: %s\n", sanitizeSSELine(ev.Event)); err != nil {
			return err
		}
	}
	if ev.Retry > 0 {
		if _, err := fmt.Fprintf(&s.resp.Body, "retry: %d\n", ev.Retry); err != nil {
			return err
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(ev.Data, "\r", ""), "\n") {
		if _, err := fmt.Fprintf(&s.resp.Body, "data: %s\n", line); err != nil {
			return err
		}
	}
	_, err := io.WriteString(&s.resp.Body, "\n")
	return err
}

func sanitizeSSELine(s string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(s)
}

// HandlerFunc handles a Kuda web request.
type HandlerFunc func(req *Request, resp *Response) error

type routeEntry struct {
	method      string
	segments    []string
	specificity int
	handler     HandlerFunc
	uses        []ir.UsesRow
}

// Router maps typed /http routes, progressive Server Actions, SSE streams, and
// WebMCP manifests with deterministic route precedence and optional Plan 9
// capability mounts (MockDOM, MockNav).
type Router struct {
	routes              []routeEntry
	caps                []ir.UsesRow
	DOM                 *MockDOM
	Nav                 *MockNav
	CSRF                *CSRFManager
	autoSecurityHeaders bool
	securityCustomizer  func(*SecurityHeaders)
}

// NewRouter constructs a Router wired with hermetic MockDOM and MockNav mounts.
func NewRouter() *Router {
	return &Router{
		DOM: NewMockDOM(),
		Nav: NewMockNav(),
	}
}

// UseCap records a Plan 9 capability mount granted to this router.
func (r *Router) UseCap(mountPath string, mode ir.CapMode) {
	r.caps = append(r.caps, ir.UsesRow{Path: mountPath, Mode: mode})
}

// Caps returns a copy of the declared Plan 9 capability grants.
func (r *Router) Caps() []ir.UsesRow {
	return append([]ir.UsesRow(nil), r.caps...)
}

// Handle registers a route handler with path params (:id) and wildcard (*rest).
func (r *Router) Handle(method, pattern string, handler HandlerFunc, uses ...ir.UsesRow) {
	segs := splitPattern(pattern)
	spec := 0
	for _, s := range segs {
		if strings.HasPrefix(s, "*") {
			spec += 1
		} else if strings.HasPrefix(s, ":") {
			spec += 2
		} else {
			spec += 4
		}
	}
	entry := routeEntry{
		method:      strings.ToUpper(method),
		segments:    segs,
		specificity: spec*100 + len(segs),
		handler:     handler,
		uses:        append([]ir.UsesRow(nil), uses...),
	}
	// Insert in descending specificity order for deterministic dispatch.
	idx := len(r.routes)
	for i := range r.routes {
		if entry.specificity > r.routes[i].specificity {
			idx = i
			break
		}
	}
	r.routes = append(r.routes, routeEntry{})
	copy(r.routes[idx+1:], r.routes[idx:])
	r.routes[idx] = entry
}

// GET registers a GET route.
func (r *Router) GET(pattern string, handler HandlerFunc, uses ...ir.UsesRow) {
	r.Handle(http.MethodGet, pattern, handler, uses...)
}

// POST registers a POST route.
func (r *Router) POST(pattern string, handler HandlerFunc, uses ...ir.UsesRow) {
	r.Handle(http.MethodPost, pattern, handler, uses...)
}

// SSE registers a text/event-stream GET route.
func (r *Router) SSE(pattern string, handler func(req *Request, stream *SSEStream) error) {
	r.GET(pattern, func(req *Request, resp *Response) error {
		resp.Headers.Set("Content-Type", "text/event-stream")
		resp.Headers.Set("Cache-Control", "no-cache")
		return handler(req, &SSEStream{resp: resp})
	})
}

// Dispatch executes req hermetically against the router (MockHTTP, zero sockets).
func (r *Router) Dispatch(req *Request) *Response {
	resp := NewResponse()
	if req.Headers == nil {
		req.Headers = make(http.Header)
	}
	if req.Query == nil {
		req.Query = make(url.Values)
	}
	if r.autoSecurityHeaders {
		nonce, err := NewCSPNonce()
		if err == nil {
			req.Nonce = nonce
			sec := DefaultSecurityHeaders(nonce)
			if r.securityCustomizer != nil {
				r.securityCustomizer(&sec)
			}
			sec.Apply(resp.Headers)
		}
	}
	pathSegs := splitPattern(req.Path)
	method := strings.ToUpper(req.Method)
	pathMatched := false

	for i := range r.routes {
		rt := &r.routes[i]
		params, ok := matchSegments(rt.segments, pathSegs)
		if !ok {
			continue
		}
		pathMatched = true
		if rt.method != method {
			continue
		}
		req.Params = params
		if err := rt.handler(req, resp); err != nil {
			resp.Status = http.StatusInternalServerError
			resp.Headers.Set("Content-Type", "text/plain; charset=utf-8")
			resp.Body.Reset()
			_, _ = resp.Write([]byte(err.Error()))
		}
		return resp
	}
	if pathMatched {
		resp.Status = http.StatusMethodNotAllowed
		_, _ = resp.Write([]byte("method not allowed"))
		return resp
	}
	resp.Status = http.StatusNotFound
	_, _ = resp.Write([]byte("not found"))
	return resp
}

// ServeHTTP adapts Router to standard net/http.Handler.
func (r *Router) ServeHTTP(hw http.ResponseWriter, hr *http.Request) {
	var body []byte
	if hr.Body != nil {
		body, _ = io.ReadAll(io.LimitReader(hr.Body, 4<<20))
	}
	req := &Request{
		Method:  hr.Method,
		Path:    hr.URL.Path,
		Query:   hr.URL.Query(),
		Headers: hr.Header.Clone(),
		Body:    body,
		Session: hr.Header.Get("X-KD-Session"),
	}
	resp := r.Dispatch(req)
	for k, vs := range resp.Headers {
		for _, v := range vs {
			hw.Header().Add(k, v)
		}
	}
	hw.WriteHeader(resp.Status)
	_, _ = hw.Write(resp.Body.Bytes())
}

func splitPattern(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func matchSegments(pat, path []string) (map[string]string, bool) {
	params := make(map[string]string)
	for i := 0; i < len(pat); i++ {
		ps := pat[i]
		if strings.HasPrefix(ps, "*") {
			name := ps[1:]
			if name != "" {
				params[name] = strings.Join(path[i:], "/")
			}
			return params, true
		}
		if i >= len(path) {
			return nil, false
		}
		if strings.HasPrefix(ps, ":") {
			params[ps[1:]] = path[i]
			continue
		}
		if ps != path[i] {
			return nil, false
		}
	}
	if len(pat) != len(path) {
		return nil, false
	}
	return params, true
}

// ── Hermetic Plan 9 /dom and /nav Capability Mounts ──────────────────────────

// MockDOM is an in-memory Plan 9 `/dom` capability mount supporting 1-indexed
// Fid handles, GSXM 24-byte mailboxes, and 4-byte word-aligned binary streams.
type MockDOM struct {
	mu      sync.Mutex
	fids    []string
	free    []uint32
	Patches []PatchOp
	BinOps  []uint8
	Frames  int
}

// NewMockDOM initializes an empty MockDOM slab.
func NewMockDOM() *MockDOM {
	return &MockDOM{fids: []string{""}}
}

// Open allocates a 1-indexed Fid for a /dom path.
func (d *MockDOM) Open(path string) uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.free) > 0 {
		id := d.free[len(d.free)-1]
		d.free = d.free[:len(d.free)-1]
		d.fids[id] = path
		return id
	}
	d.fids = append(d.fids, path)
	return uint32(len(d.fids) - 1)
}

// Write applies either a 24-byte GSXM mailbox frame or a 4-byte word-aligned
// binary /dom stream to an open Fid.
func (d *MockDOM) Write(fid uint32, data []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if fid == 0 || int(fid) >= len(d.fids) || d.fids[fid] == "" {
		return -1, fmt.Errorf("web: invalid /dom fid %d", fid)
	}
	if len(data) >= GSXMHeaderSize && binary.LittleEndian.Uint32(data[0:4]) == GSXMMagic {
		hdr, _, ops, err := DecodePatchMailbox(data)
		if err != nil {
			// Accept Ping / Handshake headers cleanly.
			h2, _, err2 := DecodeGSXMHeader(data)
			if err2 == nil && (h2.Opcode == OpcodePing || h2.Opcode == OpcodeHandshake) {
				d.Frames++
				return 0, nil
			}
			return -1, err
		}
		_ = hdr
		d.Patches = append(d.Patches, ops...)
		d.Frames++
		return len(ops), nil
	}
	// 4-byte aligned binary DOM stream matching emit/js cap_bridge.go.
	count := 0
	for off := 0; off+4 <= len(data); {
		op := data[off]
		switch op {
		case emitjs.DomOpSetText, emitjs.DomOpRemoveAttr, emitjs.DomOpAddListener:
			off += 12
		case emitjs.DomOpSetAttr:
			off += 16
		case emitjs.DomOpInsertNode:
			off += 20
		case emitjs.DomOpRemoveNode:
			off += 8
		default:
			return count, nil
		}
		d.BinOps = append(d.BinOps, op)
		count++
	}
	d.Frames++
	return count, nil
}

// Clunk releases a Fid back to the free list.
func (d *MockDOM) Clunk(fid uint32) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if fid == 0 || int(fid) >= len(d.fids) || d.fids[fid] == "" {
		return fmt.Errorf("web: double-clunk or invalid /dom fid %d", fid)
	}
	d.fids[fid] = ""
	d.free = append(d.free, fid)
	return nil
}

// ActiveHandles returns the number of currently un-clunked Fid handles (leak check).
func (d *MockDOM) ActiveHandles() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return (len(d.fids) - 1) - len(d.free)
}

// NavEvent records one Plan 9 /nav ctl dispatch.
type NavEvent struct {
	Cmd uint32
	URL string
}

// MockNav is an in-memory Plan 9 `/nav` capability mount.
type MockNav struct {
	mu         sync.Mutex
	fids       []string
	free       []uint32
	Events     []NavEvent
	Prefetched map[string]bool
}

// NewMockNav creates a MockNav capability mount.
func NewMockNav() *MockNav {
	return &MockNav{
		fids:       []string{""},
		Prefetched: make(map[string]bool),
	}
}

// Open allocates a 1-indexed /nav Fid.
func (n *MockNav) Open(path string) uint32 {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.free) > 0 {
		id := n.free[len(n.free)-1]
		n.free = n.free[:len(n.free)-1]
		n.fids[id] = path
		return id
	}
	n.fids = append(n.fids, path)
	return uint32(len(n.fids) - 1)
}

// Ctl records a navigation control opcode matching emit/js CtlNav*.
func (n *MockNav) Ctl(fid, cmd uint32, targetURL string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if fid == 0 || int(fid) >= len(n.fids) || n.fids[fid] == "" {
		return fmt.Errorf("web: invalid /nav fid %d", fid)
	}
	n.Events = append(n.Events, NavEvent{Cmd: cmd, URL: targetURL})
	if cmd == emitjs.CtlNavPrefetch {
		n.Prefetched[targetURL] = true
	}
	return nil
}

// Clunk releases a /nav Fid.
func (n *MockNav) Clunk(fid uint32) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if fid == 0 || int(fid) >= len(n.fids) || n.fids[fid] == "" {
		return fmt.Errorf("web: invalid /nav fid %d", fid)
	}
	n.fids[fid] = ""
	n.free = append(n.free, fid)
	return nil
}

// ActiveHandles returns un-clunked /nav Fids.
func (n *MockNav) ActiveHandles() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return (len(n.fids) - 1) - len(n.free)
}
