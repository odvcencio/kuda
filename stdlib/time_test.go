package stdlib_test

import "testing"

func TestStdlibTime(t *testing.T) {
	src := checkStdlibSourceClean(t, "time")
	const driver = `
func TimeCheck(mut dst: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    let a = ParseRFC3339(b"1969-12-31T23:59:59.999999999Z")
    if !a.ok || a.seconds != -1 || a.nanos != 999999999 { return 1; }
    let b = AddDuration(a,1)
    if !b.ok || b.seconds != 0 || b.nanos != 0 { return 2; }
    if DurationBetween(a,b).nanos != -1 || AddDuration(b,-1).seconds != -1 { return 3; }
    if FormatRFC3339(a,dst) != 30 { return 4; }
    if !time_eq(dst[0..30],b"1969-12-31T23:59:59.999999999Z") { return 5; }
    let c = ParseRFC3339(b"2000-03-01t00:15:00.120+01:30")
    if !c.ok || FormatISO8601(c,dst) != 23 { return 6; }
    if !time_eq(dst[0..23],b"2000-02-29T22:45:00.12Z") { return 7; }
    if !ParseISO8601(b"2000-02-29").ok || ParseISO8601(b"1900-02-29").ok { return 8; }
    if ParseRFC3339(b"2000-02-29T24:00:00Z").ok || ParseRFC3339(b"2020-01-01T00:00:00+00:60").ok { return 9; }
    if ParseRFC3339(b"2020-01-01T00:00:00.1234567891Z").ok || ParseRFC3339(b"2020-01-01T00:00:00.Z").ok { return 10; }
    if ParseRFC3339(b"0000-01-01T00:00:00+00:01").ok || ParseRFC3339(b"9999-12-31T23:59:59-00:01").ok { return 11; }
    if ParseRFC3339(b"1970-01-01T00:00:00.").ok || ParseRFC3339(b"2020-01-01T00:00:00Zx").ok { return 12; }
    if DurationBetween(UnixUTC(253402300799i64,0),b).ok { return 13; }
    tiny[0] = 88
    if FormatRFC3339(a,tiny) != 0 || tiny[0] != 88 { return 14; }
    if DaysFromCivil(CivilFromDays(-719528)) != -719528 || DaysFromCivil(CivilFromDays(2932896)) != 2932896 { return 15; }
    var date: CivilDate
    for i in 0..146097 {
        let j = (i as i64)-100000
        if !CivilFromDaysInto(j,&mut date) || DaysFromCivil(date) != j { return 16; }
    }
    let max = AddDuration(b,9223372036854775807i64)
    if DurationBetween(max,b).nanos != 9223372036854775807i64 || DurationBetween(AddDuration(max,1),b).ok { return 17; }
    if ParseRFC3339(b"1969-12-31T23:00:00-01:00").seconds != 0 { return 18; }
    return 0
}

func time_eq(a: []u8, b: []u8) -> bool {
    if a.len != b.len { return false; }
    for i in 0..a.len { if a[i] != b[i] { return false; } }
    return true
}
`
	runDualC23AndWasm32Buf(t, "std_time", "time", string(src)+driver, "TimeCheck", 64, 0, true)
}
