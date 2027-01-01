// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// networks is one, lan, with each error for what its fault is of.
type networks struct{ told chan reconcile.FaultAct }

func (networks) Knows(a reconcile.FaultAct) error {
	switch {
	case a.Network != "lan":
		return reconcile.ErrUnknown
	case a.Kind == "fire":
		return reconcile.ErrFault
	}
	return nil
}

func (networks) LeavesMoved(site.Link) bool  { return false }
func (networks) Reaches(string, string) bool { return false }

func (n networks) Do(_ context.Context, a reconcile.FaultAct, _ int) error {
	if a.Of == "" {
		n.told <- a
		return nil
	}
	if a.Of == "silent" {
		return errors.New("it did not answer")
	}
	return &reconcile.FaultError{Reason: a.Of}
}

func TestNetworkFault(t *testing.T) {
	t.Parallel()
	n := networks{make(chan reconcile.FaultAct, 1)}
	r := newRig(t, func(r *rig) { r.cfg.Keeper.Inside(n) })
	const path = "/v0/networks/fault"
	status, body := r.call("POST", path, `{"network": "lan", "kind": "api-down", "on": true}`)
	if m, _ := body.(map[string]any); status != 200 || len(m) != 1 || m["at"] == nil {
		t.Errorf("answered %d %v", status, body)
	}
	if got := <-n.told; got != (reconcile.FaultAct{Network: "lan", Fault: reconcile.Fault{Kind: "api-down"}, On: true}) {
		t.Errorf("the network was told %+v", got)
	}
	status, body = r.call("POST", "/v0/schedule/add",
		`{"act": "networks-fault", "body": {"network": "lan", "kind": "switch-stop", "of": "s", "on": false}, "after": "1h"}`)
	m, _ := body.(map[string]any)
	if status != 200 || m["id"] != 1. {
		t.Errorf("answered %d %v", status, body)
	}
	want := []any{map[string]any{"id": m["id"], "due": m["due"], "act": "networks-fault",
		"body": map[string]any{"network": "lan", "kind": "switch-stop", "of": "s", "on": false}}}
	if got := r.get("/v0/schedule")["entries"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("there waits %v, want %v", got, want)
	}
	if status, _ := r.call("POST", "/v0/schedule/clear", `{"id": 1}`); status != 204 {
		t.Errorf("taking it back answered %d", status)
	}
	for _, c := range []struct {
		body   string
		status int
		reason string
	}{
		{`{"kind": "api-down", "on": true}`, 400, "bad-body"},
		{`{"network": "lan", "on": true}`, 400, "bad-body"},
		{`{"network": "lan", "kind": "api-down"}`, 400, "bad-body"},
		{`{"network": "lan", "kind": "api-down", "on": true, "after": "1s"}`, 400, "bad-body"},
		{`{"network": "lan", "kind": "api-down", "on": true, "for": 1}`, 400, "bad-body"},
		{`{"network": "lan", "kind": "fire", "on": true}`, 400, "bad-body"},
		{`{"network": "wan", "kind": "api-down", "on": true}`, 400, "invalid"},
		{`{"network": "lan", "kind": "switch-stop", "of": "no-switch", "on": true}`, 409, "no-switch"},
		{`{"network": "lan", "kind": "switch-stop", "of": "silent", "on": true}`, 502, "no-answer"},
	} {
		status, got := r.call("POST", path, c.body)
		if status != c.status || !reflect.DeepEqual(apart(got), any(map[string]any{"reason": c.reason})) {
			t.Errorf("%s: answered %d %v, want %d %s", c.body, status, got, c.status, c.reason)
		}
	}
}

func TestNetworkStart(t *testing.T) {
	t.Parallel()
	var says error
	var told bytes.Buffer
	r := newRig(t, func(r *rig) {
		r.cfg.StartNetwork, r.cfg.Errors = func(context.Context, string) error { return says }, &told
	})
	for _, c := range []struct {
		err    error
		status int
		reason string
	}{{nil, 204, ""}, {reconcile.ErrUnknown, 400, "invalid"}, {fabrics.ErrNotEnded, 409, "not-ended"},
		{fabrics.ErrNotStarted, 502, "not-started"}, {fabrics.ErrNoAnswer, 502, "no-answer"},
		{errors.New("a fault of the program"), 500, "internal-error"}} {
		says = c.err
		status, got := r.call("POST", "/v0/networks/start", `{"network": "lan"}`)
		if reason, _ := child(got, "reason").(string); status != c.status || reason != c.reason {
			t.Errorf("%v: answered %d %v, want %d %s", c.err, status, got, c.status, c.reason)
		}
	}
	if got := told.String(); got != "internal-error: a fault of the program\n" {
		t.Errorf("of the faults of the program it told %q", got)
	}
}

func TestNetworkPeriod(t *testing.T) {
	t.Parallel()
	var says error
	var is fabrics.Period
	asked := ""
	r := newRig(t, func(r *rig) {
		r.cfg.Period = func(_ context.Context, name string) (fabrics.Period, error) { asked = name; return is, says }
	})
	const path = "/v0/networks/period"
	is = fabrics.Period{Seconds: 2, Verdict: "kept", Cables: []fabrics.Carried{}}
	want := map[string]any{"seconds": 2., "verdict": "kept", "spoiled": 0., "cables": []any{}}
	if status, got := r.call("POST", path, `{"network": "ib"}`); status != 200 || asked != "ib" ||
		!reflect.DeepEqual(got, any(want)) {
		t.Errorf("of %q it answered %d %v", asked, status, got)
	}
	is = fabrics.Period{Seconds: 3, Verdict: "cannot-tell", Spoiled: .25, Because: []string{"late"},
		CannotWait: []string{"a/h"}, Cables: []fabrics.Carried{{From: "a/h", To: "s/1", Limit: 4, Bytes: 5, Packets: 6,
			Share: .5, Waited: .125, Lost: 7}}}
	want = map[string]any{"seconds": 3., "verdict": "cannot-tell", "spoiled": .25, "because": []any{"late"},
		"cannotWait": []any{"a/h"}, "cables": []any{map[string]any{"from": "a/h", "to": "s/1", "limit": 4., "bytes": 5.,
			"packets": 6., "share": .5, "waited": .125, "lost": 7.}}}
	if status, got := r.call("POST", path, `{"network": "ib"}`); status != 200 || !reflect.DeepEqual(got, any(want)) {
		t.Errorf("answered %d %v", status, got)
	}
	for _, c := range []struct {
		err    error
		body   string
		status int
		reason string
	}{{nil, `{}`, 400, "bad-body"}, {reconcile.ErrUnknown, `{"network": "wan"}`, 400, "invalid"},
		{fabrics.ErrNoLimit, `{"network": "lan"}`, 409, "no-limit"}, {fabrics.ErrDown, `{"network": "ib"}`, 409, "network-down"},
	} {
		says = c.err
		status, got := r.call("POST", path, c.body)
		if status != c.status || !reflect.DeepEqual(apart(got), any(map[string]any{"reason": c.reason})) {
			t.Errorf("%v: answered %d %v, want %d %s", c.err, status, got, c.status, c.reason)
		}
	}
	// It is of what was measured since the last one, so it is no act that an instant could be given for.
	status, got := r.call("POST", "/v0/schedule/add", `{"act": "networks-period", "body": {"network": "ib"}, "after": "1h"}`)
	if status != 400 || child(got, "reason") != "no-act" {
		t.Errorf("for later it answered %d %v", status, got)
	}
}

func TestStatusOfNetworks(t *testing.T) {
	t.Parallel()
	now := fabrics.Status{Kind: fabrics.Ethernet, Phase: fabrics.Up, Faults: []reconcile.Fault{}}
	r := newRig(t, func(r *rig) {
		r.cfg.Networks = func() map[string]fabrics.Status {
			return map[string]fabrics.Status{"lan": now}
		}
	})
	want := map[string]any{"lan": map[string]any{"kind": "ethernet", "phase": "up", "failures": 0., "faults": []any{}}}
	if got := r.get("/v0/status"); !reflect.DeepEqual(got["networks"], any(want)) || got["valid"] != true {
		t.Errorf("there are %v, and valid is %v", got["networks"], got["valid"])
	}
	now.Trouble = "a manager that ends"
	if got := r.get("/v0/status"); !reflect.DeepEqual(got["why"], any([]any{"network-trouble"})) {
		t.Errorf("why is %v", got["why"])
	}
	now.Trouble, now.Phase = "", fabrics.Starting
	if got := r.get("/v0/status"); !reflect.DeepEqual(got["why"], any([]any{"network-down"})) {
		t.Errorf("why is %v", got["why"])
	}
	if got := newRig(t).get("/v0/status"); !reflect.DeepEqual(got["networks"], any(map[string]any{})) {
		t.Errorf("a site without any has %v", got["networks"])
	}
}

// A move that what runs the networks cannot follow is refused, now and for later, and the plug stays.
func TestAPortThatTheNetworksDoNotHave(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) { r.cfg.Keeper.Inside(networks{}) })
	const move = `{"link": "a/nv0", "to": "b/nv1"}`
	for path, body := range map[string]string{"/v0/facts/link": move,
		"/v0/schedule/add": `{"act": "facts-link", "body": ` + move + `, "after": "1h"}`} {
		status, answer := r.call("POST", path, body)
		if m, _ := answer.(map[string]any); status != 409 || m["reason"] != "unknown-port" {
			t.Errorf("%s answered %d %v", path, status, answer)
		}
	}
	if status, answer := r.call("POST", "/v0/facts/link", `{"link": "a/nv0", "loss": 0.5}`); status != 200 {
		t.Errorf("a loss answered %d %v", status, answer)
	}
}
