package ir

import "testing"

func TestParseAndEffectiveLogLevel(t *testing.T) {
	cases := []struct {
		raw   string
		want  LogLevel
		valid bool
	}{
		{"off", LogOff, true},
		{"none", LogOff, true},
		{"error", LogError, true},
		{"warn", LogWarn, true},
		{"warning", LogWarn, true},
		{"info", LogInfo, true},
		{"debug", LogDebug, true},
		{"DEBUG", LogDebug, true},
		{"trace", LogOff, false},
		{"verbose", LogOff, false},
	}
	for _, tc := range cases {
		got, err := ParseLogLevel(tc.raw)
		if tc.valid && (err != nil || got != tc.want) {
			t.Fatalf("ParseLogLevel(%q) = (%v, %v), want (%v, nil)", tc.raw, got, err, tc.want)
		}
		if !tc.valid && err == nil {
			t.Fatalf("ParseLogLevel(%q) expected error, got %v", tc.raw, got)
		}
	}

	if got, err := EffectiveLogLevel("", false); err != nil || got != LogInfo {
		t.Fatalf("EffectiveLogLevel(\"\", false) = (%v, %v), want info", got, err)
	}
	if got, err := EffectiveLogLevel("", true); err != nil || got != LogDebug {
		t.Fatalf("EffectiveLogLevel(\"\", true) = (%v, %v), want debug", got, err)
	}
	if got, err := EffectiveLogLevel("warn", true); err != nil || got != LogWarn {
		t.Fatalf("EffectiveLogLevel(\"warn\", true) = (%v, %v), want warn", got, err)
	}
}

func makeLogModule() *Module {
	logCall := func(name string) Stmt {
		return &Eval{Expr: &Call{FuncName: name, Ty: TyVoid}}
	}
	return &Module{
		Funcs: []*Func{
			{
				Name: "normal",
				Body: []Stmt{
					logCall("log::error"),
					logCall("log::warn"),
					logCall("log::info"),
					logCall("log::debug"),
					&If{
						Cond: &ConstBool{Val: true},
						Then: []Stmt{logCall("log::debug"), logCall("log::warn")},
					},
					&While{
						Cond: &ConstBool{Val: false},
						Body: []Stmt{logCall("log::info")},
					},
				},
			},
			{
				Name:  "rt",
				Attrs: []string{"realtime"},
				Body: []Stmt{
					logCall("log::error"),
					logCall("log::debug"),
				},
			},
			{
				Name:  "rtAt",
				Attrs: []string{"@realtime"},
				Body: []Stmt{
					logCall("log::warn"),
				},
			},
		},
	}
}

func countLogCalls(mod *Module) map[string]int {
	counts := map[string]int{}
	var walk func([]Stmt)
	walk = func(stmts []Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *Eval:
				if c, ok := s.Expr.(*Call); ok {
					if _, isLog := logCallLevel(c.FuncName); isLog {
						counts[c.FuncName]++
					}
				}
			case *If:
				walk(s.Then)
				walk(s.Else)
			case *While:
				walk(s.Body)
			}
		}
	}
	for _, fn := range mod.Funcs {
		walk(fn.Body)
	}
	return counts
}

func TestElideLogCalls(t *testing.T) {
	// Release default (info): debug (2) + realtime (3) = 5 elided.
	mInfo := makeLogModule()
	if n := ElideLogCalls(mInfo, LogInfo); n != 5 {
		t.Fatalf("LogInfo elided = %d, want 5", n)
	}
	c := countLogCalls(mInfo)
	if c["log::debug"] != 0 || c["log::info"] != 2 || c["log::warn"] != 2 || c["log::error"] != 1 {
		t.Fatalf("unexpected remaining calls at LogInfo: %+v", c)
	}

	// Debug: only realtime (3) elided.
	mDbg := makeLogModule()
	if n := ElideLogCalls(mDbg, LogDebug); n != 3 {
		t.Fatalf("LogDebug elided = %d, want 3", n)
	}
	c = countLogCalls(mDbg)
	if c["log::debug"] != 2 || c["log::info"] != 2 || c["log::warn"] != 2 || c["log::error"] != 1 {
		t.Fatalf("unexpected remaining calls at LogDebug: %+v", c)
	}

	// Warn: info (2) + debug (2) + realtime (3) = 7 elided.
	mWarn := makeLogModule()
	if n := ElideLogCalls(mWarn, LogWarn); n != 7 {
		t.Fatalf("LogWarn elided = %d, want 7", n)
	}
	c = countLogCalls(mWarn)
	if c["log::debug"] != 0 || c["log::info"] != 0 || c["log::warn"] != 2 || c["log::error"] != 1 {
		t.Fatalf("unexpected remaining calls at LogWarn: %+v", c)
	}

	// Off: all 10 elided.
	mOff := makeLogModule()
	if n := ElideLogCalls(mOff, LogOff); n != 10 {
		t.Fatalf("LogOff elided = %d, want 10", n)
	}
	if len(countLogCalls(mOff)) != 0 {
		t.Fatalf("expected zero remaining log calls at LogOff, got %+v", countLogCalls(mOff))
	}
}
