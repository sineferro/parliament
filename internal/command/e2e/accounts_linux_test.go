// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// Accounts that others can read are taken where that is asked for. The nodes start on a closed copy, as a tyto may refuse the
// file itself, and the copy is gone at the end.
func TestOpenAccounts(t *testing.T) {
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
	copied := filepath.Join(run, "accounts")
	if fi, err := os.Stat(copied); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the nodes' copy is %v, %v", fi, err)
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(copied); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy is left: %v", err)
	}
}
