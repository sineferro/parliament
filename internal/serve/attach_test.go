// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

func TestAttachTokens(t *testing.T) {
	const one, two, reader = "a-token-of-the-test", "1234567890123456", "one-of-a-reader-only"
	all := func(token string) map[string]string { return map[string]string{"a": token, "r-1": token, "r-2": token} }
	for _, c := range []struct {
		name, text string
		tokens     map[string]string
		logins     map[string]fleet.Login
		err        error
	}{
		{"one alone", one, all(one), nil, nil},
		{"one alone with an end of line", one + "\r\n\n", all(one), nil, nil},
		{"one of digits alone", two, all(two), nil, nil},
		{"one for each", "a: " + one + "\nr-1: \"" + two + "\"\nr-2: " + two, map[string]string{"a": one, "r-1": two, "r-2": two},
			nil, nil},
		{"spaces at their ends", "\"r-{1..2}\": \"" + one + " \\n\"\na: |\n  " + two + "\n\n",
			map[string]string{"a": two, "r-1": one, "r-2": one}, nil, nil},
		{"one for every other", "\"*\": " + one + "\nr-2: " + two, map[string]string{"a": one, "r-1": one, "r-2": two}, nil, nil},
		{"some without", "\"r-{1..2}\": " + one, map[string]string{"r-1": one, "r-2": one}, nil, nil},
		{"of other sites too", "\"r-{1..9}\": " + one + "\nstarted: " + one + "\nz: " + one,
			map[string]string{"r-1": one, "r-2": one}, nil, nil},
		{"with logins", "\"*\": {token: " + one + "}\n\"r-{1..2}\": {token: " + two + ", user: u, password: \"p \"}",
			map[string]string{"a": one, "r-1": two, "r-2": two},
			map[string]fleet.Login{"r-1": {User: "u", Password: "p "}, "r-2": {User: "u", Password: "p "}}, nil},

		{"with one that may only read", "a: {token: " + one + ", readToken: " + reader + "}\nr-1: " + one,
			map[string]string{"a": one, "r-1": one}, nil, nil},

		{"nothing", "", nil, nil, ErrForm},
		{"a list", "[" + one + "]", nil, nil, ErrForm},
		{"no YAML", "a: {" + one, nil, nil, ErrForm},
		{"a list for a token", "a: [" + one + "]", nil, nil, ErrForm},
		{"a user alone", "a: {token: " + one + ", user: " + two + "}", nil, nil, ErrForm},
		{"a password alone", "a: {token: " + one + ", password: " + two + "}", nil, nil, ErrForm},
		{"two ranges", "\"r{1..2}-{1..2}\": " + one, nil, nil, ErrForm},
		{"one name by two lines", "\"r-{1..2}\": " + one + "\nr-2: " + two, nil, nil, ErrTwice},
		{"a short one", "a: short", nil, nil, ErrToken},
		{"a short one alone", "short-by-one-ch", nil, nil, ErrToken},
		{"a space within", "a: a-token-of the-test", nil, nil, ErrToken},
		{"a token with a colon after it", one + ":", nil, nil, ErrToken},
		{"a token in braces", "{" + one + "}", nil, nil, ErrToken},
		{"a map the wrong way round", one + ": a", nil, nil, ErrToken},
		{"two tokens as keys", one + ": " + two + "\n" + one + ": " + two, nil, nil, ErrTwice},
		{"a token with a brace as a key", "\"" + one + "{\": " + two, nil, nil, ErrForm},
		{"a list for a token of a token", one + ": []", nil, nil, ErrForm},
		{"a member that is none", "a: {token: " + one + ", login: u}", nil, nil, ErrForm},
		{"one that may only read and is a token there", "a: {token: " + one + ", readToken: " + two + "}\nz: " + two, nil, nil,
			ErrSame},
		{"a short one that may only read", "a: {token: " + one + ", readToken: short-by-one-ch}", nil, nil, ErrToken},
		{"one that may only read alone", "a: {readToken: " + one + "}", nil, nil, ErrToken},
		{"a login without a token", "a: {user: u, password: p}", nil, nil, ErrToken},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &site.Site{Enclosures: map[string]site.Enclosure{"a": {Attach: "h:1"}, "r-1": {Attach: "h:2"},
				"r-2": {Attach: "h:3"}, "started": {}}}
			file := filepath.Join(t.TempDir(), "tokens")
			os.WriteFile(file, []byte(c.text), 0o600)
			tokens, readers, logins, err := attachTokens(file, false, s)
			if !maps.Equal(tokens, c.tokens) || !maps.Equal(logins, c.logins) || !errors.Is(err, c.err) {
				t.Errorf("%v, %v, %v; want %v, %v, %v", tokens, logins, err, c.tokens, c.logins, c.err)
			}
			want := map[string]string{}
			if err == nil && strings.Contains(c.text, reader) {
				want["a"] = reader
			}
			if !maps.Equal(readers, want) {
				t.Errorf("those that may only read are %v, want %v", readers, want)
			}
			for _, secret := range []string{one, two, reader, "short-by", "a-token"} {
				if err != nil && strings.Contains(err.Error(), secret) {
					t.Errorf("the error quotes the file: %v", err)
				}
			}
		})
	}
}

// hurried has no pause between two looks at the file of the tokens to speak of.
type hurried struct{ clock.Clock }

func (h hurried) NewTimer(d time.Duration) clock.Timer {
	if d == tokensPause {
		d = 5 * time.Millisecond
	}
	return h.Clock.NewTimer(d)
}

// buffer is a log that is read while it is written, and closes said once awaited is in it.
type buffer struct {
	mu      sync.Mutex
	b       bytes.Buffer
	awaited string
	said    chan struct{}
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.awaited != "" && bytes.Contains(p, []byte(b.awaited)) {
		b.awaited = ""
		close(b.said)
	}
	return b.b.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// ask makes a GET request of the site's API, whose token is where it is without a TokenFile, and is for before the site is ready
// too.
func ask(t *testing.T, cfg Config, path string, into any) {
	t.Helper()
	r := Ready{API: cfg.Listen, TokenFile: filepath.Join(cfg.Fleet.Dir, "token")}
	if code, b, err := request(t.Context(), r, "GET", path, ""); err != nil || json.Unmarshal(b, into) != nil {
		t.Fatalf("%s answered %d %q, %v", path, code, b, err)
	}
}

type trust struct {
	Valid      bool
	Why        []string
	Enclosures map[string]struct{ State string }
}

// A node that refuses its token is told as that, and joins by itself once the file has the right one.
func TestATokenIsPutRight(t *testing.T) {
	const first, second = "the-first-token-of-it", "the-second-token-of-it"
	n := serveNode(t, fake.Config{})
	cfg := attaching(t, n)
	var right atomic.Value
	right.Store(first)
	guarded := filepath.Join(shortDir(t), "guarded")
	l, err := net.Listen("unix", guarded)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+right.Load().(string) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n.ServeHTTP(w, r)
	})}
	go srv.Serve(l)
	defer srv.Close()
	cfg.Fleet.Site.Enclosures["a"] = site.Enclosure{Kind: "k", Attach: "unix:" + guarded, BMC: site.BMC{Redfish: "h:1"}}
	cfg.Fleet.Clock = hurried{clock.Real()}
	logged := buffer{awaited: "the attached nodes' tokens stay as they were", said: make(chan struct{})}
	cfg.Log = slog.New(slog.NewTextHandler(&logged, nil))

	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	seen := 0
	until := func(kind, value string) {
		t.Helper()
		for {
			var page struct {
				Changes []struct{ Kind, Enclosure, Value string }
				Seq     int
			}
			ask(t, cfg, "changes?wait=10s&max=1&after="+strconv.Itoa(seen), &page)
			if len(page.Changes) == 0 {
				t.Fatalf("there is no %s with %q", kind, value)
			}
			seen = page.Seq
			if e := page.Changes[0]; e.Kind == kind {
				if e.Enclosure != "a" || e.Value != value {
					t.Fatalf("the event is %+v, want the value %q", e, value)
				}
				return
			}
		}
	}
	is := func(state string, why ...string) {
		t.Helper()
		var s trust
		ask(t, cfg, "status", &s)
		s.Why = slices.DeleteFunc(s.Why, func(word string) bool { return word == "late" || word == "missed" })
		if s.Enclosures["a"].State != state || !slices.Equal(s.Why, why) {
			t.Errorf("it is %+v, want %s and why %q", s, state, why)
		}
	}
	err = Run(ctx, cfg, func(Ready) {
		defer stop()
		until(events.Lost, reconcile.TokenRefused)
		is(reconcile.TokenRefused, reconcile.TokenRefused)
		os.WriteFile(cfg.AttachTokens, []byte("a: short\n"), 0o600)
		<-logged.said
		os.WriteFile(cfg.AttachTokens, []byte(first+"\n"), 0o600)
		until(events.Back, "")
		is(reconcile.Joined)

		right.Store(second) // as a node that is started again with another
		until(events.Lost, reconcile.TokenRefused)
		os.WriteFile(cfg.AttachTokens, []byte("\"*\": {token: "+second+", user: u, password: p}"), 0o600)
		until(events.Back, "")
		is(reconcile.Joined)
		var got struct {
			Enclosures []struct{ BMCs []struct{ User string } }
		}
		ask(t, cfg, "enclosures", &got)
		if inventory := got.Enclosures; len(inventory) != 1 || len(inventory[0].BMCs) != 1 || inventory[0].BMCs[0].User != "u" {
			t.Errorf("with a login the inventory has %+v", inventory)
		}
	})
	if err != nil {
		t.Error(err)
	}
	text := logged.String()
	if n := strings.Count(text, "nodes refuse their tokens"); n != 2 || !strings.Contains(text, "enclosures=a ") ||
		!strings.Contains(text, "enclosure=a state=token-refused") {
		t.Errorf("it told %d times of the tokens:\n%s", n, text)
	}
	if strings.Contains(text, first) || strings.Contains(text, second) {
		t.Errorf("it logged a token:\n%s", text)
	}
}

// Until a site that begins as a snapshot is that, its API says so.
func TestASiteIsNotYetItsSnapshot(t *testing.T) {
	n := serveNode(t, fake.Config{})
	cfg := attaching(t, n)
	saved := filepath.Join(filepath.Dir(cfg.AttachTokens), "saved")
	serves := func(during func(r Ready)) {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		ready := false
		if err := Run(ctx, cfg, func(r Ready) { ready = true; during(r); stop() }); err != nil || !ready {
			t.Fatalf("it ended with %v, and was ready: %v", err, ready)
		}
	}
	serves(func(r Ready) { post(t, r, "snapshot", `{"file": "`+saved+`"}`) })
	cfg.From = saved
	is := func(when string, want ...string) {
		t.Helper()
		var s trust
		ask(t, cfg, "status", &s)
		if s.Valid != (len(want) == 0) || !slices.Equal(s.Why, want) {
			t.Errorf("%s it is %+v, want %q", when, s, want)
		}
	}
	joining := sync.OnceFunc(func() { is("before a node was read", "absent", "restoring") })
	var restores atomic.Int32
	n.asked = func(path string) {
		switch path {
		case "status":
			joining()
		case "restore":
			restores.Add(1)
			is("as a node is restored", "restoring")
		}
	}
	serves(func(r Ready) {
		is("as the snapshot")
		post(t, r, "restore", `{"file": "`+saved+`"}`)
		is("as the snapshot again")
	})
	if n := restores.Load(); n != 2 {
		t.Errorf("the node was restored %d times", n)
	}
}

// The accounts are of the nodes that parliament starts. A site without any takes a snapshot of when it was given some.
func TestAccountsThatNoNodeWasGiven(t *testing.T) {
	cfg := attaching(t, serveNode(t, fake.Config{}))
	dir := filepath.Dir(cfg.AttachTokens)
	accounts, saved := filepath.Join(dir, "accounts"), filepath.Join(dir, "saved")
	os.WriteFile(accounts, []byte("u:p:Administrator\n"), 0o600)
	of, err := snapshot.OfSite(cfg.Fleet.Site, "demo", accounts)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Fleet.Accounts = accounts
	run := func(during func(Ready)) {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		if err := Run(ctx, cfg, func(r Ready) { during(r); stop() }); err != nil {
			t.Fatal(err)
		}
	}
	run(func(r Ready) { post(t, r, "snapshot", `{"file": "`+saved+`"}`) })
	if s, err := snapshot.Read(saved, of, cfg.Fleet.Site); err != nil || s.Of != of {
		t.Fatalf("the snapshot is of %+v, %v", s, err)
	}
	cfg.Fleet.Accounts, cfg.From = "", saved
	ready := false
	run(func(Ready) { ready = true })
	if !ready {
		t.Error("without the accounts it is not ready")
	}
}
