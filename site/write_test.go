// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"bytes"
	"errors"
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

// A site file that reuses a part of itself is refused with its line, and neither read nor written out as something else.
func TestReuseIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ text, says string }{
		"an anchor in an enclosure": {`enclosures: {a: {kind: k, at: &p r1}, b: {kind: k, at: *p}}`, "line 5"},
		"a list that enclosures share": {`feeds: {f: {at: r1}}
enclosures: {a: {kind: k, at: r1, feeds: {from: &s [f]}}, b: {kind: k, at: r1, feeds: {from: *s}}}`, "line 6"},
		"a merge in a repeat": {`repeat:
  - {for: {n: ["1", "2"]}, <<: {enclosures: {"b-{n}": {kind: k, at: r1}}}}`, "line 6"},
	} {
		text := "apiVersion: parliament/v0\nkind: Site\nplaces: {r1: {kind: rack}}\nkinds: {k: {platform: x}}\n" + c.text
		if _, err := Read(strings.NewReader(text)); !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: it is read with %v, want %v at %s", name, err, ErrForm, c.says)
		}
		if out, err := WriteOut([]byte(text), nil, func(string, *Enclosure) {}); !errors.Is(err, ErrForm) || out != nil {
			t.Errorf("%s: it is written out as %q, %v", name, out, err)
		}
	}
}
