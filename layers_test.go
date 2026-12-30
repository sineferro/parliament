// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"testing"

	"github.com/sineferro/libhootl/testing/repocheck"
)

const (
	libhootl   = "github.com/sineferro/libhootl"
	flightpath = "github.com/sineferro/flightpath"
	roost      = "github.com/sineferro/roost"
)

// layers has what each package may import of this module, from the lowest up, of libhootl, flightpath and roost, and of what lets
// it speak to the world. docs/architecture.md says why. Roost defines the keys of a machine, so what spells or reads one takes
// that from its platform/statekey, which imports the standard library alone. Only platforms reads a roost. The one source of time
// is libhootl's clock.
var layers = map[string][]string{
	"site": {libhootl + "/cli/yamlfile", roost + "/platform/statekey"},
	"platforms": {"site", roost + "/format/roostdir", roost + "/platform", roost + "/platform/answerer",
		roost + "/platform/statekey", roost + "/yamlfile"},
	"internal/each":  {},
	"internal/plain": {},
	"events":         {libhootl + "/api/eventlog", libhootl + "/api/validity", libhootl + "/clock/duration"},
	"facts":          {libhootl + "/clock/duration", "site"},
	"graph":          {"facts", "fleet", "site", libhootl + "/api/gqlguard"},
	"lab":            {"internal/plain", "site", libhootl + "/cli/yamlfile", roost + "/platform/statekey"},
	"nodeapi":        {"net/http", libhootl + "/clock", libhootl + "/files/bounded"},
	"fleet": {libhootl + "/clock", libhootl + "/files/bounded", libhootl + "/files/dirlock",
		libhootl + "/process/group", "site", "os/exec"},
	"timing": {libhootl + "/clock", "events", "internal/each", "nodeapi", "site"},
	"reconcile": {libhootl + "/clock/duration", "events", "facts", "internal/each", "nodeapi", "site",
		"timing", libhootl + "/clock", roost + "/identity", roost + "/platform/statekey"},
	"snapshot": {libhootl + "/clock", "events", "facts", "internal/each", "nodeapi", "reconcile", "site", "timing",
		libhootl + "/files/bounded", libhootl + "/files/sealed"},
	"fabrics": {"events", "reconcile", "site", "snapshot", "os/exec",
		flightpath + "/fabric", flightpath + "/network", flightpath + "/network/ether", flightpath + "/network/ib",
		flightpath + "/network/nvlink", flightpath + "/nmxc/gpuid", flightpath + "/topology/cabling",
		libhootl + "/clock", libhootl + "/cli/yamlfile"},
	"scenario": {libhootl + "/clock/duration", "events", "facts", "internal/each", "nodeapi", "site",
		"net/http", libhootl + "/cli/yamlfile", libhootl + "/clock", libhootl + "/files/bounded"},
	"api": {libhootl + "/clock/duration", libhootl + "/api/eventlog", "events", "fabrics", "facts", "fleet", "graph",
		"nodeapi", "reconcile", "site", "snapshot", "timing", "net/http",
		"github.com/danielgtaylor/huma/v2", libhootl + "/clock",
		libhootl + "/api/gqlguard", libhootl + "/api/operator", libhootl + "/files/bounded"},
	"network": {"facts", "internal/plain", "site", flightpath + "/topology/cabling", flightpath + "/topology/report",
		flightpath + "/topology/routes", flightpath + "/topology/words"},
	"internal/serve": {"api", "events", "fabrics", "facts", "fleet", "nodeapi", "reconcile", "site", "snapshot", "timing",
		libhootl + "/api/endpoint", libhootl + "/cli/program", libhootl + "/files/reread",
		libhootl + "/files/secret"},
	"internal/loopback": {},                                                                                  // for tests
	"internal/realnode": {"os/exec"},                                                                         // for tests
	"nodeapi/fake":      {libhootl + "/clock", "nodeapi", roost + "/identity", roost + "/platform/statekey"}, // for tests
	"nodeapi/nodetest":  {"nodeapi", "os/exec", roost + "/identity", roost + "/platform/statekey"},           // for tests
	"internal/command": {libhootl + "/clock", "fabrics", "facts", "fleet", "internal/serve", "lab", "network", "platforms",
		"scenario", "site", "net/http", "github.com/spf13/cobra", libhootl + "/cli/program", libhootl + "/cli/yamlfile"},
	"internal/command/e2e": {},
	".":                    {"internal/command"},
}

func TestLayers(t *testing.T) {
	repocheck.Open(t, ".").Layers(t, repocheck.Layers{May: layers,
		Guarded: []string{libhootl, flightpath, roost, "github.com/danielgtaylor/huma/v2", "github.com/graph-gophers/graphql-go",
			"github.com/spf13/cobra", "net/http", "os/exec"},
		ForTests: []string{"internal/loopback", "internal/realnode", "nodeapi/fake", "nodeapi/nodetest"}})
}
