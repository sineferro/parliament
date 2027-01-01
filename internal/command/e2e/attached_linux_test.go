// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/reconcile"
)

// examplesRoost has the platforms of the sites under examples.
const examplesRoost = "examples/rack/roost"

// rackAt starts the nodes of one rack of examples/attached-racks as its pod does, all at one address. They end with the test,
// or as it kills them: the shelf's first, then the trays'.
func rackAt(t *testing.T, address, accounts, shelfToken, trayToken string) (nodes []*exec.Cmd) {
	t.Helper()
	tyto, _ := realnode.Need(t)
	for _, c := range []struct {
		platform, port, token string
		count                 int
	}{
		{"shelf", "0001", shelfToken, 1}, {"tray", "0002", trayToken, 2},
	} {
		node := exec.CommandContext(t.Context(), tyto, "serve", "--roost", examplesRoost, "--platform", c.platform,
			"--bundle", "b1",
			"--accounts", accounts, "--count", strconv.Itoa(c.count), "--deployment-id", address+"/"+c.platform,
			"--addr", address+":1"+c.port, "--admin-addr", address+":2"+c.port)
		node.Env = append(os.Environ(), "TYTO_ADMIN_TOKEN="+c.token)
		stdout, err := node.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := node.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { node.Process.Kill(); node.Wait() })
		nodes = append(nodes, node)
		for lines, up := bufio.NewReader(stdout), 0; up < c.count; {
			line, err := lines.ReadString('\n')
			if err != nil {
				t.Fatalf("%s at %s is not up: %v", c.platform, address, err)
			}
			if strings.HasPrefix(line, "admin ") {
				up++
			}
		}
	}
	return nodes
}

// A node that somebody else started, and that was killed, refuses at its address. It is lost by that and not by time: the time
// that is set here is longer than the test waits.
func TestANodeThatIsKilled(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	dir := filepath.Dir(run)
	accounts := filepath.Join(dir, "accounts")
	os.WriteFile(accounts, []byte("admin:example-password-1:Administrator\n"), 0o600)
	const token = "a-token-for-the-racks"
	rackAt(t, "127.0.0.4", accounts, token, token)
	trays := rackAt(t, "127.0.0.5", accounts, token, token)[1]
	text, err := os.ReadFile("examples/attached-racks/racks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	tokens := filepath.Join(dir, "tokens")
	os.WriteFile(tokens, []byte(token+"\n"), 0o600)
	o, stop := launchWith(t, run, strings.Replace(string(text), `["racks-{0..1}.racks"]`, `["127.0.0.{4..5}"]`, 1),
		"--attach-tokens", tokens, "--lost-after", "5m")
	trays.Process.Kill()
	o.until(event{Kind: "lost", Enclosure: "r2-tray-1"},
		event{Kind: "lost", Enclosure: "r2-tray-2"})
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}
}

// Whole racks that run already are a site without a tyto of parliament's own: their BMCs are in the inventory, a scenario and a
// snapshot go as with nodes that it started, and a token that is wrong is told as that until it is right.
func TestRacksThatRunAlready(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	dir := filepath.Dir(run)
	accounts := filepath.Join(dir, "accounts")
	os.WriteFile(accounts, []byte("admin:example-password-1:Administrator\n"), 0o600)
	const all, two = "a-token-for-the-racks", "a-token-for-these-two"
	rackAt(t, "127.0.0.2", accounts, all, all)
	rackAt(t, "127.0.0.3", accounts, all, two)
	read := func(file string) string {
		b, err := os.ReadFile(filepath.Join("examples/attached-racks", file))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	text := strings.Replace(read("racks.yaml"), `["racks-{0..1}.racks"]`, `["127.0.0.{2..3}"]`, 1)
	tokens := filepath.Join(dir, "tokens")
	os.WriteFile(tokens, []byte(all+"\n"), 0o600)
	names := []string{"r1-shelf", "r1-tray-1", "r1-tray-2", "r2-shelf", "r2-tray-1", "r2-tray-2"}

	o, stop := launchWith(t, run, text, "--attach-tokens", tokens)
	if why := o.why(); !slices.Equal(why, []string{reconcile.TokenRefused}) {
		t.Errorf("with one token for all why is %v", why)
	}
	os.WriteFile(tokens, []byte(read("tokens.yaml")), 0o600)
	o.until(event{Kind: "back", Enclosure: "r2-tray-1"}, event{Kind: "back", Enclosure: "r2-tray-2"})
	var s keptStatus
	o.call("GET", "/v0/status", "", &s)
	if s.unhurried(); !s.Valid {
		t.Errorf("with the right tokens why is %v", s.Why)
	}
	var inventory struct {
		Enclosures []struct {
			Name             string
			Joined, Attached bool
			Unknown          []string
			BMCs             []struct{ Redfish, User string }
		}
	}
	o.call("GET", "/v0/enclosures", "", &inventory)
	enclosures := inventory.Enclosures
	for i, e := range enclosures {
		if i >= len(names) || e.Name != names[i] || !e.Joined || !e.Attached || len(e.BMCs) != 1 ||
			!slices.Equal(e.Unknown, []string{"ipmi", "macs"}) {
			t.Errorf("the inventory has %+v", e)
		}
	}
	if at := enclosures[4].BMCs[0]; at.Redfish != "127.0.0.3:10002" {
		t.Errorf("r2-tray-1 is at %+v", at)
	}
	var shows struct{ Clocks []shown }
	o.call("GET", "/v0/controller/clocks", "", &shows)
	for _, c := range shows.Clocks {
		if c.Now == "" || c.Reason != "" {
			t.Errorf("a clock is %+v", c)
		}
	}
	if len(shows.Clocks) < len(names) {
		t.Errorf("there are the clocks %+v", shows.Clocks)
	}

	saved := filepath.Join(dir, "saved")
	off := event{Kind: "change", Enclosure: "r1-tray-1", Key: "node.power", Value: reconcile.ACOff}
	o.call("POST", "/v0/facts/feed", `{"feed": "whip-1", "on": false}`, nil)
	o.until(off)
	if status := o.call("POST", "/v0/snapshot", `{"file": "`+saved+`"}`, nil); status != 200 {
		t.Errorf("the snapshot answered %d", status)
	}
	o.call("POST", "/v0/facts/feed", `{"feed": "whip-1", "on": true}`, nil)
	o.until(event{Kind: "change", Enclosure: "r1-tray-1", Key: "node.power", Value: "standby"})
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}

	o, stop = launchWith(t, run, text, "--attach-tokens", tokens, "--from", saved)
	o.until(off)
	if why := o.why(); slices.Contains(why, "restoring") || slices.Contains(why, "absent") {
		t.Errorf("as the snapshot why is %v", why)
	}
	if err := stop(); err != nil {
		t.Errorf("it ended with %v", err)
	}

	said := runHeld(t, filepath.Join(dir, "real.yaml"), "examples/two-racks/feed-loss.yaml",
		"--attach-tokens", tokens, "--dir", run)
	for _, secret := range []string{all, two, "example-password-1"} {
		if strings.Contains(said, secret) {
			t.Errorf("it said %q", secret)
		}
	}
}
