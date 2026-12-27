package frontend_test

import (
	"testing"

	"github.com/odvcencio/kuda/frontend"
)

func FuzzParseCheckLowerFormat(f *testing.F) {
	seeds := []string{
		`pkg app
pub func main() -> i32 {
    return 0;
}
`,
		`pkg wire_demo
@wire(size = 16, align = 4)
@derive(Eq, Wire, Debug, Json)
pub struct Packet {
    pub magic: u32le = 0x4b554441,
    pub version: u16le,
    pub flags: u16le,
    pub seq: u64le,
}
pub func header_ok(p: Packet) -> bool {
    return p.version == 1;
}
`,
		`pkg gen_demo
pub struct Box<T> { pub value: T }
pub enum Either<L, R> { Left(L), Right(R) }
pub func pick_max<T>(a: T, b: T) -> T {
    if a > b { return a; }
    return b;
}
pub func main() -> i64 {
    let b: Box<i64> = Box.{ value: 7i64 };
    let e: Either<i64, bool> = Either.Left(b.value);
    return match e {
        Either.Left(v) => pick_max(v, 4i64),
        Either.Right(_) => 0i64,
    };
}
`,
		`pkg cap_demo
cap Fs { file log: rw []u8; }
pub func run() uses /fs:rw /clock:ro {
    let now: Duration = clock.mono();
    let fd: Fid = plan9.open("/fs/log", 4)?;
    defer plan9.clunk(fd);
    arena scratch: 4KiB {
        let buf: []mut u8 = scratch.alloc(64);
        plan9.write_all(fd, buf)?;
    }
    let _ = now;
}
`,
		`pkg conc_demo
pub func pipeline() -> i64 {
    let ch: chan<i64> = chan(8);
    let out: i64 = 0;
    par {
        ch <- 42i64;
    } | {
        alt {
            v = <-ch => { out = v; }
            default => { out = 1i64; }
        }
    }
    return out;
}
`,
		// Malformed / adversarial parser & sema edge fragments.
		``,
		`pkg`,
		`func ( { [ < > ] } ) ;;;`,
		`@wire(size = 99999999999999999999999999999, align = -1) struct S { x: u8 }`,
		`struct Cycle { a: Cycle, b: [999999999999]u8 }`,
		`func f<T, T>(a: T, b: T) -> T { return a + b + "x" + 10ms + 4KiB + $1.23; }`,
		`match 1 { A::B(x, y, z) => x, (((`,
		`let x = "{{{{{"; let y = "\x00\xff\n\t";`,
		`pub func nested() { ` + "if true { " + "if true { " + "if true { " + "arena a: 1KiB { let b = a.alloc(4); return b; }" + " } } }",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		// Cap oversized inputs to keep fuzz throughput high and prevent pathological memory spikes.
		if len(data) > 64<<10 {
			return
		}
		file, parseDiags, _ := frontend.Parse("fuzz.kd", data)
		if file != nil {
			cf, _ := frontend.Check(file)
			if cf != nil {
				_, _ = frontend.Lower(cf)
				_ = frontend.ExplainChecked(cf, 1)
			}
		}
		if len(parseDiags) == 0 {
			_, _ = frontend.Format(data)
		}
		_, _ = frontend.Explain("fuzz.kd", data, 1)
	})
}
