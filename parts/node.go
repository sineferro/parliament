// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/bodies"
)

// NodeCall is a method of nodeapi.Node that the site calls at a node of a part, which alone reaches it. Only the members that the
// method takes are there.
type NodeCall struct {
	Enclosure string            `json:"enclosure" doc:"The enclosure whose node is asked."`
	Method    string            `json:"method" doc:"What is asked of it."`
	ID        string            `json:"id,omitempty" doc:"The operation id of an act or a read, or the name of a snapshot."`
	Query     string            `json:"query,omitempty" doc:"The query of a read."`
	Body      json.RawMessage   `json:"body,omitzero" doc:"The body of an act, or a snapshot."`
	Number    uint64            `json:"number,omitempty" doc:"The change after which others are asked for, or an entry."`
	At        time.Time         `json:"at,omitzero" doc:"The instant of an act, by the node's clock."`
	Wait      duration.Duration `json:"wait,omitzero" doc:"How long to wait for a change."`
}

// NodeAnswer is what came of it: an answer, or why there is none.
type NodeAnswer struct {
	Answer json.RawMessage `json:"answer,omitzero" doc:"What the node answered."`
	Status int             `json:"status,omitempty" doc:"The status by which it refused."`
	Word   string          `json:"word,omitempty" doc:"The word of that, or why there is no answer."`
}

// nodeErrors is the word for each error of a Node but a Refusal, the more special ones first.
var nodeErrors = []struct {
	word string
	err  error
}{
	{"token", nodeapi.ErrToken}, {"too-big", nodeapi.ErrTooBig}, {"no-read-token", nodeapi.ErrNoReadToken},
	{"no-act", nodeapi.ErrNoAct}, {"too-old", nodeapi.ErrTooOld}, {"no-answer", nodeapi.ErrNoAnswer},
}

func (c NodeCall) act() nodeapi.Act {
	a := nodeapi.Act{Name: c.ID}
	if c.Body != nil {
		a.Body = c.Body
	}
	return a
}

// methods is how each call is done at the node.
var methods = map[string]func(context.Context, nodeapi.Node, NodeCall) (any, error){
	"status":  func(ctx context.Context, n nodeapi.Node, _ NodeCall) (any, error) { return n.Status(ctx) },
	"clock":   func(ctx context.Context, n nodeapi.Node, _ NodeCall) (any, error) { return n.Clock(ctx) },
	"machine": func(ctx context.Context, n nodeapi.Node, _ NodeCall) (any, error) { return n.Machine(ctx) },
	"alarms":  func(ctx context.Context, n nodeapi.Node, _ NodeCall) (any, error) { return n.Alarms(ctx) },
	"entries": func(ctx context.Context, n nodeapi.Node, _ NodeCall) (any, error) { return n.Entries(ctx) },
	"changes": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return n.Changes(ctx, c.Number) },
	"changes-wait": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
		return n.ChangesWait(ctx, c.Number, c.ID, c.Wait.Duration)
	},
	"do":       func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return nil, n.Do(ctx, c.act()) },
	"answered": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return n.DoAnswered(ctx, c.act()) },
	"answers":  func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return n.Answers(ctx, c.ID) },
	"read":     func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return n.Read(ctx, c.ID, c.Query) },
	"read-as-reader": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
		return n.ReadAsReader(ctx, c.ID, c.Query)
	},
	"question-as-reader": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
		return n.QuestionAsReader(ctx, c.Body)
	},
	"schedule": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
		return n.Schedule(ctx, c.At, c.act())
	},
	"cancel": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
		return nil, n.Cancel(ctx, int(c.Number))
	},
	"snapshot": func(ctx context.Context, n nodeapi.Node, _ NodeCall) (any, error) { return n.Snapshot(ctx) },
	"taken":    func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return n.Taken(ctx, c.ID) },
	"restorable": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
		return nil, n.Restorable(ctx, c.Body)
	},
	"restore": func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) { return nil, n.Restore(ctx, c.Body) },
}

// Node does a NodeCall.
func (p *Part) Node(ctx context.Context, c NodeCall) NodeAnswer {
	do, is := methods[c.Method]
	switch c.Method { // these are of what the part knows of it
	case "foreign":
		do, is = func(ctx context.Context, n nodeapi.Node, c NodeCall) (any, error) {
			all, err := n.Entries(ctx)
			return err == nil && p.timing.Foreign(c.Enclosure, all), err
		}, true
	case "check":
		do, is = func(ctx context.Context, _ nodeapi.Node, c NodeCall) (any, error) {
			return nil, p.timing.Check(ctx, c.Enclosure)
		}, true
	}
	n := p.keeper.NodeOf(c.Enclosure)
	if !is || n == nil {
		return NodeAnswer{Word: "no-answer"}
	}
	answer, err := do(ctx, n, c)
	if m, is := answer.(nodeapi.Machine); is && err == nil {
		p.mu.Lock()
		if p.machines != nil {
			p.machines[c.Enclosure] = m
		}
		p.mu.Unlock()
	}
	if no, is := errors.AsType[*nodeapi.Refusal](err); is {
		return NodeAnswer{Status: no.Status, Word: no.Reason}
	}
	for _, of := range nodeErrors {
		if errors.Is(err, of.err) {
			return NodeAnswer{Word: of.word}
		}
	}
	if err != nil {
		return NodeAnswer{Word: "no-answer"}
	}
	if raw, is := answer.(json.RawMessage); is {
		return NodeAnswer{Answer: raw}
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return NodeAnswer{Word: "no-answer"}
	}
	return NodeAnswer{Answer: text}
}

// remote is a node of a part.
type remote struct {
	in        *session
	enclosure string
}

// Node is that of reconcile.Parts.
func (p *Parts) Node(part, enclosure string) nodeapi.Node {
	return remote{p.all[part], enclosure}
}

func (r remote) ask(ctx context.Context, c NodeCall) (json.RawMessage, error) {
	c.Enclosure = r.enclosure
	ctx, cancel, err := r.in.within(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	is, err := r.in.program.Node(ctx, c)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: its part: %w", nodeapi.ErrNoAnswer, err)
	case is.Status != 0:
		return nil, &nodeapi.Refusal{Status: is.Status, Reason: is.Word}
	case is.Word == "":
		return is.Answer, nil
	}
	for _, of := range nodeErrors {
		if of.word == is.Word {
			return nil, of.err
		}
	}
	return nil, nodeapi.ErrNoAnswer
}

func get[T any](ctx context.Context, r remote, c NodeCall) (v T, err error) {
	answer, err := r.ask(ctx, c)
	if err == nil && json.Unmarshal(answer, &v) != nil {
		err = nodeapi.ErrNoAnswer
	}
	return v, err
}

func (r remote) give(ctx context.Context, method string, a nodeapi.Act, c NodeCall) (json.RawMessage, error) {
	c.Method, c.ID = method, a.Name
	if a.Body != nil {
		var err error
		if c.Body, err = json.Marshal(a.Body); err != nil {
			return nil, err
		}
	}
	return r.ask(ctx, c)
}

func (r remote) done(ctx context.Context, c NodeCall) error { _, err := r.ask(ctx, c); return err }

// Suits was asked by the part as the node joined that.
func (r remote) Suits(context.Context, ...string) error { return nil }

func (r remote) Status(ctx context.Context) (nodeapi.Status, error) {
	return get[nodeapi.Status](ctx, r, NodeCall{Method: "status"})
}

func (r remote) Clock(ctx context.Context) (nodeapi.Clock, error) {
	return get[nodeapi.Clock](ctx, r, NodeCall{Method: "clock"})
}

func (r remote) Machine(ctx context.Context) (nodeapi.Machine, error) {
	return get[nodeapi.Machine](ctx, r, NodeCall{Method: "machine"})
}

func (r remote) Changes(ctx context.Context, after uint64) (nodeapi.Changes, error) {
	return get[nodeapi.Changes](ctx, r, NodeCall{Method: "changes", Number: after})
}

func (r remote) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	return get[nodeapi.Changes](ctx, r, NodeCall{Method: "changes-wait", Number: after, ID: mark, Wait: duration.Of(wait)})
}

func (r remote) Alarms(ctx context.Context) ([]bodies.Alarm, error) {
	return get[[]bodies.Alarm](ctx, r, NodeCall{Method: "alarms"})
}

func (r remote) Do(ctx context.Context, a nodeapi.Act) error {
	_, err := r.give(ctx, "do", a, NodeCall{})
	return err
}

func (r remote) DoAnswered(ctx context.Context, a nodeapi.Act) (json.RawMessage, error) {
	return r.give(ctx, "answered", a, NodeCall{})
}

func (r remote) Answers(ctx context.Context, act string) (bool, error) {
	return get[bool](ctx, r, NodeCall{Method: "answers", ID: act})
}

func (r remote) Read(ctx context.Context, id, query string) (json.RawMessage, error) {
	return r.ask(ctx, NodeCall{Method: "read", ID: id, Query: query})
}

func (r remote) ReadAsReader(ctx context.Context, id, query string) (json.RawMessage, error) {
	return r.ask(ctx, NodeCall{Method: "read-as-reader", ID: id, Query: query})
}

func (r remote) QuestionAsReader(ctx context.Context, body json.RawMessage) (json.RawMessage, error) {
	return r.ask(ctx, NodeCall{Method: "question-as-reader", Body: body})
}

func (r remote) Schedule(ctx context.Context, at time.Time, a nodeapi.Act) (e nodeapi.Entry, err error) {
	answer, err := r.give(ctx, "schedule", a, NodeCall{At: at})
	if err == nil && json.Unmarshal(answer, &e) != nil {
		err = nodeapi.ErrNoAnswer
	}
	return e, err
}

func (r remote) Entries(ctx context.Context) ([]nodeapi.Entry, error) {
	return get[[]nodeapi.Entry](ctx, r, NodeCall{Method: "entries"})
}

func (r remote) Cancel(ctx context.Context, id int) error {
	return r.done(ctx, NodeCall{Method: "cancel", Number: uint64(max(id, 0))})
}

func (r remote) Snapshot(ctx context.Context) (json.RawMessage, error) {
	return r.ask(ctx, NodeCall{Method: "snapshot"})
}

func (r remote) Taken(ctx context.Context, name string) (json.RawMessage, error) {
	return r.ask(ctx, NodeCall{Method: "taken", ID: name})
}

func (r remote) Restorable(ctx context.Context, snapshot json.RawMessage) error {
	return r.done(ctx, NodeCall{Method: "restorable", Body: snapshot})
}

func (r remote) Restore(ctx context.Context, snapshot json.RawMessage) error {
	return r.done(ctx, NodeCall{Method: "restore", Body: snapshot})
}

// Foreign says whether something waits in the schedule of the node that the site did not put there, and Check is that of its
// part's Timing: only the part knows.
func (r remote) Foreign(ctx context.Context) (bool, error) {
	return get[bool](ctx, r, NodeCall{Method: "foreign"})
}

func (r remote) Check(ctx context.Context) error { return r.done(ctx, NodeCall{Method: "check"}) }
