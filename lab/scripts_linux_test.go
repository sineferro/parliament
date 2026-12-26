// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// TestNodesEndWhileTheyStart has a group's container end when it is told to, while a node has not said yet that it is up. Each
// node has the accounts as a file that is closed, though the one that is mounted is open.
func TestNodesEndWhileTheyStart(t *testing.T) {
	dir := t.TempDir()
	settings, secrets, run, bin := filepath.Join(dir, "settings"), filepath.Join(dir, "secrets"), filepath.Join(dir, "run"),
		filepath.Join(dir, "bin")
	for file, text := range map[string]string{
		settings + "/env":     "NAME=lab\nGROUP=r1\n",
		settings + "/nodes":   "# name\nquick 10001 15001 --platform a\nslow 10002 15002 --platform a\n",
		secrets + "/accounts": "of a BMC", secrets + "/node-token": "t", run + "/slow.json": "", run + "/up": "",
		// quick says that it is up, and slow never does
		bin + "/tyto": "#!/bin/sh\ncase \"$*\" in */quick*) : > \"" + run + "/quick.json\";; esac\n" +
			"while [ $1 != --accounts ]; do shift; done\n" +
			"echo \"started $(stat -c %a \"$2\") $(cat \"$2\")\" >&2\nexec sleep 1000\n",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(secrets+"/accounts", 0o644); err != nil { // as compose mounts it
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second) // only a broken script takes it
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "../images/bin/lab-nodes", settings, secrets, "127.0.0.1", "/roost", run)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	said, w := io.Pipe()
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	started := bufio.NewScanner(said)
	for range 2 {
		if !started.Scan() || !strings.HasSuffix(started.Text(), ": started 600 of a BMC") {
			t.Fatalf("it said %q", started.Text())
		}
	}
	go io.Copy(io.Discard, said)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("told to end, it ended with %v", err)
	}
	if _, err := os.Stat(run + "/up"); err == nil {
		t.Error("it says that all are up, though slow is by the last start alone")
	}
}

// serving runs lab-serve for a machine whose BMC is at a server of the test, and gives what it said.
func serving(t *testing.T, address, accounts, settings string, bmc http.HandlerFunc) (string, error) {
	t.Helper()
	server := httptest.NewTLSServer(bmc)
	defer server.Close()
	at, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"env":       "NAME=lab\nKVM=\n" + settings,
		"machines":  "# each\nm1 10.77.0.2 " + at.Port() + " 20001\n",
		"inventory": "", // of the last start
		"accounts":  accounts, "token": "t", "node-token": "t", "tls.crt": "", "tls.key": "",
	} {
		// open, as compose mounts them
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	paths := map[string]string{"/etc/lab": dir, "/run/secrets": dir, "/tmp/token": dir + "/kept",
		"/tmp/accounts": dir + "/closed", "/tmp/power": dir + "/power", "/data/run": dir,
		"/tmp/attach-tokens": dir + "/attach-tokens",
		"--retry-delay 2":    "--retry-delay 1", "--max-time 30": "--max-time 1"}
	said, err := stubbed(t, "lab-serve", paths, map[string]string{
		"ip": "[ -z '" + address + "' ] || echo '2: eth0 inet " + address + "/24 brd'\n",
		"parliament": "[ ! -e " + dir + "/inventory ] || echo \"that of the last start is there\"\n" +
			"echo \"parliament $*\"\nwhile [ $1 != --accounts ]; do shift; done\n" +
			"echo \"accounts $(stat -c %a \"$2\") $(cat \"$2\")\"\n"})
	if strings.Contains(said, "of the last start") {
		t.Error("parliament starts beside the inventory of the last start, by which the lab passes for one that is up")
	}
	return said, err
}

const (
	accounts = "admin:a\"b:Administrator\n"
	powered  = "POWERED=yes\n"
)

// TestPowersOn has the machines turned on once their BMCs take it, and one that refuses it asked once and told of.
func TestPowersOn(t *testing.T) {
	const systems, reset = "/redfish/v1/Systems", "/redfish/v1/Systems/1/Actions/ComputerSystem.Reset"
	for name, c := range map[string]struct {
		codes []int
		says  string
	}{
		"busy":    {[]int{http.StatusServiceUnavailable, http.StatusNoContent}, ""},
		"refuses": {[]int{http.StatusBadRequest}, "m1 was not powered on"},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var asked []string
			left := slices.Clone(c.codes)
			said, err := serving(t, "127.0.0.1", accounts, powered, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if user, password, _ := r.BasicAuth(); user != "admin" || password != `a"b` {
					t.Errorf("it came as %s", user)
				}
				if r.URL.Path == systems {
					io.WriteString(w, `{"Members": [{"@odata.id": "/redfish/v1/Systems/1"}]}`)
					return
				}
				asked = append(asked, r.URL.Path)
				if len(left) == 0 {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.WriteHeader(left[0])
				left = left[1:]
			})
			if err != nil || !strings.Contains(said, "--address 127.0.0.1 ") || !strings.Contains(said, c.says) ||
				c.says == "" && strings.Contains(said, "not powered on") {
				t.Errorf("%v\n%s", err, said)
			}
			if !slices.Equal(asked, slices.Repeat([]string{reset}, len(c.codes))) {
				t.Errorf("it asked %q", asked)
			}
		})
	}
}

// TestTwoSerialPorts has a machine have both ports that an installer may write to, and its console the one that the platform
// says, by the order in which QEMU is given them.
func TestTwoSerialPorts(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "env"), []byte("KVM=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pc := []string{"-machine", "q35,accel=kvm:tcg", "-m", "1 2", "-serial", "chardev:con", "-S"}
	const made = "-machine q35 -accel tcg,tb-size=256 -m 1 2 -serial chardev:con -S"
	for want, args := range map[string][]string{
		made + " -serial null\n":      pc,
		"-serial null " + made + "\n": append([]string{"-serial", "null"}, pc...), // for a platform whose console is ttyS1
	} {
		got, err := stubbed(t, "lab-qemu", map[string]string{"/etc/lab": dir},
			map[string]string{"qemu-system-x86_64": "echo \"$*\"\n"}, args...)
		if err != nil || got != want {
			t.Errorf("got %q, %v, want %q", got, err, want)
		}
	}
}

func TestServeWithoutAddress(t *testing.T) {
	said, err := serving(t, "", accounts, powered, func(http.ResponseWriter, *http.Request) {})
	if err == nil || !strings.Contains(said, "no IPv4 address") || bytes.Contains([]byte(said), []byte("parliament ")) {
		t.Errorf("%v\n%s", err, said)
	}
}

// TestAccountsAreClosed has the accounts given as a file that only its owner may read, though the one that is mounted is open.
func TestAccountsAreClosed(t *testing.T) {
	said, err := serving(t, "127.0.0.1", accounts, "POWERED=\n", func(http.ResponseWriter, *http.Request) {})
	if err != nil || !strings.HasSuffix(said, "\naccounts 600 "+accounts) {
		t.Errorf("%v\n%s", err, said)
	}
}

// TestPowersOnWhatItFinds has a BMC that takes a request and never answers it asked again, and one that names no computer told
// of and not asked to turn it on.
func TestPowersOnWhatItFinds(t *testing.T) {
	for name, c := range map[string]struct {
		hangs, there bool
		says         string
	}{
		"hangs once": {hangs: true, there: true},
		"names none": {says: "m1 was not powered on: its BMC names no computer"},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			hangs, posts := c.hangs, 0
			said, err := serving(t, "127.0.0.1", accounts, powered, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				hang := hangs
				hangs = false
				if r.Method == http.MethodPost {
					posts++
				}
				mu.Unlock()
				if hang {
					<-r.Context().Done()
				} else if c.there {
					io.WriteString(w, `{"Members": [{"@odata.id": "/redfish/v1/Systems/1"}]}`)
				}
			})
			if err != nil || !strings.Contains(said, c.says) || strings.Contains(said, "not powered on") != (c.says != "") {
				t.Errorf("%v\n%s", err, said)
			}
			if want := map[bool]int{true: 1}[c.there]; posts != want {
				t.Errorf("it was told %d times, want %d", posts, want)
			}
		})
	}
}

// TestServeWithoutAdministrator has a lab end where it needs a login that the accounts do not have, and only there.
func TestServeWithoutAdministrator(t *testing.T) {
	for settings, needs := range map[string]bool{"POWERED=\n": false, powered: true, "POWERED=\nAPART=yes\n": true} {
		said, err := serving(t, "127.0.0.1", "op:pw:Operator\n", settings, func(http.ResponseWriter, *http.Request) {
			t.Errorf("%q: it asked a BMC", settings)
		})
		if (err != nil) != needs || strings.Contains(said, "no account of the role Administrator") != needs ||
			strings.Contains(said, "parliament ") == needs {
			t.Errorf("%q: %v\n%s", settings, err, said)
		}
	}
}
