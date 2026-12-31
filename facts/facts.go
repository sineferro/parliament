// SPDX-License-Identifier: BSD-3-Clause

// Package facts is what the enclosures of a site share, and what follows from it for each. It does no I/O.
package facts

import (
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/site"
)

// Want is what an enclosure's node should be made to hold, whole and never a difference.
type Want struct {
	AC         bool
	Feeds      map[string]bool   // whether each external feed of its hardware has power, nil where all go by AC
	Ports      map[string]Port   // each component that can end a link
	Conditions map[string]string // the health of each leak detector
	Perst      string            // what it is told of PERST, by the one that it sits in, "" for nothing
}

// Port is what a node is to hold of one of its ports.
type Port struct {
	Width int  // of the link, 0 for one that is down
	Out   bool // no cable leads from it to another
	Dark  bool // its cable has an end without power
}

// Reading is what parliament last read of an enclosure's node, by machine key: the text, for the keys that can be read.
type Reading map[string]string

// The states of a loop.
const (
	LoopOK       = "ok"
	LoopLost     = "lost"
	LoopIsolated = "isolated"
)

// The sizes of a leak.
const (
	LeakNone  = "none"
	LeakSmall = "small"
	LeakLarge = "large"
)

// What an enclosure does with PERST, the line by which it holds in reset what sits in it.
const (
	PerstAsserted = site.PerstAsserted
	PerstReleased = site.PerstReleased
	PerstUnknown  = "unknown" // it was never read
)

// MaxDelay is of a cable.
const MaxDelay = time.Hour

// Act changes one shared fact. Exactly one member is set.
type Act struct {
	Feed      *FeedAct      `json:"feed,omitempty" doc:"A feed is switched."`
	Bus       *BusAct       `json:"bus,omitempty" doc:"A bus is broken or mended."`
	Loop      *LoopAct      `json:"loop,omitempty" doc:"A loop changes its state."`
	Path      *PathAct      `json:"path,omitempty" doc:"The cables of a path are pulled or put back."`
	Link      *LinkAct      `json:"link,omitempty" doc:"Something about the cable of a link changes."`
	Plugged   *PluggedAct   `json:"plugged,omitempty" doc:"The end of a move of plugs, which cannot be taken back."`
	Leak      *LeakAct      `json:"leak,omitempty" doc:"A leak begins, changes or ends."`
	Enclosure *EnclosureAct `json:"enclosure,omitempty" doc:"An enclosure is pulled out or put back."`

	Plant bool `json:"plant,omitempty" doc:"Whether nobody asked for it, and the site's plant has a feed or a loop so."`
}

// Words is what somebody said how each feed and loop is to be.
type Words struct{ Feeds, Loops map[string]Word }

// Word is one of them: how often somebody said it, and whether they have it on and only the plant has it without power.
type Word struct {
	Asked   int
	ByPlant bool
}

// Powerless says of an act that switches on a feed or a loop whether that would have no power all the same, as the plant of a
// site has it: what comes before it is dark. It is asked as the act is done, whatever locks are held by then. Nil is for never.
type Powerless func(Act) bool

// FeedAct switches a feed.
type FeedAct struct {
	Feed string `json:"feed" doc:"The feed, by its name."`
	On   bool   `json:"on" doc:"Whether it is to give power."`
}

// BusAct breaks a bus, or mends it: a broken one is down whatever feeds it.
type BusAct struct {
	Bus    string `json:"bus" doc:"The bus, by its name."`
	Broken bool   `json:"broken" doc:"Whether it is to be broken: down, whatever feeds it."`
}

// LoopAct sets the state of a loop.
type LoopAct struct {
	Loop  string `json:"loop" doc:"The loop of coolant, by its name."`
	State string `json:"state" doc:"The state that it is to have."`
}

// PathAct pulls every cable of a path, or puts it back.
type PathAct struct {
	Path string `json:"path" doc:"The path of cables, by its name."`
	Out  bool   `json:"out" doc:"Whether its cables are to be pulled."`
}

// LinkAct changes one thing about the cable of a link, by the link's name. Exactly one of the others is set.
type LinkAct struct {
	Link string `json:"link" doc:"The link, by its name, which is its 'a' end."`
	// To moves the plug of the B end into another port. One that has a plug already gives it up: the two change places. The plugs
	// are out until a PluggedAct.
	To    *string            `json:"to,omitempty" doc:"The port for the plug of the 'b' end, as 'enclosure/component'."`
	Loss  *float64           `json:"loss,omitempty" doc:"The part of the frames to lose, each way." minimum:"0" maximum:"1"`
	Delay *duration.Duration `json:"delay,omitempty" doc:"How long a frame takes, each way: '1h' at most."`
}

// PluggedAct ends a move: the plugs that it took out are in their ports. No operator asks for it, as each move leads to its own.
type PluggedAct struct {
	Links []string `json:"links" doc:"The links whose plugs are in their ports again, by name."`
}

// LeakAct sets the leak at an enclosure, or at a place where no enclosure sees it.
type LeakAct struct {
	Place string `json:"place" doc:"An enclosure, or a place where no enclosure sees the leak."`
	Size  string `json:"size" doc:"The size of the leak."`
}

// EnclosureAct pulls an enclosure out of its position, or puts it back. One that is out has no AC, its links are
// down, and what sits in it is out too.
type EnclosureAct struct {
	Enclosure string `json:"enclosure" doc:"The enclosure, by its name."`
	Out       bool   `json:"out" doc:"Whether it is to be out of its position."`
}
