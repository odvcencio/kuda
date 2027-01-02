# Cryptographic verification

[[toc]]

Kuda implements its core cryptographic primitives, TLS 1.3 client and server, and post-quantum algorithms (`std.pqc`, `std.mldsa`) in pure Kuda with zero C libraries or external dependencies. This chapter documents the automated known-answer tests (KATs), official Project Wycheproof corpus, OpenSSL 3.x differential oracle, and `@constant_time` compiler checks — along with what automated testing does **not** prove.

## Release verification summary (`v0.26.0`)

All cryptographic verification suites are wired into the **110-suite** release runner (`scripts/run_suites.kd`) and the 4-stage self-host packager (`scripts/package_selfhost_native.kd`):

| Layer | Suite | Coverage | Result |
| --- | --- | --- | --- |
| RFC / NIST / FIPS / ACVP KATs | `scripts/test_kudac_crypto_vectors.kd` | Five `stdlib/*_vectors_test.kd` packages under `kuda test --require-tests` | PASS |
| Official `C2SP/wycheproof` corpus | `scripts/test_kudac_wycheproof.kd` | Six unmodified JSON vector files vendored in `testdata/wycheproof/` (Apache-2.0, full `LICENSE`) | **1,977 / 1,977** PASS (`0` failed) |
| OpenSSL differential oracle | `scripts/test_kudac_crypto_diff.kd` | Pure-Kuda primitives compared byte-for-byte against `/usr/bin/openssl` (verified on OpenSSL 3.0.13) | **168 / 168** PASS (`0` failed) |
| Companion protocol & PQC suites | `test_kudac_tls.kd`, `test_kudac_mldsa.kd`, `test_kudac_pqc.kd`, `test_std_ec.kd`, `test_std_tls_server.kd`, `test_std_tls_mtls.kd` | Fault injection, NTT/InvNTT overflow guards, FIPS 203/204 ACVP `tcId=26`, mTLS | PASS |

## Official Project Wycheproof suite

[`scripts/test_kudac_wycheproof.kd`](https://github.com/odvcencio/kuda/blob/main/scripts/test_kudac_wycheproof.kd) parses and executes every vector (`valid`, `invalid`, and `acceptable`) from six unmodified JSON files vendored from `C2SP/wycheproof` commit `cb2308fa39a7451e03405ef4796d62dc9924d82d` (`testdata/wycheproof/NOTICE`):

| Vector file | Kuda API exercised | `valid` | `invalid` | `acceptable` | Total | Failed |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| `chacha20_poly1305_test.json` | `std.aead.{Seal, Open}` | 256 | 69 | 0 | 325 | 0 |
| `x25519_test.json` | `std.x25519.Shared` | 264 | 0 | 254 | 518 | 0 |
| `ecdsa_secp256r1_sha256_p1363_test.json` | `std.ec.{ValidKey, Verify}` | 173 | 89 | 0 | 262 | 0 |
| `ecdh_secp256r1_test.json` | Harness SPKI DER + `std.ec.{ValidKey, PublicKey}` | 330 | 52 | 230 | 612 | 0 |
| `hkdf_sha256_test.json` | `std.tls.{HkdfExtract, HkdfExpand}` | 83 | 3 | 0 | 86 | 0 |
| `hmac_sha256_test.json` | `std.crypto.HmacSha256Into` | 66 | 108 | 0 | 174 | 0 |
| **Total** | | **1,172** | **321** | **484** | **1,977** | **0** |

Key edge-case contracts enforced by the harness:

- **X25519 (`std.x25519.Shared`):** All 31 `acceptable` vectors flagged `LowOrderPublic` or `ZeroSharedSecret` must be rejected per RFC 8446 §7.4.2, and Kuda additionally guarantees the output buffer remains all-zero on rejection. The remaining 223 `acceptable` vectors (`Twist`, `NonCanonicalPublic`) must match the RFC 7748 shared secret byte-for-byte.
- **ECDH P-256 note:** `std.ec` does **not** expose an arbitrary-point ECDH `Shared` API (Kuda key agreement uses `std.x25519` and `std.pqc`). For `ecdh_secp256r1_test.json`, the harness validates strict RFC 5480 uncompressed SPKI DER encoding, calls `std.ec.ValidKey` on decoded points, and checks `std.ec.PublicKey` on normalized scalars for the 330 `valid` vectors only. Across non-`valid` vectors, 34 `invalid` and 229 `acceptable` cases are rejected by the SPKI parser, and 18 `invalid` plus 1 `acceptable` case are rejected by `std.ec.ValidKey`.
- **ECDSA P-256 signature format:** The vendored suite tests raw `r||s` P1363 signatures (`ecdsa_secp256r1_sha256_p1363_test.json`), matching `std.ec.Verify`.

## OpenSSL 3.0.13 differential oracle

[`scripts/test_kudac_crypto_diff.kd`](https://github.com/odvcencio/kuda/blob/main/scripts/test_kudac_crypto_diff.kd) cross-checks Kuda's pure-Kuda primitives against `/usr/bin/openssl` (verified on OpenSSL 3.0.13) across deterministic pseudo-random inputs and block-boundary lengths (`0, 1, 15, 16, 55, 56, 64, 119, 128, 135, 136, 200, 1024, 4096`):

| Primitive | OpenSSL reference command | Checks | Failed |
| --- | --- | ---: | ---: |
| `std.crypto.Sha256Into` | `openssl dgst -sha256 -r` | 20 | 0 |
| `std.crypto.HmacSha256Into` | `openssl mac -digest SHA256 -macopt hexkey:… HMAC` | 21 | 0 |
| `std.sha512.{Sha384Into, Sha512Into}` | `openssl dgst -{sha384,sha512} -r` | 28 | 0 |
| `std.pqc.{Sha3256Oneshot, Sha3512Oneshot, Shake128Squeeze, Shake256Squeeze}` | `openssl dgst -{sha3-256,sha3-512,shake128,shake256} -r` | 56 | 0 |
| `std.aead.{ChaCha20Block, Seal, Open}` | `openssl enc -chacha20` + `openssl mac POLY1305` (RFC 8439 §2.8.1) | 14 | 0 |
| `std.x25519.{Public, Shared}` | `openssl pkey -pubout` + `openssl pkeyutl -derive` (+ low-order reject) | 13 | 0 |
| `std.ec.{PublicKey, SignDeterministic, EncodeDerSig, ValidKey, Verify}` | Two-way `openssl ecparam`/`ec`/`pkeyutl -{sign,verify}` (+ tamper reject) | 16 | 0 |
| **Total** | | **168** | **0** |

:::note
If `/usr/bin/openssl` is not installed, `scripts/test_kudac_crypto_diff.kd` prints `SKIP` and exits `0`. When `/usr/bin/openssl` is present, any single mismatch fails closed with a non-zero exit code. Because `std.ec` does not expose a P-256 ECDH `Shared` function, P-256 key agreement is not differentially tested.
:::

## RFC, NIST, and FIPS known-answer suites

Five standalone test files under `stdlib/` verify public API boundaries directly under `kuda test --require-tests`:

| File | Standards covered | Key invariants checked |
| --- | --- | --- |
| `stdlib/aead_vectors_test.kd` | RFC 8439 §2.3.2, §2.4.2, §2.5.2, §2.8.2, Appendix A.5 | Single-bit flips across all 1,040 bits of the §2.8.2 ciphertext+tag leave output buffers unmodified; empty/partial/64-byte block boundaries; short key/nonce guards |
| `stdlib/x25519_vectors_test.kd` | RFC 7748 §5, §5.2 (1 and 1,000 iterations), §6.1 | Clamping equivalence, bit-255 masking (`2^255 + 9` masks to `9`, not mod `p`), rejection of 14 low-order and non-canonical encodings including the two Wycheproof order-8 points |
| `stdlib/ec_vectors_test.kd` | RFC 6979 §A.2.5 (P-256), FIPS 186-4, SEC 1 §2.3.3 | Scalar bounds (`d = 0, 1, n-1, n, n+1`), zero/out-of-range `r`/`s`, high-`s` complement acceptance per FIPS 186-4, single-byte infinity rejection, exact 72-byte `EncodeDerSig` checks |
| `stdlib/mldsa_vectors_test.kd` | NIST FIPS 204 ACVP ML-DSA-65 `keyGen` (`tcId=26`), Algorithms 2–3 & 21 | Bit-exact SHA3-256 digests of `pk`/`sk`, internal vs external domain separation, max 255-byte context accepted while 256-byte context is rejected and zeroes all 3,309 bytes of `sig_out`, direct `hint_bit_unpack` bounds |
| `stdlib/tls_vectors_test.kd` | RFC 5869, RFC 8446, RFC 8448 §3, RFC 7301 ALPN, `X25519MLKEM768` (`0x11EC`), mTLS | HKDF cases 1–3, 1-RTT key schedule, in-memory classical + hybrid PQ + mTLS round-trips, negative tamper tests (`TlsErr.Alert(120)`, `Record`, `BadRecord`, `BadFinished`, `KeyShare`, `CipherSuite`, `Version`) |

Note that `std.aead` and `std.tls` implement RFC 8439 `AEAD_CHACHA20_POLY1305` (`TLS_CHACHA20_POLY1305_SHA256`) exclusively; AES-256-GCM is not implemented in `std.*`.

## `@constant_time` checks and stack buffer clearing

Mark functions that handle keys, tags, or secret scalars with `@constant_time`. The compiler refuses secret-dependent branches, secret-dependent table indexing, mutable-memory alias patterns, indirect calls through function values, and variable-latency hardware division (`KD4401`):

```kuda
pkg main

@constant_time
func TagsEqual(a: []u8, b: []u8) -> bool {
    guard a.len == b.len else {
        return false
    }
    var diff: u8
    for i in 0..a.len {
        diff |= a[i] ^ b[i]
    }
    return diff == 0
}

func main() uses /io/stdout:wo {
    println("equal={}", TagsEqual(b"0123456789abcdef", b"0123456789abcdef"))
}
```

In `stdlib/ec.kd` and `stdlib/tls.kd`, internal scratch buffers are kept non-aliasing (avoiding `KD3002`) and sensitive handshake message buffers are wiped after use and inside `Clear`.

## Run the suites locally

From the root of a Kuda checkout:

```sh
kuda run scripts/test_kudac_crypto_vectors.kd -- "$(command -v kuda)"
kuda run scripts/test_kudac_wycheproof.kd
kuda run scripts/test_kudac_crypto_diff.kd
```

Or run the full 110-suite release matrix:

```sh
kuda run scripts/run_suites.kd -- /abs/path/to/kuda
```

## Honest scope limits

Automated known-answer tests and differential checks catch implementation bugs, but they do **not** establish the following:

- **No independent third-party human crypto audit:** Nobody outside the project has conducted a formal cryptographic review or equivalence proof of `std.tls`, `std.aead`, `std.x25519`, `std.ec`, `std.pqc`, or `std.mldsa`. For fetching dependencies, install `git` so `kuda get` relies on your system TLS stack.
- **No physical side-channel or empirical timing measurements:** Power analysis, EM emanation, fault injection, and `dudect`-style statistical timing-variance runs across CPU microarchitectures and compiler flags are out of scope.
- **No `std.ec` ECDH `Shared` API:** P-256 key agreement is not exposed by `std.ec` and is not tested; use `std.x25519` or hybrid `std.pqc` (`X25519MLKEM768`).
- **Limited ACVP & DER coverage:** The embedded ML-DSA-65 vector covers ACVP `keyGen` `tcId=26` only (not published `sigGen`/`sigVer` files), and the Wycheproof ECDSA suite exercises P1363 raw `r||s` signatures rather than ASN.1 DER signatures.
- **No live WAN TLS interop matrix:** Automated tests run in-memory client/server handshakes rather than live network sessions against OpenSSL, BoringSSL, rustls, or Go `crypto/tls`.

For the full repository inventory, see [`docs/CRYPTO_VERIFICATION.md`](https://github.com/odvcencio/kuda/blob/main/docs/CRYPTO_VERIFICATION.md).
