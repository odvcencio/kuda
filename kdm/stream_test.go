package kdm_test

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/pkg"
)

func TestStreamComponentChunkedZeroAlloc(t *testing.T) {
	const pageKDM = `package views
struct Row { id: i64, label: str, }
@stream component Report(rows: []Row, note: str) {
  <section class="rep"><h1>{note}</h1><ul>@for (row in rows) key={row.id} {<li>{row.id}:{row.label}</li>}</ul></section>
}
component StaticCard(title: str) {
  <div class="card">{title}</div>
}
`
	const extraKDM = `package views
@stream component Sidebar(heading: str) {
  <aside><h2>{heading}</h2></aside>
}
`
	// Verify @stream survives kdm.Format round-trip.
	file, diags := kdm.Parse("report.kdm", []byte(pageKDM))
	if len(diags) != 0 {
		t.Fatalf("parse diags: %s", kdm.RenderDiagnostics(diags))
	}
	if !file.Components[0].Stream {
		t.Fatal("expected Report.Stream == true")
	}
	if file.Components[1].Stream {
		t.Fatal("expected StaticCard.Stream == false")
	}
	formattedBytes, err := kdm.FormatKDM([]byte(pageKDM))
	if err != nil {
		t.Fatalf("FormatKDM: %v", err)
	}
	formatted := string(formattedBytes)
	if !strings.Contains(formatted, "@stream component Report") {
		t.Fatalf("format dropped @stream:\n%s", formatted)
	}

	// Verify emitted Kuda keeps /net:rw strictly opt-in on StreamReport only.
	reportKD, err := kdm.EmitKD("report.kdm", []byte(pageKDM))
	if err != nil {
		t.Fatal(err)
	}
	s := string(reportKD)
	if !strings.Contains(s, "func StreamReport(") || !strings.Contains(s, "uses /net:rw") {
		t.Fatalf("missing StreamReport:\n%s", s)
	}
	if strings.Contains(s, "func StreamStaticCard(") {
		t.Fatalf("non-streaming component unexpectedly emitted StreamStaticCard:\n%s", s)
	}
	if strings.Contains(s, "func RenderStaticCard(mut kdOut: []mut u8, kdCSRF: []u8, kdSlot: []u8, prop_title: str) -> usize uses") {
		t.Fatalf("RenderStaticCard gained unwanted uses clause:\n%s", s)
	}

	// Two @stream .kdm files in the same package must not collide on helpers.
	if _, err := kdm.EmitKD("sidebar.kdm", []byte(extraKDM)); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "report.kdm"), []byte(pageKDM), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sidebar.kdm"), []byte(extraKDM), 0o600); err != nil {
		t.Fatal(err)
	}

	// Start loopback TCP listener to capture chunked HTTP/1.1 output from StreamReport.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var received bytes.Buffer
	done := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		_, err = io.Copy(&received, conn)
		done <- err
	}()

	// Emit > 32 KiB (1200 rows × ~35 bytes ≈ 42 KiB) through StreamReport.
	mainKD := `pkg views
func main() -> i32 uses /net:rw {
    let conn = net.dial("` + ln.Addr().String() + `")
    if conn.err != 0 { return 1 }
    defer net.close(conn.val)
    var rows: [1200]Row
    for i in 0..1200 {
        rows[i] = Row.{id: i as i64, label: "a<b>&\"c'd-0123456789"}
    }
    if !StreamReport(conn.val, b"", b"", rows[..], "<Report & Stream>") { return 2 }
    // Verify error latching with invalid fd.
    if StreamSidebar(-1, b"", b"", "fail") { return 3 }
    return 0
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.kd"), []byte(mainKD), 0o600); err != nil {
		t.Fatal(err)
	}

	mod, _, err := pkg.CompilePackage(dir, pkg.Options{Target: ir.TargetC23, PtrSize: 8, DisableCache: true})
	if err != nil {
		t.Fatalf("CompilePackage: %v\n%s", err, reportKD)
	}
	if _, err := c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	res, err := c23.Run(t.Context(), mod, c23.BuildOptions{
		NoCache:    true,
		OutputPath: filepath.Join(dir, "stream_test"),
	})
	if err != nil {
		t.Fatalf("c23.Run: %v", err)
	}
	if res.ExitCode != 0 || !res.Build.AllZeroAlloc {
		t.Fatalf("exit=%d zero_alloc=%v", res.ExitCode, res.Build.AllZeroAlloc)
	}
	if err := <-done; err != nil {
		t.Fatalf("accept/copy: %v", err)
	}

	rawWire := received.String()
	// Confirm wire framing actually used HTTP/1.1 chunked encoding (multiple chunks + terminator).
	if !strings.HasPrefix(rawWire, "800\r\n") {
		t.Fatalf("expected initial 2 KiB (0x800) chunk header, got prefix %q", rawWire[:min(len(rawWire), 32)])
	}
	if !strings.HasSuffix(rawWire, "0\r\n\r\n") {
		t.Fatalf("missing chunked terminator 0\\r\\n\\r\\n")
	}

	// Decode chunked body using net/http to verify exact framing validity.
	rawHTTP := "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n" + rawWire
	resp, err := http.ReadResponse(bufio.NewReader(strings.NewReader(rawHTTP)), nil)
	if err != nil {
		t.Fatalf("http.ReadResponse: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll chunked body: %v", err)
	}
	if len(body) <= 32*1024 {
		t.Fatalf("expected > 32 KiB streamed HTML, got %d B", len(body))
	}
	var want strings.Builder
	want.WriteString(`<section class="rep"><h1>&lt;Report &amp; Stream&gt;</h1><ul>`)
	for i := range 1200 {
		want.WriteString("<li>")
		want.WriteString(strconv.Itoa(i))
		want.WriteString(":a&lt;b&gt;&amp;&quot;c&#39;d-0123456789</li>")
	}
	want.WriteString(`</ul></section>`)
	if string(body) != want.String() {
		t.Fatalf("decoded body mismatch: got %d B, want %d B\ngot head:  %q\nwant head: %q\ngot tail:  %q\nwant tail: %q",
			len(body), want.Len(),
			body[:min(len(body), 120)], want.String()[:120],
			body[max(0, len(body)-120):], want.String()[want.Len()-120:])
	}
}
