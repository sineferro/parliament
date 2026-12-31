// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/network"
)

var errNetworks = errors.New("a network is not as intended, or it cannot be told, and nobody has accepted that: " +
	"--accepted-by, or deviationAcceptedBy in the site file, says who does")

func reportCommand() *cobra.Command {
	var asJSON bool
	var status, accepted string
	cmd := &cobra.Command{Use: "report SITE", Short: "Report what each network of a site is worth, and what is cabled wrong",
		Long: `Print for each network that a site file names its radix, blocking factor, worst-case throughput and the rest,
whether it is rail-optimized, and which cables do not fit. It runs nothing.

What the file says that a network is meant to be is an ideal, and the report says how far off the network is, and by which
cables or switches. The exit code is 1 if that is further than the tolerance that the file states, or if it cannot be told. It is
0 whatever the network is like if somebody has accepted that, by deviationAcceptedBy in the file or by --accepted-by.`,
		Args: cobra.ExactArgs(1)}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON, with every figure exact")
	cmd.Flags().StringVar(&status, "status", "",
		"a file, as /dev/stdin, of what the running site answers to GET /v0/status: report the networks as they are now")
	cmd.Flags().StringVar(&accepted, "accepted-by", "",
		"who has decided what the networks are like, or why, in any words: show how far off they are, and exit with 0")
	roost := roostFlag(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		s, err := readSite(args[0], *roost)
		if err != nil {
			return err
		}
		for name, n := range s.Networks {
			n.AcceptedBy = cmp.Or(accepted, n.AcceptedBy)
			s.Networks[name] = n
		}
		var links []facts.LinkState
		if status != "" {
			if links, err = readStatus(status); err != nil {
				return err
			}
		}
		r, err := network.Of(s, links)
		if err != nil {
			return exitcode.Usage.Of(err)
		}
		switch {
		case asJSON:
			err = writeJSON(cmd.OutOrStdout(), r)
		case len(r.Networks) == 0:
			_, err = fmt.Fprintln(cmd.OutOrStdout(), "the site file names no networks")
		default:
			err = r.Write(cmd.OutOrStdout())
		}
		if err == nil && !r.Met() {
			return exitcode.Findings.Of(errNetworks)
		}
		return err
	}
	return cmd
}

// readStatus has the links of a status. They are there also where a site has none.
func readStatus(file string) ([]facts.LinkState, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, exitcode.Usage.Of(err)
	}
	defer f.Close()
	var status struct {
		Facts struct {
			Links []facts.LinkState `json:"links"`
		} `json:"facts"`
	}
	if err := json.NewDecoder(f).Decode(&status); err != nil || status.Facts.Links == nil {
		return nil, exitcode.Usagef("%s is no status of a site", file)
	}
	return status.Facts.Links, nil
}
