// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/each"
)

// Config is the running site that a scenario acts on.
type Config struct {
	Address    string // of parliament's operator API, host:port or unix:/path
	Token      string
	Enclosures map[string]Enclosure
	// HTTP makes the Redfish requests, whose redirects are never followed. A node's certificate is self-signed, so the caller
	// says here which it trusts.
	HTTP  *http.Client
	Clock clock.Clock // for the runner's own waits
	// Dir is the whole path of a directory closed to others, for the snapshots of the run: they hold the nodes' secrets.
	Dir string
	// Began is told of each step before it is done. It may be nil.
	Began func(step int, name string)
}

// Enclosure is the address and login of a node's Redfish, over HTTPS.
type Enclosure struct {
	Redfish        string // host:port, "" for not known
	User, Password string // "" for not known
	// Typed says that a person gave the address of the Redfish, which may be wrong. One that is dark for no-answer has to have
	// answered there first.
	Typed bool
}

// What ends a run, in Failure.Err.
var (
	ErrAddress     = errors.New("parliament's address is neither host:port nor unix:/path")
	ErrNoBMC       = errors.New("where the BMC is is not known")
	ErrUnmet       = errors.New("it is not as wanted")
	ErrRefused     = errors.New("it was refused")
	ErrNoAnswer    = errors.New("there was no answer")
	ErrTooBig      = errors.New("the answer is too big")
	ErrUnclear     = errors.New("there was neither an HTTP answer nor a host that is away or refuses, resets or times out")
	ErrCertificate = errors.New("the caller's client does not trust the certificate")
	ErrLimit       = errors.New("it did not come within the limit")
	ErrPaused      = errors.New("the site is paused, so the wait would never end")
	ErrScale       = errors.New("the site's time does not go at its scale")
	ErrOrder       = errors.New("the events are in the wrong order")
	ErrInstant     = errors.New("the acts were not all done at one instant")
	ErrApart       = errors.New("the events are too far apart")
	ErrCannotTell  = errors.New("the events cannot tell")
	ErrValidity    = errors.New("the run's validity is not as wanted")
)

// Failure is the step that ended a run. Wanted and Had are fixed words, and names and values of the scenario and of parliament:
// never what a node answered.
type Failure struct {
	Step        int    // from 0, -1 for the run as a whole
	Name        string // the step's, "" for none
	Err         error
	Wanted, Had string

	reason string // the word alone of parliament's refusal, or its status where it had none
	again  bool   // a wait may look once more
}

func (f *Failure) Error() string {
	where := "the run"
	if f.Step >= 0 {
		where = fmt.Sprintf("step %d", f.Step)
	}
	if f.Name != "" {
		where += " (" + f.Name + ")"
	}
	return fmt.Sprintf("scenario: %s: %v: wanted %s, had %s", where, f.Err, f.Wanted, f.Had)
}

func (f *Failure) Unwrap() error { return f.Err }

// The runner's own waits, in real time.
const (
	pollEvery      = 250 * time.Millisecond
	scaleWindow    = 10 * time.Second       // how long the site's time is watched before its scale is judged
	sendAhead      = 500 * time.Millisecond // until the instant that is tried first for several acts
	actTime        = 30 * time.Second       // from its instant until an act is over, as a network may take 10 s to give up
	parliamentTime = 30 * time.Second       // parliament may itself be waiting for a node
	bmcTime        = 10 * time.Second

	atOnce       = 256 // the requests that are under way at the same time
	atOneInstant = 8   // those for acts of one instant, few so that one that is late is seen early
)

// Run does the steps in order. What ends it early is a *Failure, or the context's error.
func Run(ctx context.Context, s *Scenario, cfg Config) error {
	api, err := dial(cfg)
	if err != nil {
		return &Failure{Step: -1, Err: err, Wanted: "an address", Had: strconv.Quote(cfg.Address)}
	}
	bmcs := *cfg.HTTP
	bmcs.CheckRedirect = stay
	cfg.HTTP = &bmcs
	r := &run{cfg: cfg, api: api, since: map[string]uint64{}}
	for i, st := range s.steps {
		if err := r.known(st.action); err != nil {
			return ended(ctx, err, i, st.name)
		}
		if a, ok := st.action.(occurred); ok {
			r.since[a.since] = 0
		}
	}
	now, err := r.time(ctx)
	if err != nil {
		return ended(ctx, err, -1, "")
	}
	r.scale = now.scale
	for i, st := range s.steps {
		if a, is := st.action.(noAnswer); is {
			if err := a.answersFirst(ctx, r); err != nil {
				return ended(ctx, err, i, st.name)
			}
		}
	}
	for i, st := range s.steps {
		if cfg.Began != nil {
			cfg.Began(i, st.name)
		}
		if err := r.mark(ctx, st.name); err != nil {
			return ended(ctx, err, i, st.name)
		}
		if err := st.action.do(ctx, r); err != nil {
			return ended(ctx, err, i, st.name)
		}
	}
	if err := r.validity(ctx, s.valid); err != nil {
		return ended(ctx, err, -1, "")
	}
	return nil
}

func ended(ctx context.Context, err error, step int, name string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var f *Failure
	if errors.As(err, &f) {
		f.Step, f.Name = step, name
	}
	return err
}

// run is one Run.
type run struct {
	cfg   Config
	api   *apiClient
	scale float64 // what the scenario last set, or found

	since map[string]uint64 // for each step that a later one names, the last event before it
	last  uint64            // the last event that mark saw
}

// action is what a step does. As a wait's look it is done again while its Failure says so.
type action interface {
	do(ctx context.Context, r *run) error
}

// known says whether the caller has every enclosure that an action needs to reach.
func (r *run) known(a action) error {
	var names []string
	redfish := false
	switch a := a.(type) {
	case operator:
		names = a.enclosures
	case request:
		names, redfish = a.enclosures, true
	case noAnswer:
		names, redfish = a, true
	case machineHas:
		names = a.enclosures
	case wait:
		return r.known(a.look)
	}
	for _, name := range names {
		e, ok := r.cfg.Enclosures[name]
		if !ok {
			return &Failure{Err: ErrName, Wanted: name, Had: "no such enclosure"}
		}
		if redfish && e.Redfish == "" { // which would else pass for a BMC that is dark
			return &Failure{Err: ErrNoBMC, Wanted: "the address of " + name, Had: "none"}
		}
	}
	return nil
}

// forEach does f for many names at once, and gives the error of the first in order that has one.
func forEach(names []string, f func(name string) error) error {
	return cmp.Or(each.Of(names, atOnce, f)...)
}

// judge is what an act came to beside what it should: done, or refused for a reason. took is "" where it was done, and else
// the reason, the refusal's status where it has none.
func judge(what, refused, took string) error {
	wanted, had, err := what+" done", took, ErrRefused
	if refused != "" {
		wanted = what + " refused: " + refused
	}
	switch took {
	case refused:
		return nil
	case "":
		had, err = "it done", ErrUnmet
	case noAnswerWord:
		err = ErrNoAnswer
	}
	return &Failure{Err: err, Wanted: wanted, Had: had, reason: took}
}

// noAnswerWord is a reason that is no refusal: a node or a network did not answer, and may have done the act.
const noAnswerWord = "no-answer"

// act is an act of the operator API. As one for an instant it has a name there, and by itself a path.
type act struct{ noun, verb string }

func (a act) name() string { return a.noun + "-" + a.verb }
func (a act) path() string { return a.noun + "/" + a.verb }

// shared is a step's acts on shared facts of one kind, or on a network.
type shared struct {
	act     act
	names   []string
	bodies  []map[string]any // by name
	after   time.Duration
	refused string
}

func (a shared) do(ctx context.Context, r *run) error {
	when := map[string]any{}
	if a.after > 0 {
		when["after"] = duration.Of(a.after)
	}
	// Several acts are one instant only if they name it.
	if len(a.names) > 1 && a.refused == "" {
		now, err := r.api.status(ctx)
		if err != nil {
			return err
		}
		if a.after > 0 {
			when = map[string]any{"at": now.now.Add(a.after)}
		} else if now.scale > 0 {
			return a.together(ctx, r)
		}
	}
	return forEach(a.names, func(name string) error {
		_, err := a.ask(ctx, r, name, when)
		return err
	})
}

// asked is an act that parliament took for an instant: its number, and the instant at which it is done.
type asked struct {
	id  int
	due time.Time
}

// ask has one of the acts done, now where when is empty. It gives none for that, nor for one that is refused as wanted.
func (a shared) ask(ctx context.Context, r *run, name string, when map[string]any) (asked, error) {
	path, body := a.act.path(), a.bodies[slices.Index(a.names, name)]
	if len(when) > 0 {
		path, body = "schedule/add", map[string]any{"act": a.act.name(), "body": body}
		maps.Copy(body, when)
	}
	var took struct {
		ID  *int       `json:"id"`
		Due *time.Time `json:"due"`
	}
	what := a.act.name() + " " + name
	err := r.api.post(ctx, what+" done", path, body, &took)
	if reason := reasonOf(err); err != nil && reason == "" {
		return asked{}, err
	} else if err := judge(what, a.refused, reason); err != nil || reason != "" || len(when) == 0 {
		return asked{}, err
	}
	if took.ID == nil || took.Due == nil {
		return asked{}, &Failure{Err: ErrNoAnswer, Wanted: what + " done", Had: "none"}
	}
	return asked{*took.ID, *took.Due}, nil
}

// The words of parliament's for an act that came after its instant, and for one that does not wait to be taken back.
const (
	past       = "past"
	notPending = "not-pending"
)

// errSlow is that parliament has not taken every act in time.
var errSlow = errors.New("scenario: the acts of one instant take longer to ask for")

// together has the acts done at one instant and waits until they are. All have to be asked for before it comes. As nobody knows
// how long parliament takes for that, those that it took are taken back when time runs short, and a later instant is tried.
// The step fails where one cannot be, as one that came nearer than the lead and is done at an instant of its own.
func (a shared) together(ctx context.Context, r *run) (err error) {
	if a.act == networksFault {
		if _, r.last, _, err = r.events(ctx, r.last); err != nil {
			return err
		}
	}
	ids := make([]int, len(a.names))
	var now status
	var until time.Time
	for ahead := sendAhead; ; ahead *= 4 {
		began := r.cfg.Clock.Now()
		if now, err = r.api.status(ctx); err != nil {
			return err
		}
		until = now.now.Add(now.lead + time.Duration(now.scale*float64(ahead)))
		clear(ids)
		err = cmp.Or(each.Of(a.names, atOneInstant, func(name string) error {
			// To take back as many needs as long again, and what is under way ends in the rest.
			if r.cfg.Clock.Now().Sub(began) > ahead/4 {
				return errSlow
			}
			took, err := a.ask(ctx, r, name, map[string]any{"at": until})
			ids[slices.Index(a.names, name)] = took.id
			if reasonOf(err) == past || err == nil && !took.due.Equal(until) {
				return errSlow
			}
			return err
		})...)
		if err != errSlow {
			break
		}
		err = cmp.Or(each.Of(a.names, atOneInstant, func(name string) error {
			id := ids[slices.Index(a.names, name)]
			if id == 0 {
				return nil
			}
			wanted := a.act.name() + " " + name + " taken back, to be asked for anew"
			err := r.api.post(ctx, wanted, "schedule/clear", map[string]any{"id": id}, nil)
			if reasonOf(err) == notPending {
				return &Failure{Err: ErrInstant, Wanted: wanted, Had: "it done"}
			}
			return err
		})...)
		if err != nil {
			return err
		}
	}
	if err != nil {
		return err
	}
	limit := until.Sub(now.now) + time.Duration(now.scale*float64(actTime))
	err = r.poll(ctx, limit, look(func(ctx context.Context, r *run) error {
		left, err := r.api.schedule(ctx)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(left, func(id int) bool { return slices.Contains(ids, id) }) {
			return &Failure{Err: ErrUnmet, Wanted: a.act.name() + " done", Had: "it waiting", again: true}
		}
		return nil
	}))
	if err != nil || a.act != networksFault {
		return err
	}
	return a.taken(ctx, r, ids)
}

// networksFault is the one act that who has to do it refuses only at its instant. A node's refusal of a shared fact makes the
// run not valid, and a scenario may expect that.
var networksFault = act{"networks", "fault"}

// taken fails for the first of the acts with ids, by name, that a network refused.
func (a shared) taken(ctx context.Context, r *run, ids []int) error {
	evs, last, whole, err := r.events(ctx, r.last)
	if err != nil {
		return err
	}
	if !whole {
		return &Failure{Err: ErrCannotTell, Wanted: "every event since the act", Had: "some lost"}
	}
	r.last = last
	for i, id := range ids {
		for _, e := range evs {
			if e.ActID == id && e.Kind == events.NetworkRefused {
				return judge(a.act.name()+" "+a.names[i], "", e.Value)
			}
		}
	}
	return nil
}

type look func(ctx context.Context, r *run) error

func (f look) do(ctx context.Context, r *run) error { return f(ctx, r) }

// operator is an act of the nodes' own API, which parliament hands on to them at one instant.
type operator struct {
	enclosures []string
	act        string
	body       json.RawMessage
	refused    string
}

func (a operator) do(ctx context.Context, r *run) error {
	body := map[string]any{"enclosures": a.enclosures}
	if a.body != nil {
		body["body"] = a.body
	}
	var took struct {
		Enclosures map[string]struct {
			Done   bool   `json:"done"`
			Status int    `json:"status"`
			Reason string `json:"reason"`
		} `json:"enclosures"`
	}
	err := r.api.post(ctx, a.act+" done", "operator/"+a.act, body, &took)
	if reason := reasonOf(err); reason != "" && a.refused != "" { // parliament refused it for all
		return judge(a.act, a.refused, reason)
	} else if err != nil {
		return err
	}
	for _, name := range a.enclosures {
		what, reason := name+": "+a.act, ""
		if out, is := took.Enclosures[name]; !is {
			return &Failure{Err: ErrNoAnswer, Wanted: what + " done", Had: "none"}
		} else if !out.Done {
			reason = cmp.Or(out.Reason, strconv.Itoa(out.Status))
		}
		if err := judge(what, a.refused, reason); err != nil {
			return err
		}
	}
	return nil
}

type setScale float64

func (a setScale) do(ctx context.Context, r *run) error {
	scale := float64(a)
	var got timeWire
	if err := r.api.post(ctx, scaleText(scale), "clock/scale", map[string]any{"scale": scale}, &got); err != nil {
		return err
	}
	if got.Scale == nil || *got.Scale != scale {
		return &Failure{Err: ErrNoAnswer, Wanted: scaleText(scale), Had: "none that says so"}
	}
	r.scale = scale
	return nil
}

func scaleText(scale float64) string { return "scale " + strconv.FormatFloat(scale, 'g', -1, 64) }

// machineHas is keys of nodes' machines and the text of each.
type machineHas struct {
	enclosures []string
	keys       map[string]string
}

// fact is one of a node's machine.
type fact struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Validity string `json:"validity"`
}

func (a machineHas) do(ctx context.Context, r *run) error {
	return forEach(a.enclosures, func(name string) error {
		var m struct {
			State []fact `json:"state"`
		}
		err := r.api.get(ctx, "operator/machine", url.Values{"enclosure": {name}}, &m)
		if reason := reasonOf(err); reason != "" {
			return &Failure{Err: ErrRefused, Wanted: name + ": its machine", Had: reason, again: true}
		} else if err != nil {
			return err
		}
		for _, key := range slices.Sorted(maps.Keys(a.keys)) {
			i := slices.IndexFunc(m.State, func(v fact) bool { return v.Key == key })
			var had string
			switch {
			case i < 0:
				had = "no such key"
			case m.State[i].Validity != "":
				had = "it cannot be read"
			case m.State[i].Value != a.keys[key]:
				had = "another text"
			default:
				continue
			}
			return &Failure{Err: ErrUnmet, Wanted: fmt.Sprintf("%s: %s is %q", name, key, a.keys[key]), Had: had, again: true}
		}
		return nil
	})
}

// statusHas is the values wanted at JSON pointers of parliament's status.
type statusHas map[string]any

func (a statusHas) do(ctx context.Context, r *run) error {
	s, err := r.api.status(ctx)
	if err != nil {
		return err
	}
	if pointer, had := differs(s.all, a); had != nil {
		return &Failure{Err: ErrUnmet, Wanted: pointer + " is " + text(a[pointer]), Had: had.parliaments, again: true}
	}
	return nil
}

// linksAre is whether each link is to be up, by the name of either end.
type linksAre map[string]bool

func (a linksAre) do(ctx context.Context, r *run) error {
	s, err := r.api.status(ctx)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(a)) {
		i := slices.IndexFunc(s.links, func(l facts.LinkState) bool { return l.A == name || l.B == name })
		had := "no such link"
		if i >= 0 {
			if s.links[i].Up == a[name] {
				continue
			}
			had = "it " + upText(s.links[i].Up)
			for j, why := range s.links[i].Why {
				had += []string{": ", ", "}[min(j, 1)] + strings.TrimSpace(why.Enclosure+" "+why.Cause)
			}
		}
		return &Failure{Err: ErrUnmet, Wanted: "link " + name + " " + upText(a[name]), Had: had, again: true}
	}
	return nil
}

func upText(up bool) string {
	if up {
		return "up"
	}
	return "down"
}

// wait looks until it finds what is wanted, within a limit of site time.
type wait struct {
	limit time.Duration
	look  action
}

func (a wait) do(ctx context.Context, r *run) error { return r.poll(ctx, a.limit, a.look) }

// poll looks once more after the limit has passed, as at a high scale much site time goes by between two looks.
func (r *run) poll(ctx context.Context, limit time.Duration, a action) error {
	start, err := r.time(ctx)
	if err != nil {
		return err
	}
	for now, window := start, start; ; {
		err := a.do(ctx, r)
		var f *Failure
		if !errors.As(err, &f) || !f.again {
			return err
		}
		if now.scale != r.scale {
			return &Failure{Err: ErrScale, Wanted: scaleText(r.scale), Had: scaleText(now.scale)}
		}
		if now.site.Sub(start.site) >= limit {
			f.Err = ErrLimit
			return f
		}
		if real := now.real.Sub(window.real); real >= scaleWindow {
			went, should := now.site.Sub(window.site), time.Duration(r.scale*float64(real))
			switch {
			case r.scale == 0:
				f.Err = ErrPaused
				return f
			case went < should/2 || went > 2*should:
				return &Failure{Err: ErrScale, Wanted: fmt.Sprintf("%v of site time in %v", should, real), Had: went.String()}
			}
			window = now
		}
		if err := r.pause(ctx); err != nil {
			return err
		}
		if now, err = r.time(ctx); err != nil {
			return err
		}
	}
}

// pause lets a moment of real time pass before something is asked for again.
func (r *run) pause(ctx context.Context) error {
	t := r.cfg.Clock.NewTimer(pollEvery)
	defer t.Stop()
	select {
	case <-t.C():
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// reading is the site's time, and the runner's own when it was read.
type reading struct {
	site, real time.Time
	scale      float64
}

func (r *run) time(ctx context.Context) (reading, error) {
	var w timeWire
	if err := r.api.get(ctx, "clock", nil, &w); err != nil {
		return reading{}, err
	}
	if w.Now == nil || w.Scale == nil {
		return reading{}, noAnswerTo("clock")
	}
	return reading{*w.Now, r.cfg.Clock.Now(), *w.Scale}, nil
}

func (r *run) validity(ctx context.Context, wanted bool) error {
	s, err := r.api.status(ctx)
	if err != nil || s.valid == wanted {
		return err
	}
	if wanted {
		return &Failure{Err: ErrValidity, Wanted: "valid", Had: s.why}
	}
	return &Failure{Err: ErrValidity, Wanted: "not valid", Had: "valid"}
}
