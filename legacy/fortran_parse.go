package legacy

import (
	"fmt"
	"strconv"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/fortran"
)

// FortranUnit is the structured AST and layout model extracted from real Fortran
// via standalone `gotreesitter/grammars/fortran`.
type FortranUnit struct {
	SourceFile      string
	ModuleName      string // non-empty when parsed from a Fortran 90+ MODULE ... CONTAINS block
	Kind            string // "subroutine", "function", "program"
	Name            string
	ResultVar       string
	Params          []string
	HasImplicitNone bool
	SourceLines     int
	Vars            []FortranVar
	VarsByName      map[string]*FortranVar
	Commons         []FortranCommon
	Equivalences    []FortranEquiv
	Body            []FortranStmt
	Procedures      []*FortranUnit // all procedures declared in a MODULE (including primary)
	Hazards         []PortHazard
}

// FortranDim describes one dimension of a Fortran array (default lower bound "1").
type FortranDim struct {
	Lower   string // e.g. "1" or "0"
	Upper   string // e.g. "M", "N", "N-1"
	Assumed bool   // true for assumed-shape `:` dummy dimensions
}

// FortranVar represents a declared (or implicitly typed) Fortran variable or array.
type FortranVar struct {
	Name      string
	KudaName  string
	BaseType  string // "f64", "f32", "i64", "bool"
	Intent    string // "in", "out", "inout", "local", "result"
	IsParam   bool
	Dims      []FortranDim
	IsSave    bool
	IsTarget  bool
	IsPointer bool
	IsConst   bool
	Line      int
	EndLine   int
}

// IsArray reports whether v has one or more dimensions.
func (v FortranVar) IsArray() bool { return len(v.Dims) > 0 }

// HasAssumedShape reports whether any dimension of v is assumed-shape (`:`).
func (v FortranVar) HasAssumedShape() bool {
	for _, d := range v.Dims {
		if d.Assumed {
			return true
		}
	}
	return false
}

// FortranCommon captures a legacy COMMON block.
type FortranCommon struct {
	BlockName string
	Vars      []string
	Line      int
}

// FortranEquiv captures a legacy EQUIVALENCE aliasing group.
type FortranEquiv struct {
	Vars []string
	Line int
}

// FortranStmt is an executable statement inside a Fortran unit.
type FortranStmt interface {
	ftnStmtLine() int
}

type FtnAssign struct {
	TargetName  string
	Indices     []FtnExpr // empty for scalar or whole-array assignment (e.g. C = MATMUL(A, B))
	TargetSlice *FtnSlice // non-nil for 1-based slice assignment (e.g. OUT(2:N-1) = ...)
	Value       FtnExpr
	Line        int
}

func (s *FtnAssign) ftnStmtLine() int { return s.Line }

type FtnWhere struct {
	Mask      FtnExpr
	Body      []FortranStmt
	Elsewhere []FortranStmt
	Line      int
	EndLine   int
}

func (s *FtnWhere) ftnStmtLine() int { return s.Line }

type FtnDo struct {
	Var     string
	Start   FtnExpr
	End     FtnExpr
	Step    FtnExpr // nil => 1
	Body    []FortranStmt
	Line    int
	EndLine int
}

func (s *FtnDo) ftnStmtLine() int { return s.Line }

type FtnIf struct {
	Cond    FtnExpr
	Then    []FortranStmt
	Else    []FortranStmt
	Line    int
	EndLine int
}

func (s *FtnIf) ftnStmtLine() int { return s.Line }

type FtnReturn struct {
	Line int
}

func (s *FtnReturn) ftnStmtLine() int { return s.Line }

// FtnExpr is a parsed Fortran expression.
type FtnExpr interface {
	isFtnExpr()
}

type FtnLitFloat struct {
	Raw string
	Val float64
}

func (FtnLitFloat) isFtnExpr() {}

type FtnLitInt struct {
	Raw string
	Val int64
}

func (FtnLitInt) isFtnExpr() {}

type FtnVarRef struct {
	Name string
}

func (FtnVarRef) isFtnExpr() {}

type FtnIndex struct {
	Array string
	Args  []FtnExpr
}

func (FtnIndex) isFtnExpr() {}

// FtnSlice represents a 1-based Fortran array section such as A(1:N), B(2:N-1), or A(:).
type FtnSlice struct {
	Array string
	Lo    FtnExpr // nil => array lower bound (1)
	Hi    FtnExpr // nil => array upper bound (len)
	Step  FtnExpr // nil => 1
}

func (FtnSlice) isFtnExpr() {}

type FtnCall struct {
	Func string // uppercase intrinsic or function name (DOT_PRODUCT, MATMUL, SQRT, ABS, ...)
	Args []FtnExpr
}

func (FtnCall) isFtnExpr() {}

type FtnUnary struct {
	Op   string // "-", "+", "NOT"
	Expr FtnExpr
}

func (FtnUnary) isFtnExpr() {}

type FtnBinary struct {
	Op    string // "+", "-", "*", "/", "**", "==", "!=", "<", "<=", ">", ">=", "&&", "||"
	Left  FtnExpr
	Right FtnExpr
}

func (FtnBinary) isFtnExpr() {}

// ParseFortran parses Fortran source via standalone `gotreesitter/grammars/fortran`.
// Supports standalone SUBROUTINE/FUNCTION/PROGRAM units as well as Fortran 90/95
// MODULE ... CONTAINS containers with multiple procedures.
func ParseFortran(filename string, src []byte) (*FortranUnit, error) {
	lang := fortran.Language()
	parser := gts.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("legacy/fortran: parse %s: %w", filename, err)
	}
	if tree == nil || tree.RootNode() == nil {
		return nil, fmt.Errorf("legacy/fortran: empty parse tree for %s", filename)
	}
	defer tree.Release()

	root := tree.RootNode()
	sourceLines := strings.Count(string(src), "\n") + 1

	// Handle Fortran 90/95 MODULE ... CONTAINS cleanly.
	if modNode := findFirstNodeByType(root, lang, "module"); modNode != nil {
		modName := "FORTRAN_MODULE"
		modHasImplicitNone := false
		var modDecls []*gts.Node
		var procNodes []*gts.Node
		var procKinds []string
		for i := 0; i < modNode.ChildCount(); i++ {
			c := modNode.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			switch c.Type(lang) {
			case "module_statement":
				if nn := findFirstNodeByType(c, lang, "name"); nn != nil {
					modName = strings.ToUpper(strings.TrimSpace(nn.Text(src)))
				}
			case "implicit_statement":
				if strings.Contains(strings.ToUpper(c.Text(src)), "NONE") {
					modHasImplicitNone = true
				}
			case "variable_declaration":
				modDecls = append(modDecls, c)
			case "internal_procedures":
				for j := 0; j < c.ChildCount(); j++ {
					pc := c.Child(j)
					if pc == nil || !pc.IsNamed() {
						continue
					}
					if k := pc.Type(lang); k == "subroutine" || k == "function" {
						procNodes = append(procNodes, pc)
						procKinds = append(procKinds, k)
					}
				}
			case "subroutine", "function":
				procNodes = append(procNodes, c)
				procKinds = append(procKinds, c.Type(lang))
			}
		}
		if len(procNodes) == 0 {
			return nil, fmt.Errorf("legacy/fortran: module %s contains no subroutine/function", modName)
		}
		var procs []*FortranUnit
		for i, pn := range procNodes {
			pu := parseFortranProcNode(filename, modName, procKinds[i], pn, modDecls, modHasImplicitNone, sourceLines, src, lang)
			if i == 0 {
				pu.Hazards = append([]PortHazard{{
					ID:             "FTN-MOD-001",
					Category:       "module_container",
					Risk:           RiskLow,
					SourceLine:     int(modNode.StartPoint().Row) + 1,
					SourceEndLine:  int(modNode.EndPoint().Row) + 1,
					Symbol:         modName,
					Construct:      fmt.Sprintf("MODULE %s", modName),
					Description:    fmt.Sprintf("Fortran 90/95 MODULE %s encapsulates %d procedure(s)", modName, len(procNodes)),
					Mitigation:     "Map MODULE namespace directly to Kuda `pkg` with explicit exported PascalCase `func` items",
					AutoVerifiable: true,
				}}, pu.Hazards...)
			}
			procs = append(procs, pu)
		}
		primary := procs[0]
		primary.Procedures = procs
		if root.HasError() {
			primary.Hazards = append(primary.Hazards, PortHazard{
				ID:             fmt.Sprintf("FTN-PARSE-%03d", len(primary.Hazards)+1),
				Category:       "parse_recovery",
				Risk:           RiskHigh,
				SourceLine:     1,
				SourceEndLine:  sourceLines,
				Symbol:         primary.Name,
				Construct:      "syntax_recovery",
				Description:    "Fortran CST contained syntax recovery nodes; inspect legacy F77 extensions",
				Mitigation:     "Verify fixed-form columns and dialect extensions before cutover",
				AutoVerifiable: false,
			})
		}
		return primary, nil
	}

	var unitNode *gts.Node
	unitKind := "subroutine"
	for _, k := range []string{"subroutine", "function", "program"} {
		if n := findFirstNodeByType(root, lang, k); n != nil {
			unitNode = n
			unitKind = k
			break
		}
	}
	if unitNode == nil {
		return nil, fmt.Errorf("legacy/fortran: no subroutine/function/program found in %s", filename)
	}

	unit := parseFortranProcNode(filename, "", unitKind, unitNode, nil, false, sourceLines, src, lang)
	unit.Procedures = []*FortranUnit{unit}

	if root.HasError() {
		unit.Hazards = append(unit.Hazards, PortHazard{
			ID:             fmt.Sprintf("FTN-PARSE-%03d", len(unit.Hazards)+1),
			Category:       "parse_recovery",
			Risk:           RiskHigh,
			SourceLine:     1,
			SourceEndLine:  unit.SourceLines,
			Symbol:         unit.Name,
			Construct:      "syntax_recovery",
			Description:    "Fortran CST contained syntax recovery nodes; inspect legacy F77 extensions",
			Mitigation:     "Verify fixed-form columns and dialect extensions before cutover",
			AutoVerifiable: false,
		})
	}

	return unit, nil
}

func parseFortranProcNode(filename, modName, unitKind string, unitNode *gts.Node, inheritedDecls []*gts.Node, inheritedImplicitNone bool, sourceLines int, src []byte, lang *gts.Language) *FortranUnit {
	unit := &FortranUnit{
		SourceFile:      filename,
		ModuleName:      modName,
		Kind:            unitKind,
		Name:            "FORTRAN_UNIT",
		HasImplicitNone: inheritedImplicitNone,
		SourceLines:     sourceLines,
		VarsByName:      make(map[string]*FortranVar),
	}

	hzIdx := 0
	addHazard := func(prefix, cat string, risk RiskLevel, line, endLine int, sym, construct, desc, mit string, autoVerify bool) {
		hzIdx++
		unit.Hazards = append(unit.Hazards, PortHazard{
			ID:             fmt.Sprintf("FTN-%s-%03d", prefix, hzIdx),
			Category:       cat,
			Risk:           risk,
			SourceLine:     line,
			SourceEndLine:  endLine,
			Symbol:         sym,
			Construct:      construct,
			Description:    desc,
			Mitigation:     mit,
			AutoVerifiable: autoVerify,
		})
	}

	paramSet := map[string]bool{}
	for _, d := range inheritedDecls {
		parseFortranVarDecl(unit, d, src, lang, paramSet, addHazard)
	}

	// 1. Parse header statement (subroutine_statement / function_statement / program_statement).
	for i := 0; i < unitNode.ChildCount(); i++ {
		c := unitNode.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		switch c.Type(lang) {
		case "subroutine_statement", "function_statement", "program_statement":
			if nn := c.ChildByFieldName("name", lang); nn != nil {
				unit.Name = strings.ToUpper(strings.TrimSpace(nn.Text(src)))
			}
			if pn := c.ChildByFieldName("parameters", lang); pn != nil {
				for j := 0; j < pn.ChildCount(); j++ {
					id := pn.Child(j)
					if id != nil && id.IsNamed() && id.Type(lang) == "identifier" {
						pName := strings.ToUpper(strings.TrimSpace(id.Text(src)))
						unit.Params = append(unit.Params, pName)
						paramSet[pName] = true
					}
				}
			}
			if unitKind == "function" {
				unit.ResultVar = unit.Name
				if rn := findFirstNodeByType(c, lang, "function_result"); rn != nil {
					if id := findFirstNodeByType(rn, lang, "identifier"); id != nil {
						unit.ResultVar = strings.ToUpper(strings.TrimSpace(id.Text(src)))
					}
				}
			}

		case "implicit_statement":
			if strings.Contains(strings.ToUpper(c.Text(src)), "NONE") {
				unit.HasImplicitNone = true
			}

		case "variable_declaration":
			parseFortranVarDecl(unit, c, src, lang, paramSet, addHazard)

		case "common_statement":
			line := int(c.StartPoint().Row) + 1
			blk := "BLANK"
			var vars []string
			if vg := findFirstNodeByType(c, lang, "variable_group"); vg != nil {
				if nn := findFirstNodeByType(vg, lang, "name"); nn != nil {
					blk = strings.ToUpper(strings.TrimSpace(nn.Text(src)))
				}
				var ids []*gts.Node
				collectNodesByType(vg, lang, "identifier", &ids)
				for _, id := range ids {
					vars = append(vars, strings.ToUpper(strings.TrimSpace(id.Text(src))))
				}
			}
			unit.Commons = append(unit.Commons, FortranCommon{BlockName: blk, Vars: vars, Line: line})
			addHazard("COMMON", "common_block", RiskHigh, line, line, blk,
				fmt.Sprintf("COMMON /%s/", blk),
				fmt.Sprintf("COMMON /%s/ (%s) shares mutable global state by positional memory layout", blk, strings.Join(vars, ", ")),
				"Replace COMMON block with an explicit Kuda @repr(c) context struct passed by &mut reference", false)

		case "equivalence_statement":
			line := int(c.StartPoint().Row) + 1
			var vars []string
			var ids []*gts.Node
			collectNodesByType(c, lang, "identifier", &ids)
			for _, id := range ids {
				vars = append(vars, strings.ToUpper(strings.TrimSpace(id.Text(src))))
			}
			unit.Equivalences = append(unit.Equivalences, FortranEquiv{Vars: vars, Line: line})
			addHazard("EQUIV", "equivalence_alias", RiskCritical, line, line, strings.Join(vars, ","),
				"EQUIVALENCE",
				fmt.Sprintf("EQUIVALENCE (%s) aliases distinct variables onto overlapping storage (breaks non-aliasing & type safety)", strings.Join(vars, ", ")),
				"Replace EQUIVALENCE with an explicit @wire_overlay view or remove aliasing before applying restrict", false)

		case "save_statement":
			line := int(c.StartPoint().Row) + 1
			var ids []*gts.Node
			collectNodesByType(c, lang, "identifier", &ids)
			names := make([]string, 0, len(ids))
			for _, id := range ids {
				n := strings.ToUpper(strings.TrimSpace(id.Text(src)))
				names = append(names, n)
			}
			addHazard("SAVE", "save_state", RiskMedium, line, line, strings.Join(names, ","),
				"SAVE",
				fmt.Sprintf("SAVE (%s) retains hidden static state across invocations (non-reentrant)", strings.Join(names, ", ")),
				"Hoist SAVE state into explicit caller-owned Kuda state struct for reentrancy and zero globals", false)

		case "goto_statement":
			line := int(c.StartPoint().Row) + 1
			addHazard("GOTO", "goto_control_flow", RiskHigh, line, line, unit.Name,
				"GOTO",
				"Unstructured Fortran GOTO hinders structured loop vectorization",
				"Rewrite GOTO into structured for/while/if control flow", false)
		}
	}

	// Build VarsByName lookup before parsing statements (so we distinguish array subscripts from function calls!).
	for i := range unit.Vars {
		unit.VarsByName[unit.Vars[i].Name] = &unit.Vars[i]
		if unit.ResultVar != "" && unit.Vars[i].Name == unit.ResultVar {
			unit.Vars[i].Intent = "result"
		}
	}

	// Flag missing IMPLICIT NONE!
	if !unit.HasImplicitNone {
		addHazard("IMPLICIT", "implicit_typing", RiskHigh, 1, 1, unit.Name,
			"missing IMPLICIT NONE",
			"Unit omits IMPLICIT NONE: undeclared I-N default to INTEGER and A-H,O-Z default to REAL(4)!",
			"Add explicit Kuda static types for every variable and verify no unintended single-precision REAL(4) vars", true)
	}

	// 2. Parse executable body statements.
	for i := 0; i < unitNode.ChildCount(); i++ {
		c := unitNode.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		if st := parseFortranStmt(c, src, lang, unit.VarsByName); st != nil {
			unit.Body = append(unit.Body, st)
		}
	}

	// 3. Detect cache-unfriendly row-major traversal, strided DO, slices, and WHERE constructs.
	detectFortranLoopHazards(unit, unit.Body, addHazard)

	return unit
}

func parseFortranVarDecl(unit *FortranUnit, decl *gts.Node, src []byte, lang *gts.Language, paramSet map[string]bool, addHazard hazardAdder) {
	line := int(decl.StartPoint().Row) + 1
	endLine := int(decl.EndPoint().Row) + 1

	baseType := "f64"
	isSinglePrec := false
	if tn := decl.ChildByFieldName("type", lang); tn != nil {
		txt := strings.ToUpper(strings.TrimSpace(tn.Text(src)))
		switch {
		case strings.HasPrefix(txt, "INTEGER"):
			baseType = "i64"
		case strings.HasPrefix(txt, "LOGICAL"):
			baseType = "bool"
		case strings.HasPrefix(txt, "DOUBLE"):
			baseType = "f64"
		case strings.HasPrefix(txt, "REAL"):
			if strings.Contains(txt, "8") || strings.Contains(txt, "64") || strings.Contains(txt, "DP") {
				baseType = "f64"
			} else {
				baseType = "f32"
				isSinglePrec = true
			}
		}
	}

	intent := ""
	var sharedDims []FortranDim
	isSave, isTarget, isPointer, isConst := false, false, false, false

	for i := 0; i < decl.ChildCount(); i++ {
		c := decl.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		if c.Type(lang) == "type_qualifier" {
			qt := strings.ToUpper(strings.TrimSpace(c.Text(src)))
			switch {
			case strings.Contains(qt, "INOUT"):
				intent = "inout"
			case strings.Contains(qt, "OUT"):
				intent = "out"
			case strings.Contains(qt, "IN"):
				intent = "in"
			case strings.HasPrefix(qt, "DIMENSION"):
				if argList := findFirstNodeByType(c, lang, "argument_list"); argList != nil {
					sharedDims = parseFortranDims(argList, src, lang)
				}
			case qt == "SAVE":
				isSave = true
			case qt == "TARGET":
				isTarget = true
			case qt == "POINTER":
				isPointer = true
			case qt == "PARAMETER":
				isConst = true
			}
		}
	}

	for i := 0; i < decl.ChildCount(); i++ {
		c := decl.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		if decl.FieldNameForChild(i, lang) != "declarator" {
			continue
		}
		var vName string
		dims := append([]FortranDim(nil), sharedDims...)
		switch c.Type(lang) {
		case "identifier":
			vName = strings.ToUpper(strings.TrimSpace(c.Text(src)))
		case "sized_declarator":
			if id := findFirstNodeByType(c, lang, "identifier"); id != nil {
				vName = strings.ToUpper(strings.TrimSpace(id.Text(src)))
			}
			if sz := findFirstNodeByType(c, lang, "size"); sz != nil {
				dims = parseFortranDims(sz, src, lang)
			}
		case "init_declarator":
			if id := findFirstNodeByType(c, lang, "identifier"); id != nil {
				vName = strings.ToUpper(strings.TrimSpace(id.Text(src)))
			}
		default:
			if id := findFirstNodeByType(c, lang, "identifier"); id != nil {
				vName = strings.ToUpper(strings.TrimSpace(id.Text(src)))
			}
		}
		if vName == "" {
			continue
		}
		vIntent := intent
		isParam := paramSet[vName]
		if vIntent == "" {
			if isParam {
				vIntent = "inout"
			} else {
				vIntent = "local"
			}
		}
		fv := FortranVar{
			Name:      vName,
			KudaName:  sanitizeIdent(vName),
			BaseType:  baseType,
			Intent:    vIntent,
			IsParam:   isParam,
			Dims:      dims,
			IsSave:    isSave,
			IsTarget:  isTarget,
			IsPointer: isPointer,
			IsConst:   isConst,
			Line:      line,
			EndLine:   endLine,
		}
		unit.Vars = append(unit.Vars, fv)

		// Emit structured porting hazards for array layout, indexing base, aliasing, and precision.
		if len(dims) > 0 {
			hasAssumed := false
			customBase := false
			for _, d := range dims {
				if d.Assumed {
					hasAssumed = true
				} else if d.Lower != "1" {
					customBase = true
				}
			}
			if hasAssumed {
				addHazard("SHAPE", "assumed_shape_array", RiskMedium, line, endLine, vName,
					"DIMENSION(:)",
					fmt.Sprintf("Array %s uses assumed-shape `:` dummy descriptor (runtime length carried in slice header)", vName),
					"Lower to Kuda std.sci ViewND 1-based column-major view with explicit length parameter", true)
			} else if customBase {
				addHazard("BASE", "custom_array_base", RiskHigh, line, endLine, vName,
					formatDims(dims),
					fmt.Sprintf("Array %s uses custom non-1 lower bound %s (severe off-by-one risk in 0-based languages)", vName, formatDims(dims)),
					"Preserve explicit lower-bound offset `(idx - lower)` in Kuda @layout(col_major) descriptor", true)
			} else {
				addHazard("BASE1", "array_base_1", RiskMedium, line, endLine, vName,
					fmt.Sprintf("DIMENSION%s", formatDims(dims)),
					fmt.Sprintf("Array %s uses Fortran 1-based indexing (indices 1..N instead of 0..N-1)", vName),
					"Emit Kuda @layout(col_major, base = 1) with explicit 1-based loops and stride macros", true)
			}
			if len(dims) >= 2 {
				addHazard("COLMAJ", "column_major_layout", RiskMedium, line, endLine, vName,
					fmt.Sprintf("DIMENSION%s", formatDims(dims)),
					fmt.Sprintf("2D+ array %s is column-major in memory (first index contiguous: offset = (i-1) + (j-1)*ld)", vName),
					"Emit Kuda @layout(col_major, base = 1) and column-major stride helper `col2(i, j, ld)`", true)
			}
			if isParam && !isPointer && !isTarget {
				addHazard("RESTRICT", "restrict_aliasing", RiskLow, line, endLine, vName,
					fmt.Sprintf("INTENT(%s) array %s", strings.ToUpper(vIntent), vName),
					fmt.Sprintf("Fortran dummy array %s guarantees non-aliasing on writable buffers (enables SIMD vectorization)", vName),
					"Lower to non-aliasing `restrict` pointer in C23 (`ftlc -O3`) and disjoint Kuda slices", true)
			}
		}
		if isPointer || isTarget {
			addHazard("ALIAS", "pointer_target_aliasing", RiskHigh, line, endLine, vName,
				"POINTER/TARGET",
				fmt.Sprintf("Variable %s carries POINTER/TARGET attribute (may alias other arrays, disallowing restrict)", vName),
				"Disable `restrict` qualifier for aliased target or prove disjointness before vectorizing", false)
		}
		if isSinglePrec {
			addHazard("F32", "float_precision", RiskLow, line, endLine, vName,
				"REAL(4)",
				fmt.Sprintf("Single-precision REAL(4) %s has ~7 decimal digits (verify accumulation error vs f64)", vName),
				"Keep f32 or verify promotion to f64 against golden tolerance", true)
		}
	}
}

func parseFortranDims(node *gts.Node, src []byte, lang *gts.Language) []FortranDim {
	var dims []FortranDim
	for i := 0; i < node.ChildCount(); i++ {
		c := node.Child(i)
		if c == nil || !c.IsNamed() {
			continue
		}
		if c.Type(lang) == "extent_specifier" {
			txt := strings.TrimSpace(c.Text(src))
			if txt == ":" {
				dims = append(dims, FortranDim{Lower: "1", Upper: "LEN", Assumed: true})
				continue
			}
			parts := strings.SplitN(txt, ":", 2)
			if len(parts) == 2 {
				lo := strings.TrimSpace(parts[0])
				hi := strings.TrimSpace(parts[1])
				if lo == "" {
					lo = "1"
				}
				if hi == "" {
					hi = "LEN"
					dims = append(dims, FortranDim{Lower: strings.ToUpper(lo), Upper: hi, Assumed: true})
					continue
				}
				dims = append(dims, FortranDim{Lower: strings.ToUpper(lo), Upper: strings.ToUpper(hi)})
				continue
			}
		}
		dims = append(dims, FortranDim{
			Lower: "1",
			Upper: strings.ToUpper(strings.TrimSpace(c.Text(src))),
		})
	}
	return dims
}

func formatDims(dims []FortranDim) string {
	parts := make([]string, len(dims))
	for i, d := range dims {
		if d.Lower == "1" {
			parts[i] = d.Upper
		} else {
			parts[i] = d.Lower + ":" + d.Upper
		}
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

// ── Fortran Statement & Expression Parsing ────────────────────────────────────

func parseFortranStmt(node *gts.Node, src []byte, lang *gts.Language, vars map[string]*FortranVar) FortranStmt {
	line := int(node.StartPoint().Row) + 1
	endLine := int(node.EndPoint().Row) + 1

	switch node.Type(lang) {
	case "assignment_statement":
		left := node.ChildByFieldName("left", lang)
		right := node.ChildByFieldName("right", lang)
		if left == nil || right == nil {
			return nil
		}
		st := &FtnAssign{
			Value: parseFortranExpr(right, src, lang, vars),
			Line:  line,
		}
		if left.Type(lang) == "call_expression" {
			if id := findFirstNodeByType(left, lang, "identifier"); id != nil {
				st.TargetName = strings.ToUpper(strings.TrimSpace(id.Text(src)))
			}
			if argList := findFirstNodeByType(left, lang, "argument_list"); argList != nil {
				var extNode *gts.Node
				for i := 0; i < argList.ChildCount(); i++ {
					a := argList.Child(i)
					if a != nil && a.IsNamed() {
						if a.Type(lang) == "extent_specifier" {
							extNode = a
							break
						}
					}
				}
				if extNode != nil {
					sl := parseExtentSlice(st.TargetName, extNode, src, lang, vars)
					st.TargetSlice = &sl
				} else {
					for i := 0; i < argList.ChildCount(); i++ {
						a := argList.Child(i)
						if a != nil && a.IsNamed() {
							st.Indices = append(st.Indices, parseFortranExpr(a, src, lang, vars))
						}
					}
				}
			}
		} else {
			st.TargetName = strings.ToUpper(strings.TrimSpace(left.Text(src)))
		}
		return st

	case "where_statement":
		ws := &FtnWhere{Line: line, EndLine: endLine}
		gotMask := false
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			switch c.Type(lang) {
			case "parenthesized_expression":
				if !gotMask {
					ws.Mask = parseFortranExpr(c, src, lang, vars)
					gotMask = true
				}
			case "elsewhere_clause":
				for j := 0; j < c.ChildCount(); j++ {
					ec := c.Child(j)
					if ec != nil && ec.IsNamed() {
						if es := parseFortranStmt(ec, src, lang, vars); es != nil {
							ws.Elsewhere = append(ws.Elsewhere, es)
						}
					}
				}
			case "end_where_statement":
				// done
			default:
				if bs := parseFortranStmt(c, src, lang, vars); bs != nil {
					ws.Body = append(ws.Body, bs)
				}
			}
		}
		return ws

	case "do_loop":
		doSt := &FtnDo{Line: line, EndLine: endLine}
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			switch c.Type(lang) {
			case "do_statement":
				if lce := findFirstNodeByType(c, lang, "loop_control_expression"); lce != nil {
					var parts []*gts.Node
					for j := 0; j < lce.ChildCount(); j++ {
						p := lce.Child(j)
						if p != nil && p.IsNamed() {
							parts = append(parts, p)
						}
					}
					if len(parts) >= 3 {
						doSt.Var = strings.ToUpper(strings.TrimSpace(parts[0].Text(src)))
						doSt.Start = parseFortranExpr(parts[1], src, lang, vars)
						doSt.End = parseFortranExpr(parts[2], src, lang, vars)
						if len(parts) >= 4 {
							doSt.Step = parseFortranExpr(parts[3], src, lang, vars)
						}
					}
				}
			case "end_do_loop_statement":
				// done
			default:
				if bs := parseFortranStmt(c, src, lang, vars); bs != nil {
					doSt.Body = append(doSt.Body, bs)
				}
			}
		}
		return doSt

	case "if_statement":
		ifSt := &FtnIf{Line: line, EndLine: endLine}
		gotCond := false
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			switch c.Type(lang) {
			case "parenthesized_expression":
				if !gotCond {
					ifSt.Cond = parseFortranExpr(c, src, lang, vars)
					gotCond = true
				}
			case "else_clause":
				for j := 0; j < c.ChildCount(); j++ {
					ec := c.Child(j)
					if ec != nil && ec.IsNamed() {
						if es := parseFortranStmt(ec, src, lang, vars); es != nil {
							ifSt.Else = append(ifSt.Else, es)
						}
					}
				}
			case "end_if_statement":
				// done
			default:
				if bs := parseFortranStmt(c, src, lang, vars); bs != nil {
					ifSt.Then = append(ifSt.Then, bs)
				}
			}
		}
		return ifSt

	case "return_statement":
		return &FtnReturn{Line: line}
	}
	return nil
}

func parseFortranExpr(node *gts.Node, src []byte, lang *gts.Language, vars map[string]*FortranVar) FtnExpr {
	if node == nil {
		return FtnLitInt{Raw: "0", Val: 0}
	}
	switch node.Type(lang) {
	case "parenthesized_expression":
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c != nil && c.IsNamed() {
				return parseFortranExpr(c, src, lang, vars)
			}
		}

	case "number_literal":
		raw := strings.TrimSpace(node.Text(src))
		// Normalize Fortran double exponents (1.0D0 -> 1.0e0) and kind suffixes (1.0_8 -> 1.0).
		norm := raw
		if idx := strings.IndexByte(norm, '_'); idx >= 0 {
			norm = norm[:idx]
		}
		isFloat := strings.ContainsAny(norm, ".dDeE")
		if isFloat {
			fStr := strings.ReplaceAll(strings.ReplaceAll(norm, "D", "e"), "d", "e")
			v, _ := strconv.ParseFloat(fStr, 64)
			return FtnLitFloat{Raw: fStr, Val: v}
		}
		iv, _ := strconv.ParseInt(norm, 10, 64)
		return FtnLitInt{Raw: norm, Val: iv}

	case "identifier":
		return FtnVarRef{Name: strings.ToUpper(strings.TrimSpace(node.Text(src)))}

	case "unary_expression":
		arg := node.ChildByFieldName("argument", lang)
		op := "-"
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c != nil && !c.IsNamed() {
				t := strings.ToUpper(strings.TrimSpace(c.Text(src)))
				if t == "-" || t == "+" || t == ".NOT." {
					if t == ".NOT." {
						op = "NOT"
					} else {
						op = t
					}
					break
				}
			}
		}
		return FtnUnary{Op: op, Expr: parseFortranExpr(arg, src, lang, vars)}

	case "math_expression", "relational_expression", "logical_expression":
		left := node.ChildByFieldName("left", lang)
		right := node.ChildByFieldName("right", lang)
		op := "+"
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c != nil && !c.IsNamed() {
				t := strings.ToUpper(strings.TrimSpace(c.Text(src)))
				if t != "" {
					op = normalizeFortranOp(t)
					break
				}
			}
		}
		return FtnBinary{
			Op:    op,
			Left:  parseFortranExpr(left, src, lang, vars),
			Right: parseFortranExpr(right, src, lang, vars),
		}

	case "call_expression":
		var name string
		var args []FtnExpr
		var extNode *gts.Node
		for i := 0; i < node.ChildCount(); i++ {
			c := node.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			if c.Type(lang) == "identifier" && name == "" {
				name = strings.ToUpper(strings.TrimSpace(c.Text(src)))
			} else if c.Type(lang) == "argument_list" {
				for j := 0; j < c.ChildCount(); j++ {
					a := c.Child(j)
					if a != nil && a.IsNamed() {
						if a.Type(lang) == "extent_specifier" {
							extNode = a
							break
						}
						args = append(args, parseFortranExpr(a, src, lang, vars))
					}
				}
			}
		}
		if extNode != nil {
			return parseExtentSlice(name, extNode, src, lang, vars)
		}
		if v, ok := vars[name]; ok && v.IsArray() {
			return FtnIndex{Array: name, Args: args}
		}
		return FtnCall{Func: name, Args: args}
	}
	return FtnVarRef{Name: strings.ToUpper(strings.TrimSpace(node.Text(src)))}
}

func parseExtentSlice(array string, extNode *gts.Node, src []byte, lang *gts.Language, vars map[string]*FortranVar) FtnSlice {
	// Parse `lo:hi[:step]` preserving omitted bounds as nil.
	sl := FtnSlice{Array: array}
	raw := strings.TrimSpace(extNode.Text(src))
	if raw == ":" {
		return sl
	}
	// Collect named children mapped by their position relative to ':' tokens.
	colonIdx := 0
	var slots [3]*gts.Node
	for i := 0; i < extNode.ChildCount(); i++ {
		c := extNode.Child(i)
		if c == nil {
			continue
		}
		if !c.IsNamed() {
			if strings.TrimSpace(c.Text(src)) == ":" && colonIdx < 2 {
				colonIdx++
			}
			continue
		}
		if colonIdx < 3 && slots[colonIdx] == nil {
			slots[colonIdx] = c
		}
	}
	if slots[0] != nil {
		sl.Lo = parseFortranExpr(slots[0], src, lang, vars)
	}
	if slots[1] != nil {
		sl.Hi = parseFortranExpr(slots[1], src, lang, vars)
	}
	if slots[2] != nil {
		sl.Step = parseFortranExpr(slots[2], src, lang, vars)
	}
	return sl
}

func normalizeFortranOp(op string) string {
	switch op {
	case ".GT.", ">":
		return ">"
	case ".GE.", ">=":
		return ">="
	case ".LT.", "<":
		return "<"
	case ".LE.", "<=":
		return "<="
	case ".EQ.", "==":
		return "=="
	case ".NE.", "/=":
		return "!="
	case ".AND.":
		return "&&"
	case ".OR.":
		return "||"
	default:
		return op
	}
}

func detectFortranLoopHazards(unit *FortranUnit, stmts []FortranStmt, addHazard hazardAdder) {
	for _, st := range stmts {
		switch s := st.(type) {
		case *FtnDo:
			if s.Step != nil {
				addHazard("STRIDE_DO", "strided_do_loop", RiskLow, s.Line, s.EndLine, s.Var,
					fmt.Sprintf("DO %s stride", s.Var),
					fmt.Sprintf("Strided DO loop over %s (must preserve positive/negative direction & exact stop bound)", s.Var),
					"Emit direction-aware loop guard guarding step == 0", true)
			}
			// Check nested DO loops for row-major traversal of a 2D column-major array A(outerVar, innerVar).
			for _, inner := range s.Body {
				id, ok2 := inner.(*FtnDo)
				if !ok2 {
					continue
				}
				if usesRowMajorAccess(id.Body, s.Var, id.Var) {
					addHazard("STRIDE", "col_major_stride_order", RiskLow, s.Line, s.EndLine, s.Var+"/"+id.Var,
						fmt.Sprintf("DO %s / DO %s", s.Var, id.Var),
						fmt.Sprintf("Inner loop varies second index %s across column-major array (non-contiguous stride)", id.Var),
						"Keep column-major inner loop over first index for unit-stride AVX2 vectorization", true)
				}
			}
		case *FtnAssign:
			if s.TargetSlice != nil {
				addHazard("SLICE", "array_slice_1based", RiskMedium, s.Line, s.Line, s.TargetName,
					fmt.Sprintf("%s(lo:hi)", s.TargetName),
					fmt.Sprintf("1-based Fortran array slice assignment into %s requires exact offset/length matching", s.TargetName),
					"Lower to Kuda std.sci ViewND 1-based column-major slice with explicit length bounds", true)
			}
		case *FtnWhere:
			addHazard("WHERE", "where_masked", RiskLow, s.Line, s.EndLine, "WHERE",
				"WHERE ... ELSEWHERE ... END WHERE",
				"Fortran WHERE evaluates the mask array element-wise before masked writes",
				"Snapshot mask when LHS overlaps mask expression; emit branchless/vectorizable loop otherwise", true)
		}
	}
}

func usesRowMajorAccess(stmts []FortranStmt, outerVar, innerVar string) bool {
	var checkExpr func(e FtnExpr) bool
	checkExpr = func(e FtnExpr) bool {
		switch ex := e.(type) {
		case FtnIndex:
			if len(ex.Args) == 2 {
				a0, ok0 := ex.Args[0].(FtnVarRef)
				a1, ok1 := ex.Args[1].(FtnVarRef)
				if ok0 && ok1 && a0.Name == outerVar && a1.Name == innerVar {
					return true
				}
			}
			for _, a := range ex.Args {
				if checkExpr(a) {
					return true
				}
			}
		case FtnBinary:
			return checkExpr(ex.Left) || checkExpr(ex.Right)
		case FtnUnary:
			return checkExpr(ex.Expr)
		case FtnCall:
			for _, a := range ex.Args {
				if checkExpr(a) {
					return true
				}
			}
		}
		return false
	}
	for _, st := range stmts {
		if a, ok := st.(*FtnAssign); ok {
			if len(a.Indices) == 2 {
				a0, ok0 := a.Indices[0].(FtnVarRef)
				a1, ok1 := a.Indices[1].(FtnVarRef)
				if ok0 && ok1 && a0.Name == outerVar && a1.Name == innerVar {
					return true
				}
			}
			if checkExpr(a.Value) {
				return true
			}
		}
	}
	return false
}
