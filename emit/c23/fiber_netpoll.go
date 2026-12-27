package c23

// Only programs with both fibers and net.* include these fragments.
const fiberNetPollTypesC = `#if defined(__linux__)
#define KD_FIBER_NETPOLL 1
#include <errno.h>
#include <sys/epoll.h>
#include <sys/eventfd.h>

enum {
    KD_NETPOLL_MAX_WAITERS = 256,
    KD_NETPOLL_FREE = 0, KD_NETPOLL_WAITING, KD_NETPOLL_READY,
    KD_NETPOLL_TIMEOUT, KD_NETPOLL_ERR
};
typedef struct {
    int fd;
    uint32_t events;
    int32_t fiber_id;
    uint32_t gen;
    int64_t deadline_ns;
    uint8_t state;
} kd_netpoll_waiter_t;

/* A wait that cannot use epoll keeps a close notice on its fiber stack. */
typedef struct kd_netpoll_fallback {
    int fd;
    struct kd_netpoll_fallback *next;
} kd_netpoll_fallback_t;
#endif
`

const fiberNetPollInitC = `#if defined(__linux__)
/* The scheduler owns both descriptors until all workers have joined. */
static void kd_netpoll_shutdown(kd_fiber_sched_t *s) {
    if (s->wake_efd >= 0) close(s->wake_efd);
    if (s->epfd >= 0) close(s->epfd);
    s->wake_efd = s->epfd = -1;
}

static void kd_netpoll_init(kd_fiber_sched_t *s) {
    s->net_waiting = s->net_generation = 0;
    s->fallback = NULL;
    s->poller_sleeping = false;
    memset(s->waiters, 0, sizeof(s->waiters));
    s->wake_efd = -1;
    s->epfd = epoll_create1(EPOLL_CLOEXEC);
    if (s->epfd < 0) return;
    s->wake_efd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
    struct epoll_event ev = { .events = EPOLLIN };
    ev.data.u64 = 0;
    if (s->wake_efd < 0 || epoll_ctl(s->epfd, EPOLL_CTL_ADD, s->wake_efd, &ev) < 0)
        kd_netpoll_shutdown(s);
}

/* park_mu protects both the sleep decision and every work publication.
   A write before epoll_wait starts stays readable until the poller drains it. */
static inline void kd_netpoll_notify(kd_fiber_sched_t *s) {
    if (!s->poller_sleeping) return;
    uint64_t one = 1;
    while (write(s->wake_efd, &one, sizeof(one)) < 0 && errno == EINTR) {}
}
#endif

`

const fiberNetPollC = `#if defined(__linux__)
/* All table operations run under park_mu. Keep readiness until the fiber
   resumes so close can still revoke it. A canceled slot can be reused at
   once because its original fiber ID stays live until that fiber returns. */
static void kd_netpoll_finish(kd_fiber_sched_t *s, kd_netpoll_waiter_t *p, uint8_t state) {
    p->state = state;
    --s->net_waiting;
    kd_fiber_wake_id(s, p->fiber_id);
}

static void kd_netpoll_cancel(kd_fiber_sched_t *s, int fd) {
    bool registered = false;
    for (int i = 0; i < KD_NETPOLL_MAX_WAITERS; ++i) {
        kd_netpoll_waiter_t *p = &s->waiters[i];
        if (p->fd != fd) continue;
        if (p->state == KD_NETPOLL_WAITING) {
            registered = true;
            kd_netpoll_finish(s, p, KD_NETPOLL_FREE);
        } else if (p->state == KD_NETPOLL_READY) {
            p->state = KD_NETPOLL_FREE;
        }
    }
    if (registered) (void)epoll_ctl(s->epfd, EPOLL_CTL_DEL, fd, NULL);
}

/* One registration per descriptor. Replace the generation on every arm,
   including when a second reader or writer joins a wait already in flight. */
static bool kd_netpoll_arm(kd_fiber_sched_t *s, int fd, bool adding) {
    uint32_t mask = 0;
    int count = 0;
    if (++s->net_generation == 0) ++s->net_generation;
    for (int i = 0; i < KD_NETPOLL_MAX_WAITERS; ++i) {
        kd_netpoll_waiter_t *p = &s->waiters[i];
        if (p->state != KD_NETPOLL_WAITING || p->fd != fd) continue;
        mask |= p->events;
        p->gen = s->net_generation;
        ++count;
    }
    if (!count) {
        (void)epoll_ctl(s->epfd, EPOLL_CTL_DEL, fd, NULL);
        return true;
    }
    struct epoll_event ev = { .events = mask | EPOLLONESHOT };
    ev.data.u64 = ((uint64_t)s->net_generation << 32) | (uint32_t)fd;
    int op = adding && count == 1 ? EPOLL_CTL_ADD : EPOLL_CTL_MOD;
    if (epoll_ctl(s->epfd, op, fd, &ev) == 0) return true;
    if (op == EPOLL_CTL_ADD && errno == EEXIST)
        return epoll_ctl(s->epfd, EPOLL_CTL_MOD, fd, &ev) == 0;
    if (op == EPOLL_CTL_MOD && errno == ENOENT)
        return epoll_ctl(s->epfd, EPOLL_CTL_ADD, fd, &ev) == 0;
    return false;
}

[[maybe_unused]] static int kd_netpoll_wait(kd_fiber_sched_t *s, int32_t id, int fd,
                                           uint32_t events, int64_t deadline, kd_netpoll_fallback_t *fallback) {
    KD_LOCK(s->park_mu);
    int i = 0;
    while (i < KD_NETPOLL_MAX_WAITERS && s->waiters[i].state != KD_NETPOLL_FREE) ++i;
    if (s->epfd < 0 || i == KD_NETPOLL_MAX_WAITERS) goto use_poll;
    kd_netpoll_waiter_t *p = &s->waiters[i];
    p->fd = fd;
    p->events = events;
    p->fiber_id = id;
    p->deadline_ns = deadline;
    p->state = KD_NETPOLL_WAITING;
    if (!kd_netpoll_arm(s, fd, true)) {
        int err = errno;
        p->state = KD_NETPOLL_FREE;
        kd_netpoll_cancel(s, fd);
        if (err != EBADF) goto use_poll;
        KD_UNLOCK(s->park_mu);
        return EBADF;
    }
    ++s->net_waiting;
    s->slots[id].state = KD_FIBER_WAIT_CHAN;
    if (deadline) kd_netpoll_notify(s);
    KD_UNLOCK(s->park_mu);
    kd_fiber_suspend(s, KD_POST_PARK);
    KD_LOCK(s->park_mu);
    uint8_t state = KD_NETPOLL_ERR;
    if (p->fiber_id == id && p->state != KD_NETPOLL_FREE) {
        state = p->state;
        p->state = KD_NETPOLL_FREE;
    }
    KD_UNLOCK(s->park_mu);
    return state == KD_NETPOLL_READY ? 0 : state == KD_NETPOLL_TIMEOUT ? ETIMEDOUT : EBADF;

use_poll:
    fallback->fd = fd;
    fallback->next = s->fallback;
    s->fallback = fallback;
    KD_UNLOCK(s->park_mu);
    return -1;
}

[[maybe_unused]] static int kd_netpoll_check_fallback(kd_fiber_sched_t *s, kd_netpoll_fallback_t *f, int result) {
    KD_LOCK(s->park_mu);
    if (f->fd < 0) result = EBADF;
    if (result >= 0) {
        kd_netpoll_fallback_t **link = &s->fallback;
        while (*link != f) link = &(*link)->next;
        *link = f->next;
    }
    KD_UNLOCK(s->park_mu);
    return result;
}

static void kd_netpoll_event(kd_fiber_sched_t *s, uint64_t key, uint32_t events) {
    int fd = (int)(uint32_t)key;
    uint32_t gen = (uint32_t)(key >> 32);
    bool matched = false;
    for (int i = 0; i < KD_NETPOLL_MAX_WAITERS; ++i) {
        kd_netpoll_waiter_t *p = &s->waiters[i];
        if (p->state != KD_NETPOLL_WAITING || p->fd != fd || p->gen != gen) continue;
        matched = true;
        if (events & (p->events | EPOLLERR | EPOLLHUP)) kd_netpoll_finish(s, p, KD_NETPOLL_READY);
    }
    if (matched && !kd_netpoll_arm(s, fd, false)) kd_netpoll_cancel(s, fd);
}

/* Only one worker waits in the kernel. Other workers may publish new work
   or earlier timers while it sleeps. Periodic nonblocking checks also give
   sockets a turn when runnable fibers keep the queues full. */
static void kd_netpoll_run(kd_fiber_sched_t *s, int64_t earliest, bool block) {
    if (block) {
        for (int i = 0; i < KD_NETPOLL_MAX_WAITERS; ++i) {
            kd_netpoll_waiter_t *p = &s->waiters[i];
            if (p->state == KD_NETPOLL_WAITING && p->deadline_ns &&
                (!earliest || p->deadline_ns < earliest)) earliest = p->deadline_ns;
        }
        s->poller_sleeping = true;
        KD_UNLOCK(s->park_mu);
    }
    struct epoll_event events[32];
    int n;
    do {
        int ms = block ? -1 : 0;
        if (block && earliest) {
            int64_t ns = earliest - kd_fiber_now_ns();
            int64_t rounded = ns <= 0 ? 0 : 1 + (ns - 1) / 1000000LL;
            ms = rounded > INT32_MAX ? INT32_MAX : (int)rounded;
        }
        n = epoll_wait(s->epfd, events, 32, ms);
    } while (n < 0 && errno == EINTR);
    if (block) {
        KD_LOCK(s->park_mu);
        s->poller_sleeping = false;
    }
    for (int i = 0; i < n; ++i) {
        uint64_t key = events[i].data.u64;
        if (key) kd_netpoll_event(s, key, events[i].events);
        else {
            uint64_t count;
            while (read(s->wake_efd, &count, sizeof(count)) < 0 && errno == EINTR) {}
        }
    }
    int64_t now = kd_fiber_now_ns();
    for (int i = 0; i < KD_NETPOLL_MAX_WAITERS; ++i) {
        kd_netpoll_waiter_t *p = &s->waiters[i];
        if (p->state != KD_NETPOLL_WAITING) continue;
        if (n < 0) kd_netpoll_cancel(s, p->fd);
        else if (p->deadline_ns && now >= p->deadline_ns) {
            kd_netpoll_finish(s, p, KD_NETPOLL_TIMEOUT);
            if (!kd_netpoll_arm(s, p->fd, false)) kd_netpoll_cancel(s, p->fd);
        }
    }
}
#endif

`
