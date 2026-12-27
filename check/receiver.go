package check

import (
	"slices"
	"strings"
)

type memberResolver func(*FileIndex, string, string) (*DeclHIR, bool)

// A collection can opt into iteration with a shared, zero-argument Items
// method. The regular call checker resolves its result and checks effects.
func iterationCall(iter *ExprHIR, typ string, fi *FileIndex, resolve memberResolver) *ExprHIR {
	if iter == nil || typ == "" || strings.HasPrefix(typ, "[") || typ == "str" || typ == "any" {
		return nil
	}
	base, _ := splitGenericType(typ)
	md, ok := resolve(fi, typeScope(typ), shortPkgName(base)+".Items")
	if !ok || md.Kind != KindFn || md.Receiver == nil || len(md.Params) != 0 ||
		!strings.HasPrefix(md.Receiver.Type, "&") || strings.HasPrefix(md.Receiver.Type, "&mut ") {
		return nil
	}
	return &ExprHIR{
		Kind: ExprCall, Op: ".", Left: iter, Name: "Items",
		Line: iter.Line, Col: iter.Col, StartB: iter.StartB, EndB: iter.EndB,
	}
}

// A dotted call can name a package, a variable or a computed expression.
// Let the expression checker resolve value receivers before building caller
// edges. A second inference algorithm would miss nested or shadowed types.
// Do not write the result into shared HIR, which a fork may still be using.
func callsWithMethods(d *DeclHIR, fi *FileIndex, resolve memberResolver) []CallRef {
	for _, ref := range d.RawCalls {
		if ref.Scope == "" || isImported(fi, ref.Scope) || isBuiltinScope(ref.Scope) {
			continue
		}
		calls := d.RawCalls
		checkDecl(d, fi, nil, func(file *FileIndex, scope, name string) (*DeclHIR, bool) {
			target, ok := resolve(file, scope, name)
			if ok && target.Kind == KindFn && target.Receiver != nil && file == fi {
				cr := CallRef{Scope: scope, Name: target.ExportName()}
				if !slices.Contains(calls, cr) {
					if len(calls) == len(d.RawCalls) {
						calls = slices.Clone(calls)
					}
					calls = append(calls, cr)
				}
			}
			return target, ok
		}, nil)
		return calls
	}
	return d.RawCalls
}

func mutableMember(m MemberDef) bool {
	return m.Mutable || strings.HasPrefix(m.Type, "&mut ") || strings.HasPrefix(m.Type, "*mut ") || strings.HasPrefix(m.Type, "[]mut ")
}

func receiverRoot(e *ExprHIR) string {
	for e != nil && (e.Kind == ExprField || e.Kind == ExprIndex || e.Kind == ExprSlice || e.Kind == ExprUnary && e.Op == "*") {
		e = e.Left
	}
	if e != nil && e.Kind == ExprIdent {
		return e.Name
	}
	return ""
}

func typeScope(typ string) string {
	base, _ := splitGenericType(typ)
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		return base[:i]
	}
	return ""
}

// Qualify the declaration's type names before substituting arguments.
// In library.Pair<Item, T>, Item belongs to library but T belongs to the caller.
func qualifyType(typ string, params map[string]bool, fi *FileIndex, scope string, resolve memberResolver) string {
	if scope == "" || scope == fi.Package || typ == "" {
		return typ
	}
	prefix, raw := splitLeadingTypeModifiers(typ)
	base, args := splitGenericType(raw)
	if base != "" && !params[base] && !strings.Contains(base, ".") {
		if decl, ok := resolve(fi, scope, base); ok && (decl.Kind == KindStruct || decl.Kind == KindEnum || decl.Kind == KindAlias) {
			base = scope + "." + base
		}
	}
	if len(args) > 0 {
		for i, a := range args {
			args[i] = qualifyType(a, params, fi, scope, resolve)
		}
		base += "<" + strings.Join(args, ", ") + ">"
	}
	return prefix + base
}
