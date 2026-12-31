// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/sineferro/parliament/site"
)

// Whatever a model was before, a restore makes it the saved one, and tells of all that this changed and of nothing else.
func TestRestore(t *testing.T) {
	for _, build := range []func() *site.Site{demo, deep, ring, nested} {
		for seed := range uint64(60) {
			r := rand.New(rand.NewPCG(seed, 2))
			s := build()
			was, m := New(s), New(s)
			for range 30 {
				for _, m := range []*Model{was, m} {
					_, step := random(r, s)
					if a, ok := step.(Act); ok && (a.Feed != nil || a.Loop != nil) {
						a.Plant = r.IntN(3) == 0
						step = a
					}
					do(t, m, step)
					cables(t, r, m)
				}
			}
			for name := range was.readings {
				if !was.gone[name] {
					do(t, was, current(name)) // as whoever saves it reads them for that
				}
			}
			text, err := json.Marshal(was.Save())
			if err != nil {
				t.Fatal(err)
			}
			var saved Saved
			if err := json.Unmarshal(text, &saved); err != nil {
				t.Fatal(err)
			}
			live := map[string]Reading{}
			for name, reading := range was.readings {
				if !was.gone[name] {
					live[name] = reading
				}
			}
			before, wanted := slices.Clone(m.facts), m.Wants()
			m.Touched()
			changes, err := m.Restore(saved, live)
			if err != nil {
				t.Fatal(err)
			}
			touches(t, m, wanted)
			for _, c := range changes {
				i := slices.IndexFunc(before, func(b Change) bool { return b.Enclosure == c.Enclosure && b.Key == c.Key })
				if before[i] == c {
					t.Errorf("told of %+v, which was so", c)
				}
				before[i] = c
			}
			same(t, "what the changes make of the facts", before, was.facts)
			same(t, "state", m.State(), was.State())
			same(t, "wants", m.Wants(), was.Wants())
			same(t, "what is saved of it again", m.Save(), was.Save())
			if t.Failed() {
				t.Fatalf("seed %d, saved as %s", seed, text)
			}
		}
	}
}

// cables may move the plug of a link to any port that takes it, and end the move of some that are out. It does nothing else, as
// what a move comes to depends on those before it.
func cables(t *testing.T, r *rand.Rand, m *Model) {
	t.Helper()
	if len(m.site.Links) == 0 {
		return
	}
	i := r.IntN(len(m.site.Links))
	var to []string
	for _, name := range sorted(m.site.Enclosures) {
		for _, port := range sorted(m.kind(name).Ports) {
			end := name + "/" + port
			taken := slices.ContainsFunc(m.site.Links, func(l site.Link) bool { return nameOf(l) == end })
			if !taken && m.kind(name).Ports[port] == m.site.Links[i].B.Width {
				to = append(to, end)
			}
		}
	}
	if r.IntN(2) == 0 {
		do(t, m, moveAct(nameOf(m.site.Links[i]), to[r.IntN(len(to))]))
	}
	for _, name := range sorted(m.moving) {
		if r.IntN(3) == 0 {
			do(t, m, plugAct(name))
		}
	}
	same(t, "what is worked out again", m.settle(), []Change(nil))
}

// A cable in order again leaves nothing to save.
func TestSaveOfACableInOrder(t *testing.T) {
	m := New(demo())
	do(t, m, lossAct("tray-1/nv0", 0.5), lossAct("tray-1/nv0", 0), moveAct("tray-1/nv0", "bench/p0"), plugAct("tray-1/nv0"),
		moveAct("tray-1/nv0", "sw-1/p0"), plugAct("tray-1/nv0"))
	same(t, "what is saved", m.Save(), New(demo()).Save())
}

// What was read before AC fell stays that over a restore, unless the node is read for it. A file may be of before this was saved.
func TestRestoreOfWhatIsOutdated(t *testing.T) {
	was := New(nested())
	do(t, was, said{"tray-1", runs}, busAct("bar", true), busAct("bar", false), lost("tray-1"))
	saved := was.Save()
	same(t, "what is saved", saved.Outdated, []string{"sw-1", "tray-1", "tray-2"})
	older := saved
	older.Outdated = nil
	off := older
	off.Acts = []Act{busAct("bar", true)}
	for _, c := range []struct {
		name  string
		saved Saved
		live  map[string]Reading
		then  []any
		is    string
	}{
		{"gone", saved, nil, nil, PerstAsserted},
		{"read", saved, map[string]Reading{"tray-1": runs}, nil, PerstReleased},
		{"of before", older, nil, nil, PerstReleased},
		{"without AC, and read since that fell", off, nil, []any{busAct("bar", false)}, PerstReleased},
	} {
		m := New(nested())
		if _, err := m.Restore(c.saved, c.live); err != nil {
			t.Fatal(err)
		}
		do(t, m, c.then...)
		same(t, c.name, m.State().Enclosures["held"].Perst, c.is)
	}
}

func TestRestoreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		saved Saved
		live  map[string]Reading
		want  error
	}{
		"an act":              {Saved{Acts: []Act{busAct("bar", true), loopAct("cdu", "off")}}, nil, ErrValue},
		"a plug of no link":   {Saved{Plugs: []Plug{{Link: "bar", In: "sw-1/p3"}}}, nil, ErrUnknown},
		"a plug in no port":   {Saved{Plugs: []Plug{{Link: "tray-1/nv0", In: "sw-1/p9"}}}, nil, ErrUnknown},
		"a port too wide":     {Saved{Plugs: []Plug{{Link: "bench/eth0", In: "sw-1/p3"}}}, nil, ErrValue},
		"two plugs in a port": {Saved{Plugs: []Plug{{Link: "tray-1/nv0", In: "sw-1/p1"}}}, nil, ErrValue},
		"moves below none":    {Saved{Plugs: []Plug{{Link: "tray-1/nv0", In: "sw-1/p0", Moves: -1}}}, nil, ErrValue},
		"one that is gone":    {Saved{Acts: []Act{busAct("bar", true)}, Gone: map[string]Reading{"r1": nil}}, nil, ErrUnknown},
		"one of before":       {Saved{Acts: []Act{busAct("bar", true)}, Outdated: []string{"r1"}}, nil, ErrUnknown},
		"one that is no more": {Saved{Acts: []Act{busAct("bar", true)}}, map[string]Reading{"r1": {}}, ErrUnknown},
	} {
		m := New(demo())
		before := m.State()
		if changes, err := m.Restore(c.saved, c.live); !errors.Is(err, c.want) || changes != nil {
			t.Errorf("%s: %v and %v, want %v", name, changes, err, c.want)
		}
		same(t, name+": the state", m.State(), before)
	}
}
