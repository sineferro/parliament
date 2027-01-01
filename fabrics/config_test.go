// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"

	"github.com/sineferro/parliament/site"
)

const (
	head     = "apiVersion: parliament/v0\nkind: Simulators\n"
	ibConfig = `networks: {ib: {infiniband: {manager: host-1/hca0, ibsim: bin/ibsim, umad2sim: libumad2sim.so, opensm: opensm,
  ufm: {tokenFile: token}}}}`
)

func parse(r io.Reader, dir string) (*Config, error) { return read(r, &reader{dir: dir}) }

func TestReadConfig(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "token"), []byte("a-token\n"), 0o600)
	read := func(body string) *Config {
		t.Helper()
		c, err := parse(strings.NewReader(head+body), dir)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := read(ibConfig)
	i := c.networks["ib"].infiniband
	if i.Ibsim != filepath.Join(dir, "bin/ibsim") || i.Umad2sim != filepath.Join(dir, "libumad2sim.so") ||
		i.OpenSM != "opensm" {
		t.Errorf("the programs are %s, %s and %s", i.Ibsim, i.Umad2sim, i.OpenSM)
	}
	if i.RoutingEngine != "minhop" || i.UFM.Token != "a-token" || i.UFM.Address != "127.0.0.1:0" ||
		c.restart != defaultRestart {
		t.Errorf("it is %+v", i)
	}
	c = read(limited("30MB/s, leaf-1/p1=10MB/s]", "listen: ':1', ports: [host-1/hca0], "))
	limits := ib.Limits{Each: 30_000_000, Of: map[fabric.End]int64{{Enclosure: "leaf-1", Port: "p1"}: 10_000_000}}
	if got := c.networks["ib"].infiniband.Data.Limits; !reflect.DeepEqual(got, limits) {
		t.Errorf("the limits are %+v", got)
	}
	c = read("restart: 0s\nnetworks:\n" +
		"  lan: {ethernet: {taps: [a-%n/e=t%n], remote: [b/e], remoteListen: ':1', uplink: s/swp1=up0, seed: 3}}\n" +
		"  nvl: {nvlink: {primary: s, nmxc: {listen: '127.0.0.1:7'}, multicastGroups: 4}}")
	e, n := c.networks["lan"].ethernet, c.networks["nvl"].nvlink
	if len(e.Taps) != 1 || len(e.Remote) != 1 || e.Listen != ":1" || e.Uplink.Tap != "up0" || e.Seed != 3 ||
		c.restart != time.Duration(0) {
		t.Errorf("it is %+v", e)
	}
	if n.Primary != "s" || n.Address != "127.0.0.1:7" || n.MulticastGroups != 4 || !n.GPUPort.MatchString("gpu3-nvlink1") {
		t.Errorf("it is %+v", n)
	}
}

func TestSocketsAreOfTheFilesDirectory(t *testing.T) {
	dir := t.TempDir()
	c, err := parse(strings.NewReader(head+`networks: {lan: {ethernet: {sockets: ["a-%n/e=run/%n", "b-%n/e=/run/%n"]}}}`), dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"a-%n/e=" + dir + "/run/%n", "b-%n/e=/run/%n"} {
		want, err := ether.ParsePattern(text)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.networks["lan"].ethernet.Sockets[i]; !reflect.DeepEqual(got, want) {
			t.Errorf("it is %+v, want %+v", got, want)
		}
	}
}

// limited is ibConfig with limits of cables, which end its list, and with what else data and the network have.
func limited(limits, data string, more ...string) string {
	return strings.Replace(ibConfig, "ufm:", strings.Join(more, "")+"data: {"+data+"limits: ["+limits+"}, ufm:", 1)
}

func TestABrokenConfigSaysWhere(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "token"), []byte("a-token\n"), 0o600)
	const ether = "networks: {lan: {ethernet: {taps: [a/b=c], "
	for _, c := range []struct{ body, where string }{
		{"", "networks: "},
		{"speed: 1\n", ""},
		{"restart: -1s\nnetworks: {lan: {ethernet: {taps: [a/b=c]}}}", "restart: "},
		{"networks: {LAN: {ethernet: {taps: [a/b=c]}}}", "networks.LAN: "},
		{"networks: {lan: {}}", "networks.lan: "},
		{"networks: {lan: {ethernet: {taps: [a/b=c]}, nvlink: {primary: s}}}", "networks.lan: "},
		{"networks: {lan: {ethernet: {taps: [a]}}}", "networks.lan.ethernet.taps: "},
		{ether + "remoteListen: ':1'}}}", "networks.lan.ethernet.remoteListen: "},
		{ether + "uplink: s}}}", "networks.lan.ethernet.uplink: "},
		{strings.Replace(ibConfig, "host-1/hca0", "host-1", 1), "networks.ib.infiniband.manager: "},
		{strings.Replace(ibConfig, "opensm: opensm,", "", 1), "networks.ib.infiniband.opensm: "},
		{strings.Replace(ibConfig, "umad2sim: libumad2sim.so,", "", 1), "networks.ib.infiniband.umad2sim: "},
		{strings.Replace(ibConfig, "ufm:", "routingEngine: a b, ufm:", 1), "networks.ib.infiniband.routingEngine: "},
		{strings.Replace(ibConfig, "tokenFile: token", "cert: c", 1), "networks.ib.infiniband.ufm.cert: "},
		{strings.Replace(ibConfig, "tokenFile: token", "", 1), "networks.ib.infiniband.ufm.tokenFile: "},
		{"networks: {n: {nvlink: {primary: s, nmxc: {clientCA: c}}}}", "networks.n.nvlink.nmxc.clientCA: "},
		{limited("30MB/s]", ""), "networks.ib.infiniband.data.limits: "},
		{limited("30MB/s]", "listen: ':1', ports: [host-1/card0], ", "qos: true, "), "networks.ib.infiniband.data.limits: "},
		{limited("30]", "listen: ':1', ports: [host-1/card0], "), "networks.ib.infiniband.data.limits: "},
		{limited("leaf-1/p1=30MB/s]", "listen: ':1', ports: [host-1/card0], "), "networks.ib.infiniband.data.limits: "},
		{ether + "limits: [30MB/s]}}}", ""},
	} {
		_, err := parse(strings.NewReader(head+c.body), dir)
		if !errors.Is(err, ErrConfig) || !strings.HasPrefix(err.Error(), c.where) {
			t.Errorf("%q: %v, want it at %s", c.body, err, c.where)
		}
	}
	for where, body := range map[string]string{
		"networks.ib.infiniband.ufm.tokenFile": strings.Replace(ibConfig, "token}", "none}", 1),
		"networks.ib.infiniband.ufm.cert":      strings.Replace(ibConfig, "token}", "token, cert: none, key: k}", 1),
		"networks.n.nvlink.nmxc.cert":          "networks: {n: {nvlink: {nmxc: {cert: none, key: k}}}}",
	} {
		_, err := parse(strings.NewReader(head+body), dir)
		if !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrConfig) || !strings.HasPrefix(err.Error(), where+": ") ||
			!strings.Contains(err.Error(), filepath.Join(dir, "none")) {
			t.Errorf("a file that is not there: %v, want it at %s", err, where)
		}
	}
	os.WriteFile(filepath.Join(dir, "open"), []byte("a-token\n"), 0o644)
	for where, body := range map[string]string{
		"networks.ib.infiniband.ufm.tokenFile": strings.Replace(ibConfig, "token}", "open}", 1),
		"networks.ib.infiniband.ufm.key":       strings.Replace(ibConfig, "token}", "token, cert: none, key: open}", 1),
		"networks.n.nvlink.nmxc.key":           "networks: {n: {nvlink: {nmxc: {cert: none, key: open}}}}",
	} {
		_, err := parse(strings.NewReader(head+body), dir)
		if !errors.Is(err, ErrOpen) || !strings.HasPrefix(err.Error(), where) {
			t.Errorf("one that others can read: %v, want it at %s", err, where)
		}
		if _, err := read(strings.NewReader(head+body), &reader{dir: dir, insecure: true}); errors.Is(err, ErrOpen) {
			t.Errorf("one that is to be taken: %v", err)
		}
	}
}

func FuzzConfig(f *testing.F) {
	f.Add(head + ibConfig)
	f.Add(head + lan)
	f.Add(head + both)
	f.Fuzz(func(t *testing.T, text string) {
		if c, err := parse(strings.NewReader(text), t.TempDir()); (c == nil) == (err == nil) {
			t.Errorf("%v, %v", c, err)
		}
	})
}

// Whoever can say a thing to the one program can say it to the other, by a name that follows from that. What only one has is
// named here.
func TestOneSetOfSettingsWithFlightpath(t *testing.T) {
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-m", "-f", "{{.Dir}}", "github.com/sineferro/flightpath").Output()
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "docs", "reference", "cli.md"))
	if err != nil {
		t.Fatal(err)
	}
	options := func(command string) []string {
		_, page, there := strings.Cut(string(text), "\n## `flightpath "+command+"`\n")
		if !there {
			t.Fatalf("flightpath has no %s", command)
		}
		page, _, _ = strings.Cut(page, "\n## ")
		var all []string
		for _, found := range regexp.MustCompile(`(?m)^ +(?:-\w, )?--([a-z0-9-]+)`).FindAllStringSubmatch(page, -1) {
			all = append(all, found[1])
		}
		return all
	}
	// of the program as a whole and its API, which here are the site's
	shared := []string{"dir", "fresh", "listen", "token-file", "cert", "key", "client-ca", "insecure-files", "graphql", "help",
		"driven", "no-parent-after"} // those of one that a parent drives, which the networks here are not
	upper := regexp.MustCompile(`[a-z][A-Z]`)
	for _, c := range []struct {
		command       string
		of            any
		called        map[string]string // the option for a key that has another name there
		here, onlyFor []string          // the keys, and the options, that the other has not
	}{
		{"ethernet", ether.Settings{}, map[string]string{"taps": "tap"}, []string{"spine"}, nil},
		{"infiniband", ib.Settings{}, map[string]string{"data.ports": "data-port", "data.limits": "cable-limit"}, nil, nil},
		// The BMCs are the site's, and a network that is split does not run here.
		{"nvlink", nvlink.Settings{}, nil, []string{"gpuPort", "gpuProcessor"}, []string{"bmcs"}},
	} {
		var have []string
		for _, key := range keysOf(reflect.TypeOf(c.of), "") {
			if slices.Contains(c.here, key) {
				continue
			}
			option := c.called[key]
			if option == "" {
				option = strings.ToLower(upper.ReplaceAllStringFunc(strings.ReplaceAll(key, ".", "-"),
					func(two string) string { return two[:1] + "-" + two[1:] }))
			}
			have = append(have, option)
		}
		want := slices.DeleteFunc(options(c.command), func(o string) bool {
			return slices.Contains(shared, o) || slices.Contains(c.onlyFor, o)
		})
		slices.Sort(have)
		slices.Sort(want)
		if len(want) == 0 || !slices.Equal(have, want) {
			t.Errorf("%s has the keys for %q, and flightpath the options %q", c.command, have, want)
		}
	}
}

func keysOf(of reflect.Type, prefix string) (all []string) {
	for f := range of.Fields() {
		name := f.Tag.Get("yaml")
		switch {
		case f.Type.Kind() == reflect.Pointer:
			all = append(all, keysOf(f.Type.Elem(), prefix+name+".")...)
		case f.Type.Kind() == reflect.Struct:
			all = append(all, keysOf(f.Type, prefix+name+".")...)
		case name != "-": // which no file has
			all = append(all, prefix+name)
		}
	}
	return all
}

func TestCheckForLab(t *testing.T) {
	s, err := site.Read(strings.NewReader(planned))
	if err != nil {
		t.Fatal(err)
	}
	const good = `networks:
  compute: {infiniband: {ibsim: /usr/bin/ibsim, umad2sim: /lib/umad2sim.so, opensm: opensm,
    data: {listen: "ADDRESS:8432", ports: [host-1/card0], limits: [30MB/s, leaf-1/a/1=10MB/s]},
    ufm: {listen: "ADDRESS:9443", tokenFile: /token, cert: /tls.crt, key: /tls.key}}}
  nvl: {nvlink: {nmxc: {listen: "ADDRESS:9370", cert: /tls.crt, key: /tls.key, clientCA: /ca.crt}}}
  lan: {ethernet: {remote: [host-1/eth9], sockets: ["host-%n/eth0=/run/%n"], remoteListen: "ADDRESS:8433"}}`
	if err := CheckForLab([]byte(head+good), "planned.yaml", s); err != nil {
		t.Error(err)
	}
	for _, c := range []struct{ from, to, where string }{
		{"ibsim: /usr/bin/", "ibsim: bin/", "networks.compute.infiniband.ibsim: "},
		{"/lib/umad2sim.so", "umad2sim.so", "networks.compute.infiniband.umad2sim: "},
		{"[host-1/card0]", "[host-1/eth9]", "networks.compute.infiniband.data.ports: "},
		{"[host-1/card0]", "[host-1/card0=02:00:00:00:00:00:00:00:01]", "networks.compute.infiniband.data.ports: "},
		{"limits: [30MB/s", "limits: [30", "networks.compute.infiniband.data.limits: "},
		{"leaf-1/a/1=", "leaf-1/b/1=", "networks.compute.infiniband.data.limits: "},
		{"tokenFile: /token, ", "", "networks.compute.infiniband.ufm.tokenFile: "},
		{"tokenFile: /token", "tokenFile: token", "networks.compute.infiniband.ufm.tokenFile: "},
		{"clientCA: /ca.crt", "clientCA: ca.crt", "networks.nvl.nvlink.nmxc.clientCA: "},
		{", cert: /tls.crt, key: /tls.key, clientCA: /ca.crt", "", "networks.nvl.nvlink.nmxc.listen: "},
		{", cert: /tls.crt, key: /tls.key}}}", "}}}", "networks.compute.infiniband.ufm.listen: "},
		{", key: /tls.key}}}", "}}}", "networks.compute.infiniband.ufm.cert: "},
		{"ADDRESS:9443", "nonsense", "networks.compute.infiniband.ufm.listen: "},
		{"ADDRESS:9370", "nonsense", "networks.nvl.nvlink.nmxc.listen: "},
		{"=/run/", "=run/", "networks.lan.ethernet.sockets: "},
		{"  lan:", "  wan:", "networks.wan: planned.yaml"},
	} {
		text := strings.Replace(good, c.from, c.to, 1)
		if err := CheckForLab([]byte(head+text), "planned.yaml", s); err == nil || !strings.HasPrefix(err.Error(), c.where) {
			t.Errorf("%s in place of %s: %v, want it at %s", c.to, c.from, err, c.where)
		}
	}
}

func TestProgramsThatAreNotThere(t *testing.T) {
	is, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", "ibsim", "opensm", "umad2sim", "saquery"} {
		of := map[string]string{"ibsim": is, "opensm": is, "umad2sim": os.DevNull, "saquery": is}
		if key != "" {
			of[key] = "/nowhere/" + key
		}
		text := fmt.Sprintf("networks: {ib: {infiniband: {ibsim: %q, opensm: %q, umad2sim: %q, saquery: %q}}}",
			of["ibsim"], of["opensm"], of["umad2sim"], of["saquery"])
		c, err := parse(strings.NewReader(head+text), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Programs(); (err == nil) != (key == "") ||
			err != nil && !strings.HasPrefix(err.Error(), "networks.ib.infiniband."+key+": /nowhere/"+key+" is not there") {
			t.Errorf("without %s: %v", key, err)
		}
	}
}

// Where a flightpath runs beside the site is all that is said of it here, and what is wrong with that is told at the start.
func TestAFlightpathBeside(t *testing.T) {
	s, err := site.Read(strings.NewReader(planned))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, mode := range map[string]os.FileMode{"token": 0o600, "open": 0o644, "none.crt": 0o644} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("a-token-that-is-long-enough"), mode); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "networks.yaml")
	const good = "flightpath: {address: 'https://fabric:8440', tokenFile: token}"
	for _, c := range []struct {
		from, to, where string
		rule            error
	}{
		{"", "", "", nil},
		{"token}", "token}\nrestart: 5s", "", nil},
		{"https://fabric:8440", "unix:/run/fp.sock", "", nil},
		{"https://fabric:8440", "http://127.0.0.1:8440", "", nil},
		{"https://fabric:8440", "http://fabric:8440", "flightpath.address: ", ErrConfig},
		{"https://fabric:8440", "fabric:8440", "flightpath.address: ", ErrConfig},
		{"https://fabric:8440", "https://fabric", "flightpath.address: ", ErrConfig},
		{", tokenFile: token", "", "flightpath.tokenFile: ", ErrConfig},
		{"tokenFile: token", "tokenFile: gone", "flightpath.tokenFile: ", os.ErrNotExist},
		{"tokenFile: token", "tokenFile: open", "flightpath.tokenFile: ", ErrOpen},
		{"token}", "token, ca: none.crt}", "flightpath.ca: ", nil},
		{"token}", "token}\nnetworks: {lan: {ethernet: {}}}", "networks: ", ErrConfig},
	} {
		if err := os.WriteFile(file, []byte(head+strings.Replace(good, c.from, c.to, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ReadConfig(file, "planned.yaml", s, false)
		if c.where == "" {
			if err != nil {
				t.Errorf("with %q: %v", c.to, err)
			} else if n := got.networks["nvl"]; n.kind != NVLink || n.nvlink != nil || got.Programs() != nil {
				t.Errorf("with %q it has %+v", c.to, n)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.where) || c.rule != nil && !errors.Is(err, c.rule) {
			t.Errorf("with %q: %v, want it at %s, as %v", c.to, err, c.where, c.rule)
		}
	}
	split := "networks: {lan: {ethernet: {spine: 'h:1', remoteListen: ':1'}}}"
	if _, err := parse(strings.NewReader(head+split), dir); err == nil ||
		!strings.Contains(err.Error(), "networks.lan.ethernet.spine") {
		t.Errorf("a part of a network that is split: %v", err)
	}
	for _, c := range []struct{ file, where string }{{"/run/token", ""}, {"token", "flightpath.tokenFile: "}} {
		err := CheckForLab([]byte(head+strings.Replace(good, "tokenFile: token", "tokenFile: "+c.file, 1)), "planned.yaml", s)
		if (err == nil) != (c.where == "") || err != nil && !strings.HasPrefix(err.Error(), c.where) {
			t.Errorf("in a lab with %s: %v", c.file, err)
		}
	}
}

// Where an updraft runs is said by the same settings, with networks beside it or none, and only for a site with a plant.
func TestAnUpdraftBeside(t *testing.T) {
	s, err := site.Read(strings.NewReader(planned))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "token"), []byte("a-token-that-is-long-enough"), 0o600); err != nil {
		t.Fatal(err)
	}
	const good = "updraft: {address: 'https://air:8450', tokenFile: token}\n"
	for _, c := range []struct {
		plant, text string
		runs        bool
		where       string
	}{
		{"hall", good, false, ""},
		{"hall", good + "networks: {lan: {ethernet: {}}}", true, ""},
		{"hall", good + "flightpath: {address: 'unix:/run/fp.sock', tokenFile: token}", true, ""},
		{"", good, false, "updraft: "},
		{"hall", strings.Replace(good, "https", "http", 1), false, "updraft.address: "},
		{"hall", strings.Replace(good, ": token", ": gone", 1), false, "updraft.tokenFile: "},
		{"hall", "restart: 5s", false, "networks: "},
	} {
		file := filepath.Join(dir, "simulators.yaml")
		if err := os.WriteFile(file, []byte(head+c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		s.Plant = c.plant
		got, err := ReadConfig(file, "planned.yaml", s, false)
		if c.where != "" {
			if err == nil || !strings.Contains(err.Error(), c.where) {
				t.Errorf("%q gives %v, want it at %s", c.text, err, c.where)
			}
			continue
		}
		if err != nil || got.Runs() != c.runs || got.Updraft == nil || got.Updraft.Address != "https://air:8450" {
			t.Errorf("%q gives %+v, %v", c.text, got, err)
			continue
		}
		if at, err := got.Updraft.Access(); err != nil || at.Token() != "a-token-that-is-long-enough" {
			t.Errorf("its token is not found by the directory of the file: %v", err)
		}
	}
}
