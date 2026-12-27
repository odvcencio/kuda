struct meter {
    double sum;
    unsigned samples;
};

void observe(struct meter *m, double sample) {
    m->sum += sample;
    m->samples++;
}

double mean(const struct meter *m) {
    return m->samples ? m->sum / m->samples : 0.0;
}
