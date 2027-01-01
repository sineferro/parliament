// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
)

var seeds = flag.Uint64("seeds", 25, "how many random runs there are of a site whose parts are lost")

// random is some acts on a site, and with them what happens to the programs of its parts, which a whole site has nothing of. What
// gives power in the rack of a part that is away is left alone, as that part never hears of what was undone by the time that it
// is back. Once all is over each part is there.
func random(seed uint64) (names []string, acts, troubles []func(*world)) {
	r := rand.New(rand.NewPCG(seed, 7))
	fact := func(a facts.Act) func(*world) {
		return func(w *world) { w.act(a) }
	}
	pushes := func(name string) func(*world) {
		return func(w *world) { _ = press(name)(w) } // which one without AC refuses
	}
	add := func(name string, act, trouble func(*world)) {
		names, acts, troubles = append(names, name), append(acts, act), append(troubles, trouble)
	}
	back := map[int]func(*world){} // by rack, what ends the trouble of its part
	for range 25 {
		n := 1 + r.IntN(3)
		part, on := fmt.Sprintf("r%d", n), r.IntN(2) == 0
		if r.IntN(3) == 0 {
			if ends := back[n]; ends != nil {
				add(part+" is back", nil, ends)
				delete(back, n)
				continue
			}
			switch r.IntN(3) {
			case 0:
				add(part+" is killed", nil, func(w *world) { w.kill(part) })
				back[n] = func(w *world) { w.beginPart(part) }
			case 1:
				add(part+" hangs", nil, func(w *world) { w.to[part].stands(true) })
				back[n] = func(w *world) { w.to[part].stands(false) }
			case 2:
				lost := 1 + r.IntN(4)
				add(part+" is not heard", nil, func(w *world) { to := w.to[part]; to.mu.Lock(); to.lose = lost; to.mu.Unlock() })
			}
			continue
		}
		if what := r.IntN(6); back[n] == nil && what < 4 {
			name := []string{"a", "b", "shelf"}[r.IntN(3)] + fmt.Sprintf("-%d", n)
			switch what {
			case 0:
				add(fmt.Sprintf("whip-%d on %v", n, on), fact(whip(fmt.Sprintf("whip-%d", n), on)), nil)
			case 1:
				add(fmt.Sprintf("bar-%d broken %v", n, on),
					fact(facts.Act{Bus: &facts.BusAct{Bus: fmt.Sprintf("bar-%d", n), Broken: on}}), nil)
			case 2:
				add(fmt.Sprintf("%s out %v", name, on),
					fact(facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: name, Out: on}}), nil)
			case 3:
				add(name+" pressed", pushes(name), nil)
			}
			continue
		}
		if path := []string{fmt.Sprintf("cartridge-%d", n), fmt.Sprintf("b-%d/nv1", 1+r.IntN(2))}[r.IntN(2)]; r.IntN(3) > 0 {
			add(fmt.Sprintf("%s out %v", path, on), fact(facts.Act{Path: &facts.PathAct{Path: path, Out: on}}), nil)
		} else {
			add(fmt.Sprintf("a-%d/nv0 loses", n),
				fact(facts.Act{Link: &facts.LinkAct{Link: fmt.Sprintf("a-%d/nv0", n), Loss: new(float64(r.IntN(3)) / 4)}}), nil)
		}
	}
	for n := 1; n <= 3; n++ {
		if ends := back[n]; ends != nil {
			add(fmt.Sprintf("r%d is back", n), nil, ends)
		}
	}
	return names, acts, troubles
}

// Whatever is done to a site while its parts are killed, hang or are not heard, it comes to the same as on a whole one.
func TestPartsThatAreLostAtRandom(t *testing.T) {
	type seen struct {
		States map[string]reconcile.Enclosure
		Facts  facts.State
		Power  map[string]string
	}
	for seed := range *seeds {
		names, acts, troubles := random(seed)
		pauses := rand.New(rand.NewPCG(seed, 8))
		waits := make([]time.Duration, len(names))
		for i := range waits {
			waits[i] = time.Duration(pauses.IntN(9000)) * time.Millisecond
		}
		see := func(parts map[string][]string) (is seen) {
			run(t, parts, func(w *world) {
				for i := range names {
					if acts[i] != nil {
						acts[i](w)
						w.rest(3 * time.Second) // or a button would be pressed sooner after an act in one than in the other
					} else if parts != nil {
						troubles[i](w)
					}
					w.rest(waits[i])
				}
				w.rest(20 * time.Second)
				is = seen{States: w.states(), Facts: w.keeper.State().Facts, Power: w.all()}
				for name := range parts {
					for enclosure, e := range w.to[name].to.keeper.State().Facts.Enclosures {
						if !reflect.DeepEqual(e, is.Facts.Enclosures[enclosure]) {
							t.Errorf("seed %d: %s has %s as %+v, and the site as %+v", seed, name, enclosure, e,
								is.Facts.Enclosures[enclosure])
						}
					}
				}
			})
			return is
		}
		whole, cut := see(nil), see(each)
		if !reflect.DeepEqual(whole, cut) {
			t.Errorf("seed %d, after %s:\n in parts %+v\nas a whole %+v", seed, strings.Join(names, ", "), cut, whole)
		}
		if t.Failed() {
			return
		}
	}
}
