// Package check implements Kuda's gotreesitter/overlay-backed two-level
// Merkle (SigDigest vs BodyDigest) incremental type/capability checker and
// reverse-DAG affected-test selector.
package check

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/internal/embedded"
	"github.com/odvcencio/kuda/ir"
)

type DeclKind string

const (
	KindStruct DeclKind = "struct"
	KindEnum   DeclKind = "enum"
	KindTrait  DeclKind = "trait"
	KindImpl   DeclKind = "impl"
	KindCap        DeclKind = "cap"
	KindCapability DeclKind = "capability"
	KindConst  DeclKind = "const"
	KindGlobal DeclKind = "var"
	KindAlias  DeclKind = "type"
	KindExtern DeclKind = "extern"
	KindFn     DeclKind = "fn"
	KindTest   DeclKind = "test"
	KindVerify DeclKind = "verify"
)

type MemberDef struct {
	Name, Type string
	Mutable    bool
	// PayloadNames is set only for record variants, in declaration order.
	PayloadNames []string
	Bits         uint32
	Byte         uint32
	Line, Col    int
}

type ExprKind uint8

const (
	ExprInt ExprKind = iota
	ExprFloat
	ExprUnit
	ExprBool
	ExprStr
	ExprBytes
	ExprNull
	ExprIdent
	ExprScopedIdent
	ExprStructLit
	ExprCall
	ExprField
	ExprIndex
	ExprSlice
	ExprCast
	ExprTry
	ExprUnary
	ExprBinary
	ExprIf
	ExprMatch
	ExprBlock
	ExprTuple
)

type FieldInitHIR struct {
	Name      string
	Value     *ExprHIR
	Line, Col int
}

type MatchArmHIR struct {
	Wildcard            bool
	Enum, Variant, Bind string
	Binds               []string
	Guard, Value        *ExprHIR
	Body                []*StmtHIR
	Line, Col           int
}

type ExprHIR struct {
	Kind               ExprKind
	Text, Scope, Name  string
	Op, CastType       string
	Left, Right, Extra *ExprHIR
	Args               []*ExprHIR
	Fields             []FieldInitHIR
	Then, Else         []*StmtHIR
	Arms               []MatchArmHIR
	StartB, EndB       uint32
	Line, Col          int
}

type StmtKind uint8

const (
	StmtLet StmtKind = iota
	StmtAssign
	StmtReturn
	StmtFail
	StmtDefer
	StmtArena
	StmtRfork
	StmtMount
	StmtBind
	StmtWhile
	StmtFor
	StmtGuard
	StmtBreak
	StmtContinue
	StmtAlt
	StmtPar
	StmtExpr
)

type StmtHIR struct {
	Kind                      StmtKind
	Mutable                   bool
	IsPar                     bool
	Name, IndexName, Type, Op string
	Expr, Target              *ExprHIR
	Body, Else                []*StmtHIR
	StartB                    uint32
	Line, Col                 int
}

type CallRef struct{ Scope, Name string }

type ImportSpec struct {
	RawPath       string
	Pkg           string
	Alias         string
	ExplicitAlias bool
	Items         []string
	Line, Col     int
}

type DeclHIR struct {
	ID, File, Package, Name           string
	Kind                              DeclKind
	Pub                               bool
	WireSize                          uint32
	HasWireSize                       bool
	HasBitfields                      bool
	HasFSM                            bool
	IsLinear                          bool
	TraitName                         string
	TargetType                        string
	Methods                           []*DeclHIR
	Attrs                             []string
	Derives                           []string
	TypeParams                        []string
	ConstParams                       []MemberDef
	StartByte, EndByte                uint32
	NameByte, NameEndB                uint32
	StartLine, EndLine                int
	NameLine, NameCol                 int
	Fields, Variants, Params          []MemberDef
	Receiver                          *MemberDef
	ExplicitRet, InferredRet          string
	HasExplicitUses                   bool
	DeclaredUses, DirectUses, EffUses []ir.UsesRow
	ConstExpr                         *ExprHIR
	Body                              []*StmtHIR
	TailExpr                          *ExprHIR
	RawCalls                          []CallRef
	RawTypes                          []string
	SigDigest, BodyDigest             [32]byte
}

func (d *DeclHIR) SigHex() string  { return hex.EncodeToString(d.SigDigest[:8]) }
func (d *DeclHIR) BodyHex() string { return hex.EncodeToString(d.BodyDigest[:8]) }

func (d *DeclHIR) UsesStrings() []string {
	if len(d.EffUses) == 0 {
		return nil
	}
	out := make([]string, len(d.EffUses))
	for i, u := range d.EffUses {
		out[i] = u.String()
	}
	return out
}

func (d *DeclHIR) ReceiverBaseType() string {
	if d == nil || d.Receiver == nil {
		return ""
	}
	t := strings.TrimSpace(d.Receiver.Type)
	for _, pfx := range []string{"&mut ", "&", "*mut ", "*"} {
		t = strings.TrimSpace(strings.TrimPrefix(t, pfx))
	}
	base, _ := splitGenericType(t)
	return base
}

func (d *DeclHIR) ExportName() string {
	if base := d.ReceiverBaseType(); base != "" {
		return base + "." + d.Name
	}
	return d.Name
}

func (d *DeclHIR) FormatSignature() string {
	lin := ""
	if d.IsLinear {
		lin = "linear "
	}
	tp := ""
	if len(d.TypeParams) > 0 {
		tp = "<" + strings.Join(d.TypeParams, ", ") + ">"
	}
	switch d.Kind {
	case KindStruct:
		ps := make([]string, len(d.Fields))
		for i, f := range d.Fields {
			ps[i] = f.Name + ": " + f.Type
		}
		return lin + "struct " + d.Name + tp + " { " + strings.Join(ps, ", ") + " }"
	case KindEnum:
		ps := make([]string, len(d.Variants))
		for i, v := range d.Variants {
			if v.Type != "" {
				ps[i] = v.Name + "(" + v.Type + ")"
			} else {
				ps[i] = v.Name
			}
		}
		return lin + "enum " + d.Name + tp + " { " + strings.Join(ps, ", ") + " }"
	case KindTrait:
		return "trait " + d.Name + tp
	case KindImpl:
		if d.TargetType != "" && d.TargetType != d.TraitName {
			return "impl" + tp + " " + d.TraitName + " for " + d.TargetType
		}
		return "impl" + tp + " " + d.TraitName
	case KindCap:
		return "cap " + d.Name
	case KindCapability:
		return "capability " + d.Name
	case KindConst, KindGlobal, KindAlias:
		if d.ExplicitRet != "" {
			return string(d.Kind) + " " + d.Name + tp + ": " + d.ExplicitRet
		}
		return string(d.Kind) + " " + d.Name + tp
	case KindTest, KindVerify:
		s := string(d.Kind) + " " + d.Name
		if us := d.UsesStrings(); len(us) > 0 {
			s += " uses " + strings.Join(us, ", ")
		}
		return s
	default:
		ps := make([]string, len(d.Params))
		for i, p := range d.Params {
			ps[i] = p.Name + ": " + p.Type
		}
		ret := d.ExplicitRet
		if ret == "" {
			ret = d.InferredRet
		}
		if ret == "" {
			ret = "void"
		}
		kw := "func "
		if d.Kind == KindExtern {
			kw = "extern func "
		}
		recv := ""
		if d.Receiver != nil {
			recv = "(" + d.Receiver.Name + ": " + d.Receiver.Type + ") "
		}
		s := kw + recv + d.Name + tp + "(" + strings.Join(ps, ", ") + ") -> " + ret
		if us := d.UsesStrings(); len(us) > 0 {
			s += " uses " + strings.Join(us, ", ")
		}
		return s
	}
}

func (d *DeclHIR) RecomputeSigDigest() {
	h := sha256.New()
	for _, mode := range []string{"fastmath", "deterministic"} {
		if declHasAttr(d, mode) {
			_, _ = io.WriteString(h, mode+"\x00")
		}
	}
	_, _ = io.WriteString(h, string(d.Kind)+"\x00"+d.Package+"."+d.Name+"\x00")
	if d.Pub {
		_, _ = io.WriteString(h, "pub\x00")
	}
	if len(d.TypeParams) > 0 {
		_, _ = io.WriteString(h, "tp:"+strings.Join(d.TypeParams, ",")+"\x00")
	}
	if len(d.Derives) > 0 {
		_, _ = io.WriteString(h, "drv:"+strings.Join(d.Derives, ",")+"\x00")
	}
	if d.HasFSM {
		_, _ = io.WriteString(h, "fsm\x00")
	}
	if d.HasWireSize {
		_, _ = io.WriteString(h, "wire:"+strconv.FormatUint(uint64(d.WireSize), 10)+"\x00")
	}
	if d.Receiver != nil {
		_, _ = io.WriteString(h, "recv:"+d.Receiver.Type+"\x00")
	}
	switch d.Kind {
	case KindStruct, KindCap:
		for _, f := range d.Fields {
			_, _ = io.WriteString(h, f.Name+":"+f.Type+";")
		}
	case KindEnum:
		for _, v := range d.Variants {
			_, _ = io.WriteString(h, v.Name+"("+v.Type+"){"+strings.Join(v.PayloadNames, ",")+"};")
		}
	case KindConst, KindGlobal, KindAlias:
		_, _ = io.WriteString(h, d.ExplicitRet)
	case KindFn, KindExtern:
		for _, p := range d.Params {
			_, _ = io.WriteString(h, p.Type+",")
		}
		ret := d.ExplicitRet
		if ret == "" {
			ret = d.InferredRet
		}
		if ret == "" {
			ret = "void"
		}
		_, _ = io.WriteString(h, "->"+ret+"\x00")
		uses := d.DeclaredUses
		if d.infersUses() && len(d.EffUses) > 0 {
			uses = d.EffUses
		}
		for _, u := range uses {
			_, _ = io.WriteString(h, u.String()+",")
		}
	}
	copy(d.SigDigest[:], h.Sum(nil))
}

func (d *DeclHIR) RecomputeBodyDigest() {
	h := sha256.New()
	for _, p := range d.Params {
		_, _ = io.WriteString(h, "p:"+p.Name+":"+p.Type+"\n")
	}
	hashExpr(h, d.ConstExpr)
	for _, s := range d.Body {
		hashStmt(h, s)
	}
	hashExpr(h, d.TailExpr)
	copy(d.BodyDigest[:], h.Sum(nil))
}

func hashStmt(h io.Writer, s *StmtHIR) {
	if s == nil {
		return
	}
	_, _ = h.Write([]byte{byte(s.Kind)})
	_, _ = io.WriteString(h, s.Name+"\x00"+s.Type+"\x00"+s.Op+"\x00")
	hashExpr(h, s.Expr)
	hashExpr(h, s.Target)
	for _, c := range s.Body {
		hashStmt(h, c)
	}
	_, _ = h.Write([]byte{0xFE})
	for _, c := range s.Else {
		hashStmt(h, c)
	}
}

func hashExpr(h io.Writer, e *ExprHIR) {
	if e == nil {
		return
	}
	_, _ = h.Write([]byte{byte(e.Kind)})
	_, _ = io.WriteString(h, e.Text+"\x00"+e.Scope+"\x00"+e.Name+"\x00"+e.Op+"\x00"+e.CastType+"\x00")
	hashExpr(h, e.Left)
	hashExpr(h, e.Right)
	hashExpr(h, e.Extra)
	for _, a := range e.Args {
		hashExpr(h, a)
	}
	for _, f := range e.Fields {
		_, _ = io.WriteString(h, f.Name+":")
		hashExpr(h, f.Value)
	}
	for _, s := range e.Then {
		hashStmt(h, s)
	}
	for _, s := range e.Else {
		hashStmt(h, s)
	}
	for _, a := range e.Arms {
		_, _ = io.WriteString(h, a.Enum+"."+a.Variant+"("+a.Bind+")")
		hashExpr(h, a.Guard)
		hashExpr(h, a.Value)
		for _, s := range a.Body {
			hashStmt(h, s)
		}
	}
}

type FileIndex struct {
	Path, RootDir, Package string
	Imports                []ImportSpec
	Decls                  []*DeclHIR
	DeclByKey              map[string]*DeclHIR
	HasSyntax              bool
}

// LowerFile lowers a parsed Kuda (.kd) CST into a FileIndex using taproot/walk.
// When base and changedRanges (from overlay.ChangedRanges) are provided, untouched
// declarations reuse their HIR body and two-level Merkle digests in O(1).
func LowerFile(file string, lang *gts.Language, src []byte, root *gts.Node, base *FileIndex, changedRanges []gts.Range) *FileIndex {
	return lowerFileInModule(file, lang, src, root, base, changedRanges, "")
}

func lowerFileInModule(file string, lang *gts.Language, src []byte, root *gts.Node, base *FileIndex, changedRanges []gts.Range, module string) *FileIndex {
	w := walk.NewWalker(lang, src)
	fi := &FileIndex{
		Path:      file,
		Package:   "main",
		DeclByKey: make(map[string]*DeclHIR, 16),
		HasSyntax: root != nil && root.HasError(),
	}
	if root == nil {
		return fi
	}
	for i := 0; i < root.NamedChildCount(); i++ {
		c := root.NamedChild(i)
		switch w.Type(c) {
		case "pkg_decl":
			if n := w.Field(c, "name"); n != nil {
				fi.Package = strings.TrimSpace(w.Text(n))
			}
		case "import_decl":
			fi.Imports = append(fi.Imports, parseImportDecl(c, w)...)
		}
	}
	// CheckPath stores module-relative slash paths. Namespace a subpackage
	// before computing symbol IDs so two directories named "model" stay distinct.
	if dir := path.Dir(file); module != "" && dir != "." && !path.IsAbs(dir) && dir != ".." && !strings.HasPrefix(dir, "../") {
		fi.Package = module + "." + strings.ReplaceAll(dir, "/", ".")
	}
	canReuse := base != nil && !fi.HasSyntax && !base.HasSyntax &&
		base.Package == fi.Package && importsEqual(base.Imports, fi.Imports)

	for i := 0; i < root.NamedChildCount(); i++ {
		item := root.NamedChild(i)
		if w.Type(item) != "annotated_item" {
			continue
		}
		declNode := w.Field(item, "decl")
		if declNode == nil {
			continue
		}
		kind, ok := nodeDeclKind(w.Type(declNode))
		if !ok {
			continue
		}
		if kind == KindConst || kind == KindGlobal {
			specType := "const_spec"
			if kind == KindGlobal {
				specType = "var_spec"
			}
			for j := 0; j < declNode.NamedChildCount(); j++ {
				sc := declNode.NamedChild(j)
				if w.Type(sc) != specType {
					continue
				}
				nn := w.Field(sc, "name")
				if nn == nil {
					continue
				}
				name := strings.TrimSpace(w.Text(nn))
				key := string(kind) + ":" + name
				if canReuse && !touchesAnyRange(sc.StartByte(), sc.EndByte(), changedRanges) {
					if old, exists := base.DeclByKey[key]; exists {
						cp := *old
						cp.StartByte, cp.EndByte = sc.StartByte(), sc.EndByte()
						cp.NameByte, cp.NameEndB = nn.StartByte(), nn.EndByte()
						cp.StartLine, _ = w.Pos(sc)
						cp.EndLine = int(sc.EndPoint().Row) + 1
						cp.NameLine, cp.NameCol = w.Pos(nn)
						fi.Decls = append(fi.Decls, &cp)
						fi.DeclByKey[key] = &cp
						continue
					}
				}
				d := lowerAnnotatedItem(file, fi.Package, kind, name, nn, item, sc, w)
				fi.Decls = append(fi.Decls, d)
				fi.DeclByKey[key] = d
			}
			continue
		}
		nn := w.Field(declNode, "name")
		name := ""
		if nn != nil {
			name = strings.TrimSpace(w.Text(nn))
		} else if kind == KindImpl {
			trNode := w.Field(declNode, "trait")
			tgNode := w.Field(declNode, "target")
			if trNode == nil {
				continue
			}
			name = cleanTypeText(w.Text(trNode))
			nn = trNode
			if tgNode != nil {
				name = name + " for " + cleanTypeText(w.Text(tgNode))
			}
		} else {
			continue
		}
		key := string(kind) + ":" + name
		if rn := w.Field(declNode, "receiver"); rn != nil {
			if rt := w.Field(rn, "type"); rt != nil {
				recvTmp := &DeclHIR{Receiver: &MemberDef{Type: cleanTypeText(w.Text(rt))}}
				key = string(kind) + ":" + recvTmp.ExportName()
				if kind == KindFn {
					key = string(kind) + ":" + recvTmp.ReceiverBaseType() + "." + name
				}
			}
		}
		if canReuse && !touchesAnyRange(item.StartByte(), item.EndByte(), changedRanges) {
			if old, exists := base.DeclByKey[key]; exists {
				cp := *old
				cp.StartByte, cp.EndByte = item.StartByte(), item.EndByte()
				cp.NameByte, cp.NameEndB = nn.StartByte(), nn.EndByte()
				cp.StartLine, _ = w.Pos(item)
				cp.EndLine = int(item.EndPoint().Row) + 1
				cp.NameLine, cp.NameCol = w.Pos(nn)
				fi.Decls = append(fi.Decls, &cp)
				fi.DeclByKey[key] = &cp
				continue
			}
		}
		d := lowerAnnotatedItem(file, fi.Package, kind, name, nn, item, declNode, w)
		fi.Decls = append(fi.Decls, d)
		fi.DeclByKey[key] = d
	}
	// Second-pass local struct-field return inference for unannotated functions.
	structFields := make(map[string]map[string]string)
	for _, d := range fi.Decls {
		if d.Kind == KindStruct {
			fm := make(map[string]string, len(d.Fields))
			for _, f := range d.Fields {
				fm[f.Name] = f.Type
			}
			structFields[d.Name] = fm
		}
	}
	if len(structFields) > 0 {
		for _, d := range fi.Decls {
			if d.Kind == KindFn && d.ExplicitRet == "" {
				if inf := shallowInferReturn(d.Params, d.Body, d.TailExpr, structFields); inf != "" && inf != d.InferredRet {
					d.InferredRet = inf
					d.RecomputeSigDigest()
				}
			}
		}
	}
	return fi
}

func parseImportDecl(c *gts.Node, w *walk.Walker) []ImportSpec {
	var out []ImportSpec
	for i := 0; i < c.NamedChildCount(); i++ {
		sc := c.NamedChild(i)
		if w.Type(sc) != "import_spec" {
			continue
		}
		var sp ImportSpec
		sp.Line, sp.Col = w.Pos(sc)
		if p := w.Field(sc, "path"); p != nil {
			raw := strings.Trim(strings.TrimSpace(w.Text(p)), `"`)
			sp.RawPath = raw
			if idx := strings.Index(raw, ".{"); idx > 0 {
				inner := strings.TrimSuffix(strings.TrimPrefix(raw[idx+1:], "{"), "}")
				for _, item := range strings.Split(inner, ",") {
					item = strings.TrimSpace(item)
					if item != "" {
						sp.Items = append(sp.Items, item)
					}
				}
				raw = raw[:idx]
			}
			sp.Pkg = raw
			parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '.' || r == '/' })
			if len(parts) > 0 {
				sp.Alias = parts[len(parts)-1]
			}
		}
		if al := w.Field(sc, "alias"); al != nil {
			sp.Alias = strings.TrimSpace(w.Text(al))
			sp.ExplicitAlias = true
		}
		out = append(out, sp)
	}
	return out
}

func importsEqual(a, b []ImportSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].RawPath != b[i].RawPath || a[i].Pkg != b[i].Pkg || a[i].Alias != b[i].Alias || a[i].ExplicitAlias != b[i].ExplicitAlias || len(a[i].Items) != len(b[i].Items) {
			return false
		}
		for j := range a[i].Items {
			if a[i].Items[j] != b[i].Items[j] {
				return false
			}
		}
	}
	return true
}

func touchesAnyRange(start, end uint32, ranges []gts.Range) bool {
	for _, r := range ranges {
		if start <= r.EndByte && end >= r.StartByte {
			return true
		}
	}
	return false
}

func nodeDeclKind(typ string) (DeclKind, bool) {
	switch typ {
	case "struct_decl":
		return KindStruct, true
	case "enum_decl":
		return KindEnum, true
	case "trait_decl":
		return KindTrait, true
	case "impl_decl":
		return KindImpl, true
	case "cap_decl":
		return KindCap, true
	case "capability_decl":
		return KindCapability, true
	case "const_decl":
		return KindConst, true
	case "global_decl":
		return KindGlobal, true
	case "type_alias_decl":
		return KindAlias, true
	case "extern_decl":
		return KindExtern, true
	case "fn_decl", "bench_decl":
		return KindFn, true
	case "test_decl":
		return KindTest, true
	case "verify_decl":
		return KindVerify, true
	}
	return "", false
}

func lowerAnnotatedItem(file, pkg string, kind DeclKind, name string, nn, item, declNode *gts.Node, w *walk.Walker) *DeclHIR {
	id := pkg + "." + name
	if kind == KindTest || kind == KindVerify {
		id = file + ":" + string(kind) + ":" + name
	}
	if rn := w.Field(declNode, "receiver"); rn != nil {
		if rt := w.Field(rn, "type"); rt != nil {
			recvTmp := &DeclHIR{Receiver: &MemberDef{Type: cleanTypeText(w.Text(rt))}}
			if base := recvTmp.ReceiverBaseType(); base != "" {
				id = pkg + "." + base + "." + name
			}
		}
	}
	sLine, _ := w.Pos(item)
	nLine, nCol := w.Pos(nn)
	isPub := kind != KindTest && kind != KindVerify && frontend.IsExportedName(name)
	if kind == KindImpl {
		isPub = false
	}
	d := &DeclHIR{
		ID: id, File: file, Package: pkg, Kind: kind, Name: name,
		Pub:       isPub,
		StartByte: item.StartByte(), EndByte: item.EndByte(),
		NameByte: nn.StartByte(), NameEndB: nn.EndByte(),
		StartLine: sLine, EndLine: int(item.EndPoint().Row) + 1,
		NameLine: nLine, NameCol: nCol,
	}

	if w.Type(declNode) == "bench_decl" {
		d.Attrs = append(d.Attrs, "@bench")
	}
	// Extract attributes (@wire(size=N), @derive(...), @repr(...), @target(...))
	for i := 0; i < item.NamedChildCount(); i++ {
		ac := item.NamedChild(i)
		if w.Type(ac) != "attribute" {
			continue
		}
		an := w.Text(w.Field(ac, "name"))
		d.Attrs = append(d.Attrs, strings.TrimSpace(w.Text(ac)))
		switch an {
		case "wire":
			for j := 0; j < ac.NamedChildCount(); j++ {
				arg := ac.NamedChild(j)
				if w.Type(arg) == "attr_arg" && w.Text(w.Field(arg, "key")) == "size" {
					if v, err := strconv.ParseUint(strings.ReplaceAll(w.Text(w.Field(arg, "value")), "_", ""), 0, 32); err == nil {
						d.WireSize, d.HasWireSize = uint32(v), true
					}
				}
			}
		case "derive":
			for j := 0; j < ac.NamedChildCount(); j++ {
				arg := ac.NamedChild(j)
				if w.Type(arg) == "attr_arg" {
					if v := strings.TrimSpace(w.Text(arg)); v != "" {
						d.Derives = append(d.Derives, v)
					}
				}
			}
		case "fsm":
			d.HasFSM = true
		}
	}

	if tpn := w.Field(declNode, "type_params"); tpn != nil {
		for i := 0; i < tpn.NamedChildCount(); i++ {
			c := tpn.NamedChild(i)
			switch w.Type(c) {
			case "identifier":
				if tp := strings.TrimSpace(w.Text(c)); tp != "" {
					d.TypeParams = append(d.TypeParams, tp)
				}
			case "type_param":
				if nm := w.Field(c, "name"); nm != nil {
					if tp := strings.TrimSpace(w.Text(nm)); tp != "" {
						d.TypeParams = append(d.TypeParams, tp)
						if ct := w.Field(c, "const_type"); ct != nil {
							cl, ccol := w.Pos(nm)
							d.ConstParams = append(d.ConstParams, MemberDef{
								Name: tp,
								Type: cleanTypeText(w.Text(ct)),
								Byte: nm.StartByte(),
								Line: cl,
								Col:  ccol,
							})
						}
					}
				}
			}
		}
	}

	types, calls := map[string]struct{}{}, map[CallRef]struct{}{}
	var directUses []ir.UsesRow

	switch kind {
	case KindStruct:
		d.IsLinear = w.Field(declNode, "linear") != nil
		for i := 0; i < declNode.NamedChildCount(); i++ {
			fc := declNode.NamedChild(i)
			if w.Type(fc) != "field_decl" {
				continue
			}
			fn, ft := w.Field(fc, "name"), w.Field(fc, "type")
			if fn != nil && ft != nil {
				tStr := cleanTypeText(w.Text(ft))
				recordCustomTypes(tStr, types)
				fl, fcol := w.Pos(fn)
				var bits uint32
				for j := 0; j < fc.NamedChildCount(); j++ {
					ac := fc.NamedChild(j)
					if w.Type(ac) != "attribute" || w.Text(w.Field(ac, "name")) != "bits" {
						continue
					}
					for k := 0; k < ac.NamedChildCount(); k++ {
						arg := ac.NamedChild(k)
						if w.Type(arg) == "attr_arg" {
							if v, err := strconv.ParseUint(strings.ReplaceAll(strings.TrimSpace(w.Text(arg)), "_", ""), 0, 32); err == nil && v > 0 {
								bits = uint32(v)
								d.HasBitfields = true
							}
						}
					}
				}
				d.Fields = append(d.Fields, MemberDef{Name: w.Text(fn), Type: tStr, Bits: bits, Byte: fn.StartByte(), Line: fl, Col: fcol})
			}
		}
	case KindEnum:
		d.IsLinear = w.Field(declNode, "linear") != nil
		for i := 0; i < declNode.NamedChildCount(); i++ {
			vc := declNode.NamedChild(i)
			if w.Type(vc) != "enum_variant" {
				continue
			}
			vn := w.Field(vc, "name")
			if vn == nil {
				continue
			}
			var payloadTypes, payloadNames []string
			for j := 0; j < vc.NamedChildCount(); j++ {
				sub := vc.NamedChild(j)
				if sub == vn || sub == w.Field(vc, "discriminant") || w.Type(sub) == "attribute" || w.Type(sub) == "comment" {
					continue
				}
				if w.Type(sub) == "field_decl" {
					if ft := w.Field(sub, "type"); ft != nil {
						payloadNames = append(payloadNames, w.Text(w.Field(sub, "name")))
						ts := cleanTypeText(w.Text(ft))
						recordCustomTypes(ts, types)
						payloadTypes = append(payloadTypes, ts)
					}
				} else {
					ts := cleanTypeText(w.Text(sub))
					recordCustomTypes(ts, types)
					payloadTypes = append(payloadTypes, ts)
				}
			}
			vl, vcol := w.Pos(vn)
			d.Variants = append(d.Variants, MemberDef{Name: w.Text(vn), Type: strings.Join(payloadTypes, ","), PayloadNames: payloadNames, Byte: vn.StartByte(), Line: vl, Col: vcol})
		}
	case KindTrait:
		for i := 0; i < declNode.NamedChildCount(); i++ {
			tm := declNode.NamedChild(i)
			if w.Type(tm) != "trait_method" {
				continue
			}
			fnNode := w.Field(tm, "decl")
			if fnNode == nil {
				continue
			}
			mn := w.Field(fnNode, "name")
			if mn == nil {
				continue
			}
			md := lowerAnnotatedItem(file, pkg, KindFn, strings.TrimSpace(w.Text(mn)), mn, tm, fnNode, w)
			if md.Receiver == nil && len(md.Params) > 0 && md.Params[0].Name == "self" {
				r := md.Params[0]
				md.Receiver = &r
				md.Params = md.Params[1:]
			}
			md.ID = pkg + ".trait:" + d.Name + "." + md.Name
			d.Methods = append(d.Methods, md)
		}
	case KindImpl:
		if tr := w.Field(declNode, "trait"); tr != nil {
			d.TraitName = cleanTypeText(w.Text(tr))
		}
		if tg := w.Field(declNode, "target"); tg != nil {
			d.TargetType = cleanTypeText(w.Text(tg))
		} else {
			d.TargetType = d.TraitName
		}
		targetBase, _ := splitGenericType(d.TargetType)
		for i := 0; i < declNode.NamedChildCount(); i++ {
			im := declNode.NamedChild(i)
			if w.Type(im) != "impl_method" {
				continue
			}
			fnNode := w.Field(im, "decl")
			if fnNode == nil {
				continue
			}
			mn := w.Field(fnNode, "name")
			if mn == nil {
				continue
			}
			md := lowerAnnotatedItem(file, pkg, KindFn, strings.TrimSpace(w.Text(mn)), mn, im, fnNode, w)
			if md.Receiver == nil && len(md.Params) > 0 && md.Params[0].Name == "self" {
				r := md.Params[0]
				md.Receiver = &r
				md.Params = md.Params[1:]
			}
			if md.Receiver == nil && targetBase != "" {
				md.Receiver = &MemberDef{Name: "self", Type: targetBase}
			}
			if targetBase != "" {
				md.ID = pkg + "." + targetBase + "." + md.Name
			}
			d.Methods = append(d.Methods, md)
		}
	case KindCap:
		for i := 0; i < declNode.NamedChildCount(); i++ {
			ce := declNode.NamedChild(i)
			if w.Type(ce) == "cap_entry" {
				cn, ct := w.Field(ce, "name"), w.Field(ce, "type")
				if cn != nil && ct != nil {
					ts := cleanTypeText(w.Text(ct))
					recordCustomTypes(ts, types)
					cl, ccol := w.Pos(cn)
					d.Fields = append(d.Fields, MemberDef{Name: strings.Trim(w.Text(cn), `"`), Type: ts, Byte: cn.StartByte(), Line: cl, Col: ccol})
				}
			}
		}
	case KindCapability:
		for i := 0; i < declNode.NamedChildCount(); i++ {
			cm := declNode.NamedChild(i)
			if w.Type(cm) != "cap_method" {
				continue
			}
			mn := w.Field(cm, "name")
			if mn == nil {
				continue
			}
			ml, mcol := w.Pos(mn)
			md := &DeclHIR{
				ID:       pkg + "." + name + "." + w.Text(mn),
				File:     file,
				Package:  pkg,
				Kind:     KindFn,
				Name:     strings.TrimSpace(w.Text(mn)),
				NameByte: mn.StartByte(),
				NameLine: ml,
				NameCol:  mcol,
			}
			if pl := w.Field(cm, "params"); pl != nil {
				for j := 0; j < pl.NamedChildCount(); j++ {
					pc := pl.NamedChild(j)
					if w.Type(pc) != "param" {
						continue
					}
					pn, pt := w.Field(pc, "name"), w.Field(pc, "type")
					if pn != nil && pt != nil {
						ts := cleanTypeText(w.Text(pt))
						recordCustomTypes(ts, types)
						pl2, pcol := w.Pos(pn)
						md.Params = append(md.Params, MemberDef{Name: w.Text(pn), Type: ts, Mutable: w.Field(pc, "mutable") != nil, Byte: pn.StartByte(), Line: pl2, Col: pcol})
					}
				}
			}
			if rt := w.Field(cm, "return_type"); rt != nil {
				md.ExplicitRet = cleanTypeText(w.Text(rt))
				recordCustomTypes(md.ExplicitRet, types)
			}
			d.Methods = append(d.Methods, md)
		}
	case KindConst, KindGlobal, KindAlias:
		if tp := w.Field(declNode, "type"); tp != nil {
			d.ExplicitRet = cleanTypeText(w.Text(tp))
			recordCustomTypes(d.ExplicitRet, types)
		}
		if val := w.Field(declNode, "value"); val != nil {
			d.ConstExpr = lowerExpr(val, w, types, calls, &directUses)
		}
	default:
		if rn := w.Field(declNode, "receiver"); rn != nil {
			rname, rtype := w.Field(rn, "name"), w.Field(rn, "type")
			if rname != nil && rtype != nil {
				ts := cleanTypeText(w.Text(rtype))
				recordCustomTypes(ts, types)
				rl, rcol := w.Pos(rname)
				d.Receiver = &MemberDef{Name: w.Text(rname), Type: ts, Mutable: w.Field(rn, "mutable") != nil, Byte: rname.StartByte(), Line: rl, Col: rcol}
			}
		}
		if pl := w.Field(declNode, "params"); pl != nil {
			for i := 0; i < pl.NamedChildCount(); i++ {
				pc := pl.NamedChild(i)
				if w.Type(pc) != "param" {
					continue
				}
				pn, pt := w.Field(pc, "name"), w.Field(pc, "type")
				if pn != nil && pt != nil {
					ts := cleanTypeText(w.Text(pt))
					recordCustomTypes(ts, types)
					pl2, pcol := w.Pos(pn)
					d.Params = append(d.Params, MemberDef{Name: w.Text(pn), Type: ts, Mutable: w.Field(pc, "mutable") != nil, Byte: pn.StartByte(), Line: pl2, Col: pcol})
				}
			}
		}
		if rt := w.Field(declNode, "return_type"); rt != nil {
			d.ExplicitRet = cleanTypeText(w.Text(rt))
			d.InferredRet = d.ExplicitRet
			recordCustomTypes(d.ExplicitRet, types)
		} else if w.Field(declNode, "fallible") != nil {
			d.ExplicitRet = "!void"
			d.InferredRet = "!void"
		}
		if uc := w.Field(declNode, "uses"); uc != nil {
			d.HasExplicitUses = true
			d.DeclaredUses = extractUsesClause(file, uc, w)
		}
		if body := w.Field(declNode, "body"); body != nil {
			d.Body, d.TailExpr = lowerBlock(body, w, types, calls, &directUses)
		}
	}

	d.DirectUses = normalizeUses(directUses)
	if d.capabilityBoundary() {
		d.EffUses = normalizeUses(d.DeclaredUses)
	} else {
		d.EffUses = mergeUses(d.DeclaredUses, d.DirectUses)
	}
	if kind == KindFn && d.ExplicitRet == "" {
		params := d.Params
		if d.Receiver != nil {
			params = append([]MemberDef{*d.Receiver}, d.Params...)
		}
		d.InferredRet = shallowInferReturn(params, d.Body, d.TailExpr, nil)
	}
	for _, tp := range d.TypeParams {
		delete(types, tp)
	}
	d.RawTypes = sortedKeys(types)
	for cr := range calls {
		d.RawCalls = append(d.RawCalls, cr)
	}
	sort.Slice(d.RawCalls, func(i, j int) bool {
		return d.RawCalls[i].Scope+"."+d.RawCalls[i].Name < d.RawCalls[j].Scope+"."+d.RawCalls[j].Name
	})
	d.RecomputeSigDigest()
	d.RecomputeBodyDigest()
	return d
}

func extractUsesClause(file string, uc *gts.Node, w *walk.Walker) []ir.UsesRow {
	var rows []ir.UsesRow
	for i := 0; i < uc.NamedChildCount(); i++ {
		ue := uc.NamedChild(i)
		if w.Type(ue) != "uses_entry" {
			continue
		}
		pn := w.Field(ue, "path")
		if pn == nil {
			continue
		}
		mode := ir.CapRO
		if mn := w.Field(ue, "mode"); mn != nil {
			if pm, ok := ir.ParseCapMode(w.Text(mn)); ok {
				mode = pm
			}
		}
		line, col := w.Pos(ue)
		rows = append(rows, ir.UsesRow{
			Path: strings.TrimSpace(w.Text(pn)),
			Mode: mode,
			Pos:  ir.Pos{File: file, Line: line, Col: col},
		})
	}
	return normalizeUses(rows)
}

func lowerBlock(b *gts.Node, w *walk.Walker, types map[string]struct{}, calls map[CallRef]struct{}, uses *[]ir.UsesRow) ([]*StmtHIR, *ExprHIR) {
	if b == nil {
		return nil, nil
	}
	tailNode := w.Field(b, "tail")
	var stmts []*StmtHIR
	for i := 0; i < b.NamedChildCount(); i++ {
		c := b.NamedChild(i)
		if c == tailNode {
			continue
		}
		if sts := lowerStmts(c, w, types, calls, uses); len(sts) > 0 {
			stmts = append(stmts, sts...)
		}
	}
	var tail *ExprHIR
	if tailNode != nil {
		tail = lowerExpr(tailNode, w, types, calls, uses)
	}
	return stmts, tail
}

func lowerStmts(n *gts.Node, w *walk.Walker, types map[string]struct{}, calls map[CallRef]struct{}, uses *[]ir.UsesRow) []*StmtHIR {
	if n == nil {
		return nil
	}
	switch w.Type(n) {
	case "let_stmt", "var_stmt":
		isMut := w.Type(n) == "var_stmt"
		var out []*StmtHIR
		for i := 0; i < n.NamedChildCount(); i++ {
			sc := n.NamedChild(i)
			if w.Type(sc) != "var_spec" {
				continue
			}
			line, col := w.Pos(sc)
			s := &StmtHIR{
				Kind:    StmtLet,
				Mutable: isMut,
				StartB:  sc.StartByte(),
				Line:    line,
				Col:     col,
				Name:    w.Text(w.Field(sc, "name")),
			}
			if tp := w.Field(sc, "type"); tp != nil {
				s.Type = cleanTypeText(w.Text(tp))
				recordCustomTypes(s.Type, types)
			}
			s.Expr = lowerExpr(w.Field(sc, "value"), w, types, calls, uses)
			out = append(out, s)
		}
		return out
	default:
		if s := lowerStmt(n, w, types, calls, uses); s != nil {
			return []*StmtHIR{s}
		}
		return nil
	}
}

func lowerStmt(n *gts.Node, w *walk.Walker, types map[string]struct{}, calls map[CallRef]struct{}, uses *[]ir.UsesRow) *StmtHIR {
	if n == nil {
		return nil
	}
	line, col := w.Pos(n)
	s := &StmtHIR{StartB: n.StartByte(), Line: line, Col: col}
	switch w.Type(n) {
	case "let_stmt", "var_stmt":
		if sts := lowerStmts(n, w, types, calls, uses); len(sts) > 0 {
			return sts[0]
		}
		return nil
	case "assign_stmt":
		s.Kind = StmtAssign
		s.Target = lowerExpr(w.Field(n, "target"), w, types, calls, uses)
		if op := w.Field(n, "operator"); op != nil {
			s.Op = w.Text(op)
		}
		s.Expr = lowerExpr(w.Field(n, "value"), w, types, calls, uses)
	case "return_stmt":
		s.Kind, s.Expr = StmtReturn, lowerExpr(w.Field(n, "value"), w, types, calls, uses)
	case "fail_stmt":
		s.Kind, s.Expr = StmtFail, lowerExpr(w.Field(n, "value"), w, types, calls, uses)
	case "defer_stmt", "errdefer_stmt":
		s.Kind = StmtDefer
		if w.Type(n) == "errdefer_stmt" {
			s.Op = "errdefer"
		}
		s.Body, _ = lowerBlock(w.Field(n, "body"), w, types, calls, uses)
		s.Expr = lowerExpr(w.Field(n, "expr"), w, types, calls, uses)
	case "arena_stmt":
		s.Kind, s.Name = StmtArena, w.Text(w.Field(n, "name"))
		s.Expr = lowerExpr(w.Field(n, "capacity"), w, types, calls, uses)
		s.Body, _ = lowerBlock(w.Field(n, "body"), w, types, calls, uses)
	case "rfork_stmt":
		s.Kind, s.Expr = StmtRfork, lowerExpr(w.Field(n, "flags"), w, types, calls, uses)
		s.Body, _ = lowerBlock(w.Field(n, "body"), w, types, calls, uses)
	case "mount_stmt", "bind_stmt":
		s.Kind = StmtMount
		if w.Type(n) == "bind_stmt" {
			s.Kind = StmtBind
		}
		s.Expr = lowerExpr(w.Field(n, "source"), w, types, calls, uses)
		s.Target = lowerExpr(w.Field(n, "target"), w, types, calls, uses)
		if s.Target != nil && s.Target.Kind == ExprStr {
			p := strings.Trim(s.Target.Text, `"`)
			if strings.HasPrefix(p, "/") {
				*uses = append(*uses, ir.UsesRow{Path: p, Mode: ir.CapRW, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
			}
		}
	case "while_stmt":
		s.Kind, s.Expr = StmtWhile, lowerExpr(w.Field(n, "condition"), w, types, calls, uses)
		s.Body, _ = lowerBlock(w.Field(n, "body"), w, types, calls, uses)
	case "for_stmt":
		s.Kind, s.Name = StmtFor, w.Text(w.Field(n, "item"))
		if idxNode := w.Field(n, "index"); idxNode != nil {
			s.IndexName = w.Text(idxNode)
		}
		s.Expr = lowerExpr(w.Field(n, "start"), w, types, calls, uses)
		s.Target = lowerExpr(w.Field(n, "end"), w, types, calls, uses)
		if s.Expr == nil {
			s.Expr = lowerExpr(w.Field(n, "iter"), w, types, calls, uses)
			// As with a computed dotted call, resolve the receiver type
			// before recording any dependency on an Items method.
			calls[CallRef{Scope: ".", Name: "Items"}] = struct{}{}
		}
		s.Body, _ = lowerBlock(w.Field(n, "body"), w, types, calls, uses)
	case "par_for_stmt":
		lp := lowerStmt(w.Field(n, "loop"), w, types, calls, uses)
		if lp != nil {
			lp.IsPar = true
		}
		return lp
	case "guard_stmt":
		s.Kind = StmtGuard
		s.Expr = lowerExpr(w.Field(n, "condition"), w, types, calls, uses)
		s.Body, _ = lowerBlock(w.Field(n, "alternative"), w, types, calls, uses)
	case "alt_stmt":
		s.Kind = StmtAlt
		for i := 0; i < n.NamedChildCount(); i++ {
			arm := n.NamedChild(i)
			if w.Type(arm) != "alt_arm" {
				continue
			}
			al, acol := w.Pos(arm)
			ab, _ := lowerBlock(w.Field(arm, "body"), w, types, calls, uses)
			aStmt := &StmtHIR{Kind: StmtAlt, StartB: arm.StartByte(), Line: al, Col: acol, Body: ab}
			switch {
			case w.Field(arm, "timeout_dur") != nil:
				aStmt.Op = "timeout"
				aStmt.Expr = lowerExpr(w.Field(arm, "timeout_dur"), w, types, calls, uses)
			case w.Field(arm, "binding") != nil:
				aStmt.Op = "recv"
				aStmt.Name = w.Text(w.Field(arm, "binding"))
				aStmt.Expr = lowerExpr(w.Field(arm, "channel"), w, types, calls, uses)
			case w.Field(arm, "channel") != nil:
				aStmt.Op = "send"
				aStmt.Expr = lowerExpr(w.Field(arm, "channel"), w, types, calls, uses)
				aStmt.Target = lowerExpr(w.Field(arm, "value"), w, types, calls, uses)
			default:
				aStmt.Op = "default"
			}
			s.Body = append(s.Body, aStmt)
		}
	case "par_expr":
		s.Kind = StmtPar
		s.Body, _ = lowerBlock(w.Field(n, "body"), w, types, calls, uses)
	case "block":
		s.Kind = StmtPar
		s.Body, _ = lowerBlock(n, w, types, calls, uses)
	case "send_stmt":
		s.Kind = StmtExpr
		s.Target = lowerExpr(w.Field(n, "channel"), w, types, calls, uses)
		s.Expr = lowerExpr(w.Field(n, "value"), w, types, calls, uses)
	case "expr_stmt":
		s.Kind, s.Expr = StmtExpr, lowerExpr(w.Field(n, "expr"), w, types, calls, uses)
	case "if_expr", "match_expr":
		s.Kind, s.Expr = StmtExpr, lowerExpr(n, w, types, calls, uses)
	case "break_stmt":
		s.Kind, s.Op = StmtBreak, "break_stmt"
	case "continue_stmt":
		s.Kind, s.Op = StmtContinue, "continue_stmt"
	default:
		return nil
	}
	return s
}

func lowerExpr(n *gts.Node, w *walk.Walker, types map[string]struct{}, calls map[CallRef]struct{}, uses *[]ir.UsesRow) *ExprHIR {
	if n == nil {
		return nil
	}
	line, col := w.Pos(n)
	e := &ExprHIR{StartB: n.StartByte(), EndB: n.EndByte(), Line: line, Col: col}
	switch w.Type(n) {
	case "int_literal":
		e.Kind, e.Text = ExprInt, w.Text(n)
	case "float_literal":
		e.Kind, e.Text = ExprFloat, w.Text(n)
	case "unit_literal":
		e.Kind, e.Text = ExprUnit, w.Text(n)
	case "bool_literal":
		e.Kind, e.Text = ExprBool, w.Text(n)
	case "string_literal", "multiline_string_literal":
		e.Kind, e.Text = ExprStr, w.Text(n)
	case "byte_string_literal", "bytes_expr", "mdpp_expr":
		e.Kind, e.Text = ExprBytes, w.Text(n)
	case "mdpp_file_expr":
		e.Kind, e.Op, e.Text = ExprBytes, "mdpp_file", ""
		if pn := w.Field(n, "path"); pn != nil {
			e.Text = w.Text(pn)
		}
	case "embed_bytes_expr":
		e.Kind, e.Op, e.Text = ExprBytes, "embed_bytes", ""
		if pn := w.Field(n, "path"); pn != nil {
			e.Text = w.Text(pn)
		}
	case "embed_str_expr":
		e.Kind, e.Op, e.Text = ExprBytes, "embed_str", ""
		if pn := w.Field(n, "path"); pn != nil {
			e.Text = w.Text(pn)
		}
	case "null_literal":
		e.Kind, e.Text = ExprNull, w.Text(n)
	case "identifier":
		e.Kind, e.Name = ExprIdent, w.Text(n)
	case "dot_enum_expr":
		e.Kind = ExprScopedIdent
		e.Scope = ""
		if vn := w.Field(n, "variant"); vn != nil {
			e.Name = strings.TrimSpace(w.Text(vn))
		}
	case "scoped_identifier":
		e.Kind = ExprScopedIdent
		e.Scope = strings.TrimSpace(w.Text(w.Field(n, "scope")))
		e.Name = w.Text(w.Field(n, "name"))
	case "paren_expr":
		return lowerExpr(w.Field(n, "inner"), w, types, calls, uses)
	case "struct_literal":
		e.Kind, e.Name = ExprStructLit, cleanTypeText(w.Text(w.Field(n, "type")))
		recordCustomTypes(e.Name, types)
		for i := 0; i < n.NamedChildCount(); i++ {
			if fc := n.NamedChild(i); w.Type(fc) == "field_init" {
				fl, fcol := w.Pos(fc)
				e.Fields = append(e.Fields, FieldInitHIR{
					Name:  w.Text(w.Field(fc, "name")),
					Value: lowerExpr(w.Field(fc, "value"), w, types, calls, uses),
					Line:  fl, Col: fcol,
				})
			}
		}
	case "call_expr":
		e.Kind = ExprCall
		callee := w.Field(n, "callee")
		if callee != nil {
			switch w.Type(callee) {
			case "identifier":
				e.Name = w.Text(callee)
				if e.Name != "" && !isBuiltinFunc(e.Name) {
					calls[CallRef{Name: e.Name}] = struct{}{}
				}
			case "dot_enum_expr":
				e.Op = "variant"
				e.Name = strings.TrimSpace(w.Text(w.Field(callee, "variant")))
			case "scoped_identifier":
				e.Scope = strings.TrimSpace(w.Text(w.Field(callee, "scope")))
				e.Name = w.Text(w.Field(callee, "name"))
				if e.Name != "" && !isBuiltinScope(e.Scope) {
					calls[CallRef{Scope: e.Scope, Name: e.Name}] = struct{}{}
				}
			case "field_expr":
				// Dotted module/enum/builtin call OR method call on value/handle receiver.
				e.Op = "."
				targetNode := w.Field(callee, "target")
				e.Left = lowerExpr(targetNode, w, types, calls, uses)
				e.Name = w.Text(w.Field(callee, "field"))
				if sc, ok := exprDotChain(e.Left); ok {
					if e.Name != "" && !isBuiltinScope(sc) {
						calls[CallRef{Scope: sc, Name: e.Name}] = struct{}{}
					}
				} else if e.Name != "" {
					// An indexed or computed receiver has no lexical module path.
					calls[CallRef{Scope: ".", Name: e.Name}] = struct{}{}
				}
			default:
				e.Op = "indirect"
				e.Left = lowerExpr(callee, w, types, calls, uses)
			}
		}
		for i := 0; i < n.NamedChildCount(); i++ {
			argNode := n.NamedChild(i)
			if argNode == callee || w.Type(argNode) == "comment" {
				continue
			}
			e.Args = append(e.Args, lowerExpr(argNode, w, types, calls, uses))
		}
		// Detect `plan9.open("/fs/...", ...)` capability path literals!
		callScope := e.Scope
		if callScope == "" && e.Op == "." {
			if sc, ok := exprDotChain(e.Left); ok {
				callScope = sc
			}
		}
		if (callScope == "plan9" || strings.HasSuffix(callScope, ".plan9")) && e.Name == "open" && len(e.Args) > 0 && e.Args[0] != nil && e.Args[0].Kind == ExprStr {
			p := strings.Trim(e.Args[0].Text, `"`)
			if strings.HasPrefix(p, "/") {
				*uses = append(*uses, ir.UsesRow{Path: p, Mode: ir.CapRO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
			}
		} else if callScope != "" {
			switch callScope {
			case "fs", "sys.fs":
				switch e.Name {
				case "read_file", "mmap_ro", "open_ro", "pread", "fsize", "close":
					*uses = append(*uses, ir.UsesRow{Path: "/fs", Mode: ir.CapRO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
				case "write_file", "create_executable":
					*uses = append(*uses, ir.UsesRow{Path: "/fs", Mode: ir.CapWO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
				case "exists":
					*uses = append(*uses, ir.UsesRow{Path: "/fs", Mode: ir.CapStat, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
				case "open_append", "open_rw", "pwrite", "append", "fsync", "truncate", "rename", "sync_dir", "mkdir_all":
					*uses = append(*uses, ir.UsesRow{Path: "/fs", Mode: ir.CapRW, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
				}
			case "os", "sys.os":
				if e.Name == "env" {
					*uses = append(*uses, ir.UsesRow{Path: "/env", Mode: ir.CapRO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
				}
			case "clock", "sys.clock":
				*uses = append(*uses, ir.UsesRow{Path: "/clock", Mode: ir.CapRO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
			case "rand", "sys.rand":
				*uses = append(*uses, ir.UsesRow{Path: "/rand", Mode: ir.CapRO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
			case "io", "sys.io":
				if e.Name == "read_stdin" {
					*uses = append(*uses, ir.UsesRow{Path: "/io/stdin", Mode: ir.CapRO, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
				}
			case "gpu", "sys.gpu":
				*uses = append(*uses, ir.UsesRow{Path: "/gpu", Mode: ir.CapRW, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
			case "dom", "sys.dom":
				*uses = append(*uses, ir.UsesRow{Path: "/dom", Mode: ir.CapRW, Inferred: true, Pos: ir.Pos{Line: line, Col: col}})
			case "net", "sys.net":
				row := frontend.NetCapability(e.Name)
				row.Inferred, row.Pos = true, ir.Pos{Line: line, Col: col}
				*uses = append(*uses, row)
			case "proc", "sys.proc":
				row := frontend.ProcCapability(e.Name)
				row.Inferred, row.Pos = true, ir.Pos{Line: line, Col: col}
				*uses = append(*uses, row)
			}
		}
	case "field_expr":
		e.Kind = ExprField
		e.Left = lowerExpr(w.Field(n, "target"), w, types, calls, uses)
		e.Name = w.Text(w.Field(n, "field"))
	case "index_expr":
		e.Kind = ExprIndex
		e.Left = lowerExpr(w.Field(n, "target"), w, types, calls, uses)
		e.Right = lowerExpr(w.Field(n, "index"), w, types, calls, uses)
	case "slice_expr":
		e.Kind = ExprSlice
		e.Left = lowerExpr(w.Field(n, "target"), w, types, calls, uses)
		e.Right = lowerExpr(w.Field(n, "start"), w, types, calls, uses)
		e.Extra = lowerExpr(w.Field(n, "end"), w, types, calls, uses)
	case "cast_expr":
		e.Kind = ExprCast
		e.Left = lowerExpr(w.Field(n, "value"), w, types, calls, uses)
		if tp := w.Field(n, "type"); tp != nil {
			e.CastType = cleanTypeText(w.Text(tp))
			recordCustomTypes(e.CastType, types)
		}
	case "try_expr":
		e.Kind, e.Left = ExprTry, lowerExpr(w.Field(n, "operand"), w, types, calls, uses)
	case "unary_expr":
		e.Kind = ExprUnary
		operand := w.Field(n, "operand")
		var opBuf strings.Builder
		for i := 0; i < n.ChildCount(); i++ {
			c := n.Child(i)
			if c == operand {
				break
			}
			if w.Type(c) == "comment" {
				continue
			}
			opBuf.WriteString(strings.TrimSpace(w.Text(c)))
		}
		e.Op = opBuf.String()
		e.Left = lowerExpr(operand, w, types, calls, uses)
	case "recv_expr":
		e.Kind, e.Op = ExprUnary, "<-"
		e.Left = lowerExpr(w.Field(n, "channel"), w, types, calls, uses)
	case "binary_expr":
		e.Kind = ExprBinary
		if op := w.Field(n, "operator"); op != nil {
			e.Op = w.Text(op)
		}
		e.Left = lowerExpr(w.Field(n, "left"), w, types, calls, uses)
		e.Right = lowerExpr(w.Field(n, "right"), w, types, calls, uses)
	case "if_expr":
		e.Kind = ExprIf
		e.Left = lowerExpr(w.Field(n, "condition"), w, types, calls, uses)
		var tTail *ExprHIR
		e.Then, tTail = lowerBlock(w.Field(n, "consequence"), w, types, calls, uses)
		e.Right = tTail
		if alt := w.Field(n, "alternative"); alt != nil {
			if w.Type(alt) == "if_expr" {
				e.Extra = lowerExpr(alt, w, types, calls, uses)
			} else {
				var eTail *ExprHIR
				e.Else, eTail = lowerBlock(alt, w, types, calls, uses)
				if e.Extra == nil {
					e.Extra = eTail
				}
			}
		}
	case "match_expr":
		e.Kind = ExprMatch
		e.Left = lowerExpr(w.Field(n, "scrutinee"), w, types, calls, uses)
		for i := 0; i < n.NamedChildCount(); i++ {
			ac := n.NamedChild(i)
			if w.Type(ac) != "match_arm" {
				continue
			}
			al, acol := w.Pos(ac)
			arm := MatchArmHIR{Line: al, Col: acol, Guard: lowerExpr(w.Field(ac, "guard"), w, types, calls, uses)}
			if pat := w.Field(ac, "pattern"); pat != nil {
				pt := strings.TrimSpace(w.Text(pat))
				if pt == "_" {
					arm.Wildcard = true
				} else if w.Type(pat) == "variant_pattern" {
					if v := w.Field(pat, "variant"); v != nil {
						if w.Type(v) == "dot_enum_expr" {
							arm.Variant = w.Text(w.Field(v, "variant"))
						} else {
							arm.Enum = strings.TrimSpace(w.Text(w.Field(v, "scope")))
							arm.Variant = w.Text(w.Field(v, "name"))
							recordCustomTypes(arm.Enum, types)
						}
					}
					for j := 0; j < pat.NamedChildCount(); j++ {
						if sub := pat.NamedChild(j); w.Type(sub) == "wildcard_pattern" {
							arm.Binds = append(arm.Binds, "_")
						} else if w.Type(sub) == "identifier" {
							nm := w.Text(sub)
							arm.Binds = append(arm.Binds, nm)
							if arm.Bind == "" {
								arm.Bind = nm
							}
						}
					}
				}
			}
			if val := w.Field(ac, "value"); val != nil {
				if w.Type(val) == "block" {
					arm.Body, arm.Value = lowerBlock(val, w, types, calls, uses)
				} else {
					arm.Value = lowerExpr(val, w, types, calls, uses)
				}
			}
			e.Arms = append(e.Arms, arm)
		}
	case "sizeof_expr", "offsetof_expr":
		e.Kind, e.Text = ExprInt, "usize"
	case "at_expr":
		e.Kind = ExprCast
		e.Left = lowerExpr(w.Field(n, "addr"), w, types, calls, uses)
		if tp := w.Field(n, "type"); tp != nil {
			tName := cleanTypeText(w.Text(tp))
			recordCustomTypes(tName, types)
			e.CastType = "*" + tName
		}
	case "tuple_expr":
		e.Kind = ExprTuple
		for i := 0; i < n.NamedChildCount(); i++ {
			if child := n.NamedChild(i); w.Type(child) != "comment" {
				e.Args = append(e.Args, lowerExpr(child, w, types, calls, uses))
			}
		}
	case "array_literal":
		e.Kind, e.Op = ExprBytes, "array"
		for i := 0; i < n.NamedChildCount(); i++ {
			if child := n.NamedChild(i); w.Type(child) != "comment" {
				e.Args = append(e.Args, lowerExpr(child, w, types, calls, uses))
			}
		}
	case "chan_expr":
		e.Kind = ExprCast
		if tp := w.Field(n, "elem"); tp != nil {
			tName := cleanTypeText(w.Text(tp))
			recordCustomTypes(tName, types)
			e.CastType = "chan<" + tName + ">"
		}
		e.Left = lowerExpr(w.Field(n, "capacity"), w, types, calls, uses)
	}
	return e
}

func shallowInferReturn(params []MemberDef, stmts []*StmtHIR, tail *ExprHIR, structs map[string]map[string]string) string {
	locals := make(map[string]string, len(params)+8)
	for _, p := range params {
		locals[p.Name] = p.Type
	}
	var walkStmts func([]*StmtHIR) string
	walkStmts = func(list []*StmtHIR) string {
		for _, s := range list {
			switch s.Kind {
			case StmtLet:
				if s.Type != "" {
					locals[s.Name] = s.Type
				} else if t := shallowExprType(s.Expr, locals, structs); t != "" {
					locals[s.Name] = t
				}
			case StmtReturn:
				if s.Expr == nil {
					return "void"
				}
				if t := shallowExprType(s.Expr, locals, structs); t != "" {
					return t
				}
			case StmtArena, StmtRfork, StmtPar:
				if r := walkStmts(s.Body); r != "" && r != "void" {
					return r
				}
			case StmtExpr:
				if s.Expr != nil && s.Expr.Kind == ExprIf {
					if r := walkStmts(s.Expr.Then); r != "" && r != "void" {
						return r
					}
					if r := walkStmts(s.Expr.Else); r != "" && r != "void" {
						return r
					}
				}
			}
		}
		return ""
	}
	if r := walkStmts(stmts); r != "" {
		return r
	}
	if tail != nil {
		if t := shallowExprType(tail, locals, structs); t != "" {
			return t
		}
	}
	return "void"
}

func shallowExprType(e *ExprHIR, locals map[string]string, structs map[string]map[string]string) string {
	if e == nil {
		return "void"
	}
	switch e.Kind {
	case ExprInt:
		return intLiteralType(e.Text)
	case ExprFloat:
		if strings.HasSuffix(e.Text, "f32") {
			return "f32"
		}
		return "f64"
	case ExprUnit:
		return unitLiteralType(e.Text)
	case ExprBool:
		return "bool"
	case ExprStr:
		return "str"
	case ExprBytes:
		if e.Op != "array" {
			return "[]u8"
		}
		var first string
		if len(e.Args) != 0 {
			first = shallowExprType(e.Args[0], locals, structs)
		}
		return arrayLiteralType(e, "", first)
	case ExprIdent:
		return locals[e.Name]
	case ExprScopedIdent:
		return e.Scope
	case ExprStructLit:
		return e.Name
	case ExprField:
		if structs != nil {
			ot := strings.TrimPrefix(strings.TrimPrefix(shallowExprType(e.Left, locals, structs), "&mut "), "&")
			if fm, ok := structs[ot]; ok {
				return fm[e.Name]
			}
		}
		return ""
	case ExprCast:
		return e.CastType
	case ExprTry:
		return strings.TrimPrefix(strings.TrimPrefix(shallowExprType(e.Left, locals, structs), "!"), "?")
	case ExprUnary:
		if e.Op == "!" {
			return "bool"
		}
		return shallowExprType(e.Left, locals, structs)
	case ExprBinary:
		switch e.Op {
		case "==", "!=", "<", "<=", ">", ">=", "&&", "||":
			return "bool"
		}
		if t := shallowExprType(e.Left, locals, structs); t != "" {
			return t
		}
		return "i32"
	case ExprIf:
		if e.Right != nil {
			return shallowExprType(e.Right, locals, structs)
		}
	}
	return ""
}

// Array literals have a fixed length, even when a slice is expected. With
// no element context the compiler uses the first element, or u8 for [].
func arrayLiteralType(e *ExprHIR, hint, first string) string {
	if hint == "" {
		if len(e.Args) == 0 {
			return "[0]u8"
		}
		if first == "" {
			return ""
		}
		hint = first
	}
	return "[" + strconv.Itoa(len(e.Args)) + "]" + hint
}

func intLiteralType(lit string) string {
	for _, suf := range []string{"usize", "isize", "u128", "i128", "u64", "u32", "u16", "u8", "i64", "i32", "i16", "i8"} {
		if strings.HasSuffix(lit, suf) {
			return suf
		}
	}
	if lit == "usize" {
		return "usize"
	}
	return "i64"
}

func unitLiteralType(lit string) string {
	if strings.HasPrefix(lit, "$") {
		return "Money"
	}
	for _, ds := range []string{"ns", "us", "ms", "s", "m", "h"} {
		if strings.HasSuffix(lit, ds) && !strings.HasSuffix(lit, "Bs") {
			return "Duration"
		}
	}
	return "Bytes"
}

func cleanTypeText(s string) string {
	// Type spans can include comments between a delimiter and a parameter.
	if strings.Contains(s, "/") {
		var plain strings.Builder
		for len(s) > 0 {
			i := strings.IndexByte(s, '/')
			if i < 0 {
				plain.WriteString(s)
				break
			}
			plain.WriteString(s[:i])
			switch {
			case strings.HasPrefix(s[i:], "/*"):
				_, s, _ = strings.Cut(s[i+2:], "*/")
			case strings.HasPrefix(s[i:], "//"):
				_, s, _ = strings.Cut(s[i+2:], "\n")
			default:
				plain.WriteByte('/')
				s = s[i+1:]
				continue
			}
			plain.WriteByte(' ')
		}
		s = plain.String()
	}
	return strings.Join(strings.Fields(s), " ")
}

func splitGenericType(t string) (string, []string) {
	t = strings.TrimSpace(t)
	lt := strings.IndexByte(t, '<')
	if lt <= 0 || !strings.HasSuffix(t, ">") {
		return t, nil
	}
	base := strings.TrimSpace(t[:lt])
	args := splitGenericArgs(t[lt+1 : len(t)-1])
	return base, args
}

func splitGenericArgs(inner string) []string {
	var args []string
	depth := 0
	start := 0
	for i := 0; i < len(inner); i++ {
		switch inner[i] {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if part := strings.TrimSpace(inner[start:i]); part != "" {
					args = append(args, part)
				}
				start = i + 1
			}
		}
	}
	if part := strings.TrimSpace(inner[start:]); part != "" {
		args = append(args, part)
	}
	return args
}

func splitErrorUnion(t string) (okType string, errTypes []string, isUnion bool) {
	t = strings.TrimSpace(t)
	depthAngle, depthParen := 0, 0
	for i := 0; i < len(t); i++ {
		switch t[i] {
		case '<':
			depthAngle++
		case '>':
			if depthAngle > 0 {
				depthAngle--
			}
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '!':
			if i > 0 && depthAngle == 0 && depthParen == 0 {
				okType = strings.TrimSpace(t[:i])
				rest := strings.TrimSpace(t[i+1:])
				if strings.HasPrefix(rest, "(") && strings.HasSuffix(rest, ")") {
					rest = strings.TrimSpace(rest[1 : len(rest)-1])
				}
				for _, part := range strings.Split(rest, "|") {
					if ep := strings.TrimSpace(part); ep != "" {
						errTypes = append(errTypes, ep)
					}
				}
				if okType != "" && len(errTypes) > 0 {
					return okType, errTypes, true
				}
			}
		}
	}
	return t, nil, false
}

func recordCustomTypes(t string, m map[string]struct{}) {
	t = strings.TrimSpace(t)
	if okTy, errTys, isU := splitErrorUnion(t); isU {
		recordCustomTypes(okTy, m)
		for _, et := range errTys {
			recordCustomTypes(et, m)
		}
		return
	}
	for _, pfx := range []string{"!", "?", "&mut ", "&", "*mut ", "*", "[]mut ", "[]"} {
		for strings.HasPrefix(t, pfx) {
			t = strings.TrimSpace(strings.TrimPrefix(t, pfx))
		}
	}
	if strings.HasPrefix(t, "(") && strings.HasSuffix(t, ")") {
		for _, elem := range splitGenericArgs(t[1 : len(t)-1]) {
			recordCustomTypes(elem, m)
		}
		return
	}
	if strings.HasPrefix(t, "[") {
		if idx := strings.IndexByte(t, ']'); idx >= 0 {
			recordCustomTypes(t[idx+1:], m)
			return
		}
	}
	if base, args := splitGenericType(t); len(args) > 0 {
		if base != "chan" && base != "Idx" && !isBuiltinType(base) {
			m[base] = struct{}{}
		}
		for _, arg := range args {
			recordCustomTypes(arg, m)
		}
		return
	}
	if t != "" && !isBuiltinType(t) {
		m[t] = struct{}{}
	}
}

func isBuiltinType(t string) bool {
	_, ok := ir.LookupPrimitive(t)
	return ok
}

func isBuiltinFunc(name string) bool {
	switch name {
	case "println", "print", "eprintln", "eprint", "assert", "assert_eq", "clunk", "some", "len", "min", "max",
		"money_mul_bps", "vec4f", "vec4i", "vec16u8", "timeout", "mul_hi", "mul_wide":
		return true
	}
	return false
}

func isBuiltinScope(scope string) bool {
	switch scope {
	case "wire", "simd", "memfs", "simclock", "verify", "plan9", "p9", "clock", "gpu", "dom", "net", "sci", "decimal", "math",
		"str", "arena", "money", "opt", "os", "fs", "io", "rand", "atomic", "cancel", "mem", "disk", "log", "proc":
		return true
	}
	return embedded.IsImport(scope) || strings.HasPrefix(scope, "sys.")
}

func exprDotChain(e *ExprHIR) (string, bool) {
	if e == nil {
		return "", false
	}
	switch e.Kind {
	case ExprIdent:
		if e.Name == "" {
			return "", false
		}
		return e.Name, true
	case ExprField:
		left, ok := exprDotChain(e.Left)
		if !ok || e.Name == "" {
			return "", false
		}
		return left + "." + e.Name, true
	default:
		return "", false
	}
}

func firstDotSegment(s string) string {
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		return s[:idx]
	}
	return s
}

func isNumericType(t string) bool {
	if ty, ok := ir.LookupPrimitive(t); ok {
		return ty.IsNumeric() && !ty.IsUnit()
	}
	return false
}

func mergeUses(a, b []ir.UsesRow) []ir.UsesRow {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	combined := make([]ir.UsesRow, 0, len(a)+len(b))
	combined = append(combined, a...)
	combined = append(combined, b...)
	return normalizeUses(combined)
}

func sortedKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
