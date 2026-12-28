package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Options configures the Kuda MCP 2025-03-26 server.
type Options struct {
	// AllowBenchmarks explicitly trusts the workspace to execute native code.
	AllowBenchmarks bool
	// Name identifies this server in initialize responses (default "kuda-mcp").
	Name string
	// Version identifies this server revision (default "0.1.0").
	Version string
	// WorkspaceDir is the root directory used for relative paths and kuda://spec.
	WorkspaceDir string
	// FTLCPath optionally overrides ftlc binary discovery for c23/gopkg/arbiter builds.
	FTLCPath string
	// DoctorFunc optionally injects a live `kuda doctor` probe result.
	DoctorFunc func() (any, error)
	// DiagLookupFunc optionally injects `frontend.LookupDiag` for kuda_explain_error.
	DiagLookupFunc func(code string) (any, bool)
	// AllDiagsFunc optionally injects `frontend.AllDiagDocs` for kuda://diagnostics.
	AllDiagsFunc func() any
}

// Server serves Kuda tooling, stdlib resources, and engineering prompts over MCP 2025-03-26.
type Server struct {
	opts        Options
	mu          sync.RWMutex
	initialized bool
	tools       []ToolDef
	handlers    map[string]toolHandler
}

type toolHandler func(args json.RawMessage) ToolCallResult

// NewServer constructs a configured MCP server ready for ServeStdio or HandleMessage.
func NewServer(opts Options) *Server {
	if opts.Name == "" {
		opts.Name = "kuda-mcp"
	}
	if opts.Version == "" {
		opts.Version = "0.1.0"
	}
	if opts.WorkspaceDir == "" {
		opts.WorkspaceDir = "."
	}
	s := &Server{
		opts:     opts,
		handlers: make(map[string]toolHandler),
	}
	s.registerTools()
	return s
}

// Tools returns the deterministic list of registered MCP tool definitions.
func (s *Server) Tools() []ToolDef {
	out := make([]ToolDef, len(s.tools))
	copy(out, s.tools)
	return out
}

// ServeStdio processes JSON-RPC 2.0 requests from in and writes responses to out
// until EOF, supporting both newline-delimited JSON and Content-Length framing.
func (s *Server) ServeStdio(in io.Reader, out io.Writer) error {
	br := bufio.NewReaderSize(in, 64*1024)
	var writeMu sync.Mutex
	for {
		raw, framing, err := readFrame(br)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		resp, hasResp := s.HandleMessage(raw)
		if !hasResp {
			continue
		}
		writeMu.Lock()
		wErr := writeFrame(out, resp, framing)
		writeMu.Unlock()
		if wErr != nil {
			return wErr
		}
	}
}

// HandleMessage processes one raw JSON-RPC 2.0 message safely (thread-safe and
// panic-recovering). It returns (nil, false) for notifications without an id.
func (s *Server) HandleMessage(raw []byte) (respBytes []byte, hasResponse bool) {
	var reqID json.RawMessage = json.RawMessage("null")
	defer func() {
		if r := recover(); r != nil {
			respBytes = mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeInternalError, Message: fmt.Sprintf("internal error: %v", r)},
			})
			hasResponse = true
		}
	}()

	var req RPCRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &RPCError{Code: CodeParseError, Message: "parse error: " + err.Error()},
		}), true
	}
	isNotification := len(req.ID) == 0 && strings.HasPrefix(req.Method, "notifications/")
	reqID = normalizeID(req.ID)
	if req.JSONRPC != "2.0" || req.Method == "" {
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Error:   &RPCError{Code: CodeInvalidRequest, Message: "invalid JSON-RPC 2.0 request"},
		}), true
	}
	if isNotification {
		if req.Method == "notifications/initialized" {
			s.mu.Lock()
			s.initialized = true
			s.mu.Unlock()
		}
		return nil, false
	}

	switch req.Method {
	case "initialize":
		s.mu.Lock()
		s.initialized = true
		s.mu.Unlock()
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result: map[string]any{
				"protocolVersion": ProtocolVersion,
				"capabilities": map[string]any{
					"tools":     map[string]bool{"listChanged": false},
					"resources": map[string]bool{"listChanged": false, "subscribe": false},
					"prompts":   map[string]bool{"listChanged": false},
				},
				"serverInfo": map[string]string{
					"name":    s.opts.Name,
					"version": s.opts.Version,
				},
				"instructions": "Kuda (δ&) compiler, verification, and Plan 9 capability tools. Before authoring Kuda code, call kuda_api (topic=\"sugar\", \"syntax\", \"fmt\", or module=\"std.*\"|\"x.*\") or read kuda://api/sugar and kuda://api/fmt so you use modern Kuda 0.13.0 idioms (receiver methods, guard, ?T/??, grouped import/const, \"\"\"...\"\"\" strings, Go-style capitalization exports). Format .kd/.kdm files with kuda_fmt (write=true) or CLI `kuda fmt` (defaults to `.` in-place).",
			},
		}), true

	case "notifications/initialized":
		// Handle even if a client omitted notification semantics.
		return nil, false

	case "ping":
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result:  map[string]any{},
		}), true

	case "tools/list":
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result:  map[string]any{"tools": s.Tools()},
		}), true

	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeInvalidParams, Message: "invalid tools/call params: expected non-empty name"},
			}), true
		}
		handler, ok := s.handlers[params.Name]
		if !ok {
			return mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeMethodNotFound, Message: "unknown tool: " + params.Name},
			}), true
		}
		res := handler(params.Arguments)
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result:  res,
		}), true

	case "resources/list":
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result:  map[string]any{"resources": s.listResources()},
		}), true

	case "resources/read":
		var params struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.URI == "" {
			return mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeInvalidParams, Message: "invalid resources/read params: expected uri"},
			}), true
		}
		rc, err := s.readResource(params.URI)
		if err != nil {
			return mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeResourceNotFnd, Message: err.Error()},
			}), true
		}
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result:  map[string]any{"contents": []ResourceContent{rc}},
		}), true

	case "prompts/list":
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result:  map[string]any{"prompts": listPrompts()},
		}), true

	case "prompts/get":
		var params struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
			return mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeInvalidParams, Message: "invalid prompts/get params: expected name"},
			}), true
		}
		desc, msgs, err := getPrompt(params.Name, params.Arguments)
		if err != nil {
			return mustMarshal(RPCResponse{
				JSONRPC: "2.0",
				ID:      reqID,
				Error:   &RPCError{Code: CodeInvalidParams, Message: err.Error()},
			}), true
		}
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Result: map[string]any{
				"description": desc,
				"messages":    msgs,
			},
		}), true

	default:
		if len(req.ID) == 0 {
			return nil, false
		}
		return mustMarshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      reqID,
			Error:   &RPCError{Code: CodeMethodNotFound, Message: "method not found: " + req.Method},
		}), true
	}
}
