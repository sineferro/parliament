// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/reconcile"
)

// toolSite is a node that takes firmware, two that show what they run, and two with a cable between their cards.
const toolSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  updated: {platform: update, bundle: b1, feed: feed-a}
  levelled: {platform: relay, bundle: b1, feed: feed-a}
  carded: {platform: riser, bundle: b1, feed: feed-a, ports: {card1: 16}}
feeds: {whip: {at: r1}}
enclosures:
  u-1: {kind: updated, at: r1/1, feeds: {from: [whip]}}
  "l-{1..2}": {kind: levelled, at: "r1/{2..3}", feeds: {from: [whip]}}
  "c-{1..2}": {kind: carded, at: "r1/{4..5}", feeds: {from: [whip]}}
links: [{a: c-1/card1, b: c-2/card1, path: cable}]
`

// phasedRoost is a copy of tyto's test roost whose platform update takes a second for each phase of one.
func phasedRoost(t *testing.T, roost string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "roost")
	if err := os.CopyFS(dir, os.DirFS(roost)); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "platforms/update/controllers/bmc/L1.yaml")
	was, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const before = "    mismatch: unknown-image\n"
	text := strings.Replace(string(was), before, before+"    phases: {verify: {for: 1s}, apply: {for: 1s}}\n", 1)
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

type outcomes struct {
	ID         int
	Enclosures map[string]reconcile.Outcome
}

// A provisioning tool speaks to the BMCs, and who develops it has the nodes do by parliament alone what goes wrong for it.
func TestOperatorOfRealNodes(t *testing.T) {
	_, roost := realnode.Need(t)
	t.Setenv("PARLIAMENT_ROOST", phasedRoost(t, roost))
	run := runDir(t)
	o, stop := launch(t, run, toolSite)
	addresses := map[string]string{}
	var all struct {
		Enclosures []struct {
			Name string
			BMCs []struct{ Redfish string }
		}
	}
	o.call("GET", "/v0/enclosures", "", &all)
	for _, r := range all.Enclosures {
		addresses[r.Name] = r.BMCs[0].Redfish
	}
	trusting := &tls.Config{InsecureSkipVerify: true} //nolint:gosec // a BMC signs its own
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: trusting}}
	defer client.CloseIdleConnections()
	redfish := func(method, name, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequestWithContext(o.ctx, method, "https://"+addresses[name]+path, strings.NewReader(body))
		req.SetBasicAuth("admin", "0123456789abcdef")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	give := func(act, body string, names ...string) map[string]reconcile.Outcome {
		t.Helper()
		var got outcomes
		text, _ := json.Marshal(map[string]any{"enclosures": names, "body": json.RawMessage(body)})
		if status := o.call("POST", "/v0/operator/"+act, string(text), &got); status != 200 {
			t.Fatalf("%s answered %d", act, status)
		}
		for _, name := range names {
			if !got.Enclosures[name].Done {
				t.Fatalf("%s at %s: %+v", act, name, got.Enclosures[name])
			}
		}
		return got.Enclosures
	}
	const push = "/redfish/v1/UpdateService/update"
	var updates struct {
		Stalls []any
		Runs   []struct {
			State, By, Phase string
			Stalled          bool
		}
	}
	look := func(what string, is func() bool) { // the node's own clock moves the update on
		t.Helper()
		for o.call("GET", "/v0/operator/updates?enclosure=u-1", "", &updates); !is(); {
			if o.ctx.Err() != nil {
				t.Fatalf("%s: %+v", what, updates)
			}
			updates.Runs = nil
			o.call("GET", "/v0/operator/updates?enclosure=u-1", "", &updates)
		}
	}

	// An image that sets the version of the BIOS is stalled as it is applied, goes on, and the next one is refused.
	const image, digest = "some image", "db16f7898bb435e0a14504cc903a7805abe3f4b19231f82a4c064f7dd41c48c9"
	give("update-expect", `{"sha256": "`+digest+`", "sets": {"bios.fw": "3.1"}}`, "u-1")
	stall := give("update-stall", `{"phase": "apply"}`, "u-1")["u-1"]
	if string(stall.Answer) != `{"id":1}` {
		t.Errorf("the stall answered %s", stall.Answer)
	}
	if status, _ := redfish("POST", "u-1", push, image); status != 202 {
		t.Errorf("the update was answered %d", status)
	}
	look("the stall", func() bool {
		return len(updates.Runs) == 1 && updates.Runs[0].Stalled && updates.Runs[0].Phase == "apply"
	})
	give("update-stall-clear", string(stall.Answer), "u-1")
	look("the end of the stall", func() bool { return len(updates.Runs) == 1 && updates.Runs[0].Phase == "activate" })
	give("update-refuse", `{"form": "bad-image"}`, "u-1")
	if status, _ := redfish("POST", "u-1", push, image); status != 400 {
		t.Errorf("the update that is refused was answered %d", status)
	}
	look("the refusal", func() bool {
		return len(updates.Runs) == 2 && updates.Runs[1].State == "refused" && updates.Runs[1].By == "act"
	})
	var requests []struct{ Method, Path string }
	o.call("GET", "/v0/operator/redfish-requests?enclosure=u-1", "", &requests)
	if n := len(slices.DeleteFunc(requests, func(r struct{ Method, Path string }) bool {
		return r.Method != "POST" || r.Path != push
	})); n != 2 {
		t.Errorf("%d updates are among the requests that the BMC got", n)
	}

	// Another firmware runs on two nodes at once, which no tool put there.
	const inventory, version = "/redfish/v1/UpdateService/FirmwareInventory/BMC", `"Version":"9.9"`
	if _, is := redfish("GET", "l-1", inventory, ""); strings.Contains(is, version) {
		t.Errorf("l-1 begins with %s", is)
	}
	give("machine-firmware", `{"component": "bmc", "firmware": "image", "slot": "active", "version": "9.9"}`, "l-1", "l-2")
	for _, name := range []string{"l-1", "l-2"} {
		if status, is := redfish("GET", name, inventory, ""); status != 200 || !strings.Contains(is, version) {
			t.Errorf("%s shows %d %s", name, status, is)
		}
	}

	// No node of a site can be moved to another bundle, as each has an identity of its own.
	var level struct{ Reason string }
	if status := o.call("POST", "/v0/operator/level", `{"enclosures": ["l-1"], "body": {"bundle": "b1"}}`,
		&level); status != 400 || level.Reason != reconcile.NoAct {
		t.Errorf("a level is answered %d %+v", status, level)
	}

	// A card that sits badly, or is out, stays so.
	setTo := func(name string) string {
		t.Helper()
		var m struct{ State []struct{ Key, Value string } }
		o.call("GET", "/v0/operator/machine?enclosure="+name, "", &m)
		for _, s := range m.State {
			if s.Key == "card1.link-set" {
				return s.Value
			}
		}
		return ""
	}
	give("machine-misseat", `{"component": "card1"}`, "c-1")
	o.until(event{Kind: "change", Enclosure: "c-1", Key: "card1.link-width", Value: "8", Source: source{1}})
	give("machine-remove", `{"component": "card1"}`, "c-1")
	o.until(event{Kind: "change", Enclosure: "c-1", Key: "card1.link-width", Value: "0", Source: source{1}})
	o.call("POST", "/v0/facts/path", `{"path": "cable", "out": true}`, nil)
	o.until(event{Kind: "change", Enclosure: "c-2", Key: "card1.link-width", Value: "0", Source: source{1}})
	give("machine-reseat", `{"component": "card1"}`, "c-1")
	for setTo("c-1") != "0" { // the reseat set the link to its own width
		if o.ctx.Err() != nil {
			t.Fatal("c-1's link is not set to none with the cable out")
		}
	}
	if why := o.why(); len(why) != 0 {
		t.Errorf("after all this why is %v", why)
	}

	// What the site holds it does itself.
	for act, body := range map[string]string{"machine-ac-loss": `{"feed": "feed-a"}`, "machine-ac-cycle": `{"computer": "host"}`,
		"machine-link": `{"component": "card1", "width": 0}`, "clock-advance": `{"by": "1s"}`, "restore": `{}`} {
		var no struct {
			Reason     string
			Enclosures map[string]string
		}
		if status := o.call("POST", "/v0/operator/"+act, `{"enclosures": ["c-1"], "body": `+body+`}`, &no); status != 409 ||
			no.Reason != "site-holds" || no.Enclosures["c-1"] == "" {
			t.Errorf("%s answered %d %+v", act, status, no)
		}
	}

	// What was put into a node is gone with its run, and the event says that it is another. Whoever asked for that has no doubt.
	give("update-stall", `{"phase": "apply"}`, "u-1")
	syscall.Kill(pidOf(t, run, "u-1"), syscall.SIGKILL)
	o.until(event{Kind: "lost", Enclosure: "u-1", Value: "exited", Source: source{1}})
	o.call("POST", "/v0/enclosures/start", `{"enclosure": "u-1"}`, nil)
	o.until(event{Kind: "back", Enclosure: "u-1", Value: "new-run", Source: source{2}})
	o.call("GET", "/v0/operator/updates?enclosure=u-1", "", &updates)
	if why := o.why(); len(updates.Stalls) != 0 || len(why) != 0 {
		t.Errorf("another run of u-1 has the stalls %v, and why is %v", updates.Stalls, why)
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}
