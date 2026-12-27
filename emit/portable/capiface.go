package portable

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func moduleUsesGrants(mod *ir.Module) bool {
	if mod == nil {
		return false
	}
	return len(mod.CapBindings) > 0 || len(mod.CapInterfaces) > 0
}

func emitPortableGrantRuntime(b *strings.Builder, mod *ir.Module) {
	b.WriteString("type kdGrant struct { slot uint32; gen uint32 }\n")
	b.WriteString("type kdCapBinding struct { id uint32; path string; mode uint8; verbs uint8 }\n")
	b.WriteString("type kdGrantSlot struct { active, revoked, retired, ownsFid bool; depth, mode, verbs uint8; gen uint32; parentSlot int32; parentGen, bindingID, fid uint32; path string }\n")
	b.WriteString("var kdGrants [256]kdGrantSlot\n")
	b.WriteString("var kdGrantNextFid uint32 = 1\n")
	b.WriteString("var kdCapDispatch func(fid uint32, verb uint8, buf []byte) (int, int32)\n")
	b.WriteString("var kdCapClose func(fid uint32)\n")
	b.WriteString("var kdCapBindings = []kdCapBinding{\n")
	for _, bind := range mod.CapBindings {
		if bind == nil {
			continue
		}
		fmt.Fprintf(b, "\t{id: %d, path: %q, mode: %d, verbs: %d},\n", bind.ID, bind.Path, uint8(bind.Mode), uint8(bind.VerbMask))
	}
	b.WriteString("}\n")
	b.WriteString(`func kdGrantFindBinding(id uint32) (kdCapBinding, bool) {
	for _, b := range kdCapBindings {
		if b.id == id { return b, true }
	}
	return kdCapBinding{}, false
}
func kdGrantPrefixSubsumes(p, c string) bool {
	if p == "" { return len(c) > 0 && c[0] == '/' }
	if p == c { return true }
	return len(c) > len(p) && c[:len(p)] == p && (c[len(p)] == '/' || p[len(p)-1] == '/')
}
func kdGrantModeSubsumes(have, need uint8) bool {
	if need == 0 || have == need { return true }
	if have == 5 { return true }
	if have == 4 { return need >= 1 && need <= 4 }
	if have == 2 || have == 3 { return need == 1 }
	return false
}
func kdGrantValidate(h kdGrant) int32 {
	if h.slot >= 256 || h.gen == 0 { return 9 }
	s := &kdGrants[h.slot]
	if !s.active || s.retired || s.gen != h.gen || s.revoked { return 9 }
	ps, pg := s.parentSlot, s.parentGen
	for hops := 0; ps >= 0 && hops <= 8; hops++ {
		if ps >= 256 { return 9 }
		p := &kdGrants[ps]
		if !p.active || p.retired || p.gen != pg || p.revoked { return 9 }
		ps, pg = p.parentSlot, p.parentGen
	}
	return 0
}
func kdGrantAcquire(bindingID uint32) (kdGrant, int32) {
	bind, ok := kdGrantFindBinding(bindingID)
	if !ok { return kdGrant{}, 13 }
	for i := uint32(0); i < 256; i++ {
		if !kdGrants[i].active && !kdGrants[i].retired {
			ng := kdGrants[i].gen + 1
			if ng == 0 { kdGrants[i].retired = true; continue }
			fid := kdGrantNextFid
			kdGrantNextFid++
			kdGrants[i] = kdGrantSlot{active: true, ownsFid: true, mode: bind.mode, verbs: bind.verbs, gen: ng, parentSlot: -1, bindingID: bind.id, fid: fid, path: bind.path}
			return kdGrant{slot: i, gen: ng}, 0
		}
	}
	return kdGrant{}, 28
}
func kdGrantDelegate(parent kdGrant, bindingID uint32) (kdGrant, int32) {
	if e := kdGrantValidate(parent); e != 0 { return kdGrant{}, e }
	bind, ok := kdGrantFindBinding(bindingID)
	if !ok { return kdGrant{}, 13 }
	p := &kdGrants[parent.slot]
	if p.depth >= 8 { return kdGrant{}, 13 }
	if !kdGrantPrefixSubsumes(p.path, bind.path) || !kdGrantModeSubsumes(p.mode, bind.mode) || (bind.verbs&^p.verbs) != 0 { return kdGrant{}, 13 }
	for i := uint32(0); i < 256; i++ {
		if !kdGrants[i].active && !kdGrants[i].retired {
			ng := kdGrants[i].gen + 1
			if ng == 0 { kdGrants[i].retired = true; continue }
			kdGrants[i] = kdGrantSlot{active: true, depth: p.depth + 1, mode: bind.mode, verbs: bind.verbs, gen: ng, parentSlot: int32(parent.slot), parentGen: parent.gen, bindingID: bind.id, fid: p.fid, path: bind.path}
			return kdGrant{slot: i, gen: ng}, 0
		}
	}
	return kdGrant{}, 28
}
func kdGrantInvoke(h kdGrant, verbBit, needMode uint8, buf []byte) (uint64, int32) {
	if e := kdGrantValidate(h); e != 0 { return 0, e }
	s := &kdGrants[h.slot]
	if (s.verbs&verbBit) == 0 || !kdGrantModeSubsumes(s.mode, needMode) { return 0, 13 }
	if kdCapDispatch == nil { return 0, 13 }
	n, e := kdCapDispatch(s.fid, verbBit, buf)
	if e != 0 { return 0, e }
	return uint64(n), 0
}
func kdGrantRevoke(h kdGrant) {
	if h.slot >= 256 || h.gen == 0 { return }
	s := &kdGrants[h.slot]
	if !s.active || s.retired || s.gen != h.gen { return }
	s.revoked = true
	changed := true
	for changed {
		changed = false
		for i := range kdGrants {
			c := &kdGrants[i]
			if !c.active || c.revoked || c.parentSlot < 0 { continue }
			p := &kdGrants[c.parentSlot]
			if !p.active || p.gen != c.parentGen || p.revoked { c.revoked = true; changed = true }
		}
	}
}
func kdGrantClunk(h kdGrant) {
	if h.slot >= 256 || h.gen == 0 { return }
	s := &kdGrants[h.slot]
	if !s.active || s.gen != h.gen { return }
	s.active = false
	s.revoked = true
	if s.gen == 0xffffffff { s.retired = true }
	if s.ownsFid {
		for i := range kdGrants {
			c := &kdGrants[i]
			if c.active && c.parentSlot == int32(h.slot) && c.parentGen == h.gen { c.revoked = true }
		}
		if kdCapClose != nil { kdCapClose(s.fid) }
		s.ownsFid = false
	}
	s.parentSlot = -1
	s.parentGen = 0
}
`)
}
