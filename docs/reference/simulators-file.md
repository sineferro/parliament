# The file of simulators

`--simulators` of `parliament serve` and `check` names a file that says how the networks of a site run. It is a file of its own,
as the same site can run with other networks or none.

| Key | Holds | Without it |
|---|---|---|
| `apiVersion` | `parliament/v0` | Refused |
| `kind` | `Simulators` | Refused |
| `networks` | [Those that run in parliament's process](../guides/operator.md#networks-inside), by their names in the site file | Needed, if there is no `flightpath` |
| `flightpath` | Where [a flightpath beside the site](../guides/flightpath-beside.md) runs them, in place of `networks` | They run in the process |
| `flightpath.address` | `https://host:port`, `unix:/path`, or `http://host:port` of loopback alone | Refused |
| `flightpath.tokenFile` | The file of the token of its API, closed to others | Refused |
| `flightpath.ca` | The file of the CA of its certificate, as PEM. Only for `https` | Those of the system |
| `restart` | How much site time passes before a network that failed starts again. `0s` is never | 5 s |

A relative path is of the directory of the file. The files of `flightpath` are read again each time that parliament connects to
it, so a new token counts after the next loss.
