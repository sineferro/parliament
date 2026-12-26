// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const example = "../examples/lab"

func held(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, _ := filepath.Rel(dir, file)
		files[name], err = os.ReadFile(file)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func same(t *testing.T, got, want map[string][]byte) {
	t.Helper()
	for name := range want {
		if !bytes.Equal(got[name], want[name]) {
			t.Errorf("%s differs", name)
		}
	}
	for name := range got {
		if want[name] == nil {
			t.Errorf("%s is too many", name)
		}
	}
}

func TestExample(t *testing.T) {
	text, err := os.ReadFile(example + "/lab.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for dir, files := range map[string]func(*Lab) (map[string][]byte, error){
		"kustomize": (*Lab).Kustomize, "compose": (*Lab).Compose,
	} {
		l, err := Read(bytes.NewReader(text), "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		want, err := files(l)
		if err != nil {
			t.Fatal(err)
		}
		same(t, held(t, filepath.Join(example, dir)), want)
		if t.Failed() {
			t.Fatalf("write it anew: go run . lab %s examples/lab/lab.yaml --out examples/lab/%s", dir, dir)
		}
	}
}

func TestWrite(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "new", "base")
	overlay := filepath.Join(top, "new", "overlay.yaml")
	for _, trays := range []string{"trays: 18\nmachines: 18\n", "trays: 4\nmachines: 1\n"} {
		files := kustomize(t, trays)
		if err := Write(dir, files); err != nil {
			t.Fatal(err)
		}
		same(t, held(t, dir), files)
		if err := os.WriteFile(overlay, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if text, err := os.ReadFile(overlay); string(text) != "mine" {
		t.Errorf("the file beside it: %q, %v", text, err)
	}

	mine := filepath.Join(dir, "config", "mine.yaml")
	if err := os.WriteFile(mine, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := held(t, dir)
	if err := Write(dir, kustomize(t, "trays: 1\n")); !errors.Is(err, ErrForeign) || !strings.Contains(err.Error(), mine) {
		t.Errorf("got %v", err)
	}
	same(t, held(t, dir), before)
}

// tool is a program that a test needs, by its path.
func tool(t *testing.T, names ...string) string {
	t.Helper()
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skipf("none of %v is here", names)
	return ""
}

func succeeds(t *testing.T, stdin []byte, program string, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(program, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s%s", program, args, err, out, stderr.Bytes())
	}
	return out
}

// settings are lab files that together have each part of the templates.
var settings = map[string]string{
	"none":        "trays: 2\nmachines: 1\nkvm: true\nkvmGroup: 992\npowered: true\n",
	"bare":        "racks: 2\ntrays: 2\nports: []\n",
	"internet":    "trays: 2\nmachines: 2\nnetwork: namespace\ninternet: true\nports: [22, 80]\n",
	"named":       "trays: 2\nmachines: 1\nnetwork: hosts\naddress: 10.79.0.10/24\nprovisioner: network\n",
	"provisioner": "trays: 2\nmachines: 1\nnetwork: namespace\nprovisioner: dhcp.prov\n",
	"ethernet":    "racks: 2\ntrays: 2\nmachines: 1\nethernet: true\n",
	"own":         "site: ../examples/small-rack/rack.yaml\nroost: my-rack\n",
	"racks":       "site: ../examples/two-racks/racks.yaml\nroost: my-rack\ntogether: rack\n",
	"devices":     "racks: 2\ntrays: 2\nmachines: 1\nethernet: true\nnetwork: namespace\ntogether: device\n",
}

func TestKustomizeTakesIt(t *testing.T) {
	kubectl := tool(t, "kubectl")
	for name, body := range settings {
		dir := t.TempDir()
		if err := Write(dir, kustomize(t, body)); err != nil {
			t.Fatal(err)
		}
		built := succeeds(t, nil, kubectl, "kustomize", dir)
		if schema, err := exec.LookPath("kubeconform"); err == nil {
			succeeds(t, built, schema, "-strict", "-")
		} else {
			t.Logf("%s: no kubeconform is here for the schemas", name)
		}
	}
	built := succeeds(t, nil, kubectl, "kustomize", example+"/overlay")
	if !bytes.Contains(built, []byte("namespace: lab\n")) {
		t.Error("the overlay is not laid over the base")
	}
}

func TestComposeTakesIt(t *testing.T) {
	program := tool(t, "docker", "nerdctl")
	for name, body := range settings {
		files, err := read(t, body).Compose()
		if errors.Is(err, ErrForm) && name == "provisioner" {
			continue
		}
		dir := t.TempDir()
		if err := Write(filepath.Join(dir, "compose"), files); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "secrets"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "my-rack"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, secret := range read(t, body).newWhole(names{}).Secrets {
			if err := os.WriteFile(filepath.Join(dir, "secrets", secret), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		succeeds(t, nil, program, "compose", "-f", filepath.Join(dir, "compose", "compose.yaml"), "config")
	}
}

func TestScripts(t *testing.T) {
	scripts, err := filepath.Glob("../images/bin/*")
	if err != nil || len(scripts) == 0 {
		t.Fatalf("%v, %v", scripts, err)
	}
	// The settings that they read are of a file that is not there, and written in capitals.
	succeeds(t, nil, tool(t, "shellcheck"), append([]string{"-e", "SC1091,SC2153"}, scripts...)...)
}
