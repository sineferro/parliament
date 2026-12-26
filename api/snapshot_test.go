// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/snapshot"
)

func TestSnapshotAndRestore(t *testing.T) {
	r := newRig(t)
	file := filepath.Join(t.TempDir(), "s")
	body := `{"file": "` + file + `"}`
	r.cfg.Log.Append(events.Event{Kind: events.Late})
	status, got := r.call("POST", "/v0/snapshot", body)
	m, _ := got.(map[string]any)
	if status != 200 || len(m) != 5 || m["scale"] != 1. || !reflect.DeepEqual(m["doubts"], []any{"late"}) || m["seq"] != 1. {
		t.Fatalf("a snapshot answered %d %v", status, got)
	}
	if at, now := siteInstant(t, m["at"]), siteInstant(t, m["now"]); at.After(now) || at.Before(epoch) {
		t.Errorf("a snapshot is of %v, and answered at %v", at, now)
	}
	status, got = r.call("POST", "/v0/snapshot", body)
	if status != 409 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "exists"}`)) {
		t.Errorf("one over it answered %d %v", status, got)
	}
	status, got = r.call("POST", "/v0/snapshot", `{"file": "/none/s"}`)
	if status != 404 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "no-file"}`)) {
		t.Errorf("one where no file can be made answered %d %v", status, got)
	}
	status, got = r.call("POST", "/v0/snapshot", `{"file": "`+file+strings.Repeat("s", 255)+`"}`)
	if status != 500 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "not-written"}`)) {
		t.Errorf("one that is taken and cannot have its name answered %d %v", status, got)
	}

	r.cfg.Log.Append(events.Event{Kind: events.Missed})
	r.call("POST", "/v0/facts/feed", `{"feed": "whip", "on": false}`)
	status, got = r.call("POST", "/v0/restore", body)
	if m, _ := got.(map[string]any); status != 200 || len(m) != 3 || !reflect.DeepEqual(m["doubts"], []any{"late"}) {
		t.Fatalf("a restore answered %d %v", status, got)
	}
	is := r.get("/v0/status")
	if on := is["facts"].(map[string]any)["feeds"].(map[string]any)["whip"].(map[string]any)["on"]; on != true {
		t.Errorf("after it the feed is %v", on)
	}
	if is["valid"] != false || !reflect.DeepEqual(is["why"], []any{"late"}) ||
		!reflect.DeepEqual(is["whyBefore"], []any{"late", "missed"}) || is["halfRestored"] != nil {
		t.Errorf("after it the run is %v for %v, was so for %v", is["valid"], is["why"], is["whyBefore"])
	}

	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, got = r.call("POST", "/v0/restore", body)
	if status != 400 || !reflect.DeepEqual(got, jsonOf(t, `{"reason": "not-snapshot"}`)) {
		t.Errorf("a broken file answered %d %v", status, got)
	}
}

// taken is a snapshot of the site, asked for once more where a busy machine was late.
func (r *rig) taken() *snapshot.Snapshot {
	r.Helper()
	snap, err := r.cfg.Site.Take(r.ctx)
	if of, is := errors.AsType[*snapshot.Error](err); is && of.Reason == snapshot.NoSnapshot {
		snap, err = r.cfg.Site.Take(r.ctx)
	}
	if err != nil {
		r.Fatal(err)
	}
	return snap
}

func giving(s *snapshot.Snapshot) func() (*snapshot.Snapshot, error) {
	return func() (*snapshot.Snapshot, error) { return s, nil }
}

func TestHalfRestored(t *testing.T) {
	r := newRig(t)
	snap := r.taken()
	n := snap.Nodes["b"]
	n.Snapshot = json.RawMessage(`{}`)
	snap.Nodes["b"] = n
	file := filepath.Join(t.TempDir(), "s")
	if err := snapshot.Write(file, giving(snap)); err != nil {
		t.Fatal(err)
	}
	want := jsonOf(t, `{"reason": "half-restored", "enclosures": {"b": "not-snapshot"}}`)
	for _, c := range [][2]string{
		{"/v0/restore", `{"file": "` + file + `"}`}, {"/v0/snapshot", `{"file": "` + file + `2"}`},
		{"/v0/clock/scale", `{"scale": 1}`}, {"/v0/facts/feed", `{"feed": "whip", "on": false}`},
	} {
		if status, got := r.call("POST", c[0], c[1]); status != 409 || !reflect.DeepEqual(got, want) {
			t.Errorf("%s answered %d %v", c[0], status, got)
		}
	}
	is := r.get("/v0/status")
	if is["valid"] != false || !reflect.DeepEqual(is["why"], []any{"half-restored"}) || is["scale"] != 0. ||
		!reflect.DeepEqual(is["halfRestored"], jsonOf(t, `{"b": "not-snapshot"}`)) {
		t.Errorf("the status is %v", is)
	}
}
