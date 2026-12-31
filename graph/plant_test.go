// SPDX-License-Identifier: BSD-3-Clause

package graph

import (
	"testing"
	"time"

	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/plant"
)

const ofThePlant = `{plant{at late stands invented} feeds{name breaker{open load early late opensEarly opensLate outsidePoints}}
place(name:"hall"){air{temperature aisles{name temperature push} airHandlers{name flow return supply watts}}}
of:place(name:"r2"){air{temperature} rackAir{behind out doorWatts}} loops{name coolant{supply return flow watts wet}}
enclosure(name:"h-1"){heat{live watts inlet inletSensor flow coolant outOfRange}}}`

// heating is what a plant of the site of all says.
func heating() plant.Status {
	soon, flow, door, five, amps, reads := 30., 0.5, 900., 5., 4.5, 21.5
	bank := &updraft.FeedStatus{Live: true, Watts: 1000, PDU: "s", Breaker: &updraft.BreakerStatus{Load: 0.5},
		Lines: updraft.Lines{Line: "L1-L2", Amps: &amps}}
	return plant.Status{At: time.Unix(0, 0).UTC(), Late: true, Invented: make([]updraft.Filled, 3), Plant: updraft.Status{
		Feeds: map[string]*updraft.FeedStatus{"whip": {Breaker: &updraft.BreakerStatus{Load: 1.2, Early: 0.5, Late: 0.25,
			OpensEarly: &soon, OutsidePoints: true}},
			"s": {Live: true, Watts: 1000, Lines: updraft.Lines{Three: []updraft.LineStatus{
				{Line: "L1", Watts: 500, Load: 0.25, Amps: &amps}}}},
			"s/bank1": bank, "s/1": {PDU: "s", Off: true}, "s/2": {PDU: "s", Live: true, Watts: 1000},
			"gen":   {Generator: &updraft.GeneratorStatus{Starts: &five}},
			"board": {Live: true, Transfer: &updraft.TransferStatus{On: "gen", Other: true}},
			"ups":   {Live: true, UPS: &updraft.UPSStatus{OnBattery: true, Charge: 0.5, Bridges: &five}}},
		PDUs: map[string]*updraft.PDUStatus{"s": {Banks: []*updraft.FeedStatus{bank},
			Outlets: []updraft.OutletStatus{{Bank: 1}, {Of: "cord", Bank: 1}}}},
		Probes: map[string]*updraft.ProbeStatus{"front": {Temperature: &reads, At: "r2", Side: "front", RU: 3, Feed: "s"},
			"out": {At: "hall"}},
		Rooms: map[string]*updraft.RoomStatus{"hall": {Temperature: 24, OutOfRange: true,
			Aisles:      map[string]*updraft.AisleStatus{"hot": {Temperature: 35, Push: -1}},
			AirHandlers: map[string]*updraft.AirHandlerStatus{"u": {Flow: 2, Return: 30, Supply: 18, Watts: 100}}}},
		Racks: map[string]*updraft.RackStatus{"r2": {Behind: 40, Out: 25, Door: &door}},
		Loops: map[string]*updraft.LoopStatus{"cool": {Supply: 30, Return: 40, Flow: 20, Watts: 5, Wet: true, Set: 30,
			ChillerWatts: &five, Pumps: []updraft.PumpStatus{{Runs: true, Live: true}, {Off: true}, {Live: true}},
			Chillers: []updraft.ChillerStatus{{Runs: true, Live: true}, {Live: true, Off: true, Waits: 7}}}},
		Devices: map[string]*updraft.DeviceStatus{"h-1": {Live: true, Watts: 700, Inlet: 22, InletSensor: 23, Flow: &flow,
			Coolant: []float64{3}, OutOfRange: true}},
	}}
}

// What only the plant has is there by its own names, and what does not apply is null.
func TestTheParts(t *testing.T) {
	h := hold(t, ofText(t, all))
	for _, c := range [][2]string{
		{`{plant{feeds{name live off pdu ups{onBattery charge bridges off} transfer{on other} generator{runs starts}}}}`,
			`{"plant":{"feeds":[{"name":"board","live":true,"off":false,"pdu":null,"ups":null,` +
				`"transfer":{"on":"gen","other":true},"generator":null},{"name":"gen","live":false,"off":false,` +
				`"pdu":null,"ups":null,"transfer":null,"generator":{"runs":false,"starts":5}},{"name":"s",` +
				`"live":true,"off":false,"pdu":null,"ups":null,"transfer":null,"generator":null},{"name":"s/1",` +
				`"live":false,"off":true,"pdu":"s","ups":null,"transfer":null,"generator":null},{"name":"s/2",` +
				`"live":true,"off":false,"pdu":"s","ups":null,"transfer":null,"generator":null},{"name":"s/bank1",` +
				`"live":true,"off":false,"pdu":"s","ups":null,"transfer":null,"generator":null},{"name":"ups",` +
				`"live":true,"off":false,"pdu":null,"ups":{"onBattery":true,"charge":0.5,"bridges":5,"off":false},` +
				`"transfer":null,"generator":null},{"name":"whip","live":false,"off":false,"pdu":null,"ups":null,` +
				`"transfer":null,"generator":null}]}}`},
		{`{plant{pdus{name feed{watts lines{line watts load amps}} banks{name line amps breaker{load}} outlets{number of bank
			feed{name live}}}}}`,
			`{"plant":{"pdus":[{"name":"s","feed":{"watts":1000,"lines":[{"line":"L1","watts":500,"load":0.25,` +
				`"amps":4.5}]},"banks":[{"name":"s/bank1","line":"L1-L2","amps":4.5,"breaker":{"load":0.5}}],` +
				`"outlets":[{"number":1,"of":null,"bank":1,"feed":{"name":"s/1","live":false}},{"number":2,` +
				`"of":"cord","bank":1,"feed":{"name":"s/2","live":true}}]}]}}`},
		{`{plant{probes{name temperature at side unit feed}}}`,
			`{"plant":{"probes":[{"name":"front","temperature":21.5,"at":"r2","side":"front","unit":3,` +
				`"feed":"s"},{"name":"out","temperature":null,"at":"hall","side":null,"unit":null,"feed":null}]}}`},
		{`{place(name:"hall"){air{outOfRange}} loop(name:"cool"){coolant{set chillerWatts pumps{runs live off}
			chillers{runs live off waits}}}}`,
			`{"place":{"air":{"outOfRange":true}},"loop":{"coolant":{"set":30,"chillerWatts":5,` +
				`"pumps":[{"runs":true,"live":true,"off":false},{"runs":false,"live":false,"off":true},` +
				`{"runs":false,"live":true,"off":false}],` +
				`"chillers":[{"runs":true,"live":true,"off":false,"waits":0},{"runs":false,"live":true,"off":true,` +
				`"waits":7}]}}}`},
	} {
		ask, want := c[0], c[1]
		if data, _, err := h.Ask(t.Context(), ask, "", nil); err != nil || string(data) != want {
			t.Errorf("%s gives\n%s, %v\nwant\n%s", ask, data, err, want)
		}
	}
}

func TestThePlant(t *testing.T) {
	h := hold(t, ofText(t, all))
	data, _, err := h.Ask(t.Context(), ofThePlant, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"plant":{"at":"1970-01-01T00:00:00Z","late":true,"stands":false,"invented":3},` +
		`"feeds":[{"name":"spare","breaker":null},{"name":"whip","breaker":{"open":false,"load":1.2,"early":0.5,` +
		`"late":0.25,"opensEarly":30,"opensLate":null,"outsidePoints":true}}],"place":{"air":{"temperature":24,` +
		`"aisles":[{"name":"hot","temperature":35,"push":-1}],` +
		`"airHandlers":[{"name":"u","flow":2,"return":30,"supply":18,"watts":100}]}},"of":{"air":null,"rackAir":{"behind":40,` +
		`"out":25,"doorWatts":900}},` +
		`"loops":[{"name":"cool","coolant":{"supply":30,"return":40,"flow":20,"watts":5,"wet":true}},` +
		`{"name":"round","coolant":null},{"name":"unused","coolant":null}],` +
		`"enclosure":{"heat":{"live":true,"watts":700,"inlet":22,"inletSensor":23,"flow":0.5,"coolant":[3],"outOfRange":true}}}`
	if string(data) != want {
		t.Errorf("it gives\n%s\nwant\n%s", data, want)
	}
	h.heat = nil
	const none = `{plant{at} feed(name:"whip"){breaker{open}} place(name:"r1"){air{temperature} rackAir{out}}
enclosure(name:"h-1"){heat{live}}}`
	if data, _, err = h.Ask(t.Context(), none, "", nil); err != nil || string(data) != `{"plant":null,"feed":{"breaker":null},`+
		`"place":{"air":null,"rackAir":null},"enclosure":{"heat":null}}` {
		t.Errorf("without a plant it gives %s, %v", data, err)
	}
}
