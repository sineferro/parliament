// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/platforms"
)

// tellRoost has a program say after its versions by which roost it reads one, in the words of tyto's --version.
func tellRoost(root *cobra.Command) {
	for _, c := range []*cobra.Command{root, command(root, "version")} {
		prints := c.RunE
		c.RunE = func(c *cobra.Command, args []string) error {
			if err := prints(c, args); err != nil || c == root && !c.Flags().Changed("version") {
				return err
			}
			_, err := fmt.Fprintf(c.OutOrStdout(), "roost %s\nformat %s\n",
				cmp.Or(platforms.Version(), "unknown"), platforms.Format)
			return err
		}
	}
}

func command(root *cobra.Command, name string) *cobra.Command {
	for _, c := range root.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}

// compareRoosts warns where a tyto reads another format of a roost than the one that it was held to here, and mentions another
// release of the same, by which a key may be new to one of the two. It gives the version of the tyto.
func compareRoosts(ctx context.Context, log *slog.Logger, tyto string) (version string, err error) {
	its, err := fleet.RoostOf(ctx, clock.Real(), tyto)
	if err != nil {
		return "", err
	}
	own := cmp.Or(platforms.Version(), "unknown")
	if its.Format != platforms.Format {
		log.Warn("the nodes will not read the roost, as their tyto is for another format of it",
			"tytoFormat", its.Format, "parliamentFormat", platforms.Format)
	} else if its.Version != own && its.Version != "unknown" && own != "unknown" {
		log.Info("the nodes read the roost by another release of roost", "tytoRoost", its.Version, "parliamentRoost", own)
	}
	return its.Tyto, nil
}
