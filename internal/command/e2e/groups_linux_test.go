// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/parliament/internal/realnode"
	"github.com/sineferro/parliament/lab"

	"github.com/sineferro/parliament/platforms"
)

const (
	groupsToken  = "a-token-for-the-groups"
	groupsReader = "a-token-to-read-the-groups"
)

// groupUp runs a group of a lab as its container does, by the script of the image, and gives what kills it like a computer that
// fails. It returns once the group says that all of it is up.
func groupUp(t *testing.T, settings, secrets, address string) (kill func()) {
	t.Helper()
	tyto, _ := realnode.Need(t)
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.Symlink(tyto, filepath.Join(bin, "tyto")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(secrets, "accounts"), 0o644); err != nil { //nolint:gosec // as compose mounts it
		t.Fatal(err)
	}
	cmd := exec.Command("images/bin/lab-nodes", settings, secrets, address, examplesRoost, dir)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // it ends all that is in its own
	said, stdout, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stdout.Close()
	defer said.Close()
	end := func(by syscall.Signal) {
		syscall.Kill(-cmd.Process.Pid, by)
		cmd.Wait()
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			end(syscall.SIGTERM)
			if code := cmd.ProcessState.ExitCode(); code != 0 {
				t.Errorf("the group at %s ended with %d", address, code)
			}
		}
	})
	said.SetReadDeadline(time.Now().Add(2 * time.Minute))
	line := make([]byte, 200)
	n, err := said.Read(line)
	if _, there := os.Stat(filepath.Join(dir, "up")); err != nil || there != nil {
		t.Fatalf("the group at %s said %q, %v, and %v", address, line[:n], err, there)
	}
	return func() { end(syscall.SIGKILL) }
}

// labOf writes the lab of examples/two-racks at one setting of together. It gives the lab, its site and its directory.
func labOf(t *testing.T, together string) (l *lab.Lab, text, dir string) {
	t.Helper()
	own, err := os.ReadFile("examples/two-racks/racks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "racks.yaml"), own, 0o600)
	l, err = lab.Read(strings.NewReader("apiVersion: parliament/v0\nkind: Lab\nsite: racks.yaml\ntogether: "+together+"\n"), dir,
		"", platforms.Of(examplesRoost))
	if err != nil {
		t.Fatal(err)
	}
	files, err := l.Kustomize()
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "lab")
	if err := lab.Write(dir, files); err != nil {
		t.Fatal(err)
	}
	return l, string(files["config/site.yaml"]), dir
}

// serials is the serial number that the BMC of each enclosure answers, where the inventory says that it is.
func serials(t *testing.T, run string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(run, "inventory"))
	if err != nil {
		t.Fatal(err)
	}
	var all []struct {
		Name string
		BMCs []struct{ Redfish, User, Password string }
	}
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	c := http.Client{Timeout: time.Minute, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	numbers := map[string]string{}
	for _, e := range all {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
			"https://"+e.BMCs[0].Redfish+"/redfish/v1/Systems/1", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth(e.BMCs[0].User, e.BMCs[0].Password)
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var system struct{ SerialNumber string }
		err = json.NewDecoder(res.Body).Decode(&system)
		res.Body.Close()
		if err != nil || system.SerialNumber == "" {
			t.Fatalf("%s answered %d, %v", e.Name, res.StatusCode, err)
		}
		numbers[e.Name] = system.SerialNumber
	}
	return numbers
}

// TestLabByGroups has one site do the same whether it runs in one, by racks or by enclosures: who its computers are, and what a
// feed and a cable do. A group that is killed is lost, and nothing else is.
func TestLabByGroups(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	var same map[string]string
	for i, together := range []string{"site", "rack", "device"} {
		t.Run(together, func(t *testing.T) {
			run := runDir(t)
			secrets := filepath.Dir(run)
			// as a Secret often has it, with a newline at its end
			os.WriteFile(filepath.Join(secrets, "node-token"), []byte(groupsToken+"\n"), 0o600)
			os.WriteFile(filepath.Join(secrets, "node-read-token"), []byte(groupsReader+"\n"), 0o600)
			accountsBeside(run)
			tokens := filepath.Join(secrets, "attach-tokens")
			os.WriteFile(tokens, []byte(`"*": {token: "`+groupsToken+`", readToken: "`+groupsReader+
				`", user: "admin", password: "0123456789abcdef"}`), 0o600)
			const reader = "a-reader-of-the-lab"
			readers := filepath.Join(secrets, "read-tokens")
			os.WriteFile(readers, []byte(reader), 0o600)

			l, text, dir := labOf(t, together)
			kills := map[string]func(){}
			var hosts []string
			for g, group := range l.Groups {
				address := fmt.Sprintf("127.0.%d.%d", 10+i, g+1)
				hosts = append(hosts, l.Host(group)+":", address+":")
				kills[group] = groupUp(t, filepath.Join(dir, "groups", group), secrets, address)
			}
			text = strings.NewReplacer(hosts...).Replace(text)
			o, stop := launch(t, run, text, "--roost", examplesRoost, "--name", "lab", "--attach-tokens", tokens,
				"--read-token-file", readers)

			for _, name := range []string{"r1-shelf", "r2-tray-1"} {
				code, got := o.told(reader, "GET", "/v0/operator/status?enclosure="+name, "")
				if code != 200 || strings.Contains(got, `"seed"`) {
					t.Errorf("a reader is told of %s %d %.300s", name, code, got)
				}
			}

			who := serials(t, run)
			if same == nil {
				same = who
			}
			if len(who) != 6 || !reflect.DeepEqual(who, same) {
				t.Errorf("the serial numbers are %v, and were %v", who, same)
			}
			o.call("POST", "/v0/facts/feed", `{"feed": "whip-1", "on": false}`, nil)
			var gone, back []event
			var from source // a node that parliament started has its first incarnation, and one that it did not has none
			if together == "site" {
				from.Incarnation = 1
			}
			for _, name := range []string{"r1-shelf", "r1-tray-1", "r1-tray-2"} {
				gone = append(gone, event{Kind: "change", Enclosure: name, Key: "node.power", Value: "ac-off", Source: from})
				if strings.Contains(name, "-tray-") {
					back = append(back, event{Kind: "change", Enclosure: name, Key: "node.power", Value: "standby", Source: from})
				}
			}
			for _, e := range o.until(gone...) {
				if strings.HasPrefix(e.Enclosure, "r2-") && e.Key == "node.power" && e.Value == "ac-off" {
					t.Errorf("a feed of r1 reached %+v", e)
				}
			}
			o.call("POST", "/v0/facts/feed", `{"feed": "whip-1", "on": true}`, nil)
			o.until(back...)
			o.call("POST", "/v0/facts/path", `{"path": "r2-cable", "out": true}`, nil)
			o.until(event{Kind: "change", Enclosure: "r2-tray-1", Key: "gpu0-nvlink0.link-width", Value: "0", Source: from},
				event{Kind: "change", Enclosure: "r2-tray-2", Key: "gpu0-nvlink0.link-width", Value: "0", Source: from})
			if why := o.why(); slices.Contains(why, "absent") || slices.Contains(why, "token-refused") {
				t.Errorf("why is %v", why)
			}

			if together == "rack" {
				kills["r2"]()
				lost := []event{{Kind: "lost", Enclosure: "r2-shelf"},
					{Kind: "lost", Enclosure: "r2-tray-1"}, {Kind: "lost", Enclosure: "r2-tray-2"}}
				for _, e := range o.until(lost...) {
					if e.Kind == "lost" && !strings.HasPrefix(e.Enclosure, "r2-") {
						t.Errorf("with r2 went %+v", e)
					}
				}
			}
			if err := stop(); err != nil {
				t.Errorf("it ended with %v", err)
			}
		})
	}
}

// A node of a group that ends by itself is started again, and the others run on.
func TestGroupStartsANodeAgain(t *testing.T) {
	t.Parallel()
	realnode.Need(t)
	run := runDir(t)
	secrets := filepath.Dir(run)
	os.WriteFile(filepath.Join(secrets, "node-token"), []byte(groupsToken), 0o600)
	os.WriteFile(filepath.Join(secrets, "node-read-token"), []byte(groupsReader), 0o600)
	accountsBeside(run)
	_, _, dir := labOf(t, "rack")
	groupUp(t, filepath.Join(dir, "groups", "r1"), secrets, "127.0.20.1")
	nodes := func() map[string]int {
		found := map[string]int{}
		files, _ := filepath.Glob("/proc/[0-9]*/cmdline")
		for _, file := range files {
			b, err := os.ReadFile(file)
			for _, name := range []string{"r1-shelf", "r1-tray-1", "r1-tray-2"} {
				if err == nil && bytes.Contains(b, []byte("\x00lab/"+name+"\x00")) && bytes.Contains(b, []byte("127.0.20.1:")) {
					found[name], _ = strconv.Atoi(filepath.Base(filepath.Dir(file)))
				}
			}
		}
		return found
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	before := nodes()
	syscall.Kill(before["r1-tray-1"], syscall.SIGKILL)
	for {
		now := nodes()
		if pid := now["r1-tray-1"]; pid != 0 && pid != before["r1-tray-1"] {
			if now["r1-shelf"] != before["r1-shelf"] || now["r1-tray-2"] != before["r1-tray-2"] {
				t.Errorf("the nodes were %v and are %v", before, now)
			}
			return
		}
		if ctx.Err() != nil {
			t.Fatal("it is not started again")
		}
		time.Sleep(10 * time.Millisecond) // between two looks
	}
}
