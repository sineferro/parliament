// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"cmp"
	"fmt"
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
	os.WriteFile(exposed, []byte("apiVersion: parliament/v0\nkind: Simulators\nnetworks: {ib: {infiniband: {"+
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
	os.WriteFile(unprogrammed, []byte("apiVersion: parliament/v0\nkind: Simulators\nnetworks: {ib: {infiniband: {"+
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
		{"a site that is laid out, without a roost", []string{"check", "examples/hall/hall.yaml"}, exitcode.Usage, "",
			"what is on the manifold own/main: give it by --roost"},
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
		{"broken networks", []string{"serve", rack, "--simulators", broken, "--roost", roost, "--tyto", "t",
			"--accounts", closed}, 2, "", broken + ` has the wrong kind: line 2: /kind: "Sight", expected Simulators`},
		{"a part without the file of it", serves("--part", "p1"), 2, "", "--part is of the file of --simulators"},
		{"a part that is not there", serves("--simulators", "examples/rack/simulators.yaml", "--part", "p1"), 2, "", "p1"},
		{"networks of the site", []string{"check", "examples/rack/rack.yaml", "--roost", roost, "--simulators",
			"examples/rack/simulators.yaml"}, 0, "12 enclosures, 28 links\n", ""},
		{"networks of another site", []string{"check", rack, "--roost", roost, "--simulators",
			"examples/rack/simulators.yaml"}, 2, "",
			"networks.nvl: " + rack + " has no such network"},
		{"networks with an open token", []string{"check", "examples/rack/rack.yaml", "--roost", roost, "--simulators", exposed},
			exitcode.Refused, "", "chmod 600, or give --insecure-files"},
		{"networks with an open token that is taken", []string{"check", "examples/rack/rack.yaml", "--roost", roost,
			"--simulators", exposed, "--insecure-files"}, 0, "12 enclosures, 28 links\n", ""},
		{"open accounts", append(serves(), "--accounts", open), exitcode.Refused, "", "--insecure-files"},
		{"open accounts that are taken", append(serves(), "--accounts", open, "--insecure-files"), serve.NotUp, "",
			"did not start"},
		{"networks without their programs", serves("--simulators", unprogrammed), 2, "",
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

// A hall is held to its plant too, and what that leaves out is told.
func TestCheckOfAHall(t *testing.T) {
	const want = "24 enclosures, 0 links\nhall: 9 of 9 racks, 24 of their 29 slots taken\n" +
		"hall: aisle hot-1 is hot: 0 breathe from it, 17 blow into it\n" +
		"doors: from outside to 0 enclosures and 3 doors\nfacility: from outside to 2 enclosures and 0 doors\n" +
		"own-loop: from cdu-own to 2 enclosures and 0 doors\ntrays: from cdu-1 to 8 enclosures and 0 doors\n" +
		"plant: 0 enclosures say what they draw and give off, and updraft works out 24\n" +
		"plant: its file says what stands where, and what the site says counts\nplant: where its numbers are from: "
	var stdout, stderr bytes.Buffer
	args := []string{"check", "examples/hall/hall.yaml", "--roost", "examples/hall/roost"}
	if code := Run(t.Context(), args, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), want) ||
		!strings.Contains(stdout.String(), "numbers were left out") ||
		!strings.Contains(stdout.String(), "\n  /halls/hall/physics/") ||
		!regexp.MustCompile(`\n  aisle hall/hot-1: [\d.]+ C\n(?s:.*)\n  loop trays: .*\n(?s:.*)`+
			`\n  feed power: \d+ W, \d+ % of its breaker\n`).
			MatchString(stdout.String()) {
		t.Errorf("exit %d, stdout %q, stderr %q", code, &stdout, &stderr)
	}
}

func TestCheckOfPDUsAndChillers(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"check", "examples/chillers/site.yaml", "--roost", "examples/hall/roost"}
	code := Run(t.Context(), args, &stdout, &stderr)
	for _, want := range []string{"\n  chillers of facility: 2, which draw ", "\n  feed strip-a/bank1: ",
		"\n  feed genset: 0 W\n"} {
		if code != 0 || !strings.Contains(stdout.String(), want) {
			t.Errorf("exit %d, no %q in %q, stderr %q", code, want, &stdout, &stderr)
		}
	}
	for _, not := range []string{"strip-a/1:", "warning", "out of the range"} {
		if strings.Contains(stdout.String(), not) {
			t.Errorf("there is a %q in %q", not, &stdout)
		}
	}
}

// A plant that is too large for an updraft beside the site is refused before anything starts. In the process it is not.
func TestAPlantTooLargeForAnUpdraft(t *testing.T) {
	const halls, rows, racks = 3, 3, 1000 // with two servers in each
	dir := exampleCopy(t, "", "", "")
	var hall, of strings.Builder
	fmt.Fprintf(&hall, "apiVersion: roost/v1\nkind: Hall\nfrom: invented\nsize: [900000, 3000, %d]\nrows:\n", rows*3000+3000)
	for r := range rows {
		fmt.Fprintf(&hall, "  row-%d: {at: [1200, %d], faces: south, racks: {\"{1..%d}\": node-rack}}\n", r+1, 1200+3000*r, racks)
	}
	hall.WriteString("physics: {from: invented, volume: 900, structure: {stores: 4000000, passes: 1500}}\n")
	of.WriteString("apiVersion: parliament/v0\nkind: Site\nplant: hall\nplaces:\n")
	fmt.Fprintf(&of, "  \"h{1..%d}\": {kind: hall, layout: hall}\n", halls)
	repeat, parts := "repeat:\n", "parts:\n"
	for n := range halls * rows {
		h, r := n/rows+1, n%rows+1
		fmt.Fprintf(&of, "  \"r%d-{1..%d}\": {kind: rack, in: h%d, at: \"row-%d/{1..%[2]d}\"}\n", n, racks, h, r)
		repeat += fmt.Sprintf("  - for: {rack: [\"r%d-{1..%d}\"]}\n    enclosures:\n      \"{rack}-{1..2}\": "+
			"{kind: node, at: \"{rack}/node-{1..2}\", feeds: {from: [power]}}\n", n, racks)
		parts += fmt.Sprintf("  p%d: {address: \"unix:/p%[1]d\", tokenFile: token, of: [h%d/row-%d]}\n", n, h, r)
	}
	of.WriteString("kinds:\n  node: {platform: node, powered: {host.power: \"on\"}, load: \"q:chassis.power\"}\n" +
		"feeds:\n  power: {at: h1}\n" + repeat)
	const simulators = "apiVersion: parliament/v0\nkind: Simulators\n"
	for name, text := range map[string]string{
		"roost/halls/hall.yaml": hall.String(),
		"roost/plants/hall.yaml": "apiVersion: roost/v1\nkind: Plant\nkinds:\n  airHandlers:\n" +
			"    unit: {from: invented, flow: 120, fan: 1200, coil: {watts: 30000, difference: 25, flow: 120, water: 80}}\n" +
			"feeds: {power: {}}\nhalls:\n  \"h{1..3}\":\n    layout: hall\n" +
			"    airHandlers: {unit: {kind: unit, set: 22, feed: power, water: {temperature: 8, flow: 80}}}\n",
		"site.yaml":   of.String(),
		"token":       "a-token-of-sixteen\n",
		"in.yaml":     simulators + parts,
		"beside.yaml": simulators + "updraft: {address: \"unix:/u\", tokenFile: token}\n" + parts,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for file, want := range map[string]exitcode.Code{"in.yaml": 0, "beside.yaml": exitcode.Usage} {
		var stdout, stderr bytes.Buffer
		code := Run(t.Context(), []string{"check", filepath.Join(dir, "site.yaml"), "--roost", filepath.Join(dir, "roost"),
			"--simulators", filepath.Join(dir, file)}, &stdout, &stderr)
		if code != want || code != 0 && !strings.Contains(stderr.String(), "18000 devices") {
			t.Errorf("%s: it ended with %d: %.300s", file, code, stderr.String())
		}
	}
}

// exampleCopy is a copy of the hall's example, its site and its roost, and of that with the text from in file replaced by to.
func exampleCopy(t *testing.T, file, from, to string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("examples/hall")); err != nil {
		t.Fatal(err)
	}
	if file == "" {
		return dir
	}
	name := filepath.Join(dir, file)
	text, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(text, []byte(from)) {
		t.Fatalf("%s has no %q", file, from)
	}
	if err := os.WriteFile(name, bytes.Replace(text, []byte(from), []byte(to), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// What a plant says in vain, and a breaker that does not hold what hangs on it, are told.
func TestCheckOfAPlantWithSlips(t *testing.T) {
	const plantFile, node = "roost/plants/hall.yaml", "roost/platforms/node/hardware.yaml"
	for name, c := range map[string]struct{ file, from, to, says string }{
		"none":      {"", "", "", " % of its breaker\n"},
		"stands":    {"", "", "", "plant: its file says what stands where, and what the site says counts\n"},
		"a breaker": {plantFile, "rating: 90000", "rating: 9000", " % of its breaker, and it will open\n"},
		"a feed of the site that is not there": {plantFile, "  power: {breaker: main, rating: 90000, from: invented}\n", "",
			"plant: warning: the plant has no feed power, so it has power whatever happens in the plant\n"},
		"a loop to what has no circuit": {"hall.yaml", `serves: [n3/door, "d{1..2}/door"]`,
			`serves: [n3/door, "d{1..2}/door", "leaf-{1..2}"]`,
			"plant: warning: doors takes no heat from the platform leaf, which has no circuit of coolant (units: 2)\n"},
		"no answer for the room": {node, "{idle: 300, busy: 1400,", "{idle: 300, busy: 90000,",
			"  room hall is out of the range of the equations"},
	} {
		dir := exampleCopy(t, c.file, c.from, c.to)
		if c.file == plantFile && name == "a feed of the site that is not there" {
			trimStands(t, filepath.Join(dir, plantFile))
		}
		var stdout, stderr bytes.Buffer
		code := Run(t.Context(), []string{"check", dir + "/hall.yaml", "--roost", dir + "/roost"}, &stdout, &stderr)
		if code != 0 || !strings.Contains(stdout.String(), c.says) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, &stdout, &stderr)
		}
	}
}

// trimStands takes from a plant what it says stands, which may name what the test takes away.
func trimStands(t *testing.T, name string) {
	t.Helper()
	text, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	before, _, _ := bytes.Cut(text, []byte("\nstands:"))
	if err := os.WriteFile(name, append(before, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

// What is wrong is told at the file that somebody has to change, and at the place in it.
func TestAPlantRefusedNamesTheFile(t *testing.T) {
	const plantFile = "roost/plants/hall.yaml"
	for name, c := range map[string]struct{ file, from, to, says string }{
		"a feed of a loop": {plantFile, "feeds: [cooling]", "feeds: [coolin]", "/loops/doors/feeds"},
		"a breaker":        {plantFile, "points: [[1.11, 1100],", "points: [[1.11, -1],", "/kinds/breakers/main"},
		"a door on no loop": {"hall.yaml", `serves: [n3/door, "d{1..2}/door"]`, `serves: [n3/door]`,
			"no loop serves its cooled door"},
	} {
		dir := exampleCopy(t, c.file, c.from, c.to)
		var stdout, stderr bytes.Buffer
		code := Run(t.Context(), []string{"check", dir + "/hall.yaml", "--roost", dir + "/roost"}, &stdout, &stderr)
		if want := dir + "/" + c.file + ": "; code != 2 || !strings.Contains(stderr.String(), want) ||
			!strings.Contains(stderr.String(), c.says) {
			t.Errorf("%s: exit %d, stderr %q, want %q and %q", name, code, &stderr, want, c.says)
		}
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
