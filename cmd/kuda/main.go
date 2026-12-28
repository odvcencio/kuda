// Command kuda is the unified Kuda (δ& — Delta Andromedae) systems compiler toolchain CLI.
package main

import (
	_ "embed"
	"fmt"
	"os"
)

//go:embed usage.txt
var embeddedUsage string

const kudaVersion = "0.13.0"

// The release packager supplies this even on a linked Git worktree,
// where the Go toolchain may omit vcs.revision from the build info.
var releaseRevision string

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}
	cmd := args[0]
	rest := args[1:]

	var err error
	var exitCode int

	switch cmd {
	case "new":
		err = cmdNew(rest)
	case "init":
		err = cmdInit(rest)
	case "doctor":
		err = cmdDoctor(rest)
	case "api":
		err = cmdAPI(rest)
	case "doc":
		err = cmdDoc(rest)
	case "bootstrap":
		exitCode, err = cmdBootstrap(rest)
	case "build":
		err = cmdBuild(rest)
	case "web-build":
		err = cmdWebBuild(rest)
	case "run":
		exitCode, err = cmdRun(rest)
	case "resume":
		exitCode, err = cmdResume(rest)
	case "task":
		err = cmdTask(rest)
	case "eval", "-e":
		exitCode, err = cmdEval(rest)
	case "cell-run":
		exitCode, err = cmdCellRun(rest)
	case "check":
		exitCode, err = cmdCheck(rest)
	case "lint":
		exitCode, err = cmdLint(rest)
	case "lock":
		err = cmdLock(rest)
	case "audit":
		exitCode, err = cmdAudit(rest)
	case "mod":
		exitCode, err = cmdMod(rest)
	case "k8s":
		exitCode, err = cmdK8s(rest)
	case "miri":
		exitCode, err = cmdMIRI(rest)
	case "fix":
		exitCode, err = cmdFix(rest)
	case "pprof":
		err = cmdPprof(rest)
	case "test":
		exitCode, err = cmdTest(rest)
	case "verify":
		exitCode, err = cmdVerify(rest)
	case "fmt":
		err = cmdFmt(rest)
	case "highlight":
		err = cmdHighlight(rest)
	case "md", "mdpp":
		exitCode, err = cmdMDPP(rest)
	case "explain":
		err = cmdExplain(rest)
	case "explain-error":
		err = cmdExplainError(rest)
	case "verify-receipt":
		exitCode, err = cmdVerifyReceipt(rest)
	case "lsp":
		exitCode, err = cmdLSP(rest)
	case "mcp":
		err = cmdMCP(rest)
	case "acid":
		err = cmdAcid(rest)
	case "emit-c23-parser":
		err = cmdEmitC23Parser(rest)
	case "version", "--version", "-v":
		fmt.Printf("kuda %s (Kuda δ& — Delta Andromedae)\n", kudaVersion)
		if releaseRevision != "" {
			fmt.Printf("revision %s\n", releaseRevision)
		}
		return 0
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "kuda: unknown command %q\n\n", cmd)
		printUsage(os.Stderr)
		return 2
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "kuda %s: %v\n", cmd, err)
		if exitCode == 0 {
			return 1
		}
		return exitCode
	}
	return exitCode
}

func printUsage(w *os.File) {
	fmt.Fprint(w, embeddedUsage)
}
