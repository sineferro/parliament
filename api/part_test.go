// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	apiclient "github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/parts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/timing"
)

// asPart is a rig that is a part of a site, and a client of it as the site has one.
func asPart(t *testing.T, is bool) (*rig, *parts.Client) {
	r := newRig(t, func(r *rig) {
		if is {
			r.cfg.Part = parts.NewPart(r.siteClock, r.cfg.Keeper, r.cfg.Timing)
		}
		r.cfg.Start = func(_ context.Context, name string) error { r.started = append(r.started, name); return nil }
	})
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte(testToken), 0o600); err != nil {
		t.Fatal(err)
	}
	return r, parts.At(beside.Place{Settings: beside.Settings{Address: r.base, TokenFile: token}}, clock.Real())
}

// All that a site asks of a part goes over its API.
func TestAPartOverItsAPI(t *testing.T) {
	t.Parallel()
	r, c := asPart(t, true)
	line := timing.Line{Epoch: r.siteClock.Now(), Site: epoch.Add(time.Hour), Scale: 1}
	off := facts.Told{Acts: []facts.Act{{Feed: &facts.FeedAct{Feed: "whip"}}}}
	word := reconcile.Word{Number: 1, Line: &line, Anew: &reconcile.Anew{Site: "x", Cut: r.cfg.Plan.Digest()},
		Facts:  []reconcile.Said{{Facts: off}},
		Inputs: reconcile.Inputs{"a": {{Signal: "inlet", Value: 21.5}}}}
	for range 2 {
		if err := c.Tell(r.ctx, word); err != nil {
			t.Fatal(err)
		}
	}
	if now := r.cfg.Timing.Now(); now.Before(line.Site) || r.cfg.Keeper.State().Facts.Feeds["whip"].On {
		t.Errorf("it is %v, and the feed is on", now)
	}
	word.Number = 5
	no, _ := errors.AsType[*apiclient.Refusal](c.Tell(r.ctx, word))
	if no == nil || no.Reason != "out-of-step" || no.Expected != 2 {
		t.Errorf("another number: %+v", no)
	}
	other := reconcile.Word{Number: 2, Facts: []reconcile.Said{{Facts: facts.Told{Acts: []facts.Act{{Feed: &facts.FeedAct{}}}}}}}
	if err := c.Tell(r.ctx, other); beside.Why(err) != beside.OtherFiles {
		t.Errorf("a feed that it has not: %v", err)
	}
	another := reconcile.Word{Number: 2, Line: &line, Anew: &reconcile.Anew{Site: "y", Cut: word.Anew.Cut}}
	if err := c.Tell(r.ctx, another); beside.Why(err) != beside.OtherParent {
		t.Errorf("another site: %v", err)
	}

	report, err := c.News(r.ctx, reconcile.Mark{}, 1, 0)
	for since := report.Next; err == nil && report.Told < 1; since = report.Next {
		report, err = c.News(r.ctx, since, report.Told, time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	if report, err = c.News(r.ctx, reconcile.Mark{}, 0, 0); err != nil || len(report.Learnt) == 0 ||
		report.Machines["a"].Is.State != reconcile.Joined || !report.Whole {
		t.Errorf("for another site it is %+v, %v", report, err)
	}

	if all, err := c.Check(r.ctx); err != nil || len(all) > 0 {
		t.Errorf("a check gave %v, %v", all, err)
	}
	if is, err := c.Node(r.ctx, parts.NodeCall{Enclosure: "a", Method: "answers", ID: "machine-button"}); err != nil ||
		string(is.Answer) != "false" {
		t.Errorf("its node said %+v, %v", is, err)
	}
	button := reconcile.Operator{Enclosures: []string{"a"}, Act: "machine-button", Body: json.RawMessage(`{"computer":"host"}`)}
	if is, err := c.Know(r.ctx, button); err != nil || is.Answers || is.Lack != nil {
		t.Errorf("of an act it knows %+v, %v", is, err)
	}
	given, err := c.Give(r.ctx, reconcile.Given{At: r.cfg.Timing.Now(), Operator: button})
	if err != nil || !given.Enclosures["a"].Done {
		t.Errorf("the act came to %+v, %v", given, err)
	}
	if err := c.Start(r.ctx, "b"); err != nil || !reflect.DeepEqual(r.started, []string{"b"}) {
		t.Errorf("it started %q, %v", r.started, err)
	}
	if all, err := c.Records(r.ctx); err != nil || !reflect.DeepEqual(all, r.records) {
		t.Errorf("the records are %+v, %v", all, err)
	}
}

// What is the site's is refused by a part, and what is a part's by a site.
func TestWhoDrives(t *testing.T) {
	t.Parallel()
	r, _ := asPart(t, true)
	for path, body := range map[string]string{"/v0/clock/scale": `{"scale": 2}`,
		"/v0/facts/feed": `{"feed": "whip", "on": false}`,
		"/v0/restore":    `{"file": "/x"}`, "/v0/schedule/clear": `{"all": true}`} {
		if status, is := r.call("POST", path, body); status != http.StatusConflict ||
			!reflect.DeepEqual(is, map[string]any{"reason": "driven"}) {
			t.Errorf("%s gave %d, %v", path, status, is)
		}
	}
	const button = `{"enclosures": ["a"], "body": {"computer": "host"}}`
	if status, is := r.call("POST", "/v0/operator/machine-button", button); status != http.StatusOK {
		t.Errorf("an act of its nodes gave %d, %v", status, is)
	}
	if mode := r.get("/v0/status")["mode"]; mode != "driven" {
		t.Errorf("the mode of a part is %v", mode)
	}
	plain, c := asPart(t, false)
	if mode := plain.get("/v0/status")["mode"]; mode != "free" {
		t.Errorf("the mode of a site is %v", mode)
	}
	if err := c.Tell(r.ctx, reconcile.Word{Number: 1}); beside.Why(err) != beside.Free {
		t.Errorf("one that is no part: %v", err)
	}
}
