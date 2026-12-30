// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
)

const realSite = `apiVersion: parliament/v0
kind: Site
clock: {scale: 1, start: 2030-01-01T00:00:00Z}
places: {r1: {kind: rack}}
kinds:
  tray: {platform: levels, bundle: b1, feed: feed-a}
  dated: {platform: counted, bundle: b1, feed: feed-a}
feeds: {whip: {at: r1}}
enclosures:
  "n-{1..3}": {kind: tray, at: "r1/{1..3}", feeds: {from: [whip]}}
  c-1: {kind: dated, at: r1/4, feeds: {from: [whip]}}
`

// shown is a clock of a BMC as the API gives it.
type shown struct {
	Enclosure, Controller, Now, Reason string
	Ahead                              duration.Duration
}

// A site of real nodes, served by the command itself and run by its operator.
func TestRealNodes(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	o, stop := launch(t, run, realSite)
	pids := map[string]int{}
	for _, name := range []string{"n-1", "n-2", "n-3", "c-1"} {
		pids[name] = pidOf(t, run, name)
	}
	if why := o.why(); len(why) != 0 {
		t.Errorf("once it is ready why is %v", why)
	}

	power := func(value string) (all []event) {
		for name := range pids {
			all = append(all, event{Kind: "change", Enclosure: name, Key: "node.power", Value: value, Source: source{1}})
		}
		return all
	}
	var clocks []shown
	first := func() string {
		var got struct{ Clocks []shown }
		o.call("GET", "/v0/controller/clocks", "", &got)
		clocks = got.Clocks
		if len(clocks) != 4 || clocks[0].Enclosure != "c-1" || clocks[1].Reason == "" {
			t.Fatalf("the clocks are %+v", clocks)
		}
		return clocks[0].Reason
	}
	if first() != "" || clocks[0].Controller != "1" {
		t.Errorf("c-1 shows %+v", clocks[0])
	}
	if clocks[0].Ahead.Duration > -24*time.Hour {
		t.Errorf("c-1 goes by the wall and is ahead %v of a site in 2030", clocks[0].Ahead)
	}
	if status := o.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`, nil); status != 200 {
		t.Fatalf("the feed's loss answered %d", status)
	}
	o.until(power(reconcile.ACOff)...)
	if got := first(); got != "no-answer" {
		t.Errorf("without AC c-1 shows %+v", clocks[0])
	}
	o.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": true}`, nil)
	o.until(power("standby")...)

	var now struct{ Scale float64 }
	if status := o.call("POST", "/v0/clock/scale", `{"scale": 5}`, &now); status != 200 || now.Scale != 5 {
		t.Errorf("the scale's change answered %d %+v", status, now)
	}

	// A node that hangs is told of once, although the change of scale finds it out before the keeper does.
	syscall.Kill(pids["n-2"], syscall.SIGSTOP)
	o.call("POST", "/v0/clock/scale", `{"scale": 2}`, nil)
	read := o.until(event{Kind: "lost", Enclosure: "n-2"})
	if why := o.why(); !slices.Contains(why, "lost") {
		t.Errorf("with n-2 lost why is %v", why)
	}
	syscall.Kill(pids["n-2"], syscall.SIGCONT)
	read = append(read, o.until(event{Kind: "back", Enclosure: "n-2"})...)
	if n := len(slices.DeleteFunc(read, func(e event) bool { return e.Kind != "lost" })); n != 1 {
		t.Errorf("it was told lost %d times", n)
	}

	// One that hangs for good is replaced, which a signal to end does not do.
	syscall.Kill(pids["n-2"], syscall.SIGSTOP)
	o.until(event{Kind: "lost", Enclosure: "n-2"})
	if status := o.call("POST", "/v0/enclosures/start", `{"enclosure": "n-2"}`, nil); status != 204 {
		t.Errorf("the start of a node that hangs answered %d", status)
	}
	o.until(event{Kind: "back", Enclosure: "n-2", Value: "new-run", Source: source{2}})
	pids["n-2 again"] = pidOf(t, run, "n-2")

	syscall.Kill(pids["n-3"], syscall.SIGKILL)
	o.until(event{Kind: "lost", Enclosure: "n-3", Value: "exited", Source: source{1}})
	if why := o.why(); !slices.Contains(why, "absent") {
		t.Errorf("with n-3 killed why is %v", why)
	}
	if status := o.call("POST", "/v0/enclosures/start", `{"enclosure": "n-1"}`, nil); status != 204 {
		t.Errorf("the start of a node that runs answered %d", status)
	}
	if status := o.call("POST", "/v0/enclosures/start", `{"enclosure": "n-3"}`, nil); status != 204 {
		t.Errorf("the start answered %d", status)
	}
	o.until(event{Kind: "back", Enclosure: "n-3", Value: "new-run", Source: source{2}})
	if why := o.why(); slices.Contains(why, "absent") || slices.Contains(why, "lost") {
		t.Errorf("with all nodes back why is %v", why)
	}
	pids["n-3 again"] = pidOf(t, run, "n-3")

	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
	for name, pid := range pids {
		if !gone(pid) {
			t.Errorf("%s is still there as %d", name, pid)
		}
	}
}

// standing starts a node that is not parliament's, at an operator address beside the run directory. It ends with the test.
func standing(t *testing.T, run, name, platform string, more ...string) (operator string, node *exec.Cmd) {
	t.Helper()
	tyto, roost := realnode.Need(t)
	socket := filepath.Join(filepath.Dir(run), name)
	os.Remove(socket) // one that a killed node left
	operator = "unix:" + socket
	node = exec.CommandContext(t.Context(), tyto, append([]string{"serve", "--roost", roost, "--platform", platform, "--bundle",
		"b1", "--accounts", accountsBeside(run), "--addr", "127.0.0.1:0", "--admin-addr", operator}, more...)...)
	node.Env = append(os.Environ(), "TYTO_ADMIN_TOKEN="+attachedToken)
	stdout, err := node.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := node.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { node.Process.Kill(); node.Wait() })
	for lines := bufio.NewReader(stdout); ; {
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatalf("the node to attach is not up: %v", err)
		}
		if strings.HasPrefix(line, "admin ") {
			return operator, node
		}
	}
}

// attached is a site of which one node runs already, with what launch needs to attach it.
func attached(t *testing.T, run string, more ...string) (text, tokens, operator string, node *exec.Cmd) {
	t.Helper()
	operator, node = standing(t, run, "x", "levels", more...)
	tokens = filepath.Join(filepath.Dir(run), "tokens")
	os.WriteFile(tokens, []byte("x-1: "+attachedToken+"\n"), 0o600)
	text = strings.Replace(realSite, "c-1: {kind: dated,", `x-1: {kind: tray, attach: "`+operator+`",`, 1)
	return text, tokens, operator, node
}

const attachedToken = "a-token-of-the-node"

// Where an operator has a node that hangs replaced, and the new one does not start, it is tried for as one that ended by itself.
func TestRestartAfterAReplacementThatFailed(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	o, stop := launch(t, run, realSite, "--restart")
	syscall.Kill(pidOf(t, run, "n-1"), syscall.SIGSTOP)
	o.until(event{Kind: "lost", Enclosure: "n-1"})
	log := filepath.Join(run, "n-1.log")
	if err := errors.Join(os.Remove(log), os.Mkdir(log, 0o700)); err != nil { // so that none starts
		t.Fatal(err)
	}
	if status := o.call("POST", "/v0/enclosures/start", `{"enclosure": "n-1"}`, nil); status != 502 {
		t.Errorf("a start that fails answered %d", status)
	}
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	o.until(event{Kind: "back", Enclosure: "n-1", Value: "new-run", Source: source{2}})
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}

// A node that parliament started comes back by itself where that is asked for, and one that it did not start outlives it.
func TestRestartAndAttach(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	text, tokens, operator, node := attached(t, run)
	text = strings.Replace(text, "scale: 1,", "scale: 3,", 1)
	o, stop := launch(t, run, text, "--restart", "--attach-tokens", tokens)
	if why := o.why(); len(why) != 0 {
		t.Errorf("with a node attached why is %v", why)
	}
	if status := o.call("POST", "/v0/enclosures/start", `{"enclosure": "x-1"}`, nil); status != 204 {
		t.Errorf("the start of an attached node that runs answered %d", status)
	}
	var got struct{ Clocks []shown }
	o.call("GET", "/v0/controller/clocks", "", &got)
	if !slices.ContainsFunc(got.Clocks, func(c shown) bool {
		return c.Enclosure == "x-1" && c.Controller == "bmc" && c.Now != "" && c.Reason == ""
	}) {
		t.Errorf("the attached node's clock is not among %+v", got.Clocks)
	}
	syscall.Kill(pidOf(t, run, "n-1"), syscall.SIGKILL)
	o.until(event{Kind: "lost", Enclosure: "n-1", Value: "exited", Source: source{1}},
		event{Kind: "back", Enclosure: "n-1", Value: "new-run", Source: source{2}})
	if why := o.why(); !slices.Contains(why, "new-run") {
		t.Errorf("after a node was started again why is %v", why)
	}
	o.accept()
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
	o, stop = launch(t, run, text, "--attach-tokens", tokens)
	var next keptStatus
	o.call("GET", "/v0/status", "", &next)
	next.unhurried()
	if all := next.Enclosures; !slices.Equal(next.Why, []string{"new-run"}) || !all["n-1"].NewRun || all["x-1"].NewRun {
		t.Errorf("in the next run it is %+v", next)
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
	o, stop = launch(t, run, text, "--attach-tokens", tokens, "--fresh")
	if why := o.why(); len(why) != 0 {
		t.Errorf("begun anew why is %v", why)
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
	if gone(node.Process.Pid) {
		t.Error("the attached node was stopped")
	}
	x, err := nodeapi.Dial(operator, func() string { return attachedToken })
	if err != nil {
		t.Fatal(err)
	}
	if c, err := x.Clock(t.Context()); err != nil || c.Scale != 1 {
		t.Errorf("the attached node goes on at %v, %v; want the scale that it came with", c.Scale, err)
	}
}

// A node with a seed of its own has the same one after it was started again, and has lost its state all the same.
func TestAttachedNodeWithASeed(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	seed := []string{"--seed", "0a1b2c3d"}
	text, tokens, _, node := attached(t, run, seed...)
	o, stop := launch(t, run, text, "--attach-tokens", tokens)
	if why := o.why(); len(why) != 0 {
		t.Errorf("with a node attached why is %v", why)
	}
	o.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`, nil)
	o.until(event{Kind: "change", Enclosure: "x-1", Key: "node.power", Value: "ac-off"})
	node.Process.Kill()
	node.Wait()
	standing(t, run, "x", "levels", seed...)
	o.until(event{Kind: "back", Enclosure: "x-1", Value: "new-run"})
	o.until(event{Kind: "change", Enclosure: "x-1", Key: "node.power", Value: "ac-off"}) // the facts, once more
	if why := o.why(); !slices.Contains(why, "new-run") {
		t.Errorf("after it was started again why is %v", why)
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}

// The nodes that parliament started end when it is killed, and the next run in the directory begins with new ones.
func TestNodesEndWithAKilledParliament(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	names := []string{"n-1", "n-2", "n-3", "c-1"}
	o, _ := launch(t, run, realSite)
	var last []int
	for _, name := range names {
		last = append(last, pidOf(t, run, name))
	}
	o.kill()
	_, stop := launch(t, run, realSite)
	for i, pid := range last {
		if !gone(pid) {
			t.Errorf("%s of the run that was killed still runs", names[i])
		}
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}

// What a site was is still so after parliament was killed, and what a node lost with its run is told until somebody accepts it.
func TestNothingIsLostInSilence(t *testing.T) {
	t.Parallel()
	run := runDir(t)
	text, tokens := cardSite, filepath.Join(filepath.Dir(run), "tokens")
	os.WriteFile(tokens, []byte("n-1: "+attachedToken+"\nn-2: "+attachedToken+"\nn-3: "+attachedToken+"\n"), 0o600)
	var nodes []*exec.Cmd
	var apis []*nodeapi.Client
	text = strings.Replace(text, `"n-{1..3}": {`, `"n-{1..3}": {attach: "unix:`+filepath.Dir(run)+`/n-{1..3}", `, 1)
	for _, name := range []string{"n-1", "n-2", "n-3"} {
		operator, node := standing(t, run, name, "media")
		api, err := nodeapi.Dial(operator, func() string { return attachedToken })
		if err != nil {
			t.Fatal(err)
		}
		nodes, apis = append(nodes, node), append(apis, api)
	}
	const pulled = "host.cable.Eth0"
	was := func(o *operated, what string) (s keptStatus) {
		o.Helper()
		o.call("GET", "/v0/status", "", &s)
		b, _ := json.Marshal(s)
		o.Logf("%s: %s", what, b)
		s.unhurried()
		return s
	}
	serve := func() *operated {
		o, _ := launch(t, run, text, "--attach-tokens", tokens)
		return o
	}
	o := serve()
	if s := was(o, "at first"); !s.Valid {
		t.Errorf("at first it is not valid")
	}
	if status := o.call("POST", "/v0/facts/path", `{"path": "cable", "out": true}`, nil); status != 200 {
		t.Fatalf("the cable's act answered %d", status)
	}
	o.until(event{Kind: "change", Enclosure: "n-1", Key: pulled, Value: "cable-out"},
		event{Kind: "change", Enclosure: "n-2", Key: pulled, Value: "cable-out"})
	var before []nodeapi.Machine
	for _, api := range apis {
		m, err := api.Machine(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		before = append(before, m)
	}
	o.kill()
	o = serve()
	s := was(o, "after a kill of parliament")
	if !s.Facts.Paths["cable"].Out || !slices.Equal(s.Why, []string{"cut-short"}) {
		t.Error("after a kill of parliament the cable is not out, or why is another")
	}
	for i, api := range apis {
		c, err := api.Changes(t.Context(), before[i].Seq)
		if err != nil || !c.Whole {
			t.Fatal(c, err)
		}
		if slices.ContainsFunc(c.Changes, func(c nodeapi.Change) bool { return c.Key == pulled }) {
			t.Errorf("node %d had its cable changed: %+v", i+1, c.Changes)
		}
	}
	o.accept()

	button := nodeapi.Act{Name: "machine-button", Body: map[string]string{"computer": "host"}}
	if err := apis[2].Do(t.Context(), button); err != nil {
		t.Fatal(err)
	}
	o.until(event{Kind: "change", Enclosure: "n-3", Key: "host.power", Value: "off"})
	nodes[2].Process.Kill()
	nodes[2].Wait()
	standing(t, run, "n-3", "media")
	o.until(event{Kind: "back", Enclosure: "n-3", Value: "new-run"})
	s = was(o, "after a node's new run")
	if s.Valid || !slices.Equal(s.Why, []string{"new-run"}) || !s.Enclosures["n-3"].NewRun || s.Enclosures["n-1"].NewRun {
		t.Error("the new run is not told of")
	}
	o.accept()
	if s = was(o, "after it was accepted"); !s.Valid || s.Enclosures["n-3"].NewRun {
		t.Error("what was accepted still holds")
	}
}

type keptStatus struct {
	Run        string
	Seq        uint64
	Valid      bool
	Why        []string
	WhyBefore  []string `json:",omitempty"`
	Facts      struct{ Paths map[string]struct{ Out bool } }
	Enclosures map[string]struct{ NewRun bool }
}

// unhurried leaves out that an act was late, as it may be on a busy machine.
func (s *keptStatus) unhurried() {
	s.Why = slices.DeleteFunc(s.Why, func(word string) bool { return word == "late" })
	s.Valid = len(s.Why) == 0
}

// accept has the operator take the site as it is.
func (o *operated) accept() {
	o.Helper()
	var s keptStatus
	o.call("GET", "/v0/status", "", &s)
	var is keptStatus
	body := fmt.Sprintf(`{"run": %q, "seq": %d}`, s.Run, s.Seq)
	if status := o.call("POST", "/v0/accept", body, &is); status != 200 {
		o.Errorf("accepting it answered %d", status)
	}
	if is.unhurried(); !is.Valid {
		o.Errorf("once it was accepted why is %v", is.Why)
	}
}
