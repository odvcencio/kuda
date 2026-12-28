# CLAUDE.md — Hard Rule: No New Go Code

**STOP — read [`AGENTS.md`](AGENTS.md) before making any change in `odvcencio/kuda`.**

1. **Zero new `.go` files** anywhere in this repository (no new Go packages, CLI subcommands, MCP tools, or `*_test.go` files).
2. **Zero net Go line growth** (`go_added <= go_deleted`). The Stage-0 Go compiler is frozen in maintenance/retirement mode while pure-Kuda `kudac/` absorbs capabilities.
3. **All new features MUST be written in pure Kuda**:
   - Compiler, CLI, merge/diff/doc/test/lint tooling → `kudac/*.kd`
   - Core standard library → `stdlib/*.kd`
   - Application modules → `x/*.kd`
   - Tests for new pure-Kuda tooling → pure `.kd` / shell scripts under `scripts/*.sh`
4. **Only allowed edits to existing `.go` files**: deleting Go code as `kudac` absorbs subsystems, 0-net-line release version bumps, adding a `.kd` unit name to the existing slice in `kudac/driver.go` (0 net Go lines), or security/bootstrap-blocking Stage-0 fixes explicitly approved by the repository owner.
5. **Run before every PR**:
   ```sh
   bash scripts/check_no_new_go.sh origin/main
   ```
