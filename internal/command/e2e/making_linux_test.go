// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/parliament/internal/realnode"
)

// The site that the guide makes runs on real nodes, also with two cables that changed places and are off the ideal.
func TestMadeSiteRuns(t *testing.T) {
	tyto, _ := realnode.Need(t)
	page, err := os.ReadFile("docs/guides/making-a-site.md")
	if err != nil {
		t.Fatal(err)
	}
	run := runDir(t)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	platforms := filepath.Join(here, "examples/rack/roost")
	dir := filepath.Dir(run)
	if err := os.CopyFS(filepath.Join(dir, "roost"), os.DirFS(platforms)); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	guided(t, string(page), func(string, string, string) {})
	text, err := os.ReadFile("roost/sites/two-racks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const right = `  - {a: "r1-tray-{1..3}/hca0", b: "compute-leaf-1/p{1..3}"}
  - {a: "r1-tray-{1..3}/hca1", b: "compute-leaf-2/p{1..3}"}
`
	const swapped = `  - {a: "r1-tray-{1..2}/hca0", b: "compute-leaf-1/p{1..2}"}
  - {a: "r1-tray-{1..2}/hca1", b: "compute-leaf-2/p{1..2}"}
  - {a: r1-tray-3/hca0, b: compute-leaf-2/p3}
  - {a: r1-tray-3/hca1, b: compute-leaf-1/p3}
`
	if strings.Count(string(text), right) != 1 {
		t.Fatalf("the cables of the first rack are others:\n%s", text)
	}
	o, stop := launchWith(t, run, strings.Replace(string(text), right, swapped, 1), "--tyto", tyto,
		"--roost", filepath.Join(dir, "roost"), "--accounts", accountsBeside(run))
	var status struct {
		Valid bool
		Why   []string
		Facts struct{ Links []struct{ Up bool } }
	}
	o.call("GET", "/v0/status", "", &status)
	if !status.Valid || len(status.Facts.Links) != 24 {
		t.Errorf("%+v", status)
	}
	for i, l := range status.Facts.Links {
		if !l.Up {
			t.Errorf("link %d is down", i)
		}
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
}
