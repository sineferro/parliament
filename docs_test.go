// SPDX-License-Identifier: BSD-3-Clause

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	link    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	heading = regexp.MustCompile(`(?m)^#+ (.+)$`)
	fenced  = regexp.MustCompile("(?ms)^ *```.*?^ *```$")
	inline  = regexp.MustCompile("`([^`\n]+)`")
	dropped = regexp.MustCompile(`[^a-z0-9 _-]`)
)

// pages has the text of every page here, and of the references in JSON, whose descriptions have links too.
func pages(t *testing.T) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (file == "local" || file == ".git") {
			return filepath.SkipDir
		}
		if strings.HasSuffix(file, ".md") || strings.HasPrefix(file, "docs/reference/") && strings.HasSuffix(file, ".json") {
			text, err := os.ReadFile(file)
			all[file] = string(text)
			return err
		}
		return nil
	})
	if err != nil || len(all) < 20 {
		t.Fatal(len(all), err)
	}
	return all
}

// anchors are the names that GitHub gives the headings of a page.
func anchors(text string) (all []string) {
	for _, h := range heading.FindAllStringSubmatch(fenced.ReplaceAllString(text, ""), -1) {
		title := link.ReplaceAllString(strings.ToLower(h[1]), "")
		all = append(all, strings.ReplaceAll(dropped.ReplaceAllString(title, ""), " ", "-"))
	}
	return all
}

func TestLinksLeadSomewhere(t *testing.T) {
	all := pages(t)
	for page, text := range all {
		for _, m := range link.FindAllStringSubmatch(inline.ReplaceAllString(fenced.ReplaceAllString(text, ""), ""), -1) {
			file, anchor, _ := strings.Cut(m[1], "#")
			if strings.Contains(m[1], ":") {
				continue
			}
			target := page
			if file != "" {
				target = path.Join(path.Dir(page), file)
			}
			if _, err := os.Stat(target); err != nil {
				t.Errorf("%s: %v", page, err)
			} else if anchor != "" && !slices.Contains(anchors(all[target]), anchor) {
				t.Errorf("%s: %s has no heading %q", page, target, anchor)
			}
		}
	}
}

// Every page of docs is reached from the README, by one page or more between them.
func TestEveryPageIsReached(t *testing.T) {
	all := pages(t)
	reached := map[string]bool{}
	var follow func(page string)
	follow = func(page string) {
		if reached[page] {
			return
		}
		reached[page] = true
		for _, m := range link.FindAllStringSubmatch(all[page], -1) {
			file, _, _ := strings.Cut(m[1], "#")
			if target := path.Join(path.Dir(page), file); file != "" && all[target] != "" {
				follow(target)
			}
		}
	}
	follow("README.md")
	for page := range all {
		if strings.HasPrefix(page, "docs/") && !reached[page] {
			t.Errorf("no page leads to %s", page)
		}
	}
}

// Prose is wrapped, so that a change shows as the lines that changed. Tables cannot be, nor can a long link.
func TestProseIsPlainAndWrapped(t *testing.T) {
	written := []string{"docs/reference/cli.md", "docs/reference/exit-codes.md"} // by the code, a paragraph to a line
	for page, text := range pages(t) {
		if !strings.HasSuffix(page, ".md") || slices.Contains(written, page) {
			continue
		}
		code := false // what a program printed stays as it is
		for n, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "```") {
				code = !code
			}
			if len(line) > 130 && !code && line[0] != '|' && strings.Contains(strings.TrimLeft(line, " -")[:100], " ") {
				t.Errorf("%s:%d has %d columns", page, n+1, len(line))
			}
			if i := strings.IndexFunc(line, func(r rune) bool { return r > 126 }); i >= 0 {
				t.Errorf("%s:%d has %q", page, n+1, line[i:])
			}
		}
	}
}

// What a page names in backquotes is there: the files of this repository, the tests, the targets of make, the commands of
// parliament, and what the code calls `package.name` where a page of docs itself has it: a guide writes keys of files so.
func TestPagesNameWhatIsThere(t *testing.T) {
	names, tests := declared(t)
	makefile, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	commands, err := os.ReadFile("docs/reference/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	ofPackage := regexp.MustCompile(`^([a-z]+)\.([A-Za-z]\w*(?:\.\w+)?)$`)
	ofTest := regexp.MustCompile(`^(?:Test|Fuzz)[A-Z]\w+$`)
	ofRepository := regexp.MustCompile(`^(?:\.claude|\.github|docs|examples|images|internal|scripts)/[\w./-]+$` +
		`|^[\w/-]+\.(?:go|sh|yml|md)$`)
	elsewhere := []string{"x.go", "x_test.go", "MEMORY.md"} // a pattern, and a file of whoever reads the page
	named := map[string]int{}
	for page, text := range pages(t) {
		if !strings.HasSuffix(page, ".md") {
			continue
		}
		for _, m := range inline.FindAllStringSubmatch(fenced.ReplaceAllString(text, ""), -1) {
			kind, there, first := "", true, strings.Fields(m[1]+" .")
			switch p := ofPackage.FindStringSubmatch(m[1]); {
			case p != nil && path.Dir(page) == "docs" && names[p[1]] != nil && !ofRepository.MatchString(m[1]):
				kind, there = "name", names[p[1]][p[2]]
			case ofTest.MatchString(m[1]):
				kind, there = "test", tests[m[1]]
			case ofRepository.MatchString(m[1]):
				_, atRoot := os.Stat(m[1])
				_, beside := os.Stat(path.Join(path.Dir(page), m[1]))
				_, workflow := os.Stat(path.Join(".github/workflows", m[1]))
				kind, there = "file", atRoot == nil || beside == nil || workflow == nil || slices.Contains(elsewhere, m[1])
			case first[0] == "make" && first[1] != ".":
				kind, there = "target", strings.Contains(string(makefile), "\n"+first[1]+":")
			case first[0] == "parliament" && regexp.MustCompile(`^[a-z]+$`).MatchString(first[1]):
				kind, there = "command", strings.Contains(string(commands), "\n## `parliament "+first[1]+"`")
			}
			if named[kind]++; !there {
				t.Errorf("%s names the %s %s, which is not there", page, kind, m[1])
			}
		}
	}
	for kind, least := range map[string]int{"name": 20, "test": 5, "file": 10, "target": 5, "command": 5} {
		if named[kind] < least {
			t.Errorf("the pages name only %d of kind %s", named[kind], kind)
		}
	}
}

// declared are the names in the code by their package, a method's or a field's after that of its type, and the tests.
func declared(t *testing.T) (names map[string]map[string]bool, tests map[string]bool) {
	t.Helper()
	names, tests = map[string]map[string]bool{}, map[string]bool{}
	for dir := range layers {
		files, err := filepath.Glob(dir + "/*.go")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			of := names[parsed.Name.Name]
			if of == nil {
				of = map[string]bool{}
				names[parsed.Name.Name] = of
			}
			for _, d := range parsed.Decls {
				for _, n := range namesOf(d) {
					of[n] = true
					if strings.HasSuffix(file, "_test.go") {
						tests[n] = true
					}
				}
			}
		}
	}
	return names, tests
}

func namesOf(d ast.Decl) (names []string) {
	switch d := d.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil {
			return []string{d.Name.Name}
		}
		of := d.Recv.List[0].Type
		if star, ok := of.(*ast.StarExpr); ok {
			of = star.X
		}
		if id, ok := of.(*ast.Ident); ok {
			return []string{id.Name + "." + d.Name.Name}
		}
	case *ast.GenDecl:
		for _, s := range d.Specs {
			switch s := s.(type) {
			case *ast.TypeSpec:
				names = append(names, s.Name.Name)
				if fields, ok := s.Type.(*ast.StructType); ok {
					for _, f := range fields.Fields.List {
						for _, id := range f.Names {
							names = append(names, s.Name.Name+"."+id.Name)
						}
					}
				}
			case *ast.ValueSpec:
				for _, id := range s.Names {
					names = append(names, id.Name)
				}
			}
		}
	}
	return names
}

// The heads of the example's files are those that roost writes: it reads an older name too, so its check would not tell.
func TestRoostsHaveRoostsHead(t *testing.T) {
	files := 0
	for _, dir := range []string{"examples/rack/roost", "images/roost"} {
		err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(file, ".yaml") {
				return err
			}
			text, err := os.ReadFile(file)
			if files++; !regexp.MustCompile(`(?m)^apiVersion: roost/v1$`).Match(text) {
				t.Errorf("%s has not the head apiVersion: roost/v1", file)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 20 {
		t.Errorf("there are %d files", files)
	}
}
