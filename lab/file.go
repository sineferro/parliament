// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/libhootl/files/yamlfile"
	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/internal/plain"
	"github.com/sineferro/parliament/site"
)

// ErrForm is a lab file that is not as one is written. The error says where, too.
var ErrForm = errors.New("not as a lab file is written")

// Those of slots are tyto's, and TestALabsSlotsAtTyto holds them to a real one.
const (
	maxBytes   = 1 << 20
	maxSlots   = 8                 // of a machine, by tyto
	maxSockets = 107 - 1 - longest // what a unix socket's name has room for on Linux, beside a slash and a machine's name
	maxVirtual = 127               // functions of a slot, by tyto
	maxOfAll   = 128               // functions of all slots of a machine, the physical ones too, where any is virtual
)

// file is a lab file as it is written, with the defaults of the keys that it leaves out. docs/guides/lab.md has what each is for.
type file struct {
	APIVersion  string           `yaml:"apiVersion"`
	Kind        string           `yaml:"kind"`
	Name        string           `yaml:"name"`
	Racks       int              `yaml:"racks"`
	Trays       int              `yaml:"trays"`    // of each rack
	Machines    int              `yaml:"machines"` // of each rack
	Memory      int              `yaml:"memory"`
	Disk        int              `yaml:"disk"`
	Card        string           `yaml:"card"`
	Slots       map[int]fileSlot `yaml:"slots"`
	KVM         bool             `yaml:"kvm"`
	KVMGroup    int              `yaml:"kvmGroup"`
	Powered     bool             `yaml:"powered"`
	Network     string           `yaml:"network"`
	Address     string           `yaml:"address"`
	Internet    bool             `yaml:"internet"`
	DHCP        *bool            `yaml:"dhcp"`
	Ethernet    bool             `yaml:"ethernet"`
	Provisioner string           `yaml:"provisioner"`
	Site        string           `yaml:"site"`
	Roost       string           `yaml:"roost"`
	Networks    string           `yaml:"networks"`
	Uplink      string           `yaml:"uplink"`
	Together    string           `yaml:"together"`
	Ports       []uint16         `yaml:"ports"`
	Images      fileImages       `yaml:"images"`
}

// fileSlot is a slot in tyto's words. The paths are of a directory, as each machine has sockets of its own there.
type fileSlot struct {
	Dir       string         `yaml:"vfio-user"`
	Functions *fileFunctions `yaml:"functions"`
	Part      string         `yaml:"part"`
	Control   bool           `yaml:"control"` // whether a control socket is beside the device's
}

type fileFunctions struct {
	Count int `yaml:"count"`
}

type fileImages struct {
	Registry string `yaml:"registry"`
	Tag      string `yaml:"tag"`
}

// The words of `network` that name no network.
const (
	noNetwork = "none"
	namespace = "namespace"
)

// named is whether the machines are on a network that the user names.
func (f *file) named() bool { return f.Network != noNetwork && f.Network != namespace }

// handsOut is whether the machines ask the lab for their addresses. On a named network they could hear another server too.
func (f *file) handsOut() bool {
	return f.Provisioner == "" && !f.named() && (f.DHCP == nil || *f.DHCP)
}

var (
	// socketsForm leaves out %, for which tyto puts a node's number.
	socketsForm  = regexp.MustCompile(`^(/[a-zA-Z0-9_][a-zA-Z0-9._-]*)+$`)
	labelForm    = regexp.MustCompile(`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`)
	registryForm = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)*$`)
	tagForm      = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)
)

func broken(where, format string, args ...any) error {
	return fmt.Errorf("%s: %w: %s", where, ErrForm, fmt.Sprintf(format, args...))
}

// releaseForm is the version of a release's program, or of a rehearsal's: the tag, and what the commit adds to it.
var releaseForm = regexp.MustCompile(`^(v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?)(-[0-9a-f]{7})?$`)

func readFile(r io.Reader, version string) (*file, error) {
	tag := "dev" // which no release has, so that images nobody built are missing and not those of another version
	if release := releaseForm.FindStringSubmatch(version); release != nil {
		tag = release[1]
	}
	f := &file{Name: "lab", Racks: 1, Memory: 2048, Disk: 8192, Network: noNetwork, Ports: []uint16{22},
		Images: fileImages{Registry: "ghcr.io/sineferro", Tag: tag}}
	var text bytes.Buffer
	head := yamlfile.Head{Version: "parliament/v0", Kind: "Lab"}
	if err := yamlfile.Read(io.TeeReader(r, &text), maxBytes, head, ErrForm, f); err != nil {
		return nil, err
	}
	if f.Site != "" {
		var given map[string]yaml.Node // as racks: 1 is what is there without it too
		if err := yaml.Unmarshal(text.Bytes(), &given); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrForm, err)
		}
		for _, key := range []string{"racks", "trays", "machines"} {
			if _, there := given[key]; there {
				return nil, broken(key, "the enclosures are those of site, so there is one of the two")
			}
		}
	}
	return f, f.check()
}

func (f *file) check() error {
	between := func(where string, n, least, most int) error {
		if n < least || n > most {
			return broken(where, "%d is not within %d to %d", n, least, most)
		}
		return nil
	}
	least := 1
	if f.Site != "" {
		least = 0
	}
	for _, wrong := range []error{
		between("racks", f.Racks, 1, site.MaxEnclosures),
		between("trays", f.Trays, least, site.MaxEnclosures/max(1, f.Racks)),
		between("machines", f.Machines, 0, min(f.Trays, maxMachines/max(1, f.Racks))),
		between("memory", f.Memory, 128, 1<<20),
		between("disk", f.Disk, 4096, 1<<24),
		between("ports", len(f.Ports), 0, maxPorts),
		between("kvmGroup", f.KVMGroup, 0, 1<<31-1),
	} {
		if wrong != nil {
			return wrong
		}
	}
	for i, p := range f.Ports {
		if p == 0 || slices.Contains(f.Ports[:i], p) {
			return broken(fmt.Sprintf("ports[%d]", i), "%d is no port, or there twice", p)
		}
	}
	var taken, parts []string // the directories and the parts of the slots before
	functions := len(f.Slots)
	for _, n := range slices.Sorted(maps.Keys(f.Slots)) {
		slot := f.Slots[n]
		where, dir, most := fmt.Sprintf("slots[%d]", n), slot.Dir, maxSockets
		if v := slot.Functions; v != nil {
			if err := between(where+".functions.count", v.Count, 1, maxVirtual); err != nil {
				return err
			}
			functions += v.Count
			most -= len(".vf127")
		}
		if slot.Control {
			most = maxSockets - len(".control") // the longest of all
		}
		switch {
		case n < 1 || n > maxSlots:
			return broken("slots", "%d is not within 1 to %d", n, maxSlots)
		case !socketsForm.MatchString(dir) || len(dir) > most:
			return broken(where, "%q is not the whole path of a directory, at most %d long", dir, most)
		case slices.Contains(taken, dir):
			return broken(where, "%q has the devices of another slot", dir)
		case slot.Part != "" && !statekey.IsName(slot.Part):
			return broken(where+".part", "%q is no name of a component", slot.Part)
		case slot.Part != "" && slices.Contains(parts, slot.Part):
			return broken(where+".part", "%q is the part of another slot", slot.Part)
		case slot.Control && slot.Part == "":
			return broken(where+".control", "it is for a slot with a part, whose serial number and addresses the device gets")
		}
		taken, parts = append(taken, dir), append(parts, slot.Part)
	}
	if functions > maxOfAll {
		return broken("slots", "a machine has %d functions with the physical ones, and at most %d", functions, maxOfAll)
	}
	switch {
	case !labelForm.MatchString(f.Name):
		return broken("name", "%q is not a letter and then up to 39 lower-case letters, digits and inner hyphens", f.Name)
	case strings.HasPrefix(f.Name, "bmc-") || strings.HasPrefix(f.Name, "host-"):
		return broken("name", "%q begins as the Services of the BMCs and the machines do", f.Name)
	case !labelForm.MatchString(f.Network):
		return broken("network", "%q is neither none, namespace nor the name of a network", f.Network)
	case !registryForm.MatchString(f.Images.Registry):
		return broken("images.registry", "%q is not the beginning of an image's name", f.Images.Registry)
	case !tagForm.MatchString(f.Images.Tag):
		return broken("images.tag", "%q is not a tag", f.Images.Tag)
	case f.Card != "" && f.Card != "virtio" && f.Card != "e1000e":
		return broken("card", "%q is neither virtio nor e1000e", f.Card)
	case f.KVMGroup != 0 && !f.KVM:
		return broken("kvmGroup", "it is for kvm: true")
	case f.Internet && f.Network != namespace:
		return broken("internet", "it is for network: namespace")
	case f.Roost != "" && f.Site == "":
		return broken("roost", "it is for site")
	case f.Roost != "" && !labelForm.MatchString(f.Roost):
		return broken("roost", "%q is not the name of a claim, nor of a directory beside this file", f.Roost)
	case f.Together != "" && !site.IsName(f.Together):
		return broken("together", "%q is neither site, device nor the kind of a place", f.Together)
	case (f.Uplink != "") != (f.Ethernet && f.Site != ""):
		return broken("uplink", "ethernet with a site of your own needs it, as leaf-1/swp64, and nothing else takes it")
	case f.Uplink != "" && !plain.IsWord(f.Uplink):
		return broken("uplink", "%q is not "+plain.NotWord, f.Uplink)
	case f.Ethernet && f.Racks > maxCables:
		return broken("racks", "%d are more than the %d that a spine has ports for", f.Racks, maxCables)
	case f.Ethernet && f.Trays > maxCables-spines:
		return broken("trays", "%d are more than the %d that the switch of a rack has ports for", f.Trays, maxCables-spines)
	case f.named() && f.Address == "":
		return broken("address", "a named network needs the lab's address on it, as 10.79.0.10/24")
	case f.DHCP != nil && *f.DHCP && !f.handsOut():
		return broken("dhcp", "the lab hands out no address beside a provisioner, nor on a named network")
	case f.Provisioner == "" || f.named() && f.Provisioner == "network":
		return nil
	case f.named():
		return broken("provisioner", "on a named network it is there itself: network")
	case f.Network != namespace:
		return broken("provisioner", "it is for network: namespace, or a named one")
	}
	service, namespace, _ := strings.Cut(f.Provisioner, ".")
	if !labelForm.MatchString(service) || !labelForm.MatchString(namespace) {
		return broken("provisioner", "%q is not the SERVICE.NAMESPACE of its DHCP", f.Provisioner)
	}
	return nil
}
