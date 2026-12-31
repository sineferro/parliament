// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"

	"github.com/sineferro/libhootl/cli/exitcode"
)

// portsOnly makes a roost of one platform, which has 64 ports of each name that the file of an InfiniBand has.
func portsOnly(t *testing.T, roost string) {
	t.Helper()
	platform := filepath.Join(roost, "platforms", "ports")
	if err := os.CopyFS(platform, os.DirFS("examples/rack/roost/platforms/ibswitch")); err != nil {
		t.Fatal(err)
	}
	components, links := "", ""
	add := func(port string) {
		components += fmt.Sprintf("  %s: {kind: port}\n", port)
		links += fmt.Sprintf("  %s: {width: 4}\n", port)
	}
	for i := range 64 {
		if add(fmt.Sprint("hca", i)); i >= 6 { // the platform has the first ones of a switch
			add(fmt.Sprint("p", i+1))
		}
	}
	text, err := os.ReadFile(filepath.Join(platform, "hardware.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wide := strings.NewReplacer("components:\n", "components:\n"+components, "links:\n", "links:\n"+links).Replace(string(text))
	if err := errors.Join(os.WriteFile(filepath.Join(roost, "roost.yaml"), []byte(roostMark), 0o600),
		os.WriteFile(filepath.Join(platform, "hardware.yaml"), []byte(wide), 0o600)); err != nil {
		t.Fatal(err)
	}
}

const roostMark = "apiVersion: roost/v1\nkind: Roost\n"

// A site that is made of the file of a network gets the report that flightpath gives the file, and the same exit code. The hosts
// are named as the site names its trays.
func TestAFileAndItsSiteScoreAlike(t *testing.T) {
	flightpath := filepath.Join(t.TempDir(), "flightpath")
	if out, err := exec.Command("go", "build", "-o", flightpath, "github.com/sineferro/flightpath").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	railed := cabling.Ask{Hosts: 8, Rails: 4, Radix: 8}
	thin := cabling.Ask{Hosts: 8, Rails: 2, Radix: 12, Blocking: big.NewRat(2, 1)}
	dragonfly := cabling.Ask{Hosts: 12, Radix: 4, Shape: cabling.Classic, Blocking: big.NewRat(1, 1)}
	const moved = `{a: "r1-tray-{1..4}/hca0", b: "net-leaf-1/p{1..4}"}`
	swap := []string{moved, `{a: "r1-tray-{1,2,4}/hca0", b: "net-leaf-1/p{1,2,4}"}
  - {a: r1-tray-3/hca0, b: net-leaf-2/p3}
  - {a: r1-tray-3/hca1, b: net-leaf-1/p3}`, `{a: "r1-tray-{1..4}/hca1", b: "net-leaf-2/p{1..4}"}`,
		`{a: "r1-tray-{1,2,4}/hca1", b: "net-leaf-2/p{1,2,4}"}`}
	for _, c := range []struct {
		name string
		ask  cabling.Ask
		but  []string
		code exitcode.Code
		says string // the JSON of what is off, or of what is right
	}{
		{"whole", railed, nil, 0, `{"what":"rails","want":"4","is":"yes","off":"0"`},
		{"a cable moved", railed, swap, exitcode.Findings,
			`"off":"2","unit":"cables","cause":["r1-tray-3/hca0","r1-tray-3/hca1"]`},
		{"a cable moved, and accepted", railed, append(swap, "rails: 4\n", "rails: 4\ndeviationAcceptedBy: Kim\n"), 0,
			`"deviationAcceptedBy":"Kim"`},
		{"over the blocking factor", thin, []string{`blocking: "2:1"`, `blocking: "1:1"`}, exitcode.Findings,
			`"off":"2","unit":"times"`},
		{"over it and within the tolerance", thin, []string{`blocking: "2:1"`,
			"blocking: \"1:1\"\ntolerance: {blocking: \"2:1\"}"}, 0,
			`"tolerance":"2:1","passes":true`},
		{"over it and beyond the tolerance", thin, []string{`blocking: "2:1"`,
			"blocking: \"1:1\"\ntolerance: {blocking: \"3:2\"}"},
			exitcode.Findings, `"tolerance":"3:2","passes":false`},
		{"under the throughput and within the tolerance", thin, []string{`blocking: "2:1"`,
			"throughput: \"1\"\ntolerance: {throughput: \"1/2\"}"}, 0, `"tolerance":"1/2","passes":true`},
		{"under the throughput", thin, []string{`blocking: "2:1"`, "throughput: \"2/3\""}, exitcode.Findings,
			`{"what":"throughput","want":"2/3","is":"no"`},
		{"planes", cabling.Ask{Hosts: 8, Rails: 2, Planes: 2, Radix: 8}, nil, 0, `"planes":2`},
		{"a dragonfly", dragonfly, nil, 0, `{"what":"shape","want":"dragonfly","is":"yes"`},
		{"a dragonfly without a cable", dragonfly,
			[]string{"  - {a: \"net-group-1-router-3/p4\", b: \"net-group-4-router-1/p4\"}\n", ""},
			exitcode.Findings, `"off":"1","unit":"cables"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.ask.Name = "net"
			d, err := cabling.Make(c.ask)
			if err != nil {
				t.Fatal(err)
			}
			d.Technology, d.Lanes = "NDR", 4
			var made strings.Builder
			if err := d.Write(&made, "Made."); err != nil {
				t.Fatal(err)
			}
			text := strings.ReplaceAll(made.String(), "host-", "r1-tray-")
			for i := 0; i < len(c.but); i += 2 {
				if strings.Count(text, c.but[i]) != 1 {
					t.Fatalf("%q is not there once in\n%s", c.but[i], text)
				}
				text = strings.Replace(text, c.but[i], c.but[i+1], 1)
			}
			roost := t.TempDir()
			file := filepath.Join(roost, "networks", "net.yaml")
			os.Mkdir(filepath.Dir(file), 0o700)
			portsOnly(t, roost)
			os.WriteFile(file, []byte(text), 0o600)
			var alone, inSite, stderr bytes.Buffer
			Run(t.Context(), []string{"make", "it", "--roost", roost, "--network", "net", "--tray", "ports", "--switch", "ports",
				"--tray-ports", "hca{0..63}", "--switch-ports", "p{1..64}"}, &stderr, &stderr)
			code := Run(t.Context(), []string{"report", filepath.Join(roost, "sites", "it.yaml"), "--json", "--roost",
				roost}, &inSite, &stderr)
			own := exec.CommandContext(t.Context(), flightpath, "report", file, "--json")
			own.Stdout, own.Stderr = &alone, &stderr
			if _, exited := errors.AsType[*exec.ExitError](own.Run()); !exited && !own.ProcessState.Success() {
				t.Fatal("flightpath did not run")
			}
			if own.ProcessState.ExitCode() != int(code) || code != c.code {
				t.Errorf("exit %d for the file and %d for its site, want %d\n%s", own.ProcessState.ExitCode(), code, c.code,
					&stderr)
			}
			var a, b struct {
				Networks jsontext.Value `json:"networks"`
			}
			if err := errors.Join(json.Unmarshal(alone.Bytes(), &a), json.Unmarshal(inSite.Bytes(), &b)); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(a.Networks), c.says) || string(a.Networks) != string(b.Networks) {
				t.Errorf("no %s, or not the same:\n%s\n%s", c.says, a.Networks, b.Networks)
			}
		})
	}
}
