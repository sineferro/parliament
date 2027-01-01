// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/yamlfile"

	"github.com/sineferro/parliament/internal/serve"
	"github.com/sineferro/parliament/scenario"
	"github.com/sineferro/parliament/site"
)

// interrupted is the code of a run that a signal ended.
const interrupted exitcode.Code = 13

var errInterrupted = interrupted.Of(errors.New("interrupted before the scenario was over"))

func runCommand() *cobra.Command {
	var cfg serve.Config
	cmd := &cobra.Command{Use: "run SITE SCENARIO", Short: "Run a scenario on a site that is started for it",
		Long: `Start the nodes of a site as serve does, do the steps of a scenario on it, and stop every node that was started.
It ends with 1 where a step does not hold.`,
		Args: cobra.ExactArgs(2)}
	complete := siteFlags(cmd, &cfg)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		f, err := os.Open(args[1])
		if err != nil {
			return exitcode.Usage.Of(err)
		}
		defer f.Close()
		s, err := scenario.Read(f)
		if err != nil {
			return exitcode.Usage.Of(yamlfile.At(args[1], err))
		}
		if err := complete(args[0]); err != nil {
			return err
		}
		return runScenario(cmd.Context(), cfg, s)
	}
	return cmd
}

func runScenario(user context.Context, cfg serve.Config, s *scenario.Scenario) error {
	ctx, cancel := context.WithCancel(user)
	defer cancel()
	var failed error
	over := make(chan struct{})
	began := false
	err := serve.Run(ctx, cfg, func(r serve.Ready) {
		began = true
		go func() {
			defer close(over)
			defer cancel()
			failed = steps(ctx, cfg, s, r)
		}()
	})
	cancel()
	if began {
		<-over
	} else {
		failed = ctx.Err()
	}
	if err == nil && errors.Is(failed, context.Canceled) && user.Err() != nil {
		return errInterrupted
	}
	return cmp.Or(err, failed)
}

func steps(ctx context.Context, cfg serve.Config, s *scenario.Scenario, r serve.Ready) error {
	token, err := os.ReadFile(r.TokenFile)
	if err != nil {
		return err
	}
	// A BMC signs its own certificate.
	transport := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // as said
	defer transport.CloseIdleConnections()
	dir, err := filepath.Abs(cfg.Fleet.Dir)
	if err != nil {
		return err
	}
	at := scenario.Config{Address: strings.TrimPrefix(r.API, "http://"), Token: strings.TrimSpace(string(token)), Dir: dir,
		Enclosures: enclosuresOf(cmp.Or(cfg.Whole, cfg.Fleet.Site), r.Nodes),
		HTTP:       &http.Client{Transport: transport}, Clock: cfg.Fleet.Clock,
		Began: func(step int, name string) {
			cfg.Log.Info("a step begins", "step", step, "name", name)
		}}
	return exitcode.Findings.Of(scenario.Run(ctx, s, at))
}

func enclosuresOf(s *site.Site, nodes map[string]serve.Node) map[string]scenario.Enclosure {
	all := map[string]scenario.Enclosure{}
	for name, n := range nodes {
		all[name] = scenario.Enclosure{Redfish: n.BMC.Redfish, User: n.BMC.User, Password: n.BMC.Password,
			Typed: s.Enclosures[name].Attach != ""}
	}
	return all
}
