# Parser corpus

This folder holds 12 parser inputs each for CSV, DOT, GraphQL, INI, JSON and JSON5 in `corpus/testdata/`. The [12 C samples](https://github.com/odvcencio/kuda/tree/bootstrap-go-archive/corpus/testdata/c) are available at the Git tag `bootstrap-go-archive` with the original comparison test.

**No test in this repository reads these files today.** They were the input of a test that compared the parser written in Kuda, `kudac/gtsv3.kd`, with the Go library gotreesitter. That test was written in Go. It left the repository with the Go-based compiler and is at the Git tag `bootstrap-go-archive`.

You can still use the files as input for a parser of your own. `kudac/gtsv3.kd` reads parser tables with up to 512 symbols and 2,048 states.

## What the comparison found

This is a record. It was measured with the Go-based compiler, on Linux/amd64 with an Intel Core Ultra 9 285, Go 1.26.11, `ftlc` 0.4.23 at `-O3` and gotreesitter `v1.0.0-rc.4`.

Both parsers gave the same syntax tree for all 96 files, 46,502 bytes in total. The eighth language was Kuda, with 12 files from `examples/`. "The same" means the same depth, symbol, start byte and end byte for each visible node, and no errors.

Each parser read a file once to warm up and then parsed it 100 times in memory. The time does not include reading the file. 1 MiB is 1,048,576 bytes. Each row is one run.

| Language | Bytes | Go, MiB/s | Kuda, MiB/s | Go time / Kuda time |
| --- | ---: | ---: | ---: | ---: |
| JSON | 3,021 | 22.98 | 29.70 | 1.29 |
| INI | 1,763 | 22.29 | 44.33 | 1.99 |
| DOT | 1,545 | 17.78 | 19.16 | 1.08 |
| CSV | 1,510 | 15.61 | 23.77 | 1.52 |
| JSON5 | 1,827 | 28.01 | 52.23 | 1.86 |
| GraphQL | 2,019 | 26.07 | 34.36 | 1.32 |
| C | 2,512 | 21.06 | 18.98 | 0.90 |
| Kuda | 32,305 | 57.22 | 33.96 | 0.59 |

A second run used Go's race detector, which slows only the Go side. The Kuda parser was then 17 to 55 times as fast.

## Limits that the corpus showed

- The Kuda parser follows one path and never splits its stack. Across these tables it had to choose between actions in 2 entries for JSON5, 42 for GraphQL and 491 for C. The 12 archived C files parsed correctly with those choices. Other C files may not.
- None of these grammars needs an external scanner. Languages that need one, such as TOML and SQL, are not in the corpus.
