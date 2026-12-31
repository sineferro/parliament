// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	flightpath "github.com/sineferro/flightpath/api"
	"github.com/sineferro/libhootl/api/operator"
)

// The calls that flightpath has when it runs by itself are this API's too, in one contract. These are all the differences that
// may be. What stands before a colon is the operation, and "*" is each of them.
var (
	// onlyHere is what an answer or a refusal of this API has beside that, by the member's place, and is never required.
	onlyHere = []string{
		// Of machines and what these share.
		"status: facts.buses", "status: facts.loops", "status: facts.leaks", "status: facts.enclosures",
		"status: facts.feeds.*.drawn", "status: facts.feeds.*.capacity", "status: facts.feeds.*.over",
		"status: facts.feeds.*.unread", "status: enclosures.*.state", "status: enclosures.*.incarnation",
		"status: enclosures.*.seed", "status: enclosures.*.lastRead", "status: enclosures.*.share",
		"status: enclosures.*.differs", "status: enclosures.*.newRun", "status: enclosures.*.failed",
		"status: enclosures.*.bmcOut", "status: halfRestored",
		"changes: changes.*.enclosure", "changes: changes.*.source", "*: enclosure", "*: enclosures", "*: heldBy",
		"*: cause", "*: address", "*: errors",
		// Of nodes that are told ahead of an instant, and read after a change.
		"status: lead", "changes: changes.*.within",
	}
	// moreWords are the members that have more words here: of machines, of nodes, and of a run that goes on from another.
	moreWords = []string{"changes: changes.*.kind", "status: facts.links.*.why.*.cause", "status: why.*",
		"status: whyBefore.*", "accept: why.*", "snapshot: doubts.*", "restore: doubts.*"}
	// refusals are the reasons that one of the two alone has.
	refusals = map[string][]string{
		// A site takes nothing after a restore that did not reach every node.
		// Flightpath answers an act once its networks have it, and here a network follows later.
		"facts-path": {"409 half-restored", "502 no-answer"}, "facts-link": {"409 half-restored", "502 no-answer"},
		"facts-feed":     {"409 half-restored", "502 no-answer"},
		"networks-fault": {"409 half-restored"},
		"schedule-add": {"409 conflict", "409 half-restored", "409 held-by-another", "409 no-feed", "409 site-holds",
			"503 stopping"},
		"snapshot": {"409 half-restored", "409 act-scheduled", "409 no-snapshot", "409 not-joined",
			"409 scale-refused"},
		"restore": {"409 no-snapshot", "409 not-joined", "409 not-restored", "409 other-accounts", "409 other-name",
			"409 other-networks", "409 other-plant", "409 other-roost", "409 scale-refused", "409 site-stands",
			"409 network-down"}, // flightpath's: here a network has the faults of a snapshot once it is up
	}
)

// compared is the two documents, and what was found of what may differ.
type compared struct {
	*testing.T
	ours, theirs any
	op           string
	found        map[string]bool
}

// may says whether a difference is one of those, and that it is there.
func (c *compared) may(all []string, place string) bool {
	for _, is := range []string{c.op + ": " + place, "*: " + place} {
		if slices.Contains(all, is) {
			c.found[is] = true
			return true
		}
	}
	return false
}

func whole(of, schema any) map[string]any {
	s := maps.Clone(schema.(map[string]any))
	if ref, is := s["$ref"].(string); is {
		delete(s, "$ref")
		at := whole(of, child(of, strings.Split(strings.TrimPrefix(ref, "#/"), "/")...))
		if only, is := s["properties"].(map[string]any); is { // the reasons of one status, which are compared by themselves
			s["properties"] = maps.Clone(at["properties"].(map[string]any))
			maps.Copy(s["properties"].(map[string]any), only)
		}
		maps.Copy(at, s)
		return at
	}
	return s
}

func texts(list any) (all []string) {
	some, _ := list.([]any)
	for _, v := range some {
		all = append(all, fmt.Sprint(v))
	}
	slices.Sort(all)
	return all
}

// less is what is in a and not in b.
func less(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(s string) bool { return slices.Contains(b, s) })
}

// schemas compares two of the same place. A body is the same in all, and an answer may have more here.
func (c *compared) schemas(place string, ours, theirs any, body bool) {
	a, b := whole(c.ours, ours), whole(c.theirs, theirs)
	for _, key := range slices.Sorted(maps.Keys(union(a, b))) {
		switch key {
		case "description":
		case "properties":
			mine, other := a[key].(map[string]any), b[key].(map[string]any)
			for _, name := range slices.Sorted(maps.Keys(union(mine, other))) {
				at := strings.TrimPrefix(place+"."+name, ".")
				switch {
				case mine[name] != nil && other[name] != nil:
					if name != "reason" || place != "" {
						c.schemas(at, mine[name], other[name], body)
					}
				case body || mine[name] == nil || !c.may(onlyHere, at):
					c.Errorf("%s: only one of the two has %s", c.op, at)
				}
			}
		case "items", "additionalProperties":
			if _, is := a[key].(map[string]any); is && b[key] != nil {
				c.schemas(place+".*", a[key], b[key], body)
			} else if !reflect.DeepEqual(a[key], b[key]) {
				c.Errorf("%s: %s of %s is %v here, and %v in flightpath", c.op, key, place, a[key], b[key])
			}
		case "anyOf": // the acts that can wait
			mine, _ := a[key].([]any)
			for _, one := range b[key].([]any) {
				if !slices.ContainsFunc(mine, func(is any) bool { return reflect.DeepEqual(is, one) }) {
					c.Errorf("%s: only flightpath has %v", c.op, one)
				}
			}
		case "enum":
			if a[key] == nil || b[key] == nil {
				c.Errorf("%s: only one of the two has words for %s", c.op, place)
				continue
			}
			mine, other := texts(a[key]), texts(b[key])
			if more := less(mine, other); len(more) > 0 && (body || !c.may(moreWords, place)) {
				c.Errorf("%s: flightpath lacks %q for %s", c.op, more, place)
			}
			if more := less(other, mine); len(more) > 0 {
				c.Errorf("%s: only flightpath has %q for %s", c.op, more, place)
			}
		case "required":
			if !reflect.DeepEqual(texts(a[key]), texts(b[key])) {
				c.Errorf("%s: %s must have %v here, and %v in flightpath", c.op, place, texts(a[key]), texts(b[key]))
			}
		default:
			if !reflect.DeepEqual(a[key], b[key]) {
				c.Errorf("%s: %s of %s is %v here, and %v in flightpath", c.op, key, place, a[key], b[key])
			}
		}
	}
}

func union(a, b map[string]any) map[string]any {
	all := maps.Clone(a)
	maps.Copy(all, b)
	return all
}

func schemaOf(of any) any { return child(of, asJSON...) }

func (c *compared) calls(ours, theirs map[string]any) {
	for _, key := range []string{"operationId", "x-max-body-bytes"} {
		if !reflect.DeepEqual(ours[key], theirs[key]) {
			c.Errorf("%s: %s is %v here, and %v in flightpath", c.op, key, ours[key], theirs[key])
		}
	}
	if (ours["requestBody"] == nil) != (theirs["requestBody"] == nil) {
		c.Errorf("%s: only one of the two takes a body", c.op)
	} else if ours["requestBody"] != nil {
		c.schemas("", schemaOf(ours["requestBody"]), schemaOf(theirs["requestBody"]), true)
	}
	parameters := func(op map[string]any) any {
		all, _ := op["parameters"].([]any)
		for _, p := range all {
			delete(p.(map[string]any), "description")
		}
		return all
	}
	if mine, other := parameters(ours), parameters(theirs); !reflect.DeepEqual(mine, other) {
		c.Errorf("%s: the parameters are\n%v here, and\n%v in flightpath", c.op, mine, other)
	}
	mine, other := ours["responses"].(map[string]any), theirs["responses"].(map[string]any)
	reasons := func(of any, responses map[string]any) (all []string) {
		for status, r := range responses {
			if s := schemaOf(r); s != nil && child(s, "properties", "reason") != nil {
				for _, word := range texts(child(s, "properties", "reason", "enum")) {
					all = append(all, status+" "+word)
				}
			}
		}
		return all
	}
	for status, r := range union(mine, other) {
		if a, b := schemaOf(mine[status]), schemaOf(other[status]); a != nil && b != nil {
			c.schemas("", a, b, false)
		} else if a != nil && b == nil && child(a, "properties", "reason") != nil ||
			b != nil && a == nil && child(b, "properties", "reason") != nil {
			continue // the reasons tell
		} else if mine[status] == nil || other[status] == nil || (a == nil) != (b == nil) {
			c.Errorf("%s: only one of the two answers %s as %v", c.op, status, r)
		}
	}
	a, b := reasons(c.ours, mine), reasons(c.theirs, other)
	differs := slices.Sorted(slices.Values(slices.Concat(less(a, b), less(b, a))))
	want := slices.Clone(refusals[c.op])
	if ours[forReaders] == false { // flightpath by itself has no tokens that may only read
		want = append(want, "403 "+operator.ReadOnly)
	}
	if slices.Sort(want); !slices.Equal(differs, want) {
		c.Errorf("%s: one of the two alone refuses with %q, and that may be %q", c.op, differs, want)
	}
}

// TestOneContractWithFlightpath holds the document of this API and that of flightpath by itself together, so that who drives one
// can drive what the other shares with it.
func TestOneContractWithFlightpath(t *testing.T) {
	t.Parallel()
	text, err := jsonv2.Marshal(flightpath.Document())
	if err != nil {
		t.Fatal(err)
	}
	c := &compared{T: t, ours: plain(t, reference()), theirs: plain(t, json.RawMessage(text)), found: map[string]bool{}}
	ours, theirs := child(c.ours, "paths").(map[string]any), child(c.theirs, "paths").(map[string]any)
	shared := 0
	for path, item := range theirs {
		for method, call := range item.(map[string]any) {
			c.op, _ = child(call, "operationId").(string)
			mine, is := child(ours[path], method).(map[string]any)
			if !is {
				t.Errorf("only flightpath has %s %s", method, path)
				continue
			}
			c.calls(mine, call.(map[string]any))
			shared++
		}
	}
	if shared == 0 {
		t.Error("they share nothing")
	}
	for _, is := range slices.Concat(onlyHere, moreWords) {
		if !c.found[is] {
			t.Errorf("%q is a difference no more", is)
		}
	}
}
