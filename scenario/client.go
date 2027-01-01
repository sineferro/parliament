// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/facts"
)

// What is read of an answer. The largest site's status, with all of its links down and why, is some 25 MB.
const (
	maxAnswer    = 64 << 20
	maxBMCAnswer = 16 << 20
)

// apiClient asks parliament's operator API. Its errors are Failures.
type apiClient struct {
	*client.Client
	clock clock.Clock
}

func dial(cfg Config) (*apiClient, error) {
	at := cfg.Address
	if _, _, err := nodeapi.Transport(at); err != nil {
		return nil, ErrAddress
	}
	if !strings.HasPrefix(at, "unix:") {
		at = "http://" + at
	}
	c, err := client.Dial(client.Config{Address: at,
		Token: func() string { return cfg.Token }, MaxAnswer: maxAnswer, Clock: cfg.Clock})
	if err != nil {
		return nil, ErrAddress
	}
	return &apiClient{c, cfg.Clock}, nil
}

type timeWire struct {
	Now   *time.Time `json:"now"`
	Scale *float64   `json:"scale"`
}

// status is what of parliament's status a scenario uses, and in all the whole of it.
type status struct {
	now   time.Time
	scale float64
	lead  time.Duration
	links []facts.LinkState
	valid bool
	why   string
	all   any
}

func (c *apiClient) status(ctx context.Context) (status, error) {
	var body json.RawMessage
	if err := c.get(ctx, "status", nil, &body); err != nil {
		return status{}, err
	}
	var w struct {
		timeWire
		Lead  *duration.Duration `json:"lead"`
		Facts struct {
			Links []facts.LinkState `json:"links"`
		} `json:"facts"`
		Valid *bool           `json:"valid"`
		Why   json.RawMessage `json:"why"`
	}
	if json.Unmarshal(body, &w) != nil || w.Now == nil || w.Scale == nil || w.Lead == nil || w.Valid == nil {
		return status{}, noAnswerTo("status")
	}
	s := status{now: *w.Now, scale: *w.Scale, lead: w.Lead.Duration, links: w.Facts.Links, valid: *w.Valid,
		why: string(w.Why)}
	return s, json.Unmarshal(body, &s.all)
}

// schedule is the numbers of the acts that are not over.
func (c *apiClient) schedule(ctx context.Context) (ids []int, err error) {
	var w struct {
		Entries *[]struct {
			ID int `json:"id"`
		} `json:"entries"`
	}
	if err := c.get(ctx, "schedule", nil, &w); err != nil {
		return nil, err
	}
	if w.Entries == nil {
		return nil, noAnswerTo("schedule")
	}
	for _, e := range *w.Entries {
		ids = append(ids, e.ID)
	}
	return ids, nil
}

func (c *apiClient) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.call(ctx, parliamentTime, "GET "+path, http.MethodGet, path, query, nil, out)
}

// post asks for what wanted says, in the words of a Failure. out is nil for an answer that has no body.
func (c *apiClient) post(ctx context.Context, wanted, path string, body map[string]any, out any) error {
	return c.call(ctx, parliamentTime, wanted, http.MethodPost, path, nil, body, out)
}

func noAnswerTo(path string) error {
	return &Failure{Err: ErrNoAnswer, Wanted: "GET " + path, Had: "none"}
}

func (c *apiClient) call(ctx context.Context, limit time.Duration, wanted, method, path string, query url.Values,
	body map[string]any, out any) error {
	// The limit is beside that of the scenario, which ctx may have.
	ctx, cancel := clock.WithTimeout(ctx, c.clock, limit)
	defer cancel()
	call := client.Call{Method: method, Path: "/v0/" + path, Query: query}
	if body != nil {
		call.Body = body
	}
	err := c.Do(ctx, call, out)
	no, refused := errors.AsType[*client.Refusal](err)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, bounded.ErrTooLong):
		return &Failure{Err: ErrTooBig, Wanted: wanted, Had: "more than " + strconv.Itoa(maxAnswer>>20) + " MiB"}
	case !refused:
		return &Failure{Err: ErrNoAnswer, Wanted: wanted, Had: "none"}
	}
	var w struct {
		Enclosure  string            `json:"enclosure"`
		Enclosures map[string]string `json:"enclosures"`
		HeldBy     map[string]string `json:"heldBy"`
	}
	_ = no.Read(&w)
	reason := cmp.Or(no.Reason, strconv.Itoa(no.Status))
	var at []string
	if w.Enclosure != "" {
		at = append(at, w.Enclosure)
	}
	for _, name := range slices.Sorted(maps.Keys(w.Enclosures)) {
		at = append(at, name+": "+w.Enclosures[name])
	}
	for _, name := range slices.Sorted(maps.Keys(w.HeldBy)) {
		at = append(at, name+", held by "+w.HeldBy[name])
	}
	f := &Failure{Err: ErrRefused, Wanted: wanted, Had: reason, reason: reason}
	if len(at) > 0 {
		f.Had += " at " + strings.Join(at, ", ")
	}
	return f
}

// reasonOf is why parliament refused, "" for any other error.
func reasonOf(err error) string {
	var f *Failure
	if errors.As(err, &f) {
		return f.reason
	}
	return ""
}

// send sends one request and reads its answer, giving up after limit with a context.DeadlineExceeded, and with ErrTooBig after
// most bytes. The status is there where an answer began.
func send(ctx context.Context, c *http.Client, base clock.Clock, limit time.Duration, most int, method, url string,
	header http.Header, body []byte) (status int, got []byte, err error) {
	ctx, cancel := clock.WithTimeout(ctx, base, limit)
	defer cancel()
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = context.DeadlineExceeded
		}
	}()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header = header
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	got, err = bounded.Read(resp.Body, int64(most))
	if errors.Is(err, bounded.ErrTooLong) {
		err = ErrTooBig
	}
	return resp.StatusCode, got, err
}
