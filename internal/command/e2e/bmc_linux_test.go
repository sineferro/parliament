// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/nodeapi/nodetest"
	"github.com/sineferro/parliament/reconcile"
)

const twoBMCs = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  server: {platform: ` + nodetest.CardPlatform + `, bundle: b1}
enclosures:
  s-1: {kind: server, at: r1/1}
`

// A BMC that is out is told of alike at a node that parliament started and at one that is attached.
func TestBMCsThatAreOut(t *testing.T) {
	t.Parallel()
	_, roost := realnode.Need(t)
	roost = nodetest.CardRoost(t, roost)
	run := runDir(t)
	operator, _ := standing(t, run, "x", nodetest.CardPlatform, "--roost", roost)
	tokens := filepath.Join(filepath.Dir(run), "tokens")
	if err := os.WriteFile(tokens, []byte("x-1: "+attachedToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o, stop := launch(t, run, twoBMCs+`  x-1: {kind: server, at: r1/2, attach: "`+operator+`"}`+"\n", "--roost", roost,
		"--attach-tokens", tokens)
	a := asked{operated: o}
	clocks := func() map[string]shown {
		t.Helper()
		var all struct{ Clocks []shown }
		if status := a.call("GET", "/v0/controller/clocks", "", &all); status != 200 || len(all.Clocks) != 2 {
			t.Fatalf("the clocks answered %d %+v", status, all)
		}
		return map[string]shown{all.Clocks[0].Enclosure: all.Clocks[0], all.Clocks[1].Enclosure: all.Clocks[1]}
	}
	if is := clocks(); is["s-1"].Reason != "no-clock" || is["x-1"].Now == "" || is["x-1"].Reason != "" {
		t.Errorf("with both in the clocks are %+v", is)
	}
	out := func() (all [2]bool) {
		t.Helper()
		var is struct {
			Enclosures map[string]reconcile.Enclosure
			Why        []string
		}
		a.call("GET", "/v0/status", "", &is)
		s, x := is.Enclosures["s-1"], is.Enclosures["x-1"]
		if s.State != reconcile.Joined || x.State != reconcile.Joined || len(is.Why) > 0 {
			t.Errorf("the site has %+v and %+v, with %q", s, x, is.Why)
		}
		return [2]bool{s.BMCOut, x.BMCOut}
	}
	until := func(when string, want [2]bool) {
		t.Helper()
		for out() != want { // it is as the node was last read
			if a.ctx.Err() != nil {
				t.Fatalf("%s the status never has them out as %v", when, want)
			}
		}
	}
	until("with both in", [2]bool{})
	const bmc = `{"component": "bmc"}`
	a.done("machine-remove", bmc, "s-1", "x-1")
	for name, is := range clocks() {
		if want := (shown{Enclosure: name, Controller: "bmc", Reason: "absent"}); is != want {
			t.Errorf("out it is %+v, want %+v", is, want)
		}
	}
	until("out", [2]bool{true, true})
	file := `{"file": "` + filepath.Join(t.TempDir(), "out") + `"}`
	if status := a.call("POST", "/v0/snapshot", file, nil); status != 200 {
		t.Fatalf("the snapshot answered %d", status)
	}
	a.done("machine-reseat", bmc, "s-1", "x-1")
	until("back in", [2]bool{})
	if status := a.call("POST", "/v0/restore", file, nil); status != 200 {
		t.Fatalf("the restore answered %d", status)
	}
	until("restored", [2]bool{true, true})
	a.done("machine-reseat", bmc, "s-1", "x-1")
	until("back in after that", [2]bool{})
	if is := clocks()["x-1"]; is.Now == "" || is.Reason != "" {
		t.Errorf("back in it is %+v", is)
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}
