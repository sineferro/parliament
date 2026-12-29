// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/flightpath/operator"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/reconcile"
)

const (
	readOnly   = "read-only"
	forReaders = "x-read-only-token" // in the document, whether a call is for a token that may only read, as in tyto's
)

// everythingKey marks, in its context, a request that bears the admin's token. One without it is a reader's.
type everythingKey struct{}

func mayDoEverything(ctx context.Context) bool { return ctx.Value(everythingKey{}) != nil }

// gate has routes, which take the admin's token alone, take those of the readers too.
func (s *server) gate(routes http.Handler) http.Handler {
	admin := sha256.Sum256([]byte(s.Token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, given, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(given)) // so that the time tells no length either
		is := subtle.ConstantTimeCompare(got[:], admin[:])
		bears := strings.EqualFold(scheme, "Bearer") && given != ""
		reads := 0
		if s.ReadTokens != nil && bears && is == 0 { // so that a file that hangs or is long holds up its own tokens alone
			for _, token := range s.ReadTokens() { // all of them, as the time would tell which it was
				one := sha256.Sum256([]byte(token))
				reads |= subtle.ConstantTimeCompare(got[:], one[:])
			}
		}
		ctx := r.Context()
		if bears && is == 1 {
			ctx = context.WithValue(ctx, everythingKey{}, true)
		} else if reads == 1 && s.ForReader != nil {
			ctx = s.ForReader(ctx)
		}
		r = r.Clone(ctx)
		if bears && is|reads == 1 {
			r.Header.Set("Authorization", "Bearer "+s.Token)
		}
		routes.ServeHTTP(w, r)
	})
}

// gated is the calls for flightpath, where those that are not for readers refuse these before they read a body.
func gated(calls []call) []operator.Call {
	all := make([]operator.Call, len(calls))
	for i, c := range calls {
		if !c.Readers {
			do := c.Do
			c.Refuses = append(slices.Clone(c.Refuses), refuses(map[int][]string{http.StatusForbidden: {readOnly}}, nil)...)
			c.Do = func(a *operator.API, op huma.Operation) {
				op.Middlewares = append(op.Middlewares, adminAlone(c.ReadersID))
				do(a, op)
			}
		}
		all[i] = c.Call
	}
	return all
}

// adminAlone refuses a reader, but for the id in the path that is for readers, "" for none.
func adminAlone(but string) func(huma.Context, func(huma.Context)) {
	return func(c huma.Context, next func(huma.Context)) {
		if mayDoEverything(c.Context()) || but != "" && c.Param("id") == but {
			next(c)
			return
		}
		c.SetHeader("Content-Type", jsonType)
		c.SetStatus(http.StatusForbidden)
		json.NewEncoder(c.BodyWriter()).Encode(operator.Refusal{Reason: readOnly}) //nolint:errcheck // the client may have gone
	}
}

// stateForReaders leaves the seed out too: who knows it can work out the token of every session of the node's Redfish.
func stateForReaders(state reconcile.State) reconcile.State {
	all := make(map[string]reconcile.Enclosure, len(state.Enclosures))
	for name, e := range state.Enclosures {
		e.Seed = ""
		e.Differs = slices.Clone(e.Differs)
		for i, d := range e.Differs {
			if reconcile.Secretive(d.Key) {
				e.Differs[i].Has, e.Differs[i].Wants = "", ""
			}
		}
		all[name] = e
	}
	state.Enclosures = all
	return state
}

// networksForReaders leaves out what is for people, as that may name the file of a key or a token.
func networksForReaders(networks map[string]fabrics.Status) map[string]fabrics.Status {
	all := make(map[string]fabrics.Status, len(networks))
	for name, n := range networks {
		n.Error, n.Trouble = "", ""
		all[name] = n
	}
	return all
}

// forReader changes events that are the caller's own. A dropped act has its body, which may have a password.
func forReader(evs []events.Event) {
	for i := range evs {
		e := &evs[i]
		e.Error = ""
		if e.Kind == events.Dropped || reconcile.Secretive(e.Key) {
			e.Value = ""
		}
	}
}
