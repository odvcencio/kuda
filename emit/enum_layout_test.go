package emit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/emit/abi"
	"github.com/odvcencio/kuda/emit/gopkg"
	"github.com/odvcencio/kuda/emit/wasm32"
	"github.com/odvcencio/kuda/frontend"
)

const enumBytes = `pkg variants
enum Mixed { Empty, Tiny(u8), Wide(i64), Pair(u8,u32) }
@repr(c)
struct Outer { before: u8, value: Mixed, after: u8 }
@export("MakeTiny")
func MakeTiny(x: u8) -> Mixed { return .Tiny(x) }
@export("MakePair")
func MakePair(x: u32) -> Mixed { return Mixed.Pair(7, x) }
@export("Read")
func Read(v: Mixed) -> i64 {
  return match v {
    .Empty => 0,
    .Tiny(b) => b as i64,
    .Wide(a) => a,
    .Pair(b,c) => (b as i64) + (c as i64),
  };
}
`

// Read actual memory as well as the result of matching a constructed value.
// Otherwise a producer and consumer with the same bad offset agree.
func TestMixedVariantLayout(t *testing.T) {
	mod, ds, err := frontend.Compile("mixed.kd", []byte(enumBytes))
	if err != nil {
		t.Fatal(frontend.RenderDiagnostics([]byte(enumBytes), ds))
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("abi", func(t *testing.T) {
		b, err := abi.Emit(mod, []abi.Target{abi.TargetC})
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		for k, data := range b.Files {
			write(filepath.Join(root, k), string(data))
		}
		for _, tool := range []struct{ cc, lang, std string }{{"cc", "c", "c11"}, {"c++", "c++", "c++17"}} {
			t.Run(tool.lang, func(t *testing.T) {
				cc, err := exec.LookPath(tool.cc)
				if err != nil {
					t.Skip(tool.cc + " unavailable")
				}
				write(filepath.Join(root, "test.src"), `#include "variants.h"
#ifdef __cplusplus
#define CHECK static_assert
#else
#define CHECK _Static_assert
#endif
CHECK(sizeof(Mixed)==16, "size");
CHECK(offsetof(Mixed,payload)==8, "union");
CHECK(offsetof(Outer,value)==8, "enum");
CHECK(offsetof(Outer,after)==24, "tail");
CHECK(sizeof(Outer)==32, "record");
`)
				cmd := exec.CommandContext(t.Context(), cc, "-x", tool.lang, "-std="+tool.std, "-Werror", "-fsyntax-only", "test.src")
				cmd.Dir = root
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", cc, err, out)
				}
			})
		}
	})
	t.Run("gopkg", func(t *testing.T) {
		dir := t.TempDir()
		_, err := gopkg.Emit(mod, dir, gopkg.Options{PackageName: "variants", ModulePath: "example.com/variants", PureGoOnly: true, AllowPureGoFallback: true})
		if err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(dir, "mixed_test.go"), `package variants
import ("testing";"unsafe")
func TestBytes(t *testing.T){
    a:=MakeTiny(35)
    b:=MakePair(0x12345678)
    if unsafe.Sizeof(a)!=16||unsafe.Offsetof(a.Payload)!=8||unsafe.Alignof(a)!=unsafe.Alignof(int64(0)){t.Fatal("unexpected ABI")}
    p:=*(*[16]byte)(unsafe.Pointer(&a))
    q:=*(*[16]byte)(unsafe.Pointer(&b))
    if p!=([16]byte{0:1,8:35})||q!=([16]byte{0:3,8:7,12:0x78,13:0x56,14:0x34,15:0x12}){t.Fatalf("%x %x",p,q)}
    if Read(a)!=35||Read(b)!=0x1234567f{t.Fatal(Read(a),Read(b))}
}
`)
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	})
	t.Run("wasm32", func(t *testing.T) {
		node, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node unavailable")
		}
		data, err := wasm32.Emit(mod)
		if err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		write(filepath.Join(root, "mixed.wasm"), string(data))
		const test = `const assert=require("node:assert/strict");
const m=new WebAssembly.Module(require("node:fs").readFileSync("mixed.wasm"));
const {MakeTiny,MakePair,Read,memory}=new WebAssembly.Instance(m,{}).exports;
const a=MakeTiny(35),b=MakePair(0x12345678);
const v=new DataView(memory.buffer);
assert.equal(v.getUint8(a),1);assert.equal(v.getUint8(a+1),0);assert.equal(v.getUint8(a+8),35);
assert.equal(v.getUint8(b),3);assert.equal(v.getUint8(b+8),7);assert.equal(v.getUint32(b+12,true),0x12345678);
assert.equal(Read(a),35n);assert.equal(Read(b),0x1234567fn);
`
		cmd := exec.CommandContext(t.Context(), node, "-e", test)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	})
}
