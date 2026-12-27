# Parser parity and throughput

Go gotreesitter and the pure Kuda parser matched on **96 of 96 files**
across eight languages (46,502 source bytes). The corpus includes 12 files
per language. Seven grammars come from individual leaf packages in
gotreesitter `v1.0.0-rc.4`. Kuda uses the project grammar and `examples/*.kd`.

Run the comparison from the repository root with `ftlc` on your path.

```sh
GOWORK=off CGO_ENABLED=0 go vet ./corpus
GOWORK=off go test -v -count=1 -timeout 180s ./corpus
GOWORK=off go test -race -v -count=1 -timeout 300s ./corpus
```

## What the test compares

`TestMultiLanguageGotreesitterComparisonCorpus` checks every visible concrete
syntax tree node in preorder, including punctuation. Both parsers must agree
on depth, symbol ID, start byte and end byte. The test also compares visible
and named node counts and the FNV-64a digest of nested named nodes, symbol
names and byte spans. Both parsers must report zero errors.

The 51,136-byte corpus driver passed the `ftlc` heap checks
(`allocates: null`). Four parser functions passed the ambient syscall check.
The driver reads files, times parsing and prints results outside the parser.

## Measurements

Each run used Go 1.26.11 and `ftlc` 0.4.23 at `-O3` on Linux amd64
(Intel Core Ultra 9 285). Each parser warmed up once per file, then parsed it
100 times in memory. The timings exclude file reads, Kuda semicolon
insertion, trace output and comparison. Go releases each tree in the timed
loop. Kuda computes the named-node digest during parsing. Rates use original
file sizes and 1 MiB = 1,048,576 bytes. Each table shows one run.

### Standard Go build

| Language | Files | Bytes | Parity | Go MiB/s | Kuda MiB/s | Go files/s | Kuda files/s | Go time / Kuda time |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| json | 12 | 3021 | 12/12 | 22.98 | 29.70 | 95733 | 123720 | 1.29x |
| ini | 12 | 1763 | 12/12 | 22.29 | 44.33 | 159058 | 316421 | 1.99x |
| dot | 12 | 1545 | 12/12 | 17.78 | 19.16 | 144841 | 156021 | 1.08x |
| csv | 12 | 1510 | 12/12 | 15.61 | 23.77 | 130059 | 198074 | 1.52x |
| json5 | 12 | 1827 | 12/12 | 28.01 | 52.23 | 192908 | 359737 | 1.86x |
| graphql | 12 | 2019 | 12/12 | 26.07 | 34.36 | 162505 | 214132 | 1.32x |
| c | 12 | 2512 | 12/12 | 21.06 | 18.98 | 105500 | 95056 | 0.90x |
| kuda | 12 | 32305 | 12/12 | 57.22 | 33.96 | 22288 | 13227 | 0.59x |

### Go race detector enabled

Only Go has race instrumentation. The time ratios below include that cost.

| Language | Files | Bytes | Parity | Go MiB/s | Kuda MiB/s | Go files/s | Kuda files/s | Go time / Kuda time |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| json | 12 | 3021 | 12/12 | 0.60 | 25.73 | 2487 | 107164 | 43.08x |
| ini | 12 | 1763 | 12/12 | 0.68 | 21.17 | 4824 | 151094 | 31.32x |
| dot | 12 | 1545 | 12/12 | 0.41 | 16.39 | 3330 | 133496 | 40.08x |
| csv | 12 | 1510 | 12/12 | 0.37 | 20.18 | 3116 | 168190 | 53.98x |
| json5 | 12 | 1827 | 12/12 | 0.80 | 43.42 | 5536 | 299029 | 54.02x |
| graphql | 12 | 2019 | 12/12 | 0.56 | 28.16 | 3467 | 175483 | 50.61x |
| c | 12 | 2512 | 12/12 | 0.32 | 17.54 | 1595 | 87884 | 55.11x |
| kuda | 12 | 32305 | 12/12 | 1.56 | 26.38 | 607 | 10274 | 16.93x |

## Zero-copy tables and grammar limits

`kudac/gtsv3.kd` reads dense rows and compressed symbol groups directly
from the caller's blob. Keep the blob unchanged while parsing. Removing
`g_flat_tbl` reduced the corpus driver's zero-filled writable memory
(`.bss`) from **6,458,176 to 5,409,600 bytes**, saving **1,048,576 bytes**.
The measurement subtracts file size from memory size for the writable
ELF load segment in `readelf -Wl`. Both builds used the same driver with
the lookup call adjusted for the old signature at `f9a9f49`.

- C has 360 table symbols and 2,015 states, or 725,400 logical cells.
  The 1,088,734-byte blob includes three additional alias names and their
  metadata. `gtsv3_load` returned `0` on this blob. The old parser returned
  `-6` because it capped the expanded table at 524,288 cells. The driver
  now reads blobs into a 4 MiB arena. The parser still limits grammars to
  512 table symbols and 2,048 states.
- The parser uses one stack. A multi-action entry contains more than one
  possible parser action. JSON5 has 2 such entries and GraphQL has 42.
  All are reduce/shift repetition pairs that the parser resolves by
  reducing. C has **491** multi-action entries, including 327 repetition
  pairs and 164 others. A separate instrumented parse of the 12 C files
  encountered 29 repetition pairs and 11 other multi-action choices.
  These fixtures matched even with those choices. Other C inputs may
  require stack splitting.
- None of the eight grammars needs an external scanner. Grammars with
  external scanners, such as TOML and SQL, remain outside this comparison.
