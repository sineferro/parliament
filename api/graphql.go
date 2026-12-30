// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/libhootl/api/gqlguard"
	"github.com/sineferro/libhootl/api/operator"
)

// The reasons of a question that is not answered.
const (
	graphqlOff  = "graphql-off"
	badQuestion = "bad-question"
	tooDeep     = "too-deep"
	tooMuch     = "too-much"
)

// questionBody has the members that clients of GraphQL send.
type questionBody struct {
	Query         string         `json:"query" doc:"The question, in the language of GraphQL."`
	OperationName string         `json:"operationName,omitempty" doc:"The operation to answer, where the question has several."`
	Variables     map[string]any `json:"variables,omitempty" doc:"The values of the variables of the question, by name."`
	Extensions    map[string]any `json:"extensions,omitempty" doc:"What a client says beside that. Nothing is done with it."`
}

// answered has no members but those that GraphQL has for an answer.
type answered struct {
	Data       json.RawMessage `json:"data" doc:"The answer, in the form of the question."`
	Extensions moment          `json:"extensions" doc:"What all of the answer is of."`
}

func (answered) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["data"].Type = huma.TypeObject
	return s
}

// moment is what the site has beside its facts.
type moment struct {
	Run string    `json:"run" doc:"The run that 'seq' is of."`
	Now time.Time `json:"now" doc:"The site's time."`
	Seq uint64    `json:"seq" doc:"The number of the newest event in the answer, as an 'after' for the changes."`
}

func (s *server) graphql(client context.Context, in *operator.Body[questionBody]) (answered, error) {
	if s.graph == nil {
		return answered{}, &refusal{status: http.StatusNotFound, Reason: graphqlOff}
	}
	data, seq, err := s.graph.Ask(client, in.Body.Query, in.Body.OperationName, in.Body.Variables)
	mistakes, are := errors.AsType[gqlguard.Mistakes](err)
	switch {
	case err != nil && client.Err() != nil: // by the end of the site too. Else nobody is there to read this
		return answered{}, &refusal{status: http.StatusServiceUnavailable, Reason: "stopping"}
	case are:
		return answered{}, &refusal{status: http.StatusBadRequest, Reason: badQuestion, Errors: mistakes}
	case errors.Is(err, gqlguard.ErrDeep):
		return answered{}, bad(tooDeep)
	case errors.Is(err, gqlguard.ErrMuch):
		return answered{}, bad(tooMuch)
	}
	return answered{data, moment{s.Log.Run(), s.Timing.Now(), seq}}, err
}

const (
	graphqlPath = "/v0/graphql"
	jsonType    = "application/json"
)

// handler serves the API, with the form that GraphQL has over HTTP where a question is asked.
func (s *server) handler(t operator.Tokens) http.Handler {
	t.Reader = s.ForReader
	api := s.api().Handler(t)
	questions := gqlguard.OverHTTP(api, nil)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == graphqlPath {
			questions.ServeHTTP(w, r)
			return
		}
		api.ServeHTTP(w, r)
	})
}

// inGraphQL gives a refusal its errors.
func inGraphQL(no huma.StatusError) any {
	is, own := no.(*refusal)
	if !own {
		of := no.(operator.Refusal)
		is = &refusal{Reason: of.Reason, Detail: of.Detail}
	}
	if is.Errors == nil {
		is.Errors = gqlguard.Mistakes{{Message: inWords(is.Reason)}}
	}
	return is
}

func inWords(reason string) string {
	switch reason {
	case operator.TooLarge:
		return "The body has more than 65536 bytes."
	case operator.NoMethod:
		return "A question is asked by POST."
	}
	return cmp.Or(reasonTexts[reason], "It is a fault of parliament itself.")
}
