// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// keysOf lists the keys of a section of the file, those of a section within it after its own and a dot.
func keysOf(t reflect.Type) []string {
	for t.Kind() == reflect.Map || t.Kind() == reflect.Slice || t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t == reflect.TypeFor[time.Time]() {
		return nil
	}
	var keys []string
	for f := range t.Fields() {
		key, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		if key == "" {
			keys = append(keys, keysOf(f.Type)...)
			continue
		}
		keys = append(keys, key)
		for _, within := range keysOf(f.Type) {
			keys = append(keys, key+"."+within)
		}
	}
	return keys
}

func TestDocHasTheReadersKeys(t *testing.T) {
	doc, err := os.ReadFile("../docs/reference/site-file.md")
	if err != nil {
		t.Fatal(err)
	}
	heading, row := regexp.MustCompile("^##+ `(.+)`$"), regexp.MustCompile("^\\| `([^`]+)` \\|")
	got := map[string]bool{}
	section := ""
	for line := range strings.Lines(string(doc)) {
		line = strings.TrimSuffix(line, "\n")
		if strings.HasPrefix(line, "#") {
			section = ""
		}
		if m := heading.FindStringSubmatch(line); m != nil {
			section = m[1] + "."
		}
		if m := row.FindStringSubmatch(line); m != nil {
			got[section+m[1]] = true
		}
	}
	want := slices.Sorted(slices.Values(keysOf(reflect.TypeFor[file]())))
	// What the sections within a repeat hold is said once, of the file's own.
	want = slices.DeleteFunc(want, regexp.MustCompile(`^repeat\..+\.`).MatchString)
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("the document has %q\nthe reader has %q", keys, want)
	}
}
