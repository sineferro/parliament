// SPDX-License-Identifier: BSD-3-Clause

// Package scenario runs a flow over a site, written as data: steps in order, and what must hold after each.
package scenario

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/site"
)

// What a scenario file may hold at most.
const (
	MaxBytes = 1 << 20
	MaxSteps = 1000
	MaxRange = 4096
)

// The rules that a refused file breaks. The error says where, too.
var (
	ErrForm = errors.New("not as a scenario file is written")
	ErrName = errors.New("a name that is malformed, missing or taken")
)

const (
	apiVersion   = "parliament/v0"
	scenarioKind = "Scenario"
)

type file struct {
	APIVersion string     `yaml:"apiVersion"`
	Kind       string     `yaml:"kind"`
	Valid      *bool      `yaml:"valid"`
	Steps      []fileStep `yaml:"steps"`
}

type fileStep struct {
	Name      string         `yaml:"name"`
	Feed      *fileFeed      `yaml:"facts-feed"`
	Bus       *fileBus       `yaml:"facts-bus"`
	Loop      *fileLoop      `yaml:"facts-loop"`
	Path      *filePath      `yaml:"facts-path"`
	Link      *fileLink      `yaml:"facts-link"`
	Leak      *fileLeak      `yaml:"facts-leak"`
	Enclosure *fileEnclosure `yaml:"facts-enclosure"`
	Operator  *fileOperator  `yaml:"operator"`
	Network   *fileNetwork   `yaml:"networks-fault"`
	Request   *fileRequest   `yaml:"request"`
	Wait      *fileWait      `yaml:"wait"`
	Scale     *fileScale     `yaml:"clock-scale"`
	NoAnswer  *fileNoAnswer  `yaml:"no-answer"`
	Changes   *fileChanges   `yaml:"changes"`
	Snapshot  *string        `yaml:"snapshot"`
	Restore   *string        `yaml:"restore"`
}

type fileFeed struct {
	Feed     string `yaml:"feed"`
	On       *bool  `yaml:"on"`
	fileWhen `yaml:",inline"`
}

type fileBus struct {
	Bus      string `yaml:"bus"`
	Broken   *bool  `yaml:"broken"`
	fileWhen `yaml:",inline"`
}

type fileLoop struct {
	Loop     string `yaml:"loop"`
	State    string `yaml:"state"`
	fileWhen `yaml:",inline"`
}

type filePath struct {
	Path     string `yaml:"path"`
	Out      *bool  `yaml:"out"`
	fileWhen `yaml:",inline"`
}

type fileLink struct {
	Link     string         `yaml:"link"`
	To       string         `yaml:"to"`
	Loss     *float64       `yaml:"loss"`
	Delay    *time.Duration `yaml:"delay"`
	fileWhen `yaml:",inline"`
}

type fileLeak struct {
	Place    string `yaml:"place"`
	Size     string `yaml:"size"`
	fileWhen `yaml:",inline"`
}

type fileEnclosure struct {
	Enclosure string `yaml:"enclosure"`
	Out       *bool  `yaml:"out"`
	fileWhen  `yaml:",inline"`
}

type fileNetwork struct {
	Network  string `yaml:"network"`
	Kind     string `yaml:"kind"`
	Of       string `yaml:"of"`
	On       *bool  `yaml:"on"`
	fileWhen `yaml:",inline"`
}

type fileWhen struct {
	After  time.Duration `yaml:"after"`
	Expect *fileRefusal  `yaml:"expect"`
}

type fileRefusal struct {
	Refused string `yaml:"refused"`
}

type fileOperator struct {
	Enclosure string         `yaml:"enclosure"`
	Act       string         `yaml:"act"`
	Body      map[string]any `yaml:"body"`
	Expect    *fileRefusal   `yaml:"expect"`
}

type fileRequest struct {
	Enclosure string         `yaml:"enclosure"`
	Method    string         `yaml:"method"`
	Path      string         `yaml:"path"`
	Body      map[string]any `yaml:"body"`
	Expect    fileExpect     `yaml:"expect"`
}

type fileExpect struct {
	Status *int           `yaml:"status"`
	At     map[string]any `yaml:"at"`
}

type fileWait struct {
	Limit   time.Duration     `yaml:"limit"`
	Status  map[string]any    `yaml:"status"`
	Links   map[string]string `yaml:"links"`
	Machine *fileMachine      `yaml:"machine"`
	Request *fileRequest      `yaml:"request"`
}

type fileMachine struct {
	Enclosure string            `yaml:"enclosure"`
	Keys      map[string]string `yaml:"keys"`
}

type fileNoAnswer struct {
	Enclosure string `yaml:"enclosure"`
}

type fileScale struct {
	Scale *float64 `yaml:"scale"`
}

type fileChanges struct {
	Since     string        `yaml:"since"`
	Limit     time.Duration `yaml:"limit"`
	Order     []fileEvent   `yaml:"order"`
	Together  []fileEvent   `yaml:"together"`
	Tolerance time.Duration `yaml:"tolerance"`
}

type fileEvent struct {
	Kind      string `yaml:"kind"`
	Enclosure string `yaml:"enclosure"`
	Key       string `yaml:"key"`
	Value     string `yaml:"value"`
}

// Scenario is a file read, its ranges expanded and its form checked. Whether a site has what it names is for Run to say.
type Scenario struct {
	valid bool // what the run is to be at its end
	steps []step
}

type step struct {
	name   string
	action action
}

// Read reads a scenario file. What the file breaks is ErrForm or ErrName; any other error is r's.
func Read(r io.Reader) (*Scenario, error) {
	var f file
	if err := yamlfile.Read(r, MaxBytes, yamlfile.Head{Version: apiVersion, Kind: scenarioKind}, ErrForm, &f); err != nil {
		return nil, err
	}
	return f.scenario()
}

// broken says where the file breaks a rule, and what is wrong there.
func broken(where string, rule error, format string, args ...any) error {
	return fmt.Errorf("%s: %w: %s", where, rule, fmt.Sprintf(format, args...))
}

func (f *file) scenario() (*Scenario, error) {
	if n := len(f.Steps); n < 1 || n > MaxSteps {
		return nil, broken("steps", ErrForm, "%d steps, not 1 to %d", n, MaxSteps)
	}
	s := &Scenario{valid: f.Valid == nil || *f.Valid}
	before := above{steps: map[string]bool{}, snapshots: map[string]bool{}}
	for i, row := range f.Steps {
		where := fmt.Sprintf("steps[%d]", i)
		a, err := row.action(where, before)
		if err != nil {
			return nil, err
		}
		if row.Name != "" {
			if !site.IsName(row.Name) {
				return nil, broken(where+".name", ErrName, "%q is not lower-case letters, digits and inner hyphens", row.Name)
			}
			if _, ok := before.steps[row.Name]; ok {
				return nil, broken(where+".name", ErrName, "%q is there twice", row.Name)
			}
			before.steps[row.Name] = true
		}
		s.steps = append(s.steps, step{row.Name, a})
	}
	return s, nil
}

// above is the names that the steps above one gave: their own, each with whether no restore came after it, and the snapshots'.
type above struct{ steps, snapshots map[string]bool }

func (b above) take(where, name string) (action, error) {
	if !site.IsName(name) {
		return nil, broken(where, ErrName, "%q is not lower-case letters, digits and inner hyphens", name)
	}
	if b.snapshots[name] {
		return nil, broken(where, ErrName, "%q is taken twice", name)
	}
	b.snapshots[name] = true
	return take(name), nil
}

func (b above) restore(where, name string) (action, error) {
	if !b.snapshots[name] {
		return nil, broken(where, ErrName, "%q is no snapshot of a step above", name)
	}
	for step := range b.steps {
		b.steps[step] = false
	}
	return restore(name), nil
}

// action is the one thing that a step does.
func (s *fileStep) action(where string, before above) (action, error) {
	var found []func() (action, error)
	add := func(is bool, read func() (action, error)) {
		if is {
			found = append(found, read)
		}
	}
	add(s.Feed != nil, func() (action, error) {
		return s.Feed.shared(where, act{"facts", "feed"}, "feed", s.Feed.Feed, "on", flag(s.Feed.On))
	})
	add(s.Bus != nil, func() (action, error) {
		return s.Bus.shared(where, act{"facts", "bus"}, "bus", s.Bus.Bus, "broken", flag(s.Bus.Broken))
	})
	add(s.Loop != nil, func() (action, error) {
		return s.Loop.shared(where, act{"facts", "loop"}, "loop", s.Loop.Loop, "state", word(s.Loop.State))
	})
	add(s.Path != nil, func() (action, error) {
		return s.Path.shared(where, act{"facts", "path"}, "path", s.Path.Path, "out", flag(s.Path.Out))
	})
	add(s.Link != nil, func() (action, error) { return s.Link.action(where) })
	add(s.Leak != nil, func() (action, error) {
		return s.Leak.shared(where, act{"facts", "leak"}, "place", s.Leak.Place, "size", word(s.Leak.Size))
	})
	add(s.Enclosure != nil, func() (action, error) {
		return s.Enclosure.shared(where, act{"facts", "enclosure"}, "enclosure", s.Enclosure.Enclosure, "out",
			flag(s.Enclosure.Out))
	})
	add(s.Network != nil, func() (action, error) { return s.Network.action(where) })
	add(s.Operator != nil, func() (action, error) { return s.Operator.action(where + ".operator") })
	add(s.Request != nil, func() (action, error) { return s.Request.action(where + ".request") })
	add(s.Wait != nil, func() (action, error) { return s.Wait.action(where + ".wait") })
	add(s.Scale != nil, func() (action, error) { return s.Scale.action(where + ".clock-scale") })
	add(s.NoAnswer != nil, func() (action, error) {
		names, err := expand(where+".no-answer.enclosure", s.NoAnswer.Enclosure)
		return noAnswer(names), err
	})
	add(s.Changes != nil, func() (action, error) { return s.Changes.action(where+".changes", before.steps) })
	add(s.Snapshot != nil, func() (action, error) { return before.take(where+".snapshot", *s.Snapshot) })
	add(s.Restore != nil, func() (action, error) { return before.restore(where+".restore", *s.Restore) })
	if len(found) != 1 {
		return nil, broken(where, ErrForm, "%d kinds of step, not 1", len(found))
	}
	return found[0]()
}

// flag and word give nil for a member that the file does not have.
func flag(b *bool) any {
	if b == nil {
		return nil
	}
	return *b
}

func word(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// shared is the acts of a step on shared facts. Its name and the members of its body are those of the API.
func (w fileWhen) shared(step string, does act, member, text, state string, value any) (action, error) {
	where := step + "." + does.name()
	names, err := expand(where+"."+member, text)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, broken(where+"."+state, ErrForm, "it is missing")
	}
	if w.After < 0 {
		return nil, broken(where+".after", ErrForm, "%v is before now", w.After)
	}
	refused, err := w.Expect.reason(where)
	if err != nil {
		return nil, err
	}
	a := shared{act: does, after: w.After, refused: refused}
	for _, name := range names {
		a.names = append(a.names, name)
		a.bodies = append(a.bodies, map[string]any{member: name, state: value})
	}
	return a, nil
}

func (l *fileLink) action(step string) (action, error) {
	does := act{"facts", "link"}
	where := step + "." + does.name()
	var member string
	var value any
	n := 0
	if l.To != "" {
		member, value, n = "to", l.To, n+1
	}
	if l.Loss != nil {
		member, value, n = "loss", *l.Loss, n+1
	}
	if l.Delay != nil {
		member, value, n = "delay", duration.Of(*l.Delay), n+1
	}
	if n != 1 {
		return nil, broken(where, ErrForm, "it has %d of to, loss and delay, not 1", n)
	}
	if l.Loss != nil && !(*l.Loss >= 0 && *l.Loss <= 1) {
		return nil, broken(where+".loss", ErrForm, "%v is not within 0 to 1", *l.Loss)
	}
	if l.Delay != nil && *l.Delay < 0 {
		return nil, broken(where+".delay", ErrForm, "%v is before now", *l.Delay)
	}
	if member == "to" && strings.ContainsAny(l.Link, "{}") {
		return nil, broken(where+".to", ErrForm, "several plugs do not go into one port")
	}
	return l.shared(step, does, "link", l.Link, member, value)
}

// action has a range in what the fault is of, and one network.
func (n *fileNetwork) action(step string) (action, error) {
	where := step + "." + networksFault.name()
	if n.Kind == "" {
		return nil, broken(where+".kind", ErrForm, "it is missing")
	}
	if !site.IsName(n.Network) {
		return nil, broken(where+".network", ErrName, "%q is not lower-case letters, digits and inner hyphens", n.Network)
	}
	member, text := "of", n.Of
	if text == "" {
		member, text = "network", n.Network
	}
	does, err := n.shared(step, networksFault, member, text, "on", flag(n.On))
	if err != nil {
		return nil, err
	}
	for _, body := range does.(shared).bodies {
		body["network"], body["kind"] = n.Network, n.Kind
	}
	return does, nil
}

func (s *fileScale) action(where string) (action, error) {
	if s.Scale == nil {
		return nil, broken(where+".scale", ErrForm, "it is missing")
	}
	if r := *s.Scale; r != 0 && !(r >= site.MinScale && r <= site.MaxScale) {
		return nil, broken(where+".scale", ErrForm, "%v is neither 0 nor within %v to %v", r, site.MinScale, site.MaxScale)
	}
	return setScale(*s.Scale), nil
}

func (r *fileRefusal) reason(where string) (string, error) {
	if r == nil {
		return "", nil
	}
	if !site.IsName(r.Refused) {
		return "", broken(where+".expect.refused", ErrForm, "%q is not a reason", r.Refused)
	}
	return r.Refused, nil
}

func (o *fileOperator) action(where string) (action, error) {
	names, err := expand(where+".enclosure", o.Enclosure)
	if err != nil {
		return nil, err
	}
	if !site.IsName(o.Act) {
		return nil, broken(where+".act", ErrForm, "%q is not the name of an act", o.Act)
	}
	body, err := bodyOf(where, o.Body)
	if err != nil {
		return nil, err
	}
	refused, err := o.Expect.reason(where)
	return operator{names, o.Act, body, refused}, err
}

func bodyOf(where string, members map[string]any) (json.RawMessage, error) {
	if members == nil {
		return nil, nil
	}
	body, err := json.Marshal(members)
	if err != nil {
		return nil, broken(where+".body", ErrForm, "it has no JSON form")
	}
	return body, nil
}

func (q *fileRequest) action(where string) (action, error) {
	names, err := expand(where+".enclosure", q.Enclosure)
	if err != nil {
		return nil, err
	}
	a := request{enclosures: names, method: q.Method, path: q.Path}
	if a.method == "" {
		a.method = http.MethodGet
	}
	if !methodForm.MatchString(a.method) {
		return nil, broken(where+".method", ErrForm, "%q is not a method", a.method)
	}
	if _, err := url.ParseRequestURI("https://bmc" + q.Path); err != nil || !strings.HasPrefix(q.Path, "/") {
		return nil, broken(where+".path", ErrForm, "%q is not a path", q.Path)
	}
	if a.body, err = bodyOf(where, q.Body); err != nil {
		return nil, err
	}
	if q.Expect.Status != nil {
		if a.status = *q.Expect.Status; a.status < 200 || a.status > 599 {
			return nil, broken(where+".expect.status", ErrForm, "%d is not a status", a.status)
		}
	}
	a.at, err = tests(where+".expect.at", q.Expect.At, false)
	return a, err
}

func (w *fileWait) action(where string) (action, error) {
	if w.Limit <= 0 {
		return nil, broken(where+".limit", ErrForm, "%v is no time to wait", w.Limit)
	}
	var looks []action
	if w.Status != nil {
		at, err := tests(where+".status", w.Status, true)
		if err != nil {
			return nil, err
		}
		looks = append(looks, statusHas(at))
	}
	if w.Links != nil {
		links, err := linkTests(where+".links", w.Links)
		if err != nil {
			return nil, err
		}
		looks = append(looks, links)
	}
	if w.Machine != nil {
		m, err := w.Machine.action(where + ".machine")
		if err != nil {
			return nil, err
		}
		looks = append(looks, m)
	}
	if w.Request != nil {
		if m := w.Request.Method; m != "" && m != http.MethodGet || w.Request.Body != nil {
			return nil, broken(where+".request", ErrForm, "a wait only reads")
		}
		q, err := w.Request.action(where + ".request")
		if err != nil {
			return nil, err
		}
		looks = append(looks, q)
	}
	if len(looks) != 1 {
		return nil, broken(where, ErrForm, "%d things to look at, not 1", len(looks))
	}
	return wait{w.Limit, looks[0]}, nil
}

func (m *fileMachine) action(where string) (action, error) {
	names, err := expand(where+".enclosure", m.Enclosure)
	if err != nil {
		return nil, err
	}
	if len(m.Keys) == 0 {
		return nil, broken(where+".keys", ErrForm, "there are none")
	}
	for key, text := range m.Keys {
		if key == "" || text == "" {
			return nil, broken(where+".keys", ErrForm, "%q: %q is not a machine key and its text", key, text)
		}
	}
	return machineHas{names, m.Keys}, nil
}

func linkTests(where string, texts map[string]string) (linksAre, error) {
	links := linksAre{}
	for _, text := range slices.Sorted(maps.Keys(texts)) {
		state := texts[text]
		if state != "up" && state != "down" {
			return nil, broken(where+"."+text, ErrForm, "%q is neither up nor down", state)
		}
		names, err := expand(where, text)
		if err != nil {
			return nil, err
		}
		for _, name := range names {
			if _, ok := links[name]; ok {
				return nil, broken(where, ErrName, "%q is there twice", name)
			}
			links[name] = state == "up"
		}
	}
	if len(links) == 0 {
		return nil, broken(where, ErrForm, "there are none")
	}
	return links, nil
}

// tests is the values wanted at JSON pointers, numbers as JSON has them. A pointer may hold a range only where ranges is set.
func tests(where string, wanted map[string]any, ranges bool) (map[string]any, error) {
	at := map[string]any{}
	for _, text := range slices.Sorted(maps.Keys(wanted)) {
		if !strings.HasPrefix(text, "/") {
			return nil, broken(where, ErrForm, "%q is not a JSON pointer", text)
		}
		value := wanted[text]
		switch v := value.(type) {
		case nil, bool, string, float64:
		case int:
			value = float64(v)
		default:
			return nil, broken(where+"."+text, ErrForm, "it is not a text, a number, a truth value or null")
		}
		pointers := []string{text}
		if ranges {
			var err error
			if pointers, err = expand(where, text); err != nil {
				return nil, err
			}
		}
		for _, p := range pointers {
			if _, ok := at[p]; ok {
				return nil, broken(where, ErrName, "%q is there twice", p)
			}
			at[p] = value
		}
	}
	if ranges && len(at) == 0 {
		return nil, broken(where, ErrForm, "there are none")
	}
	return at, nil
}

func (e *fileChanges) action(where string, before map[string]bool) (action, error) {
	if since, ok := before[e.Since]; !ok {
		return nil, broken(where+".since", ErrName, "%q is no step above", e.Since)
	} else if !since {
		return nil, broken(where+".since", ErrForm, "%q is above a restore, which undid what it led to", e.Since)
	}
	if e.Limit < 0 {
		return nil, broken(where+".limit", ErrForm, "%v is no time to wait", e.Limit)
	}
	member, rows := "order", e.Order
	if e.Together != nil {
		member, rows = "together", e.Together
	}
	if (e.Order == nil) == (e.Together == nil) {
		return nil, broken(where, ErrForm, "it has not one of order and together")
	}
	if e.Tolerance < 0 || (e.Tolerance > 0) != (member == "together") {
		return nil, broken(where+".tolerance", ErrForm, "together takes one above 0, and order takes none")
	}
	a := occurred{since: e.Since, limit: e.Limit, tolerance: e.Tolerance}
	for i, row := range rows {
		group, err := row.events(fmt.Sprintf("%s.%s[%d]", where, member, i))
		if err != nil {
			return nil, err
		}
		a.groups = append(a.groups, group)
	}
	if n := len(a.groups); n == 0 || n == 1 && (member == "order" || len(a.groups[0]) == 1) {
		return nil, broken(where+"."+member, ErrForm, "it does not name two events")
	}
	return a, nil
}

// A kind of event is of an enclosure, or of the whole site if it is not here. A fact may be either.
var ofEnclosure = []string{events.Change, events.Reasserted, events.Late, events.Missed, events.Refused, events.Gap, events.Lost,
	events.Back, events.ForeignScale, events.Contested, events.Operator, events.NewRun, events.NodeFailed}

// These say what an earlier run left, before a scenario begins.
var ofEarlier = []string{events.Resumed, events.CutShort, events.HalfRestored, events.Dropped}

// events is every event that a row names: one for each name of the range in its enclosure or its key.
func (e fileEvent) events(where string) ([]happening, error) {
	of := slices.Contains(ofEnclosure, e.Kind)
	switch _, is := events.Kinds[e.Kind]; {
	case !is:
		return nil, broken(where+".kind", ErrForm, "%q is not a kind of event", e.Kind)
	case slices.Contains(ofEarlier, e.Kind):
		return nil, broken(where+".kind", ErrForm, "%s comes before every step", e.Kind)
	case of && e.Enclosure == "":
		return nil, broken(where+".enclosure", ErrForm, "%s is always of an enclosure", e.Kind)
	case !of && e.Kind != events.Fact && e.Enclosure != "":
		return nil, broken(where+".enclosure", ErrForm, "%s is of the whole site", e.Kind)
	}
	row := happening{e.Kind, e.Enclosure, e.Key, e.Value}
	ranged, member := &row.enclosure, ".enclosure"
	if strings.ContainsAny(e.Key, "{}") {
		if strings.ContainsAny(e.Enclosure, "{}") {
			return nil, broken(where, ErrForm, "a range in both its enclosure and its key")
		}
		ranged, member = &row.key, ".key"
	}
	if *ranged == "" {
		return []happening{row}, nil
	}
	names, err := expand(where+member, *ranged)
	if err != nil {
		return nil, err
	}
	var all []happening
	for _, name := range names {
		*ranged = name
		all = append(all, row)
	}
	return all, nil
}

var methodForm = regexp.MustCompile(`^[A-Z]+$`)

// expand is the names that a text stands for, by the range form of a site file.
func expand(where, text string) ([]string, error) {
	if text == "" {
		return nil, broken(where, ErrForm, "it is missing")
	}
	if !strings.ContainsAny(text, "{}") {
		return []string{text}, nil
	}
	names, err := site.Expand(text, MaxRange)
	if err != nil {
		return nil, broken(where, ErrForm, "%v", err)
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return nil, broken(where, ErrName, "%q has %s twice", text, name)
		}
		seen[name] = true
	}
	return names, nil
}
