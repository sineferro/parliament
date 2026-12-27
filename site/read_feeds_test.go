// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fed is a site with a machine of a kind with two external feeds, as another says of its power.
func fed(feed, row string) string {
	return head + `
places: {r1: {kind: rack}}
kinds:
  srv: {platform: demo` + feed + `}
  shelf: {platform: demo}
feeds: {"whip-{1..2}": {at: r1}}
buses: {bar: {at: r1, from: [s]}}
enclosures:
  s: {kind: shelf, at: r1, feeds: {from: [whip-1]}}
  m: {kind: srv, at: r1, feeds: {` + row + `}}
`
}

const two = ", feed: [feed-b, feed-a]"

func TestFeedsApart(t *testing.T) {
	apart := map[string]string{"feed-a": "whip-1", "feed-b": "whip-2"}
	for _, c := range []struct {
		name, feed, row string
		from            []string
		by              map[string]string
	}{
		{"each has a source", two, "from: {feed-b: whip-2, feed-a: whip-1}", []string{"whip-1", "whip-2"}, apart},
		{"one has a bus", two, "from: {feed-a: bar, feed-b: whip-1}", []string{"bar", "whip-1"},
			map[string]string{"feed-a": "bar", "feed-b": "whip-1"}},
		{"both name one source", two, "from: {feed-a: whip-1, feed-b: whip-1}", []string{"whip-1"},
			map[string]string{"feed-a": "whip-1", "feed-b": "whip-1"}},
		{"one source feeds all of them", two, "from: [whip-1]", []string{"whip-1"}, nil},
		{"a machine of one feed that is named", ", feed: ac", "from: {ac: whip-1}", []string{"whip-1"},
			map[string]string{"ac": "whip-1"}},
		{"nobody says what feeds the machine has", "", "from: {feed-b: whip-2, feed-a: whip-1}",
			[]string{"whip-1", "whip-2"}, apart},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := mustRead(t, fed(c.feed, c.row))
			if e := s.Enclosures["m"]; !reflect.DeepEqual(e.From, c.from) || !reflect.DeepEqual(e.By, c.by) || e.Need != 1 {
				t.Errorf("it is fed by %q, %q and needs %d", e.From, e.By, e.Need)
			}
		})
	}
}

func TestFeedsOfAKind(t *testing.T) {
	for text, want := range map[string]Kind{
		"":             {Platform: "demo", Left: Left{Feed: true}},
		", feed: ac":   {Platform: "demo", Feed: "ac"},
		", feed: [ac]": {Platform: "demo", Feed: "ac"},
		two:            {Platform: "demo", Feeds: []string{"feed-a", "feed-b"}},
	} {
		if got := mustRead(t, fed(text, "from: [whip-1]")).Kinds["srv"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%q is %+v, want %+v", text, got, want)
		}
	}
}

func TestFeedsApartInARepeat(t *testing.T) {
	s := mustRead(t, head+`
kinds: {srv: {platform: demo, feed: [feed-a, feed-b]}}
repeat:
  - for: {rack: ["r{1..2}"]}
    places: {"{rack}": {kind: rack}}
    feeds: {"{rack}-{1..2}": {at: "{rack}"}}
    enclosures:
      "{rack}-m{1..2}": {kind: srv, at: "{rack}/{1..2}", feeds: {from: {feed-a: "{rack}-1", feed-b: "{rack}-2"}}}
`)
	for name, want := range map[string]map[string]string{
		"r1-m1": {"feed-a": "r1-1", "feed-b": "r1-2"}, "r2-m2": {"feed-a": "r2-1", "feed-b": "r2-2"}} {
		if got := s.Enclosures[name].By; !reflect.DeepEqual(got, want) {
			t.Errorf("%s is fed by %q, want %q", name, got, want)
		}
	}
}

func TestFeedsRefused(t *testing.T) {
	for _, c := range []struct{ name, feed, row, says string }{
		{"two sources, and nothing says which feeds what", two, "from: [whip-1, whip-2]",
			"enclosures.m.feeds.from: not as a site file is written: its machine has the feeds feed-a, feed-b: " +
				"say what feeds each, as {feed-a: whip-1, feed-b: whip-2}"},
		{"a map of nothing", two, "from: {}", "enclosures.m.feeds.from: not as a site file is written: it names no feed"},
		{"a feed that is left out", two, "from: {feed-a: whip-1}",
			"enclosures.m.feeds.from: not as a site file is written: nothing feeds feed-b"},
		{"a feed that the machine lacks", two, "from: {feed-a: whip-1, feed-b: whip-2, feed-c: whip-2}",
			`enclosures.m.feeds.from: not as a site file is written: "feed-c" is no feed of its machine, which has ` +
				"feed-a, feed-b"},
		{"two feeds of a machine that has one", ", feed: ac", "from: {ac: whip-1, feed-b: whip-2}",
			`"feed-b" is no feed of its machine, which has ac`},
		{"a source that is none", two, "from: {feed-a: whip-1, feed-b: whip-9}", "enclosures.m.feeds.from.feed-b: "},
		{"two sources for one feed", two, `from: {feed-a: whip-1, feed-b: "whip-{1..2}"}`,
			"enclosures.m.feeds.from.feed-b: not as a site file is written: a feed of a machine has one source, not 2"},
		{"a need beside them", two, "from: {feed-a: whip-1, feed-b: whip-2}, need: 1",
			"enclosures.m.feeds.need: not as a site file is written: a machine runs on any one of its feeds"},
		{"neither a list nor a map", two, "from: whip-1", "the sources are a list, or a map with the source of each feed"},
		{"a feed of the kind twice", ", feed: [a, a]", "from: [whip-1]",
			`kinds.srv.feed: not as a site file is written: "a" is there twice`},
		{"feeds of the kind that are no names", ", feed: {a: b}", "from: [whip-1]", "a feed is a name, or a list of them"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(fed(c.feed, c.row)))
			if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("it gives %v, want %s", err, c.says)
			}
		})
	}
}

func TestACircleOverOneOfTwoFeeds(t *testing.T) {
	text := strings.Replace(fed(two, "from: {feed-a: whip-1, feed-b: bar}"), "from: [s]", "from: [m]", 1)
	if _, err := Read(strings.NewReader(text)); !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), "a circle: ") {
		t.Errorf("it gives %v", err)
	}
}
