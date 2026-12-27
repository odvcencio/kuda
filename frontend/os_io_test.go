package frontend

import (
	"testing"

	"github.com/odvcencio/kuda/ir"
)

func TestPhase9AOSFSIOClockRandStrSliceAndPrintFmt(t *testing.T) {
	src := `
pkg cli_tool

func cli_main() -> !i32 uses /env:ro, /fs:rw, /clock:ro, /rand:ro {
    let argc: usize = os.argc();
    let prog: str = os.argv(0);
    let home: ?str = os.env("HOME");
    let home_val: str = home.unwrap_or("/");
    let t0: Duration = clock.mono_ns();
    let wall: i64 = clock.wall_ns();
    let nonce: u64 = rand.u64();

    if fs.exists(prog) {
        arena scratch(64KiB) {
            let raw: []u8 = fs.read_file(scratch, prog)?;
            let text: str = str.from_bytes(raw);
            let first_line: str = str.split_line(text, 0);
            let head: str = str.slice(first_line, 0, 8);
            let back: []u8 = str.as_bytes(head);
            let stdin_buf: []u8 = io.read_stdin(scratch);
            let wrote: usize = fs.write_file("/tmp/out.txt", back)?;
            println("{}:{}: {}", prog, argc, head);
            print("{} {} {} {}", home_val, t0, wall, nonce);
            eprintln("{}: {}", wrote, stdin_buf.len);
            eprint("{}", argc);
        }
    }
    if argc == 99 {
        os.exit(2);
    }
    return 0;
}

func stat_only(path: str) -> bool uses /fs:stat {
    return fs.exists(path);
}

func write_only(path: str, data: []u8) -> !usize uses /fs:wo {
    return fs.write_file(path, data);
}
`
	mod, diags, err := Compile("cli_tool.kd", []byte(src))
	if err != nil {
		t.Fatalf("Compile failed: err=%v diags=%+v", err, diags)
	}

	cli := mod.FuncByName("cli_main")
	if cli == nil {
		t.Fatalf("missing cli_main")
	}

	wantNonExtern := []string{
		"os::argc", "os::argv", "os::env", "os::exit",
		"fs::exists", "fs::read_file", "fs::write_file",
		"io::read_stdin",
		"clock::mono_ns", "clock::wall_ns",
		"rand::u64",
		"str::from_bytes", "str::split_line", "str::slice", "str::as_bytes",
		"println", "print", "eprintln", "eprint",
	}
	for _, name := range wantNonExtern {
		call, found := findCallByName(cli, name)
		if !found {
			t.Fatalf("expected cli_main to call %s", name)
		}
		if call.IsExtern {
			t.Fatalf("expected %s to lower with IsExtern=false", name)
		}
	}

	// Verify exact return types on key calls.
	if c, _ := findCallByName(cli, "os::env"); !c.Ty.Equal(ir.OptionalOf(ir.TyStr)) {
		t.Fatalf("os::env type=%s, want ?str", c.Ty)
	}
	if c, _ := findCallByName(cli, "clock::mono_ns"); c.Ty.Kind != ir.TypeDuration {
		t.Fatalf("clock::mono_ns type=%s, want Duration", c.Ty)
	}
	if c, _ := findCallByName(cli, "clock::wall_ns"); c.Ty.Kind != ir.TypeI64 {
		t.Fatalf("clock::wall_ns type=%s, want i64", c.Ty)
	}
	if c, _ := findCallByName(cli, "rand::u64"); c.Ty.Kind != ir.TypeU64 {
		t.Fatalf("rand::u64 type=%s, want u64", c.Ty)
	}
	if c, _ := findCallByName(cli, "fs::read_file"); c.Ty.Kind != ir.TypeResult || c.Ty.Elem == nil || !c.Ty.Elem.Equal(ir.TySliceU8) {
		t.Fatalf("fs::read_file type=%s, want ![]u8", c.Ty)
	}
	if c, _ := findCallByName(cli, "fs::write_file"); c.Ty.Kind != ir.TypeResult || c.Ty.Elem == nil || c.Ty.Elem.Kind != ir.TypeUsize {
		t.Fatalf("fs::write_file type=%s, want !usize", c.Ty)
	}
	if c, _ := findCallByName(cli, "println"); len(c.Args) != 4 {
		t.Fatalf("expected 4 args on multi-arg println, got %d", len(c.Args))
	}

	// Negative capability and arena-escape checks.
	negCases := []struct {
		name string
		src  string
		code string
	}{
		{
			name: "os_env_missing_cap",
			code: "KD4201",
			src: `pkg n1
func Bad() -> ?str { return os.env("HOME"); }`,
		},
		{
			name: "fs_write_under_ro",
			code: "KD4201",
			src: `pkg n2
func Bad(path: str, data: []u8) -> !usize uses /fs:ro { return fs.write_file(path, data); }`,
		},
		{
			name: "fs_create_executable_under_ro",
			code: "KD4201",
			src: `pkg n2
func Bad(path: str, data: []u8) -> !usize uses /fs:ro { return fs.create_executable(path, data) }`,
		},
		{
			name: "fs_read_under_stat",
			code: "KD4201",
			src: `pkg n3
func Bad(path: str) -> !void uses /fs:stat {
    arena a(4KiB) {
        let _d: []u8 = fs.read_file(a, path)?;
    }
}`,
		},
		{
			name: "rand_missing_cap",
			code: "KD4201",
			src: `pkg n4
func Bad() -> u64 { return rand.u64(); }`,
		},
		{
			name: "clock_wall_missing_cap",
			code: "KD4201",
			src: `pkg n5
func Bad() -> i64 { return clock.wall_ns(); }`,
		},
		{
			name: "fs_read_arena_escape",
			code: "KD3002",
			src: `pkg n6
func leak(path: str) -> ![]u8 uses /fs:ro {
    arena a(4KiB) {
        let data: []u8 = fs.read_file(a, path)?;
        return data;
    }
}`,
		},
		{
			name: "io_stdin_arena_escape",
			code: "KD3002",
			src: `pkg n7
func leak() -> []u8 {
    arena a(4KiB) {
        let data: []u8 = io.read_stdin(a);
        return data;
    }
}`,
		},
		{
			name: "str_from_bytes_arena_escape",
			code: "KD3002",
			src: `pkg n8
func leak(path: str) -> !str uses /fs:ro {
    arena a(4KiB) {
        let data: []u8 = fs.read_file(a, path)?;
        let text: str = str.from_bytes(data);
        return str.split_line(text, 0);
    }
}`,
		},
		{
			name: "println_fmt_non_str_arg0",
			code: "KD2015",
			src: `pkg n9
func bad(n: i64) -> void { println(n, n); }`,
		},
	}

	for _, tc := range negCases {
		_, diags, err := Compile(tc.name+".kd", []byte(tc.src))
		if err == nil || !hasDiagCode(diags, tc.code) {
			t.Fatalf("%s: expected %s, got err=%v diags=%+v", tc.name, tc.code, err, diags)
		}
	}
}

func findCallByName(fn *ir.Func, name string) (*ir.Call, bool) {
	var hit *ir.Call
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(e ir.Expr) {
		if e == nil || hit != nil {
			return
		}
		switch x := e.(type) {
		case *ir.Call:
			if x.FuncName == name {
				hit = x
				return
			}
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.TryExpr:
			walkE(x.Operand)
		case *ir.Unary:
			walkE(x.Operand)
		case *ir.Binary:
			walkE(x.Left)
			walkE(x.Right)
		case *ir.Cast:
			walkE(x.Src)
		}
	}
	walkS = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			if hit != nil {
				return
			}
			switch s := st.(type) {
			case *ir.LocalSet:
				walkE(s.Val)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.ArenaBlock:
				walkS(s.Body)
			}
		}
	}
	walkS(fn.Body)
	return hit, hit != nil
}
