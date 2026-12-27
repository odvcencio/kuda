package js

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func TestUTF8AndBorrowedViewsInNode(t *testing.T) {
	node := findNode(t)
	const src = `pkg text

@export("Sum")
func Sum(s: str) -> i64 {
    var acc: i64
    for b in s { acc = acc + (b as i64) }
    return acc
}

@export("Cut")
func Cut(s: str, start: i64, end: i64) -> str {
    return s.bytes()[start..end].as_str()
}

@export("Line")
func Line(s: str, i: usize) -> str { return str.split_line(s, i) }

@export("Piece")
func Piece(s: str, a: usize, b: usize) -> str { return str.slice(s, a, b) }

@export("Change")
func Change(mut a: []mut u8, i: i64) -> u8 {
    var v = a[1..4]
    var w = v[1..]
    w[i] = 90u8
    return a[2]
}

@export("At")
func At(i: i64) -> u8 {
    var arr: [4]u8
    arr[0] = 23u8
    return arr[i]
}

@export("Parse")
func Parse(s: str) -> i64 { return str.parse_i64(s) ?? 73 }
`
	const test = `import assert from "node:assert/strict";
import { Sum, Cut, Line, Piece, Change, At, Parse } from "./views.mjs";
const s="\uFEFFλ\0🎹\r\n世界";
const bytes=new TextEncoder().encode(s);
const real=TextEncoder.prototype.encode;
let encodes=0;
TextEncoder.prototype.encode=function(...args){encodes++;return real.apply(this,args)};
assert.equal(Sum(s.repeat(256)),BigInt(bytes.reduce((a,b)=>a+b,0)*256));
assert.ok(encodes<=2,"the loop re-encoded the string "+encodes+" times");
assert.equal(Cut(s,0n,3n),"\uFEFF");
assert.equal(Cut(s,3n,6n),"λ\0");
assert.deepEqual(Cut(s,4n,5n),new Uint8Array([187]));
assert.equal(Cut(s,7n,4n),"");
assert.equal(Cut(s,1n<<32n,9n),"");
assert.equal(Piece(s,6,10),"🎹");
assert.equal(Line(s,3),"λ\0🎹");
assert.equal(Line(s,12),"世界");
assert.equal(Line(s,bytes.length),"");
assert.equal(Parse(""),73n);
assert.equal(Parse("+"),73n);
assert.equal(Parse("-9223372036854775808"),-9223372036854775808n);
assert.equal(Parse("9223372036854775808"),73n);
for(const a of [[1,2,3,4,5],new Uint8Array([1,2,3,4,5])]){
  assert.equal(Change(a,0n),90);
  for(const i of [2n,-1n,1n<<32n]) assert.throws(()=>Change(a,i),RangeError);
  assert.deepEqual([...a],[1,2,90,4,5]);
}
assert.equal(At(0n),23);
for(const i of [4n,-1n,1n<<32n])assert.throws(()=>At(i),RangeError);
`
	for _, minify := range []bool{false, true} {
		mod, ds, err := frontend.Compile("views.kd", []byte(src))
		if err != nil {
			t.Fatalf("%v\n%s", err, frontend.RenderDiagnostics([]byte(src), ds))
		}
		b, err := EmitWithReceipt(mod, Options{Minify: minify})
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		for name, data := range map[string][]byte{"views.mjs": b.JS, "check.mjs": []byte(test)} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), node, "check.mjs")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("minify=%v: %v\n%s", minify, err, out)
		}
	}
}
