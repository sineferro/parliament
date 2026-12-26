// SPDX-License-Identifier: BSD-3-Clause

// Package command is the command line of parliament: check, make, report and routes report on a site or write one, lab writes the
// files of a lab, and serve and run start one.
package command

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/sineferro/flightpath/program"
	"github.com/sineferro/flightpath/yamlfile"

	"github.com/sineferro/parliament/internal/serve"
	"github.com/sineferro/parliament/network"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

// Main runs the command line of this process, and returns the code to exit with.
func Main() int { return program.Main(rootCommand()) }

// Run runs the command line args until it is over or ctx ends, which is as a signal.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) program.Code {
	return program.Run(ctx, rootCommand(), args, stdout, stderr)
}

func rootCommand() *cobra.Command {
	file := program.Exit{Code: program.Usage, Text: "usage error: a bad flag, or a file that is not there or is broken"}
	site := []program.Exit{
		{Code: program.Usage, Text: "usage error: a bad flag, file, directory or address, a snapshot that is broken or " +
			"of another site, or a directory in use"},
		{Code: program.Refused,
			Text: "refused: a file of tokens, a key or accounts, or the run directory, is open to others, " +
				"or the directory is of another site"}}
	const notUp = "the site did not come up, as a node that did not start, or it ended by itself"
	root := program.New("parliament", "Run many tyto nodes as one site",
		"Run many tyto nodes as one site, and report what its networks are worth.",
		program.Exits(serveCommand(), append(site, program.Exit{Code: program.Done, Text: "stopped by a signal"},
			program.Exit{Code: serve.NotUp, Text: notUp + ", or without its last state in --dir"})...),
		program.Exits(runCommand(), append(site, program.Exit{Code: program.Done, Text: "every step held"},
			program.Exit{Code: program.Findings, Text: "a step did not hold"},
			program.Exit{Code: serve.NotUp, Text: notUp},
			program.Exit{Code: interrupted, Text: "a signal ended the run"})...),
		program.Exits(checkCommand(), file,
			program.Exit{Code: program.Refused, Text: "refused: --networks names a token or a key that is open to others"}),
		program.Exits(makeCommand(), program.Exit{Code: program.Usage,
			Text: "usage error: a bad flag or file, --roost is no roost, or no such site"},
			program.Exit{Code: program.Refused, Text: "refused: --roost has a site of the name"}),
		program.Exits(reportCommand(), file,
			program.Exit{Code: program.Done,
				Text: "every network is as intended, within its tolerance, or somebody has accepted it"},
			program.Exit{Code: program.Findings, Text: "one is not, or it cannot be told"}),
		program.Exits(routesCommand(), file,
			program.Exit{Code: program.Done,
				Text: "every pair has a way, nothing can deadlock, and the engine that was asked for ran"},
			program.Exit{Code: program.Findings, Text: "that is not so, or it cannot be told"}),
		labCommand())
	root.PersistentPreRunE = noneEmpty
	program.Inside(root, "github.com/sineferro/flightpath")
	tellRoost(root)
	return root
}

// noneEmpty refuses an option that is given and says nothing, as --client-ca "$CA" does where the variable is not set: taken as
// not given it would leave out what somebody asked for.
func noneEmpty(cmd *cobra.Command, _ []string) (err error) {
	cmd.Flags().Visit(func(f *pflag.Flag) {
		if f.Value.String() == "" && err == nil {
			err = program.Usagef("--%s is given and empty", f.Name)
		}
	})
	return err
}

// writeJSON writes a list that is empty as one, and not as null, which is for what nobody could tell. A node may describe itself
// by any bytes.
func writeJSON(w io.Writer, report any) error {
	if err := jsonv2.MarshalWrite(w, report, jsontext.AllowInvalidUTF8(true)); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// roostFlag gives a command that starts nothing the roost of the platforms.
func roostFlag(cmd *cobra.Command) *string {
	return cmd.Flags().String("roost", "",
		"the roost of the platforms: takes from it what the site file leaves out, and compares the rest (default none)")
}

// platformsOf is what site.ReadWith asks, by a roost, "" for none.
func platformsOf(roost string) func(*site.Site) error {
	if roost == "" {
		return nil
	}
	return platforms.Of(roost)
}

// wrongSite is the error of a site file that cannot be read, which says what is missing where that is the roost.
func wrongSite(err error, roost string) error {
	if roost == "" && errors.Is(err, site.ErrRoost) {
		return program.Usagef("%w: give it by --roost", err)
	}
	return program.Usage.Of(err)
}

// readSite reads a site file, by a roost, "" for none, and holds its networks to what is known. A relative path in it is of the
// file's own directory, and becomes a whole one, so that the site is the same from wherever its file is named.
func readSite(path, roost string) (*site.Site, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, program.Usage.Of(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platformsOf(roost))
	if err != nil {
		return nil, wrongSite(yamlfile.At(path, err), roost)
	}
	if err := network.Check(s); err != nil {
		return nil, program.Usage.Of(yamlfile.At(path, err))
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, program.Usage.Of(err)
	}
	for name, e := range s.Enclosures {
		if e.VM != "" && !filepath.IsAbs(e.VM) {
			e.VM = filepath.Join(dir, e.VM)
			s.Enclosures[name] = e
		}
	}
	return s, nil
}
