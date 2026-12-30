// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// maxSecret is the most bytes of a file of accounts or of the attached nodes' tokens: each enclosure may have its own there.
const maxSecret = 16 << 20

// What Run refuses before it starts anything, beside what fleet does.
var (
	ErrOtherSite = errors.New("serve: the run directory of this name is of another site file: give this one another --name")
)

// remember has a run directory be of the site file that its first run was of, by a link.
func remember(dir, file string) error {
	link := filepath.Join(dir, "site") // no enclosure's file is without a suffix
	if err := os.Symlink(file, link); !errors.Is(err, fs.ErrExist) {
		return err
	}
	of, err := os.Readlink(link)
	if err == nil && of != file {
		err = fmt.Errorf("%w: %s is of %s", ErrOtherSite, dir, of)
	}
	return err
}
