// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"
)

func TestRoutes(t *testing.T) {
	const examples = "examples/routes/"
	dir := t.TempDir()
	link, half, listed := filepath.Join(dir, "routes"), filepath.Join(dir, "half"), filepath.Join(dir, "ranks")
	cut, err := filepath.Abs(examples + "cut")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cut, link); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(half, os.DirFS(cut)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(half, "opensm.txt"),
		[]byte("routing_engine ftree\nx: minhop tables configured on all switches\n"),
		0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(listed, []byte("host-2\nhost-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	topology, err := os.ReadFile(filepath.Join(cut, "ibnetdiscover.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(half, "ibnetdiscover.txt"), bytes.ReplaceAll(topology, []byte("host-1/hca0"),
		[]byte("host-1\xff")), 0o600); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(examples + "cut.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name           string
		args           []string
		code           exitcode.Code
		stdout, stderr string // what they hold
	}{
		{"with a site, by a link", []string{link, "--site", examples + "site.yaml"}, 0, string(text), ""},
		{"without", []string{link}, 0, "fullest leaf-1 port 6 to spine-1 port 2, and 1 like it: 8 flows", ""},
		{"JSON", []string{link, "--json"}, 0,
			`"kept":"7/8","keptByWorstFlow":"7/8","inStep":"7/10","fullest":{"cable":{"a":"leaf-1 port 6","b":"spine-1 port 2"}`,
			""},
		{"JSON has units, seeds, and lists that are empty", []string{link, "--json"}, 0,
			`"unit":"Gb/s","engine":{"ran":"minhop","asked":"minhop"},"missing":null,"extra":null,"faults":[],` +
				`"order":"host by host","seed":1,`,
			""},
		{"JSON of cables", []string{link, "--json", "--site", examples + "site.yaml"}, 0,
			`"missing":{"cables":16,"compared":16,"differ":[{"a":"leaf-1/p5","b":"spine-1/p1"}],"untold":[]},` +
				`"extra":{"cables":15,"compared":15,"differ":[],"untold":[]}`, ""},
		{"JSON of halves and no cycle", []string{link, "--json"}, 0, `"halves":200,"rails":[]},"deadlock":{"cycle":[],`, ""},
		{"another engine", []string{half}, exitcode.Findings, "minhop, and not as asked: ftree\n", "the routes have a fault"},
		{"JSON of a name that is no text", []string{half, "--json"}, exitcode.Findings, "\"from\":[\"host-1\ufffd\",", ""},
		{"ranks", []string{link, "--ranks", listed}, 0, "ranks as listed", ""},
		{"no such ranks", []string{link, "--ranks", examples + "cut.txt"}, exitcode.Usage, "", "no order of ranks: line 1"},
		{"no list", []string{link, "--ranks", dir + "/none"}, exitcode.Usage, "", "no such file"},
		{"no files", []string{dir}, exitcode.Usage, "", "ibnetdiscover.txt"},
		{"no directory", []string{dir + "/none"}, exitcode.Usage, "", "no such file"},
		{"no site", []string{link, "--site", dir + "/none"}, exitcode.Usage, "", "no such file"},
		{"no argument", nil, exitcode.Usage, "", "accepts 1 arg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(t.Context(), append([]string{"routes"}, c.args...), &stdout, &stderr)
			if code != c.code || !strings.Contains(stdout.String(), c.stdout) || !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, %q and %q", code, &stdout, &stderr, c.code, c.stdout, c.stderr)
			}
			if c.code == 0 && stderr.Len() > 0 || c.code == exitcode.Usage && stdout.Len() > 0 {
				t.Errorf("stdout %q, stderr %q", &stdout, &stderr)
			}
		})
	}
}
