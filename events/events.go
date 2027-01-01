// SPDX-License-Identifier: BSD-3-Clause

// Package events is the one list of what happened in a site, numbered as parliament learnt of it.
package events

import (
	"time"

	"github.com/sineferro/libhootl/clock/duration"
)

// Event is one thing that happened. At is site time, which may be off by Within to either side, which the Log rounds up.
type Event struct {
	Seq       uint64            `json:"seq" doc:"Its number in the run."`
	At        time.Time         `json:"at" doc:"When it happened, in site time."`
	Within    duration.Duration `json:"within" doc:"How far 'at' may be off, to either side."`
	Kind      string            `json:"kind" doc:"What happened."`
	Enclosure string            `json:"enclosure,omitempty" doc:"The enclosure that it is of, unless it is of the whole site."`
	Source    Source            `json:"source,omitzero" doc:"Where the node has it, for a change that a node told of."`
	Key       string            `json:"key,omitempty" doc:"A machine's key, a shared fact as 'feed/whip-1', or as the kind says."`
	Value     string            `json:"value,omitempty" doc:"What that has become, or what the kind says. Left out for a token that may only read where it may be a secret."` //nolint:lll // a tag is one line
	// How the cable of a link is not in order, where the key is a link's: the port that its plug is in or on its way to, the part
	// of the frames that is lost each way, and how long they take each way.
	To    string            `json:"to,omitzero" doc:"Of a link: the port that its plug is in, or is on its way to, if not 'b'."`
	Loss  float64           `json:"loss,omitzero" doc:"Of a link: the part of the frames that is lost, each way."`
	Delay duration.Duration `json:"delay,omitzero" doc:"Of a link: how long a frame takes, each way."`

	Error string `json:"error,omitempty" doc:"What went wrong, for people. It is no fixed text. Left out for a token that may only read."` //nolint:lll // a tag is one line
	ActID int    `json:"actId,omitzero" doc:"The number of the act that made it, where that had to wait."`
}

// Source is where a node numbered the change: the run of the node, the machine's life in it, and the number in that.
type Source struct {
	Incarnation int    `json:"incarnation" doc:"Which start of the enclosure's node by parliament it was."`
	Life        int    `json:"life" doc:"The machine's life in the run of the node."`
	Seq         uint64 `json:"seq" doc:"The number that the node gave the change."`
}

// The kinds of an Event. Kinds says what each is.
const (
	Fact         = "fact"
	Change       = "change"
	Reasserted   = "reasserted"
	Late         = "late"
	Missed       = "missed"
	Refused      = "refused"
	Gap          = "gap"
	Lost         = "lost"
	Back         = "back"
	ForeignScale = "foreign-scale"
	Contested    = "contested"
	Operator     = "operator"
	Restored     = "restored"

	Resumed      = "resumed"
	CutShort     = "cut-short"
	HalfRestored = "half-restored"
	Dropped      = "dropped"
	NewRun       = "new-run"
	NodeFailed   = "node-failed"
	Accepted     = "accepted"

	Network        = "network"
	NetworkFailed  = "network-failed"
	NetworkTrouble = "network-trouble"
	NetworkFault   = "network-fault"
	NetworkRefused = "network-refused"
	NetworkUnknown = "network-unknown"

	Plant        = "plant"
	PlantAct     = "plant-act"
	PlantLate    = "plant-late"
	PlantStands  = "plant-stands"
	PlantUnknown = "plant-unknown"

	PartUnknown = "part-unknown"
	PartBack    = "part-back"
	PartClock   = "part-clock"
)

// Kinds is every kind of an Event, and what it says to a reader of the operator API.
var Kinds = map[string]string{
	Fact: "A shared fact changed.",
	Change: "A key of a node's machine changed that the site goes by: one that its kind in the site file names in `powered`, " +
		"`load`, `delivers` or `share`, or that of its feed, of a port with a link, of a leak detector or of the serial " +
		"number of a card in a server, at both. No other key gives one. The read `machine-changes` of `operator` has all keys.",
	Reasserted:   "A node was not as it should be, and was told again.",
	Late:         "A node did a shared act after its instant. The value is how much after, as `120ms`.",
	Missed:       "A node gave no answer to a shared act or to a change of the scale.",
	Refused:      "A node refused or failed a shared act or the scale.",
	Gap:          "Changes of a node were lost.",
	Lost:         "A node stopped answering. The value is `exited` where it ended, or `token-refused` for its token.",
	Back:         "A node answers again. The value is `new-run` or `new-life` where it began one.",
	ForeignScale: "Somebody else changed the scale of a node.",
	Contested: "A key of a node was put right 10 times within 10 s of real time, as where another parliament has the node too. " +
		"It is told once in a run of the node, and what is put right again in that node is from then on at most once a second.",
	Operator: "A node was given an act of its own API, whose operation id is the key. The value is why not, or empty.",
	Restored: "The site became a snapshot. The value is the doubts of that, with a space between two.",

	Resumed:      "The site goes on from what an earlier run kept. The value is as that of `restored`.",
	CutShort:     "That earlier run was killed, or ended before it knew what the nodes made of an act.",
	HalfRestored: "That earlier run ended with the site half restored.",
	Dropped:      "An act that waited in that earlier run will not be done. The value has it as JSON, as the schedule had it.",
	NewRun:       "A node began a new run that nobody asked for, so what tools had done to it is lost.",
	NodeFailed: "Something went wrong in a node that nobody asked for. The key is the member of tyto's validity that has it, " +
		"and the value how many, or the key is `new-life`. The value is empty for what a part of the site had before this run.",
	Network: "A network that runs inside is in another phase, which is the value. The key is its name.",
	NetworkFailed: "A network that runs inside failed, or for another reason than before. The key is its name, the value why, " +
		"in the words of `reason` in the status, and `error` has it for people.",
	NetworkTrouble: "Something went wrong by itself in a network that is up, and is tried again: `on`, or `off` once it is " +
		"over. The key is its name, and `error` has it for people.",
	NetworkFault: "A fault of a network that runs inside is there, which is `on`, or gone, which is `off`. The key is the " +
		"network's name and the kind of the fault, and what it is of, as `lan/switch-stop/leaf-1`.",
	NetworkRefused: "A later act on a network came to nothing, or a restore did not make or mend a fault. The key is as that " +
		"of `network-fault`, and the value why.",
	NetworkUnknown: "Nothing is heard of the networks, as the flightpath beside the site is gone or does not go by it. The " +
		"value is why, in the words of `reason` in the status, or `half-restored` where they did not become those of a " +
		"snapshot, and `error` has it for people.",
	Plant: "Something happened in the site's plant, as updraft works it out. The key says what, as `breaker/opened`, and the " +
		"value what it is of.",
	PlantAct: "Somebody did something to the plant. The key is what, as `airHandler/off`, and the value what it was done to " +
		"and the number that it took.",
	PlantLate: "The plant is worked out late, so its machines are told late of what comes to them. The value is how much time " +
		"had passed since its last step, or `off` once it is on time again.",
	PlantStands: "The plant could not be worked out, and stands still until it can. `error` has why for people.",
	PlantUnknown: "Nothing is heard of the plant, as the updraft beside the site is gone or does not go by it. The machines " +
		"keep what they were told last. The value is why, in the words of `unknown` of the plant, and `error` has it for people.",
	PartUnknown: "Nothing is heard of a part of the site that another program runs. Its machines go on, and what was " +
		"last heard of them stands. The key is its name, the value why, in the words of `why` of `parts` in the status, " +
		"and `error` has it for people.",
	PartBack: "A part of the site is heard of again, and was told what it missed. The key is its name.",
	PartClock: "The clock of the computer of a part of the site is too far off the site's for acts to be at their instants " +
		"there, or is no more. The key is the part's name, the value how far it is ahead, with a minus if behind, or `off`.",
	Accepted: "An operator took the site as it is. The value is the doubts that this ended.",
}
