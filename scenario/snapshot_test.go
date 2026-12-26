// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/nodeapi/fake"
)

func TestReadSnapshots(t *testing.T) {
	s, err := Read(strings.NewReader(steps("snapshot: all-up", "restore: all-up", "{name: all-up, restore: all-up}",
		"changes: {since: all-up, order: [{kind: fact}, {kind: network}]}")))
	if err != nil {
		t.Fatal(err)
	}
	want := []step{{"", take("all-up")}, {"", restore("all-up")}, {"all-up", restore("all-up")}}
	if !reflect.DeepEqual(s.steps[:3], want) {
		t.Errorf("read %+v\nwant %+v", s.steps[:3], want)
	}
}

// TestRestore has a second run in the same directory take its snapshot anew.
func TestRestore(t *testing.T) {
	d := newDemo(t)
	for range 2 {
		err := d.run(steps("clock-scale: {scale: 10}", `facts-feed: {feed: whip-1, on: false, after: 9h}`, "snapshot: up",
			`facts-feed: {feed: "whip-{1..2}", on: false}`,
			`no-answer: {enclosure: "tray-{1..2}"}`,
			`facts-feed: {feed: "whip-{1..2}", on: true, after: 1h}`,
			"restore: up",
			`request: {enclosure: "tray-{1..2}", path: /redfish/v1/Systems/host, expect: {at: {/PowerState: "On"}}}`))
		if err != nil {
			t.Fatal(err)
		}
		d.holds("tray-1", fake.HostPower, "on")
		if len(d.waiting) != 1 || d.scale != 10 {
			t.Errorf("the scale is %v and waiting are %+v, want 10 and the act of before the snapshot", d.scale, d.waiting)
		}
		d.waiting = nil
	}
	if left, _ := filepath.Glob(d.cfg.Dir + "/*"); len(left) != 1 || left[0] != filepath.Join(d.cfg.Dir, "up.snapshot") {
		t.Errorf("the run directory holds %q, want the one snapshot", left)
	}
}

func refuse(path, body string, times int) func(*demo) {
	return func(d *demo) {
		d.intercept = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.HasSuffix(r.URL.Path, path) || times == 0 {
				return false
			}
			times--
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(body))
			return true
		}
	}
}

func TestSnapshotsRefused(t *testing.T) {
	for _, c := range []failing{
		{"a snapshot", 0, ErrRefused, "snapshot up taken", "no-snapshot at sw-1: too-big, tray-1: no-answer",
			refuse("/snapshot", `{"reason": "no-snapshot", "enclosures": {"tray-1": "no-answer", "sw-1": "too-big"}}`, 1),
			[]string{"snapshot: up"}},
		{"a restore", 1, ErrRefused, "snapshot up restored", "half-restored at tray-1: moved",
			refuse("/restore", `{"reason": "half-restored", "enclosures": {"tray-1": "moved"}}`, 1),
			[]string{"snapshot: up", "restore: up"}},
	} {
		t.Run(c.name, c.check)
	}
}

// TestRefusedSnapshotKeepsTheOldOne has a second run fail to take a snapshot that the first one has taken.
func TestRefusedSnapshotKeepsTheOldOne(t *testing.T) {
	d := newDemo(t)
	if err := d.run(steps("snapshot: up")); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(d.cfg.Dir, "up.snapshot")
	old, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	refuse("/snapshot", `{"reason": "no-snapshot"}`, 1)(d)
	if err := d.run(steps("snapshot: up")); !errors.Is(err, ErrRefused) {
		t.Errorf("the second is %v, want %v", err, ErrRefused)
	}
	if now, err := os.ReadFile(file); err != nil || !bytes.Equal(now, old) {
		t.Errorf("the first is no longer there as it was: %v", err)
	}
}

func TestSnapshotOfANameThatIsLeftHalfTaken(t *testing.T) {
	d := newDemo(t)
	if err := os.WriteFile(filepath.Join(d.cfg.Dir, "up.snapshot.new"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.run(steps("snapshot: up", "restore: up")); err != nil {
		t.Error(err)
	}
}

// TestSlowSnapshots has both take longer than any other request may.
func TestSlowSnapshots(t *testing.T) {
	d := newDemo(t)
	d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/snapshot") || strings.HasSuffix(r.URL.Path, "/restore") {
			d.clock.Advance(2 * parliamentTime)
		}
		return false
	}
	if err := d.run(steps("snapshot: up", "restore: up")); err != nil {
		t.Error(err)
	}
}

// TestEventsSinceARestore has an event of before the restore arrive while that is under way.
func TestEventsSinceARestore(t *testing.T) {
	d := newDemo(t)
	d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/restore") {
			d.log.Append(events.Event{At: d.now(), Kind: events.Lost, Enclosure: "tray-1"})
		}
		return false
	}
	rows := []string{"snapshot: up", `facts-feed: {feed: "whip-{1..2}", on: false}`, "{name: back, restore: up}",
		`changes: {since: back, tolerance: 1ns, together: [{kind: fact, key: bus/busbar, value: up}, ` +
			`{kind: change, enclosure: "tray-{1..2}", key: host.power, value: "on"}]}`}
	if err := d.run(steps(rows...)); err != nil {
		t.Errorf("what the restore changed: %v", err)
	}
	rows[3] = `changes: {since: back, tolerance: 1ns, together: [{kind: restored}, {kind: fact, key: bus/busbar, value: up}]}`
	if err := d.run(steps(rows...)); err != nil {
		t.Errorf("the restore itself: %v", err)
	}
	rows[3] = `changes: {since: back, order: [{kind: lost, enclosure: tray-1}, {kind: fact, key: bus/busbar, value: up}]}`
	var f *Failure
	if err := d.run(steps(rows...)); !errors.As(err, &f) || f.Err != ErrLimit || f.Wanted != "lost tray-1" {
		t.Errorf("an event before the restore gave %v, want %v", err, ErrLimit)
	}
}

func TestSnapshotFilesAreInTheRunDirectory(t *testing.T) {
	d := newDemo(t)
	d.cfg.Dir = filepath.Join(d.cfg.Dir, "none")
	err := d.run(steps("snapshot: up"))
	if !errors.Is(err, ErrRefused) {
		t.Errorf("without the directory: %v, want %v", err, ErrRefused)
	}
	if err := os.Mkdir(d.cfg.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.run(steps("snapshot: up")); err != nil {
		t.Error(err)
	}
}
