// SPDX-License-Identifier: BSD-3-Clause

// Package secret has the one rule for who else may read a file with a token, a key or a login.
package secret

import (
	"io/fs"
	"syscall"
)

// Closed says whether only its owner reads and writes a file. The group of one that is root's may read it, as Kubernetes has no
// other way to give a Secret to who is not root.
func Closed(file fs.FileInfo) bool {
	st, is := file.Sys().(*syscall.Stat_t)
	return is && closed(file.Mode(), st.Uid)
}

func closed(mode fs.FileMode, owner uint32) bool {
	others := mode.Perm() & 0o077
	return others == 0 || others == 0o040 && owner == 0
}
