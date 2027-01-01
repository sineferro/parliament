// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/fabric"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// Two networks of InfiniBand run beside each other here, whose ports have names that no program guesses.
const planned = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
networks:
  compute: {technology: HDR}
  storage: {technology: EDR}
  lan: {technology: Ethernet 25}
  nvl: {technology: NVLink}
  odd: {technology: NVLink}
  fast: {technology: XDR}
  mixed: {technology: NDR}
  bare: {technology: NDR}
  twice: {technology: NDR}
  nameless: {technology: NDR}
kinds:
  host:
    platform: host
    ports: {"card{0..1}": 1, eth9: 1, gpu3-nvlink0: 1, port-a: 1, "x{0..3}": 1}
    network:
      card0: {of: compute}
      card1: {of: storage}
      eth9: {of: lan}
      gpu3-nvlink0: {of: nvl}
      port-a: {of: odd}
      x0: {of: fast}
      x1: {of: mixed, technology: HDR}
      x2: {of: twice}
      x3: {of: nameless}
  leaf:
    platform: leaf
    ports: {"a/{1..2}": 1, "b/{1..2}": 1, uplink: 1, spare: 1, m: 1, "t1-{1..2}": 1, x: 1, f: 1, o: 1}
    network:
      "a/{1..2}": {of: compute, joins: any, number: "{7..8}"}
      "b/{1..2}": {of: storage, joins: any}
      uplink: {of: lan, joins: any}
      spare: {of: nvl, joins: any}
      f: {of: fast, joins: any}
      m: {of: mixed, joins: any, number: 1}
      "t1-{1..2}": {of: twice, joins: any}
      x: {of: nameless, joins: any}
      o: {of: odd, joins: any}
enclosures:
  "host-{1..2}": {kind: host, at: r1}
  leaf-1: {kind: leaf, at: r1}
links:
  - {a: "host-{1..2}/card0", b: "leaf-1/a/{1..2}", path: "c{1..2}"}
  - {a: "host-{1..2}/card1", b: "leaf-1/b/{1..2}", path: "s{1..2}"}
  - {a: host-1/eth9, b: leaf-1/uplink, path: e}
  - {a: host-1/gpu3-nvlink0, b: leaf-1/spare, path: n}
  - {a: host-1/port-a, b: leaf-1/o, path: o}
  - {a: host-1/x0, b: leaf-1/f, path: f}
  - {a: host-1/x1, b: leaf-1/m, path: m}
  - {a: host-1/x2, b: leaf-1/t1-1, path: t}
  - {a: host-1/x3, b: leaf-1/x, path: x}
`

func fitted(t *testing.T, networks string) (*Config, error) {
	t.Helper()
	s, err := site.Read(strings.NewReader(planned))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "networks.yaml")
	os.WriteFile(path, []byte("apiVersion: parliament/v0\nkind: Simulators\nnetworks:\n"+networks), 0o600)
	return ReadConfig(path, "planned.yaml", s, false)
}

const programs = "ibsim: i, umad2sim: u, opensm: o"

func TestANetworkIsAsTheSiteHasIt(t *testing.T) {
	c, err := fitted(t, "  compute: {infiniband: {"+programs+", manager: host-2/card0}}\n"+
		"  storage: {infiniband: {"+programs+"}}\n"+
		"  lan: {ethernet: {uplink: leaf-1/swp64=up0}}\n  nvl: {nvlink: {primary: leaf-1}}\n")
	if err != nil {
		t.Fatal(err)
	}
	compute, storage := c.networks["compute"], c.networks["storage"]
	if compute.infiniband.Speed != "HDR" || storage.infiniband.Speed != "EDR" {
		t.Errorf("they run as %s and %s", compute.infiniband.Speed, storage.infiniband.Speed)
	}
	at := func(port string) fabric.End { return fabric.End{Enclosure: "leaf-1", Port: port} }
	if n, is := compute.infiniband.SwitchPort(at("a/2")); !is || n != 8 {
		t.Errorf("a port with a number is %d, %v", n, is)
	}
	if n, is := storage.infiniband.SwitchPort(at("b/2")); !is || n != 2 {
		t.Errorf("a port without one is %d, %v", n, is)
	}
	if _, is := compute.infiniband.SwitchPort(at("b/2")); is {
		t.Error("the port of another network is one")
	}
	card := fabric.End{Enclosure: "host-1", Port: "card0"}
	if !compute.infiniband.Adapter(card) || compute.infiniband.Adapter(at("a/1")) || storage.infiniband.Adapter(card) {
		t.Error("the adapters are others")
	}
	if on := c.networks["lan"].ethernet.SwitchPort; !on(at("uplink")) || on(fabric.End{Enclosure: "host-1", Port: "eth9"}) {
		t.Error("the switch's port is another")
	}

	// Each has its own cables. One that is plugged into another network's port leads nowhere.
	all := reconcile.Cables{Links: []facts.LinkState{{A: "host-1/card0", B: "leaf-1/a/1", Up: true},
		{A: "host-2/card0", B: "leaf-1/a/2", To: "leaf-1/b/2", Up: true}, {A: "host-1/card1", B: "leaf-1/b/1", Up: true}},
		Enclosures: map[string]reconcile.Powered{"host-1": {On: true}, "host-2": {On: true}, "leaf-1": {On: true}}}
	got := compute.stateOf(all)
	if len(got.Links) != 2 || !got.Links[0].Up || got.Links[1].Up || got.Links[1].To != (fabric.End{}) ||
		len(got.Enclosures) != 3 {
		t.Errorf("one network sees %+v", got)
	}
	if got := storage.stateOf(all); len(got.Links) != 1 || got.Links[0].A.Port != "card1" || len(got.Enclosures) != 2 {
		t.Errorf("the other sees %+v", got)
	}
}

func TestANetworkThatTheSiteHasOtherwise(t *testing.T) {
	ib := " {infiniband: {" + programs
	const limits = ", data: {listen: ':1', ports: [host-1/card0], limits: [30MB/s, "
	for _, c := range []struct{ networks, want string }{
		{"  wan: {ethernet: {}}",
			"networks.wan: planned.yaml has no such network"},
		{"  compute: {ethernet: {}}",
			"networks.compute.ethernet: planned.yaml has the network as HDR"},
		{"  lan:" + ib + "}}",
			"networks.lan.infiniband: planned.yaml has the network as Ethernet 25"},
		{"  compute: {nvlink: {}}",
			"networks.compute.nvlink: planned.yaml has the network as HDR"},
		{"  fast:" + ib + "}}",
			"networks.fast.infiniband: planned.yaml: InfiniBand is simulated as EDR, HDR or NDR"},
		{"  mixed:" + ib + "}}",
			"networks.mixed: planned.yaml: x1 of the kind host is HDR in a network of NDR"},
		{"  bare:" + ib + "}}",
			"networks.bare: planned.yaml has no cable of it"},
		{"  twice:" + ib + "}}",
			""},
		{"  nameless:" + ib + "}}",
			"networks.nameless: planned.yaml: x of the kind leaf has no number"},
		{"  odd: {nvlink: {}}",
			"networks.odd.nvlink.gpuPort: planned.yaml has the adapter's port port-a"},
		{"  nvl: {nvlink: {primary: host-1}}",
			"networks.nvl.nvlink.primary: planned.yaml has no switch host-1 in the network"},
		{"  compute:" + ib + ", manager: host-1/card1}}",
			"networks.compute.infiniband.manager: planned.yaml has no adapter's port host-1/card1"},
		{"  compute:" + ib + ", manager: leaf-1/a/1}}",
			"networks.compute.infiniband.manager: planned.yaml has no adapter's port leaf-1/a/1"},
		{"  compute:" + ib + limits + "leaf-1/b/1=1MB/s]}}}",
			"networks.compute.infiniband.data.limits: planned.yaml has no cable at leaf-1/b/1 in the network"},
		{"  compute:" + ib + limits + "leaf-1/a/3=1MB/s]}}}",
			"networks.compute.infiniband.data.limits: planned.yaml has no cable at leaf-1/a/3 in the network"},
		{"  compute:" + ib + limits + "host-2/card0=1MB/s, leaf-1/a/2=2MB/s]}}}",
			"networks.compute.infiniband.data.limits: planned.yaml has host-2/card0 and leaf-1/a/2 as the ends of one cable"},
		{"  compute:" + ib + limits + "host-2/card0=1MB/s, leaf-1/a/1=2MB/s]}}}",
			""},
		{"  lan: {ethernet: {uplink: host-1/up=up0}}",
			"networks.lan.ethernet.uplink: planned.yaml has no switch host-1 in the network"},
	} {
		networks, want := c.networks, c.want
		_, err := fitted(t, networks)
		if want == "" {
			if err != nil {
				t.Errorf("%s: %v", networks, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "networks.yaml") {
			t.Errorf("%s: %v, want %q", networks, err, want)
		}
	}
	// What the site has is told there alone.
	for _, key := range []string{"speed: HDR", "switchPort: x", "adapterPort: x"} {
		if _, err := fitted(t, "  compute:"+ib+", "+key+"}}"); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v", key, err)
		}
	}
}

func TestPortsWithOneNumber(t *testing.T) {
	k := site.Kind{Network: map[string]site.Port{"a1": {Network: "ib", Joins: "any"}, "b1": {Network: "ib", Joins: "any"},
		"c1": {Network: "other", Joins: "any"}, "h1": {Network: "ib"}}}
	if _, bad := numbers(k, "ib"); !slices.Contains([]string{"a1", "b1"}, bad) {
		t.Errorf("two ports with one number, and %q is wrong", bad)
	}
	if by, bad := numbers(k, "other"); bad != "" || len(by) != 1 || by["c1"] != 1 {
		t.Errorf("there are %v and %q", by, bad)
	}
}
