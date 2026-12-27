package pkg

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
)

// SigSuite identifies a versioned, algorithm-agile signature suite.
type SigSuite string

const (
	// SuiteEd25519 identifies classical Ed25519 signatures only.
	SuiteEd25519 SigSuite = "ed25519"
	// SuiteHybridEd25519Hash combines Ed25519 with a pure SHA-256 RFC-8391-style
	// WOTS+ (w=16, len=67) and 4-level Merkle authentication path. Both components
	// must verify independently.
	SuiteHybridEd25519Hash SigSuite = "ed25519+wots-sha256"
)

const (
	wotsN          = 32
	wotsW          = 16
	wotsLen1       = 64
	wotsLen2       = 3
	wotsLen        = wotsLen1 + wotsLen2 // 67 chains
	merkleHeight   = 4
	merkleNumLeafs = 1 << merkleHeight // 16 one-time leaves
)

// HybridPublicKey holds the public verification keys for both classical Ed25519
// and hash-based WOTS+/Merkle components.
type HybridPublicKey struct {
	Suite       SigSuite
	Ed25519Pub  ed25519.PublicKey
	HashPubSeed [wotsN]byte
	MerkleRoot  [wotsN]byte
}

// HybridKeyPair holds deterministic private and public key material for
// algorithm-agile hybrid signing.
type HybridKeyPair struct {
	Suite       SigSuite
	Ed25519Priv ed25519.PrivateKey
	Ed25519Pub  ed25519.PublicKey
	HashSKSeed  [wotsN]byte
	HashPubSeed [wotsN]byte
	MerkleRoot  [wotsN]byte
	leaves      [merkleNumLeafs][wotsN]byte
}

// HybridSignature binds an Ed25519 signature together with a WOTS+ one-time
// signature and its 4-level Merkle authentication path.
type HybridSignature struct {
	Suite         SigSuite
	Ed25519Sig    []byte
	HashLeafIndex uint32
	WOTSSig       [wotsLen][wotsN]byte
	MerklePath    [merkleHeight][wotsN]byte
	MerkleRoot    [wotsN]byte
}

// GenerateHybridKeyPair deterministically derives an Ed25519 key pair plus a
// 16-leaf SHA-256 WOTS+/Merkle tree from a 32-byte seed.
func GenerateHybridKeyPair(seed [32]byte) *HybridKeyPair {
	edSeed := domainHash32(0x10, seed[:])
	edPriv := ed25519.NewKeyFromSeed(edSeed[:])
	edPub := edPriv.Public().(ed25519.PublicKey)

	kp := &HybridKeyPair{
		Suite:       SuiteHybridEd25519Hash,
		Ed25519Priv: edPriv,
		Ed25519Pub:  edPub,
		HashSKSeed:  domainHash32(0x11, seed[:]),
		HashPubSeed: domainHash32(0x12, seed[:]),
	}
	for leaf := uint32(0); leaf < merkleNumLeafs; leaf++ {
		var pk [wotsLen][wotsN]byte
		for c := uint32(0); c < wotsLen; c++ {
			sk := wotsDeriveSK(kp.HashSKSeed, kp.HashPubSeed, leaf, c)
			pk[c] = wotsChain(sk, 0, wotsW-1, kp.HashPubSeed, leaf, c)
		}
		kp.leaves[leaf] = wotsLeafHash(kp.HashPubSeed, leaf, &pk)
	}
	kp.MerkleRoot = merkleComputeRoot(kp.HashPubSeed, &kp.leaves)
	return kp
}

// PublicKey extracts the public verification material from kp.
func (kp *HybridKeyPair) PublicKey() HybridPublicKey {
	if kp == nil {
		return HybridPublicKey{}
	}
	pubCopy := make(ed25519.PublicKey, len(kp.Ed25519Pub))
	copy(pubCopy, kp.Ed25519Pub)
	return HybridPublicKey{
		Suite:       kp.Suite,
		Ed25519Pub:  pubCopy,
		HashPubSeed: kp.HashPubSeed,
		MerkleRoot:  kp.MerkleRoot,
	}
}

// SignHybrid signs a 32-byte digest with both Ed25519 and the WOTS+ one-time
// key at leafIdx (0..15). Callers must never reuse leafIdx for a different digest.
func SignHybrid(kp *HybridKeyPair, digest32 [32]byte, leafIdx uint32) (*HybridSignature, error) {
	if kp == nil {
		return nil, errors.New("hybrid sig: nil key pair")
	}
	if len(kp.Ed25519Priv) != ed25519.PrivateKeySize {
		return nil, errors.New("hybrid sig: invalid ed25519 private key")
	}
	if leafIdx >= merkleNumLeafs {
		return nil, fmt.Errorf("hybrid sig: leaf index %d out of range [0,%d)", leafIdx, merkleNumLeafs)
	}

	digits := wotsMessageDigits(digest32)
	sig := &HybridSignature{
		Suite:         SuiteHybridEd25519Hash,
		Ed25519Sig:    ed25519.Sign(kp.Ed25519Priv, digest32[:]),
		HashLeafIndex: leafIdx,
		MerkleRoot:    kp.MerkleRoot,
	}
	for c := uint32(0); c < wotsLen; c++ {
		sk := wotsDeriveSK(kp.HashSKSeed, kp.HashPubSeed, leafIdx, c)
		sig.WOTSSig[c] = wotsChain(sk, 0, uint32(digits[c]), kp.HashPubSeed, leafIdx, c)
	}
	sig.MerklePath = merkleAuthPath(kp.HashPubSeed, &kp.leaves, leafIdx)
	return sig, nil
}

// VerifyHybrid verifies that BOTH the classical Ed25519 signature AND the
// pure SHA-256 WOTS+/Merkle signature are valid for digest32 under pub.
func VerifyHybrid(pub HybridPublicKey, digest32 [32]byte, sig *HybridSignature) error {
	if sig == nil {
		return errors.New("KD4306: hybrid sig: nil signature")
	}
	if sig.Suite != SuiteHybridEd25519Hash {
		return fmt.Errorf("KD4306: hybrid sig: unsupported or downgraded suite %q (want %q)", sig.Suite, SuiteHybridEd25519Hash)
	}
	if pub.Suite != "" && pub.Suite != SuiteHybridEd25519Hash {
		return fmt.Errorf("KD4306: hybrid sig: public key suite mismatch %q", pub.Suite)
	}
	if len(pub.Ed25519Pub) != ed25519.PublicKeySize {
		return errors.New("KD4306: hybrid sig: invalid ed25519 public key length")
	}
	if len(sig.Ed25519Sig) != ed25519.SignatureSize || !ed25519.Verify(pub.Ed25519Pub, digest32[:], sig.Ed25519Sig) {
		return errors.New("KD4306: hybrid sig: ed25519 component verification failed")
	}
	if sig.HashLeafIndex >= merkleNumLeafs {
		return fmt.Errorf("KD4306: hybrid sig: hash leaf index %d out of range [0,%d)", sig.HashLeafIndex, merkleNumLeafs)
	}
	if subtle.ConstantTimeCompare(sig.MerkleRoot[:], pub.MerkleRoot[:]) != 1 {
		return errors.New("KD4306: hybrid sig: merkle root mismatch against trusted public key")
	}

	digits := wotsMessageDigits(digest32)
	var recoveredPK [wotsLen][wotsN]byte
	for c := uint32(0); c < wotsLen; c++ {
		stepsLeft := uint32(wotsW-1) - uint32(digits[c])
		recoveredPK[c] = wotsChain(sig.WOTSSig[c], uint32(digits[c]), stepsLeft, pub.HashPubSeed, sig.HashLeafIndex, c)
	}
	leaf := wotsLeafHash(pub.HashPubSeed, sig.HashLeafIndex, &recoveredPK)
	computedRoot := merkleRootFromPath(pub.HashPubSeed, leaf, sig.HashLeafIndex, &sig.MerklePath)
	if subtle.ConstantTimeCompare(computedRoot[:], pub.MerkleRoot[:]) != 1 {
		return errors.New("KD4306: hybrid sig: hash-based WOTS+/Merkle component verification failed")
	}
	return nil
}

// SignSealedModuleHybrid signs bundle's canonical signing digest with both
// Ed25519 and WOTS+/Merkle, updating bundle's Ed25519 signature fields so it
// remains directly compatible with VerifyModule.
func SignSealedModuleHybrid(bundle *SealedModule, kp *HybridKeyPair, leafIdx uint32) (*HybridSignature, error) {
	if bundle == nil {
		return nil, errors.New("KD4306: nil SealedModule")
	}
	if kp == nil {
		return nil, errors.New("KD4306: nil HybridKeyPair")
	}
	digestBytes := canonicalSignBytes(bundle)
	var digest32 [32]byte
	copy(digest32[:], digestBytes)

	sig, err := SignHybrid(kp, digest32, leafIdx)
	if err != nil {
		return nil, err
	}
	bundle.SignerPubKey = append([]byte(nil), kp.Ed25519Pub...)
	bundle.Signature = append([]byte(nil), sig.Ed25519Sig...)
	return sig, nil
}

// VerifySealedModuleHybrid verifies a .kdmod bundle under BOTH the hybrid
// Ed25519+WOTS+/Merkle signature and VerifyModule's full source re-compilation,
// hook-script rejection, Merkle root, and DepPolicy checks.
func VerifySealedModuleHybrid(bundle *SealedModule, pub HybridPublicKey, sig *HybridSignature, policy DepPolicy) (*ModuleSafetyVerdict, error) {
	if bundle == nil {
		return &ModuleSafetyVerdict{Findings: []string{"KD4306: nil SealedModule"}}, errors.New("KD4306: nil SealedModule")
	}
	digestBytes := canonicalSignBytes(bundle)
	var digest32 [32]byte
	copy(digest32[:], digestBytes)

	if err := VerifyHybrid(pub, digest32, sig); err != nil {
		return &ModuleSafetyVerdict{Findings: []string{err.Error()}}, err
	}
	if len(bundle.Signature) > 0 && !bytes.Equal(bundle.Signature, sig.Ed25519Sig) {
		err := errors.New("KD4306: sealed module ed25519 signature diverges from hybrid signature")
		return &ModuleSafetyVerdict{Findings: []string{err.Error()}}, err
	}

	// VerifyModule independently checks hooks, file Merkle root, Ed25519 signature,
	// re-compiled source capability certificate, and DepPolicy ceilings.
	copyBundle := *bundle
	copyBundle.SignerPubKey = append([]byte(nil), pub.Ed25519Pub...)
	copyBundle.Signature = append([]byte(nil), sig.Ed25519Sig...)
	return VerifyModule(&copyBundle, pub.Ed25519Pub, policy)
}

func domainHash32(tag byte, data []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte{tag})
	h.Write(data)
	var out [32]byte
	h.Sum(out[:0])
	return out
}

func encodeADRS(typ, leaf, chain, hashStep uint32) [16]byte {
	var a [16]byte
	binary.BigEndian.PutUint32(a[0:4], typ)
	binary.BigEndian.PutUint32(a[4:8], leaf)
	binary.BigEndian.PutUint32(a[8:12], chain)
	binary.BigEndian.PutUint32(a[12:16], hashStep)
	return a
}

func wotsDeriveSK(skSeed, pubSeed [wotsN]byte, leaf, chain uint32) [wotsN]byte {
	adrs := encodeADRS(0, leaf, chain, 0)
	h := sha256.New()
	h.Write([]byte{0x03})
	h.Write(pubSeed[:])
	h.Write(skSeed[:])
	h.Write(adrs[:])
	var out [wotsN]byte
	h.Sum(out[:0])
	return out
}

func wotsChain(x [wotsN]byte, start, steps uint32, pubSeed [wotsN]byte, leaf, chain uint32) [wotsN]byte {
	cur := x
	for j := start; j < start+steps; j++ {
		adrs := encodeADRS(1, leaf, chain, j)

		kh := sha256.New()
		kh.Write([]byte{0x00})
		kh.Write(pubSeed[:])
		kh.Write(adrs[:])
		var key [wotsN]byte
		kh.Sum(key[:0])

		mh := sha256.New()
		mh.Write([]byte{0x01})
		mh.Write(pubSeed[:])
		mh.Write(adrs[:])
		var mask [wotsN]byte
		mh.Sum(mask[:0])

		var masked [wotsN]byte
		for i := 0; i < wotsN; i++ {
			masked[i] = cur[i] ^ mask[i]
		}

		fh := sha256.New()
		fh.Write([]byte{0x02})
		fh.Write(key[:])
		fh.Write(masked[:])
		fh.Sum(cur[:0])
	}
	return cur
}

func wotsMessageDigits(digest32 [32]byte) [wotsLen]byte {
	var out [wotsLen]byte
	var csum uint32
	for i := 0; i < 32; i++ {
		hi := digest32[i] >> 4
		lo := digest32[i] & 0x0f
		out[2*i] = hi
		out[2*i+1] = lo
		csum += uint32(wotsW-1) - uint32(hi)
		csum += uint32(wotsW-1) - uint32(lo)
	}
	out[64] = byte((csum >> 8) & 0x0f)
	out[65] = byte((csum >> 4) & 0x0f)
	out[66] = byte(csum & 0x0f)
	return out
}

func wotsLeafHash(pubSeed [wotsN]byte, leaf uint32, pk *[wotsLen][wotsN]byte) [wotsN]byte {
	var leafBuf [4]byte
	binary.BigEndian.PutUint32(leafBuf[:], leaf)
	h := sha256.New()
	h.Write([]byte{0x04})
	h.Write(pubSeed[:])
	h.Write(leafBuf[:])
	for c := 0; c < wotsLen; c++ {
		h.Write(pk[c][:])
	}
	var out [wotsN]byte
	h.Sum(out[:0])
	return out
}

func merkleNodeHash(pubSeed [wotsN]byte, level, index uint32, left, right [wotsN]byte) [wotsN]byte {
	var meta [8]byte
	binary.BigEndian.PutUint32(meta[0:4], level)
	binary.BigEndian.PutUint32(meta[4:8], index)
	h := sha256.New()
	h.Write([]byte{0x05})
	h.Write(pubSeed[:])
	h.Write(meta[:])
	h.Write(left[:])
	h.Write(right[:])
	var out [wotsN]byte
	h.Sum(out[:0])
	return out
}

func merkleBuildLevels(pubSeed [wotsN]byte, leaves *[merkleNumLeafs][wotsN]byte) [merkleHeight + 1][][wotsN]byte {
	var levels [merkleHeight + 1][][wotsN]byte
	levels[0] = make([][wotsN]byte, merkleNumLeafs)
	copy(levels[0], leaves[:])
	for lvl := uint32(1); lvl <= merkleHeight; lvl++ {
		prev := levels[lvl-1]
		cur := make([][wotsN]byte, len(prev)/2)
		for i := 0; i < len(cur); i++ {
			cur[i] = merkleNodeHash(pubSeed, lvl, uint32(i), prev[2*i], prev[2*i+1])
		}
		levels[lvl] = cur
	}
	return levels
}

func merkleComputeRoot(pubSeed [wotsN]byte, leaves *[merkleNumLeafs][wotsN]byte) [wotsN]byte {
	levels := merkleBuildLevels(pubSeed, leaves)
	return levels[merkleHeight][0]
}

func merkleAuthPath(pubSeed [wotsN]byte, leaves *[merkleNumLeafs][wotsN]byte, leafIdx uint32) [merkleHeight][wotsN]byte {
	levels := merkleBuildLevels(pubSeed, leaves)
	var path [merkleHeight][wotsN]byte
	idx := leafIdx
	for lvl := 0; lvl < merkleHeight; lvl++ {
		sib := idx ^ 1
		path[lvl] = levels[lvl][sib]
		idx >>= 1
	}
	return path
}

func merkleRootFromPath(pubSeed [wotsN]byte, leaf [wotsN]byte, leafIdx uint32, path *[merkleHeight][wotsN]byte) [wotsN]byte {
	cur := leaf
	idx := leafIdx
	for lvl := uint32(1); lvl <= merkleHeight; lvl++ {
		sib := path[lvl-1]
		parent := idx >> 1
		if idx&1 == 0 {
			cur = merkleNodeHash(pubSeed, lvl, parent, cur, sib)
		} else {
			cur = merkleNodeHash(pubSeed, lvl, parent, sib, cur)
		}
		idx = parent
	}
	return cur
}
