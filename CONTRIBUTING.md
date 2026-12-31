# Contributing to parliament

Thanks for helping. Start with [the concepts](docs/concepts.md) and [getting started](docs/guides/getting-started.md), and then
read the comment of the package that you want to change. [How it works, and why this way](docs/implementation-notes.md) says what
the mechanisms that you are most likely to trip on guarantee. This page says what a change needs to be merged.

You need Go 1.27, `make`, a C compiler and a unix system: Linux, macOS or a BSD.

## Keep real data out

Captures of real machines hold names, addresses, serials and secrets. Don't put any into the code, the tests or the docs,
and don't attach it to an issue or a pull request. If you have to speak of a value, say where it is, what kind it is and its
length, and never the value.

## What parliament expects of a change

A pull request is complete: it includes the tests for what it changes, and CI passes. How you write them is up to you.
[`CLAUDE.md`](CLAUDE.md) says what we ask of AI coding agents; take what helps. A few things have to be kept:

- **One owner for each fact.** Parliament has what lies between enclosures: feeds, loops, cables, places and time. What is
  inside one is [tyto](https://github.com/sineferro/tyto)'s, and what cables are worth as a network is
  [flightpath](https://github.com/sineferro/flightpath)'s. A change to one of those goes there.
- **Machines and sites differ in data, not code.** Don't branch on a product, a site or the model of a rack.
- **What is not known.** What a real rack does and nobody has shown is reported as a stand-in, and never presented as known.
- **Layers.** `layers_test.go` holds what each package may import, and a package that has no place there fails. Give a new one its
  place first. [Architecture](docs/architecture.md#layers) says what each layer is for.
- **Time.** Code never reads the wall clock or uses `math/rand`. Time comes through an interface, so that tests drive it,
  and tests wait on events, never on time.
- **Errors** use fixed words, are matched with `errors.Is`, and never quote what a node answered.
- **Form.** Plain ASCII, lines of at most 130 columns, and every `.go` file starts with `// SPDX-License-Identifier:
  BSD-3-Clause`. `make reference` writes the references that are made from the code.
- **Limits.** Whatever a node or a client sends is read under a limit, which has its line in [bounds](docs/bounds.md).
- **Modules.** A release links only those in `scripts/release-modules.txt`. A new one needs a reason, and its line there.

## Checks

```
make check          # all that CI runs but what needs real nodes or images, which it names at its end
make real           # the tests with real nodes: PARLIAMENT_TYTO and PARLIAMENT_ROOST name a tyto and its test roost
```

CI also builds the images of [a lab](docs/guides/lab.md) and starts one, which `make images` does with docker or nerdctl.
[Development](docs/development.md) has the rest, and `make help` lists all targets.

## Commits and pull requests

- Commit messages say what changed and why.
- Keep the repository self-contained: code, comments, docs and commit messages explain themselves rather than pointing at an
  outside document, ticket or planning note.
