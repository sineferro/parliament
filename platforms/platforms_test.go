// SPDX-License-Identifier: BSD-3-Clause

package platforms

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/roost/platform"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/site"
)

const rackRoost = "../examples/rack/roost"

// sited is a site with one enclosure of each kind, on a feed.
func sited(kinds string, enclosures ...string) string {
	text := "apiVersion: parliament/v0\nkind: Site\nplaces: {r1: {kind: rack}}\nfeeds: {whip: {at: r1}}\nkinds:\n"
	for line := range strings.Lines(kinds) {
		text += "  " + line
	}
	return text + "\nenclosures:\n  " + strings.Join(enclosures, "\n  ") + "\n"
}

const aTray = "t: {kind: k, at: r1, feeds: {from: [whip]}}"

func read(roost, text string) (*site.Site, error) {
	return site.ReadWith(strings.NewReader(text), Of(roost))
}

func TestLeftOut(t *testing.T) {
	s, err := read(rackRoost, sited(`k: {platform: tray, ports: ["gpu0-nvlink{0..1}", hca0, host.cable.1]}`, aTray))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"gpu0-nvlink0": 4, "gpu0-nvlink1": 4, "hca0": 4, "host.cable.1": 1}
	if k := s.Kinds["k"]; k.Feed != "feed" || !maps.Equal(k.Ports, want) {
		t.Errorf("it is %+v", k)
	}
}

// What a file says and what it leaves out come to one site.
func TestWrittenAgrees(t *testing.T) {
	for name, k := range map[string]string{
		"all": `k: {platform: tray, bundle: b1, feed: feed, powered: {host.power: "on"}, load: "q:chassis.power", leaks: [leak0],
    ports: {"gpu0-nvlink{0..1}": 4, host.cable.Eth0: 4}}`,
		"nothing":                   "k: {platform: tray}",
		"a reset that ends late":    `k: {platform: tray, releasesPerst: [{host.power: "on"}, {host.power: powering-off}]}`,
		"what makes one port ready": `k: {platform: tray, ports: {hca0: {powered: {host.boot-progress: OSRunning}}}}`,
		"keys that a machine may have": `k: {platform: tray, powered: {node.power: main, host.boot-progress: OSRunning,
    host.setting.x: y, host.cable.1: z, "q:gpu0.serial": a, "f:gpu0.absent": b, gpu0.health: ok, hca0.link-width: "4",
    "q:/redfish/v1/Chassis/1#/A": c, host.resets: "1", "q:gpu0.part-number": d, "q:gpu0.uuid": e, "q:gpu0.guid": f,
    "q:hca0.guid.1": g, "q:hca0.mac.1": h}}`,
	} {
		if _, err := read(rackRoost, sited(k, aTray)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestWrittenDiffers(t *testing.T) {
	const ports = "gpu0-nvlink0, gpu0-nvlink1, gpu1-nvlink0, gpu1-nvlink1, hca0, hca1"
	for name, c := range map[string]struct{ kind, says string }{
		"a feed": {"platform: tray, feed: other",
			`kinds.k.feed: not as the platform is: "other" is no external feed of it, and it has feed`},
		"a lower width": {`platform: switch, ports: {"p{0..7}": 2, p9: 1}`,
			"p0, p1, p2, p3, p4, p5, p6, p7: a width of 2, and the link has 4"},
		"a higher width": {"platform: tray, ports: {hca1: 8, hca0: 4}",
			"kinds.k.ports: not as the platform is: hca1: a width of 8, and"},
		"no such port": {"platform: tray, ports: [hca9]", "hca9: no component with a link, and it has " + ports},
		"no link":      {"platform: tray, ports: [gpu0]", "gpu0: no component with a link"},
		"no such computer": {"platform: tray, ports: [dpu.cable.1]",
			"dpu.cable.1: no card of a computer, and its computers are host"},
		"a load of no signal": {`platform: tray, load: "q:chassis.nope"`,
			`kinds.k.load: not as the platform is: "q:chassis.nope" is no signal of it, and it has chassis.power`},
		"the identity of no part": {`platform: tray, powered: {"q:gpu9.uuid": x}`, `"q:gpu9.uuid" is no signal of it`},
		"a load of no key":        {"platform: tray, load: power", `"power" is no machine key`},
		"a load of words":         {"platform: tray, load: host.power", "no number of watts"},
		"a key of nothing": {`platform: tray, powered: {hots.power: "on"}`,
			`kinds.k.powered: not as the platform is: "hots.power" is of nothing`},
		"a key that is not there": {`platform: tray, powered: {gpu0.power: "on"}`,
			`"gpu0.power" is a key at which it holds nothing`},
		"a setting of a part": {"platform: tray, powered: {gpu0.setting.x: y}", "is of no computer, and it has host"},
		"a word that never is": {`platform: shelf, delivers: {output.power: "On"}`,
			`output.power is never "On", and may be off, on, powering-off, powering-on`},
		"a share that is no input": {"platform: shelf, share: shelf.power",
			`kinds.k.share: not as the platform is: "shelf.power" is no signal`},
		"a given value": {`platform: shelf, powered: {"i:shelf.power": "1"}`,
			`"i:shelf.power" is no signal with input: true`},
		"a key of one port, in the second of two": {
			`platform: tray, ports: {hca0: {powered: [{host.power: "on"}, {gpu0.power: "on"}]}}`,
			`kinds.k.ports.hca0.powered: not as the platform is: "gpu0.power" is a key`},
		"a reset that ends by a word that never is": {`platform: tray, releasesPerst: {host.power: "yes"}`,
			`kinds.k.releasesPerst: not as the platform is: host.power is never "yes"`},
		"a reset at no choice": {"platform: tray, perst: gpu0.perst",
			`kinds.k.perst: not as the platform is: "gpu0.perst" is no choice of a component`},
		"a detector": {"platform: tray, leaks: [leak0, leak1]",
			"kinds.k.leaks: not as the platform is: leak1: no component, and it has"},
		"a flow sensor": {"platform: tray, flows: [flow0]",
			"chassis, gpu0, gpu0-nvlink0, gpu0-nvlink1, gpu1, gpu1-nvlink0, gpu1-nvlink1, hca0 and 2 more"},
		"a bundle": {"platform: tray, bundle: b9", `kinds.k.bundle: not as the platform is: "b9", and it has b1`},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := read(rackRoost, sited("k: {"+c.kind+"}", aTray))
			if s != nil || !errors.Is(err, ErrOther) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("it gives %v, want %s", err, c.says)
			}
		})
	}
}

func TestEveryError(t *testing.T) {
	_, err := read(rackRoost, sited("k: {platform: tray, feed: a, bundle: b9, ports: {hca0: 1, x: 1}}\n"+
		"m: {platform: nope}\nn: {platform: switch, feed: b}", aTray, "u: {kind: m, at: r1}"))
	for _, says := range []string{"kinds.k.feed", "kinds.k.bundle", "x: no component", "hca0: a width of 1",
		`kinds.m.platform: no such platform: "nope", and the roost has ibswitch, server, shelf, switch, tray`, "kinds.n.feed"} {
		if err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%v does not say %s", err, says)
		}
	}
}

// An attached node may serve what this roost does not have. Its kind then has to say all itself.
func TestAttached(t *testing.T) {
	const far = "t: {kind: k, at: r1, attach: h:1}"
	s, err := read(rackRoost, sited("k: {platform: far, feed: ac, ports: {a: 3}}", far))
	if err != nil || s.Kinds["k"].Feed != "ac" {
		t.Errorf("it gives %v", err)
	}
	if _, err := read(rackRoost, sited("k: {platform: far, ports: [a]}", far)); !errors.Is(err, site.ErrRoost) {
		t.Errorf("with a width that nobody says it gives %v", err)
	}
	if _, err := read(rackRoost, sited("k: {platform: far}", far, "u: {kind: k, at: r1}")); !errors.Is(err, ErrNone) {
		t.Errorf("beside one that is started it gives %v", err)
	}
	if _, err := read(rackRoost, sited("k: {platform: tray, feed: ac}", far)); !errors.Is(err, ErrOther) {
		t.Errorf("of a platform that is there it gives %v", err)
	}
}

func TestBundles(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "platforms/tray"), os.DirFS(rackRoost+"/platforms/tray")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "roost.yaml"), []byte("apiVersion: roost/v1\nkind: Roost\n"), 0o600)
	bundles := filepath.Join(dir, "platforms/tray/bundles")
	one, err := os.ReadFile(filepath.Join(bundles, "b1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(bundles, "b2.yaml"), one, 0o600)
	_, err = read(dir, sited("k: {platform: tray}", aTray))
	if err == nil || !strings.Contains(err.Error(), "it is left out, and it has b1, b2") {
		t.Errorf("without one of two it gives %v", err)
	}
	if _, err := read(dir, sited("k: {platform: tray, bundle: b2}", aTray)); err != nil {
		t.Errorf("with one of two it gives %v", err)
	}
	os.WriteFile(filepath.Join(dir, "platforms/tray/hardware.yaml"), []byte("kind: Hardware\n"), 0o600)
	if _, err := read(dir, sited("k: {platform: tray, bundle: b2}", aTray)); !errors.Is(err, platform.ErrVersion) ||
		!strings.Contains(err.Error(), "kinds.k.platform: ") {
		t.Errorf("a platform that is broken gives %v", err)
	}
	if _, err := read(bundles, sited("k: {platform: tray}", aTray)); !errors.Is(err, ErrRoost) {
		t.Errorf("no roost gives %v", err)
	}
}

func TestPerst(t *testing.T) {
	for says, values := range map[string][]string{
		"": {"asserted", "released"},
		`"slot.perst" has the values asserted, held, and not asserted and released`: {"asserted", "held"},
		`"slot.perst" has the values free, released, and not asserted and released`: {"released", "free"},
		`"slot.perst" has the values off, on, and not asserted and released`:        {"on", "off"},
	} {
		slot := platform.Component{Choices: map[string]platform.Choice{"perst": {Values: values}}}
		is := check{where: "kinds.k", hw: &platform.Hardware{Components: map[string]platform.Component{"slot": slot}}}
		is.perst(&site.Kind{Perst: "slot.perst"})
		err := errors.Join(is.wrong...)
		if (err != nil) != (says != "") || err != nil && err.Error() != "kinds.k.perst: not as the platform is: "+says {
			t.Errorf("%q gives %v", values, err)
		}
	}
}

// A machine that takes power by several feeds has all of them, whatever its kind says.
func TestAPlatformWithTwoFeeds(t *testing.T) {
	const (
		one   = "t: {kind: k, at: r1, feeds: {from: [whip]}}"
		apart = "t: {kind: k, at: r1, feeds: {from: {feed-a: whip, feed-b: whip}}}"
	)
	for _, c := range []struct{ kind, row, says string }{
		{"platform: server", one, ""},
		{"platform: server", apart, ""},
		{"platform: server, feed: [feed-b, feed-a]", apart, ""},
		{"platform: server, feed: feed-a", one,
			"kinds.k.feed: not as the platform is: it leaves out feed-b, without which the machine may run on"},
		{"platform: server, feed: [feed-a, feed-b, feed-c]", one,
			`kinds.k.feed: not as the platform is: "feed-c" is no external feed of it, and it has feed-a, feed-b`},
		{"platform: tray", apart,
			`enclosures.t.feeds.from: not as a site file is written: "feed-a" is no feed of its machine, which has feed`},
	} {
		s, err := read(rackRoost, sited("k: {"+c.kind+"}", c.row))
		if c.says != "" {
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Errorf("%s with %s gives %v, want %s", c.kind, c.row, err, c.says)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s with %s gives %v", c.kind, c.row, err)
		} else if k := s.Kinds["k"]; k.Feed != "" || !slices.Equal(k.Feeds, []string{"feed-a", "feed-b"}) {
			t.Errorf("%s with %s has the feeds %q, %q", c.kind, c.row, k.Feed, k.Feeds)
		}
	}
}

// No feed that an enclosure names can be one of a machine without any.
func TestFeedsOfAPlatformWithoutAny(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(rackRoost)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "platforms/tray/hardware.yaml")
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file, []byte(strings.Replace(string(text), "{external: true}", "{}", 1)), 0o600)
	_, err = read(dir, sited("k: {platform: tray}", "t: {kind: k, at: r1, feeds: {from: {feed: whip}}}"))
	const says = "kinds.k.feed: not as the platform is: it has none, and t names what feeds each"
	if err == nil || !strings.Contains(err.Error(), says) {
		t.Errorf("it gives %v", err)
	}
	if _, err := read(dir, sited("k: {platform: tray}", aTray)); err != nil {
		t.Errorf("with a list it gives %v", err)
	}
}

// numbered is a roost whose platform tray shows the serial number of gpu0, and none of gpu1.
func numbered(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(rackRoost)); err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(dir, "platforms/tray/controllers/bmc/L1.yaml")
	text, err := os.ReadFile(set)
	if err != nil {
		t.Fatal(err)
	}
	row := "  - {at: \"/redfish/v1/Systems/1/Processors/GPU_1#/SerialNumber\", source: \"q:gpu1.serial\"}\n"
	os.WriteFile(set, []byte(strings.Replace(string(text), row, "", 1)), 0o600)
	return dir
}

func TestCards(t *testing.T) {
	const outer = "o: {kind: k, at: r1}"
	kinds := func(identity string) string {
		return "k: {platform: tray}\nc: {platform: tray, identity: " + identity + "}\nfar: {platform: far, identity: x, feed: ac}"
	}
	for _, c := range []struct{ identity, inner, says string }{
		{"gpu0", "i: {kind: c, in: o, part: gpu0}", ""},
		{"gpu1", "i: {kind: c, in: o}",
			`kinds.c.identity: not as the platform is: it shows no serial number of "gpu1", and it does of gpu0`},
		{"nope", "i: {kind: c, in: o}", `kinds.c.identity: not as the platform is: it shows no serial number of "nope"`},
		{"gpu0", `"i{1..2}": {kind: c, in: o, part: "gpu{0..1}"}`,
			`enclosures.i2.part: not as the platform is: tray shows no serial number of "gpu1", and it does of gpu0`},
		{"gpu0", "i: {kind: far, in: o, part: gpu1, attach: h:1}", "enclosures.i.part: "},
		{"gpu0", "i: {kind: c, in: p, part: slot}\n  p: {kind: far, at: r1, attach: h:1}", ""},
	} {
		_, err := read(numbered(t), sited(kinds(c.identity), outer, "f: {kind: far, at: r1, attach: h:2}", c.inner))
		if c.says == "" && err != nil || c.says != "" && (!errors.Is(err, ErrOther) || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%s as %s gives %v, want %q", c.inner, c.identity, err, c.says)
		}
	}
}

func TestAPlatformWithoutAFeed(t *testing.T) {
	for written, says := range map[string]string{
		"":      "",
		"inner": `kinds.k.feed: not as the platform is: "inner" is no external feed of it, and it has none`,
	} {
		sources := map[string]platform.PowerSource{"inner": {}}
		k := site.Kind{Feed: written}
		is := check{where: "kinds.k", hw: &platform.Hardware{Power: platform.Power{Sources: sources}}}
		is.feed(&k)
		err := errors.Join(is.wrong...)
		if k.Feed != written || (err != nil) != (says != "") || err != nil && err.Error() != says {
			t.Errorf("%q is %q, %v", written, k.Feed, err)
		}
	}
}

// The part that is a machine's BMC is the one that tyto takes for it.
func TestBMC(t *testing.T) {
	wired := map[string]platform.Wiring{"bmc": {Flash: []string{"ctl*", "bios"}}}
	rules := map[string]platform.FirmwareRule{"mcu.image": {RealisedBy: "controller-reset"},
		"rom.image": {RealisedBy: "dc-cycle"}}
	image := []string{"image"}
	for name, c := range map[string]struct {
		parts map[string]platform.Component
		want  string
	}{
		"by its name": {map[string]platform.Component{"bmc": {Kind: "x"}, "b0": {Kind: "bmc"}}, "bmc"},
		"by its kind": {map[string]platform.Component{"b0": {Kind: "bmc"}, "ctl0": {Kind: "mcu", Firmware: image}}, "b0"},
		"by the image it holds": {map[string]platform.Component{"ctl0": {Kind: "mcu", Firmware: image},
			"bios": {Kind: "rom", Firmware: image}}, "ctl0"},
		"two of its kind": {map[string]platform.Component{"b0": {Kind: "bmc"}, "b1": {Kind: "bmc"}}, ""},
		"another's image": {map[string]platform.Component{"far0": {Kind: "mcu", Firmware: image}}, ""},
		"none":            {map[string]platform.Component{"bios": {Kind: "rom", Firmware: image}}, ""},
	} {
		if got := bmcOf(&platform.Hardware{Components: c.parts, Wiring: wired, FirmwareRules: rules}); got != c.want {
			t.Errorf("%s it is %q, want %q", name, got, c.want)
		}
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(rackRoost)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "platforms", "tray", "hardware.yaml")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	with := strings.Replace(string(b), "\ncomponents:\n", "\ncomponents:\n  b0: {kind: bmc}\n", 1)
	if err := os.WriteFile(file, []byte(with), 0o600); err != nil || with == string(b) {
		t.Fatal(err, "or the platform has no components")
	}
	if s, err := read(dir, sited("k: {platform: tray}", aTray)); err != nil || s.Kinds["k"].BMC != "b0" {
		t.Errorf("a kind has %+v, %v", s, err)
	}
}

// Each platform of the roost of a real node, and more of which the BMC has another name, has the BMC that the node says.
func TestTheBMCIsWhatTheNodeSays(t *testing.T) {
	_, roost := realnode.Need(t)
	dir := filepath.Join(t.TempDir(), "roost")
	if err := os.CopyFS(dir, os.DirFS(roost)); err != nil {
		t.Fatal(err)
	}
	t.Setenv(realnode.Roost, dir)
	const kind, parts = "components:\n  bmc: {kind: bmc, firmware: [image]}", "wiring:\n  bmc: {power: host, flash: [bmc]}"
	for name, c := range map[string]struct{ parts, wiring, image, want string }{
		"as it is":     {kind, "bmc", "bmc.image", "bmc"},
		"by its kind":  {"components:\n  b0: {kind: bmc, firmware: [image]}", "b0", "bmc.image", "b0"},
		"by its image": {"components:\n  c0: {kind: mcu, firmware: [image]}", "c0", "mcu.image", "c0"},
		"by none that it is": {"components:\n  c0: {kind: mcu, firmware: [image]}\n  c1: {kind: mcu, firmware: [image]}",
			"c*", "mcu.image", ""},
	} {
		t.Run(name, func(t *testing.T) {
			at := filepath.Join(dir, "platforms", "levels")
			levels := os.DirFS(filepath.Join(roost, "platforms", "levels"))
			if err := errors.Join(os.RemoveAll(at), os.CopyFS(at, levels)); err != nil {
				t.Fatal(err)
			}
			change := func(file string, change ...string) {
				b, err := os.ReadFile(filepath.Join(at, file))
				if err != nil {
					t.Fatal(err)
				}
				text := strings.NewReplacer(change...).Replace(string(b))
				if err := os.WriteFile(filepath.Join(at, file), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			change("hardware.yaml", kind, c.parts, parts, strings.Replace(parts, "[bmc]", `["`+c.wiring+`"]`, 1),
				"bmc.image:", c.image+":")
			for _, bundle := range []string{"b1", "b2", "b3"} {
				change("bundles/"+bundle+".yaml", "bmc.image:", c.image+":")
			}
			address, _ := realnode.Serve(t, nil, "levels", "--bundle", "b1")
			s, err := read(dir, sited("k: {platform: levels, bundle: b1}", aTray))
			if err != nil {
				t.Fatal(err)
			}
			if is, says := s.Kinds["k"].BMC, bmcOfNode(t, address); is != says || is != c.want {
				t.Errorf("it is %q, and %q for the node; want %q", is, says, c.want)
			}
		})
	}
}

func bmcOfNode(t *testing.T, address string) string {
	t.Helper()
	c, err := nodeapi.Dial(address, realnode.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b, err := c.Read(t.Context(), "machine-structure", "")
	var is struct {
		Structure struct {
			Controllers []struct{ Controller, Component string }
		}
	}
	if err != nil || json.Unmarshal(b, &is) != nil || len(is.Structure.Controllers) != 1 {
		t.Fatalf("the structure of the node: %.300s, %v", b, err)
	}
	return is.Structure.Controllers[0].Component
}

// What takes a cap is one input that alone says how much each of some parts may draw.
func TestCapOf(t *testing.T) {
	signals := map[string]platform.Signal{"cap": {From: "700", Input: true}, "other": {From: "700", Input: true},
		"one.cap": {From: "cap"}, "two.cap": {From: "one.cap"}, "fixed": {From: "700"},
		"one.temp0": {From: "40"},
		"hot.cap":   {From: "past(one.temp0.upper-critical, 400, 700)"},
		"least.cap": {From: "min(two.cap, past(one.temp0.upper-critical, 400, 700))"},
		"both.cap":  {From: "min(cap, other)"}, "sum.cap": {From: "sum(cap, 5)"}, "most.cap": {From: "max(cap, 500)"}}
	part := func(name, by string) physics.Part {
		return physics.Part{Name: name, Cap: by, Tells: map[string]string{physics.Power: name + ".power"}}
	}
	mute := physics.Part{Name: "mute", Cap: "cap"}
	taken := &site.Cap{Signal: "cap", Parts: []string{"q:one.power", "q:two.power"}}
	for name, c := range map[string]struct {
		parts []physics.Part
		want  *site.Cap
	}{
		"the input itself":      {[]physics.Part{part("one", "cap"), part("two", "cap")}, taken},
		"by what each part has": {[]physics.Part{part("one", "one.cap"), part("two", "two.cap")}, taken},
		"beside parts that take none": {[]physics.Part{part("one", "cap"), part("x", ""), part("two", "cap"),
			part("y", "fixed")}, taken},
		"no part with a cap":          {[]physics.Part{part("one", "")}, nil},
		"no input":                    {[]physics.Part{part("one", "fixed")}, nil},
		"an input for each":           {[]physics.Part{part("one", "cap"), part("two", "other")}, nil},
		"the least of it and a limit": {[]physics.Part{part("one", "least.cap"), part("two", "cap")}, taken},
		"the least of two inputs":     {[]physics.Part{part("one", "both.cap")}, nil},
		"a limit alone":               {[]physics.Part{part("one", "hot.cap")}, nil},
		"a sum that lets more in":     {[]physics.Part{part("one", "sum.cap")}, nil},
		"the most of it and a number": {[]physics.Part{part("one", "most.cap")}, nil},
		"one that tells no watts":     {[]physics.Part{part("one", "cap"), mute}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := capOf(&platform.Hardware{Signals: signals}, &physics.Device{Parts: c.parts})
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("it is %+v, want %+v", got, c.want)
			}
		})
	}
	if got := capOf(&platform.Hardware{Signals: signals}, nil); got != nil {
		t.Errorf("without physics it is %+v", got)
	}
}
