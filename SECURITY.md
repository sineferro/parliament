# Security

## Reporting

Report a vulnerability privately, through GitHub's private vulnerability reporting: "Report a vulnerability" on the
repository's Security tab. Please do not open a public issue for one.

## Supported versions

Only the latest release is supported. A fix goes into the next release.

## Scope

parliament simulates sites for labs and CI. It is not meant to be exposed to untrusted networks. Whoever has the token of
its API can switch off and break everything in the simulated site, as that is what it is for. [Security](docs/security.md) says
what it protects, against what, and where the lines are.

These are vulnerabilities:

- A call to the operator API that is answered without the token, or an API whose [TLS options](docs/guides/operator.md#with-tls)
  check a client less than their text says.
- The token, or the login of a BMC, in an error or a log, or sent to another than it is for.
- A node that malfunctions and hangs parliament or exhausts its memory: huge or endless answers, or nonsense.
- A lab whose files open more of its computer or cluster than [its page](docs/guides/lab.md) says.

These are not:

- Attacks on a simulated BMC. That is [tyto](https://github.com/sineferro/tyto)'s, which has a page like this one.
- What a machine in a lab can do to the other machines there.

The images hold packages of Debian and Alpine. A fault in one of those is for the distribution, and the next release has its
fix.
