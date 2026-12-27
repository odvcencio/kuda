struct queue {
    int entries[32];
    unsigned head;
    unsigned count;
};

int pop(struct queue *q, int *out) {
    if (!q->count) return 0;
    *out = q->entries[q->head];
    q->head = (q->head + 1) % 32;
    --q->count;
    return 1;
}
