// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

const head = "apiVersion: parliament/v0\nkind: Lab\n"

const exampleRoost = "../examples/rack/roost"

// read is of a lab whose site is its own, or one of the examples.
func read(t *testing.T, body string) *Lab {
	t.Helper()
	l, err := Read(strings.NewReader(head+body), "", "", platforms.Of(exampleRoost))
	if err != nil {
		t.Fatalf("%q: %v", body, err)
	}
	return l
}

func TestReadDefaults(t *testing.T) {
	l := read(t, "trays: 1\n")
	f := l.file
	if f.KVM || f.Powered || f.Internet || f.Ethernet || f.Network != "none" || f.Racks != 1 || len(l.machines) != 0 ||
		!slices.Equal(f.Ports, []uint16{22}) || f.Images != (fileImages{"ghcr.io/sineferro", "dev"}) {
		t.Errorf("got %+v", l)
	}
	l = read(t, "trays: 1\nimages: {tag: v1}\nports: []\n")
	if l.file.Images != (fileImages{"ghcr.io/sineferro", "v1"}) || len(l.file.Ports) != 0 {
		t.Errorf("got %+v", l)
	}
}

// TestImagesOfTheRelease has a lab take the images of the release whose program writes it, as it names files of theirs. Any other
// program has no images of its own.
func TestImagesOfTheRelease(t *testing.T) {
	for version, want := range map[string]string{
		"v0.1.0-0123456": "v0.1.0", "v0.1.0": "v0.1.0", "v1.20.3-rc.1-0123456": "v1.20.3-rc.1",
		"v0.1.0-0123456-dirty": "dev", "0123456": "dev", "unknown": "dev", "": "dev",
		"v0.0.0-20261225120000-0123456789ab": "dev",
	} {
		for body, tag := range map[string]string{"": want, "images: {registry: a}\n": want, "images: {tag: v9}\n": "v9"} {
			l, err := Read(strings.NewReader(head+"trays: 1\n"+body), "", version, nil)
			if err != nil || l.file.Images.Tag != tag {
				t.Errorf("%s, %q: got %+v, %v, want the tag %s", version, body, l, err, tag)
			}
		}
	}
}

func TestReadRefuses(t *testing.T) {
	for _, c := range []struct{ body, says string }{
		{"trays: 4\ntrais: 4\n", "line 4: /trais: the valid keys are address, "},
		{"trays: four\n", "line 3: /trays: text, expected a whole number"},
		{"trays: 4\n---\ntrays: 4\n", "more than one document"},
		{"", "trays: "},
		{"trays: 5000\n", "trays: "},
		{"trays: 1\nracks: 0\n", "racks: "},
		{"trays: 4\nracks: 4096\n", "trays: "},
		{"trays: 4\nmachines: 5\n", "machines: "},
		{"trays: 100\nracks: 10\nmachines: 100\naddress: 10.0.0.1/16\n", "machines: "},
		{"trays: 1\nmemory: 64\n", "memory: "},
		{"trays: 1\ndisk: 100\n", "disk: "},
		{"trays: 1\nname: Lab\n", "name: "},
		{"trays: 1\nname: 1lab\n", "name: "},
		{"trays: 1\nname: bmc-r1-tray-01\n", "name: "},
		{"trays: 1\nname: host-a\n", "name: "},
		{"trays: 1\nports: [22, 80, 22]\n", "ports[2]: "},
		{"trays: 1\nports: [0]\n", "ports[0]: "},
		{"trays: 1\nports: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11]\n", "ports: "},
		{"trays: 1\nkvmGroup: 992\n", "kvmGroup: "},
		{"trays: 1\ninternet: true\n", "internet: "},
		{"trays: 1\nethernet: true\n", "ethernet: "},
		{"trays: 62\nmachines: 1\nethernet: true\n", "trays: "},
		{"trays: 1\nmachines: 1\nracks: 64\nethernet: true\n", "racks: "},
		{"trays: 1\nnetwork: hosts\n", "address: "},
		{"trays: 1\nnetwork: a b\naddress: 10.0.0.1/24\n", "network: "},
		{"trays: 1\nnetwork: hosts\naddress: 10.0.0.1\n", "address: "},
		{"trays: 1\naddress: \"fd00::1/64\"\n", "address: "},
		{"trays: 254\nmachines: 254\n", "address: "},
		{"trays: 1\naddress: 10.0.0.0/24\n", "address: "},
		{"trays: 1\naddress: 10.0.0.255/24\n", "address: "},
		{"trays: 1\naddress: 127.0.0.5/24\n", "address: "},
		{"trays: 1\naddress: 0.0.0.5/24\n", "address: "},
		{"trays: 1\naddress: 224.0.0.5/24\n", "address: "},
		{"trays: 1\nprovisioner: dhcp.prov\n", "provisioner: "},
		{"trays: 1\nnetwork: namespace\nprovisioner: network\n", "provisioner: "},
		{"trays: 1\nnetwork: hosts\naddress: 10.0.0.1/24\nprovisioner: dhcp.prov\n", "provisioner: "},
		{"trays: 1\nimages: {registry: \"a b\"}\n", "images.registry: "},
		{"trays: 1\nimages: {registry: ghcr.io/}\n", "images.registry: "},
		{"trays: 1\nimages: {tag: \"\"}\n", "images.tag: "},
		{"trays: 1\nimages: {tag: \"a:b\"}\n", "images.tag: "},
		{"trays: 1\nimages: {tag: a/b}\n", "images.tag: "},
		{"trays: 1\nimages: {tag: " + strings.Repeat("a", 129) + "}\n", "images.tag: "},
		{"trays: 1\nmachines: 1\ncard: rtl8139\n", "card: "},
		{"trays: 1\ncard: e1000e\n", "card: "},
		{"trays: 1\nslots: {1: {vfio-user: /cards}}\n", "slots: "},
		{"trays: 1\nmachines: 1\nslots: {0: {vfio-user: /cards}}\n", "slots: "},
		{"trays: 1\nmachines: 1\nslots: {9: {vfio-user: /cards}}\n", "slots: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: cards}}\n", "slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards/}}\n", "slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards/../x}}\n", "slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards-%n}}\n", "slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /" + strings.Repeat("a", 48) + "}}\n", "slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards}, 2: {vfio-user: /cards}}\n", "slots[2]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {}}\n", "slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards, functions: {}}}\n", "slots[1].functions.count: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards, functions: {count: 128}}}\n", "slots[1].functions.count: "},
		{"trays: 1\nmachines: 1\nslots:\n  1: {vfio-user: /a, functions: {count: 100}}\n" +
			"  2: {vfio-user: /b, functions: {count: 27}}\n",
			"slots: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /" + strings.Repeat("a", 42) + ", functions: {count: 1}}}\n",
			"slots[1]: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards, part: card1.fw}}\n", "slots[1].part: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /a, part: card1}, 2: {vfio-user: /b, part: card1}}\n", "slots[2].part: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /cards, control: true}}\n", "slots[1].control: "},
		{"trays: 1\nmachines: 1\nslots: {1: {vfio-user: /" + strings.Repeat("a", 40) + ", part: card1, control: true}}\n",
			"slots[1]: "},
	} {
		_, err := Read(strings.NewReader(head+c.body), "", "", nil)
		if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: got %v, want %q", c.body, err, c.says)
		}
	}
	for says, text := range map[string]string{
		"/apiVersion: ": "kind: Lab\ntrays: 1\n",
		"/kind: ":       "apiVersion: parliament/v0\nkind: Site\ntrays: 1\n",
	} {
		_, err := Read(strings.NewReader(text), "", "", nil)
		if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q: got %v, want %q", text, err, says)
		}
	}
	read(t, "trays: 253\nmachines: 253\n") // the most that the default address has room for
	read(t, "trays: 1\nname: bmcs\nimages: {registry: \"localhost:5000/x-y/z\", tag: _a.B-1}\n")
	read(t, "racks: 63\ntrays: 61\nmachines: 1\nethernet: true\n")
}

type port struct {
	Name, Protocol string
	Port           int
	EndPort        int `yaml:"endPort"`
	TargetPort     int `yaml:"targetPort"`
}

type object struct {
	Kind     string
	Metadata struct{ Name string }
	Spec     struct {
		Ports           []port
		Selector        map[string]any
		ClusterIP       string `yaml:"clusterIP"`
		Unready         bool   `yaml:"publishNotReadyAddresses"`
		Volumes         []any  `yaml:"volumeClaimTemplates"`
		Management      string `yaml:"podManagementPolicy"`
		Ingress, Egress []struct {
			From, To []map[string]any
			Ports    []port
		}
		Template struct {
			Metadata struct{ Annotations map[string]string }
			Spec     struct {
				SecurityContext struct {
					SupplementalGroups []int `yaml:"supplementalGroups"`
				} `yaml:"securityContext"`
				InitContainers []container `yaml:"initContainers"`
				Containers     []container
			}
		}
	}
}

type container struct {
	Name, Image     string
	SecurityContext struct {
		RunAsUser    int `yaml:"runAsUser"`
		Capabilities struct{ Add, Drop []string }
	} `yaml:"securityContext"`
	Resources    struct{ Requests, Limits map[string]string }
	StartupProbe struct {
		Exec     struct{ Command []string }
		Period   int `yaml:"periodSeconds"`
		Failures int `yaml:"failureThreshold"`
	} `yaml:"startupProbe"`
}

func objects(t *testing.T, text []byte) map[string]object {
	t.Helper()
	all := map[string]object{}
	d := yaml.NewDecoder(bytes.NewReader(text))
	for {
		var o object
		if err := d.Decode(&o); err != nil {
			if err.Error() == "EOF" {
				return all
			}
			t.Fatal(err)
		}
		all[o.Metadata.Name] = o
	}
}

func kustomize(t *testing.T, body string) map[string][]byte {
	t.Helper()
	files, err := read(t, body).Kustomize()
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestCounts holds all that a count changes to what parliament makes of the site file: the n-th BMC by name is at port n.
func TestCounts(t *testing.T) {
	for _, c := range []struct{ racks, trays, machines, switches int }{
		{1, 1, 1, 0}, {1, 10, 3, 0}, {1, 18, 18, 0}, {1, 100, 100, 0}, {10, 18, 2, 0}, {2, 4, 0, 0},
		{1, 4, 2, 1}, {10, 18, 2, 12},
	} {
		t.Run(fmt.Sprint(c), func(t *testing.T) {
			files := kustomize(t, fmt.Sprintf("together: site\nracks: %d\ntrays: %d\nmachines: %d\nethernet: %t\n"+
				"ports: [22, 443]\n", c.racks, c.trays, c.machines, c.switches > 0))
			s, err := site.Read(bytes.NewReader(files["config/site.yaml"]))
			if err != nil {
				t.Fatal(err)
			}
			if len(s.Enclosures) != c.racks*c.trays+c.switches {
				t.Fatalf("%d enclosures", len(s.Enclosures))
			}
			var names []string
			for name := range s.Enclosures {
				names = append(names, name)
			}
			slices.Sort(names)
			services := objects(t, files["services.yaml"])
			var machines []string
			for i, name := range names {
				want := []port{{"redfish", "", 443, 0, 10001 + i}, {"ipmi", "UDP", 623, 0, 10001 + i},
					{"console", "UDP", 10001 + i, 0, 10001 + i}}
				if got := services["bmc-"+name].Spec.Ports; !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %+v", name, got)
				}
				vm := s.Enclosures[name].VM
				if s.Enclosures[name].Kind == "switch" {
					if i < c.racks*c.trays || vm != "" {
						t.Errorf("%s is among the trays, or has %q", name, vm)
					}
					continue
				}
				if at := s.Enclosures[name].At; (vm != "") != (at.Unit <= c.machines) {
					t.Errorf("%s at unit %d has %q", name, at.Unit, vm)
				}
				if vm == "" {
					continue
				}
				machines = append(machines, name)
				n := len(machines)
				if !strings.Contains(string(files["config/"+vm]), fmt.Sprintf("{tap: tap%d}", n)) ||
					!strings.Contains(string(files["config/links"]), fmt.Sprintf("add dev tap%d mode tap user 1000\n", n)) {
					t.Errorf("%s has not tap%d", name, n)
				}
				address := fmt.Sprintf("10.77.0.%d", n+1)
				line := fmt.Sprintf("\n%s %s %d %d\n", name, address, 10001+i, 20000+n)
				if !strings.Contains(string(files["config/machines"]), line) {
					t.Errorf("%s is not a machine at %s", name, address)
				}
				want = []port{{"p22", "", 22, 0, 20000 + n}, {"p443", "", 443, 0, 21000 + n}}
				if got := services["host-"+name].Spec.Ports; !reflect.DeepEqual(got, want) {
					t.Errorf("%s: %+v", name, got)
				}
				for _, p := range want {
					rule := fmt.Sprintf(" %d : %s . %d,\n", p.TargetPort, address, p.Port)
					if !strings.Contains(string(files["config/rules.nft"]), rule) {
						t.Errorf("no rule leads from %d to %s", p.TargetPort, name)
					}
				}
			}
			if len(services) != 1+len(names)+len(machines) {
				t.Errorf("%d services", len(services))
			}
			in := objects(t, files["policy.yaml"])["lab"].Spec.Ingress[0].Ports
			last := 10000 + len(names)
			opens := []port{{"", "TCP", 7443, 0, 0}, {"", "TCP", 10001, last, 0}, {"", "UDP", 10001, last, 0}}
			if n := len(machines); n > 0 {
				opens = append(opens, port{"", "TCP", 20001, 20000 + n, 0}, port{"", "TCP", 21001, 21000 + n, 0})
			}
			if !reflect.DeepEqual(in, opens) {
				t.Errorf("the policy opens %+v, want %+v", in, opens)
			}
		})
	}
}

func TestSizes(t *testing.T) {
	for body, want := range map[string][3]int{
		"ethernet: true\n": {500 + 30*51 + 3*500, 320 + 48*51 + 3*(1024+96+256), 1024 + 3*2*4096},

		"":            {250 + 30*50 + 3*500, 256 + 48*50 + 3*(1024+96+256), 1024 + 3*2*4096},
		"kvm: true\n": {250 + 30*50 + 3*500, 256 + 48*50 + 3*(1024+96), 1024 + 3*2*4096},
	} {
		l := read(t, "trays: 50\nmachines: 3\nmemory: 1024\ndisk: 4096\n"+body)
		p := l.newPart(l.shared(names{}), "")
		if got := [3]int{p.CPU, p.PodMemory, p.Volume}; got != want {
			t.Errorf("%q: got %v, want %v", body, got, want)
		}
	}
}

// TestPolicies has every rule of each setting.
func TestPolicies(t *testing.T) {
	const (
		dns   = "namespace kube-system, pods k8s-app=kube-dns: UDP 53, TCP 53"
		own   = "all pods: "
		bmcs  = "TCP 10001-10002, UDP 10001-10002"
		in    = own + "TCP 7443, " + bmcs + ", TCP 20001-20001"
		world = "0.0.0.0/0 but [10.0.0.0/8 100.64.0.0/10 169.254.0.0/16 172.16.0.0/12 192.168.0.0/16]: "
	)
	for body, want := range map[string][2][]string{
		"": {{in}, {dns}},
		"network: hosts\naddress: 10.79.0.1/24\n": {{in}, {dns}},
		"network: namespace\n":                    {{in}, {dns, own}},
		"network: namespace\ninternet: true\n":    {{in}, {dns, own, world}},
		"network: namespace\nprovisioner: dhcp.prov\n": {
			{in, "namespace prov: UDP 67, " + bmcs}, {dns, own, "namespace prov: "}},
	} {
		spec := objects(t, kustomize(t, "trays: 2\nmachines: 1\n"+body)["policy.yaml"])["lab"].Spec
		var got [2][]string
		for _, r := range spec.Ingress {
			got[0] = append(got[0], peers(r.From)+": "+ports(r.Ports))
		}
		for _, r := range spec.Egress {
			got[1] = append(got[1], peers(r.To)+": "+ports(r.Ports))
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %q\nwant %q", body, got, want)
		}
	}
}

func ports(all []port) string {
	var said []string
	for _, p := range all {
		text := fmt.Sprintf("%s %d", p.Protocol, p.Port)
		if p.EndPort != 0 {
			text += fmt.Sprintf("-%d", p.EndPort)
		}
		said = append(said, text)
	}
	return strings.Join(said, ", ")
}

func peers(all []map[string]any) string {
	var said []string
	for _, p := range all {
		if block, ok := p["ipBlock"].(map[string]any); ok {
			return fmt.Sprintf("%v but %v", block["cidr"], block["except"])
		}
		if s, ok := p["namespaceSelector"].(map[string]any); ok {
			said = append(said, fmt.Sprintf("namespace %v", s["matchLabels"].(map[string]any)["kubernetes.io/metadata.name"]))
		}
		if s, ok := p["podSelector"].(map[string]any); ok {
			labels, _ := s["matchLabels"].(map[string]any)
			for label, value := range labels {
				said = append(said, fmt.Sprintf("pods %s=%v", path.Base(label), value))
			}
			if len(labels) == 0 {
				said = append(said, "all pods")
			}
		}
	}
	return strings.Join(said, ", ")
}

// TestReady has a pod wait for every BMC of its own before it can be ready, whoever made the site.
func TestReady(t *testing.T) {
	own, _ := ownFiles(t, row, "")
	for name, c := range map[string]struct {
		base  map[string][]byte
		waits map[string]string
	}{
		"made":   {kustomize(t, "trays: 2\nmachines: 1\n"), map[string]string{"lab": "inventory"}},
		"own":    {own, map[string]string{"lab": "inventory"}},
		"groups": {kustomize(t, "racks: 2\ntrays: 2\n"), map[string]string{"lab": "inventory", "lab-r1": "up", "lab-r2": "up"}},
	} {
		for object, set := range objects(t, c.base["statefulset.yaml"]) {
			got := set.Spec.Template.Spec.Containers[0].StartupProbe
			want := []string{"test", "-e", "/data/run/" + c.waits[object]}
			if !slices.Equal(got.Exec.Command, want) || got.Period*got.Failures != 600 {
				t.Errorf("%s: %s waits by %+v, want %q", name, object, got, want)
			}
		}
	}
}

// TestPod has what each setting makes of the pod: which containers there are, what each may do, and the devices.
func TestPod(t *testing.T) {
	const (
		dhcp  = ", dhcp NET_ADMIN NET_BIND_SERVICE SETUID SETGID"
		fixed = "net NET_ADMIN tun, disks, lab tun"
		plain = fixed + dhcp
	)
	for body, want := range map[string]string{
		"":                           plain,
		"ethernet: true\n":           plain,
		"dhcp: false\n":              fixed,
		"kvm: true\n":                "net NET_ADMIN tun, disks, lab kvm tun" + dhcp,
		"kvm: true\nkvmGroup: 992\n": "net NET_ADMIN tun, disks, lab kvm tun" + dhcp + ", groups [992]",
		"network: hosts\naddress: 10.79.0.1/24\n":                       fixed + ", networks hosts@net1",
		"network: hosts\naddress: 10.79.0.1/24\nprovisioner: network\n": "net NET_ADMIN tun, lab tun, networks hosts@net1",
		"network: namespace\nprovisioner: dhcp.prov\n": "net NET_ADMIN tun, lab tun, " +
			"relay NET_ADMIN NET_RAW NET_BIND_SERVICE SETUID SETGID",
	} {
		pod := objects(t, kustomize(t, "trays: 2\nmachines: 1\n"+body)["statefulset.yaml"])["lab"].Spec.Template
		var said []string
		for _, c := range append(pod.Spec.InitContainers, pod.Spec.Containers...) {
			text := strings.Join(append([]string{c.Name}, c.SecurityContext.Capabilities.Add...), " ")
			for _, device := range []string{"kvm", "tun"} {
				if c.Resources.Limits["devic.es/"+device] == "1" {
					text += " " + device
				}
			}
			said = append(said, text)
			may := c.SecurityContext.Capabilities
			if !slices.Equal(may.Drop, []string{"ALL"}) || (c.SecurityContext.RunAsUser == 0) != (may.Add != nil) {
				t.Errorf("%q: %s has %+v", body, c.Name, c.SecurityContext)
			}
		}
		if g := pod.Spec.SecurityContext.SupplementalGroups; g != nil {
			said = append(said, fmt.Sprint("groups ", g))
		}
		if n := pod.Metadata.Annotations["k8s.v1.cni.cncf.io/networks"]; n != "" {
			said = append(said, "networks "+n)
		}
		if got := strings.Join(said, ", "); got != want {
			t.Errorf("%q:\n got %s\nwant %s", body, got, want)
		}
	}
}

// TestCardWithoutCable has a tray's second card named and in no cable, by which its node is told that the cable is out. Without
// that QEMU gives it a link and an address, for which an installed system waits at each boot.
func TestCardWithoutCable(t *testing.T) {
	for body, want := range map[string]string{
		"": "host.cable.2", "network: hosts\naddress: 10.79.0.1/24\n": "host.cable.2",
		"network: namespace\nethernet: true\n": "host.cable.1 host.cable.2",
	} {
		s, err := site.Read(bytes.NewReader(kustomize(t, "trays: 1\nmachines: 1\n"+body)["config/site.yaml"]))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(slices.Sorted(maps.Keys(s.Kinds["tray"].Ports)), " "); got != want {
			t.Errorf("%q: the trays have the ports %q, want %q", body, got, want)
		}
		for _, l := range s.Links {
			if l.A.Component == "host.cable.2" || l.B.Component == "host.cable.2" {
				t.Errorf("%q: the second card is in %s", body, l.Path)
			}
		}
	}
}

// TestRules has which settings let a machine out of the pod, where its NetworkPolicy says how far, and ask it for an address.
func TestRules(t *testing.T) {
	for body, want := range map[string][3]bool{
		"":              {false, false, true},
		"dhcp: false\n": {},
		"network: hosts\naddress: 10.79.0.1/24\n":      {},
		"network: namespace\n":                         {true, true, true},
		"network: namespace\nprovisioner: dhcp.prov\n": {true, true, true},
	} {
		rules := string(kustomize(t, "trays: 2\nmachines: 1\n"+body)["config/rules.nft"])
		var got [3]bool
		for i, rule := range []string{"iifname \"lab0\" accept", "ip daddr != 10.77.0.1 accept", "udp dport 67 accept"} {
			got[i] = strings.Contains(rules, "    "+rule+"\n")
		}
		if got != want {
			t.Errorf("%q: got %v, want %v", body, got, want)
		}
	}
}

// TestEthernet has the cables, and where the way out is.
func TestEthernet(t *testing.T) {
	for _, c := range []struct {
		body, uplink string
		links        []string
	}{
		{"trays: 2\nmachines: 1\n", "switch-r1/swp64", []string{
			"r1-tray-01/host.cable.1 switch-r1/swp1 r1-tray-01-cable",
			"r1-tray-02/host.cable.1 switch-r1/swp2 r1-tray-02-cable"}},
		{"racks: 2\ntrays: 1\nmachines: 1\n", "switch-spine-1/swp64", []string{
			"r1-tray-01/host.cable.1 switch-r1/swp1 r1-tray-01-cable", "r2-tray-01/host.cable.1 switch-r2/swp1 r2-tray-01-cable",
			"switch-r1/swp62 switch-spine-1/swp1 r1-spine-1-cable", "switch-r2/swp62 switch-spine-1/swp2 r2-spine-1-cable",
			"switch-r1/swp63 switch-spine-2/swp1 r1-spine-2-cable", "switch-r2/swp63 switch-spine-2/swp2 r2-spine-2-cable"}},
	} {
		files := kustomize(t, c.body+"ethernet: true\ntogether: site\n")
		s, err := site.Read(bytes.NewReader(files["config/site.yaml"]))
		if err != nil {
			t.Fatal(err)
		}
		var links []string
		for _, l := range s.Links {
			links = append(links,
				fmt.Sprintf("%s/%s %s/%s %s", l.A.Enclosure, l.A.Component, l.B.Enclosure, l.B.Component, l.Path))
		}
		if !slices.Equal(links, c.links) {
			t.Errorf("%q: got %q", c.body, links)
		}
		if !strings.Contains(string(files["config/env"]), "\nUPLINK="+c.uplink+"\n") {
			t.Errorf("%q: %s", c.body, files["config/env"])
		}
	}
	// What the largest needs is there: the platform of the image has each port of the kind, and one more for the uplink.
	files := kustomize(t, "racks: 63\ntrays: 61\nmachines: 1\nethernet: true\ntogether: site\n")
	s, err := site.Read(bytes.NewReader(files["config/site.yaml"]))
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile("../images/roost/platforms/switch/hardware.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var platform struct {
		Links map[string]struct{ Width int }
	}
	if err := yaml.Unmarshal(text, &platform); err != nil {
		t.Fatal(err)
	}
	ports := s.Kinds["switch"].Ports
	for name, width := range ports {
		if platform.Links[name].Width != width {
			t.Errorf("the platform has %s at a width of %d", name, platform.Links[name].Width)
		}
	}
	if _, in := ports["swp64"]; in || platform.Links["swp64"].Width == 0 || len(ports) != 63 {
		t.Errorf("the kind has the ports %v", ports)
	}
}

// TestWires has all that the simulated Ethernet adds to the network of the container, which is the same in every setting.
func TestWires(t *testing.T) {
	links := []string{"tuntap add dev up0 mode tap user 1000", "link set up0 master lab0 up",
		"tuntap add dev port1 mode tap user 1000",
		"link add wire1 type bridge mcast_snooping 0 group_fwd_mask 0x4000", "link set tap1 mtu 9000 arp off addrgenmode none",
		"link set port1 mtu 9000 arp off addrgenmode none", "link set wire1 mtu 9000 arp off addrgenmode none",
		"link set tap1 master wire1 up", "link set port1 master wire1 up", "link set wire1 up",
		"-link set tap1 master lab0 up"}
	rules := []string{"chain wires {", "type filter hook prerouting priority -300;", `iifname "wire*" notrack`,
		`iifname "wire*" drop`, `iifname "wire*" oifname "wire*" accept`, "}"}
	for _, body := range []string{"", "network: hosts\naddress: 10.79.0.10/24\n", "network: namespace\n",
		"network: namespace\ninternet: true\n", "network: namespace\nprovisioner: dhcp.prov\n"} {
		plain := read(t, "trays: 2\nmachines: 1\n"+body)
		with := read(t, "trays: 2\nmachines: 1\nethernet: true\n"+body)
		for _, write := range []func(*Lab) (map[string][]byte, error){(*Lab).Kustomize, (*Lab).Compose} {
			before, err := write(plain)
			if errors.Is(err, ErrForm) { // a relay in compose
				continue
			}
			after, err2 := write(with)
			if err != nil || err2 != nil {
				t.Fatal(err, err2)
			}
			for file, want := range map[string][]string{"config/links": links, "config/rules.nft": rules} {
				if got := added(before[file], after[file]); !slices.Equal(got, want) {
					t.Errorf("%q: %s has\n%s", body, file, strings.Join(got, "\n"))
				}
			}
			for file, text := range before {
				if bytes.Contains(text, []byte("UPLINK")) || bytes.Contains(text, []byte("wire")) {
					t.Errorf("%q: without it %s has it", body, file)
				}
			}
		}
	}
}

// added is the lines that b has beyond those of a, but for comments, and after a - those that a has beyond b's.
func added(a, b []byte) (lines []string) {
	left := map[string]int{}
	for l := range strings.Lines(string(a)) {
		left[strings.TrimSpace(l)]++
	}
	for l := range strings.Lines(string(b)) {
		if l = strings.TrimSpace(l); left[l] > 0 {
			left[l]--
		} else if !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}
	for l, n := range left {
		if n > 0 {
			lines = append(lines, "-"+l)
		}
	}
	return lines
}

// TestCompose has what of a setting is compose's own.
func TestCompose(t *testing.T) {
	within, public := `iifname "lab0" ip daddr $within accept`, `0.0.0.0/8, 10.0.0.0/8,`
	for _, c := range []struct {
		body     string
		has, not []string
	}{
		{"", []string{"/parliament-guest:dev", "lab: {internal: true}", "devices: [/dev/net/tun]", "networks: [lab]\n"},
			[]string{within, public, "kvm", `oifname != "lab0" masquerade`}},
		{"kvm: true\n", []string{"devices: [/dev/net/tun, /dev/kvm]", "KVM=yes\n"}, nil},
		{"network: namespace\n", []string{"lab: {internal: true}", within}, []string{public}},
		{"network: namespace\ninternet: true\n", []string{"lab: {internal: false}", within, public}, nil},
		{"network: hosts\naddress: 10.79.0.1/24\nprovisioner: network\n",
			[]string{"/parliament:dev", "machines: {name: hosts, external: true}", "networks: [lab, machines]", "NAMED=yes\n",
				"SYSTEM=\n"},
			[]string{within}},
	} {
		files, err := read(t, "trays: 2\nmachines: 1\n"+c.body).Compose()
		if err != nil {
			t.Fatal(err)
		}
		all := string(bytes.Join([][]byte{files["compose.yaml"], files["config/rules.nft"], files["config/env"]}, nil))
		for _, text := range c.has {
			if !strings.Contains(all, text) {
				t.Errorf("%q lacks %s", c.body, text)
			}
		}
		for _, text := range c.not {
			if strings.Contains(all, text) {
				t.Errorf("%q has %s", c.body, text)
			}
		}
	}
	if _, err := read(t, "trays: 2\nnetwork: namespace\nprovisioner: dhcp.prov\n").Compose(); !errors.Is(err, ErrForm) {
		t.Errorf("a relay in compose: %v", err)
	}
}
