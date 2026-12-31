// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/sineferro/tyto/nodeapi"
)

// boiler is a plant whose state is a text.
type boiler struct{ is string }

func (b *boiler) Save() json.RawMessage            { return json.RawMessage(b.is) }
func (b *boiler) Suits(state json.RawMessage) bool { return len(state) > 0 }
func (b *boiler) Become(state json.RawMessage) (undo func()) {
	was := b.is
	b.is = string(state)
	return func() { b.is = was }
}

func TestThePlantIsRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, b := start(t), &boiler{`"warm"`}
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
		snap.Plant = nil
		r.refused("a snapshot without one", r.Restore(r.Context(), snap), OtherPlant, nil)
		r.Plant, snap.Plant = bare{}, json.RawMessage(`"warm"`)
		r.refused("a site without one", r.Restore(r.Context(), snap), OtherPlant, nil)
	})
}
