// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// settle tells the log of changed facts and works out what the nodes should hold now. What is new in that is due to its node, to
// one that is lost once it is back. by is the act that all this is of, 0 for none that had to wait. It requires k.mu.
func (k *Keeper) settle(changes []facts.Change, when instant, by int) {
	k.settleBy(changes, func(facts.Change) instant { return when }, by)
}

// settleReadings does what settle does for the readings by which enclosures deliver, or do not any more. Each is work for the
// whole site, and where a feed goes off there is one for each of its shelves, so all that came by now are settled as one. Run
// calls it once there is one, and so does whoever needs the facts as they are. It requires k.mu.
func (k *Keeper) settleReadings() {
	if len(k.news) == 0 {
		return
	}
	news := k.news
	k.news = map[string]instant{}
	k.settleBy(k.model.Settle(), func(c facts.Change) instant {
		var mine []instant
		for _, enclosure := range k.needs(c) {
			if when, is := news[enclosure]; is {
				mine = append(mine, when)
			}
		}
		if mine == nil {
			mine = slices.Collect(maps.Values(news))
		}
		return slices.MaxFunc(mine, func(a, b instant) int { return a.at.Compare(b.at) })
	}, 0)
}

// settleBy is settle, where when says of which reading or act a change is. It requires k.mu.
func (k *Keeper) settleBy(changes []facts.Change, when func(facts.Change) instant, by int) {
	touched := k.model.Touched()
	if len(changes) == 0 && len(touched) == 0 {
		return
	}
	if len(changes) > 0 {
		evs := make([]events.Event, len(changes))
		for i, c := range changes {
			t := k.dated(c, when(c))
			evs[i] = events.Event{At: t.at, Within: duration.Of(t.within), Kind: events.Fact,
				Enclosure: c.Enclosure, Key: c.Key, Value: c.Value, To: c.To, Loss: c.Loss, Delay: c.Delay, ActID: by}
		}
		k.log.Append(evs...)
	}
	poke(k.dirt)
	poke(k.moved)
	k.recable()
	k.unsent = k.unsent || k.above.cut()
	for _, name := range touched {
		k.below.changed(name)
		before := k.wants[name]
		k.wants[name] = k.targets(name)
		n := k.nodes[name]
		if n == nil || !n.known {
			continue
		}
		for key, t := range k.wants[name] {
			if before[key] != t {
				n.errand(key).retarget(by)
				n.calm = 0
				k.unsent = true
			}
		}
	}
	poke(k.stir)
}

// needs is the enclosures whose readings a bus, a link, the AC or the PERST of an enclosure or what a feed or bus gives hangs
// on, nil for any other fact. It requires k.mu.
func (k *Keeper) needs(c facts.Change) []string {
	if link, is := strings.CutPrefix(c.Key, facts.KeyLink); is {
		var all []string
		for _, end := range k.model.Ends(link) {
			all = append(append(all, end), k.sources[end]...)
		}
		return all
	}
	if feed, is := strings.CutPrefix(c.Key, facts.KeyACBy); is {
		return k.sources[facts.KeyBus+k.site.Enclosures[c.Enclosure].By[feed]]
	}
	switch c.Key {
	case facts.KeyAC:
		return k.sources[c.Enclosure]
	case facts.KeyPerst:
		in := k.site.Enclosures[c.Enclosure].In
		return append([]string{in}, k.sources[in]...)
	}
	return k.sources[c.Key]
}

// instant is one of site time that may be off by within.
type instant struct {
	at     time.Time
	within time.Duration
}

// fact is one by the names that a Change has.
type fact struct{ enclosure, key string }

// dated is when a fact changed, where when is the instant of the reading that showed it. Nodes are read one after another, so
// what needs several of them may be shown by one that was not the last to come on, and what an act changed ahead of its instant
// by a reading of before that. None is of before the last change of the same fact. It requires k.mu.
func (k *Keeper) dated(c facts.Change, when instant) instant {
	is := fact{c.Enclosure, c.Key}
	least := []instant{k.told[is]}
	if c.Value == "up" || c.Value == "on" || c.Value == facts.PerstReleased {
		for _, enclosure := range k.needs(c) {
			least = append(least, k.powerAt[enclosure])
		}
	}
	for _, t := range least {
		if t.at.After(when.at) {
			when = t
		}
	}
	k.told[is] = when
	return when
}

func (k *Keeper) targets(enclosure string) map[string]target {
	return targets(k.site.Kinds[k.site.Enclosures[enclosure].Kind], k.model.Want(enclosure))
}

// perstKey is the key at which an enclosure's node is told of PERST, "" for one that is not. It is a target only once the
// enclosure that it sits in was read.
func (k *Keeper) perstKey(enclosure string) string {
	if !k.site.TellsPerst(enclosure) {
		return ""
	}
	kind := k.site.Kinds[k.site.Enclosures[enclosure].Kind]
	return kind.PerstKey().String()
}

// learn gives the model what the node holds. What follows is told by Run, to every node at one instant. It requires k.mu.
func (k *Keeper) learn(n *node, when instant) {
	holds, had := n.readingOf(k.keys[n.enclosure]), n.modelled
	if !sameBut(had, holds, k.site.Kinds[k.site.Enclosures[n.enclosure].Kind].Load) {
		n.held = nil
	}
	n.modelled = holds
	k.learnt(n.enclosure, had, holds, when)
}

// learnt is learn for an enclosure that held something else before. It requires k.mu.
func (k *Keeper) learnt(enclosure string, had, holds facts.Reading, when instant) {
	k.journal(Learnt{Enclosure: enclosure, Reads: holds}, when)
	kind := k.site.Kinds[k.site.Enclosures[enclosure].Kind]
	differs := func(states site.States) bool {
		for _, texts := range states {
			for key := range texts {
				if holds[key] != had[key] {
					return true
				}
			}
		}
		return false
	}
	powered := differs(kind.Powered) || differs(kind.ReleasesPerst)
	for _, own := range kind.Ready {
		powered = powered || differs(own)
	}
	delivers := differs(kind.Delivers)
	if _, again := k.news[enclosure]; delivers && again {
		k.settleReadings() // or what it said before would never have been
	}
	if delivers || powered {
		k.powerAt[enclosure] = when
		poke(k.dirt)
		k.recable()
	}
	changes, _ := k.model.Read(enclosure, holds) // the site has it
	k.settle(changes, when, 0)
	if delivers {
		k.news[enclosure] = when
		poke(k.stir)
	}
}

// tookAC says whether what was read of a node last is of after it took the AC that it was told of. One whose kind names no feed
// is told of none, and goes on whatever that does.
func (k *Keeper) tookAC(n *node) bool {
	return !slices.ContainsFunc(n.acKeys, func(key string) bool {
		t, told := k.wants[n.enclosure][key]
		return told && (n.unseen(key) || !n.holds(key, t))
	})
}

// sameBut says whether two readings are the same but for one key.
func sameBut(a, b facts.Reading, but string) bool {
	part := func(of, other facts.Reading) bool {
		for key, text := range of {
			if is, ok := other[key]; key != but && (!ok || is != text) {
				return false
			}
		}
		return true
	}
	return part(a, b) && part(b, a)
}

// drop requires k.mu.
func (k *Keeper) drop(enclosure string, now time.Time) {
	k.journal(Learnt{Enclosure: enclosure, Gone: true}, instant{at: now})
	poke(k.dirt)
	poke(k.moved)
	k.recable()
	changes, _ := k.model.Drop(enclosure) // the site has it
	k.settle(changes, instant{at: now}, 0)
}
