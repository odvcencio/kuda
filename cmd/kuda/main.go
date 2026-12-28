// Command kuda is the unified Kuda (δ& — Delta Andromedae) systems compiler toolchain CLI.
package main

import (
	"fmt"
	"os"
)

const kudaVersion = "0.11.0"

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
	case "arb":
		exitCode, err = cmdArb(rest)
	case "eos":
		exitCode, err = cmdEOS(rest)
	case "bootstrap":
		exitCode, err = cmdBootstrap(rest)
	case "build":
		err = cmdBuild(rest)
	case "web-build":
		err = cmdWebBuild(rest)
	case "dev":
		err = cmdDev(rest)
	case "serve":
		err = cmdServe(rest)
	case "scene-render":
		err = cmdSceneRender(rest)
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
	case "port":
		exitCode, err = cmdPort(rest)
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
	fmt.Fprint(w, `kuda — Kuda (δ& — Delta Andromedae): Plan 9-native zero-GC systems toolchain

Usage:
  kuda <command> [flags] [args]

Commands:
  new [--script] <name> [--template=cli|cell|web|sci|scene3d]
                          Scaffold a kuda.toml project or executable #!/usr/bin/env -S kuda run script
  init [--template=cli|cell|web|sci|scene3d]
                          Initialize a kuda.toml project in the current directory
  doctor [--json]         Probe live toolchain health (go, ftlc, zig, clang, gcc, cells, Vulkan, naga, node, hypha, stdlib, x)
  api [topic|std.mod|x.mod|mod.Sym|search <q>] [--json] [--compact] [--all] [--source]
                          Offline embedded Kuda API & language reference (std.*, x.*, builtins, attrs, diagnostics)
  doc [--format=md|mdpp|html|json] [--short] <file|dir|std.mod[.Sym]> [Symbol[.Member]]
                          GoDoc-style cross-file API docs with [Symbol] cross-reference resolution
  build [--target=bin|native|gopkg|wasm32|js|ptx] [--march=sm_80] [--ptx-groups=N] [--ptx-rows] [--ptx-block-rows] [--ptx-split-rows] [--ptx-batch-rows=N] [--ptx-indexed-rows] [--platform=os/arch,...|all] [--cc=auto|native|ftlc|zig|clang|gcc|portable] [--profile=freestanding] [--emit-abi=c,ts,py,lean] [--no-mir-opt] [--opt-dce] [--proof-opt] [--locked] [--attest] [-o out] <file.kd|dir|kuda.toml>
                          Compile Kuda source, project, or [workspace] (incl. zero-libc freestanding, polyglot ABI, proof-guided elision, 6-platform C23, & 9-target portable Go)
  verify-receipt <artifact|gopkg-dir> <file.slsa.json> [--sbom file.cdx.json] [--allow-import ...] [--json]
                          Verify SLSA v1.0 provenance, optional CycloneDX 1.5 SBOM, and ELF64/Mach-O 64/PE32+/WASM/JS/GoPkg hardening
  web-build --scene3d [-o dir] <project|file.kd>
                          Emit a freestanding scene_frame WASM, ES module and canvas page
  web-build [-o dir] [--verify] <file.kd|file.kdm>
                          Emit std/web + std/gfx3d or .kdm Kuda Markup bundle (--verify gates on formal proofs)
  dev [--addr 127.0.0.1:8080] [--no-verify] [--entry Name] <file.kdm|dir>
                          Live .kdm dev server with multi-route router, CSRF @action, SSE hot-reload, Nonce CSP L3, & KD6008 overlay
  serve [--addr 127.0.0.1:8080] [--no-verify] [--entry Name] <file.kdm|dir>
                          Fail-closed production .kdm HTTP server (Nonce CSP L3, SRI, proof.json, webmcp.json)
  scene-render [--backend=auto|vulkan|metal|browser|mock] [--width 256] [--height 256] [-o frame.ppm|dir]
                          Render standalone scene3d on native GPU (Vulkan/Metal) or emit browser /gpu bundle
  run [--target=bin|native] [--durable] [--journal dir] [--no-cache] <file.kd|-|dir|kuda.toml> [-- args...]
                          Compile via C23 + ftlc -O3 (content-addressed cache) and execute with streaming stdio
  resume [--journal dir] [--inspect] <run_id>
                          Replay a durable run or inspect its journal without executing code
  task manifest <file.kd> [--json]
  task inspect <frame.bin> [--manifest file.kd] [--json]
  eval, -e [--uses /io/stdout:wo] '<expr-or-stmts>'
                          Evaluate a capability-safe Kuda one-liner through the cached native runtime
  cell-run <file.kd>      Compile & execute inside a hardened Tier-1 cells sandbox
  check [--locked] [--opt] <dir|file.kd|file.kdm|kuda.toml>
                          Incremental overlay Merkle check, .kdm safety/A11y check, multi-file project, or [workspace] verification
  lint [--strict] [--arch] [--json] [path...]
                          Run code-quality lints (KD7010-KD7014) and mechanical Watch-Out architectural guards (KD7001-KD7004)
  lock [dir|kuda.toml]    Generate deterministic cryptographic kuda.lock across project, deps, and stdlib
  audit [--strict] [--json] [dir]
                          Verify capability-diff supply-chain firewall & dep ceilings (KD4305/KD4306)
  mod <pack|verify> [--out file.kdmod] [--pure] [--allow-unsafe] [--pubkey hex] <dir|file.kdmod>
                          Pack or verify Ed25519-signed build-script-free .kdmod modules
  k8s emit [--name app] [--namespace ns] [--image img] [--runtime class] [--replicas N] [--cellpool] [--port P] [--allow-unsafe] [--out file.yaml] [--json] <file.kd|dir>
                          Derive least-privilege Kubernetes/CellPool YAML manifests from receipt, uses, @budget, and kuda.lock
  miri [--fn name] [--max-steps N] [--json] <file.kd>
                          Interpret Typed MIR with strict overflow, aliasing & enum checks (KD8001/KD8002)
  fix [--json] <file.kd>  Emit structured AutoFix repair suggestions for compiler & lint diagnostics
  test --bench REGEX [--bench-time 100ms|100x] [--count N] [--target bin|gopkg|wasm32] [--deadline 2ms] [--json]
                          Compare medians with --compare baseline.json --max-regression 5
  test [--cover|--race|--cpuprofile FILE|--memprofile FILE] [--filter regex] <file|dir|./...>
  run [--cpuprofile FILE|--memprofile FILE|--profile KIND=FILE] <file|project> [-- args...]
  pprof [--top|--web|--list REGEX] [--diff BASE] FILE
  test [--filter regex] [--sim] [--seed N] [--runs N] [--faults ...] [--junit file.xml] [--json] [--locked] <dir|file|kuda.toml>
                          Merkle reverse-DAG tests, deterministic simulation (KD8004), JUnit XML & JSON reports
  verify [--emit-tla dir] [--emit-lean dir] [--mermaid-out dir] <file.kd>
                          Deterministic PBT, static contracts, rfork attenuation, deadlock-freedom, resource budgets, @fsm verification, & TLA+/Lean 4/Mermaid export
  verify [--tla-out dir] [--lean-out dir] [--proof-out path] [--max-states N] [--json] <file.kdm>
                          Formally verify .kdm @island components (DAG, BFS safety, Tarjan liveness, TLA+/Lean 4, .kdmproof.json)
  arb <compile|verify|eval> <file.arb> [--out-dir dir] [--json]
                          Compile, formally verify (TLA+/Lean 4), or evaluate Arbiter DSL policies
  eos <verify|compile> <file.eos> [--vram-budget bytes] [--lean-out file] [--out-dir dir] [--json]
                          Verify (shapes, VRAM, Lean 4) or 6-target compile Eos inference pipelines (PTX/MSL/SPIR-V/WGSL/C23/GoPkg/WASM32)
  bootstrap --emit-kudac [--source kudac/]
                          Write the pure Kuda compiler and embedded grammar to standard output
  bootstrap [--json] [--keep-dir dir] [--skip-parser-parity]
                          Run Stage-1->2->3 self-hosting cryptographic fixed-point bootstrap
  fmt [-w] [--check] <file.kd|file.kdm>
                          Canonical zero-config source formatter for .kd and .kdm
  highlight [--html|--json] [--grammar <kuda.bin>] [--query <highlights.scm>] [file.kd|-]
                          Emit tree-sitter HTML or JSON syntax-highlight spans from kuda.bin
  md <render|fmt|lint|parse|check-examples> [flags] [file.md|-]
                          Parse, lint, format, render (HTML/slides with Kuda tree-sitter highlighting), or check Kuda code fences in Markdown++
  explain [--line N] <file.kd>
                          Expand @derive, @wire layouts, uses rows, & sandbox policy
  explain-error [--all] [--json] <KDxxxx>
                          Show diagnostic catalog docs, bad/good examples, & remediation
  lsp [--root dir] [--probe] [--json] [--client neovim|helix|vscode|zed] [--strict] [--client-capabilities file]
                          Start the LSP server or probe its capabilities offline
  mcp [--workspace dir]   Start zero-dependency MCP 2025-03-26 stdio server
  acid <file.kd:line>     Inspect inferred signature, uses, Merkle digest, & callers
  emit-c23-parser [-o dir]
                          Generate Stage-2 self-host C23 parser & verify CST parity
  port <cobol|fortran> [-o dir] [--verify] <file>
                          Agent-verifiable COBOL/Fortran porting & differential oracle
  version                 Print toolchain version
`)
}
