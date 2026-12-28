package stdlib_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/emit/native"
	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

const collectionMethodsDriver = `
func ExerciseScopes() -> i32 {
    var data: [2]u32
    var fifo: Ring<u32>
    fifo.Init(data[..])
    if fifo.Cap() != 2 || fifo.Len() != 0 || fifo.Push(7u32) != .Ok { return 11 }
    if fifo.Push(5u32) != .Ok || fifo.Push(3u32) != .Full || (fifo.Pop() ?? 0u32) != 7u32 { return 12 }
    if fifo.Push(3u32) != .Ok || (fifo.Pop() ?? 0u32) != 5u32 || (fifo.Pop() ?? 0u32) != 3u32 { return 13 }
    var q: Deque<u32>
    q.Init(data[..])
    if q.PushFront(6u32) != .Ok || q.PushBack(9u32) != .Ok || q.Cap() != 2 || q.Len() != 2 { return 14 }
    if (q.PopBack() ?? 0u32) != 9u32 || (q.PopFront() ?? 0u32) != 6u32 { return 15 }
    var h: Heap<u32>
    h.Init(data[..])
    if h.Push(4u32) != .Ok || h.Push(9u32) != .Ok || h.Len() != 2 || h.Cap() != 2 { return 16 }
    if (h.Pop() ?? 0u32) != 9u32 || (h.Pop() ?? 0u32) != 4u32 || h.Pop().is_some() { return 17 }
    var slots: [1]SlabSlot<u32>
    var bank: Slab<u32>
    if bank.Init(slots[..]) != .Ok || bank.Cap() != 1 { return 18 }
    let old = bank.Insert(4u32)
    if !bank.Has(old) || bank.Len() != 1 || (bank.Get(old) ?? 0u32) != 4u32 { return 19 }
    if bank.Remove(old) != .Ok || bank.Has(old) || bank.Len() != 0 { return 20 }
    let fresh = bank.Insert(6u32)
    if bank.Has(old) || (bank.Get(fresh) ?? 0u32) != 6u32 { return 21 }
    return 0
}

func ExerciseArena() -> i32 {
    var storage: [256]u8
    var a = ArenaInit(storage[..])
    var v: Vec<i32>
    v.Init()
    if v.Reserve(&mut a, 9) != .Ok || v.Len() != 0 || v.Cap() < 9 { return 22 }
    if v.Push(&mut a, 5) != .Ok || (v.Get(&a, 0) ?? 0) != 5 { return 23 }
    if v.Set(&mut a, 0, -17) != .Ok || (v.Pop(&a) ?? 0) != -17 { return 24 }
    v.Clear()
    if v.Len() != 0 || v.Reserve(&mut a, 10000) != .OutOfMemory { return 25 }
    var s: SmallVec<u32>
    s.Init()
    for i in 0..6 {
        if s.Push(&mut a, i as u32) != .Ok { return 26 }
    }
    if s.Len() != 6 || (s.Get(&a, 5) ?? 0u32) != 5u32 { return 27 }
    return 0
}

func VerifyMethods() -> u32 {
    var rows: [2]MapSlot<str, i64>
    var table: Map<str, i64>
    table.Init(rows[..])
    if !table.Put("costarring", 21) || !table.Put("liquid", -1) { return 1 }
    if (table.Get("costarring") ?? 0) != 21 || (table.Get("liquid") ?? 0) != -1 { return 2 }
    if !table.Delete("costarring") || table.Has("costarring") || table.Len() != 1 { return 3 }
    let scopes = ExerciseScopes()
    if scopes != 0 { return scopes as u32 }
    return ExerciseArena() as u32
}
`

const voiceProgram = `pkg voice

import std.collections as c
import std.text

struct Voice {
    note: i32,
    gain: f32,
}

func DefaultVoice(note: i32) -> Voice { return Voice.{note: note, gain: 0.25f32} }

func main() -> i32 {
    var slots: [3]c.MapSlot<str, Voice>
    var presets: c.Map<str, Voice>
    presets.Init(slots[..])
    if !presets.Put("C♯", DefaultVoice(61)) || !presets.Put("G", DefaultVoice(67)) { return 1 }
    if !presets.Has("G") || presets.Len() != 2 { return 2 }
    let first = presets.Get("C♯") ?? DefaultVoice(-1)
    if first.note != 61 || first.gain != 0.25f32 { return 3 }
    var storage: [4]Voice
    var voices = c.NewList(storage[..])
    if !voices.Push(first) || !voices.Push(presets.Get("G") ?? DefaultVoice(-1)) { return 4 }
    var output: [32]u8
    var line = text.NewStringBuilder(output[..])
    for i, voice in voices.Items() {
        if i > 0 && !line.AppendByte(44u8) { return 5 }
        if !line.AppendI64(voice.note as i64) { return 6 }
    }
    if line.String() != "61,67" || line.Cap() != 32 { return 7 }
    let last = voices.Pop() ?? DefaultVoice(-1)
    if last.note != 67 || voices.Len() != 1 { return 8 }
    if !presets.Delete("C♯") || presets.Has("C♯") { return 9 }
    return 0
}
`

func TestCollectionMethodImports(t *testing.T) {
	checkCollectionProgram(t, voiceProgram)
}

func integerKeyCases(prefix string) string {
	var src strings.Builder
	var calls strings.Builder
	calls.WriteString("func VerifyKeys() -> i32 {\n")
	for i, key := range []string{"i8", "u8", "i16", "u16", "i32", "u32", "i64", "u64", "isize", "usize"} {
		n := 19
		if key[0] == 'i' {
			n = -19
		}
		fmt.Fprintf(&src, `
func CheckKey%[1]d() -> bool {
    var rows: [2]%[4]sMapSlot<%[2]s, u8>
    var keys: %[4]sSet<%[2]s>
    keys.Init(rows[..])
    let key: %[2]s = %[3]d
    if !keys.Insert(key) || !keys.Insert(0) || !keys.Insert(key) { return false }
    if keys.Len() != 2 || !keys.Has(0) || !keys.Delete(key) { return false }
    return !keys.Has(key) && keys.Len() == 1
}
`, i, key, n, prefix)
		fmt.Fprintf(&calls, "    if !CheckKey%d() { return %d }\n", i, i+1)
	}
	return src.String() + calls.String() + "    return 0\n}\n"
}

func TestIntegerTableKeys(t *testing.T) {
	checkCollectionProgram(t, "pkg keys\nimport std.collections as c\n"+integerKeyCases("c.")+"func main() -> i32 { return VerifyKeys() }\n")
}

// Check the actual embedded imports and exercise the host's direct backend.
func checkCollectionProgram(t *testing.T, src string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.kd"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	idx, r, err := check.CheckPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Layer.Close()
	if len(r.Diagnostics) > 0 {
		t.Fatalf("editor: %s", r.Diagnostics[0].Rendered)
	}
	for _, target := range []ir.Target{ir.TargetNative, ir.TargetC23, ir.TargetWasm32, ir.TargetGoPkg, ir.TargetJS} {
		m, _, err := pkg.CompilePackage(dir, pkg.Options{Target: target, DisableCache: true})
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if target != ir.TargetNative {
			continue
		}
		host, err := native.ParseTarget("host")
		if err != nil {
			continue
		}
		res, err := native.Emit(m, host)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "sample"+host.ExeSuffix())
		if err := os.WriteFile(path, res.Image, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), path)
		cmd.Env = []string{"PATH="}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native: %v, %s", err, out)
		}
	}
}

func TestCollectionBorrowedStorage(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"map_key", `import std.collections as c
func put(table: &mut c.Map<str, i32>) -> bool {
    var local: [8]u8
    return table.Put(local[..].as_str(), 1)
}`},
		{"set_key", `import std.collections as c
func put(set: &mut c.Set<str>) -> bool {
    var local: [8]u8
    return set.Insert(local[..].as_str())
}`},
		{"record_value", `import std.collections as c
struct Entry { name: str }
func put(table: &mut c.OrderedMap<u32, Entry>) -> bool {
    var local: [8]u8
    return table.Put(1, Entry.{ name: local[..].as_str() })
}`},
		{"list_item", `import std.collections as c
func put(list: &mut c.List<str>) -> bool {
    var local: [8]u8
    return list.Push(local[..].as_str())
}`},
		{"builder_string", `import std.text
func line() -> str {
    var local: [8]u8
    var b = text.NewStringBuilder(local[..])
    b.Append("hello")
    return b.String()
}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "main.kd"), []byte("pkg sample\n"+tc.body+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			idx, r, err := check.CheckPath(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer idx.Layer.Close()
			if len(r.Diagnostics) == 0 || r.Diagnostics[0].Diag.Code != "KD3002" {
				t.Fatalf("editor: want KD3002, got %v", r.Diagnostics)
			}
			if _, _, err := pkg.CompilePackage(dir, pkg.Options{Target: ir.TargetNative, DisableCache: true}); err == nil || !strings.Contains(err.Error(), "KD3002") {
				t.Fatalf("compiler: want KD3002, got %v", err)
			}
		})
	}
}
