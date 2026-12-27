package stdlib_test

import (
	"testing"

	"github.com/odvcencio/gotreesitter/taproot/walk"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/grammar"
	"github.com/odvcencio/kuda/lint"
	"github.com/odvcencio/kuda/stdlib"
	"github.com/odvcencio/kuda/verify"
)

func TestAllStdlibModulesParseAndCompileClean(t *testing.T) {
	mods := stdlib.Modules()
	want := []string{"arena_collections", "collections", "core", "crypto", "decimal", "json", "math", "math3d", "media", "netplay", "path", "plan9", "pqc", "scene3d", "sci", "slides", "sort", "task", "text", "textlayout", "time", "turboquant", "web", "wire"}
	if len(mods) != len(want) {
		t.Fatalf("Modules() = %v, want %v", mods, want)
	}
	for i, w := range want {
		if mods[i] != w {
			t.Fatalf("Modules()[%d] = %q, want %q", i, mods[i], w)
		}
		// Verify lookup normalization ("core", "std.core", "core.kd").
		for _, key := range []string{w, "std." + w, w + ".kd"} {
			src, ok := stdlib.Source(key)
			if !ok || len(src) == 0 {
				t.Fatalf("Source(%q) missing or empty", key)
			}
		}

		src, _ := stdlib.Source(w)
		// 1. Strict GLR=0 CST parse (with Go-style ASI) with 0 error/missing nodes.
		root, _, err := walk.ParseFromBlob(grammar.LanguageName, grammar.Blob(), frontend.InsertSemicolons(src))
		if err != nil {
			t.Fatalf("stdlib %s failed CST parse: %v", w, err)
		}
		if root == nil || root.HasError() || root.HasErrorOrMissing() {
			lang, _ := grammar.Language()
			t.Fatalf("stdlib %s CST has error/missing nodes:\n%s", w, root.SExpr(lang))
		}

		// 2. Full frontend semantic check + MIR lowering with 0 diagnostics.
		mod, diags, err := frontend.Compile("std/"+w+".kd", src)
		if err != nil {
			t.Fatalf("stdlib %s failed frontend.Compile:\n%s\nerr=%v",
				w, frontend.RenderDiagnostics(src, diags), err)
		}
		if len(mod.Funcs) == 0 && len(mod.Structs) == 0 && len(mod.Enums) == 0 {
			t.Fatalf("stdlib %s compiled to empty module", w)
		}
		// 3. Architectural Watch-Out lint check (0 errors, 0 warnings).
		lintRep, lerr := lint.LintKDSource("std/"+w+".kd", src, lint.Options{Strict: true, CheckArchInvariants: true})
		if lerr != nil {
			t.Fatalf("stdlib %s lint error: %v", w, lerr)
		}
		if !lintRep.Passed || lintRep.Errors != 0 || lintRep.Warnings != 0 {
			t.Fatalf("stdlib %s failed lint: %+v", w, lintRep.Findings)
		}
		if w == "pqc" {
			// 4. Constant-time side-channel check (KD4401) on std.pqc.
			ctRep, ctErr := verify.VerifyConstantTime(mod)
			if ctErr != nil {
				t.Fatalf("stdlib pqc VerifyConstantTime error: %v", ctErr)
			}
			if ctRep.CheckedFuncs < 10 {
				t.Fatalf("stdlib pqc VerifyConstantTime checked %d funcs, want >= 10", ctRep.CheckedFuncs)
			}
			if !ctRep.Passed || len(ctRep.Violations) != 0 {
				t.Fatalf("stdlib pqc failed VerifyConstantTime: %+v", ctRep.Violations)
			}
		}
		t.Logf("std.%-11s OK (%4dB, %d structs, %d enums, %d caps, %d funcs, lint=0)",
			w, len(src), len(mod.Structs), len(mod.Enums), len(mod.Caps), len(mod.Funcs))
	}
}
