// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"errors"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/network"
	"github.com/sineferro/parliament/site"
)

var errRoutes = errors.New("the routes have a fault or can deadlock, are not as asked, or it cannot be told")

func routesCommand() *cobra.Command {
	var asJSON bool
	var siteFile, ranks string
	cmd := &cobra.Command{Use: "routes DIR", Short: "Report what the routes of a running InfiniBand fabric make of its cables",
		Long: `Print which cables hold up the patterns of MPI by the forwarding tables that OpenSM has set, and whether they can
deadlock. It runs nothing, and reads these files of DIR, of which the last three may be missing:

  ` + network.TopologyFile + `  what ibnetdiscover prints
  ` + network.TablesFile + `   as OpenSM writes it, or what ibroute prints for each switch
  ` + network.LanesFile + `  as OpenSM writes it, if it sets SL2VL tables
  ` + network.PathsFile + `        what "saquery PR" prints, needed if there are SL2VL tables
  ` + network.ManagerFile + `         the line routing_engine of OpenSM's options, and its log

The exit code is 1 if a pair has no way, if the routes can deadlock or that cannot be told, or if the routing engine that was
asked for first did not run or that cannot be told.`,
		Args: cobra.ExactArgs(1)}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON, with every figure exact")
	cmd.Flags().StringVar(&siteFile, "site", "", "the site file, for its names, its rails and the cables that are missing")
	cmd.Flags().StringVar(&ranks, "ranks", "",
		"a file with a host or an adapter port on each line, by the names of the report (default all, host by host)")
	roost := roostFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if *roost != "" && siteFile == "" {
			return exitcode.Usagef("--roost is for --site")
		}
		dir, err := os.OpenRoot(args[0]) // so that all files are of one directory, though a link to it may move
		if err != nil {
			return exitcode.Usage.Of(err)
		}
		defer dir.Close()
		var s *site.Site
		if siteFile != "" {
			if s, err = readSite(siteFile, *roost); err != nil {
				return err
			}
		}
		var order io.Reader
		if ranks != "" {
			f, err := os.Open(ranks)
			if err != nil {
				return exitcode.Usage.Of(err)
			}
			defer f.Close()
			order = f
		}
		r, err := network.OfRoutes(dir.FS(), s, order)
		if err != nil {
			return exitcode.Usage.Of(err)
		}
		if asJSON {
			err = writeJSON(cmd.OutOrStdout(), r)
		} else {
			err = r.Write(cmd.OutOrStdout())
		}
		if err == nil && !r.Met() {
			return exitcode.Findings.Of(errRoutes)
		}
		return err
	}
	return cmd
}
