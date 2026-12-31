// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/parliament/network"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

const fatTree = "fat-tree"

func makeCommand() *cobra.Command {
	var n network.New
	var roost, from, blocking string
	cmd := &cobra.Command{Use: "make NAME", Short: "Make the file of a site from a few parameters",
		Long: `Write the site file of racks with trays, their power, and the switches and every cable of a network that joins
them. The network is made too, with the fewest switches that carry what is asked, or it is one that "flightpath make" wrote.

The file goes to sites/NAME.yaml of a roost, or to stdout without one. In a roost it leaves to the platforms what they say of
themselves, as how wide a port is, and without one it says that itself. It is for people to read and to change, and has all of its
network itself: what is changed in the file of the network later is not taken up. A file that is there is never written over.
stderr has what the network is worth.

A tray in a roost has a rail for each of its GPUs, which are the components of kind "gpu" in the hardware.yaml of its platform, or
for each adapter that its --tray-ports are enough for, if that is fewer. stderr says so. --rails and --adapters override it, and
a dragonfly has no rails.`,
		Args: cobra.ExactArgs(1)}
	fl := cmd.Flags()
	fl.StringVar(&roost, "roost", "", "the roost to write to, which has the platforms and --network")
	fl.IntVar(&n.Racks, "racks", 1, "how many racks")
	fl.IntVar(&n.Trays, "trays", 0, "how many trays in each rack (default 4, or as many as --network has hosts for)")
	fl.StringVar(&n.Tray, "tray", "", "the platform of a tray, and its bundle as PLATFORM/BUNDLE (required)")
	fl.StringVar(&n.Switch, "switch", "", "the platform of a switch in the same way (required)")
	fl.StringVar(&n.Shelf, "shelf", "",
		"the platform of a power shelf in the same way: two of them feed the busbar of a rack (default a feed for each rack)")
	fl.StringVar(&n.TrayPorts, "tray-ports", "",
		`the ports of a tray that are of the network, in their order (default "card{1..N}")`)
	fl.StringVar(&n.SwitchPorts, "switch-ports", "p{1..64}", "the ports of a switch, in their order. They give the radix")
	fl.StringVar(&from, "network", "", "a network of the roost, by its name in networks/, instead of one by the options below")
	fl.IntVar(&n.Ask.Rails, "rails", 0,
		"the adapters of a tray, each on a rail of its own (default in a fat-tree one for each GPU of the tray in --roost)")
	fl.IntVar(&n.Ask.Adapters, "adapters", 0,
		"the adapters of a tray, where they have no rails (default 1, where the GPUs do not give --rails)")
	fl.StringVar(&n.Ask.Shape, "shape", fatTree, "fat-tree, dragonfly, or dragonfly+ with leaves and spines in its groups")
	fl.StringVar(&blocking, "blocking", "", "the blocking factor at most, as 2:1 (default 1:1, or a balanced dragonfly)")
	fl.IntVar(&n.Ask.Planes, "planes", 1, "how many planes, each with switches of its own and a port of every adapter")
	fl.IntVar(&n.Ask.OnLeaf, "rails-on-leaf", 1, "how many rails share a leaf")
	fl.IntVar(&n.Ask.Group, "group", 0, "how many trays share leaves at most (default what needs the fewest switches)")
	fl.StringVar(&n.Technology, "technology", "NDR", "what a lane is of, as in a site file")
	fl.IntVar(&n.Lanes, "lanes", 0,
		"the lanes of each cable (default those of the ports in --roost, or without it 1 for Ethernet and 4 for others)")
	for _, name := range []string{"tray", "switch"} {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	for _, name := range []string{"rails", "adapters", "shape", "blocking", "planes", "rails-on-leaf", "group",
		"technology", "lanes"} {
		cmd.MarkFlagsMutuallyExclusive("network", name)
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		name := args[0]
		if !site.IsName(name) {
			return exitcode.Usagef("a name is of lower-case letters, digits and inner hyphens")
		}
		if roost != "" {
			if err := platforms.Check(roost); err != nil {
				return exitcode.Usage.Of(err)
			}
			n.Platforms = platformsOf(roost)
		}
		var ok bool
		if n.Ask.Blocking, ok = network.ReadRatio(blocking); !ok && blocking != "" {
			return exitcode.Usagef("--blocking is a ratio as 2:1")
		}
		ports, err := site.Expand(n.SwitchPorts, network.MaxRadix)
		if err != nil {
			return exitcode.Usagef("--switch-ports: %w", err)
		}
		n.Ask.Radix, n.Name = len(ports), "compute"
		if n.TrayPorts == "" {
			n.TrayPorts = fmt.Sprintf("card{1..%d}", network.MaxPorts)
		}
		n.Comment = fmt.Sprintf("Made by parliament make %s.", name)
		if from != "" {
			if roost == "" || !site.IsName(from) {
				return exitcode.Usagef("--network is a name in networks/ of a --roost")
			}
			f, err := os.Open(filepath.Join(roost, "networks", from+".yaml"))
			if err != nil {
				return exitcode.Usage.Of(err)
			}
			defer f.Close()
			n.From, n.Name = f, from
			n.Comment += fmt.Sprintf(" Its network is a copy of networks/%s.yaml.", from)
		} else if n.Trays == 0 && !fl.Changed("trays") {
			n.Trays = 4
		}
		// A dragonfly has no rails, and a file of a network says its own.
		if roost != "" && from == "" && n.Ask.Shape == fatTree && !fl.Changed("rails") && !fl.Changed("adapters") {
			if err := railsOfGPUs(cmd.ErrOrStderr(), roost, &n); err != nil {
				return exitcode.Usage.Of(err)
			}
		}
		text, err := network.Make(n)
		if err != nil && from != "" {
			err = yamlfile.At(filepath.Join(roost, "networks", from+".yaml"), err)
		}
		if errors.Is(err, network.ErrAsk) {
			return exitcode.Usagef("%w (hosts are --racks by --trays, and the radix is how many --switch-ports there are)", err)
		} else if err != nil {
			return exitcode.Usage.Of(err)
		}
		s, err := site.ReadWith(bytes.NewReader(text), n.Platforms)
		if err != nil {
			return err
		}
		r, err := network.Of(s, nil)
		if err != nil {
			return err
		}
		if roost == "" {
			_, err = cmd.OutOrStdout().Write(text)
		} else {
			err = writeNew(roost, "sites", name+".yaml", text)
		}
		if err != nil {
			return err
		}
		return r.Write(cmd.ErrOrStderr())
	}
	return cmd
}

// railsOfGPUs asks for a rail for each GPU of a tray, as servers pair a GPU with a network card, and says so. Where the platform
// has none of the ports it asks for them all the same: the site is then refused with the names of the ports that there are.
func railsOfGPUs(stderr io.Writer, roost string, n *network.New) error {
	ports, err := n.TrayPortNames()
	if err != nil {
		return err
	}
	platform, _, _ := strings.Cut(n.Tray, "/")
	gpus, has := platforms.GPUs(roost, platform, ports)
	if gpus == 0 {
		if has == 0 { // the site is refused, for the platform or its ports
			return nil
		}
		_, err := fmt.Fprintf(stderr, "rails: none, as the platform %s has no part of the kind gpu\n", platform)
		return err
	}
	planes := max(n.Ask.Planes, 1)
	rails, why := gpus, "one for each GPU of the platform "+platform
	if fit := has / planes; fit > 0 && fit < gpus {
		rails = fit
		why = fmt.Sprintf("and not one for each of the %d GPUs of the platform %s: ports of the network %d, planes %d", gpus,
			platform, has, planes)
	}
	if rails > network.MaxRails {
		return fmt.Errorf("the platform %s has %d GPUs, and a tray has at most %d rails: give them by --rails", platform, gpus,
			network.MaxRails)
	}
	said := fmt.Sprint(rails)
	if rails > 1 {
		n.Ask.Rails = rails
	} else if said = "none"; gpus == 1 {
		why = fmt.Sprintf("as the platform %s has 1 GPU, and one adapter makes none", platform)
	}
	_, err = fmt.Fprintf(stderr, "rails: %s, %s\n", said, why)
	return err
}

// writeNew writes a file of a roost that is not there yet.
func writeNew(roost, kind, name string, text []byte) error {
	r, err := os.OpenRoot(roost)
	if err != nil {
		return exitcode.Usage.Of(err)
	}
	defer r.Close()
	if err := r.Mkdir(kind, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return exitcode.Usage.Of(err)
	}
	f, err := r.OpenFile(kind+"/"+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return exitcode.Refused.Of(err)
	} else if err != nil {
		return exitcode.Usage.Of(err)
	}
	_, err = io.Copy(f, strings.NewReader(string(text)))
	if err = errors.Join(err, f.Close()); err != nil {
		_ = r.Remove(kind + "/" + name) // or a part of it would pass for a site, and stand in the way of the whole
	}
	return err
}
