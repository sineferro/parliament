// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/site"
)

// The test binary is the tyto of these tests: run as `serve`, it dials the socket that controlVar names, says how it was started,
// and does what it is told there. The socket's end is the process's.
const (
	controlVar = "FLEET_TEST_CONTROL"
	parentVar  = "FLEET_TEST_PARENT"
	failsafe   = 20 * time.Second
)

func TestMain(m *testing.M) {
	switch {
	case len(os.Args) > 1 && os.Args[1] == "serve":
		standIn()
	case os.Getenv(parentVar) != "":
		parent(os.Getenv(parentVar))
	default:
		os.Exit(m.Run())
	}
}

type hello struct {
	Args, Env  []string
	PID, Group int
	Enclosure  string
}

func standIn() {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	flags := map[string]*string{}
	for _, name := range []string{"roost", "platform", "bundle", "accounts", "addr", "ipmi-addr", "admin-addr", "deployment-id",
		"inventory", "vm"} {
		flags[name] = fs.String(name, "", "")
	}
	fs.Parse(os.Args[2:])
	h := hello{Args: os.Args[1:], PID: os.Getpid(), Group: syscall.Getpgrp()}
	_, h.Enclosure, _ = strings.Cut(*flags["deployment-id"], "/")
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "TYTO_") {
			h.Env = append(h.Env, e)
		}
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	conn, err := net.Dial("unix", os.Getenv(controlVar))
	if err != nil {
		os.Exit(99)
	}
	json.NewEncoder(conn).Encode(h)
	orders := make(chan string)
	go func() {
		for s := bufio.NewScanner(conn); s.Scan(); {
			orders <- s.Text()
		}
		os.Exit(98)
	}()
	deaf := false
	for {
		select {
		case <-term:
			fmt.Fprintln(conn, "term")
			if !deaf {
				os.Exit(0)
			}
		case order := <-orders:
			verb, arg, _ := strings.Cut(order, " ")
			switch verb {
			case "announce":
				announce(flags)
			case "print":
				fmt.Println(arg)
			case "say":
				fmt.Fprintln(os.Stderr, arg)
			case "flood":
				os.Stderr.Write(bytes.Repeat([]byte("0123456789abcde\n"), 3*maxLog/16))
			case "leave":
				left := exec.Command("sleep", "1000")
				left.Stdout, left.Stderr = os.Stdout, os.Stderr
				left.Start()
				fmt.Fprintln(conn, left.Process.Pid)
			case "deaf":
				deaf = true
			case "exit":
				code, _ := strconv.Atoi(arg)
				os.Exit(code)
			}
			fmt.Fprintln(conn, "ok")
		}
	}
}

// announce does what tyto does once it listens, in its order. Like tyto, it cannot listen on a socket that is there.
func announce(flags map[string]*string) {
	bound := func(addr string, base int) string {
		host, port, _ := net.SplitHostPort(addr)
		if port == "0" {
			port = strconv.Itoa(base + os.Getpid()%10000)
		}
		return net.JoinHostPort(host, port)
	}
	path := strings.TrimPrefix(*flags["admin-addr"], "unix:")
	if _, err := net.Listen("unix", path); err != nil {
		fmt.Fprintln(os.Stderr, "cannot listen")
		os.Exit(2)
	}
	redfish, ipmi := bound(*flags["addr"], 40000), ""
	record := map[string]any{"node": 1, "redfish": redfish, "user": "root", "password": "of " + *flags["deployment-id"],
		"macs": []map[string]string{{"role": "host", "path": "/nic", "mac": "of " + *flags["deployment-id"]}}}
	if *flags["platform"] == "with-ipmi" {
		ipmi = bound(*flags["ipmi-addr"], 50000)
		record["ipmi"] = ipmi
	}
	b, _ := json.Marshal([]any{record})
	os.WriteFile(*flags["inventory"], b, 0o600)
	fmt.Printf("redfish %s\nadmin %s\n", redfish, path)
	if ipmi != "" {
		fmt.Printf("ipmi %s\n", ipmi)
	}
}

// parent runs a fleet of the site in the file named, and lasts until it is killed. Threads end all the while that it starts.
func parent(path string) {
	var s *site.Site
	b, _ := os.ReadFile(path)
	json.Unmarshal(b, &s)
	exe, _ := os.Executable()
	cfg := Config{Site: s, Name: "s", Tyto: exe, Dir: strings.TrimSuffix(path, ".site"), Parallel: 16, Clock: clock.Real()}
	up := make(chan struct{})
	for range 8 {
		go func() {
			for {
				select {
				case <-up:
					return
				default:
				}
				ended := make(chan struct{})
				go func() {
					defer close(ended)
					runtime.LockOSThread() // so that the thread ends with the goroutine
				}()
				<-ended
			}
		}()
	}
	err := Run(context.Background(), cfg, func(*Fleet) error {
		close(up)
		fmt.Println("up")
		select {}
	})
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

type peer struct {
	hello
	t    *testing.T
	conn net.Conn
	r    *bufio.Reader
}

func (p *peer) order(line string) {
	p.t.Helper()
	fmt.Fprintln(p.conn, line)
	p.expect("ok")
}

func (p *peer) expect(want string) {
	p.t.Helper()
	p.conn.SetReadDeadline(time.Now().Add(failsafe))
	if got, err := p.r.ReadString('\n'); err != nil || got != want+"\n" {
		p.t.Fatalf("%s said %q (%v), want %q", p.Enclosure, got, err, want)
	}
}

// gone waits for the process's end.
func (p *peer) gone() {
	p.t.Helper()
	p.conn.SetReadDeadline(time.Now().Add(failsafe))
	for {
		_, err := p.r.ReadString('\n')
		if errors.Is(err, os.ErrDeadlineExceeded) {
			p.t.Fatalf("%s still runs", p.Enclosure)
		}
		if err != nil {
			return
		}
	}
}

type rig struct {
	t      *testing.T
	ln     *net.UnixListener
	clk    *clock.Driven
	cfg    Config
	cancel context.CancelFunc
	ended  chan error // what Run gave
}

// shortDir is a directory whose sockets' paths are short wherever the system keeps temporary files.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "fl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// newRig is a site of the named enclosures, each of the kind plain.
func newRig(t *testing.T, names ...string) *rig {
	t.Helper()
	dir := shortDir(t)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "control"), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	t.Setenv(controlVar, filepath.Join(dir, "control"))
	t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0") // or each stand-in takes a second to exit under -race
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := &site.Site{Kinds: map[string]site.Kind{"plain": {Platform: "tray"}}, Enclosures: map[string]site.Enclosure{}}
	for i, name := range names {
		s.Enclosures[name] = site.Enclosure{Kind: "plain", At: site.Position{Place: "r1", Unit: 10 + i}}
	}
	clk := clock.NewDriven(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	return &rig{t: t, ln: ln, clk: clk, cfg: Config{Site: s, Name: "s", Tyto: exe, Roost: "the-roost", Accounts: "the-accounts",
		Dir: filepath.Join(dir, "run"), Parallel: 8, Clock: clk}}
}

func (r *rig) edit(name string, f func(*site.Enclosure)) {
	e := r.cfg.Site.Enclosures[name]
	f(&e)
	r.cfg.Site.Enclosures[name] = e
}

func (r *rig) run(use func(*Fleet) error) {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.ended = make(chan error, 1)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r.ended <- Run(ctx, r.cfg, use)
	}()
	r.t.Cleanup(func() {
		cancel()
		select {
		case <-ended:
		case <-time.After(failsafe):
			r.t.Error("Run did not return")
		}
	})
}

func (r *rig) result() error {
	r.t.Helper()
	select {
	case err := <-r.ended:
		return err
	case <-time.After(failsafe):
		r.t.Fatal("Run did not return")
		return nil
	}
}

func (r *rig) accept() *peer {
	r.t.Helper()
	r.ln.SetDeadline(time.Now().Add(failsafe))
	conn, err := r.ln.Accept()
	if err != nil {
		r.t.Fatalf("no node came: %v", err)
	}
	r.t.Cleanup(func() { conn.Close() })
	p := &peer{t: r.t, conn: conn, r: bufio.NewReader(conn)}
	conn.SetReadDeadline(time.Now().Add(failsafe))
	line, err := p.r.ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &p.hello) != nil {
		r.t.Fatalf("a node said nothing: %v", err)
	}
	return p
}

// peers is the next n nodes to start, by enclosure.
func (r *rig) peers(n int) map[string]*peer {
	r.t.Helper()
	ps := map[string]*peer{}
	for range n {
		p := r.accept()
		ps[p.Enclosure] = p
	}
	return ps
}

// up runs the fleet until every node of it that is not attached has started. The fleet lasts until the rig is cancelled.
func (r *rig) up() (*Fleet, map[string]*peer) {
	r.t.Helper()
	fleets, quit := make(chan *Fleet), make(chan struct{})
	r.run(func(f *Fleet) error {
		fleets <- f
		<-quit
		return nil
	})
	r.t.Cleanup(func() { close(quit) })
	n := 0
	for _, e := range r.cfg.Site.Enclosures {
		if e.Attach == "" {
			n++
		}
	}
	ps := r.peers(n)
	for _, p := range ps {
		p.order("announce")
	}
	select {
	case f := <-fleets:
		return f, ps
	case <-time.After(failsafe):
		r.t.Fatal("the fleet did not start")
		return nil, nil
	}
}

func (r *rig) advance(d time.Duration) {
	r.t.Helper()
	if err := r.clk.BlockUntil(1, failsafe); err != nil {
		r.t.Fatal(err)
	}
	r.clk.Advance(d)
}
