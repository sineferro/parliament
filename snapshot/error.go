// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"cmp"
	"errors"
	"maps"
	"slices"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/reconcile"
)

// Error is why there is no snapshot or no restore, in fixed words. Enclosures has a word for each that is a cause: the state that
// its node is in, as a reconcile.Enclosure has it, the word that the node gave for a refusal, or one of those below.
type Error struct {
	Reason     string
	Enclosures map[string]string
	Note       string // what helps a person to find the cause, "" for nothing
}

// The Reason of an Error. An error says it by the texts below.
const (
	NotJoined      = "not-joined"
	NoSnapshot     = "no-snapshot"
	ScaleRefused   = "scale-refused"
	ActScheduled   = "act-scheduled"
	HalfRestored   = "half-restored"
	SiteStands     = "site-stands"
	NetworkUnknown = "network-unknown"
	PlantUnknown   = "plant-unknown"
	NetworkDown    = reconcile.NetworkDown
	NotRestored    = "not-restored"
	NotSnapshot    = "not-snapshot"
	OtherVersion   = "other-version"
	OtherSite      = "other-site"
	OtherName      = "other-name" // whose nodes have other identities
	OtherAccounts  = "other-accounts"
	OtherRoost     = "other-roost"
	OtherNetworks  = "other-networks"
	OtherPlant     = "other-plant"

	// The networks alone are not what they were.
	NetworksNotRestored = "networks-not-restored"
)

// What is wrong with the site or its nodes.
var ofSite = map[string]string{
	NotJoined:           "a node does not answer, is not there, or has yet to be read",
	NoSnapshot:          "a node, or what runs the networks or the plant, gives no snapshot",
	ScaleRefused:        "a node does not take the scale, so the site cannot stand, or go on",
	ActScheduled:        "a node's schedule holds an act that somebody else put there",
	HalfRestored:        "the restore did not reach every node",
	SiteStands:          "the site is as the snapshot, and stands, as a node does not take its scale",
	NetworkUnknown:      "what runs the networks does not answer",
	PlantUnknown:        "the updraft that works the plant out does not answer",
	NetworkDown:         "a network is down, and the snapshot has faults of it",
	NetworksNotRestored: "the site is as the snapshot and goes on, but for its networks, which did not become that in time",
	NotRestored:         "a node did not stand still, or refuses its part, and nothing changed",
}

// What is wrong with the file, or makes it one of something else.
var ofFile = map[string]string{
	NotSnapshot:   "it is broken, or is no snapshot of a site",
	OtherVersion:  "it is a snapshot of another version of the format",
	OtherSite:     "it is a snapshot of a site whose file says something else",
	OtherName:     "it is a snapshot of a site of another name",
	OtherAccounts: "it is a snapshot of nodes that were started with other accounts",
	OtherRoost:    "it is a snapshot of nodes that served from another roost",
	OtherNetworks: "it is a snapshot of a site with other networks inside, or they do not take what it has of them",
	OtherPlant:    "it is a snapshot of a site with another plant, or with none",
}

// cause is what is wrong with one enclosure.
type cause string

func (c cause) Error() string { return string(c) }

const (
	errNoAnswer = cause("no-answer")
	errRefused  = cause("refused") // without a word
	errPending  = cause("pending")
	errMoved    = cause("moved") // it is another run, or its clock moved on after each restore
	errLate     = cause("late")  // it took it after the instant
	errOther    = cause("other")
	errTooBig   = cause("too-big")
	errToken    = cause(reconcile.TokenRefused)
)

// OfFile says whether the file is the reason, and not the site or its nodes.
func (e *Error) OfFile() bool { return ofFile[e.Reason] != "" }

// late says whether nothing is wrong but that nodes took their snapshots after the instant.
func (e *Error) late() bool {
	for _, word := range e.Enclosures {
		if word != string(errLate) {
			return false
		}
	}
	return e.Reason == NoSnapshot
}

func (e *Error) Error() string {
	text := cmp.Or(ofFile[e.Reason], ofSite[e.Reason])
	sep := ": "
	for _, name := range slices.Sorted(maps.Keys(e.Enclosures)) {
		text += sep + name
		if word := e.Enclosures[name]; word != string(errOther) { // which is what the text says
			text += " (" + word + ")"
		}
		sep = ", "
	}
	if e.Note != "" {
		text += ": " + e.Note
	}
	return text
}

func word(err error) string {
	var own cause
	var no *nodeapi.Refusal
	switch {
	case errors.As(err, &own):
		return string(own)
	case errors.As(err, &no):
		return cmp.Or(no.Reason, string(errRefused))
	case errors.Is(err, nodeapi.ErrTooBig):
		return string(errTooBig)
	case errors.Is(err, nodeapi.ErrToken):
		return string(errToken)
	}
	return string(errNoAnswer)
}
