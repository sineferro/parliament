// SPDX-License-Identifier: BSD-3-Clause

package command

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/cli/exitcode"

	"github.com/sineferro/parliament/facts"
)

func TestReport(t *testing.T) {
	const right, wrong = "examples/fabrics/rails.yaml", "examples/fabrics/swapped.yaml"
	dir := t.TempDir()
	file := func(name, text string) string {
		name = filepath.Join(dir, name)
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	s, err := readSite(right, "")
	if err != nil {
		t.Fatal(err)
	}
	m := facts.New(s)
	if _, err := m.Apply(facts.Act{Path: &facts.PathAct{Path: "leaf-1/p5", Out: true}}); err != nil {
		t.Fatal(err)
	}
	status, err := json.Marshal(map[string]any{"facts": m.State()})
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(wrong)
	if err != nil {
		t.Fatal(err)
	}
	unwanted := file("unwanted.yaml", strings.Replace(string(text), `, shape: fat-tree, blocking: "1:1", rails: 4`, "", 1))
	stated := func(name, keys string) string {
		return file(name, strings.Replace(string(text), "rails: 4", "rails: 4, "+keys, 1))
	}
	planes := strings.Replace(string(text), `"p{5..8}": {of: compute, joins: switches}`,
		`"p{5..8}": {of: compute, joins: switches, plane: 2}`, 1)
	unpassed := file("unpassed.yaml", planes)
	unknown := file("unknown.yaml", strings.Replace(string(text), "NDR", "NRD", 1))
	now := file("status", string(status))
	for _, c := range []struct {
		name           string
		args           []string
		code           exitcode.Code
		stdout, stderr string // what they hold
	}{
		{"as wanted", []string{right}, 0, "intended                      shape fat-tree: yes, off by 0 cables\n", ""},
		{"not as wanted", []string{wrong}, exitcode.Findings, "2 cables to move", "not as intended"},
		{"within the tolerance", []string{stated("within.yaml", "tolerance: {cables: 2}")}, 0,
			"rails 4: no, off by 2 cables, by host-3/card1, host-3/card2; within the tolerance of 2 cables\n", ""},
		{"beyond the tolerance", []string{stated("beyond.yaml", "tolerance: {cables: 1}")}, exitcode.Findings,
			"off by 2 cables, by host-3/card1, host-3/card2; beyond the tolerance of 1 cable\n", "nobody has accepted that"},
		{"accepted in the file", []string{stated("accepted.yaml", `deviationAcceptedBy: "pillar in row 3"`)}, 0,
			"host-3/card2\n                                deviation accepted by: pillar in row 3\n", ""},
		{"accepted for one call", []string{wrong, "--accepted-by", "Kim"}, 0, "deviation accepted by: Kim\n", ""},
		{"accepted by nobody", []string{wrong, "--accepted-by", ""}, exitcode.Usage, "", "--accepted-by is given and empty"},
		{"accepted, though it cannot be told", []string{unpassed, "--accepted-by", "Kim"}, 0, "cannot be told without", ""},
		{"JSON of what is accepted", []string{wrong, "--json", "--accepted-by", "Kim"}, 0,
			`{"what":"rails","want":"4","is":"no","off":"2","unit":"cables","cause":["host-3/card1","host-3/card2"],` +
				`"passes":false}],"deviationAcceptedBy":"Kim"}`, ""},
		{"wrong and nothing wanted", []string{unwanted}, 0, "2 cables to move", ""},
		{"JSON", []string{wrong, "--json"}, exitcode.Findings,
			`"moves":[{"port":"host-3/card1","from":"leaf-2","to":"leaf-1"}`, ""},
		{"JSON of what there is none of", []string{right, "--json"}, 0, `"down":[],"noCable":[],"radix":`, ""},
		{"JSON has no figure beside why there is none", []string{unpassed, "--json"}, exitcode.Findings,
			`"hops":{"none":"not-told","needs":"kinds.switch.passes"}`, ""},
		{"JSON of no misfits", []string{right, "--json"}, 0, `"cutOff":[],"misfits":[],"intended":[{`, ""},
		{"no networks", []string{"site/testdata/two-trays.yaml"}, 0, "the site file names no networks\n", ""},
		{"no networks in JSON", []string{"site/testdata/two-trays.yaml", "--json"}, 0, `"networks":[]}`, ""},
		{"now", []string{right, "--status", now}, exitcode.Findings, "64 cables, as it is now with 1 down", ""},
		{"another site's status", []string{"site/testdata/two-trays.yaml", "--status", now}, exitcode.Usage, "",
			"not those of the site"},
		{"no status", []string{right, "--status", file("none", `{"facts": {}}`)}, exitcode.Usage, "", "is no status"},
		{"no file", []string{right, "--status", filepath.Join(dir, "nothing")}, exitcode.Usage, "", "no such file"},
		{"an unknown technology", []string{unknown}, exitcode.Usage, "", "networks.compute.technology"},
		{"no site", nil, exitcode.Usage, "", "accepts 1 arg"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Run(t.Context(), append([]string{"report"}, c.args...), &stdout, &stderr)
			if code != c.code || !strings.Contains(stdout.String(), c.stdout) || !strings.Contains(stderr.String(), c.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, %q and %q", code, &stdout, &stderr, c.code, c.stdout, c.stderr)
			}
			if c.code == 0 && stderr.Len() > 0 || c.code == exitcode.Usage && stdout.Len() > 0 {
				t.Errorf("stdout %q, stderr %q", &stdout, &stderr)
			}
		})
	}
	var stderr bytes.Buffer
	if code := Run(t.Context(), []string{"check", unknown}, &stderr, &stderr); code != exitcode.Usage {
		t.Errorf("check of an unknown technology gave %d", code)
	}
	if code := Run(t.Context(), []string{"check", wrong}, io.Discard, &stderr); code != 0 {
		t.Errorf("check of a site that is off the ideal gave %d", code)
	}
}
