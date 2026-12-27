package check_test

import (
	"strings"
	"testing"
)

func TestStoredViewLifetime(t *testing.T) {
	const declarations = `pkg memory

struct Entry<T> { val: T }
struct List<T> { items: []mut T }
func NewList<T>(mut out: []mut T) -> List<T> {
    return List.{items: out}
}
func (v: &mut List<T>) Init(mut out: []mut T) { v.items = out }
func (v: &mut List<T>) Put(value: T) { v.items[0] = value }
func Fill(dst: &mut List<str>, s: str) { dst.Put(s) }
`
	const local = `func F() -> str {
    var slots: [2]str
    var v = NewList(slots[..])
    var buf: [4]u8
    v.Put(buf[..].as_str())
`
	for _, tc := range []struct {
		name, body string
		escapes    bool
	}{
		{"owned_strings", `func F() -> [2]Entry<str> {
    let rows: [2]Entry<str> = [Entry.{val:"lead"},Entry.{val:"pad"}]
    return rows
}`, false},
		{"borrowed_strings", `func F(s:str) -> [2]Entry<str> {
    let rows: [2]Entry<str> = [Entry.{val:"lead"},Entry.{val:s}]
    return rows
}`, false},
		{"local_strings", `func F() -> [2]Entry<str> {
    var buf:[4]u8
    let rows: [2]Entry<str> = [Entry.{val:"lead"},Entry.{val:buf[..].as_str()}]
    return rows
}`, true},
		{"local_array_slice", `func F() -> []Entry<str> {
    let rows: [2]Entry<str> = [Entry.{val:"lead"},Entry.{val:"pad"}]
    return rows[..]
}`, true},
		{"call_array_slice", `func Pair()->[2]i64 { return [1,2] }
func F()->[]i64 {return Pair()[..]}`, true},
		{"call_array_implicit", `func Pair()->[2]i64 { return [1,2] }
func F()->[]i64 {return Pair()}`, true},
		{"call_array_local", `func Pair()->[2]i64 { return [1,2] }
func F()->i64 {let a=Pair()[..];return a[1]}`, false},
		{"temporary_field", `struct Block {samples:[2]i64}
func Load()->Block {return Block.{samples:[1,2]}}
func F()->[]i64 {return Load().samples[..]}`, true},
		{"borrowed_field", `struct Block {samples:[2]i64}
func F(block:&Block)->[]i64 {return block.samples[..]}`, false},
		{"caller_storage", `func F(mut slots: []mut str) {
    var v: List<str>
    v.Init(slots)
    var buf: [4]u8
    v.Put(buf[..].as_str())
}`, true},
		{"nested_value", `func F(mut slots: []mut Entry<str>) {
    var v = NewList(slots)
    var buf: [4]u8
    v.Put(Entry.{val: buf[..].as_str()})
}`, true},
		{"forwarded", `func F(v: &mut List<str>) {
    var buf: [4]u8
    Fill(v, buf[..].as_str())
}`, true},
		{"older_storage", `func F() {
    var slots: [2]str
    if true {
        var v = NewList(slots[..])
        var buf: [4]u8
        v.Put(buf[..].as_str())
    }
}`, true},
		{"through_receiver", local + "    return v.items[0]\n}", true},
		{"through_array", local + "    return slots[0]\n}", true},
		{"through_slice", local + "    let saved = slots[..]\n    return saved[0]\n}", true},
		{"array_iteration", local + "    for item in slots { return item }\n    return \"\"\n}", true},
		{"slice_iteration", local + "    for item in slots[..] { return item }\n    return \"\"\n}", true},
		{"direct_write", `func F() -> str {
    var slots: [2]str
    var v = NewList(slots[..])
    var buf: [4]u8
    v.items[0] = buf[..].as_str()
    return slots[0]
}`, true},
		{"explicit_local_descriptor", `func F(s: str) -> []str {
    var slots: [2]str
    slots[0] = s
    return slots[..]
}`, true},
		{"implicit_local_descriptor", `func F(s: str) -> []str {
    var slots: [2]str
    slots[0] = s
    return slots
}`, true},
		{"global", "var name: str\nfunc F(values: []str) { name = values[0] }", true},
		{"caller_value", `func F(text: str) -> str {
    var slots: [2]str
    var v = NewList(slots[..])
    v.Put(text)
    return v.items[0]
}`, false},
		{"caller_record", `func F(mut slots: []mut Entry<str>, s: str) {
    var v = NewList(slots)
    v.Put(Entry.{val: s})
}`, false},
		{"static_value", `func F(mut slots: []mut str) -> []str {
    var v = NewList(slots)
    v.Put("ok")
    return v.items
}`, false},
		{"local_only", local + "    return \"ok\"\n}", false},
		{"borrowed_element", `func F(text: str) -> str {
    var slots: [2]str
    slots[0] = text
    for item in slots[..] { return item }
    return ""
}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := declarations + tc.body + "\n"
			failed, why := runBuildOnSingleFile("memory.kd", src)
			diags := runCheckOnSingleFile(t, "memory.kd", src)
			if tc.escapes {
				if !failed || !strings.Contains(why, "KD3002") || len(diags) == 0 || diags[0].Diag.Code != "KD3002" {
					t.Fatalf("expected KD3002, build: %s, check: %+v", why, diags)
				}
			} else if failed || len(diags) > 0 {
				t.Fatalf("unexpected rejection, build: %s, check: %+v", why, diags)
			}
		})
	}
}
