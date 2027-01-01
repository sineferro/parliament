// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// reasonTexts is what each reason of a refusal says to a client. Those that a call says more of have it in its means.
var reasonTexts = map[string]string{
	"bad-body": "The call is not as it is to be: " +
		"a member is missing, unknown or of another type, or a value is out of its range " +
		"or no word, instant or length of time that the call knows.",
	"past":     "The instant has passed.",
	"invalid":  "The site has nothing of that name.",
	"conflict": "The port has the plug of a link's first end, which never moves.",
	unknownPort: "The flightpath beside the site does not have the switch or host of the port in `to`, as none of its cables " +
		"is for that. Networks in parliament's process have it.",
	"stopping":    "The site is being stopped.",
	driven.Driven: "This is a part of a site, which the parliament above it drives. Ask that.",
	otherPart:     "The port is of another part of the site than the plug.",
	noFeed: "The kind of the enclosure, or of one that sits in it, names no `feed`, so its node cannot be told that its AC is " +
		"gone, and would keep it. Name it in the site file, or start parliament with `--roost`, which has it.",

	operator.ReadOnly: "The token may only read, and this call is not for such a one. Its body was not read.",
	reconcile.NoReadToken: "There is no token of the node's that may only read, and it was not asked: the file of the attached " +
		"nodes' tokens names none.",
	reconcile.ReadTokenRefused: "The node does not take its token that may only read, as one that has ended.",

	"no-entry":    "This run has given no act that number.",
	"not-pending": "The act is under way, was done or was taken back, or is the end of a move of plugs, which cannot be.",

	"other-run":   "The status that is accepted is of an earlier run.",
	"not-exited":  "The enclosure's node does not answer, and parliament may not end it: it was attached, or refuses the token.",
	"not-started": "The enclosure's node did not come up. `cause` has the word for it.",
	"not-ended":   "What the network ran has not ended yet. Ask again.",

	reconcile.PartUnknown: "Nothing is heard of the part of the site that the enclosure is in.",

	"no-act":    "The tyto of the nodes of `enclosures` has no such act, and no node was told of it.",
	"no-answer": "The node did not answer.",

	reconcile.NetworkDown: "The network is not up.",
	noLimit:               "No cable of the network has a limit.",
	reconcile.NoFault:     "The network has no fault of the kind.",
	reconcile.NoManager:   "The network's subnet manager does not run.",
	reconcile.NoPartition: "The network has no partition of the P_Key in `of`.",
	reconcile.NoSwitch:    "The network has no switch of the name in `of` that has power.",
	reconcile.NoAPI:       "The network serves no API, or its enclosure has no power.",

	"exists":      "There is a file of that name.",
	"not-written": "The file cannot be written, as on a disk that is full. None is there.",
	"no-file":     "There is no file of that path that parliament can read.",

	snapshot.NotJoined: "A node does not answer, or an enclosure has none that the snapshot has one for.",
	snapshot.NoSnapshot: "A node gives no snapshot, or one over 16 MiB, which is `too-big`, or was too late for the instant " +
		"each time, which is `late`, or ended meanwhile, which is `no-answer` or `not-taken`.",
	snapshot.ScaleRefused: "The nodes of `enclosures` take no other scale or cannot stand still, as one that runs a virtual " +
		"machine or an emulated BMC.",
	snapshot.ActScheduled: "Somebody put an act into a node's schedule, which no snapshot has: `pending`.",
	snapshot.SiteStands: "The site is the snapshot's and is whole, but stands at scale 0, as nodes did not take the scale " +
		"that it had. It goes on by a scale, or by another restore.",
	snapshot.NetworksNotRestored: "The site is the snapshot's and goes on, but its networks did not become that, as what runs " +
		"them failed or hung. They may be so in part, or later. Restore once more when they are up.",
	snapshot.HalfRestored: "A restore did not reach every node. Until another does, the site takes no act, scale or " +
		"snapshot.",
	snapshot.NotRestored: "A node did not stand still, or refuses its part for the reason there, and no node was changed. " +
		"`detail` may have the versions of tyto.",
	snapshot.NotSnapshot:   "The file is broken, or is no snapshot of a site.",
	snapshot.OtherVersion:  "The file is of another version of the format.",
	snapshot.OtherSite:     "The snapshot is of a site with another file.",
	snapshot.OtherName:     "The snapshot is of a site with another name.",
	snapshot.OtherAccounts: "The snapshot is of a site with other accounts.",
	snapshot.OtherRoost:    "The snapshot is of a site with another roost.",
	snapshot.OtherPlant:    "The snapshot is of a site with another plant, or with none, or this one has none.",
	noPlant:                "The site file names no plant.",
	restoring:              "The site is to become a snapshot, which has the plant as it was then. Ask again once it is that.",
	nodeSaysThat:           "The node of the enclosure says what it draws and gives off. Act on the node, or pull the enclosure.",
	siteSaysThat: "The site says whether a bus is up or an enclosure has power, and the plant follows. " +
		"`detail` names the call.",
	snapshot.OtherNetworks:  "The snapshot has a network that does not run, or that does not take its state.",
	snapshot.PlantUnknown:   "The updraft beside the site, which works the plant out, does not answer.",
	snapshot.NetworkUnknown: "The flightpath beside the site, which runs the networks, does not answer.",
}
