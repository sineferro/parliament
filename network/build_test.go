// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"os"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/report"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

func example(t testing.TB, name string) string {
	t.Helper()
	text, err := os.ReadFile("../examples/fabrics/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// but changes a site file, each old text for the new one after it.
func but(t testing.TB, text string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if strings.Count(text, pairs[i]) != 1 {
			t.Fatalf("%q is there %d times", pairs[i], strings.Count(text, pairs[i]))
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

func mustSite(t testing.TB, text string) *site.Site {
	t.Helper()
	s, err := site.Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// after has the links of a site after some acts.
func after(t testing.TB, s *site.Site, acts ...facts.Act) []facts.LinkState {
	t.Helper()
	m := facts.New(s)
	for _, a := range acts {
		if _, err := m.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	return m.State().Links
}

func reported(t testing.TB, s *site.Site, links []facts.LinkState) *report.Report {
	t.Helper()
	r, err := Of(s, links)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func printed(t testing.TB, r *report.Report) string {
	t.Helper()
	var out strings.Builder
	if err := r.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// A cable that is narrower than its ports counts with the lanes that it has, in whichever port its plug is.
func TestNarrowCable(t *testing.T) {
	const cable = `{a: "leaf-{1..8}/p5", b: "spine-1/p{1..8}"}`
	s := mustSite(t, but(t, example(t, "rails.yaml"), cable, strings.Replace(cable, "}\"}", "}\", width: 1}", 1)))
	for what, links := range map[string][]facts.LinkState{"as the file has it": nil,
		"with two in each other's port": after(t, s, facts.Act{Link: &facts.LinkAct{Link: "leaf-1/p5", To: new("spine-1/p2")}},
			facts.Act{Plugged: &facts.PluggedAct{Links: []string{"leaf-1/p5", "leaf-2/p5"}}})} {
		if text := printed(t, reported(t, s, links)); !strings.Contains(text, "8 (8 of 100 Gb/s): spine-1\n") {
			t.Errorf("%s:\n%s", what, text)
		}
	}
}
