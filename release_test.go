// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The program that a release ships passes the check that its build makes: its modules are listed, and it reports its version.
// One with a tag, with cgo or of another version does not, nor does one that links a module which nobody listed.
func TestReleaseBinary(t *testing.T) {
	const version = "v0.0.0-0a1b2c3"
	build := func(cgo string, args ...string) string {
		file := filepath.Join(t.TempDir(), "parliament")
		cmd := exec.CommandContext(t.Context(), "go", append(append([]string{"build", "-trimpath", "-ldflags",
			"-X github.com/sineferro/flightpath/program.stamped=" + version, "-o", file}, args...), ".")...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED="+cgo, "GOFLAGS=", "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return file
	}
	check := func(file, want string) (string, error) {
		out, err := exec.CommandContext(t.Context(), "scripts/check-release-binary.sh", file, want).CombinedOutput()
		return string(out), err
	}
	released := build("0")
	if out, err := check(released, version); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	// The tests of api link a module that no program does.
	unlisted := filepath.Join(t.TempDir(), "unlisted")
	cmd := exec.CommandContext(t.Context(), "go", "test", "-c", "-trimpath", "-o", unlisted, "./api")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, c := range []struct{ name, file, version, says string }{
		{"another version", released, "v0.0.0-3c2b1a0", "does not hold the version"},
		{"a tag", build("0", "-tags", "extra"), version, "built with the tags extra"},
		{"cgo", build("1"), version, "built with cgo"},
		{"a module that is not listed", unlisted, version, "github.com/santhosh-tekuri/jsonschema/v6"},
	} {
		if out, err := check(c.file, c.version); err == nil || !strings.Contains(out, c.says) {
			t.Errorf("%s: %v, %q", c.name, err, out)
		}
	}
}

// Whatever says which tyto to fetch says the one that the images have. The README has the lowest that works, and CI runs the real
// nodes on both.
func TestOneTyto(t *testing.T) {
	read := func(file string) string {
		text, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	find := func(file, pattern string) string {
		found := regexp.MustCompile(pattern).FindStringSubmatch(read(file))
		if found == nil {
			t.Fatalf("%s does not say %s", file, pattern)
		}
		return found[1]
	}
	newest := find("images/Dockerfile", `(?m)^ARG TYTO=(v\S+)$`)
	lowest := find("README.md", `needs tyto (v[0-9.]+[0-9]) or later`)
	both := slices.Compact([]string{lowest, newest})
	if ran := find(".github/workflows/unit.yml", `(?m)^ +tyto: \[(.*)\]$`); ran != strings.Join(both, ", ") {
		t.Errorf("CI runs real nodes of tyto %s, and not of %s", ran, strings.Join(both, " and "))
	}
	named := regexp.MustCompile(`tyto(?:@|/blob/|/tree/|\.git#| )(v[0-9]+\.[0-9]+\.[0-9]+)|--branch (v[0-9.]+[0-9]) \S+/tyto\b`)
	places := 0
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (file == "local" || file == ".git") {
			return filepath.SkipDir
		}
		if d.IsDir() || !slices.Contains([]string{".md", ".yml", ".yaml", ".sh"}, filepath.Ext(file)) {
			return nil
		}
		for _, found := range named.FindAllStringSubmatch(read(file), -1) {
			version := found[1] + found[2]
			if places++; version != newest && (file != "README.md" || version != lowest) {
				t.Errorf("%s has tyto %s, and the images %s", file, version, newest)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if places < 6 {
		t.Errorf("only %d places were found that name a tyto", places)
	}
}
