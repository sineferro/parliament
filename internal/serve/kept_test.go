// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

// TestRunsThatEndAnywhere has a run that goes on find the networks of the run that the file is of, wherever a run that began anew
// after that was killed. A run is in the file by its name as a doubt, and in its networks by a file of its name.
func TestRunsThatEndAnywhere(t *testing.T) {
	t.Parallel()
	var dir string
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	begin := func(anew bool) *kept {
		t.Helper()
		k, err := keptIn(dir, snapshot.Of{}, false)
		must(err)
		must(k.begin(anew))
		return k
	}
	marks := func(k *kept) (all []string) {
		t.Helper()
		in, err := os.ReadDir(k.networks)
		if !errors.Is(err, os.ErrNotExist) {
			must(err)
		}
		for _, e := range in {
			all = append(all, e.Name())
		}
		return all
	}
	works := func(k *kept, name string) {
		t.Helper()
		if all := marks(k); all != nil {
			t.Errorf("%s begins with the networks of %q", name, all)
		}
		must(os.MkdirAll(k.networks, 0o700))
		must(os.WriteFile(filepath.Join(k.networks, name), nil, 0o600))
	}
	is := func(name string) reconcile.Kept { return reconcile.Kept{NewRuns: []string{name}} }

	for _, c := range []struct {
		name string
		then func()
		want string
	}{
		{"it was not begun", func() {}, "old"},
		{"the old ones were set aside", func() { must(os.RemoveAll(begin(true).networks)) }, "old"},
		{"it had its own", func() { works(begin(true), "new") }, "old"},
		{"it was so twice", func() { works(begin(true), "new"); works(begin(true), "newer") }, "old"},
		{"the old ones were back in half", func() {
			works(begin(true), "new")
			must(os.Remove(filepath.Join(dir, "networks", "new")))
		}, "old"},
		{"the old ones were back", func() { works(begin(true), "new"); begin(false) }, "old"},
		{"the file was written", func() { k := begin(true); works(k, "new"); must(k.save(is("new"), nil)) }, "new"},
		{"the next one was as far", func() {
			for _, name := range []string{"new", "newer"} {
				k := begin(true)
				works(k, name)
				must(k.save(is(name), nil))
			}
		}, "newer"},
		{"somebody took the file away", func() {
			must(begin(true).save(is("new"), nil))
			must(os.Remove(filepath.Join(dir, "kept")))
			k := begin(true)
			works(k, "newer")
			must(k.save(is("newer"), nil))
		}, "newer"},
	} {
		dir = t.TempDir()
		k := begin(true)
		works(k, "old")
		must(k.save(is("old"), nil))
		c.then()
		for range 2 {
			k = begin(false)
			last, err := snapshot.ReadKept(k.file)
			must(err)
			if got := marks(k); !slices.Equal(got, last.NewRuns) || !slices.Equal(got, []string{c.want}) {
				t.Errorf("%s: there are the networks of %q, and the facts of %q, want %s", c.name, got, last.NewRuns, c.want)
			}
			must(k.save(last.Kept, nil))
		}
	}

	// The last run had none.
	dir = t.TempDir()
	must(begin(true).save(is("old"), nil))
	works(begin(true), "new")
	if got := marks(begin(false)); got != nil {
		t.Errorf("after a run without networks there are those of %q", got)
	}
}

// TestRunsLeaveWhatIsKept has a serve that is refused, and a run that keeps nothing, leave the networks of the last run as they
// leave its facts, and a new beginning take both.
func TestRunsLeaveWhatIsKept(t *testing.T) {
	cfg := inside(t, "NVLink", nvlinked, site.JoinsAny)
	own := filepath.Join(cfg.Fleet.Dir, "networks", "net", "own")
	resumed := func(cfg Config) bool {
		t.Helper()
		d := drive(t, cfg)
		defer d.stop()
		return slices.ContainsFunc(d.after(0).Changes, func(e told) bool { return e.Kind == "resumed" })
	}
	goesOn := func(after string, has bool) {
		t.Helper()
		if !resumed(cfg) {
			t.Errorf("after %s the site did not go on", after)
		}
		if _, err := os.Stat(own); (err == nil) != has {
			t.Errorf("after %s the networks have what the first run left: %v", after, err)
		}
	}
	d := drive(t, cfg)
	saved := filepath.Join(filepath.Dir(cfg.Fleet.Dir), "snap")
	if code := d.call("POST", "snapshot", `{"file": "`+saved+`"}`, nil); code != 200 {
		t.Fatalf("a snapshot answered %d", code)
	}
	d.stop()
	if err := os.WriteFile(own, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	goesOn("the first run", true)

	from := cfg
	from.From, from.Networks = saved, nil
	no := new(snapshot.Error)
	if err := Run(t.Context(), from, func(Ready) {}); !errors.As(err, &no) || no.Reason != snapshot.OtherNetworks {
		t.Fatalf("a snapshot with other networks gives %v", err)
	}
	goesOn("a snapshot that was refused", true)

	once := cfg
	once.Keep = false
	refused := func(where string) {
		t.Helper()
		kept := filepath.Join(cfg.Fleet.Dir, "kept")
		b, err := os.ReadFile(kept)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(kept, bytes.Replace(b, []byte("Kept 1 "), []byte("Kept 9 "), 1), 0o600)
		for name, c := range map[string]Config{"that keeps nothing": once, "as a snapshot": from, "that goes on": cfg} {
			ctx, stop := context.WithCancel(t.Context())
			err := Run(ctx, c, func(Ready) { stop() })
			stop()
			if !errors.Is(err, snapshot.ErrKeptVersion) {
				t.Fatalf("a run %s gives %v with a file of another version, want %v", name, err, snapshot.ErrKeptVersion)
			}
		}
		os.WriteFile(kept, b, 0o600)
		if _, err := os.Stat(filepath.Join(cfg.Fleet.Dir, where)); err != nil {
			t.Errorf("a file that cannot be read has cost the networks their files: %v", err)
		}
	}
	refused("networks/net/own")
	if resumed(once) {
		t.Error("a run that keeps nothing went on from the last")
	}
	if _, err := os.Stat(own); err == nil {
		t.Error("a run that keeps nothing has the networks of the last")
	}
	aside, err := filepath.Glob(filepath.Join(cfg.Fleet.Dir, "networks-kept", "*", "net", "own"))
	if err != nil || len(aside) != 1 {
		t.Fatalf("what the last run's networks had is set aside as %q, %v", aside, err)
	}
	refused(strings.TrimPrefix(aside[0], cfg.Fleet.Dir))
	goesOn("a run that keeps nothing", true)

	fresh := cfg
	fresh.Fresh = true
	if resumed(fresh) {
		t.Error("a new beginning went on from the last run")
	}
	goesOn("a new beginning", false)
}

// Nothing is read or written in a directory that another has, or that others can write in.
func TestNothingBeforeTheClaim(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		mode fs.FileMode
		held bool
		want error
	}{"another's": {0o700, true, fleet.ErrDirInUse}, "open to others": {0o777, false, fleet.ErrOpenDir}} {
		t.Run(name, func(t *testing.T) {
			cfg := attaching(t, serveNode(t, fake.Config{}))
			cfg.SiteFile = "/site.yaml"
			elsewhere := filepath.Join(filepath.Dir(cfg.AttachTokens), "elsewhere")
			err := errors.Join(os.Mkdir(cfg.Fleet.Dir, 0o700), os.Symlink(elsewhere, filepath.Join(cfg.Fleet.Dir, "token")),
				os.Chmod(cfg.Fleet.Dir, c.mode))
			if err != nil {
				t.Fatal(err)
			}
			if c.held {
				dir, err := fleet.Claim(t.Context(), clock.Real(), cfg.Fleet.Dir)
				if err != nil {
					t.Fatal(err)
				}
				defer dir.Close()
			}
			if err := Run(t.Context(), cfg, func(Ready) {}); !errors.Is(err, c.want) {
				t.Errorf("it gives %v, want %v", err, c.want)
			}
			if _, err := os.Lstat(elsewhere); err == nil {
				t.Error("it wrote a token to where a link led")
			}
			if in, err := os.ReadDir(cfg.Fleet.Dir); err != nil || len(in) != 1 {
				t.Errorf("it left %v, %v", in, err)
			}
		})
	}
}

// An act that waited may have a password in its body, which goes to whoever may read the event and into no log.
func TestTheLogHasNoBodyOfAnActThatWaited(t *testing.T) {
	t.Parallel()
	cfg := attaching(t, serveNode(t, fake.Config{}))
	cfg.Keep = true
	drive(t, cfg).stop()
	file := filepath.Join(cfg.Fleet.Dir, "kept")
	k, err := snapshot.ReadKept(file)
	if err != nil {
		t.Fatal(err)
	}
	k.Waiting = []reconcile.Waiting{{ID: 7, At: time.Date(2026, 11, 21, 13, 0, 0, 0, time.UTC), Operator: &reconcile.Operator{
		Enclosures: []string{"a"}, Act: "machine-console-write", Body: []byte(`{"text":"an-invented-password"}`)}}}
	if err := snapshot.WriteKept(file, *k); err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	cfg.Log = slog.New(slog.NewTextHandler(&log, nil))
	d := drive(t, cfg)
	told := slices.ContainsFunc(d.after(0).Changes, func(e told) bool {
		return e.Kind == "dropped" && strings.Contains(e.Value, "an-invented-password")
	})
	d.stop()
	if text := log.String(); !told || strings.Contains(text, "password") ||
		!strings.Contains(text, "id=7 act=operator-machine-console-write due=2026-11-21T13:00:00.000Z") {
		t.Errorf("the event has the body: %v, and the log is\n%s", told, text)
	}
}

// The next run may read what is kept once this one lets the directory go, so that is the last thing it does.
func TestTheDirectoryIsLetGoLast(t *testing.T) {
	t.Parallel()
	n := serveNode(t, fake.Config{})
	cfg := attaching(t, n)
	cfg.Keep = true
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var asked atomic.Int32
	n.asked = func(string) {
		if ctx.Err() != nil { // it gets its scale back
			asked.Add(1)
		}
		if _, err := fleet.Claim(context.Background(), clock.Real(), cfg.Fleet.Dir); !errors.Is(err, fleet.ErrDirInUse) {
			t.Errorf("before the end of the run a claim gives %v", err)
		}
	}
	if err := Run(ctx, cfg, func(Ready) { stop() }); err != nil || asked.Load() == 0 {
		t.Errorf("it ended with %v, and asked %d times after that", err, asked.Load())
	}
}

// A run whose last state could not be kept says so by its end.
func TestALastStateThatIsNotKept(t *testing.T) {
	t.Parallel()
	cfg := attaching(t, serveNode(t, fake.Config{}))
	cfg.Keep = true
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	err := Run(ctx, cfg, func(Ready) {
		file := filepath.Join(cfg.Fleet.Dir, "kept")
		for os.Remove(file); os.Mkdir(file, 0o700) != nil; os.Remove(file) { // a save may come between the two
		}
		stop()
	})
	if !errors.Is(err, ErrUnkept) || exitcode.Of(err) != NotUp {
		t.Errorf("it ended with %v, code %d", err, exitcode.Of(err))
	}
}
