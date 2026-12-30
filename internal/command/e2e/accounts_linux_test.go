// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// Accounts that others can read are taken where that is asked for, by the nodes too.
func TestOpenAccounts(t *testing.T) {
	t.Parallel()
	run := runDir(t)
	open := filepath.Join(filepath.Dir(run), "open")
	if err := os.WriteFile(open, []byte("admin:0123456789abcdef:Administrator\n"), 0o604); err != nil {
		t.Fatal(err)
	}
	site, err := os.ReadFile("examples/small-rack/rack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, stop := launch(t, run, string(site), "--roost", examplesRoost, "--accounts", open, "--insecure-files")
	if err := stop(); err != nil {
		t.Error(err)
	}
}
