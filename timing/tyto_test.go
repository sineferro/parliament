// SPDX-License-Identifier: BSD-3-Clause

package timing_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// Real nodes have clocks that no test drives: whatever the site did to its scale, each of their instants is the site's within
// what Site says, and a shared act is one instant on all.
func TestRealNodes(t *testing.T) {
	binary, roost := realnode.Need(t)
	accounts := filepath.Join(t.TempDir(), "accounts")
	if err := os.WriteFile(accounts, []byte("admin:0123456789abcdef:Administrator\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "parl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := &site.Site{Kinds: map[string]site.Kind{"k": {Platform: "levels", Bundle: "b1"}}, Enclosures: map[string]site.Enclosure{}}
	for i := range 6 {
		s.Enclosures[fmt.Sprint("n", i)] = site.Enclosure{Kind: "k"}
	}
	cfg := fleet.Config{Site: s, Name: "timing", Tyto: binary, Roost: roost, Accounts: accounts, Dir: filepath.Join(dir, "run"),
		Parallel: 3, Clock: clock.Real()}
	err = fleet.Run(t.Context(), cfg, func(f *fleet.Fleet) error {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		tm := timing.New(clock.Real(), time.Time{}, 1, func(e events.Event) { t.Errorf("told of %+v", e) })
		joined := time.Now()
		nodes, acts := map[string]nodeapi.Node{}, map[string][]nodeapi.Act{}
		for name := range s.Enclosures {
			c, err := nodeapi.Dial(f.Node(name).Operator, func() string { return f.Node(name).Token })
			if err != nil {
				return err
			}
			if err := tm.Join(ctx, name, c); err != nil {
				return err
			}
			nodes[name] = c
			acts[name] = []nodeapi.Act{{Name: "machine-ac-loss", Body: map[string]string{"feed": "feed-a"}}}
		}
		most := time.Since(joined) // what cannot be known better: how long it all took, which on a loaded machine is long
		for _, scale := range []float64{10, 0, 60, 0, 1, 60} {
			began := time.Now()
			if err := tm.SetScale(ctx, scale); err != nil {
				return fmt.Errorf("scale %v: %w", scale, err)
			}
			most += time.Duration(float64(time.Since(began)) * max(scale, 1))
			for name, n := range nodes {
				before := tm.Now()
				c, err := n.Clock(ctx)
				after := tm.Now()
				if err != nil {
					return err
				}
				at, within := tm.Site(name, c.Now)
				if c.Scale != scale || at.Before(before.Add(-within)) || at.After(after.Add(within)) || within > most {
					t.Errorf("at scale %v %s goes at %v and reads %v within %v of at most %v, want from %v to %v", scale, name,
						c.Scale, at, within, most, before, after)
				}
			}
		}
		at := tm.Now().Add(2 * tm.Lead(1))
		done := tm.Together(ctx, at, acts)
		for _, r := range done {
			if r.Err != nil || r.At.Before(at.Add(-r.Within)) {
				t.Errorf("%s acted at %v, late %v: %v; want at %v", r.Enclosure, r.At, r.Late, r.Err, at)
			}
		}
		if len(done) != len(nodes) {
			t.Errorf("%d results of %d nodes", len(done), len(nodes))
		}
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
