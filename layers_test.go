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
	tyto       = "github.com/sineferro/tyto"
	updraft    = "github.com/sineferro/updraft"
)

// layers has what each package may import of this module, from the lowest up, of libhootl, flightpath, roost and tyto, and of
// what lets it speak to the world. docs/architecture.md says why. Roost defines the keys of a machine, so what spells or reads
// one takes that from its platform/statekey, which imports the standard library alone. Only platforms reads a roost. Of tyto
// there is only what speaks of a node from outside, and nothing of what a node is made of. The one source of time is libhootl's
// clock.
var layers = map[string][]string{
	"site": {libhootl + "/encoding/numbered", libhootl + "/files/yamlfile", roost + "/format/layoutfile",
		roost + "/format/naming", roost + "/platform/physics", roost + "/platform/statekey", flightpath + "/topology/cabling"},
	"platforms": {"site", roost + "/format/layoutfile", roost + "/format/roostdir", roost + "/platform",
		roost + "/platform/answerer", roost + "/platform/physics", roost + "/platform/signal",
		roost + "/platform/statekey", roost + "/yamlfile"},
	"internal/each":  {},
	"internal/plain": {},
	"events":         {libhootl + "/api/eventlog", libhootl + "/api/validity", libhootl + "/clock/duration"},
	"facts":          {libhootl + "/clock/duration", "site"},
	"graph":          {"facts", "fleet", "plant", "site", libhootl + "/api/gqlguard", updraft + "/plant"},
	"lab":            {"internal/plain", "site", libhootl + "/files/yamlfile", roost + "/platform/statekey"},
	"fleet": {libhootl + "/clock", libhootl + "/files/dirlock", libhootl + "/process/group", tyto + "/inventory", "site",
		"os/exec"},
	"timing": {libhootl + "/clock", "events", "internal/each", tyto + "/nodeapi", "site"},
	"reconcile": {libhootl + "/clock/duration", "events", "facts", "internal/each",
		tyto + "/nodeapi", "site", "timing", libhootl + "/clock", libhootl + "/hwid", roost + "/platform/physics",
		roost + "/platform/statekey"},
	"parts": {"fleet", tyto + "/nodeapi", tyto + "/nodeapi/bodies", libhootl + "/api/client", libhootl + "/api/driven",
		libhootl + "/clock", libhootl + "/clock/duration", "internal/beside", "reconcile", "timing"},
	"snapshot": {libhootl + "/clock", "events", "facts", "internal/each", tyto + "/nodeapi", "reconcile", "site", "timing",
		libhootl + "/files/bounded", libhootl + "/files/sealed"},
	"internal/beside": {libhootl + "/api/client", libhootl + "/api/driven", libhootl + "/clock", libhootl + "/files/bounded",
		libhootl + "/files/secret"},
	"fabrics": {"events", "facts", "internal/beside", "reconcile", "site", "snapshot", "os/exec", flightpath + "/fabricapi",
		libhootl + "/api/client", libhootl + "/api/driven", libhootl + "/api/eventlog",
		flightpath + "/fabric", flightpath + "/network", flightpath + "/network/ether", flightpath + "/network/ib",
		flightpath + "/network/nvlink", flightpath + "/nmxc/gpuid", flightpath + "/topology/cabling",
		libhootl + "/clock", libhootl + "/files/yamlfile"},
	"plant": {"events", "facts", "internal/beside", "internal/each", "snapshot", libhootl + "/api/client",
		libhootl + "/api/driven", libhootl + "/clock", updraft + "/plantapi", "reconcile", "site",
		roost + "/format/layoutfile", roost + "/format/naming",
		roost + "/format/plantfile", roost + "/format/roostdir", roost + "/platform/physics", roost + "/platform/statekey",
		roost + "/yamlfile", updraft + "/device", updraft + "/edge", updraft + "/plant", updraft + "/plant/fromroost"},
	"scenario": {libhootl + "/clock/duration", "events", "facts", "internal/each", tyto + "/nodeapi", "site",
		"net/http", libhootl + "/files/yamlfile", libhootl + "/clock", libhootl + "/files/bounded",
		libhootl + "/api/client"},
	"api": {libhootl + "/clock/duration", libhootl + "/api/client", libhootl + "/api/eventlog", "events", "fabrics",
		"facts", "fleet", "graph", "plant", "parts", "internal/beside", tyto + "/nodeapi", tyto + "/nodeapi/bodies",
		"reconcile", "site", "snapshot", "timing", "net/http",
		"github.com/danielgtaylor/huma/v2", libhootl + "/clock",
		libhootl + "/api/gqlguard", libhootl + "/api/operator", libhootl + "/files/bounded", updraft + "/plant",
		libhootl + "/api/driven", libhootl + "/api/gqlcall"},
	"network": {"facts", "internal/plain", "site", flightpath + "/topology/cabling", flightpath + "/topology/report",
		flightpath + "/topology/routes", flightpath + "/topology/words"},
	"internal/serve": {"api", "events", "fabrics", "facts", "fleet", "internal/beside", "parts", "plant",
		tyto + "/nodeapi", "reconcile", "site", "snapshot",
		"timing", libhootl + "/api/endpoint", libhootl + "/cli/exitcode", libhootl + "/files/reread",
		libhootl + "/files/secret"},
	"internal/loopback": {},          // for tests
	"internal/realnode": {"os/exec"}, // for tests
	"internal/command": {libhootl + "/clock", "fabrics", "facts", "fleet", "internal/serve", "lab", "network", "plant",
		"platforms", "scenario", "site", "net/http", "github.com/spf13/cobra", libhootl + "/cli/exitcode",
		libhootl + "/cli/program", libhootl + "/files/yamlfile"},
	"internal/command/e2e": {},
	".":                    {"internal/command"},
}

func TestLayers(t *testing.T) {
	repocheck.Open(t, ".").Layers(t, repocheck.Layers{May: layers,
		Guarded: []string{libhootl, flightpath, roost, tyto, updraft, "github.com/danielgtaylor/huma/v2",
			"github.com/graph-gophers/graphql-go", "github.com/spf13/cobra", "net/http", "os/exec"},
		ForTests: []string{updraft + "/plantapi/fake", "internal/loopback", "internal/realnode",
			tyto + "/nodeapi/fake", tyto + "/nodeapi/nodetest"}})
}

// make check runs every step of CI, but for these.
func TestWorkflows(t *testing.T) {
	repocheck.Open(t, ".").Workflows(t, repocheck.Workflows{
		Skip: map[string]string{
			"container.yml": "it only publishes the images of a release",
			"release.yml":   "it only publishes a release",
		},
		Dir: "parliament",
		Except: map[string]string{
			"make real":                         "it needs a tyto",
			"make real-contract":                "it needs a tyto",
			"make real-beside":                  "it needs a tyto",
			"make test-action":                  "it needs a tyto",
			"make images":                       "it needs containers",
			"go build -C tyto -o ../bin/tyto .": "it builds that tyto",
			"both answer, and an act changes the one alone": "it needs what GitHub started for the job",
		},
		RollUp: "verdict",
	})
}
