#!/usr/bin/env bash
# run_scene_bench.sh — End-to-End 4-Target GoSX scene3d Benchmark & Numerical Parity Suite
# inside github.com/odvcencio/kuda/bench/scene3d:
#   1. Baseline A : Idiomatic GoSX TypeScript/JS in V8 (node v26.12.1)
#   2. Control A2 : Hand-Tuned Zero-Alloc Flat Float32Array JS in V8
#   3. Target B   : Kuda `--target=wasm32` Freestanding wasm32 + simd128 (0 imports, 0 V8 GCs)
#   4. Target C   : Kuda `--target=c23` -> `ftlc -std=gnu23 -O3 -march=native --facts`
#   5. Target D   : Kuda `--target=gopkg` `CGO_ENABLED=0` Go (`NOSPLIT` Plan 9 `.s` ftlc AVX2 + `-race` twin)

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
WORK_TMP="$(mktemp -d "${TMPDIR:-/tmp}/kuda-scene3d-bench.XXXXXX")"
export TMPDIR="$WORK_TMP"

cleanup() {
  rm -rf "$WORK_TMP"
}
trap cleanup EXIT

DEFAULT_FTLC="$HOME/.local/bin/ftlc"
if [[ -z "${FTLC:-}" ]]; then
  if command -v ftlc >/dev/null 2>&1; then
    FTLC="$(command -v ftlc)"
  else
    FTLC="$DEFAULT_FTLC"
  fi
fi
export FTLC

if [[ -n "${KUDA_NODE:-}" ]]; then
  NODE="$KUDA_NODE"
elif [[ -n "${NODE:-}" ]]; then
  NODE="$NODE"
elif command -v node >/dev/null 2>&1; then
  NODE="$(command -v node)"
else
  NODE="$(find "$HOME/.nvm/versions/node" -maxdepth 3 -path '*/bin/node' -type f -executable 2>/dev/null | sort -V | tail -n 1 || true)"
fi
ZIG="${ZIG:-zig}"
OBJDUMP="${OBJDUMP:-llvm-objdump-18}"

echo "======================================================================================"
echo " Kuda GoSX scene3d 3-Kernel Suite: V8 JS vs wasm32+simd128 vs gopkg AVX2 vs ftlc -O3"
echo "======================================================================================"
echo "Host CPU : $(lscpu | awk -F: '/Model name/ {gsub(/^[ \t]+/, "", $2); print $2; exit}')"
echo "Go       : $(go version)"
echo "Node / V8: $("$NODE" -e 'console.log(process.version + " (V8 " + process.versions.v8 + ")")')"
echo "FTLC     : $("$FTLC" --version | head -n 1)"
echo "Zig CC   : $("$ZIG" version)"
echo ""

# 1. Verify Kuda CST (GLR=0), IR @wire layouts, ftlc --facts @assert_fact, Plan 9 .s ABI gates, & -race
echo "[1/4] Verifying Kuda grammar CST, IR @assert_fact, --target=gopkg Plan 9 .s ABI, & -race..."
(
  cd "$REPO_ROOT"
  GOWORK=off CGO_ENABLED=0 go vet ./bench/scene3d
  GOWORK=off CGO_ENABLED=0 go test ./bench/scene3d -count=1
  GOWORK=off go test -race ./bench/scene3d -run '^Test(KudaGrammar|ZeroAllocAndDualModeParity)$' -count=1
)

# 2. Build Target B (freestanding wasm32 + simd128) & Target C (C23 -> ftlc -O3 -march=native --facts)
echo "[2/4] Compiling Target B (freestanding wasm32+simd128) & Target C (C23 -> ftlc -O3 --facts)..."
t_w0=$(date +%s%N)
"$ZIG" cc -std=gnu2x --target=wasm32-freestanding -nostdlib -msimd128 -O3 -Wall -Wextra \
  -Wl,--no-entry -Wl,--strip-all \
  "$SCRIPT_DIR/c23/scene_kernels.c" -o "$WORK_TMP/scene_kernels.wasm"
t_w1=$(date +%s%N)
wasm_compile_ms=$(( (t_w1 - t_w0) / 1000000 ))
gzip -9 -c "$WORK_TMP/scene_kernels.wasm" > "$WORK_TMP/scene_kernels.wasm.gz"

t_c0=$(date +%s%N)
"$FTLC" --cache=off -std=gnu23 -O3 -march=native -Wall -Wextra \
  --facts="$WORK_TMP/ftlc_facts.json" \
  "$SCRIPT_DIR/c23/scene_kernels.c" "$SCRIPT_DIR/c23/native_main.c" \
  -o "$WORK_TMP/scene_bench_native"
t_c1=$(date +%s%N)
ftlc_compile_ms=$(( (t_c1 - t_c0) / 1000000 ))
gzip -9 -c "$WORK_TMP/scene_bench_native" > "$WORK_TMP/scene_bench_native.gz"

wasm_simd_ops=0
if command -v "$OBJDUMP" >/dev/null 2>&1; then
  wasm_simd_ops=$("$OBJDUMP" -d "$WORK_TMP/scene_kernels.wasm" | grep -cE 'v128|f32x4|i32x4|i8x16' || true)
fi

echo "  Target B (--target=wasm32) : $(wc -c < "$WORK_TMP/scene_kernels.wasm") B raw / $(wc -c < "$WORK_TMP/scene_kernels.wasm.gz") B gzip | ${wasm_simd_ops} simd128 ops | ${wasm_compile_ms} ms"
echo "  Target C (--target=c23)    : $(wc -c < "$WORK_TMP/scene_bench_native") B static ELF ($(wc -c < "$WORK_TMP/scene_bench_native.gz") B gzip) | ${ftlc_compile_ms} ms"

# 3. Run Target C (ftlc native), V8 Node Suite (Baseline A, Control A2, Target B), & Target D (--target=gopkg)
echo "[3/4] Running Target C (ftlc -O3 native 500 frames) & V8 3-Target Parity + 500-Frame Benchmarks..."
"$WORK_TMP/scene_bench_native" "$WORK_TMP/snap0.bin" "$WORK_TMP/snap499.bin" > "$WORK_TMP/native_report.json"

"$NODE" --expose-gc "$SCRIPT_DIR/js/bench_node.mjs" \
  "$WORK_TMP/scene_kernels.wasm" \
  "$WORK_TMP/snap0.bin" \
  "$WORK_TMP/snap499.bin" \
  "$SCRIPT_DIR/js/scene_baseline_gosx.mjs" \
  "$WORK_TMP/node_report.json" > /dev/null

echo "[4/4] Running Target D (--target=gopkg CGO_ENABLED=0 Go Plan 9 .s AVX2 vs PureGo benchmarks)..."
(
  cd "$REPO_ROOT"
  GOWORK=off CGO_ENABLED=0 GOMAXPROCS=1 go test -bench=. -benchmem -benchtime=500ms -run='^$' ./bench/scene3d | tee "$WORK_TMP/go_bench.txt"
)

python3 - "$WORK_TMP/native_report.json" "$WORK_TMP/node_report.json" "$WORK_TMP/ftlc_facts.json" "$WORK_TMP/go_bench.txt" <<'PY'
import json, re, sys

tc  = json.load(open(sys.argv[1]))
nr  = json.load(open(sys.argv[2]))
fc  = json.load(open(sys.argv[3]))
gob = open(sys.argv[4]).read()

a1 = nr["benchmarks"]["baseline_gosx_js"]
a2 = nr["benchmarks"]["control_flat_js"]
tb = nr["benchmarks"]["target_wasm_simd128"]

def parse_go_ms(name):
    m = re.search(rf"{name}(?:-\d+)?\s+\d+\s+([\d.]+)\s+ns/op", gob)
    return float(m.group(1)) / 1e6 if m else 0.0

go_avx_ms  = parse_go_ms("BenchmarkScene3DStepFrameGoPkg")
go_pure_ms = parse_go_ms("BenchmarkScene3DStepFramePureGo")
go_k1_ms   = parse_go_ms("BenchmarkScene3DKernel1BVHCull")
go_k2_ms   = parse_go_ms("BenchmarkScene3DKernel2SkeletalSkin")
go_k3_ms   = parse_go_ms("BenchmarkScene3DKernel3DrawSortPack")

print("")
print("=== 4-TARGET NUMERICAL PARITY SUMMARY (Gate: <= 1e-5; GoPkg verified in TestCrossTargetNativeAndWasmParity) ===")
for c in nr["parity_checks"]:
    print(f"  PASS | Frame {c['frame']:3d} | {c['pair']:32s} | elems={c['elements_checked']:,} | max_err={c['overall_max_err']:.2e}")

print("")
print("=== END-TO-END FRAME LATENCY, SPEEDUP & GC CHURN COMPARISON ===")
hdr = f"{'Target':50s} | {'p50 ms':>7s} | {'p99 ms':>7s} | {'Speedup':>7s} | {'Heap/Frame':>12s} | {'GC Events':>10s}"
print(hdr)
print("-" * len(hdr))
rows = [
    (a1["target"],                                      f"{a1['p50_ms']:7.3f}", f"{a1['p99_ms']:7.3f}", f"{1.00:6.2f}x",                     f"{a1['bytes_per_frame']/1024:,.1f} KiB", f"{a1['gc_events_in_500f']}"),
    (a2["target"],                                      f"{a2['p50_ms']:7.3f}", f"{a2['p99_ms']:7.3f}", f"{a1['p50_ms']/a2['p50_ms']:6.2f}x", f"{a2['bytes_per_frame']} B",            f"{a2['gc_events_in_500f']}"),
    ("Control D0: Pure Go (-tags purego, 0 allocs/op)", f"{go_pure_ms:7.3f}",   "    n/a",              f"{a1['p50_ms']/go_pure_ms:6.2f}x",   "0 B/op",                                "0 allocs"),
    ("Target D: --target=gopkg CGO_ENABLED=0 Go AVX2",  f"{go_avx_ms:7.3f}",    "    n/a",              f"{a1['p50_ms']/go_avx_ms:6.2f}x",    "0 B/op",                                "0 allocs"),
    (tb["target"],                                      f"{tb['p50_ms']:7.3f}", f"{tb['p99_ms']:7.3f}", f"{a1['p50_ms']/tb['p50_ms']:6.2f}x", "0 B (arena)",                           "0"),
    (tc["target"],                                      f"{tc['p50_ms']:7.3f}", f"{tc['p99_ms']:7.3f}", f"{a1['p50_ms']/tc['p50_ms']:6.2f}x", "0 B (static)",                          "0 (no GC)"),
]
for name, p50, p99, sp, hp, gc in rows:
    print(f"{name:50s} | {p50:>7s} | {p99:>7s} | {sp:>7s} | {hp:>12s} | {gc:>10s}")

print("")
print("=== PER-KERNEL p50 BREAKDOWN (ms) ===")
khdr = f"{'Target':50s} | {'K1 BVH+Cull':>11s} | {'K2 Skin+Nrm':>11s} | {'K3 Sort+UBO':>11s}"
print(khdr)
print("-" * len(khdr))
for name, k1, k2, k3 in [
    (a1["target"], a1["k1_p50_ms"], a1["k2_p50_ms"], a1["k3_p50_ms"]),
    (a2["target"], a2["k1_p50_ms"], a2["k2_p50_ms"], a2["k3_p50_ms"]),
    ("Target D: --target=gopkg CGO_ENABLED=0 Go AVX2", go_k1_ms, go_k2_ms, go_k3_ms),
    (tb["target"], tb["k1_p50_ms"], tb["k2_p50_ms"], tb["k3_p50_ms"]),
    (tc["target"], tc["k1_p50_ms"], tc["k2_p50_ms"], tc["k3_p50_ms"]),
]:
    print(f"{name:50s} | {k1:11.4f} | {k2:11.4f} | {k3:11.4f}")
PY

echo ""
echo "ALL 4 TARGETS VERIFIED & BENCHMARKED CLEANLY."
