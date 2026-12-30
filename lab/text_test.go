// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/parliament/site"
)

const (
	marked = "zz" // a text that is right wherever a text may stand
	here   = "HERE"
)

// texts are those that some reader of a file takes for something else, where they are written bare.
var texts = []string{"a b", "a: b", "a #b", "a'b", `a"b`, "a,b", "a;b", "$(b)", "*", "a\nb", "null", "on", "12", "1e3"}

// one is a site with a machine and a switch, and a place for a text in each part of it that reaches what a lab writes.
var one = `apiVersion: parliament/v0
kind: Site
places: {"PLACE": {kind: "KIND"}}
networks: {"WIRE": {technology: Ethernet 25}}
kinds:
  tray: {platform: "PLATFORM", bundle: "BUNDLE", ports: {"host.cable.PORT": 1}, network: {"host.cable.PORT": {of: "WIRE"}}}
  leaf: {platform: switch, ports: {swp1: 1}, network: {swp1: {of: "WIRE", joins: any}}}
enclosures:
  "NAME": {kind: tray, at: "PLACE/1", vm: "vm-NAME.yaml"}
  "0": {kind: leaf, at: "PLACE/2"}
`

// within is one with a text in place of a word of it, and with what the tests need in place of the others.
func within(word string) string {
	all := one
	for w, text := range map[string]string{"PLACE": "r1", "KIND": "rack", "PLATFORM": "host", "BUNDLE": "b1", "PORT": "eth0",
		"WIRE": "lan",
		"NAME": "yy"} {
		if w == word {
			text = here
		}
		all = strings.ReplaceAll(all, w, text)
	}
	return all
}

const (
	wiredOne = head + "site: rack.yaml\nethernet: true\nuplink: 0/swp64\n"
	inRacks  = wiredOne + "together: rack\n"
)

// places are lab files, with the site that each names, by the member of the lab file or the part of the site that has a text.
var places = map[string][]struct{ body, site string }{
	"apiVersion": {{"apiVersion: \"HERE\"\nkind: Lab\n", ""}},
	"kind":       {{"apiVersion: parliament/v0\nkind: \"HERE\"\n", ""}},
	"name":       {{head + "name: \"HERE\"\nracks: 2\ntrays: 1\nmachines: 1\nethernet: true\n", ""}},
	"network":    {{head + "network: \"HERE\"\naddress: 10.79.0.1/24\ntrays: 1\nmachines: 1\n", ""}},
	"address":    {{head + "address: \"HERE\"\ntrays: 1\n", ""}},
	"provisioner": {{head + "provisioner: \"HERE.prov\"\nnetwork: namespace\ntrays: 1\n", ""},
		{head + "provisioner: \"dhcp.HERE\"\nnetwork: namespace\ntrays: 1\n", ""}},
	"site":            {{head + "site: \"HERE\"\n", within("")}},
	"networks":        {{head + "networks: \"HERE\"\ntrays: 1\n", fast}},
	"roost":           {{head + "site: rack.yaml\nroost: \"HERE\"\n", within("")}},
	"uplink":          {{head + "site: rack.yaml\nethernet: true\nuplink: \"0/HERE\"\n", within("")}},
	"together":        {{wiredOne + "together: \"HERE\"\n", within("KIND")}},
	"card":            {{head + "card: \"HERE\"\ntrays: 1\nmachines: 1\n", ""}},
	"slots.part":      {{head + "slots: {1: {vfio-user: /cards, part: \"HERE\"}}\ntrays: 1\nmachines: 1\n", ""}},
	"images.registry": {{head + "images: {registry: \"HERE\"}\ntrays: 1\n", ""}},
	"images.tag":      {{head + "images: {tag: \"HERE\"}\ntrays: 1\n", ""}},

	"a site's place":    {{inRacks, within("PLACE")}},
	"a site's platform": {{inRacks, within("PLATFORM")}},
	"a site's bundle":   {{inRacks, within("BUNDLE")}},
	"a site's network":  {{wiredOne, within("WIRE")}},
	"a site's card": {{inRacks, within("PORT")}, {wiredOne, within("PORT")},
		{head + "site: rack.yaml\ncard: e1000e\n", within("PORT")}},
	"a site's enclosure": {{inRacks + "dhcp: false\n", within("NAME")},
		{head + "site: rack.yaml\ndhcp: false\n", within("NAME")}},
}

// bothForms is all files of a lab, those of compose in a directory of their own.
func bothForms(t *testing.T, body, dir string) (map[string][]byte, error) {
	l, err := Read(strings.NewReader(body), dir, "", nil)
	if err != nil {
		return nil, err
	}
	all, err := l.Kustomize()
	if err != nil {
		t.Fatal(err)
	}
	project, err := l.Compose()
	if err != nil && !errors.Is(err, ErrForm) { // a relay
		t.Fatal(err)
	}
	for name, text := range project {
		all["compose/"+name] = text
	}
	return all, nil
}

// textsOf is the members of a file that are texts, by their keys.
func textsOf(t reflect.Type, before string) (all []string) {
	for f := range t.Fields() {
		switch key := before + f.Tag.Get("yaml"); f.Type.Kind() {
		case reflect.String:
			all = append(all, key)
		case reflect.Struct:
			all = append(all, textsOf(f.Type, key+".")...)
		}
	}
	return all
}

// TestTextsComeBack has every text of a lab file, and of the site beside it, refused by its place or read back as it was given
// from each file that the lab writes. A new member of the lab file wants its line in places.
func TestTextsComeBack(t *testing.T) {
	t.Parallel()
	for _, key := range textsOf(reflect.TypeFor[file](), "") {
		if places[key] == nil {
			t.Errorf("no line for %s", key)
		}
	}
	for where, all := range places {
		for _, p := range all {
			write := func(text string) (map[string][]byte, error) {
				quoted := yamlQuoted(text)
				put := func(in string) string { return strings.ReplaceAll(in, here, quoted[1:len(quoted)-1]) }
				name := "rack.yaml"
				if where == "site" || where == "networks" {
					name = text
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(put(p.site)), 0o600); err != nil {
					t.Fatal(err)
				}
				return bothForms(t, put(p.body), dir)
			}
			want, err := write(marked)
			if err != nil && !slices.Contains([]string{"apiVersion", "kind", "address", "card"}, where) {
				t.Errorf("%s: %q is refused: %v", where, marked, err)
			}
			for _, text := range texts {
				got, err := write(text)
				if err != nil {
					if !errors.Is(err, ErrForm) && !errors.Is(err, site.ErrForm) {
						t.Errorf("%s: %q gives %v", where, text, err)
					}
					continue
				}
				for name := range want {
					is := got[strings.ReplaceAll(name, marked, text)]
					if a, b := meaning(t, name, is, marked), meaning(t, name, want[name], text); !reflect.DeepEqual(a, b) {
						t.Errorf("%s: %q is another thing in %s:\n%v\nwant\n%v", where, text, name, a, b)
					}
				}
			}
		}
	}
}

func yamlQuoted(text string) string {
	b := &yaml.Node{Kind: yaml.ScalarNode, Value: text, Style: yaml.DoubleQuotedStyle}
	out, err := yaml.Marshal(b)
	if err != nil {
		panic(err)
	}
	return strings.TrimSuffix(string(out), "\n")
}

// meaning is what the reader of a file makes of it, with a text in place of the marked one.
func meaning(t *testing.T, name string, text []byte, in string) (all []any) {
	t.Helper()
	put := func(s string) string { return strings.ReplaceAll(s, marked, in) }
	switch {
	case strings.HasSuffix(name, ".yaml"):
		d := yaml.NewDecoder(bytes.NewReader(text))
		for {
			var n yaml.Node
			if err := d.Decode(&n); err == io.EOF {
				return all
			} else if err != nil {
				return append(all, err.Error())
			}
			all = append(all, tree(&n, put))
		}
	case strings.HasSuffix(name, "/env"):
		file := filepath.Join(t.TempDir(), "env")
		if err := os.WriteFile(file, text, 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", `set -aeu; . "$1"; exec env`, "sh", file)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		out, err := cmd.Output()
		var set []string
		for line := range strings.Lines(string(out)) {
			if !strings.HasPrefix(line, "_=") && !strings.HasPrefix(line, "PWD=") {
				set = append(set, put(line))
			}
		}
		slices.Sort(set)
		return []any{set, err == nil}
	}
	for _, line := range lines(text) {
		words := strings.Fields(line)
		for i := range words {
			words[i] = put(words[i])
		}
		all = append(all, words)
	}
	return all
}

// tree is a file of YAML, in which a bare word that some readers take for a yes or no is not a text.
func tree(n *yaml.Node, put func(string) string) any {
	switch n.Kind {
	case yaml.ScalarNode:
		tag := n.ShortTag()
		if n.Style == 0 && slices.Contains([]string{"on", "off", "yes", "no"}, n.Value) {
			tag = "!!bool"
		}
		return tag + " " + put(n.Value)
	case yaml.MappingNode:
		m := map[any]any{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			m[tree(n.Content[i], put)] = tree(n.Content[i+1], put)
		}
		return m
	}
	var all []any
	for _, c := range n.Content {
		all = append(all, tree(c, put))
	}
	return all
}
