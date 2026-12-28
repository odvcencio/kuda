# Tooling, Agent Protocol & Enterprise Supply-Chain — Kuda (`δ&`)

This document is the reference for Kuda's IDE integration (`lsp/`, `editors/`), agent-native Model Context Protocol server (`mcp/`), cryptographic supply-chain attestation and artifact hardening (`attest/`), machine-readable diagnostics (`frontend/diag_catalog.go`), and crash-resistance fuzzing (`frontend/`, `pkg/`).

All four subsystems preserve Kuda's core engineering rules: zero external runtime dependencies (`CGO_ENABLED=0` clean, zero `node_modules`, zero root `gotreesitter/grammars` catalog imports, resolving directly against published `github.com/odvcencio/gotreesitter v1.0.0-rc.4`, `github.com/odvcencio/cells v0.5.0`, and `m31labs.dev/mdpp v0.6.3`), deterministic outputs, and strict Plan 9 capability visibility.

---

## 1. LSP 3.17 Server (`lsp/`) & Editor Packages (`editors/`)

Launch the Language Server Protocol 3.17 server over `Content-Length`-framed stdio:

```sh
kuda lsp
```

`lsp/` uses the embedded `grammar/kuda.bin` grammar, `gotreesitter/overlay` incremental trees, `check.BuildWorkspaceIndex`, and `grammar/highlights.scm`. It loads the [embedded `std.*` and `x.*` modules](PACKAGES_AND_STDLIB.md) on demand.

### 1.1 Advertised Capabilities (`initialize`)

| Capability | Behavior |
|---|---|
| `textDocumentSync` | Incremental UTF-16 edits (`change: 2`) over live overlay documents |
| `publishDiagnostics` | Live `KDxxxx` diagnostics carrying `codeDescription.href` pointing to `https://github.com/odvcencio/kuda/blob/main/docs/SPEC.md#<KDcode>` |
| `hoverProvider` | Markdown hover showing declaration signature, `@wire(size, align)` byte layout, Plan 9 `uses` rows, `@derive(...)` synthesized helpers, and doc comments (local, workspace, and embedded modules) |
| `completionProvider` | Trigger chars `.`, `:`, `@`, `/` — context-aware suggestions for keywords, `std.*` and `x.*` modules and exports, locals/params, struct fields after `.`, enum variants after `::`, `@attributes` (`@wire`, `@derive`, `@target`, `@grad`, `@assert_fact`, `@island`), and Plan 9 capability paths (`/fs`, `/net`, `/gpu`, `/dom`, `/nav`, `/clock`, `/rand`, `/env`) |
| `definitionProvider` | Go-to-definition across open overlays, indexed workspace files, and embedded `std.*` and `x.*` modules |
| `referencesProvider` | Workspace-wide symbol references respecting local lexical scope |
| `renameProvider` (`prepareProvider: true`) | Atomic `WorkspaceEdit` rename across open overlays and indexed workspace files; rejects keywords and immutable embedded symbols |
| `documentSymbolProvider` | Hierarchical file declarations |
| `workspaceSymbolProvider` | Fuzzy query across workspace declarations and embedded modules |
| `documentFormattingProvider` | Canonical zero-config formatting via `frontend.Format` |
| `codeActionProvider` | Preferred `quickfix` edits (e.g., adding missing Plan 9 `uses /path:mode` on `KD4xxx`, missing imports on `KD2005`, embedded imports on `KD2002`) plus `source.formatDocument` |
| `signatureHelpProvider` | Trigger chars `(`, `,` — function parameter list and active parameter index |
| `inlayHintProvider` | Inferred local variable types, `@wire` byte sizes, and `uses` capability summaries |
| `semanticTokensProvider` | Full LSP 3.17 5-int delta-encoded tokens (18 token types, 5 modifiers) driven by `grammar/highlights.scm` |
| `experimental` | `{ acidInspect: true, highlights: true }` — exposes custom Plan 9 `acid/inspect` endpoint (`< 50 µs` enclosing declaration, capability, and blast-radius report) |

### 1.2 Ready-to-Install Editor Configurations (`editors/`)

Zero `node_modules` and zero compiled binaries are vendored under `editors/`:

- **VS Code (`editors/vscode/`)**: `package.json` (language `kuda` for `.kd`), `language-configuration.json`, `syntaxes/kuda.tmLanguage.json`, and `README.md`. All JSON files are validated with Go's `encoding/json` in `TestVSCodeEditorJSONFilesValid`.
- **Neovim (`editors/neovim/kuda.lua`)**: `vim.filetype.add` for `.kd` and `kuda.toml`, native Neovim 0.11 `vim.lsp.config("kuda", ...)` / `vim.lsp.enable("kuda")` with Neovim 0.10 `nvim-lspconfig` fallback, plus the `:KudaAcid` user command calling `acid/inspect`.
- **Zed (`editors/zed/`)**: `extension.toml` and `languages/kuda/config.toml` wiring `kuda lsp` for `Kuda` files.

Verification (`lsp/enterprise_lsp_test.go`, `lsp/kdm_lsp_test.go`): covers every advertised LSP 3.17 capability over `Content-Length` stdio framing (UTF-16 emoji/non-ASCII positions, cross-file references + rename, quick-fix application, semantic tokens, inlay hints, signature help, formatting, `workspace/symbol`), plus `.kdm` diagnostics (`KD6000`–`KD6008` incl. live formal verification counterexample/lasso squiggles & proof summary hover via `kdm.VerifyFile`), `kdm.FormatKDM`, `documentSymbol`, `@`/`<` completions (incl. `@invariant`, `@eventually`, `@fair`, `@requires`, `@ensures`, `old(...)`), and VS Code/Neovim/Zed `.kdm` configs (`kdm.tmLanguage.json` validated).

### 1.3 Inspect and merge Kuda declarations

Use `kudac entity` to review changes by declaration, even when a file has been reordered.

```sh
kudac entity list stdlib/core.kd
kudac entity diff --json old.kd new.kd
kudac merge left.kd right.kd
kudac merge --base base.kd --check -o result.kd ours.kd theirs.kd
```

Both `list` and `diff` accept `--json`. The `entities` array includes IDs such as `std.core::fn::AbsI64`, attached comments, attributes and `uses` rows. An implicit package uses `main` in the ID. The SHA-256 `sig_digest` covers the header, attributes, capability rows and member signatures. The `body_digest` covers the formatted declaration including its documentation. The `changes` array reports `added`, `deleted`, `signature_changed`, `body_changed`, `doc_changed` and `capability_widened`.

Without a base, `merge` orders declarations by ID and combines imports, `@derive` arguments, non-wire struct fields and implementation methods. With `--base`, a missing declaration or member counts as a deletion only if it existed in the base. A competing edit produces a `delete_modify` conflict. Concurrent edits to a `@wire` struct or enum produce a `wire_layout` conflict.

Review any `capability_widening` conflict before using `--allow-cap-widening`. A new path or broader mode can grant more access. For example, `/fs/tmp:ro` grants less access than `/fs:rw`. The Git driver always enforces this check.

Use `--check` to run the native parser and semantic checks on a clean result before writing it. By default, `merge` prints source. With `-o`, it writes source to the named file. With `--json`, it prints an object containing `clean`, `merged` and `conflicts`. A conflict includes its ID, kind and, where applicable, member name. Each command accepts a trailing `blob.gtsv3raw` to override the embedded grammar.

The repository assigns `*.kd` to the `kuda` merge driver in `.gitattributes`. Put `kudac` on your path and register the driver once per checkout.

```sh
git config merge.kuda.driver 'kudac merge-driver %O %A %B %P'
```

Git supplies the base, current file, incoming file and path. `kudac merge-driver` writes the result to the current file (`%A`). Both merge commands exit with `0` for a clean result, `1` for conflicts with markers, or `2` for an error. Resolve the marked alternatives before parsing the file again. The formatter accepts up to 128 KiB of formatted source per input. Exceeding a buffer limit stops the merge.

---

## 2. Agent-Native MCP Server (`mcp/`, Protocol `2025-03-26`)

Launch Kuda's zero-dependency Model Context Protocol server over stdio:

```sh
kuda mcp [--workspace <dir>]
```

`mcp.NewServer(opts)` speaks JSON-RPC 2.0 (`protocolVersion: "2025-03-26"`), auto-detecting **both** newline-delimited MCP stdio framing **and** `Content-Length:` header framing per message and replying in the matching framing. Calls are concurrency-safe and recover panics into JSON-RPC `-32603` errors. Supported lifecycle methods: `initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`, `resources/list`, `resources/read`, `prompts/list`, and `prompts/get`.

### 2.1 Go Embedding Surface

- `mcp.ProtocolVersion` (`"2025-03-26"`)
- `mcp.Options{Name, Version, WorkspaceDir, FTLCPath, DoctorFunc, DiagLookupFunc, AllDiagsFunc}`
- `mcp.NewServer(opts Options) *Server`
- `(*Server).ServeStdio(in io.Reader, out io.Writer) error`
- `(*Server).HandleMessage(raw []byte) ([]byte, bool)`
- `(*Server).Tools() []ToolDef`

Optional `DoctorFunc`, `DiagLookupFunc`, and `AllDiagsFunc` hooks let `cmd/kuda` inject live `kuda doctor` probes and the full `frontend.LookupDiag` / `frontend.AllDiagDocs` catalog with zero package coupling.

### 2.2 21 Tools

| Tool | Purpose |
|---|---|
| `kuda_check` | Check a `.kd` file, `kuda.toml` directory, or inline `source`; returns structured `KDxxxx` diagnostics and spans |
| `kuda_build` | Compile a `.kd` file or `kuda.toml` project to `bin`, `native`, `gopkg`, `wasm32`, `js`, or `ptx`; returns artifact paths, sizes, SHA-256 digests, and `.kdreceipt.json` zero-alloc summary |
| `kuda_test` | Execute Kuda `test_*` functions via `frontend` + target emitter |
| `kuda_benchmark` | Run one named native benchmark from a trusted workspace file (`--allow-benchmarks`) and return timings and optional source hotspots |
| `kuda_explain` | Expand `@wire` byte layouts, `@derive` helpers, monomorphized generics, and Plan 9 `uses` rows |
| `kuda_acid_inspect` | Sub-millisecond `/acid` symbol, type, capability, and caller/callee inspection via `overlay` + `check.BuildWorkspaceIndex` |
| `kuda_verify` | Run `verify/` property-based testing, `memfs::faulty`/`simclock`, TLA+ liveness, and Lean 4 export |
| `kuda_fmt` | Canonical formatting via `frontend.Format` (`.kd`) or `kdm.FormatKDM` (`.kdm`) for inline source, single files, or directories (`write`, `check_only`) |
| `kuda_kdm_check` | Parse and check `.kdm` file or inline `source` via `kdm.Parse` + `kdm.Check`, returning `KD6000`–`KD6008` diagnostics and component summaries |
| `kuda_kdm_build` | Compile `.kdm` via `kdm.Compile` + `kdm.CompileBundle` + `kdm.RenderPage`, returning HTML/CSS bytes, `client_wasm_bytes` (`0` for static), CSP, nonce, SRI `sha384-` hashes, and optional `out_dir` writes |
| `kuda_kdm_verify` | Formally verify `.kdm` `@island` components via `kdm.VerifyProgram` (DAG acyclicity `KD6007`, BFS safety, `@ensures(old(...))`, Tarjan-SCC `FairnessWeak` liveness `KD6008`, TLA+ `.tla`/`.cfg`, CST-validated Lean 4 `.lean`, and optional `.wasm`-bound `.kdmproof.json`) |
| `kuda_lint` | Run code-quality lints (`KD7010`–`KD7014`) and mechanical architectural guards (`KD7001`–`KD7004`) |
| `kuda_audit` | Verify capability-diff supply-chain firewall and dependency ceilings (`KD4305`/`KD4306`) |
| `kuda_miri` | Interpret Typed MIR with strict overflow, aliasing, and enum checks (`KD8001`/`KD8002`) |
| `kuda_abi` | Emit polyglot ABI bindings (`c`, `ts`, `py`, `lean`) |
| `kuda_fix` | Emit structured AutoFix repair suggestions for compiler and lint diagnostics |
| `kuda_k8s_emit` | Derive least-privilege Kubernetes / CellPool YAML manifests from receipt, `uses`, `@budget`, and `kuda.lock` |
| `kuda_api` | Query offline embedded Kuda API and language reference (`sugar`, `fmt`, `std.*`, `x.*`, builtins, attrs, raw source, diagnostics) |
| `kuda_doc` | Generate GoDoc-style cross-file API documentation |
| `kuda_explain_error` | Look up structured remediation and valid/invalid examples for a `KDxxxx` diagnostic |
| `kuda_doctor` | Probe local toolchain availability (`ftlc`, `go`, `cells`, GPU tools, `node`, embedded `stdlib` and `x`) |

*(Note: `kuda_eos_verify`, `kuda_arb_verify`, `kuda_arb_compile`, and `kuda_port_legacy` were removed with their Go packages in `v0.12.0` `#140`.)*

### 2.3 28 Resources & 3 Prompts

- **Resources (`resources/list`, `resources/read`)**:
  - `kuda://stdlib/<name>` for 16 core modules, such as `kuda://stdlib/core`
  - `kuda://x/<name>` for 7 application modules, such as `kuda://x/turboquant`
  - `kuda://api` (offline embedded API reference)
  - `kuda://api/sugar` (modern Kuda 0.13.0 syntax sugar, idioms, Go-style deps, and gotchas)
  - `kuda://api/fmt` (`kuda fmt` CLI and MCP `kuda_fmt` usage guide)
  - `kuda://diagnostics` (machine-readable `KDxxxx` JSON catalog — `156` entries)
  - `kuda://spec` (`docs/SPEC.md` when inside the workspace, or embedded summary)
- **Prompts (`prompts/list`, `prompts/get`)**:
  - `write-verified-cell` (`purpose`, optional `capabilities`)
  - `audit-capabilities` (`target`)
  - `build-kdm-page` (zero-VDOM, zero-XSS, formally verifiable `.kdm` authoring guide covering `<Slot />`, `<Link prefetch="hover" transition>`, scoped `<style>`, typed `@click`, `@island`, `@invariant`/`@eventually`/`@fair`/`@requires`/`@ensures(old(...))`, `KD6001`–`KD6008`, and `kuda_kdm_verify`)

Verification (`mcp/mcp_test.go`): exercises both newline and `Content-Length` framings, tool schemas, resources, prompts, `-32601`/`-32700` errors, and concurrency under `-race`.

`kuda_explain_error` also includes built-in fallback descriptions for `KD2701`–`KD2703` (`@fsm`) and `KD6000`–`KD6008` (`.kdm`) when `mcp.Server` runs without an injected `DiagLookupFunc`.

For live `.kdm` / HTTP / WS / SSE serving (moved out of this repo in `v0.12.0`), see [`https://github.com/odvcencio/shimu`](https://github.com/odvcencio/shimu) and [`KUDA_MARKUP.md`](KUDA_MARKUP.md).

---

## 3. Supply-Chain Attestation, Reproducibility & Artifact Auditing (`attest/`)

`attest/` uses only the Go standard library in production code and emits deterministic, timestamp-free supply-chain artifacts:

```sh
kuda build --attest --target=<bin|native|gopkg|wasm32|js> [-o out] <path>
kuda verify-receipt <artifact> <file.slsa.json> [--sbom <file.cdx.json>] [--json]
```

### 3.1 SLSA v1.0 / in-toto Provenance (`attest/slsa.go`)

`GenerateProvenance(req BuildEvidence) (*Statement, []byte, error)` emits canonical sorted JSON with:

- `_type`: `https://in-toto.io/Statement/v1`
- `predicateType`: `https://slsa.dev/provenance/v1`
- `subject`: emitted artifact name and exact `sha256` digest
- `predicate.buildDefinition.buildType`: `https://github.com/odvcencio/kuda/build/v1`
- `predicate.runDetails.builder.id`: `https://github.com/odvcencio/kuda/builder/v1` (default)
- Sorted `resolvedDependencies`: every `.kd` source file SHA-256, `kuda.toml` SHA-256, embedded `std.*` and `x.*` module digests, target, and compiler version
- Kuda extension block: declared Plan 9 `uses` capability closure, `@wire` contract count, and `ftlc --facts` summary (`zero_alloc`, `simd_loops`, `syscall_free`)

`VerifyProvenance(artifactBytes, slsaJSON []byte) (*VerifyResult, error)` performs strict offline JSON decoding (rejecting trailing garbage), validates statement and predicate types, and verifies exact artifact SHA-256 equality in constant time (rejecting 1-byte tampers cleanly).

### 3.2 CycloneDX 1.5 Minimal SBOM (`attest/sbom.go`)

`GenerateSBOM(req BuildEvidence) (*CycloneDXBOM, []byte, error)` emits deterministic CycloneDX `1.5` JSON (`bomFormat: "CycloneDX"`) with an RFC 4122 v5 hash-derived `urn:uuid:` serial number covering the main artifact, `.kd` source units, `kuda.toml`, imported `std.*` and `x.*` modules, local dependencies, and target runtime (`zero-dep static C23`, `CGO_ENABLED=0 GoPkg`, `freestanding wasm32`, or `strict ESM js`) with SHA-256 digests. `ValidateSBOM(sbomJSON)` checks structural validity offline.

### 3.3 Emitted Artifact Hardening Auditor (`attest/audit.go`)

| Function | Enforced Invariants |
|---|---|
| `AuditELF(elfBytes)` | Parses real `debug/elf` headers: `ELFCLASS64`, valid machine (`EM_X86_64`/`EM_AARCH64`), zero `DT_NEEDED` dynamic libraries on static builds, zero unexpected `PT_INTERP`, non-executable `PT_GNU_STACK` (W^X clean) |
| `AuditMachO(bin)` | Parses `debug/macho`: `Magic64`, `CpuArm64`/`CpuAmd64`, `TypeExec`; flags non-system dylibs outside `/usr/lib/` and `/System/Library/` |
| `AuditPE(bin)` | Parses `debug/pe`: PE32+ `OptionalHeader64`, `AMD64`/`ARM64`, and enforces `NX_COMPAT` (`0x0100`) + `DYNAMIC_BASE` (`0x0040`) |
| `AuditBinaryAuto(bin)` | Sniffs magic (`\x7fELF`, Mach-O 64, `MZ`, `\x00asm`) and dispatches automatically (`kuda verify-receipt` default; `8/8` `-race` PASS in `attest/`, `15/15` cross-platform binaries PASS in `emit/c23`) |
| `AuditWASM(wasmBytes, allowedImports)` | Full binary section walker: `\x00asm\x01\x00\x00\x00` magic, exact section bounds (no truncation or trailing bytes), imports strictly within `allowedImports` (empty for freestanding), bounded linear memory |
| `AuditJS(jsSrc)` | Verifies zero `eval(`, zero `new Function`, zero `innerHTML =`, zero `document.write`, zero `window.` or `globalThis.` mutations (CSP-safe strict ESM) |
| `AuditGoPkg(files)` | Parses generated `.go` files via `go/parser`, forbids `import "C"` (`CGO_ENABLED=0`), checks `NOSPLIT` and `VZEROUPPER` (`c5 f8 77` before `c3`) on `.s` kernels, and audits exported GoDoc comments (`gopkg-godoc` warning when incomplete) |

### 3.4 Byte-for-Byte Reproducibility & Real-Artifact Results

Verified in `attest/attest_test.go` (`GOWORK=off go test -race -v -count=1 ./attest`, **5/5 PASS** in `1.458s`) by compiling identical inputs inside two distinct `t.TempDir()` directories:

| Target / Artifact | Size | Identical SHA-256 Across Separate Temp Dirs | Hardening Audit |
|---|---:|---|---|
| `c23` `hello_cell` | `1,280 B` | `bfd95b19bd86f0f682382133fbc7d12eb59266baa60dddecbc90a6a9d9907d18` | `OK=true` (`ELF64`, `EM_X86_64`, `0` `DT_NEEDED`, no `PT_INTERP`, `PT_GNU_STACK=RW`) |
| `c23` `workspace_demo` | `2,176 B` | `01b85f7a91ee135ce5d21fc1a77941faced7ecb98ce9fb3569f2f8744222f3cf` | Reproducible static ELF |
| `gopkg` `gopkg_kernel` (8 emitted files) | `51,027 B` total | Exact match across `_amd64.go`, `_amd64.s`, `_generic.go`, `_mir_purego.go`, `_parity_test.go`, `_race_test.go`, `_types.go`, and `gopkgkernel.kdreceipt.json` (`6,160 B`, `5b563518b289da70d482ac1eabecf4fa7f6afe173975af658480e410b20a330b`) | `OK=true` (`0` `import "C"`, `exported_funcs=18`, `godoc_complete=true`, `missing_godoc_count=0`, `warnings=0`, `8` `NOSPLIT` kernels, `2` `YMM` kernels, `VZEROUPPER` OK) |
| `wasm32` `gosx_island` | `1,089 B` | `a8187af56b991707a216660f2d98fe543a3a222bfb2e2641793cfd1f300d9b8b` | Fails empty allowlist (`p9.open`, `p9.write`, `p9.clunk`); `OK=true` with exact allowlist (`memory=2..64` pages); pure `97 B` WASM passes `nil` allowlist |
| `js` (ESM) `gosx_island` | `231 B` | `e97f0352b2c964fcf85f81a11fa72f45b07fe4bac34f4937a4af89b9852ffd35` | `OK=true` (`0` `globalThis` reads, `0` unsafe DOM/eval sinks) |
| `js` (wasm-bridge) `gosx_island` | `10,876 B` | `beb2abc311accbb2b82b9a653c9e57b7570abf3c15f0a14862fc1c15c9cec579` | `OK=true` (`3` read-only host probes, `0` mutations) |

Sample attestation outputs: `SLSA=3,528 B`, `CycloneDX=4,369 B` (`7` dependencies), deterministic across reversed input slice ordering; 1-byte artifact tamper, malformed JSON, trailing JSON, wrong `predicateType`, and invalid SBOMs are all rejected.

---

## 4. Machine-Readable Diagnostic Catalog (`frontend/diag_catalog.go`)

Every compiler error code links directly to structured documentation, bad/good `.kd` examples, and concrete remediation steps:

```sh
kuda explain-error KD3001
kuda explain-error --all [--json]
```

Exported API in `package frontend`:

- `type DiagDoc struct { Code, Category, Severity, Title, Summary, BadExample, GoodExample, Remediation string }`
- `LookupDiag(code string) (DiagDoc, bool)` (case-insensitive, trims whitespace)
- `AllDiagDocs() []DiagDoc` (deterministically sorted by `Code`)
- `FormatDiagMarkdown(d DiagDoc) string`

`frontend/diag_catalog_test.go` enforces two permanent invariants:

1. **100% emitted-code coverage**: Dynamically scans `frontend/`, `pkg/`, `check/`, `emit/`, `kdm/`, and `lint/` non-test `.go` files for `"KD[0-9]{4}"` literals and asserts every code is documented (**`64 / 64`** covered — `100%`: `KD1000..KD1003`, `KD2001..KD2006`, `KD2010`, `KD2015`, `KD2020`, `KD2030`, `KD2040`, `KD2101`, `KD2201..KD2203`, `KD2301..KD2302`, `KD2501..KD2504`, `KD2601..KD2602`, `KD2701..KD2703`, `KD3001..KD3007`, `KD4200..KD4202`, `KD5001..KD5003`, `KD5010..KD5011`, `KD6000..KD6008`, `KD7001..KD7004`, `KD7010..KD7014`, `KD9000`).
2. **Valid remediations**: Every `.kd` `GoodExample` parses cleanly with `0` CST errors and `0` missing tokens under `grammar/kuda.bin`, and every `KD6xxx`/`KD7002`/`KD7013` `.kdm` `GoodExample` passes `kdm.Parse` + `kdm.Check` (+ `kdm.VerifyProgram` `Verified=true` on `KD6007`/`KD6008`) with `0` errors and `0` warnings (**`64 / 64`** PASS).

Also note: `BuildEvidence.{Platform, Toolchain}` records target platform/compiler properties in SLSA v1.0 and CycloneDX 1.5 outputs (`kuda doctor` probes `ftlc`, `zig`, `clang`, `gcc`), and `examples/fullstack_kdm/` + `examples/concurrent_pipeline.kd` showcase full-stack `.kdm` and concurrency/budget verification end-to-end. See [`MULTIPLATFORM_AND_CONCURRENCY.md`](MULTIPLATFORM_AND_CONCURRENCY.md).

---

## 4.1 Static Contract Discharger & `rfork` Attenuation Prover (`verify/contracts.go`)

Phase 7A adds formal contract and namespace-attenuation verification inside `verify/` (**`15 / 15` `-race` PASS** in `1.220s`):

- `CheckModuleContracts(mod, src)` / `CheckFuncContracts(fn, reqs, ensures)` classify `@requires`, `@ensures`, and `@invariant` obligations via interval + canonical difference-logic abstract interpretation into `PROVEN_STATIC` (eligible for zero-overhead guard elision), `COUNTEREXAMPLE` (concrete minimal input witness), or `RUNTIME_GUARD_REQUIRED`.
- `VerifyNamespaceAttenuation(mod)` proves monotonic Plan 9 capability attenuation across `rfork`, `mount`, `bind`, `plan9::*`/`fs::*`, and callees (rejecting path and mode escalations with exact witnesses).
- `EmitContractLean(rep)` exports genuine Lean 4 `.lean` theorems (`by omega`, `by exact h_d_nz`, `by decide`), CST-validated via standalone `gotreesitter/grammars/lean` (`0` errors).

---

## 5. Crash-Resistance Go Fuzz Suite

Native Go fuzz targets guard every untrusted parsing boundary against panics and crashes:

| Target | File | Exercised Pipeline | 3s Smoke Execs | Throughput | Corpus | Crashes |
|---|---|---|---:|---:|---:|---:|
| `FuzzParseCheckLowerFormat` | `frontend/fuzz_test.go` | `ParseFile`, `Check`, `Lower`, `Format`, `Explain` | `2,659` | `886/sec` | `15` | `0` |
| `FuzzParseManifest` | `pkg/fuzz_test.go` | `ParseManifest` (`kuda.toml`) | `309,377` | `103,094/sec` | `133` | `0` |

Run the fuzz smoke suite locally via `kuda run build.kd -- fuzz-smoke`, or directly:

```sh
GOWORK=off go test ./frontend -run='^$' -fuzz=FuzzParseCheckLowerFormat -fuzztime=3s
GOWORK=off go test ./pkg -run='^$' -fuzz=FuzzParseManifest -fuzztime=3s
```

Both packages pass `GOWORK=off CGO_ENABLED=0 go vet` and `GOWORK=off go test -race -count=1`. *(Note: the retired `dsl/arbiter` fuzz target was removed with that package in `v0.12.0` `#140`.)*

---

## 6. Governance & Repository Hygiene

Root repository standards complement the automated toolchain:

- `SECURITY.md` — private disclosure policy, Plan 9 capability threat model, Tier-1 vs Tier-2 cell isolation boundary, `ftlc --facts` invariants, SLSA/SBOM and Stage-2 == Stage-3 verification, and zero-CGo/zero-npm supply-chain stance.
- `CONTRIBUTING.md` — Go toolchain setup, `kuda doctor`, repository hygiene invariants (`KDxxxx`/`kd_` naming, zero root `gotreesitter/grammars` imports, zero host-specific paths), required vet/`-race`/fuzz gates, and PR checklist.
- `CHANGELOG.md` — Keep-a-Changelog release history (latest tag: `v0.12.0`).
- `build.kd` — pure KudaScript task runner (`kuda run build.kd -- <target>`: `build`, `install`, `release`, `check-policy`, `vet`, `test`, `test-race`, `doctor`, `bootstrap`, `fuzz-smoke`, `cell-run`, `clean`).
