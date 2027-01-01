// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"github.com/sineferro/roost/format/roostdir"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
	"github.com/sineferro/parliament/timing"
)

// behindOne is the hall with its trays and its leaves on feeds of their own, all three behind one breaker that the site does not
// know.
func behindOne(t *testing.T) (*site.Site, *plant.Plan) {
	t.Helper()
	const hall = "../../examples/hall/"
	f, err := os.Open(hall + "hall.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platforms.Of(hall+"roost"))
	if err != nil {
		t.Fatal(err)
	}
	roost, err := roostdir.Open(hall + "roost")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { roost.Close() })
	from, err := plant.File(roost, s.Plant)
	if err != nil {
		t.Fatal(err)
	}
	from.Feeds["up"] = from.Feeds["power"]
	for name, kind := range map[string]string{"power": "", "of-trays": "tray", "of-leaves": "leaf"} {
		from.Feeds[name], s.Feeds[name] = plantfile.Feed{On: "up"}, s.Feeds["power"]
		for enclosure, e := range s.Enclosures {
			if e.Kind == kind {
				e.From = []string{name}
				s.Enclosures[enclosure] = e
			}
		}
	}
	p, err := plant.Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

// What a breaker did before a restore takes no feed from the site after it, however close the two are.
func TestNoActOfThePlantOutlastsARestore(t *testing.T) {
	t.Parallel()
	s, plan := behindOne(t)
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		base, log := clock.Real(), events.New(100000)
		tm := timing.New(base, time.Time{}, 1, func(e events.Event) { log.Append(e) })
		k := reconcile.New(s, facts.New(s), tm, log, base, reconcile.Pace{})
		p, err := plant.New(ctx, plant.Config{Plan: plan, Keeper: k, Time: tm, Log: log, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		of := snapshot.Of{Site: "x", Name: "hall", Accounts: "y"}
		shots := snapshot.New(snapshot.Config{Of: of, Plan: s, Keeper: k, Timing: tm, Log: log, Clock: base, Plant: p,
			End: func(_ []string, restore func() bool) { restore() }})
		over := make(chan struct{}, 2)
		defer func() { cancel(); <-over; <-over }()
		go func() { k.Run(ctx); over <- struct{}{} }()
		var all []reconcile.Newcomer
		for _, name := range slices.Sorted(maps.Keys(s.Enclosures)) {
			kind := s.Kinds[s.Enclosures[name].Kind]
			c := fake.Config{Detectors: kind.Flows}
			if feeds := kind.External(); len(feeds) > 0 {
				c.Feed = feeds[0]
			}
			all = append(all, reconcile.Newcomer{Enclosure: name, API: fake.New(base, c), Incarnation: 1})
		}
		if err := k.Join(ctx, all...); err != nil {
			t.Fatal(err)
		}
		go func() { p.Run(ctx); over <- struct{}{} }()
		time.Sleep(3 * time.Second)
		file := filepath.Join(dir, "s")
		if err := snapshot.Write(file, func() (*snapshot.Snapshot, error) { return shots.Take(ctx) }); err != nil {
			t.Fatal(err)
		}
		dark := func() (names []string) {
			f := k.State().Facts
			for name, is := range f.Feeds {
				if !is.On {
					names = append(names, name)
				}
			}
			for name, is := range f.Loops {
				if is.State != facts.LoopOK {
					names = append(names, name)
				}
			}
			return names
		}
		for after := time.Duration(0); after < 1500*time.Millisecond; after += 20 * time.Millisecond {
			saved, err := shots.Read(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Do(ctx, plant.Act{Do: "breaker/open", Of: "up"}); err != nil {
				t.Fatal(err)
			}
			time.Sleep(after)
			was := len(dark())
			if err := shots.Restore(ctx, saved); err != nil {
				t.Fatal(err)
			}
			time.Sleep(5 * time.Second)
			if left := dark(); len(left) > 0 || p.Status().Plant.Feeds["up"].Breaker.Open {
				t.Errorf("restored %v after the breaker opened, when %d of all were dark, the site has %q without power", after,
					was, left)
			}
		}
	})
}
