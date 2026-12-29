# Verification by Design in Kuda (`δ&`): The Lean 4 + TLA+ Ladder

> **Toolchain note (`v0.16.0+`):** Active verification runs in pure Kuda via `kudac/verify.kd` and `kuda verify`. References below to Go packages (`ir/`, `frontend/`, `verify/*.go`) describe the archived Stage-0 design preserved at git tag `bootstrap-go-archive` (`v0.15.1`).

> **Core Principle**: *"Formal verification should not be an afterthought bolted onto an unprovable language. In Kuda (`δ&`), everyday types, Plan 9 capability rows, and `verify` specs form one continuous ladder from millisecond static interval proofs up to TLA+ temporal liveness and Lean 4 mechanized theorems."*

---

## 1. Why Kuda (`δ&`) Is Verifiable by Construction

Retrofitting formal verification onto conventional systems languages hits immediate structural walls: C permits unrestricted pointer aliasing and ambient syscalls; Go shares mutable heap graphs across non-deterministic goroutines; Rust forces provers (`Verus`, `Creusot`, `Kani`) to encode complex borrow-checker lifetime prophecies.

Kuda removes those walls in the core language design (`ir/`, `frontend/`, `verify/`):

1. **Mathematical Purity Is Visible in the Signature (`uses` Empty == Referentially Transparent)**:
   A function with no `uses` clause (`ir.Func.IsPure() == true`) cannot touch `/fs`, `/net`, `/clock`, `/dom`, `/gpu`, or mutable globals, and returns errors as explicit unboxed values (`!T`, `may_throw: null`). Every pure function lowers 1-to-1 into a total mathematical function in **Lean 4**.
2. **Plan 9 `rfork` Turns Imperative I/O Into Closed State Machines**:
   Stateful systems code (`uses /fs/wal:rw, /clock:ro`) interacts *only* with its mounted namespace. Mounting `verify.FaultyMemFs` (which explicitly separates volatile page-cache buffers & dentries from durable `FsCtlFsyncData` & `FsCtlFsyncDir` storage) and `verify.VirtualClock` turns crash-recovery, consensus leases, and Alef `par`/`alt`/`chan` schedules into deterministic finite-state transition systems ($Init \land \Box [Next]_{vars}$) — isomorphic to **TLA+**.
3. **Strict Epistemic Honesty (`verify.VerdictKind`)**:
   Kuda never claims a randomized test "proved" a theorem. Every verification artifact carries an exact algebraic verdict:
   - `proved`: Exhaustive state graph explored (`Exhausted == true`) or static/Lean obligation discharged with `0` violations.
   - `bounded`: State exploration completed up to `MaxStates` / `MaxDepth` with `0` violations.
   - `sampled`: Randomized/differential property campaign passed $N$ trials with `0` violations.
   - `violated`: Concrete counterexample found, ShortLex-shrunk to minimal steps, sealed with an `lcv1_<base64url>` replay token and `/acid/trace` forensic dump.
   - `unknown`: Unchecked or vacuous specification (`0` accepted preconditions).

---

## 2. The Three-Tier Verification Ladder (`verify/`)

```mermaid
flowchart TD
    SRC["Kuda Module (.kd)<br/>@requires / @ensures / @decreases / @wire / verify"]
    SRC --> T1["Tier 1: Static Contract &amp; Refinement Discharger (verify/proof.go)<br/>• Interval + difference-logic (x - y <= c) over pure ir.Func<br/>• Discharges slice bounds, @wire byte sizes, Dec128 scale/overflow, termination<br/>• Milliseconds, zero external SMT binary"]
    T1 -->|"Residual / Stateful Obligations"| T2["Tier 2: Built-In TLA+ Model Checker &amp; .tla/.cfg Exporter<br/>(verify/model.go, verify/mir_runner.go, verify/tla_export.go)<br/>• Hermetic rfork(FaultyMemFs + VirtualClock) + ShortLex Tape shrinking<br/>• Exhaustive BFS + SymmetricModel quotient folding<br/>• Tarjan-SCC WF/SF Temporal Liveness (stem + cycle lasso witnesses)<br/>• kuda verify --emit-tla -> TLC / Apalache .tla + .cfg"]
    T1 -->|"Universal Pure / Algebraic Theorems"| T3["Tier 3: Lean 4 Proof-Obligation Exporter (verify/lean_export.go)<br/>• Emits pure defs + theorems (@requires/@ensures, @wire, Dec128 conservation)<br/>• Discharged via omega / decide / simp in Lean 4<br/>• In-process CST validation via gotreesitter/grammars/lean"]
    T1 --> LEDGER["Sealed VerificationLedger in .kdreceipt.json &amp; .port-receipt.json<br/>(ProvenStatic, UnprovenObligations, ModelCheckedStates, LassoViolations)"]
    T2 --> LEDGER
    T3 --> LEDGER
```

---

## 3. Tier 1 — Compile-Time Static Contract & Refinement Discharger (`verify/proof.go`)

During compilation and `kuda verify`, `verify/proof.go` runs a zero-dependency **interval + difference-bound (`x - y <= c`) abstract interpreter** over pure `ir.Func` bodies (`uses == empty`):

- **Preconditions, Postconditions & Termination**:
  - `@requires(n > 0, n <= 16384)` (and inline `requires(...)` / `ensures(...)` assertions) establishes entry lattice bounds on parameters.
  - `@ensures(result <= n)` asserts return-value refinements across every `Return` path.
  - `@decreases(remaining)` proves loop and recursion termination by verifying the measure is strictly decreasing and bounded below by `0`.
- **Automatic Structural Obligations**:
  1. **Slice Bounds Safety**: Proves `0 <= idx < len(slice)` on `IndexGet`/`IndexSet`/`SliceSub`, feeding bounds-check elimination so `ftlc -O3` vectorizes single-block loops (`"how": "float lanes"`).
  2. **`@wire(size=N, align=A)` Layout Exactness**: Proves field offsets partition `[0, N)` without overlap, uninitialized padding, or endian width mismatch.
  3. **`std.decimal` `Dec128` Arithmetic Safety**: Tracks fixed-point precision/scale envelopes across `Add`/`Sub`/`Mul`/`Rescale` to prove absence of silent `PIC S9(n)V99` truncation or enforce explicit `ON SIZE ERROR` handling.

Every obligation is recorded in `verify.VerificationLedger`:
- **`ProvenStatic`**: Discharged statically at compile time.
- **`UnprovenObligations`**: Any contract that outgrows interval/difference logic is **explicitly listed** (never silently dropped) and routed to Tier 2 (`kuda verify` state exploration) or Tier 3 (`--emit-lean`).

```kuda
pkg ledger::conservation;

@wire(size=24, align=8)
@derive(Eq, Wire)
struct TransferWire {
    seq:        u64le,
    amount_cts: u64le,
    fee_cts:    u64le,
}

@requires(balance >= total_debit)
@requires(amount <= 1_000_000_000u64, fee <= 10_000_000u64)
@ensures(result <= balance)
@assert_fact(allocates == none)
fn settle_transfer(balance: u64, amount: u64, fee: u64, total_debit: u64) -> u64 {
    requires(total_debit == amount + fee);
    if @sizeof(TransferWire) != 24 {
        return balance;
    }
    let remaining: u64 = balance - total_debit;
    ensures(remaining + amount + fee == balance);
    return remaining;
}
```

---

## 4. Tier 2 — Built-In TLA+ Model Checking & `.tla` / `.cfg` Export (`verify/model.go`, `verify/tla_export.go`)

Pure proofs verify functional math; **TLA+-style state-space exploration** catches concurrency races, torn crash-recovery windows, lost directory `fsync`s, and liveness starvation.

### 4.1 Built-In State Explorer & Tarjan-SCC Temporal Liveness
`verify/` embeds a full zero-GC-overhead model checker directly inside `kuda verify`:
- **Guaranteed Shortest Safety Counterexamples (`ExploreModel[S, A]`)**: Breadth-first exploration over canonicalized `Model.Key(s)` states checks `Model.Check(s)` and deadlock freedom at every reachable state, reconstructing the exact minimal-depth violation path via `StateSpace.Trace`.
- **Symmetry Quotient Folding (`SymmetricModel[S, A]`)**: Models with interchangeable worker, replica, or `Fid` IDs implement `Canonical(s) S` (`FoldSymmetry: true`), collapsing $N!$ symmetric permutations into a single quotient representative (`FoldSaves` tracked in `ProofReport`).
- **Temporal Liveness Under Weak & Strong Fairness (`CheckLiveness`)**: Decomposes the reachable state graph into Strongly Connected Components via **iterative Tarjan SCC** and decides TLA+ temporal properties:
  - `Eventually` ($\Diamond P$)
  - `AlwaysEventually` ($\Box\Diamond P$)
  - `EventuallyAlways` ($\Diamond\Box P$)
  - `LeadsTo` ($P \leadsto Q$, e.g. *"every queued cell spawn eventually exits or times out"*)
  filtering unfair stuttering cycles under **`FairnessWeak` ($\mathrm{WF}_{vars}(A)$)** or **`FairnessStrong` ($\mathrm{SF}_{vars}(A)$)** and returning an exact **`stem + cycle` lasso witness** when violated!
- **Hermetic Plan 9 Crash Forensics (`FaultyMemFs` + `VirtualClock`)**: `kuda verify` executes `verify "..."` blocks over Typed MIR with `Tape`-driven ShortLex shrinking, minting deterministic `lcv1_<base64url>` replay tokens and `/acid/trace` orphaned-inode snapshots in milliseconds.

### 4.2 Exporting TLC-Ready TLA+ Specifications (`kuda verify --emit-tla <dir>`)
For multi-node consensus, distributed `arbiter` bundle rollouts, or external audit by formal-methods teams, `kuda verify --emit-tla ./specs` (`verify/tla_export.go`) exports Kuda state models and temporal specs directly to standard **TLA+ (`.tla`)** and **TLC configuration (`.cfg`)** files:

```tla
---- MODULE WalCrashRecovery ----
EXTENDS Integers, Sequences, FiniteSets

VARIABLES
  volatileLog,   \* OS page-cache WAL records
  durableLog,    \* NVMe records committed via FsCtlFsyncData
  dirSynced,     \* Directory dentry barrier committed via FsCtlFsyncDir
  activeName,    \* Current visible filename ("active.log" or "none")
  nextSeq

vars == <<volatileLog, durableLog, dirSynced, activeName, nextSeq>>

Init ==
  /\ volatileLog = <<>>
  /\ durableLog  = <<>>
  /\ dirSynced   = TRUE
  /\ activeName  = "active.log"
  /\ nextSeq     = 1

AppendFsync(val) ==
  /\ nextSeq <= 4
  /\ volatileLog' = Append(volatileLog, [seq |-> nextSeq, val |-> val])
  /\ durableLog'  = volatileLog'
  /\ UNCHANGED <<dirSynced, activeName>>
  /\ nextSeq' = nextSeq + 1

CompactRename ==
  /\ Len(durableLog) > 0
  /\ volatileLog' = durableLog
  /\ dirSynced'   = FALSE
  /\ activeName'  = "active.log"
  /\ UNCHANGED <<durableLog, nextSeq>>

FsyncDir ==
  /\ dirSynced = FALSE
  /\ dirSynced' = TRUE
  /\ UNCHANGED <<volatileLog, durableLog, activeName, nextSeq>>

PowerCutCrash ==
  /\ volatileLog' = IF dirSynced THEN durableLog ELSE <<>>
  /\ activeName'  = IF dirSynced THEN activeName ELSE "none"
  /\ dirSynced'   = TRUE
  /\ UNCHANGED <<durableLog, nextSeq>>

Next ==
  \/ \E v \in {10, 20} : AppendFsync(v)
  \/ CompactRename
  \/ FsyncDir
  \/ PowerCutCrash

SafetyDurableCommitted ==
  dirSynced => (volatileLog = durableLog)

LivenessDirEventuallySynced ==
  [](~dirSynced => <>dirSynced)

Spec ==
  Init /\ [][Next]_vars /\ WF_vars(FsyncDir)
====
```

Paired automatically with `WalCrashRecovery.cfg`:
```text
SPECIFICATION Spec
INVARIANT SafetyDurableCommitted
PROPERTY LivenessDirEventuallySynced
```

---

## 5. Tier 3 — Lean 4 Theorem Export (`kuda verify --emit-lean <dir>`, `verify/lean_export.go`)

When bounded model checking (`MaxStates`) is not enough — such as proving universal conservation of `Dec128` currency splits across all $2^{128}$ inputs, or proving `@wire` header non-overflow for all 64-bit offsets — `kuda verify --emit-lean ./proofs` (`verify/lean_export.go`) emits standalone **Lean 4 (`.lean`)** definitions and proof obligations.

Every emitted `.lean` module is **mechanically parse-validated in-process** using `gotreesitter`'s standalone `github.com/odvcencio/gotreesitter/grammars/lean` parser (`0` CST syntax errors guaranteed on emission):

```lean
namespace Kuda.Generated.Ledger

/-- Wire layout size theorem synthesized from `@wire(size=24, align=8) struct TransferWire`. -/
def transferWireFieldSum : Nat := 8 + 8 + 8

theorem transferWire_size_exact : transferWireFieldSum = 24 := by
  decide

/-- Pure functional lowering of `ledger::conservation::settle_transfer` (`uses == empty`). -/
def settleTransfer (balance amount fee : Nat) : Nat :=
  balance - (amount + fee)

/-- Conservation postcondition synthesized from `@requires(balance >= amount + fee)`. -/
theorem settleTransfer_conserves_funds (balance amount fee : Nat)
    (h_solvency : balance >= amount + fee) :
    settleTransfer balance amount fee + amount + fee = balance := by
  unfold settleTransfer
  omega

/-- Slice index refinement obligation discharged across `0 .. n` loop bounds. -/
theorem loop_index_in_bounds (i n : Nat) (h_lt : i < n) : i < n ∧ 0 <= i := by
  omega

end Kuda.Generated.Ledger
```

---

## 6. Sealed Proof Receipts & CI Governance

All three tiers converge into the module's `.kdreceipt.json` under `"verification"`:

```json
{
  "verification": {
    "proven_static": 14,
    "unproven_obligations": 0,
    "model_checked_states": 4096,
    "lasso_violations": 0,
    "emitted_tla": ["specs/WalCrashRecovery.tla", "specs/WalCrashRecovery.cfg"],
    "emitted_lean": ["proofs/Ledger.lean"],
    "lean_cst_valid": true
  }
}
```

### CLI Workflow (`cmd/kuda`)

```sh
# Run Tier 1 static contract discharger + Tier 2 hermetic PBT & BFS/Tarjan-SCC model checker:
kuda verify examples/verify_wal.kd

# Replay a specific shrunk failure witness deterministically:
kuda verify examples/verify_wal.kd --replay=lcv1_...

# Export TLC-ready TLA+ (.tla + .cfg) and grammar-validated Lean 4 (.lean) proof obligations:
kuda verify --emit-tla ./specs --emit-lean ./proofs examples/verify_wal.kd
```

## 7. Check one program across implementations

Run the incremental checker and strict MIR interpreter on the same programs
that drive the backend tests. Each program supplies an independent expected
result for `Probe(3)`. The tests compare floating-point results by their bits,
including the sign of zero.

```sh
GOWORK=off go test -count=1 -run '^TestSharedSemantics$' ./parity
```

Each run checks the source in a fresh workspace and interprets three fresh
modules. The first has no optimizer passes, the second uses the ordinary
optimizer, and the third uses contract proofs before optimization. A diagnostic,
an unsupported operation or a different result fails the test.

`verify.EvalMIRI` starts each evaluation with fresh globals. Calls in one
evaluation share the same globals. Assigning a record or fixed array copies
its contents. A slice retains its reference to the original storage.
The interpreter checks a concrete execution. It cannot prove correctness for
other inputs or explore all possible schedules.

To inspect a returned record, enum, optional, result, array or slice,
pass `verify.MiriConfig{CopyResult: true}` and check `res.OK` and
`res.Snapshot != nil`. Read scalar values from `Value`, active payloads
from `Fields` and the visible elements of an array or slice from `Items`.
The snapshot owns the copied data. It contains no interpreter addresses
or borrow tags. Copying consumes one step per value from the same
`MaxSteps` budget as execution. A raw pointer, reference, invalid borrow
or value nested more than 128 levels deep fails the copy. A failed copy
leaves no partial snapshot. The default evaluation skips this work.

For a new regression, add a case to `parity/corpus_test.go`. If both compilers
accept the program, use `parity/kudac_test.go` instead. The latter cases also
run through the Kuda-written compiler's native, WebAssembly, Go and C23
outputs. Run `GOWORK=off go test -count=1 ./parity` on Linux with the target
runners installed to exercise the complete suite.
