package stdlib_test

import "testing"

func TestStdlibTime(t *testing.T) {
	src := checkStdlibSourceClean(t, "time")
	const driver = `
func TimeCheck(mut dst: []mut u8, ro: []u8, mut tiny: []mut u8) -> u32 {
    let zt = Instant.{ seconds: 0, nanos: 0 }
    let ao = ParseRFC3339(b"1969-12-31T23:59:59.999999999Z")
    let a = ao ?? zt
    if ao.is_none() || a.seconds != -1 || a.nanos != 999999999 { return 1; }
    let bo = AddDuration(a,1)
    let b = bo ?? zt
    if bo.is_none() || b.seconds != 0 || b.nanos != 0 { return 2; }
    if (DurationBetween(a,b) ?? 0) != -1 || (AddDuration(b,-1) ?? zt).seconds != -1 { return 3; }
    if FormatRFC3339(a,dst) != 30 { return 4; }
    if !time_eq(dst[0..30],b"1969-12-31T23:59:59.999999999Z") { return 5; }
    let co = ParseRFC3339(b"2000-03-01t00:15:00.120+01:30")
    let c = co ?? zt
    if co.is_none() || FormatISO8601(c,dst) != 23 { return 6; }
    if !time_eq(dst[0..23],b"2000-02-29T22:45:00.12Z") { return 7; }
    if ParseISO8601(b"2000-02-29").is_none() || ParseISO8601(b"1900-02-29").is_some() { return 8; }
    if ParseRFC3339(b"2000-02-29T24:00:00Z").is_some() || ParseRFC3339(b"2020-01-01T00:00:00+00:60").is_some() { return 9; }
    if ParseRFC3339(b"2020-01-01T00:00:00.1234567891Z").is_some() || ParseRFC3339(b"2020-01-01T00:00:00.Z").is_some() { return 10; }
    if ParseRFC3339(b"0000-01-01T00:00:00+00:01").is_some() || ParseRFC3339(b"9999-12-31T23:59:59-00:01").is_some() { return 11; }
    if ParseRFC3339(b"1970-01-01T00:00:00.").is_some() || ParseRFC3339(b"2020-01-01T00:00:00Zx").is_some() { return 12; }
    if DurationBetween(UnixUTC(253402300799i64,0) ?? zt,b).is_some() { return 13; }
    tiny[0] = 88
    if FormatRFC3339(a,tiny) != 0 || tiny[0] != 88 { return 14; }
    if DaysFromCivil(CivilFromDays(-719528)) != -719528 || DaysFromCivil(CivilFromDays(2932896)) != 2932896 { return 15; }
    var date: CivilDate
    for i in 0..146097 {
        let j = (i as i64)-100000
        if !CivilFromDaysInto(j,&mut date) || DaysFromCivil(date) != j { return 16; }
    }
    let max = AddDuration(b,9223372036854775807i64) ?? zt
    if (DurationBetween(max,b) ?? 0) != 9223372036854775807i64 || DurationBetween(AddDuration(max,1) ?? zt,b).is_some() { return 17; }
    if (ParseRFC3339(b"1969-12-31T23:00:00-01:00") ?? zt).seconds != 0 { return 18; }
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
