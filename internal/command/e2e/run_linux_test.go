// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/internal/serve"
)

// cardSite is three hosts with a network card each, and one cable.
const cardSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  host: {platform: media, bundle: b1, feed: feed-a, powered: {host.power: "on"}, ports: {host.cable.Eth0: 1}}
feeds: {whip: {at: r1}}
enclosures:
  "n-{1..3}": {kind: host, at: "r1/{1..3}", feeds: {from: [whip]}}
links: [{a: n-1/host.cable.Eth0, b: n-2/host.cable.Eth0, path: cable}]
`

// cardFlow pulls the cable and puts it back, moves it, and turns a host off, and looks at the cards by the nodes' own Redfish.
const cardFlow = `apiVersion: parliament/v0
kind: Scenario
steps:
  - wait: {limit: 1m, request: {enclosure: "n-{1..2}", path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0,
      expect: {at: {/LinkStatus: LinkUp}}}}
  - wait: {limit: 1m, request: {enclosure: n-3, path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0,
      expect: {at: {/LinkStatus: LinkDown}}}}
  - {name: out, facts-path: {path: cable, out: true}}
  - wait: {limit: 1m, request: {enclosure: "n-{1..2}", path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0,
      expect: {at: {/LinkStatus: LinkDown}}}}
  - changes: {since: out, limit: 1m, tolerance: 1s, together: [{kind: fact, key: link/n-1/host.cable.Eth0, value: down},
      {kind: change, enclosure: "n-{1..2}", key: host.cable.Eth0, value: cable-out}]}
  - {name: back, facts-path: {path: cable, out: false}}
  - wait: {limit: 1m, request: {enclosure: "n-{1..2}", path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0,
      expect: {at: {/LinkStatus: LinkUp}}}}
  - changes: {since: back, limit: 1m, tolerance: 1s, together: [{kind: fact, key: link/n-1/host.cable.Eth0, value: up},
      {kind: change, enclosure: "n-{1..2}", key: host.cable.Eth0, value: cable-in}]}
  - {name: moved, facts-link: {link: n-1/host.cable.Eth0, to: n-3/host.cable.Eth0}}
  - wait: {limit: 1m, request: {enclosure: "n-{1,3}", path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0,
      expect: {at: {/LinkStatus: LinkUp}}}}
  - request: {enclosure: n-2, path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0, expect: {at: {/LinkStatus: LinkDown}}}
  - changes: {since: moved, limit: 1m, order: [{kind: change, enclosure: "n-{1..2}", key: host.cable.Eth0, value: cable-out},
      {kind: change, enclosure: "n-{1,3}", key: host.cable.Eth0, value: cable-in}]}
  - {name: off, operator: {enclosure: n-1, act: machine-button, body: {computer: host}}}
  - wait: {limit: 1m, request: {enclosure: n-3, path: /redfish/v1/Systems/1/EthernetInterfaces/Eth0,
      expect: {at: {/LinkStatus: LinkDown}}}}
  - changes: {since: off, limit: 1m, order: [{kind: change, enclosure: n-1, key: host.power, value: powering-off},
      {kind: change, enclosure: "n-{1,3}", key: host.link-down.Eth0}]}
`

// A run's exit code is the scenario's, and it leaves no node behind either way.
func TestRunScenario(t *testing.T) {
	t.Parallel()
	tyto, roost := realnode.Need(t)
	run := runDir(t)
	dir := filepath.Dir(run)
	siteFile, accounts := filepath.Join(dir, "real.yaml"), accountsBeside(run)
	os.WriteFile(siteFile, []byte(realSite), 0o600)
	tooSoon := filepath.Join(dir, "too-soon.yaml")
	os.WriteFile(tooSoon, []byte(`apiVersion: parliament/v0
kind: Scenario
steps:
  - {clock-scale: {scale: 10}}
  - {name: lost, facts-feed: {feed: whip, on: false}}
  - {wait: {limit: 1m, machine: {enclosure: "n-{1..3}", keys: {node.power: ac-off}}}}
  - {no-answer: {enclosure: "n-{1..3}"}}
  - {facts-feed: {feed: whip, on: true}}
  - {name: too-soon, request: {enclosure: n-1, path: /redfish/v1}}
`), 0o600)
	again := filepath.Join(dir, "again.yaml")
	os.WriteFile(again, []byte(`apiVersion: parliament/v0
kind: Scenario
steps:
  - {snapshot: up}
  - {name: lost, facts-feed: {feed: whip, on: false}}
  - {wait: {limit: 1m, machine: {enclosure: "n-{1..3}", keys: {node.power: ac-off}}}}
  - {no-answer: {enclosure: "n-{1..3}"}}
  - {facts-feed: {feed: whip, on: true, after: 1h}}
  - {name: back, restore: up}
  - {request: {enclosure: "n-{1..3}", path: /redfish/v1}}
  - {wait: {limit: 1ms, status: {/facts/feeds/whip/on: true, "/facts/enclosures/n-{1..3}/ac": true}}}
  - {wait: {limit: 1ms, machine: {enclosure: "n-{1..3}", keys: {node.power: main}}}}
  - changes: {since: back, tolerance: 1ns, together: [{kind: fact, enclosure: "n-{1..3}", key: ac, value: "on"},
      {kind: change, enclosure: "n-{1..3}", key: node.power, value: main}]}
`), 0o600)
	cardFile, cards := filepath.Join(dir, "cards.yaml"), filepath.Join(dir, "cable.yaml")
	os.WriteFile(cardFile, []byte(cardSite), 0o600)
	os.WriteFile(cards, []byte(cardFlow), 0o600)
	noProgram := filepath.Join(dir, "vm.yaml")
	os.WriteFile(noProgram, []byte(strings.Replace(realSite, "at: r1/4,", "at: r1/4, vm: settings/c-1,", 1)), 0o600)
	os.Mkdir(filepath.Join(dir, "settings"), 0o700)
	os.WriteFile(filepath.Join(dir, "settings/c-1"), []byte("{qemu: /nonexistent/qemu, directory: c-1}"), 0o600)
	for _, c := range []struct {
		name, site, scenario string
		code                 exitcode.Code
		stderr               string
	}{
		{"the example", "examples/small-rack/rack.yaml", "examples/small-rack/feed-loss.yaml", 0, ""},
		{"two feeds of each machine", "examples/air-cooled/rack.yaml", "examples/air-cooled/feed-loss.yaml", 0, ""},
		{"a repeated rack", "examples/two-racks/racks.yaml", "examples/two-racks/feed-loss.yaml", 0, ""},
		{"a cable between network cards", cardFile, cards, 0, ""},
		{"back to a snapshot", siteFile, again, 0, ""},
		{"back to a new snapshot in the same directory", siteFile, again, 0, ""},
		{"a VM whose program is missing", noProgram, again, serve.NotUp,
			"c-1 did not start: it exited before it was ready, with code 2: " +
				"tyto serve: --vm: the program in qemu is not found"},
		{"failed", siteFile, tooSoon, exitcode.Findings, "step 5 (too-soon)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			args := []string{c.site, c.scenario, "--tyto", tyto, "--roost", roostOf(c.site, roost), "--accounts", accounts,
				"--dir", run}
			var stderr bytes.Buffer
			if c.code == 0 {
				runHeld(t, args...)
			} else if code := runMain(t, &stderr, append([]string{"run"}, args...)...); code != int(c.code) ||
				!strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("exit %d, want %d; it said:\n%s", code, c.code, &stderr)
			}
			if left, _ := filepath.Glob("/proc/[0-9]*/cmdline"); slices.ContainsFunc(left, func(file string) bool {
				b, _ := os.ReadFile(file)
				return bytes.Contains(b, []byte("\x00"+run+"/"))
			}) {
				t.Error("a node is left")
			}
		})
	}
	if fi, err := os.Stat(filepath.Join(run, "up.snapshot")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the snapshot's file is %v (%v), want one for its owner alone", fi, err)
	}
}

// roostOf is the roost of the examples for one of them, and else the given one.
func roostOf(site, other string) string {
	if strings.HasPrefix(site, "examples/") {
		return examplesRoost
	}
	return other
}

// A signal in the middle of a scenario is told as one, whatever its step was about, and no node is left.
func TestRunInterrupted(t *testing.T) {
	t.Parallel()
	tyto, _ := realnode.Need(t)
	run := runDir(t)
	const example = "examples/small-rack/"
	cmd := exec.CommandContext(t.Context(), os.Args[0], "run", example+"rack.yaml", example+"feed-loss.yaml", "--tyto", tyto,
		"--roost", examplesRoost, "--accounts", accountsBeside(run), "--dir", run)
	cmd.Env = append(os.Environ(), asMain+"=1")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid, last := 0, ""
	for lines := bufio.NewScanner(stderr); lines.Scan(); {
		if last = lines.Text(); strings.Contains(last, "name=bmcs-back") { // which waits for half a minute of site time
			pid = pidOf(t, run, "tray-1")
			cmd.Process.Signal(syscall.SIGINT)
		}
	}
	cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 13 ||
		last != "parliament run: interrupted before the scenario was over" {
		t.Errorf("it ended with %d and said %q last", code, last)
	}
	if pid == 0 || !gone(pid) {
		t.Errorf("tray-1 is left as %d", pid)
	}
}
