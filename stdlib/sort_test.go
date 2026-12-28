package stdlib_test

import "testing"

func TestSortAlgorithms(t *testing.T) {
	src := checkStdlibSourceClean(t, "sort")
	runDualC23AndWasm32Buf(t, "std_sort", "sort", string(src)+`
struct Row { key: u32, seq: u32, }
struct ByKey { reverse: bool, }
func (self: &ByKey) less(x: Row, y: Row) -> bool {
    if self.reverse { return x.key > y.key }
    return x.key < y.key
}

func CheckSort() -> u32 {
    let order = OrderU32.{}
    let byKey = ByKey.{ reverse: true }
    var storage: [97]u32
    var a: []mut u32 = storage[0..97]
    for i in 0..97 { a[i] = ((i * 37) % 97) as u32 }
    if !NthElement(&order, a[0..97], 43) || a[43] != 43u32 { return 2u32 }
    if NthElement(&order, a[0..97], 97) { return 3u32 }
    if Partition(&order, a[0..97], 35u32) != 35 { return 4u32 }
    SortU32(a[0..97])
    for i in 0..97 { if a[i] != (i as u32) { return 5u32 } }
    intro(&order, a[0..97], 0)
    Heapify(&order, a[0..96])
    HeapPush(&order, a[0..97])
    if a[0] != 96u32 { return 6u32 }
    for i in 0..97 {
        let n = HeapPop(&order, a[0..97-i])
        if a[n] != (n as u32) { return 7u32 }
    }
    for i in 0..97 { a[i] = (i / 3) as u32 }
    if LowerBound(&order, a[0..97], 2u32) != 6 || UpperBound(&order, a[0..97], 2u32) != 9 { return 8u32 }
    if BinarySearch(&order, a[0..97], 2u32) != 6 || BinarySearch(&order, a[0..97], 40u32) != 97 { return 9u32 }
    if Dedup(&order, a[0..97]) != 33 || a[32] != 32u32 { return 10u32 }
    SortU32(a[0..0])
    if Dedup(&order, a[0..0]) != 0 || HeapPop(&order, a[0..0]) != 0 { return 15u32 }
    let desc = OrderU32.{ descending: true }
    for i in 0..97 { a[i] = (i % 3) as u32 }
    SortBy(&desc, a)
    for i in 1..97 { if a[i] > a[i - 1] { return 16u32 } }
    if LowerBound(&desc, a, 1u32) != 32 || UpperBound(&desc, a, 1u32) != 64 { return 17u32 }
    for i in 0..97 { a[i] = 4u32 }
    SortBy(&order, a)
    if !NthElement(&order, a, 96) || Dedup(&order, a) != 1 { return 18u32 }
    for count in 0..98 {
        for i in 0..97 { a[i] = ((i * 37) % 97) as u32 }
        if !PartialSortBy(&order, a, count) { return 19u32 }
        for i in 0..count { if a[i] != (i as u32) { return 20u32 } }
        SortBy(&order, a)
        for i in 0..97 { if a[i] != (i as u32) { return 21u32 } }
    }
    if PartialSortBy(&desc, a, 98) || a[0] != 0u32 { return 22u32 }
    if !PartialSortBy(&desc, a[0..0], 0) { return 23u32 }
    for i in 0..97 { a[i] = (i % 3) as u32 }
    if !PartialSortBy(&desc, a, 33) || a[31] != 2u32 || a[32] != 1u32 { return 24u32 }
    var keys: [7]Row
    var rows: []mut Row = keys[0..7]
    var tmp: [7]Row
    for i in 0..7 { rows[i] = Row.{ key: (i % 2) as u32, seq: i as u32 }; }
    if StableSortBy(&byKey, rows[0..7], tmp[0..6]) { return 11u32 }
    if !StableSortBy(&byKey, rows[0..7], tmp[0..7]) { return 12u32 }
    if rows[0].seq != 1u32 || rows[2].seq != 5u32 || rows[3].seq != 0u32 || rows[6].seq != 6u32 { return 13u32 }
    var b: [2]i64
    var c: [2]u64
    var d: [2]f64
    b[0] = 0i64
    b[1] = -3i64
    c[0] = 9000000000u64
    c[1] = 1u64
    d[0] = 1.25f64
    d[1] = -2.0f64
    SortI64(b[0..2])
    SortU64(c[0..2])
    SortF64(d[0..2])
    if b[0] != -3i64 || c[0] != 1u64 || d[0] != -2.0f64 { return 14u32 }
    return 1u32
}
`, "CheckSort", 0, 1, false)
}

func TestSortImport(t *testing.T) {
	checkCollectionImport(t, `pkg demo
import std.sort
import std.collections

func use_sort(mut data: []mut u32) -> usize {
    let order = sort.OrderU32.{}
    sort.SortBy(&order, data)
    return sort.BinarySearch(&order, data, 3u32)
}

func use_map() -> bool {
    var slots: [4]collections.MapSlot<u32, u64>
    var m: collections.Map<u32, u64>
    collections.TableInit(&mut m, slots[0..4])
    return collections.TablePut(&mut m, 4u32, 7u64)
}
`)
}
