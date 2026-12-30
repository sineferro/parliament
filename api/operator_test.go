// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

func TestOperator(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	status, got := r.call("POST", "/v0/operator/"+fake.Stall, `{"enclosures": ["a", "b"], "body": {"phase": "apply"}}`)
	took, _ := got.(map[string]any)
	all, _ := took["enclosures"].(map[string]any)
	a, _ := all["a"].(map[string]any)
	if status != 200 || len(took) != 2 || a["done"] != true || !reflect.DeepEqual(a["answer"], jsonOf(t, `{"id": 1}`)) ||
		siteInstant(t, a["at"]).IsZero() || len(all) != 2 {
		t.Errorf("a stall answered %d %v", status, got)
	}
	status, got = r.call("POST", "/v0/operator/machine-button", `{"enclosures": ["a"], "body": {"computer": "x"}}`)
	took, _ = got.(map[string]any)
	a, _ = took["enclosures"].(map[string]any)["a"].(map[string]any)
	if status != 200 || a["done"] != false || a["status"] != 400. || a["reason"] != "invalid" {
		t.Errorf("what the node refused answered %d %v", status, got)
	}
	r.until("the event of it", func(e events.Event) bool {
		return e.Kind == events.Operator && e.Enclosure == "a" && e.Key == "machine-button" && e.Value == "invalid"
	})
	if s := r.get("/v0/status"); s["valid"] != true {
		t.Errorf("after them the run is not valid: %v", s["why"])
	}
}

func TestOperatorWaits(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	status, got := r.call("POST", "/v0/schedule/add",
		`{"act": "operator-machine-button", "body": {"enclosures": ["a"], "body": {"computer": "host"}}, "after": "1h"}`)
	took, _ := got.(map[string]any)
	if status != 200 || took["id"] != 1. || len(took) != 2 {
		t.Fatalf("answered %d %v", status, got)
	}
	want := []any{map[string]any{"id": 1., "due": took["due"], "act": "operator-machine-button",
		"body": jsonOf(t, `{"enclosures": ["a"], "body": {"computer": "host"}}`)}}
	if waiting := r.get("/v0/schedule")["entries"]; !reflect.DeepEqual(waiting, want) {
		t.Errorf("there waits %v, want %v", waiting, want)
	}
	if status, _ := r.call("POST", "/v0/schedule/clear", `{"id": 1}`); status != 204 {
		t.Errorf("taking it back answered %d", status)
	}
}

func TestOperatorRefusals(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) {
		r.nodes["b"] = fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: ports, Seats: true})
	})
	const button, lacking = "/v0/operator/machine-button", `{"reason": "no-act", "enclosures": {"a": "no-act"}}`
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"no JSON", "POST", button, `a`, 400, `{"reason": "bad-body"}`},
		{"no enclosure", "POST", button, `{"body": {}}`, 400, `{"reason": "bad-body"}`},
		{"an unknown member", "POST", button, `{"enclosures": ["a"], "act": "x"}`, 400, `{"reason": "bad-body"}`},
		{"a body that is no object", "POST", button, `{"enclosures": ["a"], "body": []}`, 400, `{"reason": "bad-body"}`},
		{"an instant in the act itself", "POST", button, `{"enclosures": ["a"], "after": "9s"}`, 400, `{"reason": "bad-body"}`},
		{"a later act that the node does not have", "POST", "/v0/schedule/add",
			`{"act": "operator-new-act", "body": {"enclosures": ["a"]}, "after": "9s"}`, 400, lacking},
		{"an act that the node does not have", "POST", "/v0/operator/new-act", `{"enclosures": ["a"]}`, 400, lacking},
		{"a later one that the site holds", "POST", "/v0/schedule/add",
			`{"act": "operator-schedule-add", "body": {"enclosures": ["a"]}, "after": "9s"}`, 409,
			`{"reason": "site-holds", "enclosures": {"a": "schedule/add"}}`},
		{"1 MiB", "POST", button, `{"enclosures": ["a"]` + strings.Repeat(" ", 1<<20) + `}`, 413, `{"reason": "too-large"}`},
		{"no such enclosure", "POST", button, `{"enclosures": ["c"]}`, 400, `{"reason": "invalid"}`},
		{"what the site holds", "POST", "/v0/operator/machine-link",
			`{"enclosures": ["a", "b"], "body": {"component": "nv0", "width": 0}}`, 409,
			`{"reason": "site-holds", "enclosures": {"a": "facts/path", "b": "facts/path"}}`},
		{"another method", "PUT", button, `{}`, 405, `{"reason": "no-method"}`},

		{"a snapshot", "GET", "/v0/operator/snapshot?enclosure=a", ``, 409,
			`{"reason": "site-holds", "enclosures": {"a": "snapshot"}}`},
		{"a read of none", "GET", "/v0/operator/updates", ``, 400, `{"reason": "bad-body"}`},
		{"a read that is not there", "GET", "/v0/operator/x?enclosure=a", ``, 404, `{"reason": "no-route", "enclosure": "a"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if status, got := r.call(c.method, c.path, c.body); status != c.status ||
				!reflect.DeepEqual(apart(got), jsonOf(t, c.want)) {
				t.Errorf("answered %d %v, want %d %s", status, got, c.status, c.want)
			}
		})
	}
}

// Who holds it is an enclosure, and no call.
func TestWhatAnotherEnclosureHolds(t *testing.T) {
	t.Parallel()
	s := twoTrays()
	tray := s.Kinds["tray"]
	tray.ReleasesPerst = site.States{{fake.HostPower: "on"}}
	s.Kinds["tray"], s.Kinds["inner"] = tray, site.Kind{Feed: "feed-a", Ports: ports, Perst: "slot.perst"}
	s.Enclosures["b"] = site.Enclosure{Kind: "inner", In: "a", From: []string{"whip"}, Need: 1}
	r := newRigOf(t, s, func(r *rig) {
		r.nodes["b"] = fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: ports, Choice: "slot.perst"})
	})
	const choose = `{"enclosures": ["b"],
		"body": {"component": "slot", "choice": "perst", "slot": "active", "value": "asserted"}}`
	for path, body := range map[string]string{
		"operator/machine-choose": choose,
		"schedule/add":            `{"act": "operator-machine-choose", "body": ` + choose + `, "after": "9s"}`,
	} {
		status, got := r.call("POST", "/v0/"+path, body)
		if status != 409 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "held-by-another", "heldBy": {"b": "a"}}`)) {
			t.Errorf("%s answered %d %v", path, status, got)
		}
	}
}

// The numbers of a node go through to it and back like any act and read of it, but for those that a card in it has.
func TestNumbersOfNodes(t *testing.T) {
	t.Parallel()
	s := twoTrays()
	inner := s.Kinds["tray"]
	inner.Identity = "board"
	s.Kinds["inner"] = inner
	s.Enclosures["b"] = site.Enclosure{Kind: "inner", In: "a", Part: "card", From: []string{"whip"}, Need: 1}
	r := newRigOf(t, s, func(r *rig) {
		r.nodes["a"] = fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: ports,
			Numbers: map[string]string{"q:card.serial": "B-1", "q:nv0.serial": "N-1"},
			Shows:   map[string]string{"/redfish/v1/Slot#/SerialNumber": "q:card.serial"}})
		r.nodes["b"] = fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: ports,
			Numbers: map[string]string{"q:board.serial": "B-1"}})
	})
	const numbers, baseline = "/v0/operator/machine-identity", "/v0/operator/machine-baseline"
	one := func(name, body string) (int, any) {
		t.Helper()
		status, got := r.call("POST", numbers, `{"enclosures": ["`+name+`"], "body": `+body+`}`)
		if all, is := got.(map[string]any)["enclosures"].(map[string]any); is {
			out := all[name].(map[string]any)
			delete(out, "at")
			return status, out
		}
		return status, got
	}
	const own = `{"parts": {"nv0": {"serial": "N-2"}}}`
	for _, c := range []struct {
		what, name, body string
		status           int
		want             string
	}{
		{"its own", "a", own, 200,
			`{"done": true, "answer": {"parts": {"card": {"serial": "B-1"}, "nv0": {"serial": "N-2"}}}}`},
		{"one that is none", "a", `{"parts": {"nv0": {"mac.P1": "x"}}}`, 200,
			`{"done": false, "status": 400, "reason": "invalid"}`},
		{"no body of the act", "a", `{"parts": {}}`, 200, `{"done": false, "status": 400, "reason": "bad-body"}`},
		{"a card's beside its own", "a", `{"parts": {"nv0": {"serial": "N-3"}, "card": {"serial": "X"}}}`, 409,
			`{"reason": "held-by-another", "heldBy": {"a": "b"}}`},
		{"a card's by the place", "a", `{"resources": {"/redfish/v1/Slot": {"serial": "X"}}}`, 409,
			`{"reason": "held-by-another", "heldBy": {"a": "b"}}`},
		{"as it was after both", "a", own, 200,
			`{"done": true, "answer": {"parts": {"card": {"serial": "B-1"}, "nv0": {"serial": "N-2"}}}}`},
	} {
		if status, got := one(c.name, c.body); status != c.status || !reflect.DeepEqual(apart(got), jsonOf(t, c.want)) {
			t.Errorf("%s: answered %d %v, want %d %s", c.what, status, got, c.status, c.want)
		}
	}
	status, got := r.call("GET", "/v0/operator/machine-identity-read?enclosure=b", "")
	if want := jsonOf(t, `{"parts": {"board": {"serial": "B-1"}}}`); status != 200 || !reflect.DeepEqual(got, want) {
		t.Errorf("the read answered %d %v", status, got)
	}
	for _, c := range []struct{ body, done, reason string }{
		{`{"enclosures": ["a", "b"]}`, "true true", ""},
		{`{"enclosures": ["a", "b"]}`, "false false", "baseline-frozen"},
		{`{"enclosures": ["a", "b"], "body": {"again": true}}`, "true true", ""},
	} {
		_, got := r.call("POST", baseline, c.body)
		all := got.(map[string]any)["enclosures"].(map[string]any)
		a, b := all["a"].(map[string]any), all["b"].(map[string]any)
		if done := fmt.Sprint(a["done"], " ", b["done"]); done != c.done || c.reason != "" && a["reason"] != c.reason {
			t.Errorf("a baseline of %s: %v", c.body, got)
		}
	}
}

// A tyto that does not know them says so, and is asked for nothing else in their place.
func TestNumbersOfAnOldNode(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) {
		r.nodes["b"] = fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: ports, Old: true})
	})
	for _, act := range []string{"machine-identity", "machine-baseline"} {
		status, got := r.call("POST", "/v0/operator/"+act, `{"enclosures": ["a", "b"], "body": {}}`)
		if status != 400 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "no-act", "enclosures": {"b": "no-act"}}`)) {
			t.Errorf("%s answered %d %v", act, status, got)
		}
	}
	status, got := r.call("GET", "/v0/operator/machine-identity-read?enclosure=b", "")
	if status != 404 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "no-route", "enclosure": "b"}`)) {
		t.Errorf("the read answered %d %v", status, got)
	}
}

func TestOperatorReads(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	status, got := r.call("GET", "/v0/operator/machine-changes?after=7&enclosure=a", "")
	if want := jsonOf(t, `{"read": "machine-changes", "query": "after=7"}`); status != 200 || !reflect.DeepEqual(got, want) {
		t.Errorf("answered %d %v, want %v", status, got, want)
	}
	for _, c := range []struct {
		name   string
		answer error
		status int
		want   string
	}{
		{"no answer", nodeapi.ErrNoAnswer, 502, `{"reason": "no-answer", "enclosure": "a"}`},
		{"too much", nodeapi.ErrTooBig, 502, `{"reason": "too-big", "enclosure": "a"}`},
		{"a refusal", &nodeapi.Refusal{Status: 409, Reason: "not-now"}, 409, `{"reason": "not-now", "enclosure": "a"}`},
		{"one without a word", &nodeapi.Refusal{Status: 409}, 409, `{"reason": "refused", "enclosure": "a"}`},
	} {
		r.nodes["a"].Refuse(c.answer)
		if status, got := r.call("GET", "/v0/operator/updates?enclosure=a", ""); status != c.status ||
			!reflect.DeepEqual(got, jsonOf(t, c.want)) {
			t.Errorf("%s answered %d %v, want %d %s", c.name, status, got, c.status, c.want)
		}
	}
}
