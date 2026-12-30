// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"time"

	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/parliament/snapshot"
)

type fileBody struct {
	File string `json:"file" doc:"The whole path of the file, on parliament's machine." pattern:"^/"`
}

type doubted struct {
	Clock
	Doubts []string `json:"doubts" doc:"Why the run of the snapshot was not to be trusted, as 'why' of the status."`
}

type snapshotted struct {
	Clock
	At     time.Time `json:"at" doc:"The instant that the snapshot is of."`
	Seq    uint64    `json:"seq" doc:"The newest event then. A later one is in it too if it is of 'at' or before."`
	Doubts []string  `json:"doubts" doc:"Why the run of the snapshot was not to be trusted, as 'why' of the status."`
}

// noFile is for a path that nothing can be done with, so nothing was.
func noFile() error { return &refusal{status: http.StatusNotFound, Reason: "no-file"} }

func (s *server) snapshot(_ context.Context, in *operator.Body[fileBody]) (snapshotted, error) {
	path := in.Body.File
	if !filepath.IsAbs(path) {
		return snapshotted{}, bad(operator.BadBody)
	}
	var snap *snapshot.Snapshot
	var not error
	asked := false
	err := snapshot.Write(path, func() (*snapshot.Snapshot, error) {
		asked = true
		snap, not = s.Site.Take(s.site)
		return snap, not
	})
	switch {
	case not != nil:
		return snapshotted{}, refused(not)
	case errors.Is(err, fs.ErrExist):
		return snapshotted{}, &refusal{status: http.StatusConflict, Reason: "exists"}
	case err != nil && !asked:
		return snapshotted{}, noFile()
	case err != nil:
		return snapshotted{}, &refusal{status: http.StatusInternalServerError, Reason: "not-written"}
	}
	return snapshotted{s.clock(), snap.At, snap.Seq, snap.Doubts}, nil
}

func (s *server) restore(_ context.Context, in *operator.Body[fileBody]) (doubted, error) {
	path := in.Body.File
	if !filepath.IsAbs(path) {
		return doubted{}, bad(operator.BadBody)
	}
	snap, err := s.Site.Read(path)
	if no := new(snapshot.Error); err != nil && !errors.As(err, &no) {
		return doubted{}, noFile()
	}
	if err == nil {
		err = s.Site.Restore(s.site, snap)
	}
	if err != nil {
		return doubted{}, refused(err)
	}
	return doubted{s.clock(), append([]string{}, snap.Doubts...)}, nil
}

// refused is err as it is answered.
func refused(err error) error {
	no := new(snapshot.Error)
	if !errors.As(err, &no) {
		return err
	}
	r := &refusal{status: http.StatusConflict, Reason: no.Reason, Enclosures: no.Enclosures, Detail: no.Note}
	if no.Reason == snapshot.NotSnapshot || no.Reason == snapshot.OtherVersion {
		r.status = http.StatusBadRequest
	}
	return r
}
