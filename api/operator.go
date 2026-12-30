// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
)

type operateBody struct {
	Enclosures []string        `json:"enclosures" doc:"The enclosures to give it to, each once." minItems:"1" uniqueItems:"true"`
	Body       json.RawMessage `json:"body,omitzero" doc:"The act's body, as tyto has it, or else '{}'."`
}

func (operateBody) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["body"].Type = huma.TypeObject
	return s
}

type operated struct {
	Done
	Enclosures map[string]reconcile.Outcome `json:"enclosures" doc:"What became of it at each."`
}

type operateIn struct {
	ID   string `path:"id" doc:"The operation id of the act in tyto's operator API."`
	Body operateBody
}

// ask gives enclosures a question for their nodes.
func (s *server) ask(ctx context.Context, in *operator.Body[operateBody]) (operated, error) {
	if !operator.MayDoEverything(ctx) {
		all, at, err := s.Keeper.QuestionAsReader(ctx, in.Body.Enclosures, in.Body.body())
		if err != nil {
			return operated{}, s.notDone(err)
		}
		return operated{Done{at}, all}, nil
	}
	return s.operate(ctx, &operateIn{ID: nodeapi.Question, Body: in.Body})
}

// operate gives enclosures an act of their nodes' own API.
func (s *server) operate(_ context.Context, in *operateIn) (operated, error) {
	w, all, err := s.give(time.Time{}, in)
	return operated{Done{w.At}, all}, err
}

func (s *server) operateLater(_ context.Context, at time.Time, in *operateIn) (operator.Due, error) {
	w, _, err := s.give(at, in)
	return operator.Due{ID: w.ID, Due: w.At}, err
}

func (b operateBody) body() json.RawMessage {
	if b.Body == nil {
		return json.RawMessage("{}")
	}
	return b.Body
}

func (s *server) give(at time.Time, in *operateIn) (reconcile.Waiting, map[string]reconcile.Outcome, error) {
	w, all, err := s.Keeper.Operate(s.site, at,
		reconcile.Operator{Enclosures: in.Body.Enclosures, Act: in.ID, Body: in.Body.body()})
	if err != nil {
		err = s.notDone(err)
	}
	return w, all, err
}

func (s *server) read(ctx context.Context, in *ofRead) (json.RawMessage, error) {
	answer, not, err := s.Keeper.Read(ctx, in.Enclosure, in.ID, in.rest.Encode(), !operator.MayDoEverything(ctx))
	switch {
	case err != nil:
		return nil, s.notDone(err)
	case not.Done:
		return answer, nil
	}
	status := http.StatusBadGateway
	switch not.Reason {
	case reconcile.NoAct:
		status, not.Reason = http.StatusNotFound, operator.NoRoute
	case reconcile.NotJoined, reconcile.NoReadToken:
		status = http.StatusConflict
	}
	return nil, &refusal{status: cmp.Or(not.Status, status), Reason: cmp.Or(not.Reason, "refused"), Enclosure: in.Enclosure}
}
