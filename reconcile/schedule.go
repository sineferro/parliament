// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/each"
	"github.com/sineferro/parliament/nodeapi"
)

// Waiting is an act for an instant of site time that has not come, on a fact, on nodes or on a network. ID is 0 for one that was
// for no instant.
type Waiting struct {
	ID  int       `json:"id"`
	At  time.Time `json:"at"`
	Act facts.Act `json:"act,omitzero"`

	Operator *Operator `json:"operator,omitempty"`
	Network  *FaultAct `json:"network,omitempty"`
}

// Entry is a Waiting as a driver has it, by the act's name in the site's own operator API and the body that it takes there.
type Entry struct {
	ID   int       `json:"id" doc:"The number to take it back by."`
	Act  string    `json:"act" doc:"The name of the act."`
	Body any       `json:"body" doc:"The body of the act."`
	Due  time.Time `json:"due" doc:"The instant that it is for, in site time."`
}

// OperatorBody is an Operator as an Entry has it, whose Act has the name of the nodes' act.
type OperatorBody struct {
	Enclosures []string        `json:"enclosures"`
	Body       json.RawMessage `json:"body"`
}

// Entry is false for the end of a move of plugs, which nobody asked for by itself.
func (w Waiting) Entry() (e Entry, is bool) {
	e = Entry{ID: w.ID, Due: w.At}
	switch a := w.Act; {
	case w.Operator != nil:
		e.Act, e.Body = "operator-"+w.Operator.Act, OperatorBody{w.Operator.Enclosures, w.Operator.Body}
	case w.Network != nil:
		e.Act, e.Body = "networks-fault", w.Network
	case a.Feed != nil:
		e.Act, e.Body = "facts-feed", a.Feed
	case a.Bus != nil:
		e.Act, e.Body = "facts-bus", a.Bus
	case a.Loop != nil:
		e.Act, e.Body = "facts-loop", a.Loop
	case a.Path != nil:
		e.Act, e.Body = "facts-path", a.Path
	case a.Link != nil:
		e.Act, e.Body = "facts-link", a.Link
	case a.Leak != nil:
		e.Act, e.Body = "facts-leak", a.Leak
	case a.Enclosure != nil:
		e.Act, e.Body = "facts-enclosure", a.Enclosure
	default:
		return Entry{}, false
	}
	return e, true
}

// Schedule is what is under way and then what waits, in the order in which it is done, and the time. An act that is not there any
// more is over, and the log has what became of it.
func (k *Keeper) Schedule() (now time.Time, all []Entry) {
	k.mu.Lock()
	defer k.mu.Unlock()
	all = []Entry{}
	for _, w := range slices.Concat(k.begun, k.waiting.acts) {
		if e, is := w.Entry(); is {
			all = append(all, e)
		}
	}
	return k.timing.Now(), all
}

// number is that of the next act for an instant. It requires k.mu.
func (k *Keeper) number() int {
	k.lastID++
	return k.lastID
}

// wait has an act done at its instant, and gives it its number. It requires k.mu.
func (k *Keeper) wait(w Waiting) Waiting {
	w.ID = k.number()
	k.waiting.add(w)
	return w
}

// Cancel takes back an act that waits and is not under way, but for the end of a move.
func (k *Keeper) Cancel(id int) error {
	defer k.store(false)
	k.mu.Lock()
	defer k.mu.Unlock()
	switch {
	case k.waiting.drop(func(w Waiting) bool { return w.ID == id }):
		return nil
	case id > 0 && id <= k.lastID:
		return ErrOver
	}
	return ErrNoAct
}

// Clear takes back every act that waits, as Cancel does.
func (k *Keeper) Clear() {
	defer k.store(false)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.waiting.drop(func(Waiting) bool { return true })
}

// known asks the nodes for an act of theirs: whether one answers it with more than that it was done, and which say that they
// have no such act. What a node that cannot say makes of it shows as it is given it.
func (k *Keeper) known(ctx context.Context, o Operator) (answers bool, lack []string) {
	type said struct{ answers, unknown bool }
	nodes := k.joinedOf(o.Enclosures)
	all := each.In(nodes, len(nodes), func(_ string, n nodeapi.Node) said {
		is, err := nodeapi.Ask(ctx, k.base, k.limit(), func(ctx context.Context) (bool, error) { return n.Answers(ctx, o.Act) })
		return said{err == nil && is, errors.Is(err, nodeapi.ErrNoAct)}
	})
	for _, name := range slices.Sorted(maps.Keys(all)) {
		if answers = answers || all[name].answers; all[name].unknown {
			lack = append(lack, name)
		}
	}
	return answers, lack
}
