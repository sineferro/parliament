// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/wholefile"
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

// Kept is what a run directory keeps of a site: what the site is of, what its keeper holds, and the number of what the networks
// inside have beside the file.
type Kept struct {
	Of       Of  `json:"of"`
	Networks int `json:"networksNumber"`
	reconcile.Kept
}

// WriteKept puts k in place of what the file has. A process or a computer that ends meanwhile leaves the one or the other, whole.
// A directory has one writer at a time.
func WriteKept(path string, k Kept) error {
	body, err := json.Marshal(k)
	if err != nil {
		return err
	}
	return wholefile.Replace(path, func(w io.Writer) error { return keptFormat.seal(w, body) })
}

// ReadKept gives what WriteKept wrote, nil where there is no file.
func ReadKept(path string) (*Kept, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	k := new(Kept)
	body, err := keptFormat.unseal(b)
	if err == nil {
		err = opened(body, k)
	}
	if err == nil && (!areDoubts(k.Doubts) || !areDoubts(k.Before)) {
		return nil, ErrKeptVersion
	}
	if no, is := errors.AsType[*Error](err); is && no.Reason == OtherVersion {
		return nil, ErrKeptVersion
	} else if err != nil {
		return nil, ErrKept
	}
	return k, nil
}

// For gives what a site goes on from. A changed site file may mean something else by a name, so the facts of another are never
// taken. Where none was changed the rest goes on: what was doubted, and which runs the nodes were in.
func (k *Kept) For(of Of, s *site.Site) (*reconcile.Kept, error) {
	if k.Of.Site == of.Site && k.Of.Name == of.Name {
		if !fits(s, reconcile.Saved{Facts: k.Facts}) {
			return nil, ErrKeptRoost
		}
		if _, err := facts.New(s).Restore(k.Facts, nil); err != nil {
			return nil, ErrKeptVersion
		}
		return &k.Kept, nil
	}
	if len(k.Facts.Acts)+len(k.Facts.Plugs)+len(k.Waiting) > 0 {
		return nil, ErrKeptOther
	}
	clear(k.Facts.Gone)
	away := func(name string) bool { _, ok := s.Enclosures[name]; return !ok }
	maps.DeleteFunc(k.Runs, func(name, _ string) bool { return away(name) })
	maps.DeleteFunc(k.Failed, func(name string, _ []string) bool { return away(name) })
	maps.DeleteFunc(k.Counted, func(name string, _ map[string]uint64) bool { return away(name) })
	k.NewRuns = slices.DeleteFunc(k.NewRuns, away)
	return &k.Kept, nil
}
