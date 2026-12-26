// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/parliament/site"
)

// Networks is the user's file of the networks that are to run inside, and the site that it is of. Whoever knows what such a file
// holds checks it, as this package only puts it where the lab reads it.
type Networks struct {
	File     string // as the lab file names it
	Text     []byte
	SiteFile string
	Site     *site.Site
}

func (l *Lab) readNetworks(dir string) error {
	name := l.file.Networks
	if name == "" {
		return nil
	}
	n := &Networks{File: name, SiteFile: l.file.Site, Site: l.site}
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	var err error
	if n.Text, err = os.ReadFile(name); err != nil {
		return fmt.Errorf("networks: %w", err)
	}
	if n.Site == nil {
		n.SiteFile = "the lab's own site"
		if n.Site, err = site.Read(bytes.NewReader(l.siteText)); err != nil {
			return err
		}
	}
	l.Networks = n
	_, err = l.withNetworks(nil)
	return err
}

// withNetworks is the user's file with the network of the lab's own, whose file is made, or nil for none.
func (l *Lab) withNetworks(made []byte) ([]byte, error) {
	if l.Networks == nil {
		return made, nil
	}
	theirs, all, err := networksOf(l.Networks.Text)
	if err != nil {
		return nil, broken("networks", "%s: %v", l.Networks.File, err)
	}
	for i := 0; i < len(all.Content); i += 2 {
		if name := all.Content[i].Value; name == l.carries {
			return nil, broken("networks", "%s has %s, which the lab runs itself by ethernet: true", l.Networks.File, name)
		}
	}
	if made == nil {
		return l.Networks.Text, nil
	}
	_, own, err := networksOf(made)
	if err != nil {
		return nil, err
	}
	all.Style = 0
	all.Content = append(all.Content, own.Content...)
	return yaml.Marshal(theirs)
}

// networksOf is a file as a document, and the names and the networks in it.
func networksOf(text []byte) (whole, networks *yaml.Node, err error) {
	whole = new(yaml.Node)
	if err := yaml.Unmarshal(text, whole); err != nil {
		return nil, nil, err
	}
	if len(whole.Content) == 1 && whole.Content[0].Kind == yaml.MappingNode {
		for i, top := 0, whole.Content[0].Content; i < len(top); i += 2 {
			if top[i].Value == "networks" && top[i+1].Kind == yaml.MappingNode {
				return whole, top[i+1], nil
			}
		}
	}
	return nil, nil, fmt.Errorf("it has no networks")
}
