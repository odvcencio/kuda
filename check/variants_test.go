package check_test

import (
	"strings"
	"testing"
)

func TestEnumConstructorParity(t *testing.T) {
	const prefix = `pkg models
enum Value { Tiny(u8), Wide(i64), Empty, Wait(Duration) }
enum Either<L,R> { Left(L), Right(R) }
enum Wrap { Nested(Value), Pair(i64, Value) }
enum Message { Move { id: u32, delay: Duration }, Data(u8, /* value */ Duration), Done }
func read(v: Value) -> i64 { return match v { .Tiny(n)=> n as i64, .Wide(n)=> n, .Empty=>0, .Wait(t)=>t.as_i64(), }; }
`
	for _, tc := range []struct{ src, code string }{
		{"func sample() -> Either<u8,i64> { return .Left(3) }", ""},
		{"func sample() -> Either<u8,i64> { return .Left(true) }", "KD2015"},
		{"func sample() -> Either<u8,i64> { return Either.Right(7) }", ""},
		{"func sample() -> Wrap { return .Nested(2) }", "KD2015"},
		{"func sample() -> Value { return .Tiny(3) }", ""},
		{"func sample() -> i64 { return read(.Wide(42)) }", ""},
		{"func sample() { let v: Value = .Wait(3ms) }", ""},
		{"func sample() -> Wrap { return .Pair(2, .Tiny(1)) }", ""},
		{"func sample() -> Wrap { return Wrap.Nested(.Empty) }", ""},
		{"func sample() -> Wrap { return .Pair(42, /*nested*/ .Wide(1)) }", ""},
		{"func sample() -> Message { return .Move(7,3ms) }", ""},
		{"func sample() -> Message { return .Move(7,3) }", "KD2101"},
		{"func sample(m: Message) -> Duration {return match m { .Move{delay,id} => delay, .Data(_,n) => n, .Done => 1ms, };}", ""},
		{"func sample(m: Message) -> Duration {return match m { .Move{delay} => delay, _ => 1ms, };}", ""},
		{"func sample(m: Message) -> i64 {return match m { .Move{oops} => 1, _ => 0, };}", "KD2302"},
		{"func sample(m: Message) -> i64 {return match m { .Done(v) => 1, _ => 0, };}", "KD2040"},
		{"func sample() -> Value { return .Nope(3) }", "KD2302"},
		{"func sample() -> Value { return Value.Nope(3) }", "KD2302"},
		{"func sample() -> Value { return .Tiny(false) }", "KD2015"},
		{"func sample() -> Value { return Value.Tiny(false) }", "KD2015"},
		{"func sample() -> Value { return .Wait(5) }", "KD2101"},
		{"func sample() -> Value { return .Tiny }", "KD2040"},
		{"func sample() -> Value { return Value.Tiny }", "KD2040"},
		{"func sample() -> Value { return .Tiny() }", "KD2040"},
		{"func sample() -> Value { return .Wide(7,8) }", "KD2040"},
		{"func sample() -> Value { return Value.Empty(1) }", "KD2040"},
		{"func sample() -> i64 { return read(.Tiny(256)) }", "KD2004"},
		{"func sample() { let value = .Tiny(1) }", "KD2004"},
		{"func sample() { let value = .Empty }", "KD2004"},
	} {
		t.Run(tc.src, func(t *testing.T) {
			src := prefix + tc.src + "\n"
			failed, why := runBuildOnSingleFile("variants.kd", src)
			if failed != (tc.code != "") || !strings.Contains(why, tc.code) {
				t.Errorf("want %q from build, got %s", tc.code, why)
			}
			ds := runCheckOnSingleFile(t, "variants.kd", src)
			if len(ds) == 0 && tc.code != "" || len(ds) != 0 && ds[0].Diag.Code != tc.code {
				t.Errorf("want %q from editor, got %+v", tc.code, ds)
			}
		})
	}
}
