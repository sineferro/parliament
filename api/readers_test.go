// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/roost/clock"
)

const readerToken = "a-token-of-a-reader"

func withReaders(tokens ...string) func(*rig) {
	return func(r *rig) { r.cfg.ReadTokens = func() []string { return tokens } }
}

// as is call by another token, and gives the body as it is.
func (r *rig) as(token, method, path, body string) (int, string) {
	r.Helper()
	req := r.request(r.ctx, method, path, body)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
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
	if method != http.MethodHead && res.StatusCode != http.StatusUnauthorized {
		document(r).holds(r.T, exchange{method, path, body, res.StatusCode, v})
	}
	return res.StatusCode, string(b)
}

// readable is the calls that a token which may only read is for. One more belongs here only once it was looked at for secrets.
var readable = []string{"changes", "clock", "controller-clocks", "enclosures", "graphql", "openapi", "operator-read", "site",
	"status"}

func askable(c call) string {
	path := strings.Replace(c.Path, "{id}", "updates", 1)
	if c.ID == "operator-read" {
		path += "?enclosure=a"
	}
	return path
}

func TestAReaderMayOnlyRead(t *testing.T) {
	r := newRig(t, withReaders(readerToken))
	before := r.get("/v0/status")["seq"]
	var may []string
	for _, c := range new(server).calls() {
		status, got := r.as(readerToken, c.Method, askable(c), c.Example)
		says := child(document(t).paths[c.Path][strings.ToLower(c.Method)], forReaders)
		if says != (status != 403) {
			t.Errorf("%s answered %d, and the document says %v", c.ID, status, says)
		}
		if status != 403 {
			if may = append(may, c.ID); status != 200 && c.ID != "graphql" { // whose example is of another site
				t.Errorf("%s answered %d %s", c.ID, status, got)
			}
		} else if got != `{"reason":"read-only"}`+"\n" {
			t.Errorf("%s was refused with %s", c.ID, got)
		}
		if c.Method == "GET" {
			if head, _ := r.as(readerToken, "HEAD", askable(c), ""); head != status {
				t.Errorf("HEAD of %s answered %d, and GET %d", c.ID, head, status)
			}
		}
		if status, _ := r.as(testToken, c.Method, askable(c), "{"); status == 403 {
			t.Errorf("the admin may not do %s", c.ID)
		}
	}
	if slices.Sort(may); !slices.Equal(may, readable) {
		t.Errorf("a reader may do %q, want %q", may, readable)
	}
	if after := r.get("/v0/status")["seq"]; after != before {
		t.Errorf("a reader changed the site: %v is %v", before, after)
	}
	if status, got := r.as(readerToken, "POST", "/v0/graphql", `{"query": "{feeds {name}}"}`); status != 200 {
		t.Errorf("a question answered %d %s", status, got)
	}
}

// One that says nothing of readers is not for them.
func TestACallThatSaysNothingIsTheAdmins(t *testing.T) {
	for _, c := range gated([]call{{}, {Readers: true}})[:1] {
		if len(c.Refuses) != 1 || c.Refuses[0].Word != readOnly || c.Refuses[0].Status != 403 {
			t.Errorf("it refuses with %+v", c.Refuses)
		}
	}
}

func TestAReaderIsRefusedBeforeItsBody(t *testing.T) {
	r := newRig(t, withReaders(readerToken))
	first := func(token, path string) string {
		t.Helper()
		c, err := net.Dial("tcp", strings.TrimPrefix(r.base, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer %s\r\nContent-Length: 40\r\n"+
			"Expect: 100-continue\r\n\r\n", path, token)
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(line)
	}
	for _, c := range new(server).calls() {
		if c.Method != "POST" {
			continue
		}
		want := "HTTP/1.1 403 Forbidden"
		if c.Readers {
			want = "HTTP/1.1 100 Continue"
		}
		if got := first(readerToken, askable(c)); got != want {
			t.Errorf("%s answered a reader's header with %q, want %q", c.ID, got, want)
		}
		if got := first(testToken, askable(c)); got != "HTTP/1.1 100 Continue" {
			t.Errorf("%s answered the admin's header with %q", c.ID, got)
		}
	}
}

func TestTokensOfReadersComeAndGo(t *testing.T) {
	tokens := []string{"the-first-of-the-readers", "the-second-of-the-readers", ""}
	r := newRig(t, func(r *rig) { r.cfg.ReadTokens = func() []string { return tokens } })
	is := func(token string, want int) {
		t.Helper()
		if status, _ := r.as(token, "GET", "/v0/clock", ""); status != want {
			t.Errorf("%q answered %d, want %d", token, status, want)
		}
	}
	all := func(first, second, admin int) {
		t.Helper()
		is("the-first-of-the-readers", first)
		is("the-second-of-the-readers", second)
		is(testToken, admin)
		is("", 401)
		is("the-first-of-the-reader", 401)
	}
	all(200, 200, 200)
	tokens = tokens[1:]
	all(401, 200, 200)
	tokens = nil
	all(401, 401, 200)

	req := r.request(r.ctx, "GET", "/v0/clock", "")
	req.Header.Set("Authorization", "Basic "+testToken)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Body.Close(); res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("another scheme answered %d %v", res.StatusCode, res.Header)
	}
}

// Whatever becomes of the file of the readers' tokens, the admin's token is taken without it, as is a request without any.
func TestTheAdminDoesNotWaitForTheReaders(t *testing.T) {
	asked := 0
	r := newRig(t, func(r *rig) { r.cfg.ReadTokens = func() []string { asked++; return []string{readerToken} } })
	for _, c := range []struct {
		token       string
		status, all int
	}{{testToken, 200, 0}, {"", 401, 0}, {readerToken, 200, 1}, {"another-token-than-that", 401, 2}} {
		if status, _ := r.as(c.token, "GET", "/v0/clock", ""); status != c.status || asked != c.all {
			t.Errorf("%q answered %d, and the readers' tokens were read %d times, want %d and %d", c.token, status, asked,
				c.status, c.all)
		}
	}
}

// The nodes that a request is of are asked in the one context that it was given for a reader.
func TestAReadersRequestHasOneContext(t *testing.T) {
	type key struct{}
	var given, met atomic.Int32
	r := newRig(t, withReaders(readerToken), func(r *rig) {
		r.records[0].Attached = true
		r.cfg.ForReader = func(ctx context.Context) context.Context {
			return context.WithValue(ctx, key{}, given.Add(1))
		}
		r.cfg.BMCClocks = func(ctx context.Context, _ string, _ bool) ([]nodeapi.ControllerClock, error) {
			if n, is := ctx.Value(key{}).(int32); is && n == given.Load() {
				met.Add(1)
			}
			return nil, nodeapi.ErrNoAnswer
		}
	})
	r.as(testToken, "GET", "/v0/controller/clocks", "")
	if given.Load() != 0 || met.Load() != 0 {
		t.Errorf("the admin's was given %d", given.Load())
	}
	r.as(readerToken, "GET", "/v0/controller/clocks", "")
	if given.Load() != 1 || met.Load() != 2 {
		t.Errorf("a reader's was given %d, and %d of 2 enclosures were asked in it", given.Load(), met.Load())
	}
}

// What a node leaves out for a token of its own that may only read, or refuses it, a reader does not get here either.
func TestANodeDecidesWhatAReaderIsTold(t *testing.T) {
	r := newRig(t, withReaders(readerToken))
	const read = "/v0/operator/status?enclosure=a"
	if status, got := r.as(testToken, "GET", read, ""); status != 200 || !strings.Contains(got, "seed") {
		t.Errorf("the admin got %d %s", status, got)
	}
	if status, got := r.as(readerToken, "GET", read, ""); status != 200 || strings.Contains(got, "seed") {
		t.Errorf("a reader got %d %s", status, got)
	}
	for _, c := range []struct {
		name          string
		answer        error
		admin, reader int
		reason, all   string // for a reader, and for the admin
	}{
		{"no token for it", nodeapi.ErrNoReadToken, 502, 409, "no-read-token", "no-answer"},
		{"a token that it refuses", nodeapi.ErrToken, 502, 502, "read-token-refused", "no-answer"},
		{"what is not for a reader", &nodeapi.Refusal{Status: 403, Reason: fake.ReadOnly}, 403, 403, "read-only", "read-only"},
		{"no answer", nodeapi.ErrNoAnswer, 502, 502, "no-answer", "no-answer"},
	} {
		r.nodes["a"].Refuse(c.answer)
		status, got := r.as(readerToken, "GET", "/v0/operator/updates?enclosure=a", "")
		if status != c.reader || !reflect.DeepEqual(jsonOf(t, got), jsonOf(t, `{"reason": "`+c.reason+`", "enclosure": "a"}`)) {
			t.Errorf("%s: a reader got %d %s", c.name, status, got)
		}
		if status, got := r.as(testToken, "GET", "/v0/operator/updates?enclosure=a", ""); status != c.admin ||
			!strings.Contains(got, `"`+c.all+`"`) {
			t.Errorf("%s: the admin got %d %s", c.name, status, got)
		}
	}
}

// A question to the nodes changes nothing for a reader, and is an act with its event for the admin.
func TestAReaderAsksNodes(t *testing.T) {
	r := newRig(t, withReaders(readerToken))
	const path, question = "/v0/operator/graphql", `{"enclosures": ["a", "b"], "body": {"query": "{machine {state {key}}}"}}`
	seq := func() any { return r.get("/v0/status")["seq"] }
	before := seq()
	status, got := r.as(readerToken, "POST", path, question)
	if status != 200 || strings.Count(got, `"done":true`) != 2 || strings.Count(got, `{"data":{}}`) != 2 {
		t.Errorf("a reader got %d %s", status, got)
	}
	for body, reason := range map[string]string{`{"enclosures": ["a"]}`: "bad-body", `{"enclosures": ["none"]}`: "invalid"} {
		if _, got := r.as(readerToken, "POST", path, body); !strings.Contains(got, `"reason":"`+reason+`"`) {
			t.Errorf("%s answered a reader %s", body, got)
		}
	}
	for want, err := range map[string]error{"no-read-token": nodeapi.ErrNoReadToken, "read-token-refused": nodeapi.ErrToken,
		"no-answer": nodeapi.ErrNoAnswer} {
		r.nodes["a"].Refuse(err)
		status, got := r.as(readerToken, "POST", path, question)
		if status != 200 || strings.Count(got, `"reason":"`+want+`"`) != 1 || strings.Count(got, `"done":true`) != 1 {
			t.Errorf("with %v at one a reader got %d %s", err, status, got)
		}
	}
	r.nodes["a"].Refuse(nil)
	if after := seq(); after != before {
		t.Errorf("a reader's questions left events: %v is %v", before, after)
	}
	status, got = r.as(testToken, "POST", path, question)
	if status != 200 || strings.Count(got, `"seed"`) != 2 || seq() == before {
		t.Errorf("the admin got %d %s", status, got)
	}
	for _, act := range []string{"machine-button", "graphql2", "graphql%20"} {
		if status, got := r.as(readerToken, "POST", "/v0/operator/"+act, question); status != 403 {
			t.Errorf("%s answered a reader %d %s", act, status, got)
		}
	}
	r.cfg.Keeper.Leave("a")
	status, got = r.as(readerToken, "POST", path, question)
	if status != 200 || !strings.Contains(got, `"a":{"done":false`) || !strings.Contains(got, `"reason":"not-joined"`) {
		t.Errorf("without its node a reader got %d %s", status, got)
	}
}

// No node is asked where one has no such act.
func TestAReaderAsksANodeThatTakesNoQuestion(t *testing.T) {
	r := newRig(t, withReaders(readerToken), func(r *rig) {
		r.nodes["b"] = fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: ports, Old: true})
	})
	status, got := r.as(readerToken, "POST", "/v0/operator/graphql", `{"enclosures": ["a", "b"], "body": {"query": "{x}"}}`)
	if status != 400 || !reflect.DeepEqual(jsonOf(t, got), jsonOf(t, `{"reason": "no-act", "enclosures": {"b": "no-act"}}`)) {
		t.Errorf("it answered %d %s", status, got)
	}
}

func TestClocksOfAttachedForAReader(t *testing.T) {
	for want, err := range map[string]error{"no-read-token": nodeapi.ErrNoReadToken, "read-token-refused": nodeapi.ErrToken,
		"no-answer": nodeapi.ErrNoAnswer} {
		var asked []bool
		r := newRig(t, withReaders(readerToken), func(r *rig) {
			r.records = r.records[1:]
			r.cfg.BMCClocks = func(_ context.Context, _ string, reader bool) ([]nodeapi.ControllerClock, error) {
				asked = append(asked, reader)
				return nil, err
			}
		})
		if _, got := r.as(readerToken, "GET", "/v0/controller/clocks", ""); !strings.Contains(got, `"reason":"`+want+`"`) {
			t.Errorf("with %v it is %s", err, got)
		}
		r.as(testToken, "GET", "/v0/controller/clocks", "")
		if !slices.Equal(asked, []bool{true, false}) {
			t.Errorf("the node was asked for a reader %v", asked)
		}
	}
}

// everyField is a question for each field of the schema that takes no name, of each type at the first place where it is.
func everyField(r *rig) string {
	r.Helper()
	type typed struct {
		Name, Kind string
		OfType     *typed
	}
	var schema struct {
		Data struct {
			Schema struct {
				Types []struct {
					Name   string
					Fields []struct {
						Name string
						Args []struct{ Type typed }
						Type typed
					}
				}
			} `json:"__schema"`
		}
	}
	_, got := r.as(readerToken, "POST", graphqlPath, `{"query": "{__schema {types {name fields {name args {type {kind}} `+
		`type {name kind ofType {name kind ofType {name kind ofType {name kind}}}}}}}}"}`)
	if err := json.Unmarshal([]byte(got), &schema); err != nil {
		r.Fatal(err)
	}
	seen := map[string]bool{}
	var of func(name string) string
	of = func(name string) string {
		seen[name] = true
		fields := "__typename"
		for _, t := range schema.Data.Schema.Types {
			if t.Name != name {
				continue
			}
			for _, f := range t.Fields {
				is := &f.Type
				for is.OfType != nil {
					is = is.OfType
				}
				switch {
				case slices.ContainsFunc(f.Args, func(a struct{ Type typed }) bool { return a.Type.Kind == "NON_NULL" }):
				case is.Kind != "OBJECT":
					if is.Kind != "UNION" {
						fields += " " + f.Name
					}
				case !seen[is.Name]:
					fields += " " + f.Name + " {" + of(is.Name) + "}"
				}
			}
		}
		return fields
	}
	question := of("Query")
	for _, name := range []string{"Kind", "Enclosure", "BMC", "Network", "Link"} {
		if !seen[name] {
			r.Fatalf("no %s is asked for: %s", name, question)
		}
	}
	return `{"query": "{` + question + `}"}`
}

// Each place where the site can have a secret has a marked one, which the admin gets by status or changes and no reader gets by
// anything.
func TestAReaderIsToldNoSecret(t *testing.T) {
	const mark = "MARKED"
	const password, staged, image = "host.setting.AdminPassword", "host.staged.AdminPassword", "bmc.media.Cd1"
	for _, key := range []string{password, staged, image} {
		if !reconcile.Secretive(key) {
			t.Fatalf("%s is no key that can have a secret", key)
		}
	}
	r := newRigOf(t, func() *site.Site {
		s := twoTrays()
		k := s.Kinds["tray"]
		k.Powered = site.States{{password: mark + "-wanted"}, {staged: mark + "-wanted"}, {image: mark + "-wanted"}}
		s.Kinds["tray"] = k
		return s
	}(), withReaders(readerToken), func(r *rig) {
		r.records[0].BMCs[0].Password = mark + "-login"
		r.cfg.Networks = func() map[string]fabrics.Status {
			return map[string]fabrics.Status{"lan": {Kind: fabrics.Ethernet, Phase: fabrics.Failed, Faults: []reconcile.Fault{},
				Error: "open /" + mark + "-key: no such file", Trouble: "in /" + mark + "-trouble"}}
		}
		r.nodes["a"] = fake.New(r.clock, fake.Config{Seed: mark + "-seed", Feed: "feed-a", Links: ports})
	})
	secrets := []string{mark + "-seed", mark + "-key", mark + "-trouble", mark + "-error", mark + "-body"}
	for i, key := range []string{password, staged, image} {
		value := fmt.Sprintf("%s-value-%d", mark, i)
		secrets = append(secrets, value)
		r.nodes["a"].Set(key, nodeapi.Value{Text: value})
		r.until("the change of "+key, func(e events.Event) bool { return e.Key == key && e.Value == value })
	}
	r.cfg.Log.Append(events.Event{Kind: events.Dropped, Value: `{"body": {"value": "` + mark + `-body"}}`})
	r.cfg.Log.Append(events.Event{Kind: events.NetworkFailed, Key: "lan", Value: "no-file", Error: mark + "-error"})

	told := ""
	for _, path := range []string{"/v0/status", "/v0/changes"} {
		_, got := r.as(testToken, "GET", path, "")
		told += got
	}
	for _, secret := range secrets {
		if !strings.Contains(told, secret) {
			t.Errorf("the admin is not told %s, so this shows nothing", secret)
		}
	}
	const nodesQuestion = `{"enclosures": ["a"], "body": {"query": "{machine {state {key value}}}"}}`
	if _, got := r.as(testToken, "POST", "/v0/operator/graphql", nodesQuestion); !strings.Contains(got, mark+"-seed") {
		t.Errorf("a node does not tell the admin its seed, so this shows nothing: %s", got)
	}
	if status, got := r.as(readerToken, "POST", "/v0/operator/graphql", nodesQuestion); status != 200 ||
		strings.Contains(got, mark) {
		t.Errorf("a question to a node answered %d with a secret: %s", status, got)
	}
	question := everyField(r)
	asked := 0
	for _, c := range new(server).calls() {
		if !c.Readers {
			continue
		}
		paths := []string{askable(c)}
		if c.ID == "operator-read" {
			paths = nil
			for _, id := range []string{"status", "schedule", "updates", "machine-changes", "snapshot", "snapshot-taken"} {
				paths = append(paths, "/v0/operator/"+id+"?enclosure=a&name="+url.QueryEscape("x"))
			}
		}
		for _, path := range paths {
			body := ""
			if c.ID == "graphql" {
				body = question
			}
			status, got := r.as(readerToken, c.Method, path, body)
			if asked++; strings.Contains(got, mark) || strings.Contains(got, testToken) {
				t.Errorf("%s %s answered %d with a secret: %s", c.Method, path, status, got)
			}
			if c.ID != "operator-read" && status != 200 {
				t.Errorf("%s answered %d %s", path, status, got)
			}
		}
	}
	if asked < len(readable) {
		t.Errorf("a reader asked %d times", asked)
	}
	// What is no secret stays, and the kind of what was left out does too.
	_, got := r.as(readerToken, "GET", "/v0/changes", "")
	for _, there := range []string{password, `"kind":"dropped"`, `"value":"no-file"`} {
		if !strings.Contains(got, there) {
			t.Errorf("a reader is not told %s", there)
		}
	}
}

func TestWhatDiffersForAReader(t *testing.T) {
	is := reconcile.State{Enclosures: map[string]reconcile.Enclosure{"a": {Seed: "s", Differs: []reconcile.Difference{
		{Key: "host.setting.P", Has: "x", Wants: "y"}, {Key: "nv0.link-width", Has: "1", Wants: "2"}}}}}
	got := stateForReaders(is).Enclosures["a"]
	want := reconcile.Enclosure{Differs: []reconcile.Difference{{Key: "host.setting.P"}, {Key: "nv0.link-width", Has: "1",
		Wants: "2"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("it is %+v", got)
	}
	if e := is.Enclosures["a"]; e.Seed != "s" || e.Differs[0].Has != "x" {
		t.Errorf("the state of the site became %+v", e)
	}
}
