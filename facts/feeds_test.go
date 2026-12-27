// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"testing"

	"github.com/sineferro/parliament/site"
)

// supplied is demo with a server of two supplies, on a feed and on the bus, and one with a third on that feed too.
func supplied() *site.Site {
	s := demo()
	s.Kinds["server"] = site.Kind{Feeds: []string{"psu-a", "psu-b"}, Load: "watts", ReleasesPerst: site.States{{"host": "on"}}}
	s.Kinds["card"] = site.Kind{Perst: "slot.perst"}
	s.Kinds["big"] = site.Kind{Feeds: []string{"psu-a", "psu-b", "psu-c"}, Load: "watts"}
	s.Feeds["whip-3"] = site.Feed{}
	s.Enclosures["srv"] = site.Enclosure{Kind: "server", From: []string{"whip-3", "bar"}, Need: 1,
		By: map[string]string{"psu-a": "whip-3", "psu-b": "bar"}}
	s.Enclosures["card"] = site.Enclosure{Kind: "card", In: "srv", Need: 1}
	s.Enclosures["big"] = site.Enclosure{Kind: "big", From: []string{"whip-3", "whip-1"}, Need: 1,
		By: map[string]string{"psu-a": "whip-3", "psu-b": "whip-1", "psu-c": "whip-3"}}
	return s
}

func TestFeedsApart(t *testing.T) {
	on := said{"srv", Reading{"host": "on", "watts": "600"}}
	type feeds = map[string]bool
	for _, c := range []struct {
		name  string
		steps []any
		ac    bool
		has   feeds
		perst string
	}{
		{"both", []any{on}, true, feeds{"psu-a": true, "psu-b": true}, PerstReleased},
		{"one feed off", []any{on, feedAct("whip-3", false)}, true, feeds{"psu-a": false, "psu-b": true}, PerstReleased},
		{"the bus down by what feeds it", []any{on, feedAct("whip-1", false), feedAct("whip-2", false)}, true,
			feeds{"psu-a": true, "psu-b": false}, PerstReleased},
		{"both off", []any{on, feedAct("whip-3", false), busAct("bar", true)}, false,
			feeds{"psu-a": false, "psu-b": false}, PerstAsserted},
		{"the first that went is back", []any{on, feedAct("whip-3", false), busAct("bar", true), feedAct("whip-3", true)}, true,
			feeds{"psu-a": true, "psu-b": false}, PerstAsserted},
		{"pulled out with both on", []any{on, pullAct("srv", true)}, false, feeds{"psu-a": false, "psu-b": false}, PerstAsserted},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(supplied())
			do(t, m, c.steps...)
			is, want := m.State().Enclosures["srv"], m.Want("srv")
			same(t, "AC", []bool{is.AC, want.AC}, []bool{c.ac, c.ac})
			same(t, "feeds", is.Feeds, c.has)
			same(t, "feeds that it is told of", want.Feeds, c.has)
			same(t, "what is in it", m.State().Enclosures["card"].Perst, c.perst)
		})
	}
	m := New(supplied())
	same(t, "feeds that the site does not tell apart", []any{m.State().Enclosures["tray-1"].Feeds, m.Want("tray-1").Feeds},
		[]any{map[string]bool(nil), map[string]bool(nil)})
}

func TestChangesOfOneFeed(t *testing.T) {
	told := func(enclosure, key, value string) Change { return Change{Enclosure: enclosure, Key: key, Value: value} }
	m := New(supplied())
	same(t, "the loss of one", do(t, m, feedAct("whip-3", false)), []Change{told("", "feed/whip-3", "off"),
		told("big", "ac/psu-a", "off"), told("big", "ac/psu-c", "off"), told("srv", "ac/psu-a", "off")})
	same(t, "who is told", m.Touched(), []string{"big", "srv"})
	same(t, "the loss of the other", do(t, m, busAct("bar", true))[3:5],
		[]Change{told("srv", "ac", "off"), told("srv", "ac/psu-b", "off")})
}

// A server takes as much by each supply that has power, whoever feeds it.
func TestLoadOfFeedsApart(t *testing.T) {
	for _, c := range []struct {
		name  string
		steps []any
		want  map[string]float64
	}{
		{"by all three", nil, map[string]float64{"whip-1": 300, "whip-3": 600}},
		{"by two of one source", []any{feedAct("whip-1", false)}, map[string]float64{"whip-1": 0, "whip-3": 900}},
		{"by one", []any{feedAct("whip-3", false)}, map[string]float64{"whip-1": 900, "whip-3": 0}},
	} {
		s := supplied()
		delete(s.Enclosures, "srv")
		delete(s.Enclosures, "card")
		m := New(s)
		do(t, m, append([]any{said{"big", Reading{"watts": "900"}}}, c.steps...)...)
		got := map[string]float64{}
		for feed := range c.want {
			got[feed] = m.State().Feeds[feed].Drawn
		}
		same(t, c.name, got, c.want)
	}
}
