// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sync"

	"github.com/sineferro/libhootl/api/client"
	updraft "github.com/sineferro/updraft/plant"
	"github.com/sineferro/updraft/plantapi"
)

// simulator is what the site asks of what works out its plant, in the words of updraft's API: of that in this process, and by a
// plantapi.Client of an updraft beside it. It is told what is done to a thing, and what comes of that is in the answer of a step,
// of this one or of a later one.
//
// A refusal is a *plantapi.Refusal, and nothing was changed then. This package passes over events and words that it does not
// know. A simulator may refuse a snapshot.
type simulator interface {
	Status(ctx context.Context) (plantapi.Status, error)
	Load(ctx context.Context, l plantapi.Load) (plantapi.Loaded, error)
	Plant(ctx context.Context) (plantapi.Plant, error)
	// Step does acts and lets time pass. The last one again is answered as before, and nothing is done.
	Step(ctx context.Context, s plantapi.Step) (plantapi.Stepped, error)
	// WhatIf changes nothing. Of what it gives this package reads the feeds and the pumps.
	WhatIf(ctx context.Context, acts ...plantapi.Act) (plantapi.Would, error)
	Do(ctx context.Context, a plantapi.Act) (plantapi.Done, error)
	Snapshot(ctx context.Context) (plantapi.Taken, error)
	Restore(ctx context.Context, snapshot []byte) error
	Check(ctx context.Context, snapshot []byte) error
	Close()
}

var (
	_ simulator = (*plantapi.Client)(nil)
	_ simulator = (*embedded)(nil)
)

// invalid is the reason of a refusal of what the plant cannot do, or cannot be worked out with.
const invalid = "invalid"

// noPlant is that of an updraft that has none yet, as one that began anew.
const noPlant = "no-plant"

// reasonOf is the word of a refusal, "" for any other error.
func reasonOf(err error) string {
	if no, is := errors.AsType[*client.Refusal](err); is {
		return no.Reason
	}
	return ""
}

// said is an error with what a refusal says of its cause.
func said(err error) error {
	if no, is := errors.AsType[*client.Refusal](err); is && no.Detail != "" {
		return errors.New(no.Detail)
	}
	return err
}

// embedded is a plant in this process. It has no number to fall out of step with, and is never lost.
type embedded struct {
	plan *Plan

	mu sync.Mutex
	instant
}

// instant is a plant as it was once. Nothing of it changes.
type instant struct {
	model *updraft.Model
	is    updraft.State
	out   updraft.Output // of the step that led there
}

func refused400(err error) error {
	return &plantapi.Refusal{Status: 400, Reason: invalid, Detail: err.Error()}
}

func (e *embedded) now() instant {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.instant
}

// to has the plant be another, unless there is an error.
func (e *embedded) to(next func(was instant) (updraft.State, updraft.Output, error)) (instant, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	is, out, err := next(e.instant)
	if err != nil {
		return e.instant, refused400(err)
	}
	e.is, e.out = is, out
	return e.instant, nil
}

func (e *embedded) Status(context.Context) (plantapi.Status, error) {
	return plantapi.Status{Mode: plantapi.Driven}, nil
}

// Load has the plant begin anew. What goes on from another file does by Plan.carry.
func (e *embedded) Load(context.Context, plantapi.Load) (plantapi.Loaded, error) {
	is, out, rests, err := e.plan.begins()
	if err != nil {
		return plantapi.Loaded{}, refused400(err)
	}
	_, err = e.to(func(instant) (updraft.State, updraft.Output, error) { return is, out, nil })
	return plantapi.Loaded{Rests: rests}, err
}

func (e *embedded) Plant(context.Context) (plantapi.Plant, error) {
	i := e.now()
	st, err := i.model.Status(i.is, i.out)
	if err != nil {
		return plantapi.Plant{}, err
	}
	p := plantapi.Plant{Plant: st, Outside: i.outside(), Wanted: map[string]int{}}
	for n, name := range i.model.Loops() {
		p.Wanted[name] = i.is.Loops[n].Running
	}
	return p, nil
}

func (e *embedded) Step(_ context.Context, s plantapi.Step) (plantapi.Stepped, error) {
	i, err := e.to(func(was instant) (is updraft.State, out updraft.Output, err error) {
		if is, err = was.model.Act(was.is, actsOf(s.Acts)...); err != nil {
			return is, out, err
		}
		told := updraft.Told{}
		for name, out := range s.Told {
			told[name] = out.Edge()
		}
		return was.model.Step(is, told, s.Seconds)
	})
	if err != nil {
		return plantapi.Stepped{}, err
	}
	w := i.would()
	return plantapi.Stepped{Number: s.Number, Seconds: i.model.Seconds(i.is), Outside: i.outside(), Feeds: w.Feeds,
		Pumps: w.Pumps, Events: i.out.Events}, nil
}

func (e *embedded) WhatIf(_ context.Context, acts ...plantapi.Act) (plantapi.Would, error) {
	return e.now().whatIf(acts...)
}

func (e *embedded) Do(_ context.Context, a plantapi.Act) (plantapi.Done, error) {
	_, err := e.to(func(was instant) (updraft.State, updraft.Output, error) {
		is, err := was.model.Act(was.is, actsOf([]plantapi.Act{a})...)
		return is, was.out, err
	})
	return plantapi.Done{}, err
}

func (e *embedded) Snapshot(context.Context) (plantapi.Taken, error) {
	return plantapi.Taken{Snapshot: marshal(e.now().is)}, nil
}

// read is the plant of a snapshot, if it is one of this.
func (e *embedded) read(snapshot []byte) (is updraft.State, out updraft.Output, err error) {
	if err := json.Unmarshal(snapshot, &is); err != nil {
		return is, out, err
	}
	_, out, err = e.model.Step(is, nil, brief)
	return is, out, err
}

func (e *embedded) Restore(_ context.Context, snapshot []byte) error {
	_, err := e.to(func(instant) (updraft.State, updraft.Output, error) { return e.read(snapshot) })
	return err
}

func (e *embedded) Check(_ context.Context, snapshot []byte) error {
	if _, _, err := e.read(snapshot); err != nil {
		return refused400(err)
	}
	return nil
}

func (e *embedded) Close() {}

func actsOf(acts []plantapi.Act) []updraft.Act {
	all := make([]updraft.Act, len(acts))
	for i, a := range acts {
		all[i] = updraft.Act{Do: updraft.Verb(a.Do), Of: a.Of, To: a.To}
	}
	return all
}

func (i instant) whatIf(acts ...plantapi.Act) (plantapi.Would, error) {
	is, err := i.model.Act(i.is, actsOf(acts)...)
	if err != nil {
		return plantapi.Would{}, refused400(err)
	}
	i.is = is
	return i.would(), nil
}

// would leaves the devices out.
func (i instant) would() plantapi.Would {
	w := plantapi.Would{Feeds: map[string]bool{}, Pumps: map[string]int{}}
	live, run := i.model.Live(i.is), i.model.Pumps(i.is)
	for n, name := range i.model.Feeds() {
		w.Feeds[name] = live[n]
	}
	for n, name := range i.model.Loops() {
		w.Pumps[name] = run[n]
	}
	return w
}

// outside is what there is for the devices that say themselves what they do.
func (i instant) outside() plantapi.Outside {
	o := plantapi.Outside{Next: map[string]plantapi.In{}, Caps: map[string]float64{}, Told: map[string]plantapi.Out{}}
	for n, name := range i.model.Devices() {
		told := i.is.Devices[n].Told
		if told == nil {
			continue
		}
		o.Next[name], o.Told[name] = plantapi.InOf(i.model.Next(i.is, n)), plantapi.OutOf(*told)
		if watts := i.model.Cap(i.is, n); !math.IsInf(watts, 1) {
			o.Caps[name] = watts
		}
	}
	return o
}

func marshal(is any) []byte {
	saved, err := json.Marshal(is)
	if err != nil {
		panic(err) // updraft lets no number into a state that JSON lacks
	}
	return saved
}
