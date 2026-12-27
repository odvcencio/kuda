enum state { IDLE, RUNNING, STOPPED };

enum state advance(enum state current, int cancelled) {
    if (cancelled) return STOPPED;
    return current == IDLE ? RUNNING : current;
}
