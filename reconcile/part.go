// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"time"

	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// A large site is cut into parts. Each has a keeper of its own (below.go), which follows its nodes as that of a whole site does,
// and the keeper of the site is above them all (above.go) and has the nodes of no part. All acts are its, and so are the one
// order of events and the model of all facts. It says to each part what the facts of that are, as a Word, and hears from it what
// its nodes were read to hold, and what happened to them, as a Report. Both work the same facts out of that.

// Word is what the keeper of a site says to that of a part. What it has of the facts is whole, so nothing hangs on what was said
// before. It goes as JSON.
type Word struct {
	Number uint64       `json:"number"`           // in their order, from 1 in each run of the part
	At     time.Time    `json:"at,omitzero"`      // the instant that the facts are for, zero for as soon as may be
	Facts  []Said       `json:"facts,omitempty"`  // one after another, all for that instant
	Line   *timing.Line `json:"line,omitempty"`   // how the time goes from now on
	Anew   *Anew        `json:"anew,omitempty"`   // in the first after somebody began, or lost the other
	Inputs Inputs       `json:"inputs,omitempty"` // of enclosures, in place of what each was given before
	Accept uint64       `json:"accept,omitempty"` // as Keeper.Accept, by the events of the part
	Over   *Over        `json:"over,omitempty"`   // ends a Hold
}

// Said is what the facts of a part are by an act, which has the number By, or 0.
type Said struct {
	By    int        `json:"by,omitempty"`
	Facts facts.Told `json:"facts"`
}

// Over ends the Holds up to a number, as Keeper.Release does with Half. One that comes late does nothing any more.
type Over struct {
	Hold uint64            `json:"hold"`
	Half map[string]string `json:"half,omitempty"`
}

// Anew says that the Inputs of a Word are all that there are.
type Anew struct {
	Site string            `json:"site"` // the run of the site
	Cut  string            `json:"cut"`  // the digest of what the site file has for the part
	Over Over              `json:"over"`
	Runs map[string]string `json:"runs"` // by enclosure, the seed of the last run of its node that the site knows of

	// What was accepted last, as Accept of a Word, which may have been lost with the part. It is of this run of the part.
	Accepted uint64 `json:"accepted,omitempty"`
	Of       string `json:"of,omitempty"`
}

// Inputs is what comes to machines from around them, by enclosure.
type Inputs map[string][]Input

// Mark is how far a Report goes, and where the next goes on.
type Mark struct {
	Run      string `json:"run"` // of the part's keeper, "" for none yet
	Events   uint64 `json:"events"`
	Learnt   uint64 `json:"learnt"`
	Machines uint64 `json:"machines"`
	Restore  uint64 `json:"restore,omitempty"` // the number of the last that the part did
	Up       bool   `json:"up"`                // every node was read as the part began, or did not answer
}

// Report is what the keeper of a part says of its nodes: all that is new since a Mark of the same run, and else all since it
// began.
type Report struct {
	Next     Mark               `json:"next"`
	More     bool               `json:"more,omitempty"`  // there is more by now
	Whole    bool               `json:"whole,omitempty"` // not all of it is kept, so Learnt has how each enclosure is
	Events   []events.Event     `json:"events,omitempty"`
	Learnt   []Learnt           `json:"learnt,omitempty"`
	Machines map[string]Machine `json:"machines,omitempty"` // those that are another than before, as they are now
	Told     uint64             `json:"told"`               // the nodes were told of every Word up to this number
	Lead     duration.Duration  `json:"lead"`               // the lead of its acts, by the base clock
	Site     string             `json:"site"`               // the run of the site that the part goes by
	Clock    time.Time          `json:"clock"`              // what the computer's clock says as this is given
	Held     duration.Duration  `json:"held"`               // how long the part had the question by then
}

// Learnt is what the facts of a site go by: what an enclosure was read to hold, or that its node is gone, or that what was read
// of it last is of after its AC fell. After is the last event that was told before it.
type Learnt struct {
	After     uint64            `json:"after"`
	Enclosure string            `json:"enclosure"`
	Reads     facts.Reading     `json:"reads,omitempty"`
	Gone      bool              `json:"gone,omitempty"`
	Confirmed bool              `json:"confirmed,omitempty"`
	At        time.Time         `json:"at"`
	Within    duration.Duration `json:"within,omitzero"`
}

// Machine is an enclosure of a part beside what the facts go by.
type Machine struct {
	Is       Enclosure     `json:"is"`   // but for LastRead and Powered
	Edge     facts.Reading `json:"edge"` // Edge's Read, nil for none
	Hardware int           `json:"hardware,omitempty"`
}

// Part is how a part of the site is.
type Part struct {
	State string    `json:"state" doc:"Whether it has answered yet, and still does."`
	Why   string    `json:"why,omitempty" doc:"Why nothing is heard of it."`
	Since time.Time `json:"since,omitzero" doc:"Since when that is so, in site time."`

	ClockOff duration.Duration `json:"clockOff,omitzero" doc:"How far the clock of its computer is ahead of the site's, or behind it with a minus. Left out while the two agree as far as they have to."` //nolint:lll // a tag is one line
}
