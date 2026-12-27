unsigned checksum(const unsigned char *data, unsigned length) {
    unsigned sum = 0;
    for (unsigned i = 0; i < length; ++i) {
        sum += data[i];
    }
    return sum & 255u;
}
