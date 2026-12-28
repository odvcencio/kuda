package kudac

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/lsp"
)

// Keep blocking reads and short writes in the transport. Each executable
// loads the same raw grammar once, before accepting any messages.
const serverMain = `
#include <fcntl.h>
#include <unistd.h>
int main(int argc, char **argv) {
    static uint8_t grammar[524288], chunk[4096], output[131072];
    if (argc != 2) return 2;
    int fd = open(argv[1], O_RDONLY);
    if (fd < 0) return 3;
    size_t size = 0;
    ssize_t n;
    while ((n = read(fd, grammar + size, sizeof grammar - size)) > 0) size += n;
    close(fd);
    kd_slice_u8 blob = {grammar, size};
    if (n < 0 || kudac_gtsv3_load(blob)) return 4;
`

const serverWrite = `
        for (size_t sent = 0; sent < len;) {
            ssize_t k = write(1, output + sent, len - sent);
            if (k <= 0) return 5;
            sent += k;
        }
`

const lspTransport = serverMain + `
    kudac_lsp_init();
    while ((n = read(0, chunk, sizeof chunk)) > 0) {
        kudac_lsp_feed(blob, (kd_slice_u8){chunk, (size_t)n});
        size_t len = kudac_lsp_out_len();
        for (size_t i = 0; i < len; i++) output[i] = kudac_lsp_out_byte(i);
` + serverWrite + `
        kudac_lsp_clear_out();
        if (kudac_lsp_should_exit()) return kudac_lsp_exit_code();
    }
    return n < 0 ? 6 : kudac_lsp_exit_code();
}
`

const mcpTransport = serverMain + `
    static uint8_t line[65536];
    size_t used = 0;
    bool oversized = false;
    kudac_mcp_init();
    while ((n = read(0, chunk, sizeof chunk)) > 0) {
        for (ssize_t j = 0; j < n; j++) {
            if (chunk[j] != 10) {
                if (used == sizeof line) oversized = true;
                else line[used++] = chunk[j];
                continue;
            }
            size_t len = oversized
                ? kudac_mcp_handle_oversized((kd_slice_u8){line, 0})
                : kudac_mcp_handle_line(blob, (kd_slice_u8){line, used});
            used = 0;
            oversized = false;
            for (size_t i = 0; i < len; i++) output[i] = kudac_mcp_out_byte(i);
` + serverWrite + `
        }
    }
    return n < 0 ? 6 : 0;
}
`

func buildServer(t *testing.T, name, transport string) string {
	t.Helper()
	parts := []string{"gtsv3", "ast", "sema", "lint", "fmt"}
	if name == "mcp" {
		parts = append(parts, "verify")
	}
	var lib strings.Builder
	for i, part := range append(parts, name) {
		b, err := os.ReadFile(part + ".kd")
		if err != nil {
			t.Fatal(err)
		}
		body := string(b)
		if i > 0 {
			body = strings.Replace(body, "pkg kudac\n", "", 1)
		}
		lib.WriteString(body + "\n")
	}
	src := []byte(lib.String())
	file := "kudac_" + name + ".kd"
	report, err := lint.LintKDSource(file, src, lint.Options{Strict: true, CheckArchInvariants: true})
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed || report.Errors != 0 || report.Warnings != 0 {
		t.Fatalf("strict lint: %+v", report.Findings)
	}
	mod, diags, err := frontend.Compile(file, src)
	if err != nil || len(diags) != 0 {
		t.Fatalf("compile: %v\n%s", err, frontend.RenderDiagnostics(src, diags))
	}
	code, err := c23.Emit(mod, c23.Options{EmitMainWrapper: false, EnableDCE: false})
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"kd_fs_", "kd_memfs", "kd_io_"} {
		if strings.Contains(code.Source, marker) {
			t.Fatalf("unexpected runtime %s", marker)
		}
	}
	bin := filepath.Join(t.TempDir(), "kudac_"+name)
	strict := true
	build, err := c23.BuildCSource(t.Context(), code.Source+transport, c23.BuildOptions{
		OutputPath: bin, OptLevel: "-O3", NoCache: true, WarningsAsErrors: &strict,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !build.AllZeroAlloc || len(build.Diagnostics) > 0 {
		t.Fatalf("zero alloc=%v diagnostics=%v", build.AllZeroAlloc, build.Diagnostics)
	}
	byName := buildSyscallMapFromFacts(build.Facts)
	// Check every surviving library function. Optimized helpers that inline
	// into their callers are covered by the caller's transitive facts.
	pure := 0
	for _, f := range build.Facts {
		if f.Allocates != nil {
			t.Fatalf("%s allocates: %+v", f.Name, f.Allocates)
		}
		if strings.HasPrefix(f.Name, "kudac_") {
			assertPurePassNoAmbientSyscalls(t, f.Name, f.Syscall, byName)
			pure++
		}
	}
	if pure == 0 {
		t.Fatal("missing library facts")
	}
	t.Logf("ELF=%d bytes zero-alloc=%d pure=%d", build.BinarySize, len(build.Facts), pure)
	// Also audit the unchanged library without inlining. This compile-only
	// entry point references every public API, including unused accessors.
	var audit strings.Builder
	audit.WriteString("int main(void) {\n")
	for _, f := range mod.Funcs {
		if !strings.HasPrefix(f.Name, "gtsv3_") && !strings.HasPrefix(f.Name, "ast_") &&
			!strings.HasPrefix(f.Name, "sema_") && !strings.HasPrefix(f.Name, "lint_") &&
			!strings.HasPrefix(f.Name, "fmt_") && !strings.HasPrefix(f.Name, "verify_") &&
			!strings.HasPrefix(f.Name, "asi_") && !strings.HasPrefix(f.Name, "lsp_") &&
			!strings.HasPrefix(f.Name, "mcp_") {
			continue
		}
		args := make([]string, len(f.Params))
		for i, param := range f.Params {
			args[i] = "0"
			if param.Type.Kind == ir.TypeSlice {
				args[i] = "(kd_slice_u8){0}"
			} else if param.Type.Kind == ir.TypeStr {
				args[i] = "(kd_str_t){0}"
			} else if param.Type.Kind == ir.TypeStruct {
				args[i] = "(kd_" + param.Type.Name + "){0}"
			}
		}
		fmt.Fprintf(&audit, "    %s(%s);\n", code.FuncNames[f.Name], strings.Join(args, ", "))
	}
	audit.WriteString("    return 0;\n}\n")
	all, err := c23.BuildCSource(t.Context(), code.Source+audit.String(), c23.BuildOptions{OutputPath: bin + "_audit", OptLevel: "-O0", NoCache: true, WarningsAsErrors: &strict})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all.Facts {
		if f.Allocates != nil {
			t.Fatalf("unoptimized %s allocates: %+v", f.Name, f.Allocates)
		}
	}
	if !all.AllZeroAlloc {
		t.Fatal("allocation in unoptimized library")
	}
	table := buildSyscallMapFromFacts(all.Facts)
	for _, symbol := range code.FuncNames {
		fact, ok := table[symbol]
		if !ok {
			t.Fatalf("missing facts for %s", symbol)
		}
		assertPurePassNoAmbientSyscalls(t, symbol, []byte(fact), table)
	}
	t.Logf("all %d library functions checked before inlining", len(code.FuncNames))
	return bin
}

func TestStage2PureKudaServers(t *testing.T) {
	lang, err := grammar.Language()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeGTSV3Raw(lang)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "kuda.gtsv3raw")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("LSP", func(t *testing.T) {
		bin := buildServer(t, "lsp", lspTransport)
		testLSP(t, startPipe(t, bin, path, true))
		early := startPipe(t, bin, path, true)
		early.notify("exit", nil)
		early.wait(1)
	})
	t.Run("MCP", func(t *testing.T) {
		testMCP(t, startPipe(t, buildServer(t, "mcp", mcpTransport), path, false))
	})
}

type rpcObject map[string]any

type serverPipe struct {
	t      *testing.T
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Reader
	framed bool
	seq    int
}

func startPipe(t *testing.T, bin, path string, framed bool) *serverPipe {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, bin, path)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	})
	return &serverPipe{t: t, cmd: cmd, input: in, output: bufio.NewReader(out), framed: framed}
}

func (p *serverPipe) wait(want int) {
	p.t.Helper()
	if !p.framed {
		p.input.Close()
	}
	err := p.cmd.Wait()
	if p.cmd.ProcessState.ExitCode() != want || (want == 0 && err != nil) {
		p.t.Fatalf("want exit %d, got %v", want, err)
	}
}

func (p *serverPipe) send(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.input, s); err != nil {
		p.t.Fatal(err)
	}
}

func (p *serverPipe) wire(s string) string {
	if p.framed {
		return fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(s), s)
	}
	return s + "\n"
}

func (p *serverPipe) request(method string, params any, id any) string {
	m := rpcObject{"jsonrpc": "2.0", "method": method, "params": params}
	if id != nil {
		m["id"] = id
	}
	b, err := json.Marshal(m)
	if err != nil {
		p.t.Fatal(err)
	}
	return string(b)
}

func (p *serverPipe) notify(method string, params any) {
	p.send(p.wire(p.request(method, params, nil)))
}

type serverResponse struct {
	JSONRPC string
	ID      json.RawMessage
	Result  json.RawMessage
	Error   *struct {
		Code    int
		Message string
	}
	Method string
	Params struct {
		URI         string
		Diagnostics []lsp.Diagnostic
	}
}

func decodeServer[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("decode %.500s: %v", b, err)
	}
	return v
}

func (p *serverPipe) read() serverResponse {
	p.t.Helper()
	line, err := p.output.ReadBytes('\n')
	if err != nil {
		p.t.Fatalf("reading reply: %v, %.200s", err, line)
	}
	if p.framed {
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(string(line), "Content-Length: "), "\r\n"))
		if err != nil || n <= 0 || n > 131072 {
			p.t.Fatalf("bad header %q", line)
		}
		if sep, err := p.output.ReadString('\n'); err != nil || sep != "\r\n" {
			p.t.Fatalf("bad separator %q: %v", sep, err)
		}
		line = make([]byte, n)
		if _, err := io.ReadFull(p.output, line); err != nil {
			p.t.Fatal(err)
		}
	}
	v := decodeServer[serverResponse](p.t, line)
	if v.JSONRPC != "2.0" {
		p.t.Fatalf("bad envelope %.500s", line)
	}
	return v
}

func (p *serverPipe) result(id string) json.RawMessage {
	p.t.Helper()
	v := p.read()
	if string(v.ID) != id || v.Error != nil || v.Result == nil {
		p.t.Fatalf("want result for %s, got id=%s error=%+v method=%s", id, v.ID, v.Error, v.Method)
	}
	return v.Result
}

func (p *serverPipe) call(method string, params any) json.RawMessage {
	p.t.Helper()
	p.seq++
	p.send(p.wire(p.request(method, params, p.seq)))
	return p.result(strconv.Itoa(p.seq))
}

func (p *serverPipe) reject(wire string, code int) {
	p.t.Helper()
	p.send(wire)
	v := p.read()
	if v.Error == nil || v.Error.Code != code || v.Error.Message == "" || v.Result != nil {
		p.t.Fatalf("expected error %d, got %+v result=%.100s", code, v.Error, v.Result)
	}
}

// Time warm, sequential round trips including transport, framing and response decoding.
func (p *serverPipe) measure(method string, params any) {
	p.t.Helper()
	wire := p.wire(p.request(method, params, 987))
	const runs = 50
	start := time.Now()
	for i := 0; i < runs; i++ {
		p.send(wire)
		p.result("987")
	}
	mean := time.Since(start) / runs
	p.t.Logf("%s mean over %d live RPCs = %.6f ms", method, runs, float64(mean)/float64(time.Millisecond))
	if mean >= 5*time.Millisecond {
		p.t.Fatalf("RPC latency %s", mean)
	}
}

const serverSource = `pkg sample

struct Pair {
    x: i32,
}

@budget(threads = 2)
func plus(x: i32) -> i32 uses /gpu:ro {
    return x + 1
}

func run() -> i32 uses /gpu:ro {
    return plus(7)
}
`

const serverMessy = `pkg sample
func   sum( x:i32,y:i32 )->i32{
return x+y
}
`

const serverLintBad = `pkg sample
func bad_gpu() -> i32 uses /gpu:rw {
    var i: i32 = 0
    while i < 4 {
        let _n: i32 = p9.write("/gpu/cmd", "draw")
        i = i + 1
    }
    return i
}
`

const serverBroken = "pkg bad\nfunc bad( -> i32 {\n"

// The source fits the input slabs but the encoded outline exceeds 128 KiB.
func largeOutline(n int) string {
	var src strings.Builder
	src.WriteString("pkg many\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&src, "const x%d: i32 = 0\n", i)
	}
	return src.String()
}

func serverNames(syms []lsp.DocumentSymbol) []string {
	var names []string
	for _, s := range syms {
		names = append(names, s.Name)
	}
	return names
}

func testLSP(t *testing.T, p *serverPipe) {
	init := p.wire(p.request("initialize", rpcObject{"capabilities": rpcObject{}}, "init"))
	p.send(init[:9])
	time.Sleep(2 * time.Millisecond)
	p.send(init[9 : len(init)-4])
	time.Sleep(2 * time.Millisecond)
	p.send(init[len(init)-4:])
	hello := decodeServer[struct {
		ServerInfo   struct{ Name, Version string }
		Capabilities struct {
			TextDocumentSync                                                  int
			DocumentSymbolProvider, HoverProvider, DocumentFormattingProvider bool
		}
	}](t, p.result(`"init"`))
	c := hello.Capabilities
	if hello.ServerInfo.Name != "kudac-lsp" || hello.ServerInfo.Version != "0.9.0-dev" || c.TextDocumentSync != 1 || !c.DocumentSymbolProvider || !c.HoverProvider || !c.DocumentFormattingProvider {
		t.Fatalf("initialize: %+v", hello)
	}
	p.notify("initialized", rpcObject{})

	uri := "file:///sample.kd"
	doc := rpcObject{"uri": uri}
	params := rpcObject{"textDocument": doc}
	open := p.request("textDocument/didOpen", rpcObject{"textDocument": rpcObject{"uri": uri, "languageId": "kuda", "version": 1, "text": serverSource}}, nil)
	diagnostics := func(code string) []lsp.Diagnostic {
		t.Helper()
		v := p.read()
		ds := v.Params.Diagnostics
		if v.Method != "textDocument/publishDiagnostics" || v.Params.URI != uri || ds == nil || v.ID != nil {
			t.Fatalf("unexpected notification %+v", v)
		}
		if code == "" && len(ds) != 0 {
			t.Fatalf("unexpected diagnostics %+v", ds)
		}
		if code != "" && (len(ds) == 0 || ds[0].Code != code || ds[0].Source != "kudac" || ds[0].Severity != 1 || ds[0].Message == "") {
			t.Fatalf("want %s, got %+v", code, ds)
		}
		return ds
	}
	version := 1
	change := func(src, code string) []lsp.Diagnostic {
		t.Helper()
		version++
		p.notify("textDocument/didChange", rpcObject{"textDocument": rpcObject{"uri": uri, "version": version}, "contentChanges": []rpcObject{{"text": src}}})
		return diagnostics(code)
	}
	const symbols = "textDocument/documentSymbol"
	query := p.request(symbols, params, 100)
	p.send(p.wire(open) + p.wire(query))
	diagnostics("")
	got := decodeServer[[]lsp.DocumentSymbol](t, p.result("100"))
	oracle, err := lsp.NewServer(nil, func(string, any) {})
	if err != nil {
		t.Fatal(err)
	}
	defer oracle.Close()
	oracle.HandleJSONRPC([]byte(open))
	res, ok := oracle.HandleJSONRPC([]byte(query))
	if !ok {
		t.Fatal("missing oracle reply")
	}
	want := decodeServer[[]lsp.DocumentSymbol](t, decodeServer[serverResponse](t, res).Result)
	t.Logf("document symbols: native=%v Go=%v", serverNames(got), serverNames(want))
	if !slices.Equal(serverNames(got), serverNames(want)) || len(got) != 3 || got[0].Kind != 23 || got[1].Kind != 12 ||
		got[1].SelectionRange != (lsp.Range{Start: lsp.Position{Line: 7, Character: 5}, End: lsp.Position{Line: 7, Character: 9}}) ||
		got[1].Range.Start.Line != 6 || got[1].Range.End.Line != 9 {
		t.Fatalf("outline %+v, oracle %+v", got, want)
	}
	for _, pos := range []lsp.Position{{Line: 7, Character: 6}, {Line: 12, Character: 12}} {
		b := p.call("textDocument/hover", rpcObject{"textDocument": doc, "position": pos})
		h := decodeServer[struct{ Contents struct{ Kind, Value string } }](t, b)
		if h.Contents.Kind != "markdown" || !strings.Contains(h.Contents.Value, "@budget(threads = 2)") || !strings.Contains(h.Contents.Value, "func plus(x: i32) -> i32 uses /gpu:ro") {
			t.Fatalf("hover at %v: %s", pos, b)
		}
	}
	if b := p.call("textDocument/hover", rpcObject{"textDocument": doc, "position": lsp.Position{Line: 1}}); string(b) != "null" {
		t.Fatalf("empty hover: %s", b)
	}
	p.measure(symbols, params)

	// Decode both BMP and supplementary scalars and map the UTF-8 bytes
	// before the name to UTF-16 columns. Keep the first document open.
	p.send(p.wire(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///\u00e9.kd","text":"pkg two\r\n/*\u03bb\ud83d\ude80*/ func mark() -> i32 {\r\n\treturn 2\r\n}\r\n"}}}`))
	other := p.read()
	if other.Method != "textDocument/publishDiagnostics" || other.Params.URI != "file:///é.kd" || len(other.Params.Diagnostics) != 0 {
		t.Fatalf("unicode open: %+v", other)
	}
	second := rpcObject{"textDocument": rpcObject{"uri": other.Params.URI}}
	outline := decodeServer[[]lsp.DocumentSymbol](t, p.call(symbols, second))
	if len(outline) != 1 || outline[0].SelectionRange.Start != (lsp.Position{Line: 1, Character: 13}) {
		t.Fatalf("unicode outline: %+v", outline)
	}
	second["position"] = lsp.Position{Line: 1, Character: 14}
	if b := p.call("textDocument/hover", second); !strings.Contains(string(b), "func mark") {
		t.Fatalf("unicode hover: %s", b)
	}
	if b := p.call(symbols, params); !strings.Contains(string(b), "plus") {
		t.Fatal("first document was overwritten")
	}
	change(largeOutline(800), "")
	p.reject(p.wire(query), -32602)
	change(serverMessy, "")
	format := func(src string) string {
		t.Helper()
		edits := decodeServer[[]struct {
			Range   lsp.Range
			NewText string
		}](t, p.call("textDocument/formatting", params))
		if len(edits) != 1 || edits[0].Range != (lsp.Range{End: lsp.Position{Line: strings.Count(src, "\n")}}) || !strings.Contains(edits[0].NewText, "func sum") {
			t.Fatalf("bad edits: %+v", edits)
		}
		return edits[0].NewText
	}
	formatted := format(serverMessy)
	change(formatted, "")
	if formatted == serverMessy || format(formatted) != formatted {
		t.Fatalf("unstable format %q", formatted)
	}
	diag := change(serverLintBad, "KD7001")[0]
	if diag.Range.Start != (lsp.Position{Line: 4, Character: 22}) {
		t.Fatalf("wrong lint range: %+v", diag)
	}
	change(serverBroken, "KD1001")
	if b := p.call("textDocument/formatting", params); string(b) != "[]" {
		t.Fatalf("bad source edits %s", b)
	}
	change(serverSource+"\nstruct Pair {\n    y: i32,\n}\n", "KD2001")
	change(strings.Repeat(" ", 32769), "KD1000")
	change(serverSource, "")
	p.reject("Content-Length: 42949672960\r\n\r\n", -32700)
	p.reject("Content-Length: 1\r\nContent-Length: 2\r\n\r\n", -32700)
	p.reject("Content-Length: NaN\r\n\r\n{}", -32700)
	p.reject(p.wire(`{"jsonrpc":"2.0","method":"exit",}`), -32700)
	p.reject(p.wire(strings.Repeat("x", 66000)), -32602)
	if after := decodeServer[[]lsp.DocumentSymbol](t, p.call(symbols, params)); !slices.Equal(serverNames(got), serverNames(after)) {
		t.Fatalf("lost document: %+v", after)
	}
	if b := p.call("shutdown", nil); string(b) != "null" {
		t.Fatalf("shutdown: %s", b)
	}
	p.notify("exit", nil)
	p.wait(0)
}

func testMCP(t *testing.T, p *serverPipe) {
	hello := decodeServer[struct {
		ServerInfo      struct{ Name, Version string }
		ProtocolVersion string
		Capabilities    struct{ Tools rpcObject }
	}](t, p.call("initialize", rpcObject{}))
	if hello.ServerInfo.Name != "kudac-mcp" || hello.ServerInfo.Version != "0.9.0-dev" || hello.ProtocolVersion != "2024-11-05" || hello.Capabilities.Tools == nil {
		t.Fatalf("initialize %+v", hello)
	}
	p.notify("notifications/initialized", rpcObject{})
	p.send(" \t\r\n\n")
	list := decodeServer[struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Type       string
				Properties map[string]struct{ Type string }
				Required   []string
			}
		}
	}](t, p.call("tools/list", rpcObject{}))
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
		s := tool.InputSchema
		if tool.Name == "kuda_api" {
			if s.Type != "object" || s.Properties["topic"].Type != "string" {
				t.Fatalf("invalid kuda_api schema %+v", tool)
			}
			continue
		}
		if s.Type != "object" || s.Properties["source"].Type != "string" || !slices.Equal(s.Required, []string{"source"}) {
			t.Fatalf("invalid schema %+v", tool)
		}
	}
	if !slices.Equal(names, []string{"kuda_check", "kuda_lint", "kuda_fmt", "kuda_verify", "kuda_symbols", "kuda_api"}) {
		t.Fatalf("tools: %v", names)
	}
	for _, topic := range []struct{ name, want string }{
		{"sugar", "guard"},
		{"fmt", "kuda fmt"},
	} {
		res := decodeServer[struct {
			IsError bool
			Content []struct{ Text string }
		}](t, p.call("tools/call", rpcObject{"name": "kuda_api", "arguments": rpcObject{"topic": topic.name}}))
		if res.IsError || len(res.Content) != 1 || !strings.Contains(res.Content[0].Text, topic.want) {
			t.Fatalf("kuda_api %s: %+v", topic.name, res)
		}
	}
	args := func(name, src string) rpcObject {
		return rpcObject{"name": name, "arguments": rpcObject{"source": src}}
	}
	tool := func(name, src string, fail bool) string {
		t.Helper()
		result := decodeServer[struct {
			Content []struct{ Type, Text string }
			IsError *bool
		}](t, p.call("tools/call", args(name, src)))
		if result.IsError == nil || *result.IsError != fail || len(result.Content) != 1 || result.Content[0].Type != "text" {
			t.Fatalf("%s expected error=%v, got %+v", name, fail, result)
		}
		return result.Content[0].Text
	}
	summary := func(name, src string, fail bool) rpcObject {
		t.Helper()
		got := decodeServer[rpcObject](t, []byte(tool(name, src, fail)))
		if got["ok"] != !fail {
			t.Fatalf("%s: %+v", name, got)
		}
		return got
	}
	good := summary("kuda_check", serverSource, false)
	if good["parse_ok"] != true || good["ast_ok"] != true || good["sema_ok"] != true || good["errors"] != float64(0) || len(good["diagnostics"].([]any)) != 0 {
		t.Fatal(good)
	}
	bad := summary("kuda_check", serverBroken, true)
	if bad["parse_ok"] != false || bad["errors"] != float64(1) || len(bad["diagnostics"].([]any)) == 0 {
		t.Fatal(bad)
	}
	duplicate := summary("kuda_check", serverSource+"\nstruct Pair {\n    x: i32,\n}\n", true)
	if duplicate["parse_ok"] != true || duplicate["sema_ok"] != false || duplicate["diagnostics"].([]any)[0].(map[string]any)["code"] != "KD2001" {
		t.Fatal(duplicate)
	}
	clean := summary("kuda_lint", serverSource, false)
	if clean["finding_count"] != float64(0) || clean["overflow"] != false {
		t.Fatal(clean)
	}
	dirty := summary("kuda_lint", serverLintBad, true)
	if dirty["kd7001_count"] != float64(1) || dirty["finding_count"] != float64(1) {
		t.Fatal(dirty)
	}
	issue := dirty["findings"].([]any)[0].(map[string]any)
	if issue["code"] != "KD7001" || issue["line"] != float64(5) || issue["offset"] != float64(strings.Index(serverLintBad, "p9.write")) {
		t.Fatal(issue)
	}
	formatted := tool("kuda_fmt", serverMessy, false)
	if formatted == serverMessy || !strings.Contains(formatted, "func sum") || tool("kuda_fmt", formatted, false) != formatted {
		t.Fatalf("unstable format %q", formatted)
	}
	summary("kuda_check", formatted, false)
	tool("kuda_fmt", serverBroken, true)
	pqc, err := os.ReadFile("../stdlib/pqc.kd")
	if err != nil {
		t.Fatal(err)
	}
	verified := summary("kuda_verify", string(pqc), false)
	t.Logf("stdlib/pqc.kd: %v", verified)
	if verified["ct_checked"].(float64) <= 0 || verified["kd4401_count"] != float64(0) || verified["count"] != float64(0) || verified["overflow"] != false {
		t.Fatal(verified)
	}
	negative := summary("kuda_verify", `pkg sample
@constant_time
func branch(secret: i32) -> i32 {
    if secret > 0 {
        return 1
    }
    return 0
}
`, true)
	if negative["kd4401_count"].(float64) <= 0 || len(negative["violations"].([]any)) == 0 {
		t.Fatal(negative)
	}
	syms := summary("kuda_symbols", serverSource, false)
	if syms["count"] != float64(3) || len(syms["symbols"].([]any)) != 3 {
		t.Fatal(syms)
	}
	for i, name := range []string{"Pair", "plus", "run"} {
		s := syms["symbols"].([]any)[i].(map[string]any)
		if s["name"] != name || !strings.Contains(serverSource[int(s["start"].(float64)):int(s["end"].(float64))], name) {
			t.Fatal(s)
		}
	}
	for _, name := range []string{"kuda_symbols", "kuda_verify", "kuda_lint"} {
		bad := summary(name, serverBroken, true)
		for _, key := range []string{"count", "finding_count", "ct_checked"} {
			if n, ok := bad[key]; ok && n != float64(0) {
				t.Fatalf("%s leaked old results: %v", name, bad)
			}
		}
	}
	p.send(p.wire(`{"jsonrpc":"2.0","id":null,"method":"tools/list"}`))
	p.result("null")
	p.send(p.wire(`{"jsonrpc":"2.0","id":"\u0041\u03bb\ud83d\ude80\\\"","method":"tools/list"}`))
	p.result(`"Aλ🚀\\\""`)
	p.reject(p.wire(`{"jsonrpc":"2.0","id":"\ud800","method":"tools/list"}`), -32700)
	p.reject(p.wire(p.request("tools/call", args("kuda_symbols", largeOutline(2200)), 11)), -32602)
	p.reject(p.wire(p.request("tools/call", args("unknown", ""), 12)), -32601)
	p.reject(p.wire(p.request("tools/call", rpcObject{"name": "kuda_fmt"}, 13)), -32602)
	p.reject(p.wire(p.request("tools/call", args("kuda_check", strings.Repeat("x", 49153)), 14)), -32602)
	p.reject(p.wire(p.request("tools/call", args("kuda_check", strings.Repeat("x", 66000)), 15)), -32602)
	summary("kuda_check", serverSource, false)
	p.measure("tools/call", args("kuda_check", serverSource))
	p.wait(0)
}
