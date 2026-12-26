// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import "sync"

// Becoming has Restoring say that the site is to become a snapshot, until over. It is for what comes before a Restore.
func (s *Site) Becoming() (over func()) {
	s.becoming.Add(1)
	return sync.OnceFunc(func() { s.becoming.Add(-1) })
}

// Restoring says whether the site is not yet the snapshot that it is to become.
func (s *Site) Restoring() bool { return s.becoming.Load() > 0 }
