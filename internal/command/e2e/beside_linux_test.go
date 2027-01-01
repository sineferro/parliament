// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/internal/realnode"
)

// besides is the programs of both simulators and the site of real nodes that they are beside.
type besides struct {
	*testing.T
	dir, text           string // the site file's
	tyto, roost         string
	flightpath, updraft []string // the program of each and its arguments

	mu   sync.Mutex
	runs []*running
}

func needBoth(t *testing.T) *besides {
	t.Helper()
	tyto, roost := realnode.Need(t)
	flightpath, updraft := os.Getenv("PARLIAMENT_FLIGHTPATH"), os.Getenv("PARLIAMENT_UPDRAFT")
	if flightpath == "" || updraft == "" {
		t.Skip("PARLIAMENT_FLIGHTPATH and PARLIAMENT_UPDRAFT do not name both programs")
	}
	b := &besides{T: t, dir: filepath.Dir(runDir(t)), tyto: tyto}
	b.flightpath = []string{flightpath, "serve", b.in("lan.yaml"), "--dir", b.in("fabric")}
	b.updraft = []string{updraft, "serve"}
	b.write("token", "a-token-of-the-test-that-is-long-enough")
	b.write("lan.yaml", `apiVersion: flightpath/v0
kind: Network
technology: Ethernet 25
lanes: 1
shape: fat-tree
blocking: "1:1"
adapters: [{plane: 1}]
hosts: {air-1: {}}
switches: {air-2: {level: 1, plane: 1, ports: 8, hosts: 8}}
cables: [{a: air-1/eth0, b: air-2/swp1}]
`)
	text := strings.Replace(heatSite, `load: "q:chassis.draw"}`, `load: "q:chassis.draw", ports: [eth0, swp1],
    network: {eth0: {of: lan, joins: any}, swp1: {of: lan, joins: any}}}`, 1)
	b.text = strings.Replace(text, "feeds: {power", "networks: {lan: {technology: Ethernet 25}}\nfeeds: {power", 1) +
		"links: [{a: air-1/eth0, b: air-2/swp1, path: wire}]\n"
	b.roost = heatRoost(t, tyto, roost)
	file := filepath.Join(b.roost, "platforms", "gpu-node", "hardware.yaml")
	of, err := os.ReadFile(file)
	if err == nil {
		text := strings.Replace(string(of), "components:\n", "components:\n  eth0: {kind: port}\n  swp1: {kind: port}\n", 1)
		err = os.WriteFile(file, []byte(text+"links: {eth0: {width: 1}, swp1: {width: 1}}\n"), 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *besides) in(name string) string { return filepath.Join(b.dir, name) }

func (b *besides) nodes() []string { return []string{"--tyto", b.tyto, "--roost", b.roost} }

func (b *besides) write(name, text string) {
	b.Helper()
	if err := os.WriteFile(b.in(name), []byte(text), 0o600); err != nil {
		b.Fatal(err)
	}
}

// simulators is the file that names both.
func (b *besides) simulators() string {
	return "apiVersion: parliament/v0\nkind: Simulators\nrestart: 0s\n" +
		"flightpath: {address: 'unix:" + b.in("fp") + "', tokenFile: token}\n" +
		"updraft: {address: 'unix:" + b.in("up") + "', tokenFile: token}\n"
}

// begins runs one of both until it is killed, and is back once that serves.
func (b *besides) begins(socket string, program ...string) error {
	os.Remove(b.in(socket)) // which one that was killed leaves
	args := append(slices.Clone(program[1:]), "--driven", "--listen", "unix:"+b.in(socket), "--token-file", b.in("token"))
	cmd := exec.Command(program[0], args...)
	var said bytes.Buffer
	cmd.Stderr, cmd.WaitDelay = &said, time.Minute
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return err
	}
	is := b.keeps(cmd)
	if err := json.NewDecoder(out).Decode(new(json.RawMessage)); err != nil {
		is.kill()
		return fmt.Errorf("%s does not serve: %s", program[0], said.String())
	}
	return nil
}

// running is a program that was started.
type running struct {
	*exec.Cmd
	wait   func() error
	killed bool
}

func (r *running) kill() { r.killed = true; r.Process.Kill(); r.wait() }

// keeps has a program that was started end with the test at the latest.
func (b *besides) keeps(cmd *exec.Cmd) *running {
	r := &running{Cmd: cmd, wait: sync.OnceValue(cmd.Wait)}
	b.Cleanup(r.kill)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.runs = append(b.runs, r)
	return r
}

// end ends all as their user does, the last one first, and fails where one does not end in order or leaves a process.
func (b *besides) end() {
	b.Helper()
	for _, r := range slices.Backward(b.runs) {
		if r.killed {
			continue
		}
		r.Process.Signal(syscall.SIGTERM)
		if err := r.wait(); err != nil {
			b.Errorf("%q ended with %v", r.Args[1:], err)
		}
	}
	files, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, file := range files {
		if args, _ := os.ReadFile(file); bytes.Contains(args, []byte(b.dir+"/")) {
			b.Errorf("there is left %q", args)
		}
	}
}

// carries says whether the flightpath has the cable in.
func (b *besides) carries() bool {
	b.Helper()
	api, err := client.Dial(client.Config{Address: "unix:" + b.in("fp"),
		Token: func() string { text, _ := os.ReadFile(b.in("token")); return string(text) }})
	if err != nil {
		b.Fatal(err)
	}
	defer api.Close()
	var is struct {
		Facts struct {
			Links []struct {
				Up bool `json:"up"`
			} `json:"links"`
		} `json:"facts"`
	}
	if err := api.Do(b.Context(), client.Call{Method: "GET", Path: "/v0/status"}, &is); err != nil || len(is.Facts.Links) != 1 {
		b.Fatalf("the flightpath has %+v, %v", is, err)
	}
	return is.Facts.Links[0].Up
}

func (b *besides) fabric() { b.Helper(); b.starts("fp", b.flightpath) }
func (b *besides) plant()  { b.Helper(); b.starts("up", b.updraft) }

func (b *besides) starts(socket string, program []string) {
	b.Helper()
	if err := b.begins(socket, program...); err != nil {
		b.Fatal(err)
	}
}

// kill ends all that runs beside the site.
func (b *besides) kill() {
	for _, r := range b.runs {
		r.kill()
	}
	b.runs = nil
}

func (o *operated) posts(path, body string, want int) {
	o.Helper()
	if status := o.call("POST", path, body, nil); status != want {
		o.Fatalf("%s of %s answered %d, want %d", path, body, status, want)
	}
}

// snapshot takes one into a file, once the site can.
func (o *operated) snapshot(file string) {
	o.Helper()
	for {
		var not struct{ Reason string }
		status := o.call("POST", "/v0/snapshot", `{"file": "`+file+`"}`, &not)
		if status == http.StatusOK {
			return
		} else if status != http.StatusConflict || o.ctx.Err() != nil {
			o.Fatalf("a snapshot answered %d %s", status, not.Reason)
		}
	}
}

// seen is what the plant shows of what the tests do to it.
type seen struct {
	Unknown string
	Plant   struct {
		Feeds map[string]struct{ Live bool }
		Rooms map[string]struct {
			AirHandlers map[string]struct{ Flow float64 }
		}
	}
}

// comes waits until the plant and the phases of the networks are as is says, and looks again after each change.
func (o *operated) comes(what string, is func(seen, map[string]string) bool) {
	o.Helper()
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
			o.Fatalf("it never came that %s: %+v, %v", what, of, phases)
		}
	}
}

// A flightpath and an updraft run beside a site of real nodes. Both are killed, and the site goes on without them: its machines
// stay as they are, and take the acts of the site. Both are taken back with what was done to them.
func TestBothSimulatorsBeside(t *testing.T) {
	t.Parallel()
	b := needBoth(t)
	run, in := filepath.Join(b.dir, "run"), b.in
	b.write("simulators.yaml", b.simulators())
	b.fabric()
	b.plant()
	programs := append(b.nodes(), "--accounts", accountsBeside(run), "--simulators", in("simulators.yaml"))
	o, stop := launchWith(t, run, b.text, programs...)
	a := asked{operated: o}
	o.comes("both are known and the machines told", func(p seen, n map[string]string) bool {
		_, told := a.state("air-1")["i:chassis.inlet"]
		return told && p.Unknown == "" && n["lan"] == "up" && p.Plant.Rooms["hall"].AirHandlers["unit"].Flow > 0
	})
	o.posts("/v0/plant/act", `{"do": "airHandler/off", "of": "hall/unit"}`, http.StatusNoContent)
	b.kill()
	o.comes("neither is known", func(p seen, n map[string]string) bool {
		return p.Unknown == "no-answer" && n["lan"] == "unknown"
	})
	for _, name := range []string{"air-1", "air-2", "tray-1", "tray-2"} {
		if is := a.state(name)["host.power"]; is != "on" {
			t.Errorf("%s is %q as nothing is known of the plant", name, is)
		}
	}
	o.posts("/v0/snapshot", `{"file": "`+in("none")+`"}`, http.StatusConflict)
	o.posts("/v0/facts/path", `{"path": "wire", "out": true}`, http.StatusOK)
	o.posts("/v0/facts/feed", `{"feed": "power", "on": false}`, http.StatusOK)
	b.fabric()
	b.plant()
	o.comes("both are as the site has them", func(p seen, n map[string]string) bool {
		return p.Unknown == "" && n["lan"] == "up" && !p.Plant.Feeds["power"].Live &&
			p.Plant.Rooms["hall"].AirHandlers["unit"].Flow == 0
	})
	o.posts("/v0/facts/feed", `{"feed": "power", "on": true}`, http.StatusOK)
	o.accept()
	o.snapshot(in("snap"))
	o.posts("/v0/plant/act", `{"do": "feed/off", "of": "power"}`, http.StatusNoContent)
	o.posts("/v0/restore", `{"file": "`+in("snap")+`"}`, http.StatusOK)
	o.comes("the plant is that of the snapshot", func(p seen, _ map[string]string) bool { return p.Plant.Feeds["power"].Live })
	if err := stop(); err != nil {
		t.Error(err)
	}

	// The next run begins from that snapshot, and both come later than its nodes.
	b.kill()
	next, came := runDir(t), make(chan error, 1)
	go func() {
		for _, err := os.Stat(filepath.Join(next, "inventory")); err != nil; _, err = os.Stat(filepath.Join(next, "inventory")) {
			if t.Context().Err() != nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		came <- errors.Join(b.begins("up", b.updraft...), b.begins("fp", b.flightpath...))
	}()
	o, stop = launchWith(t, next, b.text, append(programs, "--from", in("snap"))...)
	if err := <-came; err != nil {
		t.Fatal(err)
	}
	o.comes("a run that began from it has both", func(p seen, n map[string]string) bool {
		return p.Unknown == "" && n["lan"] == "up" && p.Plant.Feeds["power"].Live &&
			p.Plant.Rooms["hall"].AirHandlers["unit"].Flow == 0
	})
	if err := stop(); err != nil {
		t.Error(err)
	}
}

// A site runs in two parts, and both simulators beside it: all are programs of their own. What is done at the site comes to the
// nodes, the plant and the network, and is taken back by a restore. A part is killed, and has what it missed once it is back. All
// end as their user ends them, and leave nothing.
func TestBothSimulatorsBesideParts(t *testing.T) {
	t.Parallel()
	b := needBoth(t)
	run, in := b.in("run"), b.in
	text := b.simulators() + "parts:\n"
	for _, name := range []string{"dry", "wet"} {
		text += "  " + name + ": {address: 'unix:" + in(name) + "', tokenFile: token}\n"
	}
	b.write("simulators.yaml", text)
	b.write("real.yaml", b.text)
	programs := append(b.nodes(), "--accounts", accountsBeside(run), "--simulators", in("simulators.yaml"))
	part := func(name string) *running {
		t.Helper()
		os.Remove(in(name))
		host, _, _ := strings.Cut(isolate.Loopback(), ":")
		cmd := exec.Command(os.Args[0], append([]string{"serve", in("real.yaml"), "--part", name, "--dir", in("run-" + name),
			"--prefix", host + "/8", "--port", "0", "--listen", "unix:" + in(name), "--token-file", in("token")}, programs...)...)
		cmd.Env, cmd.Stderr = append(os.Environ(), asMain+"=1"), t.Output()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return b.keeps(cmd)
	}
	b.fabric()
	b.plant()
	dry := part("dry")
	part("wet")
	o, stop := launchWith(t, run, b.text, programs...)
	a := asked{operated: o}
	power := func(want string, names ...string) bool {
		return !slices.ContainsFunc(names, func(name string) bool { return a.state(name)["node.power"] != want })
	}
	all := []string{"air-1", "air-2", "tray-1", "tray-2"}
	// is how the site has the cable and its parts.
	is := func() (up bool, parts map[string]string) {
		var st struct {
			Facts struct{ Links []struct{ Up bool } }
			Parts map[string]struct{ State string }
		}
		o.call("GET", "/v0/status", "", &st)
		parts = map[string]string{}
		for name, p := range st.Parts {
			parts[name] = p.State
		}
		return st.Facts.Links[0].Up, parts
	}
	o.comes("both are known and the machines told", func(p seen, n map[string]string) bool {
		_, air := a.state("air-1")["i:chassis.inlet"]
		up, parts := is()
		return air && up && p.Unknown == "" && p.Plant.Feeds["power"].Live && n["lan"] == "up" &&
			maps.Equal(parts, map[string]string{"dry": "joined", "wet": "joined"})
	})
	on := a.state("air-1")["node.power"]
	o.accept()
	o.snapshot(in("snap"))

	o.posts("/v0/facts/path", `{"path": "wire", "out": true}`, http.StatusOK)
	o.posts("/v0/facts/feed", `{"feed": "power", "on": false}`, http.StatusOK)
	o.comes("all is dark and the cable out", func(p seen, n map[string]string) bool {
		up, _ := is()
		return !up && !p.Plant.Feeds["power"].Live && n["lan"] == "up" && power("ac-off", all...)
	})
	if b.carries() {
		t.Error("the network still has the cable")
	}
	o.posts("/v0/restore", `{"file": "`+in("snap")+`"}`, http.StatusOK)
	o.comes("all is as in the snapshot", func(p seen, n map[string]string) bool {
		up, _ := is()
		return up && p.Plant.Feeds["power"].Live && n["lan"] == "up" && power(on, all...) && b.carries()
	})

	dry.kill()
	o.comes("the part is unknown", func(seen, map[string]string) bool { _, parts := is(); return parts["dry"] == "unknown" })
	if !slices.Contains(o.why(), "part-unknown") {
		t.Errorf("without it why is %v", o.why())
	}
	o.posts("/v0/snapshot", `{"file": "`+in("none")+`"}`, http.StatusConflict)
	o.posts("/v0/facts/feed", `{"feed": "power", "on": false}`, http.StatusOK)
	o.comes("the other part is dark", func(seen, map[string]string) bool { return power("ac-off", "tray-1", "tray-2") })
	part("dry")
	o.comes("the part is back, and dark", func(seen, map[string]string) bool {
		_, parts := is()
		return parts["dry"] == "joined" && power("ac-off", all...)
	})
	o.accept()
	if err := stop(); err != nil {
		t.Errorf("the site ended with %v", err)
	}
	b.end()
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
