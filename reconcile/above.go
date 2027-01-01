// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// Parts is the parts of a site, for the keeper that is above them.
type Parts interface {
	// Say has a part hear a word after all that it was told before, and gives what is closed once the nodes there were told, or
	// nothing is heard of the part. It is called under a lock of the keeper, and waits for nothing.
	Say(part string, w Word) <-chan struct{}
	// Lead is how far ahead of its instant a word has to be said for every node to be in time, by the base clock.
	Lead() time.Duration
}

// above is what the keeper of a site knows of its parts. Keeper.mu guards it. The methods of a nil one find nothing.
type above struct {
	to    Parts
	parts map[string]*part
	all   map[string]*remote // by enclosure of a part
}

type part struct {
	Part
	of         *facts.Part
	enclosures []string
	said       *facts.Told // what it was told last, nil while it is not to be told
	due        []Said      // and not told yet
	given      Inputs      // what it was told of these
	mark       Mark        // of the last Report
	heard      time.Time   // when that came, in site time
}

// remote is an enclosure of a part.
type remote struct {
	Machine
	in    *part
	reads facts.Reading // by its last Learnt, nil before one
	gone  bool
}

// Cut has the keeper be above the parts of a site. It is for before Run.
func (k *Keeper) Cut(parts *site.Parts, to Parts) {
	k.above = &above{to: to, parts: map[string]*part{}, all: map[string]*remote{}}
	for _, name := range parts.Names() {
		s := parts.Site(name)
		p := &part{Part: Part{State: Joining}, of: facts.PartOf(s)}
		for enclosure := range s.Enclosures {
			p.enclosures = append(p.enclosures, enclosure)
			k.above.all[enclosure] = &remote{Machine: Machine{Is: Enclosure{State: Absent}}, in: p}
		}
		slices.Sort(p.enclosures)
		k.above.parts[name] = p
	}
}

func (a *above) cut() bool { return a != nil }

func (a *above) of(enclosure string) *remote {
	if a == nil {
		return nil
	}
	return a.all[enclosure]
}

func (a *above) machines() map[string]*remote {
	if a == nil {
		return nil
	}
	return a.all
}

func (a *above) lead(scale float64) time.Duration {
	if a == nil {
		return 0
	}
	return time.Duration(float64(a.to.Lead()) * scale)
}

// leaves says whether an act takes a plug to another part. The part of the port that it leaves has the link and that of the port
// that it is to go to does not.
func (a *above) leaves(m *facts.Model, act facts.Act) bool {
	if a == nil || act.Link == nil || act.Link.To == nil {
		return false
	}
	to, _, _ := strings.Cut(*act.Link.To, "/")
	return a.partOf(to) != a.partOf(m.Ends(act.Link.Link)[1])
}

func (a *above) partOf(enclosure string) *part {
	if r := a.all[enclosure]; r != nil {
		return r.in
	}
	return nil
}

// show adds what is only known of a site with parts.
func (a *above) show(s *State) {
	if a == nil {
		return
	}
	s.Parts = map[string]Part{}
	for name, p := range a.parts {
		s.Parts[name] = p.Part
	}
}

// shown is an enclosure of a part as far as it is known. LastRead is when its part answered last, which has read it by then.
func (r *remote) shown() Enclosure {
	e := r.Is
	if r.in.State == Unknown {
		e.State = Unknown
	}
	if r.Is.State == Joined {
		e.LastRead = r.in.heard
	}
	return e
}

// knows says whether it is known how an enclosure is, if only that it has no node that answers. It requires k.mu.
func (k *Keeper) knows(enclosure string) bool {
	if r := k.above.of(enclosure); r != nil {
		return r.reads != nil || r.gone || r.in.State == Unknown
	}
	n := k.nodes[enclosure]
	return n == nil || n.known || n.lost
}

// sayFacts notes for each part what its facts have become, by an act or by what was read, which sayAt then says. It requires
// k.mu.
func (k *Keeper) sayFacts(by int) {
	if k.above == nil {
		return
	}
	whole := k.model.Save()
	for _, p := range k.above.parts {
		if p.said == nil {
			continue
		}
		if is := p.of.Of(k.model, whole, k.knows); !reflect.DeepEqual(is, *p.said) {
			p.said, p.due = &is, append(p.due, Said{by, is})
		}
	}
}

// sayAt says to each part what sayFacts noted, for an instant. It requires k.mu.
func (k *Keeper) sayAt(at time.Time) (told []<-chan struct{}) {
	if k.above == nil {
		return nil
	}
	for name, p := range k.above.parts {
		if len(p.due) > 0 {
			told = append(told, k.above.to.Say(name, Word{At: at, Facts: p.due}))
			p.due = nil
		}
	}
	return told
}

// sayInputs says to each part what of its inputs is new. It requires k.mu.
func (k *Keeper) sayInputs() {
	if k.above == nil {
		return
	}
	for name, p := range k.above.parts {
		if p.said == nil {
			continue
		}
		is, changed := k.inputsOf(p), Inputs{}
		for enclosure, all := range is {
			if had, given := p.given[enclosure]; !given || !slices.Equal(had, all) {
				changed[enclosure] = all
			}
		}
		for enclosure := range p.given {
			if _, stays := is[enclosure]; !stays {
				changed[enclosure] = nil
			}
		}
		if p.given = is; len(changed) > 0 {
			k.above.to.Say(name, Word{Inputs: changed})
		}
	}
}

// inputsOf is what comes to the machines of a part, as exactly as a node is told of it.
func (k *Keeper) inputsOf(p *part) Inputs {
	unit := math.Pow10(inputDigits)
	is := Inputs{}
	for _, enclosure := range p.enclosures {
		if all, given := k.inputs[enclosure]; given {
			all = slices.Clone(all)
			for i := range all {
				all[i].Value = math.Round(all[i].Value*unit) / unit
			}
			is[enclosure] = all
		}
	}
	return is
}

// Meet has say tell a part all that it is to go by, as one that begins or was not heard of for a while. What follows is said by
// Parts from then on, and nothing in between is left out. say is called under a lock of the keeper, and waits for nothing.
func (k *Keeper) Meet(name string, say func(Word)) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	p := k.above.parts[name]
	is := p.of.Of(k.model, k.model.Save(), k.knows)
	p.said, p.due, p.given = &is, nil, k.inputsOf(p)
	anew := &Anew{Runs: map[string]string{}}
	for _, enclosure := range p.enclosures {
		if seed := k.troubles.runs[enclosure]; seed != "" {
			anew.Runs[enclosure] = seed
		}
	}
	say(Word{Facts: []Said{{Facts: is}}, Anew: anew, Inputs: p.given})
}

// Mark is that of the last Report of a part.
func (k *Keeper) Mark(name string) Mark {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.above.parts[name].mark
}

// Hear takes what a part says. What happened there is told and followed in the order in which it did.
func (k *Keeper) Hear(name string, r Report) {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	p := k.above.parts[name]
	if p.State == Unknown {
		k.log.Append(events.Event{At: now, Kind: events.PartBack, Key: name})
	}
	p.Part, p.heard = Part{State: Joined}, now
	if p.mark.Run != "" && p.mark.Run != r.Next.Run {
		// The nodes that it started ended with it, and it reads any other anew.
		for _, enclosure := range p.enclosures {
			if k.above.all[enclosure].reads != nil {
				k.hearLearnt(Learnt{Enclosure: enclosure, Gone: true, At: now})
			}
		}
	}
	p.mark = r.Next
	evs := r.Events
	tell := func(n int) {
		k.log.Append(evs[:n]...)
		evs = evs[n:]
	}
	for _, l := range r.Learnt {
		n := slices.IndexFunc(evs, func(e events.Event) bool { return e.Seq > l.After })
		if n < 0 {
			n = len(evs)
		}
		tell(n)
		k.hearLearnt(l)
	}
	tell(len(evs))
	for enclosure, m := range r.Machines {
		r := k.above.all[enclosure]
		if r == nil {
			continue
		}
		if r.Machine = m; m.Is.Seed != "" {
			k.troubles.runs[enclosure] = m.Is.Seed
		}
	}
	if len(r.Machines) > 0 {
		k.recable()
		poke(k.dirt)
	}
}

// hearLearnt requires k.mu.
func (k *Keeper) hearLearnt(l Learnt) {
	r := k.above.all[l.Enclosure]
	if r == nil {
		return
	}
	when := instant{l.At, l.Within.Duration}
	first := !k.knows(l.Enclosure)
	switch {
	case l.Gone:
		r.gone = true
		k.drop(l.Enclosure, l.At)
	case l.Confirmed:
		k.settle(k.model.Confirm(l.Enclosure), when, 0)
	default:
		had := r.reads
		if r.reads, r.gone = l.Reads, false; r.reads == nil {
			r.reads = facts.Reading{}
		}
		k.learnt(l.Enclosure, had, r.reads, when)
	}
	if first { // a link from another part to it is judged from now on
		k.unsent = true
		poke(k.stir)
		for _, n := range k.nodes {
			poke(n.wake)
		}
	}
}

// Lose says that nothing is heard of a part any more, and why. What was known of it stands, as its machines go on.
func (k *Keeper) Lose(name, why string, err error) {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	p := k.above.parts[name]
	if p.said, p.due = nil, nil; p.State == Unknown && p.Why == why {
		return
	}
	if p.State != Unknown {
		p.Since = now
	}
	p.State, p.Why = Unknown, why
	k.unsent = true // those at the other ends of its links wait for it no longer
	poke(k.stir)
	k.log.Append(events.Event{At: now, Kind: events.PartUnknown, Key: name, Value: why, Error: err.Error()})
}
