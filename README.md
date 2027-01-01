# Parliament

<img src="docs/parliament.svg" alt="" width="150" align="right">

[![ci][ci badge]][ci] [![release][release badge]][releases]

[ci badge]: https://github.com/sineferro/parliament/actions/workflows/ci.yml/badge.svg?branch=main
[ci]: https://github.com/sineferro/parliament/actions/workflows/ci.yml?query=branch%3Amain
[release badge]: https://img.shields.io/github/v/release/sineferro/parliament
[releases]: https://github.com/sineferro/parliament/releases

Parliament runs many [tyto](https://github.com/sineferro/tyto) nodes as one site, and holds what no single one of them owns: what
feeds what, what cools what, which port is cabled to which, where each thing sits, and what time it is.

tyto simulates one enclosure and its BMC (baseboard management controller, the small computer by which a server is managed over
the network), such as a server, a tray or a switch. It also simulates a power shelf, but with a BMC like that of a server: one of
a shelf's own is planned. Parliament starts or attaches to those nodes and makes the shared facts true in each of them, through
each node's operator API. A tool under test talks to the nodes directly, never through parliament.

This is early work: every format may change from one release to the next, but later releases read the snapshots and run
directories of earlier ones. It needs tyto v0.18.0 or later.

A [release](https://github.com/sineferro/parliament/releases) has the program for Linux, macOS and FreeBSD, and
[images](docs/guides/lab.md#get-the-images) for a lab. Or [build it](#build-and-test).

## Where this fits

- **Needs** [tyto](https://github.com/sineferro/tyto), which simulates one machine from the data in a
  [roost](https://github.com/sineferro/roost). Parliament starts a tyto for each enclosure, or attaches to those that run already.
  [flightpath](https://github.com/sineferro/flightpath), which simulates networks, is built in.
- **Used by** [belfry](https://github.com/sineferro/belfry), whose labs have real tools work on a site of parliament's.
- **Works with** [cuckoo](https://github.com/sineferro/cuckoo), a simulated network card for a virtual machine of a lab, and
  [owlet](https://github.com/sineferro/owlet), which shows programs in such a machine the state that tyto has.

## Start here

Read [the concepts](docs/concepts.md) first. Then pick what you want to do:

1. **Run a small rack**, take its power away and give it back: [getting started](docs/guides/getting-started.md). The
   hardware is invented and comes with the example.
2. **Make a site** of racks, trays, switches and every cable from a few parameters: [making a site](docs/guides/making-a-site.md).
   [The site file](docs/reference/site-file.md) has every key. For hardware of your own go on to [your own
   rack](docs/guides/your-own-rack.md).
3. **Drive a site** by its operator API: [running a site](docs/guides/operator.md). The nodes may [run
   already](docs/guides/operator.md#nodes-that-run-already), as whole racks in pods of their own, and then parliament needs no
   tyto itself. Its networks run in the same process, or in [a flightpath beside
   it](docs/guides/flightpath-beside.md). A site of more than 4096 enclosures, or on several computers, runs [in
   parts](docs/guides/parts.md).
4. **Test a flow** over a site, as steps and what must hold after each: [scenarios](docs/guides/scenarios.md).
5. **Judge a network**: [what the network of a site is worth](docs/guides/fabric-report.md), as radix, blocking factor, worst-case
   throughput, whether it is rail-optimized, and what is cabled wrong. For [a fabric that runs](docs/guides/routes-report.md),
   simulated or real, which cables hold up the patterns of MPI, and whether the routes can deadlock.
6. **Run a lab**, a site with virtual machines in one container, by compose or in Kubernetes: [a lab](docs/guides/lab.md).
7. **Work out the power and the heat** of a hall while its machines run: [a plant](docs/guides/power-and-heat.md). It is
   worked out in the same process, or in [an updraft beside it](docs/guides/updraft-beside.md).
8. **Test in a workflow of GitHub**: [the action](docs/guides/github-action.md) starts a site for the steps after it.

## The commands

```
parliament check SITE               read a site file and print the size of the site
parliament make NAME                write the site file of racks, trays, switches and every cable
parliament serve SITE               run a site until SIGINT, SIGTERM or SIGHUP
parliament run SITE SCENARIO        run a scenario on a site that is started for it
parliament report SITE              report what each network of a site is worth, and what is cabled wrong
parliament routes DIR               report what the routes of a running InfiniBand fabric make of its cables
parliament lab compose|kustomize    write what runs a site with virtual machines
```

## Read

- Concepts: [what a site is](docs/concepts.md), [how parliament is put together](docs/architecture.md),
  [security](docs/security.md), [bounds](docs/bounds.md), [stand-ins](docs/stand-ins.md), which is what it assumes, [design
  decisions](docs/design-decisions.md), [how it works, and why this way](docs/implementation-notes.md).
- References: [commands](docs/reference/cli.md), [exit codes](docs/reference/exit-codes.md),
  [the site file](docs/reference/site-file.md), [the operator API](docs/reference/operator-api.json) as OpenAPI,
  [what it can be asked in GraphQL](docs/reference/schema.graphql),
  [the inventory](docs/reference/inventory.schema.json), [what a driver can rely on](docs/reference/contract.md),
  [glossary](docs/reference/glossary.md).
- Networks: [flightpath](https://github.com/sineferro/flightpath), whose packages work out the figures and run the networks
  inside. Its documents have the proofs: [a network](https://github.com/sineferro/flightpath/blob/main/docs/math/topology.md),
  [rails and planes](https://github.com/sineferro/flightpath/blob/main/docs/math/rails.md),
  [dragonflies](https://github.com/sineferro/flightpath/blob/main/docs/math/dragonfly.md), [loads and
  deadlocks](https://github.com/sineferro/flightpath/blob/main/docs/math/routes.md).
- Contributing: [CONTRIBUTING.md](CONTRIBUTING.md), [how parliament is laid out and tested](docs/development.md).

## Build and test

You need Go 1.27, `make` and a unix system: Linux, macOS or a BSD. `make check` needs a C compiler too, for the race run.

```
make build     # the program, ./parliament
make test      # the tests. Those with real nodes are skipped
make check     # all that CI runs, but for the images and the tests with real nodes
```

[Development](docs/development.md#tests-with-real-nodes) says how to run the tests with real nodes.

## License

BSD-3-Clause: see [LICENSE](LICENSE). The program has packages of flightpath and updraft in it, which are under Apache-2.0. So
whoever gives the program to others gives the `LICENSE` and `NOTICE` of both with it, as
[the image of a lab](docs/guides/lab.md) does, beside those of the other modules.
