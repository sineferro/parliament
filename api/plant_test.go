// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/roost/format/roostdir"
	"github.com/sineferro/roost/platform/physics"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

// theHall is the example that has a plant, whose nodes are not here.
func theHall(t *testing.T) *site.Site {
	t.Helper()
	f, err := os.Open("../examples/hall/hall.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platforms.Of("../examples/hall/roost"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// aHall is a rig of the hall. Its trays say themselves what they do.
func aHall(t *testing.T, change ...func(*plant.Config)) *rig {
	t.Helper()
	s := theHall(t)
	k := s.Kinds["tray"]
	k.Physics = &physics.Device{Tells: map[string]string{physics.Exhaust: "out"}, Coolant: []physics.Coolant{
		{Stream: physics.Stream{Tells: map[string]string{physics.Heat: "heat", physics.Passes: "passes"}}}}}
	s.Kinds["tray"] = k
	roost, err := roostdir.Open("../examples/hall/roost")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roost.Close() })
	data, err := os.ReadFile("../examples/hall/roost/plants/hall.yaml")
	if err != nil {
		t.Fatal(err)
	}
	find := plant.Lookup(roost)
	platform := find.Platform
	find.Platform = func(name string) (*physics.Device, error) { // so that the trays say what they do
		if name == "tray" {
			return k.Physics, nil
		}
		return platform(name)
	}
	file, err := plantfile.Read(data, nil, find)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := plant.Build(s, file)
	if err != nil {
		t.Fatal(err)
	}
	return newRigOf(t, s, func(r *rig) {
		c := plant.Config{Plan: plan, Keeper: r.cfg.Keeper, Time: r.cfg.Timing, Log: r.cfg.Log,
			Logger: slog.New(slog.DiscardHandler)}
		for _, f := range change {
			f(&c)
		}
		withReaders(readerToken)(r)
		r.cfg.Plant, err = plant.New(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
	})
}

// An act on the plant while the site becomes a snapshot would be lost with that, or with what the plant goes back to.
func TestAnActOnThePlantDuringARestore(t *testing.T) {
	t.Parallel()
	var r *rig
	r = aHall(t, func(c *plant.Config) { c.Restoring = func() bool { return r.cfg.Site.Restoring() } })
	over := r.cfg.Site.Becoming()
	for _, want := range []int{http.StatusConflict, http.StatusNoContent} {
		status, body := r.call("POST", "/v0/plant/act", `{"do": "airHandler/off", "of": "hall/unit-1"}`)
		if m, _ := body.(map[string]any); status != want || want == http.StatusConflict && m["reason"] != "restoring" {
			t.Errorf("it answers %d %v, want %d", status, body, want)
		}
		over()
	}
}

func TestThePlant(t *testing.T) {
	t.Parallel()
	r := aHall(t)
	if status, _ := r.as(readerToken, "GET", "/v0/plant", ""); status != 200 {
		t.Errorf("a reader is answered %d", status)
	}
	if status, _ := r.as(readerToken, "POST", "/v0/plant/act", `{"do": "airHandler/off", "of": "hall/unit-1"}`); status != 403 {
		t.Errorf("an act of a reader's is answered %d", status)
	}
	got := r.get("/v0/plant")
	is, _ := got["plant"].(map[string]any)
	rooms, _ := is["rooms"].(map[string]any)
	devices, _ := is["devices"].(map[string]any)
	if got["late"] != false || got["stands"] != false || got["from"] == nil || rooms["hall"] == nil ||
		devices["n1-node-1"] == nil {
		t.Errorf("it is %v", got)
	}
	if invented, _ := got["invented"].([]any); len(invented) == 0 {
		t.Error("nothing is said to be invented")
	}
	for _, c := range []struct {
		body   string
		status int
		reason any
	}{
		{`{"do": "airHandler/off", "of": "hall/unit-1"}`, 204, nil},
		{`{"do": "airHandler/set", "of": "hall/unit-1", "to": 25}`, 204, nil},
		{`{"do": "airHandler/set", "of": "hall/unit-1"}`, 400, "invalid"},
		{`{"do": "airHandler/off", "of": "hall/unit-9"}`, 400, "invalid"},
		{`{"do": "burn", "of": "hall"}`, 400, "invalid"},
		{`{"do": "device/off", "of": "t1-tray-1"}`, 409, "node-says-that"},
		{`{"do": "device/off", "of": "n1-node-1"}`, 409, "site-says-that"},
		{`{"of": "hall/unit-1"}`, 400, "bad-body"},
	} {
		status, body := r.call("POST", "/v0/plant/act", c.body)
		m, _ := body.(map[string]any)
		if status != c.status || m["reason"] != c.reason {
			t.Errorf("%s answers %d %v", c.body, status, body)
		}
	}
	if status, body := r.call("POST", "/v0/facts/enclosure", `{"enclosure": "n1-node-1", "out": true}`); status != 200 {
		t.Errorf("the call that takes an enclosure out answers %d %v", status, body)
	}
	r.until("the act", func(e events.Event) bool {
		return e.Kind == events.PlantAct && e.Key == "airHandler/off" && e.Value == "hall/unit-1"
	})
	const question = `{"query": "{plant{late} place(name: \"hall\"){air{temperature}}}"}`
	if status, body := r.call("POST", "/v0/graphql", question); status != 200 ||
		!strings.Contains(fmt.Sprint(body), "temperature") {
		t.Errorf("a question is answered %d %v", status, body)
	}
}

func TestASiteWithoutAPlant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, c := range [][2]string{{"GET", "/v0/plant"}, {"POST", "/v0/plant/act"}} {
		body := ""
		if c[0] == "POST" {
			body = `{"do": "feed/off", "of": "whip"}`
		}
		if status, got := r.call(c[0], c[1], body); status != 409 ||
			!reflect.DeepEqual(got, any(map[string]any{"reason": "no-plant"})) {
			t.Errorf("%s answers %d %v", c[1], status, got)
		}
	}
}

// hasty is a time of which much passes with each look at it, but for the first few steps none is waited for.
type hasty struct {
	plant.Time
	looks atomic.Int64
	left  atomic.Int64
}

func (h *hasty) Now() time.Time {
	return h.Time.Now().Add(time.Duration(h.looks.Add(1)) * time.Minute)
}

func (h *hasty) UntilBy(ctx context.Context, _ func(float64) time.Time) error {
	if h.left.Add(-1) >= 0 {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestAPlantThatIsLateIsADoubt(t *testing.T) {
	t.Parallel()
	r := aHall(t, func(c *plant.Config) {
		h := &hasty{Time: c.Time}
		h.left.Store(1)
		c.Time = h
	})
	if got := r.get("/v0/status"); slices.Contains(got["why"].([]any), any("plant-late")) {
		t.Errorf("before it is late the reasons are %v", got["why"])
	}
	ctx, end := context.WithCancel(r.ctx)
	over := make(chan struct{})
	go func() { defer close(over); r.cfg.Plant.Run(ctx) }()
	defer func() { end(); <-over }()
	r.until("a late step", func(e events.Event) bool { return e.Kind == events.PlantLate })
	if got := r.get("/v0/status"); got["valid"] != false || !slices.Contains(got["why"].([]any), any("plant-late")) {
		t.Errorf("as it is late the site is valid: %v, and the reasons are %v", got["valid"], got["why"])
	}
}

// An updraft that is not there is a reason by itself and by what the log has of it, and is named once.
func TestEachReasonIsThereOnce(t *testing.T) {
	t.Parallel()
	r := aHall(t, func(c *plant.Config) {
		c.Beside = &beside.Place{Settings: beside.Settings{Address: "unix:/nowhere", TokenFile: "none"}, Dir: t.TempDir()}
		c.Base = clock.Real()
	})
	named := 0
	why, _ := r.get("/v0/status")["why"].([]any)
	for _, word := range why {
		if word == events.PlantUnknown {
			named++
		}
	}
	if named != 1 {
		t.Errorf("it is not valid for %v", why)
	}
}
