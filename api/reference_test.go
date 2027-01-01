// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"bytes"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/sineferro/libhootl/api/operator"
	ref "github.com/sineferro/libhootl/testing/reference"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/graph"
	"github.com/sineferro/parliament/reconcile"
)

const referenceDir = "../docs/reference"

// doc is the document as a client reads it.
type doc struct {
	paths   map[string]map[string]any
	schemas *jsonschema.Compiler
	mu      sync.Mutex
}

const docURL = "http://test/operator-api.json"

var readDoc = sync.OnceValues(func() (*doc, error) {
	b, err := json.Marshal(reference())
	if err != nil {
		return nil, err
	}
	whole, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	d := &doc{paths: map[string]map[string]any{}, schemas: jsonschema.NewCompiler()}
	d.schemas.AssertFormat()
	for _, s := range child(whole, "components", "schemas").(map[string]any) {
		s.(map[string]any)["additionalProperties"] = false // a client lets others pass, and here they would be nowhere described
	}
	for path, item := range whole.(map[string]any)["paths"].(map[string]any) {
		d.paths[path] = item.(map[string]any)
	}
	return d, d.schemas.AddResource(docURL, whole)
})

func document(t testing.TB) *doc {
	t.Helper()
	d, err := readDoc()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func child(v any, keys ...string) any {
	for _, key := range keys {
		m, _ := v.(map[string]any)
		v = m[key]
	}
	return v
}

// fits checks a value against a schema of the document.
func (d *doc) fits(t testing.TB, value any, at ...string) error {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	pointer := ""
	for _, key := range at {
		pointer += "/" + url.PathEscape(strings.NewReplacer("~", "~0", "/", "~1").Replace(key))
	}
	s, err := d.schemas.Compile(docURL + "#" + pointer)
	if err != nil {
		t.Fatalf("%v is no schema: %v", at, err)
	}
	return s.Validate(value)
}

var asJSON = []string{"content", "application/json", "schema"}

type exchange struct {
	method, path, body string
	status             int
	answer             any
}

// call is the path of the document that serves a request, and what it says of that.
func (d *doc) call(method, path string) (template string, op any) {
	path, _, _ = strings.Cut(path, "?")
	if item, is := d.paths[path]; is { // before one with a name in it, as OpenAPI has it
		return path, item[strings.ToLower(method)]
	}
	for template, item := range d.paths {
		form := regexp.MustCompile(`\{\w+\}`).ReplaceAllString(template, "[^/]+")
		if regexp.MustCompile("^" + form + "$").MatchString(path) {
			return template, item[strings.ToLower(method)]
		}
	}
	return "", nil
}

// beyond is what is refused for what no schema can say: what the site has, a scale that is neither 0 nor 0.001 or more, and a
// length of time that is out of range.
var beyond = []string{`"to": "b/x4"`, `"to": "a/nv0"`, `"delay": "1h1ns"`, `"delay": "-1ns"`, "wait=-500ms", "wait=1m1ms"}

// holds checks that the document allows an answer, that it has what was asked for where the server took it, and that it refuses
// what the server does by its form.
func (d *doc) holds(t *testing.T, e exchange) {
	t.Helper()
	template, op := d.call(e.method, e.path)
	reason, _ := child(e.answer, "reason").(string)
	if reason == "no-route" && child(e.answer, "enclosure") == nil || reason == "no-method" { // one is of a node's API
		if op != nil {
			t.Errorf("%s %s is in the document, and is answered with %s", e.method, e.path, reason)
		}
		return
	}
	if op == nil {
		t.Errorf("%s %s is not in the document", e.method, e.path)
		return
	}
	if reason == internalError { // which any call may be answered with
		return
	}
	at := []string{"paths", template, strings.ToLower(e.method)}
	status := strconv.Itoa(e.status)
	if child(op, "responses", status) == nil {
		status = "default"
	}
	response := child(op, "responses", status)
	if response == nil {
		t.Errorf("%s %s answered %d, which the document does not have", e.method, e.path, e.status)
		return
	}
	switch has := child(response, "content") != nil; {
	case has != (e.answer != nil):
		t.Errorf("%s %s answered %d with %.200v; the document has a body: %v", e.method, e.path, e.status, e.answer, has)
	case has:
		// The validator wants its own numbers.
		if err := d.fits(t, plain(t, e.answer), append(at, append([]string{"responses", status}, asJSON...)...)...); err != nil {
			t.Errorf("%s %s answered %d %.300v, which the document does not allow: %v", e.method, e.path, e.status, e.answer, err)
		}
	}
	var no error
	if child(op, "requestBody") != nil {
		var body any
		if jsonv2.Unmarshal([]byte(e.body), &body) != nil {
			return
		}
		if limit, _ := child(op, "x-max-body-bytes").(json.Number).Int64(); int64(len(e.body)) > limit {
			return
		}
		if m, is := body.(map[string]any); is {
			maps.DeleteFunc(m, func(_ string, v any) bool { return v == nil })
		}
		no = d.fits(t, plain(t, body), append(at, append([]string{"requestBody"}, asJSON...)...)...)
	}
	no = errors.Join(no, d.asked(t, op, at, template, e.path))
	switch byForm := reason == "bad-body"; {
	case e.status < 300 && no != nil:
		t.Errorf("%s %s took %.200s, which the document does not allow: %v", e.method, e.path, e.body, no)
	case byForm && no == nil && !slices.ContainsFunc(beyond, func(s string) bool { return strings.Contains(e.path+e.body, s) }):
		t.Errorf("%s %s refused %.200s with %s, which the document allows", e.method, e.path, e.body, reason)
	}
}

// asked is what the document has against the names in a request's path and its query.
func (d *doc) asked(t *testing.T, op any, at []string, template, path string) (no error) {
	t.Helper()
	path, query, _ := strings.Cut(path, "?")
	given, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	in := strings.Split(path, "/")
	for i, part := range strings.Split(template, "/") {
		if name, is := strings.CutPrefix(part, "{"); is {
			given.Set(strings.TrimSuffix(name, "}"), in[i])
		}
	}
	parameters, _ := child(op, "parameters").([]any)
	for i, p := range parameters {
		name := child(p, "name").(string)
		if !given.Has(name) {
			if child(p, "required") == true {
				no = errors.Join(no, fmt.Errorf("%s is missing", name))
			}
			continue
		}
		if len(given[name]) > 1 {
			no = errors.Join(no, fmt.Errorf("%s is there twice", name))
		}
		var value any = given.Get(name)
		if child(p, "schema", "type") != "string" {
			if number := json.Number(given.Get(name)); json.Valid([]byte(number)) {
				value = number
			}
		}
		no = errors.Join(no, d.fits(t, value, append(at, "parameters", strconv.Itoa(i), "schema")...))
		given.Del(name)
	}
	if !strings.HasPrefix(template, "/v0/operator/") && len(given) > 0 {
		no = errors.Join(no, fmt.Errorf("%v are not known", given))
	}
	return no
}

func plain(t testing.TB, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if v, err = jsonschema.UnmarshalJSON(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestReferenceIsWritten(t *testing.T) {
	t.Parallel()
	for file, v := range map[string]object{"operator-api.json": reference(), "inventory.schema.json": inventory()} {
		var b strings.Builder
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		e.SetIndent("", "  ")
		if err := e.Encode(v); err != nil {
			t.Fatal(err)
		}
		ref.Matches(t, file, b.String())
	}
}

// inventory is the JSON Schema of the file that a tool reads for where the BMCs are.
func inventory() object {
	s := operator.Schema(operator.Config{Names: names, Words: map[string][]string{
		"MAC.role": words["MAC.role"], "Record.unknown": words["Enclosure.unknown"]}}, reflect.TypeFor[[]fleet.Record]())
	s["title"] = "The inventory of a site that parliament runs"
	s["description"] = "For the tools under test. Scenarios go by it, and `flightpath nvlink --bmcs` takes it as it is."
	return s
}

func TestSchemaIsWritten(t *testing.T) {
	t.Parallel()
	ref.Matches(t, "schema.graphql",
		"# What POST /v0/graphql can be asked. The code makes this file: run make reference.\n\n"+graph.Schema())
}

func TestInventoryIsAsItsSchemaSays(t *testing.T) {
	t.Parallel()
	c := jsonschema.NewCompiler()
	if err := c.AddResource(docURL, plain(t, inventory())); err != nil {
		t.Fatal(err)
	}
	s := c.MustCompile(docURL)
	records := []fleet.Record{{Name: "a", Place: "r1", Unit: 3, Incarnation: 1, BMCs: []fleet.BMC{{Redfish: "127.0.0.1:1",
		User: "root", Password: "x", MACs: []fleet.MAC{{Role: "host", Path: "/nic", MAC: "02:00:00:00:00:01"}}}}},
		{Name: "b", Place: "r1", BMCs: []fleet.BMC{}, Attached: true, Unknown: []string{"bmcs"}}}
	if err := s.Validate(plain(t, records)); err != nil {
		t.Error(err)
	}
	for _, text := range []string{`{}`, `[{"name": "a"}]`,
		`[{"name": "a", "place": "r1", "unit": 1, "incarnation": 1, "bmcs": [], "of": 1}]`} {
		if s.Validate(plain(t, json.RawMessage(text))) == nil {
			t.Errorf("it takes %s", text)
		}
	}
}

func TestReferenceIsServed(t *testing.T) {
	t.Parallel()
	want, err := json.Marshal(reference())
	if err != nil {
		t.Fatal(err)
	}
	if got := newRig(t).get("/v0/openapi.json"); !reflect.DeepEqual(any(got), jsonOf(t, string(want))) {
		t.Error("the server gives another document")
	}
}

// explained is a reason in what the document says of a refusal.
var explained = regexp.MustCompile("(?m)^- `([a-z-]+)`: ?(.*)$")

func TestEveryCallIsDescribed(t *testing.T) {
	t.Parallel()
	ids, used := map[string]bool{}, map[string]bool{}
	for _, c := range new(server).calls() {
		if c.ID == "" || c.Summary == "" || c.Text == "" || ids[c.ID] {
			t.Errorf("%s has the id %q, the summary %q and the text %q", c.Path, c.ID, c.Summary, c.Text)
		}
		ids[c.ID] = true
		if !slices.ContainsFunc(groups, func(g *huma.Tag) bool { return g.Name == c.Group }) {
			t.Errorf("%s is of the group %q", c.ID, c.Group)
		}
		responses, _ := child(document(t).paths[c.Path][strings.ToLower(c.Method)], "responses").(map[string]any)
		for _, response := range responses {
			for _, r := range explained.FindAllStringSubmatch(child(response, "description").(string), -1) {
				if used[r[1]] = true; r[2] == "" {
					t.Errorf("%s has the reason %q, which nothing explains", c.ID, r[1])
				}
			}
		}
	}
	for r := range reasonTexts {
		if !used[r] {
			t.Errorf("no call has the reason %q", r)
		}
	}
	var described func(at string, v any)
	described = func(at string, v any) {
		for key, within := range v.(map[string]any) {
			if properties, is := child(within, "properties").(map[string]any); is {
				described(key+".", properties)
			} else if text, _ := child(within, "description").(string); text == "" && at != "" {
				t.Errorf("%s%s has no description", at, key)
			}
		}
	}
	d := document(t)
	described("", plain(t, reference()["components"].(object)["schemas"]))
	for path, item := range d.paths {
		for method, op := range item {
			parameters, _ := child(op, "parameters").([]any)
			for _, p := range parameters {
				if child(p, "description") == "" {
					t.Errorf("%s %s: %v has no description", method, path, child(p, "name"))
				}
			}
		}
	}
}

// Nothing is wrong with a request that has no body, query or name but its token.
func TestEveryCallWantsTheToken(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, c := range new(server).calls() {
		req := r.request(r.ctx, c.Method, strings.NewReplacer("{name}", "a", "{id}", "1").Replace(c.Path), c.Example)
		req.Header.Del("Authorization")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		says := child(document(t).paths[c.Path][strings.ToLower(c.Method)], "responses", "401")
		if res.StatusCode != 401 || len(b) != 0 || says == nil || child(says, "content") != nil ||
			res.Header.Get("WWW-Authenticate") != child(says, "headers", "WWW-Authenticate", "schema", "const") {
			t.Errorf("%s without it answered %d %q; the document says %v", c.ID, res.StatusCode, b, says)
		}
	}
}

// Doubts are raised by events, whose kinds may grow.
func TestWhyKnowsEveryDoubt(t *testing.T) {
	t.Parallel()
	for kind := range events.Kinds {
		if events.IsDoubt(kind) && !slices.Contains(whys, kind) {
			t.Errorf("%s is no word of why", kind)
		}
	}
}

func TestReferenceLinksLeadSomewhere(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(reference())
	if err != nil {
		t.Fatal(err)
	}
	links := regexp.MustCompile(`\]\(([^)#]+)#?([^)]*)\)`).FindAllStringSubmatch(string(b), -1)
	if len(links) == 0 {
		t.Fatal("there are none")
	}
	for _, link := range links {
		if strings.HasPrefix(link[1], "https://") {
			continue
		}
		page, err := os.ReadFile(filepath.Join(referenceDir, link[1]))
		if err != nil {
			t.Error(err)
			continue
		}
		found := link[2] == ""
		for _, h := range regexp.MustCompile("(?m)^#+ (.+)$").FindAllStringSubmatch(string(page), -1) {
			anchor := regexp.MustCompile(`[^a-z0-9 -]`).ReplaceAllString(strings.ToLower(h[1]), "")
			found = found || strings.ReplaceAll(anchor, " ", "-") == link[2]
		}
		if !found {
			t.Errorf("%s has no heading for #%s", link[1], link[2])
		}
	}
}

// Each call is tried with a request that it takes and one that it does not. What rig.call sees is held to the document, here and
// in all other tests.
func TestEveryCallAnswersAsTheReferenceSays(t *testing.T) {
	t.Parallel()
	r := newRig(t, func(r *rig) {
		r.cfg.Keeper.Inside(networks{make(chan reconcile.FaultAct, 1)})
		r.cfg.StartNetwork = func(_ context.Context, name string) error {
			if name == "wan" {
				return reconcile.ErrUnknown
			}
			return nil
		}
		r.cfg.Period = func(_ context.Context, name string) (fabrics.Period, error) {
			if name == "lan" {
				return fabrics.Period{}, fabrics.ErrNoLimit
			}
			return fabrics.Period{Verdict: "kept", Cables: []fabrics.Carried{{Limit: 1}}}, nil
		}
		r.cfg.Start = func(_ context.Context, name string) error {
			if name == "b" {
				return fleet.ErrNotExited
			}
			return nil
		}
	})
	file := `{"file": "` + filepath.Join(t.TempDir(), "s") + `"}`
	run, hall := r.get("/v0/status")["run"].(string), aHall(t)
	tried := map[string][2]bool{}
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/v0/openapi.json", ``, 200},
		{"GET", "/v0/status", ``, 200},
		{"GET", "/v0/site", ``, 200},
		{"POST", "/v0/graphql", `{"query": "{feeds {on}}"}`, 200}, {"POST", "/v0/graphql", `{"query": 1}`, 400},
		{"GET", "/v0/clock", ``, 200},
		{"POST", "/v0/clock/scale", `{"scale": 2}`, 200}, {"POST", "/v0/clock/scale", `{"scale": "2"}`, 400},
		{"GET", "/v0/controller/clocks", ``, 200},
		{"GET", "/v0/alarms", ``, 200},
		{"GET", "/v0/totals", ``, 200},
		{"GET", "/v0/enclosures", ``, 200},
		{"POST", "/v0/enclosures/start", `{"enclosure": "a"}`, 204}, {"POST", "/v0/enclosures/start",
			`{"enclosure": "b"}`, 409},
		{"POST", "/v0/enclosures/start", `{"name": "a"}`, 400},
		{"GET", "/v0/changes?after=0&max=5&wait=0s", ``, 200}, {"GET", "/v0/changes?max=0", ``, 400},
		{"POST", "/v0/accept", `{"run": "` + run + `", "seq": 0}`, 200}, {"POST", "/v0/accept", `{"run": "x", "seq": 0}`, 409},
		{"POST", "/v0/facts/feed", `{"feed": "whip", "on": true}`, 200},
		{"POST", "/v0/facts/feed", `{"feed": 1}`, 400},
		{"POST", "/v0/facts/bus", `{"bus": "bar", "broken": false}`, 200}, {"POST", "/v0/facts/bus", `{"bus": "bar"}`, 400},
		{"POST", "/v0/facts/loop", `{"loop": "cool", "state": "lost"}`, 200},
		{"POST", "/v0/facts/loop", `{"loop": "cool", "state": "warm"}`, 400},
		{"POST", "/v0/facts/path", `{"path": "cable", "out": true}`, 200},
		{"POST", "/v0/facts/path", `{"path": "x", "out": true}`, 400},
		{"POST", "/v0/facts/link", `{"link": "a/nv0", "loss": 1}`, 200},
		{"POST", "/v0/facts/link", `{"link": "a/nv0", "loss": 1, "delay": "1s"}`, 400},
		{"POST", "/v0/facts/leak", `{"place": "r1", "size": "small"}`, 200},
		{"POST", "/v0/facts/leak", `{"place": "r1", "size": "small", "after": "1s"}`, 400},
		{"POST", "/v0/facts/enclosure", `{"enclosure": "a", "out": true}`, 200},
		{"POST", "/v0/facts/enclosure", `{"enclosure": "a", "out": true, "of": 1}`, 400},
		{"POST", "/v0/networks/start", `{"network": "lan"}`, 204}, {"POST", "/v0/networks/start", `{}`, 400},
		{"POST", "/v0/networks/start", `{"network": "wan"}`, 400},
		{"POST", "/v0/networks/period", `{"network": "ib"}`, 200}, {"POST", "/v0/networks/period", `{}`, 400},
		{"POST", "/v0/networks/period", `{"network": "lan"}`, 409},
		{"POST", "/v0/networks/fault", `{"network": "lan", "kind": "api-down", "on": true}`, 200},
		{"POST", "/v0/networks/fault", `{"network": "lan", "kind": "switch-stop", "of": "no-switch", "on": true}`, 409},
		{"GET", "/v0/status", ``, 200}, // with all of these
		{"POST", "/v0/schedule/add", `{"act": "facts-feed", "body": {"feed": "whip", "on": true}, "after": "1h"}`, 200},
		{"POST", "/v0/schedule/add", `{"act": "facts-feed", "body": {"feed": "whip"}, "after": "1h"}`, 400},
		{"POST", "/v0/schedule/add", `{"act": "facts-feed", "body": {"feed": "x", "on": true}, "after": "1h"}`, 400},
		{"GET", "/v0/schedule", ``, 200},
		{"POST", "/v0/schedule/clear", `{"id": 1}`, 204}, {"POST", "/v0/schedule/clear", `{"id": 1}`, 409},
		{"POST", "/v0/schedule/clear", `{"id": 99}`, 400}, {"POST", "/v0/schedule/clear", `{}`, 400},
		{"POST", "/v0/operator/machine-button", `{"enclosures": ["a", "b"], "body": {"computer": "host"}}`, 200},
		{"POST", "/v0/operator/machine-button", `{"enclosures": ["a", "a"]}`, 400},
		{"POST", "/v0/operator/graphql", `{"enclosures": ["a"], "body": {"query": "{machine {state {key}}}"}}`, 200},
		{"POST", "/v0/operator/graphql", `{}`, 400},
		{"GET", "/v0/operator/updates?enclosure=a", ``, 200}, {"GET", "/v0/operator/updates", ``, 400},
		{"POST", "/v0/snapshot", file, 200}, {"POST", "/v0/snapshot", file, 409},
		{"POST", "/v0/restore", file, 200}, {"POST", "/v0/restore", `{"file": "s"}`, 400},
		{"GET", "/v0/changes", ``, 200},
		{"GET", "/v0/graphql?query=%7Bfeeds%7Bon%7D%7D", ``, 200}, {"GET", "/v0/graphql", ``, 400},
		{"GET", "/v0/plant", ``, 200},
		{"POST", "/v0/plant/act", `{"do": "feed/off", "of": "power"}`, 204}, {"POST", "/v0/plant/act", `{}`, 400},
	} {
		r := r
		if strings.HasPrefix(c.path, "/v0/plant") {
			r = hall
		}
		if status, got := r.call(c.method, c.path, c.body); status != c.status {
			t.Errorf("%s %s %s answered %d %v, want %d", c.method, c.path, c.body, status, got, c.status)
		}
		_, op := document(t).call(c.method, c.path)
		id, _ := child(op, "operationId").(string)
		is := tried[id]
		is[0], is[1] = is[0] || c.status < 300, is[1] || c.status >= 400
		// Without a body, a query or a name nothing can be wrong.
		tried[id] = [2]bool{is[0], is[1] || child(op, "requestBody") == nil && child(op, "parameters") == nil}
	}
	for _, c := range new(server).calls() {
		if tried[c.ID] != [2]bool{true, true} {
			t.Errorf("%s was tried with a request that it takes, and with one that it does not: %v", c.ID, tried[c.ID])
		}
	}
}

// What a question is answered with has two types, and is the same in both.
func TestDocumentHasBothTypesOfGraphQL(t *testing.T) {
	t.Parallel()
	responses := child(document(t).paths["/v0/graphql"], "post", "responses").(map[string]any)
	some := 0
	for status, of := range responses {
		if child(of, "content") == nil {
			continue
		}
		plain, its := child(of, "content", "application/json"), child(of, "content", "application/graphql-response+json")
		if some++; plain == nil || !reflect.DeepEqual(plain, its) {
			t.Errorf("%s is %v, and as GraphQL has it %v", status, plain, its)
		}
	}
	if some < 5 {
		t.Errorf("%d answers have a body", some)
	}
}
