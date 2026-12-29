// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

func shortDir(t *testing.T) string {
	dir, err := os.MkdirTemp("", "parl") // a socket's path has little room
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// A node that never answers holds up neither the site nor its end.
func TestRunWithoutAnAnswer(t *testing.T) {
	dir := shortDir(t)
	tokens := filepath.Join(dir, "tokens")
	os.WriteFile(tokens, []byte("a: a-token-of-the-node\n"), 0o600)
	clk := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	var logged bytes.Buffer
	cfg := Config{Listen: "unix:" + filepath.Join(dir, "s"), AttachTokens: tokens,
		Log: slog.New(slog.NewTextHandler(&logged, nil)),
		Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(dir, "run"), Clock: clk, Site: &site.Site{Scale: 1,
			Kinds:      map[string]site.Kind{"k": {}},
			Enclosures: map[string]site.Enclosure{"a": {Kind: "k", Attach: "unix:" + filepath.Join(dir, "nobody")}}}}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	at, ended := make(chan Ready, 1), make(chan error, 1)
	go func() { ended <- Run(ctx, cfg, func(r Ready) { at <- r }) }()
	var ready Ready
	for ready.API == "" {
		select {
		case ready = <-at:
			continue
		case err := <-ended:
			t.Fatalf("it ended with %v", err)
		default:
		}
		if clk.BlockUntil(1, time.Second) == nil {
			clk.Advance(reconcile.DefaultPace.Every)
		}
	}
	run := cfg.Fleet.Dir
	want := Ready{API: cfg.Listen, TokenFile: filepath.Join(run, "token"), Inventory: filepath.Join(run, "inventory")}
	ready.Nodes = nil
	if !reflect.DeepEqual(ready, want) {
		t.Errorf("ready is %+v, want %+v", ready, want)
	}
	var status struct {
		Site string
		Why  []string
	}
	code, answer, err := request(ctx, ready, "GET", "status", "")
	if err != nil || json.Unmarshal(answer, &status) != nil || status.Site != "demo" ||
		!slices.Equal(status.Why, []string{"lost"}) {
		t.Errorf("the status is %d %+v, %v", code, status, err)
	}
	cancel()
	if err := <-ended; err != nil {
		t.Errorf("it ended with %v", err)
	}
	if !strings.Contains(logged.String(), `level=WARN msg="a node was not read" enclosure=a state=lost error="nodeapi: `) ||
		!strings.Contains(logged.String(), " address=unix:"+filepath.Join(dir, "nobody")) {
		t.Errorf("it logged %q", &logged)
	}
}

// The end of a run is told late where the next one was quicker, and does not end that.
func TestTheEndOfAnEarlierRun(t *testing.T) {
	cfg := Config{Log: slog.New(slog.DiscardHandler), Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(shortDir(t), "run"),
		Clock: clock.Real(), Tokens: map[string]string{"a": "a-token-of-the-node"}, Site: &site.Site{Scale: 1,
			Kinds:      map[string]site.Kind{"k": {}},
			Enclosures: map[string]site.Enclosure{"a": {Kind: "k", Attach: "unix:/nobody"}}}}}
	err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
		s := newSite(f, cfg, snapshot.Of{})
		n, err := s.dial("a")
		if err != nil {
			return err
		}
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		_ = s.keeper.Join(ended, n...) // it joins, and nobody waits until it was read
		now := f.Node("a").Incarnation
		for _, c := range []struct {
			run  int
			want string
		}{{now + 1, reconcile.Joining}, {now, reconcile.Absent}} {
			s.exited(fleet.Exit{Enclosure: "a", Incarnation: c.run})
			if got := s.keeper.State().Enclosures["a"].State; got != c.want {
				t.Errorf("after the end of run %d, where %d is the last, it is %s, want %s", c.run, now, got, c.want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Whoever sees to a node that ended or refuses its token tells of that, so of these there is one line and not two.
func TestWhatComesToNodesIsTold(t *testing.T) {
	logged := buffer{awaited: "enclosure=last", said: make(chan struct{})}
	cfg := Config{Log: slog.New(slog.NewTextHandler(&logged, nil)), Fleet: fleet.Config{Clock: clock.Real(), Dir: "/run",
		Site: &site.Site{Scale: 1, Enclosures: map[string]site.Enclosure{"attached": {Attach: "tray:9443"}}}}}
	s := newSite(nil, cfg, snapshot.Of{})
	event := func(kind, name, key, value string) {
		s.log.Append(events.Event{Kind: kind, Enclosure: name, Key: key, Value: value})
	}
	event(events.Lost, "before", "", "")
	seen := s.log.Last()
	event(events.Lost, "ended", "", reconcile.Exited)
	event(events.Lost, "refuses", "", reconcile.TokenRefused)
	event(events.Lost, "attached", "", "")
	event(events.NodeFailed, "a", "failures", "1")
	event(events.Contested, "attached", "node.power", "")
	ctx, cancel := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { defer close(over); s.tell(ctx, seen) }()
	event(events.Lost, "last", "", "")
	select {
	case <-logged.said:
	case <-time.After(10 * time.Second):
		t.Error("nothing is told")
	}
	cancel()
	<-over
	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	want := []string{
		`msg="a node does not answer" enclosure=attached error=<nil> address=tray:9443`,
		`msg="something went wrong in a node" enclosure=a what=failures log=/run/a.log`,
		`too" enclosure=attached key=node.power address=tray:9443`,
		`msg="a node does not answer" enclosure=last error=<nil> log=/run/last.log`,
	}
	if !slices.EqualFunc(lines, want, strings.HasSuffix) {
		t.Errorf("it told\n%s", &logged)
	}
}

// startsOnce is a program that comes up as a node does, ends once the pipe beside it is written to, and never comes up again.
const startsOnce = `#!/bin/sh
dir=$(dirname "$0")
test -e "$dir/started" && exit 4
: > "$dir/started"
while test $# -gt 0; do
	test "$1" = --inventory && record=$2
	shift
done
echo '[{"redfish": "127.0.0.1:1"}]' > "$record"
echo admin unix:there
read -r line < "$dir/pipe"
exit 3
`

// Where a restart fails before the end of the last run is dealt with, it is the restart that leaves the enclosure without a node.
func TestRestartFails(t *testing.T) {
	dir := shortDir(t)
	program, pipe := filepath.Join(dir, "node"), filepath.Join(dir, "pipe")
	if err := errors.Join(os.WriteFile(program, []byte(startsOnce), 0o700), syscall.Mkfifo(pipe, 0o600)); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Log: slog.New(slog.DiscardHandler), Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(dir, "run"),
		Tyto: program, Clock: clock.Real(), Site: &site.Site{Scale: 1,
			Kinds:      map[string]site.Kind{"k": {Platform: "p"}},
			Enclosures: map[string]site.Enclosure{"a": {Kind: "k"}}}}}
	err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
		s := newSite(f, cfg, snapshot.Of{})
		n, err := s.dial("a")
		if err != nil {
			return err
		}
		ended, cancel := context.WithCancel(t.Context())
		cancel()
		_ = s.keeper.Join(ended, n...) // it joins, and nobody waits until it was read
		if err := os.WriteFile(pipe, []byte("end\n"), 0); err != nil {
			return err
		}
		last := <-f.Exits()
		if err := s.restart(t.Context(), "a", true); !errors.Is(err, fleet.ErrExited) {
			t.Errorf("the restart gave %v, want %v", err, fleet.ErrExited)
		}
		s.exited(last)
		if got := s.keeper.State().Enclosures["a"].State; got != reconcile.Absent {
			t.Errorf("a is %s, want %s", got, reconcile.Absent)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// hasty is the wall's clock, on which the pause before a restart is over at once and told of.
type hasty struct {
	clock.Clock
	paused chan struct{}
}

func (h hasty) NewTimer(d time.Duration) clock.Timer {
	if d == restartPause {
		h.paused <- struct{}{}
		d = 0
	}
	return h.Clock.NewTimer(d)
}

// startsAtLast is a program that comes up as a node does, once until the pipe beside it is written to, and then not until there
// is a file to say that it may.
const startsAtLast = `#!/bin/sh
dir=$(dirname "$0")
test -e "$dir/started" && test ! -e "$dir/may" && exit 4
while test $# -gt 0; do
	test "$1" = --inventory && record=$2
	shift
done
echo '[{"redfish": "127.0.0.1:1"}]' > "$record"
test -e "$dir/started" && echo up > "$dir/began"
: > "$dir/started"
echo admin unix:there
read -r line < "$dir/pipe"
exit 3
`

// A node that is to be started again is tried for until it starts, or is not to be there any more.
func TestAgain(t *testing.T) {
	for _, comes := range []bool{true, false} {
		t.Run(map[bool]string{true: "until it starts", false: "until a restore leaves it out"}[comes], func(t *testing.T) {
			dir := shortDir(t)
			program, pipe, up := filepath.Join(dir, "node"), filepath.Join(dir, "pipe"), filepath.Join(dir, "began")
			if err := errors.Join(os.WriteFile(program, []byte(startsAtLast), 0o700), syscall.Mkfifo(pipe, 0o600),
				syscall.Mkfifo(up, 0o600)); err != nil {
				t.Fatal(err)
			}
			var logged bytes.Buffer
			clk := hasty{clock.Real(), make(chan struct{})}
			cfg := Config{Log: slog.New(slog.NewTextHandler(&logged, nil)), Fleet: fleet.Config{Name: "demo",
				Dir: filepath.Join(dir, "run"), Tyto: program, Clock: clk, Site: &site.Site{Scale: 1,
					Kinds:      map[string]site.Kind{"k": {Platform: "p"}},
					Enclosures: map[string]site.Enclosure{"a": {Kind: "k"}}}}}
			err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
				s := newSite(f, cfg, snapshot.Of{})
				if err := os.WriteFile(pipe, []byte("end\n"), 0); err != nil {
					return err
				}
				s.exited(<-f.Exits())
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ctx = s.trying(ctx, "a")
				over := make(chan struct{})
				go func() { defer close(over); s.again(ctx, "a") }()
				for range 3 {
					select {
					case <-clk.paused:
					case <-over:
						t.Fatal("it is not tried for any more")
					}
				}
				if comes {
					os.WriteFile(filepath.Join(dir, "may"), nil, 0o600)
					began := make(chan string)
					go func() { b, _ := os.ReadFile(up); began <- string(b) }()
					for text := ""; text == ""; {
						select {
						case <-clk.paused: // the third try may have been before the file
						case text = <-began:
						}
					}
					cancel() // nobody reads it here
				} else {
					s.end([]string{"a"}, func() bool { return true })
				}
				for pauses := 0; ; pauses++ {
					select {
					case <-over:
						return nil
					case <-clk.paused:
						if pauses > 0 { // the first may have begun before that
							t.Fatal("it is still tried for")
						}
					}
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(logged.String(), "a node was not started again"); n != 1 {
				t.Errorf("it was told %d times that it does not start:\n%s", n, &logged)
			}
		})
	}
}

// The end of a node is told of, and the node is tried for again only where that was asked for.
func TestWatch(t *testing.T) {
	for _, restart := range []bool{true, false} {
		dir := shortDir(t)
		program, pipe := filepath.Join(dir, "node"), filepath.Join(dir, "pipe")
		if err := errors.Join(os.WriteFile(program, []byte(startsOnce), 0o700), syscall.Mkfifo(pipe, 0o600)); err != nil {
			t.Fatal(err)
		}
		clk := hasty{clock.Real(), make(chan struct{})}
		cfg := Config{Restart: restart, Log: slog.New(slog.DiscardHandler), Fleet: fleet.Config{Name: "demo",
			Dir: filepath.Join(dir, "run"), Tyto: program, Clock: clk, Site: &site.Site{Scale: 1,
				Kinds:      map[string]site.Kind{"k": {Platform: "p"}},
				Enclosures: map[string]site.Enclosure{"a": {Kind: "k"}}}}}
		err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
			s := newSite(f, cfg, snapshot.Of{})
			if err := os.WriteFile(pipe, []byte("end\n"), 0); err != nil {
				return err
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			over := make(chan struct{})
			go func() { defer close(over); s.watch(ctx) }()
			if err := s.log.Wait(t.Context(), 0); err != nil {
				return err
			}
			if evs, _, _ := s.log.After(0, 1); evs[0].Kind != events.Lost || evs[0].Enclosure != "a" {
				t.Errorf("it is told of as %+v", evs)
			}
			tried := false
			if restart {
				select {
				case <-clk.paused:
					tried = true
				case <-time.After(10 * time.Second):
				}
			}
			cancel()
			for {
				select {
				case <-clk.paused:
					tried = true
				case <-over:
					if tried != restart {
						t.Errorf("with a restart %v it is tried for: %v", restart, tried)
					}
					return nil
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// What cannot be kept is told once for each cause, and again after a save that worked.
func TestTellUnkept(t *testing.T) {
	var logged bytes.Buffer
	s := &running{cfg: Config{Log: slog.New(slog.NewTextHandler(&logged, nil))}}
	full, gone := errors.New("full"), errors.New("gone")
	for _, err := range []error{full, full, gone, nil, gone} {
		if got := s.tellUnkept(err); got != err { //nolint:errorlint // the keeper gets the same back
			t.Errorf("it gives %v for %v", got, err)
		}
	}
	if n := strings.Count(logged.String(), "level=ERROR"); n != 3 {
		t.Errorf("it told %d times, want 3:\n%s", n, &logged)
	}
}

// hangs is a program that comes up as a node does, and never answers. Beside it is the process of its last run.
const hangs = `#!/bin/sh
dir=$(dirname "$0")
while test $# -gt 0; do
	test "$1" = --inventory && record=$2
	shift
done
echo '[{"redfish": "127.0.0.1:1"}]' > "$record"
echo $$ > "$dir/pid"
echo admin unix:there
exec sleep 60
`

// A restart ends a node that hangs, and never one of which that is not known.
func TestRestartOfANodeThatHangs(t *testing.T) {
	dir := shortDir(t)
	program := filepath.Join(dir, "node")
	if err := os.WriteFile(program, []byte(hangs), 0o700); err != nil {
		t.Fatal(err)
	}
	clk := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	cfg := Config{Log: slog.New(slog.DiscardHandler), Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(dir, "run"),
		Tyto: program, Clock: clk, Site: &site.Site{Scale: 1,
			Kinds:      map[string]site.Kind{"k": {Platform: "p"}},
			Enclosures: map[string]site.Enclosure{"a": {Kind: "k"}}}}}
	err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
		s := newSite(f, cfg, snapshot.Of{})
		ctx, cancel := context.WithCancel(t.Context())
		kept := make(chan struct{})
		go func() { defer close(kept); s.keeper.Run(ctx) }()
		defer func() { cancel(); <-kept }()
		lost := func() {
			t.Helper()
			n, err := s.dial("a")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.keeper.Add(n...); err != nil {
				t.Fatal(err)
			}
			for s.keeper.State().Enclosures["a"].State != reconcile.Lost {
				if clk.BlockUntil(1, time.Second) == nil {
					clk.Advance(reconcile.DefaultPace.Every)
				}
			}
		}
		if _, _, err := s.start(ctx, "a", true); !errors.Is(err, fleet.ErrNotExited) {
			t.Errorf("before it is lost the restart gave %v, want %v", err, fleet.ErrNotExited)
		}
		lost()
		text, _ := os.ReadFile(filepath.Join(dir, "pid"))
		first, _ := strconv.Atoi(strings.TrimSpace(string(text)))
		if run, _, err := s.start(ctx, "a", true); err != nil || run != 2 {
			t.Fatalf("the restart gave run %d, %v", run, err)
		}
		if first == 0 || !errors.Is(syscall.Kill(first, 0), syscall.ESRCH) {
			t.Errorf("the process %d that hung is still there", first)
		}
		select {
		case e := <-f.Exits():
			t.Errorf("its end is reported as by itself: %+v", e)
		default:
		}

		lost()
		os.Remove(program)
		if _, _, err := s.start(ctx, "a", true); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("without its program the restart gave %v", err)
		}
		if got := s.keeper.State().Enclosures["a"].State; got != reconcile.Absent {
			t.Errorf("after that a is %s, want %s", got, reconcile.Absent)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// startsTwice is a program that comes up as a node does. Its second run says on one pipe that it began, and waits for the other.
const startsTwice = `#!/bin/sh
dir=$(dirname "$0")
while test $# -gt 0; do
	test "$1" = --inventory && record=$2
	shift
done
if test -e "$dir/started"; then
	echo $$ > "$dir/began"
	read -r line < "$dir/pipe"
fi
: > "$dir/started"
echo '[{"redfish": "127.0.0.1:1"}]' > "$record"
echo admin unix:there
exec sleep 60
`

// A restore that is to be without a node ends one that is just being started too, and it does not come back.
func TestEndWhileItStarts(t *testing.T) {
	dir := shortDir(t)
	program, began, pipe := filepath.Join(dir, "node"), filepath.Join(dir, "began"), filepath.Join(dir, "pipe")
	if err := errors.Join(os.WriteFile(program, []byte(startsTwice), 0o700), syscall.Mkfifo(began, 0o600),
		syscall.Mkfifo(pipe, 0o600)); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Log: slog.New(slog.DiscardHandler), Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(dir, "run"),
		Tyto: program, Clock: clock.Real(), Site: &site.Site{Scale: 1,
			Kinds:      map[string]site.Kind{"k": {Platform: "p"}},
			Enclosures: map[string]site.Enclosure{"a": {Kind: "k"}}}}}
	err := fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
		s := newSite(f, cfg, snapshot.Of{})
		f.Stop("a")
		restarted, ended := make(chan error, 1), make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() { restarted <- s.restart(ctx, "a", true) }()
		text, err := os.ReadFile(began)
		if err != nil {
			return err
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(text)))
		go func() {
			defer close(ended)
			s.end([]string{"a"}, func() bool {
				if got := s.keeper.State().Enclosures["a"].State; got != reconcile.Joining {
					t.Errorf("as the restore is made a is %s, want %s", got, reconcile.Joining)
				}
				s.keeper.Leave("a")
				return true
			})
		}()
		if err := os.WriteFile(pipe, []byte("go on\n"), 0); err != nil {
			return err
		}
		<-ended
		cancel() // it would wait for good if it had joined only now
		if err := <-restarted; err != nil {
			t.Errorf("the restart gave %v", err)
		}
		if got := s.keeper.State().Enclosures["a"].State; got != reconcile.Absent {
			t.Errorf("after both a is %s, want %s", got, reconcile.Absent)
		}
		if pid == 0 || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			t.Errorf("its process %d is still there", pid)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The operator API of a node that parliament did not start is all that is known of it.
func TestClocksOfAnAttachedNode(t *testing.T) {
	socket := filepath.Join(shortDir(t), "node")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	node := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer a-token-of-the-node" || r.URL.Path != "/admin/v1/controller/clocks" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, `[{"controller": "bmc", "now": "2030-01-01T00:00:00Z"}]`)
	}))
	node.Listener = l
	idle := make(chan struct{}, 1)
	node.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			idle <- struct{}{}
		}
	}
	node.Start()
	defer node.Close()
	cfg := Config{Log: slog.New(slog.DiscardHandler), Fleet: fleet.Config{Name: "demo", Dir: filepath.Join(shortDir(t), "run"),
		Clock: clock.Real(), Tokens: map[string]string{"a": "a-token-of-the-node"}, Site: &site.Site{Scale: 1,
			Kinds:      map[string]site.Kind{"k": {}},
			Enclosures: map[string]site.Enclosure{"a": {Kind: "k", Attach: "unix:" + socket}}}}}
	err = fleet.Run(t.Context(), cfg.Fleet, func(f *fleet.Fleet) error {
		got, err := newSite(f, cfg, snapshot.Of{}).clocks(t.Context(), "a", false)
		want := []nodeapi.ControllerClock{{Controller: "bmc", Now: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("they are %v, want %v", got, want)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-idle:
	case <-time.After(10 * time.Second):
		t.Error("the connection stays open")
	}
}

func TestAPIToken(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, "run")
	os.Mkdir(run, 0o700)
	made, path, err := apiToken("", run, false)
	if err != nil || len(made) < minToken || path != filepath.Join(run, "token") {
		t.Fatalf("made %q at %s, %v", made, path, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%s: %v, %v; want mode 0600", path, fi, err)
	}
	if again, _, err := apiToken("", run, false); again != made || err != nil {
		t.Errorf("the next run has %q, %v; want the same", again, err)
	}
	for name, c := range map[string]struct {
		text string
		mode fs.FileMode
		want error
	}{
		"open":     {"a-token-of-the-test", 0o640, ErrOpen},
		"empty":    {"", 0o600, ErrToken},
		"short":    {"fifteen-letters", 0o600, ErrToken},
		"two":      {"a-token-of-the-test another", 0o600, ErrToken},
		"no ASCII": {"a-token-of-the-t\u00e9st", 0o600, ErrToken},
	} {
		if c.want == ErrOpen && os.Getuid() == 0 {
			continue // the group may read a file of root's
		}
		file := filepath.Join(dir, name)
		os.WriteFile(file, []byte(c.text), c.mode)
		if _, _, err := apiToken(file, run, false); !errors.Is(err, c.want) || !strings.Contains(err.Error(), file) {
			t.Errorf("%s: %v, want %v and the file", name, err, c.want)
		}
	}
}

// Whoever says so has files that others can read taken.
func TestInsecureFiles(t *testing.T) {
	file := filepath.Join(t.TempDir(), "open")
	os.WriteFile(file, []byte("a-token-of-the-test"), 0o604)
	if _, err := readSecret(file, false); !errors.Is(err, ErrOpen) || !strings.Contains(err.Error(), "--insecure-files") {
		t.Errorf("an open file gives %v, want %v and the option", err, ErrOpen)
	}
	if token, _, err := apiToken(file, t.TempDir(), true); token != "a-token-of-the-test" || err != nil {
		t.Errorf("an open token is %q, %v", token, err)
	}
}

func TestListen(t *testing.T) {
	path := filepath.Join(shortDir(t), "s")
	first, at, err := listen("unix:"+path, false)
	if err != nil || at != "unix:"+path {
		t.Fatalf("listens at %q, %v", at, err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the socket is %v, %v", fi, err)
	}
	if _, _, err := listen("unix:"+path, false); err == nil ||
		err.Error() != "another process has the socket "+path+": stop it, or give another path" {
		t.Error("it took the socket of one that listens, or", err)
	}
	first.(*net.UnixListener).SetUnlinkOnClose(false) // as a killed process does
	first.Close()
	second, _, err := listen("unix:"+path, false)
	if err != nil {
		t.Fatalf("a socket that nobody listens at: %v", err)
	}
	second.Close()
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listen("unix:"+path, false); err == nil ||
		err.Error() != path+" is there, and is no socket: give another path" {
		t.Error("it took the place of a file that is no socket, or", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "mine" {
		t.Errorf("the file has %q, %v", b, err)
	}

	l, at, err := listen("127.0.0.1:0", false)
	if err != nil || at != l.Addr().String() || strings.HasSuffix(at, ":0") {
		t.Fatalf("listens at %q, %v", at, err)
	}
	l.Close()
}

func TestTheLogFollowsTheSite(t *testing.T) {
	// Of one enclosure there are its AC, as a fact and in its node, and its four keys; of a link the fact and both its ends.
	// What sits in another, and is told of its PERST, has two more by that.
	sized := func(enclosures, links, inner int) *site.Site {
		s := &site.Site{Scale: 1, Kinds: map[string]site.Kind{"k": {Powered: site.States{{"a": "on"}},
			Load: "b", Delivers: site.States{{"c": "on"}}, Share: "d"}}, Enclosures: map[string]site.Enclosure{},
			Feeds: map[string]site.Feed{"feed-1": {}, "feed-2": {}}, Buses: map[string]site.Bus{"bus": {}},
			Links: slices.Repeat([]site.Link{{A: site.End{Enclosure: "e0"}, B: site.End{Enclosure: "e1"}}}, links)}
		for i := range enclosures {
			s.Enclosures["e"+strconv.Itoa(i)] = site.Enclosure{Kind: "k"}
		}
		s.Kinds["outer"], s.Kinds["inner"] = site.Kind{ReleasesPerst: site.States{{"a": "on"}}}, site.Kind{Perst: "slot.perst"}
		if inner > 0 {
			s.Enclosures["outer"] = site.Enclosure{Kind: "outer"}
			for i := range inner { // which are not told
				s.Enclosures["u"+strconv.Itoa(i)] = site.Enclosure{Kind: "inner", In: "e0"}
			}
		}
		for i := range inner {
			s.Enclosures["i"+strconv.Itoa(i)] = site.Enclosure{Kind: "inner", In: "outer"}
		}
		return s
	}
	for _, c := range []struct {
		name                     string
		enclosures, links, inner int
		want                     int
	}{
		{"the least", 100, 100, 0, 100_000},
		{"a large site", 1000, 10_000, 0, 4 * 3 * (2 + 1 + 6*1000 + 3*10_000)},
		{"a site of slots", 2, 10_000, 1000, 4 * 3 * (2 + 1 + 6*2 + 3*10_000 + 3 + (4+2)*1000)},
		{"the most", 4096, site.MaxLinks, 0, 2_000_000},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := clock.NewDriven(time.Unix(0, 0))
			s := sized(c.enclosures, c.links, c.inner)
			log := newSite(nil, Config{Fleet: fleet.Config{Site: s, Clock: base}}, snapshot.Of{}).log
			log.Append(make([]events.Event, c.want+1)...)
			if _, _, whole := log.After(1, 1); !whole {
				t.Errorf("it keeps fewer than %d", c.want)
			}
			if _, _, whole := log.After(0, 1); whole {
				t.Errorf("it keeps more than %d", c.want)
			}
		})
	}
}
