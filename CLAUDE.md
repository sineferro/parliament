# parliament

Parliament runs many [tyto](https://github.com/sineferro/tyto) nodes as one site and holds the facts that they share. Module
`github.com/sineferro/parliament`, Go 1.27, unix only (Linux, macOS, the BSDs). Windows is out of scope and settled: no Windows
code paths, shims, CI, install notes or review findings.

Read `docs/concepts.md` first, then `docs/architecture.md` and the package comment of the package you are changing.
`CONTRIBUTING.md` is the human version of the rules below. Rules for this machine alone, if any, are in `CLAUDE.local.md`
(git-ignored); read it too when it exists.

## What must hold

- **One fact has one owner.** Parliament owns what lies between enclosures; what is inside one is its node's, and parliament reads
  it. What cables are worth as a network is flightpath's.
- **Data in, behaviour out.** The code knows places, feeds, buses, loops and links. A product, a site or a rack model is data,
  never code.
- **Parliament never does a tool's job**: it carries out no power-on sequence and shuts nothing down.
- **It never corrects a BMC's clock.** It shows how far the clock is off.
- **What a real rack does and nobody has shown** is reported as a stand-in, never presented as known.
- **Layers.** Imports go down only, and `layers_test.go` holds them to it. A new package gets its place there first.
  `docs/architecture.md` says what each layer is for.
- **flightpath** never imports one of parliament's packages. The table in `layers_test.go` has which of them may import it.
- **The operator API is one with flightpath's** where both have a call. `docs/reference/contract.md` has where they differ, and a
  test holds the two documents together.

## Data

- Raw captures, and data of real units and sites, never enter this repository, its issues or its tests. Describe a value by where
  it is, its kind and its length.
- A token or a login never goes into an error or a log, nor to another than it is for.
- Agents push or change a remote only when the user asks.

## Verify by exit code

Judge every check by its exit code under `set -euo pipefail`. Never grep output for "PASS" or "ok".

```
make lint spdx                               # gofmt, go vet and golangci-lint are in lint
go test $PKGS                                # each changed package and those that import it
go test -race $PKGS                          # where the change touches concurrency
```

- `make check` is all that CI runs but what needs real nodes or images, which it names at its end: before a merge.
- `make real` runs the tests on real nodes: after a change of the tyto in `go.mod`, `fleet`, `timing`, `reconcile`, `snapshot` or
  `internal/serve`. `docs/development.md` says what it needs. A test that was skipped has shown nothing, so say so.
- Fuzz only the targets whose code changed: `go test -run '^$' -fuzz '^FuzzX$' <pkg>`.
- A flaky test is a bug. Fix it, and prove the fix with `-count=500` on that test alone (`-run`).
- Report exit codes, not "green". Whoever merges reruns the checks.

## Code standards

- Tight code: no slop, no API without a caller, no knob nothing sets.
- Standard library first, then the de facto library for the job: Cobra, huma, `log/slog`, `go.yaml.in/yaml/v3`. A new module gets
  its line in `scripts/release-modules.txt`.
- No wall clock and no `math/rand` in logic: time comes through libhootl's `clock` package, so that tests drive it.
- A node or a BMC may hang, or answer without end or with nonsense: every read has a limit, and `docs/bounds.md` lists each.
- Errors use fixed words, are matched with `errors.Is`, and never quote what a node answered.
- Comments are rare and say why, never how. Doc comments state the contract of an exported item.
- Plain ASCII in code, comments and docs unless the character is test data. Lines at most 130 columns (tab width 4). Every `.go`
  file starts with `// SPDX-License-Identifier: BSD-3-Clause`.
- Take facts from the sources of others, and no code, nor code generated from their definitions: parliament's own code is under
  BSD-3-Clause alone. What needs such code belongs in flightpath, which is under Apache-2.0.
- Exit codes are those of tyto: 0 to 5 mean the same in every command, and a command's own begin at 10. Each is in the command's
  help.
- The root holds `main.go` and the tests of the whole tree, and no other Go file.

## Test standards

- Tests first: write the cases, see them fail, then implement.
- Every behaviour has a test that fails when it breaks. No near-duplicates, and none that passes on a stub's zero values.
- The tests of `x.go` are in `x_test.go`, or `x_<aspect>_test.go`. Tests that start the whole program are in
  `internal/command/e2e`.
- Wait on events, never on time.
- Parsers and guards have native fuzz targets seeded from their table cases.

## Commits

- The repository is self-contained. Code, comments, docs, file names and commit messages never cite outside documents, decision
  numbers, planning phases or PR numbers. Write the reason itself.
- Stage explicit paths. Never `git add -A`, `git add .` or `commit -a`.
- One change per commit, its message saying what changed and why.

## Working with agents

- Of several agents at once each works in a clone of its own. Each stops only the processes that it started, by PID.
- Brief an agent fully: it knows only its prompt. Give it these rules, the scratch directory, the packages it owns and the checks
  it must pass.
- Never trust an agent's "green": rerun its checks by exit code.
- Depth scales with the change: a doc tweak needs only the checks; contained logic needs tests first and one review; a parser and
  concurrency get tests first, fuzz targets and an adversarial review.
