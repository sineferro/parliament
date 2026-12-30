// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
)

// lines is those of text without comments and indents.
func lines(text []byte) (all []string) {
	for l := range strings.Lines(string(text)) {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			all = append(all, l)
		}
	}
	return all
}

// TestLearned has all of the rules by which the lab's ports follow the machines. Only what a machine's own tap brings counts,
// and of that only addresses that a machine can have. The rules that lead to the lab file's addresses come after them.
func TestLearned(t *testing.T) {
	want := []string{
		"table inet lab-learned {",
		"map at { type inet_service : ipv4_addr; flags dynamic; }",
		"set lately { type ifname . ipv4_addr; flags dynamic, timeout; timeout 5s; }",
	}
	for n := 1; n <= 2; n++ {
		put := ""
		for _, base := range []int{20000, 21000} {
			put += fmt.Sprintf("delete @at { %d : ip saddr } add @at { %[1]d : ip saddr } ", base+n)
		}
		want = append(want, fmt.Sprintf("chain tap%d {", n),
			fmt.Sprintf(`type filter hook ingress device "tap%d" priority 0; policy accept;`, n),
			`ip saddr 10.77.4.0/22 ip saddr != { 10.77.4.0, 10.77.5.9, 10.77.7.255 } iifname . ip saddr != @lately \`,
			put+`\`, "add @lately { iifname . ip saddr }", "}")
	}
	want = append(want, "chain in {", "type nat hook prerouting priority -110; policy accept;",
		`iifname != "lab0" dnat ip to tcp dport map @at : tcp dport map { 20001-20002 : 22, 21001-21002 : 443, }`, "}", "}")
	for _, body := range []string{"", "ethernet: true\n", "network: hosts\n", "network: namespace\nprovisioner: dhcp.prov\n"} {
		files := kustomize(t, "trays: 2\nmachines: 2\nports: [22, 443]\naddress: 10.77.5.9/22\n"+body)
		rules := files["config/rules.nft"]
		got := lines(rules)
		at := slices.Index(got, want[0])
		if at < 0 || !slices.Equal(got[at:], want) {
			t.Errorf("%q: got\n%s\nwant\n%s", body, strings.Join(got[max(at, 0):], "\n"), strings.Join(want, "\n"))
		}
		holds(t, "the rules after them", rules, []string{"priority -100;", " 20002 : 10.77.5.11 . 22,\n"}, nil)
	}
	// A chain wants its device there, and a tap is only where its machine is.
	files := kustomize(t, wiredGroups)
	for _, file := range []string{"config/rules.nft", "groups/r1/rules.nft"} {
		holds(t, file, files[file], nil, []string{"lab-learned"})
	}
	files = kustomize(t, "trays: 1\nmachines: 1\nports: []\n")
	holds(t, "without ports", files["config/rules.nft"], nil, []string{"lab-learned"})
}

const conf = "config/dhcp.conf"

// TestHandsOut has where the lab answers DHCP: on its own network alone, and never beside a provisioner.
func TestHandsOut(t *testing.T) {
	for body, want := range map[string]bool{
		"machines: 1\n":                                        true,
		"machines: 1\nnetwork: namespace\n":                    true,
		"machines: 1\ndhcp: true\n":                            true,
		"machines: 1\nethernet: true\n":                        true,
		"machines: 1\ndhcp: false\n":                           false,
		"machines: 0\n":                                        false,
		"machines: 1\nnetwork: hosts\naddress: 10.79.0.1/24\n": false,
		"machines: 1\nnetwork: hosts\naddress: 10.79.0.1/24\ndhcp: false\nprovisioner: network\n": false,
		"machines: 1\nnetwork: namespace\nprovisioner: dhcp.prov\n":                               false,
	} {
		l := read(t, "trays: 1\n"+body)
		relay := strings.Contains(body, "dhcp.prov")
		base, err := l.Kustomize()
		if err != nil {
			t.Fatal(err)
		}
		sidecar := strings.Contains(string(base["statefulset.yaml"]), "- name: dhcp\n")
		seed := len(l.machines) > 0 && strings.Contains(string(base["config/env"]), "\nDHCP=yes\n")
		listed := strings.Contains(string(base["kustomization.yaml"]), "- "+conf+"\n")
		if got := [4]bool{base[conf] != nil, sidecar, seed, listed}; got != [4]bool{want, want, want, want} {
			t.Errorf("%q: got %v, want %v", body, got, want)
		}
		if relay {
			continue
		}
		project, err := l.Compose()
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(string(project["compose.yaml"]), "NET_BIND_SERVICE")
		if got != want || (project[conf] != nil) != want {
			t.Errorf("%q in compose: got %v, want %v", body, got, want)
		}
	}
	for _, body := range []string{"network: hosts\naddress: 10.79.0.1/24\n", "network: namespace\nprovisioner: dhcp.prov\n"} {
		_, err := Read(strings.NewReader(head+"trays: 1\nmachines: 1\ndhcp: true\n"+body), "", "", nil)
		if err == nil || !strings.Contains(err.Error(), "dhcp: ") {
			t.Errorf("%q: got %v", body, err)
		}
	}
}

// TestDHCP has what is handed out: to each machine the lab file's address by its name, to any other system one that is left, and
// the way out only where there is one.
func TestDHCP(t *testing.T) {
	common := []string{"port=0", "interface=lab0", "except-interface=lo", "bind-interfaces", "no-ping", "dhcp-authoritative",
		"dhcp-leasefile=/tmp/leases", "dhcp-range=10.77.0.10,10.77.0.254,255.255.255.0,1h"}
	hosts := []string{"dhcp-host=r1-tray-01,10.77.0.10", "dhcp-host=r2-tray-01,10.77.0.11"}
	for network, options := range map[string][]string{
		"none":      {"dhcp-option=option:router", "dhcp-option=option:dns-server"},
		"namespace": {"dhcp-option=option:router,10.77.0.9", "dhcp-option=option:dns-server,10.77.0.9"},
	} {
		for _, together := range []string{"site", "rack"} {
			files := kustomize(t, wiredGroups+"address: 10.77.0.9/24\nnetwork: "+network+"\ntogether: "+together+"\n")
			if got, want := lines(files[conf]), slices.Concat(common, options, hosts); !slices.Equal(got, want) {
				t.Errorf("%s, %s: got\n%s\nwant\n%s", network, together, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
	files := kustomize(t, wiredGroups)
	holds(t, "the seed of a group", files["groups/r1/env"], []string{"\nDHCP=yes\n"}, nil)
	first, others, _ := strings.Cut(string(files["statefulset.yaml"]), "\n---\n")
	const sidecar = "- name: dhcp\n"
	if files["groups/r1/dhcp.conf"] != nil || !strings.Contains(first, sidecar) || strings.Contains(others, sidecar) {
		t.Error("DHCP is not beside parliament alone")
	}
}

// stubbed runs a script of the image with programs in place of those that need rights, and with other paths.
func stubbed(t *testing.T, script string, paths, programs map[string]string, args ...string) (string, error) {
	t.Helper()
	text, err := os.ReadFile("../images/bin/" + script)
	if err != nil {
		t.Fatal(err)
	}
	for from, to := range paths {
		text = bytes.ReplaceAll(text, []byte(from), []byte(to))
	}
	bin := t.TempDir()
	for name, does := range programs {
		if err := realnode.Program(filepath.Join(bin, name), "#!/bin/sh\n"+does); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", append([]string{"-c", string(text), script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// netting gives a run of lab-net on programs that keep the devices as files, with the rules refused as often as is said. It has
// the settings of the lab file and the text of resolv.conf.
func netting(t *testing.T, body, resolv string, refused int) func() (string, error) {
	t.Helper()
	dir := t.TempDir()
	files := kustomize(t, "trays: 1\nmachines: 1\n"+body)
	for name, text := range map[string][]byte{
		"env": files["config/env"], "links": files["config/links"], "resolv.conf": []byte(resolv), "forwards": []byte("1\n"),
		"refuses": []byte(strings.Repeat("x", refused)),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := map[string]string{"/etc/lab": dir, "/etc/resolv.conf": dir + "/resolv.conf",
		"/proc/sys/net/ipv4/ip_forward": dir + "/forwards"}
	programs := map[string]string{
		"ip": "cd " + dir + "\ncase \"$1 $2\" in\n\"link delete\") rm \"dev-$3\" ;;\n" +
			"-batch*)\n  for dev in $(sed -n 's/^link add \\([^ ]*\\).*/\\1/p; " +
			"s/^tuntap add dev \\([^ ]*\\).*/\\1/p' \"$2\"); do\n" +
			"    [ ! -e \"dev-$dev\" ] || { echo 'File exists' >&2; exit 1; }\n    : > \"dev-$dev\"\n  done\nesac\n",
		"nft": "cd " + dir + "\nif [ -s refuses ]; then : > refuses; echo 'no NAT here' >&2; exit 1; fi\necho \"nft $*\"\n",
	}
	return func() (string, error) { return stubbed(t, "lab-net", paths, programs) }
}

// TestNetAgain has the network made by a run after one whose rules the kernel refused, as Kubernetes tries again.
func TestNetAgain(t *testing.T) {
	for _, body := range []string{"", "ethernet: true\n"} {
		run := netting(t, body, "", 1)
		if said, err := run(); err == nil || !strings.Contains(said, "no NAT here") {
			t.Errorf("%q: %v\n%s", body, err, said)
		}
		if said, err := run(); err != nil || !strings.Contains(said, "nft ") {
			t.Errorf("%q again: %v\n%s", body, err, said)
		}
	}
}

// TestNameServer has where the machines' questions go. Without a server they go to the lab's own address, where they are dropped,
// and to nobody that the user did not name.
func TestNameServer(t *testing.T) {
	const docker, space, says = "nameserver 127.0.0.11\n", "network: namespace\n", "no DNS server"
	for _, c := range []struct {
		body, given, resolv, dns string
		says                     bool
	}{
		{space, "", "nameserver fd00::1\nnameserver 10.96.0.10\n", "10.96.0.10", false},
		{space, "192.0.2.1", docker, "192.0.2.1", false},
		{space, "", docker, "10.77.0.1", true},
		{"", "", docker, "10.77.0.1", false},
	} {
		t.Setenv("NAMESERVER", c.given)
		said, err := netting(t, c.body, c.resolv, 0)()
		if err != nil || !strings.Contains(said, " dns="+c.dns+" ") || strings.Contains(said, says) != c.says {
			t.Errorf("%+v: %v\n%s", c, err, said)
		}
	}
}

// TestMachines has the address of each machine as the kernel holds it, by the text that nft writes, and where it is from.
func TestMachines(t *testing.T) {
	dir := t.TempDir()
	machines := kustomize(t, "trays: 3\nmachines: 3\n")["config/machines"]
	if err := os.WriteFile(filepath.Join(dir, "machines"), machines, 0o600); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{"/etc/lab": dir}
	const list = "table inet lab-learned {\n\tmap at {\n\t\ttype inet_service : ipv4_addr\n\t\tsize 65535\n\t\tflags dynamic\n"
	for elements, want := range map[string]string{
		"": "r1-tray-01 10.77.0.2 start\nr1-tray-02 10.77.0.3 start\nr1-tray-03 10.77.0.4 start\n",
		"\t\telements = { 20003 : 10.77.0.77, 21001 : 10.77.0.99,\n\t\t\t     20001 : 10.77.0.2 }\n": "" +
			"r1-tray-01 10.77.0.2 learned\nr1-tray-02 10.77.0.3 start\nr1-tray-03 10.77.0.77 learned\n",
	} {
		got, err := stubbed(t, "lab-machines", paths, map[string]string{"nft": "cat <<X\n" + list + elements + "\t}\n}\nX\n"})
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v", elements, got, err)
		}
	}
	// without the right to read it, no address is said to be one that a machine has
	got, err := stubbed(t, "lab-machines", paths, map[string]string{"nft": "exit 1\n"})
	if err == nil || strings.Contains(got, "10.77.0.2") {
		t.Errorf("got %q, %v", got, err)
	}
}

// TestSeed has what a machine's system is told of its network at its first boot.
func TestSeed(t *testing.T) {
	const top = "version: 2\nethernets:\n  lab:\n    match: {name: \"enp0s16f0\"}\n"
	for body, want := range map[string]string{
		"":                     top + "    dhcp4: true\n",
		"network: namespace\n": top + "    dhcp4: true\n    nameservers: {search: [a.example, b.example]}\n",
		"dhcp: false\n":        top + "    addresses: [10.77.0.2/24]\n",
		"network: hosts\naddress: 10.77.0.1/24\n": top + "    addresses: [10.77.0.2/24]\n",
		"network: namespace\ndhcp: false\n": top + "    addresses: [10.77.0.2/24]\n" +
			"    routes: [{to: default, via: 10.77.0.1}]\n" +
			"    nameservers: {addresses: [10.77.0.1], search: [a.example, b.example]}\n",
	} {
		dir := t.TempDir()
		files := kustomize(t, "trays: 1\nmachines: 1\n"+body)
		for name, text := range map[string][]byte{
			"env": files["config/env"], "machines": files["config/machines"],
			"resolv.conf": []byte("search a.example b.example\n"),
		} {
			if err := os.WriteFile(filepath.Join(dir, name), text, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		paths := map[string]string{"/etc/lab": dir, "/etc/resolv.conf": dir + "/resolv.conf", "/data": dir}
		out, err := stubbed(t, "lab-disks", paths,
			map[string]string{"mformat": "", "mcopy": "cat \"$4\" > " + dir + "/seed; cat \"$3\" > " + dir + "/who\n",
				"qemu-img": ": > \"$5\"\n",
				"truncate": "", "sfdisk": "", "dd": ""})
		if err != nil {
			t.Fatalf("%q: %v\n%s", body, err, out)
		}
		got, err := os.ReadFile(filepath.Join(dir, "seed"))
		if err != nil || string(got) != want {
			t.Errorf("%q: got\n%s\nwant\n%s%v", body, got, want, err)
		}
		who, err := os.ReadFile(filepath.Join(dir, "who")) // in quotes, as a machine may be called 12
		if err != nil || string(who) != "instance-id: \"r1-tray-01\"\nlocal-hostname: \"r1-tray-01\"\n" {
			t.Errorf("the machine is %s, %v", who, err)
		}
	}
}
