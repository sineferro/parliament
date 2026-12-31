// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
)

func TestMakeCommand(t *testing.T) {
	roost := t.TempDir()
	if err := os.CopyFS(roost, os.DirFS("examples/rack/roost")); err != nil {
		t.Fatal(err)
	}
	do := func(line string, more ...string) (code exitcode.Code, stdout, stderr string) {
		var out, err bytes.Buffer
		code = Run(t.Context(), append(strings.Fields(line), more...), &out, &err)
		return code, out.String(), err.String()
	}
	const small = "make small --tray tray/b1 --tray-ports hca{0..1} --switch ibswitch/b1 --switch-ports p{1..6}"
	code, text, stderr := do(small)
	if code != 0 || !strings.Contains(text, `- {a: "r1-tray-{1..4}/hca0", b: "compute-leaf-1/p{1..4}"}`) ||
		!strings.Contains(stderr, "compute: InfiniBand NDR, 4 hosts, 1 switch, 4 cables") {
		t.Errorf("exit %d\n%s%s", code, text, stderr)
	}
	if code, out, stderr := do(small, "--adapters", "1", "--roost", roost); code != 0 || out != "" {
		t.Fatalf("exit %d, %q, %s", code, out, stderr)
	}
	file := filepath.Join(roost, "sites", "small.yaml")
	short := strings.NewReplacer(`{"hca0": 4}`, `["hca0"]`, `{"p{1..6}": 4}`, `["p{1..6}"]`).Replace(text)
	if has, err := os.ReadFile(file); err != nil || string(has) != short || short == text {
		t.Errorf("%v, the file is\n%s\nwant\n%s", err, has, short)
	}
	for _, command := range []string{"check", "report"} {
		if code := Run(t.Context(), []string{command, file, "--roost", roost}, io.Discard, t.Output()); code != 0 {
			t.Errorf("%s gave %d", command, code)
		}
	}
	os.WriteFile(filepath.Join(roost, "accounts"), []byte("a:b:Administrator\n"), 0o600)
	broken := filepath.Join(roost, "networks", "broken.yaml")
	err := errors.Join(os.MkdirAll(filepath.Dir(broken), 0o700), os.WriteFile(broken, []byte("kind: Network\n"), 0o600))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, line string
		code       exitcode.Code
		says       string
	}{
		{"a file that is there", small + " --roost " + roost, exitcode.Refused, "file exists"},
		{"no roost", small + " --roost " + filepath.Join(roost, "sites"), exitcode.Usage, "no roost"},
		{"no platform", "make small --tray tray", exitcode.Usage, `"switch" not set`},
		{"a broken network", small + " --network broken --roost " + roost, exitcode.Usage,
			broken + " has an unknown version: /apiVersion: missing, expected flightpath/v0"},
		{"a name", strings.Replace(small, "small", "../small", 1), exitcode.Usage, "a name is of"},
		{"no ratio", small + " --blocking 2", exitcode.Usage, "--blocking is a ratio"},
		{"ports", strings.Replace(small, "p{1..6}", "p", 1), exitcode.Usage, "--switch-ports"},
		{"what cannot be", small + " --racks 99", exitcode.Usage, "change hosts or radix (hosts are --racks by --trays"},
		{"no such platform", strings.Replace(small, "small --tray tray", "other --tray riser", 1) + " --roost " + roost,
			exitcode.Usage, `no such platform: "riser", and the roost has ibswitch, server, shelf, switch, tray`},
		{"other lanes", strings.Replace(small, "small", "other", 1) + " --lanes 2 --roost " + roost,
			exitcode.Usage, "has 2 lanes, and"},
		{"no network", small + " --network none --roost " + roost, exitcode.Usage, "no such file"},
		{"a network of no roost", small + " --network none", exitcode.Usage, "of a --roost"},
		{"a network and another", small + " --network none --rails 2", exitcode.Usage, "none of the others can be"},
	} {
		if code, out, stderr := do(c.line); code != c.code || out != "" || !strings.Contains(stderr, c.says) {
			t.Errorf("%s: exit %d, %q, %s", c.name, code, out, stderr)
		}
	}
}
