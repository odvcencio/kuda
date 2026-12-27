unsigned gcd(unsigned a, unsigned b) {
    while (b != 0) {
        unsigned rem = a % b;
        a = b;
        b = rem;
    }
    return a;
}
