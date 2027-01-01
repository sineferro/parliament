// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const fast = `apiVersion: parliament/v0
kind: Simulators
restart: 1s
networks: {fast: {infiniband: {ibsim: /ibsim}}} # as the image has it
`

func withNetworks(t *testing.T, text, body string) (*Lab, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "networks.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Read(strings.NewReader(head+"networks: networks.yaml\n"+body), dir, "", nil)
}

func TestNetworksOfTheUser(t *testing.T) {
	for body, want := range map[string][]string{
		"trays: 1\n": {"fast"},
		"trays: 2\nmachines: 2\nethernet: true\n": {"ethernet", "fast"},
	} {
		l, err := withNetworks(t, fast, body)
		if err != nil {
			t.Fatal(err)
		}
		if n := l.Networks; n.File != "networks.yaml" || string(n.Text) != fast || len(n.Site.Enclosures) == 0 {
			t.Errorf("what is to be checked is %+v", n)
		}
		base, err := l.Kustomize()
		if err != nil {
			t.Fatal(err)
		}
		project, err := l.Compose()
		if err != nil {
			t.Fatal(err)
		}
		for _, files := range []map[string][]byte{base, project} {
			text := files["config/networks.yaml"]
			var got struct {
				Restart  string
				Networks map[string]map[string]map[string]any
			}
			if err := yaml.Unmarshal(text, &got); err != nil {
				t.Fatal(err)
			}
			if names := sortedNames(got.Networks); !slices.Equal(names, want) || got.Restart != "1s" ||
				got.Networks["fast"]["infiniband"]["ibsim"] != "/ibsim" || !strings.HasPrefix(string(text), mark) {
				t.Errorf("there are %q in\n%s", names, text)
			}
		}
		if !strings.Contains(string(base["kustomization.yaml"]), "config/networks.yaml") {
			t.Error("the base does not name the file")
		}
	}
}

func sortedNames[V any](m map[string]V) (names []string) {
	for name := range m {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func TestNetworksThatTheLabCannotTake(t *testing.T) {
	const switched = "trays: 1\nmachines: 1\nethernet: true\n"
	for _, text := range []string{"", "networks: [a]\n", "[]\n", "networks: {ethernet: {ethernet: {}}}\n", "a: [\n"} {
		if _, err := withNetworks(t, text, switched); !errors.Is(err, ErrForm) || !strings.HasPrefix(err.Error(), "networks: ") {
			t.Errorf("%q: %v", text, err)
		}
	}
	_, err := Read(strings.NewReader(head+"trays: 1\nnetworks: none.yaml\n"), t.TempDir(), "", nil)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file that is not there: %v", err)
	}
}
