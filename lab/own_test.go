// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

// row is a site of twelve enclosures of which tray-10 runs elsewhere. Its names are not padded, so tray-11 comes before tray-2.
const row = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  shelf: {platform: relay, bundle: b1}
  tray: {platform: riser, bundle: b1, ports: {card1: 16}}
enclosures:
  shelf-1: {kind: shelf, at: r1/1}
  "tray-{1..9}": {kind: tray, at: "r1/{11..19}"}
  tray-10: {kind: tray, at: r1/20, attach: "10.0.0.9:9443"}
  tray-11: {kind: tray, at: r1/21}
`

// wired is one with two machines and a switch that joins them.
const wired = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  shelf: {platform: relay, bundle: b1}
  tray: {platform: host, bundle: b1, ports: {card1: 16, host.cable.Eth1: 1, host.cable.Eth0: 1},
    network: {host.cable.Eth0: {of: lan}}}
  leaf: {platform: switch, bundle: b1, ports: {"swp{1..63}": 1}, network: {"swp{1..63}": {of: lan, joins: any}}}
networks: {lan: {technology: Ethernet 25}}
enclosures:
  leaf-1: {kind: leaf, at: r1/1}
  shelf-1: {kind: shelf, at: r1/2}
  node-1: {kind: tray, at: r1/3}
  "node-{2..3}": {kind: tray, at: "r1/{4..5}", vm: "vm-node-{2..3}.yaml"}
links:
  - {a: "node-{2..3}/host.cable.Eth0", b: "leaf-1/swp{2..3}"}
`

// unplugged is one whose machine has a second card, in no cable, as the site of the lab's own trays says it.
const unplugged = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds:
  tray: {platform: host, bundle: b1, ports: {host.cable.2: 1}}
enclosures:
  node-2: {kind: tray, at: r1/1, vm: vm-node-2.yaml}
`

func readOwn(t *testing.T, siteText, body string) (*Lab, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rack.yaml"), []byte(siteText), 0o600); err != nil {
		t.Fatal(err)
	}
	return Read(strings.NewReader(head+"site: rack.yaml\n"+body), dir, "", nil)
}

func ownFiles(t *testing.T, siteText, body string) (base, project map[string][]byte) {
	t.Helper()
	l, err := readOwn(t, siteText, body)
	if err != nil {
		t.Fatal(err)
	}
	base, err = l.Kustomize()
	if err != nil {
		t.Fatal(err)
	}
	project, err = l.Compose()
	if err != nil {
		t.Fatal(err)
	}
	return base, project
}

func holds(t *testing.T, name string, text []byte, has, not []string) {
	t.Helper()
	for _, part := range has {
		if !bytes.Contains(text, []byte(part)) {
			t.Errorf("%s lacks %s", name, part)
		}
	}
	for _, part := range not {
		if bytes.Contains(text, []byte(part)) {
			t.Errorf("%s has %s", name, part)
		}
	}
}

// TestOwnSite has a site without machines: each BMC at the port that parliament gives it, and nothing that machines need.
func TestOwnSite(t *testing.T) {
	base, project := ownFiles(t, row, "roost: my-rack\n")

	services := objects(t, base["services.yaml"])
	names := []string{"shelf-1", "tray-1", "tray-11", "tray-2", "tray-3", "tray-4", "tray-5", "tray-6", "tray-7", "tray-8",
		"tray-9"}
	for i, name := range names {
		want := []port{{"redfish", "", 443, 0, 10001 + i}, {"ipmi", "UDP", 623, 0, 10001 + i},
			{"console", "UDP", 10001 + i, 0, 10001 + i}}
		if got := services["bmc-"+name].Spec.Ports; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if len(services) != 1+len(names) {
		t.Errorf("%d services", len(services))
	}
	in := objects(t, base["policy.yaml"])["lab"].Spec.Ingress[0].Ports
	want := []port{{"", "TCP", 7443, 0, 0}, {"", "TCP", 10001, 10011, 0}, {"", "UDP", 10001, 10011, 0}}
	if !reflect.DeepEqual(in, want) {
		t.Errorf("the policy opens %+v", in)
	}

	pod := objects(t, base["statefulset.yaml"])["lab"].Spec.Template.Spec
	if len(pod.InitContainers) != 0 || len(pod.Containers) != 1 {
		t.Fatalf("the pod has %+v", pod)
	}
	c := pod.Containers[0]
	if c.SecurityContext.RunAsUser != 1000 || c.SecurityContext.Capabilities.Add != nil ||
		!reflect.DeepEqual(c.Resources.Limits, map[string]string{"memory": "1664Mi"}) {
		t.Errorf("the container has %+v", c)
	}
	holds(t, "statefulset.yaml", base["statefulset.yaml"], []string{
		"- {name: roost, mountPath: /opt/roost, readOnly: true}",
		"- {name: roost, persistentVolumeClaim: {claimName: my-rack, readOnly: true}}"}, nil)
	holds(t, "kustomization.yaml", base["kustomization.yaml"],
		[]string{"The lab lab: the 11 enclosures of rack.yaml, 0 of them", "keys accounts, token and attach-tokens, and\n"},
		[]string{"user-data"})
	holds(t, "compose.yaml", project["compose.yaml"], []string{
		"# 10002 tray-1\n# 10003 tray-11\n# 10004 tray-2\n", "/parliament:dev",
		"command: [lab-serve]", `user: "1000:1000"`,
		`"../my-rack:/opt/roost:ro"`, "secrets: [accounts, token, tls.crt, tls.key, attach-tokens]\n", "  attach-tokens: {file:"},
		[]string{"cap_add", "devices", "sysctls", "user-data"})

	for name, files := range map[string]map[string][]byte{"the base": base, "the project": project} {
		var config []string
		for file := range files {
			if strings.HasPrefix(file, "config/") {
				config = append(config, file)
			}
		}
		slices.Sort(config)
		if !slices.Equal(config, []string{"config/env", "config/site.yaml"}) {
			t.Errorf("%s has %q", name, config)
		}
		if text := string(files["config/site.yaml"]); text != written+row {
			t.Errorf("%s has another site:\n%s", name, text)
		}
		dir := t.TempDir()
		for range 2 { // what is written once is known as the lab's own the next time
			if err := Write(dir, files); err != nil {
				t.Error(err)
			}
		}
	}
}

// TestOwnMachines has the machines that the site says, and the switch that they are joined by.
func TestOwnMachines(t *testing.T) {
	base, project := ownFiles(t, wired, "ethernet: true\nuplink: leaf-1/swp64\nmemory: 1024\ndisk: 4096\n")
	const machines = "\nnode-2 10.77.0.2 10003 20001\nnode-3 10.77.0.3 10004 20002\n"
	for _, files := range []map[string][]byte{base, project} {
		holds(t, "machines", files["config/machines"], []string{machines}, nil)
		holds(t, "networks", files["config/networks.yaml"], []string{"\n  lan:\n    ethernet:\n      uplink: leaf-1/swp64=up0\n",
			"\n      taps:\n      - node-2/host.cable.Eth0=port1\n      - node-3/host.cable.Eth0=port2\n"},
			[]string{"remote", "listen"})
		holds(t, "env", files["config/env"], []string{"\nUPLINK=leaf-1/swp64\n"}, nil)
		holds(t, "vm-node-3.yaml", files["config/vm-node-3.yaml"], []string{"directory: /data/vms/node-3\n", "{tap: tap2}"}, nil)
		if files["config/vm-node-1.yaml"] != nil || files["config/links"] == nil || files["config/rules.nft"] == nil {
			t.Error("the files are not those of two machines")
		}
	}
	services := objects(t, base["services.yaml"])
	ssh := services["host-node-3"].Spec.Ports
	if len(services) != 1+5+2 || !reflect.DeepEqual(ssh, []port{{"p22", "", 22, 0, 20002}}) {
		t.Errorf("%d services, and node-3 at %+v", len(services), ssh)
	}
	pod := objects(t, base["statefulset.yaml"])["lab"].Spec.Template.Spec
	if len(pod.InitContainers) != 2 || pod.Containers[0].Resources.Limits["devic.es/tun"] != "1" ||
		pod.Containers[0].Resources.Limits["memory"] != "3712Mi" { // 256, 5 of 128, 2 of 1024 and 96 and 256, and 64
		t.Errorf("the pod has %+v", pod)
	}
	holds(t, "statefulset.yaml", base["statefulset.yaml"], nil, []string{"name: roost"})
	holds(t, "compose.yaml", project["compose.yaml"], []string{"/parliament-guest:dev", "[lab-up]", "user-data]\n"},
		[]string{"/opt/roost", "attach-tokens"})
}

// TestSlotsAndCard has each machine's own socket in each slot, and the model at the card that the lab's network is at.
func TestSlotsAndCard(t *testing.T) {
	type functions struct {
		Count  int
		Socket string `yaml:"vfio-user"`
	}
	type slot struct {
		Socket    string `yaml:"vfio-user"`
		Functions functions
		Part      string
		Control   string
	}
	// machine is what tyto reads of the settings of one, by the names of its keys.
	type machine struct {
		Network map[string]string
		Cards   map[string]map[string]string
		Slots   map[int]slot
	}
	longest := "/" + strings.Repeat("a", 47)
	long := "/" + strings.Repeat("a", 41) // with room for the number of a function
	told := "/" + strings.Repeat("a", 39) // with room for .control
	odd := strings.ReplaceAll(wired, "host.cable.Eth", "host.cable.NIC.")
	tap := map[string]string{"tap": "tap2"}
	for body, want := range map[string]machine{
		"": {Network: tap},
		"slots: {8: {vfio-user: " + longest + "}, 1: {vfio-user: /run/cards.d}}\n": {Network: tap,
			Slots: map[int]slot{8: {Socket: longest + "/node-3"}, 1: {Socket: "/run/cards.d/node-3"}}},
		"slots: {2: {vfio-user: " + long + ", functions: {count: 2}}}\n": {Network: tap, Slots: map[int]slot{
			2: {Socket: long + "/node-3", Functions: functions{2, long + "/node-3.vf%f"}}}},
		"slots: {1: {vfio-user: /a, part: card1}, 2: {vfio-user: /b, part: Card_2, control: false}}\n": {Network: tap,
			Slots: map[int]slot{1: {Socket: "/a/node-3", Part: "card1"}, 2: {Socket: "/b/node-3", Part: "Card_2"}}},
		"slots: {3: {vfio-user: " + told + ", functions: {count: 1}, part: card1, control: true}}\n": {Network: tap,
			Slots: map[int]slot{3: {told + "/node-3", functions{1, told + "/node-3.vf%f"}, "card1", told + "/node-3.control"}}},
		"card: virtio\n": {Cards: map[string]map[string]string{"NIC.0": {"tap": "tap2", "model": "virtio"}}},
		"card: e1000e\n": {Cards: map[string]map[string]string{"NIC.0": {"tap": "tap2", "model": "e1000e"}}},
	} {
		base, project := ownFiles(t, odd, body)
		for _, files := range []map[string][]byte{base, project} {
			var got machine
			if err := yaml.Unmarshal(files["config/vm-node-3.yaml"], &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%q: got %+v, %v, want %+v", body, got, err, want)
			}
		}
	}
	// a card that the site has in no cable is not the one
	base, _ := ownFiles(t, unplugged, "card: e1000e\n")
	first := []string{"\ncards: {\"1\": {tap: tap1, model: e1000e}}\n"}
	holds(t, "vm of a card that is out", base["config/vm-node-2.yaml"], first, nil)
	made := kustomize(t, "trays: 1\nmachines: 1\ncard: e1000e\n")
	holds(t, "vm of the lab's own", made["config/vm-r1-tray-01.yaml"], first, nil)
}

// TestAccelerator has QEMU get the one accelerator that the lab file says, and never the other where that does not go.
func TestAccelerator(t *testing.T) {
	for body, has := range map[string]string{
		"":            "over this.\nqemu: /usr/local/bin/lab-qemu\naccelerator: tcg\n",
		"kvm: true\n": "over this.\nqemu: qemu-system-x86_64\naccelerator: kvm\n",
	} {
		holds(t, body, kustomize(t, "trays: 1\nmachines: 1\n"+body)["config/vm-r1-tray-01.yaml"], []string{has}, nil)
	}
}

func TestOwnRefuses(t *testing.T) {
	// named has a machine of this name
	named := func(name string) string {
		return strings.ReplaceAll(wired, "node-1: {kind: tray,", name+": {kind: tray, vm: vm-"+name+".yaml,")
	}
	const net = "ethernet: true\nuplink: leaf-1/swp64\n"
	long := strings.Repeat("a", 59)
	none, _, _ := strings.Cut(row, "  shelf-1:")
	for _, c := range []struct{ site, body, says string }{
		{row, "racks: 1\n", "racks: "},
		{row, "trays: 1\n", "trays: "},
		{row, "machines: 0\n", "machines: "},
		{row, "roost: ../rack\n", "roost: "},
		{row, "network: namespace\n", "no enclosure of it has a vm"},
		{row, "kvm: true\n", "no enclosure of it has a vm"},
		{row, "powered: true\n", "no enclosure of it has a vm"},
		{strings.ReplaceAll(wired, `, vm: "vm-node-{2..3}.yaml"`, ""), net, "ethernet: "},
		{row, "uplink: tray-1/x\n", "uplink: "},
		{wired, "ethernet: true\n", "uplink: "},
		{wired, "ethernet: true\nuplink: leaf-2/swp64\n", "uplink: "},
		{wired, "ethernet: true\nuplink: leaf-1\n", "uplink: "},
		{strings.ReplaceAll(wired, "Ethernet 25", "NDR"), net, "uplink: "},
		{strings.NewReplacer(`{of: lan, joins: any}`, `{of: lan, joins: any}, mgmt: {of: wan, joins: any}`,
			`ports: {"swp`, `ports: {mgmt: 1, "swp`, "networks: {", "networks: {wan: {technology: Ethernet 25}, ").Replace(wired),
			net, "uplink: "},
		{strings.ReplaceAll(wired, "host.cable.Eth0: {of", "host.cable.Eth1: {of"), net, "rack.yaml: kinds.tray.network: "},
		{wired, "ethernet: true\nuplink: leaf-1/swp2\n", "uplink: "},
		{strings.ReplaceAll(wired, "host.cable.Eth", "nic"), net, "rack.yaml: enclosures.node-2: "},
		{strings.ReplaceAll(wired, "vm: \"vm-", "vm: \"vms/"), "", "rack.yaml: enclosures.node-2.vm: "},
		{wired, "address: 10.0.0.1/30\n", "address: "},
		{strings.ReplaceAll(unplugged, "2: 1}", "2: 1, host.cable.1: 1}"), "card: e1000e\n", "rack.yaml: enclosures.node-2: "},
		{strings.ReplaceAll(wired, "host.cable.Eth", "host.cable.Eth "), "card: e1000e\n", "rack.yaml: kinds.tray.ports: "},
		{wired, "ethernet: true\nuplink: leaf-1/swp 64\n", "uplink: "},
		{strings.ReplaceAll(wired, "host.cable.Eth", "host.cable.Eth "), net, "rack.yaml: kinds.tray.ports: "},
		{named("5m"), "", "enclosures.5m: "},
		{named("12"), "", "enclosures.12: "},
		{named("ignore"), "", "enclosures.ignore: "},
		{strings.ReplaceAll(row, "shelf-1:", long+":"), "", "rack.yaml: enclosures." + long + ": "},
		{none + "  tray-10: {kind: tray, at: r1/20, attach: \"10.0.0.9:9443\"}\n", "", "runs here"},
	} {
		if _, err := readOwn(t, c.site, c.body); !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: got %v, want %q", c.body, err, c.says)
		}
	}
	for body, says := range map[string]string{
		"roost: my-rack\n": "roost: ",
		"machines: 1\nethernet: true\nuplink: switch-r1/swp64\n": "uplink: ",
	} {
		_, err := Read(strings.NewReader(head+"trays: 1\n"+body), "", "", nil)
		if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q without a site: %v", body, err)
		}
	}
	if _, err := readOwn(t, "kind: Site\n", ""); !errors.Is(err, site.ErrForm) ||
		!strings.Contains(err.Error(), "rack.yaml has an unknown version: ") {
		t.Errorf("a broken site: %v", err)
	}
	if _, err := Read(strings.NewReader(head+"site: none.yaml\n"), t.TempDir(), "", nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no site: %v", err)
	}
	whole, err := filepath.Abs("../examples/small-rack/rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Read(strings.NewReader(head+"site: "+whole+"\n"), t.TempDir(), "", platforms.Of(exampleRoost)); err != nil {
		t.Errorf("a whole path: %v", err)
	}
	read(t, "site: ../examples/small-rack/rack.yaml\n")
	for site, body := range map[string]string{named("5m"): "dhcp: false\n", named("5x"): "",
		strings.ReplaceAll(wired, "host.cable.Eth", "nic "): ""} {
		if _, err := readOwn(t, site, body); err != nil {
			t.Error(err)
		}
	}
	if _, err := readOwn(t, strings.ReplaceAll(row, "shelf-1:", long[1:]+":"), ""); err != nil {
		t.Errorf("the longest name: %v", err)
	}
}
