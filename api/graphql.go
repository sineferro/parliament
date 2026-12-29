// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/flightpath/operator"

	"github.com/sineferro/parliament/graph"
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
	mistakes, are := errors.AsType[graph.Mistakes](err)
	switch {
	case err != nil && client.Err() != nil: // by the end of the site too. Else nobody is there to read this
		return answered{}, &refusal{status: http.StatusServiceUnavailable, Reason: "stopping"}
	case are:
		return answered{}, &refusal{status: http.StatusBadRequest, Reason: badQuestion, Errors: mistakes}
	case errors.Is(err, graph.ErrDeep):
		return answered{}, bad(tooDeep)
	case errors.Is(err, graph.ErrMuch):
		return answered{}, bad(tooMuch)
	}
	return answered{data, moment{s.run, s.Timing.Now(), seq}}, err
}

const (
	graphqlPath = "/v0/graphql"
	graphqlType = "application/graphql-response+json"
	jsonType    = "application/json"
)

// handler serves the API, with the form that GraphQL has over HTTP where a question is asked: a refusal has errors, and the
// type of an answer is GraphQL's own for a client that wants it.
func (s *server) handler() http.Handler {
	api := s.gate(s.api().Handler(s.Token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == graphqlPath {
			w = &inGraphQL{ResponseWriter: w, own: wantsGraphQL(strings.Join(r.Header.Values("Accept"), ","))}
		}
		api.ServeHTTP(w, r)
	})
}

// wantsGraphQL says whether a client names GraphQL's type, and wants JSON's no more than that.
func wantsGraphQL(accept string) bool {
	its, plain, closest := 0., 0., 0
	for one := range strings.SplitSeq(accept, ",") {
		name, with, err := mime.ParseMediaType(one)
		if err != nil {
			continue
		}
		q := 1.
		if text, is := with["q"]; is {
			q, _ = strconv.ParseFloat(text, 64) //nolint:errcheck // 0 for none
		}
		if name == graphqlType {
			its = q
		}
		if close := 1 + slices.Index([]string{"*/*", "application/*", jsonType}, name); close > closest {
			plain, closest = q, close
		}
	}
	return its > 0 && its >= plain
}

type inGraphQL struct {
	http.ResponseWriter
	own     bool // answer with GraphQL's type
	refused bool
}

// Unwrap is for http.ResponseController, by which a body has its time.
func (w *inGraphQL) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *inGraphQL) WriteHeader(status int) {
	w.refused = status >= http.StatusBadRequest
	if h := w.Header(); w.own && h.Get("Content-Type") != "" {
		h.Set("Content-Type", graphqlType)
	}
	w.ResponseWriter.WriteHeader(status)
}

// Write is given a refusal whole, as every answer. Those that no call makes have a reason alone.
func (w *inGraphQL) Write(b []byte) (int, error) {
	if !w.refused {
		return w.ResponseWriter.Write(b)
	}
	var no refusal
	if err := json.Unmarshal(b, &no); err != nil {
		return 0, err
	}
	if no.Errors == nil {
		no.Errors = graph.Mistakes{{Message: inWords(no.Reason)}}
	}
	return len(b), json.NewEncoder(w.ResponseWriter).Encode(no)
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
