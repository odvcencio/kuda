package main

import (
	"context"
	"flag"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var evalCapRowRe = regexp.MustCompile(`^/[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*(?::(?:ro|wo|rw|ctl|stat|none))?$`)

func validateEvalCapRow(raw string) error {
	if !evalCapRowRe.MatchString(raw) {
		return fmt.Errorf("invalid --uses capability row %q (expected /path[:ro|wo|rw|ctl|stat|none])", raw)
	}
	pathPart := raw
	if idx := strings.IndexByte(raw, ':'); idx >= 0 {
		pathPart = raw[:idx]
	}
	for _, seg := range strings.Split(pathPart, "/") {
		if seg == ".." {
			return fmt.Errorf("invalid --uses capability row %q: path traversal segment \"..\" is not allowed", raw)
		}
	}
	return nil
}

func cmdEval(args []string) (int, error) {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	usesStr := fs.String("uses", "/io/stdout:wo", "comma-separated Plan 9 capabilities granted to the evaluated snippet")
	optLevel := fs.String("opt", "-O3", "ftlc optimization level")
	march := fs.String("march", "", "target microarchitecture")
	noCache := fs.Bool("no-cache", false, "disable native script binary cache")
	mirOpt := fs.Bool("mir-opt", true, "run pure deterministic Typed MIR optimizer (default: true)")
	noMIROpt := fs.Bool("no-mir-opt", false, "disable default Typed MIR optimizer")
	optDCE := fs.Bool("opt-dce", false, "enable call-graph dead-function elimination with --mir-opt")
	proofOpt := fs.Bool("proof-opt", false, "run proof-guided optimization before running")
	pos, guestArgs, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return 2, err
	}
	if len(pos) < 1 {
		return 2, fmt.Errorf("usage: kuda eval [--uses /io/stdout:wo] '<expr-or-stmts>'")
	}
	snippet := strings.TrimSpace(pos[0])
	if snippet == "" {
		return 2, fmt.Errorf("empty eval snippet")
	}
	progArgs := append(pos[1:], guestArgs...)

	var usesList []string
	if strings.TrimSpace(*usesStr) != "" {
		for _, raw := range strings.Split(*usesStr, ",") {
			u := strings.TrimSpace(raw)
			if u == "" {
				return 2, fmt.Errorf("invalid --uses %q: empty capability entry", *usesStr)
			}
			if verr := validateEvalCapRow(u); verr != nil {
				return 2, verr
			}
			usesList = append(usesList, u)
		}
	}
	usesClause := ""
	if len(usesList) > 0 {
		usesClause = " uses " + strings.Join(usesList, ", ")
	}

	body := wrapEvalBody(snippet)
	src := fmt.Sprintf("pkg main\n\npub func main() !%s {\n    %s\n}\n", usesClause, body)

	prep := emitPrepOptions{
		MIROpt:   *mirOpt && !*noMIROpt,
		OptDCE:   *optDCE,
		ProofOpt: *proofOpt,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return runScriptSource(ctx, "<eval>", []byte(src), *optLevel, *march, prep, *noCache, false, progArgs)
}

func isBareEvalExpr(snippet string) bool {
	s := strings.TrimSpace(snippet)
	if s == "" || strings.Contains(s, ";") || strings.Contains(s, "\n") {
		return false
	}
	for _, pfx := range []string{
		"let ", "var ", "if ", "if(", "for ", "while ", "while(",
		"match ", "return ", "return", "arena ", "arena(", "guard ", "defer ",
		"println(", "print(", "eprintln(", "eprint(", "assert(",
	} {
		if strings.HasPrefix(s, pfx) {
			return false
		}
	}
	return true
}

func wrapEvalBody(snippet string) string {
	if isBareEvalExpr(snippet) {
		return fmt.Sprintf("println(\"{}\", (%s))", snippet)
	}
	return snippet
}
