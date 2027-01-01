// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/parliament/internal/realnode"
)

// A flightpath and an updraft run beside a site of real nodes. Both are killed, and the site goes on without them: its machines
// stay as they are, and take the acts of the site. Both are taken back with what was done to them.
func TestBothSimulatorsBeside(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	flightpath, updraft := os.Getenv("PARLIAMENT_FLIGHTPATH"), os.Getenv("PARLIAMENT_UPDRAFT")
	if flightpath == "" || updraft == "" {
		t.Skip("PARLIAMENT_FLIGHTPATH and PARLIAMENT_UPDRAFT do not name both programs")
	}
	run := runDir(t)
	dir := filepath.Dir(run)
	in := func(name string) string { return filepath.Join(dir, name) }
	const network = `apiVersion: flightpath/v0
kind: Network
technology: Ethernet 25
lanes: 1
shape: fat-tree
blocking: "1:1"
adapters: [{plane: 1}]
hosts: {air-1: {}}
switches: {air-2: {level: 1, plane: 1, ports: 8, hosts: 8}}
cables: [{a: air-1/eth0, b: air-2/swp1}]
`
	for name, text := range map[string]string{"lan.yaml": network, "token": "a-token-of-the-test-that-is-long-enough",
		"simulators.yaml": "apiVersion: parliament/v0\nkind: Simulators\nrestart: 0s\n" +
			"flightpath: {address: 'unix:" + in("fp") + "', tokenFile: token}\n" +
			"updraft: {address: 'unix:" + in("up") + "', tokenFile: token}\n"} {
		if err := os.WriteFile(in(name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var all sync.Mutex
	var kills []func()
	// begins runs a program until it is killed, and is back once that serves.
	begins := func(program, socket string, args ...string) error {
		os.Remove(in(socket)) // which one that was killed leaves
		cmd := exec.Command(program, append(args, "--driven", "--listen", "unix:"+in(socket), "--token-file", in("token"))...)
		var said bytes.Buffer
		cmd.Stderr, cmd.WaitDelay = &said, time.Minute
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		if err != nil {
			return err
		}
		kill := sync.OnceFunc(func() { cmd.Process.Kill(); cmd.Wait() })
		t.Cleanup(kill)
		all.Lock()
		kills = append(kills, kill)
		all.Unlock()
		if err := json.NewDecoder(out).Decode(new(json.RawMessage)); err != nil {
			kill()
			return fmt.Errorf("%s does not serve: %s", program, said.String())
		}
		return nil
	}
	starts := func(program, socket string, args ...string) {
		t.Helper()
		if err := begins(program, socket, args...); err != nil {
			t.Fatal(err)
		}
	}
	fabric := func() { starts(flightpath, "fp", "serve", in("lan.yaml"), "--dir", in("fabric")) }
	plant := func() { starts(updraft, "up", "serve") }
	fabric()
	plant()

	text := strings.Replace(heatSite, `load: "q:chassis.draw"}`, `load: "q:chassis.draw", ports: [eth0, swp1],
    network: {eth0: {of: lan, joins: any}, swp1: {of: lan, joins: any}}}`, 1)
	text = strings.Replace(text, "feeds: {power", "networks: {lan: {technology: Ethernet 25}}\nfeeds: {power", 1) +
		"links: [{a: air-1/eth0, b: air-2/swp1, path: wire}]\n"
	hot := heatRoost(t, tyto, roost)
	file := filepath.Join(hot, "platforms", "gpu-node", "hardware.yaml")
	of, err := os.ReadFile(file)
	if err == nil {
		text := strings.Replace(string(of), "components:\n", "components:\n  eth0: {kind: port}\n  swp1: {kind: port}\n", 1)
		err = os.WriteFile(file, []byte(text+"links: {eth0: {width: 1}, swp1: {width: 1}}\n"), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	o, stop := launchWith(t, run, text, "--tyto", tyto, "--roost", hot, "--accounts", accountsBeside(run),
		"--simulators", in("simulators.yaml"))
	a := asked{operated: o}
	posts := func(path, body string, want int) {
		t.Helper()
		if status := o.call("POST", path, body, nil); status != want {
			t.Fatalf("%s of %s answered %d, want %d", path, body, status, want)
		}
	}
	type seen struct {
		Unknown string
		Plant   struct {
			Feeds map[string]struct{ Live bool }
			Rooms map[string]struct {
				AirHandlers map[string]struct{ Flow float64 }
			}
		}
	}
	comes := func(what string, is func(seen, map[string]string) bool) {
		t.Helper()
		for {
			var of seen
			var st struct {
				Networks map[string]struct{ Phase string }
			}
			o.call("GET", "/v0/plant", "", &of)
			o.call("GET", "/v0/status", "", &st)
			phases := map[string]string{}
			for name, n := range st.Networks {
				phases[name] = n.Phase
			}
			if is(of, phases) {
				return
			}
			var page struct{ Seq uint64 }
			o.call("GET", "/v0/changes?wait=1s&after="+jsonText(o.seen), "", &page)
			if o.seen = page.Seq; o.ctx.Err() != nil {
				t.Fatalf("it never came that %s: %+v, %v", what, of, phases)
			}
		}
	}
	comes("both are known and the machines told", func(p seen, n map[string]string) bool {
		_, told := a.state("air-1")["i:chassis.inlet"]
		return told && p.Unknown == "" && n["lan"] == "up" && p.Plant.Rooms["hall"].AirHandlers["unit"].Flow > 0
	})
	posts("/v0/plant/act", `{"do": "airHandler/off", "of": "hall/unit"}`, http.StatusNoContent)
	for _, kill := range kills {
		kill()
	}
	comes("neither is known", func(p seen, n map[string]string) bool { return p.Unknown == "no-answer" && n["lan"] == "unknown" })
	for _, name := range []string{"air-1", "air-2", "tray-1", "tray-2"} {
		if is := a.state(name)["host.power"]; is != "on" {
			t.Errorf("%s is %q as nothing is known of the plant", name, is)
		}
	}
	posts("/v0/snapshot", `{"file": "`+in("none")+`"}`, http.StatusConflict)
	posts("/v0/facts/path", `{"path": "wire", "out": true}`, http.StatusOK)
	posts("/v0/facts/feed", `{"feed": "power", "on": false}`, http.StatusOK)
	fabric()
	plant()
	comes("both are as the site has them", func(p seen, n map[string]string) bool {
		return p.Unknown == "" && n["lan"] == "up" && !p.Plant.Feeds["power"].Live &&
			p.Plant.Rooms["hall"].AirHandlers["unit"].Flow == 0
	})
	posts("/v0/facts/feed", `{"feed": "power", "on": true}`, http.StatusOK)
	o.accept()
	for {
		var not struct{ Reason string }
		status := o.call("POST", "/v0/snapshot", `{"file": "`+in("snap")+`"}`, &not)
		if status == http.StatusOK {
			break
		} else if status != http.StatusConflict || o.ctx.Err() != nil {
			t.Fatalf("a snapshot answered %d %s", status, not.Reason)
		}
	}
	posts("/v0/plant/act", `{"do": "feed/off", "of": "power"}`, http.StatusNoContent)
	posts("/v0/restore", `{"file": "`+in("snap")+`"}`, http.StatusOK)
	comes("the plant is that of the snapshot", func(p seen, _ map[string]string) bool { return p.Plant.Feeds["power"].Live })
	if err := stop(); err != nil {
		t.Error(err)
	}

	// The next run begins from that snapshot, and both come later than its nodes.
	for _, kill := range kills {
		kill()
	}
	next, came := runDir(t), make(chan error, 1)
	go func() {
		for _, err := os.Stat(filepath.Join(next, "inventory")); err != nil; _, err = os.Stat(filepath.Join(next, "inventory")) {
			if t.Context().Err() != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		notPlant := begins(updraft, "up", "serve")
		notFabric := begins(flightpath, "fp", "serve", in("lan.yaml"), "--dir", in("fabric"))
		came <- errors.Join(notPlant, notFabric)
	}()
	o, stop = launchWith(t, next, text, "--tyto", tyto, "--roost", hot, "--accounts", accountsBeside(run),
		"--simulators", in("simulators.yaml"), "--from", in("snap"))
	a = asked{operated: o}
	if err := <-came; err != nil {
		t.Fatal(err)
	}
	comes("a run that began from it has both", func(p seen, n map[string]string) bool {
		return p.Unknown == "" && n["lan"] == "up" && p.Plant.Feeds["power"].Live &&
			p.Plant.Rooms["hall"].AirHandlers["unit"].Flow == 0
	})
	if err := stop(); err != nil {
		t.Error(err)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
