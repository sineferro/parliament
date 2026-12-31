// SPDX-License-Identifier: BSD-3-Clause

// Package realnode is where the tests with real nodes find a tyto and its test roost. It is for tests.
package realnode

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The environment names them by these.
const (
	Tyto  = "PARLIAMENT_TYTO"
	Roost = "PARLIAMENT_ROOST"
)

// errHalf is one of the two alone, as after a slip in the name of the other: to skip then would hide that no real node ran.
var errHalf = errors.New("one of " + Tyto + " and " + Roost + " is set, and the other is not")

func find(getenv func(string) string) (tyto, roost string, err error) {
	if tyto, roost = getenv(Tyto), getenv(Roost); (tyto == "") != (roost == "") {
		err = errHalf
	}
	return tyto, roost, err
}

// Find gives the tyto and its roost, both "" where the environment has neither. The test fails where it has one of them.
func Find(t testing.TB) (tyto, roost string) {
	t.Helper()
	tyto, roost, err := find(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	return tyto, roost
}

// Need is Find for a test that is skipped without them.
func Need(t testing.TB) (tyto, roost string) {
	t.Helper()
	if tyto, roost = Find(t); tyto == "" {
		t.Skip(Tyto + " and " + Roost + " name no node to run")
	}
	return tyto, roost
}

// Program writes a program that a test then runs. No process starts meanwhile, as that would have the open file for a moment, in
// which the system refuses to run the program as busy.
func Program(path, text string) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, []byte(text), 0o700) //nolint:gosec // it is run
}

// The login of the BMC of a node of Serve.
const (
	User     = "admin"
	Password = "0123456789abcdef"
)

const (
	token = "token-of-a-real-node"
	most  = 30 * time.Second // the most that a node may take to start, and to end
)

// Token is that of the operator API of a node of Serve.
func Token() string { return token }

// Serve runs a node of a platform, with more arguments after its name, for as long as the test does, and gives the addresses of
// its operator API and of its Redfish. environ is added to its environment.
func Serve(t testing.TB, environ []string, platform ...string) (admin, redfish string) {
	t.Helper()
	binary, roost := Need(t)
	accounts := filepath.Join(t.TempDir(), "accounts")
	if err := os.WriteFile(accounts, []byte(User+":"+Password+":Administrator\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background()) // t.Context ends before the clean-up
	//nolint:gosec // whoever runs the tests names the program
	cmd := exec.CommandContext(ctx, binary, append([]string{"serve", "--roost", roost, "--platform"}, platform...)...)
	cmd.Args = append(cmd.Args, "--accounts", accounts, "--addr", "127.0.0.1:0", "--admin-addr", "127.0.0.1:0")
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "TYTO_") }),
		"TYTO_ADMIN_TOKEN="+token)
	cmd.Env = append(cmd.Env, environ...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	hangs := time.AfterFunc(most, cancel) //nolint:forbidigo // of its start, and then of its end: a real program has real time
	t.Cleanup(func() {
		defer cancel()
		hangs.Reset(most)
		defer hangs.Stop()
		cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck // Wait says what became of it
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	for lines := bufio.NewScanner(out); lines.Scan(); {
		switch what, address, _ := strings.Cut(lines.Text(), " "); what {
		case "redfish":
			redfish = address
		case "admin":
			hangs.Stop()
			return address, redfish
		}
	}
	t.Fatal("the node did not start")
	return "", ""
}
