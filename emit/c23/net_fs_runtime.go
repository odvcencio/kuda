package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// emitIOResultTypes emits self-contained C23 result structs used by the opt-in
// zero-alloc durable storage (`fs.*`) and TCP socket (`net.*`) runtimes so they
// never depend on pre-type compound typedef ordering.
func emitIOResultTypes(b *strings.Builder) {
	b.WriteString(`#ifndef KD_IO_RES_TYPES_DEFINED
#define KD_IO_RES_TYPES_DEFINED 1
typedef struct { int32_t err; int32_t val; } kd_io_res_i32;
typedef struct { int32_t err; uint16_t val; } kd_io_res_u16;
typedef struct { int32_t err; size_t val; } kd_io_res_usize;
typedef struct { int32_t err; uint64_t val; } kd_io_res_u64;
typedef struct { int32_t err; } kd_io_res_void;

[[maybe_unused]] static inline int32_t kd_io_copy_path(kd_str_t s, char out[4096]) {
    if (!s.ptr || s.len == 0 || s.len >= 4096u) return 22; /* EINVAL */
    for (size_t i = 0; i < s.len; ++i) {
        if (s.ptr[i] == 0) return 22; /* EINVAL */
        out[i] = (char)s.ptr[i];
    }
    out[s.len] = '\0';
    return 0;
}
#endif /* KD_IO_RES_TYPES_DEFINED */

`)
}

// emitDurableFSRuntime emits the opt-in, zero-heap-allocation POSIX durable
// file-descriptor storage helpers gated behind `#ifdef KD_NEED_DURABLE_FS`.
func emitDurableFSRuntime(b *strings.Builder) {
	emitIOResultTypes(b)
	b.WriteString(`#define KD_NEED_DURABLE_FS 1
#ifdef KD_NEED_DURABLE_FS
#if !defined(_WIN32)
#include <errno.h>
#include <fcntl.h>
#include <stdio.h>
#include <sys/stat.h>
#include <unistd.h>

[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_flags(kd_str_t path, int flags, mode_t mode) {
    char p[4096];
    int32_t cerr = kd_io_copy_path(path, p);
    if (cerr != 0) return (kd_io_res_i32){ .err = cerr, .val = -1 };
    for (;;) {
        int fd = open(p, flags, mode);
        if (fd >= 0) return (kd_io_res_i32){ .err = 0, .val = (int32_t)fd };
        if (errno == EINTR) continue;
        return (kd_io_res_i32){ .err = errno ? errno : 5, .val = -1 };
    }
}

[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_append(kd_str_t path) {
    return kd_fs_open_flags(path, O_RDWR | O_CREAT | O_APPEND, 0600);
}

[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_rw(kd_str_t path) {
    return kd_fs_open_flags(path, O_RDWR | O_CREAT, 0600);
}

[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_ro(kd_str_t path) {
    return kd_fs_open_flags(path, O_RDONLY, 0);
}

[[maybe_unused]] static inline kd_io_res_usize kd_fs_pread(int32_t fd, uint64_t offset, uint8_t *buf, size_t len) {
    if (fd < 0) return (kd_io_res_usize){ .err = 9, .val = 0 }; /* EBADF */
    if (len == 0) return (kd_io_res_usize){ .err = 0, .val = 0 };
    if (!buf) return (kd_io_res_usize){ .err = 22, .val = 0 };
    if (offset > (uint64_t)INT64_MAX) return (kd_io_res_usize){ .err = 22, .val = 0 };
    for (;;) {
        ssize_t n = pread(fd, buf, len, (off_t)offset);
        if (n >= 0) return (kd_io_res_usize){ .err = 0, .val = (size_t)n };
        if (errno == EINTR) continue;
        return (kd_io_res_usize){ .err = errno ? errno : 5, .val = 0 };
    }
}

[[maybe_unused]] static inline kd_io_res_usize kd_io_write_error(int err, size_t reserved, size_t done) {
#ifdef KD_NEED_BUDGET
    kd_disk_release((uint64_t)(reserved - done));
#else
    (void)reserved;
#endif
    return (kd_io_res_usize){ .err = err, .val = done };
}

[[maybe_unused]] static inline kd_io_res_usize kd_fs_pwrite(int32_t fd, uint64_t offset, const uint8_t *data, size_t len) {
    if (fd < 0) return (kd_io_res_usize){ .err = 9, .val = 0 };
    if (len == 0) return (kd_io_res_usize){ .err = 0, .val = 0 };
    if (!data || offset > (uint64_t)INT64_MAX) return (kd_io_res_usize){ .err = 22, .val = 0 };
#ifdef KD_NEED_BUDGET
    if (!kd_disk_try_reserve((uint64_t)len)) return (kd_io_res_usize){ .err = 28, .val = 0 };
#endif
    size_t off = 0;
    while (off < len) {
        if ((uint64_t)off > (uint64_t)INT64_MAX - offset) return kd_io_write_error(22, len, off);
        ssize_t n = pwrite(fd, data + off, len - off, (off_t)(offset + (uint64_t)off));
        if (n < 0) {
            if (errno == EINTR) continue;
            return kd_io_write_error(errno ? errno : 5, len, off);
        }
        if (n == 0) return kd_io_write_error(5, len, off);
        off += (size_t)n;
    }
    return (kd_io_res_usize){ .err = 0, .val = off };
}

[[maybe_unused]] static inline kd_io_res_usize kd_fs_append(int32_t fd, const uint8_t *data, size_t len) {
    if (fd < 0) return (kd_io_res_usize){ .err = 9, .val = 0 };
    if (len == 0) return (kd_io_res_usize){ .err = 0, .val = 0 };
    if (!data) return (kd_io_res_usize){ .err = 22, .val = 0 };
#ifdef KD_NEED_BUDGET
    if (!kd_disk_try_reserve((uint64_t)len)) return (kd_io_res_usize){ .err = 28, .val = 0 };
#endif
    size_t off = 0;
    while (off < len) {
        ssize_t n = write(fd, data + off, len - off);
        if (n < 0) {
            if (errno == EINTR) continue;
            return kd_io_write_error(errno ? errno : 5, len, off);
        }
        if (n == 0) return kd_io_write_error(5, len, off);
        off += (size_t)n;
    }
    return (kd_io_res_usize){ .err = 0, .val = off };
}

[[maybe_unused]] static inline kd_io_res_void kd_fs_fsync(int32_t fd) {
    if (fd < 0) return (kd_io_res_void){ .err = 9 };
    for (;;) {
        if (fsync(fd) == 0) return (kd_io_res_void){ .err = 0 };
        if (errno == EINTR) continue;
        return (kd_io_res_void){ .err = errno ? errno : 5 };
    }
}

[[maybe_unused]] static inline kd_io_res_u64 kd_fs_fsize(int32_t fd) {
    if (fd < 0) return (kd_io_res_u64){ .err = 9, .val = 0 };
    struct stat st;
    if (fstat(fd, &st) != 0) return (kd_io_res_u64){ .err = errno ? errno : 5, .val = 0 };
    if (st.st_size < 0) return (kd_io_res_u64){ .err = 5, .val = 0 };
    return (kd_io_res_u64){ .err = 0, .val = (uint64_t)st.st_size };
}

[[maybe_unused]] static inline kd_io_res_void kd_fs_truncate(int32_t fd, uint64_t size) {
    if (fd < 0) return (kd_io_res_void){ .err = 9 };
    if (size > (uint64_t)INT64_MAX) return (kd_io_res_void){ .err = 22 };
    for (;;) {
        if (ftruncate(fd, (off_t)size) == 0) return (kd_io_res_void){ .err = 0 };
        if (errno == EINTR) continue;
        return (kd_io_res_void){ .err = errno ? errno : 5 };
    }
}

[[maybe_unused]] static inline kd_io_res_void kd_fs_rename(kd_str_t old_path, kd_str_t new_path) {
    char op[4096], np[4096];
    int32_t e1 = kd_io_copy_path(old_path, op);
    if (e1 != 0) return (kd_io_res_void){ .err = e1 };
    int32_t e2 = kd_io_copy_path(new_path, np);
    if (e2 != 0) return (kd_io_res_void){ .err = e2 };
    if (rename(op, np) == 0) return (kd_io_res_void){ .err = 0 };
    return (kd_io_res_void){ .err = errno ? errno : 5 };
}

[[maybe_unused]] static inline kd_io_res_void kd_fs_sync_dir(kd_str_t dir_path) {
    char p[4096];
    int32_t cerr = kd_io_copy_path(dir_path, p);
    if (cerr != 0) return (kd_io_res_void){ .err = cerr };
    int flags = O_RDONLY;
#ifdef O_DIRECTORY
    flags |= O_DIRECTORY;
#endif
    int dfd = -1;
    for (;;) {
        dfd = open(p, flags, 0);
        if (dfd >= 0) break;
        if (errno == EINTR) continue;
        return (kd_io_res_void){ .err = errno ? errno : 5 };
    }
    int32_t err = 0;
    for (;;) {
        if (fsync(dfd) == 0) break;
        if (errno == EINTR) continue;
        err = errno ? errno : 5;
        break;
    }
    (void)close(dfd);
    return (kd_io_res_void){ .err = err };
}

[[maybe_unused]] static inline kd_io_res_void kd_fs_mkdir_all(kd_str_t path) {
    char p[4096];
    int32_t cerr = kd_io_copy_path(path, p);
    if (cerr != 0) return (kd_io_res_void){ .err = cerr };
    size_t n = path.len;
    while (n > 1 && p[n - 1] == '/') {
        p[--n] = '\0';
    }
    for (size_t i = 1; i <= n; ++i) {
        if (i == n || p[i] == '/') {
            char saved = p[i];
            p[i] = '\0';
            if (p[0] != '\0' && !(p[0] == '/' && p[1] == '\0')) {
                if (mkdir(p, 0700) != 0) {
                    if (errno == EEXIST) {
                        struct stat st;
                        if (stat(p, &st) != 0 || !S_ISDIR(st.st_mode)) {
                            p[i] = saved;
                            return (kd_io_res_void){ .err = 20 }; /* ENOTDIR */
                        }
                    } else {
                        int e = errno ? errno : 5;
                        p[i] = saved;
                        return (kd_io_res_void){ .err = e };
                    }
                }
            }
            p[i] = saved;
        }
    }
    return (kd_io_res_void){ .err = 0 };
}

[[maybe_unused]] static inline void kd_fs_close(int32_t fd) {
    if (fd >= 0) (void)close(fd);
}
#else
[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_append(kd_str_t p) { (void)p; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_rw(kd_str_t p) { (void)p; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_fs_open_ro(kd_str_t p) { (void)p; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_fs_pread(int32_t f, uint64_t o, uint8_t *b, size_t l) { (void)f; (void)o; (void)b; (void)l; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_fs_pwrite(int32_t f, uint64_t o, const uint8_t *d, size_t l) { (void)f; (void)o; (void)d; (void)l; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_fs_append(int32_t f, const uint8_t *d, size_t l) { (void)f; (void)d; (void)l; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_void kd_fs_fsync(int32_t f) { (void)f; return (kd_io_res_void){ .err = 95 }; }
[[maybe_unused]] static inline kd_io_res_u64 kd_fs_fsize(int32_t f) { (void)f; return (kd_io_res_u64){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_void kd_fs_truncate(int32_t f, uint64_t s) { (void)f; (void)s; return (kd_io_res_void){ .err = 95 }; }
[[maybe_unused]] static inline kd_io_res_void kd_fs_rename(kd_str_t o, kd_str_t n) { (void)o; (void)n; return (kd_io_res_void){ .err = 95 }; }
[[maybe_unused]] static inline kd_io_res_void kd_fs_sync_dir(kd_str_t d) { (void)d; return (kd_io_res_void){ .err = 95 }; }
[[maybe_unused]] static inline kd_io_res_void kd_fs_mkdir_all(kd_str_t p) { (void)p; return (kd_io_res_void){ .err = 95 }; }
[[maybe_unused]] static inline void kd_fs_close(int32_t f) { (void)f; }
#endif
#endif /* KD_NEED_DURABLE_FS */

`)
}

// emitNetIORuntime emits the opt-in, zero-heap-allocation, fiber-aware POSIX
// TCP networking helpers gated behind `#ifdef KD_NEED_NET_IO`. Emitted after
// `emitFiberConcurrencyRuntime` so socket waits can park the current fiber.
func emitNetIORuntime(b *strings.Builder) {
	emitIOResultTypes(b)
	b.WriteString(`#define KD_NEED_NET_IO 1
#ifdef KD_NEED_NET_IO
#if !defined(_WIN32) && !defined(KD_NO_SOCKETS)
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <poll.h>
#include <sys/socket.h>
#include <sys/types.h>
#include <time.h>
#include <unistd.h>

#define KD_NET_ETIMEDOUT 110

[[maybe_unused]] static inline int64_t kd_net_now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000000000LL + (int64_t)ts.tv_nsec;
}

[[maybe_unused]] static inline int32_t kd_net_set_nonblock(int fd) {
    int flags = fcntl(fd, F_GETFL, 0);
    if (flags < 0) return errno ? errno : 5;
    if (fcntl(fd, F_SETFL, flags | O_NONBLOCK) != 0) return errno ? errno : 5;
    return 0;
}

[[maybe_unused]] static inline void kd_net_set_nodelay(int fd) {
    int one = 1;
    (void)setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, (socklen_t)sizeof(one));
#ifdef SO_NOSIGPIPE
    (void)setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, (socklen_t)sizeof(one));
#endif
}

` + netAddressRuntime + `
/* Outside a fiber, poll may block. Inside a fiber, use a short timer only
   when the scheduler cannot register this descriptor. */
[[maybe_unused]] static inline int32_t kd_net_wait_fd(int fd, short events, int64_t timeout_ms) {
    if (fd < 0) return EBADF;
    int64_t deadline_ns = 0;
    if (timeout_ms >= 0) {
        int64_t now = kd_net_now_ns();
        deadline_ns = timeout_ms > (INT64_MAX - now) / 1000000LL ? INT64_MAX : now + timeout_ms * 1000000LL;
    }
#ifdef KD_FIBER_RUNTIME_INCLUDED
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    if (timeout_ms != 0 && w && w->sched && w->cur_id >= 0) {
        kd_fiber_sched_t *s = w->sched;
#ifdef KD_FIBER_NETPOLL
        uint32_t mask = 0;
        if (events & POLLIN) mask |= EPOLLIN;
        if (events & POLLOUT) mask |= EPOLLOUT;
        kd_netpoll_fallback_t fallback;
        int ready = kd_netpoll_wait(s, w->cur_id, fd, mask, deadline_ns, &fallback);
        if (ready >= 0) return ready;
#endif
        for (;;) {
            struct pollfd pfd = { .fd = fd, .events = events, .revents = 0 };
            int rc = poll(&pfd, 1, 0);
            int result = -1;
            if (rc > 0) result = (pfd.revents & POLLNVAL) ? EBADF : 0;
            else if (rc < 0 && errno != EINTR) result = errno ? errno : 5;
            int64_t step_ns = 250000LL;
            if (result < 0 && deadline_ns) {
                int64_t rem_ns = deadline_ns - kd_net_now_ns();
                if (rem_ns <= 0) result = KD_NET_ETIMEDOUT;
                if (rem_ns < step_ns) step_ns = rem_ns;
            }
#ifdef KD_FIBER_NETPOLL
            result = kd_netpoll_check_fallback(s, &fallback, result);
#endif
            if (result >= 0) return result;
            kd_fiber_timeout(s, step_ns);
        }
    }
#endif
    for (;;) {
        int wait_ms = -1;
        if (timeout_ms >= 0) {
            int64_t rem_ns = deadline_ns - kd_net_now_ns();
            int64_t ms = rem_ns <= 0 ? 0 : 1 + (rem_ns - 1) / 1000000LL;
            wait_ms = ms > (int64_t)0x7fffffff ? 0x7fffffff : (int)ms;
        }
        struct pollfd pfd = { .fd = fd, .events = events, .revents = 0 };
        int rc = poll(&pfd, 1, wait_ms);
        if (rc > 0) return (pfd.revents & POLLNVAL) ? EBADF : 0;
        if (rc == 0) return KD_NET_ETIMEDOUT;
        if (errno == EINTR) continue;
        return errno ? errno : 5;
    }
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_bind(kd_str_t addr, int type) {
    kd_net_addr sa;
    int32_t perr = kd_net_parse_addr(addr, &sa);
    if (perr != 0) return (kd_io_res_i32){ .err = perr, .val = -1 };
    int fd = socket(sa.sa.sa_family, type, 0);
    if (fd < 0) return (kd_io_res_i32){ .err = errno ? errno : 5, .val = -1 };
    int one = 1;
    if (type == SOCK_STREAM) (void)setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, (socklen_t)sizeof(one));
#ifdef SO_NOSIGPIPE
    (void)setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, (socklen_t)sizeof(one));
#endif
    int32_t nerr = kd_net_set_nonblock(fd);
    if (nerr != 0) { (void)close(fd); return (kd_io_res_i32){ .err = nerr, .val = -1 }; }
    if (bind(fd, &sa.sa, kd_net_addrlen(&sa)) != 0) {
        int e = errno ? errno : 5;
        (void)close(fd);
        return (kd_io_res_i32){ .err = e, .val = -1 };
    }
    if (type == SOCK_STREAM && listen(fd, 128) != 0) {
        int e = errno ? errno : 5;
        (void)close(fd);
        return (kd_io_res_i32){ .err = e, .val = -1 };
    }
    return (kd_io_res_i32){ .err = 0, .val = (int32_t)fd };
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_listen(kd_str_t addr) {
    return kd_net_bind(addr, SOCK_STREAM);
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_udp_bind(kd_str_t addr) {
    return kd_net_bind(addr, SOCK_DGRAM);
}

[[maybe_unused]] static inline kd_io_res_u16 kd_net_local_port(int32_t fd) {
    if (fd < 0) return (kd_io_res_u16){ .err = 9, .val = 0 };
    kd_net_addr sa;
    socklen_t slen = (socklen_t)sizeof(sa);
    if (getsockname(fd, (struct sockaddr *)&sa, &slen) != 0) {
        return (kd_io_res_u16){ .err = errno ? errno : 5, .val = 0 };
    }
    return (kd_io_res_u16){ .err = 0, .val = ntohs(sa.sa.sa_family == AF_INET6 ? sa.v6.sin6_port : sa.v4.sin_port) };
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_accept_impl(int32_t lfd, int64_t timeout_ms) {
    if (lfd < 0) return (kd_io_res_i32){ .err = 9, .val = -1 };
    int64_t deadline_ns = timeout_ms >= 0 ? kd_net_now_ns() + timeout_ms * 1000000LL : 0;
    for (;;) {
        int cfd = accept(lfd, NULL, NULL);
        if (cfd >= 0) {
            int32_t nerr = kd_net_set_nonblock(cfd);
            if (nerr != 0) { (void)close(cfd); return (kd_io_res_i32){ .err = nerr, .val = -1 }; }
            kd_net_set_nodelay(cfd);
            return (kd_io_res_i32){ .err = 0, .val = (int32_t)cfd };
        }
        if (errno == EINTR) continue;
        if (errno == EAGAIN || errno == EWOULDBLOCK) {
            int64_t rem_ms = -1;
            if (timeout_ms >= 0) {
                int64_t rem_ns = deadline_ns - kd_net_now_ns();
                if (rem_ns <= 0) return (kd_io_res_i32){ .err = KD_NET_ETIMEDOUT, .val = -1 };
                rem_ms = (rem_ns + 999999LL) / 1000000LL;
            }
            int32_t werr = kd_net_wait_fd(lfd, POLLIN, rem_ms);
            if (werr != 0) return (kd_io_res_i32){ .err = werr, .val = -1 };
            continue;
        }
        return (kd_io_res_i32){ .err = errno ? errno : 5, .val = -1 };
    }
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_accept(int32_t lfd) {
    return kd_net_accept_impl(lfd, -1);
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_accept_timeout(int32_t lfd, uint32_t timeout_ms) {
    return kd_net_accept_impl(lfd, (int64_t)timeout_ms);
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_dial_timeout(kd_str_t addr, uint32_t timeout_ms) {
    kd_net_addr sa;
    int32_t perr = kd_net_parse_addr(addr, &sa);
    if (perr != 0) return (kd_io_res_i32){ .err = perr, .val = -1 };
    int fd = socket(sa.sa.sa_family, SOCK_STREAM, 0);
    if (fd < 0) return (kd_io_res_i32){ .err = errno ? errno : 5, .val = -1 };
    int32_t nerr = kd_net_set_nonblock(fd);
    if (nerr != 0) { (void)close(fd); return (kd_io_res_i32){ .err = nerr, .val = -1 }; }
    kd_net_set_nodelay(fd);
    int rc = connect(fd, &sa.sa, kd_net_addrlen(&sa));
    if (rc == 0) return (kd_io_res_i32){ .err = 0, .val = (int32_t)fd };
    if (errno != EINPROGRESS) {
        int e = errno ? errno : 5;
        (void)close(fd);
        return (kd_io_res_i32){ .err = e, .val = -1 };
    }
    int32_t werr = kd_net_wait_fd(fd, POLLOUT, timeout_ms);
    if (werr != 0) { (void)close(fd); return (kd_io_res_i32){ .err = werr, .val = -1 }; }
    int so_err = 0;
    socklen_t slen = (socklen_t)sizeof(so_err);
    if (getsockopt(fd, SOL_SOCKET, SO_ERROR, &so_err, &slen) != 0) {
        int e = errno ? errno : 5;
        (void)close(fd);
        return (kd_io_res_i32){ .err = e, .val = -1 };
    }
    if (so_err != 0) { (void)close(fd); return (kd_io_res_i32){ .err = (int32_t)so_err, .val = -1 }; }
    return (kd_io_res_i32){ .err = 0, .val = (int32_t)fd };
}

[[maybe_unused]] static inline kd_io_res_i32 kd_net_dial(kd_str_t addr) {
    return kd_net_dial_timeout(addr, 5000);
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_read_impl(int32_t fd, uint8_t *buf, size_t len, int64_t timeout_ms) {
    if (fd < 0) return (kd_io_res_usize){ .err = 9, .val = 0 };
    if (len == 0) return (kd_io_res_usize){ .err = 0, .val = 0 };
    if (!buf) return (kd_io_res_usize){ .err = 22, .val = 0 };
    int64_t deadline_ns = timeout_ms >= 0 ? kd_net_now_ns() + timeout_ms * 1000000LL : 0;
    for (;;) {
        ssize_t n = read(fd, buf, len);
        if (n >= 0) return (kd_io_res_usize){ .err = 0, .val = (size_t)n };
        if (errno == EINTR) continue;
        if (errno == EAGAIN || errno == EWOULDBLOCK) {
            int64_t rem_ms = -1;
            if (timeout_ms >= 0) {
                int64_t rem_ns = deadline_ns - kd_net_now_ns();
                if (rem_ns <= 0) return (kd_io_res_usize){ .err = KD_NET_ETIMEDOUT, .val = 0 };
                rem_ms = (rem_ns + 999999LL) / 1000000LL;
            }
            int32_t werr = kd_net_wait_fd(fd, POLLIN, rem_ms);
            if (werr != 0) return (kd_io_res_usize){ .err = werr, .val = 0 };
            continue;
        }
        return (kd_io_res_usize){ .err = errno ? errno : 5, .val = 0 };
    }
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_read(int32_t fd, uint8_t *buf, size_t len) {
    return kd_net_read_impl(fd, buf, len, -1);
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_read_timeout(int32_t fd, uint8_t *buf, size_t len, uint32_t timeout_ms) {
    return kd_net_read_impl(fd, buf, len, (int64_t)timeout_ms);
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_write_impl(int32_t fd, const uint8_t *data, size_t len, int64_t ms) {
    if (fd < 0) return (kd_io_res_usize){ .err = 9, .val = 0 };
    if (len == 0) return (kd_io_res_usize){ .err = 0, .val = 0 };
    if (!data) return (kd_io_res_usize){ .err = 22, .val = 0 };
    int64_t deadline = ms < 0 ? 0 : kd_net_now_ns() + ms*1000000LL;
    int sflags = 0;
#ifdef MSG_NOSIGNAL
    sflags |= MSG_NOSIGNAL;
#endif
    size_t off = 0;
    while (off < len) {
        ssize_t n = send(fd, data + off, len - off, sflags);
        if (n > 0) { off += (size_t)n; continue; }
        if (n == 0) return (kd_io_res_usize){ .err = 32, .val = off }; /* EPIPE */
        if (errno == EINTR) continue;
        if (errno == EAGAIN || errno == EWOULDBLOCK) {
            int64_t rem = deadline-kd_net_now_ns();
            if (ms >= 0 && rem <= 0) return (kd_io_res_usize){ .err = KD_NET_ETIMEDOUT, .val = off };
            int32_t werr = kd_net_wait_fd(fd, POLLOUT, ms < 0 ? -1 : (rem+999999)/1000000);
            if (werr != 0) return (kd_io_res_usize){ .err = werr, .val = off };
            continue;
        }
        return (kd_io_res_usize){ .err = errno ? errno : 5, .val = off };
    }
    return (kd_io_res_usize){ .err = 0, .val = off };
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_write(int32_t fd, const uint8_t *data, size_t len) {
    return kd_net_write_impl(fd, data, len, -1);
}

[[maybe_unused]] static inline kd_io_res_usize kd_net_write_timeout(int32_t fd, const uint8_t *data, size_t len, uint32_t ms) {
    return kd_net_write_impl(fd, data, len, ms);
}

` + netExtraRuntime + `
[[maybe_unused]] static inline void kd_net_close(int32_t fd) {
    if (fd < 0) return;
#ifdef KD_FIBER_NETPOLL
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    if (w && w->sched) {
        kd_fiber_sched_t *s = w->sched;
        KD_LOCK(s->park_mu);
        kd_netpoll_cancel(s, fd);
        for (kd_netpoll_fallback_t *f = s->fallback; f; f = f->next)
            if (f->fd == fd) f->fd = -1;
        (void)close(fd);
        KD_UNLOCK(s->park_mu);
        return;
    }
#endif
    (void)close(fd);
}
#else
[[maybe_unused]] static inline kd_io_res_i32 kd_net_udp_bind(kd_str_t addr) { (void)addr; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_net_dial_timeout(kd_str_t addr, uint32_t timeout_ms) { (void)addr; (void)timeout_ms; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_write_timeout(int32_t fd, const uint8_t *data, size_t len, uint32_t ms) { (void)fd; (void)data; (void)len; (void)ms; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_net_shutdown(int32_t fd, int32_t how) { (void)fd; (void)how; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_peer_addr(int32_t fd, uint8_t *dst, size_t cap) { (void)fd; (void)dst; (void)cap; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_udp_send_to(int32_t fd, kd_str_t addr, const uint8_t *data, size_t len) { (void)fd; (void)addr; (void)data; (void)len; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_udp_recv_from(int32_t fd, uint8_t *buf, size_t len, uint8_t *dst, size_t cap, uint32_t ms) { (void)fd; (void)buf; (void)len; (void)dst; (void)cap; (void)ms; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_poll(const int32_t *fds, size_t n, const uint16_t *events, size_t ne, uint16_t *out, size_t no, uint32_t ms) { (void)fds; (void)n; (void)events; (void)ne; (void)out; (void)no; (void)ms; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_rand_fill(uint8_t *dst, size_t len) { (void)dst; (void)len; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_net_listen(kd_str_t a) { (void)a; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_u16 kd_net_local_port(int32_t f) { (void)f; return (kd_io_res_u16){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_net_accept(int32_t f) { (void)f; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_net_accept_timeout(int32_t f, uint32_t t) { (void)f; (void)t; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_i32 kd_net_dial(kd_str_t a) { (void)a; return (kd_io_res_i32){ .err = 95, .val = -1 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_read(int32_t f, uint8_t *b, size_t l) { (void)f; (void)b; (void)l; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_read_timeout(int32_t f, uint8_t *b, size_t l, uint32_t t) { (void)f; (void)b; (void)l; (void)t; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline kd_io_res_usize kd_net_write(int32_t f, const uint8_t *d, size_t l) { (void)f; (void)d; (void)l; return (kd_io_res_usize){ .err = 95, .val = 0 }; }
[[maybe_unused]] static inline void kd_net_close(int32_t f) { (void)f; }
#endif
#endif /* KD_NEED_NET_IO */

`)
}

func (e *emitter) wrapIOResVal(ty ir.Type, rawCT, call string) string {
	if ty.Kind != ir.TypeResult || ty.Elem == nil || ty.Elem.Kind == ir.TypeVoid {
		return call
	}
	errCT := "int32_t"
	if ty.ErrType != nil {
		errCT = e.cType(*ty.ErrType)
	}
	return fmt.Sprintf("({ %s _kd_io = %s; (%s){ .err = (%s)_kd_io.err, .val = (%s)_kd_io.val }; })",
		rawCT, call, e.cType(ty), errCT, e.cType(*ty.Elem))
}

func (e *emitter) wrapIOResVoid(ty ir.Type, call string) string {
	if ty.Kind != ir.TypeResult {
		return call
	}
	errCT := "int32_t"
	if ty.ErrType != nil {
		errCT = e.cType(*ty.ErrType)
	}
	return fmt.Sprintf("({ kd_io_res_void _kd_io = %s; (%s){ .err = (%s)_kd_io.err }; })",
		call, e.cType(ty), errCT)
}

func (e *emitter) emitIOBufCall(fnName string, leadArgs []string, bufArgTy ir.Type, bufArg string, mutable bool, trailArgs ...string) string {
	ptrCast := "(const uint8_t *)"
	if mutable {
		ptrCast = "(uint8_t *)(uintptr_t)"
	}
	prefix := ""
	if len(leadArgs) > 0 {
		prefix = strings.Join(leadArgs, ", ") + ", "
	}
	suffix := ""
	if len(trailArgs) > 0 {
		suffix = ", " + strings.Join(trailArgs, ", ")
	}
	if bufArgTy.Kind == ir.TypeArray {
		return fmt.Sprintf("%s(%s%s(%s), sizeof(%s)%s)", fnName, prefix, ptrCast, bufArg, bufArg, suffix)
	}
	return fmt.Sprintf("({ %s _kd_iob = (%s); %s(%s%s_kd_iob.ptr, _kd_iob.len%s); })",
		e.cType(bufArgTy), bufArg, fnName, prefix, ptrCast, suffix)
}
