package frontend

import (
	"strings"

	"github.com/odvcencio/kuda/ir"
)

func capMountPath(cd *ir.CapDecl) string {
	mp := strings.TrimSpace(cd.MountPath)
	if mp == "" {
		return "/" + strings.ToLower(sanitizeIdent(cd.Name))
	}
	if !strings.HasPrefix(mp, "/") {
		mp = "/" + mp
	}
	if len(mp) > 1 {
		mp = strings.TrimSuffix(mp, "/")
	}
	return mp
}

func joinCapPath(mount, entry string) string {
	m := strings.TrimSuffix(mount, "/")
	e := strings.TrimPrefix(strings.TrimSpace(entry), "/")
	if m == "" {
		return "/" + e
	}
	if e == "" {
		return m
	}
	return m + "/" + e
}

// registerCapSynthDecls synthesizes typed path constants (`Name_MOUNT`,
// `Name_<entry>_PATH`) and capability-annotated typed opener helpers
// (`Name_open_<entry>() -> Fid uses /path/<entry>:<mode>`) for every `cap`
// schema declaration. Opener helpers stay Pub=false so target DCE drops
// unused helpers while callers are strictly checked by the Plan 9 `uses` lattice.
func (c *checker) registerCapSynthDecls() {
	for _, cd := range c.cf.CapOrder {
		if cd == nil || cd.Name == "" {
			continue
		}
		mount := capMountPath(cd)
		mountConst := cd.Name + "_MOUNT"
		if _, exists := c.cf.Consts[mountConst]; !exists {
			def := &ir.ConstDef{
				Name:     mountConst,
				Pub:      cd.Pub,
				Type:     ir.TyStr,
				ValStr:   mount,
				ValBytes: []byte(mount),
				Pos:      cd.Pos,
			}
			c.cf.Consts[mountConst] = def
			c.cf.ConstOrder = append(c.cf.ConstOrder, def)
		}

		for _, ent := range cd.Entries {
			if strings.TrimSpace(ent.Name) == "" {
				continue
			}
			entIdent := sanitizeIdent(ent.Name)
			fullPath := joinCapPath(mount, ent.Name)

			pathConst := cd.Name + "_" + entIdent + "_PATH"
			if _, exists := c.cf.Consts[pathConst]; !exists {
				def := &ir.ConstDef{
					Name:     pathConst,
					Pub:      cd.Pub,
					Type:     ir.TyStr,
					ValStr:   fullPath,
					ValBytes: []byte(fullPath),
					Pos:      cd.Pos,
				}
				c.cf.Consts[pathConst] = def
				c.cf.ConstOrder = append(c.cf.ConstOrder, def)
			}

			openerName := cd.Name + "_open_" + entIdent
			if _, exists := c.cf.FnSigs[openerName]; !exists {
				c.cf.FnSigs[openerName] = &FnSig{
					Name:    openerName,
					Targets: ir.TargetAll,
					Ret:     ir.TyFid,
					Uses: []ir.UsesRow{
						{Path: fullPath, Mode: ent.Mode, Pos: cd.Pos},
					},
					Attrs:  []string{"cap_synth:" + cd.Name},
					Pos:    cd.Pos,
					EndPos: cd.Pos,
				}
			}
		}
	}
}

// synthesizeCapFuncs lowers executable MIR opener helpers for every `cap`
// schema entry: `fn <Name>_open_<entry>() -> Fid uses <path>:<mode>`.
func (l *lowerer) synthesizeCapFuncs() {
	existing := make(map[string]bool, len(l.mod.Funcs))
	for _, fn := range l.mod.Funcs {
		existing[fn.Name] = true
	}

	for _, cd := range l.cf.CapOrder {
		if cd == nil || cd.Name == "" {
			continue
		}
		mount := capMountPath(cd)
		for _, ent := range cd.Entries {
			if strings.TrimSpace(ent.Name) == "" {
				continue
			}
			entIdent := sanitizeIdent(ent.Name)
			openerName := cd.Name + "_open_" + entIdent
			if existing[openerName] {
				continue
			}
			existing[openerName] = true
			fullPath := joinCapPath(mount, ent.Name)
			off := l.mod.AddData([]byte(fullPath))
			fn := &ir.Func{
				Name:    openerName,
				Targets: ir.TargetAll,
				Pos:     cd.Pos,
				EndPos:  cd.Pos,
				Ret:     ir.TyFid,
				Uses: []ir.UsesRow{
					{Path: fullPath, Mode: ent.Mode, Pos: cd.Pos},
				},
				Attrs: []string{"cap_synth:" + cd.Name},
				Body: []ir.Stmt{
					&ir.Return{
						Pos: cd.Pos,
						Val: &ir.Call{
							FuncName: "plan9::open",
							IsExtern: true,
							Args: []ir.Expr{
								&ir.ConstStr{Val: fullPath, DataOff: off},
								&ir.ConstInt{Ty: ir.TyU32, Val: uint64(ent.Mode)},
							},
							Ty: ir.TyFid,
						},
					},
				},
			}
			fn.SigDigest = computeFuncSigDigest(fn)
			fn.BodyDigest = computeFuncBodyDigest(fn)
			l.mod.Funcs = append(l.mod.Funcs, fn)
		}
	}
}
