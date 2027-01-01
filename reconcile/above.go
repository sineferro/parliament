// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"context"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// Parts is the parts of a site, for the keeper that is above them.
type Parts interface {
	// Say has a part hear a word after all that it was told before, and gives what is closed once the nodes there were told, or
	// nothing is heard of the part. It is called under a lock of the keeper, and waits for nothing.
	Say(part string, w Word) <-chan struct{}
	// Stand has a part do StandFor once it has heard all that was said to it. A part that is lost gives an error.
	Stand(ctx context.Context, part string, s Stand) (Stood, error)
	// Lead is how far ahead of its instant a word has to be said for every node to be in time, by the base clock.
	Lead() time.Duration
	// Node is that of an enclosure of a part, as the part reaches it.
	Node(part, enclosure string) nodeapi.Node
	// Know has a part do KnowFor.
	Know(ctx context.Context, part string, o Operator) (Known, error)
	// Give has a part do GiveFor. An error is a part that did not answer, and yet it may have been done.
	Give(ctx context.Context, part string, g Given) (GivenOutcome, error)
}

// above is what the keeper of a site knows of its parts. Keeper.mu guards it. The methods of a nil one find nothing.
type above struct {
	to    Parts
	parts map[string]*part
	all   map[string]*remote // by enclosure of a part
	hold  uint64             // the number of the last
	begun bool               // the site's own nodes were added, and it has no others
}

type part struct {
	Part
	name       string
	of         *facts.Part
	cut        string // Anew's
	enclosures []string
	said       *facts.Told // what it was told last, nil while it is not to be told
	due        []Said      // and not told yet
	given      Inputs      // what it was told of these
	mark       Mark        // of the last Report
	restore    uint64      // the number of the last that it was asked for
	deaf       bool        // to what it says of its machines from before that, which the site is no more
	heard      time.Time   // when that came, in site time
	err        error       // of its Why
	doubts     []doubt     // that were told of its nodes and not accepted, in their order
	accepted   uint64      // the number there of the last that was
}

// doubt is an event of a part, and what number that has here and there.
type doubt struct {
	here, there          uint64
	kind, enclosure, key string
}

// accept is Keeper.Accept for the nodes of parts. What is accepted is not shown any more before the part says so.
func (a *above) accept(since uint64) {
	if a == nil {
		return
	}
	for name, p := range a.parts {
		n := 0
		for ; n < len(p.doubts) && p.doubts[n].here <= since; n++ {
			d := p.doubts[n]
			r := a.all[d.enclosure]
			if d.kind == events.NewRun {
				r.Is.NewRun = false
			} else {
				r.Is.Failed = slices.DeleteFunc(slices.Clone(r.Is.Failed), func(key string) bool { return key == d.key })
			}
		}
		if n > 0 {
			p.accepted = p.doubts[n-1].there // for Meet, as the part may be away
			a.to.Say(name, Word{Accept: p.accepted})
			p.doubts = p.doubts[n:]
		}
	}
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
		p := &part{Part: Part{State: Joining}, name: name, of: facts.PartOf(s), cut: s.Digest(), err: nodeapi.ErrNoAnswer}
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

// NodeOf is the node of an enclosure that is to be asked, wherever it is, nil where it does not answer.
func (k *Keeper) NodeOf(enclosure string) nodeapi.Node {
	return k.joinedOf([]string{enclosure})[enclosure]
}

// knows says whether it is known how an enclosure is, if only that it has no node that answers. It requires k.mu.
func (k *Keeper) knows(enclosure string) bool {
	if r := k.above.of(enclosure); r != nil {
		return r.reads != nil || r.gone || r.in.State == Unknown
	}
	n := k.nodes[enclosure]
	return n == nil && k.above.begun || n != nil && (n.known || n.lost)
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
	anew := &Anew{Site: k.log.Run(), Cut: p.cut, Over: Over{k.above.hold, k.half}, Runs: map[string]string{}}
	if p.accepted > 0 {
		anew.Accepted, anew.Of = p.accepted, p.mark.Run
	}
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
	p.Part, p.heard = Part{State: Joined, ClockOff: p.ClockOff}, now
	if p.mark.Run != "" && p.mark.Run != r.Next.Run {
		p.deaf, p.doubts, p.accepted = false, nil, 0 // which that had
		// The nodes that it started ended with it, and it reads any other anew.
		for _, enclosure := range p.enclosures {
			if k.above.all[enclosure].reads != nil {
				k.hearLearnt(Learnt{Enclosure: enclosure, Gone: true, At: now})
			}
		}
	}
	p.mark = r.Next
	if p.deaf && r.Next.Restore != p.restore {
		r.Learnt, r.Machines = nil, nil // the next one from after it has all anew
	}
	evs := r.Events
	tell := func(n int) {
		for _, e := range evs[:n] {
			there, here := e.Seq, k.log.Append(e)
			if k.above.all[e.Enclosure] != nil && (e.Kind == events.NewRun || e.Kind == events.NodeFailed) {
				p.doubts = append(p.doubts, doubt{here, there, e.Kind, e.Enclosure, e.Key})
			}
		}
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
	if r.Whole {
		k.hearDoubts(p, r, now)
	}
	if len(r.Machines) > 0 {
		k.recable()
		poke(k.dirt)
	}
}

// hearDoubts tells of what went wrong in the nodes of a part, and nobody accepted, before the site heard it, which then has no
// event of that. It requires k.mu.
func (k *Keeper) hearDoubts(p *part, r Report, now time.Time) {
	for _, name := range slices.Sorted(maps.Keys(r.Machines)) {
		tell := func(kind, key string) {
			had := func(d doubt) bool { return d.kind == kind && d.enclosure == name && d.key == key }
			if slices.ContainsFunc(p.doubts, had) {
				return
			}
			here := k.log.Append(events.Event{At: now, Kind: kind, Enclosure: name, Key: key})
			p.doubts = append(p.doubts, doubt{here, r.Next.Events, kind, name, key})
		}
		is := r.Machines[name].Is
		if is.NewRun {
			tell(events.NewRun, "")
		}
		for _, what := range is.Failed {
			tell(events.NodeFailed, what)
		}
	}
}

// ClockOff notes how far the clock of a part's computer is ahead of this one's, 0 for as near as it has to be, and tells of it as
// that begins and ends.
func (k *Keeper) ClockOff(name string, by time.Duration) {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	p := k.above.parts[name]
	was := p.ClockOff.Duration
	p.ClockOff = duration.Of(by.Round(time.Millisecond))
	if (was == 0) != (by == 0) {
		e := events.Event{At: now, Kind: events.PartClock, Key: name, Value: "off"}
		if by != 0 {
			e.Value = p.ClockOff.String()
		}
		k.log.Append(e)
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

// Lose says that nothing is heard of a part any more, and why. What was known of it stands, as its machines go on. One that was
// not heard yet is waited for, until Miss.
func (k *Keeper) Lose(name, why string, err error) {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	p := k.above.parts[name]
	if p.said, p.due = nil, nil; p.State == Unknown && p.Why == why {
		return
	}
	if p.Since.IsZero() {
		p.Since = now
	}
	p.Why, p.err = why, err
	if p.State != Joining {
		k.lost(p, now)
	}
}

// Miss has the site go on without a part that was not heard yet.
func (k *Keeper) Miss(name string) {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if p := k.above.parts[name]; p.State == Joining {
		p.Why = cmp.Or(p.Why, NoAnswer)
		k.lost(p, now)
	}
}

// lost requires k.mu.
func (k *Keeper) lost(p *part, now time.Time) {
	p.State = Unknown
	k.unsent = true // those at the other ends of its links wait for it no longer
	poke(k.stir)
	k.log.Append(events.Event{At: now, Kind: events.PartUnknown, Key: p.name, Value: p.Why, Error: p.err.Error()})
}
