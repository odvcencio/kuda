package ir

import (
	"fmt"
	"strings"
)

// LogLevel controls compile-time elision of built-in log.debug/info/warn/error
// diagnostic calls. Higher numeric values are more verbose.
type LogLevel int

const (
	LogOff   LogLevel = 0
	LogError LogLevel = 1
	LogWarn  LogLevel = 2
	LogInfo  LogLevel = 3
	LogDebug LogLevel = 4
)

// String returns the canonical CLI spelling of a LogLevel.
func (l LogLevel) String() string {
	switch l {
	case LogOff:
		return "off"
	case LogError:
		return "error"
	case LogWarn:
		return "warn"
	case LogInfo:
		return "info"
	case LogDebug:
		return "debug"
	default:
		return fmt.Sprintf("LogLevel(%d)", int(l))
	}
}

// ParseLogLevel parses "off", "error", "warn", "info", or "debug".
func ParseLogLevel(s string) (LogLevel, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "off", "none":
		return LogOff, nil
	case "error":
		return LogError, nil
	case "warn", "warning":
		return LogWarn, nil
	case "info":
		return LogInfo, nil
	case "debug":
		return LogDebug, nil
	default:
		return LogOff, fmt.Errorf("invalid --log-level=%q (expected off, error, warn, info, or debug)", s)
	}
}

// EffectiveLogLevel resolves an optional --log-level flag against the build's
// debug mode: explicit flag wins; otherwise debug builds default to debug and
// release builds default to info.
func EffectiveLogLevel(raw string, debug bool) (LogLevel, error) {
	if strings.TrimSpace(raw) != "" {
		return ParseLogLevel(raw)
	}
	if debug {
		return LogDebug, nil
	}
	return LogInfo, nil
}

func logCallLevel(name string) (LogLevel, bool) {
	switch name {
	case "log::error":
		return LogError, true
	case "log::warn":
		return LogWarn, true
	case "log::info":
		return LogInfo, true
	case "log::debug":
		return LogDebug, true
	default:
		return LogOff, false
	}
}

func isRealtimeFunc(fn *Func) bool {
	if fn == nil {
		return false
	}
	for _, a := range fn.Attrs {
		if a == "realtime" || a == "@realtime" ||
			strings.HasPrefix(a, "realtime(") || strings.HasPrefix(a, "@realtime(") {
			return true
		}
	}
	return false
}

// ElideLogCalls removes built-in log::* calls whose severity is more verbose
// than minLevel, and removes all log::* calls inside @realtime functions
// regardless of minLevel. Returns the number of elided calls.
func ElideLogCalls(mod *Module, minLevel LogLevel) int {
	if mod == nil {
		return 0
	}
	elided := 0
	var filterStmts func(stmts []Stmt, forceElide bool) []Stmt
	filterStmts = func(stmts []Stmt, forceElide bool) []Stmt {
		if len(stmts) == 0 {
			return stmts
		}
		out := stmts[:0]
		for _, st := range stmts {
			switch s := st.(type) {
			case *Eval:
				if call, ok := s.Expr.(*Call); ok {
					if lvl, isLog := logCallLevel(call.FuncName); isLog && (forceElide || lvl > minLevel) {
						elided++
						continue
					}
				}
				out = append(out, st)
			case *If:
				s.Then = filterStmts(s.Then, forceElide)
				s.Else = filterStmts(s.Else, forceElide)
				out = append(out, st)
			case *While:
				s.Body = filterStmts(s.Body, forceElide)
				out = append(out, st)
			case *ForRange:
				s.Body = filterStmts(s.Body, forceElide)
				out = append(out, st)
			case *Switch:
				for i := range s.Cases {
					s.Cases[i].Body = filterStmts(s.Cases[i].Body, forceElide)
				}
				s.Default = filterStmts(s.Default, forceElide)
				out = append(out, st)
			case *Defer:
				s.Body = filterStmts(s.Body, forceElide)
				out = append(out, st)
			case *ArenaBlock:
				s.Body = filterStmts(s.Body, forceElide)
				out = append(out, st)
			case *RforkBlock:
				s.Body = filterStmts(s.Body, forceElide)
				out = append(out, st)
			case *ParBlock:
				for i := range s.Branches {
					s.Branches[i] = filterStmts(s.Branches[i], forceElide)
				}
				out = append(out, st)
			case *AltBlock:
				for i := range s.Arms {
					s.Arms[i].Body = filterStmts(s.Arms[i].Body, forceElide)
				}
				out = append(out, st)
			default:
				out = append(out, st)
			}
		}
		return out
	}

	for _, fn := range mod.Funcs {
		if fn == nil {
			continue
		}
		fn.Body = filterStmts(fn.Body, isRealtimeFunc(fn))
	}
	return elided
}
