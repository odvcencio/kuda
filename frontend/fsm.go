package frontend

import (
	"fmt"
	"strings"

	"github.com/odvcencio/kuda/ir"
)

// FSMEdge is one directed state transition `From -> To` declared by `@transition`.
type FSMEdge struct {
	From string
	To   string
	Pos  ir.Pos
}

// FSMSpec holds the validated state machine graph attached to an `@fsm` enum.
type FSMSpec struct {
	EnumName  string
	Initial   string
	Terminals []string
	AllowSelf bool
	Edges     []FSMEdge
	Pos       ir.Pos
}

// EncodeDeriveMeta serializes spec into the canonical `ir.EnumDef.Derives` entry:
// `fsm(initial=<S>;terminal=<T1,T2>;edges=<A->B,C->D>)`.
func (s *FSMSpec) EncodeDeriveMeta() string {
	edgeStrs := make([]string, len(s.Edges))
	for i, e := range s.Edges {
		edgeStrs[i] = e.From + "->" + e.To
	}
	return fmt.Sprintf("fsm(initial=%s;terminal=%s;edges=%s)",
		s.Initial,
		strings.Join(s.Terminals, ","),
		strings.Join(edgeStrs, ","),
	)
}

func hasFSMAttr(attrs []Attr) bool {
	for _, a := range attrs {
		if a.Name == "fsm" {
			return true
		}
	}
	return false
}

// registerFSMSigs parses, validates (KD2701/KD2702/KD2703), encodes canonical
// FSM graph metadata into `ir.EnumDef.Derives`, and registers the 5 typed
// synthesized FSM helper signatures for every `@fsm` enum declaration.
func (c *checker) registerFSMSigs() {
	for _, ed := range c.cf.File.Enums {
		if len(ed.TypeParams) > 0 {
			continue
		}
		hasFSM := hasFSMAttr(ed.Attrs)
		hasTrans := false
		for _, a := range ed.Attrs {
			if a.Name == "transition" {
				hasTrans = true
				break
			}
		}
		if !hasFSM && !hasTrans {
			continue
		}
		if !hasFSM && hasTrans {
			for _, a := range ed.Attrs {
				if a.Name == "transition" {
					c.errf(a.Pos, "KD2701", "add @fsm(initial = <State>) to the enum declaration",
						"@transition attribute on enum %s requires @fsm(initial = ...)", ed.Name)
					break
				}
			}
			continue
		}

		def := c.cf.Enums[ed.Name]
		if def == nil {
			continue
		}

		spec := c.parseAndValidateFSM(ed, def)
		if spec == nil {
			continue
		}
		if c.cf.FSMs == nil {
			c.cf.FSMs = make(map[string]*FSMSpec)
		}
		c.cf.FSMs[ed.Name] = spec
		def.Derives = append(def.Derives, spec.EncodeDeriveMeta())

		enTy := ir.EnumType(def.Name, def.Repr)
		registerSig := func(sig *FnSig) {
			if _, exists := c.cf.FnSigs[sig.Name]; !exists {
				c.cf.FnSigs[sig.Name] = sig
			}
		}
		registerSig(&FnSig{
			Name:    def.Name + "_initial",
			Pub:     def.Pub,
			Targets: ir.TargetAll,
			Ret:     enTy,
			Attrs:   []string{"fsm:" + def.Name},
			Pos:     def.Pos,
			EndPos:  def.Pos,
		})
		registerSig(&FnSig{
			Name:    def.Name + "_state_count",
			Pub:     def.Pub,
			Targets: ir.TargetAll,
			Ret:     ir.TyU32,
			Attrs:   []string{"fsm:" + def.Name},
			Pos:     def.Pos,
			EndPos:  def.Pos,
		})
		registerSig(&FnSig{
			Name:    def.Name + "_is_terminal",
			Pub:     def.Pub,
			Targets: ir.TargetAll,
			Params:  []ir.Local{{ID: 0, Name: "s", RawName: "s", Type: enTy, IsParam: true}},
			Ret:     ir.TyBool,
			Attrs:   []string{"fsm:" + def.Name},
			Pos:     def.Pos,
			EndPos:  def.Pos,
		})
		registerSig(&FnSig{
			Name:    def.Name + "_can_transition",
			Pub:     def.Pub,
			Targets: ir.TargetAll,
			Params: []ir.Local{
				{ID: 0, Name: "from", RawName: "from", Type: enTy, IsParam: true},
				{ID: 1, Name: "to", RawName: "to", Type: enTy, IsParam: true},
			},
			Ret:    ir.TyBool,
			Attrs:  []string{"fsm:" + def.Name},
			Pos:    def.Pos,
			EndPos: def.Pos,
		})
		registerSig(&FnSig{
			Name:    def.Name + "_transition",
			Pub:     def.Pub,
			Targets: ir.TargetAll,
			Params: []ir.Local{
				{ID: 0, Name: "from", RawName: "from", Type: enTy, IsParam: true},
				{ID: 1, Name: "to", RawName: "to", Type: enTy, IsParam: true},
			},
			Ret:    ir.ResultOf(enTy, nil),
			Attrs:  []string{"fsm:" + def.Name},
			Pos:    def.Pos,
			EndPos: def.Pos,
		})
	}
}

func (c *checker) parseAndValidateFSM(ed *EnumDecl, def *ir.EnumDef) *FSMSpec {
	spec := &FSMSpec{
		EnumName: ed.Name,
		Pos:      ed.Pos,
	}
	hasErr := false
	seenTerm := make(map[string]bool)
	seenEdge := make(map[string]bool)

	checkState := func(pos ir.Pos, name, ctx string) bool {
		if _, ok := def.ByName[name]; !ok {
			c.errf(pos, "KD2701", fmt.Sprintf("use one of the declared variants of enum %s", ed.Name),
				"unknown state %q in %s on @fsm enum %s", name, ctx, ed.Name)
			hasErr = true
			return false
		}
		return true
	}

	addTerm := func(pos ir.Pos, name string) {
		if !checkState(pos, name, "@fsm(terminal)") {
			return
		}
		if !seenTerm[name] {
			seenTerm[name] = true
			spec.Terminals = append(spec.Terminals, name)
		}
	}

	addEdge := func(pos ir.Pos, from, to string) {
		okFrom := checkState(pos, from, "@transition")
		okTo := checkState(pos, to, "@transition")
		if !okFrom || !okTo {
			return
		}
		key := from + "->" + to
		if !seenEdge[key] {
			seenEdge[key] = true
			spec.Edges = append(spec.Edges, FSMEdge{From: from, To: to, Pos: pos})
		}
	}

	for _, attr := range ed.Attrs {
		switch attr.Name {
		case "fsm":
			for _, arg := range attr.Args {
				switch arg.Key {
				case "initial":
					val := strings.TrimSpace(arg.Value)
					if val == "" {
						c.errf(arg.Pos, "KD2701", "set initial = <StateName>",
							"empty @fsm initial state on enum %s", ed.Name)
						hasErr = true
						continue
					}
					if spec.Initial != "" {
						c.errf(arg.Pos, "KD2701", "specify initial only once per @fsm enum",
							"duplicate @fsm initial state %q on enum %s", val, ed.Name)
						hasErr = true
						continue
					}
					if checkState(arg.Pos, val, "@fsm(initial)") {
						spec.Initial = val
					}
				case "terminal":
					names := splitFSMStateList(arg.Value)
					if len(names) == 0 {
						c.errf(arg.Pos, "KD2701", "use terminal = Done or terminal = \"Committed | Aborted\"",
							"empty @fsm terminal list on enum %s", ed.Name)
						hasErr = true
						continue
					}
					for _, name := range names {
						addTerm(arg.Pos, name)
					}
				case "allow_self":
					switch strings.ToLower(strings.TrimSpace(arg.Value)) {
					case "true":
						spec.AllowSelf = true
					case "false":
						spec.AllowSelf = false
					default:
						c.errf(arg.Pos, "KD2701", "use allow_self = true or allow_self = false",
							"invalid @fsm allow_self value %q on enum %s", arg.Value, ed.Name)
						hasErr = true
					}
				default:
					c.errf(arg.Pos, "KD2701", "supported @fsm keys: initial, terminal, allow_self",
						"invalid @fsm argument %q on enum %s", arg.Key+arg.Value, ed.Name)
					hasErr = true
				}
			}
		case "transition":
			if len(attr.Args) == 0 {
				c.errf(attr.Pos, "KD2701", "provide edges such as @transition(\"Idle -> Preparing\")",
					"empty @transition attribute on @fsm enum %s", ed.Name)
				hasErr = true
				continue
			}
			for _, arg := range attr.Args {
				if arg.Key != "" || !arg.IsStr {
					c.errf(arg.Pos, "KD2701", "quote edge expressions such as @transition(\"Idle -> Preparing | Aborted\")",
						"malformed @transition argument %q on @fsm enum %s", arg.Value, ed.Name)
					hasErr = true
					continue
				}
				fromList, toList, ok := parseFSMTransitionExpr(arg.Value)
				if !ok {
					c.errf(arg.Pos, "KD2701", "use \"From -> To\" or \"From -> To1 | To2\"",
						"malformed @transition edge %q on @fsm enum %s", arg.Value, ed.Name)
					hasErr = true
					continue
				}
				for _, from := range fromList {
					for _, to := range toList {
						addEdge(arg.Pos, from, to)
					}
				}
			}
		}
	}

	if spec.Initial == "" {
		c.errf(ed.Pos, "KD2701", "add initial = <State> inside @fsm(...)",
			"@fsm enum %s is missing an initial state", ed.Name)
		hasErr = true
	}
	if hasErr {
		return nil
	}

	if spec.AllowSelf {
		for _, v := range def.Variants {
			addEdge(ed.Pos, v.Name, v.Name)
		}
	}

	// Build adjacency map for static reachability & sink checking.
	adj := make(map[string][]string, len(def.Variants))
	outDeg := make(map[string]int, len(def.Variants))
	for _, e := range spec.Edges {
		adj[e.From] = append(adj[e.From], e.To)
		outDeg[e.From]++
	}

	// KD2702: BFS reachability from initial state.
	visited := map[string]bool{spec.Initial: true}
	queue := []string{spec.Initial}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !visited[nxt] {
				visited[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	for _, v := range def.Variants {
		if !visited[v.Name] {
			c.errf(ed.Pos, "KD2702",
				fmt.Sprintf("add a @transition path reaching %s from %s or remove the dead variant", v.Name, spec.Initial),
				"unreachable @fsm state %s::%s from initial state %s", ed.Name, v.Name, spec.Initial)
		}
	}

	// KD2703: Non-terminal sink / dead-end state check.
	for _, v := range def.Variants {
		if !seenTerm[v.Name] && outDeg[v.Name] == 0 {
			c.errf(ed.Pos, "KD2703",
				fmt.Sprintf("add an outgoing @transition from %s or mark %s in terminal = \"...\"", v.Name, v.Name),
				"dead-end non-terminal @fsm state %s::%s has 0 outgoing transitions", ed.Name, v.Name)
		}
	}

	return spec
}

func splitFSMStateList(raw string) []string {
	norm := strings.ReplaceAll(raw, ",", "|")
	var out []string
	for _, part := range strings.Split(norm, "|") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseFSMTransitionExpr(raw string) (froms, tos []string, ok bool) {
	parts := strings.Split(raw, "->")
	if len(parts) != 2 {
		return nil, nil, false
	}
	froms = splitFSMStateList(parts[0])
	tos = splitFSMStateList(parts[1])
	if len(froms) == 0 || len(tos) == 0 {
		return nil, nil, false
	}
	return froms, tos, true
}

// synthesizeFSMFuncs lowers the 5 typed zero-alloc FSM helper functions for
// every validated `@fsm` enum in l.cf.FSMs.
func (l *lowerer) synthesizeFSMFuncs() {
	if len(l.cf.FSMs) == 0 {
		return
	}
	existing := make(map[string]bool, len(l.mod.Funcs))
	for _, fn := range l.mod.Funcs {
		existing[fn.Name] = true
	}
	addFn := func(fn *ir.Func) {
		if fn == nil || existing[fn.Name] {
			return
		}
		existing[fn.Name] = true
		fn.SigDigest = computeFuncSigDigest(fn)
		fn.BodyDigest = computeFuncBodyDigest(fn)
		l.mod.Funcs = append(l.mod.Funcs, fn)
	}

	for _, ed := range l.cf.EnumOrder {
		spec := l.cf.FSMs[ed.Name]
		if spec == nil {
			continue
		}
		enTy := ir.EnumType(ed.Name, ed.Repr)
		initV := ed.ByName[spec.Initial]

		// 1. <E>_initial() -> <E>
		addFn(&ir.Func{
			Name:    ed.Name + "_initial",
			Pub:     ed.Pub,
			Targets: ir.TargetAll,
			Pos:     ed.Pos,
			EndPos:  ed.Pos,
			Ret:     enTy,
			Attrs:   []string{"fsm:" + ed.Name},
			Body: []ir.Stmt{
				&ir.Return{
					Pos: ed.Pos,
					Val: &ir.MakeEnum{
						EnumName: ed.Name,
						Variant:  initV.Name,
						Tag:      initV.Discriminant,
						Ty:       enTy,
					},
				},
			},
		})

		// 2. <E>_state_count() -> u32
		addFn(&ir.Func{
			Name:    ed.Name + "_state_count",
			Pub:     ed.Pub,
			Targets: ir.TargetAll,
			Pos:     ed.Pos,
			EndPos:  ed.Pos,
			Ret:     ir.TyU32,
			Attrs:   []string{"fsm:" + ed.Name},
			Body: []ir.Stmt{
				&ir.Return{
					Pos: ed.Pos,
					Val: &ir.ConstInt{Ty: ir.TyU32, Val: uint64(len(ed.Variants))},
				},
			},
		})

		// 3. <E>_is_terminal(s: <E>) -> bool
		var termScrut ir.Expr = &ir.LocalGet{LocalID: 0, Ty: enTy}
		if ed.HasPayload {
			termScrut = &ir.TagOf{Val: termScrut, Ty: ir.Type{Kind: ed.Repr}}
		}
		var termTags []int64
		for _, tn := range spec.Terminals {
			if tv, ok := ed.ByName[tn]; ok {
				termTags = append(termTags, tv.Discriminant)
			}
		}
		var termBody []ir.Stmt
		if len(termTags) == 0 {
			termBody = []ir.Stmt{&ir.Return{Pos: ed.Pos, Val: &ir.ConstBool{Val: false}}}
		} else {
			termBody = []ir.Stmt{
				&ir.Switch{
					Pos:       ed.Pos,
					Scrutinee: termScrut,
					Cases: []ir.SwitchCase{
						{
							TagValues: termTags,
							Body:      []ir.Stmt{&ir.Return{Pos: ed.Pos, Val: &ir.ConstBool{Val: true}}},
						},
					},
					Default: []ir.Stmt{&ir.Return{Pos: ed.Pos, Val: &ir.ConstBool{Val: false}}},
				},
			}
		}
		addFn(&ir.Func{
			Name:    ed.Name + "_is_terminal",
			Pub:     ed.Pub,
			Targets: ir.TargetAll,
			Pos:     ed.Pos,
			EndPos:  ed.Pos,
			Params:  []ir.Local{{ID: 0, Name: "s", RawName: "s", Type: enTy, IsParam: true}},
			Ret:     ir.TyBool,
			Attrs:   []string{"fsm:" + ed.Name},
			Body:    termBody,
		})

		// 4. <E>_can_transition(from: <E>, to: <E>) -> bool
		var fromScrut ir.Expr = &ir.LocalGet{LocalID: 0, Ty: enTy}
		var toScrut ir.Expr = &ir.LocalGet{LocalID: 1, Ty: enTy}
		if ed.HasPayload {
			fromScrut = &ir.TagOf{Val: fromScrut, Ty: ir.Type{Kind: ed.Repr}}
			toScrut = &ir.TagOf{Val: toScrut, Ty: ir.Type{Kind: ed.Repr}}
		}
		edgeTargets := make(map[string][]int64)
		var fromOrder []string
		for _, e := range spec.Edges {
			if _, seen := edgeTargets[e.From]; !seen {
				fromOrder = append(fromOrder, e.From)
			}
			if tv, ok := ed.ByName[e.To]; ok {
				edgeTargets[e.From] = append(edgeTargets[e.From], tv.Discriminant)
			}
		}
		canSw := &ir.Switch{
			Pos:       ed.Pos,
			Scrutinee: fromScrut,
			Default:   []ir.Stmt{&ir.Return{Pos: ed.Pos, Val: &ir.ConstBool{Val: false}}},
		}
		for _, fnName := range fromOrder {
			fv, ok := ed.ByName[fnName]
			if !ok {
				continue
			}
			tos := edgeTargets[fnName]
			canSw.Cases = append(canSw.Cases, ir.SwitchCase{
				TagValues: []int64{fv.Discriminant},
				Body: []ir.Stmt{
					&ir.Switch{
						Pos:       ed.Pos,
						Scrutinee: toScrut,
						Cases: []ir.SwitchCase{
							{
								TagValues: tos,
								Body:      []ir.Stmt{&ir.Return{Pos: ed.Pos, Val: &ir.ConstBool{Val: true}}},
							},
						},
						Default: []ir.Stmt{&ir.Return{Pos: ed.Pos, Val: &ir.ConstBool{Val: false}}},
					},
				},
			})
		}
		addFn(&ir.Func{
			Name:    ed.Name + "_can_transition",
			Pub:     ed.Pub,
			Targets: ir.TargetAll,
			Pos:     ed.Pos,
			EndPos:  ed.Pos,
			Params: []ir.Local{
				{ID: 0, Name: "from", RawName: "from", Type: enTy, IsParam: true},
				{ID: 1, Name: "to", RawName: "to", Type: enTy, IsParam: true},
			},
			Ret:   ir.TyBool,
			Attrs: []string{"fsm:" + ed.Name},
			Body:  []ir.Stmt{canSw},
		})

		// 5. <E>_transition(from: <E>, to: <E>) -> !<E>
		addFn(&ir.Func{
			Name:    ed.Name + "_transition",
			Pub:     ed.Pub,
			Targets: ir.TargetAll,
			Pos:     ed.Pos,
			EndPos:  ed.Pos,
			Params: []ir.Local{
				{ID: 0, Name: "from", RawName: "from", Type: enTy, IsParam: true},
				{ID: 1, Name: "to", RawName: "to", Type: enTy, IsParam: true},
			},
			Ret:   ir.ResultOf(enTy, nil),
			Attrs: []string{"fsm:" + ed.Name},
			Body: []ir.Stmt{
				&ir.If{
					Pos: ed.Pos,
					Cond: &ir.Call{
						FuncName: ed.Name + "_can_transition",
						Args: []ir.Expr{
							&ir.LocalGet{LocalID: 0, Ty: enTy},
							&ir.LocalGet{LocalID: 1, Ty: enTy},
						},
						Ty: ir.TyBool,
					},
					Then: []ir.Stmt{
						&ir.Return{Pos: ed.Pos, Val: &ir.LocalGet{LocalID: 1, Ty: enTy}},
					},
				},
				&ir.Fail{Pos: ed.Pos, Val: &ir.ConstInt{Ty: ir.TyI32, Val: 1}},
			},
		})
	}
}

// ── Typestate Linear Handles backed by @fsm Enums (KD3103 / KD3104) ───────────

func (s *FSMSpec) isTerminal(state string) bool {
	for _, t := range s.Terminals {
		if t == state {
			return true
		}
	}
	return false
}

func (s *FSMSpec) canTransition(from, to string) bool {
	if s.AllowSelf && from == to {
		return true
	}
	for _, e := range s.Edges {
		if e.From == from && e.To == to {
			return true
		}
	}
	return false
}

type typestateTypeInfo struct {
	structName    string
	fsmEnum       string
	stateParamIdx int // -1 when configured via @typestate(Enum)
}

func collectFSMSpecsFromAST(file *File) map[string]*FSMSpec {
	specs := make(map[string]*FSMSpec)
	for _, ed := range file.Enums {
		if !hasFSMAttr(ed.Attrs) {
			continue
		}
		validVariant := make(map[string]bool, len(ed.Variants))
		for _, v := range ed.Variants {
			validVariant[v.Name] = true
		}
		spec := &FSMSpec{EnumName: ed.Name, Pos: ed.Pos}
		for _, attr := range ed.Attrs {
			switch attr.Name {
			case "fsm":
				for _, arg := range attr.Args {
					switch arg.Key {
					case "initial":
						val := strings.TrimSpace(arg.Value)
						if validVariant[val] && spec.Initial == "" {
							spec.Initial = val
						}
					case "terminal":
						for _, nm := range splitFSMStateList(arg.Value) {
							if validVariant[nm] {
								spec.Terminals = append(spec.Terminals, nm)
							}
						}
					case "allow_self":
						spec.AllowSelf = strings.EqualFold(strings.TrimSpace(arg.Value), "true")
					}
				}
			case "transition":
				for _, arg := range attr.Args {
					if !arg.IsStr {
						continue
					}
					froms, tos, ok := parseFSMTransitionExpr(arg.Value)
					if !ok {
						continue
					}
					for _, from := range froms {
						for _, to := range tos {
							if validVariant[from] && validVariant[to] {
								spec.Edges = append(spec.Edges, FSMEdge{From: from, To: to, Pos: arg.Pos})
							}
						}
					}
				}
			}
		}
		if spec.Initial != "" {
			specs[ed.Name] = spec
		}
	}
	return specs
}

func collectTypestateTypes(file *File, linearTypes map[string]bool, fsmSpecs map[string]*FSMSpec) map[string]*typestateTypeInfo {
	out := make(map[string]*typestateTypeInfo)
	for _, sd := range file.Structs {
		if !linearTypes[sd.Name] {
			continue
		}
		// Form 1: @typestate(FSMEnum) on linear struct.
		for _, attr := range sd.Attrs {
			if attr.Name == "typestate" && len(attr.Args) > 0 {
				enumName := strings.TrimSpace(attr.Args[0].Value)
				if _, ok := fsmSpecs[enumName]; ok {
					out[sd.Name] = &typestateTypeInfo{
						structName:    sd.Name,
						fsmEnum:       enumName,
						stateParamIdx: -1,
					}
				}
			}
		}
		// Form 2: linear struct Conn<S: FSMEnum>.
		if _, exists := out[sd.Name]; !exists {
			for i, tp := range sd.TypeParamSpecs {
				for _, b := range tp.Bounds {
					if _, ok := fsmSpecs[b]; ok {
						out[sd.Name] = &typestateTypeInfo{
							structName:    sd.Name,
							fsmEnum:       b,
							stateParamIdx: i,
						}
						break
					}
				}
				if _, exists = out[sd.Name]; exists {
					break
				}
			}
		}
	}
	return out
}

func extractTransitionAttr(attrs []Attr) (from, to string, ok bool) {
	var hasFrom, hasTo bool
	for _, attr := range attrs {
		switch attr.Name {
		case "transition":
			if len(attr.Args) > 0 && attr.Args[0].IsStr {
				froms, tos, parsed := parseFSMTransitionExpr(attr.Args[0].Value)
				if parsed && len(froms) == 1 && len(tos) == 1 {
					return froms[0], tos[0], true
				}
			}
		case "from":
			if len(attr.Args) > 0 {
				from = strings.TrimSpace(attr.Args[0].Value)
				hasFrom = from != ""
			}
		case "to":
			if len(attr.Args) > 0 {
				to = strings.TrimSpace(attr.Args[0].Value)
				hasTo = to != ""
			}
		}
	}
	return from, to, hasFrom && hasTo
}

func (e *linearEnv) checkCallTransition(ex Expr) {
	call, ok := ex.(*CallExpr)
	if !ok {
		return
	}
	var sig *FnDecl
	var targetBinding *linearBinding

	if fe, isField := call.Callee.(*FieldExpr); isField {
		if recvID, isID := fe.Target.(*IdentExpr); isID {
			targetBinding = e.lookup(recvID.Name)
			if targetBinding != nil {
				sig = e.fnSigs[targetBinding.typeName+"__"+fe.Field]
			}
		}
	} else {
		nm := exprCalleeName(call.Callee)
		if nm != "" {
			sig = e.fnSigs[strings.ReplaceAll(nm, "::", "__")]
			if sig == nil {
				sig = e.fnSigs[nm]
			}
		}
		if len(call.Args) > 0 {
			if argID, isID := call.Args[0].(*IdentExpr); isID {
				targetBinding = e.lookup(argID.Name)
			}
		}
	}

	if targetBinding == nil || targetBinding.tsEnum == "" {
		return
	}
	spec := e.fsmSpecs[targetBinding.tsEnum]
	if spec == nil {
		return
	}

	// Determine target state from @transition/@from+@to attrs or return generic arg Conn<State>.
	toState := ""
	if sig != nil {
		if attrFrom, attrTo, hasAttr := extractTransitionAttr(sig.Attrs); hasAttr {
			if targetBinding.tsState != "" && targetBinding.tsState != attrFrom {
				e.errf(call.Pos, "KD3103",
					fmt.Sprintf("call a transition valid from state %s::%s", targetBinding.tsEnum, targetBinding.tsState),
					"illegal typestate transition on %q: expected state %s::%s, handle is in %s::%s",
					targetBinding.name, targetBinding.tsEnum, attrFrom, targetBinding.tsEnum, targetBinding.tsState)
				return
			}
			toState = attrTo
		}
		if toState == "" && sig.RetType != nil {
			rt, _ := baseTypeName(sig.RetType)
			if rt == targetBinding.typeName {
				_, retState := e.initialTypestate(rt, sig.RetType)
				toState = retState
			}
		}
	}

	if toState != "" && targetBinding.tsState != "" && !spec.canTransition(targetBinding.tsState, toState) {
		e.errf(call.Pos, "KD3103",
			fmt.Sprintf("follow a declared @transition edge on @fsm enum %s", targetBinding.tsEnum),
			"illegal typestate transition %s::%s -> %s::%s on handle %q",
			targetBinding.tsEnum, targetBinding.tsState, targetBinding.tsEnum, toState, targetBinding.name)
	}
}
