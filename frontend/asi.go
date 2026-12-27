package frontend

import (
	"bytes"
	"sort"
	"unicode"
	"unicode/utf8"
)

type asiBraceKind uint8

const (
	asiBraceStmt asiBraceKind = iota
	asiBraceNonStmt
)

type asiParenKind uint8

const (
	asiParenExpr asiParenKind = iota
	asiParenDeclGroup
	asiParenImportGroup
)

type asiBraceFrame struct {
	kind           asiBraceKind
	semiAfterClose bool
	allowTail      bool // value block (e.g. `let x = if c { ... }`, match arm `=> { ... }`)
	constArg       bool // const-generic `{dim_sum}` argument inside `<...>`
}

// InsertSemicolons performs Go-style deterministic automatic semicolon insertion
// on Kuda source bytes before gotreesitter parsing. It preserves exact 1-to-1
// line numbers by inserting `;` immediately after the ending token of a line
// (before trailing comments and the newline byte).
func InsertSemicolons(src []byte) []byte {
	out, _ := InsertSemicolonsWithMap(src)
	return out
}

// ASIMap records synthetic byte offsets in the parser input.
type ASIMap struct {
	InsertedOffsets []int
	ShebangLen      int
}

// ProjectOffset maps both edges of an inserted semicolon to one source offset.
func (m ASIMap) ProjectOffset(off uint32) uint32 {
	return off - uint32(sort.SearchInts(m.InsertedOffsets, int(off)))
}

func (m ASIMap) ProjectRange(start, end uint32) (uint32, uint32) {
	return m.ProjectOffset(start), m.ProjectOffset(end)
}

// InsertSemicolonsWithMap also records how to recover original source ranges.
func InsertSemicolonsWithMap(src []byte) ([]byte, ASIMap) {
	var m ASIMap
	// Neutralize leading `#!...` shebang on line 1 with spaces of identical byte length
	// so line numbers and byte offsets remain 1-for-1 without emitting bogus comments.
	if len(src) >= 2 && src[0] == '#' && src[1] == '!' {
		cp := make([]byte, len(src))
		copy(cp, src)
		for k := 0; k < len(cp) && cp[k] != '\n'; k++ {
			cp[k] = ' '
			m.ShebangLen++
		}
		src = cp
	}
	// A one-line block or declaration group may end without a newline.
	if bytes.IndexAny(src, "\r\n})") < 0 {
		return src, m
	}

	type tok struct {
		text    string
		start   int
		end     int
		line    int
		endLine int
		isID    bool
		isLit   bool
		isPunc  bool
	}

	// Tokenize preserving exact byte offsets and line numbers (comments skipped).
	toks := make([]tok, 0, len(src)/4)
	i := 0
	line := 1
	n := len(src)
	for i < n {
		b := src[i]
		if b == ' ' || b == '\t' || b == '\r' || b == '\f' || b == '\v' {
			i++
			continue
		}
		if b == '\n' {
			line++
			i++
			continue
		}
		// Line comment `// ...`
		if b == '/' && i+1 < n && src[i+1] == '/' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		// Block comment `/* ... */`
		if b == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				if src[i] == '\n' {
					line++
				}
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
			continue
		}
		// Byte string literal `b"..."`
		if b == 'b' && i+1 < n && src[i+1] == '"' {
			start := i
			startLine := line
			i += 2
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if c == '\n' {
					line++
				}
				i++
				if c == '"' {
					break
				}
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: startLine, endLine: line, isLit: true})
			continue
		}
		// Multi-line string literal `"""\n...\n"""`
		if b == '"' && i+2 < n && src[i+1] == '"' && src[i+2] == '"' &&
			i+3 < n && (src[i+3] == '\n' || (src[i+3] == '\r' && i+4 < n && src[i+4] == '\n')) {
			start := i
			startLine := line
			i += 3
			if src[i] == '\r' {
				i++
			}
			i++
			line++
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if c == '"' && i+2 < n && src[i+1] == '"' && src[i+2] == '"' {
					i += 3
					break
				}
				if c == '\n' {
					line++
				}
				i++
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: startLine, endLine: line, isLit: true})
			continue
		}
		// String literal `"..."`
		if b == '"' {
			start := i
			startLine := line
			i++
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					if src[i+1] == '\n' {
						line++
					}
					i += 2
					continue
				}
				if c == '\n' {
					line++
				}
				i++
				if c == '"' {
					break
				}
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: startLine, endLine: line, isLit: true})
			continue
		}
		// Char literal `'...'`
		if b == '\'' {
			start := i
			startLine := line
			i++
			for i < n {
				c := src[i]
				if c == '\\' && i+1 < n {
					i += 2
					continue
				}
				if c == '\n' {
					line++
				}
				i++
				if c == '\'' {
					break
				}
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: startLine, endLine: line, isLit: true})
			continue
		}
		// Dollar money literal `$2.50`
		if b == '$' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9' {
			start := i
			i++
			for i < n && (isASIDigit(src[i]) || src[i] == '.' || src[i] == '_') {
				i++
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: line, endLine: line, isLit: true})
			continue
		}
		// Number / unit literal
		if b >= '0' && b <= '9' {
			start := i
			i++
			for i < n {
				c := src[i]
				if isASIIdentPart(c) {
					i++
					continue
				}
				if c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9' {
					i++
					continue
				}
				break
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: line, endLine: line, isLit: true})
			continue
		}
		// Identifier / keyword
		if isASIIdentStart(b) {
			start := i
			i++
			for i < n && isASIIdentPart(src[i]) {
				i++
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: line, endLine: line, isID: true})
			continue
		}
		// Multi-char operators & punctuation (longest first)
		if i+3 <= n {
			s3 := string(src[i : i+3])
			if s3 == "<<=" || s3 == ">>=" || s3 == "..=" {
				toks = append(toks, tok{text: s3, start: i, end: i + 3, line: line, endLine: line, isPunc: true})
				i += 3
				continue
			}
		}
		if i+2 <= n {
			s2 := string(src[i : i+2])
			switch s2 {
			case ".{", "??", "||", "&&", "==", "!=", "<=", ">=", "<<", ">>",
				"+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=", "->", "=>", "<-", ":=", "..":
				toks = append(toks, tok{text: s2, start: i, end: i + 2, line: line, endLine: line, isPunc: true})
				i += 2
				continue
			}
		}
		r, size := utf8.DecodeRune(src[i:])
		if unicode.IsLetter(r) || r == '_' {
			start := i
			i += size
			for i < n {
				r2, s2 := utf8.DecodeRune(src[i:])
				if !unicode.IsLetter(r2) && !unicode.IsDigit(r2) && r2 != '_' {
					break
				}
				i += s2
			}
			toks = append(toks, tok{text: string(src[start:i]), start: start, end: i, line: line, endLine: line, isID: true})
			continue
		}
		toks = append(toks, tok{text: string(src[i : i+size]), start: i, end: i + size, line: line, endLine: line, isPunc: true})
		i += size
	}

	if len(toks) == 0 {
		return src, m
	}

	// A leading star normally continues a product. A dereference followed
	// by assignment starts a statement. Comments are absent from toks.
	continues := func(i int) bool {
		if toks[i].text == "*" && i+2 < len(toks) && toks[i+1].isID {
			switch toks[i+2].text {
			case "=", "+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=", "<<=", ">>=":
				return false
			}
		}
		return asiIsContinuation(toks[i].text)
	}
	var inserts []int
	braces := make([]asiBraceFrame, 0, 8)
	parenStack := make([]asiParenKind, 0, 8)
	bracketDepth := 0
	angleDepth := 0

	// Per-statement header tracking at the current brace level.
	type stmtTracker struct {
		firstTok     string
		sawAssign    bool
		sawNonStmtOp bool // `=` or `<-` or `=>`
		nonStmtBrace bool // struct/enum/cap/match/alt/import/struct-lit
		declBrace    bool // func/verify/test/trait/impl/while/for/guard/defer/errdefer/arena/rfork
		inAttr       bool // true after `@` until end of `@name` or `@name(...)`
		attrSawName  bool
		sawArrow     bool
		arrowRetType string
	}
	stmtStack := []stmtTracker{{}}
	curStmt := func() *stmtTracker {
		return &stmtStack[len(stmtStack)-1]
	}
	resetStmt := func() {
		st := curStmt()
		*st = stmtTracker{}
	}

	inStmtContext := func() bool {
		if len(braces) == 0 {
			return true
		}
		return braces[len(braces)-1].kind == asiBraceStmt
	}
	topAllowTail := func() bool {
		return len(braces) > 0 && braces[len(braces)-1].allowTail
	}

	// A final expression in a value block needs no terminator. Explicit
	// statements still do, including a return of a record literal.
	needsTerminator := func() bool {
		st := curStmt()
		return !topAllowTail() || st.sawNonStmtOp || asiIsStmtStartKw(st.firstTok) ||
			st.firstTok == "expect" || st.firstTok == "reject"
	}

	inDeclGroup := func() bool {
		return len(parenStack) == 1 && parenStack[0] == asiParenDeclGroup
	}
	inImportGroup := func() bool {
		return len(parenStack) == 1 && parenStack[0] == asiParenImportGroup
	}
	inTopOrDeclGroup := func() bool {
		return len(parenStack) == 0 || inDeclGroup() || inImportGroup()
	}

	prevEndLine := func(idx int) int {
		return toks[idx].endLine
	}

	for idx, t := range toks {
		// Track statement start keyword when at depth 0 of () (or top-level of a decl group) and [].
		if inTopOrDeclGroup() && bracketDepth == 0 && inStmtContext() {
			st := curStmt()
			if t.text == "@" && st.firstTok == "" && !st.inAttr {
				st.inAttr = true
				st.attrSawName = false
			} else if st.inAttr {
				if !st.attrSawName {
					st.attrSawName = true
				} else if t.text != "(" {
					st.inAttr = false
					st.attrSawName = false
					if st.firstTok == "" && t.text != "linear" && t.text != ";" {
						st.firstTok = t.text
					}
				}
			} else if st.firstTok == "" && t.text != "linear" && t.text != ";" {
				st.firstTok = t.text
			}
			if !st.inAttr {
				switch t.text {
				case "struct", "enum", "cap", "match", "alt":
					st.nonStmtBrace = true
				case "func", "verify", "test", "trait", "impl", "while", "for", "guard", "defer", "errdefer", "arena", "rfork", "par":
					st.declBrace = true
				case "=", "+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=", "<<=", ">>=", ":=":
					st.sawAssign = true
					st.sawNonStmtOp = true
				case "<-":
					st.sawNonStmtOp = true
				case "->":
					st.sawArrow = true
				default:
					if st.sawArrow && st.arrowRetType == "" {
						st.arrowRetType = t.text
					}
				}
			}
		}

		// Handle delimiters updating nesting stacks.
		closedGenericAngle := false
		switch t.text {
		case "<":
			if idx > 0 && toks[idx-1].isID && toks[idx-1].end == t.start {
				angleDepth++
			}
		case ">":
			if angleDepth > 0 {
				angleDepth--
				closedGenericAngle = true
			}
		case ">>":
			if angleDepth >= 2 {
				angleDepth -= 2
				closedGenericAngle = true
			} else if angleDepth == 1 {
				angleDepth = 0
				closedGenericAngle = true
			}
		case "(":
			pk := asiParenExpr
			if len(parenStack) == 0 && bracketDepth == 0 && inStmtContext() && idx > 0 {
				switch toks[idx-1].text {
				case "import":
					pk = asiParenImportGroup
				case "const", "var":
					pk = asiParenDeclGroup
				case "let":
					// `let (a, b) = expr` is tuple destructuring, not a grouped declaration.
					isTupleBind := idx+2 < len(toks) && toks[idx+1].isID && toks[idx+2].text == ","
					if !isTupleBind {
						pk = asiParenDeclGroup
					}
				}
			}
			parenStack = append(parenStack, pk)
			if pk == asiParenDeclGroup || pk == asiParenImportGroup {
				stmtStack = append(stmtStack, stmtTracker{})
				continue
			}
		case ")":
			var popped asiParenKind
			hasPopped := false
			if len(parenStack) > 0 {
				popped = parenStack[len(parenStack)-1]
				hasPopped = true
			}
			if hasPopped && popped == asiParenDeclGroup && idx > 0 && bracketDepth == 0 && inStmtContext() && prevEndLine(idx-1) == t.line {
				prev := toks[idx-1]
				var prevPrev string
				if idx > 1 {
					prevPrev = toks[idx-2].text
				}
				if prev.text != "(" && prev.text != ";" && asiCanEndStmt(prev, prevPrev) {
					inserts = append(inserts, prev.end)
				}
			}
			if hasPopped {
				parenStack = parenStack[:len(parenStack)-1]
				if (popped == asiParenDeclGroup || popped == asiParenImportGroup) && len(stmtStack) > 1 {
					stmtStack = stmtStack[:len(stmtStack)-1]
					resetStmt()
					continue
				}
			}
		case "[":
			bracketDepth++
		case "]":
			if bracketDepth > 0 {
				bracketDepth--
			}
		case ".{":
			st := curStmt()
			semiAfter := inStmtContext() && inTopOrDeclGroup() && bracketDepth == 0 && !isImportOrPkgStart(st.firstTok) && !inImportGroup()
			if st.firstTok == "import" || inImportGroup() {
				semiAfter = false
			}
			braces = append(braces, asiBraceFrame{kind: asiBraceNonStmt, semiAfterClose: semiAfter})
			stmtStack = append(stmtStack, stmtTracker{})
		case "{":
			if idx > 0 && (toks[idx-1].text == "," || toks[idx-1].text == "<") {
				// Check for const-generic `{dim_sum}` argument followed by `,` or `>`.
				depth := 1
				j := idx + 1
				for j < len(toks) && depth > 0 {
					if toks[j].text == "{" {
						depth++
					} else if toks[j].text == "}" {
						depth--
					}
					j++
				}
				if depth == 0 && j < len(toks) && (toks[j].text == ">" || toks[j].text == ",") {
					frame := asiBraceFrame{kind: asiBraceNonStmt, semiAfterClose: false, constArg: true}
					braces = append(braces, frame)
					stmtStack = append(stmtStack, stmtTracker{})
					break
				}
			}
			if inTopOrDeclGroup() && bracketDepth == 0 {
				angleDepth = 0
			}
			st := curStmt()
			frame := asiBraceFrame{kind: asiBraceStmt}
			assertion := st.firstTok == "expect" || st.firstTok == "reject"
			if assertion && idx > 0 && toks[idx-1].text == "matches" {
				frame.kind = asiBraceNonStmt
				frame.semiAfterClose = true
			} else if len(braces) > 0 && braces[len(braces)-1].kind == asiBraceNonStmt {
				// Inside match/alt arm `=> { ... }`
				frame.kind = asiBraceStmt
				frame.semiAfterClose = false
				frame.allowTail = true
			} else if st.firstTok == "struct" || st.firstTok == "enum" || st.firstTok == "cap" || st.firstTok == "alt" {
				frame.kind = asiBraceNonStmt
				frame.semiAfterClose = false
			} else if st.firstTok == "match" {
				frame.kind = asiBraceNonStmt
				frame.semiAfterClose = false
			} else if st.nonStmtBrace && (assertion || st.firstTok == "let" || st.firstTok == "var" || st.firstTok == "const" || st.firstTok == "return" || st.firstTok == "fail" || st.sawAssign) {
				// `let x = match ... { ... }`
				frame.kind = asiBraceNonStmt
				frame.semiAfterClose = true
			} else if assertion || st.firstTok == "let" || st.firstTok == "var" || st.firstTok == "const" || st.firstTok == "return" || st.firstTok == "fail" || st.sawAssign {
				// Value block in `let x = if c { ... } else { ... }` or `let x = par { ... }`
				frame.kind = asiBraceStmt
				frame.semiAfterClose = true
				frame.allowTail = true
			} else {
				frame.kind = asiBraceStmt
				frame.semiAfterClose = false
				if st.firstTok == "func" && st.sawArrow && st.arrowRetType != "void" && st.arrowRetType != "" {
					frame.allowTail = true
				}
			}
			braces = append(braces, frame)
			stmtStack = append(stmtStack, stmtTracker{})
		case "}":
			if len(braces) > 0 && braces[len(braces)-1].constArg {
				braces = braces[:len(braces)-1]
				stmtStack = stmtStack[:len(stmtStack)-1]
				continue
			}
			if idx > 0 && inTopOrDeclGroup() && bracketDepth == 0 && inStmtContext() && prevEndLine(idx-1) == t.line {
				prev := toks[idx-1]
				var prevPrev string
				if idx > 1 {
					prevPrev = toks[idx-2].text
				}
				if prev.text != "}" && asiCanEndStmt(prev, prevPrev) && needsTerminator() {
					inserts = append(inserts, prev.end)
				}
			}
			if inTopOrDeclGroup() && bracketDepth == 0 {
				angleDepth = 0
			}
			var closed asiBraceFrame
			if len(braces) > 0 {
				closed = braces[len(braces)-1]
				braces = braces[:len(braces)-1]
				stmtStack = stmtStack[:len(stmtStack)-1]
			}
			// A closing block can also terminate the final statement on the same line.
			if idx+1 < len(toks) && inTopOrDeclGroup() && bracketDepth == 0 && inStmtContext() {
				next := toks[idx+1]
				isCont := continues(idx+1) && !(inDeclGroup() && next.text == ")")
				endsStmt := next.line > prevEndLine(idx)
				if next.text == "}" {
					endsStmt = needsTerminator()
				}
				if closed.semiAfterClose && !isCont && endsStmt {
					inserts = append(inserts, t.end)
					resetStmt()
					continue
				}
			}
			if !closed.semiAfterClose && inTopOrDeclGroup() && bracketDepth == 0 && inStmtContext() {
				resetStmt()
			}
			continue
		case ";":
			if inTopOrDeclGroup() && bracketDepth == 0 {
				angleDepth = 0
				resetStmt()
			}
			continue
		}

		// Decide whether to insert `;` after `t` before the newline preceding `toks[idx+1]`.
		if idx+1 >= len(toks) {
			break
		}
		next := toks[idx+1]
		if next.line <= prevEndLine(idx) {
			continue
		}
		if !inTopOrDeclGroup() || bracketDepth != 0 || !inStmtContext() {
			continue
		}

		st := curStmt()
		// Attributes (`@soa`, `@budget(...)`) never end with `;`.
		if st.inAttr {
			if st.attrSawName {
				st.inAttr = false
				st.attrSawName = false
			}
			continue
		}
		// Top-level `pkg` / `import` (and `import (...)` groups) have optional `;` and never need ASI insertion.
		if (len(braces) == 0 && isImportOrPkgStart(st.firstTok)) || inImportGroup() {
			resetStmt()
			continue
		}

		// Check if `t` can end a statement.
		var prevText string
		if idx > 0 {
			prevText = toks[idx-1].text
		}
		if !closedGenericAngle && !asiCanEndStmt(t, prevText) {
			continue
		}

		// Do not insert `;` if the next line continues the current expression/statement.
		if continues(idx+1) && !(inDeclGroup() && next.text == ")") {
			continue
		}

		// Preserve implicit tail expressions inside value blocks (e.g. `let x = if c { a + 1 }`).
		if next.text == "}" && !needsTerminator() {
			continue
		}

		// Skip `;` after `}` (handled in case "}" above).
		if t.text == "}" {
			continue
		}

		inserts = append(inserts, t.end)
		resetStmt()
	}

	// Trailing statement at EOF without newline is handled only when lines exist;
	// also handle final token if it needs `;` inside a file ending without `\n` (rare).
	if len(inserts) == 0 {
		return src, m
	}

	out := make([]byte, 0, len(src)+len(inserts))
	pos := 0
	for i, off := range inserts {
		out = append(out, src[pos:off]...)
		inserts[i] = len(out)
		out = append(out, ';')
		pos = off
	}
	out = append(out, src[pos:]...)
	m.InsertedOffsets = inserts
	return out, m
}

func isImportOrPkgStart(kw string) bool {
	return kw == "pkg" || kw == "module" || kw == "import"
}

func isASIIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isASIIdentPart(b byte) bool {
	return isASIIdentStart(b) || (b >= '0' && b <= '9')
}

func isASIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func asiIsStmtStartKw(kw string) bool {
	switch kw {
	case "let", "var", "const", "type", "extern", "return", "fail", "break", "continue",
		"defer", "errdefer", "mount", "bind", "for", "par", "while", "guard", "arena", "rfork", "alt":
		return true
	}
	return false
}

func asiCanEndStmt(t struct {
	text    string
	start   int
	end     int
	line    int
	endLine int
	isID    bool
	isLit   bool
	isPunc  bool
}, prevText string) bool {
	if t.isLit {
		return true
	}
	switch t.text {
	case ")", "]", "}", "?":
		return true
	case "!":
		// Fallible-void signature shorthand: `func main() !`
		return prevText == ")"
	}
	if !t.isID {
		return false
	}
	switch t.text {
	// Keywords that do NOT end statements (unless also a literal/value/return/break/continue).
	case "let", "var", "const", "func", "extern", "type", "struct", "enum", "cap", "trait", "impl",
		"pkg", "module", "import", "as", "linear", "if", "else", "match", "while", "for",
		"par", "in", "guard", "arena", "rfork", "defer", "errdefer", "alt", "fail", "uses", "mut", "chan",
		"verify", "test":
		return false
	default:
		// Includes identifiers, `return`, `break`, `continue`, `true`, `false`, `null`, `none`, primitive types.
		return true
	}
}

func asiIsContinuation(next string) bool {
	switch next {
	case ".", ".{", "else", "{", "??", "||", "&&", "==", "!=", "<", "<=", ">", ">=",
		"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", ",", ")", "]", ";",
		"=", "+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=", "<<=", ">>=":
		return true
	}
	return false
}
