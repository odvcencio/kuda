package stdlib_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/odvcencio/kuda/ir"
	"github.com/odvcencio/kuda/pkg"
)

// Exercise the same contract for all five specializations and a sixth
// type instantiated directly through the generic API.
func arenaDriver() string {
	const vector = `
func check_SUFFIX(mut buf: []mut u8, mut tiny: []mut u8) -> u32 {
    var a = ArenaInit(buf)
    var v: TYPE
    PREFIXInit(&mut v)
    if PREFIXLen(&v) != 0 || PREFIXCap(&v) != 0 { return CODE01u32 }
    for i in 0..17 {
        if PREFIXPush(&mut v, &mut a, i as ELEM) != ArenaErr.Ok { return CODE02u32 }
    }
    if PREFIXLen(&v) != 17 || PREFIXCap(&v) != 32 { return CODE03u32 }
    if PREFIXSet(&v, &mut a, 16, VALUE) != ArenaErr.Ok { return CODE04u32 }
    if PREFIXReserve(&mut v, &mut a, 61) != ArenaErr.Ok { return CODE05u32 }
    if PREFIXCap(&v) != 64 { return CODE06u32 }
    for i in 0..16 {
        let item = PREFIXGet(&v, &a, i)
        if item.err != ArenaErr.Ok || item.value != (i as ELEM) { return CODE07u32 }
    }
    let last = PREFIXPop(&mut v, &a)
    if last.err != ArenaErr.Ok || last.value != VALUE || PREFIXLen(&v) != 16 { return CODE08u32 }
    if PREFIXReserve(&mut v, &mut a, 99999) != ArenaErr.OutOfMemory { return CODE09u32 }
    if PREFIXCap(&v) != 64 || PREFIXGet(&v, &a, 15).value != (15 as ELEM) { return CODE10u32 }
    PREFIXClear(&mut v)
    if PREFIXLen(&v) != 0 || PREFIXCap(&v) != 64 { return CODE11u32 }
    if PREFIXPop(&mut v, &a).err != ArenaErr.InvalidArg { return CODE12u32 }
    if PREFIXSet(&v, &mut a, 0, VALUE) != ArenaErr.InvalidArg { return CODE13u32 }
    var small = ArenaInit(tiny)
    PREFIXInit(&mut v)
    if ArenaAlloc(&mut small, 4).err != ArenaErr.Ok { return CODE14u32 }
    if PREFIXPush(&mut v, &mut small, VALUE) != ArenaErr.OutOfMemory { return CODE15u32 }
    if PREFIXLen(&v) != 0 { return CODE16u32 }
    return 0u32
}
`
	var funcs, calls strings.Builder
	for i, tc := range []struct{ elem, value string }{
		{"u8", "244u8"}, {"u32", "4000000000u32"}, {"i64", "-9000000000i64"},
		{"f32", "-3.25f32"}, {"f64", "-0.125f64"}, {"i32", "-101i32"},
	} {
		prefix := "ArenaVec" + strings.ToUpper(tc.elem)
		typ := prefix
		if tc.elem == "i32" {
			prefix, typ = "Vec", "Vec<i32>"
		}
		specialize := strings.NewReplacer(
			"PREFIX", prefix, "TYPE", typ, "ELEM", tc.elem,
			"VALUE", tc.value, "SUFFIX", tc.elem, "CODE", uintToDec(uint32(i+1)),
		)
		funcs.WriteString(specialize.Replace(vector))
		calls.WriteString(strings.ReplaceAll(`
    let rc_SUFFIX = check_SUFFIX(buf, tiny)
    if rc_SUFFIX != 0u32 { return rc_SUFFIX }
`, "SUFFIX", tc.elem))
	}
	return funcs.String() + `
func equal_text(actual: str, expected: str) -> bool {
    if actual.len != expected.len { return false }
    for i in 0..actual.len {
        if actual[i] != expected[i] { return false }
    }
    return true
}

@target(c23, wasm32)
func CheckArena() -> u32 {
    var a: [2]u32
    var d: Deque<u32>
    DequeInit(&mut d, a[0..2])
    if DequePushFront(&mut d, 1u32) != ArenaErr.Ok { return 2u32 }
    if DequePushBack(&mut d, 2u32) != ArenaErr.Ok { return 3u32 }
    if DequePushBack(&mut d, 3u32) != ArenaErr.Full { return 4u32 }
    if DequePopBack(&mut d).value != 2u32 { return 5u32 }
    if DequePopFront(&mut d).value != 1u32 { return 6u32 }
    if DequePopFront(&mut d).err != ArenaErr.NotFound { return 7u32 }
    var slots: [1]SlabSlot<u32>
    var s: Slab<u32>
    if SlabInit(&mut s, slots[0..1]) != ArenaErr.Ok { return 8u32 }
    let old = SlabInsert(&mut s, 4u32)
    if SlabInsert(&mut s, 6u32).generation != 0u32 { return 9u32 }
    if SlabRemove(&mut s, old) != ArenaErr.Ok { return 10u32 }
    let fresh = SlabInsert(&mut s, 5u32)
    if fresh.index != old.index || SlabHas(&s, old) { return 11u32 }
    if SlabRemove(&mut s, old) != ArenaErr.NotFound || SlabGet(&s, old).err != ArenaErr.NotFound { return 12u32 }
    if SlabGet(&s, fresh).value != 5u32 { return 13u32 }
    if SlabRemove(&mut s, fresh) != ArenaErr.Ok { return 22u32 }
    slots[0].generation = 4294967295u32
    let finalID = SlabInsert(&mut s, 7u32)
    if finalID.generation != 4294967295u32 || SlabRemove(&mut s, finalID) != ArenaErr.Ok { return 23u32 }
    if SlabInsert(&mut s, 8u32).generation != 0u32 || SlabHas(&s, finalID) { return 24u32 }
    var storage: [4]u8
    var arena = ArenaInit(storage[0..4])
    var v: SmallVec<u32>
    SmallVecInit(&mut v)
    for i in 0..4 {
        if SmallVecPush(&mut v, &mut arena, i as u32) != ArenaErr.Ok { return 14u32 }
    }
    if ArenaUsed(&arena) != 0 || SmallVecPush(&mut v, &mut arena, 9u32) != ArenaErr.Ok { return 15u32 }
    if SmallVecPush(&mut v, &mut arena, 10u32) != ArenaErr.OutOfMemory || v.count != 5 { return 16u32 }
    if SmallVecGet(&v, &arena, 3).value != 3u32 || SmallVecGet(&v, &arena, 4).value != 9u32 { return 17u32 }
    var data: [9]i64
    var h: Heap<i64>
    HeapInit(&mut h, data[0..9])
    for i in 0..9 {
        if HeapPush(&mut h, ((i * 7) % 9) as i64) != ArenaErr.Ok { return 18u32 }
    }
    if HeapPush(&mut h, 9i64) != ArenaErr.Full { return 19u32 }
    for i in 0..9 {
        if HeapPop(&mut h).value != ((8 - i) as i64) { return 20u32 }
    }
    if HeapPop(&mut h).err != ArenaErr.NotFound { return 21u32 }
    return 1u32
}

func VerifyArena(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    var a = ArenaInit(buf)
    if ArenaUsed(&a) != 0 || ArenaRemaining(&a) != ro.len { return 1u32 }
    if ArenaAlloc(&mut a, 3).start != 0 { return 2u32 }
    let block = ArenaAlloc(&mut a, 8)
    if block.err != ArenaErr.Ok || block.start != 3 { return 3u32 }
    if ArenaAlloc(&mut a, ro.len).err != ArenaErr.OutOfMemory { return 4u32 }
    if ArenaUsed(&a) != 11 || ArenaRemaining(&a) != ro.len - 11 { return 5u32 }
    ArenaReset(&mut a)
    if ArenaUsed(&a) != 0 || ArenaHighWater(&a) != 11 { return 6u32 }
` + calls.String() + `
    var m: ArenaMap
    if ArenaMapInit(&mut m, &mut a, 4) != ArenaErr.Ok { return 701u32 }
    for i in 0..6 {
        if ArenaMapPut(&mut m, &mut a, (i * 8) as u64, i as u64) != ArenaErr.Ok { return 702u32 }
    }
    if ArenaMapCap(&m) != 8 || ArenaMapLen(&m) != 6 { return 703u32 }
    if ArenaMapPut(&mut m, &mut a, 0u64, 999u64) != ArenaErr.Ok { return 704u32 }
    if ArenaMapDelete(&mut m, &mut a, 8u64) != ArenaErr.Ok { return 705u32 }
    if ArenaMapTombstones(&m) != 1 || !ArenaMapHas(&m, &a, 40u64) { return 706u32 }
    if ArenaMapGet(&m, &a, 8u64).err != ArenaErr.NotFound { return 707u32 }
    let used = ArenaUsed(&a)
    ArenaMapReclaim(&mut m, &mut a)
    if ArenaMapTombstones(&m) != 0 || ArenaMapLen(&m) != 5 { return 708u32 }
    for i in 0..300 {
        let key = (100 + i) as u64
        if ArenaMapPut(&mut m, &mut a, key, key) != ArenaErr.Ok { return 709u32 }
        if ArenaMapTombstones(&m) != 0 || ArenaMapGet(&m, &a, key).value != key { return 710u32 }
        if ArenaMapDelete(&mut m, &mut a, key) != ArenaErr.Ok { return 711u32 }
        if ArenaMapHas(&m, &a, key) || ArenaMapTombstones(&m) != 1 { return 712u32 }
    }
    if ArenaUsed(&a) != used || ArenaMapGet(&m, &a, 0u64).value != 999u64 { return 713u32 }
    for i in 2..6 {
        if ArenaMapGet(&m, &a, (i * 8) as u64).value != (i as u64) { return 714u32 }
    }

    // Leave no space for growth. An update still fits, and a failed
    // insertion must preserve both live entries and the original capacity.
    var tight = ArenaInit(buf[1024..1058])
    var pair: ArenaMap
    if ArenaMapInit(&mut pair, &mut tight, 2) != ArenaErr.Ok { return 715u32 }
    if ArenaMapPut(&mut pair, &mut tight, 1u64, 7u64) != ArenaErr.Ok { return 716u32 }
    if ArenaMapPut(&mut pair, &mut tight, 1u64, 9u64) != ArenaErr.Ok { return 717u32 }
    if ArenaMapPut(&mut pair, &mut tight, 2u64, 1u64) != ArenaErr.OutOfMemory { return 718u32 }
    if ArenaMapGet(&pair, &tight, 1u64).value != 9u64 || ArenaMapCap(&pair) != 2 { return 719u32 }

    var b: StringBuf
    StringBufInit(&mut b)
    if StringBufAppendStr(&mut b, &mut a, "δ") != ArenaErr.Ok { return 801u32 }
    if StringBufAppendByte(&mut b, &mut a, 33u8) != ArenaErr.Ok { return 802u32 }
    if StringBufAppendI64(&mut b, &mut a, -42i64) != ArenaErr.Ok { return 803u32 }
    if StringBufAppendI64(&mut b, &mut a, 0i64) != ArenaErr.Ok { return 804u32 }
    if StringBufAppendI64(&mut b, &mut a, 9223372036854775807i64) != ArenaErr.Ok { return 805u32 }
    if StringBufAppendI64(&mut b, &mut a, -9223372036854775807i64 - 1i64) != ArenaErr.Ok { return 806u32 }
    if !equal_text(StringBufAsStr(&b, &a), "δ!-4209223372036854775807-9223372036854775808") { return 807u32 }
    if StringBufLen(&b) != 46 || StringBufCap(&b) != 64 { return 808u32 }
    StringBufReset(&mut b)
    if StringBufLen(&b) != 0 || StringBufCap(&b) != 64 { return 809u32 }
    if StringBufAppendF64(&mut b, &mut a, -12.375f64) != ArenaErr.Ok { return 810u32 }
    if StringBufAppendF64(&mut b, &mut a, 0.0f64) != ArenaErr.Ok { return 811u32 }
    if StringBufAppendF64(&mut b, &mut a, 0.0625f64) != ArenaErr.Ok { return 812u32 }
    if !equal_text(StringBufAsStr(&b, &a), "-12.37500.0625") { return 813u32 }
    var small = ArenaInit(tiny)
    StringBufInit(&mut b)
    if StringBufAppendStr(&mut b, &mut small, "abc") != ArenaErr.Ok { return 814u32 }
    if StringBufAppendStr(&mut b, &mut small, "de") != ArenaErr.OutOfMemory { return 817u32 }
    if StringBufAppendI64(&mut b, &mut small, 12i64) != ArenaErr.OutOfMemory { return 815u32 }
    if !equal_text(StringBufAsStr(&b, &small), "abc") { return 816u32 }

    var t = TestingAllocatorInit(buf)
    if TestingAllocatorAssertZeroAlloc(&t) != ArenaErr.Ok { return 901u32 }
    if TestingAllocatorAssertNoLeaks(&t) != ArenaErr.Ok { return 902u32 }
    let first = TestingAllocatorAlloc(&mut t, 17)
    let second = TestingAllocatorAlloc(&mut t, 25)
    if first.err != ArenaErr.Ok || second.err != ArenaErr.Ok { return 903u32 }
    if TestingAllocatorAssertNoLeaks(&t) != ArenaErr.LeakDetected { return 904u32 }
    if TestingAllocatorAssertZeroAlloc(&t) != ArenaErr.UnexpectedAlloc { return 905u32 }
    if TestingAllocatorFree(&mut t, first.start) != ArenaErr.InvalidArg { return 906u32 }
    if TestingAllocatorFree(&mut t, second.start) != ArenaErr.Ok { return 907u32 }
    if TestingAllocatorLiveBytes(&t) != 17 || TestingAllocatorPeakBytes(&t) != 42 { return 908u32 }
    if TestingAllocatorFree(&mut t, first.start) != ArenaErr.Ok { return 909u32 }
    if TestingAllocatorAlloc(&mut t, ro.len).err != ArenaErr.OutOfMemory { return 910u32 }
    if TestingAllocatorAllocCount(&t) != 2 || TestingAllocatorFreeCount(&t) != 2 { return 911u32 }
    if TestingAllocatorAssertNoLeaks(&t) != ArenaErr.Ok || TestingAllocatorLiveBytes(&t) != 0 { return 912u32 }
    let extra = CheckArena()
    if extra != 1u32 { return extra }
    return 1005u32
}
`
}

func TestArenaCollections(t *testing.T) {
	// Reach all the helpers from one entry point so FTLC retains
	// allocation facts for every function in the merged module.
	src := checkStdlibSourceClean(t, "collections")
	const driver = `
func VerifyCollections(mut buf: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    let fixed = VerifyCollectionsV09()
    if fixed != 1004u32 { return fixed }
    let methods = VerifyMethods()
    if methods != 0 { return 1100u32 + methods }
    let keys = VerifyKeys()
    if keys != 0 { return 1200u32 + (keys as u32) }
    return VerifyArena(buf, ro, tiny)
}
`
	source := string(src) + genericCollectionsDriver + fixedCollectionsDriver + arenaDriver() + collectionMethodsDriver + integerKeyCases("") + driver
	runDualC23AndWasm32Buf(t, "std_collections", "collections", source, "VerifyCollections", 4096, 1005, true)
}

func TestArenaCollectionsImport(t *testing.T) {
	// Compile the same driver with every library reference qualified.
	names := regexp.MustCompile(`\b(Heap\w*|Slab\w*|SmallVec\w*|Deque\w*|Arena\w*|Vec\w*|StringBuf\w*|TestingAllocator\w*)\b`)
	driver := names.ReplaceAllString(arenaDriver(), "collections.$1")
	driver = strings.ReplaceAll(driver, "var a =", "var a: collections.Arena =")
	src := "pkg demo\nimport std.collections\n" + driver
	checkCollectionImport(t, src)
}

func checkCollectionImport(t *testing.T, src string) {
	t.Helper()
	d := t.TempDir()
	manifest := filepath.Join(d, "kuda.toml")
	if err := os.WriteFile(manifest, []byte("[package]\nname = \"demo\"\nversion = \"0.1.0\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "main.kd"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pkg.CompileProject(manifest, pkg.Options{Target: ir.TargetC23}); err != nil {
		t.Fatal(err)
	}
}
