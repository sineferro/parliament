// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"slices"

	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/libhootl/files/sealed"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// Why a site cannot go on from a file of WriteKept.
var (
	ErrKept        = errors.New("snapshot: the file of what the site was is damaged")
	ErrKeptVersion = errors.New("snapshot: the file of what the site was is of another version of its format")
	ErrKeptOther   = errors.New("snapshot: facts were changed, or acts waited, in a site of another file or name")
	ErrKeptRoost   = errors.New("snapshot: a plug was moved to a port that is not as wide as its own in this roost")
)

// Kept is what a run directory keeps of a site: what the site is of, what its keeper holds, the number of what the networks
// inside have beside the file, and what the plant has for the next run, nil for a site without one.
type Kept struct {
	Of       Of              `json:"of"`
	Networks int             `json:"networksNumber"`
	Plant    json.RawMessage `json:"plant,omitempty"`
	reconcile.Kept
}

// WriteKept puts k in place of what the file has. A process or a computer that ends meanwhile leaves the one or the other, whole.
// A directory has one writer at a time.
func WriteKept(path string, k Kept) error {
	return keptFormat.Replace(path, func() ([]byte, error) { return json.Marshal(k) })
}

// ReadKept gives what WriteKept wrote, nil where there is no file.
func ReadKept(path string) (*Kept, error) {
	body, err := keptFormat.Read(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, sealed.ErrVersion):
		return nil, ErrKeptVersion
	case errors.Is(err, sealed.ErrDamaged), errors.Is(err, sealed.ErrOther) && !errors.Is(err, bounded.ErrNotRegular):
		return nil, ErrKept
	case err != nil:
		return nil, err
	}
	k := new(Kept)
	if opened(body, k) != nil || !areDoubts(k.Doubts) || !areDoubts(k.Before) {
		return nil, ErrKeptVersion
	}
	return k, nil
}

// For gives what a site goes on from. A changed site file may mean something else by a name, so the facts of another are never
// taken, but for what followed from the plant: that goes by names itself, and says anew what follows. Where none was changed the
// rest goes on: what was doubted, and which runs the nodes were in.
func (k *Kept) For(of Of, s *site.Site) (*reconcile.Kept, error) {
	if s.Plant == nil {
		k.Facts.Acts = slices.DeleteFunc(k.Facts.Acts, func(a facts.Act) bool { return a.Plant })
	}
	if k.Of.Site == of.Site && k.Of.Name == of.Name {
		if !fits(s, reconcile.Saved{Facts: k.Facts}) {
			return nil, ErrKeptRoost
		}
		if _, err := facts.New(s).Restore(k.Facts, nil); err != nil {
			return nil, ErrKeptVersion
		}
		return &k.Kept, nil
	}
	if len(k.Facts.Plugs)+len(k.Waiting) > 0 || slices.ContainsFunc(k.Facts.Acts, func(a facts.Act) bool { return !a.Plant }) {
		return nil, ErrKeptOther
	}
	m := facts.New(s)
	k.Facts.Acts = slices.DeleteFunc(k.Facts.Acts, func(a facts.Act) bool { return m.Check(a) != nil })
	clear(k.Facts.Gone)
	clear(k.Facts.Asked)
	away := func(name string) bool { _, ok := s.Enclosures[name]; return !ok }
	maps.DeleteFunc(k.Runs, func(name, _ string) bool { return away(name) })
	maps.DeleteFunc(k.Failed, func(name string, _ []string) bool { return away(name) })
	maps.DeleteFunc(k.Counted, func(name string, _ map[string]uint64) bool { return away(name) })
	k.NewRuns = slices.DeleteFunc(k.NewRuns, away)
	k.Facts.Outdated = slices.DeleteFunc(k.Facts.Outdated, away)
	return &k.Kept, nil
}
