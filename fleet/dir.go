// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sineferro/roost/clock"
)

const (
	leftGrace = 5 * time.Second        // for the nodes of a parliament that was killed to end
	leftEvery = 100 * time.Millisecond // between two looks at them
)

// Dir is a run directory that this process alone has, until Close.
type Dir struct {
	path string
	lock *os.File
}

// Claim makes a run directory where there is none, and holds it. One that is open to others is refused, and so is one that
// another process has, or in which nodes of an earlier run still run.
func Claim(ctx context.Context, clk clock.Clock, path string) (*Dir, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s is %w: chmod 700", path, ErrOpenDir)
	}
	// A file, as each tyto locks the directory for a moment to make its socket there, and would wait a second in vain.
	lock, err := os.OpenFile(filepath.Join(path, "lock"), os.O_RDONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a descriptor fits
	if errors.Is(err, syscall.EWOULDBLOCK) {
		err = fmt.Errorf("%w %s: stop it, or give another directory", ErrDirInUse, path)
	} else if err != nil {
		err = fmt.Errorf("%s cannot be locked: %w", path, err)
	}
	if err == nil {
		err = waitForLeft(ctx, clk, path)
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &Dir{path: path, lock: lock}, nil
}

// Close lets the directory go.
func (d *Dir) Close() error { return d.lock.Close() }

// waitForLeft waits until no node of an earlier run is left, and not for long.
func waitForLeft(ctx context.Context, clk clock.Clock, dir string) error {
	for waited := time.Duration(0); ; waited += leftEvery {
		names, err := left(ctx, dir)
		if err != nil || len(names) == 0 {
			return err
		}
		if waited >= leftGrace {
			return fmt.Errorf("%w in %s: end those of %s, or give another directory", ErrNodesLeft, dir,
				strings.Join(names, ", "))
		}
		pause := clk.NewTimer(leftEvery)
		select {
		case <-pause.C():
		case <-ctx.Done():
			pause.Stop()
			return context.Cause(ctx)
		}
	}
}

// left is the enclosures whose nodes an earlier run left in a directory, whatever its site was. A PID would not tell: after a
// restart, or on another computer, it is another program's.
func left(ctx context.Context, dir string) ([]string, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		name, is := strings.CutSuffix(f.Name(), ".sock")
		if !is {
			continue
		}
		c, err := new(net.Dialer).DialContext(ctx, "unix", filepath.Join(dir, f.Name()))
		if err == nil {
			c.Close()
		}
		if err == nil || errors.Is(err, syscall.EAGAIN) { // the second is of one that hangs, with many who wait for it
			names = append(names, name)
		}
	}
	return names, nil
}
