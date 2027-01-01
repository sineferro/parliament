// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/cli/program"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/internal/serve"
	"github.com/sineferro/parliament/site"
)

// siteFlags gives a command the options that running a site takes. What it returns completes cfg by them for a site file.
func siteFlags(cmd *cobra.Command, cfg *serve.Config) func(file string) error {
	var prefix, address, simulators, part string
	fl := cmd.Flags()
	const toStart = " (required, unless every enclosure is attached)"
	fl.StringVar(&cfg.Fleet.Tyto, "tyto", "", "the tyto program"+toStart)
	fl.StringVar(&cfg.Fleet.Roost, "roost", "", "the roost that the nodes serve from"+toStart)
	fl.StringVar(&cfg.Fleet.Accounts, "accounts", "", "the file of the BMCs' accounts, as tyto's --accounts"+toStart)
	fl.StringVar(&cfg.Fleet.Name, "name", "", "the site's name, which gives the nodes their identities (default the file's)")
	fl.StringVar(&cfg.Fleet.Dir, "dir", "", "the run directory, of this site alone (default parliament/NAME in the user's cache)")
	fl.StringVar(&prefix, "prefix", "", "a prefix, as 127.1.0.0/24 or 10.0.5.20/24, of which each BMC gets an address of its own")
	fl.StringVar(&address, "address", "", "one address for every BMC, each at ports of its own from --port and --ipmi-port up")
	cmd.MarkFlagsMutuallyExclusive("prefix", "address")
	fl.Uint16Var(&cfg.Fleet.Port, "port", 8443,
		"the port of Redfish, and of IPMI without --ipmi-port: of each BMC with --prefix, of the first one with --address")
	fl.Uint16Var(&cfg.Fleet.IPMIPort, "ipmi-port", 0, "the port of IPMI in the same way (default that of --port)")
	fl.IntVar(&cfg.Fleet.Parallel, "parallel", runtime.NumCPU(), "how many nodes may be starting at once")
	fl.Lookup("parallel").DefValue = "the number of processors" // which is another in each help otherwise
	fl.BoolVar(&cfg.Restart, "restart", false,
		"start a node again that ends by itself, or that did not start in place of one that hung")
	fl.DurationVar(&cfg.LostAfter, "lost-after", serve.DefaultLostAfter,
		"how long a node may give no answer before it is lost. One that is refused at its address is lost at once")
	fl.StringVar(&cfg.From, "from", "", "the file of a snapshot of the site, for it to begin as that")
	fl.StringVar(&cfg.AttachTokens, "attach-tokens", "",
		"a file, mode 0600: the operator token of all attached nodes, or a YAML map of enclosures to tokens and logins")
	fl.StringVar(&simulators, "simulators", "",
		"a YAML file of the networks to run over the site's cables, and of where flightpath and updraft run if beside the site")
	fl.StringVar(&part, "part", "",
		"run this part of the site alone, by its name in the file of --simulators, for the parliament that runs the site")
	fl.StringVar(&cfg.Listen, "listen", "127.0.0.1:0",
		"the operator API's address: IP:PORT of this computer alone, as 127.0.0.1:0, or unix:/path")
	fl.StringVar(&cfg.TokenFile, "token-file", "",
		"the file of the API's token, mode 0600, read again at each request, made if missing (default DIR/token)")
	fl.StringVar(&cfg.ReadTokenFile, "read-token-file", "",
		"a file, mode 0600, of up to 64 tokens of the API that may only read, one a line, read again at each request")
	fl.BoolVar(&cfg.GraphQL, "graphql", true, "have the operator API answer questions in GraphQL, which takes some memory")
	insecureFiles(cmd, &cfg.InsecureFiles)
	return func(file string) error {
		program.OutliveReaders()
		var err error
		switch {
		case prefix != "":
			if cfg.Fleet.Prefix, err = netip.ParsePrefix(prefix); err != nil {
				return exitcode.Usagef("--prefix is an address and a length, as 127.1.0.0/24")
			}
		case address != "":
			if cfg.Fleet.Address, err = netip.ParseAddr(address); err != nil {
				return exitcode.Usagef("--address is an IP address")
			}
		case fl.Changed("port"), fl.Changed("ipmi-port"):
			return exitcode.Usagef("--port and --ipmi-port are of --prefix or --address")
		}
		if !fl.Changed("ipmi-port") {
			cfg.Fleet.IPMIPort = cfg.Fleet.Port
		}
		if cfg.Fleet.Parallel < 1 {
			return exitcode.Usagef("--parallel is at least 1")
		}
		if cfg.LostAfter < serve.LeastLostAfter || cfg.LostAfter > serve.MostLostAfter {
			return exitcode.Usagef("--lost-after is from %v to %v", serve.LeastLostAfter, serve.MostLostAfter)
		}
		if cfg.Fleet.Site, err = readSite(file, cfg.Fleet.Roost); err != nil {
			return err
		}
		if part != "" {
			if simulators == "" {
				return exitcode.Usagef("--part is of the file of --simulators")
			}
			if cfg.From != "" {
				return exitcode.Usagef("--from is for the parliament that runs the site, and not for a part")
			}
			if cfg.Fleet.Site, err = fabrics.ReadPart(simulators, part, cfg.Fleet.Site); err != nil {
				return exitcode.Usage.Of(err)
			}
			cfg.Part = true
		}
		whole := cfg.Fleet.Site
		if simulators != "" && !cfg.Part {
			c, err := readSimulators(simulators, file, whole, cfg.InsecureFiles)
			if err != nil {
				return err
			}
			if err := c.Programs(); err != nil {
				return exitcode.Usage.Of(yamlfile.At(simulators, err))
			}
			if cfg.Updraft = c.Updraft; c.Runs() {
				cfg.Networks = c
			}
			if cfg.Parts = c.Parts; cfg.Parts != nil {
				cfg.Whole, cfg.Fleet.Site = whole, cfg.Parts.Site("")
			}
			cfg.Version = program.Version()
		}
		if err := cfg.Fleet.Site.Fits(); err != nil {
			return exitcode.Usage.Of(fmt.Errorf("%s: %w", file, err))
		}
		if cfg.Fleet.Site.Starts() {
			var missing []string
			for _, name := range []string{"accounts", "roost", "tyto"} {
				if !fl.Changed(name) {
					missing = append(missing, strconv.Quote(name))
				}
			}
			if missing != nil {
				return exitcode.Usagef("the site has nodes to start, and required flag(s) %s not set",
					strings.Join(missing, ", "))
			}
		}
		if cfg.Fleet.Name == "" && cfg.Fleet.Dir == "" {
			if cfg.SiteFile, err = filepath.Abs(file); err != nil {
				return exitcode.Usage.Of(err)
			}
		}
		if cfg.Fleet.Name == "" {
			cfg.Fleet.Name = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		}
		if cfg.Fleet.Dir == "" {
			cache, err := os.UserCacheDir()
			if err != nil {
				return exitcode.Usage.Of(err)
			}
			dir := strings.TrimSuffix(cfg.Fleet.Name+"-"+strings.ReplaceAll(part, "/", "-"), "-")
			cfg.Fleet.Dir = filepath.Join(cache, "parliament", dir)
		}
		if !cfg.Part { // what its plant does the site above says
			if cfg.Plant, err = readPlant(whole, file, cfg.Fleet.Roost, cfg.Updraft != nil); err != nil {
				return err
			}
		}
		cfg.Fleet.Clock = clock.Real()
		cfg.Log = slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), nil))
		if cfg.Fleet.Site.Starts() {
			// An error is the start's to tell.
			cfg.Tyto, _ = compareRoosts(cmd.Context(), cfg.Log, cfg.Fleet.Tyto)
		}
		return nil
	}
}

func insecureFiles(cmd *cobra.Command, to *bool) {
	cmd.Flags().BoolVar(to, "insecure-files", false,
		"take files of tokens, keys and accounts that others than their owner can read")
}

// readSimulators reads the file of what simulates a site beside its nodes, and its errors have their exit codes.
func readSimulators(path, siteFile string, s *site.Site, insecure bool) (*fabrics.Config, error) {
	c, err := fabrics.ReadConfig(path, siteFile, s, insecure)
	if errors.Is(err, fabrics.ErrOpen) {
		return nil, exitcode.Refused.Of(fmt.Errorf("%w, or give --insecure-files", err))
	} else if err != nil {
		return nil, exitcode.Usage.Of(err)
	}
	return c, nil
}

func serveCommand() *cobra.Command {
	var cfg serve.Config
	cmd := &cobra.Command{Use: "serve SITE", Short: "Run a site until SIGINT, SIGTERM or SIGHUP",
		Long: `Start the nodes of a site, join those that it attaches, and serve the site's operator API until SIGINT, SIGTERM or
SIGHUP. Then every node that was started is stopped.

Once the nodes are up it prints one line of JSON on stdout: api is the API's URL, with https:// where there is a
certificate, or unix: and the path of its socket, tokenFile the file of its token, and inventory the file of every BMC's
addresses and login.
No token is ever an argument.`,
		Args: cobra.ExactArgs(1)}
	complete := siteFlags(cmd, &cfg)
	fl := cmd.Flags()
	fl.Lookup("listen").Usage += ". With --cert it is IP:PORT of any address, or :PORT for all"
	fl.StringVar(&cfg.Cert, "cert", "", "the file of the certificate of the operator API, PEM, with those that lead to its root")
	fl.StringVar(&cfg.Key, "key", "", "the file of the certificate's key, PEM")
	fl.StringVar(&cfg.ClientCA, "client-ca", "",
		"the file of the CA that signs the clients' certificates, PEM. Without it a client needs none")
	fl.BoolVar(&cfg.Fresh, "fresh", false, "begin the site anew, whatever --dir kept of it")
	cmd.MarkFlagsRequiredTogether("cert", "key")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if cfg.ClientCA != "" && cfg.Cert == "" {
			return exitcode.Usagef("--client-ca is for --cert")
		}
		if err := complete(args[0]); err != nil {
			return err
		}
		if cfg.Keep = fl.Changed("dir") && !cfg.Part; cfg.Fresh && !cfg.Keep {
			return exitcode.Usagef("--fresh is for --dir, as nothing is kept without it")
		}
		return serve.Run(cmd.Context(), cfg, func(r serve.Ready) {
			json.NewEncoder(cmd.OutOrStdout()).Encode(r) //nolint:errcheck // the site runs on without a reader
		})
	}
	return cmd
}
