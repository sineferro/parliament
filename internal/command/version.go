// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/sineferro/roost/clock"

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

// compareRoosts tells, at a level, where a tyto reads a roost by another release's rules than those that it was held to here.
func compareRoosts(ctx context.Context, log *slog.Logger, level slog.Level, tyto string) error {
	its, err := fleet.RoostOf(ctx, clock.Real(), tyto)
	if err != nil {
		return err
	}
	if own := platforms.Version(); own != "" && own != its {
		log.Log(ctx, level,
			"the nodes may refuse or pass over what the roost has, as their tyto has another release of roost",
			"tytoRoost", its, "parliamentRoost", own)
	}
	return nil
}
