// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sineferro/flightpath/topology/routes"
	"github.com/sineferro/flightpath/topology/words"

	"github.com/sineferro/parliament/site"
)

// dumped has the files of a run of OpenSM, as those that topology/routes of flightpath keeps, with lines of its log.
func dumped(t testing.TB, run, manager string) fstest.MapFS {
	t.Helper()
	dir := fstest.MapFS{}
	if manager != "" {
		dir[ManagerFile] = &fstest.MapFile{Data: []byte(manager)}
	}
	for kept, name := range map[string]string{"topology": TopologyFile, "tables": TablesFile, "lanes": LanesFile,
		"paths": PathsFile} {
		f, err := os.Open("testdata/" + run + "/" + kept + ".gz")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		z, err2 := gzip.NewReader(f)
		if err = errors.Join(err, err2); err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(z)
		if f.Close(); err != nil {
			t.Fatal(err)
		}
		dir[name] = &fstest.MapFile{Data: text}
	}
	return dir
}

func routesOf(t testing.TB, dir fs.FS, s *site.Site, ranks string) *Routes {
	t.Helper()
	var order io.Reader
	if ranks != "" {
		order = strings.NewReader(ranks)
	}
	r, err := OfRoutes(dir, s, order)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *Routes) text(t testing.TB) string {
	t.Helper()
	var out strings.Builder
	if err := r.Write(&out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// The figures of the cable that is out can be counted by hand: two of the four hosts of leaf 2 are reached by the one
// cable that is left of two, which so has 8 of the 16 flows between the leaves, where a host has 7.
func TestRoutesOfTheExample(t *testing.T) {
	s := mustSite(t, exampleRoutes(t, "site.yaml"))
	for _, name := range []string{"whole", "cut"} {
		r := routesOf(t, os.DirFS("../examples/routes/"+name), s, "")
		if got, want := r.text(t), exampleRoutes(t, name+".txt"); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, want)
		}
		if !r.Met() {
			t.Errorf("%s: a cable that is out is no fault of the routes", name)
		}
	}
}

func exampleRoutes(t testing.TB, name string) string {
	t.Helper()
	text, err := os.ReadFile("../examples/routes/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

const (
	asked    = "routing_engine %s\n"
	ran      = "Dec 24 01:50:50 1 [1] 0x02 -> osm_ucast_mgr_process: %s tables configured on all switches\n"
	balanced = `Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks: Paths per VL (before balancing):
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    0. lane: 126
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    1. lane: 6
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks: Approx. #paths per VL (after balancing):
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    0. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    1. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    2. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    3. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    4. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    5. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    6. lane: 18
Dec 24 01:50:50 1 [1] 0x02 -> dfsssp_remove_deadlocks:    7. lane: 6
`
)

func TestReadManager(t *testing.T) {
	levels := func(first ...uint8) []uint8 { return append(first, make([]uint8, 16-len(first))...) }
	six := levels(0, 0, 0, 0, 0, 0, 0, 7)
	dfsssp, minhop := fmt.Sprintf(ran, "dfsssp"), fmt.Sprintf(ran, "minhop")
	for name, c := range map[string]struct {
		text  string
		want  Engine
		first []uint8
	}{
		"nothing":          {"", Engine{}, nil},
		"both":             {fmt.Sprintf(asked, "ftree,updn") + minhop, Engine{"minhop", "ftree,updn"}, nil},
		"none asked":       {"routing_engine (null)\n" + minhop, Engine{"minhop", ""}, nil},
		"the last":         {minhop + balanced + dfsssp, Engine{"dfsssp", ""}, six},
		"it fell back":     {balanced + dfsssp + balanced + minhop, Engine{"minhop", ""}, nil},
		"ranges again":     {balanced + dfsssp + balanced + dfsssp, Engine{"dfsssp", ""}, six},
		"without balanced": {dfsssp, Engine{"dfsssp", ""}, nil},
		"three ranges": {"(x): #paths per VL (after balancing):\n: 0. lane: 5\n: 1. lane: 5\n" +
			": 2. lane: 4\n: 3. lane: 5\n" + dfsssp,
			Engine{"dfsssp", ""}, levels(0, 0, 2, 3)},
	} {
		got, first, err := readManager(strings.NewReader(c.text))
		if err != nil || got != c.want || !slices.Equal(first, c.first) {
			t.Errorf("%s: %+v, %v, %v; want %+v, %v", name, got, first, err, c.want, c.first)
		}
	}
	for name, text := range map[string]string{
		"a lane is missing": strings.Replace(balanced, "    3. lane: 18\n", "    x\n", 1),
		"too many lanes":    balanced + strings.Repeat(": 8. lane: 1\n: 9. lane: 1\n", 5),
	} {
		if _, _, err := readManager(strings.NewReader(text)); !errors.Is(err, routes.ErrRead) {
			t.Errorf("%s: %v", name, err)
		}
	}
	endless := strings.NewReader(strings.Repeat("x", bufio.MaxScanTokenSize+1))
	if _, _, err := readManager(endless); !errors.Is(err, bufio.ErrTooLong) || !strings.HasPrefix(err.Error(), ManagerFile) {
		t.Errorf("a line that is too long: %v", err)
	}
}

func FuzzReadManager(f *testing.F) {
	f.Add(fmt.Sprintf(asked, "a, b") + balanced + fmt.Sprintf(ran, "dfsssp"))
	f.Add("routing_engine (null)\n: 0. lane: 1\n")
	f.Fuzz(func(t *testing.T, text string) {
		_, first, err := readManager(strings.NewReader(text))
		if err != nil || first == nil {
			return
		}
		if len(first) != 16 {
			t.Fatalf("%d levels", len(first))
		}
		for sl, low := range first {
			if int(low) > sl || first[low] != low {
				t.Fatalf("%d is the first of the range of %d, and has %d", low, sl, first[low])
			}
		}
	})
}

func TestDeadlockAndEngine(t *testing.T) {
	dfsssp := fmt.Sprintf(asked, "dfsssp") + balanced + fmt.Sprintf(ran, "dfsssp")
	for name, c := range map[string]struct {
		dir  fstest.MapFS
		want []string
		met  bool
	}{
		"a cycle": {dumped(t, "ring-minhop", fmt.Sprintf(ran, "minhop")), []string{
			"engine                        minhop; which was asked for is not told\n",
			"can be: a cycle of 6 cables\n", "r5 port 2 to r0 port 3 on VL0\n",
			"it may be none if OpenSM sets SL2VL tables, which are not told of r0, r1, r2, r3 and 2 more\n"}, false},
		// These draws of dfsssp are free, and others are not.
		"some draws": {dumped(t, "ring-dfsssp", dfsssp), []string{"engine                        dfsssp, as asked\n",
			"can be: a cycle of 6 cables, only with replies, for some of the levels that dfsssp draws\n", "on VL0\n  not told"},
			false},
		"these draws": {dumped(t, "ring-dfsssp", ""), []string{"engine                        not told\n",
			"deadlock                      none\n", "the routing engine, as there is no opensm.txt\n"}, true},
		"every draw": {dumped(t, "72-dfsssp", dfsssp), []string{"deadlock                      none\n"}, true},
		"levels not told": {without(dumped(t, "ring-lash", ""), PathsFile), []string{
			"deadlock                      cannot be told: the service levels", "service levels, as there is no saquery.txt\n"},
			false},
		"another engine": {dumped(t, "72-cut-ftree", fmt.Sprintf(asked, "ftree, updn")+fmt.Sprintf(ran, "minhop")), []string{
			"engine                        minhop, and not as asked: ftree, updn\n"}, false},
		"longer ways": {dumped(t, "dragonfly-updn", ""), []string{
			"faults                        longer than the shortest way: 1400 pairs, one from r6-0 to t61, at r6-0 port 3\n",
			"whether OpenSM sets SL2VL tables, as there is no opensm-sl2vl.dump\n"}, true},
	} {
		r := routesOf(t, c.dir, nil, "")
		text := r.text(t)
		for _, want := range c.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: no %q in\n%s", name, want, text)
			}
		}
		if r.Met() != c.met {
			t.Errorf("%s: met %t", name, r.Met())
		}
		if r.Deadlock.Drawn != (name == "some draws") {
			t.Errorf("%s: drawn %t", name, r.Deadlock.Drawn)
		}
		if strings.Contains(text, "service levels, as") != (name == "levels not told") {
			t.Errorf("%s: levels are missed only where there are lanes:\n%s", name, text)
		}
	}
}

func without(dir fstest.MapFS, name string) fstest.MapFS { delete(dir, name); return dir }

// star is one switch and what is said of each adapter, by its port. The LID of the one at port p is 10+p, and the switch has 1.
func star(name string, adapters map[int]string) fstest.MapFS {
	var topology, table strings.Builder
	fmt.Fprintf(&topology, "Switch\t8 \"S-0000000000000001\"\t\t# %q base port 0 lid 1 lmc 0\n", name)
	fmt.Fprintf(&table, "Unicast lids [0-20] of switch Lid 1 guid 0x0000000000000001 ('x'):\n")
	for _, p := range slices.Sorted(maps.Keys(adapters)) {
		fmt.Fprintf(&topology, "[%d]\t\"H-00000000000000%02x\"[1](1) \t\t# \"x\" lid %d 4xNDR\n", p, 16+p, 10+p)
		fmt.Fprintf(&table, "0x%04x %03d # x\n", 10+p, p)
	}
	for p, about := range adapters {
		fmt.Fprintf(&topology, "\nCa\t1 \"H-00000000000000%02x\"\t\t# %q\n", 16+p, about)
		fmt.Fprintf(&topology, "[1](1) \t\"S-0000000000000001\"[%d]\t\t# lid %d lmc 0 \"x\" lid 1 4xNDR\n", p, 10+p)
	}
	table.WriteString("20 lids dumped \n")
	return fstest.MapFS{TopologyFile: {Data: []byte(topology.String())}, TablesFile: {Data: []byte(table.String())}}
}

// starSite has one leaf. Hosts a and b have two cards each at ports 1 to 4 in turn, c has one at port 5, and port 6 leads to a
// spine. Port 7 has no cable.
const starSite = `
apiVersion: parliament/v0
kind: Site
networks: {n: {technology: NDR}, other: {technology: NDR}, eth: {technology: Ethernet 25}}
places: {hall: {kind: hall}}
kinds:
  two:
    platform: p
    ports: {"c{1..2}": 4, e1: 1}
    network: {"c{1..2}": {of: n, rail: "{1..2}", device: "mlx5_{0..1}"}, e1: {of: eth}}
  one: {platform: p, ports: {c1: 4, e1: 1}, network: {c1: {of: n, rail: 1}, e1: {of: eth}}}
  leaf:
    platform: p
    ports: {"p{1..7}": 4, e1: 1}
    network: {"p{1..7}": {of: n, joins: any, number: "{1..7}"}, e1: {of: eth, joins: any}}
  far: {platform: p, ports: {"p{1..2}": 4}, network: {"p{1..2}": {of: other, joins: any}}}
enclosures:
  a: {kind: two, at: hall}
  b: {kind: two, at: hall}
  c: {kind: one, at: hall}
  d: {kind: one, at: hall}
  leaf: {kind: leaf, at: hall}
  spine: {kind: leaf, at: hall}
  "far-{1..2}": {kind: far, at: hall}
links:
  - {a: "a/c{1..2}", b: "leaf/p{1..2}"}
  - {a: "b/c{1..2}", b: "leaf/p{3..4}"}
  - {a: c/c1, b: leaf/p5}
  - {a: leaf/p6, b: spine/p1}
  - {a: d/c1, b: spine/p2}
  - {a: a/e1, b: leaf/e1}
  - {a: far-1/p1, b: far-2/p1}
`

// Each case has what the adapters at the ports of the leaf call themselves, and what the report makes of it.
func TestNamesOfTheSite(t *testing.T) {
	right := map[int]string{1: "a mlx5_0", 2: "a mlx5_1", 3: "b mlx5_0", 4: "b mlx5_1", 5: "c"}
	with := func(pairs ...any) map[int]string {
		out := maps.Clone(right)
		for i := 0; i < len(pairs); i += 2 {
			if out[pairs[i].(int)] = pairs[i+1].(string); pairs[i+1] == "gone" {
				delete(out, pairs[i].(int))
			}
		}
		return out
	}
	const (
		toSpine = "leaf/p6 to spine/p1"
		spine   = "1 not compared, for what is not found among the nodes: d, spine\n"
		numbers = `, number: "{1..7}"`
	)
	for name, c := range map[string]struct {
		leaf     string
		adapters map[int]string
		but      []string // of the site
		names    string   // of the adapters
		missing  []string
		extra    []string
		want     []string // lines of the report
	}{
		"all told": {"leaf", right, nil, "a/c1 a/c2 b/c1 b/c2 c/c1", []string{toSpine}, nil, []string{
			"cables missing|leaf/p6 to spine/p1, of 6 compared " + spine, "cables not in the site|nothing, of 5 compared\n"}},
		"two rails swapped": {"leaf", with(1, "a mlx5_1", 2, "a mlx5_0"), nil, "a/c1 a/c2 b/c1 b/c2 c/c1",
			[]string{"a/c1 to leaf/p1", "a/c2 to leaf/p2", toSpine}, []string{"leaf/p1 to a/c2", "leaf/p2 to a/c1"}, nil},
		"swapped, and by the ports' own names": {"MF0;leaf:X/U1", with(1, "a/c2", 2, "a/c1"), nil, "a/c1 a/c2 b/c1 b/c2 c/c1",
			[]string{"a/c1 to leaf/p1", "a/c2 to leaf/p2", toSpine}, []string{"leaf/p1 to a/c2", "leaf/p2 to a/c1"}, nil},
		"a device that the site does not know": {"leaf", with(1, "a mlx5_7"), nil, "a mlx5_7 a/c2 b/c1 b/c2 c/c1",
			[]string{toSpine}, nil, []string{"cables missing|leaf/p6 to spine/p1, of 5 compared 2 not compared, for what is " +
				"not " +
				"found among the nodes: a/c1, d, spine\n", "cables not in the site|nothing, of 4 compared 1 not compared, " +
				"for what " +
				"the site does not tell: a mlx5_7\n",
				"which port these are, as no network.device of their host is so called (1): a mlx5_7 the rails (1): a mlx5_7\n",
				"on 2 rails and 1 port with an untold rail at once\n"}},
		"such a one at another host's place": {"leaf", with(3, "a mlx5_7", 1, "gone"), nil, "a mlx5_7 a/c2 b/c2 c/c1",
			[]string{"a/c1 to leaf/p1", "b/c1 to leaf/p3", toSpine}, []string{"leaf/p3 to a mlx5_7"}, nil},
		"the host alone": {"leaf", with(1, "a", 2, "a"), nil, "a/c1 a/c2 b/c1 b/c2 c/c1", []string{toSpine}, nil, []string{
			"leaf/p6 to spine/p1, of 4 compared 3 not compared, for what is not found among the nodes: a/c1, a/c2, d, spine\n",
			"has there, and two that are swapped are not seen (2): a/c1, a/c2\n"}},
		"the host alone at another's place": {"leaf", with(3, "a", 1, "gone"), nil, "a a/c2 b/c2 c/c1",
			[]string{"a/c1 to leaf/p1", "b/c1 to leaf/p3", toSpine}, []string{"leaf/p3 to a"},
			[]string{"which port of their host these are, as they name the host alone (1): a "}},
		"the host alone at the place of one that is elsewhere": {"leaf", with(1, "a", 3, "a mlx5_0"), nil,
			"a a/c1 a/c2 b/c2 c/c1",
			[]string{"a/c1 to leaf/p1", "b/c1 to leaf/p3", toSpine}, []string{"leaf/p3 to a/c1"}, nil},
		"a device that a host with one port does not have": {"leaf", with(5, "c mlx5_9"), nil, "a/c1 a/c2 b/c1 b/c2 c mlx5_9",
			[]string{toSpine}, nil, []string{"which port these are, as no network.device of their host is so called (1): c " +
				"mlx5_9 "}},
		"capitals and a domain": {"LEAF.example.com", with(1, "A.example.com mlx5_0", 5, "C.example.com"), nil,
			"a/c1 a/c2 b/c1 b/c2 c/c1", []string{toSpine}, nil, nil},
		"one name in two domains": {"leaf", with(1, "a.x mlx5_0", 2, "a.y mlx5_1"), nil, "a.x mlx5_0 a.y mlx5_1 b/c1 b/c2 c/c1",
			[]string{toSpine}, nil, []string{"which nodes of the site these are (2): a.x mlx5_0, a.y mlx5_1 "}},
		"one name twice": {"leaf", with(3, "a mlx5_0"), nil, "a mlx5_0 H-0000000000000011[1] a mlx5_0 H-0000000000000013[1] " +
			"a/c2 b/c2 c/c1",
			[]string{toSpine}, nil, []string{"which nodes of the site these are (2): "}},
		"default descriptions": {"leaf", with(1, "MT4129 ConnectX7 Mellanox Technologies", 2, ""), nil, "H-0000000000000012[1] " +
			"MT4129 ConnectX7 Mellanox Technologies b/c1 b/c2 c/c1", []string{toSpine}, nil, []string{
			"of 4 compared 3 not compared, for what is not found among the nodes: a, d, spine\n",
			"as they have a default description (2): H-0000000000000011[1], H-0000000000000012[1] "}},
		"a cable that is out": {"leaf", with(5, "gone"), nil, "a/c1 a/c2 b/c1 b/c2", []string{"c/c1 to leaf/p5", toSpine}, nil,
			nil},
		"cables that the site has not": {"leaf", with(7, "x"), nil, "a/c1 a/c2 b/c1 b/c2 c/c1 x", []string{toSpine},
			[]string{"leaf/p7 to x"}, []string{"cables not in the site|leaf/p7 to x, of 6 compared\n"}},
		"a switch of no name": {"switch", right, nil, "a/c1 a/c2 b/c1 b/c2 c/c1", nil, nil, []string{
			"cables missing|cannot be told 7 not compared, for what is not found among the nodes: d, leaf, spine\n",
			"cables not in the site|cannot be told 5 not compared, for what the site does not tell: switch port 1, switch " +
				"port 2, "}},
		"nothing of the site": {"switch", map[int]string{1: "x"}, nil, "x", nil, nil, []string{
			"cables missing|cannot be told 8 not compared, for what is not found among the nodes: a, b, c, d and 4 more\n"}},
		"numbers by the names": {"leaf", right, []string{numbers, ""}, "a/c1 a/c2 b/c1 b/c2 c/c1", []string{toSpine}, nil,
			[]string{
				"the numbers of the ports: taken to be those that their names end in, without kinds.leaf.network.*.number (1): " +
					"leaf\n"}},
		"two names that end in one number": {"leaf", right, []string{numbers, "", `"p{1..7}": 4`, `"p{1..7}": 4, q1: 4`,
			`"p{1..7}": {of: n`,
			`q1: {of: n, joins: any}, "p{1..7}": {of: n`}, "a/c1 a/c2 b/c1 b/c2 c/c1", nil, nil, []string{
			"cables missing|cannot be told 7 not compared, for what is not found among the nodes: d, leaf/p1, leaf/p2, " +
				"leaf/p3 and 4 more\n",
			"the ports, as the names of two end in one number, without kinds.leaf.network.*.number (1): leaf\n"}},
		"a host at another switch of which no port is known": {"leaf", with(5, "d"), []string{numbers, "", `"p{1..7}": 4`,
			`"p{1..7}": 4, q1: 4`, `"p{1..7}": {of: n`, `q1: {of: n, joins: any}, "p{1..7}": {of: n`}, "a/c1 a/c2 b/c1 b/c2 d/c1",
			[]string{"d/c1 to spine/p2"}, []string{"leaf port 5 to d/c1"}, nil},
		"ports of a split cable, by their numbers": {"leaf", right, []string{`"p{1..7}": 4`, `"s{1..7}/1": 4`,
			`"p{1..7}": {of: n`, `"s{1..7}/1": {of: n`,
			"leaf/p{1..2}", "leaf/s{1..2}/1", "leaf/p{3..4}", "leaf/s{3..4}/1", "leaf/p5", "leaf/s5/1", "leaf/p6", "leaf/s6/1",
			"spine/p1", "spine/s1/1", "spine/p2", "spine/s2/1"}, "a/c1 a/c2 b/c1 b/c2 c/c1", []string{"leaf/s6/1 to spine/s1/1"},
			nil, nil},
		// Of the kinds that tell no networks only a switch that is found says that its ports are of this one.
		"by no networks": {"leaf", with(1, "a/c1", 2, "a/c2", 3, "b/c1", 4, "b/c2", 5, "c/c1"), []string{
			`    network: {"p{1..7}": {of: n, joins: any, number: "{1..7}"}, e1: {of: eth, joins: any}}` + "\n", "",
			`    network: {"c{1..2}": {of: n, rail: "{1..2}", device: "mlx5_{0..1}"}, e1: {of: eth}}` + "\n", "",
			`, network: {c1: {of: n, rail: 1}, e1: {of: eth}}`, "", `, network: {"p{1..2}": {of: other, joins: any}}`, "",
			`"p{1..7}": 4, e1: 1`, `"p{1..7}": 4, e9: 1`, "leaf/e1", "leaf/e9"}, "a/c1 a/c2 b/c1 b/c2 c/c1",
			[]string{toSpine, "a/e1 to leaf/e9"}, nil, []string{
				"to leaf/e9, leaf/p6 to spine/p1, of 7 compared 1 not compared, for what is not found among the nodes: d, " +
					"spine\n"}},
	} {
		s := mustSite(t, but(t, starSite, c.but...))
		files := star(c.leaf, c.adapters)
		p := &routed{}
		parts, err := p.read(files)
		if err != nil {
			t.Fatal(err)
		}
		p.name(parts, s)
		if got := strings.Join(slices.Sorted(slices.Values(p.terminals)), " "); got != c.names {
			t.Errorf("%s: %q, want %q", name, got, c.names)
		}
		r := routesOf(t, files, s, "")
		slices.Sort(c.missing)
		if got := slices.Sorted(slices.Values(words.Texts(r.Missing.Differ))); !slices.Equal(got, c.missing) {
			t.Errorf("%s: missing are %q, want %q", name, got, c.missing)
		}
		if got := slices.Sorted(slices.Values(words.Texts(r.Extra.Differ))); !slices.Equal(got, c.extra) {
			t.Errorf("%s: not in the site are %q, want %q", name, got, c.extra)
		}
		if !r.Met() {
			t.Errorf("%s: cables are no fault of the routes", name)
		}
		hold(t, r.text(t), c.want...)
	}
}

// A device may have two ports, each with a node of its own here.
func TestPortsOfADevice(t *testing.T) {
	s := mustSite(t, but(t, starSite, `device: "mlx5_{0..1}"`, `device: mlx5_0, number: "{2,1}"`))
	for number, want := range map[int]string{1: "c2", 2: "c1", 3: ""} {
		if got := plug(s, "two", "mlx5_0", number); got != want {
			t.Errorf("port %d of the device is %q, want %q", number, got, want)
		}
	}
}

func TestNamesWithoutASite(t *testing.T) {
	r := routesOf(t, star("leaf-1", map[int]string{1: "host-1/hca0", 2: "", 3: "HCA", 4: "HCA"}), nil, "")
	hold(t, r.text(t), "cables missing|cannot be told without a site\n", "cables not in the site|cannot be told without a site\n")
	if r.Missing != nil || r.Extra != nil {
		t.Errorf("%+v, %+v", r.Missing, r.Extra)
	}
	p := &routed{}
	parts, err := p.read(star("leaf-1", map[int]string{1: "host-1/hca0", 2: "", 3: "HCA", 4: "HCA"}))
	if err != nil {
		t.Fatal(err)
	}
	p.name(parts, nil)
	if want := []string{"H-0000000000000012[1]", "HCA H-0000000000000013[1]", "HCA H-0000000000000014[1]",
		"host-1/hca0"}; !slices.Equal(
		slices.Sorted(slices.Values(p.terminals)), want) {
		t.Errorf("%q", p.terminals)
	}
}

// Of an engine that is none of OpenSM 3.3.24 no figure is given, whatever it was asked for.
func TestAdaptiveEngines(t *testing.T) {
	const why = "cannot be told: %s may route adaptively, and this is for fixed ways\n"
	for _, c := range []struct {
		asked, ran, adaptive, engine string
		met                          bool
	}{
		{"ar_updn", "ar_updn", "ar_updn", "ar_updn, as asked\n", false},
		{"", "pqft", "pqft", "pqft; which was asked for is not told\n", false},
		{"ftree, ar_ftree", "", "ar_ftree", "not told; asked for was ftree, ar_ftree\n", false},
		{"ar_updn", "minhop", "", "minhop, and not as asked: ar_updn\n", false},
		{"updn,no_fallback", "", "", "not told; asked for was updn,no_fallback\n", false},
		{"torus-2QoS,no_fallback", "torus-2QoS", "", "torus-2QoS, as asked\n", true},
	} {
		text := ""
		if c.asked != "" {
			text = fmt.Sprintf(asked, c.asked)
		}
		if c.ran != "" {
			text += fmt.Sprintf(ran, c.ran)
		}
		dir := star("leaf", map[int]string{1: "a", 2: "b"})
		dir[ManagerFile] = &fstest.MapFile{Data: []byte(text)}
		r := routesOf(t, dir, nil, "")
		if r.Met() != c.met {
			t.Errorf("%s: met is %t", text, r.Met())
		}
		want := []string{"engine|" + c.engine, "all-to-all|keeps 1", "deadlock|none\n"}
		if c.adaptive != "" {
			why := fmt.Sprintf(why, c.adaptive)
			want = []string{"engine|" + c.engine, "all-to-all|" + why, "allreduce by ring|" + why, "allreduce by doubling|" + why,
				"nearest neighbour|" + why, "random permutation|" + why, "deadlock|" + why}
			if r.Bisection.None != Adaptive || r.Deadlock.None != Adaptive || r.Patterns[0].None != Adaptive ||
				r.Bisection.Mean != nil || r.Patterns[0].Kept != nil {
				t.Errorf("%s: %+v, %+v", text, r.Bisection, r.Patterns[0])
			}
		}
		hold(t, r.text(t), want...)
	}
}

func TestFaults(t *testing.T) {
	dir := dumped(t, "72-minhop", "")
	tables := string(dir[TablesFile].Data)
	at := strings.Index(tables, "('l0')")
	line := strings.Index(tables[at:], ": 't71'")
	start := at + strings.LastIndex(tables[at:at+line], "\n") + 1
	// l0 has no cable at port 14, and by port 1 comes to t0.
	for port, want := range map[string]string{
		"014": "dead end: no cable at the port: 6 pairs, one from l0 to t71, at l0 port 14\n",
		"255": "unreachable: no entry for the LID: 6 pairs, one from l0 to t71, at l0\n"} {
		dir[TablesFile].Data = []byte(tables[:start+7] + port + tables[start+10:])
		r := routesOf(t, dir, nil, "")
		text := r.text(t)
		if !strings.Contains(text, want) || strings.Count(text, "cannot be told: some pairs have no way\n") != 2 || r.Met() {
			t.Errorf("port %s: met %t\n%s", port, r.Met(), text)
		}
	}
}

// Hosts 0 to 35 have rail 1 and the rest rail 2. The leaf that lost a cable is on rail 1: two of its six adapters get what 30
// others send them by one cable, and each could have it from 35. The rails share no cable for this but at the spines.
func TestRails(t *testing.T) {
	const text = `
apiVersion: parliament/v0
kind: Site
networks: {n: {technology: HDR}}
places: {hall: {kind: hall}}
kinds:
  a: {platform: p, ports: {c: 4}, network: {c: {of: n, rail: "1"}}}
  b: {platform: p, ports: {c: 4}, network: {c: {of: n, rail: "2"}}}
  x: {platform: p, ports: {c: 4}, network: {c: {of: n}}}
enclosures:
  "t{0..35}": {kind: a, at: hall}
  "t{36..71}": {kind: b, at: hall}
`
	dir := dumped(t, "72-cut-minhop", "")
	topology := string(dir[TopologyFile].Data)
	for i := range 72 {
		topology = strings.ReplaceAll(topology, fmt.Sprintf("%q", fmt.Sprint("t", i)), fmt.Sprintf("\"t%d/c\"", i))
	}
	dir[TopologyFile].Data = []byte(topology)
	r := routesOf(t, dir, mustSite(t, text), "")
	if want := []RailRanks{{"rail 1", 36}, {"rail 2", 36}}; !slices.Equal(r.Ranks, want) {
		t.Errorf("%v", r.Ranks)
	}
	all := r.Patterns[0]
	if len(all.Rails) != 2 || all.Kept.RatString() != "7/12" || all.Rails[0].Kept.RatString() != "7/12" ||
		all.Rails[1].Kept.RatString() != "1" || all.Rails[1].Rail != "rail 2" || all.Fullest.Flows != 60 {
		t.Errorf("%+v %+v", all, all.Fullest)
	}
	shown := r.text(t)
	for _, want := range []string{"; ranks host by host, on 2 rails at once\n",
		"each alone: rail 1 0.583 (7/12); rail 2 1\n",
		fmt.Sprintf("each alone: rail 1 %s; rail 2 %s\n", r.Bisection.Rails[0].Kept.FloatString(3),
			r.Bisection.Rails[1].Kept.FloatString(3))} {
		if !strings.Contains(shown, want) {
			t.Errorf("no %q in\n%s", want, shown)
		}
	}
	// One without a rail is told of, and laid by itself.
	r = routesOf(t, dir, mustSite(t, but(t, text, `"t{36..71}": {kind: b,`, `"t{36..70}": {kind: b, at: hall}
  t71: {kind: x,`)), "")
	if want := []RailRanks{{"an untold rail", 1}, {"rail 1", 36}, {"rail 2", 35}}; !slices.Equal(r.Ranks, want) ||
		!slices.Contains(r.NotTold, "the rails (1): t71/c") {
		t.Errorf("%v, %q", r.Ranks, r.NotTold)
	}
	hold(t, r.text(t), "72 adapter ports, 18 switches, 143 cables; ranks host by host, on 2 rails and 1 port with an untold "+
		"rail at once\n")
	r = routesOf(t, dir, mustSite(t, but(t, text, `rail: "2"`, "rail: none")), "")
	if want := []RailRanks{{"no rail", 36}, {"rail 1", 36}}; !slices.Equal(r.Ranks, want) {
		t.Errorf("%v", r.Ranks)
	}
	hold(t, r.text(t), "72 adapter ports, 18 switches, 143 cables; ranks host by host, on 1 rail and 36 ports with no rail "+
		"at once\n")
}

func TestOrderOfRanks(t *testing.T) {
	s := mustSite(t, exampleRoutes(t, "site.yaml"))
	dir := os.DirFS("../examples/routes/whole")
	mixed := "host-1\n\nhost-5/hca0\nhost-2\nhost-6\nhost-3\nhost-7\nhost-4\nhost-8\n"
	r := routesOf(t, dir, s, mixed)
	ring := r.Patterns[1]
	if r.Order != "as listed" || r.Ranks[0].Ranks != 8 || ring.Fullest == nil ||
		!slices.Contains(ring.Fullest.From, "host-1/hca0") && !slices.Contains(ring.Fullest.From, "host-5/hca0") {
		t.Errorf("%+v %+v", r.Order, ring.Fullest)
	}
	// Four on one leaf use no cable between switches.
	r = routesOf(t, dir, s, "host-4\nhost-3\n")
	if p := r.Patterns[0]; r.Ranks[0].Ranks != 2 || p.Fullest != nil || p.Kept.RatString() != "1" {
		t.Errorf("%+v %+v", r.Ranks, p)
	}
	if text := routesOf(t, dir, s, "host-4\n").text(t); strings.Count(text, "cannot be told: fewer than two ranks\n") != 6 {
		t.Errorf("%s", text)
	}
	for list, want := range map[string]string{"host-1\nhost-9\n": `line 2: the fabric has no "host-9"`,
		"host-1/hca0\nhost-1\n": "line 2: host-1/hca0 is there twice",
		"host-1\n" + strings.Repeat("x", bufio.MaxScanTokenSize+1): "line 2: " + bufio.ErrTooLong.Error()} {
		if _, err := OfRoutes(dir, s, strings.NewReader(list)); !errors.Is(err, ErrRanks) || !strings.Contains(err.Error(),
			want) {
			t.Errorf("%q: %v, want %s", list, err, want)
		}
	}
	if _, err := OfRoutes(dir, s, strings.NewReader(strings.Repeat("x", bufio.MaxScanTokenSize+1))); !errors.Is(err,
		bufio.ErrTooLong) {
		t.Errorf("a line without end: %v", err)
	}
}

func TestRoutesFilesAreMissing(t *testing.T) {
	for _, name := range []string{TopologyFile, TablesFile} {
		dir := without(dumped(t, "ring-minhop", ""), name)
		if _, err := OfRoutes(dir, nil, nil); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
	dir := dumped(t, "ring-dfsssp", "")
	dir[LanesFile].Data = dir[LanesFile].Data[:len(dir[LanesFile].Data)/2]
	if _, err := OfRoutes(dir, nil, nil); !errors.Is(err, routes.ErrRead) {
		t.Errorf("half of a file: %v", err)
	}
}
