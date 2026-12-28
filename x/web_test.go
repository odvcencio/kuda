package x_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

func TestWebPrimitives(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.kd"), []byte(webVectors), 0600); err != nil {
		t.Fatal(err)
	}
	if _, checkResult, err := check.CheckPath(dir); err != nil || len(checkResult.Diagnostics) > 0 {
		t.Fatalf("web driver check failed: %v, %+v", err, checkResult)
	}
	for _, target := range []ir.Target{ir.TargetC23, ir.TargetWasm32} {
		t.Run(target.String(), func(t *testing.T) {
			ptr := uint32(8)
			if target == ir.TargetWasm32 {
				ptr = 4
			}
			mod, _, err := pkg.CompilePackage(dir, pkg.Options{DisableCache: true, Target: target, PtrSize: ptr})
			if err != nil {
				t.Fatal(err)
			}
			ir.OptimizeModule(mod)
			if target == ir.TargetC23 {
				if _, err := c23.FindFTLC(); err != nil {
					t.Skip(err)
				}
				run, err := c23.Run(t.Context(), mod, c23.BuildOptions{OutputPath: filepath.Join(dir, "web"), NoCache: true})
				if err != nil {
					t.Fatal(err)
				}
				if run.ExitCode != 0 || !run.Build.AllZeroAlloc {
					t.Fatalf("vector %d, zero alloc %t", run.ExitCode, run.Build.AllZeroAlloc)
				}
				return
			}
			wasm, err := wasm32.Emit(mod)
			if err != nil {
				t.Fatal(err)
			}
			module := filepath.Join(dir, "web.wasm")
			if err := os.WriteFile(module, wasm, 0600); err != nil {
				t.Fatal(err)
			}
			node, err := exec.LookPath("node")
			if err != nil {
				t.Skip(err)
			}
			const script = `
const mod = new WebAssembly.Module(require('fs').readFileSync(process.argv[1]));
if (WebAssembly.Module.imports(mod).length) throw Error("unexpected host imports");
const x = new WebAssembly.Instance(mod, {}).exports;
for (let i=0; i<2; i++) {
  const rc = x.Proof();
  if (rc) throw Error("vector " + rc);
}
x.memory.grow(4);
const slice = (p,n) => BigInt(n)<<32n | BigInt(p);
if (x.Large(slice(131072,65550),slice(262144,65536))) throw Error("64-bit frame");
const n = x.Patch(slice(131072,128));
process.stdout.write(Buffer.from(x.memory.buffer,131072,n));`
			got, err := exec.Command(node, "-e", script, module).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, got)
			}
			var body []byte
			put := func(s string) {
				body = binary.LittleEndian.AppendUint32(body, uint32(len(s)))
				body = append(body, s...)
			}
			put("app")
			body = binary.LittleEndian.AppendUint32(body, 1)
			body = append(body, 0) // SetText
			put("")
			put("")
			put("Hello")
			put("")
			body = binary.LittleEndian.AppendUint32(body, 0)
			want := make([]byte, 24+len(body))
			binary.LittleEndian.PutUint32(want[0:], 0x4d585347)
			binary.LittleEndian.PutUint32(want[4:], 0x00030001)
			binary.LittleEndian.PutUint32(want[8:], 42)
			binary.LittleEndian.PutUint32(want[12:], uint32(len(body)))
			binary.LittleEndian.PutUint32(want[20:], 1)
			copy(want[24:], body)
			if !bytes.Equal(got, want) {
				t.Fatalf("GSXM: got %x want %x", got, want)
			}
		})
	}
}

// Exercise the embedded package graph on both targets. The exit status
// identifies the first failing vector.
const webVectors = `pkg driver
import std.crypto
import std.text
import x.web

func Proof() -> i32 {
    var probe: [3]u8
    probe[2] = 42
    let view = probe.as_bytes()
    if view.len != 3 || view[2] != 42 {return 51}
    var buf: [768]u8
    var dst: [256]u8
    var sha: crypto.Sha1Digest
    var st: crypto.Sha1State
    crypto.Sha1Init(&mut st)
    crypto.Sha1Update(&mut st,b"abcdbcdecdefdefgefghfghighijhijk")
    crypto.Sha1Update(&mut st,b"ijkljklmklmnlmnomnopnopq")
    crypto.Sha1Final(&mut st,&mut sha)
    if !crypto.ConstTimeEq(sha.bytes[..],b"\x84\x98\x3e\x44\x1c\x3b\xd2\x6e\xba\xae\x4a\xa1\xf9\x51\x29\xe5\xe5\x46\x70\xf1") {return 1}
    var mac: crypto.Sha256Digest
    crypto.HmacSha256(b"Jefe",b"what do ya want for nothing?",&mut mac)
    if text.Base64Encode(mac.bytes[..],buf[..]) != 44 || !text.Equal(buf[0..44],b"W9zBRr9gdU5qBCQmCJV1x1oAPwidJzmDnexYuWTsOEM=") {return 2}
    for i in 0..131 {dst[i] = 170}
    crypto.HmacSha256(dst[0..131],b"Test Using Larger Than Block-Size Key - Hash Key First",&mut mac)
    if text.Base64Encode(mac.bytes[..],buf[..]) != 44 || !text.Equal(buf[0..44],b"YOQxWR7gtn8Niiaqy/W3f44LxiE3KMUUBUYEDw7jf1Q=") {return 3}
    if text.Base64UrlEncode(b"\xfb\xff",buf[..]) != 3 || !text.Equal(buf[0..3],b"-_8") {return 4}
    if text.Base64UrlDecode(buf[0..3],dst[..]) != 2 || !text.Equal(dst[0..2],b"\xfb\xff") {return 5}
    if text.Base64Decode(b"Zh==",dst[..]) != text.Bad() || text.Base64Decode(b"AA=A",dst[..]) != text.Bad() {return 6}
    if text.Base64Encode(b"abc",dst[0..3]) != text.Bad() || text.Base64UrlDecode(b"Zg==",dst[..]) != text.Bad() {return 7}
    let escaped = text.HtmlEscape(b"&<>\"'",buf[..])
    if !text.Equal(buf[0..escaped],b"&amp;&lt;&gt;&quot;&#39;") {return 8}
    let u = text.UrlEncode(b"a +/%",buf[..])
    if !text.Equal(buf[0..u],b"a%20%2B%2F%25") || text.UrlDecode(buf[0..u],dst[..]) != 5 || !text.Equal(dst[0..5],b"a +/%") {return 9}
    if text.UrlDecode(b"%fa%",dst[..]) != text.Bad() || !text.EqIgnoreCaseASCII(b"AbC",b"aBc") {return 10}
    let req = web.Request(buf[..],b"POST",b"/path",b"host",b"body")
    let m = web.Parse(buf[0..req],false)
    if m.state != 1 || m.method != 2 || m.used != req || m.length != 4 {return 11}
    if web.Parse(b"GET / HTTP/1.1\r\nHost: a\r\nContent-Length: 0\r\nTransfer-Encoding: chunked\r\n\r\n",false).state != -1 {return 12}
    let resp = web.Response(buf[..],200,web.Mime(b"test.wasm"),b"abc")
    let r = web.Parse(buf[0..resp],false)
    if r.state != 1 || r.status != 200 || !text.Equal(web.Header(buf[0..resp],r.headers,b"content-type"),b"application/wasm") {return 13}
    let a = web.Status(buf[..],200)
    let b = web.Body(buf[..],a,web.Mime(b"/events"),0,true,false)
    let c = web.Chunk(buf[..],b,b"abc")
    let n = web.Chunk(buf[..],c,b"")
    if web.Parse(buf[0..n-1],false).state != 0 || web.Parse(buf[0..n],false).state != 1 {return 14}
    if web.Unchunk(buf[b..n],dst[..]) != 3 || !text.Equal(dst[0..3],b"abc") {return 15}
    if web.WsAcceptKey(b"dGhlIHNhbXBsZSBub25jZQ==",buf[..]) != 28 || !text.Equal(buf[0..28],b"s3pPLMBiTxaQ9kYGzzhZRbK+xOo=") {return 16}
    if web.WsEncode(buf[..],1,b"Hello",b"\x37\xfa\x21\x3d") != 11 || !text.Equal(buf[0..11],b"\x81\x85\x37\xfa\x21\x3d\x7f\x9f\x4d\x51\x58") {return 17}
    if web.WsDecode(buf[0..11],true,dst[..]).state != 1 || !text.Equal(dst[0..5],b"Hello") {return 18}
    if web.WsDecode(b"\x82\x7e\x00\x01x",false,dst[..]).state != -1 || web.WsDecode(b"\x81\x01\xff",false,dst[..]).state != -1 {return 19}
    if web.WsDecode(b"\x88\x01a",false,dst[..]).state != -1 || web.WsDecode(b"\x89\x7e",false,dst[..]).state != -1 {return 20}
    let block = web.WsEncode(buf[..],2,dst[0..126],b"abcd")
    if block != 134 || web.WsDecode(buf[0..block],true,dst[..]).length != 126 {return 21}
    let size = web.SseEncode(buf[..],b"12",b"tick",100,b"one\ntwo")
    var stream: web.SseCursor
    for i in 0..size {
        if web.SseNext(&mut stream,buf[0..i],dst[..]) != 0 {return 22}
    }
    if web.SseNext(&mut stream,buf[0..size],dst[..]) != 1 || stream.retry != 100 || !text.Equal(dst[0..stream.length],b"one\ntwo") {return 23}
    let count = web.GsxmText(buf[..],b"app",42,b"",b"Hello")
    var p: web.PatchCursor
    if !web.GsxmOpen(buf[0..count],&mut p) || p.request != 42 || web.GsxmNext(buf[0..count],&mut p) != 1 {return 24}
    if !text.Equal(web.GsxmField(buf[0..count],p.value),b"Hello") || web.GsxmNext(buf[0..count],&mut p) != 0 {return 25}
    buf[12] = 255
    if web.GsxmOpen(buf[0..count],&mut p) {return 26}
    let key = b"0123456789abcdef0123456789abcdef"
    let id = b"0123456789abcdef"
    if web.SignSession(key,id,100,buf[..]) != 76 || !web.OpenSession(key,buf[0..76],99,dst[..]) || !text.Equal(id,dst[0..16]) {return 27}
    if web.OpenSession(key,buf[0..76],100,dst[..]) || web.VerifyCsrf(key,id,buf[0..76],99) {return 28}
    if web.SignCsrf(key,id,100,buf[..]) != 76 || !web.VerifyCsrf(key,id,buf[0..76],99) {return 29}
    buf[20] = buf[20] ^ 1u8
    if web.VerifyCsrf(key,id,buf[0..76],99) {return 30}
    if web.ParseEOF(b"HTTP/1.1 200 OK\r\n\r\nabc",false).state != 1 || web.ParseEOF(b"HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\nabc",false).state != -1 {return 31}
    if web.Query(b"/?key=a+b%2B",b"key",dst[..]) != 4 || !text.Equal(dst[0..4],b"a b+") {return 32}
    if web.Request(dst[..],b"GET",b"/a",b"a\r\nInjected: 1",b"") != text.Bad() {return 33}
    if web.WsDecode(b"\x82\x7f\x80\x00\x00\x00\x00\x00\x00\x00",false,dst[..]).state != -1 {return 34}
    var lines: web.SseCursor
    if web.SseNext(&mut lines,b"data:x\r",dst[..]) != 0 || web.SseNext(&mut lines,b"data:x\r\ndata:y\r\r",dst[..]) != 1 {return 35}
    if !text.Equal(dst[0..lines.length],b"x\ny") {return 36}
    if web.FormField(b"x=0&%6Eame=a+b%2B",b"name",dst[..]) != 4 || !text.Equal(dst[0..4],b"a b+") {return 37}
    if web.FormField(b"x=1&%78=2",b"x",dst[..]) != text.Bad() || web.FormField(b"x=%",b"x",dst[..]) != text.Bad() {return 38}
    if web.ReturnTarget(b"//evil").len != 1 || web.ReturnTarget(b"/\\evil").len != 1 || web.ReturnTarget(b"javascript:x").len != 1 || web.ReturnTarget(b"/%0d").len != 1 || web.ReturnTarget(b"/a\n").len != 1 {return 39}
    if !text.Equal(web.ReturnTarget(b"/a?b=1#here"),b"/a?b=1#here") {return 40}
    if !web.WantsJSON(b"Accept: text/plain, Application/JSON; q=0.5\r\n\r\n",0) || web.WantsJSON(b"Accept: application/json;q=0\r\n\r\n",0) {return 41}
    if web.WeakETag(b"sample",dst[..]) != 26 || !web.IfNoneMatch(dst[2..26],dst[0..26]) || !web.IfNoneMatch(b"\"a\", W/\"b\"",b"\"b\"") || web.IfNoneMatch(b"\"a\"",b"\"b\"") {return 42}
    if !text.Equal(web.CacheControl(true,true),b"private, no-store") || web.NavHeaders(buf[..],0,true,b"/a") > 768 || text.IndexOfSub(buf[..],b"X-Shimu-Redirect: /a\r\n") < 0 {return 43}
    let flash = web.SignFlash(key,b"saved",20,buf[..])
    if flash > 768 || web.OpenFlash(key,buf[0..flash],19,dst[..]) != 5 || !text.Equal(dst[0..5],b"saved") || web.OpenFlash(key,buf[0..flash],20,dst[..]) != text.Bad() {return 44}
    buf[10] = buf[10] ^ 1u8
    if web.OpenFlash(key,buf[0..flash],10,dst[..]) != text.Bad() {return 45}
    if web.CssValue(b"</STYLE>") || web.CssValue(b"url(x)") || web.CssValue(b"red;}") || web.CssValue(b"u\\72l") {return 46}
    let css = web.CssToken(buf[..],0,b"panel",b"ink",b"#def")
    let endcss = web.CssRule(buf[..],css,b"panel",b"box",b"padding",b"4px 8px")
    if endcss > 768 || text.IndexOfSub(buf[0..endcss],b"[data-kd-s=\"panel\"] .box{padding:4px 8px}") < 0 {return 47}
    var s = web.SharedSignal.{subscribers: 3}
    if web.Publish(&mut s,8) != 3 {return 48}
    let start = web.SharedBegin(buf[..],b"$level",&s)
    let first = web.SharedText(buf[..],start,&mut s,1,b"a",b"8")
    if s.dirty != 2 {return 49}
    let total = web.SharedText(buf[..],first,&mut s,2,b"b",b"16")
    if total > 768 || web.Publish(&mut s,8) != 0 || !web.GsxmOpen(buf[0..total],&mut p) || p.remaining != 2 {return 50}
    return 0
}
func main() -> i32 {return Proof()}

func Large(mut frame: []mut u8, mut data: []mut u8) -> i32 {
    data[65535] = 127
    if web.WsEncode(frame,2,data,b"mask") != 65550 || frame[1] != 255 || frame[7] != 1 { return 1 }
    data[65535] = 0
    let decoded = web.WsDecode(frame,true,data)
    if decoded.state != 1 || decoded.length != 65536 || data[65535] != 127 { return 2 }
    return 0
}

func Patch(mut out: []mut u8) -> usize {
    return web.GsxmText(out,b"app",42,b"",b"Hello")
}
`
