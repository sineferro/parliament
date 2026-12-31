// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sineferro/tyto/nodeapi/nodetest"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/reconcile"
)

// numberedSite is a server and the card in it, both of a platform whose card shows all of its numbers.
const numberedSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  server: {platform: ` + nodetest.CardPlatform + `, bundle: b1}
  card: {platform: ` + nodetest.CardPlatform + `, bundle: b1, identity: ` + nodetest.Card + `}
enclosures:
  server: {kind: server, at: r1/1}
  card: {kind: card, in: server, part: ` + nodetest.Card + `}
`

// asked is a running site whose nodes are given acts and read by parliament alone.
type asked struct {
	*operated
	bmcs *trays
}

func launchNumbered(t *testing.T) (asked, func() error) {
	t.Helper()
	_, roost := realnode.Need(t)
	return launchOn(t, nodetest.CardRoost(t, roost))
}

func launchOn(t *testing.T, roost string) (asked, func() error) {
	t.Helper()
	o, stop := launch(t, runDir(t), numberedSite, "--roost", roost)
	return asked{o, bmcsOf(o)}, stop
}

func (a asked) give(act, body string, names ...string) map[string]reconcile.Outcome {
	a.Helper()
	var got outcomes
	text, _ := json.Marshal(map[string]any{"enclosures": names, "body": json.RawMessage(body)})
	if status := a.call("POST", "/v0/operator/"+act, string(text), &got); status != 200 {
		a.Fatalf("%s of %s answered %d", act, body, status)
	}
	return got.Enclosures
}

func (a asked) done(act, body string, names ...string) {
	a.Helper()
	for name, out := range a.give(act, body, names...) {
		if !out.Done {
			a.Fatalf("%s at %s: %+v", act, name, out)
		}
	}
}

func (a asked) state(name string) map[string]string {
	a.Helper()
	var m struct{ State []struct{ Key, Value string } }
	a.call("GET", "/v0/operator/machine?enclosure="+name, "", &m)
	all := map[string]string{}
	for _, v := range m.State {
		all[v.Key] = v.Value
	}
	return all
}

func (a asked) shows(name, key, text string) event {
	return event{Kind: "change", Enclosure: name, Key: key, Value: text, Source: source{1}}
}

func TestTheNumbersOfARealCard(t *testing.T) {
	t.Parallel()
	const (
		serial, mac  = "q:" + nodetest.Card + ".serial", "q:" + nodetest.Card + ".mac." + nodetest.CardPort
		guid, fault  = "q:" + nodetest.Card + ".guid." + nodetest.CardPort, "f:" + nodetest.Card + ".misseat"
		other, third = "02:00:5E:00:30:01", "02:00:5E:00:40:01"
	)
	a, stop := launchNumbered(t)
	faulty := func() bool { _, is := a.state("server")[fault]; return is }
	misseat := func() { a.done("machine-misseat", `{"component": "`+nodetest.Card+`"}`, "server") }
	numbers := func(serial, mac string) string {
		return fmt.Sprintf(`{"parts": {"%s": {"serial": "%s", "mac.%s": "%s"}}}`, nodetest.Card, serial, nodetest.CardPort, mac)
	}
	first := a.state("server")
	if card := a.state("card"); card[serial] != first[serial] || card[mac] == "" {
		t.Errorf("the card is %q, and the server shows %q", card[serial], first[serial])
	}

	misseat()
	a.done("machine-identity", numbers("CARD-7", other), "card")
	a.until(a.shows("server", serial, "CARD-7"), a.shows("server", mac, other))
	card, server := a.state("card"), a.state("server")
	if !faulty() || server[guid] != card[guid] || server[guid] == first[guid] {
		t.Errorf("its fault is there: %v. Its GUID is %q, and the card's %q", faulty(), server[guid], card[guid])
	}
	adapter, _ := a.bmcs.tell("GET", "server", nodetest.CardAt, nil)
	nic, _ := a.bmcs.tell("GET", "server", "/redfish/v1/Systems/1/EthernetInterfaces/P1", nil)
	if adapter["SerialNumber"] != "CARD-7" || nic["MACAddress"] != other {
		t.Errorf("the server's BMC shows %v and %v", adapter["SerialNumber"], nic["MACAddress"])
	}

	for _, body := range []string{
		`{"parts": {"accel1": {"serial": "ACC-7"}, "` + nodetest.Card + `": {"serial": "X-1"}}}`,
		`{"parts": {"accel1": {"serial": "ACC-7"}}, "resources": {"` + nodetest.CardAt + `": {"serial": "X-1"}}}`,
		`{"resources": {"/redfish/v1/Systems/1/EthernetInterfaces/P1": {"mac": "` + third + `"}}}`,
	} {
		var refused struct {
			Reason string
			HeldBy map[string]string
		}
		status := a.call("POST", "/v0/operator/machine-identity", `{"enclosures": ["server"], "body": `+body+`}`, &refused)
		if status != 409 || refused.Reason != "held-by-another" || refused.HeldBy["server"] != "card" {
			t.Errorf("%s at the server answered %d %+v", body, status, refused)
		}
	}
	for _, more := range []string{``, `, "serial": "X-1"`} {
		body := `{"component": "` + nodetest.Card + `"` + more + `}`
		var refused struct{ HeldBy map[string]string }
		status := a.call("POST", "/v0/operator/machine-replace", `{"enclosures": ["server"], "body": `+body+`}`, &refused)
		if status != 409 || refused.HeldBy["server"] != "card" || !faulty() {
			t.Errorf("%s at the server answered %d %+v, and its fault is there: %v", body, status, refused, faulty())
		}
	}
	if is := a.state("server"); is["q:accel1.serial"] != first["q:accel1.serial"] || is[serial] != "CARD-7" || is[mac] != other {
		t.Errorf("after the refusals the server shows %q, %q and %q", is["q:accel1.serial"], is[serial], is[mac])
	}
	a.done("machine-identity", `{"parts": {"accel1": {"serial": "ACC-7"}}}`, "server")
	if out := a.give("machine-identity", numbers("X-1", "N/A"), "card")["card"]; out.Status != 400 || out.Reason != "invalid" {
		t.Errorf("an address that is none: %+v", out)
	}

	a.done("machine-replace", `{"component": "`+nodetest.Card+`", "serial": "CARD-8"}`, "card")
	a.until(a.shows("server", serial, "CARD-8"))
	if is := a.state("server"); faulty() || is[mac] != a.state("card")[mac] || is[mac] == other {
		t.Errorf("with another card its fault is there: %v, and its address is %q", faulty(), is[mac])
	}
	misseat()
	a.done("machine-replace", `{"component": "`+nodetest.Card+`", "serial": "CARD-7"}`, "card")
	a.until(a.shows("server", serial, "CARD-7"), a.shows("server", mac, other))
	if faulty() {
		t.Error("the first card came back with the fault of the other")
	}

	a.done("machine-baseline", `{}`, "card")
	if out := a.give("machine-baseline", `{}`, "server", "card"); !out["server"].Done || out["card"].Reason != "baseline-frozen" {
		t.Errorf("a baseline of both: %+v", out)
	}
	a.done("machine-baseline", `{"again": true}`, "server", "card")
	if why := a.why(); len(why) > 0 {
		t.Errorf("the run is not valid: %q", why)
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}

// A capture may show a part number with a tab in it. tyto refuses an act that states it for a new part, so the server is told
// of the card's other numbers alone.
func TestARealCardWithANumberThatNoPartMayHave(t *testing.T) {
	t.Parallel()
	const (
		serial, model = "q:" + nodetest.Card + ".serial", "q:" + nodetest.Card + ".part-number"
		mac           = "q:" + nodetest.Card + ".mac." + nodetest.CardPort
		was, tabbed   = "PartNumber: NIC-100", `PartNumber: "NIC\t100"`
	)
	_, roost := realnode.Need(t)
	roost = nodetest.CardRoost(t, roost)
	file := filepath.Join(roost, "machines", nodetest.CardPlatform+".yaml")
	text, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	other := bytes.Replace(text, []byte(was), []byte(tabbed), 1)
	if bytes.Equal(other, text) {
		t.Fatalf("%s has no %s", file, was)
	}
	if err := os.WriteFile(file, other, 0o600); err != nil {
		t.Fatal(err)
	}
	a, stop := launchOn(t, roost)
	if card := a.state("card"); card[model] != "NIC\t100" {
		t.Fatalf("the card shows %q", card[model])
	}
	a.done("machine-replace", `{"component": "`+nodetest.Card+`", "serial": "CARD-8"}`, "card")
	a.until(a.shows("server", serial, "CARD-8"))
	if card, server := a.state("card"), a.state("server"); server[mac] != card[mac] || server[model] != "NIC\t100" {
		t.Errorf("the server shows %q and %q, and the card %q", server[mac], server[model], card[mac])
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}

// A BMC that is out answers nothing, and all the rest of its machine goes on.
func TestARealBMCThatIsOut(t *testing.T) {
	t.Parallel()
	a, stop := launchNumbered(t)
	const answers, none = "no-clock", "absent" // the platform's BMC shows no date
	clock := func() (reason string) {
		t.Helper()
		var all struct{ Clocks []shown }
		a.call("GET", "/v0/controller/clocks", "", &all)
		for _, c := range all.Clocks {
			if c.Enclosure == "server" {
				reason = c.Reason
			}
		}
		return reason
	}
	if is := clock(); is != answers {
		t.Fatalf("its clock is %q", is)
	}
	const question = `{"query": "{enclosures{name ac bmcs{redfish}}}"}`
	lists := func() (listed, graph any) {
		t.Helper()
		a.call("GET", "/v0/enclosures", "", &listed)
		if status := a.call("POST", "/v0/graphql", question, &graph); status != 200 {
			t.Errorf("the graph answered %d %v", status, graph)
		}
		return listed, graph.(map[string]any)["data"]
	}
	listed, graph := lists()
	power := a.state("server")["host.power"]
	a.done("machine-remove", `{"component": "bmc"}`, "server")
	if is := clock(); is != none {
		t.Errorf("its clock is %q", is)
	}
	if l, g := lists(); !reflect.DeepEqual(l, listed) || !reflect.DeepEqual(g, graph) {
		t.Errorf("the site lists %v and %v, and had %v and %v", l, g, listed, graph)
	}
	if is := a.state("server")["host.power"]; is != power || power != "on" {
		t.Errorf("its computer is %q, and was %q", is, power)
	}
	a.done("machine-identity", `{"parts": {"`+nodetest.Card+`": {"serial": "CARD-7"}}}`, "card")
	a.until(a.shows("server", "q:"+nodetest.Card+".serial", "CARD-7"))
	if status := a.call("POST", "/v0/snapshot", `{"file": "`+filepath.Join(t.TempDir(), "out")+`"}`, nil); status != 200 {
		t.Errorf("a snapshot answered %d", status)
	}
	var is struct {
		Enclosures map[string]reconcile.Enclosure
		Why        []string
	}
	a.call("GET", "/v0/status", "", &is)
	if one := is.Enclosures["server"]; one.State != reconcile.Joined || len(one.Differs) > 0 || len(is.Why) > 0 {
		t.Errorf("the site has it as %+v, with %q", one, is.Why)
	}
	a.done("machine-reseat", `{"component": "bmc"}`, "server")
	for clock() != answers { // it boots by the node's own clock
		if a.ctx.Err() != nil {
			t.Fatal("it does not answer again")
		}
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}
