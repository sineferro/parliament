<!-- Generated from the code by make reference. Do not edit. -->

# Exit codes

A command's exit code says how its run ended. Codes 0 to 5 mean the same for every command: 0 success, 1 findings in what
the run examined, 2 a usage error, a wrong file or address among them, 3 what the command asks unreachable, 4 a refusal on a
safety rule, 5 an internal error. 130 is a command that a signal ended. Codes from 10 are each command's own. A command's
`--help` lists the same codes.

## `parliament check`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag, or a file that is not there or is broken |
| 4 | refused: --simulators names a token or a key that is open to others |
| 5 | internal error |

## `parliament completion`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `parliament completion bash`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `parliament completion fish`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `parliament completion zsh`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `parliament lab`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |

## `parliament lab compose`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag, a file that is not there or is broken, or no such lab |
| 4 | refused: --out has a file that parliament did not write |
| 5 | internal error |

## `parliament lab kustomize`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag, a file that is not there or is broken, or no such lab |
| 4 | refused: --out has a file that parliament did not write |
| 5 | internal error |

## `parliament make`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or file, --roost is no roost, or no such site |
| 4 | refused: --roost has a site of the name |
| 5 | internal error |

## `parliament report`

| Code | Meaning |
| ---- | ------- |
| 0 | every network is as intended, within its tolerance, or somebody has accepted it |
| 1 | one is not, or it cannot be told |
| 2 | usage error: a bad flag, or a file that is not there or is broken |
| 5 | internal error |

## `parliament routes`

| Code | Meaning |
| ---- | ------- |
| 0 | every pair has a way, nothing can deadlock, and the engine that was asked for ran |
| 1 | that is not so, or it cannot be told |
| 2 | usage error: a bad flag, or a file that is not there or is broken |
| 5 | internal error |

## `parliament run`

| Code | Meaning |
| ---- | ------- |
| 0 | every step held |
| 1 | a step did not hold |
| 2 | usage error: a bad flag, file, directory or address, a snapshot that is broken or of another site, or a directory in use |
| 4 | refused: a file of tokens, a key or accounts, or the run directory, is open to others, or the directory is of another site |
| 5 | internal error |
| 10 | the site did not come up, as a node that did not start, or it ended by itself |
| 13 | a signal ended the run |

## `parliament serve`

| Code | Meaning |
| ---- | ------- |
| 0 | stopped by a signal |
| 2 | usage error: a bad flag, file, directory or address, a snapshot that is broken or of another site, or a directory in use |
| 4 | refused: a file of tokens, a key or accounts, or the run directory, is open to others, or the directory is of another site |
| 5 | internal error |
| 10 | the site did not come up, as a node that did not start, or it ended by itself, or without its last state in --dir |

## `parliament version`

| Code | Meaning |
| ---- | ------- |
| 0 | done |
| 2 | usage error: a bad flag or argument |
| 5 | internal error |
