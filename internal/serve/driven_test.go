// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

// driven is what docs/reference/contract.md says that every layer passes, by the names that it has there.
var driven = []struct {
	name string
	test func(*testing.T, Config)
}{
	{"state and changes are one", stateAndChangesAreOne},
	{"a lost change is told", aLostChangeIsTold},
	{"a new run is seen", aNewRunIsSeen},
	{"a repeat changes nothing", aRepeatChangesNothing},
	{"at its instant", atItsInstant},
	{"refused is unchanged", refusedIsUnchanged},
	{"a later act has an end", aLaterActHasAnEnd},
	{"taken back or too late", takenBackOrTooLate},
	{"a snapshot is an instant", aSnapshotIsAnInstant},
	{"a bad snapshot changes nothing", aBadSnapshotChangesNothing},
	{"what went wrong is told", whatWentWrongIsTold},
	{"a lack is said", aLackIsSaid},
}

// TestDriven has whoever drives a site hold it to the contract, by its operator API alone. The nodes are of a real tyto where the
// environment names one, and else in memory.
func TestDriven(t *testing.T) {
	t.Parallel()
	for _, d := range driven {
		t.Run(d.name, func(t *testing.T) {
			t.Parallel()
			d.test(t, drivenSite(t))
		})
	}
}

func TestContractNamesItsTests(t *testing.T) {
	t.Parallel()
	text, err := os.ReadFile("../../docs/reference/contract.md")
	if err != nil {
		t.Fatal(err)
	}
	var named, tested []string
	for _, m := range regexp.MustCompile("(?m)^[0-9]+\\. \\*\\*`([^`]+)`\\*\\*").FindAllStringSubmatch(string(text), -1) {
		named = append(named, m[1])
	}
	for _, d := range driven {
		tested = append(tested, d.name)
	}
	if !slices.Equal(named, tested) {
		t.Errorf("the contract names the tests\n%q, and there are\n%q", named, tested)
	}
}

// drivenSite is two trays on a feed with a cable between them.
func drivenSite(t *testing.T) Config {
	t.Helper()
	const port, width = "card1", 16
	s := &site.Site{Scale: 1, Places: map[string]site.Place{"r1": {}}, Feeds: map[string]site.Feed{"whip": {}},
		Kinds: map[string]site.Kind{"tray": {Platform: "riser", Bundle: "b1", Feed: "feed-a",
			Ports: map[string]int{port: width}}},
		Enclosures: map[string]site.Enclosure{},
		Links: []site.Link{{A: site.End{Enclosure: "n-1", Component: port, Width: width},
			B: site.End{Enclosure: "n-2", Component: port, Width: width}, Path: "cable"}}}
	dir := isolate.SocketDir(t)
	cfg := Config{Listen: "unix:" + filepath.Join(dir, "s"), Log: slog.New(slog.DiscardHandler), Keep: true,
		Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(dir, "run"), Clock: clock.Real(), Site: s, Parallel: 2}}
	for _, name := range []string{"n-1", "n-2"} {
		s.Enclosures[name] = site.Enclosure{Kind: "tray", From: []string{"whip"}, Need: 1}
	}
	if tyto, roost := realnode.Find(t); tyto != "" {
		cfg.Fleet.Tyto, cfg.Fleet.Roost, cfg.Fleet.Accounts = tyto, roost, filepath.Join(dir, "accounts")
		os.WriteFile(cfg.Fleet.Accounts, []byte("admin:0123456789abcdef:Administrator\n"), 0o600)
		return cfg
	}
	t.Log("on fake nodes, as the environment names no real one")
	cfg.AttachTokens = filepath.Join(dir, "tokens")
	os.WriteFile(cfg.AttachTokens, []byte("a-token-of-the-nodes\n"), 0o600)
	for name, e := range s.Enclosures {
		e.Attach = serveNode(t, fake.Config{Feed: "feed-a", Links: map[string]int{port: width}}).address
		s.Enclosures[name] = e
	}
	return cfg
}

// driver is who drives a running site.
type driver struct {
	*testing.T
	ctx   context.Context
	ready Ready
	stop  func() // ends the site, and returns when it has ended
}

func drive(t *testing.T, cfg Config) *driver {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute) // only so that what never comes fails
	at, ended := make(chan Ready, 1), make(chan error, 1)
	go func() { ended <- Run(ctx, cfg, func(r Ready) { at <- r }) }()
	d := &driver{T: t, ctx: ctx}
	over := false
	d.stop = func() {
		t.Helper()
		if cancel(); !over {
			over = true
			if err := <-ended; err != nil {
				t.Errorf("the site ended with %v", err)
			}
		}
	}
	select {
	case d.ready = <-at:
	case err := <-ended:
		cancel()
		t.Fatalf("the site was never ready: %v", err)
	}
	t.Cleanup(d.stop)
	return d
}

func (d *driver) call(method, path, body string, into any) int {
	d.Helper()
	code, b, err := request(d.ctx, d.ready, method, path, body)
	if err != nil || into != nil && len(b) > 0 && json.Unmarshal(b, into) != nil {
		d.Fatalf("%s %s answered %d %q, %v", method, path, code, b, err)
	}
	return code
}

// request is one to the API of a site that is at a socket. A snapshot for which a busy machine was late, which changes nothing,
// is asked for once more.
func request(ctx context.Context, r Ready, method, path, body string) (code int, answer []byte, err error) {
	code, answer, err = requestOnce(ctx, r, method, path, body)
	if path == "snapshot" && code == http.StatusConflict && bytes.Contains(answer, []byte(`"late"`)) {
		return requestOnce(ctx, r, method, path, body)
	}
	return code, answer, err
}

func requestOnce(ctx context.Context, r Ready, method, path, body string) (code int, answer []byte, err error) {
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		return 0, nil, err
	}
	c := http.Client{Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", strings.TrimPrefix(r.API, "unix:"))
		}}}
	req, err := http.NewRequestWithContext(ctx, method, "http://site/v0/"+path, strings.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	res, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	answer, err = io.ReadAll(res.Body)
	return res.StatusCode, answer, err
}

// acted is the answer to an act.
type acted struct {
	ID         int
	At, Due    time.Time
	Reason     string
	Enclosures json.RawMessage
}

// act does what is to be taken.
func (d *driver) act(path, body string) (a acted) {
	d.Helper()
	if code := d.call("POST", path, body, &a); code != http.StatusOK {
		d.Fatalf("%s %s answered %d %+v", path, body, code, a)
	}
	return a
}

type linkSeen struct {
	A, To string
	Up    bool
	Loss  float64
}

// seen is what a status says that changes are told of.
type seen struct {
	Feeds      map[string]struct{ On bool }
	Paths      map[string]struct{ Out bool }
	Links      []linkSeen
	Leaks      map[string]string
	Enclosures map[string]struct{ AC, Out bool }
}

type state struct {
	Run        string
	Now        time.Time
	Scale      float64
	Seq        uint64
	Facts      seen
	Valid      bool
	Why        []string
	Enclosures map[string]struct{ Failed []string }
}

func (d *driver) status() (s state) {
	d.Helper()
	d.call("GET", "status", "", &s)
	return s
}

// unhurried is why a run is not valid but for what a busy machine makes of it.
func (s state) unhurried() []string {
	return slices.DeleteFunc(slices.Clone(s.Why), func(word string) bool { return word == "late" || word == "missed" })
}

type told struct {
	Seq                         uint64
	At                          time.Time
	Kind, Enclosure, Key, Value string
	Error                       string
	To                          string
	Loss                        float64
	ActID                       int
}

type page struct {
	Run     string
	Changes []told
	Seq     uint64
	Whole   bool
}

func (d *driver) after(seq uint64) (p page) {
	d.Helper()
	d.call("GET", "changes?max=10000&after="+strconv.FormatUint(seq, 10), "", &p)
	return p
}

// until reads on from a number until as many events as wanted are such, and gives these.
func (d *driver) until(what string, seq uint64, count int, is func(told) bool) (all []told) {
	d.Helper()
	for len(all) < count {
		var p page
		d.call("GET", "changes?wait=10s&after="+strconv.FormatUint(seq, 10), "", &p)
		if !p.Whole {
			d.Fatalf("%s: changes were lost after %d", what, seq)
		}
		for _, e := range p.Changes {
			if is(e) {
				all = append(all, e)
			}
		}
		if seq = p.Seq; d.ctx.Err() != nil {
			d.Fatalf("%s: of %d there came %+v", what, count, all)
		}
	}
	return all
}

// over lays the changes up to a number over a state.
func (s seen) over(evs []told, upTo uint64) seen {
	b, _ := json.Marshal(s)
	var is seen // a copy
	json.Unmarshal(b, &is)
	for _, e := range evs {
		if e.Kind != "fact" || e.Seq > upTo {
			continue
		}
		what, name, _ := strings.Cut(e.Key, "/")
		in := is.Enclosures[e.Enclosure]
		switch what {
		case "feed":
			is.Feeds[name] = struct{ On bool }{e.Value == "on"}
		case "path":
			is.Paths[name] = struct{ Out bool }{e.Value == "out"}
		case "link":
			i := slices.IndexFunc(is.Links, func(l linkSeen) bool { return l.A == name })
			is.Links[i] = linkSeen{A: name, Up: e.Value == "up", To: e.To, Loss: e.Loss}
		case "leak":
			if is.Leaks[e.Enclosure] = e.Value; e.Value == "none" {
				delete(is.Leaks, e.Enclosure)
			}
		case "ac":
			in.AC = e.Value == "on"
			is.Enclosures[e.Enclosure] = in
		case "position":
			in.Out = e.Value == "out"
			is.Enclosures[e.Enclosure] = in
		}
	}
	return is
}

// follows fails unless a later state is an earlier one with the changes since laid over it.
func (d *driver) follows(was, is state) {
	d.Helper()
	p := d.after(was.Seq)
	if !p.Whole || p.Run != was.Run {
		d.Errorf("the changes since %d are whole: %v", was.Seq, p.Whole)
	}
	if got := was.Facts.over(p.Changes, is.Seq); !reflect.DeepEqual(got, is.Facts) {
		d.Errorf("with the changes over it the state is\n%+v, and read again\n%+v", got, is.Facts)
	}
}

// unchanged fails where anything of a state is another than before, but for its instant.
func (d *driver) unchanged(what string, was state) {
	d.Helper()
	is := d.status()
	is.Now = was.Now
	if !reflect.DeepEqual(is, was) {
		d.Errorf("%s: the state was\n%+v, and is\n%+v", what, was, is)
	}
}

// pulled is the state once the cable is out and both nodes were read with it.
func (d *driver) pulled() state {
	d.Helper()
	seq := d.status().Seq
	d.act("facts/path", "{"+pathOut+"}")
	d.until("the ends of the cable", seq, 2, func(e told) bool { return e.Kind == "change" && e.Value == "0" })
	return d.status()
}

const (
	feedOff  = `"feed": "whip", "on": false`
	feedOn   = `"feed": "whip", "on": true`
	pathOut  = `"path": "cable", "out": true`
	pathIn   = `"path": "cable", "out": false`
	lossy    = `"link": "n-1/card1", "loss": 0.25`
	aLeak    = `"place": "n-2", "size": "small"`
	outOfIt  = `"enclosure": "n-1", "out": true`
	itsPower = `"enclosures": ["n-1"], "body": {"computer": "host"}`
)

// later has an act done after so much site time.
func (d *driver) later(name string, seconds int, members string) acted {
	d.Helper()
	return d.act("schedule/add", fmt.Sprintf(`{"act": %q, "body": {%s}, "after": "%ds"}`, name, members, seconds))
}

type schedule struct {
	Now     time.Time
	Entries []struct {
		ID  int
		Act string
		Due time.Time
	}
}

func (d *driver) schedule() (s schedule) {
	d.Helper()
	d.call("GET", "schedule", "", &s)
	return s
}

func stateAndChangesAreOne(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	was := d.status()
	for _, a := range [][2]string{{"facts/path", pathOut}, {"facts/link", lossy}, {"facts/path", pathIn}, {"facts/leak", aLeak},
		{"facts/enclosure", outOfIt}, {"facts/feed", feedOff}} {
		d.act(a[0], "{"+a[1]+"}")
		is := d.status()
		if reflect.DeepEqual(is.Facts, was.Facts) {
			t.Errorf("%s changed nothing", a[1])
		}
		d.follows(was, is)
	}
	var made state
	d.call("GET", "site", "", &made)
	if len(made.Enclosures) != 2 {
		t.Errorf("the site is made of %v", made.Enclosures)
	}
	d.follows(made, d.status())
}

// How far back changes are kept is held by the tests of the log, as it is many.
func aLostChangeIsTold(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	last := d.status().Seq
	if !d.after(last).Whole {
		t.Error("with nothing after the last it is not whole")
	}
	if p := d.after(last + 1000); p.Whole || len(p.Changes) > 0 {
		t.Errorf("past the last it gives %+v", p)
	}
}

func aNewRunIsSeen(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	was := d.status()
	runs := map[string]bool{was.Run: true}
	for _, change := range []func(*Config){func(*Config) {}, func(c *Config) { c.Fresh = true },
		func(c *Config) { c.Keep = false }} {
		d.stop()
		cfg := cfg
		change(&cfg)
		d = drive(t, cfg)
		for i := 0; d.status().Seq <= was.Seq; i++ {
			d.act("facts/path", fmt.Sprintf(`{"path": "cable", "out": %t}`, i%2 == 0))
		}
		if run := d.after(was.Seq).Run; run != d.status().Run || runs[run] {
			t.Errorf("the changes after a number of another run are of run %q", run)
		} else {
			runs[run] = true
		}
	}
}

func aRepeatChangesNothing(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	for _, a := range [][2]string{{"facts/feed", feedOn}, {"facts/path", pathOut}, {"facts/link", lossy}, {"facts/leak", aLeak}} {
		d.act(a[0], "{"+a[1]+"}")
		was := d.status()
		d.act(a[0], "{"+a[1]+"}")
		if is := d.status(); !reflect.DeepEqual(is.Facts, was.Facts) {
			t.Errorf("%s once more changed %+v to %+v", a[1], was.Facts, is.Facts)
		}
		for _, e := range d.after(was.Seq).Changes {
			if e.Kind == "fact" {
				t.Errorf("%s once more is told as %+v", a[1], e)
			}
		}
	}
	was := d.status().Seq
	if code := d.call("POST", "enclosures/start", `{"enclosure": "n-1"}`, nil); code != http.StatusNoContent {
		t.Errorf("the start of a node that runs answered %d", code)
	}
	for _, e := range d.after(was).Changes {
		if e.Kind == "lost" || e.Kind == "back" {
			t.Errorf("the start of a node that runs is told as %+v", e)
		}
	}
}

func atItsInstant(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	const scale = 40
	d.act("clock/scale", `{"scale": 0}`)
	was := d.status()
	at := map[int]time.Time{}
	for _, a := range []struct {
		act, members string
		after        int
	}{{"facts-feed", feedOff, 180}, {"facts-path", pathOut, 60}, {"facts-leak", aLeak, 120}} {
		got := d.later(a.act, a.after, a.members)
		at[got.ID] = got.Due
	}
	is := d.status()
	if waits := d.schedule(); len(waits.Entries) != 3 || !is.Now.Equal(was.Now) || !reflect.DeepEqual(is.Facts, was.Facts) {
		t.Errorf("while the clock stands it is %+v, and was %+v", is, was)
	}
	d.act("clock/scale", fmt.Sprintf(`{"scale": %d}`, scale))
	own := func(e told) bool { // and not what follows from it
		return e.Kind == "fact" && slices.Contains([]string{"feed/whip", "path/cable", "leak"}, e.Key)
	}
	var keys []string
	for _, e := range d.until("the acts", was.Seq, 3, own) {
		keys = append(keys, e.Key)
		if !e.At.Equal(at[e.ActID]) {
			t.Errorf("%s was at %v, and asked for at %v", e.Key, e.At, at[e.ActID])
		}
	}
	if !slices.Equal(keys, []string{"path/cable", "leak", "feed/whip"}) {
		t.Errorf("they were done in the order %q", keys)
	}
}

func refusedIsUnchanged(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	was := d.pulled()
	for _, c := range []struct {
		what, path, body string
		code             int
		reason           string
	}{
		{"a wrong name", "facts/feed", `{"feed": "QUOTED", "on": false}`, 400, "invalid"},
		{"a wrong value", "facts/leak", `{"place": "n-1", "size": "QUOTED"}`, 400, "bad-body"},
		{"a wrong shape", "facts/path", `{"path": "cable", "out": "QUOTED"}`, 400, "bad-body"},
		{"a member too many", "facts/path", `{"path": "cable", "out": true, "QUOTED": 1}`, 400, "bad-body"},
		{"a wrong scale", "clock/scale", `{"scale": 61}`, 400, "bad-body"},
		{"an instant that has passed", "schedule/add",
			`{"act": "facts-feed", "body": {` + feedOff + `}, "at": "2000-01-01T00:00:00Z"}`, 400, "past"},
		{"a later act with a wrong name", "schedule/add",
			`{"act": "facts-feed", "body": {"feed": "QUOTED", "on": false}, "after": "9s"}`, 400, "invalid"},
		{"a later act with a wrong shape", "schedule/add",
			`{"act": "facts-feed", "body": {"feed": "whip", "QUOTED": 1}, "after": "9s"}`, 400, "bad-body"},
		{"a later act that is none", "schedule/add", `{"act": "QUOTED", "body": {}, "after": "9s"}`, 400, "no-act"},
		{"a later act that no node has", "schedule/add",
			`{"act": "operator-QUOTED", "body": {"enclosures": ["n-1"]}, "after": "9s"}`, 400, "no-act"},
		{"an act that no node has", "operator/QUOTED", `{"enclosures": ["n-1"]}`, 400, "no-act"},
		{"an enclosure that is none", "operator/machine-button", `{"enclosures": ["QUOTED"]}`, 400, "invalid"},
	} {
		var no json.RawMessage
		var is acted
		if code := d.call("POST", c.path, c.body, &no); code != c.code || json.Unmarshal(no, &is) != nil ||
			is.Reason != c.reason || strings.Contains(string(no), "QUOTED") {
			t.Errorf("%s answered %d %s, want %d %s", c.what, code, no, c.code, c.reason)
		}
	}
	d.unchanged("after them", was)
}

func aLaterActHasAnEnd(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	seq := d.status().Seq
	// Two of one name at one node, which the number alone tells apart.
	done := d.later("operator-machine-button", 2, itsPower)
	refused := d.later("operator-machine-button", 2, strings.Replace(itsPower, `"host"`, `"nobody"`, 1))
	fact := d.later("facts-path", 2, pathOut)
	ends := map[int]string{}
	for _, e := range d.until("their ends", seq, 3, func(e told) bool {
		return e.Kind == "operator" || e.Kind == "fact" && e.Key == "path/cable"
	}) {
		ends[e.ActID] = e.Value
	}
	if why, is := ends[done.ID]; !is || why != "" {
		t.Errorf("of the act that was done it is told %q among %v", why, ends)
	}
	if ends[refused.ID] == "" || ends[fact.ID] != "out" {
		t.Errorf("of the refused act %d and the fact %d it is told %v", refused.ID, fact.ID, ends)
	}
	for len(d.schedule().Entries) > 0 { // an act is there until every node was told, which is after its event
		if d.ctx.Err() != nil {
			t.Fatal("they are over, and stay in the schedule")
		}
	}
	if s := d.status(); len(s.unhurried()) > 0 {
		t.Errorf("after them why is %q", s.Why)
	}
}

func takenBackOrTooLate(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	seq := d.status().Seq
	d.act("clock/scale", `{"scale": 0}`) // so that none is due before one is taken back
	back, done := d.later("facts-feed", 80, feedOff), d.later("facts-path", 60, pathOut)
	last := d.later("facts-leak", 100, aLeak)
	take := func(id int) (int, string) {
		var no acted
		return d.call("POST", "schedule/clear", fmt.Sprintf(`{"id": %d}`, id), &no), no.Reason
	}
	if code, why := take(back.ID); code != http.StatusNoContent {
		t.Fatalf("taking one back that waits answered %d %s", code, why)
	}
	d.act("clock/scale", `{"scale": 40}`)
	d.until("the last", seq, 1, func(e told) bool { return e.ActID == last.ID })
	for what, c := range map[string]struct {
		id, code int
		reason   string
	}{
		"that was taken back": {back.ID, http.StatusConflict, "not-pending"},
		"that was done":       {done.ID, http.StatusConflict, "not-pending"},
		"that never was":      {last.ID + 1, http.StatusBadRequest, "no-entry"},
	} {
		if code, why := take(c.id); code != c.code || why != c.reason {
			t.Errorf("taking one back %s answered %d %s, want %d %s", what, code, why, c.code, c.reason)
		}
	}
	s := d.status()
	if !s.Facts.Feeds["whip"].On || !s.Facts.Paths["cable"].Out {
		t.Errorf("the one taken back was done, or the other was not: %+v", s.Facts)
	}
}

func aSnapshotIsAnInstant(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	file := filepath.Join(isolate.SocketDir(t), "snapshot")
	d.act("clock/scale", `{"scale": 0}`) // so that the time left is the same to the nanosecond
	d.act("facts/path", "{"+pathOut+"}")
	pending := d.later("facts-feed", 3600, feedOff)
	saved, waited := d.status(), d.schedule()
	d.act("snapshot", `{"file": "`+file+`"}`)
	check := func(d *driver) {
		t.Helper()
		d.act("facts/path", "{"+pathIn+"}")
		d.act("facts/leak", "{"+aLeak+"}")
		d.call("POST", "schedule/clear", `{"all": true}`, nil)
		was := d.status()
		d.act("restore", `{"file": "`+file+`"}`)
		is := d.status()
		if !reflect.DeepEqual(is.Facts, saved.Facts) {
			t.Errorf("the state was saved as\n%+v, and is\n%+v", saved.Facts, is.Facts)
		}
		if s := d.schedule(); len(s.Entries) != 1 || s.Entries[0].ID != pending.ID || s.Entries[0].Act != "facts-feed" ||
			s.Entries[0].Due.Sub(s.Now) != waited.Entries[0].Due.Sub(waited.Now) {
			t.Errorf("there waited %+v, and wait %+v", waited, s)
		}
		if is.Now.Before(was.Now) {
			t.Errorf("now went from %v back to %v", was.Now, is.Now)
		}
		d.follows(was, is)
	}
	check(d)
	d.stop()
	cfg.Fresh = true
	d = drive(t, cfg)
	d.act("clock/scale", `{"scale": 0}`)
	check(d)
}

func aBadSnapshotChangesNothing(t *testing.T, cfg Config) {
	dir := isolate.SocketDir(t)
	other, broken := filepath.Join(dir, "other"), filepath.Join(dir, "broken")
	another := cfg
	another.Fleet.Name, another.Keep = "another", false
	d := drive(t, another)
	d.act("snapshot", `{"file": "`+other+`"}`)
	d.stop()
	whole, err := os.ReadFile(other)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(broken, whole[:len(whole)-1], 0o600)

	d = drive(t, cfg)
	was := d.pulled()
	for file, want := range map[string]struct {
		code   int
		reason string
	}{broken: {http.StatusBadRequest, "not-snapshot"}, other: {http.StatusConflict, "other-name"}} {
		var no acted
		if code := d.call("POST", "restore", `{"file": "`+file+`"}`, &no); code != want.code || no.Reason != want.reason {
			t.Errorf("it answered %d %s, want %d %s", code, no.Reason, want.code, want.reason)
		}
	}
	d.unchanged("after both", was)
}

func whatWentWrongIsTold(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	was := d.status()
	if why := was.unhurried(); len(why) > 0 {
		t.Fatalf("at first why is %q", why)
	}
	// The world does it, and not the driver: somebody puts an act that cannot be done into the schedule of a node.
	if _, err := d.ready.Nodes["n-1"].API.Schedule(d.ctx, time.Unix(0, 0),
		nodeapi.Act{Name: "machine-ac-loss", Body: map[string]string{"feed": "nobodys"}}); err != nil {
		t.Fatal(err)
	}
	d.until("the failure", was.Seq, 1, func(e told) bool { return e.Kind == "node-failed" && e.Enclosure == "n-1" })
	is := d.status()
	if is.Valid || !slices.Equal(is.unhurried(), []string{"node-failed"}) || len(is.Enclosures["n-1"].Failed) != 1 ||
		len(is.Enclosures["n-2"].Failed) > 0 {
		t.Errorf("after it the site is %+v", is)
	}
	d.act("facts/path", "{"+pathOut+"}")
	if is = d.status(); is.Valid {
		t.Error("it ended by itself")
	}
	d.act("accept", fmt.Sprintf(`{"run": %q, "seq": %d}`, is.Run, is.Seq))
	if is = d.status(); len(is.unhurried()) > 0 || len(is.Enclosures["n-1"].Failed) > 0 {
		t.Errorf("once it was accepted the site is %+v", is)
	}
}

func aLackIsSaid(t *testing.T, cfg Config) {
	d := drive(t, cfg)
	was := d.status()
	for _, c := range []struct {
		path, body string
		code       int
		reason     string
	}{
		{"clock/advance", `{"by": 5}`, http.StatusNotFound, "no-route"},
		{"operator/clock-advance", `{"enclosures": ["n-1"], "body": {"by": "5s"}}`, http.StatusConflict, "site-holds"},
		{"operator/level", `{"enclosures": ["n-1"], "body": {"bundle": "b1"}}`, http.StatusBadRequest, "no-act"},
	} {
		var no acted
		if code := d.call("POST", c.path, c.body, &no); code != c.code || no.Reason != c.reason {
			t.Errorf("%s answered %d %s, want %d %s", c.path, code, no.Reason, c.code, c.reason)
		}
	}
	d.unchanged("after what the site lacks", was)
}
