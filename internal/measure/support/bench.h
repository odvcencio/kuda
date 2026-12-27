// The volatile dispatch pointer prevents hoisting a pure kernel out of the
// loop. A manual benchmark gets the calibrated count as its hidden parameter.
static uint64_t kd_batch(uint64_t n) {
#if KD_MANUAL
    kd_phase=KD_SETUP;
    kd_expected=n;
    kd_bench_ResetTimer();
    kd_bench_entry(n);
    if (!kd_stopped) kd_bench_StopTimer();
    return kd_elapsed;
#else
    uint64_t start=kd_tick();
    for (uint64_t i=0;i<n;i++) (void)kd_bench_entry();
    return kd_tick()-start;
#endif
}
int main(void) {
    kd_begin();
    if (KD_TEST) {
        kd_batch(1);
        return 0;
    }
    uint64_t n=KD_ITERS;
    if (KD_MODE) {
        kd_batch(KD_PROFILE_ITERS);
        return 0;
    }
    kd_batch(1);
    if (!n) {
        n=1;
        for (;;) {
            uint64_t elapsed=kd_batch(n);
            if (elapsed >= KD_DURATION/2 || n >= (1ull<<32)) break;
            n*=2;
        }
    }
    for (int i=0;i<KD_COUNT;i++) {
        atomic_store(&kd_nalloc,0);
        atomic_store(&kd_nbytes,0);
        atomic_store(&kd_peak,0);
        uint64_t ns=kd_batch(n);
        fprintf(kd_report,"sample %llu %llu %llu %llu %llu\n",
          (unsigned long long)n,(unsigned long long)ns,(unsigned long long)atomic_load(&kd_nalloc),
          (unsigned long long)atomic_load(&kd_nbytes),(unsigned long long)atomic_load(&kd_peak));
    }
    if (KD_LATENCY) {
        static uint64_t lat[1000000];
        uint64_t count=KD_ITERS?KD_ITERS:(n<100?100:n>4096?4096:n);
        for (uint64_t i=0;i<count;i++) lat[i]=kd_batch(1);
        for (uint64_t i=0;i<count;i++)
            fprintf(kd_report,"lat %llu\n",(unsigned long long)lat[i]);
    }
    return 0;
}
