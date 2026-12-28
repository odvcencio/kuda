// Package task implements KDT1 admission and durable task execution.
package taskwire

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

type Manifest struct {
	CodeDigest [32]byte
	Classes    []string
	Entries    []ir.TaskSpec
}

func Dictionary(classes []string) ([]string, error) {
	d := slices.Clone(classes)
	slices.Sort(d)
	d = slices.Compact(d)
	if len(d) > 64 {
		return nil, errors.New("KD8108: more than 64 capability classes")
	}
	return d, nil
}

func UsesMask(dict, uses []string) (uint64, error) {
	if len(dict) > 64 {
		return 0, errors.New("KD8108: capability dictionary overflow")
	}
	var mask uint64
	for _, u := range uses {
		i, ok := slices.BinarySearch(dict, u)
		if !ok {
			return 0, errors.New("unknown grant " + u)
		}
		mask |= 1 << i
	}
	return mask, nil
}

func CodeDigest(code []byte) [32]byte { return sha256.Sum256(code) }

// BuildManifest consumes the canonical, span-independent SHA-256 produced by lowering.
func BuildManifest(m *ir.Module) (Manifest, error) {
	var out Manifest
	d, err := hex.DecodeString(strings.TrimPrefix(m.CodeDigest, "sha256:"))
	if err != nil || len(d) != 32 {
		return out, errors.New("invalid KDT1 code digest")
	}
	copy(out.CodeDigest[:], d)
	out.Classes, err = Dictionary(m.UsesDict)
	if err != nil {
		return out, err
	}
	if !slices.Equal(out.Classes, m.UsesDict) {
		return out, errors.New("noncanonical dictionary")
	}
	for i, t := range m.Tasks {
		mask, e := UsesMask(out.Classes, t.Uses)
		if e != nil || mask != t.UsesMask || t.FnTableID != uint32(i+1) || t.EnvSize > MaxEnvLen || !Valid(t.Budget) {
			return Manifest{}, errors.New("invalid KDT1 entry")
		}
		out.Entries = append(out.Entries, *t)
	}
	return out, nil
}
