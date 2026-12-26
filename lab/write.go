// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/sineferro/parliament/internal/plain"
)

// ErrForeign is a directory with something in it that this package did not write.
var ErrForeign = errors.New("not written by parliament lab, so nothing here is replaced")

// written begins every file, and its first words say whose it is, in every version.
const (
	mark    = "# Written by parliament lab"
	written = mark + ", which replaces it as a whole. Changes go to the lab file or to what is laid over this.\n"
)

//go:embed templates
var embedded embed.FS

var templates = template.Must(template.New("").Funcs(template.FuncMap{"yaml": plain.YAML}).
	ParseFS(embedded, "templates/*.yaml", "templates/config/*"))

// Kustomize is the files of a kustomize base, by their paths.
func (l *Lab) Kustomize() (map[string][]byte, error) {
	return l.files(false, "kustomization.yaml", "services.yaml", "policy.yaml")
}

// Compose is the files of a compose project, by their paths.
func (l *Lab) Compose() (map[string][]byte, error) {
	if l.file.Provisioner != "" && !l.file.named() {
		return nil, broken("provisioner", "compose has no relay for it: put it on a named network, as network")
	}
	return l.files(true, "compose.yaml")
}

func (l *Lab) files(compose bool, ofAll ...string) (map[string][]byte, error) {
	in := names{Name: l.file.Name, Compose: compose}
	w := l.newWhole(in)
	files := map[string][]byte{}
	var err error
	write := func(to, from string, data ...any) {
		b := bytes.NewBufferString(written)
		for i, one := range data {
			if i > 0 {
				b.WriteString("---\n")
			}
			err = errors.Join(err, templates.ExecuteTemplate(b, from, one))
		}
		files[to] = b.Bytes()
	}
	for _, name := range ofAll {
		write(name, name, w)
	}
	var sets []any
	for _, p := range w.Parts {
		sets = append(sets, p)
		for _, name := range p.Config {
			if name != "networks.yaml" || p.Uplink != "" {
				write(p.Dir+"/"+name, name, p)
			}
		}
		for _, m := range p.Machines {
			write(p.Dir+"/vm-"+m.Name+".yaml", "vm.yaml", map[string]any{"Of": p, "Machine": m})
		}
	}
	if !compose {
		write("statefulset.yaml", "statefulset.yaml", sets...)
	}
	if l.Networks != nil {
		text, wrong := l.withNetworks(files["config/networks.yaml"])
		files["config/networks.yaml"], err = append([]byte(written), text...), errors.Join(err, wrong)
	}
	text, wrong := l.siteFile(in)
	files["config/site.yaml"] = append([]byte(written), text...)
	return files, errors.Join(err, wrong)
}

// Write makes dir hold files and nothing else. It is ErrForeign, and dir stays as it is, where that would take away
// a file that this package did not write.
func Write(dir string, files map[string][]byte) error {
	var old []string
	there := os.DirFS(dir)
	err := fs.WalkDir(there, ".", func(file string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && file == "." {
			return nil
		}
		if err != nil || d.IsDir() {
			return err
		}
		if d.Type().IsRegular() {
			text, err := fs.ReadFile(there, file)
			if err != nil {
				return err
			}
			if strings.HasPrefix(string(text), mark) {
				old = append(old, filepath.Join(dir, file))
				return nil
			}
		}
		return fmt.Errorf("lab: %s: %w", filepath.Join(dir, file), ErrForeign)
	})
	if err != nil {
		return err
	}
	for _, file := range old {
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := os.MkdirAll(filepath.Join(dir, path.Dir(name)), 0o755); err != nil { //nolint:gosec // it holds no secret
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0o644); err != nil { //nolint:gosec // as above
			return err
		}
	}
	return nil
}
