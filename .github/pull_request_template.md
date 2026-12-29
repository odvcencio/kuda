## What changed and why

<!-- Lead with what a person who writes or runs Kuda can do now, or what no longer goes wrong. Then say why the change is needed. Two to five sentences, no file lists. Name the issue or pull request this closes or follows. -->

## Invariants and platforms

<!-- Name each invariant this touches: capability rows, memory safety, wire layouts, sealed builds, the grammar, pure Kuda. Name each OS and CPU whose output changes. Write "None: a build has the same bytes as before" when that is true. -->

## Testing

<!-- The exact commands you ran and what each printed: the status, and how many cases passed and failed. Include check_policy.kd, kuda fmt --check, kuda check and each suite that covers the change. -->

## Evidence

<!-- Numbers a reviewer can check that Testing does not already give: the fixed-point SHA-256 and size of the compiler, benchmark results and counters, sizes of built programs. Give the commit and the host they came from. Write "None" when there are none. -->

## Not verified

<!-- What you did not run or could not check, and why: a platform, a suite, a measurement. Write "Nothing" only when that is true. -->

## Known gaps

<!-- What this change leaves undone or refuses on purpose, and what a later change has to do. Do not repeat Not verified. Write "None" when there are none. -->

## Risk and compatibility

<!-- What could go wrong for programs that build today: a program that is now refused, output that differs, a default that moved. Say how to turn the change off or back it out. -->

## Where to look first

<!-- The one or two files or functions a reviewer should read first, and any choice you want a second opinion on. -->

## Checklist

<!-- Tick a line when it is true. A line about files this change does not touch is true. Leave a line open when the gate applies and you did not run it, and say why under Not verified. -->

- [ ] `kuda run scripts/check_policy.kd -- origin/main` prints `check_policy: PASS`
- [ ] `kuda fmt --check` passes on each `.kd` file this changes
- [ ] `kuda check` passes on each package this changes
- [ ] If this changes the compiler or its runtime: it rebuilds itself to a fixed point, and the SHA-256 is under Evidence
- [ ] Docs under `docs/`, the READMEs and `CHANGELOG.md` match the change
- [ ] The diff has no Go, Makefile or shell script, no built program or cache, and no host path
