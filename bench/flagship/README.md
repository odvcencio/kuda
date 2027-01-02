# Flagship Benchmark & Proof Showcase

Run six live workloads from a checkout of this repository with one pure-Kuda command:

```sh
kuda run bench/flagship -- /abs/path/to/kuda
```

For machine-readable JSON output (validated via `std.json.JsonBuf` and written with checked `fs.write_fd`):

```sh
kuda run bench/flagship -- /abs/path/to/kuda --json
```

Pass the same compiler binary to both `kuda run` and `-- /abs/path/to/kuda` so the in-process crypto microbenchmarks (workload 5) match the reported compiler version and SHA-256. Relative compiler paths are rejected with exit status `2`.

## What it measures and checks

| # | Workload | What runs | Pass criteria |
| --- | --- | --- | --- |
| 1 | Tiny static exe & warm-cache launch | Compiles a minimal `println("hello")` program 3× with `--no-cache`; runs 3 warmups and 25 timed launches via `proc.run` | Exit `0`, stdout `"hello\n"` on every run, non-zero checksum |
| 2 | Self-hosted compiler | Compiles `kudac/standalone` with `--no-cache --bundle kudac/standalone/native.libs` (1 run) and runs `version` on the output | Exit `0`, version output contains `"kuda "` |
| 3 | Sealed streaming LRAT | Compiles `examples/lrat` 3× with `--no-cache --seal=strict --facts`; verifies receipt with `--require-facts --require-rt`; runs valid and missing-hint proofs; streams a deterministic 4.57 MB binary LRAT proof (65,536 live-clause wave + delete + 262,144 recycle pairs) with `--stats --binary` | Binary `< 200 KiB` (204,800 B), receipt verified, valid exit `0` (`VERIFIED UNSAT`), invalid exit `1`, exact `proof_bytes`, `peak_live_clauses >= 65540` within `max_clauses` (`262144`), and `peak_rss_kib > 0` |
| 4 | Verified bounds & native/WASM32 builds | Runs `kuda verify --json` on `examples/sci_interval_ad` and `examples/verified_simd`; builds native `--simd=auto` and `--simd=scalar`, plus freestanding `--target=wasm32` (`examples/sci_interval_ad/kernel.kd` and `examples/verified_simd`) | Both `verify` JSON reports `PROVED` (`>= 1` invariant), `sci_interval_ad` auto==scalar stdout parity, both WASM modules have valid magic/Type/Func/Export/Code sections and `0` imports |
| 5 | Zero-dep crypto throughput | In-process microbenchmarks for `std.aead` (16 KiB ChaCha20-Poly1305 Seal & reverse-order Open), `std.x25519` (128 distinct clamped scalars), and `std.mldsa` (ML-DSA-65 deterministic Sign and Verify) with warmups and anti-DCE checksums | Final AEAD plaintext matches original byte-for-byte, Alice/Bob X25519 shared secrets match, every ML-DSA-65 signature verifies |
| 6 | Selena shader compile | Compiles `examples/selena/transport/path.sel` 3× to a fresh temp directory | Non-empty `compute.wgsl` (`@compute`), `compute.metal` (`kernel `), and `plan.json` (`schema == "selena.kuda.v1"`, `compute`, `layout`) |

## Measured run

Measured on commit `5b18755c` (`v0.26.0`) with `kuda 0.26.0 (pure-Kuda native compiler, linux/amd64)` (`sha256:e6e659410e69881509539d5a0a531f4655f562b4161e27ef7414bc1fc0336448`, `18,020,850` bytes) on `Linux 6.18.58.1-microsoft-standard-WSL2 x86_64`, `Intel(R) Core(TM) Ultra 9 285` (concurrent background load present):

```text
# Kuda Flagship Showcase Results

- Compiler: `kuda 0.26.0 (pure-Kuda native compiler, linux/amd64)` (`sha256:e6e659410e69...`, 18020850 bytes)
- Host: `Linux 6.18.58.1-microsoft-standard-WSL2 x86_64` | CPU: `Intel(R) Core(TM) Ultra 9 285`
- Overall: `PASS`

| # | Workload | Measurement | Artifact / Verification | Status |
| --- | --- | --- | --- | --- |
| 1 | Tiny static exe & warm-cache launch | 159.86 us median (143.72–333.34 us, w=3, n=25) | 730 B ELF, 8.81 ms build median (n=3), checksum `0x79645822833efea0` | PASS |
| 2 | Self-hosted compiler (`kudac/standalone`) | 2250.6 ms compile (single run) | 18020850 B binary (startup `version` OK=true) | PASS |
| 3 | Sealed streaming LRAT (`examples/lrat`) | 17104 B ELF (< 200 KiB: true), 218.65 MB/s (4571048 B in 20.9 ms), peak RSS 4728 KiB, live 65540/262144 clauses | 24.6 ms build median (n=3), facts 28109 B, seal 1789 B, receipt OK=true, valid exit 0, invalid exit 1 | PASS |
| 4a | Verified bounds (`examples/sci_interval_ad`) | verify PROVED: true (1 inv) | auto 13972 B / scalar 13908 B (parity=true), `kernel.wasm` 12393 B (sections=true, imports=0, exports=4) | PASS |
| 4b | Verified bounds & builds (`examples/verified_simd`) | verify PROVED: true (2 inv) | auto 2862 B / scalar 2929 B, `simd.wasm` 2824 B (sections=true, imports=0, exports=7) | PASS |
| 5a | `std.aead` ChaCha20-Poly1305 (16 KiB, n=512) | Seal 274.48 MB/s / Open 282.93 MB/s | round-trip OK=true, checksum `0xcc44a955258a1412` | PASS |
| 5b | `std.x25519` key exchange (n=128, distinct=128) | 1677.0 ops/s (76.33 ms total) | agreement verified, checksum `0xc6c93de449600d72` | PASS |
| 5c | `std.mldsa` ML-DSA-65 (n=16) | Sign 779.00 ops/s / Verify 4970.21 ops/s / derived Sign+Verify 673.45 ops/s | checksum `0x8e00c42a1ffbbcbc` | PASS |
| 6 | Selena shader (`examples/selena/transport/path.sel`) | 5.9 ms compile median (n=3) | 100209 B total (WGSL 32095 B, Metal 34497 B, plan 33617 B, valid=true) | PASS |
```

## Notes and limits

- **Platform requirements:** Host detection reads `/proc/cpuinfo` and invokes `/usr/bin/env uname -srm`. Temporary files are created via `std.fs.TempDir` under `/tmp/` (it ignores `TMPDIR`), cleaned up on every ordinary return path, and cleanup failures fail the run.
- **Launch latency:** Workload 1 measures warm-cache subprocess launch latency across `proc.run`, which includes parent fork, `execve`, pipe capture, and the Linux runtime's wait polling.
- **LRAT streaming metrics:** Workload 3 enables `--stats` (printing `peak_rss_kib`, `peak_live_clauses`, `max_clauses`, and consumed `proof_bytes` to stderr) on the deterministic 4,571,048 B binary proof. `peak_rss_kib` reads Linux `VmHWM` from `/proc/self/status` (falling back to `0` when unavailable). Throughput uses decimal MB/s (`10^6` B/s) over wall time including `proc.run` fork/exec/stdin setup/wait.
- **Verified bounds & WASM32:** Workload 4 proves transpose-index bounds (`sci_interval_ad`) and SIMD batch-window bounds (`verified_simd`), not numerical correctness. WASM32 outputs are structurally inspected and are not executed in a WebAssembly runtime.
- **Crypto timing:** Workload 5 runs in-process (compiled by the outer `kuda run` compiler). `std.aead` uses decimal MB/s (`10^6` B/s) and saves each 16 B tag into a side array so `Open` verifies every tag in reverse order. `std.x25519` varies unclamped byte `1` (and `2`) so all 128 timed scalars are distinct. `std.mldsa` Sign+Verify is derived from separate Sign and Verify batches (`n / (sign_s + verify_s)`).
- **Failure reporting:** If a workload fails, the runner records the failure, still emits the full Markdown or JSON report (`all_passed: false` / `FAIL`), cleans up the temporary directory, and exits with status `1`.
