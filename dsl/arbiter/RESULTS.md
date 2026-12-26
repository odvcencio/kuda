# Arbiter-over-Kuda (`dsl/arbiter`) — Verified Results

Compiled from a single `.arb` policy source -> **ONE pure, zero-alloc Kuda `ir.Module`** -> all 3 Kuda backends (`emit/c23 -> ftlc -O3`, `emit/gopkg` Plan 9 `.s` + pure-Go twin, freestanding `emit/wasm32`) + formal TLA+ quiescence & Lean 4 contradiction-freedom proofs via `verify/`. **Zero bespoke bytecode VM.**

Host: `Intel(R) Core(TM) Ultra 9 285` (`linux/amd64`), `GOMAXPROCS=1`, `ftlc` `-std=gnu23 -O3`, Node `v26.12.1`.

## Footprint & Latency (`payments_guard.arb`: rules + segments + rollout + strategy + flag + expert chain)

| Backend | Artifact Size | Latency | Allocs / Heap |
| --- | --- | --- | --- |
| **Native C23 (`ftlc -std=gnu23 -O3 --facts`)** | **`2,688 B` static ELF** | **`7.68 ns/eval`** (`eval + hash + expert` combined, `640,000` evals) | `0` (`allocates: null` across all 5 functions) |
| **`CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2)** | `5/5` kernels, `1,830 B` `.text` | **`3.368 ns/op`** (`95,946,699` iters, `arb_eval_policy`) | `0 B/op`, `0 allocs/op` |
| **`CGO_ENABLED=0` GoPkg (Pure-Go `-race` twin)** | pure Go | **`3.445 ns/op`** (`89,319,793` iters, `arb_eval_policy`) | `0 B/op`, `0 allocs/op` |
| **Freestanding WASM32 (`emit/wasm32`)** | **`2,261 B` raw / `838 B` gz** (`fraud.arb`: `1,212 B` / `487 B` gz) | `0.27 ms` / 256-vec Node batch (`~1.05 µs/vec` incl. 3x JS↔WASM calls) | `0` imports, `0` WASI/libc |

## Correctness & Differential Parity

- **7/7 real `odvcencio/arbiter` (`../arbiter`) `.arb` files** parsed & lowered read-only (`testdata/{fraud,pricing,moderation}.arb`, `examples/battletest/{flags,rollout,tax}.arb`, `examples/continuous/chained.arb`).
- **256/256 vectors BIT-IDENTICAL** (64-bit packed Decision Word + 64-bit `ArbitraceHash` + 64-bit `arb_eval_expert` result) across:
  1. `EvalReference`
  2. Native C23 (`ftlc -std=gnu23 -O3 --facts`, `C23ZeroAlloc == true`)
  3. Generated `CGO_ENABLED=0` `gopkg` (`Plan 9 .s` + `-race` pure-Go twin)
  4. Freestanding `wasm32` executed live in Node `v26.12.1`

## Formal Governance Proofs (`verify/`)

- **`clean_credit.arb`**: Lean 4 contradiction-free + exhaustive + `Dec128` conservation (`4` theorems, CST-validated `0` syntax errors via standalone `gotreesitter/grammars/lean`).
- **`broken_credit.arb`**: catches overlapping `AllowMid` (`$500..$2000`) vs `DenyHigh` (`>=$1000`) contradiction (`1` contradiction flagged).
- **`payments_guard.arb`**: TLA+ BFS + Tarjan-SCC `FairnessWeak` quiescence proved (`5` states, `4` edges, `.tla` + `.cfg` emitted) + Lean 4 CST valid.
- **`cyclic_rules.arb`**: catches non-terminating `Ping`/`Pong` (`FactA <-> FactB`) retract/assert cycle without `no_loop`.

## Exported API (for `cmd/kuda` `kuda arb`)

- `Parse(filename string, src []byte) (*Policy, []Diagnostic, error)` / `ParseString(name, src string)`
- `Lower(p *Policy) (*ir.Module, *LoweredSpec, error)` / `LowerPolicy(p *Policy)`
- `CompileAll(ctx context.Context, p *Policy, opts ...CompileOptions) (*CompiledBundle, error)`
- `VerifyPolicy(p *Policy, opts ...VerifyOptions) (*GovernanceProof, error)`
- `EvalReference(p *Policy, spec *LoweredSpec, input map[string]any) EvalReport`
- `RunNativeBatch(...)`, `RunWasmBatch(...)`, `DecodeDecision(uint64)`, `DecodeExpert(uint64)`, `HashString(string)`
