---
name: dev-workflow
description: Use when changing parliament's Go code, its tests, its generated references, or how it uses tyto or flightpath.
---

# Make a change in parliament

`CLAUDE.md` holds the rules and the checks. This is the order to work in, and where a change reaches.

## Work in this order

1. Read the package comment of the package you change, and its place in `docs/architecture.md`.
2. Write the tests and see each fail on an assertion, not on the build.
3. Implement until they pass.
4. Run `make reference` if the change moves what it writes. Read the difference.
5. Run the checks of `CLAUDE.md` on the changed packages and on those that import them.

## Where a change reaches

- A new package or import: the table in `layers_test.go` first.
- An option of a command: `internal/command`, the table of options in `docs/guides/operator.md`, then `make reference`.
- A call of the operator API, an event or a word in `why`: the table of calls in `api/calls.go`, `docs/guides/operator.md` and
  `docs/reference/contract.md`, then `make reference`. flightpath by itself has the same API, and `api` has a test that compares
  the two documents: say in the report what flightpath has to change.
- A key of a site file: `site`, its writer in `site/write.go`, and its row in `docs/reference/site-file.md`.
- A key of a scenario: `scenario/scenario.go` and `docs/guides/scenarios.md`.
- A key of a lab file: `lab/file.go`, the templates, the examples in `examples/lab` and `docs/guides/lab.md`. A text of the user's
  goes through `internal/plain`.
- What parliament relies on of a node: `nodeapi/nodetest` first, then `nodeapi/fake`. Run `make real`.
- A limit: `docs/bounds.md`. What is assumed of a real rack: `docs/stand-ins.md`.
- The version of tyto: `TYTO` in `images/Dockerfile`, the matrix in `.github/workflows/unit.yml`, whose first is the oldest that
  is taken, and the pages. `TestOneTyto` finds each that was left.
- A dependency: `scripts/release-modules.txt`.

## With flightpath

`go.mod` names a release of flightpath. For a change to both, `docs/development.md` says how to take it from a clone beside
parliament's. That `replace` is not committed.

## Traps

- `go test ./...` skips the tests with real nodes and says nothing of it. `go test -v` gives the reason of each.
- Tests in `internal/command` and its `e2e` run at the root of the repository, so they name files from there.
- Keep `TMPDIR` short: some tests open unix sockets under it.
- Advance a driven clock only once the code under test waits on it.
