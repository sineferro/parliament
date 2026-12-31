// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"context"
	"io"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/serve"
	"github.com/sineferro/parliament/scenario"
	"github.com/sineferro/parliament/site"
)

// A scenario is told where each BMC is, and of which a person gave the address: a wrong one would pass for a dark BMC.
func TestEnclosuresOfAScenario(t *testing.T) {
	s := &site.Site{Enclosures: map[string]site.Enclosure{"ours": {}, "theirs": {Attach: "unix:/run/theirs"}}}
	got := enclosuresOf(s, map[string]serve.Node{
		"ours":   {BMC: fleet.BMC{Redfish: "127.0.0.1:1", User: "a", Password: "b"}},
		"theirs": {BMC: fleet.BMC{Redfish: "127.0.0.1:2", User: "c", Password: "d"}}})
	if want := map[string]scenario.Enclosure{
		"ours":   {Redfish: "127.0.0.1:1", User: "a", Password: "b"},
		"theirs": {Redfish: "127.0.0.1:2", User: "c", Password: "d", Typed: true},
	}; !maps.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestInterrupted(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	interrupt()
	dir := t.TempDir()
	options := []string{"--tyto", "/none", "--roost", "examples/rack/roost", "--accounts", closedFile(t),
		"--dir", filepath.Join(dir, "run")}
	for _, c := range []struct {
		args []string
		code exitcode.Code
		said string
	}{
		{[]string{"serve", "examples/rack/rack.yaml"}, 0, ""},
		{[]string{"run", "examples/small-rack/rack.yaml", "examples/small-rack/feed-loss.yaml"}, interrupted,
			"parliament run: interrupted before the scenario was over\n"},
	} {
		var stderr bytes.Buffer
		if code := Run(ctx, append(c.args, options...), io.Discard, &stderr); code != c.code || stderr.String() != c.said {
			t.Errorf("%s gave %d and said %q, want %d and %q", c.args[0], code, &stderr, c.code, c.said)
		}
	}
}

// The code of a run is what its scenario came to. A site without a node is ready at once.
func TestRunEndsAsItsScenario(t *testing.T) {
	for wanted, code := range map[string]exitcode.Code{"true": 0, "false": exitcode.Findings} {
		file := filepath.Join(t.TempDir(), "scenario.yaml")
		text := "{apiVersion: parliament/v0, kind: Scenario, steps: [{wait: {limit: 1ms, status: {/valid: " + wanted + "}}}]}"
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		line := siteOfNone(t)
		var stderr bytes.Buffer
		if got := Run(t.Context(), append([]string{"run", line[1], file}, line[2:]...), io.Discard, &stderr); got != code {
			t.Errorf("a wait for valid to be %s ended with %d, want %d, and said:\n%s", wanted, got, code, &stderr)
		}
	}
}
