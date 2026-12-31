// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/site"
)

// demo is two shelves on a feed each, a bus that either holds up, and two trays and a switch on the bus. The bench has no source.
func demo() *site.Site {
	end := func(enclosure, component string, width int) site.End {
		return site.End{Enclosure: enclosure, Component: component, Width: width}
	}
	from := func(kind string, need int, sources ...string) site.Enclosure {
		return site.Enclosure{Kind: kind, From: sources, Need: need}
	}
	return &site.Site{
		Places: map[string]site.Place{"r1": {Kind: "rack"}, "pan": {Kind: "pan", In: "r1"}},
		Kinds: map[string]site.Kind{
			"tray": {
				Powered: site.States{{"host": "on", "board": "ok"}}, Load: "watts", Leaks: []string{"leak0", "leak1"},
				Ports: map[string]int{"nv0": 4},
			},
			"switch": {Ports: map[string]int{"p0": 2, "p1": 2, "p2": 1, "p3": 2, "eth0": 1}},
			"shelf":  {Delivers: site.States{{"output": "on"}}},
		},
		Feeds: map[string]site.Feed{"whip-1": {}, "whip-2": {}},
		Buses: map[string]site.Bus{"bar": {From: []string{"shelf-1", "shelf-2"}, Need: 1, Capacity: 1000}},
		Loops: map[string]site.Loop{"cdu": {Serves: []string{"tray-1"}}},
		Enclosures: map[string]site.Enclosure{
			"shelf-1": from("shelf", 1, "whip-1"), "shelf-2": from("shelf", 1, "whip-2"),
			"tray-1": from("tray", 1, "bar"), "tray-2": from("tray", 1, "bar"), "sw-1": from("switch", 1, "bar"),
			"bench": from("switch", 1),
		},
		Links: []site.Link{
			{A: end("tray-1", "nv0", 4), B: end("sw-1", "p0", 2), Path: "cartridge"},
			{A: end("tray-2", "nv0", 4), B: end("sw-1", "p1", 2), Path: "cartridge"},
			{A: end("bench", "eth0", 1), B: end("sw-1", "p2", 1)},
		},
	}
}

// nested has one more in the bench, which has a source as little as the bench has, and three in a tray, whose kind says when
// it lets go of the reset, which one of them is not told.
func nested() *site.Site {
	s := demo()
	s.Enclosures["inner"] = site.Enclosure{Kind: "inner", In: "bench", Need: 1}
	s.Enclosures["held"] = site.Enclosure{Kind: "inner", In: "tray-1", Need: 1}
	s.Enclosures["held-too"] = site.Enclosure{Kind: "inner", In: "tray-1", Need: 1}
	s.Enclosures["untold"] = site.Enclosure{Kind: "untold", In: "tray-1", Need: 1}
	s.Kinds["inner"], s.Kinds["untold"] = site.Kind{Perst: "slot.perst"}, site.Kind{}
	tray := s.Kinds["tray"]
	tray.ReleasesPerst = site.States{{"host": "on"}}
	s.Kinds["tray"] = tray
	return s
}

// ring is a bus that feeds one of its own two sources; the other has a feed.
func ring() *site.Site {
	s := demo()
	s.Enclosures = map[string]site.Enclosure{
		"shelf-1": {Kind: "shelf", From: []string{"whip-1"}, Need: 1},
		"shelf-2": {Kind: "shelf", From: []string{"bar"}, Need: 1},
	}
	s.Links = nil
	return s
}

// deep is a feed three levels above a tray, whose three sources are a bus, another bus and a feed, two of them needed.
func deep() *site.Site {
	s := demo()
	s.Feeds["whip-3"] = site.Feed{}
	s.Buses["row"] = site.Bus{From: []string{"plant"}, Need: 1}
	s.Buses["spare"] = site.Bus{From: []string{"shelf-2"}, Need: 1}
	s.Enclosures["plant"] = site.Enclosure{Kind: "shelf", From: []string{"whip-1"}, Need: 1}
	s.Enclosures["shelf-1"] = site.Enclosure{Kind: "shelf", From: []string{"row"}, Need: 1}
	s.Enclosures["tray-1"] = site.Enclosure{Kind: "tray", From: []string{"bar", "spare", "whip-3"}, Need: 2}
	s.Buses["bar"] = site.Bus{From: []string{"shelf-1"}, Need: 1}
	return s
}

func feedAct(name string, on bool) Act    { return Act{Feed: &FeedAct{name, on}} }
func busAct(name string, broken bool) Act { return Act{Bus: &BusAct{name, broken}} }
func pullAct(name string, out bool) Act   { return Act{Enclosure: &EnclosureAct{name, out}} }
func pathAct(path string, out bool) Act   { return Act{Path: &PathAct{path, out}} }
func leakAct(at, size string) Act         { return Act{Leak: &LeakAct{at, size}} }
func moveAct(link, to string) Act         { return Act{Link: &LinkAct{Link: link, To: &to}} }
func lossAct(link string, v float64) Act  { return Act{Link: &LinkAct{Link: link, Loss: &v}} }
func delayAct(link string, d time.Duration) Act {
	return Act{Link: &LinkAct{Link: link, Delay: new(duration.Of(d))}}
}
func plugAct(links ...string) Act    { return Act{Plugged: &PluggedAct{links}} }
func loopAct(name, state string) Act { return Act{Loop: &LoopAct{name, state}} }

func plants(a Act) Act { a.Plant = true; return a }

type said struct {
	by string
	r  Reading
}

type (
	lost    string
	current string // what was read of it last is of after its AC fell
)

// do has the model take steps, each an Act, a said, a lost or a current, and gives what the last one changed.
func do(t *testing.T, m *Model, steps ...any) []Change {
	t.Helper()
	var changes []Change
	for _, step := range steps {
		var err error
		switch s := step.(type) {
		case Act:
			changes, err = m.Apply(s)
		case said:
			changes, err = m.Read(s.by, s.r)
			changes = append(changes, m.Settle()...)
		case lost:
			changes, err = m.Drop(string(s))
		case current:
			changes = m.Confirm(string(s))
		default:
			t.Fatalf("no step: %T", step)
		}
		if err != nil {
			t.Fatalf("%+v: %v", step, err)
		}
	}
	return changes
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
	}
}

var (
	output = func(shelf, text string) said { return said{shelf, Reading{"output": text}} }
	runs   = Reading{"host": "on", "board": "ok"}
)

func TestPower(t *testing.T) {
	members := []string{"sw-1", "tray-1", "tray-2"}
	for _, c := range []struct {
		name  string
		site  func() *site.Site
		steps []any
		dark  []string // the enclosures without AC
		down  []string // the buses that are
	}{
		{"all is on at first", demo, nil, nil, nil},
		{"need 1 of 2 holds with one feed", demo, []any{feedAct("whip-1", false)}, []string{"shelf-1"}, nil},
		{"both feeds out take all but what has no source", demo, []any{feedAct("whip-1", false), feedAct("whip-2", false)},
			[]string{"shelf-1", "shelf-2", "sw-1", "tray-1", "tray-2"}, []string{"bar"}},
		{"a feed back brings all of it back", demo,
			[]any{feedAct("whip-1", false), feedAct("whip-2", false), feedAct("whip-2", true)},
			[]string{"shelf-1"}, nil},
		{"a shelf that has AC and does not deliver", demo, []any{feedAct("whip-1", false), output("shelf-2", "off")},
			append([]string{"shelf-1"}, members...), []string{"bar"}},
		{"a shelf that delivers", demo, []any{feedAct("whip-1", false), output("shelf-2", "on")}, []string{"shelf-1"}, nil},
		{"a reading without the key does not deliver", demo, []any{feedAct("whip-1", false), said{"shelf-2", Reading{}}},
			append([]string{"shelf-1"}, members...), []string{"bar"}},
		{"a lost shelf that said it does not deliver", demo,
			[]any{feedAct("whip-1", false), output("shelf-2", "off"), lost("shelf-2")},
			append([]string{"shelf-1"}, members...), []string{"bar"}},
		{"a lost shelf that said it delivers", demo,
			[]any{feedAct("whip-1", false), output("shelf-2", "off"), output("shelf-2", "on"), lost("shelf-2")},
			[]string{"shelf-1"}, nil},
		{"a lost shelf that said it delivers and has AC again", demo,
			[]any{feedAct("whip-1", false), output("shelf-2", "on"), lost("shelf-2"), feedAct("whip-2", false),
				feedAct("whip-2", true)}, []string{"shelf-1"}, nil},
		{"a lost shelf that was never read", demo, []any{feedAct("whip-1", false), lost("shelf-2")}, []string{"shelf-1"}, nil},
		{"a lost shelf that said it delivers and has no AC", demo,
			[]any{output("shelf-1", "off"), output("shelf-2", "on"), lost("shelf-2"), feedAct("whip-2", false)},
			append([]string{"shelf-2"}, members...), []string{"bar"}},
		{"a lost shelf is back and says otherwise", demo,
			[]any{feedAct("whip-1", false), output("shelf-2", "off"), lost("shelf-2"), output("shelf-2", "on")},
			[]string{"shelf-1"}, nil},
		{"a shelf that says it delivers and has no AC", demo,
			[]any{output("shelf-1", "on"), output("shelf-2", "off"), feedAct("whip-1", false)},
			append([]string{"shelf-1"}, members...), []string{"bar"}},
		{"a broken bus is down whatever feeds it", demo, []any{busAct("bar", true)}, members, []string{"bar"}},
		{"a bus mended while its feeds are out", demo,
			[]any{busAct("bar", true), feedAct("whip-1", false), feedAct("whip-2", false), busAct("bar", false)},
			append([]string{"shelf-1", "shelf-2"}, members...), []string{"bar"}},
		{"feeds back while the bus is broken", demo,
			[]any{busAct("bar", true), feedAct("whip-1", false), feedAct("whip-1", true)}, members, []string{"bar"}},
		{"two causes, the bus mended and the tray still out", demo,
			[]any{pullAct("tray-1", true), busAct("bar", true), busAct("bar", false)}, []string{"tray-1"}, nil},
		{"two causes, a tray pulled and put back while its bus is down", demo,
			[]any{busAct("bar", true), pullAct("tray-1", true), pullAct("tray-1", false)}, members, []string{"bar"}},
		{"one without a source is out as any other", demo, []any{pullAct("bench", true)}, []string{"bench"}, nil},
		{"one in another is out with it", nested, []any{pullAct("bench", true)}, []string{"bench", "inner"}, nil},
		{"one in another is out by itself", nested, []any{pullAct("inner", true)}, []string{"inner"}, nil},
		{"one that was pulled itself is out yet as the other is back", nested,
			[]any{pullAct("inner", true), pullAct("bench", true), pullAct("bench", false)}, []string{"inner"}, nil},
		{"a pulled shelf feeds nothing", demo, []any{pullAct("shelf-1", true), pullAct("shelf-2", true)},
			append([]string{"shelf-1", "shelf-2"}, members...), []string{"bar"}},
		{"need 2 of 3 with two, over a bus and a feed", deep, []any{busAct("bar", true)},
			[]string{"sw-1", "tray-2"}, []string{"bar"}},
		{"need 2 of 3 with one", deep, []any{busAct("bar", true), feedAct("whip-3", false)}, members, []string{"bar"}},
		{"sources of sources come back in one call", deep, []any{feedAct("whip-1", false), feedAct("whip-1", true)}, nil, nil},
		{"sources of sources go in one call", deep, []any{feedAct("whip-3", false), feedAct("whip-1", false)},
			append([]string{"plant", "shelf-1"}, members...), []string{"bar", "row"}},
		{"a ring runs while something feeds it", ring, nil, nil, nil},
		{"a ring does not feed itself", ring, []any{feedAct("whip-1", false)}, []string{"shelf-1", "shelf-2"}, []string{"bar"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(c.site())
			do(t, m, c.steps...)
			s, wants := m.State(), m.Wants()
			var dark, down []string
			for _, name := range sorted(s.Enclosures) {
				if !s.Enclosures[name].AC {
					dark = append(dark, name)
				}
				if wants[name].AC != s.Enclosures[name].AC {
					t.Errorf("%s is wanted with AC %v", name, wants[name].AC)
				}
			}
			for _, name := range sorted(s.Buses) {
				if !s.Buses[name].Up {
					down = append(down, name)
				}
			}
			same(t, "without AC", dark, c.dark)
			same(t, "down", down, c.down)
		})
	}
}

// Whoever watches one that sits in another hears that it went and came with that.
func TestPositionInAnother(t *testing.T) {
	m := New(nested())
	was := m.Wants()
	same(t, "the other is pulled", do(t, m, pullAct("bench", true))[:2],
		[]Change{{Enclosure: "bench", Key: KeyPosition, Value: "out"}, {Enclosure: "inner", Key: KeyPosition, Value: "out"}})
	touches(t, m, was)
	same(t, "it", m.State().Enclosures["inner"], EnclosureState{Out: true})
	same(t, "why it has no link", m.powerless("inner", nil), CausePosition)
	same(t, "what is saved", m.Save().Acts, []Act{pullAct("bench", true)})
	do(t, m, pullAct("bench", false))
	same(t, "it is back", m.State().Enclosures["inner"], EnclosureState{AC: true})
}

// What an enclosure does with the reset of what is in it is told of that, and is what it was read to say last.
func TestPerst(t *testing.T) {
	on, off := said{"tray-1", runs}, said{"tray-1", Reading{"host": "off"}}
	blink := []any{busAct("bar", true), busAct("bar", false)}
	for _, c := range []struct {
		name  string
		steps []any
		is    string
		told  bool // whether the last step gives it as a change
	}{
		{"never read", nil, PerstUnknown, false},
		{"never read, and gone", []any{lost("tray-1")}, PerstUnknown, false},
		{"it runs", []any{on}, PerstReleased, true},
		{"it is off", []any{off}, PerstAsserted, true},
		{"it goes off", []any{on, off}, PerstAsserted, true},
		{"it says nothing of it", []any{on, said{"tray-1", Reading{"board": "ok"}}}, PerstAsserted, true},
		{"it is gone and ran", []any{on, lost("tray-1")}, PerstReleased, false},
		{"it is gone and was off", []any{off, lost("tray-1")}, PerstAsserted, false},
		{"it has no AC, whatever was read last", []any{on, busAct("bar", true)}, PerstAsserted, true},
		{"it has no AC and was never read", []any{busAct("bar", true)}, PerstAsserted, true},
		{"it is pulled out", []any{on, pullAct("tray-1", true)}, PerstAsserted, true},
		{"it has AC again, and what was read is of before", append([]any{on}, blink...), PerstAsserted, false},
		{"so is what is read now", append(append([]any{on}, blink...), on), PerstAsserted, false},
		{"and its node is gone", append(append([]any{on}, blink...), lost("tray-1")), PerstAsserted, false},
		{"it has AC again, and was read since it fell", append(append([]any{on}, blink...), current("tray-1")),
			PerstReleased, true},
		{"it was read while it had none", []any{on, blink[0], off, current("tray-1"), on, blink[1]}, PerstReleased, true},
		{"it was read for the first time as its AC fell", []any{blink[0], on, blink[1]}, PerstAsserted, false},
		{"it lost AC twice", append(append(append([]any{on}, blink...), current("tray-1")), blink...), PerstAsserted, false},
		{"it has AC again and was never read", blink, PerstUnknown, true},
		{"what is in it is pulled out", []any{on, pullAct("held", true)}, PerstReleased, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(nested())
			was, changes := m.Wants(), []Change(nil)
			for i, step := range c.steps {
				if i == len(c.steps)-1 {
					was = m.Wants()
					m.Touched()
				}
				changes = do(t, m, step)
			}
			same(t, "state", m.State().Enclosures["held"].Perst, c.is)
			same(t, "that of the other in it", m.State().Enclosures["held-too"].Perst, c.is)
			same(t, "told", slices.Contains(changes, Change{Enclosure: "held", Key: KeyPerst, Value: c.is}), c.told)
			other := Change{Enclosure: "held-too", Key: KeyPerst, Value: c.is}
			same(t, "told of the other", slices.Contains(changes, other), c.told)
			want := c.is
			if want == PerstUnknown {
				want = ""
			}
			same(t, "want", m.Want("held").Perst, want)
			touches(t, m, was)
			for _, name := range []string{"inner", "untold"} {
				got := []string{m.State().Enclosures[name].Perst, m.Want(name).Perst}
				same(t, "one that is not told, "+name, got, []string{"", ""})
			}
		})
	}
}

func TestLink(t *testing.T) {
	on := said{"tray-1", runs}
	for _, c := range []struct {
		name  string
		steps []any
		why   []Cause
	}{
		{"both ends have power", []any{on}, nil},
		{"an end is not read", nil, []Cause{{"tray-1", CauseUnread}}},
		{"an end is gone", []any{on, lost("tray-1")}, []Cause{{"tray-1", CauseGone}}},
		{"an end is back", []any{lost("tray-1"), on}, nil},
		{"an end is gone that shows no power", []any{on, lost("sw-1")}, []Cause{{"sw-1", CauseGone}}},
		{"one of two keys says otherwise", []any{said{"tray-1", Reading{"host": "on", "board": "bad"}}},
			[]Cause{{"tray-1", CausePower}}},
		{"a key cannot be read", []any{said{"tray-1", Reading{"host": "on"}}}, []Cause{{"tray-1", CausePower}}},
		{"no AC, whatever was read last", []any{on, busAct("bar", true)}, []Cause{{"tray-1", CauseAC}, {"sw-1", CauseAC}}},
		{"AC again, and what was read is of before", []any{on, busAct("bar", true), busAct("bar", false)},
			[]Cause{{"tray-1", CauseUnread}}},
		{"AC again, and read since it fell", []any{on, busAct("bar", true), busAct("bar", false), current("tray-1")}, nil},
		{"the cable is out", []any{on, pathAct("cartridge", true)}, []Cause{{"", CausePath}}},
		{"the cable is back", []any{on, pathAct("cartridge", true), pathAct("cartridge", false)}, nil},
		{"the far end is pulled, and the cable too", []any{on, pullAct("sw-1", true), pathAct("cartridge", true)},
			[]Cause{{"", CausePath}, {"sw-1", CausePosition}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(demo())
			do(t, m, c.steps...)
			same(t, "link", m.State().Links[0],
				LinkState{A: "tray-1/nv0", B: "sw-1/p0", Path: "cartridge", Up: c.why == nil, Why: c.why})
			a, b := 4, 2
			if c.why != nil {
				a, b = 0, 0
			}
			wants := m.Wants()
			same(t, "width at the tray", wants["tray-1"].Ports["nv0"].Width, a)
			same(t, "width at the switch", wants["sw-1"].Ports["p0"].Width, b)
		})
	}
}

// A port may be ready by something of its own, and be so in one of several states.
func TestReadyPort(t *testing.T) {
	for _, c := range []struct {
		name      string
		r         Reading
		own, rest bool // whether the port and the one that goes by the kind have their links
	}{
		{"by the first state", Reading{"os": "up"}, true, false},
		{"by the second", Reading{"mode": "far", "host": "on"}, true, false},
		{"by a part of the second", Reading{"mode": "far"}, false, false},
		{"by none", Reading{"host": "on", "board": "ok"}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := demo()
			tray := s.Kinds["tray"]
			tray.Ready = map[string]site.States{"own": {{"os": "up"}, {"mode": "far", "host": "on"}}}
			tray.Ports = map[string]int{"nv0": 4, "own": 1}
			s.Kinds["tray"] = tray
			s.Links = append(s.Links, site.Link{A: site.End{Enclosure: "tray-1", Component: "own", Width: 1},
				B: site.End{Enclosure: "bench", Component: "p0", Width: 2}})
			m := New(s)
			do(t, m, said{"tray-1", Reading{}})
			same(t, "power at no port", m.Powered("tray-1"), false)
			do(t, m, said{"tray-1", c.r})
			all := m.State().Links
			same(t, "links", []bool{all[3].Up, all[0].Up}, []bool{c.own, c.rest})
			same(t, "power at any port", m.Powered("tray-1"), c.own || c.rest)
		})
	}
}

// An enclosure has power at a port as its ports say, and by what its kind says of all only where one goes by that.
func TestPowered(t *testing.T) {
	on, up := site.States{{"host": "on"}}, site.States{{"os": "up"}}
	one, two := map[string]int{"p0": 1}, map[string]int{"p0": 1, "p1": 1}
	own := map[string]site.States{"p0": up}
	for _, c := range []struct {
		name string
		kind site.Kind
		r    Reading
		is   bool
	}{
		{"no port, and nothing says it", site.Kind{}, nil, true},
		{"no port, by the kind", site.Kind{Powered: on}, Reading{"host": "on"}, true},
		{"no port, not by the kind", site.Kind{Powered: on}, Reading{"host": "off"}, false},
		{"all ports of their own, and nothing of the kind", site.Kind{Ports: one, Ready: own}, Reading{"os": "down"}, false},
		{"all ports of their own, whatever the kind says", site.Kind{Powered: on, Ports: one, Ready: own},
			Reading{"os": "down", "host": "on"}, false},
		{"a port of its own is ready", site.Kind{Powered: on, Ports: two, Ready: own}, Reading{"os": "up", "host": "off"}, true},
		{"the other goes by the kind", site.Kind{Powered: on, Ports: two, Ready: own}, Reading{"os": "down", "host": "on"}, true},
		{"the other has nothing that says so", site.Kind{Ports: two, Ready: own}, Reading{"os": "down"}, true},
	} {
		s := demo()
		s.Kinds["switch"] = c.kind
		s.Links = nil
		m := New(s)
		do(t, m, said{"bench", c.r})
		same(t, c.name, m.Powered("bench"), c.is)
	}
}

// links is each link of a model, in the site's order: whether it is up, how its cable is, and what keeps it down.
func links(m *Model) []string {
	var all []string
	for _, l := range m.State().Links {
		text := word(l.Up, "up", "down")
		if l.To != "" {
			text += " to " + l.To
		}
		if l.Loss != 0 || l.Delay.Duration != 0 {
			text += fmt.Sprintf(" loss %v delay %v", l.Loss, l.Delay)
		}
		for _, why := range l.Why {
			text += " " + why.Enclosure + ":" + why.Cause
		}
		all = append(all, text)
	}
	return all
}

func TestCable(t *testing.T) {
	const one, two = "tray-1/nv0", "tray-2/nv0"
	away, swap := []any{moveAct(one, "bench/p0"), plugAct(one)}, moveAct(one, "sw-1/p1")
	for _, c := range []struct {
		name     string
		steps    []any
		one, two string
	}{
		{"it moves", away[:1], "down to bench/p0 :moving", "up"},
		{"it has moved", away, "up to bench/p0", "up"},
		{"two change places", []any{swap}, "down to sw-1/p1 :moving", "down to sw-1/p0 :moving"},
		{"two have changed places", []any{swap, plugAct(one, two)}, "up to sw-1/p1", "up to sw-1/p0"},
		{"it is where it was", append(away, moveAct(one, "sw-1/p0"), plugAct(one)), "up", "up"},
		{"two are where they were", []any{swap, plugAct(one, two), swap, moveAct(two, "sw-1/p1"), plugAct(one, two)}, "up", "up"},
		{"it goes by the power where it is", append(away, pullAct("sw-1", true)), "up to bench/p0", "down sw-1:out-of-position"},
		{"it is dark where it is", append(away, pullAct("bench", true)), "down to bench/p0 bench:out-of-position", "up"},
		{"the node is gone where it is", append(away, lost("bench")), "down to bench/p0 bench:gone", "up"},
		{"its path is pulled as it moves", append(away[:1:1], pathAct("cartridge", true), plugAct(one)),
			"down to bench/p0 :path-out", "down :path-out"},
		{"its path is back before the plug is in", append(away[:1:1], pathAct("cartridge", true), pathAct("cartridge", false)),
			"down to bench/p0 :moving", "up"},
		{"a second move begins anew", append(away[:1:1], moveAct(one, "bench/p3"), plugAct(one)),
			"down to bench/p3 :moving", "up"},
		{"a second move ends", append(away[:1:1], moveAct(one, "bench/p3"), plugAct(one), plugAct(one)), "up to bench/p3", "up"},
		{"a second move leaves the other alone", []any{swap, moveAct(one, "bench/p0"), plugAct(one, two)},
			"down to bench/p0 :moving", "up to sw-1/p0"},
		{"a move to a port that another moves to", []any{moveAct(one, "bench/p0"), moveAct(two, "bench/p0"), plugAct(one)},
			"down to sw-1/p1 :moving", "down to bench/p0 :moving"},
		{"loss and delay go with it", append([]any{lossAct(one, 1), delayAct(one, time.Second/2)}, away...),
			"up to bench/p0 loss 1 delay 500ms", "up"},
		{"loss and delay end", []any{lossAct(one, 1), delayAct(one, 1), lossAct(one, 0), delayAct(one, 0)}, "up", "up"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(demo())
			do(t, m, append([]any{said{"tray-1", runs}, said{"tray-2", runs}}, c.steps...)...)
			same(t, "links", links(m)[:2], []string{c.one, c.two})
			same(t, "what is worked out again", m.settle(), []Change(nil))
		})
	}
}

// A port has a link where a plug is in it, and none before, after and where no cable ever was.
func TestPortsFollowThePlugs(t *testing.T) {
	m := New(demo())
	ports := func(what string, tray, was, is int) {
		t.Helper()
		wants := m.Wants()
		same(t, what, []int{wants["tray-1"].Ports["nv0"].Width, wants["sw-1"].Ports["p0"].Width,
			wants["bench"].Ports["p0"].Width}, []int{tray, was, is})
		if port, told := wants["bench"].Ports["p3"]; !told || port != (Port{Out: true}) {
			t.Errorf("%s: a port without a cable is wanted as %+v, %v", what, port, told)
		}
	}
	peers := func(what, was, is string) {
		t.Helper()
		same(t, what, []string{m.Peer("sw-1", "p0"), m.Peer("bench", "p0"), m.Peer("tray-1", "nv0")},
			[]string{was, is, "bench"})
	}
	do(t, m, said{"tray-1", runs})
	ports("before", 4, 2, 0)
	do(t, m, moveAct("tray-1/nv0", "bench/p0"))
	ports("in two hands", 0, 0, 0)
	do(t, m, plugAct("tray-1/nv0"))
	ports("after", 4, 0, 2)
	peers("the other ends", "", "tray-1")
	same(t, "its ends", m.Ends("tray-1/nv0"), []string{"tray-1", "bench"})

	cable := func(what string, steps []any, want Port) {
		t.Helper()
		m := New(demo())
		do(t, m, append([]any{said{"tray-1", runs}}, steps...)...)
		same(t, what, m.Want("tray-1").Ports["nv0"], want)
	}
	cable("a cable that is in", nil, Port{Width: 4})
	cable("a plug that is out", []any{moveAct("tray-1/nv0", "bench/p0")}, Port{Out: true})
	cable("a path that is out", []any{pathAct("cartridge", true)}, Port{Out: true})
	cable("a far end without power", []any{pullAct("sw-1", true)}, Port{Dark: true})
	cable("both", []any{pullAct("sw-1", true), pathAct("cartridge", true)}, Port{Out: true, Dark: true})
}

// A cable that is narrower than its ports keeps that wherever its plug goes, and what it changes places with keeps its own.
func TestNarrowCable(t *testing.T) {
	s := demo()
	s.Links[0].A.Width, s.Links[0].B.Width = 1, 1
	m := New(s)
	do(t, m, said{"tray-1", runs})
	do(t, m, said{"tray-2", runs})
	if w := m.Wants(); w["tray-1"].Ports["nv0"].Width != 1 ||
		w["sw-1"].Ports["p0"].Width != 1 || w["sw-1"].Ports["p1"].Width != 2 {
		t.Errorf("at first %v, %v", w["tray-1"].Ports, w["sw-1"].Ports)
	}
	do(t, m, moveAct("tray-1/nv0", "sw-1/p1"))
	do(t, m, plugAct("tray-1/nv0", "tray-2/nv0"))
	if w := m.Wants(); w["tray-1"].Ports["nv0"].Width != 1 ||
		w["sw-1"].Ports["p1"].Width != 1 || w["sw-1"].Ports["p0"].Width != 2 {
		t.Errorf("after they change places %v, %v", w["tray-1"].Ports, w["sw-1"].Ports)
	}
	if _, err := m.Apply(moveAct("tray-1/nv0", "sw-1/p2")); !errors.Is(err, ErrValue) {
		t.Errorf("a port that is as narrow as the cable, and not as wide as the one it was in, gives %v", err)
	}
}

func TestMoves(t *testing.T) {
	m := New(demo())
	for _, c := range []struct {
		act  Act
		want []string
	}{
		{moveAct("tray-1/nv0", "bench/p0"), []string{"tray-1/nv0"}},
		{moveAct("tray-1/nv0", "sw-1/p1"), []string{"tray-1/nv0", "tray-2/nv0"}},
		{moveAct("tray-1/nv0", "sw-1/p0"), nil},
		{lossAct("tray-1/nv0", 1), nil},
		{pathAct("cartridge", true), nil},
	} {
		same(t, fmt.Sprintf("%+v", c.act.Link), m.Moves(c.act), c.want)
	}
}

func TestPath(t *testing.T) {
	up := func(m *Model) (up []bool) {
		for _, l := range m.State().Links {
			up = append(up, l.Up)
		}
		return up
	}
	m := New(demo())
	do(t, m, said{"tray-1", runs}, said{"tray-2", runs}, pathAct("cartridge", true))
	same(t, "with the shared path out", up(m), []bool{false, false, true})
	do(t, m, pathAct("cartridge", false), pathAct("bench/eth0", true))
	same(t, "with the path of one link out", up(m), []bool{true, true, false})
	same(t, "paths", m.State().Paths, map[string]PathState{"cartridge": {}, "bench/eth0": {Out: true}})
}

func TestACableWithBothEndsAtOne(t *testing.T) {
	s := demo()
	s.Links = append(s.Links, site.Link{A: site.End{Enclosure: "bench", Component: "p0", Width: 2},
		B: site.End{Enclosure: "bench", Component: "p1", Width: 2}})
	m := New(s)
	do(t, m, Act{Enclosure: &EnclosureAct{Enclosure: "bench", Out: true}})
	links := m.State().Links
	same(t, "why", links[len(links)-1].Why, []Cause{{Enclosure: "bench", Cause: CausePosition}})
}

func TestLeak(t *testing.T) {
	for _, c := range []struct{ at, size, tray string }{
		{"tray-1", LeakNone, "ok"},
		{"tray-1", LeakSmall, "warning"},
		{"tray-1", LeakLarge, "critical"},
		{"pan", LeakLarge, "ok"},
	} {
		t.Run(c.at+" "+c.size, func(t *testing.T) {
			m := New(demo())
			do(t, m, leakAct(c.at, LeakSmall), leakAct(c.at, c.size))
			wants := m.Wants()
			same(t, "detectors there", wants["tray-1"].Conditions, map[string]string{"leak0": c.tray, "leak1": c.tray})
			same(t, "detectors elsewhere", wants["tray-2"].Conditions, map[string]string{"leak0": "ok", "leak1": "ok"})
			leaks := map[string]string{c.at: c.size}
			if c.size == LeakNone {
				leaks = map[string]string{}
			}
			same(t, "leaks", m.State().Leaks, leaks)
		})
	}
}

func TestLoop(t *testing.T) {
	s := demo()
	tray := s.Kinds["tray"]
	tray.Flows = []string{"flow0"}
	s.Kinds["tray"], s.Loops["door"] = tray, site.Loop{Serves: []string{"tray-1"}}
	m := New(s)
	flow := func(when, want string) {
		t.Helper()
		same(t, when, m.Wants()["tray-1"].Conditions, map[string]string{"leak0": "ok", "leak1": "ok", "flow0": want})
		same(t, when+", one on no loop", m.Wants()["tray-2"].Conditions["flow0"], "ok")
	}
	flow("at first", "ok")
	do(t, m, loopAct("cdu", LoopLost), loopAct("door", LoopIsolated))
	same(t, "loops", m.State().Loops, map[string]LoopState{"cdu": {LoopLost}, "door": {LoopIsolated}})
	flow("with both off", "critical")
	do(t, m, loopAct("cdu", LoopOK))
	flow("with one isolated", "critical")
	do(t, m, loopAct("door", LoopOK))
	flow("with both back", "ok")
}

// Somebody's word about a feed or a loop, and what the plant has it as, are kept apart: neither undoes the other.
func TestWhatThePlantHasIt(t *testing.T) {
	type is struct {
		on, byPlant bool
		asked       int
	}
	for _, c := range []struct {
		name  string
		vain  bool // whether it would have no power
		steps []Act
		want  is
	}{
		{"at first", false, nil, is{on: true}},
		{"switched off", false, []Act{feedAct("whip-1", false)}, is{asked: 1}},
		{"dark", false, []Act{plants(feedAct("whip-1", false))}, is{byPlant: true}},
		{"dark and back", false, []Act{plants(feedAct("whip-1", false)), plants(feedAct("whip-1", true))}, is{on: true}},
		{"dark and then switched off", false, []Act{plants(feedAct("whip-1", false)), feedAct("whip-1", false)}, is{asked: 1}},
		{"dark and then switched on", false, []Act{plants(feedAct("whip-1", false)), feedAct("whip-1", true)},
			is{on: true, asked: 1}},
		{"switched off and then dark", false, []Act{feedAct("whip-1", false), plants(feedAct("whip-1", false))}, is{asked: 1}},
		{"switched on with none before it", true, []Act{feedAct("whip-1", false), feedAct("whip-1", true)},
			is{byPlant: true, asked: 2}},
		{"switched off, and on in the plant", false, []Act{feedAct("whip-1", false), plants(feedAct("whip-1", true))},
			is{on: true, asked: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(demo())
			m.Powerless(func(a Act) bool {
				return c.vain && (a.Feed != nil && a.Feed.Feed == "whip-1" || a.Loop != nil && a.Loop.Loop == "cdu")
			})
			for _, a := range c.steps {
				do(t, m, a, Act{Loop: &LoopAct{"cdu", word(a.Feed.On, LoopOK, LoopLost)}, Plant: a.Plant})
			}
			s, w := m.State(), m.Words()
			f, l := w.Feeds["whip-1"], w.Loops["cdu"]
			same(t, "the feed", is{s.Feeds["whip-1"].On, f.ByPlant, f.Asked}, c.want)
			same(t, "the loop", is{s.Loops["cdu"].State == LoopOK, l.ByPlant, l.Asked}, c.want)
			same(t, "the AC of what hangs on it", m.State().Enclosures["shelf-1"].AC, c.want.on)
		})
	}
}

func TestLoad(t *testing.T) {
	watts := func(name, text string) said { return said{name, Reading{"watts": text}} }
	two := []any{watts("tray-1", "600"), watts("tray-2", "300.5")}
	for _, c := range []struct {
		name  string
		site  func(*site.Site)
		steps []any
		of    string
		want  Supply
		share map[string]float64
	}{
		{"the members' sum, in equal shares", nil, two, "bar",
			Supply{900.5, 1000, false, []string{"sw-1"}}, map[string]float64{"shelf-1": 450.25, "shelf-2": 450.25}},
		{"one that does not deliver has no share", nil, append(two, output("shelf-1", "off")), "bar",
			Supply{900.5, 1000, false, []string{"sw-1"}}, map[string]float64{"shelf-2": 900.5}},
		{"over what is stated", nil, append(two, watts("tray-2", "400.5")), "bar",
			Supply{1000.5, 1000, true, []string{"sw-1"}}, map[string]float64{"shelf-1": 500.25, "shelf-2": 500.25}},
		{"at what is stated", nil, append(two, watts("tray-2", "400")), "bar",
			Supply{1000, 1000, false, []string{"sw-1"}}, map[string]float64{"shelf-1": 500, "shelf-2": 500}},
		{"parts that come to what is stated and the last bit of a float", func(s *site.Site) {
			s.Buses["bar"] = site.Bus{From: []string{"shelf-1"}, Need: 1, Capacity: 0.3}
		}, []any{watts("tray-1", "0.1"), watts("tray-2", "0.2")}, "bar",
			Supply{0.30000000000000004, 0.3, false, []string{"sw-1"}}, map[string]float64{"shelf-1": 0.30000000000000004}},
		{"one that says it draws nothing", nil, []any{watts("tray-1", "0"), watts("tray-2", "2")}, "bar",
			Supply{2, 1000, false, []string{"sw-1"}}, map[string]float64{"shelf-1": 1, "shelf-2": 1}},
		{"no capacity stated", func(s *site.Site) { s.Buses["bar"] = site.Bus{From: []string{"shelf-1"}, Need: 1} }, two, "bar",
			Supply{900.5, 0, false, []string{"sw-1"}}, map[string]float64{"shelf-1": 900.5}},
		{"one without AC draws nothing and is not named", nil, append(two, pullAct("tray-1", true), pullAct("sw-1", true)), "bar",
			Supply{300.5, 1000, false, nil}, map[string]float64{"shelf-1": 150.25, "shelf-2": 150.25}},
		{"a bus that is down", nil, append(two, busAct("bar", true)), "bar",
			Supply{0, 1000, false, nil}, map[string]float64{"shelf-1": 0, "shelf-2": 0}},
		{"one whose node is gone is named, whatever it said", nil, append(two, lost("tray-1")), "bar",
			Supply{300.5, 1000, false, []string{"sw-1", "tray-1"}}, map[string]float64{"shelf-1": 150.25, "shelf-2": 150.25}},
		{"what is no number", nil, []any{watts("tray-1", "NaN"), watts("tray-2", "many")}, "bar",
			Supply{0, 1000, false, []string{"sw-1", "tray-1", "tray-2"}}, map[string]float64{"shelf-1": 0, "shelf-2": 0}},
		{"what nothing can draw", nil, []any{watts("tray-1", "1e308"), watts("tray-2", "-300")}, "bar",
			Supply{0, 1000, false, []string{"sw-1", "tray-1", "tray-2"}}, map[string]float64{"shelf-1": 0, "shelf-2": 0}},
		{"a feed is not told what a shelf takes", nil, two, "whip-1", Supply{0, 0, false, []string{"shelf-1"}}, nil},
		{"a load is split between the sources that give power", func(s *site.Site) {
			s.Feeds["whip-1"] = site.Feed{Capacity: 200}
			s.Enclosures["tray-1"] = site.Enclosure{Kind: "tray", From: []string{"whip-1", "whip-2", "bar"}, Need: 1}
		}, append(two, busAct("bar", true)), "whip-1", Supply{300, 200, true, []string{"shelf-1"}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := demo()
			if c.site != nil {
				c.site(s)
			}
			m := New(s)
			do(t, m, c.steps...)
			state := m.State()
			if c.share == nil {
				same(t, "feed", state.Feeds[c.of].Supply, c.want)
				return
			}
			same(t, "bus", state.Buses[c.of].Supply, c.want)
			same(t, "shares", state.Buses[c.of].Shares, c.share)
		})
	}
}

func TestShare(t *testing.T) {
	both := []any{said{"tray-1", Reading{"watts": "600"}}, said{"tray-2", Reading{"watts": "300"}}}
	for _, c := range []struct {
		name  string
		site  func(*site.Site)
		steps []any
		watts float64
		known bool
	}{
		{"half of it", nil, both, 450, true},
		{"all of it", nil, append(both, output("shelf-2", "off")), 900, true},
		{"one that does not deliver", nil, append(both, output("shelf-1", "off")), 0, true},
		{"one without AC", nil, append(both, feedAct("whip-1", false)), 0, true},
		{"nobody said anything", nil, nil, 0, false},
		{"one that does not deliver to who said nothing", nil, []any{output("shelf-1", "off")}, 0, true},
		{"nobody draws", nil, []any{pullAct("tray-1", true), pullAct("tray-2", true), pullAct("sw-1", true)}, 0, true},
		{"of two buses", func(s *site.Site) {
			s.Buses["second"] = site.Bus{From: []string{"shelf-1"}, Need: 1}
			s.Enclosures["tray-2"] = site.Enclosure{Kind: "tray", From: []string{"second"}, Need: 1}
		}, both, 600, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := demo()
			if c.site != nil {
				c.site(s)
			}
			m := New(s)
			do(t, m, c.steps...)
			if watts, known := m.Share("shelf-1"); watts != c.watts || known != c.known {
				t.Errorf("its share is %v, known %v; want %v, %v", watts, known, c.watts, c.known)
			}
		})
	}
}

func TestChanges(t *testing.T) {
	ready := []any{said{"tray-1", runs}, said{"tray-2", runs}}
	told := func(enclosure, key, value string) Change { return Change{Enclosure: enclosure, Key: key, Value: value} }
	for _, c := range []struct {
		name  string
		steps []any
		want  []Change
	}{
		{"an act's own fact, then what followed", append(ready, feedAct("whip-1", false), feedAct("whip-2", false)), []Change{
			told("", "feed/whip-2", "off"), told("", "bus/bar", "down"),
			told("shelf-2", "ac", "off"), told("sw-1", "ac", "off"),
			told("tray-1", "ac", "off"), told("tray-2", "ac", "off"),
			told("", "link/tray-1/nv0", "down"), told("", "link/tray-2/nv0", "down"), told("", "link/bench/eth0", "down"),
		}},
		{"a bus broken with nothing on it",
			[]any{pullAct("tray-1", true), pullAct("tray-2", true), pullAct("sw-1", true), busAct("bar", true)},
			[]Change{told("", "bus-broken/bar", "true"), told("", "bus/bar", "down")}},
		{"a reading", ready[:1], []Change{told("", "link/tray-1/nv0", "up")}},
		{"a reading lost", append(ready, lost("tray-2")), []Change{told("", "link/tray-2/nv0", "down")}},
		{"a reading lost at the end of several links", append(ready, lost("sw-1")), []Change{
			told("", "link/tray-1/nv0", "down"), told("", "link/tray-2/nv0", "down"), told("", "link/bench/eth0", "down")}},
		{"over", []any{said{"tray-1", Reading{"watts": "1001"}}}, []Change{told("", "bus-over/bar", "true")}},
		{"an enclosure pulled", append(ready, pullAct("tray-1", true)),
			[]Change{told("tray-1", "position", "out"), told("tray-1", "ac", "off"), told("", "link/tray-1/nv0", "down")}},
		{"a path pulled", append(ready[:1:1], pathAct("cartridge", true)),
			[]Change{told("", "path/cartridge", "out"), told("", "link/tray-1/nv0", "down")}},
		{"a cable's loss", append(ready, lossAct("tray-1/nv0", 0.25)),
			[]Change{{"", "link/tray-1/nv0", "up", Cable{Loss: 0.25}}}},
		{"a link that goes down keeps its cable's loss", append(ready, lossAct("tray-1/nv0", 0.25), lost("tray-1")),
			[]Change{{"", "link/tray-1/nv0", "down", Cable{Loss: 0.25}}}},
		{"a swap", append(ready, moveAct("tray-1/nv0", "sw-1/p1")), []Change{
			{"", "link/tray-1/nv0", "down", Cable{To: "sw-1/p1"}}, {"", "link/tray-2/nv0", "down", Cable{To: "sw-1/p0"}}}},
		{"a plug that is in", append(ready, moveAct("tray-1/nv0", "bench/p0"), plugAct("tray-1/nv0")),
			[]Change{{"", "link/tray-1/nv0", "up", Cable{To: "bench/p0"}}}},
		{"a move to where the plug is", append(ready, moveAct("tray-1/nv0", "sw-1/p0")), nil},
		{"a loop", []any{loopAct("cdu", LoopIsolated)}, []Change{told("", "loop/cdu", "isolated")}},
		{"a leak at an enclosure", []any{leakAct("tray-1", LeakSmall)}, []Change{told("tray-1", "leak", "small")}},
		{"a leak at a place", []any{leakAct("pan", LeakLarge)}, []Change{told("", "leak/pan", "large")}},
		{"an act again", []any{busAct("bar", true), busAct("bar", true)}, nil},
		{"an act that holds from the start", []any{leakAct("pan", LeakNone)}, nil},
	} {
		t.Run(c.name, func(t *testing.T) { same(t, "changes", do(t, New(demo()), c.steps...), c.want) })
	}
}

func TestRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		act  Act
		want error
	}{
		{"nothing", Act{}, ErrAct},
		{"a bus by the plant", plants(busAct("bar", true)), ErrAct},
		{"two at once", Act{Feed: &FeedAct{"whip-1", false}, Bus: &BusAct{"bar", true}}, ErrAct},
		{"a feed", feedAct("bar", false), ErrUnknown},
		{"a bus", busAct("whip-1", true), ErrUnknown},
		{"a loop", loopAct("r1", LoopLost), ErrUnknown},
		{"a path", pathAct("", true), ErrUnknown},
		{"a place", leakAct("cdu", LeakLarge), ErrUnknown},
		{"an enclosure", pullAct("r1", true), ErrUnknown},
		{"a link", lossAct("sw-1/p0", 1), ErrUnknown},
		{"no port", moveAct("tray-1/nv0", "sw-1/p9"), ErrUnknown},
		{"a port of no enclosure", moveAct("tray-1/nv0", "r1/p0"), ErrUnknown},
		{"a port of another width", moveAct("tray-1/nv0", "sw-1/p2"), ErrValue},
		{"a port that a link's first end is in", moveAct("bench/eth0", "bench/eth0"), ErrTaken},
		{"nothing of a link", Act{Link: &LinkAct{Link: "tray-1/nv0"}}, ErrAct},
		{"two things of a link", Act{Link: &LinkAct{Link: "tray-1/nv0", Loss: new(0.5), Delay: new(duration.Duration)}}, ErrAct},
		{"a loss below none", lossAct("tray-1/nv0", -0.1), ErrValue},
		{"a loss of more than all", lossAct("tray-1/nv0", 1.1), ErrValue},
		{"a loss that is no number", lossAct("tray-1/nv0", math.NaN()), ErrValue},
		{"a delay before now", delayAct("tray-1/nv0", -1), ErrValue},
		{"a delay without end", delayAct("tray-1/nv0", time.Hour+1), ErrValue},
		{"a plug that is not out", plugAct("tray-1/nv0"), ErrValue},
		{"a state", loopAct("cdu", "off"), ErrValue},
		{"a size", leakAct("tray-1", ""), ErrValue},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := New(demo())
			before := m.State()
			if err := m.Check(c.act); !errors.Is(err, c.want) {
				t.Errorf("a check says %v, want %v", err, c.want)
			}
			if changes, err := m.Apply(c.act); !errors.Is(err, c.want) || changes != nil {
				t.Errorf("got %v and %v, want %v", changes, err, c.want)
			}
			same(t, "state", m.State(), before)
		})
	}
	m := New(demo())
	if _, err := m.Read("r1", Reading{}); !errors.Is(err, ErrUnknown) {
		t.Errorf("a reading of no enclosure: %v", err)
	}
	if _, err := m.Drop("r1"); !errors.Is(err, ErrUnknown) {
		t.Errorf("no enclosure lost: %v", err)
	}
}

func TestACheckDoesNothing(t *testing.T) {
	m := New(demo())
	do(t, m, moveAct("tray-1/nv0", "bench/p0"))
	before, saved := m.State(), m.Save()
	m.Touched()
	for _, a := range []Act{feedAct("whip-1", false), busAct("bar", true), pullAct("tray-1", true), pathAct("cartridge", true),
		leakAct("pan", LeakLarge), moveAct("tray-2/nv0", "sw-1/p0"), lossAct("tray-1/nv0", 1),
		delayAct("tray-1/nv0", time.Duration(MaxDelay)), plugAct("tray-1/nv0"), loopAct("cdu", LoopLost)} {
		if err := m.Check(a); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	same(t, "state", m.State(), before)
	same(t, "what is saved", m.Save(), saved)
	same(t, "touched", m.Touched(), []string(nil))
}

func TestKeys(t *testing.T) {
	s := demo()
	on := site.States{{"output": "on"}}
	s.Kinds["shelf"] = site.Kind{Powered: on, Load: "input", Delivers: on}
	got := New(s).Keys()
	same(t, "a tray's", got["tray-1"], []string{"board", "host", "watts"})
	same(t, "one's that has others in it", New(nested()).Keys()["tray-1"], []string{"board", "host", "watts"})
	same(t, "a shelf's, a key that serves twice once", got["shelf-1"], []string{"input", "output"})
	if keys, ok := got["bench"]; !ok || len(keys) != 0 {
		t.Errorf("one that nothing is read of: %v, %v", keys, ok)
	}
}

// A caller may go on to use the map it gave for a reading.
func TestReadingIsKept(t *testing.T) {
	m := New(demo())
	r := maps.Clone(runs)
	do(t, m, said{"tray-1", r})
	r["host"] = "off"
	do(t, m, pathAct("cartridge", false))
	if !m.State().Links[0].Up {
		t.Error("the link follows the caller's map")
	}
}

func TestStateJSON(t *testing.T) {
	s := demo()
	s.Enclosures = map[string]site.Enclosure{"shelf-1": s.Enclosures["shelf-1"], "tray-1": s.Enclosures["tray-1"]}
	s.Buses["bar"] = site.Bus{From: []string{"shelf-1"}, Need: 1, Capacity: 100}
	s.Links = []site.Link{{A: s.Links[0].A, B: site.End{Enclosure: "shelf-1", Component: "p0", Width: 1}, Path: "cartridge"}}
	m := New(s)
	s.Kinds["shelf"] = site.Kind{Delivers: s.Kinds["shelf"].Delivers, Ports: map[string]int{"p0": 1, "p1": 1}}
	do(t, m, said{"tray-1", Reading{"watts": "50"}}, leakAct("pan", LeakSmall), moveAct("tray-1/nv0", "shelf-1/p1"),
		lossAct("tray-1/nv0", 0.01), delayAct("tray-1/nv0", 2*time.Millisecond))
	got, err := json.Marshal(m.State())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"feeds":{"whip-1":{"on":true,"drawn":0,"over":false,"unread":["shelf-1"]},` +
		`"whip-2":{"on":true,"drawn":0,"over":false}},` +
		`"buses":{"bar":{"up":true,"broken":false,"drawn":50,"capacity":100,"over":false,"shares":{"shelf-1":50}}},` +
		`"loops":{"cdu":{"state":"ok"}},"paths":{"cartridge":{"out":false}},` +
		`"links":[{"a":"tray-1/nv0","b":"shelf-1/p0","path":"cartridge","up":false,` +
		`"why":[{"cause":"moving"},{"enclosure":"tray-1","cause":"no-power"}],"to":"shelf-1/p1","loss":0.01,"delay":"2ms"}],` +
		`"leaks":{"pan":"small"},` +
		`"enclosures":{"shelf-1":{"ac":true,"out":false},"tray-1":{"ac":true,"out":false}}}`
	if string(got) != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

// What a model holds depends on the last act on each fact, the last reading of each node, whether it is gone since and whether
// its AC fell since, and on nothing before them.
func TestOnlyTheLastCounts(t *testing.T) {
	for _, build := range []func() *site.Site{demo, deep, ring, nested} {
		for seed := range uint64(4) {
			r := rand.New(rand.NewPCG(seed, 1))
			s := build()
			s.Kinds["shelf"] = site.Kind{Delivers: site.States{{"output": "on"}}, Load: "watts"}
			s.Feeds["whip-1"] = site.Feed{Capacity: 500}
			if seed%2 == 1 {
				shake(r, s)
			}
			m := New(s)
			final := map[string]any{} // the last step on each fact and node
			for range 60 {
				about, step := random(r, s)
				if r.IntN(6) == 0 {
					do(t, m, current(sorted(s.Enclosures)[r.IntN(len(s.Enclosures))]))
				}
				before, wanted := slices.Clone(m.facts), m.Wants()
				m.Touched()
				changes := do(t, m, step)
				touches(t, m, wanted)
				if _, ok := step.(said); ok {
					delete(final, about+", then gone")
				}
				final[about] = step
				fresh := New(s)
				for _, about := range sorted(final) {
					do(t, fresh, final[about])
				}
				fresh.facts, fresh.outdated = before, maps.Clone(m.outdated) // a replay loses AC in another order
				fresh.asked = m.asked                                        // and acts less often
				same(t, "changes", changes, fresh.settle())                  // all of it worked out again
				same(t, "facts", m.facts, fresh.facts)
				same(t, "wants", m.Wants(), fresh.Wants())
				same(t, "state", m.State(), fresh.State())
				same(t, "shares", m.shares(), fresh.shares())
				if t.Failed() {
					t.Fatalf("seed %d, after %+v", seed, final)
				}
			}
		}
	}
}

// What many readings come to is what each of them does, one after another.
func TestSettleForManyReadings(t *testing.T) {
	readings := []said{{"shelf-1", Reading{"output": "off"}}, {"tray-1", runs}, {"shelf-2", Reading{"output": "off"}},
		{"shelf-1", Reading{"output": "on"}}, {"tray-2", runs}, {"shelf-1", Reading{"output": "off"}}}
	s := demo()
	s.Kinds["shelf"] = site.Kind{Delivers: site.States{{"output": "on"}}}
	m, each := New(s), New(s)
	before := m.Wants()
	given := 0
	for _, r := range readings {
		do(t, each, r)
		changes, err := m.Read(r.by, r.r)
		if err != nil {
			t.Fatal(err)
		}
		if given += len(changes); m.State().Buses["bar"].Up != true {
			t.Errorf("the bus is down before anything settles")
		}
	}
	if changes := m.Settle(); len(changes) == 0 {
		t.Error("nothing changed")
	}
	same(t, "facts", m.facts, each.facts)
	same(t, "wants", m.Wants(), each.Wants())
	touches(t, m, before)
	same(t, "what changes once more", m.Settle(), []Change(nil))
}

// touches holds what is touched to those whose Want is another than before.
func touches(t *testing.T, m *Model, before map[string]Want) {
	t.Helper()
	touched := m.Touched()
	for name, want := range m.Wants() {
		if !reflect.DeepEqual(want, before[name]) && !slices.Contains(touched, name) {
			t.Errorf("%s is to hold something else, and only %q are touched", name, touched)
		}
	}
	same(t, "touched since", m.Touched(), []string(nil))
}

// shake gives a site other sources, needs, capacities and links, of the same names.
func shake(r *rand.Rand, s *site.Site) {
	some := func(of []string) []string {
		r.Shuffle(len(of), func(i, j int) { of[i], of[j] = of[j], of[i] })
		return of[:1+r.IntN(min(3, len(of)))]
	}
	enclosures := sorted(s.Enclosures)
	for _, name := range enclosures {
		from := some(slices.Concat(sorted(s.Feeds), sorted(s.Buses)))
		s.Enclosures[name] = site.Enclosure{Kind: s.Enclosures[name].Kind, In: s.Enclosures[name].In, From: from,
			Need: 1 + r.IntN(len(from))}
		if e := s.Enclosures[name]; r.IntN(3) == 0 {
			e.Need, e.By = 1, map[string]string{"twin": from[0]}
			for i, source := range from {
				e.By["psu-"+strconv.Itoa(i)] = source
			}
			s.Enclosures[name] = e
		}
	}
	for _, name := range sorted(s.Buses) {
		from := some(slices.Clone(enclosures))
		s.Buses[name] = site.Bus{From: from, Need: 1 + r.IntN(len(from)), Capacity: float64(r.IntN(3) * 400)}
	}
	for i := range 8 {
		ends := some(slices.Clone(enclosures))
		port := "x" + strconv.Itoa(i)
		s.Links = append(s.Links, site.Link{Path: []string{"", "loom"}[r.IntN(2)],
			A: site.End{Enclosure: ends[0], Component: port, Width: 1},
			B: site.End{Enclosure: ends[len(ends)-1], Component: port + "b", Width: 2}})
	}
}

// random is a step, and what it is about.
func random(r *rand.Rand, s *site.Site) (string, any) {
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	is := r.IntN(2) == 0
	enclosure := pick(sorted(s.Enclosures)...)
	switch r.IntN(9) {
	case 0:
		name := pick(sorted(s.Feeds)...)
		return "feed " + name, feedAct(name, is)
	case 1:
		name := pick(sorted(s.Buses)...)
		return "bus " + name, busAct(name, is)
	case 2:
		return "loop", loopAct("cdu", pick(LoopOK, LoopLost, LoopIsolated))
	case 3:
		if len(s.Links) > 0 {
			path := PathOf(s.Links[r.IntN(len(s.Links))])
			return "path " + path, pathAct(path, is)
		}
		fallthrough
	case 4:
		return "pull " + enclosure, pullAct(enclosure, is)
	case 5:
		at := pick(slices.Concat(sorted(s.Places), sorted(s.Enclosures))...)
		return "leak " + at, leakAct(at, pick(LeakNone, LeakSmall, LeakLarge))
	case 6:
		if len(s.Links) > 0 {
			link, v := nameOf(s.Links[r.IntN(len(s.Links))]), float64(r.IntN(3))/2
			if is {
				return "loss " + link, lossAct(link, v)
			}
			return "delay " + link, delayAct(link, time.Duration(v*float64(time.Second)))
		}
		fallthrough
	case 7:
		return "read " + enclosure + ", then gone", lost(enclosure) // which leaves what was read last
	default:
		return "read " + enclosure, said{enclosure, Reading{
			"host": pick("on", "on", "off"), "board": "ok", "output": pick("on", "on", "off"),
			"watts": pick("100", "700", "none"),
		}}
	}
}

// shares is the Share of every enclosure, nil for one that is not known.
func (m *Model) shares() map[string]any {
	shares := map[string]any{}
	for name := range m.site.Enclosures {
		shares[name] = nil
		if watts, known := m.Share(name); known {
			shares[name] = watts
		}
	}
	return shares
}

// Wants is what every enclosure's node should be made to hold.
func (m *Model) Wants() map[string]Want {
	wants := make(map[string]Want, len(m.site.Enclosures))
	for name := range m.site.Enclosures {
		wants[name] = m.Want(name)
	}
	return wants
}
