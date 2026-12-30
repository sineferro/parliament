// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi/nodetest"
)

const shelfSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  shelf: {platform: levels, bundle: b1, feed: feed-a, load: "q:shelf.draw", delivers: {host.power: "on"}, share: ` +
	nodetest.Input + `}
  tray: {platform: levels, bundle: b1, feed: feed-a, load: "q:tray.draw"}
feeds: {"whip-{1..2}": {at: r1}}
buses: {bar: {at: r1, from: ["s-{1..2}"]}}
enclosures:
  "s-{1..2}": {kind: shelf, at: "r1/{1..2}", feeds: {from: ["whip-{1..2}"], need: 2}}
  "t-{1..2}": {kind: tray, at: "r1/{3..4}", feeds: {from: [bar]}}
`

// What s-1 gives and what it draws are read of the node itself. While somebody holds the signal, what the node was told stands.
const shelfScenario = `apiVersion: parliament/v0
kind: Scenario
steps:
  - {clock-scale: {scale: 10}}
  - wait: {limit: 5m, machine: {enclosure: "s-{1..2}", keys: {"i:shelf.load": 500, "q:shelf.draw": 520}}}
  - {wait: {limit: 1m, status: {/facts/feeds/whip-1/drawn: 520, /enclosures/s-1/share: 500}}}
  - {operator: {enclosure: t-1, act: machine-button, body: {computer: host}}}
  - wait: {limit: 5m, machine: {enclosure: "s-{1..2}", keys: {"i:shelf.load": 260, "q:shelf.draw": 280}}}
  - {snapshot: one-off}
  - {name: hold, operator: {enclosure: s-1, act: machine-hold, body: {signal: shelf.load, value: "77"}}}
  - wait: {limit: 5m, machine: {enclosure: s-1, keys: {"i:shelf.load": 260, "q:shelf.draw": 97}}}
  - {operator: {enclosure: s-2, act: machine-button, body: {computer: host}}}
  - wait: {limit: 5m, machine: {enclosure: s-1, keys: {"i:shelf.load": 520, "q:shelf.draw": 97}}}
  - wait: {limit: 5m, machine: {enclosure: s-2, keys: {"i:shelf.load": 0, "q:shelf.draw": 20}}}
  - {operator: {enclosure: s-1, act: machine-release, body: {signal: shelf.load}}}
  - wait: {limit: 5m, machine: {enclosure: s-1, keys: {"i:shelf.load": 520, "q:shelf.draw": 540}}}
  - {restore: one-off}
  - {wait: {limit: 1s, status: {/enclosures/s-1/share: 260, /enclosures/s-2/share: 260, /valid: true}}}
`

// Two real shelves give what two trays draw.
func TestSharesOfRealNodes(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	roost = nodetest.InputRoost(t, tyto, roost)
	run := runDir(t)
	siteFile, steps := filepath.Join(filepath.Dir(run), "shelves.yaml"), filepath.Join(filepath.Dir(run), "steps.yaml")
	os.WriteFile(siteFile, []byte(shelfSite), 0o600)
	os.WriteFile(steps, []byte(shelfScenario), 0o600)
	runHeld(t, siteFile, steps, "--tyto", tyto, "--roost", roost, "--accounts", accountsBeside(run), "--dir", run)
}
