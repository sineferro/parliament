// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/files/secret"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/snapshot"
)

func TestCoded(t *testing.T) {
	t.Parallel()
	failed := errors.New("it failed")
	for name, c := range map[string]struct {
		err    error
		starts bool
		want   program.Code
	}{
		"no error":                  {nil, true, 0},
		"before a node is started":  {failed, false, program.Usage},
		"a node that did not start": {fmt.Errorf("fleet: %w", &fleet.StartError{}), false, NotUp},
		"once the nodes are up":     {failed, true, NotUp},
		"a snapshot of others":      {fmt.Errorf("x: %w", &snapshot.Error{Reason: snapshot.OtherRoost}), true, program.Usage},
		"a node that is not there":  {fmt.Errorf("x: %w", &snapshot.Error{Reason: snapshot.NotJoined}), true, NotUp},
		"a port of another width":   {fmt.Errorf("x: %w", snapshot.ErrKeptRoost), false, program.Refused},
		"another site's facts":      {fmt.Errorf("x: %w", snapshot.ErrKeptOther), false, program.Refused},
		"another site's directory":  {fmt.Errorf("x: %w", ErrOtherSite), false, program.Refused},
		"an open directory":         {fmt.Errorf("x: %w", fleet.ErrOpenDir), false, program.Refused},
		"a directory in use":        {fmt.Errorf("x: %w", fleet.ErrDirInUse), false, program.Usage},
		"a file that is open":       {fmt.Errorf("%w: x", secret.ErrOpen), true, program.Refused},
	} {
		if got := program.CodeOf(coded(c.err, c.starts)); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

// A snapshot that is refused is a file of the user's that is wrong, whenever that is found out, and the text says which file and
// why.
func TestARefusedSnapshotIsAWrongFile(t *testing.T) {
	t.Parallel()
	n := serveNode(t, fake.Config{})
	n.roost = "one"
	cfg := attaching(t, n)
	saved := filepath.Join(filepath.Dir(cfg.AttachTokens), "saved")
	d := drive(t, cfg)
	d.act("snapshot", `{"file": "`+saved+`"}`)
	d.stop()
	for name, c := range map[string]struct {
		change func(*Config)
		text   string
	}{
		"another name":  {func(c *Config) { c.Fleet.Name = "another" }, "it is a snapshot of a site of another name"},
		"another roost": {func(*Config) { n.roost = "two" }, "it is a snapshot of nodes that served from another roost: a"},
	} {
		t.Run(name, func(t *testing.T) {
			n.roost = "one"
			cfg := cfg
			cfg.From = saved
			c.change(&cfg)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			err := Run(ctx, cfg, func(Ready) { stop() })
			if err == nil || err.Error() != saved+": "+c.text || program.CodeOf(err) != program.Usage {
				t.Errorf("it ended with %d, %v; want %d, %s", program.CodeOf(err), err, program.Usage, c.text)
			}
		})
	}
}
