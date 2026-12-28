# CLAUDE.md — Hard Rule: Pure Kuda Everywhere

**STOP — read [`AGENTS.md`](AGENTS.md) before making any change in `odvcencio/kuda`.**

1. **Zero new `.go` files** anywhere in this repository (no new Go packages, CLI subcommands, MCP tools, or `*_test.go` files).
2. **Zero net Go line growth** (`go_added <= go_deleted`). The Stage-0 Go compiler is frozen in maintenance/retirement mode while pure-Kuda `kudac/` absorbs capabilities.
3. **Zero `Makefile`s and zero `*.sh` scripts** anywhere in this repository. All task runners, policy checks, bootstrap drivers, release packagers, and verification scripts MUST be written in KudaScript (`.kd`).
4. **All new features MUST be written in pure Kuda**:
   - Compiler, CLI, merge/diff/doc/test/lint tooling → `kudac/*.kd`
   - Core standard library → `stdlib/*.kd`
   - Application modules → `x/*.kd`
   - Automation & verification scripts → `build.kd`, `scripts/*.kd`
5. **Only allowed edits to existing `.go` files**: deleting Go code as `kudac` absorbs subsystems, 0-net-line release version bumps, adding a `.kd` unit name to the existing slice in `kudac/driver.go` (0 net Go lines), or security/bootstrap-blocking Stage-0 fixes explicitly approved by the repository owner.
6. **Run before every PR**:
   ```sh
   kuda run scripts/check_policy.kd -- origin/main
   ```
