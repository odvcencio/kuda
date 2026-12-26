// Package mcp implements Kuda (δ&)'s zero-dependency Model Context Protocol
// (MCP 2025-03-26) JSON-RPC 2.0 server over stdio, exposing compiler checking,
// multi-target building, testing, Acid inspection, formal verification,
// Arbiter DSL tooling, legacy COBOL/Fortran porting, formatting, stdlib
// resources, and diagnostic documentation to coding agents.
package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

const (
	// ProtocolVersion is the MCP specification revision implemented by this server.
	ProtocolVersion = "2025-03-26"

	// Standard JSON-RPC 2.0 & MCP error codes.
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeResourceNotFnd = -32002
)

// Framing identifies how JSON-RPC messages are delimited on the stdio stream.
type Framing uint8

const (
	FramingNewline       Framing = iota // Standard MCP newline-delimited JSON-RPC.
	FramingContentLength                // LSP-style Content-Length header framing.
)

// RPCRequest is a JSON-RPC 2.0 request or notification envelope.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCResponse is a JSON-RPC 2.0 response envelope.
type RPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError carries a structured JSON-RPC error code and message.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// ToolDef describes one MCP tool with its JSON Schema input specification.
type ToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ContentBlock represents one content item returned by tools/call or prompts/get.
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolCallResult is the MCP tools/call result envelope.
type ToolCallResult struct {
	Content []ContentBlock `json:"content"`
	IsError bool           `json:"isError,omitempty"`
}

// ResourceDef describes one MCP resource exposed by resources/list.
type ResourceDef struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// ResourceContent is one entry returned by resources/read.
type ResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType,omitempty"`
	Text     string `json:"text"`
}

// PromptArg describes a template parameter on an MCP prompt.
type PromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// PromptDef describes one MCP prompt exposed by prompts/list.
type PromptDef struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Arguments   []PromptArg `json:"arguments,omitempty"`
}

// PromptMessage is one role-tagged message returned by prompts/get.
type PromptMessage struct {
	Role    string       `json:"role"`
	Content ContentBlock `json:"content"`
}

// readFrame reads one JSON-RPC message from br, auto-detecting newline-delimited
// JSON vs LSP Content-Length header framing per message.
func readFrame(br *bufio.Reader) ([]byte, Framing, error) {
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			if err == io.EOF && len(strings.TrimSpace(line)) > 0 {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
					return []byte(trimmed), FramingNewline, nil
				}
			}
			return nil, FramingNewline, err
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(trimmed), "content-length:") {
			val := strings.TrimSpace(trimmed[len("content-length:"):])
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return nil, FramingContentLength, fmt.Errorf("mcp: invalid Content-Length %q", val)
			}
			if n > 32<<20 {
				return nil, FramingContentLength, fmt.Errorf("mcp: Content-Length %d exceeds 32 MiB limit", n)
			}
			// Drain remaining headers until blank line.
			for {
				hdr, err := br.ReadString('\n')
				if err != nil {
					return nil, FramingContentLength, err
				}
				if strings.TrimSpace(hdr) == "" {
					break
				}
			}
			body := make([]byte, n)
			if _, err := io.ReadFull(br, body); err != nil {
				return nil, FramingContentLength, err
			}
			return body, FramingContentLength, nil
		}
		return []byte(trimmed), FramingNewline, nil
	}
}

// writeFrame serializes a JSON-RPC payload using the selected framing.
func writeFrame(w io.Writer, payload []byte, framing Framing) error {
	if framing == FramingContentLength {
		if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(payload)); err != nil {
			return err
		}
		_, err := w.Write(payload)
		return err
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	_, err := w.Write([]byte("\n"))
	return err
}

func jsonTextResult(v any, isErr bool) ToolCallResult {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		b = []byte(fmt.Sprintf(`{"error":%q}`, err.Error()))
		isErr = true
	}
	return ToolCallResult{
		Content: []ContentBlock{{Type: "text", Text: string(b)}},
		IsError: isErr,
	}
}

func errorToolResult(msg string) ToolCallResult {
	return jsonTextResult(map[string]string{"error": msg}, true)
}

func normalizeID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte(`{"jsonrpc":"2.0","id":null,"error":{"code":-32603,"message":"marshal failure"}}`)
	}
	return b
}
