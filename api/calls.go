// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/flightpath/operator"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

const (
	groupSite      = "Site"
	groupFacts     = "Shared facts"
	groupNodes     = "Acts of the nodes"
	groupNetworks  = "Networks"
	groupSchedule  = "Schedule"
	groupSnapshots = "Snapshots"
)

// groups are in the order in which a reader wants them.
var groups = []*huma.Tag{
	{Name: groupSite, Description: "What a site is, its time, its nodes and what happened."},
	{Name: groupFacts, Description: "What the enclosures of a site share: power, coolant, cables and their places."},
	{Name: groupNodes, Description: "What goes wrong inside a machine, as " +
		"[tyto's own operator API](../guides/operator.md#acts-of-the-nodes) has it."},
	{Name: groupNetworks, Description: "What goes wrong in a " +
		"[network that runs inside](../guides/operator.md#networks-inside), and not in a cable."},
	{Name: groupSchedule, Description: "The acts that are for later."},
	{Name: groupSnapshots, Description: "The [state of the whole site](../guides/operator.md#snapshots) at one instant, " +
		"in a file."},
}

type (
	ofRead struct {
		ID        string `path:"id" doc:"The operation id of the read in tyto's operator API."`
		Enclosure string `query:"enclosure" required:"true" doc:"The enclosure whose node is asked."`
		rest      url.Values
	}
	ofChanges struct {
		After uint64            `query:"after" doc:"The number of the last event that was read. Without it, 0."`
		Max   int               `query:"max" default:"1000" doc:"How many to give at most." minimum:"1" maximum:"10000"`
		Wait  operator.Duration `query:"wait" doc:"How long to wait for one if there is none: '1m' at most."`
	}
)

// Resolve keeps what the read of the node takes in its query.
func (o *ofRead) Resolve(c huma.Context) []error {
	u := c.URL()
	o.rest = u.Query()
	o.rest.Del("enclosure")
	return nil
}

// anAct is what an act on a shared fact is refused with. Its means are what a reason says of this call, where reasonTexts is not
// enough.
var anAct = refuses(map[int][]string{
	http.StatusBadRequest:         {"bad-body", "invalid"},
	http.StatusConflict:           {snapshot.HalfRestored},
	http.StatusServiceUnavailable: {"stopping"},
}, nil)

// aMove is what one that can move a plug is refused with.
var aMove = append(refuses(map[int][]string{http.StatusConflict: {"conflict"}}, nil), anAct...)

// maxOperated is the most of a body that hands an act on: what tyto takes of the numbers of a large machine.
const maxOperated = 1 << 20

const noFeed = "no-feed" // nothing could tell the node of its AC

const heldByAnother = "What an enclosure sits in holds that, and changes it by its own power, or a card holds it at what it " +
	"sits in, as each of its numbers, and changes it by the act on itself. `heldBy` has which holds it. No node was told."

const anActAnswers = "\n\nIt is done at once, and answered then. It is carried through although the client goes away. " +
	"`schedule/add` has it done at an instant."

func refuses(by map[int][]string, means map[string]string) (all []operator.Reason) {
	for status, words := range by {
		for _, word := range words {
			all = append(all, operator.Reason{Status: status, Word: word, Text: cmp.Or(means[word], reasonTexts[word])})
		}
	}
	return all
}

// call is one with who may make it. One that does not say Readers is the admin's alone.
type call struct {
	operator.Call
	Readers   bool   // it changes nothing, and what a reader is not to know is left out of its answer
	ReadersID string // the one id in its path for which that is so where Readers is false, "" for none
}

// calls is every call of the API. One is added here, and make reference writes it to its document.
func (s *server) calls() []call {
	return []call{
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/openapi.json", ID: "openapi", Group: groupSite, Summary: "This document",
			Text: "Gives the OpenAPI document of the API as this program has it.",
			Do:   operator.Reference(),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/status", ID: "status", Group: groupSite, Summary: "The whole site as it is",
			Text: "Gives the run and the number of its newest event, the site's time, the shared facts, the nodes and how " +
				"each differs from what it should be, the stand-ins, and whether the run is " +
				"[valid](../guides/operator.md#when-a-run-is-valid).\n\n" +
				"The nodes are told of an act ahead of its instant, by `lead`, so a fact may have changed here up to that " +
				"long before.",
			Do: operator.Gives(s.status),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/site", ID: "site", Group: groupSite, Summary: "What the site is made of",
			Text: "Gives [the structure of the site](../guides/operator.md#the-structure-of-the-site) by the names of its " +
				"file, with every range and repeat written out and the widths that the roost has, and beside it the shared " +
				"facts, as the status gives them. What nobody told is left out.\n\n" +
				"The facts and `seq` are of one moment, so whoever goes on from there with `changes` misses nothing. An act " +
				"changes the facts and never the structure: a plug that was moved is in `to` of its link in the facts. As in " +
				"the status, a fact may have changed here up to the `lead` before its instant.\n\n" +
				"Some facts change without an event: `drawn`, `unread` and `shares` of the feeds and buses, and `why` of a " +
				"link that stays down.",
			Do: operator.Gives(s.layout),
		}},
		{Readers: true, Call: operator.Call{
			Method: "POST", Path: graphqlPath, ID: "graphql", Group: groupSite, Summary: "Ask what hangs on what",
			Text: "Answers a question in [GraphQL](../guides/operator.md#questions-in-graphql) about the structure of the " +
				"site and the shared facts. [The schema](schema.graphql) has what can be asked. Nothing can be changed.\n\n" +
				"All of an answer is of one moment, whose number is in `extensions`, but for the BMCs, which are those of now. " +
				"As in the status, a fact may have changed here up to the `lead` before its instant. There is an answer to the " +
				"whole question or a refusal, which has `errors` as GraphQL has them beside its `reason`. Both are of the type " +
				"`application/graphql-response+json` for a client that accepts that and does not prefer `application/json`.",
			Example: `{"query": "{feed(name: \"whip-1\") {on powers {name}}}"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body", badQuestion, tooDeep, tooMuch},
				http.StatusNotFound:           {graphqlOff},
				http.StatusServiceUnavailable: {"stopping"},
			}, nil),
			Do: operator.Gives(s.graphql),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/clock", ID: "clock", Group: groupSite, Summary: "The site's time",
			Text: "Gives the site's time and its scale.",
			Do:   operator.Gives(func(context.Context, *struct{}) (Clock, error) { return s.clock(), nil }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/clock/scale", ID: "clock-scale", Group: groupSite, Summary: "Change the scale, or pause",
			Text: "Changes how fast the site's time goes, and answers once all nodes have the new scale.\n\n" +
				"An act that waits is done later than was asked where less than the lead is left until its instant.",
			Example: `{"scale": 0}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body"},
				http.StatusConflict:           {snapshot.ScaleRefused, snapshot.HalfRestored},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{
				"bad-body": "The scale is neither 0 nor 0.001 to 60.",
				snapshot.ScaleRefused: "The nodes of `enclosures` take no other scale, each for the reason there. " +
					"No node was changed.",
			}),
			Do: operator.Gives(s.setScale),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/controller/clocks", ID: "controller-clocks", Group: groupSite,
			Summary: "What the BMCs' clocks show",
			Text: "Reads the clock of each BMC, all enclosures at once, and gives how far it is ahead of the site's time. " +
				"See [the BMCs' clocks](../guides/operator.md#the-bmcs-clocks).",
			Do: operator.Gives(func(ctx context.Context, _ *struct{}) (clocks, error) { return s.clocks(ctx), nil }),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/enclosures", ID: "enclosures", Group: groupSite, Summary: "Where the BMCs are",
			Text: "Gives the inventory without its passwords, and whether the node of each enclosure has joined.",
			Do:   operator.Gives(func(context.Context, *struct{}) (enclosures, error) { return s.enclosures(), nil }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/enclosures/start", ID: "enclosures-start", Group: groupSite,
			Summary: "Start a node that ended",
			Text: "Starts a node that has ended or is `lost`, and answers once it is up and was read. It does nothing to one " +
				"that runs and answers. One that hangs is ended before. See " +
				"[a node that does not start](../guides/operator.md#a-node-that-does-not-start).",
			Example: `{"enclosure": "tray-1"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body", "invalid"},
				http.StatusConflict:           {"not-exited"},
				http.StatusBadGateway:         {"not-started"},
				http.StatusServiceUnavailable: {"stopping"},
			}, nil),
			Do: operator.Does(s.start),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/changes", ID: "changes", Group: groupSite, Summary: "What changed since",
			Text: "Gives the events after a number, oldest first. They are numbered from 1 in each run. The newest are kept, " +
				"[so many](../guides/operator.md#the-operator-api) as the site file asks for.",
			Refuses: refuses(map[int][]string{http.StatusBadRequest: {"bad-body"}}, map[string]string{
				"bad-body": "The query has a name that is not known, or a value out of its bounds.",
			}),
			Do: operator.Gives(s.changes),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/accept", ID: "accept", Group: groupSite, Summary: "Take the site as it is",
			Text: "[Accepts](../guides/operator.md#accepting-a-run) what a status had in `why`, as far as that holds until it " +
				"is accepted, and gives whether the run is valid now.",
			Example: `{"run": "RUN", "seq": 42}`,
			Refuses: refuses(map[int][]string{http.StatusBadRequest: {"bad-body"}, http.StatusConflict: {"other-run"}}, nil),
			Do:      operator.Gives(s.accept),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/feed", ID: "facts-feed", Group: groupFacts, Summary: "Switch a feed",
			Text:    "Switches the power of a feed on or off." + anActAnswers,
			Example: `{"feed": "whip-1", "on": false}`, Refuses: anAct,
			Do: fact(s, func(b *facts.FeedAct) facts.Act { return facts.Act{Feed: b} }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/bus", ID: "facts-bus", Group: groupFacts, Summary: "Break a bus, or mend it",
			Text:    "Breaks a bus, which is down then whatever feeds it, or mends it." + anActAnswers,
			Example: `{"bus": "busbar", "broken": true}`, Refuses: anAct,
			Do: fact(s, func(b *facts.BusAct) facts.Act { return facts.Act{Bus: b} }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/loop", ID: "facts-loop", Group: groupFacts, Summary: "Change a loop of coolant",
			Text:    "Sets the state of a loop of coolant." + anActAnswers,
			Example: `{"loop": "loop-1", "state": "lost"}`, Refuses: anAct,
			Do: fact(s, func(b *facts.LoopAct) facts.Act { return facts.Act{Loop: b} }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/path", ID: "facts-path", Group: groupFacts, Summary: "Pull the cables of a path",
			Text:    "Pulls every cable of a path, or puts them back." + anActAnswers,
			Example: `{"path": "cable-1", "out": true}`, Refuses: anAct,
			Do: fact(s, func(b *facts.PathAct) facts.Act { return facts.Act{Path: b} }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/link", ID: "facts-link", Group: groupFacts, Summary: "Move, slow or spoil a cable",
			Text: "Changes one thing about [the cable of a link](../guides/operator.md#the-cable-of-a-link): the port that its " +
				"plug is in, what it loses, or how long a frame takes. The body has exactly one of `to`, `loss` and `delay`; a " +
				"loss of 0 and a delay of `0s` end it." + anActAnswers,
			Example: `{"link": "node-1/host.cable.Eth0", "loss": 0.01}`, Refuses: aMove,
			Do: fact(s, func(b *facts.LinkAct) facts.Act { return facts.Act{Link: b} }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/leak", ID: "facts-leak", Group: groupFacts, Summary: "Begin a leak, or end it",
			Text:    "Sets the size of the leak at an enclosure or a place." + anActAnswers,
			Example: `{"place": "tray-1", "size": "small"}`, Refuses: anAct,
			Do: fact(s, func(b *facts.LeakAct) facts.Act { return facts.Act{Leak: b} }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/facts/enclosure", ID: "facts-enclosure", Group: groupFacts,
			Summary: "Pull an enclosure out, or put it back",
			Text: "Pulls an enclosure out of its position, where it has no AC and its links are down, or puts it " +
				"back." + anActAnswers,
			Example: `{"enclosure": "tray-1", "out": true}`,
			Refuses: append(refuses(map[int][]string{http.StatusConflict: {noFeed}}, nil), anAct...),
			Do:      fact(s, func(b *facts.EnclosureAct) facts.Act { return facts.Act{Enclosure: b} }),
		}},
		{ReadersID: nodeapi.Question, Call: operator.Call{
			Method: "POST", Path: "/v0/operator/{id}", ID: "operator-act", Group: groupNodes,
			Summary: "Give nodes an act of their own",
			Text: "Hands an act of tyto's operator API on to the nodes of enclosures, and gives what became of it at each. " +
				"[Tyto's document](" + tytoReference + ") has the acts and their bodies; whatever act the site's tyto has " +
				"can be given.\n\n" +
				"All enclosures do it at one instant. An act that answers with a body is done directly instead, on all side " +
				"by side. What the site holds itself is refused: see " +
				"[what the site does itself](../guides/operator.md#what-the-site-does-itself).\n\n" +
				"The path ends in the operation id of the act, as the act of tyto's is the verb here. It names nothing of the " +
				"site: the enclosures are in the body, as all names are. So the rule for the name of an act holds here too, " +
				"and in a schedule it is `operator-machine-button` for `operator/machine-button`. Its answer is lost there.\n\n" +
				"One act is for a token that may only read too, as it changes nothing: `graphql`, a question. For such a token " +
				"each node is asked by [one of its own](../guides/operator.md#tokens-that-may-only-read) that may do no more, " +
				"so it is the node that leaves its secrets out, and no event is left.",
			Example: `{"enclosures": ["tray-1"], "body": {"phase": "apply"}}`,
			Size:    maxOperated,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body", "invalid", "no-act"},
				http.StatusConflict:           {"site-holds", "held-by-another", snapshot.HalfRestored},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{
				"site-holds":      "The site does that itself, and no node was told. `enclosures` has the call to use.",
				"held-by-another": heldByAnother,
			}),
			Do: operator.Act(s.operate, s.operateLater),
		}},
		{Readers: true, Call: operator.Call{
			Method: "GET", Path: "/v0/operator/{id}", ID: "operator-read", Group: groupNodes, Summary: "Read from a node",
			Text: "Hands a read of tyto's operator API on to the node of an enclosure, and gives its answer as it is, up to " +
				"16 MiB. [Tyto's document](" + tytoReference + ") has the reads. What a read takes in its query goes in the " +
				"query here too, beside `enclosure`. Its instants are the node's.\n\n" +
				"For a token that may only read the node is asked by " +
				"[one of its own](../guides/operator.md#tokens-that-may-only-read) that may do no more, so it is the node " +
				"that leaves its secrets out, and refuses what is not for such a token.",
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest: {"bad-body", "invalid"},
				http.StatusNotFound:   {operator.NoRoute},
				http.StatusConflict:   {"site-holds", snapshot.NotJoined, reconcile.NoReadToken},
				http.StatusBadGateway: {"no-answer", "too-big", reconcile.ReadTokenRefused},
			}, map[string]string{
				"site-holds": "The node's snapshot has its secrets. `snapshot` takes one of the site.",
				"bad-body":   "The query has no `enclosure`.",
				"no-route":   "The node's tyto has no such read.",
				"too-big":    "The answer is over 16 MiB.",
			}),
			AnyQuery: true,
			Else:     "The node refused it: the status and the reason are the node's, or `refused` where it gave none.",
			Do:       operator.Gives(s.read),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/networks/start", ID: "networks-start", Group: groupNetworks,
			Summary: "Start a network that failed",
			Text: "Starts a network that failed, and answers once it is up. It does nothing to one that is up. What the " +
				"network owns is as it was, and faults are gone.",
			Example: `{"network": "lan"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body", "invalid"},
				http.StatusConflict:           {"not-ended"},
				http.StatusBadGateway:         {"not-started"},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{
				"invalid":     "No network of that name runs inside.",
				"not-started": "The network failed again. The status has why.",
			}),
			Do: operator.Does(s.startNetwork),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/networks/period", ID: "networks-period", Group: groupNetworks,
			Summary: "Measure anew where cables have limits",
			Text: "Gives what the cables of an InfiniBand with [limits](../guides/operator.md#limits-of-cables) carried since " +
				"the last such call, or since the network came up, and whether that counts. From then on it is measured " +
				"anew. So ask when a job begins, pass over the answer, and ask again when it ends.\n\n" +
				"A network has one period, whoever asks. It is no act: it changes nothing in the site, and cannot be scheduled.",
			Example: `{"network": "compute"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body", "invalid"},
				http.StatusConflict:           {reconcile.NetworkDown, noLimit},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{"invalid": "No network of that name runs inside."}),
			Do: operator.Gives(s.period),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/networks/fault", ID: "networks-fault", Group: groupNetworks,
			Summary: "Have a network fail in part, or mend it",
			Text: "Makes [a fault](../guides/operator.md#faults-of-a-network) of a network that runs inside, or mends it. " +
				"One that is there already, or is not, changes nothing.\n\n" +
				"It is done at once, and answered then. It is carried through although the client goes away. `schedule/add` " +
				"has it done at an instant.",
			Example: `{"network": "lan", "kind": "switch-stop", "of": "leaf-1", "on": true}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest: {"bad-body", "invalid"},
				http.StatusConflict: {reconcile.NetworkDown, reconcile.NoFault, reconcile.NoManager, reconcile.NoPartition,
					reconcile.NoSwitch, reconcile.NoAPI, snapshot.HalfRestored},
				http.StatusBadGateway:         {"no-answer"},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{
				"invalid":   "No network of that name runs inside.",
				"no-answer": "The network did not answer in 10 s. It may have been done.",
			}),
			Do: act(func(at time.Time, a *reconcile.FaultAct) (reconcile.Waiting, error) { return s.fault(at, *a) }),
		}},
		{Call: operator.Call{
			Method: "GET", Path: "/v0/schedule", ID: "schedule", Group: groupSchedule, Summary: "What is under way or waits",
			Text: "Gives the acts that are under way or wait, in the order in which they are done, and the site's time. An act " +
				"is there until it is over, when each node or the network has said what it made of it. Once it is gone the " +
				"changes have what became of it, by its number as `actId`, and one without any changed nothing. So look for it " +
				"here first, and in the changes after that.",
			Do: operator.Gives(func(context.Context, *struct{}) (schedule, error) {
				now, all := s.Keeper.Schedule()
				return schedule{now, all}, nil
			}),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/schedule/add", ID: "schedule-add", Group: groupSchedule,
			Summary: "Have an act done at an instant",
			Text: "Has an act be done `at` an instant of site time or `after` a time, and gives its number at once. `act` is " +
				"the name of the act, which is its path with dashes, and `body` is what that takes: an act on a shared fact, " +
				"on a network, or of the nodes' own. What can be told to be wrong before the instant is refused here. One that " +
				"is nearer than the lead is done at once, and has a number too.",
			Example: `{"act": "facts-feed", "body": {"feed": "whip-1", "on": false}, "after": "10s"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest:         {"bad-body", "invalid", "past", "no-act"},
				http.StatusConflict:           {"conflict", "site-holds", "held-by-another", noFeed, snapshot.HalfRestored},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{
				"no-act": "There is no such act, it is none that can wait, or the tyto of the nodes of `enclosures` does not " +
					"have it.",
				"site-holds":      "The site does that itself. `enclosures` has the call to use.",
				"held-by-another": heldByAnother,
			}),
			Do: operator.Schedules(s.Timing.Now),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/schedule/clear", ID: "schedule-clear", Group: groupSchedule, Summary: "Take acts back",
			Text: "Takes back an act that waits, by its `id`, or `all` of them. One that is under way stays. The end of a " +
				"move of plugs is no act by itself, and stays too.",
			Example: `{"id": 1}`,
			Refuses: refuses(map[int][]string{http.StatusBadRequest: {"bad-body", "no-entry"},
				http.StatusConflict: {"not-pending"}}, nil),
			Do: operator.Clears(s.cancel, func() { s.Keeper.Clear() }),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/snapshot", ID: "snapshot", Group: groupSnapshots, Summary: "Write a snapshot",
			Text: "Takes a snapshot of the site and writes it to a file that is not there yet. All nodes take " +
				"theirs at one instant, and the site goes on meanwhile. The file has the nodes' password digests and keys.",
			Example: `{"file": "/home/me/all-up"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest: {"bad-body"},
				http.StatusConflict: {"exists", snapshot.NotJoined, snapshot.NoSnapshot, snapshot.ScaleRefused,
					snapshot.ActScheduled, snapshot.HalfRestored},
				http.StatusNotFound:            {"no-file"},
				http.StatusInternalServerError: {"not-written"},
				http.StatusServiceUnavailable:  {"stopping"},
			}, map[string]string{"bad-body": "`file` is not there, or no whole path.",
				"no-file": "No file can be made there, as in a directory that is not there. No node was asked."}),
			Do: operator.Gives(s.snapshot),
		}},
		{Call: operator.Call{
			Method: "POST", Path: "/v0/restore", ID: "restore", Group: groupSnapshots, Summary: "Become a snapshot",
			Text: "Makes the site what it was in a snapshot, and answers once it is. Site time goes on from where it is. But " +
				"for [`half-restored`](../guides/operator.md#a-restore-that-does-not-reach-every-node), and " +
				"`site-stands`, a refusal has changed nothing.",
			Example: `{"file": "/home/me/all-up"}`,
			Refuses: refuses(map[int][]string{
				http.StatusBadRequest: {"bad-body", snapshot.NotSnapshot, snapshot.OtherVersion},
				http.StatusNotFound:   {"no-file"},
				http.StatusConflict: {snapshot.OtherSite, snapshot.OtherName, snapshot.OtherAccounts, snapshot.OtherRoost,
					snapshot.NotJoined, snapshot.NoSnapshot, snapshot.ScaleRefused, snapshot.NotRestored, snapshot.HalfRestored,
					snapshot.SiteStands, snapshot.OtherNetworks},
				http.StatusServiceUnavailable: {"stopping"},
			}, map[string]string{"bad-body": "`file` is not there, or no whole path."}),
			Do: operator.Gives(s.restore),
		}},
	}
}
