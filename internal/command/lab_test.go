// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/site"
)

// The networks that a lab writes are read by serve, once the address is in.
func TestNetworksOfALab(t *testing.T) {
	for _, body := range []string{"trays: 2\nmachines: 2\n", "racks: 2\ntrays: 2\nmachines: 1\n"} {
		dir := t.TempDir()
		file := filepath.Join(dir, "lab.yaml")
		if err := os.WriteFile(file, []byte("apiVersion: parliament/v0\nkind: Lab\nethernet: true\n"+body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Run(t.Context(), []string{"lab", "compose", file, "--out", dir + "/c"}, io.Discard, io.Discard); got != 0 {
			t.Fatalf("exit code %d", got)
		}
		f, err := os.Open(dir + "/c/config/site.yaml")
		if err != nil {
			t.Fatal(err)
		}
		s, err := site.Read(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fabrics.ReadConfig(dir+"/c/config/networks.yaml", "site.yaml", s, false); err != nil {
			t.Error(err)
		}
	}
}

// The networks of the user are held to the site before anything is written.
func TestLabWithNetworks(t *testing.T) {
	dir := t.TempDir()
	rack, err := filepath.Abs("examples/rack")
	if err != nil {
		t.Fatal(err)
	}
	body := "apiVersion: parliament/v0\nkind: Lab\nsite: " + rack + "/rack.yaml\nroost: roost\nnetworks: networks.yaml\n"
	os.WriteFile(filepath.Join(dir, "lab.yaml"), []byte(body), 0o600)
	for _, c := range []struct {
		networks, says string
		want           exitcode.Code
	}{
		{"{nvl: {nvlink: {}}}", "", 0},
		{"{nvlink: {nvlink: {}}}", "networks.yaml: networks.nvlink: " + rack + "/rack.yaml has no such network", exitcode.Usage},
	} {
		text := "apiVersion: parliament/v0\nkind: Simulators\nnetworks: " + c.networks + "\n"
		os.WriteFile(filepath.Join(dir, "networks.yaml"), []byte(text), 0o600)
		for _, form := range []string{"compose", "kustomize"} {
			out := filepath.Join(dir, form)
			var stderr bytes.Buffer
			args := []string{"lab", form, dir + "/lab.yaml", "--roost", "examples/rack/roost", "--out", out}
			got := Run(t.Context(), args, io.Discard, &stderr)
			if got != c.want || !strings.Contains(stderr.String(), c.says) {
				t.Errorf("%s with %s: exit code %d, %s", form, c.networks, got, &stderr)
			}
			if text, err := os.ReadFile(out + "/config/networks.yaml"); err != nil || !strings.Contains(string(text), "nvl:") {
				t.Errorf("%s wrote %q, %v", form, text, err)
			}
		}
	}
}

func TestLab(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.yaml")
	if err := os.WriteFile(broken, []byte("kind: Lab\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args string
		want exitcode.Code
		file string
	}{
		{"lab", 0, ""},
		{"lab kustomize examples/lab/lab.yaml --out " + dir + "/k", 0, dir + "/k/kustomization.yaml"},
		{"lab compose examples/lab/lab.yaml --out " + dir + "/c", 0, dir + "/c/compose.yaml"},
		{"lab kustomize examples/lab/lab.yaml", exitcode.Usage, ""},
		{"lab kustomize " + broken + " --out " + dir + "/b", exitcode.Usage, ""},
		{"lab kustomize examples/lab/lab.yaml --out " + dir, exitcode.Refused, ""},
	} {
		var stderr bytes.Buffer
		if got := Run(context.Background(), strings.Fields(c.args), io.Discard, &stderr); got != c.want {
			t.Errorf("%s: exit code %d, want %d: %s", c.args, got, c.want, stderr.String())
		}
		if c.file != "" {
			if _, err := os.Stat(c.file); err != nil {
				t.Error(err)
			}
		}
	}
}
