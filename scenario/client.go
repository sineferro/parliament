// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/duration"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/timeout"
	"github.com/sineferro/parliament/nodeapi"
)

// What is read of an answer. The largest site's status, with all of its links down and why, is some 25 MB.
const (
	maxAnswer    = 64 << 20
	maxBMCAnswer = 16 << 20
)

// client asks parliament's operator API. Its errors are Failures.
type client struct {
	host, token string
	http        *http.Client
	clock       clock.Clock
}

func dial(cfg Config) (*client, error) {
	host, transport, err := nodeapi.Transport(cfg.Address)
	if err != nil {
		return nil, ErrAddress
	}
	return &client{host: host, token: cfg.Token, clock: cfg.Clock,
		http: &http.Client{Transport: transport, CheckRedirect: stay}}, nil
}

// stay follows no redirect, which would take a login and a body to where it says.
func stay(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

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

func (c *client) status(ctx context.Context) (status, error) {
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
	s := status{now: *w.Now, scale: *w.Scale, lead: time.Duration(*w.Lead), links: w.Facts.Links, valid: *w.Valid,
		why: string(w.Why)}
	return s, json.Unmarshal(body, &s.all)
}

// schedule is the numbers of the acts that are not over.
func (c *client) schedule(ctx context.Context) (ids []int, err error) {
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

func (c *client) get(ctx context.Context, path string, query url.Values, out any) error {
	return c.call(ctx, parliamentTime, "GET "+path, http.MethodGet, path, query, nil, out)
}

// post asks for what wanted says, in the words of a Failure. out is nil for an answer that has no body.
func (c *client) post(ctx context.Context, wanted, path string, body map[string]any, out any) error {
	return c.call(ctx, parliamentTime, wanted, http.MethodPost, path, nil, body, out)
}

func noAnswerTo(path string) error {
	return &Failure{Err: ErrNoAnswer, Wanted: "GET " + path, Had: "none"}
}

func (c *client) call(ctx context.Context, limit time.Duration, wanted, method, path string, query url.Values,
	body map[string]any, out any) error {
	var sent []byte
	if body != nil {
		var err error
		if sent, err = json.Marshal(body); err != nil {
			return err
		}
	}
	u := url.URL{Scheme: "http", Host: c.host, Path: "/v0/" + path, RawQuery: query.Encode()}
	header := http.Header{"Authorization": {"Bearer " + c.token}}
	status, got, err := send(ctx, c.http, c.clock, limit, maxAnswer, method, u.String(), header, sent)
	switch {
	case err == ErrTooBig:
		return &Failure{Err: err, Wanted: wanted, Had: "more than " + strconv.Itoa(maxAnswer>>20) + " MiB"}
	case err != nil:
	case status >= 200 && status < 300:
		if out == nil || json.Unmarshal(got, out) == nil {
			return nil
		}
	case status >= 400:
		var w struct {
			Reason, Enclosure string
			Enclosures        map[string]string
			HeldBy            map[string]string
		}
		_ = json.Unmarshal(got, &w)
		if w.Reason == "" && status >= 500 {
			break
		}
		reason := cmp.Or(w.Reason, strconv.Itoa(status))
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
	return &Failure{Err: ErrNoAnswer, Wanted: wanted, Had: "none"}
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
	ctx, cancel := timeout.With(ctx, base, limit)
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
	got, err = io.ReadAll(io.LimitReader(resp.Body, int64(most)+1))
	if err == nil && len(got) > most {
		err = ErrTooBig
	}
	return resp.StatusCode, got, err
}
