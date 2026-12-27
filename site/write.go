// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"bytes"
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
)

// WriteOut gives a site file with all its enclosures written out one by one, each as change leaves it. All else stays as it is
// written, but for comments of the enclosures. A repeat has no line for one of its enclosures, so there is no smaller change.
// platforms is as for ReadWith.
func WriteOut(text []byte, platforms func(*Site) error, change func(name string, e *Enclosure)) ([]byte, error) {
	s, err := ReadWith(bytes.NewReader(text), platforms)
	if err != nil {
		return nil, err
	}
	rows := map[string]fileEnclosure{}
	for name, e := range s.Enclosures {
		change(name, &e)
		rows[name] = e.row()
	}
	var file yaml.Node
	if err := yaml.Unmarshal(text, &file); err != nil {
		return nil, err
	}
	top := file.Content[0]
	if repeats := member(top, "repeat"); repeats >= 0 {
		for _, one := range top.Content[repeats+1].Content {
			drop(one, "enclosures")
		}
	}
	drop(top, "enclosures")
	key, value := yaml.Node{}, yaml.Node{}
	key.SetString("enclosures")
	if err := value.Encode(rows); err != nil {
		return nil, err
	}
	top.Content = append(top.Content, &key, &value)
	anchor(top, map[*yaml.Node]bool{})
	out, err := yaml.Marshal(&file)
	if err != nil {
		return nil, err
	}
	if _, err := ReadWith(bytes.NewReader(out), platforms); err != nil {
		return nil, err
	}
	return out, nil
}

// row is the enclosure as a file has it.
func (e *Enclosure) row() fileEnclosure {
	r := fileEnclosure{Kind: e.Kind, At: e.At.Place, Group: e.Group, Attach: e.Attach,
		BMC: fileBMC(e.BMC), VM: e.VM, Part: e.Part}
	if r.In = e.In; e.In != "" {
		r.At = ""
	} else if e.At.Unit != 0 {
		r.At += fmt.Sprintf("/%d", e.At.Unit)
	}
	if e.Level != 0 {
		r.Level = &e.Level
	}
	if len(e.From) > 0 {
		r.Feeds = fileSource{From: fileFrom{all: e.From}, Need: &e.Need}
	}
	if e.By != nil {
		r.Feeds = fileSource{From: fileFrom{by: e.By}}
	}
	return r
}

// member is where a map has a key, or -1.
func member(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// drop takes a key out of a map, and out of what that takes in by a merge.
func drop(m *yaml.Node, key string) {
	switch m.Kind {
	case yaml.AliasNode:
		drop(m.Alias, key)
	case yaml.SequenceNode:
		for _, one := range m.Content {
			drop(one, key)
		}
	case yaml.MappingNode:
		if i := member(m, key); i >= 0 {
			m.Content = slices.Delete(m.Content, i, i+2)
		}
		if i := member(m, "<<"); i >= 0 {
			drop(m.Content[i+1], key)
		}
	}
}

// anchor has the first alias of what is gone from the file be that itself, with its anchor for the aliases after it. there is
// what the file has up to n.
func anchor(n *yaml.Node, there map[*yaml.Node]bool) {
	if n.Kind == yaml.AliasNode {
		if there[n.Alias] {
			return
		}
		there[n.Alias] = true
		*n = *n.Alias
	}
	there[n] = true
	for _, one := range n.Content {
		anchor(one, there)
	}
}
