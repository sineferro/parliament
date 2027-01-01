// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"testing"
	"time"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

const (
	itsScale  = 2. // of the node, before it joins
	oursScale = 5.
)

// served is a node behind the operator API that nodeapi asks, at a socket.
type served struct {
	*fake.Node
	address string
	lacks   string            // an act that it does not have
	roost   string            // the digest of what it serves from
	asked   func(path string) // is told of each request before it is answered, nil for nobody
}

// itsActs is the acts that a served node has, by where it takes them. As one with a deployment id it has no level.
var itsActs = map[string]string{"clock/scale": "clock-scale", "machine/ac-loss": "machine-ac-loss",
	"machine/ac-restore": "machine-ac-restore", "machine/links": nodeapi.MachineLinks, "machine/button": "machine-button",
	"snapshot/take": nodeapi.SnapshotTake, "machine/identity": nodeapi.MachineIdentity,
	"machine/input": "machine-input", "machine/inputs": nodeapi.MachineInputs, "restore/check": nodeapi.RestoreCheck}

func serveNode(t *testing.T, cfg fake.Config) *served {
	t.Helper()
	n := &served{Node: fake.New(clock.Real(), cfg), address: "unix:" + filepath.Join(isolate.SocketDir(t), "node")}
	l, err := net.Listen("unix", strings.TrimPrefix(n.address, "unix:"))
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: n}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	return n
}

func (n *served) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/admin/v1/")
	if n.asked != nil {
		n.asked(path)
	}
	type object map[string]any
	var out any
	var err error
	switch ctx := r.Context(); path {
	case "status":
		var s nodeapi.Status
		s, err = n.Status(ctx)
		out = object{"seed": s.Seed, "runValidity": s.Validity, "roostDigest": n.roost}
	case "clock":
		var c nodeapi.Clock
		c, err = n.Clock(ctx)
		out = object{"now": c.Now, "scale": c.Scale}
	case "machine":
		var m nodeapi.Machine
		m, err = n.Machine(ctx)
		state := []object{}
		for key, v := range m.State {
			state = append(state, object{"key": key, "value": v.Text, "validity": v.Validity})
		}
		out = object{"now": m.Now, "life": m.Life, "seq": m.Seq, "state": state}
	case "machine/changes":
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		wait, _ := time.ParseDuration(r.URL.Query().Get("wait"))
		var c nodeapi.Changes
		c, err = n.ChangesWait(ctx, after, r.URL.Query().Get("mark"), wait)
		wrong := map[string]uint64{}
		maps.Copy(wrong, c.Wrong)
		changes := []object{}
		for _, c := range c.Changes {
			changes = append(changes, object{"seq": c.Seq, "at": c.At, "key": c.Key, "value": c.Value.Text,
				"validity": c.Value.Validity, "gone": c.Gone})
		}
		out = object{"now": c.Now, "life": c.Life, "seq": c.Seq, "whole": c.Whole, "more": c.More, "seed": c.Seed,
			"mark": c.Mark, "runValidity": wrong,
			"changes": changes}
	case "openapi.json":
		paths := object{}
		for path, act := range itsActs {
			if act != n.lacks {
				paths["/admin/v1/"+path] = object{"post": object{"operationId": act}}
			}
		}
		for _, read := range []string{"status", "schedule"} {
			paths["/admin/v1/"+read] = object{"get": object{"operationId": read}}
		}
		out = object{"paths": paths}
	case "schedule/clear":
		var a struct{ ID int }
		json.NewDecoder(r.Body).Decode(&a)
		err = n.Cancel(ctx, a.ID)
	case "schedule/add":
		var a struct {
			At   time.Time
			Act  string
			Body json.RawMessage
		}
		json.NewDecoder(r.Body).Decode(&a)
		var e nodeapi.Entry
		if slices.Contains(slices.Collect(maps.Values(itsActs)), a.Act) {
			e, err = n.Schedule(ctx, a.At, nodeapi.Act{Name: a.Act, Body: a.Body})
		} else {
			err = &nodeapi.Refusal{Status: http.StatusBadRequest, Reason: "no-act"}
		}
		out = object{"id": e.ID, "due": e.Due}
	case "schedule":
		all := []object{}
		var is []nodeapi.Entry
		is, err = n.Entries(ctx)
		for _, e := range is {
			all = append(all, object{"id": e.ID, "act": e.Act, "due": e.Due, "state": e.State, "at": e.At,
				"status": e.Status, "reason": e.Reason})
		}
		out = object{"entries": all}
	case "snapshot/taken":
		out, err = n.Taken(ctx, r.URL.Query().Get("name"))
	case "snapshot":
		out, err = n.Snapshot(ctx)
	case "restore/check":
		var body json.RawMessage
		body, _ = io.ReadAll(r.Body)
		err = n.Restorable(ctx, body)
	case "restore":
		var body json.RawMessage
		body, _ = io.ReadAll(r.Body)
		err = n.Restore(ctx, body)
	default:
		act, is := itsActs[path]
		if !is {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body json.RawMessage
		body, _ = io.ReadAll(r.Body)
		err = n.Do(ctx, nodeapi.Act{Name: act, Body: body})
	}
	var no *nodeapi.Refusal
	if errors.As(err, &no) {
		w.WriteHeader(no.Status)
		out, err = object{"reason": no.Reason}, nil
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	json.NewEncoder(w).Encode(out)
}

// scale is what the node goes at.
func (n *served) scale(t *testing.T) float64 {
	t.Helper()
	c, err := n.Clock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c.Scale
}

func attaching(t *testing.T, n *served) Config {
	dir := isolate.SocketDir(t)
	tokens := filepath.Join(dir, "tokens")
	os.WriteFile(tokens, []byte("a: a-token-of-the-node\n"), 0o600)
	return Config{Listen: "unix:" + filepath.Join(dir, "s"), AttachTokens: tokens, Log: slog.New(slog.DiscardHandler),
		Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(dir, "run"), Clock: clock.Real(),
			Tokens: map[string]string{"a": "a-token-of-the-node"}, Site: &site.Site{Scale: oursScale,
				Kinds:      map[string]site.Kind{"k": {}},
				Enclosures: map[string]site.Enclosure{"a": {Kind: "k", Attach: n.address}}}}}
}

// A node that parliament did not start outlives the site, and goes on as it did before it joined.
func TestAnAttachedNodeGoesOn(t *testing.T) {
	t.Parallel()
	joined := func(t *testing.T) (*served, Config) {
		n := serveNode(t, fake.Config{})
		if err := n.Do(t.Context(), nodeapi.Act{Name: "clock-scale", Body: map[string]float64{"scale": itsScale}}); err != nil {
			t.Fatal(err)
		}
		return n, attaching(t, n)
	}
	// ends runs a site until end ends it, and looks at the node after that.
	ends := func(t *testing.T, n *served, cfg Config, end func(r Ready, stop context.CancelFunc)) {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		ready := false
		err := Run(ctx, cfg, func(r Ready) {
			ready = true
			if got := n.scale(t); got != oursScale {
				t.Errorf("in the site it goes at %v, want %v", got, oursScale)
			}
			end(r, stop)
		})
		if err != nil || !ready {
			t.Fatalf("the site ended with %v, and was ready: %v", err, ready)
		}
		if got := n.scale(t); got != itsScale {
			t.Errorf("after the site it goes at %v, want %v", got, itsScale)
		}
	}
	t.Run("at the end", func(t *testing.T) {
		n, cfg := joined(t)
		ends(t, n, cfg, func(_ Ready, stop context.CancelFunc) { stop() })
	})
	t.Run("at the end of a run after one that was killed", func(t *testing.T) {
		n, cfg := joined(t)
		cfg.Keep = true
		cfg.Fleet.Site.Feeds = map[string]site.Feed{"whip": {}}
		file := filepath.Join(cfg.Fleet.Dir, "kept")
		var kept []byte
		ends(t, n, cfg, func(r Ready, stop context.CancelFunc) {
			post(t, r, "facts/feed", `{"feed": "whip", "on": false}`) // which is over once all is saved
			var err error
			if kept, err = os.ReadFile(file); err != nil {
				t.Error(err)
			}
			stop()
		})
		scaled := func(to float64) {
			if err := n.Do(t.Context(), nodeapi.Act{Name: "clock-scale", Body: map[string]float64{"scale": to}}); err != nil {
				t.Fatal(err)
			}
		}
		for _, fresh := range []bool{false, true} {
			scaled(oursScale)
			if err := os.WriteFile(file, kept, 0o600); err != nil { // both are as a kill left them
				t.Fatal(err)
			}
			cfg.Fresh = fresh
			ends(t, n, cfg, func(_ Ready, stop context.CancelFunc) { stop() })
		}
		// The end was in order, so what it is at now is its own.
		cfg.Fresh = false
		scaled(3)
		drive(t, cfg).stop()
		if got := n.scale(t); got != 3 {
			t.Errorf("after an end in order and somebody else's change it goes at %v, want 3", got)
		}
	})
	t.Run("at an end within a restore", func(t *testing.T) {
		n, cfg := joined(t)
		paused, stopped := make(chan struct{}), make(chan struct{})
		pause := sync.OnceFunc(func() { close(paused) })
		n.asked = func(path string) {
			if path == "restore" && n.scale(t) == 0 {
				pause()
				<-stopped
			}
		}
		ends(t, n, cfg, func(r Ready, stop context.CancelFunc) {
			file := `{"file": "` + filepath.Join(cfg.Fleet.Dir, "s") + `"}`
			post(t, r, "snapshot", file)
			go request(t.Context(), r, "POST", "restore", file) // whose answer the end may cut off
			<-paused
			stop()
			close(stopped)
		})
	})
	t.Run("as a restore leaves it out", func(t *testing.T) {
		n, cfg := joined(t)
		err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
			s := newSite(f, cfg, snapshot.Of{})
			c, err := s.dial("a")
			if err != nil {
				return err
			}
			if err := s.timing.Join(t.Context(), "a", c[0].API); err != nil {
				return err
			}
			if err := s.timing.SetScale(t.Context(), 0); err != nil {
				return err
			}
			s.end([]string{"a"}, func() bool { s.timing.Leave("a"); return true })
			return nil
		})
		if got := n.scale(t); err != nil || got != itsScale {
			t.Errorf("it goes at %v (%v), want %v", got, err, itsScale)
		}
	})
}

// A site whose node has not what every site needs does not start, and says which and why.
func TestANodeThatIsTooOld(t *testing.T) {
	t.Parallel()
	for _, lacks := range []string{"machine-links", "snapshot-take", "machine-identity", "restore-check"} {
		t.Run(lacks, func(t *testing.T) {
			t.Parallel()
			n := serveNode(t, fake.Config{})
			n.lacks = lacks
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			err := Run(ctx, attaching(t, n), func(Ready) { t.Error("it is ready"); stop() })
			said := ": it has no " + lacks + " (the site needs tyto v0.18.0 or later)"
			if !errors.Is(err, nodeapi.ErrTooOld) || !strings.Contains(err.Error(), "a: ") ||
				!strings.HasSuffix(err.Error(), said) || exitcode.Of(err) != NotUp {
				t.Errorf("it ends with %v, code %d", err, exitcode.Of(err))
			}
		})
	}
}

// The site is there for as long as a call that came before its end is under way, and that call gets an answer.
func TestACallIsUnderWayAtTheEnd(t *testing.T) {
	t.Parallel()
	cfg := attaching(t, serveNode(t, fake.Config{}))
	ctx, end := context.WithCancel(t.Context())
	defer end()
	up, ended := make(chan Ready, 1), make(chan error, 1)
	go func() { ended <- Run(ctx, cfg, func(r Ready) { up <- r }) }()
	r := await.Within(t, up, "the start")
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	dial := func() (net.Conn, error) { return net.Dial("unix", strings.TrimPrefix(cfg.Listen, "unix:")) }
	c, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const body = `{"scale": 1}`
	fmt.Fprintf(c, "POST /v0/clock/scale HTTP/1.1\r\nHost: site\r\nAuthorization: Bearer %s\r\n"+
		"Content-Type: application/json\r\nContent-Length: %d\r\nExpect: 100-continue\r\n\r\n",
		strings.TrimSpace(string(token)), len(body))
	said := bufio.NewReader(c)
	if res, err := http.ReadResponse(said, nil); err != nil || res.StatusCode != http.StatusContinue { // the call reads its body
		t.Fatalf("it answered %+v, %v", res, err)
	}
	end()
	for {
		other, err := dial()
		if err != nil {
			break // it has begun to end
		}
		other.Close()
	}
	select {
	case err := <-ended:
		t.Fatalf("it ended with %v while a call was under way", err)
	case <-time.After(500 * time.Millisecond): // nothing tells that it does not end, and one that is slow to is only not seen
	}
	io.WriteString(c, body)
	res, err := http.ReadResponse(said, nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("the call was answered %d", res.StatusCode)
	}
	if err := await.Within(t, ended, "the end"); err != nil {
		t.Error(err)
	}
}

func TestQuestionsInGraphQLAreTurnedOff(t *testing.T) {
	t.Parallel()
	for on, want := range map[bool]int{true: http.StatusOK, false: http.StatusNotFound} {
		cfg := attaching(t, serveNode(t, fake.Config{}))
		cfg.GraphQL = on
		d := drive(t, cfg)
		if got := d.call("POST", "graphql", `{"query": "{enclosures {name}}"}`, nil); got != want {
			t.Errorf("where it is on: %v, a question is answered %d, want %d", on, got, want)
		}
		d.stop()
	}
}

func post(t *testing.T, r Ready, path, body string) {
	t.Helper()
	if code, b, err := request(t.Context(), r, "POST", path, body); err != nil || code != http.StatusOK {
		t.Errorf("%s %s answered %d %q, %v", path, body, code, b, err)
	}
}

// A site goes on from what its run directory has, but for a new start that was asked for and for a snapshot.
func TestTheNextRunGoesOn(t *testing.T) {
	t.Parallel()
	n := serveNode(t, fake.Config{})
	cfg := attaching(t, n)
	cfg.Keep = true
	cfg.Fleet.Site.Feeds = map[string]site.Feed{"whip": {}}
	file := filepath.Join(cfg.Fleet.Dir, "kept")
	serves := func(change func(*Config), during func(r Ready)) ([]facts.Act, []string, error) {
		t.Helper()
		cfg := cfg
		change(&cfg)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		err := Run(ctx, cfg, func(r Ready) { during(r); stop() })
		k, bad := snapshot.ReadKept(file)
		if err != nil || bad != nil {
			return nil, nil, err
		}
		if !k.Ended {
			t.Error("it is not kept as one that ended in order")
		}
		return k.Facts.Acts, k.Doubts, nil
	}
	is := func(what string, change func(*Config), during func(r Ready), acts int, want ...string) {
		t.Helper()
		got, doubts, err := serves(change, during)
		if err != nil || len(got) != acts || !slices.Equal(doubts, want) {
			t.Errorf("%s it has %d acts and doubts %q (%v), want %d and %q", what, len(got), doubts, err, acts, want)
		}
	}
	as, idle := func(*Config) {}, func(Ready) {}
	saved := filepath.Join(cfg.Fleet.Dir, "s")
	is("at first", as, func(r Ready) {
		post(t, r, "snapshot", `{"file": "`+saved+`"}`)
		post(t, r, "facts/feed", `{"feed": "whip", "on": false}`)
	}, 1)
	is("without keeping", func(c *Config) { c.Keep = false }, func(r Ready) {
		post(t, r, "facts/feed", `{"feed": "whip", "on": true}`)
	}, 1)
	n.Restart()
	is("in the next run", as, idle, 1, "new-run")
	n.asked = func(path string) {
		if k, err := snapshot.ReadKept(file); path == "restore" && (err != nil || len(k.Facts.Acts) != 1) {
			t.Errorf("before the site is the snapshot what was kept is %+v, %v", k, err)
		}
	}
	is("as the snapshot", func(c *Config) { c.From = saved }, idle, 0)
	n.asked = nil
	is("changed again", as, func(r Ready) { post(t, r, "facts/feed", `{"feed": "whip", "on": false}`) }, 1)

	os.WriteFile(file, []byte("parliament Kept 1"), 0o600)
	if _, _, err := serves(as, idle); !errors.Is(err, snapshot.ErrKept) || !strings.Contains(err.Error(), "--fresh") {
		t.Errorf("with a damaged file it ended with %v", err)
	}
	is("begun anew", func(c *Config) { c.Fresh = true }, idle, 0)
}
