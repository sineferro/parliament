// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	module     = "github.com/sineferro/parliament"
	flightpath = "github.com/sineferro/flightpath"
	roost      = "github.com/sineferro/roost"
)

// layers has what each package may import of this module, from the lowest up, of flightpath and roost, and of what lets it
// speak to the world. docs/architecture.md says why. Roost defines the keys of a machine, so what spells or reads one takes that
// from its platform/statekey, and it has the one source of time, clock. Both import the standard library alone. Only platforms
// reads a roost.
var layers = map[string][]string{
	"duration":         {},
	"internal/timeout": {roost + "/clock"},
	"site":             {flightpath + "/yamlfile", roost + "/platform/statekey"},
	"platforms": {"site", roost + "/format/roostdir", roost + "/platform", roost + "/platform/answerer",
		roost + "/platform/statekey", roost + "/yamlfile"},
	"internal/each":      {},
	"internal/plain":     {},
	"internal/secret":    {},
	"internal/wholefile": {},
	"events":             {"duration"},
	"facts":              {"duration", "site"},
	"graph":              {"facts", "fleet", "site", "github.com/graph-gophers/graphql-go"},
	"lab":                {"internal/plain", "site", flightpath + "/yamlfile", roost + "/platform/statekey"},
	"nodeapi":            {"internal/timeout", "net/http", roost + "/clock"},
	"fleet":              {roost + "/clock", "internal/timeout", "site", "os/exec"},
	"timing":             {roost + "/clock", "events", "internal/each", "nodeapi", "site"},
	"reconcile": {"duration", "events", "facts", "internal/each", "internal/timeout", "nodeapi", "site", "timing",
		roost + "/clock", roost + "/identity", roost + "/platform/statekey"},
	"snapshot": {roost + "/clock", "events", "facts", "internal/each", "internal/wholefile", "nodeapi", "reconcile", "site",
		"timing"},
	"fabrics": {"events", "internal/secret", "internal/timeout", "reconcile", "site", "snapshot", "os/exec",
		flightpath + "/fabric", flightpath + "/network", flightpath + "/network/ether", flightpath + "/network/ib",
		flightpath + "/network/nvlink", flightpath + "/nmxc/gpuid", flightpath + "/topology/cabling",
		flightpath + "/yamlfile", roost + "/clock"},
	"scenario": {"duration", "events", "facts", "internal/each", "internal/timeout", "nodeapi", "site", "net/http",
		flightpath + "/yamlfile", roost + "/clock"},
	"api": {"duration", "events", "fabrics", "facts", "fleet", "graph", "internal/timeout", "nodeapi", "reconcile",
		"site", "snapshot", "timing", "net/http", "github.com/danielgtaylor/huma/v2", flightpath + "/operator", roost + "/clock"},
	"network": {"facts", "internal/plain", "site", flightpath + "/topology/cabling", flightpath + "/topology/report",
		flightpath + "/topology/routes", flightpath + "/topology/words"},
	"internal/serve": {"api", "events", "fabrics", "facts", "fleet", "internal/secret", "internal/wholefile", "nodeapi",
		"reconcile", "site", "snapshot", "timing", flightpath + "/program"},
	"internal/loopback": {},                                                                               // for tests
	"internal/realnode": {},                                                                               // for tests
	"nodeapi/fake":      {roost + "/clock", "nodeapi", roost + "/identity", roost + "/platform/statekey"}, // for tests
	"nodeapi/nodetest":  {"nodeapi", "os/exec", roost + "/identity", roost + "/platform/statekey"},        // for tests
	"internal/command": {roost + "/clock", "fabrics", "facts", "fleet", "internal/serve", "lab", "network", "platforms",
		"scenario", "site", "net/http", "github.com/spf13/cobra", flightpath + "/program", flightpath + "/yamlfile"},
	"internal/command/e2e": {},
	".":                    {"internal/command"},
}

// guarded are the imports from outside the module that only a layer that names them has.
var guarded = []string{"github.com/danielgtaylor/huma/v2", "github.com/graph-gophers/graphql-go", "github.com/spf13/cobra",
	"net/http", "os/exec"}

// crossing is what an import is in the table, "" for one that needs no place there, and what it breaks, or "".
func crossing(from, imported string) (own, broken string) {
	own, inside := strings.CutPrefix(imported, module+"/")
	if !inside && !strings.HasPrefix(imported, flightpath) && !strings.HasPrefix(imported, roost) {
		i := slices.IndexFunc(guarded, func(g string) bool { return imported == g || strings.HasPrefix(imported, g+"/") })
		if i < 0 {
			return "", ""
		}
		own = guarded[i]
	}
	if !slices.Contains(layers[from], own) {
		return own, from + " may not import " + own
	}
	return own, ""
}

func TestLayers(t *testing.T) {
	used := map[string]map[string]bool{} // by package, the entries of its layer that it has a use for
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name := d.Name(); d.IsDir() && file != "." && (name == "testdata" || strings.HasPrefix(name, ".")) {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		from := path.Dir(file)
		if used[from] == nil {
			used[from] = map[string]bool{}
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, i := range parsed.Imports {
			imported, err := strconv.Unquote(i.Path.Value)
			if err != nil {
				return err
			}
			own, broken := crossing(from, imported)
			if used[from][own] = true; broken != "" {
				t.Errorf("%s: %s", file, broken)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range unplaced(used) {
		t.Error(wrong)
	}
}

// unplaced is what the table and the packages do not have of each other.
func unplaced(used map[string]map[string]bool) []string {
	var wrong []string
	for name := range used {
		if _, is := layers[name]; !is {
			wrong = append(wrong, name+" is in no layer")
		}
	}
	for name, may := range layers {
		if used[name] == nil {
			wrong = append(wrong, name+" has a layer and no code")
			continue
		}
		for _, own := range may {
			if !used[name][own] {
				wrong = append(wrong, name+" may import "+own+" and does not")
			}
		}
	}
	slices.Sort(wrong)
	return wrong
}

func TestCrossing(t *testing.T) {
	for _, c := range []struct{ from, imported, want string }{
		{"site", module + "/facts", "site may not import facts"},
		{"facts", "net/http/httptest", "facts may not import net/http"},
		{"network", flightpath + "/topology/report", ""},
		{"network", flightpath + "/network", "network may not import " + flightpath + "/network"},
		{"fabrics", flightpath + "/network/ib", ""},
		{"fabrics", flightpath + "/topology", "fabrics may not import " + flightpath + "/topology"},
		{"reconcile", flightpath + "/fabric", "reconcile may not import " + flightpath + "/fabric"},
		{"site", flightpath + "/topology", "site may not import " + flightpath + "/topology"},
		{"platforms", roost + "/platform", ""},
		{"platforms", roost + "/capture", "platforms may not import " + roost + "/capture"},
		{"site", roost + "/platform/statekey", ""},
		{"site", roost + "/platform", "site may not import " + roost + "/platform"},
		{"nodeapi", "net/http", ""},
		{"site", "net/netip", ""},
	} {
		if _, got := crossing(c.from, c.imported); got != c.want {
			t.Errorf("crossing(%q, %q) = %q, want %q", c.from, c.imported, got, c.want)
		}
	}
}

func TestUnplaced(t *testing.T) {
	used := map[string]map[string]bool{"new": {}}
	for name, may := range layers {
		used[name] = map[string]bool{}
		for _, own := range may {
			used[name][own] = true
		}
	}
	delete(used, "duration")
	delete(used["facts"], "site")
	want := []string{"duration has a layer and no code", "facts may import site and does not", "new is in no layer"}
	if got := unplaced(used); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
