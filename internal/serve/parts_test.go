// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/snapshot"
)

// inParts runs each of some parts of a site by a program of its own, and gives the config of the one above them.
func inParts(t *testing.T, cfg Config, of map[string][]string) Config {
	t.Helper()
	above, _ := apart(t, cfg, of)
	return above
}

// apart is inParts, and gives what ends the program of a part, which gives what begins it anew.
func apart(t *testing.T, cfg Config, of map[string][]string) (above Config, lose func(name string) (back func())) {
	t.Helper()
	cut, err := cfg.Fleet.Site.Cut(of)
	if err != nil {
		t.Fatal(err)
	}
	above = cfg
	stops, begins := map[string]func(){}, map[string]func(){}
	above.Whole, above.Fleet.Site = cfg.Fleet.Site, cut.Site("")
	above.Parts = &fabrics.Parts{Parts: cut, At: map[string]beside.Place{}}
	for _, name := range cut.Names() {
		dir := isolate.SocketDir(t)
		part := cfg
		part.Part, part.Keep, part.Plant, part.Networks = true, false, nil, nil
		part.Listen, part.TokenFile = "unix:"+filepath.Join(dir, "s"), filepath.Join(dir, "token")
		part.Fleet.Dir, part.Fleet.Site = filepath.Join(dir, "run"), cut.Site(name)
		above.Parts.At[name] = beside.Place{Settings: beside.Settings{Address: part.Listen, TokenFile: part.TokenFile}}
		begins[name] = func() {
			ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
			ended := make(chan error, 1)
			go func() { ended <- Run(ctx, part, func(Ready) {}) }()
			stops[name] = sync.OnceFunc(func() {
				stop()
				if err := <-ended; err != nil {
					t.Errorf("the part %s ended with %v", name, err)
				}
			})
			t.Cleanup(stops[name])
		}
		begins[name]()
	}
	return above, func(name string) func() { stops[name](); return begins[name] }
}

// A site shows the machines of its parts as its own, says how they are reached, and starts their nodes.
func TestASiteShowsItsParts(t *testing.T) {
	t.Parallel()
	d := drive(t, inParts(t, drivenSite(t), map[string][]string{"r1": nil}))
	defer d.stop()
	var is struct {
		Parts      map[string]struct{ State string }
		Enclosures map[string]struct{ State string }
	}
	if d.call("GET", "status", "", &is); is.Parts["r1"].State != "joined" || is.Enclosures["n-1"].State != "joined" {
		t.Errorf("the site is %+v", is)
	}
	var all struct{ Enclosures []struct{ Name string } }
	if d.call("GET", "enclosures", "", &all); len(all.Enclosures) != 2 || all.Enclosures[0].Name != "n-1" {
		t.Errorf("the enclosures are %+v", all)
	}
	b, err := os.ReadFile(d.ready.Inventory)
	if err != nil || json.Unmarshal(b, &all.Enclosures) != nil || len(all.Enclosures) != 2 || all.Enclosures[0].Name != "n-1" {
		t.Errorf("the inventory has %+v, %v", all, err)
	}
	var clocks struct {
		Clocks []struct{ Enclosure, Reason string }
	}
	if d.call("GET", "controller/clocks", "", &clocks); len(clocks.Clocks) != 2 || clocks.Clocks[0].Enclosure != "n-1" {
		t.Errorf("the clocks are %+v", clocks)
	}
	if code := d.call("POST", "enclosures/start", `{"enclosure": "n-1"}`, nil); code != http.StatusNoContent {
		t.Errorf("a node that runs is started with %d", code)
	}
}

// Nodes have their identities from the name of the site, so a part that was given another does not join.
func TestAPartOfAnotherName(t *testing.T) {
	t.Parallel()
	cfg := inParts(t, drivenSite(t), map[string][]string{"r1": nil})
	cfg.Fleet.Name, cfg.Fleet.Clock = "another", soon{cfg.Fleet.Clock}
	d := drive(t, cfg)
	defer d.stop()
	var is struct {
		Parts map[string]struct{ State, Why string }
	}
	for d.call("GET", "status", "", &is); is.Parts["r1"].Why == beside.NoAnswer; d.call("GET", "status", "", &is) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := is.Parts["r1"]; got.State == "joined" || got.Why != beside.OtherFiles {
		t.Errorf("the part is %+v", got)
	}
}

// A snapshot does not say how its site was cut. One of a whole site is a site in parts again.
func TestASnapshotOfAWholeSiteInParts(t *testing.T) {
	t.Parallel()
	cfg := drivenSite(t)
	file := `{"file": "` + filepath.Join(isolate.SocketDir(t), "snapshot") + `"}`
	d := drive(t, cfg)
	d.act("facts/path", "{"+pathOut+"}")
	d.act("snapshot", file)
	d.stop()
	cfg.Fresh = true
	d = drive(t, inParts(t, cfg, map[string][]string{"r1": nil}))
	defer d.stop()
	d.act("facts/path", "{"+pathIn+"}")
	d.act("restore", file)
	if is := d.status(); !is.Facts.Paths["cable"].Out || len(is.Enclosures) != 2 {
		t.Errorf("it is %+v", is)
	}
}

// soon has what waits for somebody to arrive give up at once.
type soon struct{ clock.Clock }

func (c soon) NewTimer(d time.Duration) clock.Timer {
	if d == beside.Arriving {
		d = time.Millisecond
	}
	return c.Clock.NewTimer(d)
}

// A site without one of its parts is ready all the same, and says so. One that is to begin as a snapshot needs all, and ends.
func TestASiteWithoutAPart(t *testing.T) {
	t.Parallel()
	cfg := drivenSite(t)
	file := filepath.Join(filepath.Dir(cfg.Fleet.Dir), "snap")
	d := drive(t, cfg)
	if code := d.call("POST", "snapshot", `{"file": "`+file+`"}`, nil); code != http.StatusOK {
		t.Fatalf("a snapshot answered %d", code)
	}
	d.stop()
	cut, err := cfg.Fleet.Site.Cut(map[string][]string{"r1": nil})
	if err != nil {
		t.Fatal(err)
	}
	dir := isolate.SocketDir(t)
	cfg.Whole, cfg.Fleet.Site, cfg.Fleet.Clock = cfg.Fleet.Site, cut.Site(""), soon{cfg.Fleet.Clock}
	cfg.Parts = &fabrics.Parts{Parts: cut, At: map[string]beside.Place{"r1": {Settings: beside.Settings{
		Address: "unix:" + filepath.Join(dir, "s"), TokenFile: cfg.Fleet.Accounts}}}}
	cfg.Fresh = true
	d = drive(t, cfg)
	var is struct {
		Why   []string
		Parts map[string]struct{ State, Why string }
	}
	if d.call("GET", "status", "", &is); is.Parts["r1"].State != "unknown" || !slices.Contains(is.Why, "part-unknown") {
		t.Errorf("without it the site is %+v", is)
	}
	d.act("facts/feed", `{"feed": "whip", "on": false}`)
	d.stop()
	cfg.From = file
	no := new(snapshot.Error)
	if err := Run(t.Context(), cfg, func(Ready) { t.Error("it is ready") }); !errors.As(err, &no) ||
		no.Reason != snapshot.NotJoined || no.Enclosures["n-1"] != "unknown" {
		t.Errorf("as a snapshot it ended with %v", err)
	}
}
