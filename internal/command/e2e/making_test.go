// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"

	"github.com/sineferro/parliament/internal/command"
)

var guideCommand = regexp.MustCompile("(?ms)^\\$ (parliament|flightpath) ([^\n]*)\n(.*?)^```$")

// guided makes what the guide does in a roost of the working directory, and gives each command of it with what it printed there.
func guided(t *testing.T, page string, each func(command, want, stdout string)) {
	t.Helper()
	for _, m := range guideCommand.FindAllStringSubmatch(page, -1) {
		args := strings.Fields(strings.ReplaceAll(m[2], "'", ""))
		if m[1] == "flightpath" {
			makeNetwork(t, m[2])
			continue
		}
		var out, stderr bytes.Buffer
		if code := command.Run(t.Context(), args, &out, &stderr); code != 0 {
			t.Fatalf("%s: exit %d, %s", m[2], code, &stderr)
		}
		each(m[2], m[3], out.String())
	}
}

// makeNetwork does as flightpath's own command, which its own tests hold.
func makeNetwork(t *testing.T, line string) {
	t.Helper()
	var ask cabling.Ask
	var name string
	if _, err := fmt.Sscanf(line, "make %s --roost roost --hosts %d --rails %d --radix %d", &name, &ask.Hosts, &ask.Rails,
		&ask.Radix); err != nil {
		t.Fatal(err)
	}
	ask.Name = name
	d, err := cabling.Make(ask)
	if err != nil {
		t.Fatal(err)
	}
	d.Technology, d.Lanes = "NDR", 4
	var text bytes.Buffer
	d.Write(&text, "Made.")
	if err := os.MkdirAll("roost/networks", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("roost/networks", name+".yaml"), text.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMakingASite(t *testing.T) {
	page, err := os.ReadFile("docs/guides/making-a-site.md")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "roost"), os.DirFS("examples/rack/roost")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	ran := 0
	guided(t, string(page), func(command, want, stdout string) {
		if ran++; stdout != want {
			t.Errorf("%s: the page has\n%sand it is\n%s", command, want, stdout)
		}
	})
	if sites, _ := filepath.Glob("roost/sites/*.yaml"); ran != 4 || len(sites) != 2 {
		t.Errorf("%d commands and %q", ran, sites)
	}
}
