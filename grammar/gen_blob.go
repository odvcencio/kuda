//go:build ignore

package main

import (
	"fmt"
	"os"

	gg "github.com/odvcencio/gotreesitter/grammargen"
	"github.com/odvcencio/kuda/grammar"
)

func main() {
	g := grammar.Grammar()
	if warnings := gg.Validate(g); len(warnings) > 0 {
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "grammar warning: %s\n", w)
		}
	}
	lang, blob, err := gg.GenerateLanguageAndBlob(g)
	if err != nil {
		fmt.Fprintf(os.Stderr, "GenerateLanguageAndBlob failed: %v\n", err)
		os.Exit(1)
	}
	glrConflicts := 0
	for idx, entry := range lang.ParseActions {
		if len(entry.Actions) > 1 {
			glrConflicts++
			if glrConflicts <= 20 {
				fmt.Fprintf(os.Stderr, "conflict entry %d:", idx)
				for _, a := range entry.Actions {
					symName := ""
					if int(a.Symbol) < len(lang.SymbolNames) {
						symName = lang.SymbolNames[a.Symbol]
					}
					fmt.Fprintf(os.Stderr, " [type=%d sym=%s child=%d state=%d]", a.Type, symName, a.ChildCount, a.State)
				}
				fmt.Fprintln(os.Stderr)
			}
		}
	}
	if glrConflicts != 0 {
		fmt.Fprintf(os.Stderr, "FATAL: grammar is not GLR=0 (found %d multi-action entries)\n", glrConflicts)
		os.Exit(1)
	}
	if err := os.WriteFile("grammar/kuda.bin", blob, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write kuda.bin: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote grammar/kuda.bin (%d bytes, states=%d, symbols=%d, glr_conflicts=%d)\n",
		len(blob), lang.StateCount, lang.SymbolCount, glrConflicts)
}
