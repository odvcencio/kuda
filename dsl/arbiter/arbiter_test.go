package arbiter_test

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/odvcencio/gotreesitter"
	lean "github.com/odvcencio/gotreesitter/grammars/lean"
	"github.com/odvcencio/kuda/dsl/arbiter"
)

const flagshipFraudArb = `
policy payments_guard {
    feature tx from "payments-svc" {
        amount: decimal<currency>
        fee_bps: number
        merchant_category: string
        country: string
        latency: duration
    }
    feature account from "account-svc" {
        age_days: number
        has_2fa: bool
        flagged: bool
        tx_count_1h: number
    }

    const HIGH_RISK = ["gambling", "crypto", "wire_transfer"]
    const MAX_LATENCY = 30s
    const VELOCITY_CAP = 5

    segment low_trust {
        account.age_days < 30 and account.has_2fa == false
    }

    rule KillSwitchedRule priority 0 {
        kill_switch on
        when { true }
        then deny { reason: "disabled" }
    }

    rule InstantDenyFlagged priority 1 {
        when {
            account.flagged == true
            or (tx.amount > 10000 USD and tx.merchant_category in HIGH_RISK)
        }
        then deny { reason: "flagged_or_extreme" }
    }

    rule VelocityDeny priority 2 {
        when {
            account.tx_count_1h >= VELOCITY_CAP
            and tx.amount > $100.50
        }
        then deny { reason: "velocity_limit" }
    }

    rule HighFeeFlag priority 3 {
        excludes InstantDenyFlagged
        when segment low_trust {
            tx.fee_bps > 250 bps or tx.latency > MAX_LATENCY
        }
        then flag { queue: "risk" }
    }

    rule CleanAllow priority 10 {
        excludes InstantDenyFlagged
        when {
            account.flagged == false
            and account.has_2fa == true
            and tx.amount <= $5000.00
        }
        then allow { fast_track: true }
        otherwise review { queue: "manual" }
    }

    rule RolloutMonitor priority 20 {
        rollout 50 by subject.id
        when { tx.country != "XX" }
        then route { dest: "shadow" }
    }

    strategy payout_route returns RouteDecision {
        when { tx.amount > 5000 USD } then deny { route: "manual_treasury" }
        when { tx.amount <= $500.00 } then allow { route: "instant_ach" }
        else review { route: "standard_batch" }
    }

    flag instant_settlement type boolean default "false" {
        owner: "payments"
        when low_trust then "false"
        rollout 50 when { account.has_2fa == true } then "true"
        else when { true } then "false"
    }

    expert rule SeedTxn priority 1 {
        when { tx.amount > 1000 USD }
        then assert HighValueTx { tier: "vip" }
    }

    expert rule ScoreRisk priority 2 {
        requires SeedTxn
        activation_group RiskTier
        when { any hv in facts.HighValueTx { hv.tier == "vip" } }
        then assert RiskAlert { level: "elevated" }
    }

    expert rule EmitDecision priority 3 {
        requires ScoreRisk
        when { any ra in facts.RiskAlert { ra.level == "elevated" } }
        then emit AuditDecision { status: "reviewed" }
    }
}
`

const cleanDisjointArb = `
policy clean_credit {
    feature tx from "ledger" {
        amount: decimal<currency>
    }

    rule BigAmountDeny priority 1 {
        when { tx.amount > $1000.00 }
        then deny { reason: "over_limit" }
    }

    rule SmallAmountAllow priority 2 {
        when { tx.amount <= $1000.00 }
        then allow { reason: "within_limit" }
    }
}
`

const contradictoryArb = `
policy broken_credit {
    feature tx from "ledger" {
        amount: decimal<currency>
    }

    rule AllowMid priority 1 {
        when { tx.amount >= $500.00 and tx.amount <= $2000.00 }
        then allow { reason: "mid_ok" }
    }

    rule DenyHigh priority 2 {
        when { tx.amount >= $1000.00 }
        then deny { reason: "too_high" }
    }
}
`

const cyclicExpertArb = `
policy cyclic_rules {
    expert rule Ping priority 1 {
        when { any a in facts.FactA { true } }
        then assert FactB { key: "x" }
    }
    expert rule Pong priority 2 {
        when { any b in facts.FactB { true } }
        then retract FactA { key: "x" }
    }
}
`

func TestParseRealArbiterRepoSamplesReadOnly(t *testing.T) {
	arbiterDir := strings.TrimSpace(os.Getenv("ARBITER_DIR"))
	if arbiterDir == "" {
		arbiterDir = filepath.Join("..", "..", "..", "arbiter")
	}
	samples := []string{
		filepath.Join(arbiterDir, "testdata", "fraud.arb"),
		filepath.Join(arbiterDir, "testdata", "pricing.arb"),
		filepath.Join(arbiterDir, "testdata", "moderation.arb"),
		filepath.Join(arbiterDir, "examples", "battletest", "flags.arb"),
		filepath.Join(arbiterDir, "examples", "battletest", "rollout.arb"),
		filepath.Join(arbiterDir, "examples", "battletest", "tax.arb"),
		filepath.Join(arbiterDir, "examples", "continuous", "chained.arb"),
	}
	for _, path := range samples {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Skipf("sample %s unavailable: %v", path, err)
			continue
		}
		pol, diags, perr := arbiter.Parse(path, raw)
		if perr != nil || len(diags) > 0 {
			t.Fatalf("Parse(%s) failed: err=%v diags=%+v", path, perr, diags)
		}
		mod, spec, lerr := arbiter.Lower(pol)
		if lerr != nil {
			t.Fatalf("Lower(%s) failed: %v", path, lerr)
		}
		if len(mod.Funcs) < 2 || spec.ContextSize == 0 {
			t.Fatalf("unexpected lowered module for %s: funcs=%d ctxSize=%d", path, len(mod.Funcs), spec.ContextSize)
		}
		t.Logf("Parsed & lowered %s: rules=%d strategies=%d flags=%d experts=%d ctx=%dB",
			filepath.Base(path), len(pol.Rules), len(pol.Strategies), len(pol.Flags), len(pol.Experts), spec.ContextSize)
	}
}

func TestNoAggregateGrammarsCatalogDependency(t *testing.T) {
	outDeps, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(outDeps)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" ||
			strings.Contains(dep, "grammar_blobs") ||
			strings.HasPrefix(dep, "github.com/odvcencio/gotreesitter/grammars/") {
			t.Fatalf("production package dsl/arbiter must NEVER import gotreesitter grammar blobs/catalog, found %q", dep)
		}
	}
	testDeps, err := exec.Command("go", "list", "-test", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -test -deps .: %v", err)
	}
	for _, dep := range strings.Fields(string(testDeps)) {
		if dep == "github.com/odvcencio/gotreesitter/grammars" || strings.Contains(dep, "grammar_blobs") {
			t.Fatalf("test deps must NEVER import aggregate 206-grammar catalog, found %q", dep)
		}
	}
}

func buildTestVectors(n int) []map[string]any {
	rng := rand.New(rand.NewSource(20261226))
	cats := []string{"retail", "grocery", "gambling", "crypto", "wire_transfer", "saas"}
	countries := []string{"US", "DE", "GB", "XX", "JP"}

	// Seed deterministic boundary vectors first, then randomized coverage.
	vecs := []map[string]any{
		{"tx.amount": int64(50_000_000), "tx.fee_bps": int64(50), "tx.merchant_category": "retail", "tx.country": "US", "tx.latency": int64(1_000_000_000), "account.age_days": int64(365), "account.has_2fa": true, "account.flagged": false, "account.tx_count_1h": int64(1), "subject.id": int64(42)},
		{"tx.amount": int64(100_500_000), "tx.fee_bps": int64(250), "tx.merchant_category": "crypto", "tx.country": "US", "tx.latency": int64(30_000_000_000), "account.age_days": int64(30), "account.has_2fa": false, "account.flagged": false, "account.tx_count_1h": int64(5), "subject.id": int64(7)},
		{"tx.amount": int64(100_500_001), "tx.fee_bps": int64(251), "tx.merchant_category": "crypto", "tx.country": "DE", "tx.latency": int64(30_000_000_001), "account.age_days": int64(29), "account.has_2fa": false, "account.flagged": false, "account.tx_count_1h": int64(5), "subject.id": int64(8)},
		{"tx.amount": int64(15_000_000_000), "tx.fee_bps": int64(100), "tx.merchant_category": "gambling", "tx.country": "GB", "tx.latency": int64(5_000_000_000), "account.age_days": int64(500), "account.has_2fa": true, "account.flagged": false, "account.tx_count_1h": int64(0), "subject.id": int64(99)},
		{"tx.amount": int64(1_000_000), "tx.fee_bps": int64(10), "tx.merchant_category": "retail", "tx.country": "XX", "tx.latency": int64(100_000_000), "account.age_days": int64(100), "account.has_2fa": true, "account.flagged": true, "account.tx_count_1h": int64(0), "subject.id": int64(1)},
	}
	for len(vecs) < n {
		vecs = append(vecs, map[string]any{
			"tx.amount":            int64(rng.Intn(12000)) * 1_000_000,
			"tx.fee_bps":           int64(rng.Intn(400)),
			"tx.merchant_category": cats[rng.Intn(len(cats))],
			"tx.country":           countries[rng.Intn(len(countries))],
			"tx.latency":           int64(rng.Intn(45)) * 1_000_000_000,
			"account.age_days":     int64(rng.Intn(365)),
			"account.has_2fa":      rng.Intn(2) == 1,
			"account.flagged":      rng.Intn(10) == 0,
			"account.tx_count_1h":  int64(rng.Intn(8)),
			"subject.id":           int64(rng.Uint64() & 0x7fffffffffffffff),
		})
	}
	return vecs
}

func TestFourWayBitIdenticalParity256Vectors(t *testing.T) {
	ctx := context.Background()
	pol, diags, err := arbiter.ParseString("payments_guard.arb", flagshipFraudArb)
	if err != nil || len(diags) > 0 {
		t.Fatalf("Parse failed: err=%v diags=%+v", err, diags)
	}

	outDir := t.TempDir()
	bundle, err := arbiter.CompileAll(ctx, pol, arbiter.CompileOptions{
		OutDir:         outDir,
		GoPkgName:      "paymentsguard",
		GoModulePath:   "example.com/paymentsguard",
		EmitParityTest: true,
	})
	if err != nil {
		t.Fatalf("CompileAll failed: %v", err)
	}

	// Gate 1: Zero heap allocation on native C23 (`ftlc -O3 --facts`)!
	if !bundle.C23ZeroAlloc {
		t.Fatalf("expected ftlc -O3 C23zero-alloc proof to hold")
	}
	// Gate 2: Freestanding edge WASM32 strictly < 4 KiB raw!
	if bundle.WasmRawBytes <= 0 || bundle.WasmRawBytes >= 4096 {
		t.Fatalf("expected WASM32 < 4096 B raw, got %d B (gz=%d B)", bundle.WasmRawBytes, bundle.WasmGzBytes)
	}
	t.Logf("Bundle sizes: C23_static_elf=%dB (zero_alloc=%t), WASM32=%dB raw / %dB gz, GoPkg_asm_kernels=%d (%dB text)",
		bundle.C23BinBytes, bundle.C23ZeroAlloc, bundle.WasmRawBytes, bundle.WasmGzBytes,
		len(bundle.GoPkgResult.AsmKernels), bundle.GoPkgResult.TotalTextBytes)

	// Gate 3: Generated `CGO_ENABLED=0` Go package compiles & passes `-race` + Plan 9 `.s == purego` parity!
	gpDir := filepath.Join(outDir, "gopkg")
	var testDriver strings.Builder
	vecs := buildTestVectors(256)
	rawVecs := make([][]byte, len(vecs))
	refReports := make([]arbiter.EvalReport, len(vecs))
	for i, v := range vecs {
		rawVecs[i] = bundle.Spec.EncodeContext(v)
		refReports[i] = arbiter.EvalReference(pol, bundle.Spec, v)
	}
	if err := os.WriteFile(filepath.Join(gpDir, "vectors.bin"), arbiter.WriteVecsBinary(rawVecs), 0o644); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&testDriver, `package paymentsguard

import (
	"os"
	"testing"
	"unsafe"
)

func TestGeneratedParityAndDecisions(t *testing.T) {
	raw, err := os.ReadFile("vectors.bin")
	if err != nil {
		t.Fatal(err)
	}
	sz := int(unsafe.Sizeof(ArbContext{}))
	n := len(raw) / sz
	if n != %d {
		t.Fatalf("got %%d vectors, want %d", n)
	}
	out := make([]uint64, n*3)
	for i := 0; i < n; i++ {
		c := (*ArbContext)(unsafe.Pointer(&raw[i*sz]))
		out[i*3+0] = ArbEvalPolicy(c)
		out[i*3+1] = ArbTraceHash(c)
		out[i*3+2] = ArbEvalExpert(c)
		if p := PureGoArbEvalPolicy(c); p != out[i*3+0] {
			t.Fatalf("vec %%d purego vs asm decision mismatch: %%x != %%x", i, p, out[i*3+0])
		}
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(&out[0])), len(out)*8)
	if err := os.WriteFile("gopkg_out.bin", b, 0o644); err != nil {
		t.Fatal(err)
	}
}
`, len(vecs), len(vecs))
	if err := os.WriteFile(filepath.Join(gpDir, "parity_check_test.go"), []byte(testDriver.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Run generated Go package with BOTH `CGO_ENABLED=0` (Plan 9 .s AVX2!) and `-race` (PureGo TSan!).
	for _, tc := range []struct {
		label string
		env   []string
		args  []string
	}{
		{"gopkg_nocgo_asm", []string{"GOWORK=off", "CGO_ENABLED=0"}, []string{"test", "-run", "^TestGeneratedParityAndDecisions$", "-count=1", "."}},
		{"gopkg_race_purego", []string{"GOWORK=off"}, []string{"test", "-race", "-run", "^TestGeneratedParityAndDecisions$", "-count=1", "."}},
	} {
		cmd := exec.CommandContext(ctx, "go", tc.args...)
		cmd.Dir = gpDir
		cmd.Env = append(os.Environ(), tc.env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s failed: %v\n%s", tc.label, err, string(out))
		}
	}
	gpOutBytes, err := os.ReadFile(filepath.Join(gpDir, "gopkg_out.bin"))
	if err != nil {
		t.Fatal(err)
	}

	// Gate 4: Native C23 (`ftlc -std=gnu23 -O3`) batch execution.
	natRes, err := arbiter.RunNativeBatch(ctx, bundle, rawVecs, "", 1)
	if err != nil {
		t.Fatalf("RunNativeBatch failed: %v", err)
	}

	// Gate 5: Freestanding WASM32 live execution in Node v26.12.1!
	wasmRes, err := arbiter.RunWasmBatch(ctx, "", bundle.WasmBytes, rawVecs, true)
	if err != nil {
		t.Fatalf("RunWasmBatch failed: %v", err)
	}

	// Assert 100% bit-identical parity across ALL 4 engines on ALL 256 vectors!
	for i := range vecs {
		ref := refReports[i]
		off := i * 24
		gpDec := uint64FromLE(gpOutBytes[off : off+8])
		gpHash := uint64FromLE(gpOutBytes[off+8 : off+16])
		gpExp := uint64FromLE(gpOutBytes[off+16 : off+24])

		if ref.Decision.Raw != natRes.Decisions[i] || ref.Decision.Raw != gpDec || ref.Decision.Raw != wasmRes.Decisions[i] {
			t.Fatalf("vec[%d] decision mismatch: ref=%#x c23=%#x gopkg=%#x wasm=%#x",
				i, ref.Decision.Raw, natRes.Decisions[i], gpDec, wasmRes.Decisions[i])
		}
		if ref.ArbitraceHash != natRes.Hashes[i] || ref.ArbitraceHash != gpHash || ref.ArbitraceHash != wasmRes.Hashes[i] {
			t.Fatalf("vec[%d] ArbitraceHash mismatch: ref=%#x c23=%#x gopkg=%#x wasm=%#x",
				i, ref.ArbitraceHash, natRes.Hashes[i], gpHash, wasmRes.Hashes[i])
		}
		if ref.Expert != nil {
			if ref.Expert.Raw != natRes.Experts[i] || ref.Expert.Raw != gpExp || ref.Expert.Raw != wasmRes.Experts[i] {
				t.Fatalf("vec[%d] expert mismatch: ref=%#x c23=%#x gopkg=%#x wasm=%#x",
					i, ref.Expert.Raw, natRes.Experts[i], gpExp, wasmRes.Experts[i])
			}
		}
	}
	t.Logf("256/256 vectors BIT-IDENTICAL across Ref, Native ftlc -O3, GoPkg (Plan 9 .s + -race), and WASM32 Node (wasm_batch=%.2fms)",
		float64(wasmRes.ElapsedNs)/1e6)
}

func uint64FromLE(b []byte) uint64 {
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
		uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
}

func assertValidLean4(t *testing.T, label, src string) {
	t.Helper()
	lang := lean.Language()
	tree, err := gotreesitter.NewParser(lang).Parse([]byte(src))
	if err != nil {
		t.Fatalf("[%s] Lean 4 parse error: %v", label, err)
	}
	defer tree.Release()
	root := tree.RootNode()
	sexpr := root.SExpr(lang)
	if tree.ParseStoppedEarly() || root == nil || root.HasError() ||
		strings.Contains(sexpr, "(ERROR") || strings.Contains(sexpr, "(MISSING") || strings.Contains(sexpr, "(unknown_token") {
		t.Fatalf("[%s] invalid Lean 4 CST!\nSource:\n%s\nCST:\n%s", label, src, sexpr)
	}
}

func TestFormalGovernanceProofsTLAAndLean4(t *testing.T) {
	tmp := t.TempDir()

	// 1. Clean disjoint policy: Lean 4 contradiction-free + exhaustive + CST valid!
	cleanPol, _, err := arbiter.ParseString("clean_credit.arb", cleanDisjointArb)
	if err != nil {
		t.Fatal(err)
	}
	cleanProof, err := arbiter.VerifyPolicy(cleanPol, arbiter.VerifyOptions{
		EmitTLADir:  filepath.Join(tmp, "clean_tla"),
		EmitLeanDir: filepath.Join(tmp, "clean_lean"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cleanProof.OK() || cleanProof.LeanTheoremCount < 3 {
		t.Fatalf("expected clean_credit to prove OK with >=3 theorems, got %+v\nLean:\n%s", cleanProof, cleanProof.LeanSource)
	}
	assertValidLean4(t, "clean_credit.lean", cleanProof.LeanSource)
	if !strings.Contains(cleanProof.LeanSource, "no_conflict_bigamountdeny_vs_smallamountallow") ||
		!strings.Contains(cleanProof.LeanSource, "dec128_policy_conservation") {
		t.Fatalf("expected disjointness + Dec128 conservation theorems in Lean 4 output:\n%s", cleanProof.LeanSource)
	}

	// 2. Contradictory overlapping policy: MUST catch allow/deny overlap!
	badPol, _, err := arbiter.ParseString("broken_credit.arb", contradictoryArb)
	if err != nil {
		t.Fatal(err)
	}
	badProof, err := arbiter.VerifyPolicy(badPol)
	if err != nil {
		t.Fatal(err)
	}
	if badProof.LeanContradictionFree || len(badProof.Contradictions) != 1 {
		t.Fatalf("expected broken_credit to detect 1 contradiction, got %+v", badProof)
	}
	assertValidLean4(t, "broken_credit.lean", badProof.LeanSource)

	// 3. Monotonic expert session (from flagshipFraudArb): TLA+ quiescence + safety PROVED!
	flagPol, _, err := arbiter.ParseString("payments_guard.arb", flagshipFraudArb)
	if err != nil {
		t.Fatal(err)
	}
	expProof, err := arbiter.VerifyPolicy(flagPol, arbiter.VerifyOptions{
		EmitTLADir:  filepath.Join(tmp, "exp_tla"),
		EmitLeanDir: filepath.Join(tmp, "exp_lean"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !expProof.TLASafetyProved || !expProof.TLAQuiescentProved || expProof.TLACycleDetected {
		t.Fatalf("expected payments_guard expert session to prove TLA+ quiescence, got %+v", expProof)
	}
	if expProof.TLABundle == nil || !strings.Contains(expProof.TLABundle.TLA, "WF_vars(") || !strings.Contains(expProof.TLABundle.CFG, "PROPERTY") {
		t.Fatalf("expected valid TLA+ + WF_vars + CFG bundle")
	}
	assertValidLean4(t, "payments_guard.lean", expProof.LeanSource)

	// 4. Cyclic non-terminating expert session: TLA+ detector MUST catch it!
	cycPol, _, err := arbiter.ParseString("cyclic_rules.arb", cyclicExpertArb)
	if err != nil {
		t.Fatal(err)
	}
	cycProof, err := arbiter.VerifyPolicy(cycPol)
	if err != nil {
		t.Fatal(err)
	}
	if cycProof.TLAQuiescentProved || !cycProof.TLACycleDetected {
		t.Fatalf("expected cyclic_rules to fail quiescence check with cycle detected, got %+v", cycProof)
	}
	t.Logf("Governance Proofs: clean_credit(thms=%d,OK=%t) broken_credit(contradictions=%d) payments_guard(states=%d,edges=%d,quiescent=%t) cyclic(cycle=%t:%s)",
		cleanProof.LeanTheoremCount, cleanProof.OK(), len(badProof.Contradictions),
		expProof.TLAStatesVisited, expProof.TLAEdgesExplored, expProof.TLAQuiescentProved,
		cycProof.TLACycleDetected, cycProof.TLALassoMessage)
}
