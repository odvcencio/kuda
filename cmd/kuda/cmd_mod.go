package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/odvcencio/kuda/pkg"
)

func cmdMod(args []string) (int, error) {
	if len(args) == 0 {
		return 2, fmt.Errorf("usage: kuda mod <pack|verify> [flags] [path]")
	}
	switch args[0] {
	case "pack":
		return cmdModPack(args[1:])
	case "verify":
		return cmdModVerify(args[1:])
	default:
		return 2, fmt.Errorf("unknown mod subcommand %q (expected pack or verify)", args[0])
	}
}

func loadOrGenEd25519(keyPath string) (ed25519.PublicKey, ed25519.PrivateKey, error) {
	if keyPath == "" {
		return ed25519.GenerateKey(rand.Reader)
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read key %s: %w", keyPath, err)
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, nil, fmt.Errorf("decode hex key %s: %w", keyPath, err)
	}
	switch len(decoded) {
	case ed25519.SeedSize:
		priv := ed25519.NewKeyFromSeed(decoded)
		return priv.Public().(ed25519.PublicKey), priv, nil
	case ed25519.PrivateKeySize:
		priv := ed25519.PrivateKey(decoded)
		return priv.Public().(ed25519.PublicKey), priv, nil
	default:
		return nil, nil, fmt.Errorf("invalid Ed25519 key length %d in %s (want 32-byte seed or 64-byte privkey hex)", len(decoded), keyPath)
	}
}

func cmdModPack(args []string) (int, error) {
	fs := flag.NewFlagSet("mod pack", flag.ContinueOnError)
	outPath := fs.String("out", "", "output .kdmod archive path")
	keyPath := fs.String("key", "", "optional hex-encoded Ed25519 seed/private key file")
	asJSON := fs.Bool("json", false, "output pack summary as JSON")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	dir := "."
	if len(pos) > 0 {
		dir = pos[0]
	}

	pub, priv, err := loadOrGenEd25519(*keyPath)
	if err != nil {
		return 1, err
	}
	bundle, err := pkg.PackModule(dir, priv)
	if err != nil {
		return 1, err
	}
	raw, err := bundle.Marshal()
	if err != nil {
		return 1, err
	}
	dest := *outPath
	if dest == "" {
		dest = bundle.Name + ".kdmod"
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return 1, err
	}
	if err := os.WriteFile(dest, raw, 0o644); err != nil {
		return 1, err
	}

	pubHex := hex.EncodeToString(pub)
	if *asJSON {
		out, merr := json.MarshalIndent(map[string]any{
			"output":      dest,
			"name":        bundle.Name,
			"version":     bundle.ModuleVersion,
			"size_bytes":  len(raw),
			"merkle_root": bundle.MerkleRoot,
			"pubkey":      pubHex,
			"certificate": bundle.Certificate,
		}, "", "  ")
		if merr != nil {
			return 1, merr
		}
		fmt.Println(string(out))
	} else {
		fmt.Printf("packed %s (name=%s version=%s size=%d B pure=%v merkle=%s pubkey=%s)\n",
			dest, bundle.Name, bundle.ModuleVersion, len(raw), bundle.Certificate.Pure, shortHash(bundle.MerkleRoot), pubHex)
	}
	return 0, nil
}

func cmdModVerify(args []string) (int, error) {
	fs := flag.NewFlagSet("mod verify", flag.ContinueOnError)
	pure := fs.Bool("pure", false, "require zero capabilities / pure module")
	allowUnsafe := fs.Bool("allow-unsafe", false, "permit /unsafe capabilities")
	pubHexFlag := fs.String("pubkey", "", "expected hex-encoded Ed25519 public key (defaults to embedded signer key)")
	asJSON := fs.Bool("json", false, "output verification verdict as JSON")
	inFile, _, err := parseInterspersed(fs, args)
	if err != nil {
		return 2, err
	}

	raw, err := os.ReadFile(inFile)
	if err != nil {
		return 1, fmt.Errorf("read %s: %w", inFile, err)
	}
	bundle, err := pkg.UnmarshalSealedModule(raw)
	if err != nil {
		return 1, err
	}
	var pub ed25519.PublicKey
	if strings.TrimSpace(*pubHexFlag) != "" {
		dec, derr := hex.DecodeString(strings.TrimSpace(*pubHexFlag))
		if derr != nil || len(dec) != ed25519.PublicKeySize {
			return 2, fmt.Errorf("invalid --pubkey hex (want 32-byte Ed25519 public key)")
		}
		pub = ed25519.PublicKey(dec)
	} else if len(bundle.SignerPubKey) == ed25519.PublicKeySize {
		pub = ed25519.PublicKey(bundle.SignerPubKey)
	}

	verdict, verr := pkg.VerifyModule(bundle, pub, pkg.DepPolicy{
		Pure:        *pure,
		AllowUnsafe: *allowUnsafe,
	})
	if *asJSON {
		payload := map[string]any{
			"file":          inFile,
			"name":          bundle.Name,
			"proven_benign": verdict != nil && verdict.ProvenBenign && verr == nil,
			"verdict":       verdict,
		}
		if verr != nil {
			payload["error"] = verr.Error()
		}
		out, merr := json.MarshalIndent(payload, "", "  ")
		if merr != nil {
			return 1, merr
		}
		fmt.Println(string(out))
	} else if verdict != nil {
		fmt.Printf("mod verify %s: name=%s proven_benign=%v pure=%v sig_valid=%v merkle_valid=%v zero_build_scripts=%v zero_ambient_init=%v\n",
			inFile, bundle.Name, verdict.ProvenBenign && verr == nil, verdict.Pure,
			verdict.SignatureValid, verdict.MerkleValid, verdict.ZeroBuildScripts, verdict.ZeroAmbientInit)
		for _, f := range verdict.Findings {
			fmt.Fprintf(os.Stderr, "  finding: %s\n", f)
		}
		if verr != nil {
			fmt.Fprintf(os.Stderr, "  error: %v\n", verr)
		}
	}

	if verr != nil || verdict == nil || !verdict.ProvenBenign {
		return 1, nil
	}
	return 0, nil
}
