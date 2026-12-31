// SPDX-License-Identifier: BSD-3-Clause

// Package platforms holds the kinds of a site to the platforms of a roost, which has said already what hardware each is.
package platforms

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/sineferro/roost/format/roostdir"
	"github.com/sineferro/roost/platform"
	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/site"
)

// What a kind cannot be. The error says which key it is, what is written there, and what the platform has.
var (
	ErrOther  = errors.New("not as the platform is")
	ErrNone   = errors.New("no such platform")
	ErrLayout = errors.New("no such layout")
	ErrRoost  = errors.New("no roost")
)

// Of gives what site.ReadWith asks, by the roost in a directory. It puts the external feed and the widths of the links into the
// kinds that leave them out, has the halls and racks that the places are laid out as, and gives every error of all of them at
// once. A kind of which no node is to be started may have a platform that the roost does not have, and stays as it is written.
func Of(dir string) func(*site.Site) error {
	r := &roost{dir: dir, read: map[string]*found{}}
	return r.complete
}

// Check is ErrRoost for a directory that is no roost, or one of a version that is not known, by roost's own rules.
func Check(dir string) error {
	r, err := roostdir.Open(dir)
	if err != nil {
		return fmt.Errorf("%s: %w: %w", dir, ErrRoost, err)
	}
	return r.Close()
}

// gpu is the kind of a GPU in hardware.yaml. Parts that a platform calls otherwise are not counted.
const gpu = "gpu"

// GPUs counts the GPUs of a platform in the roost of a directory, and those of some ports that it has. It counts none where
// the platform is not there or cannot be read, as a site with it is refused by Of, which says why.
func GPUs(dir, name string, ports []string) (gpus, has int) {
	r := &roost{dir: dir, read: map[string]*found{}}
	p, err := r.platform(name, "")
	if err != nil {
		return 0, 0
	}
	for _, c := range p.Hardware.Components {
		if c.Kind == gpu {
			gpus++
		}
	}
	for _, port := range ports {
		if hasPort(&p.Hardware, port) {
			has++
		}
	}
	return gpus, has
}

type roost struct {
	dir  string
	read map[string]*found // by the platform and its bundle
}

// found is a platform as the roost has it.
type found struct {
	*platform.Platform
	bundle error // what is wrong with the bundle that was asked for. The hardware is the same for all
}

func (r *roost) complete(s *site.Site) error {
	if err := Check(r.dir); err != nil {
		return err
	}
	return errors.Join(r.layouts(s), r.kinds(s))
}

func (r *roost) kinds(s *site.Site) error {
	if len(s.Kinds) == 0 {
		return nil
	}
	entries, err := os.ReadDir(path.Join(r.dir, "platforms"))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoost, err)
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	started := map[string]bool{}
	for _, e := range s.Enclosures {
		started[e.Kind] = started[e.Kind] || e.Attach == ""
	}
	var wrong []error
	checks := map[string]check{} // by kind
	for _, name := range sorted(s.Kinds) {
		k, where := s.Kinds[name], "kinds."+name
		if !slices.Contains(names, k.Platform) {
			if started[name] {
				wrong = append(wrong, fmt.Errorf("%s.platform: %w: %q, and the roost has %s", where,
					ErrNone, k.Platform, some(names)))
			}
			continue
		}
		p, err := r.platform(k.Platform, k.Bundle)
		if err != nil {
			wrong = append(wrong, fmt.Errorf("%s.platform: %q: %w", where, k.Platform, err))
			continue
		}
		c := check{where: where, hw: &p.Hardware, sets: p.Sets}
		if p.bundle != nil {
			c.wrong = append(c.wrong, fmt.Errorf("%s.bundle: %w", where, p.bundle))
		}
		k.Physics, k.Cap = p.Physics, capOf(&p.Hardware, p.Physics)
		c.kind(&k)
		s.Kinds[name], checks[name] = k, c
		for _, enclosure := range sorted(s.Enclosures) {
			if e := s.Enclosures[enclosure]; e.Kind == name && e.By != nil && len(k.External()) == 0 {
				c.add("feed", "it has none, and %s names what feeds each", enclosure)
				break
			}
		}
		wrong = append(wrong, c.wrong...)
	}
	for _, name := range sorted(s.Enclosures) {
		e := s.Enclosures[name]
		kind := s.Enclosures[e.In].Kind
		if c, is := checks[kind]; e.Part != "" && is && !c.shown(statekey.Serial(e.Part)) {
			wrong = append(wrong, fmt.Errorf("enclosures.%s.part: %w: %s shows no serial number of %q, and it does of %s", name,
				ErrOther, s.Kinds[kind].Platform, e.Part, some(c.numbered())))
		}
	}
	return errors.Join(wrong...)
}

func (r *roost) platform(name, bundle string) (*found, error) {
	if p := r.read[name+"/"+bundle]; p != nil {
		return p, nil
	}
	root, err := os.OpenRoot(path.Join(r.dir, "platforms", name))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files, err := fs.Glob(root.FS(), "bundles/*.yaml")
	if err != nil {
		return nil, err
	}
	var bundles []string
	for _, file := range files {
		bundles = append(bundles, strings.TrimSuffix(path.Base(file), ".yaml"))
	}
	p, is := &found{}, bundle
	if !slices.Contains(bundles, bundle) {
		switch {
		case len(bundles) == 0:
			return nil, fmt.Errorf("%w: it has no bundle", ErrOther)
		case bundle != "":
			p.bundle = fmt.Errorf("%w: %q, and it has %s", ErrOther, bundle, some(bundles))
		case len(bundles) > 1:
			p.bundle = fmt.Errorf("%w: it is left out, and it has %s", ErrOther, some(bundles))
		}
		is = bundles[0]
	}
	if p.Platform, err = platform.Load(root.FS(), platform.Selection{Bundle: is}); err != nil {
		return nil, err
	}
	r.read[name+"/"+bundle] = p
	return p, nil
}
