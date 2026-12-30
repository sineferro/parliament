// SPDX-License-Identifier: BSD-3-Clause

package reconcile_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// The whole of it on real nodes: a bus takes its members' AC at one instant, and what somebody else does to a node is put right.
func TestRealNodes(t *testing.T) {
	binary, roost := realnode.Need(t)
	const scale = 10
	accounts := filepath.Join(t.TempDir(), "accounts")
	if err := os.WriteFile(accounts, []byte("admin:0123456789abcdef:Administrator\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := isolate.SocketDir(t)
	s := &site.Site{
		Scale:      1,
		Kinds:      map[string]site.Kind{"k": {Platform: "levels", Bundle: "b1", Feed: "feed-a"}},
		Feeds:      map[string]site.Feed{"whip": {}},
		Enclosures: map[string]site.Enclosure{},
	}
	for i := range 4 {
		s.Enclosures[fmt.Sprint("n", i)] = site.Enclosure{Kind: "k", From: []string{"whip"}, Need: 1}
	}
	cfg := fleet.Config{Site: s, Name: "reconcile", Tyto: binary, Roost: roost, Accounts: accounts,
		Dir: filepath.Join(dir, "run"), Parallel: 4, Clock: clock.Real()}
	err := fleet.Run(t.Context(), cfg, func(f *fleet.Fleet) error {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		log := events.New(10000)
		tm := timing.New(clock.Real(), time.Time{}, scale, func(e events.Event) { log.Append(e) })
		k := reconcile.New(s, facts.New(s), tm, log, clock.Real(), reconcile.Pace{})
		over := make(chan struct{})
		go func() { defer close(over); k.Run(ctx) }()
		defer func() { cancel(); <-over }()
		nodes := map[string]nodeapi.Node{}
		for name := range s.Enclosures {
			c, err := nodeapi.Dial(f.Node(name).Operator, func() string { return f.Node(name).Token })
			if err != nil {
				return err
			}
			if err := k.Join(ctx, reconcile.Newcomer{Enclosure: name, API: c, Incarnation: 1}); err != nil {
				return err
			}
			nodes[name] = c
		}

		seq := log.After(0, 10000).Next
		if _, err := k.Act(ctx, time.Time{}, facts.Act{Feed: &facts.FeedAct{Feed: "whip"}}); err != nil {
			return err
		}
		until := func(what string, count int, is func(events.Event) bool) []events.Event {
			t.Helper()
			var got []events.Event
			for len(got) < count {
				page := log.After(seq, 10000)
				evs, next := page.Events, page.Next
				for _, e := range evs {
					if is(e) {
						got = append(got, e)
					}
				}
				seq = next
				if len(got) < count {
					log.Follow(ctx, seq, 1)
					if err := ctx.Err(); err != nil {
						t.Fatalf("%s: %d of %d seen", what, len(got), count)
					}
				}
			}
			return got
		}
		var lost events.Event
		// On a loaded machine a node may do it later than is in time, or not answer. Then that has to be told.
		late, missed := map[string]time.Duration{}, map[string]bool{}
		dark := until("AC lost", 4, func(e events.Event) bool {
			switch {
			case e.Kind == events.Fact && e.Key == "feed/whip":
				lost = e
			case e.Kind == events.Missed:
				missed[e.Enclosure] = true
			case e.Kind == events.Late:
				d, err := time.ParseDuration(e.Value)
				if err != nil {
					t.Errorf("late by %q", e.Value)
				}
				late[e.Enclosure] = d
			}
			return e.Kind == events.Reasserted || e.Kind == events.Change && e.Key == "node.power" && e.Value == reconcile.ACOff
		})
		const inTime = scale * 100 * time.Millisecond
		for _, e := range dark {
			if missed[e.Enclosure] {
				t.Logf("%s gave no answer to the feed's loss", e.Enclosure)
				continue
			}
			off, most := e.At.Sub(lost.At).Abs(), e.Within.Duration+lost.Within.Duration+inTime+late[e.Enclosure]
			if e.Kind != events.Change || off > most {
				t.Errorf("%s lost AC %v after the feed, within %v, by %s, and was told late by %v",
					e.Enclosure, off, e.Within, e.Kind, late[e.Enclosure])
			}
		}

		restore := nodeapi.Act{Name: "machine-ac-restore", Body: map[string]string{"feed": "feed-a"}}
		if err := nodes["n1"].Do(ctx, restore); err != nil {
			return err
		}
		until("the repair", 1, func(e events.Event) bool {
			return e.Kind == events.Reasserted && e.Enclosure == "n1" && e.Value == reconcile.ACOff
		})
		if err := nodes["n2"].Do(ctx, nodeapi.Act{Name: "clock-scale", Body: map[string]float64{"scale": 3}}); err != nil {
			return err
		}
		until("the foreign scale", 1, func(e events.Event) bool { return e.Kind == events.ForeignScale && e.Enclosure == "n2" })
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
