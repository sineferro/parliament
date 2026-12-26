// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sineferro/roost/clock"
)

// A run directory in which a node of an earlier run still runs is refused, once that had the time to end, also where the site has
// no such enclosure by now.
func TestNodesThatAreLeft(t *testing.T) {
	for _, c := range []struct {
		name string
		ends bool // the node does, while the next run waits for it
		want error
	}{{"one that runs on", false, ErrNodesLeft}, {"one that ends a moment later", true, nil}} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			dir, err := Claim(t.Context(), r.clk, r.cfg.Dir)
			if err != nil {
				t.Fatal(err)
			}
			listen := func(name string) *net.UnixListener {
				l, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(r.cfg.Dir, name+".sock"), Net: "unix"})
				if err != nil {
					t.Fatal(err)
				}
				l.SetUnlinkOnClose(false) // as one that is killed
				t.Cleanup(func() { l.Close() })
				return l
			}
			listen("dead").Close()
			node := listen("gone-from-the-site")
			dir.Close()

			r.run(func(*Fleet) error { return nil })
			looks := int(leftGrace / leftEvery)
			if c.ends {
				if err := r.clk.BlockUntil(1, failsafe); err != nil { // it was seen
					t.Fatal(err)
				}
				node.Close()
				looks = 1
			}
			for range looks {
				r.advance(leftEvery)
			}
			err = r.result()
			if !errors.Is(err, c.want) {
				t.Fatalf("Run gave %v, want %v", err, c.want)
			}
			if c.want != nil && !strings.Contains(err.Error(), "end those of gone-from-the-site, or") {
				t.Errorf("it does not say which: %v", err)
			}
		})
	}
}

// A directory is one claim's until its Close, in the same process too.
func TestClaim(t *testing.T) {
	path := filepath.Join(shortDir(t), "run")
	first, err := Claim(t.Context(), clock.Real(), path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Claim(t.Context(), clock.Real(), path); !errors.Is(err, ErrDirInUse) {
		t.Errorf("a second claim gave %v, want %v", err, ErrDirInUse)
	}
	d, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Errorf("a tyto cannot lock the directory as it starts there: %v", err)
	}
	first.Close()
	second, err := Claim(t.Context(), clock.Real(), path)
	if err != nil {
		t.Fatalf("after the end of the first it gave %v", err)
	}
	second.Close()
}
