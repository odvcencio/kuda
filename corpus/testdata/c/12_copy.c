int copy_label(char *dst, const char *src, int capacity) {
    if (capacity < 1) return -1;
    int i = 0;
    while (i + 1 < capacity && src[i]) {
        dst[i] = src[i];
        i++;
    }
    dst[i] = '\0';
    return i;
}
