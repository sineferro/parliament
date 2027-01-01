// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/operator"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/libhootl/net/httpserver"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/parts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
	"github.com/sineferro/parliament/timing"
)

const (
	testToken = "a-token-of-the-test"
	failsafe  = 30 * time.Second // only so that what never comes fails
)

var epoch = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// client is not http.DefaultClient, as an httptest.Server that closes breaks the connections of that under all who use it.
var client = &http.Client{Transport: &http.Transport{}}

// rig is a served site of the enclosures a and b, whose nodes are in memory. They, the keeper and the site's time go by
// siteClock, which runs by itself. Only the API's own limits go by clock.
type rig struct {
	*testing.T
	ctx       context.Context
	clock     *clock.Driven
	siteClock *clock.Driven
	cfg       Config
	tokens    operator.Tokens
	nodes     map[string]*fake.Node
	old       string // the node that joins as a former one
	records   []fleet.Record
	started   []string // those of Start
	base      string
	stop      func() // ends the site, and returns when Serve did
}

// ports has nv0 with a cable, and two without.
var ports = map[string]int{"nv0": 2, "nv1": 2, "x4": 4}

func newRig(t *testing.T, change ...func(*rig)) *rig { return newRigOf(t, twoTrays(), change...) }

func twoTrays() *site.Site {
	return &site.Site{
		Places: map[string]site.Place{"r1": {}},
		Kinds:  map[string]site.Kind{"tray": {Feed: "feed-a", Ports: ports}},
		Feeds:  map[string]site.Feed{"whip": {}},
		Buses:  map[string]site.Bus{"bar": {From: []string{"a"}, Need: 1}},
		Loops:  map[string]site.Loop{"cool": {Serves: []string{"a"}}},
		Enclosures: map[string]site.Enclosure{
			"a": {Kind: "tray", From: []string{"whip"}, Need: 1},
			"b": {Kind: "tray", From: []string{"whip"}, Need: 1},
		},
		Links: []site.Link{{A: site.End{Enclosure: "a", Component: "nv0", Width: 2},
			B: site.End{Enclosure: "b", Component: "nv0", Width: 2}, Path: "cable"}},
	}
}

// running is a clock that goes on by itself, no faster than the wall's. A machine that is so busy that all here stands still for
// a while stops it too, so nothing is late for that, as it is by the wall's.
func running(t *testing.T) *clock.Driven {
	const step = 2 * time.Millisecond // far less than the lead of an act
	c := clock.NewDriven(epoch)
	over, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-over:
				return
			case <-time.After(step):
				c.Advance(step)
			}
		}
	}()
	t.Cleanup(func() { close(over); <-stopped })
	return c
}

// newRigOf is newRig of a site that has the enclosures of twoTrays.
func newRigOf(t *testing.T, s *site.Site, change ...func(*rig)) *rig {
	r := &rig{T: t, clock: clock.NewDriven(epoch), siteClock: running(t), nodes: map[string]*fake.Node{}}
	for name := range s.Enclosures {
		r.nodes[name] = fake.New(r.siteClock, fake.Config{Feed: "feed-a", Links: ports})
	}
	r.records = []fleet.Record{
		{Name: "a", Place: "r1", Unit: 3, Incarnation: 2,
			BMCs: []fleet.BMC{{Redfish: "127.0.0.1:1", IPMI: "127.0.0.1:2", User: "root", Password: "a-password",
				MACs: []fleet.MAC{{Role: "host", Path: "/nic", MAC: "02:00:00:00:00:01"}}}}},
		{Name: "b", Place: "r1", BMCs: []fleet.BMC{}, Attached: true, Unknown: []string{"bmcs"}},
	}
	log := events.New(20_000)
	tm := timing.New(r.siteClock, epoch, 1, func(e events.Event) { log.Append(e) })
	k := reconcile.New(s, facts.New(s), tm, log, r.siteClock, reconcile.Pace{Every: 5 * time.Millisecond, Limit: time.Second})
	r.tokens.Admin = func() string { return testToken }
	r.cfg = Config{Name: "demo", Keeper: k, Timing: tm, Log: log, Clock: r.clock, Errors: io.Discard,
		Plan: s, GraphQL: true,
		Records: func() []fleet.Record { return r.records },
		BMCClocks: func(context.Context, string, bool) ([]nodeapi.ControllerClock, error) {
			return nil, nodeapi.ErrNoAnswer
		},
		Start:    func(context.Context, string) error { return errors.New("nobody asked for this") },
		Networks: func() map[string]fabrics.Status { return map[string]fabrics.Status{} }}
	r.cfg.Site = snapshot.New(snapshot.Config{Of: snapshot.Of{Name: "demo"}, Plan: s, Keeper: k, Timing: tm, Log: log,
		Clock: r.siteClock, End: func(_ []string, restore func() bool) { restore() }})
	for _, f := range change {
		f(r)
	}
	for _, n := range r.nodes { // so that they are as they should be from the start
		n.Set("nv1.link-width", nodeapi.Value{Text: "0"})
		n.Set("x4.link-width", nodeapi.Value{Text: "0"})
	}
	limited, cancel := context.WithTimeout(t.Context(), failsafe)
	t.Cleanup(cancel)
	r.ctx = limited
	keeping, end := context.WithCancel(context.Background())
	kept := make(chan struct{})
	go func() { defer close(kept); k.Run(keeping) }()
	t.Cleanup(func() { end(); <-kept })
	for name, n := range r.nodes {
		var api nodeapi.Node = n
		if name == r.old {
			api = former{n, r.siteClock}
		}
		if err := k.Join(limited, reconcile.Newcomer{Enclosure: name, API: api, Incarnation: 1}); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.base = "http://" + l.Addr().String()
	serving, over := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() {
		served <- httpserver.Serve(serving, l, httpserver.Config{Handler: New(serving, r.cfg, r.tokens)})
	}()
	r.stop = func() {
		t.Helper()
		over()
		if err := await.Within(t, served, "the end of Serve"); err != nil {
			t.Errorf("Serve ended with %v", err)
		}
		served <- nil
	}
	t.Cleanup(r.stop)
	return r
}

func (r *rig) request(ctx context.Context, method, path, body string) *http.Request {
	r.Helper()
	req, err := http.NewRequestWithContext(ctx, method, r.base+path, strings.NewReader(body))
	if err != nil {
		r.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	return req
}

// call makes a request and gives the answer's status and JSON, nil for no body.
func (r *rig) call(method, path, body string) (int, any) {
	r.Helper()
	res, err := client.Do(r.request(r.ctx, method, path, body))
	if err != nil {
		r.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		r.Fatal(err)
	}
	var v any
	if len(b) > 0 && json.Unmarshal(b, &v) != nil {
		r.Fatalf("%s %s answered %q", method, path, b)
	}
	document(r).holds(r.T, exchange{method, path, body, res.StatusCode, v})
	return res.StatusCode, v
}

func (r *rig) get(path string) map[string]any {
	r.Helper()
	status, v := r.call("GET", path, "")
	m, ok := v.(map[string]any)
	if status != 200 || !ok {
		r.Fatalf("GET %s answered %d %v", path, status, v)
	}
	return m
}

// until waits for the event that is wanted, and gives it.
func (r *rig) until(what string, is func(events.Event) bool) events.Event {
	r.Helper()
	for seq := uint64(0); ; {
		page := r.cfg.Log.After(seq, 1000)
		evs, next := page.Events, page.Next
		for _, e := range evs {
			if is(e) {
				return e
			}
		}
		seq = next
		r.cfg.Log.Follow(r.ctx, seq, 1)
		if err := r.ctx.Err(); err != nil {
			r.Fatalf("%s: %v", what, err)
		}
	}
}

func siteInstant(t *testing.T, v any) time.Time {
	t.Helper()
	text, _ := v.(string)
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatalf("%v is no instant", v)
	}
	return at
}

func jsonOf(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestStatus(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	from := r.cfg.Timing.Now()
	got := r.get("/v0/status")
	to := r.cfg.Timing.Now()
	if now := siteInstant(t, got["now"]); now.Before(from) || now.After(to) {
		t.Errorf("now is %v, want from %v to %v", now, from, to)
	}
	enclosures, _ := got["enclosures"].(map[string]any)
	a, _ := enclosures["a"].(map[string]any)
	feeds, _ := got["facts"].(map[string]any)["feeds"].(map[string]any)
	if a["state"] != "joined" || feeds["whip"] == nil {
		t.Errorf("it gives a as %v and the feeds as %v", a, feeds)
	}
	if lead := length(t, got["lead"]); lead < 100*time.Millisecond || lead > time.Second {
		t.Errorf("the lead is %v", got["lead"])
	}
	if run, _ := got["run"].(string); run == "" || r.get("/v0/changes")["run"] != run {
		t.Errorf("the run is %v, and that of the events another", got["run"])
	} else if newRig(t).get("/v0/status")["run"] == run {
		t.Errorf("another start is run %v too", run)
	}
	if seq, _ := got["seq"].(float64); seq != float64(r.cfg.Log.Last()) {
		t.Errorf("the last event is %v, want %d", got["seq"], r.cfg.Log.Last())
	}
	for _, key := range []string{"now", "run", "seq", "lead", "facts", "enclosures"} {
		delete(got, key)
	}
	want := jsonOf(t, `{"site": "demo", "mode": "free", "scale": 1, "valid": true, "why": [], "networks": {},
		"standIns": {"tray": ["a-cable-moves-in-2-s", "delivers-while-it-has-ac", "deployment-id-is-its-own", "leak-is-not-told",
			"link-returns-with-power", "load-is-not-read", "loop-is-not-told",
			"loss-and-delay-are-not-told", "position-is-not-told",
			"powered-while-it-has-ac", "share-is-not-told"]}}`)
	if !reflect.DeepEqual(any(got), want) {
		t.Errorf("the rest is %v\nwant %v", got, want)
	}
}

func TestActs(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	acts := []struct{ path, members string }{
		{"feed", `"feed": "whip", "on": false`},
		{"bus", `"bus": "bar", "broken": true`},
		{"loop", `"loop": "cool", "state": "lost"`},
		{"path", `"path": "cable", "out": true`},
		{"link", `"link": "a/nv0", "to": "b/nv1"`},
		{"link", `"link": "a/nv0", "loss": 0.25`},
		{"link", `"link": "a/nv0", "delay": "2ms"`},
		{"leak", `"place": "r1", "size": "small"`},
		{"enclosure", `"enclosure": "a", "out": true`},
	}
	want := []any{}
	for i, a := range acts {
		ahead := time.Duration(i+1) * time.Hour
		from := r.cfg.Timing.Now()
		status, got := r.call("POST", "/v0/schedule/add", `{"act": "facts-`+a.path+`", "body": {`+a.members+`}, "after": `+
			jsonText(ahead.String())+`}`)
		to := r.cfg.Timing.Now()
		m, _ := got.(map[string]any)
		if status != 200 || len(m) != 2 || m["id"] != float64(i+1) {
			t.Fatalf("%s answered %d %v", a.path, status, got)
		}
		if at := siteInstant(t, m["due"]); at.Before(from.Add(ahead)) || at.After(to.Add(ahead)) {
			t.Errorf("%s is for %v, want %v after %v", a.path, at, ahead, from)
		}
		want = append(want, map[string]any{"id": m["id"], "due": m["due"], "act": "facts-" + a.path,
			"body": jsonOf(t, `{`+a.members+`}`)})
	}
	if got := r.get("/v0/schedule")["entries"]; !reflect.DeepEqual(got, any(want)) {
		t.Errorf("there wait %v\nwant %v", got, want)
	}

	if status, body := r.call("POST", "/v0/schedule/clear", `{"id": 2}`); status != 204 || body != nil {
		t.Errorf("taking the second back answered %d %v", status, body)
	}
	if status, body := r.call("POST", "/v0/schedule/clear", `{"id": 2}`); status != 409 ||
		!reflect.DeepEqual(body, any(map[string]any{"reason": "not-pending"})) {
		t.Errorf("taking it back again answered %d %v", status, body)
	}
	if got := r.get("/v0/schedule")["entries"].([]any); len(got) != len(acts)-1 || got[1].(map[string]any)["id"] != 3. {
		t.Errorf("without the second there wait %v", got)
	}
	if status, _ := r.call("POST", "/v0/schedule/clear", `{"all": true}`); status != 204 {
		t.Errorf("taking all back answered %d", status)
	}
	if got := r.get("/v0/schedule"); !reflect.DeepEqual(got["entries"], any([]any{})) || siteInstant(t, got["now"]).IsZero() {
		t.Errorf("after that the schedule is %v", got)
	}
}

// An act on a leak takes an instant as the others do, and each is given back in UTC.
func TestActAtAnInstant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i, act := range [][2]string{{"feed", `"feed": "whip", "on": false`}, {"leak", `"place": "a", "size": "large"`}} {
		at := epoch.Add(5 * time.Hour)
		there := at.In(time.FixedZone("", 2*3600)).Format(time.RFC3339)
		status, got := r.call("POST", "/v0/schedule/add", `{"act": "facts-`+act[0]+`", "body": {`+act[1]+`}, "at": "`+there+`"}`)
		want := any(map[string]any{"id": float64(i + 1), "due": "2030-01-01T05:00:00Z"})
		if status != 200 || !reflect.DeepEqual(got, want) {
			t.Errorf("answered %d %v, want %v", status, got, want)
		}
	}
}

func TestActAtOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	status, got := r.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`)
	if m, _ := got.(map[string]any); status != 200 || len(m) != 1 || siteInstant(t, m["at"]).Before(epoch) {
		t.Errorf("answered %d %v", status, got)
	}
	for name, n := range r.nodes {
		if m, err := n.Machine(r.ctx); err != nil || m.State[fake.NodePower].Text != "ac-off" {
			t.Errorf("%s has %v, %v once the act was answered", name, m.State[fake.NodePower], err)
		}
	}
}

func TestRestoreOutlivesItsClient(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	snap := r.taken()
	file := filepath.Join(t.TempDir(), "s")
	if err := snapshot.Write(file, giving(snap)); err != nil {
		t.Fatal(err)
	}
	for _, n := range r.nodes {
		n.Delay(20*time.Millisecond, 20*time.Millisecond)
	}
	begun := map[string]func() bool{
		"/v0/restore": func() bool { return r.cfg.Timing.Scale() == 0 },
		"/v0/snapshot": func() bool {
			entries, _ := r.nodes["a"].Entries(r.ctx)
			return slices.ContainsFunc(entries, func(e nodeapi.Entry) bool {
				return e.Act == nodeapi.SnapshotTake && e.State == nodeapi.Pending
			})
		},
	}
	leaves := func(path, name string) {
		t.Helper()
		ctx, leave := context.WithCancel(r.ctx)
		gone := make(chan struct{})
		go func() {
			defer close(gone)
			if res, err := client.Do(r.request(ctx, "POST", path, `{"file": "`+name+`"}`)); err == nil {
				res.Body.Close()
			}
		}()
		for !begun[path]() && r.ctx.Err() == nil {
			runtime.Gosched()
		}
		leave()
		<-gone
		if err := r.cfg.Site.SetScale(r.ctx, 1); err != nil { // which waits for its turn
			t.Fatalf("after %s: %v", path, err)
		}
	}
	leaves("/v0/restore", file)
	r.until("the restore", func(e events.Event) bool { return e.Kind == events.Restored })
	leaves("/v0/snapshot", file+"2")
	for r.ctx.Err() == nil { // the file is written once the turn is over
		if _, err := r.cfg.Site.Read(file + "2"); err == nil {
			return
		}
		runtime.Gosched()
	}
	t.Error("the snapshot was not written")
}

// The keeper would tell the nodes in the end, and yet not at one instant. So they are looked at just as the act is over.
func TestActOutlivesItsClient(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, n := range r.nodes {
		n.Delay(20*time.Millisecond, 20*time.Millisecond)
	}
	gone, leave := context.WithCancel(r.ctx)
	leave()
	s := &server{Config: r.cfg, site: r.ctx}
	w := httptest.NewRecorder()
	s.handler(r.tokens).ServeHTTP(w, r.request(gone, "POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`))
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	for name, n := range r.nodes {
		n.Delay(0, 0)
		if m, err := n.Machine(r.ctx); err != nil || m.State[fake.NodePower].Text != reconcile.ACOff {
			t.Errorf("%s was not told: it has %v, %v", name, m.State[fake.NodePower], err)
		}
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) {
		r.nodes["b"] = fake.New(r.siteClock, fake.Config{Feed: "feed-a", Links: ports, Guest: true})
		r.cfg.Start = func(context.Context, string) error {
			return fleet.ErrNotExited
		}
	})
	const act = "/v0/facts/feed"
	const add, feed = "/v0/schedule/add", `{"act": "facts-feed", "body": {"feed": "whip", "on": true}, `
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		reason, enclosure        string
	}{
		{"no JSON", "POST", act, `feed`, 400, "bad-body", ""},
		{"nothing", "POST", act, ``, 400, "bad-body", ""},
		{"more after it", "POST", act, `{"feed": "whip", "on": true} {}`, 400, "bad-body", ""},
		{"an unknown member", "POST", act, `{"feed": "whip", "on": true, "of": 1}`, 400, "bad-body", ""},
		{"another act's member", "POST", act, `{"feed": "whip", "on": true, "out": true}`, 400, "bad-body", ""},
		{"a member of another type", "POST", act, `{"feed": "whip", "on": "yes"}`, 400, "bad-body", ""},
		{"64 KiB", "POST", act, `{"feed": "whip", "on": true` + strings.Repeat(" ", 64<<10) + `}`, 413, "too-large", ""},
		{"both instants", "POST", add, feed + `"after": "1h", "at": "2031-01-01T00:00:00Z"}`,
			400, "bad-body", ""},
		{"no feed", "POST", act, `{"on": true}`, 400, "bad-body", ""},
		{"no on", "POST", act, `{"feed": "whip"}`, 400, "bad-body", ""},
		{"no bus", "POST", "/v0/facts/bus", `{"broken": true}`, 400, "bad-body", ""},
		{"no broken", "POST", "/v0/facts/bus", `{"bus": "bar"}`, 400, "bad-body", ""},
		{"no loop", "POST", "/v0/facts/loop", `{"state": "ok"}`, 400, "bad-body", ""},
		{"no state", "POST", "/v0/facts/loop", `{"loop": "cool"}`, 400, "bad-body", ""},
		{"no path", "POST", "/v0/facts/path", `{"out": true}`, 400, "bad-body", ""},
		{"no out", "POST", "/v0/facts/path", `{"path": "cable"}`, 400, "bad-body", ""},
		{"no place", "POST", "/v0/facts/leak", `{"size": "none"}`, 400, "bad-body", ""},
		{"no size", "POST", "/v0/facts/leak", `{"place": "r1"}`, 400, "bad-body", ""},
		{"no enclosure", "POST", "/v0/facts/enclosure", `{"out": true}`, 400, "bad-body", ""},
		{"no out of an enclosure", "POST", "/v0/facts/enclosure", `{"enclosure": "a"}`, 400, "bad-body", ""},
		{"no link", "POST", "/v0/facts/link", `{"loss": 0.5, "delay": "1s"}`, 400, "bad-body", ""},
		{"nothing of a link", "POST", "/v0/facts/link", `{"link": "a/nv0"}`, 400, "bad-body", ""},
		{"two things of a link", "POST", "/v0/facts/link", `{"link": "a/nv0", "loss": 0.5, "delay": "1s"}`, 400, "bad-body", ""},
		{"a loss of another type", "POST", "/v0/facts/link", `{"link": "a/nv0", "loss": "all"}`, 400, "bad-body", ""},
		{"the end of a move", "POST", "/v0/facts/plugged", `{"links": ["a/nv0"]}`, 404, "no-route", ""},
		{"no scale", "POST", "/v0/clock/scale", `{}`, 400, "bad-body", ""},

		{"an instant in the act itself", "POST", act, `{"feed": "whip", "on": true, "after": "10s"}`, 400, "bad-body", ""},
		{"a time that is a number", "POST", add, feed + `"after": 10}`, 400, "bad-body", ""},
		{"no length of time", "POST", add, feed + `"after": "soon"}`, 400, "bad-body", ""},
		{"no instant", "POST", add, feed + `"at": "noon"}`, 400, "bad-body", ""},
		{"no such state", "POST", "/v0/facts/loop", `{"loop": "cool", "state": "warm"}`, 400, "bad-body", ""},
		{"a loss of more than all", "POST", "/v0/facts/link", `{"link": "a/nv0", "loss": 1.5}`, 400, "bad-body", ""},
		{"an instant that is a number", "POST", add, feed + `"at": 10}`, 400, "bad-body", ""},
		{"a delay without end", "POST", "/v0/facts/link", `{"link": "a/nv0", "delay": "1h1ns"}`, 400, "bad-body", ""},
		{"a delay below none", "POST", "/v0/facts/link", `{"link": "a/nv0", "delay": "-1ns"}`, 400, "bad-body", ""},
		{"a delay without a unit", "POST", "/v0/facts/link", `{"link": "a/nv0", "delay": "5"}`, 400, "bad-body", ""},
		{"a delay that is a number", "POST", "/v0/facts/link", `{"link": "a/nv0", "delay": 5}`, 400, "bad-body", ""},
		{"a port of another width", "POST", "/v0/facts/link", `{"link": "a/nv0", "to": "b/x4"}`, 400, "bad-body", ""},
		{"a port that is a link's a", "POST", "/v0/facts/link", `{"link": "a/nv0", "to": "a/nv0"}`, 409, "conflict", ""},
		{"no such scale", "POST", "/v0/clock/scale", `{"scale": 61}`, 400, "bad-body", ""},
		{"no file", "POST", "/v0/snapshot", `{}`, 400, "bad-body", ""},
		{"no file to restore", "POST", "/v0/restore", `{}`, 400, "bad-body", ""},
		{"a file beside the client", "POST", "/v0/snapshot", `{"file": "s"}`, 400, "bad-body", ""},
		{"such a file to restore", "POST", "/v0/restore", `{"file": "s"}`, 400, "bad-body", ""},
		// It is found out before the site is paused, which b refuses.
		{"a file that cannot be made", "POST", "/v0/snapshot", `{"file": "/none/s"}`, 404, "no-file", ""},
		{"events from nowhere", "GET", "/v0/changes?after=-1", ``, 400, "bad-body", ""},
		{"one of two numbers", "GET", "/v0/changes?after=1&after=2", ``, 400, "bad-body", ""},
		{"no events", "GET", "/v0/changes?max=0", ``, 400, "bad-body", ""},
		{"no wait", "GET", "/v0/changes?wait=5", ``, 400, "bad-body", ""},
		{"a wait before now", "GET", "/v0/changes?wait=-500ms", ``, 400, "bad-body", ""},
		{"a wait too long", "GET", "/v0/changes?wait=1m1ms", ``, 400, "bad-body", ""},
		{"a misspelt query", "GET", "/v0/changes?afer=5", ``, 400, "bad-body", ""},

		{"an instant before now", "POST", add, feed + `"at": "2029-12-31T23:59:59Z"}`, 400, "past", ""},
		{"a delay before now", "POST", add, feed + `"after": "-1ns"}`, 400, "past", ""},

		{"no such feed", "POST", act, `{"feed": "bar", "on": true}`, 400, "invalid", ""},
		{"no such link", "POST", "/v0/facts/link", `{"link": "b/nv0", "loss": 0.5}`, 400, "invalid", ""},
		{"no such port", "POST", "/v0/facts/link", `{"link": "a/nv0", "to": "b/nv9"}`, 400, "invalid", ""},
		{"no act that waits", "POST", "/v0/schedule/clear", `{"id": 1}`, 400, "no-entry", ""},
		{"no act's number", "POST", "/v0/schedule/clear", `{"id": "one"}`, 400, "bad-body", ""},
		{"an act that cannot wait", "POST", add, `{"act": "restore", "body": {"file": "/x"}, "after": "1s"}`, 400, "no-act", ""},
		{"a later act on nothing", "POST", add, `{"act": "facts-feed", "body": {"feed": "x", "on": true}, "after": "1s"}`, 400,
			"invalid", ""},
		{"another run's status", "POST", "/v0/accept", `{"run": "x", "seq": 9}`, 409, "other-run", ""},
		{"an accept of nothing", "POST", "/v0/accept", `{}`, 400, "bad-body", ""},
		{"no such file", "POST", "/v0/restore", `{"file": "/none/s"}`, 404, "no-file", ""},
		{"no such enclosure", "POST", "/v0/enclosures/start", `{"enclosure": "c"}`, 400, "invalid", ""},
		{"no route", "GET", "/v0/nodes", ``, 404, "no-route", ""},
		{"another method", "POST", "/v0/status", ``, 405, "no-method", ""},

		{"a scale with a guest", "POST", "/v0/clock/scale", `{"scale": 10}`, 409, "scale-refused", "b"},
		{"a node that is not started here", "POST", "/v0/enclosures/start", `{"enclosure": "a"}`, 409, "not-exited", "a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			want := map[string]any{"reason": c.reason}
			switch {
			case c.reason == "scale-refused":
				want["enclosures"] = map[string]any{c.enclosure: "host-vm-clock"}
			case c.enclosure != "":
				want["enclosure"] = c.enclosure
			}
			status, got := r.call(c.method, c.path, c.body)
			got = apart(got)
			if status != c.status || !reflect.DeepEqual(got, any(want)) {
				t.Errorf("answered %d %v, want %d %v", status, got, c.status, want)
			}
		})
	}
	waits := r.get("/v0/schedule")["entries"].([]any)
	if got := r.get("/v0/status"); len(waits) != 0 || got["scale"] != 1. {
		t.Errorf("after them there wait %v and the scale is %v", waits, got["scale"])
	}
}

func TestWhyANodeDoesNotStart(t *testing.T) {
	t.Parallel()
	var gave *fleet.StartError
	r := newRig(t, func(r *rig) { r.cfg.Start = func(context.Context, string) error { return gave } })
	taken := func(network string, port int, why error) error {
		var at net.Addr = &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
		if network == "udp" {
			at = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
		}
		return &net.OpError{Op: "listen", Net: network, Addr: at, Err: os.NewSyscallError("bind", why)}
	}
	for _, c := range []struct {
		err  fleet.StartError
		want string
	}{
		{fleet.StartError{Err: fleet.ErrDeadline}, `"cause": "not-ready"`},
		{fleet.StartError{Err: fleet.ErrRecord}, `"cause": "no-record"`},
		{fleet.StartError{Err: fmt.Errorf("%w: %w", fleet.ErrProgram, fs.ErrNotExist)}, `"cause": "cannot-run"`},
		{fleet.StartError{Err: fleet.ErrExited, Code: 3}, `"cause": "exited"`},
		{fleet.StartError{Err: fleet.ErrExited, Listen: taken("tcp", 443, syscall.EACCES)},
			`"cause": "not-permitted", "address": "tcp 127.0.0.1:443"`},
		{fleet.StartError{Err: fleet.ErrExited, Listen: taken("udp", 623, syscall.EADDRINUSE)},
			`"cause": "address-in-use", "address": "udp 127.0.0.1:623"`},
		{fleet.StartError{Err: fleet.ErrExited, Listen: taken("tcp", 443, syscall.EADDRNOTAVAIL)},
			`"cause": "address-not-here", "address": "tcp 127.0.0.1:443"`},
		{fleet.StartError{Err: fleet.ErrExited, Listen: taken("tcp", 443, syscall.EMFILE)},
			`"cause": "cannot-listen", "address": "tcp 127.0.0.1:443"`},
		{fleet.StartError{Err: errors.New("something of the system")}, ``},
	} {
		gave = &c.err
		text := `{"reason": "not-started", "enclosure": "b"`
		if c.want != "" {
			text += ", " + c.want
		}
		if status, got := r.call("POST", "/v0/enclosures/start", `{"enclosure": "b"}`); status != 502 || !reflect.DeepEqual(got,
			jsonOf(t, text+"}")) {
			t.Errorf("%v answered %d %v", gave, status, got)
		}
	}
}

// A start in a part of which nothing is heard says so, as an act of a node there does.
func TestAStartInAPartThatIsLost(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) { r.cfg.Start = func(context.Context, string) error { return parts.ErrLost } })
	if status, got := r.call("POST", "/v0/enclosures/start", `{"enclosure": "b"}`); status != 502 ||
		!reflect.DeepEqual(got, jsonOf(t, `{"reason": "part-unknown", "enclosure": "b"}`)) {
		t.Errorf("answered %d %v", status, got)
	}
}

func TestScale(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	from := r.cfg.Timing.Now()
	status, got := r.call("POST", "/v0/clock/scale", `{"scale": 10}`)
	m, _ := got.(map[string]any)
	if status != 200 || len(m) != 2 || m["scale"] != 10. || siteInstant(t, m["now"]).Before(from) {
		t.Errorf("answered %d %v", status, got)
	}
	if got := r.get("/v0/clock"); got["scale"] != 10. || siteInstant(t, got["now"]).Before(siteInstant(t, m["now"])) {
		t.Errorf("then the time is %v", got)
	}
	for name, n := range r.nodes {
		if c, err := n.Clock(r.ctx); err != nil || c.Scale != 10 {
			t.Errorf("%s goes at %v, %v", name, c.Scale, err)
		}
	}
}

// The keeper has its part in a change of the scale: it moves an act that nobody could be told of in time.
func TestScaleMovesAnActThatWaits(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, got := r.call("POST", "/v0/schedule/add",
		`{"act": "facts-path", "body": {"path": "cable", "out": true}, "after": "1s"}`)
	asked := siteInstant(t, got.(map[string]any)["due"])
	r.call("POST", "/v0/clock/scale", `{"scale": 60}`)
	out := r.until("the cable", func(e events.Event) bool { return e.Key == "path/cable" })
	if !out.At.After(asked) {
		t.Errorf("the cable was pulled at %v, asked for %v; want later", out.At, asked)
	}
}

func TestEvents(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	last := r.cfg.Log.After(math.MaxUint64, 0).Next
	for _, value := range []string{"1", "2", "3"} {
		r.cfg.Log.Append(events.Event{At: epoch, Kind: events.Gap, Value: value})
	}
	page := func(query url.Values) (values []string, next uint64, whole bool) {
		t.Helper()
		got := r.get("/v0/changes?" + query.Encode())
		for _, e := range got["changes"].([]any) {
			values = append(values, e.(map[string]any)["value"].(string))
		}
		return values, uint64(got["seq"].(float64)), got["whole"].(bool)
	}
	after := func(n uint64) string { return jsonText(n) }
	if v, next, whole := page(url.Values{"after": {after(last)}}); !reflect.DeepEqual(v, []string{"1", "2", "3"}) ||
		next != last+3 || !whole {
		t.Errorf("all are %v, %d, %v", v, next, whole)
	}
	if v, next, whole := page(url.Values{"after": {after(last + 1)}, "max": {"1"}}); !reflect.DeepEqual(v, []string{"2"}) ||
		next != last+2 || !whole {
		t.Errorf("a page is %v, %d, %v", v, next, whole)
	}
	// Another run's number: waiting would hide that.
	if v, next, whole := page(url.Values{"after": {after(last + 9)}, "wait": {"1m"}}); v != nil || next != last+3 || whole {
		t.Errorf("past the last are %v, %d, %v", v, next, whole)
	}
}

func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }

// waiting starts a request for the next event, and returns once it waits.
func (r *rig) waiting(ctx context.Context) <-chan map[string]any {
	r.Helper()
	last := r.cfg.Log.After(math.MaxUint64, 0).Next
	answers := make(chan map[string]any, 1)
	go func() {
		defer close(answers)
		res, err := client.Do(r.request(ctx, "GET", "/v0/changes?wait=59500ms&after="+jsonText(last), ""))
		if err != nil {
			return
		}
		defer res.Body.Close()
		var m map[string]any
		if json.NewDecoder(res.Body).Decode(&m) == nil {
			answers <- m
		}
	}()
	if err := r.clock.BlockUntil(1, failsafe); err != nil {
		r.Fatal(err)
	}
	return answers
}

func TestEventsWait(t *testing.T) {
	t.Parallel()
	t.Run("for an event", func(t *testing.T) {
		r := newRig(t)
		answers := r.waiting(r.ctx)
		r.cfg.Log.Append(events.Event{Kind: events.Gap})
		if got := <-answers; got == nil || len(got["changes"].([]any)) != 1 {
			t.Errorf("answered %v", got)
		}
	})
	t.Run("until it is over", func(t *testing.T) {
		r := newRig(t)
		answers := r.waiting(r.ctx)
		r.clock.Advance(time.Minute)
		if got := <-answers; got == nil || !reflect.DeepEqual(got["changes"], any([]any{})) || got["whole"] != true {
			t.Errorf("answered %v", got)
		}
	})
	t.Run("until the client goes", func(t *testing.T) {
		r := newRig(t)
		ctx, leave := context.WithCancel(r.ctx)
		r.waiting(ctx)
		leave()
		for r.clock.Waiters() > 0 {
			if r.ctx.Err() != nil {
				t.Fatal("it waits on")
			}
			time.Sleep(time.Millisecond)
		}
	})
	t.Run("until the site goes", func(t *testing.T) {
		r := newRig(t)
		r.waiting(r.ctx)
		r.stop() // and the driven clock never ends the wait, nor the grace that Serve gives
	})
}

func TestValid(t *testing.T) {
	t.Parallel()
	why := func(r *rig) []any {
		got := r.get("/v0/status")
		if got["valid"] != (len(got["why"].([]any)) == 0) {
			t.Errorf("valid is %v with why %v", got["valid"], got["why"])
		}
		return got["why"].([]any)
	}
	for _, c := range []struct {
		kind string
		want []any
	}{
		{events.ForeignScale, []any{"foreign-scale"}},
		{events.Contested, []any{"contested"}},
		{events.Late, []any{"late"}},
		{events.Missed, []any{"missed"}},
		{events.Refused, []any{"refused"}},
		{events.Reasserted, []any{}},
		{events.Lost, []any{}}, // the keeper says who is lost now
		{events.Gap, []any{}},
	} {
		t.Run(c.kind, func(t *testing.T) {
			r := newRig(t)
			r.cfg.Log.Append(events.Event{Kind: c.kind, Enclosure: "a"})
			if got := why(r); !reflect.DeepEqual(got, c.want) {
				t.Errorf("why is %v, want %v", got, c.want)
			}
		})
	}
	t.Run("lost and back", func(t *testing.T) {
		r := newRig(t)
		r.nodes["a"].Silence()
		r.until("a lost", func(e events.Event) bool { return e.Kind == events.Lost && e.Enclosure == "a" })
		if got := why(r); !reflect.DeepEqual(got, []any{"lost"}) {
			t.Errorf("why is %v", got)
		}
		r.cfg.Keeper.Leave("b")
		if got := why(r); !reflect.DeepEqual(got, []any{"absent", "lost"}) {
			t.Errorf("without b too why is %v", got)
		}
		r.nodes["a"].Answer()
		r.until("a back", func(e events.Event) bool { return e.Kind == events.Back && e.Enclosure == "a" })
		if err := r.cfg.Keeper.Join(r.ctx, reconcile.Newcomer{Enclosure: "b", API: r.nodes["b"], Incarnation: 1}); err != nil {
			t.Fatal(err)
		}
		if got := why(r); len(got) != 0 {
			t.Errorf("with both back why is %v", got)
		}
	})
	t.Run("differs", func(t *testing.T) {
		r := newRig(t, func(r *rig) {
			// It has no feed, so it refuses the act that takes its AC.
			r.nodes["a"] = fake.New(r.siteClock, fake.Config{Links: ports})
		})
		// Only the keeper's next read of the node shows it, and nothing tells of that.
		until := func(on, want bool) {
			t.Helper()
			if _, err := r.cfg.Keeper.Act(r.ctx, time.Time{}, facts.Act{Feed: &facts.FeedAct{Feed: "whip", On: on}}); err != nil {
				t.Fatal(err)
			}
			for slices.Contains(why(r), any("differs")) != want {
				if r.ctx.Err() != nil {
					t.Fatalf("with the feed on %v why is %v", on, why(r))
				}
				time.Sleep(time.Millisecond)
			}
		}
		until(false, true)
		until(true, false)
	})
	differs := func(long bool) []reconcile.Difference { return []reconcile.Difference{{Key: "k", Long: long}} }
	for _, c := range []struct {
		is   reconcile.Enclosure
		want []string
	}{
		{reconcile.Enclosure{State: reconcile.Joining}, []string{"absent"}},
		{reconcile.Enclosure{State: reconcile.TokenRefused}, []string{"token-refused"}},
		{reconcile.Enclosure{State: reconcile.Joined, Differs: differs(false)}, []string{}},
		{reconcile.Enclosure{State: reconcile.Joined, Differs: differs(true)}, []string{"differs"}},
	} {
		state := reconcile.State{Enclosures: map[string]reconcile.Enclosure{"a": c.is}}
		if got := whyNot(state, nil, false); !slices.Equal(got, c.want) {
			t.Errorf("with %+v why is %v, want %v", c.is, got, c.want)
		}
	}
	apart := reconcile.State{Parts: map[string]reconcile.Part{"p1": {ClockOff: duration.Of(-time.Second)}, "p2": {}}}
	if got := whyNot(apart, nil, false); !slices.Equal(got, []string{"part-clock"}) {
		t.Errorf("with the clock of a part off why is %v", got)
	}
}

// A site that is to become a snapshot is not valid, whatever its state is, and cannot be accepted as that.
func TestRestoringIsNotValid(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	is := func(when string, valid bool, why ...any) {
		t.Helper()
		s := r.get("/v0/status")
		body := fmt.Sprintf(`{"run": %q, "seq": %v}`, s["run"], s["seq"])
		_, accepted := r.call("POST", "/v0/accept", body)
		want := append([]any{}, why...)
		if a := accepted.(map[string]any); s["valid"] != valid || !reflect.DeepEqual(s["why"], want) || a["valid"] != valid ||
			!reflect.DeepEqual(a["why"], want) {
			t.Errorf("%s it is %v for %v, and accepted as %v", when, s["valid"], s["why"], a)
		}
	}
	is("before", true)
	one, other := r.cfg.Site.Becoming(), r.cfg.Site.Becoming()
	one()
	one()
	is("while it becomes one", false, "restoring")
	other()
	is("after", true)
}

func TestEnclosures(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.cfg.Keeper.Leave("b")
	_, got := r.call("GET", "/v0/enclosures", "")
	want := jsonOf(t, `[{"name": "a", "place": "r1", "unit": 3, "incarnation": 2, "joined": true,
			"bmcs": [{"redfish": "127.0.0.1:1", "ipmi": "127.0.0.1:2", "user": "root",
				"macs": [{"role": "host", "path": "/nic", "mac": "02:00:00:00:00:01"}]}]},
		{"name": "b", "place": "r1", "unit": 0, "incarnation": 0, "joined": false, "bmcs": [],
			"attached": true, "unknown": ["bmcs"]}]`)
	if run := r.get("/v0/status")["run"]; child(got, "run") != run || !reflect.DeepEqual(child(got, "enclosures"), want) {
		t.Errorf("they are %v\nwant %v of the run %v", got, want, run)
	}
}

func TestStart(t *testing.T) {
	t.Parallel()
	var asked []string
	r := newRig(t, func(r *rig) {
		r.cfg.Start = func(ctx context.Context, name string) error {
			asked = append(asked, name)
			return ctx.Err()
		}
	})
	if status, body := r.call("POST", "/v0/enclosures/start", `{"enclosure": "a"}`); status != 204 || body != nil ||
		!reflect.DeepEqual(asked, []string{"a"}) {
		t.Errorf("answered %d %v, and was asked for %v", status, body, asked)
	}
}

// redfish is a Redfish service, whose answers are by path.
func redfish(t *testing.T, answers map[string]func() string) fleet.BMC {
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != "root" || p != "a-password" {
			w.WriteHeader(401)
			return
		}
		if f := answers[r.URL.Path]; f != nil {
			io.WriteString(w, f())
			return
		}
		w.WriteHeader(404)
	}))
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.StartTLS()
	t.Cleanup(s.Close)
	return fleet.BMC{Redfish: s.Listener.Addr().String(), User: "root", Password: "a-password"}
}

func TestClocks(t *testing.T) {
	t.Parallel()
	members := func(paths ...string) func() string {
		var all []map[string]string
		for _, p := range paths {
			all = append(all, map[string]string{"@odata.id": p})
		}
		return func() string { return jsonText(map[string]any{"Members": all}) }
	}
	var r *rig
	zone := time.FixedZone("", 2*3600)
	r = newRig(t, func(r *rig) {
		r.records[0].BMCs = []fleet.BMC{redfish(t, map[string]func() string{
			"/redfish/v1/Managers": members("/redfish/v1/Managers/1", "/redfish/v1/Managers/2",
				"/redfish/v1/Managers/fans", "/redfish/v1/Managers/gone"),
			"/redfish/v1/Managers/1": func() string {
				return jsonText(map[string]any{"DateTime": r.cfg.Timing.Now().Add(time.Hour).In(zone)})
			},
			"/redfish/v1/Managers/2": func() string {
				return jsonText(map[string]any{"DateTimeLocalOffset": "+02:00",
					"DateTime": r.cfg.Timing.Now().Add(-time.Hour).In(zone).Format("2006-01-02T15:04:05.999")})
			},
			"/redfish/v1/Managers/fans": func() string { return `{"Name": "fans"}` },
		}), {Redfish: "127.0.0.1:1"}}
		r.cfg.BMCClocks = func(_ context.Context, enclosure string, _ bool) ([]nodeapi.ControllerClock, error) {
			now := r.cfg.Timing.Now()
			return []nodeapi.ControllerClock{{Controller: enclosure + "-bmc", Now: now.Add(time.Hour).In(zone)},
				{Controller: "fans", Now: now.Add(-time.Hour).In(zone)}}, nil
		}
	})
	status, answer := r.call("GET", "/v0/controller/clocks", "")
	got, _ := child(answer, "clocks").([]any)
	if status != 200 || len(got) != 7 {
		t.Fatalf("answered %d %v", status, answer)
	}
	for i, ahead := range map[int]time.Duration{0: time.Hour, 1: -time.Hour, 5: time.Hour, 6: -time.Hour} {
		m := got[i].(map[string]any)
		if off := length(t, m["ahead"]); (off - ahead).Abs() > failsafe {
			t.Errorf("clock %d is ahead %v, want about %v", i+1, m["ahead"], ahead)
		}
		if shows := siteInstant(t, m["now"]); shows.Sub(epoch.Add(ahead)).Abs() > failsafe ||
			!strings.HasSuffix(m["now"].(string), "+02:00") {
			t.Errorf("clock %d shows %v", i+1, m["now"])
		}
		delete(m, "ahead")
		delete(m, "now")
	}
	want := jsonOf(t, `[{"enclosure": "a", "controller": "1"}, {"enclosure": "a", "controller": "2"},
		{"enclosure": "a", "controller": "fans", "reason": "no-clock"},
		{"enclosure": "a", "controller": "gone", "reason": "no-clock"},
		{"enclosure": "a", "reason": "no-answer"}, {"enclosure": "b", "controller": "b-bmc"},
		{"enclosure": "b", "controller": "fans"}]`)
	if !reflect.DeepEqual(any(got), want) {
		t.Errorf("they are %v\nwant %v", got, want)
	}

	r.cfg.Keeper.Leave("a")
	want = jsonOf(t, `{"enclosure": "a", "reason": "not-joined"}`)
	if _, got := r.call("GET", "/v0/controller/clocks", ""); !reflect.DeepEqual(child(got, "clocks").([]any)[0], want) {
		t.Errorf("without its node a is %v", got)
	}
}

// A BMC may answer without end, so what begins as a date is none where more follows than is read.
func TestAnAnswerThatIsTooLong(t *testing.T) {
	t.Parallel()
	for more, want := range map[int]any{0: nil, 1: "no-clock"} {
		r := newRig(t, func(r *rig) {
			r.records[0].BMCs = []fleet.BMC{redfish(t, map[string]func() string{
				"/redfish/v1/Managers": func() string { return `{"Members": [{"@odata.id": "/redfish/v1/Managers/1"}]}` },
				"/redfish/v1/Managers/1": func() string {
					const date = `{"DateTime": "2026-01-31T12:00:00Z"}`
					return date + strings.Repeat(" ", maxAnswer+more-len(date))
				},
			})}
		})
		_, got := r.call("GET", "/v0/controller/clocks", "")
		if reason := child(child(got, "clocks").([]any)[0], "reason"); reason != want {
			t.Errorf("with %d bytes more than are read the reason is %v, want %v", more, reason, want)
		}
	}
}

func TestClocksLimit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		hangs bool
		want  string
	}{
		"its node says it is out": {false, `{"enclosure": "a", "controller": "bmc", "reason": "absent"}`},
		"its node hangs too":      {true, `{"enclosure": "a", "reason": "no-answer"}`},
	} {
		t.Run(name, func(t *testing.T) {
			asked, node, over := make(chan struct{}), make(chan struct{}), make(chan struct{})
			r := newRig(t, func(r *rig) {
				r.records[0].BMCs = []fleet.BMC{redfish(t, map[string]func() string{
					"/redfish/v1/Managers": func() string { close(asked); <-over; return "" }})}
				r.cfg.BMCClocks = func(ctx context.Context, enclosure string, _ bool) ([]nodeapi.ControllerClock, error) {
					if enclosure != "a" {
						return nil, nodeapi.ErrNoAnswer
					}
					if close(node); c.hangs {
						<-ctx.Done()
					}
					return []nodeapi.ControllerClock{{Controller: "bmc", Reason: nodeapi.ClockAbsent}}, ctx.Err()
				}
			})
			defer close(over)
			answers := make(chan any)
			go func() { _, v := r.call("GET", "/v0/controller/clocks", ""); answers <- v }()
			<-asked
			r.clock.Advance(clockLimit)
			if <-node; c.hangs {
				r.clock.Advance(clockLimit)
			}
			if got := <-answers; !reflect.DeepEqual(child(got, "clocks").([]any)[0], jsonOf(t, c.want)) {
				t.Errorf("a BMC that hangs is %v, want %s", got, c.want)
			}
		})
	}
}

// A node that hangs has its time once, whatever number of addresses its BMC has.
func TestClocksLimitOfSeveralAddresses(t *testing.T) {
	t.Parallel()
	asked := make(chan struct{}, 4)
	r := newRig(t, func(r *rig) {
		r.records = r.records[:1]
		r.records[0].BMCs = []fleet.BMC{{Redfish: "127.0.0.1:1"}, {Redfish: "127.0.0.1:1"}, {Redfish: "127.0.0.1:1"}}
		r.cfg.BMCClocks = func(ctx context.Context, _ string, _ bool) ([]nodeapi.ControllerClock, error) {
			asked <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
	})
	answers := make(chan any)
	go func() { _, v := r.call("GET", "/v0/controller/clocks", ""); answers <- v }()
	<-asked
	r.clock.Advance(clockLimit)
	const one = `{"enclosure": "a", "reason": "no-answer"}`
	if got := child(<-answers, "clocks"); !reflect.DeepEqual(got, jsonOf(t, "["+one+","+one+","+one+"]")) || len(asked) != 0 {
		t.Errorf("they are %v, and the node was asked %d times more", got, len(asked))
	}
}

// Whoever pulls an enclosure whose node nobody can tell of it learns so, also of one that would go out with another.
func TestAnEnclosureWithoutAFeedIsNotPulled(t *testing.T) {
	t.Parallel()
	s := twoTrays()
	bare := s.Kinds["tray"]
	bare.Feed = ""
	s.Kinds["bare"], s.Kinds["outer"] = bare, site.Kind{Feed: "feed-a"}
	s.Enclosures["b"] = site.Enclosure{Kind: "bare", In: "outer", From: []string{"whip"}, Need: 1}
	s.Enclosures["outer"] = site.Enclosure{Kind: "outer", From: []string{"whip"}, Need: 1}
	r := newRigOf(t, s)
	const pull = "facts/enclosure"
	for _, c := range []struct {
		call, body string
		status     int
	}{
		{pull, `{"enclosure": "b", "out": true}`, 409}, {pull, `{"enclosure": "outer", "out": true}`, 409},
		{"schedule/add", `{"act": "facts-enclosure", "body": {"enclosure": "b", "out": true}, "after": "1h"}`, 409},
		{pull, `{"enclosure": "b", "out": false}`, 200}, {pull, `{"enclosure": "a", "out": true}`, 200},
	} {
		status, got := r.call("POST", "/v0/"+c.call, c.body)
		if status != c.status || status == 409 && child(got, "reason") != "no-feed" {
			t.Errorf("%s answered %d %v, want %d", c.body, status, got, c.status)
		}
		if is := child(r.get("/v0/status"), "facts", "enclosures", "b", "out"); is != false {
			t.Errorf("after %s b has out %v", c.body, is)
		}
	}
}

// The login is for the BMC alone.
func TestClocksFollowNoRedirect(t *testing.T) {
	t.Parallel()
	never := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("it was followed, with the login %q", r.Header["Authorization"])
	})
	other, secure := httptest.NewServer(never), httptest.NewTLSServer(never)
	defer other.Close()
	defer secure.Close()
	for name, answers := range map[string]http.Handler{
		"a redirect": http.RedirectHandler(other.URL, http.StatusFound),
		// Behind the BMC's own address this would make that the user of another host.
		"an id with another host": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprintf(w, `{"Members": [{"@odata.id": "@%s/x"}]}`, secure.Listener.Addr())
		}),
	} {
		bmc := httptest.NewTLSServer(answers)
		defer bmc.Close()
		r := newRig(t, func(r *rig) {
			r.records[0].BMCs = []fleet.BMC{{Redfish: bmc.Listener.Addr().String(), User: "root", Password: "synthetic-Pass1"}}
		})
		_, got := r.call("GET", "/v0/controller/clocks", "")
		if reason := child(got, "clocks").([]any)[0].(map[string]any)["reason"]; reason != "no-clock" {
			t.Errorf("a BMC that answers with %s is %v", name, got)
		}
	}
}

// A BMC that is out is absent whoever started its node, and has no time. Only a node whose BMC gave no answer is asked.
func TestClocksOfOneThatIsOut(t *testing.T) {
	t.Parallel()
	out := []nodeapi.ControllerClock{{Controller: "bmc", Reason: nodeapi.ClockAbsent}}
	in := []nodeapi.ControllerClock{{Controller: "bmc", Now: epoch}}
	const absent = `[{"enclosure": "a", "controller": "bmc", "reason": "absent"}]`
	const noAnswer, noClock = `[{"enclosure": "a", "reason": "no-answer"}]`, `[{"enclosure": "a", "reason": "no-clock"}]`
	for name, c := range map[string]struct {
		attached, answers bool
		clocks            []nodeapi.ControllerClock
		err               error
		asked             bool
		want              string
	}{
		"attached": {attached: true, clocks: out, asked: true, want: absent},
		"attached, for a reason that is new": {attached: true, asked: true,
			clocks: []nodeapi.ControllerClock{{Controller: "bmc", Reason: "new"}},
			want:   `[{"enclosure": "a", "controller": "bmc", "reason": "no-clock"}]`},
		"started":                       {clocks: out, asked: true, want: absent},
		"started, and in without power": {clocks: in, asked: true, want: noAnswer},
		"started, with another that is out": {asked: true, want: noAnswer,
			clocks: []nodeapi.ControllerClock{{Controller: "far", Reason: nodeapi.ClockAbsent}}},
		"started, and the node gives none": {err: nodeapi.ErrNoAnswer, asked: true, want: noAnswer},
		"started, and the BMC answers":     {answers: true, clocks: out, want: noClock},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Bool
			r := newRig(t, func(r *rig) {
				r.records[0].Attached = c.attached
				r.records[0].BMCs = []fleet.BMC{{Redfish: "127.0.0.1:1"}}
				if c.answers {
					r.records[0].BMCs = []fleet.BMC{redfish(t, map[string]func() string{})}
				}
				r.records = r.records[:1]
				r.cfg.BMCClocks = func(context.Context, string, bool) ([]nodeapi.ControllerClock, error) {
					asked.Store(true)
					return c.clocks, c.err
				}
			})
			_, got := r.call("GET", "/v0/controller/clocks", "")
			if !reflect.DeepEqual(child(got, "clocks"), jsonOf(t, c.want)) || asked.Load() != c.asked {
				t.Errorf("it is %v, and the node was asked: %v; want %s", got, asked.Load(), c.want)
			}
		})
	}
}

// An enclosure whose BMCs' addresses nobody here knows is asked for its clocks through its node.
func TestClocksOfAttached(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		clocks []nodeapi.ControllerClock
		err    error
		want   string
	}{
		{"no answer", nil, nodeapi.ErrNoAnswer, "no-answer"},
		{"a node that gives none", nil, &nodeapi.Refusal{Status: 404}, "no-clock"},
		{"a node without a controller", nil, nil, "no-clock"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, func(r *rig) {
				r.records[0].Attached = true // and where its BMC is is known
				r.cfg.BMCClocks = func(context.Context, string, bool) ([]nodeapi.ControllerClock, error) {
					return c.clocks, c.err
				}
			})
			_, got := r.call("GET", "/v0/controller/clocks", "")
			want := jsonOf(t, `{"enclosure": "a", "reason": "`+c.want+`"}`)
			if !reflect.DeepEqual(child(got, "clocks").([]any)[0], want) {
				t.Errorf("it is %v, want %v", got, want)
			}
		})
	}
	t.Run("a node that hangs", func(t *testing.T) {
		asked := make(chan struct{}, 2)
		r := newRig(t, func(r *rig) {
			r.records[0].Attached = true // and where its BMC is is known
			r.cfg.BMCClocks = func(ctx context.Context, _ string, _ bool) ([]nodeapi.ControllerClock, error) {
				asked <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}
		})
		answers := make(chan any)
		go func() { _, v := r.call("GET", "/v0/controller/clocks", ""); answers <- v }()
		<-asked
		<-asked
		r.clock.Advance(clockLimit)
		if got := <-answers; !reflect.DeepEqual(child(got, "clocks"), jsonOf(t, `[{"enclosure": "a", "reason": "no-answer"},
			{"enclosure": "b", "reason": "no-answer"}]`)) {
			t.Errorf("they are %v", got)
		}
	})
}

// The status and the event of a link both have its whole state.
func TestLink(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, member := range []string{`"loss": 0.25`, `"delay": "2ms"`, `"to": "b/nv1"`} {
		if status, got := r.call("POST", "/v0/facts/link", `{"link": "a/nv0", `+member+`}`); status != 200 {
			t.Fatalf("%s answered %d %v", member, status, got)
		}
	}
	got := r.get("/v0/status")["facts"].(map[string]any)["links"].([]any)[0].(map[string]any)
	delete(got, "up") // as the two seconds may be over
	delete(got, "why")
	want := jsonOf(t, `{"a": "a/nv0", "b": "b/nv0", "path": "cable", "to": "b/nv1", "loss": 0.25, "delay": "2ms"}`)
	if !reflect.DeepEqual(any(got), want) {
		t.Errorf("the link is %v\nwant %v", got, want)
	}
	var last map[string]any
	for after := "0"; last["to"] == nil || last["value"] != "up"; {
		got := r.get("/v0/changes?wait=10s&after=" + after)
		for _, e := range got["changes"].([]any) {
			if e := e.(map[string]any); e["key"] == "link/a/nv0" {
				last = e
			}
		}
		after = jsonText(got["seq"].(float64))
	}
	if last["to"] != "b/nv1" || last["loss"] != 0.25 || last["delay"] != "2ms" {
		t.Errorf("the event of its return is %v", last)
	}
}

// An operator who read why a run is not valid takes it as it is, and what that did not say still holds.
func TestAcceptARun(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.cfg.Keeper.Keep(func(reconcile.Kept) error { return errors.New("no space") })
	r.nodes["a"].Restart()
	for r.cfg.Log.Follow(r.ctx, r.cfg.Log.Last(), 1); r.ctx.Err() == nil; r.cfg.Log.Follow(r.ctx, r.cfg.Log.Last(), 1) {
		if doubts, _ := r.cfg.Log.Doubts(); slices.Contains(doubts, "new-run") {
			break
		}
	}
	status := r.get("/v0/status")
	want := []any{"new-run", "not-kept"}
	if status["valid"] != false || !reflect.DeepEqual(status["why"], any(want)) {
		t.Errorf("it is valid: %v, as %v", status["valid"], status["why"])
	}
	body := fmt.Sprintf(`{"run": %q, "seq": %v}`, status["run"], status["seq"])
	if code, got := r.call("POST", "/v0/accept", body); code != 200 ||
		!reflect.DeepEqual(got, any(map[string]any{"valid": false, "why": []any{"not-kept"}})) {
		t.Errorf("it answered %d %v", code, got)
	}
}

func length(t *testing.T, v any) time.Duration {
	t.Helper()
	text, _ := v.(string)
	d, err := time.ParseDuration(text)
	if err != nil {
		t.Errorf("%v is no length of time", v)
	}
	return d
}

// apart takes the detail of a refusal away, which has no fixed text.
func apart(answer any) any {
	if m, is := answer.(map[string]any); is && m["reason"] != nil {
		delete(m, "detail")
	}
	return answer
}
