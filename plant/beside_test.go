// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/updraft/plantapi"
	"github.com/sineferro/updraft/plantapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/site"
)

// updraftEnv names the program of an updraft, for the tests with a real one beside the site.
const updraftEnv = "PARLIAMENT_UPDRAFT"

// served runs a real updraft, and gives a client of it and what kills it.
func served(t testing.TB, more ...string) (sim *plantapi.Client, address, token string, kill func()) {
	t.Helper()
	return servedAt(t, "unix:"+filepath.Join(t.TempDir(), "s"), nil, more...)
}

// servedAt is served at an address, whose client trusts as says.
func servedAt(t testing.TB, at string, trusts *tls.Config, more ...string) (sim *plantapi.Client, address, token string,
	kill func()) {
	t.Helper()
	program := os.Getenv(updraftEnv)
	if program == "" {
		t.Skip(updraftEnv + " names no updraft")
	}
	cmd := exec.Command(program, append([]string{"serve", "--listen", at}, more...)...)
	var said strings.Builder
	cmd.Stderr, cmd.WaitDelay = &said, time.Minute
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	kill = sync.OnceFunc(func() { cmd.Process.Kill(); cmd.Wait() })
	t.Cleanup(kill)
	var ready struct{ API, Token string }
	if err := json.NewDecoder(out).Decode(&ready); err != nil {
		cmd.Wait()
		t.Fatalf("updraft does not serve: %v, %s", err, said.String())
	}
	go io.Copy(io.Discard, out)
	sim, err = plantapi.Dial(ready.API, func() string { return ready.Token }, trusts)
	if err != nil {
		t.Fatal(err)
	}
	return sim, ready.API, ready.Token, kill
}

// both runs a test with the plant in this process, and with one that moves into a real updraft before its first step.
func both(t *testing.T, name string, test func(t *testing.T, moves func(*rig))) {
	t.Run(name+" embedded", func(t *testing.T) { test(t, func(*rig) {}) })
	t.Run(name+" beside", func(t *testing.T) {
		sim, _, _, _ := served(t, "--driven")
		test(t, func(r *rig) {
			r.dial = func(*Plan) (simulator, error) { return sim, nil }
			r.starts(r.p.Config)
		})
	})
}

// inParts is a real updraft whose hall is worked out by another.
func inParts(t testing.TB) *plantapi.Client {
	t.Helper()
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte("a-token-of-the-test-that-is-long-enough"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, at, _, _ := served(t, "--as-pod", "--token-file", file)
	sim, _, _, _ := served(t, "--driven", "--pod", "hall="+at, "--pod-token-file", file)
	return sim
}

// forms is where the plant may be worked out. late is that what comes of something comes some steps later.
var forms = map[string]struct {
	late bool
	dial func(testing.TB) func(*Plan) (simulator, error) // nil for this process
}{
	"embedded": {},
	"an updraft beside": {dial: func(t testing.TB) func(*Plan) (simulator, error) {
		sim, _, _, _ := served(t, "--driven")
		return func(*Plan) (simulator, error) { return sim, nil }
	}},
	"an updraft in parts": {dial: func(t testing.TB) func(*Plan) (simulator, error) {
		sim := inParts(t)
		return func(*Plan) (simulator, error) { return sim, nil }
	}},
	"the fake": {dial: func(t testing.TB) func(*Plan) (simulator, error) { return (&double{TB: t}).dial }},
	"the fake, stretched": {late: true, dial: func(t testing.TB) func(*Plan) (simulator, error) {
		return (&double{TB: t, stretched: true}).dial
	}},
}

type faked = fake.Plant

// double is the fake of updraft beside the site, and what goes wrong with it.
type double struct {
	testing.TB
	*faked
	stretched bool
	gone      error // that every call gives
	late      int   // how often it is not there yet
	after     error // that the next step gives, though it was done
	steps     []uint64
	saved     int
	asked     atomic.Int32 // the times of WhatIf
}

func (d *double) dial(*Plan) (simulator, error) {
	if d.faked == nil {
		d.restart()
	}
	return d, nil
}

// restart has another run of it that has no plant.
func (d *double) restart() {
	is, err := fake.New(nil, true)
	if err != nil {
		d.Fatal(err)
	}
	if d.stretched {
		is.Stretch()
	}
	d.faked = is
	d.Cleanup(is.Close)
}

func (d *double) Close() {}

func (d *double) Status(ctx context.Context) (plantapi.Status, error) {
	if d.late--; d.late >= 0 {
		return plantapi.Status{}, client.ErrNoAnswer
	}
	if d.gone != nil {
		return plantapi.Status{}, d.gone
	}
	return d.faked.Status(ctx)
}

func (d *double) WhatIf(ctx context.Context, acts ...plantapi.Act) (plantapi.Would, error) {
	d.asked.Add(1)
	return d.faked.WhatIf(ctx, acts...)
}

func (d *double) Snapshot(ctx context.Context) (plantapi.Taken, error) {
	d.saved++
	return d.faked.Snapshot(ctx)
}

func (d *double) Step(ctx context.Context, s plantapi.Step) (plantapi.Stepped, error) {
	if d.gone != nil {
		return plantapi.Stepped{}, d.gone
	}
	d.steps = append(d.steps, s.Number)
	a, err := d.faked.Step(ctx, s)
	if d.after != nil {
		err, d.after = d.after, nil
	}
	return a, err
}

// servers is a hall of 20 that say themselves what they do, two on each feed.
func servers(t testing.TB) (*site.Site, *plantfile.File) { return rowed(t, 1) }

// draws has each of the servers draw so much.
func (r *rig) draws(watts float64) {
	for name := range r.s.Enclosures {
		r.read[name] = facts.Reading{"q:chassis.power": fmt.Sprint(watts), "q:out": fmt.Sprint(watts), "q:speed": "0.5"}
	}
}

// again has the plant found again after it was lost, as Run does.
func (r *rig) found() {
	r.Helper()
	if err := r.p.meet(r.Context()); err != nil {
		r.Fatal(err)
	}
}

func (r *rig) doubles() *double { return r.p.sim.(*double) }

func (r *rig) watts(feed string) float64 { return r.p.Status().Plant.Feeds[feed].Watts }

// What crosses the edge, what the site switches, an act, and a snapshot, wherever the plant is worked out.
func TestThePlantInEachForm(t *testing.T) {
	for name, form := range forms {
		t.Run(name, func(t *testing.T) {
			s, from := servers(t)
			var dial func(*Plan) (simulator, error)
			if form.dial != nil {
				dial = form.dial(t)
			}
			r := rigBeside(t, s, from, dial)
			wait := 2 * time.Second
			if form.late {
				wait = 15 * time.Second
			}
			r.draws(700)
			r.goes(wait)
			if in := r.given["n1-1"]; r.watts("whip-1") != 1400 || len(r.given) != 20 || len(in) == 0 || !(in[0].Value > 10) {
				t.Fatalf("whip-1 gives %v W, and n1-1 was told %+v", r.watts("whip-1"), in)
			}
			r.fact(feed("whip-1", false))
			r.goes(wait)
			if is := r.p.Status().Plant.Feeds; is["whip-1"].Live || r.watts("whip-1") != 0 || !is["whip-2"].Live {
				t.Errorf("the feed that is off gives %v W", r.watts("whip-1"))
			}
			if r.acts != nil {
				t.Errorf("the site did %q", r.acts)
			}
			state, err := r.p.Save(t.Context())
			if form.late {
				if reasonOf(err) == "" {
					t.Errorf("a snapshot that is refused gives %v", err)
				}
			} else if err != nil || !r.suits(state) {
				t.Errorf("its snapshot does not suit it, %v", err)
			}
			r.do("feed/off", "whip-2")
			r.goes(wait)
			if want := []string{`{"feed":{"feed":"whip-2","on":false},"plant":true}`}; !slices.Equal(r.acts, want) {
				t.Errorf("the site did %q, want %q", r.acts, want)
			}
			if form.late {
				return
			}
			undo := r.becomes(state)
			if !r.p.Status().Plant.Feeds["whip-2"].Live {
				t.Error("it is not what it was in the snapshot")
			}
			undo(t.Context())
			if r.p.Status().Plant.Feeds["whip-2"].Live {
				t.Error("it is not what it was before the restore")
			}
			r.goes(wait)
		})
	}
}

// alike says where two values of JSON differ by more than 1e-9 of them.
func alike(at string, a, b any) (where []string) {
	switch a := a.(type) {
	case float64:
		if b, is := b.(float64); !is || math.Abs(a-b) > 1e-9*max(1, math.Abs(a)) {
			return []string{fmt.Sprintf("%s: %v and %v", at, a, b)}
		}
	case map[string]any:
		b, _ := b.(map[string]any)
		for name := range a {
			where = append(where, alike(at+"/"+name, a[name], b[name])...)
		}
		if len(a) != len(b) {
			where = append(where, fmt.Sprintf("%s: %d and %d members", at, len(a), len(b)))
		}
	case []any:
		b, _ := b.([]any)
		if len(a) != len(b) {
			return []string{fmt.Sprintf("%s: %d and %d items", at, len(a), len(b))}
		}
		for i := range a {
			where = append(where, alike(fmt.Sprintf("%s/%d", at, i), a[i], b[i])...)
		}
	default:
		if !reflect.DeepEqual(a, b) {
			return []string{fmt.Sprintf("%s: %v and %v", at, a, b)}
		}
	}
	return where
}

func (r *rig) all() any {
	b, err := json.Marshal(map[string]any{"plant": r.p.Status().Plant, "given": r.given, "acts": r.acts,
		"events": r.kinds(events.Plant), "facts": r.m.State()})
	var all any
	if err == nil {
		err = json.Unmarshal(b, &all)
	}
	if err != nil {
		r.Fatal(err)
	}
	return all
}

// An updraft beside the site, whole or in parts, works out what this process does.
func TestAnUpdraftBesideGivesTheSame(t *testing.T) {
	for _, name := range []string{"an updraft beside", "an updraft in parts"} {
		t.Run(name, func(t *testing.T) {
			made := func(dial func(*Plan) (simulator, error)) *rig {
				s, from := hall(t)
				outsideTrays(s, from)
				capTrays(t, from, 15000)
				return rigBeside(t, s, from, dial)
			}
			own, other := made(nil), made(forms[name].dial(t))
			for i, do := range []func(*rig){
				func(r *rig) { r.says(3000, 2000) },
				func(r *rig) { r.says(4800, 3300) },
				func(r *rig) { r.do("airHandler/off", "hall/unit-1") },
				func(r *rig) { r.fact(loop("facility", facts.LoopLost)) },
				func(r *rig) { r.fact(loop("facility", facts.LoopOK)) },
				func(r *rig) { r.do("breaker/open", "power") },
				func(r *rig) { r.fact(feed("power", true)) },
				func(r *rig) { r.fact(loop("trays", facts.LoopLost)) },
				func(r *rig) { r.fact(loop("trays", facts.LoopOK)) },
			} {
				for _, r := range []*rig{own, other} {
					do(r)
					r.goes(10 * time.Second)
				}
				if where := alike("", own.all(), other.all()); where != nil {
					t.Fatalf("after %d they differ at\n%s", i, strings.Join(where[:min(9, len(where))], "\n"))
				}
			}
			if len(own.acts) == 0 {
				t.Error("nothing came of any of it")
			}
		})
	}
}

// An updraft that is gone leaves the machines what they were told, and has the plant as it was once it is back: with what it had
// at its last snapshot, what was done to it since, and what the site is by now.
func TestAnUpdraftThatComesBack(t *testing.T) {
	gone := errors.New("nobody is there")
	for name, c := range map[string]struct {
		breaks  func(*double)
		returns func(*double)
		why     string
	}{
		"it did not answer": {func(d *double) { d.gone = gone }, func(d *double) { d.gone = nil }, beside.NoAnswer},
		"it began anew":     {(*double).restart, func(*double) {}, beside.OutOfStep},
		"another stepped it": {func(d *double) {
			if _, err := d.faked.Step(d.Context(), plantapi.Step{Number: d.steps[len(d.steps)-1] + 1, Seconds: 5,
				Acts: []plantapi.Act{{Do: "feed/off", Of: "whip-9"}}}); err != nil {
				d.Fatal(err)
			}
		}, func(*double) {}, beside.OutOfStep},
		"it has another token": {func(d *double) { d.gone = &client.Refusal{Status: 403} }, func(d *double) { d.gone = nil },
			beside.Refused},
	} {
		t.Run(name, func(t *testing.T) {
			s, from := servers(t)
			d := &double{TB: t}
			r := rigBeside(t, s, from, d.dial)
			r.draws(700)
			r.goes(2 * time.Second)
			r.do("feed/off", "whip-3")
			r.goes(time.Second)
			r.do("feed/off", "whip-4") // which no snapshot has
			was := maps.Clone(r.given)
			r.given = nil
			c.breaks(d)
			r.now = r.now.Add(time.Second)
			err := r.p.step(t.Context())
			if err == nil {
				t.Fatal("the step is done")
			}
			r.p.lose(err)
			r.p.lose(err)
			if got := r.kinds(events.PlantUnknown); !slices.Equal(got, []string{" " + c.why}) {
				t.Errorf("the log has %q, want %s once", got, c.why)
			}
			if st := r.p.Status(); st.Unknown != c.why || r.now.Sub(st.At) != time.Second ||
				st.Plant.Feeds["whip-1"].Watts != 1400 || !slices.Contains(r.p.Doubts(), events.PlantUnknown) {
				t.Errorf("it is %q as of %v, and doubted for %q", st.Unknown, st.At, r.p.Doubts())
			}
			if r.given != nil || len(was) != 20 {
				t.Errorf("the machines were told %+v", r.given)
			}
			if err := r.p.Do(t.Context(), Act{Do: "feed/off", Of: "whip-5"}); !errors.Is(err, ErrAway) {
				t.Errorf("an act gives %v", err)
			}
			if _, err := r.p.Save(t.Context()); !errors.Is(err, ErrAway) {
				t.Errorf("a snapshot gives %v", err)
			}
			if err := r.p.Suits(t.Context(), nil); !errors.Is(err, ErrAway) {
				t.Errorf("a restore gives %v", err)
			}
			r.fact(feed("whip-1", false))
			c.returns(d)
			r.found()
			r.goes(2 * time.Second)
			is := r.p.Status()
			var dark []string
			for name, f := range is.Plant.Feeds {
				if !f.Live {
					dark = append(dark, name)
				}
			}
			slices.Sort(dark)
			if want := []string{"whip-1", "whip-3", "whip-4"}; is.Unknown != "" || !slices.Equal(dark, want) ||
				len(r.given) != 20 {
				t.Errorf("it is %q, with %q dark, want %q", is.Unknown, dark, want)
			}
		})
	}
}

// A step whose answer was lost was done, and is not done again.
func TestAnAnswerThatIsLost(t *testing.T) {
	s, from := servers(t)
	d := &double{TB: t}
	r := rigBeside(t, s, from, d.dial)
	r.goes(2 * time.Second)
	was := r.p.Status().Plant.Seconds
	d.after = errors.New("the line is cut")
	r.fact(feed("whip-1", false))
	r.now = r.now.Add(time.Second)
	err := r.p.step(t.Context())
	r.p.lose(err)
	r.found()
	if is := r.p.Status(); is.Plant.Seconds != was+1 || !is.At.Equal(r.now) {
		t.Errorf("it is at %v s, want %v", is.Plant.Seconds, was+1)
	}
	r.goes(time.Second)
	if want := []uint64{1, 2, 3, 3, 4}; !slices.Equal(d.steps, want) {
		t.Errorf("it was asked for the steps %d, want %d", d.steps, want)
	}
}

// An act that updraft did and whose answer is lost is taken back, as its caller is told that it came to nothing. One whose caller
// goes away is done, and told of. Of several things an act is done to all or to none.
func TestAnActWhoseAnswerIsLost(t *testing.T) {
	for name, c := range map[string]struct {
		cut  int // the act after which the line is cut, 0 for none
		dark []string
	}{
		"the line is cut": {1, nil}, "the line is cut after the second": {2, nil},
		"the caller goes away": {0, []string{"whip-3", "whip-4"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, from := servers(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			d := &unheard{double: &double{TB: t}, cut: c.cut, leaves: cancel}
			r := rigBeside(t, s, from, func(*Plan) (simulator, error) { d.dial(nil); return d, nil })
			r.goes(time.Second)
			err := r.p.Do(ctx, Act{Do: "feed/off", Of: "whip-{3..4}"})
			told := len(r.kinds(events.PlantAct))
			if c.cut > 0 {
				if !errors.Is(err, ErrAway) || told != 0 {
					t.Fatalf("it gives %v, and is told of %d times", err, told)
				}
				if err = r.p.broken; err == nil {
					t.Fatal("the site goes on with a plant that it does not know")
				}
				r.p.lose(err)
				r.found()
			} else if err != nil || told != 1 {
				t.Fatalf("it gives %v, and is told of %d times", err, told)
			}
			r.goes(time.Second)
			var dark []string
			for name, f := range r.p.Status().Plant.Feeds {
				if !f.Live {
					dark = append(dark, name)
				}
			}
			if slices.Sort(dark); !slices.Equal(dark, c.dark) {
				t.Errorf("dark are %q, want %q", dark, c.dark)
			}
		})
	}
}

// unheard is an updraft whose caller leaves at the first act, and that is not heard after some acts.
type unheard struct {
	*double
	cut, done int
	leaves    func()
}

func (u *unheard) Do(ctx context.Context, a plantapi.Act) (plantapi.Done, error) {
	u.done++
	if u.cut == 0 {
		u.leaves()
	}
	if err := ctx.Err(); err != nil {
		return plantapi.Done{}, err
	}
	is, err := u.double.Do(ctx, a)
	if u.done == u.cut {
		err = client.ErrNoAnswer
	}
	return is, err
}

// Before its first step a site may wait for an updraft that is not there yet, or that has begun anew since it was met.
func TestAwait(t *testing.T) {
	for name, breaks := range map[string]func(*double){
		"it comes late":  func(d *double) { d.late = 2 },
		"it began anew":  (*double).restart,
		"it never comes": func(d *double) { d.late = math.MaxInt },
	} {
		t.Run(name, func(t *testing.T) {
			s, from := servers(t)
			d := &double{TB: t}
			r := rigBeside(t, s, from, d.dial)
			base := clock.NewScaled(nil)
			base.SetScale(100)
			r.p.Base = base
			breaks(d)
			r.p.Await(t.Context())
			comes := d.late < 1000
			if is := r.p.Status().Unknown == ""; is != comes {
				t.Errorf("it is known: %v", is)
			}
			if _, err := r.p.Save(t.Context()); (err == nil) != comes {
				t.Errorf("a snapshot gives %v", err)
			}
		})
	}
}

// A part of an updraft that dies leaves the machines what they were told. Once it is back the plant has what was done meanwhile.
func TestAPartOfAnUpdraftThatDies(t *testing.T) {
	file, at := filepath.Join(t.TempDir(), "token"), "unix:"+filepath.Join(t.TempDir(), "part")
	if err := os.WriteFile(file, []byte("a-token-of-the-test-that-is-long-enough"), 0o600); err != nil {
		t.Fatal(err)
	}
	part := func() func() {
		_, _, _, kill := servedAt(t, at, nil, "--as-pod", "--token-file", file)
		return kill
	}
	kill := part()
	sim, _, _, _ := served(t, "--driven", "--pod", "hall="+at, "--pod-token-file", file)
	s, from := servers(t)
	r := rigBeside(t, s, from, func(*Plan) (simulator, error) { return sim, nil })
	r.draws(700)
	r.goes(3 * time.Second)
	kill()
	r.draws(900)
	r.fact(feed("whip-1", false))
	r.goes(5 * time.Second)
	is := r.p.Status()
	if why := r.p.Doubts(); !slices.Equal(why, []string{Old}) {
		t.Errorf("the run is in doubt as %q", why)
	}
	if len(is.Old) != 1 || is.Old[0].Pod != "hall" || !slices.Contains(is.Old[0].Things, "enclosure n1-1") {
		t.Errorf("what is old is %+v", is.Old)
	}
	if is.Unknown != "" || is.Plant.Feeds["whip-1"].Live || !is.Plant.Feeds["whip-2"].Live || len(r.given) != 20 ||
		r.acts != nil {
		t.Errorf("it is %q, whip-1 is live %v, %d machines are told, and the site did %q", is.Unknown,
			is.Plant.Feeds["whip-1"].Live, len(r.given), r.acts)
	}
	os.Remove(strings.TrimPrefix(at, "unix:")) // which one that was killed leaves
	part()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	for after := uint64(0); len(r.p.Status().Old) > 0; r.goes(time.Second) {
		c, err := sim.Changes(ctx, after, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		after = c.Seq
	}
	r.goes(5 * time.Second)
	if why := r.p.Doubts(); why != nil {
		t.Errorf("once it is back the run is in doubt as %q", why)
	}
	if is = r.p.Status(); is.Plant.Feeds["whip-1"].Live || r.watts("whip-2") != 1800 || r.kinds(events.PlantUnknown) != nil {
		t.Errorf("once it is back whip-1 is live %v, and whip-2 gives %v W", is.Plant.Feeds["whip-1"].Live, r.watts("whip-2"))
	}
}

// secured is the files of a certificate for 127.0.0.1 that signs itself, and of its key.
func secured(t *testing.T) (cert, key string) {
	t.Helper()
	own, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	is := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	signed, err := x509.CreateCertificate(rand.Reader, is, is, own.Public(), own)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(own)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key = filepath.Join(dir, "cert"), filepath.Join(dir, "key")
	for file, b := range map[string]*pem.Block{cert: {Type: "CERTIFICATE", Bytes: signed},
		key: {Type: "PRIVATE KEY", Bytes: private}} {
		if err := os.WriteFile(file, pem.EncodeToMemory(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cert, key
}

// An updraft over https is taken by the CA that the settings name, and by no other.
func TestAnUpdraftOverHTTPS(t *testing.T) {
	cert, key := secured(t)
	other, _ := secured(t)
	_, address, token, _ := servedAt(t, "127.0.0.1:0", &tls.Config{}, "--driven", "--cert", cert, "--key", key)
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	for ca, why := range map[string]string{cert: "", other: beside.NoAnswer, "": beside.NoAnswer} {
		s, from := servers(t)
		r := rigOf(t, s, from)
		c := r.p.Config
		c.Base, c.Beside = clock.Real(), &beside.Place{Settings: beside.Settings{Address: address, TokenFile: file, CA: ca}}
		r.starts(c)
		if is := r.p.Status(); is.Unknown != why {
			t.Errorf("by %q it is %q, want %q", ca, is.Unknown, why)
		}
		if why == "" {
			r.draws(700)
			r.goes(2 * time.Second)
			if r.watts("whip-1") != 1400 {
				t.Errorf("whip-1 gives %v W", r.watts("whip-1"))
			}
		}
	}
}

// An updraft that goes by its own time takes no steps.
func TestAFreeUpdraft(t *testing.T) {
	s, from := servers(t)
	free, err := fake.New(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer free.Close()
	r := rigBeside(t, s, from, func(*Plan) (simulator, error) { return &double{TB: t, faked: free}, nil })
	if is := r.p.Status(); is.Unknown != driven.Free || len(is.Plant.Devices) != 20 {
		t.Errorf("it is %q, with %d devices", is.Unknown, len(is.Plant.Devices))
	}
}

// A restore that fails after the plant's part has the plant be as before, also where updraft is gone by then.
func TestARestoreThatIsUndoneWithoutAnUpdraft(t *testing.T) {
	for _, known := range []bool{false, true} { // that it is gone
		s, from := servers(t)
		d := &double{TB: t}
		r := rigBeside(t, s, from, d.dial)
		r.goes(time.Second)
		state := r.saves()
		r.do("feed/off", "whip-3")
		r.goes(time.Second)
		undo := r.becomes(state)
		r.p.sim = &lost{d}
		if known {
			r.p.lose(errors.New("nobody is there"))
		}
		undo(t.Context())
		if !known {
			r.p.lose(errors.New("nobody is there"))
		}
		r.found()
		r.goes(time.Second)
		if r.p.Status().Plant.Feeds["whip-3"].Live {
			t.Errorf("known %v: the plant is that of the snapshot", known)
		}
	}
}

// A restore that fails is taken back in time, also while something else that updraft is asked hangs. The plant of before is there
// once that is over, and no step is done to that of the snapshot.
func TestARestoreThatIsUndoneWhileUpdraftHangs(t *testing.T) {
	s, from := servers(t)
	d := &double{TB: t}
	r := rigBeside(t, s, from, d.dial)
	r.goes(time.Second)
	state := r.saves()
	r.do("feed/off", "whip-3")
	r.goes(time.Second)
	undo := r.becomes(state)
	if err := r.p.turn.Take(t.Context()); err != nil { // as a question that hangs does
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	undo(ctx)
	r.p.turn.Give()
	for r.p.turn.Take(t.Context()) == nil {
		broken := r.p.broken
		if r.p.turn.Give(); broken != nil {
			break
		}
		runtime.Gosched()
	}
	r.now = r.now.Add(time.Second)
	err := r.p.step(t.Context())
	if err == nil {
		t.Fatal("it goes on with the plant of the snapshot")
	}
	r.p.lose(err)
	r.found()
	r.goes(time.Second)
	if r.p.Status().Plant.Feeds["whip-3"].Live {
		t.Error("the plant is that of the snapshot")
	}
}

// One that is lost in the middle of a restore has the plant of before once it is back, and after one that was done that of the
// snapshot.
func TestAnUpdraftThatIsLostAroundARestore(t *testing.T) {
	for _, done := range []bool{false, true} {
		s, from := servers(t)
		d := &double{TB: t}
		r := rigBeside(t, s, from, d.dial)
		r.goes(time.Second)
		state := r.saves()
		r.do("feed/off", "whip-3")
		r.goes(time.Second)
		if done {
			r.becomes(state)
		} else {
			r.p.sim = &lost{d}
			if _, err := r.p.Become(t.Context(), state); !errors.Is(err, ErrAway) {
				t.Errorf("the restore gives %v", err)
			}
			if err := r.p.steps(t.Context()); err == nil {
				t.Error("it goes on with what it may have become")
			}
		}
		d.restart()
		r.p.lose(beside.ErrRestarted)
		r.found()
		r.goes(time.Second)
		if live := r.p.Status().Plant.Feeds["whip-3"].Live; live != done {
			t.Errorf("restored %v: the feed is live %v", done, live)
		}
	}
}

// A restore that updraft does not answer leaves the plant as it was at that moment, and not as it was saved last.
func TestARestoreThatIsRefusedLosesNoTime(t *testing.T) {
	s, from := servers(t)
	d := &double{TB: t}
	r := rigBeside(t, s, from, d.dial)
	r.goes(time.Second)
	state := r.saves()
	r.goes(20 * time.Second)
	was := r.p.Status().Plant.Seconds
	r.p.sim = &lost{d}
	if _, err := r.p.Become(t.Context(), state); !errors.Is(err, ErrAway) {
		t.Errorf("the restore gives %v", err)
	}
	r.p.lose(r.p.broken)
	r.found()
	if is := r.p.Status().Plant.Seconds; is != was {
		t.Errorf("the plant was at %v s, and is at %v", was, is)
	}
}

// What may have an act whose caller was told that it came to nothing is in no snapshot, and becomes none.
func TestNoSnapshotOfAPlantThatIsNotKnown(t *testing.T) {
	s, from := servers(t)
	d := &unheard{double: &double{TB: t}, cut: 1, leaves: func() {}}
	r := rigBeside(t, s, from, func(*Plan) (simulator, error) { d.dial(nil); return d, nil })
	r.goes(time.Second)
	state := r.saves()
	if err := r.p.Do(t.Context(), Act{Do: "feed/off", Of: "whip-3"}); !errors.Is(err, ErrAway) {
		t.Fatalf("the act gives %v", err)
	}
	_, err := r.p.Save(t.Context())
	if _, as := r.p.Become(t.Context(), state); !errors.Is(err, ErrAway) || !errors.Is(as, ErrAway) {
		t.Errorf("a snapshot gives %v, and a restore %v", err, as)
	}
}

// No act is done to a plant that is to be replaced, or that may be put back.
func TestAnActDuringARestore(t *testing.T) {
	s, from := servers(t)
	r := rigOf(t, s, from)
	restoring := true
	r.p.Restoring = func() bool { return restoring }
	act := Act{Do: "feed/off", Of: "whip-3"}
	if err := r.p.Do(t.Context(), act); err != ErrRestoring || len(r.kinds(events.PlantAct)) > 0 {
		t.Errorf("it gives %v, and is told of as %q", err, r.kinds(events.PlantAct))
	}
	restoring = false
	if err := r.p.Do(t.Context(), act); err != nil {
		t.Errorf("after that it gives %v", err)
	}
}

// While no step is due updraft hears that the site is there, and the site finds out whether it is.
func TestABeat(t *testing.T) {
	s, from := servers(t)
	d := &double{TB: t}
	r := rigBeside(t, s, from, d.dial)
	d.restart()
	if why := beside.Why(r.p.beat(t.Context())); why != beside.OutOfStep {
		t.Errorf("before any step one that began anew is %s", why)
	}
	r.found()
	r.goes(2 * time.Second)
	d.steps = nil
	if err := r.p.beat(t.Context()); err != nil || !slices.Equal(d.steps, []uint64{2}) {
		t.Errorf("a beat asks for %d, %v", d.steps, err)
	}
	r.goes(time.Second)
	if is := r.p.Status().Plant.Seconds; is != 3 {
		t.Errorf("after 3 steps and a beat it is at %v s", is)
	}
}

// Without anything that happens it is asked for a snapshot now and then, and not at each step.
func TestHowOftenAnUpdraftIsSaved(t *testing.T) {
	s, from := servers(t)
	d := &double{TB: t}
	r := rigBeside(t, s, from, d.dial)
	base := clock.NewDriven(time.Now().Add(time.Hour))
	r.p.Base = base
	r.goes(time.Second)
	was := d.saved
	r.goes(5 * time.Second)
	if d.saved != was {
		t.Errorf("it is asked for %d snapshots in 5 steps", d.saved-was)
	}
	base.Advance(keeping)
	r.goes(time.Second)
	if d.saved != was+1 {
		t.Errorf("it is asked for %d snapshots after %v", d.saved-was, keeping)
	}
}

// lost is an updraft that takes no snapshot back, as it is gone.
type lost struct{ *double }

func (*lost) Restore(context.Context, []byte) error { return errors.New("nobody is there") }

// slow is a simulator that answers nothing until go is closed.
type slow struct {
	*double
	goes  chan struct{}
	in    chan struct{}
	hangs atomic.Bool // what is shown, too
}

func (s *slow) Plant(ctx context.Context) (plantapi.Plant, error) {
	if s.hangs.Load() {
		s.in <- struct{}{}
		<-ctx.Done()
		return plantapi.Plant{}, ctx.Err()
	}
	return s.faked.Plant(ctx)
}

func (s *slow) Step(ctx context.Context, step plantapi.Step) (plantapi.Stepped, error) {
	s.in <- struct{}{}
	select {
	case <-s.goes:
		return s.double.Step(ctx, step)
	case <-ctx.Done():
		return plantapi.Stepped{}, ctx.Err()
	}
}

// While a step hangs the site is asked for nothing, what is kept and how the plant is can be had, and a snapshot gives up
// in time.
func TestAStepThatHangs(t *testing.T) {
	s, from := servers(t)
	d := &slow{double: &double{TB: t}, goes: make(chan struct{}), in: make(chan struct{}, 9)}
	base := clock.NewDriven(time.Unix(0, 0))
	r := rigBeside(t, s, from, func(*Plan) (simulator, error) { d.dial(nil); return d, nil })
	r.p.Base = base
	over := make(chan error, 1)
	r.now = r.now.Add(time.Second)
	go func() { over <- r.p.step(t.Context()) }()
	<-d.in
	if len(r.p.Keep()) == 0 || r.p.Status().Unknown != "" {
		t.Error("it cannot be kept or shown")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.p.Save(ctx); !errors.Is(err, ErrAway) {
		t.Errorf("a snapshot gives %v", err)
	}
	r.p.runs, r.now = true, r.now.Add(lateSteps*time.Second)
	if !r.p.Status().Late {
		t.Error("nothing says that it is late")
	}
	d.hangs.Store(true)
	shown := make(chan Status)
	go func() { shown <- r.p.Status() }()
	<-d.in
	base.Advance(showing)
	if is := <-shown; len(is.Plant.Devices) != 20 {
		t.Errorf("one that does not answer shows %d devices", len(is.Plant.Devices))
	}
	base.Advance(answering)
	if err := <-over; beside.Why(err) != beside.NoAnswer {
		t.Errorf("the step ends with %v", err)
	}
}

// The next run of a site finds its plant in the updraft that went on, and gives one that began anew what was kept.
func TestTheNextRunWithAnUpdraft(t *testing.T) {
	for _, restarts := range []bool{false, true} {
		s, from := servers(t)
		d := &double{TB: t}
		r := rigBeside(t, s, from, d.dial)
		r.do("feed/off", "whip-3")
		r.goes(2 * time.Second)
		r.do("feed/off", "whip-4")
		kept := r.p.Keep()
		if restarts {
			d.restart()
		}
		c := r.p.Config
		c.Kept = kept
		var err error
		if r.p, err = New(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		r.goes(time.Second)
		want := 3.
		if restarts {
			want = 2 // as its last snapshot is of the step before
		}
		if is := r.p.Status().Plant; is.Feeds["whip-3"].Live || is.Feeds["whip-4"].Live || is.Seconds != want {
			t.Errorf("anew %v: after %v s the feeds are %v and %v", restarts, is.Seconds, is.Feeds["whip-3"].Live,
				is.Feeds["whip-4"].Live)
		}
	}
}

// What is asked while nothing happens is a step a time, however much is dark.
func TestWhatAnUpdraftIsAsked(t *testing.T) {
	s, from := servers(t)
	d := &double{TB: t}
	r := rigBeside(t, s, from, d.dial)
	for i := range 5 {
		r.fact(feed(fmt.Sprintf("whip-%d", i+1), false))
	}
	r.goes(2 * time.Second)
	if n := d.asked.Load(); n < 6 {
		t.Errorf("it was asked %d times what would be", n)
	}
	d.asked.Store(0)
	d.steps = nil
	r.goes(10 * time.Second)
	if n := d.asked.Load(); n != 0 || len(d.steps) != 10 {
		t.Errorf("in 10 steps it was asked for %d, and %d times what would be", len(d.steps), n)
	}
}
