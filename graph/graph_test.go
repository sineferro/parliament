// SPDX-License-Identifier: BSD-3-Clause

package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/graph-gophers/graphql-go/ast"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

// all has something of every type of the schema, and what may not be in an answer.
const all = `apiVersion: parliament/v0
kind: Site
places: {hall: {kind: hall}, r1: {kind: rack, in: hall}}
networks:
  ib: {technology: NDR, shape: fat-tree, blocking: "4:2", throughput: "1/2", rails: 2, deviationAcceptedBy: a pillar,
    tolerance: {blocking: "3:1", throughput: "1/3", cables: 4}}
  nvl: {technology: NVLink}
kinds:
  shelf: {platform: shelf, bundle: b1, feed: a-feed-of-it, load: watts, delivers: {output.power: "on"}}
  host:
    platform: host
    load: watts
    releasesPerst: {host.power: "on"}
    ports: {"hca{0..1}": 4, "nv{0..1}": 2}
    network:
      "hca{0..1}": {of: ib, technology: HDR, rail: "{1..2}", plane: "{1..2}", number: "1", device: "mlx5_{0..1}"}
      "nv{0..1}": {of: nvl}
  switch: {platform: switch, ports: {"p{1..2}": 4, q1: 2}, network: {"p{1..2}": {of: ib, joins: hosts, number: "{1..2}"}},
    passes: false}
  inner: {platform: inner, perst: slot.perst}
  twin: {platform: twin}
feeds: {whip: {at: r1/40, capacity: 6000.5}, spare: {at: hall}}
buses: {bar: {at: r1/39, from: ["shelf-{1..2}"], need: 2, capacity: 5000}}
loops: {cool: {at: hall, serves: [h-1]}, unused: {at: r1/38}}
enclosures:
  "shelf-{1..2}": {kind: shelf, at: "r1/{1..2}", feeds: {from: [whip]}}
  h-1: {kind: host, at: r1/3, feeds: {from: [bar, whip], need: 2}, group: g1, attach: "operator.example:9001",
    bmc: {redfish: "redfish.example:443", ipmi: "ipmi.example:623"}}
  h-2: {kind: host, at: hall, vm: settings-of-a-vm.yaml}
  card: {kind: inner, in: h-1}
  sw: {kind: switch, at: r1/4, level: 1}
  tw: {kind: twin, at: r1/5, feeds: {from: {feed-b: bar, feed-a: whip}}}
links:
  - {a: h-1/hca0, b: sw/p1, path: loom, width: 2}
  - {a: h-2/hca0, b: sw/p2, path: loom}
  - {a: h-1/nv0, b: h-2/nv0}
  - {a: h-2/hca1, b: sw/q1}
`

// held is a graph over a model that a test acts on.
type held struct {
	*testing.T
	*Graph
	model *facts.Model
	seq   uint64
}

func hold(t *testing.T, s *site.Site) *held {
	h := &held{T: t, model: facts.New(s), seq: 1}
	h.Graph = New(s, func() (*facts.Graph, uint64) { return h.model.Graph(), h.seq }, func() []fleet.Record {
		return []fleet.Record{{Name: "h-1", BMCs: []fleet.BMC{{Redfish: "10.0.0.1:443", IPMI: "10.0.0.1:623", User: "root",
			Password: "a-password", MACs: []fleet.MAC{{Role: "host", Path: "/nic", MAC: "02:00:00:00:00:01"}}}}}}
	})
	return h
}

func ofText(t *testing.T, text string) *site.Site {
	t.Helper()
	s, err := site.Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func rack(t *testing.T) *site.Site {
	t.Helper()
	f, err := os.Open("../examples/rack/rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platforms.Of("../examples/rack/roost"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (h *held) act(all ...facts.Act) {
	h.Helper()
	for _, a := range all {
		if _, err := h.model.Apply(a); err != nil {
			h.Fatal(err)
		}
	}
}

// ask gives the answer to a question that has one.
func (h *held) ask(question string) map[string]any {
	h.Helper()
	data, seq, err := h.Ask(h.Context(), question, "", nil)
	var answer map[string]any
	if err != nil || seq != h.seq || json.Unmarshal(data, &answer) != nil {
		h.Fatalf("%.200s: %.200s at %d, %v %v", question, data, seq, err, mistakes(err))
	}
	return answer
}

func mistakes(err error) []Mistake {
	all, _ := errors.AsType[Mistakes](err)
	return all
}

func jsonOf(t *testing.T, text string) (v map[string]any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

const story = `{feed(name: "whip-1") {on powers {name delivers {
  name up from {name fedBy {__typename ... on Feed {name on}}}
  powers {name kind links(network: "ib") {path up}}}}}}`

// What hangs on a feed, and which InfiniBand cables that means, by the site file and the facts.
func TestWhatHangsOnAFeed(t *testing.T) {
	h := hold(t, rack(t))
	want := func(on, up bool, shelf2 bool, down ...string) map[string]any {
		var powers []string
		one := func(name, kind string, paths ...string) {
			var links []string
			for _, p := range paths {
				links = append(links, fmt.Sprintf(`{"path": %q, "up": %v}`, p, !slices.Contains(down, p)))
			}
			powers = append(powers, fmt.Sprintf(`{"name": %q, "kind": %q, "links": [%s]}`, name, kind, strings.Join(links, ",")))
		}
		for i := 1; i <= 2; i++ {
			var paths []string
			for j := 1; j <= 4; j++ {
				paths = append(paths, fmt.Sprintf("hca%d-cable-%d", i-1, j))
			}
			paths = append(paths, fmt.Sprintf("uplink-%d-1", i), fmt.Sprintf("uplink-%d-2", i))
			one(fmt.Sprintf("leaf-%d", i), "ibswitch", paths...)
		}
		for i := 1; i <= 2; i++ {
			one(fmt.Sprintf("spine-%d", i), "ibswitch", fmt.Sprintf("uplink-1-%d", i), fmt.Sprintf("uplink-2-%d", i))
		}
		one("sw-1", "switch")
		one("sw-2", "switch")
		for i := 1; i <= 4; i++ {
			one(fmt.Sprintf("tray-%d", i), "tray", fmt.Sprintf("hca0-cable-%d", i), fmt.Sprintf("hca1-cable-%d", i))
		}
		return jsonOf(t, fmt.Sprintf(`{"feed": {"on": %v, "powers": [{"name": "shelf-1", "delivers": [{"name": "busbar",
			"up": %v, "from": [{"name": "shelf-1", "fedBy": [{"__typename": "Feed", "name": "whip-1", "on": %v}]},
			{"name": "shelf-2", "fedBy": [{"__typename": "Feed", "name": "whip-2", "on": %v}]}], "powers": [%s]}]}]}}`,
			on, up, on, shelf2, strings.Join(powers, ",")))
	}
	for name := range h.site.Enclosures {
		if _, err := h.model.Read(name, facts.Reading{"host.power": "on", "output.power": "on"}); err != nil {
			t.Fatal(err)
		}
	}
	h.model.Settle()
	for _, c := range []struct {
		name string
		acts []facts.Act
		want map[string]any
	}{
		{"at first", nil, want(true, true, true)},
		{"with the feed off", []facts.Act{{Feed: &facts.FeedAct{Feed: "whip-1"}}}, want(false, true, true)},
		{"with a cable out too", []facts.Act{{Path: &facts.PathAct{Path: "uplink-1-2", Out: true}}},
			want(false, true, true, "uplink-1-2")},
		{"with both feeds off", []facts.Act{{Feed: &facts.FeedAct{Feed: "whip-2"}}}, want(false, false, false, "uplink-1-1",
			"uplink-1-2", "uplink-2-1", "uplink-2-2", "hca0-cable-1", "hca0-cable-2", "hca0-cable-3", "hca0-cable-4",
			"hca1-cable-1", "hca1-cable-2", "hca1-cable-3", "hca1-cable-4")},
	} {
		h.act(c.acts...)
		if got := h.ask(story); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %v\nwant %v", c.name, got, c.want)
		}
	}
}

// back has for each field that leads to another part of the site the one that leads back.
var back = [][2]string{
	{"Place.in", "Place.places"}, {"Place.feeds", "Feed.place"}, {"Place.buses", "Bus.place"}, {"Place.loops", "Loop.place"},
	{"Place.enclosures", "Enclosure.place"}, {"Kind.enclosures", "Enclosure.ofKind"}, {"Feed.powers", "Enclosure.fedBy"},
	{"Bus.powers", "Enclosure.fedBy"}, {"Bus.from", "Enclosure.delivers"}, {"Loop.serves", "Enclosure.cooledBy"},
	{"Enclosure.in", "Enclosure.holds"}, {"Enclosure.ports", "Port.enclosure"}, {"Port.link", "Link.ends"},
	{"Link.through", "Path.links"}, {"Link.network", "Network.links"}, {"Port.network", "Network.ports"},
}

// parts is how each type is asked for, and by what name.
var parts = map[string][2]string{"Place": {"places", "name"}, "Kind": {"kinds", "name"}, "Feed": {"feeds", "name"},
	"Bus": {"buses", "name"}, "Loop": {"loops", "name"}, "Path": {"paths", "name"}, "Network": {"networks", "name"},
	"Enclosure": {"enclosures", "name"}, "Link": {"links", "a"}}

// edges is every pair of names that a field joins.
func (h *held) edges(field string) (pairs []string) {
	h.Helper()
	of, name, _ := strings.Cut(field, ".")
	to := h.schema.AST().Types[of].(*ast.ObjectTypeDefinition).Fields.Get(name).Type.String()
	to = strings.Trim(to, "[]!")
	ask := name + "{" + "n:" + map[bool]string{true: "a", false: "name"}[to == "Link"] + "}"
	if to == "Source" {
		ask = name + "{... on Feed{n:name} ... on Bus{n:name}}"
	}
	var from []any
	if of == "Port" {
		for _, e := range h.ask("{enclosures{ports{n:name " + ask + "}}}")["enclosures"].([]any) {
			from = append(from, e.(map[string]any)["ports"].([]any)...)
		}
	} else {
		from = h.ask("{" + parts[of][0] + "{n:" + parts[of][1] + " " + ask + "}}")[parts[of][0]].([]any)
	}
	for _, one := range from {
		at := one.(map[string]any)
		all, is := at[name].([]any)
		if !is && at[name] != nil {
			all = []any{at[name]}
		}
		for _, other := range all {
			pairs = append(pairs, fmt.Sprintf("%v>%v", at["n"], other.(map[string]any)["n"]))
		}
	}
	slices.Sort(pairs)
	return pairs
}

func TestEveryEdgeLeadsBack(t *testing.T) {
	moved := func(link, to string) facts.Act { return facts.Act{Link: &facts.LinkAct{Link: link, To: &to}} }
	h := hold(t, ofText(t, all))
	for _, when := range []string{"at first", "with two plugs changed", "with one in a free port"} {
		switch when {
		case "with two plugs changed":
			h.act(moved("h-1/hca0", "sw/p2"))
		case "with one in a free port":
			h.act(moved("h-1/nv0", "h-2/nv1"))
		}
		there := map[string][]string{} // by type and other type, as an enclosure is fed by two
		for _, pair := range back {
			for i, field := range pair {
				edges := h.edges(field)
				if len(edges) == 0 {
					t.Errorf("%s: %s leads nowhere", when, field)
				}
				if i == 1 {
					for i, e := range edges {
						a, b, _ := strings.Cut(e, ">")
						edges[i] = b + ">" + a
					}
				}
				key := strings.Join(pair[:], " ")
				if strings.HasSuffix(key, "Enclosure.fedBy") {
					key = "Enclosure.fedBy"
				}
				if i == 0 {
					there[key] = append(there[key], edges...)
					continue
				}
				if there[key+" back"] = edges; true {
					slices.Sort(edges)
				}
			}
		}
		for key, edges := range there {
			if other, is := there[key+" back"]; is {
				if slices.Sort(edges); !slices.Equal(edges, other) {
					t.Errorf("%s: %s\nleads to    %q\nand is from %q", when, key, edges, other)
				}
			}
		}
	}
	if to := h.ask(`{link(a: "h-1/hca0") {b to ends {name}}}`); !reflect.DeepEqual(to, jsonOf(t,
		`{"link": {"b": "sw/p1", "to": "sw/p2", "ends": [{"name": "h-1/hca0"}, {"name": "sw/p2"}]}}`)) {
		t.Errorf("a cable that was moved is %v", to)
	}
}

func TestInlets(t *testing.T) {
	h := hold(t, ofText(t, all))
	h.act(facts.Act{Feed: &facts.FeedAct{Feed: "whip"}})
	h.act(facts.Act{Feed: &facts.FeedAct{Feed: "whip", On: true}}, facts.Act{Bus: &facts.BusAct{Bus: "bar", Broken: true}})
	if got := h.ask(`{tw: enclosure(name: "tw") {ac inlets {name on from {... on Feed {name on} ... on Bus {name up}}}}
		one: enclosure(name: "h-1") {inlets {name}}}`); !reflect.DeepEqual(got, jsonOf(t, `{"tw": {"ac": true, "inlets": [
		{"name": "feed-a", "on": true, "from": {"name": "whip", "on": true}},
		{"name": "feed-b", "on": false, "from": {"name": "bar", "up": false}}]}, "one": {"inlets": []}}`)) {
		t.Errorf("it is %v", got)
	}
}

func TestALinkIsOfTheNetworkOfItsAEnd(t *testing.T) {
	h := hold(t, ofText(t, all)) // q1 is of none
	if got := h.ask(`{link(a: "h-2/hca1") {network {name}}}`); !reflect.DeepEqual(got, jsonOf(t,
		`{"link": {"network": {"name": "ib"}}}`)) {
		t.Errorf("it is %v", got)
	}
}

// oneWay is what has no way back: a list by names, a choice of another edge, and what is a detail of one part.
var oneWay = []string{"Enclosure.links", "Enclosure.bmcs", "BMC.macs", "Bus.shares", "Share.enclosure", "Link.why",
	"Enclosure.inlets", "Inlet.from", "Network.tolerance"}

func TestEveryFieldOfAPartIsAnEdgeThatIsTried(t *testing.T) {
	h := hold(t, ofText(t, all))
	for name, of := range h.schema.AST().Types {
		object, is := of.(*ast.ObjectTypeDefinition)
		if !is || strings.HasPrefix(name, "__") || name == "Query" {
			continue
		}
		for _, f := range object.Fields {
			to := h.schema.AST().Types[strings.Trim(f.Type.String(), "[]!")]
			if _, scalar := to.(*ast.ScalarTypeDefinition); scalar {
				continue
			}
			field := name + "." + f.Name
			tried := func(pair [2]string) bool { return slices.Contains(pair[:], field) }
			if !slices.Contains(oneWay, field) && !slices.ContainsFunc(back, tried) {
				t.Errorf("nothing leads back from %s", field)
			}
		}
	}
}

// everything asks for every field, as far as depth.
func (h *held) everything(of string, depth int) string {
	var b strings.Builder
	switch t := h.schema.AST().Types[of].(type) {
	case *ast.Union:
		for _, one := range t.UnionMemberTypes {
			fmt.Fprintf(&b, "... on %s{f%s:%s} ", one.Name, one.Name, "name")
		}
	case *ast.ObjectTypeDefinition:
		for _, f := range t.Fields {
			to := strings.Trim(f.Type.String(), "[]!")
			if _, scalar := h.schema.AST().Types[to].(*ast.ScalarTypeDefinition); scalar {
				b.WriteString(f.Name + " ")
			} else if depth > 1 {
				b.WriteString(f.Name + "{" + h.everything(to, depth-1) + "} ")
			}
		}
	}
	return b.String()
}

func TestNothingSecretCanBeAsked(t *testing.T) {
	h := hold(t, ofText(t, all))
	questions := []string{"{enclosures {bmcs {" + h.everything("BMC", 2) + "}}}"}
	for _, f := range h.schema.AST().Types["Query"].(*ast.ObjectTypeDefinition).Fields {
		if len(f.Arguments) == 0 {
			questions = append(questions, "{"+f.Name+" {"+h.everything(strings.Trim(f.Type.String(), "[]!"), 2)+"}}")
		}
	}
	var text []byte
	for _, question := range questions {
		b, err := json.Marshal(h.ask(question))
		if err != nil {
			t.Fatal(err)
		}
		text = append(text, b...)
	}
	for _, shown := range []string{"02:00:00:00:00:01", `"10.0.0.1:443"`, `"10.0.0.1:623"`, `"root"`} {
		if !strings.Contains(string(text), shown) {
			t.Errorf("no answer has %q", shown)
		}
	}
	for _, secret := range []string{"a-password", "operator.example", "redfish.example", "ipmi.example", "settings-of-a-vm",
		"a-feed-of-it"} {
		if strings.Contains(string(text), secret) {
			t.Errorf("the answer has %q", secret)
		}
	}
	for name, of := range h.schema.AST().Types {
		if object, is := of.(*ast.ObjectTypeDefinition); is {
			for _, f := range object.Fields {
				for _, word := range []string{"password", "token", "attach", "operator", "secret"} {
					if strings.Contains(strings.ToLower(f.Name), word) && f.Name != "attached" {
						t.Errorf("the schema has %s.%s", name, f.Name)
					}
				}
			}
		}
	}
}

// around is a question that goes from an enclosure over its cables and back, so many times. It is 2 fields and 3 for each
// round deep.
func around(rounds int) string {
	ask := "name"
	for range rounds {
		ask = "links {ends {enclosure {" + ask + "}}}"
	}
	return `{enclosure(name: "tray-1") {` + ask + `}}`
}

// reads is what clients ask to read a schema, by nine types within one another.
var reads = `query IntrospectionQuery {__schema {queryType {name} mutationType {name} subscriptionType {name}
	types {...FullType} directives {name description locations args {...InputValue}}}}
	fragment FullType on __Type {kind name description fields(includeDeprecated: true) {name description
	args {...InputValue} type {...TypeRef} isDeprecated deprecationReason} inputFields {...InputValue}
	interfaces {...TypeRef} enumValues(includeDeprecated: true) {name description isDeprecated deprecationReason}
	possibleTypes {...TypeRef}}
	fragment InputValue on __InputValue {name description type {...TypeRef} defaultValue}
	fragment TypeRef on __Type {kind name` + strings.Repeat(" ofType {kind name", 9) + strings.Repeat("}", 10)

func TestLimits(t *testing.T) {
	h := hold(t, rack(t))
	var types string
	for i := range 100 {
		types += fmt.Sprintf("n%d: fields {name type {name}} ", i)
	}
	chain := func(definitions int) string {
		all := "{enclosures {name ...F2}}"
		for i := 2; i <= definitions; i++ {
			all += fmt.Sprintf(" fragment F%d on Enclosure {name", i)
			if i < definitions {
				all += fmt.Sprintf(" ...F%d", i+1)
			}
			all += "}"
		}
		return all
	}
	var operations string
	for i := range 200 {
		operations += fmt.Sprintf("query q%d {...F}", i)
	}
	shared := "fragment F on Query {place(name: [" + strings.Repeat("$k ", 500) + "]) {name}}"
	for _, c := range []struct {
		name, question string
		want           error
	}{
		{"as deep as may be", `{enclosure(name: "shelf-1") {` + strings.Repeat("place {feeds {", 7) + "name" +
			strings.Repeat("}}", 7) + `}}`, nil},
		{"one deeper", `{enclosure(name: "shelf-1") {` + strings.Repeat("place {feeds {", 7) + "place {name}" +
			strings.Repeat("}}", 7) + `}}`, ErrDeep},
		{"round and round", `{enclosures {...F}} fragment F on Enclosure {in {...F}}`, ErrDeep},
		{"twice over the cables", around(2), nil},
		{"four times", around(4), ErrMuch},
		{"what a client reads the schema by", reads, nil},
		{"the schema again and again", "{__schema {types {" + types + "}}}", ErrMuch},
		{"many names for one field", `{links {ends {enclosure {links {ends {` + func() (names string) {
			for i := range 900 {
				names += fmt.Sprintf(" n%d:name", i)
			}
			return names
		}() + `}}}}}}`, ErrMuch},
		{"too many fields", "{enclosures {" + strings.Repeat("name ", 1000) + "}}", ErrMuch},
		{"fragments that double", `{enclosures {...F0}} ` + func() (all string) {
			for i := range 12 {
				all += fmt.Sprintf("fragment F%d on Enclosure {...F%d ...F%d} ", i, i+1, i+1)
			}
			return all + "fragment F12 on Enclosure {name}"
		}(), ErrMuch},
		{"as many definitions as may be", chain(16), nil},
		{"one more", chain(17), ErrMuch},
		{"many operations", operations + shared, ErrMuch},
		{"many without a name", strings.Repeat("{...F}", 200) + shared, ErrMuch},
		{"a type of lists within lists", "query ($k: " + strings.Repeat("[", 900) + "Int" + strings.Repeat("]", 900) + ") {" +
			strings.Repeat("...F ", 100) + "} " + shared, ErrMuch},
	} {
		data, _, err := h.Ask(t.Context(), c.question, "", nil)
		if !errors.Is(err, c.want) || (data == nil) != (c.want != nil) {
			t.Errorf("%s: %d bytes and %v, want %v", c.name, len(data), err, c.want)
		}
		if h.ask(`{enclosure(name: "tray-1") {name}}`) == nil {
			t.Errorf("%s: no answer after it", c.name)
		}
	}
}

// The library looks at a question again for each of its definitions, before any other limit counts.
func TestDefinitionsAreCounted(t *testing.T) {
	many := strings.Repeat("{x}", 40)
	for _, c := range []struct {
		name, question string
		want           int
	}{
		{"none", "", 0},
		{"of every sort", "{a} query b {c {d}} mutation {e} subscription {f} fragment g on H {i}", 5},
		{"side by side", many, 40},
		{"objects of a default", `query($a: T = {b: {c: 1}}, $d: [T] = [{b: 1} {b: 2}]) @e(f: {g: 1}) {h}`, 1},
		{"objects of an argument", `{a(b: {c: {d: 1}}) @e(f: {g: 1}) {h}}`, 1},
		{"braces in a text", `{a(b: "}{ \"}{ \\") {c}} {d}`, 2},
		{"braces with escapes", `{a(b: "\u{41}\u{0001F600}") {c}} {d}`, 2},
		{"braces in a comment", "{a #}{}{ \"\n} #\r{b}", 2},
		{"braces in a block of text", `{a(b: """}{ " "" \""" }{""") {c}} {d}`, 2},
		{"after an empty block", `"""""" query a {b} """""" query c {d}`, 2},
		{"after a block that ends in a backslash", `"""\\""" """ query a {b} {c}`, 2},
		{"between blocks", `""" """` + many + `""" """`, 40},
		{"after a text that opens a block", `"a"""" """` + many + `""" """`, 40},
		{"after a text that opens a block over lines", "\"a\"\"\n\"\"\"" + many, 40},
		{"after a text with a carriage return", "\"\r\"\"\"\"\"" + many, 40},
		{"between blocks with a quote in each", `""" " """` + many + `""" " """`, 40},
		{"after a comment with quotes", "#\"\"\"\n" + many, 40},
	} {
		if got := definitions(c.question); got != c.want {
			t.Errorf("%s: %d definitions, want %d", c.name, got, c.want)
		}
	}
}

// What the library would check for long is refused before it begins, and a large question of a usual form is not.
func TestDear(t *testing.T) {
	uses := func(n int) string { return "{" + strings.Repeat("a(k: $k) ", n) + "}" }
	// n operations, each with the variable, that share a fragment
	several := func(n int, of string, used int) (all string) {
		for i := range n {
			all += fmt.Sprintf("query q%d($k: %s) {...F} ", i, of)
		}
		return all + "fragment F on Query " + uses(used)
	}
	many := func(n int) map[string]any { return map[string]any{"k": slices.Repeat([]any{"card1"}, n)} }
	for _, c := range []struct {
		name, question string
		variables      map[string]any
		want           bool
	}{
		{"thousands of values", "query ($k: [String!]) " + uses(3), many(5000), false},
		{"many uses of a variable", "query ($k: [String!]) " + uses(990), nil, false},
		{"more of them", "query ($k: [String!]) " + uses(1000), nil, true},
		{"many uses in several operations", several(9, "Int", 80), nil, false},
		{"more there", several(9, "Int", 120), nil, true},
		{"lists within lists, in several", several(9, strings.Repeat("[", 120)+"Int"+strings.Repeat("]", 120), 1), nil, true},
		{"many spreads", strings.Repeat("{...F}", 9) + "fragment F on Query {" + strings.Repeat("...F ", 120) + "}", nil, true},
		{"many uses of many values", "query ($k: [String!]) " + uses(200), many(200), true},
		{"of values within values", "query ($k: [String!]) " + uses(200),
			map[string]any{"k": []any{map[string]any{"in": many(200)["k"]}}}, true},
		{"many spreads of many texts", "{" + strings.Repeat("...F ", 200) + "} fragment F on Query {a(k: [" +
			strings.Repeat(`"" `, 200) + "])}", nil, true},
		{"a long name", "query " + strings.Repeat("q", 255) + "{a}", nil, false},
		{"a longer one", "query " + strings.Repeat("q", 256) + "{a}", nil, true},
		{"a long text", `{a(k: "` + strings.Repeat("$k ... [", 2000) + `")}`, nil, false},
	} {
		if got := dear(c.question, c.variables); got != c.want {
			t.Errorf("%s: %t, want %t", c.name, got, c.want)
		}
	}
}

// However a question is written, the library finds no more definitions in it than are counted. It names each operation without a
// name beside another, and each fragment that nothing uses.
func FuzzDefinitions(f *testing.F) {
	for _, text := range []string{"{a} {b}", `"a"""" {x} """ """ {y} {z}`, "\"a\"\"\n\"\"\" {x} {y}",
		"\"\"\"\\\"\"\"\"\"\" {x} {y}",
		`query($a: T = {b: "}{"}) {c} fragment F on T {d}`, "#\"\"\"\n{a} #{\r{b}",
		`"\u{41}\"" query {a} {b(c: "\uD83D\uDE00}{")}`,
		`"" "" {x} {y}`, "\ufeff{a} {b}", "\"\r\"\"\"\"\"{a}{b}"} {
		f.Add(text)
	}
	g := ofParts(f)
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 500 {
			return
		}
		n := definitions(text)
		defer func() { _ = recover() }() // of a text that it cannot read
		q, _ := g.question(text, func(error) {})
		found := 0
		for _, e := range g.schema.Exec(context.WithValue(t.Context(), asked{}, q), text, "", nil).Errors {
			if e.Rule == "LoneAnonymousOperationRule" || e.Rule == "NoUnusedFragmentsRule" {
				found++
			}
		}
		if n < found {
			t.Errorf("%q has %d definitions, and %d are counted", text, found, n)
		}
	})
}

// A visit is of a part, however little is asked of it, and colons make it count for more.
func TestVisitsAreCounted(t *testing.T) {
	h := hold(t, rack(t))
	visits := func(question string) int64 {
		q, _ := h.question(question, func(error) {})
		if a := h.schema.Exec(context.WithValue(t.Context(), asked{}, q), question, "", nil); len(a.Errors) > 0 {
			t.Fatal(a.Errors)
		}
		return maxVisits - q.left.Load()
	}
	for _, c := range []struct {
		name, question string
		want           int64
	}{
		{"none", `{__typename}`, 0},
		{"a name that is not there", `{enclosure(name: "x") {name}}`, 0},
		{"one", `{enclosure(name: "tray-1") {name kind ac}}`, 1},
		{"a list", `{enclosures {name}}`, 12},
		{"what each leads to", `{enclosures {place {name}}}`, 24},
		{"the same again", `{enclosures {place {name} again: place {name}}}`, 36},
		{"every cable", `{links {a}}`, 28},
		{"what is in each port", `{enclosure(name: "tray-1") {ports {link {a}}}}`, 1 + 6 + 6},
		{"what is left out of a list", `{enclosure(name: "tray-1") {links(network: "ib") {a}}}`, 1 + 6},
		{"a list of names", `{bus(name: "busbar") {unread}}`, 1 + 10},
		{"as many names as are free", `{enclosures {` + strings.Repeat("a:name ", 15) + `}}`, 12},
		{"one more", `{enclosures {` + strings.Repeat("a:name ", 16) + `}}`, 24},
		{"a name as long as is free", `{enclosures {` + strings.Repeat("a", 20+63) + `:name}}`, 12},
		{"a longer one", `{enclosures {` + strings.Repeat("a", 20+64) + `:name}}`, 24},
		{"one in other letters", `{enclosures {` + strings.Repeat("\u00e9", (20+64)/2) + `:name}}`, 24},
	} {
		if got := visits(c.question); got != c.want {
			t.Errorf("%s counts %d visits, want %d", c.name, got, c.want)
		}
	}
}

// The largest sites can be asked what the guide asks, and for every cable with both its ends.
func TestALargeSiteCanBeAsked(t *testing.T) {
	var parts, cables strings.Builder
	for i := range 100 {
		fmt.Fprintf(&parts, "  \"r%d-shelf-{1..2}\": {kind: shelf, at: hall, feeds: {from: [whip-%d]}}\n", i, i)
		fmt.Fprintf(&parts, "  \"r%d-host-{1..10}\": {kind: host, at: hall, feeds: {from: [bar-%d]}}\n", i, i)
		fmt.Fprintf(&cables, "  - {a: \"r%d-host-1/p{1..28}\", b: \"r%d-host-2/p{1..28}\"}\n", i, i)
	}
	text := "apiVersion: parliament/v0\nkind: Site\nplaces: {hall: {kind: hall}}\nnetworks: {ib: {technology: NDR}}\nkinds:\n" +
		"  shelf: {platform: shelf, delivers: {output.power: \"on\"}}\n" +
		"  host: {platform: host, ports: {\"p{1..28}\": 4}, network: {\"p{1..28}\": {of: ib}}}\n" +
		"feeds: {\"whip-{0..99}\": {at: hall}}\nbuses:\n" + func() (all string) {
		for i := range 100 {
			all += fmt.Sprintf("  bar-%d: {at: hall, from: [\"r%d-shelf-{1..2}\"], need: 1}\n", i, i)
		}
		return all
	}() + "enclosures:\n" + parts.String() + "links:\n" + cables.String()
	h := hold(t, ofText(t, text))
	if len(h.enclosures) != 1200 || len(h.site.Links) < 2800 {
		t.Fatalf("it has %d enclosures and %d cables", len(h.enclosures), len(h.site.Links))
	}
	h.ask(strings.ReplaceAll(story, "whip-1", "whip-7"))
	if all := h.ask(`{links {a b path up ends {name enclosure {name}}}}`)["links"].([]any); len(all) != len(h.site.Links) {
		t.Errorf("%d of %d cables are told", len(all), len(h.site.Links))
	}
}

// While one part is read no other is, so a question takes one processor at most for that, however many it could have.
func TestAQuestionIsWalkedByOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := hold(t, ofText(t, all))
		var q *question
		var meanwhile int64
		h.records = func() []fleet.Record {
			before := q.left.Load()
			synctest.Wait() // until nothing goes on but what waits for this
			meanwhile = before - q.left.Load()
			return nil
		}
		question := `{enclosure(name: "h-1") {bmcs {user}}` + func() (names string) {
			for i := range 300 {
				names += fmt.Sprintf(` n%d: place(name: "hall") {name}`, i)
			}
			return names
		}() + `}`
		q, _ = h.question(question, func(error) {})
		if a := h.schema.Exec(context.WithValue(t.Context(), asked{}, q), question, "", nil); len(a.Errors) > 0 {
			t.Fatal(a.Errors)
		}
		if meanwhile != 0 {
			t.Errorf("%d parts were visited while one was read", meanwhile)
		}
	})
}

func TestMistakes(t *testing.T) {
	h := hold(t, rack(t))
	var many string
	for i := range 30 {
		many += fmt.Sprintf(" x%d", i)
	}
	for _, c := range []struct {
		name, question, operation string
		variables                 map[string]any
		says                      string // "" for an answer
		told                      int
	}{
		{"no GraphQL", "{", "", nil, "syntax error", 1},
		{"nothing", "", "", nil, "", 1},
		{"a text with an escape that is none", `"\70000000"`, "", nil, "cannot be read", 1},
		{"no such field", "{enclosures {token}}", "", nil, `Cannot query field "token"`, 1},
		{"a change", `mutation {feed(name: "whip-1") {on}}`, "", nil, "no mutations are offered by the schema", 1},
		{"a subscription", `subscription {feeds {on}}`, "", nil, "no subscriptions are offered by the schema", 1},
		{"a name that is a number", `{feed(name: 1) {on}}`, "", nil, "String", 1},
		{"many mistakes", "{enclosures {" + many + "}}", "", nil, `Cannot query field "x0"`, 10},
		{"a variable that is not given", `query($n: String!) {feed(name: $n) {on}}`, "", nil, "n", 1},
		{"which of two", `query a {feeds {on}} query b {feeds {name}}`, "", nil, "more than one operation", 1},
		{"none of the two", `query a {feeds {on}} query b {feeds {name}}`, "c", nil, "no operation", 1},
	} {
		data, _, err := h.Ask(t.Context(), c.question, c.operation, c.variables)
		all := mistakes(err)
		if data != nil || len(all) != c.told || !strings.Contains(all[0].Message, c.says) {
			t.Errorf("%s: %s, %v %+v", c.name, data, err, all)
		}
	}
	_, _, err := h.Ask(t.Context(), "{\n  enclosures {token}}", "", nil)
	if all := mistakes(err); len(all) != 1 || !slices.Equal(all[0].Locations, []Location{{2, 15}}) {
		t.Errorf("a mistake is at %+v", all)
	}
	data, _, err := h.Ask(t.Context(), `query a($n: String!) {feed(name: $n) {on}} query b {feeds {name}}`, "a",
		map[string]any{"n": "whip-2"})
	if string(data) != `{"feed":{"on":true}}` || err != nil {
		t.Errorf("one of two with a variable: %s %v", data, err)
	}
}

func TestAFaultIsNoAnswer(t *testing.T) {
	h := hold(t, rack(t))
	h.records = func() []fleet.Record { panic("a fault") }
	data, _, err := h.Ask(t.Context(), "{enclosures {name bmcs {redfish}}}", "", nil)
	if data != nil || err == nil || !strings.Contains(err.Error(), "a fault") || mistakes(err) != nil {
		t.Errorf("%s %v", data, err)
	}
	ctx, end := context.WithCancel(t.Context())
	end()
	if data, _, err := h.Ask(ctx, "{enclosures {name}}", "", nil); data != nil || !errors.Is(err, context.Canceled) {
		t.Errorf("after the end: %s %v", data, err)
	}
}

func ofParts(t testing.TB) *Graph {
	s, err := site.Read(strings.NewReader(all))
	if err != nil {
		t.Fatal(err)
	}
	m := facts.New(s)
	return New(s, func() (*facts.Graph, uint64) { return m.Graph(), 1 }, func() []fleet.Record { return nil })
}

// Whatever is asked, there is an answer or an error, and an answer is JSON.
func FuzzAsk(f *testing.F) {
	for _, text := range []string{story, reads, around(2), around(5), "", "{", `"\70000000"`,
		`{enclosures {...F}} fragment F on Enclosure {in {...F}}`,
		`query a($n: String = "whip-1") {feed(name: $n) @include(if: true) {on}}`, `mutation {x}`, `{a: feeds {b: on c: on}}`,
		`"""text""" query {link(a: "tray-1/hca0") {why {cause}}}`} {
		f.Add(text)
	}
	g := ofParts(f)
	f.Fuzz(func(t *testing.T, text string) {
		data, _, err := g.Ask(t.Context(), text, "", map[string]any{"n": "whip"})
		if (data == nil) == (err == nil) || data != nil && !json.Valid(data) {
			t.Errorf("%q is answered with %s, %v", text, data, err)
		}
		if err != nil && mistakes(err) == nil && !errors.Is(err, ErrDeep) && !errors.Is(err, ErrMuch) {
			t.Errorf("%q: %v", text, err)
		}
	})
}
