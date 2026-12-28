# Arbiter (`.arb`) as a DSL Over Kuda (Historical Design — Retired in `v0.12.0`)

> **Status (`v0.12.0`)**: The Go `dsl/arbiter/` package and the `kuda arb` CLI subcommand were retired in the `v0.12.0` Spartan Go cut (`#140`). This document is kept as a historical architecture and benchmark note; `dsl/arbiter/`, `kuda arb`, and the `kuda_arb_*` MCP tools are no longer part of this repository.

Instead of maintaining a separate Go stack-bytecode VM (`ARB1` / `.arbb`, `117,966` Go LOC, `61.48 MiB` runtime, `~218–465 ns/op`) plus parallel JS and Python VM runtimes, the retired **Arbiter** bridge lowered `.arb` policy syntax directly into a single pure, zero-allocation **Kuda `ir.Module`**.

---

## 1. Historical Pipeline: One `.arb` Source -> Native, `CGO_ENABLED=0` Go, Freestanding WASM32 & Formal Proofs

```text
policy.arb (rule / strategy / flag / expert / arbiter / Dec128 / Duration)
   │
   ▼  recursive-descent parser (retired Go package)
AST
   │
   ▼  lowerer (ZERO bespoke bytecode VM)
Kuda ir.Module (ArbContext @wire i64 struct + FNV-1a hashed strings + ArbitraceHash)
   ├──► emit/c23 -> ftlc -O3 --facts     ──► 2,688 B static ELF, 7.68 ns/eval, allocates: null
   ├──► emit/gopkg (CGO_ENABLED=0)       ──► Plan 9 .s AVX2 (3.368 ns/op, 0 allocs) + -race purego twin (3.445 ns/op)
   ├──► emit/wasm32 (freestanding)       ──► 1,212–2,261 B raw (487–838 B gz) edge/browser bundle
   └──► verify/ (TLA+ & Lean 4)          ──► Quiescence BFS/WF_vars (.tla/.cfg) + contradiction-freedom (.lean)
```

---

## 2. Supported `.arb` Surface & Real-Corpus Compatibility

The retired bridge parsed and lowered real `odvcencio/arbiter` samples (`7 / 7` read-only corpus compatibility: `fraud.arb`, `pricing.arb`, `moderation.arb`, `flags.arb`, `rollout.arb`, `tax.arb`, `chained.arb`):

- **Declarations**: `policy`, `feature`, `input`, `fact`, `outcome`, `const`, `segment`, `arbiter`.
- **Stateless Governance**: `rule` (`priority`, `kill_switch`, `requires`, `excludes`, `rollout`, `then allow|deny|flag|route|set`, `otherwise`), `strategy` (ordered/weighted routing), `flag` (`variant`, `defaults`, `split`).
- **Forward-Chaining Sessions**: `expert rule` (`no_loop`, `stable`, `per_fact`, `activation_group`, `cooldown`, `debounce`, `for`/`within`/`stable_for`, `any x in facts.F`).
- **Exact Value Types**: `Dec128` fixed-point currency (`$100.50`, `1000 USD`, `250 bps`), durations (`500ms`, `30s`, `5m`, `1h`, `1hr`, `7d`), and deterministic FNV-1a 32-bit string hashes.
- **Deterministic Explainability**: Lowered `arb_eval_policy`, `arb_trace_hash`, `arb_eval_strategy`, `arb_eval_flag`, and `arb_eval_expert` accumulate every fired rule ID and action into a 64-bit `ArbitraceHash` in exact priority order.

---

## 3. Verified Performance & Bit-Identical Cross-Target Parity

Measured on `Intel Core Ultra 9 285` (`GOMAXPROCS=1`) across `256 / 256` test vectors on `payments_guard.arb` (64-bit Decision Word + 64-bit `ArbitraceHash` + 64-bit `arb_eval_expert` **bit-identical** across all 4 engines):

| Engine | Artifact Size | Latency | Allocations |
|---|---:|---:|---|
| Reference Evaluator (`EvalReference`) | Go AST interpreter | `654.5 ns/op` | `176 B/op`, `4 allocs/op` |
| **Native C23 (`ftlc -std=gnu23 -O3 --facts`)** | **`2,688 B` static ELF** | **`7.68 ns/eval`** (`eval+hash+expert`, `640k` evals) | **`0` (`allocates: null`, 5/5 fns)** |
| **`CGO_ENABLED=0` GoPkg (`Plan 9 .s` AVX2)** | `1,830 B` `.text` (`5/5` kernels) | **`3.368 ns/op`** | **`0 B/op`, `0 allocs/op`** |
| **`CGO_ENABLED=0` GoPkg (`purego` / `-race`)** | Pure Go MIR twin | **`3.445 ns/op`** | **`0 B/op`, `0 allocs/op`** |
| **Freestanding `wasm32` (`payments_guard.arb`)** | **`2,261 B` raw / `838 B` gz** | `0.27 ms` / 256-vec batch (Node v26.12.1) | `0` imports, `0` GC |
| **Freestanding `wasm32` (`fraud.arb`)** | **`1,212 B` raw / `487 B` gz** | Edge/browser zero-runtime bundle | `0` imports, `0` GC |

---

## 4. Formal Governance Proofs (`verify/`)

`VerifyPolicy` (in the retired package) reused Kuda's own [`verify/`](VERIFICATION.md) engine:

- **TLA+ Quiescence & Termination (`ExploreModel` + `CheckLiveness` `FairnessWeak` + `EmitModelTLA`)**:
  - `payments_guard.arb`: quiescence proved (`5` states, `4` edges, `WF_vars` + TLC `.tla`/`.cfg`).
  - `cyclic_rules.arb`: catches non-terminating `Ping`/`Pong` (`FactA <-> FactB`) cycle when `no_loop` is omitted.
- **Lean 4 Contradiction-Freedom, Exhaustiveness & `Dec128` Conservation** (CST-validated with `0` errors via standalone `gotreesitter/grammars/lean`):
  - `clean_credit.arb`: proves contradiction-free, exhaustive, and `Dec128`-conserving (`4` theorems, `0` CST errors).
  - `broken_credit.arb`: catches overlapping `AllowMid` vs `DenyHigh` contradiction (`1` flagged).

---

## 5. Current Status

Both the `kuda arb` subcommand and its Go package were removed in `v0.12.0`. Express policy logic directly as pure `.kd` modules using `stdlib/decimal.kd` and verify them with `kuda verify`.
