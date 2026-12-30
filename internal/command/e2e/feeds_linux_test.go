// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
)

// No node shows which of its feeds is lost, so a node that ended is told of it, and a restore has it from the snapshot.
func TestOneFeedOfRealNodes(t *testing.T) {
	t.Parallel()
	tyto, _ := realnode.Need(t)
	text, err := os.ReadFile("examples/air-cooled/rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	run := runDir(t)
	file := filepath.Join(filepath.Dir(run), "snapshot")
	o, stop := launchWith(t, run, string(text), "--tyto", tyto, "--roost", examplesRoost, "--accounts", accountsBeside(run),
		"--restart")
	feed := func(name, on string) {
		t.Helper()
		if status := o.call("POST", "/v0/facts/feed", `{"feed": "`+name+`", "on": `+on+`}`, nil); status != 200 {
			t.Fatalf("the feed: %d", status)
		}
	}
	const supplies = "/redfish/v1/Chassis/1/PowerSubsystem/PowerSupplies/"
	// shows waits, as no event says that a node was told of a feed again.
	shows := func(when string, want ...any) {
		t.Helper()
		b, is := bmcsOf(o), []any{nil, nil}
		for o.ctx.Err() == nil && !slices.Equal(is, want) {
			for i := range is {
				_, answer, _ := b.ask("GET", "server-1", supplies+strconv.Itoa(i+1), nil)
				is[i] = answer["LineInputStatus"]
			}
		}
		if !slices.Equal(is, want) {
			t.Fatalf("%s: the supplies show %v, want %v", when, is, want)
		}
	}
	const lost, normal = "LossOfInput", "Normal"
	shows("at first", normal, normal)
	feed("rack-a", "false")
	shows("without A", lost, normal)
	if status := o.call("POST", "/v0/snapshot", `{"file": "`+file+`"}`, nil); status != 200 {
		t.Fatalf("the snapshot answered %d", status)
	}

	syscall.Kill(pidOf(t, run, "server-1"), syscall.SIGKILL)
	o.until(event{Kind: "back", Enclosure: "server-1", Value: "new-run", Source: source{2}})
	shows("in a new process", lost, normal)

	feed("rack-a", "true")
	feed("rack-b", "false")
	shows("without B", normal, lost)
	if status := o.call("POST", "/v0/restore", `{"file": "`+file+`"}`, nil); status != 200 {
		t.Fatalf("the restore answered %d", status)
	}
	shows("after the restore", lost, normal)
	feed("rack-b", "false")
	dark := event{Kind: "change", Enclosure: "server-1", Key: "node.power", Value: "ac-off", Source: source{2}}
	for _, e := range o.until(dark) {
		if e.Kind == "reasserted" || e.Kind == "refused" {
			t.Errorf("since the new process there was %+v", e)
		}
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}
