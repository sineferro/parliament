// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/operator"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/parts"
	"github.com/sineferro/parliament/reconcile"
)

// Sizes of the bodies of the calls of the site above, which are an API of their own, as the document of the other has none of it.
const (
	maxWord = 64 << 20 // the facts of a part and the inputs of 4096 machines
	maxNode = nodeapi.MaxAnswer + 1<<16
)

type nothing struct{}

// partRefusal is a refusal of those calls. Expected is of one that is out of step.
type partRefusal struct {
	status   int
	Reason   string `json:"reason" doc:"Why it came to nothing."`
	Detail   string `json:"detail,omitempty" doc:"What is wrong, for a person."`
	Expected uint64 `json:"expected,omitempty" doc:"The number that the next word is to have."`
	Cause    string `json:"cause,omitempty" doc:"Why a node did not start."`
	Address  string `json:"address,omitempty" doc:"The address that it cannot have."`
}

func (r *partRefusal) Error() string  { return "api: " + r.Reason }
func (r *partRefusal) GetStatus() int { return r.status }

// partAPI is the calls of the site above.
func (s *server) partAPI() *operator.API {
	return operator.New(operator.Config{
		Info:   huma.Info{Title: "parliament part API", Version: "v0", Description: "What a site asks of a part of it."},
		Token:  "The token of the part.",
		Groups: []*huma.Tag{{Name: "Part"}}, Calls: s.partCalls(), ReadOnly: reasonTexts[operator.ReadOnly],
		Refusal: partRefusal{}, Refuse: s.refusePart,
		Write: func(w io.Writer, v any) error { return json.NewEncoder(w).Encode(v) },
	})
}

func (s *server) refusePart(err error) huma.StatusError {
	if no, is := errors.AsType[*partRefusal](err); is {
		return no
	}
	if wrong, is := errors.AsType[driven.WrongNumber](err); is {
		return &partRefusal{status: http.StatusConflict, Reason: driven.OutOfStep, Expected: wrong.Expected}
	}
	if errors.Is(err, reconcile.ErrOtherFiles) || errors.Is(err, facts.ErrUnknown) || errors.Is(err, facts.ErrAct) ||
		errors.Is(err, facts.ErrValue) {
		return &partRefusal{status: http.StatusConflict, Reason: beside.OtherFiles}
	}
	if errors.Is(err, parts.ErrOtherParent) {
		return &partRefusal{status: http.StatusConflict, Reason: beside.OtherParent}
	}
	no := s.refuse(err)
	if r, is := no.(*refusal); is {
		return &partRefusal{status: r.status, Reason: r.Reason, Cause: r.Cause, Address: r.Address}
	}
	return no
}

// ofSite is a call that the site makes. do is not called in a parliament that is no part.
func ofSite[B, O any](s *server, name, example string, size int64, do func(context.Context, *B) (O, error)) operator.Call {
	return operator.Call{
		Method: "POST", Path: parts.Path + name, ID: "part-" + name, Group: "Part", Summary: name, Text: "Is for the site above.",
		Example: example, Size: size, Else: "As the part has it.",
		Refuses: refuses(map[int][]string{http.StatusBadRequest: {"bad-body"}, http.StatusConflict: {driven.Free}},
			map[string]string{driven.Free: "This is no part of a site, and takes nothing of one above it."}),
		Do: operator.Gives(func(ctx context.Context, in *operator.Body[B]) (answer O, err error) {
			if s.Part == nil {
				return answer, &partRefusal{status: http.StatusConflict, Reason: driven.Free}
			}
			return do(ctx, &in.Body)
		}),
	}
}

func (s *server) partCalls() []operator.Call {
	const act = `{"enclosures": ["a"], "act": "machine-button", "body": {"computer": "server"}}`
	const noMark = `{"run": "", "events": 0, "learnt": 0, "machines": 0, "up": false}`
	return []operator.Call{
		ofSite(s, "tell", `{"number": 1}`, maxWord, func(_ context.Context, w *reconcile.Word) (nothing, error) {
			return nothing{}, s.Part.Tell(*w)
		}),
		ofSite(s, "news", `{"since": `+noMark+`, "told": 0, "wait": "0s"}`, 0,
			func(ctx context.Context, b *parts.Asked) (reconcile.Report, error) {
				return s.Part.News(ctx, b.Since, b.Told, b.Wait.Duration), nil
			}),
		ofSite(s, "check", `{}`, 0, func(ctx context.Context, _ *nothing) (is parts.Checked, err error) {
			all, err := s.Part.Check(ctx)
			is.Refused = map[string]parts.RefusedScale{}
			for _, no := range all {
				is.Refused[no.Enclosure] = parts.RefusedScale{Status: no.Refusal.Status, Reason: no.Refusal.Reason}
			}
			return is, err
		}),
		ofSite(s, "node", `{"enclosure": "a", "method": "status"}`, maxNode,
			func(ctx context.Context, c *parts.NodeCall) (parts.NodeAnswer, error) {
				return s.Part.Node(ctx, *c), nil
			}),
		ofSite(s, "stand", `{"do": "hold"}`, maxWord, func(ctx context.Context, b *reconcile.Stand) (reconcile.Stood, error) {
			return s.Part.Stand(ctx, *b), nil
		}),
		ofSite(s, "know", act, 2*maxOperated, func(ctx context.Context, o *reconcile.Operator) (reconcile.Known, error) {
			return s.Part.Know(ctx, *o), nil
		}),
		ofSite(s, "give", `{"at": "2030-01-01T00:00:00Z", "operator": `+act+`}`, 2*maxOperated,
			func(_ context.Context, g *reconcile.Given) (reconcile.GivenOutcome, error) {
				return s.Part.Give(s.site, *g), nil
			}),
		ofSite(s, "start", `{"enclosure": "a"}`, 0, func(ctx context.Context, b *parts.Started) (nothing, error) {
			return nothing{}, s.start(ctx, &operator.Body[nodeBody]{Body: nodeBody(*b)})
		}),
		ofSite(s, "clocks", `{"reader": false}`, 0, func(ctx context.Context, b *parts.ForWhom) (clocks, error) {
			return s.clocks(ctx, b.Reader), nil
		}),
		ofSite(s, "records", `{}`, 0, func(context.Context, *nothing) (parts.Recorded, error) {
			return parts.Recorded{Records: s.Records()}, nil
		}),
	}
}

// ownActs is what a part takes of anybody, as it is of its nodes alone. All else that changes something is the site's.
var ownActs = []string{"operator-act", "operator-graphql", "graphql", "enclosures-start"}

// drivenCalls has a part refuse the others, and says so of each.
func (s *server) drivenCalls(all []operator.Call) []operator.Call {
	for i, c := range all {
		if c.Method != http.MethodPost || slices.Contains(ownActs, c.ID) {
			continue
		}
		all[i].Refuses = append(slices.Clone(c.Refuses), refuses(map[int][]string{http.StatusConflict: {driven.Driven}}, nil)...)
		if s.Part == nil {
			continue
		}
		all[i].Do = func(a *operator.API, op huma.Operation) {
			op.Middlewares = append(slices.Clone(op.Middlewares), func(c huma.Context, _ func(huma.Context)) {
				c.SetHeader("Content-Type", "application/json")
				c.SetStatus(http.StatusConflict)
				_ = json.NewEncoder(c.BodyWriter()).Encode(refusal{Reason: driven.Driven})
			})
			c.Do(a, op)
		}
	}
	return all
}

// withPart serves the calls of parts.Path beside the others.
func (s *server) withPart(others http.Handler, t operator.Tokens) http.Handler {
	part := s.partAPI().Handler(t)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, parts.Path) {
			part.ServeHTTP(w, r)
			return
		}
		others.ServeHTTP(w, r)
	})
}

func (s *server) inPart(enclosure string) bool { return s.Cut != nil && s.Cut.Of(enclosure) != "" }

// clocksAcross has each part read the clocks of its controllers, which it is nearer to.
func (s *server) clocksAcross(ctx context.Context, state reconcile.State, reader bool) (all []shown) {
	if s.Cut == nil {
		return nil
	}
	not := func(part, why string) {
		for _, name := range slices.Sorted(maps.Keys(s.Plan.Enclosures)) {
			if s.Cut.Of(name) == part {
				all = append(all, shown{Enclosure: name, Reason: why})
			}
		}
	}
	for part, answer := range s.Parts.Clocks(ctx, reader) {
		var is clocks
		switch {
		case state.Parts[part].State == reconcile.Unknown:
			not(part, reconcile.PartUnknown)
		case json.Unmarshal(answer, &is) != nil:
			not(part, noAnswer)
		default:
			all = append(all, is.Clocks...)
		}
	}
	slices.SortStableFunc(all, func(a, b shown) int { return strings.Compare(a.Enclosure, b.Enclosure) })
	return all
}
