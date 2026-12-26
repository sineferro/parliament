// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// snapshotTime is in real time, as the site may stand. Parliament may be waiting for one slow node after another.
const snapshotTime = 5 * time.Minute

// take takes a snapshot of the site, and restore makes the site that again. Each is the name that the scenario gives it.
type (
	take    string
	restore string
)

func (a take) do(ctx context.Context, r *run) error {
	// An earlier run's snapshot of this name stays until there is another, and parliament writes over no file.
	file := r.file(string(a))
	fresh := file + ".new"
	_ = os.Remove(fresh)
	if err := r.snapshot(ctx, "snapshot", fresh, "snapshot "+string(a)+" taken"); err != nil {
		return err
	}
	return os.Rename(fresh, file)
}

func (a restore) do(ctx context.Context, r *run) error {
	return r.snapshot(ctx, "restore", r.file(string(a)), "snapshot "+string(a)+" restored")
}

func (r *run) snapshot(ctx context.Context, path, file, wanted string) error {
	return r.api.call(ctx, snapshotTime, wanted, http.MethodPost, path, nil,
		map[string]any{"file": file}, new(struct{}))
}

// file has a suffix that no other file of a run directory has.
func (r *run) file(name string) string { return filepath.Join(r.cfg.Dir, name+".snapshot") }
