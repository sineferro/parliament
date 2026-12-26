// SPDX-License-Identifier: BSD-3-Clause

package plain

import (
	"testing"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

func TestIsWord(t *testing.T) {
	for text, want := range map[string]bool{
		"swp64": true, "Eth1/1": true, "a.b_c-d:1": true, "7": true, "ä": false,
		"": false, "-a": false, "a b": false, "a\n": false, "a#": false, "a;b": false, "$a": false, "a*": false, "a'": false,
	} {
		if IsWord(text) != want {
			t.Errorf("%q: %t", text, !want)
		}
	}
}

func TestYAML(t *testing.T) {
	for text, want := range map[string]string{
		"lab": "lab", "Ethernet 25": "Ethernet 25", "leaf-1/swp64=up0": "leaf-1/swp64=up0", "10.0.0.1:80": "10.0.0.1:80",
		"null": `"null"`, "true": `"true"`, "on": `"on"`, "No": `"No"`, "12": `"12"`, "1e3": `"1e3"`, "0x1f": `"0x1f"`,
		"2026-01-02": `"2026-01-02"`, "": `""`, "a #b": `"a #b"`, "a: b": `"a: b"`, "a:": `"a:"`, "a, b": `"a, b"`, "a}": `"a}"`,
		" a": `" a"`, "a\nb": `"a\nb"`, `a"b`: `"a\"b"`,
	} {
		if got := YAML(text); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

// FuzzYAML has every text come back the same from a list and from a map within brackets.
func FuzzYAML(f *testing.F) {
	for _, text := range []string{"lab", "a: b", "null", "~", "1:20", "=", "a\u2028b", "\x7f", "%", "- a"} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if !utf8.ValidString(text) {
			t.Skip()
		}
		var got struct {
			List []any
			Map  map[string]any
		}
		file := "list:\n- " + YAML(text) + "\nmap: {a: " + YAML(text) + ", b: c}\n"
		if err := yaml.Unmarshal([]byte(file), &got); err != nil {
			t.Fatalf("%v in %s", err, file)
		}
		if len(got.List) != 1 || got.List[0] != text || len(got.Map) != 2 || got.Map["a"] != text {
			t.Errorf("%q came back as %v", text, got)
		}
	})
}
