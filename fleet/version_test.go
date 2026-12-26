// SPDX-License-Identifier: BSD-3-Clause

package fleet

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"
)

func TestRoostOf(t *testing.T) {
	for name, c := range map[string]struct {
		script, want string
		err          error
	}{
		"a tyto":                   {`test "$1" = --version && printf 'v1\nroost v0.3.0\nformat roost/v1\n'`, "v0.3.0", nil},
		"one that does not say":    {"echo v0.1.0", "", ErrNoVersion},
		"another program":          {"exit 2", "", ErrNoVersion},
		"one that prints for ever": {"yes roost", "", ErrNoVersion},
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
