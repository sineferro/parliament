// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi/nodetest"
)

const slotSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  server: {platform: levels, bundle: b1, releasesPerst: {host.power: "on"}}
  inner: {platform: levels, bundle: b1, perst: ` + nodetest.Choice + `}
feeds: {whip: {at: r1}}
enclosures:
  server: {kind: server, at: r1/1, feeds: {from: [whip]}}
  inner: {kind: inner, in: server}
`

const slotScenario = `apiVersion: parliament/v0
kind: Scenario
steps:
  - wait: {limit: 1m, machine: {enclosure: inner, keys: {slot.perst.active: released}}}
  - {name: off, operator: {enclosure: server, act: machine-ac-loss, body: {feed: feed-a}, expect: {refused: site-holds}}}
  - {name: dark, facts-feed: {feed: whip, "on": false}}
  - wait: {limit: 1m, machine: {enclosure: inner, keys: {slot.perst.active: asserted}}}
  - {snapshot: held}
  - {name: back, facts-feed: {feed: whip, "on": true}}
  - {operator: {enclosure: server, act: machine-button, body: {computer: host}}}
  - wait: {limit: 1m, machine: {enclosure: inner, keys: {slot.perst.active: released}}}
  - operator:
      enclosure: inner
      act: machine-choose
      body: {component: slot, choice: perst, slot: active, value: asserted}
      expect: {refused: held-by-another}
  - {wait: {limit: 1s, status: {/facts/enclosures/inner/perst: released, /valid: true}}}
  - {restore: held}
  - wait: {limit: 1m, machine: {enclosure: inner, keys: {slot.perst.active: asserted}}}
  - {wait: {limit: 5s, status: {/facts/enclosures/inner/perst: asserted, /valid: true}}}
`

// A server whose AC is away for less than it takes to read it holds what is in it all the while, and is dated so.
func TestPerstAfterAShortLossOfAC(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	roost = nodetest.ChoiceRoost(t, tyto, roost)
	run := runDir(t)
	o, stop := launchWith(t, run, slotSite, "--tyto", tyto, "--roost", roost, "--accounts", accountsBeside(run))
	perst := func(value string) event { return event{Kind: "fact", Enclosure: "inner", Key: "perst", Value: value} }
	o.until(perst("released"))
	seq := o.seen
	for _, on := range []string{"false", "true"} {
		if status := o.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": `+on+`}`, nil); status != 200 {
			t.Fatalf("the feed: %d", status)
		}
	}
	o.until(event{Kind: "change", Enclosure: "server", Key: "host.power", Value: "off", Source: source{1}})
	o.call("POST", "/v0/operator/machine-button", `{"enclosures": ["server"], "body": {"computer": "host"}}`, nil)
	o.until(perst("released"))
	var page struct {
		Changes []struct {
			At         time.Time
			Key, Value string
		}
	}
	o.call("GET", "/v0/changes?after="+strconv.FormatUint(seq, 10), "", &page)
	var values []string
	var last time.Time
	for _, e := range page.Changes {
		if e.Key == "perst" {
			values = append(values, e.Value)
			if e.At.Before(last) {
				t.Errorf("%s is of %v, before %v", e.Value, e.At, last)
			}
			last = e.At
		}
	}
	if !slices.Equal(values, []string{"asserted", "released"}) {
		t.Errorf("the reset was %q", values)
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}

// A real node hears from the server that it sits in when it is out of reset.
func TestPerstOfRealNodes(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	roost = nodetest.ChoiceRoost(t, tyto, roost)
	run := runDir(t)
	siteFile, steps := filepath.Join(filepath.Dir(run), "slot.yaml"), filepath.Join(filepath.Dir(run), "steps.yaml")
	os.WriteFile(siteFile, []byte(slotSite), 0o600)
	os.WriteFile(steps, []byte(slotScenario), 0o600)
	runHeld(t, siteFile, steps, "--tyto", tyto, "--roost", roost, "--accounts", accountsBeside(run), "--dir", run)
}
