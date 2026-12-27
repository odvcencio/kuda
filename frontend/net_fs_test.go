package frontend_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/odvcencio/kuda/check"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/ir"
)

func TestNetAndDurableFSAllSignaturesAndIRNames(t *testing.T) {
	const src = `pkg net_fs_ok

func exercise_net(addr: str) ! uses /net/tcp:rw {
    let lfd: i32 = net.listen(addr)?
    let port: u16 = net.local_port(lfd)?
    let cfd: i32 = net.accept(lfd)?
    let tfd: i32 = net.accept_timeout(lfd, 50)?
    let dfd: i32 = net.dial(addr)?
    var buf: [64]u8
    let n1: usize = net.read(cfd, buf[0..64])?
    let n2: usize = net.read_timeout(tfd, buf[0..64], 25)?
    let w1: usize = net.write(dfd, b"ping")?
    if port == 0 && n1 == 0 && n2 == 0 && w1 == 0 {
        net.close(dfd)
    }
    net.close(tfd)
    net.close(cfd)
    net.close(lfd)
}

func exercise_io(fd: i32, addr: str) ! uses /net:rw, /rand:ro {
    var buf: [16]u8
    var peer: [64]u8
    var fds: [2]i32
    var events: [2]u16
    var ready: [2]u16
    let _a: i32 = net.dial_timeout(addr, 10)?
    let _b: usize = net.write_timeout(fd, b"abc", 10)?
    let _c: i32 = net.shutdown(fd, 1)?
    let _d: usize = net.peer_addr(fd, peer[..])?
    let _e: i32 = net.udp_bind(addr)?
    let _f: usize = net.udp_send_to(fd, addr, b"hello")?
    let _g: usize = net.udp_recv_from(fd, buf[..], peer[..], 10)?
    let _h: usize = net.poll(fds[..], events[..], ready[..], 10)?
    let _i: usize = rand.fill(buf[..])?
}

func exercise_net_ro(fd: i32) ! uses /net/tcp:ro {
    var buf: [16]u8
    let _p: u16 = net.local_port(fd)?
    let _n1: usize = net.read(fd, buf[0..16])?
    let _n2: usize = net.read_timeout(fd, buf[0..16], 10)?
    net.close(fd)
}

func exercise_net_wo(fd: i32) ! uses /net/tcp:wo {
    let _p: u16 = net.local_port(fd)?
    let _w: usize = net.write(fd, b"ok")?
    net.close(fd)
}

func exercise_net_stat(fd: i32) ! uses /net/tcp:stat {
    let _p: u16 = net.local_port(fd)?
    net.close(fd)
}

func exercise_fs_rw(dir: str, p1: str, p2: str) ! uses /fs:rw {
    fs.mkdir_all(dir)?
    let afd: i32 = fs.open_append(p1)?
    let rfd: i32 = fs.open_rw(p1)?
    let rofd: i32 = fs.open_ro(p1)?
    var buf: [32]u8
    let _pr: usize = fs.pread(rofd, 0, buf[0..32])?
    let _pw: usize = fs.pwrite(rfd, 0, b"hdr")?
    let _ap: usize = fs.append(afd, b"rec")?
    fs.fsync(afd)?
    let _sz: u64 = fs.fsize(rofd)?
    fs.truncate(rfd, 3)?
    fs.rename(p1, p2)?
    fs.sync_dir(dir)?
    fs.close(rofd)
    fs.close(rfd)
    fs.close(afd)
}

func exercise_fs_ro(path: str) ! uses /fs:ro {
    let fd: i32 = fs.open_ro(path)?
    var buf: [16]u8
    let _n: usize = fs.pread(fd, 0, buf[0..16])?
    let _sz: u64 = fs.fsize(fd)?
    fs.close(fd)
}
`
	mod, diags, err := frontend.Compile("net_fs_ok.kd", []byte(src))
	if err != nil || len(diags) > 0 {
		t.Fatalf("frontend.Compile failed: err=%v\n%s", err, frontend.RenderDiagnostics([]byte(src), diags))
	}

	dir := t.TempDir()
	fp := filepath.Join(dir, "net_fs_ok.kd")
	if err := os.WriteFile(fp, []byte(src), 0o600); err != nil {
		t.Fatalf("write tmp: %v", err)
	}
	_, cres, cerr := check.CheckPath(dir)
	if cerr != nil || len(cres.Diagnostics) > 0 {
		t.Fatalf("check.CheckPath failed: err=%v diags=%+v", cerr, cres.Diagnostics)
	}

	// Confirm all canonical IR builtin names are lowered with IsExtern == false.
	wantCalls := map[string]bool{
		"net::dial_timeout": false, "net::write_timeout": false, "net::shutdown": false, "net::peer_addr": false,
		"net::udp_bind": false, "net::udp_send_to": false, "net::udp_recv_from": false, "net::poll": false, "rand::fill": false,
		"net::listen": false, "net::local_port": false, "net::accept": false, "net::accept_timeout": false,
		"net::dial": false, "net::read": false, "net::read_timeout": false, "net::write": false, "net::close": false,
		"fs::open_append": false, "fs::open_rw": false, "fs::open_ro": false, "fs::pread": false, "fs::pwrite": false,
		"fs::append": false, "fs::fsync": false, "fs::fsize": false, "fs::truncate": false, "fs::rename": false,
		"fs::sync_dir": false, "fs::mkdir_all": false, "fs::close": false,
	}
	var walkExpr func(e ir.Expr)
	var walkStmts func(stmts []ir.Stmt)
	walkExpr = func(e ir.Expr) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ir.Call:
			if _, ok := wantCalls[x.FuncName]; ok {
				if x.IsExtern {
					t.Errorf("builtin %s lowered with IsExtern=true", x.FuncName)
				}
				wantCalls[x.FuncName] = true
			}
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *ir.Binary:
			walkExpr(x.Left)
			walkExpr(x.Right)
		case *ir.Unary:
			walkExpr(x.Operand)
		case *ir.TryExpr:
			walkExpr(x.Operand)
		case *ir.Cast:
			walkExpr(x.Src)
		case *ir.SliceSub:
			walkExpr(x.Slice)
			walkExpr(x.Start)
			walkExpr(x.End)
		}
	}
	walkStmts = func(stmts []ir.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ir.LocalSet:
				walkExpr(s.Val)
			case *ir.Eval:
				walkExpr(s.Expr)
			case *ir.If:
				walkExpr(s.Cond)
				walkStmts(s.Then)
				walkStmts(s.Else)
			case *ir.Return:
				walkExpr(s.Val)
			}
		}
	}
	for _, fn := range mod.Funcs {
		walkStmts(fn.Body)
	}
	for name, seen := range wantCalls {
		if !seen {
			t.Errorf("expected lowered builtin call %s, not found in IR", name)
		}
	}
}

func TestNetAndDurableFSCapabilityFailClosedParity(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"rand_fill_no_cap", "pkg n\nfunc F() ! { var b: [8]u8; let _n = rand.fill(b[..])? }\n"},
		{"udp_tcp_only", "pkg n\nfunc F() ! uses /net/tcp:rw { let _fd = net.udp_bind(\"[::1]:0\")? }\n"},
		{"net_listen_no_cap", "pkg n\nfunc F() ! {\n    let _fd = net.listen(\"127.0.0.1:0\")?\n}\n"},
		{"net_listen_ro_denied", "pkg n\nfunc F() ! uses /net/tcp:ro {\n    let _fd = net.listen(\"127.0.0.1:0\")?\n}\n"},
		{"net_accept_wo_denied", "pkg n\nfunc F(fd: i32) ! uses /net/tcp:wo {\n    let _c = net.accept(fd)?\n}\n"},
		{"net_accept_timeout_ro_denied", "pkg n\nfunc F(fd: i32) ! uses /net/tcp:ro {\n    let _c = net.accept_timeout(fd, 5)?\n}\n"},
		{"net_dial_ro_denied", "pkg n\nfunc F() ! uses /net/tcp:ro {\n    let _c = net.dial(\"127.0.0.1:9\")?\n}\n"},
		{"net_read_wo_denied", "pkg n\nfunc F(fd: i32) ! uses /net/tcp:wo {\n    var b: [8]u8\n    let _n = net.read(fd, b[0..8])?\n}\n"},
		{"net_read_timeout_stat_denied", "pkg n\nfunc F(fd: i32) ! uses /net/tcp:stat {\n    var b: [8]u8\n    let _n = net.read_timeout(fd, b[0..8], 5)?\n}\n"},
		{"net_write_ro_denied", "pkg n\nfunc F(fd: i32) ! uses /net/tcp:ro {\n    let _n = net.write(fd, b\"x\")?\n}\n"},
		{"net_local_port_no_cap", "pkg n\nfunc F(fd: i32) ! {\n    let _p = net.local_port(fd)?\n}\n"},
		{"net_close_no_cap", "pkg n\nfunc F(fd: i32) {\n    net.close(fd)\n}\n"},
		{"fs_open_append_ro_denied", "pkg f\nfunc F() ! uses /fs:ro {\n    let _fd = fs.open_append(\"/tmp/a\")?\n}\n"},
		{"fs_open_rw_wo_denied", "pkg f\nfunc F() ! uses /fs:wo {\n    let _fd = fs.open_rw(\"/tmp/a\")?\n}\n"},
		{"fs_open_ro_no_cap", "pkg f\nfunc F() ! {\n    let _fd = fs.open_ro(\"/tmp/a\")?\n}\n"},
		{"fs_pread_stat_denied", "pkg f\nfunc F(fd: i32) ! uses /fs:stat {\n    var b: [8]u8\n    let _n = fs.pread(fd, 0, b[0..8])?\n}\n"},
		{"fs_pwrite_ro_denied", "pkg f\nfunc F(fd: i32) ! uses /fs:ro {\n    let _n = fs.pwrite(fd, 0, b\"x\")?\n}\n"},
		{"fs_append_wo_denied", "pkg f\nfunc F(fd: i32) ! uses /fs:wo {\n    let _n = fs.append(fd, b\"x\")?\n}\n"},
		{"fs_fsync_ro_denied", "pkg f\nfunc F(fd: i32) ! uses /fs:ro {\n    fs.fsync(fd)?\n}\n"},
		{"fs_fsize_no_cap", "pkg f\nfunc F(fd: i32) ! {\n    let _sz = fs.fsize(fd)?\n}\n"},
		{"fs_truncate_ro_denied", "pkg f\nfunc F(fd: i32) ! uses /fs:ro {\n    fs.truncate(fd, 0)?\n}\n"},
		{"fs_rename_ro_denied", "pkg f\nfunc F() ! uses /fs:ro {\n    fs.rename(\"/tmp/a\", \"/tmp/b\")?\n}\n"},
		{"fs_sync_dir_ro_denied", "pkg f\nfunc F() ! uses /fs:ro {\n    fs.sync_dir(\"/tmp\")?\n}\n"},
		{"fs_mkdir_all_ro_denied", "pkg f\nfunc F() ! uses /fs:ro {\n    fs.mkdir_all(\"/tmp/d\")?\n}\n"},
		{"fs_close_no_cap", "pkg f\nfunc F(fd: i32) {\n    fs.close(fd)\n}\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, fdiags, ferr := frontend.Compile(tc.name+".kd", []byte(tc.src))
			if ferr == nil || !hasDiagCode(fdiags, "KD4201") {
				t.Fatalf("frontend expected KD4201 on %s, got err=%v\n%s",
					tc.name, ferr, frontend.RenderDiagnostics([]byte(tc.src), fdiags))
			}
			dir := t.TempDir()
			fp := filepath.Join(dir, tc.name+".kd")
			if err := os.WriteFile(fp, []byte(tc.src), 0o600); err != nil {
				t.Fatalf("write tmp: %v", err)
			}
			_, cres, cerr := check.CheckPath(dir)
			if cerr != nil {
				t.Fatalf("check.CheckPath(%s) error: %v", tc.name, cerr)
			}
			sawCheckKD4201 := false
			for _, fd := range cres.Diagnostics {
				if fd.Diag.Code == "KD4201" {
					sawCheckKD4201 = true
				}
			}
			if !sawCheckKD4201 {
				t.Fatalf("check expected KD4201 on %s, got %+v", tc.name, cres.Diagnostics)
			}
		})
	}
}

func TestV010Gap3SoundnessRegressions(t *testing.T) {
	// 1. KD2002 enforced on undefined free call even when file has imports.
	const srcUndef = `pkg u
import std.math as _
func main() -> i32 {
    return does_not_exist(1)
}
`
	if _, diags, err := frontend.Compile("undef_with_import.kd", []byte(srcUndef)); err == nil || !hasDiagCode(diags, "KD2002") {
		t.Fatalf("expected KD2002 even with imports present, got err=%v\n%s", err, frontend.RenderDiagnostics([]byte(srcUndef), diags))
	}
	// Named item import `import foo.{allowed}` permits `allowed` without KD2002.
	const srcNamedImp = `pkg u
import foo.{allowed}
func main() -> i32 {
    let _x = allowed(1)
    return 0
}
`
	if f, pdiags, perr := frontend.Parse("named_imp.kd", []byte(srcNamedImp)); perr != nil || len(pdiags) > 0 {
		t.Fatalf("parse named_imp failed: %v", perr)
	} else if _, cdiags := frontend.Check(f); hasDiagCode(cdiags, "KD2002") {
		t.Fatalf("unexpected KD2002 for explicitly imported item: %s", frontend.RenderDiagnostics([]byte(srcNamedImp), cdiags))
	}

	// 2. Host* fallback allowed only on TargetJS / TargetWasm32 (never C23 / GoPkg).
	const srcHost = `pkg h
import dom
func run() uses /dom:rw {
    let _e = dom.query("#app")
    let _v = _e.textContent
}
`
	hf, hpd, herr := frontend.Parse("host.kd", []byte(srcHost))
	if herr != nil || len(hpd) > 0 {
		t.Fatalf("parse host failed: %v\n%s", herr, frontend.RenderDiagnostics([]byte(srcHost), hpd))
	}
	hcf, hcd := frontend.Check(hf)
	if len(hcd) > 0 {
		t.Fatalf("check host failed: %s", frontend.RenderDiagnostics([]byte(srcHost), hcd))
	}
	if _, err := frontend.LowerForTarget(hcf, ir.TargetC23); err == nil {
		t.Fatalf("expected LowerForTarget(TargetC23) to reject Host* fallback")
	}
	if _, err := frontend.LowerForTarget(hcf, ir.TargetGoPkg); err == nil {
		t.Fatalf("expected LowerForTarget(TargetGoPkg) to reject Host* fallback")
	}
	if _, err := frontend.LowerForTarget(hcf, ir.TargetJS); err != nil {
		t.Fatalf("expected LowerForTarget(TargetJS) to allow Host* interop, got: %v", err)
	}
	if _, err := frontend.LowerForTarget(hcf, ir.TargetWasm32); err != nil {
		t.Fatalf("expected LowerForTarget(TargetWasm32) to allow Host* interop, got: %v", err)
	}

	// 3. Inner block shadowing in check/ must not leak mutScope or soaVars to outer statements.
	const srcShadow = `pkg s
@soa struct Pt { x: u32, y: u32 }
func f(flag: bool) -> i32 {
    let x: i32 = 1
    var pts: [2]Pt
    if flag {
        var x: i32 = 2
        x = 3
        let pts: [2]i32
        let _r = &pts[0]
    }
    x = 4
    let _bad = &pts[0]
    return x
}
`
	dir := t.TempDir()
	fp := filepath.Join(dir, "shadow.kd")
	if err := os.WriteFile(fp, []byte(srcShadow), 0o600); err != nil {
		t.Fatalf("write shadow.kd: %v", err)
	}
	_, cres, cerr := check.CheckPath(dir)
	if cerr != nil {
		t.Fatalf("check.CheckPath(shadow.kd) failed: %v", cerr)
	}
	sawKD3005, sawKD3001 := false, false
	for _, fd := range cres.Diagnostics {
		if fd.Diag.Code == "KD3005" {
			sawKD3005 = true
		}
		if fd.Diag.Code == "KD3001" {
			sawKD3001 = true
		}
	}
	if !sawKD3005 || !sawKD3001 {
		t.Fatalf("expected both KD3005 (outer immutable x) and KD3001 (outer @soa pts) after inner block exit, got: %+v", cres.Diagnostics)
	}
}

func TestNativeIORejectsWrongArguments(t *testing.T) {
	for _, body := range []string{
		"rand.fill(b\"read only\")", "net.peer_addr(0,b\"read only\")",
		"net.udp_recv_from(0,buf[..],b\"read only\",0)", "net.poll(buf[..],ev[..],ev[..],0)",
		"net.dial_timeout(\"[::1]:80\")", "net.write_timeout(1,b\"x\",false)",
	} {
		src := []byte("pkg bad\nfunc F() uses /rand:ro, /net:rw { var buf: [8]u8; var ev: [8]u16; let x = " + body + " }\n")
		if _, ds, err := frontend.Compile("bad.kd", src); err == nil || !(hasDiagCode(ds, "KD2015") || hasDiagCode(ds, "KD2040")) {
			t.Errorf("%s: %v", body, ds)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "bad.kd"), src, 0600); err != nil {
			t.Fatal(err)
		}
		_, res, err := check.CheckPath(dir)
		if err != nil || len(res.Diagnostics) == 0 {
			t.Errorf("check accepted %s (%v)", body, err)
		}
	}
}
