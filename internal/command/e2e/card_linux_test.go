// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/sineferro/parliament/nodeapi/nodetest"
)

const occupiedSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  server: {platform: ` + nodetest.CardPlatform + `, bundle: b1}
  card: {platform: counted, identity: chassis}
enclosures:
  server: {kind: server, at: r1/1}
  card: {kind: card, in: server, part: ` + nodetest.Card + `}
  other: {kind: server, at: r1/2}
`

// Who asks the BMC of a server for the card in its slot finds the serial number that the BMC of the card itself has.
func TestACardInARealServer(t *testing.T) {
	t.Parallel()
	run := runDir(t)
	o, stop := launch(t, run, occupiedSite)
	b := &trays{operated: o, web: trusting(), redfish: map[string]string{}}
	defer b.web.CloseIdleConnections()
	macs := map[string]string{}
	addresses := func() {
		t.Helper()
		var all struct {
			Enclosures []struct {
				Name string
				BMCs []struct {
					Redfish string
					MACs    []struct{ Path, MAC string }
				}
			}
		}
		o.call("GET", "/v0/enclosures", "", &all)
		for _, e := range all.Enclosures {
			b.redfish[e.Name] = e.BMCs[0].Redfish
			for _, m := range e.BMCs[0].MACs {
				macs[e.Name] = m.MAC
			}
		}
	}
	addresses()
	get := func(name, path, member string) string {
		t.Helper()
		answer, _ := b.tell("GET", name, path, nil)
		text, _ := answer[member].(string)
		return text
	}
	own := func() string { return get("card", "/redfish/v1/Chassis/1", "SerialNumber") }
	slot := func(name string) string {
		return get(name, "/redfish/v1/Chassis/1/NetworkAdapters/Nic1", "SerialNumber")
	}
	mac := func() string { return get("server", "/redfish/v1/Systems/1/EthernetInterfaces/P1", "MACAddress") }

	first := own()
	if is := slot("server"); is != first || first == "" {
		t.Errorf("the server is ready with %q in its slot, and the card is %q", is, first)
	}
	if is := slot("other"); is == first || is == "" {
		t.Errorf("a server with an empty slot shows %q there", is)
	}
	if is := mac(); is != macs["server"] || is == "" {
		t.Errorf("the server's card has the address %q, and the inventory has %q", is, macs["server"])
	}

	file, _ := json.Marshal(map[string]string{"file": filepath.Join(filepath.Dir(run), "held")})
	if status := o.call("POST", "/v0/snapshot", string(file), nil); status != 200 {
		t.Fatalf("a snapshot answered %d", status)
	}
	shows := func(serial string) event {
		return event{Kind: "change", Enclosure: "server", Key: "q:" + nodetest.Card + ".serial", Value: serial, Source: source{1}}
	}
	b.act("machine-replace", "card", map[string]string{"component": "chassis", "serial": "CARD-2"})
	o.until(shows("CARD-2"))
	if card, server := own(), slot("server"); card != "CARD-2" || server != "CARD-2" || mac() == macs["server"] {
		t.Errorf("with another card in, it is %q and the server shows %q", card, server)
	}
	var refused struct {
		Reason string
		HeldBy map[string]string
	}
	status := o.call("POST", "/v0/operator/machine-replace",
		`{"enclosures": ["server"], "body": {"component": "`+nodetest.Card+`", "serial": "X"}}`, &refused)
	if status != 409 || refused.Reason != "held-by-another" || refused.HeldBy["server"] != "card" {
		t.Errorf("the act on the server's side answered %d %+v", status, refused)
	}

	if status := o.call("POST", "/v0/restore", string(file), nil); status != 200 {
		t.Fatalf("the restore answered %d", status)
	}
	if card, server := own(), slot("server"); card != first || server != first || mac() != macs["server"] {
		t.Errorf("after the restore the card is %q and the server shows %q", card, server)
	}
	if why := o.why(); len(why) > 0 {
		t.Errorf("the run is not valid: %q", why)
	}

	for _, name := range []string{"server", "card"} {
		o.call("POST", "/v0/enclosures/start", `{"enclosure": "`+name+`"}`, nil)
		addresses()
		if card, server := own(), slot("server"); card != first || server != first || mac() != macs["server"] {
			t.Errorf("after a restart of %s the card is %q and the server shows %q", name, card, server)
		}
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}

// A card of another model, as an operator puts it in, shows its part number in the server too.
func TestAModelOfACardInARealServer(t *testing.T) {
	t.Parallel()
	o, stop := launch(t, runDir(t), `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  server: {platform: `+nodetest.CardPlatform+`, bundle: b1}
  card: {platform: `+nodetest.CardPlatform+`, bundle: b1, identity: `+nodetest.Card+`}
enclosures:
  server: {kind: server, at: r1/1}
  card: {kind: card, in: server, part: `+nodetest.Card+`}
`)
	body := `{"enclosures": ["card"], "body": {"component": "` + nodetest.Card + `", "serial": "CARD-2", ` +
		`"identity": {"part-number": "M-2"}}}`
	if status := o.call("POST", "/v0/operator/machine-replace", body, nil); status != 200 {
		t.Fatalf("the act answered %d", status)
	}
	shows := func(key, text string) event {
		return event{Kind: "change", Enclosure: "server", Key: "q:" + nodetest.Card + "." + key, Value: text, Source: source{1}}
	}
	o.until(shows("part-number", "M-2"), shows("serial", "CARD-2"))
	if why := o.why(); len(why) > 0 {
		t.Errorf("the run is not valid: %q", why)
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}
