package frontend

import (
	"bytes"
	"fmt"

	gts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/taproot/diag"
	"github.com/odvcencio/gotreesitter/taproot/walk"
)

// CheckSourceCoverage merges concrete leaves in source order. The running
// right edge lets us check each gap without allocating a span per token.
func CheckSourceCoverage(origSrc []byte, asiMap ASIMap, root *gts.Node, w *walk.Walker, existingSyntaxDiags []diag.Diagnostic) []diag.Diagnostic {
	edge := 0
	if asiMap.ShebangLen > 0 && bytes.HasPrefix(origSrc, []byte("#!")) {
		edge = min(asiMap.ShebangLen, len(origSrc))
		if nl := bytes.IndexByte(origSrc[:edge], '\n'); nl >= 0 {
			edge = nl
		}
	}
	var ds []diag.Diagnostic
	gap := func(end int) {
		for edge < end {
			i := skipTrivia(origSrc[edge:end]) + edge
			if i == end {
				break
			}
			line := bytes.Count(origSrc[:i], []byte("\n")) + 1
			col := i - bytes.LastIndexByte(origSrc[:i], '\n')
			explained := false
			for _, d := range existingSyntaxDiags {
				if (d.Code == "KD1001" || d.Code == "KD1002") && d.Line == line {
					explained = true
					break
				}
			}
			if explained {
				nl := bytes.IndexByte(origSrc[i:end], '\n')
				if nl < 0 {
					break
				}
				edge = i + nl + 1
				continue
			}
			ds = []diag.Diagnostic{{Code: "KD8210", Severity: diag.SeverityError, Line: line, Col: col,
				Message: fmt.Sprintf("Source bytes [%d, %d) have no syntax node", i, end)}}
			return
		}
	}
	var visit func(*gts.Node)
	visit = func(n *gts.Node) {
		if n == nil || n.IsMissing() {
			return
		}
		if count := n.ChildCount(); count > 0 {
			for i := 0; i < count && len(ds) == 0; i++ {
				visit(n.Child(i))
			}
			return
		}
		if n == root && w != nil && w.Type(n) == "source_file" {
			return
		}
		a, b := asiMap.ProjectRange(n.StartByte(), n.EndByte())
		if a >= b {
			return
		}
		gap(min(int(a), len(origSrc)))
		edge = max(edge, int(b))
	}
	visit(root)
	if len(ds) == 0 {
		gap(len(origSrc))
	}
	return ds
}

// Only consume complete trivia at the current boundary. An unterminated
// block comment or any other token stops the scan.
func skipTrivia(src []byte) int {
	i := 0
	for i < len(src) {
		switch src[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			i++
		case '/':
			if i+1 >= len(src) {
				return i
			}
			switch src[i+1] {
			case '/':
				n := bytes.IndexByte(src[i+2:], '\n')
				if n < 0 {
					return len(src)
				}
				i += n + 3
			case '*':
				n := bytes.Index(src[i+2:], []byte("*/"))
				if n < 0 {
					return i
				}
				i += n + 4
			default:
				return i
			}
		default:
			return i
		}
	}
	return i
}

// AssertionOrigin records the outcome of translating one source assertion.
type AssertionOrigin struct {
	ID          uint64
	Kind        string
	Line, Col   int
	Disposition string
}

// CheckAssertionPreservation counts each source identity once, even if
// lowering emits several checks for the same assertion.
func CheckAssertionPreservation(parsedCount int, emittedOrigins []uint64, filename string, expected []AssertionOrigin) []diag.Diagnostic {
	emitted := make(map[uint64]bool, len(emittedOrigins))
	for _, id := range emittedOrigins {
		emitted[id] = true
	}
	seen := make(map[uint64]bool, len(expected))
	var ds []diag.Diagnostic
	for _, a := range expected {
		seen[a.ID] = true
		found := emitted[a.ID]
		delete(emitted, a.ID)
		switch a.Disposition {
		case "filtered", "discharged", "rejected":
			if !found {
				continue
			}
		case "", "emitted":
			if found {
				continue
			}
		}
		ds = append(ds, diag.Diagnostic{Code: "KD8211", Severity: diag.SeverityError, Line: a.Line, Col: a.Col,
			Message: fmt.Sprintf("%s: %s assertion %d has no consistent translation outcome", filename, a.Kind, a.ID)})
	}
	if parsedCount != len(seen) || len(expected) != len(seen) || len(emitted) > 0 {
		ds = append(ds, diag.Diagnostic{Code: "KD8212", Severity: diag.SeverityError, Line: 1, Col: 1,
			Message: fmt.Sprintf("%s: parsed %d assertions, recorded %d origins (%d unique), emitted %d unknown origins", filename, parsedCount, len(expected), len(seen), len(emitted))})
	}
	return ds
}
