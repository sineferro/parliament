// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

type networkBody struct {
	Network string `json:"network" doc:"The network, by its name."`
}

func oneChange(s *huma.Schema) { operator.OneOf(s, "to", "loss", "delay") }

// fault does an act on a network that runs inside, at an instant or at once.
func (s *server) fault(at time.Time, a reconcile.FaultAct) (reconcile.Waiting, error) {
	w, err := s.Keeper.Fault(s.site, at, a)
	no := new(reconcile.FaultError)
	switch {
	case errors.As(err, &no):
		return w, &refusal{status: http.StatusConflict, Reason: no.Reason}
	case errors.Is(err, reconcile.ErrNetwork) && s.site.Err() == nil:
		return w, &refusal{status: http.StatusBadGateway, Reason: reconcile.NoAnswer}
	case err != nil:
		return w, s.notDone(err)
	}
	return w, nil
}

// Done is an act that was done.
type Done struct {
	At time.Time `json:"at" doc:"The instant that it was done at, in site time."`
}

// act is a call that does what do makes of its body and an instant.
func act[B any](do func(at time.Time, b *B) (reconcile.Waiting, error)) operator.Doer {
	return operator.Act(func(_ context.Context, in *operator.Body[B]) (Done, error) {
		w, err := do(time.Time{}, &in.Body)
		return Done{w.At}, err
	}, func(_ context.Context, at time.Time, in *operator.Body[B]) (operator.Due, error) {
		w, err := do(at, &in.Body)
		return operator.Due{ID: w.ID, Due: w.At}, err
	})
}

// fact is a call that changes a shared fact as of says.
func fact[B any](s *server, of func(*B) facts.Act) operator.Doer {
	return act(func(at time.Time, b *B) (reconcile.Waiting, error) {
		w, err := s.Keeper.Act(s.site, at, of(b))
		if err != nil {
			err = s.notDone(err)
		}
		return w, err
	})
}

// notDone is the answer for an error of the keeper's on an act.
func (s *server) notDone(err error) error {
	held, another, lack := new(reconcile.HeldError), new(reconcile.HeldByAnotherError), new(reconcile.LackError)
	switch {
	case errors.Is(err, facts.ErrUnknown), errors.Is(err, reconcile.ErrUnknown):
		return unknown()
	case errors.Is(err, facts.ErrAct), errors.Is(err, facts.ErrValue), errors.Is(err, reconcile.ErrOperator),
		errors.Is(err, reconcile.ErrFault):
		return bad(operator.BadBody)
	case errors.Is(err, reconcile.ErrNoFeed):
		return &refusal{status: http.StatusConflict, Reason: noFeed}
	case errors.Is(err, reconcile.ErrPort):
		return &refusal{status: http.StatusConflict, Reason: unknownPort}
	case errors.Is(err, reconcile.ErrOtherPart):
		return &refusal{status: http.StatusConflict, Reason: otherPart}
	case errors.Is(err, facts.ErrTaken):
		return &refusal{status: http.StatusConflict, Reason: "conflict"}
	case errors.As(err, &lack):
		no := &refusal{status: http.StatusBadRequest, Reason: reconcile.NoAct, Enclosures: map[string]string{}}
		for _, name := range lack.Enclosures {
			no.Enclosures[name] = reconcile.NoAct
		}
		return no
	case errors.As(err, &held):
		return &refusal{status: http.StatusConflict, Reason: "site-holds", Enclosures: held.Calls}
	case errors.As(err, &another):
		return &refusal{status: http.StatusConflict, Reason: "held-by-another", HeldBy: another.By}
	case errors.Is(err, reconcile.ErrHalf):
		return &refusal{status: http.StatusConflict, Reason: snapshot.HalfRestored, Enclosures: s.Keeper.Half()}
	}
	return err
}
