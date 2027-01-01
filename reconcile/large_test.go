// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// racks is a site of n racks, each of 18 trays with 72 links to 9 switches, on a bus that 8 shelves on two feeds hold up. Each
// second tray has a cable from its card to that of the tray before it.
func racks(n int) *site.Site {
	s := demo()
	s.Kinds["shelf"] = site.Kind{Feed: "feed-a", Load: "load", Delivers: site.States{{"output": "on"}},
		Share: "out.load"}
	s.Kinds["switch"] = s.Kinds["tray"]
	trays := s.Kinds["tray"]
	trays.Ports = map[string]int{card: 1, extra: 1}
	s.Kinds["tray"] = trays
	s.Feeds = map[string]site.Feed{"whip-0": {Capacity: 1e6}, "whip-1": {Capacity: 1e6}}
	s.Buses, s.Enclosures, s.Links = map[string]site.Bus{}, map[string]site.Enclosure{}, nil
	for r := range n {
		name := func(kind string, i int) string { return fmt.Sprintf("r%d-%s-%d", r, kind, i) }
		bar := site.Bus{Need: 4, Capacity: 2e5}
		for i := range 8 {
			s.Enclosures[name("shelf", i)] = site.Enclosure{Kind: "shelf", From: []string{fmt.Sprintf("whip-%d", i%2)}, Need: 1}
			bar.From = append(bar.From, name("shelf", i))
		}
		s.Buses[name("bar", 0)] = bar
		for i := range 9 {
			s.Enclosures[name("switch", i)] = site.Enclosure{Kind: "switch", From: []string{name("bar", 0)}, Need: 1}
		}
		for i := range 18 {
			s.Enclosures[name("tray", i)] = site.Enclosure{Kind: "tray", From: []string{name("bar", 0)}, Need: 1}
			for p := range 72 {
				s.Links = append(s.Links, site.Link{Path: name("cartridge", 0),
					A: site.End{Enclosure: name("tray", i), Component: fmt.Sprintf("nv%d", p), Width: 2},
					B: site.End{Enclosure: name("switch", p%9), Component: fmt.Sprintf("p%d", i*8+p/9), Width: 2}})
			}
			if i%2 == 1 {
				s.Links = append(s.Links, site.Link{A: site.End{Enclosure: name("tray", i), Component: card, Width: 1},
					B: site.End{Enclosure: name("tray", i-1), Component: card, Width: 1}})
			}
		}
	}
	return s
}

// What the nodes should hold is worked out again only for those that a change names, and must be what all of it gives.
func TestWantsFollowEveryChange(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	s := racks(2)
	names := slices.Sorted(maps.Keys(s.Enclosures))
	clk := clock.NewDriven(epoch)
	k := New(s, facts.New(s), &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}, events.New(1000), clk, Pace{})
	shelves := map[string]*node{}
	for _, name := range names {
		if s.Enclosures[name].Kind == "shelf" {
			shelves[name] = k.enroll(Newcomer{Enclosure: name})
			shelves[name].known = true
		}
	}
	told := 0
	for step := range 300 {
		enclosure, is := pick(names...), r.IntN(2) == 0
		var a facts.Act
		link := pick("r0-tray-1", "r1-tray-1") + "/" + card
		switch r.IntN(12) {
		case 0:
			a.Feed = &facts.FeedAct{Feed: pick("whip-0", "whip-1"), On: is}
		case 1:
			a.Bus = &facts.BusAct{Bus: pick("r0-bar-0", "r1-bar-0"), Broken: is}
		case 2:
			a.Path = &facts.PathAct{Path: pick("r0-cartridge-0", "r1-cartridge-0"), Out: is}
		case 3:
			a.Enclosure = &facts.EnclosureAct{Enclosure: enclosure, Out: is}
		case 4:
			a.Leak = &facts.LeakAct{Place: enclosure, Size: pick(facts.LeakNone, facts.LeakSmall, facts.LeakLarge)}
		case 5:
			k.drop(enclosure, epoch)
		case 6:
			a.Path = &facts.PathAct{Path: link, Out: is}
		case 7:
			a = move(link, pick("r0-tray-0", "r0-tray-2", "r1-tray-0")+"/"+pick(card, extra))
		case 8:
			if at, is := k.waiting.first(); is { // the end of a move
				moved := k.waiting.take(at)
				a = moved[0].Act
				for _, w := range moved[1:] {
					k.waiting.add(w)
				}
			}
		default:
			held := facts.Reading{fake.HostPower: pick("on", "on", "off"), "output": pick("on", "on", "off"),
				"load": pick("1000", "3000")}
			changes, _ := k.model.Read(enclosure, held)
			k.settle(append(changes, k.model.Settle()...), instant{at: epoch}, 0)
		}
		if a != (facts.Act{}) {
			k.change(epoch, Waiting{Act: a})
		}
		for _, name := range names {
			if want := k.targets(name); !maps.Equal(k.wants[name], want) {
				t.Fatalf("step %d, %s:\n got %v\nwant %v", step, name, k.wants[name], want)
			}
		}
		buses := k.model.State().Buses
		for name, n := range shelves {
			// Its last read left nothing to do, and this one has nothing new.
			clear(n.errands)
			n.calm = n.reads
			n.reads++
			for _, t := range k.take(n, reading{}) {
				if t.key == input {
					n.state[input] = nodeapi.Value{Text: t.text}
					told++
				}
			}
			bar := buses[name[:3]+"bar-0"]
			share := bar.Shares[name] // 0 for one that does not deliver
			has, _ := strconv.ParseFloat(n.state[input].Text, 64)
			known := bar.Drawn > 0 || len(bar.Unread) == 0
			if known && math.Abs(has-share) > max(shareWatts, sharePart*has)+0.5 {
				t.Fatalf("step %d, %s was told %v and gives %v", step, name, has, share)
			}
		}
	}
	if told < 100 {
		t.Errorf("shares were told %d times", told)
	}
}

// A feed that goes off is told by one shelf after another, and what follows from that is worked out once, by the first who needs
// it. Each bus went down as its own shelves say, and what a shelf said meanwhile is not lost.
func TestShelvesThatGoOffTogether(t *testing.T) {
	pulled := facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: "r1-tray-0", Out: true}}
	for _, c := range []struct {
		name string
		then func(k *Keeper)
	}{
		{"Run", func(k *Keeper) { k.ripe() }},
		{"Run while the site is held", func(k *Keeper) { k.gate.stopped = true; k.ripe() }},
		{"the state", func(k *Keeper) { k.State() }},
		{"the cables", func(k *Keeper) { k.Cables() }},
		{"an act", func(k *Keeper) { k.change(epoch.Add(time.Hour), Waiting{Act: pulled, ID: 7}) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := racks(2)
			clk := clock.NewDriven(epoch)
			log := events.New(10000)
			k := New(s, facts.New(s), &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}, log, clk, Pace{})
			step := 0
			says := func(enclosure, key, text string) {
				step++
				k.take(k.nodes[enclosure], reading{changes: []change{{at: epoch.Add(time.Duration(step) * time.Second),
					Change: nodeapi.Change{Key: key, Value: nodeapi.Value{Text: text}}}}})
			}
			for rack := range 2 {
				for i := range 5 {
					shelf := fmt.Sprintf("r%d-shelf-%d", rack, i)
					k.enroll(Newcomer{Enclosure: shelf})
					says(shelf, "output", "on")
				}
			}
			for _, tray := range []string{"r0-tray-0", "r0-tray-1"} { // which have a link between their cards
				k.enroll(Newcomer{Enclosure: tray})
				says(tray, fake.HostPower, "on")
			}
			k.settleReadings()
			seen := log.Last()
			told := func() (all []string) {
				evs := log.After(seen, 10000).Events
				seen = log.Last()
				for _, e := range evs {
					if strings.HasPrefix(e.Key, facts.KeyBus) || e.Key == facts.KeyLink+"r0-tray-1/"+card {
						all = append(all, fmt.Sprintf("%s=%s at %v by %d", e.Key, e.Value, e.At.Sub(epoch), e.ActID))
					}
				}
				return all
			}
			for rack := range 2 {
				for i := range 5 {
					says(fmt.Sprintf("r%d-shelf-%d", rack, i), "output", "off") // the bus needs four of eight
				}
			}
			want(t, "before it is worked out", told(), []string(nil))
			c.then(k)
			want(t, "after", told(), []string{"bus/r0-bar-0=down at 17s by 0", "bus/r1-bar-0=down at 22s by 0",
				"link/r0-tray-1/" + card + "=down at 17s by 0"})
			says("r1-shelf-0", "output", "on")
			says("r1-shelf-0", "output", "off")
			c.then(k)
			want(t, "a shelf that was on for a moment", told(),
				[]string{"bus/r1-bar-0=up at 23s by 0", "bus/r1-bar-0=down at 24s by 0"})
		})
	}
}

// What a feed gives is over as its own shelves say, whatever those of another said after them.
func TestAFeedIsOverAsItsOwnShelvesSay(t *testing.T) {
	s := racks(1)
	clk := clock.NewDriven(epoch)
	log := events.New(1000)
	k := New(s, facts.New(s), &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}, log, clk, Pace{})
	for i, shelf := range []string{"r0-shelf-0", "r0-shelf-1"} { // on a feed each
		k.enroll(Newcomer{Enclosure: shelf})
		at := epoch.Add(time.Duration(i+1) * time.Second)
		says := func(key, text string) change {
			return change{at: at, Change: nodeapi.Change{At: at, Key: key, Value: nodeapi.Value{Text: text}}}
		}
		k.take(k.nodes[shelf], reading{changes: []change{says("load", []string{"2000000", "1000"}[i]), says("output", "off")}})
	}
	seen := log.Last()
	k.settleReadings()
	evs := log.After(seen, 1000).Events
	i := slices.IndexFunc(evs, func(e events.Event) bool { return e.Key == facts.KeyFeedOver+"whip-0" })
	if i < 0 || evs[i].Value != "true" || !evs[i].At.Equal(epoch.Add(time.Second)) {
		t.Errorf("the feed is over in %+v, want it a second after %v", evs, epoch)
	}
}

// What a keeper of a large site does under its lock, where every node is up. One that is read should cost the same however
// many others there are.
func BenchmarkLarge(b *testing.B) {
	for _, n := range []int{1, 4, 16} {
		s := racks(n)
		clk := clock.NewDriven(epoch)
		k := New(s, facts.New(s), &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}, events.New(1000), clk, Pace{})
		value := func(text string) nodeapi.Value { return nodeapi.Value{Text: text} }
		seq := uint64(0)
		read := func(enclosure, key, text string) {
			seq++
			k.take(k.nodes[enclosure], reading{seq: seq, changes: []change{
				{Change: nodeapi.Change{Seq: seq, At: epoch.Add(time.Duration(seq)), Key: key, Value: value(text)}, at: epoch}}})
		}
		for name := range s.Enclosures {
			k.enroll(Newcomer{Enclosure: name})
			k.take(k.nodes[name], reading{whole: true})
			for _, key := range []string{fake.HostPower, "output"} {
				read(name, key, "on")
			}
			read(name, "load", "1000")
		}
		for _, c := range []struct {
			name string
			do   func(i int)
		}{
			{"load", func(i int) { read("r0-tray-0", "load", fmt.Sprint(1000+i%2)) }},
			{"nothing", func(int) {
				k.nodes["r0-tray-0"].reads++
				k.take(k.nodes["r0-tray-0"], reading{seq: seq})
			}},
			{"nothing on a shelf", func(int) {
				shelf := k.nodes["r0-shelf-0"]
				shelf.reads++
				for _, t := range k.take(shelf, reading{seq: shelf.seq}) {
					shelf.state[t.key] = value(t.text)
				}
			}},
			{"power", func(i int) { read("r0-tray-0", fake.HostPower, []string{"off", "on"}[i%2]) }},
			{"act", func(i int) {
				_, all := k.change(epoch, Waiting{Act: facts.Act{Feed: &facts.FeedAct{Feed: "whip-0", On: i%2 == 1}}})
				for _, to := range all.nodes {
					for _, o := range slices.Concat(to.groups...) {
						to.n.errand(o.key).flying--
					}
				}
			}},
			{"a feed's shelves go off or on", func(i int) {
				for _, name := range s.Buses {
					for _, shelf := range name.From {
						if s.Enclosures[shelf].From[0] == "whip-0" {
							read(shelf, "output", []string{"off", "on"}[i%2])
						}
					}
				}
				k.settleReadings()
			}},
			{"state", func(int) { k.State() }},
		} {
			b.Run(fmt.Sprintf("%s/racks=%d", c.name, n), func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					c.do(i)
				}
			})
		}
	}
}

// The lead goes over those nodes that refused something, and no others: it is asked for at each wake.
func TestLeadIsOfThoseThatRefused(t *testing.T) {
	s := racks(1)
	clk := clock.NewDriven(epoch)
	d := &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch, perAct: time.Second}
	k := New(s, facts.New(s), d, events.New(1000), clk, Pace{})
	n := k.enroll(Newcomer{Enclosure: "r0-tray-0"})
	was := k.Lead()
	n.alone["nobody.was-told"] = true
	want(t, "with what no refusal put there", k.Lead(), was)
	delete(n.alone, "nobody.was-told")
	k.refused(n, order{key: "a"})
	k.refused(n, order{key: "b"})
	want(t, "with two that it refused", k.Lead(), was+2*time.Second)
	clear(n.alone)
	want(t, "in its next life", k.Lead(), was)
	k.refused(n, order{key: "a"})
	k.enroll(Newcomer{Enclosure: "r0-tray-0"})
	want(t, "with another in its place", k.Lead(), was)
}
