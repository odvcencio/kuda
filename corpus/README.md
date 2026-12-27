# Multi-Language `gotreesitter` Comparison Corpus

Head-to-head CST parity and pure in-memory parse throughput benchmark comparing
Go `github.com/odvcencio/gotreesitter` (`v1.0.0-rc.4`) against pure-Kuda
`kudac/gtsv3.kd` (compiled via `ftlc -std=gnu23 -O3 -Wall -Wextra -Werror --facts`).

Every grammar is imported directly from its individual leaf subpackage
(`gotreesitter/grammars/{json,ini,dot,csv}`) — never from the root
`gotreesitter/grammars` catalog.

## Measured Results (non-race, 100 iterations/file, disk I/O and printing excluded)

- Pure-Kuda binary: **`49,536 B`** static ELF (`allocates: null`, zero ambient syscalls across `gtsv3_*` / `scan_dfa` / `reduce_glr0`).
- Verification: `GOWORK=off go test -v -count=1 ./corpus` (`0.354s`) and `GOWORK=off go test -race -count=1 ./corpus` (`5.500s`).

| Language | Files | Bytes | Parity | Go `MB/s` | Kuda `MB/s` | Go `files/s` | Kuda `files/s` | Speedup |
| --- | ---: | ---: | :---: | ---: | ---: | ---: | ---: | ---: |
| `json` | 12 | 3,021 | **12/12** | 19.43 | 30.09 | 80,943 | 125,339 | **1.55x** |
| `ini` | 12 | 1,763 | **12/12** | 19.00 | 43.64 | 135,638 | 311,467 | **2.30x** |
| `dot` | 12 | 1,545 | **12/12** | 13.79 | 23.72 | 112,318 | 193,152 | **1.72x** |
| `csv` | 12 | 1,510 | **12/12** | 12.47 | 22.96 | 103,932 | 191,326 | **1.84x** |
| `kuda` (`examples/*.kd`) | 12 | 32,305 | **12/12** | 40.49 | 38.58 | 15,772 | 15,026 | **0.95x** |

Total: **60/60 files** (48 non-Kuda + 12 Kuda) across **5 languages** with exact
visible-node count, named-node count, symbol-name, byte-span, and FNV-64a digest parity.

## Scope & Observed Grammar Limits

- `regex` (`multi=27`) and `go` (`multi=86`) returned `OK=false ERR=1` on `gtsv3.kd` because `gtsv3.kd` is a single-stack `GLR=0` table engine without GLR stack splitting.
- `dockerfile`, `toml`, and `sql` carry external scanners (`ExternalScanner != nil`).
- `c` (`360 * 2015 = 725,400`) exceeds `GTSV3_FLAT_CAP` (`524,288`), and `sql` (`513 * 19852 = 10,184,076`) exceeds `GTSV3_MAX_SYMS`/`GTSV3_MAX_STATES`/`GTSV3_FLAT_CAP`.
- For `kuda`, semicolon insertion runs before timing on both sides (`frontend.InsertSemicolons` for Go, `asi_normalize` for Kuda).

## Reproduce

```bash
GOWORK=off CGO_ENABLED=0 go vet ./corpus
GOWORK=off go test -v -count=1 -timeout 180s ./corpus
GOWORK=off go test -race -count=1 -timeout 180s ./corpus
```
