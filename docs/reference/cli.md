<!-- Generated from the code by make reference. Do not edit. -->

# Command line

What each command says with `--help`.

## `parliament`

```text
Run many tyto nodes as one site, and report what its networks are worth.

Usage:
  parliament [flags]
  parliament [command]

Available Commands:
  check       Read a site file and print the size of the site
  completion  Generate the autocompletion script for bash, zsh or fish
  lab         Write what runs a site with virtual machines in Kubernetes or by compose
  make        Make the file of a site from a few parameters
  report      Report what each network of a site is worth, and what is cabled wrong
  routes      Report what the routes of a running InfiniBand fabric make of its cables
  run         Run a scenario on a site that is started for it
  serve       Run a site until SIGINT, SIGTERM or SIGHUP
  version     Print the version of this build

Flags:
  -h, --help[=true|false]      help for parliament
      --version[=true|false]   print the version of this build

Use "parliament [command] --help" for more information about a command.
```

## `parliament check`

```text
Read a site file and print the size of the site. With --roost its kinds are held to the
platforms that they name, as serve and run do before they start a node: every feed, port, width and machine key that a platform
cannot have is an error. So is a rack, a slot or a manifold that the layouts of the roost do not have. Of a site with layouts it
prints how many slots are taken, how many enclosures use the air of each contained aisle, and what each loop feeds. The plant that
a site names is held to it by --roost too, and where its numbers are from is printed, with each that it left out,
and what its rooms, loops and feeds are like at rest. With --tyto
it warns on stderr where that program reads another format of a roost, and mentions another release of roost. With --simulators
the file that serve and run take by that name is held to the site too. The files that vm names are not looked for, as they may be
on another computer.

Exit codes:
  0   done
  2   usage error: a bad flag, or a file that is not there or is broken
  4   refused: --simulators names a token or a key that is open to others
  5   internal error

Usage:
  parliament check SITE [flags]

Flags:
  -h, --help[=true|false]             help for check
      --insecure-files[=true|false]   take files of tokens, keys and accounts that others than their owner can read
      --roost string                  the roost of the platforms: takes from it what the site file leaves out, and compares the rest (default none)
      --simulators string             the file of the networks and of the simulators beside the site, as serve takes it
      --tyto string                   the tyto program that is to serve from --roost (default none)
```

## `parliament completion`

```text
Generate the autocompletion script for bash, zsh or fish.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  parliament completion [flags]
  parliament completion [command]

Available Commands:
  bash        Generate the autocompletion script for bash
  fish        Generate the autocompletion script for fish
  zsh         Generate the autocompletion script for zsh

Flags:
  -h, --help[=true|false]   help for completion

Use "parliament completion [command] --help" for more information about a command.
```

## `parliament completion bash`

```text
Generate the autocompletion script for bash.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  parliament completion bash [flags]

Flags:
  -h, --help[=true|false]   help for bash
```

## `parliament completion fish`

```text
Generate the autocompletion script for fish.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  parliament completion fish [flags]

Flags:
  -h, --help[=true|false]   help for fish
```

## `parliament completion zsh`

```text
Generate the autocompletion script for zsh.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  parliament completion zsh [flags]

Flags:
  -h, --help[=true|false]   help for zsh
```

## `parliament lab`

```text
Write what runs a site with virtual machines in Kubernetes or by compose.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  parliament lab [flags]
  parliament lab [command]

Available Commands:
  compose     Write a compose project
  kustomize   Write a kustomize base

Flags:
  -h, --help[=true|false]   help for lab

Use "parliament lab [command] --help" for more information about a command.
```

## `parliament lab compose`

```text
Write a compose project.

Exit codes:
  0   done
  2   usage error: a bad flag, a file that is not there or is broken, or no such lab
  4   refused: --out has a file that parliament did not write
  5   internal error

Usage:
  parliament lab compose FILE [flags]

Flags:
  -h, --help[=true|false]   help for compose
      --out string          the directory to write, which holds nothing else (required)
      --roost string        the roost of the platforms: takes from it what the site file leaves out, and compares the rest (default none)
```

## `parliament lab kustomize`

```text
Write a kustomize base.

Exit codes:
  0   done
  2   usage error: a bad flag, a file that is not there or is broken, or no such lab
  4   refused: --out has a file that parliament did not write
  5   internal error

Usage:
  parliament lab kustomize FILE [flags]

Flags:
  -h, --help[=true|false]   help for kustomize
      --out string          the directory to write, which holds nothing else (required)
      --roost string        the roost of the platforms: takes from it what the site file leaves out, and compares the rest (default none)
```

## `parliament make`

```text
Write the site file of racks with trays, their power, and the switches and every cable of a network that joins
them. The network is made too, with the fewest switches that carry what is asked, or it is one that "flightpath make" wrote.

The file goes to sites/NAME.yaml of a roost, or to stdout without one. In a roost it leaves to the platforms what they say of
themselves, as how wide a port is, and without one it says that itself. It is for people to read and to change, and has all of its
network itself: what is changed in the file of the network later is not taken up. A file that is there is never written over.
stderr has what the network is worth.

A tray in a roost has a rail for each of its GPUs, which are the components of kind "gpu" in the hardware.yaml of its platform, or
for each adapter that its --tray-ports are enough for, if that is fewer. stderr says so. --rails and --adapters override it, and
a dragonfly has no rails.

Exit codes:
  0   done
  2   usage error: a bad flag or file, --roost is no roost, or no such site
  4   refused: --roost has a site of the name
  5   internal error

Usage:
  parliament make NAME [flags]

Flags:
      --adapters int          the adapters of a tray, where they have no rails (default 1, where the GPUs do not give --rails)
      --blocking string       the blocking factor at most, as 2:1 (default 1:1, or a balanced dragonfly)
      --group int             how many trays share leaves at most (default what needs the fewest switches)
  -h, --help[=true|false]     help for make
      --lanes int             the lanes of each cable (default those of the ports in --roost, or without it 1 for Ethernet and 4 for others)
      --network string        a network of the roost, by its name in networks/, instead of one by the options below
      --planes int            how many planes, each with switches of its own and a port of every adapter (default 1)
      --racks int             how many racks (default 1)
      --rails int             the adapters of a tray, each on a rail of its own (default in a fat-tree one for each GPU of the tray in --roost)
      --rails-on-leaf int     how many rails share a leaf (default 1)
      --roost string          the roost to write to, which has the platforms and --network
      --shape string          fat-tree, dragonfly, or dragonfly+ with leaves and spines in its groups (default "fat-tree")
      --shelf string          the platform of a power shelf in the same way: two of them feed the busbar of a rack (default a feed for each rack)
      --switch string         the platform of a switch in the same way (required)
      --switch-ports string   the ports of a switch, in their order. They give the radix (default "p{1..64}")
      --technology string     what a lane is of, as in a site file (default "NDR")
      --tray string           the platform of a tray, and its bundle as PLATFORM/BUNDLE (required)
      --tray-ports string     the ports of a tray that are of the network, in their order (default "card{1..N}")
      --trays int             how many trays in each rack (default 4, or as many as --network has hosts for)
```

## `parliament report`

```text
Print for each network that a site file names its radix, blocking factor, worst-case throughput and the rest,
whether it is rail-optimized, and which cables do not fit. It runs nothing.

What the file says that a network is meant to be is an ideal, and the report says how far off the network is, and by which
cables or switches. The exit code is 1 if that is further than the tolerance that the file states, or if it cannot be told. It is
0 whatever the network is like if somebody has accepted that, by deviationAcceptedBy in the file or by --accepted-by.

Exit codes:
  0   every network is as intended, within its tolerance, or somebody has accepted it
  1   one is not, or it cannot be told
  2   usage error: a bad flag, or a file that is not there or is broken
  5   internal error

Usage:
  parliament report SITE [flags]

Flags:
      --accepted-by string   who has decided what the networks are like, or why, in any words: show how far off they are, and exit with 0
  -h, --help[=true|false]    help for report
      --json[=true|false]    print JSON, with every figure exact
      --roost string         the roost of the platforms: takes from it what the site file leaves out, and compares the rest (default none)
      --status string        a file, as /dev/stdin, of what the running site answers to GET /v0/status: report the networks as they are now
```

## `parliament routes`

```text
Print which cables hold up the patterns of MPI by the forwarding tables that OpenSM has set, and whether they can
deadlock. It runs nothing, and reads these files of DIR, of which the last three may be missing:

  ibnetdiscover.txt  what ibnetdiscover prints
  opensm-lfts.dump   as OpenSM writes it, or what ibroute prints for each switch
  opensm-sl2vl.dump  as OpenSM writes it, if it sets SL2VL tables
  saquery.txt        what "saquery PR" prints, needed if there are SL2VL tables
  opensm.txt         the line routing_engine of OpenSM's options, and its log

The exit code is 1 if a pair has no way, if the routes can deadlock or that cannot be told, or if the routing engine that was
asked for first did not run or that cannot be told.

Exit codes:
  0   every pair has a way, nothing can deadlock, and the engine that was asked for ran
  1   that is not so, or it cannot be told
  2   usage error: a bad flag, or a file that is not there or is broken
  5   internal error

Usage:
  parliament routes DIR [flags]

Flags:
  -h, --help[=true|false]   help for routes
      --json[=true|false]   print JSON, with every figure exact
      --ranks string        a file with a host or an adapter port on each line, by the names of the report (default all, host by host)
      --roost string        the roost of the platforms: takes from it what the site file leaves out, and compares the rest (default none)
      --site string         the site file, for its names, its rails and the cables that are missing
```

## `parliament run`

```text
Start the nodes of a site as serve does, do the steps of a scenario on it, and stop every node that was started.
It ends with 1 where a step does not hold.

Exit codes:
  0   every step held
  1   a step did not hold
  2   usage error: a bad flag, file, directory or address, a snapshot that is broken or of another site, or a directory in use
  4   refused: a file of tokens, a key or accounts, or the run directory, is open to others, or the directory is of another site
  5   internal error
  10  the site did not come up, as a node that did not start, or it ended by itself
  13  a signal ended the run

Usage:
  parliament run SITE SCENARIO [flags]

Flags:
      --accounts string               the file of the BMCs' accounts, as tyto's --accounts (required, unless every enclosure is attached)
      --address string                one address for every BMC, each at ports of its own from --port and --ipmi-port up
      --attach-tokens string          a file, mode 0600: the operator token of all attached nodes, or a YAML map of enclosures to tokens and logins
      --dir string                    the run directory, of this site alone (default parliament/NAME in the user's cache)
      --from string                   the file of a snapshot of the site, for it to begin as that
      --graphql[=true|false]          have the operator API answer questions in GraphQL, which takes some memory (default true)
  -h, --help[=true|false]             help for run
      --insecure-files[=true|false]   take files of tokens, keys and accounts that others than their owner can read
      --ipmi-port uint16              the port of IPMI in the same way (default that of --port)
      --listen string                 the operator API's address: IP:PORT of this computer alone, as 127.0.0.1:0, or unix:/path (default "127.0.0.1:0")
      --lost-after duration           how long a node may give no answer before it is lost. One that is refused at its address is lost at once (default 5s)
      --name string                   the site's name, which gives the nodes their identities (default the file's)
      --parallel int                  how many nodes may be starting at once (default the number of processors)
      --part string                   run this part of the site alone, by its name in the file of --simulators, for the parliament that runs the site
      --port uint16                   the port of Redfish, and of IPMI without --ipmi-port: of each BMC with --prefix, of the first one with --address (default 8443)
      --prefix string                 a prefix, as 127.1.0.0/24 or 10.0.5.20/24, of which each BMC gets an address of its own
      --read-token-file string        a file, mode 0600, of up to 64 tokens of the API that may only read, one a line, read again at each request
      --restart[=true|false]          start a node again that ends by itself, or that did not start in place of one that hung
      --roost string                  the roost that the nodes serve from (required, unless every enclosure is attached)
      --simulators string             a YAML file of the networks to run over the site's cables, and of where flightpath and updraft run if beside the site
      --token-file string             the file of the API's token, mode 0600, read again at each request, made if missing (default DIR/token)
      --tyto string                   the tyto program (required, unless every enclosure is attached)
```

## `parliament serve`

```text
Start the nodes of a site, join those that it attaches, and serve the site's operator API until SIGINT, SIGTERM or
SIGHUP. Then every node that was started is stopped.

Once the nodes are up it prints one line of JSON on stdout: api is the API's URL, with https:// where there is a
certificate, or unix: and the path of its socket, tokenFile the file of its token, and inventory the file of every BMC's
addresses and login.
No token is ever an argument.

Exit codes:
  0   stopped by a signal
  2   usage error: a bad flag, file, directory or address, a snapshot that is broken or of another site, or a directory in use
  4   refused: a file of tokens, a key or accounts, or the run directory, is open to others, or the directory is of another site
  5   internal error
  10  the site did not come up, as a node that did not start, or it ended by itself, or without its last state in --dir

Usage:
  parliament serve SITE [flags]

Flags:
      --accounts string               the file of the BMCs' accounts, as tyto's --accounts (required, unless every enclosure is attached)
      --address string                one address for every BMC, each at ports of its own from --port and --ipmi-port up
      --attach-tokens string          a file, mode 0600: the operator token of all attached nodes, or a YAML map of enclosures to tokens and logins
      --cert string                   the file of the certificate of the operator API, PEM, with those that lead to its root
      --client-ca string              the file of the CA that signs the clients' certificates, PEM. Without it a client needs none
      --dir string                    the run directory, of this site alone (default parliament/NAME in the user's cache)
      --fresh[=true|false]            begin the site anew, whatever --dir kept of it
      --from string                   the file of a snapshot of the site, for it to begin as that
      --graphql[=true|false]          have the operator API answer questions in GraphQL, which takes some memory (default true)
  -h, --help[=true|false]             help for serve
      --insecure-files[=true|false]   take files of tokens, keys and accounts that others than their owner can read
      --ipmi-port uint16              the port of IPMI in the same way (default that of --port)
      --key string                    the file of the certificate's key, PEM
      --listen string                 the operator API's address: IP:PORT of this computer alone, as 127.0.0.1:0, or unix:/path. With --cert it is IP:PORT of any address, or :PORT for all (default "127.0.0.1:0")
      --lost-after duration           how long a node may give no answer before it is lost. One that is refused at its address is lost at once (default 5s)
      --name string                   the site's name, which gives the nodes their identities (default the file's)
      --parallel int                  how many nodes may be starting at once (default the number of processors)
      --part string                   run this part of the site alone, by its name in the file of --simulators, for the parliament that runs the site
      --port uint16                   the port of Redfish, and of IPMI without --ipmi-port: of each BMC with --prefix, of the first one with --address (default 8443)
      --prefix string                 a prefix, as 127.1.0.0/24 or 10.0.5.20/24, of which each BMC gets an address of its own
      --read-token-file string        a file, mode 0600, of up to 64 tokens of the API that may only read, one a line, read again at each request
      --restart[=true|false]          start a node again that ends by itself, or that did not start in place of one that hung
      --roost string                  the roost that the nodes serve from (required, unless every enclosure is attached)
      --simulators string             a YAML file of the networks to run over the site's cables, and of where flightpath and updraft run if beside the site
      --token-file string             the file of the API's token, mode 0600, read again at each request, made if missing (default DIR/token)
      --tyto string                   the tyto program (required, unless every enclosure is attached)
```

## `parliament version`

```text
Print the version of this build.

Exit codes:
  0   done
  2   usage error: a bad flag or argument
  5   internal error

Usage:
  parliament version [flags]

Flags:
  -h, --help[=true|false]   help for version
```
