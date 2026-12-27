package ir

import "strings"

// CapVerbMask is a bitmask of the Plan 9 7-verb capability operations.
type CapVerbMask uint8

const (
	VerbOpen  CapVerbMask = 1 << iota
	VerbWalk
	VerbRead
	VerbWrite
	VerbCtl
	VerbStat
	VerbWatch
	VerbClunk
)

const (
	// GrantTableSize is the fixed runtime grant table capacity across all backends.
	GrantTableSize = 256
	// GrantMaxDepth is the maximum allowed delegation chain depth.
	GrantMaxDepth = 8
	// GrantScratchLimit is the max stack scratch bytes per capability operation.
	GrantScratchLimit = 128

	// Standardized Plan 9 capability grant errno values.
	GrantErrnoOK        int32 = 0
	GrantErrnoBadHandle int32 = 9  // EBADF: stale, revoked, or invalid grant handle
	GrantErrnoDenied    int32 = 13 // EACCES: denied verb, mode, path, or delegation widening
	GrantErrnoExhausted int32 = 28 // ENOSPC: 256-entry grant table exhausted
)

// ParseCapVerb maps a canonical capability verb name to its mask bit and minimum mode.
func ParseCapVerb(name string) (mask CapVerbMask, need CapMode, ok bool) {
	switch name {
	case "open":
		return VerbOpen, CapStat, true
	case "walk":
		return VerbWalk, CapStat, true
	case "read":
		return VerbRead, CapRO, true
	case "write":
		return VerbWrite, CapWO, true
	case "ctl":
		return VerbCtl, CapCtl, true
	case "stat":
		return VerbStat, CapStat, true
	case "watch":
		return VerbWatch, CapRO, true
	case "clunk":
		return VerbClunk, CapNone, true
	default:
		return 0, CapNone, false
	}
}

// String renders the canonical pipe-separated verb mask.
func (m CapVerbMask) String() string {
	var parts []string
	if m&VerbOpen != 0 {
		parts = append(parts, "open")
	}
	if m&VerbWalk != 0 {
		parts = append(parts, "walk")
	}
	if m&VerbRead != 0 {
		parts = append(parts, "read")
	}
	if m&VerbWrite != 0 {
		parts = append(parts, "write")
	}
	if m&VerbCtl != 0 {
		parts = append(parts, "ctl")
	}
	if m&VerbStat != 0 {
		parts = append(parts, "stat")
	}
	if m&VerbWatch != 0 {
		parts = append(parts, "watch")
	}
	if m&VerbClunk != 0 {
		parts = append(parts, "clunk")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "|")
}

// CapMethod describes one checked verb method on a `capability` interface.
type CapMethod struct {
	Verb     string      `json:"verb"`
	VerbMask CapVerbMask `json:"verb_mask"`
	Params   []Local     `json:"params,omitempty"`
	Ret      Type        `json:"ret"`
	Need     CapMode     `json:"need"`
	Pos      Pos         `json:"pos,omitempty"`
}

// CapInterface represents a typed Plan 9 capability interface declaration.
type CapInterface struct {
	Name    string      `json:"name"`
	Pub     bool        `json:"pub,omitempty"`
	Methods []CapMethod `json:"methods,omitempty"`
	Pos     Pos         `json:"pos,omitempty"`
}

// VerbMask returns the union of all verb bits declared by the interface.
func (ci *CapInterface) VerbMask() CapVerbMask {
	var mask CapVerbMask
	if ci == nil {
		return 0
	}
	for _, m := range ci.Methods {
		mask |= m.VerbMask
	}
	return mask
}

// MaxMode returns the strongest CapMode required by any method on ci.
func (ci *CapInterface) MaxMode() CapMode {
	mode := CapNone
	if ci == nil {
		return mode
	}
	for _, m := range ci.Methods {
		if m.Need > mode {
			mode = m.Need
		}
	}
	return mode
}

// CapBinding binds a (Schema, Entry, Interface) tuple to a concrete path, mode, and verb mask.
type CapBinding struct {
	ID        uint32      `json:"id"`
	Schema    string      `json:"schema"`
	Entry     string      `json:"entry"`
	Interface string      `json:"interface"`
	Path      string      `json:"path"`
	Mode      CapMode     `json:"mode"`
	VerbMask  CapVerbMask `json:"verb_mask"`
	Pos       Pos         `json:"pos,omitempty"`
}

// CapBindingByID looks up a registered capability binding by ID.
func (m *Module) CapBindingByID(id uint32) *CapBinding {
	if m == nil {
		return nil
	}
	for _, b := range m.CapBindings {
		if b != nil && b.ID == id {
			return b
		}
	}
	return nil
}

// CapInterfaceByName looks up a registered capability interface by name.
func (m *Module) CapInterfaceByName(name string) *CapInterface {
	if m == nil {
		return nil
	}
	for _, ci := range m.CapInterfaces {
		if ci != nil && ci.Name == name {
			return ci
		}
	}
	return nil
}

// GrantCanAttenuate checks whether child strictly narrows (or matches) parent authority.
func GrantCanAttenuate(parentPath string, parentMode CapMode, parentVerbs CapVerbMask,
	childPath string, childMode CapMode, childVerbs CapVerbMask) bool {
	if !CapPrefixSubsumes(parentPath, childPath) {
		return false
	}
	if !parentMode.Subsumes(childMode) {
		return false
	}
	if childVerbs&^parentVerbs != 0 {
		return false
	}
	return true
}

// CapAcquire acquires a new linear Grant<Schema,Interface> handle from BindingID.
type CapAcquire struct {
	BindingID uint32
	Ty        Type // ResultOf(GrantOf(schema, iface), nil)
}

func (e *CapAcquire) Type() Type { return e.Ty }

// CapInvoke invokes a validated capability verb on a borrowed or owned Grant handle.
type CapInvoke struct {
	Grant    Expr
	Verb     string
	VerbMask CapVerbMask
	Args     []Expr
	Ty       Type
}

func (e *CapInvoke) Type() Type { return e.Ty }

// CapDelegate derives a narrower independent linear child Grant from a parent Grant.
type CapDelegate struct {
	Grant     Expr
	BindingID uint32
	Ty        Type // ResultOf(GrantOf(schema, iface), nil)
}

func (e *CapDelegate) Type() Type { return e.Ty }

// CapRevoke invalidates a Grant handle and all its descendants (siblings unaffected).
type CapRevoke struct {
	Pos   Pos
	Grant Expr
}

func (s *CapRevoke) StmtPos() Pos { return s.Pos }

// CapClunk consumes a Grant handle (even if revoked) and releases backing resources once.
type CapClunk struct {
	Pos   Pos
	Grant Expr
}

func (s *CapClunk) StmtPos() Pos { return s.Pos }
