// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/each"
	"github.com/sineferro/parliament/timing"
)

// Operator is an act of the nodes' own operator API that somebody gives to enclosures, by its operation id. Body is an object.
type Operator struct {
	Enclosures []string        `json:"enclosures" doc:"The enclosures that it is for."`
	Act        string          `json:"act" doc:"The operation id of the act in tyto's operator API."`
	Body       json.RawMessage `json:"body" doc:"The body of the act."`
}

// Outcome is what became of an Operator at one enclosure. Reason is one of the words below or the node's own, "" where it gave
// none, and Status is of a node's refusal.
type Outcome struct {
	Done   bool              `json:"done" doc:"Whether it was done."`
	At     time.Time         `json:"at,omitzero" doc:"When it was done or refused, in site time."`
	Late   duration.Duration `json:"late,omitzero" doc:"How long after its instant it was done."`
	Answer json.RawMessage   `json:"answer,omitempty" doc:"What the node answered, as it wrote it."`
	Status int               `json:"status,omitempty" doc:"The status that the node refused it with."`
	Reason string            `json:"reason,omitempty" doc:"Why it was not done: a word of parliament's or the node's own."`
}

// Why an act of the nodes' came to nothing, beside what a node says.
const (
	NotJoined = "not-joined"
	NoAct     = "no-act"    // the node's API does not have it
	NoAnswer  = "no-answer" // and yet it may have been done
	// PartUnknown is of an enclosure of a part that nothing is heard of.
	PartUnknown = "part-unknown"
	TooBig      = "too-big" // the answer to a read is
	// Of a read for whoever may only read: there is no token of the node's for that, or the node does not take it.
	NoReadToken      = "no-read-token"
	ReadTokenRefused = "read-token-refused" //nolint:gosec // a word is no token
)

// HeldError is an act or a read that would change behind the site's back what it holds or does itself. By enclosure it has the
// call of the site's own API that does it.
type HeldError struct{ Calls map[string]string }

func (*HeldError) Error() string { return "reconcile: the site holds that itself" }

// HeldByAnotherError is an act that would change what another enclosure holds: PERST, which the one does that it sits in, or the
// part that one is which sits in it, or a number of that. By enclosure it has the one that holds it, and what is done to that one
// changes it.
type HeldByAnotherError struct{ By map[string]string }

func (*HeldByAnotherError) Error() string { return "reconcile: another enclosure holds that" }

// LackError is an act that the API of some nodes does not have, by enclosure. None of the nodes was told of it.
type LackError struct{ Enclosures []string }

func (*LackError) Error() string { return "reconcile: a node has no such act" }

// ErrOperator is an Operator that names no act or no enclosure, or one twice, or whose body is no object.
var ErrOperator = errors.New("reconcile: it is no act on enclosures")

// The calls of the site's API that a HeldError names.
const (
	callScale    = "clock/scale"
	callAdd      = "schedule/add"
	callClear    = "schedule/clear"
	callSnapshot = "snapshot"
	callRestore  = "restore"
	callOut      = "facts/enclosure"
	callFeed     = "facts/feed"
	callBus      = "facts/bus"
	callPath     = "facts/path"
	callLink     = "facts/link"
	callLeak     = "facts/leak"
	callLoop     = "facts/loop"
	callHold     = "operator/machine-hold"
)

// actLevel is the act that begins another life of a node's machine.
const actLevel = "level"

// siteOwned is what of a node is the site's altogether, by the operation ids or how they begin, in the order in which they are
// looked for: its clock, its schedule and its snapshots.
var siteOwned = []struct{ id, call string }{
	{"clock-", callScale},
	{"schedule-clear", callClear},
	{"schedule-", callAdd},
	{"snapshot", callSnapshot},
	{"restore", callRestore},
}

func siteCall(id string) string {
	for _, w := range siteOwned {
		if strings.HasPrefix(id, w.id) {
			return w.call
		}
	}
	return ""
}

// thing is what an act's body names, or one of a list in it.
type thing struct {
	Feed      string  `json:"feed"`
	Component string  `json:"component"`
	Computer  string  `json:"computer"`
	Port      string  `json:"port"`
	Signal    string  `json:"signal"`
	Links     []thing `json:"links"`
	Inputs    []thing `json:"inputs"`
}

// heldBy is the enclosure that holds what an act would change at one that sits in it, "" for none, as before that one was read.
// It is of PERST alone, all else that it is told being the site's. It requires k.mu.
func (k *Keeper) heldBy(enclosure, act string, body json.RawMessage) string {
	var of chooseBody
	if act != "machine-choose" || jsonv2.Unmarshal(body, &of, jsonv2.RejectUnknownMembers(true)) != nil ||
		of.Slot != statekey.Active && of.Slot != statekey.Pending ||
		of.Value != facts.PerstAsserted && of.Value != facts.PerstReleased {
		return "" // the node refuses it, or it is of something else
	}
	key := statekey.Slot(of.Component, of.Choice, statekey.Active).String()
	if k.wants[enclosure][key].of != ofPerst {
		return ""
	}
	return k.site.Enclosures[enclosure].In
}

// callInstead is the call that does in place of an act what the site holds at an enclosure, "" where it holds nothing of the
// kind. An act that is not known here and changes such a thing all the same is put right as by anybody's hand. It requires k.mu.
func (k *Keeper) callInstead(enclosure, act string, body json.RawMessage) string {
	if call := siteCall(act); call != "" {
		return call
	}
	var of thing
	if json.Unmarshal(body, &of) != nil {
		return "" // the node refuses it
	}
	wants := k.wants[enclosure]
	for _, t := range slices.Concat(of.Links, of.Inputs, []thing{of}) {
		key, port := "", ""
		switch act {
		case "machine-ac-loss", "machine-ac-restore":
			if kind := k.site.Kinds[k.site.Enclosures[enclosure].Kind]; slices.Contains(kind.External(), t.Feed) {
				return k.feedCall(enclosure, t.Feed)
			}
		case "machine-ac-cycle":
			if kind := k.site.Kinds[k.site.Enclosures[enclosure].Kind]; len(kind.External()) > 0 {
				return callOut
			}
		case "machine-link", "machine-links", "machine-cable":
			if port = t.Component; port != "" {
				key = widthKey(port)
			} else {
				port = statekey.Unplugged(t.Computer, t.Port).String()
				key = port
			}
		case "machine-condition":
			key = healthKey(t.Component)
		case "machine-input", nodeapi.MachineInputs:
			if key = statekey.Input(t.Signal).String(); k.takesInput(enclosure, key) {
				return callHold
			}
		}
		if _, is := wants[key]; !is {
			continue
		}
		switch {
		case port == "" && slices.Contains(k.site.Kinds[k.site.Enclosures[enclosure].Kind].Flows, t.Component):
			return callLoop
		case port == "":
			return callLeak
		case k.model.Peer(enclosure, port) == "":
			return callLink // no cable is in it, so none can be pulled
		}
		return callPath
	}
	return ""
}

// feedCall is the call that takes the power of one external feed of an enclosure, or all of it where the site feeds them as one.
func (k *Keeper) feedCall(enclosure, feed string) string {
	source := k.site.Enclosures[enclosure].By[feed]
	if _, is := k.site.Buses[source]; is {
		return callBus
	}
	if source != "" {
		return callFeed
	}
	return callOut
}

// Operate gives enclosures an act of their nodes' own API, at one instant as Act does, and then says what became of it at each.
// It changes no fact, and raises no doubt whatever came of it: who asked for it knows of it. Its schedule has a node drop what it
// answers, so an act that is answered with more than that it was done is done directly where no instant is asked for, on all
// nodes at once. One that a node does not have is a LackError, now or later, and no node does it.
func (k *Keeper) Operate(ctx context.Context, at time.Time, o Operator) (Waiting, map[string]Outcome, error) {
	if err := k.takes(o); err != nil {
		return Waiting{}, nil, err
	}
	is := k.known(ctx, o)
	if len(is.Lack) > 0 {
		return Waiting{}, nil, &LackError{is.Lack}
	}
	if maps.Copy(is.By, k.heldAtPlaces(ctx, o)); len(is.By) > 0 {
		return Waiting{}, nil, &HeldByAnotherError{is.By}
	}
	w, waits, err := k.admit(ctx, at, Waiting{Operator: &o}, func(w *Waiting) { w.At = k.gate.next(w.At) })
	if err != nil || waits {
		return w, nil, err
	}
	var all map[string]Outcome
	all, w.At = k.doOperator(ctx, w.At, w, is.Answers && at.IsZero())
	return w, all, nil
}

// takes says whether an Operator is one for this site.
func (k *Keeper) takes(o Operator) error {
	named := map[string]bool{}
	for _, name := range o.Enclosures {
		if _, is := k.site.Enclosures[name]; !is {
			return ErrUnknown
		}
		named[name] = true
	}
	var body map[string]json.RawMessage
	if o.Act == "" || len(named) == 0 || len(named) != len(o.Enclosures) || json.Unmarshal(o.Body, &body) != nil || body == nil {
		return ErrOperator
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	calls, by := map[string]string{}, map[string]string{} // an act is of one of the two at most
	for name := range named {
		if other := cmp.Or(k.heldBy(name, o.Act, o.Body), k.inSlot(name, o.Act, o.Body)); other != "" {
			by[name] = other
		}
		if call := k.callInstead(name, o.Act, o.Body); call != "" {
			calls[name] = call
		}
	}
	if len(calls) > 0 {
		return &HeldError{calls}
	}
	if len(by) > 0 {
		return &HeldByAnotherError{by}
	}
	return nil
}

// joinedOf is the nodes of those enclosures whose node answers.
func (k *Keeper) joinedOf(names []string) map[string]nodeapi.Node {
	nodes := k.ownOf(names)
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, name := range names {
		if r := k.above.of(name); r != nil && r.shown().State == Joined {
			nodes[name] = k.above.to.Node(r.in.name, name)
		}
	}
	return nodes
}

// ownOf is joinedOf without those of parts.
func (k *Keeper) ownOf(names []string) map[string]nodeapi.Node {
	k.mu.Lock()
	defer k.mu.Unlock()
	nodes := map[string]nodeapi.Node{}
	for _, name := range names {
		if n := k.nodes[name]; n != nil && n.is() == Joined {
			nodes[name] = n.api
		}
	}
	return nodes
}

// doOperator gives nodes an act that the gate counts, and tells of what became of it. The instant is the one that it was done at:
// the last at any node where it was done directly.
func (k *Keeper) doOperator(ctx context.Context, at time.Time, w Waiting, directly bool) (map[string]Outcome, time.Time) {
	k.store(false)
	o, across := k.giveAcross(ctx, at, w, directly)
	act := nodeapi.Act{Name: o.Act, Body: o.Body}
	nodes := k.ownOf(o.Enclosures)
	under := k.begin(nodes, o)
	var all map[string]Outcome
	var results []timing.Result
	if directly {
		all = each.In(nodes, len(nodes), func(_ string, n nodeapi.Node) Outcome {
			answer, err := nodeapi.Ask(ctx, k.base, k.limit(), func(ctx context.Context) (json.RawMessage, error) {
				return n.DoAnswered(ctx, act)
			})
			out := outcome(err)
			out.Answer, out.At = answer, k.timing.Now()
			return out
		})
		last := func(a, b Outcome) int { return a.At.Compare(b.At) }
		if len(all) > 0 {
			at = slices.MaxFunc(slices.Collect(maps.Values(all)), last).At
		}
	} else {
		acts := map[string][]nodeapi.Act{}
		for name := range nodes {
			acts[name] = []nodeapi.Act{act}
		}
		all = map[string]Outcome{}
		results = k.timing.Together(ctx, at, acts)
		for _, r := range results {
			out := outcome(r.Err)
			out.At, out.Late = r.At, events.Measured(r.Late)
			all[r.Enclosure] = out
		}
	}
	others := across()
	if directly && others.At.After(at) {
		at = others.At
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.actOver(w)
	k.endActs(under, results)
	for _, r := range results {
		if w.ID != 0 && ctx.Err() != nil && r.Err != nil && !isRefusal(r.Err) {
			k.cutShort = true // the event of it is in a log that ends too
		}
	}
	for name, n := range under {
		if o.Act == actLevel {
			n.levels--
			if out := all[name]; out.Done || out.Reason == NoAnswer {
				n.leveled = n.reads
			}
		}
	}
	for _, name := range slices.Sorted(slices.Values(o.Enclosures)) {
		out, asked := all[name]
		if !asked {
			out.Reason = NotJoined
		}
		if out.At.IsZero() {
			out.At = at
		}
		all[name] = out
		value := out.Reason
		if value == "" && !out.Done {
			value = strconv.Itoa(out.Status)
		}
		k.log.Append(events.Event{At: out.At, Kind: events.Operator, Enclosure: name, Key: o.Act, Value: value, ActID: w.ID})
		if n := k.nodes[name]; n != nil {
			poke(n.wake)
		}
	}
	maps.Copy(all, others.Enclosures)
	return all, at
}

// begin counts an act among those under way at nodes, and gives these by enclosure.
func (k *Keeper) begin(nodes map[string]nodeapi.Node, o Operator) map[string]*node {
	k.mu.Lock()
	defer k.mu.Unlock()
	under := map[string]*node{}
	for name := range nodes {
		if n := k.nodes[name]; n != nil {
			under[name] = n
			n.acts++
			if o.Act == actLevel {
				n.levels++
			}
		}
	}
	k.giving(under, o)
	return under
}

// endActs ends what begin counted, by what became of it at an instant. It requires k.mu.
func (k *Keeper) endActs(under map[string]*node, results []timing.Result) {
	for _, r := range results {
		if n := under[r.Enclosure]; n != nil && k.nodes[r.Enclosure] == n {
			k.listed(r)
		}
	}
	for _, n := range under {
		n.acts--
		n.gave = n.reads
	}
}

func outcome(err error) Outcome {
	var refusal *nodeapi.Refusal
	switch {
	case err == nil:
		return Outcome{Done: true}
	case errors.As(err, &refusal):
		return Outcome{Status: refusal.Status, Reason: refusal.Reason}
	case errors.Is(err, nodeapi.ErrNoAct):
		return Outcome{Reason: NoAct}
	case errors.Is(err, timing.ErrNotJoined): // it refused the scale, and so was not asked
		return Outcome{Reason: NotJoined}
	case errors.Is(err, nodeapi.ErrTooBig):
		return Outcome{Reason: TooBig}
	}
	return Outcome{Reason: NoAnswer}
}

// Read is the answer of an enclosure's node to a read of its own API, by the operation id, as the node wrote it. The Outcome is
// of a read that came to nothing. For a reader, who may do no more than read, the node is asked by its token for such alone.
func (k *Keeper) Read(ctx context.Context, enclosure, id, query string, reader bool) (json.RawMessage, Outcome, error) {
	if _, is := k.site.Enclosures[enclosure]; !is {
		return nil, Outcome{}, ErrUnknown
	}
	if siteCall(id) == callSnapshot { // it has the node's secrets
		return nil, Outcome{}, &HeldError{map[string]string{enclosure: callSnapshot}}
	}
	n := k.NodeOf(enclosure)
	if n == nil {
		return nil, Outcome{Reason: k.notJoined(enclosure)}, nil
	}
	answer, err := nodeapi.Ask(ctx, k.base, k.pace.Limit, func(ctx context.Context) (json.RawMessage, error) {
		if reader {
			return n.ReadAsReader(ctx, id, query)
		}
		return n.Read(ctx, id, query)
	})
	if reader {
		return answer, readersOutcome(err), nil
	}
	return answer, outcome(err), nil
}

// notJoined is why an enclosure is not asked.
func (k *Keeper) notJoined(enclosure string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if r := k.above.of(enclosure); r != nil && r.in.State == Unknown {
		return PartUnknown
	}
	return NotJoined
}

// readersOutcome is of what the node was asked by its token that may only read.
func readersOutcome(err error) Outcome {
	switch {
	case errors.Is(err, nodeapi.ErrNoReadToken):
		return Outcome{Reason: NoReadToken}
	case errors.Is(err, nodeapi.ErrToken):
		return Outcome{Reason: ReadTokenRefused}
	}
	return outcome(err)
}

// QuestionAsReader asks nodes the act nodeapi.Question for a reader, all side by side, and says what became of it at each. It
// leaves no event and counts as no act, as a reader changes nothing. The instant is the one at which all had answered.
func (k *Keeper) QuestionAsReader(ctx context.Context, enclosures []string, body json.RawMessage) (
	map[string]Outcome, time.Time, error) {
	o := Operator{Enclosures: enclosures, Act: nodeapi.Question, Body: body}
	if err := k.takes(o); err != nil {
		return nil, time.Time{}, err
	}
	if is := k.known(ctx, o); len(is.Lack) > 0 {
		return nil, time.Time{}, &LackError{is.Lack}
	}
	nodes := k.joinedOf(enclosures)
	all := each.In(nodes, len(nodes), func(_ string, n nodeapi.Node) Outcome {
		answer, err := nodeapi.Ask(ctx, k.base, k.limit(), func(ctx context.Context) (json.RawMessage, error) {
			return n.QuestionAsReader(ctx, body)
		})
		out := readersOutcome(err)
		out.Answer, out.At = answer, k.timing.Now()
		return out
	})
	at := k.timing.Now()
	for _, name := range enclosures {
		if _, asked := all[name]; !asked {
			all[name] = Outcome{Reason: k.notJoined(name), At: at}
		}
	}
	return all, at, nil
}
