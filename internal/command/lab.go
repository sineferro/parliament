// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/lab"
)

func labCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "lab", Short: "Write what runs a site with virtual machines in Kubernetes or by compose"}
	add := func(use, short string, files func(*lab.Lab) (map[string][]byte, error)) {
		var out string
		var roost *string
		c := &cobra.Command{Use: use + " FILE", Short: short, Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				f, err := os.Open(args[0])
				if err != nil {
					return exitcode.Usage.Of(err)
				}
				defer f.Close()
				l, err := lab.Read(f, filepath.Dir(args[0]), program.Version(), platformsOf(*roost))
				if err != nil {
					return wrongSite(yamlfile.At(args[0], err), *roost)
				}
				if n := l.Networks; n != nil {
					if err := fabrics.CheckForLab(n.Text, n.SiteFile, n.Site); err != nil {
						return exitcode.Usage.Of(yamlfile.At(n.File, err))
					}
				}
				written, err := files(l)
				if err != nil {
					return exitcode.Usage.Of(yamlfile.At(args[0], err))
				}
				if err := lab.Write(out, written); errors.Is(err, lab.ErrForeign) {
					return exitcode.Refused.Of(err)
				} else if err != nil {
					return exitcode.Usage.Of(err)
				}
				return nil
			}}
		roost = roostFlag(c)
		c.Flags().StringVar(&out, "out", "", "the directory to write, which holds nothing else (required)")
		if err := c.MarkFlagRequired("out"); err != nil {
			panic(err)
		}
		cmd.AddCommand(program.Exits(c,
			program.Exit{Code: exitcode.Usage,
				Text: "usage error: a bad flag, a file that is not there or is broken, or no such lab"},
			program.Exit{Code: exitcode.Refused, Text: "refused: --out has a file that parliament did not write"}))
	}
	add("kustomize", "Write a kustomize base", (*lab.Lab).Kustomize)
	add("compose", "Write a compose project", (*lab.Lab).Compose)
	return cmd
}
