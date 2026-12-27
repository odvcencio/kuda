package ir

import "strings"

// ElideDebugPrints removes debug-exempt print calls from mod and returns the
// number of elided calls:
//   - print/println calls in functions lacking /io/stdout:wo are elided when
//     !debug or the function is annotated @realtime.
//   - eprint/eprintln calls in functions lacking /io/stderr:wo are elided when
//     !debug or the function is annotated @realtime.
//
// Calls in functions that declare the matching capability (/io/stdout:wo or
// /io/stderr:wo) are always preserved.
func ElideDebugPrints(mod *Module, debug bool) int {
	if mod == nil {
		return 0
	}
	elided := 0
	for _, fn := range mod.Funcs {
		if fn == nil || len(fn.Body) == 0 {
			continue
		}
		isRT := funcHasAttr(fn, "realtime")
		if debug && !isRT {
			continue
		}
		hasStdout := UsesSubsumes(fn.Uses, UsesRow{Path: "/io/stdout", Mode: CapWO})
		hasStderr := UsesSubsumes(fn.Uses, UsesRow{Path: "/io/stderr", Mode: CapWO})
		elideOut := isRT || (!debug && !hasStdout)
		elideErr := isRT || (!debug && !hasStderr)
		if !elideOut && !elideErr {
			continue
		}
		var n int
		fn.Body, n = elideDebugPrintStmts(fn.Body, elideOut, elideErr)
		elided += n
	}
	return elided
}

func funcHasAttr(fn *Func, name string) bool {
	for _, a := range fn.Attrs {
		trim := strings.TrimPrefix(strings.TrimSpace(a), "@")
		if trim == name || trim == name+"()" {
			return true
		}
	}
	return false
}

func isDebugPrintCall(e Expr, elideOut, elideErr bool) bool {
	c, ok := e.(*Call)
	if !ok || c == nil {
		return false
	}
	switch c.FuncName {
	case "print", "println", "fmt::print", "fmt::println", "io::println", "fmt.print", "fmt.println", "io.println":
		return elideOut
	case "eprint", "eprintln", "fmt::eprint", "fmt::eprintln", "io::eprintln", "fmt.eprint", "fmt.eprintln", "io.eprintln":
		return elideErr
	default:
		return false
	}
}

func elideDebugPrintStmts(stmts []Stmt, elideOut, elideErr bool) ([]Stmt, int) {
	if len(stmts) == 0 {
		return stmts, 0
	}
	out := make([]Stmt, 0, len(stmts))
	elided := 0
	for _, st := range stmts {
		switch s := st.(type) {
		case *Eval:
			if isDebugPrintCall(s.Expr, elideOut, elideErr) {
				elided++
				continue
			}
			out = append(out, s)
		case *Return:
			if isDebugPrintCall(s.Val, elideOut, elideErr) {
				s.Val = nil
				elided++
			}
			out = append(out, s)
		case *If:
			var n1, n2 int
			s.Then, n1 = elideDebugPrintStmts(s.Then, elideOut, elideErr)
			s.Else, n2 = elideDebugPrintStmts(s.Else, elideOut, elideErr)
			elided += n1 + n2
			out = append(out, s)
		case *While:
			var n int
			s.Body, n = elideDebugPrintStmts(s.Body, elideOut, elideErr)
			elided += n
			out = append(out, s)
		case *ForRange:
			var n int
			s.Body, n = elideDebugPrintStmts(s.Body, elideOut, elideErr)
			elided += n
			out = append(out, s)
		case *Switch:
			for i := range s.Cases {
				var n int
				s.Cases[i].Body, n = elideDebugPrintStmts(s.Cases[i].Body, elideOut, elideErr)
				elided += n
			}
			var n int
			s.Default, n = elideDebugPrintStmts(s.Default, elideOut, elideErr)
			elided += n
			out = append(out, s)
		case *Defer:
			var n int
			s.Body, n = elideDebugPrintStmts(s.Body, elideOut, elideErr)
			elided += n
			out = append(out, s)
		case *ArenaBlock:
			var n int
			s.Body, n = elideDebugPrintStmts(s.Body, elideOut, elideErr)
			elided += n
			out = append(out, s)
		case *RforkBlock:
			var n int
			s.Body, n = elideDebugPrintStmts(s.Body, elideOut, elideErr)
			elided += n
			out = append(out, s)
		case *ParBlock:
			for i := range s.Branches {
				var n int
				s.Branches[i], n = elideDebugPrintStmts(s.Branches[i], elideOut, elideErr)
				elided += n
			}
			out = append(out, s)
		case *AltBlock:
			for i := range s.Arms {
				var n int
				s.Arms[i].Body, n = elideDebugPrintStmts(s.Arms[i].Body, elideOut, elideErr)
				elided += n
			}
			out = append(out, s)
		default:
			out = append(out, st)
		}
	}
	return out, elided
}
