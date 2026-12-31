// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/scenario"
)

// hesitant is a network that has the switch leaf-1 alone, and takes longer over each act than a scenario leaves between two
// looks.
type hesitant struct {
	networks
	clock clock.Clock
}

func (h hesitant) Do(_ context.Context, a reconcile.FaultAct, _ int) error {
	<-h.clock.After(300 * time.Millisecond)
	if a.Of != "leaf-1" {
		return &reconcile.FaultError{Reason: reconcile.NoSwitch}
	}
	return nil
}

func (r *rig) scenario(step string) error {
	r.Helper()
	s, err := scenario.Read(strings.NewReader("{apiVersion: parliament/v0, kind: Scenario, steps: [{" + step + "}]}"))
	if err != nil {
		r.Fatal(err)
	}
	at := map[string]scenario.Enclosure{}
	for name := range r.nodes {
		at[name] = scenario.Enclosure{}
	}
	return scenario.Run(r.ctx, s, scenario.Config{Address: strings.TrimPrefix(r.base, "http://"), Token: testToken,
		Enclosures: at, HTTP: client, Clock: r.siteClock})
}

// A network says what it makes of an act only once it has tried it, and until then the step is not over.
func TestScenarioSeesWhatANetworkRefuses(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) { r.cfg.Keeper.Inside(hesitant{clock: r.siteClock}) })
	err := r.scenario(`networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..2}", on: true}`)
	var f *scenario.Failure
	if !errors.As(err, &f) || f.Wanted != "networks-fault leaf-2 done" || f.Had != reconcile.NoSwitch {
		t.Errorf("a switch that is not there: %v", err)
	}
}

// A step on nodes goes through the site, which has its say, and knows of it after.
func TestScenarioActsOnNodesThroughTheSite(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, step := range []string{
		`operator: {enclosure: a, act: machine-button, body: {computer: host}}`,
		`operator: {enclosure: a, act: machine-button, body: {computer: x}, expect: {refused: invalid}}`,
		`operator: {enclosure: a, act: new-act, expect: {refused: no-act}}`,
		`operator: {enclosure: a, act: machine-ac-loss, body: {feed: feed-a}, expect: {refused: site-holds}}`,
	} {
		if err := r.scenario(step); err != nil {
			t.Errorf("%s: %v", step, err)
		}
	}
	r.until("the event of it", func(e events.Event) bool {
		return e.Kind == events.Operator && e.Enclosure == "a" && e.Key == "machine-button" && e.Value == ""
	})
}
