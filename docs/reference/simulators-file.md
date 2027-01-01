# The file of simulators

`--simulators` of `parliament serve`, `run` and `check` names a file that says how the networks of a site run, and where what
simulates it runs, if beside parliament. It is a file of its own, as the same site can run with other networks or none.

| Key | Holds | Without it |
|---|---|---|
| `apiVersion` | `parliament/v0` | Refused |
| `kind` | `Simulators` | Refused |
| `networks` | [Those that run in parliament's process](../guides/operator.md#networks-inside), by their names in the site file | No networks run. One of `networks`, `flightpath`, `updraft` and `parts` is needed |
| `flightpath` | Where [a flightpath beside the site](../guides/flightpath-beside.md) runs them, in place of `networks` | They run in the process |
| `flightpath.address` | `https://host:port`, `unix:/path`, or `http://host:port` of loopback alone | Refused |
| `flightpath.tokenFile` | The file of the token of its API, closed to others | Refused |
| `flightpath.ca` | The file of the CA of its certificate, as PEM. Only for `https` | Those of the system |
| `updraft` | Where [an updraft beside the site](../guides/updraft-beside.md) works the plant out. The site file has to name a [plant](site-file.md#plant) | It is worked out in the process |
| `updraft.address`, `updraft.tokenFile`, `updraft.ca` | As those of `flightpath` | |
| `parts` | [The parts of the site](../guides/parts.md) that other parliaments run, each by its name | One parliament runs the site |
| `parts.NAME.address`, `parts.NAME.tokenFile`, `parts.NAME.ca` | As those of `flightpath`, of the parliament that runs the part | |
| `parts.NAME.of` | A list of what the part has: names of places, of pods of a hall's layout, and of rows as `hall/row` | What has the part's own name |
| `restart` | How much site time passes before a network that failed starts again. `0s` is never | 5 s |

A relative path is of the directory of the file. The files of `flightpath`, `updraft` and `parts` are read again each time that
parliament connects to them, so a new token counts after the next loss.
