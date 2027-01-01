// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"encoding/json"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/roost/format/roostdir"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// heatedHall is the hall with nodes, whose trays say what they do. The channel has a word for each time that the plant tells the
// first tray something.
func heatedHall(t *testing.T) (Config, <-chan string) {
	t.Helper()
	const hall = "../../examples/hall/"
	f, err := os.Open(hall + "hall.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platforms.Of(hall+"roost"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := attaching(t, serveNode(t, fake.Config{}))
	k := s.Kinds["tray"]
	k.Physics = &physics.Device{Feeds: []physics.Feed{{}}, Tells: map[string]string{physics.Exhaust: "out"},
		Coolant: []physics.Coolant{{Inlet: "cold", Flow: "cold.flow",
			Stream: physics.Stream{Tells: map[string]string{physics.Heat: "heat", physics.Passes: "passes"}}}}}
	s.Kinds["tray"] = k
	roost, err := roostdir.Open(hall + "roost")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roost.Close() })
	data, err := os.ReadFile(hall + "roost/plants/hall.yaml")
	if err != nil {
		t.Fatal(err)
	}
	find := plant.Lookup(roost)
	platform := find.Platform
	find.Platform = func(name string) (*physics.Device, error) { // so that the trays say what they do
		if name == "tray" {
			return k.Physics, nil
		}
		return platform(name)
	}
	file, err := plantfile.Read(data, nil, find)
	if err != nil {
		t.Fatal(err)
	}
	told := make(chan string, 1000)
	tokens := map[string]string{}
	var lines strings.Builder
	for name, e := range s.Enclosures {
		n := serveNode(t, fake.Config{Inputs: []string{"cold", "cold.flow"}})
		if e.Attach = n.address; e.Kind == "tray" {
			for key, v := range map[string]string{"q:chassis.power": "5000", "q:out": "500", "q:heat": "4500",
				"q:passes": "0.6"} {
				n.Set(key, nodeapi.Value{Text: v})
			}
			if name == "t1-tray-1" { // which cools down, so more goes into its coolant than it draws
				n.Set("q:heat", nodeapi.Value{Text: "5500"})
			}
		}
		if name == "t1-tray-1" {
			n.asked = func(path string) {
				if path == "machine/inputs" {
					told <- path
				}
			}
		}
		s.Enclosures[name], tokens[name] = e, "a-token-of-the-node"
		lines.WriteString(name + ": a-token-of-the-node\n")
	}
	if err := os.WriteFile(cfg.AttachTokens, []byte(lines.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Scale = oursScale
	cfg.Fleet.Site, cfg.Fleet.Tokens = s, tokens
	if cfg.Plant, err = plant.Build(s, file); err != nil {
		t.Fatal(err)
	}
	return cfg, told
}

// What a tray says goes into the plant, and what comes to it goes back. The pumps of its loop stop in the plant, and the site has
// that loop lost.
func TestASiteWithAPlant(t *testing.T) {
	t.Parallel()
	t.Run("whole", func(t *testing.T) { withAPlant(t, func(cfg Config) Config { return cfg }) })
	t.Run("in parts", func(t *testing.T) {
		withAPlant(t, func(cfg Config) Config { return inParts(t, cfg, map[string][]string{"t1": nil}) })
	})
}

func withAPlant(t *testing.T, in func(Config) Config) {
	cfg, told := heatedHall(t)
	cfg = in(cfg)
	d := drive(t, cfg)
	defer d.stop()
	await.Within(t, told, "what the plant tells the tray") // the temperature and the flow of its coolant at once
	var is plant.Status
	if code := d.call("GET", "plant", "", &is); code != http.StatusOK || is.Plant.Devices["t1-tray-1"].Watts != 5000 {
		t.Errorf("answered %d, and the tray has %+v in the plant", code, is.Plant.Devices["t1-tray-1"])
	}
	var totals reconcile.Totals
	if d.call("GET", "totals", "", &totals); totals.Places["t1"].Coolant != 19000 || totals.Places["t1"].Watts != 20000 ||
		totals.Rows["hall/row-2"].Coolant != 37000 || totals.Site.Coolant != 46000 ||
		totals.Places["hall"].Watts != totals.Site.Watts {
		t.Errorf("the totals are %+v", totals)
	}
	if code := d.call("POST", "plant/act", `{"do": "pumps/run", "of": "trays", "to": 0}`, nil); code != http.StatusNoContent {
		t.Fatalf("the act is answered %d", code)
	}
	for seq := uint64(0); ; {
		var page struct {
			Next    uint64
			Changes []struct{ Kind, Key, Value string }
		}
		if code := d.call("GET", "changes?wait=5s&after="+jsonOf(seq), "", &page); code != http.StatusOK {
			t.Fatalf("the changes are answered %d", code)
		}
		for _, e := range page.Changes {
			if e.Kind == "fact" && strings.Contains(e.Key, "trays") {
				if e.Value != "lost" {
					t.Errorf("the loop is %s", e.Value)
				}
				file := filepath.Join(cfg.Fleet.Dir, "s")
				if code := d.call("POST", "snapshot", `{"file": `+jsonOf(file)+`}`, nil); code != http.StatusOK {
					t.Fatalf("a snapshot is answered %d", code)
				}
				var has struct{ Heat struct{ State []byte } }
				b, err := os.ReadFile(file)
				if err == nil {
					err = json.NewDecoder(bytes.NewReader(b[max(0, bytes.IndexByte(b, '{')):])).Decode(&has)
				}
				if err != nil || !strings.Contains(string(has.Heat.State), `"airHandlers"`) {
					t.Errorf("the snapshot has nothing of the plant: %v", err)
				}
				return
			}
		}
		seq = page.Next
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// What was switched off in the plant is so in the next run of the directory, whether the last one ended in order or not. A new
// beginning has it on.
func TestAPlantThatGoesOn(t *testing.T) {
	t.Parallel()
	cfg, _ := heatedHall(t)
	cfg.Keep = true
	file := filepath.Join(cfg.Fleet.Dir, "kept")
	flow := func(d *driver) float64 {
		t.Helper()
		var is plant.Status
		if code := d.call("GET", "plant", "", &is); code != http.StatusOK {
			t.Fatalf("answered %d", code)
		}
		return is.Plant.Rooms["hall"].AirHandlers["unit-1"].Flow
	}
	d := drive(t, cfg)
	if code := d.call("POST", "plant/act", `{"do": "airHandler/off", "of": "hall/unit-1"}`, nil); code != http.StatusNoContent {
		t.Fatalf("the act is answered %d", code)
	}
	killed, err := os.ReadFile(file) // as a kill would leave it once the act is answered
	if err != nil {
		t.Fatal(err)
	}
	d.stop()
	d = drive(t, cfg)
	if got := flow(d); got != 0 {
		t.Errorf("the next run has the air handler blow %v m3/s", got)
	}
	d.stop()
	if err := os.WriteFile(file, killed, 0o600); err != nil {
		t.Fatal(err)
	}
	d = drive(t, cfg)
	if got := flow(d); got != 0 {
		t.Errorf("after a kill the air handler blows %v m3/s", got)
	}
	d.stop()
	cfg.Fresh = true
	d = drive(t, cfg)
	defer d.stop()
	if got := flow(d); got == 0 {
		t.Error("a new beginning has the air handler off")
	}
}

// A real updraft that is killed and comes back has the plant go on, while the site goes on without it.
func TestAnUpdraftBeside(t *testing.T) {
	t.Parallel()
	program := os.Getenv("PARLIAMENT_UPDRAFT")
	if program == "" {
		t.Skip("PARLIAMENT_UPDRAFT names no updraft")
	}
	t.Run("whole", func(t *testing.T) { besideAnUpdraft(t, program, nil) })
	t.Run("in parts", func(t *testing.T) {
		besideAnUpdraft(t, program, map[string][]string{"t1": nil})
	})
}

func besideAnUpdraft(t *testing.T, program string, parts map[string][]string) {
	cfg, told := heatedHall(t)
	dir := t.TempDir()
	at, token := filepath.Join(dir, "s"), filepath.Join(dir, "token")
	if err := os.WriteFile(token, []byte("a-token-of-the-test-that-is-long-enough"), 0o600); err != nil {
		t.Fatal(err)
	}
	starts := func() (kill func()) {
		cmd := exec.Command(program, "serve", "--driven", "--listen", "unix:"+at, "--token-file", token)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		kill = sync.OnceFunc(func() { cmd.Process.Kill(); cmd.Wait() })
		t.Cleanup(kill)
		return kill
	}
	cfg.Updraft = &beside.Place{Settings: beside.Settings{Address: "unix:" + at, TokenFile: token}}
	above, lose := cfg, (func(string) func())(nil)
	if parts != nil {
		above, lose = apart(t, cfg, parts)
	}
	d := drive(t, above)
	d.event(0, "plant-unknown", "", "no-answer")
	kill := starts()
	<-told
	if code := d.call("POST", "plant/act", `{"do": "airHandler/off", "of": "hall/unit-1"}`, nil); code != 204 {
		t.Fatalf("an act answered %d", code)
	}
	last := d.status().Seq
	kill()
	d.event(last, "plant-unknown", "", "no-answer")
	var not struct{ Reason string }
	if code := d.call("POST", "plant/act", `{"do": "airHandler/on", "of": "hall/unit-1"}`, &not); code != 502 ||
		not.Reason != "no-answer" {
		t.Errorf("an act answered %d %s", code, not.Reason)
	}
	if code := d.call("POST", "snapshot", `{"file": "`+filepath.Join(dir, "snap")+`"}`, &not); code != 409 ||
		not.Reason != "plant-unknown" {
		t.Errorf("a snapshot answered %d %s", code, not.Reason)
	}
	back := func() {}
	if parts != nil { // one is lost while it is away
		back = lose("t1")
		d.event(last, "part-unknown", "t1", "no-answer")
	}
	d.act("facts/feed", `{"feed": "power", "on": false}`)
	if back(); parts != nil {
		d.event(last, "part-back", "t1", "")
	}
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	starts()
	for {
		var is struct {
			Unknown string
			Plant   struct {
				Feeds map[string]struct{ Live bool }
				Halls map[string]struct {
					AirHandlers map[string]struct{ Flow float64 }
				}
			}
		}
		if code := d.call("GET", "plant", "", &is); code != 200 {
			t.Fatalf("the plant answered %d", code)
		}
		if is.Unknown == "" && !is.Plant.Feeds["power"].Live {
			if flow := is.Plant.Halls["hall"].AirHandlers["unit-1"].Flow; flow != 0 {
				t.Errorf("the air handler that was off blows %v", flow)
			}
			return
		}
	}
}
