package native_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/odvcencio/kuda/emit/native"
)

// Cross-emit both Linux ABIs, then run the local one without a toolchain.
func linuxProgram(t *testing.T, source string) string {
	t.Helper()
	m := module(t, source)
	var bin string
	for _, arch := range []string{"amd64", "arm64"} {
		image, err := native.Emit(m, native.Target{OS: "linux", Arch: arch})
		if err != nil {
			t.Fatal(arch, err)
		}
		if runtime.GOOS == "linux" && runtime.GOARCH == arch {
			bin = filepath.Join(t.TempDir(), "application")
			if err := os.WriteFile(bin, image.Image, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	if bin == "" {
		t.Skip("cross-build only")
	}
	return bin
}

func TestLinuxRuntime(t *testing.T) {
	t.Run("environment", func(t *testing.T) {
		t.Setenv("KD_TEST_SUFFIX", "other")
		t.Setenv("KD_TEST", "a=b")
		t.Setenv("KD_EMPTY", "")
		bin := linuxProgram(t, `pkg env
func main() uses /env:ro {
    let x = os.env("KD_TEST")
    let empty = os.env("KD_EMPTY")
    let missing = os.env("KD_TEST=")
    assert(x.has_val && x.val == "a=b")
    assert(empty.has_val && empty.val == "")
    assert(!missing.has_val)
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
	t.Run("joinAndSelect", func(t *testing.T) {
		bin := linuxProgram(t, `pkg fibers
struct Item { a: u64, b: u64 }
func put(ch: chan<Item>) {
    for i in 0..64 {
        ch <- Item.{a:i as u64,b:(i as u64)+90}
    }
}
func get(ch: chan<Item>) {
    for i in 0..64 {
        let v = <-ch
        assert(v.a == (i as u64) && v.b == (i as u64)+90)
    }
}
func pair() {
    let ch = chan<Item>(3)
    par { put(ch); get(ch) }
}
func sender(ch: chan<i32>) uses /clock:ro {
    alt {
        ch <- 77 => {},
        timeout(500ms) => { assert(false) },
    }
}
func receiver(ch: chan<i32>) uses /clock:ro {
    alt {
        v := <-ch => { assert(v == 77) },
        timeout(500ms) => { assert(false) },
    }
}
func main() uses /clock:ro {
    let ch = chan<i32>(0)
    for i in 0..150 {
        par { pair(); sender(ch); receiver(ch) }
        par { receiver(ch); sender(ch) }
    }
    let start = clock.mono_ns() as u64
    alt {
        v := <-ch => { assert(false) },
        timeout(5ms) => {},
    }
    assert((clock.mono_ns() as u64)-start >= 5000000)
    alt { ch <- 33 => { assert(false) }, _ => {}, }
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
	t.Run("deadlock", func(t *testing.T) {
		bin := linuxProgram(t, `pkg deadlock
func main() { let c = chan<i32>(1); let ignored = <-c }`)
		runProgram(t, bin, t.TempDir(), 35, "")
	})
	t.Run("stackGuard", func(t *testing.T) {
		bin := linuxProgram(t, `pkg limit
func deep(n: usize) -> usize {
    var buf: [32768]u8
    if n == 0 { return 0 }
    return (buf[0] as usize)+deep(n-1)
}
func work() { let result = deep(60) }
func main() { par { work(); work() } }`)
		runProgram(t, bin, t.TempDir(), 70, "")
	})
}

const endpoints = `pkg sockets
func endpoint(fd: i32, mut buf: []mut u8) -> str uses /net:rw {
    let port = net.local_port(fd)
    assert(port.err == 0 && port.val != 0)
    let host = b"127.0.0.1:"
    for i in 0..host.len { buf[i] = host[i] }
    var p = port.val as u32
    for i in 0..5 {
        buf[14-i] = (48+p%10) as u8
        p = p/10
    }
    return str.from_bytes(buf[0..15])
}
`

func TestLinuxSockets(t *testing.T) {
	t.Run("tcp", func(t *testing.T) {
		bin := linuxProgram(t, endpoints+`
func server(fd: i32) uses /net:rw {
    let conn = net.accept_timeout(fd,500)
    assert(conn.err == 0)
    let client = conn.val
    defer net.close(client)
    var buf: [64]u8
    let peer = net.peer_addr(client,buf)
    assert(peer.err == 0 && peer.val > 10 && buf[peer.val] == 0)
    let n = net.read_timeout(client,buf,500)
    assert(n.err == 0 && n.val == 2 && buf[0] == 65)
    let r = net.read(client,buf)
    assert(r.err == 0 && r.val == 0)
    let sent = net.write(client,b"OK")
    assert(sent.err == 0 && sent.val == 2)
}
func client(addr: str) uses /net:rw {
    let conn = net.dial_timeout(addr,500)
    assert(conn.err == 0)
    let fd = conn.val
    defer net.close(fd)
    let n = net.write_timeout(fd,b"AB",500)
    assert(n.err == 0 && n.val == 2)
    let end = net.shutdown(fd,1)
    assert(end.err == 0)
    var buf: [64]u8
    let r = net.read_timeout(fd,buf,500)
    assert(r.err == 0 && r.val == 2 && buf[0] == 79)
}
func main() ! uses /net:rw {
    let invalid = net.dial("[:::1]:80")
    assert(invalid.err == 22)
    let fd = net.listen("127.0.0.1:0")?
    defer net.close(fd)
    var buf: [16]u8
    let addr = endpoint(fd,buf)
    let stalled = net.accept_timeout(fd,5)
    assert(stalled.err == 110)
    par { server(fd); client(addr) }
    let again = net.dial(addr)?
    defer net.close(again)
    let incoming = net.accept(fd)?
    defer net.close(incoming)
    let timed = net.read_timeout(again,buf,5)
    assert(timed.err == 110)
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
	t.Run("ipv6", func(t *testing.T) {
		bin := linuxProgram(t, `pkg v6
func main() ! uses /net:rw {
    let bad = net.listen("[1:2:3::4::5]:80")
    assert(bad.err == 22)
    let listener = net.listen("[::1]:0")
    if listener.err == 97 || listener.err == 99 { return }
    assert(listener.err == 0)
    defer net.close(listener.val)
    var addr: [64]u8
    let prefix = b"[::1]:"
    for i in 0..prefix.len { addr[i] = prefix[i] }
    var port = net.local_port(listener.val)?
    for i in 0..5 {
        addr[10-i] = (48+port%10) as u8
        port = port/10
    }
    let fd = net.dial(str.from_bytes(addr[0..11]))?
    defer net.close(fd)
    let other = net.accept_timeout(listener.val,500)?
    defer net.close(other)
    let n = net.peer_addr(fd,addr)?
    assert(addr[0] == 91 && addr[n] == 0)
    let again = net.dial(str.from_bytes(addr[0..n]))?
    net.close(again)
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
	t.Run("udpAndPoll", func(t *testing.T) {
		bin := linuxProgram(t, endpoints+`
func send(fd: i32, addr: str) uses /net:rw, /clock:ro {
    alt { timeout(5ms) => {}, }
    let n = net.udp_send_to(fd,addr,b"hello")
    assert(n.err == 0 && n.val == 5)
}
func receive(fd: i32) uses /net:rw {
    var fds: [2]i32 = [-1,fd]
    var events: [2]u16 = [1,1]
    var ready: [2]u16
    let r = net.poll(fds,events,ready,500)
    assert(r.err == 0 && r.val == 1 && ready[0] == 0 && ready[1] == 1)
    var data: [8]u8
    var peer: [64]u8
    let got = net.udp_recv_from(fd,data,peer,500)
    assert(got.err == 0 && got.val == 5 && data[4] == 111)
    var p: usize = 0
    while p < peer.len && peer[p] != 0 { p = p+1 }
    assert(p > 10 && p < peer.len)
    let reply = net.udp_send_to(fd,str.from_bytes(peer[0..p]),data[0..5])
    assert(reply.err == 0 && reply.val == 5)
    let idle = net.poll(fds,events,ready,0)
    assert(idle.err == 0 && idle.val == 0 && ready[1] == 0)
    let bad = net.poll(fds,events[0..1],ready,0)
    assert(bad.err == 22)
}
func main() ! uses /net:rw, /clock:ro {
    let a = net.udp_bind("127.0.0.1:0")?
    let b = net.udp_bind("127.0.0.1:0")?
    defer net.close(a)
    defer net.close(b)
    var buf: [16]u8
    let addr = endpoint(a,buf)
    let duplicate = net.udp_bind(addr)
    assert(duplicate.err == 98)
    par { receive(a); send(b,addr) }
    var peer: [64]u8
    let n = net.udp_recv_from(b,buf,peer,500)?
    assert(n == 5 && buf[0] == 104)
}`)
		runProgram(t, bin, t.TempDir(), 0, "")
	})
}
