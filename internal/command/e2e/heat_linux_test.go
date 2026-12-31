// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
)

// Two servers that air cools stand beside two that a loop cools, in a hall with one air handler. Every value is invented.
const (
	heatSite = `apiVersion: parliament/v0
kind: Site
clock: {scale: 20}
places:
  hall: {kind: hall, layout: hall}
  dry: {kind: rack, in: hall, at: row-1/1}
  wet: {kind: rack, in: hall, at: row-1/2}
kinds:
  air: {platform: gpu-node, load: "q:chassis.draw"}
  tray: {platform: liquid-tray, load: "q:host.draw"}
feeds: {power: {at: hall}}
loops:
  coolant: {at: hall, serves: [wet/main]}
plant: {file: plant.yaml}
enclosures:
  "air-{1..2}": {kind: air, at: "dry/air-{1..2}", feeds: {from: {feed-a: power, feed-b: power}}}
  "tray-{1..2}": {kind: tray, at: "wet/tray-{1..2}", feeds: {from: [power]}}
`
	heatPlant = `apiVersion: updraft/v1
kind: Plant
kinds:
  airHandlers:
    unit: {from: invented, flow: 3, fan: 1500, coil: {watts: 30000, difference: 25, flow: 3, water: 80}}
  loops:
    plates:
      from: invented
      coolant: pg25
      volume: 40
      pumps: 2
      pump: {head: 120, falls: 40, at: 60, watts: 400}
      unit: {flow: 50, drop: 20}
      common: {flow: 50, drop: 15}
      exchanger: {watts: 55000, difference: 19, flow: 50, water: 80}
  capping:
    program: {from: invented, delay: 5}
capping:
  servers: {kind: program, limit: 9000, most: 7500, of: ["dry/air-{1..2}"], from: invented}
rooms:
  hall:
    from: invented
    volume: 60
    structure: {stores: 200000, passes: 500}
    airHandlers:
      unit: {kind: unit, set: 22, water: {temperature: 8, flow: 80}}
loops:
  coolant: {kind: plates, water: {temperature: 30, flow: 80}, set: 36}
`
	heatHall = `apiVersion: roost/v1
kind: Hall
from: invented
size: [4000, 3000, 4000]
rows:
  row-1: {at: [1000, 1200], faces: south, racks: {"1": dry-rack, "2": wet-rack}}
`
	heatRack = `apiVersion: roost/v1
kind: Rack
from: invented
size: [600, 1200, 1100]
units: 24
foot: 90
inset: 100
slots:
`
)

// heatRoost is tyto's test roost with that hall.
func heatRoost(t *testing.T, tyto, roost string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "roost")
	if err := os.CopyFS(dir, os.DirFS(roost)); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"halls/hall.yaml": heatHall,
		"racks/dry-rack.yaml": heatRack + `  "air-{1..2}": {platform: gpu-node, unit: 2}` + "\n",
		"racks/wet-rack.yaml": heatRack + `  "tray-{1..2}": {platform: liquid-tray, unit: 4}` + "\n" +
			`manifolds: {main: {serves: ["tray-{1..2}"]}}` + "\n"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.CommandContext(t.Context(), tyto, "roost", "check", dir).CombinedOutput(); err != nil {
		t.Fatalf("tyto refuses the roost of the hall: %v\n%s", err, out)
	}
	return dir
}

// balance holds the plant to the machines, and both to the heat that air and coolant can carry. It says what does not add up. The
// factors leave room for what is still warming, and for the room's walls.
func (a asked) balance(reads func(name, key string) float64) (wrong []string) {
	a.Helper()
	var at struct {
		Plant struct {
			Feeds   map[string]struct{ Watts float64 }
			Devices map[string]struct{ Flow float64 }
			Loops   map[string]struct{ Supply, Return, Flow float64 }
			Rooms   map[string]struct {
				AirHandlers map[string]struct{ Watts float64 }
			}
		}
	}
	a.call("GET", "/v0/plant", "", &at)
	within := func(what string, got, want, factor float64) {
		if !(got >= want/factor && got <= want*factor) {
			wrong = append(wrong, fmt.Sprintf("%s: %.4g, and not %.4g", what, got, want))
		}
	}
	var drawn, air, coolant, flow float64
	for _, name := range []string{"air-1", "air-2"} {
		out := reads(name, "q:chassis.exhaust")
		drawn, air = drawn+reads(name, "q:chassis.draw"), air+out+reads(name, "q:chassis.shed")
		passes := reads(name, "i:chassis.airflow") / 60 // m3/s
		within("the air of "+name+", in m3/s", passes, at.Plant.Devices[name].Flow, 1.1)
		within("how much warmer it leaves "+name+", in K", out/(1.2*1005*passes), 13, 3)
	}
	within("the heat of what air cools", air, drawn, 1.2)
	for _, name := range []string{"tray-1", "tray-2"} {
		drawn, air = drawn+reads(name, "q:host.draw"), air+reads(name, "q:host.exhaust")+reads(name, "q:host.shed")
		coolant += reads(name, "q:host.heat-left") + reads(name, "q:host.heat-right")
		flow += reads(name, "i:host.flow-left") + reads(name, "i:host.flow-right")
	}
	l := at.Plant.Loops["coolant"]
	within("the draw of the feed", at.Plant.Feeds["power"].Watts, drawn, 1.1)
	within("the coolant that passes the trays, in l/min", flow, l.Flow, 1.05)
	within("the heat that the loop carries", l.Flow/6e4*3.9e6*(l.Return-l.Supply), coolant, 1.3)
	within("the heat that the water of the hall takes", at.Plant.Rooms["hall"].AirHandlers["unit"].Watts, air, 1.4)
	return wrong
}

// What the plant works out reaches the metal of real machines, and what they do reaches the plant. The test holds to which way
// each goes, and to what must add up whatever the numbers of either are.
func TestHeatOfRealNodes(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	run := runDir(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(run), "plant.yaml"), []byte(heatPlant), 0o600); err != nil {
		t.Fatal(err)
	}
	o, stop := launchWith(t, run, heatSite, "--tyto", tyto, "--roost", heatRoost(t, tyto, roost), "--accounts",
		accountsBeside(run))
	a := asked{operated: o}
	reads := func(name, key string) float64 {
		t.Helper()
		x, err := strconv.ParseFloat(a.state(name)[key], 64)
		if err != nil {
			t.Fatalf("%s has no number at %s", name, key)
		}
		return x
	}
	// The plant and the machines go on by themselves, and no event says that one is as warm as is waited for.
	comes := func(what string, is func() bool) {
		t.Helper()
		for !is() {
			var page struct{ Seq uint64 }
			o.call("GET", "/v0/changes?wait=1s&after="+strconv.FormatUint(o.seen, 10), "", &page)
			if o.seen = page.Seq; o.ctx.Err() != nil {
				t.Fatalf("it never came that %s", what)
			}
		}
	}
	posts := func(path, body string, want int) {
		t.Helper()
		if status := o.call("POST", path, body, nil); status != want {
			t.Fatalf("%s of %s answered %d", path, body, status)
		}
	}
	act := func(do, of, to string) {
		t.Helper()
		posts("/v0/plant/act", `{"do": "`+do+`", "of": "`+of+`"`+to+`}`, 204)
	}
	const (
		gpu, draw           = "q:gpu1.temp0", "q:chassis.draw"
		inlet, flow, supply = "i:chassis.inlet", "i:host.flow-left", "i:host.supply"
		capped              = "i:chassis.gpu-cap"
	)
	given := func(name, key string) bool { _, is := a.state(name)[key]; return is }

	act("capping/off", "servers", "")
	comes("each machine is told what comes to it", func() bool {
		return given("air-1", inlet) && given("air-2", inlet) && given("tray-1", supply) && given("tray-2", flow)
	})
	work := func(gpus int) string {
		var in []string
		for i := range gpus {
			in = append(in, fmt.Sprintf(`{"signal": "gpu%d.load", "value": "1"}`, i+1))
		}
		return `{"inputs": [` + strings.Join(in, ", ") + `]}`
	}
	a.done("machine-inputs", work(8), "air-1", "air-2")
	a.done("machine-inputs", work(4), "tray-1", "tray-2")
	comes("they are at work", func() bool {
		return reads("air-1", draw) > 5500 && reads("air-1", gpu) > 45 && reads("tray-1", gpu) > 45
	})

	var wrong []string
	t.Cleanup(func() {
		if len(wrong) > 0 {
			t.Errorf("what does not add up:\n%s", strings.Join(wrong, "\n"))
		}
	})
	comes("the watts and the flows add up", func() bool { wrong = a.balance(reads); return len(wrong) == 0 })

	cool, was := reads("air-1", inlet), reads("air-1", gpu)
	act("airHandler/off", "hall/unit", "")
	comes("the air and with it the GPUs are warmer", func() bool {
		return reads("air-1", inlet) > cool+4 && reads("air-1", gpu) > was+4
	})
	warm := reads("air-1", inlet)
	act("airHandler/on", "hall/unit", "")
	comes("the air is cooler again", func() bool { return reads("air-1", inlet) < warm-3 })

	was = reads("tray-1", gpu)
	act("pumps/run", "coolant", `, "to": 0`)
	comes("no coolant flows and the GPUs are warmer", func() bool {
		return reads("tray-1", flow) == 0 && reads("tray-1", gpu) > was+4
	})
	warm = reads("tray-1", gpu)
	act("pumps/run", "coolant", `, "to": 2`)
	comes("the coolant takes the heat again", func() bool { return reads("tray-1", flow) > 0 && reads("tray-1", gpu) < warm-3 })

	if given("air-1", capped) {
		t.Error("a machine has a cap while the program is off")
	}
	act("capping/on", "servers", "")
	under := func() bool {
		return given("air-1", capped) && given("air-2", capped) && reads("air-1", draw)+reads("air-2", draw) < 9000
	}
	comes("both draw less together than the program allows", under)
	file := `{"file": "` + filepath.Join(filepath.Dir(run), "saved") + `"}`
	posts("/v0/snapshot", file, 200)
	saved := a.state("air-1")
	act("capping/off", "servers", "")
	comes("they are let go", func() bool {
		return !given("air-1", capped) && !given("air-2", capped) && reads("air-1", draw) > 5500
	})
	posts("/v0/restore", file, 200)
	if is := a.state("air-1")[capped]; is == "" || saved[capped] == "" {
		t.Errorf("restored it has the cap %q, and it had %q", is, saved[capped])
	}
	comes("they are under the cap again", under)
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}
