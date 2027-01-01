// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/internal/beside"
)

// inParts runs each of some parts of a site by a program of its own, and gives the config of the one above them.
func inParts(t *testing.T, cfg Config, of map[string][]string) Config {
	t.Helper()
	cut, err := cfg.Fleet.Site.Cut(of)
	if err != nil {
		t.Fatal(err)
	}
	above := cfg
	above.Whole, above.Fleet.Site = cfg.Fleet.Site, cut.Site("")
	above.Parts = &fabrics.Parts{Parts: cut, At: map[string]beside.Place{}}
	for _, name := range cut.Names() {
		dir := isolate.SocketDir(t)
		part := cfg
		part.Part, part.Keep, part.Plant, part.Networks = true, false, nil, nil
		part.Listen, part.TokenFile = "unix:"+filepath.Join(dir, "s"), filepath.Join(dir, "token")
		part.Fleet.Dir, part.Fleet.Site = filepath.Join(dir, "run"), cut.Site(name)
		above.Parts.At[name] = beside.Place{Settings: beside.Settings{Address: part.Listen, TokenFile: part.TokenFile}}
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		ended := make(chan error, 1)
		go func() { ended <- Run(ctx, part, func(Ready) {}) }()
		t.Cleanup(func() {
			stop()
			if err := <-ended; err != nil {
				t.Errorf("the part %s ended with %v", name, err)
			}
		})
	}
	return above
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
