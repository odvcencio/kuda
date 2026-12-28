package taskwire

import (
	"errors"
	"slices"

	"github.com/odvcencio/kuda/ir"
)

type Tier uint8

const (
	Workspace Tier = iota + 1
	Hardened
	DedicatedVM
)

type CellSpec struct {
	Tier    Tier
	Grants  uint64
	Limits  ir.TaskBudget
	Mounts  []string
	Network bool
}

func (policy CellSpec) Admit(request CellSpec, e Envelope) error {
	denied := errors.New("cell policy denied")
	if request.Tier < Workspace || policy.Tier < request.Tier || policy.Tier > DedicatedVM || request.Grants&^policy.Grants != 0 || e.UsesMask&^request.Grants != 0 || request.Network && !policy.Network {
		return denied
	}
	for _, m := range request.Mounts {
		if !slices.Contains(policy.Mounts, m) {
			return denied
		}
	}
	if _, ok := Reserve(policy.Limits, request.Limits); !ok {
		return denied
	}
	if _, ok := Reserve(request.Limits, e.Budget); !ok {
		return denied
	}
	return nil
}
