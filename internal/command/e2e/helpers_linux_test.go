// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/testing/await"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/internal/realnode"
)

// operated is a running parliament, as its operator sees it.
type operated struct {
	*testing.T
	ctx         context.Context
	base, token string
	seen        uint64 // the last event read
	kill        func() // ends parliament at once, and returns when it has ended
}

func (o *operated) call(method, path, body string, into any) int {
	o.Helper()
	req, err := http.NewRequestWithContext(o.ctx, method, o.base+path, strings.NewReader(body))
	if err != nil {
		o.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+o.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		o.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if into != nil && json.Unmarshal(b, into) != nil {
		o.Fatalf("%s %s answered %d %q", method, path, res.StatusCode, b)
	}
	return res.StatusCode
}

type event struct {
	Seq                         uint64
	Kind, Enclosure, Key, Value string
	Source                      source
}

type source struct{ Incarnation int }

// until reads events on until each of the wanted has come, in any order, and gives all that it read.
func (o *operated) until(want ...event) (read []event) {
	o.Helper()
	for len(want) > 0 {
		var page struct {
			Changes []event
			Seq     uint64
		}
		o.call("GET", "/v0/changes?wait=10s&after="+strconv.FormatUint(o.seen, 10), "", &page)
		if o.ctx.Err() != nil {
			o.Fatalf("still to come are %+v", want)
		}
		o.seen = page.Seq
		for _, e := range page.Changes {
			read = append(read, e)
			e.Seq = 0
			want = slices.DeleteFunc(want, func(w event) bool { return w == e })
		}
	}
	return read
}

func (o *operated) why() []string {
	o.Helper()
	var s struct{ Why []string }
	o.call("GET", "/v0/status", "", &s)
	return s.Why
}

// pidOf is the process of a node, which alone has its record's path among its arguments.
func pidOf(t *testing.T, run, name string) int {
	t.Helper()
	record := []byte("\x00" + filepath.Join(run, name+".json") + "\x00")
	dirs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, file := range dirs {
		if b, err := os.ReadFile(file); err == nil && bytes.Contains(b, record) {
			pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(file)))
			return pid
		}
	}
	t.Fatalf("%s has no process", name)
	return 0
}

// launch serves a site of real nodes by the command itself. stop ends it as its user does, and says how it ended.
func launch(t *testing.T, run, text string, more ...string) (o *operated, stop func() error) {
	t.Helper()
	tyto, roost := realnode.Need(t)
	programs := []string{"--tyto", tyto, "--roost", roost, "--accounts", accountsBeside(run)}
	return launchWith(t, run, text, append(programs, more...)...)
}

// launchWith is launch for a site that may have no node to start.
func launchWith(t *testing.T, run, text string, more ...string) (o *operated, stop func() error) {
	t.Helper()
	file := filepath.Join(filepath.Dir(run), "real.yaml")
	os.WriteFile(file, []byte(text), 0o600)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	// At 127.0.0.1 another program could take the port of a node that ended, before the node is started again.
	host, _, _ := strings.Cut(isolate.Loopback(), ":")
	args := []string{"serve", file, "--dir", run, "--prefix", host + "/8", "--port", "0"}
	cmd := exec.CommandContext(ctx, os.Args[0], append(args, more...)...)
	cmd.Env = append(os.Environ(), asMain+"=1")
	cmd.Stderr = t.Output()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var result error
	ended := make(chan struct{})
	lines := bufio.NewReader(stdout)
	first, err := lines.ReadBytes('\n')
	go func() { defer close(ended); io.Copy(t.Output(), lines); result = cmd.Wait() }()
	t.Cleanup(func() { cancel(); <-ended })
	if err != nil {
		t.Fatalf("it was never ready: %v", err)
	}
	var ready struct{ API, TokenFile, Inventory string }
	if err := json.Unmarshal(first, &ready); err != nil || ready.Inventory != filepath.Join(run, "inventory") {
		t.Fatalf("it is ready with %s, %v", first, err)
	}
	token, err := os.ReadFile(ready.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	o = &operated{T: t, ctx: ctx, base: ready.API, token: strings.TrimSpace(string(token)),
		kill: func() { cmd.Process.Kill(); <-ended }}
	return o, func() error {
		t.Helper()
		cmd.Process.Signal(syscall.SIGTERM)
		await.Within(t, ended, "its end")
		return result
	}
}

// runDir is a run directory to be, with a path short enough for sockets.
func runDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(isolate.SocketDir(t), "run")
}

func accountsBeside(run string) string {
	file := filepath.Join(filepath.Dir(run), "accounts")
	os.WriteFile(file, []byte("admin:0123456789abcdef:Administrator\n"), 0o600)
	os.Chmod(file, 0o600) // a group of a lab may have opened it
	return file
}

func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

// tooBusy is what a run says of which every step held, and in which a node was later than parliament lets pass by the wall.
var tooBusy = regexp.MustCompile(`validity is not as wanted: wanted valid, had \["late"(,"missed")?\]\n$`)

// runHeld is a run of which every step is to hold. A busy machine makes a node late now and then, so such a run is made once
// more. Acts that are always late are a fault of parliament's, and fail the test.
func runHeld(t *testing.T, args ...string) (stderr string) {
	t.Helper()
	for again := true; ; again = false {
		var b bytes.Buffer
		switch code := runMain(t, &b, append([]string{"run"}, args...)...); {
		case code == 0:
			return b.String()
		case again && code == int(exitcode.Findings) && tooBusy.Match(b.Bytes()):
			t.Log("every step held and a node was late, so it is run again")
		default:
			t.Errorf("it ended with %d and said:\n%s", code, &b)
			return b.String()
		}
	}
}

func runMain(t *testing.T, stderr io.Writer, args ...string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), asMain+"=1")
	cmd.Stderr = stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode()
}
