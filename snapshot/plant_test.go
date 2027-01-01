// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/sineferro/tyto/nodeapi"
)

// boiler is a plant whose state is a text.
type boiler struct {
	is      string
	refuses error
	dies    bool // as it is to become what it was
}

func (b *boiler) Save(context.Context) ([]byte, error) { return []byte(b.is), b.refuses }
func (b *boiler) Suits(_ context.Context, state []byte) error {
	if state == nil {
		return errors.New("a site without one")
	}
	return b.refuses
}
func (b *boiler) Become(_ context.Context, state []byte) (undo func(context.Context), err error) {
	if b.dies {
		return nil, ErrAway
	}
	was := b.is
	b.is = string(state)
	return func(context.Context) { b.is = was }, nil
}

func TestThePlantIsRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, b := start(t), &boiler{is: `"warm"`}
		r.Plant = b
		file := filepath.Join(t.TempDir(), "s")
		r.must(Write(file, giving(r.taken())))
		snap, err := Read(file, r.Of, r.Plan)
		r.must(err)
		b.is = `"cold"`
		for _, n := range r.nodes { // once the plant is the snapshot's already, and before a node has changed
			n.fail("restore", &nodeapi.Refusal{Reason: "bad-body"})
		}
		if err := r.Restore(r.Context(), snap); err == nil || b.is != `"cold"` {
			t.Errorf("a restore that a node refuses leaves the plant %s, and gives %v", b.is, err)
		}
		for _, n := range r.nodes {
			delete(n.fails, "restore")
		}
		r.must(r.Restore(r.Context(), snap))
		if b.is != `"warm"` {
			t.Errorf("after the restore it is %s", b.is)
		}
		b.is, b.dies = `"cold"`, true
		r.refused("a plant that is lost in it", r.Restore(r.Context(), snap), PlantUnknown, nil)
		if r.Timing.Scale() != 1 {
			t.Error("the site stands, though nothing was changed")
		}
		for err, reasons := range map[error][2]string{ErrAway: {PlantUnknown, PlantUnknown},
			errors.New("no"): {OtherPlant, NoSnapshot}} {
			b.refuses = err
			r.refused(err.Error(), r.Restore(r.Context(), snap), reasons[0], nil)
			_, got := r.Take(r.Context())
			if no := new(Error); !errors.As(got, &no) || no.Reason != reasons[1] {
				t.Errorf("%v: a snapshot gives %v", err, got)
			}
		}
		later := *snap
		later.Heat = &Part{Step: snap.Step + 1, State: snap.Heat.State}
		file = filepath.Join(t.TempDir(), "later")
		r.must(Write(file, giving(&later)))
		_, err = Read(file, r.Of, r.Plan)
		r.refused("a plant of another instant", err, NotSnapshot, nil)
		snap.Heat = nil
		r.refused("a snapshot without one", r.Restore(r.Context(), snap), OtherPlant, nil)
		r.Plant, snap.Heat = bare{}, &Part{State: []byte(`"warm"`)}
		r.refused("a site without one", r.Restore(r.Context(), snap), OtherPlant, nil)
	})
}
