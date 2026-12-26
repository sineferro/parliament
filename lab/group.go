// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/sineferro/parliament/internal/plain"
	"github.com/sineferro/parliament/site"
)

const (
	bySite   = "site"   // all runs beside parliament
	byDevice = "device" // each enclosure runs by itself
	byRack   = "rack"

	// A StatefulSet's name is in a label of its Kubernetes pods, of 63 characters, with a hyphen and a hash of 10 after it.
	longestSet = 52
)

// group puts each enclosure into the group that runs it, and gives it its port there.
func (l *Lab) group() error {
	s, err := site.ReadWith(bytes.NewReader(l.siteText), l.platforms)
	if err != nil {
		return err
	}
	if l.together == "" {
		l.together = byRack
		l.assign(s)
		if len(l.Groups) < 2 || l.apartFails() != nil {
			l.together = bySite
		}
	}
	l.assign(s)
	if err := l.apartFails(); err != nil {
		return err
	}
	if len(l.Groups) == 0 && l.together != bySite {
		return broken("together", "no enclosure that runs here is in a place of the kind %q", l.together)
	}
	for _, name := range l.Groups {
		if set := (names{Name: l.file.Name}).Object(name); len(set) > longestSet {
			return broken("together", "%s is a name of more than %d characters, which no StatefulSet can have", set, longestSet)
		}
	}
	n := map[string]int{}
	for _, t := range l.bmcs() {
		n[t.Group]++
		t.BMC = bmcPorts + n[t.Group]
		kind := s.Kinds[s.Enclosures[t.Name].Kind]
		t.Platform, t.Bundle = kind.Platform, kind.Bundle
		if t.Group != "" && (!plain.IsWord(t.Platform) || t.Bundle != "" && !plain.IsWord(t.Bundle)) {
			return broken("together", "%s has a platform or bundle whose name is not "+plain.NotWord, t.Name)
		}
	}
	return nil
}

// assign gives each enclosure the nearest place above it that is of the kind together, and none where there is no such place.
func (l *Lab) assign(s *site.Site) {
	l.Groups = nil
	for _, t := range l.bmcs() {
		t.Group = ""
		switch l.together {
		case bySite:
		case byDevice:
			t.Group = t.Name
		default:
			place := s.Enclosures[t.Name].At.Place
			for place != "" && s.Places[place].Kind != l.together {
				place = s.Places[place].In
			}
			t.Group = place
		}
		if t.Group != "" && !slices.Contains(l.Groups, t.Group) {
			l.Groups = append(l.Groups, t.Group)
		}
	}
	slices.Sort(l.Groups)
}

// apartFails is what keeps the lab from being in groups.
func (l *Lab) apartFails() error {
	switch {
	case len(l.Groups) == 0:
		return nil
	case l.attached:
		return broken("together", "the site has nodes that run elsewhere, with tokens of their own, so it is site")
	case !l.file.Ethernet && slices.ContainsFunc(l.machines, func(t *Enclosure) bool { return t.Group != "" }):
		return broken("together", "machines in groups reach each other by switches alone, so ethernet has to be true")
	}
	return nil
}

// siteFile is the site as parliament is given it: that of siteText, in which each node of a group says where it is.
func (l *Lab) siteFile(in names) ([]byte, error) {
	if len(l.Groups) == 0 {
		return l.siteText, nil
	}
	runs := map[string]*Enclosure{}
	for _, t := range l.bmcs() {
		if t.Group != "" {
			runs[t.Name] = t
		}
	}
	text, err := site.WriteOut(l.siteText, l.platforms, func(name string, e *site.Enclosure) {
		t := runs[name]
		if t == nil {
			return
		}
		host := in.Host(t.Group)
		e.Attach, e.VM = fmt.Sprintf("%s:%d", host, t.Operator()), ""
		e.BMC.Redfish = fmt.Sprintf("%s:%d", host, t.BMC)
		if l.file.Site == "" && t.Platform == "tray" { // of any other only the roost says whether it has IPMI
			e.BMC.IPMI = e.BMC.Redfish
		}
	})
	if err != nil {
		return nil, fmt.Errorf("%s with its enclosures written out: %w", l.file.Site, err)
	}
	return text, nil
}
