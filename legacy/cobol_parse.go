package legacy

import (
	"fmt"
	"strconv"
	"strings"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars/cobol"
	"github.com/odvcencio/kuda/std/decimal"
)

// COBOLUnit is the structured AST and wire-layout model extracted from a real COBOL
// program via `gotreesitter/grammars/cobol`.
type COBOLUnit struct {
	SourceFile  string
	ProgramID   string
	SourceLines int
	Records     []COBOLRecord
	Fields      []COBOLField
	FieldsByKey map[string]*COBOLField
	Paragraphs  []COBOLParagraph
	Hazards     []PortHazard
}

// COBOLRecord represents a top-level `01` (or standalone `77`) record mapped to a Kuda `@wire(size=N)` struct.
type COBOLRecord struct {
	Name       string
	KudaStruct string
	WireSize   int
	Line       int
	EndLine    int
	Fields     []int // indices into COBOLUnit.Fields
	Overlays   []OverlayReceipt
}

// COBOLField represents one elementary DATA DIVISION item.
type COBOLField struct {
	Level        int
	Name         string
	KudaName     string
	ParentRecord string
	Offset       int
	ByteSize     int
	PicRaw       string
	IsNumeric    bool
	IsEdited     bool
	Digits       int
	Scale        uint8
	Signed       bool
	Usage        decimal.UsageKind
	UsageRaw     string
	Redefines    string
	Occurs       int
	InitValue    string
	Line         int
	EndLine      int
}

// PicSpec returns the decimal.PicSpec for a numeric COBOLField.
func (f COBOLField) PicSpec() decimal.PicSpec {
	return decimal.PicSpec{
		Digits: f.Digits,
		Scale:  f.Scale,
		Signed: f.Signed,
		Usage:  f.Usage,
	}
}

// COBOLParagraph represents one PROCEDURE DIVISION paragraph.
type COBOLParagraph struct {
	Name     string
	KudaName string
	Line     int
	EndLine  int
	Stmts    []COBOLStmt
}

// COBOLStmt is a lowered PROCEDURE DIVISION statement.
type COBOLStmt interface {
	cobolStmtLine() int
}

type CobolMove struct {
	Src         COBOLExpr
	Dst         string
	TargetIndex COBOLExpr // non-nil for OCCURS table element target (1-based)
	Line        int
}

func (s *CobolMove) cobolStmtLine() int { return s.Line }

type CobolCompute struct {
	Target         string
	TargetIndex    COBOLExpr // non-nil for OCCURS table element target (1-based)
	Rounded        bool
	RoundMode      decimal.RoundMode
	ExplicitMode   bool
	Expr           COBOLExpr
	OnSizeError    []COBOLStmt
	NotOnSizeError []COBOLStmt
	Line           int
	EndLine        int
}

func (s *CobolCompute) cobolStmtLine() int { return s.Line }

type CobolArith struct {
	Op             string // "ADD", "SUBTRACT", "MULTIPLY", "DIVIDE"
	LHS            COBOLExpr
	RHS            COBOLExpr
	Target         string
	TargetIndex    COBOLExpr // non-nil for OCCURS table element target (1-based)
	Remainder      string
	Rounded        bool
	RoundMode      decimal.RoundMode
	OnSizeError    []COBOLStmt
	NotOnSizeError []COBOLStmt
	Line           int
	EndLine        int
}

func (s *CobolArith) cobolStmtLine() int { return s.Line }

type CobolIf struct {
	Cond    COBOLExpr
	Then    []COBOLStmt
	Else    []COBOLStmt
	Line    int
	EndLine int
}

func (s *CobolIf) cobolStmtLine() int { return s.Line }

type CobolWhenCond struct {
	Value COBOLExpr
	Thru  COBOLExpr // optional inclusive upper bound (WHEN a THRU b)
}

type CobolWhen struct {
	Conds []CobolWhenCond
	Body  []COBOLStmt
	Line  int
}

type CobolEvaluate struct {
	Subject   COBOLExpr
	IsTrue    bool
	IsFalse   bool
	Whens     []CobolWhen
	WhenOther []COBOLStmt
	Line      int
	EndLine   int
}

func (s *CobolEvaluate) cobolStmtLine() int { return s.Line }

type CobolPerform struct {
	TargetPara string
	ThruPara   string
	Times      COBOLExpr
	VaryingVar string
	From       COBOLExpr
	By         COBOLExpr
	Until      COBOLExpr
	InlineBody []COBOLStmt
	Line       int
	EndLine    int
}

func (s *CobolPerform) cobolStmtLine() int { return s.Line }

type CobolDisplay struct {
	Items []string
	Line  int
}

func (s *CobolDisplay) cobolStmtLine() int { return s.Line }

type CobolStopRun struct {
	Line int
}

func (s *CobolStopRun) cobolStmtLine() int { return s.Line }

type CobolGoto struct {
	Target string
	Line   int
}

func (s *CobolGoto) cobolStmtLine() int { return s.Line }

// COBOLExpr represents a parsed COBOL arithmetic or conditional expression.
type COBOLExpr interface {
	isCobolExpr()
}

type CobolLitNum struct {
	Raw string
	Val decimal.Dec128
}

func (CobolLitNum) isCobolExpr() {}

type CobolLitStr struct {
	Val string
}

func (CobolLitStr) isCobolExpr() {}

type CobolVarRef struct {
	Name string
}

func (CobolVarRef) isCobolExpr() {}

// CobolSubscript represents a 1-based OCCURS table reference such as ACCT-BAL(TX-IDX).
type CobolSubscript struct {
	Name  string
	Index COBOLExpr
}

func (CobolSubscript) isCobolExpr() {}

type CobolUnary struct {
	Op   string // "-", "+", "NOT"
	Expr COBOLExpr
}

func (CobolUnary) isCobolExpr() {}

type CobolBinary struct {
	Op    string // "+", "-", "*", "/", "=", "!=", ">", ">=", "<", "<=", "AND", "OR"
	Left  COBOLExpr
	Right COBOLExpr
}

func (CobolBinary) isCobolExpr() {}

// ParseCOBOL parses COBOL source using standalone `gotreesitter/grammars/cobol`.
func ParseCOBOL(filename string, src []byte, opts PortOptions) (*COBOLUnit, error) {
	lang := cobol.Language()
	parser := gts.NewParser(lang)
	tree, err := parser.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("legacy/cobol: parse %s: %w", filename, err)
	}
	if tree == nil || tree.RootNode() == nil {
		return nil, fmt.Errorf("legacy/cobol: empty parse tree for %s", filename)
	}
	defer tree.Release()

	root := tree.RootNode()
	progNode := findFirstNodeByType(root, lang, "program_definition")
	if progNode == nil {
		return nil, fmt.Errorf("legacy/cobol: no program_definition found in %s", filename)
	}

	unit := &COBOLUnit{
		SourceFile:  filename,
		ProgramID:   "COBOL_UNIT",
		SourceLines: strings.Count(string(src), "\n") + 1,
		FieldsByKey: make(map[string]*COBOLField),
	}

	if nameNode := findFirstNodeByType(progNode, lang, "program_name"); nameNode != nil {
		if id := strings.TrimSpace(nameNode.Text(src)); id != "" {
			unit.ProgramID = strings.ToUpper(id)
		}
	}

	hzIdx := 0
	addHazard := func(prefix, cat string, risk RiskLevel, line, endLine int, sym, construct, desc, mit string, autoVerify bool) {
		hzIdx++
		unit.Hazards = append(unit.Hazards, PortHazard{
			ID:             fmt.Sprintf("COB-%s-%03d", prefix, hzIdx),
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

	// 1. Parse DATA DIVISION entries and compute @wire record layouts & REDEFINES overlays.
	parseCOBOLDataDivision(unit, progNode, src, lang, addHazard)

	// 2. Parse PROCEDURE DIVISION paragraphs & statements.
	if procNode := findFirstNodeByType(progNode, lang, "procedure_division"); procNode != nil {
		parseCOBOLProcedureDivision(unit, procNode, src, lang, opts, addHazard)
	}

	// Index field lookup map after slice is finalized.
	for i := range unit.Fields {
		unit.FieldsByKey[strings.ToUpper(unit.Fields[i].Name)] = &unit.Fields[i]
	}

	// Warn if grammar observed syntax recovery anywhere.
	if root.HasError() {
		addHazard("PARSE", "parse_recovery", RiskHigh, 1, unit.SourceLines, unit.ProgramID,
			"syntax_recovery",
			"COBOL CST contained syntax error recovery nodes; inspect non-standard dialect extensions",
			"Review flagged lines against COBOL-85/2014 standard before cutover", false)
	}

	return unit, nil
}

type hazardAdder func(prefix, cat string, risk RiskLevel, line, endLine int, sym, construct, desc, mit string, autoVerify bool)

func parseCOBOLDataDivision(unit *COBOLUnit, progNode *gts.Node, src []byte, lang *gts.Language, addHazard hazardAdder) {
	dataDiv := findFirstNodeByType(progNode, lang, "data_division")
	if dataDiv == nil {
		return
	}

	var descNodes []*gts.Node
	collectNodesByType(dataDiv, lang, "data_description", &descNodes)

	type groupFrame struct {
		level  int
		recIdx int
		name   string
		offset int
	}
	var curRec *COBOLRecord
	curRecIdx := -1
	recCursor := 0
	fieldByNameInRec := map[string]int{} // upper field name -> index in unit.Fields
	_ = groupFrame{}

	flushRecord := func() {
		if curRecIdx >= 0 {
			unit.Records[curRecIdx].WireSize = recCursor
		}
		curRec = nil
		curRecIdx = -1
		recCursor = 0
		fieldByNameInRec = map[string]int{}
	}

	for _, dn := range descNodes {
		line := int(dn.StartPoint().Row) + 1
		endLine := int(dn.EndPoint().Row) + 1
		level := 0
		var name, picRaw, usageRaw, redefTarget, valRaw string
		occurs := 0
		hasRenames := false

		for i := 0; i < dn.ChildCount(); i++ {
			c := dn.Child(i)
			if c == nil || !c.IsNamed() {
				continue
			}
			switch c.Type(lang) {
			case "level_number":
				level, _ = strconv.Atoi(strings.TrimSpace(c.Text(src)))
			case "entry_name":
				name = strings.ToUpper(strings.TrimSpace(c.Text(src)))
			case "picture_clause":
				picRaw = strings.TrimSpace(c.Text(src))
			case "usage_clause":
				usageRaw = strings.ToUpper(strings.TrimSpace(c.Text(src)))
			case "redefines_clause":
				if qw := findFirstNodeByType(c, lang, "qualified_word"); qw != nil {
					redefTarget = strings.ToUpper(strings.TrimSpace(qw.Text(src)))
				} else {
					parts := strings.Fields(strings.ToUpper(c.Text(src)))
					if len(parts) >= 2 {
						redefTarget = parts[len(parts)-1]
					}
				}
			case "occurs_clause":
				if numN := c.ChildByFieldName("num", lang); numN != nil {
					if n, err := strconv.Atoi(strings.TrimSpace(numN.Text(src))); err == nil && n > 0 {
						occurs = n
						break
					}
				}
				for _, tok := range strings.Fields(c.Text(src)) {
					if n, err := strconv.Atoi(tok); err == nil && n > 0 {
						occurs = n
						break
					}
				}
			case "value_clause":
				if vi := findFirstNodeByType(c, lang, "value_item"); vi != nil {
					valRaw = strings.TrimSpace(vi.Text(src))
				} else {
					valRaw = strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(c.Text(src)), "VALUE"))
				}
			case "renames_clause":
				hasRenames = true
			}
		}

		if level == 0 {
			continue
		}
		if level == 88 {
			// 88-level condition name: tracked safely, no extra wire bytes.
			continue
		}
		if level == 66 || hasRenames {
			addHazard("RENAMES", "renames_overlay", RiskHigh, line, endLine, name,
				"66 RENAMES",
				fmt.Sprintf("Level-66 RENAMES %s creates an overlapping byte slice across multiple fields", name),
				"Lower as explicit zero-copy @wire byte slice view over backing record", false)
			continue
		}

		if name == "" {
			name = fmt.Sprintf("FILLER_%d", line)
		}

		// Top-level 01 or 77 starts a new @wire record.
		if level == 1 || level == 77 {
			flushRecord()
			rec := COBOLRecord{
				Name:       name,
				KudaStruct: toPascalCase(name) + "Wire",
				Line:       line,
				EndLine:    endLine,
			}
			unit.Records = append(unit.Records, rec)
			curRecIdx = len(unit.Records) - 1
			curRec = &unit.Records[curRecIdx]
			if picRaw == "" {
				// Group 01 header; child fields populate wire layout.
				if redefTarget != "" {
					addHazard("REDEF", "redefines_overlay", RiskHigh, line, endLine, name,
						fmt.Sprintf("01 %s REDEFINES %s", name, redefTarget),
						fmt.Sprintf("Top-level record %s overlays %s at offset 0", name, redefTarget),
						"Lower to explicit @wire_overlay view over shared backing byte buffer", true)
				}
				continue
			}
		}

		// Group sub-item without PIC (e.g. 05 DATE-GROUP).
		if picRaw == "" {
			if redefTarget != "" {
				addHazard("REDEF", "redefines_overlay", RiskHigh, line, endLine, name,
					fmt.Sprintf("%02d %s REDEFINES %s", level, name, redefTarget),
					fmt.Sprintf("Group %s overlays %s with distinct sub-field layout", name, redefTarget),
					"Lower to explicit @wire_overlay view sharing target byte offset", true)
			}
			continue
		}

		if curRec == nil {
			rec := COBOLRecord{
				Name:       name,
				KudaStruct: toPascalCase(name) + "Wire",
				Line:       line,
				EndLine:    endLine,
			}
			unit.Records = append(unit.Records, rec)
			curRecIdx = len(unit.Records) - 1
			curRec = &unit.Records[curRecIdx]
		}

		pic := parseCOBOLPic(picRaw)
		usage, isFloatUsage := parseCOBOLUsage(usageRaw)

		if isFloatUsage {
			addHazard("FLOAT", "float_precision", RiskHigh, line, endLine, name,
				usageRaw,
				fmt.Sprintf("Field %s uses %s binary floating-point instead of exact decimal", name, usageRaw),
				"Verify whether exact Dec128 or IEEE f64 matches mainframe contract", false)
		}
		if pic.IsEdited {
			addHazard("EDIT", "pic_edited", RiskMedium, line, endLine, name,
				picRaw,
				fmt.Sprintf("Field %s uses edited numeric mask %s (display formatting mixed with data)", name, picRaw),
				"Separate internal Dec128 value from display formatter on wire output", true)
		}

		byteSize := pic.ByteSize(usage)
		if occurs > 1 {
			addHazard("OCCURS", "occurs_table", RiskMedium, line, endLine, name,
				fmt.Sprintf("OCCURS %d", occurs),
				fmt.Sprintf("COBOL OCCURS %d table %s uses 1-based subscripting", occurs, name),
				"Lower to Kuda fixed array with explicit 1-based index offset check", true)
		}

		offset := recCursor
		if redefTarget != "" {
			if tidx, ok := fieldByNameInRec[redefTarget]; ok {
				targetField := unit.Fields[tidx]
				offset = targetField.Offset
				curRec.Overlays = append(curRec.Overlays, OverlayReceipt{
					Field:      name,
					Target:     redefTarget,
					Offset:     offset,
					ByteSize:   byteSize,
					TargetSize: targetField.ByteSize,
					SourceLine: line,
				})
				risk := RiskHigh
				desc := fmt.Sprintf("Field %s (%s, %d B) REDEFINES %s (%s, %d B) at byte offset %d",
					name, picRaw, byteSize, redefTarget, targetField.PicRaw, targetField.ByteSize, offset)
				if byteSize > targetField.ByteSize {
					risk = RiskCritical
					desc += " — overlay exceeds target byte width!"
				}
				addHazard("REDEF", "redefines_overlay", risk, line, endLine, name,
					fmt.Sprintf("REDEFINES %s", redefTarget), desc,
					"Map both fields to explicit zero-copy @wire_overlay views over the same @wire(size=N) buffer", true)
			} else {
				addHazard("REDEF", "redefines_overlay", RiskHigh, line, endLine, name,
					fmt.Sprintf("REDEFINES %s", redefTarget),
					fmt.Sprintf("REDEFINES target %s is outside current 01 record scope", redefTarget),
					"Verify parent group overlay layout manually in .port-receipt.json", false)
			}
		} else {
			span := byteSize
			if occurs > 1 {
				span *= occurs
			}
			recCursor += span
			if endLine > curRec.EndLine {
				curRec.EndLine = endLine
			}
		}

		if pic.IsNumeric && usage == decimal.UsageComp3 {
			addHazard("COMP3", "comp3_packed", RiskMedium, line, endLine, name,
				fmt.Sprintf("%s COMP-3", picRaw),
				fmt.Sprintf("Packed BCD field %s (%d digits, scale %d, %d wire bytes) requires exact nibble sign encoding (0xC/0xD/0xF)",
					name, pic.Digits, pic.Scale, byteSize),
				"Use std::decimal Dec128 + EncodeComp3/DecodeComp3 (zero float64 drift)", true)
		}
		if pic.IsNumeric && !pic.Signed {
			addHazard("UNSIGN", "pic_unsigned_sign_strip", RiskLow, line, endLine, name,
				picRaw,
				fmt.Sprintf("Unsigned numeric PIC %s strips negative sign (stores magnitude) on COBOL assignment", picRaw),
				"Use decimal::store_pic with signed=false to match GnuCOBOL/IBM unsigned magnitude semantics", true)
		}
		if !pic.IsNumeric {
			addHazard("ALPHA", "fixed_width_padding", RiskLow, line, endLine, name,
				picRaw,
				fmt.Sprintf("Alphanumeric field %s (%d bytes) is fixed-width space-padded (0x20 ASCII / 0x40 EBCDIC)", name, byteSize),
				"Use @wire fixed-width [N]u8 field with EncodeFixedASCII/EncodeFixedEBCDIC codec", true)
		}

		field := COBOLField{
			Level:        level,
			Name:         name,
			KudaName:     sanitizeIdent(name),
			ParentRecord: curRec.Name,
			Offset:       offset,
			ByteSize:     byteSize,
			PicRaw:       picRaw,
			IsNumeric:    pic.IsNumeric,
			IsEdited:     pic.IsEdited,
			Digits:       pic.Digits,
			Scale:        pic.Scale,
			Signed:       pic.Signed,
			Usage:        usage,
			UsageRaw:     usageRaw,
			Redefines:    redefTarget,
			Occurs:       occurs,
			InitValue:    valRaw,
			Line:         line,
			EndLine:      endLine,
		}
		unit.Fields = append(unit.Fields, field)
		fidx := len(unit.Fields) - 1
		curRec.Fields = append(curRec.Fields, fidx)
		fieldByNameInRec[name] = fidx
	}
	flushRecord()
}

type parsedPic struct {
	IsNumeric bool
	IsEdited  bool
	Signed    bool
	Digits    int
	Scale     uint8
	AlphaLen  int
}

func (p parsedPic) ByteSize(usage decimal.UsageKind) int {
	if !p.IsNumeric {
		if p.AlphaLen <= 0 {
			return 1
		}
		return p.AlphaLen
	}
	spec := decimal.PicSpec{Digits: p.Digits, Scale: p.Scale, Signed: p.Signed, Usage: usage}
	return spec.ByteSize()
}

func parseCOBOLPic(raw string) parsedPic {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "PICTURE")
	s = strings.TrimPrefix(s, "PIC")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "IS")
	s = strings.TrimSpace(s)

	var p parsedPic
	afterV := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		rep := 1
		if i+1 < len(s) && s[i+1] == '(' {
			if closeIdx := strings.IndexByte(s[i+2:], ')'); closeIdx >= 0 {
				if n, err := strconv.Atoi(s[i+2 : i+2+closeIdx]); err == nil && n > 0 {
					rep = n
				}
				i = i + 2 + closeIdx
			}
		}
		switch ch {
		case 'S':
			p.Signed = true
			p.IsNumeric = true
		case 'V':
			afterV = true
			p.IsNumeric = true
		case '9':
			p.IsNumeric = true
			p.Digits += rep
			if afterV {
				p.Scale += uint8(rep)
			}
		case 'Z', '*', '$', '+', '-':
			p.IsNumeric = true
			p.IsEdited = true
			if ch == 'Z' || ch == '*' {
				p.Digits += rep
				if afterV {
					p.Scale += uint8(rep)
				}
			}
		case '.':
			p.IsEdited = true
			afterV = true
		case 'X', 'A':
			p.AlphaLen += rep
		}
	}
	if p.IsNumeric && p.Digits == 0 {
		p.Digits = 1
	}
	return p
}

func parseCOBOLUsage(raw string) (decimal.UsageKind, bool) {
	u := strings.ToUpper(strings.TrimSpace(raw))
	switch {
	case strings.Contains(u, "COMP-3") || strings.Contains(u, "COMPUTATIONAL-3") || strings.Contains(u, "PACKED-DECIMAL"):
		return decimal.UsageComp3, false
	case strings.Contains(u, "COMP-5") || strings.Contains(u, "COMPUTATIONAL-5"):
		return decimal.UsageComp5, false
	case strings.Contains(u, "COMP-1") || strings.Contains(u, "COMP-2"):
		return decimal.UsageComp, true
	case strings.Contains(u, "COMP") || strings.Contains(u, "BINARY"):
		return decimal.UsageComp, false
	default:
		return decimal.UsageDisplay, false
	}
}

// ── PROCEDURE DIVISION Parser ─────────────────────────────────────────────────

func parseCOBOLProcedureDivision(unit *COBOLUnit, procNode *gts.Node, src []byte, lang *gts.Language, opts PortOptions, addHazard hazardAdder) {
	var children []*gts.Node
	for i := 0; i < procNode.ChildCount(); i++ {
		c := procNode.Child(i)
		if c != nil && c.IsNamed() {
			children = append(children, c)
		}
	}

	var curPara *COBOLParagraph
	ensurePara := func(line int) *COBOLParagraph {
		if curPara == nil {
			unit.Paragraphs = append(unit.Paragraphs, COBOLParagraph{
				Name:     "ENTRY",
				KudaName: "entry",
				Line:     line,
				EndLine:  line,
			})
			curPara = &unit.Paragraphs[len(unit.Paragraphs)-1]
		}
		return curPara
	}

	i := 0
	for i < len(children) {
		n := children[i]
		kind := n.Type(lang)
		line := int(n.StartPoint().Row) + 1

		if kind == "paragraph_header" || kind == "section_header" {
			pName := strings.TrimSuffix(strings.TrimSpace(n.Text(src)), ".")
			pName = strings.TrimSpace(strings.TrimSuffix(strings.ToUpper(pName), "SECTION"))
			unit.Paragraphs = append(unit.Paragraphs, COBOLParagraph{
				Name:     pName,
				KudaName: sanitizeIdent(pName),
				Line:     line,
				EndLine:  line,
			})
			curPara = &unit.Paragraphs[len(unit.Paragraphs)-1]
			i++
			continue
		}
		if kind == "period" {
			i++
			continue
		}
		stmt, nextIdx := parseOneCOBOLStmt(children, i, src, lang, opts, addHazard)
		if stmt != nil {
			p := ensurePara(line)
			p.Stmts = append(p.Stmts, stmt)
			if endL := int(children[nextIdx-1].EndPoint().Row) + 1; endL > p.EndLine {
				p.EndLine = endL
			}
		}
		if nextIdx <= i {
			i++
		} else {
			i = nextIdx
		}
	}
}

func parseOneCOBOLStmt(nodes []*gts.Node, idx int, src []byte, lang *gts.Language, opts PortOptions, addHazard hazardAdder) (COBOLStmt, int) {
	n := nodes[idx]
	kind := n.Type(lang)
	line := int(n.StartPoint().Row) + 1
	endLine := int(n.EndPoint().Row) + 1

	switch kind {
	case "move_statement":
		srcText := combineFieldNodesText(n, "src", src, lang)
		dstName, dstIdx := parseFieldRefAndSubscript(n, "dst", src, lang)
		if srcText == "" || dstName == "" {
			return nil, idx + 1
		}
		return &CobolMove{
			Src:         parseCOBOLExprText(srcText),
			Dst:         dstName,
			TargetIndex: dstIdx,
			Line:        line,
		}, idx + 1

	case "compute_statement":
		left := n.ChildByFieldName("left", lang)
		right := n.ChildByFieldName("right", lang)
		if left == nil || right == nil {
			return nil, idx + 1
		}
		target, targetIdx, rounded, rmode, explicit := parseArithmeticTargetAndSubscript(left, src, lang, opts)
		expr := parseCOBOLExprText(right.Text(src))
		onErr, notOnErr, nextIdx := parseSizeErrorTail(nodes, idx+1, "END_COMPUTE", src, lang, opts, addHazard)
		if nextIdx-1 >= idx {
			endLine = int(nodes[nextIdx-1].EndPoint().Row) + 1
		}
		if rounded {
			addHazard("ROUND", "rounding_mode", RiskMedium, line, endLine, target,
				"COMPUTE ... ROUNDED",
				fmt.Sprintf("COMPUTE %s ROUNDED applies %s rounding (COBOL default without ROUNDED is truncation)", target, rmode),
				fmt.Sprintf("Emit explicit std::decimal %s rounding mode in Kuda & C23", rmode), true)
		}
		if len(onErr) > 0 {
			addHazard("SIZE", "on_size_error", RiskMedium, line, endLine, target,
				"ON SIZE ERROR",
				fmt.Sprintf("COMPUTE %s branches on overflow/div-by-zero via ON SIZE ERROR (leaving target unmodified on error)", target),
				"Use checked decimal::store_pic returning explicit size_err bool; only mutate target when !size_err", true)
		} else {
			addHazard("SIZE", "unchecked_overflow", RiskMedium, line, endLine, target,
				"COMPUTE without ON SIZE ERROR",
				fmt.Sprintf("COMPUTE %s has no ON SIZE ERROR clause; mainframe silently truncates high-order overflow digits", target),
				"Keep checked Dec128 arithmetic with explicit overflow guard so silent wraparound cannot occur", true)
		}
		return &CobolCompute{
			Target:         target,
			TargetIndex:    targetIdx,
			Rounded:        rounded,
			RoundMode:      rmode,
			ExplicitMode:   explicit,
			Expr:           expr,
			OnSizeError:    onErr,
			NotOnSizeError: notOnErr,
			Line:           line,
			EndLine:        endLine,
		}, nextIdx

	case "add_statement":
		return parseCOBOLArithStmt("ADD", nodes, idx, src, lang, opts, addHazard)
	case "subtract_statement":
		return parseCOBOLArithStmt("SUBTRACT", nodes, idx, src, lang, opts, addHazard)
	case "multiply_statement":
		return parseCOBOLArithStmt("MULTIPLY", nodes, idx, src, lang, opts, addHazard)
	case "divide_statement":
		return parseCOBOLArithStmt("DIVIDE", nodes, idx, src, lang, opts, addHazard)

	case "if_header":
		condNode := n.ChildByFieldName("condition", lang)
		var cond COBOLExpr
		if condNode != nil {
			cond = parseCOBOLExprText(condNode.Text(src))
		}
		thenStmts, elseStmts, nextIdx := parseCOBOLIfTail(nodes, idx+1, src, lang, opts, addHazard)
		if nextIdx-1 >= idx {
			endLine = int(nodes[nextIdx-1].EndPoint().Row) + 1
		}
		return &CobolIf{
			Cond:    cond,
			Then:    thenStmts,
			Else:    elseStmts,
			Line:    line,
			EndLine: endLine,
		}, nextIdx

	case "evaluate_header":
		ev := &CobolEvaluate{Line: line, EndLine: endLine}
		if subj := findFirstNodeByType(n, lang, "evaluate_subject"); subj != nil {
			rawSubj := strings.ToUpper(strings.TrimSpace(subj.Text(src)))
			switch rawSubj {
			case "TRUE":
				ev.IsTrue = true
			case "FALSE":
				ev.IsFalse = true
			default:
				ev.Subject = parseCOBOLExprText(subj.Text(src))
			}
		} else {
			raw := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(n.Text(src)), "EVALUATE")))
			if raw == "TRUE" {
				ev.IsTrue = true
			} else if raw == "FALSE" {
				ev.IsFalse = true
			} else if raw != "" {
				ev.Subject = parseCOBOLExprText(raw)
			}
		}
		i := idx + 1
		for i < len(nodes) {
			k := nodes[i].Type(lang)
			if k == "END_EVALUATE" {
				endLine = int(nodes[i].EndPoint().Row) + 1
				i++
				break
			}
			if k == "period" || k == "paragraph_header" || k == "section_header" {
				break
			}
			if k == "when" {
				wLine := int(nodes[i].StartPoint().Row) + 1
				conds := parseWhenConditions(nodes[i], src, lang)
				body, next := parseCOBOLUntil(nodes, i+1, []string{"when", "when_other", "END_EVALUATE", "period"}, src, lang, opts, addHazard)
				ev.Whens = append(ev.Whens, CobolWhen{Conds: conds, Body: body, Line: wLine})
				i = next
				continue
			}
			if k == "when_other" {
				body, next := parseCOBOLUntil(nodes, i+1, []string{"when", "when_other", "END_EVALUATE", "period"}, src, lang, opts, addHazard)
				ev.WhenOther = append(ev.WhenOther, body...)
				i = next
				continue
			}
			i++
		}
		ev.EndLine = endLine
		addHazard("EVAL", "evaluate_branching", RiskLow, line, endLine, "EVALUATE",
			"EVALUATE ... WHEN ... END-EVALUATE",
			"COBOL EVALUATE uses first-match-wins semantics (no implicit C switch fallthrough)",
			"Lower to ordered if / else if / else chain preserving exact WHEN priority and WHEN OTHER fallback", true)
		return ev, i

	case "perform_statement_call_proc":
		perf := &CobolPerform{Line: line, EndLine: endLine}
		if proc := n.ChildByFieldName("procedure", lang); proc != nil {
			var labels []*gts.Node
			collectNodesByType(proc, lang, "label", &labels)
			if len(labels) >= 1 {
				perf.TargetPara = strings.ToUpper(strings.TrimSpace(labels[0].Text(src)))
			}
			if len(labels) >= 2 {
				perf.ThruPara = strings.ToUpper(strings.TrimSpace(labels[1].Text(src)))
				addHazard("THRU", "perform_thru", RiskHigh, line, endLine, perf.TargetPara,
					fmt.Sprintf("PERFORM %s THRU %s", perf.TargetPara, perf.ThruPara),
					"PERFORM THRU executes paragraphs sequentially by physical source order (fallthrough hazard)",
					"Lower explicit ordered call chain in Kuda while verifying paragraph order", true)
			}
		}
		if opt := n.ChildByFieldName("option", lang); opt != nil {
			parsePerformOption(perf, opt, src, lang)
		}
		return perf, idx + 1

	case "perform_statement_loop":
		perf := &CobolPerform{Line: line, EndLine: endLine}
		if opt := n.ChildByFieldName("option", lang); opt != nil {
			parsePerformOption(perf, opt, src, lang)
		}
		body, nextIdx := parseCOBOLUntil(nodes, idx+1, []string{"END_PERFORM", "period"}, src, lang, opts, addHazard)
		if nextIdx < len(nodes) && nodes[nextIdx].Type(lang) == "END_PERFORM" {
			endLine = int(nodes[nextIdx].EndPoint().Row) + 1
			nextIdx++
		}
		perf.InlineBody = body
		perf.EndLine = endLine
		return perf, nextIdx

	case "display_statement":
		return &CobolDisplay{Items: []string{strings.TrimSpace(n.Text(src))}, Line: line}, idx + 1

	case "stop_statement", "goback_statement":
		return &CobolStopRun{Line: line}, idx + 1

	case "goto_statement":
		target := strings.TrimSpace(strings.TrimPrefix(strings.ToUpper(n.Text(src)), "GO TO"))
		addHazard("GOTO", "goto_control_flow", RiskHigh, line, endLine, target,
			"GO TO",
			fmt.Sprintf("Unstructured GO TO %s complicates structured loop/function lowering", target),
			"Convert control-flow graph to structured state machine or loop before cutover", false)
		return &CobolGoto{Target: target, Line: line}, idx + 1

	default:
		// Detect EXEC SQL / EXEC CICS or unknown control hazards.
		upper := strings.ToUpper(n.Text(src))
		if strings.Contains(upper, "EXEC SQL") || strings.Contains(upper, "EXEC CICS") {
			addHazard("EXEC", "embedded_boundary", RiskHigh, line, endLine, kind,
				"EXEC SQL/CICS",
				"Embedded mainframe EXEC SQL/CICS block crosses external I/O capability boundary",
				"Model as explicit Kuda Plan 9 capability mount (uses /db or /cics) with contract tests", false)
		}
		return nil, idx + 1
	}
}

func combineFieldNodesText(n *gts.Node, field string, src []byte, lang *gts.Language) string {
	var parts []string
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c != nil && c.IsNamed() && n.FieldNameForChild(i, lang) == field {
			parts = append(parts, strings.TrimSpace(c.Text(src)))
		}
	}
	return strings.Join(parts, "")
}

func parseFieldRefAndSubscript(n *gts.Node, field string, src []byte, lang *gts.Language) (name string, idxExpr COBOLExpr) {
	var parts []*gts.Node
	for i := 0; i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c != nil && c.IsNamed() && n.FieldNameForChild(i, lang) == field {
			parts = append(parts, c)
		}
	}
	for _, p := range parts {
		if p.Type(lang) == "subref" {
			inner := strings.TrimSpace(p.Text(src))
			inner = strings.TrimPrefix(inner, "(")
			inner = strings.TrimSuffix(inner, ")")
			idxExpr = parseCOBOLExprText(inner)
		} else if name == "" {
			if qw := findFirstNodeByType(p, lang, "qualified_word"); qw != nil {
				name = strings.ToUpper(strings.TrimSpace(qw.Text(src)))
			} else {
				name = strings.ToUpper(strings.TrimSpace(p.Text(src)))
			}
			if sr := findFirstNodeByType(p, lang, "subref"); sr != nil && idxExpr == nil {
				inner := strings.TrimSpace(sr.Text(src))
				inner = strings.TrimPrefix(inner, "(")
				inner = strings.TrimSuffix(inner, ")")
				idxExpr = parseCOBOLExprText(inner)
			}
		}
	}
	return name, idxExpr
}

func parseWhenConditions(whenNode *gts.Node, src []byte, lang *gts.Language) []CobolWhenCond {
	raw := strings.TrimSpace(whenNode.Text(src))
	if len(raw) >= 4 && strings.EqualFold(raw[:4], "WHEN") {
		raw = strings.TrimSpace(raw[4:])
	}
	if raw == "" {
		return nil
	}
	upper := strings.ToUpper(raw)
	if idx := strings.Index(upper, " THRU "); idx >= 0 {
		lo := strings.TrimSpace(raw[:idx])
		hi := strings.TrimSpace(raw[idx+6:])
		return []CobolWhenCond{{Value: parseCOBOLExprText(lo), Thru: parseCOBOLExprText(hi)}}
	}
	if idx := strings.Index(upper, " THROUGH "); idx >= 0 {
		lo := strings.TrimSpace(raw[:idx])
		hi := strings.TrimSpace(raw[idx+9:])
		return []CobolWhenCond{{Value: parseCOBOLExprText(lo), Thru: parseCOBOLExprText(hi)}}
	}
	return []CobolWhenCond{{Value: parseCOBOLExprText(raw)}}
}

func parseArithmeticTargetAndSubscript(node *gts.Node, src []byte, lang *gts.Language, opts PortOptions) (target string, idxExpr COBOLExpr, rounded bool, mode decimal.RoundMode, explicit bool) {
	txt := strings.ToUpper(strings.TrimSpace(node.Text(src)))
	rounded = strings.Contains(txt, "ROUNDED")
	mode = decimal.RoundTrunc
	if rounded {
		mode = opts.effectiveRoundMode()
		if strings.Contains(txt, "NEAREST-EVEN") {
			mode = decimal.RoundHalfEven
			explicit = true
		} else if strings.Contains(txt, "TRUNCATION") {
			mode = decimal.RoundTrunc
			explicit = true
		} else if strings.Contains(txt, "AWAY-FROM-ZERO") {
			mode = decimal.RoundHalfUp
			explicit = true
		}
	}
	if qw := findFirstNodeByType(node, lang, "qualified_word"); qw != nil {
		target = strings.ToUpper(strings.TrimSpace(qw.Text(src)))
	} else {
		fields := strings.Fields(txt)
		if len(fields) > 0 {
			target = fields[0]
			if lp := strings.IndexByte(target, '('); lp >= 0 {
				target = target[:lp]
			}
		}
	}
	if sr := findFirstNodeByType(node, lang, "subref"); sr != nil {
		inner := strings.TrimSpace(sr.Text(src))
		inner = strings.TrimPrefix(inner, "(")
		inner = strings.TrimSuffix(inner, ")")
		idxExpr = parseCOBOLExprText(inner)
	}
	return target, idxExpr, rounded, mode, explicit
}

func parseArithmeticTarget(node *gts.Node, src []byte, lang *gts.Language, opts PortOptions) (target string, rounded bool, mode decimal.RoundMode, explicit bool) {
	target, _, rounded, mode, explicit = parseArithmeticTargetAndSubscript(node, src, lang, opts)
	return target, rounded, mode, explicit
}

func parseCOBOLArithStmt(op string, nodes []*gts.Node, idx int, src []byte, lang *gts.Language, opts PortOptions, addHazard hazardAdder) (COBOLStmt, int) {
	n := nodes[idx]
	line := int(n.StartPoint().Row) + 1
	endLine := int(n.EndPoint().Row) + 1
	stmt := &CobolArith{Op: op, Line: line, EndLine: endLine, RoundMode: decimal.RoundTrunc}

	endTok := "END_" + op
	switch op {
	case "ADD":
		fromTxt := combineFieldNodesText(n, "from", src, lang)
		toN := n.ChildByFieldName("to", lang)
		toTxt := combineFieldNodesText(n, "to", src, lang)
		givN := n.ChildByFieldName("giving", lang)
		if fromTxt != "" {
			stmt.LHS = parseCOBOLExprText(fromTxt)
		}
		if givN != nil {
			if toTxt != "" {
				stmt.RHS = parseCOBOLExprText(toTxt)
			}
			stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(givN, src, lang, opts)
		} else if toN != nil {
			stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(toN, src, lang, opts)
			if stmt.TargetIndex != nil {
				stmt.RHS = CobolSubscript{Name: stmt.Target, Index: stmt.TargetIndex}
			} else {
				stmt.RHS = CobolVarRef{Name: stmt.Target}
			}
		}
	case "SUBTRACT":
		xTxt := combineFieldNodesText(n, "x", src, lang)
		fromN := n.ChildByFieldName("from", lang)
		fromTxt := combineFieldNodesText(n, "from", src, lang)
		givN := n.ChildByFieldName("giving", lang)
		if xTxt != "" {
			stmt.RHS = parseCOBOLExprText(xTxt)
		}
		if givN != nil {
			if fromTxt != "" {
				stmt.LHS = parseCOBOLExprText(fromTxt)
			}
			stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(givN, src, lang, opts)
		} else if fromN != nil {
			stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(fromN, src, lang, opts)
			if stmt.TargetIndex != nil {
				stmt.LHS = CobolSubscript{Name: stmt.Target, Index: stmt.TargetIndex}
			} else {
				stmt.LHS = CobolVarRef{Name: stmt.Target}
			}
		}
	case "MULTIPLY":
		v1Txt := combineFieldNodesText(n, "val1", src, lang)
		v2 := n.ChildByFieldName("val2", lang)
		v2Txt := combineFieldNodesText(n, "val2", src, lang)
		giv := n.ChildByFieldName("giving", lang)
		if v1Txt != "" {
			stmt.LHS = parseCOBOLExprText(v1Txt)
		}
		if giv != nil {
			if v2Txt != "" {
				stmt.RHS = parseCOBOLExprText(v2Txt)
			}
			stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(giv, src, lang, opts)
		} else if v2 != nil {
			stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(v2, src, lang, opts)
			if stmt.TargetIndex != nil {
				stmt.RHS = CobolSubscript{Name: stmt.Target, Index: stmt.TargetIndex}
			} else {
				stmt.RHS = CobolVarRef{Name: stmt.Target}
			}
		}
	case "DIVIDE":
		xTxt := combineFieldNodesText(n, "x", src, lang)
		byTxt := combineFieldNodesText(n, "by", src, lang)
		intoN := n.ChildByFieldName("into", lang)
		intoTxt := combineFieldNodesText(n, "into", src, lang)
		giv := n.ChildByFieldName("giving", lang)
		rem := n.ChildByFieldName("remainder", lang)
		if byTxt != "" {
			if xTxt != "" {
				stmt.LHS = parseCOBOLExprText(xTxt)
			}
			stmt.RHS = parseCOBOLExprText(byTxt)
			if giv != nil {
				stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(giv, src, lang, opts)
			}
		} else if intoN != nil {
			if xTxt != "" {
				stmt.RHS = parseCOBOLExprText(xTxt)
			}
			if giv != nil {
				stmt.LHS = parseCOBOLExprText(intoTxt)
				stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(giv, src, lang, opts)
			} else {
				stmt.Target, stmt.TargetIndex, stmt.Rounded, stmt.RoundMode, _ = parseArithmeticTargetAndSubscript(intoN, src, lang, opts)
				if stmt.TargetIndex != nil {
					stmt.LHS = CobolSubscript{Name: stmt.Target, Index: stmt.TargetIndex}
				} else {
					stmt.LHS = CobolVarRef{Name: stmt.Target}
				}
			}
		}
		if rem != nil {
			stmt.Remainder = strings.ToUpper(strings.TrimSpace(rem.Text(src)))
		}
	}

	onErr, notOnErr, nextIdx := parseSizeErrorTail(nodes, idx+1, endTok, src, lang, opts, addHazard)
	stmt.OnSizeError = onErr
	stmt.NotOnSizeError = notOnErr
	if nextIdx-1 >= idx {
		stmt.EndLine = int(nodes[nextIdx-1].EndPoint().Row) + 1
	}
	if op == "DIVIDE" && len(onErr) == 0 {
		addHazard("DIV0", "division_by_zero", RiskHigh, line, stmt.EndLine, stmt.Target,
			"DIVIDE without ON SIZE ERROR",
			fmt.Sprintf("DIVIDE into %s lacks ON SIZE ERROR guard against zero divisor", stmt.Target),
			"std::decimal Div returns ErrDivByZero explicitly instead of crashing or producing NaN", true)
	}
	return stmt, nextIdx
}

func parseSizeErrorTail(nodes []*gts.Node, idx int, endTok string, src []byte, lang *gts.Language, opts PortOptions, addHazard hazardAdder) (onErr, notOnErr []COBOLStmt, nextIdx int) {
	i := idx
	if i >= len(nodes) {
		return nil, nil, i
	}
	k := nodes[i].Type(lang)
	if k != "on_size_error" && k != "not_on_size_error" && k != endTok {
		return nil, nil, i
	}
	for i < len(nodes) {
		k = nodes[i].Type(lang)
		if k == "on_size_error" {
			onErr, i = parseCOBOLUntil(nodes, i+1, []string{"not_on_size_error", endTok, "period"}, src, lang, opts, addHazard)
		} else if k == "not_on_size_error" {
			notOnErr, i = parseCOBOLUntil(nodes, i+1, []string{"on_size_error", endTok, "period"}, src, lang, opts, addHazard)
		} else if k == endTok {
			i++
			break
		} else {
			break
		}
	}
	return onErr, notOnErr, i
}

func parseCOBOLIfTail(nodes []*gts.Node, idx int, src []byte, lang *gts.Language, opts PortOptions, addHazard hazardAdder) (thenS, elseS []COBOLStmt, nextIdx int) {
	thenS, i := parseCOBOLUntil(nodes, idx, []string{"else_header", "END_IF", "period"}, src, lang, opts, addHazard)
	if i < len(nodes) && nodes[i].Type(lang) == "else_header" {
		elseS, i = parseCOBOLUntil(nodes, i+1, []string{"END_IF", "period"}, src, lang, opts, addHazard)
	}
	if i < len(nodes) && nodes[i].Type(lang) == "END_IF" {
		i++
	}
	return thenS, elseS, i
}

func parseCOBOLUntil(nodes []*gts.Node, idx int, stopTypes []string, src []byte, lang *gts.Language, opts PortOptions, addHazard hazardAdder) ([]COBOLStmt, int) {
	stop := make(map[string]bool, len(stopTypes))
	for _, t := range stopTypes {
		stop[t] = true
	}
	var out []COBOLStmt
	i := idx
	for i < len(nodes) {
		k := nodes[i].Type(lang)
		if stop[k] || k == "paragraph_header" || k == "section_header" {
			break
		}
		stmt, next := parseOneCOBOLStmt(nodes, i, src, lang, opts, addHazard)
		if stmt != nil {
			out = append(out, stmt)
		}
		if next <= i {
			i++
		} else {
			i = next
		}
	}
	return out, i
}

func parsePerformOption(perf *CobolPerform, opt *gts.Node, src []byte, lang *gts.Language) {
	if v := opt.ChildByFieldName("varying", lang); v != nil {
		if qw := findFirstNodeByType(v, lang, "qualified_word"); qw != nil {
			perf.VaryingVar = strings.ToUpper(strings.TrimSpace(qw.Text(src)))
		}
		if f := v.ChildByFieldName("from", lang); f != nil {
			perf.From = parseCOBOLExprText(f.Text(src))
		}
		if b := v.ChildByFieldName("by", lang); b != nil {
			perf.By = parseCOBOLExprText(b.Text(src))
		}
		if u := v.ChildByFieldName("until", lang); u != nil {
			perf.Until = parseCOBOLExprText(u.Text(src))
		}
		return
	}
	if u := opt.ChildByFieldName("until", lang); u != nil {
		perf.Until = parseCOBOLExprText(u.Text(src))
		return
	}
	if t := opt.ChildByFieldName("times", lang); t != nil {
		perf.Times = parseCOBOLExprText(t.Text(src))
		return
	}
	// Fallback: check raw text for "<N> TIMES".
	txt := strings.ToUpper(strings.TrimSpace(opt.Text(src)))
	if strings.HasSuffix(txt, "TIMES") {
		numPart := strings.TrimSpace(strings.TrimSuffix(txt, "TIMES"))
		perf.Times = parseCOBOLExprText(numPart)
	}
}

// ── Recursive-Descent COBOL Expression Parser ─────────────────────────────────

type cobTok struct {
	kind string // "NUM", "STR", "IDENT", "OP", "LPAREN", "RPAREN"
	val  string
}

func tokenizeCOBOLExpr(s string) []cobTok {
	var toks []cobTok
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if c == '\'' || c == '"' {
			q := c
			j := i + 1
			for j < len(s) && s[j] != q {
				j++
			}
			val := s[i+1 : j]
			if j < len(s) {
				j++
			}
			toks = append(toks, cobTok{"STR", val})
			i = j
			continue
		}
		if c == '(' {
			toks = append(toks, cobTok{"LPAREN", "("})
			i++
			continue
		}
		if c == ')' {
			toks = append(toks, cobTok{"RPAREN", ")"})
			i++
			continue
		}
		// Two-char operators.
		if i+1 < len(s) {
			two := s[i : i+2]
			if two == ">=" || two == "<=" || two == "<>" || two == "!=" || two == "**" {
				op := two
				if op == "<>" {
					op = "!="
				}
				toks = append(toks, cobTok{"OP", op})
				i += 2
				continue
			}
		}
		if c == '+' || c == '-' || c == '*' || c == '/' || c == '=' || c == '>' || c == '<' {
			// Negative number literal if '-' immediately precedes digit and previous token is nil/OP/LPAREN.
			if (c == '-' || c == '+') && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9' &&
				(len(toks) == 0 || toks[len(toks)-1].kind == "OP" || toks[len(toks)-1].kind == "LPAREN") {
				j := i + 1
				for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
					j++
				}
				toks = append(toks, cobTok{"NUM", s[i:j]})
				i = j
				continue
			}
			toks = append(toks, cobTok{"OP", string(c)})
			i++
			continue
		}
		if (c >= '0' && c <= '9') || (c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9') {
			j := i
			for j < len(s) && ((s[j] >= '0' && s[j] <= '9') || s[j] == '.') {
				j++
			}
			toks = append(toks, cobTok{"NUM", s[i:j]})
			i = j
			continue
		}
		// Identifier or keyword (COBOL names can contain '-').
		j := i
		for j < len(s) && ((s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z') || (s[j] >= '0' && s[j] <= '9') || s[j] == '-' || s[j] == '_') {
			j++
		}
		if j == i {
			i++
			continue
		}
		word := strings.ToUpper(s[i:j])
		switch word {
		case "AND", "OR", "NOT":
			toks = append(toks, cobTok{"OP", word})
		case "ZERO", "ZEROS", "ZEROES":
			toks = append(toks, cobTok{"NUM", "0"})
		case "SPACE", "SPACES":
			toks = append(toks, cobTok{"STR", " "})
		case "EQUAL", "EQUALS":
			toks = append(toks, cobTok{"OP", "="})
		case "GREATER":
			toks = append(toks, cobTok{"OP", ">"})
		case "LESS":
			toks = append(toks, cobTok{"OP", "<"})
		case "IS", "THAN", "TO":
			// Skip COBOL syntactic filler words in conditions (e.g. IS GREATER THAN).
		default:
			toks = append(toks, cobTok{"IDENT", word})
		}
		i = j
	}
	return toks
}

type cobExprParser struct {
	toks []cobTok
	pos  int
}

func parseCOBOLExprText(s string) COBOLExpr {
	p := &cobExprParser{toks: tokenizeCOBOLExpr(s)}
	if len(p.toks) == 0 {
		return CobolLitNum{Raw: "0"}
	}
	return p.parseOr()
}

func (p *cobExprParser) peek() (cobTok, bool) {
	if p.pos >= len(p.toks) {
		return cobTok{}, false
	}
	return p.toks[p.pos], true
}

func (p *cobExprParser) parseOr() COBOLExpr {
	left := p.parseAnd()
	for {
		t, ok := p.peek()
		if !ok || t.kind != "OP" || t.val != "OR" {
			break
		}
		p.pos++
		right := p.parseAnd()
		left = CobolBinary{Op: "OR", Left: left, Right: right}
	}
	return left
}

func (p *cobExprParser) parseAnd() COBOLExpr {
	left := p.parseRel()
	for {
		t, ok := p.peek()
		if !ok || t.kind != "OP" || t.val != "AND" {
			break
		}
		p.pos++
		right := p.parseRel()
		left = CobolBinary{Op: "AND", Left: left, Right: right}
	}
	return left
}

func (p *cobExprParser) parseRel() COBOLExpr {
	left := p.parseAdd()
	for {
		t, ok := p.peek()
		if !ok || t.kind != "OP" {
			break
		}
		if t.val == "NOT" && p.pos+1 < len(p.toks) && p.toks[p.pos+1].kind == "OP" {
			nextOp := p.toks[p.pos+1].val
			p.pos += 2
			right := p.parseAdd()
			inv := "!="
			switch nextOp {
			case "=":
				inv = "!="
			case ">":
				inv = "<="
			case "<":
				inv = ">="
			case ">=":
				inv = "<"
			case "<=":
				inv = ">"
			}
			left = CobolBinary{Op: inv, Left: left, Right: right}
			continue
		}
		switch t.val {
		case "=", "!=", ">", ">=", "<", "<=":
			p.pos++
			right := p.parseAdd()
			left = CobolBinary{Op: t.val, Left: left, Right: right}
		default:
			return left
		}
	}
	return left
}

func (p *cobExprParser) parseAdd() COBOLExpr {
	left := p.parseMul()
	for {
		t, ok := p.peek()
		if !ok || t.kind != "OP" || (t.val != "+" && t.val != "-") {
			break
		}
		p.pos++
		right := p.parseMul()
		left = CobolBinary{Op: t.val, Left: left, Right: right}
	}
	return left
}

func (p *cobExprParser) parseMul() COBOLExpr {
	left := p.parseUnary()
	for {
		t, ok := p.peek()
		if !ok || t.kind != "OP" || (t.val != "*" && t.val != "/") {
			break
		}
		p.pos++
		right := p.parseUnary()
		left = CobolBinary{Op: t.val, Left: left, Right: right}
	}
	return left
}

func (p *cobExprParser) parseUnary() COBOLExpr {
	t, ok := p.peek()
	if ok && t.kind == "OP" && (t.val == "-" || t.val == "+" || t.val == "NOT") {
		p.pos++
		return CobolUnary{Op: t.val, Expr: p.parseUnary()}
	}
	return p.parsePrimary()
}

func (p *cobExprParser) parsePrimary() COBOLExpr {
	t, ok := p.peek()
	if !ok {
		return CobolLitNum{Raw: "0"}
	}
	switch t.kind {
	case "LPAREN":
		p.pos++
		inner := p.parseOr()
		if nt, ok := p.peek(); ok && nt.kind == "RPAREN" {
			p.pos++
		}
		return inner
	case "NUM":
		p.pos++
		d, err := decimal.Parse(t.val)
		if err != nil {
			d = decimal.Dec128{}
		}
		return CobolLitNum{Raw: t.val, Val: d}
	case "STR":
		p.pos++
		return CobolLitStr{Val: t.val}
	case "IDENT":
		p.pos++
		if nt, ok := p.peek(); ok && nt.kind == "LPAREN" {
			p.pos++
			idxExpr := p.parseOr()
			if rt, ok := p.peek(); ok && rt.kind == "RPAREN" {
				p.pos++
			}
			return CobolSubscript{Name: t.val, Index: idxExpr}
		}
		return CobolVarRef{Name: t.val}
	default:
		p.pos++
		return CobolLitNum{Raw: "0"}
	}
}

// ── CST traversal utilities shared across COBOL & Fortran ─────────────────────

func findFirstNodeByType(root *gts.Node, lang *gts.Language, want string) *gts.Node {
	if root == nil {
		return nil
	}
	if root.IsNamed() && root.Type(lang) == want {
		return root
	}
	for i := 0; i < root.ChildCount(); i++ {
		if found := findFirstNodeByType(root.Child(i), lang, want); found != nil {
			return found
		}
	}
	return nil
}

func collectNodesByType(root *gts.Node, lang *gts.Language, want string, out *[]*gts.Node) {
	if root == nil {
		return
	}
	if root.IsNamed() && root.Type(lang) == want {
		*out = append(*out, root)
	}
	for i := 0; i < root.ChildCount(); i++ {
		collectNodesByType(root.Child(i), lang, want, out)
	}
}
