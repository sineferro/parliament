// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/parliament/site"
)

// One file says of each part where it runs, to the site above, and what it has, to the part. That reads no token of another.
func TestPartsOfASite(t *testing.T) {
	t.Parallel()
	s := &site.Site{Places: map[string]site.Place{"r1": {}, "r2": {}, "r3": {}}, Kinds: map[string]site.Kind{"k": {}},
		Enclosures: map[string]site.Enclosure{"a": {Kind: "k", At: site.Position{Place: "r1"}},
			"b": {Kind: "k", At: site.Position{Place: "r2"}}, "c": {Kind: "k", At: site.Position{Place: "r3"}}}}
	dir := t.TempDir()
	path := filepath.Join(dir, "simulators.yaml")
	write := func(name, text string) {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const head = "apiVersion: " + apiVersion + "\nkind: " + fileKind + "\n"
	write(path, head+"parts:\n  p1: {address: 'unix:/one', tokenFile: token, of: [r1, r2]}\n")
	write(filepath.Join(dir, "token"), "a-token-of-the-part-that-is-long-enough\n")

	c, err := ReadConfig(path, "site.yaml", s, false)
	if err != nil {
		t.Fatal(err)
	}
	if at := c.Parts.At["p1"]; c.Runs() || at.Address != "unix:/one" || at.Dir != dir ||
		!reflect.DeepEqual(c.Parts.Names(), []string{"p1"}) || c.Parts.Of("b") != "p1" || c.Parts.Of("c") != "" {
		t.Errorf("the site has %+v", c.Parts)
	}

	os.Remove(filepath.Join(dir, "token"))
	part, err := ReadPart(path, "p1", s)
	if err != nil || len(part.Enclosures) != 2 || part.Enclosures["c"].Kind != "" {
		t.Errorf("the part has %+v, %v", part, err)
	}
	if _, err := ReadPart(path, "p2", s); !errors.Is(err, ErrNoPart) {
		t.Errorf("one that is not there: %v", err)
	}
	write(path, head+"parts:\n  p1: {address: 'unix:/one', tokenFile: token, of: [r9]}\n")
	if _, err := ReadPart(path, "p1", s); !errors.Is(err, site.ErrParts) || !strings.Contains(err.Error(), "parts.p1") {
		t.Errorf("one of a place that is not there: %v", err)
	}
}
