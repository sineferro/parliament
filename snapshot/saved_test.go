// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/libhootl/testing/update"
	"github.com/sineferro/roost/format/layoutfile"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// savedSite reads the site of a sample, by a roost that has links of a width.
func savedSite(t *testing.T, file, feed string, width int) *site.Site {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	s, err := site.ReadWith(bytes.NewReader(b), func(s *site.Site) error {
		for name, k := range s.Kinds {
			if len(k.External()) == 0 {
				k.Feed = feed
			}
			for port, is := range k.Ports {
				if is == 0 {
					k.Ports[port] = width
				}
			}
			s.Kinds[name] = k
		}
		main := layoutfile.Manifold{Name: "main", FedBy: "cdu", Serves: []string{"wet"}}
		s.Racks = map[string]*layoutfile.Rack{"laid": {Units: 24, Door: &layoutfile.Door{},
			Manifolds: []layoutfile.Manifold{main},
			Spots:     []layoutfile.Spot{{Name: "cdu", Platform: "host", Unit: 1}, {Name: "wet", Platform: "switch", Unit: 5}}}}
		s.Halls = map[string]*layoutfile.Hall{"pod": {Stands: []layoutfile.Stand{{Row: "row-1", Number: 1}}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// everything is a snapshot and a Kept with something in every member.
func everything(of Of) (*Snapshot, Kept) {
	part, delay := 0.5, duration.Of(1500*time.Microsecond)
	to := "tray-2/nv1"
	acts := []facts.Act{
		{Feed: &facts.FeedAct{Feed: "whip", On: true}},
		{Bus: &facts.BusAct{Bus: "bar", Broken: true}},
		{Loop: &facts.LoopAct{Loop: "cool", State: facts.LoopLost}},
		{Path: &facts.PathAct{Path: "loom", Out: true}},
		{Link: &facts.LinkAct{Link: "tray-1/nv0", Loss: &part}},
		{Link: &facts.LinkAct{Link: "tray-1/nv0", Delay: &delay}},
		{Loop: &facts.LoopAct{Loop: "inside", State: facts.LoopLost}, Plant: true},
		{Leak: &facts.LeakAct{Place: "tray-1", Size: facts.LeakSmall}},
		{Enclosure: &facts.EnclosureAct{Enclosure: "tray-1", Out: true}},
	}
	held := facts.Saved{Acts: acts, Plugs: []facts.Plug{{Link: "tray-1/nv0", In: to, Moves: 1}},
		Gone: map[string]facts.Reading{"tray-2": {"unit.power": "on"}, "sw-1": nil}, Outdated: []string{"tray-2"},
		Asked: map[string]int{facts.KeyFeed + "whip": 2}}
	waiting := slices.Concat(acts, []facts.Act{{Link: &facts.LinkAct{Link: "tray-1/nv0", To: &to}},
		{Plugged: &facts.PluggedAct{Links: []string{"tray-1/nv0"}}}})
	operator := &reconcile.Operator{Enclosures: []string{"tray-1"}, Act: "machine-button", Body: []byte(`{"computer":"host"}`)}
	fault := &reconcile.FaultAct{Network: "fabric", Fault: reconcile.Fault{Kind: "switch-stop", Of: "sw-1"}, On: true}

	at := time.Date(2030, 1, 1, 0, 0, 1, 500, time.UTC)
	kept := Kept{Of: of, Networks: 2, Plant: json.RawMessage(`{"plant":{},"seen":{},"has":{}}`), Kept: reconcile.Kept{
		Facts: held, Runs: map[string]string{"tray-1": "a-seed"},
		NewRuns: []string{"tray-1"}, Failed: map[string][]string{"tray-1": {"failures"}}, Doubts: []string{"new-run"},
		Before: []string{"late"}, Half: true, Ended: true, Counted: map[string]map[string]uint64{"tray-1": {"failures": 1}},
		Found: map[string]timing.Found{"tray-1": {Seed: "a-seed", Scale: 2}}}}
	snap := &Snapshot{Of: of, Doubts: []string{"late"}, Nodes: map[string]Node{},
		Networks: map[string]Network{"fabric": {Kind: "InfiniBand", State: "a state", Faults: []reconcile.Fault{fault.Fault}}},
		Plant:    json.RawMessage(`{"plant":{},"seen":{}}`),
		Site: reconcile.Saved{Facts: held, Refused: map[string][]string{"tray-1": {"unit.power"}},
			Stuck: map[string][]string{"tray-1": {"nv0.link"}}}}
	for i, act := range waiting {
		snap.Site.Waiting = append(snap.Site.Waiting, reconcile.Left{ID: i + 1, In: delay, Act: act})
		kept.Waiting = append(kept.Waiting, reconcile.Waiting{ID: i + 1, At: at, Act: act})
	}
	n := len(waiting)
	snap.Site.Waiting = append(snap.Site.Waiting, reconcile.Left{ID: n + 1, In: delay, Operator: operator},
		reconcile.Left{ID: n + 2, In: delay, Network: fault})
	kept.Waiting = append(kept.Waiting, reconcile.Waiting{ID: n + 1, At: at, Operator: operator},
		reconcile.Waiting{ID: n + 2, At: at, Network: fault})
	for _, name := range []string{"tray-1", "shelf-1", "inner-1", "host-1"} {
		snap.Nodes[name] = Node{Roost: "a-digest", Captures: map[string]string{"c1": "a-digest"},
			Snapshot: json.RawMessage(`{"format":1}`), Tyto: "v0.16.1"}
	}
	return snap, kept
}

// whole refuses a sample in which a member of any type has nothing.
func whole(t *testing.T, sample any) {
	t.Helper()
	has := map[string]bool{}
	var walk func(reflect.Value)
	walk = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Pointer:
			walk(v.Elem())
		case reflect.Slice:
			for i := range v.Len() {
				walk(v.Index(i))
			}
		case reflect.Map:
			for _, one := range v.Seq2() {
				walk(one)
			}
		case reflect.Struct:
			for f, one := range v.Fields() {
				if !f.IsExported() {
					return // a time or a number, which says itself what it is as text
				}
				if f.Tag.Get("json") == "-" {
					continue
				}
				name := v.Type().String() + "." + f.Name
				has[name] = has[name] || !one.IsZero()
				walk(one)
			}
		}
	}
	walk(reflect.ValueOf(sample))
	for name, is := range has {
		if !is {
			t.Errorf("the sample has nothing in %s: see Saved files in docs/development.md", name)
		}
	}
}

// Each directory has the files of a site as a program wrote them, which every later one reads. The last has all that there is.
func TestSavedFiles(t *testing.T) {
	dirs, err := filepath.Glob("testdata/saved/*")
	if err != nil || len(dirs) == 0 {
		t.Fatalf("there are %v, %v", dirs, err)
	}
	for i, dir := range dirs {
		s := savedSite(t, filepath.Join(dir, "site.yaml"), "ac", 18)
		of, err := OfSite(s, "demo", "")
		if err != nil {
			t.Fatal(err)
		}
		snap, kept := everything(of)
		one, other := filepath.Join(dir, "snapshot"), filepath.Join(dir, "kept")
		if update.Asked() { // writes those that are not there
			if _, err := os.Stat(one); err != nil {
				if err := Write(one, giving(snap)); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(other); err != nil {
				if err := WriteKept(other, kept); err != nil {
					t.Fatal(err)
				}
			}
		}
		was, err := Read(one, of, s)
		if err != nil {
			t.Fatalf("%s: %v", one, err)
		}
		k, err := ReadKept(other)
		if err != nil {
			t.Fatalf("%s: %v", other, err)
		}
		if _, err := k.For(of, s); err != nil || k.Of != of {
			t.Errorf("%s is of %+v, and the site is %+v: %v", other, k.Of, of, err)
		}
		if i < len(dirs)-1 {
			continue
		}
		if !reflect.DeepEqual(was, snap) {
			t.Errorf("%s reads as\n%+v, want\n%+v", one, was, snap)
		}
		if !reflect.DeepEqual(*k, kept) {
			t.Errorf("%s reads as\n%+v, want\n%+v", other, *k, kept)
		}
		whole(t, s)
		whole(t, was)
		whole(t, k)
	}
}
