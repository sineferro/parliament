// SPDX-License-Identifier: BSD-3-Clause

// Package api serves the operator API of a running site: its facts, enclosures, events and time, and hands on to a node
// what is of its own operator API.
package api

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/flightpath/operator"
	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/graph"
	"github.com/sineferro/parliament/internal/timeout"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
	"github.com/sineferro/parliament/timing"
)

const (
	headerLimit = 10 * time.Second // the wall's, as net/http has no other
	idleLimit   = 2 * time.Minute  // the same, of a connection between two requests
	grace       = 2 * time.Second  // for the requests under way when the site goes
)

// Config is the running site that the API is of.
type Config struct {
	Name, Token string
	// ReadTokens is those that may only read, as they are now, nil for none.
	ReadTokens func() []string
	// ForReader gives the context of a request of one of these, whose nodes are asked in it. nil leaves it as it is.
	ForReader func(context.Context) context.Context
	Keeper    *reconcile.Keeper
	Timing    *timing.Timing
	Log       *events.Log
	Site      *snapshot.Site
	Plan      *site.Site // what the site's file says, which no act changes
	Records   func() []fleet.Record
	// BMCClocks asks the node of an enclosure for its controllers' clocks, for a reader as ReadAsReader does. It is for one
	// that is attached, and for whether a BMC that does not answer is out.
	BMCClocks func(ctx context.Context, enclosure string, reader bool) ([]nodeapi.ControllerClock, error)
	// Start has the node of an enclosure of the site run, and does nothing to one that does. Its errors are fleet's.
	Start func(ctx context.Context, enclosure string) error
	Clock clock.Clock // the wall's, of the API's own limits
	// Errors is given the lines that net/http logs, and one for each internal-error, one at a time.
	Errors io.Writer
	// Networks is those that run inside. It never lacks what the log was told before.
	Networks func() map[string]fabrics.Status
	// StartNetwork has one of them run, and does nothing to one that is up. Its errors are those of fabrics.
	StartNetwork func(ctx context.Context, name string) error
	// Period ends the period of one whose cables have limits, and begins the next. Its errors are those of fabrics.
	Period  func(ctx context.Context, name string) (fabrics.Period, error)
	GraphQL bool // answer questions in it, for which more of the site is held in memory
}

type server struct {
	Config
	site context.Context // what was asked for goes on as long as this, whether or not the client waits for it
	run  string          // another one at each start, as the numbers of the events begin anew

	graph *graph.Graph // nil where GraphQL is turned off
}

func newServer(ctx context.Context, c Config) *server {
	s := &server{Config: c, site: ctx, run: rand.Text()}
	if c.GraphQL {
		s.graph = graph.New(c.Plan, c.Keeper.Graph, c.Records)
	}
	return s
}

// Serve answers at l until ctx ends, and closes it. No request is under way any more when it returns.
func Serve(ctx context.Context, l net.Listener, c Config) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := newServer(ctx, c)
	var under sync.RWMutex // held by each request
	closed := false
	defer func() {
		cancel()
		under.Lock()
		defer under.Unlock()
		closed = true
	}()
	routes := s.handler()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		under.RLock()
		defer under.RUnlock()
		if !closed { // one that was read just as its connection closed
			routes.ServeHTTP(w, r)
		}
	})
	srv := &http.Server{Handler: handler, BaseContext: func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: headerLimit, IdleTimeout: idleLimit,
		DisableGeneralOptionsHandler: true, // it would answer without the token
		ErrorLog:                     log.New(c.Errors, "", 0)}
	failed := make(chan error, 1)
	wg.Go(func() { failed <- srv.Serve(l) })
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	limited, over := timeout.With(context.Background(), c.Clock, grace)
	defer over()
	if srv.Shutdown(limited) != nil {
		return srv.Close()
	}
	return nil
}

// refusal is a request that comes to nothing, as it is answered.
type refusal struct {
	status    int
	Reason    string `json:"reason" doc:"Why it came to nothing."`
	Enclosure string `json:"enclosure,omitempty" doc:"The enclosure that is the cause."`

	Enclosures map[string]string `json:"enclosures,omitempty" doc:"Those that are the cause, each with a word for it."`

	// HeldBy is no member of Enclosures, as its values are names and no words.
	HeldBy map[string]string `json:"heldBy,omitempty" doc:"By enclosure, the one that holds that: what it sits in, or its card."`

	Cause string `json:"cause,omitempty" doc:"Why [the node did not start](../guides/operator.md#a-node-that-does-not-start)."`

	Errors graph.Mistakes `json:"errors,omitempty" doc:"Why a question in GraphQL was refused, for people, ten at most."`

	Address string `json:"address,omitempty" doc:"The address that the node cannot have, as 'tcp 10.0.5.20:443'."`
}

func (r *refusal) Error() string  { return "api: " + r.Reason }
func (r *refusal) GetStatus() int { return r.status }

func bad(reason string) error { return &refusal{status: http.StatusBadRequest, Reason: reason} }

func unknown() error { return bad("invalid") }

// refuse is the refusal that an error is answered with.
func (s *server) refuse(err error) huma.StatusError {
	if no := new(refusal); errors.As(err, &no) {
		return no
	}
	if s.site.Err() != nil {
		return &refusal{status: http.StatusServiceUnavailable, Reason: "stopping"}
	}
	fmt.Fprintf(s.Errors, "%s: %v\n", internalError, err)
	return &refusal{status: http.StatusInternalServerError, Reason: internalError}
}

// internalError is for what no call knows a word for, which is a fault of the program.
const internalError = "internal-error"

// noLimit is of a network whose cables have no limit.
const noLimit = "no-limit"

// Clock is not of this package alone, as huma sees no member of a type inside another that is.
type Clock struct {
	Now   time.Time `json:"now" doc:"The site's time."`
	Scale float64   `json:"scale" doc:"How fast that goes against real time, 0 in a pause."`
}

type scaleBody struct {
	Scale float64 `json:"scale" doc:"0 for a pause, or 0.001 to 60." minimum:"0" maximum:"60"`
}

func (s *server) clock() Clock { return Clock{s.Timing.Now(), s.Timing.Scale()} }

func (s *server) setScale(_ context.Context, in *operator.Body[scaleBody]) (Clock, error) {
	err := s.Site.SetScale(s.site, in.Body.Scale)
	switch {
	case errors.Is(err, timing.ErrScale):
		return Clock{}, bad(operator.BadBody)
	case err != nil:
		return Clock{}, refused(err)
	}
	return s.clock(), nil
}

type status struct {
	Site string `json:"site" doc:"The site's name."`
	Run  string `json:"run" doc:"Another text each time that parliament starts."`
	Clock
	Lead duration.Duration `json:"lead" doc:"How long ahead of an instant the nodes are told of an act."`
	reconcile.State
	Networks map[string]fabrics.Status `json:"networks" doc:"The networks that run inside, by name."`
	Trust
}

// Trust is whether a run is valid.
type Trust struct {
	Valid bool     `json:"valid" doc:"Whether nothing speaks against the run."`
	Why   []string `json:"why" doc:"Why the run is [not valid](../guides/operator.md#when-a-run-is-valid), in fixed words."`
}

func (s *server) status(ctx context.Context, _ *struct{}) (status, error) {
	state, networks, why := s.trusted()
	now := s.clock()
	if !mayDoEverything(ctx) {
		state, networks = stateForReaders(state), networksForReaders(networks)
	}
	return status{s.Name, s.run, now, duration.Measured(s.Keeper.Lead()), state, networks, Trust{len(why) == 0, why}}, nil
}

// trusted is the state, the networks inside as they were then or later, and every reason not to trust it. A restore that ends in
// between is still one, as the state may be of before that.
func (s *server) trusted() (reconcile.State, map[string]fabrics.Status, []string) {
	restoring := s.Site.Restoring()
	state := s.Keeper.State()
	networks := s.Networks()
	return state, networks, whyNot(state, networks, restoring)
}

type acceptBody struct {
	Run string `json:"run" doc:"The 'run' of that status."`
	Seq uint64 `json:"seq" doc:"The 'seq' of that status."`
}

// accept takes the site as it was in a status, which the run and the event are of.
func (s *server) accept(_ context.Context, in *operator.Body[acceptBody]) (Trust, error) {
	if in.Body.Run != s.run {
		return Trust{}, &refusal{status: http.StatusConflict, Reason: "other-run"}
	}
	s.Keeper.Accept(in.Body.Seq)
	_, _, why := s.trusted()
	return Trust{len(why) == 0, why}, nil
}

type enclosure struct {
	Name        string `json:"name" doc:"The enclosure."`
	Place       string `json:"place" doc:"The place that it is in."`
	Unit        int    `json:"unit" doc:"The unit of that place, 0 for none."`
	Incarnation int    `json:"incarnation" doc:"How often parliament has started or joined a node for it."`
	Joined      bool   `json:"joined" doc:"Whether its node is there and answers."`
	BMCs        []bmc  `json:"bmcs" doc:"Its BMCs."`

	Attached bool     `json:"attached,omitempty" doc:"Whether somebody else started its node."`
	Unknown  []string `json:"unknown,omitempty" doc:"What [nobody told](../guides/operator.md#nodes-that-run-already) of it."`
}

// bmc is a fleet.BMC without its password.
type bmc struct {
	Redfish string      `json:"redfish" doc:"Where its Redfish is, as 'host:port'."`
	IPMI    string      `json:"ipmi,omitempty" doc:"Where its IPMI is, as 'host:port' over UDP."`
	User    string      `json:"user" doc:"The user to log in as. Its password is in the inventory alone."`
	MACs    []fleet.MAC `json:"macs" doc:"The network cards that it shows."`
}

type enclosures struct {
	Run        string      `json:"run" doc:"The run that each 'incarnation' is counted in."`
	Enclosures []enclosure `json:"enclosures" doc:"The enclosures, by their names."`
}

func (s *server) enclosures() enclosures {
	state := s.Keeper.State()
	all := []enclosure{}
	for _, r := range s.Records() {
		e := enclosure{Name: r.Name, Place: r.Place, Unit: r.Unit, Incarnation: r.Incarnation, BMCs: []bmc{},
			Joined: state.Enclosures[r.Name].State == reconcile.Joined, Attached: r.Attached, Unknown: r.Unknown}
		for _, b := range r.BMCs {
			e.BMCs = append(e.BMCs, bmc{b.Redfish, b.IPMI, b.User, b.MACs})
		}
		all = append(all, e)
	}
	return enclosures{s.run, all}
}

type nodeBody struct {
	Enclosure string `json:"enclosure" doc:"The enclosure whose node it is."`
}

func (s *server) start(_ context.Context, in *operator.Body[nodeBody]) error {
	name := in.Body.Enclosure
	if _, ok := s.Keeper.State().Enclosures[name]; !ok {
		return unknown()
	}
	err := s.Start(s.site, name)
	switch {
	case errors.Is(err, fleet.ErrNotExited):
		return &refusal{status: http.StatusConflict, Reason: "not-exited", Enclosure: name}
	case err != nil && s.site.Err() == nil:
		no := &refusal{status: http.StatusBadGateway, Reason: "not-started", Enclosure: name}
		no.Cause, no.Address = causeOf(err)
		return no
	}
	return err
}

func (s *server) startNetwork(_ context.Context, in *operator.Body[networkBody]) error {
	err := s.StartNetwork(s.site, in.Body.Network)
	switch {
	case errors.Is(err, reconcile.ErrUnknown):
		return unknown()
	case errors.Is(err, fabrics.ErrNotEnded):
		return &refusal{status: http.StatusConflict, Reason: "not-ended"}
	case errors.Is(err, fabrics.ErrNotStarted):
		return &refusal{status: http.StatusBadGateway, Reason: "not-started"}
	}
	return err
}

func (s *server) period(_ context.Context, in *operator.Body[networkBody]) (fabrics.Period, error) {
	p, err := s.Period(s.site, in.Body.Network)
	switch {
	case errors.Is(err, reconcile.ErrUnknown):
		return p, unknown()
	case errors.Is(err, fabrics.ErrNoLimit):
		return p, &refusal{status: http.StatusConflict, Reason: noLimit}
	case errors.Is(err, fabrics.ErrDown):
		return p, &refusal{status: http.StatusConflict, Reason: reconcile.NetworkDown}
	}
	return p, err
}

// causeOf is the word for an error of fleet's Restart, "" for one that there is none for, and the address where that is the
// cause.
func causeOf(err error) (word, address string) {
	var start *fleet.StartError
	var listen *net.OpError
	if errors.As(err, &start) && errors.As(start.Listen, &listen) {
		word = "cannot-listen"
		for errno, one := range map[error]string{syscall.EADDRINUSE: "address-in-use", syscall.EACCES: "not-permitted",
			syscall.EADDRNOTAVAIL: "address-not-here"} {
			if errors.Is(listen, errno) {
				word = one
			}
		}
		return word, listen.Net + " " + listen.Addr.String()
	}
	for cause, word := range map[error]string{fleet.ErrProgram: "cannot-run", fleet.ErrExited: "exited",
		fleet.ErrDeadline: "not-ready", fleet.ErrRecord: "no-record"} {
		if errors.Is(err, cause) {
			return word, ""
		}
	}
	return "", ""
}

type happened struct {
	Run     string         `json:"run" doc:"The run of the numbers. Where it is another than before, read all anew."`
	Changes []events.Event `json:"changes" doc:"The events, in the order of their numbers."`
	Seq     uint64         `json:"seq" doc:"The number to go on from, as the next 'after'."`
	Whole   bool           `json:"whole" doc:"Whether none after 'after' was dropped, and it is not past the last."`
}

func (s *server) changes(client context.Context, in *ofChanges) (happened, error) {
	wait := in.Wait.Duration
	if wait < 0 || wait > time.Minute {
		return happened{}, bad(operator.BadBody)
	}
	evs, seq, whole := s.Log.After(in.After, in.Max)
	if len(evs) == 0 && whole && wait > 0 {
		ctx, cancel := timeout.With(client, s.Clock, wait)
		defer cancel()
		if s.Log.Wait(ctx, in.After) == nil {
			evs, seq, whole = s.Log.After(in.After, in.Max)
		}
	}
	evs = append([]events.Event{}, evs...)
	if !mayDoEverything(client) {
		forReader(evs)
	}
	return happened{s.run, evs, seq, whole}, nil
}

type schedule struct {
	Now     time.Time         `json:"now" doc:"The site's time."`
	Entries []reconcile.Entry `json:"entries" doc:"The acts that are under way or wait, the next one first."`
}

func (s *server) cancel(id int) error {
	switch err := s.Keeper.Cancel(id); {
	case errors.Is(err, reconcile.ErrOver):
		return &refusal{status: http.StatusConflict, Reason: "not-pending"}
	case err != nil:
		return bad("no-entry")
	}
	return nil
}
