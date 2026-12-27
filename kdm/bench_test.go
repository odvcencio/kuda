package kdm_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/odvcencio/kuda/kdm"
)

func BenchmarkSSRStaticFragment(b *testing.B) {
	prog, _, err := kdm.Compile("static.kdm", []byte(pureStaticKDM))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := kdm.RenderSSR(io.Discard, prog, "StaticLanding", nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSSRStaticPage(b *testing.B) {
	prog, _, err := kdm.Compile("static.kdm", []byte(pureStaticKDM))
	if err != nil {
		b.Fatal(err)
	}
	opts := kdm.PageOptions{
		Title:      "Kuda Markup",
		StyleNonce: "0123456789abcdef0123456789abcdef",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := kdm.RenderPage(io.Discard, prog, "StaticLanding", nil, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSSRDynamicLayout(b *testing.B) {
	prog, _, err := compileFullApp("app.kdm", []byte(fullAppKDM))
	if err != nil {
		b.Fatal(err)
	}
	props := kdm.Props{
		"title":  kdm.StrVal("Kuda Showcase"),
		"user":   kdm.StrVal("Ada"),
		"admin":  kdm.BoolVal(false),
		"status": kdm.VariantVal("Ready", kdm.StrVal("All systems nominal")),
		"items": kdm.ListVal(
			kdm.StructVal(map[string]kdm.Value{"id": kdm.StrVal("a1"), "name": kdm.StrVal("Zero-VDOM")}),
			kdm.StructVal(map[string]kdm.Value{"id": kdm.StrVal("b2"), "name": kdm.StrVal("Plan 9")}),
			kdm.StructVal(map[string]kdm.Value{"id": kdm.StrVal("c3"), "name": kdm.StrVal("WASM32")}),
		),
		"initial": kdm.IntVal(7),
	}
	var buf bytes.Buffer
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.Reset()
		if err := kdm.RenderSSR(&buf, prog, "HomePage", props, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompileStaticKDM(b *testing.B) {
	src := []byte(pureStaticKDM)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := kdm.Compile("static.kdm", src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompileIslandWasm(b *testing.B) {
	prog, _, err := compileFullApp("app.kdm", []byte(fullAppKDM))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := kdm.CompileBundle(prog); err != nil {
			b.Fatal(err)
		}
	}
}
