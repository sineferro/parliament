// SPDX-License-Identifier: BSD-3-Clause

// Package fleet runs the processes of a site's nodes: it starts them, says when one ends, and stops them all.
package fleet

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/site"
)

const (
	startDeadline = 2 * time.Minute  // from a process's start to its addresses
	rewriteEvery  = time.Second      // between two tries to write an inventory that could not be written
	stopGrace     = 10 * time.Second // from SIGTERM to SIGKILL
	maxSocket     = 103              // bytes in a unix socket's path on macOS and the BSDs, 4 fewer than on Linux
)

// What Run refuses before it starts anything.
var (
	ErrName       = errors.New("fleet: an enclosure's name cannot name a file")
	ErrToken      = errors.New("fleet: an attached enclosure has no token")
	ErrAddresses  = errors.New("fleet: the BMCs have no such addresses: too few of them, or of ports, or not one machine's own")
	ErrSocketPath = errors.New("fleet: a unix socket's path would be too long: give a run directory with a shorter path")
	ErrOpenDir    = errors.New("open to its group or others")
	ErrDirInUse   = errors.New("another process has the directory")
	ErrNodesLeft  = errors.New("nodes that an earlier run left still run")
)

// Why a node did not start, in a StartError.
var (
	ErrProgram  = errors.New("its program cannot be run")
	ErrExited   = errors.New("it exited before it was ready")
	ErrDeadline = errors.New("it was not ready in time")
	ErrRecord   = errors.New("it left no record of its addresses and login")
)

// What Restart refuses.
var (
	ErrNotExited = errors.New("fleet: the enclosure has no node that was started here and has exited")
	ErrStopped   = errors.New("fleet: the fleet is stopped")
)

// StartError is a node that did not start. Code is its exit code where it exited, and Last the last line it wrote to stderr.
// Listen is why nothing can listen on an address that it was given, a *net.OpError, where it exited and that is so: tyto does not
// say.
type StartError struct {
	Enclosure string
	Code      int
	Last      string
	Err       error
	Listen    error
}

func (e *StartError) Error() string {
	s := fmt.Sprintf("fleet: %s did not start: %v", e.Enclosure, e.Err)
	if e.Err == ErrExited {
		s += fmt.Sprintf(", with code %d", e.Code)
	}
	if e.Last != "" {
		s += ": " + e.Last
	}
	if e.Listen != nil {
		s += ": " + e.Listen.Error()
	}
	return s
}

func (e *StartError) Unwrap() error { return e.Err }

// Config is what a fleet is made of.
type Config struct {
	Site     *site.Site
	Name     string // the site's: with an enclosure's it draws the identity of its node
	Tyto     string // the program
	Roost    string
	Accounts string // the file of the accounts of every node that is started
	// InsecureFiles has the nodes take that file though others than its owner can read it, which they refuse else.
	InsecureFiles bool
	Dir           string            // the run directory, of this fleet alone; made where there is none
	Tokens        map[string]string // the operator API's, of each attached enclosure
	Logins        map[string]Login  // for the BMCs of attached enclosures, as far as they are known
	// Prefix gives each node an address of its own, in the order of their names, for Redfish at Port, over TCP, and IPMI at
	// IPMIPort, over UDP. The first is the prefix's own address, or the one after it where that is the network's.
	Prefix netip.Prefix
	// Address, in place of Prefix, is that of every node, and the ports are those of the first, each next one having the next.
	// With neither they share 127.0.0.1, each at ports that the system picks.
	Address  netip.Addr
	Port     uint16
	IPMIPort uint16
	Parallel int          // how many nodes may be starting at once
	Log      *slog.Logger // nil for none
	Clock    clock.Clock  // the wall's, never the site's: that may stand still, and a node must still be stopped
}

// Node is where a node's operator API is, as host:port or unix:PATH, and the token it takes. Both outlast a restart. ReadToken
// is that which may only read, "" for an attached one. Incarnation is how many times its process was
// started here, so 0 for an attached one.
type Node struct {
	Operator, Token, ReadToken string
	Incarnation                int
}

// Exit is a node that ended by itself. Code is 128 and the signal's number where a signal ended it.
type Exit struct {
	Enclosure         string
	Incarnation, Code int
}

// Fleet is the nodes of a site, all started. It is safe for concurrent use.
type Fleet struct {
	cfg     Config
	nodes   map[string]*node
	exits   chan Exit
	stop    func() // ends every node, once, and returns when all have ended
	stopped chan struct{}
	// Listed is what the file of the inventory has, nil for the Records. Relist writes it anew.
	Listed func() []Record
	again  sync.WaitGroup // keepInventory's, which is over once the fleet is stopped

	writing sync.Mutex // of the inventory's file and of what follows. It is taken before mu
	behind  bool       // the inventory is not what the fleet is, and is tried for

	mu       sync.Mutex // of what follows, and of the nodes' and processes' changing members
	stopping bool
}

type node struct {
	Node
	attached      bool
	redfish, ipmi string // the addresses to listen on
	bmc           BMC
	proc          *process // the last one started
}

// Run is that of a Dir which it claims and closes.
func Run(ctx context.Context, cfg Config, use func(*Fleet) error) error {
	dir, err := Claim(ctx, cfg.Clock, cfg.Dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Run(ctx, cfg, use)
}

// Run starts the nodes of a site in the directory, which is in place of cfg's, and calls use once all are up. They are stopped
// when use returns or panics and when ctx ends, and have ended when Run returns. A node that does not start stops the others, and
// is the error.
func (d *Dir) Run(ctx context.Context, cfg Config, use func(*Fleet) error) error {
	cfg.Dir = d.path
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	f, err := prepare(cfg)
	if err != nil {
		return err
	}
	ctx, fail := context.WithCancelCause(ctx)
	defer fail(nil)
	defer f.stop()
	defer context.AfterFunc(ctx, f.stop)()
	if err := f.start(ctx, fail); err != nil {
		return err
	}
	return use(f)
}

func prepare(cfg Config) (*Fleet, error) {
	f := &Fleet{cfg: cfg, nodes: map[string]*node{}, exits: make(chan Exit), stopped: make(chan struct{})}
	f.stop = sync.OnceFunc(f.stopAll)
	next := cfg.addresses()
	for _, name := range slices.Sorted(maps.Keys(cfg.Site.Enclosures)) {
		n := &node{}
		f.nodes[name] = n
		if to := cfg.Site.Enclosures[name].Attach; to != "" {
			n.attached, n.Node = true, Node{Operator: to, Token: cfg.Tokens[name]}
			if n.Token == "" {
				return nil, fmt.Errorf("%w: %s", ErrToken, name)
			}
			bmc, login := cfg.Site.Enclosures[name].BMC, cfg.Logins[name]
			n.bmc = BMC{Redfish: bmc.Redfish, IPMI: bmc.IPMI, User: login.User, Password: login.Password, MACs: []MAC{}}
			continue
		}
		if name == "" || strings.ContainsAny(name, "/\x00") {
			return nil, fmt.Errorf("%w: %q", ErrName, name)
		}
		if len(f.path(name, ".sock")) > maxSocket {
			return nil, ErrSocketPath
		}
		n.Node = Node{Operator: "unix:" + f.path(name, ".sock"), Token: rand.Text(), ReadToken: rand.Text()}
		redfish, ipmi, ok := next()
		if !ok {
			return nil, ErrAddresses
		}
		n.redfish, n.ipmi = redfish.String(), ipmi.String()
	}
	return f, nil
}

// addresses gives the next node's at each call, until there are none.
func (cfg Config) addresses() func() (redfish, ipmi netip.AddrPort, ok bool) {
	// The inventory is to say where a BMC is, and an address that stands for all of a machine's does not.
	single := func(a netip.Addr) bool { return a.IsValid() && !a.IsUnspecified() && !a.IsMulticast() }
	switch {
	case cfg.Prefix.IsValid():
		addr := cfg.Prefix.Addr()
		// A prefix of one address or two has none that is the network's.
		if addr.BitLen()-cfg.Prefix.Bits() > 1 && addr == cfg.Prefix.Masked().Addr() {
			addr = addr.Next()
		}
		return func() (redfish, ipmi netip.AddrPort, ok bool) {
			redfish, ipmi = netip.AddrPortFrom(addr, cfg.Port), netip.AddrPortFrom(addr, cfg.IPMIPort)
			ok = single(addr) && cfg.Prefix.Contains(addr) && !broadcast(cfg.Prefix, addr)
			addr = addr.Next()
			return redfish, ipmi, ok
		}
	case cfg.Address.IsValid():
		port, ipmiPort := int(cfg.Port), int(cfg.IPMIPort)
		return func() (redfish, ipmi netip.AddrPort, ok bool) {
			redfish = netip.AddrPortFrom(cfg.Address, uint16(port))  //nolint:gosec // one that does not fit is not ok
			ipmi = netip.AddrPortFrom(cfg.Address, uint16(ipmiPort)) //nolint:gosec // the same
			ok = single(cfg.Address) && min(port, ipmiPort) > 0 && max(port, ipmiPort) <= math.MaxUint16
			port++
			ipmiPort++
			return redfish, ipmi, ok
		}
	}
	free := netip.MustParseAddrPort("127.0.0.1:0")
	return func() (redfish, ipmi netip.AddrPort, ok bool) { return free, free, true }
}

// broadcast says whether an address of the prefix reaches all of its network. Loopback has none that matters.
func broadcast(p netip.Prefix, a netip.Addr) bool {
	return a.Is4() && !a.IsLoopback() && p.Bits() < 31 && !p.Contains(a.Next())
}

// path is a file of an enclosure's. Each has a suffix, and the fleet's own has none, so that no name can take another's file.
func (f *Fleet) path(enclosure, suffix string) string {
	return filepath.Join(f.cfg.Dir, enclosure+suffix)
}

// LogFile is what the node of an enclosure says of itself, in the run directory of its fleet.
func LogFile(dir, enclosure string) string { return filepath.Join(dir, enclosure+".log") }

// Node is the node of an enclosure of the site.
func (f *Fleet) Node(enclosure string) Node {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nodes[enclosure].Node
}

// Reaccess gives attached enclosures other tokens and logins. Where one would be without a token, nothing changes.
func (f *Fleet) Reaccess(tokens map[string]string, logins map[string]Login) error {
	changed, err := f.reaccess(tokens, logins)
	if changed {
		f.keepInventory()
	}
	return err
}

func (f *Fleet) reaccess(tokens map[string]string, logins map[string]Login) (changed bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(f.nodes)) {
		if f.nodes[name].attached && tokens[name] == "" {
			return false, fmt.Errorf("%w: %s", ErrToken, name)
		}
	}
	for name, n := range f.nodes {
		if !n.attached {
			continue
		}
		login := Login{n.bmc.User, n.bmc.Password}
		changed = changed || n.Token != tokens[name] || login != logins[name]
		n.Token, n.bmc.User, n.bmc.Password = tokens[name], logins[name].User, logins[name].Password
	}
	return changed, nil
}

// Exits gives each node that ends by itself after it was up, for one reader. Nothing comes once the fleet is stopped.
func (f *Fleet) Exits() <-chan Exit { return f.exits }

// start starts every node, and has fail end ctx at the first that does not start.
func (f *Fleet) start(ctx context.Context, fail context.CancelCauseFunc) error {
	var wg sync.WaitGroup
	slots := make(chan struct{}, max(1, f.cfg.Parallel))
	for _, name := range slices.Sorted(maps.Keys(f.nodes)) {
		if f.nodes[name].attached {
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			p, err := f.spawn(name)
			if err == nil {
				err = f.ready(ctx, name, p)
			}
			if err != nil {
				fail(err)
			}
		})
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	f.writing.Lock()
	defer f.writing.Unlock()
	return f.writeInventory()
}

// Restart starts a node again that has exited, at the addresses it had, and returns once it is up. After an error it is down, and
// may be started again.
func (f *Fleet) Restart(ctx context.Context, enclosure string) error {
	if n := f.nodes[enclosure]; n == nil || n.attached {
		return ErrNotExited
	}
	p, err := f.spawn(enclosure)
	if err != nil {
		return err
	}
	if err = f.ready(ctx, enclosure, p); err != nil {
		f.end(p)
		return err
	}
	f.keepInventory()
	return nil
}

// Stop ends the node of an enclosure as the end of the fleet does, and returns when it has. Exits does not give it, and Restart
// starts it again. One that is attached goes on.
func (f *Fleet) Stop(enclosure string) {
	f.mu.Lock()
	p := f.nodes[enclosure].proc
	f.mu.Unlock()
	if p != nil {
		f.end(p)
	}
}

// ready waits until a process is up.
func (f *Fleet) ready(ctx context.Context, name string, p *process) error {
	deadline := f.cfg.Clock.NewTimer(startDeadline)
	defer deadline.Stop()
	select {
	case <-p.announced:
	case <-p.done:
	case <-deadline.C():
		return &StartError{Enclosure: name, Last: p.log.last(), Err: ErrDeadline}
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	b, err := readRecord(f.path(name, ".json"))
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.nodes[name]
	switch {
	case f.stopping:
		return ErrStopped
	case p.exited:
		return &StartError{Enclosure: name, Code: p.code, Last: p.log.last(), Err: ErrExited,
			Listen: tryListen(n.redfish, n.ipmi)}
	case err != nil:
		return &StartError{Enclosure: name, Last: p.log.last(), Err: err}
	}
	n.bmc, n.redfish = b, b.Redfish
	if b.IPMI != "" {
		n.ipmi = b.IPMI
	}
	p.up = true
	return nil
}

// tryListen is why a node's addresses cannot be listened on, nil where they can.
func tryListen(redfish, ipmi string) error {
	l, err := net.Listen("tcp", redfish)
	if err != nil {
		return err
	}
	l.Close()
	c, err := net.ListenPacket("udp", ipmi)
	if err != nil {
		return err
	}
	return c.Close()
}

func (f *Fleet) stopAll() {
	f.mu.Lock()
	f.stopping = true
	var ps []*process
	for _, n := range f.nodes {
		if n.proc != nil {
			ps = append(ps, n.proc)
		}
	}
	f.mu.Unlock()
	f.end(ps...)
	close(f.stopped)
	f.again.Wait()
}

// end stops processes together, by SIGTERM and after a grace by SIGKILL, and returns when they have ended. What a node runs for
// itself, as the program of a virtual machine, is in a group of its own and ends with the node: tyto sees to that.
func (f *Fleet) end(ps ...*process) {
	f.mu.Lock()
	for _, p := range ps {
		p.ended = true
	}
	f.mu.Unlock()
	for _, p := range ps {
		p.cmd.Process.Signal(syscall.SIGTERM) //nolint:errcheck // it may have ended already
	}
	grace := f.cfg.Clock.NewTimer(stopGrace)
	defer grace.Stop()
	for _, p := range ps {
		select {
		case <-p.done:
			continue
		case <-grace.C():
		}
		break
	}
	for _, p := range ps {
		p.group.Kill()
	}
	for _, p := range ps {
		<-p.done
	}
}
