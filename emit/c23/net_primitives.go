package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// Keep the IO feature scan and call dispatch in sync.
func netPrimitive(name string) bool {
	switch strings.ReplaceAll(name, ".", "::") {
	case "net::dial_timeout", "net::write_timeout", "net::peer_addr", "net::shutdown",
		"net::udp_bind", "net::udp_send_to", "net::udp_recv_from", "net::poll", "rand::fill":
		return true
	}
	return false
}

// Bind slices once, in source order. Counts are in elements (not bytes for poll).
func (e *emitter) emitNetPrimitive(x *ir.Call, args []string) string {
	name := "kd_" + strings.NewReplacer("::", "_", ".", "_").Replace(x.FuncName)
	var pre strings.Builder
	var fields []string
	for i, arg := range args {
		t := x.Args[i].Type()
		if t.Kind != ir.TypeSlice && t.Kind != ir.TypeArray {
			fields = append(fields, arg)
			continue
		}
		elem := e.cType(*t.Elem)
		ptr, n := arg, fmt.Sprint(t.ArrayLen)
		if t.Kind == ir.TypeSlice {
			tmp := fmt.Sprintf("_kd_buf%d", i)
			fmt.Fprintf(&pre, "%s %s=(%s); ", e.cType(t), tmp, arg)
			ptr, n = tmp+".ptr", tmp+".len"
		}
		fields = append(fields, "("+elem+" *)(uintptr_t)("+ptr+")", n)
	}
	call := fmt.Sprintf("({ %s%s(%s); })", pre.String(), name, strings.Join(fields, ", "))
	result := "kd_io_res_usize"
	if x.Ty.Elem != nil && x.Ty.Elem.Kind == ir.TypeI32 {
		result = "kd_io_res_i32"
	}
	return e.wrapIOResVal(x.Ty, result, call)
}

const netAddressRuntime = `
typedef union {
    struct sockaddr sa;
    struct sockaddr_in v4;
    struct sockaddr_in6 v6;
} kd_net_addr;

static inline socklen_t kd_net_addrlen(const kd_net_addr *a) {
    return a->sa.sa_family == AF_INET6 ? sizeof(a->v6) : sizeof(a->v4);
}

static inline int32_t kd_net_parse_addr(kd_str_t addr, kd_net_addr *out) {
    if (!addr.ptr || !out || addr.len < 2 || addr.len >= 64) return EINVAL;
    char host[64];
    size_t colon = 0;
    for (size_t i = 0; i < addr.len; ++i) {
        if (!addr.ptr[i]) return EINVAL;
        if (addr.ptr[i] == ':') colon = i;
        host[i] = (char)addr.ptr[i];
    }
    if (host[colon] != ':' || colon+1 == addr.len) return EINVAL;
    uint32_t port = 0;
    for (size_t i = colon+1; i < addr.len; ++i) {
        if (host[i] < '0' || host[i] > '9') return EINVAL;
        port = port*10 + (host[i]-'0');
        if (port > 65535) return EINVAL;
    }
    memset(out, 0, sizeof(*out));
    if (host[0] == '[') {
        if (colon < 3 || host[colon-1] != ']') return EINVAL;
        host[colon-1] = 0;
        out->v6.sin6_family = AF_INET6;
        out->v6.sin6_port = htons((uint16_t)port);
        return inet_pton(AF_INET6, host+1, &out->v6.sin6_addr) == 1 ? 0 : EINVAL;
    }
    host[colon] = 0;
    out->v4.sin_family = AF_INET;
    out->v4.sin_port = htons((uint16_t)port);
    return !colon || inet_pton(AF_INET, host, &out->v4.sin_addr) == 1 ? 0 : EINVAL;
}

/* inet_ntop pulls a heap-backed printf into static ftlc binaries. */
static inline size_t kd_net_decimal(char *dst, unsigned value) {
    unsigned divisor = 1;
    while (value/divisor >= 10) divisor *= 10;
    size_t n = 0;
    do { dst[n++] = (char)('0'+value/divisor%10); divisor /= 10; } while (divisor);
    return n;
}

/* Return the byte count without the optional NUL. udp_recv_from always
   includes a terminator because its return value counts payload bytes. */
static inline kd_io_res_usize kd_net_format_addr(const kd_net_addr *a, uint8_t *dst, size_t cap, int terminate) {
    int v6 = a->sa.sa_family == AF_INET6;
    if (!v6 && a->sa.sa_family != AF_INET) return (kd_io_res_usize){ .err = EAFNOSUPPORT };
    char text[64];
    size_t n = 0;
    if (v6) {
        text[n++] = '[';
        const uint8_t *ip = (const uint8_t *)&a->v6.sin6_addr;
        int start = -1, longest = 1, run = 0;
        for (int i=0; i<8; ++i) {
            run = (ip[i*2] || ip[i*2+1]) ? 0 : run+1;
            if (run > longest) { longest = run; start = i+1-run; }
        }
        for (int i=0; i<8; ++i) {
            if (i == start) {
                text[n++] = ':';
                text[n++] = ':';
                i += longest-1;
                continue;
            }
            if (i && text[n-1] != ':') text[n++] = ':';
            unsigned word = ip[i*2]*256u + ip[i*2+1];
            for (int shift=12; shift>=0; shift-=4)
                if (!shift || (word >> shift)) text[n++] = "0123456789abcdef"[(word >> shift)&15];
        }
        text[n++] = ']';
    } else {
        const uint8_t *ip = (const uint8_t *)&a->v4.sin_addr;
        for (int i=0; i<4; ++i) {
            if (i) text[n++] = '.';
            n += kd_net_decimal(text+n, ip[i]);
        }
    }
    text[n++] = ':';
    n += kd_net_decimal(text+n, ntohs(v6 ? a->v6.sin6_port : a->v4.sin_port));
    if (!dst || cap < n+(size_t)terminate) return (kd_io_res_usize){ .err = ENOSPC };
    memcpy(dst, text, n);
    if (cap > n) dst[n] = 0;
    return (kd_io_res_usize){ .val = n };
}
`

const netExtraRuntime = `
[[maybe_unused]] static inline kd_io_res_i32 kd_net_shutdown(int32_t fd, int32_t how) {
    if (how < 0 || how > 2) return (kd_io_res_i32){ .err = EINVAL, .val = -1 };
    if (fd < 0) return (kd_io_res_i32){ .err = EBADF, .val = -1 };
    if (shutdown(fd, how == 0 ? SHUT_RD : how == 1 ? SHUT_WR : SHUT_RDWR))
        return (kd_io_res_i32){ .err = errno, .val = -1 };
    return (kd_io_res_i32){0};
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_peer_addr(int32_t fd, uint8_t *dst, size_t cap) {
    if (fd < 0) return (kd_io_res_usize){ .err = EBADF };
    kd_net_addr a;
    socklen_t len = sizeof(a);
    if (getpeername(fd, &a.sa, &len)) return (kd_io_res_usize){ .err = errno };
    return kd_net_format_addr(&a, dst, cap, 0);
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_udp_send_to(int32_t fd, kd_str_t addr, const uint8_t *data, size_t len) {
    if (fd < 0) return (kd_io_res_usize){ .err = EBADF };
    kd_net_addr a;
    int err = kd_net_parse_addr(addr, &a);
    if (err || (!data && len)) return (kd_io_res_usize){ .err = EINVAL };
    for (;;) {
        ssize_t n = sendto(fd, data, len, 0, &a.sa, kd_net_addrlen(&a));
        if (n >= 0) return (kd_io_res_usize){ .val = (size_t)n };
        if (errno == EINTR) continue;
        if (errno != EAGAIN && errno != EWOULDBLOCK) return (kd_io_res_usize){ .err = errno };
        err = kd_net_wait_fd(fd, POLLOUT, -1);
        if (err) return (kd_io_res_usize){ .err = err };
    }
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_udp_recv_from(int32_t fd, uint8_t *buf, size_t len, uint8_t *dst, size_t cap, uint32_t ms) {
    if (fd < 0) return (kd_io_res_usize){ .err = EBADF };
    if ((!buf && len) || !dst || !cap) return (kd_io_res_usize){ .err = EINVAL };
    int64_t deadline = kd_net_now_ns() + ms*1000000LL;
    for (;;) {
        kd_net_addr a;
        socklen_t alen = sizeof(a);
        ssize_t n = recvfrom(fd, buf, len, 0, &a.sa, &alen);
        if (n >= 0) {
            kd_io_res_usize r = kd_net_format_addr(&a, dst, cap, 1);
            if (!r.err) r.val = (size_t)n;
            return r;
        }
        if (errno == EINTR) continue;
        if (errno != EAGAIN && errno != EWOULDBLOCK) return (kd_io_res_usize){ .err = errno };
        int64_t rem = deadline-kd_net_now_ns();
        if (rem <= 0) return (kd_io_res_usize){ .err = KD_NET_ETIMEDOUT };
        int err = kd_net_wait_fd(fd, POLLIN, (rem+999999)/1000000);
        if (err) return (kd_io_res_usize){ .err = err };
    }
}

/* Limit the scratch frame to 2 KiB. A scheduler worker must never block in
   poll: yield on its timer queue between nonblocking readiness snapshots. */
[[maybe_unused]] static inline kd_io_res_usize kd_net_poll(const int32_t *fds, size_t n, const uint16_t *events, size_t ne, uint16_t *out, size_t no, uint32_t ms) {
    struct pollfd set[256];
    if (n != ne || no < n || (n && (!fds || !events || !out))) return (kd_io_res_usize){ .err = EINVAL };
    if (n > 256) return (kd_io_res_usize){ .err = E2BIG };
    for (size_t i=0; i<n; ++i) {
        set[i].fd = fds[i];
        set[i].events = (short)events[i];
        set[i].revents = 0;
    }
    int64_t deadline = kd_net_now_ns() + ms*1000000LL;
    int cooperative = 0;
#ifdef KD_FIBER_RUNTIME_INCLUDED
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    cooperative = w && w->sched && w->cur_id >= 0;
#endif
    for (;;) {
        int64_t rem = deadline-kd_net_now_ns();
        int64_t wait = cooperative || rem <= 0 ? 0 : (rem+999999)/1000000;
        int rc = poll(set, n, wait > 2147483647 ? 2147483647 : (int)wait);
        if (rc < 0) {
            if (errno == EINTR) continue;
            return (kd_io_res_usize){ .err = errno };
        }
        rem = deadline-kd_net_now_ns();
        if (rc || rem <= 0) {
            for (size_t i=0; i<n; ++i) out[i] = (uint16_t)set[i].revents;
            return (kd_io_res_usize){ .val = (size_t)rc };
        }
#ifdef KD_FIBER_RUNTIME_INCLUDED
        if (cooperative) kd_fiber_timeout(w->sched, rem < 250000 ? rem : 250000);
#endif
    }
}

#if defined(__linux__)
#include <sys/random.h>
#endif
[[maybe_unused]] static inline kd_io_res_usize kd_rand_fill(uint8_t *dst, size_t len) {
    if (!dst && len) return (kd_io_res_usize){ .err = EINVAL };
    size_t off = 0;
#if defined(__linux__)
    while (off < len) {
        ssize_t n = getrandom(dst+off, len-off, 0);
        if (n > 0) { off += (size_t)n; continue; }
        if (n < 0 && errno == EINTR) continue;
        if (n < 0 && errno == ENOSYS) break;
        return (kd_io_res_usize){ .err = n ? errno : EIO };
    }
#endif
    if (off < len) {
        int fd;
        do { fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC); } while (fd < 0 && errno == EINTR);
        if (fd < 0) return (kd_io_res_usize){ .err = errno };
        while (off < len) {
            ssize_t n = read(fd, dst+off, len-off);
            if (n > 0) { off += (size_t)n; continue; }
            if (n < 0 && errno == EINTR) continue;
            int err = n ? errno : EIO;
            (void)close(fd);
            return (kd_io_res_usize){ .err = err };
        }
        (void)close(fd);
    }
    return (kd_io_res_usize){ .val = off };
}
`
