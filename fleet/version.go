// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/internal/timeout"
)

const (
	versionLimit = 10 * time.Second // what a tyto has to print its version
	maxVersion   = 4 << 10          // bytes of it
)

// ErrNoVersion is a program that does not say by which roost it reads one, as no tyto does.
var ErrNoVersion = errors.New("fleet: the program does not say which roost it has")

var roostLine = regexp.MustCompile(`(?m)^roost (v[0-9][0-9A-Za-z.+-]{0,99})$`)

// RoostOf is the version of the roost that a tyto was built with, whose rules it reads a roost by.
func RoostOf(ctx context.Context, c clock.Clock, tyto string) (string, error) {
	ctx, cancel := timeout.With(ctx, c, versionLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, tyto, "--version") //nolint:gosec // running the program it is given is the point
	cmd.WaitDelay = outputGrace
	out := &first{most: maxVersion}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoVersion, err)
	}
	found := roostLine.FindSubmatch(out.b)
	if found == nil {
		return "", ErrNoVersion
	}
	return string(found[1]), nil
}

// first keeps the first bytes that are written to it.
type first struct {
	b    []byte
	most int
}

func (f *first) Write(b []byte) (int, error) {
	f.b = append(f.b, b[:min(len(b), f.most-len(f.b))]...)
	return len(b), nil
}
