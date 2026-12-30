// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"time"

	"github.com/sineferro/libhootl/clock"
)

const (
	versionLimit = 10 * time.Second // what a tyto has to print its version
	maxVersion   = 4 << 10          // bytes of it
)

// ErrNoVersion is a program that does not say by which roost it reads one, as no tyto does.
var ErrNoVersion = errors.New("fleet: the program does not say which roost it has")

var (
	ownLine    = regexp.MustCompile(`^([0-9A-Za-z.()+-]{1,100})\n`)
	roostLines = regexp.MustCompile(`(?m)^roost ([0-9A-Za-z.()+-]{1,100})\nformat (roost/v[0-9]{1,9})$`)
)

// Roost is what a tyto reads a roost by.
type Roost struct {
	Version string // of the module that it was built with, "unknown" for one from a workspace
	Format  string // of the files, which decides whether it reads them

	Tyto string // the version of the tyto itself, "" where it says none
}

// RoostOf asks a tyto by its --version.
func RoostOf(ctx context.Context, c clock.Clock, tyto string) (Roost, error) {
	ctx, cancel := clock.WithTimeout(ctx, c, versionLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, tyto, "--version") //nolint:gosec // running the program it is given is the point
	cmd.WaitDelay = outputGrace
	out := &first{most: maxVersion}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return Roost{}, fmt.Errorf("%w: %w", ErrNoVersion, err)
	}
	found := roostLines.FindSubmatch(out.b)
	if found == nil {
		return Roost{}, ErrNoVersion
	}
	is := Roost{Version: string(found[1]), Format: string(found[2])}
	if own := ownLine.FindSubmatch(out.b); own != nil {
		is.Tyto = string(own[1])
	}
	return is, nil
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
