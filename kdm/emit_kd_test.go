package kdm_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/kdm"
	"github.com/odvcencio/kuda/pkg"
)

func TestEmitKDNative(t *testing.T) {
	const markup = `package views
enum Status { Ready(i64), Empty, }
struct Entry { count: i32, }
component Badge(status: Status, item: Entry) {
  @match (status) { Ready(value) => { <b>{value}</b> }, _ => { <i>Wait</i> } }
  <span>{item.count}</span>
}
component Layout(title: str) {
  <style>.hero { color: red; }</style>
  <main class="hero"><h1>{title}</h1><Slot /></main>
}
@island component Meter(initial: i64) uses /dom/meter:rw {
  signal count: i64 = initial
  <output>{count}</output>
}
component Page(title: str, show: bool, items: []i32, level: i64, url: str) {
  <Layout title={title}>
    @if (show) { <a href={url}>Next</a> } @else { <p>off</p> }
    <ul>@for (item in items) key={item} { <li>{item}</li> }</ul>
    @match (level) { 2 => { <b>two</b> }, _ => { <span>other</span> } }
    <Form method="post" action="/__actions/save"><button type="submit">Save</button></Form>
    <Meter initial={level} />
  </Layout>
}`
	src, err := kdm.EmitKD("page.kdm", []byte(markup))
	if err != nil {
		t.Fatal(err)
	}
	if again, err := kdm.EmitKD("page.kdm", []byte(markup)); err != nil || !bytes.Equal(again, src) {
		t.Fatal("unstable emission", err)
	}
	const driver = `
func main() -> i32 {
    var buf: [2048]u8
    let items: [2]i32 = [3i32,5i32]
    let n = RenderPage(buf[..],b"a&b",b"","<hello>",true,items[..],2,"javascript:alert(1)")
    if n > 2048 { return 1 }
    let page = buf[0..n]
    if text.IndexOfSub(page,b"&lt;hello&gt;") < 0 || text.IndexOfSub(page,b"javascript") >= 0 { return 2 }
    if text.IndexOfSub(page,b"a&amp;b") < 0 || text.IndexOfSub(page,b"_kd_csrf") < 0 { return 3 }
    if text.IndexOfSub(page,b"<li>3</li><li>5</li>") < 0 || text.IndexOfSub(page,b"<b>two</b>") < 0 {return 4}
    if text.IndexOfSub(page,b"data-kd-island=\"Meter\"") < 0 || text.IndexOfSub(page,b"data-kd-init='[\"2\"]'") < 0 {return 5}
    if text.IndexOfSub(StylesForPage(),b"data-kd-s=") < 0 || text.IndexOfSub(page,b"data-kd-s=") < 0 {return 6}
    if RenderLayout(buf[0..2],b"",b"","x") != text.Bad() {return 7}
    let item = Entry.{count: 5}
    let end = RenderBadge(buf[..],b"",b"",Status.Ready(42),item)
    if end > 2048 || !text.Equal(buf[0..end],b"<b>42</b><span>5</span>") {return 8}
    if !text.Equal(StylesForLayout(),StylesForPage()) || text.IndexOfSub(StylesForAside(),b".note") < 0 {return 9}
    return 0
}
`
	aside, err := kdm.EmitKD("aside.kdm", []byte(`package views
component Aside() { <style>.note { color: blue; }</style><p class="note">Hello</p> }`))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "aside.kd"), aside, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "main.kd"), append(src, driver...), 0600); err != nil {
		t.Fatal(err)
	}
	mod, _, err := pkg.CompilePackage(dir, pkg.Options{Target: ir.TargetC23, PtrSize: 8, DisableCache: true})
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	if _, err = c23.FindFTLC(); err != nil {
		t.Skip(err)
	}
	result, err := c23.Run(t.Context(), mod, c23.BuildOptions{NoCache: true, OutputPath: filepath.Join(dir, "render")})
	if err != nil {
		t.Fatal(err)
	}
	if result.ExitCode != 0 || !result.Build.AllZeroAlloc {
		t.Fatalf("exit %d, alloc free %v\n%s", result.ExitCode, result.Build.AllZeroAlloc, src)
	}
}

func TestEmitKDRejectsUnsafeMarkup(t *testing.T) {
	if _, err := kdm.EmitKD("bad.kdm", []byte("package pages\ncomponent Bad() {<div onclick=\"x()\">Unsafe</div>}")); err == nil {
		t.Fatal("unsafe event accepted")
	}
}
