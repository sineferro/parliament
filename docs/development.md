# Development

How parliament is laid out and tested, for someone who wants to change it. [Architecture](architecture.md) has the layers. The
rules a change must meet are in [CONTRIBUTING.md](../CONTRIBUTING.md); [CLAUDE.md](../CLAUDE.md) holds the full check list.

## What you need

Go 1.27, `make` and a unix system, and a C compiler for the race run and so for `make check`.

`go.mod` names a release of [flightpath](https://github.com/sineferro/flightpath). To change both at once, clone flightpath beside
parliament and have `go mod edit -replace github.com/sineferro/flightpath=../flightpath` take it from there. The images follow
that, and a release refuses it.

## Packages

`go list -f '{{.ImportPath}}: {{.Doc}}' ./...` prints every package with its purpose. The ones to meet first:

- `site`, `facts`: what the file says, and what is so now.
- `fleet`: the processes of the nodes. The client of a node is tyto's, `nodeapi`.
- `reconcile`, with `timing` and `snapshot`: how the nodes are kept as the facts are. The comment of `reconcile` names the files.
- `api`: the operator API, whose calls are the table in `api/calls.go`.
- `graph`: the questions in GraphQL that the API answers.
- `internal/serve`: how all of these are put together for one site.
- `internal/command`: the command line.

## Make targets

`make help` lists them. `make build` writes `./parliament`, `make test` runs every test, and `make check` all that CI does
but what needs real nodes or images, which it names at its end. It runs every test again, and `make check -j2` runs two parts at a
time. `make cross` builds and vets each package for each unix.

## Tests with real nodes

They need `PARLIAMENT_TYTO` to name a tyto program and `PARLIAMENT_ROOST` its test roost, `testing/roost` in its source, both by
whole paths. Without them these tests are skipped, which `make test` and `make check` say at their end, and with one of the two
alone they fail. `make real` runs all tests with them, one package at a time, and `make real-contract` those of the contract
alone:

```sh
git clone --depth 1 --branch v0.18.0 https://github.com/sineferro/tyto ../tyto
go build -C ../tyto -o ../bin/tyto .
make real PARLIAMENT_TYTO="$(realpath ../bin/tyto)" PARLIAMENT_ROOST="$(realpath ../tyto/testing/roost)"
```

`make real-beside`, with the same two, runs the tests with a real flightpath and a real updraft beside the site, as
`TestBothSimulatorsBeside`, and `TestBothSimulatorsBesideParts` for a site whose parts are programs too. It builds both programs
from the modules that `go.mod` names. For others, give their paths as `PARLIAMENT_FLIGHTPATH` and `PARLIAMENT_UPDRAFT` to
`go test`. Without them these tests are skipped, by `make real` too.

Most of them are in `internal/command/e2e`, and need Linux. They start the test binary itself as parliament, so that what is
signalled and killed is the real thing. `TestDriven` in `internal/serve` has the twelve tests of [the
contract](reference/contract.md), on fake nodes and on real ones.

A run of which every step is to hold may have a node that was late, on a busy machine. Such a run is made once more, and fails
the test if that one is late too.

`fleet/tyto_test.go`, `timing/tyto_test.go` and `reconcile/tyto_test.go` hold what one package relies on.
`internal/realnode/platforms_test.go` holds the tyto at hand, and the platforms of the example rack, to what tyto's client expects
of a node.

`make images` builds [the images of a lab](guides/lab.md) and starts a lab for each kind of [network](guides/lab.md#the-network).
In each a machine sends to what it is to reach and to what it is not, and the lab's rules have to let through just the first. It
needs docker, or nerdctl by `CLI=nerdctl`, the network `10.79.0.0/24` to be free, and the internet. No other test holds the rules
to what they do: those of `lab` compare their text.

## Time in tests

No logic reads the wall clock: the linter refuses it. A test passes a clock that it drives. Before it advances the clock, it waits
until the code under test has armed its timer; advancing first is the classic flake.

## Generated files

A test compares each with the code. Regenerate only what a change moves, and read the difference.

| What | By |
|---|---|
| `docs/reference/cli.md`, `docs/reference/exit-codes.md` | `make reference`, held by `TestReferenceIsWritten` in `internal/command` |
| `docs/reference/operator-api.json`, `docs/reference/inventory.schema.json` | `make reference`, held by the test of the same name in `api` |
| `docs/reference/schema.graphql` | `make reference`, held by `TestSchemaIsWritten` in `api` |

These pages are written by hand and held to the code:

| Page | Test |
|---|---|
| [The site file](reference/site-file.md) | `TestDocHasTheReadersKeys` in `site` |
| [Scenarios](guides/scenarios.md) | `TestDocHasTheReadersKeys` in `scenario` |
| [The contract](reference/contract.md) | `TestContractNamesItsTests` in `internal/serve` |
| [Making a site](guides/making-a-site.md) | `TestMakingASite` in `internal/command/e2e` runs its commands |
| [The fabric report](guides/fabric-report.md) | `TestExamples` in `network` |
| Every page | `docs_test.go`: links lead somewhere, and files, tests, targets, commands and constants that a page names are there |

## Saved files

A snapshot and the file `kept` of a run directory stay readable over releases. Each kind has a version of its own, a number in its
first line. What may change under it:

- **A new member** leaves the version as it is. A file without it is read as if it had nothing there, so that has to mean what was
  so before. An older release says `other-version` of a file that has it.
- **A new word** in a member that has fixed ones, as a new doubt, leaves the version as it is too, and an older release says the
  same of a file that has it.
- **Anything else**, as another name, form or meaning of a member, needs the next number, and code that still reads the last one.
- **The part of a node** is as its tyto wrote it, and parliament never looks into it. Each node is asked whether it would take its
  part before one is changed.
- **The digest of the site** is in both, of its JSON in the form of RFC 8785. It has no part of what a run does not go by, which
  `asWritten` leaves out. A new member of `site.Site` has to be zero for a file that does not say it, or every
  saved file is of another site. A member that is renamed needs a tag with its old name.

`testdata/saved` in `snapshot` has a directory for each form that there was, with a site and both files as they were written.
`TestSavedFiles` reads all of them, and holds the last to have something in every member. When it fails after a change that is
meant, add a directory, and never change one that a release had:

```sh
cp -r snapshot/testdata/saved/02 snapshot/testdata/saved/03
rm snapshot/testdata/saved/03/snapshot snapshot/testdata/saved/03/kept   # and add to site.yaml what is new in a site
go test ./snapshot -run '^TestSavedFiles$' -update                       # writes the files that are missing
```

What the files hold is in `everything`, beside the test. Give a new member a value there first.

## Fuzz targets

Parsers and guards have native fuzz targets, seeded from their table cases. The seeds run as ordinary tests, and `make fuzz` runs
each target for `FUZZTIME`.

## CI and releases

`ci.yml` runs on every pull request, on every push to `main` and by hand. Its last job, `ci`, passes only if every other did, and
is the one that branch protection requires. The name of each other begins with its group: `lint` runs no program of the project,
`unit` has the Go tests, and `functional` runs what is built:

- `lint`: `make lint test-image-names cross`
- `unit`: `make race`, which has every test
- `functional / release (amd64)`: `make images`, and the action
- `functional / e2e, release (arm64)`: the programs of a release, the tests with real nodes (`make real real-contract`), and the
  action with its test

`action.yml` is [an action for the workflows of others](guides/github-action.md). It is a composite one: `scripts/action.sh`
makes parliament's files and the outputs, and
[run-release](https://github.com/sineferro/libhootl/blob/main/docs/guides/run-release.md) of libhootl fetches the release that
the action is taken at, with the tyto that `images/Dockerfile` names, runs it and ends it. `action.yml` names that by the commit
of a release of libhootl, which need not be the one in `go.mod`. `make test-action` plays GitHub's runner for it, and releases
of its own, and fails if that commit is of no release. It needs Linux, node, curl, jq, and a tyto as `PARLIAMENT_TYTO`, and
`LIBHOOTL=DIR` has it take a work tree of libhootl. `ci.yml` uses it on GitHub too, on amd64 and arm64, with this commit's
parliament as its `program`, and `.github/actions/nothing-left` fails that job if the action leaves anything.

A release starts with a pushed tag, `vX.Y.Z`. `release.yml` runs no test again. It refuses a commit that is not on `main`, that
has not passed `ci` there, or whose `go.mod` replaces a module, and a tag that was moved or whose release is published. It puts
the programs, an SBOM for each, the licences and the checksums on a draft release, which is then published by hand. The SBOMs
are made by a program of others, after the programs are handed on and in a job that can write nothing, and the draft takes only
programs with the checksums of the job that built them. It builds both images and gathers their sources too and pushes nothing,
so that what can fail in that fails before there is a draft. A run that failed can be run again: it replaces the draft that it
left. Do not move a tag after that either: the draft is of the commit that the tag was at. A tag such as `vX.Y.Z-rc.1` rehearses
it on a draft that is marked as a pre-release. Publish that draft too to rehearse the images.

When the release is published, `container.yml` builds the images `parliament` and `parliament-relay` from the tag and the
release's own program, checks them, and pushes them to `ghcr.io/sineferro` under the release's tag, and before each the source of
what is in it, under the same tag with `-source` after it. `scripts/release-image.sh` does that. The workflow then attests each
image, which GitHub keeps, and puts `latest` on the digests of both if GitHub calls that release the latest: so not for a
pre-release, nor for a repair of an older line, which is published with "Set as the latest release" cleared. The sources get no
`latest`. A release's image is pushed once. Run the workflow by hand, on `main`, for a release that has none, or whose run failed:
an image that is there is left as it is, and only what is missing is done. `scripts/image-names.sh` decides that, and
`scripts/test-image-names.sh`, which runs with the lint, tries it. Nothing else pushes an image, and nothing of ours relies on
`latest`: the files that `parliament lab` writes name a release.

After a release is published, pull both images without a login. No workflow does it, and GitHub may make a new package private
beside a public repository.

`make dist` builds the same programs into `local/dist`. `go tool release check`, a tool of
[libhootl](https://github.com/sineferro/libhootl/blob/main/docs/guides/release.md), checks each: that it links exactly the modules
of `scripts/release-modules.txt`, and says its version. A new module gets its line there, and one that is gone loses it.
`scripts/version.sh`, which gives the version, runs a script of libhootl. Both are of the version that `go.mod` names.
