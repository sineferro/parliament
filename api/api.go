// SPDX-License-Identifier: BSD-3-Clause

// Package api serves the operator API of a running site: its facts, enclosures, events and time, and hands on to a node
// what is of its own operator API.
package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"syscall"
	"time"

	"github.com/danielgtaylor/huma/v2"

	apiclient "github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/api/gqlguard"
	"github.com/sineferro/libhootl/api/operator"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/graph"
	"github.com/sineferro/parliament/parts"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
	"github.com/sineferro/parliament/timing"
)

// Config is the running site that the API is of.
type Config struct {
	Name string
	// ForReader gives the context of a request of a token that may only read, whose nodes are asked in it. nil leaves it as it
	// is.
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
	// Errors is given a line for each internal-error, one at a time.
	Errors io.Writer
	// Networks is those that run inside. It never lacks what the log was told before.
	Networks func() map[string]fabrics.Status
	// StartNetwork has one of them run, and does nothing to one that is up. Its errors are those of fabrics.
	StartNetwork func(ctx context.Context, name string) error
	// Period ends the period of one whose cables have limits, and begins the next. Its errors are those of fabrics.
	Period  func(ctx context.Context, name string) (fabrics.Period, error)
	Plant   *plant.Plant // works out the power and the heat, nil for a site that names no plant
	Part    *parts.Part  // has the site above, nil for a site that is no part of one
	Parts   *parts.Parts // of the site, and Cut who has what, nil for a site that is not cut
	Cut     *site.Parts
	GraphQL bool // answer questions in it, for which more of the site is held in memory
}

type server struct {
	Config
	site context.Context // what was asked for goes on as long as this, whether or not the client waits for it

	graph *graph.Graph // nil where GraphQL is turned off
}

func newServer(ctx context.Context, c Config) *server {
	s := &server{Config: c, site: ctx}
	if c.GraphQL {
		s.graph = graph.New(c.Plan, c.Keeper.Graph, c.Records, s.heat())
	}
	return s
}

// New makes the API of a site that runs until ctx ends, for clients with one of the tokens.
func New(ctx context.Context, c Config, tokens operator.Tokens) http.Handler {
	return newServer(ctx, c).handler(tokens)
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

	Errors gqlguard.Mistakes `json:"errors,omitempty" doc:"Why a question in GraphQL was refused, for people, ten at most."`

	Detail string `json:"detail,omitempty" doc:"What is wrong, for a person. It is not always there, and its text may change."`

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
	Mode string            `json:"mode" doc:"Who sets the facts: whoever asks, or of a part its site." enum:"free,driven"`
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
	if !operator.MayDoEverything(ctx) {
		state, networks = stateForReaders(state), networksForReaders(networks)
	}
	trust := Trust{len(why) == 0, why}
	mode := driven.Free
	if s.Part != nil {
		mode = driven.Driven
	}
	return status{s.Name, s.Log.Run(), now, events.Measured(s.Keeper.Lead()), mode, state, networks, trust}, nil
}

// trusted is the state, the networks inside as they were then or later, and every reason not to trust it. A restore that ends in
// between is still one, as the state may be of before that.
func (s *server) trusted() (reconcile.State, map[string]fabrics.Status, []string) {
	restoring := s.Site.Restoring()
	state := s.Keeper.State()
	networks := s.Networks()
	why := whyNot(state, networks, restoring)
	if s.Plant != nil {
		why = slices.Compact(slices.Sorted(slices.Values(append(why, s.Plant.Doubts()...))))
	}
	return state, networks, why
}

type acceptBody struct {
	Run string `json:"run" doc:"The 'run' of that status."`
	Seq uint64 `json:"seq" doc:"The 'seq' of that status."`
}

// accept takes the site as it was in a status, which the run and the event are of.
func (s *server) accept(_ context.Context, in *operator.Body[acceptBody]) (Trust, error) {
	if in.Body.Run != s.Log.Run() {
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
	Slot        string `json:"slot,omitempty" doc:"The slot of that place, where a layout says which there are."`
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
		e := enclosure{Name: r.Name, Place: r.Place, Unit: r.Unit, Slot: r.Slot, Incarnation: r.Incarnation, BMCs: []bmc{},
			Joined: state.Enclosures[r.Name].State == reconcile.Joined, Attached: r.Attached, Unknown: r.Unknown}
		for _, b := range r.BMCs {
			e.BMCs = append(e.BMCs, bmc{b.Redfish, b.IPMI, b.User, b.MACs})
		}
		all = append(all, e)
	}
	return enclosures{s.Log.Run(), all}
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
	above, refusedThere := errors.AsType[*apiclient.Refusal](err)
	switch {
	case refusedThere:
		no := &refusal{status: above.Status, Reason: above.Reason}
		_ = above.Read(no)
		no.Enclosure = name
		return no
	case errors.Is(err, parts.ErrLost):
		return &refusal{status: http.StatusBadGateway, Reason: reconcile.PartUnknown, Enclosure: name}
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
	case errors.Is(err, fabrics.ErrNoAnswer):
		return &refusal{status: http.StatusBadGateway, Reason: reconcile.NoAnswer}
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
	case errors.Is(err, fabrics.ErrNoAnswer):
		return p, &refusal{status: http.StatusBadGateway, Reason: reconcile.NoAnswer}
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

func (s *server) changes(client context.Context, in eventlog.Query) (eventlog.Changes[events.Event], error) {
	is, err := s.Log.Answer(client, s.Clock, in)
	if err == nil && !operator.MayDoEverything(client) {
		forReader(is.Events)
	}
	return is, err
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
