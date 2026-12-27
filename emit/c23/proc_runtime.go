package c23

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func procPrimitive(name string) bool {
	switch name {
	case "proc::run", "proc.run":
		return true
	}
	return false
}

// emitProcRunCall binds each argument once in source order and invokes kd_proc_run.
func (e *emitter) emitProcRunCall(x *ir.Call, args []string) string {
	var pre strings.Builder
	var fields []string

	// arg 0: bin (str)
	fields = append(fields, args[0])

	// arg 1: args ([]str or [N]str)
	tArgs := x.Args[1].Type()
	if tArgs.Kind == ir.TypeSlice {
		fmt.Fprintf(&pre, "%s _kd_pa=(%s); ", e.cType(tArgs), args[1])
		fields = append(fields, "_kd_pa.ptr", "_kd_pa.len")
	} else {
		fields = append(fields, fmt.Sprintf("(%s)", args[1]), fmt.Sprint(tArgs.ArrayLen))
	}

	// arg 2: stdin ([]u8 or [N]u8)
	tIn := x.Args[2].Type()
	if tIn.Kind == ir.TypeSlice {
		fmt.Fprintf(&pre, "%s _kd_pi=(%s); ", e.cType(tIn), args[2])
		fields = append(fields, "(const uint8_t *)(uintptr_t)_kd_pi.ptr", "_kd_pi.len")
	} else {
		fields = append(fields, fmt.Sprintf("(const uint8_t *)(uintptr_t)(%s)", args[2]), fmt.Sprint(tIn.ArrayLen))
	}

	// arg 3: mut out ([]mut u8 or [N]u8)
	tOut := x.Args[3].Type()
	if tOut.Kind == ir.TypeSlice {
		fmt.Fprintf(&pre, "%s _kd_po=(%s); ", e.cType(tOut), args[3])
		fields = append(fields, "(uint8_t *)(uintptr_t)_kd_po.ptr", "_kd_po.len")
	} else {
		fields = append(fields, fmt.Sprintf("(uint8_t *)(uintptr_t)(%s)", args[3]), fmt.Sprint(tOut.ArrayLen))
	}

	// arg 4: mut out_len (&mut usize)
	fields = append(fields, fmt.Sprintf("(size_t *)(uintptr_t)(%s)", args[4]))

	// arg 5: timeout_ms (i32)
	fields = append(fields, fmt.Sprintf("(int32_t)(%s)", args[5]))

	call := fmt.Sprintf("({ %skd_proc_run(%s); })", pre.String(), strings.Join(fields, ", "))
	return e.wrapIOResVal(x.Ty, "kd_io_res_i32", call)
}

// emitProcExecRuntime emits the opt-in, zero-heap, zero-shell fork+execv
// subprocess runner gated behind `#ifdef KD_NEED_PROC_EXEC`.
func emitProcExecRuntime(b *strings.Builder) {
	emitIOResultTypes(b)
	b.WriteString(`#define KD_NEED_PROC_EXEC 1
#ifdef KD_NEED_PROC_EXEC
#if !defined(_WIN32) && !defined(KD_FREESTANDING) && !defined(KD_NO_PROC)
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <signal.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#define KD_PROC_MAX_ARGS   32
#define KD_PROC_MAX_BIN    1024
#define KD_PROC_ARG_POOL   4096
#define KD_PROC_ETIMEDOUT  110
#define KD_PROC_EOPNOTSUPP 95

[[maybe_unused]] static inline int64_t kd_proc_now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000LL + (int64_t)(ts.tv_nsec / 1000000LL);
}

[[maybe_unused]] static inline kd_io_res_i32 kd_proc_run(
    kd_str_t bin,
    const kd_str_t *args, size_t argc,
    const uint8_t *in_ptr, size_t in_len,
    uint8_t *out_ptr, size_t out_cap,
    size_t *out_len,
    int32_t timeout_ms
) {
    if (out_len) *out_len = 0;
    if (!bin.ptr || bin.len == 0 || bin.len >= KD_PROC_MAX_BIN) {
        return (kd_io_res_i32){ .err = 22 /* EINVAL */, .val = -1 };
    }
    if (argc > KD_PROC_MAX_ARGS) {
        return (kd_io_res_i32){ .err = 7 /* E2BIG */, .val = -1 };
    }
    if (timeout_ms < 0) {
        return (kd_io_res_i32){ .err = 22 /* EINVAL */, .val = -1 };
    }
    char bin_buf[KD_PROC_MAX_BIN];
    for (size_t i = 0; i < bin.len; ++i) {
        if (bin.ptr[i] == 0) return (kd_io_res_i32){ .err = 22 /* EINVAL */, .val = -1 };
        bin_buf[i] = (char)bin.ptr[i];
    }
    bin_buf[bin.len] = '\0';

    char arg_pool[KD_PROC_ARG_POOL];
    char *argv[KD_PROC_MAX_ARGS + 2];
    argv[0] = bin_buf;
    size_t pool_used = 0;
    for (size_t i = 0; i < argc; ++i) {
        kd_str_t a = args[i];
        if (a.len > 0 && !a.ptr) return (kd_io_res_i32){ .err = 22 /* EINVAL */, .val = -1 };
        if (pool_used + a.len + 1 > KD_PROC_ARG_POOL) {
            return (kd_io_res_i32){ .err = 7 /* E2BIG */, .val = -1 };
        }
        argv[i + 1] = arg_pool + pool_used;
        for (size_t j = 0; j < a.len; ++j) {
            if (a.ptr[j] == 0) return (kd_io_res_i32){ .err = 22 /* EINVAL */, .val = -1 };
            arg_pool[pool_used++] = (char)a.ptr[j];
        }
        arg_pool[pool_used++] = '\0';
    }
    argv[argc + 1] = NULL;

    int in_pipe[2] = { -1, -1 };
    int out_pipe[2] = { -1, -1 };
    if (pipe(in_pipe) != 0) {
        return (kd_io_res_i32){ .err = errno ? errno : 5, .val = -1 };
    }
    if (pipe(out_pipe) != 0) {
        int e = errno ? errno : 5;
        close(in_pipe[0]);
        close(in_pipe[1]);
        return (kd_io_res_i32){ .err = e, .val = -1 };
    }

    pid_t pid = fork();
    if (pid < 0) {
        int e = errno ? errno : 11;
        close(in_pipe[0]);
        close(in_pipe[1]);
        close(out_pipe[0]);
        close(out_pipe[1]);
        return (kd_io_res_i32){ .err = e, .val = -1 };
    }
    if (pid == 0) {
        /* Child: wire stdin and merged stdout+stderr, close pipe ends, execv directly (no shell). */
        if (dup2(in_pipe[0], 0) < 0) _exit(127);
        if (dup2(out_pipe[1], 1) < 0) _exit(127);
        if (dup2(out_pipe[1], 2) < 0) _exit(127);
        close(in_pipe[0]);
        close(in_pipe[1]);
        close(out_pipe[0]);
        close(out_pipe[1]);
        execv(bin_buf, argv);
        _exit(127);
    }

    close(in_pipe[0]);
    close(out_pipe[1]);

    int in_fd = in_pipe[1];
    int out_fd = out_pipe[0];
    int fl;
    fl = fcntl(in_fd, F_GETFL, 0);
    if (fl >= 0) (void)fcntl(in_fd, F_SETFL, fl | O_NONBLOCK);
    fl = fcntl(out_fd, F_GETFL, 0);
    if (fl >= 0) (void)fcntl(out_fd, F_SETFL, fl | O_NONBLOCK);

    if (in_len == 0 || !in_ptr) {
        close(in_fd);
        in_fd = -1;
    }

    size_t in_off = 0;
    size_t written = 0;
    int64_t limit_ms = timeout_ms > 0 ? (int64_t)timeout_ms : 30000LL;
    int64_t deadline = kd_proc_now_ms() + limit_ms;
    int timed_out = 0;
    uint8_t discard[256];

    while (in_fd >= 0 || out_fd >= 0) {
        int64_t rem = deadline - kd_proc_now_ms();
        if (rem <= 0) {
            timed_out = 1;
            break;
        }
        struct pollfd pfds[2];
        int nfds = 0;
        int in_idx = -1;
        int out_idx = -1;
        if (in_fd >= 0) {
            in_idx = nfds;
            pfds[nfds].fd = in_fd;
            pfds[nfds].events = POLLOUT;
            pfds[nfds].revents = 0;
            nfds++;
        }
        if (out_fd >= 0) {
            out_idx = nfds;
            pfds[nfds].fd = out_fd;
            pfds[nfds].events = POLLIN;
            pfds[nfds].revents = 0;
            nfds++;
        }
        int pr = poll(pfds, (nfds_t)nfds, (int)(rem > 2147483647LL ? 2147483647 : rem));
        if (pr < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (pr == 0) {
            timed_out = 1;
            break;
        }
        if (in_idx >= 0 && pfds[in_idx].revents != 0) {
            if (pfds[in_idx].revents & (POLLERR | POLLHUP | POLLNVAL)) {
                close(in_fd);
                in_fd = -1;
            } else if (pfds[in_idx].revents & POLLOUT) {
                sigset_t pset, oldset;
                sigemptyset(&pset);
                sigaddset(&pset, SIGPIPE);
                sigprocmask(SIG_BLOCK, &pset, &oldset);
                ssize_t nw = write(in_fd, in_ptr + in_off, in_len - in_off);
                int werr = errno;
                if (nw < 0 && werr == EPIPE) {
                    struct timespec zts = { 0, 0 };
                    while (sigtimedwait(&pset, NULL, &zts) > 0) {}
                }
                sigprocmask(SIG_SETMASK, &oldset, NULL);
                if (nw > 0) {
                    in_off += (size_t)nw;
                    if (in_off >= in_len) {
                        close(in_fd);
                        in_fd = -1;
                    }
                } else if (nw < 0 && werr != EAGAIN && werr != EWOULDBLOCK && werr != EINTR) {
                    close(in_fd);
                    in_fd = -1;
                }
            }
        }
        if (out_idx >= 0 && (pfds[out_idx].revents & (POLLIN | POLLHUP | POLLERR | POLLNVAL))) {
            for (;;) {
                ssize_t nr;
                if (out_ptr && written < out_cap) {
                    nr = read(out_fd, out_ptr + written, out_cap - written);
                } else {
                    nr = read(out_fd, discard, sizeof(discard));
                }
                if (nr > 0) {
                    if (out_ptr && written < out_cap) {
                        written += (size_t)nr;
                    }
                } else if (nr == 0) {
                    close(out_fd);
                    out_fd = -1;
                    break;
                } else if (errno == EAGAIN || errno == EWOULDBLOCK) {
                    break;
                } else if (errno == EINTR) {
                    continue;
                } else {
                    close(out_fd);
                    out_fd = -1;
                    break;
                }
            }
        }
    }

    if (in_fd >= 0) close(in_fd);
    if (out_fd >= 0) close(out_fd);

    int status = 0;
    if (timed_out) {
        (void)kill(pid, SIGKILL);
        while (waitpid(pid, &status, 0) < 0 && errno == EINTR) {}
        if (out_len) *out_len = written;
        return (kd_io_res_i32){ .err = KD_PROC_ETIMEDOUT, .val = -1 };
    }
    while (waitpid(pid, &status, 0) < 0 && errno == EINTR) {}
    if (out_len) *out_len = written;
    int32_t code = WIFEXITED(status) ? WEXITSTATUS(status) : (WIFSIGNALED(status) ? (128 + WTERMSIG(status)) : -1);
    return (kd_io_res_i32){ .err = 0, .val = code };
}
#else
[[maybe_unused]] static inline kd_io_res_i32 kd_proc_run(
    kd_str_t bin,
    const kd_str_t *args, size_t argc,
    const uint8_t *in_ptr, size_t in_len,
    uint8_t *out_ptr, size_t out_cap,
    size_t *out_len,
    int32_t timeout_ms
) {
    (void)bin; (void)args; (void)argc;
    (void)in_ptr; (void)in_len;
    (void)out_ptr; (void)out_cap; (void)timeout_ms;
    if (out_len) *out_len = 0;
    return (kd_io_res_i32){ .err = 95 /* EOPNOTSUPP */, .val = -1 };
}
#endif
#endif /* KD_NEED_PROC_EXEC */

`)
}
