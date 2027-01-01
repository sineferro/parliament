// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/internal/serve"
)

// Two files of one name would else share their run directory and the identities of their nodes.
func TestTwoSitesOfOneName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("HOME", dir)
	text, err := os.ReadFile("examples/rack/rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one", "two"} {
		os.Mkdir(filepath.Join(dir, name), 0o700)
		os.WriteFile(filepath.Join(dir, name, "rack.yaml"), text, 0o600)
	}
	for _, c := range []struct {
		file   string
		more   []string
		code   exitcode.Code
		stderr string
	}{
		{"one", nil, serve.NotUp, "did not start"},
		{"one", nil, serve.NotUp, "did not start"},
		{"two", nil, exitcode.Refused, "--name"},
		{"two", []string{"--name", "rack"}, serve.NotUp, "did not start"},
		{"two", []string{"--dir", filepath.Join(dir, "run")}, serve.NotUp, "did not start"},
		{"one", nil, serve.NotUp, "did not start"},
	} {
		var stderr bytes.Buffer
		args := append([]string{"serve", filepath.Join(dir, c.file, "rack.yaml"), "--tyto", "/none", "--roost",
			"examples/rack/roost", "--accounts", closedFile(t)}, c.more...)
		if code := Run(t.Context(), args, io.Discard, &stderr); code != c.code || !strings.Contains(stderr.String(), c.stderr) {
			t.Errorf("%s with %q gave %d and said %q, want %d and %q", c.file, c.more, code, &stderr, c.code, c.stderr)
		}
	}
}

func TestPorts(t *testing.T) {
	for _, c := range []struct {
		args          []string
		redfish, ipmi uint16
	}{
		{nil, 8443, 8443},
		{[]string{"--port", "443"}, 443, 443},
		{[]string{"--port", "443", "--ipmi-port", "623"}, 443, 623},
		{[]string{"--ipmi-port", "623"}, 8443, 623},
		{[]string{"--port", "443", "--ipmi-port", "0"}, 443, 0},
	} {
		var cfg serve.Config
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		complete := siteFlags(cmd, &cfg)
		if err := cmd.ParseFlags(append([]string{"--prefix", "127.1.0.0/24", "--tyto", "t", "--roost", "examples/rack/roost",
			"--accounts", "a"}, c.args...)); err != nil {
			t.Fatal(err)
		}
		if err := complete("examples/rack/rack.yaml"); err != nil {
			t.Fatal(err)
		}
		if redfish, ipmi := cfg.Fleet.Port, cfg.Fleet.IPMIPort; redfish != c.redfish || ipmi != c.ipmi {
			t.Errorf("%q gives Redfish %d and IPMI %d, want %d and %d", c.args, redfish, ipmi, c.redfish, c.ipmi)
		}
	}
}

func TestGraphQLIsOnUnlessTurnedOff(t *testing.T) {
	for _, c := range []struct {
		args []string
		want bool
	}{{nil, true}, {[]string{"--graphql=false"}, false}} {
		var cfg serve.Config
		cmd := &cobra.Command{}
		siteFlags(cmd, &cfg)
		if err := cmd.ParseFlags(c.args); err != nil || cfg.GraphQL != c.want {
			t.Errorf("with %q it is %v, %v", c.args, cfg.GraphQL, err)
		}
	}
}

func closedFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "closed")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A silent node is lost after the time that is set, which has room for three questions and for the longest that one is held.
func TestLostAfter(t *testing.T) {
	for _, c := range []struct {
		args []string
		want time.Duration // 0 where it is refused
	}{
		{nil, 5 * time.Second},
		{[]string{"--lost-after", "2s"}, 2 * time.Second},
		{[]string{"--lost-after", "5m"}, 5 * time.Minute},
		{[]string{"--lost-after", "1999ms"}, 0},
		{[]string{"--lost-after", "0s"}, 0},
		{[]string{"--lost-after", "5m1s"}, 0},
	} {
		var cfg serve.Config
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		complete := siteFlags(cmd, &cfg)
		if err := cmd.ParseFlags(append([]string{"--tyto", "t", "--roost", "examples/rack/roost", "--accounts", "a"},
			c.args...)); err != nil {
			t.Fatal(err)
		}
		switch err := complete("examples/rack/rack.yaml"); {
		case c.want != 0:
			if err != nil || cfg.LostAfter != c.want {
				t.Errorf("%q gives %v, %v, want %v", c.args, cfg.LostAfter, err, c.want)
			}
		case err == nil || exitcode.Of(err) != exitcode.Usage || !strings.Contains(err.Error(), "from 2s to 5m0s"):
			t.Errorf("%q gives %v", c.args, err)
		}
	}
}
