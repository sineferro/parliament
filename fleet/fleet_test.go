// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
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

	"github.com/sineferro/parliament/site"
)

func (p *peer) flag(name string) string {
	if i := slices.Index(p.Args, "--"+name); i >= 0 {
		return p.Args[i+1]
	}
	return ""
}

func nextExit(t *testing.T, f *Fleet) Exit {
	t.Helper()
	select {
	case e := <-f.Exits():
		return e
	case <-time.After(failsafe):
		t.Fatal("no exit was reported")
		return Exit{}
	}
}

// restart starts name again and answers the process as orders say, then gives what Restart gave.
func (r *rig) restart(ctx context.Context, f *Fleet, name string, orders func(*peer)) error {
	r.t.Helper()
	got := make(chan error, 1)
	go func() { got <- f.Restart(ctx, name) }()
	orders(r.accept())
	select {
	case err := <-got:
		return err
	case <-time.After(failsafe):
		r.t.Fatal("Restart did not return")
		return nil
	}
}

func readInventory(t *testing.T, f *Fleet) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(f.Inventory())
	if err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestCommand(t *testing.T) {
	t.Setenv("TYTO_ROOST", "elsewhere")
	t.Setenv("TYTO_ADMIN_TOKEN", "the caller's own token")
	r := newRig(t, "a", "b")
	r.cfg.Site.Kinds["two"] = site.Kind{Platform: "shelf", Bundle: "b1"}
	r.edit("b", func(e *site.Enclosure) { e.Kind, e.VM = "two", "vms/b.yaml" })
	f, ps := r.up()
	run := r.cfg.Dir
	want := map[string][]string{
		"a": {"serve", "--roost", "the-roost", "--platform", "tray", "--accounts", "the-accounts", "--addr", "127.0.0.1:0",
			"--ipmi-addr", "127.0.0.1:0", "--admin-addr", "unix:" + run + "/a.sock", "--deployment-id", "s/a",
			"--inventory", run + "/a.json", "--end-with-stdin"},
		"b": {"serve", "--roost", "the-roost", "--platform", "shelf", "--accounts", "the-accounts", "--addr", "127.0.0.1:0",
			"--ipmi-addr", "127.0.0.1:0", "--admin-addr", "unix:" + run + "/b.sock", "--deployment-id", "s/b",
			"--inventory", run + "/b.json", "--end-with-stdin", "--bundle", "b1", "--vm", "vms/b.yaml"},
	}
	for name, p := range ps {
		n := f.Node(name)
		if !slices.Equal(p.Args, want[name]) {
			t.Errorf("%s ran as\n%q, want\n%q", name, p.Args, want[name])
		}
		if len(n.Token) < 16 || !slices.Equal(p.Env, []string{"TYTO_ADMIN_TOKEN=" + n.Token,
			"TYTO_ADMIN_READ_TOKEN=" + n.ReadToken}) {
			t.Errorf("%s has the variables %q, want its token alone", name, p.Env)
		}
		if p.Group != p.PID {
			t.Errorf("%s is in the process group of its parent, whose terminal would signal it", name)
		}
		if n.Operator != p.flag("admin-addr") || n.Incarnation != 1 {
			t.Errorf("%s is handed out as %q, incarnation %d", name, n.Operator, n.Incarnation)
		}
	}
	if f.Node("a").Token == f.Node("b").Token {
		t.Error("two nodes share a token")
	}
	if fi, err := os.Stat(run); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the run directory is %v (%v), want 0700", fi.Mode(), err)
	}
}

// Each node has a token of its own that may only read, and keeps it.
func TestReadToken(t *testing.T) {
	r := newRig(t, "a", "b")
	f, ps := r.up()
	first := f.Node("a").ReadToken
	if len(first) < 16 || first == f.Node("a").Token || first == f.Node("b").ReadToken {
		t.Errorf("a has %+v and b has %+v", f.Node("a"), f.Node("b"))
	}
	ps["a"].conn.Write([]byte("exit 3\n"))
	nextExit(t, f)
	var again *peer
	if err := r.restart(t.Context(), f, "a", func(p *peer) { again = p; p.order("announce") }); err != nil {
		t.Fatal(err)
	}
	if f.Node("a").ReadToken != first || !slices.Contains(again.Env, "TYTO_ADMIN_READ_TOKEN="+first) {
		t.Errorf("started again it has %q", again.Env)
	}
}

func TestInsecureFiles(t *testing.T) {
	r := newRig(t, "a")
	r.cfg.InsecureFiles = true
	if _, ps := r.up(); !slices.Contains(ps["a"].Args, "--insecure-files") {
		t.Errorf("the node ran as %q, and refuses accounts that others can read", ps["a"].Args)
	}
}

func TestAddresses(t *testing.T) {
	type at struct{ redfish, ipmi string }
	for _, tc := range []struct {
		name, prefix, address string
		port, ipmiPort        uint16
		a, c                  at
	}{
		{"of loopback", "127.10.0.0/24", "", 8443, 8443,
			at{"127.10.0.1:8443", "127.10.0.1:8443"}, at{"127.10.0.2:8443", "127.10.0.2:8443"}},
		{"from one of a network on", "10.0.5.20/24", "", 443, 623,
			at{"10.0.5.20:443", "10.0.5.20:623"}, at{"10.0.5.21:443", "10.0.5.21:623"}},
		{"up to the last of a network", "10.0.5.253/24", "", 443, 623,
			at{"10.0.5.253:443", "10.0.5.253:623"}, at{"10.0.5.254:443", "10.0.5.254:623"}},
		{"a network of two", "10.0.5.20/31", "", 443, 623,
			at{"10.0.5.20:443", "10.0.5.20:623"}, at{"10.0.5.21:443", "10.0.5.21:623"}},
		{"of IPv6", "fd00::/126", "", 443, 623, at{"[fd00::1]:443", "[fd00::1]:623"}, at{"[fd00::2]:443", "[fd00::2]:623"}},
		{"one for all", "", "10.0.5.20", 65534, 623,
			at{"10.0.5.20:65534", "10.0.5.20:623"}, at{"10.0.5.20:65535", "10.0.5.20:624"}},
		{"none given", "", "", 8443, 8623, at{"127.0.0.1:0", "127.0.0.1:0"}, at{"127.0.0.1:0", "127.0.0.1:0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "a", "b", "c")
			r.cfg.Port, r.cfg.IPMIPort = tc.port, tc.ipmiPort
			if tc.prefix != "" {
				r.cfg.Prefix = netip.MustParsePrefix(tc.prefix)
			}
			if tc.address != "" {
				r.cfg.Address = netip.MustParseAddr(tc.address)
			}
			r.edit("b", func(e *site.Enclosure) { e.Attach = "127.0.0.1:9" })
			r.cfg.Tokens = map[string]string{"b": "of b"}
			_, ps := r.up()
			for name, want := range map[string]at{"a": tc.a, "c": tc.c} {
				if got := (at{ps[name].flag("addr"), ps[name].flag("ipmi-addr")}); got != want {
					t.Errorf("%s listens on %+v, want %+v", name, got, want)
				}
			}
		})
	}
}

func TestInventory(t *testing.T) {
	r := newRig(t, "a", "b", "c", "d", "e")
	r.cfg.Prefix, r.cfg.Port, r.cfg.IPMIPort = netip.MustParsePrefix("127.10.0.0/24"), 8443, 8623
	r.cfg.Site.Kinds["ipmi"] = site.Kind{Platform: "with-ipmi"}
	r.edit("b", func(e *site.Enclosure) { e.Kind = "ipmi" })
	r.edit("c", func(e *site.Enclosure) { e.Attach = "127.0.0.1:9" })
	r.edit("d", func(e *site.Enclosure) {
		e.Attach, e.BMC = "h:1", site.BMC{Redfish: "pod.racks:443", IPMI: "pod.racks:623"}
	})
	r.edit("e", func(e *site.Enclosure) { e.Attach, e.BMC = "h:2", site.BMC{Redfish: "pod.racks:444"} })
	r.cfg.Tokens = map[string]string{"c": "of c", "d": "of d", "e": "of e"}
	r.cfg.Logins = map[string]Login{"c": {"u", "p"}, "d": {"admin", "secret"}}
	f, _ := r.up()
	macs := func(mac string) []any { return []any{map[string]any{"role": "host", "path": "/nic", "mac": mac}} }
	want := []map[string]any{
		{"name": "a", "place": "r1", "unit": 10., "incarnation": 1., "bmcs": []any{map[string]any{"redfish": "127.10.0.1:8443",
			"user": "root", "password": "of s/a", "macs": macs("of s/a")}}},
		{"name": "b", "place": "r1", "unit": 11., "incarnation": 1., "bmcs": []any{map[string]any{"redfish": "127.10.0.2:8443",
			"ipmi": "127.10.0.2:8623", "user": "root", "password": "of s/b", "macs": macs("of s/b")}}},
		{"name": "c", "place": "r1", "unit": 12., "incarnation": 0., "bmcs": []any{},
			"attached": true, "unknown": []any{"bmcs"}},
		{"name": "d", "place": "r1", "unit": 13., "incarnation": 0., "bmcs": []any{map[string]any{"redfish": "pod.racks:443",
			"ipmi": "pod.racks:623", "user": "admin", "password": "secret", "macs": []any{}}},
			"attached": true, "unknown": []any{"macs"}},
		{"name": "e", "place": "r1", "unit": 14., "incarnation": 0., "bmcs": []any{map[string]any{"redfish": "pod.racks:444",
			"user": "", "password": "", "macs": []any{}}},
			"attached": true, "unknown": []any{"ipmi", "login", "macs"}},
	}
	if got := readInventory(t, f); !reflect.DeepEqual(got, want) {
		t.Errorf("the inventory holds\n%v, want\n%v", got, want)
	}
	if fi, err := os.Stat(f.Inventory()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the inventory is %v (%v), want 0600", fi.Mode(), err)
	}
	if got := f.Node("c"); got != (Node{Operator: "127.0.0.1:9", Token: "of c"}) {
		t.Errorf("the attached node is handed out as %+v", got)
	}
}

// Attached nodes may get other tokens and logins, all of them or none, and the inventory has what is so then.
func TestReaccess(t *testing.T) {
	r := newRig(t, "a", "b", "c")
	for _, name := range []string{"b", "c"} {
		r.edit(name, func(e *site.Enclosure) { e.Attach, e.BMC.Redfish = "h:"+name, "h:4"+name })
	}
	r.cfg.Tokens = map[string]string{"b": "b1", "c": "c1"}
	f, _ := r.up()
	started := f.Node("a")
	is := func(what, b, c, user string) {
		t.Helper()
		bmc := readInventory(t, f)[1]["bmcs"].([]any)[0].(map[string]any)
		if f.Node("a") != started || f.Node("b").Token != b || f.Node("c").Token != c || bmc["user"] != user {
			t.Errorf("%s a has %+v, b %+v with %v, and c %+v", what, f.Node("a"), f.Node("b"), bmc, f.Node("c"))
		}
	}
	if err := f.Reaccess(map[string]string{"b": "b2"}, map[string]Login{"b": {"u", "p"}}); !errors.Is(err, ErrToken) {
		t.Errorf("without a token for c it gave %v", err)
	}
	is("after that", "b1", "c1", "")
	if err := f.Reaccess(map[string]string{"b": "b2", "c": "c2"}, map[string]Login{"b": {"u", "p"}}); err != nil {
		t.Error(err)
	}
	is("with other tokens", "b2", "c2", "u")
}

// told gives each line of a log.
type told chan string

func (c told) Write(b []byte) (int, error) {
	c <- string(b)
	return len(b), nil
}

// A disk that is full ends no node and undoes nothing. The inventory follows once it can.
func TestAnInventoryThatCannotBeWritten(t *testing.T) {
	r := newRig(t, "a", "b")
	r.edit("b", func(e *site.Enclosure) { e.Attach, e.BMC.Redfish = "h:1", "h:2" })
	r.cfg.Tokens = map[string]string{"b": "b1"}
	log := make(told, 10)
	r.cfg.Log = slog.New(slog.NewTextHandler(log, nil))
	f, ps := r.up()
	inTheWay := filepath.Join(r.cfg.Dir, "inventory.new")
	if err := os.Mkdir(inTheWay, 0o700); err != nil {
		t.Fatal(err)
	}
	ps["a"].conn.Write([]byte("exit 3\n"))
	nextExit(t, f)
	var again *peer
	if err := r.restart(t.Context(), f, "a", func(p *peer) { again = p; p.order("announce") }); err != nil {
		t.Fatalf("Restart = %v", err)
	}
	again.order("still there")
	if err := f.Reaccess(map[string]string{"b": "b2"}, nil); err != nil || f.Node("b").Token != "b2" {
		t.Errorf("Reaccess = %v, and b has %+v", err, f.Node("b"))
	}
	if got := readInventory(t, f)[0]["incarnation"]; got != 1. {
		t.Fatalf("the inventory was written: %v", got)
	}
	r.advance(rewriteEvery)
	if err := r.clk.BlockUntil(1, failsafe); err != nil { // it was tried again
		t.Fatal(err)
	}
	os.Remove(inTheWay)
	r.clk.Advance(rewriteEvery)
	for _, want := range []string{"level=ERROR", "level=INFO"} {
		select {
		case line := <-log:
			if !strings.Contains(line, want) {
				t.Errorf("it told %q, want %s", line, want)
			}
		case <-time.After(failsafe):
			t.Fatalf("it told nothing of %s", want)
		}
	}
	if got := readInventory(t, f)[0]["incarnation"]; got != 2. {
		t.Errorf("the inventory has run %v at last", got)
	}
	if err := os.Mkdir(inTheWay, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.Reaccess(map[string]string{"b": "b2"}, nil); err != nil || len(log) > 0 {
		t.Errorf("what is so already was written again: %v", err)
	}
	if err := f.Reaccess(map[string]string{"b": "b3"}, nil); err != nil || len(log) != 1 {
		t.Fatalf("a second time that it cannot be written gave %v and %d lines", err, len(log))
	}
	os.Remove(inTheWay)
	r.advance(rewriteEvery)
	for _, want := range []string{"level=ERROR", "level=INFO"} {
		select {
		case line := <-log:
			if !strings.Contains(line, want) {
				t.Errorf("the second time it told %q, want %s", line, want)
			}
		case <-time.After(failsafe):
			t.Fatalf("the second time it told nothing of %s", want)
		}
	}
}

func TestRefusedBeforeAnyStart(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*rig)
		want error
	}{
		{"a prefix with too few addresses", func(r *rig) { r.cfg.Prefix = netip.MustParsePrefix("127.10.0.0/32") }, ErrAddresses},
		{"a network's broadcast", func(r *rig) { r.cfg.Prefix = netip.MustParsePrefix("10.0.5.254/24") }, ErrAddresses},
		{"an address for all of the machine", func(r *rig) {
			r.cfg.Address, r.cfg.Port, r.cfg.IPMIPort = netip.IPv4Unspecified(), 443, 623
		}, ErrAddresses},
		{"too few ports", func(r *rig) {
			r.cfg.Address, r.cfg.Port, r.cfg.IPMIPort = netip.MustParseAddr("10.0.5.20"), 65535, 623
		}, ErrAddresses},
		{"too few ports for IPMI", func(r *rig) {
			r.cfg.Address, r.cfg.Port, r.cfg.IPMIPort = netip.MustParseAddr("10.0.5.20"), 443, 65535
		}, ErrAddresses},
		{"no first port", func(r *rig) { r.cfg.Address, r.cfg.IPMIPort = netip.MustParseAddr("10.0.5.20"), 623 }, ErrAddresses},
		{"no first port for IPMI", func(r *rig) {
			r.cfg.Address, r.cfg.Port = netip.MustParseAddr("10.0.5.20"), 443
		}, ErrAddresses},
		{"a socket path over the limit", func(r *rig) { r.cfg.Dir += strings.Repeat("x", maxSocket) }, ErrSocketPath},
		{"an attached node with no token", func(r *rig) {
			r.edit("a", func(e *site.Enclosure) { e.Attach = "127.0.0.1:9" })
		}, ErrToken},
		{"a name that is no file's", func(r *rig) { r.cfg.Site.Enclosures["../a"] = site.Enclosure{Kind: "plain"} }, ErrName},
		{"a run directory open to others", func(r *rig) {
			os.Mkdir(r.cfg.Dir, 0o700)
			os.Chmod(r.cfg.Dir, 0o750)
		}, ErrOpenDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, "a", "b")
			tc.edit(r)
			r.cfg.Tyto = "/nonexistent" // so that a start would fail in another way
			err := Run(t.Context(), r.cfg, func(*Fleet) error { return nil })
			if !errors.Is(err, tc.want) {
				t.Errorf("Run gave %v, want %v", err, tc.want)
			}
		})
	}
	t.Run("a run directory that another fleet uses", func(t *testing.T) {
		r := newRig(t, "a")
		r.up()
		r.cfg.Tyto = "/nonexistent"
		if err := Run(t.Context(), r.cfg, func(*Fleet) error { return nil }); !errors.Is(err, ErrDirInUse) ||
			!strings.Contains(err.Error(), " "+r.cfg.Dir+": stop it, or give another directory") {
			t.Errorf("Run gave %v, want %v", err, ErrDirInUse)
		}
	})
}

func TestStartsAtMostParallelAtOnce(t *testing.T) {
	r := newRig(t, "a", "b", "c")
	r.cfg.Parallel = 2
	started := make(chan struct{})
	r.run(func(*Fleet) error { close(started); return nil })
	first := r.peers(2)
	r.ln.SetDeadline(time.Now().Add(200 * time.Millisecond)) // a slow machine can only hide a third here
	if c, err := r.ln.Accept(); err == nil {
		c.Close()
		t.Fatal("a third node started beside two that were not ready")
	}
	for _, p := range first {
		p.order("announce")
	}
	r.accept().order("announce")
	select {
	case <-started:
	case <-time.After(failsafe):
		t.Fatal("the fleet did not start")
	}
}

func TestStartThatFails(t *testing.T) {
	never := func(t *testing.T) func(*Fleet) error {
		return func(*Fleet) error { t.Error("the fleet was handed out"); return nil }
	}
	t.Run("an exit", func(t *testing.T) {
		r := newRig(t, "a", "b", "c")
		r.run(never(t))
		ps := r.peers(3)
		ps["a"].order("announce")
		ps["b"].order("say a warning")
		ps["b"].order("say refused: " + strings.Repeat("y", 2*maxLine))
		ps["b"].conn.Write([]byte("exit 4\n"))
		for _, name := range []string{"a", "c"} {
			ps[name].expect("term")
			ps[name].gone()
		}
		var got *StartError
		if err := r.result(); !errors.As(err, &got) || !errors.Is(err, ErrExited) {
			t.Fatalf("Run gave %v, want a StartError of an exit", err)
		}
		want := ("refused: " + strings.Repeat("y", 2*maxLine))[:maxLine]
		if got.Enclosure != "b" || got.Code != 4 || got.Last != want || got.Listen != nil {
			t.Errorf("Run gave %+v", got)
		}
		if token := strings.TrimPrefix(ps["b"].Env[0], "TYTO_ADMIN_TOKEN="); strings.Contains(got.Error(), token) {
			t.Error("the error holds the token")
		}
	})
	t.Run("an address that is taken", func(t *testing.T) {
		tcp, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer tcp.Close()
		udp, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer udp.Close()
		for _, taken := range []net.Addr{tcp.Addr(), udp.LocalAddr()} {
			r := newRig(t, "a")
			r.cfg.Prefix = netip.MustParsePrefix("127.0.0.1/8")
			port := netip.MustParseAddrPort(taken.String()).Port()
			if taken.Network() == "tcp" {
				r.cfg.Port = port
			} else {
				r.cfg.IPMIPort = port
			}
			r.run(never(t))
			p := r.accept()
			p.order("say cannot listen")
			p.conn.Write([]byte("exit 2\n"))
			var got *StartError
			err := r.result()
			if !errors.As(err, &got) || !errors.Is(got.Listen, syscall.EADDRINUSE) {
				t.Fatalf("Run gave %v, want that %s %s is in use", err, taken.Network(), taken)
			}
			for _, part := range []string{"cannot listen", taken.Network() + " " + taken.String(), syscall.EADDRINUSE.Error()} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("Run gave %q, which does not have %q", err, part)
				}
			}
		}
	})
	t.Run("the deadline, with a half of its lines", func(t *testing.T) {
		r := newRig(t, "a")
		r.run(never(t))
		p := r.accept()
		p.order("print redfish 127.0.0.1:1")
		p.order("say stuck")
		r.advance(startDeadline)
		p.expect("term")
		var got *StartError
		if err := r.result(); !errors.As(err, &got) || !errors.Is(err, ErrDeadline) || got.Enclosure != "a" {
			t.Errorf("Run gave %v, want a's deadline", err)
		}
	})
	for name, record := range map[string]string{
		"an address that is none": `[{"redfish": "nonsense", "user": "root", "password": "p"}]`,
		"IPMI at none":            `[{"redfish": "127.0.0.1:1", "ipmi": "nonsense", "user": "root", "password": "p"}]`,
		"a record without end":    `[{"redfish": "127.0.0.1:1", "user": "` + strings.Repeat("r", maxRecord) + `"}]`,
	} {
		path := filepath.Join(t.TempDir(), "a.json")
		os.WriteFile(path, []byte(record), 0o600)
		if b, err := readRecord(path); !errors.Is(err, ErrRecord) {
			t.Errorf("%s gives %.80v, %v, want %v", name, b, err, ErrRecord)
		}
	}
	t.Run("no record of its login", func(t *testing.T) {
		r := newRig(t, "a")
		r.run(never(t))
		r.accept().order("print admin x")
		if err := r.result(); !errors.Is(err, ErrRecord) {
			t.Errorf("Run gave %v, want %v", err, ErrRecord)
		}
	})
	t.Run("no program", func(t *testing.T) {
		r := newRig(t, "a")
		r.cfg.Tyto = "/nonexistent"
		var got *StartError
		err := Run(t.Context(), r.cfg, never(t))
		if !errors.As(err, &got) || !errors.Is(err, os.ErrNotExist) || got.Enclosure != "a" {
			t.Errorf("Run gave %v, want a's missing program", err)
		}
	})
	t.Run("a cancelled context", func(t *testing.T) {
		r := newRig(t, "a")
		r.run(never(t))
		p := r.accept()
		r.cancel()
		p.expect("term")
		if err := r.result(); !errors.Is(err, context.Canceled) {
			t.Errorf("Run gave %v, want the cancel", err)
		}
	})
}

func TestExitAndRestart(t *testing.T) {
	r := newRig(t, "a", "b", "c")
	r.cfg.Site.Kinds["plain"] = site.Kind{Platform: "with-ipmi"}
	r.edit("c", func(e *site.Enclosure) { e.Attach = "127.0.0.1:9" })
	r.cfg.Tokens = map[string]string{"c": "of c"}
	f, ps := r.up()
	before, record := f.Node("a"), readInventory(t, f)[0]
	for _, name := range []string{"a", "c", "nobody"} {
		if err := f.Restart(t.Context(), name); !errors.Is(err, ErrNotExited) {
			t.Fatalf("Restart(%s) = %v, want %v", name, err, ErrNotExited)
		}
	}

	ps["a"].conn.Write([]byte("exit 3\n"))
	if got := nextExit(t, f); got != (Exit{Enclosure: "a", Incarnation: 1, Code: 3}) {
		t.Fatalf("reported %+v, want a's first run with code 3", got)
	}
	var again *peer
	if err := r.restart(t.Context(), f, "a", func(p *peer) { again = p; p.order("announce") }); err != nil {
		t.Fatal(err)
	}
	record["incarnation"] = 2.
	if got := readInventory(t, f)[0]; !reflect.DeepEqual(got, record) {
		t.Errorf("the inventory holds %v, want %v: the same addresses in a new incarnation", got, record)
	}
	before.Incarnation = 2
	if got := f.Node("a"); got != before {
		t.Errorf("the node is handed out as %+v, want %+v", got, before)
	}

	syscall.Kill(again.PID, syscall.SIGKILL)
	if got := nextExit(t, f); got != (Exit{Enclosure: "a", Incarnation: 2, Code: 128 + 9}) {
		t.Fatalf("reported %+v, want a's second run killed", got)
	}
	err := r.restart(t.Context(), f, "a", func(p *peer) { p.conn.Write([]byte("exit 4\n")) })
	if !errors.Is(err, ErrExited) {
		t.Fatalf("Restart = %v, want %v", err, ErrExited)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var left *peer
	if err := r.restart(ctx, f, "a", func(p *peer) { left = p; cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("Restart = %v, want the cancel", err)
	}
	left.expect("term")
	left.gone()
	err = r.restart(t.Context(), f, "a", func(p *peer) { p.order("print admin x") })
	if !errors.Is(err, ErrRecord) {
		t.Fatalf("Restart = %v for a run that wrote no record, want %v", err, ErrRecord)
	}
	if err := r.restart(t.Context(), f, "a", func(p *peer) { again = p; p.order("announce") }); err != nil {
		t.Fatal(err)
	}
	again.conn.Write([]byte("exit 0\n"))
	if got := nextExit(t, f); got != (Exit{Enclosure: "a", Incarnation: 6}) {
		t.Errorf("reported %+v, want a's sixth run and neither that did not start", got)
	}
	ps["b"].order("still there")
}

// A node's end is its own, whoever still holds what it wrote to.
func TestExitOfANodeThatLeftAProcess(t *testing.T) {
	r := newRig(t, "a")
	f, ps := r.up()
	fmt.Fprintln(ps["a"].conn, "leave")
	line, err := ps["a"].r.ReadString('\n')
	pid, _ := strconv.Atoi(strings.TrimSpace(line))
	if pid == 0 {
		t.Fatalf("it left %q, %v", line, err)
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	ps["a"].expect("ok")
	ps["a"].conn.Write([]byte("exit 3\n"))
	if got := nextExit(t, f); got != (Exit{Enclosure: "a", Incarnation: 1, Code: 3}) {
		t.Errorf("reported %+v", got)
	}
	if syscall.Kill(pid, 0) != nil {
		t.Error("the process that it left has ended too")
	}
}

func TestStopOne(t *testing.T) {
	r := newRig(t, "a", "b", "c")
	r.edit("c", func(e *site.Enclosure) { e.Attach = "127.0.0.1:9" })
	r.cfg.Tokens = map[string]string{"c": "of c"}
	f, ps := r.up()
	f.Stop("c")
	stopped := make(chan struct{})
	go func() { defer close(stopped); f.Stop("a") }()
	ps["a"].expect("term")
	ps["a"].gone()
	select {
	case <-stopped:
	case <-time.After(failsafe):
		t.Fatal("the stop did not end")
	}
	f.Stop("a")
	ps["b"].conn.Write([]byte("exit 3\n"))
	if got := nextExit(t, f); got.Enclosure != "b" {
		t.Errorf("reported %+v, which was asked for", got)
	}
	if err := r.restart(t.Context(), f, "a", func(p *peer) { p.order("announce") }); err != nil {
		t.Errorf("Restart = %v", err)
	}
}

func TestStop(t *testing.T) {
	t.Run("a node that ignores SIGTERM is killed after the grace, and no stop is reported", func(t *testing.T) {
		r := newRig(t, "a", "b", "c")
		f, ps := r.up()
		ps["a"].order("deaf")
		ps["b"].order("deaf")
		r.cancel()
		for _, p := range ps {
			p.expect("term")
		}
		ps["c"].gone()
		r.advance(stopGrace - 1)
		ps["a"].order("still there")
		ps["b"].order("still there")
		r.clk.Advance(1)
		ps["a"].gone()
		ps["b"].gone()
		select {
		case e := <-f.Exits():
			t.Errorf("reported %+v", e)
		case <-f.stopped:
		case <-time.After(failsafe):
			t.Error("the stop did not end")
		}
		if err := f.Restart(t.Context(), "a"); !errors.Is(err, ErrStopped) {
			t.Errorf("Restart = %v, want %v", err, ErrStopped)
		}
	})
	t.Run("a panic", func(t *testing.T) {
		r := newRig(t, "a")
		panicked := make(chan any, 1)
		go func() {
			defer func() { panicked <- recover() }()
			Run(context.Background(), r.cfg, func(*Fleet) error { panic("of the caller") })
		}()
		p := r.accept()
		p.order("announce")
		p.expect("term")
		p.gone()
		if got := <-panicked; got != "of the caller" {
			t.Errorf("recovered %v", got)
		}
	})
	t.Run("the caller's end, whose error is Run's, with an exit that nobody read", func(t *testing.T) {
		r := newRig(t, "a", "b")
		mine, up, quit := errors.New("mine"), make(chan struct{}), make(chan struct{})
		r.run(func(*Fleet) error { close(up); <-quit; return mine })
		ps := r.peers(2)
		ps["a"].order("announce")
		ps["b"].order("announce")
		<-up // a node that has gone before that did not start
		ps["a"].conn.Write([]byte("exit 0\n"))
		ps["a"].gone()
		close(quit)
		ps["b"].expect("term")
		if err := r.result(); err != mine {
			t.Errorf("Run gave %v", err)
		}
	})
}

func TestNodesDieWithAKilledParent(t *testing.T) {
	r := newRig(t, strings.Split("a b c d e f g h i j k l m n o p", " ")...)
	b, _ := json.Marshal(r.cfg.Site)
	path := r.cfg.Dir + ".site"
	os.WriteFile(path, b, 0o600)
	cmd := exec.Command(r.cfg.Tyto)
	cmd.Env = append(os.Environ(), parentVar+"="+path)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	ps := r.peers(16)
	for _, p := range ps {
		p.order("announce")
	}
	if n, err := out.Read(make([]byte, 3)); n != 3 {
		t.Fatalf("the parent did not start its fleet: %v", err)
	}
	for _, p := range ps {
		p.order("still there")
	}
	cmd.Process.Kill()
	for _, p := range ps {
		p.gone()
	}
}

func TestLog(t *testing.T) {
	r := newRig(t, "a")
	f, ps := r.up()
	path := filepath.Join(r.cfg.Dir, "a.log")
	ps["a"].order("say from the first run")
	ps["a"].conn.Write([]byte("exit 1\n"))
	nextExit(t, f)
	var p *peer
	if err := r.restart(t.Context(), f, "a", func(q *peer) { p = q; q.order("announce") }); err != nil {
		t.Fatal(err)
	}
	p.order("say from the second")
	p.conn.Write([]byte("exit 1\n"))
	nextExit(t, f)
	if b, _ := os.ReadFile(path); string(b) != "from the first run\nfrom the second\n" {
		t.Errorf("the log holds %q", b)
	}
	if err := r.restart(t.Context(), f, "a", func(q *peer) { p = q; q.order("announce") }); err != nil {
		t.Fatal(err)
	}
	p.order("flood")
	p.order("say the end")
	p.conn.Write([]byte("exit 1\n"))
	nextExit(t, f)
	b, err := os.ReadFile(path)
	if err != nil || len(b) > maxLog || !strings.HasSuffix(string(b), "\nthe end\n") {
		t.Errorf("after a flood the log holds %d bytes (%v), want its end and at most %d", len(b), err, maxLog)
	}
	files, _ := filepath.Glob(path + "*")
	for _, name := range files {
		if fi, err := os.Stat(name); err != nil || fi.Size() > maxLog || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, fi, err)
		}
	}
	if len(files) != 2 {
		t.Errorf("the log is in %q, want it and the one before", files)
	}
}
