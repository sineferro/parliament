// SPDX-License-Identifier: BSD-3-Clause

package graph

import (
	"context"
	"strconv"
	"time"

	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/plant"
)

// What the plant says, each by what updraft has of it.
type (
	heated struct {
		q  *question
		is *plant.Status
	}
	breaker struct{ is *updraft.BreakerStatus }
	rackAir struct{ is *updraft.RackStatus }
	coolant struct {
		q  *question
		is *updraft.LoopStatus
	}
	air struct {
		q  *question
		is *updraft.RoomStatus
	}
	aisle struct {
		of
		is *updraft.AisleStatus
	}
	airHandler struct {
		of
		is *updraft.AirHandlerStatus
	}
	heat struct {
		q  *question
		is *updraft.DeviceStatus
	}
	plantFeed struct {
		of
		is *updraft.FeedStatus
	}
	line struct {
		q  *question
		is updraft.LineStatus
	}
	ups      struct{ is *updraft.UPSStatus }
	transfer struct {
		q  *question
		is *updraft.TransferStatus
	}
	generator struct{ is *updraft.GeneratorStatus }
	pdu       struct {
		of
		plant *updraft.Status
	}
	outlet struct {
		pdu
		n  int // from 1
		is updraft.OutletStatus
	}
	probe struct {
		of
		is *updraft.ProbeStatus
	}
	pump    struct{ is updraft.PumpStatus }
	chiller struct{ is updraft.ChillerStatus }
)

// what is a thing of the plant by its name, nil where it has none, and without a plant.
func what[A, B any](q *question, all func(*updraft.Status) map[string]*A, name string, as func(*A) *B) *B {
	st := q.heat()
	if st == nil {
		return nil
	}
	is := all(&st.Plant)[name]
	if is == nil || !q.Visit(1) {
		return nil
	}
	return as(is)
}

func (*root) Plant(ctx context.Context) *heated {
	if is := in(ctx).heat(); is != nil && in(ctx).Visit(1) {
		return &heated{in(ctx), is}
	}
	return nil
}
func (h *heated) At() string      { return h.q.Text(h.is.At.Format(time.RFC3339Nano)) }
func (h *heated) Late() bool      { return h.is.Late }
func (h *heated) Stands() bool    { return h.is.Stands }
func (h *heated) Invented() int32 { return int32(len(h.is.Invented)) } //nolint:gosec // the bounds of updraft are far below

func (h *heated) Feeds() []*plantFeed {
	return list(h.q, sorted(h.is.Plant.Feeds), func(name string) *plantFeed { return feedOf(h.q, &h.is.Plant, name) })
}
func (h *heated) Pdus() []*pdu {
	return list(h.q, sorted(h.is.Plant.PDUs), func(name string) *pdu { return &pdu{of{h.q, name}, &h.is.Plant} })
}
func (h *heated) Probes() []*probe {
	return list(h.q, sorted(h.is.Plant.Probes), func(name string) *probe {
		return &probe{of{h.q, name}, h.is.Plant.Probes[name]}
	})
}

func feedOf(q *question, plant *updraft.Status, name string) *plantFeed {
	return &plantFeed{of{q, name}, plant.Feeds[name]}
}
func (f *plantFeed) Live() bool        { return f.is.Live }
func (f *plantFeed) Watts() float64    { return f.is.Watts }
func (f *plantFeed) Off() bool         { return f.is.Off }
func (f *plantFeed) Pdu() *string      { return f.q.text(f.is.PDU) }
func (f *plantFeed) Line() *string     { return f.q.text(f.is.Line) }
func (f *plantFeed) Amps() *float64    { return f.is.Amps }
func (f *plantFeed) Breaker() *breaker { return part(f.is.Breaker, breaker{f.is.Breaker}) }
func (f *plantFeed) Ups() *ups         { return part(f.is.UPS, ups{f.is.UPS}) }
func (f *plantFeed) Transfer() *transfer {
	return part(f.is.Transfer, transfer{f.q, f.is.Transfer})
}
func (f *plantFeed) Generator() *generator {
	return part(f.is.Generator, generator{f.is.Generator})
}
func (f *plantFeed) Lines() []*line {
	return list(f.q, f.is.Three, func(is updraft.LineStatus) *line { return &line{f.q, is} })
}

// part is a part that a thing of the plant may have, nil where it has none.
func part[A, B any](is *A, of B) *B {
	if is == nil {
		return nil
	}
	return &of
}

func (l *line) Line() string          { return l.q.Text(l.is.Line) }
func (l *line) Watts() float64        { return l.is.Watts }
func (l *line) Load() float64         { return l.is.Load }
func (l *line) Amps() *float64        { return l.is.Amps }
func (u *ups) OnBattery() bool        { return u.is.OnBattery }
func (u *ups) Charge() float64        { return u.is.Charge }
func (u *ups) Bridges() *float64      { return u.is.Bridges }
func (u *ups) Off() bool              { return u.is.Off }
func (t *transfer) On() string        { return t.q.Text(t.is.On) }
func (t *transfer) Other() bool       { return t.is.Other }
func (g *generator) Runs() bool       { return g.is.Runs }
func (g *generator) Starts() *float64 { return g.is.Starts }

func (p *pdu) Feed() *plantFeed { return feedOf(p.q, p.plant, p.name) }
func (p *pdu) Banks() []*plantFeed {
	n := 0
	return list(p.q, p.plant.PDUs[p.name].Banks, func(is *updraft.FeedStatus) *plantFeed {
		n++
		return &plantFeed{of{p.q, p.name + "/bank" + strconv.Itoa(n)}, is}
	})
}
func (p *pdu) Outlets() []*outlet {
	n := 0
	return list(p.q, p.plant.PDUs[p.name].Outlets, func(is updraft.OutletStatus) *outlet {
		n++
		return &outlet{*p, n, is}
	})
}

func (o *outlet) Number() int32 { return int32(o.n) } //nolint:gosec // updraft bounds them
func (o *outlet) Of() *string   { return o.q.text(o.is.Of) }
func (o *outlet) Bank() *int32  { return whole(o.is.Bank) }
func (o *outlet) Feed() *plantFeed {
	return feedOf(o.q, o.plant, o.name+"/"+strconv.Itoa(o.n))
}

func (p *probe) Temperature() *float64 { return p.is.Temperature }
func (p *probe) At() string            { return p.q.Text(p.is.At) }
func (p *probe) Side() *string         { return p.q.text(p.is.Side) }
func (p *probe) Unit() *int32          { return whole(p.is.RU) }
func (p *probe) Feed() *string         { return p.q.text(p.is.Feed) }

func (f *feed) Breaker() *breaker {
	return what(f.of.q, func(s *updraft.Status) map[string]*updraft.FeedStatus { return s.Feeds }, f.name,
		func(is *updraft.FeedStatus) *breaker { return part(is.Breaker, breaker{is.Breaker}) })
}
func (b *breaker) Open() bool           { return b.is.Open }
func (b *breaker) Load() float64        { return b.is.Load }
func (b *breaker) Early() float64       { return b.is.Early }
func (b *breaker) Late() float64        { return b.is.Late }
func (b *breaker) OpensEarly() *float64 { return b.is.OpensEarly }
func (b *breaker) OpensLate() *float64  { return b.is.OpensLate }
func (b *breaker) OutsidePoints() bool  { return b.is.OutsidePoints }

func (p *place) Air() *air {
	return what(p.q, func(s *updraft.Status) map[string]*updraft.RoomStatus { return s.Rooms }, p.name,
		func(is *updraft.RoomStatus) *air { return &air{p.q, is} })
}
func (a *air) Temperature() float64 { return a.is.Temperature }
func (a *air) OutOfRange() bool     { return a.is.OutOfRange }
func (a *air) Aisles() []*aisle {
	return list(a.q, sorted(a.is.Aisles), func(name string) *aisle { return &aisle{of{a.q, name}, a.is.Aisles[name]} })
}
func (a *air) AirHandlers() []*airHandler {
	return list(a.q, sorted(a.is.AirHandlers), func(name string) *airHandler {
		return &airHandler{of{a.q, name}, a.is.AirHandlers[name]}
	})
}
func (a *aisle) Temperature() float64  { return a.is.Temperature }
func (a *aisle) Push() float64         { return a.is.Push }
func (u *airHandler) Flow() float64    { return u.is.Flow }
func (u *airHandler) Return() float64  { return u.is.Return }
func (u *airHandler) Supply() float64  { return u.is.Supply }
func (u *airHandler) Watts() float64   { return u.is.Watts }
func (r *rackAir) Behind() float64     { return r.is.Behind }
func (r *rackAir) Out() float64        { return r.is.Out }
func (r *rackAir) DoorWatts() *float64 { return r.is.Door }
func (c *coolant) Supply() float64     { return c.is.Supply }
func (c *coolant) Return() float64     { return c.is.Return }
func (c *coolant) Flow() float64       { return c.is.Flow }
func (c *coolant) Watts() float64      { return c.is.Watts }
func (c *coolant) Wet() bool           { return c.is.Wet }
func (h *heat) Live() bool             { return h.is.Live }
func (h *heat) Watts() float64         { return h.is.Watts }
func (h *heat) Inlet() float64         { return h.is.Inlet }
func (h *heat) InletSensor() float64   { return h.is.InletSensor }
func (h *heat) Flow() *float64         { return h.is.Flow }
func (h *heat) OutOfRange() bool       { return h.is.OutOfRange }
func (h *heat) Coolant() []float64 {
	if !h.q.Visit(len(h.is.Coolant)) {
		return nil
	}
	return append([]float64{}, h.is.Coolant...)
}

func (p *place) RackAir() *rackAir {
	return what(p.q, func(s *updraft.Status) map[string]*updraft.RackStatus { return s.Racks }, p.name,
		func(is *updraft.RackStatus) *rackAir { return &rackAir{is} })
}

func (l *loop) Coolant() *coolant {
	return what(l.of.q, func(s *updraft.Status) map[string]*updraft.LoopStatus { return s.Loops }, l.name,
		func(is *updraft.LoopStatus) *coolant { return &coolant{l.of.q, is} })
}
func (c *coolant) Set() float64           { return c.is.Set }
func (c *coolant) ChillerWatts() *float64 { return c.is.ChillerWatts }
func (c *coolant) Pumps() []*pump {
	return list(c.q, c.is.Pumps, func(is updraft.PumpStatus) *pump { return &pump{is} })
}
func (c *coolant) Chillers() []*chiller {
	return list(c.q, c.is.Chillers, func(is updraft.ChillerStatus) *chiller { return &chiller{is} })
}
func (p *pump) Runs() bool        { return p.is.Runs }
func (p *pump) Live() bool        { return p.is.Live }
func (p *pump) Off() bool         { return p.is.Off }
func (c *chiller) Runs() bool     { return c.is.Runs }
func (c *chiller) Live() bool     { return c.is.Live }
func (c *chiller) Off() bool      { return c.is.Off }
func (c *chiller) Waits() float64 { return c.is.Waits }

func (e *enclosure) Heat() *heat {
	return what(e.q, func(s *updraft.Status) map[string]*updraft.DeviceStatus { return s.Devices }, e.name,
		func(is *updraft.DeviceStatus) *heat { return &heat{e.q, is} })
}
