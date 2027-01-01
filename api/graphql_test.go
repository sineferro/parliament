// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// question is the body of a call that asks one.
func question(t testing.TB, text string) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"query": text})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (r *rig) ask(text string) map[string]any {
	r.Helper()
	status, answer := r.call("POST", "/v0/graphql", question(r, text))
	if status != 200 {
		r.Fatalf("%s is answered %d %v", text, status, answer)
	}
	return answer.(map[string]any)
}

// told is those members of a part of the site, nil for each that it does not have, and what is added.
func told(part any, more map[string]any, names ...string) map[string]any {
	all := map[string]any{}
	for _, name := range names {
		all[name] = child(part, name)
	}
	maps.Copy(all, more)
	return all
}

func otherwise(v, is any) any {
	if v == nil {
		return is
	}
	return v
}

// whoHas is the names, sorted, of the parts that have name in a list of theirs.
func whoHas(parts any, name string, list ...string) []any {
	all := []any{}
	for _, key := range slices.Sorted(maps.Keys(parts.(map[string]any))) {
		if of, _ := child(parts, append([]string{key}, list...)...).([]any); slices.Contains(of, any(name)) {
			all = append(all, key)
		}
	}
	return all
}

// flat has the names alone of the parts that others lead to.
func flat(v any) any {
	switch v := v.(type) {
	case []any:
		all := []any{}
		for _, one := range v {
			all = append(all, flat(one))
		}
		return all
	case map[string]any:
		if name, is := v["name"]; is && len(v) == 1 {
			return name
		}
		all := map[string]any{}
		for key, one := range v {
			all[key] = flat(one)
		}
		return all
	}
	return v
}

const wholeSite = `{
	places {name kind in {name} layout row number leak}
	kinds {name platform bundle passes}
	feeds {name place {name} unit slot capacity on drawn over unread powers {name}}
	buses {name place {name} unit slot capacity up broken drawn over unread from {name} need shares {enclosure {name} watts}
		powers {name}}
	loops {name place {name} unit slot state serves {name} manifolds doors {name} from {name} need}
	paths {name out}
	networks {name technology shape blocking throughput rails deviationAcceptedBy tolerance {blocking throughput cables}}
	enclosures {name kind place {name} unit slot in {name} ac out leak perst fedBy {... on Feed {name} ... on Bus {name}} need
		delivers {name} cooledBy {name} circulates {name} level group attached vm
		ports {name width network {name} technology joins rail plane number device}}
	links {a b to path network {name} width up why {enclosure cause} loss delay}
}`

// fromSite is what the question has to be answered with, by the answer of the site call.
func fromSite(is map[string]any) map[string]any {
	now := is["facts"].(map[string]any)
	all := map[string]any{}
	each := func(part string, as func(name string, of any) map[string]any) {
		rows := []any{}
		for _, name := range slices.Sorted(maps.Keys(is[part].(map[string]any))) {
			row := as(name, child(is, part, name))
			row["name"] = name
			rows = append(rows, row)
		}
		all[part] = rows
	}
	leak := func(at string) any { return otherwise(child(now, "leaks", at), "none") }
	each("places", func(name string, of any) map[string]any {
		return told(of, map[string]any{"leak": leak(name)}, "kind", "in", "layout", "row", "number")
	})
	each("kinds", func(_ string, of any) map[string]any { return told(of, nil, "platform", "bundle", "passes") })
	supply := func(part, name string, of any) map[string]any {
		more := told(child(now, part, name), nil, "drawn", "over")
		more["unread"] = otherwise(child(now, part, name, "unread"), []any{})
		more["powers"] = whoHas(is["enclosures"], name, "feeds", "from")
		return told(of, more, "place", "unit", "slot", "capacity")
	}
	each("feeds", func(name string, of any) map[string]any {
		row := supply("feeds", name, of)
		row["on"] = child(now, "feeds", name, "on")
		return row
	})
	each("buses", func(name string, of any) map[string]any {
		row, shares, given := supply("buses", name, of), []any{}, child(now, "buses", name, "shares").(map[string]any)
		for _, by := range slices.Sorted(maps.Keys(given)) {
			shares = append(shares, map[string]any{"enclosure": by, "watts": given[by]})
		}
		maps.Copy(row, told(child(now, "buses", name), map[string]any{"shares": shares}, "up", "broken"))
		maps.Copy(row, told(of, nil, "from", "need"))
		return row
	})
	each("loops", func(name string, of any) map[string]any {
		return told(of, map[string]any{"state": child(now, "loops", name, "state"),
			"serves": otherwise(child(of, "serves"), []any{}), "manifolds": otherwise(child(of, "manifolds"), []any{}),
			"doors": otherwise(child(of, "doors"), []any{}), "from": otherwise(child(of, "from"), []any{}), "need": child(of,
				"need")}, "place", "unit", "slot")
	})
	paths := []any{}
	for _, name := range slices.Sorted(maps.Keys(now["paths"].(map[string]any))) {
		paths = append(paths, map[string]any{"name": name, "out": child(now, "paths", name, "out")})
	}
	all["paths"] = paths
	each("networks", func(_ string, of any) map[string]any {
		var tolerance any
		if off := child(of, "tolerance"); off != nil {
			tolerance = told(off, nil, "blocking", "throughput", "cables")
		}
		return told(of, map[string]any{"tolerance": tolerance}, "technology", "shape", "blocking", "throughput", "rails",
			"deviationAcceptedBy")
	})
	portOf := func(end string) any {
		enclosure, name, _ := strings.Cut(end, "/")
		return child(is, "kinds", child(is, "enclosures", enclosure, "kind").(string), "ports", name)
	}
	each("enclosures", func(name string, of any) map[string]any {
		at, ports := of, []any{}
		if in, inside := child(of, "in").(string); inside {
			at = child(is, "enclosures", in)
		}
		has, _ := child(is, "kinds", child(of, "kind").(string), "ports").(map[string]any)
		for _, port := range slices.Sorted(maps.Keys(has)) {
			ports = append(ports, told(has[port], map[string]any{"name": name + "/" + port}, "width", "network", "technology",
				"joins", "rail", "plane", "number", "device"))
		}
		row := told(of, map[string]any{"leak": leak(name), "ports": ports,
			"fedBy": otherwise(child(of, "feeds", "from"), []any{}),
			"need":  child(of, "feeds", "need"), "delivers": whoHas(is["buses"], name, "from"),
			"cooledBy": whoHas(is["loops"], name, "serves"), "circulates": whoHas(is["loops"], name, "from"),
			"attached": otherwise(child(of, "attached"), false),
			"vm":       otherwise(child(of, "vm"), false)}, "kind", "in", "level", "group")
		maps.Copy(row, told(at, nil, "place", "unit", "slot"))
		maps.Copy(row, told(child(now, "enclosures", name), nil, "ac", "out", "perst"))
		return row
	})
	links := []any{}
	for i, of := range now["links"].([]any) {
		why := []any{}
		for _, cause := range otherwise(child(of, "why"), []any{}).([]any) {
			why = append(why, told(cause, nil, "enclosure", "cause"))
		}
		links = append(links, told(of, map[string]any{"why": why, "loss": otherwise(child(of, "loss"), 0.),
			"delay": otherwise(child(of, "delay"), "0s"), "network": child(portOf(child(of, "a").(string)), "network"),
			"width": child(is["links"].([]any)[i], "width")}, "a", "b", "to", "path", "up"))
	}
	all["links"] = links
	return all
}

// What is asked in GraphQL is what the call for the whole site gives, whatever was done.
func TestGraphQLAgreesWithTheSite(t *testing.T) {
	t.Parallel()
	f, err := os.Open("../examples/rack/rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rack, err := site.ReadWith(f, platforms.Of("../examples/rack/roost"))
	if err != nil {
		t.Fatal(err)
	}
	whole, err := site.Read(strings.NewReader(everything))
	if err != nil {
		t.Fatal(err)
	}
	held := whole.Kinds["host"]
	held.ReleasesPerst, held.Load = site.States{{"host.power": "on"}}, "watts"
	inner := whole.Kinds["inner"]
	inner.Perst = "slot.perst"
	whole.Kinds["host"], whole.Kinds["inner"] = held, inner
	to, loss := "", 0.25
	for name, c := range map[string]struct {
		*site.Site
		acts []facts.Act
	}{
		"the example rack": {rack, []facts.Act{{Feed: &facts.FeedAct{Feed: "whip-1"}},
			{Path: &facts.PathAct{Path: "cartridge-1", Out: true}}, {Leak: &facts.LeakAct{Place: "tray-2", Size: "small"}},
			{Feed: &facts.FeedAct{Feed: "whip-2"}}}},
		"everything": {whole, []facts.Act{{Loop: &facts.LoopAct{Loop: "cool", State: "lost"}},
			{Leak: &facts.LeakAct{Place: "r1", Size: "large"}}, {Link: &facts.LinkAct{Link: "h-1/hca0", Loss: &loss}},
			{Link: &facts.LinkAct{Link: "h-1/hca0", To: &to}}, {Bus: &facts.BusAct{Bus: "bar", Broken: true}},
			{Enclosure: &facts.EnclosureAct{Enclosure: "h-1", Out: true}}}},
	} {
		t.Run(name, func(t *testing.T) {
			to = "sw/p2"
			log, m := events.New(1), facts.New(c.Site)
			for name := range c.Enclosures {
				if _, err := m.Read(name, facts.Reading{"host.power": "on", "output.power": "on", "watts": "300",
					"q:chassis.power": "700"}); err != nil {
					t.Fatal(err)
				}
			}
			m.Settle()
			tm := timing.New(clock.Real(), epoch, 1, func(events.Event) {})
			k := reconcile.New(c.Site, m, tm, log, clock.Real(), reconcile.Pace{})
			s := newServer(t.Context(), Config{Name: "demo", Plan: c.Site, Keeper: k, Timing: tm, Log: log, GraphQL: true,
				Records: func() []fleet.Record { return nil }})
			for i := range len(c.acts) + 1 {
				if i > 0 {
					if _, err := m.Apply(c.acts[i-1]); err != nil { // nothing else has the model yet, as the keeper does not run
						t.Fatal(err)
					}
				}
				data, _, err := s.graph.Ask(t.Context(), wholeSite, "", nil)
				if err != nil {
					t.Fatal(err)
				}
				is, _ := s.layout(t.Context(), nil)
				text, err := json.Marshal(is)
				if err != nil {
					t.Fatal(err)
				}
				got, want := flat(jsonOf(t, string(data))).(map[string]any), fromSite(jsonOf(t, string(text)).(map[string]any))
				for part := range want {
					if !reflect.DeepEqual(got[part], want[part]) {
						t.Errorf("after %d acts the %s are\n%v\nand by the site call\n%v", i, part, got[part], want[part])
					}
				}
			}
		})
	}
}

// changing is the facts of which events tell, as a question gives them.
const changing = `{feeds {name on over} buses {name up broken over} loops {name state} paths {name out} places {name leak}
	enclosures {name ac out leak} links {a b path up to loss delay ends {name}}}`

func TestGraphQLIsOfOneInstant(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	of := newServer(r.ctx, r.cfg)
	first := evented(r.cfg.Keeper.State().Facts)
	ofOneInstant(r, func() (uint64, facts.State) {
		data, seq, err := of.graph.Ask(r.ctx, changing, "", nil)
		var is struct {
			Feeds, Buses, Loops, Paths, Places, Enclosures []struct {
				Name, State, Leak         string
				On, Over, Up, Broken, Out bool
				AC                        bool
			}
			Links []struct {
				facts.LinkState
				Ends []struct{ Name string }
			}
		}
		if err == nil {
			err = json.Unmarshal(data, &is)
		}
		if err != nil {
			t.Error(err)
			return 0, first
		}
		s := facts.State{Feeds: map[string]facts.FeedState{}, Buses: map[string]facts.BusState{},
			Loops: map[string]facts.LoopState{}, Paths: map[string]facts.PathState{}, Leaks: map[string]string{},
			Enclosures: map[string]facts.EnclosureState{}}
		for _, f := range is.Feeds {
			s.Feeds[f.Name] = facts.FeedState{On: f.On, Supply: facts.Supply{Over: f.Over}}
		}
		for _, b := range is.Buses {
			s.Buses[b.Name] = facts.BusState{Up: b.Up, Broken: b.Broken, Supply: facts.Supply{Over: b.Over}}
		}
		for _, l := range is.Loops {
			s.Loops[l.Name] = facts.LoopState{State: l.State}
		}
		for _, p := range is.Paths {
			s.Paths[p.Name] = facts.PathState{Out: p.Out}
		}
		for _, e := range is.Enclosures {
			s.Enclosures[e.Name] = facts.EnclosureState{AC: e.AC, Out: e.Out}
		}
		for _, at := range slices.Concat(is.Places, is.Enclosures) {
			if at.Leak != facts.LeakNone {
				s.Leaks[at.Name] = at.Leak
			}
		}
		for _, l := range is.Links {
			in := l.B
			if l.To != "" {
				in = l.To
			}
			if len(l.Ends) != 2 || l.Ends[0].Name != l.A || l.Ends[1].Name != in {
				t.Errorf("the plugs of %+v are in %v", l.LinkState, l.Ends)
			}
			s.Links = append(s.Links, l.LinkState)
		}
		return seq, s
	})
}

func TestGraphQLSaysOfWhatItIs(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	from := r.cfg.Timing.Now()
	_, act := r.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`)
	if act == nil {
		t.Fatal("no act")
	}
	is, status := r.ask("{feeds {on}}"), r.get("/v0/status")
	for child(is, "extensions", "seq") != status["seq"] { // what follows from the act came in between
		is, status = r.ask("{feeds {on}}"), r.get("/v0/status")
	}
	if !reflect.DeepEqual(is["data"], jsonOf(t, `{"feeds": [{"on": false}]}`)) ||
		child(is, "extensions", "run") != status["run"] {
		t.Errorf("the answer is %v, and the status %v", is, status)
	}
	if now := siteInstant(t, child(is, "extensions", "now")); now.Before(from) || now.After(siteInstant(t, status["now"])) {
		t.Errorf("now is %v", now)
	}
	want := jsonOf(t, `{"enclosure": {"bmcs": [{"redfish": "127.0.0.1:1", "ipmi": "127.0.0.1:2", "user": "root",
		"macs": [{"role": "host", "path": "/nic", "mac": "02:00:00:00:00:01"}]}]}}`)
	got := r.ask(`{enclosure(name: "a") {bmcs {redfish ipmi user macs {role path mac}}}}`)["data"]
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the BMCs are %v", got)
	}
}

// Clients of GraphQL send more than the question, and some of them each member that there is.
func TestWhatClientsOfGraphQLSend(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, c := range []struct{ name, body, want string }{
		{"one of two operations, with a variable", `{"query": "query a($n: String!) {feed(name: $n) {name}} query b {feeds {on}}",
			"operationName": "a", "variables": {"n": "whip"}}`, `{"feed": {"name": "whip"}}`},
		{"null for what it has not", `{"query": "{feeds {name}}", "operationName": null, "variables": null}`,
			`{"feeds": [{"name": "whip"}]}`},
		{"all that Apollo Client 4 sends", `{"operationName": "Feeds", "variables": {},
			"extensions": {"clientLibrary": {"name": "@apollo/client", "version": "4.0.0"}},
			"query": "query Feeds {\n  feeds {\n    name\n    __typename\n  }\n}"}`,
			`{"feeds": [{"name": "whip", "__typename": "Feed"}]}`},
	} {
		status, got := r.call("POST", "/v0/graphql", c.body)
		if status != 200 || !reflect.DeepEqual(child(got, "data"), jsonOf(t, c.want)) {
			t.Errorf("%s is answered %d %v", c.name, status, got)
		}
	}
}

// refusedAs is a refusal of a question: the word of this API, and what GraphQL has for people to read.
func refusedAs(t *testing.T, reason, says string) any {
	t.Helper()
	return jsonOf(t, fmt.Sprintf(`{"reason": %q, "errors": [{"message": %q}]}`, reason, says))
}

func TestGraphQLRefusals(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	deep := "name"
	for range 9 {
		deep = "links {through {" + deep + "}}"
	}
	for _, c := range []struct {
		name, method, body string
		status             int
		want               any
	}{
		{"no question", "POST", `{}`, 400, refusedAs(t, "bad-body", "expected required property query to be present")},
		{"an unknown member", "POST", `{"query": "{feeds {on}}", "after": "1s"}`, 400,
			refusedAs(t, "bad-body", "there is a member that this call does not have")},
		{"extensions that are none", "POST", `{"query": "{feeds {on}}", "extensions": 1}`, 400,
			refusedAs(t, "bad-body", "extensions: expected object")},
		{"what the schema does not have", "POST", question(t, "{feeds {token}}"), 400, jsonOf(t, `{"reason": "bad-question",
			"errors": [{"message": "Cannot query field \"token\" on type \"Feed\".",
				"locations": [{"line": 1, "column": 9}]}]}`)},
		{"too deep", "POST", question(t, "{enclosures {"+deep+"}}"), 400,
			refusedAs(t, "too-deep", "The question has more than 16 fields within one another.")},
		{"too much", "POST", question(t, "{enclosures {"+strings.Repeat("name ", 1000)+"}}"), 400,
			refusedAs(t, "too-much", "The question asks for more than one question may.")},
		{"too long", "POST", question(t, "{feeds {on}}"+strings.Repeat(" ", 64<<10)), 413,
			refusedAs(t, "too-large", "It was refused: too-large.")},
		{"a GET without a question", "GET", "", 400, jsonOf(t, `{"reason": "bad-body",
			"errors": [{"message": "query: expected a value"}]}`)},
	} {
		status, got := r.call(c.method, "/v0/graphql", c.body)
		if status != c.status || !reflect.DeepEqual(apart(got), c.want) {
			t.Errorf("%s answered %d %v, want %d %v", c.name, status, got, c.status, c.want)
		}
	}
}

func TestTheTypeOfAnAnswerInGraphQL(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	const its, plain = "application/graphql-response+json", "application/json"
	h := newServer(r.ctx, r.cfg).handler(r.tokens)
	is := func(accept, path, body string) string {
		req, w := r.request(r.ctx, "POST", path, body), httptest.NewRecorder()
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		h.ServeHTTP(w, req)
		return w.Header().Get("Content-Type")
	}
	bodies := []string{question(t, "{feeds {on}}"), question(t, "{feeds {token}}"), `{}`}
	for accept, want := range map[string]string{
		"":    plain,
		"*/*": plain,
		plain: plain,
		its:   its,
		"Application/GraphQL-Response+JSON; charset=utf-8": its,
		its + ", " + plain + ";q=0.9":                      its, // as Apollo Client 4 has it
		plain + ", " + its:                                 its, // neither is preferred
		plain + ", " + its + ";q=0.9":                      plain,
		its + ";q=0.5, */*;q=0.1":                          its,
		its + ";q=0.5, */*":                                plain,
		its + ";q=0.5, application/*":                      plain,
		its + ";q=0":                                       plain,
		its + ";q=0.5, " + plain + ";q=0.4, */*":           its, // what names it more closely holds
	} {
		for _, body := range bodies {
			if got := is(accept, "/v0/graphql", body); got != want {
				t.Errorf("%s with Accept %q is answered as %q, want %q", body, accept, got, want)
			}
		}
	}
	if got := is(its, "/v0/facts/feed", `{}`); got != plain {
		t.Errorf("another call is answered as %q", got)
	}
}

// timed is told until when a body may take, as the writer of a connection is.
type timed struct {
	*httptest.ResponseRecorder
	limits int
}

func (w *timed) SetReadDeadline(time.Time) error { w.limits++; return nil }

func TestTheBodyOfAQuestionHasItsTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	w := &timed{ResponseRecorder: httptest.NewRecorder()}
	newServer(r.ctx, r.cfg).handler(r.tokens).ServeHTTP(w, r.request(r.ctx, "POST", "/v0/graphql", question(t, "{feeds {on}}")))
	if w.Code != 200 || w.limits == 0 {
		t.Errorf("it is answered %d, and its body has %d limits", w.Code, w.limits)
	}
}

func TestAFaultInGraphQLIsTold(t *testing.T) {
	t.Parallel()
	var said strings.Builder
	r := newRig(t, func(r *rig) {
		r.cfg.Records, r.cfg.Errors = func() []fleet.Record { panic("a fault") }, &said
	})
	status, got := r.call("POST", "/v0/graphql", question(t, "{enclosures {bmcs {user}}}"))
	r.stop()
	if status != 500 || !reflect.DeepEqual(got, refusedAs(t, "internal-error", "It was refused: internal-error.")) ||
		!strings.Contains(said.String(), "a fault") {
		t.Errorf("answered %d %v and said %q", status, got, said.String())
	}
}

func TestAQuestionAtTheEndOfTheSite(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ended, end := context.WithCancel(t.Context())
	end()
	w := httptest.NewRecorder()
	newServer(ended, r.cfg).handler(r.tokens).ServeHTTP(w, r.request(ended, "POST", "/v0/graphql", question(t, "{feeds {on}}")))
	if got := jsonOf(t, w.Body.String()); w.Code != 503 ||
		!reflect.DeepEqual(got, refusedAs(t, "stopping", "The program is being stopped.")) {
		t.Errorf("it is answered %d %v", w.Code, got)
	}
}

// A question ends with whoever asked it, which is no fault.
func TestAQuestionWhoseClientHasGone(t *testing.T) {
	t.Parallel()
	var said strings.Builder
	r := newRig(t)
	client, leave := context.WithCancel(t.Context())
	defer leave()
	cfg := r.cfg
	cfg.Errors, cfg.Records = &said, func() []fleet.Record { leave(); return nil }
	w := httptest.NewRecorder()
	newServer(r.ctx, cfg).handler(r.tokens).ServeHTTP(w, r.request(client, "POST", "/v0/graphql",
		question(t, "{enclosures {bmcs {user}}}")))
	if w.Code != 503 || said.Len() > 0 {
		t.Errorf("it went on to %d %s, and parliament said %q", w.Code, w.Body, said.String())
	}
}

// Turned off it is not there, and the site goes on as it does with it.
func TestGraphQLTurnedOff(t *testing.T) {
	t.Parallel()
	var ran [2][]string
	for i, on := range []bool{true, false} {
		r := newRig(t, func(r *rig) { r.cfg.GraphQL = on })
		if s := newServer(r.ctx, r.cfg); (s.graph != nil) != on {
			t.Errorf("on is %v, and the graph %v", on, s.graph)
		}
		ask := func() {
			status, got := r.call("POST", "/v0/graphql", question(t, "{feeds {on}}"))
			if !on && (status != 404 || !reflect.DeepEqual(got, refusedAs(t, "graphql-off",
				"No questions are answered here."))) || on && status != 200 {
				t.Errorf("on is %v, and it is answered %d %v", on, status, got)
			}
		}
		for _, act := range [][2]string{{"feed", `{"feed": "whip", "on": false}`}, {"bus", `{"bus": "bar", "broken": true}`},
			{"path", `{"path": "cable", "out": true}`}, {"leak", `{"place": "b", "size": "small"}`},
			{"feed", `{"feed": "whip", "on": true}`}} {
			ask()
			r.call("POST", "/v0/facts/"+act[0], act[1])
		}
		ask()
		// When a node says what it draws or that it is up is its own, and what an act does by itself is told in one order.
		evs := r.cfg.Log.After(0, 1000).Events
		for _, e := range evs {
			if what, _, _ := strings.Cut(e.Key, "/"); e.Kind == events.Fact && what != "link" && what != "bus" {
				ran[i] = append(ran[i], fmt.Sprint(e.Enclosure, " ", e.Key, " ", e.Value))
			}
		}
	}
	if len(ran[0]) < 8 || !slices.Equal(ran[0], ran[1]) {
		t.Errorf("with it the events are\n%q\nand without\n%q", ran[0], ran[1])
	}
}
