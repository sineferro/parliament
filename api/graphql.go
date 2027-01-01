// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/sineferro/libhootl/api/gqlcall"
	"github.com/sineferro/libhootl/api/operator"
)

func (s *server) question(client context.Context, text, operation string,
	variables map[string]any) (json.RawMessage, gqlcall.Moment,
	error) {
	data, seq, err := s.graph.Ask(client, text, operation, variables)
	return data, gqlcall.Moment{Run: s.Log.Run(), Now: s.Timing.Now(), Seq: seq}, err
}

// questions is the calls that ask in GraphQL.
func (s *server) questions() []operator.Call {
	c := gqlcall.Config{
		Group: groupSite, Summary: "Ask what hangs on what",
		Text: "Answers a question in [GraphQL](../guides/operator.md#questions-in-graphql) about the structure of the " +
			"site and the shared facts. [The schema](schema.graphql) has what can be asked. Nothing can be changed.\n\n" +
			"All of an answer is of one moment, which is in `extensions`, but for the BMCs, which are those of now. " +
			"As in the status, a fact may have changed here up to the `lead` before its instant. There is an answer to the " +
			"whole question or a refusal, which has `errors` as GraphQL has them beside its `reason`. Both are of the type " +
			"`application/graphql-response+json` for a client that accepts that and does not prefer `application/json`.",
		Example: `{"query": "{feed(name: \"whip-1\") {on powers {name}}}"}`,
	}
	if s.graph != nil {
		c.Ask = s.question
	}
	return gqlcall.Calls(c)
}

// handler serves the API, with the form that GraphQL has over HTTP where a question is asked.
func (s *server) handler(t operator.Tokens) http.Handler {
	t.Reader = s.ForReader
	return s.withPart(gqlcall.Handler(s.api().Handler(t)), t)
}
