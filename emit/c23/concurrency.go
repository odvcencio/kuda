package c23

import (
	"fmt"
	"sort"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

const (
	kudaChanDefaultCap = 16
	kudaChanInlineCap  = 64
	kudaChanMaxStack   = 4096
)

// emitConcurrencyRuntime emits the opt-in Alef structured concurrency runtime
// (`par`, `alt`, bounded ring-buffer `kuda_chan_t`) gated by `#ifdef KUDA_NEED_CONCURRENCY`.
// Built on `ftlc`'s native zero-alloc `<pthread.h>` + `<stdatomic.h>` (`__ftl_thread_create`
// and `__ftl_futex_wait` / `__ftl_futex_wake`).
func emitConcurrencyRuntime(b *strings.Builder) {
	b.WriteString("#define KUDA_NEED_CONCURRENCY 1\n")
	b.WriteString("#ifdef KUDA_NEED_CONCURRENCY\n")
	b.WriteString("#include <stdatomic.h>\n")
	b.WriteString("#if defined(_WIN32)\n")
	b.WriteString("#ifndef WIN32_LEAN_AND_MEAN\n#define WIN32_LEAN_AND_MEAN\n#endif\n")
	b.WriteString("#include <windows.h>\n")
	b.WriteString("typedef SRWLOCK pthread_mutex_t;\n")
	b.WriteString("typedef CONDITION_VARIABLE pthread_cond_t;\n")
	b.WriteString("typedef struct { HANDLE handle; void *(*fn)(void *); void *arg; } pthread_t;\n")
	b.WriteString("#define PTHREAD_MUTEX_INITIALIZER SRWLOCK_INIT\n")
	b.WriteString("#define PTHREAD_COND_INITIALIZER CONDITION_VARIABLE_INIT\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_mutex_init(pthread_mutex_t *m, const void *a) { (void)a; InitializeSRWLock(m); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_mutex_destroy(pthread_mutex_t *m) { (void)m; return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_mutex_lock(pthread_mutex_t *m) { AcquireSRWLockExclusive(m); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_mutex_unlock(pthread_mutex_t *m) { ReleaseSRWLockExclusive(m); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_cond_init(pthread_cond_t *c, const void *a) { (void)a; InitializeConditionVariable(c); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_cond_destroy(pthread_cond_t *c) { (void)c; return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_cond_signal(pthread_cond_t *c) { WakeConditionVariable(c); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_cond_broadcast(pthread_cond_t *c) { WakeAllConditionVariable(c); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_cond_wait(pthread_cond_t *c, pthread_mutex_t *m) { return SleepConditionVariableSRW(c, m, INFINITE, 0) ? 0 : -1; }\n")
	b.WriteString("[[maybe_unused]] static inline DWORD WINAPI kuda_win_thread_entry(LPVOID p) { pthread_t *t = (pthread_t *)p; (void)t->fn(t->arg); return 0; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_create(pthread_t *t, const void *a, void *(*fn)(void *), void *arg) { (void)a; t->fn = fn; t->arg = arg; t->handle = CreateThread(NULL, 0, kuda_win_thread_entry, t, 0, NULL); return t->handle ? 0 : -1; }\n")
	b.WriteString("[[maybe_unused]] static inline int pthread_join(pthread_t t, void **ret) { (void)ret; if (t.handle) { (void)WaitForSingleObject(t.handle, INFINITE); (void)CloseHandle(t.handle); } return 0; }\n")
	b.WriteString("#else\n")
	b.WriteString("#include <pthread.h>\n")
	b.WriteString("#include <sched.h>\n")
	b.WriteString("#include <time.h>\n")
	b.WriteString("#endif\n\n")

	b.WriteString("enum {\n")
	fmt.Fprintf(b, "    KUDA_CHAN_DEFAULT_CAP = %du,\n", kudaChanDefaultCap)
	fmt.Fprintf(b, "    KUDA_CHAN_INLINE_CAP  = %du,\n", kudaChanInlineCap)
	b.WriteString("};\n\n")

	// Lock-order-free `alt` wakeup coordinator (seq_cst Dekker protocol: zero lost wakeups,
	// zero lock-order inversion across channels, zero busy-spin when blocked, zero heap allocs).
	b.WriteString("static pthread_mutex_t kuda_alt_mu = PTHREAD_MUTEX_INITIALIZER;\n")
	b.WriteString("static pthread_cond_t  kuda_alt_cv = PTHREAD_COND_INITIALIZER;\n")
	b.WriteString("static _Atomic uint64_t kuda_alt_gen = 0;\n")
	b.WriteString("static _Atomic uint32_t kuda_alt_waiters = 0;\n\n")

	b.WriteString("[[maybe_unused]] static inline void kuda_alt_notify(void) {\n")
	b.WriteString("    atomic_thread_fence(memory_order_seq_cst);\n")
	b.WriteString("    if (atomic_load_explicit(&kuda_alt_waiters, memory_order_seq_cst) > 0u) {\n")
	b.WriteString("        pthread_mutex_lock(&kuda_alt_mu);\n")
	b.WriteString("        atomic_fetch_add_explicit(&kuda_alt_gen, 1u, memory_order_release);\n")
	b.WriteString("        pthread_cond_broadcast(&kuda_alt_cv);\n")
	b.WriteString("        pthread_mutex_unlock(&kuda_alt_mu);\n")
	b.WriteString("    }\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline uint64_t kuda_alt_begin(void) {\n")
	b.WriteString("    atomic_fetch_add_explicit(&kuda_alt_waiters, 1u, memory_order_seq_cst);\n")
	b.WriteString("    return atomic_load_explicit(&kuda_alt_gen, memory_order_seq_cst);\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline void kuda_alt_end(void) {\n")
	b.WriteString("    atomic_fetch_sub_explicit(&kuda_alt_waiters, 1u, memory_order_seq_cst);\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline void kuda_alt_wait_ns(uint64_t seen_gen, int64_t wait_ns) {\n")
	b.WriteString("    if (wait_ns <= 0) { atomic_fetch_sub_explicit(&kuda_alt_waiters, 1u, memory_order_seq_cst); return; }\n")
	b.WriteString("    if (wait_ns > 5000000LL) wait_ns = 5000000LL;\n")
	b.WriteString("    pthread_mutex_lock(&kuda_alt_mu);\n")
	b.WriteString("    if (atomic_load_explicit(&kuda_alt_gen, memory_order_acquire) == seen_gen) {\n")
	b.WriteString("#if defined(_WIN32)\n")
	b.WriteString("        DWORD ms = (DWORD)((wait_ns + 999999LL) / 1000000LL);\n")
	b.WriteString("        if (ms == 0u) ms = 1u;\n")
	b.WriteString("        (void)SleepConditionVariableSRW(&kuda_alt_cv, &kuda_alt_mu, ms, 0);\n")
	b.WriteString("#else\n")
	b.WriteString("        struct timespec ts;\n")
	b.WriteString("        clock_gettime(CLOCK_REALTIME, &ts);\n")
	b.WriteString("        ts.tv_nsec += (long)wait_ns;\n")
	b.WriteString("        if (ts.tv_nsec >= 1000000000L) { ts.tv_sec += 1; ts.tv_nsec -= 1000000000L; }\n")
	b.WriteString("        (void)pthread_cond_timedwait(&kuda_alt_cv, &kuda_alt_mu, &ts);\n")
	b.WriteString("#endif\n")
	b.WriteString("    }\n")
	b.WriteString("    pthread_mutex_unlock(&kuda_alt_mu);\n")
	b.WriteString("    atomic_fetch_sub_explicit(&kuda_alt_waiters, 1u, memory_order_seq_cst);\n")
	b.WriteString("}\n\n")
	b.WriteString("[[maybe_unused]] static inline void kuda_alt_wait(uint64_t seen_gen) {\n")
	b.WriteString("    kuda_alt_wait_ns(seen_gen, 5000000LL);\n")
	b.WriteString("}\n\n")

	// Zero-heap bounded ring-buffer channel synchronization core.
	b.WriteString("typedef struct {\n")
	b.WriteString("    pthread_mutex_t mu;\n")
	b.WriteString("    pthread_cond_t  not_empty;\n")
	b.WriteString("    pthread_cond_t  not_full;\n")
	b.WriteString("    uint32_t        head;\n")
	b.WriteString("    uint32_t        tail;\n")
	b.WriteString("    uint32_t        count;\n")
	b.WriteString("    uint32_t        cap;\n")
	b.WriteString("    bool            closed;\n")
	b.WriteString("    bool            initialized;\n")
	b.WriteString("} kuda_chan_sync_t;\n\n")

	b.WriteString("[[maybe_unused]] static inline void kuda_chan_sync_destroy(kuda_chan_sync_t *s) {\n")
	b.WriteString("    if (!s || !s->initialized) return;\n")
	b.WriteString("    s->initialized = false;\n")
	b.WriteString("    (void)pthread_cond_destroy(&s->not_full);\n")
	b.WriteString("    (void)pthread_cond_destroy(&s->not_empty);\n")
	b.WriteString("    (void)pthread_mutex_destroy(&s->mu);\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline void kuda_chan_sync_init(kuda_chan_sync_t *s, uint32_t req_cap, uint32_t backing_cap) {\n")
	b.WriteString("    if (s->initialized) kuda_chan_sync_destroy(s);\n")
	b.WriteString("    uint32_t cap = req_cap == 0u ? KUDA_CHAN_DEFAULT_CAP : req_cap;\n")
	b.WriteString("    if (cap > backing_cap) cap = backing_cap;\n")
	b.WriteString("    if (cap == 0u) cap = 1u;\n")
	b.WriteString("    s->head = 0u;\n")
	b.WriteString("    s->tail = 0u;\n")
	b.WriteString("    s->count = 0u;\n")
	b.WriteString("    s->cap = cap;\n")
	b.WriteString("    s->closed = false;\n")
	b.WriteString("    (void)pthread_mutex_init(&s->mu, NULL);\n")
	b.WriteString("    (void)pthread_cond_init(&s->not_empty, NULL);\n")
	b.WriteString("    (void)pthread_cond_init(&s->not_full, NULL);\n")
	b.WriteString("    s->initialized = true;\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline void kuda_chan_close(kuda_chan_sync_t *s) {\n")
	b.WriteString("    if (!s || !s->initialized) return;\n")
	b.WriteString("    pthread_mutex_lock(&s->mu);\n")
	b.WriteString("    s->closed = true;\n")
	b.WriteString("    pthread_cond_broadcast(&s->not_empty);\n")
	b.WriteString("    pthread_cond_broadcast(&s->not_full);\n")
	b.WriteString("    pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("    kuda_alt_notify();\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline bool kuda_chan_send(kuda_chan_sync_t *s, uint8_t *ring, const void *item, size_t elem_size) {\n")
	b.WriteString("    if (!s || !s->initialized) return false;\n")
	b.WriteString("    pthread_mutex_lock(&s->mu);\n")
	b.WriteString("    while (s->count == s->cap && !s->closed) {\n")
	b.WriteString("        pthread_cond_wait(&s->not_full, &s->mu);\n")
	b.WriteString("    }\n")
	b.WriteString("    if (s->closed) {\n")
	b.WriteString("        pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("        return false;\n")
	b.WriteString("    }\n")
	b.WriteString("    if (elem_size > 0u) memcpy(ring + ((size_t)s->tail * elem_size), item, elem_size);\n")
	b.WriteString("    s->tail = (s->tail + 1u) % s->cap;\n")
	b.WriteString("    s->count++;\n")
	b.WriteString("    pthread_cond_signal(&s->not_empty);\n")
	b.WriteString("    pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("    kuda_alt_notify();\n")
	b.WriteString("    return true;\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline bool kuda_chan_try_send(kuda_chan_sync_t *s, uint8_t *ring, const void *item, size_t elem_size) {\n")
	b.WriteString("    if (!s || !s->initialized) return false;\n")
	b.WriteString("    pthread_mutex_lock(&s->mu);\n")
	b.WriteString("    if (s->closed || s->count == s->cap) {\n")
	b.WriteString("        pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("        return false;\n")
	b.WriteString("    }\n")
	b.WriteString("    if (elem_size > 0u) memcpy(ring + ((size_t)s->tail * elem_size), item, elem_size);\n")
	b.WriteString("    s->tail = (s->tail + 1u) % s->cap;\n")
	b.WriteString("    s->count++;\n")
	b.WriteString("    pthread_cond_signal(&s->not_empty);\n")
	b.WriteString("    pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("    kuda_alt_notify();\n")
	b.WriteString("    return true;\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline bool kuda_chan_recv(kuda_chan_sync_t *s, uint8_t *ring, void *out, size_t elem_size) {\n")
	b.WriteString("    if (!s || !s->initialized) { if (elem_size > 0u) memset(out, 0, elem_size); return false; }\n")
	b.WriteString("    pthread_mutex_lock(&s->mu);\n")
	b.WriteString("    while (s->count == 0u && !s->closed) {\n")
	b.WriteString("        pthread_cond_wait(&s->not_empty, &s->mu);\n")
	b.WriteString("    }\n")
	b.WriteString("    if (s->count == 0u) {\n")
	b.WriteString("        pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("        if (elem_size > 0u) memset(out, 0, elem_size);\n")
	b.WriteString("        return false;\n")
	b.WriteString("    }\n")
	b.WriteString("    if (elem_size > 0u) memcpy(out, ring + ((size_t)s->head * elem_size), elem_size);\n")
	b.WriteString("    s->head = (s->head + 1u) % s->cap;\n")
	b.WriteString("    s->count--;\n")
	b.WriteString("    pthread_cond_signal(&s->not_full);\n")
	b.WriteString("    pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("    kuda_alt_notify();\n")
	b.WriteString("    return true;\n")
	b.WriteString("}\n\n")

	b.WriteString("[[maybe_unused]] static inline bool kuda_chan_try_recv(kuda_chan_sync_t *s, uint8_t *ring, void *out, size_t elem_size) {\n")
	b.WriteString("    if (!s || !s->initialized) return false;\n")
	b.WriteString("    pthread_mutex_lock(&s->mu);\n")
	b.WriteString("    if (s->count == 0u) {\n")
	b.WriteString("        pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("        return false;\n")
	b.WriteString("    }\n")
	b.WriteString("    if (elem_size > 0u) memcpy(out, ring + ((size_t)s->head * elem_size), elem_size);\n")
	b.WriteString("    s->head = (s->head + 1u) % s->cap;\n")
	b.WriteString("    s->count--;\n")
	b.WriteString("    pthread_cond_signal(&s->not_full);\n")
	b.WriteString("    pthread_mutex_unlock(&s->mu);\n")
	b.WriteString("    kuda_alt_notify();\n")
	b.WriteString("    return true;\n")
	b.WriteString("}\n")
	b.WriteString("#endif /* KUDA_NEED_CONCURRENCY */\n\n")
}

// emitFiberConcurrencyRuntime emits the zero-alloc cooperative M:N fiber runtime
// (`par`, `alt`, bounded ring-buffer `chan<T>`) with zero `<pthread.h>` or `-lpthread`.
func emitFiberConcurrencyRuntime(b *strings.Builder, budget FiberBudget) {
	b.WriteString("enum {\n")
	fmt.Fprintf(b, "    KUDA_CHAN_DEFAULT_CAP = %du,\n", kudaChanDefaultCap)
	fmt.Fprintf(b, "    KUDA_CHAN_INLINE_CAP  = %du,\n", kudaChanInlineCap)
	b.WriteString("};\n\n")
	b.WriteString("#define KD_FIBER_DEADLOCK_TRAP() kd_trap(35 /* EDEADLK */)\n")
	b.WriteString(EmitFiberRuntimeC23(budget))
	b.WriteString("\n#define KD_FIBER_LANG_RUNTIME 1\n")
	b.WriteString("static kd_fiber_sched_t kd_global_fiber_sched;\n")
	b.WriteString("static bool kd_global_fiber_inited = false;\n")
	b.WriteString("[[maybe_unused]] static inline kd_fiber_sched_t *kd_fiber_default_sched(void) {\n")
	b.WriteString("    if (!kd_global_fiber_inited) {\n")
	b.WriteString("        kd_fiber_init(&kd_global_fiber_sched);\n")
	b.WriteString("        kd_global_fiber_inited = true;\n")
	b.WriteString("    }\n")
	b.WriteString("    return &kd_global_fiber_sched;\n")
	b.WriteString("}\n")
	b.WriteString("[[maybe_unused]] static inline void kd_fiber_join_group(kd_fiber_sched_t *s, const uint32_t *done_count, uint32_t want) {\n")
	b.WriteString("    if (s->cur_id >= 0) {\n")
	b.WriteString("        while (*done_count < want) {\n")
	b.WriteString("            kd_fiber_yield(s);\n")
	b.WriteString("        }\n")
	b.WriteString("        return;\n")
	b.WriteString("    }\n")
	b.WriteString("    kd_fiber_run(s);\n")
	b.WriteString("    if (*done_count < want) {\n")
	b.WriteString("        kd_trap(35 /* EDEADLK */);\n")
	b.WriteString("    }\n")
	b.WriteString("}\n\n")
}

// emitChanTypedef emits the typed zero-heap bounded channel wrapper for a `chan<T>`.
func (e *emitter) emitChanTypedef(b *strings.Builder, key string, t ir.Type) {
	elemTy := ir.TyI64
	if t.Elem != nil && t.Elem.Kind != ir.TypeVoid {
		elemTy = *t.Elem
	}
	elemCT := e.cType(elemTy)
	pfx := "kd_" + key
	objT := pfx + "_obj"
	ptrT := pfx

	if e.opts.UseFibers {
		fmt.Fprintf(b, "typedef struct {\n")
		fmt.Fprintf(b, "    kd_fiber_chan_t sync;\n")
		fmt.Fprintf(b, "    %s *ring;\n", elemCT)
		fmt.Fprintf(b, "    uint32_t backing_cap;\n")
		fmt.Fprintf(b, "    %s inline_buf[KUDA_CHAN_INLINE_CAP];\n", elemCT)
		fmt.Fprintf(b, "} %s;\n", objT)
		fmt.Fprintf(b, "typedef %s *%s;\n", objT, ptrT)

		fmt.Fprintf(b, "[[maybe_unused]] static inline %s %s_init(%s *obj, %s *ext_ring, uint32_t ext_cap, uint32_t req_cap) {\n",
			ptrT, pfx, objT, elemCT)
		b.WriteString("    if (ext_ring && ext_cap > 0u) {\n")
		b.WriteString("        obj->ring = ext_ring;\n")
		b.WriteString("        obj->backing_cap = ext_cap;\n")
		b.WriteString("    } else {\n")
		b.WriteString("        obj->ring = obj->inline_buf;\n")
		b.WriteString("        obj->backing_cap = KUDA_CHAN_INLINE_CAP;\n")
		b.WriteString("    }\n")
		b.WriteString("    uint32_t cap = req_cap == 0u ? KUDA_CHAN_DEFAULT_CAP : req_cap;\n")
		b.WriteString("    if (cap > obj->backing_cap) cap = obj->backing_cap;\n")
		b.WriteString("    if (cap == 0u) cap = 1u;\n")
		fmt.Fprintf(b, "    kd_fiber_chan_init(&obj->sync, (uint8_t *)obj->ring, cap, (uint32_t)sizeof(%s));\n", elemCT)
		b.WriteString("    return obj;\n")
		b.WriteString("}\n")

		fmt.Fprintf(b, "[[maybe_unused]] static inline void %s_destroy(%s *obj) { (void)obj; }\n", pfx, objT)

		fmt.Fprintf(b, "[[maybe_unused]] static inline void %s_close(%s ch) {\n", pfx, ptrT)
		b.WriteString("    if (ch) kd_fiber_chan_close(kd_fiber_default_sched(), &ch->sync);\n")
		b.WriteString("}\n")

		fmt.Fprintf(b, "[[maybe_unused]] static inline bool %s_send(%s ch, %s val) {\n", pfx, ptrT, elemCT)
		b.WriteString("    if (!ch) return false;\n")
		b.WriteString("    return kd_fiber_chan_send(kd_fiber_default_sched(), &ch->sync, &val);\n")
		b.WriteString("}\n")

		fmt.Fprintf(b, "[[maybe_unused]] static inline bool %s_try_send(%s ch, %s val) {\n", pfx, ptrT, elemCT)
		b.WriteString("    if (!ch) return false;\n")
		b.WriteString("    return kd_fiber_chan_try_send(kd_fiber_default_sched(), &ch->sync, &val);\n")
		b.WriteString("}\n")

		fmt.Fprintf(b, "[[maybe_unused]] static inline %s %s_recv(%s ch) {\n", elemCT, pfx, ptrT)
		fmt.Fprintf(b, "    %s out = %s;\n", elemCT, e.zeroValue(elemTy))
		b.WriteString("    if (!ch) return out;\n")
		b.WriteString("    (void)kd_fiber_chan_recv(kd_fiber_default_sched(), &ch->sync, &out);\n")
		b.WriteString("    return out;\n")
		b.WriteString("}\n")

		fmt.Fprintf(b, "[[maybe_unused]] static inline bool %s_try_recv(%s ch, %s *out) {\n", pfx, ptrT, elemCT)
		b.WriteString("    if (!ch) return false;\n")
		b.WriteString("    return kd_fiber_chan_try_recv(kd_fiber_default_sched(), &ch->sync, out);\n")
		b.WriteString("}\n\n")
		return
	}

	fmt.Fprintf(b, "typedef struct {\n")
	fmt.Fprintf(b, "    kuda_chan_sync_t sync;\n")
	fmt.Fprintf(b, "    %s *ring;\n", elemCT)
	fmt.Fprintf(b, "    uint32_t backing_cap;\n")
	fmt.Fprintf(b, "    %s inline_buf[KUDA_CHAN_INLINE_CAP];\n", elemCT)
	fmt.Fprintf(b, "} %s;\n", objT)
	fmt.Fprintf(b, "typedef %s *%s;\n", objT, ptrT)

	fmt.Fprintf(b, "[[maybe_unused]] static inline %s %s_init(%s *obj, %s *ext_ring, uint32_t ext_cap, uint32_t req_cap) {\n",
		ptrT, pfx, objT, elemCT)
	b.WriteString("    if (ext_ring && ext_cap > 0u) {\n")
	b.WriteString("        obj->ring = ext_ring;\n")
	b.WriteString("        obj->backing_cap = ext_cap;\n")
	b.WriteString("    } else {\n")
	b.WriteString("        obj->ring = obj->inline_buf;\n")
	b.WriteString("        obj->backing_cap = KUDA_CHAN_INLINE_CAP;\n")
	b.WriteString("    }\n")
	b.WriteString("    kuda_chan_sync_init(&obj->sync, req_cap, obj->backing_cap);\n")
	b.WriteString("    return obj;\n")
	b.WriteString("}\n")

	fmt.Fprintf(b, "[[maybe_unused]] static inline void %s_destroy(%s *obj) {\n", pfx, objT)
	b.WriteString("    if (obj) kuda_chan_sync_destroy(&obj->sync);\n")
	b.WriteString("}\n")

	fmt.Fprintf(b, "[[maybe_unused]] static inline void %s_close(%s ch) {\n", pfx, ptrT)
	b.WriteString("    if (ch) kuda_chan_close(&ch->sync);\n")
	b.WriteString("}\n")

	fmt.Fprintf(b, "[[maybe_unused]] static inline bool %s_send(%s ch, %s val) {\n", pfx, ptrT, elemCT)
	fmt.Fprintf(b, "    if (!ch) return false;\n")
	fmt.Fprintf(b, "    return kuda_chan_send(&ch->sync, (uint8_t *)ch->ring, &val, sizeof(%s));\n", elemCT)
	b.WriteString("}\n")

	fmt.Fprintf(b, "[[maybe_unused]] static inline bool %s_try_send(%s ch, %s val) {\n", pfx, ptrT, elemCT)
	fmt.Fprintf(b, "    if (!ch) return false;\n")
	fmt.Fprintf(b, "    return kuda_chan_try_send(&ch->sync, (uint8_t *)ch->ring, &val, sizeof(%s));\n", elemCT)
	b.WriteString("}\n")

	fmt.Fprintf(b, "[[maybe_unused]] static inline %s %s_recv(%s ch) {\n", elemCT, pfx, ptrT)
	fmt.Fprintf(b, "    %s out = %s;\n", elemCT, e.zeroValue(elemTy))
	fmt.Fprintf(b, "    if (!ch) return out;\n")
	fmt.Fprintf(b, "    (void)kuda_chan_recv(&ch->sync, (uint8_t *)ch->ring, &out, sizeof(%s));\n", elemCT)
	b.WriteString("    return out;\n")
	b.WriteString("}\n")

	fmt.Fprintf(b, "[[maybe_unused]] static inline bool %s_try_recv(%s ch, %s *out) {\n", pfx, ptrT, elemCT)
	fmt.Fprintf(b, "    if (!ch) return false;\n")
	fmt.Fprintf(b, "    return kuda_chan_try_recv(&ch->sync, (uint8_t *)ch->ring, out, sizeof(%s));\n", elemCT)
	b.WriteString("}\n\n")
}

// chanSlotInfo records stack-allocated backing storage for a local `chan<T>` created by `ir.ChanMake`.
type chanSlotInfo struct {
	localID  int
	chanType ir.Type
	slotVar  string
	ringVar  string
	extCap   uint32
}

func (e *emitter) hasConcurrency() bool {
	for _, g := range e.mod.Globals {
		if typeUsesChan(g.Type) {
			return true
		}
	}
	for _, ex := range e.mod.Externs {
		if typeUsesChan(ex.Ret) {
			return true
		}
		for _, p := range ex.Params {
			if typeUsesChan(p.Type) {
				return true
			}
		}
	}
	for _, fn := range e.mod.Funcs {
		if typeUsesChan(fn.Ret) {
			return true
		}
		for _, p := range fn.Params {
			if typeUsesChan(p.Type) {
				return true
			}
		}
		for _, l := range fn.Locals {
			if typeUsesChan(l.Type) {
				return true
			}
		}
		if stmtsHaveConcurrency(fn.Body) {
			return true
		}
	}
	return false
}

func typeUsesChan(t ir.Type) bool {
	switch t.Kind {
	case ir.TypeChan:
		return true
	case ir.TypeSlice, ir.TypeArray, ir.TypePtr, ir.TypeRef, ir.TypeOptional, ir.TypeIdx:
		return t.Elem != nil && typeUsesChan(*t.Elem)
	case ir.TypeResult:
		return (t.Elem != nil && typeUsesChan(*t.Elem)) || (t.ErrType != nil && typeUsesChan(*t.ErrType))
	default:
		return false
	}
}

func exprHasConcurrency(ex ir.Expr) bool {
	if ex == nil {
		return false
	}
	switch x := ex.(type) {
	case *ir.ChanMake, *ir.RecvExpr:
		return true
	case *ir.Unary:
		return exprHasConcurrency(x.Operand)
	case *ir.Binary:
		return exprHasConcurrency(x.Left) || exprHasConcurrency(x.Right)
	case *ir.Cast:
		return exprHasConcurrency(x.Src)
	case *ir.FieldGet:
		return exprHasConcurrency(x.Base)
	case *ir.IndexGet:
		return exprHasConcurrency(x.Base) || exprHasConcurrency(x.Index)
	case *ir.StructLit:
		for _, f := range x.Fields {
			if exprHasConcurrency(f.Val) {
				return true
			}
		}
	case *ir.ArrayLit:
		for _, el := range x.Elems {
			if exprHasConcurrency(el) {
				return true
			}
		}
	case *ir.MakeEnum:
		for _, p := range x.Payload {
			if exprHasConcurrency(p) {
				return true
			}
		}
	case *ir.TagOf:
		return exprHasConcurrency(x.Val)
	case *ir.MemLoad:
		return exprHasConcurrency(x.Addr)
	case *ir.MemEq:
		return exprHasConcurrency(x.A) || exprHasConcurrency(x.B) || exprHasConcurrency(x.Len)
	case *ir.SliceMake:
		return exprHasConcurrency(x.Ptr) || exprHasConcurrency(x.Len)
	case *ir.SlicePtr:
		return exprHasConcurrency(x.Slice)
	case *ir.SliceLen:
		return exprHasConcurrency(x.Slice)
	case *ir.SliceSub:
		return exprHasConcurrency(x.Slice) || exprHasConcurrency(x.Start) || exprHasConcurrency(x.End)
	case *ir.SimdOp:
		for _, a := range x.Args {
			if exprHasConcurrency(a) {
				return true
			}
		}
	case *ir.MathUnary:
		return exprHasConcurrency(x.Arg)
	case *ir.MathBinary:
		return exprHasConcurrency(x.A) || exprHasConcurrency(x.B)
	case *ir.Call:
		for _, a := range x.Args {
			if exprHasConcurrency(a) {
				return true
			}
		}
	case *ir.TryExpr:
		return exprHasConcurrency(x.Operand)
	}
	return false
}

func stmtsHaveConcurrency(stmts []ir.Stmt) bool {
	for _, st := range stmts {
		switch s := st.(type) {
		case *ir.ParBlock, *ir.AltBlock, *ir.SendStmt:
			return true
		case *ir.LocalSet:
			if exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.GlobalSet:
			if exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.FieldSet:
			if exprHasConcurrency(s.Base) || exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.IndexSet:
			if exprHasConcurrency(s.Base) || exprHasConcurrency(s.Index) || exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.MemStore:
			if exprHasConcurrency(s.Addr) || exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.MemCopy:
			if exprHasConcurrency(s.Dst) || exprHasConcurrency(s.Src) || exprHasConcurrency(s.Len) {
				return true
			}
		case *ir.MemZero:
			if exprHasConcurrency(s.Dst) || exprHasConcurrency(s.Len) {
				return true
			}
		case *ir.If:
			if exprHasConcurrency(s.Cond) || stmtsHaveConcurrency(s.Then) || stmtsHaveConcurrency(s.Else) {
				return true
			}
		case *ir.While:
			if exprHasConcurrency(s.Cond) || stmtsHaveConcurrency(s.Body) {
				return true
			}
		case *ir.ForRange:
			if exprHasConcurrency(s.Start) || exprHasConcurrency(s.End) || stmtsHaveConcurrency(s.Body) {
				return true
			}
		case *ir.Switch:
			if exprHasConcurrency(s.Scrutinee) || stmtsHaveConcurrency(s.Default) {
				return true
			}
			for _, c := range s.Cases {
				if stmtsHaveConcurrency(c.Body) {
					return true
				}
			}
		case *ir.Return:
			if exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.Fail:
			if exprHasConcurrency(s.Val) {
				return true
			}
		case *ir.Defer:
			if stmtsHaveConcurrency(s.Body) {
				return true
			}
		case *ir.ArenaBlock:
			if exprHasConcurrency(s.Capacity) || stmtsHaveConcurrency(s.Body) {
				return true
			}
		case *ir.RforkBlock:
			if exprHasConcurrency(s.Flags) || stmtsHaveConcurrency(s.Body) {
				return true
			}
		case *ir.MountStmt:
			if exprHasConcurrency(s.Source) || exprHasConcurrency(s.Target) || exprHasConcurrency(s.Flags) {
				return true
			}
		case *ir.BindStmt:
			if exprHasConcurrency(s.Source) || exprHasConcurrency(s.Target) || exprHasConcurrency(s.Flags) {
				return true
			}
		case *ir.Eval:
			if exprHasConcurrency(s.Expr) {
				return true
			}
		}
	}
	return false
}

// collectLocalChanSlots inspects stmts (not descending into nested ParBlock branches,
// which own their own stack slots) for `local = ChanMake` assignments.
func (e *emitter) collectLocalChanSlots(fn *ir.Func, stmts []ir.Stmt, scopePrefix string) ([]chanSlotInfo, map[int]chanSlotInfo, error) {
	byID := make(map[int]chanSlotInfo)
	var order []chanSlotInfo
	var walk func([]ir.Stmt) error
	walk = func(list []ir.Stmt) error {
		for _, st := range list {
			switch s := st.(type) {
			case *ir.LocalSet:
				cm, ok := s.Val.(*ir.ChanMake)
				if !ok {
					continue
				}
				loc := fn.LocalByID(s.LocalID)
				if loc.Type.Kind != ir.TypeChan {
					continue
				}
				info := byID[loc.ID]
				if info.slotVar == "" {
					info = chanSlotInfo{
						localID:  loc.ID,
						chanType: loc.Type,
						slotVar:  fmt.Sprintf("_kd_chslot_%s%d", scopePrefix, loc.ID),
					}
				}
				if ci, ok := cm.Cap.(*ir.ConstInt); ok && ci.Val > kudaChanInlineCap {
					extCap := ci.Val
					if extCap > kudaChanMaxStack {
						return fmt.Errorf("emit/c23: chan<%s>(%d) exceeds max stack ring capacity %d",
							loc.Type.Elem, extCap, kudaChanMaxStack)
					}
					if uint32(extCap) > info.extCap {
						info.extCap = uint32(extCap)
						info.ringVar = fmt.Sprintf("_kd_chring_%s%d", scopePrefix, loc.ID)
					}
				}
				if _, exists := byID[loc.ID]; !exists {
					order = append(order, info)
				} else {
					for i := range order {
						if order[i].localID == loc.ID {
							order[i] = info
							break
						}
					}
				}
				byID[loc.ID] = info
			case *ir.Return:
				if !e.inParWorker && fn.Ret.Kind == ir.TypeChan {
					if lg, ok := s.Val.(*ir.LocalGet); ok {
						if _, isStack := byID[lg.LocalID]; isStack {
							return fmt.Errorf("emit/c23: %s returns stack-allocated chan<T> %q; pass chan<T> from caller instead",
								fn.Name, fn.LocalByID(lg.LocalID).RawName)
						}
					}
				}
			case *ir.If:
				if err := walk(s.Then); err != nil {
					return err
				}
				if err := walk(s.Else); err != nil {
					return err
				}
			case *ir.While:
				if err := walk(s.Body); err != nil {
					return err
				}
			case *ir.ForRange:
				if err := walk(s.Body); err != nil {
					return err
				}
			case *ir.Switch:
				for _, c := range s.Cases {
					if err := walk(c.Body); err != nil {
						return err
					}
				}
				if err := walk(s.Default); err != nil {
					return err
				}
			case *ir.Defer:
				if err := walk(s.Body); err != nil {
					return err
				}
			case *ir.ArenaBlock:
				if err := walk(s.Body); err != nil {
					return err
				}
			case *ir.RforkBlock:
				if err := walk(s.Body); err != nil {
					return err
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					if err := walk(arm.Body); err != nil {
						return err
					}
				}
			case *ir.ParBlock:
				// Do not descend into ParBlock branches; each worker owns its own slots.
			}
		}
		return nil
	}
	if err := walk(stmts); err != nil {
		return nil, nil, err
	}
	return order, byID, nil
}

func (e *emitter) emitChanSlotDecls(b *strings.Builder, slots []chanSlotInfo, depth int) {
	ind := indentStr(depth)
	for _, sl := range slots {
		pfx := "kd_" + e.typeKey(sl.chanType)
		elemTy := ir.TyI64
		if sl.chanType.Elem != nil && sl.chanType.Elem.Kind != ir.TypeVoid {
			elemTy = *sl.chanType.Elem
		}
		fmt.Fprintf(b, "%s[[maybe_unused]] %s_obj %s = {0};\n", ind, pfx, sl.slotVar)
		if sl.extCap > 0 && sl.ringVar != "" {
			fmt.Fprintf(b, "%s[[maybe_unused]] %s %s[%du] = {0};\n", ind, e.cType(elemTy), sl.ringVar, sl.extCap)
		}
	}
}

func (e *emitter) emitChanCleanups(b *strings.Builder, slots []chanSlotInfo, depth int) {
	ind := indentStr(depth)
	for i := len(slots) - 1; i >= 0; i-- {
		sl := slots[i]
		pfx := "kd_" + e.typeKey(sl.chanType)
		fmt.Fprintf(b, "%s%s_destroy(&%s);\n", ind, pfx, sl.slotVar)
	}
}

// collectLocalIDs gathers all local variable IDs read, written, or bound in stmts.
func collectLocalIDs(stmts []ir.Stmt, out map[int]bool) {
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(ex ir.Expr) {
		if ex == nil {
			return
		}
		switch x := ex.(type) {
		case *ir.LocalGet:
			out[x.LocalID] = true
		case *ir.Unary:
			walkE(x.Operand)
		case *ir.Binary:
			walkE(x.Left)
			walkE(x.Right)
		case *ir.Cast:
			walkE(x.Src)
		case *ir.FieldGet:
			walkE(x.Base)
		case *ir.IndexGet:
			walkE(x.Base)
			walkE(x.Index)
		case *ir.StructLit:
			for _, f := range x.Fields {
				walkE(f.Val)
			}
		case *ir.ArrayLit:
			for _, el := range x.Elems {
				walkE(el)
			}
		case *ir.MakeEnum:
			for _, p := range x.Payload {
				walkE(p)
			}
		case *ir.TagOf:
			walkE(x.Val)
		case *ir.MemLoad:
			walkE(x.Addr)
		case *ir.MemEq:
			walkE(x.A)
			walkE(x.B)
			walkE(x.Len)
		case *ir.SliceMake:
			walkE(x.Ptr)
			walkE(x.Len)
		case *ir.SlicePtr:
			walkE(x.Slice)
		case *ir.SliceLen:
			walkE(x.Slice)
		case *ir.SliceSub:
			walkE(x.Slice)
			walkE(x.Start)
			walkE(x.End)
		case *ir.SimdOp:
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.MathUnary:
			walkE(x.Arg)
		case *ir.MathBinary:
			walkE(x.A)
			walkE(x.B)
		case *ir.Call:
			for _, a := range x.Args {
				walkE(a)
			}
		case *ir.ChanMake:
			walkE(x.Cap)
		case *ir.RecvExpr:
			walkE(x.Channel)
		case *ir.TryExpr:
			walkE(x.Operand)
		}
	}
	walkS = func(list []ir.Stmt) {
		for _, st := range list {
			switch s := st.(type) {
			case *ir.LocalSet:
				out[s.LocalID] = true
				walkE(s.Val)
			case *ir.GlobalSet:
				walkE(s.Val)
			case *ir.FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *ir.MemCopy:
				walkE(s.Dst)
				walkE(s.Src)
				walkE(s.Len)
			case *ir.MemZero:
				walkE(s.Dst)
				walkE(s.Len)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				out[s.ItemID] = true
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Fail:
				walkE(s.Val)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.ArenaBlock:
				if s.LocalID >= 0 {
					out[s.LocalID] = true
				}
				walkE(s.Capacity)
				walkS(s.Body)
			case *ir.RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *ir.MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					walkS(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					if arm.BindID >= 0 {
						out[arm.BindID] = true
					}
					walkE(arm.Channel)
					walkE(arm.SendVal)
					walkS(arm.Body)
				}
			case *ir.SendStmt:
				walkE(s.Channel)
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(stmts)
}

// collectLocalIDsExcludingPar gathers all local IDs referenced in root skipping the given target ParBlock.
func collectLocalIDsExcludingPar(root []ir.Stmt, target *ir.ParBlock, out map[int]bool) {
	var walkE func(ir.Expr)
	var walkS func([]ir.Stmt)
	walkE = func(ex ir.Expr) {
		if ex == nil {
			return
		}
		tmp := map[int]bool{}
		collectLocalIDs([]ir.Stmt{&ir.Eval{Expr: ex}}, tmp)
		for id := range tmp {
			out[id] = true
		}
	}
	walkS = func(list []ir.Stmt) {
		for _, st := range list {
			if pb, ok := st.(*ir.ParBlock); ok && pb == target {
				continue
			}
			switch s := st.(type) {
			case *ir.LocalSet:
				out[s.LocalID] = true
				walkE(s.Val)
			case *ir.GlobalSet:
				walkE(s.Val)
			case *ir.FieldSet:
				walkE(s.Base)
				walkE(s.Val)
			case *ir.IndexSet:
				walkE(s.Base)
				walkE(s.Index)
				walkE(s.Val)
			case *ir.MemStore:
				walkE(s.Addr)
				walkE(s.Val)
			case *ir.MemCopy:
				walkE(s.Dst)
				walkE(s.Src)
				walkE(s.Len)
			case *ir.MemZero:
				walkE(s.Dst)
				walkE(s.Len)
			case *ir.If:
				walkE(s.Cond)
				walkS(s.Then)
				walkS(s.Else)
			case *ir.While:
				walkE(s.Cond)
				walkS(s.Body)
			case *ir.ForRange:
				out[s.ItemID] = true
				walkE(s.Start)
				walkE(s.End)
				walkS(s.Body)
			case *ir.Switch:
				walkE(s.Scrutinee)
				for _, c := range s.Cases {
					walkS(c.Body)
				}
				walkS(s.Default)
			case *ir.Return:
				walkE(s.Val)
			case *ir.Fail:
				walkE(s.Val)
			case *ir.Defer:
				walkS(s.Body)
			case *ir.ArenaBlock:
				if s.LocalID >= 0 {
					out[s.LocalID] = true
				}
				walkE(s.Capacity)
				walkS(s.Body)
			case *ir.RforkBlock:
				walkE(s.Flags)
				walkS(s.Body)
			case *ir.MountStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.BindStmt:
				walkE(s.Source)
				walkE(s.Target)
				walkE(s.Flags)
			case *ir.ParBlock:
				for _, br := range s.Branches {
					walkS(br)
				}
			case *ir.AltBlock:
				for _, arm := range s.Arms {
					if arm.BindID >= 0 {
						out[arm.BindID] = true
					}
					walkE(arm.Channel)
					walkE(arm.SendVal)
					walkS(arm.Body)
				}
			case *ir.SendStmt:
				walkE(s.Channel)
				walkE(s.Val)
			case *ir.Eval:
				walkE(s.Expr)
			}
		}
	}
	walkS(root)
}

func (e *emitter) ptrFieldDecl(t ir.Type, name string) string {
	if t.Kind == ir.TypeArray && t.Elem != nil {
		var dims strings.Builder
		cur := t
		for cur.Kind == ir.TypeArray && cur.Elem != nil {
			fmt.Fprintf(&dims, "[%d]", cur.ArrayLen)
			cur = *cur.Elem
		}
		return fmt.Sprintf("%s (*%s)%s", e.cType(cur), name, dims.String())
	}
	ct := e.cType(t)
	if strings.HasSuffix(ct, "*") {
		return ct + "*" + name
	}
	return ct + " *" + name
}

func (e *emitter) localRef(l ir.Local) string {
	if e.captureMap != nil {
		if ref, ok := e.captureMap[l.ID]; ok {
			return ref
		}
	}
	return e.localCName(l)
}

func (e *emitter) localAddrExpr(l ir.Local) string {
	if e.captureRawPtr != nil {
		if p, ok := e.captureRawPtr[l.ID]; ok {
			return p
		}
	}
	return "&" + e.localCName(l)
}

// emitParBlock lowers Alef structured fork-join `par { br0; br1; ... }` using
// stack-allocated per-branch context structs and pthread_create + pthread_join.
// All branches are strictly joined before leaving the lexical scope (zero heap
// allocation for par frames, zero escaped threads or dangling stack pointers).
func (e *emitter) emitParBlock(b *strings.Builder, s *ir.ParBlock, depth int) error {
	n := len(s.Branches)
	if n == 0 {
		return nil
	}
	if n == 1 {
		return e.emitStmts(b, s.Branches[0], depth)
	}

	e.tmpSeq++
	parID := e.tmpSeq
	ind := indentStr(depth)

	// Identify which locals are referenced in each branch and outside this par block.
	outsideSet := make(map[int]bool)
	for _, p := range e.curFunc.Params {
		outsideSet[p.ID] = true
	}
	for id := range e.captureMap {
		outsideSet[id] = true
	}
	// Walk enclosing scope body (function body or enclosing par worker body).
	collectLocalIDsExcludingPar(e.scopeRootStmts, s, outsideSet)

	branchUsed := make([]map[int]bool, n)
	for i, br := range s.Branches {
		u := make(map[int]bool)
		collectLocalIDs(br, u)
		branchUsed[i] = u
	}

	type branchPlan struct {
		ctxType   string
		fnName    string
		captured  []ir.Local
		privLocal []ir.Local
		chanOrder []chanSlotInfo
		chanByID  map[int]chanSlotInfo
	}
	plans := make([]branchPlan, n)

	for i, br := range s.Branches {
		usedInSibling := make(map[int]bool)
		for j := 0; j < n; j++ {
			if j == i {
				continue
			}
			for id := range branchUsed[j] {
				usedInSibling[id] = true
			}
		}

		// Collect deterministic sorted list of captured vs branch-private locals.
		var ids []int
		for id := range branchUsed[i] {
			ids = append(ids, id)
		}
		sort.Ints(ids)

		plan := branchPlan{
			ctxType: fmt.Sprintf("_kd_par_ctx_%d_%d", parID, i),
			fnName:  fmt.Sprintf("_kd_par_fn_%d_%d", parID, i),
		}
		for _, id := range ids {
			loc := e.curFunc.LocalByID(id)
			if loc.Type.Kind == ir.TypeInvalid || loc.Type.Kind == ir.TypeVoid {
				continue
			}
			_, ownedByOuterChan := e.chanSlots[id]
			if outsideSet[id] || usedInSibling[id] || ownedByOuterChan {
				plan.captured = append(plan.captured, loc)
			} else {
				plan.privLocal = append(plan.privLocal, loc)
			}
		}

		// Emit hoisted context struct & worker function with isolated emitter state.
		var innerAltDecls []string
		savedCapture := e.captureMap
		savedRawPtr := e.captureRawPtr
		savedChanSlots := e.chanSlots
		savedChanOrder := e.chanOrderFn
		savedDefer := e.deferStk
		savedInPar := e.inParWorker
		savedRoot := e.scopeRootStmts
		savedAltDecls := e.altRRDecls

		chOrder, chByID, err := e.collectLocalChanSlots(e.curFunc, br, fmt.Sprintf("p%d_%d_", parID, i))
		if err != nil {
			return err
		}
		plan.chanOrder = chOrder
		plan.chanByID = chByID

		newCapture := make(map[int]string, len(plan.captured))
		newRawPtr := make(map[int]string, len(plan.captured))
		for _, loc := range plan.captured {
			fName := e.localCName(loc)
			newCapture[loc.ID] = "(*_kd_ctx->" + fName + ")"
			newRawPtr[loc.ID] = "_kd_ctx->" + fName
		}

		e.captureMap = newCapture
		e.captureRawPtr = newRawPtr
		e.chanSlots = chByID
		e.chanOrderFn = chOrder
		e.deferStk = nil
		e.inParWorker = true
		e.scopeRootStmts = br
		e.altRRDecls = nil

		var bodyBuf strings.Builder
		if err := e.emitStmts(&bodyBuf, br, 1); err != nil {
			e.captureMap = savedCapture
			e.captureRawPtr = savedRawPtr
			e.chanSlots = savedChanSlots
			e.chanOrderFn = savedChanOrder
			e.deferStk = savedDefer
			e.inParWorker = savedInPar
			e.scopeRootStmts = savedRoot
			e.altRRDecls = savedAltDecls
			return err
		}
		innerAltDecls = e.altRRDecls

		// Restore enclosing state (NOTE: any nested par hoisted into e.hoistedDefs stays
		// ahead of this worker function, preserving topological declaration order!).
		e.captureMap = savedCapture
		e.captureRawPtr = savedRawPtr
		e.chanSlots = savedChanSlots
		e.chanOrderFn = savedChanOrder
		e.deferStk = savedDefer
		e.inParWorker = savedInPar
		e.scopeRootStmts = savedRoot
		e.altRRDecls = savedAltDecls

		// Append context struct and static worker function to e.hoistedDefs.
		fmt.Fprintf(&e.hoistedDefs, "typedef struct {\n")
		if e.opts.UseFibers {
			e.hoistedDefs.WriteString("    uint32_t *_kd_par_done;\n")
		}
		if len(plan.captured) == 0 && !e.opts.UseFibers {
			e.hoistedDefs.WriteString("    uint8_t _unused;\n")
		} else {
			for _, loc := range plan.captured {
				fmt.Fprintf(&e.hoistedDefs, "    %s;\n", e.ptrFieldDecl(loc.Type, e.localCName(loc)))
			}
		}
		fmt.Fprintf(&e.hoistedDefs, "} %s;\n", plan.ctxType)
		if e.opts.UseFibers {
			fmt.Fprintf(&e.hoistedDefs, "static void %s([[maybe_unused]] kd_fiber_sched_t *_kd_sched, void *_kd_arg) {\n", plan.fnName)
		} else {
			fmt.Fprintf(&e.hoistedDefs, "static void *%s(void *_kd_arg) {\n", plan.fnName)
		}
		fmt.Fprintf(&e.hoistedDefs, "    [[maybe_unused]] %s *_kd_ctx = (%s *)_kd_arg;\n", plan.ctxType, plan.ctxType)
		e.emitChanSlotDecls(&e.hoistedDefs, plan.chanOrder, 1)
		for _, loc := range plan.privLocal {
			fmt.Fprintf(&e.hoistedDefs, "    [[maybe_unused]] %s = %s;\n",
				e.cDecl(loc.Type, e.localCName(loc)), e.zeroValue(loc.Type))
		}
		for _, decl := range innerAltDecls {
			fmt.Fprintf(&e.hoistedDefs, "    %s\n", decl)
		}
		e.hoistedDefs.WriteString(bodyBuf.String())
		if !stmtsEndWithReturn(br) {
			e.emitChanCleanups(&e.hoistedDefs, plan.chanOrder, 1)
			if e.opts.UseFibers {
				e.hoistedDefs.WriteString("    (*_kd_ctx->_kd_par_done)++;\n")
			} else {
				e.hoistedDefs.WriteString("    return NULL;\n")
			}
		}
		e.hoistedDefs.WriteString("}\n\n")

		plans[i] = plan
	}

	if e.opts.UseFibers {
		fmt.Fprintf(b, "%s{ /* par structured fork-join on cooperative fibers (%d branches) */\n", ind, n)
		fmt.Fprintf(b, "%s    kd_fiber_sched_t *_kd_fs_%d = kd_fiber_default_sched();\n", ind, parID)
		fmt.Fprintf(b, "%s    uint32_t _kd_pdone_%d = 0u;\n", ind, parID)
		for i, plan := range plans {
			ctxVar := fmt.Sprintf("_kd_pctx_%d_%d", parID, i)
			inits := make([]string, 0, len(plan.captured)+1)
			inits = append(inits, fmt.Sprintf("._kd_par_done = &_kd_pdone_%d", parID))
			for _, loc := range plan.captured {
				inits = append(inits, fmt.Sprintf(".%s = %s", e.localCName(loc), e.localAddrExpr(loc)))
			}
			fmt.Fprintf(b, "%s    %s %s = { %s };\n", ind, plan.ctxType, ctxVar, strings.Join(inits, ", "))
		}
		fmt.Fprintf(b, "%s    bool _kd_pfail_%d = false;\n", ind, parID)
		fmt.Fprintf(b, "%s    uint32_t _kd_pspawned_%d = 0u;\n", ind, parID)
		for i, plan := range plans {
			fmt.Fprintf(b, "%s    if (kd_fiber_spawn(_kd_fs_%d, %s, &_kd_pctx_%d_%d) >= 0) { _kd_pspawned_%d++; } else { _kd_pfail_%d = true; }\n",
				ind, parID, plan.fnName, parID, i, parID, parID)
		}
		fmt.Fprintf(b, "%s    if (_kd_pfail_%d) { kd_trap(11 /* EAGAIN */); }\n", ind, parID)
		fmt.Fprintf(b, "%s    kd_fiber_join_group(_kd_fs_%d, &_kd_pdone_%d, _kd_pspawned_%d);\n", ind, parID, parID, parID)
		fmt.Fprintf(b, "%s    if (_kd_fs_%d->stack_overflows > 0u) { kd_trap(75 /* EOVERFLOW */); }\n", ind, parID)
		fmt.Fprintf(b, "%s}\n", ind)
		return nil
	}

	// Emit stack-allocated context structs and structured pthread fork-join.
	fmt.Fprintf(b, "%s{ /* par structured fork-join (%d branches) */\n", ind, n)
	for i, plan := range plans {
		ctxVar := fmt.Sprintf("_kd_pctx_%d_%d", parID, i)
		if len(plan.captured) == 0 {
			fmt.Fprintf(b, "%s    %s %s = {0};\n", ind, plan.ctxType, ctxVar)
		} else {
			inits := make([]string, len(plan.captured))
			for j, loc := range plan.captured {
				inits[j] = fmt.Sprintf(".%s = %s", e.localCName(loc), e.localAddrExpr(loc))
			}
			fmt.Fprintf(b, "%s    %s %s = { %s };\n", ind, plan.ctxType, ctxVar, strings.Join(inits, ", "))
		}
	}

	spawnCount := n - 1
	thArr := fmt.Sprintf("_kd_pth_%d", parID)
	okArr := fmt.Sprintf("_kd_pok_%d", parID)
	fmt.Fprintf(b, "%s    pthread_t %s[%d];\n", ind, thArr, spawnCount)
	fmt.Fprintf(b, "%s    bool %s[%d] = { false };\n", ind, okArr, spawnCount)
	for i := 0; i < spawnCount; i++ {
		fmt.Fprintf(b, "%s    %s[%d] = (pthread_create(&%s[%d], NULL, %s, &_kd_pctx_%d_%d) == 0);\n",
			ind, okArr, i, thArr, i, plans[i].fnName, parID, i)
	}
	// Run final branch on the caller thread to eliminate one OS thread spawn.
	fmt.Fprintf(b, "%s    (void)%s(&_kd_pctx_%d_%d);\n", ind, plans[n-1].fnName, parID, n-1)
	fmt.Fprintf(b, "%s    bool _kd_pfail_%d = false;\n", ind, parID)
	fmt.Fprintf(b, "%s    for (size_t _kd_pi = 0u; _kd_pi < %du; _kd_pi++) {\n", ind, spawnCount)
	fmt.Fprintf(b, "%s        if (%s[_kd_pi]) { (void)pthread_join(%s[_kd_pi], NULL); }\n", ind, okArr, thArr)
	fmt.Fprintf(b, "%s        else { _kd_pfail_%d = true; }\n", ind, parID)
	fmt.Fprintf(b, "%s    }\n", ind)
	fmt.Fprintf(b, "%s    if (_kd_pfail_%d) { kd_trap(11 /* EAGAIN */); }\n", ind, parID)
	fmt.Fprintf(b, "%s}\n", ind)
	return nil
}

func timeoutArmDurExpr(arm ir.AltArm) (ir.Expr, bool) {
	if c, ok := arm.Channel.(*ir.Call); ok &&
		(c.FuncName == "timeout" || c.FuncName == "time::timeout" || c.FuncName == "alt::timeout") &&
		len(c.Args) == 1 {
		return c.Args[0], true
	}
	if arm.Channel == nil && !arm.IsDefault {
		if c, ok := arm.SendVal.(*ir.Call); ok &&
			(c.FuncName == "timeout" || c.FuncName == "time::timeout" || c.FuncName == "alt::timeout") &&
			len(c.Args) == 1 {
			return c.Args[0], true
		}
	}
	return nil, false
}

// emitAltBlock lowers Alef `alt { ... }` into deterministic round-robin polling
// backed by the seq_cst `kuda_alt_wait` coordinator (zero lost wakeups, zero busy-spin).
func (e *emitter) emitAltBlock(b *strings.Builder, s *ir.AltBlock, depth int) error {
	if len(s.Arms) == 0 {
		return nil
	}
	ind := indentStr(depth)
	e.tmpSeq++
	altID := e.tmpSeq

	var chanArms []ir.AltArm
	var defaultArm *ir.AltArm
	var timeoutArm *ir.AltArm
	var timeoutDur ir.Expr
	for i := range s.Arms {
		if s.Arms[i].IsDefault {
			defaultArm = &s.Arms[i]
		} else if dur, ok := timeoutArmDurExpr(s.Arms[i]); ok {
			timeoutArm = &s.Arms[i]
			timeoutDur = dur
		} else {
			chanArms = append(chanArms, s.Arms[i])
		}
	}
	if e.opts.UseFibers {
		return e.emitFiberAltBlock(b, altID, chanArms, defaultArm, timeoutArm, timeoutDur, depth)
	}

	if len(chanArms) == 0 {
		if defaultArm != nil {
			return e.emitStmts(b, defaultArm.Body, depth)
		}
		if timeoutArm != nil {
			durStr, err := e.emitExpr(timeoutDur)
			if err != nil {
				return err
			}
			fmt.Fprintf(b, "%s{\n", ind)
			fmt.Fprintf(b, "%s    const int64_t _kd_adead_%d = kd_clock_mono_ns() + (int64_t)(%s);\n", ind, altID, durStr)
			fmt.Fprintf(b, "%s    for (;;) {\n", ind)
			fmt.Fprintf(b, "%s        int64_t _kd_arem_%d = _kd_adead_%d - kd_clock_mono_ns();\n", ind, altID, altID)
			fmt.Fprintf(b, "%s        if (_kd_arem_%d <= 0) break;\n", ind, altID)
			fmt.Fprintf(b, "%s        const uint64_t _kd_agen_%d = kuda_alt_begin();\n", ind, altID)
			fmt.Fprintf(b, "%s        kuda_alt_wait_ns(_kd_agen_%d, _kd_arem_%d);\n", ind, altID, altID)
			fmt.Fprintf(b, "%s    }\n", ind)
			if err := e.emitStmts(b, timeoutArm.Body, depth+1); err != nil {
				return err
			}
			fmt.Fprintf(b, "%s}\n", ind)
			return nil
		}
		return nil
	}

	rrVar := fmt.Sprintf("_kd_alt_rr_%d", altID)
	e.altRRDecls = append(e.altRRDecls, fmt.Sprintf("[[maybe_unused]] uint32_t %s = 0u;", rrVar))
	doneLbl := fmt.Sprintf("_kd_alt_done_%d", altID)

	fmt.Fprintf(b, "%s{ /* alt structured channel select (%d arms, default=%v, timeout=%v) */\n",
		ind, len(chanArms), defaultArm != nil, timeoutArm != nil)
	if timeoutArm != nil {
		durStr, err := e.emitExpr(timeoutDur)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s    const int64_t _kd_adead_%d = kd_clock_mono_ns() + (int64_t)(%s);\n", ind, altID, durStr)
	}

	// Evaluate channel and send-value expressions exactly once before polling.
	chVars := make([]string, len(chanArms))
	valVars := make([]string, len(chanArms))
	elemTypes := make([]ir.Type, len(chanArms))
	chPfxs := make([]string, len(chanArms))
	for i, arm := range chanArms {
		if arm.Channel == nil || arm.Channel.Type().Kind != ir.TypeChan {
			return fmt.Errorf("emit/c23: alt arm %d requires a chan<T> expression", i)
		}
		chTy := arm.Channel.Type()
		chPfxs[i] = "kd_" + e.typeKey(chTy)
		elemTy := ir.TyI64
		if chTy.Elem != nil && chTy.Elem.Kind != ir.TypeVoid {
			elemTy = *chTy.Elem
		}
		elemTypes[i] = elemTy
		chStr, err := e.emitExpr(arm.Channel)
		if err != nil {
			return err
		}
		chVars[i] = fmt.Sprintf("_kd_ach_%d_%d", altID, i)
		fmt.Fprintf(b, "%s    %s %s = %s;\n", ind, e.cType(chTy), chVars[i], chStr)
		if arm.IsSend {
			vs, err := e.emitExpr(arm.SendVal)
			if err != nil {
				return err
			}
			valVars[i] = fmt.Sprintf("_kd_aval_%d_%d", altID, i)
			fmt.Fprintf(b, "%s    %s %s = %s;\n", ind, e.cType(elemTy), valVars[i], vs)
		}
	}

	fmt.Fprintf(b, "%s    const uint32_t _kd_astart_%d = %s++;\n", ind, altID, rrVar)
	loopInd := ind + "    "
	if defaultArm == nil {
		fmt.Fprintf(b, "%s    for (;;) {\n", ind)
		loopInd = ind + "        "
		fmt.Fprintf(b, "%sconst uint64_t _kd_agen_%d = kuda_alt_begin();\n", loopInd, altID)
	}

	fmt.Fprintf(b, "%sfor (uint32_t _kd_ak_%d = 0u; _kd_ak_%d < %du; _kd_ak_%d++) {\n",
		loopInd, altID, altID, len(chanArms), altID)
	fmt.Fprintf(b, "%s    switch ((_kd_astart_%d + _kd_ak_%d) %% %du) {\n",
		loopInd, altID, altID, len(chanArms))

	for i, arm := range chanArms {
		fmt.Fprintf(b, "%s    case %d: {\n", loopInd, i)
		caseInd := loopInd + "        "
		if arm.IsRecv {
			tmpVar := fmt.Sprintf("_kd_atmp_%d_%d", altID, i)
			fmt.Fprintf(b, "%s%s %s = %s;\n", caseInd, e.cType(elemTypes[i]), tmpVar, e.zeroValue(elemTypes[i]))
			fmt.Fprintf(b, "%sif (%s_try_recv(%s, &%s)) {\n", caseInd, chPfxs[i], chVars[i], tmpVar)
			if defaultArm == nil {
				fmt.Fprintf(b, "%s    kuda_alt_end();\n", caseInd)
			}
			if arm.BindID >= 0 {
				loc := e.curFunc.LocalByID(arm.BindID)
				fmt.Fprintf(b, "%s    %s = %s;\n", caseInd, e.localRef(loc), tmpVar)
			}
			if err := e.emitStmts(b, arm.Body, depth+4); err != nil {
				return err
			}
			if !stmtsEndWithReturn(arm.Body) {
				fmt.Fprintf(b, "%s    goto %s;\n", caseInd, doneLbl)
			}
			fmt.Fprintf(b, "%s}\n", caseInd)
		} else if arm.IsSend {
			fmt.Fprintf(b, "%sif (%s_try_send(%s, %s)) {\n", caseInd, chPfxs[i], chVars[i], valVars[i])
			if defaultArm == nil {
				fmt.Fprintf(b, "%s    kuda_alt_end();\n", caseInd)
			}
			if err := e.emitStmts(b, arm.Body, depth+4); err != nil {
				return err
			}
			if !stmtsEndWithReturn(arm.Body) {
				fmt.Fprintf(b, "%s    goto %s;\n", caseInd, doneLbl)
			}
			fmt.Fprintf(b, "%s}\n", caseInd)
		}
		fmt.Fprintf(b, "%sbreak;\n", caseInd)
		fmt.Fprintf(b, "%s    }\n", loopInd)
	}

	fmt.Fprintf(b, "%s    default: break;\n", loopInd)
	fmt.Fprintf(b, "%s    }\n", loopInd)
	fmt.Fprintf(b, "%s}\n", loopInd)

	if defaultArm == nil {
		if timeoutArm != nil {
			fmt.Fprintf(b, "%sconst int64_t _kd_arem_%d = _kd_adead_%d - kd_clock_mono_ns();\n", loopInd, altID, altID)
			fmt.Fprintf(b, "%sif (_kd_arem_%d <= 0) {\n", loopInd, altID)
			fmt.Fprintf(b, "%s    kuda_alt_end();\n", loopInd)
			if err := e.emitStmts(b, timeoutArm.Body, depth+3); err != nil {
				return err
			}
			if !stmtsEndWithReturn(timeoutArm.Body) {
				fmt.Fprintf(b, "%s    goto %s;\n", loopInd, doneLbl)
			}
			fmt.Fprintf(b, "%s}\n", loopInd)
			fmt.Fprintf(b, "%skuda_alt_wait_ns(_kd_agen_%d, _kd_arem_%d);\n", loopInd, altID, altID)
		} else {
			fmt.Fprintf(b, "%skuda_alt_wait(_kd_agen_%d);\n", loopInd, altID)
		}
		fmt.Fprintf(b, "%s    }\n", ind)
	} else {
		if err := e.emitStmts(b, defaultArm.Body, depth+1); err != nil {
			return err
		}
	}

	fmt.Fprintf(b, "%s    %s: (void)0;\n", ind, doneLbl)
	fmt.Fprintf(b, "%s}\n", ind)
	return nil
}

// emitFiberAltBlock lowers Alef `alt { ... }` onto `kd_fiber_alt` / `kd_fiber_timeout`
// with deterministic round-robin arm rotation and zero `<pthread.h>` dependency.
func (e *emitter) emitFiberAltBlock(
	b *strings.Builder,
	altID int,
	chanArms []ir.AltArm,
	defaultArm *ir.AltArm,
	timeoutArm *ir.AltArm,
	timeoutDur ir.Expr,
	depth int,
) error {
	ind := indentStr(depth)
	if len(chanArms) == 0 {
		if defaultArm != nil {
			return e.emitStmts(b, defaultArm.Body, depth)
		}
		if timeoutArm != nil {
			durStr, err := e.emitExpr(timeoutDur)
			if err != nil {
				return err
			}
			fmt.Fprintf(b, "%s{ /* alt timeout-only on cooperative fibers */\n", ind)
			fmt.Fprintf(b, "%s    kd_fiber_sched_t *_kd_fs_%d = kd_fiber_default_sched();\n", ind, altID)
			fmt.Fprintf(b, "%s    int64_t _kd_adur_%d = (int64_t)(%s);\n", ind, altID, durStr)
			fmt.Fprintf(b, "%s    if (_kd_fs_%d->cur_id >= 0) { kd_fiber_timeout(_kd_fs_%d, _kd_adur_%d); }\n", ind, altID, altID, altID)
			fmt.Fprintf(b, "%s    else { kd_fiber_park_wait_ns(_kd_fs_%d, _kd_adur_%d); }\n", ind, altID, altID)
			if err := e.emitStmts(b, timeoutArm.Body, depth+1); err != nil {
				return err
			}
			fmt.Fprintf(b, "%s}\n", ind)
		}
		return nil
	}

	rrVar := fmt.Sprintf("_kd_alt_rr_%d", altID)
	e.altRRDecls = append(e.altRRDecls, fmt.Sprintf("[[maybe_unused]] uint32_t %s = 0u;", rrVar))

	fmt.Fprintf(b, "%s{ /* alt structured channel select on cooperative fibers (%d arms, default=%v, timeout=%v) */\n",
		ind, len(chanArms), defaultArm != nil, timeoutArm != nil)
	fmt.Fprintf(b, "%s    kd_fiber_sched_t *_kd_fs_%d = kd_fiber_default_sched();\n", ind, altID)

	chVars := make([]string, len(chanArms))
	valVars := make([]string, len(chanArms))
	tmpVars := make([]string, len(chanArms))
	elemTypes := make([]ir.Type, len(chanArms))
	for i, arm := range chanArms {
		if arm.Channel == nil || arm.Channel.Type().Kind != ir.TypeChan {
			return fmt.Errorf("emit/c23: alt arm %d requires a chan<T> expression", i)
		}
		chTy := arm.Channel.Type()
		elemTy := ir.TyI64
		if chTy.Elem != nil && chTy.Elem.Kind != ir.TypeVoid {
			elemTy = *chTy.Elem
		}
		elemTypes[i] = elemTy
		chStr, err := e.emitExpr(arm.Channel)
		if err != nil {
			return err
		}
		chVars[i] = fmt.Sprintf("_kd_ach_%d_%d", altID, i)
		fmt.Fprintf(b, "%s    %s %s = %s;\n", ind, e.cType(chTy), chVars[i], chStr)
		if arm.IsSend {
			vs, err := e.emitExpr(arm.SendVal)
			if err != nil {
				return err
			}
			valVars[i] = fmt.Sprintf("_kd_aval_%d_%d", altID, i)
			fmt.Fprintf(b, "%s    %s %s = %s;\n", ind, e.cType(elemTy), valVars[i], vs)
		} else if arm.IsRecv {
			tmpVars[i] = fmt.Sprintf("_kd_atmp_%d_%d", altID, i)
			fmt.Fprintf(b, "%s    %s %s = %s;\n", ind, e.cType(elemTy), tmpVars[i], e.zeroValue(elemTy))
		}
	}

	fmt.Fprintf(b, "%s    const uint32_t _kd_astart_%d = %s++;\n", ind, altID, rrVar)
	fmt.Fprintf(b, "%s    kd_fiber_alt_arm_t _kd_arms_%d[%d];\n", ind, altID, len(chanArms))
	fmt.Fprintf(b, "%s    for (uint32_t _kd_ak_%d = 0u; _kd_ak_%d < %du; _kd_ak_%d++) {\n",
		ind, altID, altID, len(chanArms), altID)
	fmt.Fprintf(b, "%s        switch ((_kd_astart_%d + _kd_ak_%d) %% %du) {\n",
		ind, altID, altID, len(chanArms))
	for i, arm := range chanArms {
		fmt.Fprintf(b, "%s        case %d:\n", ind, i)
		fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].ch = %s ? &%s->sync : NULL;\n", ind, altID, altID, chVars[i], chVars[i])
		if arm.IsRecv {
			fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].buf = &%s;\n", ind, altID, altID, tmpVars[i])
			fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].op = KD_FIBER_ALT_RECV;\n", ind, altID, altID)
		} else if arm.IsSend {
			fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].buf = &%s;\n", ind, altID, altID, valVars[i])
			fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].op = KD_FIBER_ALT_SEND;\n", ind, altID, altID)
		} else {
			fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].buf = NULL;\n", ind, altID, altID)
			fmt.Fprintf(b, "%s            _kd_arms_%d[_kd_ak_%d].op = 0u;\n", ind, altID, altID)
		}
		fmt.Fprintf(b, "%s            break;\n", ind)
	}
	fmt.Fprintf(b, "%s        default: break;\n", ind)
	fmt.Fprintf(b, "%s        }\n", ind)
	fmt.Fprintf(b, "%s    }\n", ind)

	timeoutExpr := "-1"
	if defaultArm != nil {
		timeoutExpr = "0"
	} else if timeoutArm != nil {
		durStr, err := e.emitExpr(timeoutDur)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "%s    int64_t _kd_adur_%d = (int64_t)(%s);\n", ind, altID, durStr)
		fmt.Fprintf(b, "%s    if (_kd_adur_%d < 0) _kd_adur_%d = 0;\n", ind, altID, altID)
		timeoutExpr = fmt.Sprintf("_kd_adur_%d", altID)
	}

	fmt.Fprintf(b, "%s    const int32_t _kd_arc_%d = kd_fiber_alt(_kd_fs_%d, _kd_arms_%d, %du, %s);\n",
		ind, altID, altID, altID, len(chanArms), timeoutExpr)
	fmt.Fprintf(b, "%s    if (_kd_arc_%d >= 0) {\n", ind, altID)
	fmt.Fprintf(b, "%s        switch ((_kd_astart_%d + (uint32_t)_kd_arc_%d) %% %du) {\n",
		ind, altID, altID, len(chanArms))
	for i, arm := range chanArms {
		fmt.Fprintf(b, "%s        case %d: {\n", ind, i)
		if arm.IsRecv && arm.BindID >= 0 {
			loc := e.curFunc.LocalByID(arm.BindID)
			fmt.Fprintf(b, "%s            %s = %s;\n", ind, e.localRef(loc), tmpVars[i])
		}
		if err := e.emitStmts(b, arm.Body, depth+3); err != nil {
			return err
		}
		fmt.Fprintf(b, "%s            break;\n", ind)
		fmt.Fprintf(b, "%s        }\n", ind)
	}
	fmt.Fprintf(b, "%s        default: break;\n", ind)
	fmt.Fprintf(b, "%s        }\n", ind)
	if timeoutArm != nil && defaultArm == nil {
		fmt.Fprintf(b, "%s    } else if (_kd_arc_%d == KD_FIBER_ALT_TIMEOUT || _kd_arc_%d == KD_FIBER_ALT_NONE) {\n",
			ind, altID, altID)
		if err := e.emitStmts(b, timeoutArm.Body, depth+2); err != nil {
			return err
		}
	} else if defaultArm != nil {
		fmt.Fprintf(b, "%s    } else {\n", ind)
		if err := e.emitStmts(b, defaultArm.Body, depth+2); err != nil {
			return err
		}
	}
	fmt.Fprintf(b, "%s    }\n", ind)
	fmt.Fprintf(b, "%s}\n", ind)
	return nil
}
