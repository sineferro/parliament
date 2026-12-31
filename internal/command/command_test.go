// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/internal/serve"
	"github.com/sineferro/parliament/platforms"
)

// The tests name files as somebody at the root of the repository does.
func TestMain(m *testing.M) {
	if err := os.Chdir("../.."); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	broken, open, closed := filepath.Join(dir, "broken.yaml"), filepath.Join(dir, "open"), filepath.Join(dir, "closed")
	os.WriteFile(broken, []byte("apiVersion: parliament/v0\nkind: Sight\n"), 0o600)
	os.WriteFile(open, []byte("a-token-that-all-can-read\n"), 0o644)
	os.WriteFile(closed, nil, 0o600)
	exposed := filepath.Join(dir, "exposed.yaml")
	os.WriteFile(exposed, []byte("apiVersion: parliament/v0\nkind: Networks\nnetworks: {ib: {infiniband: {"+
		"ibsim: ibsim, opensm: opensm, umad2sim: libumad2sim.so, "+
		"ufm: {listen: \"127.0.0.1:0\", tokenFile: "+open+"}}}}\n"), 0o600)
	other := filepath.Join(dir, "tyto")
	os.WriteFile(other, []byte("#!/bin/sh\nprintf 'roost v0.0.1\\nformat "+platforms.Format+"\\n'\n"), 0o700)
	same, newer := filepath.Join(dir, "tyto-of-the-same"), filepath.Join(dir, "tyto-of-a-later-format")
	untold := filepath.Join(dir, "tyto-of-a-workspace")
	os.WriteFile(untold, []byte("#!/bin/sh\nprintf 'roost unknown\\nformat "+platforms.Format+"\\n'\n"), 0o700)
	os.WriteFile(same, []byte("#!/bin/sh\nprintf 'roost "+cmp.Or(platforms.Version(), "unknown")+"\\nformat "+
		platforms.Format+"\\n'\n"), 0o700)
	os.WriteFile(newer, []byte("#!/bin/sh\nprintf 'roost unknown\\nformat roost/v9\\n'\n"), 0o700)
	damaged := filepath.Join(dir, "damaged")
	os.Mkdir(damaged, 0o700)
	os.WriteFile(filepath.Join(damaged, "kept"), nil, 0o600)
	unprogrammed := filepath.Join(dir, "unprogrammed.yaml")
	os.WriteFile(unprogrammed, []byte("apiVersion: parliament/v0\nkind: Networks\nnetworks: {ib: {infiniband: {"+
		"ibsim: /nowhere/ibsim, opensm: /nowhere/opensm, umad2sim: /nowhere/libumad2sim.so}}}\n"), 0o600)
	later := filepath.Join(dir, "later")
	os.CopyFS(later, os.DirFS("examples/rack/roost"))
	os.WriteFile(filepath.Join(later, "roost.yaml"), []byte("apiVersion: roost/v9\nkind: Roost\n"), 0o600)
	empty, unknown := filepath.Join(dir, "empty.yaml"), filepath.Join(dir, "unknown.yaml")
	os.WriteFile(empty, []byte("apiVersion: parliament/v0\nkind: Site\n"), 0o600)
	text, _ := os.ReadFile("examples/rack/rack.yaml")
	os.WriteFile(unknown, bytes.Replace(text, []byte("technology: NDR"), []byte("technology: NRD"), 1), 0o600)
	const good, rack, loss = "site/testdata/two-trays.yaml", "examples/small-rack/rack.yaml", "examples/small-rack/feed-loss.yaml"
	const roost, racks = "examples/rack/roost", "examples/attached-racks/racks.yaml"
	serves := func(more ...string) []string {
		return append([]string{"serve", "examples/rack/rack.yaml", "--tyto", "/nonexistent/tyto", "--roost", roost,
			"--accounts", closed, "--dir", filepath.Join(dir, "run")}, more...)
	}
	for _, c := range []struct {
		name           string
		args           []string
		code           exitcode.Code
		stdout, stderr string // what stderr holds
	}{
		{"a site", []string{"check", good}, 0, "5 enclosures, 4 links\n", ""},
		{"the example's site", []string{"check", rack, "--roost", roost}, 0, "6 enclosures, 2 links\n", ""},
		{"nodes of another release", []string{"check", rack, "--roost", roost, "--tyto", other}, 0, "6 enclosures, 2 links\n",
			"level=INFO msg=\"the nodes read the roost by another release of roost\" tytoRoost=v0.0.1 "},
		{"nodes of another format", []string{"check", rack, "--roost", roost, "--tyto", newer}, 0, "6 enclosures, 2 links\n",
			"level=WARN msg=\"the nodes will not read the roost, as their tyto is for another format of it\" tytoFormat="},
		{"nodes of the same", []string{"check", rack, "--roost", roost, "--tyto", same}, 0, "6 enclosures, 2 links\n", ""},
		{"nodes that do not know their release", []string{"check", rack, "--roost", roost, "--tyto", untold}, 0,
			"6 enclosures, 2 links\n", ""},
		{"a start of the same", serves("--tyto", other), serve.NotUp, "", "level=INFO msg=\"the nodes read the roost"},
		{"a tyto that is none", []string{"check", rack, "--roost", roost, "--tyto", open}, 2, "", "does not say which roost"},
		{"a tyto without a roost", []string{"check", good, "--tyto", other}, 2, "", "--tyto is for --roost"},
		{"a repeated rack", []string{"check", "examples/two-racks/racks.yaml", "--roost", roost}, 0,
			"6 enclosures, 2 links\n", ""},
		{"the example's scenario", append([]string{"run", rack, loss}, serves()[2:]...), serve.NotUp, "", "did not start"},
		{"the example's site without a roost", []string{"check", rack}, 2, "", "how wide each port is: give it by --roost"},
		{"a site of other platforms", []string{"check", good, "--roost", roost}, 2, "", `no such platform: "demo-tray"`},
		{"a roost that is none", []string{"check", rack, "--roost", dir}, 2, "", "no roost"},
		{"a site of no kinds with it", []string{"check", empty, "--roost", dir}, 2, "", "no roost"},
		{"a roost of a later version", []string{"check", rack, "--roost", later}, 2, "", "roost.yaml has an unknown version"},
		{"a start on such a roost", serves("--roost", later), 2, "", "roost.yaml has an unknown version"},
		{"a scenario on such a roost", append([]string{"run", rack, loss}, serves("--roost", later)[2:]...), 2, "",
			"roost.yaml has an unknown version"},
		{"a technology that is none", []string{"check", unknown, "--roost", roost}, 2, "", "no technology that is known"},
		{"a start with it", append([]string{"serve", unknown}, serves()[2:]...), 2, "", "no technology that is known"},
		{"a scenario with it", append([]string{"run", unknown, loss}, serves()[2:]...), 2, "", "no technology that is known"},
		{"attached racks beside the roost of their platforms", []string{"check", racks, "--roost", roost}, 0,
			"6 enclosures, 2 links\n", ""},
		{"a site that says too little to start", []string{"serve", rack, "--tyto", "t", "--accounts", closed}, 2, "", "--roost"},
		{"a scenario on such a site", []string{"run", rack, loss, "--tyto", "t", "--accounts", closed}, 2, "", "--roost"},
		{"a site that is wrong is not started", []string{"serve", good, "--tyto", "/nonexistent/tyto", "--roost", roost,
			"--accounts", closed, "--dir", filepath.Join(dir, "wrong")}, 2, "", "no such platform"},
		{"a broken site", []string{"check", broken}, 2, "",
			broken + ` has the wrong kind: line 2: /kind: "Sight", expected Site`},
		{"a broken scenario", []string{"run", rack, broken, "--roost", roost, "--tyto", "t", "--accounts", closed}, 2, "",
			broken + ` has the wrong kind: line 2: /kind: "Sight", expected Scenario`},
		{"broken networks", []string{"serve", rack, "--networks", broken, "--roost", roost, "--tyto", "t",
			"--accounts", closed}, 2, "", broken + ` has the wrong kind: line 2: /kind: "Sight", expected Networks`},
		{"networks of the site", []string{"check", "examples/rack/rack.yaml", "--roost", roost, "--networks",
			"examples/rack/networks.yaml"}, 0, "12 enclosures, 28 links\n", ""},
		{"networks of another site", []string{"check", rack, "--roost", roost, "--networks",
			"examples/rack/networks.yaml"}, 2, "",
			"networks.nvl: " + rack + " has no such network"},
		{"networks with an open token", []string{"check", "examples/rack/rack.yaml", "--roost", roost, "--networks", exposed},
			exitcode.Refused, "", "chmod 600, or give --insecure-files"},
		{"networks with an open token that is taken", []string{"check", "examples/rack/rack.yaml", "--roost", roost,
			"--networks", exposed, "--insecure-files"}, 0, "12 enclosures, 28 links\n", ""},
		{"open accounts", append(serves(), "--accounts", open), exitcode.Refused, "", "--insecure-files"},
		{"open accounts that are taken", append(serves(), "--accounts", open, "--insecure-files"), serve.NotUp, "",
			"did not start"},
		{"networks without their programs", serves("--networks", unprogrammed), 2, "",
			unprogrammed + ": networks.ib.infiniband.ibsim: /nowhere/ibsim is not there"},
		{"a broken lab", []string{"lab", "compose", broken, "--out", dir}, 2, "",
			broken + ` has the wrong kind: line 2: /kind: "Sight", expected Lab`},
		{"no site", []string{"check", filepath.Join(dir, "none")}, 2, "", "no such file"},
		{"no argument", []string{"check"}, 2, "", "accepts 1 arg"},
		{"a rack with VMs", []string{"check", "examples/vm-rack/rack.yaml"}, 0, "2 enclosures, 0 links\n", ""},
		{"a card with a computer", []string{"check", "examples/dpu/rack.yaml"}, 0, "3 enclosures, 0 links\n", ""},
		{"no such command", []string{"rule"}, 2, "", "unknown command"},
		{"no such command of a group", []string{"lab", "nosuch"}, 2, "", "unknown command"},
		{"no such help", []string{"help", "nosuch"}, 2, "", "there is no command"},
		{"no such flag", []string{"check", good, "--loud"}, 2, "", "unknown flag"},
		{"no program", []string{"serve", good}, 2, "", `"accounts", "roost", "tyto" not set`},
		{"no roost", []string{"serve", good, "--tyto", "t", "--accounts", closed}, 2, "", `flag(s) "roost" not set`},
		{"no program for a site whose nodes all run", []string{"serve", racks, "--attach-tokens", open, "--dir",
			filepath.Join(dir, "racks")}, exitcode.Refused, "", "open to its group or others"},
		{"no program for a scenario on such a site", []string{"run", racks, loss, "--dir", filepath.Join(dir, "racks")}, 2, "",
			"an attached enclosure has no token: r1-shelf"},
		{"racks that are attached", []string{"check", racks}, 0, "6 enclosures, 2 links\n", ""},
		{"TLS of a scenario's site", append([]string{"run", rack, loss, "--cert", open}, serves()[2:]...), 2, "", "unknown flag"},
		{"a relative socket", serves("--listen", "unix:api.sock"), 2, "", "not IP:PORT or unix:/path"},
		{"no prefix", serves("--prefix", "127.1.0.0"), 2, "", "--prefix"},
		{"too small a prefix", serves("--prefix", "127.1.0.0/30"), 2, "", "too few"},
		{"no address", serves("--address", "here"), 2, "", "--address"},
		{"an address for all of the machine", serves("--address", "0.0.0.0"), 2, "", "one machine's own"},
		{"a prefix and an address", serves("--address", "127.0.0.1", "--prefix", "127.1.0.0/24"), 2, "", "[address prefix]"},
		{"a port of nothing", serves("--port", "443"), 2, "", "--port"},
		{"an IPMI port of nothing", serves("--ipmi-port", "623"), 2, "", "--ipmi-port"},
		{"too few IPMI ports", serves("--address", "127.0.0.1", "--ipmi-port", "65535"), 2, "", "too few"},
		{"clients' certificates of a variable that is not set", serves("--cert", open, "--key", open, "--client-ca", ""), 2, "",
			"--client-ca is given and empty"},
		{"a program of such a variable", serves("--tyto", ""), 2, "", "--tyto is given and empty"},
		{"none at once", serves("--parallel", "0"), 2, "", "--parallel"},
		{"attached tokens that all can read", serves("--attach-tokens", open), exitcode.Refused, "",
			"open to its group or others"},
		{"a new start of what is not kept", append(serves()[:8:8], "--fresh"), 2, "", "--fresh is for --dir"},
		{"a directory that is damaged", serves("--dir", damaged), 2, "", "--fresh begins the site anew"},
		{"a directory that is damaged, anew", serves("--dir", damaged, "--fresh"), serve.NotUp, "", "did not start"},
		{"a program that is not there", serves(), serve.NotUp, "", "did not start"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(t.Context(), c.args, &stdout, &stderr)
			if code != c.code || stdout.String() != c.stdout || !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, %q and %q", code, &stdout, &stderr, c.code, c.stdout, c.stderr)
			}
			if c.code == 0 && c.stderr == "" && stderr.Len() > 0 {
				t.Errorf("stderr holds %q", &stderr)
			}
		})
	}
}

// The path of a VM's settings is the site file's, wherever the program is run.
func TestReadSiteFindsTheSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "s.yaml")
	os.WriteFile(file, []byte(`apiVersion: parliament/v0
kind: Site
places: {r: {kind: rack}}
kinds: {k: {platform: p}}
enclosures:
  a: {kind: k, at: r, vm: vms/a.yaml}
  b: {kind: k, at: r, vm: /etc/b.yaml}
  c: {kind: k, at: r}
`), 0o600)
	t.Chdir(filepath.Dir(filepath.Dir(file)))
	from, err := filepath.Rel(filepath.Dir(filepath.Dir(file)), file)
	if err != nil {
		t.Fatal(err)
	}
	s, err := readSite(from, "")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"a": filepath.Join(filepath.Dir(file), "vms/a.yaml"), "b": "/etc/b.yaml", "c": ""} {
		if got := s.Enclosures[name].VM; got != want {
			t.Errorf("%s has %q, want %q", name, got, want)
		}
	}
}

// Both forms print the commit that Go put into the program, so that a report of a fault names what was run, and the flightpath in
// it on a line of its own.
func TestVersion(t *testing.T) {
	const want = `^((v\S+-)?[0-9a-f]{7}(-dirty)?|unknown)\nflightpath (v\S+|unknown)\nroost v\S+\nformat roost/v1\n$`
	program := filepath.Join(t.TempDir(), "parliament")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, arg := range []string{"version", "--version"} {
		if out, err := exec.Command(program, arg).CombinedOutput(); err != nil || !regexp.MustCompile(want).Match(out) {
			t.Errorf("%s printed %q, %v, want %s", arg, out, err, want)
		}
	}
}
