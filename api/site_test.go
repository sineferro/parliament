// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/operator"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// everything has something of all that the call gives, and of all that it must not.
const everything = `apiVersion: parliament/v0
kind: Site
places: {hall: {kind: hall}, r1: {kind: rack, in: hall}, pod: {kind: hall, layout: pod}, r2: {kind: rack, in: pod, at: row-1/3}}
networks:
  ib: {technology: NDR, shape: fat-tree, blocking: "4:2", throughput: "1/2", rails: 2, deviationAcceptedBy: a pillar,
    tolerance: {blocking: "3:1", throughput: "1/3", cables: 4}}
  whole: {technology: NVLink, throughput: "1"}
kinds:
  shelf: {platform: shelf, bundle: b1, feed: a-feed-of-it, delivers: {output.power: "on"}}
  host:
    platform: host
    ports: {"hca{0..2}": 4, nv0: 2}
    network:
      "hca{0..1}": {of: ib, technology: HDR, rail: "{1..2}", plane: "{1..2}", number: "1", device: "mlx5_{0..1}"}
      hca2: {of: ib, rail: none}
  switch: {platform: switch, ports: {"p{1..2}": 4}, network: {p1: {of: ib, joins: hosts, number: "1"}}, passes: false}
  inner: {platform: inner}
  twin: {platform: twin}
feeds: {whip: {at: r1/40, capacity: 6000.5}, spare: {at: hall}}
buses: {bar: {at: r1, from: ["shelf-{1..2}"], need: 2, capacity: 5000}}
loops: {cool: {at: hall, serves: [h-1]}, unused: {at: r1}, round: {at: r2/cdu, from: [pump], need: 1, serves: [r2/door]}}
enclosures:
  "shelf-{1..2}": {kind: shelf, at: "r1/{1..2}", feeds: {from: [whip]}}
  h-1: {kind: host, at: r1/3, feeds: {from: [bar, whip], need: 2}, group: g1, attach: "operator.example:9001",
    bmc: {redfish: "redfish.example:443", ipmi: "ipmi.example:623"}}
  h-2: {kind: host, at: hall, vm: settings-of-a-vm.yaml}
  card: {kind: inner, in: h-1}
  sw: {kind: switch, at: r1/4, level: 1}
  pump: {kind: inner, at: r2/cdu}
  tw: {kind: twin, at: r1/5, feeds: {from: {feed-a: whip, feed-b: bar}}}
links:
  - {a: h-1/hca0, b: sw/p1, path: loom, width: 2}
  - {a: h-1/nv0, b: h-2/nv0}
`

// siteOf is the answer for a site of which no node has joined.
func siteOf(t *testing.T, s *site.Site) (text string, answer map[string]any) {
	t.Helper()
	log := events.New(1)
	tm := timing.New(clock.Real(), epoch, 1, func(events.Event) {})
	k := reconcile.New(s, facts.New(s), tm, log, clock.Real(), reconcile.Pace{})
	of := &server{Config: Config{Name: "demo", Plan: s, Keeper: k, Timing: tm, Log: log}, site: t.Context()}
	req, w := httptest.NewRequestWithContext(t.Context(), "GET", "/v0/site", nil), httptest.NewRecorder()
	req.Header.Set("Authorization", "Bearer "+testToken)
	of.handler(operator.Tokens{Admin: func() string { return testToken }}).ServeHTTP(w, req)
	text = w.Body.String()
	if json.Unmarshal([]byte(text), &answer) != nil || w.Code != 200 {
		t.Fatalf("answered %d %.300q", w.Code, text)
	}
	document(t).holds(t, exchange{"GET", "/v0/site", "", w.Code, answer})
	return text, answer
}

// some is those members of a part of the answer that are there.
func some(part any, names ...string) map[string]any {
	all := maps.Clone(part.(map[string]any))
	maps.DeleteFunc(all, func(name string, _ any) bool { return !slices.Contains(names, name) })
	return all
}

// written is the site file that an answer would be of, with all that it has.
func written(t *testing.T, answer map[string]any) string {
	t.Helper()
	parts := func(name string, as func(part any) map[string]any) map[string]any {
		all := map[string]any{}
		for key, part := range answer[name].(map[string]any) {
			all[key] = as(part)
		}
		return all
	}
	at := func(part any, names ...string) map[string]any {
		row := some(part, names...)
		if place := child(part, "place"); place != nil {
			row["at"] = place
			if unit := child(part, "unit"); unit != nil {
				row["at"] = fmt.Sprintf("%v/%v", place, unit)
			}
			if slot := child(part, "slot"); slot != nil {
				row["at"] = fmt.Sprintf("%v/%v", place, slot)
			}
		}
		return row
	}
	b, err := json.Marshal(map[string]any{
		"apiVersion": "parliament/v0", "kind": "Site", "links": answer["links"],
		"places": parts("places", func(p any) map[string]any {
			row := some(p, "kind", "in", "layout")
			if in := child(p, "row"); in != nil {
				row["at"] = fmt.Sprintf("%v/%v", in, child(p, "number"))
			}
			return row
		}),
		"feeds": parts("feeds", func(f any) map[string]any { return at(f, "capacity") }),
		"buses": parts("buses", func(b any) map[string]any { return at(b, "from", "need", "capacity") }),
		"loops": parts("loops", func(l any) map[string]any { return loopOfFile(at(l, "serves", "from", "need"), l) }),
		"enclosures": parts("enclosures", func(e any) map[string]any {
			row := at(e, "kind", "in", "feeds", "level", "group")
			if by := child(e, "feeds", "by"); by != nil {
				row["feeds"] = map[string]any{"from": by}
			}
			return row
		}),
		"networks": parts("networks", func(n any) map[string]any { return n.(map[string]any) }),
		"kinds": parts("kinds", func(k any) map[string]any {
			row, widths, network := some(k, "platform", "bundle", "passes"), map[string]any{}, map[string]any{}
			ports, _ := child(k, "ports").(map[string]any)
			for name, p := range ports {
				widths[name] = child(p, "width")
				if of := child(p, "network"); of != nil {
					in := some(p, "technology", "joins", "rail", "plane", "number", "device")
					in["of"], network[name] = of, in
				}
			}
			row["ports"], row["network"] = widths, network
			return row
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// loopOfFile has the parts of racks that a loop serves in place of what is at them.
func loopOfFile(row map[string]any, l any) map[string]any {
	parts, _ := child(l, "manifolds").([]any)
	if serves, is := row["serves"].([]any); is && len(parts) > 0 {
		row["serves"] = slices.DeleteFunc(slices.Clone(serves), func(name any) bool {
			return slices.ContainsFunc(parts, func(part any) bool {
				rack, _, _ := strings.Cut(part.(string), "/")
				return strings.HasPrefix(name.(string), rack+"-tray-") // as the example names them
			})
		})
		if parts[0] == "own/main" { // whose rack says what feeds it
			delete(row, "from")
			delete(row, "need")
		}
	}
	doors, _ := child(l, "doors").([]any)
	for _, place := range doors {
		parts = append(parts, place.(string)+"/door")
	}
	if len(parts) > 0 {
		serves, _ := row["serves"].([]any)
		row["serves"] = append(slices.Clone(serves), parts...)
	}
	return row
}

// given is a site with that alone which the call is to give, as a file of only that is read.
func given(s site.Site) site.Site {
	s.Start, s.Scale, s.Plant = time.Time{}, 1, nil // of the plant a call of its own tells
	s.Kinds, s.Enclosures = maps.Clone(s.Kinds), maps.Clone(s.Enclosures)
	for name, k := range s.Kinds {
		s.Kinds[name] = site.Kind{Left: site.Left{Feed: true}, Platform: k.Platform, Bundle: k.Bundle, Ports: k.Ports,
			Network: k.Network, Passes: k.Passes}
	}
	for name, e := range s.Enclosures {
		e.Attach, e.BMC, e.VM = "", site.BMC{}, ""
		s.Enclosures[name] = e
	}
	return s
}

// untold fails for each member of the structure that has nothing to say.
func untold(t *testing.T, at string, v any) {
	t.Helper()
	switch v := v.(type) {
	case map[string]any:
		for key, within := range v {
			untold(t, at+"/"+key, within)
		}
		if len(v) > 0 {
			return
		}
	case []any:
		for _, within := range v {
			untold(t, at+"/*", within)
		}
		return
	}
	if (v == nil || reflect.ValueOf(v).IsZero() || reflect.DeepEqual(v, map[string]any{})) && !strings.HasSuffix(at, "/passes") {
		t.Errorf("%s is there as %v", at, v)
	}
}

// Each site file of the examples, and one with everything, can be written again from the answer.
func TestSiteIsWhatItsFileSays(t *testing.T) {
	t.Parallel()
	files := map[string]string{"everything": everything}
	err := filepath.WalkDir("../examples", func(file string, _ fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(file) != ".yaml" {
			return err
		}
		text, err := os.ReadFile(file)
		if strings.Contains(string(text), "\nkind: Site\n") {
			files[strings.TrimPrefix(file, "../examples/")] = string(text)
		}
		return err
	})
	if err != nil || len(files) < 11 {
		t.Fatal(len(files), err)
	}
	for name, text := range files {
		t.Run(name, func(t *testing.T) {
			roost := "../examples/rack/roost"
			switch filepath.Dir(name) {
			case "lab":
				roost = "../images/roost"
			case "hall", "chillers":
				roost = "../examples/hall/roost"
			}
			s, err := site.ReadWith(strings.NewReader(text), platforms.Of(roost))
			if err != nil { // its platforms are of no roost here, and it says the widths itself
				if s, err = site.Read(strings.NewReader(text)); err != nil {
					t.Fatal(err)
				}
			}
			_, answer := siteOf(t, s)
			for part, v := range answer {
				if within, is := v.(map[string]any); is && part != "facts" {
					for name, one := range within {
						untold(t, part+"/"+name, one)
					}
				}
			}
			untold(t, "links", answer["links"])
			laidOut := func(of *site.Site) error { // the widths are to be in the answer
				of.Halls, of.Racks = s.Halls, s.Racks
				return nil
			}
			again, err := site.ReadWith(strings.NewReader(written(t, answer)), laidOut)
			if err != nil {
				t.Fatal(err)
			}
			if want := given(*s); !reflect.DeepEqual(given(*again), want) {
				t.Errorf("the answer is of\n%+v\nand the file of\n%+v", given(*again), want)
			}
			for name, e := range s.Enclosures {
				is := child(answer, "enclosures", name)
				if (child(is, "attached") == true) != (e.Attach != "") || (child(is, "vm") == true) != (e.VM != "") {
					t.Errorf("%s is %v, and in the file %+v", name, is, e)
				}
				if e.In != "" && child(is, "place") != nil {
					t.Errorf("%s repeats the place of %s", name, e.In)
				}
			}
			if f := child(answer, "facts", "enclosures").(map[string]any); len(f) != len(s.Enclosures) {
				t.Errorf("the facts are of %d enclosures", len(f))
			}
		})
	}
}

func TestSiteHasNoSecrets(t *testing.T) {
	t.Parallel()
	s, err := site.Read(strings.NewReader(everything))
	if err != nil {
		t.Fatal(err)
	}
	text, _ := siteOf(t, s)
	r := newRig(t, func(r *rig) {
		a := r.cfg.Plan.Enclosures["a"]
		a.Attach, a.BMC, a.VM = "operator.example:9001", site.BMC{Redfish: "redfish.example:443"}, "settings-of-a-vm.yaml"
		r.cfg.Plan.Enclosures["a"] = a
	})
	b, err := json.Marshal(r.get("/v0/site"))
	if err != nil {
		t.Fatal(err)
	}
	text += string(b)
	for _, secret := range []string{testToken, "a-password", "operator.example", "redfish.example", "ipmi.example",
		"settings-of-a-vm", "a-feed-of-it"} {
		if strings.Contains(text, secret) {
			t.Errorf("it has %q", secret)
		}
	}
}

func TestSiteBesideStatus(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	before := r.get("/v0/site")
	r.call("POST", "/v0/facts/link", `{"link": "a/nv0", "to": "b/nv1"}`)
	r.call("POST", "/v0/facts/bus", `{"bus": "bar", "broken": true}`)
	from := r.cfg.Timing.Now()
	is, status := r.get("/v0/site"), r.get("/v0/status")
	for is["seq"] != status["seq"] { // the plug came to its port in between
		is, status = r.get("/v0/site"), r.get("/v0/status")
	}
	if now := siteInstant(t, is["now"]); now.Before(from) || now.After(siteInstant(t, status["now"])) {
		t.Errorf("now is %v", now)
	}
	for _, key := range []string{"site", "run", "facts"} {
		if is[key] == nil || !reflect.DeepEqual(is[key], status[key]) {
			t.Errorf("%s is %v, and in the status %v", key, is[key], status[key])
		}
	}
	if to := child(is["facts"].(map[string]any)["links"].([]any)[0], "to"); to != "b/nv1" {
		t.Errorf("the plug is in %v", to)
	}
	for _, all := range []map[string]any{before, is} {
		for _, key := range []string{"now", "seq", "facts"} {
			delete(all, key)
		}
	}
	if !reflect.DeepEqual(before, is) {
		t.Errorf("the structure was\n%v\nand after the acts it is\n%v", before, is)
	}
}

// evented is the facts without what changes with no event: what is drawn, and why a link is down that stays so.
func evented(f facts.State) facts.State {
	for name, is := range f.Feeds {
		is.Drawn, is.Unread = 0, nil
		f.Feeds[name] = is
	}
	for name, is := range f.Buses {
		is.Drawn, is.Unread, is.Shares = 0, nil, nil
		f.Buses[name] = is
	}
	for i := range f.Links {
		f.Links[i].Why = nil
	}
	return f
}

// follow lays an event over the facts before it.
func follow(f facts.State, e events.Event) {
	what, name, _ := strings.Cut(e.Key, "/")
	feed, bus, in, yes := f.Feeds[name], f.Buses[name], f.Enclosures[e.Enclosure], e.Value == "true"
	switch what + "/" {
	case facts.KeyFeed:
		feed.On = e.Value == "on"
		f.Feeds[name] = feed
	case facts.KeyFeedOver:
		feed.Over = yes
		f.Feeds[name] = feed
	case facts.KeyBus:
		bus.Up = e.Value == "up"
		f.Buses[name] = bus
	case facts.KeyBroken:
		bus.Broken = yes
		f.Buses[name] = bus
	case facts.KeyBusOver:
		bus.Over = yes
		f.Buses[name] = bus
	case facts.KeyLoop:
		f.Loops[name] = facts.LoopState{State: e.Value}
	case facts.KeyPath:
		f.Paths[name] = facts.PathState{Out: e.Value == "out"}
	case facts.KeyLink:
		i := slices.IndexFunc(f.Links, func(l facts.LinkState) bool { return l.A == name })
		f.Links[i].Up, f.Links[i].Cable = e.Value == "up", facts.Cable{To: e.To, Loss: e.Loss, Delay: e.Delay}
	case facts.KeyLeakAt: // of an enclosure's own too, as both end in a slash here
		at := name + e.Enclosure
		if f.Leaks[at] = e.Value; e.Value == facts.LeakNone {
			delete(f.Leaks, at)
		}
	case facts.KeyAC + "/":
		in.AC = e.Value == "on"
		f.Enclosures[e.Enclosure] = in
	case facts.KeyPosition + "/":
		in.Out = e.Value == "out"
		f.Enclosures[e.Enclosure] = in
	}
}

// Whoever reads the site while acts are done, and then the changes after its number, misses none and has none twice.
func TestSiteIsOfOneInstant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	of := &server{Config: r.cfg, site: r.ctx}
	ofOneInstant(r, func() (uint64, facts.State) {
		is, _ := of.layout(r.ctx, nil) // by itself, as a request would leave most of the time between two reads to others
		return is.Seq, evented(is.Facts)
	})
}

// ofOneInstant holds what is read while acts are done to the changes after the number that is read with it.
func ofOneInstant(r *rig, read func() (uint64, facts.State)) {
	t := r.T
	const readers, enough = 4, 30 // the acts go on until each reader has had so many answers between them
	var wg, begun sync.WaitGroup
	var reading atomic.Int32
	reading.Store(readers)
	begun.Add(readers)
	for range readers {
		wg.Go(func() {
			defer reading.Add(-1)
			seq, seen := read()
			begun.Done()
			between := 0
			for between < enough && r.ctx.Err() == nil {
				next, is := read()
				if next == seq && reflect.DeepEqual(is, seen) {
					continue
				}
				page := r.cfg.Log.After(seq, int(next-seq))
				evs, whole := page.Events, page.Whole
				if !whole {
					t.Errorf("the changes after %d were lost", seq)
					return
				}
				for _, e := range evs {
					if e.Kind == events.Fact {
						follow(seen, e)
					}
				}
				between++
				if seq = next; !reflect.DeepEqual(is, seen) {
					t.Errorf("at %d the facts are\n%+v\nand by the changes\n%+v", seq, is, seen)
					return
				}
			}
			if between < enough {
				t.Errorf("only %d answers were given between the acts", between)
			}
		})
	}
	begun.Wait()
	leak, state, to, loss := []string{"small", "none"}, []string{"lost", "ok"}, "b/nv1", 0.5
	for i := 0; reading.Load() > 0; i++ {
		on := i/8%2 == 0
		act := []facts.Act{
			{Feed: &facts.FeedAct{Feed: "whip", On: !on}}, {Bus: &facts.BusAct{Bus: "bar", Broken: on}},
			{Loop: &facts.LoopAct{Loop: "cool", State: state[i/8%2]}}, {Path: &facts.PathAct{Path: "cable", Out: on}},
			{Leak: &facts.LeakAct{Place: "a", Size: leak[i/8%2]}}, {Leak: &facts.LeakAct{Place: "r1", Size: leak[i/8%2]}},
			{Enclosure: &facts.EnclosureAct{Enclosure: "a", Out: on}}, {Link: &facts.LinkAct{Link: "a/nv0", Loss: &loss}},
		}[i%8]
		if i == enough/2 {
			act = facts.Act{Link: &facts.LinkAct{Link: "a/nv0", To: &to}}
		}
		if _, err := r.cfg.Keeper.Act(r.ctx, time.Time{}, act); err != nil {
			t.Errorf("act %d: %v", i, err)
			break
		}
	}
	wg.Wait()
}
