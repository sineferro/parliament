// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/reconcile"
)

const (
	clockLimit = 5 * time.Second // for all that one BMC is asked
	maxAnswer  = 1 << 20
)

// shown is what one controller's clock shows, and how far that is ahead of site time, or why it cannot be read.
type shown struct {
	Enclosure  string             `json:"enclosure" doc:"The enclosure that it is in."`
	Controller string             `json:"controller,omitempty" doc:"The controller, by its Redfish or its node's name for it."`
	Now        string             `json:"now,omitempty" doc:"What the clock shows, which is not site time." format:"date-time"`
	Ahead      *duration.Duration `json:"ahead,omitempty" doc:"How far it is ahead of site time, as '-1m30s' for behind."`
	Reason     string             `json:"reason,omitempty" doc:"Why it [cannot be read](../guides/operator.md#the-bmcs-clocks)."`
}

type clocks struct {
	Now    time.Time `json:"now" doc:"The site's time after the last was read. Each 'ahead' is of when that clock was."`
	Clocks []shown   `json:"clocks" doc:"The clock of each controller, by the enclosures."`
}

// Why a clock cannot be read.
const (
	notJoined = "not-joined" // no node of the enclosure is there to be asked
	noAnswer  = "no-answer"  // as from a BMC without power
	noClock   = "no-clock"   // it answered, and not with a date
	absent    = nodeapi.ClockAbsent
)

// clocks reads the clock of every controller, all enclosures at once, // for a reader as attached does.
func (s *server) clocks(ctx context.Context, reader bool) clocks {
	state, records := s.Keeper.State(), s.Records()
	records = slices.DeleteFunc(slices.Clone(records), func(r fleet.Record) bool { return s.inPart(r.Name) })
	all := make([][]shown, len(records))
	var wg sync.WaitGroup
	for i, r := range records {
		switch {
		case state.Enclosures[r.Name].State != reconcile.Joined:
			all[i] = []shown{{Enclosure: r.Name, Reason: notJoined}}
		case r.Attached:
			wg.Go(func() { all[i] = s.attached(ctx, r.Name, reader) })
		default:
			wg.Go(func() { all[i] = s.controllers(ctx, r, reader) })
		}
	}
	across := s.clocksAcross(ctx, state, reader)
	wg.Wait()
	shows := slices.Concat([]shown{}, slices.Concat(all...), across)
	slices.SortStableFunc(shows, func(a, b shown) int { return strings.Compare(a.Enclosure, b.Enclosure) })
	return clocks{s.Timing.Now(), shows}
}

// attached reads the clocks through the node, as its BMC may be out of reach from here, or not be known.
func (s *server) attached(ctx context.Context, enclosure string, reader bool) (all []shown) {
	ctx, cancel := clock.WithTimeout(ctx, s.Clock, clockLimit)
	defer cancel()
	asked := s.Timing.Now()
	clocks, err := s.BMCClocks(ctx, enclosure, reader)
	now := asked.Add(s.Timing.Now().Sub(asked) / 2)
	var refusal *nodeapi.Refusal
	switch {
	case errors.Is(err, nodeapi.ErrNoReadToken):
		return []shown{{Enclosure: enclosure, Reason: reconcile.NoReadToken}}
	case reader && errors.Is(err, nodeapi.ErrToken):
		return []shown{{Enclosure: enclosure, Reason: reconcile.ReadTokenRefused}}
	case err != nil && !errors.As(err, &refusal):
		return []shown{{Enclosure: enclosure, Reason: noAnswer}}
	case len(clocks) == 0:
		return []shown{{Enclosure: enclosure, Reason: noClock}}
	}
	for _, c := range clocks {
		one := shown{Enclosure: enclosure, Controller: c.Controller, Reason: noClock}
		switch c.Reason {
		case "":
			one = showing(enclosure, c.Controller, c.Now, now)
		case absent:
			one.Reason = absent
		}
		all = append(all, one)
	}
	return all
}

// silent is a BMC that parliament cannot reach. Its node knows whether it is out, and has a time of its own to say so, as the
// BMC may have taken up all that it had.
func (s *server) silent(ctx context.Context, enclosure string, reader bool) shown {
	ctx, cancel := clock.WithTimeout(ctx, s.Clock, clockLimit)
	defer cancel()
	clocks, err := s.BMCClocks(ctx, enclosure, reader)
	if err == nil && slices.ContainsFunc(clocks, func(c nodeapi.ControllerClock) bool {
		return c.Controller == nodeapi.BMC && c.Reason == absent
	}) {
		return shown{Enclosure: enclosure, Controller: nodeapi.BMC, Reason: absent}
	}
	return shown{Enclosure: enclosure, Reason: noAnswer}
}

func showing(enclosure, controller string, shows, now time.Time) shown {
	ahead := duration.Of(shows.Sub(now).Round(time.Millisecond))
	return shown{Enclosure: enclosure, Controller: controller, Now: shows.Format(time.RFC3339Nano), Ahead: &ahead}
}

func (s *server) controllers(whole context.Context, r fleet.Record, reader bool) (all []shown) {
	ctx, cancel := clock.WithTimeout(whole, s.Clock, clockLimit)
	defer cancel()
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // a BMC signs its own
	defer transport.CloseIdleConnections()
	// A redirect would take the login to where it says.
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c := &http.Client{Transport: transport, CheckRedirect: stay}
	// Once for all addresses, or a node that hangs would take its time for each.
	silent := sync.OnceValue(func() shown { return s.silent(whole, r.Name, reader) })
	for _, b := range r.BMCs {
		var list struct {
			Members []struct {
				ID string `json:"@odata.id"`
			}
		}
		switch word := get(ctx, c, b, "/redfish/v1/Managers", &list); {
		case word == noAnswer:
			all = append(all, silent())
			continue
		case word != "" || len(list.Members) == 0:
			all = append(all, shown{Enclosure: r.Name, Reason: noClock})
			continue
		}
		for _, m := range list.Members {
			all = append(all, s.controller(ctx, c, r.Name, b, m.ID))
		}
	}
	return all
}

func (s *server) controller(ctx context.Context, c *http.Client, enclosure string, b fleet.BMC, id string) shown {
	one := shown{Enclosure: enclosure, Controller: path.Base(id)}
	var manager struct{ DateTime, DateTimeLocalOffset string }
	asked := s.Timing.Now()
	if one.Reason = get(ctx, c, b, id, &manager); one.Reason != "" {
		return one
	}
	now := asked.Add(s.Timing.Now().Sub(asked) / 2)
	shows, err := time.Parse(time.RFC3339, manager.DateTime)
	if err != nil {
		// Some leave the offset out of the date and give it only beside it.
		if shows, err = time.Parse(time.RFC3339, manager.DateTime+manager.DateTimeLocalOffset); err != nil {
			one.Reason = noClock
			return one
		}
	}
	return showing(enclosure, one.Controller, shows, now)
}

// get reads a Redfish resource, or gives the word for why it cannot be read.
func get(ctx context.Context, c *http.Client, b fleet.BMC, id string, into any) string {
	if !strings.HasPrefix(id, "/") {
		return noClock
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+b.Redfish+id, nil)
	if err != nil {
		return noClock
	}
	req.SetBasicAuth(b.User, b.Password)
	res, err := c.Do(req)
	if err != nil {
		return noAnswer
	}
	defer res.Body.Close()
	body, err := bounded.Read(res.Body, maxAnswer)
	switch {
	case err != nil && !errors.Is(err, bounded.ErrTooLong):
		return noAnswer
	case err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(body, into) != nil:
		return noClock
	}
	return ""
}
