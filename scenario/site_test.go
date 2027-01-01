// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

const (
	token    = "synthetic-token"
	user     = "root"
	password = "synthetic-Pass1"
	lead     = 100 * time.Millisecond
	bmcBoot  = 90 * time.Second // from AC until a BMC answers, in site time
	moveTime = 2 * time.Second  // that a plug is out on its way to another port
)

var epoch = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// passing is a clock whose time passes when somebody waits on it, and only then.
type passing struct{ *clock.Driven }

func (p passing) NewTimer(d time.Duration) clock.Timer {
	t := p.Driven.NewTimer(d)
	p.Advance(d)
	return t
}

// demo is the site of testdata/site.yaml: fake nodes, their Redfish, and a stand-in of parliament's API over them. It has no
// goroutine of its own: whatever is due is done when a request comes.
type demo struct {
	t     *testing.T
	clock passing
	model *facts.Model
	site  *site.Site
	nodes map[string]*fake.Node
	log   *events.Log
	cfg   Config

	mu        sync.Mutex
	scale     float64
	goes      float64 // how fast its time really goes, for each unit of scale
	from      time.Time
	base      time.Time
	waiting   []waitingAct
	lastID    int
	answersAt map[string]time.Time // when each BMC is up
	read      map[string]map[string]string
	why       []string
	acted     []actBody
	lingers   time.Duration // that a network takes over a fault, which the schedule has until then
	drop      uint64        // events up to this number are lost
	takes     time.Duration // of the runner's time, for each request to parliament
	switches  []string      // of its one network, nil where none runs
	faults    []waitingAct  // that are due, and which the network is not done with yet
	made      []waitingAct  // that it is done with
	intercept func(w http.ResponseWriter, r *http.Request) bool
}

type object = map[string]any

type waitingAct struct {
	ID    int
	At    time.Time
	Act   facts.Act
	Fault *faultBody // in place of Act
}

type faultBody struct {
	Network string `json:"network"`
	Kind    string `json:"kind"`
	Of      string `json:"of"`
	On      bool   `json:"on"`
}

// when is for each of what was acted, and nil for one at once.
type when struct {
	Act   string             `json:"act"`
	Body  json.RawMessage    `json:"body"`
	At    *string            `json:"at"`
	After *duration.Duration `json:"after"`
}

type actBody struct {
	Feed      *string `json:"feed"`
	On        *bool   `json:"on"`
	Bus       *string `json:"bus"`
	Broken    *bool   `json:"broken"`
	Path      *string `json:"path"`
	Out       *bool   `json:"out"`
	Place     *string `json:"place"`
	Size      *string `json:"size"`
	Enclosure *string `json:"enclosure"`

	Link  *string            `json:"link"`
	To    *string            `json:"to"`
	Loss  *float64           `json:"loss"`
	Delay *duration.Duration `json:"delay"`

	when *when
}

func newDemo(t *testing.T) *demo {
	f, err := os.Open("testdata/site.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.Read(f)
	if err != nil {
		t.Fatal(err)
	}
	d := &demo{t: t, clock: passing{clock.NewDriven(epoch)}, model: facts.New(s), site: s, nodes: map[string]*fake.Node{},
		log: events.New(1000), scale: 1, goes: 1, from: epoch, base: epoch, answersAt: map[string]time.Time{},
		read: map[string]map[string]string{}}
	d.cfg = Config{Token: token, Clock: d.clock, Enclosures: map[string]Enclosure{}, Dir: t.TempDir()}
	for name, e := range s.Enclosures {
		links := map[string]int{}
		for _, l := range s.Links {
			for _, end := range []site.End{l.A, l.B} {
				if end.Enclosure == name {
					links[end.Component] = end.Width
				}
			}
		}
		n := fake.New(d.clock.Driven, fake.Config{Feed: s.Kinds[e.Kind].Feed, Links: links})
		d.nodes[name] = n
		bmc := httptest.NewUnstartedServer(d.bmc(name))
		bmc.Config.ErrorLog = log.New(io.Discard, "", 0)
		bmc.StartTLS()
		t.Cleanup(bmc.Close)
		d.cfg.HTTP = bmc.Client() // every server of httptest has the one certificate
		d.cfg.Enclosures[name] = Enclosure{Redfish: bmc.Listener.Addr().String(), User: user, Password: password}
	}
	d.settle(epoch)
	d.log = events.New(1000)
	api := httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(api.Close)
	d.cfg.Address = api.Listener.Addr().String()
	return d
}

func (d *demo) run(text string) error {
	d.t.Helper()
	s, err := Read(strings.NewReader(text))
	if err != nil {
		d.t.Fatal(err)
	}
	// The demo's clock passes as somebody waits on it, so a wait that never ends would spin.
	ctx, cancel := context.WithTimeout(d.t.Context(), 30*time.Second)
	defer cancel()
	return Run(ctx, s, d.cfg)
}

func (d *demo) now() time.Time {
	return d.from.Add(time.Duration(float64(d.clock.Now().Sub(d.base)) * d.scale * d.goes))
}

// catchUp does what is due and then sees what the nodes did by themselves.
func (d *demo) catchUp() {
	now := d.now()
	for len(d.waiting) > 0 && !d.waiting[0].At.After(now) {
		w := d.waiting[0]
		d.waiting = d.waiting[1:]
		if w.Fault != nil {
			d.faults = append(d.faults, w)
			continue
		}
		d.apply(w.At, w.Act)
	}
	for len(d.faults) > 0 && !now.Before(d.faults[0].At.Add(d.lingers)) {
		f := d.faults[0]
		if !slices.Contains(d.switches, f.Fault.Of) {
			d.log.Append(events.Event{At: now, Kind: events.NetworkRefused, Key: "lan/switch-stop/" + f.Fault.Of,
				Value: "no-switch", ActID: f.ID})
		}
		d.made, d.faults = append(d.made, f), d.faults[1:]
	}
	d.settle(now)
}

func (d *demo) apply(at time.Time, a facts.Act) {
	if moved := d.model.Moves(a); moved != nil {
		d.wait(at.Add(moveTime), facts.Act{Plugged: &facts.PluggedAct{Links: moved}})
	}
	changes, err := d.model.Apply(a)
	if err != nil {
		d.t.Errorf("an act that was taken gave %v", err)
	}
	d.tell(at, changes)
	d.settle(at)
}

func (d *demo) tell(at time.Time, changes []facts.Change) {
	for _, c := range changes {
		d.log.Append(events.Event{At: at, Within: duration.Of(time.Millisecond), Kind: events.Fact,
			Enclosure: c.Enclosure, Key: c.Key, Value: c.Value, To: c.To, Loss: c.Loss, Delay: c.Delay})
	}
}

// settle reads the nodes and tells them what they should be, until nothing changes.
func (d *demo) settle(at time.Time) {
	for again := true; again; {
		again = false
		for _, name := range slices.Sorted(maps.Keys(d.nodes)) {
			m, err := d.nodes[name].Machine(context.Background())
			if err != nil {
				continue
			}
			has := map[string]string{}
			for k, v := range m.State {
				has[k] = v.Text
			}
			if last := d.read[name]; last != nil && last[fake.HostPower] != has[fake.HostPower] {
				d.log.Append(events.Event{At: at, Within: duration.Of(time.Millisecond), Kind: events.Change,
					Enclosure: name, Key: fake.HostPower,
					Value: has[fake.HostPower]})
			}
			d.read[name] = has
			changes, _ := d.model.Read(name, has)
			changes = append(changes, d.model.Settle()...)
			changes = append(changes, d.model.Confirm(name)...) // it was told of its AC by the last act
			d.tell(at, changes)
			again = d.correct(at, name, has) || again
		}
	}
}

func (d *demo) correct(at time.Time, name string, has map[string]string) bool {
	var acts []nodeapi.Act
	want := d.model.Want(name)
	feed := map[string]any{"feed": d.site.Kinds[d.site.Enclosures[name].Kind].Feed}
	switch dark := has[fake.NodePower] == "ac-off"; {
	case want.AC && dark:
		acts = append(acts, nodeapi.Act{Name: "machine-ac-restore", Body: feed})
		d.answersAt[name] = at.Add(bmcBoot)
	case !want.AC && !dark:
		acts = append(acts, nodeapi.Act{Name: "machine-ac-loss", Body: feed})
	}
	for component, port := range want.Ports {
		if has[component+".link-width"] != strconv.Itoa(port.Width) {
			body := map[string]any{"component": component, "width": port.Width}
			acts = append(acts, nodeapi.Act{Name: "machine-link", Body: body})
		}
	}
	for _, a := range acts {
		if err := d.nodes[name].Do(context.Background(), a); err != nil {
			d.t.Errorf("%s refused %s: %v", name, a.Name, err)
		}
	}
	return len(acts) > 0
}

func (d *demo) bmc(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.catchUp()
		m, _ := d.nodes[name].Machine(r.Context())
		if m.State[fake.NodePower].Text == "ac-off" || d.now().Before(d.answersAt[name]) {
			reset(d.t, w)
			return
		}
		if u, p, _ := r.BasicAuth(); r.URL.Path != "/redfish/v1" && (u != user || p != password) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		power := map[string]string{"on": "On", "off": "Off"}[m.State[fake.HostPower].Text]
		switch r.Method + " " + r.URL.Path {
		case "GET /redfish/v1":
			io.WriteString(w, `{"RedfishVersion": "1.17.0"}`)
		case "GET /redfish/v1/elsewhere":
			w.WriteHeader(http.StatusNotModified)
		case "GET /redfish/v1/Systems/host":
			json.NewEncoder(w).Encode(map[string]any{"PowerState": power, "Memory": map[string]any{"Total/GiB": 960},
				"Links":    []string{"a"},
				"AssetTag": nil})
		case "POST /redfish/v1/Systems/host/Actions/ComputerSystem.Reset":
			var body struct{ ResetType string }
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.ResetType != "ForceOff" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			d.nodes[name].Set(fake.HostPower, nodeapi.Value{Text: "off"})
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error": "a node's own words"}`)
		}
	}
}

// reset ends a connection as a node without AC does.
func reset(t *testing.T, w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		t.Error(err)
		return
	}
	tcp := conn.(*tls.Conn).NetConn().(*net.TCPConn)
	if err := errors.Join(tcp.SetLinger(0), tcp.Close()); err != nil {
		t.Error(err)
	}
}

// serve is as the API's document has it, but for what a test has it do in intercept.
func (d *demo) serve(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.clock.Advance(d.takes)
	if d.intercept != nil && d.intercept(w, r) {
		return
	}
	d.catchUp()
	documented(d.t, d.answers)(w, r)
}

func (d *demo) answers(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch path := r.Method + " " + r.URL.Path; path {
	case "GET /v0/status":
		state := d.model.State()
		enclosures := map[string]any{}
		for name := range d.nodes {
			enclosures[name] = map[string]any{"state": "joined", "life": 1, "powered": true}
		}
		answer(w, 200, map[string]any{"site": "demo", "run": "1", "seq": d.log.Last(), "now": d.now(), "scale": d.scale,
			"lead": duration.Of(lead), "mode": "free", "facts": state, "networks": map[string]any{},
			"enclosures": enclosures, "standIns": map[string]any{},
			"valid": len(d.why) == 0, "why": append([]string{}, d.why...)})
	case "GET /v0/schedule":
		entries := []object{}
		for _, w := range d.waiting {
			entries = append(entries, object{"id": w.ID, "due": w.At, "act": "facts-feed", "body": object{}})
		}
		for _, w := range d.faults {
			entries = append(entries, object{"id": w.ID, "due": w.At, "act": "networks-fault", "body": object{}})
		}
		answer(w, 200, map[string]any{"now": d.now(), "entries": entries})
	case "POST /v0/schedule/add":
		d.later(w, r)
	case "POST /v0/schedule/clear":
		var body struct{ ID int }
		if !decode(w, r, &body) {
			return
		}
		i := slices.IndexFunc(d.waiting, func(w waitingAct) bool { return w.ID == body.ID })
		if i < 0 {
			answer(w, 409, map[string]any{"reason": "not-pending"})
			return
		}
		d.waiting = slices.Delete(d.waiting, i, i+1)
		w.WriteHeader(204)
	case "GET /v0/clock":
		answer(w, 200, map[string]any{"now": d.now(), "scale": d.scale})
	case "POST /v0/clock/scale":
		var body struct {
			Scale *float64 `json:"scale"`
		}
		if !decode(w, r, &body) {
			return
		}
		if *body.Scale == 60 {
			answer(w, 409, map[string]any{"reason": "scale-refused",
				"enclosures": map[string]string{"sw-1": "host-vm-clock", "sw-2": "host-vm-clock"}})
			return
		}
		d.setScale(*body.Scale)
		answer(w, 200, map[string]any{"now": d.now(), "scale": d.scale})
	case "GET /v0/changes":
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		limit, err := strconv.Atoi(r.URL.Query().Get("max"))
		if err != nil {
			limit = 1000
		}
		is := d.log.After(after, limit)
		evs, next, whole := is.Events, is.Next, is.Whole
		answer(w, 200, map[string]any{"run": "1", "changes": append([]events.Event{}, evs...), "seq": next, "whole": whole &&
			after >= d.drop})
	case "POST /v0/snapshot", "POST /v0/restore":
		var body struct{ File string }
		if !decode(w, r, &body) {
			return
		}
		does := map[string]func(string) error{"POST /v0/snapshot": d.save, "POST /v0/restore": d.restore}[path]
		if err := does(body.File); err != nil {
			answer(w, http.StatusInternalServerError, map[string]any{"reason": "not-written"})
			return
		}
		all := map[string]any{"now": d.now(), "scale": d.scale, "doubts": append([]string{}, d.why...)}
		if path == "POST /v0/snapshot" {
			all["at"], all["seq"] = d.now(), d.log.Last()
		}
		answer(w, 200, all)
	case "POST /v0/networks/fault":
		d.fault(w, r, nil)
	case "GET /v0/operator/machine":
		d.machine(w, r.URL.Query().Get("enclosure"))
	default:
		if id, is := strings.CutPrefix(path, "POST /v0/operator/"); is {
			d.operate(w, r, id)
			return
		}
		fact, ok := strings.CutPrefix(path, "POST /v0/facts/")
		if !ok {
			answer(w, 404, map[string]any{"reason": "no-route"})
			return
		}
		d.act(w, r, fact, nil)
	}
}

func (d *demo) operate(w http.ResponseWriter, r *http.Request, id string) {
	var b struct {
		Enclosures []string
		Body       json.RawMessage
	}
	if !decode(w, r, &b) {
		return
	}
	if id == "machine-ac-loss" {
		held := map[string]string{}
		for _, name := range b.Enclosures {
			held[name] = "facts/enclosure"
		}
		answer(w, 409, map[string]any{"reason": "site-holds", "enclosures": held})
		return
	}
	if id == "machine-choose" {
		answer(w, 409, map[string]any{"reason": "held-by-another", "heldBy": map[string]string{b.Enclosures[0]: "sw-1"}})
		return
	}
	all := map[string]reconcile.Outcome{}
	for _, name := range b.Enclosures {
		out := reconcile.Outcome{At: d.now()}
		var refusal *nodeapi.Refusal
		switch err := d.nodes[name].Do(r.Context(), nodeapi.Act{Name: id, Body: b.Body}); {
		case err == nil:
			out.Done = true
		case errors.As(err, &refusal):
			out.Status, out.Reason = refusal.Status, refusal.Reason
		case errors.Is(err, nodeapi.ErrNoAct):
			out.Reason = reconcile.NoAct
		default:
			out.Reason = reconcile.NoAnswer
		}
		all[name] = out
		d.log.Append(events.Event{At: d.now(), Kind: events.Operator, Enclosure: name, Key: id, Value: out.Reason})
	}
	answer(w, 200, map[string]any{"at": d.now(), "enclosures": all})
}

func (d *demo) machine(w http.ResponseWriter, name string) {
	m, err := d.nodes[name].Machine(context.Background())
	if err != nil {
		answer(w, 502, map[string]any{"reason": "no-answer", "enclosure": name})
		return
	}
	state := []object{}
	for key, v := range m.State {
		state = append(state, object{"key": key, "value": v.Text, "validity": v.Validity})
	}
	answer(w, 200, object{"now": m.Now, "life": m.Life, "seq": m.Seq, "state": state})
}

type demoSaved struct {
	Nodes   map[string]json.RawMessage
	Facts   facts.Saved
	Waiting []reconcile.Left
	Doubts  []string
}

// save writes over no file, as parliament does not.
func (d *demo) save(file string) error {
	s := demoSaved{Nodes: map[string]json.RawMessage{}, Facts: d.model.Save(), Doubts: d.why}
	for name, n := range d.nodes {
		s.Nodes[name], _ = n.Snapshot(context.Background())
	}
	for _, w := range d.waiting {
		s.Waiting = append(s.Waiting, reconcile.Left{ID: w.ID, In: duration.Of(w.At.Sub(d.now())), Act: w.Act})
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(s), f.Close())
}

// restore tells of itself first, and then of all that it changed, at one instant. The BMCs of the snapshot are up.
func (d *demo) restore(file string) error {
	var s demoSaved
	b, err := os.ReadFile(file)
	if err = cmp.Or(err, json.Unmarshal(b, &s)); err != nil {
		return err
	}
	now := d.now()
	d.why = s.Doubts
	d.log.Restore(now, s.Doubts, d.log.Last())
	readings := map[string]facts.Reading{}
	for _, name := range slices.Sorted(maps.Keys(d.nodes)) {
		if err := d.nodes[name].Restore(context.Background(), s.Nodes[name]); err != nil {
			return err
		}
		m, _ := d.nodes[name].Machine(context.Background())
		has := map[string]string{}
		for k, v := range m.State {
			has[k] = v.Text
		}
		if has[fake.HostPower] != d.read[name][fake.HostPower] {
			d.log.Append(events.Event{At: now, Kind: events.Change, Enclosure: name, Key: fake.HostPower,
				Value: has[fake.HostPower]})
		}
		d.read[name], readings[name] = has, has
		delete(d.answersAt, name)
	}
	changes, err := d.model.Restore(s.Facts, readings)
	for _, c := range changes {
		d.log.Append(events.Event{At: now, Kind: events.Fact, Enclosure: c.Enclosure, Key: c.Key, Value: c.Value})
	}
	d.waiting = nil
	for _, l := range s.Waiting {
		d.waiting = append(d.waiting, waitingAct{ID: l.ID, At: now.Add(l.In.Duration), Act: l.Act})
	}
	return err
}

func (d *demo) setScale(scale float64) { d.from, d.base, d.scale = d.now(), d.clock.Now(), scale }

func (d *demo) later(w http.ResponseWriter, r *http.Request) {
	var b when
	if !decode(w, r, &b) {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(b.Body))
	if b.Act == "networks-fault" {
		d.fault(w, r, &b)
		return
	}
	fact, ok := strings.CutPrefix(b.Act, "facts-")
	if !ok || (b.At == nil) == (b.After == nil) {
		answer(w, 400, map[string]any{"reason": "bad-body"})
		return
	}
	d.act(w, r, fact, &b)
}

// fault has a slow network, which comes to what was due only as the next act is asked for at once: that is answered after them.
func (d *demo) fault(w http.ResponseWriter, r *http.Request, when *when) {
	var b faultBody
	if !decode(w, r, &b) {
		return
	}
	if d.switches == nil {
		answer(w, 400, map[string]any{"reason": "invalid"})
		return
	}
	if when != nil {
		at, err := time.Parse(time.RFC3339, *when.At)
		if err != nil {
			d.t.Error(err)
		}
		if at.Before(d.now()) {
			answer(w, 400, map[string]any{"reason": "past"})
			return
		}
		d.lastID++
		d.waiting = append(d.waiting, waitingAct{ID: d.lastID, At: at, Fault: &b})
		answer(w, 200, map[string]any{"id": d.lastID, "due": at})
		return
	}
	if !slices.Contains(d.switches, b.Of) {
		answer(w, 409, map[string]any{"reason": "no-switch"})
		return
	}
	answer(w, 200, map[string]any{"at": d.now()})
}

func (d *demo) act(w http.ResponseWriter, r *http.Request, fact string, when *when) {
	b := actBody{}
	if !decode(w, r, &b) {
		return
	}
	b.when = when
	var a facts.Act
	known := true
	switch {
	case fact == "feed" && b.Feed != nil && b.On != nil:
		a.Feed = &facts.FeedAct{Feed: *b.Feed, On: *b.On}
		_, known = d.site.Feeds[*b.Feed]
	case fact == "bus" && b.Bus != nil && b.Broken != nil:
		a.Bus = &facts.BusAct{Bus: *b.Bus, Broken: *b.Broken}
		_, known = d.site.Buses[*b.Bus]
	case fact == "path" && b.Path != nil && b.Out != nil:
		a.Path = &facts.PathAct{Path: *b.Path, Out: *b.Out}
	case fact == "link" && b.Link != nil:
		a.Link = &facts.LinkAct{Link: *b.Link, To: b.To, Loss: b.Loss, Delay: b.Delay}
	case fact == "enclosure" && b.Enclosure != nil && b.Out != nil:
		a.Enclosure = &facts.EnclosureAct{Enclosure: *b.Enclosure, Out: *b.Out}
	case fact == "leak" && b.Place != nil && b.Size != nil:
		a.Leak = &facts.LeakAct{Place: *b.Place, Size: *b.Size}
	default:
		answer(w, 400, map[string]any{"reason": "bad-body"})
		return
	}
	if !known {
		answer(w, 400, map[string]any{"reason": "invalid"})
		return
	}
	at := d.now()
	d.acted = append(d.acted, b)
	if when == nil {
		d.apply(at, a)
		answer(w, 200, map[string]any{"at": at})
		return
	}
	if when.At != nil {
		var err error
		if at, err = time.Parse(time.RFC3339, *when.At); err != nil || at.Before(d.now()) {
			answer(w, 400, map[string]any{"reason": "past"})
			return
		}
		if soonest := d.now().Add(lead); !at.After(soonest) { // it is done, and does not wait
			d.lastID++
			d.apply(soonest, a)
			answer(w, 200, map[string]any{"id": d.lastID, "due": soonest})
			return
		}
	} else {
		at = at.Add(when.After.Duration)
	}
	d.wait(at, a)
	answer(w, 200, map[string]any{"id": d.lastID, "due": at})
}

func (d *demo) wait(at time.Time, a facts.Act) {
	d.lastID++
	d.waiting = append(d.waiting, waitingAct{ID: d.lastID, At: at, Act: a})
	slices.SortStableFunc(d.waiting, func(a, b waitingAct) int { return a.At.Compare(b.At) })
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(into) != nil {
		answer(w, 400, map[string]any{"reason": "bad-body"})
		return false
	}
	return true
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}
