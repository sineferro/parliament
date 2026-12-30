// SPDX-License-Identifier: BSD-3-Clause

package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// Whoever read the log may be gone, as after a pipe into head. The site goes on, and ends in order.
func TestASiteOutlivesItsReaders(t *testing.T) {
	t.Parallel()
	dir := filepath.Dir(runDir(t))
	site, scenario := filepath.Join(dir, "site.yaml"), filepath.Join(dir, "scenario.yaml")
	os.WriteFile(site, []byte("apiVersion: parliament/v0\nkind: Site\nplaces: {hall: {kind: hall}}\n"), 0o600)
	os.WriteFile(scenario, []byte("apiVersion: parliament/v0\nkind: Scenario\nsteps: [{clock-scale: {scale: 1}}]\n"), 0o600)
	reader, log, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	defer log.Close()
	if code := runMain(t, log, "run", site, scenario, "--dir", filepath.Join(dir, "run")); code != 0 {
		t.Errorf("it ended with %d", code)
	}
}
