// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/timing"
)

// Path is where the API of a part has the calls that only the site above it makes. They are between two programs of one release,
// and no contract.
const Path = "/v0/part/"

// MaxAnswer is the most bytes that one of them is answered with: about all machines, or the snapshot of one.
const MaxAnswer = 64 << 20

// The longest that a part may take for a call, beside the usual: for one that asks all its nodes or one that is slow, and for one
// that waits for a node to start.
const (
	longest  = 30 * time.Second
	starting = 5 * time.Minute
)

// What goes over some of them.
type (
	// Asked is for what happened since a mark.
	Asked struct {
		Since reconcile.Mark    `json:"since" doc:"How far the last went."`
		Told  uint64            `json:"told" doc:"The told of the last."`
		Wait  duration.Duration `json:"wait" doc:"How long to wait for something new."`
	}
	// Checked is the nodes that refused a scale, by enclosure.
	Checked struct {
		Refused map[string]RefusedScale `json:"refused" doc:"By enclosure, how its node refused."`
	}
	// RefusedScale is how one did.
	RefusedScale struct {
		Status int    `json:"status" doc:"The status."`
		Reason string `json:"reason" doc:"The word for it."`
	}
	// Recorded is how the enclosures are reached.
	Recorded struct {
		Records []fleet.Record `json:"records" doc:"How each enclosure is reached."`
	}
	// ForWhom is whether what is asked is for a token that may only read.
	ForWhom struct {
		Reader bool `json:"reader" doc:"Whether it may only read."`
	}
	// Started is the enclosure whose node is to run.
	Started struct {
		Enclosure string `json:"enclosure" doc:"The enclosure whose node it is."`
	}
)

// Client is a Program that serves its API somewhere else.
type Client struct {
	place beside.Place
	clock clock.Clock

	mu  sync.Mutex
	api *client.Client // nil before the first call and after one that failed, as the files of place may be others by then
}

// At is the program at a place.
func At(place beside.Place, by clock.Clock) *Client { return &Client{place: place, clock: by} }

func (c *Client) dial() (*client.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.api == nil {
		at, err := c.place.Access()
		if err != nil {
			return nil, err
		}
		c.api, err = client.Dial(client.Config{Address: at.Address, Token: at.Token, TLS: at.TLS, MaxAnswer: MaxAnswer,
			Clock: c.clock})
		if err != nil {
			return nil, err
		}
	}
	return c.api, nil
}

// failed has the next call read the files again.
func (c *Client) failed(api *client.Client) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.api == api {
		c.api = nil
	}
	api.Close()
}

// post makes one call.
func post[T any](ctx context.Context, c *Client, name string, limit time.Duration, body any) (answer T, err error) {
	api, err := c.dial()
	if err != nil {
		return answer, err
	}
	err = api.Do(ctx, client.Call{Method: "POST", Path: Path + name, Body: body, Limit: limit}, &answer)
	if err != nil {
		c.failed(api)
	}
	return answer, err
}

// Tell is that of Program.
func (c *Client) Tell(ctx context.Context, w reconcile.Word) error {
	_, err := post[struct{}](ctx, c, "tell", 0, w)
	return err
}

// News is that of Program.
func (c *Client) News(ctx context.Context, since reconcile.Mark, told uint64, wait time.Duration) (reconcile.Report, error) {
	return post[reconcile.Report](ctx, c, "news", 0, Asked{since, told, duration.Of(wait)})
}

// Check is that of Program.
func (c *Client) Check(ctx context.Context) (all []error, err error) {
	is, err := post[Checked](ctx, c, "check", longest, struct{}{})
	for _, name := range slices.Sorted(maps.Keys(is.Refused)) {
		no := is.Refused[name]
		all = append(all, &timing.RefusedError{Enclosure: name, Refusal: &nodeapi.Refusal{Status: no.Status, Reason: no.Reason}})
	}
	return all, err
}

// Node is that of Program.
func (c *Client) Node(ctx context.Context, n NodeCall) (NodeAnswer, error) {
	return post[NodeAnswer](ctx, c, "node", longest, n)
}

// Know is that of Program.
func (c *Client) Know(ctx context.Context, o reconcile.Operator) (reconcile.Known, error) {
	return post[reconcile.Known](ctx, c, "know", 0, o)
}

// Give is that of Program.
func (c *Client) Give(ctx context.Context, g reconcile.Given) (reconcile.GivenOutcome, error) {
	return post[reconcile.GivenOutcome](ctx, c, "give", longest, g)
}

// Stand is that of Program.
func (c *Client) Stand(ctx context.Context, s reconcile.Stand) (reconcile.Stood, error) {
	return post[reconcile.Stood](ctx, c, "stand", longest, s)
}

// Start is that of Program.
func (c *Client) Start(ctx context.Context, enclosure string) error {
	_, err := post[struct{}](ctx, c, "start", starting, Started{enclosure})
	return err
}

// Clocks is that of Program.
func (c *Client) Clocks(ctx context.Context, reader bool) (json.RawMessage, error) {
	return post[json.RawMessage](ctx, c, "clocks", 0, ForWhom{reader})
}

// Records is that of Program.
func (c *Client) Records(ctx context.Context) ([]fleet.Record, error) {
	is, err := post[Recorded](ctx, c, "records", 0, struct{}{})
	return is.Records, err
}
