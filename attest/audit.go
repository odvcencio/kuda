package attest

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// SeverityError marks a hardening check failure that sets ArtifactAudit.OK to false.
	SeverityError = "error"
	// SeverityWarning marks a non-fatal quality or hygiene finding.
	SeverityWarning = "warning"
)

// AuditFinding reports a single hardening check violation or warning.
type AuditFinding struct {
	Check    string `json:"check"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Location string `json:"location,omitempty"`
}

// ArtifactAudit summarizes the hardening audit result for an emitted artifact.
type ArtifactAudit struct {
	Kind     string         `json:"kind"`
	OK       bool           `json:"ok"`
	Summary  map[string]any `json:"summary,omitempty"`
	Findings []AuditFinding `json:"findings,omitempty"`
}

func (a *ArtifactAudit) addFinding(check, severity, location, msg string) {
	a.Findings = append(a.Findings, AuditFinding{
		Check:    check,
		Severity: severity,
		Location: location,
		Message:  msg,
	})
}

func (a *ArtifactAudit) finalize() *ArtifactAudit {
	ok := true
	for _, f := range a.Findings {
		if f.Severity == SeverityError {
			ok = false
			break
		}
	}
	a.OK = ok
	return a
}

// AuditELF parses ELF headers via debug/elf and verifies static ELF64 hardening:
//   - ELFCLASS64
//   - EM_X86_64 or EM_AARCH64 machine type
//   - zero DT_NEEDED dynamic library dependencies (checked via section headers and PT_DYNAMIC)
//   - zero PT_INTERP dynamic loader program header
//   - non-executable stack (PT_GNU_STACK without PF_X when present)
//   - no writable+executable (PF_W|PF_X) PT_LOAD segment
func AuditELF(elfBytes []byte) (*ArtifactAudit, error) {
	if len(elfBytes) == 0 {
		return nil, errors.New("attest: empty ELF input")
	}
	ef, err := elf.NewFile(bytes.NewReader(elfBytes))
	if err != nil {
		return nil, fmt.Errorf("attest: parse ELF: %w", err)
	}
	defer ef.Close()

	a := &ArtifactAudit{
		Kind: "elf64",
		Summary: map[string]any{
			"size_bytes": len(elfBytes),
			"elf_class":  ef.Class.String(),
			"machine":    ef.Machine.String(),
			"elf_type":   ef.Type.String(),
			"entry":      fmt.Sprintf("0x%x", ef.Entry),
		},
	}

	if ef.Class != elf.ELFCLASS64 {
		a.addFinding("elf-class", SeverityError, "", fmt.Sprintf("expected ELFCLASS64, got %s", ef.Class))
	}
	if ef.Machine != elf.EM_X86_64 && ef.Machine != elf.EM_AARCH64 {
		a.addFinding("elf-machine", SeverityError, "", fmt.Sprintf("unsupported ELF machine %s (want EM_X86_64 or EM_AARCH64)", ef.Machine))
	}

	neededSet := make(map[string]struct{})
	if libs, lerr := ef.ImportedLibraries(); lerr == nil {
		for _, lib := range libs {
			neededSet[lib] = struct{}{}
		}
	}
	// Also inspect raw PT_DYNAMIC entries so stripped ELFs without section headers cannot bypass DT_NEEDED checks.
	rawNeededCount := 0
	for i, p := range ef.Progs {
		if p.Type == elf.PT_INTERP {
			interp := readProgCString(elfBytes, p)
			a.addFinding("elf-no-interp", SeverityError, fmt.Sprintf("PT_INTERP[%d]", i), fmt.Sprintf("unexpected PT_INTERP dynamic loader %q", interp))
		}
		if p.Type == elf.PT_GNU_STACK {
			a.Summary["pt_gnu_stack_flags"] = p.Flags.String()
			if p.Flags&elf.PF_X != 0 {
				a.addFinding("elf-nx-stack", SeverityError, fmt.Sprintf("PT_GNU_STACK[%d]", i), fmt.Sprintf("executable stack detected (flags=%s)", p.Flags))
			}
		}
		if p.Type == elf.PT_LOAD && (p.Flags&elf.PF_W != 0) && (p.Flags&elf.PF_X != 0) {
			a.addFinding("elf-wx-load", SeverityError, fmt.Sprintf("PT_LOAD[%d]", i), fmt.Sprintf("writable+executable PT_LOAD segment (flags=%s)", p.Flags))
		}
		if p.Type == elf.PT_DYNAMIC {
			rawNeededCount += countRawDTNeeded(ef, elfBytes, p)
		}
	}
	hasInterp := false
	for _, f := range a.Findings {
		if f.Check == "elf-no-interp" {
			hasInterp = true
			break
		}
	}
	a.Summary["has_pt_interp"] = hasInterp

	needed := make([]string, 0, len(neededSet))
	for lib := range neededSet {
		needed = append(needed, lib)
	}
	sort.Strings(needed)
	for _, lib := range needed {
		a.addFinding("elf-static-no-dt-needed", SeverityError, "DT_NEEDED", fmt.Sprintf("unexpected dynamic library dependency %q", lib))
	}
	if len(needed) == 0 && rawNeededCount > 0 {
		a.addFinding("elf-static-no-dt-needed", SeverityError, "PT_DYNAMIC", fmt.Sprintf("found %d DT_NEEDED entries in PT_DYNAMIC", rawNeededCount))
	}
	if rawNeededCount > len(needed) {
		a.Summary["dt_needed_count"] = rawNeededCount
	} else {
		a.Summary["dt_needed_count"] = len(needed)
	}
	if len(needed) > 0 {
		a.Summary["dt_needed"] = needed
	}

	return a.finalize(), nil
}

func readProgCString(elfBytes []byte, p *elf.Prog) string {
	start := int(p.Off)
	end := start + int(p.Filesz)
	if start < 0 || end > len(elfBytes) || start >= end {
		return ""
	}
	seg := elfBytes[start:end]
	if nul := bytes.IndexByte(seg, 0); nul >= 0 {
		seg = seg[:nul]
	}
	return string(seg)
}

func countRawDTNeeded(ef *elf.File, elfBytes []byte, p *elf.Prog) int {
	if ef.Class != elf.ELFCLASS64 {
		return 0
	}
	start := uint64(p.Off)
	size := uint64(p.Filesz)
	if start > uint64(len(elfBytes)) || size > uint64(len(elfBytes))-start {
		return 0
	}
	r := bytes.NewReader(elfBytes[start : start+size])
	count := 0
	for r.Len() >= 16 {
		var tag int64
		var val uint64
		if err := binary.Read(r, ef.ByteOrder, &tag); err != nil {
			break
		}
		if err := binary.Read(r, ef.ByteOrder, &val); err != nil {
			break
		}
		if elf.DynTag(tag) == elf.DT_NULL {
			break
		}
		if elf.DynTag(tag) == elf.DT_NEEDED {
			count++
		}
	}
	return count
}

var wasmMagic = []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}

// wasmSectionOrder gives the canonical non-custom WebAssembly 1.0/2.0 section order
// (DataCount=12 precedes Code=10).
var wasmSectionOrder = map[byte]int{
	1:  1,  // Type
	2:  2,  // Import
	3:  3,  // Function
	4:  4,  // Table
	5:  5,  // Memory
	6:  6,  // Global
	7:  7,  // Export
	8:  8,  // Start
	9:  9,  // Element
	12: 10, // DataCount
	10: 11, // Code
	11: 12, // Data
}

// AuditWASM walks a WebAssembly v1 binary section by section and verifies:
//   - exact `\x00asm\x01\x00\x00\x00` header
//   - exact section length integrity (no truncation, no trailing bytes, valid LEB128, valid order)
//   - every import (`module.field`) is listed in allowedImports (empty slice = strictly freestanding)
//   - every linear memory section declares an explicit bounded maximum page count (<= 65536)
func AuditWASM(wasmBytes []byte, allowedImports []string) (*ArtifactAudit, error) {
	if len(wasmBytes) == 0 {
		return nil, errors.New("attest: empty WASM input")
	}
	a := &ArtifactAudit{
		Kind: "wasm32",
		Summary: map[string]any{
			"size_bytes": len(wasmBytes),
		},
	}
	if len(wasmBytes) < 8 || !bytes.Equal(wasmBytes[:8], wasmMagic) {
		a.addFinding("wasm-magic", SeverityError, "0x0", "invalid WASM magic/version header (want \\x00asm\\x01\\x00\\x00\\x00)")
		return a.finalize(), nil
	}

	allowed := make(map[string]struct{}, len(allowedImports))
	for _, imp := range allowedImports {
		imp = strings.TrimSpace(imp)
		if imp != "" {
			allowed[imp] = struct{}{}
		}
	}

	pos := 8
	sectionCount := 0
	lastOrder := 0
	var imports []string
	memoryCount := 0
	var minPages, maxPages uint32

	for pos < len(wasmBytes) {
		secOff := pos
		secID := wasmBytes[pos]
		pos++
		secLen, n, err := readULEB128(wasmBytes[pos:])
		if err != nil {
			a.addFinding("wasm-section-length", SeverityError, fmt.Sprintf("0x%x", secOff), fmt.Sprintf("invalid section length LEB128: %v", err))
			return a.finalize(), nil
		}
		pos += n
		if uint64(secLen) > uint64(len(wasmBytes)-pos) {
			a.addFinding("wasm-section-truncated", SeverityError, fmt.Sprintf("section:%d@0x%x", secID, secOff),
				fmt.Sprintf("section declares %d bytes, only %d remain", secLen, len(wasmBytes)-pos))
			return a.finalize(), nil
		}
		payload := wasmBytes[pos : pos+int(secLen)]
		pos += int(secLen)
		sectionCount++

		if secID != 0 {
			ord, ok := wasmSectionOrder[secID]
			if !ok {
				a.addFinding("wasm-section-id", SeverityError, fmt.Sprintf("0x%x", secOff), fmt.Sprintf("unknown WASM section id %d", secID))
				continue
			}
			if ord <= lastOrder {
				a.addFinding("wasm-section-order", SeverityError, fmt.Sprintf("section:%d@0x%x", secID, secOff),
					fmt.Sprintf("section id %d out of canonical order", secID))
			} else {
				lastOrder = ord
			}
		}

		switch secID {
		case 2: // Import
			parsed, ierr := parseWASMImports(payload)
			if ierr != nil {
				a.addFinding("wasm-import-parse", SeverityError, fmt.Sprintf("section:2@0x%x", secOff), ierr.Error())
				break
			}
			for _, imp := range parsed {
				imports = append(imports, imp)
				if _, ok := allowed[imp]; !ok {
					a.addFinding("wasm-import-allowlist", SeverityError, "import:"+imp,
						fmt.Sprintf("disallowed WASM import %q (allowed=%v)", imp, allowedImports))
				}
			}

		case 5: // Memory
			mems, merr := parseWASMMemories(payload)
			if merr != nil {
				a.addFinding("wasm-memory-parse", SeverityError, fmt.Sprintf("section:5@0x%x", secOff), merr.Error())
				break
			}
			for idx, mem := range mems {
				memoryCount++
				if idx == 0 && memoryCount == 1 {
					minPages = mem.min
					maxPages = mem.max
				} else {
					if mem.min > minPages {
						minPages = mem.min
					}
					if mem.max > maxPages {
						maxPages = mem.max
					}
				}
				if !mem.hasMax {
					a.addFinding("wasm-memory-bounded", SeverityError, fmt.Sprintf("memory[%d]", idx),
						fmt.Sprintf("linear memory min=%d pages has no explicit maximum bound", mem.min))
				} else if mem.max < mem.min {
					a.addFinding("wasm-memory-bounded", SeverityError, fmt.Sprintf("memory[%d]", idx),
						fmt.Sprintf("linear memory max=%d < min=%d", mem.max, mem.min))
				} else if mem.max > 65536 {
					a.addFinding("wasm-memory-bounded", SeverityError, fmt.Sprintf("memory[%d]", idx),
						fmt.Sprintf("linear memory max=%d exceeds wasm32 65536-page (4 GiB) limit", mem.max))
				}
			}
		}
	}

	if pos != len(wasmBytes) {
		a.addFinding("wasm-trailing-bytes", SeverityError, fmt.Sprintf("0x%x", pos),
			fmt.Sprintf("found %d trailing byte(s) after last section", len(wasmBytes)-pos))
	}

	a.Summary["section_count"] = sectionCount
	a.Summary["import_count"] = len(imports)
	if len(imports) > 0 {
		a.Summary["imports"] = imports
	}
	a.Summary["memory_count"] = memoryCount
	if memoryCount > 0 {
		a.Summary["memory_min_pages"] = minPages
		a.Summary["memory_max_pages"] = maxPages
	}
	return a.finalize(), nil
}

type wasmMemLimit struct {
	hasMax bool
	min    uint32
	max    uint32
}

func parseWASMImports(payload []byte) ([]string, error) {
	pos := 0
	count, n, err := readULEB128(payload[pos:])
	if err != nil {
		return nil, fmt.Errorf("import count: %w", err)
	}
	pos += n
	out := make([]string, 0, min(int(count), 64))
	for i := uint32(0); i < count; i++ {
		mod, n, err := readWASMName(payload[pos:])
		if err != nil {
			return nil, fmt.Errorf("import[%d] module: %w", i, err)
		}
		pos += n
		field, n, err := readWASMName(payload[pos:])
		if err != nil {
			return nil, fmt.Errorf("import[%d] field: %w", i, err)
		}
		pos += n
		if pos >= len(payload) {
			return nil, fmt.Errorf("import[%d] truncated kind byte", i)
		}
		kind := payload[pos]
		pos++
		switch kind {
		case 0x00: // func typeidx
			_, n, err = readULEB128(payload[pos:])
			if err != nil {
				return nil, fmt.Errorf("import[%d] func typeidx: %w", i, err)
			}
			pos += n
		case 0x01: // table
			if pos >= len(payload) {
				return nil, fmt.Errorf("import[%d] truncated table elemtype", i)
			}
			pos++
			_, n, err = readWASMLimits(payload[pos:])
			if err != nil {
				return nil, fmt.Errorf("import[%d] table limits: %w", i, err)
			}
			pos += n
		case 0x02: // memory
			_, n, err = readWASMLimits(payload[pos:])
			if err != nil {
				return nil, fmt.Errorf("import[%d] memory limits: %w", i, err)
			}
			pos += n
		case 0x03: // global
			if pos+2 > len(payload) {
				return nil, fmt.Errorf("import[%d] truncated global descriptor", i)
			}
			pos += 2
		default:
			return nil, fmt.Errorf("import[%d] invalid descriptor kind 0x%02x", i, kind)
		}
		out = append(out, mod+"."+field)
	}
	if pos != len(payload) {
		return nil, fmt.Errorf("import section has %d trailing bytes", len(payload)-pos)
	}
	return out, nil
}

func parseWASMMemories(payload []byte) ([]wasmMemLimit, error) {
	pos := 0
	count, n, err := readULEB128(payload[pos:])
	if err != nil {
		return nil, fmt.Errorf("memory count: %w", err)
	}
	pos += n
	out := make([]wasmMemLimit, 0, min(int(count), 16))
	for i := uint32(0); i < count; i++ {
		lim, n, err := readWASMLimits(payload[pos:])
		if err != nil {
			return nil, fmt.Errorf("memory[%d]: %w", i, err)
		}
		pos += n
		out = append(out, lim)
	}
	if pos != len(payload) {
		return nil, fmt.Errorf("memory section has %d trailing bytes", len(payload)-pos)
	}
	return out, nil
}

func readWASMLimits(b []byte) (wasmMemLimit, int, error) {
	if len(b) == 0 {
		return wasmMemLimit{}, 0, io.ErrUnexpectedEOF
	}
	flags := b[0]
	pos := 1
	if flags != 0x00 && flags != 0x01 && flags != 0x02 && flags != 0x03 {
		return wasmMemLimit{}, 0, fmt.Errorf("invalid limits flag 0x%02x", flags)
	}
	minVal, n, err := readULEB128(b[pos:])
	if err != nil {
		return wasmMemLimit{}, 0, fmt.Errorf("limits min: %w", err)
	}
	pos += n
	lim := wasmMemLimit{min: minVal}
	if flags&0x01 != 0 {
		maxVal, n, err := readULEB128(b[pos:])
		if err != nil {
			return wasmMemLimit{}, 0, fmt.Errorf("limits max: %w", err)
		}
		pos += n
		lim.hasMax = true
		lim.max = maxVal
	}
	return lim, pos, nil
}

func readWASMName(b []byte) (string, int, error) {
	length, n, err := readULEB128(b)
	if err != nil {
		return "", 0, err
	}
	if uint64(length) > uint64(len(b)-n) {
		return "", 0, io.ErrUnexpectedEOF
	}
	raw := b[n : n+int(length)]
	if !utf8.Valid(raw) {
		return "", 0, errors.New("invalid UTF-8 name")
	}
	return string(raw), n + int(length), nil
}

func readULEB128(b []byte) (uint32, int, error) {
	var result uint32
	var shift uint
	for i := 0; i < len(b) && i < 5; i++ {
		bt := b[i]
		if i == 4 && bt > 0x0f {
			return 0, 0, errors.New("uint32 LEB128 overflow")
		}
		result |= uint32(bt&0x7f) << shift
		if bt&0x80 == 0 {
			return result, i + 1, nil
		}
		shift += 7
	}
	if len(b) < 5 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	return 0, 0, errors.New("unterminated uint32 LEB128")
}

type jsRule struct {
	check string
	re    *regexp.Regexp
	desc  string
}

var jsForbiddenRules = []jsRule{
	{check: "js-no-eval", re: regexp.MustCompile(`\beval\s*\(`), desc: "dynamic eval() is forbidden (CSP violation)"},
	{check: "js-no-new-function", re: regexp.MustCompile(`\bnew\s+Function\b`), desc: "new Function() is forbidden (CSP violation)"},
	{check: "js-no-html-sink", re: regexp.MustCompile(`\.(?:inner|outer)HTML\s*[+\-]?=`), desc: "innerHTML/outerHTML assignment is forbidden"},
	{check: "js-no-html-sink", re: regexp.MustCompile(`\binsertAdjacentHTML\s*\(`), desc: "insertAdjacentHTML() is forbidden"},
	{check: "js-no-document-write", re: regexp.MustCompile(`\bdocument\.write(?:ln)?\s*\(`), desc: "document.write() is forbidden"},
	{check: "js-no-window-global", re: regexp.MustCompile(`\bwindow\s*(?:\.|\[)`), desc: "window global access/pollution is forbidden"},
	{check: "js-no-globalthis-pollution", re: regexp.MustCompile(`\bglobalThis\s*(?:\.[A-Za-z_$][A-Za-z0-9_$]*|\[[^\]]*\])\s*(?:[+\-*/%&|^]{1,2}=|=[^=])`), desc: "globalThis mutation/pollution is forbidden"},
	{check: "js-no-globalthis-pollution", re: regexp.MustCompile(`\bdelete\s+globalThis\s*(?:\.|\[)`), desc: "deleting globalThis properties is forbidden"},
	{check: "js-no-globalthis-pollution", re: regexp.MustCompile(`\bObject\.(?:defineProperty|defineProperties|assign)\s*\(\s*globalThis\b`), desc: "mutating globalThis via Object.* is forbidden"},
	{check: "js-strict-esm", re: regexp.MustCompile(`\bmodule\.exports\b`), desc: "CommonJS module.exports is forbidden in strict ESM"},
	{check: "js-strict-esm", re: regexp.MustCompile(`\bexports\.[A-Za-z_$]`), desc: "CommonJS exports.* mutation is forbidden in strict ESM"},
	{check: "js-strict-esm", re: regexp.MustCompile(`\brequire\s*\(`), desc: "CommonJS require() is forbidden in strict ESM"},
	{check: "js-strict-esm", re: regexp.MustCompile(`\bwith\s*\(`), desc: "with() statement is forbidden in strict ESM"},
}

var jsGlobalThisReadRe = regexp.MustCompile(`\bglobalThis\s*\.`)

// AuditJS verifies Micro-ES2022 CSP-safe strict ESM hardening after stripping
// JS comments, string literals, regex literals, and non-interpolation template text:
//   - zero eval(, new Function, innerHTML/outerHTML=, insertAdjacentHTML(, document.write(
//   - zero window.* references and zero globalThis.* mutations/pollution
//   - zero CommonJS module.exports / require( or strict-mode-breaking with(
//
// Read-only capability host probes (e.g. `cfg.doc || globalThis.document`) are
// counted under Summary["globalthis_reads"] rather than rejected as pollution.
func AuditJS(jsSrc string) (*ArtifactAudit, error) {
	a := &ArtifactAudit{
		Kind: "js-esm",
		Summary: map[string]any{
			"size_bytes": len(jsSrc),
		},
	}

	stripped := stripJSNonCode(jsSrc)
	globalReads := len(jsGlobalThisReadRe.FindAllStringIndex(stripped, -1))
	a.Summary["globalthis_reads"] = globalReads

	for _, rule := range jsForbiddenRules {
		locs := rule.re.FindAllStringIndex(stripped, -1)
		for _, loc := range locs {
			line := 1 + strings.Count(stripped[:loc[0]], "\n")
			snippet := strings.TrimSpace(stripped[loc[0]:loc[1]])
			a.addFinding(rule.check, SeverityError, fmt.Sprintf("line:%d", line), fmt.Sprintf("%s (%q)", rule.desc, snippet))
		}
	}
	return a.finalize(), nil
}

// stripJSNonCode blanks comments, string/regex literal bodies, and static template
// literal segments with spaces (preserving newlines for exact line numbers) while
// retaining code inside `${...}` template interpolations.
func stripJSNonCode(src string) string {
	out := make([]byte, len(src))
	copy(out, src)
	n := len(src)
	i := 0
	var templateBraceDepths []int
	braceDepth := 0
	canStartRegex := true

	blank := func(idx int) {
		if out[idx] != '\n' {
			out[idx] = ' '
		}
	}

	for i < n {
		c := src[i]
		// Comments.
		if c == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				blank(i)
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			blank(i)
			blank(i + 1)
			i += 2
			for i < n {
				if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					blank(i)
					blank(i + 1)
					i += 2
					break
				}
				blank(i)
				i++
			}
			continue
		}
		// Single or double quoted string literals.
		if c == '\'' || c == '"' {
			quote := c
			blank(i)
			i++
			for i < n {
				if src[i] == '\\' && i+1 < n {
					blank(i)
					blank(i + 1)
					i += 2
					continue
				}
				ch := src[i]
				blank(i)
				i++
				if ch == quote {
					break
				}
			}
			canStartRegex = false
			continue
		}
		// Template literals: blank text, keep `${ ... }` expressions visible.
		if c == '`' {
			blank(i)
			i++
			i = scanTemplateText(src, out, i, &templateBraceDepths, braceDepth, blank)
			canStartRegex = false
			continue
		}
		// Regex literals.
		if c == '/' && canStartRegex {
			blank(i)
			i++
			inClass := false
			for i < n && src[i] != '\n' {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					blank(i)
					blank(i + 1)
					i += 2
					continue
				}
				blank(i)
				i++
				if ch == '[' {
					inClass = true
				} else if ch == ']' {
					inClass = false
				} else if ch == '/' && !inClass {
					break
				}
			}
			canStartRegex = false
			continue
		}
		// Track braces so closing `}` resumes an enclosing template literal.
		if c == '{' {
			braceDepth++
			canStartRegex = true
			i++
			continue
		}
		if c == '}' {
			if len(templateBraceDepths) > 0 && braceDepth == templateBraceDepths[len(templateBraceDepths)-1] {
				templateBraceDepths = templateBraceDepths[:len(templateBraceDepths)-1]
				braceDepth--
				blank(i)
				i++
				i = scanTemplateText(src, out, i, &templateBraceDepths, braceDepth, blank)
				canStartRegex = false
				continue
			}
			if braceDepth > 0 {
				braceDepth--
			}
			canStartRegex = true
			i++
			continue
		}
		// Identifiers / keywords update regex-start heuristic.
		if isJSIdentStart(c) {
			start := i
			i++
			for i < n && isJSIdentPart(src[i]) {
				i++
			}
			word := src[start:i]
			switch word {
			case "return", "case", "throw", "new", "typeof", "void", "delete", "in", "of", "await", "yield", "else", "do":
				canStartRegex = true
			default:
				canStartRegex = false
			}
			continue
		}
		if c >= '0' && c <= '9' {
			i++
			for i < n && (isJSIdentPart(src[i]) || src[i] == '.') {
				i++
			}
			canStartRegex = false
			continue
		}
		if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
			canStartRegex = c != ')' && c != ']'
		}
		i++
	}
	return string(out)
}

func scanTemplateText(src string, out []byte, i int, depths *[]int, braceDepth int, blank func(int)) int {
	n := len(src)
	for i < n {
		if src[i] == '\\' && i+1 < n {
			blank(i)
			blank(i + 1)
			i += 2
			continue
		}
		if src[i] == '$' && i+1 < n && src[i+1] == '{' {
			blank(i)
			blank(i + 1)
			*depths = append(*depths, braceDepth+1)
			return i + 2
		}
		ch := src[i]
		blank(i)
		i++
		if ch == '`' {
			return i
		}
	}
	return i
}

func isJSIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isJSIdentPart(c byte) bool {
	return isJSIdentStart(c) || (c >= '0' && c <= '9')
}

var (
	asmTextRe       = regexp.MustCompile(`^TEXT\s+([^\s,]+)\s*,\s*([^,]+)(?:,\s*(.*))?$`)
	asmByteRe       = regexp.MustCompile(`BYTE\s+\$0x([0-9a-fA-F]{1,2})`)
	asmYMMCommentRe = regexp.MustCompile(`\bymm(?:1[0-5]|[0-9])\b`)
	asmYMMMetaRe    = regexp.MustCompile(`\bymm=true\b`)
	asmPlan9YMMRe   = regexp.MustCompile(`\bY(?:1[0-5]|[0-9])\b`)
	asmVZeroOpRe    = regexp.MustCompile(`\bVZEROUPPER\b`)
)

// AuditGoPkg verifies a generated `CGO_ENABLED=0` Dual-Mode Go package:
//   - every `*.go` file parses cleanly with go/parser
//   - zero `import "C"` directives across all Go files (including tests)
//   - exported non-test functions have GoDoc comments (recorded as SeverityWarning
//     so callers see exact missing GoDoc symbols while keeping hard ABI checks strict)
//   - every `TEXT` block in `*.s` files specifies NOSPLIT
//   - any `*.s` `TEXT` block referencing YMM registers contains VZEROUPPER
//     (Plan 9 mnemonic or raw `0xc5 0xf8 0x77` byte sequence in its BYTE stream)
func AuditGoPkg(files map[string][]byte) (*ArtifactAudit, error) {
	if len(files) == 0 {
		return nil, errors.New("attest: empty Go package file map")
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	a := &ArtifactAudit{
		Kind: "gopkg",
	}
	var goFiles, asmFiles, exportedFuncs, missingGoDoc, asmKernels, ymmKernels int
	vzeroOK := true

	for _, name := range names {
		data := files[name]
		switch {
		case strings.HasSuffix(name, ".go"):
			goFiles++
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, name, data, parser.ParseComments)
			if err != nil {
				a.addFinding("gopkg-parse", SeverityError, name, fmt.Sprintf("go/parser failed: %v", err))
				continue
			}
			for _, imp := range f.Imports {
				val, uerr := strconv.Unquote(imp.Path.Value)
				if uerr == nil && val == "C" {
					pos := fset.Position(imp.Pos())
					a.addFinding("gopkg-no-cgo", SeverityError, fmt.Sprintf("%s:%d", name, pos.Line), `forbidden import "C" (must be CGO_ENABLED=0)`)
				}
			}
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || !fd.Name.IsExported() {
					continue
				}
				exportedFuncs++
				if fd.Doc == nil || strings.TrimSpace(fd.Doc.Text()) == "" {
					missingGoDoc++
					pos := fset.Position(fd.Pos())
					a.addFinding("gopkg-godoc", SeverityWarning, fmt.Sprintf("%s:%d", name, pos.Line),
						fmt.Sprintf("exported function %s is missing a GoDoc comment", fd.Name.Name))
				}
			}

		case strings.HasSuffix(name, ".s"):
			asmFiles++
			kCount, yCount, ok := auditAsmFile(a, name, string(data))
			asmKernels += kCount
			ymmKernels += yCount
			if !ok {
				vzeroOK = false
			}
		}
	}

	a.Summary = map[string]any{
		"go_files":            goFiles,
		"asm_files":           asmFiles,
		"exported_funcs":      exportedFuncs,
		"missing_godoc_count": missingGoDoc,
		"godoc_complete":      missingGoDoc == 0,
		"asm_kernels":         asmKernels,
		"ymm_kernels":         ymmKernels,
		"vzeroupper_ok":       vzeroOK,
	}
	return a.finalize(), nil
}

type asmBlock struct {
	symbol      string
	flags       string
	startLine   int
	preComments []string
	bodyLines   []string
	rawBytes    []byte
	hasByteDir  bool
}

func auditAsmFile(a *ArtifactAudit, filename, src string) (kernels, ymmCount int, allVZeroOK bool) {
	lines := strings.Split(strings.ReplaceAll(src, "\r\n", "\n"), "\n")
	var pendingComments []string
	var blocks []*asmBlock
	var cur *asmBlock

	for i, raw := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(raw)
		if m := asmTextRe.FindStringSubmatch(trimmed); m != nil {
			cur = &asmBlock{
				symbol:      m[1],
				flags:       m[2],
				startLine:   lineNo,
				preComments: pendingComments,
			}
			pendingComments = nil
			blocks = append(blocks, cur)
			continue
		}
		if strings.HasPrefix(trimmed, "//") {
			pendingComments = append(pendingComments, trimmed)
			continue
		}
		if trimmed == "" {
			if cur != nil && len(pendingComments) == 0 {
				// Keep comment collection clean between blocks.
			}
			continue
		}
		if cur != nil {
			cur.bodyLines = append(cur.bodyLines, trimmed)
			matches := asmByteRe.FindAllStringSubmatch(trimmed, -1)
			if len(matches) > 0 {
				cur.hasByteDir = true
				for _, bm := range matches {
					v, err := strconv.ParseUint(bm[1], 16, 8)
					if err == nil {
						cur.rawBytes = append(cur.rawBytes, byte(v))
					}
				}
			}
		}
		pendingComments = nil
	}

	allVZeroOK = true
	for _, blk := range blocks {
		kernels++
		loc := fmt.Sprintf("%s:%d", filename, blk.startLine)
		if !strings.Contains(blk.flags, "NOSPLIT") {
			a.addFinding("gopkg-asm-nosplit", SeverityError, loc,
				fmt.Sprintf("TEXT %s missing NOSPLIT flag (flags=%q)", blk.symbol, blk.flags))
		}

		// Wrapper stubs with no BYTE directives delegate to their sibling `*_ftlc` kernel block;
		// check YMM + VZEROUPPER strictly on blocks carrying machine code or direct instructions.
		usesYMM := false
		if blk.hasByteDir {
			for _, c := range blk.preComments {
				if asmYMMCommentRe.MatchString(c) || asmYMMMetaRe.MatchString(c) {
					usesYMM = true
					break
				}
			}
			if !usesYMM {
				for _, ln := range blk.bodyLines {
					if asmYMMCommentRe.MatchString(ln) {
						usesYMM = true
						break
					}
				}
			}
			if usesYMM {
				ymmCount++
				if !hasVZeroUpperBytes(blk.rawBytes) {
					allVZeroOK = false
					a.addFinding("gopkg-asm-vzeroupper", SeverityError, loc,
						fmt.Sprintf("YMM kernel %s missing VZEROUPPER (0xc5 0xf8 0x77) before RET", blk.symbol))
				}
			}
		} else {
			for _, ln := range blk.bodyLines {
				if asmPlan9YMMRe.MatchString(ln) {
					usesYMM = true
					break
				}
			}
			if usesYMM {
				ymmCount++
				hasMnemonic := false
				for _, ln := range blk.bodyLines {
					if asmVZeroOpRe.MatchString(ln) {
						hasMnemonic = true
						break
					}
				}
				if !hasMnemonic {
					allVZeroOK = false
					a.addFinding("gopkg-asm-vzeroupper", SeverityError, loc,
						fmt.Sprintf("Plan 9 YMM routine %s missing VZEROUPPER before RET", blk.symbol))
				}
			}
		}
	}
	return kernels, ymmCount, allVZeroOK
}

// hasVZeroUpperBytes checks for the 3-byte x86-64 VZEROUPPER opcode (`c5 f8 77`)
// preceding a RET (`c3`) in an embedded machine-code blob.
func hasVZeroUpperBytes(b []byte) bool {
	if len(b) < 3 {
		return false
	}
	pattern := []byte{0xc5, 0xf8, 0x77}
	idx := bytes.Index(b, pattern)
	if idx < 0 {
		return false
	}
	// Require a RET (0xc3) somewhere at or after VZEROUPPER (or VZEROUPPER at tail).
	retIdx := bytes.LastIndexByte(b, 0xc3)
	return retIdx < 0 || idx < retIdx
}
