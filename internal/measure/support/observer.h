// Private to instrumented executables. The application keeps stdin/out/err.
// Trace records are bounded and only serialized after the workload returns.
#include <stdint.h>
#include <stdlib.h>
#include <stdio.h>
#include <time.h>
#include <signal.h>
#include <errno.h>
#include <sys/time.h>
#include <sys/resource.h>
#include <unistd.h>
#include <stdatomic.h>

static uint64_t kd_tick(void) {
    struct timespec t;
    // Darwin's CLOCK_MONOTONIC rounds to microseconds. Short, fixed-size
    // batches can otherwise finish in the same tick in every round.
#if defined(__APPLE__) && defined(CLOCK_UPTIME_RAW)
    const clockid_t clock = CLOCK_UPTIME_RAW;
#else
    const clockid_t clock = CLOCK_MONOTONIC;
#endif
    if (clock_gettime(clock, &t)) _Exit(123);
    return (uint64_t)t.tv_sec * 1000000000ULL + t.tv_nsec;
}
static _Atomic uint64_t kd_nalloc, kd_nbytes, kd_peak;
static FILE *kd_report;
enum { KD_CPU=1, KD_MEM, KD_STACK, KD_FIBER, KD_BLOCK, KD_STEAL, KD_CAP, KD_GPU, KD_REALTIME, KD_HEAP, KD_ARENA_ALLOC };
enum { KD_DEPTH=32, KD_RECORDS=32768 };
typedef struct kd_shadow {
    struct kd_shadow *parent;
    volatile sig_atomic_t site;
    uintptr_t base;
} kd_shadow;
static _Thread_local kd_shadow * _Atomic kd_top;
static _Atomic unsigned kd_hits[KD_SITES+1];

typedef struct {
    uint64_t value;
    uintptr_t ptr;
    unsigned site[KD_DEPTH];
} kd_record;
static kd_record kd_records[KD_RECORDS];
static _Atomic uint64_t kd_used;
static _Atomic int kd_on;
static uint64_t kd_total_cpu, kd_stop_cpu;
static uint64_t kd_cpu_tick(void) {
    struct timespec t;
    if (clock_gettime(CLOCK_PROCESS_CPUTIME_ID, &t)) _Exit(123);
    return (uint64_t)t.tv_sec*1000000000ULL+t.tv_nsec;
}
static void kd_record_event(int type, uint64_t value, uintptr_t ptr) {
    if (type != KD_MODE || !atomic_load_explicit(&kd_on,memory_order_relaxed)) return;
    uint64_t n = atomic_fetch_add_explicit(&kd_used,1,memory_order_relaxed);
    if (n >= KD_RECORDS) return;
    kd_record *r = kd_records+n;
    r->value = value;
    r->ptr = ptr;
    kd_shadow *f = atomic_load_explicit(&kd_top,memory_order_acquire);
    int i=0;
    for (; f && i<KD_DEPTH; ++i, f=f->parent) r->site[i]=f->site;
    if (i<KD_DEPTH) r->site[i]=0;
}
static void kd_leave(kd_shadow *f) {
    atomic_store_explicit(&kd_top, f->parent, memory_order_release);
}
static inline void kd_line(kd_shadow *f, unsigned site) {
    if (KD_COVER) atomic_fetch_add_explicit(&kd_hits[site],1,memory_order_relaxed);
    f->site = (sig_atomic_t)site;
}
static __attribute__((always_inline)) inline void kd_enter(kd_shadow *f, unsigned site) {
    kd_shadow *parent=atomic_load_explicit(&kd_top,memory_order_acquire);
    f->parent=parent;
    f->base=parent?parent->base:(uintptr_t)__builtin_frame_address(0);
    kd_line(f,site);
    atomic_store_explicit(&kd_top,f,memory_order_release);
    if (KD_MODE==KD_STACK) {
        uintptr_t p;
#if defined(__x86_64__)
        __asm__ volatile("mov %%rsp,%0" : "=r"(p));
#elif defined(__aarch64__)
        __asm__ volatile("mov %0, sp" : "=r"(p));
#else
        p=(uintptr_t)f;
#endif
        kd_record_event(KD_STACK, p>f->base?p-f->base:f->base-p,0);
    }
}
#if (KD_MODE && !KD_CONTRACTS) || KD_COVER
#define KD_OBSERVE(id) kd_shadow _kd_frame __attribute__((cleanup(kd_leave))); kd_enter(&_kd_frame,id)
#define KD_LINE(id) kd_line(&_kd_frame,id)
#else
#define KD_OBSERVE(id) ((void)0)
#define KD_LINE(id) ((void)0)
#endif

static inline void kd_account(uint64_t size) {
    if (!atomic_load_explicit(&kd_on,memory_order_relaxed)) return;
    atomic_fetch_add_explicit(&kd_nalloc,1,memory_order_relaxed);
    atomic_fetch_add_explicit(&kd_nbytes,size,memory_order_relaxed);
    kd_record_event(KD_MEM,size,0);
}
static inline void KD_ARENA(size_t size, size_t off) {
    if (!atomic_load_explicit(&kd_on,memory_order_relaxed)) return;
    kd_account(size);
    kd_record_event(KD_ARENA_ALLOC,size,off);
    uint64_t old=atomic_load_explicit(&kd_peak,memory_order_relaxed);
    while (old<off&&!atomic_compare_exchange_weak(&kd_peak,&old,off)) {}
}

#ifdef KD_WRAP_HEAP
// GNU ld --wrap only intercepts calls from the measured object.
void *__real_malloc(size_t);
void *__real_calloc(size_t,size_t);
void *__real_realloc(void *,size_t);
void __real_free(void *);
static void kd_alloc_event(void *p, size_t n) {
    if (p) { kd_account(n); kd_record_event(KD_HEAP,n,(uintptr_t)p); }
}
void *__wrap_malloc(size_t n) {
    void *p=__real_malloc(n); kd_alloc_event(p,n); return p;
}
void *__wrap_calloc(size_t n,size_t size) {
    void *p=__real_calloc(n,size); kd_alloc_event(p,n*size); return p;
}
void *__wrap_realloc(void *p,size_t n) {
    uintptr_t old=(uintptr_t)p;
    void *q=__real_realloc(p,n);
    if ((q || !n) && old) kd_record_event(KD_HEAP,0,old);
    kd_alloc_event(q,n); return q;
}
void __wrap_free(void *p) {
    if (p) kd_record_event(KD_HEAP,0,(uintptr_t)p);
    __real_free(p);
}
#endif

// Signal delivery uses a separate stack even on the small fiber stacks.
// No allocation, lock, stdio, unwinding library or system call in the sampler.
static void kd_sample(int sig) {
    (void)sig;
    kd_record_event(KD_CPU, 1, 0);
}
static void kd_sample_stack(void) {
    if (KD_MODE!=KD_CPU) return;
    static _Thread_local unsigned char mem[65536];
    stack_t alt={.ss_sp=mem,.ss_size=sizeof mem};
    if (sigaltstack(&alt,NULL)) _Exit(123);
}
static void kd_timer(int start) {
    if (KD_MODE!=KD_CPU) return;
    struct itimerval timer={0};
    if (start) {
        struct sigaction action={0};
        action.sa_handler=kd_sample;
        sigemptyset(&action.sa_mask);
        action.sa_flags=SA_RESTART|SA_ONSTACK;
        if (sigaction(SIGPROF,&action,NULL)) _Exit(123);
        timer.it_value.tv_usec=timer.it_interval.tv_usec=1000;
    }
    if (setitimer(ITIMER_PROF,&timer,NULL)) _Exit(123);
}
static void kd_end(void) {
    atomic_store(&kd_on,0);
    kd_timer(0);
    uint64_t n=atomic_load(&kd_used);
    if (KD_MODE==KD_CPU && n) {
        uint64_t cpu=(kd_stop_cpu?kd_stop_cpu:kd_cpu_tick())-kd_total_cpu;
        fprintf(kd_report,"period %llu\n",(unsigned long long)(cpu/n));
    }
    if (n>KD_RECORDS) fprintf(kd_report,"dropped %llu\n",(unsigned long long)(n-KD_RECORDS));
    for (unsigned i=0;i<n && i<KD_RECORDS;++i) {
        kd_record *r=&kd_records[i];
        fprintf(kd_report,"event %llu %llu",(unsigned long long)r->value,(unsigned long long)r->ptr);
        for (int j=0;j<KD_DEPTH && r->site[j];++j) fprintf(kd_report," %u",r->site[j]);
        fputc('\n',kd_report);
    }
    if (KD_COVER) for (unsigned i=1;i<=KD_SITES;++i)
        fprintf(kd_report,"hit %u %u\n",i,atomic_load(&kd_hits[i]));
    struct rusage ru;
    if (!getrusage(RUSAGE_SELF,&ru)) {
#ifdef __APPLE__
        fprintf(kd_report,"rss %llu\n",(unsigned long long)ru.ru_maxrss);
#else
        fprintf(kd_report,"rss %llu\n",(unsigned long long)ru.ru_maxrss*1024u);
#endif
    }
    if (fprintf(kd_report,"done\n")<0 || fclose(kd_report)) _Exit(123);
}
static void kd_begin(void) {
    kd_report=fdopen(3,"w");
    if (!kd_report || atexit(kd_end)) _Exit(123);
    kd_sample_stack();
    atomic_store(&kd_on,1);
    if (KD_MODE==KD_CPU) kd_total_cpu=kd_cpu_tick();
    kd_timer(1);
}


// An explicit timing region excludes fixture setup and teardown, including
// their allocations. The harness itself always runs serially.
static uint64_t kd_start_time, kd_elapsed;
static int kd_stopped;
// The caller supplies the calibrated operation count. Never report a
// batch that skipped, repeated or exited its measured loop early.
enum { KD_SETUP, KD_RUNNING, KD_COMPLETE };
static int kd_phase;
static uint64_t kd_expected;
static void kd_bench_require(int valid) {
    if (!valid) {
        fputs("invalid benchmark: run the full 0..b.N loop once between setup and teardown\n", stderr);
        _Exit(124);
    }
}
static inline void kd_bench_loop_begin(void) {
    kd_bench_require(kd_phase==KD_SETUP);
    kd_phase=KD_RUNNING;
}
static inline void kd_bench_loop_end(uint64_t completed) {
    kd_bench_require(kd_phase==KD_RUNNING && completed==kd_expected);
    kd_phase=KD_COMPLETE;
}
static void kd_bench_ResetTimer(void) {
    kd_bench_require(kd_phase==KD_SETUP);
    atomic_store(&kd_nalloc,0);
    atomic_store(&kd_nbytes,0);
    atomic_store(&kd_peak,0);
    if (KD_MODE==KD_CPU) { kd_total_cpu=kd_cpu_tick(); kd_stop_cpu=0; }
    atomic_store(&kd_used,0);
    atomic_store(&kd_on,1);
    kd_stopped=0;
    kd_start_time=kd_tick();
}
static void kd_bench_StopTimer(void) {
    kd_bench_require(kd_phase==KD_COMPLETE);
    if (!kd_stopped) {
        kd_elapsed=kd_tick()-kd_start_time;
        if (KD_MODE==KD_CPU) kd_stop_cpu=kd_cpu_tick();
        kd_stopped=1;
        atomic_store(&kd_on,0);
    }
}
#define kd_bench_Consume(v) ({ __auto_type _kd_value = (v); __asm__ volatile("" : : "m"(_kd_value) : "memory"); })

// Scope exits include early returns. The counter covers allocations made
// by all threads during the call, so parallel work is charged conservatively.
#if KD_CONTRACTS
typedef struct {
    kd_shadow site;
    uint64_t start, allocs;
} kd_timed_call;
static void kd_timer_done(kd_timed_call *call) {
    uint64_t elapsed=kd_tick()-call->start;
    uint64_t n=atomic_load(&kd_nalloc)-call->allocs;
    kd_record_event(KD_REALTIME,elapsed,n);
    kd_leave(&call->site);
}
#define KD_TIMED(id) kd_timed_call _kd_call __attribute__((cleanup(kd_timer_done))); kd_enter(&_kd_call.site,id); _kd_call.allocs=atomic_load(&kd_nalloc); _kd_call.start=kd_tick()
#else
#define KD_TIMED(id) ((void)0)
#endif
