// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"os"
	"path/filepath"

	"github.com/sineferro/parliament/site"
)

// parse is Read of a file that has b.
func parse(b []byte, of Of, s *site.Site) (*Snapshot, error) {
	dir, err := os.MkdirTemp("", "")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	return Read(path, of, s)
}
