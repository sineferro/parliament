// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/files/sealed"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
)

// A snapshot of real nodes brings back the run that it is of, and begins another.
func TestSnapshotOfRealNodes(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	run := runDir(t)
	file := filepath.Join(filepath.Dir(run), "snapshot")
	body := `{"file": "` + file + `"}`
	o, stop := launch(t, run, realSite)
	feed := func(o *operated, more string) {
		t.Helper()
		if status := o.call("POST", "/v0/facts/feed", `{"feed": "whip", `+more+`}`, nil); status != 200 {
			t.Fatalf("the feed's act answered %d", status)
		}
	}
	dark := func(value string) (all []event) {
		for _, name := range []string{"n-1", "n-2", "n-3", "c-1"} {
			all = append(all, event{Kind: "change", Enclosure: name, Key: "node.power", Value: value, Source: source{1}})
		}
		return all
	}
	type status struct {
		Scale float64
		Facts struct{ Feeds map[string]struct{ On bool } }
	}
	is := func(o *operated, what string, on bool, waiting int) {
		t.Helper()
		var s status
		var waits struct{ Entries []struct{ ID int } }
		o.call("GET", "/v0/status", "", &s)
		o.call("GET", "/v0/schedule", "", &waits)
		if s.Scale != 1 || len(waits.Entries) != waiting || s.Facts.Feeds["whip"].On != on {
			t.Errorf("%s the site is %+v, and there wait %+v", what, s, waits)
		}
	}
	feed(o, `"on": false`)
	o.until(dark(reconcile.ACOff)...)
	later := `{"act": "facts-feed", "body": {"feed": "whip", "on": true}, "after": "1h"}`
	if status := o.call("POST", "/v0/schedule/add", later, nil); status != 200 {
		t.Fatalf("the feed's act for later answered %d", status)
	}
	var taken struct{ Doubts []string }
	if status := o.call("POST", "/v0/snapshot", body, &taken); status != 200 {
		t.Fatalf("the snapshot answered %d", status)
	}
	// On a busy machine the feed's loss may have been late.
	restored := event{Kind: "restored", Value: strings.Join(taken.Doubts, " ")}
	is(o, "after a snapshot", false, 1)

	feed(o, `"on": true`)
	o.until(dark("standby")...)
	if status := o.call("POST", "/v0/restore", body, nil); status != 200 {
		t.Fatalf("the restore answered %d", status)
	}
	o.until(append(dark(reconcile.ACOff), restored)...)
	is(o, "after a restore", false, 1)

	var no struct {
		Reason, Detail string
		Enclosures     map[string]string
	}
	otherFormat := `{"file": "` + withAnotherFormat(t, file, "n-2") + `"}`
	if status := o.call("POST", "/v0/restore", otherFormat, &no); status != 409 || no.Reason != "not-restored" ||
		!maps.Equal(no.Enclosures, map[string]string{"n-2": "not-snapshot"}) || !strings.Contains(no.Detail, "of tyto ") {
		t.Errorf("a part that one node does not take answered %d, %+v", status, no)
	}
	is(o, "after that", false, 1)
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}

	o, stop = launch(t, run, realSite, "--from", file)
	is(o, "in a new run", false, 1)
	for _, e := range o.until(restored) {
		if e.Kind == "reasserted" || e.Kind == "refused" {
			t.Errorf("the new run had %+v", e)
		}
	}
	feed(o, `"on": true`)
	o.until(dark("standby")...)
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}

	var stderr bytes.Buffer
	darkSite := filepath.Join(filepath.Dir(run), "dark.yaml")
	os.WriteFile(darkSite, []byte(`apiVersion: parliament/v0
kind: Scenario
steps:
  - {wait: {limit: 1s, machine: {enclosure: "n-{1..3}", keys: {node.power: ac-off}}}}
`), 0o600)
	args := []string{filepath.Join(filepath.Dir(run), "real.yaml"), darkSite, "--tyto", tyto, "--roost", roost,
		"--accounts", accountsBeside(run), "--dir", run, "--from", file}
	if len(taken.Doubts) == 0 {
		runHeld(t, args...)
	} else if code := runMain(t, &stderr, append([]string{"run"}, args...)...); code != int(program.Findings) ||
		!tooBusy.Match(stderr.Bytes()) {
		t.Errorf("a scenario from one with the doubts %v ended with %d and said:\n%s", taken.Doubts, code, &stderr)
	}
	stderr.Reset()
	if code := runMain(t, &stderr, "serve", filepath.Join(filepath.Dir(run), "real.yaml"), "--tyto", tyto, "--roost", roost,
		"--accounts", accountsBeside(run), "--dir", run, "--name", "another", "--from", file); code != int(program.Usage) ||
		!strings.Contains(stderr.String(), "another name") {
		t.Errorf("under another name it ended with %d and said:\n%s", code, &stderr)
	}
}

// withAnotherFormat is the file of a snapshot in which the part of one enclosure is of a format that no tyto writes.
func withAnotherFormat(t *testing.T, file, enclosure string) string {
	t.Helper()
	format := sealed.Format{Program: "parliament", Kind: "Snapshot", Version: 1, Most: 1 << 20}
	body, err := format.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]any
	if err := json.Unmarshal(body, &all); err != nil {
		t.Fatal(err)
	}
	node, _ := all["nodes"].(map[string]any)[enclosure].(map[string]any)
	node["snapshot"].(map[string]any)["format"] = 999
	other := file + "-of-another-format"
	if err := format.New(other, func() ([]byte, error) { return json.Marshal(all) }); err != nil {
		t.Fatal(err)
	}
	return other
}

// One restore takes an attached node back over a change of its firmware level, and ends a node that the snapshot does not have.
func TestRestoreOverALevel(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	body := `{"file": "` + filepath.Join(filepath.Dir(run), "snapshot") + `"}`
	text, tokens, operator, _ := attached(t, run)
	o, stop := launch(t, run, text, "--attach-tokens", tokens)
	x, err := nodeapi.Dial(operator, func() string { return attachedToken })
	if err != nil {
		t.Fatal(err)
	}
	life := func() int {
		t.Helper()
		m, err := x.Machine(o.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return m.Life
	}

	syscall.Kill(pidOf(t, run, "n-1"), syscall.SIGKILL)
	o.until(event{Kind: "lost", Enclosure: "n-1", Value: "exited", Source: source{1}})
	if status := o.call("POST", "/v0/snapshot", body, nil); status != 200 {
		t.Fatalf("the snapshot answered %d", status)
	}
	if status := o.call("POST", "/v0/enclosures/start", `{"enclosure": "n-1"}`, nil); status != 204 {
		t.Fatalf("the restart answered %d", status)
	}
	pid, was := pidOf(t, run, "n-1"), life()
	var gave outcomes
	o.call("POST", "/v0/operator/level", `{"enclosures": ["x-1"], "body": {"bundle": "b2"}}`, &gave)
	o.until(event{Kind: "back", Enclosure: "x-1", Value: "new-life"})
	if why := o.why(); !gave.Enclosures["x-1"].Done || len(why) > 0 {
		t.Errorf("the level gave %+v, and why is %q", gave.Enclosures, why)
	}

	var not map[string]any
	if status := o.call("POST", "/v0/restore", body, &not); status != 200 {
		t.Fatalf("the restore answered %d %v", status, not)
	}
	o.until(event{Kind: "lost", Enclosure: "n-1", Value: "exited", Source: source{2}})
	if now := life(); now != was+2 {
		t.Errorf("the attached node is in life %d, want %d", now, was+2)
	}
	if why := o.why(); !slices.Contains(why, "absent") || slices.Contains(why, "half-restored") || !gone(pid) {
		t.Errorf("after it why is %v, and the node that it ended is gone: %v", why, gone(pid))
	}
	o.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`, nil)
	for _, e := range o.until(event{Kind: "change", Enclosure: "x-1", Key: "node.power", Value: reconcile.ACOff}) {
		if e.Kind == "back" {
			t.Errorf("the attached node was taken up anew: %+v", e)
		}
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}
