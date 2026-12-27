package c23

import (
	"fmt"
	"strings"
)

// FiberBudget configures the static zero-heap-allocation slab bounds for the
// uncolored cooperative M:N fiber runtime (`@budget(threads = M, stack = K)`).
type FiberBudget struct {
	MaxFibers     int  // Maximum concurrent live fiber slots in static slab (default 1024).
	StackBytes    int  // Fixed stack size per fiber in bytes, 16-byte aligned (default 4096).
	WorkerThreads int  // Worker count from `@budget(threads = M)` (default 1).
	NetPoll       bool // Include Linux socket waits for programs using net.*.
	Observe       bool // Instrument dispatch, blocking, steals and fiber-local profiled stacks.
}

func normalizeFiberBudget(b FiberBudget) FiberBudget {
	if b.MaxFibers <= 0 {
		b.MaxFibers = 1024
	}
	if b.StackBytes <= 0 {
		b.StackBytes = 4096
	}
	// Round up to 16-byte System V stack alignment.
	if rem := b.StackBytes % 16; rem != 0 {
		b.StackBytes += 16 - rem
	}
	if b.StackBytes < 1024 {
		b.StackBytes = 1024
	}
	b.WorkerThreads = min(64, max(1, b.WorkerThreads))
	return b
}

// EmitFiberRuntimeC23 emits a bounded cooperative scheduler. Select the worker
// implementation here so single-worker programs need no threading support.
func EmitFiberRuntimeC23(budget FiberBudget) string {
	budget = normalizeFiberBudget(budget)
	multi := budget.WorkerThreads > 1
	var b strings.Builder
	b.WriteString(`#ifndef KD_FIBER_RUNTIME_INCLUDED
#define KD_FIBER_RUNTIME_INCLUDED 1
#include <stdint.h>
#include <stddef.h>
#include <stdbool.h>
#include <string.h>
#include <time.h>
#if defined(__linux__)
#include <sys/syscall.h>
#include <unistd.h>
#endif
`)
	if budget.NetPoll {
		b.WriteString(fiberNetPollTypesC)
	}
	if multi {
		b.WriteString(`#define KUDA_NEED_CONCURRENCY 1
#include <pthread.h>
#include <stdatomic.h>
#define KD_CANCEL_WAKE(f) atomic_store(&(f)->sched_flag, 1u)
#define KD_LOCK(m) pthread_mutex_lock(&(m))
#define KD_UNLOCK(m) pthread_mutex_unlock(&(m))
typedef _Atomic uint32_t kd_fiber_done_t;
#define kd_fiber_done_load(p) atomic_load_explicit((p), memory_order_acquire)
#define kd_fiber_done_store(p,v) atomic_store_explicit((p),(v),memory_order_release)
#define kd_fiber_atomic_inc_u32(p) ((void)atomic_fetch_add_explicit((p),1u,memory_order_acq_rel))
`)
	} else {
		b.WriteString(`#define KD_LOCK(m) ((void)0)
#define KD_UNLOCK(m) ((void)0)
#define KD_CANCEL_WAKE(f) ((void)0)
typedef uint32_t kd_fiber_done_t;
#define kd_fiber_done_load(p) (*(p))
#define kd_fiber_done_store(p,v) (*(p) = (v))
#define kd_fiber_atomic_inc_u32(p) (++*(p))
`)
	}
	fmt.Fprintf(&b, `enum {
    KD_FIBER_MAX_SLOTS      = %du,
    KD_FIBER_STACK_BYTES    = %du,
    KD_FIBER_WORKER_THREADS = %du,
    KD_FIBER_FREE = 0, KD_FIBER_READY, KD_FIBER_RUNNING, KD_FIBER_SLEEPING,
    KD_FIBER_WAIT_CHAN, KD_FIBER_DONE, KD_FIBER_JOIN,
    KD_POST_YIELD, KD_POST_PARK, KD_POST_DONE,
    KD_FIBER_ALT_RECV = 1, KD_FIBER_ALT_SEND = 2,
    KD_FIBER_ALT_TIMEOUT = -2, KD_FIBER_ALT_NONE = -1
};
#define KD_FIBER_STACK_CANARY 0x4B55444153544B21ULL
typedef struct kd_fiber_sched kd_fiber_sched_t;
typedef void (*kd_fiber_fn_t)(kd_fiber_sched_t *, void *);
typedef struct {
    uint64_t sp, bp, r1, r2, r3, r4, r5, ip;
#if defined(__aarch64__)
    uint64_t saved[14];
#endif
} kd_fiber_ctx_t;
#if defined(__x86_64__)
_Static_assert(offsetof(kd_fiber_ctx_t, sp) == 0, "kd_fiber_ctx_t.sp offset");
_Static_assert(offsetof(kd_fiber_ctx_t, bp) == 8, "kd_fiber_ctx_t.bp offset");
_Static_assert(offsetof(kd_fiber_ctx_t, r1) == 16, "kd_fiber_ctx_t.r1 offset");
_Static_assert(offsetof(kd_fiber_ctx_t, r2) == 24, "kd_fiber_ctx_t.r2 offset");
_Static_assert(offsetof(kd_fiber_ctx_t, r3) == 32, "kd_fiber_ctx_t.r3 offset");
_Static_assert(offsetof(kd_fiber_ctx_t, r4) == 40, "kd_fiber_ctx_t.r4 offset");
_Static_assert(offsetof(kd_fiber_ctx_t, r5) == 48, "kd_fiber_ctx_t.r5 offset");
_Static_assert(offsetof(kd_fiber_ctx_t, ip) == 56, "kd_fiber_ctx_t.ip offset");
_Static_assert(sizeof(kd_fiber_ctx_t) == 64, "kd_fiber_ctx_t x86_64 size");
#elif defined(__aarch64__)
_Static_assert(offsetof(kd_fiber_ctx_t, sp) == 0, "kd_fiber_ctx_t.sp offset");
_Static_assert(offsetof(kd_fiber_ctx_t, bp) == 8, "kd_fiber_ctx_t.bp offset");
_Static_assert(offsetof(kd_fiber_ctx_t, ip) == 56, "kd_fiber_ctx_t.ip offset");
_Static_assert(sizeof(kd_fiber_ctx_t) >= 176, "kd_fiber_ctx_t aarch64 size");
#endif

typedef struct {
    kd_fiber_ctx_t ctx;
    kd_fiber_fn_t fn;
    void *arg;
    int64_t wake_ns;
    const kd_fiber_done_t *join_count;
    uint32_t join_target, state;
`, budget.MaxFibers, budget.StackBytes, budget.WorkerThreads)
	if budget.Observe {
		b.WriteString("    kd_shadow *trace;\n")
	}
	if multi {
		b.WriteString("    _Atomic uint32_t sched_flag; /* 0 off CPU, 1 running, 2 wake pending */\n")
	} else {
		b.WriteString("    int32_t next_ready;\n")
	}
	b.WriteString(`} kd_fiber_t;

typedef struct {
    kd_fiber_ctx_t sched_ctx;
    kd_fiber_sched_t *sched;
`)
	if multi {
		b.WriteString(`    pthread_t thread;
    _Atomic int64_t top, bottom;
    _Atomic int32_t deque[KD_FIBER_MAX_SLOTS];
`)
	}
	b.WriteString(`    int32_t cur_id, post_id, post_op;
    uint32_t index, executed;
} kd_fiber_worker_t;

struct kd_fiber_sched {
    kd_fiber_worker_t workers[KD_FIBER_WORKER_THREADS];
    kd_fiber_t slots[KD_FIBER_MAX_SLOTS];
    uint32_t worker_count, workers_used, active_count, completed_count, stack_overflows;
    uint64_t steals, yield_count;
    uint32_t io_uring_active;
    int32_t io_ring_fd, free_cursor;
`)
	if multi {
		b.WriteString(`    pthread_mutex_t park_mu;
    pthread_cond_t park_cv;
    uint32_t busy_workers, ready_count, stop;
`)
	} else {
		b.WriteString("    int32_t ready_head, ready_tail;\n")
	}
	if budget.NetPoll {
		b.WriteString(`#if defined(__linux__)
    int epfd, wake_efd;
    bool poller_sleeping;
    uint32_t net_waiting, net_generation;
    kd_netpoll_waiter_t waiters[KD_NETPOLL_MAX_WAITERS];
    kd_netpoll_fallback_t *fallback;
#endif
`)
	}
	b.WriteString(`    uint8_t stacks[KD_FIBER_MAX_SLOTS][KD_FIBER_STACK_BYTES];
};

#if defined(__FTLC__) && defined(__x86_64__)
static uint64_t kd_fiber_tramp_ip;
static volatile int kd_fiber_capturing;
#endif
static void kd_fiber_trampoline(void);

#if defined(__x86_64__)
#if defined(_WIN32)
/* Use the register convention below and let the caller preserve Win64 saves. */
__attribute__((sysv_abi))
#endif
__attribute__((naked, noinline)) static void kd_fiber_swap([[maybe_unused]] kd_fiber_ctx_t *from, [[maybe_unused]] const kd_fiber_ctx_t *to) {
    __asm__(
        "leaq 8(%rsp), %rax\n\t"
        "movq %rax, 0(%rdi)\n\t"
        "movq %rbp, 8(%rdi)\n\t"
        "movq %rbx, 16(%rdi)\n\t"
        "movq %r12, 24(%rdi)\n\t"
        "movq %r13, 32(%rdi)\n\t"
        "movq %r14, 40(%rdi)\n\t"
        "movq %r15, 48(%rdi)\n\t"
        "movq (%rsp), %rax\n\t"
        "movq %rax, 56(%rdi)\n\t"
        "movq 0(%rsi), %rsp\n\t"
        "movq 8(%rsi), %rbp\n\t"
        "movq 16(%rsi), %rbx\n\t"
        "movq 24(%rsi), %r12\n\t"
        "movq 32(%rsi), %r13\n\t"
        "movq 40(%rsi), %r14\n\t"
        "movq 48(%rsi), %r15\n\t"
        "jmp *56(%rsi)\n\t"
    );
}
#elif defined(__aarch64__)
__attribute__((naked, noinline)) static void kd_fiber_swap([[maybe_unused]] kd_fiber_ctx_t *from, [[maybe_unused]] const kd_fiber_ctx_t *to) {
    __asm__(
        "mov x9, sp\n\t"
        "stp x9, x29, [x0, #0]\n\t"
        "stp x19, x20, [x0, #16]\n\t"
        "stp x21, x22, [x0, #32]\n\t"
        "stp x23, x30, [x0, #48]\n\t"
        "stp x24, x25, [x0, #64]\n\t"
        "stp x26, x27, [x0, #80]\n\t"
        "str x28, [x0, #96]\n\t"
        "stp d8, d9, [x0, #112]\n\t"
        "stp d10, d11, [x0, #128]\n\t"
        "stp d12, d13, [x0, #144]\n\t"
        "stp d14, d15, [x0, #160]\n\t"
        "ldp x9, x29, [x1, #0]\n\t"
        "mov sp, x9\n\t"
        "ldp x19, x20, [x1, #16]\n\t"
        "ldp x21, x22, [x1, #32]\n\t"
        "ldp x23, x30, [x1, #48]\n\t"
        "ldp x24, x25, [x1, #64]\n\t"
        "ldp x26, x27, [x1, #80]\n\t"
        "ldr x28, [x1, #96]\n\t"
        "ldp d8, d9, [x1, #112]\n\t"
        "ldp d10, d11, [x1, #128]\n\t"
        "ldp d12, d13, [x1, #144]\n\t"
        "ldp d14, d15, [x1, #160]\n\t"
        "ret\n\t"
    );
}
#else
static void kd_fiber_swap(kd_fiber_ctx_t *from, const kd_fiber_ctx_t *to) { (void)from; (void)to; }
#endif

[[maybe_unused]] static inline int64_t kd_fiber_now_ns(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

[[maybe_unused]] static inline void kd_fiber_park_wait_ns(kd_fiber_sched_t *s, int64_t delta_ns) {
    (void)s;
    if (delta_ns <= 0) return;
    struct timespec ts = { delta_ns / 1000000000LL, delta_ns % 1000000000LL };
    (void)nanosleep(&ts, NULL);
}

`)
	if budget.NetPoll {
		b.WriteString(fiberNetPollInitC)
	}
	if multi {
		emitFiberStealing(&b, budget.NetPoll)
	} else {
		b.WriteString(fiberSingleC)
	}
	b.WriteString(`
[[maybe_unused]] static inline int32_t kd_fiber_cur_id(kd_fiber_sched_t *s) {
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    return w && w->sched == s ? w->cur_id : -1;
}

[[maybe_unused]] static inline void kd_fiber_init(kd_fiber_sched_t *s) {
    s->free_cursor = 0;
    s->active_count = s->completed_count = s->stack_overflows = 0u;
    s->worker_count = KD_FIBER_WORKER_THREADS;
    s->workers_used = 0u;
    s->steals = s->yield_count = 0u;
    s->io_ring_fd = -1;
    s->io_uring_active = 0;
    for (uint32_t i = 0; i < KD_FIBER_MAX_SLOTS; ++i) s->slots[i].state = KD_FIBER_FREE;
    for (uint32_t i = 0; i < KD_FIBER_WORKER_THREADS; ++i) {
        kd_fiber_worker_t *w = &s->workers[i];
        w->index = i;
        w->sched = s;
        w->cur_id = -1;
        w->executed = 0;
        w->post_op = 0;
`)
	if multi {
		b.WriteString(`        atomic_store(&w->top, 0);
        atomic_store(&w->bottom, 0);
    }
    pthread_once(&kd_fiber_tls_once, kd_fiber_tls_init);
    pthread_mutex_init(&s->park_mu, NULL);
    pthread_cond_init(&s->park_cv, NULL);
    s->ready_count = s->busy_workers = s->stop = 0;
`)
	} else {
		b.WriteString(`    }
    s->ready_head = s->ready_tail = -1;
#if defined(__FTLC__) && defined(__x86_64__)
    kd_fiber_capturing = 1;
    kd_fiber_trampoline();
#endif
`)
	}
	if budget.NetPoll {
		b.WriteString(`#if defined(__linux__)
    kd_netpoll_init(s);
#endif
`)
	}
	b.WriteString(`#if defined(__linux__) && defined(SYS_io_uring_setup) && defined(KD_ENABLE_IO_URING)
    uint8_t params[120] = {0};
    long fd = syscall(SYS_io_uring_setup, 64, params);
    if (fd >= 0) { s->io_ring_fd = (int32_t)fd; s->io_uring_active = 1; }
#endif
}

[[maybe_unused]] static inline void kd_fiber_shutdown(kd_fiber_sched_t *s) {
    if (!s) return;
#if defined(__linux__)
`)
	if budget.NetPoll {
		b.WriteString("    kd_netpoll_shutdown(s);\n")
	}
	b.WriteString(`    if (s->io_ring_fd >= 0) { close(s->io_ring_fd); s->io_ring_fd = -1; s->io_uring_active = 0; }
#endif
`)
	if multi {
		b.WriteString(`    pthread_cond_destroy(&s->park_cv);
    pthread_mutex_destroy(&s->park_mu);
`)
	}
	b.WriteString(`}

/* A suspended call may return on a different worker. Never reuse the old TLS value. */
__attribute__((noinline)) static void kd_fiber_suspend(kd_fiber_sched_t *s, int32_t op) {
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    uint64_t canary;
    memcpy(&canary, &s->stacks[w->cur_id][0], sizeof(canary));
    if (canary != KD_FIBER_STACK_CANARY) {
#ifdef KD_HAS_TRAP
        kd_trap(75); /* EOVERFLOW */
#else
        __builtin_trap();
#endif
    }
    w->post_op = op;
    w->post_id = w->cur_id;
`)
	if budget.Observe {
		b.WriteString(`    uint64_t since = KD_MODE == KD_BLOCK && op == KD_POST_PARK ? kd_tick() : 0;
`)
	}
	b.WriteString(`    kd_fiber_swap(&s->slots[w->cur_id].ctx, &w->sched_ctx);
`)
	if budget.Observe {
		b.WriteString(`    if (since) kd_record_event(KD_BLOCK, kd_tick() - since, 0);
`)
	}
	b.WriteString(`    (void)kd_fiber_get_worker();
}

__attribute__((noinline)) static void kd_fiber_run_current(void) {
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    kd_fiber_sched_t *s = w->sched;
    kd_fiber_t *f = &s->slots[w->cur_id];
    f->fn(s, f->arg);
    kd_fiber_suspend(s, KD_POST_DONE);
    __builtin_trap();
}

__attribute__((noinline)) static void kd_fiber_trampoline(void) {
#if defined(__FTLC__) && defined(__x86_64__)
    if (kd_fiber_capturing) {
        uint64_t rip = 0;
        __asm__ volatile("leaq 1f(%%rip), %0\n\t1:" : "=r"(rip));
        if (kd_fiber_capturing) {
            kd_fiber_tramp_ip = rip;
            kd_fiber_capturing = 0;
            return;
        }
    }
#endif
    kd_fiber_run_current();
}

[[maybe_unused]] static inline int32_t kd_fiber_spawn(kd_fiber_sched_t *s, kd_fiber_fn_t fn, void *arg) {
    if (!s || !fn) return -1;
    KD_LOCK(s->park_mu);
    int32_t id = -1;
    for (uint32_t n = 0; n < KD_FIBER_MAX_SLOTS; n++) {
        int32_t cand = (int32_t)(((uint32_t)s->free_cursor + n) % KD_FIBER_MAX_SLOTS);
        if (s->slots[cand].state == KD_FIBER_FREE || s->slots[cand].state == KD_FIBER_DONE) {
            id = cand;
            s->free_cursor = (int32_t)(((uint32_t)cand + 1u) % KD_FIBER_MAX_SLOTS);
            break;
        }
    }
    if (id < 0) { KD_UNLOCK(s->park_mu); return -1; }
    uint64_t canary = KD_FIBER_STACK_CANARY;
    memcpy(&s->stacks[id][0], &canary, sizeof(canary));
    uintptr_t top = (uintptr_t)(&s->stacks[id][KD_FIBER_STACK_BYTES]);
    top &= ~(uintptr_t)15u;
    kd_fiber_t *f = &s->slots[id];
`)
	if budget.Observe {
		b.WriteString(`    f->trace = NULL;
`)
	}
	b.WriteString(`    memset(&f->ctx, 0, sizeof(f->ctx));
#if defined(__FTLC__) && defined(__x86_64__)
    f->ctx.bp = (uint64_t)top;
    f->ctx.sp = (uint64_t)(top - 128u);
    f->ctx.ip = kd_fiber_tramp_ip;
#else
#if defined(__x86_64__)
    top -= 8u; /* AMD64 entry expects rsp % 16 == 8 */
#if defined(_WIN32)
    top -= 32u; /* Win64 home space */
#endif
#endif
    f->ctx.sp = (uint64_t)top;
    f->ctx.ip = (uint64_t)(uintptr_t)kd_fiber_trampoline;
#endif
    f->fn = fn;
    f->arg = arg;
    f->wake_ns = 0;
    s->active_count++;
    kd_fiber_push_ready(s, id);
    KD_UNLOCK(s->park_mu);
    return id;
}

[[maybe_unused]] static inline void kd_fiber_yield(kd_fiber_sched_t *s) {
    if (kd_fiber_cur_id(s) >= 0) kd_fiber_suspend(s, KD_POST_YIELD);
}

static inline void kd_fiber_prepare_wait(kd_fiber_sched_t *s, int32_t id, int64_t deadline) {
    KD_LOCK(s->park_mu);
    s->slots[id].wake_ns = deadline;
    s->slots[id].state = deadline ? KD_FIBER_SLEEPING : KD_FIBER_WAIT_CHAN;
`)
	if budget.NetPoll && multi {
		b.WriteString(`#if defined(__linux__)
    if (deadline) kd_netpoll_notify(s);
#endif
`)
	}
	b.WriteString(`    KD_UNLOCK(s->park_mu);
}

[[maybe_unused]] static inline void kd_fiber_timeout(kd_fiber_sched_t *s, int64_t wait_ns) {
    int32_t id = kd_fiber_cur_id(s);
    if (id < 0 || wait_ns <= 0) return;
    kd_fiber_prepare_wait(s, id, kd_fiber_now_ns() + wait_ns);
    kd_fiber_suspend(s, KD_POST_PARK);
}

/* Called under park_mu. Only the scheduler may publish a stack still on CPU. */
static inline bool kd_fiber_wake_id(kd_fiber_sched_t *s, int32_t id) {
    kd_fiber_t *f = &s->slots[id];
    if (f->state != KD_FIBER_WAIT_CHAN && f->state != KD_FIBER_SLEEPING && f->state != KD_FIBER_JOIN) return false;
`)
	if multi {
		b.WriteString(`    uint32_t expected = 1;
    if (atomic_compare_exchange_strong(&f->sched_flag, &expected, 2u)) {
        f->state = KD_FIBER_RUNNING;
        return true;
    }
`)
	} else {
		b.WriteString("    if (id == kd_fiber_cur_id(s)) return false;\n")
	}
	b.WriteString(`    kd_fiber_push_ready(s, id);
    return true;
}

`)
	if budget.NetPoll {
		b.WriteString(fiberNetPollC)
	}
	b.WriteString(`static inline int64_t kd_fiber_scan(kd_fiber_sched_t *s) {
    int64_t now = kd_fiber_now_ns(), earliest = 0;
    for (uint32_t i = 0; i < KD_FIBER_MAX_SLOTS; ++i) {
        kd_fiber_t *f = &s->slots[i];
        if (f->state == KD_FIBER_SLEEPING) {
            if (now >= f->wake_ns) kd_fiber_wake_id(s, (int32_t)i);
            else if (!earliest || f->wake_ns < earliest) earliest = f->wake_ns;
        } else if (f->state == KD_FIBER_JOIN && kd_fiber_done_load(f->join_count) >= f->join_target) {
            kd_fiber_wake_id(s, (int32_t)i);
        }
    }
    return earliest;
}

/* Enter and leave with park_mu held. Only the fiber body runs unlocked. */
static inline void kd_fiber_dispatch(kd_fiber_worker_t *w, int32_t id) {
    kd_fiber_sched_t *s = w->sched;
    kd_fiber_t *f = &s->slots[id];
    w->cur_id = id;
    w->executed = 1;
    f->state = KD_FIBER_RUNNING;
`)
	if multi {
		b.WriteString(`    atomic_store(&f->sched_flag, 1u);
    --s->ready_count;
    ++s->busy_workers;
`)
	}
	b.WriteString(`    KD_UNLOCK(s->park_mu);
`)
	if budget.Observe {
		b.WriteString(`    kd_shadow *saved = atomic_exchange(&kd_top, f->trace);
    kd_record_event(KD_FIBER, 1, 0);
`)
	}
	b.WriteString(`    kd_fiber_swap(&w->sched_ctx, &f->ctx);
`)
	if budget.Observe {
		b.WriteString(`    f->trace = atomic_exchange(&kd_top, saved);
`)
	}
	b.WriteString(`    w = kd_fiber_get_worker();
    KD_LOCK(s->park_mu);
    w->cur_id = -1;
    id = w->post_id;
    f = &s->slots[id];
`)
	if multi {
		b.WriteString(`    --s->busy_workers;
    uint32_t prev = atomic_exchange_explicit(&f->sched_flag, 0u, memory_order_acq_rel);
`)
	} else {
		b.WriteString("    const uint32_t prev = 1;\n")
	}
	b.WriteString(`    if (w->post_op == KD_POST_DONE) {
        uint64_t canary;
        memcpy(&canary, &s->stacks[id][0], sizeof(canary));
        if (canary != KD_FIBER_STACK_CANARY) ++s->stack_overflows;
        f->state = KD_FIBER_DONE;
        ++s->completed_count;
        --s->active_count;
`)
	if multi {
		b.WriteString("        if (!s->active_count) pthread_cond_broadcast(&s->park_cv);\n")
	}
	b.WriteString(`    } else {
        ++s->yield_count;
        if (w->post_op == KD_POST_YIELD || prev == 2u) kd_fiber_push_ready(s, id);
    }
`)
	if budget.NetPoll {
		b.WriteString(`#if defined(__linux__)
    if (s->net_waiting && !s->poller_sleeping && (s->yield_count + s->completed_count) % 32u == 0)
        kd_netpoll_run(s, 0, false);
#endif
`)
	}
	b.WriteString(`}

[[maybe_unused]] static inline uint32_t kd_fiber_overflows(kd_fiber_sched_t *s) {
    KD_LOCK(s->park_mu);
    uint32_t count = s->stack_overflows;
    KD_UNLOCK(s->park_mu);
    return count;
}

`)
	if multi {
		emitFiberWorkers(&b, budget.NetPoll, budget.Observe)
	} else {
		b.WriteString(`[[maybe_unused]] static inline void kd_fiber_run(kd_fiber_sched_t *s) {
    kd_fiber_active_sched = s;
    while (s->active_count) {
        if (s->ready_head < 0) {
            int64_t earliest = kd_fiber_scan(s);
            if (s->ready_head < 0) {
`)
		if budget.NetPoll {
			b.WriteString(`#if defined(__linux__)
                if (s->net_waiting) {
                    kd_netpoll_run(s, earliest, true);
                    continue;
                }
#endif
`)
		}
		b.WriteString(`                if (!earliest) break;
                kd_fiber_park_wait_ns(s, earliest - kd_fiber_now_ns());
                continue;
            }
        }
        int32_t id = s->ready_head;
        s->ready_head = s->slots[id].next_ready;
        if (s->ready_head < 0) s->ready_tail = -1;
        kd_fiber_dispatch(&s->workers[0], id);
    }
    s->workers_used = s->workers[0].executed;
    kd_fiber_active_sched = NULL;
}
`)
	}
	b.WriteString(`
typedef struct kd_fiber_alt_arm kd_fiber_alt_arm_t;
typedef struct {
    uint8_t *ring;
    kd_fiber_alt_arm_t *wait_recv, *wait_send;
    uint32_t cap, head, tail, count, elem_size;
    bool closed;
`)
	if multi {
		b.WriteString("    pthread_mutex_t mu;\n")
	}
	b.WriteString(`} kd_fiber_chan_t;

[[maybe_unused]] static inline void kd_fiber_chan_init(kd_fiber_chan_t *c, uint8_t *ring, uint32_t cap, uint32_t elem_size) {
    c->ring = ring;
    c->cap = cap;
    c->elem_size = elem_size;
    c->head = c->tail = c->count = 0;
    c->wait_recv = c->wait_send = NULL;
    c->closed = false;
`)
	if multi {
		b.WriteString("    pthread_mutex_init(&c->mu, NULL);\n")
	}
	b.WriteString("}\n")
	if multi {
		b.WriteString("[[maybe_unused]] static inline void kd_fiber_chan_destroy(kd_fiber_chan_t *c) { pthread_mutex_destroy(&c->mu); }\n")
	} else {
		b.WriteString("[[maybe_unused]] static inline void kd_fiber_chan_destroy(kd_fiber_chan_t *c) { (void)c; }\n")
	}
	b.WriteString(fiberChannelsC)
	return b.String()
}

const fiberSingleC = `static kd_fiber_sched_t *kd_fiber_active_sched;
static inline kd_fiber_worker_t *kd_fiber_get_worker(void) {
    return kd_fiber_active_sched ? &kd_fiber_active_sched->workers[0] : NULL;
}

static inline void kd_fiber_push_ready(kd_fiber_sched_t *s, int32_t id) {
    s->slots[id].state = KD_FIBER_READY;
    s->slots[id].next_ready = -1;
    if (s->ready_tail < 0) s->ready_head = id;
    else s->slots[s->ready_tail].next_ready = id;
    s->ready_tail = id;
}
`

func emitFiberStealing(b *strings.Builder, netPoll bool) {
	b.WriteString(`static pthread_key_t kd_fiber_tls_key;
static pthread_once_t kd_fiber_tls_once = PTHREAD_ONCE_INIT;
static _Atomic int kd_fiber_tls_ready;
static void kd_fiber_tls_init(void) {
    if (pthread_key_create(&kd_fiber_tls_key, NULL)) __builtin_trap();
#if defined(__FTLC__) && defined(__x86_64__)
    kd_fiber_capturing = 1;
    kd_fiber_trampoline();
#endif
    atomic_store_explicit(&kd_fiber_tls_ready, 1, memory_order_release);
}

__attribute__((noinline)) static kd_fiber_worker_t *kd_fiber_get_worker(void) {
    __asm__ volatile("" ::: "memory");
    if (!atomic_load_explicit(&kd_fiber_tls_ready, memory_order_acquire)) return NULL;
    return (kd_fiber_worker_t *)pthread_getspecific(kd_fiber_tls_key);
}

/* Bounded Chase-Lev deque. Each live slot has at most one ready entry.
   The owner changes bottom under park_mu, thieves race it only at top. */
static inline void kd_fiber_push_ready(kd_fiber_sched_t *s, int32_t id) {
    kd_fiber_worker_t *w = kd_fiber_get_worker();
    if (!w || w->sched != s) w = &s->workers[0];
    s->slots[id].state = KD_FIBER_READY;
    int64_t b = atomic_load(&w->bottom);
    atomic_store(&w->deque[b % KD_FIBER_MAX_SLOTS], id);
    atomic_store(&w->bottom, b + 1);
    ++s->ready_count;
`)
	if netPoll {
		b.WriteString(`#if defined(__linux__)
    kd_netpoll_notify(s);
#endif
`)
	}
	b.WriteString(`    pthread_cond_signal(&s->park_cv);
}

static inline int32_t kd_fiber_pop(kd_fiber_worker_t *w) {
    int64_t b = atomic_load(&w->bottom) - 1;
    atomic_store(&w->bottom, b);
    int64_t t = atomic_load(&w->top);
    int32_t id = -1;
    if (t <= b) {
        id = atomic_load(&w->deque[b % KD_FIBER_MAX_SLOTS]);
        if (t == b && !atomic_compare_exchange_strong(&w->top, &t, t + 1)) id = -1;
    }
    if (t >= b) atomic_store(&w->bottom, b + 1);
    return id;
}

static inline int32_t kd_fiber_steal(kd_fiber_worker_t *victim) {
    int64_t t = atomic_load(&victim->top);
    while (t < atomic_load(&victim->bottom)) {
        int32_t id = atomic_load(&victim->deque[t % KD_FIBER_MAX_SLOTS]);
        if (atomic_compare_exchange_strong(&victim->top, &t, t + 1)) return id;
    }
    return -1;
}
`)
}

func emitFiberWorkers(b *strings.Builder, netPoll, observe bool) {
	b.WriteString(`static void *kd_fiber_worker_main(void *raw) {
`)
	if observe {
		b.WriteString(`    kd_sample_stack();
`)
	}
	b.WriteString(`    kd_fiber_worker_t *w = (kd_fiber_worker_t *)raw;
    kd_fiber_sched_t *s = w->sched;
    if (pthread_setspecific(kd_fiber_tls_key, w)) __builtin_trap();
    KD_LOCK(s->park_mu);
    while (!s->stop) {
        if (s->ready_count) {
            /* Give older local work a turn after an explicit yield. */
            int32_t id = w->post_op == KD_POST_YIELD ? kd_fiber_steal(w) : kd_fiber_pop(w);
            w->post_op = 0;
            if (id < 0) {
                /* A stolen entry remains counted until dispatch, so idle workers
                   cannot declare deadlock while a thief is between locks. */
                KD_UNLOCK(s->park_mu);
                for (uint32_t i = 1; i < KD_FIBER_WORKER_THREADS && id < 0; ++i) {
                    id = kd_fiber_steal(&s->workers[(w->index + i) % KD_FIBER_WORKER_THREADS]);
                }
                KD_LOCK(s->park_mu);
                if (id < 0) continue;
`)
	if observe {
		b.WriteString(`                kd_record_event(KD_STEAL, 1, 0);
`)
	}
	b.WriteString(`                ++s->steals;
            }
            kd_fiber_dispatch(w, id);
            continue;
        }
        int64_t earliest = kd_fiber_scan(s);
        if (s->ready_count) continue;
`)
	if netPoll {
		b.WriteString(`#if defined(__linux__)
        if (s->net_waiting) {
            if (s->poller_sleeping) pthread_cond_wait(&s->park_cv, &s->park_mu);
            else {
                kd_netpoll_run(s, earliest, true);
                pthread_cond_broadcast(&s->park_cv);
            }
            continue;
        }
#endif
`)
	}
	b.WriteString(`        if (!s->active_count || (!earliest && !s->busy_workers)) {
`)
	if netPoll {
		b.WriteString(`#if defined(__linux__)
            kd_netpoll_notify(s);
#endif
`)
	}
	b.WriteString(`            s->stop = 1;
            pthread_cond_broadcast(&s->park_cv);
            break;
        }
        if (!earliest) {
            pthread_cond_wait(&s->park_cv, &s->park_mu);
        } else {
            int64_t remaining = earliest - kd_fiber_now_ns();
            if (remaining <= 0) continue;
            struct timespec ts;
            clock_gettime(CLOCK_REALTIME, &ts);
            remaining += ts.tv_nsec;
            ts.tv_sec += remaining / 1000000000LL;
            ts.tv_nsec = remaining % 1000000000LL;
            pthread_cond_timedwait(&s->park_cv, &s->park_mu, &ts);
        }
    }
    KD_UNLOCK(s->park_mu);
    pthread_setspecific(kd_fiber_tls_key, NULL);
    return NULL;
}

[[maybe_unused]] static inline void kd_fiber_run(kd_fiber_sched_t *s) {
    if (!s->active_count) return;
    s->stop = 0;
    for (uint32_t i = 0; i < s->worker_count; ++i) s->workers[i].executed = 0;
    uint32_t n = 1;
    for (; n < s->worker_count; ++n) {
        kd_fiber_worker_t *w = &s->workers[n];
        if (pthread_create(&w->thread, NULL, kd_fiber_worker_main, w)) break;
    }
    kd_fiber_worker_main(&s->workers[0]);
    for (uint32_t i = 1; i < n; ++i) pthread_join(s->workers[i].thread, NULL);
    s->workers_used = 0;
    for (uint32_t i = 0; i < KD_FIBER_WORKER_THREADS; ++i) s->workers_used += s->workers[i].executed;
}
`)
}

const fiberChannelsC = `
/* Wait nodes live in the caller's arms on the parked stack. Their lifetime
   ends only after unlinking under the channel lock, including on timeout. */
struct kd_fiber_alt_arm {
    kd_fiber_chan_t *ch;
    void *buf;
    uint32_t op;
    int32_t id;
    kd_fiber_alt_arm_t *next, **link;
};

static inline void kd_fiber_unlink(kd_fiber_alt_arm_t *a) {
    *a->link = a->next;
    if (a->next) a->next->link = a->link;
    a->link = NULL;
}

/* Lock order is always channel, then scheduler. Skip stale arms that
   another channel or the timer already woke. */
static inline void kd_fiber_wake_one(kd_fiber_sched_t *s, kd_fiber_alt_arm_t **head) {
    if (!*head) return;
    KD_LOCK(s->park_mu);
    while (*head) {
        kd_fiber_alt_arm_t *a = *head;
        kd_fiber_unlink(a);
        if (kd_fiber_wake_id(s, a->id)) break;
    }
    KD_UNLOCK(s->park_mu);
}

[[maybe_unused]] static inline void kd_fiber_chan_close(kd_fiber_sched_t *s, kd_fiber_chan_t *c) {
    if (!c) return;
    KD_LOCK(c->mu);
    c->closed = true;
    while (c->wait_recv) kd_fiber_wake_one(s, &c->wait_recv);
    while (c->wait_send) kd_fiber_wake_one(s, &c->wait_send);
    KD_UNLOCK(c->mu);
}

static inline bool kd_fiber_transfer(kd_fiber_sched_t *s, kd_fiber_chan_t *c, void *buf, bool send) {
    if (send) {
        if (c->closed || c->count == c->cap) return false;
        memcpy(c->ring + (size_t)c->tail * c->elem_size, buf, c->elem_size);
        c->tail = (c->tail + 1u) % c->cap;
        ++c->count;
        kd_fiber_wake_one(s, &c->wait_recv);
    } else {
        if (!c->count) return false;
        memcpy(buf, c->ring + (size_t)c->head * c->elem_size, c->elem_size);
        c->head = (c->head + 1u) % c->cap;
        --c->count;
        kd_fiber_wake_one(s, &c->wait_send);
    }
    return true;
}

static inline void kd_fiber_alt_clear_waiters(kd_fiber_sched_t *s, kd_fiber_alt_arm_t *arms, uint32_t n) {
    for (uint32_t i = 0; i < n; ++i) {
        kd_fiber_alt_arm_t *a = &arms[i];
        kd_fiber_chan_t *c = a->ch;
        if (!c) continue;
        KD_LOCK(c->mu);
        if (a->link) kd_fiber_unlink(a);
        /* If another arm wins, pass any remaining opportunity to a peer. */
        if (c->count) kd_fiber_wake_one(s, &c->wait_recv);
        if (c->count < c->cap) kd_fiber_wake_one(s, &c->wait_send);
        KD_UNLOCK(c->mu);
    }
}

[[maybe_unused]] __attribute__((noinline)) static int32_t kd_fiber_alt(kd_fiber_sched_t *s, kd_fiber_alt_arm_t *arms, uint32_t n, int64_t timeout_ns) {
    int64_t deadline = timeout_ns > 0 ? kd_fiber_now_ns() + timeout_ns : 0;
    int32_t id = kd_fiber_cur_id(s);
    for (;;) {
        bool open = false, waiting = false;
        uint32_t i;
        for (i = 0; i < n; ++i) {
            kd_fiber_alt_arm_t *a = &arms[i];
            kd_fiber_chan_t *c = a->ch;
            a->link = NULL;
            if (!c || (a->op != KD_FIBER_ALT_SEND && a->op != KD_FIBER_ALT_RECV)) continue;
            bool send = a->op == KD_FIBER_ALT_SEND;
            KD_LOCK(c->mu);
            if (kd_fiber_transfer(s, c, a->buf, send)) {
                KD_UNLOCK(c->mu);
                break;
            }
            if (!c->closed) {
                open = true;
                if (id >= 0 && timeout_ns && (!deadline || kd_fiber_now_ns() < deadline)) {
                    if (!waiting) kd_fiber_prepare_wait(s, id, deadline);
                    waiting = true;
                    a->id = id;
                    a->link = send ? &c->wait_send : &c->wait_recv;
                    a->next = *a->link;
                    if (a->next) a->next->link = &a->next;
                    *a->link = a;
                }
            }
            KD_UNLOCK(c->mu);
        }
        if (waiting) {
            if (i == n) kd_fiber_suspend(s, KD_POST_PARK);
            kd_fiber_alt_clear_waiters(s, arms, i);
            if (i == n) continue;
            /* A later arm succeeded while earlier arms were registered. */
            KD_LOCK(s->park_mu);
            s->slots[id].state = KD_FIBER_RUNNING;
            KD_CANCEL_WAKE(&s->slots[id]);
            KD_UNLOCK(s->park_mu);
        }
        if (i < n) return (int32_t)i;
        if (!open || !timeout_ns) return KD_FIBER_ALT_NONE;
        if (!deadline) {
#ifdef KD_FIBER_DEADLOCK_TRAP
            KD_FIBER_DEADLOCK_TRAP();
#else
            __builtin_trap();
#endif
        }
        int64_t remaining = deadline - kd_fiber_now_ns();
        if (remaining <= 0) return KD_FIBER_ALT_TIMEOUT;
        kd_fiber_park_wait_ns(s, remaining);
    }
}

[[maybe_unused]] static inline bool kd_fiber_chan_try_send(kd_fiber_sched_t *s, kd_fiber_chan_t *c, const void *item) {
    kd_fiber_alt_arm_t a = { .ch = c, .buf = (void *)item, .op = KD_FIBER_ALT_SEND };
    return kd_fiber_alt(s, &a, 1, 0) == 0;
}

[[maybe_unused]] static inline bool kd_fiber_chan_try_recv(kd_fiber_sched_t *s, kd_fiber_chan_t *c, void *out) {
    kd_fiber_alt_arm_t a = { .ch = c, .buf = out, .op = KD_FIBER_ALT_RECV };
    return kd_fiber_alt(s, &a, 1, 0) == 0;
}

[[maybe_unused]] static inline bool kd_fiber_chan_send(kd_fiber_sched_t *s, kd_fiber_chan_t *c, const void *item) {
    kd_fiber_alt_arm_t a = { .ch = c, .buf = (void *)item, .op = KD_FIBER_ALT_SEND };
    return kd_fiber_alt(s, &a, 1, kd_fiber_cur_id(s) < 0 ? 0 : -1) == 0;
}

[[maybe_unused]] static inline bool kd_fiber_chan_recv(kd_fiber_sched_t *s, kd_fiber_chan_t *c, void *out) {
    kd_fiber_alt_arm_t a = { .ch = c, .buf = out, .op = KD_FIBER_ALT_RECV };
    return kd_fiber_alt(s, &a, 1, kd_fiber_cur_id(s) < 0 ? 0 : -1) == 0;
}
#endif /* KD_FIBER_RUNTIME_INCLUDED */
`
