int retain_positive(int *values, int n) {
    int kept = 0;
    for (int i = 0; i < n; ++i) {
        if (values[i] <= 0) continue;
        values[kept++] = values[i];
    }
    return kept;
}
