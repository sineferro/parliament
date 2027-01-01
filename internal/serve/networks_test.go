// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/sineferro/flightpath/fabricapi/fake"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/internal/loopback"
	"github.com/sineferro/parliament/site"
)

// inside is a driven site with a network inside, of the cable between its two trays. They are of two kinds here, as a kind says
// what its port is in the network.
func inside(t *testing.T, technology, networks string, joins site.Joins) Config {
	t.Helper()
	cfg := drivenSite(t)
	s := cfg.Fleet.Site
	s.Networks = map[string]site.Network{"net": {Technology: technology}}
	other := s.Kinds["tray"]
	for name, joins := range map[string]site.Joins{"tray": "", "other": joins} {
		k := other
		k.Network = map[string]site.Port{"card1": {Network: "net", Technology: technology, Joins: joins, Plane: 1}}
		s.Kinds[name] = k
	}
	e := s.Enclosures["n-1"]
	e.Kind = "other"
	s.Enclosures["n-1"] = e
	file := filepath.Join(filepath.Dir(cfg.Fleet.Dir), "networks.yaml")
	text := "apiVersion: parliament/v0\nkind: Simulators\nnetworks: {net: " + networks + "}\n"
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if cfg.Networks, err = fabrics.ReadConfig(file, "site.yaml", s, false); err != nil {
		t.Fatal(err)
	}
	return cfg
}

type networksOf struct {
	Networks map[string]struct {
		Phase, Reason, Error string
		NVLink               struct{ NMXC string }
		Faults               []struct{ Kind, Of string }
	}
	Why []string
}

func (d *driver) networks() (n networksOf) {
	d.Helper()
	if code := d.call("GET", "status", "", &n); code != 200 {
		d.Fatalf("the status answered %d", code)
	}
	return n
}

// event waits for one of a kind and a key after a number.
func (d *driver) event(after uint64, kind, key, value string) {
	d.Helper()
	d.until(kind+" "+key+" "+value, after, 1, func(e told) bool { return e.Kind == kind && e.Key == key && e.Value == value })
}

// TestAFlightpathBeside has a site go on, and say what it does not know, while the flightpath that runs its networks
// comes and goes.
func TestAFlightpathBeside(t *testing.T) {
	t.Run("whole", func(t *testing.T) { besideAFlightpath(t, nil) })
	t.Run("in parts", func(t *testing.T) {
		besideAFlightpath(t, map[string][]string{"r1": nil})
	})
}

func besideAFlightpath(t *testing.T, parts map[string][]string) {
	cfg := inside(t, "Ethernet 25", "{ethernet: {}}", site.JoinsAny)
	dir := filepath.Dir(cfg.Fleet.Dir)
	const token = "a-token-that-is-long-enough"
	link := cfg.Fleet.Site.Links[0]
	lan, err := fake.New(fake.Config{Driven: true, Cables: [][2]string{{link.A.Enclosure + "/" + link.A.Component,
		link.B.Enclosure + "/" + link.B.Component}}})
	if err != nil {
		t.Fatal(err)
	}
	var there atomic.Bool
	var late atomic.Int32 // how many questions nobody hears yet
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !there.Load() || late.Add(-1) >= 0 {
			panic(http.ErrAbortHandler)
		}
		lan.ServeHTTP(w, r)
	}))
	defer server.Close()
	file := filepath.Join(dir, "beside.yaml")
	for path, text := range map[string]string{filepath.Join(dir, "fp-token"): token, file: "apiVersion: parliament/v0\n" +
		"kind: Simulators\nflightpath: {address: '" + server.URL + "', tokenFile: fp-token}\n"} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if cfg.Networks, err = fabrics.ReadConfig(file, "site.yaml", cfg.Fleet.Site, false); err != nil {
		t.Fatal(err)
	}
	above, lose := cfg, (func(string) func())(nil)
	if parts != nil {
		above, lose = apart(t, cfg, parts)
	}
	d := drive(t, above)
	d.event(0, "network-unknown", "", "no-answer")
	was := d.networks()
	if n := was.Networks["net"]; n.Phase != "unknown" || n.Reason != "no-answer" || !slices.Contains(was.Why, "network-unknown") {
		t.Errorf("without it the status has %+v", was)
	}
	var not struct{ Reason string }
	snap := `{"file": "` + filepath.Join(dir, "snap") + `"}`
	if code := d.call("POST", "snapshot", snap, &not); code != 409 || not.Reason != "network-unknown" {
		t.Errorf("a snapshot answered %d %s", code, not.Reason)
	}
	if code := d.call("POST", "networks/start", `{"network": "net"}`, &not); code != 502 || not.Reason != "no-answer" {
		t.Errorf("a start answered %d %s", code, not.Reason)
	}
	there.Store(true)
	d.event(0, "network", fake.Network, "up")
	d.act("networks/fault", `{"network": "`+fake.Network+`", "kind": "api-down", "on": true}`)
	if code := d.call("POST", "snapshot", snap, nil); code != 200 {
		t.Errorf("a snapshot answered %d", code)
	}
	d.act("networks/fault", `{"network": "`+fake.Network+`", "kind": "api-down", "on": false}`)
	if code := d.call("POST", "restore", snap, nil); code != 200 {
		t.Errorf("a restore answered %d", code)
	}
	if got := d.networks().Networks[fake.Network].Faults; len(got) != 1 {
		t.Errorf("restored, the faults are %+v", got)
	}

	if parts != nil { // one is lost while it is away
		seq := d.status().Seq
		there.Store(false)
		d.event(seq, "network-unknown", "", "no-answer")
		back := lose("r1")
		d.event(seq, "part-unknown", "r1", "no-answer")
		d.act("facts/path", `{"path": "cable", "out": true}`)
		back()
		d.event(seq, "part-back", "r1", "")
		there.Store(true)
		d.event(seq, "network", fake.Network, "up")
		if is := d.status(); is.Facts.Links[0].Up || !is.Facts.Paths["cable"].Out {
			t.Errorf("once all are back the cable is %+v", is.Facts)
		}
		d.act("facts/path", `{"path": "cable", "out": false}`)
	}

	d.act("networks/fault", `{"network": "`+fake.Network+`", "kind": "api-down", "on": false}`)
	d.stop()
	late.Store(3)
	cfg.From = filepath.Join(dir, "snap")
	d = drive(t, cfg)
	if late.Load() >= 0 {
		t.Error("it was there from the start")
	}
	if got := d.networks().Networks[fake.Network].Faults; len(got) != 1 {
		t.Errorf("begun from a snapshot, the faults are %+v", got)
	}
}

// nvlinked takes the port of its API again and again.
var nvlinked = `{nvlink: {gpuPort: '^card(\d)$', nmxc: {listen: "` + loopback.Own() + `:0"}}}`

const apiDown = `{"network": "net", "kind": "api-down", "on": `

// TestNetworksInside has them in the state, the changes, the acts and the snapshots of a site, over the next run too.
func TestNetworksInside(t *testing.T) {
	cfg := inside(t, "NVLink", nvlinked, site.JoinsAny)
	d := drive(t, cfg)
	d.event(0, "network", "net", "up")
	if was := d.networks(); was.Networks["net"].NVLink.NMXC == "" || slices.Contains(was.Why, "network-failed") {
		t.Errorf("the status has %+v", was)
	}
	if code := d.call("POST", "networks/start", `{"network": "net"}`, nil); code != 204 {
		t.Errorf("a restart of one that is up answered %d", code)
	}
	var not struct{ Reason string }
	if code := d.call("POST", "networks/start", `{"network": "wan"}`, &not); code != 400 || not.Reason != "invalid" {
		t.Errorf("a restart of none answered %d %s", code, not.Reason)
	}
	if code := d.call("POST", "networks/period", `{"network": "net"}`, &not); code != 409 || not.Reason != "no-limit" {
		t.Errorf("a period of one without limits answered %d %s", code, not.Reason)
	}
	if d.act("networks/fault", apiDown+"true}"); len(d.networks().Networks["net"].Faults) != 1 {
		t.Error("the fault is not there")
	}
	d.act("schedule/add", `{"act": "networks-fault", "body": `+apiDown+`false}, "after": "1h"}`)
	file := `{"file": "` + filepath.Join(filepath.Dir(cfg.Fleet.Dir), "snap") + `"}`
	if code := d.call("POST", "snapshot", file, nil); code != 200 {
		t.Fatalf("a snapshot answered %d", code)
	}
	faulty := d.networks().Networks["net"].Faults

	d.act("networks/fault", apiDown+"false}")
	if code := d.call("POST", "restore", file, nil); code != 200 {
		t.Fatalf("a restore answered %d", code)
	}
	if got := d.networks().Networks["net"].Faults; !reflect.DeepEqual(got, faulty) {
		t.Errorf("restored, the faults are %+v", got)
	}

	d.stop()
	cfg.From = filepath.Join(filepath.Dir(cfg.Fleet.Dir), "snap")
	d = drive(t, cfg)
	d.event(0, "network-fault", "net/api-down", "on")
	if got := d.schedule().Entries; len(got) != 1 {
		t.Errorf("in the next run there wait %+v", got)
	}

	// A site without the networks does not take it.
	d.stop()
	cfg.From, cfg.Networks = "", nil
	d = drive(t, cfg)
	var no struct{ Reason string }
	if code := d.call("POST", "restore", file, &no); code != 409 || no.Reason != "other-networks" {
		t.Errorf("a site without networks answered %d %s", code, no.Reason)
	}
	if n := d.networks(); n.Networks == nil || len(n.Networks) != 0 {
		t.Errorf("a site without networks has %+v", n.Networks)
	}
	if code := d.call("POST", "networks/start", `{"network": "net"}`, &not); code != 400 {
		t.Errorf("a restart without networks answered %d", code)
	}
	if code := d.call("POST", "networks/period", `{"network": "net"}`, &not); code != 400 || not.Reason != "invalid" {
		t.Errorf("a period without networks answered %d %s", code, not.Reason)
	}
	if _, err := os.Stat(filepath.Join(cfg.Fleet.Dir, "networks")); err != nil {
		t.Errorf("what the networks had was not kept: %v", err)
	}
	d.stop()
	cfg.Fresh = true
	drive(t, cfg)
	if _, err := os.Stat(filepath.Join(cfg.Fleet.Dir, "networks")); !os.IsNotExist(err) {
		t.Errorf("the site is anew, and its networks' files are there: %v", err)
	}
}

func TestANetworkInsideFails(t *testing.T) {
	d := drive(t, inside(t, "Ethernet 25", `{ethernet: {taps: ["n-1/card1=no-such-tap"]}}`, ""))
	d.until("the network without its tap fails", 0, 1, func(e told) bool {
		return e.Kind == "network-failed" && e.Key == "net" && e.Value == "not-started" && e.Error != ""
	})
	was := d.networks()
	if n := was.Networks["net"]; n.Phase != "failed" || n.Reason != "not-started" || n.Error == "" ||
		!slices.Contains(was.Why, "network-failed") {
		t.Errorf("the status has %+v", was)
	}
}
