# Check an unsatisfiability proof

Give the checker a Boolean formula in DIMACS CNF and pipe the solver's LRAT certificate to standard input. The checker accepts only after it derives the empty clause and reaches the end of the proof.

Run from the repository root on Linux with a current build of Kuda.

```sh
dist/kuda build --seal=strict --facts -o dist/lrat examples/lrat
dist/kuda verify-receipt --require-facts --require-rt dist/lrat
printf 'p cnf 2 4\n1 2 0\n1 -2 0\n-1 2 0\n-1 -2 0\n' > dist/four.cnf
printf '5 1 0 1 2 0\n6 0 5 3 4 0\n' | dist/lrat dist/four.cnf
```

The four clauses exclude all four assignments of the two variables. Step 5 assumes variable 1 is false. Clauses 1 and 2 then force opposite values for variable 2, so the checker can add the unit clause `1`. Step 6 uses that unit and clauses 3 and 4 to derive a contradiction. The program prints `VERIFIED UNSAT` and exits with status 0.

Try omitting a required hint. The checker rejects the proof even though the formula is still unsatisfiable.

```sh
printf '5 1 0 1 2 0\n6 0 5 3 0\n' | dist/lrat dist/four.cnf
```

Status 1 means rejection. Status 2 means a usage error, an I/O failure or exhausted tables. A supervisor should treat any other failure, including a timeout, as inconclusive. Keep control of the formula path and the time limit when grading submissions.

## Accepted inputs

- The formula starts with optional `c` comment lines and a `p cnf` header. The declared clause count must match. Each clause ends with zero. The input clauses have IDs starting at 1 in file order.
- The default proof format is [text LRAT](https://arxiv.org/abs/1612.02353). Positive hints select unit propagation steps. Negative hints name clauses containing the opposite of the first literal, in increasing ID order. The checker counts occurrences so it can reject a missing candidate. Deletions release both clause and literal storage.
- Use `dist/lrat --binary dist/four.cnf < proof.blrat` for [CaDiCaL's binary LRAT encoding](https://github.com/arminbiere/cadical/blob/master/src/lrattracer.cpp). Addition records start with `a` and an ID. Deletion records start with `d`. Numbers use base 128 with the sign in the low bit.
- This example accepts a strict subset. Each clause can mention a variable only once. Addition IDs must increase, references must be live, and each propagation chain must stop at its first conflict. The final step must derive the empty clause. There is no DRAT conversion or proof search.

The checker uses a 64 KiB read buffer and fixed tables for up to 1,048,575 variables, 262,144 live clauses and 4,194,304 live literals. IDs can reach 2⁶³ − 1. The length of a proof can exceed the size of the tables when it deletes clauses. Clauses use blocks of eight literals. Only the last partial block needs unused slots. The tables reserve about 50 MiB of address space independently of executable size. They do not impose a time limit.

## What the receipt covers

`--require-facts` checks the exact bytes of `dist/lrat.facts.json` against the executable. For a distributed build, [sign the seal and pin the publisher's public key](../../kudac/standalone/README.md#sign-and-verify-a-sealed-program). An unsigned digest alone cannot establish who built the checker.

The [propagation and candidate functions](check.kd) use `@realtime` and `@assert_fact` to check stack, allocation and system calls. `--require-rt` requires at least one verified function. The receipt gives no deadline for an entire proof. This is an experimental checker. Its implementation has not been formally proved correct.

## Replay a submission

Build a separate recorder because `--tape` adds runtime calls, skips the function assertions and cannot be combined with `--facts`. Choose a new tape path for each recording. A tape contains the inputs.

```sh
dist/kuda build --seal=strict --tape -o dist/lrat-replay examples/lrat
printf '5 1 0 1 2 0\n6 0 5 3 4 0\n' | KUDA_RECORD=dist/four.tape dist/lrat-replay dist/four.cnf
KUDA_REPLAY=dist/four.tape dist/lrat-replay
dist/kuda run scripts/test_lrat.kd -- "$PWD/dist/kuda"
```

The suite checks both native compilation paths, malformed text and binary records, storage reuse, and replay of acceptance and rejection after removing the original formula.

## Measure streaming input

Generate the binary proof once and time just the checker. Use the `four.cnf` from above.

```sh
dist/kuda run scripts/test_lrat.kd -- --emit-proof > dist/reuse.blrat
dist/kuda run scripts/test_lrat.kd -- --emit-rup > dist/units.blrat
wc -c dist/reuse.blrat dist/units.blrat
/usr/bin/time -f '%e s, %M KiB peak RSS' dist/lrat --binary dist/four.cnf < dist/reuse.blrat
/usr/bin/time -f '%e s, %M KiB peak RSS' dist/lrat --binary dist/four.cnf < dist/units.blrat
```

Each proof adds and deletes 262,145 clauses before the final two steps. The 7,061,443-byte stream uses 16-literal clauses. No live clause contains the opposite of a temporary clause's pivot. The 3,653,558-byte stream uses unit clauses and requires two propagation hints for each addition. Both keep few clauses live. Solver proofs with long propagation chains or many live clauses can have very different costs.
