// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
)

func TestRoostOf(t *testing.T) {
	for name, c := range map[string]struct {
		script string
		want   Roost
		err    error
	}{
		"a tyto": {`test "$1" = --version && printf 'v1\nroost v0.3.0\nformat roost/v1\n'`,
			Roost{"v0.3.0", "roost/v1", "v1"}, nil},
		"one from a workspace":     {`printf 'f00\nroost unknown\nformat roost/v2\n'`, Roost{"unknown", "roost/v2", "f00"}, nil},
		"one that does not say":    {"echo v0.1.0", Roost{}, ErrNoVersion},
		"another program":          {"exit 2", Roost{}, ErrNoVersion},
		"one that prints for ever": {"yes roost", Roost{}, ErrNoVersion},
	} {
		t.Run(name, func(t *testing.T) {
			tyto := filepath.Join(t.TempDir(), "tyto")
			if err := os.WriteFile(tyto, []byte("#!/bin/sh\n"+c.script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			clk := clock.Real()
			if name == "one that prints for ever" {
				clk = hasty{clk}
			}
			got, err := RoostOf(t.Context(), clk, tyto)
			if got != c.want || !errors.Is(err, c.err) {
				t.Errorf("it gives %q, %v", got, err)
			}
		})
	}
}

// hasty has every limit reached at once.
type hasty struct{ clock.Clock }

func (h hasty) AfterFunc(_ time.Duration, f func()) clock.Timer {
	return h.Clock.AfterFunc(time.Millisecond, f)
}
