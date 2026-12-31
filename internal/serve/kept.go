// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// kept is what a run directory has of the last run for the next: the file kept, and the files of the networks that ran inside.
// They are one thing, and cannot change at once, so the file has the number of its networks. A run that begins anew sets these
// aside under that number, and keeps itself under the next. So wherever it ends, the file says which are its own.
type kept struct {
	file, networks, aside string // no enclosure's file is without a suffix
	of                    snapshot.Of
	last                  *snapshot.Kept // what the file has, nil for nothing
	number                int            // of this run's networks
}

// keptIn reads what a directory has. What cannot be read may be of another version, whose networks are still its own, so only a
// fresh start passes over it.
func keptIn(dir string, of snapshot.Of, fresh bool) (*kept, error) {
	k := &kept{file: filepath.Join(dir, "kept"), networks: filepath.Join(dir, "networks"),
		aside: filepath.Join(dir, "networks-kept"), of: of}
	var err error
	k.last, err = snapshot.ReadKept(k.file)
	unread := errors.Is(err, snapshot.ErrKept) || errors.Is(err, snapshot.ErrKeptVersion)
	if err != nil && (!fresh || !unread) {
		return nil, k.refused(err)
	}
	return k, nil
}

func (k *kept) refused(err error) error {
	return fmt.Errorf("%w: %s. Another --dir leaves it as it is, and serve --fresh begins the site anew", err, k.file)
}

// begin leaves the networks to this run as the one that the file is of left them, or anew without anything.
func (k *kept) begin(anew bool) error {
	own := ""
	if k.last != nil {
		k.number = k.last.Networks
		own = filepath.Join(k.aside, strconv.Itoa(k.number))
		if err := k.back(own); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(k.aside); err != nil {
		return err
	}
	if !anew {
		return nil
	}
	if k.last == nil {
		return os.RemoveAll(k.networks)
	}
	k.number++
	// Where there are none that is set aside too, or this run's would pass for them.
	for _, dir := range []string{k.networks, k.aside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return os.Rename(k.networks, own)
}

// back puts what was set aside in its place again, if anything was.
func (k *kept) back(own string) error {
	if _, err := os.Stat(own); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.RemoveAll(k.networks); err != nil {
		return err
	}
	return os.Rename(own, k.networks)
}

// save has the file be of this run. What it set aside is nobody's from then on, and the next run removes that.
func (k *kept) save(is reconcile.Kept, plant json.RawMessage) error {
	return snapshot.WriteKept(k.file, snapshot.Kept{Of: k.of, Networks: k.number, Plant: plant, Kept: is})
}
