# Cryptographic Verification & Known-Answer Test Inventory

This document summarizes the automated RFC, NIST FIPS, and Wycheproof-derived
known-answer test (KAT) suites added for Kuda's pure-Kuda cryptographic standard
library modules.

## Test Suites

| Suite | Package / Mode | Standards Covered | Public APIs Verified |
|---|---|---|---|
| [`stdlib/aead_vectors_test.kd`](../stdlib/aead_vectors_test.kd) | `pkg std.aead` (`kuda test`) | RFC 8439 §2.3.2, §2.4.2, §2.5.2, §2.8.2, Appendix A.5 | `ChaCha20Block`, `ChaCha20Xor`, `Poly1305Tag`, `Seal`, `Open` |
| [`stdlib/x25519_vectors_test.kd`](../stdlib/x25519_vectors_test.kd) | `pkg std.x25519` (`kuda test`) | RFC 7748 §5, §5.2 (1 and 1,000 iterations), §6.1; low-order / non-canonical encodings (including the two order-8 points from Wycheproof) | `Public`, `Shared` |
| [`stdlib/ec_vectors_test.kd`](../stdlib/ec_vectors_test.kd) | `pkg ec_vectors_test` (`kuda test`) | RFC 6979 §A.2.5 (P-256); NIST FIPS 186-4; SEC 1 §2.3.3; Wycheproof-style negative signature & key edge cases | `PublicKey`, `SignDeterministic`, `Verify`, `ValidKey`, `EncodeDerSig` |
| [`stdlib/mldsa_vectors_test.kd`](../stdlib/mldsa_vectors_test.kd) | `pkg std.mldsa` (`kuda test`) | NIST FIPS 204 ACVP ML-DSA-65 `keyGen` (`tcId=26`), internal & external pure signing/verification (Algorithms 2–3), direct `hint_bit_unpack` (Algorithm 21) | `MlDsa65KeyGenInternal`, `MlDsa65SignInternal`, `MlDsa65VerifyInternal`, `MlDsa65SignDeterministic`, `MlDsa65Verify` (plus package-private `hint_bit_unpack`) |
| [`stdlib/tls_vectors_test.kd`](../stdlib/tls_vectors_test.kd) | `pkg tls_vectors_test` (`kuda test`) | RFC 5869 (cases 1–3); RFC 8446 §4.2.1, §4.2.8, §5.3; RFC 8448 §3; RFC 7301 ALPN; `draft-ietf-tls-ecdhe-mlkem` (`X25519MLKEM768`, `0x11EC`); mTLS | `HkdfExtract`, `HkdfExpand`, `ExpandLabel`, `HandshakeSecret`, `MasterSecret`, `FinishedMac`, `RecordNonce`, `Start`, `StartHybrid`, `Take`, `Pending`, `Sent`, `Data`, `Clear`, `IsOpen`, `NegotiatedGroup`, `IsPostQuantum`, `OfferAlpn`, `NegotiatedAlpn`, `ServerStartHandshake`, `ServerStartHandshakeMtls`, `ServerFinishHandshake`, `ServerTakeClientFinished`, `ServerTakeClientFlight`, `IsMutualTls`, `PeerCommonName`, `PeerCertSha256` |

Existing companion suites under `scripts/` remain part of release verification:

- `scripts/test_kudac_tls.kd` (RFC 7748, RFC 8439, RFC 5869, FIPS 180-4 SHA-384/512, RFC 6979 P-256/P-384, RSA, X.509, RFC 8448, and fault-injection client tests)
- `scripts/test_kudac_mldsa.kd` (ML-DSA-65 NTT/InvNTT overflow guards, ACVP `tcId=26`, hedged & OS-rand round-trips, hint/tamper guards)
- `scripts/test_kudac_pqc.kd` (FIPS 202 SHA3-512/SHAKE128, FIPS 203 ACVP ML-KEM-768 `tcId=26`, `X25519MLKEM768` hybrid KEM & small-order rejection)
- `scripts/test_std_ec.kd`, `scripts/test_std_tls_server.kd`, `scripts/test_std_tls_mtls.kd`

## Detailed Coverage Summary

### `std.aead` (RFC 8439)
- ChaCha20 64-byte block function (§2.3.2) and multi-block + partial-block stream XOR (§2.4.2).
- Poly1305 one-time MAC (§2.5.2).
- `AEAD_CHACHA20_POLY1305` seal/open KATs for both §2.8.2 (114-byte plaintext) and Appendix A.5 (265-byte plaintext).
- Empty plaintext edge cases (with and without AAD) across both keys/nonces.
- Single-bit flips across all 1,040 bits of the §2.8.2 output (130 bytes × 8 bits), verifying `Open` returns `false` and leaves the buffer unchanged.
- AAD and nonce tamper rejection, truncated valid ciphertext/tag, and block-boundary round-trips across all combinations of plaintext and AAD lengths in `{0, 1, 15, 16, 17, 63, 64, 65}`.
- Short and oversized key/nonce and undersized buffer checks verifying failure leaves the buffer unchanged.

### `std.x25519` (RFC 7748)
- Single-shot scalar multiplication KATs (§5.2), including bit-255 masking.
- Iterative clamping vectors at 1 and 1,000 iterations (§5.2).
- Diffie-Hellman key exchange KAT (§6.1, Alice/Bob public keys and shared secret).
- Scalar clamping equivalence explicitly toggling low 3 bits (`0x07`), forced bit 254 (`0x40`), and cleared bit 255 (`0x80`).
- Modular reduction (`p + 9` ≡ `9 (mod p)`) distinguished from bit-255 masking (`2^255 + 9` masks to `9` per RFC 7748 §5, rather than reducing mod `p` to `28`).
- Rejection of 14 low-order and non-canonical high-bit-set encodings (`0`, `1`, `p-1`, `p`, `p+1`, the two order-8 points from Wycheproof, and their bit-255-set variants), plus additional private scalar pairings against the two order-8 points.
- Length-guard failures for 31-byte and 33-byte slices.

### `std.ec` (RFC 6979 / FIPS 186-4 / SEC 1 / Wycheproof-style P-256)
- RFC 6979 §A.2.5 P-256 `PublicKey`, `SignDeterministic`, and `Verify` for `"sample"` and `"test"`.
- Scalar boundary checks: `d = 1` (`G`), `d = n - 1` (`-G`), and refusal of `d = 0`, `d = n`, `d = n + 1` verifying all 65 bytes of `pub_out` and all 32 bytes each of `r_out`/`s_out` remain unmodified.
- Negative verification checks: `r = 0`, `s = 0`, `(0, 0)`, `r = n`, `s = n`, `r = n + 1`, `s = n + 1`, swapped `(s, r)`, and single-bit flips in every byte of digest, `r`, and `s`.
- High-`s`/low-`s` complement verification (`(r, n - s)` verifies per FIPS 186-4).
- Public key validation checks: SEC 1 §2.3.3 single-byte infinity encoding (`0x00`), invalid uncompressed affine point `(0, 0)` (`0x04 || 0^64`), off-curve point, `x = p` and `y = p` independently, invalid prefixes (`0x00`, `0x02`, `0x03`, `0x05`, `0x06`, `0x07`), and wrong key/digest lengths.
- Full 72-byte exact comparison for `EncodeDerSig` with high-bit `0x00` padding, leading-zero trimming, and undersized buffer rejection.

### `std.mldsa` (FIPS 204 ML-DSA-65)
- NIST ACVP `keyGen` `tcId=26` bit-exact SHA3-256 digests of `pk` and `sk` (no published ACVP `sigGen` or `sigVer` vectors are embedded in this file).
- Internal deterministic round-trip (`MlDsa65SignInternal`/`MlDsa65VerifyInternal`) and external pure determinism (`MlDsa65SignDeterministic` repeated and cross-checked against `MlDsa65SignInternal` over `0x00 || len(ctx) || ctx || message`).
- Domain separation between internal and external APIs, empty message support, context separation including max 255-byte context.
- Single-bit flips across all 32 bytes of message, sampled offsets across `c_tilde`, `z`, and hints in `sig`, and across `rho` and `t1` in `pk`.
- Length rejection (seed, `pk`, `sk`, `rnd`, `sig`) tested against valid internal and external baselines, oversized `ctx` (`> 255`) failing closed and zeroing all 3,309 bytes of `sig_out`.
- Direct unit tests of `hint_bit_unpack` (FIPS 204 Algorithm 21): valid empty/non-empty hints, duplicate/non-monotonic indices, decreasing cumulative counts, count `> omega`, guaranteed nonzero trailing padding rejection, and short slice rejection.

### `std.tls` (RFC 5869 / RFC 8446 / RFC 8448 / RFC 7301 / mTLS)
- RFC 5869 HKDF-Extract and HKDF-Expand (SHA-256) test cases 1, 2, and 3.
- RFC 8448 §3 1-RTT key schedule: X25519 share/secret, early secret, handshake secret, `c hs traffic`, `s hs traffic`, 16-byte server handshake `key` derivation (RFC 8448 §3 uses `TLS_AES_128_GCM_SHA256`; this test validates `ExpandLabel` only, not AES-128-GCM encryption), `iv`, `RecordNonce` (sequences `0`, `1`, and `0x0102030405060708` per RFC 8446 §5.3), master secret, server & client `FinishedMac`, and `c ap traffic`/`s ap traffic`.
- In-memory client + server handshake round-trips with self-signed and CA-issued P-256 certificates:
  - Classical X25519 with ALPN priority negotiation (`h2,http/1.1` vs `http/1.1,h2` -> `http/1.1`) and encrypted application data delivery.
  - Hybrid PQ `X25519MLKEM768` (`0x11EC`, `IsPostQuantum == true`) with strict downgrade refusal.
  - Hybrid PQ mutual TLS (mTLS) verifying `IsMutualTls`, `PeerCommonName`, and `PeerCertSha256`.
- Negative tamper tests (with clean server resets and specific error assertions): mismatched ALPN (`TlsErr.Alert(120)`), truncated ClientHello (`TlsErr.Record`), invalid record content type (`TlsErr.Record`), implementation-specific legacy record major-version check (`TlsErr.Record`; RFC 8446 §5.1 recommends ignoring legacy record version after receipt), AEAD tag bit-flip in server flight and client Finished (`TlsErr.BadRecord`), invalid Finished MAC inside a validly encrypted record (`TlsErr.BadFinished`), truncated genuine ServerHello (`TlsErr.Record`), strict hybrid downgrade refusal (`TlsErr.KeyShare`), wrong cipher suite (`TlsErr.CipherSuite`), invalid `supported_versions` selection `0x0303` (`TlsErr.Version`), TLS 1.2 ServerHello omitting extensions (`TlsErr.Version`), and all-zero small-order X25519 ServerHello key share (`TlsErr.KeyShare`).

## Scope Notes & Findings

### Algorithms Not Implemented in `std.*`
- **AES-256-GCM (NIST SP 800-38D):** Kuda's `std.aead` and `std.tls` implement RFC 8439 `AEAD_CHACHA20_POLY1305` exclusively (`TLS_CHACHA20_POLY1305_SHA256`). No AES-256-GCM implementation exists in `std.*`, so no AES-GCM test vectors are included.

### Observed Results & Resolved Borrow-Checker Diagnostics
All five suites pass under `kuda test --require-tests`. Two pre-existing `KD3002` aliasing diagnostics originally observed while adding these suites were resolved in PR `#642`:
- `stdlib/ec.kd`: copied `sw` into a separate `sm` scratch buffer before calling `invert(q, sm[0..n], w[0..n])`.
- `stdlib/tls.kd`: copied the framed handshake slice into a stack `msg` buffer before calling `handle(c, was, msg[0..n])` (wiping `msg` afterward) and added `wipe(c.message[..])` in `Clear`.

`stdlib/ec_vectors_test.kd` and `stdlib/tls_vectors_test.kd` remain external test packages (`pkg ec_vectors_test` and `pkg tls_vectors_test`) importing `std.ec` and `std.tls` to exercise the public API boundaries directly.

### Release Integration
All five `stdlib/*_vectors_test.kd` suites are executed by [`scripts/test_kudac_crypto_vectors.kd`](../scripts/test_kudac_crypto_vectors.kd) (`--require-tests`), which is registered in `scripts/run_suites.kd` and `scripts/package_selfhost_native.kd` as part of the 110-suite release gate (originally added in `#648` at 103 suites).

## Official Project Wycheproof Suite

[`scripts/test_kudac_wycheproof.kd`](../scripts/test_kudac_wycheproof.kd) parses and executes every vector (`valid`, `invalid`, `acceptable`) from six unmodified JSON test files vendored from [C2SP/wycheproof](https://github.com/C2SP/wycheproof/tree/cb2308fa39a7451e03405ef4796d62dc9924d82d/testvectors_v1) (Apache-2.0, commit `cb2308fa39a7451e03405ef4796d62dc9924d82d`; full license text in [`testdata/wycheproof/LICENSE`](../testdata/wycheproof/LICENSE) and attribution in [`testdata/wycheproof/NOTICE`](../testdata/wycheproof/NOTICE)):

| Vector File | Kuda API Exercised | `valid` | `invalid` | `acceptable` | Total | Failed |
|---|---|---:|---:|---:|---:|---:|
| `chacha20_poly1305_test.json` | `std.aead.{Seal, Open}` | 256 | 69 | 0 | 325 | 0 |
| `x25519_test.json` | `std.x25519.Shared` | 264 | 0 | 254 | 518 | 0 |
| `ecdsa_secp256r1_sha256_p1363_test.json` | `std.ec.{ValidKey, Verify}` | 173 | 89 | 0 | 262 | 0 |
| `ecdh_secp256r1_test.json` | Harness SPKI DER + `std.ec.{ValidKey, PublicKey}`¹ | 330 | 52 | 230 | 612 | 0 |
| `hkdf_sha256_test.json` | `std.tls.{HkdfExtract, HkdfExpand}` | 83 | 3 | 0 | 86 | 0 |
| `hmac_sha256_test.json` | `std.crypto.HmacSha256Into` | 66 | 108 | 0 | 174 | 0 |
| **Total** | | **1,172** | **321** | **484** | **1,977** | **0** |

¹ `std.ec` does not expose an arbitrary-point ECDH shared-secret API (Kuda key agreement uses `std.x25519` and `std.pqc`). For `ecdh_secp256r1_test.json`, the harness first validates strict RFC 5480 DER SPKI encoding (uncompressed P-256 only), then passes decoded points to `std.ec.ValidKey`, and calls `std.ec.PublicKey` on normalized private scalars for the 330 `valid` vectors only. Across non-`valid` vectors, 34 `invalid` and 229 `acceptable` cases are rejected by the harness SPKI parser, while 18 `invalid` and 1 `acceptable` case are rejected by `std.ec.ValidKey`.

For `x25519_test.json`, `acceptable` vectors flagged `LowOrderPublic` or `ZeroSharedSecret` (31 vectors) must be rejected per RFC 8446 §7.4.2; the harness additionally asserts Kuda's contract that `std.x25519.Shared` leaves the output buffer all-zero on rejection (RFC 8446 §7.4.2 requires aborting on an all-zero secret, without prescribing caller buffer contents). The remaining 223 `acceptable` vectors (`Twist`, `NonCanonicalPublic`) must succeed and match the RFC 7748 shared secret byte-for-byte.

Both `scripts/test_kudac_wycheproof.kd` and `scripts/test_kudac_crypto_diff.kd` are registered in `scripts/run_suites.kd` and `scripts/package_selfhost_native.kd` as part of the 110-suite release gate (`v0.26.0`, `#727`).

```sh
kuda run scripts/test_kudac_wycheproof.kd
```

## OpenSSL Differential Oracle

[`scripts/test_kudac_crypto_diff.kd`](../scripts/test_kudac_crypto_diff.kd) differentially tests Kuda's pure-Kuda primitives against `/usr/bin/openssl` (verified on OpenSSL 3.0.13) using deterministic pseudo-random inputs and block-boundary lengths (`0, 1, 15, 16, 55, 56, 64, 119, 128, 135, 136, 200, 1024, 4096`). If `/usr/bin/openssl` is absent, the script prints `SKIP` and exits `0`; otherwise it fails closed on any mismatch.

| Primitive | OpenSSL Reference Command | Checks | Failed |
|---|---|---:|---:|
| `std.crypto.Sha256Into` | `openssl dgst -sha256 -r` | 20 | 0 |
| `std.crypto.HmacSha256Into` | `openssl mac -digest SHA256 -macopt hexkey:… HMAC` | 21 | 0 |
| `std.sha512.{Sha384Into, Sha512Into}` | `openssl dgst -{sha384,sha512} -r` | 28 | 0 |
| `std.pqc.{Sha3256Oneshot, Sha3512Oneshot, Shake128Squeeze, Shake256Squeeze}` | `openssl dgst -{sha3-256,sha3-512,shake128,shake256} -r` | 56 | 0 |
| `std.aead.{ChaCha20Block, Seal, Open}` | `openssl enc -chacha20` + `openssl mac POLY1305` (RFC 8439 §2.8.1) | 14 | 0 |
| `std.x25519.{Public, Shared}` | `openssl pkey -pubout` + `openssl pkeyutl -derive` (+ low-order reject) | 13 | 0 |
| `std.ec.{PublicKey, SignDeterministic, EncodeDerSig, ValidKey, Verify}` | Two-way `openssl ecparam`/`ec`/`pkeyutl -{sign,verify}` (+ tamper reject)² | 16 | 0 |
| **Total** | | **168** | **0** |

² `std.ec` does not expose an ECDH shared-secret API, so P-256 ECDH agreement is not differentially tested.

```sh
kuda run scripts/test_kudac_crypto_diff.kd
```

## Out of Scope for Automated KATs

The following are **not** established by automated known-answer tests:
- Independent third-party human cryptographic review or formal proof of implementation equivalence to specifications.
- Physical side-channel measurements (power analysis, electromagnetic emanation, fault injection).
- Empirical timing-variance measurements (e.g., `dudect`) on target CPUs across compiler flags and microarchitectures.
- Published NIST ACVP `sigGen`/`sigVer` file sets (this suite embeds ML-DSA-65 ACVP `keyGen` `tcId=26` only).
- P-256 ECDH shared-secret agreement (not exposed by `std.ec`) and ASN.1 DER ECDSA Wycheproof signatures (this suite uses the raw `r||s` P1363 file matching `std.ec.Verify`).
- Live WAN interoperability testing against external TLS 1.3 stacks (OpenSSL, BoringSSL, rustls, Go `crypto/tls`).
