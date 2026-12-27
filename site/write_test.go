// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

// full has an enclosure of a repeat with every key that is not for an attached one alone, and one that says all of those.
const full = `# of the user's own
apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
networks: {eth: {technology: Ethernet 25}}
kinds: {tray: {platform: riser, identity: board}, leaf: {platform: relay, ports: {p1: 1}, network: {p1: {of: eth, joins: any}}}}
feeds: {"f{1..2}": {at: r1}}
enclosures:
  far: {kind: leaf, at: r1/3, feeds: {from: [f1, f2], need: 2}, attach: "[::1]:1", bmc: {redfish: "h:2", ipmi: "h:3"},
    level: 2, group: "1"}
  apart: {kind: tray, at: r1, feeds: {from: {feed-a: f1, feed-b: f2}}}
repeat:
  - for: {n: ["{1..2}"]}
    enclosures:
      "tray-{n}": {kind: tray, at: "r1/{n}", vm: "vm-{n}.yaml"}
      "inner-{n}": {kind: tray, in: "tray-{n}", part: "card{n}"}
`

// TestWriteOut has every member of an enclosure come back as it was, so a new one that is not written fails here.
func TestWriteOut(t *testing.T) {
	was, err := Read(strings.NewReader(full))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range was.Enclosures {
		for v, i := reflect.ValueOf(e), 0; i < v.NumField(); i++ {
			seen[v.Type().Field(i).Name] = seen[v.Type().Field(i).Name] || !v.Field(i).IsZero()
		}
	}
	for name, is := range seen {
		if !is {
			t.Errorf("no enclosure of the test has %s", name)
		}
	}
	out, err := WriteOut([]byte(full), nil, func(name string, e *Enclosure) {
		if name == "tray-2" {
			e.Attach, e.VM = "h:9", ""
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	is, err := Read(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	changed := was.Enclosures["tray-2"]
	changed.Attach, changed.VM = "h:9", ""
	was.Enclosures["tray-2"] = changed
	if !reflect.DeepEqual(is, was) || !strings.HasPrefix(string(out), "# of the user's own\n") {
		t.Errorf("got %+v\nof\n%s\nwant %+v", is, out, was)
	}
	if _, err := WriteOut([]byte(full), nil, func(_ string, e *Enclosure) { e.Attach = "h:9" }); err == nil {
		t.Error("two at one address were written")
	}
}

// What the rest of the file reuses of an enclosure, or a repeat takes in by a merge, does not go with the enclosures.
func TestWriteOutKeepsWhatIsReused(t *testing.T) {
	for name, text := range map[string]string{
		"an anchor in an enclosure": `
enclosures: {a: {kind: k, at: &p r1}, b: {kind: k, at: *p}}
buses: {b1: {at: *p, from: [a]}, b2: {at: *p, from: [b]}}`,
		"an anchor within another": `
feeds: {f: {at: r1}}
enclosures: {a: {kind: k, at: r1, feeds: &s {from: [f], need: &n 1}}}
buses: {p: {at: r1, from: [a], need: *n}, q: {<<: *s, at: r1, from: [a]}, r: {<<: *s, at: r1, from: [a]}}`,
		"a merge in a repeat": `
repeat:
  - {for: {n: ["1", "2"]}, <<: {enclosures: {"b-{n}": {kind: k, at: r1}}}}`,
		"merges in a repeat": `
repeat:
  - &one {for: {n: ["1", "2"]}, <<: [{enclosures: {"b-{n}": {kind: k, at: r1}}}, {feeds: {"f-{n}": {at: r1}}}]}
  - {<<: *one, for: {n: ["3"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			text = "apiVersion: parliament/v0\nkind: Site\nplaces: {r1: {kind: rack}}\nkinds: {k: {platform: x}}" + text
			was, err := Read(strings.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}
			out, err := WriteOut([]byte(text), nil, func(string, *Enclosure) {})
			if err != nil {
				t.Fatal(err)
			}
			if is, err := Read(bytes.NewReader(out)); err != nil || !reflect.DeepEqual(is, was) {
				t.Errorf("%v: got %+v\nof\n%s\nwant %+v", err, is, out, was)
			}
		})
	}
}
