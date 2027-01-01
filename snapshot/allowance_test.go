// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/reconcile"
)

// tardy is networks and a plant of which each call takes a while, by its name, and comes to nothing where ctx ends before.
type tardy struct {
	takes map[string]time.Duration
	in    chan string // the calls that take any time
}

func (s *tardy) wait(ctx context.Context, call string) error {
	if s.takes[call] == 0 {
		return nil
	}
	s.in <- call
	select {
	case <-time.After(s.takes[call]):
		return nil
	case <-ctx.Done():
		return ErrAway
	}
}

type tardyNetworks struct {
	*lan
	*tardy
}

func (n tardyNetworks) Ready(ctx context.Context) error { return n.wait(ctx, "ready") }

func (n tardyNetworks) Save(ctx context.Context) ([]byte, error) {
	if err := n.wait(ctx, "save"); err != nil {
		return nil, err
	}
	return n.lan.Save(ctx)
}

func (n tardyNetworks) Suits(ctx context.Context, state []byte, left []reconcile.Left) error {
	return n.wait(ctx, "suits")
}

func (n tardyNetworks) Become(ctx context.Context, state []byte) error {
	if err := n.wait(ctx, "become"); err != nil {
		return err
	}
	return n.lan.Become(ctx, state)
}

type tardyPlant struct {
	boiler
	*tardy
}

func (p *tardyPlant) Save(ctx context.Context) ([]byte, error) {
	return []byte(p.is), p.wait(ctx, "plant save")
}

func (p *tardyPlant) Suits(ctx context.Context, _ []byte) error { return p.wait(ctx, "plant suits") }

func (p *tardyPlant) Become(ctx context.Context, state []byte) (func(context.Context), error) {
	if err := p.wait(ctx, "plant become"); err != nil {
		return nil, err
	}
	back, err := p.boiler.Become(ctx, state)
	return func(ctx context.Context) {
		if p.wait(ctx, "undo") == nil {
			back(ctx)
		}
	}, err
}

// What hangs beside the site is waited for some seconds in all. Then the site's time goes on, and the answer says what it is not.
// Acts go on meanwhile, but at the instant of a snapshot.
func TestWhatHangsIsGivenUp(t *testing.T) {
	const ever = time.Hour
	for name, c := range map[string]struct {
		takes  map[string]time.Duration
		takeIt bool // and no restore
		fails  bool // a node refuses its part
		reason string
		acts   bool // are looked at while the last of these hangs
	}{
		"the facts before a snapshot":  {map[string]time.Duration{"ready": ever}, true, false, NetworkUnknown, true},
		"the networks of a snapshot":   {map[string]time.Duration{"save": ever}, true, false, NetworkUnknown, false},
		"the plant of a snapshot":      {map[string]time.Duration{"plant save": ever}, true, false, PlantUnknown, false},
		"the look at the networks":     {map[string]time.Duration{"suits": ever}, false, false, NetworkUnknown, true},
		"the look at the plant":        {map[string]time.Duration{"plant suits": ever}, false, false, PlantUnknown, true},
		"the plant of a restore":       {map[string]time.Duration{"plant become": ever}, false, false, PlantUnknown, true},
		"the networks of a restore":    {map[string]time.Duration{"become": ever}, false, false, NetworksNotRestored, true},
		"the plant that is taken back": {map[string]time.Duration{"undo": ever}, false, true, NotRestored, true},
		"each for a while": {map[string]time.Duration{"suits": 4 * time.Second, "plant suits": 4 * time.Second,
			"plant become": 4 * time.Second}, false, false, PlantUnknown, false},
	} {
		t.Run(name, func(t *testing.T) {
			networked(t, func(r *rig, n *lan) {
				slow := &tardy{in: make(chan string, 9)}
				r.Networks, r.Plant = tardyNetworks{n, slow}, &tardyPlant{boiler{is: `"warm"`}, slow}
				snap := r.taken()
				slow.takes = c.takes
				if c.fails {
					for _, node := range r.nodes {
						node.fail("restore", &nodeapi.Refusal{Reason: "bad-body"})
					}
				}
				from, over := time.Now(), make(chan error, 1)
				go func() {
					if c.takeIt {
						_, err := r.Take(r.Context())
						over <- err
						return
					}
					over <- r.Restore(r.Context(), snap)
				}()
				if c.acts {
					<-slow.in
					asked := time.Now()
					_, err := r.Keeper.Fault(r.Context(), time.Time{}, crash)
					r.must(err)
					if took := time.Since(asked); took > time.Second {
						r.Errorf("an act took %v meanwhile", took)
					}
				}
				err := <-over
				if no, is := err.(*Error); !is || no.Reason != c.reason {
					r.Errorf("it gives %v, want %s", err, c.reason)
				}
				if took := time.Since(from); took < 4*time.Second || took > waiting+2*time.Second {
					r.Errorf("it took %v", took)
				}
				if r.Timing.Scale() != 1 || r.Keeper.Half() != nil {
					r.Errorf("the site goes at %v, half restored as %v", r.Timing.Scale(), r.Keeper.Half())
				}
			})
		})
	}
}
