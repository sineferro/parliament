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

	"github.com/sineferro/parliament/internal/realnode"
)

// TestNodesEndWhileTheyStart has a group's container end when it is told to, while a node has not said yet that it is up. Each
// node has the accounts as a file that is closed, though the one that is mounted is open.
func TestNodesEndWhileTheyStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	settings, secrets, run, bin := filepath.Join(dir, "settings"), filepath.Join(dir, "secrets"), filepath.Join(dir, "run"),
		filepath.Join(dir, "bin")
	for file, text := range map[string]string{
		settings + "/env":     "NAME=lab\nGROUP=r1\n",
		settings + "/nodes":   "# name\nquick 10001 15001 --platform a\nslow 10002 15002 --platform a\n",
		secrets + "/accounts": "of a BMC", secrets + "/node-token": "t", secrets + "/node-read-token": "r",
		run + "/slow.json": "", run + "/up": "",
		// quick says that it is up, and slow never does
		bin + "/tyto": "#!/bin/sh\ncase \"$*\" in */quick*) : > \"" + run + "/quick.json\";; esac\n" +
			"while [ $1 != --accounts ]; do shift; done\n" +
			"echo \"started $(stat -c %a \"$2\") $(cat \"$2\") $TYTO_ADMIN_TOKEN $TYTO_ADMIN_READ_TOKEN\" >&2\nexec sleep 1000\n",
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := realnode.Program(file, text); err != nil {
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
		if !started.Scan() || !strings.HasSuffix(started.Text(), ": started 600 of a BMC t r") {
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

// serving runs lab-serve for a machine whose BMC is at a server of the test, and gives what it said. more is secrets that few
// labs have, each a name and its text.
func serving(t *testing.T, address, accounts, settings string, bmc http.HandlerFunc, more ...[2]string) (string, error) {
	t.Helper()
	server := httptest.NewTLSServer(bmc)
	defer server.Close()
	at, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"env":       "NAME=lab\nKVM=\n" + settings,
		"machines":  "# each\nm1 10.77.0.2 " + at.Port() + " 20001\n",
		"inventory": "", // of the last start
		"accounts":  accounts, "token": "t", "node-token": "t", "node-read-token": "r", "tls.crt": "", "tls.key": "",
	}
	for _, one := range more {
		files[one[0]] = one[1]
	}
	for name, text := range files {
		// open, as compose mounts them
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	paths := map[string]string{"/etc/lab": dir, "/run/secrets": dir, "/tmp/token": dir + "/kept",
		"/tmp/accounts": dir + "/closed", "/tmp/power": dir + "/power", "/data/run": dir,
		"/tmp/attach-tokens": dir + "/attach-tokens", "/tmp/read-tokens": dir + "/of-readers",
		"--retry-delay 2": "--retry-delay 1", "--max-time 30": "--max-time 1"}
	said, err := stubbed(t, "lab-serve", paths, map[string]string{
		"ip": "[ -z '" + address + "' ] || echo '2: eth0 inet " + address + "/24 brd'\n",
		"parliament": "[ ! -e " + dir + "/inventory ] || echo \"that of the last start is there\"\n" +
			"echo \"parliament $*\"\nwhile [ $1 != --accounts ]; do shift; done\n" +
			"echo \"accounts $(stat -c %a \"$2\") $(cat \"$2\")\"\n" +
			"while [ $# -gt 0 ]; do case $1 in --read-token-file | --attach-tokens) " +
			"echo \"$1 $(stat -c %a \"$2\") $(cat \"$2\")\";; esac; shift; done\n"})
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
	t.Parallel()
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

// TestReadersOfALab has the tokens that may only read given to parliament, as a file that is closed, where the lab has any.
func TestReadersOfALab(t *testing.T) {
	t.Parallel()
	said, err := serving(t, "127.0.0.1", accounts, "POWERED=\n", nil)
	if err != nil || strings.Contains(said, "--read-token-file") {
		t.Errorf("without any it gave %v\n%s", err, said)
	}
	said, err = serving(t, "127.0.0.1", accounts, "POWERED=\n", nil, [2]string{"read-tokens", "one-of-a-reader-only"})
	if err != nil || !strings.Contains(said, "--read-token-file 600 one-of-a-reader-only\n") {
		t.Errorf("with one it gave %v\n%s", err, said)
	}
}

// TestTokensOfGroups has parliament told both tokens of the groups' nodes, the one for reading as such.
func TestTokensOfGroups(t *testing.T) {
	t.Parallel()
	said, err := serving(t, "127.0.0.1", accounts, "POWERED=\nAPART=yes\n", nil)
	const want = `--attach-tokens 600 "*": {token: "t", readToken: "r", user: "admin", password: "a\"b"}` + "\n"
	if err != nil || !strings.Contains(said, want) {
		t.Errorf("it gave %v\n%s", err, said)
	}
}

// TestLittleCodeIsKept has QEMU keep no more of the code that it made than the pod has room for, and all else as tyto gives it.
func TestLittleCodeIsKept(t *testing.T) {
	t.Parallel()
	run := func(args ...string) (string, error) {
		return stubbed(t, "lab-qemu", nil, map[string]string{"qemu-system-x86_64": `printf '%s\n' "$@"` + "\n"}, args...)
	}
	got, err := run("-serial", "null", "-machine", "q35,accel=tcg", "-m", "1 2", "-S", "")
	if want := "-serial\nnull\n-machine\nq35\n-accel\ntcg,tb-size=256\n-m\n1 2\n-S\n\n"; err != nil || got != want {
		t.Errorf("got %q, %v, want %q", got, err, want)
	}
	if got, err := run("-machine", "q35,accel=kvm:tcg", "-S"); err == nil || !strings.Contains(got, "lab-qemu: ") {
		t.Errorf("it took a machine that it does not know: %q", got)
	}
}

func TestServeWithoutAddress(t *testing.T) {
	t.Parallel()
	said, err := serving(t, "", accounts, powered, func(http.ResponseWriter, *http.Request) {})
	if err == nil || !strings.Contains(said, "no IPv4 address") || bytes.Contains([]byte(said), []byte("parliament ")) {
		t.Errorf("%v\n%s", err, said)
	}
}

// TestAccountsAreClosed has the accounts given as a file that only its owner may read, though the one that is mounted is open.
func TestAccountsAreClosed(t *testing.T) {
	t.Parallel()
	said, err := serving(t, "127.0.0.1", accounts, "POWERED=\n", func(http.ResponseWriter, *http.Request) {})
	if err != nil || !strings.HasSuffix(said, "\naccounts 600 "+accounts) {
		t.Errorf("%v\n%s", err, said)
	}
}

// TestPowersOnWhatItFinds has a BMC that takes a request and never answers it asked again, and one that names no computer told
// of and not asked to turn it on.
func TestPowersOnWhatItFinds(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
