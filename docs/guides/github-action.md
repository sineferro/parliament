# Test in a GitHub workflow

Parliament is an action for GitHub's workflows too. One step starts a simulated site, the steps after it test against its BMCs,
and the end of the job takes it away. It needs a runner with Linux on amd64 or arm64, and there `git` and `curl`, which GitHub's
own runners have. It needs no container engine, no token and no permission. For one machine alone, [tyto has such an
action](https://github.com/sineferro/tyto/blob/main/docs/guides/github-action.md) too.

```yaml
name: test against a rack
on: [push, pull_request]
permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: sineferro/parliament@vX.Y.Z # a release
        id: site
      - name: every machine answers
        env:
          INVENTORY: ${{ steps.site.outputs.inventory }}
          LOGIN: ${{ steps.site.outputs.username }}:${{ steps.site.outputs.password }}
        run: |
          for bmc in $(jq -r '.[].bmcs[].redfish' "$INVENTORY"); do
            curl -sSkf -u "$LOGIN" "https://$bmc/redfish/v1/Chassis" | jq -e '.Members | length > 0'
          done
      - name: the rack loses its power
        env:
          ACT: ${{ steps.site.outputs.act }}
        run: |
          "$ACT" facts/feed '{"feed":"whip-1","on":false}'
          "$ACT" facts/feed '{"feed":"whip-2","on":false}'
          "$ACT" status | jq -e '.facts.buses.busbar.up == false'
```

Put a [release](https://github.com/sineferro/parliament/releases) in the place of `vX.Y.Z`, and your own test in the place of
`curl`. The BMCs signed their certificates themselves, so a client has to accept that, as `curl -k` does.

## The site

Without any input it is [examples/small-rack](../../examples/small-rack/rack.yaml), the invented rack of [getting
started](getting-started.md). `site` names a [site file](../reference/site-file.md) of your own, and `roost` the directory with
its platforms, both of which your repository may hold:

```yaml
      - uses: actions/checkout@v7
      - uses: sineferro/parliament@vX.Y.Z
        id: site
        with:
          site: test/site.yaml
          roost: test/roost
          port: 10001
          args: |
            --name=lab
            --simulators=test/simulators.yaml
```

| Input | Holds | Without it |
|---|---|---|
| `site` | The site file. A relative path begins at the workspace | The small rack |
| `roost` | The directory of the roost that the nodes serve from | [The invented one](../../examples/rack/README.md#what-is-invented) of the examples, which a `site` of yours may use too |
| `username`, `password` | The login of every BMC, an Administrator | `admin`, and a password that is new in each run |
| `port` | The port of 127.0.0.1 for the first BMC in the order of the names. The next has the one after it | Each has a free one |
| `args` | More [options of `serve`](operator.md#options-of-serve), one to a line, each as `--name=value` | None |
| `program` | A parliament of your own, by its path | The release that the action is of |
| `tyto` | A tyto of your own, by its path | The release that this parliament is tested with |

The action itself gives the options for addresses, accounts, the token, TLS and the run directory, and refuses them in `args`.
All that it starts listens on 127.0.0.1 alone.

## The outputs

| Output | Holds |
|---|---|
| `inventory` | [The inventory](operator.md#options-of-serve), a file in JSON with the address and login of every BMC |
| `username`, `password` | The login of every BMC |
| `act` | A program that asks [the operator API](operator.md): `ACT status` reads, and with a body in JSON it acts. It fails where the API refuses |
| `operator`, `token` | The operator API itself, as `http://127.0.0.1:41235/v0`, and its token |
| `dir` | The run directory, which has a log for each node, as `tray-1.log` |

The password and the token are masked in the logs.

## Several sites

Use the action once for each, with an `id` of its own. Each has free ports, a login and an operator API of its own. Give each
another `--name` in `args` if they are of one site file and their serial numbers have to differ.

## Which parliament runs

The one of the release that you name. Each release has its own version in `action.yml`, and the action fetches the program of
that version, compares it with the release's checksums, and holds what it reports to the tag and its commit. It does the
same with the release of tyto that this parliament is tested with. The commit of a release does as well as its tag, so
`sineferro/parliament@COMMIT # vX.Y.Z` works, as Dependabot writes it.

Name a release and not `main`: there the action has the example site of `main`, and the program of the last release, or of the
next one shortly before that is out. `program` names one of your own instead.

## When it does not start, and at the end

The step is done once `serve` [says that the site is up](operator.md). If it does not come up, the step fails with the reason,
and shows what parliament and its nodes logged. The end of the job, whether it passed or not, shows the logs and stops every
node. That comes after your last step, so to keep the logs of a job that failed, save them in a step before:

```yaml
      - if: failure()
        uses: actions/upload-artifact@v7
        with: {name: logs, path: "${{ steps.site.outputs.dir }}/*.log"}
```
