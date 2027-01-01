// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"maps"
	"testing"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
)

// up is a keeper of so many racks of which every node was read, and says what crosses the edge of each switch and tray.
func up(tb testing.TB, n int) *Keeper {
	tb.Helper()
	s := racks(n)
	clk := clock.NewDriven(epoch)
	k := New(s, facts.New(s), &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}, events.New(1000), clk, Pace{})
	for name, e := range s.Enclosures {
		if e.Kind != "shelf" {
			k.edges[name] = []string{"q:out", "load"}
		}
		k.enroll(Newcomer{Enclosure: name})
		k.take(k.nodes[name], reading{whole: true})
		for i, key := range []string{fake.HostPower, "output", "load", "q:out"} {
			value := nodeapi.Value{Text: []string{"on", "on", "1000", "5"}[i]}
			k.take(k.nodes[name], reading{seq: uint64(i + 1), changes: []change{
				{Change: nodeapi.Change{Seq: uint64(i + 1), Key: key, Value: value}, at: epoch}}})
		}
	}
	k.settleReadings()
	return k
}

// says has a node that is up say something else.
func says(k *Keeper, enclosure, key, text string) {
	n := k.nodes[enclosure]
	k.take(n, reading{seq: n.seq + 1, changes: []change{
		{Change: nodeapi.Change{Seq: n.seq + 1, Key: key, Value: nodeapi.Value{Text: text}}, at: epoch}}})
}

// What is asked for at each step is not made again while nothing changed, and what was handed out stays as it was.
func TestAStepOnASiteAtRest(t *testing.T) {
	k := up(t, 2)
	at := func() (Edge, Cables) {
		c, _ := k.Cables()
		return k.Edge(), c
	}
	at()
	if got := testing.AllocsPerRun(10, func() { at() }); got != 0 {
		t.Errorf("a look at a site at rest makes %v things", got)
	}
	edge, cables := at()
	read, link, feed := maps.Clone(edge.Read["r0-tray-0"]), cables.Links[0], cables.Enclosures["r0-tray-0"]

	says(k, "r0-tray-0", "load", "2000")
	says(k, "r0-tray-0", fake.HostPower, "off")
	k.nodes["r0-tray-0"].life++
	if _, err := k.model.Apply(facts.Act{Feed: &facts.FeedAct{Feed: "whip-0"}}); err != nil {
		t.Fatal(err)
	}
	now, wired := at()
	want(t, "the node's load now", now.Read["r0-tray-0"]["load"], "2000")
	want(t, "the feed now", now.Facts.Feeds["whip-0"].On, false)
	want(t, "that it was switched", now.Words.Feeds["whip-0"].Asked, 1)
	want(t, "the link now", wired.Links[0].Up, false)
	want(t, "its life now", wired.Enclosures["r0-tray-0"].Life, feed.Life+1)
	want(t, "what was read before", edge.Read["r0-tray-0"], read)
	want(t, "the feed before", edge.Facts.Feeds["whip-0"].On, true)
	want(t, "the words before", edge.Words.Feeds["whip-0"].Asked, 0)
	want(t, "the link before", cables.Links[0], link)
	want(t, "its life before", cables.Enclosures["r0-tray-0"].Life, feed.Life)

	k.Leave("r0-tray-1")
	if e, _ := at(); e.Read["r0-tray-1"] != nil || now.Read["r0-tray-1"] == nil {
		t.Errorf("a node that left is read as %v, and was before as %v", e.Read["r0-tray-1"], now.Read["r0-tray-1"])
	}
}

// A link that is down for another cause than before is told so, though nothing changed that an event is of.
func TestTheCauseOfALinkIsAsItIsNow(t *testing.T) {
	k := up(t, 1)
	of := func() (all []facts.Cause) {
		c, _ := k.Cables()
		for _, l := range c.Links {
			if l.A == "r0-tray-0/nv0" {
				all = l.Why
			}
		}
		return all
	}
	says(k, "r0-tray-0", fake.HostPower, "off")
	k.settleReadings()
	want(t, "off", of(), []facts.Cause{{Enclosure: "r0-tray-0", Cause: facts.CausePower}})
	k.drop("r0-tray-0", epoch)
	want(t, "gone", of(), []facts.Cause{{Enclosure: "r0-tray-0", Cause: facts.CauseGone}})
}

// What is kept of each node is not copied again for every save.
func TestSavesCopyNoNodeThatDidNotChange(t *testing.T) {
	cost := func(racks int) (float64, int) {
		k := up(t, racks)
		k.kept()
		return testing.AllocsPerRun(10, func() { k.kept() }), len(k.nodes)
	}
	few, some := cost(1)
	many, all := cost(8)
	if per := (many - few) / float64(all-some); per > 0.2 {
		t.Errorf("a save makes %v things with %d nodes and %v with %d, %v for each one more", few, some, many, all, per)
	}
	k := up(t, 1)
	was := k.kept().Facts.Gone["r0-tray-0"]
	says(k, "r0-tray-0", fake.HostPower, "off")
	want(t, "what is kept now", k.kept().Facts.Gone["r0-tray-0"][fake.HostPower], "off")
	want(t, "what was kept before", was, facts.Reading{fake.HostPower: "on"})
}
