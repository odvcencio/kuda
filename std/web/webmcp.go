package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"

	"github.com/odvcencio/kuda/ir"
)

// WebMCPManifest is served at /webmcp.json for agent-native discovery.
type WebMCPManifest struct {
	Version string              `json:"version"`
	Name    string              `json:"name"`
	Tools   []WebMCPToolSummary `json:"tools"`
}

// WebMCPToolSummary describes one tool and its explicit Plan 9 capability rows.
type WebMCPToolSummary struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema,omitempty"`
	Capabilities []string        `json:"capabilities,omitempty"`
}

// WebMCPTool registers an agent-callable tool guarded by Plan 9 capability checks.
type WebMCPTool struct {
	Name         string
	Description  string
	InputSchema  json.RawMessage
	Capabilities []ir.UsesRow
	Handler      func(args json.RawMessage) (any, error)
}

// WebMCPRegistry manages agent-native WebMCP tools, manifest generation, and JSON-RPC 2.0 dispatch.
type WebMCPRegistry struct {
	name    string
	version string
	tools   map[string]WebMCPTool
	granted []ir.UsesRow
	hasCaps bool
}

// NewWebMCPRegistry constructs a registry with optional granted Plan 9 capabilities.
func NewWebMCPRegistry(name, version string, grantedCaps ...ir.UsesRow) *WebMCPRegistry {
	if name == "" {
		name = "kuda-web-app"
	}
	if version == "" {
		version = "1.0.0"
	}
	reg := &WebMCPRegistry{
		name:    name,
		version: version,
		tools:   make(map[string]WebMCPTool),
	}
	if len(grantedCaps) > 0 {
		reg.granted = append([]ir.UsesRow(nil), grantedCaps...)
		reg.hasCaps = true
	}
	return reg
}

// SetGrantedCaps configures the active namespace's Plan 9 capability allowlist.
func (reg *WebMCPRegistry) SetGrantedCaps(caps []ir.UsesRow) {
	reg.granted = append([]ir.UsesRow(nil), caps...)
	reg.hasCaps = true
}

// Register adds a typed tool to the WebMCP registry.
func (reg *WebMCPRegistry) Register(tool WebMCPTool) error {
	if tool.Name == "" || tool.Handler == nil {
		return fmt.Errorf("web: WebMCPTool requires non-empty Name and Handler")
	}
	reg.tools[tool.Name] = tool
	return nil
}

// Manifest builds the deterministic /webmcp.json discovery payload.
func (reg *WebMCPRegistry) Manifest() WebMCPManifest {
	names := make([]string, 0, len(reg.tools))
	for k := range reg.tools {
		names = append(names, k)
	}
	sort.Strings(names)

	tools := make([]WebMCPToolSummary, 0, len(names))
	for _, nm := range names {
		t := reg.tools[nm]
		var caps []string
		for _, u := range t.Capabilities {
			caps = append(caps, u.String())
		}
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		tools = append(tools, WebMCPToolSummary{
			Name:         t.Name,
			Description:  t.Description,
			InputSchema:  schema,
			Capabilities: caps,
		})
	}
	return WebMCPManifest{
		Version: reg.version,
		Name:    reg.name,
		Tools:   tools,
	}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type callToolParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// HandleJSONRPC dispatches initialize, tools/list, and tools/call over JSON-RPC 2.0,
// failing closed with -32001 when a tool requires an ungranted Plan 9 capability.
func (reg *WebMCPRegistry) HandleJSONRPC(raw []byte) []byte {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return mustMarshalRPC(rpcResponse{
			JSONRPC: "2.0",
			ID:      json.RawMessage("null"),
			Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
		})
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return mustMarshalRPC(rpcResponse{
			JSONRPC: "2.0",
			ID:      defaultID(req.ID),
			Error:   &rpcError{Code: -32600, Message: "invalid JSON-RPC 2.0 request"},
		})
	}
	id := defaultID(req.ID)
	switch req.Method {
	case "initialize":
		return mustMarshalRPC(rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"protocolVersion": "2025-03-26",
				"serverInfo":      map[string]string{"name": reg.name, "version": reg.version},
				"capabilities":    map[string]any{"tools": map[string]bool{"listChanged": false}},
			},
		})
	case "tools/list":
		return mustMarshalRPC(rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result:  map[string]any{"tools": reg.Manifest().Tools},
		})
	case "tools/call":
		var p callToolParams
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return mustMarshalRPC(rpcResponse{
				JSONRPC: "2.0",
				ID:      id,
				Error:   &rpcError{Code: -32602, Message: "invalid tools/call params"},
			})
		}
		tool, ok := reg.tools[p.Name]
		if !ok {
			return mustMarshalRPC(rpcResponse{
				JSONRPC: "2.0",
				ID:      id,
				Error:   &rpcError{Code: -32601, Message: "unknown tool: " + p.Name},
			})
		}
		if reg.hasCaps {
			for _, need := range tool.Capabilities {
				if !ir.UsesSubsumes(reg.granted, need) {
					return mustMarshalRPC(rpcResponse{
						JSONRPC: "2.0",
						ID:      id,
						Error:   &rpcError{Code: -32001, Message: fmt.Sprintf("capability denied: tool %q requires %s", p.Name, need.String())},
					})
				}
			}
		}
		res, err := tool.Handler(p.Arguments)
		if err != nil {
			return mustMarshalRPC(rpcResponse{
				JSONRPC: "2.0",
				ID:      id,
				Error:   &rpcError{Code: -32000, Message: err.Error()},
			})
		}
		return mustMarshalRPC(rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result:  map[string]any{"content": res},
		})
	default:
		return mustMarshalRPC(rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		})
	}
}

// MountWebMCP wires GET /webmcp.json and POST /webmcp onto r.
func (r *Router) MountWebMCP(reg *WebMCPRegistry) {
	if !reg.hasCaps && len(r.caps) > 0 {
		reg.SetGrantedCaps(r.caps)
	}
	r.GET("/webmcp.json", func(_ *Request, resp *Response) error {
		return resp.WriteJSON(http.StatusOK, reg.Manifest())
	})
	r.POST("/webmcp", func(req *Request, resp *Response) error {
		out := reg.HandleJSONRPC(req.Body)
		resp.Headers.Set("Content-Type", "application/json; charset=utf-8")
		resp.Status = http.StatusOK
		_, err := resp.Write(out)
		return err
	})
}

func defaultID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func mustMarshalRPC(r rpcResponse) []byte {
	b, _ := json.Marshal(r)
	return b
}
