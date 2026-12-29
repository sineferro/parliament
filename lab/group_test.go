// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/parliament/site"
)

// hall is a site of a PoD with two rows of racks, with what stands outside of them, and everything that a site file can say of
// an enclosure.
const hall = `# of the user's own
apiVersion: parliament/v0
kind: Site
places: {hall: {kind: hall}, pod-1: {kind: pod, in: hall}, "row-{1..2}": {kind: row, in: pod-1}}
kinds:
  shelf: {platform: relay}
  tray: {platform: host, bundle: b1, ports: {host.cable.Eth0: 1, nv: 4}, network: {host.cable.Eth0: {of: eth}}}
  leaf: {platform: switch, bundle: b1, ports: {"swp{1..8}": 1}, network: {"swp{1..8}": {of: eth, joins: any}}}
networks: {eth: {technology: Ethernet 25}}
feeds: {"whip-{1..2}": {at: hall}}
enclosures:
  cooler: {kind: shelf, at: row-1/3, feeds: {from: ["whip-{1..2}"], need: 2}}
  spine: {kind: leaf, at: hall, level: 2}
repeat:
  - for: {rack: ["r{1..3}"], row: [row-1, row-1, row-2]}
    places: {"{rack}": {kind: rack, in: "{row}"}, "{rack}-door": {kind: door, in: "{rack}"}}
    buses: {"{rack}-bar": {at: "{rack}", from: ["{rack}-shelf"]}}
    enclosures:
      "{rack}-shelf": {kind: shelf, at: "{rack}/1", feeds: {from: [whip-1]}}
      "{rack}-tray-{1..2}": {kind: tray, at: "{rack}/{2..3}", feeds: {from: ["{rack}-bar", whip-2]}, group: "{rack}"}
      "{rack}-leaf": {kind: leaf, at: "{rack}-door", level: 1}
    links:
      - {a: "{rack}-tray-1/nv", b: "{rack}-tray-2/nv", path: "{rack}-cable"}
      - {a: "{rack}-tray-{1..2}/host.cable.Eth0", b: "{rack}-leaf/swp{1..2}"}
`

func parse(t *testing.T, text []byte) *site.Site {
	t.Helper()
	s, err := site.Read(bytes.NewReader(text))
	if err != nil {
		t.Fatalf("%v in\n%s", err, text)
	}
	return s
}

// nodesOf is the lines of each group's nodes, by its directory, as words.
func nodesOf(files map[string][]byte) map[string][][]string {
	groups := map[string][][]string{}
	for file, text := range files {
		dir, is := strings.CutSuffix(file, "/nodes")
		if !is {
			continue
		}
		for line := range strings.Lines(string(text)) {
			if !strings.HasPrefix(line, "#") {
				groups[dir] = append(groups[dir], strings.Fields(line))
			}
		}
	}
	return groups
}

// TestEachInOneGroup has every enclosure run once at each setting, in its group or beside parliament, and parliament, the
// Services and the group's own list agree on where it is.
func TestEachInOneGroup(t *testing.T) {
	racks := []string{"groups/r1 r1-leaf r1-shelf r1-tray-1 r1-tray-2", "groups/r2 r2-leaf r2-shelf r2-tray-1 r2-tray-2",
		"groups/r3 r3-leaf r3-shelf r3-tray-1 r3-tray-2"}
	var devices []string
	for name := range parse(t, []byte(hall)).Enclosures {
		devices = append(devices, "groups/"+name+" "+name)
	}
	slices.Sort(devices)
	for together, want := range map[string][]string{
		"site": nil,
		"":     racks,
		"rack": racks,
		"row": {"groups/row-1 cooler r1-leaf r1-shelf r1-tray-1 r1-tray-2 r2-leaf r2-shelf r2-tray-1 r2-tray-2",
			"groups/row-2 r3-leaf r3-shelf r3-tray-1 r3-tray-2"},
		"device": devices,
	} {
		body := ""
		if together != "" {
			body = "together: " + together + "\n"
		}
		base, project := ownFiles(t, hall, body)
		for form, files := range map[string]map[string][]byte{"base": base, "project": project} {
			groups := nodesOf(files)
			var got []string
			for _, dir := range slices.Sorted(maps.Keys(groups)) {
				line := dir
				for _, words := range groups[dir] {
					line += " " + words[0]
				}
				got = append(got, line)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%q: the %s has %q", together, form, got)
			}
			services := objects(t, base["services.yaml"])
			s := parse(t, files["config/site.yaml"])
			for dir, nodes := range groups {
				object := "lab-" + strings.TrimPrefix(dir, "groups/")
				host := object
				if form == "base" {
					host += "-0.lab-groups"
				}
				for i, words := range nodes {
					e := s.Enclosures[words[0]]
					bmc, operator := fmt.Sprint(10001+i), fmt.Sprint(15001+i)
					if words[1] != bmc || words[2] != operator || e.Attach != host+":"+operator || e.BMC.Redfish != host+":"+bmc {
						t.Errorf("%q: %q is %+v in the %s", together, words, e, form)
					}
					to := services["bmc-"+words[0]].Spec
					if to.Ports[0].TargetPort != 10001+i || to.Selector["app.kubernetes.io/name"] != object {
						t.Errorf("%q: the Service of %s leads to %+v", together, words[0], to)
					}
					delete(s.Enclosures, words[0])
				}
			}
			n := 0
			for _, name := range slices.Sorted(maps.Keys(s.Enclosures)) {
				n++
				to := services["bmc-"+name].Spec
				if s.Enclosures[name].Attach != "" || to.Ports[0].TargetPort != 10000+n ||
					to.Selector["app.kubernetes.io/name"] != "lab" {
					t.Errorf("%q: %s is beside parliament in the %s, with %+v", together, name, form, to)
				}
			}
		}
	}
}

// TestSiteWrittenOut has the site that parliament gets be the user's in all but where the nodes are.
func TestSiteWrittenOut(t *testing.T) {
	for _, body := range []string{"together: rack\n", "together: device\n"} {
		base, _ := ownFiles(t, hall, body)
		got, want := parse(t, base["config/site.yaml"]), parse(t, []byte(hall))
		for name, e := range got.Enclosures {
			e.Attach, e.BMC = "", site.BMC{}
			got.Enclosures[name] = e
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v\nwant %+v", body, got, want)
		}
	}
	base, _ := ownFiles(t, hall, "together: site\n")
	if text := string(base["config/site.yaml"]); text != written+hall {
		t.Errorf("all in one it is\n%s", text)
	}
	l, err := readOwn(t, strings.NewReplacer(`from: ["whip-{1..2}"]`, `from: &both ["whip-{1..2}"]`,
		`{from: [whip-1]}`, `{from: *both}`, `at: row-1/3`, `at: r1/9`).Replace(hall), "together: rack\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Kustomize(); err != nil {
		t.Errorf("a list that enclosures share: %v", err)
	}
}

// An enclosure in another runs in the group that this one is in, and parliament still knows that it is in it.
func TestOneInAnotherInItsGroup(t *testing.T) {
	const slots = `apiVersion: parliament/v0
kind: Site
places: {"r{1..2}": {kind: rack}}
kinds:
  big: {platform: host, releasesPerst: {host.power: "on"}}
  small: {platform: card, perst: slot.perst}
enclosures:
  "big-{1..2}": {kind: big, at: "r{1..2}/1"}
  "in-{1..2}": {kind: small, in: "big-{1..2}"}
`
	base, project := ownFiles(t, slots, "together: rack\n")
	for form, files := range map[string]map[string][]byte{"base": base, "project": project} {
		groups := nodesOf(files)
		for i, dir := range []string{"groups/r1", "groups/r2"} {
			big, in := fmt.Sprint("big-", i+1), fmt.Sprint("in-", i+1)
			if g := groups[dir]; len(g) != 2 || g[0][0] != big || g[1][0] != in {
				t.Errorf("%s of the %s has %q", dir, form, g)
			}
			if s := parse(t, files["config/site.yaml"]); s.Enclosures[in].In != big || !s.TellsPerst(in) {
				t.Errorf("%s is %+v in the %s", in, s.Enclosures[in], form)
			}
		}
	}
}

// TestNodes has what tyto is told of each node.
func TestNodes(t *testing.T) {
	groups := nodesOf(kustomize(t, "racks: 2\ntrays: 2\nmachines: 1\nethernet: true\n"))
	want := map[string][][]string{
		"groups/r1": {
			strings.Fields("r1-tray-01 10001 15001 --platform tray --bundle b1 --vm /etc/lab/vm-r1-tray-01.yaml"),
			strings.Fields("r1-tray-02 10002 15002 --platform tray --bundle b1"),
			strings.Fields("switch-r1 10003 15003 --platform switch --bundle b1")},
		"groups/r2": {
			strings.Fields("r2-tray-01 10001 15001 --platform tray --bundle b1 --vm /etc/lab/vm-r2-tray-01.yaml"),
			strings.Fields("r2-tray-02 10002 15002 --platform tray --bundle b1"),
			strings.Fields("switch-r2 10003 15003 --platform switch --bundle b1")},
		"groups/spines": {
			strings.Fields("switch-spine-1 10001 15001 --platform switch --bundle b1"),
			strings.Fields("switch-spine-2 10002 15002 --platform switch --bundle b1")},
	}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("got %q", groups)
	}
	base, _ := ownFiles(t, hall, "together: rack\n")
	if got := nodesOf(base)["groups/r1"][1]; !slices.Equal(got, strings.Fields("r1-shelf 10002 15002 --platform relay")) {
		t.Errorf("a kind without a bundle has %q", got)
	}
}

func TestTogetherWithout(t *testing.T) {
	for body, want := range map[string]string{
		"trays: 4\n": "site",
		"trays: 4\nmachines: 2\nethernet: true\n":         "site",
		"racks: 2\ntrays: 4\n":                            "rack r1 r2",
		"racks: 2\ntrays: 4\nmachines: 1\n":               "site",
		"racks: 2\ntrays: 1\nmachines: 1\nethernet: true": "rack r1 r2 spines",
		"trays: 2\ntogether: rack\n":                      "rack r1",
	} {
		l := read(t, body)
		if got := strings.Join(append([]string{l.together}, l.Groups...), " "); got != want {
			t.Errorf("%q: %s, want %s", body, got, want)
		}
	}
	elsewhere := strings.Replace(hall, "  spine: {kind: leaf,", "  spine: {attach: \"10.0.0.9:9443\", kind: leaf,", 1)
	if l, err := readOwn(t, elsewhere, ""); err != nil || l.together != "site" || len(l.Groups) != 0 {
		t.Errorf("with a node that runs elsewhere: %v", err)
	}
}

func TestTogetherRefuses(t *testing.T) {
	elsewhere := strings.Replace(hall, "  spine: {kind: leaf,", "  spine: {attach: \"10.0.0.9:9443\", kind: leaf,", 1)
	for _, c := range []struct{ site, body, says string }{
		{hall, "together: rak\n", `kind "rak"`},
		{hall, "together: r a\n", "neither site, device"},
		{elsewhere, "together: rack\n", "run elsewhere"},
		{strings.Replace(hall, "  cooler:", "  "+strings.Repeat("a", 49)+":", 1), "together: device\n", "more than 52"},
		{strings.Replace(hall, "platform: relay", `platform: "a b"`, 1), "together: rack\n", "is not letters"},
		{strings.Replace(hall, "bundle: b1", `bundle: "*"`, 1), "together: rack\n", "is not letters"},
	} {
		if _, err := readOwn(t, c.site, c.body); !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), "together: ") ||
			!strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: got %v, want %q", c.body, err, c.says)
		}
	}
	longest := strings.Replace(hall, "  cooler:", "  "+strings.Repeat("a", 48)+":", 1)
	if _, err := readOwn(t, longest, "together: device\n"); err != nil {
		t.Errorf("the longest name: %v", err)
	}
	_, err := Read(strings.NewReader(head+"racks: 2\ntrays: 1\nmachines: 1\ntogether: rack\n"), "", "", nil)
	if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), "ethernet") {
		t.Errorf("machines without switches: %v", err)
	}
}

const wiredGroups = "racks: 2\ntrays: 2\nmachines: 1\nethernet: true\n"

// TestGroupMachines has the machines of each group at the addresses that they have all in one, their frames go to the switches
// beside parliament, and the way out stay there.
func TestGroupMachines(t *testing.T) {
	files := kustomize(t, wiredGroups+"network: namespace\npowered: true\nkvm: true\n")
	holds(t, "ports of r2", files["groups/r2/ports"],
		[]string{"--tap r2-tray-01/host.cable.1=port2\n"}, []string{"r1-", "--remote"})
	holds(t, "links of r2", files["groups/r2/links"], []string{"add dev tap2 ", "add dev port2 ", "add wire2 "},
		[]string{"lab0", "up0", "tap1", "address"})
	holds(t, "rules of r2", files["groups/r2/rules.nft"],
		[]string{`iifname "wire*" drop`, `iifname "wire*" oifname "wire*" accept`, "policy drop"}, []string{`"lab0"`, "nat"})
	holds(t, "machines of r2", files["groups/r2/machines"], []string{"\nr2-tray-01 10.77.0.3 10001 20002\n"}, []string{"r1-"})
	holds(t, "env of r2", files["groups/r2/env"], []string{"\nGROUP=r2\n", "\nSWITCHES=lab-ethernet:8433\n", "\nPOWERED=yes\n",
		"\nKVM=yes\n", "\nSYSTEM=yes\n"}, []string{"UPLINK", "APART"})
	holds(t, "vm of r2", files["groups/r2/vm-r2-tray-01.yaml"], []string{"{tap: tap2}"}, nil)

	holds(t, "networks", files["config/networks.yaml"], []string{"\n      uplink: switch-spine-1/swp64=up0\n",
		"\n      remoteListen: \"ADDRESS:8433\" ",
		"\n      remote:\n      - r1-tray-01/host.cable.1\n      - r2-tray-01/host.cable.1\n"},
		[]string{"taps"})
	holds(t, "links", files["config/links"], []string{"link add lab0", "add dev up0", "address add 10.77.0.1/24 dev lab0\n"},
		[]string{"tap1", "wire1"})
	holds(t, "rules", files["config/rules.nft"], []string{" 20001 : 10.77.0.2 . 22,", " 20002 : 10.77.0.3 . 22,"}, nil)
	holds(t, "env", files["config/env"], []string{"\nUPLINK=switch-spine-1/swp64\n", "\nAPART=yes\n", "\nKVM=\n", "\nSYSTEM=\n"},
		[]string{"GROUP", "SWITCHES"})

	// Only a platform of the lab's own is known to have IPMI.
	s := parse(t, files["config/site.yaml"])
	if tray, leaf := s.Enclosures["r2-tray-01"].BMC, s.Enclosures["switch-r2"].BMC; tray.IPMI != tray.Redfish || leaf.IPMI != "" {
		t.Errorf("the BMCs are %+v and %+v", tray, leaf)
	}

	base, _ := ownFiles(t, strings.ReplaceAll(hall, "platform: host", "platform: tray"), "together: rack\n")
	if bmc := parse(t, base["config/site.yaml"]).Enclosures["r1-tray-1"].BMC; bmc.Redfish == "" || bmc.IPMI != "" {
		t.Errorf("the BMC of a user's own platform tray is %+v", bmc)
	}

	project, err := read(t, wiredGroups+"network: namespace\n").Compose()
	if err != nil {
		t.Fatal(err)
	}
	holds(t, "env in compose", project["groups/r1/env"], []string{"\nSWITCHES=lab:8433\n"}, nil)
	// What runs between the parts is not for a machine, so it is dropped before a machine is let out.
	for _, rules := range [][]byte{files["config/rules.nft"], project["config/rules.nft"]} {
		holds(t, "rules", rules, []string{
			"    udp dport 8433 drop\n    # the BMCs are in the namespace too\n    ip daddr != 10.77.0.1 accept\n",
			"    oifname \"lab0\" ct status dnat accept\n    # nor in another part of the lab\n" +
				"    iifname \"lab0\" udp dport 8433 drop\n    iifname \"lab0\" tcp dport 15001-15003 drop\n"}, nil)
	}
}

// TestGroupPods has what each Kubernetes pod may do and asks for. Only that of a machine has a device, and only one with
// something to keep has a volume.
func TestGroupPods(t *testing.T) {
	const tun, kvm = "devic.es/tun", "devic.es/kvm"
	sets := objects(t, kustomize(t, wiredGroups+"kvm: true\nkvmGroup: 992\nmemory: 1024\n")["statefulset.yaml"])
	for name, want := range map[string]string{
		"lab":        "net, 540m 320Mi, tun true kvm false [], volumes 1",
		"lab-r1":     "net disks, 840m 1392Mi, tun true kvm true [992], volumes 1",
		"lab-r2":     "net disks, 840m 1392Mi, tun true kvm true [992], volumes 1",
		"lab-spines": ", 60m 160Mi, tun false kvm false [], volumes 0",
	} {
		pod := sets[name].Spec.Template.Spec
		if len(pod.Containers) != map[bool]int{true: 2, false: 1}[name == "lab"] {
			t.Fatalf("%s has %+v", name, pod)
		}
		var first []string
		for _, c := range pod.InitContainers {
			first = append(first, c.Name)
		}
		c := pod.Containers[0].Resources
		got := fmt.Sprintf("%s, %s %s, tun %t kvm %t %v, volumes %d", strings.Join(first, " "), c.Requests["cpu"],
			c.Requests["memory"], c.Limits[tun] != "", c.Limits[kvm] != "", pod.SecurityContext.SupplementalGroups,
			len(sets[name].Spec.Volumes))
		if got != want || c.Limits["cpu"] != "" {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
		// else a mended base waits for the pod of the broken one to be ready
		if sets[name].Spec.Management != "Parallel" {
			t.Errorf("%s has its pods managed by %q", name, sets[name].Spec.Management)
		}
	}
	if len(sets) != 4 {
		t.Errorf("there are %d", len(sets))
	}
	base, project := ownFiles(t, hall, "together: rack\nroost: my-rack\n")
	for name, set := range objects(t, base["statefulset.yaml"]) {
		c := set.Spec.Template.Spec.Containers[0]
		if len(set.Spec.Template.Spec.InitContainers) != 0 || c.SecurityContext.RunAsUser != 1000 {
			t.Errorf("without machines %s has %+v", name, set)
		}
	}
	text := string(base["statefulset.yaml"])
	_, group, _ := strings.Cut(text, "metadata: {name: lab-r1}")
	holds(t, "r1's pod", []byte(group), []string{"serviceName: lab-groups", "part-of: lab}", "/data/run/up",
		"{port: redfish-1}",
		"{secret: {name: lab, items: [{key: accounts, path: accounts}, {key: node-token, path: node-token}, " +
			"{key: node-read-token, path: node-read-token}]}}"},
		[]string{"lab-tls"})
	holds(t, "kustomization.yaml", base["kustomization.yaml"], []string{
		"keys accounts, token, node-token and node-read-token, and\n",
		"- name: lab-r1-config\n  files:\n  - groups/r1/env\n  - groups/r1/nodes\n"}, nil)
	holds(t, "compose.yaml", project["compose.yaml"], []string{"\n# lab-r1:10002 r1-shelf\n", "\n# lab:10001 cooler\n",
		"\n  lab-r1:\n", `["./groups/r1:/etc/lab:ro", "../my-rack:/opt/roost:ro"]`, `tmpfs: [/tmp, "/data:mode=1777"]`,
		"[accounts, node-token, node-read-token]\n",
		"[accounts, token, tls.crt, tls.key, node-token, node-read-token]\n",
		"  node-token: {file:", "  node-read-token: {file:"},
		[]string{"data-r1", "devices"})
	holds(t, "ready", kustomize(t, "racks: 2\ntrays: 1\n")["statefulset.yaml"],
		[]string{"{port: https}", "{port: redfish-1}"}, nil)
}

func TestGroupPolicies(t *testing.T) {
	const (
		dns    = "namespace kube-system, pods k8s-app=kube-dns: UDP 53, TCP 53"
		bmcs   = "TCP 10001-10003, UDP 10001-10003"
		groups = "pods part-of=lab: "
		lab    = "pods name=lab: "
	)
	for body, want := range map[string][4][]string{
		"racks: 2\ntrays: 3\n": {
			{"all pods: TCP 7443"}, {dns, groups + "TCP 15001-15003"},
			{lab + "TCP 15001-15003", "all pods: " + bmcs}, nil},
		wiredGroups + "network: namespace\nprovisioner: dhcp.prov\n": {
			{"all pods: TCP 7443, TCP 20001-20002", "namespace prov: UDP 67", groups + "UDP 8433"},
			{dns, groups + "TCP 15001-15003", "all pods: ", "namespace prov: "},
			{lab + "TCP 15001-15003", "all pods, namespace prov: " + bmcs}, {dns, lab + "UDP 8433"}},
	} {
		all := objects(t, kustomize(t, body)["policy.yaml"])
		var got [4][]string
		for i, name := range []string{"lab", "lab-groups"} {
			for _, r := range all[name].Spec.Ingress {
				got[2*i] = append(got[2*i], peers(r.From)+": "+ports(r.Ports))
			}
			for _, r := range all[name].Spec.Egress {
				got[2*i+1] = append(got[2*i+1], peers(r.To)+": "+ports(r.Ports))
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q:\n got %q\nwant %q", body, got, want)
		}
	}
}

// TestWayOutBesideParliament has the networks that lead out of the lab, and the relay, beside parliament alone.
func TestWayOutBesideParliament(t *testing.T) {
	for body, has := range map[string]string{
		"network: hosts\naddress: 10.79.0.1/24\n":      "networks: hosts@net1",
		"network: namespace\nprovisioner: dhcp.prov\n": "- name: relay",
	} {
		files := kustomize(t, wiredGroups+body)
		first, others, _ := strings.Cut(string(files["statefulset.yaml"]), "\n---\n")
		if !strings.Contains(first, has) || strings.Contains(others, has) {
			t.Errorf("%q: %q is not beside parliament alone", body, has)
		}
		holds(t, "env of r1", files["groups/r1/env"], []string{"\nNAMED=\n"}, []string{"SERVER"})
	}
	// A Kubernetes pod has a name only by a Service that is headless. All lead to a pod that is not ready, so that one container
	// that is started again takes no BMC and no machine away.
	for name, s := range objects(t, kustomize(t, wiredGroups)["services.yaml"]) {
		if by := name == "lab-groups" || name == "lab-ethernet"; (s.Spec.ClusterIP == "None") != by || !s.Spec.Unready {
			t.Errorf("%s has %+v", name, s.Spec)
		}
	}
}

// TestScriptsInImage has the image hold each script.
func TestScriptsInImage(t *testing.T) {
	text, err := os.ReadFile("../images/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	scripts, err := os.ReadDir("../images/bin")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range scripts {
		if !bytes.Contains(text, []byte("images/bin/"+s.Name()+" ")) {
			t.Errorf("no COPY of %s", s.Name())
		}
	}
}

// TestParts has what each kind of part gets, as the table at Part says.
func TestParts(t *testing.T) {
	const alone = "together: site\n"
	for _, c := range []struct{ body, group, want string }{
		{"trays: 2\n", "", "wired disks system keeps user-data"},
		{"trays: 2\nmachines: 1\n", "", "wired disks system keeps serves learns user-data"},
		{"trays: 2\nmachines: 1\nnetwork: namespace\nprovisioner: dhcp.prov\n", "", "wired keeps learns relay user-data"},
		{"site: ../examples/small-rack/rack.yaml\n", "", "system keeps"},
		{"racks: 2\ntrays: 2\n", "", "keeps"},
		{"racks: 2\ntrays: 2\n", "r1", ""},
		{wiredGroups, "", "wired keeps serves uplink"},
		{wiredGroups, "r1", "wired disks system keeps switches user-data"},
		{wiredGroups, "spines", ""},
		{wiredGroups + "network: namespace\nprovisioner: dhcp.prov\n", "", "wired keeps relay uplink"},
		{wiredGroups + "network: namespace\nprovisioner: dhcp.prov\n", "r1", "wired keeps switches"},
		{wiredGroups + "network: hosts\naddress: 10.79.0.1/24\n", "", "wired keeps network uplink"},
		{wiredGroups + "network: hosts\naddress: 10.79.0.1/24\n", "r1", "wired disks system keeps switches user-data"},
		{wiredGroups + "kvm: true\n", "", "wired keeps serves uplink"},
		{wiredGroups + "kvm: true\n", "r1", "wired disks system keeps kvm switches user-data"},
		{wiredGroups + alone, "", "wired disks system keeps serves learns uplink user-data"},
	} {
		l := read(t, c.body)
		p := l.newPart(l.shared(names{Name: "lab"}), c.group)
		var got []string
		for _, one := range []struct {
			is   bool
			word string
		}{{p.Wired, "wired"}, {p.Disks, "disks"}, {p.System, "system"}, {p.Keeps, "keeps"}, {p.Serves, "serves"},
			{p.Learns, "learns"}, {p.KVM, "kvm"}, {p.Network != "", "network"}, {p.Relay != "", "relay"},
			{p.Uplink != "", "uplink"},
			{p.Switches != "", "switches"}, {slices.Contains(p.Secrets, "user-data"), "user-data"}} {
			if one.is {
				got = append(got, one.word)
			}
		}
		if text := strings.Join(got, " "); text != c.want {
			t.Errorf("%q, group %q: got %s, want %s", c.body, c.group, text, c.want)
		}
	}
}
