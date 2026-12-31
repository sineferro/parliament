// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
)

const head = "apiVersion: parliament/v0\nkind: Scenario\n"

func steps(rows ...string) string { return head + "steps:\n  - " + strings.Join(rows, "\n  - ") + "\n" }

func TestRead(t *testing.T) {
	cases := []struct {
		name, row string
		want      action
	}{
		{"feed", `facts-feed: {feed: "whip-{1..2}", on: false, after: 5s, expect: {refused: past}}`, shared{
			act:   act{"facts", "feed"},
			names: []string{"whip-1", "whip-2"}, after: 5 * time.Second, refused: "past",
			bodies: []map[string]any{{"feed": "whip-1", "on": false}, {"feed": "whip-2", "on": false}}}},
		{"bus", `facts-bus: {bus: busbar, broken: true}`, one("bus", "busbar",
			map[string]any{"bus": "busbar", "broken": true})},
		{"loop", `facts-loop: {loop: coolant, state: lost}`, one("loop", "coolant", map[string]any{"loop": "coolant",
			"state": "lost"})},
		{"path", `facts-path: {path: c-1, out: true}`, one("path", "c-1", map[string]any{"path": "c-1", "out": true})},
		{"a cable's plug", `facts-link: {link: a/p0, to: b/p1, after: 5s, expect: {refused: conflict}}`, shared{
			act:   act{"facts", "link"},
			names: []string{"a/p0"}, after: 5 * time.Second, refused: "conflict",
			bodies: []map[string]any{{"link": "a/p0", "to": "b/p1"}}}},
		{"no loss", `facts-link: {link: "a/p{0..1}", loss: 0}`, shared{act: act{"facts", "link"}, names: []string{"a/p0", "a/p1"},
			bodies: []map[string]any{{"link": "a/p0", "loss": 0.}, {"link": "a/p1", "loss": 0.}}}},
		{"delay", `facts-link: {link: a/p0, delay: 5ms}`, one("link", "a/p0", map[string]any{"link": "a/p0",
			"delay": duration.Of(5 * time.Millisecond)})},
		{"leak", `facts-leak: {place: tray-1, size: small}`, one("leak", "tray-1",
			map[string]any{"place": "tray-1", "size": "small"})},
		{"enclosure", `facts-enclosure: {enclosure: sw-1, out: false}`,
			one("enclosure", "sw-1", map[string]any{"enclosure": "sw-1", "out": false})},
		{"a switch of a network", `networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..2}", on: true}`, shared{
			act: act{"networks", "fault"}, names: []string{"leaf-1", "leaf-2"}, bodies: []map[string]any{
				{"network": "lan", "kind": "switch-stop", "of": "leaf-1", "on": true},
				{"network": "lan", "kind": "switch-stop", "of": "leaf-2", "on": true}}}},
		{"a network's manager",
			`networks-fault: {network: ib, kind: manager-crash, on: false, after: 1s, expect: {refused: no-fault}}`,
			shared{act: act{"networks", "fault"}, names: []string{"ib"}, after: time.Second, refused: "no-fault",
				bodies: []map[string]any{{"network": "ib", "kind": "manager-crash", "on": false}}}},
		{"operator", `operator: {enclosure: "t-{1..1,3..4}", act: x, body: {n: 1}, expect: {refused: invalid}}`, operator{
			[]string{"t-1", "t-3", "t-4"}, "x", raw(`{"n":1}`), "invalid"}},
		{"request",
			`request: {enclosure: a, method: POST, path: "/x?y", body: {b: [1]}, expect: {status: 204, at: {/n: 2, /z: null}}}`,
			request{[]string{"a"}, "POST", "/x?y", raw(`{"b":[1]}`), 204, map[string]any{"/n": 2.0, "/z": nil}}},
		{"wait for the status", `wait: {limit: 1m, status: {"/e/t-{1..2}/ac": true}}`,
			wait{time.Minute, statusHas{"/e/t-1/ac": true, "/e/t-2/ac": true}}},
		{"wait for links", `wait: {limit: 1m, links: {"t-{1..2}/nv0": up, s/p: down}}`,
			wait{time.Minute, linksAre{"t-1/nv0": true, "t-2/nv0": true, "s/p": false}}},
		{"wait for a machine", `wait: {limit: 1m, machine: {enclosure: a, keys: {w: 0}}}`,
			wait{time.Minute, machineHas{[]string{"a"}, map[string]string{"w": "0"}}}},
		{"wait for a GET", `wait: {limit: 1m, request: {enclosure: a, path: /x}}`,
			wait{time.Minute, request{enclosures: []string{"a"}, method: "GET", path: "/x", at: map[string]any{}}}},
		{"pause", `clock-scale: {scale: 0}`, setScale(0)},
		{"no answer", `no-answer: {enclosure: "a-{1,3..4}"}`, noAnswer{"a-1", "a-3", "a-4"}},
		{"order",
			`changes: {since: first, limit: 2s, order: [{kind: lost, enclosure: "a-{1..2}"}, ` +
				`{kind: fact, key: "l/{1..1}", value: x}]}`,
			occurred{since: "first", limit: 2 * time.Second, groups: [][]happening{
				{{kind: "lost", enclosure: "a-1"}, {kind: "lost", enclosure: "a-2"}}, {{kind: "fact", key: "l/1", value: "x"}}}}},
		{"together", `changes: {since: first, together: [{kind: lost, enclosure: "a-{1..2}"}], tolerance: 5ms}`,
			occurred{since: "first", tolerance: 5 * time.Millisecond, groups: [][]happening{
				{{kind: "lost", enclosure: "a-1"}, {kind: "lost", enclosure: "a-2"}}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, err := Read(strings.NewReader(steps("{name: first, clock-scale: {scale: 1}}", c.row)))
			if err != nil {
				t.Fatal(err)
			}
			want := &Scenario{valid: true, steps: []step{{"first", setScale(1)}, {"", c.want}}}
			if !reflect.DeepEqual(s, want) {
				t.Errorf("read %+v\nwant %+v", s, want)
			}
		})
	}
}

func raw(text string) json.RawMessage { return json.RawMessage(text) }

func one(fact, name string, body map[string]any) shared {
	return shared{act: act{"facts", fact}, names: []string{name}, bodies: []map[string]any{body}}
}

func TestReadRefuses(t *testing.T) {
	const ok = "{name: first, clock-scale: {scale: 1}}"
	cases := []struct {
		name, text string
		rule       error
		where      string
	}{
		{"another version", "apiVersion: v1\nkind: Scenario\nsteps: [{clock-scale: {scale: 1}}]", ErrForm, "apiVersion"},
		{"another kind", "apiVersion: parliament/v0\nkind: Site\nsteps: [{clock-scale: {scale: 1}}]", ErrForm, "kind"},
		{"no steps", head + "steps: []", ErrForm, "steps"},
		{"a second document", steps(ok) + "---\n", ErrForm, "more than one document"},
		{"too large", steps(ok) + strings.Repeat("#", MaxBytes), ErrForm, "is too long"},
		{"an unknown member", steps("facts-feed: {feed: a, on: true, off: true}"), ErrForm, "off"},
		{"no kind", steps(ok, "name: x"), ErrForm, "steps[1]"},
		{"two kinds", steps("{clock-scale: {scale: 1}, facts-bus: {bus: b, broken: true}}"), ErrForm, "steps[0]"},
		{"a name twice", steps(ok, ok), ErrName, "steps[1].name"},
		{"a sentence for a name", steps("{name: a b, clock-scale: {scale: 1}}"), ErrName, "steps[0].name"},
		{"no name in an act", steps("facts-feed: {on: true}"), ErrForm, "steps[0].facts-feed.feed"},
		{"no state in an act", steps("facts-feed: {feed: a}"), ErrForm, "steps[0].facts-feed.on"},
		{"no kind of a fault", steps("networks-fault: {network: lan, on: true}"), ErrForm, "steps[0].networks-fault.kind"},
		{"no network", steps("networks-fault: {kind: api-down, on: true}"), ErrName, "steps[0].networks-fault.network"},
		{"no state of a fault", steps("networks-fault: {network: lan, kind: api-down}"), ErrForm, "steps[0].networks-fault.on"},
		{"no size", steps("facts-leak: {place: a}"), ErrForm, "steps[0].facts-leak.size"},
		{"nothing of a link", steps("facts-link: {link: a/b}"), ErrForm, "steps[0].facts-link"},
		{"two things of a link", steps("facts-link: {link: a/b, loss: 0, delay: 0s}"), ErrForm, "steps[0].facts-link"},
		{"several plugs for a port", steps(`facts-link: {link: "a/{1..2}", to: b/1}`), ErrForm, "steps[0].facts-link.to"},
		{"a loss of more than all", steps("facts-link: {link: a/b, loss: 1.1}"), ErrForm, "steps[0].facts-link.loss"},
		{"a loss that is no number", steps("facts-link: {link: a/b, loss: .nan}"), ErrForm,
			"/steps/0/facts-link/loss: .nan, expected decimal digits"},
		{"a delay before now", steps("facts-link: {link: a/b, delay: -1s}"), ErrForm, "steps[0].facts-link.delay"},
		{"an act before now", steps("facts-feed: {feed: a, on: true, after: -1s}"), ErrForm, "steps[0].facts-feed.after"},
		{"a refusal without its reason", steps("facts-feed: {feed: a, on: true, expect: {}}"), ErrForm,
			"steps[0].facts-feed.expect.refused"},
		{"a node's refusal without its reason", steps("operator: {enclosure: a, act: b, expect: {}}"), ErrForm,
			"steps[0].operator.expect.refused"},
		{"half a range", steps(`no-answer: {enclosure: "a-{1..2"}`), ErrForm, "steps[0].no-answer.enclosure"},
		{"a range backwards", steps(`no-answer: {enclosure: "a-{2..1}"}`), ErrForm, "steps[0].no-answer.enclosure"},
		{"a range too long", steps(`no-answer: {enclosure: "a-{0..4096}"}`), ErrForm, "more than 4096"},
		{"a number that repeats", steps(`no-answer: {enclosure: "a-{2,1..3}"}`), ErrName, "2 twice"},
		{"a range that repeats", steps(`no-answer: {enclosure: "a-{1..2,2..3}"}`), ErrName, "2 twice"},
		{"no act", steps("operator: {enclosure: a}"), ErrForm, "steps[0].operator.act"},
		{"an act that is a path", steps("operator: {enclosure: a, act: ../facts/feed}"), ErrForm, "steps[0].operator.act"},
		{"a body with no JSON form", steps("operator: {enclosure: a, act: b, body: {c: .nan}}"), ErrForm,
			"steps[0].operator.body"},
		{"no method", steps("request: {enclosure: a, method: get it, path: /}"), ErrForm, "steps[0].request.method"},
		{"no path", steps("request: {enclosure: a, path: x}"), ErrForm, "steps[0].request.path"},
		{"no status", steps("request: {enclosure: a, path: /, expect: {status: 99}}"), ErrForm, "steps[0].request.expect.status"},
		{"no pointer", steps("request: {enclosure: a, path: /, expect: {at: {x: 1}}}"), ErrForm, "steps[0].request.expect.at"},
		{"a list to compare with", steps("request: {enclosure: a, path: /, expect: {at: {/x: [1]}}}"), ErrForm, "expect.at./x"},
		{"a wait with no limit", steps("wait: {links: {a/b: up}}"), ErrForm, "steps[0].wait.limit"},
		{"a wait for two things", steps("wait: {limit: 1s, links: {a/b: up}, status: {/a: 1}}"), ErrForm, "steps[0].wait"},
		{"a wait for nothing", steps("wait: {limit: 1s, status: {}}"), ErrForm, "steps[0].wait.status"},
		{"a wait that writes", steps("wait: {limit: 1s, request: {enclosure: a, method: POST, path: /}}"), ErrForm,
			"wait.request"},
		{"a link neither up nor down", steps("wait: {limit: 1s, links: {a/b: on}}"), ErrForm, "steps[0].wait.links.a/b"},
		{"a link twice", steps(`wait: {limit: 1s, links: {a/1: up, "a/{1..2}": down}}`), ErrName, "steps[0].wait.links"},
		{"a pointer twice", steps(`wait: {limit: 1s, status: {/1: 1, "/{1..2}": 2}}`), ErrName, "steps[0].wait.status"},
		{"no keys", steps("wait: {limit: 1s, machine: {enclosure: a}}"), ErrForm, "steps[0].wait.machine.keys"},
		{"a key with no text", steps("wait: {limit: 1s, machine: {enclosure: a, keys: {b: }}}"), ErrForm,
			"/steps/0/wait/machine/keys/b: nothing"},
		{"a scale below any", steps("clock-scale: {scale: 0.0001}"), ErrForm, "steps[0].clock-scale.scale"},
		{"a scale above any", steps("clock-scale: {scale: 61}"), ErrForm, "steps[0].clock-scale.scale"},
		{"events since a step below", steps("changes: {since: x, order: [{kind: fact}, {kind: network}]}",
			"{name: x, clock-scale: {scale: 1}}"),
			ErrName,
			"steps[0].changes.since"},
		{"a snapshot of no name", steps(`snapshot: ""`), ErrName, "steps[0].snapshot"},
		{"a path for a snapshot", steps("snapshot: ../up"), ErrName, "steps[0].snapshot"},
		{"a snapshot twice", steps("snapshot: up", "restore: up", "snapshot: up"), ErrName, "steps[2].snapshot"},
		{"a restore before its snapshot", steps("restore: up", "snapshot: up"), ErrName, "steps[0].restore"},
		{"a restore of a step's name", steps(ok, "restore: first"), ErrName, "steps[1].restore"},
		{"events since a step before a restore", steps(ok, "snapshot: up", "restore: up",
			"changes: {since: first, order: [{kind: fact}, {kind: network}]}"), ErrForm, "steps[3].changes.since"},
		{"a name of before a restore twice", steps(ok, "snapshot: up", "restore: up", ok), ErrName, "steps[3].name"},
		{"neither order nor together", steps(ok, "changes: {since: first}"), ErrForm, "steps[1].changes"},
		{"together with no tolerance", steps(ok, "changes: {since: first, together: [{kind: fact}, {kind: network}]}"), ErrForm,
			"steps[1].changes.tolerance"},
		{"an order with a tolerance", steps(ok, "changes: {since: first, order: [{kind: fact}, {kind: network}], tolerance: 1s}"),
			ErrForm,
			"steps[1].changes.tolerance"},
		{"an order with a tolerance below 0",
			steps(ok, "changes: {since: first, order: [{kind: fact}, {kind: lost}], tolerance: -1s}"), ErrForm,
			"steps[1].changes.tolerance"},
		{"the order of one row", steps(ok, `changes: {since: first, order: [{kind: lost, enclosure: "a-{1..2}"}]}`), ErrForm,
			"steps[1].changes.order"},
		{"one event together", steps(ok, "changes: {since: first, together: [{kind: network}], tolerance: 1s}"), ErrForm,
			"steps[1].changes.together"},
		{"an unknown kind of event", steps(ok, "changes: {since: first, order: [{kind: fact}, {kind: boom}]}"), ErrForm,
			"steps[1].changes.order[1].kind"},
		{"an event of a node without its enclosure", steps(ok,
			"changes: {since: first, order: [{kind: fact}, {kind: change, key: host.power}]}"), ErrForm,
			"steps[1].changes.order[1].enclosure: not as a scenario file is written: change is always of an enclosure"},
		{"an event of the site with an enclosure", steps(ok,
			"changes: {since: first, order: [{kind: fact}, {kind: network, enclosure: a}]}"), ErrForm,
			"steps[1].changes.order[1].enclosure: not as a scenario file is written: network is of the whole site"},
		{"an event of before any step", steps(ok, "changes: {since: first, order: [{kind: fact}, {kind: resumed}]}"), ErrForm,
			"steps[1].changes.order[1].kind: not as a scenario file is written: resumed comes before every step"},
		{"two ranges in an event", steps(ok,
			`changes: {since: first, order: [{kind: fact}, {kind: fact, enclosure: "{1..2}", key: "{1..2}"}]}`),
			ErrForm, "steps[1].changes.order[1]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(c.text))
			if !errors.Is(err, c.rule) || !strings.Contains(err.Error(), c.where) {
				t.Errorf("got %v, want %v at %s", err, c.rule, c.where)
			}
		})
	}
}

// Every kind of event is one that a row can name, or is refused for a reason of its own.
func TestReadTakesTheKindsOfEvents(t *testing.T) {
	early := []string{events.Resumed, events.CutShort, events.HalfRestored, events.Dropped}
	for kind := range events.Kinds {
		read := func(more string) error {
			_, err := Read(strings.NewReader(steps("{name: first, clock-scale: {scale: 1}}",
				"changes: {since: first, order: [{kind: fact}, {kind: "+kind+more+"}]}")))
			return err
		}
		site, enclosure := read("") == nil, read(", enclosure: a") == nil
		switch {
		case slices.Contains(early, kind) && !site && !enclosure:
		case kind == events.Fact && site && enclosure:
		case site != enclosure && !slices.Contains(early, kind) && kind != events.Fact:
		default:
			t.Errorf("%s is taken without an enclosure: %v, and with one: %v", kind, site, enclosure)
		}
	}
}

func FuzzRead(f *testing.F) {
	for _, name := range []string{"cold-start", "wrong-order"} {
		text, err := os.ReadFile("testdata/" + name + ".yaml")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(text)
	}
	f.Add([]byte(steps("{name: a, clock-scale: {scale: 0}}", "facts-leak: {place: x, size: small}",
		"facts-bus: {bus: b, broken: true}")))
	f.Add([]byte(steps(`no-answer: {enclosure: "a-{1,3..5}"}`)))
	f.Add([]byte(steps("facts-loop: {loop: a, state: lost}", "facts-path: {path: p, out: true}",
		"facts-enclosure: {enclosure: x, out: true}")))
	f.Add([]byte(steps("snapshot: up", "{name: back, restore: up}",
		"changes: {since: back, order: [{kind: fact}, {kind: network}]}")))
	f.Add([]byte(steps("facts-link: {link: a/b, to: c/d}", `facts-link: {link: "a/{1..2}", loss: 0.5}`,
		"facts-link: {link: a/b, delay: 5ms}")))
	f.Add([]byte(steps("snapshot: ../up", "restore: down")))
	f.Fuzz(func(t *testing.T, text []byte) {
		s, err := Read(strings.NewReader(string(text)))
		if err != nil {
			if !errors.Is(err, ErrForm) && !errors.Is(err, ErrName) {
				t.Fatalf("no rule in %v", err)
			}
			return
		}
		if len(s.steps) == 0 {
			t.Error("a scenario of no steps")
		}
		for i, st := range s.steps {
			if v := reflect.ValueOf(st.action); !v.IsValid() || v.Kind() == reflect.Slice && v.Len() == 0 {
				t.Errorf("step %d does nothing", i)
			}
		}
	})
}

func keysOf(t reflect.Type) []string {
	for t.Kind() == reflect.Map || t.Kind() == reflect.Slice || t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var keys []string
	if t.Kind() != reflect.Struct {
		return nil
	}
	for f := range t.Fields() {
		if key := f.Tag.Get("yaml"); key != ",inline" {
			keys = append(keys, key)
		} else {
			keys = append(keys, keysOf(f.Type)...)
		}
	}
	return keys
}

// TestDocHasTheReadersKeys holds each section of the document to the reader's type for it.
func TestDocHasTheReadersKeys(t *testing.T) {
	doc, err := os.ReadFile("../docs/guides/scenarios.md")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"file": keysOf(reflect.TypeFor[file]()), "step": keysOf(reflect.TypeFor[fileStep]()),
		"expect":  append(keysOf(reflect.TypeFor[fileExpect]()), keysOf(reflect.TypeFor[fileRefusal]())...),
		"machine": keysOf(reflect.TypeFor[fileMachine]()),
		"event":   keysOf(reflect.TypeFor[fileEvent]())}
	for f := range reflect.TypeFor[fileStep]().Fields() {
		if keys := keysOf(f.Type); keys != nil {
			want[f.Tag.Get("yaml")] = keys
		}
	}
	heading, row := regexp.MustCompile("^##+ `(.+)`$"), regexp.MustCompile("^\\| `([^`]+)` \\|")
	got, section := map[string][]string{}, ""
	for line := range strings.Lines(string(doc)) {
		line = strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(line, "#") {
			section = ""
		}
		if m := heading.FindStringSubmatch(line); m != nil {
			section = m[1]
		}
		if m := row.FindStringSubmatch(line); m != nil && section != "" {
			got[section] = append(got[section], m[1])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if !slices.Equal(slices.Sorted(slices.Values(got[name])), slices.Sorted(slices.Values(want[name]))) {
			t.Errorf("%s: the document has %q\nthe reader has %q", name, got[name], want[name])
		}
	}
}
