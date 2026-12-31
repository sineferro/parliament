// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"fmt"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"
)

func checkCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "check SITE", Short: "Read a site file and print the size of the site",
		Long: `Read a site file and print the size of the site. With --roost its kinds are held to the
platforms that they name, as serve and run do before they start a node: every feed, port, width and machine key that a platform
cannot have is an error. With --tyto it warns on stderr where that program reads another format of a roost, and mentions another
release of roost. With --networks the file for the networks of serve and run is held to the site too. The files that vm names are
not looked for, as they may be on another computer.`,
		Args: cobra.ExactArgs(1)}
	roost := roostFlag(cmd)
	networks := cmd.Flags().String("networks", "", "the file of the networks to run inside, as serve takes it")
	var insecure bool
	insecureFiles(cmd, &insecure)
	tyto := cmd.Flags().String("tyto", "", "the tyto program that is to serve from --roost (default none)")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if *tyto != "" && *roost == "" {
			return exitcode.Usagef("--tyto is for --roost")
		}
		s, err := readSite(args[0], *roost)
		if err != nil {
			return err
		}
		if *tyto != "" {
			log := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil))
			if _, err := compareRoosts(cmd.Context(), log, *tyto); err != nil {
				return exitcode.Usagef("--tyto: %w", err)
			}
		}
		if *networks != "" {
			if _, err := readNetworks(*networks, args[0], s, insecure); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%d enclosures, %d links\n", len(s.Enclosures), len(s.Links))
		return err
	}
	return cmd
}
