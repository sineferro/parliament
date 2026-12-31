// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/libhootl/cli/exitcode"
)

// unitRoost makes a roost with the platform "unit", which has so many parts of a kind and the ports nic1 and on. Its network
// "net" is for four trays with an adapter each.
func unitRoost(t *testing.T, kind string, parts, nics int) string {
	t.Helper()
	roost := t.TempDir()
	unit := filepath.Join(roost, "platforms", "unit")
	if err := errors.Join(os.CopyFS(roost, os.DirFS("examples/rack/roost")),
		os.CopyFS(unit, os.DirFS("examples/rack/roost/platforms/tray"))); err != nil {
		t.Fatal(err)
	}
	components, links := "  chassis: {kind: chassis}\n", ""
	for i := range parts {
		components += fmt.Sprintf("  part%d: {kind: %s}\n", i, kind)
	}
	for i := range nics {
		components += fmt.Sprintf("  nic%d: {kind: port}\n", i+1)
		links += fmt.Sprintf("  nic%d: {width: 4}\n", i+1)
	}
	if links == "" {
		links = "  {}\n"
	}
	text, err := os.ReadFile(filepath.Join(unit, "hardware.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	before, rest, _ := strings.Cut(string(text), "components:\n")
	_, after, ok := strings.Cut(rest, "power:\n")
	if !ok {
		t.Fatal("the example is laid out in another way")
	}
	hardware := before + "components:\n" + components + "links:\n" + links + "power:\n" + after
	d, err := cabling.Make(cabling.Ask{Name: "net", Hosts: 4, Radix: 6})
	if err != nil {
		t.Fatal(err)
	}
	d.Technology, d.Lanes = "NDR", 4
	var net bytes.Buffer
	if err := errors.Join(d.Write(&net, "Made."), os.Mkdir(filepath.Join(roost, "networks"), 0o700),
		os.WriteFile(filepath.Join(roost, "networks", "net.yaml"), net.Bytes(), 0o600),
		os.WriteFile(filepath.Join(unit, "hardware.yaml"), []byte(hardware), 0o600)); err != nil {
		t.Fatal(err)
	}
	return roost
}

// makeUnits makes a site of four trays of the platform "unit", and gives its file with what stderr has.
func makeUnits(t *testing.T, roost, flags string) (code exitcode.Code, text, stderr string) {
	t.Helper()
	var out, errs bytes.Buffer
	line := "make it --tray unit --switch ibswitch --switch-ports p{1..6} --roost " + roost + " " + flags
	code = Run(t.Context(), strings.Fields(line), &out, &errs)
	made, err := os.ReadFile(filepath.Join(roost, "sites", "it.yaml"))
	if code == 0 && err != nil {
		t.Fatal(err)
	}
	return code, string(made), errs.String()
}

// Each site is that of a roost without GPUs whose flags say the same.
func TestRailsOfGPUs(t *testing.T) {
	const nics = " --tray-ports nic{1..64}"
	const without = "rails: none, as the platform unit has no part of the kind gpu\n"
	for _, c := range []struct {
		name        string
		kind        string
		parts, nics int
		flags, like string
		says        string // of where the rails are from, "" for nothing
	}{
		{"more ports than GPUs", "gpu", 4, 6, nics, "--rails 4", "rails: 4, one for each GPU of the platform unit\n"},
		{"the most rails", "gpu", 64, 64, nics + " --switch unit --switch-ports nic{1..64}",
			"--rails 64", "rails: 64, one for each GPU of the platform unit\n"},
		{"fewer ports in the platform", "gpu", 4, 2, nics, "--rails 2",
			"rails: 2, and not one for each of the 4 GPUs of the platform unit: ports of the network 2, planes 1\n"},
		{"fewer ports in --tray-ports", "gpu", 4, 6, " --tray-ports nic{1..3}", "--rails 3",
			"rails: 3, and not one for each of the 4 GPUs of the platform unit: ports of the network 3, planes 1\n"},
		{"ports in two planes", "gpu", 4, 7, nics + " --planes 2", "--rails 3",
			"rails: 3, and not one for each of the 4 GPUs of the platform unit: ports of the network 7, planes 2\n"},
		{"cards of a computer", "gpu", 4, 0, " --tray-ports host.cable.{1..2}", "--rails 2",
			"rails: 2, and not one for each of the 4 GPUs of the platform unit: ports of the network 2, planes 1\n"},
		{"more GPUs than rails, and few ports", "gpu", 65, 2, nics, "--rails 2",
			"rails: 2, and not one for each of the 65 GPUs of the platform unit: ports of the network 2, planes 1\n"},
		{"one GPU", "gpu", 1, 2, nics, "", "rails: none, as the platform unit has 1 GPU, and one adapter makes none\n"},
		{"one port", "gpu", 4, 1, " --tray-ports nic1", "",
			"rails: none, and not one for each of the 4 GPUs of the platform unit: ports of the network 1, planes 1\n"},
		{"no GPU", "accelerator", 4, 4, nics, "", without},
		{"--rails", "gpu", 4, 4, nics + " --rails 2", "", ""},
		{"--adapters", "gpu", 4, 4, nics + " --adapters 1", "", ""},
		{"a dragonfly", "gpu", 4, 4, nics + " --shape dragonfly", "", ""},
		{"a network that is there", "gpu", 4, 4, nics + " --network net", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, got, stderr := makeUnits(t, unitRoost(t, c.kind, c.parts, c.nics), c.flags)
			other, want, others := makeUnits(t, unitRoost(t, "fan", 1, c.nics), c.flags+" "+c.like)
			others = strings.TrimPrefix(others, without)
			if code != 0 || other != 0 || got != want {
				t.Errorf("exit %d and %d, the site is\n%s\nand by its flags\n%s\n%s%s", code, other, got, want, stderr, others)
			}
			if stderr != c.says+others {
				t.Errorf("stderr has\n%s\nwant\n%s%s", stderr, c.says, others)
			}
		})
	}
}

func TestRailsOfGPUsRefused(t *testing.T) {
	for _, c := range []struct {
		name        string
		parts, nics int
		flags, says string
	}{
		{"more than a site may have", 65, 65, "--tray-ports nic{1..65}",
			"the platform unit has 65 GPUs, and a tray has at most 64 rails: give them by --rails"},
		{"ports of other names", 2, 2, "", "card1, card2: no component with a link, and it has nic1, nic2"},
		{"no range", 2, 2, "--tray-ports nic{1", `a tray's ports: "nic{1" does not hold one range`},
	} {
		if code, made, stderr := makeUnits(t, unitRoost(t, "gpu", c.parts, c.nics), c.flags); code != exitcode.Usage ||
			made != "" || !strings.Contains(stderr, c.says) {
			t.Errorf("%s: exit %d, %q, %s", c.name, code, made, stderr)
		}
	}
}

// Without --roost the platforms of a roost that is the working directory are not looked at.
func TestNoRailsWithoutARoost(t *testing.T) {
	t.Chdir(unitRoost(t, "gpu", 4, 4))
	var out, stderr bytes.Buffer
	line := "make it --tray unit --tray-ports nic{1..4} --switch ibswitch --switch-ports p{1..6}"
	code := Run(t.Context(), strings.Fields(line), &out, &stderr)
	if code != 0 || !strings.Contains(out.String(), `{"nic1": 4}`) || strings.Contains(out.String()+stderr.String(), "rails: ") {
		t.Errorf("exit %d\n%s%s", code, &out, &stderr)
	}
}
