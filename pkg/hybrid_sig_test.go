package pkg

import (
	"crypto/ed25519"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHybridSigRoundTripAndBreakResilience(t *testing.T) {
	seed := sha256.Sum256([]byte("kuda-hybrid-sig-test-seed-v1"))
	kp := GenerateHybridKeyPair(seed)
	pub := kp.PublicKey()

	digest := sha256.Sum256([]byte("release-manifest-payload-v1"))
	sig, err := SignHybrid(kp, digest, 3)
	if err != nil {
		t.Fatalf("SignHybrid: %v", err)
	}
	if sig.Suite != SuiteHybridEd25519Hash {
		t.Fatalf("Suite = %q, want %q", sig.Suite, SuiteHybridEd25519Hash)
	}
	if err := VerifyHybrid(pub, digest, sig); err != nil {
		t.Fatalf("VerifyHybrid(valid) failed: %v", err)
	}

	// Verify another distinct leaf index works identically.
	sig7, err := SignHybrid(kp, sha256.Sum256([]byte("second-payload")), 7)
	if err != nil {
		t.Fatalf("SignHybrid(leaf=7): %v", err)
	}
	if err := VerifyHybrid(pub, sha256.Sum256([]byte("second-payload")), sig7); err != nil {
		t.Fatalf("VerifyHybrid(leaf=7) failed: %v", err)
	}

	// 1. Forged Ed25519 signature with intact WOTS+/Merkle -> REJECTED.
	forgedEd := *sig
	forgedEd.Ed25519Sig = append([]byte(nil), sig.Ed25519Sig...)
	forgedEd.Ed25519Sig[0] ^= 0x01
	if err := VerifyHybrid(pub, digest, &forgedEd); err == nil || !strings.Contains(err.Error(), "ed25519") {
		t.Fatalf("expected ed25519 rejection, got %v", err)
	}

	// 2a. Valid Ed25519 (simulating quantum Shor break of ECC!) + tampered WOTS+ chain -> REJECTED.
	forgedWots := *sig
	forgedWots.WOTSSig[12][5] ^= 0x80
	if err := VerifyHybrid(pub, digest, &forgedWots); err == nil || !strings.Contains(err.Error(), "WOTS+/Merkle") {
		t.Fatalf("expected WOTS+ tamper rejection, got %v", err)
	}

	// 2b. Valid Ed25519 + tampered Merkle auth path -> REJECTED.
	forgedPath := *sig
	forgedPath.MerklePath[2][10] ^= 0x40
	if err := VerifyHybrid(pub, digest, &forgedPath); err == nil || !strings.Contains(err.Error(), "WOTS+/Merkle") {
		t.Fatalf("expected Merkle path tamper rejection, got %v", err)
	}

	// 2c. Valid Ed25519 + downgraded suite tag -> REJECTED.
	downgraded := *sig
	downgraded.Suite = SuiteEd25519
	if err := VerifyHybrid(pub, digest, &downgraded); err == nil || !strings.Contains(err.Error(), "downgraded") {
		t.Fatalf("expected suite downgrade rejection, got %v", err)
	}

	// 3. 1-bit digest tamper -> REJECTED.
	tamperedDigest := digest
	tamperedDigest[31] ^= 0x01
	if err := VerifyHybrid(pub, tamperedDigest, sig); err == nil {
		t.Fatalf("expected 1-bit digest tamper rejection, got nil")
	}

	// 3b. Re-signed Ed25519 over tampered digest (full ECC compromise) + old WOTS+ -> REJECTED by hash layer!
	eccBreakSig := *sig
	eccBreakSig.Ed25519Sig = ed25519.Sign(kp.Ed25519Priv, tamperedDigest[:])
	if err := VerifyHybrid(pub, tamperedDigest, &eccBreakSig); err == nil || !strings.Contains(err.Error(), "WOTS+/Merkle") {
		t.Fatalf("expected hash-based layer to block ECC compromise, got %v", err)
	}

	// Leaf index out of range rejected cleanly.
	if _, err := SignHybrid(kp, digest, merkleNumLeafs); err == nil {
		t.Fatalf("expected out-of-range leafIdx error from SignHybrid")
	}
}

func TestHybridSigSealedModuleEndToEnd(t *testing.T) {
	seed := sha256.Sum256([]byte("kuda-kdmod-hybrid-seed"))
	kp := GenerateHybridKeyPair(seed)
	pub := kp.PublicKey()

	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	writeFile(t, filepath.Join(dir, DefaultManifestFile), `[package]
name = "hybrid_pure"
version = "1.0.0"
`)
	writeFile(t, filepath.Join(dir, "src", "lib.kd"), `pkg hybrid_pure

@no_panic
pub func mix_u64(a: u64, b: u64) -> u64 {
    return (a ^ b) + 17;
}
`)

	bundle, err := PackModule(dir, kp.Ed25519Priv)
	if err != nil {
		t.Fatalf("PackModule: %v", err)
	}
	hsig, err := SignSealedModuleHybrid(bundle, kp, 0)
	if err != nil {
		t.Fatalf("SignSealedModuleHybrid: %v", err)
	}

	policy := DepPolicy{Pure: true, HasCaps: true, RequireNoPanic: true}
	verdict, err := VerifySealedModuleHybrid(bundle, pub, hsig, policy)
	if err != nil {
		t.Fatalf("VerifySealedModuleHybrid(valid) failed: %v (verdict=%+v)", err, verdict)
	}
	if !verdict.ProvenBenign || !verdict.Pure || !verdict.SignatureValid || !verdict.MerkleValid ||
		!verdict.ZeroBuildScripts || !verdict.ZeroAmbientInit {
		t.Fatalf("unexpected hybrid verdict: %+v", verdict)
	}

	// Tamper WOTS+ signature on sealed module -> REJECTED.
	badSig := *hsig
	badSig.WOTSSig[0][0] ^= 0x01
	if v, err := VerifySealedModuleHybrid(bundle, pub, &badSig, policy); err == nil || v.ProvenBenign {
		t.Fatalf("expected WOTS+ tamper on .kdmod to fail, got v=%+v err=%v", v, err)
	}

	// Tamper bundled source byte -> REJECTED.
	tampered := *bundle
	tampered.Files = make(map[string][]byte, len(bundle.Files))
	for k, v := range bundle.Files {
		tampered.Files[k] = append([]byte(nil), v...)
	}
	tampered.Files["src/lib.kd"] = []byte(strings.Replace(string(bundle.Files["src/lib.kd"]), "17", "18", 1))
	if v, err := VerifySealedModuleHybrid(&tampered, pub, hsig, policy); err == nil || v.ProvenBenign {
		t.Fatalf("expected source tamper on .kdmod to fail, got v=%+v err=%v", v, err)
	}
}
